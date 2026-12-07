package settings

import (
	"errors"
	"log/slog"
)

// ErrUnsupported 表示当前平台没有原生设置窗口实现。
var ErrUnsupported = errors.New("settings: native settings window is only implemented on Windows")

// WindowOptions 是设置窗口的构造参数。
type WindowOptions struct {
	Controller *Controller
	Logger     *slog.Logger
}
