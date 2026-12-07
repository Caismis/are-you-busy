// 网关生命周期、凭证签发与裸 HTTP 探测辅助。
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

// deviceToken 是设备侧凭证，只用于 /api/v1/*，不能用于 /mcp。
const deviceToken = "audit-device-token"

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

func waitHealthy(ctx context.Context, base string) error {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("timeout")
}

// authedClient 返回固定带 Authorization 头的 HTTP 客户端。
func authedClient(token string) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: headerRoundTripper{token: token, base: http.DefaultTransport},
	}
}

type headerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (h headerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+h.token)
	clone.Header.Set("Accept", "application/json, text/event-stream")
	return h.base.RoundTrip(clone)
}

// rawPost 直接向 /mcp 发一个 initialize 请求，观察原始 HTTP 状态码。
func rawPost(url, token string) (int, string, error) {
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n]), nil
}
