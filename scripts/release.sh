#!/bin/sh
# Reproduzierbare Release-Builds und signiertes Manifest.
#
#   scripts/release.sh build 0.2.0                 baut dist/ bit-genau reproduzierbar
#   scripts/release.sh sign  0.2.0 [stable|beta]   baut, erstellt und signiert release/v0.2.0/manifest.json
#                                                   (Schlüssel: $OXYGEN_SIGNING_KEY oder -key-Datei in $OXYGEN_KEY_FILE)
#   scripts/release.sh verify 0.2.0                 baut neu und prüft die Dateien gegen das signierte Manifest
#
# Ablauf für ein Release: lokal (offline-Schlüssel) `sign`, Manifest committen, Tag v0.2.0 pushen.
# GitHub Actions baut dann dieselben Dateien neu, prüft sie gegen die Signatur und veröffentlicht sie.
set -eu
cd "$(dirname "$0")/.."
cmd="${1:-}"; VERSION="${2:-}"; CHANNEL="${3:-stable}"
[ -n "$cmd" ] && [ -n "$VERSION" ] || { echo "Aufruf: $0 build|sign|verify <version> [kanal]"; exit 2; }
echo "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || { echo "ungültige Version: $VERSION"; exit 2; }
REL="release/v$VERSION"

build() {
  want="go1.24.7"
  have="$(go env GOVERSION)"
  [ "$have" = "$want" ] || { echo "Reproduzierbarkeit: $want erforderlich, gefunden $have"; exit 1; }
  rm -rf dist && mkdir -p dist
  for t in windows/amd64 windows/arm64 linux/amd64 linux/arm64; do
    os="${t%/*}"; arch="${t#*/}"; ext=""; gui=""
    # Windows: GUI-Subsystem, damit beim Start kein Konsolenfenster erscheint (Ausgaben stehen in agent.log)
    [ "$os" = windows ] && { ext=".exe"; gui="-H=windowsgui "; }
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOFLAGS= go build -trimpath -buildvcs=false \
      -ldflags "-s -w -buildid= ${gui}-X main.version=$VERSION" -o "dist/oxygen-agent-$os-$arch$ext" ./cmd/oxygen-agent
    # Oxygen-Helfer (Laufwerke des eigenen PCs im Dateitransfer); kein Teil des Update-Manifests
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOFLAGS= go build -trimpath -buildvcs=false \
      -ldflags "-s -w -buildid= ${gui}-X main.version=$VERSION" -o "dist/oxygen-helper-$os-$arch$ext" ./cmd/oxygen-helper
  done
  cp deploy/windows/install.ps1 dist/install.ps1
  cp deploy/linux/oxygen-agent.service dist/oxygen-agent.service
  (cd dist && sha256sum oxygen-agent-* oxygen-helper-* install.ps1 oxygen-agent.service > SHA256SUMS)
}

case "$cmd" in
  build)
    build ;;
  sign)
    build
    mkdir -p "$REL"
    notes="$REL/NOTES.md"; [ -f "$notes" ] || { echo "Versionshinweise fehlen: $notes"; exit 1; }
    go run ./cmd/oxygen-release manifest -dist dist -version "$VERSION" -channel "$CHANNEL" -notes "$notes"
    if [ -n "${OXYGEN_KEY_FILE:-}" ]; then
      go run ./cmd/oxygen-release sign -in dist/manifest.json -key "$OXYGEN_KEY_FILE"
    else
      go run ./cmd/oxygen-release sign -in dist/manifest.json
    fi
    go run ./cmd/oxygen-release verify -in dist/manifest.json -dist dist
    cp dist/manifest.json dist/manifest.json.sig dist/SHA256SUMS "$REL/"
    echo "signiert: $REL/manifest.json(.sig) – jetzt committen und Tag v$VERSION pushen" ;;
  verify)
    build
    cp "$REL/manifest.json" "$REL/manifest.json.sig" dist/
    go run ./cmd/oxygen-release verify -in dist/manifest.json -dist dist
    cmp "$REL/SHA256SUMS" dist/SHA256SUMS
    echo "Build stimmt bit-genau mit dem signierten Manifest überein" ;;
  *)
    echo "unbekannt: $cmd"; exit 2 ;;
esac
