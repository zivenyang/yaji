#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 容量基线（真实 HTTP + 独立隔离栈）。
#
# 场景：health / discovery / detail / registry / tarball / analytics / issues /
#       mcp / publish（创建作品）/ upload（上传会话+PUT）/ issue-create。
# 输出：每场景 n/错误率/p50/p95/p99/吞吐(rps) 与保守阈值；超阈值或样本不足 → FAIL。
# 阈值是**本机单实例小规模保守基线**（hardware 写入 metadata），不是生产容量承诺。
#
# 用法：bash scripts/ga-load.sh [--run-id ID] [--requests N] [--concurrency N]
# 退出码：0 全部场景 PASS；1 有 FAIL；2 前置/隔离拒绝；3 BLOCKED（构建失败）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

ROLE="load"
LOAD_REQUESTS="${LOAD_REQUESTS:-60}"
LOAD_CONCURRENCY="${LOAD_CONCURRENCY:-8}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    --requests) LOAD_REQUESTS="$2"; shift 2 ;;
    --concurrency) LOAD_CONCURRENCY="$2"; shift 2 ;;
    -h|--help) sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "load" "ga-load.sh"
ga_setup_trap
for _sc in health discovery detail registry tarball analytics issues mcp publish upload issue-create; do ga_require "LOAD-$_sc"; done
ga_require LOAD-OVERALL
ga_require LOAD-SUMMARY
ga_require ISO-STACK-CLEANUP
ga_require_min_checks 15

# 硬件信息（evidence 里注明阈值只对该 hardware 有意义）。
{
  echo "hardwareHost=$(uname -srm)"
  echo "hardwareCPU=$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo unknown)"
  echo "hardwareMemBytes=$(sysctl -n hw.memsize 2>/dev/null || echo unknown)"
  echo "requestsPerScenario=$LOAD_REQUESTS"
  echo "concurrency=$LOAD_CONCURRENCY"
  echo "thresholdsNote=保守基线：health<=500ms/discovery,detail,registry<=800ms/tarball<=2000ms/analytics,issues,mcp<=1000-1500ms/errorRate<=1%；仅对本机单实例有意义"
} >>"$GA_GATE_DIR/metadata.txt"

ga_stack_up "$ROLE" || { rc=$?; ga_gate_finish "$rc" "BLOCKED"; exit "$rc"; }

# 直接 source state 取环境（不落盘 secret；只在进程环境内传递）。
(
  set +u
  # shellcheck disable=SC1090
  source "$GA_STACK_STATE"
  export GA_BASE_URL="$GA_BASE_URL"
  export GA_DEV_PASSWORD="$GA_DEV_PASSWORD"
  export GA_INSTANCE_ID="$GA_INSTANCE_ID"
  export LOAD_REQUESTS="$LOAD_REQUESTS"
  export LOAD_CONCURRENCY="$LOAD_CONCURRENCY"
  export LOAD_OUT="$GA_GATE_DIR/artifacts/metrics.json"
  python3 "$GA_ROOT/scripts/ga-load.py"
) >"$GA_GATE_DIR/logs/load.log" 2>&1
load_rc=$?
cat "$GA_GATE_DIR/logs/load.log" >>"$GA_GATE_DIR/run.log"

# 逐场景断言（从 LOAD| 行解析；缺失场景 = FAIL）。
required=(health discovery detail registry tarball analytics issues mcp publish upload issue-create)
for sc in "${required[@]}"; do
  line="$(grep -E "^LOAD\|${sc}\|" "$GA_GATE_DIR/logs/load.log" | head -1)"
  if [[ -z "$line" ]]; then
    ga_check_fail "LOAD-$sc" "场景 $sc 缺少结果（未执行）"
    continue
  fi
  p95="$(printf '%s' "$line" | sed -n 's/.*p95=\([0-9.]*\)ms.*/\1/p')"
  err="$(printf '%s' "$line" | sed -n 's/.*errRate=\([0-9.]*\).*/\1/p')"
  verdict="$(printf '%s' "$line" | grep -o '|PASS$' || true)"
  rps="$(printf '%s' "$line" | sed -n 's/.*rps=\([0-9.]*\).*/\1/p')"
  if [[ -n "$verdict" ]]; then
    ga_check_pass "LOAD-$sc" "场景 $sc P95=${p95}ms errRate=${err} rps=${rps}"
  else
    ga_check_fail "LOAD-$sc" "场景 $sc 超过阈值 P95=${p95}ms errRate=${err} rps=${rps}"
  fi
done

summary_line="$(grep -E '^SUMMARY pass=[0-9]+ fail=[0-9]+' "$GA_GATE_DIR/logs/load.log" | tail -1 || true)"
row_count="$(grep -cE '^LOAD\|' "$GA_GATE_DIR/logs/load.log" || true)"
summary_ok=0
if [[ -n "$summary_line" ]] && printf '%s' "$summary_line" | grep -qE 'pass=11 fail=0' && [[ "$row_count" -eq 11 ]]; then
  summary_ok=1
fi
if [[ "$summary_ok" == "1" ]]; then
  ga_check_pass "LOAD-SUMMARY" "11 场景结果齐全且 SUMMARY pass=11 fail=0（rows=${row_count}）"
else
  ga_check_fail "LOAD-SUMMARY" "场景计数/SKIP/SUMMARY 不满足严格通过" "rows=${row_count} summary=${summary_line:-none}"
fi
if [[ "$load_rc" -ne 0 ]]; then
  ga_check_fail "LOAD-OVERALL" "压测总体未通过（exit=${load_rc}，见 logs/load.log）"
elif [[ "$summary_ok" != "1" ]]; then
  ga_check_fail "LOAD-OVERALL" "压测总体计数校验失败（exit=0 但 SUMMARY 不符）"
else
  ga_check_pass "LOAD-OVERALL" "压测全部场景通过（exit=0 + SUMMARY 校验）"
fi

ga_stack_down || true

if [[ "$GA_FAIL" -gt 0 ]]; then
  ga_gate_finish 1 "FAIL"
  exit 1
fi
ga_gate_finish 0 "PASS"
exit 0
