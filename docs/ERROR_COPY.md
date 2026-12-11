# 统一错误文案层

目标：用户主界面只看到「发生了什么 + 下一步做什么」；底层异常、HTTP body、SQLite 细节、Go/Java 堆栈只进入诊断区或服务端/客户端日志。

三端不共享实现语言，但共享同一组 **canonical error kind**：

`bad_url / dns / connection_refused / timeout / unauthorized / tls / server / storage / network / contract`

- Android：`clients/android/core/.../GatewayError.kt` 负责分类，app 层用 Android string resource 做中英文文案。
- Windows：`clients/windows/internal/api/errors.go` 负责分类，settings 层用 `MsgErr*` 做中英文文案。
- WebUI：`server/internal/webui/assets/errors.js` 负责分类，`i18n.js` 做中英文文案。
- Server：SQLite 错误对外只暴露稳定机器码 `storage_unavailable`（HTTP 503），不泄露原始 SQLite 错误。

## 对照表

| 技术错误 | canonical kind | 用户文案语义 | 下一步建议 |
|---|---|---|---|
| 地址为空、缺 host、端口非法、非 http/https | `bad_url` | 网关地址无效 | 改成 `http://192.168.1.10:8787` 这样的地址 |
| DNS 解析失败 / `UnknownHostException` / `no such host` | `dns` | 无法解析网关主机名 | 检查 IP/主机名、DNS、VPN；局域网建议先用 IP |
| TCP `ECONNREFUSED` / connection refused | `connection_refused` | 网关主机拒绝连接 | 确认 server 已启动，检查端口、防火墙、监听地址 |
| connect/read/call timeout、HTTP 408/504 | `timeout` | 网关没有及时响应 | 检查网络、防火墙、server 负载；稍后再试 |
| HTTP 401/403 | `unauthorized` | 凭证不被接受 | 填设备凭证 `AGW_TOKEN`，不是 Agent MCP token |
| TLS handshake/certificate/x509 错误 | `tls` | 安全连接失败 | 可信局域网用 `http://`，或修复证书/主机名匹配 |
| HTTP 5xx（无更具体机器码） | `server` | 网关自身异常 | 查看 server 日志；可能在重启或依赖异常 |
| SQLite 错误（server 识别后返回 `storage_unavailable`） | `storage` | 网关数据库不可用 | 检查磁盘空间、数据库文件权限/损坏情况，然后重启网关 |
| 其他断网、reset、no route 等 IO 错误 | `network` | 网络连接失败 | 检查设备与网关是否同网、server 进程和网络稳定性 |
| 响应不是 gateway JSON/契约不符 | `contract` | 响应不像注意力网关 | 检查是否填错服务、端口或中间代理 |

## 平台边界

- **浏览器限制**：Fetch API 不会把 DNS、connection refused、TLS 的具体原因暴露给页面，WebUI 只能统一归为 `network`；文案中明确说明这一边界。HTTP 状态和 server 错误机器码仍可精确分类。
- **Android/Windows**：可以看到具体 socket/TLS 异常，因此能区分 `dns`、`connection_refused`、`timeout`、`tls`。
- **技术细节保留**：Android 诊断区仍显示底层上传错误；Windows 日志仍保留 Go error；server 日志仍保留 SQLite 原文。这些细节不进入主界面 toast/状态行。

## 文案验收标准

一条合格的主界面错误文案必须：

1. 用用户语言说明失败对象（网关/凭证/数据库），不是只给 `EOF`、`dial tcp`、堆栈或 `[object Object]`；
2. 给出至少一个可执行下一步；
3. 不泄露 token、完整内部路径或 SQL 细节；
4. 不把「地址/网络不通」误报成「凭证错误」——所以三端都先测免认证的 `/healthz`，再测带凭证的 `/api/v1/status`。
