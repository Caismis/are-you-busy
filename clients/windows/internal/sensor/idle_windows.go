//go:build windows

package sensor

import (
	"fmt"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// win32IdleSensor 用 GetLastInputInfo 读取最后一次键鼠输入的时间。
//
// 选择轮询而不是 WH_KEYBOARD_LL / WH_MOUSE_LL 低级钩子：
//   - 钩子要求消息循环常驻，会持续占用 CPU，且容易被安全软件拦；
//   - 每 15~60 秒一次 GetLastInputInfo 的开销可以忽略。
//
// 需求只要求「是否有键鼠活动」，不需要逐键事件，轮询完全够用。
type win32IdleSensor struct{}

func (win32IdleSensor) Idle() (time.Duration, error) {
	var info lastInputInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, err := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, fmt.Errorf("sensor: GetLastInputInfo: %w", lastError(err))
	}
	tick, _, err := procGetTickCount.Call()
	if tick == 0 {
		return 0, fmt.Errorf("sensor: GetTickCount: %w", lastError(err))
	}
	// dwTime 与 GetTickCount 共用 32 位 tick 基准；无符号相减可自然处理回绕。
	elapsed := uint32(tick) - info.dwTime
	// 大于 49 天视为异常（几乎不可能），避免毫秒数溢出 time.Duration。
	if elapsed > 49*24*3600*1000 {
		return 0, fmt.Errorf("sensor: implausible idle time %d ms", elapsed)
	}
	return time.Duration(elapsed) * time.Millisecond, nil
}

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

// win32ForegroundSensor 读取前台窗口及其进程名。
type win32ForegroundSensor struct{}

func (win32ForegroundSensor) Foreground() (Foreground, error) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return Foreground{}, fmt.Errorf("sensor: no foreground window")
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	name, title, err := foregroundProcessName(hwnd)
	if err != nil {
		// 进程名拿不到（例如前台是提权进程）时仍然返回窗口标题和 PID，
		// 让 server 至少知道「有窗口在最前」，而不是整条信号失败。
		return Foreground{Title: windowTitle(hwnd), PID: pid}, nil
	}
	return Foreground{ProcessName: name, Title: title, PID: pid}, nil
}

// foregroundProcessName 返回窗口所属进程的可执行文件名（不含路径）。
func foregroundProcessName(hwnd uintptr) (string, string, error) {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return "", windowTitle(hwnd), fmt.Errorf("sensor: GetWindowThreadProcessId returned 0")
	}
	h, err := windows.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return "", windowTitle(hwnd), fmt.Errorf("sensor: OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)

	// 用 1024 个字符，覆盖超过 MAX_PATH 的长路径（QueryFullProcessImageName 支持）。
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return "", windowTitle(hwnd), fmt.Errorf("sensor: QueryFullProcessImageName: %w", err)
	}
	full := windows.UTF16ToString(buf[:size])
	if full == "" {
		return "", windowTitle(hwnd), fmt.Errorf("sensor: empty process image name")
	}
	return filepath.Base(full), windowTitle(hwnd), nil
}

// windowTitle 读取窗口标题（可能为空）。
func windowTitle(hwnd uintptr) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	if int(n) > len(buf) {
		n = uintptr(len(buf))
	}
	return windows.UTF16ToString(buf[:n])
}
