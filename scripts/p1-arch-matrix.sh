#!/usr/bin/env bash
# =============================================================================
# P1 架构入口一致性矩阵（task-47）：一次性隔离 PG+RustFS 上运行
# backend/internal/api TestConformanceMatrix（真实 HTTP/MCP/票据/Registry 交叉 diff）。
#
# 用法：YAJI_TEST_ISOLATION=1 bash scripts/p1-arch-matrix.sh
# 证据：docs/verification/p1-arch/matrix-runs/<runId>/（由 test-integration.sh 生成）
# 默认拒绝共享资源；任何 diff/产品失败非零。
# =============================================================================
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
[[ "${YAJI_TEST_ISOLATION:-}" == "1" ]] || {
  printf 'FAIL  ISOLATION_REQUIRED：矩阵只允许一次性隔离 PG/RustFS（YAJI_TEST_ISOLATION=1）\n' >&2
  exit 2
}
RUN_ID="${YAJI_ARCH_MATRIX_RUN_ID:-arch-matrix-$(date -u +%Y%m%d%H%M%S)-$$}"
printf '运行入口一致性矩阵（隔离栈，runId=%s）\n' "$RUN_ID"
YAJI_TEST_PATTERN='TestConformanceMatrix$' \
YAJI_TEST_SKIP_LOG_CHECK=1 \
YAJI_TEST_RUN_ID="$RUN_ID" \
bash scripts/test-integration.sh
rc=$?
if [[ "$rc" -ne 0 ]]; then
  printf 'FAIL  入口一致性矩阵未通过（exit %s；见 docs/verification/p1-remediation/integration-runs/%s/run.log）\n' "$rc" "$RUN_ID" >&2
  exit "$rc"
fi
printf 'PASS  入口一致性矩阵通过（works/包/Registry/MCP/票据/预览交叉 diff=0）\n'
