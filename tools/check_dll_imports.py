#!/usr/bin/env python3
"""Fail if upfront.exe imports any DLL outside the Windows system set.

Prevents shipping releases that die at startup with STATUS_DLL_NOT_FOUND
(0xC0000135) on machines lacking something the build assumed — a
redistributable (VCRUNTIME140.dll / MSVCP140.dll), for instance. Upfront is
pure Go with CGO_ENABLED=0 and links everything statically, so the exe needs
no DLL but Windows' (the last builds imported kernel32.dll alone; user32,
gdi32, shell32, dwmapi and advapi32 are loaded lazily at run time).
release.yml runs this on the exe before packaging.

Adapted from taskbud's tools/check_dll_imports.py (same author).

Usage: check_dll_imports.py <path-to-exe>
"""
import struct
import sys

# DLLs that ship with Windows itself (System32 on every supported release),
# so an import of them is not something the release has to carry. Exact names,
# compared case-insensitively. The set is the author's house list (taskbud,
# pound), a superset of what Upfront links on purpose: a DLL an earlier build
# imported stays allowed, so the gate keeps describing "system" rather than
# "what this build happens to use". Sources: Microsoft's API-set documentation
# (api-ms-win-* / ext-ms-* names are contracts the loader maps onto the real
# system DLLs). Everything else — a VC++ redistributable, any third-party
# DLL — is refused: ship it next to the exe or fix the build.
SYSTEM_DLLS = {
    "advapi32.dll", "bcrypt.dll", "bcryptprimitives.dll", "combase.dll",
    "comctl32.dll", "comdlg32.dll", "crypt32.dll", "cryptbase.dll",
    "dbghelp.dll", "d2d1.dll", "d3d11.dll", "dnsapi.dll", "dwrite.dll",
    "dwmapi.dll", "dxgi.dll", "gdi32.dll", "gdi32full.dll", "imagehlp.dll",
    "imm32.dll", "iphlpapi.dll", "kernel32.dll", "kernelbase.dll",
    "msimg32.dll", "msvcrt.dll", "ncrypt.dll", "netapi32.dll", "ntdll.dll",
    "ole32.dll", "oleacc.dll", "oleaut32.dll", "powrprof.dll", "propsys.dll",
    "rpcrt4.dll", "secur32.dll", "setupapi.dll", "shcore.dll", "shell32.dll",
    "shlwapi.dll", "ucrtbase.dll", "user32.dll", "userenv.dll", "usp10.dll",
    "uxtheme.dll", "version.dll", "windowscodecs.dll", "winhttp.dll",
    "wininet.dll", "winmm.dll", "wintrust.dll", "wkscli.dll", "ws2_32.dll",
    "wtsapi32.dll",
}
# API-set contract names (Windows API sets, e.g. api-ms-win-core-synch-l1-2-0
# from std's futexes, api-ms-win-crt-* from a dynamic UCRT, ext-ms-* from the
# SDK import libs): resolved by the loader to system DLLs, never shipped.
API_SET_PREFIXES = ("api-ms-win-", "ext-ms-")


def is_system(name: str) -> bool:
    lower = name.lower()
    return lower in SYSTEM_DLLS or lower.startswith(API_SET_PREFIXES)


def import_table(path: str) -> set:
    with open(path, "rb") as f:
        data = f.read()
    if data[:2] != b"MZ":
        raise ValueError(f"{path} is not a Windows executable (no MZ signature)")
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[pe : pe + 4] != b"PE\0\0":
        raise ValueError(f"{path} has no PE signature")
    opt = pe + 24
    magic = struct.unpack_from("<H", data, opt)[0]
    import_rva, _size = struct.unpack_from("<II", data, opt + (120 if magic == 0x20B else 104))
    section_count = struct.unpack_from("<H", data, pe + 6)[0]
    section_off = opt + struct.unpack_from("<H", data, pe + 20)[0]
    sections = []
    for i in range(section_count):
        s = section_off + i * 40
        vsize, vaddr, _rsize, roff = struct.unpack_from("<IIII", data, s + 8)
        sections.append((vaddr, vsize, roff))

    def rva_to_off(rva):
        for vaddr, vsize, roff in sections:
            if vaddr <= rva < vaddr + max(vsize, 0x1000):
                return roff + (rva - vaddr)
        return None

    if not import_rva:
        raise ValueError(f"{path} has no import table")
    off = rva_to_off(import_rva)
    if off is None:
        raise ValueError(f"import table RVA {import_rva:#x} is outside every section")
    names = set()
    while True:
        entry = data[off : off + 20]
        if len(entry) < 20 or entry == b"\x00" * 20:
            break
        name_rva = struct.unpack_from("<I", entry, 12)[0]
        name_off = rva_to_off(name_rva)
        if name_off is None:
            raise ValueError(f"import name RVA {name_rva:#x} is outside every section")
        names.add(data[name_off : data.index(b"\x00", name_off)].decode())
        off += 20
    return names


def main() -> int:
    if len(sys.argv) != 2:
        print(__doc__)
        return 2
    exe = sys.argv[1]
    try:
        imports = import_table(exe)
    except (ValueError, struct.error) as e:
        print(f"FAIL: cannot read the import table of {exe}: {e}")
        return 1
    foreign = sorted(d for d in imports if not is_system(d))
    if foreign:
        print(f"FAIL: {exe} imports non-system DLLs: " + ", ".join(foreign))
        print("      Build pure Go with CGO_ENABLED=0 through scripts/build-exe.mjs,")
        print("      or ship the DLL next to the exe.")
        return 1
    print(f"OK: {exe} imports only Windows system DLLs ({len(imports)}): " + ", ".join(sorted(imports)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
