# Windows real-machine acceptance for agw-agent.
# Runs the executable, drives the MyGo settings window through UI Automation,
# reads notification-area toolbar buttons through Explorer's ToolbarWindow32,
# and prints PASS/FAIL for each externally visible behavior.
#
# The script temporarily removes and then restores the user's config.json.
# It also stops any already-running agw-agent process so stale tray icons do not
# make the result ambiguous.

param(
    [string]$ExePath = ""
)

$ErrorActionPreference = 'Stop'
$script:failed = $false
$script:results = New-Object System.Collections.Generic.List[object]

function Add-Result([string]$Name, [bool]$Pass, [string]$Detail = '') {
    $script:results.Add([pscustomobject]@{ Name = $Name; Pass = $Pass; Detail = $Detail })
    $status = if ($Pass) { 'PASS' } else { 'FAIL'; $script:failed = $true }
    if ($Detail) {
        Write-Host "$status $Name - $Detail"
    } else {
        Write-Host "$status $Name"
    }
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

function Resolve-AgentExe([string]$Given) {
    if ($Given) {
        $p = Resolve-Path $Given -ErrorAction SilentlyContinue
        if ($p) { return $p.Path }
        throw "executable not found: $Given"
    }
    $root = Resolve-Path (Join-Path $PSScriptRoot '..')
    $candidates = @(
        (Join-Path $root 'clients\windows\dist\agw-agent-windows-amd64.exe'),
        (Join-Path $root 'clients\windows\agw-agent.exe'),
        (Join-Path $root 'clients\windows\cmd\agw-agent\agw-agent.exe')
    )
    foreach ($candidate in $candidates) {
        if (Test-Path $candidate) { return (Resolve-Path $candidate).Path }
    }
    throw "executable not found; pass -ExePath or build clients/windows/dist/agw-agent-windows-amd64.exe"
}

. (Join-Path $PSScriptRoot 'tray-probe.ps1')

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName System.Windows.Forms

function Get-MyGoWindow([int]$ProcessId) {
    $root = [System.Windows.Automation.AutomationElement]::RootElement
    $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ClassNameProperty, 'MyGoWindow')
    $windows = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)
    for ($i = 0; $i -lt $windows.Count; $i++) {
        $w = $windows.Item($i)
        if ($w.Current.ProcessId -eq $ProcessId) { return $w }
    }
    return $null
}


function Get-TrayPopup([int]$ProcessId) {
    $root = [System.Windows.Automation.AutomationElement]::RootElement
    $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ClassNameProperty, '#32768')
    $menus = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)
    for ($i = 0; $i -lt $menus.Count; $i++) {
        $m = $menus.Item($i)
        if ($m.Current.ProcessId -eq $ProcessId) { return $m }
    }
    return $null
}

function Open-TrayOverflow {
    $root = [System.Windows.Automation.AutomationElement]::RootElement
    $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::AutomationIdProperty, '1502')
    $arrow = $root.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $cond)
    if (-not [TrayProbe]::OverflowVisible() -and $arrow -ne $null) {
        $r = $arrow.Current.BoundingRectangle
        if ($r.Width -gt 0 -and $r.Height -gt 0) {
            [TrayProbe]::Click([int]($r.X + $r.Width / 2), [int]($r.Y + $r.Height / 2), $false)
            Start-Sleep -Milliseconds 700
        }
    }
}


function Hover-AttentionButtons {
    Open-TrayOverflow
    foreach ($b in @(Parse-TrayButtons | Where-Object Attention)) {
        [TrayProbe]::Move([int](($b.Left + $b.Right) / 2), [int](($b.Top + $b.Bottom) / 2))
        Start-Sleep -Milliseconds 250
    }
    Start-Sleep -Milliseconds 700
}

function Invoke-SaveButton($Window) {
    $saveZh = [string]::Concat([char]0x4fdd, [char]0x5b58)
    $cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty, [System.Windows.Automation.ControlType]::Button)
    $buttons = $Window.FindAll([System.Windows.Automation.TreeScope]::Descendants, $cond)
    for ($i = 0; $i -lt $buttons.Count; $i++) {
        $b = $buttons.Item($i)
        if ($b.Current.Name -eq $saveZh -or $b.Current.Name -eq 'Save') {
            $invoke = $b.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern)
            $invoke.Invoke()
            return $true
        }
    }
    return $false
}

$configDir = Join-Path $env:APPDATA 'attention-gateway'
$configFile = Join-Path $configDir 'config.json'
$backupFile = Join-Path $env:TEMP ('agw-config-backup-' + [guid]::NewGuid().ToString('N') + '.json')
$hadConfig = Test-Path $configFile
$proc = $null
$exe = $null

try {
    $exe = Resolve-AgentExe $ExePath
    Write-Host "Using executable: $exe"

    $existing = @(Get-Process | Where-Object { $_.ProcessName -like 'agw-agent*' })
    if ($existing.Count -gt 0) {
        $existing | Stop-Process -Force -ErrorAction SilentlyContinue
        Start-Sleep -Milliseconds 800
    }
    Hover-AttentionButtons
    $baselineAttentionCount = @(Parse-TrayButtons | Where-Object Attention).Count

    if ($hadConfig) {
        Copy-Item $configFile $backupFile -Force
        Remove-Item $configFile -Force
    }

    $logFile = Join-Path $env:TEMP ('agw-windows-verify-' + [guid]::NewGuid().ToString('N') + '.log')
    $proc = Start-Process -FilePath $exe -ArgumentList @('-show-settings', '-log-file', $logFile) -PassThru
    Write-Host "Client log: $logFile"
    Start-Sleep -Milliseconds 500
    $alive = Wait-For { if (-not $proc.HasExited) { $true } else { $false } } 3000
    Add-Result 'process starts and stays running' ($alive -eq $true)

    $window = Wait-For { Get-MyGoWindow $proc.Id } 10000
    Add-Result '-show-settings opens the MyGo settings window' ($window -ne $null)

    if ($window -ne $null) {
        $editCond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty, [System.Windows.Automation.ControlType]::Edit)
        $edits = $window.FindAll([System.Windows.Automation.TreeScope]::Descendants, $editCond)
        Add-Result 'settings window exposes server/token/device inputs' ($edits.Count -ge 3) "edit count=$($edits.Count)"

        if ($edits.Count -ge 3) {
            $values = @('http://127.0.0.1:8787', 'windows-verify-token', 'windows-verify-device')
            for ($i = 0; $i -lt 3; $i++) {
                $vp = $edits.Item($i).GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern)
                $vp.SetValue($values[$i])
            }
            Start-Sleep -Milliseconds 300
            $serverValue = $edits.Item(0).GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value
            $deviceValue = $edits.Item(2).GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value
            Add-Result 'settings inputs accept automation edits' ($serverValue -eq $values[0] -and $deviceValue -eq $values[2])

            $invoked = Invoke-SaveButton $window
            Add-Result 'Save button can be invoked' $invoked
            if ($invoked) {
                $saved = Wait-For {
                    if (Test-Path $configFile) {
                        try {
                            $cfg = Get-Content $configFile -Raw | ConvertFrom-Json
                            if ($cfg.serverUrl -eq $values[0] -and $cfg.token -eq $values[1] -and $cfg.deviceId -eq $values[2]) { $cfg }
                        } catch { $null }
                    }
                } 5000
                Add-Result 'saving writes the expected config.json' ($saved -ne $null)
            }
        }

        try {
            $wp = $window.GetCurrentPattern([System.Windows.Automation.WindowPattern]::Pattern)
            $wp.Close()
            Start-Sleep -Milliseconds 800
            $stillAlive = -not $proc.HasExited
            $gone = (Get-MyGoWindow $proc.Id) -eq $null
            Add-Result 'closing the window hides it without exiting the process' ($stillAlive -and $gone)
        } catch {
            Add-Result 'closing the window hides it without exiting the process' $false $_.Exception.Message
        }
    }

    $trayButtons = @()
    $liveTrayButtons = @()
    $trayDeadline = (Get-Date).AddSeconds(5)
    while ((Get-Date) -lt $trayDeadline) {
        Open-TrayOverflow
        # Crash tests can leave stale notification icons behind and Windows may reuse their PID.
        # Only a tray entry whose owner HWND still exists belongs to this live process.
        $trayButtons = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $proc.Id -and $_.OwnerWindowAlive })
        # The tray tooltip is now a live status summary, not the static settings-window
        # title. Ownership of a live window plus a real rectangle is the correct identity.
        # Explorer can retain an initial title-only duplicate when a window handle is
        # reused. The live icon created by current builds always has a multi-line status
        # tooltip; require the escaped newline before treating the entry as current.
        $liveTrayButtons = @($trayButtons | Where-Object { ($_.Right -gt $_.Left) -and ($_.Bottom -gt $_.Top) -and $_.Text.Contains('\u000a') })
        if ($liveTrayButtons.Count -ge 1) { break }
        Start-Sleep -Milliseconds 300
    }
    $trayDebug = (@($trayButtons | ForEach-Object { "pid=$($_.OwnerPid) alive=$($_.OwnerWindowAlive) rect=$($_.Left),$($_.Top),$($_.Right),$($_.Bottom) text=$($_.Text)" }) -join ' ;; ')
    Add-Result 'notification area contains the live status tray icon' ($liveTrayButtons.Count -ge 1) "live tray entries=$($liveTrayButtons.Count) :: $trayDebug"

    if ($liveTrayButtons.Count -ge 1 -and $proc -ne $null -and -not $proc.HasExited) {
        $b = $liveTrayButtons[$liveTrayButtons.Count - 1]
        [TrayProbe]::Click([int](($b.Left + $b.Right) / 2), [int](($b.Top + $b.Bottom) / 2), $true)
        $popup = Wait-For { Get-TrayPopup $proc.Id } 3000 150
        Add-Result 'right-clicking the status tray icon opens the tray menu' ($popup -ne $null) ("click=$((($b.Left + $b.Right) / 2)),$((($b.Top + $b.Bottom) / 2)) rect=$($b.Left),$($b.Top),$($b.Right),$($b.Bottom) pid=$($b.OwnerPid) text=$($b.Text)")

        if ($popup -ne $null) {
            $r = $popup.Current.BoundingRectangle
            [TrayProbe]::Click([int]($r.Left + 30), [int]($r.Bottom - 12), $false)
            $exited = Wait-For { if ($proc.HasExited) { $true } else { $false } } 8000 250
            Add-Result 'tray menu Quit exits the process' ($exited -eq $true)
        }
    }

    Start-Sleep -Milliseconds 500
    Open-TrayOverflow
    # A dead residual icon has a dead owner window, so filtering by OwnerWindowAlive
    # can never see one. Match the exact hwnd:uid keys of the icons this process
    # showed, regardless of liveness — that is what proves NIM_DELETE ran.
    $iconKeys = @($liveTrayButtons | ForEach-Object { "$($_.Hwnd):$($_.IconUid)" })
    $remainingLive = @(Parse-TrayButtons | Where-Object { $_.Attention -and ($iconKeys -contains "$($_.Hwnd):$($_.IconUid)") })
    Add-Result 'tray icons are removed after process exit' ($remainingLive.Count -eq 0) "residual=$($remainingLive.Count) (dead icons included), baseline attention entries=$baselineAttentionCount"
} catch {
    Add-Result 'script execution completed' $false $_.Exception.Message
} finally {
    if ($proc -ne $null -and -not $proc.HasExited) {
        Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    }
    if ($hadConfig) {
        New-Item -ItemType Directory -Force -Path $configDir | Out-Null
        Copy-Item $backupFile $configFile -Force -ErrorAction SilentlyContinue
        Remove-Item $backupFile -Force -ErrorAction SilentlyContinue
    } elseif (Test-Path $configFile) {
        Remove-Item $configFile -Force -ErrorAction SilentlyContinue
    }
    Hover-AttentionButtons
}

Write-Host ''
foreach ($r in $script:results) {
    $status = if ($r.Pass) { 'PASS' } else { 'FAIL' }
    Write-Host "$status $($r.Name)"
}
if ($script:failed) { exit 1 }
exit 0
