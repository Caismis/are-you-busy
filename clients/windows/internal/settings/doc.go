// Package settings 提供 Windows 客户端的原生设置窗口。
//
// 分层：
//   - model.go / controller.go / ui.go / i18n.go / layout.go / tester.go：
//     表单收集、校验、保存、恢复默认、连接测试、双语文案和布局计算，
//     完全不依赖 Win32，可以在 Linux 上用 mock 做单元测试；
//   - window_windows.go / dpi_windows.go：纯 Win32 实现（user32 / gdi32 /
//     x/sys/windows），负责窗口类、控件、消息循环、托盘点击和 DPI；
//   - window_other.go：非 Windows 占位实现，让 cmd/agw-agent 在容器里也能编译。
//
// 只做到编译级验证的部分（视觉布局、DPI、托盘点击、ComboBox 下拉）见
// clients/windows/README.md 的「真机验证清单」。
package settings
