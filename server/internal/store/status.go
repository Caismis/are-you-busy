package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// StatusSnapshot 是一次融合状态计算结果的历史快照。
type StatusSnapshot struct {
	ID         int64
	ComputedAt time.Time
	State      string
	Source     string
	Payload    []byte // presence.UserStatus 的 JSON
}

// SaveStatusSnapshot 追加一条状态快照。
func (s *Store) SaveStatusSnapshot(ctx context.Context, snap StatusSnapshot) (StatusSnapshot, error) {
	if snap.ComputedAt.IsZero() {
		snap.ComputedAt = s.Now()
	}
	payload := string(snap.Payload)
	if payload == "" {
		payload = "{}"
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO status_snapshots (computed_at, state, source, payload) VALUES (?, ?, ?, ?)`,
		FormatTime(snap.ComputedAt), snap.State, snap.Source, payload)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("store: save status snapshot: %w", err)
	}
	id, _ := res.LastInsertId()
	snap.ID = id
	return snap, nil
}

// LatestStatusSnapshot 返回最近一条状态快照。
func (s *Store) LatestStatusSnapshot(ctx context.Context) (*StatusSnapshot, error) {
	var (
		snap StatusSnapshot
		at   string
		body jsonText
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, computed_at, state, source, payload FROM status_snapshots
		 ORDER BY computed_at DESC, id DESC LIMIT 1`).
		Scan(&snap.ID, &at, &snap.State, &snap.Source, &body)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: status snapshot", ErrNotFound)
		}
		return nil, fmt.Errorf("store: query latest status: %w", err)
	}
	if snap.ComputedAt, err = scanTime(at); err != nil {
		return nil, err
	}
	snap.Payload = []byte(body)
	return &snap, nil
}

// ExplicitState 是用户或 Agent 主动设置的状态，会覆盖信号推断结果。
type ExplicitState struct {
	ID               string
	Agent            string
	State            string
	Interruptibility float64
	Note             string
	Until            *time.Time // nil 表示"直到被清除"
	CreatedAt        time.Time
	ClearedAt        *time.Time
}

// SetExplicitState 写入一条新的主动状态，并清除之前所有未清除的主动状态。
func (s *Store) SetExplicitState(ctx context.Context, in ExplicitState) (ExplicitState, error) {
	if in.State == "" {
		return ExplicitState{}, fmt.Errorf("store: explicit state: state is required")
	}
	now := s.Now()
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	if in.ID == "" {
		in.ID = newID()
	}
	if in.Until != nil {
		u := in.Until.UTC()
		in.Until = &u
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ExplicitState{}, fmt.Errorf("store: begin explicit state: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE explicit_states SET cleared_at = ? WHERE cleared_at IS NULL`,
		FormatTime(now)); err != nil {
		return ExplicitState{}, fmt.Errorf("store: clear explicit state: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO explicit_states (id, agent, state, interruptibility, note, until_at, created_at, cleared_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL)`,
		in.ID, in.Agent, in.State, in.Interruptibility, in.Note,
		formatTimePtr(in.Until), FormatTime(in.CreatedAt)); err != nil {
		return ExplicitState{}, fmt.Errorf("store: insert explicit state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ExplicitState{}, fmt.Errorf("store: commit explicit state: %w", err)
	}
	return in, nil
}

const explicitColumns = `id, agent, state, interruptibility, note, until_at, created_at, cleared_at`

func scanExplicit(sc interface{ Scan(...any) error }) (ExplicitState, error) {
	var (
		e       ExplicitState
		until   sql.NullString
		created string
		cleared sql.NullString
	)
	if err := sc.Scan(&e.ID, &e.Agent, &e.State, &e.Interruptibility, &e.Note, &until, &created, &cleared); err != nil {
		return ExplicitState{}, err
	}
	var err error
	if e.Until, err = scanTimePtr(until); err != nil {
		return ExplicitState{}, err
	}
	if e.CreatedAt, err = scanTime(created); err != nil {
		return ExplicitState{}, err
	}
	if e.ClearedAt, err = scanTimePtr(cleared); err != nil {
		return ExplicitState{}, err
	}
	return e, nil
}

// ActiveExplicitState 返回当前有效的主动状态（未清除且未过期）。
func (s *Store) ActiveExplicitState(ctx context.Context, now time.Time) (*ExplicitState, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+explicitColumns+` FROM explicit_states
		WHERE cleared_at IS NULL AND (until_at IS NULL OR until_at > ?)
		ORDER BY created_at DESC LIMIT 1`, FormatTime(now))
	e, err := scanExplicit(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: active explicit state", ErrNotFound)
		}
		return nil, fmt.Errorf("store: query explicit state: %w", err)
	}
	return &e, nil
}

// ClearExplicitState 清除所有有效主动状态，返回清除条数。
func (s *Store) ClearExplicitState(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE explicit_states SET cleared_at = ? WHERE cleared_at IS NULL`, FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("store: clear explicit state: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// FocusTimer 是用户主动开启的专注计时器。
type FocusTimer struct {
	ID              string
	Label           string
	DurationSeconds int
	StartedAt       time.Time
	ExpectedEndAt   time.Time
	State           string // active / completed / cancelled
	CreatedAt       time.Time
	EndedAt         *time.Time
}

// StartFocusTimer 开始一个专注计时器，并取消此前仍 active 的计时器。
func (s *Store) StartFocusTimer(ctx context.Context, in FocusTimer) (FocusTimer, error) {
	if in.DurationSeconds <= 0 {
		return FocusTimer{}, fmt.Errorf("store: focus timer: duration must be positive")
	}
	now := s.Now()
	if in.StartedAt.IsZero() {
		in.StartedAt = now
	}
	in.StartedAt = in.StartedAt.UTC()
	if in.ExpectedEndAt.IsZero() {
		in.ExpectedEndAt = in.StartedAt.Add(time.Duration(in.DurationSeconds) * time.Second)
	}
	in.ExpectedEndAt = in.ExpectedEndAt.UTC()
	if in.ID == "" {
		in.ID = newID()
	}
	in.State = "active"
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return FocusTimer{}, fmt.Errorf("store: begin focus timer: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE focus_timers SET state = 'cancelled', ended_at = ? WHERE state = 'active'`,
		FormatTime(now)); err != nil {
		return FocusTimer{}, fmt.Errorf("store: cancel previous focus timer: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO focus_timers (id, label, duration_seconds, started_at, expected_end_at, state, created_at, ended_at)
		VALUES (?, ?, ?, ?, ?, 'active', ?, NULL)`,
		in.ID, in.Label, in.DurationSeconds, FormatTime(in.StartedAt),
		FormatTime(in.ExpectedEndAt), FormatTime(in.CreatedAt)); err != nil {
		return FocusTimer{}, fmt.Errorf("store: insert focus timer: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return FocusTimer{}, fmt.Errorf("store: commit focus timer: %w", err)
	}
	return in, nil
}

const focusColumns = `id, label, duration_seconds, started_at, expected_end_at, state, created_at, ended_at`

func scanFocus(sc interface{ Scan(...any) error }) (FocusTimer, error) {
	var (
		f       FocusTimer
		started string
		end     string
		created string
		ended   sql.NullString
	)
	if err := sc.Scan(&f.ID, &f.Label, &f.DurationSeconds, &started, &end, &f.State, &created, &ended); err != nil {
		return FocusTimer{}, err
	}
	var err error
	if f.StartedAt, err = scanTime(started); err != nil {
		return FocusTimer{}, err
	}
	if f.ExpectedEndAt, err = scanTime(end); err != nil {
		return FocusTimer{}, err
	}
	if f.CreatedAt, err = scanTime(created); err != nil {
		return FocusTimer{}, err
	}
	if f.EndedAt, err = scanTimePtr(ended); err != nil {
		return FocusTimer{}, err
	}
	return f, nil
}

// ActiveFocusTimer 返回当前仍在计时的专注计时器。
func (s *Store) ActiveFocusTimer(ctx context.Context, now time.Time) (*FocusTimer, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+focusColumns+` FROM focus_timers
		WHERE state = 'active' AND expected_end_at > ?
		ORDER BY started_at DESC LIMIT 1`, FormatTime(now))
	f, err := scanFocus(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: active focus timer", ErrNotFound)
		}
		return nil, fmt.Errorf("store: query focus timer: %w", err)
	}
	return &f, nil
}

// FinishDueFocusTimers 把已到期的 active 计时器标记为 completed，返回条数。
func (s *Store) FinishDueFocusTimers(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE focus_timers SET state = 'completed', ended_at = ?
		WHERE state = 'active' AND expected_end_at <= ?`, FormatTime(now), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("store: finish focus timers: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// CancelFocusTimer 取消指定计时器（若仍 active）。
func (s *Store) CancelFocusTimer(ctx context.Context, id string, now time.Time) (FocusTimer, error) {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE focus_timers SET state = 'cancelled', ended_at = ? WHERE id = ? AND state = 'active'`,
		FormatTime(now), id); err != nil {
		return FocusTimer{}, fmt.Errorf("store: cancel focus timer: %w", err)
	}
	return s.GetFocusTimer(ctx, id)
}

// GetFocusTimer 按 ID 查询计时器。
func (s *Store) GetFocusTimer(ctx context.Context, id string) (FocusTimer, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+focusColumns+` FROM focus_timers WHERE id = ?`, id)
	f, err := scanFocus(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return FocusTimer{}, fmt.Errorf("%w: focus timer %q", ErrNotFound, id)
		}
		return FocusTimer{}, fmt.Errorf("store: get focus timer: %w", err)
	}
	return f, nil
}

// ListFocusTimers 返回最近的计时器，最新的在前。
func (s *Store) ListFocusTimers(ctx context.Context, limit int) ([]FocusTimer, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+focusColumns+` FROM focus_timers ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list focus timers: %w", err)
	}
	defer rows.Close()
	out := make([]FocusTimer, 0, limit)
	for rows.Next() {
		f, err := scanFocus(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan focus timer: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
