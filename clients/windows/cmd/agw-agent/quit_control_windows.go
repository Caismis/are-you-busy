//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// quitControl 是同一路径安装实例之间的退出信号。事件名按 exe 路径散列：
// uninstall/install 只会请求停止同一个安装位置的 agent，不会误伤开发目录里的副本。
type quitControl struct {
	handle windows.Handle
}

func quitEventName() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("quit-control: executable path: %w", err)
	}
	normalized := strings.ToLower(filepath.Clean(exe))
	sum := sha256.Sum256([]byte(normalized))
	return `Local\AttentionGatewayAgentQuit-` + hex.EncodeToString(sum[:16]), nil
}

func listenQuitControl() (*quitControl, error) {
	name, err := quitEventName()
	if err != nil {
		return nil, err
	}
	namep, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("quit-control: encode event name: %w", err)
	}
	// Manual-reset：即使 -quit 在监听 goroutine 启动前到来，信号也不会丢。
	h, err := windows.CreateEvent(nil, 1, 0, namep)
	if h == 0 {
		return nil, fmt.Errorf("quit-control: CreateEvent: %w", err)
	}
	// ERROR_ALREADY_EXISTS 也返回有效句柄；多个同路径实例会一起退出。
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("quit-control: CreateEvent: %w", err)
	}
	return &quitControl{handle: h}, nil
}

func (q *quitControl) wait() {
	_, _ = windows.WaitForSingleObject(q.handle, windows.INFINITE)
}

func (q *quitControl) close() {
	if q != nil && q.handle != 0 {
		windows.CloseHandle(q.handle)
		q.handle = 0
	}
}

func requestQuit() error {
	name, err := quitEventName()
	if err != nil {
		return err
	}
	namep, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return fmt.Errorf("quit-control: encode event name: %w", err)
	}
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, namep)
	if h == 0 {
		return fmt.Errorf("quit-control: no running agent for this executable: %w", err)
	}
	defer windows.CloseHandle(h)
	if err := windows.SetEvent(h); err != nil {
		return fmt.Errorf("quit-control: SetEvent: %w", err)
	}
	return nil
}
