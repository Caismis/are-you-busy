//go:build windows

package sensor

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// Win32 动态库句柄。使用 NewLazySystemDLL 而不是 LoadLibrary，
// 这样连接器不会为每个 DLL 生成静态导入表，也避免系统目录搜索路径劫持。
var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modWtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procGetLastInputInfo             = modUser32.NewProc("GetLastInputInfo")
	procGetForegroundWindow          = modUser32.NewProc("GetForegroundWindow")
	procGetWindowTextW               = modUser32.NewProc("GetWindowTextW")
	procGetWindowThreadProcessId     = modUser32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect                = modUser32.NewProc("GetWindowRect")
	procIsWindowVisible              = modUser32.NewProc("IsWindowVisible")
	procGetClassNameW                = modUser32.NewProc("GetClassNameW")
	procMonitorFromWindow            = modUser32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW              = modUser32.NewProc("GetMonitorInfoW")
	procGetTickCount                 = modKernel32.NewProc("GetTickCount")
	procSHQueryUserNotificationState = modShell32.NewProc("SHQueryUserNotificationState")
	procWTSQuerySessionInformationW  = modWtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory                = modWtsapi32.NewProc("WTSFreeMemory")
)

const (
	processQueryLimitedInformation = 0x1000

	monitorDefaultToNearest = 0x00000002

	// WTSSessionInfoEx = 25（WTS_INFO_CLASS 枚举）。
	wtsSessionInfoEx = 25
	// WTS_CURRENT_SESSION。
	wtsCurrentSession = 0xFFFFFFFF
	// WTS_SESSIONSTATE_LOCK。
	wtsSessionStateLock = 0x1

	// SHQueryUserNotificationState 返回值。
	qunsNotPresent           = 1
	qunsBusy                 = 2
	qunsRunningD3DFullScreen = 3
	qunsPresentationMode     = 4
	qunsAcceptsNotifications = 5
	qunsQuietTime            = 6
	qunsApp                  = 7

	desktopReadObjects = 0x0001
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

func (r winRect) empty() bool {
	return r.Right <= r.Left || r.Bottom <= r.Top
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// wtsInfoEx 只覆盖 WTSINFOEXW 在 Level == 1 时的前 16 字节：
// DWORD Level; LONG SessionId; WTS_CONNECTSTATE_CLASS SessionState; LONG SessionFlags;
// 后面的字段（WinStationName / LogonTime 等）我们不关心。
type wtsInfoEx struct {
	Level        uint32
	SessionID    int32
	SessionState uint32
	SessionFlags int32
}

func utf16ToString(buf []uint16) string {
	if len(buf) == 0 {
		return ""
	}
	for i, v := range buf {
		if v == 0 {
			return windows.UTF16ToString(buf[:i])
		}
	}
	return windows.UTF16ToString(buf)
}

func lastError(err error) error {
	if err == nil || err == windows.ERROR_SUCCESS {
		return fmt.Errorf("unknown Windows error")
	}
	return err
}

// hwndOf 把 handle 转成 uintptr，兼容 32/64 位。
func hwndOf(h windows.Handle) uintptr { return uintptr(h) }
