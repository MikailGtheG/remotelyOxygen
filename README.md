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

## Zentrales Geräteinventar

Der optionale [Inventarserver](docs/INVENTAR.md) zeigt registrierte Geräte nach Gruppe, Plattform, letzter Meldung und Versionsstand. Geräte und Leser verwenden getrennte TLS-Clientzertifikate. Zielversionen werden mit signierten Manifesten verglichen. Installation und Fernzugriff bleiben getrennt.

## Installation

### Windows (grafischer Installer)

1. Aus den [Releases](https://github.com/MikailGtheG/remotelyOxygen/releases) **remotelyOxygen-Setup.exe** laden und den SHA-256-Wert mit `remotelyOxygen-Setup.exe.sha256` vergleichen (`Get-FileHash .\remotelyOxygen-Setup.exe`). Das Setup enthält genau die Programme, die gegen das signierte `manifest.json` geprüft wurden. Eine Authenticode-Signatur hat es noch nicht, deshalb warnt SmartScreen beim ersten Start.
2. Setup starten und die Administratorabfrage bestätigen. Es wählt automatisch x64 oder ARM64.
3. **Zugriff:** „Nur dieser Computer“ (Standard) oder zusätzlich eine IP-Adresse bzw. ein Netz wie `192.168.1.0/24`. Auf Wunsch öffnet das Setup die Windows-Firewall nur für dieses Netz.
4. **Port und Grenzen:** HTTPS-Port frei wählbar (Standard 2000, wird vor der Installation auf Belegung geprüft), optionales Uploadlimit (0 = unbegrenzt, Standard bei Erstinstallation), Aufbewahrung des Audit-Protokolls.
5. Auf der Abschlussseite stehen Adresse und SHA-256-Fingerabdruck des Zertifikats. Beim ersten Öffnen im Browser vergleichen, dann mit einem Konto der Gruppe **Administratoren** anmelden.

Was das Setup einrichtet:

| | |
|---|---|
| Programm | `C:\Program Files\remotelyOxygen\oxygen-agent.exe` |
| Daten | `C:\ProgramData\remotelyOxygen` (Konfiguration, Zertifikat, Audit-Log) – nur SYSTEM, Administratoren und der installierende Benutzer, gesetzt bevor der Schlüssel entsteht |
| Start | geplante Aufgabe `remotelyOxygen`: bei Anmeldung des Benutzers, höchste Rechte, Neustart bei Absturz. Darüber startet sich der Agent auch nach Updates neu. |
| Firewall | nur auf Wunsch, nur für den Port, nur für `oxygen-agent.exe`, nur für das freigegebene Netz |

**Port oder Netz ändern:** Setup erneut starten und „neu festlegen“ wählen. Der laufende Agent wird beendet, Zertifikat und Anmelderegeln bleiben, danach startet er neu. „Beibehalten“ aktualisiert nur das Programm. Mit „Nur das Uploadlimit aufheben“ bleiben alle anderen Einstellungen erhalten.
**Deinstallieren** (Windows-Einstellungen → Apps) entfernt Programm, Aufgabe und Firewall-Regel. Die Daten in `C:\ProgramData\remotelyOxygen` bleiben, damit eine Neuinstallation Zertifikat und Einstellungen wiederfindet.

Ohne Oberfläche, z. B. für Softwareverteilung: `remotelyOxygen-Setup.exe /VERYSILENT` (nur lokaler Zugriff, Port 2000, bei vorhandener Konfiguration bleibt sie unverändert) oder das Skript:

```powershell
# PowerShell als Administrator, im Ordner mit oxygen-agent-windows-amd64.exe und install.ps1:
powershell -ExecutionPolicy Bypass -File .\install.ps1 -Port 2000
```

Der Agent läuft im Kontext des angemeldeten Benutzers. Sperrbildschirm und UAC-Dialoge sind erst mit dem Windows-Dienst aus Phase 2b bedienbar.

### Windows Installer (MSI)

Alternativ die Datei `remotelyOxygen-x64.msi` oder `remotelyOxygen-arm64.msi` aus dem GitHub-Actions-Artefakt **remotelyOxygen-MSI** verwenden. Das MSI ist ein unsignierter Testbuild für das eigene Benutzerkonto. Der Dialog fragt HTTPS-Port, zulässige Quell-IP oder Netz und Aufbewahrung in Tagen ab. Ein leeres Netzfeld beschränkt den Zugriff auf diesen Computer. Die Installation öffnet keine Firewall-Ports. Uploads sind bei Erstinstallation unbegrenzt.

Nach Abschluss **remotelyOxygen (MSI)** im Startmenü öffnen. Die Konsole zeigt den Fingerabdruck des Zertifikats. Bestehende MSI-Konfigurationen unter `%LOCALAPPDATA%\remotelyOxygen-MSI\Data` bleiben bei Deinstallation und erneuter Installation erhalten. Der EXE-Installer verwendet ein eigenes Verzeichnis. Nur eine Variante zur gleichen Zeit auf demselben Port betreiben.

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
| `upload_max_mb` | maximale Größe in MiB, 0 oder fehlender Eintrag bedeutet unbegrenzt |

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
