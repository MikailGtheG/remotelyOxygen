#!/usr/bin/env bash
# Baut den Legacy-Agenten (inkl. XP-Helfer, Schalter -helper) mit Go 1.10.8 (letzte Go-Version, deren Programme auf
# Windows XP laufen). GO110 zeigt auf das GOROOT von Go 1.10.8 (in CI: actions/setup-go mit 1.10.8).
#   legacy/build.sh [version] [ausgabeordner]
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-0.0.0-dev}"
OUT="$(mkdir -p "${2:-dist}" && cd "${2:-dist}" && pwd)"
GO110="${GO110:?GO110 auf das GOROOT von Go 1.10.8 setzen}"
[ "$("$GO110/bin/go" version | awk '{print $3}')" = go1.10.8 ] || { echo "GO110 ist nicht Go 1.10.8"; exit 1; }
# Weboberfläche als Go-Quelltext (Go 1.10 kennt kein embed)
go run scripts/legacy-assets.go -web web -out legacy/cmd/oxygen-legacy-agent/assets_gen.go
GP=/tmp/oxylegacy-gopath # fester Pfad: gleicher Quelltext ergibt dasselbe Programm
rm -rf "$GP"
trap 'rm -rf "$GP"' EXIT
mkdir -p "$GP/src/oxylegacy"
cp -r legacy/xp legacy/cmd "$GP/src/oxylegacy/"
for cmd in oxygen-legacy-agent; do
  (cd "$GP/src/oxylegacy/cmd/$cmd" && GOROOT="$GO110" GOPATH="$GP" GO111MODULE=off GOCACHE="$GP/cache" CGO_ENABLED=0 GOOS=windows GOARCH=386 \
    "$GO110/bin/go" build -ldflags "-s -w -buildid= -H windowsgui -X main.version=$VERSION" -o "$OUT/$cmd-windows-386.exe" .)
done
echo "gebaut: $OUT/oxygen-legacy-agent-windows-386.exe"
