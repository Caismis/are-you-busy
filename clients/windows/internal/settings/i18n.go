package settings

import (
	"fmt"
	"strings"

	"github.com/attention-gateway/client-windows/internal/config"
)

// Lang 是设置窗口的界面语言。
//
// 字典做法与 server 端 WebUI 的 assets/i18n.js 一致：文案按 key 存在 map 里，
// 切换语言只让窗口重渲染，不需要重启进程；当前语言随配置文件持久化。
type Lang string

// 支持的语言。
const (
	LangZH Lang = "zh"
	LangEN Lang = "en"
)

// Languages 是语言切换控件里的顺序。
var Languages = []Lang{LangZH, LangEN}

// LanguageLabel 返回语言按钮上的文本（用各自语言的自称，不翻译）。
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

	// 状态条。
	MsgStatusWaiting     MsgKey = "status.waiting"
	MsgStatusDetail      MsgKey = "status.detail"
	MsgStatusDetailNoDev MsgKey = "status.detailNoDevices"
	MsgStatusDevices     MsgKey = "status.devices"
	MsgStatusDevicesMany MsgKey = "status.devicesMany"
	MsgStatusLastReport  MsgKey = "status.lastReport"
	MsgStatusLastReportS MsgKey = "status.lastReportSeconds"
	MsgStatusLastReportM MsgKey = "status.lastReportMinutes"
	MsgStatusLastReportH MsgKey = "status.lastReportHours"
	MsgStatusNever       MsgKey = "status.never"
	MsgStatusSpool       MsgKey = "status.spool"
	MsgStatusSpoolEmpty  MsgKey = "status.spoolEmpty"
	MsgStatusConnecting  MsgKey = "status.connecting"

	// 首次配置进度与状态下一步。
	MsgRequiredMissing         MsgKey = "required.missing"
	MsgRequiredReady           MsgKey = "required.ready"
	MsgNextUnconfigured        MsgKey = "next.unconfigured"
	MsgNextUnconfiguredGeneric MsgKey = "next.unconfiguredGeneric"
	MsgNextWaiting             MsgKey = "next.waiting"
	MsgNextDisconnectedToken   MsgKey = "next.disconnectedToken"
	MsgNextDisconnectedAddress MsgKey = "next.disconnectedAddress"
	MsgNextDisconnectedServer  MsgKey = "next.disconnectedServer"
	MsgNextStale               MsgKey = "next.stale"
	MsgNextOK                  MsgKey = "next.ok"

	// 托盘摘要。
	MsgTrayTitle        MsgKey = "tray.title"
	MsgTrayUnconfigured MsgKey = "tray.unconfigured"
	MsgTrayDisconnected MsgKey = "tray.disconnected"
	MsgTrayStale        MsgKey = "tray.stale"
	MsgTrayOK           MsgKey = "tray.ok"
	MsgTrayLastReport   MsgKey = "tray.lastReport"

	// Presence 贡献（与 server/WebUI 的 deviceContributions 同一口径）。
	MsgContributionLoading          MsgKey = "contribution.loading"
	MsgContributionOldGateway       MsgKey = "contribution.oldGateway"
	MsgContributionNoDevice         MsgKey = "contribution.noDevice"
	MsgContributionNotInfluencing   MsgKey = "contribution.notInfluencing"
	MsgContributionInfluencing      MsgKey = "contribution.influencing"
	MsgTrayContributionNone         MsgKey = "tray.contributionNone"
	MsgTrayContributionWeight       MsgKey = "tray.contributionWeight"
	MsgContributionReasonPrimary    MsgKey = "contribution.reason.primary"
	MsgContributionReasonMeeting    MsgKey = "contribution.reason.meeting"
	MsgContributionReasonFocus      MsgKey = "contribution.reason.focus"
	MsgContributionReasonSleeping   MsgKey = "contribution.reason.sleeping"
	MsgContributionReasonAbsence    MsgKey = "contribution.reason.absence"
	MsgContributionReasonSupporting MsgKey = "contribution.reason.supporting"
	MsgContributionReasonStale      MsgKey = "contribution.reason.stale"
	MsgContributionReasonInvalid    MsgKey = "contribution.reason.invalid"
	MsgContributionReasonUnknown    MsgKey = "contribution.reason.unknown"

	// 分组标题与说明。
	MsgGroupConnection    MsgKey = "group.connection"
	MsgGroupConnectionDsc MsgKey = "group.connectionDesc"
	MsgGroupCadence       MsgKey = "group.cadence"
	MsgGroupCadenceDsc    MsgKey = "group.cadenceDesc"
	MsgGroupDanger        MsgKey = "group.danger"
	MsgGroupDangerDsc     MsgKey = "group.dangerDesc"

	// 连接：网关地址、访问凭证、设备标识。
	MsgServer      MsgKey = "server.label"
	MsgServerDesc  MsgKey = "server.desc"
	MsgServerPh    MsgKey = "server.placeholder"
	MsgToken       MsgKey = "token.label"
	MsgTokenDesc   MsgKey = "token.desc"
	MsgTokenPlain  MsgKey = "token.plain"
	MsgTokenReveal MsgKey = "token.reveal"
	MsgTokenHide   MsgKey = "token.hide"
	MsgTokenLocked MsgKey = "token.lockedValue"
	MsgDevice      MsgKey = "device.label"
	MsgDeviceDesc  MsgKey = "device.desc"

	// 采集节奏：三个间隔卡片 + 拉取间隔 + 日志级别。
	MsgActive       MsgKey = "active.label"
	MsgActiveDesc   MsgKey = "active.desc"
	MsgIdle         MsgKey = "idle.label"
	MsgIdleDesc     MsgKey = "idle.desc"
	MsgDeepIdle     MsgKey = "deepIdle.label"
	MsgDeepIdleDesc MsgKey = "deepIdle.desc"
	MsgPoll         MsgKey = "poll.label"
	MsgPollDesc     MsgKey = "poll.desc"
	MsgPollReadout  MsgKey = "poll.readout"
	MsgLogLevel     MsgKey = "logLevel.label"
	MsgLogLevelDesc MsgKey = "logLevel.desc"
	MsgUnitSeconds  MsgKey = "unit.seconds"
	MsgUnitMinute   MsgKey = "unit.minute"

	// 危险区。
	MsgResetDefaults     MsgKey = "danger.reset"
	MsgResetDefaultsDesc MsgKey = "danger.resetDesc"
	MsgResetConfirm      MsgKey = "danger.resetConfirm"
	MsgResetAction       MsgKey = "danger.resetAction"

	// 固定字段。
	MsgLockedByEnv  MsgKey = "locked.env"
	MsgLockedByFlag MsgKey = "locked.flag"
	MsgLockedByBoth MsgKey = "locked.both"

	// 操作与结果。
	MsgTest                 MsgKey = "action.test"
	MsgTestShort            MsgKey = "action.testShort"
	MsgTesting              MsgKey = "action.testing"
	MsgSave                 MsgKey = "action.save"
	MsgLanguage             MsgKey = "action.language"
	MsgTestOK               MsgKey = "toast.testOK"
	MsgTestOKStatus         MsgKey = "toast.testOKStatus"
	MsgTestHealth           MsgKey = "toast.testHealth"
	MsgTestHealthErr        MsgKey = "toast.testHealthErr"
	MsgTestAuth             MsgKey = "toast.testAuth"
	MsgTestStatusErr        MsgKey = "toast.testStatusErr"
	MsgTestBadInput         MsgKey = "toast.testBadInput"
	MsgErrDNS               MsgKey = "error.dns"
	MsgErrConnectionRefused MsgKey = "error.connectionRefused"
	MsgErrTimeout           MsgKey = "error.timeout"
	MsgErrTLS               MsgKey = "error.tls"
	MsgErrServer            MsgKey = "error.server"
	MsgErrStorage           MsgKey = "error.storage"
	MsgErrContract          MsgKey = "error.contract"
	MsgSaveOK               MsgKey = "toast.saveOK"
	MsgSaveFailed           MsgKey = "toast.saveFailed"
	MsgResetDone            MsgKey = "toast.resetDone"
	MsgReadFormErr          MsgKey = "toast.readForm"

	// 校验错误：说清下一步。
	MsgErrServerRequired   MsgKey = "err.serverRequired"
	MsgErrTokenRequired    MsgKey = "err.tokenRequired"
	MsgErrServerURL        MsgKey = "err.serverURL"
	MsgErrDeviceRequired   MsgKey = "err.deviceRequired"
	MsgErrIntervalInteger  MsgKey = "err.intervalInteger"
	MsgErrIntervalPositive MsgKey = "err.intervalPositive"
	MsgErrIntervalOrder    MsgKey = "err.intervalOrder"
	MsgErrActiveTooSmall   MsgKey = "err.activeTooSmall"
	MsgErrLogLevel         MsgKey = "err.logLevel"
	MsgErrConfigInvalid    MsgKey = "err.configInvalid"
	MsgErrSaveFile         MsgKey = "err.saveFile"
)

// dictionaries 是全部文案。
//
// 两份字典的键集合必须完全一致（TestDictionariesMatch 检查）：
// 漏翻时回退中文，避免窗口上出现空文本。
var dictionaries = map[Lang]map[MsgKey]string{
	LangZH: {
		MsgTitle: "注意力网关设置",

		MsgStatusWaiting:                "等待首次通信",
		MsgStatusDetail:                 "%s · 最近上报 %s",
		MsgStatusDetailNoDev:            "尚未收到信号 · 最近上报 %s",
		MsgStatusDevices:                "%d 台设备",
		MsgStatusDevicesMany:            "%d 台设备",
		MsgStatusLastReport:             "%s",
		MsgStatusLastReportS:            "%s 秒前",
		MsgStatusLastReportM:            "%s 分钟前",
		MsgStatusLastReportH:            "%s 小时前",
		MsgStatusNever:                  "从未",
		MsgStatusSpool:                  "本地缓存 %d 条",
		MsgStatusSpoolEmpty:             "缓存为空",
		MsgStatusConnecting:             "测试中…",
		MsgRequiredMissing:              "还缺：%s。填齐后点「保存」，也可以先点「测试」。",
		MsgRequiredReady:                "必填项已齐。填写或修改后点「保存」生效；也可以先点「测试」。",
		MsgNextUnconfigured:             "下一步：填写%s，然后点「保存」。",
		MsgNextUnconfiguredGeneric:      "下一步：必填项已填好，点「保存」生效。",
		MsgNextWaiting:                  "下一步：配置已生效，正在等待第一次通信；可以关闭窗口，客户端会继续在托盘运行。",
		MsgNextDisconnectedToken:        "下一步：重点检查「访问凭证」；重新粘贴后点「测试」，通过后再保存。",
		MsgNextDisconnectedAddress:      "下一步：重点检查「网关地址」、端口和防火墙；改完后点「测试」。",
		MsgNextDisconnectedServer:       "下一步：客户端配置不像主要问题；请检查网关服务是否正常运行，恢复后点「测试」。",
		MsgNextStale:                    "下一步：客户端能连上网关，但最近没有成功上报；刚唤醒可等一个周期，否则检查电脑是否休眠或客户端是否被暂停。",
		MsgNextOK:                       "一切正常；可以关闭窗口，客户端会继续在托盘运行。",
		MsgTrayTitle:                    "注意力网关",
		MsgTrayUnconfigured:             "未配置",
		MsgTrayDisconnected:             "连不上网关",
		MsgTrayStale:                    "已连接，最近未上报",
		MsgTrayOK:                       "已连接，上报正常",
		MsgTrayLastReport:               "最近上报",
		MsgContributionLoading:          "本机贡献：正在读取网关解释…",
		MsgContributionOldGateway:       "本机贡献：旧版网关未提供解释",
		MsgContributionNoDevice:         "你这台机器目前没有影响判断 · 网关没有本机信号",
		MsgContributionNotInfluencing:   "你这台机器目前没有影响判断 · %s",
		MsgContributionInfluencing:      "本机参与判断 · 权重 %d%% · %s",
		MsgTrayContributionNone:         "权重：0，未参与",
		MsgTrayContributionWeight:       "权重：%d%%",
		MsgContributionReasonPrimary:    "决定当前状态",
		MsgContributionReasonMeeting:    "触发会议覆盖",
		MsgContributionReasonFocus:      "触发专注覆盖",
		MsgContributionReasonSleeping:   "睡眠兜底依据",
		MsgContributionReasonAbsence:    "离开判断证据",
		MsgContributionReasonSupporting: "参与置信度融合",
		MsgContributionReasonStale:      "信号过旧，未参与",
		MsgContributionReasonInvalid:    "信号损坏，未参与",
		MsgContributionReasonUnknown:    "网关未说明原因",

		MsgGroupConnection:    "必填：连接",
		MsgGroupConnectionDsc: "第一次使用最少确认网关地址、填访问凭证；设备标识通常已自动填好。下面的采集节奏是可选的。",
		MsgGroupCadence:       "可选：采集节奏",
		MsgGroupCadenceDsc:    "这些都有默认值，不改也能用。只有想更省电或更及时时再调；越慢越省电，但网关对你的状态判断越滞后。",
		MsgGroupDanger:        "危险区",
		MsgGroupDangerDsc:     "这里的操作会覆盖你当前的设置，且不能撤销。",

		MsgServer:      "网关地址",
		MsgServerDesc:  "客户端的信号发到这里。自建时通常是 http://127.0.0.1:8787。",
		MsgServerPh:    "http://192.168.1.10:8787",
		MsgToken:       "访问凭证",
		MsgTokenDesc:   "网关用来识别你的 bearer token，在网关的配置里设置。",
		MsgTokenPlain:  "凭证以明文保存在本机配置文件中，请确保这台电脑的账户可信。",
		MsgTokenReveal: "显示凭证",
		MsgTokenHide:   "隐藏凭证",
		MsgTokenLocked: "（已设置）",
		MsgDevice:      "设备标识",
		MsgDeviceDesc:  "网关按这个名字区分你的多台电脑。换名字会被当成一台新设备。",

		MsgActive:       "活动时",
		MsgActiveDesc:   "你在用电脑时多久上报一次。放大到 5 秒以内会明显增加耗电。",
		MsgIdle:         "空闲时",
		MsgIdleDesc:     "一段时间没动键鼠后放慢上报，省电。",
		MsgDeepIdle:     "离开后",
		MsgDeepIdleDesc: "长时间没动静（比如下班、睡觉）时最慢的上报节奏。",
		MsgPoll:         "通知拉取间隔",
		MsgPollDesc:     "多久问一次网关有没有要投递的通知。越短越及时，也越费流量。",
		MsgPollReadout:  "%s 秒",
		MsgLogLevel:     "日志级别",
		MsgLogLevelDesc: "排查问题时用 debug，平时用 info 就够。",
		MsgUnitSeconds:  "秒",
		MsgUnitMinute:   "分钟",

		MsgResetDefaults:     "恢复默认设置",
		MsgResetDefaultsDesc: "把上面所有设置换回出厂默认：网关地址变回本机 8787，三个上报间隔和拉取间隔也回到默认值。令牌和设备标识会保留。点按钮后再点「保存」才生效。",
		MsgResetConfirm:      "确定恢复默认设置吗？点「保存」后生效。",
		MsgResetAction:       "恢复默认",

		MsgLockedByEnv:  "由环境变量 %s 设置",
		MsgLockedByFlag: "由启动参数 %s 设置",
		MsgLockedByBoth: "由环境变量 %s 和启动参数 %s 设置",

		MsgTest:                 "测试连接",
		MsgTestShort:            "测试",
		MsgTesting:              "测试中…",
		MsgSave:                 "保存",
		MsgLanguage:             "界面语言",
		MsgTestOK:               "连接成功 · 网关 %d ms · 状态 %d ms",
		MsgTestOKStatus:         "连接成功，但状态接口返回 %d",
		MsgTestHealth:           "连不上网关（HTTP %d），请检查地址",
		MsgTestHealthErr:        "连不上网关，请检查地址和网络",
		MsgTestAuth:             "网关连上了，但凭证不被接受（HTTP %d）",
		MsgTestStatusErr:        "网关连上了，但状态接口没有响应",
		MsgTestBadInput:         "网关地址无效，应形如 http://192.168.1.10:8787",
		MsgErrDNS:               "无法解析网关主机名，请检查 IP/主机名、DNS 或 VPN",
		MsgErrConnectionRefused: "网关主机拒绝连接，请确认 server 已启动，并检查端口和防火墙",
		MsgErrTimeout:           "网关没有及时响应，请检查网络、防火墙或 server 负载",
		MsgErrTLS:               "安全连接失败；可信局域网可使用 http://，或修复网关证书",
		MsgErrServer:            "网关返回服务器错误（HTTP %d），请查看 server 日志",
		MsgErrStorage:           "网关数据库不可用，请检查磁盘空间和文件权限，然后重启网关",
		MsgErrContract:          "响应不像注意力网关，请检查是否填错服务或中间代理",
		MsgSaveOK:               "已保存并生效，无需重启",
		MsgSaveFailed:           "保存失败：%s",
		MsgResetDone:            "已填入默认值，点保存后生效",
		MsgReadFormErr:          "读取输入失败：%s",

		MsgErrServerRequired:   "请填写网关地址",
		MsgErrTokenRequired:    "请填写访问凭证",
		MsgErrServerURL:        "网关地址无效，应形如 http://192.168.1.10:8787",
		MsgErrDeviceRequired:   "请填写设备标识",
		MsgErrIntervalInteger:  "%s 请填整数秒",
		MsgErrIntervalPositive: "%s 必须大于 0",
		MsgErrIntervalOrder:    "上报节奏要由快到慢：活动 ≤ 空闲 ≤ 离开后",
		MsgErrActiveTooSmall:   "活动上报间隔不能小于 5 秒，否则太耗电",
		MsgErrLogLevel:         "日志级别无效，请选 debug / info / warn / error",
		MsgErrConfigInvalid:    "设置不完整：%s",
		MsgErrSaveFile:         "写入配置文件失败：%s",
	},
	LangEN: {
		MsgTitle: "Attention Gateway Settings",

		MsgStatusWaiting:                "Waiting for first contact",
		MsgStatusDetail:                 "%s · last report %s",
		MsgStatusDetailNoDev:            "No signals yet · last report %s",
		MsgStatusDevices:                "%d device",
		MsgStatusDevicesMany:            "%d devices",
		MsgStatusLastReport:             "%s",
		MsgStatusLastReportS:            "%s s ago",
		MsgStatusLastReportM:            "%s min ago",
		MsgStatusLastReportH:            "%s h ago",
		MsgStatusNever:                  "never",
		MsgStatusSpool:                  "%d queued locally",
		MsgStatusSpoolEmpty:             "nothing queued",
		MsgStatusConnecting:             "Testing…",
		MsgRequiredMissing:              "Missing: %s. Fill these in and click Save, or Test first.",
		MsgRequiredReady:                "Required items are complete. Click Save after changing them, or Test first.",
		MsgNextUnconfigured:             "Next: fill in %s, then click Save.",
		MsgNextUnconfiguredGeneric:      "Next: the required items are filled in. Click Save to apply them.",
		MsgNextWaiting:                  "Next: the settings are active and the first contact is pending. You can close this window; the client keeps running in the tray.",
		MsgNextDisconnectedToken:        "Next: check the access token first; paste it again, click Test, then Save once it passes.",
		MsgNextDisconnectedAddress:      "Next: check the gateway URL, port, and firewall first; after changing them, click Test.",
		MsgNextDisconnectedServer:       "Next: the client settings do not look like the main problem. Check that the gateway service is healthy, then click Test.",
		MsgNextStale:                    "Next: the client can reach the gateway but has not reported recently. After wake-up, wait one cadence; otherwise check sleep or whether the client is paused.",
		MsgNextOK:                       "Everything is normal. You can close this window; the client keeps running in the tray.",
		MsgTrayTitle:                    "Attention Gateway",
		MsgTrayUnconfigured:             "Not configured",
		MsgTrayDisconnected:             "Gateway unreachable",
		MsgTrayStale:                    "Connected, no recent report",
		MsgTrayOK:                       "Connected, reporting normally",
		MsgTrayLastReport:               "Last report",
		MsgContributionLoading:          "This device: reading the gateway explanation…",
		MsgContributionOldGateway:       "This device: the older gateway provides no explanation",
		MsgContributionNoDevice:         "This device is not influencing the decision · the gateway has no signal from it",
		MsgContributionNotInfluencing:   "This device is not influencing the decision · %s",
		MsgContributionInfluencing:      "This device participates in the decision · weight %d%% · %s",
		MsgTrayContributionNone:         "Weight: 0, excluded",
		MsgTrayContributionWeight:       "Weight: %d%%",
		MsgContributionReasonPrimary:    "decides the current state",
		MsgContributionReasonMeeting:    "triggers the meeting override",
		MsgContributionReasonFocus:      "triggers the focus override",
		MsgContributionReasonSleeping:   "sleep fallback evidence",
		MsgContributionReasonAbsence:    "evidence that you are away",
		MsgContributionReasonSupporting: "contributes to confidence",
		MsgContributionReasonStale:      "stale signal, excluded",
		MsgContributionReasonInvalid:    "invalid signal, excluded",
		MsgContributionReasonUnknown:    "role not explained by the gateway",

		MsgGroupConnection:    "Required: connection",
		MsgGroupConnectionDsc: "For first use, confirm the gateway URL and enter the access token. The device ID is usually filled in already. Cadence below is optional.",
		MsgGroupCadence:       "Optional: cadence",
		MsgGroupCadenceDsc:    "These all have defaults and do not need changing. Adjust them only for battery life or timeliness; slower makes the gateway lag behind you.",
		MsgGroupDanger:        "Danger zone",
		MsgGroupDangerDsc:     "These actions replace your current settings and cannot be undone.",

		MsgServer:      "Gateway URL",
		MsgServerDesc:  "Where this client sends signals. Self-hosted, it is usually http://127.0.0.1:8787.",
		MsgServerPh:    "http://192.168.1.10:8787",
		MsgToken:       "Access token",
		MsgTokenDesc:   "The bearer token the gateway uses to recognise you, set in its config.",
		MsgTokenPlain:  "The token is stored in plain text in this machine's config file. Make sure this Windows account is trusted.",
		MsgTokenReveal: "Show token",
		MsgTokenHide:   "Hide token",
		MsgTokenLocked: "(set)",
		MsgDevice:      "Device ID",
		MsgDeviceDesc:  "The gateway tells your computers apart by this name. Renaming it appears as a new device.",

		MsgActive:       "Active",
		MsgActiveDesc:   "How often to report while you are using the computer. Below 5 s drains the battery.",
		MsgIdle:         "Idle",
		MsgIdleDesc:     "Slow down after a while without keyboard or mouse, to save power.",
		MsgDeepIdle:     "Away",
		MsgDeepIdleDesc: "The slowest pace after a long silence, like leaving the desk for the night.",
		MsgPoll:         "Notification poll interval",
		MsgPollDesc:     "How often to ask the gateway for notifications. Shorter is more timely, and uses more data.",
		MsgPollReadout:  "%s s",
		MsgLogLevel:     "Log level",
		MsgLogLevelDesc: "Use debug while troubleshooting; info is enough day to day.",
		MsgUnitSeconds:  "s",
		MsgUnitMinute:   "min",

		MsgResetDefaults:     "Restore defaults",
		MsgResetDefaultsDesc: "Puts every setting above back to the factory value: the gateway URL returns to localhost 8787, and the report and poll intervals to their defaults. The token and device ID stay. Click Save afterwards to apply.",
		MsgResetConfirm:      "Restore all defaults? They apply once you click Save.",
		MsgResetAction:       "Restore defaults",

		MsgLockedByEnv:  "Set by the %s environment variable",
		MsgLockedByFlag: "Set by the %s command-line flag",
		MsgLockedByBoth: "Set by the %s environment variable and the %s flag",

		MsgTest:                 "Test connection",
		MsgTestShort:            "Test",
		MsgTesting:              "Testing…",
		MsgSave:                 "Save",
		MsgLanguage:             "Language",
		MsgTestOK:               "Connected · gateway %d ms · status %d ms",
		MsgTestOKStatus:         "Connected, but the status endpoint returned %d",
		MsgTestHealth:           "Cannot reach the gateway (HTTP %d). Check the URL.",
		MsgTestHealthErr:        "Cannot reach the gateway. Check the URL and your network.",
		MsgTestAuth:             "Reached the gateway, but it rejected the token (HTTP %d)",
		MsgTestStatusErr:        "Reached the gateway, but the status endpoint did not answer",
		MsgTestBadInput:         "Invalid gateway URL. It should look like http://192.168.1.10:8787",
		MsgErrDNS:               "Cannot resolve the gateway host name; check the IP/host name, DNS, or VPN",
		MsgErrConnectionRefused: "The gateway host refused the connection; check that the server is running and the port/firewall is open",
		MsgErrTimeout:           "The gateway did not answer in time; check the network, firewall, or server load",
		MsgErrTLS:               "The secure connection failed; on a trusted LAN use http://, or fix the gateway certificate",
		MsgErrServer:            "The gateway returned a server error (HTTP %d); check the server logs",
		MsgErrStorage:           "The gateway database is unavailable; check disk space and file permissions, then restart the gateway",
		MsgErrContract:          "The response does not look like Attention Gateway; check for a wrong service or proxy",
		MsgSaveOK:               "Saved and applied, no restart needed",
		MsgSaveFailed:           "Could not save: %s",
		MsgResetDone:            "Defaults filled in; click Save to apply",
		MsgReadFormErr:          "Could not read the form: %s",

		MsgErrServerRequired:   "Enter the gateway URL",
		MsgErrTokenRequired:    "Enter the access token",
		MsgErrServerURL:        "Invalid gateway URL. It should look like http://192.168.1.10:8787",
		MsgErrDeviceRequired:   "Enter a device ID",
		MsgErrIntervalInteger:  "%s must be a whole number of seconds",
		MsgErrIntervalPositive: "%s must be greater than 0",
		MsgErrIntervalOrder:    "Intervals must go from fast to slow: active ≤ idle ≤ away",
		MsgErrActiveTooSmall:   "The active interval cannot be under 5 seconds, it drains the battery",
		MsgErrLogLevel:         "Invalid log level; choose debug / info / warn / error",
		MsgErrConfigInvalid:    "Incomplete settings: %s",
		MsgErrSaveFile:         "Could not write the config file: %s",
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

// Has 报告当前语言是否有该 key 的翻译。
func Has(lang Lang, key MsgKey) bool {
	_, ok := dictionaries[NormalizeLang(string(lang))][key]
	return ok
}

// NoPlural 让英文的设备数在 1 台时用单数。
func deviceCountText(lang Lang, n int) string {
	if NormalizeLang(string(lang)) == LangEN && n == 1 {
		return T(lang, MsgStatusDevices, n)
	}
	return T(lang, MsgStatusDevicesMany, n)
}

// joinList 用中文顿号或英文逗号连接列表。
func joinList(lang Lang, items []string) string {
	if NormalizeLang(string(lang)) == LangEN {
		return strings.Join(items, ", ")
	}
	return strings.Join(items, "、")
}
