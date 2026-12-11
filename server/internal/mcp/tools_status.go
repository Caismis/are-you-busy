package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// GetUserStatusInput 没有参数。
//
// 保留成空结构体而不是 any，是为了让 schema 明确是空对象（additionalProperties=false），
// Agent 不会猜出一些不存在的参数。
type GetUserStatusInput struct{}

// SetUserStateInput 是 set_user_state 的参数。
type SetUserStateInput struct {
	State            UserState  `json:"state" jsonschema:"State to set: deep_focus, working, idle, away, meeting, or sleeping."`
	Interruptibility *float64   `json:"interruptibility,omitempty" jsonschema:"How interruptible the user is, 0.0-1.0. Omit to use a conservative default for the state."`
	Until            *time.Time `json:"until,omitempty" jsonschema:"RFC3339 time after which the override stops applying; numeric timezone offsets are accepted and normalized to UTC. Must be in the future. Omit for no expiry."`
	Note             string     `json:"note,omitempty" jsonschema:"Optional reason for the override, shown to the user and stored for audit. Maximum 500 characters."`
	AgentID          string     `json:"agentId,omitempty" jsonschema:"Optional. The acting agent always comes from your Agent credential. If you set this, it must equal your authenticated agent id, otherwise the call is rejected."`
}

// ClearUserStateInput 是 clear_user_state 的参数。
type ClearUserStateInput struct {
	AgentID string `json:"agentId,omitempty" jsonschema:"Optional. The acting agent always comes from your Agent credential. If you set this, it must equal your authenticated agent id, otherwise the call is rejected."`
}

// getUserStatus 返回当前融合状态。
func (s *Server) getUserStatus(ctx context.Context, _ *sdkmcp.CallToolRequest, _ GetUserStatusInput) (*sdkmcp.CallToolResult, UserStatus, error) {
	status, err := s.backend.GetUserStatus(ctx)
	if err != nil {
		return nil, UserStatus{}, fmt.Errorf("get_user_status: %w", err)
	}
	status.Reasons = nonNilReasons(status.Reasons)
	return nil, status, nil
}

// setUserState 写入显式状态并返回重新融合后的状态。
func (s *Server) setUserState(ctx context.Context, req *sdkmcp.CallToolRequest, in SetUserStateInput) (*sdkmcp.CallToolResult, UserStatus, error) {
	if !in.State.settable() {
		return nil, UserStatus{}, validEnum("state", string(in.State), []string{
			string(StateDeepFocus), string(StateWorking), string(StateIdle),
			string(StateAway), string(StateMeeting), string(StateSleeping),
		})
	}

	interruptibility := in.State.defaultInterruptibility()
	if in.Interruptibility != nil {
		if err := validateUnit("interruptibility", *in.Interruptibility); err != nil {
			return nil, UserStatus{}, err
		}
		interruptibility = *in.Interruptibility
	}

	if in.Until != nil && !in.Until.After(s.now()) {
		return nil, UserStatus{}, fmt.Errorf("until must be in the future (now is %s)", s.now().Format(time.RFC3339))
	}
	if err := validateOptionalText("note", in.Note, maxNoteLen); err != nil {
		return nil, UserStatus{}, err
	}

	agentID, err := s.resolveAgentID(req, in.AgentID)
	if err != nil {
		return nil, UserStatus{}, err
	}

	status, err := s.backend.SetExplicitState(ctx, ExplicitState{
		Agent:            agentID,
		State:            in.State,
		Interruptibility: interruptibility,
		Note:             strings.TrimSpace(in.Note),
		Until:            in.Until,
	})
	if err != nil {
		return nil, UserStatus{}, fmt.Errorf("set_user_state: %w", err)
	}
	status.Reasons = nonNilReasons(status.Reasons)
	return nil, status, nil
}

// clearUserState 清除显式状态并返回重新融合后的状态。
func (s *Server) clearUserState(ctx context.Context, req *sdkmcp.CallToolRequest, in ClearUserStateInput) (*sdkmcp.CallToolResult, ClearUserStateOutput, error) {
	if _, err := s.resolveAgentID(req, in.AgentID); err != nil {
		return nil, ClearUserStateOutput{}, err
	}
	status, err := s.backend.ClearExplicitState(ctx)
	if err != nil {
		return nil, ClearUserStateOutput{}, fmt.Errorf("clear_user_state: %w", err)
	}
	status.Reasons = nonNilReasons(status.Reasons)
	return nil, ClearUserStateOutput{Status: status}, nil
}
