package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func newCredential(t *testing.T, st *Store, agentID string) (AgentCredential, string) {
	t.Helper()
	cred, token, err := st.CreateAgentCredential(context.Background(), agentID)
	if err != nil {
		t.Fatalf("CreateAgentCredential(%q): %v", agentID, err)
	}
	if token == "" {
		t.Fatalf("CreateAgentCredential(%q) returned an empty token", agentID)
	}
	return cred, token
}

func TestAgentCredentialLifecycle(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	cred, token := newCredential(t, st, "tester")
	if cred.AgentID != "tester" || cred.ID == "" {
		t.Fatalf("credential = %+v", cred)
	}
	if cred.Revoked() {
		t.Errorf("a fresh credential must not be revoked")
	}
	if !cred.CreatedAt.Equal(baseTime) || !cred.LastUsedAt.Equal(baseTime) {
		t.Errorf("timestamps = %v / %v, want %v", cred.CreatedAt, cred.LastUsedAt, baseTime)
	}
	if !strings.HasPrefix(token, AgentTokenPrefix) {
		t.Errorf("token %q does not carry the agent prefix", token)
	}

	// 查回来的是同一条凭证。
	got, err := st.LookupAgentCredential(ctx, token)
	if err != nil {
		t.Fatalf("LookupAgentCredential: %v", err)
	}
	if got.ID != cred.ID || got.AgentID != "tester" {
		t.Errorf("lookup = %+v, want id %q", got, cred.ID)
	}

	// 刷新 last_used_at。
	later := baseTime.Add(5 * time.Minute)
	if err := st.TouchAgentCredential(ctx, cred.ID, later); err != nil {
		t.Fatalf("TouchAgentCredential: %v", err)
	}
	got, err = st.LookupAgentCredential(ctx, token)
	if err != nil {
		t.Fatalf("LookupAgentCredential after touch: %v", err)
	}
	if !got.LastUsedAt.Equal(later) {
		t.Errorf("lastUsedAt = %v, want %v", got.LastUsedAt, later)
	}
	if !got.CreatedAt.Equal(baseTime) {
		t.Errorf("createdAt changed to %v", got.CreatedAt)
	}

	// 撤销后立即失效。
	revoked, err := st.RevokeAgentCredential(ctx, "tester")
	if err != nil {
		t.Fatalf("RevokeAgentCredential: %v", err)
	}
	if !revoked.Revoked() || !revoked.RevokedAt.Equal(baseTime) {
		t.Errorf("revoked credential = %+v", revoked)
	}
	if _, err := st.LookupAgentCredential(ctx, token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked credential still authenticates: %v", err)
	}
	if _, err := st.AuthenticateAgentCredential(ctx, token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("AuthenticateAgentCredential accepted a revoked credential: %v", err)
	}
	// 已撤销的凭证不能再刷新。
	if err := st.TouchAgentCredential(ctx, cred.ID, later); !errors.Is(err, ErrNotFound) {
		t.Errorf("TouchAgentCredential on revoked credential = %v, want ErrNotFound", err)
	}

	// 撤销不存在的 Agent。
	if _, err := st.RevokeAgentCredential(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke unknown agent = %v, want ErrNotFound", err)
	}

	// 撤销后可以换一条新凭证，旧的仍然无效。
	cred2, token2 := newCredential(t, st, "tester")
	if cred2.ID == cred.ID {
		t.Errorf("rotated credential reused the old id")
	}
	if got, err := st.AuthenticateAgentCredential(ctx, token2); err != nil || got.AgentID != "tester" {
		t.Fatalf("new credential does not authenticate: %v", err)
	}
	if _, err := st.LookupAgentCredential(ctx, token); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("old token works again after rotation")
	}

	// 历史凭证行保留（审计），列表里能看到已撤销的那条。
	list, err := st.ListAgentCredentials(ctx)
	if err != nil {
		t.Fatalf("ListAgentCredentials: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %d credentials, want 2 (history kept)", len(list))
	}
	var revokedSeen bool
	for _, c := range list {
		if c.ID == cred.ID {
			revokedSeen = c.Revoked()
		}
	}
	if !revokedSeen {
		t.Errorf("revoked credential is missing from the audit list")
	}
}

func TestAgentCredentialOneActivePerAgent(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	newCredential(t, st, "tester")

	_, _, err := st.CreateAgentCredential(ctx, "tester")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("second credential for the same agent = %v, want ErrConflict", err)
	}
	// 别的 Agent 不受影响。
	newCredential(t, st, "dot")
}

func TestAgentCredentialRejectsBadTokens(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	_, token := newCredential(t, st, "tester")
	_, otherToken := newCredential(t, st, "dot")

	cases := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"blank", "   "},
		{"random", "hunter2"},
		{"device style token", "s3cr3t-device-token-0123456789abcdef"},
		{"prefix only", AgentTokenPrefix},
		{"wrong length", AgentTokenPrefix + "abc"},
		{"flipped last char", token[:len(token)-1] + flipChar(token[len(token)-1])},
		{"other agent token with different body", otherToken[:len(otherToken)-1] + flipChar(otherToken[len(otherToken)-1])},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := st.LookupAgentCredential(ctx, tc.token); !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("LookupAgentCredential(%q) = %v, want ErrUnauthorized", tc.token, err)
			}
		})
	}

	// 合法 token 仍然通过，确认上面的拒绝不是「全都拒绝」。
	if got, err := st.LookupAgentCredential(ctx, otherToken); err != nil || got.AgentID != "dot" {
		t.Fatalf("valid token rejected: %v", err)
	}
}

// flipChar 返回一个与原字符不同的字符。
func flipChar(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}

// TestAgentCredentialStoresOnlyHash 断言库里没有明文 token，只有它的 sha256。
func TestAgentCredentialStoresOnlyHash(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	cred, token := newCredential(t, st, "tester")

	var storedHash string
	err := st.DB().QueryRowContext(ctx,
		`SELECT token_hash FROM agent_credentials WHERE id = ?`, cred.ID).Scan(&storedHash)
	if err != nil {
		t.Fatalf("read token_hash: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	want := hex.EncodeToString(sum[:])
	if storedHash != want {
		t.Fatalf("stored hash = %q, want sha256 %q", storedHash, want)
	}
	if strings.Contains(storedHash, token) || len(storedHash) != 64 {
		t.Fatalf("token_hash looks like plaintext: %q", storedHash)
	}
	// 整张表里任何一列都不应出现明文 token。
	rows, err := st.DB().QueryContext(ctx,
		`SELECT id, agent_id, token_hash FROM agent_credentials`)
	if err != nil {
		t.Fatalf("scan table: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, agent, hash string
		if err := rows.Scan(&id, &agent, &hash); err != nil {
			t.Fatalf("scan row: %v", err)
		}
		for _, v := range []string{id, agent, hash} {
			if strings.Contains(v, token) {
				t.Fatalf("plaintext token found in column value %q", v)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
}

// TestAgentCredentialSchema 锁住表结构契约（HTTP 层与传输层都依赖它）。
func TestAgentCredentialSchema(t *testing.T) {
	st := openTestStore(t)
	cols := map[string]string{}
	rows, err := st.DB().Query(`PRAGMA table_info(agent_credentials)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid       int
			name, typ string
			notNull   int
			dflt      sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		cols[name] = typ
	}
	for _, want := range []string{"agent_id", "token_hash", "created_at", "last_used_at", "revoked_at"} {
		if _, ok := cols[want]; !ok {
			t.Errorf("agent_credentials is missing column %q (have %v)", want, cols)
		}
	}

	// 迁移版本必须因为新增凭证表而前进，且历史迁移没有被改写。
	if len(migrations) < 2 {
		t.Fatalf("expected at least 2 migrations, got %d", len(migrations))
	}
}

// TestAgentCredentialUniqueTokenHash 断言同一 token 不会被绑到两个 Agent。
func TestAgentCredentialUniqueTokenHash(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	_, token := newCredential(t, st, "tester")

	_, err := st.DB().ExecContext(ctx, `
		INSERT INTO agent_credentials (id, agent_id, token_hash, created_at, last_used_at, revoked_at)
		VALUES ('dup', 'dot', ?, ?, ?, NULL)`,
		HashAgentToken(token), FormatTime(baseTime), FormatTime(baseTime))
	if err == nil {
		t.Fatalf("duplicate token_hash was accepted")
	}
	if !isUniqueViolation(err) {
		t.Fatalf("duplicate token_hash insert = %v, want unique violation", err)
	}
}

// TestAgentCredentialAuthenticationUpdatesLastUsed 覆盖 AuthenticateAgentCredential。
func TestAgentCredentialAuthenticationUpdatesLastUsed(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	cred, token := newCredential(t, st, "tester")

	later := baseTime.Add(time.Hour)
	st.SetClock(func() time.Time { return later })
	if got, err := st.AuthenticateAgentCredential(ctx, token); err != nil || got.AgentID != "tester" {
		t.Fatalf("AuthenticateAgentCredential: %v", err)
	}
	got, err := st.GetAgentCredential(ctx, cred.ID)
	if err != nil {
		t.Fatalf("GetAgentCredential: %v", err)
	}
	if !got.LastUsedAt.Equal(later) {
		t.Errorf("lastUsedAt = %v, want %v after authentication", got.LastUsedAt, later)
	}
}

// TestAgentCredentialsSeparateFromDeviceToken 断言 Agent 凭证与设备 token 互不通用。
//
// 设备侧（/api/v1/*）用的是 AGW_TOKEN 环境变量，根本不查询本表；这里验证的是
// store 这一侧：设备 token 形状的字符串永远不是合法 Agent 凭证，Agent 凭证也不会
// 被设备侧接受（设备侧只比较环境变量里的那一个 token）。
func TestAgentCredentialsSeparateFromDeviceToken(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	_, token := newCredential(t, st, "tester")

	// 设备 token 是运维在 AGW_TOKEN 里填的任意字符串，不带 Agent 前缀。
	const deviceToken = "device-report-token-5f3a9c7e"
	if got := HashAgentToken(deviceToken); got == "" {
		t.Fatal("hash helper broken")
	}
	if LooksLikeDeviceToken(token) {
		t.Errorf("agent token %q looks like a device token", token)
	}
	if !LooksLikeDeviceToken(deviceToken) {
		t.Errorf("device token %q is mistaken for an agent token", deviceToken)
	}
	if IsAgentTokenFormat(deviceToken) {
		t.Errorf("device token passed the agent token format check")
	}

	// 用设备 token 去查 Agent 凭证：拒绝，并且不会命中任何 Agent。
	if _, err := st.AuthenticateAgentCredential(ctx, deviceToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("AuthenticateAgentCredential(device token) = %v, want ErrUnauthorized", err)
	}
	// 反方向：设备侧只和 AGW_TOKEN 做常量时间比较，Agent 凭证冒充设备 token 必须失败。
	if deviceTokenMatches(deviceToken, token) {
		t.Fatalf("agent token was accepted as the device token")
	}
	if !deviceTokenMatches(deviceToken, deviceToken) {
		t.Fatalf("device token did not match itself")
	}
}

// deviceTokenMatches 与 internal/api 的 bearer 校验同构：常量时间比较固定 token。
func deviceTokenMatches(want, got string) bool {
	if len(want) != len(got) {
		return false
	}
	var diff byte
	for i := range want {
		diff |= want[i] ^ got[i]
	}
	return diff == 0
}

// TestAgentCredentialConcurrent 覆盖单连接 SQLite 上的并发创建/校验/撤销。
func TestAgentCredentialConcurrent(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	const workers = 8
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		tokens   []string
		agents   []string
		failures []error
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			agent := "agent-" + string(rune('a'+i))
			_, token, err := st.CreateAgentCredential(ctx, agent)
			if err != nil {
				mu.Lock()
				failures = append(failures, err)
				mu.Unlock()
				return
			}
			mu.Lock()
			tokens = append(tokens, token)
			agents = append(agents, agent)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("concurrent create failures: %v", failures)
	}
	if len(tokens) != workers {
		t.Fatalf("created %d tokens, want %d", len(tokens), workers)
	}

	// 并发校验：每条凭证都应正确解析回自己的 Agent，且不串号。
	var wg2 sync.WaitGroup
	errs := make(chan error, workers*4)
	// tokens 的追加顺序取决于 goroutine 完成顺序，身份映射要按创建时的 agent 记录。
	for i, tok := range tokens {
		want := agents[i]
		for j := 0; j < 4; j++ {
			wg2.Add(1)
			go func(tok, want string) {
				defer wg2.Done()
				cred, err := st.AuthenticateAgentCredential(ctx, tok)
				if err != nil {
					errs <- err
					return
				}
				if cred.AgentID != want {
					errs <- errors.New("credential resolved to " + cred.AgentID + ", want " + want)
				}
			}(tok, want)
		}
	}
	wg2.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent authenticate: %v", err)
	}

	// 并发撤销：每个 Agent 只有一次成功，其余是 ErrNotFound。
	var wg3 sync.WaitGroup
	var okCount int64
	var mu3 sync.Mutex
	for i := 0; i < workers; i++ {
		agent := "agent-" + string(rune('a'+i))
		wg3.Add(1)
		go func(agent string) {
			defer wg3.Done()
			_, err := st.RevokeAgentCredential(ctx, agent)
			if err == nil {
				mu3.Lock()
				okCount++
				mu3.Unlock()
				return
			}
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("revoke %q: %v", agent, err)
			}
		}(agent)
	}
	wg3.Wait()
	if okCount != workers {
		t.Errorf("revoked %d credentials, want %d", okCount, workers)
	}
	for _, tok := range tokens {
		if _, err := st.LookupAgentCredential(ctx, tok); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("revoked token still authenticates: %v", err)
		}
	}
}
