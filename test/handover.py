#!/usr/bin/env python3
"""Übergang Windows-Anmeldung → Desktop und Remotedesktop: Die Fernsteuerung läuft ohne neue Anmeldung weiter."""
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time

from playwright.sync_api import sync_playwright

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PORT = 24614
URL = f"https://127.0.0.1:{PORT}"
failed = 0


def check(ok, text):
    global failed
    failed += not ok
    print("OK  " if ok else "FAIL", text)


def login(page):
    page.goto(URL)
    page.wait_for_selector("#login-user", state="visible")
    page.fill("#login-user", "admin")
    page.fill("#login-pass", "geheim123")
    page.click("#login-form button[type=submit]")


def main():
    tmp = tempfile.mkdtemp(prefix="oxyhand-")
    binary, data, state = (os.path.join(tmp, x) for x in ("oxy", "data", "state"))
    subprocess.run(["go", "build", "-tags", "oxyfake", "-o", binary, "./cmd/oxygen-agent"], cwd=ROOT, check=True)
    os.mkdir(state)
    subprocess.run([binary, "-data", data, "-init"], check=True, capture_output=True)
    env = dict(os.environ, OXY_TEST_USERS=r"admin:geheim123:S-1-5-32-544;TEST\admin:geheim123:S-1-5-32-544")
    quiet = dict(stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    args = [binary, "-data", data, "-listen", f"127.0.0.1:{PORT}"]
    gate = subprocess.Popen(args + ["-signin", state], env=env, **quiet)
    user = None
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path="/usr/bin/google-chrome", args=["--no-sandbox"])
        try:
            time.sleep(1)
            page = browser.new_context(ignore_https_errors=True, viewport={"width": 1200, "height": 760}).new_page()
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            login(page)
            page.wait_for_selector(".securebar:not(.hidden):has-text('Windows-Anmeldebildschirm')")
            page.wait_for_selector(".connect", state="hidden")
            check(page.locator("#nav a[data-view=files]").count() == 0, "am Anmeldebildschirm nur Fernsteuerung")
            page.evaluate("() => { window.oxyRoot = document.querySelector('.remote'); }")
            time.sleep(1)

            gate.send_signal(signal.SIGUSR1)
            page.wait_for_selector(".connect:not(.hidden) >> text=Desktop laden", timeout=3000)
            check(page.locator("canvas.still:not(.hidden)").count() == 1, "letztes Bild bleibt stehen")
            time.sleep(0.4)
            page.screenshot(path=os.path.join(ROOT, "test", "e2e_handover.png"))

            user = subprocess.Popen(args, env=dict(env, OXY_TEST_SOCKET=os.path.join(state, "secure.sock")), **quiet)
            start = time.time()
            page.wait_for_selector("#nav a[data-view=files]", state="attached", timeout=10000)
            page.wait_for_selector(".connect", state="hidden", timeout=10000)
            check(time.time() - start < 6, f"Übergabe in {time.time() - start:.1f} s")
            gate.wait(5)
            check(page.locator("#login").is_hidden(), "keine neue Anmeldung nötig")
            check(page.evaluate("() => document.querySelector('.remote') === window.oxyRoot"), "Ansicht bleibt stehen")
            check(page.locator("#nav a[data-view=remote].active").count() == 1 and page.url.endswith("#/remote"), "Menü zeigt die Fernsteuerung")
            check(page.locator(".securebar:not(.hidden)").count() == 0, "Hinweis auf den Anmeldebildschirm weg")
            page.wait_for_function("() => document.querySelector('img.screen').naturalWidth > 0 && document.querySelector('canvas.still').classList.contains('hidden')")
            check(page.locator(".dot.ok").count() == 1 or page.wait_for_selector(".dot.ok") is not None, "Bild und Eingabe laufen weiter")
            page.click("img.screen")

            # Remotedesktop übernimmt die Sitzung und gibt sie zurück
            user.send_signal(signal.SIGUSR2)
            page.wait_for_selector(".securebar:not(.hidden):has-text('Remotedesktop')", timeout=3000)
            page.wait_for_function("() => { const i = document.querySelector('img.screen'); return Math.abs(i.clientWidth / i.clientHeight - 4 / 3) < 0.02; }", timeout=5000)
            check(True, "Bildmaße folgen dem Bildschirm am Gerät")
            check(page.locator(".dot.ok").count() == 1, "weiter bedienbar")
            page.screenshot(path=os.path.join(ROOT, "test", "e2e_away.png"))
            user.send_signal(signal.SIGUSR2)
            page.wait_for_selector(".securebar", state="hidden", timeout=3000)
            check(True, "Hinweis verschwindet mit der Rückkehr")

            # Abmelden bei Windows: Agent weg, Anmeldebildschirm übernimmt, Sitzungen sind verloren
            user.kill(); user.wait()
            page.wait_for_selector(".connect:not(.hidden) >> text=Verbindung unterbrochen", timeout=5000)
            shutil.rmtree(state); os.mkdir(state)
            gate = subprocess.Popen(args + ["-signin", state], env=env, **quiet)
            page.wait_for_selector(".securebar:not(.hidden):has-text('Windows-Anmeldebildschirm')", timeout=10000)
            page.wait_for_selector(".connect", state="hidden", timeout=10000)
            check(page.locator("#login").is_hidden() and page.locator("#nav a[data-view=files]").count() == 0, "zurück am Anmeldebildschirm ohne neue Eingabe")
            check(not errors, f"keine JS-Fehler {errors}")
        finally:
            browser.close()
            for p in (gate, user):
                if p and p.poll() is None:
                    p.kill()
    shutil.rmtree(tmp, ignore_errors=True)
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
