package config

import (
	"errors"
	"fmt"
	"sync"
)

// Store 保存当前生效的配置，支持原子替换和变更通知。
//
// 并发模型：
//   - Get 返回一份拷贝，调用方随便改都不会影响 Store；
//   - Save 在锁内重算生效配置、在锁外写文件（文件 IO 可能慢，不能阻塞读者）；
//   - 订阅者拿到的 channel 带 1 个缓冲：worker 正在处理上一条配置时，
//     新的配置会覆盖旧值而不是阻塞保存流程（配置只需要「最新值」）。
//
// 优先级仍然是 flag > env > file > default：Save 只覆盖配置文件视角，
// 被命令行/环境变量固定的字段会保持启动时的值，不会因为 GUI 保存而被改掉。
type Store struct {
	mu        sync.RWMutex
	saveMu    sync.Mutex // 串行化 Save：合并 + 写文件不能交叉
	path      string
	file      Config // 磁盘上的配置（叠加默认值后）
	fixed     Config // 启动时生效配置；只用于取 env/flag 固定字段的值
	overrides Overrides
	// envKeys / flagKeys 区分固定来源，供设置窗口显示「由环境变量 X 设置」。
	envKeys  map[string]bool
	flagKeys map[string]bool
	current  Config
	subs     []chan Config
}

// NewStore 构造 Store。
//
// file 是磁盘配置（LoadResult.File），effective 是合并后的生效配置，
// overrides 标记被 env/flag 固定的键。
func NewStore(path string, file, effective Config, overrides Overrides) *Store {
	s := NewStoreWithSources(path, file, effective, overrides, Overrides{}, overrides)
	return s
}

// NewStoreWithSources 是 NewStore 的完整版：分别给出被环境变量与被命令行固定的键，
// 设置窗口据此显示「由环境变量 AGW_TOKEN 设置」或「由启动参数 -token 设置」。
func NewStoreWithSources(path string, file, effective Config, overrides, envOnly, flagOverrides Overrides) *Store {
	ov := make(Overrides, len(overrides))
	for k, v := range overrides {
		ov[k] = v
	}
	envKeys := make(map[string]bool, len(envOnly))
	for k, v := range envOnly {
		envKeys[k] = v
	}
	flagKeys := make(map[string]bool, len(flagOverrides))
	for k, v := range flagOverrides {
		flagKeys[k] = v
	}
	return &Store{
		path:      path,
		file:      file,
		fixed:     effective,
		overrides: ov,
		envKeys:   envKeys,
		flagKeys:  flagKeys,
		current:   effective,
	}
}

// Get 返回当前生效配置的拷贝。
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// File 返回磁盘配置的拷贝（不含 env/flag 覆盖）。
func (s *Store) File() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.file
}

// Path 返回配置文件路径。
func (s *Store) Path() string { return s.path }

// Overrides 返回被环境变量/命令行固定的键。
//
// 返回的 map 在 Store 生命周期内只读；调用方不要修改。
func (s *Store) Overrides() Overrides { return s.overrides }

// Lock 说明某个字段是被环境变量、命令行，还是两者固定。
type Lock struct {
	Env  bool
	Flag bool
}

// Locks 返回每个被固定字段的来源。
//
// 设置窗口据此显示「由环境变量 AGW_TOKEN 设置」这类只读说明，
// 而不是一个改了也不生效的输入框。
func (s *Store) Locks() map[string]Lock {
	out := make(map[string]Lock, len(s.overrides))
	for key := range s.overrides {
		out[key] = Lock{Env: s.envKeys[key], Flag: s.flagKeys[key]}
	}
	return out
}

// Save 把设置窗口提交的配置写进配置文件，并原子地更新生效配置。
//
// form 是界面上看到的完整配置（非界面字段取自当前生效配置）；
// 实际写盘时只更新界面可编辑、且没有被 env/flag 固定的字段，
// 这样既不会把环境变量里的 token 抄进文件，也不会弄丢手工配置的高级字段。
func (s *Store) Save(form Config) (Config, error) {
	if s.path == "" {
		return Config{}, errors.New("config: no writable config file path")
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()
	next := s.file
	s.mu.RUnlock()

	if !s.overrides.Has(KeyServerURL) {
		next.ServerURL = form.ServerURL
	}
	if !s.overrides.Has(KeyToken) {
		next.Token = form.Token
	}
	if !s.overrides.Has(KeyDeviceID) {
		next.DeviceID = form.DeviceID
	}
	if !s.overrides.Has(KeyActiveInterval) {
		next.ActiveInterval = form.ActiveInterval
	}
	if !s.overrides.Has(KeyIdleInterval) {
		next.IdleInterval = form.IdleInterval
	}
	if !s.overrides.Has(KeyDeepIdleInterval) {
		next.DeepIdleInterval = form.DeepIdleInterval
	}
	if !s.overrides.Has(KeyPollInterval) {
		next.PollInterval = form.PollInterval
	}
	if !s.overrides.Has(KeyLogLevel) {
		next.LogLevel = form.LogLevel
	}
	// 界面语言没有对应的 env/flag，总是可以改。
	next.Language = NormalizeLanguage(form.Language)
	normalize(&next)
	if err := next.Validate(); err != nil {
		return Config{}, err
	}

	// 文件 IO 放在锁外：慢磁盘/杀毒软件不应卡住 Get。
	if err := SaveFile(s.path, next); err != nil {
		return Config{}, err
	}

	s.mu.Lock()
	s.file = next
	s.current = s.applyOverridesLocked(next)
	eff := s.current
	subs := append([]chan Config(nil), s.subs...)
	s.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- eff:
		default:
			// 订阅者还没消费上一条：直接丢弃旧值，保证它下次读到最新配置。
		}
	}
	return eff, nil
}

// Subscribe 订阅后续配置变更。
//
// 返回的 channel 会立即收到当前配置；取消函数会移除订阅并关闭 channel。
// 取消函数可以重复调用。
func (s *Store) Subscribe() (<-chan Config, func()) {
	ch := make(chan Config, 1)

	s.mu.Lock()
	s.subs = append(s.subs, ch)
	cur := s.current
	s.mu.Unlock()

	select {
	case ch <- cur:
	default:
	}

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.mu.Lock()
			for i, sub := range s.subs {
				if sub == ch {
					s.subs = append(s.subs[:i], s.subs[i+1:]...)
					close(ch)
					break
				}
			}
			s.mu.Unlock()
		})
	}
	return ch, cancel
}

// applyOverridesLocked 按优先级把 env/flag 固定字段盖回文件配置。
// 调用方必须持有 s.mu。
func (s *Store) applyOverridesLocked(file Config) Config {
	out := file
	fixed := s.fixed
	if s.overrides.Has(KeyServerURL) {
		out.ServerURL = fixed.ServerURL
	}
	if s.overrides.Has(KeyToken) {
		out.Token = fixed.Token
	}
	if s.overrides.Has(KeyDeviceID) {
		out.DeviceID = fixed.DeviceID
	}
	if s.overrides.Has(KeySpoolPath) {
		out.SpoolPath = fixed.SpoolPath
	}
	if s.overrides.Has(KeySpoolMax) {
		out.SpoolMax = fixed.SpoolMax
	}
	if s.overrides.Has(KeyActiveInterval) {
		out.ActiveInterval = fixed.ActiveInterval
	}
	if s.overrides.Has(KeyIdleInterval) {
		out.IdleInterval = fixed.IdleInterval
	}
	if s.overrides.Has(KeyDeepIdleInterval) {
		out.DeepIdleInterval = fixed.DeepIdleInterval
	}
	if s.overrides.Has(KeyDeepIdleThreshold) {
		out.DeepIdleThreshold = fixed.DeepIdleThreshold
	}
	if s.overrides.Has(KeyInputActiveWindow) {
		out.InputActiveWindow = fixed.InputActiveWindow
	}
	if s.overrides.Has(KeyPollInterval) {
		out.PollInterval = fixed.PollInterval
	}
	if s.overrides.Has(KeyHTTPTimeout) {
		out.HTTPTimeout = fixed.HTTPTimeout
	}
	if s.overrides.Has(KeyLogLevel) {
		out.LogLevel = fixed.LogLevel
	}
	if s.overrides.Has(KeyLogFile) {
		out.LogFile = fixed.LogFile
	}
	return out
}

// String 便于日志排查，不输出 token。
func (s *Store) String() string {
	cfg := s.Get()
	return fmt.Sprintf("config{server=%s device=%s active=%v idle=%v poll=%v log=%s}",
		cfg.ServerURL, cfg.DeviceID, cfg.ActiveInterval, cfg.IdleInterval, cfg.PollInterval, cfg.LogLevel)
}
