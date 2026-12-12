# 项目健康度总检

审计日期：2026-12-12  
审计基线：`main` commit `24dc3bc`（PR #21 合并后），并包含本轮直接修复。  
目的：诚实标出剩余风险，不用测试通过率证明「没有问题」。

## 0. 总结

这个项目目前适合**有基本运维能力的自托管使用者**：功能链路、状态机、迁移、三端验收和部署 smoke 都有真实验证。它不是可以无条件暴露到公网的服务。

剩余最高风险不是某段业务逻辑，而是部署与平台边界：

1. **HTTP bearer token 默认明文传输**：项目没有内置 TLS。局域网/反代/私有网络部署可接受；直接公网暴露不可接受。
2. **认证没有速率限制**：强随机 token 下风险可控，但弱 token 或公网暴露时可在线爆破。
3. **SQLite 与备份未加密**：磁盘、volume 备份、宿主机 root 都能读到通知正文、前台应用和消息正文。
4. **Windows / Android 的平台差异无法全部在 Linux CI 证明**：底层单测很厚，但真实 Windows 传感器/托盘、OEM Android 保活仍依赖对应平台验收。

本轮已直接修复的高价值问题：

| 问题 | 修复 | 证据 |
|---|---|---|
| Go 1.27.4 stdlib 有 6 个已知漏洞 | 三个 Go module 的 `go` directive 与 Docker build image 升到 `1.27.5` | `govulncheck -scan=module`：server、Windows、MCP client 均 `No vulnerabilities found` |
| MCP onboarding client 间接依赖 `x/sys v0.41.0` 有 Windows 漏洞 GO-2026-5024 | 升到 `v0.49.0` | 同上 |
| MCP SDK / jsonschema 落后 patch | 升到 `v1.9.1` / `v0.4.4` | `verify-server.sh` PASS，含 MCP audit/e2e |
| Android 使用 `security-crypto 1.1.0-alpha06` | 升到稳定版 `1.1.0` | Gradle release runtime 已解析到 `androidx.security:security-crypto:1.1.0` / `tink-android:1.8.0`；emulator 的加密 token 迁移、进程重启、篡改恢复检查 PASS |
| SQLite 主库/WAL/SHM 在普通 umask 下可能是 `0644` | server 与 `agw-agent` 凭证 CLI 启动即设 `umask 077`，`Open` 后再把现有文件收紧到 `0600` | `TestOpenRestrictsDatabaseFilePermissions` PASS；真实 server 运行中 `agw.db/-wal/-shm` 均实测 `0600`；容器 smoke 也断言 `0600` |
| 没有完整 v1 → 当前 schema 的用户数据保留测试 | 增加 seeded v1 fixture 全量迁移测试 | `TestMigrationV1ToCurrentPreservesUserData` PASS |
| Windows 畸形通知日志会写入 title | 改为只记录 `titleLength` | `TestMalformedNotificationLogDoesNotExposeTitle` PASS |
| README 最快启动默认绑定所有网卡 | 显式改为 `AGW_ADDR=127.0.0.1:8787` | 文档命令修正 |
| 版本号靠人肉对齐 server / Android / tag | 增加 `scripts/check-release-version.sh` | `v0.1.0` PASS，错误版本负例非零退出 |
| 可访问性审计脚本依赖「滚动 7 次后按钮恰好在下方」的位置巧合 | relaunch 回顶部后再向下扫描保活按钮 | 修复前实测 FAIL（按钮被越过后 `scroll_to_text` 只向下滚永远找不到），修复后 PASS |
| Android debug artifact 的 `versionName` 带 `-debug` 后缀，与文件名/tag 伪装不一致 | 移除 `versionNameSuffix`，`build-android-release.sh` 用 `aapt` 断言 APK 内真实元数据 | `aapt dump badging` 实测 `versionName='0.1.0'` 无后缀 |

## 1. 测试覆盖盲区

先有量化事实：server 内部包语句覆盖率为 `69.1%–82.3%`，Windows 内部包为 `72.5%–100%`；Android core 有 13 个测试文件 / 138 个 `@Test`，app 层有 4 个测试文件 / 33 个 `@Test`。这些数字只说明「语句被执行过」，不证明错误路径、时序、真实平台行为正确。server/Windows 的 `cmd/` 入口不计入这些覆盖率。

| 区域 | 风险 | 仍然缺什么 | 建议 |
|---|---:|---|---|
| server 启动与 CLI 入口 | 中 | `cmd/agw` / `cmd/agw-agent` 的非法时区、坏 DB 路径、端口占用、CLI 参数错误主要靠手工/部署文档；没有系统性的入口失败矩阵 | 补一个轻量 CLI 集成测试：非零退出码 + stderr 不含敏感值 |
| REST/输入边界 | 中 | 本轮补了 2 MiB body cap、单批 500/501 signals、未来时间 5 分钟 skew 精确边界，以及通知 title/body/metadata 超限拒绝；仍缺各 endpoint malformed payload 的完整 fuzz/矩阵化 | 继续补 table-driven 边界测试；不需要引入重型 fuzz 基础设施 |
| SQLite 故障注入 | 高 | 本轮补了损坏主库启动必须报错；磁盘满、WAL 损坏、只读文件系统、备份恢复到一半、迁移中途断电仍没有自动化模拟 | 断电/磁盘故障只能用文档化备份流程兜底；不要把 corrupt-db 测试扩展成虚假的全灾备证明 |
| 并发与多设备时序 | 中 | 已有通知 ACK/lease race、凭证并发、500 held notifications 扫描测试；但多设备同时写 signals、显式状态过期与 breakpoint tick 交错、presence 融合高频写入没有压力式 deterministic 测试 | 保留现有 e2e，补少量可控 clock 的竞争矩阵 |
| schema 迁移 | 中 | 本轮已补 v1 seeded fixture 到当前版本的数据保留测试；仍没有每个版本逐跳升级的 fixture 矩阵，也不能证明未来迁移永远不丢数据 | 每次新增 migration 必须同时增加旧 fixture；这是流程要求，不是一次性测试 |
| Windows 原生行为 | 高 | Linux CI 无法运行真实 Windows sensor、toast、UIA、托盘、安装后 release smoke。现有 Go 单测覆盖率高，但很多 Windows-only 实现靠 build tag 与 PowerShell 验收 | Windows 发布前必须跑 `windows-release-smoke.ps1` 与可访问性脚本；不要把 Linux 绿 CI 当 Windows 证明 |
| Android app 层服务内部 | 中 | core 层覆盖很厚，emulator harness 覆盖 30 项功能、5 项可靠性、7 项可访问性；但 app 层纯单测只有 33 个，进程重建后的部分 UI/service 分支主要靠 emulator 而不是可快速回归的 unit test | 不必追 100%；优先把权限拒绝、设置损坏、service restart intent 分支抽成可测逻辑 |
| Android OEM / 物理机差异 | 高 | emulator 不能证明小米/华为/OPPO 等 OEM 的自启动、后台限制、通知渠道行为。文档已把 OEM 白名单列为人工项 | 这是 Android 平台现实，不能用 emulator「修复」；只能在发布清单保留真机检查 |
| Android 加密存储异常 | 中 | `security-crypto` 正常路径有测试/实机使用；Android Keystore key 丢失、设备解锁状态变化、加密 prefs 损坏后的恢复路径没有自动化覆盖 | 至少人工验证一次「清除 keystore/换机恢复」文案路径；不能假设加密存储永远可读 |
| WebUI 浏览器行为 | 中 | `check-webui.js` 做静态/i18n 检查，first-run probe 用真实 Chrome 验证关键 DOM；但没有持续性的浏览器回归测试矩阵，也没有专门 XSS payload 集 | 增加最小 Playwright smoke 到 CI，覆盖错误 token、storage error、设备贡献渲染 |
| MCP onboarding helper | 中 | `scripts/mcp-onboarding-client` 没有任何 `_test.go`；它作为一次性接入工具主要靠 e2e 间接验证 | 补 URL/参数/错误响应单测即可，不需要完整 mock MCP protocol |
| 验证脚本自身 | 中 | 大量 Python/PowerShell harness 没有单元测试；已在 PR #14 修过物理机误操作、reverse 清理等边界，但仍可能漂移 | 继续把「会碰真实设备/网络」的脚本前置拒绝路径作为每次改动后的必跑负例 |

## 2. 依赖风险

### 2.1 检查方法与限制

本轮实际执行：

- Go：`govulncheck -scan=module` 分别扫描 server、Windows client、MCP onboarding client。
- Android/Maven：对 direct 与关键 transitive 包查询 OSV。
- 前端资产：无 npm runtime dependency；WebUI 是 vendored 静态 JS/CSS，不存在 `node_modules` 供应链树。
- Docker/CI：人工审计 base image 与 GitHub Actions 引用。

限制：`govulncheck -scan=module` 是模块级扫描，不证明 symbol 一定可达；OSV 对 AndroidX 的覆盖也不等于完整 Maven 生态审计。「0 vulnerabilities」只能读作「数据库未报告」，不能读作「绝对没有漏洞」。

### 2.2 已处理的漏洞

| 组件 | 原状态 | 处理 | 结果 |
|---|---|---|---|
| Go stdlib | `go1.27.4` 有 GO-2026-7052、7051、7049、7039、7038、7037 | server / Windows / MCP client 全部改为 `go 1.27.5` | 三个 module 扫描均 clean |
| `golang.org/x/sys` | MCP onboarding client 间接 `v0.41.0`，GO-2026-5024，Windows 平台 | 升到 `v0.49.0` | 扫描 clean |
| `androidx.security:security-crypto` | `1.1.0-alpha06` | 升到稳定 `1.1.0` | release runtime 已解析稳定版 |

### 2.3 依赖逐项结论

| 依赖 | 当前版本/形态 | 结论 | 动作 |
|---|---|---|---|
| Go toolchain | `1.27.5` | 当前扫描 clean | 保持；发布后继续跟踪 patch release |
| `modernc.org/sqlite` | `v1.64.0` | 活跃维护；纯 Go SQLite 是跨平台/Docker 简单性的核心依赖，不建议用标准库替代（标准库没有 SQLite） | 保留，升级前跑 store/migration/e2e |
| `github.com/modelcontextprotocol/go-sdk` | `v1.9.1` | 本轮升到最新 patch；无已知命中 | 保持 |
| `github.com/google/jsonschema-go` | `v0.4.4` | 本轮升到最新 patch；无已知命中 | 保持 |
| `github.com/google/uuid` | `v1.6.0` | 稳定、活跃；虽然能用 `crypto/rand` 手写 UUID，但没有收益，反而增加自维护代码 | 保留 |
| `github.com/egoist/mygo` | `v1.0.0-beta.6`；有更新 beta | **最大依赖风险**：Windows UI 核心框架仍是 beta；升级可能改变 UI/托盘/输入行为，Linux 上不能完整验证 | 不盲目升。下一次只能在 Windows 真机验收齐备时升级 |
| `golang.org/x/sys` | server/Windows/MCP client 已解析到 `v0.49.0` | 当前扫描 clean | 保持 |
| Android Gradle Plugin | `8.5.2` | Google 维护；无直接 CVE 命中，但版本偏旧。`compileSdk/targetSdk 34` 对自用可接受，但不是最新 Android 基线 | 不为了「新」而升；若未来要上架，必须重评估 AGP 与 targetSdk |
| Kotlin Android/plugin | `2.0.21` | 稳定但偏旧；升级会牵动 compose 外的 JVM/toolchain，不是本轮安全修复 | 维护窗口统一升级 |
| `kotlinx-serialization-json` | `1.7.3` | OSV 未报告漏洞 | 保留 |
| `kotlinx-coroutines-android` | `1.9.0` | OSV 未报告漏洞 | 保留 |
| `androidx.core:core-ktx` | `1.13.1` | OSV 未报告漏洞；不是最新 major/minor | 可例行升级，但必须跑 emulator harness |
| `androidx.appcompat:appcompat` | `1.7.0` | 用于 per-app locale 等兼容行为，不能用标准库替代 | 保留 |
| `androidx.lifecycle:*` | `2.8.6` | OSV 未报告漏洞 | 保留/例行升级 |
| `okhttp` / `okio` | `4.12.0` / `3.6.0` | OSV 未报告漏洞。理论上可用 `HttpURLConnection` 替代 OkHttp，但会重写重试/超时/TLS 细节，风险大于收益 | 保留；跟踪 4.x/5.x 安全公告 |
| `security-crypto` transitive `tink-android` / `gson` | `1.8.0` / `2.8.9` | OSV 未报告漏洞；版本偏旧但由 security-crypto 管理 | 不单独 pin 强行升级，避免和 security-crypto 兼容性错位 |
| `junit` | `4.13.2` | 仅 test dependency，不进 APK runtime | 保留 |
| WebUI runtime | 无外部 npm dependency | 前端供应链面较小；风险主要在自定义 JS 的 XSS/ escaping，而不是依赖树 | 继续禁止把未转义服务端字符串直接插入 HTML |
| Docker base images | `golang:1.27.5-bookworm` / `alpine:3.21` | Go 编译镜像已固定到包含本轮安全修复的 minor.patch；仍不是 digest pin，构建可复现性依赖上游 tag 稳定性 | 发布版可考虑 pin digest + 定期升级 |
| GitHub Actions | `actions/*@v4/v5`、`android-actions/setup-android@v4` | major tag 可变，存在供应链篡改理论风险；都是常用官方/社区 action | 若发布供应链要求提高，pin 到 commit SHA；本轮不把这当阻断项 |

结论：没有发现「肯定应该删除」的 runtime dependency。`mygo` beta 是最值得单独跟踪的依赖风险；AndroidX/Kotlin 偏旧是维护风险，不是当前漏洞证据。

## 3. 未处理技术债

精确搜索 `TODO` / `FIXME` / `HACK` / `XXX`：生产代码没有命中。这不等于没有债，真正的债如下：

| 债务 | 还要不要修 | 优先级 | 原因 |
|---|---|---:|---|
| 无内置 TLS / 安全反向代理模板 | 要 | 高 | bearer token 与通知内容都可能穿越网络；当前靠部署者自己加 HTTPS/VPN |
| bearer 认证无速率限制/锁定 | 要 | 高 | 公网或弱 token 场景可在线爆破；实现要小心不能影响 WebUI 正常并发轮询 |
| SQLite/备份静态未加密 | 要评估 | 高 | SQLCipher/加密 volume 会显著改变备份、升级和容器权限模型；不是小补丁 |
| notifications/messages/status snapshots 无保留期 | 要 | 中 | `raw_signals` 7 天清理，但通知正文、Agent mailbox、status snapshots 会长期增长并扩大隐私面 |
| Windows agent 日志无大小轮转 | 要 | 中 | 日志文件 `0600` 但可无限增长；LogNotifier debug 模式还可能记录通知正文 |
| Windows release smoke / native accessibility 不进 GitHub CI | 要 | 中 | CI runner/环境无法完整覆盖真实托盘、UIA、安装路径；至少需要在 release checklist 强制人工/Windows runner |
| Android emulator harness 不进 GitHub CI | 要 | 中 | 速度、稳定性、KVM 限制导致成本高；目前依靠本地/发布前验收 |
| Docker image 未 pin digest / Actions 未 pin SHA | 可选 | 中 | 提升供应链可复现性，但增加依赖维护成本 |
| server / Android / Windows 版本号不是单一来源 | 部分已修 | 中 | 本轮新增 `check-release-version.sh` 防漂移；更彻底方案是生成/注入统一版本 |
| Outbox 落盘在极端断电下未 fsync | 可选 | 低 | 进程死亡已用 atomic rename + 损坏自愈覆盖；整机断电语义成本较高 |
| 无 admin retention/export/delete UI | 未来产品需求 | 低/中 | 当前面向自用；但一旦多人长期使用，通知正文保留需要治理能力 |

## 4. 数据安全

### 4.1 SQLite 里到底有什么

数据库包含：

- 前台应用/平台/时间戳等原始 signals；
- 设备最后一次 payload；
- 通知 title/body/metadata、状态与投递历史；
- Agent mailbox 的 subject/body；
- Agent 凭证的 SHA-256 hash、agent metadata；
- 显式状态与专注计时。

这不是「只存状态枚举」的数据库；它能还原用户什么时候在什么应用里工作，以及通知正文。应视为敏感数据。

### 4.2 已验证的正面事实

- Agent token 是 `agw_agent_` 前缀的 256-bit 随机 token；数据库只存 SHA-256 hex，不存明文；比较使用 constant-time。凭证测试覆盖 hash-only、bad token、并发认证。
- 本轮将 SQLite 主库、`-wal`、`-shm` 权限收紧为 `0600`；测试 PASS。
- Android token 使用 `EncryptedSharedPreferences` / MasterKey 路径，不是普通 SharedPreferences 明文。
- Windows config/log 创建权限为 `0600`，config 目录为 `0700`。
- server 日志与 API 错误响应不应该包含 bearer token；SQLite 错误细节只进日志不进响应。
- `docker-compose.yml` 对容器日志有 `10m x 3` 限制。
- 本轮修掉了 Windows 畸形通知日志写入 title 的问题。

### 4.3 仍然真实存在的泄漏面

| 风险 | 等级 | 说明 |
|---|---:|---|
| 明文 HTTP | 高 | bearer token、通知正文、signals 都可能在 LAN 被同网段被动观察。必须靠 HTTPS 反代、VPN/WireGuard/Tailscale 或可信私有网络。 |
| 无认证速率限制 | 高 | 强 token 下实际风险低，但弱 token/公网暴露会放大风险。 |
| SQLite/备份未加密 | 高 | volume backup、宿主机 root、误拷贝的 tar.gz 都包含完整敏感历史。备份文件必须当数据库本身一样保护。 |
| Docker 默认发布端口到 LAN | 中 | 这是自托管功能需要，但如果没有强 token/TLS，就不是安全默认。README local dev 已改 loopback，compose 部署仍需运维者显式理解边界。 |
| Windows debug `LogNotifier` | 中 | 非 Windows/debug 路径会故意打印通知 title/body，便于开发；不能把这个模式当成隐私安全模式。正常 Windows toast 路径不是这个行为。 |
| Windows agent log 无轮转 | 中 | 长期运行会积累诊断数据并占磁盘；当前内容多为 id/state/error，不是 token，但不能保证未来不写入敏感细节。 |
| Android/Windows 本地 outbox/spool | 中 | 文件权限/沙箱提供基本保护，但内容本身未额外加密；root/备份/调试镜像仍可读。 |
| WebUI token 存 localStorage | 中 | 同源 XSS 或恶意扩展可读。WebUI 当前对 server 字符串做 escaping，但这仍是浏览器 token 的固有风险。 |
| `agw-agent issue` 输出明文 token | 低/中 | 这是设计上的一次性凭证交付；shell history、CI log、聊天粘贴都会造成泄漏。文档已要求立即保存/不要提交。 |

## 5. 升级路径与数据保留

当前机制是可靠的，但有明确边界：

正面事实：

- migration 是 append-only，当前到 v5；不会在原地改写历史 migration。
- 每个 migration 在事务内执行并推进 `PRAGMA user_version`。
- 数据库版本比 server 支持的版本更新时，server 拒绝启动，不会强行降级或猜 schema。
- 已有 `TestMigrationsAreIdempotent`、v2→v3 专项 fixture、本轮新增 v1→当前版本 seeded fixture，验证 raw signals/devices/status snapshots/notifications/agents/messages 的用户数据仍可读。

边界：

- **不支持 downgrade**：新版本升级过 DB 后，旧 server 会拒绝启动。回滚必须恢复升级前 volume 备份。
- **migration 中途断电没有被证明**：SQLite 事务能降低半迁移概率，但不能替代备份。
- **未来 migration 不会自动安全**：每次新增 migration 都必须增加旧版本 fixture 和数据保留断言；否则「append-only」只是形式，不证明数据语义保留。
- 运行中直接复制 `agw.db` 不是可靠备份，因为 WAL 里可能有未合并数据。正确流程是停 server 后备份整个 volume，见 `docs/DEPLOYMENT.md`。

## 6. 发布前必须接受的现实

如果满足以下部署条件，我认为当前项目可以交付自用/小团队 beta：

- 使用强随机 `AGW_TOKEN`；
- 不直接公网暴露，或前面有 HTTPS/VPN/私有网络边界；
- 备份文件按敏感数据保护；
- Windows 发布 zip 在真实 Windows 上跑 release smoke；
- Android 至少在一台目标用户真实设备上验证通知权限、电池/OEM 白名单与覆盖升级。

如果要宣称「生产级多租户服务」，当前还不满足：缺 TLS 原生方案、认证限速、数据加密/retention/admin deletion、更系统的故障注入与供应链 pinning。
