#!/bin/sh
# Prüft, testet und baut remotelyOxygen für Windows und Linux.
#   ./build.sh            alles inkl. Chrome-End-to-End-Test
#   SKIP_E2E=1 ./build.sh ohne Browser-Test
set -eu
cd "$(dirname "$0")"
VERSION="${VERSION:-0.1.0-dev}"
LDFLAGS="-s -w -X main.version=$VERSION"

echo "== Format & Vet"
test -z "$(gofmt -l .)" || { gofmt -l .; echo "gofmt: Dateien nicht formatiert"; exit 1; }
for os in linux windows; do GOOS=$os go vet ./...; done
go vet -tags oxyfake ./...
for f in web/js/*.js web/js/fm/*.js; do node --check "$f"; done

echo "== Tests"
node --test test/transfer.test.mjs
go test -count=1 ./...

echo "== Builds"
mkdir -p dist
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o dist/oxygen-agent-windows-amd64.exe ./cmd/oxygen-agent
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o dist/oxygen-agent-windows-arm64.exe ./cmd/oxygen-agent
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o dist/oxygen-agent-linux-amd64 ./cmd/oxygen-agent
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o dist/oxygen-agent-linux-arm64 ./cmd/oxygen-agent
(cd dist && sha256sum oxygen-agent-* > SHA256SUMS)

if [ "${SKIP_E2E:-0}" != "1" ]; then
  echo "== End-to-End (Chrome)"
  go build -tags oxyfake -o /tmp/oxy-test ./cmd/oxygen-agent
  OXY_BIN=/tmp/oxy-test python3 -I test/e2e.py
fi
echo "fertig: dist/"
