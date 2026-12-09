# Android 客户端保活方案（国产 ROM 重点）

> 结论先说：**没有任何代码能保证 Android 应用在国产 ROM 上一直活着。**
> 系统厂商把「谁能后台跑」做成了用户可见的开关，应用侧绕不过去。
> 所以这份文档的重点不是「怎么用代码对抗系统」，而是「代码做到哪一步 + 用户必须手动做什么 + 做完怎么验证」。

## 1. 三层机制，缺一层就漏

| 层 | 手段 | 代码位置 | 作用 | 失效场景 |
|---|---|---|---|---|
| 1 | 前台服务 + 常驻通知（`foregroundServiceType="dataSync"`） | `service/SignalService.kt` | 把进程标成「用户可见的运行中应用」，大幅降低被回收概率 | 用户手动强杀 / 厂商冻结后台 |
| 2 | 忽略电池优化（`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`） | `keepalive/KeepAliveManager.kt` | 唯一有公开 API 的「别杀我」豁免，脱离 Doze 的深度限制 | 没有自启动白名单时，开机后仍不会被拉起 |
| 3 | 厂商自启动白名单 + 后台运行许可 | `keepalive/OemGuide.kt` + `ui/KeepAliveActivity.kt` | 决定开机自启、划掉任务后能否复活、后台网络是否被掐 | 页面改名/被裁时只能靠文字步骤 |
| 兜底 | JobScheduler 15 分钟看门狗 | `keepalive/KeepAliveJobService.kt` | 服务被系统静默杀掉后尝试重新拉起 | 极致省电 / 深度睡眠下任务本身也不跑 |

三层都要开。只开前台服务：划掉任务后大概率死。只开白名单不开电池优化：待机几分钟后被冻结。

## 2. 各厂商设置路径

> 路径以 2024–2025 年主流版本为准。厂商改版很频繁，**应用内会同时给出文字步骤**（`OemGuide`），
> 因为硬编码的页面 ComponentName 随时可能失效。设置页打不开时会自动退回「应用详情页」。

### 小米 / Redmi / POCO（MIUI / HyperOS）

1. **自启动**：设置 → 应用设置 → 应用管理 → 注意力网关 → **自启动**：打开
   （旧版在：安全中心 → 应用管理 → 权限 → 自启动）
2. **省电策略**：同一页 → **省电策略** → 选「**无限制**」
   （默认「智能限制」会在夜间和熄屏一段时间后冻结后台，这是 MIUI 上最常见的原因）
3. **通知**：应用管理 → 注意力网关 → 通知管理 → 允许通知、允许横幅
4. **加锁**：最近任务界面把本应用卡片**下拉加锁**，防止一键清理带走
5. 关闭 设置 → 省电与电池 → **夜间省电 / 极致省电**

坑：MIUI 的「后台弹出界面」权限也要开，否则通知点开可能被系统拦。

### 华为 / 荣耀（EMUI / HarmonyOS / MagicOS）

1. **应用启动管理**：手机管家 → **应用启动管理** → 注意力网关 → **关闭「自动管理」**
   → 手动打开「**自启动**」「**关联启动**」「**后台活动**」三项
   ⚠️ 这是华为最容易漏的一步，自动管理模式下后台会被一刀切
2. **电池**：设置 → 电池 → 更多电池设置，确认没有对本应用的省电限制
3. **耗电详情**：设置 → 应用和服务 → 应用管理 → 注意力网关 → 耗电详情 → 允许后台活动
4. 最近任务界面下拉卡片加锁（部分版本没有）

### OPPO / realme / 一加（ColorOS / realme UI / OxygenOS）

1. **应用耗电管理**：设置 → 电池 → 应用耗电管理（或「更多设置」）→ 注意力网关
   → 允许**后台运行**、允许**自启动**
2. **自启动管理**：手机管家 → 权限隐私 → 自启动管理 → 允许注意力网关
3. **省电策略**：设置 → 应用管理 → 注意力网关 → 耗电管理 → 允许后台运行
4. realme / 一加：设置 → 电池 → 关闭「**睡眠待机优化**」

坑：ColorOS 的「**应用速冻**」会直接冻住后台，务必在本应用的耗电管理里关掉速冻。
另一个已知边界：公开 OnePlus/OPlus 真机报告里的 `com.oplus.battery/com.oplus.startupapp.view.StartupAppListActivity`
虽然存在，但需要 `oplus.permission.OPLUS_COMPONENT_SAFE`，第三方应用直接跳转会 Permission Denial；
因此应用内不把它当作可用入口，而是优先尝试 `com.oplus.safe` / `com.oplus.safecenter` / realme / 旧 OnePlus 的候选。

### vivo / iQOO（OriginOS / Funtouch OS）

1. **自启动**：i管家 → 应用管理 → 权限管理 → 自启动 → 打开注意力网关
2. **后台高耗电**：i管家 → 省电管理 → 后台高耗电 → 允许注意力网关
3. 设置 → 电池 → **后台耗电管理** → 允许后台高耗电
4. 设置 → 应用管理 → 权限 → 自启动：打开

坑：OriginOS 的「后台高耗电」开关只在 i 管家里有，系统设置里找不到。

### 三星（One UI）

1. 设置 → 电池 → **后台使用限制** → 把注意力网关加入「从不休眠的应用」
2. 设置 → 应用 → 注意力网关 → 电池 → **不受限制**

### 原生 Android / 其他

1. 系统设置 → 电池 → 电池优化 → 注意力网关 → **不优化**（应用内按钮会直接弹这个对话框）
2. 不长期开「省电模式」，它会限制后台网络

## 3. 怎么验证保活真的生效

### 3.1 API 34 模拟器已自动验证

仓库根目录的 `scripts/android-verify.sh` 会在 stock Android API 34 上验证：

| 项 | 脚本检查名 | 结论边界 |
|---|---|---|
| 前台服务 + 常驻通知 | `collection starts foreground service and persistent notification` | 证明服务确实 foreground，不是只看本地开关 |
| 电池优化豁免可观察 | `battery/usage/notification states are adb-observable` | 证明 stock Android 状态可查、应用能读 |
| 使用情况访问返回后刷新 | `keep-alive row refreshes after system settings return` | 证明 `onResume` 状态刷新 |
| JobScheduler 看门狗排程与执行 | `JobScheduler watchdog is scheduled` | 证明 15 分钟周期任务存在，并用 `cmd jobscheduler run -f` 走生产 job 验证它能拉起已停止的服务；不等待自然 15 分钟。因 SignalService 未导出，脚本在 emulator 上用 `adb root` 建立“服务停止但采集开关仍开”的前置状态 |
| 覆盖安装恢复 | `MY_PACKAGE_REPLACED reinstall restores collection` | 证明 receiver 逻辑和广播链路在 stock 上可用 |
| 进程被 SIGKILL 后恢复 | `SIGKILLed process recovers through watchdog path` | 脚本会临时关闭该包的 service-restart-backoff 避免重复测试造成假退避；先观察 START_STICKY，若系统不立即重建，强制执行已排程看门狗证明恢复链路。不证明 OEM 不冻结或 15 分钟一定准时 |
| 真实 reboot 后恢复 | `phone reboot auto-recovery` | 证明 stock Android 的 `BOOT_COMPLETED` 链路和前台服务重建可用；不证明 OEM 白名单放行 |
| 锁屏 15 分钟心跳继续 | `15-minute locked-screen keep-alive soak` | 加 `--include-soak` 才运行；临时设置/清除 emulator PIN `0000`，验证 asleep+deviceLocked 下服务和 server 心跳 15 分钟仍推进 |

完整矩阵在 `VERIFICATION.md`。

### 3.2 模拟器不能证明的部分

`dumpsys package` 可以看到 `BootReceiver` 注册和启用状态，但**看不到**小米/华为/OPPO/vivo 的自启动白名单。
原因很简单：白名单是厂商私有设置/私有数据库，stock emulator 没有这些系统应用，也没有公开 API 查询。
所以「receiver enabled」只能说明系统会按 Android 规则尝试发广播，不能说明国产 ROM 不拦截。

### 3.3 真机手动验收

按顺序做，任何一步失败都说明还没配好：

1. **通知栏**：必须能看到「注意力网关运行中」这条常驻通知，且不能划掉。
2. **锁屏放 15 分钟**再解锁，回主界面看「最近采样 / 最近上报」时间戳是否还在往前走
   （锁屏是 5 分钟一次心跳，15 分钟不动就明显异常）。
3. **最近任务里划掉应用**再重新打开：先区分两种结果——
   - 服务状态仍是「运行中」：说明划掉并没有杀死前台服务，这是最常见也最好的结果；
   - 服务确实被系统回收：stock Android 通常由 `START_STICKY` 很快拉起，JobScheduler 看门狗只是兜底，
     周期最短也是 **15 分钟**，不要把「2–3 分钟必复活」当成保证。
4. **重启手机**，不打开应用，等几分钟后打开：服务是否自动恢复运行（这一步真正考验自启动白名单）。
5. **插电 + 飞行模式 30 分钟**（模拟待机冻结），再看时间戳。
6. 失败时记录厂商、ROM 版本、Android 版本、具体菜单路径、哪一步失败；
   如果是应用内跳转失败，记录打不开的 ComponentName。只写「保活不行」无法修复。

如果第 4 步失败：自启动白名单没配好（或该 ROM 直接禁止非系统应用自启）。
如果第 5 步失败：省电策略没设成「无限制」，仍在被冻结。
如果时间戳在走但散步数据：看「最近错误」一项，通常是网络/token 问题，不是保活问题。

## 4. 明确做不到的事

这些不是没实现，是 Android 平台层面做不到，写在这里避免以后重复调查：

- **被「强制停止」（应用详情 → 强制停止）后自动恢复**：系统会清掉所有闹钟/任务/广播，
  只能用户手动再打开。所有国产 ROM 都一样。
- **监听系统杀进程事件**：没有这种回调，`onDestroy` 不保证被调用。
- **后台无限期运行**：Android 8+ 的后台执行限制是硬约束，前台服务也只是「允许」，不是「保证」。
- **绕过厂商省电策略**：没有公开 API，任何声称能绕过的方案都是在赌某个私有接口，随时失效。
- **厂商页面硬跳转长期有效**：`OemGuide` 里的 ComponentName 是尽力而为，改版即失效，文字步骤才是兜底。
- **用 adb 查询厂商自启动白名单**：stock `dumpsys package` 只能查 receiver 是否启用，查不到厂商私有白名单；脚本只能把 receiver 状态作为必要条件报告。

## 5. 升级 targetSdk 时要重新评估的点

- **Android 15（targetSdk 35）**：禁止从 `BOOT_COMPLETED` 启动 `dataSync` 类型前台服务。
  届时不能假设现在的 BOOT → 前台服务链路仍合法；需要重新评估 `specialUse` 类型、
  系统豁免条件，或改成先回传/提醒用户手动恢复。当前 targetSdk 34 不受影响。
- **Android 14（targetSdk 34）**：前台服务必须声明类型，已声明 `dataSync`；
  `FOREGROUND_SERVICE_DATA_SYNC` 权限也已声明。
- **Google Play 上架**：`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` 和 `PACKAGE_USAGE_STATS`
  都需要如实申报用途。本项目是自托管工具，不走商店分发，暂不受限。

## 6. 排障清单

| 现象 | 最可能原因 | 处理 |
|---|---|---|
| 通知栏没有常驻通知 | 服务没起来 / 启动时被限制 | 主界面点「启动采集」；检查通知权限 |
| 主界面显示「未运行」但通知还在 | 服务被系统 SIGKILL，通知残留 | 重启手机或用看门狗等 15 分钟；检查自启动 |
| 最近采样时间不更新 | 后台被冻结 | 开电池优化豁免 + 省电策略改「无限制」 |
| 前台应用一直是「未知」 | 没给使用情况访问权限 | 保活页第 ④ 项 |
| 收到通知但 server 侧没记录 | ack 发不出去 | 看队列「待回执」是否一直不降；检查网络/token |
| 通知重复弹 | ack 没送到 server，server 重发 | 已投递缓存能挡大部分；确认 token 正确 |