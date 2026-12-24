# remotelyOxygen 0.6.0

## Neu: Anmeldung am Active Directory

- Unter **Sicherheit → AD-Anmeldung** einstellbar, unabhängig davon, ob der Rechner selbst in der Domäne ist.
- Rechte über zwei AD-Gruppen: Vollzugriff und nur Ansehen; verschachtelte Gruppen zählen mit.
- Nur verschlüsselt (LDAPS oder StartTLS), das Zertifikat wird immer geprüft. Eine eigene CA lässt sich hinterlegen.
- „Anmeldung prüfen …“ testet ein Konto, bevor gespeichert wird.
- Konten des Computers funktionieren weiter.

Voraussetzung: Der Domänencontroller hat ein Zertifikat, das auf seinen Namen ausgestellt ist, und gehört der
Rechner nicht zur Domäne, muss sein Name auflösbar sein.

## Sonstiges

- Das Setup nennt als Herausgeber „remotelyOxygen“.
