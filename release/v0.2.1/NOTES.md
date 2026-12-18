remotelyOxygen 0.2.1 – grafischer Windows-Installer und sicherere Sitzungen

Neu
- Grafischer Windows-Installer (remotelyOxygen-Setup.exe): HTTPS-Port frei wählbar und vorab auf Belegung geprüft, Zugriff nur lokal oder zusätzlich für eine IP bzw. ein Netz, Firewall auf Wunsch nur für dieses Netz, Uploadgrenze und Protokollaufbewahrung. Erneutes Ausführen ändert Port und Netz; Zertifikat und Anmelderegeln bleiben.
- Der Installer richtet die geplante Aufgabe „remotelyOxygen“ ein, über die sich der Agent nach Updates neu startet.

Sicherheit und Stabilität
- Abmelden, Beenden einer Sitzung und Ablauf von Gastzugängen trennen sofort auch laufende Fernsteuerungs- und Terminalverbindungen.
- Nur echte Eingaben (Maus, Tastatur) halten eine Sitzung offen, Abfragen im Hintergrund nicht.
- Verbindungen begrenzt: höchstens 4 je Sitzung, Gäste und Nur-Ansehen-Benutzer zusammen höchstens 8 – Admins können nicht ausgesperrt werden.
- Fortgesetzte Uploads werden erst nach vollständiger Übertragung übernommen; das Original bleibt bei Abbruch erhalten.
- Updates: Manifest wird vor dem Austausch erneut gegen die Signatur geprüft, Rückweg wird vorher gespeichert.
- Datenordner unter Windows mit sprachunabhängigen Gruppen-SIDs abgesichert (auch auf deutschem Windows).

Die Windows-Programme sind kompiliert und statisch geprüft. Der Installer wird bei jeder Änderung automatisch auf einem Windows-Server installiert, erneut installiert und deinstalliert.
