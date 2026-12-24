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
| Fernsteuerung | Live-Bild, Maus, Tastatur (Scancodes), Lupe, Zwischenablage, Einpassen/Strecken/1:1/**Auflösung ans Fenster anpassen**, **Mauszeiger ohne Verzögerung** (vom Browser gezeichnet, wie RDP), echtes Vollbild, Bildschirmauflösung ändern, **Monitorauswahl (alle oder einzeln)**, **virtueller Monitor** (ohne angeschlossenen Monitor oder unsichtbar am Ort), Whiteboard und Laserpointer, mehrere Fernbediener mit farbigen Mauszeigern, Teilnehmer-Legende (wer von welchem Rechner), Chat-Seitenleiste, Hinweis vor Ort, nur ansehen | ✅ | Phase 3 |
| Dateitransfer | Zwei-Fenster-Commander wie RA, Fortsetzen, Synchronisieren, ZIP, Editor, ohne Größenlimit; links **alle Laufwerke des eigenen PCs** über den [Oxygen-Helfer](docs/HELFER.md) statt ActiveX | ✅ | ✅ |
| Desktopfreigabe | Einladungslink für Gäste (einmalig, befristet, wahlweise mit Steuerung) | ✅ | ✅ |
| Dialog | Chat mit dem lokalen Benutzer: Chatfenster am Rechner, Antworten, Lesebestätigung, ungelesen-Zähler | ✅ | ✅ |
| Computerverwaltung | Benutzer, Ereignisanzeige, Dienste, Prozesse mit Programmsymbolen und Priorität, Treiber, Registrierungseditor, Eingabeaufforderung, Neustartoptionen, Host-Bildschirmüberwachung | ✅ | ✅ (soweit es das System hat) |
| Computereinstellungen | Umgebungsvariablen, virtueller Speicher, Zeit, freigegebene Ordner, automatische Prioritäten | ✅ | teilweise |
| Serverfunktionen | Portweiterleitung mit Status, Active Directory | ✅ | ✅ |
| Geplante Tasks & Meldungen | Aufgabenplanung, Meldungen per E-Mail (CPU, Speicher, Laufwerk, Dienst, Anmeldungen) | ✅ | ✅ |
| Leistungsinformationen | Übersicht, Laufwerkskapazität, Partitionen, offene Ports, geöffnete Dateien, DLLs, Anwendungen, Hardware, Gerätetreiber | ✅ | ✅ |
| Sicherheit | Zugriffssteuerung, IP-Sperren, IP-Filter, Protokoll, Zertifikat, Kennwort, aktive Sitzungen | ✅ | ✅ |
| Einstellungen | Erscheinungsbild (hell/dunkel), Netzwerk, Protokollierung, Fernsteuerung, erweitert, **Updates** | ✅ | ✅ |

**Windows XP:** eigener Legacy-Agent (Fernsteuerung, Monitore, Dateitransfer) und XP-Helfer, siehe
[docs/LEGACY.md](docs/LEGACY.md). Von XP aus werden alle Oxygen-Rechner mit Supermium im Browser gesteuert.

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
| **3** | Ton, Linux-Fernsteuerung (X11, später Wayland), Linux-Konten (PAM), H.264 über WebCodecs |
| **4** | `oxygen-server`: zentraler Server, Agents verbinden sich ausgehend, Geräteübersicht, Gruppen, zentrale Update-Steuerung |
| **5** | MSI-Installer, externes Sicherheitsaudit |

## Installation

### Windows (grafischer Installer)

Der Agent läuft im Hintergrund ohne Konsolenfenster (Ausgaben stehen in `C:\ProgramData\remotelyOxygen\agent.log`). Das Symbol im Infobereich öffnet per Klick ein Menü für Status, Neustart und Beenden. Solange jemand fernsteuert oder zusieht, zeigt ein halbtransparenter Hinweis oben mittig die Anzahl und die Kontonamen. Über × lässt sich der Hinweis bis zum nächsten Teilnehmerwechsel schließen. Die restliche Fläche lässt Klicks durch. Im Infobereich kennzeichnet ein blauer Monitor den Agenten und ein gelber Ordner den Oxygen-Helfer.

1. Aus den [Releases](https://github.com/MikailGtheG/remotelyOxygen/releases) **remotelyOxygen-Setup.exe** laden und den SHA-256-Wert mit `remotelyOxygen-Setup.exe.sha256` vergleichen (`Get-FileHash .\remotelyOxygen-Setup.exe`). Die modernen Agenten und Helfer werden gegen das signierte `manifest.json` geprüft. Für den separat gebauten Legacy-Agenten liegen eigene Prüfsummen vor. Eine Authenticode-Signatur hat es noch nicht, deshalb warnt SmartScreen beim ersten Start.
2. Setup starten und die Administratorabfrage bestätigen. Die gemeinsame EXE wählt unter Windows 10/11 x64 bzw. Windows 11 ARM64 das moderne Setup, auf XP und älteren x86/x64-Rechnern den [Legacy-Agenten](docs/LEGACY.md).
3. Bei einer Neuinstallation oder Neukonfiguration ist die Anmeldung für alle Quelladressen erreichbar, soweit die Firewall es erlaubt. Bei Bedarf unter Sicherheit den IP-Filter setzen. Die Firewall-Option ist bei einer Neuinstallation vorausgewählt.
4. **Verbindung** – HTTPS-Port wählen (Standard 16500) und Aufbewahrung des Audit-Protokolls festlegen. Bei Erstinstallation und Neukonfiguration sind Uploads unbegrenzt.
5. Das Setup prüft vor dem Öffnen die lokale HTTPS-Verbindung: Der Agent muss genau mit dem konfigurierten Zertifikat antworten (Byte-Vergleich, funktioniert auch mit eigenem Zertifikat ohne `127.0.0.1` als Namen). Schlägt das fehl, endet das Setup mit Code 10 und nennt die Ursache. Startmenü und Desktop verwenden den gewählten Port. Auf der Abschlussseite stehen Adresse und SHA-256-Fingerabdruck des Zertifikats. Beim ersten Öffnen im Browser vergleichen, dann mit einem Konto der Gruppe **Administratoren** anmelden.

Beim optionalen virtuellen Monitor stehen neben Full HD, QHD und 4K auch kleinere Formate wie 1024 × 768 und 1280 × 1024 zur Verfügung. Die Auflösung bezieht sich auf den im Menü ausgewählten Monitor. Bei „Alle Monitore“ ist der Hauptbildschirm das Ziel.

Was das Setup einrichtet:

| | |
|---|---|
| Programm | `C:\Program Files\remotelyOxygen\oxygen-agent.exe` |
| Daten | `C:\ProgramData\remotelyOxygen` (Konfiguration, Zertifikat, Audit-Log) – nur SYSTEM, Administratoren und der installierende Benutzer, gesetzt bevor der Schlüssel entsteht |
| Start | Automatischer Dienst `remotelyOxygen` ab Systemstart. Er aktiviert die interaktiven Aufgaben für Agent und integrierten Helfer. Ist niemand angemeldet, ist der Anmeldebildschirm per HTTPS fernsteuerbar. Alle weiteren Funktionen stehen ab Anmeldung des eingerichteten Windows-Kontos bereit. Sperrbildschirm und UAC-Abfragen sind bedienbar, wenn dieses Konto Administrator ist. Der Helfer läuft im Benutzerkontext. Die bisherige Agentenaufgabe bleibt für Updates erhalten. |
| Firewall | nur auf Wunsch, nur für den Port, nur für `oxygen-agent.exe`, alle Netzwerkprofile (auch „Öffentlich“), Quelladressen wie konfiguriert (`/NETWORK`, sonst alle) |

**Port oder Netz ändern:** Setup erneut starten und „neu festlegen“ wählen. Der laufende Agent wird beendet, Zertifikat und Anmelderegeln bleiben, danach startet er neu. „Beibehalten“ aktualisiert nur das Programm. Mit „Nur das Uploadlimit aufheben“ bleiben alle anderen Einstellungen erhalten.
**Deinstallieren** (Windows-Einstellungen → Apps) entfernt Programm, Dienst, beide Aufgaben und Firewall-Regel. Die Daten in `C:\ProgramData\remotelyOxygen` bleiben, damit eine Neuinstallation Zertifikat und Einstellungen wiederfindet.

Ohne Oberfläche für die Softwareverteilung (GPO, Intune, PowerShell): `remotelyOxygen-Setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART` – Port, Netz, Benutzer, Firewall und Ergebnisdatei lassen sich per Parameter setzen, siehe [docs/VERTEILUNG.md](docs/VERTEILUNG.md). Alternativ das Skript:

Laufwerke des eigenen PCs im Dateitransfer (Ersatz für das RA-ActiveX-Steuerelement): [docs/HELFER.md](docs/HELFER.md).

```powershell
# PowerShell als Administrator, im Ordner mit oxygen-agent-windows-amd64.exe und install.ps1:
powershell -ExecutionPolicy Bypass -File .\install.ps1 -Port 2000
```

Der Agent läuft im Kontext des angemeldeten Benutzers. Sperrbildschirm und UAC-Dialoge sind erst mit dem Windows-Dienst aus Phase 2b bedienbar.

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
| `listen` | Adresse und Port, Windows-EXE `:16500`, ohne Setup `:2000` |
| `access` | Regeln: `{"sid": "S-1-5-32-544", "role": "admin"}` (Windows-Gruppe/-Konto) oder `{"group": "…", "role": "view"}` (OIDC-Gruppe). Ohne passende Regel gibt es keinen Zugang. |
| `ad` | Anmeldung an einem Active Directory, auch ohne Domänenmitgliedschaft: `enabled`, `server`, `domain`, `starttls`, `base_dn`, `admin_group`, `view_group`, `ca_cert`. Einstellbar unter Sicherheit → AD-Anmeldung. |
| `oidc` | `issuer`, `client_id`, `client_secret`, `redirect_url` (`https://<rechner>:2000/auth/oidc/callback`), `groups_claim`, `display_name` |
| `windows_auth` | `false` schaltet die Windows-Anmeldung ab (nur SSO) |
| `allow` | IP-Allowlist (CIDR), leer = alle |
| `cert_file`, `key_file` | eigenes Zertifikat statt des selbst erzeugten |
| `upload_max_mb` | maximale Größe in MiB, 0 oder fehlender Eintrag bedeutet unbegrenzt |

Unbekannte Schlüssel führen zu einem Startfehler. So bleibt ein Tippfehler in einer Sicherheitseinstellung nicht unbemerkt.

## Entwicklung

```sh
./build.sh              # gofmt, vet (Linux/Windows), Go-Tests, Builds nach dist/, Chrome-E2E-Test
SKIP_E2E=1 ./build.sh   # ohne Browser-Test
```

Der Test-Build (`go build -tags oxyfake ./cmd/oxygen-agent`) enthält einen nachgebildeten Desktop und Test-Konten aus `OXY_TEST_USERS`. Release-Builds enthalten nichts davon.

Aufbau und Schnittstellen: [docs/ARCHITEKTUR.md](docs/ARCHITEKTUR.md) · Sicherheitskonzept: [docs/SICHERHEIT.md](docs/SICHERHEIT.md) · Gestaltung: [docs/GESTALTUNG.md](docs/GESTALTUNG.md) · Gemeinsame Fernsteuerung: [docs/ZUSAMMENARBEIT.md](docs/ZUSAMMENARBEIT.md)

**Mitarbeit durch KI-Agenten:** Regeln und Zuständigkeiten stehen in [AGENTS.md](AGENTS.md). Das Frontend pflegt ausschließlich Claude.

### Teststand

- **Go-Tests:** Sitzungen und Abläufe, Rollen, Drosselung, OIDC mit Test-Anbieter (RS256/ES256, 9 Angriffsfälle wie `alg: none`, manipulierte Signatur, falsche Audience, falscher Nonce), Web-Sicherheit (unangemeldet, CSRF, Origin, Rollen, Cookies, Header, Session Fixation, Cross-Site-WebSocket, Login-CSRF bei OIDC), Dateien (Upload-Grenzen, Download-Header, UNC-Pfade), PTY, Prozesse, SendKeys.
- **Chrome-End-to-End:** 70 Prüfungen über die echte Oberfläche, alle Ansichten hell und dunkel.
- **Update-System:** manipulierte Manifeste/Dateien, falscher Zertifikats-Pin, falscher Kanal, Rollback.
- **Fuzzing** der Parser für Systemausgaben, Race-Detector für Server und Portweiterleitung.
- **Noch nicht auf echter Hardware getestet:** die Windows-Teile (Anmeldung über `LogonUserW`, GDI-Aufnahme, `SendInput`, ConPTY, Prozess-APIs). Sie sind für amd64/arm64 kompiliert und mit `go vet` geprüft.
