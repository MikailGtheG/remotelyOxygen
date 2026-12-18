# Geräteübersicht mit oxygen-server

Das Inventar läuft getrennt vom Agenten. Es empfängt ausschließlich Versionsnummer und Plattform. Jeder Rechner braucht ein eigenes Clientzertifikat. Leser bekommen eigene Zertifikate. Die interne PKI stellt die Zertifikate aus. Der Server prüft die Zertifikatskette und den SHA-256-Fingerabdruck des jeweiligen Blattzertifikats. Bei einer Erneuerung den neuen Fingerabdruck hinterlegen und den Server neu starten.

## Server

Mit `go build ./cmd/oxygen-server` bauen. Die Vorgabe für den Listener ist 127.0.0.1:2443. Für einen internen Betrieb mit `-listen` an die vorgesehene Verwaltungsadresse binden. Das Serverzertifikat muss deren DNS-Namen oder IP abdecken. Standarddateien sind `server.pem`, `server-key.pem`, `ca.pem` und `inventory.json`. Private Schlüssel sind nur für das jeweilige Dienstkonto lesbar zu halten.

Beispiel für `inventory.json`. Die Platzhalter durch SHA-256 des DER-Zertifikats ersetzen, jeweils 64 kleine Hexzeichen ohne Trennzeichen. Mit `openssl x509 -in client.pem -outform DER | openssl dgst -sha256` lässt sich der Wert unter Linux ermitteln.

```json
{
  "devices": {
    "<Gerätezertifikat>": {"name": "PC01", "group": "Labor"}
  },
  "readers": ["<Leserzertifikat>"],
  "targets": {"Labor": "release/v0.2.0/manifest.json"}
}
```

Die optionale Zielversion je Gruppe stammt aus einem lokal bereitgestellten, signierten Projektmanifest mit benachbarter Datei `manifest.json.sig`. Relative Pfade beziehen sich auf das Arbeitsverzeichnis. Ungültige Signaturen verhindern den Start. Der Vergleich löst keine Installation aus. Er berücksichtigt die Plattform und erforderliche Zwischenversionen, aber keine individuellen Wartungsfenster oder Rolloutquoten.

## Agent

Nur der explizite Startparameter `-inventory <Pfad>` aktiviert Meldungen. Beispiel für die lokale JSON-Datei:

```json
{"url":"https://inventar.example.org:2443","cert":"client.pem","key":"client-key.pem","ca":"ca.pem"}
```

Für den Betrieb absolute Pfade verwenden. Der Agent meldet sich nach dem Start und anschließend jede Minute per HTTPS mit gegenseitiger TLS-Authentifizierung. Bei Ausfall des Inventars bleibt der lokale Agent verfügbar. Er folgt keinen Weiterleitungen und verarbeitet keine Befehle. Die Inventaroption ist unabhängig von der Anmeldung an der Weboberfläche.

## Schnittstelle

- POST `/inventory/v1/report` mit registriertem Gerätezertifikat und `{"version":"0.2.0","platform":"windows-amd64"}` liefert HTTP 204. Der Server setzt Geräteidentität und Zeitstempel.
- GET `/inventory/v1/devices?group=Labor` mit Leserzertifikat liefert ein Array. Ohne Filter enthält es alle registrierten Geräte. Beispiel: `[{"name":"PC01","group":"Labor","version":"0.2.0","platform":"windows-amd64","last_seen":"2026-12-18T09:00:00Z","online":true,"target":"0.2.0","state":"aktuell"}]`.

Der Status ist eine Selbstauskunft des Agenten. Nach drei Minuten ohne Meldung wird er als offline angezeigt. Die letzte Meldung bleibt nur im Arbeitsspeicher. Nach einem Neustart steht `last_seen` bis zur nächsten Meldung auf null.
