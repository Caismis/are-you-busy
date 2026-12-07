//go:build windows

package sensor

import (
	"fmt"
	"unsafe"
)

// win32FullscreenSensor 判断前台窗口是否全屏。
//
// 两条依据取或：
//  1. SHQueryUserNotificationState：系统自己认为「用户不该被打断」的状态
//     （QUNS_BUSY / QUNS_RUNNING_D3D_FULL_SCREEN / QUNS_PRESENTATION_MODE）；
//  2. 窗口矩形覆盖整个显示器（覆盖浏览器 F11、无边框全屏游戏等系统状态检测不到的情况）。
//
// 第 2 条会排除桌面、任务栏等外壳窗口，避免桌面本身被当成全屏应用。
type win32FullscreenSensor struct{}

func (win32FullscreenSensor) Fullscreen() (bool, error) {
	// 极少数精简系统镜像可能没有这个导出，找不到就只用矩形判断。
	if err := procSHQueryUserNotificationState.Find(); err != nil {
		return coversMonitor()
	}
	var state uint32
	r, _, callErr := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&state)))
	if r == 0 {
		// 旧系统 / 特殊会话下该 API 可能不可用，退化为纯矩形判断。
		full, err := coversMonitor()
		if err != nil {
			return false, fmt.Errorf("sensor: SHQueryUserNotificationState: %w", lastError(callErr))
		}
		return full, nil
	}
	switch state {
	case qunsBusy, qunsRunningD3DFullScreen, qunsPresentationMode:
		return true, nil
	}
	full, err := coversMonitor()
	if err != nil {
		return false, nil // 矩形判断失败不影响已有的「非全屏」结论
	}
	return full, nil
}

// coversMonitor 判断前台窗口是否刚好覆盖所在显示器。
func coversMonitor() (bool, error) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false, nil
	}
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if visible == 0 {
		return false, nil
	}
	if isShellWindow(hwnd) {
		return false, nil
	}

	var wr winRect
	if ok, _, err := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return false, fmt.Errorf("sensor: GetWindowRect: %w", lastError(err))
	}
	if wr.empty() {
		return false, nil
	}

	hmon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	if hmon == 0 {
		return false, fmt.Errorf("sensor: MonitorFromWindow returned 0")
	}
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, err := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return false, fmt.Errorf("sensor: GetMonitorInfo: %w", lastError(err))
	}
	mr := mi.RcMonitor
	const tolerance = 1
	return wr.Left <= mr.Left+tolerance && wr.Top <= mr.Top+tolerance &&
		wr.Right >= mr.Right-tolerance && wr.Bottom >= mr.Bottom-tolerance, nil
}

// isShellWindow 排除桌面、任务栏、桌面图标层等外壳窗口。
func isShellWindow(hwnd uintptr) bool {
	var buf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return false
	}
	class := utf16ToString(buf[:n])
	switch class {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "DV2ControlHost":
		return true
	}
	return false
}
