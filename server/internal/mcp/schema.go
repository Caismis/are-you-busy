package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// schemaTypes 为领域里的具名类型提供枚举 / 格式约束。
//
// 没有这些约束时，推断出来的 schema 只会说 "type": "string"，
// Agent 无法仅凭工具描述知道合法取值。有了它们，SDK 会在进入 handler 之前
// 就拒绝非法参数，错误信息也会包含合法枚举。
func schemaTypes() map[reflect.Type]*jsonschema.Schema {
	return map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[UserState](): {
			Type: "string",
			Enum: userStateValues,
		},
		reflect.TypeFor[StatusSource](): {
			Type: "string",
			Enum: statusSourceValues,
		},
		reflect.TypeFor[Priority](): {
			Type: "string",
			Enum: priorityValues,
		},
		reflect.TypeFor[DeliveryPolicy](): {
			Type: "string",
			Enum: deliveryPolicyValues,
		},
		reflect.TypeFor[NotificationState](): {
			Type: "string",
			Enum: notificationStateValues,
		},
		reflect.TypeFor[MessageState](): {
			Type: "string",
			Enum: messageStateValues,
		},
		reflect.TypeFor[time.Time](): {
			Type:   "string",
			Format: "date-time",
		},
	}
}

// mustSchema 由 Go 类型推断 JSON Schema。失败说明代码里的类型不可推断，属于编程错误。
func mustSchema[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](&jsonschema.ForOptions{TypeSchemas: schemaTypes()})
	if err != nil {
		panic(fmt.Sprintf("mcp: infer schema for %T: %v", *new(T), err))
	}
	return s
}

// prop 返回对象 schema 的某个属性，不存在时 panic（说明 schema 与类型不同步）。
func prop(s *jsonschema.Schema, name string) *jsonschema.Schema {
	p, ok := s.Properties[name]
	if !ok {
		panic(fmt.Sprintf("mcp: schema has no property %q", name))
	}
	return p
}

// withDefault 给属性写入 JSON Schema default。
// SDK 在调用 handler 前会把 default 填进参数里，所以省略该字段等价于传入默认值。
func withDefault(s *jsonschema.Schema, v any) *jsonschema.Schema {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("mcp: marshal schema default %v: %v", v, err))
	}
	s.Default = b
	return s
}

// withRange 给数值属性加上下界。
func withRange(s *jsonschema.Schema, min, max float64) *jsonschema.Schema {
	s.Minimum = jsonschema.Ptr(min)
	s.Maximum = jsonschema.Ptr(max)
	return s
}

// withLength 给字符串属性加上长度范围。
func withLength(s *jsonschema.Schema, min, max int) *jsonschema.Schema {
	if min > 0 {
		s.MinLength = jsonschema.Ptr(min)
	}
	if max > 0 {
		s.MaxLength = jsonschema.Ptr(max)
	}
	return s
}

// withLimit 给 limit 字段加上统一的范围和默认值。
func withLimit(s *jsonschema.Schema) *jsonschema.Schema {
	withRange(s, 1, maxPageLimit)
	return withDefault(s, defaultPageLimit)
}

// withAgentIDPattern 给 agentId 字段加上格式约束。
func withAgentIDPattern(s *jsonschema.Schema) *jsonschema.Schema {
	s.Pattern = agentIDPattern.String()
	return s
}

// ---------------------------------------------------------------------------
// 输入 schema
// ---------------------------------------------------------------------------

func getUserStatusInputSchema() *jsonschema.Schema {
	return mustSchema[GetUserStatusInput]()
}

func setUserStateInputSchema() *jsonschema.Schema {
	s := mustSchema[SetUserStateInput]()
	prop(s, "state").Enum = settableUserStateValues
	withRange(prop(s, "interruptibility"), 0, 1)
	withLength(prop(s, "note"), 0, maxNoteLen)
	withAgentIDPattern(prop(s, "agentId"))
	return s
}

func clearUserStateInputSchema() *jsonschema.Schema {
	s := mustSchema[ClearUserStateInput]()
	withAgentIDPattern(prop(s, "agentId"))
	return s
}

func sendNotificationInputSchema() *jsonschema.Schema {
	s := mustSchema[SendNotificationInput]()
	withLength(prop(s, "title"), 1, maxTitleLen)
	withLength(prop(s, "body"), 0, maxBodyLen)
	withLength(prop(s, "category"), 0, maxCategoryLen)
	withLength(prop(s, "targetDevice"), 0, maxDeviceLen)
	withDefault(prop(s, "priority"), PriorityNormal)
	withDefault(prop(s, "deliveryPolicy"), DeliveryNextBreakpoint)
	withAgentIDPattern(prop(s, "agentId"))
	return s
}

func getNotificationInputSchema() *jsonschema.Schema {
	s := mustSchema[GetNotificationInput]()
	withLength(prop(s, "id"), 1, maxIDLen)
	return s
}

func listNotificationsInputSchema() *jsonschema.Schema {
	s := mustSchema[ListNotificationsInput]()
	withAgentIDPattern(prop(s, "sourceAgent"))
	withLimit(prop(s, "limit"))
	return s
}

func updateNotificationInputSchema() *jsonschema.Schema {
	s := mustSchema[UpdateNotificationInput]()
	withLength(prop(s, "id"), 1, maxIDLen)
	withLength(prop(s, "title"), 1, maxTitleLen)
	withLength(prop(s, "body"), 0, maxBodyLen)
	return s
}

func cancelNotificationInputSchema() *jsonschema.Schema {
	s := mustSchema[CancelNotificationInput]()
	withLength(prop(s, "id"), 1, maxIDLen)
	withLength(prop(s, "reason"), 0, maxNoteLen)
	return s
}

func listAgentsInputSchema() *jsonschema.Schema {
	return mustSchema[ListAgentsInput]()
}

func sendMessageInputSchema() *jsonschema.Schema {
	s := mustSchema[SendMessageInput]()
	withAgentIDPattern(prop(s, "toAgent"))
	withLength(prop(s, "subject"), 0, maxSubjectLen)
	withLength(prop(s, "body"), 1, maxMessageLen)
	withAgentIDPattern(prop(s, "agentId"))
	return s
}

// getInboxInputSchema 刻意不含 agentId：收件箱固定是凭证绑定的 Agent 自己的，
// schema 里不暴露任何「读谁的」入口（additionalProperties=false 会拒绝多余参数）。
func getInboxInputSchema() *jsonschema.Schema {
	s := mustSchema[GetInboxInput]()
	withDefault(prop(s, "unreadOnly"), true)
	withLimit(prop(s, "limit"))
	return s
}

// ackMessageInputSchema 同样不含 agentId：只能 ack 发给自己的消息。
func ackMessageInputSchema() *jsonschema.Schema {
	s := mustSchema[AckMessageInput]()
	withLength(prop(s, "id"), 1, maxIDLen)
	return s
}

// ---------------------------------------------------------------------------
// 输出 schema
// ---------------------------------------------------------------------------

func userStatusOutputSchema() *jsonschema.Schema {
	s := mustSchema[UserStatus]()
	withRange(prop(s, "interruptibility"), 0, 1)
	withRange(prop(s, "confidence"), 0, 1)
	return s
}

func notificationOutputSchema() *jsonschema.Schema {
	return mustSchema[Notification]()
}

func notificationListOutputSchema() *jsonschema.Schema {
	return mustSchema[NotificationList]()
}

func agentListOutputSchema() *jsonschema.Schema {
	return mustSchema[AgentList]()
}

func messageOutputSchema() *jsonschema.Schema {
	return mustSchema[Message]()
}

func inboxOutputSchema() *jsonschema.Schema {
	return mustSchema[Inbox]()
}

func clearUserStateOutputSchema() *jsonschema.Schema {
	return mustSchema[ClearUserStateOutput]()
}

// toolAnnotations 构造工具提示。所有参数都显式给出，避免 SDK 默认值造成歧义。
func toolAnnotations(title string, readOnly, destructive, idempotent, openWorld bool) *sdkmcp.ToolAnnotations {
	return &sdkmcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    readOnly,
		DestructiveHint: jsonschema.Ptr(destructive),
		IdempotentHint:  idempotent,
		OpenWorldHint:   jsonschema.Ptr(openWorld),
	}
}
