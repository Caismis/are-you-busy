# attention-gateway · Windows 客户端

采集本机活动信号上报给 server，并把 server 决定投递的通知弹给用户。

只写 `clients/windows/`，不依赖 server 内部包；协议按 `docs/ARCHITECTURE.md` 实现。
客户端**不做**忙碌判断，只上报原始信号（`foregroundCategory` 是唯一一处粗分类）。

## 构建

纯 Go，无 cgo。设置界面用 [MyGo](https://mygo.run) 的原生 UI（`github.com/egoist/mygo/ui`，
固定 `v1.0.0-beta.6`），信号采集和托盘气泡通知用 `golang.org/x/sys/windows` 直接调 Win32。

```bash
cd clients/windows

GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X github.com/attention-gateway/client-windows/internal/config.VersionString=$(git describe --tags --always 2>/dev/null || echo dev)" \
  -o agw-agent.exe ./cmd/agw-agent
```

ARM 设备把 `GOARCH` 换成 `arm64`。


amd64 与 arm64 都由 CI 交叉编译。当前用于真机验证的 x64 Windows 机器只能执行 amd64；
arm64 产物已确认是合法的 AArch64 PE（`PE32+ executable ... Aarch64`，PE machine `0xaa64`），
但不能在 x64 Windows 上运行。arm64 的最终行为仍需要 ARM64 Windows 设备按
`scripts/windows-verify.ps1` 验收。


## 可分发 zip

不需要在终端用户机器上安装 Go。仓库根目录运行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build-windows-release.ps1
```

产物在 `artifacts/windows-release/`：`agw-agent-windows-<version>.zip` 内含 amd64/arm64 两份 exe、
极简 `README.txt`、面向终端用户的 [`INSTALL.md`](INSTALL.md)、可选 `install.ps1` 与 `uninstall.ps1`。
`install.ps1` 把适合当前架构的 exe 复制到 `%APPDATA%\attention-gateway\bin\agw-agent.exe`，
同时复制安装说明和卸载脚本；加 `-Startup` 时会写入当前用户的登录自启注册表项。它不会替你填
server/token，首次仍需运行 `agw-agent.exe -show-settings` 并保存配置。`uninstall.ps1 -RemoveData`
会停止已安装实例并删除自启、程序、配置和默认本地数据；升级时重复运行 `install.ps1` 会保留这些配置。

CI 的 `windows-client` job 每次都会验证这个 zip 能构建；打 `v*` tag 或手动触发 workflow 时上传
`agw-agent-windows-release` artifact。本机可用
`powershell -NoProfile -ExecutionPolicy Bypass -File scripts\windows-release-smoke.ps1` 实测 zip 解压、
安装、配置并向真实 server 收到一条已确认投递的通知。当前没有做代码签名：Windows SmartScreen/Smart App Control
可能提示未知发布者，这是 unsigned release 的预期行为，zip 内 README 也明确写出，不能把它当成网络或配置故障。

## 运行

```powershell
# token 建议用机器级环境变量，不要放进命令行历史
setx AGW_TOKEN "……"
setx AGW_SERVER_URL "https://agw.example.com"

.\agw-agent.exe -device-id win-desktop-01 -log-file "$env:LOCALAPPDATA\attention-gateway\agent.log"
```

安装后先自检（不联网，只打印一次采样）：

```powershell
.\agw-agent.exe -probe
```


## 控制台窗口取舍

客户端目前故意保持 **console subsystem**。Windows PE 的 subsystem 在链接时固定，
不能同一个 exe 根据启动方式自动切换：

| 方案 | 从终端运行 | 双击运行 |
|---|---|---|
| `console`（当前） | `-h` / `-probe` / `-version` / 日志输出正常，终端会等待进程 | 资源管理器会分配一个黑色控制台窗口 |
| `windowsgui` | 终端不会等待进程；`AttachConsole` 只能部分恢复交互式终端输出，且输出会与提示符交错，重定向/管道语义也不完整 | 双击不弹黑窗 |

因此「有控制台时完整保留命令行语义，无控制台时双击不弹黑窗」无法用单个 exe 严格做到。
当前选择保留命令行可排查性；部署时建议传 `-log-file`，并用任务计划程序或启动项运行。
如果以后更重视双击体验，可以拆成两个入口（UI 用 `windowsgui`，CLI 单独一个 exe），
代价是多一套产物与安装说明。

开机自启用「任务计划程序」：触发器 = 登录时，操作 = 上面的 exe，
勾选「不管用户是否登录都要运行」不需要（要抓的是用户活动，必须在该用户会话里）。
也可以把 exe 快捷方式放进 `shell:startup`。

## 设置窗口

设置界面是 MyGo 原生 UI（Go 绘制，不走 webview），按 `docs/DESIGN.md` 的四段结构组织：

```
┌─ 状态条（常驻）────────────────────────────────────────────┐
│ ● 已连接 · 2 台设备 · 最近上报 12 秒前 · 本地缓存 3 条  [中|EN] │
│                                          [测试连接] [保存] │
└────────────────────────────────────────────────────────────┘
┌─ 连接 ─────────────────────────────────────────────────────┐
│ 网关地址 / 访问凭证（👁 显示隐藏）/ 设备标识   左说明 · 右控件 │
└────────────────────────────────────────────────────────────┘
┌─ 采集节奏 ─────────────────────────────────────────────────┐
│ [活动时][空闲时][离开后] 三个间隔卡片组                      │
│ 通知拉取间隔 Slider + 数字读数 · 日志级别 Segmented          │
└────────────────────────────────────────────────────────────┘
┌─ 危险区（红）──────────────────────────────────────────────┐
│ 恢复默认（toast 二次确认，点「保存」后生效）                 │
└────────────────────────────────────────────────────────────┘
```

- **状态条**：结论（● 已连接 / 未连接 / 等待首次通信）带语义色圆点，旁边一定有文字；
  细节是设备数、最近上报（相对时间，每秒刷新）、本地缓存条数。
- **连接**：每项左边标题 + 一句说明（说影响，不写实现），右边控件；
  凭证是密码框，带 👁 显示/隐藏；下面写明「凭证以明文保存在本机配置文件中」。
- **采集节奏**：三个间隔是一组卡片（同类项成组），数值范围用 Slider + 数字读数；
  日志级别是 2–4 个互斥选项，用 Segmented control。
- **被固定的字段**：环境变量/命令行设过的项显示为只读说明，例如
  「由环境变量 AGW_TOKEN 设置」「由启动参数 -server 设置」，不再是可编辑框。
- **测试连接**：先请求 `/healthz`（免认证），通过后再带 token 请求 `/api/v1/status`，
  用 toast 显示结果和每步耗时（毫秒）。healthz 失败就不再测 status，
  避免把地址写错误报成 token 错。测试用的是窗口里当前的值，不需要先保存。
  DNS、连接拒绝、超时、TLS、server/storage 错误先归一成跨端 canonical kind，
  再显示本地化「发生了什么 + 下一步」；底层 Go 错误只进日志/诊断（对照表见
  [docs/ERROR_COPY.md](../../docs/ERROR_COPY.md)）。
- **保存**：校验后写入配置文件并热更新，不用重启；`Ctrl+S` 也可以。
- **恢复默认**：危险区里的红色按钮，先弹 toast 二次确认，填入默认值后再点「保存」生效。
- **语言**：状态条里的「中文 | English」即时切换，下次保存时持久化。
- **关闭窗口**只是隐藏：客户端继续在托盘里上报；托盘左键/右键都能打开设置窗口
  （已存在时激活到前台），右键菜单里有「立即检查待发通知」和「退出」。
- **托盘 tooltip**直接显示连接状态、最近上报时间、本地缓存待发条数；连上/断开/上报成功会主动刷新，
  5 秒周期刷新做兜底。状态也用不同图标形状表示：实心圆=正常、三角=连不上、方框=未配置、
  菱形=已连接但久未上报、圆环=等待首次通信；具体文字以 tooltip 为准。
- **跟随系统深浅色**：所有颜色都用 `s.LightDark` 成对定义。

启动时加 `-show-settings` 直接打开设置窗口；`-no-gui` 完全不启动图形界面。

### 配置文件

默认路径 `%APPDATA%\attention-gateway\config.json`（`AGW_CONFIG` 可覆盖完整路径），
纯 JSON、间隔用整数秒，可以手工编辑。Token 是**明文**：文件权限设为 0600，
窗口里也有明确提示。注意 Windows 的权限模型只映射只读位，0600 在 Windows 上
依赖用户 profile 目录的 ACL，请确保登录账户本身可信。

保存时只更新窗口里可编辑、且没有被环境变量/命令行固定的字段；高级字段
（`spoolPath`、`spoolMax`、`httpTimeout`、`deepIdleThreshold`、`inputActiveWindow`、
`logFile`）保留配置文件里原来的值。

### 优先级与热更新

优先级：**命令行 flag > 环境变量 > 配置文件 > 默认值**。
被 flag/env 固定的字段在窗口里仍会显示当前生效值，但修改后不会生效
（保存时也不会写进文件），状态区会列出这些字段。

保存后立即生效的部分：

| 改动 | 生效方式 |
|---|---|
| server / token / device ID | 重建 HTTP 客户端，下一轮上报/拉取即使用新值 |
| 活动 / 空闲 / 深度空闲间隔、深度空闲阈值、输入时间窗 | 上报器每一轮读取最新策略 |
| 通知拉取间隔 | 通知 worker 下一轮生效（若 server 建议了更长的间隔，本轮仍按建议值） |
| 日志级别 | 立即调整 slog LevelVar |

`spool` 路径/上限、`logFile` 需要重新打开文件句柄，不热更新，下次启动生效
（窗口也没有编辑这些项）。

窗口创建失败不会让程序退出：只记一条 warning，客户端退回「仅命令行模式」继续工作。

## 配置

优先级：命令行 flag > 环境变量 > 配置文件 > 默认值。
配置文件见上一节。

| flag | 环境变量 | 默认 | 说明 |
|---|---|---|---|
| `-server` | `AGW_SERVER_URL` | `http://127.0.0.1:8787` | server 地址 |
| `-token` | `AGW_TOKEN` | 空 | bearer token，空则不发送 Authorization |
| `-device-id` | `AGW_DEVICE_ID` | `win-<主机名>` | 上报设备标识 |
| `-spool` | `AGW_SPOOL_PATH` | `%LocalAppData%\attention-gateway\signals.jsonl` | 断网缓存 |
| `-spool-max` | — | `2000` | 缓存最大条数，超出丢最旧 |
| `-active-interval` | — | `20s` | 有键鼠输入时的上报间隔 |
| `-idle-interval` | — | `60s` | 空闲 / 锁屏时的上报间隔 |
| `-deep-idle-interval` | — | `5m` | 长时间无输入（AFK）时的上报间隔 |
| `-deep-idle-threshold` | — | `15m` | 切到 deep idle 的空闲时长 |
| `-input-window` | — | `5s` | `inputActive` 的判定时间窗 |
| `-poll-interval` | — | `15s` | 拉取待投递通知的间隔 |
| `-http-timeout` | — | `10s` | 单次 HTTP 超时 |
| `-log-level` | — | `info` | `debug/info/warn/error` |
| `-log-file` | — | stderr | 日志文件 |
| `-probe` | — | — | 采样一次并打印 JSON |
| `-version` | — | — | 打印版本 |
| `-show-settings` | — | — | 启动时打开设置窗口 |
| `-no-gui` | — | — | 不启动图形界面（托盘与设置窗口） |
| — | `AGW_CONFIG` | `%APPDATA%\attention-gateway\config.json` | 配置文件路径 |

环境变量/flag 里没有的项用配置文件里的值，配置文件里没有的项用默认值。

## 采集的信号

| 字段 | 采集方式 | 说明 |
|---|---|---|
| `idleSeconds` | `GetLastInputInfo` + `GetTickCount` | 键鼠最后一次输入距今秒数；32 位 tick 回绕用无符号相减处理 |
| `inputActive` | 同上 | `idleSeconds <= 5`（`-input-window` 可调） |
| `foregroundApp` | `GetForegroundWindow` → `GetWindowThreadProcessId` → `OpenProcess` + `QueryFullProcessImageName` | 只取可执行文件名；前台是提权进程拿不到名字时仍返回标题 |
| `foregroundCategory` | 进程名映射表 | `work / communication / entertainment / other`，未知一律 `other` |
| `screenLocked` | `WTSQuerySessionInformationW(WTSSessionInfoEx)` | 读 `SessionFlags & WTS_SESSIONSTATE_LOCK`；失败时退化为前台进程是否 `LogonUI.exe` |
| `fullscreen` | `SHQueryUserNotificationState` + 窗口矩形覆盖显示器 | 排除桌面/任务栏外壳窗口；能抓到浏览器 F11、无边框全屏游戏 |
| `micInUse` / `cameraInUse` | 注册表 `CapabilityAccessManager\ConsentStore\{microphone,webcam}` | 比较各应用的 `LastUsedTimeStart/Stop`；见下方局限 |

**为什么不用键鼠低级钩子**（`WH_KEYBOARD_LL` / `WH_MOUSE_LL`）：
需求只关心「有没有活动」，不需要逐键事件。轮询 `GetLastInputInfo` 每 15~60 秒一次，
CPU 开销可忽略，也不需要常驻消息循环、不会被安全软件当成键盘记录器。

**麦克风/摄像头检测的局限**（代码里也标了）：
- 只覆盖走 Windows 隐私授权层的应用；驱动直连设备的情况看不到；
- 只读 `HKCU`，系统级/服务级占用可能不在此处；
- 因此它只是「是否在开会」的辅助信号，server 不应单独依赖它。

**锁屏时的约定**：`foregroundApp` 置空、`fullscreen=false`、`foregroundCategory=other`，
因为锁屏界面（`LogonUI.exe`）没有观察价值。

## 上报策略

```
采样 → 写入本地 spool → 立即尝试 flush 全部积压 → 按自适应间隔等待下一轮
```

- 间隔：活动 20s → 空闲 60s → 深空闲（>15min）5min；
  锁屏固定 60s（保证解锁一分钟内被发现）；全屏 / 麦克风 / 摄像头占用按活动间隔。
- 补报用批量请求：server 的 `POST /api/v1/signals` 同时接受单个对象和数组（上限 500 条），
  客户端单请求最多 100 条、单轮最多 500 条，按观测时间顺序补报。
- 网络错误 / 5xx / 429 / **401/403**：保留信号，下一轮重试；只在「通→断」「断→通」各打一条日志。
  token 配置错误也按可重试处理，避免用户漏配 `AGW_TOKEN` 时历史信号被直接丢掉。
- 其余 4xx：server 明确拒绝。整批被拒时拆成单条重试，只丢真正不合法的数据。
- 缓存是 JSON Lines 追加文件，进程崩溃最多丢最后一行；超过上限丢最旧。
- 退出时用 3 秒超时做一次最终 flush。

## 通知

- 轮询 `GET /api/v1/notifications/pending?deviceId=`，弹窗成功后
  `POST /api/v1/notifications/{id}/ack`（`state=delivered`）；
  用户点击通知再 ack `state=read`。
  server 领取时会先写 `delivered/attempts`，`delivered`/`read`/`dismissed` ACK 才写 `deliveryConfirmedAt`；
  两分钟没有任何 ACK 会按「领取后丢失」重新入队，所以成功的 delivered ACK 不能省。
- 尊重 server 响应里的 `nextPollAfterSeconds`：breakpoint 没开窗时它会给较大的间隔，
  客户端夹在 5 秒 ~ 5 分钟之间，避免空转打 server。
- 弹窗失败 ack `state=failed` 并带上错误文本：server 会把通知退回队列稍后重投
  （超过最大尝试次数才过期）。这比直接 ack delivered 更不容易丢通知。
- 通知在展示前已过期则 ack `state=failed` 并说明原因，不再展示；`dismissed` 只用于用户真实划过/关闭。
- 客户端默认用 `%LOCALAPPDATA%\attention-gateway\delivered-notifications.json` 持久化已弹出 id
  （实际位置跟随 spool 文件所在目录；已展示记录容量 512，超出淘汰最旧；未确认 ACK 不淘汰），进程重启后也不会因 server 重投重复弹窗；重复下发不会再弹，
  但会补 `delivered` ACK，避免 server 把成功投递误判成丢失。
- ACK 意图先落盘再发送，server 收到后才清除；进程崩溃或断网重启后会继续补发。
  有未确认 ACK 时下一轮最多等 5 秒，server 的 `nextPollAfterSeconds` 只推迟普通拉取，
  不能推迟 ACK 重试。server 明确返回不可重试的 4xx 时才放弃重试，避免 tight loop。
  弹窗失败的条目不标记已展示，这样 server 重投时还能再试。
- Windows 原生通知用**托盘气泡**（`Shell_NotifyIconW` + `NIF_INFO`）：
  Win10/11 会渲染成标准系统通知并进入通知中心，且不需要 COM/WinRT 初始化。
  限制：一次只显示一条（后一条**立即替换**前一条，真机实测 730ms 内完成替换），不支持按钮/输入框。
  因此同一轮拉到多条时逐条间隔约 7 秒弹窗（覆盖实测约 6.5 秒的气泡自然寿命），
  每条独占显示足够时长后才允许下一条替换它——否则前几条会在用户没看到的情况下
  被替换却已 ack delivered，静默丢失。
  注意：微软官方文档 NOTIFYICONDATAW Remarks 称「已有气泡时新通知会排队等旧的消失」，
  但真机实测 Win11 是**立即替换**（730ms 内前一条消失）——以实测为准，文档描述与
  真实行为不符，不要依据文档把间隔改回 0。
  多行正文：Win10/11 把 NIF_INFO 气球渲染为 toast，正文 `\n` 按行显示、换行不丢
  （实测：go test 二进制 notify.test.exe 直接实例化 TrayNotifier 走 Shell_NotifyIconW
  路径，三行正文完整分行截图存档）。
  长文本：正文/标题在数据层截到 255/63 个 UTF-16 码元并补省略号 `…`（NOTIFYICONDATAW
  的 szInfo/szInfoTitle 硬缓冲，防溢出、不劈 emoji 代理对）。**注意这次修复的价值
  全在数据层，视觉问题未修**：实测 toast 视觉只显示约 4 行（拉丁约 135 字符、中文更少），
  省略号通常在可视区之外——用户看到的仍是「约 4 行后被裁掉」，与修复前无差别。
  系统 toast 不提供展开或滚动，这是它的固有限制；
  完整正文需在 WebUI 查看（Windows 客户端点击通知只 ack read，没有打开详情的路径）。
  如需完整 Toast 交互，实现同一个 `notify.Notifier` 接口替换即可。
  `-probe` 和日志可用于排查初始化失败（`Shell_NotifyIcon` 返回错误时会在日志里出现）。
- 非 Windows 构建（CI / 本地测试）退化为 `LogNotifier`，只把通知写日志。

## 协议对齐

已逐项对照 `server/internal/api` 的真实实现（不再靠猜）：

- `POST /api/v1/signals`：请求体是单个 RawSignal 对象（`signalRequest`），
  也接受对象数组；成功后返回 **202**。客户端单条时发对象，补报时发数组。
- `GET /api/v1/notifications/pending?deviceId=`：返回 `pullResponse`：
  `{"notifications":[...],"status":{...},"window":{...},"nextPollAfterSeconds":N,"serverTime":"..."}`。
  客户端只取 `notifications` 和 `nextPollAfterSeconds`，并对纯数组等旧形态保留兼容解析。
  注意该接口 `deviceId` 必填（缺了会 400）。
- `POST /api/v1/notifications/{id}/ack`：server 消费的契约字段是 `{"state","error"}`；
  Windows 端请求只带这两个字段，其他客户端额外携带的本地重传字段会被 server 忽略。
  `state` ∈ `delivered` / `read` / `dismissed` / `failed`（ACK 结果值）。
  注意 `failed` 只是客户端上报的投递失败结果，不是 server 的 lifecycle state；
  server 会据此把通知退回 `queued` 重试，attempts 用尽后才进入 `expired`。
- 认证：`Authorization: Bearer <AGW_TOKEN>`，server 强制要求非空 token。
- 时间一律 UTC RFC3339。客户端发送的 `observedAt` 用 UTC；server 拒绝超前 5 分钟以上的时间戳。

仍然存在的实现约定（server 改动时需同步）：

- `foregroundCategory` 的进程名映射是客户端本地的粗分类，server 不应把它当权威。
- 托盘气泡通知一次只显示一条，后一条会**立即替换**前一条。因此客户端对同一轮拉到的
  多条通知逐条间隔弹窗（默认 7 秒，覆盖气球自然寿命），每条独占显示后才 ack delivered；
  进程在间隔期间退出时，未弹的条目不 ack，租约到期后由 server 重投。
  如实边界：辅助功能设置可以放大气球显示时长，那种配置下 7 秒间隔仍可能提前替换，
  但每条至少独占 7 秒可见时间。
- 托盘通知的标题/正文截断在展示层单点完成（`truncateBalloon`）：按 szInfo/szInfoTitle
  硬限制 255/63 个 UTF-16 码元截断并补 `…`，代理对不劈半；`copyWide` 只做保险拷贝，
  不重复截断。`protocol.DisplayText()` 不动——它跨平台共用，Android 的 BigTextStyle
  能正常显示长正文。截断是有损的：完整正文只能在 WebUI 查看。
- 每轮领取条数按 server 租约封顶：客户端拉取时上报逐条展示间隔（displayDwellSeconds），
  server 把本轮领取封进「租约安全窗口（租约 120s 的 3/4 = 90s）能覆盖的条数」，
  默认 7 秒间隔即每轮最多 12 条。依据：租约从领取时刻起算（delivered_at），
  领得超过展示能力时，后排条目会在弹出前租约到期被回收重投、空耗 attempts；
  多设备场景下还会把通知锁在本设备租约里，其他设备 2 分钟内看不到。
  未上报间隔的旧客户端不受限（保持默认 20 条行为）。
  如实记录的残余风险：每次「领取后 ack 全部失败 → 租约回收 → 重连重领」循环
  会让涉及条目 attempts +1（恢复本身不加，重领才加），约 4-5 个独立循环后
  条目进入 expired 终态不再投递。该场景需要网络反复抖动才发生，
  单次断网再久也只消耗 1 次。已评估：封顶把每轮暴露面从 20 条降到 12 条，
  不追求彻底消除（彻底消除需要重设计确认租约协议）。
- ack 不携带设备标识：server 的通知状态不分设备。若将来支持多设备争抢同一通知，
  需要 server 在 ack 请求里增加设备字段。

## 测试与校验

```bash
cd clients/windows

go test ./...                     # 逻辑单测 + MyGo Tester 真实渲染的界面测试
GOOS=windows go build ./...       # 交叉编译
GOOS=windows go vet ./...
GOOS=windows GOARCH=arm64 go build ./...
```

设置界面的测试用 `ui.NewTester` **真实渲染**面板（不需要窗口，Linux 上就能跑），
覆盖：初始布局（四段结构、每个分组和控件都在）、状态条内容（结论/设备数/相对时间/缓存）、
填表单并保存（写盘 + 热更新）、校验失败提示、语言切换（含持久化）、
测试连接成功与三类失败（连不上 / 凭证错 / 地址非法）、恢复默认的二次确认与「保存后生效」、
被环境变量/命令行固定的字段显示为只读且不会被保存覆盖、凭证显示/隐藏切换、
日志级别 Segmented 与 Slider 写回。另有草稿校验、文案键集合中英一致、设计色值与
`docs/DESIGN.md` 一致、配置来源（env/flag）区分、HTTP 测试连接、通知 worker 的
「立即检查」与积压提示等单元测试。

## 目录

```
cmd/agw-agent/        入口、配置装配、优雅退出、-probe 自检
internal/config/      配置加载/校验、JSON 文件持久化、热更新 Store
internal/settings/    设置界面：MyGo 面板/设计语言/i18n/校验/连接测试 + 窗口与托盘宿主
internal/protocol/    线协议类型与兼容解析
internal/category/    进程名 → work/communication/entertainment/other
internal/sensor/      采集接口 + 聚合逻辑 + Win32 实现
internal/spool/       本地断网缓存（JSON Lines）
internal/api/         HTTP 客户端与错误分类
internal/reporter/    自适应心跳、断网重传
internal/notify/      通知轮询、ack 状态机、托盘气泡实现
```

## 真机验证（容器无法覆盖）

界面逻辑已由 `ui.NewTester` 真实渲染验证；真机基础验收已收敛成
[`scripts/windows-verify.ps1`](../../scripts/windows-verify.ps1)。它会自动执行并逐项输出 PASS/FAIL：

1. 启动 exe 并确认进程存活；
2. 用 `-show-settings` 打开 MyGo 设置窗口；
3. 通过 UI Automation 填 server/token/device 并点击「保存」；
4. 校验 `%APPDATA%\attention-gateway\config.json` 写入预期值；
5. 关闭设置窗口，确认进程继续存活；
6. 检查通知区里的设置托盘图标；
7. 右键托盘打开菜单，点击 Quit，确认进程退出且托盘图标清理。

运行方式：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows-verify.ps1 -ExePath path\to\agw-agent.exe
```

不传 `-ExePath` 时脚本优先使用 `clients\windows\dist\agw-agent-windows-amd64.exe`。
脚本会先停止已运行的 `agw-agent*`，并临时备份/还原当前用户的 `config.json`；
客户端日志会写到 `%TEMP%\agw-windows-verify-*.log`，失败时可直接查看。

通知确认租约的端到端负例由 [`scripts/windows-lease-e2e.ps1`](../../scripts/windows-lease-e2e.ps1) 覆盖：
真实 server + 真实 `agw-agent.exe` + 本地故障注入代理，逐项输出 PASS/FAIL。崩溃恢复负例由
[`scripts/windows-crash-recovery.ps1`](../../scripts/windows-crash-recovery.ps1) 覆盖：spool 半截写入硬杀、
非法 config.json、截断 delivery store。时间边界由 [`scripts/time-e2e.ps1`](../../scripts/time-e2e.ps1) 覆盖。
托盘图标生命周期（单图标、正常退出/卸载后图标完全移除、`-no-gui` 后备路径）由
[`scripts/windows-tray-lifecycle.ps1`](../../scripts/windows-tray-lifecycle.ps1) 覆盖；它需要交互式桌面会话，
纯 CI 无桌面会话跑不了，原因写在脚本头部注释里。
通知点击 → server 状态变 read 的完整链路（含「不点击不得变 read」负对照、toast 真实渲染的像素断言及其探测器负对照）由
[`scripts/windows-notification-click-e2e.ps1`](../../scripts/windows-notification-click-e2e.ps1) 覆盖；它对真实 toast 做真实鼠标点击，
同样需要交互式桌面会话。

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows-lease-e2e.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-crash-recovery.ps1
powershell -ExecutionPolicy Bypass -File scripts\time-e2e.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-tray-lifecycle.ps1
powershell -ExecutionPolicy Bypass -File scripts\windows-notification-click-e2e.ps1
```

设置窗口可访问性由 [`scripts/windows-accessibility-audit.ps1`](../../scripts/windows-accessibility-audit.ps1) 自动验收：
UIA Name/ControlType、键盘可达性、Tab 顺序、方向键操作分段组、浅色/深色焦点环像素。运行方式：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows-accessibility-audit.ps1
```

AutomationId 的 MyGo 框架限制，以及 100%/125%/150%/200% DPI 中文字形、Narrator/NVDA 实际朗读等
不能可靠自动化的人工验收清单，见 [`ACCESSIBILITY.md`](ACCESSIBILITY.md)。

脚本没有覆盖、仍需人工确认的项：

- MyGo 的 Direct3D 渲染观感：emoji（👁）字形、字体回退；
- 高分屏 / 多显示器下的字号、缩放与清晰度，窗口跨屏拖动（DPI 清单见 `ACCESSIBILITY.md`）；
- Narrator/NVDA 实际朗读效果；
- 托盘气泡的视觉观感（标题/正文截断、图标）；通知点击 → ack `read` 的完整链路已由 `windows-notification-click-e2e.ps1` 在真实桌面自动化（见 `docs/MANUAL_VERIFICATION.md` 第 11 项）；
- arm64 exe 的实际执行（x64 机器只能验证它是合法 AArch64 PE）。
