#!/bin/sh
# Nach dem vollständigen CI-Build aus dem Projektverzeichnis ausführen.
set -eu
out=dist/audit
mkdir "$out"
git rev-parse HEAD > "$out/commit.txt"
go version > "$out/werkzeuge.txt"
go list -mod=readonly -m all > "$out/module.txt"
if [ "$(cat "$out/module.txt")" != "github.com/MikailGtheG/remotelyOxygen" ]; then
  echo "Unerwartetes Go-Modul im Build" >&2
  exit 1
fi
for os in linux windows; do
  suffix=""
  if [ "$os" = windows ]; then suffix=.exe; fi
  for arch in amd64 arm64; do
    for target in agent server; do
      bin="oxygen-$target-$os-$arch$suffix"
      (cd dist && sha256sum "$bin") >> "$out/SHA256SUMS"
      go version -m "dist/$bin" > "$out/$bin.build.txt"
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go list -mod=readonly -deps \
        -f '{{.ImportPath}}' "./cmd/oxygen-$target" > "$out/$bin.packages.txt"
    done
  done
done
(cd dist && sha256sum -c audit/SHA256SUMS)
go test -count=1 -coverprofile="$out/coverage.out" ./...
go tool cover -func="$out/coverage.out" > "$out/abdeckung.txt"
tail -1 "$out/abdeckung.txt"
