# Sicherheitskonzept von remotelyOxygen

Fernwartung ist ein Generalschlüssel für den Rechner. Jede Entscheidung hier geht davon aus, dass der Agent aus dem Internet erreichbar sein könnte, auch wenn wir das nicht empfehlen.

## Was bei RemotelyAnywhere 12 strukturell problematisch ist – und was wir anders machen

| RemotelyAnywhere 12 | remotelyOxygen |
|---|---|
| Fernsteuerung über ActiveX/Java-Plugins (nur IE) | Reines HTML/JS, keine Plugins |
| Sitzungs-ID auch in URLs (`rasid=` in Links und Formularen) | Sitzung **nur** im Cookie `__Host-oxy_sid` (`Secure`, `HttpOnly`, `SameSite=Strict`, Host-gebunden) |
| Eigene OpenSSL-Kopie im Installer, Aktualisierung hängt am Hersteller | Go `crypto/tls`, TLS 1.2 nur mit AEAD-Suites, bevorzugt TLS 1.3 |
| C/C++-Codebasis | Speichersicheres Go, keine Fremdbibliotheken im Agenten |
| NTLM über HTTP | Formular-Login mit Windows-Konto oder OIDC |
| Template-Sprache, die Werte ohne erkennbares Escaping in HTML einsetzt | UI ist statisch, Daten kommen per JSON und werden nur über `textContent` ins DOM geschrieben |

## Angreifer und Schutzziele

| Angreifer | Schutz |
|---|---|
| Unbekannt im Netz | TLS, Anmeldung vor jeder Funktion, Drosselung pro IP **und** pro Benutzername, keine Angaben zur Version vor der Anmeldung |
| Angemeldeter Benutzer mit Leserechten | Rollen: `view` sieht nur Bildschirm und Systeminfo, alles andere braucht `admin`. Die Prüfung passiert serverseitig bei jedem Aufruf. |
| Fremde Webseite im Browser des Admins (CSRF, Cross-Site-WebSocket) | `SameSite=Strict`, `Origin`-Prüfung bei jedem schreibenden Aufruf und jedem WebSocket, zusätzlich CSRF-Token im Header |
| XSS / eingeschleuste Inhalte | Strenge CSP (`script-src 'self'`, kein `unsafe-inline`, kein `eval`), keine HTML-Erzeugung aus Daten, `X-Content-Type-Options`, `frame-ancestors 'none'` |
| Lokaler Benutzer ohne Adminrechte | Konfiguration und Schlüssel liegen in `%ProgramData%\remotelyOxygen` mit ACL nur für SYSTEM und Administratoren. Der Sitzungs-Helfer nimmt nur Verbindungen mit Einmal-Geheimnis an. |
| Manipulierte Updates | Phase 5: signierte Releases (minisign/Sigstore), reproduzierbare Builds |

## Regeln im Code

1. **Kein Zugriff ohne Rolle.** Jeder Handler wird über `web.Require(role, …)` registriert. Einen Handler ohne Rollenangabe gibt es nicht, außer Login und statischen Dateien.
2. **Schreibende Aufrufe:** nur `POST` mit `Origin` = eigener Host **und** `X-Oxygen-CSRF` = Token der Sitzung.
3. **WebSockets:** `Origin` muss stimmen, Sitzung und Rolle werden beim Handshake geprüft, Nachrichten sind auf 1 MiB begrenzt.
4. **Sitzungen:** 256-Bit-Zufall, serverseitig gespeichert. Leerlauf-Ablauf nach 30 Minuten, absoluter Ablauf nach 12 Stunden, beim Abmelden sofort ungültig.
5. **Passwörter** werden nie gespeichert oder protokolliert. Die Windows-Anmeldung prüft per `LogonUserW`, das Token wird danach sofort geschlossen.
6. **OIDC:** Authorization Code mit PKCE (S256), `state` und `nonce` an die Sitzung gebunden, ID-Token-Signatur (RS256/ES256) über JWKS geprüft, `iss`, `aud`, `exp`, `nonce` geprüft. Keine Rolle ohne passende Gruppe.
7. **Audit:** Anmeldung (erfolgreich und fehlgeschlagen), Start und Ende von Fernsteuerung und Terminal, jede Dateiänderung, jedes Beenden eines Prozesses. Das Protokoll ist JSON Lines, Passwörter und Dateiinhalte stehen nie darin.
8. **Fehlermeldungen** nach außen sind knapp, Details stehen nur im Log.

### Content-Security-Policy

```
default-src 'none'; script-src 'self'; style-src 'self'; style-src-elem 'self' 'unsafe-inline';
style-src-attr 'none'; img-src 'self' blob: data:; connect-src 'self'; frame-ancestors 'none'; …
```

Einzige Lockerung: `style-src-elem 'unsafe-inline'`, weil xterm.js zur Laufzeit `<style>`-Elemente für Farben und Zellgrößen anlegt. Skripte sind davon nicht betroffen. Die Oberfläche erzeugt kein HTML aus Daten, deshalb gibt es keinen Weg, fremde Styles einzuschleusen.

## Bekannte Grenzen in Phase 1

- Terminal und Dateiverwaltung laufen mit den Rechten des Agent-Prozesses. In Phase 1 sind das die Rechte des Benutzers, unter dem der Agent läuft, und deshalb nur mit Rolle `admin` erreichbar. Ab Phase 2 läuft der Agent als SYSTEM, dann werden Terminal und Dateien mit dem Token des angemeldeten Windows-Kontos ausgeführt.
- Ohne Dienst (Phase 1) keine Bedienung von Sperrbildschirm, Anmeldemaske und UAC.
- Linux: Anmeldung in Phase 1 nur über OIDC. Lokale Linux-Konten (PAM) folgen in Phase 3.
