<h1 align="center">Are you busy?</h1>

<p align="center"><em>一个让 AI Agent 学会「等一下」的注意力网关</em></p>

<p align="center">
  <a href="#我是用户">我是用户</a> ·
  <a href="#我是-agent-开发者">Agent 开发者</a> ·
  <a href="#我要自托管">自托管</a> ·
  <a href="#english">English</a>
</p>

## 30 秒看懂

Agent 完成任务就发通知，不管你在写代码、开会还是睡觉。**Are you busy?** 在 Agent 和你的设备之间放一个注意力网关：设备只上报客观信号，网关融合出「现在可不可打扰」，通知在自然间歇投递。

```text
Windows / Android ──原始信号──▶ Attention Gateway ──融合状态──▶ Agent (MCP)
       ▲                              │
       └────breakpoint 择时投递───────┤
                                      └────▶ WebUI 观察/测试
```

最快把 server 跑起来（已 clone 本仓库、装了 Go）：

```bash
cd server && AGW_TOKEN=dev-token AGW_ADDR=127.0.0.1:8787 AGW_TZ=Asia/Shanghai go run ./cmd/agw
```

打开 <http://127.0.0.1:8787/ui/>，输入 `dev-token`。要一条命令证明三端真的能跑通，用 [`scripts/e2e-first-run.sh`](scripts/e2e-first-run.sh)。

<p align="center">
  <img src="docs/images/overview-zh.png" alt="WebUI 截图" width="820">
</p>

---

## 按你的角色读

| 你是谁 | 直接读这里 |
|---|---|
| 我想装上并收到第一条通知 | [我是用户](#我是用户) |
| 我在写 Agent，要接 MCP | [我是 Agent 开发者](#我是-agent-开发者) |
| 我要长期部署/运维 | [我要自托管](#我要自托管) |
| 我要理解设计或贡献代码 | [工作原理](#工作原理) 与 [附录](#附录) |

## 我是用户

### 1. 准备两个概念

- **网关地址**：客户端能访问到 server 的地址，例如 `http://192.168.1.10:8787`。Android emulator 访问宿主机用 `http://10.0.2.2:8787`。
- **设备凭证 `AGW_TOKEN`**：Windows / Android / WebUI 共用的设备侧 bearer token。它和 Agent MCP 凭证是两套东西，不能混用。

### 2. 启动或连接网关

本机试用：

```bash
cd server
export AGW_TOKEN=$(openssl rand -hex 16)
export AGW_TZ=Asia/Shanghai   # 必须设；睡眠时段按本地时区判断
go run ./cmd/agw
```

长期运行用 Docker Compose，见 [我要自托管](#我要自托管)。

### 3. 装一个客户端

**Windows**

1. 下载 CI artifact / release zip，或按 [clients/windows/README.md](clients/windows/README.md) 构建 `agw-agent.exe`。
2. 运行 `agw-agent.exe -show-settings`。
3. 在「连接」里填网关地址、`AGW_TOKEN`、设备标识，点「测试连接」再「保存」。

**Android**

1. 下载 CI 的 `android-selfuse-apk` artifact，或构建自用分发包：

   ```bash
   ./scripts/build-android-release.sh artifacts/android-selfuse
   ```

2. 安装 APK 后打开应用，在「连接」里填网关地址和 `AGW_TOKEN`，点「测试连接」并保存。
3. 打开「采集活动」，按提示授予通知权限；长期使用再处理使用情况访问、电池优化和厂商白名单。

> 这个 APK 使用仓库内**公开的固定 debug 签名**：不同机器构建的包可以互相覆盖安装，但它不是发布签名，不能证明来源可信。真正上架必须使用私有 release key。细节见 [clients/android/README.md](clients/android/README.md#自用分发-apk-与签名)。

### 4. 收到第一条通知

1. 打开 `http://<服务器IP>:8787/ui/` 并输入同一个 `AGW_TOKEN`。
2. 在「发起测试通知」里把投递策略选成 `immediate` 并提交。第一次验证不要用默认 `next_breakpoint`，否则可能要等自然间歇。
3. 客户端下一轮拉取后弹出系统通知；WebUI 队列能看到它从 `queued` 进入 `delivered`，点击/划掉后进入 `read`/`dismissed`。

如果没收到：先看客户端「测试连接」，再看 Android 保活四项。Android 为省电亮屏最多每 60 秒拉一次、锁屏/熄屏最多每 5 分钟拉一次，不是 push。

## 我是 Agent 开发者

### 1. 接入只需要理解三件事

- `/mcp` 是 Agent 唯一入口，使用 MCP Streamable HTTP。
- `agent_id` 是服务端绑定权限、收件箱和通知来源的身份。
- Agent token 是这条身份的一次性明文凭证；只能调 `/mcp`，不能调设备 API。

### 2. 签发凭证并配置 MCP 客户端

在网关本机：

```bash
cd server
go build -o agw-agent ./cmd/agw-agent
./agw-agent issue my-agent --name "My Agent"
```

明文 token 只打印一次，服务端只存 hash。配置示例：

```json
{
  "mcpServers": {
    "are-you-busy": {
      "type": "http",
      "url": "http://<网关地址>:8787/mcp",
      "headers": {
        "Authorization": "Bearer <刚签发的 token>"
      }
    }
  }
}
```

凭证管理：

```bash
./agw-agent list
./agw-agent revoke my-agent   # 下一次请求立即 401，无需重启
```

完整接入验收：

```bash
# 回到仓库根目录
bash scripts/mcp-agent-onboarding.sh
```

### 3. 12 个 MCP 工具

**状态**：`get_user_status` · `set_user_state` · `clear_user_state`

**通知**：`send_notification` · `get_notification` · `list_notifications` · `update_notification` · `cancel_notification`

**Mailbox**：`list_agents` · `send_message` · `get_inbox` · `ack_message`

提醒类通知用 `send_notification` 的 `deliverAfter` / `expiresAt` 表达时间与有效期；`set_user_state` 只用于显式覆盖当前用户状态，不是提醒计时器。

### 4. Agent 决定要不要打扰，server 决定什么时候投

server 只报客观状态，不判断「这条通知重不重要」；语义判断需要 LLM，而 server 里一个模型都不跑。所有通知先受 `deliverAfter` / `expiresAt` 约束，再按策略门控：

| 策略 | 行为 |
|---|---|
| `immediate` | 尽快投。`urgent` 只有睡眠会硬拦；`high/normal` 除开会/睡眠外不等 breakpoint；`low` 仍要求窗口质量 ≥0.35 |
| `next_breakpoint` | 默认。非 `urgent` 等自然间歇；`low` 等满 30 分钟也兜底，但兜底不打断会议/专注/离开/睡眠 |
| `batch` | 非 `urgent` 攒到批量窗口一起投（不合并内容）。窗口质量 ≥0.75 或等满 30 分钟兜底；兜底不打断会议/专注/离开/睡眠 |

`urgent` 不受 `next_breakpoint` / `batch` 等待约束：能打断专注和通话，不能打断睡眠；专留给「等你审批」和真实故障。

## 我要自托管

### 部署

生产/长期运行建议用容器：仓库根目录 `docker-compose.yml` 会构建 server、挂载 SQLite 数据卷、配置健康检查和日志轮转。细节见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。

```bash
AGW_TOKEN=<强随机 token> AGW_TZ=Asia/Shanghai docker compose up -d --build
```

> **`AGW_TZ` 一定要设。** 睡眠时段默认 23:00–07:00，按本地时区判断；服务器常是 UTC，不设会把北京时间上午误判成凌晨睡眠。server 未设置时启动会警告。

### 一个服务，两类入口

| 入口 | 用途 | 认证 |
|---|---|---|
| `/api/v1/*` | Windows / Android 上报信号、收通知 | `AGW_TOKEN`（设备凭证） |
| `/mcp` | Agent 唯一入口，MCP Streamable HTTP | Agent 独立凭证 |
| `/ui/` | 观察界面 | 免认证；页面 API 调用自带设备 token |

两类入口共用一份 SQLite 和一个调度器。Agent 在另一台机器上接入时，看到的是 Windows / Android 上报的同一份状态。

### 运维边界

- 身份只由凭证决定；Agent 不能靠请求参数冒充别人。
- 撤销立即生效，因为每个 HTTP 请求都重新检查凭证撤销状态。
- 撤销凭证不等于取消已受理提醒；已持久化通知继续按 breakpoint 投递。
- 当前生产网关只提供无状态 Streamable HTTP；消息留在 Inbox 等 Agent 主动读取。

## 工作原理

客户端只上报原始信号：键鼠/触摸是否活动、前台应用、锁屏、麦克风/摄像头、媒体、网络等。**客户端不做状态判断。**

server 融合多设备信号，交给 Agent 的状态长这样：

```json
{
  "state": "deep_focus",
  "interruptibility": 0.08,
  "confidence": 0.79,
  "validUntil": "2026-12-07T02:30:33Z",
  "estimatedFreeAt": "2026-12-07T02:30:33Z",
  "reasons": ["Windows 前台全屏运行 Code.exe"]
}
```

Breakpoint 不是勿扰模式。server 找自然间歇：解锁手机、切换应用、键鼠空闲一阵（默认 90 秒）、专注计时器结束。通知在队列里等，你停下来时一批送达。

多端「连接健康」「presence 参与判断」「本地采集运行」是三个不同概念；统一口径见 [docs/CROSS_CLIENT_SEMANTICS.md](docs/CROSS_CLIENT_SEMANTICS.md)。presence contribution 的唯一权威来源是 `GET /api/v1/status` 的 `deviceContributions`：有本机条目且 `weight > 0` 才算参与；字段缺失表示旧 server，参与度未知。

## 附录

### 项目结构

```text
server/          Go 单体服务（SQLite，无其他中间件）
  internal/
    presence/      状态感知引擎：原始信号 → 统一状态
    breakpoint/    breakpoint 检测与调度
    notify/        通知队列与投递状态机
    mcp/           12 个 MCP 工具
    mcptransport/  MCP Streamable HTTP 挂载与凭证校验
    api/           HTTP REST
    webui/         单页观察界面（embed）
clients/
  windows/       键鼠/前台应用/锁屏采集 + 托盘通知
  android/       前台应用/锁屏采集 + 保活
docs/            架构约定、部署、语义口径、健康度总检与发布清单
```

架构铁律见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。通知模型是 7 个 lifecycle states 加正交 `deliveryConfirmedAt`；`confirmed` / `failed` 都不是独立状态。三端错误文案对照见 [docs/ERROR_COPY.md](docs/ERROR_COPY.md)；连接健康、presence 参与判断和信号新鲜度口径见 [docs/CROSS_CLIENT_SEMANTICS.md](docs/CROSS_CLIENT_SEMANTICS.md)。项目剩余风险见 [docs/PROJECT_HEALTH.md](docs/PROJECT_HEALTH.md)，发版操作手册见 [docs/RELEASE_CHECKLIST.md](docs/RELEASE_CHECKLIST.md)。

### 一条命令的最终验收

```bash
bash scripts/e2e-first-run.sh
```

它创建全新 artifact 目录、SQLite 数据库和随机凭证，构建真实 server / Windows agent / Android APK / MCP helper，启动或连接 Android emulator，再逐项验证：server 启动、Agent 凭证签发、双端信号、定向通知确认、显式状态在 REST/MCP/WebUI 一致、撤销凭证后下一次请求 401。Windows 主机会运行真实 `agw-agent`；Linux/macOS 宿主按任务约定运行 `scripts/e2e_windows_simulator.py` 的 Windows 线协议模拟器，同时仍会交叉编译 Windows agent 作为构建断言。每步输出 PASS/FAIL，产物保存在 `artifacts/e2e-first-run/run-*`。

要求：Go、JDK 17、Android SDK 和可用 emulator/AVD、Node、Chrome/Chromium。脚本只接受 emulator，会重装 debug APK 并清理该测试应用数据；不要对真机跑。

### 分项验证

```bash
# server 全链路：mcp-audit 53 项、mcp-revoke-verify 9 项、e2e
bash scripts/verify-server.sh

# Agent 从零接入验收
bash scripts/mcp-agent-onboarding.sh

# 跨端契约一致性（写验证代码前先读 CONTRIBUTING.md 的负对照纪律）
node scripts/check-contract.js

# 验证基础设施自身的负对照（契约检查器变异自测 + 空断言静态扫描，方法见 docs/NEGATIVE_CONTROL.md）
node scripts/check-contract-selftest.js
node scripts/assertion-audit.js
node scripts/assertion-audit.js --self-test

# CI 覆盖核对：CI 里该跑的检查一项不少、引用的脚本都存在（自带变异自测）
python3 scripts/ci_coverage_check.py
python3 scripts/ci_coverage_check.py --self-test

# Android artifact、覆盖安装、可靠性、可访问性
./scripts/build-android-release.sh artifacts/android-selfuse
./scripts/test-android-selfuse-overwrite.sh artifacts/android-selfuse-overwrite
./scripts/android-reliability.sh
./scripts/android-accessibility-audit.sh
```

Windows 真机验收在 PowerShell 里跑：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows-lease-e2e.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-crash-recovery.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-accessibility-audit.ps1

# 构建 Windows 可分发 zip（amd64 + arm64 + README/INSTALL + install/uninstall）
powershell -ExecutionPolicy Bypass -File scripts\build-windows-release.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-release-smoke.ps1
powershell -ExecutionPolicy Bypass -File scripts\time-e2e.ps1
```

| 部分 | 当前验证摘要 |
|---|---|
| Server | 单测（含 `-race`、状态机随机不变量、真实 HTTP API 状态机端到端）+ `verify-server.sh` |
| Windows | 9 个包单测（含 `-race`）+ Windows Server 2022 真机设置窗/托盘/配置热更新/退出清理 + 租约、崩溃恢复、UIA、zip smoke |
| Android | JVM 单测（除显式 fixture-dependent SKIP 外全绿）+ API 34 emulator UI/保活/通知 + 可靠性负例、可访问性、固定签名覆盖安装 |
| WebUI | `check-webui.js` + server API 只读契约测试 + 真实浏览器 cross-device probe |
| 跨端 | `check-contract.js` 21 项 + `e2e-first-run.sh` / `e2e-cross-device.sh` |

CI 每次 push 和 PR 跑单测、lint、构建、server 全链路验证、跨端契约和 deployment smoke，并上传 Windows/Android 可分发 artifact。性能 benchmark 只在热路径 PR、手动或每周任务运行。

### 设计取舍

- **不在客户端做判断**：手机上「打开微信」可能是工作也可能是闲聊；融合判断统一在 server，换算法不用升级客户端。
- **不跑 LLM**：server 只处理客观状态和择时，语义判断留给 Agent。
- **不为平台写补丁**：MCP Events 只是可选扩展点；未接入或目标不支持时，消息留在 Inbox 等 Agent 主动读。

### 已知缺口

- **「合并摘要」未实现。** `batch` 只做批量延迟投递，不合并内容；合并成一句人话是语义活儿，按 No LLM 原则留给 Agent。
- **Android 国产 ROM 保活仍需真机验收。** stock API 34 emulator 已覆盖前台服务、电池豁免、JobScheduler、覆盖安装、进程恢复和真实 reboot；厂商白名单只能按 [KEEP_ALIVE.md](clients/android/docs/KEEP_ALIVE.md) 第 3 节上机验收。
- **Windows 麦克风/摄像头检测只覆盖走系统隐私授权层的应用**，只能当「是否在开会」的辅助信号。
- **MCP 层仍有两个小限制**：`list_notifications` 的候选窗口外匹配可能被截断；`cancel_notification` 的 `reason` 接受但不持久化。单用户自托管够用；`get_inbox` 的 unreadCount 是完整总数。
- **WebUI 还不是完整管理台。** 已有测试通知、专注、取消操作，筛选覆盖全部七种通知状态（含 `dismissed`），列表展示投递/已读时间、尝试次数和最后错误。仍缺批量操作和分页，列表默认只取最近 50 条。
- **Windows 客户端仍是 console subsystem**，双击运行会带黑色控制台窗口；改成 `windowsgui` 会丢命令行输出和日志排查能力。

### 开发

```bash
cd server
go test ./...
go test -race ./...
go vet ./...

cd ../clients/windows
go test ./...
GOOS=windows GOARCH=amd64 go build ./...

cd ../android
./gradlew test assembleDebug lintDebug
```

性能基线与门槛：

```bash
cd server
go test ./internal/presence -run '^$' -bench BenchmarkPresenceFusion30Devices -benchtime=100x
go test ./internal/notify -run '^$' -bench BenchmarkClaimDue1000Queued30Devices -benchtime=10x
bash ../scripts/check-benchmarks.sh
```

## 许可证

[MIT](LICENSE)

---

<a name="english"></a>

## English

**Are you busy?** is a personal attention gateway. Devices report objective signals; the gateway fuses them into interruptibility and delivers agent notifications at natural breakpoints. The server never runs an LLM: agents own semantics, the server owns timing.

Fastest local server:

```bash
cd server && AGW_TOKEN=dev-token AGW_ADDR=127.0.0.1:8787 AGW_TZ=Asia/Shanghai go run ./cmd/agw
```

Open <http://127.0.0.1:8787/ui/> and enter `dev-token`. For one-command end-to-end proof, run `bash scripts/e2e-first-run.sh`.

<p align="center">
  <img src="docs/images/overview-en.png" alt="WebUI screenshot" width="820">
</p>

Read the Chinese sections above for detailed user, Agent developer, self-hosting, validation, and development paths. See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for architecture invariants and [docs/CROSS_CLIENT_SEMANTICS.md](docs/CROSS_CLIENT_SEMANTICS.md) for the cross-client meaning of connection, participation, and freshness.

> **Set `AGW_TZ`.** The sleep window (23:00–07:00) is judged in local time. Servers usually run UTC, so without it 9am in Beijing looks like 3am and the server reports you're asleep until 7:00. It warns you at startup if unset.

## License

[MIT](LICENSE)
