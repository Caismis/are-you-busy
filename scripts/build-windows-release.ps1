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

Quick start
1. Ask the server operator for:
   - server URL, for example http://server.example.com:8787
   - the device bearer token (the server AGW_TOKEN; this is not an MCP Agent token)
   - a device ID, or use the generated default
2. Easiest setup: run this in PowerShell in the extracted folder:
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
Copy-Item $src $dest -Force
Copy-Item (Join-Path $scriptDir "README.txt") (Join-Path $destDir "README.txt") -Force -ErrorAction SilentlyContinue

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
foreach ($required in @('agw-agent-windows-amd64.exe', 'agw-agent-windows-arm64.exe', 'README.txt', 'install.ps1')) {
    if ($entries -notcontains $required) { throw "release zip missing $required" }
}
$hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLowerInvariant()
Set-Content -Path ($zip + '.sha256') -Value "$hash  $(Split-Path $zip -Leaf)" -Encoding ASCII

Write-Host "release zip: $zip"
Write-Host "sha256: $hash"
