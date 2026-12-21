# remotelyOxygen auf Windows XP

Windows XP bekommt seit 2014 keine Sicherheitsupdates mehr. remotelyOxygen unterstützt XP trotzdem, weil es in
Industrie und Labor noch Rechner gibt, die nicht ersetzt werden können. Für XP gibt es zwei Wege:

| Richtung | Lösung |
|---|---|
| **XP-Rechner fernsteuern** | `oxygen-legacy-agent.exe` (Legacy-Agent) auf dem XP-Rechner |
| **Von XP aus alle Oxygen-Rechner steuern** | [Supermium](https://github.com/win32ss/supermium) (aktuelles Chromium für XP) und die normale Weboberfläche; für die Laufwerke des XP-PCs im Dateitransfer zusätzlich der XP-Helfer |

## Legacy-Agent

Gebaut mit Go 1.10.8 (letzte Go-Version für XP), 32 Bit, läuft auf XP SP3, Server 2003 und neuer. Er liefert
dieselbe Weboberfläche wie der Agent, beschränkt auf das, was unter XP sicher geht:

- Fernsteuerung: Bild, Maus, Tastatur (Scancodes), Text eingeben, Tastenkombinationen, Lupe, Skalierung,
  Vollbild, **Monitorauswahl** (alle oder einzeln), Teilnehmer-Legende, Hinweis „Fernzugriff aktiv“ am Bildschirm
- Dateitransfer: alle Laufwerke, Kopieren, Verschieben, Synchronisieren, Fortsetzen, ZIP, Attribute, ohne Größenlimit
- Info und Lastanzeige

Nicht unter XP: Chat, Whiteboard/Laser, Strg+Alt+Entf, Sperrbildschirm bedienen, Papierkorb, virtueller Monitor,
Verwaltungsseiten, signierte Selbstupdates (neue Version: einfach erneut installieren).

### Installieren

Die gemeinsame `remotelyOxygen-Setup.exe` wählt auf älteren Windows-Versionen und auf x86 automatisch den Legacy-Agenten. Der Helfer läuft im angemeldeten Benutzerkontext mit. Unterstützte Verteilungsparameter sind `/VERYSILENT`, `/SILENT`, `/SUPPRESSMSGBOXES`, `/NORESTART`, `/PORT=`, `/OXYPORT=` und `/RESULT=`. Unbekannte Optionen führen zum Abbruch.

Alternativ Doppelklick auf `oxygen-legacy-agent.exe` → Rückfrage → fertig. Die Meldung zeigt Adresse und Zertifikats-
Fingerabdruck (SHA-256) – beim ersten Aufruf im Browser vergleichen.

Verteilung ohne Rückfragen (als Administrator):

```bat
oxygen-legacy-agent.exe -install -silent -port 16500 -firewall all -result C:\oxygen.ini
```

| Parameter | Wirkung | Standard |
|---|---|---|
| `-port N` | HTTPS-Port | 16500 (bei Neuinstallation ohne `-port`: bisheriger Port) |
| `-firewall all\|subnet\|none` | Ausnahme in der XP-Firewall (`netsh firewall`) | `all` |
| `-result datei.ini` | Rechner, Port, Fingerabdruck, Fehler, `Legacy=1` | – |
| `-silent` | keine Fenster | – |

Programm: `%ProgramFiles%\remotelyOxygen Legacy`, Daten (Konfiguration, Zertifikat, `audit.log`):
`All Users\Anwendungsdaten\remotelyOxygen Legacy` – nur SYSTEM und Administratoren. Der Agent startet bei jeder
Anmeldung (HKLM\Run) in der Sitzung des angemeldeten Benutzers; dieser muss Administrator sein, damit der
Agent sein Zertifikat lesen kann. Anmelden im Browser können sich nur Administratoren des Rechners (mit Passwort).

Entfernen: Systemsteuerung → Software → „remotelyOxygen Legacy“, oder `oxygen-legacy-agent.exe -uninstall -silent`.

## XP-Helfer

Damit im Dateitransfer links alle Laufwerke des XP-Arbeitsplatzes erscheinen (wie das RA-ActiveX-Steuerelement):

```bat
oxygen-legacy-agent.exe -install-helper
```

Danach in der Weboberfläche (Supermium) im Dateitransfer „Diesen PC verbinden“ und am PC bestätigen.
Funktionsweise und Schutz wie beim [Oxygen-Helfer](HELFER.md).

## Supermium

- Supermium ist ein aktuelles Chromium für XP; die Weboberfläche braucht Chromium 105 oder neuer.
- Immer die neueste Supermium-Version verwenden – auf XP ist der Browser die größte Angriffsfläche.
- Selbstsigniertes Zertifikat: Fingerabdruck mit dem Setup-Ergebnis (`/RESULT`) vergleichen.

## Prüfsummen

Der Legacy-Agent wird in der Release-CI aus demselben Commit gebaut und mit `LEGACY-SHA256SUMS` veröffentlicht.
Er ist nicht Teil des offline signierten Manifests: Go 1.10 entfernt Build-Pfade nicht zuverlässig, ein
bit-genauer Nachbau auf einem anderen Rechner ist daher nicht garantiert.
