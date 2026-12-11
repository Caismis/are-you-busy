// Package reporter 负责心跳式采样、本地缓存和断网重传。
//
// 上报流程：
//
//	采样 → 写入本地 spool → 立即尝试把 spool 里的积压全部上报 → 按策略等待下一次
//
// 网络失败时不丢数据：信号留在 spool 里，下一轮继续重试；server 明确拒绝（4xx）
// 的信号会被丢弃，避免坏数据无限重试。
package reporter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
	"github.com/attention-gateway/client-windows/internal/sensor"
)

// Sink 把一批信号发给 server。
//
// server 的 POST /api/v1/signals 同时接受单个对象和对象数组，
// 断网补报时用批量能把请求数降到 1/N。
type Sink interface {
	PostSignals(ctx context.Context, sigs []protocol.Signal) error
}

// Queue 是本地断网缓存（spool.Spool 满足这个接口）。
type Queue interface {
	Add(protocol.Signal) error
	Pending() []protocol.Signal
	Drop(n int) error
	Len() int
}

// Sampler 采集一次本机信号。
type Sampler interface {
	Sample(ctx context.Context) (sensor.Snapshot, error)
}

// Options 是 Reporter 的构造参数。
type Options struct {
	DeviceID string
	Sampler  Sampler
	Sink     Sink
	Queue    Queue
	Policy   Policy
	// PolicyFn 返回当前生效策略，用于配置热更新；非 nil 时每轮优先使用它。
	// 返回的策略必须合法，非法时退回 Policy 并记一条 warn。
	PolicyFn func() Policy
	// DeviceIDFn 返回当前设备 ID，用于配置热更新；返回空串表示保持 DeviceID。
	DeviceIDFn func() string
	Logger     *slog.Logger
	// Now 注入时钟（测试用）。
	Now func() time.Time
	// FlushBatch 是单次 HTTP 请求最多携带多少条信号（默认 100，server 上限 500）。
	FlushBatch int
	// FlushLimit 是单轮最多处理多少条积压信号（默认 500）。
	FlushLimit int
}

// Reporter 是心跳上报循环。
type Reporter struct {
	deviceID   string
	sampler    Sampler
	sink       Sink
	queue      Queue
	policy     Policy
	policyFn   func() Policy
	deviceIDFn func() string
	logger     *slog.Logger
	now        func() time.Time
	flushBatch int
	flushLimit int

	last         sensor.Snapshot
	flushFailing bool

	// mu 保护 lastReport/onReport：设置窗口和托盘会在另一个 goroutine 使用它们。
	mu         sync.Mutex
	lastReport time.Time
	onReport   func(time.Time)
}

// New 构造 Reporter。
func New(opts Options) (*Reporter, error) {
	if opts.DeviceID == "" {
		return nil, errors.New("reporter: device id is required")
	}
	if opts.Sampler == nil {
		return nil, errors.New("reporter: sampler is required")
	}
	if opts.Sink == nil {
		return nil, errors.New("reporter: sink is required")
	}
	if opts.Queue == nil {
		return nil, errors.New("reporter: queue is required")
	}
	if opts.Policy.Active == 0 {
		opts.Policy = DefaultPolicy()
	}
	if err := opts.Policy.Validate(); err != nil {
		return nil, err
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.FlushBatch <= 0 {
		opts.FlushBatch = 100
	}
	if opts.FlushBatch > 500 {
		opts.FlushBatch = 500 // server 单请求上限
	}
	if opts.FlushLimit <= 0 {
		opts.FlushLimit = 500
	}
	if opts.FlushLimit < opts.FlushBatch {
		opts.FlushLimit = opts.FlushBatch
	}
	return &Reporter{
		deviceID:   opts.DeviceID,
		sampler:    opts.Sampler,
		sink:       opts.Sink,
		queue:      opts.Queue,
		policy:     opts.Policy,
		policyFn:   opts.PolicyFn,
		deviceIDFn: opts.DeviceIDFn,
		logger:     opts.Logger.With("component", "reporter", "deviceId", opts.DeviceID),
		now:        opts.Now,
		flushBatch: opts.FlushBatch,
		flushLimit: opts.FlushLimit,
	}, nil
}

// Run 持续采样上报，直到 ctx 取消。
func (r *Reporter) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		next, err := r.Tick(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			r.logger.Warn("report tick failed", "error", err)
		}
		if next <= 0 {
			next = r.currentPolicy().Active
		}
		timer := time.NewTimer(next)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

// Tick 执行一轮：采样、入队、上报积压，并返回下一次采样间隔。
func (r *Reporter) Tick(ctx context.Context) (time.Duration, error) {
	policy := r.currentPolicy()
	snap, sampleErr := r.sampler.Sample(ctx)
	if sampleErr != nil {
		// 部分信号源失败不影响整条上报：Snapshot 里其余字段仍然有效。
		// 只有完全没采到（ObservedAt 为零）才跳过这一轮。
		if snap.ObservedAt.IsZero() {
			return policy.Active, fmt.Errorf("reporter: sample: %w", sampleErr)
		}
		r.logger.Warn("partial sample failure", "error", sampleErr)
	}
	if snap.ObservedAt.IsZero() {
		snap.ObservedAt = r.now().UTC()
	}

	if StateTransition(r.last, snap) {
		r.logger.Debug("state transition", "from", describe(r.last), "to", describe(snap))
	}
	r.last = snap

	sig := protocol.NewSignal(r.currentDeviceID(), snap.Payload(), snap.ObservedAt)
	if err := r.queue.Add(sig); err != nil {
		r.logger.Warn("enqueue signal failed", "error", err)
	}

	// 采样成功后立刻尝试上报积压（包括刚入队的一条）。
	// 失败不阻断循环，交给下一轮重试。
	flushErr := r.Flush(ctx)
	switch {
	case flushErr != nil && errors.Is(flushErr, context.Canceled):
		// 正常退出，不记日志。
	case flushErr != nil && !r.flushFailing:
		// 只在「从通到断」时打 warn，避免离线期间每轮刷屏。
		r.logger.Warn("signal reporting failed, buffering locally",
			"error", flushErr, "pending", r.queue.Len())
		r.flushFailing = true
	case flushErr != nil:
		r.logger.Debug("still failing to report signals",
			"error", flushErr, "pending", r.queue.Len())
	case r.flushFailing:
		r.logger.Info("signal reporting recovered", "pending", r.queue.Len())
		r.flushFailing = false
	}
	if flushErr == nil {
		r.markReported(r.now())
	}
	return policy.Next(snap), nil
}

// SetOnReport 注册成功上报回调（例如立即刷新托盘 tooltip）。
func (r *Reporter) SetOnReport(fn func(time.Time)) {
	r.mu.Lock()
	r.onReport = fn
	r.mu.Unlock()
}

// LastReport 返回最近一次成功上报的时间（零值表示本次运行还没有成功过）。
func (r *Reporter) LastReport() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastReport
}

func (r *Reporter) markReported(at time.Time) {
	r.mu.Lock()
	r.lastReport = at
	fn := r.onReport
	r.mu.Unlock()
	if fn != nil {
		fn(at)
	}
}

// currentPolicy 返回当前生效策略。
//
// 热更新期间策略可能短暂非法（例如用户把活动间隔填得比空闲还大），
// 这时保留上一份合法策略并记日志，避免用坏值调度。
func (r *Reporter) currentPolicy() Policy {
	if r.policyFn == nil {
		return r.policy
	}
	p := r.policyFn()
	if err := p.Validate(); err != nil {
		r.logger.Warn("ignoring invalid runtime policy, keeping previous one", "error", err)
		return r.policy
	}
	return p
}

// currentDeviceID 返回当前设备 ID。
func (r *Reporter) currentDeviceID() string {
	if r.deviceIDFn != nil {
		if id := r.deviceIDFn(); id != "" {
			return id
		}
	}
	return r.deviceID
}

// Flush 把队列里的信号按顺序批量上报。
//
// 每 r.flushBatch 条一个请求，单轮最多处理 r.flushLimit 条；
// 成功（或 server 明确拒绝）的条数会从队列头部删除，遇到可重试错误立即停止，
// 保留剩余信号。整批被 4xx 拒绝时，会拆成单条重试，只丢真正被拒的那几条。
func (r *Reporter) Flush(ctx context.Context) error {
	pending := r.queue.Pending()
	if len(pending) == 0 {
		return nil
	}
	limit := len(pending)
	if limit > r.flushLimit {
		limit = r.flushLimit
	}
	done := 0
	var firstErr error
	for done < limit {
		if err := ctx.Err(); err != nil {
			firstErr = err
			break
		}
		end := done + r.flushBatch
		if end > limit {
			end = limit
		}
		chunk := pending[done:end]
		err := r.sink.PostSignals(ctx, chunk)
		if err == nil {
			done = end
			continue
		}
		if !isPermanent(err) {
			// 网络 / 5xx / 401：保留这条和后面的，等下一轮。
			firstErr = err
			break
		}

		// server 明确拒绝了整批：拆成单条定位坏数据，避免一条坏数据卡住整个队列。
		r.logger.Warn("signal batch rejected, verifying individually",
			"count", len(chunk), "error", err)
		var blocked bool
		for _, sig := range chunk {
			sendErr := r.sink.PostSignals(ctx, []protocol.Signal{sig})
			if sendErr != nil {
				if !isPermanent(sendErr) {
					firstErr = sendErr
					blocked = true
					break
				}
				r.logger.Warn("dropping signal rejected by server",
					"error", sendErr, "observedAt", sig.ObservedAt)
			}
			done++
		}
		if blocked {
			break
		}
	}
	if done == 0 {
		if firstErr != nil {
			return firstErr
		}
		return errors.New("reporter: all pending signals failed")
	}
	if err := r.queue.Drop(done); err != nil {
		return fmt.Errorf("reporter: drop flushed signals: %w", err)
	}
	r.logger.Debug("flushed signals", "count", done, "remaining", r.queue.Len())
	// 部分成功、部分遇到可重试错误时，把错误抛给上层记日志，但已经发出的部分不回滚。
	return firstErr
}

// isPermanent 判断 server 是否明确拒绝（4xx）；避免为错误数据无限重试。
//
// 这里不能直接 import api 包（api 依赖 protocol，reporter 不应该反向依赖 api）。
// api.HTTPError 实现了 Permanent() bool，因此按接口判断。
func isPermanent(err error) bool {
	var p interface{ Permanent() bool }
	if errors.As(err, &p) {
		return p.Permanent()
	}
	return false
}

func describe(s sensor.Snapshot) string {
	if s.ObservedAt.IsZero() {
		return "zero"
	}
	return fmt.Sprintf("locked=%t fullscreen=%t idle=%ds app=%s mic=%t cam=%t",
		s.ScreenLocked, s.Fullscreen, s.IdleSeconds, s.ForegroundApp, s.MicInUse, s.CameraInUse)
}
