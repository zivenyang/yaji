#!/usr/bin/env bash
# =============================================================================
# 用途：P1-06 隔离默认的负向控制。
#
# 断言门禁在"可能触碰共享资源/未授权目标/错误实例"时必须拒绝运行（非零），
# 而不是继续跑并给出看似可信的 PASS：
#   1) test-integration 未显式 YAJI_TEST_ISOLATION → 非零 + ISOLATION_REQUIRED；
#   2) test-integration external 模式缺显式 allowlist → 非零 + allowlist；
#   3) smoke 缺少 allowlist/期望实例 ID → 非零 + ISOLATION_PREFLIGHT；
#   4) smoke 目标不在 allowlist → 非零 + allowlist；
#   5) smoke 期望实例 ID 不匹配 → 非零 + ISOLATION_INSTANCE_MISMATCH；
#   6) 证据输出目录复用 → 非零 + 拒绝复用。
#
# 用法（只对一次性隔离实例运行）：
#   YAJI_SMOKE_BASE_URL=http://127.0.0.1:28094 \
#   YAJI_SMOKE_PREVIEW_BASE_URL=http://127.0.0.1:28095 \
#   YAJI_ISOLATION_EXPECT_INSTANCE_ID=yaji-p1-remediation \
#   bash scripts/p1-isolation-negative-controls.sh
#
# 证据：docs/verification/p1-remediation/isolation-negative-controls/<runId>/
# 全部 case 均按预期失败 → exit 0；任一意外成功 → exit 1。
# =============================================================================
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE="${YAJI_SMOKE_BASE_URL:-}"
PREVIEW="${YAJI_SMOKE_PREVIEW_BASE_URL:-}"
EXPECT_ID="${YAJI_ISOLATION_EXPECT_INSTANCE_ID:-}"
CORRECT_PASS="${YAJI_DEV_PASSWORD:-yaji-dev-only}"
RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"
OUT="$ROOT/docs/verification/p1-remediation/isolation-negative-controls/$RUN_ID"

fail() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }
[[ -n "$BASE" && -n "$PREVIEW" && -n "$EXPECT_ID" ]] || fail "必须显式提供隔离实例地址与期望实例 ID"
[[ -e "$OUT" ]] && fail "输出目录已存在，拒绝复用：$OUT"
mkdir -p "$OUT" || fail "无法创建输出目录"

FAILED=0
CASES=0

run_case() { # run_case <name> <want> <cmd...>
  local name="$1" want="$2"
  shift 2
  local dir="$OUT/$name" log rc=0
  mkdir -p "$dir"
  log="$dir/output.log"
  "$@" >"$log" 2>&1 || rc=$?
  CASES=$((CASES + 1))
  if [[ "$rc" -eq 0 ]]; then
    printf 'FAIL  隔离负控 %s：应拒绝却 exit 0\n' "$name" >&2
    FAILED=$((FAILED + 1))
  elif [[ -n "$want" ]] && ! grep -Fq "$want" "$log"; then
    printf 'FAIL  隔离负控 %s：exit %s 但缺少文本 %s\n' "$name" "$rc" "$want" >&2
    FAILED=$((FAILED + 1))
  else
    printf 'PASS  隔离负控 %s：exit %s（含 %s）\n' "$name" "$rc" "$want"
  fi
  printf 'case=%s\nexit=%s\nresult=%s\n' "$name" "$rc" "$([[ "$rc" -ne 0 ]] && echo PASS || echo FAIL)" >"$dir/result.txt"
}

# 1) test-integration 默认拒绝
run_case "test-integration-default-refuse" "ISOLATION_REQUIRED" \
  env -u YAJI_TEST_ISOLATION bash scripts/test-integration.sh

# 2) external 模式缺显式 allowlist
run_case "test-integration-external-no-allowlist" "allowlist" \
  env YAJI_TEST_ISOLATION=external YAJI_TEST_DATABASE_URL="postgres://u:p@127.0.0.1:1/yaji_it_x?sslmode=disable" \
    YAJI_TEST_S3_ENDPOINT="http://127.0.0.1:1" YAJI_TEST_S3_BUCKET="yaji-it-x" \
    YAJI_TEST_S3_ACCESS_KEY=x YAJI_TEST_S3_SECRET_KEY=x \
    bash scripts/test-integration.sh

# 3) smoke 缺 allowlist/期望实例 ID
run_case "smoke-no-allowlist" "ISOLATION_PREFLIGHT" \
  env YAJI_SMOKE_BASE_URL="$BASE" YAJI_SMOKE_PREVIEW_BASE_URL="$PREVIEW" \
    YAJI_SMOKE_ALLOWED_ORIGINS= YAJI_SMOKE_EXPECT_INSTANCE_ID= \
    bash -c 'cd backend && go run ./cmd/yaji-smoke'

# 4) smoke 目标不在 allowlist
run_case "smoke-origin-not-allowlisted" "allowlist" \
  env YAJI_SMOKE_BASE_URL="$BASE" YAJI_SMOKE_PREVIEW_BASE_URL="$PREVIEW" \
    YAJI_SMOKE_ALLOWED_ORIGINS="http://not-the-target.invalid" \
    YAJI_SMOKE_EXPECT_INSTANCE_ID="$EXPECT_ID" \
    bash -c 'cd backend && go run ./cmd/yaji-smoke'

# 5) smoke 期望实例 ID 不匹配
run_case "smoke-instance-mismatch" "ISOLATION_INSTANCE_MISMATCH" \
  env YAJI_SMOKE_BASE_URL="$BASE" YAJI_SMOKE_PREVIEW_BASE_URL="$PREVIEW" \
    YAJI_SMOKE_ALLOWED_ORIGINS="$BASE" \
    YAJI_SMOKE_EXPECT_INSTANCE_ID="not-$EXPECT_ID" \
    bash -c 'cd backend && go run ./cmd/yaji-smoke'

# 6) e2e 证据目录复用
mkdir -p "$OUT/reused-evidence"
probe="$(mktemp -d)"
mkdir -p "$probe"
run_case "e2e-output-dir-reuse" "拒绝复用" \
  env YAJI_BASE_URL="$BASE" YAJI_PREVIEW_BASE_URL="$PREVIEW" \
    YAJI_E2E_ALLOWED_ORIGINS="$BASE" YAJI_E2E_EXPECT_INSTANCE_ID="$EXPECT_ID" \
    YAJI_E2E_STRICT=1 YAJI_E2E_OUT="$OUT/reused-evidence" \
    bash scripts/p1-e2e.sh
rm -rf "$probe"

printf '\n隔离负向控制结果：%d 个 case，%d 个未按预期拒绝\n' "$CASES" "$FAILED"
printf '证据：%s\n' "$OUT"
if [[ "$FAILED" -gt 0 ]]; then
  printf '隔离默认未闭合：存在应拒绝却继续执行的场景。\n' >&2
  exit 1
fi
printf '隔离负向控制通过：共享/未授权目标均被拒绝。\n'
exit 0
