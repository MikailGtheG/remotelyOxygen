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
    trash = tempfile.mkdtemp(prefix="oxytrash-")
    env = dict(os.environ, OXY_TEST_USERS="admin:geheim123:S-1-5-32-544;gast:gast123:S-1-5-21-9", XDG_DATA_HOME=trash)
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
            page.on("response", lambda r: print("HTTP", r.status, r.url) if r.status >= 400 and r.status != 401 else None)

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
            check(visible_nav() == ["Dashboard", "Fernsteuerung", "Host-Bildschirmüberwachung", "Leistungsübersicht", "Laufwerkskapazität",
                                    "Laufwerke & Partitionen", "Windows-Kennwort", "Erscheinungsbild", "Über remotelyOxygen"],
                  f"Gast sieht nur Ansicht-Funktionen: {visible_nav()}")
            check(page.locator(".card h2", has_text="Prozesse").count() == 0, "Gast: kein Prozess-Kasten im Dashboard")
            page.goto(URL + "/#/remote")
            page.wait_for_selector(".screen")
            time.sleep(1)
            check("nur ansehen" in page.text_content(".rbar"), "Fernsteuerung für Gast nur ansehen")
            check(page.is_disabled("button[title='Strg+Alt+Entf senden']"), "Sondertasten für Gast deaktiviert")
            page.click("#nav button.nav-item:has-text('Abmelden')")
            page.wait_for_selector("#login-error:not(.hidden)")

            # ---------------- Admin
            login("admin", "geheim123")
            page.wait_for_selector("#app:not(.hidden)")
            nav = visible_nav()
            for want in ["Dateitransfer", "Dienste", "Registrierungseditor", "Ereignisanzeige", "Portweiterleitung", "Zertifikat",
                         "Aktive Sitzungen", "Updates", "Geladene Gerätetreiber", "Meldungen per E-Mail"]:
                check(want in nav, f"Admin-Menü enthält {want}")
            check(len(nav) >= 45, f"komplette RA-Menüstruktur ({len(nav)} Einträge)")
            check(page.locator("#nav .nav-item.soon").count() == 0, "keine Platzhalter mehr im Menü")
            page.goto(URL + "/#/dashboard")
            page.wait_for_selector("table.kv")
            heads = [x.inner_text() for x in page.query_selector_all(".card-h h2")]
            check(heads == ["Systeminformationen", "Ereignisse", "Prozesse", "Netzwerkdatenverkehr", "Laufwerke", "Geplante Tasks",
                            "Zuletzt erfolgte Zugriffe", "Installierte Hotfixes", "Journal"], f"Dashboard-Kästen wie RA: {heads}")
            check("Physischer Speicher" in page.text_content("table.kv"), "Systeminformationen gefüllt")
            with page.expect_response(lambda r: r.url.endswith("/api/activity") and r.request.method == "POST") as act:
                page.mouse.move(400, 300); page.mouse.move(420, 320)
            check(act.value.status == 204, "Eingaben verlängern die Sitzung (/api/activity)")
            wait_js("document.querySelectorAll('.card')[4].querySelectorAll('tbody tr').length > 0")
            check(True, "Laufwerke gefüllt")
            page.click(".card:has(h2:text('Zuletzt erfolgte Zugriffe')) .tog")
            page.wait_for_selector(".card:has(h2:text('Zuletzt erfolgte Zugriffe')) tbody tr td:has-text('TEST')")
            check(True, "Zuletzt erfolgte Zugriffe zeigt Anmeldungen")

            # ---------------- Dateitransfer (zwei Fenster). Lokale Seite: OPFS des Browsers als „freigegebener Ordner“,
            # weil sich der Ordnerdialog von Chrome nicht fernsteuern lässt – der Code-Pfad ist derselbe.
            page.evaluate("""async () => {
              const root = await navigator.storage.getDirectory();
              const d = await root.getDirectoryHandle('Lokal', {create:true});
              const put = async (dir, n, t) => { const f = await dir.getFileHandle(n, {create:true}); const w = await f.createWritable(); await w.write(t); await w.close(); };
              await put(d, 'lokal-a.txt', 'AAAA lokal');
              const u = await d.getDirectoryHandle('Unterordner', {create:true});
              await put(u, 'innen.txt', 'innen');
              await put(d, 'gross.bin', new Uint8Array(3 * 1024 * 1024).map((_, i) => i % 251));
              const db = await new Promise((res, rej) => { const r = indexedDB.open('oxygen', 1); r.onupgradeneeded = () => r.result.createObjectStore('kv'); r.onsuccess = () => res(r.result); r.onerror = () => rej(r.error); });
              await new Promise((res) => { const t = db.transaction('kv','readwrite'); t.objectStore('kv').put([{id:'r1', name:'Lokal', handle:d}], 'localRoots'); t.oncomplete = res; });
            }""")
            def opfs(path, size_only=False):
                return page.evaluate("""async ([p, so]) => { let d = await (await navigator.storage.getDirectory()).getDirectoryHandle('Lokal');
                  const s = p.split('/'); for (const x of s.slice(0, -1)) d = await d.getDirectoryHandle(x);
                  try { const f = await (await d.getFileHandle(s[s.length-1])).getFile(); return so ? f.size : await f.text(); } catch (e) { return null; } }""", [path, size_only])
            L, R = ".pane:nth-child(1)", ".pane:nth-child(2)"
            def row(pane, name):
                return page.locator(f"{pane} tr:has(.nm-t:text-is('{name}'))")
            def pick(pane, name, add=False):
                row(pane, name).click(modifiers=["Control"] if add else [])
            def ok():
                page.click("dialog[open] >> button.primary")
            page.goto(URL + "/#/files")
            page.wait_for_selector(f"{L} tr:has(.nm-t:text-is('lokal-a.txt'))")
            check(page.locator(".pn-h").first.inner_text().strip() == "Lokal – Dieser Computer", "Linke Seite: Lokal")
            page.fill(f"{R} .pn-path", work)
            page.press(f"{R} .pn-path", "Enter")
            wait_js(f"document.querySelectorAll('.pn-path')[1].value === '{work}'")
            # Spalten beider Seiten exakt gleich breit
            w = page.evaluate("() => [...document.querySelectorAll('.pane')].map(p => [p.getBoundingClientRect().width, ...[...p.querySelectorAll('th')].map(t => t.getBoundingClientRect().width)])")
            check(w[0] == w[1], f"beide Fenster und Spalten gleich breit {w}")

            # Kopieren Lokal → Remote (F5) inkl. Ordner, Änderungszeit bleibt
            pick(L, "lokal-a.txt"); pick(L, "Unterordner", add=True)
            page.keyboard.press("F5"); ok()
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('lokal-a.txt'))")
            check(open(os.path.join(work, "lokal-a.txt")).read() == "AAAA lokal" and open(os.path.join(work, "Unterordner", "innen.txt")).read() == "innen",
                  "Kopieren Lokal → Remote mit Ordner")
            lm = page.evaluate("async () => (await (await (await (await navigator.storage.getDirectory()).getDirectoryHandle('Lokal')).getFileHandle('lokal-a.txt')).getFile()).lastModified")
            check(abs(os.path.getmtime(os.path.join(work, "lokal-a.txt")) * 1000 - lm) < 2, "Änderungszeit übernommen")

            # Maus: Doppelklick öffnet Ordner und „..“, Ziehen kopiert – auch bei vorher nicht markierten Zeilen
            row(R, "Unterordner").dblclick()
            row(R, "innen.txt").wait_for(timeout=4000)
            check(page.input_value(f"{R} .pn-path").endswith("/Unterordner"), "Doppelklick öffnet Ordner (Remote)")
            row(R, "..").dblclick()
            row(R, "lokal-a.txt").wait_for(timeout=4000)
            check(True, "Doppelklick auf „..“ geht zurück")
            row(L, "Unterordner").dblclick()
            row(L, "innen.txt").wait_for(timeout=4000)
            check(True, "Doppelklick öffnet Ordner (Lokal)")
            row(L, "innen.txt").drag_to(page.locator(f"{R} .pn-list"))
            page.wait_for_selector("dialog[open] >> button.primary", timeout=4000); ok()
            row(R, "innen.txt").wait_for(timeout=4000)
            check(open(os.path.join(work, "innen.txt")).read() == "innen", "Ziehen mit der Maus kopiert")
            os.remove(os.path.join(work, "innen.txt"))
            page.click(f"{R} .pn-b[title^='Aktualisieren']")
            row(R, "innen.txt").wait_for(state="detached", timeout=4000)
            row(L, "..").dblclick()
            row(L, "lokal-a.txt").wait_for(timeout=4000)

            # Konflikt: Überspringen
            pick(L, "lokal-a.txt"); page.keyboard.press("F5"); ok()
            page.wait_for_selector("dialog.conflict")
            page.click("dialog.conflict >> text=Überspringen")
            wait_js("!document.querySelector('dialog.xfer')")
            check("übersprungen" in page.text_content("#toast"), "Konfliktabfrage: Überspringen")

            # Fortsetzen: angefangene Datei auf dem Ziel wird ergänzt
            big = bytes(i % 251 for i in range(3 * 1024 * 1024))
            open(os.path.join(work, "gross.bin"), "wb").write(big[:1000000])
            page.click(f"{R} .pn-b[title^='Aktualisieren']")
            pick(L, "gross.bin"); page.keyboard.press("F5"); ok()
            page.click("dialog.conflict >> button:text-is('Fortsetzen')")
            wait_js("!document.querySelector('dialog.xfer')")
            check(open(os.path.join(work, "gross.bin"), "rb").read() == big, "Fortsetzen ergänzt nur den Rest")

            # Remote → Lokal (große Datei mit Fortschritt), danach Inhalt lokal prüfen
            open(os.path.join(work, "vom-server.txt"), "w").write("Server " * 1000)
            page.click(f"{R} .pn-b[title^='Aktualisieren']")
            pick(R, "vom-server.txt"); page.keyboard.press("F5"); ok()
            page.wait_for_selector(f"{L} tr:has(.nm-t:text-is('vom-server.txt'))")
            check(opfs("vom-server.txt") == "Server " * 1000, "Kopieren Remote → Lokal")

            # Replizieren Lokal → Remote: Überzähliges am Ziel wird gelöscht
            open(os.path.join(work, "nur-remote.txt"), "w").write("x")
            page.click(f"{L} .pn-list")
            page.click("button.tb[title='Replizieren']")
            page.wait_for_selector("dialog[open] >> text=Löschen am Ziel: 1")
            page.click("dialog[open] >> button.danger")
            wait_js("!document.querySelector('dialog.xfer')")
            check(not os.path.exists(os.path.join(work, "nur-remote.txt")) and os.path.exists(os.path.join(work, "vom-server.txt")), "Replizieren")

            # Synchronisieren: neuere Remote-Datei kommt nach lokal, Unverändertes bleibt
            time.sleep(1.1)
            open(os.path.join(work, "vom-server.txt"), "w").write("neu vom Server")
            page.click("button.tb[title='Aktuelle Ordner synchronisieren']")
            page.wait_for_selector("dialog[open] >> text=Synchronisieren <<< 1 Dateien")
            ok()
            wait_js("!document.querySelector('dialog.xfer')")
            check(opfs("vom-server.txt") == "neu vom Server", "Synchronisieren (neuere Datei gewinnt)")
            page.click("button.tb[title='Aktuelle Ordner synchronisieren']")
            page.wait_for_selector("#toast >> text=bereits abgeglichen")
            check(True, "Danach sind die Ordner abgeglichen")

            # Remote: Neuer Ordner (F7), Umbenennen (F2), Bearbeiten (F4), Eigenschaften, Suche, Papierkorb
            page.click(f"{R} .pn-list")
            page.keyboard.press("F7"); page.fill("dialog[open] input", "Neu 2026"); ok()
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('Neu 2026'))")
            check(os.path.isdir(os.path.join(work, "Neu 2026")), "Neuer Ordner (F7)")
            pick(R, "lokal-a.txt"); page.keyboard.press("F2"); page.fill("dialog[open] input", "umbenannt.txt"); ok()
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('umbenannt.txt'))")
            check(os.path.exists(os.path.join(work, "umbenannt.txt")), "Umbenennen (F2)")
            pick(R, "umbenannt.txt"); page.keyboard.press("F4")
            page.wait_for_selector("dialog.editor textarea")
            page.fill("dialog.editor textarea", "bearbeitet\nZeile 2")
            page.click("dialog.editor >> button.primary")
            page.wait_for_selector("#toast >> text=gespeichert")
            page.click("dialog.editor >> text=Schließen")
            check(open(os.path.join(work, "umbenannt.txt")).read() == "bearbeitet\nZeile 2", "Bearbeiten im Browser (F4)")
            pick(R, "umbenannt.txt"); page.keyboard.press("Alt+Enter")
            page.wait_for_selector("dialog.props")
            boxes = page.locator("dialog.props .perm-grid input")
            for k in (2, 3, 4, 5, 6, 7, 8):  # rw------- statt rw-r--r--
                if boxes.nth(k).is_checked(): boxes.nth(k).uncheck()
            page.click("dialog.props >> button.primary")
            page.wait_for_selector("#toast >> text=übernommen")
            check(oct(os.stat(os.path.join(work, "umbenannt.txt")).st_mode & 0o777) == "0o600", "Eigenschaften: Rechte setzen")
            page.keyboard.press("Control+f"); page.fill("dialog[open] input", "innen"); ok()
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('innen.txt'))")
            check("Suchergebnisse" in page.input_value(f"{R} .pn-path"), "Dateien suchen (Strg+F)")
            page.keyboard.press("Backspace")
            pick(R, "Neu 2026"); page.keyboard.press("Delete")
            page.click("dialog[open] >> button.primary")
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('Neu 2026'))", state="detached")
            check(os.path.isdir(os.path.join(trash, "Trash", "files", "Neu 2026")), "Löschen in den Papierkorb")
            pick(R, "umbenannt.txt"); page.keyboard.press("Shift+Delete")
            page.click("dialog[open] >> button.danger")
            page.wait_for_selector(f"{R} tr:has(.nm-t:text-is('umbenannt.txt'))", state="detached")
            check(not os.path.exists(os.path.join(work, "umbenannt.txt")), "Endgültig löschen (Umschalt+Entf)")

            # Ziehen & Ablegen Remote → Lokal
            row(R, "gross.bin").drag_to(page.locator(f"{L} .pn-list"))
            ok()
            page.wait_for_selector("dialog.conflict")
            page.click("dialog.conflict >> text=Überschreiben")
            wait_js("!document.querySelector('dialog.xfer')")
            check(opfs("gross.bin", True) == len(big), "Ziehen & Ablegen zwischen den Fenstern")
            page.screenshot(path=os.path.join(ROOT, "test", "e2e_files.png"))

            # Browser ohne Ordnerzugriff (Firefox, Brave ohne Flag): Ablage links, Downloads über den Browser
            ctx2 = b.new_context(ignore_https_errors=True, viewport={"width": 1300, "height": 850}, accept_downloads=True)
            ctx2.add_init_script("delete window.showDirectoryPicker;")
            p2 = ctx2.new_page()
            p2.goto(URL + "/")
            p2.fill("#login-user", "admin"); p2.fill("#login-pass", "geheim123"); p2.click("#login-form button[type=submit]")
            p2.wait_for_selector("#app:not(.hidden)")
            p2.goto(URL + "/#/files")
            p2.wait_for_selector(".pn-hint:has-text('keinen direkten Zugriff')")
            p2.fill(f"{R} .pn-path", work); p2.press(f"{R} .pn-path", "Enter")
            p2.wait_for_selector(f"{R} tr:has(.nm-t:text-is('gross.bin'))")
            up = os.path.join(tempfile.mkdtemp(), "aus-ablage.txt")
            open(up, "w").write("Ablage")
            p2.set_input_files("input[type=file].hidden", up)
            p2.locator(f"{L} tr:has(.nm-t:text-is('aus-ablage.txt'))").click()
            p2.keyboard.press("F5"); p2.click("dialog[open] >> button.primary")
            p2.wait_for_selector(f"{R} tr:has(.nm-t:text-is('aus-ablage.txt'))")
            check(open(os.path.join(work, "aus-ablage.txt")).read() == "Ablage", "Ablage → Remote (ohne Ordnerzugriff)")
            p2.locator(f"{R} tr:has(.nm-t:text-is('vom-server.txt'))").click()
            with p2.expect_download() as dl:
                p2.keyboard.press("F5")
            check(open(dl.value.path()).read() == "neu vom Server", "Remote → Browser-Download (ohne Ordnerzugriff)")
            p2.locator(f"{R} tr:has(.nm-t:text-is('Unterordner'))").click()
            with p2.expect_download() as dl:
                p2.keyboard.press("F5")
            check(dl.value.suggested_filename == "Unterordner.zip", "Ordner als ZIP herunterladen")
            ctx2.close()

            # ---------------- Terminal
            page.goto(URL + "/#/term")
            page.wait_for_selector(".ph >> text=verbunden")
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
            page.fill("input.tc-f", os.path.basename(BIN)[:15])
            time.sleep(1.2)
            check(page.locator("tbody tr", has_text=os.path.basename(BIN)[:15]).count() >= 1, "Prozessliste mit Filter")
            wait_js("[...document.querySelectorAll('img.pi')].some(i => i.complete && i.naturalWidth === 16)")
            check(True, "Prozess-Icons wie RA geladen")

            # ---------------- Verwaltung: Dienste, Registrierung
            page.goto(URL + "/#/services")
            page.wait_for_selector("tbody tr:has-text('Druckwarteschlange')")
            page.click("tbody tr:has-text('Fax')")
            page.click("button:has-text('Starten')")
            page.wait_for_selector("#toast.err:not(.hidden)")
            check("deaktiviert" in page.text_content("#toast"), "deaktivierter Dienst startet nicht, Fehler wird angezeigt")
            errors[:] = [e for e in errors if "status of 400" not in e]  # dieser 400 ist gewollt
            page.click("tbody tr:has-text('Windows Update')")
            page.click("button:has-text('Starten')")
            page.wait_for_selector("tbody tr:has-text('Windows Update') >> text=Wird ausgeführt")
            check(True, "Dienst starten")
            page.goto(URL + "/#/registry")
            page.dblclick(".reg-keys >> text=HKLM")
            wait_js("document.querySelector('.reg-path').value.startsWith('HKLM')")
            check(True, "Registrierung: Schlüssel öffnen")

            # ---------------- alle Ansichten ohne Fehler, hell und dunkel
            page.evaluate("""() => { window.__terr = []; new MutationObserver(() => { const t = document.getElementById('toast');
                if (t.classList.contains('err') && !t.classList.contains('hidden')) window.__terr.push(t.textContent); })
                .observe(document.getElementById('toast'), { attributes: true, childList: true, characterData: true, subtree: true }); }""")
            terr = []
            views = page.evaluate("() => [...document.querySelectorAll('#nav a[data-view]')].map(a => a.dataset.view)")
            for theme in ["light", "dark"]:
                page.evaluate(f"() => {{ localStorage.setItem('oxygen.theme', '{theme}'); }}")
                page.reload()
                page.wait_for_selector("#app:not(.hidden)")
                page.evaluate("""() => { window.__terr = []; new MutationObserver(() => { const t = document.getElementById('toast');
                    if (t.classList.contains('err') && !t.classList.contains('hidden')) window.__terr.push(t.textContent); })
                    .observe(document.getElementById('toast'), { attributes: true, childList: true, characterData: true, subtree: true }); }""")
                for v in views:
                    if v in ("remote", "monitor", "term"):
                        continue
                    page.goto(URL + "/#/" + v)
                    page.wait_for_selector("#main h1")
                    time.sleep(0.15)
                check(page.evaluate("() => document.documentElement.dataset.theme") == theme, f"Erscheinungsbild {theme}")
                terr += page.evaluate("() => window.__terr")
            check(not terr, f"alle {len(views)} Ansichten hell und dunkel ohne Fehlermeldung {terr[:3]}")
            page.evaluate("() => localStorage.removeItem('oxygen.theme')")

            # ---------------- Chat mit dem Benutzer am Rechner (Test-Build antwortet automatisch)
            page.goto(URL + "/#/dialog")
            page.wait_for_selector(".cl-compose textarea")
            page.fill(".cl-compose textarea", "Erste Zeile")
            page.keyboard.press("Shift+Enter")
            page.keyboard.type("zweite Zeile")
            page.keyboard.press("Enter")
            page.wait_for_selector(".cl-msg.local >> text=Verstanden, danke!", timeout=8000)
            mine = page.locator(".cl-msg.mine .cl-text").last.inner_text()
            check(mine == "Erste Zeile\nzweite Zeile", f"Umschalt+Eingabe = neue Zeile, Eingabe = senden ({mine!r})")
            check(page.locator(".cl-msg.mine .cl-state.read").count() == 1, "Lesebestätigung vom Rechner")
            check("am Rechner" in page.locator(".cl-msg.local .cl-who").first.inner_text(), "Antwort als Benutzer am Rechner gekennzeichnet")
            check(page.input_value(".cl-compose textarea") == "", "Eingabefeld nach dem Senden leer")
            # Antwort kommt, während eine andere Seite offen ist: Zähler am Menüpunkt und im Fenstertitel
            page.fill(".cl-compose textarea", "Noch eine Frage")
            page.keyboard.press("Enter")
            page.goto(URL + "/#/procs")
            page.wait_for_selector("#nav [data-view=dialog] .nbadge", timeout=8000)
            check(page.title().startswith("(1)"), f"ungelesene Antwort im Titel ({page.title()})")
            page.goto(URL + "/#/dialog")
            page.wait_for_selector(".cl-new")
            check(page.locator("#nav .nbadge").count() == 0, "Zähler verschwindet beim Lesen")
            # ---------------- Fernsteuerung (der Mauszeiger kommt getrennt vom Bild)
            page.goto(URL + "/#/remote")
            wait_js("document.querySelector('.screen') && document.querySelector('.screen').naturalWidth > 0")
            wait_js("!document.querySelector('.connect')")
            check(True, "Verbinden-Dialog läuft durch und schließt sich")
            wait_js("document.querySelector('.rbar .dot').classList.contains('ok')")
            box = page.locator(".screen").bounding_box()
            page.mouse.move(box["x"] + box["width"] * 0.5, box["y"] + box["height"] * 0.5)
            # Eigener Zeiger: Form des Rechners, vom Browser selbst gezeigt und damit ohne Verzögerung
            wait_js("getComputedStyle(document.querySelector('.screen')).cursor.startsWith('url(')")
            check(True, "Browser zeigt den Mauszeiger des Rechners selbst")
            time.sleep(0.4)
            check(page.locator("canvas.ghost").is_hidden(), "kein doppelter Zeiger bei eigener Bewegung")
            # Zweiter Betrachter: sieht die Bewegung als Zeiger an der echten Stelle
            p3 = ctx.new_page()
            p3.goto(URL + "/#/monitor")
            p3.wait_for_selector("canvas.ghost:not(.hidden)")
            off = p3.evaluate("""() => { const f = document.querySelector('.frame').getBoundingClientRect(), g = document.querySelector('canvas.ghost').getBoundingClientRect();
                return [(g.left - f.left) / f.width, (g.top - f.top) / f.height]; }""")
            check(abs(off[0] - 0.5) < 0.005 and abs(off[1] - 0.5) < 0.005, f"Mausbewegung kommt an (Zeiger beim Zuschauer {off})")
            p3.close()
            # Ein Klick ist sofort im Bild zu sehen, auch bei niedriger Bildrate
            page.mouse.move(box["x"] + box["width"] * 0.4, box["y"] + box["height"] * 0.5)
            page.evaluate("""() => { const i = document.querySelector('.screen'), c = document.createElement('canvas'); c.width = c.height = 1;
                const g = c.getContext('2d', { willReadFrequently: true }); window.__click = 0;
                i.addEventListener('pointerdown', () => { const t = performance.now(); const f = () => { const k = i.naturalWidth / 1280;
                  g.drawImage(i, 22 * k, 22 * k, 1, 1, 0, 0, 1, 1);
                  if (g.getImageData(0, 0, 1, 1).data[0] > 200) window.__click = performance.now() - t; else if (performance.now() - t < 3000) setTimeout(f, 2); }; f(); }, { once: true }); }""")
            page.mouse.down()
            wait_js("window.__click > 0")
            page.mouse.up()
            ms = page.evaluate("() => window.__click")
            check(ms < 250, f"Reaktion auf einen Klick im Bild nach {ms:.0f} ms")
            # AltGr (@ € \\ auf deutscher Tastatur): Browser melden ctrlKey/altKey dabei als false, die Tasten bleiben aber gehalten
            sent = []
            with page.expect_websocket(lambda w: "/api/remote/input" in w.url) as wsi:
                page.goto(URL + "/#/dashboard"); page.goto(URL + "/#/remote")
            wsi.value.on("framesent", lambda f: sent.append(json.loads(f)) if f.startswith("{") else None)
            wait_js("document.querySelector('.rbar .dot') && document.querySelector('.rbar .dot').classList.contains('ok')")
            page.focus(".screen")
            sent.clear()
            page.evaluate("""() => { const i = document.querySelector('.screen');
                const ev = (t, code, key, o) => i.dispatchEvent(new KeyboardEvent(t, { code, key, bubbles: true, cancelable: true, ...o }));
                const g = { modifierAltGraph: true };
                ev('keydown', 'ControlLeft', 'Control', { ctrlKey: true }); ev('keydown', 'AltRight', 'AltGraph', g);
                ev('keydown', 'KeyQ', '@', g); ev('keyup', 'KeyQ', '@', g);
                ev('keyup', 'ControlLeft', 'Control', g); ev('keyup', 'AltRight', 'AltGraph', {}); }""")
            time.sleep(0.4)
            keys = [m["t"] + ":" + m["c"] for m in sent if m["t"] in ("kd", "ku")]
            check(keys == ["kd:ControlLeft", "kd:AltRight", "kd:KeyQ", "ku:KeyQ", "ku:ControlLeft", "ku:AltRight"], f"AltGr bleibt bis nach dem Zeichen gedrückt {keys}")
            wait_js("document.querySelector('.screen').naturalWidth > 0")
            wait_js("!document.querySelector('.connect')")
            box = page.locator(".screen").bounding_box()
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
            # Skalierung: Strecken füllt den ganzen Bereich, Einpassen behält das Seitenverhältnis
            geo = """() => { const s = document.querySelector('.stage').getBoundingClientRect(), f = document.querySelector('.frame').getBoundingClientRect();
                return [Math.round(s.width), Math.round(s.height), Math.round(f.width), Math.round(f.height)]; }"""
            page.click("button[title^='Skalierung']"); page.click(".menu .mi:has-text('Strecken')")
            g = page.evaluate(geo)
            check(g[0] == g[2] and g[1] == g[3], f"Strecken füllt den Bereich {g}")
            page.click("button[title^='Skalierung']"); page.click(".menu .mi:has-text('Einpassen')")
            g = page.evaluate(geo)
            check(abs(g[2] / g[3] - 1280 / 800) < 0.01 and (g[2] == g[0] or g[3] == g[1]), f"Einpassen mit Seitenverhältnis {g}")
            # Auflösung anpassen (4. Option): Der Rechner folgt der Fenstergröße und kehrt danach zurück
            def remote_size():
                return page.evaluate("() => fetch('/api/me').then(r => r.json()).then(j => [j.features.screens.w, j.features.screens.h])")
            def wait_size(want):
                t = time.time()
                while remote_size() != want and time.time() - t < 6:
                    time.sleep(0.1)
                return remote_size() == want
            page.click("button[title^='Skalierung']")
            labels = page.locator(".menu .mi").all_inner_texts()
            check(len(labels) == 4 and labels[3] == "Auflösung anpassen", f"vier Skalierungen {labels}")
            page.click(".menu .mi:has-text('Auflösung anpassen')")
            page.set_viewport_size({"width": 860, "height": 720})
            st = page.evaluate(geo)
            check(wait_size([800, 600]), f"kleines Fenster {st[:2]}: Rechner auf {remote_size()}")
            page.set_viewport_size({"width": 1960, "height": 1200})
            check(wait_size([1600, 900]), f"großes Fenster {page.evaluate(geo)[:2]}: Rechner auf {remote_size()}")
            wait_js("document.querySelector('.screen').naturalWidth === 1600 && document.querySelector('.frame').clientWidth === 1600", 10)
            check(True, "danach wird 1:1 angezeigt")
            page.click("button[title^='Skalierung']"); page.click(".menu .mi:has-text('Einpassen')")
            check(wait_size([1280, 800]), f"andere Skalierung stellt die Windows-Einstellung wieder her {remote_size()}")
            page.set_viewport_size({"width": 1300, "height": 850})
            time.sleep(1)
            # Whiteboard: Strich erscheint im übertragenen Bild (für alle Zuschauer)
            page.click("button[title^='Whiteboard']")
            box = page.locator(".frame").bounding_box()
            x0, y0 = box["x"] + box["width"] * 0.3, box["y"] + box["height"] * 0.4
            page.mouse.move(x0, y0); page.mouse.down()
            for i in range(1, 25):
                page.mouse.move(x0 + i * 10, y0)
            page.mouse.up()
            time.sleep(1.5)
            red = page.evaluate("""() => { const i = document.querySelector('.screen'); const c = document.createElement('canvas');
                c.width = i.naturalWidth; c.height = i.naturalHeight; const g = c.getContext('2d'); g.drawImage(i, 0, 0);
                const y = Math.round(c.height * 0.4), d = g.getImageData(0, y - 3, c.width, 7).data; let n = 0;
                for (let k = 0; k < d.length; k += 4) if (d[k] > 200 && d[k + 1] < 140 && d[k + 2] < 140) n++; return n; }""")
            check(red > 50, f"Whiteboard-Strich im Bild ({red} rote Bildpunkte)")
            page.click("button[title^='Alle Zeichnungen löschen']")
            page.keyboard.press("Escape")
            check(not page.evaluate("() => document.querySelector('.stage').classList.contains('drawing')"), "Esc beendet das Zeichnen")
            # Auflösung des Rechners ändern; nach dem Ende der Fernsteuerung stellt der Agent sie zurück
            page.click("button[title='Optionen']")
            wait_js("document.querySelector('.menu select[aria-label=Bildschirmauflösung]') && !document.querySelector('.menu select[aria-label=Bildschirmauflösung]').disabled")
            # Aufnahme und Übertragung selbst umschalten
            wait_js("document.querySelector('.menu select[aria-label=Aufnahme] option').textContent.includes('DXGI')")
            page.select_option(".menu select[aria-label=Aufnahme]", "gdi")
            wait_js("document.querySelector('.screen').dataset.src.includes('capture=gdi')")
            time.sleep(0.5)
            check(page.evaluate("() => fetch('/api/me').then(r => r.json()).then(j => j.features.capture)") == "GDI", "Aufnahme auf GDI umgeschaltet")
            page.click("button[title='Optionen']")
            page.select_option(".menu select[aria-label=Aufnahme]", "auto")
            page.click("button[title='Optionen']")
            page.select_option(".menu select[aria-label=Übertragung]", "full")
            wait_js("document.querySelector('.screen').dataset.src.includes('full=1') && document.querySelector('.screen').naturalWidth > 0")
            check(True, "Übertragung auf ganze Bilder umgeschaltet")
            page.select_option(".menu select[aria-label=Übertragung]", "tiles")
            wait_js("!document.querySelector('.screen').dataset.src.includes('full=1')")
            wait_js("document.querySelector('.menu select[aria-label=Bildschirmauflösung]') && !document.querySelector('.menu select[aria-label=Bildschirmauflösung]').disabled")
            page.select_option(".menu select[aria-label=Bildschirmauflösung]", "1024x768")
            wait_js("document.querySelector('.screen').naturalWidth > 0 && Math.abs(document.querySelector('.screen').naturalWidth / document.querySelector('.screen').naturalHeight - 4 / 3) < 0.01", 10)
            check(True, "Auflösung 1024 × 768 eingestellt")
            # Host-Bildschirmüberwachung: auch als Admin nur ansehen (serverseitig erzwungen)
            page.goto(URL + "/#/monitor")
            page.wait_for_selector(".rbar >> text=Überwachung – nur ansehen")
            time.sleep(1)
            check(page.is_disabled("button[title='Strg+Alt+Entf senden']"), "Host-Bildschirmüberwachung ohne Eingaben")
            sc = page.evaluate("() => fetch('/api/me').then(r => r.json()).then(j => j.features.screens)")
            check(sc["w"] == 1280 and sc["h"] == 800, f"Auflösung nach der Fernsteuerung zurückgesetzt {sc}")
            page.screenshot(path=os.path.join(ROOT, "test", "e2e_remote.png"))

            check(not errors, f"keine JS-Fehler {errors}")
            b.close()
    finally:
        agent.terminate()
        shutil.rmtree(work, ignore_errors=True)
    audit = open(os.path.join(data, "audit.log")).read()
    ev = [json.loads(l) for l in audit.splitlines() if l.strip()]
    check(any(e["action"] == "remote.start" and e["user"].endswith("admin") and e["detail"].get("viewOnly") == "true" for e in ev),
          "Überwachung als Admin im Audit als nur ansehen")
    for a in ["login.fail", "login.ok", "logout", "files.upload", "files.mkdir", "files.rename", "files.download",
              "files.delete", "term.start", "remote.start"]:
        check(f'"action":"{a}"' in audit, f"Audit enthält {a}")
    check("geheim123" not in audit and "gast123" not in audit, "keine Passwörter im Audit-Log")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
