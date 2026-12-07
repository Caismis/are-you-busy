package settings

import (
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

// Field 是设置窗口里可编辑的一项。顺序决定布局里行的顺序。
type Field int

const (
	FieldServer Field = iota
	FieldToken
	FieldDevice
	FieldActive
	FieldIdle
	FieldDeepIdle
	FieldPoll
	FieldLogLevel
	FieldLanguage

	fieldCount = int(FieldLanguage) + 1
)

// Valid 报告字段下标是否合法。
func (f Field) Valid() bool { return f >= 0 && f < FieldLanguage+1 }

// Control 返回该字段控件（Edit / ComboBox）的 ID。
func (f Field) Control() ControlID { return ControlFieldBase + ControlID(f) }

// LabelControl 返回该字段左侧文字标签（Static）的 ID。
func (f Field) LabelControl() ControlID { return ControlLabelBase + ControlID(f) }

// LabelKey 返回字段名文案的 key。
func (f Field) LabelKey() MsgKey {
	switch f {
	case FieldServer:
		return MsgLabelServer
	case FieldToken:
		return MsgLabelToken
	case FieldDevice:
		return MsgLabelDevice
	case FieldActive:
		return MsgLabelActive
	case FieldIdle:
		return MsgLabelIdle
	case FieldDeepIdle:
		return MsgLabelDeepIdle
	case FieldPoll:
		return MsgLabelPoll
	case FieldLogLevel:
		return MsgLabelLogLevel
	case FieldLanguage:
		return MsgLabelLanguage
	default:
		return ""
	}
}

// GUIKeys 返回设置窗口可编辑字段对应的 config 键名，用于判断覆盖项。
func GUIKeys() []struct {
	Field Field
	Key   string
} {
	return []struct {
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
}

// ControlID 是 Win32 控件的整数 ID（也用作 SetDlgItem 的键）。
type ControlID int32

const (
	// 下面两段用 Field 叠加：字段控件 100..，字段标签 200..
	ControlFieldBase ControlID = 100
	ControlLabelBase ControlID = 200

	ControlTokenNote  ControlID = 300
	ControlTestResult ControlID = 301
	ControlMessage    ControlID = 302
	ControlStatus     ControlID = 303

	ControlTestButton     ControlID = 400
	ControlSaveButton     ControlID = 401
	ControlDefaultsButton ControlID = 402
	ControlCancelButton   ControlID = 403
)

// LogLevels 是日志级别下拉框的顺序，值直接对应 config.LogLevel。
var LogLevels = []string{"debug", "info", "warn", "error"}

// Form 是窗口上的一屏输入值。
//
// 间隔字段保持字符串：用户可能输错，校验要在「保存/测试」时给出可读的提示，
// 而不是在读控件时就把窗口状态弄坏。
type Form struct {
	ServerURL       string
	Token           string
	DeviceID        string
	ActiveSeconds   string
	IdleSeconds     string
	DeepIdleSeconds string
	PollSeconds     string
	LogLevelIndex   int
	Language        Lang
}

// FormFromConfig 把运行配置转成窗口表单。
func FormFromConfig(cfg config.Config) Form {
	return Form{
		ServerURL:       cfg.ServerURL,
		Token:           cfg.Token,
		DeviceID:        cfg.DeviceID,
		ActiveSeconds:   secondsString(cfg.ActiveInterval),
		IdleSeconds:     secondsString(cfg.IdleInterval),
		DeepIdleSeconds: secondsString(cfg.DeepIdleInterval),
		PollSeconds:     secondsString(cfg.PollInterval),
		LogLevelIndex:   logLevelIndex(cfg.LogLevel),
		Language:        NormalizeLang(cfg.Language),
	}
}

// secondsString 把时长显示成整秒。
//
// 界面只接受整数秒；命令行传了 20.5s 这类值时四舍五入显示，
// 保存后配置会变成整数秒（文档里说明这一点）。
func secondsString(d time.Duration) string {
	return strconv.FormatInt(int64(math.Round(d.Seconds())), 10)
}

func logLevelIndex(level string) int {
	for i, v := range LogLevels {
		if v == strings.ToLower(strings.TrimSpace(level)) {
			return i
		}
	}
	return 1 // info
}

// fieldText / setFieldText 让读取/回填表单可以按字段循环。
func fieldText(form Form, f Field) string {
	switch f {
	case FieldServer:
		return form.ServerURL
	case FieldToken:
		return form.Token
	case FieldDevice:
		return form.DeviceID
	case FieldActive:
		return form.ActiveSeconds
	case FieldIdle:
		return form.IdleSeconds
	case FieldDeepIdle:
		return form.DeepIdleSeconds
	case FieldPoll:
		return form.PollSeconds
	default:
		return ""
	}
}

func setFieldText(form *Form, f Field, s string) {
	switch f {
	case FieldServer:
		form.ServerURL = s
	case FieldToken:
		form.Token = s
	case FieldDevice:
		form.DeviceID = s
	case FieldActive:
		form.ActiveSeconds = s
	case FieldIdle:
		form.IdleSeconds = s
	case FieldDeepIdle:
		form.DeepIdleSeconds = s
	case FieldPoll:
		form.PollSeconds = s
	}
}

// ValidationError 是可以直接展示给用户的校验错误。
//
// Key 是文案 key；HasField 时第一个格式化参数是字段名（按当前界面语言翻译）。
type ValidationError struct {
	Key      MsgKey
	HasField bool
	Field    Field
	Args     []any
}

// Error 返回中文错误，日志和 %v 用。
func (e *ValidationError) Error() string { return e.Message(LangZH) }

// Message 按指定语言渲染错误。
func (e *ValidationError) Message(lang Lang) string {
	args := make([]any, 0, len(e.Args)+1)
	if e.HasField {
		args = append(args, T(lang, e.Field.LabelKey()))
	}
	args = append(args, e.Args...)
	return T(lang, e.Key, args...)
}

// ErrorMessage 把任意错误渲染成当前语言的可展示文本。
func ErrorMessage(lang Lang, err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Message(lang)
	}
	return err.Error()
}

// BuildConfig 把表单合并进 base（非界面字段沿用当前生效配置），并做校验。
func BuildConfig(form Form, base config.Config) (config.Config, error) {
	cfg := base
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(form.ServerURL), "/")
	cfg.Token = strings.TrimSpace(form.Token)
	cfg.DeviceID = strings.TrimSpace(form.DeviceID)
	cfg.Language = string(NormalizeLang(string(form.Language)))

	if cfg.ServerURL == "" {
		return cfg, &ValidationError{Key: MsgErrServerRequired}
	}
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cfg, &ValidationError{Key: MsgErrServerURL}
	}
	if cfg.DeviceID == "" {
		return cfg, &ValidationError{Key: MsgErrDeviceRequired}
	}

	intervals := []struct {
		field Field
		text  string
		dst   *time.Duration
	}{
		{FieldActive, form.ActiveSeconds, &cfg.ActiveInterval},
		{FieldIdle, form.IdleSeconds, &cfg.IdleInterval},
		{FieldDeepIdle, form.DeepIdleSeconds, &cfg.DeepIdleInterval},
		{FieldPoll, form.PollSeconds, &cfg.PollInterval},
	}
	for _, item := range intervals {
		d, err := parseSeconds(item.text, item.field)
		if err != nil {
			return cfg, err
		}
		*item.dst = d
	}

	if !(cfg.ActiveInterval <= cfg.IdleInterval && cfg.IdleInterval <= cfg.DeepIdleInterval) {
		return cfg, &ValidationError{Key: MsgErrIntervalOrder}
	}
	if cfg.ActiveInterval < 5*time.Second {
		return cfg, &ValidationError{Key: MsgErrActiveTooSmall}
	}
	if form.LogLevelIndex < 0 || form.LogLevelIndex >= len(LogLevels) {
		return cfg, &ValidationError{Key: MsgErrLogLevel}
	}
	cfg.LogLevel = LogLevels[form.LogLevelIndex]

	// config.Validate 兜底（例如 spool 路径等非界面字段被外部配置写坏）。
	if err := cfg.Validate(); err != nil {
		return cfg, &ValidationError{Key: MsgErrConfigInvalid, Args: []any{err.Error()}}
	}
	return cfg, nil
}

// parseSeconds 解析正整数秒。
func parseSeconds(text string, field Field) (time.Duration, error) {
	s := strings.TrimSpace(text)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, &ValidationError{Key: MsgErrIntervalInteger, HasField: true, Field: field}
	}
	if n <= 0 {
		return 0, &ValidationError{Key: MsgErrIntervalPositive, HasField: true, Field: field}
	}
	return time.Duration(n) * time.Second, nil
}
