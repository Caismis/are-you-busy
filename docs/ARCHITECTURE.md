# Are you busy? — 架构约定

> 这份文档是全项目的共同契约。改动架构前先改这里，再改代码。

## 项目定位

集中式个人注意力网关（Centralized Personal Attention Gateway）。

多个 AI Agent（Claude、Codex、Grok Bot、各类自建 Agent……）完成任务后要通知用户，
但它们不知道用户当下忙不忙。
本项目负责：**感知用户在做什么 → 判断可打扰程度 → 择时投递通知 → 在 Agent 之间传递消息**。

Agent 侧**只通过远程 MCP 接入**。用户状态、通知队列和投递调度全部统一交给服务端：
一个进程、一份 SQLite、一个调度器。

## 十条铁律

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
9. **One Gateway, Two Entrances** —— 一个服务、两类入口。`/api/v1/*` 给设备，
   `/mcp` 给 Agent；两者共用同一份 SQLite 和同一个调度器。
10. **Identity By Credential** —— Agent 身份只由服务端校验过的凭证决定。
    请求参数不能冒充其他 Agent；没有凭证就没有身份。

## 目录结构与职责边界

```
are-you-busy/
├── docs/                    架构约定、协议文档
├── server/
│   ├── cmd/
│   │   ├── agw/             网关入口
│   │   ├── agw-agent/       Agent 凭证签发/撤销（本机运行）
│   │   ├── e2e/             端到端验证
│   │   ├── mcp-audit/       MCP 层深度审计
│   │   └── mcp-revoke-verify/  凭证撤销验收
│   └── internal/
│       ├── store/           SQLite 持久化（表结构、迁移、CRUD、Agent 凭证）
│       ├── presence/        状态感知引擎：原始信号 → 统一忙碌状态
│       ├── breakpoint/      breakpoint 检测与通知调度
│       ├── notify/          通知队列、优先级、投递状态机
│       ├── api/             HTTP REST，供客户端上报/拉取（设备凭证）
│       ├── mcp/             MCP 接口层，12 个工具 + Mailbox
│       ├── mcptransport/    MCP Streamable HTTP 挂载 + 凭证校验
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

MCP 输出 schema 还保留了 output-only 的 `unknown`，作为表达「信号不足」的预留取值；
当前 presence 引擎实际不会发出它，而是退回低置信度的 `idle` 并在 `reasons` 里说明状态未知。
`unknown` 不能作为 `set_user_state` 输入。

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
| `deliveryPolicy` | `immediate`（立即）/ `next_breakpoint`（非 `urgent` 等自然间歇；`low` 有等待兜底，但不打断会议/专注/离开/睡眠）/ `batch`（非 `urgent` 批量延迟投递，不合并内容）。`urgent` 不受后两种等待约束，`deliverAfter` 到期后除睡眠外立即投递 |
| `deliverAfter` | 最早投递时间，可为 null |
| `expiresAt` | 完成投递的截止时间；到期时仍在 `queued/scheduled` 就转 `expired`，`delivered` 状态不会仅因到期而过期 |
| `state` | `queued` / `scheduled` / `delivered` / `read` / `dismissed` / `expired` / `cancelled` |
| `deliveredAt` | 最近一次被设备领取的时间；租约恢复重新入队后保留，作为「确实领取过」的证据 |
| `deliveryConfirmedAt` | 客户端确认收到投递的时间；协议不按 attempt 区分。空表示 server 还没收到确认（可能在租约内，也可能已重试/过期） |
| `createdAt` / `updatedAt` | UTC |

注意：`confirmed` **不是**独立 lifecycle state。确认是与 `delivered/read/dismissed` 正交的回执事实：
`delivered` 只表示 server 已把通知交给某台设备；`deliveryConfirmedAt` 非空才表示至少一台客户端确认收到。
这样建模是因为 `read`/`dismissed` 同样也是确认后的用户态，不能把生命周期硬塞进单一的 `confirmed` 状态。

状态迁移边界与 `server/internal/notify/types.go` 的 `transitions` 保持一致：

| 当前状态 | 允许迁移到 |
|---|---|
| `queued` | `scheduled` / `delivered` / `read` / `dismissed` / `expired` / `cancelled` |
| `scheduled` | `queued` / `delivered` / `read` / `dismissed` / `expired` / `cancelled` |
| `delivered` | `queued`（失败/租约恢复）/ `read` / `dismissed` / `expired`（管理性过期） |
| `read` | `dismissed` |
| `dismissed` / `expired` / `cancelled` | 无正常迁出；`expired` 只有下文「迟到真实回执」这一个例外 |

**优先级语义**（重要）：如果 Agent 正在等用户审批，延迟通知会阻塞它的后续工作，
所以「等待审批」类通知的投递优先级应当高于普通的「任务完成」通知。
`urgent` 专用于这种情况和真实故障，可以打断专注和通话状态，但不能打断睡眠。

## 通信协议

### 客户端 ↔ Server（HTTP REST）

| 方法 | 路径 | 用途 |
|---|---|---|
| `POST` | `/api/v1/signals` | 上报原始信号（支持批量） |
| `GET` | `/api/v1/status` | 查询当前融合状态（调试/客户端展示用） |
| `GET` | `/api/v1/notifications/pending?deviceId=` | 拉取待投递通知（会领取并改变状态） |
| `GET` | `/api/v1/breakpoint` | 只读查看当前投递窗口（不领取通知） |
| `POST` | `/api/v1/notifications/{id}/ack` | 上报投递结果 |

**通知列表的能力边界（有意不补，2026-12-16 决策）**：`GET /api/v1/notifications`
只有 `limit`（上限 500，响应随附 `maxLimit`/`total`/`count`），**没有分页游标/offset**。
超过 500 条时 WebUI 如实提示「最多显示 500 条」但无法查看更早内容。这是能力上限而非
呈现选择：500 条未处理通知意味着用户长期未看或系统异常，不是常态；补游标涉及 store
SQL、契约与客户端状态管理，是独立特性。若未来真实场景频繁触顶，再单独立项评估。

`GET /api/v1/status` 的响应在原有 `UserStatus` 字段外，附带可选的 `deviceContributions` 数组，
用来解释每台设备在**信号推断层**的真实作用。字段固定为：
`deviceId / observedAt / weight / inferredState / contributionReason`。
`weight` 是 presence 引擎实际使用的新鲜度权重（0~1），不是归一化百分比；presence 不是多设备投票平均，
而是按主设备、会议覆盖、专注覆盖和睡眠兜底等规则选择证据。`inferredState` 只在信号有效时存在；
过期/解析失败的信号没有可推断状态，因此该 optional 字段省略，`weight=0` 且 reason 明确给出排除原因。
`contributionReason` 是机器可读枚举：
`primary_state`、`meeting_override`、`focus_override`、`sleeping_fallback`、`absence_evidence`、
`supporting_signal`、`stale_signal`、`invalid_signal`。如果最终 `source=explicit`，这些字段仍描述实时信号
原本的推断贡献，最终结论则被主动状态或专注计时器覆盖。该字段是向后兼容的 additive 字段；
新 server 即使没有可用信号也会返回空数组，以便与「旧 server 不支持该字段」区分。旧客户端可以直接忽略它。
MCP `get_user_status` 不暴露它，因为 Agent 做投递决策只需要融合后的状态，不需要操作员级的逐设备诊断。

`GET /api/v1/status`、`GET /api/v1/breakpoint` 和 MCP `get_user_status` 这类观察接口必须保持纯只读：
不能因为被 WebUI、客户端或 Agent 查询就写通知状态或 presence 历史快照；快照只允许由后台调度或真实状态变更路径写入。

`pending` 领取会先原子写入 `delivered`/`attempts`，客户端展示后再 ACK 确认。若领取后两分钟没有任何 ACK，
后台调度器会把它当作「领取后丢失」重新入队；attempts 用尽才进入 `expired`，避免崩溃或重启造成静默丢失。
领取条数有租约感知封顶：客户端在 `pending` 请求里上报逐条展示间隔（`displayDwellSeconds`）时，
server 把本轮领取封进租约安全窗口（租约的 3/4）能覆盖的条数，未上报的客户端不受限。
注意 attempts 只在领取时 +1：恢复本身不加，所以单个故障循环（断网 → 回收 → 重领）的成本恰好是 1 次。

通知内容的**传输**是无损的（server 存全文、协议传全文），但 Windows **展示层**有损：
托盘 toast 的正文/标题按系统硬缓冲（255/63 个 UTF-16 码元）截断并补省略号，
且 toast 视觉只显示约 4 行——完整正文只能在 WebUI 查看。Android 的 BigTextStyle 不受此限。
只有这条通知至少被领取过一次，迟到的 `delivered`/`read`/`dismissed` ACK 才可能代表用户真实看过；
它们可以覆盖领取后的管理性 `expired`。从未被领取过的通知不接受这些回执，避免客户端伪造投递证据。
`cancelled` 和 `dismissed` 是严格终态；`expired` 在正常迁移里也是终态，唯一例外就是上一句所说的
「已领取后产生的管理性 expired 可被迟到真实回执覆盖」。ACK 里的 `failed` 不是 lifecycle state，
它只是投递失败结果：server 据此退回 `queued` 重试，attempts 用尽后进入 `expired`。

认证：`AGW_TOKEN` bearer token（设备凭证）。不是多租户系统。

REST 错误信封保持 `{"error":{"code","message"}}`。存储层故障额外使用稳定机器码
`storage_unavailable`（HTTP 503）；客户端按这个机器码做本地化「数据库不可用」指引，
不展示原始 SQLite 错误。三端共用的网络/HTTP 错误语义见 [ERROR_COPY.md](ERROR_COPY.md)。

### Agent ↔ Server（MCP over Streamable HTTP）

Agent 的**唯一**入口是 `/mcp`。不提供 stdio：Agent 在另一台机器上用 stdio 接入时，
本地进程会打开自己的数据库和调度器，看不到设备上报的同一份状态。

12 个工具，名字固定：

状态类：`get_user_status`、`set_user_state`、`clear_user_state`
通知类：`send_notification`、`get_notification`、`list_notifications`、`update_notification`、`cancel_notification`
通信类：`list_agents`、`send_message`、`get_inbox`、`ack_message`

**身份**：每个 Agent 一条独立凭证，服务端把它绑定到一个 `agent_id`，与设备凭证完全分开。
身份只来自传输层校验过的凭证；工具参数里的 `agentId` 与凭证不一致时报错，
`get_inbox` / `ack_message` 的 schema 里没有 `agentId` —— 物理上无法读别人的收件箱。

**撤销**：每个 HTTP 请求都重新检查凭证的撤销状态。撤销成功后旧凭证的下一次请求就是 401，
不依赖会话状态、不需要重启客户端或网关。撤销凭证不等于取消提醒：已持久化受理的通知
继续投递，设备回执照常记录。

**已受理 ≠ 已送达**：`send_notification` 在通知持久化后才返回。Agent 下线不影响后续投递。

**当前生产网关不做主动唤醒**：传输层使用无状态 Streamable HTTP，不接入 `Notifier`；
Agent 消息留在 Inbox 等它主动 `get_inbox`。

**MCP Events 只保留为可选扩展点**：MCP 接口层允许未来实现 `Notifier` 做尽力而为唤醒；
未接入、目标不支持或唤醒失败时，消息都留在 Inbox。绝不为不支持的平台写 webhook 补丁。

**边界**：当前版本以私网自托管为边界，不承诺公网接入或仅支持 OAuth 的宿主。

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
