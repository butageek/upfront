"""Unit tests for tools/check_dll_imports.py — the release gate that refuses an
exe importing a DLL the release does not ship.

Run from the repo root (stdlib only, no pytest):

    python3 -m unittest discover -s tools/tests -v

The PEs are synthetic: a minimal PE32+ / PE32 laid out by hand with one
section holding an import directory, as no Windows-built exe exists in the
repo or on the Linux dev box.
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
import check_dll_imports as gate  # noqa: E402


def make_pe(dll_names, magic=0x20B, import_table=True):
    """A minimal PE whose import directory names `dll_names` (bytes)."""
    pe32plus = magic == 0x20B
    opt_size = 0xF0 if pe32plus else 0xE0  # optional header incl. 16 data dirs
    sec_va, sec_raw, sec_size = 0x1000, 0x200, 0x200
    name_rva = sec_va + 20 * (len(dll_names) + 1)
    body = b""
    for name in dll_names:
        # IMAGE_IMPORT_DESCRIPTOR: OriginalFirstThunk, TimeDateStamp,
        # ForwarderChain, Name, FirstThunk — only Name matters to the gate.
        body += struct.pack("<IIIII", 0, 0, 0, name_rva, 0)
        name_rva += len(name) + 1
    body += b"\x00" * 20  # the terminating null descriptor
    for name in dll_names:
        body += name + b"\x00"
    body = body.ljust(sec_size, b"\x00")

    dos = b"MZ" + b"\x00" * 0x3A + struct.pack("<I", 0x80)  # e_lfanew
    coff = struct.pack("<HHIIIHH", 0x8664 if pe32plus else 0x14C, 1, 0, 0, 0, opt_size, 0x22)
    opt = struct.pack("<H", magic) + b"\x00" * (106 if pe32plus else 90) + struct.pack("<I", 16)
    import_rva = sec_va if import_table else 0
    dirs = b"\x00" * 8 + struct.pack("<II", import_rva, 40) + b"\x00" * (14 * 8)  # 16 directories
    section = struct.pack("<8sIIIIIIHHI", b".text", sec_size, sec_va, sec_size, sec_raw, 0, 0, 0, 0, 0x60000020)
    headers = dos.ljust(0x80, b"\x00") + b"PE\0\0" + coff + opt + dirs + section
    return headers.ljust(sec_raw, b"\x00") + body


class Allowlist(unittest.TestCase):
    REQUIRED = {
        "kernel32.dll", "user32.dll", "gdi32.dll", "gdi32full.dll", "msimg32.dll",
        "advapi32.dll", "shell32.dll", "ole32.dll", "oleaut32.dll", "comctl32.dll",
        "comdlg32.dll", "dwmapi.dll", "uxtheme.dll", "imm32.dll", "shlwapi.dll",
        "shcore.dll", "winmm.dll", "ws2_32.dll", "bcrypt.dll", "crypt32.dll",
        "ncrypt.dll", "secur32.dll", "rpcrt4.dll", "setupapi.dll", "version.dll",
        "winhttp.dll", "wininet.dll", "msvcrt.dll", "ucrtbase.dll", "ntdll.dll",
        "oleacc.dll", "usp10.dll", "d2d1.dll", "dwrite.dll", "d3d11.dll", "dxgi.dll",
        "windowscodecs.dll", "wtsapi32.dll", "powrprof.dll", "propsys.dll",
        "netapi32.dll", "iphlpapi.dll", "dnsapi.dll", "userenv.dll", "wkscli.dll",
        "cryptbase.dll", "wintrust.dll", "imagehlp.dll", "dbghelp.dll",
    }

    def test_entries_are_normalized_and_the_documented_set_is_there(self):
        self.assertEqual(gate.SYSTEM_DLLS, {n.lower() for n in gate.SYSTEM_DLLS})
        self.assertTrue(all(n.endswith(".dll") for n in gate.SYSTEM_DLLS))
        self.assertLessEqual(self.REQUIRED, gate.SYSTEM_DLLS)

    def test_system_dlls_are_allowed_case_insensitively(self):
        for name in ("msimg32.dll", "MSIMG32.DLL", "Kernel32.dll", "shcore.dll",
                     "bcryptprimitives.dll", "combase.dll", "kernelbase.dll"):
            with self.subTest(name=name):
                self.assertTrue(gate.is_system(name))

    def test_api_set_names_are_allowed(self):
        for name in ("api-ms-win-crt-runtime-l1-1-0.dll", "API-MS-WIN-CRT-RUNTIME-L1-1-0.dll",
                     "api-ms-win-core-synch-l1-2-0.dll", "ext-ms-win-shell32-shell-l1-1-0.dll"):
            with self.subTest(name=name):
                self.assertTrue(gate.is_system(name))

    def test_redist_and_third_party_dlls_are_rejected(self):
        for name in ("vcruntime140.dll", "VCRUNTIME140.dll", "vcruntime140_1.dll", "msvcp140.dll",
                     "MSVCP140.dll", "concrt140.dll", "ucrtbased.dll", "WebView2Loader.dll",
                     "some_random.dll", "libgcc_s_seh-1.dll", "libwinpthread-1.dll",
                     "kernel32", "apis-ms-win-core-synch-l1-2-0.dll", ""):
            with self.subTest(name=name):
                self.assertFalse(gate.is_system(name))


class ImportTable(unittest.TestCase):
    def read(self, data, **kwargs):
        with tempfile.TemporaryDirectory() as tmp:
            exe = pathlib.Path(tmp) / "upfront.exe"
            exe.write_bytes(data(**kwargs) if callable(data) else data)
            return gate.import_table(str(exe))

    def test_reads_the_import_directory_of_a_pe32plus(self):
        names = {b"KERNEL32.dll", b"msimg32.dll", b"api-ms-win-core-synch-l1-2-0.dll"}
        self.assertEqual(self.read(make_pe, dll_names=sorted(names)), {n.decode() for n in names})

    def test_reads_the_import_directory_of_a_pe32(self):
        # The data directories sit 16 bytes earlier in a 32-bit optional header.
        self.assertEqual(self.read(make_pe, dll_names=[b"user32.dll"], magic=0x10B), {"user32.dll"})

    def test_no_import_table_is_an_error_not_a_pass(self):
        with self.assertRaisesRegex(ValueError, "no import table"):
            self.read(make_pe, dll_names=[], import_table=False)

    def test_non_pe_inputs_fail_clearly(self):
        with self.assertRaisesRegex(ValueError, "not a Windows executable"):
            self.read(b"hello, I am not an exe")
        with self.assertRaisesRegex(ValueError, "no PE signature"):
            self.read(b"MZ" + b"\x00" * 0x3A + struct.pack("<I", 0x80))


class Main(unittest.TestCase):
    def run_gate(self, *argv):
        with mock.patch.object(sys, "argv", ["check_dll_imports.py", *argv]):
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = gate.main()
        return code, out.getvalue()

    def test_system_only_exe_passes_and_lists_the_imports(self):
        with tempfile.TemporaryDirectory() as tmp:
            exe = str(pathlib.Path(tmp) / "upfront.exe")
            with open(exe, "wb") as f:
                f.write(make_pe([b"KERNEL32.dll", b"msimg32.dll", b"user32.dll"]))
            code, out = self.run_gate(exe)
        self.assertEqual(code, 0, out)
        self.assertTrue(out.startswith("OK: "), out)
        for name in ("KERNEL32.dll", "msimg32.dll", "user32.dll"):
            self.assertIn(name, out)

    def test_exe_with_a_foreign_dll_is_refused_by_name(self):
        with tempfile.TemporaryDirectory() as tmp:
            exe = str(pathlib.Path(tmp) / "upfront.exe")
            with open(exe, "wb") as f:
                f.write(make_pe([b"kernel32.dll", b"WebView2Loader.dll", b"vcruntime140.dll"]))
            code, out = self.run_gate(exe)
        self.assertEqual(code, 1, out)
        self.assertIn("FAIL", out)
        self.assertIn("WebView2Loader.dll, vcruntime140.dll", out)  # sorted, not kernel32.dll

    def test_unreadable_input_fails_with_the_reason(self):
        with tempfile.TemporaryDirectory() as tmp:
            exe = pathlib.Path(tmp) / "upfront.exe"
            exe.write_bytes(b"not an exe")
            code, out = self.run_gate(str(exe))
        self.assertEqual(code, 1, out)
        self.assertIn("FAIL: cannot read the import table", out)
        self.assertIn("no MZ signature", out)

    def test_wrong_usage_prints_the_usage_and_returns_2(self):
        code, out = self.run_gate()
        self.assertEqual(code, 2)
        self.assertIn("Usage", out)


if __name__ == "__main__":
    unittest.main()
