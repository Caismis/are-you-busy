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
//  4. 认证交给 MCP 授权层：本包不发明认证协议。若 token 的 Extra 中带
//     agent_id / agentId，就作为调用方身份；否则可用参数 agentId 或
//     Config.DefaultAgentID 覆盖本地/stdio 场景。
//
// # 依赖边界
//
// 本包只依赖 Backend 接口，不直接引用 store / presence / breakpoint / notify
// 的具体类型。后端落地后写一个薄适配器实现 Backend 即可；接口注释里写明了
// 每个方法期望的语义和错误约定。
//
// # 使用方式
//
//	backend, err := mcp.NewServiceBackend(store, presence, notify) // 生产适配器
//	srv, err := mcp.New(backend, mcp.Config{DefaultAgentID: "dsbot"})
//	if err != nil { ... }
//	defer ... // 按需关闭 backend
//	if err := srv.RunStdio(ctx); err != nil { ... }
//
// 远程部署时用 srv.SDK() 交给 streamable HTTP 传输，并在传输层用官方
// MCP 授权中间件校验 bearer token。
package mcp
