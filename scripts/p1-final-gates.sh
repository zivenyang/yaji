#!/usr/bin/env bash
# =============================================================================
# 用途：P1 整改最终门禁一次性串行执行（评审 §2）。
#
# 只允许一次性隔离实例/栈；按序执行并保存每项原始日志与退出码：
#   1) make verify
#   2) e2e STRICT（含每动作脱敏证据）
#   3) e2e 负向控制（错误 admin/错误正文/证据不可写/未授权 origin）
#   4) 二轮负控（R-05 错实例/错目标/错 project/遗留 DSN/产品错误日志，断言零认证零写）
#   5) 隔离默认负向控制（test-integration/smoke/e2e 拒绝共享目标）
#   6) Q-01 注入产品错误（runner 必须非零）
#   7) isolated test-integration（一次性 docker project/网络/随机端口）
#   8) docker-smoke（仅当 YAJI_FINAL_DOCKER_PROJECT 显式提供）
#
# 环境变量（必填）：
#   YAJI_FINAL_BASE_URL / YAJI_FINAL_PREVIEW_URL   隔离实例地址
#   YAJI_FINAL_ALLOWED_ORIGINS                      e2e/smoke allowlist（通常等于 base origin）
#   YAJI_FINAL_INSTANCE_ID                          期望实例 ID
# 可选：
#   YAJI_FINAL_DOCKER_PROJECT                       一次性 compose project（如 yaji-p1）
#   YAJI_FINAL_PASSWORD                             实例密码（默认 yaji-dev-only）
#
# 结果：docs/verification/p1-remediation/final-gates/<runId>/
#   verify.log / e2e.log / e2e-negative.log / review2-negative.log / isolation-negative.log /
#   smoke.log / q01-injection.log / integration.log / docker-smoke.log / summary.tsv
# =============================================================================
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE="${YAJI_FINAL_BASE_URL:-}"
PREVIEW="${YAJI_FINAL_PREVIEW_URL:-}"
ALLOWED="${YAJI_FINAL_ALLOWED_ORIGINS:-}"
INSTANCE="${YAJI_FINAL_INSTANCE_ID:-}"
DOCKER_PROJECT="${YAJI_FINAL_DOCKER_PROJECT:-}"
DOCKER_INSTANCE="${YAJI_FINAL_DOCKER_INSTANCE_ID:-yaji-docker}"
PASSWORD="${YAJI_FINAL_PASSWORD:-yaji-dev-only}"
[[ -n "$BASE" && -n "$PREVIEW" && -n "$ALLOWED" && -n "$INSTANCE" ]] || {
  printf 'FAIL  必须显式提供 YAJI_FINAL_BASE_URL/PREVIEW_URL/ALLOWED_ORIGINS/INSTANCE_ID\n' >&2
  exit 2
}

RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"
OUT="$ROOT/docs/verification/p1-remediation/final-gates/$RUN_ID"
[[ -e "$OUT" ]] && { printf 'FAIL  输出目录已存在：%s\n' "$OUT" >&2; exit 2; }
mkdir -p "$OUT" || exit 2
SUMMARY="$OUT/summary.tsv"
: >"$SUMMARY"
printf 'runId=%s\ntime=%s\nbase=%s\npreview=%s\ninstanceId=%s\ndockerProject=%s\n' \
  "$RUN_ID" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$BASE" "$PREVIEW" "$INSTANCE" "${DOCKER_PROJECT:-<none>}" >"$OUT/context.txt"

FAILED=0
run_gate() { # run_gate <name> <logfile> <env assignments...> -- <command...>
  local name="$1" log="$2"
  shift 2
  local envs=()
  while [[ $# -gt 0 && "$1" != "--" ]]; do envs+=("$1"); shift; done
  [[ "${1:-}" == "--" ]] && shift
  printf '\n===== %s =====\n' "$name" | tee -a "$OUT/$log"
  local rc=0
  if ((${#envs[@]} > 0)); then
    env "${envs[@]}" "$@" >>"$OUT/$log" 2>&1 || rc=$?
  else
    "$@" >>"$OUT/$log" 2>&1 || rc=$?
  fi
  printf '%s\t%s\t%s\n' "$name" "$rc" "$([[ "$rc" -eq 0 ]] && echo PASS || echo FAIL)" >>"$SUMMARY"
  if [[ "$rc" -ne 0 ]]; then
    FAILED=$((FAILED + 1))
    printf 'GATE FAIL  %s（exit %s，见 %s）\n' "$name" "$rc" "$OUT/$log" >&2
  else
    printf 'GATE PASS  %s\n' "$name"
  fi
}

# expect_gate_fail <name> <logfile> <env...> -- <cmd...>：断言命令非零（负控）。
expect_gate_fail() {
  local name="$1" log="$2"
  shift 2
  local envs=()
  while [[ $# -gt 0 && "$1" != "--" ]]; do envs+=("$1"); shift; done
  [[ "${1:-}" == "--" ]] && shift
  printf '\n===== %s（期望非零）=====\n' "$name" | tee -a "$OUT/$log"
  local rc=0
  if ((${#envs[@]} > 0)); then
    env "${envs[@]}" "$@" >>"$OUT/$log" 2>&1 || rc=$?
  else
    "$@" >>"$OUT/$log" 2>&1 || rc=$?
  fi
  if [[ "$rc" -eq 0 ]]; then
    printf '%s\t0\tFAIL(应非零却0)\n' "$name" >>"$SUMMARY"
    FAILED=$((FAILED + 1))
    printf 'GATE FAIL  %s（期望非零，实际 0）\n' "$name" >&2
  else
    printf '%s\t%s\tPASS(非零符合预期)\n' "$name" "$rc" >>"$SUMMARY"
    printf 'GATE PASS  %s（非零 %s 符合预期）\n' "$name" "$rc"
  fi
}

# 1) verify
run_gate "make-verify" "verify.log" -- make verify

# 2) e2e strict
run_gate "e2e-strict" "e2e.log" \
  YAJI_BASE_URL="$BASE" YAJI_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_E2E_ALLOWED_ORIGINS="$ALLOWED" YAJI_E2E_EXPECT_INSTANCE_ID="$INSTANCE" \
  YAJI_E2E_STRICT=1 YAJI_E2E_OUT="$OUT/e2e" YAJI_DEV_PASSWORD="$PASSWORD" \
  -- ./scripts/p1-e2e.sh

# 3) e2e 负控（错误 admin/错误正文/证据不可写/未授权 origin）
run_gate "e2e-negative-controls" "e2e-negative.log" \
  YAJI_E2E_BASE_URL="$BASE" YAJI_E2E_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_E2E_ALLOWED_ORIGINS="$ALLOWED" YAJI_E2E_EXPECT_INSTANCE_ID="$INSTANCE" \
  YAJI_E2E_CORRECT_PASSWORD="$PASSWORD" YAJI_E2E_OUT_DIR="$OUT/e2e-negative-controls" \
  -- bash scripts/p1-e2e-negative-controls.sh

# 4) 二轮负控（R-05/Q-01/Q-02）
run_gate "review2-negative-controls" "review2-negative.log" -- bash scripts/p1-review2-negative-controls.sh

# 5) 隔离默认负控
run_gate "isolation-negative-controls" "isolation-negative.log" \
  YAJI_SMOKE_BASE_URL="$BASE" YAJI_SMOKE_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_ISOLATION_EXPECT_INSTANCE_ID="$INSTANCE" YAJI_DEV_PASSWORD="$PASSWORD" \
  -- bash scripts/p1-isolation-negative-controls.sh

# 5) smoke
run_gate "make-smoke" "smoke.log" \
  YAJI_SMOKE_BASE_URL="$BASE" YAJI_SMOKE_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_SMOKE_ALLOWED_ORIGINS="$ALLOWED" YAJI_SMOKE_EXPECT_INSTANCE_ID="$INSTANCE" \
  YAJI_DEV_PASSWORD="$PASSWORD" -- bash -c 'cd backend && go run ./cmd/yaji-smoke'

# 6) Q-01 注入产品错误：runner 必须非零
expect_gate_fail "q01-injected-product-error" "q01-injection.log" \
  YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID="q01-inject-$RUN_ID" YAJI_TEST_INJECT_PRODUCT_ERROR=1 \
  -- bash scripts/test-integration.sh

# 7) isolated integration
run_gate "test-integration-isolated" "integration.log" \
  YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID="final-$RUN_ID" \
  -- bash scripts/test-integration.sh

# 7) docker-smoke（可选，显式 project）
if [[ -n "$DOCKER_PROJECT" ]]; then
  run_gate "docker-smoke" "docker-smoke.log" \
    YAJI_DOCKER_SMOKE_PROJECT="$DOCKER_PROJECT" \
    YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID="$DOCKER_INSTANCE" \
    YAJI_SMOKE_BASE_URL="http://localhost:18080" YAJI_PREVIEW_BASE_URL="http://127.0.0.1:18081" \
    YAJI_SMOKE_ALLOWED_ORIGINS="http://localhost:18080" YAJI_SMOKE_EXPECT_INSTANCE_ID="$DOCKER_INSTANCE" \
    YAJI_SMOKE_FULL=1 YAJI_DEV_PASSWORD="$PASSWORD" -- bash scripts/docker-smoke.sh
else
  printf 'docker-smoke\tSKIP\t未提供 YAJI_FINAL_DOCKER_PROJECT\n' >>"$SUMMARY"
fi

printf '\n门禁汇总（runId=%s）：\n' "$RUN_ID"
cat "$SUMMARY"
if [[ "$FAILED" -gt 0 ]]; then
  printf '最终门禁未通过：%d 项失败；原始日志见 %s\n' "$FAILED" "$OUT" >&2
  exit 1
fi
printf '最终门禁通过：所有要求项绿。证据：%s\n' "$OUT"
exit 0
