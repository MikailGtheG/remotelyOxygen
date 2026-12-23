remotelyOxygen 0.5.0 – Windows-Dienst, gemeinsames Setup und parallele Fernsteuerung

- Eine Setup.exe wählt zwischen dem modernen Windows-Agenten und Legacy. Für Dienst und integrierten Helfer das neue Setup auf dem Zielrechner ausführen.
- Der Dienst startet beim Booten. Schon der Windows-Anmeldebildschirm ist fernsteuerbar, einschließlich Strg+Alt+Entf. Dort gibt es nur die Fernsteuerung. Nach der Windows-Anmeldung des eingerichteten Kontos einmal neu im Browser anmelden, dann stehen alle Funktionen bereit. Der lokale Dateizugriff läuft im Benutzerkontext und benötigt weiterhin eine bestätigte Kopplung.
- Chat, Teilnehmerliste und Zugriffshinweis unterscheiden Sitzungen auch bei gleichem Konto. Das lokale Chatfenster wurde überarbeitet. Der Hinweis lässt sich bis zum nächsten Teilnehmerwechsel schließen.
- Die Fernsteuerung sendet Tastenkombinationen zusammenhängend und gleicht nach Fokuswechseln den Zustand der Sondertasten ab. Ältere Browser erhalten einen Kompatibilitätshinweis.
- Die Auflösung lässt sich für den ausgewählten Bildschirm ändern. Der virtuelle Monitor gilt erst als bereit, wenn Windows eine eigene Fläche meldet. Das Setup enthält zusätzliche Formate wie 1024 × 768 und 1280 × 1024 und meldet Treiberfehler genauer.
- Sicherheit: Der Agent am Anmeldebildschirm (SYSTEM) startet nur, wenn Konfiguration und Zertifikat bereits als gewöhnliche Dateien vorhanden sind, und legt im Datenordner des Benutzers nichts an.
