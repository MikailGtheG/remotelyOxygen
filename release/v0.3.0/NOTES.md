remotelyOxygen 0.3.0 – Fernsteuerung wie RemotelyAnywhere, Hintergrundbetrieb, Installer ohne Rückfragen

Fernsteuerung
- Echtes Vollbild: nur der entfernte Bildschirm, die Leiste erscheint am oberen Rand (F11 oder Knopf).
- Skalierung Einpassen, Strecken und Originalgröße 1:1, getrennt für Fenster und Vollbild gespeichert; im Vollbild wird standardmäßig gestreckt.
- Bildschirmauflösung des Rechners ändern (Optionen → Auflösung); nach der letzten Fernsteuerung stellt der Agent die Windows-Einstellung wieder her.
- Whiteboard (W) und Laserpointer (P) für alle Zuschauer sichtbar, Rückgängig mit Strg+Z, Esc beendet das Werkzeug.
- Mehrere Fernbediener gleichzeitig: Mauszeiger der anderen erscheinen farbig im Bild, der eigene bleibt unmarkiert; die Leiste zeigt alle Teilnehmer mit Farbe.
- Ohne aktive Anzeige erscheint ein Hinweis, die Verbindung kommt selbst zurück.
- Übertragen werden nur so viele Bildpunkte wie angezeigt (weniger Bandbreite).

Windows
- Agent läuft im Hintergrund ohne Konsolenfenster; Symbol im Infobereich mit Status, Neustart und Beenden.
- Hinweis vor Ort unten rechts, solange jemand fernsteuert oder zusieht (mit Kontonamen).
- Installer: Port 16500, keine IP-Abfrage, alle Quelladressen zugelassen, Windows-Firewall für private und Domänennetze standardmäßig geöffnet.
- Dateitransfer: Laufwerke wie C: werden richtig erkannt; auf der lokalen Seite lassen sich Desktop, Dokumente, Downloads, Bilder, Videos und Musik mit einem Klick freigeben.
- agent.log wird ab 10 MB rotiert.

Hinweise
- Browser geben ganze Laufwerke (C:\) und Systemordner nie für Webseiten frei. Dateien von dort aus dem Explorer auf die Remote-Seite ziehen.
- Ohne angeschlossenen Monitor erzeugt Windows kein Bild; dafür einen HDMI-/DisplayPort-Dummy oder einen virtuellen Bildschirmtreiber verwenden.
- Bestehende Installationen: Setup erneut ausführen und „Port und Protokolle neu festlegen“ wählen, um auf Port 16500 und alle Quelladressen umzustellen.
