# Windows client crash-recovery negative verification.
# Runs the real agw-agent.exe (and, for notification recovery, a real server),
# injects corruption/crash conditions, and prints PASS/FAIL for each assertion.

param(
    [string]$ServerExe = "",
    [string]$AgentExe = ""
)

$ErrorActionPreference = 'Stop'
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

function Get-FreePort {
    $listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, 0)
    $listener.Start()
    try { return $listener.LocalEndpoint.Port } finally { $listener.Stop() }
}

function Quote-Arg([string]$s) {
    if ($s -notmatch '[\s"]') { return $s }
    return '"' + ($s -replace '"', '\"') + '"'
}

function Invoke-GoBuild([string]$WorkDir, [string]$Package, [string]$Out) {
    $go = Get-Command go -ErrorAction SilentlyContinue
    if (-not $go) { throw "Go toolchain is required to build $Package; pass -ServerExe/-AgentExe instead" }
    Push-Location $WorkDir
    try {
        & $go.Source build -o $Out $Package
        if ($LASTEXITCODE -ne 0) { throw "go build $Package failed" }
    } finally { Pop-Location }
}

function Stop-TestProcess($Process) {
    if ($Process -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        Wait-Process -Id $Process.Id -Timeout 5 -ErrorAction SilentlyContinue
    }
}

function Start-AgentProcess([string[]]$ArgList, [hashtable]$Env = @{}, [string]$StdErr = '', [string]$StdOut = '') {
    $names = @('AGW_CONFIG','AGW_TEST_SPOOL_CRASH_ON_WRITE','AGW_TEST_SPOOL_CRASH_AFTER_BYTES')
    $old = @{}
    foreach ($name in $names) { $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $null, 'Process') }
    foreach ($key in $Env.Keys) { [Environment]::SetEnvironmentVariable($key, [string]$Env[$key], 'Process') }
    try {
        $line = ($ArgList | ForEach-Object { Quote-Arg $_ }) -join ' '
        $start = @{
            FilePath = $script:AgentExe
            ArgumentList = $line
            WorkingDirectory = $script:tmp
            PassThru = $true
        }
        if ($StdErr) { $start.RedirectStandardError = $StdErr }
        if ($StdOut) { $start.RedirectStandardOutput = $StdOut }
        return Start-Process @start
    } finally {
        foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

function Start-Gateway([string]$Addr, [string]$Db, [string]$Token, [string]$Log) {
    $old = @{}
    foreach ($name in 'AGW_ADDR','AGW_DB','AGW_TOKEN','AGW_TZ') { $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    [Environment]::SetEnvironmentVariable('AGW_ADDR', $Addr, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_DB', $Db, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TOKEN', $Token, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TZ', 'UTC', 'Process')
    try {
        return Start-Process -FilePath $script:ServerExe -WorkingDirectory $script:tmp -RedirectStandardError $Log -PassThru
    } finally {
        foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

function Invoke-Api([string]$Base, [string]$Token, [string]$Method, [string]$Path, $Body = $null) {
    $headers = @{ Authorization = "Bearer $Token" }
    if ($null -ne $Body) {
        $json = if ($Body -is [string]) { $Body } else { $Body | ConvertTo-Json -Depth 10 -Compress }
        return Invoke-RestMethod -Method $Method -Uri ($Base + $Path) -Headers $headers -ContentType 'application/json' -Body $json -TimeoutSec 10
    }
    return Invoke-RestMethod -Method $Method -Uri ($Base + $Path) -Headers $headers -TimeoutSec 10
}


function Read-AllTextShared([string]$Path) {
    $fs = New-Object System.IO.FileStream($Path, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
    try {
        $reader = New-Object System.IO.StreamReader($fs)
        try { return $reader.ReadToEnd() } finally { $reader.Dispose() }
    } finally {
        $fs.Dispose()
    }
}


function Convert-JsonLineSafe([string]$Line) {
    try { return ($line | ConvertFrom-Json -ErrorAction Stop) } catch { return $null }
}

function Read-SpoolLines([string]$Path) {
    if (-not (Test-Path $Path)) { return @() }
    $raw = Read-AllTextShared $Path
    return @($raw -split "`n" | Where-Object { $_.Trim().Length -gt 0 })
}

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$script:tmp = Join-Path $env:TEMP ('agw-crash-recovery-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $script:tmp | Out-Null

if (-not $ServerExe) {
    $ServerExe = Join-Path $script:tmp 'agw-server.exe'
    Invoke-GoBuild (Join-Path $root 'server') './cmd/agw' $ServerExe
}
if (-not $AgentExe) {
    $AgentExe = Join-Path $script:tmp 'agw-agent.exe'
    Invoke-GoBuild (Join-Path $root 'clients\windows') './cmd/agw-agent' $AgentExe
}
$script:ServerExe = (Resolve-Path $ServerExe).Path
$script:AgentExe = (Resolve-Path $AgentExe).Path

$processes = New-Object System.Collections.Generic.List[object]
try {
    # 1. Hard-kill the real agent while the second spool append is halfway written.
    try {
        $caseDir = Join-Path $script:tmp 'spool-crash'
        New-Item -ItemType Directory -Force -Path $caseDir | Out-Null
        $spoolPath = Join-Path $caseDir 'signals.jsonl'
        $agentLog = Join-Path $caseDir 'agent.log'
        $deadPort = Get-FreePort
        $missingConfig = Join-Path $caseDir 'missing-config.json'
        $args = @(
            '-server', "http://127.0.0.1:$deadPort",
            '-token', 'crash-recovery-token',
            '-device-id', 'crash-recovery-windows',
            '-spool', $spoolPath,
            '-poll-interval', '5s',
            '-http-timeout', '500ms',
            '-active-interval', '5s',
            '-idle-interval', '5s',
            '-log-level', 'debug',
            '-log-file', $agentLog,
            '-no-gui'
        )
        $agent = Start-AgentProcess $args @{
            AGW_CONFIG = $missingConfig
            AGW_TEST_SPOOL_CRASH_ON_WRITE = '2'
            AGW_TEST_SPOOL_CRASH_AFTER_BYTES = '32'
        }
        $processes.Add($agent)

        $crashedRaw = Wait-For {
            if (Test-Path $spoolPath) {
                $raw = Read-AllTextShared $spoolPath
                $firstNewline = $raw.IndexOf("`n")
                if ($firstNewline -gt 0 -and $raw.Length -gt $firstNewline + 1 -and -not $raw.EndsWith("`n")) { $raw }
            }
        } 14000
        if (-not $crashedRaw) { throw 'crash-injected partial second append never appeared in the spool' }
        $firstLine = $crashedRaw.Substring(0, $crashedRaw.IndexOf("`n"))
        $firstSignal = Convert-JsonLineSafe $firstLine
        if (-not $firstSignal) { throw "first spool line is not valid JSON: $($firstLine.Substring(0, [Math]::Min(80, $firstLine.Length)))" }

        Stop-TestProcess $agent
        $processes.Remove($agent) | Out-Null

        $crashedLines = Read-SpoolLines $spoolPath
        $completeJsonLines = 0
        foreach ($line in $crashedLines) {
            if (Convert-JsonLineSafe $line) { $completeJsonLines++ }
        }
        $looksTruncated = (-not $crashedRaw.EndsWith("`n")) -and $completeJsonLines -eq 1
        if (-not $looksTruncated) { throw "hard-killed spool did not contain one complete line plus one truncated line (bytes=$($crashedRaw.Length))" }

        Clear-Content $agentLog
        $restart = Start-AgentProcess $args @{ AGW_CONFIG = $missingConfig }
        $processes.Add($restart)
        $recovered = Wait-For {
            if ((Test-Path $agentLog) -and (Select-String -Path $agentLog -Pattern 'recovered buffered signals from previous run.*count=1' -Quiet)) { $true }
        } 8000
        if (-not $recovered) { throw 'restart did not recover exactly the completed sampled signal' }
        Stop-TestProcess $restart
        $processes.Remove($restart) | Out-Null

        $recoveredSignals = @()
        foreach ($line in Read-SpoolLines $spoolPath) {
            $parsed = Convert-JsonLineSafe $line
            if ($parsed) { $recoveredSignals += $parsed }
        }
        $stillThere = @($recoveredSignals | Where-Object { $_.deviceId -eq $firstSignal.deviceId -and $_.observedAt -eq $firstSignal.observedAt }).Count -eq 1
        Add-Result 'spool hard-kill during append recovers completed signals and drops only the truncated tail' ($stillThere -and $recoveredSignals.Count -ge 1) "recovered=$($recoveredSignals.Count) originalObservedAt=$($firstSignal.observedAt)"
    } catch { Add-Result 'spool hard-kill during append recovers completed signals and drops only the truncated tail' $false $_.Exception.Message }

    # 2. Malformed config.json must produce a readable fallback warning, not a panic or silent defaults.
    try {
        $caseDir = Join-Path $script:tmp 'bad-config'
        New-Item -ItemType Directory -Force -Path $caseDir | Out-Null
        $badConfig = Join-Path $caseDir 'config.json'
        [System.IO.File]::WriteAllText($badConfig, '{ "version": 1, "serverUrl": ')
        $stderr = Join-Path $caseDir 'stderr.txt'
        $stdout = Join-Path $caseDir 'stdout.txt'
        $probe = Start-AgentProcess @('-probe') @{ AGW_CONFIG = $badConfig } $stderr $stdout
        Wait-Process -Id $probe.Id -Timeout 20 -ErrorAction SilentlyContinue
        $probe.Refresh()
        $errText = if (Test-Path $stderr) { Get-Content $stderr -Raw } else { '' }
        $outText = if (Test-Path $stdout) { Get-Content $stdout -Raw } else { '' }
        $readable = $errText.Contains($badConfig) -and $errText.Contains('ignoring file and falling back to defaults/env/flags') -and ($errText -match 'parse|invalid character')
        $noPanic = ($errText + $outText) -notmatch 'panic:|goroutine \d+'
        Add-Result 'malformed config.json produces a readable fallback warning without panic' ($probe.HasExited -and $outText.Contains('observedAt') -and $readable -and $noPanic) "exited=$($probe.HasExited) warning=$readable probeOutput=$($outText.Contains('observedAt'))"
    } catch { Add-Result 'malformed config.json produces a readable fallback warning without panic' $false $_.Exception.Message }

    # 3. A half-truncated delivery store is backed up/self-healed and notifications can still be shown.
    $server = $null
    $agent = $null
    try {
        $caseDir = Join-Path $script:tmp 'truncated-delivery-store'
        New-Item -ItemType Directory -Force -Path $caseDir | Out-Null
        $spoolPath = Join-Path $caseDir 'signals.jsonl'
        $deliveryPath = Join-Path $caseDir 'delivered-notifications.json'
        $validStore = @{ entries = @(@{ id = 'old-shown'; shownAt = (Get-Date).ToUniversalTime().ToString('o') }) } | ConvertTo-Json -Depth 6 -Compress
        $halfLength = [Math]::Max(8, [int]($validStore.Length / 2))
        [System.IO.File]::WriteAllText($deliveryPath, $validStore.Substring(0, $halfLength))

        $port = Get-FreePort
        $base = "http://127.0.0.1:$port"
        $token = 'crash-recovery-device-token'
        $deviceID = 'crash-recovery-windows'
        $serverLog = Join-Path $caseDir 'server.log'
        $server = Start-Gateway "127.0.0.1:$port" (Join-Path $caseDir 'agw.db') $token $serverLog
        $processes.Add($server)
        $ready = Wait-For {
            try { if ((Invoke-RestMethod -Uri ($base + '/healthz') -TimeoutSec 2).ok) { $true } } catch {}
        } 10000 250
        if (-not $ready) { throw 'gateway did not become healthy' }
        Invoke-Api $base $token POST '/api/v1/state' @{ state = 'working'; interruptibility = 0.8; note = 'crash recovery'; until = (Get-Date).ToUniversalTime().AddHours(2).ToString('o') } | Out-Null
        $created = Invoke-Api $base $token POST '/api/v1/notifications' @{
            sourceAgent = 'crash-recovery-e2e'
            title = 'delivery store recovery test'
            body = 'truncated store must not prevent display'
            priority = 'urgent'
            deliveryPolicy = 'immediate'
            targetDevice = $deviceID
        }
        $id = $created.notification.id

        $agentLog = Join-Path $caseDir 'agent.log'
        $args = @(
            '-server', $base,
            '-token', $token,
            '-device-id', $deviceID,
            '-spool', $spoolPath,
            '-poll-interval', '5s',
            '-http-timeout', '1500ms',
            '-active-interval', '5s',
            '-idle-interval', '5s',
            '-log-level', 'debug',
            '-log-file', $agentLog,
            '-no-gui'
        )
        $agent = Start-AgentProcess $args @{ AGW_CONFIG = (Join-Path $caseDir 'missing-config.json') }
        $processes.Add($agent)
        $shown = Wait-For {
            if ((Test-Path $agentLog) -and (Select-String -Path $agentLog -Pattern "notification shown.*id=$id" -Quiet)) { $true }
        } 15000
        if (-not $shown) { throw "notification $id was not shown after store self-heal" }

        $corruptExists = Test-Path ($deliveryPath + '.corrupt')
        $healed = $null
        try { $healed = Get-Content $deliveryPath -Raw | ConvertFrom-Json } catch {}
        $entry = if ($healed) { @($healed.entries | Where-Object { $_.id -eq $id }) | Select-Object -First 1 } else { $null }
        Add-Result 'truncated delivery store self-heals and does not permanently prevent notifications' ($corruptExists -and $entry -and $entry.shownAt) "id=$id corruptBackup=$corruptExists shown=$([bool]($entry -and $entry.shownAt))"
    } catch { Add-Result 'truncated delivery store self-heals and does not permanently prevent notifications' $false $_.Exception.Message }
} finally {
    foreach ($p in $processes.ToArray()) { Stop-TestProcess $p }
}

$passCount = @($script:results | Where-Object { $_.Pass }).Count
$failCount = @($script:results | Where-Object { -not $_.Pass }).Count
Write-Host "SUMMARY: $passCount PASS, $failCount FAIL"
if ($script:failed) { exit 1 }
Write-Host 'Windows crash-recovery negative verification passed.'
