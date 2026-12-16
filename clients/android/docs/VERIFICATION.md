# Android 验收矩阵与可复现脚本

这份文档把原来散落在 `README.md` 和 `KEEP_ALIVE.md` 里的「必须真机验证」收敛成一张表。
原则：**能自动化的不再靠记忆；自动脚本覆盖不了的必须明说原因和真机步骤。**
可访问性验收单独收敛在 [ACCESSIBILITY.md](ACCESSIBILITY.md) 和 `scripts/android-accessibility-audit.sh`。

## 怎么跑

环境要求：Python 3.10+、adb（Android SDK platform-tools）、一台已连接的模拟器/手机、debuggable APK。
让脚本托管 server 时还需要 Go 工具链；没有 Go 可以传 `--server-url` 使用已有 server。

```bash
# 仓库根目录
(cd clients/android && ./gradlew assembleDebug)
./scripts/android-verify.sh --artifacts artifacts/android-verify
```

默认行为：

- 使用唯一一台已连接的 adb 设备；多设备时加 `--serial <serial>`。
- 自动编译并启动真实 Go server（自动选择空闲端口，也可用 `--port` 固定），模拟器里的应用通过 `10.0.2.2` 访问。
- 安装 debug APK、清应用数据、逐项点按/切换/滑动，最后输出每项 `PASS/FAIL/SKIP/MANUAL`。
- 截图、server 日志和 `android-verify-results.json` 都写到 `--artifacts` 目录。
- 完整通知时序测试会等 Android 的自然 60 秒轮询，并用 server 的显式 deep_focus 状态证明 normal 会被 breakpoint 门控。
  因为脚本故意不绕过这个省电节奏，完整跑一轮通常是十几分钟以上，具体取决于通知轮询对齐；调试脚本本身时可加 `--skip-breakpoint-wait` 跳过最后一项。
- stock emulator 默认会额外执行真实 `adb reboot` 恢复测试。精确 15 分钟锁屏 soak 也已自动化，但因墙钟成本和需要临时设置/清除测试 PIN，默认 SKIP；显式加 `--include-soak` 才运行。

物理手机跑法：托管 server 会优先用 `adb reverse` 让手机通过 `127.0.0.1` 访问电脑；如果用外部 server，手机能访问的网关地址必须显式传入，例如：

```bash
export AGW_TOKEN=<网关访问凭证>
./scripts/android-verify.sh \
  --server-url http://192.168.1.10:8787 \
  --app-server-url http://192.168.1.10:8787 \
  --external-server-is-test
```

`--external-server-is-test` 是强制确认：Android 验收会真实领取通知，未指定 targetDevice 的通知一旦被这台测试机确认，就不会再投递给你的常用设备。因此外部 gateway 必须是专用测试实例；要验收生产 gateway 本身请另开测试通知/测试设备，不要让脚本直接跑。

外部 server 模式下 token 必须从 `AGW_TOKEN`/`AGW_VERIFY_TOKEN` 环境变量读取，不能作为命令行参数传递；脚本也不能模拟「server 停机后恢复」和「领取后无 ACK 恢复」，对应两项会 SKIP；要跑完整端到端测试请让脚本托管 server。

## 深度可靠性负例

`android-verify.sh` 是行为验收矩阵；在此之上还有一套更深的故障注入脚本：

```bash
(cd clients/android && ./gradlew assembleDebug)
./scripts/android-reliability.sh --artifacts artifacts/android-reliability
```

它必须使用可 `adb root` 的 emulator 和脚本托管的真实 server，因为它要读写应用私有持久化文件、真实 `am force-stop`，并直接改 SQLite 制造租约/重复投递场景；因此不接受外部 server，也会拒绝 `--server-url`/`--app-server-url`（后者否则可能把 emulator 指到 live gateway）。它不绕过生产的 20 秒心跳/60 秒通知轮询 watermark，完整一轮通常是几分钟到十几分钟。每项输出 `PASS/FAIL`，日志和 `android-reliability-results.json` 写入 artifacts：

1. **force-stop 恢复**：先让通知真实展示并确认，再注入 server 重复投递；`am force-stop` 会清掉系统通知栏，所以第一次重投必须恢复展示一次，通知仍活着时的第二次重投必须被持久化去重 suppress。这里按用户要求显式重启服务来验证持久化恢复；这不声称 force-stop 后 Android 会自动复活应用（平台仍要求用户重新打开）。随后离线划掉通知，验证同一条 ACK 和杀进程前采集信号在第二次 force-stop/restart 后仍在 outbox，并由网络恢复回调送出。
2. **网络恢复 ACK 补发**：同时关闭 Wi-Fi/移动数据后真实划掉一条通知，确认 ACK 只留在本地 outbox 且 server 状态不变；先在 race 通知首次展示前伪造 exported launcher 的 read intent，断言没有有效点击 token 的 id 不会沉淀终态证据或 ACK；再注入 server 重入队并精确删除本地 dismissed ACK，确定性制造「ACK 永久丢失后的租约重投」。恢复网络后必须看到网络回调日志和持久化终态证据抑制重投日志，已划掉通知不得重弹，且客户端要补发 dismissed ACK 修正 server；第一阶段的 ACK 与下一条通知补拉要在 20 秒内完成，不能靠自然 60 秒轮询碰巧通过。
3. **持久化损坏自愈**：先断网让 outbox 真实积压至少一条 signal，再把 `files/outbox.json` 和 `shared_prefs/agw_delivered.xml` 都截成半截，重启后不崩溃、损坏 outbox 被隔离成 `.corrupt` 并重建，损坏的 SharedPreferences 由 Android 丢弃后重建；未确认通知不能靠本地缓存静默消失，必须由 server 租约重新投递并确认。
4. **去重边界**：真实展示三条边界通知；其中一条注入「最后一次领取未确认且 attempts 耗尽」，让 server 的真实租约恢复任务把它转成 `expired`，再模拟同 id 的迟到重复投递。随后注入 513 条持久化 id。容量 512 恢复时应只淘汰最旧一条：仍在缓存中的 expired id 和另一条不得重弹，最旧一条允许重投一次；伪造点开不得把它从通知栏清掉或沉淀证据；轮换 gateway token 后真实点开这条通知仍必须通过点击 token 持久化 read，最终缓存仍保持 512 条。

## 结果语义

- `PASS`：脚本实际观察到了预期行为，不只是编译通过。
- `FAIL`：行为缺失、状态不可解释，或脚本自身无法建立前置条件。失败都要处理，不允许当 flake 忽略。
- `SKIP`：用户显式跳过，或当前设备/外部 server 不支持安全执行该项（例如物理机切网络）。
- `MANUAL`：平台/硬件限制导致无法在这台设备自动判定；必须按下表真机验收。

## 自动化覆盖矩阵

| 原验证项 | 当前状态 | 复现方式 / 限制 |
|---|---|---|
| 未配置网关/凭证时不能开始采集 | 已自动化 | `unconfigured collection is blocked with guidance`：fresh install 显示未配置，拨开关后给下一步，服务不启动、开关复位 |
| 地址填错只报网络，不误报 token | 已自动化 | `wrong and correct gateway addresses are distinguished` |
| server 未启动时连接失败、按钮恢复 | 已自动化 | 同一项使用关闭端口模拟 server 未启动 |
| token 填错显示认证失败 HTTP 401/403 | 已自动化 | `wrong token is rejected with actionable error` |
| token 留空显示认证失败/必填提示 | 已自动化 | `blank token is rejected with actionable error` |
| 正常配置显示两段毫秒延迟 | 已自动化 | `wrong and correct gateway addresses are distinguished` 检查 `Connected` 结果 |
| 测试连接不卡 UI、连点不重复 | 已自动化 | `rapid-clicking test connection does not duplicate requests`（server 侧计数：单击基线 +1/+1，连点 5 次仍 +1/+1；负对照 `scripts/test_dedup_negative_control.sh` 变异去守卫后断言正确变红，2026-12-15 API 34 emulator 实跑） |
| 浅色/深色完整渲染 | 已自动化 | `light and dark main screens render`，产物 `01-light.png` / `02-dark.png` |
| 状态条固定不随内容滚动 | 已自动化 | `status bar remains fixed while content scrolls` |
| 触控目标 ≥48dp | 已自动化 | `touch targets are at least 48dp`；只测量完整可见控件，半屏裁剪节点不算小 |
| 状态色之外有文字 | 已自动化/人工复核 | 状态标题与保活状态均有文字；截图人工复核 |
| token 显示/隐藏 | 已自动化 | `access token masking toggle` |
| 保活项从系统设置返回后刷新 | 已自动化 | `keep-alive row refreshes after system settings return`（覆盖使用情况访问） |
| 最大字号不截断/错位 | 已自动化 | `maximum font keeps controls visible`，产物 `03-max-font.png` |
| 中文/英文首次启动与界面切换 | API 34 已自动化 | `per-app language switches completely`；Android 12 及以下兼容层仍需真机 |
| 切语言后通知/通道无残留 | 已自动化 | `notification channel names follow runtime language switch`（同一进程内 zh→en 全部 5 通道名跟随切换；2026-12-15 API 34 emulator 实跑）。**纠正此前错误认知**：通道名/描述同名重建即可更新（平台实证），只有 importance 锁定；残留根因是运行时切语言不重跑 ensureChannels，已修复 |
| token 杀进程后仍在 | 已自动化 | `token persists encrypted across process restart` |
| 旧版明文 token 自动迁移 | 已自动化 | `legacy plaintext token migrates encrypted` |
| token 不明文落盘、旧明文键删除 | 已自动化 | 同一项用 `run-as` 检查 debug APK 的 shared_prefs |
| 篡改加密文件不崩溃 | 已自动化 | `tampered token store recovers without crashing`；保持 XML 合法但破坏 ciphertext |
| 备份恢复/换机后密钥不匹配 | 平台限制 | 当前 `allowBackup=false`，不会发生系统备份恢复；换机需重新填 token |
| 关闭/重设锁屏密码导致 Keystore 失效 | 未自动化 | 需要真实锁屏凭据操作；预期不崩溃、可重填 |
| 前台服务与常驻通知 | 已自动化 | `collection starts foreground service and persistent notification` |
| 电池豁免、用量访问、通知状态 adb 可查 | 已自动化 | `battery/usage/notification states are adb-observable` |
| JobScheduler 看门狗已排程且生产路径可执行 | stock emulator 已自动化 | `JobScheduler watchdog is scheduled`；脚本用 `cmd jobscheduler run -f` 强制走同一 job，观察 `Last successful run`，并验证它能把已停止但采集开关仍为开的 SignalService 拉起；不等待自然 15 分钟。SignalService 是 `exported=false`，shell 不能停止它，所以该前置条件在 emulator 上用 `adb root` 建立；物理机该项 SKIP |
| `MY_PACKAGE_REPLACED` 后恢复 | 已自动化 | `MY_PACKAGE_REPLACED reinstall restores collection` |
| 固定签名 APK 跨重建覆盖安装保留数据 | 已自动化 | `scripts/test-android-selfuse-overwrite.sh`：两次独立构建、比较证书 digest、安装第一份、注入 `agw_delivered` 去重/用户动作数据、用第二份覆盖安装，断言数据与 `firstInstallTime` 不变；只允许 emulator |
| Android 显示 server 的真实 presence contribution | 已自动化 | `presence contribution uses server explanation`：等待 server `deviceContributions` 出现本机正 weight，再断言诊断区显示同百分比的本地化 weight/reason |
| SIGKILL 后恢复链路 | 已自动化 | `SIGKILLed process recovers through watchdog path`；只在可 root 的模拟器运行。为避免反复验收触发 Android 崩溃退避造成假失败，脚本会临时关闭该包的 service-restart-backoff 并在结束后恢复；组合断言 = 看门狗已排程 + 需要时强制跑该 job 能拉起服务，不等待自然 15 分钟 |
| 锁屏 15 分钟心跳继续 | stock emulator 已自动化 | 加 `--include-soak` 后执行 `15-minute locked-screen keep-alive soak`：脚本临时设置 PIN `0000`，确认 `asleep + deviceLocked=1`，15 分钟内持续观察前台服务并要求 server `lastSeenAt` 推进，最后清除 PIN。因墙钟成本默认 SKIP；物理机不自动改锁屏凭据 |
| 重启后自动恢复 | stock emulator 已自动化 | `phone reboot auto-recovery` 执行真实 `adb reboot`，等待 `sys.boot_completed=1` 后观察 `BootReceiver` 拉起前台服务；物理机出于安全 SKIP。OEM 是否放行 BOOT_COMPLETED 仍不能由 stock emulator 证明 |
| 最近任务划掉后恢复 | 手动/需区分语义 | 划掉不等于强杀；stock 上服务通常不死。若进程真被杀，看门狗最坏约 15 分钟，不是 2–3 分钟保证 |
| force-stop 后 ACK/采集信号持久化恢复 | 已自动化 | `scripts/android-reliability.sh` 的 `force-stop restart preserves signals/ACKs and persistent dedupe` |
| 断网划掉通知后的网络回调补发/补拉 | 已自动化 | `scripts/android-reliability.sh` 的 `network recovery callback replays offline ACK and pulls` |
| outbox/去重缓存半截文件自愈 | 已自动化 | `scripts/android-reliability.sh` 的 `corrupted outbox/cache self-heals without losing unconfirmed notification` |
| 过期后重复投递与 512 容量淘汰边界 | 已自动化 | `scripts/android-reliability.sh` 的 `delivered-id dedupe expiry and 512-capacity boundaries` |
| 正常通知展示并 ack delivered | 已自动化 | `E2E urgent delivery and user swipe dismissal` 的前半段同时检查系统通知栏 |
| 用户划掉通知后 ack dismissed | 已自动化 | 同一项实际展开通知栏并滑动 |
| 关闭通知权限后 failed/requeue，恢复权限后 delivered | 已自动化 | `E2E permission denial requeues and grant delivers` |
| 设备断网/重连不静默丢通知 | 已自动化 | `E2E device network reconnect does not lose notification`；在模拟器同时关闭/恢复 Wi-Fi 和移动数据。脚本先用 warmup 通知刷新 poll watermark，再离线划掉它并要求 dismissed ACK 留在本地 outbox；恢复后 20 秒内该 ACK 必须送达、下一条通知必须 delivered，因此验证的是网络恢复回调的补发/补拉，而不是碰巧等到自然轮询；`scripts/android-reliability.sh` 还会注入 server 重入队 + 本地删除 dismissed ACK，确定性制造「ACK 永久丢失后的租约重投」，断言持久化终态证据会抑制重弹并补发 ACK；物理机 SKIP 避免误伤用户网络 |
| server 停机/恢复不静默丢通知 | 已自动化 | `E2E server outage does not silently lose notification` |
| 领取后设备死亡/无任何 ACK | 已自动化 | `E2E claim-without-ACK recovery`；脚本用托管 server 数据库做故障注入，把一次 claim 回写成 `delivery_confirmed_at` 为空且超时，随后必须看到重新入队/再领取/客户端确认。server 另有真实 HTTP API 端到端测试覆盖达到最大 attempts 后 expired、终态边界和迟到 ACK 例外 |
| urgent 立即进入可投递 vs normal 等 breakpoint | 已自动化 | `E2E urgent immediate vs normal breakpoint`；用显式 deep_focus 关闭窗口，再用真实 Android 切应用打开 breakpoint。Android 拉取本身文档化为亮屏 60 秒一轮，所以“立即”指 server 侧不再等待 breakpoint，不承诺秒级 push |

## 国产 ROM / OEM 白名单：模拟器能证什么，不能证什么

API 34 stock emulator 已覆盖：

- 前台服务真的进入 `isForeground=true` 且常驻通知出现在系统通知栏；
- 电池优化豁免能用 `cmd deviceidle whitelist` 改变并被 `dumpsys/cmd deviceidle` 观察；
- 使用情况访问能用 `appops` 改变并被应用 `onResume` 正确刷新；
- 15 分钟 JobScheduler 看门狗已注册，强制执行能把停止的服务拉起；
- 覆盖安装触发 `MY_PACKAGE_REPLACED` 后服务恢复；
- root 杀掉进程后，`START_STICKY` 或已排程 watchdog 的强制生产路径能恢复服务（脚本结果会区分实际走的是哪条）；
- 真实 `adb reboot` 后 `BOOT_COMPLETED` 能拉起前台服务；
- 显式加 `--include-soak` 时，15 分钟 asleep+locked 状态下服务和心跳仍存活。

模拟器不能证明：

- 小米/华为/OPPO/vivo 是否允许 `BOOT_COMPLETED`；
- 厂商「自启动 / 后台运行 / 后台高耗电 / 应用速冻」白名单状态；
- 厂商设置页 ComponentName 是否仍存在、是否 exported；
- 厂商冻结策略下 JobScheduler 是否按时执行。

原因很具体：这些状态不在 Android 公开 API 或 stock `dumpsys` 里，厂商设置应用和私有数据库也不存在于模拟器。
`dumpsys package` 只能确认本应用的 `BootReceiver` 和 intent filter 已注册/启用，**不能**证明 OEM 白名单已允许自启动。
脚本因此把它命名为 `boot receiver can be inspected with dumpsys`，不把它误报成「自启动已开启」。

真机验收步骤（每台目标 ROM 都要做）：

1. 按 `KEEP_ALIVE.md` 对应厂商章节打开自启动、后台运行/高耗电、无限制省电。
2. 确认通知栏常驻通知存在，且用户不能划掉。
3. 锁屏 15 分钟，回主界面看最近采样/上报时间仍推进。
4. 重启手机，不解锁或不打开应用等待几分钟，再打开看服务是否恢复。
5. 最近任务划掉后重进：区分「服务仍在」和「进程真被系统回收后由看门狗恢复」；后者不要按 2–3 分钟硬断言，JobScheduler 周期本身最短 15 分钟。
6. 若失败，记录厂商、ROM 版本、具体菜单路径和哪个 ComponentName 打不开；不要只写「保活不行」。

## ComponentName 现状

`OemGuide.kt` 的小米、华为、OPPO、vivo 基础候选与公开维护的 AutoStarter 列表（`judemanutd/autostarter`）基本一致。
本次审查补进了几个已知的分版入口：荣耀独立后的 `com.hihonor.systemmanager`、ColorOS/Realme UI 的
`com.oplus.safe` / `com.realme.security`、以及旧 OxygenOS 的 `com.oneplus.security`。

一个明确不可当作通用入口的组件是 `com.oplus.battery/com.oplus.startupapp.view.StartupAppListActivity`：
公开 OnePlus/OPlus 真机报告显示它需要 `oplus.permission.OPLUS_COMPONENT_SAFE`，第三方应用直接跳转会 Permission Denial，
所以它被记录为已知边界而没有加入候选表。

除这个 permission-protected 入口外，本次没有发现候选表里的 ComponentName 已被可靠证据确认失效。这仍不等于真机可用：
厂商包不存在于模拟器，`resolveActivity` 无法在这里验证。发现具体 ROM 上打不开时，应按真机验收第 6 条记录并更新 `OemGuide.kt`。

## 仍不建议默认自动化的项目

- 物理手机真实关机/重启：会中断 adb 和测试宿主，且 OEM 差异正是要观察的对象。stock emulator 的真实重启已经自动化。
- 15 分钟/30 分钟待机 soak：stock emulator 的精确 15 分钟版本已可用 `--include-soak` 自动化，但不应塞进每次验收让开发者等待；30 分钟待机仍适合夜间任务。
- 物理机篡改 Keystore/锁屏凭据：会破坏测试机用户状态，属于高风险手动测试。`--include-soak` 只在 emulator 临时设置并清除 PIN `0000`。
- 厂商白名单：没有公开 API；任何 adb 探测都只能证明 receiver 注册，不能证明厂商许可。
