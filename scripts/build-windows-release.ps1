param(
    [string]$OutDir = "",
    [string]$Version = "",
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
if (-not $OutDir) { $OutDir = Join-Path $root 'artifacts/windows-release' }
# The build step temporarily enters clients/windows. Resolve a caller-supplied
# relative OutDir against the repo root up front; otherwise Go writes the exes
# into clients/windows/artifacts while Compress-Archive reads the empty root folder.
if (-not [System.IO.Path]::IsPathRooted($OutDir)) {
    $OutDir = Join-Path $root $OutDir
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not $Version) {
    try {
        $Version = (& git -C $root describe --tags --always 2>$null | Select-Object -First 1).Trim()
    } catch { $Version = '' }
    if (-not $Version) { $Version = 'dev' }
}
$safeVersion = ($Version -replace '[^A-Za-z0-9._-]', '-')
$stage = Join-Path $OutDir ('agw-agent-windows-' + $safeVersion)
$zip = Join-Path $OutDir ('agw-agent-windows-' + $safeVersion + '.zip')

Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $stage | Out-Null
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

if (-not $SkipBuild) {
    $oldGOOS = $env:GOOS
    $oldGOARCH = $env:GOARCH
    try {
        $env:GOOS = 'windows'
        Push-Location (Join-Path $root 'clients/windows')
        foreach ($arch in @('amd64', 'arm64')) {
            $env:GOARCH = $arch
            $exe = Join-Path $stage "agw-agent-windows-$arch.exe"
            $ldflags = "-s -w -X github.com/attention-gateway/client-windows/internal/config.VersionString=$Version"
            Write-Host "building windows/$arch -> $exe"
            & go build -trimpath -ldflags $ldflags -o $exe .\cmd\agw-agent
            if ($LASTEXITCODE -ne 0) { throw "go build failed for windows/$arch" }
        }
    } finally {
        Pop-Location -ErrorAction SilentlyContinue
        $env:GOOS = $oldGOOS
        $env:GOARCH = $oldGOARCH
    }
} else {
    foreach ($arch in @('amd64', 'arm64')) {
        $src = Join-Path $root "clients/windows/dist/agw-agent-windows-$arch.exe"
        if (-not (Test-Path $src)) { throw "missing prebuilt executable: $src" }
        Copy-Item $src (Join-Path $stage "agw-agent-windows-$arch.exe")
    }
}

$readme = @'
attention-gateway Windows agent

What is in this zip
- agw-agent-windows-amd64.exe: for normal 64-bit Intel/AMD Windows
- agw-agent-windows-arm64.exe: for Windows on ARM64
- install.ps1: optional helper that copies the right exe into %APPDATA%\attention-gateway\bin
- uninstall.ps1: helper that removes the program, optionally including settings and queued data
- INSTALL.md: step-by-step install, upgrade, and uninstall guide in Chinese and English

Quick start
1. Ask the server operator for:
   - server URL, for example http://server.example.com:8787
   - the device bearer token (the server AGW_TOKEN; this is not an MCP Agent token)
   - a device ID, or use the generated default
2. Easiest setup: run this in PowerShell in the extracted folder (see INSTALL.md for the full guide):
   powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
   If you want it to start at logon:
   powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -Startup
3. Run the installed exe once with the settings window open:
   %APPDATA%\attention-gateway\bin\agw-agent.exe -show-settings
4. Fill in server URL, device token and device ID, then click Save. Closing the window leaves the agent running in the notification area (tray).
   You can also run the matching exe directly without install.ps1.

Tray status
Hover over the tray icon. The tooltip shows the connection state, last successful report time, and locally queued signals. The icon shape also changes:
- solid circle: connected and reporting normally
- triangle: configured but unreachable
- square: not configured
- diamond: connected but no recent report
- ring: waiting for first contact
The state is written in the tooltip text; color is not the only signal.

SmartScreen / code signing
This release is not code-signed. Windows SmartScreen or Smart App Control may warn that the publisher is unknown. That warning is expected for an unsigned binary. Only run it if you trust the source of this zip; in the SmartScreen dialog you may need "More info" -> "Run anyway". Do not treat the absence of a signature as a defect in your network or configuration.

Upgrade and uninstall
- Upgrade: extract the new zip and run install.ps1 again; settings and startup choice are kept.
- Complete uninstall: run uninstall.ps1 -RemoveData from the installed bin folder. See INSTALL.md for exact steps and tray-icon notes.

Logs and config
- Config: %APPDATA%\attention-gateway\config.json
- Useful diagnostic run: agw-agent.exe -probe
- Manual GUI open: agw-agent.exe -show-settings
'@
Set-Content -Path (Join-Path $stage 'README.txt') -Value $readme -Encoding UTF8

$install = @'
param([switch]$Startup)

$ErrorActionPreference = "Stop"
$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$arch = $env:PROCESSOR_ARCHITECTURE
if ($arch -eq "ARM64") {
    $src = Join-Path $scriptDir "agw-agent-windows-arm64.exe"
} else {
    $src = Join-Path $scriptDir "agw-agent-windows-amd64.exe"
}
if (-not (Test-Path $src)) { throw "executable not found: $src" }

$destDir = Join-Path $env:APPDATA "attention-gateway\bin"
New-Item -ItemType Directory -Force -Path $destDir | Out-Null
$dest = Join-Path $destDir "agw-agent.exe"

function Test-AgentProcessesAlive([array]$Processes) {
    foreach ($proc in $Processes) {
        if (Get-Process -Id $proc.ProcessId -ErrorAction SilentlyContinue) { return $true }
    }
    return $false
}

function Stop-InstalledAgent([array]$Processes, [string]$ExePath) {
    if ($Processes.Count -eq 0) { return }
    # Newer agents expose -quit as an in-process graceful shutdown signal. It lets
    # the UI thread destroy the notification-area icon before the process exits.
    # Older installers did not know this flag, so failure here is expected and the
    # force-stop below remains the compatibility fallback.
    & $ExePath -quit 1>$null 2>$null
    $deadline = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $deadline -and (Test-AgentProcessesAlive $Processes)) {
        Start-Sleep -Milliseconds 150
    }
    foreach ($proc in $Processes) {
        Stop-Process -Id $proc.ProcessId -Force -ErrorAction SilentlyContinue
    }
    foreach ($proc in $Processes) {
        # Stop-Process is asynchronous; overwriting immediately can still hit a locked exe.
        $deadline = (Get-Date).AddSeconds(5)
        while ((Get-Date) -lt $deadline -and (Get-Process -Id $proc.ProcessId -ErrorAction SilentlyContinue)) {
            Start-Sleep -Milliseconds 100
        }
    }
}

# Upgrades must be able to overwrite the exe even while the old agent is running.
# The queue and settings are files outside the exe, so stopping that process does not lose them.
$running = @(Get-CimInstance Win32_Process -Filter "Name='agw-agent.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -and $_.ExecutablePath -ieq $dest })
Stop-InstalledAgent $running $dest

Copy-Item $src $dest -Force
Copy-Item (Join-Path $scriptDir "README.txt") (Join-Path $destDir "README.txt") -Force -ErrorAction SilentlyContinue
Copy-Item (Join-Path $scriptDir "INSTALL.md") (Join-Path $destDir "INSTALL.md") -Force -ErrorAction SilentlyContinue
Copy-Item (Join-Path $scriptDir "uninstall.ps1") (Join-Path $destDir "uninstall.ps1") -Force -ErrorAction SilentlyContinue

if ($Startup) {
    $key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
    Set-ItemProperty -Path $key -Name "AttentionGatewayAgent" -Value ('"' + $dest + '"')
    Write-Host "installed with logon autostart: $dest"
} else {
    Write-Host "installed: $dest"
}
Write-Host "next: run `"$dest`" -show-settings and save server URL, device token, and device ID"
'@
Set-Content -Path (Join-Path $stage 'install.ps1') -Value $install -Encoding ASCII

$uninstall = @'
param([switch]$RemoveData)

$ErrorActionPreference = "Stop"
$appDir = Join-Path $env:APPDATA "attention-gateway"
$binDir = Join-Path $appDir "bin"
$dest = Join-Path $binDir "agw-agent.exe"
$localDir = Join-Path $env:LOCALAPPDATA "attention-gateway"

function Test-AgentProcessesAlive([array]$Processes) {
    foreach ($proc in $Processes) {
        if (Get-Process -Id $proc.ProcessId -ErrorAction SilentlyContinue) { return $true }
    }
    return $false
}

function Stop-InstalledAgent([array]$Processes, [string]$ExePath) {
    if ($Processes.Count -eq 0) { return }
    # Ask the agent to quit through its own UI/event loop first. That path destroys
    # the tray icon; immediate force-kill cannot run Go or MyGo cleanup.
    & $ExePath -quit 1>$null 2>$null
    $deadline = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $deadline -and (Test-AgentProcessesAlive $Processes)) {
        Start-Sleep -Milliseconds 150
    }
    foreach ($proc in $Processes) {
        Stop-Process -Id $proc.ProcessId -Force -ErrorAction SilentlyContinue
    }
    $deadline = (Get-Date).AddSeconds(5)
    while ((Get-Date) -lt $deadline -and (Test-AgentProcessesAlive $Processes)) {
        Start-Sleep -Milliseconds 100
    }
}

# Stop only the installed copy, not another exe that happens to have the same filename.
$running = @(Get-CimInstance Win32_Process -Filter "Name='agw-agent.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -and $_.ExecutablePath -ieq $dest })
Stop-InstalledAgent $running $dest
Start-Sleep -Milliseconds 300

$key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
Remove-ItemProperty -Path $key -Name "AttentionGatewayAgent" -ErrorAction SilentlyContinue

if (Test-Path $binDir) {
    Remove-Item $binDir -Recurse -Force
}

if ($RemoveData) {
    if (Test-Path $appDir) { Remove-Item $appDir -Recurse -Force }
    if (Test-Path $localDir) { Remove-Item $localDir -Recurse -Force }
    Write-Host "removed the program, startup entry, settings, queued data, and delivery records"
} else {
    Write-Host "removed the program and startup entry"
    Write-Host "kept settings/data for a future reinstall: $appDir and $localDir"
}
Write-Host "If a dead tray icon remains, hover over it or sign out and back in; Windows clears it."
'@
Set-Content -Path (Join-Path $stage 'uninstall.ps1') -Value $uninstall -Encoding ASCII

$installGuide = Join-Path $root 'clients/windows/INSTALL.md'
if (-not (Test-Path $installGuide)) { throw "missing install guide: $installGuide" }
Copy-Item $installGuide (Join-Path $stage 'INSTALL.md') -Force

Remove-Item $zip -Force -ErrorAction SilentlyContinue
Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip -CompressionLevel Optimal

# Fail the build if packaging missed the executables. This is not redundant with
# go build succeeding: a relative -OutDir bug can otherwise produce a zip with only
# README/install.ps1 while CI still looks green.
Add-Type -AssemblyName System.IO.Compression.FileSystem
$archive = [System.IO.Compression.ZipFile]::OpenRead($zip)
try {
    $entries = @($archive.Entries | ForEach-Object { $_.FullName })
} finally {
    $archive.Dispose()
}
foreach ($required in @('agw-agent-windows-amd64.exe', 'agw-agent-windows-arm64.exe', 'README.txt', 'INSTALL.md', 'install.ps1', 'uninstall.ps1')) {
    if ($entries -notcontains $required) { throw "release zip missing $required" }
}
$hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLowerInvariant()
Set-Content -Path ($zip + '.sha256') -Value "$hash  $(Split-Path $zip -Leaf)" -Encoding ASCII

Write-Host "release zip: $zip"
Write-Host "sha256: $hash"
