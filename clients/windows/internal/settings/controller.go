package settings

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

// Status 是设置窗口状态区要展示的运行时信息。
type Status struct {
	Connected  bool
	LastReport time.Time
	SpoolCount int
	LastError  string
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

// Controller 把「窗口表单」和「config.Store / 连接测试 / 运行时状态」连起来。
//
// 它不依赖 Win32，所有窗口逻辑都可以用 mock 测试；
// Win32 层只负责画控件、收发消息、把值读写到 Widgets 接口。
type Controller struct {
	store  *config.Store
	status StatusSource
	tester ConnTester

	mu   sync.RWMutex
	lang Lang
}

// NewController 构造 Controller。
func NewController(opts ControllerOptions) (*Controller, error) {
	if opts.Store == nil {
		return nil, errors.New("settings: config store is required")
	}
	if opts.Tester == nil {
		return nil, errors.New("settings: connection tester is required")
	}
	lang := NormalizeLang(opts.Store.Get().Language)
	return &Controller{store: opts.Store, status: opts.Status, tester: opts.Tester, lang: lang}, nil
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

// Form 返回当前生效配置对应的表单值。
func (c *Controller) Form() Form { return FormFromConfig(c.store.Get()) }

// Defaults 返回默认配置对应的表单值（「恢复默认」按钮用）。
func (c *Controller) Defaults() Form { return FormFromConfig(config.Default()) }

// Save 校验表单并写入配置文件，同时更新生效配置（热更新）。
func (c *Controller) Save(form Form) (config.Config, error) {
	cfg, err := BuildConfig(form, c.store.Get())
	if err != nil {
		return config.Config{}, err
	}
	eff, err := c.store.Save(cfg)
	if err != nil {
		return config.Config{}, &ValidationError{Key: MsgErrSaveFile, Args: []any{err.Error()}}
	}
	c.SetLanguage(NormalizeLang(string(form.Language)))
	return eff, nil
}

// Test 用表单里（可能还没保存）的 server / token 测连接。
func (c *Controller) Test(ctx context.Context, form Form) ConnResult {
	return c.tester.Test(ctx, form.ServerURL, form.Token)
}

// Status 返回运行时状态；没有注入时返回零值（界面显示「等待首次通信」）。
func (c *Controller) Status() Status {
	if c.status == nil {
		return Status{}
	}
	return c.status.Status()
}

// ConfigPath 返回配置文件路径，用于状态区和 token 明文提示。
func (c *Controller) ConfigPath() string { return c.store.Path() }

// OverrideFields 返回被环境变量/命令行固定、界面改不动的字段。
func (c *Controller) OverrideFields() []Field {
	ov := c.store.Overrides()
	var out []Field
	for _, item := range GUIKeys() {
		if ov.Has(item.Key) {
			out = append(out, item.Field)
		}
	}
	return out
}
