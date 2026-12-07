// Command mcp-revoke-verify 验证「撤销凭证后旧凭证立即失效」。
//
// 验收场景（用户指定）：
//  1. 同一个客户端用凭证成功调用一次 MCP 工具；
//  2. 撤销该凭证；
//  3. 不重启客户端、不重启网关，用旧凭证再调用一次；
//  4. 必须拿到 401，且不能新增通知。
//
// 另外验证：撤销凭证不等于取消提醒 —— 撤销前已持久化受理的通知仍然存在，
// 并且能继续被投递调度器看到。
//
// 用法：go run ./cmd/mcp-revoke-verify /path/to/agw
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const deviceToken = "revoke-verify-device-token"

var (
	passes int
	fails  int
)

func check(name string, ok bool, detail string) {
	if ok {
		passes++
		fmt.Printf("  ok   %-46s %s\n", name, detail)
	} else {
		fails++
		fmt.Printf("  FAIL %-46s %s\n", name, detail)
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: mcp-revoke-verify <path-to-agw>")
		os.Exit(2)
	}
	bin := os.Args[1]

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	dir, err := os.MkdirTemp("", "agw-revoke-")
	if err != nil {
		fail("create temp dir: %v", err)
	}
	defer os.RemoveAll(dir)
	db := dir + "/agw.db"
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
	fmt.Println("网关已启动", addr)

	// 2. 签发凭证（在网关本机用 agw-agent，或直接调 store）。
	//    这里通过同一个二进制的 agw-agent 子命令不可用（那是独立 binary），
	//    所以用 store 直接签发。
	agentID, token, err := issueCredential(db, "revoke-test-agent")
	if err != nil {
		fail("issue credential: %v", err)
	}
	fmt.Printf("已签发凭证 agent=%s\n\n", agentID)

	// 3. 同一个客户端：先成功调用一次。
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "revoke-verify", Version: "1.0.0"}, nil)
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   base + "/mcp",
		HTTPClient: authedClient(token),
	}
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		fail("connect: %v", err)
	}
	defer sess.Close()

	fmt.Println("===== 撤销前 =====")
	before, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "send_notification",
		Arguments: map[string]any{
			"title":    "撤销前提交的通知",
			"priority": "normal",
		},
	})
	if err != nil {
		check("撤销前 send_notification 成功", false, err.Error())
	} else {
		check("撤销前 send_notification 成功", !before.IsError, "")
	}

	countBefore, err := countNotifications(base, deviceToken)
	if err != nil {
		check("读取通知总数", false, err.Error())
	} else {
		check("撤销前已有 1 条通知", countBefore == 1, fmt.Sprintf("实际 %d 条", countBefore))
	}

	// 4. 撤销凭证。客户端和网关都不重启。
	fmt.Println("\n===== 撤销凭证（不重启客户端、不重启网关）=====")
	if err := revokeCredential(db, agentID); err != nil {
		fail("revoke: %v", err)
	}
	check("凭证已撤销", true, "")

	// 5. 同一客户端、同一会话、旧 token 再调用：必须 401，且不新增通知。
	fmt.Println("\n===== 撤销后（同一客户端、同一会话、旧凭证）=====")
	after, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "send_notification",
		Arguments: map[string]any{
			"title":    "撤销后不应被受理的通知",
			"priority": "normal",
		},
	})
	denied := false
	detail := ""
	switch {
	case err != nil:
		denied = true
		detail = err.Error()
		if strings.Contains(err.Error(), "401") {
			detail = "401 " + truncate(err.Error(), 60)
		}
	case after != nil && after.IsError:
		denied = true
		detail = truncate(textOf(after), 60)
	}
	check("撤销后旧凭证被拒绝", denied, detail)

	// 独立验证：直接打 HTTP，确认状态码是 401。
	code, body, err := rawPost(base+"/mcp", token)
	if err != nil {
		check("直接 HTTP 探测", false, err.Error())
	} else {
		check("直接 HTTP 返回 401", code == http.StatusUnauthorized,
			fmt.Sprintf("status=%d body=%s", code, truncate(body, 50)))
	}

	countAfter, err := countNotifications(base, deviceToken)
	if err != nil {
		check("撤销后读取通知总数", false, err.Error())
	} else {
		check("撤销后没有新增通知", countAfter == countBefore,
			fmt.Sprintf("撤销前 %d 条，撤销后 %d 条", countBefore, countAfter))
	}

	// 6. 撤销凭证不等于取消提醒：撤销前受理的通知仍在库里、状态未被改成
	//    cancelled，仍由调度器持有。
	//
	//    注意不能断言它出现在 pending 里：没有设备上报信号时状态是 idle、
	//    breakpoint 窗口关闭，网关不会在状态未知时投递 —— 这是设计行为。
	//    这里只验证「撤销没有把它取消掉」。
	fmt.Println("\n===== 撤销不影响已受理的提醒 =====")
	still, err := notificationsDetail(base, deviceToken)
	if err != nil {
		check("撤销前受理的通知仍在库里", false, err.Error())
	} else {
		check("撤销前受理的通知仍在库里", still.count >= 1, fmt.Sprintf("%d 条", still.count))
		check("状态未被撤销成 cancelled", still.cancelled == 0,
			fmt.Sprintf("cancelled %d 条", still.cancelled))
		if still.firstTitle != "" {
			check("标题与提交时一致", still.firstTitle == "撤销前提交的通知",
				fmt.Sprintf("%q state=%s", still.firstTitle, still.firstState))
		}
	}

	fmt.Printf("\n===== 结果：%d 通过 / %d 失败 =====\n", passes, fails)
	if fails > 0 {
		os.Exit(1)
	}
}

// authedClient 返回一个固定带 Authorization 头的 HTTP 客户端。
// 不使用任何 cookie 或会话缓存，确保每次请求都重新带上凭证。
func authedClient(token string) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: headerRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		},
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

// rawPost 直接向 /mcp 发一个 initialize 请求，用来观察原始 HTTP 状态码。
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

// countNotifications 用设备凭证数一下通知总数（设备凭证不受 Agent 凭证撤销影响）。
func countNotifications(base, deviceToken string) (int, error) {
	req, err := http.NewRequest(http.MethodGet, base+"/api/v1/notifications?limit=100", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+deviceToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var out struct {
		Notifications []struct {
			ID string `json:"id"`
		} `json:"notifications"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return len(out.Notifications), nil
}

func textOf(res *sdkmcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, " ")
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "FAILED: "+format+"\n", args...)
	os.Exit(1)
}
