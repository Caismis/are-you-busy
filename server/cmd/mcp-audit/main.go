// MCP 层深度审查：真实客户端通过 Streamable HTTP + Agent 凭证连上 /mcp，逐项验证契约。
// 用法：go run ./cmd/mcp-audit /path/to/agw
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	fails  int
	passes int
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

func textOf(res *sdkmcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, " ")
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	if len(os.Args) < 2 {
		fmt.Println("usage: mcp-audit <path-to-agw>")
		os.Exit(2)
	}
	bin := os.Args[1]

	dir, err := os.MkdirTemp("", "agw-mcp-audit-")
	if err != nil {
		fmt.Println("create temp dir:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)
	db := filepath.Join(dir, "audit.db")

	addr, err := freeAddr()
	if err != nil {
		fmt.Println("pick free port:", err)
		os.Exit(1)
	}

	// 起网关。stdio 模式已移除，Agent 只能走 /mcp + 凭证。
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"AGW_ADDR="+addr, "AGW_DB="+db,
		"AGW_TOKEN="+deviceToken, "AGW_TZ=Asia/Shanghai")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Println("start gateway:", err)
		os.Exit(1)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	base := "http://" + addr
	if err := waitHealthy(ctx, base); err != nil {
		fmt.Println("gateway not healthy:", err)
		os.Exit(1)
	}

	// 给 auditor 和另一个 agent 各签发一条凭证。
	_, auditorToken, err := issueCredential(db, "auditor")
	if err != nil {
		fmt.Println("issue credential:", err)
		os.Exit(1)
	}
	if _, _, err := issueCredential(db, "other-agent"); err != nil {
		fmt.Println("issue credential:", err)
		os.Exit(1)
	}

	sess, err := sdkmcp.NewClient(
		&sdkmcp.Implementation{Name: "audit", Version: "1.0.0"}, nil,
	).Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:   base + "/mcp",
		HTTPClient: authedClient(auditorToken),
	}, nil)
	if err != nil {
		fmt.Println("connect failed:", err)
		os.Exit(1)
	}
	defer sess.Close()

	call := func(name string, args any) (*sdkmcp.CallToolResult, error) {
		return sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	}

	fmt.Println("===== 1. 工具清单与 schema =====")
	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		fmt.Println("list tools:", err)
		os.Exit(1)
	}
	want := []string{
		"get_user_status", "set_user_state", "clear_user_state",
		"send_notification", "get_notification", "list_notifications",
		"update_notification", "cancel_notification",
		"list_agents", "send_message", "get_inbox", "ack_message",
	}
	got := map[string]bool{}
	for _, t := range tools.Tools {
		got[t.Name] = true
	}
	check("12 个工具全部注册", len(tools.Tools) == 12, fmt.Sprintf("实际 %d 个", len(tools.Tools)))
	for _, w := range want {
		check("存在 "+w, got[w], "")
	}
	// 每个工具都要有描述和 input schema
	noDesc := []string{}
	for _, t := range tools.Tools {
		if strings.TrimSpace(t.Description) == "" {
			noDesc = append(noDesc, t.Name)
		}
	}
	check("所有工具都有 description", len(noDesc) == 0, strings.Join(noDesc, ","))

	fmt.Println("\n===== 2. 参数校验 =====")
	// 每项：真实工具名 + 故意非法的参数。期望工具层返回 IsError，
	// 且会话不崩（后续调用仍可用）。
	type bad struct {
		tool string
		desc string
		args map[string]any
	}
	for _, b := range []bad{
		{"send_notification", "缺 title", map[string]any{"body": "x"}},
		{"send_notification", "非法 priority", map[string]any{"title": "x", "priority": "asap"}},
		{"send_notification", "非法 policy", map[string]any{"title": "x", "deliveryPolicy": "whenever"}},
		{"send_notification", "metadata 超 8KiB", map[string]any{
			"title": "x", "metadata": map[string]any{"pad": strings.Repeat("y", 9000)},
		}},
		{"set_user_state", "非法 state", map[string]any{"state": "gaming"}},
		{"set_user_state", "until 在过去", map[string]any{"state": "working", "until": "2020-01-01T00:00:00Z"}},
		{"set_user_state", "interruptibility 越界", map[string]any{"state": "working", "interruptibility": 1.7}},
		{"send_message", "缺 body", map[string]any{"toAgent": "other"}},
		{"send_message", "缺 toAgent", map[string]any{"body": "x"}},
		{"send_message", "发给自己", map[string]any{"toAgent": "auditor", "body": "self"}},
		{"get_notification", "不存在的 id", map[string]any{"id": "nope"}},
		{"update_notification", "无任何字段", map[string]any{"id": "nope"}},
		{"ack_message", "不存在的 id", map[string]any{"id": "nope"}},
		{"list_notifications", "limit 超上限", map[string]any{"limit": 9999}},
		{"list_notifications", "非法 state 过滤", map[string]any{"state": "bogus"}},
	} {
		res, err := call(b.tool, b.args)
		isErr := err != nil || (res != nil && res.IsError)
		msg := ""
		if res != nil {
			msg = textOf(res)
		}
		if err != nil {
			msg = err.Error()
		}
		// 断言：必须真的调用到了该工具（不是 unknown tool）
		reached := !strings.Contains(msg, "unknown tool")
		check(fmt.Sprintf("%s %s → 报错", b.tool, b.desc),
			isErr && reached, truncate(msg, 72))
	}

	fmt.Println("\n===== 3. 错误信息是否可操作 =====")
	res, _ := call("get_notification", map[string]any{"id": "does-not-exist"})
	msg := ""
	if res != nil {
		msg = textOf(res)
	}
	check("not found 提示里含 list_notifications", strings.Contains(msg, "list_notifications"), truncate(msg, 80))

	res, _ = call("send_message", map[string]any{"toAgent": "auditor", "body": "x"})
	if res != nil {
		msg = textOf(res)
	}
	check("自发消息提示里含 list_agents", strings.Contains(msg, "list_agents"), truncate(msg, 80))

	fmt.Println("\n===== 4. 正常流程与幂等 =====")
	var created struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	res, err = call("send_notification", map[string]any{
		"title": "审计通知", "priority": "normal", "deliveryPolicy": "next_breakpoint",
	})
	if err == nil && res != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &created)
	}
	check("send_notification 返回 id", created.ID != "", created.ID)

	if created.ID != "" {
		res, _ = call("cancel_notification", map[string]any{"id": created.ID})
		check("cancel 成功", res != nil && !res.IsError, truncate(textOf(res), 50))
		res, _ = call("cancel_notification", map[string]any{"id": created.ID})
		check("重复 cancel 幂等（不报错）", res != nil && !res.IsError, truncate(textOf(res), 50))
		res, _ = call("update_notification", map[string]any{"id": created.ID, "title": "改"})
		check("已取消后 update 报冲突", res != nil && res.IsError, truncate(textOf(res), 60))
	}

	res, _ = call("clear_user_state", map[string]any{})
	check("clear_user_state 幂等", res != nil && !res.IsError, truncate(textOf(res), 50))

	fmt.Println("\n===== 5. 身份解析（凭证决定，参数不能冒充）=====")
	res, _ = call("get_inbox", map[string]any{})
	check("凭证绑定的 agent 可读自己 inbox", res != nil && !res.IsError, truncate(textOf(res), 50))

	// 身份只来自凭证。传别人的 agentId 必须硬报错，而不是静默使用凭证身份，
	// 也不是静默使用参数身份 —— 两者都会让调用方误以为操作成功了。
	res, _ = call("send_message", map[string]any{
		"toAgent": "someone-else", "body": "hello", "agentId": "other-agent",
	})
	mismatch := res != nil && res.IsError
	msg = ""
	if res != nil {
		msg = textOf(res)
	}
	check("agentId 与凭证不一致 → 报错", mismatch, truncate(msg, 70))
	check("报错信息说明是身份不匹配", strings.Contains(msg, "does not match") ||
		strings.Contains(msg, "authenticated agent identity"), truncate(msg, 70))

	// 传自己的 agentId 应当允许（与凭证一致）。
	res, _ = call("send_message", map[string]any{
		"toAgent": "someone-else", "body": "hello", "agentId": "auditor",
	})
	check("agentId 与凭证一致 → 允许", res != nil && !res.IsError, truncate(textOf(res), 50))

	// get_inbox / ack_message 的 schema 里没有 agentId：传了应被 schema 拒绝，
	// 所以不可能读别人的收件箱。
	res, _ = call("get_inbox", map[string]any{"agentId": "other-agent"})
	schemaRejects := (res != nil && res.IsError) || err != nil
	msg = ""
	if res != nil {
		msg = textOf(res)
	}
	check("get_inbox 不接受 agentId（无法读别人收件箱）", schemaRejects, truncate(msg, 60))

	// 无凭证的裸 HTTP 请求必须是 401。
	code, body, herr := rawPost(base+"/mcp", "")
	if herr != nil {
		check("无凭证请求", false, herr.Error())
	} else {
		check("无凭证请求返回 401", code == http.StatusUnauthorized,
			fmt.Sprintf("status=%d body=%s", code, truncate(body, 40)))
	}

	// 设备凭证不能当 Agent 凭证用。
	code, body, herr = rawPost(base+"/mcp", deviceToken)
	if herr != nil {
		check("设备 token 用于 /mcp", false, herr.Error())
	} else {
		check("设备 token 用于 /mcp 返回 401", code == http.StatusUnauthorized,
			fmt.Sprintf("status=%d body=%s", code, truncate(body, 40)))
	}

	fmt.Println("\n===== 6. 并发调用 =====")
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, e := call("send_notification", map[string]any{
				"title": fmt.Sprintf("并发 %d", i), "priority": "low",
			})
			mu.Lock()
			if e == nil && r != nil && !r.IsError {
				okCount++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	check("20 个并发 send_notification 全成功", okCount == 20, fmt.Sprintf("%d/20", okCount))

	res, _ = call("list_notifications", map[string]any{"limit": 100})
	var list struct {
		Notifications []struct{ ID string } `json:"notifications"`
	}
	if res != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &list)
	}
	check("并发后都能查到", len(list.Notifications) >= 20, fmt.Sprintf("查到 %d 条", len(list.Notifications)))

	fmt.Println("\n===== 7. 状态查询内容 =====")
	res, _ = call("get_user_status", map[string]any{})
	var st map[string]any
	if res != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &st)
	}
	for _, k := range []string{"state", "interruptibility", "confidence", "validUntil", "estimatedFreeAt", "reasons", "source"} {
		_, has := st[k]
		check("get_user_status 含 "+k, has, "")
	}

	fmt.Println("\n===== 8. 非法工具名 =====")
	_, err = call("no_such_tool", map[string]any{})
	check("未知工具返回错误而非崩溃", err != nil, fmt.Sprint(err))

	fmt.Printf("\n===== 结果：%d 通过 / %d 失败 =====\n", passes, fails)
	if fails > 0 {
		os.Exit(1)
	}
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
