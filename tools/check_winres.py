#!/usr/bin/env python3
"""Check that upfront.exe carries the Windows resources the release relies on.

Two things read the exe's resources rather than its code:
  - tools/install.ps1 points the Start menu shortcut's icon at "<exe>,0",
    which needs an icon group whose images are the app's glyph;
  - Explorer's Details tab and PowerShell's (Get-Item exe).VersionInfo read
    the version information, and release.yml compares it with the tag.

tools/winres (run by scripts/build.sh) draws the icon with internal/icon and
writes both as rsrc_windows_<arch>.syso before `go build`; this gate fails
when that step was skipped (an exe with the default icon and no version) or
when the version drifted from the tag.

Adapted from taskbud's tools/check_winres.py (same author).

Usage: check_winres.py <path-to-exe> [<version>]

Without <version>: the shape must be right — a group icon at id 1 with at
least one image, each resolving to an icon resource, and a version resource
whose FileVersion and ProductVersion agree and have three numeric parts. With
<version>: they must equal it too.
"""
import pathlib
import struct
import sys

RT_ICON, RT_GROUP_ICON, RT_VERSION = 3, 14, 16


class GateError(ValueError):
    """What is wrong with the exe, in one sentence."""


# ----------------------------------------------------------------- PE layout

def read_exe(path: str):
    """The exe's bytes and its (virtual_address, virtual_size, raw_offset,
    raw_size) sections, after checking it is a PE."""
    with open(path, "rb") as f:
        data = f.read()
    if data[:2] != b"MZ":
        raise GateError(f"{path} is not a Windows executable (no MZ signature)")
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[pe : pe + 4] != b"PE\0\0":
        raise GateError(f"{path} has no PE signature")
    section_count = struct.unpack_from("<H", data, pe + 6)[0]
    opt = pe + 24
    magic = struct.unpack_from("<H", data, opt)[0]
    if magic not in (0x20B, 0x10B):
        raise GateError(f"{path} has an unknown optional-header magic {magic:#x}")
    # The resource directory is data directory 2 (export, import, resource…),
    # which start 96 (PE32) or 112 (PE32+) bytes into the optional header.
    dirs = opt + (112 if magic == 0x20B else 96)
    resource_rva, resource_size = struct.unpack_from("<II", data, dirs + 2 * 8)
    section_off = opt + struct.unpack_from("<H", data, pe + 20)[0]
    sections = []
    for i in range(section_count):
        s = section_off + i * 40
        vsize, vaddr, rsize, roff = struct.unpack_from("<IIII", data, s + 8)
        sections.append((vaddr, vsize, roff, rsize))
    return data, sections, resource_rva, resource_size


def rva_to_offset(rva: int, sections):
    for vaddr, vsize, roff, rsize in sections:
        if vaddr <= rva < vaddr + max(vsize, rsize):
            delta = rva - vaddr
            if delta < rsize:
                return roff + delta
    raise GateError(f"resource RVA {rva:#x} is outside every section's raw data")


# ------------------------------------------------------------ resource tree

def resource_tree(data, sections, resource_rva):
    """{(type, id, language): (rva, size)} of every leaf under the root.

    The tree has three levels — type, name or id, language — each an
    IMAGE_RESOURCE_DIRECTORY followed by entries that point at a
    subdirectory (high bit of the offset set, relative to the root) or at an
    IMAGE_RESOURCE_DATA_ENTRY (an RVA and a size). Named entries are not
    expected and are refused.
    """
    root = rva_to_offset(resource_rva, sections)

    def directory(offset):
        named, ids = struct.unpack_from("<HH", data, root + offset + 12)
        if named:
            raise GateError(f"the resource directory at {offset:#x} has named entries, expected ids only")
        entries = []
        for i in range(ids):
            name, target = struct.unpack_from("<II", data, root + offset + 16 + 8 * i)
            if name & 0x80000000:
                raise GateError("the resource directory names an entry by string, expected an id")
            entries.append((name, target))
        return entries

    leaves = {}
    for rtype, t1 in directory(0):
        if not t1 & 0x80000000:
            raise GateError("the resource root points straight at data, expected type directories")
        for rid, t2 in directory(t1 & 0x7FFFFFFF):
            if not t2 & 0x80000000:
                raise GateError("a type directory points straight at data, expected id directories")
            for lang, t3 in directory(t2 & 0x7FFFFFFF):
                if t3 & 0x80000000:
                    raise GateError("an id directory has a fourth level")
                entry = root + t3
                rva, size = struct.unpack_from("<II", data, entry)
                leaves[(rtype, rid, lang)] = (rva, size)
    return leaves


def resource_bytes(data, sections, leaf):
    rva, size = leaf
    off = rva_to_offset(rva, sections)
    return data[off : off + size]


# ----------------------------------------------------------- version info

def _align4(n: int) -> int:
    return (n + 3) & ~3


def read_node(buf: bytes, start: int):
    """One node of a version resource: (key, value_bytes, is_text, children,
    end). Every length is relative to the node's start."""
    if start + 6 > len(buf):
        raise GateError("a version node runs past the end of the resource")
    length, value_length, kind = struct.unpack_from("<HHH", buf, start)
    if length < 8 or start + length > len(buf):
        raise GateError(f"the version node at {start:#x} has length {length}, past the resource")
    end = start + length
    pos = start + 6
    key_end = pos
    while key_end + 2 <= end and buf[key_end : key_end + 2] != b"\x00\x00":
        key_end += 2
    if key_end + 2 > end:
        raise GateError("a version node's key has no terminator")
    try:
        key = buf[pos:key_end].decode("utf-16-le")
    except UnicodeDecodeError as e:
        raise GateError(f"a version node's key is not UTF-16: {e}") from None
    pos = _align4(key_end + 2)
    is_text = kind == 1
    value = b""
    if value_length:
        size = value_length * (2 if is_text else 1)
        value = buf[pos : pos + size]
        if len(value) != size:
            raise GateError(f"the {key} node's value is truncated")
        pos += size
    children = []
    while pos < end:
        pos = _align4(pos)
        child = read_node(buf, pos)
        children.append(child)
        pos = child[4]
    return key, value, is_text, children, end


def fixed_file_info(value: bytes):
    """(file_version, product_version) as 4-tuples from the 52-byte value."""
    if len(value) < 52 or struct.unpack_from("<I", value, 0)[0] != 0xFEEF04BD:
        raise GateError("the version resource has no valid fixed file info")
    file_ms, file_ls = struct.unpack_from("<II", value, 8)
    prod_ms, prod_ls = struct.unpack_from("<II", value, 16)
    return version_tuple(file_ms, file_ls), version_tuple(prod_ms, prod_ls)


def version_tuple(ms: int, ls: int):
    return (ms >> 16, ms & 0xFFFF, ls >> 16, ls & 0xFFFF)


def _text(raw: bytes) -> str:
    return raw.decode("utf-16-le").rstrip("\x00")


def parse_version_info(blob: bytes):
    """{fixed: (file_version, product_version), strings: {…}, translations:
    [(lang, codepage), …]} of a VS_VERSIONINFO resource."""
    key, value, _, children, _ = read_node(blob, 0)
    if key != "VS_VERSION_INFO":
        raise GateError(f"the version resource's root node is {key!r}, not 'VS_VERSION_INFO'")
    info = {"fixed": fixed_file_info(value), "strings": {}, "translations": []}
    for key, _, _, nodes, _ in children:
        if key == "StringFileInfo":
            for table_key, _, _, strings, _ in nodes:
                for name, raw, is_text, _, _ in strings:
                    if is_text:
                        info["strings"][name] = _text(raw)
        elif key == "VarFileInfo":
            for name, raw, _, _, _ in nodes:
                if name == "Translation":
                    info["translations"] = [struct.unpack_from("<HH", raw, i) for i in range(0, len(raw) - 3, 4)]
    return info


def dotted(version: tuple) -> str:
    return ".".join(str(n) for n in version)


# ------------------------------------------------------------------- checks

def check_group_icon(data, sections, tree):
    """The images of the icon group at id 1: [(size_px, bytes), …]."""
    groups = sorted(rid for (rtype, rid, _lang) in tree if rtype == RT_GROUP_ICON)
    if 1 not in groups:
        raise GateError(f"no icon group at resource id 1 (found ids {groups or 'none'}) — Explorer would show Go's default icon")
    blob = resource_bytes(data, sections, tree[(RT_GROUP_ICON, 1, _first_lang(tree, RT_GROUP_ICON, 1))])
    if len(blob) < 6 or struct.unpack_from("<HH", blob, 0) != (0, 1):
        raise GateError("the icon group at id 1 is not a GRPICONDIR")
    count = struct.unpack_from("<H", blob, 4)[0]
    if count == 0 or len(blob) < 6 + 14 * count:
        raise GateError("the icon group at id 1 holds no image")
    images = []
    for i in range(count):
        e = 6 + 14 * i
        width, height = blob[e], blob[e + 1]
        size, icon_id = struct.unpack_from("<IH", blob, e + 8)
        leaf = None
        for (rtype, rid, _lang), candidate in tree.items():
            if rtype == RT_ICON and rid == icon_id:
                leaf = candidate
        if leaf is None:
            raise GateError(f"the icon group's image #{i + 1} points at icon resource {icon_id}, which is not there")
        icon = resource_bytes(data, sections, leaf)
        if len(icon) != size or not icon:
            raise GateError(f"icon resource {icon_id} is {len(icon)} bytes, the group says {size}")
        images.append((width or 256, icon))
    return images


def _first_lang(tree, rtype, rid):
    return next(lang for (t, r, lang) in tree if t == rtype and r == rid)


def check_version(data, sections, tree, expected: str | None):
    ids = sorted(rid for (rtype, rid, _lang) in tree if rtype == RT_VERSION)
    if 1 not in ids:
        raise GateError(f"no version information at resource id 1 (found ids {ids or 'none'}) — Explorer would show no version")
    blob = resource_bytes(data, sections, tree[(RT_VERSION, 1, _first_lang(tree, RT_VERSION, 1))])
    info = parse_version_info(blob)
    file_version, product_version = info["fixed"]
    strings = info["strings"]
    for name in ("FileVersion", "ProductVersion", "ProductName", "OriginalFilename"):
        if not strings.get(name):
            raise GateError(f"the version information lacks {name}")
    versions = {file_version[:3], product_version[:3], _parts(strings["FileVersion"]), _parts(strings["ProductVersion"])}
    if len(versions) != 1:
        raise GateError(
            "the version disagrees with itself: file " + dotted(file_version) + ", product " + dotted(product_version)
            + f", FileVersion {strings['FileVersion']!r}, ProductVersion {strings['ProductVersion']!r}")
    version = dotted(versions.pop())
    if expected is not None and version != expected:
        raise GateError(f"the exe's version is {version}, the tag says {expected} — rebuild with scripts/build.sh")
    return version, strings


def _parts(text: str):
    numbers = tuple(int(n) for n in text.split("."))
    if len(numbers) != 3:
        raise GateError(f"version {text!r} does not have three numeric parts")
    return numbers


def check_exe(path: str, version: str | None = None):
    """What the exe carries: (images, version, strings). Raises GateError."""
    data, sections, resource_rva, resource_size = read_exe(path)
    if not resource_rva or not resource_size:
        raise GateError(f"{path} has no resource directory — was it built without the .syso?")
    tree = resource_tree(data, sections, resource_rva)
    images = check_group_icon(data, sections, tree)
    found, strings = check_version(data, sections, tree, version)
    return images, found, strings


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(__doc__)
        return 2
    exe = sys.argv[1]
    version = sys.argv[2] if len(sys.argv) == 3 else None
    try:
        images, found, strings = check_exe(exe, version)
    except (GateError, struct.error, OSError) as e:
        print(f"FAIL: {exe}: {e}")
        return 1
    sizes = "/".join(str(size) for size, _ in images)
    print(f"OK: {exe}: icon group 1 with {len(images)} images ({sizes} px); version {found}; "
          f"ProductName={strings['ProductName']}; OriginalFilename={strings['OriginalFilename']}; "
          f"FileDescription={strings.get('FileDescription', '')}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
