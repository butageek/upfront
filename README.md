<img src="docs/logo.svg" alt="Upfront" width="96" align="right">

# Upfront

A Windows background helper that brings newly shown application windows to the front.

Windows starts a window behind the active one when its process has no foreground
rights — anything launched by a script, a background app, a hotkey tool or another
process that is not the one in front — and leaves it flashing in the taskbar. Upfront
watches for shown windows and, after a short debounce, raises the ones that are real
application windows.

## Install (Windows, no admin)

```powershell
irm https://raw.githubusercontent.com/butageek/upfront/main/tools/install.ps1 | iex
```

Downloads the latest release, verifies its SHA-256 against `SHA256SUMS.txt`, installs to
`%LOCALAPPDATA%\Upfront`, adds a Start Menu shortcut, registers Upfront to start at logon
(`HKCU\...\Run`) and starts it — its icon is in the tray. Nothing is written outside your
profile.

**Upgrade: the same command.** It asks the running Upfront to quit (so the tray icon goes
with it), replaces the exe in place and starts it again.

**Uninstall:**

```powershell
irm https://raw.githubusercontent.com/butageek/upfront/main/tools/uninstall.ps1 | iex
```

Removes the logon entry, the shortcut and the files. Your config and log in
`%APPDATA%\Upfront` are kept; run the script as a file with `-PurgeData` to delete them
too.

Installed with `-InstallDir`? Pass the same `-InstallDir` to the uninstaller; it only acts
on a folder that holds `upfront.exe`.

Windows PowerShell 5.1 cannot `iex` a script with a parameter block. There, save the script
and run it as a file (the same form works for `uninstall.ps1`):

```powershell
powershell -c "irm https://raw.githubusercontent.com/butageek/upfront/main/tools/install.ps1 -OutFile $env:TEMP\upfront-install.ps1; powershell -ExecutionPolicy Bypass -File $env:TEMP\upfront-install.ps1"
```

Options — `-Version X.Y.Z`, `-DownloadUrl <https url>`, `-BinaryPath <exe>`, `-InstallDir <dir>`,
`-AddToPath`, `-NoAutostart`, `-NoLaunch`, `-Force`, `-SkipChecksum` — are documented at the
top of [`tools/install.ps1`](tools/install.ps1). Manual alternative: grab
`upfront-<version>-win64.zip` from the releases page, run the exe, and register the logon
start with `upfront.exe --install`.

## Tray icon

While it runs, Upfront has a notification-area icon: a blue window with a white up arrow.
Windows 11 puts new icons in the hidden-icons overflow (`^` chevron) — drag it onto the
taskbar, or turn it on under *Settings → Personalization → Taskbar → Other system tray icons*.

- **Left click** toggles pause. While paused the window turns gray and the arrow becomes
  two bars, and new windows are left alone.
- **Right click** opens the menu: *Pause*/*Enable*, and *Exit*.

`upfront.exe --quit` asks a running Upfront to exit (what the installer uses);
`Stop-Process` works too but leaves a ghost icon until the mouse touches it.

## Files and commands

`%APPDATA%\Upfront\` holds `config.json` (optional) and `upfront.log` (truncated at every
start). Only one instance runs per session; a second exits with code 2.

```
upfront.exe                         run in the background (tray icon)
upfront.exe --install               register in HKCU\Software\Microsoft\Windows\CurrentVersion\Run to start at logon
upfront.exe --uninstall             remove the registration
upfront.exe --probe | Out-String    every top-level window and Upfront's verdict for it
upfront.exe -v -log -               also log the skipped windows, to stderr
```

Upfront is a GUI program, so a terminal only shows its output when it is redirected
(`| Out-String`, `> file`).

## Config

```json
{
  "debounce_ms": 150,
  "allowlist": [],
  "denylist": ["teams.exe"]
}
```

- `debounce_ms` — how long a shown window is left alone before it is handled (default 150).
- `allowlist` — when not empty, only these processes are handled.
- `denylist` — never these processes; wins over `allowlist`.

Names are image file names, case-insensitive, with or without `.exe`. An unknown key is
an error, so a typo is noticed.

## What counts as an application window

A shown window is raised when it is visible, top-level and unowned; not a tool window,
no-activate, cloaked (hidden by DWM — how the frame of a suspended UWP app looks),
minimized, untitled, or one of the shell's own surfaces (taskbar, desktop, Start, flyouts,
Alt-Tab); and it passes the lists. `--probe` lists the verdict and the reason for every
window on the desktop.

It is left alone when it is already in front, or when the foreground window changed
during the debounce: the user (or Windows) went elsewhere, and the window must not be
pulled over whatever is in front now.

Raising a window from a background process takes a trick: plain `SetForegroundWindow` is
refused, so Upfront shares the foreground thread's input state and tries again (then the
Alt-Tab switch). The log says which call did it.

## From source

Prerequisites: Go (the version is in `go.mod`); the build is pure Go, no C toolchain.

```bash
scripts/build.sh                                   # release-out/upfront.exe, the release build
GOOS=windows GOARCH=amd64 scripts/build.sh         # cross-compiled from WSL or macOS
```

The script runs `tools/winres` first: it draws the icon with `internal/icon` and writes
`rsrc_windows_<arch>.syso`, which `go build` links in — the icon group Explorer and the
Start-menu shortcut show, and the version information from `VERSION`. A bare `go build`
produces an exe with Go's default icon and no version; `tools/check_winres.py` is the gate
that refuses it. `docs/logo.svg` is the same glyph as SVG (`go run ./tools/winres svg
docs/logo.svg`, checked by `-check`).

A Windows exe proves nothing until it runs on Windows; the tray tests need a desktop:

```bash
GOOS=windows GOARCH=amd64 go test -c -o upfront.test.exe .   # then run it on Windows
```

## Releases

Bump the `VERSION` file, commit, and push an annotated `vX.Y.Z` tag whose message is the
release notes. `release.yml` builds the exe with `scripts/build.sh`, runs the release
gate, packages `upfront-<version>-win64.zip` with `SHA256SUMS.txt` and publishes the
release the one-liner installs.

## Notes

- `-install` can be refused with `Access is denied` by security software: FortiEDR blocks
  Run-key writes by unsigned GUI programs. The Windows Application event log names the
  blocker. The installer writes the entry itself — from PowerShell, which FortiEDR allowed
  — and a shortcut in the Startup folder (`shell:startup`) starts Upfront at logon too.
