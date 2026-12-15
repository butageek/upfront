#!/usr/bin/env python3
"""Package a built upfront.exe into the release zip the installer fetches:

    upfront-<version>-win64.zip
      upfront.exe
      README.md
      LICENSE (when the repo has one)

Usage, from the repo root:
    python tools/package.py <path/to/upfront.exe> <version> <out-dir>

Written with Python's zipfile, as taskbud's tools/package.py does: a Windows
runner has no `zip`, and the `tar` that `shell: bash` finds there is GNU tar,
whose `-a` writes an uncompressed tar however the file is named. The archive
is read back before the script succeeds — it must be a real zip (PK magic),
pass `ZipFile.testzip()` and hold exactly the members above — so a broken
package fails the release job instead of every later install.
"""
import pathlib
import sys
import zipfile


def main(argv: list) -> int:
    if len(argv) != 4:
        print(__doc__)
        return 2
    exe, version, out_dir = pathlib.Path(argv[1]), argv[2], pathlib.Path(argv[3])
    if not version.replace(".", "").isdigit() or version.count(".") != 2:
        print(f"FAIL: version must be X.Y.Z, got {version!r}")
        return 1
    members = [
        ("upfront.exe", exe),
        ("README.md", pathlib.Path("README.md")),
        ("LICENSE", pathlib.Path("LICENSE")),
    ]
    for _, path in members:
        if not path.is_file() and path.name != "LICENSE":
            print(f"FAIL: {path} is missing (run from the repo root, after the build)")
            return 1
    members = [(name, path) for name, path in members if path.is_file()]

    out_dir.mkdir(parents=True, exist_ok=True)
    out = out_dir / f"upfront-{version}-win64.zip"
    out.unlink(missing_ok=True)
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as zf:
        for name, path in members:
            zf.write(path, name)

    with out.open("rb") as f:
        if f.read(2) != b"PK":
            print(f"FAIL: {out} is not a zip archive")
            return 1
    with zipfile.ZipFile(out) as zf:
        bad = zf.testzip()
        if bad is not None:
            print(f"FAIL: {out} fails its CRC check at {bad}")
            return 1
        names = sorted(zf.namelist())
    if names != sorted(name for name, _ in members):
        print(f"FAIL: {out} holds {names}, expected {sorted(name for name, _ in members)}")
        return 1
    print(f"OK: {out} ({out.stat().st_size} bytes) with {', '.join(names)}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
