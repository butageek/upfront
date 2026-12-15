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
# A Windows exe is all this project builds: default the target so a bare
# `scripts/build.sh` works from any host, and `GOARCH=arm64 scripts/build.sh`
# still gets its arch.
export GOOS="${GOOS:-windows}"
export GOARCH="${GOARCH:-amd64}"
# The Windows resources — the icon group drawn by internal/icon, the version
# from VERSION — as rsrc_windows_<arch>.syso, which `go build` links in. Never
# a bare `go build` without this: the exe would carry Go's default icon and no
# version, and only check_winres.py would notice.
#
# The tool runs on the host, even when GOOS/GOARCH in the environment say
# windows: `go run` would otherwise try to execute a Windows program (it did
# on the Ubuntu CI runner: "exec format error").
target_arch="${GOARCH:-$(go env GOHOSTARCH)}"
GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" go run ./tools/winres syso -arch "$target_arch"
CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w" -o "$out/upfront.exe" .
echo "built $out/upfront.exe ($(wc -c < "$out/upfront.exe") bytes)"
