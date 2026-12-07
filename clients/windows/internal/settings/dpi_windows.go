//go:build windows

package settings

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// DPI 感知初始化。
//
// 必须在创建任何窗口之前调用（main 里尽早调用），否则 Windows 会把
// 窗口按 96 DPI 位图拉伸，高分屏上文字发虚。
//
// 按新→旧依次尝试：
//  1. SetProcessDpiAwarenessContext(PER_MONITOR_AWARE_V2)  Win10 1703+，每个显示器独立缩放；
//  2. SetProcessDpiAwareness(PROCESS_PER_MONITOR_DPI_AWARE) Win8.1+（shcore.dll）；
//  3. SetProcessDPIAware()                                  Vista+，系统级 DPI 感知。
var (
	modShcoreDPI = windows.NewLazySystemDLL("shcore.dll")

	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procGetDpiForSystem               = modUser32.NewProc("GetDpiForSystem")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareness        = modShcoreDPI.NewProc("SetProcessDpiAwareness")
)

// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 是 (DPI_AWARENESS_CONTEXT)-4。
// 用 uintptr 表示句柄值时按补码写成 ^uintptr(3)。
const dpiAwarenessPerMonitorV2 = ^uintptr(3)

// InitDPI 启用 DPI 感知。
//
// 已经有 DPI 感知（宿主进程/manifest 设置过）时返回 ERROR_ACCESS_DENIED，
// 这不算失败：重复设置没有意义，但也不是错误。
func InitDPI() error {
	if err := procSetProcessDpiAwarenessContext.Find(); err == nil {
		if r, _, callErr := procSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2); r != 0 {
			return nil
		} else if errors.Is(callErr, windows.ERROR_ACCESS_DENIED) {
			return nil
		}
	}
	if err := procSetProcessDpiAwareness.Find(); err == nil {
		// HRESULT：S_OK == 0。
		if r, _, _ := procSetProcessDpiAwareness.Call(uintptr(2)); r == 0 {
			return nil
		}
	}
	if r, _, callErr := procSetProcessDPIAware.Call(); r != 0 {
		return nil
	} else if errors.Is(callErr, windows.ERROR_ACCESS_DENIED) {
		return nil
	}
	return fmt.Errorf("settings: failed to enable DPI awareness")
}

// windowDPI 返回窗口所在显示器的 DPI；API 不可用时回退 96。
func windowDPI(hwnd windows.HWND) int {
	if err := procGetDpiForWindow.Find(); err == nil {
		if r, _, _ := procGetDpiForWindow.Call(uintptr(hwnd)); r > 0 {
			return int(r)
		}
	}
	if err := procGetDpiForSystem.Find(); err == nil {
		if r, _, _ := procGetDpiForSystem.Call(); r > 0 {
			return int(r)
		}
	}
	return 96
}
