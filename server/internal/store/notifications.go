package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 通知状态。
const (
	NotificationQueued    = "queued"
	NotificationScheduled = "scheduled"
	NotificationDelivered = "delivered"
	NotificationRead      = "read"
	NotificationDismissed = "dismissed"
	NotificationExpired   = "expired"
	NotificationCancelled = "cancelled"
)

// 通知优先级。
const (
	PriorityUrgent = "urgent"
	PriorityHigh   = "high"
	PriorityNormal = "normal"
	PriorityLow    = "low"
)

// 投递策略。
const (
	PolicyImmediate      = "immediate"
	PolicyNextBreakpoint = "next_breakpoint"
	PolicyBatch          = "batch"
)

// Notification 是一条待投递给用户的 Agent 通知。
type Notification struct {
	ID             string
	SourceAgent    string
	Title          string
	Body           string
	Priority       string
	DeliveryPolicy string
	Category       string // 可选：approval / task / alert / info，用于表达语义（MCP 层可不填）
	State          string
	TargetDevice   string // 空表示任意设备
	DeliverAfter   *time.Time
	ExpiresAt      *time.Time
	ScheduledFor   *time.Time
	DeliveredAt    *time.Time
	ReadAt         *time.Time
	DismissedAt    *time.Time
	Attempts       int
	LastError      string
	Metadata       []byte
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

const notificationColumns = `id, source_agent, title, body, priority, delivery_policy, category, state,
	target_device, deliver_after, expires_at, scheduled_for, delivered_at, read_at, dismissed_at,
	attempts, last_error, metadata, created_at, updated_at`

func scanNotification(sc interface{ Scan(...any) error }) (Notification, error) {
	var (
		n                                     Notification
		deliverAfter, expiresAt, scheduledFor sql.NullString
		deliveredAt, readAt, dismissedAt      sql.NullString
		metadata                              jsonText
		createdAt, updatedAt                  string
	)
	err := sc.Scan(&n.ID, &n.SourceAgent, &n.Title, &n.Body, &n.Priority, &n.DeliveryPolicy,
		&n.Category, &n.State, &n.TargetDevice, &deliverAfter, &expiresAt, &scheduledFor,
		&deliveredAt, &readAt, &dismissedAt, &n.Attempts, &n.LastError, &metadata,
		&createdAt, &updatedAt)
	if err != nil {
		return Notification{}, err
	}
	if n.DeliverAfter, err = scanTimePtr(deliverAfter); err != nil {
		return Notification{}, err
	}
	if n.ExpiresAt, err = scanTimePtr(expiresAt); err != nil {
		return Notification{}, err
	}
	if n.ScheduledFor, err = scanTimePtr(scheduledFor); err != nil {
		return Notification{}, err
	}
	if n.DeliveredAt, err = scanTimePtr(deliveredAt); err != nil {
		return Notification{}, err
	}
	if n.ReadAt, err = scanTimePtr(readAt); err != nil {
		return Notification{}, err
	}
	if n.DismissedAt, err = scanTimePtr(dismissedAt); err != nil {
		return Notification{}, err
	}
	if n.CreatedAt, err = scanTime(createdAt); err != nil {
		return Notification{}, err
	}
	if n.UpdatedAt, err = scanTime(updatedAt); err != nil {
		return Notification{}, err
	}
	n.Metadata = []byte(metadata)
	return n, nil
}

// CreateNotification 插入一条通知。ID 为空时自动生成，时间字段为空时填 now。
func (s *Store) CreateNotification(ctx context.Context, n Notification) (Notification, error) {
	if n.ID == "" {
		n.ID = newID()
	}
	now := s.Now()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	if n.UpdatedAt.IsZero() {
		n.UpdatedAt = n.CreatedAt
	}
	if n.State == "" {
		n.State = NotificationQueued
	}
	metadata := any(nil)
	if len(n.Metadata) > 0 {
		metadata = string(n.Metadata)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notifications (`+notificationColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.SourceAgent, n.Title, n.Body, n.Priority, n.DeliveryPolicy, n.Category, n.State,
		n.TargetDevice, formatTimePtr(n.DeliverAfter), formatTimePtr(n.ExpiresAt),
		formatTimePtr(n.ScheduledFor), formatTimePtr(n.DeliveredAt), formatTimePtr(n.ReadAt),
		formatTimePtr(n.DismissedAt), n.Attempts, n.LastError, metadata,
		FormatTime(n.CreatedAt), FormatTime(n.UpdatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return Notification{}, fmt.Errorf("%w: notification %q", ErrConflict, n.ID)
		}
		return Notification{}, fmt.Errorf("store: create notification: %w", err)
	}
	return n, nil
}

// GetNotification 按 ID 查询通知。
func (s *Store) GetNotification(ctx context.Context, id string) (*Notification, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+notificationColumns+` FROM notifications WHERE id = ?`, id)
	n, err := scanNotification(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: notification %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get notification: %w", err)
	}
	return &n, nil
}

// NotificationFilter 是通知列表查询条件。
type NotificationFilter struct {
	States       []string
	Priorities   []string
	SourceAgent  string
	TargetDevice string
	Limit        int
}

// ListNotifications 按条件查询通知，按"优先级降序、创建时间升序"排列。
func (s *Store) ListNotifications(ctx context.Context, f NotificationFilter) ([]Notification, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	var (
		where []string
		args  []any
	)
	if len(f.States) > 0 {
		where = append(where, "state IN ("+placeholders(len(f.States))+")")
		for _, v := range f.States {
			args = append(args, v)
		}
	}
	if len(f.Priorities) > 0 {
		where = append(where, "priority IN ("+placeholders(len(f.Priorities))+")")
		for _, v := range f.Priorities {
			args = append(args, v)
		}
	}
	if f.SourceAgent != "" {
		where = append(where, "source_agent = ?")
		args = append(args, f.SourceAgent)
	}
	if f.TargetDevice != "" {
		where = append(where, "(target_device = '' OR target_device = ?)")
		args = append(args, f.TargetDevice)
	}
	q := `SELECT ` + notificationColumns + ` FROM notifications`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += ` ORDER BY ` + priorityOrderSQL + `, created_at ASC LIMIT ?`
	args = append(args, f.Limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list notifications: %w", err)
	}
	defer rows.Close()
	out := make([]Notification, 0, f.Limit)
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan notification: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// priorityOrderSQL 把优先级映射成可排序的数值（高优先级在前）。
const priorityOrderSQL = `CASE priority
	WHEN 'urgent' THEN 4 WHEN 'high' THEN 3 WHEN 'normal' THEN 2 WHEN 'low' THEN 1 ELSE 0 END DESC`

// UpdateNotification 全量更新一条通知的可变字段（按 ID）。
func (s *Store) UpdateNotification(ctx context.Context, n Notification) error {
	if n.ID == "" {
		return errors.New("store: update notification: id is required")
	}
	if n.UpdatedAt.IsZero() {
		n.UpdatedAt = s.Now()
	}
	metadata := any(nil)
	if len(n.Metadata) > 0 {
		metadata = string(n.Metadata)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE notifications SET
		  source_agent = ?, title = ?, body = ?, priority = ?, delivery_policy = ?, category = ?,
		  state = ?, target_device = ?, deliver_after = ?, expires_at = ?, scheduled_for = ?,
		  delivered_at = ?, read_at = ?, dismissed_at = ?, attempts = ?, last_error = ?,
		  metadata = ?, created_at = ?, updated_at = ?
		WHERE id = ?`,
		n.SourceAgent, n.Title, n.Body, n.Priority, n.DeliveryPolicy, n.Category, n.State,
		n.TargetDevice, formatTimePtr(n.DeliverAfter), formatTimePtr(n.ExpiresAt),
		formatTimePtr(n.ScheduledFor), formatTimePtr(n.DeliveredAt), formatTimePtr(n.ReadAt),
		formatTimePtr(n.DismissedAt), n.Attempts, n.LastError, metadata,
		FormatTime(n.CreatedAt), FormatTime(n.UpdatedAt), n.ID)
	if err != nil {
		return fmt.Errorf("store: update notification: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: notification %q", ErrNotFound, n.ID)
	}
	return nil
}

// DeleteNotification 物理删除一条通知（一般用取消状态代替）。
func (s *Store) DeleteNotification(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete notification: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: notification %q", ErrNotFound, id)
	}
	return nil
}

// ExpireNotifications 把已过期且尚未投递的通知标记为 expired，返回条数。
func (s *Store) ExpireNotifications(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE notifications SET state = 'expired', updated_at = ?
		WHERE state IN ('queued', 'scheduled') AND expires_at IS NOT NULL AND expires_at <= ?`,
		FormatTime(now), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("store: expire notifications: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ClaimNotifications 原子地领取最多 limit 条可投递通知，并把它们标记为 delivered。
//
// 候选条件：state ∈ {queued, scheduled}、deliver_after 已到、未过期、
// target_device 为空或等于 deviceID；按优先级从高到低、创建时间从早到晚。
// allow 为 nil 时不做额外过滤。整个查询 + 更新在同一个事务内完成，
// 多设备并发拉取时同一通知只会被一个设备领走。
func (s *Store) ClaimNotifications(
	ctx context.Context,
	now time.Time,
	deviceID string,
	limit int,
	allow func(Notification) bool,
) ([]Notification, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("store: begin claim: %w", err)
	}
	defer tx.Rollback()

	const candidateLimit = 500
	rows, err := tx.QueryContext(ctx, `
		SELECT `+notificationColumns+` FROM notifications
		WHERE state IN ('queued', 'scheduled')
		  AND (deliver_after IS NULL OR deliver_after <= ?)
		  AND (expires_at IS NULL OR expires_at > ?)
		  AND (target_device = '' OR target_device = ?)
		ORDER BY `+priorityOrderSQL+`, created_at ASC LIMIT ?`,
		FormatTime(now), FormatTime(now), deviceID, candidateLimit)
	if err != nil {
		return nil, fmt.Errorf("store: select claimable notifications: %w", err)
	}
	var candidates []Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: scan claimable notification: %w", err)
		}
		candidates = append(candidates, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("store: iterate claimable notifications: %w", err)
	}
	// 必须先关闭 rows 再执行 UPDATE：连接池只有 1 条连接，且事务内同一连接不能并发使用。
	rows.Close()

	claimed := make([]Notification, 0, limit)
	for i := range candidates {
		if len(claimed) >= limit {
			break
		}
		n := candidates[i]
		if allow != nil && !allow(n) {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE notifications SET state = 'delivered', attempts = attempts + 1,
			  delivered_at = ?, scheduled_for = COALESCE(scheduled_for, ?), updated_at = ?
			WHERE id = ? AND state IN ('queued', 'scheduled')`,
			FormatTime(now), FormatTime(now), FormatTime(now), n.ID)
		if err != nil {
			return nil, fmt.Errorf("store: claim notification %q: %w", n.ID, err)
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			continue
		}
		delivered := now
		scheduled := now
		if n.ScheduledFor != nil {
			scheduled = *n.ScheduledFor
		}
		n.State = NotificationDelivered
		n.Attempts++
		n.DeliveredAt = &delivered
		n.ScheduledFor = &scheduled
		n.UpdatedAt = now
		claimed = append(claimed, n)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: commit claim: %w", err)
	}
	return claimed, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// CountNotifications 返回满足条件的通知数量。
func (s *Store) CountNotifications(ctx context.Context, f NotificationFilter) (int, error) {
	var (
		where []string
		args  []any
	)
	if len(f.States) > 0 {
		where = append(where, "state IN ("+placeholders(len(f.States))+")")
		for _, v := range f.States {
			args = append(args, v)
		}
	}
	if len(f.Priorities) > 0 {
		where = append(where, "priority IN ("+placeholders(len(f.Priorities))+")")
		for _, v := range f.Priorities {
			args = append(args, v)
		}
	}
	if f.SourceAgent != "" {
		where = append(where, "source_agent = ?")
		args = append(args, f.SourceAgent)
	}
	if f.TargetDevice != "" {
		where = append(where, "(target_device = '' OR target_device = ?)")
		args = append(args, f.TargetDevice)
	}
	q := `SELECT COUNT(*) FROM notifications`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	var n int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count notifications: %w", err)
	}
	return n, nil
}
