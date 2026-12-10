// Command mcp-onboarding-client exercises the exact MCP client configuration
// documented in README.md against a real gateway.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type fileConfig struct {
	MCPServers map[string]struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"mcpServers"`
}

type clientConfig struct {
	URL   string
	Token string
}

var failures int

func pass(format string, args ...any) {
	fmt.Printf("PASS "+format+"\n", args...)
}

func fail(format string, args ...any) {
	failures++
	fmt.Printf("FAIL "+format+"\n", args...)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mcp-onboarding-client <exercise|expect-unauthorized> -config PATH [-agent ID]")
		os.Exit(2)
	}
	mode := os.Args[1]
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	configPath := fs.String("config", "", "README-shaped MCP client config JSON")
	agentID := fs.String("agent", "my-agent", "expected credential-bound agent id")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "-config is required")
		os.Exit(2)
	}

	cfg, err := readConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FAIL read README-shaped MCP config: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch mode {
	case "exercise":
		exercise(ctx, cfg, *agentID)
	case "expect-unauthorized":
		expectUnauthorized(ctx, cfg)
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", mode)
		os.Exit(2)
	}
	if failures > 0 {
		os.Exit(1)
	}
}

func readConfig(path string) (clientConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return clientConfig{}, err
	}
	var fc fileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return clientConfig{}, fmt.Errorf("invalid JSON: %w", err)
	}
	entry, ok := fc.MCPServers["are-you-busy"]
	if !ok {
		return clientConfig{}, fmt.Errorf("missing mcpServers.are-you-busy")
	}
	if entry.Type != "http" {
		return clientConfig{}, fmt.Errorf("type = %q, want http", entry.Type)
	}
	if !strings.HasSuffix(entry.URL, "/mcp") {
		return clientConfig{}, fmt.Errorf("url %q does not end in /mcp", entry.URL)
	}
	auth := entry.Headers["Authorization"]
	if !strings.HasPrefix(auth, "Bearer ") || len(strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))) == 0 {
		return clientConfig{}, fmt.Errorf("missing Authorization bearer header")
	}
	return clientConfig{URL: entry.URL, Token: strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))}, nil
}

func connect(ctx context.Context, cfg clientConfig) (*sdkmcp.ClientSession, error) {
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "onboarding-acceptance-client", Version: "1.0.0"}, nil)
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   cfg.URL,
		HTTPClient: authedClient(cfg.Token),
	}
	return client.Connect(ctx, transport, nil)
}

func exercise(ctx context.Context, cfg clientConfig, agentID string) {
	pass("README-shaped MCP config is valid")
	sess, err := connect(ctx, cfg)
	if err != nil {
		fail("connect real MCP client to /mcp: %v", err)
		return
	}
	defer sess.Close()
	pass("connect real MCP client to /mcp")

	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		fail("list MCP tools: %v", err)
	} else {
		names := make([]string, 0, len(tools.Tools))
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
		}
		sort.Strings(names)
		if len(names) != 12 {
			fail("list MCP tools: got %d tools, want 12", len(names))
		} else {
			pass("list MCP tools exposes the documented 12 tools")
		}
	}

	var status map[string]any
	if err := call(ctx, sess, "get_user_status", map[string]any{}, &status); err != nil {
		fail("call get_user_status: %v", err)
	} else if status["state"] == "" || status["source"] == "" || status["validUntil"] == "" {
		fail("call get_user_status: incomplete response %#v", status)
	} else {
		pass("call get_user_status - state=%v source=%v", status["state"], status["source"])
	}

	title := "MCP onboarding " + time.Now().UTC().Format("150405.000000")
	var created map[string]any
	if err := call(ctx, sess, "send_notification", map[string]any{
		"title":          title,
		"body":           "created by the real Agent onboarding acceptance client",
		"priority":       "normal",
		"deliveryPolicy": "immediate",
	}, &created); err != nil {
		fail("call send_notification: %v", err)
		return
	}
	notificationID, _ := created["id"].(string)
	if notificationID == "" {
		fail("call send_notification: response has no id: %#v", created)
		return
	}
	pass("call send_notification - id=%s state=%v", notificationID, created["state"])

	validStates := map[string]bool{"queued": true, "scheduled": true, "delivered": true, "read": true, "dismissed": true, "expired": true, "cancelled": true}
	var first map[string]any
	if err := call(ctx, sess, "get_notification", map[string]any{"id": notificationID}, &first); err != nil {
		fail("track notification with get_notification: %v", err)
	} else {
		time.Sleep(250 * time.Millisecond)
		var second map[string]any
		if err := call(ctx, sess, "get_notification", map[string]any{"id": notificationID}, &second); err != nil {
			fail("track notification with second get_notification: %v", err)
		} else if first["id"] != notificationID || second["id"] != notificationID || !validStates[fmt.Sprint(second["state"])] {
			fail("track notification with get_notification: inconsistent responses first=%#v second=%#v", first, second)
		} else {
			pass("track notification with get_notification - state=%v priority=%v", second["state"], second["priority"])
		}
	}

	var inbox map[string]any
	if err := call(ctx, sess, "get_inbox", map[string]any{}, &inbox); err != nil {
		fail("call get_inbox: %v", err)
	} else if inbox["agentId"] != agentID {
		fail("call get_inbox: agentId=%v, want credential-bound %q", inbox["agentId"], agentID)
	} else {
		pass("call get_inbox - agentId=%v unreadCount=%v", inbox["agentId"], inbox["unreadCount"])
	}

	var message map[string]any
	if err := call(ctx, sess, "send_message", map[string]any{
		"toAgent": "onboarding-recipient",
		"subject": "onboarding",
		"body":    "hello from the real MCP onboarding acceptance client",
	}, &message); err != nil {
		fail("call send_message: %v", err)
	} else if message["id"] == "" || message["fromAgent"] != agentID || message["toAgent"] != "onboarding-recipient" {
		fail("call send_message: unexpected response %#v", message)
	} else {
		pass("call send_message - id=%v state=%v", message["id"], message["state"])
	}
}

func expectUnauthorized(ctx context.Context, cfg clientConfig) {
	sess, err := connect(ctx, cfg)
	if err != nil {
		if unauthorized(err) {
			pass("revoked credential is rejected with 401/Unauthorized on connect")
		} else {
			fail("revoked credential connect failed for a non-auth reason: %v", err)
		}
		return
	}
	defer sess.Close()

	var status map[string]any
	err = call(ctx, sess, "get_user_status", map[string]any{}, &status)
	if err == nil {
		fail("revoked credential could still call get_user_status: %#v", status)
	} else if unauthorized(err) {
		pass("revoked credential is rejected with 401/Unauthorized on get_user_status")
	} else {
		fail("revoked credential call failed for a non-auth reason: %v", err)
	}
}

func unauthorized(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "401") || strings.Contains(s, "unauthorized")
}

func authedClient(token string) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: headerRoundTripper{token: token, base: http.DefaultTransport}}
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
