package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// notifyTimeout 限制 MCP Events 唤醒的最长等待时间，避免拖慢 send_message。
const notifyTimeout = 2 * time.Second

// ListAgentsInput 没有参数。
type ListAgentsInput struct{}

// SendMessageInput 是 send_message 的参数。
type SendMessageInput struct {
	ToAgent  string         `json:"toAgent" jsonschema:"Recipient agent id. Use list_agents to discover ids."`
	Subject  string         `json:"subject,omitempty" jsonschema:"Optional short subject, up to 200 characters."`
	Body     string         `json:"body" jsonschema:"Message body. Required, 1-10000 characters. The recipient may read it much later, so make it self-contained."`
	Metadata map[string]any `json:"metadata,omitempty" jsonschema:"Optional JSON object with machine-readable context, echoed back unchanged. Maximum 8 KiB."`
	AgentID  string         `json:"agentId,omitempty" jsonschema:"Sender agent id. Only needed when the transport does not authenticate the agent."`
}

// GetInboxInput 是 get_inbox 的参数。
type GetInboxInput struct {
	AgentID    string `json:"agentId,omitempty" jsonschema:"Whose inbox to read. Defaults to your authenticated or configured agent identity."`
	UnreadOnly *bool  `json:"unreadOnly,omitempty" jsonschema:"When true (default), only unread messages are returned. Set false to include read messages."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum number of messages to return, 1-100. Defaults to 20."`
}

// AckMessageInput 是 ack_message 的参数。
type AckMessageInput struct {
	ID      string `json:"id" jsonschema:"Message id returned by get_inbox."`
	AgentID string `json:"agentId,omitempty" jsonschema:"Recipient agent id. Only needed when the transport does not authenticate the agent."`
}

// listAgents 返回已注册的 Agent。
func (s *Server) listAgents(ctx context.Context, _ *sdkmcp.CallToolRequest, _ ListAgentsInput) (*sdkmcp.CallToolResult, AgentList, error) {
	agents, err := s.backend.ListAgents(ctx)
	if err != nil {
		return nil, AgentList{}, fmt.Errorf("list_agents: %w", err)
	}
	if agents == nil {
		agents = []Agent{}
	}
	return nil, AgentList{Agents: agents, Count: len(agents)}, nil
}

// sendMessage 把消息写入收件人的 Inbox。
func (s *Server) sendMessage(ctx context.Context, req *sdkmcp.CallToolRequest, in SendMessageInput) (*sdkmcp.CallToolResult, Message, error) {
	toAgent, err := validateAgentID("toAgent", in.ToAgent, true)
	if err != nil {
		return nil, Message{}, err
	}
	fromAgent, err := s.resolveAgentID(req, in.AgentID, true)
	if err != nil {
		return nil, Message{}, err
	}
	if fromAgent == toAgent {
		return nil, Message{}, fmt.Errorf("cannot send a message to yourself (%q); pick another agent from list_agents", toAgent)
	}
	if err := validateOptionalText("subject", in.Subject, maxSubjectLen); err != nil {
		return nil, Message{}, err
	}
	if _, err := validateRequiredText("body", in.Body, maxMessageLen); err != nil {
		return nil, Message{}, err
	}
	if err := validateMetadata(in.Metadata); err != nil {
		return nil, Message{}, err
	}

	msg, err := s.backend.SendMessage(ctx, Message{
		FromAgent: fromAgent,
		ToAgent:   toAgent,
		Subject:   strings.TrimSpace(in.Subject),
		Body:      in.Body,
		Metadata:  in.Metadata,
	})
	if err != nil {
		return nil, Message{}, fmt.Errorf("send_message: %w", err)
	}

	// MCP Events 是尽力而为：支持就唤醒，不支持就留在 Inbox。
	// 唤醒失败绝不影响消息已经持久化的事实，也不让工具调用失败。
	if s.cfg.Notifier != nil {
		nctx, cancel := context.WithTimeout(ctx, notifyTimeout)
		err := s.cfg.Notifier.NotifyMessage(nctx, msg)
		cancel()
		if err != nil {
			if errors.Is(err, ErrNotSupported) {
				s.debug("MCP events not supported; message stays in inbox", "agent", msg.ToAgent, "message", msg.ID)
			} else {
				s.warn("MCP events wake-up failed; message stays in inbox",
					"agent", msg.ToAgent, "message", msg.ID, "error", err)
			}
		}
	}
	return nil, msg, nil
}

// getInbox 读取某个 Agent 的收件箱。
func (s *Server) getInbox(ctx context.Context, req *sdkmcp.CallToolRequest, in GetInboxInput) (*sdkmcp.CallToolResult, Inbox, error) {
	agentID, err := s.resolveAgentID(req, in.AgentID, true)
	if err != nil {
		return nil, Inbox{}, err
	}
	unreadOnly := true
	if in.UnreadOnly != nil {
		unreadOnly = *in.UnreadOnly
	}
	limit, err := validateLimit(in.Limit)
	if err != nil {
		return nil, Inbox{}, err
	}

	inbox, err := s.backend.GetInbox(ctx, agentID, unreadOnly, limit)
	if err != nil {
		return nil, Inbox{}, fmt.Errorf("get_inbox: %w", describeBackendError(err,
			fmt.Sprintf("agent %q is not registered; use list_agents to find a valid id", agentID), ""))
	}
	if inbox.AgentID == "" {
		inbox.AgentID = agentID
	}
	if inbox.Messages == nil {
		inbox.Messages = []Message{}
	}
	return nil, inbox, nil
}

// ackMessage 把消息标记为已读。
func (s *Server) ackMessage(ctx context.Context, req *sdkmcp.CallToolRequest, in AckMessageInput) (*sdkmcp.CallToolResult, Message, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, Message{}, fmt.Errorf("id is required")
	}
	agentID, err := s.resolveAgentID(req, in.AgentID, true)
	if err != nil {
		return nil, Message{}, err
	}

	msg, err := s.backend.AckMessage(ctx, in.ID, agentID)
	if err != nil {
		return nil, Message{}, fmt.Errorf("ack_message: %w", describeBackendError(err,
			fmt.Sprintf("message %q not found in %q's inbox; use get_inbox to find a valid id", in.ID, agentID),
			fmt.Sprintf("message %q is not addressed to agent %q", in.ID, agentID)))
	}
	return nil, msg, nil
}

// debug 记录可忽略的能力缺失。
func (s *Server) debug(msg string, args ...any) {
	if s.cfg.Logger != nil {
		s.cfg.Logger.Debug(msg, args...)
	}
}
