# Übergabe für ein externes Sicherheitsaudit

Im erfolgreichen Lauf „Backend und Integration“ enthält das Artefakt `audit-nachweise` die Git-Revision des ausgecheckten Standes (bei Pull Requests üblicherweise der Test-Merge), die Go-Version, die Modulliste, Informationen aus den acht Agent- und Server-Binärdateien, ihre SHA-256-Werte und die Paketlisten je Zielplattform. Der Job bricht bei zusätzlichen Go-Modulen ab. Die Paketlisten zeigen die Build-Abhängigkeiten einschließlich der Standardbibliothek. Die Testabdeckung gilt für den Linux-Runner ohne Fake-Build. Windows-Tests, Race-Tests und Browser-Tests sind separat im selben Actions-Lauf zu prüfen.

Für einen lokalen Durchlauf in einem frischen Checkout unter Linux mit denselben Werkzeugversionen wie im Workflow:

```sh
sh build.sh
for os in linux windows; do
  suffix=""
  if [ "$os" = windows ]; then suffix=.exe; fi
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "dist/oxygen-server-$os-$arch$suffix" ./cmd/oxygen-server
  done
done
sh scripts/audit.sh
go tool cover -html=dist/audit/coverage.out -o dist/abdeckung.html
```

Der Nachweis gilt nur für die zugehörigen Binärdateien. Installer und signierte Releases haben eigene Prüfsummen. Eine unabhängige Prüfung und die Freigabe durch den Eigentümer stehen aus.

## Prüfauftrag

| Bereich | Erwartetes Ergebnis |
|---|---|
| Rollen und Sitzungen | Zugriff endet nach Widerruf, auch bei laufenden Gastverbindungen. Änderungen erfordern passende Rolle, Origin und CSRF-Schutz. |
| Dateiübertragung | Zugriffsgrenzen bleiben auch bei großen Dateien bestehen. Bei Abbruch und vollem Datenträger bleiben vorhandene Zieldateien intakt. |
| Monitore | Wechsel der Anordnung und Abziehen eines Monitors führen zu keiner unbeabsichtigten Eingabe auf einem anderen Bildschirm. |
| Inventar | Unbekannte Zertifikate werden abgewiesen. Geräte erhalten keinen Lesezugriff. Ungültige Zielmanifeste verhindern den Serverstart. |
| Updates | Signatur, Prüfsumme, Größenprüfung und Wiederherstellung werden getrennt geprüft. |
| Installation | Erstinstallation, Aktualisierung und Deinstallation im Standardkonto auf x64 und ARM64 prüfen. Vorhandene Schlüssel und Zugriffsbeschränkungen bleiben erhalten. |

Für jeden Befund Revision, Plattform, Rolle, erwartetes und beobachtetes Verhalten sowie Nachtest festhalten. Nur synthetische Testdaten verwenden. Befunde vertraulich an den Eigentümer übergeben. Keine Konfigurationen, Sitzungsdaten oder privaten Schlüssel anhängen.
