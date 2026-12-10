#!/usr/bin/env bash
# 真实 Agent 从零接入验收：严格按 README 的构建、签发、配置、撤销命令走一遍，
# 再用一个真实 MCP Streamable HTTP 客户端逐项调用并输出 PASS/FAIL。
#
# 用法（仓库根目录）：bash scripts/mcp-agent-onboarding.sh

set -u
set -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
RESULTS="$TMP/results.txt"
SERVER_LOG="$TMP/server.log"
SERVER_PID=""
: >"$RESULTS"

cleanup() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  # Windows/MSYS 上 SQLite 的 WAL 句柄可能比进程退出晚一拍释放；Linux 通常第一次就成功。
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    rm -rf "$TMP" 2>/dev/null && break
    sleep 0.1
  done
  rm -rf "$TMP" 2>/dev/null || true
}
trap cleanup EXIT

record() {
  printf '%s\n' "$*" | tee -a "$RESULTS"
}

say() {
  printf '\n== %s ==\n' "$*"
}

# 默认严格使用 README 的 8787，保证脚本路径和文档逐字一致；只有端口被占用时才需要显式覆盖。
PORT="${AGW_ONBOARDING_PORT:-8787}"
ADDR="127.0.0.1:$PORT"
BASE="http://$ADDR"
if curl -fsS "$BASE/healthz" >/dev/null 2>&1; then
  echo "FAIL $BASE already has a healthy service; onboarding acceptance requires a clean gateway port" >&2
  exit 1
fi
export AGW_ADDR="$ADDR"
export AGW_DB="$TMP/agw.db"
export AGW_TOKEN="$(openssl rand -hex 16)"
export AGW_TZ=Asia/Shanghai

say "build gateway exactly as README quick start"
if (cd "$ROOT/server" && go build -o agw ./cmd/agw) >"$TMP/build-agw.log" 2>&1; then
  record "PASS build gateway with: cd server && go build -o agw ./cmd/agw"
else
  record "FAIL build gateway with: cd server && go build -o agw ./cmd/agw"
  cat "$TMP/build-agw.log"
fi

if [[ -x "$ROOT/server/agw" ]]; then
  (
    cd "$ROOT/server" || exit 1
    ./agw >"$SERVER_LOG" 2>&1 &
    echo $! >"$TMP/server.pid"
  )
  SERVER_PID="$(cat "$TMP/server.pid")"
  healthy=0
  for _ in $(seq 1 60); do
    if curl -fsS "$BASE/healthz" >/dev/null 2>&1; then
      healthy=1
      break
    fi
    sleep 0.25
  done
  if [[ "$healthy" == 1 ]]; then
    record "PASS start gateway with README environment and ./agw"
  else
    record "FAIL start gateway with README environment and ./agw"
    cat "$SERVER_LOG"
  fi
else
  record "FAIL gateway binary missing after build"
fi

say "issue Agent credential exactly as README"
if (cd "$ROOT/server" && go build -o agw-agent ./cmd/agw-agent) >"$TMP/build-agent.log" 2>&1; then
  record "PASS build credential tool with: cd server && go build -o agw-agent ./cmd/agw-agent"
else
  record "FAIL build credential tool with: cd server && go build -o agw-agent ./cmd/agw-agent"
  cat "$TMP/build-agent.log"
fi

ISSUE_OUT="$TMP/issue.out"
if (cd "$ROOT/server" && ./agw-agent issue my-agent --name "My Agent") >"$ISSUE_OUT" 2>&1; then
  record "PASS issue Agent credential with: ./agw-agent issue my-agent --name \"My Agent\""
else
  record "FAIL issue Agent credential with: ./agw-agent issue my-agent --name \"My Agent\""
  cat "$ISSUE_OUT"
fi
TOKEN="$(awk '$1 == "token:" { print $2; exit }' "$ISSUE_OUT")"
if [[ -n "$TOKEN" ]]; then
  record "PASS parse one-time Agent token from agw-agent issue output"
else
  record "FAIL parse one-time Agent token from agw-agent issue output"
fi

say "write the exact README MCP client config shape"
CONFIG="$TMP/mcp-config.json"
cat >"$CONFIG" <<EOF
{
  "mcpServers": {
    "are-you-busy": {
      "type": "http",
      "url": "$BASE/mcp",
      "headers": {
        "Authorization": "Bearer $TOKEN"
      }
    }
  }
}
EOF
record "PASS write README MCP client config shape for http://<网关地址>:8787/mcp (actual test gateway $BASE/mcp)"

say "exercise real MCP Streamable HTTP client"
(
  cd "$ROOT/scripts/mcp-onboarding-client" && go build -o "$TMP/mcp-onboarding-client" .
) >"$TMP/build-client.log" 2>&1
if [[ $? -eq 0 ]]; then
  record "PASS build real Go MCP Streamable HTTP client"
else
  record "FAIL build real Go MCP Streamable HTTP client"
  cat "$TMP/build-client.log"
fi

CLIENT_STATUS=1
if [[ -x "$TMP/mcp-onboarding-client" ]]; then
  "$TMP/mcp-onboarding-client" exercise -config "$CONFIG" -agent my-agent 2>&1 | tee -a "$RESULTS"
  CLIENT_STATUS=${PIPESTATUS[0]}
fi

say "revoke credential exactly as README"
REVOKE_OUT="$TMP/revoke.out"
if (cd "$ROOT/server" && ./agw-agent revoke my-agent) >"$REVOKE_OUT" 2>&1; then
  record "PASS revoke Agent credential with: ./agw-agent revoke my-agent"
else
  record "FAIL revoke Agent credential with: ./agw-agent revoke my-agent"
  cat "$REVOKE_OUT"
fi

if [[ -x "$TMP/mcp-onboarding-client" ]]; then
  "$TMP/mcp-onboarding-client" expect-unauthorized -config "$CONFIG" -agent my-agent 2>&1 | tee -a "$RESULTS"
  UNAUTH_STATUS=${PIPESTATUS[0]}
else
  UNAUTH_STATUS=1
fi

PASS_COUNT="$(grep -c '^PASS' "$RESULTS" || true)"
FAIL_COUNT="$(grep -c '^FAIL' "$RESULTS" || true)"
printf '\nSUMMARY: %s PASS, %s FAIL\n' "$PASS_COUNT" "$FAIL_COUNT"
if [[ "$FAIL_COUNT" != 0 || "$CLIENT_STATUS" != 0 || "$UNAUTH_STATUS" != 0 ]]; then
  printf 'server log: %s (preserved until process exit only)\n' "$SERVER_LOG" >&2
  cat "$SERVER_LOG" >&2
  exit 1
fi
printf 'MCP agent onboarding acceptance passed.\n'
