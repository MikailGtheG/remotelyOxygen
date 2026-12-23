# Automatische Verteilung (Silent-Installation)

`remotelyOxygen-Setup.exe` lässt sich ohne Oberfläche installieren, aktualisieren und entfernen – per
Gruppenrichtlinie, Intune, PDQ, SCCM oder PowerShell-Remoting.

## Parameter

| Parameter | Bedeutung | Standard |
|---|---|---|
| `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART` | ohne Fenster, ohne Rückfragen, kein Neustart | – |
| `/PORT=16500` | HTTPS-Port | 16500 |
| `/CONFIG=keep` | vorhandene Konfiguration behalten | `keep` |
| `/CONFIG=unlimited` | behalten, nur ein altes Uploadlimit aufheben | |
| `/CONFIG=new` | Port, Netz und Protokolltage neu setzen (Zertifikat und Anmelderegeln bleiben) | |
| `/LOGDAYS=90` | Audit-Protokoll aufbewahren in Tagen, 0 = unbegrenzt | 90 |
| `/NETWORK=192.168.1.0/24` | nur dieses Netz (oder diese IP) zulassen; Firewall-Regel dann auch nur dafür | alle Quelladressen |
| `/USER=DOMÄNE\name` | Konto, bei dessen Anmeldung der Agent startet | wer installiert; als SYSTEM: das angemeldete Konto |
| `/MERGETASKS="!firewall"` | Windows-Firewall nicht öffnen | Firewall wird geöffnet (alle Netzwerkprofile); bei einem Update wird eine fehlende Regel wiederhergestellt |
| `/MERGETASKS="desktop"` | Desktop-Verknüpfung anlegen | keine |
| `/DIR="D:\Tools\remotelyOxygen"` | anderer Programmordner | `C:\Program Files\remotelyOxygen` |
| `/LOG="C:\Temp\oxygen-setup.log"` | Protokoll der Installation | keins |
| `/RESULT="C:\Temp\oxygen.ini"` | Ergebnisdatei für Skripte (siehe unten) | keine |

Falsche Werte (z. B. `/PORT=0`, `/CONFIG=foo`, `/NETWORK=abc`) brechen die Installation ab, **bevor** etwas
geändert wird.

**Als SYSTEM installieren** (GPO-Startskript, Intune): Der Agent läuft in der Sitzung eines Benutzers. Das Setup
nimmt dann das gerade an der Konsole angemeldete Konto. Ist niemand angemeldet, `/USER=` angeben, sonst endet
das Setup mit Code 7.

Mit `/USER=` gelingt die Installation auch, wenn niemand angemeldet ist: Der Anmeldebildschirm ist danach sofort
fernsteuerbar, alle weiteren Funktionen folgen, sobald sich dieses Konto anmeldet.

## Rückgabecodes

| Code | Bedeutung |
|---|---|
| 0 | installiert, Agent antwortet per HTTPS mit dem erwarteten Zertifikat |
| 1 | ungültige Parameter oder Setup konnte nicht starten – nichts geändert |
| 2 | vor der Installation abgebrochen |
| 5 | während der Installation abgebrochen |
| 7 | Vorbereitung gescheitert (Port belegt, kein Benutzerkonto, Agent ließ sich nicht beenden) – nichts geändert |
| 10 | Dateien installiert, aber Einrichtung unvollständig (Details in `/LOG` bzw. `/RESULT`) |

## Ergebnisdatei

Mit `/RESULT=` schreibt das Setup nach der Installation:

```ini
[remotelyOxygen]
Computer=PC-LAGER-07
Port=16500
Fingerprint=1B:EC:A6:…
Fehler=
```

So lassen sich die Zertifikats-Fingerabdrücke aller Rechner einsammeln und beim ersten Verbinden vergleichen.

## Beispiele

**Eingabeaufforderung (als Administrator):**

```bat
remotelyOxygen-Setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG="%TEMP%\oxygen.log" /RESULT="%TEMP%\oxygen.ini"
```

**Nur ein Netz, ohne Firewall-Änderung, anderer Port:**

```bat
remotelyOxygen-Setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /PORT=2000 /NETWORK=10.8.0.0/24 /MERGETASKS="!firewall"
```

**PowerShell-Remoting auf mehrere Rechner, Ergebnisse einsammeln:**

```powershell
$rechner = 'PC-01', 'PC-02', 'PC-03'
$setup = '\\server\software\remotelyOxygen-Setup.exe'
Invoke-Command -ComputerName $rechner -ScriptBlock {
    param($setup)
    $ini = "$env:TEMP\oxygen.ini"
    $p = Start-Process $setup -ArgumentList '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CONFIG=keep', "/RESULT=`"$ini`"" -Wait -PassThru
    [pscustomobject]@{ Rechner = $env:COMPUTERNAME; Code = $p.ExitCode; Ergebnis = (Get-Content $ini -Raw) }
} -ArgumentList $setup | Format-Table Rechner, Code, Ergebnis -Wrap
```

**Intune (Win32-App):**

| Feld | Wert |
|---|---|
| Installationsbefehl | `remotelyOxygen-Setup.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CONFIG=keep` |
| Deinstallationsbefehl | `"%ProgramFiles%\remotelyOxygen\unins000.exe" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART` |
| Installationsverhalten | System |
| Erkennungsregel | Datei `%ProgramFiles%\remotelyOxygen\oxygen-agent.exe` vorhanden |
| Rückgabecodes | 0 = Erfolg, 10 = Fehler |

**Gruppenrichtlinie:** Computerkonfiguration → Richtlinien → Windows-Einstellungen → Skripts → Start, mit dem
Befehl aus dem ersten Beispiel und `/USER=DOMÄNE\name`, falls beim Start niemand angemeldet ist.

## Aktualisieren und Entfernen

Erneut ausführen mit `/CONFIG=keep` aktualisiert nur das Programm; Einstellungen, Zertifikat und Anmelderegeln
bleiben. Danach aktualisiert sich der Agent selbst über das signierte Update-System (siehe `UPDATES.md`).

```bat
"%ProgramFiles%\remotelyOxygen\unins000.exe" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART
```

entfernt Programm, geplante Aufgabe und Firewall-Regel. `C:\ProgramData\remotelyOxygen` bleibt erhalten.
