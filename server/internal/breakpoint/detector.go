package breakpoint

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/attention-gateway/server/internal/presence"
)

// Kind 是自然间歇的类型。
type Kind string

const (
	KindUnlock     Kind = "unlock"
	KindAppSwitch  Kind = "app_switch"
	KindInputIdle  Kind = "input_idle"
	KindFocusEnd   Kind = "focus_end"
	KindStatusIdle Kind = "status_idle"
)

// Window 是一次 breakpoint 评估的结果。
// Quality 0~1 表示这个窗口有多适合打扰；Open 等价于 Quality >= 配置阈值。
type Window struct {
	Open         bool       `json:"open"`
	Quality      float64    `json:"quality"`
	Kinds        []Kind     `json:"kinds"`
	Reasons      []string   `json:"reasons"`
	At           time.Time  `json:"at"`
	NextEstimate *time.Time `json:"nextEstimate,omitempty"`
}

// Config 是检测与调度参数。零值字段使用默认值。
type Config struct {
	InputIdleSeconds float64       // 键鼠空闲达到该秒数视为自然停顿
	AwayIdleSeconds  float64       // 键鼠空闲达到该秒数视为离开（不算窗口）
	SignalMaxAge     time.Duration // 当前信号超过该年龄不参与切换检测
	PreviousMaxAge   time.Duration // 上一条信号超过该年龄不参与切换检测
	HoldFor          time.Duration // 强间歇窗口的保持时长
	BatchMaxWait     time.Duration // low/batch 通知最长等待时间
	PollInterval     time.Duration // 建议客户端轮询间隔
	RetentionSignals time.Duration // 原始信号保留时长
	PruneInterval    time.Duration // 清理原始信号的间隔

	UnlockQuality     float64
	AppSwitchQuality  float64
	InputIdleQuality  float64
	FocusEndQuality   float64
	IdleStatusQuality float64
	OpenQuality       float64
}

// DefaultConfig 返回默认参数。
func DefaultConfig() Config {
	return Config{
		InputIdleSeconds:  90,
		AwayIdleSeconds:   600,
		SignalMaxAge:      3 * time.Minute,
		PreviousMaxAge:    2 * time.Hour,
		HoldFor:           2 * time.Minute,
		BatchMaxWait:      30 * time.Minute,
		PollInterval:      15 * time.Second,
		RetentionSignals:  7 * 24 * time.Hour,
		PruneInterval:     time.Hour,
		UnlockQuality:     0.95,
		AppSwitchQuality:  0.7,
		InputIdleQuality:  0.7,
		FocusEndQuality:   0.9,
		IdleStatusQuality: 0.85,
		OpenQuality:       0.5,
	}
}

func (c Config) normalized() Config {
	d := DefaultConfig()
	if c.InputIdleSeconds <= 0 {
		c.InputIdleSeconds = d.InputIdleSeconds
	}
	if c.AwayIdleSeconds <= c.InputIdleSeconds {
		c.AwayIdleSeconds = d.AwayIdleSeconds
	}
	if c.SignalMaxAge <= 0 {
		c.SignalMaxAge = d.SignalMaxAge
	}
	if c.PreviousMaxAge <= 0 {
		c.PreviousMaxAge = d.PreviousMaxAge
	}
	if c.HoldFor <= 0 {
		c.HoldFor = d.HoldFor
	}
	if c.BatchMaxWait <= 0 {
		c.BatchMaxWait = d.BatchMaxWait
	}
	if c.PollInterval <= 0 {
		c.PollInterval = d.PollInterval
	}
	if c.RetentionSignals <= 0 {
		c.RetentionSignals = d.RetentionSignals
	}
	if c.PruneInterval <= 0 {
		c.PruneInterval = d.PruneInterval
	}
	if c.UnlockQuality <= 0 {
		c.UnlockQuality = d.UnlockQuality
	}
	if c.AppSwitchQuality <= 0 {
		c.AppSwitchQuality = d.AppSwitchQuality
	}
	if c.InputIdleQuality <= 0 {
		c.InputIdleQuality = d.InputIdleQuality
	}
	if c.FocusEndQuality <= 0 {
		c.FocusEndQuality = d.FocusEndQuality
	}
	if c.IdleStatusQuality <= 0 {
		c.IdleStatusQuality = d.IdleStatusQuality
	}
	if c.OpenQuality <= 0 || c.OpenQuality > 1 {
		c.OpenQuality = d.OpenQuality
	}
	return c
}

// Detector 通过比较相邻两次观测来发现自然间歇。并发安全。
type Detector struct {
	cfg Config

	mu         sync.Mutex
	prev       map[string]presence.Observation
	prevStatus presence.UserStatus

	heldUntil   time.Time
	heldQuality float64
	heldKinds   []Kind
	heldReasons []string
}

// NewDetector 创建检测器。
func NewDetector(cfg Config) *Detector {
	return &Detector{cfg: cfg.normalized(), prev: map[string]presence.Observation{}}
}

// Config 返回归一化配置。
func (d *Detector) Config() Config { return d.cfg }

// Evaluate 计算当前窗口，并更新内部的上一帧观测缓存。
func (d *Detector) Evaluate(now time.Time, observations []presence.Observation, status presence.UserStatus) Window {
	now = now.UTC()
	d.mu.Lock()
	defer d.mu.Unlock()

	w := Window{At: now, Kinds: []Kind{}, Reasons: []string{}}
	quality := 0.0
	var kinds []Kind
	var reasons []string
	add := func(q float64, k Kind, reason string) {
		if q > quality {
			quality = q
		}
		kinds = append(kinds, k)
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}

	// 1) 逐设备比较前后两帧信号。
	seen := make(map[string]struct{}, len(observations))
	for _, cur := range observations {
		if cur.ParseErr != "" {
			continue
		}
		if _, ok := seen[cur.DeviceID]; ok {
			continue
		}
		seen[cur.DeviceID] = struct{}{}
		age := now.Sub(cur.ObservedAt)
		if age < 0 {
			age = 0
		}
		if age > d.cfg.SignalMaxAge {
			continue
		}
		prev, hasPrev := d.prev[cur.DeviceID]
		prevUsable := hasPrev && cur.ObservedAt.Sub(prev.ObservedAt) > 0 &&
			now.Sub(prev.ObservedAt) <= d.cfg.PreviousMaxAge

		curLocked := boolValue(cur.Signal.ScreenLocked)
		if prevUsable && boolValue(prev.Signal.ScreenLocked) && !curLocked {
			add(d.cfg.UnlockQuality, KindUnlock, fmt.Sprintf("%s 解锁，用户刚回到设备前", platformLabel(cur.Platform)))
		}

		if prevUsable && !curLocked && !boolValue(prev.Signal.ScreenLocked) {
			curApp := strings.TrimSpace(cur.Signal.ForegroundApp)
			prevApp := strings.TrimSpace(prev.Signal.ForegroundApp)
			if curApp != "" && prevApp != "" && !strings.EqualFold(curApp, prevApp) {
				q := d.cfg.AppSwitchQuality
				curCat := strings.ToLower(strings.TrimSpace(cur.Signal.ForegroundCategory))
				prevCat := strings.ToLower(strings.TrimSpace(prev.Signal.ForegroundCategory))
				if curCat == "work" && prevCat == "work" {
					q = 0.55 // 工作应用之间切换，停顿很短
				}
				add(q, KindAppSwitch, fmt.Sprintf("%s 前台从 %s 切换到 %s", platformLabel(cur.Platform), prevApp, curApp))
			}
		}

		if curLocked {
			continue
		}
		idle := -1
		if cur.Signal.IdleSeconds != nil {
			idle = *cur.Signal.IdleSeconds
		}
		if idle >= 0 && float64(idle) >= d.cfg.InputIdleSeconds && float64(idle) < d.cfg.AwayIdleSeconds {
			add(d.cfg.InputIdleQuality, KindInputIdle,
				fmt.Sprintf("%s 键鼠已空闲 %s", platformLabel(cur.Platform), humanSeconds(idle)))
		} else if idle < 0 && cur.Signal.InputActive != nil && !*cur.Signal.InputActive {
			add(d.cfg.InputIdleQuality*0.85, KindInputIdle, fmt.Sprintf("%s 无输入活动", platformLabel(cur.Platform)))
		}
	}

	// 2) 状态层面的窗口。
	if d.prevStatus.State == presence.StateDeepFocus && status.State != presence.StateDeepFocus {
		add(d.cfg.FocusEndQuality, KindFocusEnd, "专注状态结束，出现自然间歇")
	}
	if status.State == presence.StateIdle && status.Confidence >= 0.35 {
		q := d.cfg.IdleStatusQuality
		if status.Interruptibility > 0.5 {
			q = clamp01(0.6 + 0.4*status.Interruptibility)
		}
		add(q, KindStatusIdle, "融合状态为空闲")
	}

	// 3) 忙碌状态关闭窗口（睡眠/通话/离开/专注）。
	switch status.State {
	case presence.StateMeeting, presence.StateSleeping, presence.StateAway, presence.StateDeepFocus:
		quality = 0
		kinds = nil
		reasons = nil
		d.clearHold()
	}

	// 4) 强间歇保持一小段时间，避免轮询错过。
	if now.Before(d.heldUntil) && quality < d.heldQuality {
		quality = d.heldQuality
		kinds = append(kinds, d.heldKinds...)
		reasons = append(reasons, d.heldReasons...)
	}

	w.Quality = clamp01(quality)
	w.Kinds = dedupeKinds(kinds)
	w.Reasons = dedupeStrings(reasons)
	w.Open = w.Quality >= d.cfg.OpenQuality
	if w.Open {
		d.heldUntil = now.Add(d.cfg.HoldFor)
		d.heldQuality = w.Quality
		d.heldKinds = w.Kinds
		d.heldReasons = w.Reasons
	}
	w.NextEstimate = status.EstimatedFreeAt

	// 5) 更新缓存。
	for _, cur := range observations {
		if cur.ParseErr != "" {
			continue
		}
		if prev, ok := d.prev[cur.DeviceID]; !ok || cur.ObservedAt.After(prev.ObservedAt) {
			d.prev[cur.DeviceID] = cur
		}
	}
	d.prevStatus = status
	return w
}

func (d *Detector) clearHold() {
	d.heldUntil = time.Time{}
	d.heldQuality = 0
	d.heldKinds = nil
	d.heldReasons = nil
}

func boolValue(b *bool) bool { return b != nil && *b }

func platformLabel(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "windows", "win":
		return "Windows"
	case "android":
		return "Android"
	case "":
		return "设备"
	default:
		return p
	}
}

func humanSeconds(s int) string {
	if s < 60 {
		return fmt.Sprintf("%d 秒", s)
	}
	m := s / 60
	if m < 60 {
		return fmt.Sprintf("%d 分钟", m)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", m/60, m%60)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func dedupeKinds(in []Kind) []Kind {
	out := make([]Kind, 0, len(in))
	seen := make(map[Kind]struct{}, len(in))
	for _, k := range in {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func dedupeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
