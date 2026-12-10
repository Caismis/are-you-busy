package breakpoint

import (
	"context"
	"sync"
	"time"

	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

// Snapshot 是一次评估的完整结果。
type Snapshot struct {
	At           time.Time
	Status       presence.UserStatus
	Window       Window
	Observations []presence.Observation
}

// PullResult 是一次"拉取待投递通知"的结果。
type PullResult struct {
	Status        presence.UserStatus
	Window        Window
	Notifications []store.Notification
	NextPollAfter time.Duration
}

// Scheduler 负责把状态、breakpoint、通知队列串起来，
// 并提供一个可选的后台循环来推进状态与清理过期数据。
type Scheduler struct {
	st       *store.Store
	presence *presence.Service
	notify   *notify.Service
	detector *Detector
	cfg      Config
	now      func() time.Time

	// OnError 接收后台循环中的非致命错误（可为 nil）。
	OnError func(error)

	mu        sync.Mutex
	lastPrune time.Time
}

// New 创建调度器。
func New(st *store.Store, ps *presence.Service, ns *notify.Service, cfg Config) *Scheduler {
	return &Scheduler{
		st:       st,
		presence: ps,
		notify:   ns,
		detector: NewDetector(cfg),
		cfg:      cfg.normalized(),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// WithClock 注入时钟（测试用）。
func (s *Scheduler) WithClock(now func() time.Time) *Scheduler {
	if now != nil {
		s.now = now
	}
	return s
}

// Detector 返回内部检测器（只读用途）。
func (s *Scheduler) Detector() *Detector { return s.detector }

// Config 返回归一化配置。
func (s *Scheduler) Config() Config { return s.cfg }

// Evaluate 计算当前状态与窗口，不投递任何通知。
func (s *Scheduler) Evaluate(ctx context.Context, now time.Time) (Snapshot, error) {
	return s.evaluate(ctx, now, true)
}

func (s *Scheduler) evaluate(ctx context.Context, now time.Time, savePresenceSnapshot bool) (Snapshot, error) {
	now = now.UTC()
	var status presence.UserStatus
	var err error
	if savePresenceSnapshot {
		status, err = s.presence.ComputeAt(ctx, now)
	} else {
		status, err = s.presence.ComputeReadOnlyAt(ctx, now)
	}
	if err != nil {
		return Snapshot{}, err
	}
	obs, err := s.presence.Observations(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	window := s.detector.Evaluate(now, obs, status)
	return Snapshot{At: now, Status: status, Window: window, Observations: obs}, nil
}

// Preview 评估当前投递窗口与建议轮询间隔，但不领取通知、不写状态快照。
// 供 WebUI 这类观察者使用；只有真实设备才能调用 Pull 改变通知状态。
func (s *Scheduler) Preview(ctx context.Context, now time.Time) (PullResult, error) {
	now = now.UTC()
	snap, err := s.evaluate(ctx, now, false)
	if err != nil {
		return PullResult{}, err
	}
	return PullResult{
		Status:        snap.Status,
		Window:        snap.Window,
		NextPollAfter: s.nextPoll(snap.Window, now),
	}, nil
}

// Pull 用当前时间拉取该设备可投递的通知，并按状态机标记为 delivered。
func (s *Scheduler) Pull(ctx context.Context, deviceID string, limit int) (PullResult, error) {
	return s.PullAt(ctx, deviceID, limit, s.now())
}

// PullAt 是指定时间的 Pull。
func (s *Scheduler) PullAt(ctx context.Context, deviceID string, limit int, now time.Time) (PullResult, error) {
	now = now.UTC()
	snap, err := s.Evaluate(ctx, now)
	if err != nil {
		return PullResult{}, err
	}
	allow := func(n store.Notification) bool { return s.allowed(n, snap, now) }
	claimed, err := s.notify.ClaimDue(ctx, now, deviceID, limit, allow)
	if err != nil {
		return PullResult{}, err
	}
	return PullResult{
		Status:        snap.Status,
		Window:        snap.Window,
		Notifications: claimed,
		NextPollAfter: s.nextPoll(snap.Window, now),
	}, nil
}

// Tick 推进一次后台状态：结束到期计时器、清理过期通知、评估窗口、
// 把已经可以投递的 queued 通知标记为 scheduled，并定期清理旧信号。
func (s *Scheduler) Tick(ctx context.Context, now time.Time) (Snapshot, error) {
	now = now.UTC()
	if _, err := s.st.FinishDueFocusTimers(ctx, now); err != nil {
		return Snapshot{}, err
	}
	if _, err := s.notify.ExpireDue(ctx, now); err != nil {
		return Snapshot{}, err
	}
	if _, err := s.notify.RecoverUnconfirmedDeliveries(ctx, now); err != nil {
		return Snapshot{}, err
	}
	snap, err := s.Evaluate(ctx, now)
	if err != nil {
		return Snapshot{}, err
	}
	if snap.Window.Open {
		if err := s.promote(ctx, snap, now); err != nil {
			return snap, err
		}
	}
	s.prune(ctx, now)
	return snap, nil
}

// Run 启动后台循环，直到 ctx 被取消。interval <= 0 时使用 PollInterval。
func (s *Scheduler) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = s.cfg.PollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.Tick(ctx, s.now()); err != nil && s.OnError != nil {
				s.OnError(err)
			}
		}
	}
}

func (s *Scheduler) promote(ctx context.Context, snap Snapshot, now time.Time) error {
	pending, err := s.notify.List(ctx, store.NotificationFilter{
		States: []string{notify.StateQueued},
		Limit:  100,
	})
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(pending))
	for _, n := range pending {
		if s.allowed(n, snap, now) {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = s.notify.Schedule(ctx, ids, now)
	return err
}

func (s *Scheduler) prune(ctx context.Context, now time.Time) {
	s.mu.Lock()
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < s.cfg.PruneInterval {
		s.mu.Unlock()
		return
	}
	s.lastPrune = now
	s.mu.Unlock()
	if _, err := s.st.PruneSignals(ctx, now.Add(-s.cfg.RetentionSignals)); err != nil && s.OnError != nil {
		s.OnError(err)
	}
}

// allowed 是投递门控：优先级 × 投递策略 × 当前窗口/状态。
func (s *Scheduler) allowed(n store.Notification, snap Snapshot, now time.Time) bool {
	st := snap.Status
	w := snap.Window
	immediate := n.DeliveryPolicy == notify.PolicyImmediate
	// 睡眠期间不打扰（urgent 也不例外）；会议中除 urgent 外排队。
	// deep_focus/away 不硬拦 immediate：Agent 选择 immediate 时已承担时机判断；
	// 但 batch 和 low/next_breakpoint 的等待兜底不能在这些人明确的勿扰/缺席状态里生效。
	if st.State == presence.StateSleeping {
		return false
	}
	if n.Priority == notify.PriorityUrgent {
		return true
	}
	// batch 是「等高质量窗口批量投递」，不是合并内容。等待兜底只能绕过窗口质量阈值，
	// 不能绕过会议/专注/离开硬约束；urgent 已经提前返回。
	if n.DeliveryPolicy == notify.PolicyBatch {
		if st.State == presence.StateMeeting || st.State == presence.StateDeepFocus || st.State == presence.StateAway {
			return false
		}
		if w.Quality >= 0.75 {
			return true
		}
		return now.Sub(n.CreatedAt) >= s.cfg.BatchMaxWait
	}

	switch n.Priority {
	case notify.PriorityHigh:
		if immediate {
			return st.State != presence.StateMeeting
		}
		return w.Quality >= 0.35 || st.Interruptibility >= 0.55

	case notify.PriorityNormal:
		if immediate {
			return st.State != presence.StateMeeting
		}
		return w.Quality >= 0.55

	case notify.PriorityLow:
		if immediate {
			return w.Quality >= 0.35
		}
		// low/next_breakpoint 的等待兜底和 batch 一样，只能绕过窗口质量阈值，
		// 不能在用户明确会议/专注/离开时投递。
		if st.State == presence.StateMeeting || st.State == presence.StateDeepFocus || st.State == presence.StateAway {
			return false
		}
		if w.Quality >= 0.75 {
			return true
		}
		return now.Sub(n.CreatedAt) >= s.cfg.BatchMaxWait

	default:
		return w.Quality >= 0.55
	}
}

func (s *Scheduler) nextPoll(w Window, now time.Time) time.Duration {
	next := s.cfg.PollInterval
	if !w.Open {
		next = 2 * s.cfg.PollInterval
	}
	if w.NextEstimate != nil {
		if d := w.NextEstimate.Sub(now); d > 0 && d < next {
			next = d
		}
	}
	if next < 5*time.Second {
		next = 5 * time.Second
	}
	if next > time.Minute {
		next = time.Minute
	}
	return next
}
