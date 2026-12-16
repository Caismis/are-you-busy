// Package api 是对客户端和内部 Agent 暴露的 HTTP REST 层。
//
// 认证：单用户自托管，所有 /api/v1/* 请求必须带 Authorization: Bearer <AGW_TOKEN>。
// 健康检查 /healthz 不需要认证。时间一律 UTC / RFC3339。
//
// # 对外契约端点（ARCHITECTURE.md）
//
//	POST /api/v1/signals                    上报原始信号（单个对象或数组，支持批量）
//	GET  /api/v1/status                     查询当前融合状态（只读；不写历史快照；可选 deviceContributions 解释逐设备贡献）
//	GET  /api/v1/notifications/pending      拉取待投递通知（?deviceId=&limit=）
//	POST /api/v1/notifications/{id}/ack     上报投递结果（state=delivered/read/dismissed/failed，必填）
//
// pending 领取会先写 delivered/attempts；客户端 ACK 才写 delivery_confirmed_at。两分钟无 ACK 会重新入队。
// ACK 的 state 是投递结果输入；failed 不是 lifecycle state，只会触发 queued 重试或 expired。
//
// # 内部端点（供 WebUI / 调试使用）
//
//	POST   /api/v1/notifications             创建通知
//	GET    /api/v1/notifications             查询通知列表（响应含 count=本页条数与 total=同筛选全量条数）
//	GET    /api/v1/notifications/{id}        查询单条通知
//	PATCH  /api/v1/notifications/{id}        修改待投递通知
//	POST   /api/v1/notifications/{id}/cancel 取消通知
//	DELETE /api/v1/notifications/{id}        取消通知（别名）
//	POST   /api/v1/state                     主动设置用户状态
//	GET    /api/v1/state                     查询当前主动状态
//	DELETE /api/v1/state                     清除主动状态
//	POST   /api/v1/focus                     开始专注计时器
//	GET    /api/v1/focus                     查询专注计时器
//	DELETE /api/v1/focus/{id}                取消专注计时器
//	DELETE /api/v1/focus                     取消当前专注计时器
//	GET    /api/v1/agents                    列出 Agent
//	GET    /api/v1/agents/{id}               查询单个 Agent
//	PUT    /api/v1/agents/{id}               注册/更新 Agent
//	POST   /api/v1/messages                  发送 Mailbox 消息
//	GET    /api/v1/messages                  查询收件箱（?agentId=&unread=true）
//	POST   /api/v1/messages/{id}/ack         标记消息已读
//	GET    /api/v1/breakpoint                查询当前投递窗口（纯只读：不领取通知，也不写状态快照）
//	GET    /api/v1/devices                   列出设备
//
// # 错误格式
//
//	{"error": {"code": "invalid_argument", "message": "..."}}
//
// SQLite/存储层故障使用 HTTP 503 + code=storage_unavailable；客户端据此显示本地化运维指引，
// 原始 SQLite 错误只写 server 日志。
//
// # 导出的类型与函数
//
//	const Version = "0.1.0"
//	const MaxBodyBytes int64 = 2 << 20
//	type Deps struct { Store *store.Store; Presence *presence.Service; Notify *notify.Service;
//	                   Scheduler *breakpoint.Scheduler; Token string; Logger *slog.Logger }
//	type Server struct{ ... }
//	func New(d Deps) (*Server, error)
//	func (s *Server) Handler() http.Handler
//	func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request)
package api
