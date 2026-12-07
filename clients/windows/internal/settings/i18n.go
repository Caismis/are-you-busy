package settings

import (
	"fmt"
	"strings"

	"github.com/attention-gateway/client-windows/internal/config"
)

// Lang 是设置窗口的界面语言。
//
// 字典做法与 server 端 WebUI 的 assets/i18n.js 一致：文案按 key 存在 map 里，
// 切换语言只重渲染，不需要重启进程；当前语言随配置文件持久化。
type Lang string

const (
	LangZH Lang = "zh"
	LangEN Lang = "en"
)

// Languages 是语言下拉框的顺序。
var Languages = []Lang{LangZH, LangEN}

// LanguageLabel 返回语言下拉框里显示的文本（用各自语言的自称，不翻译）。
func LanguageLabel(l Lang) string {
	if NormalizeLang(string(l)) == LangEN {
		return "English"
	}
	return "中文"
}

// NormalizeLang 把配置里的语言标识规范成 zh / en。
func NormalizeLang(s string) Lang { return Lang(config.NormalizeLanguage(s)) }

// LanguageIndex 返回语言在 Languages 里的下标。
func LanguageIndex(l Lang) int {
	if NormalizeLang(string(l)) == LangEN {
		return 1
	}
	return 0
}

// MsgKey 是文案的键。
type MsgKey string

const (
	MsgTitle MsgKey = "title"

	MsgLabelServer   MsgKey = "label.server"
	MsgLabelToken    MsgKey = "label.token"
	MsgLabelDevice   MsgKey = "label.device"
	MsgLabelActive   MsgKey = "label.active"
	MsgLabelIdle     MsgKey = "label.idle"
	MsgLabelDeepIdle MsgKey = "label.deepIdle"
	MsgLabelPoll     MsgKey = "label.poll"
	MsgLabelLogLevel MsgKey = "label.logLevel"
	MsgLabelLanguage MsgKey = "label.language"

	MsgButtonTest     MsgKey = "button.test"
	MsgButtonSave     MsgKey = "button.save"
	MsgButtonDefaults MsgKey = "button.defaults"
	MsgButtonCancel   MsgKey = "button.cancel"

	MsgNoteToken MsgKey = "note.token"
	MsgNoteHint  MsgKey = "note.hint"

	MsgTestRunning      MsgKey = "test.running"
	MsgTestOK           MsgKey = "test.ok"
	MsgTestHealthStatus MsgKey = "test.healthStatus"
	MsgTestHealthError  MsgKey = "test.healthError"
	MsgTestAuth         MsgKey = "test.auth"
	MsgTestStatusStatus MsgKey = "test.statusStatus"
	MsgTestStatusError  MsgKey = "test.statusError"
	MsgTestBadInput     MsgKey = "test.badInput"

	MsgSaveOK         MsgKey = "save.ok"
	MsgSaveFailed     MsgKey = "save.failed"
	MsgDefaultsFilled MsgKey = "defaults.filled"

	MsgStatusConnected    MsgKey = "status.connected"
	MsgStatusDisconnected MsgKey = "status.disconnected"
	MsgStatusWaiting      MsgKey = "status.waiting"
	MsgStatusLastReport   MsgKey = "status.lastReport"
	MsgStatusSpool        MsgKey = "status.spool"
	MsgStatusNever        MsgKey = "status.never"
	MsgStatusConfigPath   MsgKey = "status.configPath"
	MsgStatusOverrides    MsgKey = "status.overrides"

	MsgErrServerRequired   MsgKey = "error.serverRequired"
	MsgErrServerURL        MsgKey = "error.serverURL"
	MsgErrDeviceRequired   MsgKey = "error.deviceRequired"
	MsgErrIntervalInteger  MsgKey = "error.intervalInteger"
	MsgErrIntervalPositive MsgKey = "error.intervalPositive"
	MsgErrIntervalOrder    MsgKey = "error.intervalOrder"
	MsgErrActiveTooSmall   MsgKey = "error.activeTooSmall"
	MsgErrLogLevel         MsgKey = "error.logLevel"
	MsgErrConfigInvalid    MsgKey = "error.configInvalid"
	MsgErrSaveFile         MsgKey = "error.saveFile"
	MsgErrReadForm         MsgKey = "error.readForm"
)

// dictionaries 是全部文案。key 缺失时回退到中文，再缺失就显示 key 本身，
// 方便开发阶段发现漏翻。
var dictionaries = map[Lang]map[MsgKey]string{
	LangZH: {
		MsgTitle: "注意力网关 · 设置",

		MsgLabelServer:   "服务器地址",
		MsgLabelToken:    "Token（Bearer）",
		MsgLabelDevice:   "设备 ID",
		MsgLabelActive:   "活动上报间隔（秒）",
		MsgLabelIdle:     "空闲上报间隔（秒）",
		MsgLabelDeepIdle: "深度空闲上报间隔（秒）",
		MsgLabelPoll:     "通知拉取间隔（秒）",
		MsgLabelLogLevel: "日志级别",
		MsgLabelLanguage: "界面语言",

		MsgButtonTest:     "测试连接",
		MsgButtonSave:     "保存",
		MsgButtonDefaults: "恢复默认",
		MsgButtonCancel:   "取消",

		MsgNoteToken: "Token 以明文保存在配置文件里（权限 0600），请确保此 Windows 账户本身可信。",
		MsgNoteHint:  "保存后立即生效；命令行参数和环境变量优先。",

		MsgTestRunning:      "正在测试连接…",
		MsgTestOK:           "连接成功 · /healthz %d ms · /api/v1/status %d ms",
		MsgTestHealthStatus: "连接失败：/healthz 返回 %d",
		MsgTestHealthError:  "连接失败：%s",
		MsgTestAuth:         "认证失败：/api/v1/status 返回 %d，请检查 Token",
		MsgTestStatusStatus: "已连上 server，但 /api/v1/status 返回 %d",
		MsgTestStatusError:  "已连上 server，但 /api/v1/status 请求失败：%s",
		MsgTestBadInput:     "无法测试：%s",

		MsgSaveOK:         "已保存，配置已热更新（无需重启）。",
		MsgSaveFailed:     "保存失败：%s",
		MsgDefaultsFilled: "已填入默认值；点击「保存」后生效。",

		MsgStatusConnected:    "连接状态：已连接",
		MsgStatusDisconnected: "连接状态：未连接（%s）",
		MsgStatusWaiting:      "连接状态：等待首次通信…",
		MsgStatusLastReport:   "最近上报：%s",
		MsgStatusSpool:        "本地缓存：%d 条",
		MsgStatusNever:        "从未",
		MsgStatusConfigPath:   "配置文件：%s",
		MsgStatusOverrides:    "以下字段由环境变量/命令行固定，在此修改不会生效：%s",

		MsgErrServerRequired:   "服务器地址不能为空",
		MsgErrServerURL:        "服务器地址必须是合法的 http:// 或 https:// URL",
		MsgErrDeviceRequired:   "设备 ID 不能为空",
		MsgErrIntervalInteger:  "%s 必须是整数秒",
		MsgErrIntervalPositive: "%s 必须大于 0",
		MsgErrIntervalOrder:    "上报间隔必须满足 活动 ≤ 空闲 ≤ 深度空闲",
		MsgErrActiveTooSmall:   "活动上报间隔不能小于 5 秒",
		MsgErrLogLevel:         "日志级别无效",
		MsgErrConfigInvalid:    "配置校验失败：%s",
		MsgErrSaveFile:         "写入配置文件失败：%s",
		MsgErrReadForm:         "读取界面输入失败：%s",
	},
	LangEN: {
		MsgTitle: "Attention Gateway · Settings",

		MsgLabelServer:   "Server URL",
		MsgLabelToken:    "Token (Bearer)",
		MsgLabelDevice:   "Device ID",
		MsgLabelActive:   "Active report interval (s)",
		MsgLabelIdle:     "Idle report interval (s)",
		MsgLabelDeepIdle: "Deep idle report interval (s)",
		MsgLabelPoll:     "Notification poll interval (s)",
		MsgLabelLogLevel: "Log level",
		MsgLabelLanguage: "Language",

		MsgButtonTest:     "Test connection",
		MsgButtonSave:     "Save",
		MsgButtonDefaults: "Restore defaults",
		MsgButtonCancel:   "Cancel",

		MsgNoteToken: "The token is stored in plain text in the config file (mode 0600). Make sure this Windows account itself is trusted.",
		MsgNoteHint:  "Applies immediately after saving; CLI flags and environment variables take priority.",

		MsgTestRunning:      "Testing connection…",
		MsgTestOK:           "Connected · /healthz %d ms · /api/v1/status %d ms",
		MsgTestHealthStatus: "Connection failed: /healthz returned %d",
		MsgTestHealthError:  "Connection failed: %s",
		MsgTestAuth:         "Authentication failed: /api/v1/status returned %d — check the token",
		MsgTestStatusStatus: "Reached the server, but /api/v1/status returned %d",
		MsgTestStatusError:  "Reached the server, but /api/v1/status failed: %s",
		MsgTestBadInput:     "Cannot test: %s",

		MsgSaveOK:         "Saved. Settings applied without restarting.",
		MsgSaveFailed:     "Save failed: %s",
		MsgDefaultsFilled: "Defaults filled in; click Save to apply.",

		MsgStatusConnected:    "Connection: connected",
		MsgStatusDisconnected: "Connection: disconnected (%s)",
		MsgStatusWaiting:      "Connection: waiting for first contact…",
		MsgStatusLastReport:   "Last report: %s",
		MsgStatusSpool:        "Buffered locally: %d items",
		MsgStatusNever:        "never",
		MsgStatusConfigPath:   "Config file: %s",
		MsgStatusOverrides:    "These fields are fixed by environment variables/command line and cannot be changed here: %s",

		MsgErrServerRequired:   "Server URL is required",
		MsgErrServerURL:        "Server URL must be a valid http:// or https:// URL",
		MsgErrDeviceRequired:   "Device ID is required",
		MsgErrIntervalInteger:  "%s must be a whole number of seconds",
		MsgErrIntervalPositive: "%s must be greater than 0",
		MsgErrIntervalOrder:    "Intervals must satisfy active ≤ idle ≤ deep idle",
		MsgErrActiveTooSmall:   "Active interval cannot be less than 5 seconds",
		MsgErrLogLevel:         "Invalid log level",
		MsgErrConfigInvalid:    "Configuration validation failed: %s",
		MsgErrSaveFile:         "Failed to write the config file: %s",
		MsgErrReadForm:         "Failed to read the form: %s",
	},
}

// T 取文案并格式化。未知语言回退中文，未知 key 返回 key 本身。
func T(lang Lang, key MsgKey, args ...any) string {
	text, ok := dictionaries[NormalizeLang(string(lang))][key]
	if !ok {
		text, ok = dictionaries[LangZH][key]
	}
	if !ok {
		return string(key)
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// joinList 用中文顿号或英文逗号连接列表。
func joinList(lang Lang, items []string) string {
	if NormalizeLang(string(lang)) == LangEN {
		return strings.Join(items, ", ")
	}
	return strings.Join(items, "、")
}
