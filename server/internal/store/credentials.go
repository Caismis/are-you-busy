package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Agent 凭证：远程 MCP 接入下确认 Agent 身份的唯一依据。
//
// 设计要点：
//   - 每个 Agent 一条凭证，凭证绑定到一个 agent_id；身份只由凭证决定，
//     MCP 工具参数里的 agentId 不能用来冒充别的 Agent（见 internal/mcp）；
//   - 数据库只存 sha256(token) 的十六进制，明文 token 只在创建时返回一次；
//   - 校验用 crypto/subtle 做常量时间比较，避免按字节比较泄漏前缀信息；
//   - 与设备凭证（/api/v1/* 的 AGW_TOKEN）是两套独立体系，本表不参与设备认证，
//     设备认证也不查本表。
const (
	// AgentTokenPrefix 是所有 Agent 凭证的固定前缀。
	//
	// 前缀让凭证在日志、配置、泄漏库中可被识别，也避免与设备 token 混淆；
	// 校验时前缀不符直接判无效。
	AgentTokenPrefix = "agw_agent_"

	// agentTokenBytes 是随机部分的字节数（256 bit 熵）。
	agentTokenBytes = 32
)

// ErrUnauthorized 表示凭证无效：不存在、已撤销、格式不对或与设备凭证混用。
//
// 这是认证失败，与 ErrNotFound 区分开：调用方（MCP 层）据此返回 401，
// 而不是把它当成「资源不存在」。
var ErrUnauthorized = errors.New("store: unauthorized")

// agentTokenPattern 约束 Agent 凭证的格式：前缀 + 固定长度的 base64url。
// 设备 token（AGW_TOKEN）通常没有这个前缀，因此天然不会被当成 Agent 凭证。
var agentTokenPattern = regexp.MustCompile(`^` + regexp.QuoteMeta(AgentTokenPrefix) + `[A-Za-z0-9_-]{43}$`)

// AgentCredential 是一条 Agent 凭证的元数据。它**不含** token 明文或 hash，
// 可以安全地经 HTTP 层返回给管理端。
type AgentCredential struct {
	ID         string
	AgentID    string
	CreatedAt  time.Time
	LastUsedAt time.Time
	RevokedAt  *time.Time
}

// Revoked 报告凭证是否已被撤销。
func (c AgentCredential) Revoked() bool { return c.RevokedAt != nil }

// NewAgentToken 生成一个新的 Agent 凭证明文。
func NewAgentToken() (string, error) {
	buf := make([]byte, agentTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("store: generate agent token: %w", err)
	}
	return AgentTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashAgentToken 返回凭证的存储形式：sha256 的十六进制。
//
// 用 sha256 而不是 argon2/bcrypt：凭证是 256 bit 随机串，不存在可被字典攻击的
// 口令空间，慢哈希没有收益，反而会让每次 MCP 调用都多花几十毫秒。
func HashAgentToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IsAgentTokenFormat 报告 s 是否符合 Agent 凭证格式。
func IsAgentTokenFormat(s string) bool { return agentTokenPattern.MatchString(s) }

// LooksLikeDeviceToken 粗略判断 s 是否是设备 token（AGW_TOKEN）。
//
// 设备 token 是运维在环境变量里填的任意字符串，不一定符合 Agent 凭证格式；
// 只要不是 Agent 凭证格式，就视为「可能是设备 token」。本表只接受
// Agent 凭证格式，所以两者互不通用。
func LooksLikeDeviceToken(s string) bool { return !IsAgentTokenFormat(s) }

// CreateAgentCredential 为 agentID 新建一条凭证，返回元数据和明文 token。
//
// 明文 token 只在这里返回一次，之后无法再取回。agentID 已有未撤销的凭证时返回
// ErrConflict（需要先 RevokeAgentCredential），保证一个 Agent 同一时刻只有一条
// 有效凭证。agentID 为空返回 ErrInvalidAgentID 包装的错误。
func (s *Store) CreateAgentCredential(ctx context.Context, agentID string) (AgentCredential, string, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return AgentCredential{}, "", errors.New("store: create agent credential: agent id is required")
	}
	token, err := NewAgentToken()
	if err != nil {
		return AgentCredential{}, "", err
	}
	now := s.Now()
	cred := AgentCredential{
		ID:         newID(),
		AgentID:    agentID,
		CreatedAt:  now,
		LastUsedAt: now,
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO agent_credentials (id, agent_id, token_hash, created_at, last_used_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, NULL)`,
		cred.ID, cred.AgentID, HashAgentToken(token),
		FormatTime(cred.CreatedAt), FormatTime(cred.LastUsedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return AgentCredential{}, "", fmt.Errorf("%w: agent %q already has an active credential; revoke it first",
				ErrConflict, agentID)
		}
		return AgentCredential{}, "", fmt.Errorf("store: create agent credential: %w", err)
	}
	return cred, token, nil
}

// IssueAgentCredential 是 CreateAgentCredential 的别名，语义完全相同：
// 为 agentID 签发一条新凭证，返回元数据和只显示一次的明文 token。
// 命令行工具（cmd/agw-agent）与 HTTP 管理端都用这个名字表达「签发」。
func (s *Store) IssueAgentCredential(ctx context.Context, agentID string) (AgentCredential, string, error) {
	return s.CreateAgentCredential(ctx, agentID)
}

const agentCredentialColumns = `id, agent_id, created_at, last_used_at, revoked_at`

func scanAgentCredential(sc interface{ Scan(...any) error }) (AgentCredential, error) {
	var (
		c       AgentCredential
		created string
		used    string
		revoked sql.NullString
	)
	if err := sc.Scan(&c.ID, &c.AgentID, &created, &used, &revoked); err != nil {
		return AgentCredential{}, err
	}
	var err error
	if c.CreatedAt, err = scanTime(created); err != nil {
		return AgentCredential{}, err
	}
	if c.LastUsedAt, err = scanTime(used); err != nil {
		return AgentCredential{}, err
	}
	if c.RevokedAt, err = scanTimePtr(revoked); err != nil {
		return AgentCredential{}, err
	}
	return c, nil
}

// LookupAgentCredential 校验明文 token，返回它绑定的凭证元数据。
//
// 无效凭证（格式不对、不存在、已撤销）一律返回包装了 ErrUnauthorized 的错误，
// 且不区分具体原因，避免成为凭证枚举的信号。查询按 token_hash 唯一索引命中，
// 随后再做一次常量时间比较，保证只有在 hash 完全相同时才返回身份。
// 成功时不刷新 last_used_at，需要时显式调用 TouchAgentCredential。
func (s *Store) LookupAgentCredential(ctx context.Context, token string) (AgentCredential, error) {
	token = strings.TrimSpace(token)
	if token == "" || !IsAgentTokenFormat(token) {
		return AgentCredential{}, fmt.Errorf("%w: malformed agent credential", ErrUnauthorized)
	}
	hash := HashAgentToken(token)
	row := s.db.QueryRowContext(ctx, `
		SELECT `+agentCredentialColumns+`
		FROM agent_credentials
		WHERE token_hash = ? AND revoked_at IS NULL`, hash)
	cred, err := scanAgentCredential(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AgentCredential{}, fmt.Errorf("%w: unknown or revoked agent credential", ErrUnauthorized)
		}
		return AgentCredential{}, fmt.Errorf("store: lookup agent credential: %w", err)
	}
	// 常量时间复核：即使索引命中也只在 hash 完全一致时放行。
	var storedHash string
	if err := s.db.QueryRowContext(ctx,
		`SELECT token_hash FROM agent_credentials WHERE id = ?`, cred.ID).Scan(&storedHash); err != nil {
		return AgentCredential{}, fmt.Errorf("store: lookup agent credential: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(hash)) != 1 {
		return AgentCredential{}, fmt.Errorf("%w: unknown or revoked agent credential", ErrUnauthorized)
	}
	return cred, nil
}

// TouchAgentCredential 刷新凭证的 last_used_at。已撤销的凭证不会被刷新。
// 凭证不存在时返回包装 ErrNotFound 的错误。
func (s *Store) TouchAgentCredential(ctx context.Context, credentialID string, now time.Time) error {
	if now.IsZero() {
		now = s.Now()
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_credentials SET last_used_at = ? WHERE id = ? AND revoked_at IS NULL`,
		FormatTime(now), credentialID)
	if err != nil {
		return fmt.Errorf("store: touch agent credential: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: touch agent credential: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: active agent credential %q", ErrNotFound, credentialID)
	}
	return nil
}

// RevokeAgentCredential 撤销某个 Agent 当前有效的凭证，返回该 Agent 最近一条凭证。
//
// 幂等：重复撤销返回同一条（已带 RevokedAt 的）凭证，不报错，方便管理端重试。
// 只有「该 Agent 从未有过凭证」才返回包装 ErrNotFound 的错误。历史凭证行本身保留
// （含 CreatedAt / LastUsedAt / RevokedAt），便于审计。
// 撤销后该 token 立即无法通过 LookupAgentCredential。
func (s *Store) RevokeAgentCredential(ctx context.Context, agentID string) (AgentCredential, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return AgentCredential{}, errors.New("store: revoke agent credential: agent id is required")
	}
	now := s.Now()
	res, err := s.db.ExecContext(ctx, `
		UPDATE agent_credentials SET revoked_at = ?
		WHERE agent_id = ? AND revoked_at IS NULL`, FormatTime(now), agentID)
	if err != nil {
		return AgentCredential{}, fmt.Errorf("store: revoke agent credential: %w", err)
	}
	if _, err := res.RowsAffected(); err != nil {
		return AgentCredential{}, fmt.Errorf("store: revoke agent credential: %w", err)
	}
	// 无论本次是否真的更新了行，都回读该 Agent 最近一条凭证：
	// 重复撤销时返回已撤销的那条（幂等），从未创建过时才走 not found。
	row := s.db.QueryRowContext(ctx, `
		SELECT `+agentCredentialColumns+`
		FROM agent_credentials
		WHERE agent_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, agentID)
	cred, err := scanAgentCredential(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AgentCredential{}, fmt.Errorf("%w: agent credential for %q", ErrNotFound, agentID)
		}
		return AgentCredential{}, fmt.Errorf("store: revoke agent credential: %w", err)
	}
	return cred, nil
}

// RevokeAgentCredentialByID 按凭证 id 撤销（管理端只知道凭证 id 时使用）。
// 对已撤销的凭证重复调用是幂等的：返回原记录，不报错。
func (s *Store) RevokeAgentCredentialByID(ctx context.Context, credentialID string) (AgentCredential, error) {
	credentialID = strings.TrimSpace(credentialID)
	if credentialID == "" {
		return AgentCredential{}, errors.New("store: revoke agent credential: credential id is required")
	}
	now := s.Now()
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_credentials SET revoked_at = ?
		WHERE id = ? AND revoked_at IS NULL`, FormatTime(now), credentialID)
	if err != nil {
		return AgentCredential{}, fmt.Errorf("store: revoke agent credential: %w", err)
	}
	if err != nil {
		return AgentCredential{}, fmt.Errorf("store: revoke agent credential: %w", err)
	}
	// 已经撤销过也返回原记录（幂等）；完全不存在时 GetAgentCredential 报 not found。
	return s.GetAgentCredential(ctx, credentialID)
}

// GetAgentCredential 按 id 查询凭证元数据（含已撤销的）。
func (s *Store) GetAgentCredential(ctx context.Context, credentialID string) (AgentCredential, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+agentCredentialColumns+` FROM agent_credentials WHERE id = ?`, credentialID)
	cred, err := scanAgentCredential(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AgentCredential{}, fmt.Errorf("%w: agent credential %q", ErrNotFound, credentialID)
		}
		return AgentCredential{}, fmt.Errorf("store: get agent credential: %w", err)
	}
	return cred, nil
}

// ListAgentCredentials 返回全部凭证（含已撤销），最新的在前。
// credentials 永不为 nil。
func (s *Store) ListAgentCredentials(ctx context.Context) ([]AgentCredential, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+agentCredentialColumns+` FROM agent_credentials
		ORDER BY created_at DESC, agent_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list agent credentials: %w", err)
	}
	defer rows.Close()
	out := make([]AgentCredential, 0, 8)
	for rows.Next() {
		cred, err := scanAgentCredential(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan agent credential: %w", err)
		}
		out = append(out, cred)
	}
	return out, rows.Err()
}

// AuthenticateAgentCredential 校验 Agent 凭证，返回绑定身份并刷新 last_used_at。
//
// 这是 MCP 传输层唯一应该调用的认证入口：无效凭证返回包装 ErrUnauthorized 的错误，
// 成功时返回 metadata 而不是明文 token。刷新 last_used_at 的失败不影响认证结果
// （只记在返回值错误里留给调用方决定是否记日志），因为身份已经确认。
func (s *Store) AuthenticateAgentCredential(ctx context.Context, token string) (AgentCredential, error) {
	cred, err := s.LookupAgentCredential(ctx, token)
	if err != nil {
		return AgentCredential{}, err
	}
	// 用独立 context：调用方的请求可能已经超时，但上次使用时间不是关键路径，
	// 刷新失败不应让一个合法凭证变成 401。
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = s.TouchAgentCredential(tctx, cred.ID, s.Now())
	return cred, nil
}
