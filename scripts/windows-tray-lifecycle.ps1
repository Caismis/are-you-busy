# Windows tray lifecycle verification.
#
# REQUIRES AN INTERACTIVE DESKTOP SESSION. The Windows notification area only
# exists while an interactive shell (explorer.exe) is running; on a headless or
# service-session CI runner Shell_NotifyIcon is a no-op and there is nothing to
# assert, so this script cannot run in plain CI. See docs/DESIGN.md and the PR
# description for details.
#
# What it proves on a real interactive desktop:
#   1. The running agent shows exactly ONE attention-gateway tray icon.
#   2. Showing a notification does NOT create a second icon (the MyGo tray owns
#      the balloon; the legacy Win32 notifier is only a no-GUI fallback).
#   3. Graceful shutdown via `agw-agent.exe -quit` removes the icon completely.
#   4. uninstall.ps1 stops the agent through the graceful path and the icon is
#      removed; program dir, startup entry, config and spool are deleted.
#
# What it does NOT prove: a force-killed process cannot clean up its icon
# (Windows gives no way to run code in a killed process), and the tray-menu
# "Quit" click path is exercised manually — it calls the same Host.Quit as the
# -quit IPC path tested here.

param(
    [switch]$SkipBuild,
    [int]$Port = 0
)

. (Join-Path $PSScriptRoot 'tray-probe.ps1')
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
$script:failed = $false
$script:results = New-Object System.Collections.Generic.List[object]

function Add-Result([string]$Name, [bool]$Pass, [string]$Detail = '') {
    $script:results.Add([pscustomobject]@{ Name = $Name; Pass = $Pass; Detail = $Detail })
    $status = if ($Pass) { 'PASS' } else { 'FAIL'; $script:failed = $true }
    if ($Detail) { Write-Host "$status $Name - $Detail" } else { Write-Host "$status $Name" }
}

function Wait-For([scriptblock]$Condition, [int]$TimeoutMs, [int]$IntervalMs = 200) {
    $deadline = (Get-Date).AddMilliseconds($TimeoutMs)
    while ((Get-Date) -lt $deadline) {
        $value = & $Condition
        if ($value) { return $value }
        Start-Sleep -Milliseconds $IntervalMs
    }
    return $null
}

function Get-FreeTcpPort {
    $listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $p = $listener.LocalEndpoint.Port
    $listener.Stop()
    return $p
}

function Get-LiveAgentIcons([int]$ProcId) {
    $icons = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $ProcId -and $_.OwnerWindowAlive })
    $seen = @{}
    $unique = @()
    foreach ($i in $icons) {
        $key = "$($i.Hwnd):$($i.IconUid)"
        if (-not $seen.ContainsKey($key)) {
            $seen[$key] = $true
            $unique += $i
        }
    }
    return $unique
}

function Find-ResidualIcons([string[]]$Keys) {
    return @(Parse-TrayButtons | Where-Object { $_.Attention -and ($Keys -contains "$($_.Hwnd):$($_.IconUid)") })
}

function Start-AgwServer([string]$Exe, [string]$DbPath, [int]$ServerPort, [string]$Token) {
    $oldAddr = $env:AGW_ADDR
    $oldDb = $env:AGW_DB
    $oldToken = $env:AGW_TOKEN
    $oldTz = $env:AGW_TZ
    try {
        $env:AGW_ADDR = "127.0.0.1:$ServerPort"
        $env:AGW_DB = $DbPath
        $env:AGW_TOKEN = $Token
        $env:AGW_TZ = 'UTC'
        return Start-Process -FilePath $Exe -PassThru -WindowStyle Hidden
    } finally {
        $env:AGW_ADDR = $oldAddr
        $env:AGW_DB = $oldDb
        $env:AGW_TOKEN = $oldToken
        $env:AGW_TZ = $oldTz
    }
}

function Stop-IfRunning($Process) {
    if ($Process -ne $null -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        [void](Wait-For { if ($Process.HasExited) { $true } else { $null } } 3000 100)
    }
}

function Wait-AgentExit($Process, [int]$Seconds) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $deadline -and -not $Process.HasExited) {
        Start-Sleep -Milliseconds 150
    }
    return $Process.HasExited
}

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$serverExe = Join-Path $root 'server\dist\agw-windows-amd64.exe'
$stageDir = Join-Path $root 'artifacts\windows-release\agw-agent-windows-lifecycle'
$stageExe = Join-Path $stageDir 'agw-agent-windows-amd64.exe'

if (-not $SkipBuild) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw 'go is not on PATH; build the binaries first or install Go'
    }
    Write-Host 'building server and release stage...'
    Push-Location (Join-Path $root 'server')
    try {
        $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
        go build -o dist\agw-windows-amd64.exe .\cmd\agw
        if ($LASTEXITCODE -ne 0) { throw 'server build failed' }
    } finally {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
        Pop-Location
    }
    & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'scripts\build-windows-release.ps1') -Version lifecycle -OutDir (Join-Path $root 'artifacts\windows-release')
    if ($LASTEXITCODE -ne 0) { throw 'release stage build failed' }
}
if (-not (Test-Path $serverExe)) { throw "server exe not found: $serverExe" }
if (-not (Test-Path $stageExe)) { throw "agent exe not found: $stageExe" }

if ($Port -eq 0) { $Port = Get-FreeTcpPort }
$token = 'tray-lifecycle-token'
$deviceID = 'tray-lifecycle-device'
$work = Join-Path $env:TEMP ('agw-tray-lifecycle-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $work | Out-Null

# ---------------------------------------------------------------
# Phase 1: live icon count, notification reuse, graceful -quit exit
# ---------------------------------------------------------------
$server = $null
$agent = $null
try {
    $dbPath = Join-Path $work 'server.db'
    $server = Start-AgwServer $serverExe $dbPath $Port $token
    $healthy = Wait-For {
        try {
            $resp = Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$Port/healthz" -TimeoutSec 1
            if ($resp.StatusCode -eq 200) { $true } else { $null }
        } catch { $null }
    } 8000
    Add-Result 'test server is healthy' ($healthy -eq $true)

    $cfgPath = Join-Path $work 'config.json'
    $spoolPath = Join-Path $work 'spool.jsonl'
    $deliveryPath = Join-Path $work 'delivered-notifications.json'
    $cfg = @{
        version = 1
        serverUrl = "http://127.0.0.1:$Port"
        token = $token
        deviceId = $deviceID
        spoolPath = $spoolPath
        pollIntervalSeconds = 1
        httpTimeoutSeconds = 2
        logLevel = 'info'
        logFile = (Join-Path $work 'agent.log')
    }
    [System.IO.File]::WriteAllText($cfgPath, ($cfg | ConvertTo-Json -Compress), [System.Text.Encoding]::ASCII)

    $oldCfgEnv = $env:AGW_CONFIG
    $env:AGW_CONFIG = $cfgPath
    try {
        $agent = Start-Process -FilePath $stageExe -PassThru -WindowStyle Hidden

        $icons = @()
        $deadline = (Get-Date).AddSeconds(10)
        while ((Get-Date) -lt $deadline -and $icons.Count -eq 0) {
            $icons = @(Get-LiveAgentIcons $agent.Id)
            if ($icons.Count -eq 0) { Start-Sleep -Milliseconds 200 }
        }
        Add-Result 'running agent shows exactly one tray icon' ($icons.Count -eq 1) "liveCount=$($icons.Count) pid=$($agent.Id)"
        $keys = @($icons | ForEach-Object { "$($_.Hwnd):$($_.IconUid)" })

        $headers = @{ Authorization = "Bearer $token" }
        $created = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:$Port/api/v1/notifications" -Headers $headers -ContentType 'application/json' -Body (@{
            sourceAgent = 'tray-lifecycle'
            title = 'tray lifecycle check'
            body = 'the balloon must reuse the existing tray icon'
            priority = 'urgent'
            deliveryPolicy = 'immediate'
            targetDevice = $deviceID
        } | ConvertTo-Json -Compress) -TimeoutSec 10
        $nid = $created.notification.id

        $shown = Wait-For {
            if (Test-Path $deliveryPath) {
                try {
                    $entries = @((Get-Content $deliveryPath -Raw | ConvertFrom-Json).entries | Where-Object { $_.id -eq $nid -and $_.shownAt })
                    if ($entries.Count -gt 0) { $true } else { $null }
                } catch { $null }
            }
        } 45000
        Add-Result 'notification is actually shown by the agent' ($shown -eq $true) "id=$nid"

        Start-Sleep -Milliseconds 600
        $afterNotify = @(Get-LiveAgentIcons $agent.Id)
        $sameKeys = $true
        foreach ($i in $afterNotify) {
            if (-not ($keys -contains "$($i.Hwnd):$($i.IconUid)")) { $sameKeys = $false }
        }
        Add-Result 'notification does not create a second tray icon' ($afterNotify.Count -eq 1 -and $sameKeys) "liveCount=$($afterNotify.Count)"

        & $stageExe -quit 1>$null 2>$null
        $exited = Wait-AgentExit $agent 10
        Add-Result 'graceful -quit exits the agent process' $exited

        Start-Sleep -Milliseconds 700
        $residual = @(Find-ResidualIcons $keys)
        Add-Result 'graceful exit removes the tray icon completely' ($residual.Count -eq 0) "residual=$($residual.Count)"

        # Phase 1b: -no-gui mode uses the legacy Win32 fallback notifier, which
        # must own exactly one static icon and clean it up on -quit as well.
        $agentNoGui = Start-Process -FilePath $stageExe -ArgumentList '-no-gui' -PassThru -WindowStyle Hidden
        try {
            $iconsNg = @()
            $deadlineNg = (Get-Date).AddSeconds(10)
            while ((Get-Date) -lt $deadlineNg -and $iconsNg.Count -eq 0) {
                $iconsNg = @(Get-LiveAgentIcons $agentNoGui.Id)
                if ($iconsNg.Count -eq 0) { Start-Sleep -Milliseconds 200 }
            }
            Add-Result 'no-gui fallback shows exactly one tray icon' ($iconsNg.Count -eq 1) "liveCount=$($iconsNg.Count)"
            $keysNg = @($iconsNg | ForEach-Object { "$($_.Hwnd):$($_.IconUid)" })

            & $stageExe -quit 1>$null 2>$null
            $exitedNg = Wait-AgentExit $agentNoGui 10
            Add-Result 'graceful -quit exits the no-gui agent process' $exitedNg
            Start-Sleep -Milliseconds 700
            $residualNg = @(Find-ResidualIcons $keysNg)
            Add-Result 'no-gui exit removes the fallback tray icon completely' ($residualNg.Count -eq 0) "residual=$($residualNg.Count)"
        } finally {
            Stop-IfRunning $agentNoGui
        }
    } finally {
        $env:AGW_CONFIG = $oldCfgEnv
    }
} finally {
    Stop-IfRunning $agent
    Stop-IfRunning $server
}

# ---------------------------------------------------------------
# Phase 2: clean install -> uninstall path removes the icon
# ---------------------------------------------------------------
$appDir = Join-Path $env:APPDATA 'attention-gateway'
$localDir = Join-Path $env:LOCALAPPDATA 'attention-gateway'
$startupKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$startupName = 'AttentionGatewayAgent'
$backup = Join-Path $work 'backup'
New-Item -ItemType Directory -Force -Path $backup | Out-Null
$installedAgent = $null

$hadApp = Test-Path $appDir
$hadLocal = Test-Path $localDir
$startupItem = Get-ItemProperty -Path $startupKey -Name $startupName -ErrorAction SilentlyContinue
$hadStartup = $startupItem -ne $null
if ($hadApp) { Copy-Item $appDir (Join-Path $backup 'app') -Recurse -Force }
if ($hadLocal) { Copy-Item $localDir (Join-Path $backup 'local') -Recurse -Force }
if ($hadStartup) { $startupValue = $startupItem.$startupName } else { $startupValue = $null }

try {
    # Controlled clean slate for the install under test.
    $preExisting = @(Get-CimInstance Win32_Process -Filter "Name='agw-agent.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -and $_.ExecutablePath -ieq (Join-Path $appDir 'bin\agw-agent.exe') })
    foreach ($proc in $preExisting) { Stop-Process -Id $proc.ProcessId -Force -ErrorAction SilentlyContinue }
    if ($hadApp) { Remove-Item $appDir -Recurse -Force }
    if ($hadLocal) { Remove-Item $localDir -Recurse -Force }
    Remove-ItemProperty -Path $startupKey -Name $startupName -ErrorAction SilentlyContinue

    & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $stageDir 'install.ps1') -Startup | Out-Null
    $installedExe = Join-Path $appDir 'bin\agw-agent.exe'
    Add-Result 'install.ps1 installs the agent with autostart' ((Test-Path $installedExe) -and ((Get-ItemProperty -Path $startupKey -Name $startupName -ErrorAction SilentlyContinue) -ne $null))

    $installedAgent = Start-Process -FilePath $installedExe -PassThru -WindowStyle Hidden
    $icons2 = @()
    $deadline2 = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $deadline2 -and $icons2.Count -eq 0) {
        $icons2 = @(Get-LiveAgentIcons $installedAgent.Id)
        if ($icons2.Count -eq 0) { Start-Sleep -Milliseconds 200 }
    }
    Add-Result 'installed agent shows exactly one tray icon' ($icons2.Count -eq 1) "liveCount=$($icons2.Count)"
    $keys2 = @($icons2 | ForEach-Object { "$($_.Hwnd):$($_.IconUid)" })

    & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $appDir 'bin\uninstall.ps1') -RemoveData | Out-Null

    $exited2 = Wait-AgentExit $installedAgent 5
    Add-Result 'uninstall stops the installed agent process' $exited2

    Start-Sleep -Milliseconds 700
    $residual2 = @(Find-ResidualIcons $keys2)
    Add-Result 'uninstall removes the tray icon completely' ($residual2.Count -eq 0) "residual=$($residual2.Count)"

    $cleaned = (-not (Test-Path $appDir)) -and (-not (Test-Path $localDir)) -and ((Get-ItemProperty -Path $startupKey -Name $startupName -ErrorAction SilentlyContinue) -eq $null)
    Add-Result 'uninstall removes program, config, data, and startup entry' $cleaned
} finally {
    Stop-IfRunning $installedAgent
    # Restore whatever was installed before this test so the machine is unchanged.
    if (Test-Path $appDir) { Remove-Item $appDir -Recurse -Force -ErrorAction SilentlyContinue }
    if (Test-Path $localDir) { Remove-Item $localDir -Recurse -Force -ErrorAction SilentlyContinue }
    Remove-ItemProperty -Path $startupKey -Name $startupName -ErrorAction SilentlyContinue
    if ($hadApp) { Copy-Item (Join-Path $backup 'app') $appDir -Recurse -Force }
    if ($hadLocal) { Copy-Item (Join-Path $backup 'local') $localDir -Recurse -Force }
    if ($hadStartup) { Set-ItemProperty -Path $startupKey -Name $startupName -Value $startupValue }
}

Write-Host ''
Write-Host ('tray lifecycle: {0}/{1} PASS' -f @($script:results | Where-Object { $_.Pass }).Count, $script:results.Count)
if ($script:failed) { exit 1 }
exit 0
