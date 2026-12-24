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
| Manipulierte Updates | Ed25519-signiertes Manifest (Schlüssel offline), SHA-256 und Größe je Datei, kein Downgrade, reproduzierbare Builds, Rollback. Details in [UPDATES.md](UPDATES.md) |
| Gast mit Einladungslink | Link enthält das Geheimnis nur im URL-Fragment (geht nie an Server-Logs/Proxys), gespeichert wird nur SHA-256, einmal einlösbar, befristet, Gast erreicht nur Fernsteuerung |

## Regeln im Code

1. **Kein Zugriff ohne Rolle.** Jeder Handler wird über `web.Require(role, …)` registriert. Einen Handler ohne Rollenangabe gibt es nicht, außer Login und statischen Dateien.
2. **Schreibende Aufrufe:** nur `POST` mit `Origin` = eigener Host **und** `X-Oxygen-CSRF` = Token der Sitzung.
3. **WebSockets:** `Origin` muss stimmen, Sitzung und Rolle werden beim Handshake geprüft, Nachrichten sind auf 1 MiB begrenzt.
4. **Sitzungen:** 256-Bit-Zufall, serverseitig gespeichert. Leerlauf-Ablauf nach 30 Minuten, absoluter Ablauf nach 12 Stunden, beim Abmelden sofort ungültig.
5. **Passwörter** werden vom Agenten nie gespeichert oder protokolliert. Die Oberfläche hält das eigene Kennwort nur im Arbeitsspeicher des Tabs (siehe „Gesicherter Desktop“). Die Windows-Anmeldung prüft per `LogonUserW`, das Token wird danach sofort geschlossen.
6. **OIDC:** Authorization Code mit PKCE (S256), `state` und `nonce` an die Sitzung gebunden, ID-Token-Signatur (RS256/ES256) über JWKS geprüft, `iss`, `aud`, `exp`, `nonce` geprüft. Keine Rolle ohne passende Gruppe.
7. **Audit:** Anmeldung (erfolgreich und fehlgeschlagen), Start und Ende von Fernsteuerung und Terminal, jede Dateiänderung, jedes Beenden eines Prozesses. Das Protokoll ist JSON Lines, Passwörter und Dateiinhalte stehen nie darin.
8. **Fehlermeldungen** nach außen sind knapp, Details stehen nur im Log.

### Content-Security-Policy

```
default-src 'none'; script-src 'self'; style-src 'self'; style-src-elem 'self' 'unsafe-inline';
style-src-attr 'none'; img-src 'self' blob: data:; connect-src 'self'; frame-ancestors 'none'; …
```

Einzige Lockerung: `style-src-elem 'unsafe-inline'`, weil xterm.js zur Laufzeit `<style>`-Elemente für Farben und Zellgrößen anlegt. Skripte sind davon nicht betroffen. Die Oberfläche erzeugt kein HTML aus Daten, deshalb gibt es keinen Weg, fremde Styles einzuschleusen.

## Anmeldebildschirm (0.5)

Ist niemand an der Konsole angemeldet, startet der Dienst den Agenten als SYSTEM auf dem Desktop des Anmeldebildschirms. Anders gibt Windows Bild und Eingabe dort nicht frei. Das ist immer aktiv.

| Thema | Umsetzung |
|---|---|
| Umfang | nur Fernsteuerung (Bild, Eingabe, Auflösung, virtueller Monitor). Alle übrigen Routen antworten mit 503, auch für Admins. Es gilt eine Positivliste (`signInPaths`), neue Routen sind also zunächst gesperrt. |
| Zugang | dieselbe Anmeldung, Drosselung, IP-Filter und Rollen wie sonst. Für den Desktop ist danach zusätzlich die Windows-Anmeldung nötig. |
| Programmdatei | der Dienst startet nur Programme unter `Program Files`. Bei einem anderen Installationsordner bleibt der Anmeldebildschirm unerreichbar, das Setup weist darauf hin. |
| Dateien | SYSTEM liest Konfiguration und Zertifikat nur. Protokolle liegen in `Program Files\remotelyOxygen Service\data`, lesbar für SYSTEM und Administratoren. Das Journal des Agenten zeigt sie mit an. |
| Übergabe | bei jeder Windows-Anmeldung endet der SYSTEM-Agent, der Agent des Benutzers übernimmt den Port. Web-Sitzungen werden nicht übertragen. Liegt das Kennwort noch im Browser-Tab, meldet sich die Oberfläche selbst wieder an. |
| Strg+Alt+Entf | die Richtlinie `SoftwareSASGeneration` wird nur für den Augenblick gesetzt und danach auf den vorigen Wert gebracht. |

## Gesicherter Desktop: Sperrbildschirm und UAC (0.5)

Ist jemand angemeldet, hält der Dienst statt des Anmeldebildschirm-Agenten einen SYSTEM-Prozess ohne Netzwerkzugang bereit (`oxygen-agent.exe -secure`, der Broker). Der Agent des Benutzers holt darüber Bild und Eingabe, solange Windows den gesicherten Desktop zeigt.

| Thema | Umsetzung |
|---|---|
| Zugang zum Broker | nur über einen Unix-Socket in `Program Files\remotelyOxygen Service\data`, den nur SYSTEM und Administratoren öffnen dürfen. Programme ohne erhöhte Rechte können darüber keine UAC-Abfrage bestätigen. |
| Wer darf bedienen | nur die Rolle `admin`. Gäste mit Eingaberecht sind auf dem gesicherten Desktop gesperrt. |
| Anmeldeangebot | erkennt der Broker ein Kennwortfeld von Windows (`LogonUI.exe`, `consent.exe`, `CredentialUIBroker.exe` aus System32), bietet die Fernsteuerung die Anmeldung mit dem eigenen Windows-Konto an. |
| Kennwort | bleibt nur im Arbeitsspeicher des Browser-Tabs, bis zum Abmelden, Ablauf, Neuladen oder Schließen. Der Agent bekommt es erst beim Klick, prüft es, tippt es ein und vergisst es. Es steht in keiner Datei und in keinem Protokoll. |
| Kein Tippen ins falsche Feld | unmittelbar vor dem Kennwort muss der Tastaturfokus auf einem Windows-Kennwortfeld liegen, sonst bricht der Vorgang ab. Bei PIN-Abfragen und gesperrten Sitzungen anderer Konten wird nichts eingegeben. |
| Protokoll | `remote.signin` und `remote.signin.fail` mit Konto und Adresse |

## Verwaltungsfunktionen (Phase 2)

| Thema | Umsetzung |
|---|---|
| Dienste, Registrierung, Benutzer, Aufgaben, Freigaben, Zeit, Umgebung | Windows-APIs direkt (SCM, Registry, NetUser*) oder feste PowerShell-Skripte. Benutzerwerte nur über Umgebungsvariablen `OXY_*` und `-EncodedCommand`, vorher per Regex geprüft. Keine Zeichenketten-Verkettung zu Befehlen. |
| Registrierung löschen | Schutz vor dem Löschen von Wurzel- und Systemschlüsseln (Mindesttiefe) |
| Parser für Systemausgaben | Fuzz-getestet (`FuzzParsers`), Ausgaben auf 32 MB und Zeitlimits begrenzt |
| Selbstaussperrung | IP-Filter und Zugriffsregeln werden abgelehnt (HTTP 409), wenn sie die eigene Sitzung aussperren würden |
| Login-Sperre | einstellbar (Fehlversuche, Zeitfenster), gesperrte IPs einsehbar und entsperrbar |
| Sitzungen | einsehbar und einzeln beendbar; nur ein abgeleiteter Schlüssel verlässt den Server, nie die Sitzungs-ID |
| Portweiterleitung | nur mit Pflicht-Allowlist, höchstens 64 Verbindungen je Regel |
| E-Mail-Meldungen | nur TLS/STARTTLS, Schutz gegen Header-Injection, Passwort wird nie an die Oberfläche zurückgegeben |
| Zertifikat | Upload wird vor dem Übernehmen geprüft, Austausch ohne Neustart |
| Konfiguration | Änderungen atomar über `Config.Change` (prüfen, speichern, übernehmen); ungültige Werte werden abgelehnt |
| Stabilität | `recoverer` fängt Paniken je Anfrage ab, Race-Detector-Tests, Begrenzung gleichzeitiger Verwaltungsaufrufe |

Jede ändernde Aktion steht im Audit-Log; Passwörter werden nie protokolliert. Das Audit-Log wird nach
`audit_keep_days` bereinigt.

## Anmeldung am Active Directory

Unabhängig von der Domänenmitgliedschaft des Rechners, standardmäßig aus (`ad` in `config.json`, Seite
„AD-Anmeldung“).

| Thema | Umsetzung |
|---|---|
| Transport | nur LDAPS oder StartTLS, TLS ≥ 1.2, Zertifikat wird immer geprüft (eigene CA hinterlegbar); kein „ignorieren“ |
| Kennwort | Bindung mit dem eigenen Konto, kein Dienstkonto, nichts wird gespeichert; leere Kennwörter werden vor der Verbindung abgewiesen |
| LDAP-Injection | Filter werden als BER-Struktur gebaut, nie als Text; Kontonamen werden zusätzlich geprüft |
| Rechte | zwei AD-Gruppen (Vollzugriff, nur Ansehen), verschachtelte Mitgliedschaften zählen; ohne Gruppe kein Zugang. Die primäre Gruppe zählt nicht |
| Missbrauch | dieselbe Login-Sperre wie bei lokalen Konten, gleiche Fehlermeldung bei falschem Namen und Kennwort, Audit-Log |
| Änderungen | beim Speichern enden andere AD-Sitzungen. Laufende Sitzungen prüfen das AD nicht erneut: ein im AD gesperrtes Konto behält seine Sitzung bis zum Ablauf (30 min Leerlauf, höchstens 12 h) oder bis sie beendet wird |

AD-Sitzungen gelten nicht als Windows-Konto dieses Rechners: keine Anmeldung am Windows-Bildschirm mit den
eingegebenen Daten und keine Kennwortänderung.

## Bekannte Grenzen

- Terminal und Dateiverwaltung laufen mit den Rechten des Agent-Prozesses. In Phase 1 sind das die Rechte des Benutzers, unter dem der Agent läuft, und deshalb nur mit Rolle `admin` erreichbar. Ab Phase 2 läuft der Agent als SYSTEM, dann werden Terminal und Dateien mit dem Token des angemeldeten Windows-Kontos ausgeführt.
- Sperrbildschirm und UAC-Dialoge sind nur in der Konsolensitzung bedienbar und nur, wenn das eingerichtete Windows-Konto Administrator ist (siehe „Gesicherter Desktop“). In Remotedesktop-Sitzungen bleiben sie gesperrt.
- Linux: Anmeldung in Phase 1 nur über OIDC. Lokale Linux-Konten (PAM) folgen in Phase 3.

### Sitzungsende und Belastungsgrenzen

Abmelden, administratives Beenden, Ablauf und Widerruf von Gastzugängen schließen auch bestehende Terminal-, Eingabe- und Bildverbindungen. Leseabfragen im Hintergrund verlängern die Sitzung nicht. Schreibende Aktionen und `POST /api/activity` mit gültigem Origin und CSRF-Token verlängern die Leerlauffrist. Die absolute Frist und die Endzeit für Gäste bleiben unverändert.

Der Agent begrenzt Terminal-, Bild- und Eingabeverbindungen zusammen auf 16, davon höchstens 4 je Sitzung und höchstens 8 für alle Nicht-Admins (Rolle `view`, Gäste) zusammen. So kann kein Gast die Plätze der Admins belegen. Aufwendige Dateioperationen sind auf 8 begrenzt. Die Oberfläche meldet echte Eingaben (Maus, Tastatur) höchstens einmal pro Minute über `/api/activity`. Bei Überlastung antwortet er mit HTTP 429. Abmelden bleibt möglich. Beim Fortsetzen eines Uploads wird zuerst eine temporäre Datei aufgebaut. Bei 0 oder fehlendem Eintrag gilt keine Größenbeschränkung. Ein positives Limit gilt für das gesamte Ergebnis. Beim Fortsetzen muss neben der bisherigen Datei genug Platz für die vollständige neue Datei frei sein. Die Inhaltsprüfung des vorhandenen Dateianfangs muss der Client vornehmen.

## Gemeinsame Fernsteuerung (0.3)

| Thema | Umsetzung |
|---|---|
| Whiteboard, Laser, fremde Mauszeiger | nur über die bereits geprüfte Eingabeverbindung oder `POST` mit Origin und CSRF; Verbindungen „nur ansehen“ können nicht zeichnen. Koordinaten 0–10000, höchstens 512 Punkte je Strich und 256 Striche, Nachricht höchstens 1 MB. Farben und Markierungen verschwinden mit der Sitzung. |
| Bildschirmauflösung | nur Admins, nur Modi aus Windows' eigener Liste (geprüft mit `CDS_TEST` vor dem Umschalten), nie in die Registry geschrieben; automatische Rückstellung, wenn die letzte Fernsteuerung endet. Jede Änderung im Audit-Log (`remote.mode`). |
| Hinweis vor Ort | Solange Bild oder Eingabe verbunden sind, zeigt Windows oben mittig einen Hinweis mit den Kontonamen. Über × lässt er sich bis zum nächsten Teilnehmerwechsel ausblenden, das Symbol im Infobereich zeigt den Zugriff weiter an. Am Anmeldebildschirm erscheint kein Hinweis, der Zugriff steht im Protokoll. |

## Monitore, virtueller Monitor, Helfer, Windows XP (0.4)

| Thema | Umsetzung |
|---|---|
| Monitorauswahl | Ausschnitt je Betrachter aus der gemeinsamen Aufnahme; Eingaben werden auf den gewählten Monitor umgerechnet und auf den Desktop begrenzt. Unbekannte Monitornummern zeigen den ganzen Desktop. |
| Virtueller Monitor | Virtual Display Driver (MIT, signiert, feste Version, Katalogsignatur in der CI geprüft). Seine Steuer-Pipe ist für alle Benutzer beschreibbar (Anzahl der Monitore, Neustart des Treibers – keine Codeausführung, aber Störung möglich). Deshalb: nur auf Wunsch installiert (Setup-Aufgabe `vdd`), Gerät nur aktiv, solange gebraucht (kein Monitor / Sitzung / dauerhaft), sonst deaktiviert und die Pipe existiert nicht; Einstellungen schreibgeschützt im Programmordner; Signaturzertifikat nur während der Installation vertrauenswürdig. Schalten nur Admins, im Audit-Log (`remote.virtual`). Der Hinweis „Fernzugriff aktiv“ bleibt auf dem Hauptbildschirm. |
| Oxygen-Helfer | nur `127.0.0.1:16501`, Host-Kopf geprüft, Kopplung je https-Origin nach Bestätigung am PC (Standard „Nein“), 60 s Sperre nach Ablehnung, Schlüssel nur als SHA-256 gespeichert, Rechte des angemeldeten Benutzers. CSP der Weboberfläche erlaubt zusätzlich nur diese eine Adresse. Details: [HELFER.md](HELFER.md). |
| Uploads in Abschnitten | `append=1` hängt nur an, wenn Größe und Identität der Datei stimmen; bei Fehler Rückkürzung auf den alten Stand. Ein Protokolleintrag je Datei. |
| Legacy-Agent (XP) | gleiche Regeln wie der Agent: nur Administratoren, `__Host-`-Cookie mit SameSite=Strict, Origin + CSRF für alles außer GET, Sperre nach 5 Fehlversuchen in 15 min, TLS 1.2 nur ECDHE mit AES-GCM/ChaCha20, Datenordner nur SYSTEM/Admins, Protokoll ohne Passwörter. Grenzen: kein Strg+Alt+Entf, kein Sperrbildschirm, kein Papierkorb, keine signierten Updates – XP selbst bekommt keine Sicherheitsupdates mehr; nur in abgeschotteten Netzen betreiben. |
