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

Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

public static class TrayProbe {
  [DllImport("user32.dll", SetLastError=true)] static extern IntPtr FindWindow(string className, string windowName);
  [DllImport("user32.dll", SetLastError=true)] static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string className, string windowName);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint processId);
  [DllImport("user32.dll")] static extern IntPtr SendMessage(IntPtr hWnd, int msg, IntPtr wParam, IntPtr lParam);
  [DllImport("shell32.dll")] static extern int Shell_NotifyIconGetRect(ref NOTIFYICONIDENTIFIER identifier, out RECT rect);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] static extern bool ClientToScreen(IntPtr hWnd, ref POINT point);
  [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr hWnd);
  [DllImport("user32.dll")] static extern bool IsWindow(IntPtr hWnd);
  [DllImport("user32.dll")] static extern void mouse_event(uint flags, uint dx, uint dy, uint data, UIntPtr extra);
  [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr OpenProcess(uint access, bool inherit, uint processId);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool CloseHandle(IntPtr handle);
  [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr VirtualAllocEx(IntPtr process, IntPtr address, UIntPtr size, uint allocationType, uint protect);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool VirtualFreeEx(IntPtr process, IntPtr address, UIntPtr size, uint freeType);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool ReadProcessMemory(IntPtr process, IntPtr baseAddress, byte[] buffer, UIntPtr size, out UIntPtr bytesRead);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool WriteProcessMemory(IntPtr process, IntPtr baseAddress, byte[] buffer, UIntPtr size, out UIntPtr bytesWritten);

  const int WM_USER = 0x0400;
  const int TB_BUTTONCOUNT = WM_USER + 24;
  const int TB_GETBUTTON = WM_USER + 23;
  const int TB_GETRECT = WM_USER + 51;
  const int TB_GETBUTTONTEXTW = WM_USER + 75;
  const uint PROCESS_VM_OPERATION = 0x0008;
  const uint PROCESS_VM_READ = 0x0010;
  const uint PROCESS_VM_WRITE = 0x0020;
  const uint MEM_COMMIT = 0x1000;
  const uint MEM_RELEASE = 0x8000;
  const uint PAGE_READWRITE = 0x04;
  const uint MOUSEEVENTF_LEFTDOWN = 0x0002;
  const uint MOUSEEVENTF_LEFTUP = 0x0004;
  const uint MOUSEEVENTF_RIGHTDOWN = 0x0008;
  const uint MOUSEEVENTF_RIGHTUP = 0x0010;

  struct POINT { public int X; public int Y; }
  struct RECT { public int Left; public int Top; public int Right; public int Bottom; }
  [StructLayout(LayoutKind.Sequential)]
  struct NOTIFYICONIDENTIFIER {
    public uint Size;
    public IntPtr Wnd;
    public uint ID;
    public Guid GUID;
  }

  static readonly string ZhBase = "\u6ce8\u610f\u529b\u7f51\u5173";
  static readonly string ZhSettings = "\u6ce8\u610f\u529b\u7f51\u5173\u8bbe\u7f6e";
  const string EnBase = "Attention Gateway";
  const string EnSettings = "Attention Gateway Settings";

  static string Escape(string text) {
    StringBuilder sb = new StringBuilder();
    foreach (char c in text) {
      if (c >= 32 && c < 127) sb.Append(c);
      else sb.Append("\\u").Append(((int)c).ToString("x4"));
    }
    return sb.ToString();
  }

  public static bool OverflowVisible() {
    IntPtr overflow = FindWindowEx(IntPtr.Zero, IntPtr.Zero, "NotifyIconOverflowWindow", null);
    return overflow != IntPtr.Zero && IsWindowVisible(overflow);
  }

  public static void Move(int x, int y) { SetCursorPos(x, y); }

  public static void Click(int x, int y, bool right) {
    SetCursorPos(x, y);
    if (right) {
      mouse_event(MOUSEEVENTF_RIGHTDOWN, 0, 0, 0, UIntPtr.Zero);
      mouse_event(MOUSEEVENTF_RIGHTUP, 0, 0, 0, UIntPtr.Zero);
    } else {
      mouse_event(MOUSEEVENTF_LEFTDOWN, 0, 0, 0, UIntPtr.Zero);
      mouse_event(MOUSEEVENTF_LEFTUP, 0, 0, 0, UIntPtr.Zero);
    }
  }

  public static string[] GetButtons() {
    List<string> lines = new List<string>();
    IntPtr overflow = FindWindowEx(IntPtr.Zero, IntPtr.Zero, "NotifyIconOverflowWindow", null);
    if (overflow != IntPtr.Zero) {
      EnumToolbar("overflow", FindWindowEx(overflow, IntPtr.Zero, "ToolbarWindow32", null), lines);
    }
    IntPtr shell = FindWindow("Shell_TrayWnd", null);
    if (shell != IntPtr.Zero) {
      IntPtr trayNotify = FindWindowEx(shell, IntPtr.Zero, "TrayNotifyWnd", null);
      IntPtr pager = FindWindowEx(trayNotify, IntPtr.Zero, "SysPager", null);
      IntPtr userToolbar = FindWindowEx(pager, IntPtr.Zero, "ToolbarWindow32", null);
      if (userToolbar != IntPtr.Zero) EnumToolbar("tray", userToolbar, lines);
      // Windows can place the icon in the always-visible system toolbar instead of
      // the user/overflow toolbar. These are distinct ToolbarWindow32 instances;
      // scanning only the first non-empty-looking one misses real icons.
      IntPtr systemToolbar = FindWindowEx(trayNotify, IntPtr.Zero, "ToolbarWindow32", null);
      if (systemToolbar != IntPtr.Zero && systemToolbar != userToolbar) EnumToolbar("system", systemToolbar, lines);
    }
    return lines.ToArray();
  }

  static void EnumToolbar(string source, IntPtr toolbar, List<string> lines) {
    if (toolbar == IntPtr.Zero) return;
    uint pid;
    GetWindowThreadProcessId(toolbar, out pid);
    IntPtr proc = OpenProcess(PROCESS_VM_OPERATION | PROCESS_VM_READ | PROCESS_VM_WRITE, false, pid);
    if (proc == IntPtr.Zero) return;
    IntPtr remote = VirtualAllocEx(proc, IntPtr.Zero, (UIntPtr)4096, MEM_COMMIT, PAGE_READWRITE);
    if (remote == IntPtr.Zero) { CloseHandle(proc); return; }
    try {
      int count = (int)SendMessage(toolbar, TB_BUTTONCOUNT, IntPtr.Zero, IntPtr.Zero);
      int size = IntPtr.Size == 8 ? 32 : 20;
      for (int i = 0; i < count; i++) {
        SendMessage(toolbar, TB_GETBUTTON, (IntPtr)i, remote);
        byte[] data = new byte[size];
        UIntPtr read;
        if (!ReadProcessMemory(proc, remote, data, (UIntPtr)size, out read) || (int)read < size) continue;
        long stringPtr;
        long dataPtr;
        if (IntPtr.Size == 8) {
          dataPtr = BitConverter.ToInt64(data, 16);
          stringPtr = BitConverter.ToInt64(data, 24);
        } else {
          dataPtr = BitConverter.ToInt32(data, 12);
          stringPtr = BitConverter.ToInt32(data, 16);
        }
        // Read the live toolbar text with TB_GETBUTTONTEXTW. The iString pointer is
        // only the initial string storage and does not reliably track Shell_NotifyIcon
        // NIM_MODIFY tooltip updates.
        int idCommand = BitConverter.ToInt32(data, 4);
        string text = "";
        IntPtr textRemote = IntPtr.Add(remote, 2048);
        byte[] clearText = new byte[1024];
        UIntPtr written;
        WriteProcessMemory(proc, textRemote, clearText, (UIntPtr)clearText.Length, out written);
        SendMessage(toolbar, TB_GETBUTTONTEXTW, (IntPtr)idCommand, textRemote);
        byte[] strbuf = new byte[1024];
        UIntPtr sread;
        if (ReadProcessMemory(proc, textRemote, strbuf, (UIntPtr)strbuf.Length, out sread)) {
          int z = 0;
          while (z + 1 < (int)sread && !(strbuf[z] == 0 && strbuf[z+1] == 0)) z += 2;
          text = Encoding.Unicode.GetString(strbuf, 0, z);
        }
        if (text.Length == 0 && stringPtr > 0) {
          if (ReadProcessMemory(proc, (IntPtr)stringPtr, strbuf, (UIntPtr)strbuf.Length, out sread)) {
            int z = 0;
            while (z + 1 < (int)sread && !(strbuf[z] == 0 && strbuf[z+1] == 0)) z += 2;
            text = Encoding.Unicode.GetString(strbuf, 0, z);
          }
        }
        uint ownerPid = 0;
        bool ownerWindowAlive = false;
        uint iconUid = 0;
        long hwnd = 0;
        if (dataPtr > 0) {
          // Explorer's internal tray item starts with the owner HWND in the first
          // pointer-sized field; the shell icon id used by Shell_NotifyIconGetRect
          // is the next dword.
          byte[] nib = new byte[IntPtr.Size == 8 ? 24 : 12];
          UIntPtr nread;
          if (ReadProcessMemory(proc, (IntPtr)dataPtr, nib, (UIntPtr)nib.Length, out nread) && (int)nread == nib.Length) {
            if (IntPtr.Size == 8) hwnd = BitConverter.ToInt64(nib, 0);
            else hwnd = BitConverter.ToInt32(nib, 0);
            iconUid = BitConverter.ToUInt32(nib, IntPtr.Size);
            if (hwnd != 0) {
              uint upid;
              GetWindowThreadProcessId((IntPtr)hwnd, out upid);
              ownerPid = upid;
              ownerWindowAlive = IsWindow((IntPtr)hwnd);
            }
          }
        }
        bool attention = text.IndexOf(ZhBase, StringComparison.Ordinal) >= 0 || text.IndexOf(EnBase, StringComparison.Ordinal) >= 0;
        bool settings = text == ZhSettings || text == EnSettings;
        int left = 0, top = 0, right = 0, bottom = 0;
        int shellHr = 1;
        if (hwnd != 0) {
          NOTIFYICONIDENTIFIER ident = new NOTIFYICONIDENTIFIER();
          ident.Size = (uint)Marshal.SizeOf(typeof(NOTIFYICONIDENTIFIER));
          ident.Wnd = (IntPtr)hwnd;
          ident.ID = iconUid;
          ident.GUID = Guid.Empty;
          RECT nr;
          shellHr = Shell_NotifyIconGetRect(ref ident, out nr);
          if (shellHr == 0) {
            left = nr.Left;
            top = nr.Top;
            right = nr.Right;
            bottom = nr.Bottom;
          }
        }
        if (right <= left || bottom <= top) {
          IntPtr ok = SendMessage(toolbar, TB_GETRECT, (IntPtr)i, remote);
          byte[] rect = new byte[16];
          UIntPtr rread;
          if (ok != IntPtr.Zero && ReadProcessMemory(proc, remote, rect, (UIntPtr)rect.Length, out rread) && (int)rread == rect.Length) {
            POINT pt;
            pt.X = BitConverter.ToInt32(rect, 0);
            pt.Y = BitConverter.ToInt32(rect, 4);
            ClientToScreen(toolbar, ref pt);
            left = pt.X;
            top = pt.Y;
            right = left + BitConverter.ToInt32(rect, 8) - BitConverter.ToInt32(rect, 0);
            bottom = top + BitConverter.ToInt32(rect, 12) - BitConverter.ToInt32(rect, 4);
          }
        }
        lines.Add(source + "|" + i + "|" + (attention ? 1 : 0) + "|" + (settings ? 1 : 0) + "|" + ownerPid + "|" + (ownerWindowAlive ? 1 : 0) + "|" + left + "|" + top + "|" + right + "|" + bottom + "|" + Escape(text));
      }
    } finally {
      VirtualFreeEx(proc, remote, UIntPtr.Zero, MEM_RELEASE);
      CloseHandle(proc);
    }
  }
}
'@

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

function Parse-TrayButtons {
    $buttons = @()
    foreach ($line in [TrayProbe]::GetButtons()) {
        $parts = $line -split '\|', 11
        if ($parts.Count -lt 11) { continue }
        $buttons += [pscustomobject]@{
            Source = $parts[0]
            Index = [int]$parts[1]
            Attention = $parts[2] -eq '1'
            Settings = $parts[3] -eq '1'
            OwnerPid = [int]$parts[4]
            OwnerWindowAlive = $parts[5] -eq '1'
            Left = [int]$parts[6]
            Top = [int]$parts[7]
            Right = [int]$parts[8]
            Bottom = [int]$parts[9]
            Text = $parts[10]
        }
    }
    return $buttons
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
    $remainingLive = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $proc.Id -and $_.OwnerWindowAlive })
    Add-Result 'tray icons are removed after process exit' ($remainingLive.Count -eq 0) "live remaining=$($remainingLive.Count), baseline attention entries=$baselineAttentionCount"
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
