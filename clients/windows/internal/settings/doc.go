// Package settings 提供 Windows 客户端的设置界面（MyGo 原生 UI）。
//
// 分层：
//   - panel.go：窗口的面板（视图 + 窗口逻辑）。按 docs/DESIGN.md 的四段结构
//     组织（状态条 / 连接 / 采集节奏 / 危险区），不依赖 *mygo.Window 与 App；
//   - visual.go / design.go：设计语言的取值与 MyGo 样式（颜色、间距、圆角）；
//   - model.go / controller.go / i18n.go / tester.go：草稿与校验、配置保存与
//     热更新、中英文案、连接测试（纯 Go，可在 Linux 上单测）；
//   - host.go：MyGo 窗口与托盘的宿主（只在真机上运行）。
//
// 测试：ui.NewTester 能在 Linux 上真实渲染面板并模拟点击、输入、切语言，
// 见 panel_test.go。真机基础验收脚本见 scripts/windows-verify.ps1；
// 仍需人工确认的渲染/DPI/通知项见 clients/windows/README.md。
package settings
