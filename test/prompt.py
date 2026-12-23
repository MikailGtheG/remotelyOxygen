#!/usr/bin/env python3
"""Anmeldeangebot in der Fernsteuerung: erscheint bei einer Windows-Kennwortabfrage und meldet mit dem eigenen Konto an."""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time

from playwright.sync_api import sync_playwright

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PORT = 24613
URL = f"https://127.0.0.1:{PORT}"
failed = 0


def check(ok, text):
    global failed
    failed += not ok
    print("OK  " if ok else "FAIL", text)


def run(pw, binary, kind, fn):
    data = tempfile.mkdtemp(prefix="oxyprompt-")
    subprocess.run([binary, "-data", data, "-init"], check=True, capture_output=True)
    env = dict(os.environ, OXY_TEST_PROMPT=kind, OXY_TEST_USERS=r"admin:geheim123:S-1-5-32-544;TEST\admin:geheim123:S-1-5-32-544")
    agent = subprocess.Popen([binary, "-data", data, "-listen", f"127.0.0.1:{PORT}"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    browser = pw.chromium.launch(executable_path="/usr/bin/google-chrome", args=["--no-sandbox"])
    try:
        time.sleep(1)
        page = browser.new_context(ignore_https_errors=True, viewport={"width": 1200, "height": 760}).new_page()
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.goto(URL)
        page.wait_for_selector("#login-user", state="visible")
        page.fill("#login-user", "admin")
        page.fill("#login-pass", "geheim123")
        page.click("#login-form button[type=submit]")
        page.wait_for_selector("#nav a[data-view=remote]")
        page.click("#nav a[data-view=remote]")
        page.wait_for_selector(".offer:not(.hidden)", timeout=8000)
        fn(page)
        check(not errors, f"{kind}: keine JS-Fehler {errors}")
    finally:
        browser.close()
        agent.terminate()
        agent.wait()
    with open(os.path.join(data, "audit.log")) as f:
        log = f.read()
    shutil.rmtree(data, ignore_errors=True)
    check("geheim123" not in log, f"{kind}: kein Kennwort im Protokoll")
    return [json.loads(x)["action"] for x in log.splitlines() if x.strip()]


def click(page):
    check("Am Rechner als TEST\\admin anmelden?" in page.inner_text(".offer"), "Angebot nennt das eigene Konto")
    check(page.locator(".offer input").count() == 0, "Kennwort aus der Anmeldung genügt")
    time.sleep(2.5)
    page.screenshot(path=os.path.join(ROOT, "test", "e2e_prompt.png"))
    check(page.evaluate("() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage)").find("geheim123") < 0, "Kennwort nicht im Browserspeicher")
    page.click(".offer button.primary")
    page.wait_for_selector(".offer", state="hidden", timeout=5000)


def reload(page):
    page.reload()
    page.wait_for_selector(".offer:not(.hidden) input[type=password]", timeout=8000)
    check(True, "nach dem Neuladen fragt das Angebot nach dem Kennwort")
    page.fill(".offer input", "falsch")
    page.click(".offer button.primary")
    page.wait_for_selector("#toast.err", timeout=5000)
    check("falsch" in page.inner_text("#toast") and page.locator(".offer").is_visible(), "falsches Kennwort wird abgelehnt")
    page.fill(".offer input", "geheim123")
    page.click(".offer button.primary")
    page.wait_for_selector(".offer", state="hidden", timeout=5000)


def pin(page):
    check("PIN" in page.inner_text(".offer") and page.locator(".offer button.primary").count() == 0, "bei PIN nur ein Hinweis")


def main():
    with sync_playwright() as pw:
        with tempfile.TemporaryDirectory() as tmp:
            binary = os.path.join(tmp, "oxy")
            subprocess.run(["go", "build", "-tags", "oxyfake", "-o", binary, "./cmd/oxygen-agent"], cwd=ROOT, check=True)
            check("remote.signin" in run(pw, binary, "password", click), "Anmeldung am Rechner im Protokoll")
            check("remote.signin.fail" in run(pw, binary, "password", reload), "Fehlversuch im Protokoll")
            run(pw, binary, "pin", pin)
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
