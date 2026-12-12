package settings

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	gatewayapi "github.com/attention-gateway/client-windows/internal/api"
	"github.com/attention-gateway/client-windows/internal/config"
)

// Status 是状态条要展示的运行时信息。
type Status struct {
	Connected  bool
	LastReport time.Time
	SpoolCount int
	// Devices 是网关上报过的设备数（0 表示本机还没在网关留下信号）。
	Devices   int
	LastError string
	// LastErrorKind 是统一错误语义，用来把「连不上」映射到应检查的配置项。
	LastErrorKind gatewayapi.ErrorKind
	// Contribution 是网关对本机参与 presence 判断的解释。
	// 它与 WebUI 使用同一判定：有本机条目且 weight > 0 才算参与。
	Contribution Contribution
}

// StatusSource 抽象运行时状态，main 用 reporter / spool / api 拼出来。
type StatusSource interface {
	Status() Status
}

// ControllerOptions 是 Controller 的构造参数。
type ControllerOptions struct {
	Store  *config.Store
	Status StatusSource
	Tester ConnTester
}

// envNames 把配置键映射到环境变量名，用于「由环境变量 X 设置」的提示。
var envNames = map[string]string{
	config.KeyServerURL: config.EnvServerURL,
	config.KeyToken:     config.EnvToken,
	config.KeyDeviceID:  config.EnvDeviceID,
	config.KeySpoolPath: config.EnvSpoolPath,
}

// flagNames 把配置键映射到启动参数名，用于「由启动参数 X 设置」的提示。
var flagNames = map[string]string{
	config.KeyServerURL:         "-server",
	config.KeyToken:             "-token",
	config.KeyDeviceID:          "-device-id",
	config.KeySpoolPath:         "-spool",
	config.KeySpoolMax:          "-spool-max",
	config.KeyActiveInterval:    "-active-interval",
	config.KeyIdleInterval:      "-idle-interval",
	config.KeyDeepIdleInterval:  "-deep-idle-interval",
	config.KeyDeepIdleThreshold: "-deep-idle-threshold",
	config.KeyInputActiveWindow: "-input-window",
	config.KeyPollInterval:      "-poll-interval",
	config.KeyHTTPTimeout:       "-http-timeout",
	config.KeyLogLevel:          "-log-level",
	config.KeyLogFile:           "-log-file",
}

// guiKeys 把窗口上可编辑的输入项和配置键对应起来。
var guiKeys = []struct {
	Field Field
	Key   string
}{
	{FieldServer, config.KeyServerURL},
	{FieldToken, config.KeyToken},
	{FieldDevice, config.KeyDeviceID},
	{FieldActive, config.KeyActiveInterval},
	{FieldIdle, config.KeyIdleInterval},
	{FieldDeepIdle, config.KeyDeepIdleInterval},
	{FieldPoll, config.KeyPollInterval},
	{FieldLogLevel, config.KeyLogLevel},
}

// Controller 把「窗口草稿」和「config.Store / 连接测试 / 运行时状态」连起来。
//
// 它不依赖 MyGo 或 Win32：窗口层只负责把信号和草稿绑到控件上，
// 这里的逻辑（保存、校验、固定字段、状态条文案）全部可以单元测试。
type Controller struct {
	store  *config.Store
	status StatusSource
	tester ConnTester

	mu    sync.RWMutex
	lang  Lang
	locks map[string]LockInfo
}

// NewController 构造 Controller。
func NewController(opts ControllerOptions) (*Controller, error) {
	if opts.Store == nil {
		return nil, errors.New("settings: config store is required")
	}
	if opts.Tester == nil {
		return nil, errors.New("settings: connection tester is required")
	}
	return &Controller{
		store:  opts.Store,
		status: opts.Status,
		tester: opts.Tester,
		lang:   NormalizeLang(opts.Store.Get().Language),
	}, nil
}

// Language 返回当前界面语言。
func (c *Controller) Language() Lang {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lang
}

// SetLanguage 切换界面语言（只影响窗口；持久化在点「保存」时发生）。
func (c *Controller) SetLanguage(l Lang) {
	c.mu.Lock()
	c.lang = NormalizeLang(string(l))
	c.mu.Unlock()
}

// Draft 返回当前生效配置对应的窗口草稿。
func (c *Controller) Draft() Draft { return DraftFromConfig(c.store.Get()) }

// Defaults 返回默认配置对应的草稿（「恢复默认」用；语言保持当前选择）。
func (c *Controller) Defaults() Draft {
	d := DraftFromConfig(config.Default())
	// 界面文案承诺令牌和设备标识会保留；否则用户点一次「恢复默认」
	// 就会被新的必填校验挡住，还得重新找凭证。
	current := c.Draft()
	d.Token = current.Token
	d.DeviceID = current.DeviceID
	d.Language = c.Language()
	return d
}

// Save 校验草稿并写入配置文件，同时更新生效配置（热更新）。
func (c *Controller) Save(d Draft) (config.Config, error) {
	cfg, err := BuildConfig(d, c.store.Get())
	if err != nil {
		return config.Config{}, err
	}
	eff, err := c.store.Save(cfg)
	if err != nil {
		return config.Config{}, &ValidationError{Key: MsgErrSaveFile, Args: []any{err.Error()}}
	}
	c.SetLanguage(NormalizeLang(string(d.Language)))
	return eff, nil
}

// Test 用草稿里（可能还没保存）的网关地址和凭证测连接。
func (c *Controller) Test(ctx context.Context, d Draft) ConnResult {
	return c.tester.Test(ctx, d.ServerURL, d.Token)
}

// Status 返回运行时状态；没有注入时返回零值。
func (c *Controller) Status() Status {
	if c.status == nil {
		return Status{}
	}
	return c.status.Status()
}

// ConfigPath 返回配置文件路径，用于「凭证明文保存」的提示。
func (c *Controller) ConfigPath() string { return c.store.Path() }

// LockedBy 返回某个输入项被什么固定的说明（按当前语言渲染）。
//
// envOnly/flagOnly 分别表示被环境变量/命令行固定；两者都没有时返回空串，
// 表示该项可以在窗口里编辑。main 启动后会调用 SetLockInfo 填入启动信息。
func (c *Controller) LockedBy(f Field, lang Lang) string {
	c.mu.RLock()
	info := c.locks
	c.mu.RUnlock()
	key, ok := fieldKey(f)
	if !ok {
		return ""
	}
	lock, ok := info[key]
	if !ok || (!lock.Env && !lock.Flag) {
		return ""
	}
	envName, hasEnv := envNames[key]
	flagName, hasFlag := flagNames[key]
	switch {
	case lock.Env && hasEnv && lock.Flag && hasFlag:
		return T(lang, MsgLockedByBoth, envName, flagName)
	case lock.Env && hasEnv:
		return T(lang, MsgLockedByEnv, envName)
	case lock.Flag && hasFlag:
		return T(lang, MsgLockedByFlag, flagName)
	default:
		return T(lang, MsgLockedByFlag, strings.TrimPrefix(flagName, "-"))
	}
}

// LockInfo 说明每个配置键是被环境变量还是命令行固定。
type LockInfo struct {
	Env  bool
	Flag bool
}

func fieldKey(f Field) (string, bool) {
	for _, item := range guiKeys {
		if item.Field == f {
			return item.Key, true
		}
	}
	return "", false
}

// SetLockInfo 记录启动时哪些字段被环境变量/命令行固定（main 在启动时填入）。
func (c *Controller) SetLockInfo(info map[string]LockInfo) {
	c.mu.Lock()
	c.locks = info
	c.mu.Unlock()
}

// StatusLine 把运行时状态渲染成状态条的两段文字：结论与细节。
//
// 结论必须和托盘使用同一个 ClassifyTray 判定；否则会出现托盘说
// 「未配置/久未上报」而设置窗口只说「未连接」的口径漂移。
func StatusLine(lang Lang, cfg config.Config, st Status, now time.Time) (conclusion string, detail string) {
	conclusion = trayStateText(lang, ClassifyTray(cfg, st, now))
	return conclusion, statusDetail(lang, st, now)
}

// statusDetail 返回状态条的细节文字（设备数 + 最近上报）。
func statusDetail(lang Lang, st Status, now time.Time) string {
	last := lastReportText(lang, st.LastReport, now)
	if st.Devices > 0 {
		return T(lang, MsgStatusDetail, deviceCountText(lang, st.Devices), last)
	}
	return T(lang, MsgStatusDetailNoDev, last)
}

// missingRequiredNames 返回必填但未填写的字段名，server/token/device 可以是草稿也可以是生效配置。
func missingRequiredNames(lang Lang, server, token, device string) []string {
	var missing []string
	if strings.TrimSpace(server) == "" {
		missing = append(missing, T(lang, MsgServer))
	}
	if strings.TrimSpace(token) == "" {
		missing = append(missing, T(lang, MsgToken))
	}
	if strings.TrimSpace(device) == "" {
		missing = append(missing, T(lang, MsgDevice))
	}
	return missing
}

// requiredProgressText 在连接卡片顶部告诉第一次使用的用户：最少还差哪几项。
func requiredProgressText(lang Lang, d Draft) string {
	missing := missingRequiredNames(lang, d.ServerURL, d.Token, d.DeviceID)
	if len(missing) == 0 {
		return T(lang, MsgRequiredReady)
	}
	return T(lang, MsgRequiredMissing, joinList(lang, missing))
}

// nextStepText 是状态条里的行动建议。它不说技术错误原文，而是把托盘状态
// 映射到用户下一步该检查哪一项。draft 用来区分「还没填」和「已填但还没保存」。
func nextStepText(lang Lang, cfg config.Config, draft Draft, st Status, now time.Time) string {
	switch ClassifyTray(cfg, st, now) {
	case TrayUnconfigured:
		missing := missingRequiredNames(lang, draft.ServerURL, draft.Token, draft.DeviceID)
		if len(missing) == 0 {
			return T(lang, MsgNextUnconfiguredGeneric)
		}
		return T(lang, MsgNextUnconfigured, joinList(lang, missing))
	case TrayWaiting:
		return T(lang, MsgNextWaiting)
	case TrayDisconnected:
		unauthorized := st.LastErrorKind == gatewayapi.ErrUnauthorized ||
			strings.Contains(st.LastError, "status 401") || strings.Contains(st.LastError, "status 403")
		if unauthorized {
			return T(lang, MsgNextDisconnectedToken)
		}
		if st.LastErrorKind == gatewayapi.ErrServer || st.LastErrorKind == gatewayapi.ErrStorage {
			return T(lang, MsgNextDisconnectedServer)
		}
		return T(lang, MsgNextDisconnectedAddress)
	case TrayStale:
		return T(lang, MsgNextStale)
	default:
		return T(lang, MsgNextOK)
	}
}

// contributionTextForState 在未配置时隐藏 presence 解释：此时它只会分散注意力。
func contributionTextForState(lang Lang, cfg config.Config, st Status, now time.Time) string {
	if ClassifyTray(cfg, st, now) == TrayUnconfigured || !st.Contribution.Fetched {
		// 「正在读取」如果一直显示，会在断连时变成永久的第二条噪音；
		// presence 解释只在真正读到结果后出现。
		return ""
	}
	return ContributionText(lang, st)
}

// SpoolText 返回缓存条数的文字。
func SpoolText(lang Lang, n int) string {
	if n == 0 {
		return T(lang, MsgStatusSpoolEmpty)
	}
	return T(lang, MsgStatusSpool, n)
}

// StatusColor 是状态条结论点的颜色语义。
type StatusColor int

// 状态条语义色。
const (
	StatusOk   StatusColor = iota // 正常
	StatusBad                     // 连接失败
	StatusIdle                    // 等待首次通信
	StatusWarn                    // 未配置或久未上报
)

// Color 返回结论对应的语义色。它只知道进程通信结果，不知道配置是否完整；
// 设置窗口应使用 statusColorForTray，以免和托盘状态漂移。
func (s Status) Color() StatusColor {
	switch {
	case s.Connected:
		return StatusOk
	case s.LastError != "":
		return StatusBad
	default:
		return StatusIdle
	}
}

// statusColorForTray 与托盘五态使用同一套视觉语义。
func statusColorForTray(state TrayState) StatusColor {
	switch state {
	case TrayOK:
		return StatusOk
	case TrayDisconnected:
		return StatusBad
	case TrayUnconfigured, TrayStale:
		return StatusWarn
	default:
		return StatusIdle
	}
}
