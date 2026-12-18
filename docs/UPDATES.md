# Update- und Verteilungskonzept

Ziel: Ein Release erreicht alle Rechner automatisch und gestaffelt. Kein manipuliertes Update wird
installiert, und ein fehlerhaftes Update bricht keinen Rechner.

## Überblick

```
 Eigentümer (offline)          GitHub                      optional: Spiegel im LAN        Agenten
 ───────────────────          ──────                      ─────────────────────────        ───────
 scripts/release.sh sign  →   Tag v0.2.0 → Actions baut    oxygen-release mirror  ──┐       prüfen Signatur,
 (Ed25519-Schlüssel,           neu, prüft gegen Signatur,   oder ein Agent mit        ├──→   laden im Wartungs-
  Manifest committen)          veröffentlicht Release       "mirror": true  /updates/ ┘       fenster, tauschen,
                                                                                               Rollback bei Fehler
```

## Das Manifest

`manifest.json` beschreibt ein Release, `manifest.json.sig` ist die Ed25519-Signatur darüber.

```json
{
  "product": "remotelyOxygen",
  "version": "0.2.0",
  "channel": "stable",
  "published": "2026-12-18T12:00:00Z",
  "rollout": 100,
  "min_version": "",
  "notes": "…",
  "files": {
    "windows-amd64": { "name": "oxygen-agent-windows-amd64.exe", "sha256": "…", "size": 9123456 }
  }
}
```

Der Agent installiert nur, wenn **alles** stimmt:

| Prüfung | Schutz gegen |
|---|---|
| Signatur mit dem fest eingebauten öffentlichen Schlüssel | gefälschtes Release, übernommenes GitHub-Konto, manipulierter Spiegel |
| Produktname, Versionsformat (SemVer), Kanal | fremde oder falsch einsortierte Manifeste |
| Version höher als die laufende | Downgrade-Angriff mit alter, signierter Version |
| SHA-256 und Größe der Datei | Austausch der Datei unterwegs |
| nur HTTPS, Dateinamen nach festem Muster, Manifest ≤ 256 KB, Datei ≤ 512 MB | Pfadangriffe, Speicher-Erschöpfung |
| optional Zertifikats-Fingerabdruck (`tls_fingerprint`) | Spiegel mit eigenem Zertifikat ohne öffentliche CA |

Dateiadressen im Manifest sind relativ. Dasselbe signierte Manifest funktioniert deshalb auf GitHub und auf
jedem Spiegel, ohne neu zu signieren.

## Einstellungen am Agenten

In der Oberfläche unter **Einstellungen → Updates** oder in `config.json`:

```json
"update": {
  "mode": "auto",                 // auto | download (nur laden, Installation per Knopf) | off
  "channel": "stable",            // stable | beta
  "manifest_url": "",             // leer = GitHub-Releases; sonst z. B. https://spiegel.lan:2000/updates/manifest.json
  "window": "03:00-05:00",        // Wartungsfenster (lokale Zeit, darf über Mitternacht gehen)
  "interval_hours": 6,
  "tls_fingerprint": "",          // SHA-256 des Spiegel-Zertifikats, falls selbst signiert
  "mirror": false                 // dieser Agent stellt geprüfte Updates unter /updates/ für andere bereit
}
```

## Gestaffelte Verteilung

- **Kanäle:** `beta`-Rechner bekommen Vorabversionen zuerst. Vorabversionen sind auf GitHub als „Pre-release“
  markiert und erscheinen nicht unter `latest`; Beta-Rechner zeigen deshalb auf einen Spiegel oder eine feste Release-Adresse.
- **Rollout in Prozent:** Jeder Agent hat eine zufällige, feste ID. `hash(ID|Version) mod 100 < rollout`
  entscheidet, ob er schon dran ist. Ein Release mit `-rollout 10` erreicht etwa jeden zehnten Rechner;
  ein neu signiertes Manifest mit höherem Wert erweitert den Kreis.
- **Wartungsfenster:** Installation und Neustart nur im Fenster. Laden darf jederzeit.
- **Mindestversion:** `min_version` erzwingt Zwischenschritte, wenn ein Update eine Migration braucht.

## Verteilen im eigenen Netz

Viele Rechner sollen nicht alle einzeln aus dem Internet laden:

1. **Ein Agent als Spiegel:** `"mirror": true`. Er lädt und prüft selbst und stellt Manifest, Signatur und
   Dateien unverändert unter `https://<rechner>:2000/updates/` bereit (ohne Anmeldung, nur lesend).
2. Alle anderen Agenten: `manifest_url` auf diesen Spiegel, `tls_fingerprint` auf dessen Zertifikat.
3. Alternativ ein beliebiger Webserver: `go run ./cmd/oxygen-release mirror -url <manifest> -out /srv/oxygen`.
   Der Befehl prüft vor dem Ablegen dieselben Signaturen und Prüfsummen.

Ein Spiegel kann nichts fälschen: Die Agenten prüfen die Signatur des Eigentümers, nicht den Spiegel.

## Installation und Rollback

1. Neue Datei nach `<data>/update/` laden und prüfen.
2. Laufende Programmdatei nach `.old` umbenennen, neue Datei an ihre Stelle (unter Windows ist das bei
   laufendem Programm erlaubt).
3. Neustart: Windows über einen Hilfsprozess, der die geplante Aufgabe `remotelyOxygen` neu startet;
   Linux beendet sich mit Code 75, systemd (`Restart=always`) startet die neue Datei.
4. Beim Start zählt der Agent Startversuche. Läuft er 2 Minuten stabil, gilt das Update als bestätigt und
   `.old` wird gelöscht. Scheitert er mehr als dreimal, stellt er `.old` wieder her und startet die alte Version.

## Ein Release erstellen (nur Eigentümer)

```sh
# einmalig: Schlüsselpaar erzeugen (öffentlicher Schlüssel gehört in internal/update/manifest.go)
go run ./cmd/oxygen-release keygen -out ~/geheim/remotelyOxygen-signing.key

# pro Release
echo "Was ist neu …" > release/v0.2.1/NOTES.md
OXYGEN_KEY_FILE=~/geheim/remotelyOxygen-signing.key scripts/release.sh sign 0.2.1   # oder beta
git add release/v0.2.1 && git commit -m "Release 0.2.1" && git push
```

Der Push des signierten Manifests auf `main` startet den Release-Workflow; er legt Tag und Release selbst an.
Alternativ einen Tag `v0.2.1` pushen oder den Workflow „Release“ von Hand mit der Version starten.

GitHub Actions baut daraufhin bit-genau neu (Go 1.24.7, `-trimpath`, `-buildvcs=false`, leere Build-ID), prüft
die Dateien gegen das signierte Manifest und veröffentlicht das Release. Stimmt auch nur ein Byte nicht,
bricht der Workflow ab. Der private Schlüssel verlässt nie den Rechner des Eigentümers und liegt nicht bei GitHub.

**Schlüssel sichern:** im Passwortmanager (z. B. dem eigenen Vaultwarden) als Datei-Anhang und zusätzlich
offline. Geht er verloren, kann kein Agent mehr aktualisiert werden, ohne ihn von Hand neu zu installieren.
Wird er bekannt, muss eine neue Version mit neuem öffentlichen Schlüssel von Hand verteilt werden.

Solange das Repository privat ist, erreichen Agenten die GitHub-Downloads nicht ohne Anmeldung. Dann einen
Spiegel verwenden (`oxygen-release mirror` liest mit `GITHUB_TOKEN`).

### Prüfungen beim Versionswechsel

Beim Eintritt ins Wartungsfenster prüft der Agent auch vor Ablauf des normalen Intervalls auf Updates. Nach dem Download prüft er das Zeitfenster vor dem Austausch erneut. Für die Installation verifiziert er das zwischengespeicherte Manifest nochmals mit dem konfigurierten Schlüssel. Der Agent speichert den Rollback-Zustand vor dem Austausch. Kann er die Bestätigung nach dem Neustart nicht speichern, bleibt die Sicherung erhalten.
