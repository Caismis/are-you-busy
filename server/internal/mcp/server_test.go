package mcp

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNewValidation(t *testing.T) {
	if _, err := New(nil, Config{}); err == nil {
		t.Fatal("New(nil) should fail")
	}
	if _, err := New(newMockBackend(), Config{DefaultAgentID: "bad agent!"}); err == nil {
		t.Fatal("New with invalid DefaultAgentID should fail")
	}
}

func TestResolveAgentID(t *testing.T) {
	srv, err := New(newMockBackend(), testConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	reqWithToken := func(id string) *sdkmcp.CallToolRequest {
		return &sdkmcp.CallToolRequest{
			Extra: &sdkmcp.RequestExtra{
				TokenInfo: &auth.TokenInfo{Extra: map[string]any{"agent_id": id}},
			},
		}
	}

	t.Run("token wins", func(t *testing.T) {
		id, err := srv.resolveAgentID(reqWithToken("dot"), "", true)
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("token allows matching explicit", func(t *testing.T) {
		id, err := srv.resolveAgentID(reqWithToken("dot"), "dot", true)
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("token rejects impersonation", func(t *testing.T) {
		_, err := srv.resolveAgentID(reqWithToken("dot"), "tester", true)
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("expected impersonation error, got %v", err)
		}
	})

	t.Run("explicit without token", func(t *testing.T) {
		id, err := srv.resolveAgentID(nil, "dot", true)
		if err != nil || id != "dot" {
			t.Fatalf("got %q, %v; want dot", id, err)
		}
	})

	t.Run("default fallback", func(t *testing.T) {
		id, err := srv.resolveAgentID(nil, "", true)
		if err != nil || id != "tester" {
			t.Fatalf("got %q, %v; want tester", id, err)
		}
	})

	t.Run("missing required identity", func(t *testing.T) {
		srv, err := New(newMockBackend(), Config{Now: testConfig().Now})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, err = srv.resolveAgentID(nil, "", true)
		if err == nil || !strings.Contains(err.Error(), "agent identity is required") {
			t.Fatalf("expected identity error, got %v", err)
		}
		if id, err := srv.resolveAgentID(nil, "", false); err != nil || id != "" {
			t.Fatalf("optional identity should be empty, got %q, %v", id, err)
		}
	})
}
