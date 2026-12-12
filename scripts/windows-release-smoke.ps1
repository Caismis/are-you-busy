param(
    [string]$ZipPath = "",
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
        [void](Wait-For { if ($Process.HasExited) { $true } else { $false } } 3000 100)
    }
}

$root = Resolve-Path (Join-Path $PSScriptRoot '..')
if (-not $ZipPath) {
    $zips = @(Get-ChildItem (Join-Path $root 'artifacts\windows-release') -Filter 'agw-agent-windows-*.zip' -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending)
    if ($zips.Count -eq 0) { throw 'no release zip found; run scripts/build-windows-release.ps1 first or pass -ZipPath' }
    $ZipPath = $zips[0].FullName
}
$ZipPath = (Resolve-Path $ZipPath).Path
$serverExe = Resolve-RequiredExe $ServerExe @(
    (Join-Path $root 'server\dist\agw-windows-amd64.exe'),
    (Join-Path $root 'server\dist\agw.exe')
) 'server executable'

$tmp = Join-Path $env:TEMP ('agw-release-smoke-' + [guid]::NewGuid().ToString('N'))
$extract = Join-Path $tmp 'extract'
New-Item -ItemType Directory -Force -Path $extract | Out-Null
$server = $null
$agent = $null
$configDir = Join-Path $env:APPDATA 'attention-gateway'
$configFile = Join-Path $configDir 'config.json'
$backupConfig = Join-Path $tmp 'config.backup.json'
$hadConfig = Test-Path $configFile
$binDir = Join-Path $configDir 'bin'
$installedExe = Join-Path $binDir 'agw-agent.exe'
$backupExe = Join-Path $tmp 'agw-agent.backup.exe'
$hadExe = Test-Path $installedExe
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$runName = 'AttentionGatewayAgent'
$oldStartup = $null
$hadStartup = $false
try {
    $prop = Get-ItemProperty -Path $runKey -Name $runName -ErrorAction SilentlyContinue
    if ($prop -ne $null) { $oldStartup = $prop.$runName; $hadStartup = $true }
} catch {}

try {
    Write-Host "Using zip: $ZipPath"
    Write-Host "Using server: $serverExe"
    Expand-Archive -Path $ZipPath -DestinationPath $extract -Force

    foreach ($name in @('agw-agent-windows-amd64.exe', 'agw-agent-windows-arm64.exe', 'README.txt', 'INSTALL.md', 'install.ps1', 'uninstall.ps1')) {
        Add-Result "zip contains $name" (Test-Path (Join-Path $extract $name))
    }
    $readme = Get-Content (Join-Path $extract 'README.txt') -Raw
    Add-Result 'README honestly documents unsigned SmartScreen warning' ($readme.Contains('not code-signed') -and $readme.Contains('SmartScreen'))
    Add-Result 'README documents tray status usage' ($readme.Contains('Tray status') -and $readme.Contains('solid circle') -and $readme.Contains('triangle'))
    Add-Result 'README documents upgrade and complete uninstall' ($readme.Contains('uninstall.ps1 -RemoveData') -and $readme.Contains('INSTALL.md'))
    $installGuide = Get-Content (Join-Path $extract 'INSTALL.md') -Raw
    Add-Result 'INSTALL guide covers SmartScreen, startup, upgrade, and complete uninstall' ($installGuide.Contains('SmartScreen') -and $installGuide.Contains('-Startup') -and $installGuide.Contains('uninstall.ps1 -RemoveData') -and $installGuide.Contains('Complete uninstall') -and $installGuide.Contains('tray icon'))

    # The uninstaller targets paths derived from APPDATA/LOCALAPPDATA. Run it against
    # an isolated fake profile so the real machine's data is never deleted; the startup
    # value itself is backed up/restored because registry keys cannot be namespaced.
    $fakeRoot = Join-Path $tmp 'fake-profile'
    $fakeRoaming = Join-Path $fakeRoot 'Roaming'
    $fakeLocal = Join-Path $fakeRoot 'Local'
    $fakeBin = Join-Path $fakeRoaming 'attention-gateway\bin'
    New-Item -ItemType Directory -Force -Path $fakeBin | Out-Null
    New-Item -ItemType Directory -Force -Path (Join-Path $fakeLocal 'attention-gateway') | Out-Null
    Copy-Item (Join-Path $extract 'uninstall.ps1') (Join-Path $fakeBin 'uninstall.ps1') -Force
    Set-Content (Join-Path $fakeBin 'agw-agent.exe') 'dummy' -Encoding ASCII
    Set-Content (Join-Path $fakeRoaming 'attention-gateway\config.json') '{}' -Encoding ASCII
    Set-Content (Join-Path $fakeLocal 'attention-gateway\signals.jsonl') 'x' -Encoding ASCII
    Set-ItemProperty -Path $runKey -Name $runName -Value '"C:\fake\agw-agent.exe"'
    $uninstallWrapper = Join-Path $tmp 'run-isolated-uninstall.ps1'
    $wrapperBody = @(
        ('$env:APPDATA = ' + "'" + $fakeRoaming + "'"),
        ('$env:LOCALAPPDATA = ' + "'" + $fakeLocal + "'"),
        ('& ' + "'" + (Join-Path $fakeBin 'uninstall.ps1') + "'" + ' -RemoveData')
    ) -join "`r`n"
    Set-Content $uninstallWrapper $wrapperBody -Encoding ASCII
    $uninstallProc = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $uninstallWrapper) -Wait -PassThru -WindowStyle Hidden
    $startupAfterIsolated = Get-ItemProperty -Path $runKey -Name $runName -ErrorAction SilentlyContinue
    $isolatedUninstallOK = ($uninstallProc.ExitCode -eq 0) -and
        (-not (Test-Path $fakeBin)) -and
        (-not (Test-Path (Join-Path $fakeRoaming 'attention-gateway'))) -and
        (-not (Test-Path (Join-Path $fakeLocal 'attention-gateway'))) -and
        ($startupAfterIsolated -eq $null)
    Add-Result 'uninstall.ps1 -RemoveData removes program, data, and startup in an isolated profile' $isolatedUninstallOK
    if ($hadStartup) {
        Set-ItemProperty -Path $runKey -Name $runName -Value $oldStartup
    } else {
        Remove-ItemProperty -Path $runKey -Name $runName -ErrorAction SilentlyContinue
    }

    if ($hadExe) { Copy-Item $installedExe $backupExe -Force }
    $installScript = Join-Path $extract 'install.ps1'
    $installOut = Join-Path $tmp 'install-output.txt'
    $installProc = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $installScript, '-Startup') -Wait -PassThru -WindowStyle Hidden -RedirectStandardOutput $installOut -RedirectStandardError (Join-Path $tmp 'install-error.txt')
    Add-Result 'install.ps1 exits successfully' ($installProc.ExitCode -eq 0) ($(Get-Content $installOut -Raw -ErrorAction SilentlyContinue))
    Add-Result 'install.ps1 installs agw-agent.exe under the user config directory' (Test-Path $installedExe) $installedExe
    Add-Result 'install.ps1 copies the end-user guide and uninstaller beside the exe' ((Test-Path (Join-Path $binDir 'INSTALL.md')) -and (Test-Path (Join-Path $binDir 'uninstall.ps1')))
    $startupValue = (Get-ItemProperty -Path $runKey -Name $runName -ErrorAction SilentlyContinue).$runName
    Add-Result 'install.ps1 -Startup writes the per-user logon entry' ($startupValue -ne $null -and $startupValue.Contains($installedExe)) $startupValue

    $port = Get-FreePort
    $token = 'release-smoke-device-token'
    $deviceID = 'release-smoke-windows'
    $dbPath = Join-Path $tmp 'server.db'
    $server = Start-AgwServer $serverExe $dbPath $port $token
    $healthy = Wait-For {
        try {
            $r = Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$port/healthz" -TimeoutSec 1
            if ($r.StatusCode -eq 200) { $true } else { $null }
        } catch { $null }
    } 8000
    Add-Result 'real server starts' ($healthy -eq $true)

    if ($hadConfig) {
        Copy-Item $configFile $backupConfig -Force
        Remove-Item $configFile -Force
    }
    New-Item -ItemType Directory -Force -Path $configDir | Out-Null
    $spoolPath = Join-Path $tmp 'spool.jsonl'
    $logPath = Join-Path $tmp 'agent.log'
    $cfg = @{
        version = 1
        serverUrl = "http://127.0.0.1:$port"
        token = $token
        deviceId = $deviceID
        spoolPath = $spoolPath
        pollIntervalSeconds = 1
        httpTimeoutSeconds = 2
        logLevel = 'info'
        logFile = $logPath
    }
    [System.IO.File]::WriteAllText($configFile, ($cfg | ConvertTo-Json -Compress), [System.Text.Encoding]::ASCII)
    Add-Result 'clean extracted install is configured without compiling anything' (Test-Path $configFile) $configFile

    $agent = Start-Process -FilePath $installedExe -PassThru -WindowStyle Hidden
    $headers = @{ Authorization = "Bearer $token" }
    $seen = Wait-For {
        try {
            $st = Invoke-RestMethod -Method Get -Uri "http://127.0.0.1:$port/api/v1/status" -Headers $headers -TimeoutSec 2
            if ($st.deviceCount -ge 1) { $true } else { $null }
        } catch { $null }
    } 25000
    Add-Result 'installed agent connects and reports signals to the real server' ($seen -eq $true)

    $created = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:$port/api/v1/notifications" -Headers $headers -ContentType 'application/json' -Body (@{
        sourceAgent = 'release-smoke'
        title = 'release zip smoke test'
        body = 'notification from the clean extracted zip validation'
        priority = 'urgent'
        deliveryPolicy = 'immediate'
        targetDevice = $deviceID
    } | ConvertTo-Json -Compress) -TimeoutSec 10
    $notificationID = $created.notification.id
    Add-Result 'test notification is created' (-not [string]::IsNullOrEmpty($notificationID)) $notificationID

    $deliveryPath = Join-Path $tmp 'delivered-notifications.json'
    $localShown = Wait-For {
        if (Test-Path $deliveryPath) {
            try {
                $entries = @((Get-Content $deliveryPath -Raw | ConvertFrom-Json).entries)
                $entry = @($entries | Where-Object { $_.id -eq $notificationID -and $_.shownAt }) | Select-Object -First 1
                if ($entry) { $entry } else { $null }
            } catch { $null }
        }
    } 30000
    Add-Result 'installed agent shows the notification locally' ($localShown -ne $null)

    $confirmed = Wait-For {
        try {
            $n = (Invoke-RestMethod -Method Get -Uri "http://127.0.0.1:$port/api/v1/notifications/$notificationID" -Headers $headers -TimeoutSec 2).notification
            if ($n.state -eq 'delivered' -and $n.deliveryConfirmedAt) { $n } else { $null }
        } catch { $null }
    } 15000
    Add-Result 'server records confirmed delivery from the installed agent' ($confirmed -ne $null) ($(if ($confirmed) { "state=$($confirmed.state) confirmedAt=$($confirmed.deliveryConfirmedAt)" } else { 'not confirmed' }))

    # Upgrade path: running install.ps1 again while the agent is active must stop that
    # exact installed process and still overwrite the exe successfully.
    $upgradeOut = Join-Path $tmp 'upgrade-output.txt'
    $upgradeProc = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $installScript, '-Startup') -Wait -PassThru -WindowStyle Hidden -RedirectStandardOutput $upgradeOut -RedirectStandardError (Join-Path $tmp 'upgrade-error.txt')
    $upgradeStopped = Wait-For { if ($agent.HasExited) { $true } else { $false } } 5000 100
    Add-Result 'install.ps1 can upgrade over the running installed agent' (($upgradeProc.ExitCode -eq 0) -and ($upgradeStopped -eq $true) -and (Test-Path $installedExe)) ($(Get-Content $upgradeOut -Raw -ErrorAction SilentlyContinue))
} catch {
    Add-Result 'script execution completed' $false $_.Exception.Message
} finally {
    Stop-IfRunning $agent
    Stop-IfRunning $server
    if ($hadConfig) {
        New-Item -ItemType Directory -Force -Path $configDir | Out-Null
        Copy-Item $backupConfig $configFile -Force -ErrorAction SilentlyContinue
    } elseif (Test-Path $configFile) {
        Remove-Item $configFile -Force -ErrorAction SilentlyContinue
    }
    if ($hadExe) {
        Copy-Item $backupExe $installedExe -Force -ErrorAction SilentlyContinue
    } elseif (Test-Path $installedExe) {
        Remove-Item $installedExe -Force -ErrorAction SilentlyContinue
    }
    if ($hadStartup) {
        Set-ItemProperty -Path $runKey -Name $runName -Value $oldStartup
    } else {
        Remove-ItemProperty -Path $runKey -Name $runName -ErrorAction SilentlyContinue
    }
}

Write-Host ''
foreach ($r in $script:results) {
    $status = if ($r.Pass) { 'PASS' } else { 'FAIL' }
    Write-Host "$status $($r.Name)"
}
Write-Host "scratch directory kept for evidence: $tmp"
if ($script:failed) { exit 1 }
exit 0
