# Are you busy? — 架构约定

> 这份文档是全项目的共同契约。改动架构前先改这里，再改代码。

## 项目定位

个人注意力网关（Personal Attention Gateway）。

多个 AI Agent（Claude、Codex、Grok Bot、各类自建 Agent……）完成任务后要通知用户，
但它们不知道用户当下忙不忙。
本项目负责：**感知用户在做什么 → 判断可打扰程度 → 择时投递通知 → 在 Agent 之间传递消息**。

Agent 侧只通过 MCP 接入。

## 八条铁律

1. **Server Only Go** —— 单体服务 + SQLite，不引入 Redis / 消息队列 / 任何额外中间件。
2. **MCP Only** —— Agent 侧唯一接入协议。不为任何特定 Agent 平台写专用适配器。
3. **No LLM** —— 本项目自身不运行任何 AI 模型。语义理解、任务决策全部交给 Agent。
4. **Agent Driven** —— 决策权在 Agent。Agent 主动调 `get_user_status` 自己判断现在投还是等会儿投。
   Server 只负责执行和告知客观状态，不替 Agent 做语义判断。
5. **Breakpoint Driven** —— Server 负责寻找适合用户的通知窗口（自然间歇），并按窗口投递。
6. **Windows + Android Only** —— 不做 iOS，不做 macOS。
7. **Reuse First** —— 成熟开源方案优先，不重复实现通用功能。
8. **Best Effort Compatibility** —— 不为第三方平台的能力缺失开发专用补丁。
   支持就用，不支持就退化成普通 MCP 工具调用。

## 目录结构与职责边界

```
are-you-busy/
├── docs/                    架构约定、协议文档
├── server/
│   └── internal/
│       ├── store/           SQLite 持久化（表结构、迁移、CRUD）
│       ├── presence/        状态感知引擎：原始信号 → 统一忙碌状态
│       ├── breakpoint/      breakpoint 检测与通知调度
│       ├── notify/          通知队列、优先级、投递状态机
│       ├── api/             HTTP REST，供客户端上报/拉取
│       ├── mcp/             MCP 接口层，12 个工具 + Mailbox
│       └── webui/           单页观察界面（embed 进二进制）
└── clients/
    ├── windows/             键鼠/前台应用/锁屏采集 + 通知
    └── android/             前台应用/锁屏采集 + 通知
```

**包边界规则**：跨包只能依赖对方已导出的 API，不得直接改其他包的文件。
需要对方新增接口时，在自己的代码里定义 interface 并在注释中写明期望签名。

## 核心数据模型

### 用户状态（UserStatus）

状态输出**不能**只是 `busy: true/false`。必须包含：

| 字段 | 类型 | 含义 |
|---|---|---|
| `state` | string | `deep_focus` / `working` / `idle` / `away` / `meeting` / `sleeping` |
| `interruptibility` | float | 可打扰程度 0.0（完全别打扰）~ 1.0（随时可以） |
| `confidence` | float | 置信度 0.0 ~ 1.0。信号越少、越旧，置信度越低 |
| `validUntil` | RFC3339 | 这个判断的有效期，过期后 Agent 应重新查询 |
| `estimatedFreeAt` | RFC3339 / null | 预计何时恢复可打扰状态，无法估计时为 null |
| `reasons` | string[] | 人类可读的依据，例如「Windows 前台为 IDE」「专注计时器剩余 31 分钟」 |
| `source` | string | `inferred`（由信号推断）/ `explicit`（用户或 Agent 主动设置） |

### 原始信号（RawSignal）

客户端上报的原始观测，Server 不要求客户端做任何判断。

```json
{
  "deviceId": "win-desktop-01",
  "platform": "windows",
  "observedAt": "2026-12-06T12:00:00Z",
  "signals": {
    "screenLocked": false,
    "fullscreen": false,
    "idleSeconds": 3,
    "inputActive": true,
    "foregroundApp": "Code.exe",
    "foregroundCategory": "work",
    "micInUse": false,
    "cameraInUse": false
  }
}
```

`foregroundCategory` 取值：`work` / `communication` / `entertainment` / `other`。
客户端只做粗分类（按进程名映射表），精细判断由 Server 融合。

### 通知（Notification）

| 字段 | 说明 |
|---|---|
| `id` | UUID |
| `sourceAgent` | 提交方 Agent 标识 |
| `title` / `body` | 通知内容 |
| `priority` | `urgent` / `high` / `normal` / `low` |
| `deliveryPolicy` | `immediate`（立即）/ `next_breakpoint`（等自然间歇）/ `batch`（合并摘要） |
| `deliverAfter` | 最早投递时间，可为 null |
| `expiresAt` | 过期时间，过期不再投递 |
| `state` | `queued` / `scheduled` / `delivered` / `read` / `dismissed` / `expired` / `cancelled` |
| `createdAt` / `updatedAt` | UTC |

**优先级语义**（重要）：如果 Agent 正在等用户审批，延迟通知会阻塞它的后续工作，
所以「等待审批」类通知的投递优先级应当高于普通的「任务完成」通知。
`urgent` 专用于这种情况和真实故障，可以打断专注状态。

## 通信协议

### 客户端 ↔ Server（HTTP REST）

| 方法 | 路径 | 用途 |
|---|---|---|
| `POST` | `/api/v1/signals` | 上报原始信号（支持批量） |
| `GET` | `/api/v1/status` | 查询当前融合状态（调试/客户端展示用） |
| `GET` | `/api/v1/notifications/pending?deviceId=` | 拉取待投递通知 |
| `POST` | `/api/v1/notifications/{id}/ack` | 上报投递结果 |

认证：单用户自托管，默认 bearer token（`AGW_TOKEN` 环境变量）。不是多租户系统。

### Agent ↔ Server（MCP）

12 个工具，名字固定：

状态类：`get_user_status`、`set_user_state`、`clear_user_state`
通知类：`send_notification`、`get_notification`、`list_notifications`、`update_notification`、`cancel_notification`
通信类：`list_agents`、`send_message`、`get_inbox`、`ack_message`

**Mailbox 模型**：每个 Agent 有独立身份和 Inbox。用户可以从客户端直接给某个 Agent 发消息，
Agent 之间也能通过 `send_message` 互相转达。Server **不保证** Agent 立即开始执行。

**MCP Events 是条件能力**：目标 Agent 支持就自动触发唤醒；不支持就消息留在 Inbox，
等 Agent 主动 `get_inbox`。绝不为不支持的平台写 webhook 补丁。

## 时间与时区

- 存储一律 UTC，RFC3339 格式（`2026-12-06T12:00:00Z`）。
- 对外输出也用 UTC，由消费方自行本地化。

## 开发环境

- Go 1.27 或更新。
- Server 模块根：`server/`，模块名 `github.com/attention-gateway/server`
- Windows 客户端模块根：`clients/windows/`，模块名 `github.com/attention-gateway/client-windows`
- SQLite 驱动：`modernc.org/sqlite`（纯 Go，避免 cgo）
- MCP SDK：`github.com/modelcontextprotocol/go-sdk`

每个包写完必须 `go build ./...` 通过，并配 `go test ./...` 能跑的单元测试。
