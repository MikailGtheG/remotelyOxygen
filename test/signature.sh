#!/bin/sh
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
openssl genpkey -algorithm ED25519 -out "$tmp/test.pem"
openssl pkey -in "$tmp/test.pem" -pubout -out "$tmp/public.pem"
mkdir "$tmp/dist"
for target in linux-amd64 linux-arm64 windows-amd64.exe windows-arm64.exe; do
  echo "$target" > "$tmp/dist/oxygen-agent-$target"
done
(cd "$tmp/dist" && sha256sum oxygen-agent-* > SHA256SUMS)
sh deploy/release-signature.sh sign "$tmp/test.pem" "$tmp/dist"
verify() { sh deploy/release-signature.sh verify "$tmp/public.pem" "$tmp/dist"; }
verify
echo changed >> "$tmp/dist/oxygen-agent-linux-arm64"
if verify >/dev/null 2>&1; then exit 1; fi
(cd "$tmp/dist" && sha256sum oxygen-agent-* > SHA256SUMS)
if verify >/dev/null 2>&1; then exit 1; fi
echo 'Tampered binary and replacement manifest rejected'
