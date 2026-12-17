# remotelyOxygen

**Moderne, quelloffene Fernwartung im Browser** für Windows und Linux: Fernsteuerung, Dateien, Terminal und Systemverwaltung. Funktional orientiert an RemotelyAnywhere, technisch eine Neuentwicklung mit Sicherheit als Grundlage.

- **Ein Binary pro Rechner**, geschrieben in Go, nur mit der Standardbibliothek, ohne CGO und ohne Laufzeit-Abhängigkeiten.
- **Im Browser** (Chrome, Brave, Edge, Firefox): keine Plugins, kein ActiveX, kein Java.
- **Anmeldung** mit Windows-Konto oder per OIDC/SSO (z. B. Authentik), Rollen `admin` und `view`.
- **Sicher ab Werk:** TLS 1.2+/1.3, strenge CSP, CSRF- und Origin-Schutz, Login-Drosselung, Audit-Log. Details in [docs/SICHERHEIT.md](docs/SICHERHEIT.md).

Lizenz: [AGPL-3.0](LICENSE)

## Stand (Phase 1)

| Funktion | Windows | Linux |
|---|---|---|
| Anmeldung mit Windows-Konto (Gruppen-SID → Rolle) | ✅ | – |
| Anmeldung per OIDC (Code + PKCE, RS256/ES256, Gruppen → Rolle) | ✅ | ✅ |
| Fernsteuerung: Live-Bild, Maus inkl. Ziehen/Mausrad, Tastatur (Scancodes, Layout des Zielrechners) | ✅ | Phase 3 (X11) |
| Fernsteuerung nur ansehen (Rolle `view`) | ✅ | Phase 3 |
| Dateitransfer wie RA: zwei Fenster (Lokal / Remote), Kopieren/Verschieben (F5/F6) inkl. Ordnern, Fortsetzen abgebrochener Übertragungen, Konfliktabfrage, Replizieren, Ordner synchronisieren, Ziehen & Ablegen, Suchen, Muster-Auswahl, Textdateien bearbeiten, Eigenschaften/Attribute, Papierkorb | ✅ | ✅ |
| Lokale Seite mit echten Ordnern (File System Access: Edge, Chrome; Brave per `brave://flags/#file-system-access-api`), sonst Ablage + Browser-Download (Ordner als ZIP) | ✅ | ✅ |
| Host-Bildschirmüberwachung (auch Admins bewusst nur ansehen, serverseitig erzwungen) | ✅ | Phase 3 |
| Terminal: PowerShell/cmd (ConPTY), Bash/sh (PTY) | ✅ | ✅ |
| Prozesse anzeigen und beenden (systemkritische sind gesperrt) | ✅ | ✅ |
| Systeminfo (OS, Laufzeit, CPU, RAM) | ✅ | ✅ |
| Audit-Log (JSON Lines) aller Anmeldungen und Änderungen | ✅ | ✅ |

## Roadmap

| Phase | Inhalt |
|---|---|
| **1** ✅ | Agent, Anmeldung (Windows-Konto, OIDC), Rollen, Fernsteuerung, Dateien, Terminal, Prozesse, Audit |
| **2** | Windows-Dienst (SYSTEM) + Sitzungs-Helfer → Sperrbildschirm, Anmeldemaske, UAC bedienbar. Terminal/Dateien mit dem Token des angemeldeten Kontos. Dienste, Ereignisanzeige, Neustart/Herunterfahren. Zwischenablage, Chat, Hinweis an den lokalen Benutzer bei Verbindung |
| **3** | Ton (Audio-Übertragung), Linux-Fernsteuerung (X11, später Wayland), Linux-Konten (PAM), mehrere Monitore einzeln, H.264 über WebCodecs |
| **4** | `oxygen-server`: zentraler Server, Agents verbinden sich ausgehend (keine Portfreigaben), Geräteübersicht, Gruppen |
| **5** | Signierte Releases, reproduzierbare Builds, MSI-Installer, externes Sicherheitsaudit |

## Installation

### Windows (Phase 1)

```powershell
# im Ordner mit oxygen-agent-windows-amd64.exe, PowerShell als Administrator:
powershell -ExecutionPolicy Bypass -File .\install.ps1 -Port 2000
```

Danach `https://<rechner>:2000` öffnen, die Zertifikatswarnung einmalig bestätigen und mit einem Konto aus der Gruppe **Administratoren** anmelden. Welche Gruppen welche Rolle bekommen, steht in `C:\ProgramData\remotelyOxygen\config.json` (Beispiel: [docs/config.beispiel.json](docs/config.beispiel.json)). Den Fingerabdruck des Zertifikats gibt `oxygen-agent.exe -init` aus.

In Phase 1 läuft der Agent im Kontext des angemeldeten Benutzers (Aufgabenplanung bei Anmeldung). Sperrbildschirm und UAC-Dialoge sind deshalb erst mit dem Dienst aus Phase 2 bedienbar.

### Linux

```sh
sudo install -m 0755 oxygen-agent-linux-amd64 /usr/local/bin/oxygen-agent
sudo install -m 0644 deploy/linux/oxygen-agent.service /etc/systemd/system/
sudo oxygen-agent -data /var/lib/remotelyoxygen -init     # Konfiguration + Zertifikat anlegen
sudo nano /var/lib/remotelyoxygen/config.json             # Abschnitt "oidc" und Gruppen-Regeln eintragen
sudo systemctl daemon-reload && sudo systemctl enable --now oxygen-agent
```

### Konfiguration (`config.json`)

| Schlüssel | Bedeutung |
|---|---|
| `listen` | Adresse und Port, Standard `:2000` |
| `access` | Regeln: `{"sid": "S-1-5-32-544", "role": "admin"}` (Windows-Gruppe/-Konto) oder `{"group": "…", "role": "view"}` (OIDC-Gruppe). Ohne passende Regel gibt es keinen Zugang. |
| `oidc` | `issuer`, `client_id`, `client_secret`, `redirect_url` (`https://<rechner>:2000/auth/oidc/callback`), `groups_claim`, `display_name` |
| `windows_auth` | `false` schaltet die Windows-Anmeldung ab (nur SSO) |
| `allow` | IP-Allowlist (CIDR), leer = alle |
| `cert_file`, `key_file` | eigenes Zertifikat statt des selbst erzeugten |
| `upload_max_mb` | maximale Größe eines Uploads |

Unbekannte Schlüssel führen zu einem Startfehler. So bleibt ein Tippfehler in einer Sicherheitseinstellung nicht unbemerkt.

## Entwicklung

```sh
./build.sh              # gofmt, vet (Linux/Windows), Go-Tests, Builds nach dist/, Chrome-E2E-Test
SKIP_E2E=1 ./build.sh   # ohne Browser-Test
```

Der Test-Build (`go build -tags oxyfake ./cmd/oxygen-agent`) enthält einen nachgebildeten Desktop und Test-Konten aus `OXY_TEST_USERS`. Release-Builds enthalten nichts davon.

Aufbau und Schnittstellen: [docs/ARCHITEKTUR.md](docs/ARCHITEKTUR.md) · Sicherheitskonzept: [docs/SICHERHEIT.md](docs/SICHERHEIT.md)

### Dateiintegrität und Sitzungen

Der Dateimanager vergleicht vor dem Fortsetzen den vorhandenen Teil und nach dem Schreiben beide Dateien vollständig. Dazu liest er auch die Remote-Datei erneut. Der Netzwerkbedarf steigt entsprechend. Die Prüfung arbeitet blockweise. Für die Wiederaufnahme eines Uploads braucht der Agent vorübergehend Platz für die komplette neue Datei. Das Uploadlimit gilt einschließlich des vorhandenen Teils.

Beim Verschieben entfernt der Dateimanager nur geprüfte Dateien und leere Ordner. Bei unvollständigen Listen, Verknüpfungen oder mehrdeutigen Namen bricht der Abgleich ab. Eine Replikation entfernt überzählige Einträge erst nach erfolgreichen Übertragungen. Diese Vorgänge sind keine Transaktion über den gesamten Ordner. Parallele Änderungen bleiben möglich. Für aktive Datenbanken oder laufende Projekte zuerst einen konsistenten Snapshot erstellen.

Nur gemeldete Benutzereingaben verlängern die Sitzung. Der Browser meldet sie höchstens alle 15 Sekunden. Dashboard-Abfragen und laufende Kopien zählen nicht. Nach 30 Minuten ohne Eingabe oder spätestens nach 12 Stunden endet die Sitzung. Abmeldung und Ablauf schließen auch Terminal, Bildstream und Eingabekanal. Pro Agent können zusammen 16 Terminal-, Bild- und Eingabeverbindungen sowie 8 aufwendige Dateivorgänge gleichzeitig laufen.

### Release prüfen und Audit weiterleiten

Mit OpenSSL 3, GNU Coreutils und einem separat verwahrten Ed25519-Schlüsselpaar lässt sich das Prüfsummenmanifest signieren und vor der Installation prüfen. Den öffentlichen Schlüssel aus einer vertrauenswürdigen, unabhängigen Quelle beziehen. Den privaten Schlüssel außerhalb des Repositorys und des Release-Verzeichnisses aufbewahren.

```sh
sh deploy/release-signature.sh sign /secure/release-private.pem dist
sh deploy/release-signature.sh verify /trusted/release-public.pem dist
```

Die Signatur gehört zum Manifest der vier Binärdateien. Es gibt keine automatische Updateinstallation und keine Authenticode-Signatur. Der optionale Schalter `-audit-stdout` schreibt zusätzlich JSON Lines für einen lokalen Collector. Die Weiterleitung und unveränderbare Aufbewahrung müssen im Zielsystem eingerichtet werden. Die Ausgabe enthält Benutzernamen, IP-Adressen und Pfade.

### Teststand

- **Go-Tests:** Sitzungen und Abläufe, Rollen, Drosselung, OIDC mit Test-Anbieter (RS256/ES256, 9 Angriffsfälle wie `alg: none`, manipulierte Signatur, falsche Audience, falscher Nonce), Web-Sicherheit (unangemeldet, CSRF, Origin, Rollen, Cookies, Header, Session Fixation, Cross-Site-WebSocket, Login-CSRF bei OIDC), Dateien (Upload-Grenzen, Download-Header, UNC-Pfade), PTY, Prozesse, SendKeys.
- **Chrome-End-to-End:** Oberflächentests sowie ein separater Test mit echtem Chromium-Dateispeicher (OPFS).
- **Noch nicht auf echter Hardware getestet:** die Windows-Teile (Anmeldung über `LogonUserW`, GDI-Aufnahme, `SendInput`, ConPTY, Prozess-APIs). Sie sind für amd64/arm64 kompiliert und mit `go vet` geprüft.
