# Architektur von remotelyOxygen

remotelyOxygen ist eine quelloffene Fernwartung im Browser für Windows und Linux. Funktional orientiert sie sich an RemotelyAnywhere 12, technisch ist sie eine Neuentwicklung, ohne Code, Grafiken oder Texte aus RemotelyAnywhere.

## Bausteine

```
┌──────────────┐  HTTPS + WebSocket   ┌─────────────────────────────────────────────┐
│   Browser    │ ───────────────────► │ oxygen-agent  (ein Binary pro Rechner)      │
│ (Web-UI, ein-│                      │                                             │
│  gebettet im │                      │  web      Router, Sitzungen, CSP, UI        │
│  Agent)      │                      │  auth     Windows-Konto · OIDC · Rollen     │
└──────────────┘                      │  remote   Bild (MJPEG) + Eingabe (WS)       │
       │                              │  files    Dateiverwaltung                   │
       │ (Phase 4)                    │  term     PTY (Linux) · ConPTY (Windows)    │
       ▼                              │  sys      Prozesse, Dienste, Systeminfo     │
┌──────────────┐  ausgehende WSS      │  audit    Protokoll aller Aktionen          │
│ oxygen-server│ ◄─────────────────── │                                             │
│ (optional,   │   Agent verbindet    └─────────────────────────────────────────────┘
│  zentral)    │   sich selbst
└──────────────┘
```

### Betriebsarten

| Betriebsart | Erreichbarkeit | Phase |
|---|---|---|
| **Direkt** | Browser → `https://rechner:2000` (LAN, VPN, Portfreigabe) | 1 |
| **Zentral** | Agent baut ausgehend eine WSS-Verbindung zum eigenen `oxygen-server` auf. Der Browser spricht nur mit dem Server, der die Anfragen an den Agenten tunnelt. Keine Portfreigaben am Rechner nötig. | 4 |

Beide Arten können gleichzeitig aktiv sein. Damit der zentrale Betrieb später ohne Umbau möglich ist, hängt der HTTP-Handler des Agenten nicht an einem TCP-Port, sondern an einem `net.Listener`. Der Server liefert später einen virtuellen Listener über die getunnelte Verbindung.

### Prozesse auf Windows (Phase 2)

```
oxygen-agent  (Windows-Dienst, SYSTEM, Session 0)
  │  HTTPS-Port, Anmeldung, Dateien, Terminal, Systemverwaltung
  │
  └─► oxygen-agent -role session   (SYSTEM-Token, aber in der Konsolensitzung des Benutzers)
        Bildschirm, Maus, Tastatur, Zwischenablage, Ton
        kann zwischen Desktop "Default" und "Winlogon" wechseln
        → Sperrbildschirm, Anmeldemaske und UAC-Dialoge sind bedienbar
```

Ein Dienst in Session 0 kann den Bildschirm des Benutzers weder sehen noch bedienen. Deshalb startet der Dienst bei jedem Sitzungswechsel (`WTSGetActiveConsoleSessionId`) einen Sitzungs-Helfer: Er dupliziert sein eigenes Token, setzt `TokenSessionId` und ruft `CreateProcessAsUser` auf. Dienst und Helfer sprechen über eine lokale Verbindung, die mit einem Einmal-Geheimnis gesichert ist. Das Geheimnis wird über die Standardeingabe übergeben und nie auf die Platte geschrieben.

In **Phase 1** läuft der Agent noch als Prozess im Benutzerkontext (Aufgabenplanung bei Anmeldung). Fernsteuerung funktioniert dann auf dem normalen Desktop, aber nicht auf Sperrbildschirm und UAC.

## Technik-Entscheidungen

| Entscheidung | Begründung |
|---|---|
| **Go, nur Standardbibliothek** | Speichersicher, ein statisches Binary pro Plattform, kein CGO. Jede fremde Abhängigkeit ist Angriffsfläche in der Lieferkette, deshalb grundsätzlich keine. Windows-APIs werden direkt über `syscall` angesprochen. |
| **Ausnahme: xterm.js (MIT)** | Ein korrekter VT-Terminal-Renderer ist zu aufwendig und fehleranfällig für einen Eigenbau. Die Bibliothek liegt fest versioniert unter `web/vendor/` (mit Lizenz) und wird nicht zur Laufzeit nachgeladen. |
| **Web-UI ohne Build-Schritt** | ES-Module, kein Bundler, kein npm zur Laufzeit. Der ausgelieferte Code ist genau der Code im Repo und damit nachprüfbar. |
| **Bild: MJPEG**, später H.264 per WebCodecs | MJPEG läuft überall und hat geringe Latenz. Unveränderte Bilder werden nicht neu gesendet. |
| **Eingabe: Scancodes** | Der Browser schickt `KeyboardEvent.code`, der Agent tippt Scancodes. Damit gilt das Tastaturlayout des entfernten Rechners (ß, ü, AltGr). |

## Schnittstellen (Phase 1)

Alle Pfade unter `/api/` erfordern eine Sitzung. Schreibende Aufrufe brauchen zusätzlich den Header `X-Oxygen-CSRF` und den eigenen `Origin`.

| Pfad | Methode | Rolle | Zweck |
|---|---|---|---|
| `/auth/login` | POST | – | Windows-Konto (Benutzer + Passwort) |
| `/auth/oidc/start`, `/auth/oidc/callback` | GET | – | OIDC (Authorization Code + PKCE) |
| `/auth/logout` | POST | angemeldet | Abmelden |
| `/api/me` | GET | angemeldet | Benutzer, Rolle, CSRF-Token, Fähigkeiten |
| `/api/sys/info` | GET | view | Rechnername, OS, Laufzeit, CPU, Speicher |
| `/api/sys/procs` | GET | admin | Prozessliste |
| `/api/sys/kill` | POST | admin | Prozess beenden |
| `/api/files/list`, `/download` | GET | admin | Verzeichnis lesen, Datei laden |
| `/api/files/upload`, `/mkdir`, `/rename`, `/delete` | POST | admin | Dateien ändern |
| `/api/term` | WS | admin | Terminal |
| `/api/remote/stream` | GET (MJPEG) | view | Bildschirm |
| `/api/remote/input` | WS | admin | Maus/Tastatur |

## Verzeichnisstruktur

```
cmd/oxygen-agent/     Einstiegspunkt
internal/config/      Konfiguration, Zertifikat
internal/auth/        Sitzungen, CSRF, Rollen, Windows-Anmeldung, OIDC, Drosselung
internal/audit/       Audit-Protokoll (JSON Lines)
internal/wsock/       WebSocket (RFC 6455)
internal/desktop/     Bildschirmaufnahme und Eingabe (Windows, Test-Desktop)
internal/remote/      HTTP/WS-Handler der Fernsteuerung
internal/files/       Dateiverwaltung
internal/term/        Terminal (PTY/ConPTY)
internal/sys/         Prozesse, Systeminfo
internal/web/         Router, Middleware, eingebettete Oberfläche
web/                  Oberfläche (HTML, CSS, JS, vendor/)
docs/                 Architektur, Sicherheit
```

### Monitore

Angemeldete Benutzer mit Rolle view oder admin können über GET `/api/remote/monitors` die Anordnung abrufen. Beispiel für einen links neben dem Hauptbildschirm stehenden Monitor im virtuellen Desktop:

```json
[{"id":"1280-0-1920x1080-9ed9fa1a23a1755b8b139cd1","x":1280,"y":0,"width":1920,"height":1080,"primary":true},{"id":"0-0-1280x1024-9ed9fa1a23a1755b8b139cd1","x":0,"y":0,"width":1280,"height":1024,"primary":false}]
```

Die ID ist ein undurchsichtiger Wert für die aktuelle Anordnung. Sie enthält keine Hardwarekennung. Bei unveränderter Geometrie lässt sich ein Austausch gleich großer Geräte nicht erkennen. Die zurückgegebene ID als Parameter `monitor` sowohl an GET `/api/remote/stream` als auch beim WebSocket-Handshake `/api/remote/input` übergeben. Bildkoordinaten relativ zum gewählten Ausschnitt senden. Ohne Parameter bleibt der virtuelle Desktop ausgewählt. Bei HTTP 409 oder einem Wechsel der Geometrie die Liste neu laden. Die Auswahl ist eine Ansicht und keine Berechtigungsgrenze. Einladungen erhalten keinen neuen Zugriff auf die Inventarliste.
