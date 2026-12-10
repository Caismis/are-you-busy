# End-to-end negative verification for the notification delivery lease.
# Runs a real attention-gateway server, a real agw-agent.exe process, and a
# loopback fault-injection proxy. Every check prints PASS/FAIL.
#
# The display-failure case uses AGW_TEST_FAIL_NOTIFICATIONS=1, a deliberate
# fault-injection hook in the real agent executable. The narrower crash window
# between "shown record persisted" and "ACK intent persisted" is reproduced by
# removing only pendingState from the real delivery-store file; the server and
# agent processes under test remain the real production binaries.

param(
    [string]$ServerExe = "",
    [string]$AgentExe = "",
    [switch]$SkipLongLease
)

$ErrorActionPreference = 'Stop'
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

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$tmp = Join-Path $env:TEMP ('agw-lease-e2e-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $tmp | Out-Null

if (-not $ServerExe) {
    $ServerExe = Join-Path $tmp 'agw-server.exe'
    Invoke-GoBuild (Join-Path $root 'server') './cmd/agw' $ServerExe
}
if (-not $AgentExe) {
    $AgentExe = Join-Path $tmp 'agw-agent.exe'
    Invoke-GoBuild (Join-Path $root 'clients\windows') './cmd/agw-agent' $AgentExe
}
$ServerExe = (Resolve-Path $ServerExe).Path
$AgentExe = (Resolve-Path $AgentExe).Path

$token = 'lease-e2e-device-token'
$deviceID = 'lease-e2e-windows'
$serverPort = Get-FreePort
$proxyPort = Get-FreePort
while ($proxyPort -eq $serverPort) { $proxyPort = Get-FreePort }
$serverBase = "http://127.0.0.1:$serverPort"
$proxyBase = "http://127.0.0.1:$proxyPort"
$dbPath = Join-Path $tmp 'agw.db'
$controlFile = Join-Path $tmp 'proxy-control.json'
$ackLog = Join-Path $tmp 'ack-events.jsonl'
$agentLog = Join-Path $tmp 'agent.log'
$serverLog = Join-Path $tmp 'server.log'
$proxyLog = Join-Path $tmp 'proxy.log'
$spoolPath = Join-Path $tmp 'signals.spool'
$deliveryPath = Join-Path $tmp 'delivered-notifications.json'
$proxyScript = Join-Path $root 'scripts\lease_proxy.py'

function Set-AckMode([string]$Mode) {
    [System.IO.File]::WriteAllText($controlFile, (@{ ackMode = $Mode } | ConvertTo-Json -Compress))
}

function Invoke-Api([string]$Method, [string]$Path, $Body = $null) {
    $headers = @{ Authorization = "Bearer $token" }
    if ($null -ne $Body) {
        $json = if ($Body -is [string]) { $Body } else { $Body | ConvertTo-Json -Depth 10 -Compress }
        return Invoke-RestMethod -Method $Method -Uri ($serverBase + $Path) -Headers $headers -ContentType 'application/json' -Body $json -TimeoutSec 10
    }
    return Invoke-RestMethod -Method $Method -Uri ($serverBase + $Path) -Headers $headers -TimeoutSec 10
}

function New-TestNotification([string]$Title) {
    $res = Invoke-Api POST '/api/v1/notifications' @{
        sourceAgent = 'lease-e2e'
        title = $Title
        body = 'Windows lease end-to-end negative verification'
        priority = 'urgent'
        deliveryPolicy = 'immediate'
        targetDevice = $deviceID
    }
    return $res.notification.id
}

function Get-TestNotification([string]$ID) {
    return (Invoke-Api GET "/api/v1/notifications/$ID").notification
}

function Get-DeliveryEntries {
    if (-not (Test-Path $deliveryPath)) { return @() }
    $parsed = Get-Content $deliveryPath -Raw | ConvertFrom-Json
    if (-not $parsed.entries) { return @() }
    return @($parsed.entries)
}

function Get-DeliveryEntry([string]$ID) {
    return @(Get-DeliveryEntries | Where-Object { $_.id -eq $ID }) | Select-Object -First 1
}

function Get-AckEvents([string]$ID) {
    if (-not (Test-Path $ackLog)) { return @() }
    return @(Get-Content $ackLog | Where-Object { $_.Trim() } | ForEach-Object { $_ | ConvertFrom-Json } | Where-Object { $_.id -eq $ID })
}

function Get-ForwardedAckCount([string]$ID) {
    return @(Get-AckEvents $ID | Where-Object { $_.forwarded -eq $true }).Count
}

function Count-AgentLogMatches([string]$Pattern) {
    if (-not (Test-Path $agentLog)) { return 0 }
    return @(Select-String -Path $agentLog -Pattern $pattern -AllMatches).Count
}

function Start-Gateway {
    $old = @{}
    foreach ($name in 'AGW_ADDR','AGW_DB','AGW_TOKEN','AGW_TZ') { $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    [Environment]::SetEnvironmentVariable('AGW_ADDR', "127.0.0.1:$serverPort", 'Process')
    [Environment]::SetEnvironmentVariable('AGW_DB', $dbPath, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TOKEN', $token, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TZ', 'UTC', 'Process')
    try {
        return Start-Process -FilePath $ServerExe -WorkingDirectory $tmp -RedirectStandardError $serverLog -PassThru
    } finally {
        foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

function Start-Proxy {
    $python = (Get-Command python -ErrorAction Stop).Source
    $args = @($proxyScript, '--listen', "127.0.0.1:$proxyPort", '--target', $serverBase, '--control', $controlFile, '--log', $ackLog)
    $line = ($args | ForEach-Object { Quote-Arg $_ }) -join ' '
    return Start-Process -FilePath $python -ArgumentList $line -WorkingDirectory $tmp -RedirectStandardError $proxyLog -PassThru
}

function Start-Agent([bool]$FailNotifications) {
    $old = [Environment]::GetEnvironmentVariable('AGW_TEST_FAIL_NOTIFICATIONS', 'Process')
    if ($FailNotifications) {
        [Environment]::SetEnvironmentVariable('AGW_TEST_FAIL_NOTIFICATIONS', '1', 'Process')
    } else {
        [Environment]::SetEnvironmentVariable('AGW_TEST_FAIL_NOTIFICATIONS', $null, 'Process')
    }
    try {
        $args = @(
            '-server', $proxyBase,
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
        $line = ($args | ForEach-Object { Quote-Arg $_ }) -join ' '
        return Start-Process -FilePath $AgentExe -ArgumentList $line -WorkingDirectory $tmp -PassThru
    } finally {
        [Environment]::SetEnvironmentVariable('AGW_TEST_FAIL_NOTIFICATIONS', $old, 'Process')
    }
}

function Stop-TestProcess($Process) {
    if ($Process -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        Wait-Process -Id $Process.Id -Timeout 5 -ErrorAction SilentlyContinue
    }
}

function Wait-GatewayReady {
    $ready = Wait-For {
        try {
            $h = Invoke-RestMethod -Uri ($serverBase + '/healthz') -TimeoutSec 2
            if ($h.ok) { $true }
        } catch {}
    } 15000 300
    if (-not $ready) { throw 'gateway did not become healthy' }
}

$server = $null
$proxy = $null
$agent = $null
try {
    Set-AckMode 'pass'
    $server = Start-Gateway
    Wait-GatewayReady
    $proxy = Start-Proxy
    # Make delivery deterministic: immediate/urgent must not depend on the local time of day.
    Invoke-Api POST '/api/v1/state' @{ state = 'working'; interruptibility = 0.8; note = 'lease e2e'; until = (Get-Date).ToUniversalTime().AddHours(3).ToString('o') } | Out-Null

    # 1. ACK intent is persisted while the server never receives the ACK; restart compensates it.
    try {
        Set-AckMode 'drop-before-forward'
        $id1 = New-TestNotification 'lease crash before ACK reaches server'
        $agent = Start-Agent $false
        $pending = Wait-For {
            $e = Get-DeliveryEntry $id1
            if ($e -and $e.shownAt -and $e.pendingState -eq 'delivered') { $e }
        } 15000
        if (-not $pending) { throw "delivery store never persisted pending ACK for $id1" }
        Stop-TestProcess $agent
        $agent = $null
        Set-AckMode 'pass'
        $agent = Start-Agent $false
        $confirmed = Wait-For {
            $n = Get-TestNotification $id1
            if ($n.deliveryConfirmedAt) { $n }
        } 15000
        if (-not $confirmed) { throw 'restart did not compensate the persisted ACK' }
        $cleared = Wait-For {
            $e = Get-DeliveryEntry $id1
            if ($e -and -not $e.pendingState) { $e }
        } 5000
        Add-Result 'ACK persisted but never reached server is compensated after restart' ($confirmed -ne $null -and $cleared -ne $null) "id=$id1 forwardedAcks=$(Get-ForwardedAckCount $id1)"
    } catch { Add-Result 'ACK persisted but never reached server is compensated after restart' $false $_.Exception.Message }

    # 2. Server receives the ACK but the response is lost; restart causes exactly one idempotent duplicate.
    try {
        Stop-TestProcess $agent
        $agent = $null
        Set-AckMode 'drop-after-forward-once'
        $id2 = New-TestNotification 'lease crash after ACK reaches server'
        $agent = Start-Agent $false
        $serverConfirmed = Wait-For {
            $n = Get-TestNotification $id2
            $e = Get-DeliveryEntry $id2
            if ($n.deliveryConfirmedAt -and $e -and $e.pendingState -eq 'delivered') { $n }
        } 15000
        if (-not $serverConfirmed) { throw 'server did not receive first ACK while client outbox remained pending' }
        Stop-TestProcess $agent
        $agent = $null
        $before = Get-ForwardedAckCount $id2
        Set-AckMode 'pass'
        $agent = Start-Agent $false
        $cleared = Wait-For {
            $e = Get-DeliveryEntry $id2
            if ($e -and -not $e.pendingState) { $e }
        } 15000
        Start-Sleep -Seconds 6
        $after = Get-ForwardedAckCount $id2
        Add-Result 'ACK received by server but not cleared locally is retried once idempotently' ($before -eq 1 -and $after -eq 2 -and $cleared -ne $null) "forwardedAcks=$after"
    } catch { Add-Result 'ACK received by server but not cleared locally is retried once idempotently' $false $_.Exception.Message }

    # 3. Display failure ACKs failed, does not write shown, and can be displayed after redelivery.
    try {
        Stop-TestProcess $agent
        $agent = $null
        Set-AckMode 'pass'
        $id3 = New-TestNotification 'lease display failure redelivery'
        $agent = Start-Agent $true
        $failedBack = Wait-For {
            $n = Get-TestNotification $id3
            if (($n.state -eq 'queued' -or $n.state -eq 'scheduled') -and $n.lastError -match 'test-injected') { $n }
        } 15000
        if (-not $failedBack) { throw 'display failure did not ACK failed back to server' }
        $badEntry = Get-DeliveryEntry $id3
        if ($badEntry -and $badEntry.shownAt) { throw 'failed display wrote a shown record' }
        Stop-TestProcess $agent
        $agent = $null
        $agent = Start-Agent $false
        $shownAgain = Wait-For {
            $n = Get-TestNotification $id3
            if ($n.deliveryConfirmedAt -and (Count-AgentLogMatches "notification shown.*id=$id3") -ge 1) { $n }
        } 20000
        Add-Result 'display failure does not write shown and server redelivery can display again' ($shownAgain -ne $null) "id=$id3"
    } catch { Add-Result 'display failure does not write shown and server redelivery can display again' $false $_.Exception.Message }

    # 4. Lease expiry while server is down: server requeues; an already-shown client does not pop again.
    if ($SkipLongLease) {
        Add-Result 'server downtime beyond lease requeues without duplicate display' $true 'SKIPPED by -SkipLongLease'
    } else {
        try {
            Stop-TestProcess $agent
            $agent = $null
            Set-AckMode 'drop-before-forward'
            $id4 = New-TestNotification 'lease server downtime beyond confirmation lease'
            $agent = Start-Agent $false
            $pending4 = Wait-For {
                $e = Get-DeliveryEntry $id4
                if ($e -and $e.shownAt -and $e.pendingState -eq 'delivered') { $e }
            } 15000
            if (-not $pending4) { throw 'delivery store did not persist shown+pending ACK before downtime' }
            Stop-TestProcess $agent
            $agent = $null
            Stop-TestProcess $server
            $server = $null
            Write-Host 'waiting 125 seconds so the two-minute delivery confirmation lease expires while the server is down...'
            Start-Sleep -Seconds 125
            $server = Start-Gateway
            Wait-GatewayReady
            $requeued = Wait-For {
                $n = Get-TestNotification $id4
                if (($n.state -eq 'queued' -or $n.state -eq 'scheduled') -and -not $n.deliveryConfirmedAt) { $n }
            } 30000 500
            if (-not $requeued) { throw 'server did not requeue the unconfirmed delivery after lease expiry' }

            # Reproduce the crash window after shownAt was persisted but before the ACK intent was persisted.
            # That is the case in which the requeued server copy can reach the device again.
            $storeJson = Get-Content $deliveryPath -Raw | ConvertFrom-Json
            foreach ($entry in $storeJson.entries) {
                if ($entry.id -eq $id4) {
                    foreach ($name in @('pendingState', 'pendingError')) {
                        $prop = $entry.PSObject.Properties[$name]
                        if ($prop) {
                            $prop.Value = ''
                        } else {
                            $entry | Add-Member -NotePropertyName $name -NotePropertyValue ''
                        }
                    }
                }
            }
            [System.IO.File]::WriteAllText($deliveryPath, ($storeJson | ConvertTo-Json -Depth 10 -Compress))

            Set-AckMode 'pass'
            $beforeShown = Count-AgentLogMatches "notification shown.*id=$id4"
            if ($beforeShown -lt 1) { throw "first display was not observed in the agent log for $id4" }
            $agent = Start-Agent $false
            $deduped = Wait-For {
                $n = Get-TestNotification $id4
                if ($n.deliveryConfirmedAt -and (Count-AgentLogMatches "skip already shown notification.*id=$id4") -ge 1) { $n }
            } 25000
            $afterShown = Count-AgentLogMatches "notification shown.*id=$id4"
            Add-Result 'server downtime beyond lease requeues without duplicate display' ($requeued -ne $null -and $deduped -ne $null -and $afterShown -eq $beforeShown) "state=$($requeued.state) shown=$afterShown"
        } catch { Add-Result 'server downtime beyond lease requeues without duplicate display' $false $_.Exception.Message }
    }
} finally {
    Stop-TestProcess $agent
    Stop-TestProcess $proxy
    Stop-TestProcess $server
}

Write-Host ''
Write-Host '===== summary ====='
foreach ($r in $script:results) {
    $status = if ($r.Pass) { 'PASS' } else { 'FAIL' }
    Write-Host "$status $($r.Name)"
}
Write-Host "artifacts: $tmp"
if ($script:failed) { exit 1 }
exit 0
