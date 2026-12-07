// 网关生命周期与凭证签发辅助。
package main

import (
	"context"
	"fmt"
	"net"

	"github.com/attention-gateway/server/internal/store"
)

// freeAddr 让操作系统分配一个空闲端口，避免固定端口与残留进程冲突。
func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listen on ephemeral port: %w", err)
	}
	defer l.Close()
	return l.Addr().String(), nil
}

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
