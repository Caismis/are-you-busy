# Shared Windows notification-area probe used by tray validation scripts.
# Dot-source this file. It enumerates both the overflow flyout and the visible
# system tray toolbars and exposes owner PID/window liveness/coordinates.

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
        lines.Add(source + "|" + i + "|" + (attention ? 1 : 0) + "|" + (settings ? 1 : 0) + "|" + ownerPid + "|" + (ownerWindowAlive ? 1 : 0) + "|" + left + "|" + top + "|" + right + "|" + bottom + "|" + Escape(text) + "|" + hwnd + "|" + iconUid);
      }
    } finally {
      VirtualFreeEx(proc, remote, UIntPtr.Zero, MEM_RELEASE);
      CloseHandle(proc);
    }
  }
}
'@

function Parse-TrayButtons {
    $buttons = @()
    foreach ($line in [TrayProbe]::GetButtons()) {
        $parts = $line -split '\|', 13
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
            Hwnd = if ($parts.Count -gt 11) { [long]$parts[11] } else { 0 }
            IconUid = if ($parts.Count -gt 12) { [uint32]$parts[12] } else { 0 }
        }
    }
    return $buttons
}
