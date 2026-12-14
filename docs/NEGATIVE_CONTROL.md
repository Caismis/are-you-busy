# 负对照验证方法与本项目检查盘点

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

## 仍然「只能证明看得见」的检查（盘点，未全改）

按「绿色时不能排除什么」列出，供后续加强时参考：

1. **`scripts/check-contract.js`（静态契约检查）**：用正则证明源码里**存在**某个模式，不证明运行时行为。例如它证明 Android 用 `weight > 0`，但不证明该判断在运行时真的被走到；实现绕过正则（如同义改写后忘更新正则）时会静默失效。这是静态检查的固有边界，缓解方式是保持「断言引用的符号名与实现强绑定」并配合运行时端到端检查。
2. **`scripts/windows-tray-status-audit.ps1`**：证明 Explorer toolbar 里 tooltip 文本正确、状态迁移正确。不证明图标位于用户**可见**的通知区（溢出区的图标同样被枚举到）；也不证明图标的视觉渲染（形状是否可辨）。
3. **`scripts/windows-release-smoke.ps1` 的 confirmed delivery**：证明 agent 上报了 `shownAt` 且 server 确认。如上所述，`shownAt` 不证明 toast 真实渲染——渲染事实目前只有人工截屏证据（本仓库 `desktop-after-toast.png` 实验）和点击 e2e 的间接证据（点击命中的前提是有东西可点）。
4. **Docker container smoke**：证明容器内 server 行为正确，不证明 Windows 主机部署路径（服务安装、防火墙、路径差异）。
5. **Windows Go 单测 / `ui.Tester`**：证明渲染逻辑与状态机正确，不覆盖 Win32 集成层（托盘、消息循环、DPI），该边界已有真机脚本补充，但两层之间仍可能有缝隙（例如 reactive graph 线程约束这类只在真机并发下暴露的问题）。
6. **`windows-accessibility-audit.ps1` 焦点环像素断言**：证明聚焦后边框像素变化，不证明人眼可辨的对比度/观感；也不证明 Narrator/NVDA 真实朗读（已在 ACCESSIBILITY.md 人工清单中）。

## 写新检查时的要求

1. 先问「被测对象完全坏掉时这条断言怎么失败」。答不上来，就是空断言，重写。
2. 能被故障注入覆盖的路径，优先用故障注入做负对照，不要只跑正向。
3. 故障注入必须显式 opt-in（环境变量/专用测试进程），正常路径不得携带行为差异。
4. 负对照本身也要被验证：如果负对照场景没有如期变红，说明检查无效，这比正向失败更优先修。
