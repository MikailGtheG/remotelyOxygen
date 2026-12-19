"""Anmeldeseite prüfen, ohne Konten oder Kennwörter zu verwenden.

python3 test/login_start.py             # Browser mit simulierten Antworten
python3 test/login_start.py --port 16500  # lokaler Testagent mit HTTPS
"""
import argparse
import json
import shutil
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import TimeoutError as BrowserTimeout, sync_playwright

WEB = Path(__file__).resolve().parents[1] / "web"
METHODS = "/auth/methods"
PRIVATE = ("/api/me", "/api/sys/info")
JSON = "application/json"


def diagnose(status, methods, errors, visible):
    if "modul" in errors:
        return "JavaScript-Modul fehlt oder hat falschen MIME-Typ"
    for path in PRIVATE:
        if path in status and status[path][0] != 401:
            return f"{path} liefert ohne Sitzung HTTP {status[path][0]} statt 401"
    if errors and METHODS not in status:
        return "JavaScript-Fehler vor dem Abruf der Anmeldemethoden"
    if METHODS not in status:
        return "Kein Aufruf von /auth/methods. Modulimporte und Sitzungsabfragen prüfen."
    code, mime = status[METHODS]
    if code != 200:
        return f"/auth/methods liefert HTTP {code} statt 200"
    if JSON not in mime:
        return "/auth/methods muss Content-Type application/json liefern"
    if not isinstance(methods, dict) or not isinstance(methods.get("password"), bool):
        return "Kein gültiges JSON-Objekt mit booleschem Feld password"
    if not methods["password"]:
        return "Kennwortanmeldung deaktiviert. Konfiguration des Testagenten prüfen."
    if errors:
        return "JavaScript-Fehler beim Start oder fehlerhaftes Modul"
    if not visible:
        return "Kennwortanmeldung aktiv, aber Eingabefeld unsichtbar"
    return ""


def check(browser, port, scenario):
    base = f"https://127.0.0.1:{port or 16500}"
    ctx = browser.new_context(ignore_https_errors=True, service_workers="block")
    page = ctx.new_page()
    status, errors, responses = {}, [], {}
    page.on("pageerror", lambda _: errors.append("js"))

    if not port and scenario == "aktiv":
        page.on("pageerror", lambda e: print("JavaScript:", e.message[:250]))
        page.on("requestfailed", lambda r: print("Ladefehler:", urlsplit(r.url).path, r.failure))
        page.on("console", lambda m: print("Browser:", m.text[:200]) if m.type == "error" else None)

    def route(r):
        req = r.request
        path = urlsplit(req.url).path
        if not req.url.startswith(base + "/") or req.method != "GET":
            return r.abort()
        if port:
            return r.continue_()
        if path in PRIVATE:
            if scenario == "fehlende Systeminfo" and path.endswith("/info"):
                return r.fulfill(status=404, body="")
            return r.fulfill(status=401, body="")
        if path == METHODS:
            if scenario == "fehlende Methode":
                return r.fulfill(status=404, body="")
            mime = "text/plain" if scenario == "Text" else JSON
            return r.fulfill(content_type=mime, body=json.dumps({"password": scenario != "inaktiv"}))
        if path.startswith("/img/"):
            return r.fulfill(status=204, body="")
        if path == "/":
            return r.fulfill(body=(WEB / "index.html").read_bytes(), content_type="text/html; charset=utf-8")
        if path.startswith(("/js/", "/css/", "/vendor/")):
            if path.endswith(".mjs") and scenario == "ohne Module":
                return r.fulfill(status=404, body="")
            if path.endswith(".mjs") and scenario == "falscher Modultyp":
                return r.fulfill(content_type="text/plain", body="")
            file = (WEB / path[1:]).resolve()
            if WEB in file.parents and file.is_file():
                return r.fulfill(body=file.read_bytes(), content_type="text/javascript" if path.endswith((".js", ".mjs")) else "text/css")
        return r.fulfill(status=404, body="")

    modules = set()

    def record(response):
        path = urlsplit(response.url).path
        if path.endswith((".js", ".mjs")):
            modules.add(path)
        if path in (*PRIVATE, METHODS):
            status[path] = (response.status, response.headers.get("content-type", ""))
            responses[path] = response
        if path.endswith((".js", ".mjs")) and (
            response.status >= 400 or response.headers.get("content-type", "").split(";")[0].strip().lower()
            not in ("text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript")
        ):
            errors.append("modul")
            if path in ("/vendor/xterm/xterm.mjs", "/vendor/xterm/addon-fit.mjs"):
                print("Modul prüfen:", path, response.status)

    page.route("**/*", route)
    page.on("response", record)
    page.on("requestfailed", lambda r: errors.append("modul") if urlsplit(r.url).path.endswith((".js", ".mjs")) else None)
    try:
        page.goto(base + "/", wait_until="commit" if port else "networkidle", timeout=15000)
        field = page.locator("#login-user")
        if port or scenario == "aktiv":
            try:
                field.wait_for(state="visible", timeout=15000 if port else 2500)
            except BrowserTimeout:
                print("Anmeldefeld blieb verborgen. Geladene Module:", len(modules))
        if scenario == "aktiv" and not status:
            print("Seite:", page.title(), page.url, "Skripte:", page.locator("script").count())
        methods = None
        if METHODS in responses and status[METHODS][0] == 200:
            try:
                methods = responses[METHODS].json()
            except (ValueError, UnicodeError):
                pass
        result = diagnose(status, methods, errors, field.is_visible())
        print(scenario, {k: v[0] for k, v in status.items()}, result or "Anmeldefeld sichtbar")
        return result
    finally:
        ctx.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int)
    args = parser.parse_args()
    if args.port is not None and not 1 <= args.port <= 65535:
        parser.error("Port außerhalb des gültigen Bereichs")
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=shutil.which("google-chrome") or shutil.which("chromium"))
        try:
            if args.port:
                return int(bool(check(browser, args.port, "Testagent")))
            for case, expected in [
                ("ohne Module", "JavaScript-Modul"), ("falscher Modultyp", "JavaScript-Modul"),
                ("aktiv", ""), ("inaktiv", "Kennwortanmeldung deaktiviert"),
                ("Text", "Content-Type"), ("fehlende Methode", "HTTP 404"),
                ("fehlende Systeminfo", "/api/sys/info"),
            ]:
                result = check(browser, None, case)
                if (not expected and result) or (expected and expected not in result):
                    raise SystemExit(f"Unerwartetes Ergebnis bei {case}")
        finally:
            browser.close()


if __name__ == "__main__":
    raise SystemExit(main())
