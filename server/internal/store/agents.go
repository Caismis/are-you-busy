package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Agent 是一个已注册的 Agent 身份。
type Agent struct {
	AgentID      string
	Name         string
	Platform     string
	Description  string
	Capabilities []byte // JSON 数组
	CreatedAt    time.Time
	LastSeenAt   time.Time
}

// UpsertAgent 注册或更新一个 Agent。已存在时保留 CreatedAt，刷新其余字段。
func (s *Store) UpsertAgent(ctx context.Context, a Agent) (Agent, error) {
	if a.AgentID == "" {
		return Agent{}, errors.New("store: agent id is required")
	}
	now := s.Now()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.LastSeenAt = now
	capabilities := any(nil)
	if len(a.Capabilities) > 0 {
		capabilities = string(a.Capabilities)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (agent_id, name, platform, description, capabilities, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(agent_id) DO UPDATE SET
		  name = excluded.name,
		  platform = excluded.platform,
		  description = excluded.description,
		  capabilities = excluded.capabilities,
		  last_seen_at = excluded.last_seen_at`,
		a.AgentID, a.Name, a.Platform, a.Description, capabilities,
		FormatTime(a.CreatedAt), FormatTime(a.LastSeenAt))
	if err != nil {
		return Agent{}, fmt.Errorf("store: upsert agent: %w", err)
	}
	// 冲突更新时 created_at 保持原值，回读以返回真实值。
	stored, err := s.GetAgent(ctx, a.AgentID)
	if err != nil {
		return Agent{}, err
	}
	return *stored, nil
}

const agentColumns = `agent_id, name, platform, description, capabilities, created_at, last_seen_at`

func scanAgent(sc interface{ Scan(...any) error }) (Agent, error) {
	var (
		a             Agent
		capabilities  jsonText
		created, seen string
	)
	if err := sc.Scan(&a.AgentID, &a.Name, &a.Platform, &a.Description,
		&capabilities, &created, &seen); err != nil {
		return Agent{}, err
	}
	var err error
	if a.CreatedAt, err = scanTime(created); err != nil {
		return Agent{}, err
	}
	if a.LastSeenAt, err = scanTime(seen); err != nil {
		return Agent{}, err
	}
	a.Capabilities = []byte(capabilities)
	return a, nil
}

// GetAgent 按 ID 查询 Agent。
func (s *Store) GetAgent(ctx context.Context, id string) (*Agent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+agentColumns+` FROM agents WHERE agent_id = ?`, id)
	a, err := scanAgent(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: agent %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get agent: %w", err)
	}
	return &a, nil
}

// ListAgents 返回所有已注册 Agent，最近活跃的在前。
func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+agentColumns+` FROM agents ORDER BY last_seen_at DESC, agent_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list agents: %w", err)
	}
	defer rows.Close()
	out := make([]Agent, 0, 8)
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan agent: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// TouchAgent 刷新 Agent 的 last_seen_at（Agent 调工具时调用）。
func (s *Store) TouchAgent(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE agents SET last_seen_at = ? WHERE agent_id = ?`, FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("store: touch agent: %w", err)
	}
	return nil
}

// Message 是 Mailbox 中的一条消息。
type Message struct {
	ID        string
	FromAgent string
	ToAgent   string
	Subject   string
	Body      string
	State     string // unread / read
	CreatedAt time.Time
	ReadAt    *time.Time
	Metadata  []byte
}

// CreateMessage 投递一条 Mailbox 消息（初始 unread）。
func (s *Store) CreateMessage(ctx context.Context, m Message) (Message, error) {
	if m.ToAgent == "" {
		return Message{}, errors.New("store: message: to_agent is required")
	}
	if m.FromAgent == "" {
		return Message{}, errors.New("store: message: from_agent is required")
	}
	if m.ID == "" {
		m.ID = newID()
	}
	if m.State == "" {
		m.State = "unread"
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = s.Now()
	}
	metadata := any(nil)
	if len(m.Metadata) > 0 {
		metadata = string(m.Metadata)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO messages (id, from_agent, to_agent, subject, body, state, created_at, read_at, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
		m.ID, m.FromAgent, m.ToAgent, m.Subject, m.Body, m.State,
		FormatTime(m.CreatedAt), metadata)
	if err != nil {
		if isUniqueViolation(err) {
			return Message{}, fmt.Errorf("%w: message %q", ErrConflict, m.ID)
		}
		return Message{}, fmt.Errorf("store: create message: %w", err)
	}
	return m, nil
}

const messageColumns = `id, from_agent, to_agent, subject, body, state, created_at, read_at, metadata`

func scanMessage(sc interface{ Scan(...any) error }) (Message, error) {
	var (
		m       Message
		created string
		readAt  sql.NullString
		meta    jsonText
	)
	if err := sc.Scan(&m.ID, &m.FromAgent, &m.ToAgent, &m.Subject, &m.Body,
		&m.State, &created, &readAt, &meta); err != nil {
		return Message{}, err
	}
	var err error
	if m.CreatedAt, err = scanTime(created); err != nil {
		return Message{}, err
	}
	if m.ReadAt, err = scanTimePtr(readAt); err != nil {
		return Message{}, err
	}
	m.Metadata = []byte(meta)
	return m, nil
}

// GetMessage 按 ID 查询消息。
func (s *Store) GetMessage(ctx context.Context, id string) (*Message, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM messages WHERE id = ?`, id)
	m, err := scanMessage(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: message %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get message: %w", err)
	}
	return &m, nil
}

// CountUnreadInbox 统计某个 Agent 的未读消息总数。它不受页面 limit 影响，
// 因为 MCP 的 unreadCount 合约是收件箱总数，不是当前页数量。
func (s *Store) CountUnreadInbox(ctx context.Context, agentID string) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE to_agent = ? AND state = 'unread'`, agentID).Scan(&count); err != nil {
		return 0, fmt.Errorf("store: count unread inbox: %w", err)
	}
	return count, nil
}

// ListInbox 返回某个 Agent 的收件箱，最新的在前。
func (s *Store) ListInbox(ctx context.Context, agentID string, unreadOnly bool, limit int) ([]Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + messageColumns + ` FROM messages WHERE to_agent = ?`
	if unreadOnly {
		q += ` AND state = 'unread'`
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, q, agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list inbox: %w", err)
	}
	defer rows.Close()
	out := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan message: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AckMessage 把消息标记为已读（幂等）。返回更新后的消息。
func (s *Store) AckMessage(ctx context.Context, id string, now time.Time) (Message, error) {
	m, err := s.GetMessage(ctx, id)
	if err != nil {
		return Message{}, err
	}
	if m.State == "read" {
		return *m, nil
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE messages SET state = 'read', read_at = ? WHERE id = ?`, FormatTime(now), id); err != nil {
		return Message{}, fmt.Errorf("store: ack message: %w", err)
	}
	if m, err = s.GetMessage(ctx, id); err != nil {
		return Message{}, err
	}
	return *m, nil
}
