remotelyOxygen 0.4.0 – Monitore, virtueller Monitor, alle Laufwerke ohne ActiveX, neuer Chat, Windows XP

Fernsteuerung
- Monitore: alle zusammen oder einen einzelnen Monitor zeigen und steuern (Menü „Monitore“); Maus, Tastatur und Whiteboard werden auf den gewählten Monitor umgerechnet, die Auswahl wird je Rechner gemerkt.
- Virtueller Monitor (Setup-Aufgabe „Virtuellen Monitor bereitstellen“): schaltet sich automatisch ein, wenn kein Monitor angeschlossen ist; Admins können ihn für die Sitzung (unsichtbar am Ort, danach wieder aus) oder dauerhaft einschalten. Der Hinweis „Fernzugriff aktiv“ bleibt am Hauptbildschirm.
- Teilnehmer-Legende: wer von welchem Rechner zugreift, welcher Windows-Benutzer dort angemeldet ist (über den Oxygen-Helfer), IP-Adresse, Browser, seit wann, steuert oder sieht zu. Details nur für Admins.
- Chat-Seitenleiste direkt in der Fernsteuerung.

Dateitransfer
- Alle Laufwerke des eigenen PCs (C:\, D:\, Netzlaufwerke) links wie bei RemotelyAnywhere – ohne ActiveX über den Oxygen-Helfer (einmal am PC bestätigen).
- Übertragungen zwischen Helfer und Rechner in beide Richtungen, beliebig groß, mit Änderungsdatum.

Chat
- Chatfenster am Rechner statt Meldungsbox: Verlauf mit Absender und Uhrzeit, Antworten vom Rechner, „Gelesen“, Zähler für ungelesene Nachrichten in Menü und Fenstertitel. Nachrichtentexte stehen nicht mehr im Audit-Log.

Verteilung
- Stille Installation: /VERYSILENT mit /PORT, /CONFIG, /LOGDAYS, /NETWORK, /USER, /RESULT und /MERGETASKS (firewall, desktop, helper, vdd); Installation als SYSTEM (GPO, Intune) ermittelt das angemeldete Konto. Anleitung: docs/VERTEILUNG.md.

Windows XP
- Legacy-Agent oxygen-legacy-agent-windows-386.exe: Fernsteuerung mit Monitorauswahl und Dateitransfer mit derselben Weboberfläche; Installation per Doppelklick oder -install -silent. Mit -install-helper wird er zum Oxygen-Helfer für XP-Arbeitsplätze (Supermium). Anleitung: docs/LEGACY.md. Prüfsummen in LEGACY-SHA256SUMS.

Sicherheit
- Treiber des virtuellen Monitors nur bei Bedarf aktiv (seine Steuer-Pipe existiert sonst nicht), Einstellungen schreibgeschützt, Signatur in der CI geprüft.
- Oxygen-Helfer nur auf 127.0.0.1, Kopplung je Weboberfläche nach Bestätigung, Schlüssel nur als Hash gespeichert.
- Details: docs/SICHERHEIT.md (Abschnitt 0.4).
