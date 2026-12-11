# 部署与运维

这份文档面向真正要长期跑 attention-gateway 的人。默认部署形态是：一台服务器跑 `agw` 容器，SQLite 数据放在 named volume；Windows/Android 设备用设备凭证连 `/api/v1/*`；AI Agent 用独立 Agent 凭证连 `/mcp`。

> 先分清两套凭证：
>
> - `AGW_TOKEN`：server 启动时配置的设备凭证，Windows/Android/WebUI API 都用它。
> - Agent token：用 `agw-agent issue` 为每个 Agent 单独签发，只用于 `/mcp`，只显示一次。
>
> 两套凭证互不通用。

## 1. 容器化部署

### 1.1 准备

要求 Docker Engine 和 Docker Compose v2。仓库根目录已经有：

- `server/Dockerfile`：多阶段构建，产物包含 `agw` server 和 `agw-agent` 凭证管理工具
- `docker-compose.yml`：server + `agw-data` named volume + 健康检查 + 日志轮转
- `.env.example`：环境变量样例

先生成设备凭证并写 `.env`：

```bash
cp .env.example .env
printf 'AGW_TOKEN=%s\n' "$(openssl rand -hex 24)" > .env
printf 'AGW_TZ=Asia/Shanghai\nAGW_HOST_PORT=8787\n' >> .env
chmod 600 .env 2>/dev/null || true
```

Windows 没有 `openssl` 时，可以在 PowerShell 里生成：

```powershell
$token = -join ((1..48) | ForEach-Object { '0123456789abcdef'[(Get-Random -Maximum 16)] })
"AGW_TOKEN=$token`nAGW_TZ=Asia/Shanghai`nAGW_HOST_PORT=8787" | Out-File -Encoding ascii .env
```

### 1.2 启动

```bash
docker compose up -d --build
docker compose ps
curl -fsS http://127.0.0.1:8787/healthz
```

健康时应看到 `{"ok":true,...}`，`docker compose ps` 的 STATUS 会在几秒后变成 `healthy`。

首次启动后马上验证带认证的 API：

```bash
TOKEN=$(awk -F= '$1=="AGW_TOKEN"{print $2}' .env)
curl -fsS -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8787/api/v1/status
```

打开 WebUI：

```text
http://<服务器IP>:8787/ui/
```

WebUI 页面本身免认证；页面里的 API 调用会要求输入同一个 `AGW_TOKEN`。

### 1.3 端口与环境变量

| 变量 | 默认 | 说明 |
|---|---:|---|
| `AGW_TOKEN` | 无，必填 | 设备侧 bearer token；缺失时 server 直接退出 |
| `AGW_ADDR` | `:8787` | 容器内监听地址；compose 固定容器内 8787 |
| `AGW_DB` | `/data/agw.db` | 容器内 SQLite 路径；compose 把 `/data` 挂到 named volume |
| `AGW_TZ` | 建议显式设置 | breakpoint 睡眠时段所用时区，例如 `Asia/Shanghai` |
| `AGW_HOST_PORT` | `8787` | compose 暴露到宿主机的端口，只在 `.env`/shell 中使用 |

修改宿主机端口：

```bash
printf '\nAGW_HOST_PORT=18787\n' >> .env
docker compose up -d
curl -fsS http://127.0.0.1:18787/healthz
```

### 1.4 数据卷、日志、健康检查

数据卷名由 compose project 决定，默认目录名是 `are-you-busy` 时通常是 `are-you-busy_agw-data`：

```bash
docker volume ls | grep agw-data
```

查看日志：

```bash
docker compose logs -f agw
```

compose 已配置 `json-file` 日志轮转：单文件 10 MB，最多 3 个文件。

健康检查命令在容器内请求：

```text
GET http://127.0.0.1:8787/healthz
```

`/healthz` 免认证。只看进程存活但健康检查失败时，先看日志，再检查端口/环境变量：

```bash
docker compose ps
docker inspect "$(docker compose ps -q agw)" --format '{{json .State.Health}}'
docker compose logs --tail=100 agw
```

## 2. Agent 凭证生命周期

容器镜像里已经带有 `/usr/local/bin/agw-agent`，所以不需要在宿主机安装 Go。

### 2.1 签发

```bash
docker compose exec agw /usr/local/bin/agw-agent issue my-agent --db /data/agw.db --name "My Agent" --platform cli
```

输出里的明文 token 只显示一次。把它写进 Agent 的 MCP 客户端配置：

```json
{
  "mcpServers": {
    "are-you-busy": {
      "type": "http",
      "url": "http://<服务器IP>:8787/mcp",
      "headers": {
        "Authorization": "Bearer <刚签发的 token>"
      }
    }
  }
}
```

> Windows Git Bash 注意：MSYS 会把 `/usr/local/bin/...` 这种参数误转成 Windows 路径。在 Git Bash 里执行上面的 `docker compose exec` 前先运行 `export MSYS_NO_PATHCONV=1`。PowerShell/CMD 不需要这一步。

### 2.2 查看

```bash
docker compose exec agw /usr/local/bin/agw-agent list --db /data/agw.db
```

list 只显示凭证状态、创建时间和最后使用时间，不会显示 token/hash。

### 2.3 轮换

推荐轮换顺序：

1. 签发新凭证。可以沿用同一个 `agent_id`；同一时刻每个 Agent 只能有一条有效凭证，所以先撤销旧的再签发新的：

   ```bash
   docker compose exec agw /usr/local/bin/agw-agent revoke my-agent --db /data/agw.db
   docker compose exec agw /usr/local/bin/agw-agent issue my-agent --db /data/agw.db --name "My Agent" --platform cli
   ```

2. 把新 token 配到 Agent。
3. 调用一次 `get_user_status` 确认可用。
4. 用 `list` 确认旧凭证是「已撤销」、新凭证是「有效」。

### 2.4 撤销与生效时间

```bash
docker compose exec agw /usr/local/bin/agw-agent revoke my-agent --db /data/agw.db
```

撤销**立即生效**：MCP 传输层每个 HTTP 请求都重新检查凭证撤销状态。因此旧凭证的下一次请求就是 401；不需要重启 server，也不需要等会话过期。

撤销只阻止该 Agent 再发新请求；已经持久化受理的通知仍按原投递策略投递。

## 3. 升级与数据迁移

### 3.1 迁移行为

SQLite schema 迁移在 server 启动时自动执行。迁移记录使用 SQLite `PRAGMA user_version`：当前最新版本是 **v5**。迁移是追加式的，历史迁移不会被原地修改。

启动时如果数据库版本比 server 支持的版本更新，server 会拒绝启动并报类似错误：

```text
database schema v<N> is newer than supported v5
```

所以不要用旧版本 server 打开新版本数据库。

### 3.2 升级前备份

最稳妥的备份方式是在 server 停止后复制整个 volume。以下命令在 Linux/macOS shell、Windows Git Bash 中可用：

```bash
docker compose stop agw
mkdir -p backups
PROJECT=${COMPOSE_PROJECT_NAME:-$(basename "$PWD")}
MSYS_NO_PATHCONV=1 docker run --rm --user root --entrypoint tar \
  -v "${PROJECT}_agw-data:/data:ro" \
  attention-gateway/agw:dev \
  czf - -C /data . > "backups/agw-data-$(date +%Y%m%d%H%M%S).tar.gz"
docker compose start agw
```

如果 compose project 名不是目录名，直接看实际 volume 名：

```bash
docker volume ls | grep agw-data
```

然后把命令里的 `${PROJECT}_agw-data` 换成实际名字。

这里复用 compose 已构建的 `attention-gateway/agw:dev` 镜像运行 tar，不需要额外拉取备份工具镜像；tar 内容直接写到宿主机 `backups/`，避免 Git Bash/Windows 路径转换问题。不要在 server 运行中只复制 `agw.db` 文件：数据库使用 WAL，运行中的 `-wal` 文件里可能还有未合并数据。停止后备份整个 volume 最简单可靠。

恢复备份时也必须停 server，并给 `docker run` 加 `-i` 让 tar 真正读到 stdin；没有 `-i` 会出现 `tar: invalid magic` / `short read`：

```bash
ARCHIVE=backups/agw-data-YYYYMMDDHHMMSS.tar.gz   # 换成实际文件
PROJECT=${COMPOSE_PROJECT_NAME:-$(basename "$PWD")}
docker compose down   # 必须先删掉引用 volume 的容器；down 默认不会删除 named volume
docker volume rm "${PROJECT}_agw-data"
docker volume create "${PROJECT}_agw-data"
MSYS_NO_PATHCONV=1 docker run --rm -i --user root --entrypoint tar \
  -v "${PROJECT}_agw-data:/data" \
  attention-gateway/agw:dev \
  xzf - -C /data < "$ARCHIVE"
docker compose up -d
```

### 3.3 升级步骤

```bash
git pull --ff-only
docker compose stop agw
# 按上一节先备份
docker compose up -d --build
docker compose ps
docker compose logs --tail=100 agw
```

启动即完成迁移。验证版本：

```bash
docker compose exec agw /usr/local/bin/agw-agent list --db /data/agw.db
curl -fsS http://127.0.0.1:8787/healthz
```

如果升级后失败：

1. 不要继续反复重启。
2. 保留失败日志：`docker compose logs agw > agw-upgrade-failure.log`。
3. 停止容器，恢复升级前备份的 volume。
4. 回到旧镜像/旧代码启动，再排查迁移错误。

## 4. 故障排查

### 4.1 server 启动即退出：`AGW_TOKEN is required`

原因：没有设置设备凭证。

处理：

```bash
grep '^AGW_TOKEN=' .env
docker compose config | grep AGW_TOKEN
```

`.env` 缺失或值为空时，按 1.1 重新生成，然后 `docker compose up -d`。

### 4.2 端口被占用

现象：compose 启动失败，错误里有 `port is already allocated` 或 `bind: address already in use`。

定位：

```bash
# Linux/macOS
ss -ltnp | grep 8787 || true

# Windows PowerShell
Get-NetTCPConnection -LocalPort 8787 -ErrorAction SilentlyContinue
```

处理：停掉占用者，或改 `.env` 的 `AGW_HOST_PORT` 后 `docker compose up -d`。

### 4.3 客户端/API 返回 401

先区分是哪套凭证错：

| 请求 | 正确凭证 |
|---|---|
| `/api/v1/*` | server 启动用的 `AGW_TOKEN` |
| `/mcp` | `agw-agent issue` 签发的 Agent token |

设备侧验证：

```bash
TOKEN=$(awk -F= '$1=="AGW_TOKEN"{print $2}' .env)
curl -i -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8787/api/v1/status
```

Agent 侧验证：用该 Agent 的 MCP 客户端调用 `get_user_status`。如果刚撤销过，401 是预期行为。

### 4.4 客户端连不上 server

按顺序定位：

```bash
curl -fsS http://127.0.0.1:8787/healthz
docker compose ps
docker compose logs --tail=100 agw
```

- 宿主机 curl 失败：server/compose/端口问题。
- 宿主机成功、同局域网设备失败：检查防火墙、服务器 IP、Docker 端口发布；客户端不能用 server 的 `127.0.0.1`。
- Android 模拟器连宿主机：在模拟器里用 `http://10.0.2.2:<宿主机端口>`，不要用 `127.0.0.1`。
- HTTPS 反向代理：确认 WebSocket/SSE 不作缓冲；MCP Streamable HTTP 和普通 REST 都是 HTTP 请求，但代理必须正确转发 `Authorization` 头。

### 4.5 时区不对 / 白天被判成睡眠

`AGW_TZ` 决定 23:00–07:00 睡眠时段按哪个时区解释。服务器系统时区经常是 UTC；如果你在中国，显式设置：

```bash
printf '\nAGW_TZ=Asia/Shanghai\n' >> .env
docker compose up -d
docker compose logs --tail=50 agw
```

server 镜像使用 Go 内嵌 tzdata，不依赖容器宿主机的 `/usr/share/zoneinfo`。

### 4.6 数据库迁移失败

看日志中的 `migration <N> failed`：

```bash
docker compose logs --tail=200 agw
```

不要手工改数据库结构来绕过。停止写入，恢复备份后用老版本启动，再带完整日志排查。迁移历史是追加式的；已经发布过的迁移不会被修改。

## 5. 多设备接入

### 5.1 Windows 客户端

Windows 客户端是设备，不是 Agent。它只用 `AGW_TOKEN` 连 `/api/v1/*`。

```powershell
cd clients\windows
go build -trimpath -o agw-agent.exe .\cmd\agw-agent
.\agw-agent.exe -probe
.\agw-agent.exe `
  -server http://<服务器IP>:8787 `
  -token <AGW_TOKEN> `
  -device-id win-desktop-01 `
  -log-file "$env:LOCALAPPDATA\attention-gateway\agent.log"
```

长期使用建议把 token 放机器级/用户级环境变量，而不是写进命令行历史：

```powershell
setx AGW_TOKEN "<AGW_TOKEN>"
setx AGW_SERVER_URL "http://<服务器IP>:8787"
```

重新打开终端后：

```powershell
.\agw-agent.exe -device-id win-desktop-01 -log-file "$env:LOCALAPPDATA\attention-gateway\agent.log"
```

验收：WebUI 设备列表应出现 `win-desktop-01`；server `/api/v1/devices` 的 `lastObservedAt` 会持续更新。

### 5.2 Android 客户端

Android 客户端同样是设备，不是 Agent。构建和安装：

```bash
cd clients/android
./gradlew assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

打开应用后进入连接设置：

- 真机：`http://<服务器局域网IP>:8787`
- Android emulator：`http://10.0.2.2:8787`
- token：`AGW_TOKEN`

保存并点「测试连接」。测试会依次请求 `/healthz` 和 `/api/v1/status`；第一步失败是网络/地址问题，第二步 401 才是 token 问题。打开采集开关后，WebUI 设备列表应出现 `android-*`。

Android stock emulator 的完整验收脚本见 `scripts/android-verify.sh`；它会真实领取通知，所以只能对专用测试 server 跑。

### 5.3 Agent 接入

Agent 不采集设备信号，不使用 `AGW_TOKEN`。每个 Agent 在 server 本机/容器里用 `agw-agent issue` 单独拿凭证，然后只连 `/mcp`。完整流程见第 2 节。

可以用仓库自带的真实验收脚本确认 Agent 从零接入路径：

```bash
bash scripts/mcp-agent-onboarding.sh
```

## 6. 本仓库已实测的容器路径

2026-12-10 在 Windows Server 2022 + Docker Desktop Linux containers（Docker client/server 29.9.2，Compose v5.6.1）实测：

- `server/Dockerfile` 多阶段构建成功；server 二进制纯 Go 静态构建（`CGO_ENABLED=0`），SQLite 使用 `modernc.org/sqlite`，不需要容器内 gcc。
- `docker compose up -d --build` 成功，`GET /healthz` 返回 HTTP 200，`GET /api/v1/status` 带正确 `AGW_TOKEN` 返回 HTTP 200。
- 容器健康检查从 `health: starting` 转为 `healthy`。
- 在容器里执行 `agw-agent issue/list/revoke` 成功；restart 后凭证仍在，证明 `/data` volume 持久化有效。
- 3.2 的 tar 流式备份命令实际生成了包含 `agw.db`、`agw.db-shm`、`agw.db-wal` 的 archive；同一镜像的 `-i` 恢复命令也在临时 volume 上实测，恢复内容和 uid/gid ownership 正确。两条命令都不依赖额外镜像，也不要求 Git Bash 做宿主路径转换。
- 当日本机 Docker Hub 匿名拉取触发 rate limit，因此实测命令临时用了等价的 `mirror.gcr.io` build arg；仓库默认 Dockerfile/compose 仍使用 canonical 的 `golang:1.27-bookworm` 和 `alpine:3.21`。
- 仓库 CI 的 `deployment / container smoke` job 每次验证 compose 配置、镜像构建、健康检查、认证 API 和容器内 `issue/list/revoke` 凭证生命周期。

本机验证时使用的镜像覆盖命令：

```bash
export GO_IMAGE=mirror.gcr.io/library/golang:1.27-bookworm
export RUNTIME_IMAGE=mirror.gcr.io/library/alpine:3.21
docker compose up -d --build
```
