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

- `:core`：**71 个 JVM 单测全部通过**（分类、心跳、聚合、队列、投递计划、协议、时间）。
- `:app`：`assembleDebug` 编译通过、产出 debug APK；`:app` 的 13 个纯逻辑单测通过；
  `lintDebug` 无 error（仅剩「电池优化权限涉及商店政策」「AGP/依赖有新版本」这类预期提示）。
- **采集 / 保活 / 通知的真实行为必须在真机上按 `docs/KEEP_ALIVE.md` 第 3 节的清单逐条验证**，
  尤其第 4 节列的 ROM 差异——这部分任何代码都替代不了。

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

## 隐私

采集内容只发往用户自己配置的 server（局域网 HTTP，可用 bearer token）。
不做任何本地统计上报、不接入第三方 SDK、`allowBackup=false`（token 不会进系统备份）。
server 地址与 token 存在本机 SharedPreferences，只在 `Authorization` 头里使用。