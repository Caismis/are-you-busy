// 端到端验证：用真实 MCP 客户端通过 Streamable HTTP + Agent 凭证连接网关，
// 列出工具并调用几个。
//
// 这不是单元测试，而是确认「网关二进制 + 传输层认证 + MCP 层 + 后端」整条链路真的通。
//
// 用法：go run ./cmd/e2e /path/to/agw
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const deviceToken = "e2e-device-token"
const agentID = "e2e-agent"

type result struct {
	Tools   []string
	Status  map[string]any
	Created string
	Inbox   any
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if len(os.Args) < 2 {
		fail("usage: e2e <path-to-agw>")
	}
	bin := os.Args[1]

	dir, err := os.MkdirTemp("", "agw-e2e-")
	if err != nil {
		fail("create temp dir: %v", err)
	}
	defer os.RemoveAll(dir)
	db := filepath.Join(dir, "e2e.db")

	addr, err := freeAddr()
	if err != nil {
		fail("pick free port: %v", err)
	}

	// 1. 起网关。
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"AGW_ADDR="+addr,
		"AGW_DB="+db,
		"AGW_TOKEN="+deviceToken,
		"AGW_TZ=Asia/Shanghai",
	)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fail("start gateway: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	base := "http://" + addr
	if err := waitHealthy(ctx, base); err != nil {
		fail("gateway did not become healthy: %v", err)
	}

	// 2. 签发 Agent 凭证。
	_, token, err := issueCredential(db, agentID)
	if err != nil {
		fail("issue credential: %v", err)
	}

	// 3. 用凭证连接 /mcp。
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "e2e-client", Version: "1.0.0"}, nil)
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   base + "/mcp",
		HTTPClient: authedClient(token),
	}
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		fail("connect: %v", err)
	}
	defer sess.Close()

	out := result{Status: map[string]any{}}

	// 4. 工具清单
	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		fail("list tools: %v", err)
	}
	for _, t := range tools.Tools {
		out.Tools = append(out.Tools, t.Name)
	}
	sort.Strings(out.Tools)

	// 5. get_user_status
	var status map[string]any
	if err := call(ctx, sess, "get_user_status", map[string]any{}, &status); err != nil {
		fail("get_user_status: %v", err)
	}
	out.Status = status

	// 6. send_notification
	var note map[string]any
	err = call(ctx, sess, "send_notification", map[string]any{
		"title":    "E2E 测试通知",
		"body":     "验证 MCP 到后端的链路",
		"priority": "normal",
	}, &note)
	if err != nil {
		fail("send_notification: %v", err)
	}
	if id, ok := note["id"].(string); ok {
		out.Created = id
	}

	// 7. send_message 给别人，再读自己 inbox（应该为空）
	var msg map[string]any
	err = call(ctx, sess, "send_message", map[string]any{
		"toAgent": "other-agent",
		"body":    "hello from e2e",
	}, &msg)
	if err != nil {
		fail("send_message: %v", err)
	}

	// 8. get_inbox（身份由凭证决定，不需要传 agentId）
	var inbox map[string]any
	if err := call(ctx, sess, "get_inbox", map[string]any{}, &inbox); err != nil {
		fail("get_inbox: %v", err)
	}
	out.Inbox = inbox

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

// authedClient 返回一个固定带 Authorization 头的 HTTP 客户端。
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

func call(ctx context.Context, sess *sdkmcp.ClientSession, name string, args any, out any) error {
	res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err
	}
	if res.IsError {
		var parts []string
		for _, c := range res.Content {
			if tc, ok := c.(*sdkmcp.TextContent); ok {
				parts = append(parts, tc.Text)
			}
		}
		return fmt.Errorf("tool error: %s", strings.Join(parts, "; "))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		var parts []string
		for _, c := range res.Content {
			if tc, ok := c.(*sdkmcp.TextContent); ok {
				parts = append(parts, tc.Text)
			}
		}
		raw = []byte(fmt.Sprintf("%q", strings.Join(parts, "\n")))
	}
	return json.Unmarshal(raw, out)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "E2E FAILED: "+format+"\n", args...)
	os.Exit(1)
}
