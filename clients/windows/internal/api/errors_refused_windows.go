//go:build windows

package api

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// Go 的 net 包在 Windows 上保留原始 WSA errno（10061），不会映射成
// syscall.ECONNREFUSED；按数值判断，避免依赖系统错误文本的语言。
func isConnectionRefusedError(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == windows.WSAECONNREFUSED
}
