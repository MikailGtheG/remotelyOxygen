#!/bin/sh
# Detached Ed25519 signatures for the four release binaries. Keep keys outside dist.
set -eu
[ "$#" = 3 ] || { echo "usage: sh $0 sign|verify key.pem dist" >&2; exit 2; }
key=$(realpath "$2")
cd "$3"
manifest=SHA256SUMS
check_files() {
  sha256sum --strict -c "$manifest"
  for target in linux-amd64 linux-arm64 windows-amd64.exe windows-arm64.exe; do
    file=oxygen-agent-$target
    [ -f "$file" ] && [ ! -L "$file" ] && grep -Fqx "$(sha256sum "$file")" "$manifest" || exit 1
  done
}
case "$1" in
  sign)
    check_files
    openssl pkeyutl -sign -inkey "$key" -rawin -in "$manifest" -out "$manifest.sig"
    ;;
  verify)
    openssl pkeyutl -verify -pubin -inkey "$key" -rawin -in "$manifest" -sigfile "$manifest.sig"
    check_files
    ;;
  *) exit 2 ;;
esac
