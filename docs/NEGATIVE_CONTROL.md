# 负对照验证方法与本项目检查盘点

> 硬规则在根目录 `CONTRIBUTING.md`；本文件是方法论背景、案例与当前清单。

## 方法

一个绿色断言只证明「检查在某次运行中看见了它想看见的东西」。它**不能**证明问题不存在——除非你先证明这个检查在问题真的存在时会变红。

负对照就是补上这一半：**先故意造一个肯定有问题的场景，确认检查真的变红；再跑正常场景确认变绿。** 两半都成立，绿色才有含义。

判断一个检查是否需要负对照的提问方式：「如果被测对象完全坏掉/根本不存在，这条断言会以哪种方式失败？还是根本无从失败？」无从失败的断言就是空断言。

## 本项目的历史教训

1. **托盘死图标穿过全绿验证（PR #26 修复）**：`windows-verify.ps1` 的「退出后图标清理」断言按 `OwnerWindowAlive` 过滤图标。死图标的 owner 窗口必然已死，所以该过滤**结构上永远看不到残留**——这不是漏写了一行检查，而是断言的构造方式决定了它不可能失败。修复：live 阶段捕获图标的 `hwnd:uid` 精确键，退出后按键匹配、不区分 owner 存亡。
2. **「通知已展示」不证明渲染**：`delivered-notifications.json` 的 `shownAt` 只表示 `Shell_NotifyIcon(NIM_MODIFY)` 调用成功。Windows 是否真把 toast 画到屏幕上、用户是否真的能看到，是另一件事。本轮用截屏实证过 toast 真实渲染后，才把「点击」链路的验证建立在这个事实之上。

## 已经带负对照/故障注入的检查

| 检查 | 负对照机制 |
|---|---|
| `scripts/windows-notification-click-e2e.ps1` | 先发一条**不点击**的通知，断言 server 状态保持 `delivered` 不变 `read`——证明检查能区分点击与未点击；再发一条真实点击，断言变 `read` |
| `scripts/windows-tray-lifecycle.ps1` | 残留断言按 `hwnd:uid` 精确键匹配且不区分 owner 存亡（该方法本身已在 PR #26 用强杀/优雅退出对照实验验证过：强杀 residual=1，优雅退出 residual=0） |
| `scripts/windows-crash-recovery.ps1` | 直接制造故障：spool 半截写入硬杀、非法 config.json、截断 delivery store |
| `scripts/windows-lease-e2e.ps1` | 故障注入代理拦断 ack，制造租约过期场景 |
| `AGW_TEST_FAIL_NOTIFICATIONS=1` | 显式环境变量让系统弹窗失败，验证投递失败负例路径 |
| `scripts/check-contract-selftest.js` | 检查器自身的负对照：对干净副本逐条注入变异（DTO 改名/判定式反转/枚举删除/文件删除），要求每次都红；未变异基线必须绿，排除 harness 自身故障 |
| click-e2e 渲染断言（暗色内容断言） | 探测器负对照：安静桌面两连拍 diff < 0.02（实测 0）+ 运行前净化验证暗色占比 < 0.05（实测 0.0007）；正向实测暗色占比 0.368（阈值 0.2）。实跑接连抓到两个真问题并已修：①气球数十秒不消失、每托盘图标同时只显示一个且排队，单次截图会落进新旧气球交替的亚秒空窗；②**跨次运行残留气球污染 diff 基准图**（实证：污染运行的 pre 图暗色占比 0.3715 与带气球图几乎相同，diff 塌陷到 0.03）——因此断言从 diff 改为内容型暗色占比，不再依赖可能被污染的参照图；并加运行前净化（点击消除残留，实证点击后 0.386→0）与负对照气球的可验证 dismissal（不消失则诚实 FAIL）|
| `scripts/assertion-audit.js` | 工具自带 `--self-test`：坏 fixture 必须被抓、修复后写法必须不误报 |

## 六类薄弱检查的裁决与处置（2025-12 本轮）

逐条结论。「不可修」的意思是：缺口来自平台/静态检查的固有结构，不存在能把它变成硬断言的写法，只能靠其他层缓解并如实标注。

| # | 检查 | 裁决 | 处置 |
|---|---|---|---|
| 1 | `check-contract.js` 静态正则 | **可修（检查器自身的可信度）** | 新增 `scripts/check-contract-selftest.js`：git worktree 干净副本 + 逐条变异（server DTO 字段改名、Android 判定式反转、WebUI 枚举删除、整文件删除），要求检查器每次都红。首轮自测即钓出真空洞：`deviceDTO` 被 WebUI 消费（`deviceId`/`lastObservedAt`/`signal`）但从未进契约检查——已补 `sameSet` 钉死。剩余边界（见下）不可修：正则只证明模式存在，不证明运行时走到；同义改写可绕过。这是静态检查的固有边界 |
| 2 | tray-status-audit 不证明图标在**可见区**而非溢出区 | **不可修（结构性）** | 图标进可见区还是溢出区是 Windows shell 的策略决定，不是应用行为，应用无可遵守/违背的契约。探针两个区域都枚举，所以「已注册进通知区」是真断言；「用户肉眼可见」保持人工项 |
| 3 | confirmed delivery 不证明 toast 渲染 | **可修** | `windows-notification-click-e2e.ps1` 新增像素断言：toast 区域截图前后 diff 必须 > 0.08（实测 0.386），且探测器自带负对照——安静桌面基线 diff 必须 < 0.02（实测 0），证明探测器不是恒真。另有时序探针实证：toast 未出现阶段 diff 恒 0，若渲染缺失断言必红 |
| 4 | Docker container smoke 不证明 Windows 主机部署 | **不可修（结构性）** | 容器内没有 Windows 主机路径（服务安装、防火墙、shell 集成）。缓解已存在：`windows-release-smoke.ps1` 在真机覆盖部署路径。容器检查保持其原有命题不动 |
| 5 | Go 单测/`ui.Tester` 不覆盖 Win32 集成缝 | **不可修（结构性）** | 单测进程内没有真消息循环/真托盘/真 DPI。缓解已存在：真机脚本群（verify/lifecycle/click-e2e/status-audit）。缝隙诚实保留 |
| 6 | accessibility 像素断言不证明人眼可辨/读屏 | **不可修（结构性）** | 像素变化是机器命题，「可辨对比度」「Narrator 朗读」是感知命题，自动化无法闭环。保持人工清单（ACCESSIBILITY.md）|

## `windows-verify.ps1` 全断言负对照清单

11 条实质断言逐条分类。**「构造即健全」**指：失败对象必然使断言变红，无需外加故障注入——因为它们断言的是正向存在/结果，而不是「过滤后无残留」这类可能被过滤器吞掉的命题。

| 断言 | 负对照状态 |
|---|---|
| process starts and stays running | 构造即健全：进程起不来/退出则 `HasExited` 使断言红 |
| -show-settings opens the settings window | 构造即健全：窗口不出现则 `$window` 为 null |
| exposes server/token/device inputs | 构造即健全：输入框缺失则 count<3 |
| inputs accept automation edits | 构造即健全：写入失败则值不等 |
| Save button can be invoked | 构造即健全：`$invoked` 来自真实调用结果 |
| saving writes the expected config.json | 构造即健全：文件不写/内容错则轮询超时为 null。已知弱点：依赖前面断言链，不是独立检查——链断则跳过而非失败，但跳过发生时上游断言已经红了，不构成假绿 |
| closing hides window without exiting | 构造即健全 |
| notification area contains live tray icon | 构造即健全的**正向**用法：`OwnerWindowAlive` 用于检测存活是正确方向（PR #26 的空断言是把它用在残留检测上）。语义缝隙：count≥1 不排斥双图标——该命题由 `windows-tray-lifecycle.ps1` 的「恰好 1 个」断言覆盖 |
| right-clicking opens the tray menu | 构造即健全：菜单不弹则 null |
| tray menu Quit exits the process | 构造即健全 |
| tray icons are removed after process exit | **有真实负对照**：`hwnd:uid` 精确键匹配、不区分 owner 存亡；探针看见死图标的能力已在 PR #26 对照实验实证（强杀 residual=1 / 优雅退出 residual=0）|

结论：当前无空断言。唯一曾经空过的就是最后一条（PR #26 已修），它也是 `assertion-audit` R1 规则的直接来源。

## `scripts/assertion-audit.js`（断言体检工具）

对 `scripts/*.ps1` 做静态反查。**覆盖范围（诚实声明）**：

- **R1** 活性过滤的缺失断言（已泛化）：分两档——(a) owner 活性（`$_.Owner*(Alive|Responding)`/`OwnerWindowAlive`）：残留对象的 owner 按定义必死，喂给缺失断言即空断言，无条件抓；(b) 直接活性（`.IsAlive`/`.Responding`）：仅在残留/清理语境抓，因为非清理断言的失败对象通常是**活**的那个（如该退未退的进程），过滤器能放行它、断言健全，抓了就是误报。覆盖内联与变量赋值数据流两种形态，识别 `.Count -eq 0`/`.Count -lt 1`/`-eq $null`/`-not $x` 四种断言形状。**有意排除** `HasExited` 类进程过滤：进程退出断言的失败对象是仍在运行的进程，能通过过滤，断言可红——不健全的是另一种结构。fixture 自测全绿（含 PR #26 原 pattern、数据流变体、真实误报回归例、不该误报的负例；具体计数以 `node scripts/assertion-audit.js --self-test` 实际输出为准，不手写死）
- **R2** `Test-Path` 门控断言无失败 else：文件不出现时检查被静默跳过而非失败
- **R3** 空 catch 吞没（警告级）：轮询循环里合法，但永久性误配置与瞬时错误无法区分——逐条人工核对后记入清单

**明确不覆盖**：语义错误（语法对但意思错）、错误常量/状态、时序竞态、错误的 endpoint、正则无法表达的复杂控制流。**干净输出只表示「无已知空断言模式」，绝不表示「所有断言都有意义」。** 全覆盖的唯一机制仍是人工审查。

工具自带 `--self-test` 负对照：含已知坏 pattern 的 fixture 必须被抓，修复后的写法必须不被抓。规则抓不住自己的 fixture 就算工具自身失败。当前扫描结果以 `node scripts/assertion-audit.js` 实际输出为准（2025-12-15 采集：0 suspect；R3 警告逐条核对过，均在轮询循环或防御性 UIA 调用里，属合法用法，新增警告出现时需重新核对而非默认接受）。

## 仍然「只能证明看得见」的检查（未修项的当前状态）

见上方裁决表第 2/4/5/6 行。这些是结构性边界，不是缺陷清单——列出是为了让「绿色」的含义保持诚实。

## 写新检查时的要求

1. 先问「被测对象完全坏掉时这条断言怎么失败」。答不上来，就是空断言，重写。
2. 能被故障注入覆盖的路径，优先用故障注入做负对照，不要只跑正向。
3. 故障注入必须显式 opt-in（环境变量/专用测试进程），正常路径不得携带行为差异。
4. 负对照本身也要被验证：如果负对照场景没有如期变红，说明检查无效，这比正向失败更优先修。
