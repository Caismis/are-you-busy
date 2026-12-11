# Windows tray status real-machine verification.
# Requires built server and agent binaries; prints PASS/FAIL for externally visible tray tooltip updates.

param(
    [string]$AgentExe = "",
    [string]$ServerExe = "",
    [int]$Port = 0
)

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

function Parse-TrayButtons {
    $buttons = @()
    foreach ($line in [TrayProbe]::GetButtons()) {
        $parts = $line -split '\|', 11
        if ($parts.Count -lt 11) { continue }
        $buttons += [pscustomobject]@{
            Source = $parts[0]
            Index = [int]$parts[1]
            Attention = $parts[2] -eq '1'
            OwnerPid = [int]$parts[4]
            OwnerWindowAlive = $parts[5] -eq '1'
            Text = $parts[10]
        }
    }
    return $buttons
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
