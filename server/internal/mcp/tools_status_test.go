package mcp

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGetUserStatus(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	status := decode[UserStatus](t, callTool(t, cs, "get_user_status", nil))
	if status.State != StateWorking {
		t.Errorf("state = %q, want %q", status.State, StateWorking)
	}
	if status.Source != SourceInferred {
		t.Errorf("source = %q, want inferred", status.Source)
	}
	if status.Reasons == nil {
		t.Errorf("reasons must be an empty array, not null")
	}
	if status.Interruptibility != 0.35 {
		t.Errorf("interruptibility = %v, want 0.35", status.Interruptibility)
	}
}

func TestGetUserStatusBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("GetUserStatus", errors.New("presence engine offline"))

	expectToolError(t, callTool(t, cs, "get_user_status", nil), "get_user_status", "presence engine offline")
}

func TestSetUserState(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())

	res := callTool(t, cs, "set_user_state", map[string]any{
		"state": "meeting",
		"note":  "  calendar: sprint review  ",
	})
	status := decode[UserStatus](t, res)
	if status.State != StateMeeting {
		t.Errorf("state = %q, want meeting", status.State)
	}
	if status.Source != SourceExplicit {
		t.Errorf("source = %q, want explicit", status.Source)
	}
	// meeting 的默认 interruptibility 是 0.05。
	if status.Interruptibility != 0.05 {
		t.Errorf("interruptibility = %v, want default 0.05", status.Interruptibility)
	}

	explicit := backend.snapshotExplicit()
	if explicit == nil {
		t.Fatalf("backend did not receive explicit state")
	}
	if explicit.Agent != "tester" {
		t.Errorf("agent = %q, want tester", explicit.Agent)
	}
	if explicit.Note != "calendar: sprint review" {
		t.Errorf("note = %q, want trimmed", explicit.Note)
	}
}

func TestSetUserStateExplicitValues(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	until := fixedNow.Add(45 * time.Minute)

	status := decode[UserStatus](t, callTool(t, cs, "set_user_state", map[string]any{
		"state":            "deep_focus",
		"interruptibility": 0.2,
		"until":            until.Format(time.RFC3339),
	}))
	if status.Interruptibility != 0.2 {
		t.Errorf("interruptibility = %v, want 0.2", status.Interruptibility)
	}
	explicit := backend.snapshotExplicit()
	if explicit == nil || explicit.Until == nil {
		t.Fatalf("until was not passed to backend")
	}
	if !explicit.Until.Equal(until) {
		t.Errorf("until = %s, want %s", explicit.Until, until)
	}
}

func TestSetUserStateValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{
			name: "invalid state",
			args: map[string]any{"state": "busy"},
			want: []string{"state", "busy", "deep_focus"},
		},
		{
			name: "missing state",
			args: map[string]any{},
			want: []string{"state"},
		},
		{
			name: "interruptibility too high",
			args: map[string]any{"state": "working", "interruptibility": 1.5},
			want: []string{"interruptibility"},
		},
		{
			name: "interruptibility negative",
			args: map[string]any{"state": "working", "interruptibility": -0.1},
			want: []string{"interruptibility"},
		},
		{
			name: "until in the past",
			args: map[string]any{
				"state": "meeting",
				"until": fixedNow.Add(-time.Minute).Format(time.RFC3339),
			},
			want: []string{"until", "future"},
		},
		{
			name: "bad until format",
			args: map[string]any{"state": "meeting", "until": "tomorrow"},
			want: []string{"until"},
		},
		{
			name: "note too long",
			args: map[string]any{"state": "working", "note": strings.Repeat("x", 501)},
			want: []string{"note"},
		},
		{
			name: "invalid agent id",
			args: map[string]any{"state": "working", "agentId": "bad agent!"},
			want: []string{"agentId"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectToolError(t, callTool(t, cs, "set_user_state", tc.args), tc.want...)
		})
	}
}

func TestSetUserStateBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("SetExplicitState", errors.New("database is locked"))

	expectToolError(t, callTool(t, cs, "set_user_state", map[string]any{"state": "idle"}),
		"set_user_state", "database is locked")
}

func TestClearUserState(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())

	// 先设置，再清除。
	decode[UserStatus](t, callTool(t, cs, "set_user_state", map[string]any{"state": "sleeping"}))
	out := decode[ClearUserStateOutput](t, callTool(t, cs, "clear_user_state", nil))
	if out.Status.Source != SourceInferred {
		t.Errorf("source after clear = %q, want inferred", out.Status.Source)
	}
	if backend.snapshotExplicit() != nil {
		t.Errorf("backend still has explicit state after clear")
	}

	// 再清一次也应当成功（幂等）。
	out = decode[ClearUserStateOutput](t, callTool(t, cs, "clear_user_state", nil))
	if out.Status.State != StateWorking {
		t.Errorf("state = %q, want working", out.Status.State)
	}
}

func TestClearUserStateBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("ClearExplicitState", errors.New("write failed"))

	expectToolError(t, callTool(t, cs, "clear_user_state", nil), "clear_user_state", "write failed")
}
