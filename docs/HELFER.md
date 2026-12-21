# Oxygen-Helfer – alle Laufwerke des eigenen PCs im Dateitransfer

RemotelyAnywhere zeigt im Dateitransfer links die Laufwerke des eigenen PCs über ein ActiveX-Steuerelement
(nur Internet Explorer). remotelyOxygen löst das ohne ActiveX: Der **Oxygen-Helfer** ist eine Funktion auf dem PC, an dem Sie sitzen. Die Weboberfläche spricht ihn direkt im Browser an; danach
steht links die vollständige Laufwerksliste (C:\, D:\, Netzlaufwerke, Orte) mit allen Funktionen wie rechts:
Kopieren, Verschieben, Replizieren, Synchronisieren, Fortsetzen, Papierkorb – ohne Größenlimit.

## Einrichten

1. Bei grafisch installierten Agenten startet der Dienst den Helfer automatisch als `oxygen-agent.exe -helper` in der Benutzersitzung. Er bekommt keinen eigenen Windows-Dienst. Für reine Bedienplätze bleibt unter *Dateitransfer* „Helfer herunterladen“ verfügbar (nur Admins).
2. *Dateitransfer* öffnen → „Diesen PC verbinden“.
3. Am eigenen PC fragt der Helfer: „Darf https://… auf die Dateien dieses PCs zugreifen?“ – **Ja**.

Die Kopplung gilt pro Weboberfläche (Adresse des Agenten). Aufheben: Tray-Symbol des Helfers →
„Alle Kopplungen aufheben“.

## Sicherheit

| Maßnahme | Wirkung |
| --- | --- |
| lauscht nur auf `127.0.0.1:16501`, Host-Kopf geprüft (sonst 421) | nicht aus dem Netz erreichbar, kein DNS-Rebinding |
| nur https-Origins, Kopplung je Origin nach Bestätigung am PC | fremde Webseiten bekommen keinen Zugriff |
| 256-Bit-Schlüssel, im Helfer nur als SHA-256 gespeichert (`helper.json`, 0600) | eine kopierte Datei verrät den Schlüssel nicht |
| nach „Nein“ 60 s keine neue Anfrage, immer nur ein Dialog | kein Zermürben per Dialogflut |
| läuft mit den Rechten des angemeldeten Benutzers | nicht mehr Rechte als der Explorer |
| CSP der Weboberfläche erlaubt zusätzlich nur `http://127.0.0.1:16501` | kein anderer Fremdzugriff |

Der Helfer fragt nicht nach Passwörtern und hat keine Verbindung ins Netz. Rechnername und Windows-Benutzer des
gekoppelten PCs meldet die Weboberfläche an den Agenten – sie erscheinen in der Teilnehmer-Legende der Fernsteuerung.
