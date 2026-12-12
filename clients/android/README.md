# attention-gateway · Android 客户端

个人注意力网关的手机端：采集「锁屏/亮屏 + 前台应用 + 使用频率」，按心跳上报给 server，
并把 server 决定投递的通知弹到通知栏。

**客户端不做忙碌判断。** 原始信号如实上报，`deep_focus / working / idle` 这类结论由 server 的
presence 引擎融合得出（见 `docs/ARCHITECTURE.md` 的「Agent Driven」原则）。客户端越权判断会
污染服务端结果，而且改规则就得发版。

## 模块结构

```
clients/android/
├── core/                        纯 Kotlin/JVM，不 import android.*
│   └── src/main/kotlin/com/attentiongateway/core/
│       ├── model/               协议模型（RawSignal / SignalPayload / PendingNotification / Ack）
│       ├── classify/            包名 → work/communication/entertainment/other，规则表可替换
│       ├── aggregate/           滑动窗口聚合：主力应用、解锁次数、连续使用时长
│       ├── heartbeat/           亮屏/锁屏/熄屏三档间隔 + 失败退避 + 抖动
│       ├── outbox/              本地缓存队列：容量、TTL、批量、退避、快照落盘
│       ├── notify/              优先级 → 通道映射、投递计划（过期/未到时间/已投递）
│       ├── api/                 HTTP 端点常量、批量报文形状、pending/status contribution 响应解析
│       └── time/                RFC3339 工具
├── app/                         Android 层（采集 / 服务 / 保活 / 通知 / UI）
│   └── src/main/java/com/attentiongateway/android/
│       ├── collect/             ScreenState / UsageStats / 麦克风 / 交互时刻 / 采集编排
│       ├── service/             前台服务、心跳循环、上报、通知投递、回执、看门狗广播
│       ├── keepalive/           电池优化、厂商自启动引导（含各 ROM 路径）、JobScheduler 看门狗
│       ├── data/                设置、队列落盘、已投递缓存、依赖容器
│       ├── net/                 OkHttp 客户端
│       └── ui/                  主诊断面板 + 保活引导页
├── docs/KEEP_ALIVE.md           保活方案与各厂商设置路径（**重点阅读**）
├── docs/ACCESSIBILITY.md        可访问性验收与人工项（对称于 Windows 审计）
└── gradle/libs.versions.toml    版本目录
```

为什么要拆 `:core`：分类规则、心跳策略、队列语义这些东西**最容易写错，也最容易测**。
把它们放在不依赖 Android 的模块里，`./gradlew :core:test` 在任意装了 JDK 17 的机器上就能跑，
不需要 Android SDK；Android 运行时行为再由 `scripts/android-verify.sh` / `scripts/android-reliability.sh` 在模拟器/真机上验证。

## 构建与测试

```bash
# 纯逻辑单测（不需要 Android SDK）
./gradlew :core:test

# Android 应用（需要 local.properties 指向 SDK，或设置 ANDROID_HOME）
./gradlew :app:assembleDebug

# 自用分发 APK（固定公开 debug 签名 + sha256；从仓库根目录运行）
./scripts/build-android-release.sh
```

环境要求：JDK 17、Android SDK Platform 34 + Build-Tools 34.0.0、Gradle wrapper 已自带（8.9）。
上面的 `./gradlew` 命令在 `clients/android/` 下运行；`scripts/build-android-release.sh` 从仓库根目录运行。

## 自用分发 APK 与签名

`scripts/build-android-release.sh` 产出的是 **debug variant 的自用分发包**，不是应用商店 release：

```bash
./scripts/build-android-release.sh artifacts/android-selfuse
# attention-gateway-android-selfuse-v<versionName>-vc<versionCode>.apk (+ .sha256)
```

为什么把 debug keystore 放进仓库：Android 默认 debug 签名由每台构建机生成。不同机器编译出的 APK 签名不同，
覆盖安装会被系统拒绝；用户一旦卸载重装，设置、outbox、已投递去重缓存都会丢。仓库里的
`keystore/selfuse-debug.keystore` 是**公开的固定 debug 签名**，任何机器构建出的自用 APK 都用同一证书，
因此可以互相覆盖安装。它不是秘密，也不能提供发布密钥的防伪意义。

升级时数据保留的条件：

- 包名相同（当前 debug 包名是 `com.attentiongateway.android.debug`）；
- 签名相同（即都来自这个固定 debug keystore）；
- 正常升级而不是卸载重装；`versionCode` 对外分发应保持递增；
- 设备未清除应用数据。项目 `allowBackup=false`，签名解决的是覆盖安装，不解决换机备份。

如果你之前装过某台机器临时生成的 debug APK，第一次迁移到固定签名包仍会被 Android 要求卸载旧包；
这一次数据丢失无法跨签名避免。之后的固定签名包之间覆盖安装会保留数据。

真正上架 / 对外正式发布时必须使用单独保管的私有 release key（或 Play App Signing），不要使用这个公开 keystore；
release 签名、压缩混淆、商店审核和版本策略是另一套发布工程。

当前状态：

- `:core`：**137 个 JVM 单测，136 通过、1 个仅在提供真实 server fixture 时运行的 skip**（分类、心跳、聚合、队列、投递计划、协议、时间、
  连接测试判定、统一错误分类、presence contribution 前向兼容解析、token 加密降级）。
- `:app`：`assembleDebug` 编译通过、产出 debug APK；**33 个 debug 单测通过**（厂商识别、地址归一化、
  连接结果判定、中英资源一致性）；`lintDebug` **0 warning 0 error**。
- API 34 模拟器 + 真实 Go server 的端到端验收已收敛到
  `docs/VERIFICATION.md`、仓库根目录 `scripts/android-verify.sh` 和深度负例脚本 `scripts/android-reliability.sh`。
  能自动验证的项由脚本输出 `PASS/FAIL`；stock emulator 已覆盖真实 reboot，精确 15 分钟锁屏 soak 可用 `--include-soak` 自动化。国产 ROM 白名单和物理机长时间待机仍必须按文档手动验。

## 界面设计

主界面与保活页按 `docs/DESIGN.md` 实现，与 Windows 设置窗口、WebUI 共用一套设计语言，
但布局走 Material 3（单栏、控件在右、触控 ≥ 48dp）——统一的是配色、尺度、状态语义和四段结构。

```
状态条（常驻，不滚动）
├ 采集      开关 + 说明
├ 连接      网关地址 · 访问凭证 · 设备标识 · 测试连接
├ 保活      通知权限 / 使用情况访问 / 电池优化 / 自启动白名单，每项状态 + 操作
└ 诊断      前台应用 · 分类 · 连续时长 · 解锁次数 · 待传 · 最近上报 · 本机对判断的影响 · 最近错误 · 清除投递记录
```

- 配色、字号、间距、圆角集中在 `res/values/colors.xml`、`dimens.xml`（深色在 `values-night/`）。
  强调色浅色 `#0F6CBD` / 深色 `#479EF5`；状态色只落在指示点和状态名上，不铺满卡片。
- 圆角：控件 6dp、卡片 8dp、对话框 12dp。卡片用「底 + 1dp 描边」，不叠阴影。
- 组件在 `ui/DesignSystem.kt`：状态条、卡片、设置行、只读字段、主/次按钮、开关、指示点。
- 危险操作（清除已投递记录）放在诊断分组最后，文字用危险色。

文案按 DESIGN.md「说人话、说影响」重写，例如：

| 旧 | 新 |
|---|---|
| 前台应用 / 分类 | 前台应用 / 应用分类（不在界面出现字段名） |
| 心跳 20s / 60s / 300s | 「亮屏时频繁上报，锁屏后每 5 分钟一次」 |
| — | 「不开的话只知道锁没锁屏，分不清你是在回工作消息还是在刷视频」 |
| 连不上服务器：Connection refused | 「连不上网关：…。请检查地址，并确认手机和网关在同一个网络。」 |

## 国际化（中英双语）

- `app/src/main/res/values/strings.xml` —— **英文**，默认语言。任何非中文系统都会回退到这里。
- `app/src/main/res/values-zh/strings.xml` —— 简体中文。

界面文案、屏幕状态、应用分类、时间描述、权限状态、OEM 保活步骤、通知通道名全部走资源，
代码里不再硬编码任何用户可见文字。

语言切换用 AndroidX **per-app language**（`AppCompatDelegate.setApplicationLocales`），
入口在主界面「语言」按钮，选项：跟随系统 / English / 简体中文。
它只影响本应用，Android 13+ 还会出现在系统的「应用语言」列表里。
`AgwApp.onCreate` 里会在任何 Activity 创建前同步一次，避免首帧闪回系统语言。

`StringResourceParityTest` 会强制中英键集合一致、占位符一致、英文资源里不残留中文——
少翻一个键不会报错，只会静默回退成英文，所以用测试兜住。

**已知限制**：通知通道的名称和重要性在**首次创建后**系统就不允许修改。
如果用户在中文下创建过通道、之后切到英文，系统设置里仍显示中文。
这是 Android 的既定行为；删掉重建会把用户自己调过的通道设置一起清掉，所以不做。

## 连接测试

主界面「测试连接」按钮，语义与 Windows 端（`clients/windows/internal/settings/tester.go`）一致：

1. `GET /healthz` —— **不带 token**，确认 server 活着；
2. `GET /api/v1/status` —— **带 token**，确认鉴权和 API 正常。

healthz 失败就不再测 status——避免把「地址写错了」显示成「token 错了」。
结果展示四段信息：成败、失败原因、HTTP 状态码、各自毫秒延迟。

判定逻辑在 core 的 `ConnectionTestResult.summary`（有单测覆盖全部分支）：
`BAD_URL` / `HEALTH_FAILED` / `UNAUTHORIZED` / `STATUS_BAD_STATUS` / `STATUS_FAILED` / `OK`。
401/403 单独归类为「认证失败」，因为这是最常见的配置错误。

底层异常在 core 的 `GatewayErrorClassifier` 中归一成跨端 canonical kind
（DNS、连接拒绝、超时、TLS、server、storage 等），UI 用 Android string resource 给中英文
「发生了什么 + 下一步」；原始异常只进日志/诊断。对照表见仓库根目录
[docs/ERROR_COPY.md](../../docs/ERROR_COPY.md)。

测试在协程里跑，不阻塞 UI；单次连接/读取超时 6 秒、单次调用上限 12 秒（比心跳客户端的 15 秒读取超时短——用户点了按钮在等），healthz 与 status 两步顺序执行。
主界面按钮使用**已保存的**地址和 token；「修改」对话框保存后，测的就是当前生效配置。

## token 加密存储

token 用 `androidx.security:security-crypto` 的 `EncryptedSharedPreferences`
（MasterKey 在 Android Keystore，AES256_GCM 加密值、AES256_SIV 加密键），
与普通设置分开存在 `agw_secrets` 文件里。

降级策略（`core/secret/SecretStore.kt`，有完整单测）：

| 情况 | 行为 |
|---|---|
| 正常 | 读写加密存储 |
| 旧版本残留明文 token | 一次性迁移进加密存储，**成功后立刻删明文** |
| 迁移写入失败 | 保留明文不删（宁可多试一次，不能丢用户 token） |
| 读取抛异常（密钥丢失 / 数据被篡改） | 吞掉异常、**清掉坏值**、返回空串，并标记 `tokenWasReset` |
| 主密钥损坏 | 删掉加密文件重建一次 |
| Keystore 完全不可用 | 降级为内存存储（本次运行可用，重启需重填），并记 error 日志 |
| 写入失败 | 返回 false，UI 提示「Token 无法安全保存」，不假装成功 |

读坏后主界面会弹一次提示（每个进程最多一次），让用户重新填。

## 采集了什么、从哪来、有什么限制

| `signals` 字段 | 来源 | 说明 / 限制 |
|---|---|---|
| `screenLocked` | `KeyguardManager.isKeyguardLocked` + `PowerManager.isInteractive` | 熄屏一律视为锁屏。核心二态，最稳的一路 |
| `screenOn` | `PowerManager.isInteractive` | 扩展字段（见下） |
| `idleSeconds` | 自建的「最后交互时刻」 | **近似值**：Android 没有 `GetLastInputInfo`，用亮屏/解锁/切应用事件代理 |
| `inputActive` | `idleSeconds < 60` | 阈值在 `InteractionTracker`，不含业务含义 |
| `foregroundApp` | `UsageStatsManager.queryEvents` 的最后 `ACTIVITY_RESUMED` | 需要「使用情况访问」权限；各 ROM 写入有数秒延迟 |
| `foregroundCategory` | 包名规则表（`classify/DefaultRules.kt`） | **只做粗分类**，精细判断由 server 融合 |
| `fullscreen` | — | 固定 `false`：没有可靠 API（见「已知限制」） |
| `micInUse` | `AudioManager.getActiveRecordingConfigurations` | 部分系统需要签名权限，读不到就 `false`（= 不可知，不是「没在用」） |
| `cameraInUse` | — | 固定 `false`：Android 无公开的全局相机占用查询 |
| `foregroundDurationSeconds` | 聚合器 | **扩展字段**，当前 app 连续在前台多久 |
| `unlocksLast15m` | 解锁历史 | **扩展字段**，使用频率的直接度量 |
| `batteryPercent` / `charging` | `BatteryManager` | **扩展字段**，供 server 判断低电时是否更保守 |

扩展字段（标 **扩展字段** 的）是 Android 端能拿到、对判断有用，但 `ARCHITECTURE.md` 里还没定义的。
全部可空，server 端即使不认识也不会报错。

## 上报与投递流程

```
每次心跳：
  采集 → 组装 RawSignal → 入队并落盘（先落盘再发，进程被杀不丢）
       → 尝试批量发送（成功删除 / 网络失败退避 / 契约错误或明确不可重试 4xx 毒数据丢弃）
       → 按需拉 pending 通知 → 弹系统通知 → 入队 delivered ack
       → 按 HeartbeatPolicy 计算下次间隔（20s / 60s / 300s，失败指数退避）
```

- 亮屏解锁 20 秒一次；亮屏锁屏界面 60 秒；熄屏 5 分钟。
  同一应用连续在前台超过 10 分钟后自动降到 40 秒（状态稳定，没必要高频）。
- 屏幕亮/灭/解锁时额外触发一次即时采样，并在 3 秒后再补一次（解锁瞬间前台应用往往还没稳定）。
- 队列上限 1000 条 / 72 小时 TTL，超了丢最旧的；断网期间的信号会在恢复后补传。
- 通知拉取：亮屏 60 秒一轮，锁屏/熄屏 5 分钟一轮。网络恢复或切换到新默认网络时，系统网络回调会额外拉一次；
  这是事件驱动的，不增加周期性耗电。server 的 `nextPollAfterSeconds` 当前刻意不驱动 Android 周期：
  server 默认建议 15/30 秒，照它执行会把亮屏请求频率提高约 2–4 倍，却只能减少最多几十秒投递延迟。
- 通知固定使用 4 个通道（`agw_urgent/high/default/low`），通道重要性在创建时确定、之后不可改，
  所以优先级语义在 `core/notify/NotificationChannels.kt` 里一次定准。

## 协议状态

以下关键契约已经用真实 Go server 验证过：

1. `POST /api/v1/signals`：1 条发单个对象，多条发 JSON 数组，server 均接受。
2. `GET /api/v1/notifications/pending`：server 返回 `notifications` 包装；客户端传 `limit` 防止一次领取超过展示计划容量。
3. `POST /api/v1/notifications/{id}/ack`：wire 字段是 **`state`**，不是早期文档里的 `action`；
   Android 端序列化用 `@SerialName("state")`，并兼容读取旧本地队列里的 `action`。
4. server 在 `pending` 领取时会先把通知标记为 `delivered` 并增加 `attempts`；
   `confirmed` 不是独立 lifecycle state，客户端确认事实由正交的 `deliveryConfirmedAt` 表示；
   ACK 输入里的 `failed` 也不是状态，只会让 server 退回 `queued` 重试或最终 `expired`。
   Android 展示失败必须回 `failed`，server 才会重新入队。权限或通道不可用时，客户端不会再把未进通知栏的通知确认成 delivered。
   如果 Android 在领取后崩溃、连 `delivered` ACK 都没发出，server 会在两分钟确认超时后重新入队。
   重复投递时，本地持久化缓存只在对应系统通知仍活着的时候抑制再次弹出并补确认 ACK；
   `force-stop` 会把应用通知从系统通知栏清掉，此时重投会恢复展示一次，否则 server 虽认为已确认、用户却什么都看不到。
   但如果本地已持久化 `read`/`dismissed` 用户动作，用户终态证据优先；即使 ACK 丢失、通知栏为空，server 因租约重投时也不会再把这条通知弹出来，并会补发同一个终态 ACK 修正 server 状态。终态证据不参与 512 容量淘汰；它只由真实用户动作产生，避免已处理通知因缓存淘汰或 ACK 丢失重弹。`MainActivity` 是 exported launcher，notification id extra 不可信，所以真实通知点击会带由本机随机秘密派生、按通知 id 计算的本地鉴权 token；没有有效 token 的伪造 read 会被丢弃；合法用户终态动作本身不参与 512 条 delivered 缓存淘汰。
5. ACK 入队后会立刻尝试 flush；失败后的周期性重试仍走本地省电退避，不像 Windows 那样把待确认 ACK 的下限压到 5 秒。
   这是有意取舍：手机锁屏时激进重试会耗电；server 租约会重新入队，重复投递会补确认，
   即使 attempts 先耗尽、或恢复重排队后 `expiresAt` 到期形成管理性 `expired`，迟到的 `delivered`/`read`/`dismissed` ACK 也能把状态修正回来，所以不会因 ACK 晚到而静默丢失。
   作为移动端更合适的优化，网络恢复/切换回调会把队列的下一次重试提前到当前时刻、立刻补发并强制拉一次通知；
   它只在系统报告新默认网络可用时触发，不清失败计数，也不增加无事件时的轮询。网络恢复时若真实 `dismissed` ACK 还没发出甚至已经丢失，租约重投也会被这条持久化终态证据抑制。
6. `GET /api/v1/status`：诊断区按通知轮询同一节奏读取 `deviceContributions`，只提取本设备的 `weight` / `contributionReason`。
   参与判断只按统一口径执行：有本机条目且 `weight > 0` 才算参与；`weight = 0` 或未找到本机条目都是未参与，不用本地上报时间或客户端自造阈值替代。
   该字段是 additive：旧 server 不返回时 UI 显示“参与度未知”，不是报错；新 server 返回空数组或没有本设备时显示“当前没有影响判断 · 网关没有可解释的本机信号”。
   reason/state 在客户端按字符串保留，server 未来新增枚举值不会让旧客户端解析崩溃；`weight=0` 会明确显示“当前没有影响判断”和排除原因。

仍属客户端扩展字段：`foregroundDurationSeconds` / `unlocksLast15m` / `batteryPercent` / `charging`。server 会把原始 payload 落库，但当前 presence 融合尚未使用它们。

## 已知限制

- `fullscreen` 与 `cameraInUse` 恒为 `false`。前者需要遍历窗口/无障碍服务，后者没有公开 API；
  宁可上报 `false`（不可知）也不猜。
- `idleSeconds` 是事件近似，锁屏期间不会更新，解锁后会是「很久没动」直到第一次事件刷新——符合直觉。
- 前台应用采集依赖「使用情况访问」特殊权限，无法用运行时权限弹窗申请，用户必须在系统设置里开。
- 通知的「已读」由 MainActivity 在启动时补记（Android 10+ 禁止从广播启动界面）；
  「已划掉」由删通知广播记录。
- 未做多设备合并、未做通知合并摘要（`batch` 策略由 server 决定，客户端只展示）。
- stock API 34 已覆盖的保活项见 `docs/VERIFICATION.md`（含真实 reboot；15 分钟锁屏 soak 用 `--include-soak` 运行）；国产 ROM 白名单仍以 `docs/KEEP_ALIVE.md` 的手动清单为准。

## 验收与真机验证

不要再维护散落的人工清单：统一看 `docs/VERIFICATION.md`。

```bash
(cd clients/android && ./gradlew assembleDebug)
./scripts/android-verify.sh --artifacts artifacts/android-verify
./scripts/android-reliability.sh --artifacts artifacts/android-reliability
./scripts/android-accessibility-audit.sh --artifacts artifacts/android-accessibility
./scripts/test-android-selfuse-overwrite.sh artifacts/android-selfuse-overwrite
```

`android-verify.sh` 覆盖：安装/启动、未配置连接时阻止采集、浅深色、固定状态条、连接测试、token 显示隐藏和加密落盘、最大字号、语言切换、
触控目标、前台服务、电池/用量/通知状态、JobScheduler 排程/强制执行、覆盖安装恢复、SIGKILL 恢复，
以及通知「正常投递、划掉、权限关闭/恢复、断网重连、server 停机/恢复、领取后无 ACK 恢复、urgent vs breakpoint」端到端状态；另断言诊断区显示的 presence contribution 与 server `deviceContributions` 中本机 weight/reason 一致。
stock emulator 还会真实 `adb reboot` 验证 BOOT_COMPLETED 恢复；`--include-soak` 会执行精确 15 分钟 asleep+locked soak。

`android-reliability.sh` 是更深的故障注入负例（需要可 root 的 emulator 和脚本托管 server）：真实 `am force-stop`
后恢复、断网划掉通知后的网络回调补发、截断 outbox/去重缓存后的自愈，以及过期后和 512 容量边界的持久化去重。

仍必须真机手动验的只有平台/硬件限制项：国产 ROM 白名单、物理机真实重启/长时间待机、Keystore 凭据变化。
为什么不能自动化、在真机上按什么步骤验，都在 `docs/VERIFICATION.md`。

## 隐私

采集内容只发往用户自己配置的 server（局域网 HTTP，可用 bearer token）。
不做任何本地统计上报、不接入第三方 SDK、`allowBackup=false`（加密文件不会进系统备份，
也就不会出现「恢复到新机后密钥对不上」的情况）。

存储位置：
- server 地址、设备 id、开关、运行统计 → 普通 SharedPreferences（`agw_settings`），非秘密。
- **token → EncryptedSharedPreferences（`agw_secrets`），AES256_GCM + Keystore 主密钥。**
- token 只在 `Authorization: Bearer` 头里出现；界面输入框用密码样式，不显示明文。