#!/usr/bin/env bash
# P1 架构负控（task-47）：证明静态守卫/矩阵断言本身可失败。
#  - 静态守卫 selftest：临时目录注入 Cache-Control/Can*/visibility/旧路由违规，必须被检测；
#  - 矩阵 diff 断言 selftest：特权 public 缓存/权限判定错误必须被判失败；
#  - 运行 go test 的定向 selftest，任一不通过即非零。
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
fail() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }
printf '== 静态守卫 selftest（守卫可失败）\n'
(cd backend && go test ./internal/architecture -run 'TestGuardSelfTest$' -count=1 -v) || fail "静态守卫 selftest 未通过"
printf '== 矩阵断言 selftest（diff 可失败）\n'
(cd backend && YAJI_TEST_DATABASE_URL= YAJI_TEST_S3_ENDPOINT= go test ./internal/api -run 'TestMatrixDiffDetectorSelfTest$' -count=1 -v) || fail "矩阵 diff selftest 未通过"
printf 'PASS  架构负控：静态守卫与矩阵断言均可失败\n'
