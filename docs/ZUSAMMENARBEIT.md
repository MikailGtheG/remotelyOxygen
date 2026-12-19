# Gemeinsame Fernsteuerung

Mehrere Fernbediener können gleichzeitig auf denselben Rechner zugreifen, wie bei RemotelyAnywhere.

## Mauszeiger der anderen

Windows hat einen gemeinsamen Systemzeiger. Damit jeder sieht, wer wo ist, zeichnet der Agent die Position
der **anderen** Fernbediener als farbigen Pfeil ins Bild (drei Sekunden nach der letzten Bewegung). Der eigene
Zeiger bleibt unmarkiert. Jede Sitzung bekommt eine feste Farbe, solange sie verbunden ist; die Leiste der
Fernsteuerung zeigt die Teilnehmer mit ihrer Farbe („Sie“ zuerst).

## Whiteboard und Laserpointer

Admins und Gäste mit Bedienrecht können auf dem Bild zeichnen (Taste W) oder zeigen (Taste P). Esc beendet das
Werkzeug, Strg+Z entfernt den letzten eigenen Strich. Markierungen sehen alle, die diesen Rechner gerade
fernsteuern oder überwachen. Striche bleiben zehn Minuten, der Laserpunkt drei Sekunden.

Der Benutzer vor Ort sieht die Markierungen nicht auf seinem Bildschirm; er sieht den Hinweis auf den
Fernzugriff unten rechts.

Technik: Nachrichten über die bestehende Eingabeverbindung (`/api/remote/input`), Koordinaten 0 bis 10000:

```json
{"t":"an","tool":"pen","pts":[[1200,3400],[1300,3410]]}   // Strich, höchstens 512 Punkte
{"t":"an","tool":"laser","x":5000,"y":5000}
{"t":"an","tool":"undo"}
{"t":"an","tool":"clear"}
```

Höchstens 256 Striche gleichzeitig. Verbindungen „nur ansehen“ können nicht zeichnen. Zusätzlich gibt es
`POST /api/remote/annotation` (nur Admin, Origin und CSRF) mit demselben JSON ohne `t`. Ins Audit-Log geht nur
das Löschen aller Zeichnungen.

Der Server meldet Teilnehmer über dieselbe Verbindung: `{"t":"peers","list":[{"name":"…","color":"#1ec8ff","me":true}]}`.

## Bildgröße und Vollbild

- **Einpassen:** ganzer Bildschirm sichtbar, Seitenverhältnis bleibt.
- **Strecken:** füllt Fenster oder Bildschirm vollständig (Standard im Vollbild).
- **Originalgröße 1:1:** mit Bildlaufleisten.

Fenster und Vollbild merken sich ihre Skalierung getrennt. Im Vollbild (F11 oder Knopf) ist nur der entfernte
Bildschirm zu sehen; die Leiste erscheint, wenn die Maus an den oberen Rand fährt.

Der Browser fordert nur so viele Bildpunkte an, wie er anzeigt (`width`/`height` am Bildstrom, höchstens die
echte Auflösung). Das spart Bandbreite, ohne das Bild unscharf zu machen.

## Bildschirmauflösung des Rechners

Unter **Optionen → Auflösung** stellt ein Admin den Hauptbildschirm des Rechners vorübergehend auf eine andere
Auflösung, wie in RA. Angeboten werden nur Auflösungen, die Windows selbst meldet (mindestens 640 × 480, gleiche
Farbtiefe). Die Änderung wird nicht gespeichert: Endet die letzte Fernsteuerung, stellt der Agent die
Windows-Einstellung wieder her. Ein Neustart oder eine Abmeldung setzt sie ebenfalls zurück.

```
GET  /api/remote/modes   → {"current":{"w":1920,"h":1080,"hz":60},"modes":[…],"changed":false}
POST /api/remote/mode    {"w":1280,"h":720}  oder  {"restore":true}
```

Beides nur für Admins; jede Änderung steht im Audit-Log (`remote.mode`).

## Ohne Monitor

Ohne aktive Anzeige bleibt die Weboberfläche erreichbar; die Fernsteuerung zeigt „Keine aktive Anzeige“ und
verbindet sich selbst wieder, sobald Windows einen Bildschirm bereitstellt. `GET /api/me` meldet dafür
`features.displayAvailable`.

Windows erzeugt ohne angeschlossenen Monitor (oder ohne virtuellen Bildschirmtreiber) kein Desktopbild. Für
Rechner ohne Monitor gibt es zwei Wege: einen HDMI- oder DisplayPort-Dummy-Stecker (gibt sich als Monitor aus)
oder einen virtuellen Bildschirmtreiber (Indirect Display Driver). Der Agent installiert keinen Treiber.
