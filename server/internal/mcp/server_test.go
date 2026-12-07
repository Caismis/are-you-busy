package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNewValidation(t *testing.T) {
	if _, err := New(nil, Config{}); err == nil {
		t.Fatal("New(nil) should fail")
	}
	if _, err := New(newMockBackend(), Config{}); err != nil {
		t.Fatalf("New with only a backend should succeed: %v", err)
	}
}

// reqWithToken 构造一个「传输层已认证为 agentID」的请求；agentID 为空表示没有凭证。
func reqWithToken(agentID string) *sdkmcp.CallToolRequest {
	if agentID == "" {
		return &sdkmcp.CallToolRequest{}
	}
	return &sdkmcp.CallToolRequest{
		Extra: &sdkmcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{UserID: agentID, Extra: map[string]any{"agent_id": agentID}},
		},
	}
}

// TestResolveAgentID 覆盖身份解析的全部安全规则。
func TestResolveAgentID(t *testing.T) {
	srv, err := New(newMockBackend(), testConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("credential decides identity", func(t *testing.T) {
		id, err := srv.resolveAgentID(reqWithToken("dot"), "")
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("credential allows matching explicit agentId", func(t *testing.T) {
		id, err := srv.resolveAgentID(reqWithToken("dot"), "dot")
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("credential rejects impersonation via agentId", func(t *testing.T) {
		_, err := srv.resolveAgentID(reqWithToken("dot"), testAgentID)
		// 不是 401（凭证本身有效），但必须是硬错误，不能静默改成 dot。
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("expected ErrConflict, got %v", err)
		}
		if errors.Is(err, ErrUnauthorized) {
			t.Fatalf("a valid credential must not be reported as unauthorized: %v", err)
		}
		if !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("expected mismatch error, got %v", err)
		}
	})

	t.Run("no credential rejects even with agentId", func(t *testing.T) {
		_, err := srv.resolveAgentID(reqWithToken(""), "dot")
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("no credential rejects anonymous call", func(t *testing.T) {
		_, err := srv.resolveAgentID(nil, "")
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
		if strings.Contains(err.Error(), "configure a default agent") {
			t.Fatalf("error still advertises the removed default-agent fallback: %v", err)
		}
	})

	t.Run("no default fallback exists", func(t *testing.T) {
		// 即便服务器配置了任何东西，没有凭证也不可能有身份。
		srv, err := New(newMockBackend(), testConfig())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if id, err := srv.resolveAgentID(reqWithToken(""), ""); !errors.Is(err, ErrUnauthorized) || id != "" {
			t.Fatalf("got %q, %v; want unauthorized", id, err)
		}
	})

	t.Run("credential with invalid identity is rejected", func(t *testing.T) {
		_, err := srv.resolveAgentID(reqWithToken("bad agent!"), "")
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized for invalid identity, got %v", err)
		}
	})

	t.Run("agentId claim alias is honoured", func(t *testing.T) {
		req := &sdkmcp.CallToolRequest{Extra: &sdkmcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{Extra: map[string]any{"agentId": "dot"}},
		}}
		id, err := srv.resolveAgentID(req, "")
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("token UserID alone is not an identity", func(t *testing.T) {
		// UserID 在许多部署里是「用户」而不是「Agent」，不能拿它当身份。
		req := &sdkmcp.CallToolRequest{Extra: &sdkmcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{UserID: "dot"},
		}}
		if _, err := srv.resolveAgentID(req, ""); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})
}
