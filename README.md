<h1 align="center">Are you busy?</h1>

<p align="center">
  <em>一个让 AI Agent 学会「等一下」的注意力网关</em>
</p>

<p align="center">
  <a href="#english">English</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#12-个-mcp-工具">MCP 工具</a> ·
  <a href="docs/ARCHITECTURE.md">架构</a>
</p>

<p align="center">
  <img src="docs/images/overview-zh.png" alt="WebUI 截图" width="820">
</p>

---

## 为什么

你的 Agent 完成任务就发通知，不管你是在写代码、在开会，还是已经睡了。

结果要么是通知堆成山你得自己翻，要么是重要的事被淹掉。

**Are you busy?** 让 Agent 在打扰你之前先问一句——然后自己决定现在投、等一会儿，还是攒到批量窗口一起投。

## 怎么工作

**三步：感知 → 判断 → 择时投递。**

客户端（Windows / Android）只上报原始信号——键盘鼠标动没动、前台是什么应用、锁屏没、麦克风占没占。**客户端不做任何判断。**

Server 把多台设备的信号融合成一个状态交给 Agent：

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

关键在于 **Agent 自己决定**。server 只报客观状态，不判断「这条通知重不重要」——那是语义判断，需要 LLM，而 server 里一个模型都不跑。

### Breakpoint：不是勿扰模式

不搞一刀切。server 找**自然间歇**——你解锁手机、切换应用、键鼠空闲一阵（默认 90 秒）、专注计时器结束——在这些瞬间投递。

你专心写代码时通知在队列里等着，你一停下来喝水，攒下的一批通知就推过来了。

### 三个投递策略

所有通知都先受 `deliverAfter` / `expiresAt` 约束；下表说的是已经到投递时间后的策略门控。

| 策略 | 行为 |
|---|---|
| `immediate` | 尽快投。`urgent` 只有睡眠会硬拦；`high/normal` 除开会/睡眠外不等 breakpoint；`low` 仍要求窗口质量 ≥0.35 |
| `next_breakpoint` | 默认。非 `urgent` 等自然间歇；`low` 等满 30 分钟也会兜底，但兜底不打断会议/专注/离开/睡眠 |
| `batch` | 非 `urgent` 攒到批量窗口一起投（不合并内容）。窗口质量 ≥0.75 或等满 30 分钟兜底；兜底不打断会议/专注/离开/睡眠 |

`urgent` 不受 `next_breakpoint` / `batch` 的等待约束：它能打断专注和通话，但不能打断睡眠；它专留给「等你审批」和真实故障。

**Agent 决定要不要等，server 决定等的时候具体哪一刻投。**

## 12 个 MCP 工具

**状态**
`get_user_status` · `set_user_state` · `clear_user_state`

**通知**
`send_notification` · `get_notification` · `list_notifications` · `update_notification` · `cancel_notification`

**通信（Mailbox）**
`list_agents` · `send_message` · `get_inbox` · `ack_message`

每个 Agent 有自己的收件箱。提醒类通知用 `send_notification` 的 `deliverAfter`/`expiresAt` 表达时间与有效期；`set_user_state` 只用于显式覆盖当前用户状态，不是提醒计时器。

## 快速开始

```bash
git clone https://github.com/Caismis/are-you-busy.git
cd are-you-busy/server

export AGW_TOKEN=$(openssl rand -hex 16)   # 设备侧凭证
export AGW_TZ=Asia/Shanghai                # 重要，见下方说明

go build -o agw ./cmd/agw
./agw
```

打开 `http://<服务器IP>:8787/ui/` 看状态。

### 第一次收到一条通知

网关地址就是客户端能访问到这个 server 的 `http://<服务器IP>:8787`；`AGW_TOKEN` 是 **Windows / Android / WebUI 共用的设备凭证**。
server 用源码或 Docker Compose 启动都可以；客户端只需要知道同一个网关地址和设备凭证。
它和后面签发的 Agent MCP 凭证是两套东西，不能混用。

最少路径：

1. 启动 server 后，在 WebUI 输入同一个 `AGW_TOKEN`。
2. 配一个客户端：
   - **Windows**：运行 `agw-agent.exe -show-settings`，在「连接」里填网关地址、`AGW_TOKEN`、设备标识，点「测试连接」再「保存」。
   - **Android**：安装自用分发 APK（`./scripts/build-android-release.sh` 或 CI 的 `android-selfuse-apk` artifact）后打开应用，在「连接」里填网关地址和 `AGW_TOKEN`，点「测试连接」并保存；再打开「采集活动」。物理手机填服务器局域网 IP；stock emulator 访问宿主机用 `http://10.0.2.2:8787`。
3. 在 WebUI「发起测试通知」里把投递策略选成 `immediate` 并提交。第一次验证不要用默认 `next_breakpoint`，否则可能要等自然间歇。
4. 客户端下一轮轮询后应弹出系统通知；WebUI 的通知队列能看到它从 `queued` 进入 `delivered`，点击/划掉后进入 `read`/`dismissed`。

如果第 4 步没发生，先看客户端「测试连接」结果，再看 Android 的保活四项（通知权限、使用情况访问、电池优化、厂商白名单）。

生产/长期运行建议用容器部署：见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)。仓库根目录的
`docker-compose.yml` 会构建 server、挂载 SQLite 数据卷、配置健康检查和日志轮转。

### 验证 server 全链路

```bash
# 另开一个终端并回到仓库根目录；如果快速开始的 ./agw 还在运行，先停止它。
cd ..

bash scripts/verify-server.sh

# 真实 Agent 从零接入验收（默认使用 README 的 127.0.0.1:8787）
bash scripts/mcp-agent-onboarding.sh

# 跨端契约一致性
node scripts/check-contract.js

# Windows 真机租约/崩溃恢复/可访问性负例（真实 server + 真实 agw-agent）
powershell -ExecutionPolicy Bypass -File scripts\windows-lease-e2e.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-crash-recovery.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-accessibility-audit.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-tray-status-audit.ps1

# 构建 Windows 可分发 zip（amd64 + arm64 + README.txt + install.ps1）
powershell -ExecutionPolicy Bypass -File scripts\build-windows-release.ps1

# 实测 zip 解压/安装/配置，并验证真实 server 收到已确认投递
powershell -ExecutionPolicy Bypass -File scripts\windows-release-smoke.ps1

# 时区与跨天/跨月时间边界（真实 server + Windows 协议类型）
powershell -ExecutionPolicy Bypass -File scripts\time-e2e.ps1

# Android 自用分发 APK（固定公开 debug 签名）与跨重建覆盖安装验收（仅 emulator）
./scripts/build-android-release.sh artifacts/android-selfuse
./scripts/test-android-selfuse-overwrite.sh artifacts/android-selfuse-overwrite

# Android emulator 深度可靠性负例（需要可 adb root 的 emulator）与可访问性审计
(cd clients/android && ./gradlew assembleDebug)
./scripts/android-reliability.sh
./scripts/android-accessibility-audit.sh

# 真实三端联通验收（server + Windows + Android emulator + WebUI + 两个 MCP Agent）
bash scripts/e2e-cross-device.sh
```

`verify-server.sh` 会构建真实网关，并用临时 SQLite 数据库和随机本地端口依次跑 `mcp-audit`（53 项）、
`mcp-revoke-verify`（9 项）和 e2e，最后逐项输出 PASS/FAIL。`mcp-agent-onboarding.sh` 按本文「接入 Agent」
的命令原样构建 `agw`/`agw-agent`、签发 `my-agent`、写入同形状的 MCP 客户端配置，再由真实 Go MCP
Streamable HTTP 客户端依次调用 `get_user_status`、`send_notification`、`get_notification`、`get_inbox`、
`send_message`，最后用 `./agw-agent revoke my-agent` 撤销并确认下一次调用被 401 拒绝；它使用临时 SQLite
数据库，默认占用 README 的 8787 端口（已被占用时可设 `AGW_ONBOARDING_PORT` 换端口）。
租约脚本逐项输出 PASS/FAIL，约需要两分半钟，因为其中一项要真实等待两分钟确认租约过期；`time-e2e.ps1`
检测到 Java 17 时会把真实 server 响应交给 Android core 的生产模型再解析一次，没有 Java 时该项显式 SKIP。

`e2e-cross-device.sh` 需要 Android SDK、一个 CPU 架构匹配宿主机的 API 34 x86_64 AVD、Node 和 Chrome/Edge；
优先使用 AOSP ATD 镜像，它是为自动化设备测试准备的轻量镜像。stock `google_apis` 镜像在软件渲染的
Windows 嵌套虚拟化里首次冷启动会真实执行 dexopt，可能花十几分钟并出现系统进程 ANR；脚本默认给 900 秒启动预算，
并优先自动选择 ATD/宿主架构匹配的 AVD。脚本只接受 emulator，会重装 debug APK 并清理该测试应用数据；不要对真机跑。
Android 为省电在亮屏时最多每 60 秒拉一次通知，所以定向通知验证可能真实等待约一分钟。

> **`AGW_TZ` 一定要设。** 睡眠时段（23:00–07:00）按本地时区判断，服务器通常是 UTC。
> 不设的话，北京时间上午 9 点会被判成凌晨睡眠，给出「预计 07:00 起床」这种结论。
> 不设时 server 启动会警告你。

### 一个服务，两类入口

| 入口 | 用途 | 认证 |
|---|---|---|
| `/api/v1/*` | Windows / Android 上报信号、收通知 | `AGW_TOKEN`（设备凭证） |
| `/mcp` | Agent 唯一入口，MCP Streamable HTTP | Agent 独立凭证 |
| `/ui/` | 观察界面 | 免认证（API 调用自带设备 token） |

两类入口共用一份 SQLite 和一个调度器。Agent 在另一台机器上接入时，看到的就是 Windows 和 Android 上报的同一份状态。

### 接入 Agent

接入前只需要理解三个概念：`/mcp` 是 Agent 入口 URL；`agent_id` 是服务端绑定权限、收件箱和通知来源的身份；Agent token 是这条身份的一次性明文凭证。
它**不是** `AGW_TOKEN`：设备 token 只能调 `/api/v1/*`，Agent token 只能调 `/mcp`。

**1. 在网关本机签发凭证**

```bash
go build -o agw-agent ./cmd/agw-agent
./agw-agent issue my-agent --name "My Agent"
```

明文 token **只打印一次**，服务端只存 hash。把它交给该 Agent。

**2. 配进 Agent 的 MCP 客户端**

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

**凭证管理**

```bash
./agw-agent list                # 看有哪些凭证
./agw-agent revoke my-agent     # 撤销
```

### 身份与撤销

**身份只由凭证决定。** 服务端把每条凭证绑定到一个 `agent_id`，Agent 不能靠请求参数冒充别人：传了不一致的 `agentId` 会直接报错；`get_inbox` 和 `ack_message` 的参数里干脆没有 `agentId`，只能操作自己凭证绑定的数据。

**撤销立即生效。** 每个 HTTP 请求都重新检查凭证的撤销状态，所以撤销后旧凭证的下一次请求就是 401 —— 不需要重启客户端、不需要重启网关、也不需要等任何会话超时。

**撤销凭证不等于取消提醒。** 已经持久化受理的通知继续按 breakpoint 投递，设备回执照常记录。撤销只阻止该 Agent 再提交新请求。

### 关于传输

当前生产网关只提供**无状态** Streamable HTTP。选无状态是因为当前不做主动唤醒（Agent 消息留在 Inbox 等它主动 `get_inbox`），不需要维护长连接。

> 无状态不是撤销生效的原因。撤销生效靠的是逐请求检查凭证状态 —— MCP 授权规范要求同一逻辑会话里的每个 HTTP 请求都带授权，有状态会话同样必须逐请求校验。

### 客户端

- **Windows** — 见 [clients/windows/README.md](clients/windows/README.md)
- **Android** — 见 [clients/android/README.md](clients/android/README.md)，保活方案在 [KEEP_ALIVE.md](clients/android/docs/KEEP_ALIVE.md)

## 项目结构

```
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
docs/            架构约定与产品可用性审计
```

架构的十条铁律见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)；其中通知模型明确是
7 个 lifecycle states 加正交的 `deliveryConfirmedAt`，`confirmed`/`failed` 都不是独立状态。
三端统一错误语义和「技术错误 → 用户文案 → 下一步」对照见 [docs/ERROR_COPY.md](docs/ERROR_COPY.md)；
连接健康、presence 参与判断和信号过期阈值的三端口径见 [docs/CROSS_CLIENT_SEMANTICS.md](docs/CROSS_CLIENT_SEMANTICS.md)。

## 设计取舍

**不在客户端做判断。** 手机上「打开微信」可能是工作也可能是闲聊。客户端只能粗分类，融合判断统一在 server，换算法不用升级客户端。

**不为平台写补丁。** MCP Events 目前只是可选扩展点；未接入或目标不支持时，消息留在 Inbox 等 Agent 主动读。绝不写 webhook 适配器。

**不跑 LLM。** server 里一个模型都没有。所有语义判断都在 Agent 那边。

## 已知缺口

- **「合并摘要」当前未实现。** `batch` 只做非 `urgent` 通知的批量延迟投递，不合并内容——合并成一句人话是语义活儿，按 No LLM 原则留给 Agent。
- **Android 国产 ROM 保活仍需真机验收。** stock API 34 模拟器已覆盖前台服务、电池豁免、JobScheduler 看门狗排程/执行、覆盖安装、进程恢复和真实 reboot（见 [VERIFICATION.md](clients/android/docs/VERIFICATION.md)）；厂商白名单只能按 [KEEP_ALIVE.md](clients/android/docs/KEEP_ALIVE.md) 第 3 节上机验收。
- **Windows 麦克风/摄像头检测只覆盖走系统隐私授权层的应用**，只能当「是否在开会」的辅助信号。
- **MCP 层仍有两个小限制**：`list_notifications` 先按 store 的优先级降序/`createdAt` 升序取 500 个候选，再应用 `since`、按 `createdAt` 降序重排和 `limit`，候选窗口外的匹配可能被截断；`cancel_notification` 的 `reason` 当前接受但不持久化。单用户自托管够用；`get_inbox` 的 unreadCount 已是完整总数。
- **WebUI 还不是完整管理台。** 已有测试通知、专注和取消操作，但通知筛选缺少 `dismissed` 快捷项，列表也还不展示 `deliveryConfirmedAt`/`dismissedAt` 等完整回执证据。
- **Windows 客户端仍是 console subsystem**，双击运行会带一个黑色控制台窗口。改成 `windowsgui` 会丢掉命令行输出和日志排查能力，所以保留现状。

## 验证情况

| 部分 | 怎么验的 |
|---|---|
| Server | 单测（含 `-race`、随机状态机不变量、真实 HTTP API 状态机端到端测试）、`scripts/verify-server.sh`：`mcp-audit` 53 项、`mcp-revoke-verify` 9 项、e2e |
| Windows 客户端 | 9 个包单测（含 `-race`）+ Windows Server 2022 真机：设置窗口渲染、托盘、配置热更新、退出清理；`windows-lease-e2e.ps1` 覆盖 ACK 崩溃补偿、幂等重试、弹窗失败重投、租约过期不重复弹；`windows-crash-recovery.ps1` 覆盖 spool/config/delivery store 损坏恢复；`windows-accessibility-audit.ps1` 覆盖 UIA、键盘、Tab 与焦点环 |
| Android 客户端 | 170 个 JVM 单测（169 PASS、1 个仅在提供真实 server fixture 时运行的 SKIP，含 RFC3339 跨天/跨月边界、统一错误分类和 presence contribution 前向兼容解析）+ API 34 模拟器端到端脚本：`--include-soak` 完整模式下 UI/保活/通知可靠性 30 项 PASS；`scripts/android-reliability.sh` 覆盖 force-stop、网络恢复补发、持久化损坏和去重边界负例；`scripts/android-accessibility-audit.sh` 覆盖可访问名称、状态播报接线、触控目标、200% 字体、WCAG AA 对比度和深浅色渲染；`scripts/test-android-selfuse-overwrite.sh` 覆盖固定签名跨重建升级数据保留 |
| WebUI | `scripts/check-webui.js`：嵌入资产、i18n、只读 breakpoint 契约、HTTP/网络错误分类；server API 测试断言首屏请求不领取通知、不写状态快照 |
| 跨端契约 | `scripts/check-contract.js`：server DTO 字段、默认值、枚举值、presence contribution 字段、MCP schema/响应结构、WebUI 响应字段、REST query 参数、错误信封/错误语义和时间格式 ↔ Windows / Android / WebUI 请求体 |
| 时间契约 | `scripts/time-e2e.ps1`：真实 server 在 `AGW_TZ=Asia/Shanghai/UTC` 下验证跨天/跨月 RFC3339 输入归一为 UTC，真实 Windows/Android 协议类型解析回本地时区 |
| 三端联通 | `scripts/e2e-cross-device.sh`：真实 server + Windows agent + Android 模拟器 + 两个真实 MCP Agent + WebUI 同场验证状态一致性、定向通知、消息收件箱和凭证撤销 |

CI 每次 push 和 PR 都跑单测、lint、构建、server 全链路验证和跨端契约检查，并上传 Windows/Android 可分发 artifact；Windows 真机租约脚本、time-e2e 脚本和 Android emulator 可靠性脚本是本机验收入口。
两个轻量性能回归阈值不拖慢每次 CI：只在 server 热路径相关 PR、手动触发或每周定时任务里运行。

## 开发

```bash
cd server
go test ./...
go test -race ./...
go vet ./...

# 性能基线：30 台设备状态融合；1000 条排队通知下 30 台设备同时拉取
# 性能回归默认 count=5 × 5 rounds，取各 round median 的最小值。
# PR CI 先同机跑 merge-base baseline，再用 1.5x 相对阈值比较；手动/定时任务没有 baseline 时才用约 2x 的绝对阈值兜底
go test ./internal/presence -run '^$' -bench BenchmarkPresenceFusion30Devices -benchtime=100x
go test ./internal/notify -run '^$' -bench BenchmarkClaimDue1000Queued30Devices -benchtime=10x
bash ../scripts/check-benchmarks.sh

# 在仓库根目录跑真实网关全链路验证和跨端契约检查
cd ..
bash scripts/verify-server.sh
node scripts/check-contract.js
```

Windows 客户端：

```bash
cd clients/windows
go test ./...
GOOS=windows GOARCH=amd64 go build ./...
```

Android：

```bash
cd clients/android
./gradlew test assembleDebug
```

## 许可证

[MIT](LICENSE)

---

<a name="english"></a>

## English

**Are you busy?** is a personal attention gateway. It lets your AI agents ask whether you're free before interrupting you.

<p align="center">
  <img src="docs/images/overview-en.png" alt="WebUI screenshot" width="820">
</p>

Your agents finish work and notify you — regardless of whether you're deep in code, in a meeting, or asleep. Notifications pile up, or important ones get buried.

This project senses what you're doing (keyboard/mouse activity, foreground app, screen lock, mic/camera) across your devices, fuses it into an interruptibility status, and delivers notifications at natural breakpoints — the moments you unlock your phone, switch apps, or pause.

**The server never runs an LLM.** It reports objective state; the agent decides whether to notify now, wait, or batch. Semantics belong to the model, timing belongs to the server.

Quick start, the 12 MCP tools, and deployment notes are above. See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the architecture and [docs/CROSS_CLIENT_SEMANTICS.md](docs/CROSS_CLIENT_SEMANTICS.md) for the cross-client meaning of connection, participation, and freshness.

> **Set `AGW_TZ`.** The sleep window (23:00–07:00) is judged in local time. Servers usually run UTC, so without it 9am in Beijing looks like 3am and the server reports you're asleep until 7:00. It warns you at startup if unset.

## License

[MIT](LICENSE)
