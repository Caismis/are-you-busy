// 凭证签发与撤销的辅助函数，供 mcp-revoke-verify 使用。
//
// 走 store 直接操作，和 cmd/agw-agent 用的是同一套接口，
// 保证验收测试覆盖的就是生产路径。
package main

import (
	"context"
	"fmt"

	"github.com/attention-gateway/server/internal/store"
)

// issueCredential 为指定 agent 签发一条凭证，返回 agent_id 和明文 token。
func issueCredential(dbPath, agentID string) (string, string, error) {
	st, err := store.Open(dbPath)
	if err != nil {
		return "", "", fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, store.Agent{AgentID: agentID, Name: agentID}); err != nil {
		return "", "", fmt.Errorf("register agent: %w", err)
	}
	cred, token, err := st.IssueAgentCredential(ctx, agentID)
	if err != nil {
		return "", "", err
	}
	return cred.AgentID, token, nil
}

// revokeCredential 撤销指定 agent 的凭证。
func revokeCredential(dbPath, agentID string) error {
	st, err := store.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()
	// 撤销是幂等的：已撤销再撤一次也返回 nil。
	_, err = st.RevokeAgentCredential(context.Background(), agentID)
	return err
}
