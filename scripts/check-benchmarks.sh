#!/usr/bin/env bash
# 轻量性能回归阈值。只跑 PR #8 固定下来的两个热路径 benchmark；
# -benchtime 固定，避免 Go 自动扩 benchtime 拖慢 CI。每个 round 取 median，
# 再取多个 round median 的最小值：共享 Runner 的噪声几乎只会把整批结果抬高，
# 最小 median 是最接近无干扰信号的统计量。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT/server"

# 2026-12-09 在本项目验收环境用同样命令测得 median：
# presence 182394 ns/op，claim 24400821 ns/op。阈值按 2x 取整。
# 同一代码在 GitHub hosted Runner 三次实际运行中已有 presence 116592–244320 ns/op、
# claim 17.2–29.8 ms/op 的整批机器差异；这种差异在一批内很稳定，多跑几轮也不能消除。
# 因此不能用 1.5x：它会把 Runner/ noisy neighbor 误报成回归。这个轻量门槛主要捕捉
# 复杂度或 IO 退化造成的大幅变慢，不负责证明 20–30% 的微回归。机器稳定较慢时只调高
# 环境变量，不要放宽到失去意义。
PRESENCE_MAX_NS="${PRESENCE_MAX_NS:-365000}"
CLAIM_MAX_NS="${CLAIM_MAX_NS:-48810000}"
COUNT="${BENCH_COUNT:-5}"
ROUNDS="${BENCH_ROUNDS:-3}"
case "$COUNT" in ''|*[!0-9]*) echo "BENCH_COUNT must be a positive integer" >&2; exit 2 ;; esac
case "$ROUNDS" in ''|*[!0-9]*) echo "BENCH_ROUNDS must be a positive integer" >&2; exit 2 ;; esac
if (( COUNT < 1 || ROUNDS < 1 )); then
  echo "BENCH_COUNT and BENCH_ROUNDS must be positive" >&2
  exit 2
fi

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

format_ns() {
  awk -v x="$1" 'BEGIN {
    v = x / 2
    if (v == int(v)) printf "%.0f", v
    else printf "%.1f", v
  }'
}

run_bench() {
  local pkg="$1" bench="$2" benchtime="$3" max_ns="$4"
  local out median round2 best2 round_medians round
  best2=""
  round_medians=""
  for ((round = 1; round <= ROUNDS; round++)); do
    out="$(go test "./internal/$pkg" -run '^$' -bench "^${bench}$" -benchtime="$benchtime" -count="$COUNT")"
    printf '%s\n' "$out"
    round2="$(printf '%s\n' "$out" | median2_ns "$bench")" || {
      echo "FAIL $bench: no benchmark rows in round $round" >&2
      return 1
    }
    round_medians+=" $(format_ns "$round2")"
    if [[ -z "$best2" || round2 -lt best2 ]]; then
      best2="$round2"
    fi
  done

  median="$(format_ns "$best2")"
  echo "$bench min-of-medians: ${median} ns/op (round medians:${round_medians}; threshold ${max_ns})"
  if (( best2 > max_ns * 2 )); then
    echo "FAIL $bench: min-of-medians ${median} ns/op exceeds threshold ${max_ns} ns/op" >&2
    return 1
  fi
}

run_bench presence BenchmarkPresenceFusion30Devices 100x "$PRESENCE_MAX_NS"
run_bench notify BenchmarkClaimDue1000Queued30Devices 10x "$CLAIM_MAX_NS"
echo "benchmark regression checks passed"
