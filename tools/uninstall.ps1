# Upfront uninstaller - removes what tools/install.ps1 created: the logon
# entry, the exe (and the LICENSE, README.md next to it), the Start Menu
# shortcut, the user PATH entry, and the install dir once it is empty. No
# admin needed.
#
# In PowerShell 7:
#   irm https://raw.githubusercontent.com/butageek/upfront/main/tools/uninstall.ps1 | iex
# Windows PowerShell 5.1 cannot iex a script with a param block - there,
# download it and run it as a file:
#   powershell -c "irm https://raw.githubusercontent.com/butageek/upfront/main/tools/uninstall.ps1 -OutFile $env:TEMP\upfront-uninstall.ps1; powershell -ExecutionPolicy Bypass -File $env:TEMP\upfront-uninstall.ps1"
#
#   powershell -ExecutionPolicy Bypass -File tools\uninstall.ps1 -InstallDir D:\Apps\Upfront -PurgeData
#
# Only acts on a folder that holds upfront.exe: an explicit -InstallDir that
# does not (a checkout, a shared tools folder) is reported and left alone, and
# so is "not installed" in the default folder - installed elsewhere? Pass
# -InstallDir. The logon entry goes either way: it would point at nothing.
#
# Your settings stay: config.json and upfront.log live in %APPDATA%\Upfront
# and are kept by default, so an uninstall-then-install (or a downgrade) finds
# everything where it was. -PurgeData deletes that folder too.
#
# Follows taskbud's tools/uninstall.ps1 (same author).
#Requires -Version 5.1
[CmdletBinding()]
param(
    # Where Upfront was installed. Default: %LOCALAPPDATA%\Upfront
    [string]$InstallDir = '',

    # Also delete the app's data folder under %APPDATA%.
    [switch]$PurgeData,

    # Terminate a running Upfront at once instead of asking it to quit first.
    [switch]$Force
)

$ErrorActionPreference = 'Stop'

# Long-form paths: profiles with dots in the name can get an 8.3 short-form
# LOCALAPPDATA, which trips Remove-Item in Windows PowerShell 5.1.
$DefaultInstallDir = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Upfront'
$InstallDirSupplied = $InstallDir -ne ''
if (-not $InstallDirSupplied) {
    $InstallDir = $DefaultInstallDir
}

function Write-Step([string]$msg) { Write-Host "==> $msg" -ForegroundColor Cyan }
function Write-Note([string]$msg) { Write-Host "    $msg" -ForegroundColor DarkGray }

function Get-UpfrontProcesses {
    try {
        return @(Get-Process -Name 'upfront' -ErrorAction SilentlyContinue)
    }
    catch { return @() }
}

# Graceful first (`upfront.exe --quit` = the tray's Exit, clean tray-icon
# removal), force after a grace period. Same code as the installer's.
function Stop-Upfront {
    $procs = @(Get-UpfrontProcesses)
    if ($procs.Count -eq 0) { return }

    Write-Note "closing the running Upfront ($($procs.Count) process(es))"
    $running = $procs | Where-Object { $_.Path } | Select-Object -First 1
    if (-not $Force -and $running) {
        try { Start-Process -FilePath $running.Path -ArgumentList '--quit' | Out-Null } catch { }
        $deadline = (Get-Date).AddSeconds(5)
        while ((Get-Date) -lt $deadline -and @(Get-UpfrontProcesses).Count -gt 0) {
            Start-Sleep -Milliseconds 250
        }
    }
    $left = @(Get-UpfrontProcesses)
    if ($left.Count -gt 0) {
        Write-Note 'still running: terminating'
        try { $left | Stop-Process -Force -ErrorAction SilentlyContinue } catch { }
    }
    Start-Sleep -Milliseconds 300 # let the OS release the file handle
}

# The user PATH, read raw and written back with its registry kind intact (the
# [Environment]::Get/SetEnvironmentVariable pair would freeze %VAR% entries).
# Follows pound's tools/install.ps1 (MIT, same author).
function Get-UserPath {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
    if (-not $key -or $key.GetValueNames() -notcontains 'Path') {
        if ($key) { $key.Close() }
        return [pscustomobject]@{ Value = ''; Kind = 'ExpandString' }
    }
    try {
        $raw = $key.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        if ($raw -is [array]) { $raw = $raw -join ';' } # a REG_MULTI_SZ PATH
        $kind = 'String'
        if ($key.GetValueKind('Path') -eq [Microsoft.Win32.RegistryValueKind]::ExpandString) { $kind = 'ExpandString' }
        return [pscustomobject]@{ Value = [string]$raw; Kind = $kind }
    }
    finally { $key.Close() }
}

function Set-UserPath {
    [CmdletBinding()]
    param([string]$value, [string]$kind)
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    if (-not $key) { throw 'cannot open HKCU\Environment for writing' }
    try {
        $vk = [Microsoft.Win32.RegistryValueKind]::String
        if ($kind -eq 'ExpandString') { $vk = [Microsoft.Win32.RegistryValueKind]::ExpandString }
        $key.SetValue('Path', $value, $vk)
    }
    finally { $key.Close() }
    # Tell Explorer (and so every new terminal) the environment changed, the
    # way SetEnvironmentVariable would have. Cosmetic on top of the registry
    # write: a failure (Add-Type without a compiler, on Server Core) is a
    # warning, not an abort.
    try {
        if (-not ('Upfront.NativeMethods' -as [type])) {
            Add-Type -Namespace Upfront -Name NativeMethods -MemberDefinition @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
'@
        }
        $result = [UIntPtr]::Zero
        [void][Upfront.NativeMethods]::SendMessageTimeout([IntPtr]0xFFFF, 0x1A, [UIntPtr]::Zero, 'Environment', 2, 5000, [ref]$result)
    }
    catch {
        Write-Warning "could not broadcast the PATH change; new terminals see it after the next sign-in ($_)."
    }
}

# The per-user Run entry the installer (or `upfront.exe --install`) wrote.
function Remove-Autostart {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Software\Microsoft\Windows\CurrentVersion\Run', $true)
    if (-not $key) { Write-Warning 'cannot open HKCU\Software\Microsoft\Windows\CurrentVersion\Run; remove the Upfront entry by hand.'; return }
    try {
        if ($key.GetValueNames() -contains 'Upfront') {
            Write-Step 'Removing the logon entry'
            $key.DeleteValue('Upfront', $false)
        }
    }
    finally { $key.Close() }
}

function Remove-StartMenuShortcut {
    Write-Step 'Removing the Start Menu shortcut'
    $shortcutPath = Join-Path ([Environment]::GetFolderPath('Programs')) 'Upfront.lnk'
    if (Test-Path -LiteralPath $shortcutPath) {
        try { Remove-Item -LiteralPath $shortcutPath -Force } catch { Write-Warning "could not remove the Start Menu shortcut: $_" }
    }
}

function Remove-PathEntry {
    [CmdletBinding()]
    param([string]$dir)
    $trimmedDir = $dir.TrimEnd('\')
    $userPath = Get-UserPath
    $entries = @($userPath.Value -split ';')
    $isEntry = { param($e) [string]::Equals($e.TrimEnd('\'), $trimmedDir, [StringComparison]::OrdinalIgnoreCase) }
    if (@($entries | Where-Object { $_ -ne '' -and (& $isEntry $_) }).Count -gt 0) {
        Write-Step 'Removing the PATH entry'
        $kept = @($entries | Where-Object { $_ -ne '' -and -not (& $isEntry $_) })
        Set-UserPath ($kept -join ';') $userPath.Kind
    }
}

# The folder itself only once nothing else is in it: a custom -InstallDir may
# be shared, and a non-recursive Remove-Item on a full folder would prompt.
function Remove-IfEmpty {
    [CmdletBinding()]
    param([string]$dir)
    if (-not (Test-Path -LiteralPath $dir)) { return }
    if (@(Get-ChildItem -LiteralPath $dir -Force).Count -eq 0) {
        try { Remove-Item -LiteralPath $dir -Force } catch { Write-Warning "could not remove ${dir}: $_" }
    }
    else {
        Write-Note "left $dir in place (not empty)"
    }
}

function Remove-InstallFiles {
    [CmdletBinding()]
    param([string]$dir)
    Write-Step "Removing $dir"
    foreach ($name in @('upfront.exe', 'LICENSE', 'README.md', 'upfront.exe.new')) {
        $path = Join-Path $dir $name
        if (Test-Path -LiteralPath $path) {
            try { Remove-Item -LiteralPath $path -Force } catch { Write-Warning "could not remove ${path}: $_" }
        }
    }
    Remove-IfEmpty $dir
}

# --------------------------------------------------------------- main ------
Stop-Upfront
Remove-Autostart
$targetExe = Join-Path $InstallDir 'upfront.exe'
if (-not (Test-Path -LiteralPath $targetExe)) {
    $hint = if ($InstallDirSupplied) { ' Pass the folder Upfront was installed to.' } else { ' Installed elsewhere? Pass -InstallDir <folder>.' }
    Write-Host "No Upfront in $InstallDir - nothing to uninstall.$hint" -ForegroundColor Yellow
}
else {
    Remove-StartMenuShortcut
    Remove-PathEntry $InstallDir
    Remove-InstallFiles $InstallDir
    Write-Host 'Upfront uninstalled.' -ForegroundColor Green
}

if ($PurgeData) {
    # config.json (allow/deny lists, debounce) and upfront.log.
    $dataDir = Join-Path ([Environment]::GetFolderPath('ApplicationData')) 'Upfront'
    if (Test-Path -LiteralPath $dataDir) {
        Write-Step "Removing $dataDir"
        try { Remove-Item -LiteralPath $dataDir -Recurse -Force } catch { Write-Warning "could not remove ${dataDir}: $_" }
    }
}
else {
    Write-Host 'Your config was kept (pass -PurgeData to delete it too).' -ForegroundColor DarkGray
}
