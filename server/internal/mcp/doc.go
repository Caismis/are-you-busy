// Package mcp 是 attention-gateway 的 MCP 接口层：Agent 侧唯一接入协议。
//
// 它向 Agent 暴露 12 个固定名字的工具：
//
//	状态类：get_user_status、set_user_state、clear_user_state
//	通知类：send_notification、get_notification、list_notifications、
//	        update_notification、cancel_notification
//	通信类：list_agents、send_message、get_inbox、ack_message
//
// # 设计原则
//
//  1. MCP Only：不绑定任何 Agent 平台，不为特定平台写适配器。
//  2. 决策权在 Agent：get_user_status 只返回客观状态（state / interruptibility /
//     confidence / validUntil / estimatedFreeAt / reasons / source），由 Agent
//     自己决定现在投递还是等待；Server 不跑 LLM、不做语义判断。
//  3. MCP Events 是条件能力：send_message 之后可以经可选 Notifier 唤醒目标 Agent；
//     不支持时消息留在 Inbox，等 Agent 主动 get_inbox。唤醒失败不影响发送成功。
//  4. 身份只能来自凭证：传输层用 Agent 凭证（store/agent_credentials）校验
//     bearer token，并把绑定的 agent_id 写进 auth.TokenInfo.Extra。本包只认这里
//     的身份：没有凭证一律拒绝（ErrUnauthorized），没有任何默认身份兜底；
//     工具参数 agentId 只用于一致性检查，跟凭证不一致就报错。
//     get_inbox / ack_message 干脆没有 agentId 参数，永远只能操作自己的数据。
//
// # 依赖边界
//
// 本包只依赖 Backend 接口，不直接引用 store / presence / breakpoint / notify
// 的具体类型。生产实现是 NewServiceBackend 返回的薄适配器；接口注释里写明了
// 每个方法期望的语义和错误约定。
//
// # 使用方式
//
//	backend, err := mcp.NewServiceBackend(store, presence, notify) // 生产适配器
//	srv, err := mcp.New(backend, mcp.Config{Logger: logger})
//	if err != nil { ... }
//	defer ... // 按需关闭 backend
//
// 生产部署只有一种方式：把 srv.SDK() 交给 internal/mcptransport，由它挂到
// /mcp 上并用 Agent 凭证校验 bearer token，把 agent_id 放进 TokenInfo.Extra。
// 本包不再提供 stdio 传输。
//
// 身份只来自凭证：没有凭证就没有身份，通信类工具会返回 ErrUnauthorized。
// 工具参数里的 agentId 不能用来冒充其他 Agent。
package mcp
