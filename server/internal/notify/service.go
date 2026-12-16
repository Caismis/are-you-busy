package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/attention-gateway/server/internal/store"
)

const (
	maxTitleRunes = 200
	maxBodyRunes  = 20000
	maxMetadata   = 64 * 1024
	maxAttempts   = 5

	// 客户端拉取/展示/回执通常在同一次网络可达窗口内完成。两分钟已经覆盖
	// 亮屏轮询周期和短暂抖动；更久还没有任何 ACK 就按「领取后丢失」重试。
	deliveryConfirmationTimeout = 2 * time.Minute
)

// DeliveryConfirmationTimeout 返回「领取后等待客户端确认」的租约时长。
//
// 导出让 API 层可以按它给批量大小封顶：客户端逐条展示通知需要时间，
// 一轮领取超过租约覆盖能力的条数，迟到的条目会被回收重投、空耗 attempts。
func DeliveryConfirmationTimeout() time.Duration {
	return deliveryConfirmationTimeout
}

// Service 是通知队列的服务入口。
type Service struct {
	st  *store.Store
	now func() time.Time
	// SQLite 写入本身是单连接，但「读出状态 -> 判断 -> 全量写回」仍可能和另一个
	// 请求交错。通知量低，直接串行化所有状态修改，避免用旧快照覆盖已接受的回执。
	mu sync.Mutex
}

// New 创建通知服务。
func New(st *store.Store) *Service {
	return &Service{st: st, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock 注入时钟（测试用）。
func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

// SubmitInput 是创建通知的输入。
type SubmitInput struct {
	SourceAgent    string
	Title          string
	Body           string
	Priority       string
	DeliveryPolicy string
	Category       string
	TargetDevice   string
	DeliverAfter   *time.Time
	ExpiresAt      *time.Time
	Metadata       map[string]any
}

// Submit 校验并入库一条通知，初始状态为 queued。
func (s *Service) Submit(ctx context.Context, in SubmitInput) (store.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	source := strings.TrimSpace(in.SourceAgent)
	if source == "" {
		return store.Notification{}, fmt.Errorf("%w: sourceAgent is required", ErrInvalid)
	}
	title := strings.TrimSpace(in.Title)
	body := strings.TrimSpace(in.Body)
	if title == "" && body == "" {
		return store.Notification{}, fmt.Errorf("%w: title or body is required", ErrInvalid)
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return store.Notification{}, fmt.Errorf("%w: title exceeds %d characters", ErrInvalid, maxTitleRunes)
	}
	if utf8.RuneCountInString(body) > maxBodyRunes {
		return store.Notification{}, fmt.Errorf("%w: body exceeds %d characters", ErrInvalid, maxBodyRunes)
	}
	priority, err := normalizePriority(in.Priority)
	if err != nil {
		return store.Notification{}, err
	}
	policy, err := normalizePolicy(in.DeliveryPolicy)
	if err != nil {
		return store.Notification{}, err
	}
	expires := normalizeTimePtr(in.ExpiresAt)
	if expires != nil && !expires.After(now) {
		return store.Notification{}, fmt.Errorf("%w: expiresAt must be in the future", ErrInvalid)
	}
	deliverAfter := normalizeTimePtr(in.DeliverAfter)
	if deliverAfter != nil && expires != nil && !expires.After(*deliverAfter) {
		return store.Notification{}, fmt.Errorf("%w: expiresAt must be after deliverAfter", ErrInvalid)
	}
	var metadata []byte
	if len(in.Metadata) > 0 {
		metadata, err = json.Marshal(in.Metadata)
		if err != nil {
			return store.Notification{}, fmt.Errorf("%w: metadata is not serializable: %v", ErrInvalid, err)
		}
		if len(metadata) > maxMetadata {
			return store.Notification{}, fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalid, maxMetadata)
		}
	}

	n := store.Notification{
		SourceAgent:    source,
		Title:          title,
		Body:           body,
		Priority:       priority,
		DeliveryPolicy: policy,
		Category:       strings.ToLower(strings.TrimSpace(in.Category)),
		State:          store.NotificationQueued,
		TargetDevice:   strings.TrimSpace(in.TargetDevice),
		DeliverAfter:   deliverAfter,
		ExpiresAt:      expires,
		Metadata:       metadata,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	out, err := s.st.CreateNotification(ctx, n)
	if err != nil {
		return store.Notification{}, err
	}
	return out, nil
}

// Get 按 ID 查询通知。
func (s *Service) Get(ctx context.Context, id string) (store.Notification, error) {
	n, err := s.st.GetNotification(ctx, id)
	if err != nil {
		return store.Notification{}, err
	}
	return *n, nil
}

// List 查询通知列表。
func (s *Service) List(ctx context.Context, f store.NotificationFilter) ([]store.Notification, error) {
	return s.st.ListNotifications(ctx, f)
}

// Count 统计通知数量。
func (s *Service) Count(ctx context.Context, f store.NotificationFilter) (int, error) {
	return s.st.CountNotifications(ctx, f)
}

// Update 修改仍未被任何设备领取的 queued/scheduled 通知。
// 一旦发生过领取，即使租约恢复重新入队也不能再编辑，因为客户端可能已经展示过旧内容。
// mutate 只能修改字段，不能修改状态；返回错误会中止更新。
func (s *Service) Update(ctx context.Context, id string, mutate func(*store.Notification) error) (store.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n, err := s.Get(ctx, id)
	if err != nil {
		return store.Notification{}, err
	}
	if !Pending(n.State) {
		return store.Notification{}, fmt.Errorf("%w: notification %s is %s, cannot update", ErrInvalidState, id, n.State)
	}
	if n.Attempts > 0 || n.DeliveredAt != nil {
		return store.Notification{}, fmt.Errorf(
			"%w: notification %s was already claimed; cancel it and create a replacement instead of editing",
			ErrInvalidState, id,
		)
	}
	originalState := n.State
	if mutate != nil {
		if err := mutate(&n); err != nil {
			return store.Notification{}, err
		}
	}
	n.State = originalState
	if err := s.validateUpdated(&n); err != nil {
		return store.Notification{}, err
	}
	n.UpdatedAt = s.now()
	if err := s.st.UpdateNotification(ctx, n); err != nil {
		return store.Notification{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) validateUpdated(n *store.Notification) error {
	n.Title = strings.TrimSpace(n.Title)
	n.Body = strings.TrimSpace(n.Body)
	if n.Title == "" && n.Body == "" {
		return fmt.Errorf("%w: title or body is required", ErrInvalid)
	}
	if utf8.RuneCountInString(n.Title) > maxTitleRunes {
		return fmt.Errorf("%w: title exceeds %d characters", ErrInvalid, maxTitleRunes)
	}
	if utf8.RuneCountInString(n.Body) > maxBodyRunes {
		return fmt.Errorf("%w: body exceeds %d characters", ErrInvalid, maxBodyRunes)
	}
	if !PriorityValid(n.Priority) {
		return fmt.Errorf("%w: unknown priority %q", ErrInvalid, n.Priority)
	}
	if !DeliveryPolicyValid(n.DeliveryPolicy) {
		return fmt.Errorf("%w: unknown deliveryPolicy %q", ErrInvalid, n.DeliveryPolicy)
	}
	now := s.now()
	n.DeliverAfter = normalizeTimePtr(n.DeliverAfter)
	n.ExpiresAt = normalizeTimePtr(n.ExpiresAt)
	if n.ExpiresAt != nil && !n.ExpiresAt.After(now) {
		return fmt.Errorf("%w: expiresAt must be in the future", ErrInvalid)
	}
	if n.DeliverAfter != nil && n.ExpiresAt != nil && !n.ExpiresAt.After(*n.DeliverAfter) {
		return fmt.Errorf("%w: expiresAt must be after deliverAfter", ErrInvalid)
	}
	n.SourceAgent = strings.TrimSpace(n.SourceAgent)
	n.TargetDevice = strings.TrimSpace(n.TargetDevice)
	n.Category = strings.ToLower(strings.TrimSpace(n.Category))
	return nil
}

// Cancel 取消一条仍处于 queued/scheduled 的通知；租约恢复后重新排队的通知也可取消。已取消时幂等返回。
func (s *Service) Cancel(ctx context.Context, id string) (store.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n, err := s.Get(ctx, id)
	if err != nil {
		return store.Notification{}, err
	}
	if n.State == StateCancelled {
		return n, nil
	}
	if !CanTransition(n.State, StateCancelled) {
		return store.Notification{}, fmt.Errorf("%w: notification %s is %s, cannot cancel", ErrInvalidState, id, n.State)
	}
	n.State = StateCancelled
	n.UpdatedAt = s.now()
	if err := s.st.UpdateNotification(ctx, n); err != nil {
		return store.Notification{}, err
	}
	return s.Get(ctx, id)
}

// AckInput 是投递结果上报。
type AckInput struct {
	// State 是 ACK 结果值：delivered / read / dismissed / failed。
	// failed 不是 lifecycle state；server 会把它解释成 queued 重试或 expired。
	State string
	Error string // failed 时的原因
}

// Ack 上报投递结果并推进状态机。
func (s *Service) Ack(ctx context.Context, id string, in AckInput) (store.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	target := strings.ToLower(strings.TrimSpace(in.State))
	if target == "" {
		return store.Notification{}, fmt.Errorf("%w: ack state is required", ErrInvalid)
	}
	now := s.now()

	var n store.Notification
	var err error
	// delivered ACK 与后台恢复可能并发：先读时还是 delivered，条件更新时恢复已经赢了。
	// 这时不能把这个 ACK 当成成功却丢掉；重新读较新的状态，并按较新的状态走下面的语义。
	for range 3 {
		n, err = s.Get(ctx, id)
		if err != nil {
			return store.Notification{}, err
		}
		if target != StateDelivered || n.State != StateDelivered {
			break
		}
		// Claim 已经提前把状态写成 delivered，所以重复 delivered ACK 也必须显式写入
		// delivery_confirmed_at；否则后台恢复任务无法区分「客户端确认过」和「领取后死亡」。
		confirmed, err := s.st.ConfirmDelivered(ctx, id, now)
		if err != nil {
			return store.Notification{}, err
		}
		if confirmed {
			return s.Get(ctx, id)
		}
	}
	if target == StateDelivered && n.State == StateDelivered {
		return store.Notification{}, fmt.Errorf("%w: delivery confirmation is racing recovery", ErrInvalidState)
	}

	expiredAfterClaim := n.State == StateExpired && n.DeliveredAt != nil
	pendingWithoutClaim := (n.State == StateQueued || n.State == StateScheduled) && n.DeliveredAt == nil
	switch target {
	case StateDelivered:
		if !expiredAfterClaim && (pendingWithoutClaim || !CanTransition(n.State, StateDelivered)) {
			return store.Notification{}, fmt.Errorf("%w: %s -> delivered", ErrInvalidState, n.State)
		}
		// recovery 的 attempts 耗尽或重排队后的 expiresAt 到期，都可能先把通知标成
		// 管理性 expired；迟到的 delivered ACK 是客户端确实展示过的证据，必须恢复成 delivered。
		n.State = StateDelivered
		if n.DeliveredAt == nil {
			n.DeliveredAt = &now
		}
		if n.DeliveryConfirmedAt == nil {
			n.DeliveryConfirmedAt = &now
		}
		n.LastError = ""

	case StateRead:
		if n.State == StateRead {
			return n, nil
		}
		if !expiredAfterClaim && (pendingWithoutClaim || !CanTransition(n.State, StateRead)) {
			return store.Notification{}, fmt.Errorf("%w: %s -> read", ErrInvalidState, n.State)
		}
		n.State = StateRead
		n.ReadAt = &now
		if n.DeliveredAt == nil {
			n.DeliveredAt = &now
		}
		if n.DeliveryConfirmedAt == nil {
			n.DeliveryConfirmedAt = &now
		}
		n.LastError = ""

	case StateDismissed:
		if n.State == StateDismissed {
			return n, nil
		}
		if !expiredAfterClaim && (pendingWithoutClaim || !CanTransition(n.State, StateDismissed)) {
			return store.Notification{}, fmt.Errorf("%w: %s -> dismissed", ErrInvalidState, n.State)
		}
		n.State = StateDismissed
		n.DismissedAt = &now
		if n.ReadAt == nil {
			n.ReadAt = &now
		}
		if n.DeliveryConfirmedAt == nil {
			n.DeliveryConfirmedAt = &now
		}
		n.LastError = ""

	case "failed":
		if n.State != StateDelivered && n.State != StateScheduled {
			return store.Notification{}, fmt.Errorf("%w: %s -> failed", ErrInvalidState, n.State)
		}
		if n.State == StateDelivered && n.DeliveryConfirmedAt != nil {
			// 已有客户端确认收到后，较早尝试的迟到 failed 不能把这次成功投递撤掉。
			return n, nil
		}
		if n.Attempts >= maxAttempts {
			n.State = StateExpired
			n.LastError = strings.TrimSpace(in.Error)
			n.UpdatedAt = now
			if err := s.st.UpdateNotification(ctx, n); err != nil {
				return store.Notification{}, err
			}
			return s.Get(ctx, id)
		}
		n.State = StateQueued
		n.LastError = strings.TrimSpace(in.Error)
		// delivered_at 是「至少被领取过」的历史证据；本次展示失败不能抹掉之前某次
		// 可能已经展示过的事实。租约查询只看 state=delivered 的行，queued 下旧值不会误触发。
		n.DeliveryConfirmedAt = nil
		n.ScheduledFor = nil
		n.UpdatedAt = now
		if err := s.st.UpdateNotification(ctx, n); err != nil {
			return store.Notification{}, err
		}
		return s.Get(ctx, id)

	default:
		return store.Notification{}, fmt.Errorf("%w: unknown ack state %q", ErrInvalid, target)
	}

	n.UpdatedAt = now
	if err := s.st.UpdateNotification(ctx, n); err != nil {
		return store.Notification{}, err
	}
	return s.Get(ctx, id)
}

// ClaimDue 原子领取最多 limit 条可投递通知并标记为 delivered。
// allow 为 nil 表示不额外过滤；breakpoint 包用它实现按窗口/优先级投递。
func (s *Service) ClaimDue(
	ctx context.Context,
	now time.Time,
	deviceID string,
	limit int,
	allow func(store.Notification) bool,
) ([]store.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.ClaimNotifications(ctx, now, deviceID, limit, allow)
}

// Schedule 把 queued 通知标记为 scheduled（表示已排到某个窗口）。
func (s *Service) Schedule(ctx context.Context, ids []string, at time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(ids) > 200 {
		ids = ids[:200]
	}
	changed := 0
	for _, id := range ids {
		n, err := s.Get(ctx, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return changed, err
		}
		if n.State != StateQueued {
			continue
		}
		n.State = StateScheduled
		n.ScheduledFor = &at
		n.UpdatedAt = s.now()
		if err := s.st.UpdateNotification(ctx, n); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// RecoverUnconfirmedDeliveries 把「领取后超时没有任何 ACK」的通知重新入队。
// 返回重新入队或转为 expired 的总条数。
func (s *Service) RecoverUnconfirmedDeliveries(ctx context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.st.RecoverUnconfirmedDeliveries(ctx, now, now.Add(-deliveryConfirmationTimeout), maxAttempts)
}

// ExpireDue 把 expiresAt 到期且仍处在 queued/scheduled 的通知标记为 expired，返回条数。
func (s *Service) ExpireDue(ctx context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.st.ExpireNotifications(ctx, now)
}

// PendingCount 返回队列中待投递的通知数。
func (s *Service) PendingCount(ctx context.Context) (int, error) {
	return s.st.CountNotifications(ctx, store.NotificationFilter{
		States: []string{StateQueued, StateScheduled},
	})
}

func normalizeTimePtr(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}
