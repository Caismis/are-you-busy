// 端到端验证：用真实 MCP 客户端通过 stdio 连接 agw，列出工具并调用几个。
// 这不是单元测试，而是确认「二进制 + MCP 层 + 后端」整条链路真的通。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type result struct {
	Tools   []string
	Status  map[string]any
	Created string
	Inbox   any
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	bin := os.Args[1]
	dir, err := os.MkdirTemp("", "agw-e2e-")
	if err != nil {
		fail("create temp dir: %v", err)
	}
	defer os.RemoveAll(dir)
	db := filepath.Join(dir, "e2e.db")

	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"AGW_MODE=stdio",
		"AGW_DB="+db,
		"AGW_AGENT_ID=e2e-agent",
	)
	cmd.Stderr = os.Stderr

	transport := &sdkmcp.CommandTransport{Command: cmd}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "e2e-client", Version: "1.0.0"}, nil)
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		fail("connect: %v", err)
	}
	defer sess.Close()

	out := result{Status: map[string]any{}}

	// 1. 工具清单
	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		fail("list tools: %v", err)
	}
	for _, t := range tools.Tools {
		out.Tools = append(out.Tools, t.Name)
	}
	sort.Strings(out.Tools)

	// 2. get_user_status
	var status map[string]any
	if err := call(ctx, sess, "get_user_status", map[string]any{}, &status); err != nil {
		fail("get_user_status: %v", err)
	}
	out.Status = status

	// 3. send_notification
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

	// 4. send_message 给自己之外的 agent，再读 inbox（应该为空，因为发给别人的）
	var msg map[string]any
	err = call(ctx, sess, "send_message", map[string]any{
		"toAgent": "other-agent",
		"body":    "hello from e2e",
	}, &msg)
	if err != nil {
		fail("send_message: %v", err)
	}

	// 5. get_inbox（自己收件箱应该是空的）
	var inbox map[string]any
	if err := call(ctx, sess, "get_inbox", map[string]any{}, &inbox); err != nil {
		fail("get_inbox: %v", err)
	}
	out.Inbox = inbox

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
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
		// 有些工具返回纯文本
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
