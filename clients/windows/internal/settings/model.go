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

// Draft 是窗口上一屏可编辑的值。
//
// 数字保持字符串：用户可能输错，校验要在「保存」时给出可读的提示，
// 而不是读控件时就把窗口状态弄坏；Slider 的另一侧再用数字信号绑定。
type Draft struct {
	ServerURL string
	Token     string
	DeviceID  string
	Active    string
	Idle      string
	DeepIdle  string
	Poll      string
	LogLevel  string
	ShowToken bool
	Language  Lang
}

// DraftFromConfig 把运行配置转成窗口草稿。
func DraftFromConfig(cfg config.Config) Draft {
	return Draft{
		ServerURL: cfg.ServerURL,
		Token:     cfg.Token,
		DeviceID:  cfg.DeviceID,
		Active:    secondsString(cfg.ActiveInterval),
		Idle:      secondsString(cfg.IdleInterval),
		DeepIdle:  secondsString(cfg.DeepIdleInterval),
		Poll:      secondsString(cfg.PollInterval),
		LogLevel:  cfg.LogLevel,
		Language:  NormalizeLang(cfg.Language),
	}
}

// secondsString 把时长显示成整秒（界面只接受整数秒）。
func secondsString(d time.Duration) string {
	return strconv.FormatInt(int64(math.Round(d.Seconds())), 10)
}

// LogLevels 是日志级别 Segmented control 的顺序。
var LogLevels = []string{"debug", "info", "warn", "error"}

// Interval 是一个上报间隔在界面上的取值范围（秒）：
// Slider 的下限、上限与步进。上限取「用户大概会用到的最慢一档」，
// 不是配置校验的上限（配置本身不限）。
type Interval struct {
	Min  float64
	Max  float64
	Step float64
}

// 三个上报间隔各自的范围。
var (
	IntervalActive   = Interval{Min: 5, Max: 120, Step: 5}
	IntervalIdle     = Interval{Min: 10, Max: 600, Step: 10}
	IntervalDeepIdle = Interval{Min: 60, Max: 1800, Step: 30}
)

// Range 返回某个间隔字段的范围。
func Range(f Field) (Interval, bool) {
	switch f {
	case FieldActive:
		return IntervalActive, true
	case FieldIdle:
		return IntervalIdle, true
	case FieldDeepIdle:
		return IntervalDeepIdle, true
	case FieldPoll:
		return Interval{Min: 5, Max: 300, Step: 5}, true
	default:
		return Interval{}, false
	}
}

// snap 把值对齐到步进，并夹在范围内（Slider 拖动时按钮两侧都走得通）。
func (iv Interval) snap(v float64) float64 {
	if iv.Step <= 0 {
		return v
	}
	v = math.Round(v/iv.Step) * iv.Step
	if v < iv.Min {
		v = iv.Min
	}
	if v > iv.Max {
		v = iv.Max
	}
	return v
}

// logLevelIndex 返回级别在 LogLevels 里的下标（未知按 info）。
func logLevelIndex(level string) int {
	for i, v := range LogLevels {
		if v == strings.ToLower(strings.TrimSpace(level)) {
			return i
		}
	}
	return 1
}

// ValidationError 是可以直接展示给用户的校验错误。
//
// Key 是文案 key；HasField 时第一个格式化参数是该字段的标题（按当前界面语言翻译）。
type ValidationError struct {
	Key      MsgKey
	HasField bool
	Field    Field
	Args     []any
}

// Field 是会被校验的输入项（标题文案与启动参数名）。
type Field int

// 可校验的字段：网关地址、凭证（不校验内容）、设备标识、四个间隔。
const (
	FieldServer Field = iota
	FieldToken
	FieldDevice
	FieldActive
	FieldIdle
	FieldDeepIdle
	FieldPoll
	FieldLogLevel
)

// Error 返回中文错误，日志和 %v 用。
func (e *ValidationError) Error() string { return e.Message(LangZH) }

// Message 按指定语言渲染错误。
func (e *ValidationError) Message(lang Lang) string {
	args := make([]any, 0, len(e.Args)+1)
	if e.HasField {
		args = append(args, fieldTitle(lang, e.Field))
	}
	args = append(args, e.Args...)
	return T(lang, e.Key, args...)
}

// fieldTitle 返回字段在窗口上的标题。
func fieldTitle(lang Lang, f Field) string {
	switch f {
	case FieldServer:
		return T(lang, MsgServer)
	case FieldToken:
		return T(lang, MsgToken)
	case FieldDevice:
		return T(lang, MsgDevice)
	case FieldActive:
		return T(lang, MsgActive)
	case FieldIdle:
		return T(lang, MsgIdle)
	case FieldDeepIdle:
		return T(lang, MsgDeepIdle)
	case FieldPoll:
		return T(lang, MsgPoll)
	case FieldLogLevel:
		return T(lang, MsgLogLevel)
	default:
		return ""
	}
}

// ErrorMessage 把任意错误渲染成当前语言的可展示文本。
func ErrorMessage(lang Lang, err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Message(lang)
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// BuildConfig 把窗口草稿合并进 base（非界面字段沿用当前生效配置），并做校验。
func BuildConfig(d Draft, base config.Config) (config.Config, error) {
	cfg := base
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(d.ServerURL), "/")
	cfg.Token = strings.TrimSpace(d.Token)
	cfg.DeviceID = strings.TrimSpace(d.DeviceID)
	cfg.Language = string(NormalizeLang(string(d.Language)))

	if cfg.ServerURL == "" {
		return cfg, &ValidationError{Key: MsgErrServerRequired, Field: FieldServer}
	}
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cfg, &ValidationError{Key: MsgErrServerURL, Field: FieldServer}
	}
	if cfg.Token == "" {
		return cfg, &ValidationError{Key: MsgErrTokenRequired, Field: FieldToken}
	}
	if cfg.DeviceID == "" {
		return cfg, &ValidationError{Key: MsgErrDeviceRequired, Field: FieldDevice}
	}

	intervals := []struct {
		field Field
		text  string
		dst   *time.Duration
	}{
		{FieldActive, d.Active, &cfg.ActiveInterval},
		{FieldIdle, d.Idle, &cfg.IdleInterval},
		{FieldDeepIdle, d.DeepIdle, &cfg.DeepIdleInterval},
		{FieldPoll, d.Poll, &cfg.PollInterval},
	}
	for _, item := range intervals {
		dur, err := parseSeconds(item.text, item.field)
		if err != nil {
			return cfg, err
		}
		*item.dst = dur
	}

	if !(cfg.ActiveInterval <= cfg.IdleInterval && cfg.IdleInterval <= cfg.DeepIdleInterval) {
		return cfg, &ValidationError{Key: MsgErrIntervalOrder}
	}
	if cfg.ActiveInterval < 5*time.Second {
		return cfg, &ValidationError{Key: MsgErrActiveTooSmall, Field: FieldActive}
	}
	if !validLogLevel(d.LogLevel) {
		return cfg, &ValidationError{Key: MsgErrLogLevel, Field: FieldLogLevel}
	}
	cfg.LogLevel = strings.ToLower(strings.TrimSpace(d.LogLevel))

	// config.Validate 兜底（例如 spool 路径等非界面字段被外部配置写坏）。
	if err := cfg.Validate(); err != nil {
		return cfg, &ValidationError{Key: MsgErrConfigInvalid, Args: []any{err.Error()}}
	}
	return cfg, nil
}

func validLogLevel(level string) bool {
	_, ok := config.ParseLogLevel(level)
	return ok && strings.TrimSpace(level) != ""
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
