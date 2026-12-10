# End-to-end time/timezone verification with a real attention-gateway server.
# Verifies RFC3339 offset inputs are normalized to UTC responses, day/month
# boundary instants survive the API round trip, and the real Windows/Android
# client protocol types parse those server times back to the correct local instant.
# The Android check runs when Java 17 is available; otherwise it is an explicit SKIP.

param(
    [string]$ServerExe = ""
)

$ErrorActionPreference = 'Stop'
$script:failed = $false
$script:results = New-Object System.Collections.Generic.List[object]

function Add-Result([string]$Name, [bool]$Pass, [string]$Detail = '') {
    $script:results.Add([pscustomobject]@{ Name = $Name; Pass = $Pass; Detail = $Detail })
    $status = if ($Pass) { 'PASS' } else { 'FAIL'; $script:failed = $true }
    if ($Detail) { Write-Host "$status $Name - $Detail" } else { Write-Host "$status $Name" }
}

function Add-Skip([string]$Name, [string]$Detail = '') {
    $script:results.Add([pscustomobject]@{ Name = $Name; Pass = $true; Skipped = $true; Detail = $Detail })
    if ($Detail) { Write-Host "SKIP $Name - $Detail" } else { Write-Host "SKIP $Name" }
}

function Get-FreePort {
    $listener = New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback, 0)
    $listener.Start()
    try { return $listener.LocalEndpoint.Port } finally { $listener.Stop() }
}

function Invoke-GoBuild([string]$WorkDir, [string]$Package, [string]$Out) {
    $go = Get-Command go -ErrorAction SilentlyContinue
    if (-not $go) { throw 'Go toolchain is required; pass -ServerExe instead' }
    Push-Location $WorkDir
    try {
        & $go.Source build -o $Out $Package
        if ($LASTEXITCODE -ne 0) { throw "go build $Package failed" }
    } finally { Pop-Location }
}

function Stop-TestProcess($Proc) {
    if ($Proc -and -not $Proc.HasExited) {
        Stop-Process -Id $Proc.Id -Force -ErrorAction SilentlyContinue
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

function Start-Gateway([string]$Exe, [int]$Port, [string]$DbPath, [string]$Token, [string]$Tz, [string]$LogPath, [string]$WorkDir) {
    $old = @{}
    foreach ($name in 'AGW_ADDR','AGW_DB','AGW_TOKEN','AGW_TZ') { $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    [Environment]::SetEnvironmentVariable('AGW_ADDR', "127.0.0.1:$Port", 'Process')
    [Environment]::SetEnvironmentVariable('AGW_DB', $DbPath, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TOKEN', $Token, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TZ', $Tz, 'Process')
    try {
        return Start-Process -FilePath $Exe -WorkingDirectory $WorkDir -RedirectStandardError $LogPath -PassThru
    } finally {
        foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

function Wait-GatewayReady([string]$Base, [string]$Token) {
    $deadline = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $deadline) {
        try {
            Invoke-Api $Base $Token GET '/api/v1/status' | Out-Null
            return
        } catch { Start-Sleep -Milliseconds 200 }
    }
    throw "server did not become ready at $Base"
}

function Assert-UtcWireTime($Wire, [DateTimeOffset]$Expected, [string]$Label) {
    if (-not ($Wire -is [string]) -or -not $Wire.EndsWith('Z')) {
        throw "$Label is not RFC3339 UTC: $Wire"
    }
    $actual = [DateTimeOffset]::Parse($Wire, [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::AssumeUniversal)
    if ($actual.UtcTicks -ne $Expected.UtcTicks) {
        throw "$Label instant mismatch: actual=$($actual.UtcDateTime.ToString('o')) expected=$($Expected.UtcDateTime.ToString('o'))"
    }
}

function Invoke-WindowsProtocolTimeCheck([string]$Root, [string]$ResponsePath, [string]$ExpectedUtc, [string]$ExpectedShanghaiLocal) {
    $clientRoot = Join-Path $Root 'clients\windows'
    $name = '.timecheck-' + [guid]::NewGuid().ToString('N')
    $dir = Join-Path $clientRoot $name
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $source = @'
package main

import (
    "encoding/json"
    "fmt"
    "os"
    "time"

    "github.com/attention-gateway/client-windows/internal/protocol"
)

func main() {
    raw, err := os.ReadFile(os.Args[1])
    if err != nil { panic(err) }
    var response struct {
        Notification protocol.Notification `json:"notification"`
    }
    if err := json.Unmarshal(raw, &response); err != nil { panic(err) }
    n := response.Notification
    if n.ExpiresAt == nil {
        fmt.Fprintln(os.Stderr, "expiresAt did not decode")
        os.Exit(1)
    }
    want, err := time.Parse(time.RFC3339, os.Args[2])
    if err != nil { panic(err) }
    if !n.ExpiresAt.Equal(want) {
        fmt.Fprintf(os.Stderr, "expiresAt instant mismatch: got %s want %s\n", n.ExpiresAt.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
        os.Exit(1)
    }
    shanghai, err := time.LoadLocation("Asia/Shanghai")
    if err != nil { panic(err) }
    if got := n.ExpiresAt.In(shanghai).Format("2006-01-02 15:04:05"); got != os.Args[3] {
        fmt.Fprintf(os.Stderr, "Asia/Shanghai local time mismatch: got %q want %q\n", got, os.Args[3])
        os.Exit(1)
    }
    if n.CreatedAt.IsZero() {
        fmt.Fprintln(os.Stderr, "createdAt did not decode")
        os.Exit(1)
    }
}
'@
    [System.IO.File]::WriteAllText((Join-Path $dir 'main.go'), $source)
    $go = Get-Command go -ErrorAction SilentlyContinue
    if (-not $go) { throw 'Go toolchain is required for Windows protocol verification' }
    Push-Location $clientRoot
    try {
        & $go.Source run "./$name" $ResponsePath $ExpectedUtc $ExpectedShanghaiLocal
        if ($LASTEXITCODE -ne 0) { throw 'Windows protocol time check failed' }
    } finally {
        Pop-Location
        Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
    }
}

function Invoke-AndroidProtocolTimeCheck([string]$Root, [string]$ResponsePath, [long]$ExpectedExpiresMillis, [string]$ExpectedShanghaiLocal) {
    $androidRoot = Join-Path $Root 'clients\android'
    $gradle = Join-Path $androidRoot 'gradlew.bat'
    if (-not (Test-Path $gradle)) { throw 'Android gradlew.bat not found' }

    $old = @{}
    foreach ($name in 'AGW_TIME_FIXTURE','AGW_TIME_EXPECT_EXPIRES_MS','AGW_TIME_EXPECT_LOCAL') {
        $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
    }
    [Environment]::SetEnvironmentVariable('AGW_TIME_FIXTURE', $ResponsePath, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TIME_EXPECT_EXPIRES_MS', [string]$ExpectedExpiresMillis, 'Process')
    [Environment]::SetEnvironmentVariable('AGW_TIME_EXPECT_LOCAL', $ExpectedShanghaiLocal, 'Process')
    Push-Location $androidRoot
    try {
        & $gradle --no-daemon :core:test --tests 'com.attentiongateway.core.api.ProtocolTest'
        if ($LASTEXITCODE -ne 0) { throw 'Android protocol time check failed' }
    } finally {
        Pop-Location
        foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$tmp = Join-Path $env:TEMP ('agw-time-e2e-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
if (-not $ServerExe) {
    $ServerExe = Join-Path $tmp 'agw-server.exe'
    Invoke-GoBuild (Join-Path $root 'server') './cmd/agw' $ServerExe
}
$ServerExe = (Resolve-Path $ServerExe).Path
$token = 'time-e2e-device-token'

# Asia/Shanghai has no DST for the dates under test; use its fixed current offset
# because Windows exposes the zone as "China Standard Time", not the IANA name.
$offset = [TimeSpan]::FromHours(8)
$nowShanghai = [DateTimeOffset]::UtcNow.ToOffset($offset)
$midnight = New-Object DateTimeOffset($nowShanghai.Year, $nowShanghai.Month, $nowShanghai.Day, 0, 0, 0, $offset)
$dayBoundary = $midnight.AddDays(1).AddSeconds(-1)
$monthStart = New-Object DateTimeOffset($nowShanghai.Year, $nowShanghai.Month, 1, 0, 0, 0, $offset)
$monthBoundary = $monthStart.AddMonths(1).AddSeconds(-1)
$invariant = [Globalization.CultureInfo]::InvariantCulture
$dayInput = $dayBoundary.ToString("yyyy-MM-dd'T'HH:mm:sszzz", $invariant)
$monthInput = $monthBoundary.ToString("yyyy-MM-dd'T'HH:mm:sszzz", $invariant)
$monthExpectedUtc = $monthBoundary.UtcDateTime.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", $invariant)
$monthExpectedLocal = $monthBoundary.ToString('yyyy-MM-dd HH:mm:ss', $invariant)
$monthExpectedMillis = [long](($monthBoundary.UtcTicks - 621355968000000000) / 10000)

$observed = @{}
$firstNotificationJson = Join-Path $tmp 'notification-response.json'
$firstNotificationRawJson = Join-Path $tmp 'android-notification-response.json'

try {
    foreach ($tz in @('Asia/Shanghai', 'UTC')) {
        $server = $null
        try {
            $port = Get-FreePort
            $base = "http://127.0.0.1:$port"
            $db = Join-Path $tmp ("agw-" + $tz.Replace('/', '-') + '.db')
            $log = Join-Path $tmp ("server-" + $tz.Replace('/', '-') + '.log')
            $server = Start-Gateway $ServerExe $port $db $token $tz $log $tmp
            Wait-GatewayReady $base $token

            $created = Invoke-Api $base $token POST '/api/v1/notifications' @{
                sourceAgent = 'time-e2e'
                title = "time boundary $tz"
                body = 'timezone end-to-end verification'
                priority = 'normal'
                deliveryPolicy = 'immediate'
                deliverAfter = $dayInput
                expiresAt = $monthInput
            }
            $id = $created.notification.id
            $notification = (Invoke-Api $base $token GET "/api/v1/notifications/$id").notification
            Assert-UtcWireTime $notification.deliverAfter $dayBoundary 'notification.deliverAfter'
            Assert-UtcWireTime $notification.expiresAt $monthBoundary 'notification.expiresAt'
            if (-not ([string]$notification.createdAt).EndsWith('Z')) { throw 'notification.createdAt is not UTC' }

            Invoke-Api $base $token POST '/api/v1/state' @{
                state = 'working'
                interruptibility = 0.8
                note = "time boundary $tz"
                until = $dayInput
            } | Out-Null
            $state = Invoke-Api $base $token GET '/api/v1/state'
            Assert-UtcWireTime $state.explicitState.until $dayBoundary 'state.explicitState.until'
            $status = Invoke-Api $base $token GET '/api/v1/status'
            Assert-UtcWireTime $status.validUntil $dayBoundary 'status.validUntil'
            Assert-UtcWireTime $status.estimatedFreeAt $dayBoundary 'status.estimatedFreeAt'

            $observed[$tz] = @{
                deliverAfter = [string]$notification.deliverAfter
                expiresAt = [string]$notification.expiresAt
                stateUntil = [string]$state.explicitState.until
                validUntil = [string]$status.validUntil
                estimatedFreeAt = [string]$status.estimatedFreeAt
            }
            if ($tz -eq 'Asia/Shanghai') {
                [System.IO.File]::WriteAllText($firstNotificationJson, (@{ notification = $notification } | ConvertTo-Json -Depth 10 -Compress))
                [System.IO.File]::WriteAllText($firstNotificationRawJson, ($notification | ConvertTo-Json -Depth 10 -Compress))
            }
            Add-Result "server AGW_TZ=$tz normalizes day/month boundaries to UTC" $true "day=$dayInput month=$monthInput"
        } catch {
            Add-Result "server AGW_TZ=$tz normalizes day/month boundaries to UTC" $false $_.Exception.Message
        } finally {
            Stop-TestProcess $server
        }
    }

    try {
        if (-not $observed['Asia/Shanghai'] -or -not $observed['UTC']) { throw 'missing observations for one AGW_TZ mode' }
        foreach ($field in 'deliverAfter','expiresAt','stateUntil','validUntil','estimatedFreeAt') {
            if ($observed['Asia/Shanghai'][$field] -ne $observed['UTC'][$field]) {
                throw "$field differs by AGW_TZ: $($observed['Asia/Shanghai'][$field]) vs $($observed['UTC'][$field])"
            }
        }
        Add-Result 'AGW_TZ Asia/Shanghai and UTC produce identical UTC wire times' $true
    } catch { Add-Result 'AGW_TZ Asia/Shanghai and UTC produce identical UTC wire times' $false $_.Exception.Message }

    try {
        if (-not (Test-Path $firstNotificationJson)) { throw 'no server notification response captured' }
        Invoke-WindowsProtocolTimeCheck $root $firstNotificationJson $monthExpectedUtc $monthExpectedLocal
        Add-Result 'real Windows client protocol type parses server UTC boundary back to Asia/Shanghai local time' $true "local=$monthExpectedLocal utc=$monthExpectedUtc"
    } catch { Add-Result 'real Windows client protocol type parses server UTC boundary back to Asia/Shanghai local time' $false $_.Exception.Message }

    $androidCheck = 'real Android core protocol model parses live server UTC boundary back to Asia/Shanghai local time'
    try {
        $javaHome = [Environment]::GetEnvironmentVariable('JAVA_HOME', 'Process')
        $hasJava = (Get-Command java -ErrorAction SilentlyContinue) -or ($javaHome -and (Test-Path (Join-Path $javaHome 'bin\java.exe')))
        if (-not $hasJava) {
            Add-Skip $androidCheck 'Java 17 not available; fixed Android boundary tests still run in CI'
        } else {
            if (-not (Test-Path $firstNotificationRawJson)) { throw 'no raw server notification response captured' }
            Invoke-AndroidProtocolTimeCheck $root $firstNotificationRawJson $monthExpectedMillis $monthExpectedLocal
            Add-Result $androidCheck $true "local=$monthExpectedLocal epochMillis=$monthExpectedMillis"
        }
    } catch { Add-Result $androidCheck $false $_.Exception.Message }
} finally {
    Write-Host ''
    Write-Host '===== summary ====='
    foreach ($r in $script:results) {
        if ($r.PSObject.Properties['Skipped'] -and $r.Skipped) { Write-Host "SKIP $($r.Name)" }
        elseif ($r.Pass) { Write-Host "PASS $($r.Name)" } else { Write-Host "FAIL $($r.Name)" }
    }
    Write-Host "artifacts: $tmp"
}

if ($script:failed) { exit 1 }
Write-Host 'time end-to-end verification PASS'
