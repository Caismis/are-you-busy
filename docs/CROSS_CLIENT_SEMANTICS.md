# 跨端语义口径

目标：用户拿任意两个界面互相印证时，不会因为同一词在不同端含义不同而误判系统坏了。

先分清三个不同概念：

1. **连接/上报健康**：客户端最近能不能把数据交给 server。
2. **presence 参与判断**：server 做当前状态融合时，这台设备的信号是否有正权重。
3. **本地采集运行**：客户端采集服务是否活着。

三者相关但不等价：客户端连接正常不代表它一定参与判断；参与判断也不证明通知通道、浏览器 WebUI 或另一台设备正常。

## 1. 「在线 / 参与判断」的统一判定

新 server 的唯一权威数据源是 `GET /api/v1/status` 的 `deviceContributions`：

| 情况 | 统一判定 |
|---|---|
| `deviceContributions` 字段缺失 | 旧 server，参与度未知；不能当成「未参与」 |
| 字段存在，但没有本设备条目 | 未参与，原因是 server 没有可解释的本设备信号 |
| 有本设备条目且 `weight > 0` | 参与判断 |
| 有本设备条目且 `weight = 0` | 未参与，原因看 `contributionReason`（通常是 `stale_signal` 或 `invalid_signal`） |

`weight` 是 presence 引擎的**信号新鲜度权重 0–1**，不是归一化投票份额，也不是「这台设备占最终结论的百分比」。多台设备的权重相加可以超过 1；`supporting_signal` 也可能权重为正但不决定主状态。

`deviceContributions` 描述的是**信号推断层**的贡献。若最终 `source=explicit`（用户/Agent 主动状态或专注计时器覆盖了推断），这些字段仍说明实时信号原本如何参与推断；主动状态仍是最终结论的更高优先级来源。因此「参与」表示信号进入了 presence 推断证据集，不表示它能覆盖显式状态。

### 各端执行口径

| 端 | 当前判定 | 说明 |
|---|---|---|
| Server | 生成 `DeviceContribution.weight/reason` | `presence.Engine.Explain` 与状态融合使用同一次输入和同一套评估 |
| WebUI | 新 server：`c.weight > 0` | 设备计数和每台设备的 current/stale 徽标都走这个判定 |
| Windows | 新 server：`c.Supported && c.Present && c.Weight > 0` | 设置窗口显示完整 weight + reason；托盘显示紧凑 weight。`Supported` 用来区分旧 server 字段缺失 |
| Android | 新 server：有本机条目且 `weight > 0` | 诊断区显示完整 weight + reason；`supported` 用来区分旧 server 字段缺失，不能另用本地上报时间或自造阈值替代 |

Windows 文案必须显式区分：

- 权重为正：`本机参与判断 · 权重 N% · <reason>`
- 权重为 0：`你这台机器目前没有影响判断 · <reason>`
- 无本机条目：`你这台机器目前没有影响判断 · 网关没有本机信号`
- 旧 server：`旧版网关未提供解释`

这样 Windows 的「我正常上报」和 WebUI 的「是否参与」不会混成一个词。

## 2. 「连接状态」的语义边界

三端说的不是同一条链路，不能用同一个「在线」词盖过去。

| 端 | 展示的连接状态 | 它实际测量什么 | 它不表示什么 |
|---|---|---|---|
| WebUI | `Connected` / 连接失败 | 浏览器这次能否访问 server API | 不表示 Windows/Android 客户端在线，也不表示设备参与 presence 判断 |
| Windows 设置/托盘 | 未配置 / 等待首次通信 / 连不上网关 / 已连接但最近未上报 / 已连接上报正常 | 本机配置是否完整、最近一次 client→server 通信是否成功、信号上报是否超出本地节奏容忍窗口 | 不表示 server 一定采用本机信号做 presence 判断；那要看 contribution |
| Android 主界面 | 正在采集 / 已停止 | 前台采集服务是否运行、本地屏幕/队列/最近上传事实 | 不表示 server 融合结果；上传错误在诊断区，连接测试是手动探测 |
| Server 设备列表 | `lastObservedAt` | server 最近一次存储该设备观测的时间 | 不等于设备当前网络连通；断网补报会让 observed time 与到达时间不同 |

### Windows 五种状态的精确边界

| 状态 | 判定 |
|---|---|
| 未配置 | `serverURL/token/deviceID` 任一为空 |
| 等待首次通信 | 已配置，但启动后还没有任何通信结果 |
| 连不上网关 | 最近一次实际通信失败 |
| 已连接但最近未上报 | 通信成功，但最近一次成功信号上报超过 `max(1min, 2 × deepIdleInterval)` |
| 已连接，上报正常 | 通信成功且最近成功信号上报在上述窗口内 |

这里的「已连接」是**通信健康**，不是 presence 参与度。Windows 因而把贡献单独一行显示，不把两者合并。

### 为什么不能完全合并成一个状态

- WebUI 测量的是浏览器到 server；Windows 测量的是 Windows 进程到 server；Android 主状态首先测量本地采集服务。三条链路本来就可能独立失败。
- 用户在手机停止采集时，Windows 仍可正常参与判断；WebUI 也仍可连接 server。把它们合成一个「在线」必然是错的。
- 能统一的是措辞原则：每端必须说明状态对象（浏览器/server、Windows 通信、Android 采集、presence 参与），不能只写模糊的「在线」。

## 3. 信号过期阈值的使用位置

Server 的 presence 默认值：

| 信号年龄 | server 权重 |
|---|---|
| `age <= FreshWindow`（默认 90s） | `1.0` |
| `90s < age < StaleWindow`（默认 10min） | 从 `1.0` 线性衰减到 `0.2` |
| `age >= StaleWindow` | `0`，条目为 `stale_signal`，不参与推断 |

`StaleWindow` 还会限制推断状态的 `validUntil`，防止 server 把最后一次信号解释成永久有效。

### 三端有没有自己拍数字

| 端 | presence 展示用什么阈值 | 本地数字是否参与判定 |
|---|---|---|
| WebUI（新 server） | 不用本地阈值，直接用 `deviceContributions.weight` | 无 |
| WebUI（旧 server fallback） | 用 10 分钟估算；现在以 `serverTime/computedAt` 为参照，不用浏览器本地时钟 | 这是兼容性估算，UI 明确写「Older gateway / 网关版本较旧」，不能当成精确口径 |
| Windows contribution | 不用本地阈值，直接显示 server weight/reason | 无 |
| Windows 托盘「最近未上报」 | `max(1min, 2 × deepIdleInterval)` | 这是本地**上报健康**容忍窗口，不是 presence 过期阈值 |
| Android contribution | 不用本地阈值，直接显示 server weight/reason | 不能用心跳间隔自行判断参与 |
| Android 心跳 | 解锁 20s、锁屏 60s、熄屏 5min；稳定长用可降频，失败退避 | 这是采集/省电节奏，不是 presence 过期阈值 |

Android 的 `90s` usage-stats fallback、`10min` long-use threshold，以及 Windows 的通知 dedupe TTL、测试数据，都不是 presence 展示阈值，不能拿来解释「是否参与判断」。

### 为什么客户端正常节奏下权重可能低于 100%

Windows 深空闲默认 5 分钟上报一次；Android 熄屏默认 5 分钟心跳一次。此时信号年龄通常超过 90 秒但远小于 10 分钟，所以 server 权重会低于 100% 但仍为正。这是省电设计与新鲜度衰减的预期结果，不代表客户端坏掉。只有权重变成 0 或没有本机条目，才应说「未参与」。

## 4. 旧 server 的降级口径

`deviceContributions` 是 additive 字段。新旧混合时必须遵守：

1. 字段缺失 ≠ 空数组。
2. 字段缺失时，客户端可以继续显示连接/上报健康，但 presence 贡献必须说「未知/旧版网关未提供」或明确标注为估算。
3. 空数组或有条目但 `weight=0` 才能说「未参与」。
4. 不允许把旧 server 的缺失字段当成 weight 0，否则升级前的 server 会造成全员「未参与」的假象。

WebUI 为了兼容旧 server 保留 10 分钟估算，但文案明确是估算；Windows 选择显示「旧版网关未提供解释」。这是必要差异：WebUI 的设备列表本来就有 server 返回的 `lastObservedAt`，Windows 状态接口旧响应只有设备数，没有逐设备 observed time。强行让 Windows 估算反而会引入新的假精确。

## 5. 本轮审计发现与处理

| 发现 | 处理 |
|---|---|
| Windows 每 5 秒已经请求 `/api/v1/status`，但只取 `deviceCount`，直接丢弃 `deviceContributions` | 已改为解析并保留完整贡献解释 |
| Windows 无法区分旧 server 字段缺失和新 server 空数组 | 协议层增加 `HasDeviceContributions`；设置窗分别显示「旧版网关」和「未参与」 |
| Windows 没有向用户解释 weight/reason | 设置窗显示完整中英文案，托盘显示紧凑 weight，并保持 tooltip 128 UTF-16 单元上限 |
| WebUI 旧 server fallback 用浏览器本地时钟估算 10 分钟边界 | 已改为优先用同一响应里的 `serverTime/computedAt`，避免浏览器时钟偏差影响估算 |
| Windows 托盘「最近未上报」容易被误读成 server presence 过期 | 本文明确它是本地上报健康窗口 `max(1min, 2 × deepIdleInterval)`，不是 presence `StaleWindow` |
| Android contribution 初版用反向的 `weight <= 0` 表达未参与，对合法 0–1 权重等价但不是统一判定式 | 已改为显式 `weight > 0` 才算参与，零/负/异常值都不会误算成参与 |

## 5b. Windows 托盘图标的归属口径

Windows 客户端在 GUI 模式下**有且只有一个**托盘图标：MyGo 的状态图标。通知气泡挂在同一个图标上（Win32 气泡必须依附某个图标，挂在应用自己的状态图标上就不会产生第二个）。这不是单纯的去重，而是语义统一：通知区里任何「注意力网关」条目都是同一个东西——应用的实时状态入口，用户和屏幕阅读器都不需要在两个相似图标之间分辨用途。

唯一的例外是 `-no-gui` 或 GUI 事件循环不可用的后备路径：那种模式下没有 MyGo 托盘，独立的 Win32 后备通知器使用自己的静态图标，它是该模式下**唯一的**图标，两种图标不会同时存在。

退出清理口径：托盘菜单「退出」、`-quit` 优雅退出、卸载和覆盖升级都先销毁图标再结束进程；强制结束进程（任务管理器、断电、崩溃）无法执行任何清理，可能留下失效图标，这是 Windows 平台限制，见 `clients/windows/INSTALL.md`。自动化验证：`scripts/windows-tray-lifecycle.ps1`（需要交互式桌面会话）。

## 6. 验收规则

任何后续改动都必须满足：

1. 新 server 下三端提到「参与/未参与」时，判定式只能是有本机 `deviceContributions` 条目且 `weight > 0`。
2. `weight` 展示为 server 原值换算的百分比，不能归一化成投票份额。
3. `stale_signal`、`invalid_signal` 和缺失本机条目必须告诉用户「没有影响判断」及原因。
4. 客户端可以用自己的节奏判断「上报是否滞后」，但必须把它命名为连接/上报健康，不能命名为 presence 过期。
5. 旧 server 字段缺失时必须保持可用，且不能说成确定未参与。

## 7. reason 文本的语言口径（有意设计）

`status.reasons` 和 `deviceContributions[].contributionReason` 之外的解释性文本是 **server 生成的人类可读散文**：中文模板（如「demo 主动设置状态为 deep_focus」）内嵌用户/Agent 提交的自由文本（显式状态备注、前台应用名等）。三端必须遵守：

1. **原样显示**，不得解析、不得翻译、不得当作机器可读字段匹配字符串。
2. 中英混杂是**必然结果而非 bug**：即使 server 模板做了 i18n，内嵌的自由文本（应用名、用户备注）本来就不可能翻译。英文界面看到中文模板行、中文界面看到英文应用名，都是真实行为。
3. 这是有意取舍而非疏忽：正确的彻底解法是 server 输出结构化 reason（code + 参数）、客户端各自渲染本地化模板，但那要改 API 契约、三端渲染层和 MCP 输出，而内嵌自由文本依然无法翻译——对一个自用网关，收益不抵成本。若项目未来走向多用户分发，应重新评估这个决定。
