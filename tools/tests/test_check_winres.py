"""Unit tests for tools/check_winres.py — the release gate that refuses an exe
without the Windows resources the installer relies on.

Run from the repo root (stdlib only, no pytest):

    python3 -m unittest discover -s tools/tests -v

The PEs are synthetic, laid out by hand from the PE/Resource formats (a PE32+
with one .rsrc section holding an icon group, its icons and a version
resource), as no Windows-built exe exists on the Linux dev box. The builders
here follow the documented layout independently of scripts/winres.mjs, so a
misreading there would fail the gate on a real build.
"""
import contextlib
import io
import pathlib
import struct
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1]))
import check_winres as gate  # noqa: E402


# ----------------------------------------------------------- version resource

def node(key, value=b"", text=False, children=()):
    """One node of a VS_VERSIONINFO: lengths relative to the node's start."""
    value_length = (len(value) // 2 if text else len(value)) if value else 0
    b = struct.pack("<HHH", 0, value_length, 1 if text else 0)
    b += (key + "\0").encode("utf-16-le")
    b += b"\0" * (-len(b) % 4)
    b += value
    for child in children:
        b += b"\0" * (-len(b) % 4) + child
    return struct.pack("<H", len(b)) + b[2:]


def version_info(version="1.2.3", **strings):
    """A VS_VERSIONINFO with the given file (= product) version and strings."""
    major, minor, patch = (int(n) for n in version.split("."))
    fixed = struct.pack(
        "<13I", 0xFEEF04BD, 0x00010000, major << 16 | minor, patch << 16,
        major << 16 | minor, patch << 16, 0x3F, 0, 0x00040004, 1, 0, 0, 0)
    base = {"FileVersion": version, "ProductVersion": version, "ProductName": "Upfront", "OriginalFilename": "upfront.exe"}
    base.update(strings)
    table = node("040904b0", text=True, children=[
        node(name, (value + "\0").encode("utf-16-le"), text=True) for name, value in base.items()])
    translation = node("Translation", struct.pack("<HH", 0x0409, 0x04B0))
    return node("VS_VERSION_INFO", fixed, children=[node("StringFileInfo", text=True, children=[table]),
                                                     node("VarFileInfo", text=True, children=[translation])])


def icon_group(count, sizes):
    """A GRPICONDIR of `count` entries whose images are `sizes` bytes long."""
    group = struct.pack("<HHH", 0, 1, count)
    for i in range(count):
        group += struct.pack("<BBBBHHIH", 16, 16, 0, 0, 1, 32, sizes[i], i + 1)
    return group


# ------------------------------------------------------------- resource section

def resource_section(resources, va):
    """The bytes of a .rsrc section loaded at virtual address `va`:
    {(type, id): data} → three directory levels, the data entries (which hold
    RVAs, so va + offset), then the data."""
    types = sorted({t for t, _ in resources})
    dir_size = lambda n: 16 + 8 * n  # noqa: E731
    ids_of = lambda t: sorted(i for tt, i in resources if tt == t)  # noqa: E731
    size = dir_size(len(types))
    for t in types:
        size += dir_size(len(ids_of(t))) + len(ids_of(t)) * dir_size(1)
    entries_at = size
    data_at = entries_at + 16 * len(resources)
    raw = bytearray(data_at)
    blobs, blob_offsets = [], []
    next_dir = dir_size(len(types))
    entry = entries_at
    struct.pack_into("<H", raw, 14, len(types))
    for n, t in enumerate(types):
        struct.pack_into("<II", raw, 16 + 8 * n, t, next_dir | 0x80000000)
        id_dir = next_dir
        struct.pack_into("<H", raw, id_dir + 14, len(ids_of(t)))
        next_dir += dir_size(len(ids_of(t)))
        for m, i in enumerate(ids_of(t)):
            struct.pack_into("<II", raw, id_dir + 16 + 8 * m, i, next_dir | 0x80000000)
            struct.pack_into("<H", raw, next_dir + 14, 1)
            struct.pack_into("<II", raw, next_dir + 16, 0x409, entry)
            next_dir += dir_size(1)
            blob_offsets.append(data_at + sum(len(b) for b in blobs))
            struct.pack_into("<II", raw, entry, va + blob_offsets[-1], len(resources[(t, i)]))
            blobs.append(resources[(t, i)])
            entry += 16
    return bytes(raw) + b"".join(blobs)


def make_pe(resources, with_directory=True, magic=0x20B):
    """A minimal PE whose only section is the .rsrc of `resources`."""
    opt_size = 0xF0 if magic == 0x20B else 0xE0
    sec_va, sec_raw = 0x1000, 0x400
    rsrc = resource_section(resources, sec_va)
    dos = b"MZ" + b"\x00" * 0x3A + struct.pack("<I", 0x80)
    coff = struct.pack("<HHIIIHH", 0x8664, 1, 0, 0, 0, opt_size, 0x22)
    opt = struct.pack("<H", magic) + b"\x00" * (106 if magic == 0x20B else 90) + struct.pack("<I", 16)
    rva_size = (sec_va, len(rsrc)) if with_directory else (0, 0)
    dirs = b"\x00" * 16 + struct.pack("<II", *rva_size) + b"\x00" * (13 * 8)  # 16 directories
    section = struct.pack("<8sIIIIIIHHI", b".rsrc", len(rsrc), sec_va, len(rsrc), sec_raw, 0, 0, 0, 0, 0x40000040)
    headers = dos.ljust(0x80, b"\x00") + b"PE\0\0" + coff + opt + dirs + section
    return headers.ljust(sec_raw, b"\x00") + rsrc


def good_resources(version="1.2.3", **strings):
    # Two 16x16 images (their ids, 1 and 2, are what the group refers to).
    icons = {1: b"\x89PNG" + b"\x00" * 143, 2: b"\x89PNG" + b"\x00" * 241}
    resources = {(gate.RT_ICON, icon_id): blob for icon_id, blob in icons.items()}
    resources[(gate.RT_GROUP_ICON, 1)] = icon_group(2, [len(b) for b in icons.values()])
    resources[(gate.RT_VERSION, 1)] = version_info(version, **strings)
    return resources


class VersionInfo(unittest.TestCase):
    def test_reads_a_well_formed_resource(self):
        blob = version_info("10.20.30", CompanyName="butageek")
        info = gate.parse_version_info(blob)
        self.assertEqual(info["fixed"], ((10, 20, 30, 0), (10, 20, 30, 0)))
        self.assertEqual(info["strings"]["FileVersion"], "10.20.30")
        self.assertEqual(info["strings"]["ProductName"], "Upfront")
        self.assertEqual(info["strings"]["CompanyName"], "butageek")
        self.assertEqual(info["translations"], [(0x409, 0x4B0)])

    def test_lengths_and_alignment_are_relative_to_the_node(self):
        # Keys of odd length (in UTF-16 units) force padding before the value.
        blob = version_info("1.2.3", A="x", LegalCopyright="Copyright (c) 2026 butageek")
        self.assertEqual(len(blob) % 4, 0)
        info = gate.parse_version_info(blob)
        self.assertEqual(info["strings"]["A"], "x")
        self.assertEqual(info["strings"]["LegalCopyright"], "Copyright (c) 2026 butageek")

    def test_bad_resources_fail_with_a_reason(self):
        with self.assertRaisesRegex(gate.GateError, "root node is 'Other'"):
            gate.parse_version_info(node("Other", b"\x00" * 52))
        with self.assertRaisesRegex(gate.GateError, "fixed file info"):
            gate.parse_version_info(node("VS_VERSION_INFO", b"\x00" * 52))
        with self.assertRaisesRegex(gate.GateError, "past the resource"):
            gate.parse_version_info(version_info()[:-4])
        with self.assertRaisesRegex(gate.GateError, "three numeric parts"):
            gate._parts("1.2")


class Exe(unittest.TestCase):
    def check(self, resources, version=None, **kwargs):
        with tempfile.TemporaryDirectory() as tmp:
            exe = pathlib.Path(tmp) / "upfront.exe"
            exe.write_bytes(make_pe(resources, **kwargs))
            return gate.check_exe(str(exe), version)

    def test_a_complete_exe_passes_and_reports(self):
        images, version, strings = self.check(good_resources("0.10.0"))
        self.assertEqual([size for size, _ in images], [16, 16])
        self.assertEqual(len(images[1][1]), 245)
        self.assertEqual(version, "0.10.0")
        self.assertEqual(strings["OriginalFilename"], "upfront.exe")

    def test_the_fourth_version_number_is_ignored_but_must_agree(self):
        self.assertEqual(self.check(good_resources("1.2.3"))[1], "1.2.3")
        with self.assertRaisesRegex(gate.GateError, "1.2.3, the tag says 1.2.4"):
            self.check(good_resources("1.2.3"), "1.2.4")

    def test_no_icon_group_at_id_one_is_refused(self):
        resources = good_resources()
        del resources[(gate.RT_GROUP_ICON, 1)]
        with self.assertRaisesRegex(gate.GateError, "no icon group at resource id 1"):
            self.check(resources)

    def test_an_icon_group_pointing_at_a_missing_image_is_refused(self):
        resources = good_resources()
        del resources[(gate.RT_ICON, 2)]
        with self.assertRaisesRegex(gate.GateError, "icon resource 2, which is not there"):
            self.check(resources)

    def test_an_icon_of_the_wrong_size_is_refused(self):
        resources = good_resources()
        resources[(gate.RT_ICON, 1)] = b"\x89PNG" + b"\x00" * 10
        with self.assertRaisesRegex(gate.GateError, "icon resource 1 is 14 bytes, the group says 147"):
            self.check(resources)

    def test_versions_that_disagree_are_refused(self):
        with self.assertRaisesRegex(gate.GateError, "FileVersion '9.9.9'"):
            self.check(good_resources("1.2.3", FileVersion="9.9.9"))
        with self.assertRaisesRegex(gate.GateError, "lacks ProductName"):
            self.check(good_resources("1.2.3", ProductName=""))

    def test_an_exe_without_resources_is_refused(self):
        with self.assertRaisesRegex(gate.GateError, "no resource directory"):
            self.check(good_resources(), with_directory=False)

    def test_pe32_is_read_too(self):
        images, version, _ = self.check(good_resources("1.0.0"), magic=0x10B)
        self.assertEqual(version, "1.0.0")


class Main(unittest.TestCase):
    def run_gate(self, *argv, resources=None, **kwargs):
        resources = good_resources("0.10.0") if resources is None else resources
        with tempfile.TemporaryDirectory() as tmp:
            exe = str(pathlib.Path(tmp) / "upfront.exe")
            pathlib.Path(exe).write_bytes(make_pe(resources, **kwargs))
            with mock.patch.object(sys, "argv", ["check_winres.py", exe, *argv]):
                out = io.StringIO()
                with contextlib.redirect_stdout(out):
                    code = gate.main()
        return code, out.getvalue()

    def test_ok_line_summarizes_what_the_exe_carries(self):
        code, out = self.run_gate("0.10.0")
        self.assertEqual(code, 0, out)
        self.assertIn("OK: ", out)
        for text in ("icon group 1 with 2 images (16/16 px)", "version 0.10.0", "ProductName=Upfront",
                     "OriginalFilename=upfront.exe"):
            self.assertIn(text, out)

    def test_version_drift_fails_with_the_reason(self):
        code, out = self.run_gate("0.9.0")
        self.assertEqual(code, 1, out)
        self.assertIn("FAIL: ", out)
        self.assertIn("the tag says 0.9.0", out)

    def test_a_broken_exe_fails_with_the_reason(self):
        code, out = self.run_gate(with_directory=False)
        self.assertEqual(code, 1, out)
        self.assertIn("no resource directory", out)

    def test_wrong_usage_prints_the_usage_and_returns_2(self):
        with mock.patch.object(sys, "argv", ["check_winres.py"]), contextlib.redirect_stdout(io.StringIO()) as out:
            code = gate.main()
        self.assertEqual(code, 2)
        self.assertIn("Usage", out.getvalue())


if __name__ == "__main__":
    unittest.main()
