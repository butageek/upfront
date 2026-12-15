# AGENTS.md

Guidance for AI coding agents working in this repository. [`README.md`](README.md) is the
user-facing documentation; this file is about how to work on the code.

## What this is

Upfront — a Windows-only background helper in Go that brings newly shown application
windows to the front. Pure Go, `CGO_ENABLED=0`, one dependency (`golang.org/x/sys/windows`).

## Development environment — read this first

- The repo is edited in **WSL**; Go lives at `~/.local/go/bin`. Cross-compile from WSL;
  no Windows toolchains.
- **Windows behaviour is only proven by running the exe on Windows.** Copy it to
  `C:\Temp\upfront\` and drive it with
  `/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe -NoProfile -ExecutionPolicy Bypass -File <script>`
  (it is not on PATH). The exe is GUI-subsystem, so in scripts use
  `Start-Process -Wait -PassThru -RedirectStandardOutput <file> -RedirectStandardError <file>`
  and read the files, or run the daemon with `-log -` and read stderr.
- **Tests that launch windows steal the foreground on the live desktop.** Keep them
  short, kill every process they start, and restore the foreground window when the test
  moved it. In PowerShell scripts pass `$null` to a `string` P/Invoke parameter as
  `[NullString]::Value` — plain `$null` becomes `""` (this hid the tray window from
  `FindWindow` once).
- Modern Notepad (`notepad.exe`) is a launcher stub that hands off to a single-instance
  `Notepad.exe`; `Start-Process notepad` does not return the window's process. Find the
  window with `Get-Process Notepad | Where-Object MainWindowHandle -ne 0`.

## Commands

| Command | Verifies |
|---|---|
| `gofmt -l .` | formatting (must print nothing) |
| `go vet ./...` · `GOOS=windows GOARCH=amd64 go vet ./...` | lint on Linux (`internal/policy` only) and on Windows, which compiles the `_windows.go` files |
| `go test ./...` | the rules in `internal/policy` and the icon drawing in `internal/icon` — pure Go, runs on Linux |
| `scripts/build.sh` | the Windows resources (`tools/winres`) and then the exe — the one build command (add `GOOS=windows GOARCH=amd64` to cross-compile); CI and release.yml run the same |
| `python3 tools/check_winres.py release-out/upfront.exe "$(cat VERSION)"` | the exe's icon group (id 1, six images) and its version info; fails on a bare `go build` |
| `go run ./tools/winres svg -check docs/logo.svg` | `docs/logo.svg` is still what `internal/icon` draws |
| `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o upfront.test.exe .` then run it on Windows | the tray (`tray_windows_test.go`): it needs a desktop and flashes an icon for a moment |
| `python3 -m unittest discover -s tools/tests` | the release gate (`tools/check_dll_imports.py`) on synthetic PEs |
| `python3 tools/check_dll_imports.py release-out/upfront.exe` | the exe imports only Windows system DLLs |
| parse `tools/*.ps1` with `[System.Management.Automation.Language.Parser]::ParseFile` (what the CI step does) | nothing compiles the PowerShell scripts; do it after editing one |

## Installs and releases

The portable exe is the install unit and `tools/install.ps1` (pwsh 7: `irm | iex`) is the
upgrader and uninstaller, as in taskbud and pound. The one-liners read `main`, so the
installer is live the moment a fix is pushed there.
After a release, run the real one-liners once (pwsh 7): a `-BinaryPath`
install never touches the download, checksum or extraction code, and v0.1.0 shipped with
`Expand-Zip` called with a wrong parameter name — a parse check cannot see that, and a
simple function binds an unknown `-Name` to nothing. Hence every parameter-taking helper
in the scripts is `[CmdletBinding()]`: a wrong name now throws at the call.
- **A push to `main` is live at once, per CDN edge, for better or worse.** The one-liner
  fetches `tools/install.ps1` from `raw.githubusercontent.com`, which each edge caches for
  300 s; CI's parse check runs only after the push. Run the changed script before pushing,
  and expect an edge to serve the previous copy for up to five minutes after.

- `release.yml` runs on a `v*` tag: the tag must equal the `VERSION` file, the build is
  `scripts/build.sh`, then the DLL gate, `tools/package.py` (zip + `SHA256SUMS.txt`) and
  the GitHub release whose notes are the annotated tag's message.
- **The asset name `upfront-<version>-win64.zip` and `SHA256SUMS.txt` are a contract with
  `tools/install.ps1`** — it refuses a zip whose SHA-256 is not in the sums file.
- The CI job and the release run `go test ./internal/...`, never `./...`: the tray tests
  need a desktop. Run the test binary on a Windows machine before cutting a release.
- **`.gitattributes` pins LF (`* text=auto eol=lf`).** The release job checks out on
  Windows, where Git's default CRLF made `gofmt -l` flag every file and would have
  broken `scripts/build.sh` (`bash\r`). A Linux-only CI never sees it; keep the file
  first when a Windows check-out misbehaves.

## Layout

```
main_windows.go       flags, single instance, logger, wiring
watch_windows.go      the message loop with the WinEvent hook, the debounce, the guard, the log lines
tray_windows.go      the tray icon: its window, the menu, pause, --quit, the icons drawn as HICONs
window_windows.go     window facts (inspect), bringToFront, the user32 calls x/sys lacks
probe_windows.go      --probe
autostart_windows.go  --install / --uninstall (HKCU Run)
tray_windows_test.go  the tray and HICON tests, Windows only
internal/policy/      Config (JSON) and Decide — pure Go, the testable half
internal/icon/        the glyph ("Raise": a window with an up arrow, bars while paused) as pixels and SVG — pure Go
tools/winres/         draws that glyph into the exe's resources: icon group + version → rsrc_windows_<arch>.syso
tools/check_winres.py the gate: the exe carries icon group 1 and the VERSION file's version
docs/logo.svg         generated from internal/icon; README and the repo card show it
scripts/build.sh      the one build command → release-out/upfront.exe
VERSION               the version, the one source; a release tag must equal it
tools/install.ps1     per-user installer, upgrader (pwsh 7 one-liner in the README)
tools/uninstall.ps1   its counterpart; -PurgeData also removes %APPDATA%\Upfront
tools/package.py      release-out/upfront-<version>-win64.zip (exe, README, LICENSE if any)
tools/check_dll_imports.py + tools/tests/  the release gate: no DLL but Windows'
.github/workflows/    ci.yml (Ubuntu: gates, parse the scripts, cross-build), release.yml (tag → release)
```

## Rules that are load-bearing — do not undo

- **The `.syso` is generated, and gitignored — never hand-edited, never skipped.**
  `scripts/build.sh` runs `tools/winres` before `go build`; without it the exe carries Go's
  default icon and no version, which `tools/check_winres.py` catches. The icon comes from
  `internal/icon`, the same code as the tray, so they cannot drift; `docs/logo.svg` is the
  same geometry and `winres svg -check` proves it.
- **`-H windowsgui` is not optional.** A console build shows a console at logon. The
  consequence: one-shot output (`--probe`, `--install`) only shows in a terminal when it
  is redirected.
- **Take the single-instance mutex before opening the log.** The log is truncated at
  start; a second launch must not wipe the running instance's log.
- **WinEvents are delivered on the thread that set the hook, inside its message loop.**
  `watch` owns a locked OS thread and pumps `GetMessageW`; the tray's window lives on the
  same thread and gets its messages through `DispatchMessageW` in that loop. Everything
  else runs on other goroutines. The callbacks must never block: the hook offers the hwnd
  to a channel and drops it when the channel is full.
- **The tray window is a real top-level window, hidden, not a message-only window.**
  Message-only windows get no broadcast messages, and `TaskbarCreated` is how the icon
  comes back after explorer restarts. `SetProcessDPIAware` runs before the window exists so
  the icon is drawn at the taskbar's own size.
- **Windows 11 hides new tray icons in the overflow.** `Shell_NotifyIconGetRect` returns
  the chevron's rectangle for them; to see the icon in a test, open the flyout.
- **The debounce guard is what keeps Upfront from fighting the user.** A window is raised
  only while the foreground is unchanged since its show — or was moved by Upfront itself
  (`lastFront`, so a second window shown meanwhile still gets its turn). Attempts are
  serialized (`focus`): two at once race each other for the foreground and each reports
  the other's window as a failure.
- **Decide runs on fresh facts at debounce time only.** A shown window may be gone,
  hidden or retitled by then. `policy.Window` stays free of Windows types so
  `internal/policy` tests on Linux.
- **`--install` fails with `Access is denied` on machines running FortiEDR**: it blocks
  Run-key writes by GUI-subsystem programs (a console exe, PowerShell and `reg.exe` are
  allowed). That is policy, not a bug. Do not route around it in the exe (no shelling
  out to `reg.exe`); the error says so and points at the Startup folder. The installer
  registers the logon start itself, from PowerShell, as installers do, and treats a
  refusal as a warning.
- **Installers stop Upfront with `upfront.exe --quit`**, never `Stop-Process` first: a
  force-killed tray app leaves a ghost icon until the mouse touches it. `--quit` posts
  `WM_CLOSE` to the running instance's tray window — its Exit — and is handled before
  the single-instance check, like every one-shot flag.
