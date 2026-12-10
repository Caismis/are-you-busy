#!/usr/bin/env bash
# 轻量性能回归阈值。只跑 PR #8 固定下来的两个热路径 benchmark；
# -benchtime 固定，避免 Go 自动扩 benchtime 拖慢 CI。每个 round 取 median，
# 再取多个 round median 的最小值：共享 Runner 的噪声几乎只会把整批结果抬高，
# 最小 median 是最接近无干扰信号的统计量。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SERVER_DIR="${BENCH_SERVER_DIR:-$ROOT/server}"
cd "$SERVER_DIR"

# 2026-12-09 在本项目验收环境用 count=5 单轮 median 测得基线：
# presence 182394 ns/op，claim 24400821 ns/op。绝对阈值按 2x 取整。
# 同一代码在 GitHub hosted Runner 三次实际运行中已有 presence 116592–244320 ns/op、
# claim 17.2–29.8 ms/op 的整批机器差异；这种差异在一批内很稳定，多跑几轮也不能消除。
# 因此绝对阈值只在没有同 Runner baseline 可用时作为兜底。PR CI 会先跑 merge-base
# baseline，再在同一台 Runner 上跑当前代码，用相对阈值判断；这样快机器不会让绝对阈值
# 失去意义，慢机器也不会把环境差异误报成回归。相对阈值默认 1.5x，仍然只捕捉明显退化，
# 不负责证明 20–30% 的微回归。
PRESENCE_MAX_NS="${PRESENCE_MAX_NS:-365000}"
CLAIM_MAX_NS="${CLAIM_MAX_NS:-48810000}"
COMPARE_FILE="${BENCH_COMPARE_FILE:-}"
RESULTS_FILE="${BENCH_RESULTS_FILE:-}"
RELATIVE_PERCENT="${BENCH_RELATIVE_PERCENT:-150}"
COUNT="${BENCH_COUNT:-5}"
ROUNDS="${BENCH_ROUNDS:-5}"
case "$COUNT" in ''|*[!0-9]*) echo "BENCH_COUNT must be a positive integer" >&2; exit 2 ;; esac
case "$ROUNDS" in ''|*[!0-9]*) echo "BENCH_ROUNDS must be a positive integer" >&2; exit 2 ;; esac
case "$RELATIVE_PERCENT" in ''|*[!0-9]*) echo "BENCH_RELATIVE_PERCENT must be a positive integer" >&2; exit 2 ;; esac
# Bash arithmetic treats leading zeroes as octal; canonicalize before numeric use.
COUNT=$((10#$COUNT))
ROUNDS=$((10#$ROUNDS))
RELATIVE_PERCENT=$((10#$RELATIVE_PERCENT))
if (( COUNT < 1 || ROUNDS < 1 || RELATIVE_PERCENT < 100 )); then
  echo "BENCH_COUNT/BENCH_ROUNDS must be positive and BENCH_RELATIVE_PERCENT must be >= 100" >&2
  exit 2
fi
if [[ -n "$RESULTS_FILE" ]]; then
  : > "$RESULTS_FILE"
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
  local out median round2 best2 round_medians round base2 base_median ratio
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
  echo "$bench min-of-medians: ${median} ns/op (round medians:${round_medians})"
  if [[ -n "$RESULTS_FILE" ]]; then
    printf '%s %s\n' "$bench" "$best2" >> "$RESULTS_FILE"
  fi

  if [[ -n "$COMPARE_FILE" ]]; then
    base2="$(awk -v bench="$bench" '$1 == bench { print $2; found=1 } END { if (!found) exit 1 }' "$COMPARE_FILE")" || {
      echo "FAIL $bench: missing baseline row in $COMPARE_FILE" >&2
      return 1
    }
    base_median="$(format_ns "$base2")"
    ratio="$(awk -v cur="$best2" -v base="$base2" 'BEGIN { printf "%.2f", cur / base }')"
    echo "$bench same-runner baseline: ${base_median} ns/op; ratio ${ratio}x; allowed ${RELATIVE_PERCENT}%"
    if (( best2 * 100 > base2 * RELATIVE_PERCENT )); then
      echo "FAIL $bench: same-runner regression ratio ${ratio}x exceeds ${RELATIVE_PERCENT}%" >&2
      return 1
    fi
  elif (( max_ns > 0 && best2 > max_ns * 2 )); then
    echo "FAIL $bench: min-of-medians ${median} ns/op exceeds absolute threshold ${max_ns} ns/op" >&2
    return 1
  fi
}

run_bench presence BenchmarkPresenceFusion30Devices 100x "$PRESENCE_MAX_NS"
run_bench notify BenchmarkClaimDue1000Queued30Devices 10x "$CLAIM_MAX_NS"
echo "benchmark regression checks passed"
