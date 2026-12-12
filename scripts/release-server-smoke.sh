#!/usr/bin/env bash
# 构建 server 容器镜像并做最小发布 smoke：健康检查、设备 token 认证、Agent 凭证生命周期。
# 不会打印随机 token 或签发出的 Agent token。

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
IMAGE="${1:-attention-gateway/agw:release-smoke}"

docker build -f "$ROOT/server/Dockerfile" -t "$IMAGE" "$ROOT" >/dev/null

token="$(openssl rand -hex 24)"
cid="$(docker run -d -p 127.0.0.1::8787 -e AGW_TOKEN="$token" -e AGW_TZ=UTC "$IMAGE")"
cleanup() {
  docker rm -f "$cid" >/dev/null 2>&1 || true
}
trap cleanup EXIT

port="$(docker port "$cid" 8787/tcp | sed 's/.*://')"
healthy=""
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; then
    healthy=1
    break
  fi
  sleep 1
done
if [[ -z "$healthy" ]]; then
  docker logs "$cid" >&2 || true
  echo "FAIL: container did not become healthy" >&2
  exit 1
fi

unauthorized_code="$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/api/v1/status")"
[[ "$unauthorized_code" == "401" ]] || { echo "FAIL: unauthenticated status HTTP $unauthorized_code, want 401" >&2; exit 1; }
curl -fsS -H "Authorization: Bearer $token" "http://127.0.0.1:$port/api/v1/status" >/dev/null

for dbfile in /data/agw.db /data/agw.db-wal /data/agw.db-shm; do
  mode="$(docker exec "$cid" stat -c '%a' "$dbfile" 2>/dev/null || true)"
  [[ "$mode" == "600" ]] || { echo "FAIL: $dbfile mode '$mode', want 600" >&2; exit 1; }
done

issue_output="$(docker exec "$cid" /usr/local/bin/agw-agent issue release-smoke-agent --db /data/agw.db --name ReleaseSmoke --platform ci)"
printf '%s\n' "$issue_output" | grep -Eq '^[[:space:]]*token:' || { echo "FAIL: agent credential was not issued" >&2; exit 1; }
docker exec "$cid" /usr/local/bin/agw-agent list --db /data/agw.db | grep -q 'release-smoke-agent' || { echo "FAIL: issued agent missing from list" >&2; exit 1; }
docker exec "$cid" /usr/local/bin/agw-agent revoke release-smoke-agent --db /data/agw.db >/dev/null

echo "PASS: server image $IMAGE healthy; auth, db permissions, issue/list/revoke smoke passed"
