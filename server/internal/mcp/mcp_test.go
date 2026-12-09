package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// testAgentID 是认证会话默认绑定的 Agent 身份。
//
// 身份不再有配置兜底：测试里模拟的是「已经用 Agent 凭证认证过的会话」，
// 真实部署里这件事由 internal/mcptransport 从 store 的凭证表校验后完成。
const testAgentID = "tester"

func testConfig() Config {
	return Config{
		Now: func() time.Time { return fixedNow },
	}
}

// newTestEnv 创建带内存后端的 MCP Server，并用 MCP 官方 SDK 的内存传输连一个客户端。
// 所有断言都走真实的 MCP 协议（tools/list、tools/call），包括 schema 校验。
// 默认会话以 testAgentID 认证。
func newTestEnv(t *testing.T, cfg Config) (*Server, *mockBackend, *sdkmcp.ClientSession) {
	t.Helper()
	return newTestEnvAs(t, cfg, testAgentID)
}

// newTestEnvAs 同 newTestEnv，但使用指定 Agent 的凭证身份。
func newTestEnvAs(t *testing.T, cfg Config, agentID string) (*Server, *mockBackend, *sdkmcp.ClientSession) {
	t.Helper()
	backend := newMockBackend()
	srv, cs := connectServerAuth(t, backend, cfg, agentID)
	return srv, backend, cs
}

// connectServer 用内存传输把任意 Backend 挂上 MCP Server，并以 agentID 认证。
func connectServer(t *testing.T, backend Backend, cfg Config) (*Server, *sdkmcp.ClientSession) {
	t.Helper()
	return connectServerAuth(t, backend, cfg, testAgentID)
}

// connectServerAuth 用内存传输连一个客户端，在服务端侧模拟传输层认证结果：
//
//   - agentID 非空：等价于传输层用 Agent 凭证校验成功，把绑定的 agent_id 写进
//     auth.TokenInfo.Extra 与 UserID（与 internal/mcptransport 的行为一致）；
//   - agentID 为空：等价于没有凭证（匿名请求 / stdio），MCP 层必须拒绝。
//
// 注入发生在服务端会话的 receiving middleware：它正处在
// RequireBearerToken 结果被翻译成 RequestExtra 的位置，之后工具 handler
// 拿到的 CallToolRequest.Extra 与真实部署完全一致。
func connectServerAuth(t *testing.T, backend Backend, cfg Config, agentID string) (*Server, *sdkmcp.ClientSession) {
	t.Helper()
	// currentSession 是本函数即将建立的会话；middleware 只给它的请求注入身份。
	var currentSession *sdkmcp.ServerSession
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return fixedNow }
	}
	srv, err := New(backend, cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	var tokenInfo *auth.TokenInfo
	if agentID != "" {
		tokenInfo = &auth.TokenInfo{
			UserID: agentID,
			Extra:  map[string]any{"agent_id": agentID},
		}
	}

	// 服务端 receiving middleware 模拟「传输层已认证」：真实部署里这一步由
	// RequireBearerToken 完成，并把 TokenInfo 放进 RequestExtra。
	//
	// 注入身份必须跟着「本次请求的会话」走，不能用闭包捕获的身份：middleware 挂在
	// Server 上而不是会话上，同一服务器连多个客户端时每层都会执行。真实部署里
	// 传输层也是每个 HTTP 请求各自校验，同理。
	srv.SDK().AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if call, ok := req.(*sdkmcp.CallToolRequest); ok &&
				call.Session != nil && call.Session == currentSession {
				if call.Extra == nil {
					call.Extra = &sdkmcp.RequestExtra{}
				}
				call.Extra.TokenInfo = tokenInfo
			}
			return next(ctx, method, req)
		}
	})

	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	serverSession, err := srv.SDK().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	currentSession = serverSession

	t.Cleanup(func() { serverSession.Close() })

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { clientSession.Close() })

	return srv, clientSession
}

func callTool(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) *sdkmcp.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error: %v", name, err)
	}
	if res == nil {
		t.Fatalf("CallTool(%s) returned nil result", name)
	}
	return res
}

// callToolRaw 调用工具并同时返回协议错误，供「参数 schema 层就拒绝」的断言使用。
func callToolRaw(cs *sdkmcp.ClientSession, name string, args map[string]any) (*sdkmcp.CallToolResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
}

// decode 把 structuredContent 解回 Go 类型。
func decode[T any](t *testing.T, res *sdkmcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("expected success, got tool error: %s", toolErrorText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal structured content %s: %v", string(b), err)
	}
	return out
}

// expectToolError 断言调用失败，并检查错误信息包含所有指定片段。
func expectToolError(t *testing.T, res *sdkmcp.CallToolResult, want ...string) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected tool error, got success: %s", mustJSON(res.StructuredContent))
	}
	text := toolErrorText(res)
	if text == "" {
		t.Fatalf("tool error has empty message")
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("tool error %q does not contain %q", text, w)
		}
	}
	return text
}

func toolErrorText(res *sdkmcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		switch v := c.(type) {
		case *sdkmcp.TextContent:
			b.WriteString(v.Text)
		default:
			b.WriteString(fmt.Sprint(v))
		}
	}
	return b.String()
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func ptr[T any](v T) *T { return &v }

// TestToolCatalog 校验 12 个工具的名字、描述和 JSON Schema。
func TestToolCatalog(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	want := []string{
		"get_user_status", "set_user_state", "clear_user_state",
		"send_notification", "get_notification", "list_notifications",
		"update_notification", "cancel_notification",
		"list_agents", "send_message", "get_inbox", "ack_message",
	}
	if len(list.Tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(list.Tools), len(want))
	}
	byName := map[string]*sdkmcp.Tool{}
	for _, tool := range list.Tools {
		byName[tool.Name] = tool
		if len(tool.Description) < 60 {
			t.Errorf("tool %q description too short (%d chars)", tool.Name, len(tool.Description))
		}
		if tool.InputSchema == nil {
			t.Errorf("tool %q has no input schema", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("tool %q has no output schema", tool.Name)
		}
	}
	for _, name := range want {
		if byName[name] == nil {
			t.Errorf("missing tool %q", name)
		}
	}

	// 参数 schema：必填、枚举、默认值、范围都应能被 Agent 看到。
	send := inputSchema(t, byName["send_notification"])
	assertRequired(t, send, "title")
	assertEnumContains(t, at(t, send, "properties", "priority", "enum"), "urgent", "normal")
	assertJSONEqual(t, at(t, send, "properties", "priority", "default"), "normal")
	assertJSONEqual(t, at(t, send, "properties", "deliveryPolicy", "default"), "next_breakpoint")
	assertJSONEqual(t, at(t, send, "properties", "title", "maxLength"), float64(200))

	get := inputSchema(t, byName["get_notification"])
	assertRequired(t, get, "id")

	msg := inputSchema(t, byName["send_message"])
	assertRequired(t, msg, "toAgent", "body")
	assertJSONEqual(t, at(t, msg, "properties", "body", "minLength"), float64(1))

	inbox := inputSchema(t, byName["get_inbox"])
	assertJSONEqual(t, at(t, inbox, "properties", "unreadOnly", "default"), true)
	assertJSONEqual(t, at(t, inbox, "properties", "limit", "default"), float64(20))
	assertJSONEqual(t, at(t, inbox, "properties", "limit", "maximum"), float64(100))

	// 身份相关：读别人数据/确认别人消息的工具不再暴露 agentId 参数，
	// 其余带 agentId 的工具在 schema 里保留（语义改成「必须与凭证一致」）。
	for _, name := range []string{"get_inbox", "ack_message"} {
		schema := inputSchema(t, byName[name])
		if _, ok := schema["properties"].(map[string]any)["agentId"]; ok {
			t.Errorf("tool %q must not accept agentId: identity comes only from the credential", name)
		}
	}
	for _, name := range []string{"send_message", "send_notification", "set_user_state", "clear_user_state"} {
		schema := inputSchema(t, byName[name])
		props, ok := schema["properties"].(map[string]any)
		if !ok || props["agentId"] == nil {
			t.Errorf("tool %q should keep agentId as an optional consistency check", name)
		}
	}

	setState := inputSchema(t, byName["set_user_state"])
	assertRequired(t, setState, "state")
	stateEnum := at(t, setState, "properties", "state", "enum")
	assertEnumContains(t, stateEnum,
		"deep_focus", "working", "idle", "away", "meeting", "sleeping")
	assertEnumExcludes(t, stateEnum, "unknown")
	assertJSONEqual(t, at(t, setState, "properties", "interruptibility", "minimum"), float64(0))
	assertJSONEqual(t, at(t, setState, "properties", "interruptibility", "maximum"), float64(1))

	listNotifs := inputSchema(t, byName["list_notifications"])
	assertEnumContains(t, at(t, listNotifs, "properties", "state", "enum"),
		"queued", "scheduled", "delivered", "read", "dismissed", "expired", "cancelled")

	// 只读工具要带 readOnlyHint，写工具不能误报只读。
	if a := byName["get_user_status"].Annotations; a == nil || !a.ReadOnlyHint {
		t.Errorf("get_user_status should be annotated read-only")
	}
	if a := byName["send_notification"].Annotations; a == nil || a.ReadOnlyHint {
		t.Errorf("send_notification must not be annotated read-only")
	}
}

func inputSchema(t *testing.T, tool *sdkmcp.Tool) map[string]any {
	t.Helper()
	m, ok := tool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("tool %q input schema has type %T, want map", tool.Name, tool.InputSchema)
	}
	return m
}

// at 读取 schema 里的嵌套字段；路径不存在时返回 nil。
func at(t *testing.T, root map[string]any, path ...string) any {
	t.Helper()
	var cur any = root
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

func assertRequired(t *testing.T, schema map[string]any, names ...string) {
	t.Helper()
	raw, ok := schema["required"].([]any)
	if !ok {
		t.Fatalf("schema has no required list: %v", schema["required"])
	}
	have := map[string]bool{}
	for _, v := range raw {
		if s, ok := v.(string); ok {
			have[s] = true
		}
	}
	for _, name := range names {
		if !have[name] {
			t.Errorf("required list %v is missing %q", raw, name)
		}
	}
}

func assertEnumContains(t *testing.T, v any, values ...string) {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("enum is %T, want []any", v)
	}
	have := map[string]bool{}
	for _, e := range raw {
		if s, ok := e.(string); ok {
			have[s] = true
		}
	}
	for _, want := range values {
		if !have[want] {
			t.Errorf("enum %v is missing %q", raw, want)
		}
	}
}

func assertEnumExcludes(t *testing.T, v any, values ...string) {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("enum is %T, want []any", v)
	}
	have := map[string]bool{}
	for _, e := range raw {
		if s, ok := e.(string); ok {
			have[s] = true
		}
	}
	for _, unwanted := range values {
		if have[unwanted] {
			t.Errorf("enum %v must not contain %q", raw, unwanted)
		}
	}
}

func assertJSONEqual(t *testing.T, got any, want any) {
	t.Helper()
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("got %s, want %s", gb, wb)
	}
}
