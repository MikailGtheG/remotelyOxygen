remotelyOxygen 0.2.2 – Uploads unbegrenzt, Installer-Korrekturen

Neu und geändert
- Dateiuploads sind standardmäßig unbegrenzt und werden direkt gestreamt, auch über 4 GiB. Eine Grenze lässt sich weiterhin unter Einstellungen → Erweiterte Optionen setzen (leer oder 0 = unbegrenzt).
- Installer: Option „Nur das Uploadlimit aufheben“ für bestehende Installationen; das Feld für die Uploadgröße entfällt.
- Wer von 0.2.1 aktualisiert, behält eine dort gespeicherte Grenze (früher Standard 4096 MiB), bis sie im Installer oder in den Einstellungen aufgehoben wird.

Korrekturen
- Installer: Startmenü- und Desktop-Verknüpfungen zeigten immer auf Port 2000, auch bei anderem gewähltem Port.
- Installer prüft nach dem Start, ob der Agent lokal mit genau dem konfigurierten Zertifikat antwortet (Byte-Vergleich, funktioniert auch mit eigenem Zertifikat ohne 127.0.0.1 als Namen und bei IP-Filter ohne Loopback). Bei einem Fehler endet das Setup mit Code 10 und nennt die Ursache.
- Datenordner: Rechte werden nur am Ordner gesetzt und an alle Dateien vererbt; alte explizite Freigaben verschwinden bei einer Reparatur. Ein Datenordner, der eine Verknüpfung ist, wird abgelehnt.
- Oberfläche: Formular-Fußleisten bündig mit der Eingabespalte, kein „null“ mehr unter Updates und Zertifikat, lesbare Speicherwerte, leere Hardware-Karte zeigt einen Hinweis.
