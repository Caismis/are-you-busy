# attention-gateway · Windows 客户端

采集本机活动信号上报给 server，并把 server 决定投递的通知弹给用户。

只写 `clients/windows/`，不依赖 server 内部包；协议按 `docs/ARCHITECTURE.md` 实现。
客户端**不做**忙碌判断，只上报原始信号（`foregroundCategory` 是唯一一处粗分类）。

## 构建

纯 Go + `golang.org/x/sys/windows`，无 cgo、无 WinRT/COM 依赖。

```bash
cd clients/windows

GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X github.com/attention-gateway/client-windows/internal/config.VersionString=$(git describe --tags --always 2>/dev/null || echo dev)" \
  -o agw-agent.exe ./cmd/agw-agent
```

ARM 设备把 `GOARCH` 换成 `arm64`。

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

开机自启用「任务计划程序」：触发器 = 登录时，操作 = 上面的 exe，
勾选「不管用户是否登录都要运行」不需要（要抓的是用户活动，必须在该用户会话里）。
也可以把 exe 快捷方式放进 `shell:startup`。

## 设置窗口

托盘图标（左键或右键）打开原生设置窗口；启动时加 `-show-settings` 也会直接打开。
关闭窗口只是隐藏，客户端继续在托盘运行、照常上报。

窗口里可以修改：

- 服务器地址、Token（密码掩码）、设备 ID；
- 活动 / 空闲 / 深度空闲上报间隔、通知拉取间隔（整数秒）；
- 日志级别（debug / info / warn / error）；
- 界面语言（中文 / English，即时切换）。

另有四个按钮和一块状态区：

- **测试连接**：先请求 `/healthz`，再带 token 请求 `/api/v1/status`，
  显示成功/失败、HTTP 状态码和每步耗时（毫秒）。测试用的是**当前窗口里**的值，
  不需要先保存。
- **保存**：校验后写入配置文件并热更新，**不用重启进程**。
- **恢复默认**：把默认值填进表单，点「保存」才生效。
- **取消**：丢弃未保存的修改并隐藏窗口。
- **状态区**：连接状态、最近一次成功上报时间、本地缓存条数、配置文件路径，
  以及被环境变量/命令行固定的字段提示；窗口可见时每 2 秒刷新一次。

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

窗口创建失败（例如 DPI API 全部不可用、控件创建失败）不会让程序退出：
只记一条 warning，客户端退回「仅命令行模式」继续工作。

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
- 尊重 server 响应里的 `nextPollAfterSeconds`：breakpoint 没开窗时它会给较大的间隔，
  客户端夹在 5 秒 ~ 5 分钟之间，避免空转打 server。
- 弹窗失败 ack `state=failed` 并带上错误文本：server 会把通知退回队列稍后重投
  （超过最大尝试次数才过期）。这比直接 ack delivered 更不容易丢通知。
- 通知已过期则 ack `state=dismissed`（终态），不再展示。
- 客户端做 10 分钟去重，防止网络重试导致同一条弹两次；弹窗失败的条目不标记去重，
  这样 server 重投时还能再试。
- Windows 原生通知用**托盘气泡**（`Shell_NotifyIconW` + `NIF_INFO`）：
  Win10/11 会渲染成标准系统通知并进入通知中心，且不需要 COM/WinRT 初始化。
  限制：一次只显示一条（后一条替换前一条），不支持按钮/输入框。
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
- `POST /api/v1/notifications/{id}/ack`：请求体只有 `{"state","error"}`，
  `state` ∈ `delivered` / `read` / `dismissed` / `failed`（server 状态机）。
- 认证：`Authorization: Bearer <AGW_TOKEN>`，server 强制要求非空 token。
- 时间一律 UTC RFC3339。客户端发送的 `observedAt` 用 UTC；server 拒绝超前 5 分钟以上的时间戳。

仍然存在的实现约定（server 改动时需同步）：

- `foregroundCategory` 的进程名映射是客户端本地的粗分类，server 不应把它当权威。
- 托盘气泡通知一次只显示一条；同一轮拉到多条通知时，后一条会替换前一条的显示，
  但每条都已独立 ack，不会丢状态。server 侧若要严格控制并发投递，可用
  `targetDevice` 或降低 pending limit。
- ack 不携带设备标识：server 的通知状态不分设备。若将来支持多设备争抢同一通知，
  需要 server 在 ack 请求里增加设备字段。

## 测试与校验

```bash
cd clients/windows

go test ./...                     # 逻辑单测（Linux 可跑，Windows API 用接口 mock）
GOOS=windows go build ./...       # 交叉编译
GOOS=windows go vet ./...         # Windows 专用文件的类型检查
GOOS=windows GOARCH=arm64 go build ./...
```

单测覆盖：协议序列化（字段名/UTC/兼容解析）、进程名分类、spool 持久化/裁剪/损坏行、
自适应间隔与状态跳变、上报重试与永久错误丢弃、通知去重/ack 重试/点击回调、
采集聚合的部分失败与保守默认值；配置文件读写/权限/优先级、Store 的原子替换与订阅、
HTTP 客户端热替换；设置窗口的表单收集、校验、保存、恢复默认、取消、
连接测试结果处理、语言切换和启动失败回退。

Windows API 调用本身无法在容器里运行，所以采集层用
`IdleSensor / ForegroundSensor / LockSensor / FullscreenSensor / MediaSensor`
五个窄接口抽象，聚合逻辑全部可 mock 测试；Win32 细节集中在 `*_windows.go`。

## 目录

```
cmd/agw-agent/        入口、配置装配、优雅退出、-probe 自检
internal/config/      配置加载/校验、JSON 文件持久化、热更新 Store
internal/settings/    设置窗口：表单/校验/i18n/连接测试/布局 + Win32 实现
internal/protocol/    线协议类型与兼容解析
internal/category/    进程名 → work/communication/entertainment/other
internal/sensor/      采集接口 + 聚合逻辑 + Win32 实现
internal/spool/       本地断网缓存（JSON Lines）
internal/api/         HTTP 客户端与错误分类
internal/reporter/    自适应心跳、断网重传
internal/notify/      通知轮询、ack 状态机、托盘气泡实现
```

## 真机验证清单（容器无法覆盖）

设置窗口的窗口过程、控件创建和 Win32 调用只能做编译级验证，
以下部分必须在真机 Windows 上跑一次确认：

- 视觉布局：控件是否重叠/截断，中英文长文案是否放得下；
- DPI：100% / 150% / 200% 缩放下的字号、窗口尺寸和清晰度（窗口不支持跨屏重新布局，
  拖到不同 DPI 的显示器后尺寸不会自动重算）；
- ComboBox：创建时用较大高度、随后缩回单行高度，依赖 Win32 保留下拉列表高度的行为；
- 托盘：启动时图标是否出现、左右键点击是否打开窗口、隐藏后再次点击是否能激活到前台
  （Windows 前台锁可能拒绝 `SetForegroundWindow`，此时只会闪烁任务栏）；
- 键盘导航（`IsDialogMessage` 的 Tab / Enter）和密码框遮罩；
- 保存后 `%APPDATA%\attention-gateway\config.json` 的实际内容与权限，
  以及保存后上报/轮询是否真的用了新值；
- 关闭窗口隐藏、退出时托盘图标清理。
