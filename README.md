# remotelyOxygen

**Moderne, quelloffene Fernwartung im Browser** für Windows und Linux: Fernsteuerung, Dateien, Terminal und Systemverwaltung. Funktional orientiert an RemotelyAnywhere, technisch eine Neuentwicklung mit Sicherheit als Grundlage.

- **Ein Binary pro Rechner**, geschrieben in Go, nur mit der Standardbibliothek, ohne CGO und ohne Laufzeit-Abhängigkeiten.
- **In jedem aktuellen Browser** (Chromium-basiert wie Edge/Chrome/Brave/Opera, Firefox, Safari; Desktop und Tablet): keine Plugins, kein ActiveX, kein Java.
- **Anmeldung** mit Windows-Konto oder per OIDC/SSO (z. B. Authentik), Rollen `admin` und `view`.
- **Sicher ab Werk:** TLS 1.2+/1.3, strenge CSP, CSRF- und Origin-Schutz, Login-Drosselung, Audit-Log. Details in [docs/SICHERHEIT.md](docs/SICHERHEIT.md).

Lizenz: [AGPL-3.0](LICENSE)

## Funktionen

Die Menüstruktur entspricht RemotelyAnywhere 12, ohne Platzhalter:

| Bereich | Inhalt | Windows | Linux |
|---|---|---|---|
| Dashboard | Systeminformationen, Ereignisse, Prozesse, Netzwerkverkehr, Laufwerke, geplante Tasks, Zugriffe, Hotfixes | ✅ | ✅ |
| Fernsteuerung | Live-Bild, Maus, Tastatur (Scancodes), Lupe, Zwischenablage, Hinweis an den lokalen Benutzer, nur ansehen | ✅ | Phase 3 |
| Dateitransfer | Zwei-Fenster-Commander wie RA, Fortsetzen, Synchronisieren, ZIP, Editor | ✅ | ✅ |
| Desktopfreigabe | Einladungslink für Gäste (einmalig, befristet, wahlweise mit Steuerung) | ✅ | ✅ |
| Dialog | Chat mit dem lokalen Benutzer, Nachricht als Fenster | ✅ | ✅ |
| Computerverwaltung | Benutzer, Ereignisanzeige, Dienste, Prozesse mit Programmsymbolen und Priorität, Treiber, Registrierungseditor, Eingabeaufforderung, Neustartoptionen, Host-Bildschirmüberwachung | ✅ | ✅ (soweit es das System hat) |
| Computereinstellungen | Umgebungsvariablen, virtueller Speicher, Zeit, freigegebene Ordner, automatische Prioritäten | ✅ | teilweise |
| Serverfunktionen | Portweiterleitung mit Status, Active Directory | ✅ | ✅ |
| Geplante Tasks & Meldungen | Aufgabenplanung, Meldungen per E-Mail (CPU, Speicher, Laufwerk, Dienst, Anmeldungen) | ✅ | ✅ |
| Leistungsinformationen | Übersicht, Laufwerkskapazität, Partitionen, offene Ports, geöffnete Dateien, DLLs, Anwendungen, Hardware, Gerätetreiber | ✅ | ✅ |
| Sicherheit | Zugriffssteuerung, IP-Sperren, IP-Filter, Protokoll, Zertifikat, Kennwort, aktive Sitzungen | ✅ | ✅ |
| Einstellungen | Erscheinungsbild (hell/dunkel), Netzwerk, Protokollierung, Fernsteuerung, erweitert, **Updates** | ✅ | ✅ |

## Updates und Verteilung

Releases werden offline mit Ed25519 signiert und auf GitHub veröffentlicht. Agenten aktualisieren sich
selbst: im Wartungsfenster, gestaffelt nach Prozent, über Kanäle (stable/beta), wahlweise über einen
Spiegel im eigenen Netz, mit automatischem Rollback. Konzept: [docs/UPDATES.md](docs/UPDATES.md).

Downloads: [Releases](https://github.com/MikailGtheG/remotelyOxygen/releases) – jede Datei ist im signierten
`manifest.json` mit SHA-256 aufgeführt; prüfen mit `go run ./cmd/oxygen-release verify -in manifest.json -dist .`

## Roadmap

| Phase | Inhalt |
|---|---|
| **1** ✅ | Agent, Anmeldung (Windows-Konto, OIDC), Rollen, Fernsteuerung, Dateien, Terminal, Prozesse, Audit |
| **2** ✅ | Komplette RA-Verwaltung (siehe oben), signierte Updates, Desktopfreigabe, Meldungen, Dunkelmodus |
| **2b** | Windows-Dienst (SYSTEM) + Sitzungs-Helfer → Sperrbildschirm, Anmeldemaske, UAC bedienbar; Terminal/Dateien mit dem Token des angemeldeten Kontos |
| **3** | Ton, Linux-Fernsteuerung (X11, später Wayland), Linux-Konten (PAM), mehrere Monitore, H.264 über WebCodecs |
| **4** | `oxygen-server`: zentraler Server, Agents verbinden sich ausgehend, Geräteübersicht, Gruppen, zentrale Update-Steuerung |
| **5** | MSI-Installer, externes Sicherheitsaudit |

## Installation

### Windows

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

Aufbau und Schnittstellen: [docs/ARCHITEKTUR.md](docs/ARCHITEKTUR.md) · Sicherheitskonzept: [docs/SICHERHEIT.md](docs/SICHERHEIT.md) · Gestaltung: [docs/GESTALTUNG.md](docs/GESTALTUNG.md)

**Mitarbeit durch KI-Agenten:** Regeln und Zuständigkeiten stehen in [AGENTS.md](AGENTS.md). Das Frontend pflegt ausschließlich Claude.

### Teststand

- **Go-Tests:** Sitzungen und Abläufe, Rollen, Drosselung, OIDC mit Test-Anbieter (RS256/ES256, 9 Angriffsfälle wie `alg: none`, manipulierte Signatur, falsche Audience, falscher Nonce), Web-Sicherheit (unangemeldet, CSRF, Origin, Rollen, Cookies, Header, Session Fixation, Cross-Site-WebSocket, Login-CSRF bei OIDC), Dateien (Upload-Grenzen, Download-Header, UNC-Pfade), PTY, Prozesse, SendKeys.
- **Chrome-End-to-End:** 70 Prüfungen über die echte Oberfläche, alle Ansichten hell und dunkel.
- **Update-System:** manipulierte Manifeste/Dateien, falscher Zertifikats-Pin, falscher Kanal, Rollback.
- **Fuzzing** der Parser für Systemausgaben, Race-Detector für Server und Portweiterleitung.
- **Noch nicht auf echter Hardware getestet:** die Windows-Teile (Anmeldung über `LogonUserW`, GDI-Aufnahme, `SendInput`, ConPTY, Prozess-APIs). Sie sind für amd64/arm64 kompiliert und mit `go vet` geprüft.
