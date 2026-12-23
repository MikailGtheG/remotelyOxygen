remotelyOxygen 0.5.1 – Remotedesktop, Anmelden mit dem eigenen Konto, Firewall-Korrektur

Fernsteuerung
- Arbeitet jemand per Remotedesktop, folgt die Fernsteuerung dem Bildschirm, den der Bediener tatsächlich sieht, statt den leeren Anmeldebildschirm der Konsole zu zeigen.
- Nach der Windows-Anmeldung übernimmt der Agent des Benutzers nahtlos: Der Browser bleibt angemeldet, danach stehen sofort alle Funktionen bereit.
- Anmelde-, Sperrbildschirm und UAC-Abfrage: Admins mit Windows-Konto können sich mit dem eigenen Kennwort anmelden bzw. bestätigen. Das Kennwort wird vorher geprüft (kein Fehlversuch am Rechner, Sperre nach Fehlversuchen), nur in ein fokussiertes Kennwortfeld getippt und weder gespeichert noch protokolliert.
- Dateitransfer: Doppelklick öffnet Ordner bzw. überträgt Dateien.

Installer – behoben
- Die Firewall-Regel galt nur für die Profile „Domäne“ und „Privat“. In Netzen, die Windows als „Öffentlich“ einstuft (ohne Gateway, neue Adapter, viele VM- und Industrienetze), blieb der Port zu. Die Regel gilt jetzt für alle Profile; die Quelladressen bleiben wie konfiguriert.
- Bei einem Update mit übernommener Konfiguration wurde die Firewall nie angefasst – eine fehlende Regel (z. B. nach dem abgebrochenen Setup 0.4.0) blieb für immer weg. Die Firewall-Aufgabe ist jetzt auch beim Update wählbar und stellt die Regel mit den Quelladressen aus der Konfiguration wieder her; ohne die Aufgabe wird eine vorhandene Regel an Port, Programm und Profile angeglichen.
- Die Windows-CI prüft Profil, Port und die Reparatur beim Update.
