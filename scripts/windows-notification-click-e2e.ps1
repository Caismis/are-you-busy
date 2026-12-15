# Windows notification click end-to-end verification.
#
# REQUIRES AN INTERACTIVE DESKTOP SESSION, for two independent reasons:
#   1. The notification area only exists inside an interactive Explorer shell;
#   2. this script performs a REAL mouse click on the actual toast window
#      region. There is no honest way to do that in a headless CI session.
#
# What it proves on a real interactive desktop:
#   NEGATIVE CONTROL — a notification that is shown but NOT clicked stays in
#     server state 'delivered' (never becomes 'read' by itself). This runs
#     first and proves the test can tell clicked and unclicked apart; without
#     it, a positive result could come from a bug that marks everything read.
#   POSITIVE — after a real mouse click on the toast, the SERVER-side state
#     becomes 'read'. The assertion reads GET /api/v1/notifications/{id}, not
#     any client-local state. The chain this validates is the full user path:
#     toast rendered by Windows -> real click -> Windows dispatches
#     NIN_BALLOONUSERCLICK to the tray icon callback -> MyGo OnClick -> worker
#     ack -> server 'read'.
#
# What it does NOT prove:
#   - Exact visual rendering of the toast (layout, truncation, icon). The
#     click targets the bottom-right toast region computed from the primary
#     screen size; at very different DPI scaling the hit position may vary,
#     which fails honestly (state never becomes read) rather than passing fake.
#   - Behavior when Focus Assist / notification policies suppress the toast:
#     then nothing renders, the click hits plain desktop, and the positive
#     phase fails honestly. The script never reports PASS for a click it
#     cannot confirm through the server.

param(
    [switch]$SkipBuild,
    [int]$Port = 0
)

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

function Stop-AgentGracefully($Process, [string]$Exe) {
    if ($Process -ne $null -and -not $Process.HasExited) {
        # Graceful first: -quit lets the UI thread destroy the tray icon.
        # A force kill cannot run that cleanup and would leave a dead icon
        # in the notification area after every test run.
        & $Exe -quit 1>$null 2>$null
        [void](Wait-For { if ($Process.HasExited) { $true } else { $null } } 5000 150)
    }
    if ($Process -ne $null -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        [void](Wait-For { if ($Process.HasExited) { $true } else { $null } } 3000 100)
    }
}

function Stop-IfRunning($Process) {
    if ($Process -ne $null -and -not $Process.HasExited) {
        Stop-Process -Id $Process.Id -Force -ErrorAction SilentlyContinue
        [void](Wait-For { if ($Process.HasExited) { $true } else { $null } } 3000 100)
    }
}

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public class ToastMouse {
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint f, uint dx, uint dy, uint d, IntPtr e);
  public static void Click(int x, int y) {
    SetCursorPos(x, y);
    mouse_event(0x0002, 0, 0, 0, IntPtr.Zero);
    mouse_event(0x0004, 0, 0, 0, IntPtr.Zero);
  }
}
'@
Add-Type -AssemblyName System.Windows.Forms,System.Drawing

function Capture-ToastRegion([string]$Path) {
    # The toast occupies the bottom-right corner above the taskbar. Capture that
    # region only: the taskbar clock (inside the taskbar) is excluded, so a
    # quiet desktop produces a near-zero baseline diff.
    $bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    $w = 480; $h = 230
    $x = $bounds.Width - $w - 10
    $y = $bounds.Height - $h - 45
    $bmp = New-Object System.Drawing.Bitmap $w, $h
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.CopyFromScreen($x, $y, 0, 0, (New-Object System.Drawing.Size $w, $h))
    $bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose(); $bmp.Dispose()
}

function Measure-RegionDiff([string]$A, [string]$B) {
    # Fraction of sampled pixels whose channels differ by more than 32.
    $ba = [System.Drawing.Bitmap]::FromFile($A)
    $bb = [System.Drawing.Bitmap]::FromFile($B)
    $w = [Math]::Min($ba.Width, $bb.Width)
    $h = [Math]::Min($ba.Height, $bb.Height)
    $changed = 0; $total = 0
    for ($y = 0; $y -lt $h; $y += 3) {
        for ($x = 0; $x -lt $w; $x += 3) {
            $pa = $ba.GetPixel($x, $y); $pb = $bb.GetPixel($x, $y)
            $total++
            if ([Math]::Abs($pa.R - $pb.R) -gt 32 -or [Math]::Abs($pa.G - $pb.G) -gt 32 -or [Math]::Abs($pa.B - $pb.B) -gt 32) { $changed++ }
        }
    }
    $ba.Dispose(); $bb.Dispose()
    if ($total -eq 0) { return 0 }
    return [math]::Round($changed / $total, 4)
}

function Measure-ToastDarkness([string]$Path) {
    # Fraction of pixels that are dark on all channels. The balloon renders as
    # a large dark card: empirical separation on this system is ~0.37 with a
    # toast present vs ~0.0007 on a quiet desktop (white background + blue
    # taskbar; the taskbar blue has B>80 and is not counted). Content-based, so
    # unlike a diff it does not depend on a possibly contaminated reference
    # capture.
    $b = [System.Drawing.Bitmap]::FromFile($Path)
    $dark = 0; $total = 0
    for ($y = 0; $y -lt $b.Height; $y += 2) {
        for ($x = 0; $x -lt $b.Width; $x += 2) {
            $px = $b.GetPixel($x, $y); $total++
            if ($px.R -lt 80 -and $px.G -lt 80 -and $px.B -lt 80) { $dark++ }
        }
    }
    $b.Dispose()
    if ($total -eq 0) { return 0 }
    return [math]::Round($dark / $total, 4)
}


$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$serverExe = Join-Path $root 'server\dist\agw-windows-amd64.exe'
$agentExe = Join-Path $root 'clients\windows\dist\agw-agent-windows-amd64.exe'

if (-not $SkipBuild) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw 'go is not on PATH; build the binaries first or pass -SkipBuild with existing dist binaries'
    }
    Write-Host 'building server and agent...'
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
    Push-Location (Join-Path $root 'clients\windows')
    try {
        $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
        go build -o dist\agw-agent-windows-amd64.exe .\cmd\agw-agent
        if ($LASTEXITCODE -ne 0) { throw 'agent build failed' }
    } finally {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
        Pop-Location
    }
}
if (-not (Test-Path $serverExe)) { throw "server exe not found: $serverExe" }
if (-not (Test-Path $agentExe)) { throw "agent exe not found: $agentExe" }

if ($Port -eq 0) { $Port = Get-FreeTcpPort }
$token = 'click-e2e-token'
$deviceID = 'click-e2e-device'
$work = Join-Path $env:TEMP ('agw-click-e2e-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $work | Out-Null
$deliveryPath = Join-Path $work 'delivered-notifications.json'
$headers = @{ Authorization = "Bearer $token" }

function Post-TestNotification([string]$Title) {
    $body = @{
        sourceAgent = 'click-e2e'
        title = $Title
        body = 'click end-to-end validation'
        priority = 'urgent'
        deliveryPolicy = 'immediate'
        targetDevice = $deviceID
    } | ConvertTo-Json -Compress
    $created = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:$Port/api/v1/notifications" -Headers $headers -ContentType 'application/json' -Body $body -TimeoutSec 10
    return $created.notification.id
}

function Wait-ShownTight([string]$Nid, [int]$TimeoutSec) {
    # Tight poll: the toast is only on screen for roughly five seconds, and the
    # click must land inside that window.
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    while ((Get-Date) -lt $deadline) {
        if (Test-Path $deliveryPath) {
            try {
                $entries = @((Get-Content $deliveryPath -Raw | ConvertFrom-Json).entries | Where-Object { $_.id -eq $Nid -and $_.shownAt })
                if ($entries.Count -gt 0) { return $true }
            } catch { }
        }
        Start-Sleep -Milliseconds 100
    }
    return $false
}

function Get-ServerNotificationState([string]$Nid) {
    try {
        $n = Invoke-RestMethod -Method Get -Uri "http://127.0.0.1:$Port/api/v1/notifications/$Nid" -Headers $headers -TimeoutSec 5
        return $n.notification.state
    } catch {
        return "error: $($_.Exception.Message)"
    }
}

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
    $cfg = @{
        version = 1
        serverUrl = "http://127.0.0.1:$Port"
        token = $token
        deviceId = $deviceID
        spoolPath = (Join-Path $work 'spool.jsonl')
        pollIntervalSeconds = 1
        httpTimeoutSeconds = 2
        logLevel = 'info'
        logFile = (Join-Path $work 'agent.log')
    }
    [System.IO.File]::WriteAllText($cfgPath, ($cfg | ConvertTo-Json -Compress), [System.Text.Encoding]::ASCII)

    $oldCfgEnv = $env:AGW_CONFIG
    $env:AGW_CONFIG = $cfgPath
    try {
        $agent = Start-Process -FilePath $agentExe -PassThru -WindowStyle Hidden
        Start-Sleep -Seconds 3

        # Decontamination first: balloons survive across runs (they stay
        # visible for tens of seconds and queue per tray icon), so leftovers
        # from a previous run must be clicked away before any measurement.
        # Clicking a balloon provably dismisses it (probe: darkFrac 0.386 -> 0
        # immediately after the click). Blind clicks on empty desktop are
        # harmless.
        $boundsDc = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
        $dcx = [int]($boundsDc.Width - 260)
        $dcy = [int]($boundsDc.Height - 135)
        $shotDc = Join-Path $work 'decontamination.png'
        $clean = $false
        $darkDc = -1
        for ($dcTry = 0; $dcTry -lt 5; $dcTry++) {
            Capture-ToastRegion $shotDc
            $darkDc = Measure-ToastDarkness $shotDc
            if ($darkDc -lt 0.05) { $clean = $true; break }
            [ToastMouse]::Click($dcx, $dcy)
            Start-Sleep -Milliseconds 1200
        }
        Add-Result 'toast region is decontaminated before the run (no leftover balloons)' $clean "darkFrac after cleanup=$darkDc"

        # Pixel-detector negative control: two quiet screenshots must be nearly
        # identical. If the desktop is too noisy for that, the rendering check
        # below cannot tell toast-present from toast-absent and fails honestly
        # here instead of passing fake later.
        $shotA = Join-Path $work 'baseline-a.png'
        $shotB = Join-Path $work 'baseline-b.png'
        Capture-ToastRegion $shotA
        Start-Sleep -Milliseconds 1200
        Capture-ToastRegion $shotB
        $baselineDiff = Measure-RegionDiff $shotA $shotB
        Add-Result 'pixel detector negative control: quiet desktop diff is low' ($baselineDiff -lt 0.02) "baselineDiff=$baselineDiff"

        # ---------------- negative control: no click, state must NOT become read
        $nidNeg = Post-TestNotification 'negative control: never clicked'
        $shownNeg = Wait-ShownTight $nidNeg 45
        Add-Result 'control notification is shown' $shownNeg "id=$nidNeg"
        Start-Sleep -Seconds 8
        $stateNeg = Get-ServerNotificationState $nidNeg
        Add-Result 'control: unclicked notification stays delivered (never read)' ($stateNeg -eq 'delivered') "state=$stateNeg"

        # Dismiss the control toast now that its state is recorded, and VERIFY
        # the dismissal: Windows shows only one balloon per tray icon, so a
        # surviving control toast makes the positive toast queue invisibly and
        # would fake the rendering assertion with its own pixels.
        $boundsNeg = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
        $nx = [int]($boundsNeg.Width - 260)
        $ny = [int]($boundsNeg.Height - 135)
        $shotGone = Join-Path $work 'control-gone.png'
        $gone = $false
        $darkGone = -1
        for ($gTry = 0; $gTry -lt 6; $gTry++) {
            [ToastMouse]::Click($nx, $ny)
            Start-Sleep -Milliseconds 1300
            Capture-ToastRegion $shotGone
            $darkGone = Measure-ToastDarkness $shotGone
            if ($darkGone -lt 0.05) { $gone = $true; break }
        }
        Add-Result 'control toast is verifiably dismissed after its measurement' $gone "darkFrac after dismiss clicks=$darkGone"

        # ---------------- positive: real click on the toast, server must become read
        $nidPos = Post-TestNotification 'positive: clicked for real'
        $shownPos = Wait-ShownTight $nidPos 45
        Add-Result 'test notification is shown' $shownPos "id=$nidPos"

        # Rendering assertion: shownAt only proves Shell_NotifyIcon(NIM_MODIFY)
        # returned success. The pixel diff proves Windows actually painted a
        # toast in the region the click will target.
        # Content-based rendering assertion: the toast region must actually
        # contain the large dark balloon card. Polling covers the paint lag
        # after delivery confirmation. Unlike a diff against a pre-capture,
        # this cannot be fooled by leftover balloons contaminating the
        # reference (empirically observed: a cross-run leftover made the
        # reference itself contain a toast, collapsing the diff to ~0.03).
        $shotToast = Join-Path $work 'with-toast.png'
        $toastDark = 0
        for ($shotTry = 0; $shotTry -lt 12; $shotTry++) {
            Capture-ToastRegion $shotToast
            $d = Measure-ToastDarkness $shotToast
            if ($d -gt $toastDark) { $toastDark = $d }
            if ($toastDark -gt 0.2) { break }
            Start-Sleep -Milliseconds 500
        }
        Add-Result 'toast is actually painted on screen (dark card content, not just shownAt)' ($shownPos -and $toastDark -gt 0.2) "toastDark=$toastDark (empirical: toast~0.37, quiet~0.0007) evidence=$shotToast"

        $statePos = 'not-clicked'
        if ($shownPos) {
            $bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
            # The toast sits in the bottom-right corner above the taskbar. Aim at
            # its center-left body, away from the close button in the top-right.
            $cx = [int]($bounds.Width - 260)
            $cy = [int]($bounds.Height - 135)
            Write-Host "clicking toast region at $cx,$cy (screen $($bounds.Width)x$($bounds.Height))"
            for ($attempt = 0; $attempt -lt 4; $attempt++) {
                [ToastMouse]::Click($cx, $cy)
                Start-Sleep -Milliseconds 1500
                $statePos = Get-ServerNotificationState $nidPos
                if ($statePos -eq 'read') { break }
            }
        }
        Add-Result 'real click on toast flips server state to read' ($statePos -eq 'read') "state=$statePos"
    } finally {
        $env:AGW_CONFIG = $oldCfgEnv
    }
} finally {
    Stop-AgentGracefully $agent $agentExe
    Stop-IfRunning $server
}

Write-Host ''
Write-Host ('notification click e2e: {0}/{1} PASS' -f @($script:results | Where-Object { $_.Pass }).Count, $script:results.Count)
if ($script:failed) { exit 1 }
exit 0
