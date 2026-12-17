"""End-to-End-Test im echten Chrome gegen den Agenten (Test-Build: go build -tags oxyfake).

Prüft die Oberfläche so, wie ein Benutzer sie bedient: Anmeldung (Gast/Admin), Rollen, Dateien
(Hochladen, Ordner, Umbenennen, Herunterladen, Löschen), Terminal, Prozesse, Fernsteuerung.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time

from playwright.sync_api import sync_playwright

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BIN = os.environ.get("OXY_BIN", "/tmp/oxy-test")
PORT = 8510
URL = f"https://127.0.0.1:{PORT}"
failed = False


def check(cond, msg):
    global failed
    print(("OK   " if cond else "FAIL ") + msg)
    failed |= not cond


def main():
    data = tempfile.mkdtemp()
    work = tempfile.mkdtemp(prefix="oxye2e-", dir="/tmp")
    subprocess.run([BIN, "-data", data, "-init"], check=True, capture_output=True)
    cfg = json.load(open(os.path.join(data, "config.json")))
    cfg["access"].append({"sid": "S-1-5-21-9", "role": "view"})
    json.dump(cfg, open(os.path.join(data, "config.json"), "w"))
    env = dict(os.environ, OXY_TEST_USERS="admin:geheim123:S-1-5-32-544;gast:gast123:S-1-5-21-9")
    agent = subprocess.Popen([BIN, "-data", data, "-listen", f"127.0.0.1:{PORT}"], env=env,
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        time.sleep(1)
        with sync_playwright() as pw:
            b = pw.chromium.launch(executable_path="/usr/bin/google-chrome", args=["--no-sandbox"])
            ctx = b.new_context(ignore_https_errors=True, viewport={"width": 1300, "height": 850}, accept_downloads=True)
            page = ctx.new_page()
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.on("console", lambda m: errors.append(m.text) if m.type == "error" and "401" not in m.text else None)

            def login(user, pw):
                page.wait_for_selector("#login-user", state="visible")
                page.fill("#login-user", user)
                page.fill("#login-pass", pw)
                page.click("#login-form button[type=submit]")

            def wait_js(expr, timeout=8):
                # page.wait_for_function nutzt eval() und scheitert an der (gewollt strengen) CSP
                t = time.time()
                while time.time() - t < timeout:
                    if page.evaluate("() => " + expr):
                        return True
                    time.sleep(0.05)
                raise AssertionError("Timeout: " + expr)

            def visible_nav():
                return [a.inner_text() for a in page.query_selector_all("#nav a[data-view]")]

            # ---------------- falsches Passwort, dann Gast (nur ansehen)
            page.goto(URL + "/")
            login("gast", "falsch")
            page.wait_for_selector("#login-error:not(.hidden)")
            check(page.text_content("#login-error") == "Benutzername oder Kennwort ist falsch.", "falsches Passwort wird abgelehnt")
            login("gast", "gast123")
            page.wait_for_selector("#app:not(.hidden)")
            check(visible_nav() == ["Dashboard", "Fernsteuerung", "Leistungsübersicht", "Über remotelyOxygen"],
                  f"Gast sieht nur Dashboard, Fernsteuerung, Leistung, Über: {visible_nav()}")
            check(page.locator(".card h2", has_text="Prozesse").count() == 0, "Gast: kein Prozess-Kasten im Dashboard")
            page.goto(URL + "/#/remote")
            page.wait_for_selector("img.screen")
            time.sleep(1)
            check("nur ansehen" in page.text_content(".rbar"), "Fernsteuerung für Gast nur ansehen")
            check(page.is_disabled("button[title='Strg+Alt+Entf senden']"), "Sondertasten für Gast deaktiviert")
            page.click("#nav button.nav-item:has-text('Abmelden')")
            page.wait_for_selector("#login-error:not(.hidden)")

            # ---------------- Admin
            login("admin", "geheim123")
            page.wait_for_selector("#app:not(.hidden)")
            check(visible_nav() == ["Dashboard", "Fernsteuerung", "Dateitransfer", "Prozesse", "Eingabeaufforderung",
                                    "Leistungsübersicht", "Zugriffsprotokoll", "Über remotelyOxygen"], f"Admin sieht alles: {visible_nav()}")
            page.goto(URL + "/#/dashboard")
            page.wait_for_selector("table.kv")
            heads = [x.inner_text() for x in page.query_selector_all(".card-h h2")]
            check(heads == ["Systeminformationen", "Ereignisse", "Prozesse", "Netzwerkdatenverkehr", "Laufwerke", "Geplante Tasks",
                            "Zuletzt erfolgte Zugriffe", "Installierte Hotfixes", "Journal"], f"Dashboard-Kästen wie RA: {heads}")
            check("Physischer Speicher" in page.text_content("table.kv"), "Systeminformationen gefüllt")
            wait_js("document.querySelectorAll('.card')[4].querySelectorAll('tbody tr').length > 0")
            check(True, "Laufwerke gefüllt")
            page.click(".card:has(h2:text('Zuletzt erfolgte Zugriffe')) .tog")
            page.wait_for_selector(".card:has(h2:text('Zuletzt erfolgte Zugriffe')) tbody tr td:has-text('TEST')")
            check(True, "Zuletzt erfolgte Zugriffe zeigt Anmeldungen")

            # ---------------- Dateien
            page.goto(URL + "/#/files")
            page.click(".dirlink:text-is('/')")
            page.click(".dirlink:text-is('tmp')")
            page.click(f".dirlink:text-is('{os.path.basename(work)}')")
            page.wait_for_selector("text=Leerer Ordner")
            src = os.path.join(tempfile.mkdtemp(), "bericht.txt")
            open(src, "w").write("Inhalt äöü 42\n")
            page.set_input_files("input[type=file]", src)
            page.wait_for_selector(".dirlink:text-is('bericht.txt')")
            check(open(os.path.join(work, "bericht.txt")).read() == "Inhalt äöü 42\n", "Hochladen")

            page.click("text=Neuer Ordner")
            page.fill("dialog input", "Unterordner")
            page.click("dialog >> button.primary")
            page.wait_for_selector(".dirlink:text-is('Unterordner')")
            check(os.path.isdir(os.path.join(work, "Unterordner")), "Ordner anlegen")

            row = page.locator("tr", has_text="bericht.txt")
            row.locator("text=Umbenennen").click()
            page.fill("dialog input", "bericht-2026.txt")
            page.click("dialog >> button.primary")
            page.wait_for_selector(".dirlink:text-is('bericht-2026.txt')")
            check(os.path.exists(os.path.join(work, "bericht-2026.txt")), "Umbenennen")

            with page.expect_download() as dl:
                page.locator("tr", has_text="bericht-2026.txt").locator("text=Laden").click()
            path = dl.value.path()
            check(open(path, encoding="utf-8").read() == "Inhalt äöü 42\n" and dl.value.suggested_filename == "bericht-2026.txt",
                  "Herunterladen")

            page.locator("tr", has_text="Unterordner").locator("text=Löschen").click()
            page.click("dialog >> button.danger")
            page.wait_for_selector(".dirlink:text-is('Unterordner')", state="detached")
            check(not os.path.exists(os.path.join(work, "Unterordner")), "Löschen mit Bestätigung")

            # ---------------- Terminal
            page.goto(URL + "/#/term")
            page.wait_for_selector(".page-head >> text=verbunden")
            page.click(".xterm")
            page.keyboard.type("echo OXY$((6*7)) && stty size\n")
            t = time.time()
            txt = ""
            while time.time() - t < 5 and "OXY42" not in txt:
                txt = page.inner_text(".xterm-rows")
                time.sleep(0.1)
            check("OXY42" in txt, "Terminal führt Befehle aus")

            # ---------------- Prozesse
            page.goto(URL + "/#/procs")
            page.fill("input[placeholder='Name oder PID filtern…']", "oxy-test")
            time.sleep(1.2)
            check(page.locator("tbody tr", has_text="oxy-test").count() >= 1, "Prozessliste mit Filter")

            # ---------------- Fernsteuerung (Test-Desktop zeichnet den Mauszeiger ins Bild)
            page.goto(URL + "/#/remote")
            wait_js("document.querySelector('img.screen') && document.querySelector('img.screen').naturalWidth > 0")
            wait_js("!document.querySelector('.connect')")
            check(True, "Verbinden-Dialog läuft durch und schließt sich")
            wait_js("document.querySelector('.rbar .dot').classList.contains('ok')")
            box = page.locator("img.screen").bounding_box()
            page.mouse.move(box["x"] + box["width"] * 0.5, box["y"] + box["height"] * 0.5)
            time.sleep(0.8)
            # Bild in eine Canvas zeichnen und prüfen, ob dort jetzt der (weiß/schwarze) Zeiger ist
            px = page.evaluate("""() => { const i = document.querySelector('img.screen'); const c = document.createElement('canvas');
                c.width = i.naturalWidth; c.height = i.naturalHeight; const g = c.getContext('2d'); g.drawImage(i, 0, 0);
                const d = g.getImageData(c.width/2 + 1, c.height/2 + 8, 1, 1).data; return [d[0], d[1], d[2]]; }""")
            check(px[0] > 200 and px[1] > 200 and px[2] > 200, f"Mausbewegung kommt an (Zeiger im Bild, Pixel {px})")
            # Lupe: an, Zoomstufe, Canvas folgt der Maus, Klicks gehen weiter durch
            page.click("button[title^='Lupe']")
            page.mouse.move(box["x"] + 80, box["y"] + 60)
            wait_js("!document.querySelector('canvas.lens').classList.contains('hidden')")
            lens = page.locator("canvas.lens").bounding_box()
            check(abs(lens["x"] + lens["width"] / 2 - (box["x"] + 80)) < 3, "Lupe folgt der Maus")
            page.select_option(".rbar select", "4")
            check(page.evaluate("() => JSON.parse(localStorage.getItem('oxygen.remote')).lens") == 4, "Zoomstufe 4× gespeichert")
            page.click("button[title^='Lupe']")
            check(page.locator("canvas.lens").is_hidden(), "Lupe aus")
            page.screenshot(path=os.path.join(ROOT, "test", "e2e_remote.png"))

            check(not errors, f"keine JS-Fehler {errors}")
            b.close()
    finally:
        agent.terminate()
        shutil.rmtree(work, ignore_errors=True)
    audit = open(os.path.join(data, "audit.log")).read()
    for a in ["login.fail", "login.ok", "logout", "files.upload", "files.mkdir", "files.rename", "files.download",
              "files.delete", "term.start", "remote.start"]:
        check(f'"action":"{a}"' in audit, f"Audit enthält {a}")
    check("geheim123" not in audit and "gast123" not in audit, "keine Passwörter im Audit-Log")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
