# Windows tray status real-machine verification.
# Requires built server and agent binaries; prints PASS/FAIL for externally visible tray tooltip updates.

param(
    [string]$AgentExe = "",
    [string]$ServerExe = "",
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

function Wait-For([scriptblock]$Condition, [int]$TimeoutMs, [int]$IntervalMs = 150) {
    $deadline = (Get-Date).AddMilliseconds($TimeoutMs)
    while ((Get-Date) -lt $deadline) {
        $value = & $Condition
        if ($value) { return $value }
        Start-Sleep -Milliseconds $IntervalMs
    }
    return $null
}

function Resolve-RequiredExe([string]$Given, [string[]]$Candidates, [string]$What) {
    if ($Given) {
        $p = Resolve-Path $Given -ErrorAction SilentlyContinue
        if ($p) { return $p.Path }
        throw "$what not found: $Given"
    }
    foreach ($candidate in $Candidates) {
        if (Test-Path $candidate) { return (Resolve-Path $candidate).Path }
    }
    throw "$what not found; pass the path explicitly"
}


# TrayProbe::GetButtons escapes non-ASCII as \uXXXX; match that representation.
$EscTitle = '\u6ce8\u610f\u529b\u7f51\u5173'
$EscUnconfigured = '\u672a\u914d\u7f6e'
$EscDisconnected = '\u8fde\u4e0d\u4e0a\u7f51\u5173'
$EscOK = '\u5df2\u8fde\u63a5\uff0c\u4e0a\u62a5\u6b63\u5e38'
$EscLastReport = '\u6700\u8fd1\u4e0a\u62a5'
$EscSpool = '\u672c\u5730\u7f13\u5b58'
$EscWeight = '\u6743\u91cd'
$EscNever = '\u4ece\u672a'

function Find-LiveTrayTip([int]$ProcessId, [string[]]$Needles) {
    foreach ($b in @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $ProcessId -and $_.OwnerWindowAlive })) {
        $ok = $true
        foreach ($needle in $Needles) {
            if (-not $b.Text.Contains($needle)) { $ok = $false; break }
        }
        if ($ok) { return $b.Text }
    }
    return $null
}

function Wait-TrayTip([int]$ProcessId, [string[]]$Needles, [int]$TimeoutMs) {
    return Wait-For { Find-LiveTrayTip $ProcessId $Needles } $TimeoutMs 150
}

function Get-AttentionTrayDebug {
    $rows = @(Parse-TrayButtons | Where-Object { $_.Attention } | ForEach-Object {
        "pid=$($_.OwnerPid) alive=$($_.OwnerWindowAlive) text=$($_.Text)"
    })
    if ($rows.Count -gt 8) { $rows = @($rows | Select-Object -First 8) + "... $($rows.Count - 8) more" }
    return ($rows -join ' ;; ')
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

function Wait-ServerHealth([int]$ServerPort) {
    return Wait-For {
        try {
            $resp = Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$ServerPort/healthz" -TimeoutSec 1
            if ($resp.StatusCode -eq 200) { $true } else { $null }
        } catch { $null }
    } 8000 200
}

function Stop-IfRunning($Process) {
    if ($Process -ne $null -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        [void](Wait-For { if ($Process.HasExited) { $true } else { $false } } 3000 100)
    }
}

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
if ($Port -le 0) {
    $listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $Port = $listener.LocalEndpoint.Port
    $listener.Stop()
}
$agentExe = Resolve-RequiredExe $AgentExe @(
    (Join-Path $root 'clients\windows\dist\agw-agent-windows-amd64.exe'),
    (Join-Path $root 'clients\windows\dist\agw-agent-traytest.exe')
) 'agent executable'
$serverExe = Resolve-RequiredExe $ServerExe @(
    (Join-Path $root 'server\dist\agw-windows-amd64.exe'),
    (Join-Path $root 'server\dist\agw.exe')
) 'server executable'

$configDir = Join-Path $env:APPDATA 'attention-gateway'
$configFile = Join-Path $configDir 'config.json'
$backupFile = Join-Path $env:TEMP ('agw-config-backup-' + [guid]::NewGuid().ToString('N') + '.json')
$hadConfig = Test-Path $configFile
$agent = $null
$server = $null
$token = 'tray-status-e2e-token'
$dbPath = Join-Path $env:TEMP ('agw-tray-status-' + [guid]::NewGuid().ToString('N') + '.db')

try {
    Write-Host "Using agent: $agentExe"
    Write-Host "Using server: $serverExe"
    Write-Host "Server port: $Port"

    @(Get-Process | Where-Object { $_.ProcessName -like 'agw-agent*' }) | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 700
    if ($hadConfig) {
        Copy-Item $configFile $backupFile -Force
        Remove-Item $configFile -Force
    }

    $log1 = Join-Path $env:TEMP ('agw-tray-unconfigured-' + [guid]::NewGuid().ToString('N') + '.log')
    $spool1 = Join-Path $env:TEMP ('agw-tray-unconfigured-' + [guid]::NewGuid().ToString('N') + '.jsonl')
    $agent = Start-Process -FilePath $agentExe -ArgumentList @('-spool', $spool1, '-log-file', $log1) -PassThru -WindowStyle Hidden
    $tip = Wait-TrayTip $agent.Id @($EscTitle, $EscUnconfigured, $EscLastReport, $EscSpool) 8000
    Add-Result 'unconfigured tray tooltip exposes state, last report, and queued count' ($tip -ne $null) ($(if ($tip) { $tip } else { 'no matching live tray tooltip' }))
    Stop-IfRunning $agent
    $agent = $null

    $server = Start-AgwServer $serverExe $dbPath $Port $token
    $healthy = Wait-ServerHealth $Port
    Add-Result 'real server starts for tray status verification' ($healthy -eq $true)

    $log2 = Join-Path $env:TEMP ('agw-tray-connected-' + [guid]::NewGuid().ToString('N') + '.log')
    $agentArgs = @(
        '-server', "http://127.0.0.1:$Port",
        '-token', $token,
        '-device-id', "tray-status-$Port",
        '-active-interval', '5s',
        '-idle-interval', '5s',
        '-poll-interval', '1s',
        '-http-timeout', '1s',
        '-spool', (Join-Path $env:TEMP ('agw-tray-connected-' + [guid]::NewGuid().ToString('N') + '.jsonl')),
        '-log-file', $log2
    )
    $agent = Start-Process -FilePath $agentExe -ArgumentList $agentArgs -PassThru -WindowStyle Hidden
    $tip = Wait-TrayTip $agent.Id @($EscTitle, $EscOK, $EscLastReport, $EscWeight, $EscSpool) 20000
    Add-Result 'successful first report updates tray to normal and exposes presence weight while the process is running' ($tip -ne $null) ($(if ($tip) { $tip } else { 'normal state not visible within 20s :: ' + (Get-AttentionTrayDebug) }))
    if ($tip -ne $null) {
        Add-Result 'normal tray tooltip has a concrete recent-report time' (-not $tip.Contains($EscNever)) $tip
    }

    Stop-IfRunning $server
    $server = $null
    $tip = Wait-TrayTip $agent.Id @($EscTitle, $EscDisconnected, $EscLastReport, $EscSpool) 45000
    Add-Result 'server outage updates tray to unreachable while the process is running' ($tip -ne $null) ($(if ($tip) { $tip } else { 'unreachable state not visible within 45s :: ' + (Get-AttentionTrayDebug) }))

    $server = Start-AgwServer $serverExe $dbPath $Port $token
    $healthy = Wait-ServerHealth $Port
    Add-Result 'real server restarts for recovery verification' ($healthy -eq $true)
    $tip = Wait-TrayTip $agent.Id @($EscTitle, $EscOK, $EscLastReport, $EscWeight, $EscSpool) 20000
    Add-Result 'successful report after recovery updates tray back to normal with presence weight while the process is running' ($tip -ne $null) ($(if ($tip) { $tip } else { 'recovered normal state not visible within 20s :: ' + (Get-AttentionTrayDebug) }))
} catch {
    Add-Result 'script execution completed' $false $_.Exception.Message
} finally {
    Stop-IfRunning $agent
    Stop-IfRunning $server
    if ($hadConfig) {
        New-Item -ItemType Directory -Force -Path $configDir | Out-Null
        Copy-Item $backupFile $configFile -Force -ErrorAction SilentlyContinue
        Remove-Item $backupFile -Force -ErrorAction SilentlyContinue
    } elseif (Test-Path $configFile) {
        Remove-Item $configFile -Force -ErrorAction SilentlyContinue
    }
    Remove-Item $dbPath -Force -ErrorAction SilentlyContinue
}

Write-Host ''
foreach ($r in $script:results) {
    $status = if ($r.Pass) { 'PASS' } else { 'FAIL' }
    Write-Host "$status $($r.Name)"
}
if ($script:failed) { exit 1 }
exit 0
