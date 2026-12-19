remotelyOxygen 0.4.1 – Korrektur des Installers

- Behoben: Mit der Standardauswahl „Windows-Firewall öffnen (alle Quelladressen)“ brach das Setup bei
  „Einrichtungsschritt -Action Register … fehlgeschlagen (Code 1)“ ab; Agent und geplante Aufgabe wurden nicht eingerichtet.
  Ursache: Das Hilfsskript wies dem geprüften Parameter -Firewall den Wert „Any“ zu, den die Prüfregel ablehnt.
- Die Windows-CI installiert jetzt auch mit dieser Standardauswahl und prüft Firewall-Regel und geplante Aufgabe.

Wer 0.4.0 installieren wollte: einfach das Setup 0.4.1 ausführen – es setzt die abgebrochene Installation fort.
