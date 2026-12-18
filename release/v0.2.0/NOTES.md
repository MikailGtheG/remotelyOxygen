remotelyOxygen 0.2.0 – komplette RemotelyAnywhere-Verwaltung und signierte Updates

Neu
- Vollständige RA-Menüstruktur ohne Platzhalter: Benutzer, Ereignisanzeige, Dienste, Treiber, Registrierungseditor, Neustartoptionen, Umgebungsvariablen, virtueller Speicher, Zeit, freigegebene Ordner, automatische Prioritäten, Portweiterleitung, Active Directory, Aufgabenplanung, Meldungen per E-Mail, Leistungsinformationen (Ports, geöffnete Dateien, DLLs, Anwendungen, Hardware, Gerätetreiber), Sicherheit (IP-Sperren, IP-Filter, Zertifikat, Kennwort, aktive Sitzungen), Einstellungen.
- Prozessliste mit Programmsymbolen wie bei RA, Prioritäten, geladene Module.
- Desktopfreigabe per Einladungslink für Gäste, Dialog mit dem lokalen Benutzer, Zwischenablage.
- Signierte Selbst-Updates: Kanäle, gestaffelter Rollout, Wartungsfenster, LAN-Spiegel, automatischer Rollback.
- Dunkelmodus; Oberfläche ohne typische KI-Gestaltungsmerkmale (siehe docs/GESTALTUNG.md).
- Läuft in allen aktuellen Browsern; ohne File System Access arbeitet der Dateitransfer mit einer Ablage.

Sicherheit
- Selbstaussperrung durch IP-Filter oder Zugriffsregeln wird verhindert, Login-Sperre einstellbar.
- PowerShell nur mit festen Skripten, Werte ausschließlich über Umgebungsvariablen.
- Parser fuzz-getestet, Race-Detector, Panik-Schutz je Anfrage.

Hinweis: Die Windows-Teile sind für amd64 und arm64 kompiliert und statisch geprüft, aber noch nicht auf echter Hardware getestet.

Prüfen: Alle Dateien stehen mit SHA-256 im signierten manifest.json.
