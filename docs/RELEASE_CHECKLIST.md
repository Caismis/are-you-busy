# 发布检查清单

这份清单是执行手册，不是宣传材料。任何一步失败都停止发布，先修复再从头跑受影响阶段。

本文命令按 Linux/macOS Bash 编写；Windows 专用步骤单独标明。`v0.1.0` 只是示例，实际发布时替换成目标版本。

## 1. 版本号规则

使用严格 SemVer git tag：`vMAJOR.MINOR.PATCH`，例如 `v0.2.0`。

- `PATCH`：兼容的 bug fix、文档、测试、内部重构。
- `MINOR`：向后兼容的新增 API 字段、新客户端能力、新验证脚本。
- `MAJOR`：破坏 REST/MCP/存储语义、要求客户端同步升级、或改变已发布部署安全边界。

版本面必须对齐：

| 位置 | 格式 | 说明 |
|---|---|---|
| git tag / GitHub Release | `v0.2.0` | 唯一对外版本名 |
| `server/internal/api/server.go` | `0.2.0` | 不带 `v` |
| Android `versionName` | `0.2.0` | 不带 `v` |
| Android `versionCode` | 单调递增整数 | 每次对外分发都必须增大；不能复用，否则覆盖安装/升级语义会坏 |
| Windows `VersionString` | 构建时注入完整 tag | `build-windows-release.ps1` 自动注入，不手改源码 |

在干净 checkout 上先改版本，再校验：

```bash
VERSION=v0.1.0
scripts/check-release-version.sh "$VERSION"
```

预期输出：

```text
PASS: release version v0.1.0 aligned (server=0.1.0 android=0.1.0 versionCode=1)
```

如果版本号改了但输出不是目标版本，停止；不要手改 artifact 文件名伪装版本。

## 2. 发版前验证

### 2.1 server 单元、竞态、集成验证

```bash
cd server
go test ./...
go test -race ./...
go vet ./...
go build ./...
cd ..
bash scripts/verify-server.sh
```

预期：所有 Go 命令 exit 0；最后一行是：

```text
PASS server verification chain
```

`verify-server.sh` 内部必须通过 53 项 MCP audit、9 项 revoke 检查和 streamable HTTP e2e。任何一行 `FAIL` 都不能发布。

### 2.2 Agent 从零接入验收

```bash
bash scripts/mcp-agent-onboarding.sh
```

预期：exit 0，当前输出：

```text
SUMMARY: 17 PASS, 0 FAIL
MCP agent onboarding acceptance passed.
```

这一步严格按 README 的构建、签发、MCP 配置、真实 Streamable HTTP 调用、撤销后 401 走一遍；不能只跑 server 单测替代。

### 2.3 协议契约与 WebUI 静态验收

```bash
node scripts/check-contract.js
node scripts/check-webui.js
```

预期：exit 0；contract 当前为 `21/21 PASS`，WebUI 输出 `PASS`。如果新增协议字段/页面文案，数量可以变，但必须没有 `FAIL`，并在 PR 中解释新增检查。

### 2.4 Windows 编译与单元验证

```bash
cd clients/windows
go test ./...
go test -race ./...
go vet ./...
mkdir -p dist
GOOS=windows GOARCH=amd64 go build -o dist/agw-agent-windows-amd64.exe ./cmd/agw-agent
GOOS=windows GOARCH=arm64 go build -o dist/agw-agent-windows-arm64.exe ./cmd/agw-agent
cd ../..
```

预期：全部 exit 0，两个 `.exe` 文件存在。Linux/macOS 上这一步只能证明可交叉编译和平台无关逻辑正确，**不能证明真实 Windows 行为**。

### 2.5 一键首次全流程验收

需要 Android SDK/emulator、Node、Chrome/Chromium：

```bash
bash scripts/e2e-first-run.sh
```

预期当前输出：

```text
SUMMARY: 13 PASS, 0 FAIL
```

这一步覆盖全新 DB/凭证、Agent 签发、Windows 侧接入（非 Windows 宿主用文档化 wire simulator）、Android 真 APK、通知 ACK、显式状态三端一致、撤销后 401。不能跳过。

### 2.6 Android 深度验收

先启动一个可用 emulator，然后：

```bash
VERSION=v0.1.0
bash scripts/build-android-release.sh artifacts/android-selfuse
APK="$(ls artifacts/android-selfuse/attention-gateway-android-selfuse-v${VERSION#v}-vc*.apk | head -n 1)"
test -f "$APK"
bash scripts/android-verify.sh --apk "$APK"
bash scripts/android-reliability.sh --apk "$APK"
bash scripts/android-accessibility-audit.sh --apk "$APK"
```

`build-android-release.sh` 会用 `aapt` 断言 APK 内的真实 `versionCode/versionName` 与源码一致，而不是只相信 artifact 文件名。

当前预期：

- `android-verify.sh`：`SUMMARY PASS=30 FAIL=0 SKIP=1 MANUAL=1`。SKIP 只应是未显式开启的 15 分钟 soak；MANUAL 只应是 OEM 白名单。
- `android-reliability.sh`：`SUMMARY PASS=5 FAIL=0 SKIP=0 MANUAL=0`。
- `android-accessibility-audit.sh`：`SUMMARY PASS=8 FAIL=0 SKIP=0 MANUAL=1`。MANUAL 只剩 TalkBack 实际语音/手势——朗读顺序本身已由 accessibility tree 断言自动化；发布前需要在真机人工听一遍发音与播报。

如果要跑完整 15 分钟锁屏 soak，第一项改用：

```bash
bash scripts/android-verify.sh --apk "$APK" --include-soak
```

此时预期变为 `SUMMARY PASS=31 FAIL=0 SKIP=0 MANUAL=1`。2026-12-12 已在最终 APK
`attention-gateway-android-selfuse-v0.1.0-vc1.apk`（API 34 emulator）实际执行一次并达到该结果：
15 分钟锁屏保活 soak PASS（灭屏+锁屏下 service 全程保持 foreground，server 侧 heartbeat 30 个采样持续推进）。
MANUAL 仍只有 OEM 白名单一项——它只能在小米/华为/OPPO/vivo 真机上验证，emulator 通过不等于真机通过。

### 2.7 Android 覆盖安装数据保留验收

```bash
bash scripts/test-android-selfuse-overwrite.sh
```

预期：exit 0，输出 PASS；证据必须包括两次独立构建 signer SHA-256 相同、覆盖安装后 `firstInstallTime` 不变、`lastUpdateTime` 更新、已确认通知去重数据仍存在。

### 2.8 server 容器镜像 smoke

```bash
VERSION=v0.1.0
scripts/release-server-smoke.sh "attention-gateway/agw:$VERSION"
```

预期：

```text
PASS: server image attention-gateway/agw:v0.1.0 healthy; auth, db permissions, issue/list/revoke smoke passed
```

脚本不会打印随机设备 token 或签发出来的 Agent token。它验证镜像构建、健康检查、未认证 401、认证 status、SQLite 文件 `0600`、Agent issue/list/revoke。

### 2.9 Windows zip 打包

需要 PowerShell。Linux/macOS 安装 PowerShell 7 后在 Bash 执行：

```bash
VERSION=v0.1.0
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/build-windows-release.ps1 \
  -Version "$VERSION" \
  -OutDir artifacts/windows-release
```

Windows PowerShell 等价命令：

```powershell
$VERSION = 'v0.1.0'
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-windows-release.ps1 `
  -Version $VERSION `
  -OutDir artifacts\windows-release
```

预期：生成 `artifacts/windows-release/agw-agent-windows-v0.1.0.zip` 和 `.sha256`；zip 内至少有：

- `agw-agent-windows-amd64.exe`
- `agw-agent-windows-arm64.exe`
- `README.txt`
- `install.ps1`

校验 checksum：

```bash
cd artifacts/windows-release
sha256sum -c agw-agent-windows-v0.1.0.zip.sha256
cd ../..
```

预期：`OK`。

### 2.10 Windows 真机验收（发布阻断项）

以下命令必须在真实 Windows 主机跑，Linux/macOS 绿不能替代。先构建 server Windows exe：

```powershell
cd server
$env:GOOS='windows'; $env:GOARCH='amd64'
go build -o dist\agw-windows-amd64.exe .\cmd\agw
Remove-Item Env:\GOOS, Env:\GOARCH
cd ..
```

然后运行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-release-smoke.ps1 `
  -ZipPath .\artifacts\windows-release\agw-agent-windows-v0.1.0.zip `
  -ServerExe .\server\dist\agw-windows-amd64.exe

powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-verify.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-crash-recovery.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-lease-e2e.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-accessibility-audit.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows-tray-status-audit.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\time-e2e.ps1
```

预期：每个脚本 exit 0，末尾没有 `FAIL`。这些脚本会临时操作当前用户的 agent 配置/进程并尽量恢复；不要在正在生产使用的 Windows 主机上直接跑，使用测试机或测试 Windows 用户。

### 2.11 部署文档备份/恢复命令抽查

发布前至少跑通备份命令；恢复命令涉及删除 volume，应该用测试 compose project 跑，不要在生产 volume 上「练习」：

```bash
mkdir -p backups
PROJECT="${COMPOSE_PROJECT_NAME:-$(basename "$PWD")}"
docker compose stop agw
MSYS_NO_PATHCONV=1 docker run --rm --user root --entrypoint tar \
  -v "${PROJECT}_agw-data:/data:ro" \
  attention-gateway/agw:dev \
  czf - -C /data . > "backups/agw-data-pre-${VERSION}.tar.gz"
docker compose start agw
test -s "backups/agw-data-pre-${VERSION}.tar.gz"
```

预期：备份文件非空。恢复步骤必须与 `docs/DEPLOYMENT.md` 3.2 完全一致；恢复失败时停止发布。

建议在测试 compose project 上做一次完整恢复 drill（不要对生产 volume 练手）。下面是已实际跑通的最小验证序列；`backup-check` 只是测试 Agent 名：

```bash
export COMPOSE_PROJECT_NAME=agwrelcheck
export AGW_TOKEN=release-backup-token
export AGW_HOST_PORT=18787
export AGW_TZ=UTC

docker compose up -d --build
curl -fsS http://127.0.0.1:18787/healthz >/dev/null
docker compose exec -T agw /usr/local/bin/agw-agent issue backup-check \
  --db /data/agw.db --name BackupCheck --platform ci >/dev/null
docker compose stop agw

PROJECT=agwrelcheck
mkdir -p /tmp/agw-release-backup-check
MSYS_NO_PATHCONV=1 docker run --rm --user root --entrypoint tar \
  -v "${PROJECT}_agw-data:/data:ro" \
  attention-gateway/agw:dev \
  czf - -C /data . > /tmp/agw-release-backup-check/agw-data.tar.gz
test -s /tmp/agw-release-backup-check/agw-data.tar.gz

docker compose down
docker volume rm "${PROJECT}_agw-data"
docker volume create "${PROJECT}_agw-data"
MSYS_NO_PATHCONV=1 docker run --rm -i --user root --entrypoint tar \
  -v "${PROJECT}_agw-data:/data" \
  attention-gateway/agw:dev \
  xzf - -C /data < /tmp/agw-release-backup-check/agw-data.tar.gz

docker compose up -d
docker compose exec -T agw /usr/local/bin/agw-agent list --db /data/agw.db | grep -q backup-check
docker compose down -v
```

预期：最后 `grep` 能找到 `backup-check`，全序列 exit 0。这证明 backup/restore 保留 SQLite 数据；它不代表生产回滚可以不备份。

## 3. 打产物

完成上面全部验证后，在同一个干净 commit 上产出：

1. server 容器镜像：`attention-gateway/agw:vX.Y.Z`，由 `scripts/release-server-smoke.sh` 构建并 smoke。
2. Windows zip：`artifacts/windows-release/agw-agent-windows-vX.Y.Z.zip` + `.sha256`。
3. Android APK：`artifacts/android-selfuse/attention-gateway-android-selfuse-vX.Y.Z-vc<N>.apk` + `.sha256`。

Android signer digest 应继续使用公开自用 debug 签名；当前 signer SHA-256 是：

```text
18800cbe6ed1ea5e701ea8ff38bb23dfbba8078a0e3837369c4a119a5aaf28ae
```

如果 digest 变了，说明签名配置被破坏，不能发布为可覆盖升级包。

## 4. 发布

确认工作树干净且所有验证对应同一个 commit：

```bash
git status --short
git rev-parse HEAD
```

打 tag 并推送：

```bash
VERSION=v0.1.0
git tag -a "$VERSION" -m "Release $VERSION"
git push origin "$VERSION"
```

如果用 GitHub Release，上传：

- Windows zip + `.sha256`
- Android APK + `.sha256`
- 发布说明中明确写：Android 是公开 debug 自用签名，不是应用商店发布签名；Windows zip 未做代码签名，SmartScreen 警告是预期边界。

不要把 `.env`、真实 `AGW_TOKEN`、Agent token、备份文件或数据库放入 release artifact。

## 5. 发版后冒烟

部署后 10 分钟内做：

```bash
curl -fsS http://127.0.0.1:8787/healthz
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8787/api/v1/status
curl -fsS -H "Authorization: Bearer $AGW_TOKEN" http://127.0.0.1:8787/api/v1/status >/dev/null
```

预期：healthz 200；无 token status 是 `401`；有 token status exit 0。

容器内凭证生命周期：

```bash
docker compose exec agw /usr/local/bin/agw-agent list --db /data/agw.db
```

预期：命令成功，已有 Agent 状态符合预期。不要在生产上随便 issue/revoke 测试凭证；如果需要，使用一次性名字并在验证后立即 revoke。

检查日志没有设备 token：

```bash
if docker compose logs --since=10m agw | grep -F "$AGW_TOKEN" >/dev/null; then
  echo 'FAIL token appeared in logs'
  exit 1
else
  echo 'PASS token not found in recent server logs'
fi
```

预期：PASS。注意这只检查最近日志，不证明历史上从未泄漏。

人工/客户端冒烟：

1. WebUI 能打开，输入 token 后看到当前状态与设备贡献。
2. Windows 客户端托盘 tooltip 显示连接状态；发一条 targeted urgent 通知能收到并 ACK。
3. Android 主界面显示连接成功与本机 contribution；发一条 targeted urgent 通知能收到。
4. 如果第一条通知失败，先看 `docs/DEPLOYMENT.md` 故障排查，不要直接重启-loop。

## 6. 回滚

### 6.1 server / Docker

数据库 migration 不支持 downgrade。回滚不是「启动旧镜像」这么简单：

1. 停止新版本：`docker compose stop agw`。
2. 按 `docs/DEPLOYMENT.md` 的恢复步骤恢复升级前 volume 备份。
3. checkout/部署旧 tag 对应的镜像或代码。
4. 启动后跑第 5 节冒烟。
5. 保留失败日志：`docker compose logs agw > agw-upgrade-failure.log`。

没有升级前备份时，不要承诺能无损回滚；只能保留新 schema 继续运行当前或更新版本。

### 6.2 Windows

Windows zip 不涉及集中数据库。卸载/停止新版后安装旧 zip 即可；本地 config/spool 设计为兼容读写。若 spool 损坏，agent 会按崩溃恢复逻辑隔离坏文件；如需手工删除，先备份原文件。

### 6.3 Android

Android 不允许保留数据的版本降级：低 `versionCode` APK 覆盖高版本会失败。所谓「回滚」通常只能是卸载重装并丢本机数据，或留在当前版本等待修复版。发布前因此必须跑覆盖安装数据保留验收，不要等到用户升级后才发现签名/versionCode 错误。

## 7. 当前主机限制

- Linux/macOS 可以跑 Go、Docker、Android emulator、WebUI 和首次全流程验收；不能证明真实 Windows toast、UIA、托盘、安装后的平台行为。
- Windows 真机步骤是发布阻断项，不是可选优化。
- Android emulator 不能代表 OEM 保活；至少一台目标真实设备必须通过通知权限、电池/OEM 白名单和覆盖升级检查。
