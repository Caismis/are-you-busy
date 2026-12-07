//go:build windows

package sensor

import (
	"fmt"
	"unsafe"
)

// desktopLockSensor 通过 WTSQuerySessionInformationW(WTSSessionInfoEx) 判断锁屏。
//
// 这比「前台窗口是不是 LogonUI.exe」可靠：锁屏会话的 SessionFlags 会带
// WTS_SESSIONSTATE_LOCK。WTS 查询失败时退化为前台进程名判断。
type desktopLockSensor struct{}

func (desktopLockSensor) Locked() (bool, error) {
	if err := procWTSQuerySessionInformationW.Find(); err != nil {
		if locked, ok := logonUIFallback(); ok {
			return locked, nil
		}
		return false, fmt.Errorf("sensor: wtsapi32 unavailable: %w", err)
	}
	var buf *uint16
	var size uint32
	r, _, callErr := procWTSQuerySessionInformationW.Call(
		0, // WTS_CURRENT_SERVER_HANDLE
		uintptr(wtsCurrentSession),
		uintptr(wtsSessionInfoEx),
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&size)),
	)
	if r == 0 || buf == nil {
		if locked, ok := logonUIFallback(); ok {
			return locked, nil
		}
		return false, fmt.Errorf("sensor: WTSQuerySessionInformation: %w", lastError(callErr))
	}
	defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buf)))

	if size < uint32(unsafe.Sizeof(wtsInfoEx{})) {
		return false, fmt.Errorf("sensor: WTSQuerySessionInformation returned %d bytes", size)
	}
	info := (*wtsInfoEx)(unsafe.Pointer(buf))
	if info.Level != 1 {
		return false, fmt.Errorf("sensor: unexpected WTSINFOEX level %d", info.Level)
	}
	return info.SessionFlags&wtsSessionStateLock != 0, nil
}

// logonUIFallback 用前台进程名做兜底判断。ok=false 表示无法判断。
//
// 锁屏后前台窗口属于 LogonUI.exe（SYSTEM 进程），OpenProcess 可能被拒；
// 所以再加一层 SHQueryUserNotificationState：系统报告「用户不在场」
// （锁屏或屏保）时按锁屏处理——此时上报 locked 是更保守、也更贴近事实的选择。
func logonUIFallback() (locked, ok bool) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd != 0 {
		if name, _, err := foregroundProcessName(hwnd); err == nil && name != "" {
			return equalFoldASCII(name, "LogonUI.exe") || equalFoldASCII(name, "LogonUI"), true
		}
	}
	if err := procSHQueryUserNotificationState.Find(); err == nil {
		var state uint32
		if r, _, _ := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&state))); r != 0 {
			if state == qunsNotPresent {
				return true, true
			}
			return false, true
		}
	}
	return false, false
}

// equalFoldASCII 只做 ASCII 大小写不敏感比较，避免为一个比较引入 unicode 开销。
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
