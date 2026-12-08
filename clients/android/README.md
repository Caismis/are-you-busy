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
│       ├── api/                 HTTP 端点常量、批量报文形状、pending 响应解析
│       └── time/                RFC3339 工具
├── app/                         Android 层（采集 / 服务 / 保活 / 通知 / UI）
│   └── src/main/java/com/attentiongateway/android/
│       ├── collect/             ScreenState / UsageStats / 麦克风 / 交互时刻 / 采集编排
│       ├── service/             前台服务、心跳循环、上报、通知投递、回执、看门狗广播
│       ├── keepalive/           电池优化、厂商自启动引导（含各 ROM 路径）、WorkManager 看门狗
│       ├── data/                设置、队列落盘、已投递缓存、依赖容器
│       ├── net/                 OkHttp 客户端
│       └── ui/                  主诊断面板 + 保活引导页
├── docs/KEEP_ALIVE.md           保活方案与各厂商设置路径（**重点阅读**）
└── gradle/libs.versions.toml    版本目录
```

为什么要拆 `:core`：分类规则、心跳策略、队列语义这些东西**最容易写错，也最容易测**。
把它们放在不依赖 Android 的模块里，`./gradlew :core:test` 在任意装了 JDK 17 的机器上就能跑，
不需要 Android SDK——这是这个项目里唯一能被真正验证的部分。

## 构建与测试

```bash
# 纯逻辑单测（不需要 Android SDK）
./gradlew :core:test

# Android 应用（需要 local.properties 指向 SDK，或设置 ANDROID_HOME）
./gradlew :app:assembleDebug
```

环境要求：JDK 17、Android SDK Platform 34 + Build-Tools 34.0.0、Gradle wrapper 已自带（8.9）。

当前状态（容器内实际执行过，没有真机/模拟器）：

- `:core`：**106 个 JVM 单测全部通过**（分类、心跳、聚合、队列、投递计划、协议、时间、
  连接测试判定、token 加密降级）。
- `:app`：`assembleDebug` 编译通过、产出 debug APK；**32 个单测通过**（厂商识别、地址归一化、
  连接结果判定、中英资源一致性）；`lintDebug` **0 warning 0 error**。
- **采集 / 保活 / 通知 / 加密 / 语言切换的真实行为必须在真机上验证**，
  清单见本文件末尾「必须真机验证」。

## 界面设计

主界面与保活页按 `docs/DESIGN.md` 实现，与 Windows 设置窗口、WebUI 共用一套设计语言，
但布局走 Material 3（单栏、控件在右、触控 ≥ 48dp）——统一的是配色、尺度、状态语义和四段结构。

```
状态条（常驻，不滚动）
├ 采集      开关 + 说明
├ 连接      网关地址 · 访问凭证 · 设备标识 · 测试连接
├ 保活      通知权限 / 使用情况访问 / 电池优化 / 自启动白名单，每项状态 + 操作
└ 诊断      前台应用 · 分类 · 连续时长 · 解锁次数 · 待传 · 最近上报 · 最近错误 · 清除投递记录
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

测试在协程里跑，不阻塞 UI；超时 6 秒（比心跳客户端的 15 秒短——用户点了按钮在等）。
用**待测试的**地址和 token，不读已保存的配置，方便先测再存。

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
       → 尝试批量发送（成功删除 / 网络失败退避 / 4xx 毒数据丢弃）
       → 按需拉 pending 通知 → 弹系统通知 → 入队 delivered ack
       → 按 HeartbeatPolicy 计算下次间隔（20s / 60s / 300s，失败指数退避）
```

- 亮屏解锁 20 秒一次；亮屏锁屏界面 60 秒；熄屏 5 分钟。
  同一应用连续在前台超过 10 分钟后自动降到 40 秒（状态稳定，没必要高频）。
- 屏幕亮/灭/解锁时额外触发一次即时采样，并在 3 秒后再补一次（解锁瞬间前台应用往往还没稳定）。
- 队列上限 1000 条 / 72 小时 TTL，超了丢最旧的；断网期间的信号会在恢复后补传。
- 通知拉取：亮屏 60 秒一轮，锁屏 5 分钟一轮。
- 通知固定使用 4 个通道（`agw_urgent/high/default/low`），通道重要性在创建时确定、之后不可改，
  所以优先级语义在 `core/notify/NotificationChannels.kt` 里一次定准。

## 协议不确定点（server 侧需要确认）

按 `docs/ARCHITECTURE.md` 实现，但**文档没写死**的地方都在代码注释里标了出来，汇总如下：

1. **`POST /api/v1/signals` 的批量形状**（`core/api/AgwProtocol.kt`）
   文档只说「支持批量」。客户端当前：1 条发单个对象（= 文档示例），多条发 JSON 数组。
   如果 server 只接受 `{"signals":[...]}` 包装，改 `SignalBatchShape.WRAPPED` 一个枚举即可。
2. **`pending` 响应包装**（`core/api/AgwProtocol.kt`）
   当前兼容裸数组、`notifications` / `items` / `data` / `results` 包装、单条对象。
   服务端若固定为单一形状，可以把多余分支删掉（测试里每种都有用例）。
3. **`ack` 请求体字段名**（`core/model/NotificationModels.kt`）
   路径里已有 `{id}`，报文里仍保留 `notificationId`（队列重传时的关联键），
   另有 `deviceId` / `action` / `at` / `error`。字段名若不同，只需改这一个 data class。
4. **扩展信号字段**：见上一节的 `foregroundDurationSeconds` / `unlocksLast15m` / `batteryPercent` / `charging`。
5. **`GET /api/v1/status`**：客户端暂未使用（UI 展示的是本地采集状态）。
   如果以后要在界面显示 server 融合结果，再补。

## 已知限制

- `fullscreen` 与 `cameraInUse` 恒为 `false`。前者需要遍历窗口/无障碍服务，后者没有公开 API；
  宁可上报 `false`（不可知）也不猜。
- `idleSeconds` 是事件近似，锁屏期间不会更新，解锁后会是「很久没动」直到第一次事件刷新——符合直觉。
- 前台应用采集依赖「使用情况访问」特殊权限，无法用运行时权限弹窗申请，用户必须在系统设置里开。
- 通知的「已读」由 MainActivity 在启动时补记（Android 10+ 禁止从广播启动界面）；
  「已划掉」由删通知广播记录。
- 未做多设备合并、未做通知合并摘要（`batch` 策略由 server 决定，客户端只展示）。
- 没有真机验证：所有 ROM 行为（尤其保活）以 `docs/KEEP_ALIVE.md` 的验证清单为准。

## 必须真机验证

容器里跑不了模拟器，下面这些只能靠真机确认（按优先级排序）：

**测试连接**
1. 地址填错（例如 `192.168.1.99`）→ 应显示「连不上服务器」，且**不**提示 token 问题。
2. server 没起 / 手机没连同一局域网 → 应在 6 秒内显示超时或连接失败，按钮恢复可点。
3. token 填错 → `/healthz` 通过、`/api/v1/status` 返回 401 → 显示「认证失败（HTTP 401）」。
4. token 留空但 server 开了鉴权 → 同样应显示 401，而不是笼统的网络错误。
5. 正常配置 → 显示两段毫秒延迟，数值合理（局域网通常 < 100 ms）。
6. 点击时界面不卡顿（协程在 IO 线程），连点不会重复发请求。

**界面（DESIGN.md 对齐）**
- 浅色 / 深色两套主题切换后，卡片描边、状态点、按钮底色是否都跟着变（尤其 `values-night/`）。
- 状态条在滚动时保持固定，长内容不会把它顶走。
- 所有可点元素（开关、按钮、输入框）触控高度 ≥ 48dp；开关在行尾，单手可达。
- 状态色之外都有文字：「采集中 / 已停止」「已豁免 / 未豁免」，色盲用户不丢信息。
- 「显示/隐藏」切换凭证后，光标位置不跳到开头。
- 保活四项从系统设置返回后，状态是否立即刷新（`onResume` 重建状态卡片）。
- 大字体（系统字号调到最大）时，设置行说明不截断、按钮不被挤变形。

**中英双语**
7. 系统语言为中文时首次启动 → 全中文；英文系统 → 全英文。
8. 在应用内切到 English → 界面、通知、系统设置里的应用名/通道名都变英文。
9. 切换后回到桌面再进入 → 语言保持（`AppCompatDelegate` 持久化）。
10. Android 12 及以下（per-app locale 走 AndroidX 兼容层）切换后是否立即生效、有无闪回。
11. 中文下收到通知 → 标题/正文是 server 给的原文，但通道名、「暂停采集」按钮等是中文。
12. 切语言后主界面状态条、分组标题、诊断项全部跟着变，不出现中英混排。

**token 加密**
13. 全新安装填 token → 杀掉进程重进，token 仍在。
14. 从旧版本升级（明文 token）→ token 自动迁移，`/data/data/.../shared_prefs/agw_settings.xml`
    里 **不再有** token 字段，`agw_secrets.xml` 里是密文。
15. 用 adb 篡改/删除 `agw_secrets.xml` 后启动 → 不崩溃，提示「Token 无法解密，已清除，请重新填写」。
16. 备份恢复 / 换机后启动 → 同上，不崩溃。
17. 关闭锁屏密码后重新设置（Keystore 失效场景）→ 不崩溃，可重填。

**保活**（详见 `docs/KEEP_ALIVE.md` 第 3 节）
18. 锁屏 15 分钟，采样时间戳是否继续走。
19. 重启手机后服务是否自启（考验厂商白名单）。
20. 最近任务划掉后 2–3 分钟是否复活（考验 WorkManager 看门狗）。

## 隐私

采集内容只发往用户自己配置的 server（局域网 HTTP，可用 bearer token）。
不做任何本地统计上报、不接入第三方 SDK、`allowBackup=false`（加密文件不会进系统备份，
也就不会出现「恢复到新机后密钥对不上」的情况）。

存储位置：
- server 地址、设备 id、开关、运行统计 → 普通 SharedPreferences（`agw_settings`），非秘密。
- **token → EncryptedSharedPreferences（`agw_secrets`），AES256_GCM + Keystore 主密钥。**
- token 只在 `Authorization: Bearer` 头里出现；界面输入框用密码样式，不显示明文。