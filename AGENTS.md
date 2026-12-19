# Hinweise für KI-Coding-Agenten (AI Notice)

Diese Datei richtet sich an jeden KI-Agenten, der in diesem Repository arbeitet: Codex, Copilot, Cursor, Aider,
Gemini, Devin, weitere Claude-Instanzen und andere. Lies sie vollständig, **bevor** du etwas änderst.
Sie gilt zusammen mit `docs/SICHERHEIT.md`, `docs/ARCHITEKTUR.md`, `docs/UPDATES.md` und `docs/GESTALTUNG.md`.

Eigentümer des Projekts ist Mikail Erarslan (MikailGtheG). Bei Widersprüchen gilt, was er sagt.

---

## 1. Zuständigkeiten – damit niemand gegeneinander arbeitet

| Bereich | Zuständig | Du darfst |
|---|---|---|
| `web/` (HTML, CSS, JavaScript, Symbole, Logo) | **ausschließlich Claude** | **nichts ändern.** Auch keine „kleinen Korrekturen“, keine Formatierung, kein Umbenennen. |
| `docs/GESTALTUNG.md` (Gestaltungsregeln) | **ausschließlich Claude** | nur lesen |
| `test/e2e.py` (Browser-Test der Oberfläche) | Claude | nur lesen; fällt er nach deiner Backend-Änderung um, beschreibe es im PR |
| `internal/`, `cmd/` (Go) | alle Agenten | ändern nach den Regeln unten |
| Go-Tests (`*_test.go`), Fuzz-Korpus | alle Agenten | ergänzen, nie abschwächen |
| `deploy/`, `build.sh`, `scripts/` | alle Agenten | ändern, wenn die Aufgabe es verlangt |
| `docs/ARCHITEKTUR.md`, `docs/SICHERHEIT.md`, `docs/UPDATES.md`, `README.md` | alle Agenten | aktuell halten, wenn sich Verhalten ändert |
| `.github/workflows/release.yml`, Signierschlüssel, Tags, Releases | **nur der Eigentümer** | nichts ändern, keine Tags setzen, keine Releases anlegen |

### Warum das Frontend nur bei Claude liegt

Die Oberfläche folgt einem festen Regelwerk (`docs/GESTALTUNG.md`), das aus einer Recherche zu typischen
Merkmalen KI-generierter Oberflächen und aus HCI-Vorlesungen entstanden ist: keine Farbverläufe, keine
Symbolkacheln, keine Akzentstreifen, feste Abstandsskala, Fluent-Maße, RA-Menüstruktur, Dunkelmodus über
Variablen. Mehrere Agenten mit eigenem Geschmack würden das in wenigen Commits verwässern. Deshalb:

- **Du brauchst eine neue Ansicht oder ein neues Bedienelement?** Baue das Backend (Route, Datentyp, Test),
  dokumentiere die Schnittstelle im PR (Methode, Pfad, Rolle, Anfrage- und Antwort-JSON mit Beispiel) und
  schreibe darunter: `Frontend: offen für Claude`. Lege bei Bedarf ein Issue mit dem Label `frontend` an.
- **Du hast einen Fehler in `web/` gefunden?** Issue mit Label `frontend`, Schritten zum Nachstellen und
  erwarteter Wirkung. Keinen Fix committen.
- **Du änderst eine bestehende API**, die das Frontend nutzt? Nur rückwärtskompatibel (Felder hinzufügen,
  nie umbenennen oder entfernen). Ist ein Bruch unvermeidlich, erst Issue, dann warten.

## 2. Arbeitsweise

- **Branches:** `agent/<dein-name>/<thema>`, z. B. `agent/codex/linux-pam`. Nie direkt auf `main` pushen.
- **Pull Requests:** ein Thema pro PR. Beschreibung: was, warum, wie getestet, Sicherheitsfolgen.
- **Sprache:** Kommentare, Fehlermeldungen, Log-Texte, Commit-Nachrichten und Doku auf **Deutsch**.
  Bezeichner im Code auf Englisch.
- **Commits** klein und nachvollziehbar. Keine generierten Dateien (`dist/`, Binärdateien) einchecken.
- **Keine Aufräumaktionen** nebenbei (Umformatieren ganzer Dateien, Umbenennen, „Modernisieren“). Nur, was die Aufgabe verlangt.
- Unsicher? Frage im PR oder Issue, statt zu raten.

## 3. Projektüberblick

remotelyOxygen ist eine quelloffene Neuentwicklung von RemotelyAnywhere (AGPL-3.0): ein Agent pro Rechner
(Windows, Linux) mit Weboberfläche für Fernsteuerung, Dateitransfer, Terminal und Systemverwaltung.

```
cmd/oxygen-agent/     Einstieg des Agenten (Flags, Start, Update-Boot)
cmd/oxygen-release/   Release-Werkzeug: keygen, manifest, sign, verify, mirror
cmd/oxygen-setup/     Konfigurationshelfer des grafischen Windows-Installers (Port, Netz, Grenzen)
deploy/windows/       setup.iss (Inno Setup), task.ps1 (Aufgabe/Rechte/Firewall), install.ps1 (ohne Oberfläche)
internal/web/         HTTP-Server, Anmeldung, Rollen, CSRF/Origin, alle /api-Routen
internal/auth/        Sitzungen, Drosselung/Sperre, Windows-Login, OIDC
internal/admin/       System-Verwaltung hinter dem Interface admin.System (Windows, Linux, Fake)
internal/update/      signierte Updates: Manifest, Prüfung, Download, Tausch, Rollback, Spiegel
internal/config/      config.json, Validierung, atomares Change()
internal/files/ term/ remote/ sys/ portfwd/ alerts/ audit/
web/                  Oberfläche (nur Claude)
test/e2e.py           Browser-Test mit Playwright gegen den Fake-Build
```

## 4. Bauen und Testen

```sh
./build.sh                # gofmt, vet (linux/windows/oxyfake), node --check, Go-Tests, Builds, Browser-Test
SKIP_E2E=1 ./build.sh     # ohne Browser-Test
go test -race ./...       # vor jedem PR, der nebenläufigen Code berührt
go test -run=^$ -fuzz=FuzzParsers -fuzztime=60s ./internal/admin   # nach Änderungen an Parsern
go build -tags oxyfake -o /tmp/oxy-test ./cmd/oxygen-agent          # Test-Build mit nachgebildetem System
```

Ein PR ist nur fertig, wenn `./build.sh` ohne Fehler durchläuft. Windows-Code muss mindestens
`GOOS=windows go vet ./...` (amd64 **und** arm64) bestehen.

## 5. Sicherheitsregeln (nicht verhandelbar)

Fernwartung ist ein Generalschlüssel. Eine neue Funktion ist nie ein Grund, Schutz abzuschwächen.

1. **Nur Go-Standardbibliothek.** Keine neuen Module in `go.mod`. Ausnahme nur nach Freigabe durch den Eigentümer.
2. **Jede `/api`-Route** läuft über `s.require(rolle, …)`. Schreibende Aufrufe nur `POST`, mit Origin- und CSRF-Prüfung
   (macht `require` automatisch). Keine Route ohne Rolle, keine Sonderwege.
3. **Keine Shell-Interpolation.** Externe Programme nur mit festen Argumentlisten. Benutzerwerte gelangen in
   PowerShell nur über Umgebungsvariablen `OXY_*` und feste Skripte mit `-EncodedCommand`. Werte vorher mit den
   Regexen in `internal/admin/util.go` prüfen.
4. **Audit:** jede verändernde Aktion schreibt einen Eintrag ins Audit-Log. **Nie** Passwörter, Tokens,
   Schlüssel oder Dateiinhalte protokollieren.
5. **CSP, Cookies, Header** in `internal/web` nicht lockern.
6. **Eingaben begrenzen:** Größen (`http.MaxBytesReader`), Zeitlimits, Anzahl. Parser für fremde Daten bekommen einen Fuzz-Test.
7. **Konfiguration** nur über `Config.Change()` ändern (prüft, speichert atomar). Selbstaussperrung verhindern
   (siehe IP-Filter und Zugriffsregeln: Antwort 409).
8. **Updates:** Der öffentliche Schlüssel in `internal/update/manifest.go` wird nicht geändert. Die Prüfung
   (Signatur, SHA-256, Größe, HTTPS, Dateinamen) wird nie umgangen, auch nicht „nur für Tests“ außerhalb von `_test.go`.
9. **Geheimnisse:** keine Schlüssel, Passwörter oder Tokens ins Repository. `*.key` und `config.json` gehören nicht in Commits.
10. Findest du eine Sicherheitslücke: **kein öffentliches Issue**, sondern den Eigentümer direkt informieren.

## 6. Stabilität

- Kein `panic` in Anfragepfaden; Fehler zurückgeben. Der Server hat einen `recoverer`, verlass dich nicht darauf.
- Goroutinen haben ein Ende (Kontext, Schließen). Gemeinsamer Zustand mit Mutex, getestet mit `-race`.
- Externe Aufrufe mit Zeitlimit (`admin.run` macht das). Ausgaben begrenzen.
- Plattformcode hinter Build-Tags (`_windows.go`, `_linux.go`), gemeinsame Logik plattformneutral und testbar.
- Neue Systemfunktion: zuerst ins Interface `admin.System`, dann Windows, Linux, `noSys` (gibt `ErrUnsupported`)
  und Fake-Implementierung für den Browser-Test.

## 7. Releases

Releases baut und signiert nur der Eigentümer (siehe `docs/UPDATES.md`). Agenten setzen keine Tags,
ändern keine Versionsnummern in Releases und fassen den Signierschlüssel nicht an.

## Windows XP (`legacy/`)

- Eigenes Go-Modul, muss mit **Go 1.10.8** bauen (`legacy/build.sh`): keine Generics, kein `min`/`max`, kein
  `any`, kein `os.ReadDir`, kein `strings.ReplaceAll`/`Cut`, kein `errors.Is`, kein `embed`, keine Methoden im
  `ServeMux`-Muster. Zusätzlich mit aktuellem Go prüfen: `cd legacy && go vet ./... && GOOS=windows GOARCH=386 go vet ./...`.
- Die API des Legacy-Agenten ist ein Ausschnitt der Agent-API. Ändert sich ein Vertrag (Dateien, Fernsteuerung,
  Anmeldung), muss `legacy/` mitziehen; die Weboberfläche blendet über `features.legacy` aus, was XP nicht kann.
- `legacy/xp/keys.go` ist eine Kopie von `internal/desktop/keys.go` – Änderungen dort hier nachziehen.
