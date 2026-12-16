// Package notify 负责把 server 决定投递的通知弹给用户，并回报投递结果。
//
// 流程（轮询模型，不需要 server 推送）：
//
//	GET  /api/v1/notifications/pending?deviceId=  →  弹原生通知  →  POST .../ack
//
// server 的 breakpoint 调度器只在「通知窗口」打开时返回通知，并在响应里给
// nextPollAfterSeconds 建议下次拉取间隔，客户端尊重这个值，避免空转。
//
// 重复保护：server 在 pending 时会原子领取并标记为 delivered。客户端用
// 持久化投递记录做幂等，防止崩溃重启或确认租约重投导致同一条通知弹两次；
// 重复下发不弹第二次，但仍要补 delivered ACK 来确认 server 的租约重试。
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// 轮询间隔的允许范围（server 的 nextPollAfterSeconds 会被夹到这个区间）。
const (
	minPollPeriod         = 5 * time.Second
	maxPollPeriod         = 5 * time.Minute
	pendingAckRetryPeriod = 5 * time.Second
)

// defaultDisplayDwell 是连续两条通知弹窗之间的最小间隔。
//
// 为什么必须存在：托盘气泡对同一个图标一次只显示一条，后一条会**立即替换**
// 前一条（真机实测：前一条显示中发新气泡，730ms 内屏上就只剩新气泡）。
// 若一轮拉回 N 条就连续弹 N 次，用户实际只能看到最后一条，但前 N-1 条已经
// ack delivered——server 认为送达成功永不重投，用户却从没看到过，静默丢失。
// 因此同一批里每条必须独占足够的显示时长后才允许下一条替换它。
//
// 7s 的依据：真机实测默认配置下气球自然寿命约 6.5s（+6.18s 仍在屏、+6.82s 已消失）。
// 如实边界：辅助功能设置可以放大气球显示时长（最高数倍），那种配置下 7s 仍会
// 提前替换——但每条至少独占 7s 可见时间，远好于毫秒级连发。
const defaultDisplayDwell = 7 * time.Second

// Notifier 展示一条 Windows 原生通知。
type Notifier interface {
	Show(ctx context.Context, n protocol.Notification) error
	Close() error
}

// ActivationAware 是可选的「用户点击通知」回调扩展。
//
// 平台实现（托盘通知）在用户点击后调用 OnActivate(notificationID)，
// Worker 收到后把状态 ack 成 read。
type ActivationAware interface {
	SetOnActivate(func(notificationID string))
}

// Source 拉取待投递通知（api.Client 满足这个接口）。
type Source interface {
	PendingNotifications(ctx context.Context, deviceID string, displayDwell time.Duration) (protocol.PendingResult, error)
}

// Acker 上报投递结果（api.Client 满足这个接口）。
type Acker interface {
	AckNotification(ctx context.Context, id string, req protocol.AckRequest) error
}

// Options 是 Worker 的构造参数。
type Options struct {
	DeviceID   string
	Source     Source
	Acker      Acker
	Notifier   Notifier
	PollPeriod time.Duration
	// PollPeriodFn 返回当前轮询间隔，用于配置热更新；非 nil 时优先使用它。
	PollPeriodFn func() time.Duration
	// DeviceIDFn 返回当前设备 ID，用于配置热更新；返回空串表示保持 DeviceID。
	DeviceIDFn func() string
	// DedupeTTL 是没有持久化投递记录时的内存去重窗口。
	DedupeTTL time.Duration
	// DeliveryStore 是可选的持久化投递记录；生产路径必须提供，
	// 否则进程重启后 server 重投会造成重复弹窗，崩溃前未送达的 ACK 也无法恢复。
	DeliveryStore *DeliveryStore
	Logger        *slog.Logger
	Now           func() time.Time
	// DisplayDwell 是同一批通知连续弹窗之间的最小间隔，见 defaultDisplayDwell。
	// <= 0 时使用默认值；测试可以注入小值。
	DisplayDwell time.Duration
}

// Worker 轮询待投递通知并弹窗。
type Worker struct {
	deviceID      string
	source        Source
	acker         Acker
	notifier      Notifier
	pollPeriod    time.Duration
	pollPeriodFn  func() time.Duration
	deviceIDFn    func() string
	dedupeTTL     time.Duration
	deliveryStore *DeliveryStore
	logger        *slog.Logger
	now           func() time.Time
	displayDwell  time.Duration

	mu      sync.Mutex
	seen    map[string]time.Time
	unacked map[string]protocol.AckRequest

	// 托盘菜单用：立即拉取的并发保护，以及提示 Server 是否还有排队的通知。
	polling bool
	backlog int
}

// NewWorker 构造 Worker。
func NewWorker(opts Options) (*Worker, error) {
	if opts.DeviceID == "" {
		return nil, errors.New("notify: device id is required")
	}
	if opts.Source == nil {
		return nil, errors.New("notify: source is required")
	}
	if opts.Acker == nil {
		return nil, errors.New("notify: acker is required")
	}
	if opts.Notifier == nil {
		return nil, errors.New("notify: notifier is required")
	}
	if opts.PollPeriod <= 0 {
		opts.PollPeriod = 15 * time.Second
	}
	if opts.DedupeTTL <= 0 {
		opts.DedupeTTL = 10 * time.Minute
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.DisplayDwell <= 0 {
		opts.DisplayDwell = defaultDisplayDwell
	}
	w := &Worker{
		deviceID:      opts.DeviceID,
		source:        opts.Source,
		acker:         opts.Acker,
		notifier:      opts.Notifier,
		pollPeriod:    opts.PollPeriod,
		pollPeriodFn:  opts.PollPeriodFn,
		deviceIDFn:    opts.DeviceIDFn,
		dedupeTTL:     opts.DedupeTTL,
		deliveryStore: opts.DeliveryStore,
		logger:        opts.Logger.With("component", "notify", "deviceId", opts.DeviceID),
		now:           opts.Now,
		displayDwell:  opts.DisplayDwell,
		seen:          make(map[string]time.Time),
		unacked:       make(map[string]protocol.AckRequest),
	}
	if w.deliveryStore != nil {
		for id, req := range w.deliveryStore.PendingAcks() {
			w.unacked[id] = req
		}
	}
	return w, nil
}

// Run 持续轮询，直到 ctx 取消。
func (w *Worker) Run(ctx context.Context) error {
	next := w.currentPollPeriod()
	for {
		_, suggested, err := w.Poll(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			w.logger.Warn("poll pending notifications failed", "error", err)
		}
		next = nextPollDelay(suggested, w.currentPollPeriod(), w.hasAnyUnacked())
		timer := time.NewTimer(next)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

// Poll 执行一轮：重试失败 ack、拉取通知、弹窗、ack。
// 返回本轮新弹出的条数，以及 server 建议的下次拉取间隔（可能为 0）。
func (w *Worker) Poll(ctx context.Context) (int, time.Duration, error) {
	retriedUnacked := w.retryUnacked(ctx)

	res, err := w.source.PendingNotifications(ctx, w.currentDeviceID(), w.displayDwell)
	if err != nil {
		return 0, 0, err
	}
	if len(res.Notifications) == 0 {
		return 0, res.NextPollAfter, nil
	}

	now := w.now()
	shown := 0
	var errs []error
	for _, n := range res.Notifications {
		if n.ID == "" {
			// 标题可能包含通知正文级别的隐私信息；诊断只需要知道存在畸形条目，不能把内容写进日志。
			w.logger.Warn("skip notification without id", "titleLength", len(n.Title))
			continue
		}
		if w.isSeen(n.ID, now) {
			// server 只有在等待确认租约时才会把同一条通知再次发给本进程。
			// 不重复弹窗，但必须补 delivered ACK；否则升级/恢复后的重复领取会把
			// 用户已经收到的通知重试到 expired。若原始 ACK 还在 unacked 队列里，
			// 那次重试本身就会携带确认，不重复发。
			if !retriedUnacked[n.ID] && !w.hasUnacked(n.ID) {
				w.ack(ctx, n.ID, protocol.AckStateDelivered, "")
			}
			w.logger.Debug("skip already shown notification", "id", n.ID)
			continue
		}
		if n.ExpiresAt != nil && now.After(*n.ExpiresAt) {
			// 过期导致没有展示不是 dismissed：dismissed 表示用户已经看到并划掉。
			// failed 让 server 知道这次投递未成功；过期时间会阻止它再次被领取。
			w.ack(ctx, n.ID, protocol.AckStateFailed, "notification expired before display")
			continue
		}

		if shown > 0 {
			// 托盘气泡对同一图标一次只显示一条，后一条立即替换前一条（真机实测
			// 730ms 内完成替换）。不等够 displayDwell 就弹下一条的话，前一条用户
			// 根本没看到就被替换，却已 markSeen + ack delivered——server 永不重投，
			// 静默丢失。ctx 取消时中断本批：剩下的不弹也不 ack，租约到期后 server
			// 重新投，由后续轮次再显示。
			dwell := time.NewTimer(w.displayDwell)
			select {
			case <-ctx.Done():
				dwell.Stop()
				return shown, res.NextPollAfter, errors.Join(errs...)
			case <-dwell.C:
			}
		}
		if showErr := w.notifier.Show(ctx, n); showErr != nil {
			// 不标记 seen：ack failed 会让 server 退回队列稍后重投，
			// 如果它真的重新进入 pending，我们应该再试一次弹窗。
			w.ack(ctx, n.ID, protocol.AckStateFailed, showErr.Error())
			errs = append(errs, fmt.Errorf("notify: show %s: %w", n.ID, showErr))
			continue
		}
		w.markSeen(n.ID, now)
		w.ack(ctx, n.ID, protocol.AckStateDelivered, "")
		shown++
		w.logger.Info("notification shown", "id", n.ID, "priority", n.Priority, "sourceAgent", n.SourceAgent)
	}
	return shown, res.NextPollAfter, errors.Join(errs...)
}

// HandleActivation 由平台 notifier 在用户点击通知时调用，把状态置为 read。
func (w *Worker) HandleActivation(id string) {
	if id == "" {
		return
	}
	// 能点击就证明系统 notification 已经展示过；即使投递缓存刚好被驱逐，
	// 这次激活本身也足以恢复幂等记录。
	if w.deliveryStore != nil {
		if err := w.deliveryStore.MarkShown(id, w.now()); err != nil {
			w.logger.Warn("persist activated notification failed", "id", id, "error", err)
		}
	}
	w.ack(context.Background(), id, protocol.AckStateRead, "")
	w.logger.Debug("notification marked read", "id", id)
}

// PollNow 立即拉取一次待投递通知并弹窗，给托盘菜单的「投递待发通知」用。
//
// 与 Run 的轮询互斥（同一时刻只跑一次 Poll），避免同一条通知被并发处理；
// 返回本轮新弹出的条数。server 返回的 nextPollAfterSeconds 不影响循环的常规节奏。
func (w *Worker) PollNow(ctx context.Context) (int, error) {
	w.mu.Lock()
	if w.polling {
		w.mu.Unlock()
		return 0, nil
	}
	w.polling = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.polling = false
		w.mu.Unlock()
	}()

	shown, _, err := w.Poll(ctx)
	return shown, err
}

// PendingHint 让托盘菜单显示「Server 还有 N 条待投递」。
//
// server 以 nextPollAfterSeconds 推迟投递时通知不在本轮响应里，
// 这里只记录 server 是否提醒过还有后续，供菜单项文案使用。
func (w *Worker) PendingHint(has bool) {
	w.mu.Lock()
	if has {
		w.backlog++
	} else {
		w.backlog = 0
	}
	w.mu.Unlock()
}

// Backlog 返回是否还有 Server 暂缓投递的通知（0 或 1，用于菜单文案）。
func (w *Worker) Backlog() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.backlog > 0 {
		return 1
	}
	return 0
}

// Close 释放平台 notifier。
func (w *Worker) Close() error {
	if w.notifier == nil {
		return nil
	}
	return w.notifier.Close()
}

// ack 立即上报，失败则记录下来在下一轮重试。
func (w *Worker) ack(ctx context.Context, id, state, errMsg string) {
	req := protocol.NewAck(state, errMsg)
	w.mu.Lock()
	pending, alreadyPending := w.unacked[id]
	w.mu.Unlock()
	if alreadyPending && pending == req {
		return
	}
	// 先持久化 ACK 意图再发送：崩溃发生在网络调用前后任意位置时，
	// 重启后都能补发；成功后来不及清除只会导致一次幂等重试，不会丢确认。
	if w.deliveryStore != nil {
		if err := w.deliveryStore.SetPendingAck(id, req); err != nil {
			w.logger.Warn("persist pending ack failed", "id", id, "error", err)
		}
	}
	if err := w.acker.AckNotification(ctx, id, req); err != nil {
		if isPermanentAckError(err) {
			w.clearPendingAck(id, req)
			w.logger.Warn("ack permanently rejected, dropping retry", "id", id, "state", state, "error", err)
			return
		}
		w.mu.Lock()
		w.unacked[id] = req
		w.mu.Unlock()
		w.logger.Warn("ack failed, will retry", "id", id, "state", state, "error", err)
		return
	}
	if w.deliveryStore != nil {
		if storeErr := w.deliveryStore.ClearPendingAck(id, req); storeErr != nil {
			w.logger.Warn("clear persisted ack failed", "id", id, "error", storeErr)
		}
	}
}

// retryUnacked 重试之前失败的 ack，返回本轮尝试过哪些通知。
func (w *Worker) retryUnacked(ctx context.Context) map[string]bool {
	w.mu.Lock()
	pending := make(map[string]protocol.AckRequest, len(w.unacked))
	for id, req := range w.unacked {
		pending[id] = req
	}
	w.mu.Unlock()

	attempted := make(map[string]bool, len(pending))
	for id, req := range pending {
		attempted[id] = true
		if err := w.acker.AckNotification(ctx, id, req); err != nil {
			if errors.Is(err, context.Canceled) {
				return attempted
			}
			if isPermanentAckError(err) {
				w.clearPendingAck(id, req)
				w.logger.Warn("ack retry permanently rejected, dropping retry", "id", id, "error", err)
				continue
			}
			w.logger.Debug("ack retry failed", "id", id, "error", err)
			continue
		}
		w.clearPendingAck(id, req)
	}
	return attempted
}

type permanentAckError interface {
	Permanent() bool
}

// isPermanentAckError 识别 server 明确拒绝的协议错误。网络错误、超时、
// 401/403 错配 token 和 5xx 都值得重试；400/409 这类状态机拒绝重试不会改变结果。
func isPermanentAckError(err error) bool {
	var permanent permanentAckError
	return errors.As(err, &permanent) && permanent.Permanent()
}

func (w *Worker) clearPendingAck(id string, req protocol.AckRequest) {
	w.mu.Lock()
	if current, ok := w.unacked[id]; ok && current == req {
		delete(w.unacked, id)
	}
	w.mu.Unlock()
	if w.deliveryStore != nil {
		if err := w.deliveryStore.ClearPendingAck(id, req); err != nil {
			w.logger.Warn("clear persisted ack failed", "id", id, "error", err)
		}
	}
}

func (w *Worker) hasUnacked(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.unacked[id]
	return ok
}

func (w *Worker) isSeen(id string, now time.Time) bool {
	w.mu.Lock()
	w.pruneLocked(now)
	at, ok := w.seen[id]
	seenInMemory := ok && now.Sub(at) < w.dedupeTTL
	w.mu.Unlock()
	if seenInMemory {
		return true
	}
	return w.deliveryStore != nil && w.deliveryStore.Contains(id)
}

func (w *Worker) markSeen(id string, now time.Time) {
	w.mu.Lock()
	w.pruneLocked(now)
	w.seen[id] = now
	w.mu.Unlock()
	if w.deliveryStore != nil {
		if err := w.deliveryStore.MarkShown(id, now); err != nil {
			w.logger.Warn("persist shown notification failed", "id", id, "error", err)
		}
	}
}

func (w *Worker) pruneLocked(now time.Time) {
	if len(w.seen) < 64 {
		return
	}
	for id, at := range w.seen {
		if now.Sub(at) >= w.dedupeTTL {
			delete(w.seen, id)
		}
	}
}

// nextPollDelay 计算下一轮间隔。server 的建议可以推迟普通拉取，但不能推迟
// 未确认 ACK 的重试；否则确认租约可能在下一轮重试前就超时。
func nextPollDelay(suggested, fallback time.Duration, hasUnacked bool) time.Duration {
	next := fallback
	if suggested > 0 {
		next = clampPoll(suggested)
	}
	if hasUnacked && next > pendingAckRetryPeriod {
		return pendingAckRetryPeriod
	}
	return next
}

func (w *Worker) hasAnyUnacked() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.unacked) > 0
}

// currentPollPeriod 返回当前配置的轮询间隔。
//
// 注意：如果 server 通过 nextPollAfterSeconds 建议了更长的间隔，
// 本轮会继续按建议值等待，新配置在下一轮生效。
func (w *Worker) currentPollPeriod() time.Duration {
	if w.pollPeriodFn != nil {
		if d := w.pollPeriodFn(); d > 0 {
			return d
		}
	}
	return w.pollPeriod
}

// currentDeviceID 返回当前设备 ID。
func (w *Worker) currentDeviceID() string {
	if w.deviceIDFn != nil {
		if id := w.deviceIDFn(); id != "" {
			return id
		}
	}
	return w.deviceID
}

func clampPoll(d time.Duration) time.Duration {
	if d < minPollPeriod {
		return minPollPeriod
	}
	if d > maxPollPeriod {
		return maxPollPeriod
	}
	return d
}
