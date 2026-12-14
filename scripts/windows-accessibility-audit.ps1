# Windows settings accessibility acceptance for agw-agent.
# Drives a real MyGo settings window through UI Automation and the keyboard.
# Automated checks cover semantic names/control types, keyboard focusability,
# Tab order, radio-group arrow keys, Ctrl+S/Esc accelerators, and accent
# focus-ring pixels in light/dark.

param(
    [string]$ExePath = "",
    [string]$ArtifactDir = ""
)

[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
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

function Wait-For([scriptblock]$Condition, [int]$TimeoutMs, [int]$IntervalMs = 150) {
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

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class ForegroundProbe {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
  [DllImport("user32.dll")] public static extern bool BringWindowToTop(IntPtr hWnd);
}
'@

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

function Find-Control($Window, [System.Windows.Automation.ControlType]$Type, [string]$Name) {
    $typeCond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty, $Type)
    $nameCond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::NameProperty, $Name)
    $cond = New-Object System.Windows.Automation.AndCondition($typeCond, $nameCond)
    return $Window.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $cond)
}

function Set-Foreground($Window) {
    $hwnd = [IntPtr]$Window.Current.NativeWindowHandle
    [ForegroundProbe]::ShowWindow($hwnd, 9) | Out-Null
    [ForegroundProbe]::BringWindowToTop($hwnd) | Out-Null
    [ForegroundProbe]::SetForegroundWindow($hwnd) | Out-Null
    Start-Sleep -Milliseconds 250
}

function Focused-ControlName($Window) {
    $f = [System.Windows.Automation.AutomationElement]::FocusedElement
    if ($f -eq $null) { return '' }
    try {
        if ($f.Current.ProcessId -ne $Window.Current.ProcessId) { return '' }
        return [string]$f.Current.Name
    } catch { return '' }
}

function Send-TabAndRead($Window) {
    [System.Windows.Forms.SendKeys]::SendWait('{TAB}')
    Start-Sleep -Milliseconds 130
    return Focused-ControlName $Window
}

function Test-RadioSelected($Element) {
    if ($Element -eq $null) { return $false }
    try {
        $pattern = $Element.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern)
        return [bool]$pattern.Current.IsSelected
    } catch {
        try { return [bool]$Element.Current.IsSelected } catch { return $false }
    }
}

function Focus-ByTab($Window, [string]$Name) {
    for ($i = 0; $i -lt 32; $i++) {
        if ((Focused-ControlName $Window) -eq $Name) { return $true }
        [System.Windows.Forms.SendKeys]::SendWait('{TAB}')
        Start-Sleep -Milliseconds 130
    }
    return ((Focused-ControlName $Window) -eq $Name)
}

function Is-Rotation([string[]]$Sequence, [string[]]$Expected) {
    if ($Sequence.Count -ne $Expected.Count) { return $false }
    $n = $Expected.Count
    for ($shift = 0; $shift -lt $n; $shift++) {
        $ok = $true
        for ($i = 0; $i -lt $n; $i++) {
            if ($Sequence[$i] -ne $Expected[($i + $shift) % $n]) { $ok = $false; break }
        }
        if ($ok) { return $true }
    }
    return $false
}

function Set-AppTheme([int]$Light) {
    $key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
    Set-ItemProperty -Path $key -Name AppsUseLightTheme -Value $Light
    Start-Process -FilePath rundll32.exe -ArgumentList 'user32.dll,UpdatePerUserSystemParameters' -Wait -WindowStyle Hidden
    Start-Sleep -Milliseconds 1200
}

function Capture-AccentMeasure($Element, [string]$Path = '') {
    $r = $Element.Current.BoundingRectangle
    if ($r.Width -le 0 -or $r.Height -le 0) { return $null }
    $pad = 4
    $x = [int][Math]::Floor($r.X) - $pad
    $y = [int][Math]::Floor($r.Y) - $pad
    $w = [int][Math]::Ceiling($r.Width) + (2 * $pad)
    $h = [int][Math]::Ceiling($r.Height) + (2 * $pad)
    if ($x -lt 0) { $x = 0 }
    if ($y -lt 0) { $y = 0 }
    $bmp = New-Object System.Drawing.Bitmap $w, $h
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    try {
        $g.CopyFromScreen($x, $y, 0, 0, (New-Object System.Drawing.Size($w, $h)))
        if ($Path) { $bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png) }
        $accent = 0
        $total = 0
        for ($yy = 0; $yy -lt $h; $yy++) {
            for ($xx = 0; $xx -lt $w; $xx++) {
                $outer = ($xx -lt 5 -or $yy -lt 5 -or $xx -ge ($w - 5) -or $yy -ge ($h - 5))
                if (-not $outer) { continue }
                $total++
                $c = $bmp.GetPixel($xx, $yy)
                if ($c.B -gt 120 -and $c.B -gt ($c.R + 35) -and $c.G -gt ($c.R + 15)) { $accent++ }
            }
        }
        return [pscustomobject]@{ Accent = $accent; Total = $total; Width = $w; Height = $h }
    } finally {
        $g.Dispose()
        $bmp.Dispose()
    }
}

function Test-FocusRing($Window, $Target, [string]$ThemeName, [string]$Slug) {
    $testButton = Find-Control $Window ([System.Windows.Automation.ControlType]::Button) '测试连接'
    $saveButton = Find-Control $Window ([System.Windows.Automation.ControlType]::Button) '保存'
    $other = if ($Target.Current.Name -eq '保存') { $testButton } else { $saveButton }
    if ($other -eq $null) { $other = $testButton }
    Set-Foreground $Window
    try { $other.SetFocus() } catch {}
    Start-Sleep -Milliseconds 350
    $before = Capture-AccentMeasure $Target
    try { $Target.SetFocus() } catch {}
    Start-Sleep -Milliseconds 450
    $artifact = ''
    if ($script:artifactDir) {
        $artifact = Join-Path $script:artifactDir ("focus-{0}-{1}.png" -f $ThemeName, $Slug)
    }
    $after = Capture-AccentMeasure $Target $artifact
    $hasFocus = $false
    try { $hasFocus = [bool]$Target.Current.HasKeyboardFocus } catch {}
    $delta = 0
    $afterCount = 0
    $beforeCount = 0
    if ($before -ne $null -and $after -ne $null) {
        $delta = $after.Accent - $before.Accent
        $afterCount = $after.Accent
        $beforeCount = $before.Accent
    }
    $pass = ($hasFocus -and $afterCount -ge 25 -and $delta -ge 15)
    Add-Result "focus ring is visible in $ThemeName theme for $($Target.Current.Name)" $pass "accent before/after=$beforeCount/$afterCount delta=$delta"
}

$exe = $null
$proc = $null
$configDir = Join-Path $env:APPDATA 'attention-gateway'
$configFile = Join-Path $configDir 'config.json'
$backupFile = Join-Path $env:TEMP ('agw-a11y-config-backup-' + [guid]::NewGuid().ToString('N') + '.json')
$hadConfig = Test-Path $configFile
$themeKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
$originalTheme = 1
try { $originalTheme = [int](Get-ItemProperty -Path $themeKey -Name AppsUseLightTheme).AppsUseLightTheme } catch {}
if (-not $ArtifactDir) {
    $ArtifactDir = Join-Path $env:TEMP ('agw-a11y-artifacts-' + [guid]::NewGuid().ToString('N'))
}
New-Item -ItemType Directory -Force -Path $ArtifactDir | Out-Null
$script:artifactDir = $ArtifactDir

try {
    $exe = Resolve-AgentExe $ExePath
    Write-Host "Using executable: $exe"
    Write-Host "Focus-ring captures: $ArtifactDir"

    @(Get-Process | Where-Object { $_.ProcessName -like 'agw-agent*' }) | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 600

    if ($hadConfig) {
        Copy-Item $configFile $backupFile -Force
        Remove-Item $configFile -Force
    }

    $tmp = Join-Path $env:TEMP ('agw-a11y-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Force -Path $tmp | Out-Null
    $spool = Join-Path $tmp 'signals.jsonl'
    $log = Join-Path $tmp 'agent.log'
    $proc = Start-Process -FilePath $exe -ArgumentList @('-show-settings', '-spool', $spool, '-log-file', $log) -PassThru
    $window = Wait-For { Get-MyGoWindow $proc.Id } 10000
    Add-Result 'settings window is exposed to UI Automation' ($window -ne $null)
    if ($window -eq $null) { throw 'settings window not found' }
    Set-Foreground $window

    # Semantic contract: every interactive control has a useful UIA Name and the right control type.
    $specs = @(
        @{ Name = '中文'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = 'English'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = '测试连接'; Type = [System.Windows.Automation.ControlType]::Button },
        @{ Name = '保存'; Type = [System.Windows.Automation.ControlType]::Button },
        @{ Name = '网关地址'; Type = [System.Windows.Automation.ControlType]::Edit },
        @{ Name = '访问凭证'; Type = [System.Windows.Automation.ControlType]::Edit },
        @{ Name = '显示凭证'; Type = [System.Windows.Automation.ControlType]::Button },
        @{ Name = '设备标识'; Type = [System.Windows.Automation.ControlType]::Edit },
        @{ Name = '活动时'; Type = [System.Windows.Automation.ControlType]::Slider },
        @{ Name = '空闲时'; Type = [System.Windows.Automation.ControlType]::Slider },
        @{ Name = '离开后'; Type = [System.Windows.Automation.ControlType]::Slider },
        @{ Name = '通知拉取间隔'; Type = [System.Windows.Automation.ControlType]::Slider },
        @{ Name = 'debug'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = 'info'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = 'warn'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = 'error'; Type = [System.Windows.Automation.ControlType]::RadioButton },
        @{ Name = '恢复默认设置'; Type = [System.Windows.Automation.ControlType]::Button }
    )
    $missing = New-Object System.Collections.Generic.List[string]
    $notFocusable = New-Object System.Collections.Generic.List[string]
    $automationIdCount = 0
    foreach ($spec in $specs) {
        $el = Find-Control $window $spec.Type $spec.Name
        if ($el -eq $null) {
            $missing.Add($spec.Name)
            continue
        }
        if ([string]$el.Current.AutomationId) { $automationIdCount++ }
        if (-not [bool]$el.Current.IsKeyboardFocusable) { $notFocusable.Add($spec.Name) }
    }
    Add-Result 'every interactive control exposes a meaningful UIA Name and control type' ($missing.Count -eq 0) $(if ($missing.Count) { 'missing=' + ($missing -join ',') } else { "checked=$($specs.Count)" })
    Add-Result 'every interactive control is keyboard focusable' ($notFocusable.Count -eq 0) $(if ($notFocusable.Count) { 'not focusable=' + ($notFocusable -join ',') } else { "checked=$($specs.Count)" })
    if ($automationIdCount -eq 0) {
        Write-Host 'INFO UIA AutomationId is empty: MyGo exposes semantic Name/ControlType but has no AutomationId field; see clients/windows/ACCESSIBILITY.md.'
    }

    # Tab twice around the cycle, then compare one full cycle modulo rotation. Radio groups
    # correctly expose only the selected radio as a Tab stop; arrows move inside the group.
    Set-Foreground $window
    $expectedOrder = @('中文', '测试连接', '保存', '网关地址', '访问凭证', '显示凭证', '设备标识', '活动时', '空闲时', '离开后', '通知拉取间隔', 'info', '恢复默认设置')
    $observed = New-Object System.Collections.Generic.List[string]
    for ($i = 0; $i -lt ($expectedOrder.Count * 2 + 2); $i++) {
        $observed.Add((Send-TabAndRead $window))
    }
    $matched = $false
    $matchedSequence = ''
    for ($start = 0; $start -le $expectedOrder.Count; $start++) {
        $slice = @($observed | Select-Object -Skip $start -First $expectedOrder.Count)
        if ($slice.Count -eq $expectedOrder.Count -and (Is-Rotation ([string[]]$slice) ([string[]]$expectedOrder))) {
            $matched = $true
            $matchedSequence = ($slice -join ' > ')
            break
        }
    }
    Add-Result 'keyboard Tab order follows the visual order and cycles' $matched $(if ($matched) { $matchedSequence } else { 'observed=' + ($observed -join ' > ') })

    # Accent-pixel evidence for focus rings. This is not a screenshot eyeball test:
    # the script captures the control border before/after focus and requires newly
    # appearing accent-colored border pixels in both themes.
    foreach ($theme in @(@{ Name = 'light'; Light = 1 }, @{ Name = 'dark'; Light = 0 })) {
        Set-AppTheme ([int]$theme.Light)
        Set-Foreground $window
        foreach ($item in @(
            @{ Name = '测试连接'; Type = [System.Windows.Automation.ControlType]::Button; Slug = 'test-button' },
            @{ Name = '网关地址'; Type = [System.Windows.Automation.ControlType]::Edit; Slug = 'server-input' },
            @{ Name = '活动时'; Type = [System.Windows.Automation.ControlType]::Slider; Slug = 'active-slider' },
            @{ Name = '中文'; Type = [System.Windows.Automation.ControlType]::RadioButton; Slug = 'language-radio' }
        )) {
            $target = Find-Control $window $item.Type $item.Name
            if ($target -eq $null) {
                Add-Result "focus ring is visible in $($theme.Name) theme for $($item.Name)" $false 'control not found'
            } else {
                Test-FocusRing $window $target ([string]$theme.Name) ([string]$item.Slug)
            }
        }
    }

    # Arrow-key operation inside a segmented/radio group.
    $cn = Find-Control $window ([System.Windows.Automation.ControlType]::RadioButton) '中文'
    if ($cn -ne $null) {
        Set-Foreground $window
        $focusedCn = Focus-ByTab $window '中文'
        if (-not $focusedCn) { Write-Host 'INFO could not reach 中文 by Tab before arrow-key test' }
        [System.Windows.Forms.SendKeys]::SendWait('{RIGHT}')
        $englishSelected = Wait-For {
            $en = Find-Control $window ([System.Windows.Automation.ControlType]::RadioButton) 'English'
            if ($en -ne $null -and (Test-RadioSelected $en)) { $en }
        } 5000
        Add-Result 'arrow keys operate the language radio group' ($englishSelected -ne $null)
        if ($englishSelected -ne $null) {
            $focusedEnglish = Focus-ByTab $window 'English'
            if (-not $focusedEnglish) { Write-Host 'INFO could not reach English by Tab before restore test' }
            [System.Windows.Forms.SendKeys]::SendWait('{LEFT}')
            $restored = Wait-For {
                $again = Find-Control $window ([System.Windows.Automation.ControlType]::RadioButton) '中文'
                if ($again -ne $null -and (Test-RadioSelected $again)) { $again }
            } 5000
            Add-Result 'language radio group can be restored to Chinese by keyboard' ($restored -ne $null)
        }
    } else {
        Add-Result 'arrow keys operate the language radio group' $false '中文 radio not found'
    }

    # Keyboard accelerators: Ctrl+S must persist the draft, Esc must hide the window
    # back to the tray without killing the process. Typing uses real SendKeys input
    # (not UIA SetValue) so the draft binding sees the same events a user's hands produce.
    $serverEdit = Find-Control $window ([System.Windows.Automation.ControlType]::Edit) '网关地址'
    $tokenEdit = Find-Control $window ([System.Windows.Automation.ControlType]::Edit) '访问凭证'
    if ($serverEdit -eq $null -or $tokenEdit -eq $null) {
        Add-Result 'Ctrl+S persists the draft to config.json' $false 'server/token edit control not found'
    } else {
        Set-Foreground $window
        try { $serverEdit.SetFocus() } catch {}
        Start-Sleep -Milliseconds 250
        [System.Windows.Forms.SendKeys]::SendWait('^a')
        [System.Windows.Forms.SendKeys]::SendWait('http://accelerator-test.invalid')
        Start-Sleep -Milliseconds 200
        try { $tokenEdit.SetFocus() } catch {}
        Start-Sleep -Milliseconds 250
        [System.Windows.Forms.SendKeys]::SendWait('^a')
        [System.Windows.Forms.SendKeys]::SendWait('accelerator-test-token')
        Start-Sleep -Milliseconds 200

        # Negative control: before the keystroke the sentinel must NOT be in the
        # config file; otherwise a positive result could come from an unrelated
        # save path rather than Ctrl+S.
        $preSaveContent = ''
        if (Test-Path $configFile) { $preSaveContent = Get-Content $configFile -Raw -ErrorAction SilentlyContinue }
        $sentinelAbsentBefore = ($preSaveContent -notmatch 'accelerator-test')

        Set-Foreground $window
        [System.Windows.Forms.SendKeys]::SendWait('^s')
        $saved = Wait-For {
            if (Test-Path $configFile) {
                $content = Get-Content $configFile -Raw -ErrorAction SilentlyContinue
                if ($content -match 'accelerator-test\.invalid' -and $content -match 'accelerator-test-token') { return $true }
            }
            return $null
        } 5000
        Add-Result 'Ctrl+S persists the draft to config.json' ($sentinelAbsentBefore -and ($saved -eq $true)) "sentinel absent before keystroke=$sentinelAbsentBefore, saved after=$($saved -eq $true)"
    }

    Set-Foreground $window
    [System.Windows.Forms.SendKeys]::SendWait('{ESC}')
    $windowGone = Wait-For {
        $still = Get-MyGoWindow $proc.Id
        if ($still -eq $null) { return $true }
        return $null
    } 5000
    Start-Sleep -Milliseconds 300
    $processAlive = ($proc -ne $null -and -not $proc.HasExited)
    Add-Result 'Esc hides the settings window while the agent keeps running' (($windowGone -eq $true) -and $processAlive) "window gone=$($windowGone -eq $true), process alive=$processAlive"

} catch {
    Add-Result 'accessibility audit completed' $false $_.Exception.Message
} finally {
    try { Set-AppTheme $originalTheme } catch {}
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
}

Write-Host ''
$passCount = @($script:results | Where-Object Pass).Count
$failCount = @($script:results | Where-Object { -not $_.Pass }).Count
foreach ($r in $script:results) {
    $status = if ($r.Pass) { 'PASS' } else { 'FAIL' }
    Write-Host "$status $($r.Name)"
}
Write-Host "SUMMARY: $passCount PASS, $failCount FAIL"
Write-Host 'MANUAL: DPI clarity at 125%/150%/200% and Narrator speech are in clients/windows/ACCESSIBILITY.md; they cannot be automated by UIA.'
if ($script:failed) { exit 1 }
exit 0
