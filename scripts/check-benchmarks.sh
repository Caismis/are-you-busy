#!/usr/bin/env bash
# 轻量性能回归阈值。只跑 PR #8 固定下来的两个热路径 benchmark；
# -benchtime 固定且 count=5，取 median，避免 Go 自动扩 benchtime 拖慢 CI。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT/server"

# 2026-12-09 在本项目验收环境用同样命令测得 median：
# presence 182394 ns/op，claim 24400821 ns/op。阈值按 2x 取整。
# 1.5x 在共享 CI/本机并发负载下容易把机器噪声误报成回归；这个轻量门槛主要捕捉
# 复杂度或 IO 退化造成的大幅变慢。机器稳定较慢时只调高环境变量，不要放宽到失去意义。
PRESENCE_MAX_NS="${PRESENCE_MAX_NS:-365000}"
CLAIM_MAX_NS="${CLAIM_MAX_NS:-48810000}"
COUNT="${BENCH_COUNT:-5}"

median2_ns() {
  local bench="$1"
  awk -v bench="$bench" '$1 == bench || $1 ~ "^" bench "-[0-9]+$" { print $3 }' \
    | sort -n \
    | awk '{ values[NR] = $1 } END {
      if (NR == 0) exit 1
      if (NR % 2 == 1) print 2 * values[(NR + 1) / 2]
      else print values[NR / 2] + values[NR / 2 + 1]
    }'
}

run_bench() {
  local pkg="$1" bench="$2" benchtime="$3" max_ns="$4"
  local out median median2
  out="$(go test "./internal/$pkg" -run '^$' -bench "^${bench}$" -benchtime="$benchtime" -count="$COUNT")"
  printf '%s\n' "$out"
  median2="$(printf '%s\n' "$out" | median2_ns "$bench")" || {
    echo "FAIL $bench: no benchmark rows" >&2
    return 1
  }
  median="$(awk -v x="$median2" 'BEGIN { printf "%g", x / 2 }')"
  echo "$bench median: ${median} ns/op (threshold ${max_ns})"
  if (( median2 > max_ns * 2 )); then
    echo "FAIL $bench: median ${median} ns/op exceeds threshold ${max_ns} ns/op" >&2
    return 1
  fi
}

run_bench presence BenchmarkPresenceFusion30Devices 100x "$PRESENCE_MAX_NS"
run_bench notify BenchmarkClaimDue1000Queued30Devices 10x "$CLAIM_MAX_NS"
echo "benchmark regression checks passed"
