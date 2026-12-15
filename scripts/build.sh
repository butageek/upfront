#!/usr/bin/env bash
# Build upfront.exe the release way — the one command CI (release.yml) and a
# local checkout both run, so a release is never built a second way:
#   scripts/build.sh [out-dir]        → <out-dir>/upfront.exe   (default: release-out)
#
# Pure Go, no cgo, so the exe needs no redistributable and no DLL beside it.
# -H windowsgui: Upfront is a background helper, a console build would show a
# console at logon. Cross-compile from WSL with GOOS/GOARCH in the environment:
#   GOOS=windows GOARCH=amd64 scripts/build.sh
set -euo pipefail
cd "$(dirname "$0")/.."
out="${1:-release-out}"
mkdir -p "$out"
# The Windows resources — the icon group drawn by internal/icon, the version
# from VERSION — as rsrc_windows_<arch>.syso, which `go build` links in. Never
# a bare `go build` without this: the exe would carry Go's default icon and no
# version, and only check_winres.py would notice.
go run ./tools/winres syso -arch "$(go env GOARCH)"
CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w" -o "$out/upfront.exe" .
echo "built $out/upfront.exe ($(wc -c < "$out/upfront.exe") bytes)"
