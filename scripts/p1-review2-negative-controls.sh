#!/usr/bin/env bash
# =============================================================================
# P1 二轮整改负控（R-05 / Q-01 / Q-02 / N-03）
#
# 证明门禁在错误目标/错误实例/错误项目/遗留 DSN/产品错误日志时"立即失败且零认证零写"：
#   1) e2e 错实例 ID → 哨兵只收到 GET /api/auth/session，零 POST/login/write；
#   2) e2e 解析后非法目标（带路径/用户信息）→ 哨兵零请求；
#   3) docker-smoke 错 project → 哨兵零请求；
#   4) test-integration 仅遗留 YAJI_TEST_DATABASE_URL（无 isolation）→ exit 2 且 DSN 哨兵零连接；
#   5) Q-01 日志检查器：产品错误 SKIP / 必跑测试缺失/被跳过 → 非零；环境型白名单 SKIP → 0；
#   6) e2e 直接执行（执行位/入口）生效。
#
# 用法：
#   bash scripts/p1-review2-negative-controls.sh
# 证据：docs/verification/p1-review2/negative-controls/<runId>/
# 全部按预期 → exit 0；任一意外通过/零写断言失败 → exit 1。
# =============================================================================
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
umask 022

RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"
OUT="$ROOT/docs/verification/p1-review2/negative-controls/$RUN_ID"
[[ -e "$OUT" ]] && { printf 'FAIL 输出目录已存在：%s\n' "$OUT" >&2; exit 2; }
mkdir -p "$OUT" || exit 2
FAILED=0
CASES=0
SENTINEL_PID=""
DSN_PID=""

cleanup() {
  [[ -n "$SENTINEL_PID" ]] && kill "$SENTINEL_PID" 2>/dev/null || true
  [[ -n "$DSN_PID" ]] && kill "$DSN_PID" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

fail_case() { printf 'FAIL  负控 %s：%s\n' "$1" "$2" >&2; FAILED=$((FAILED+1)); }
pass_case() { printf 'PASS  负控 %s：%s\n' "$1" "$2"; }

free_port() {
  python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
}

start_sentinel() { # start_sentinel <instance> <logfile> ; echoes port
  local instance="$1" log="$2" port
  port="$(free_port)"
  python3 "$ROOT/scripts/p1-sentinel-server.py" --port "$port" --instance "$instance" --log "$log" >/dev/null 2>&1 &
  SENTINEL_PID=$!
  sleep 0.5
  printf '%s' "$port"
}

sentinel_counts() { # sentinel_counts <logfile> : prints "post login total"
  python3 - "$1" <<'PY'
import json,sys
post=login=total=0
try:
    for line in open(sys.argv[1],encoding="utf-8"):
        if not line.strip(): continue
        d=json.loads(line); total+=1
        if d.get("method") in ("POST","PUT","PATCH","DELETE"): post+=1
        if d.get("method")=="POST" and d.get("path")=="/api/auth/login": login+=1
except FileNotFoundError:
    pass
print(post, login, total)
PY
}

case_wrong_instance_e2e() {
  local dir="$OUT/e2e-wrong-instance" log="$OUT/e2e-wrong-instance.jsonl"
  mkdir -p "$dir"
  local port; port="$(start_sentinel sentinel-A "$log")"
  local rc=0
  YAJI_BASE_URL="http://127.0.0.1:$port" YAJI_PREVIEW_BASE_URL="http://127.0.0.1:$port" \
    YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:$port" YAJI_E2E_EXPECT_INSTANCE_ID="sentinel-WRONG" \
    YAJI_E2E_STRICT=1 YAJI_E2E_OUT="$dir/evidence" ./scripts/p1-e2e.sh >"$dir/run.log" 2>&1 || rc=$?
  sleep 0.3
  kill "$SENTINEL_PID" 2>/dev/null || true; SENTINEL_PID=""
  read -r post login total <<<"$(sentinel_counts "$log")"
  CASES=$((CASES+1))
  if [[ "$rc" -eq 0 ]]; then
    fail_case e2e-wrong-instance "应失败却 exit 0"
  elif [[ "$post" -ne 0 || "$login" -ne 0 ]]; then
    fail_case e2e-wrong-instance "exit=$rc 但出现认证/写请求 post=$post login=$login total=$total"
  else
    pass_case e2e-wrong-instance "exit=${rc}，零 POST/login（仅 $total 个无凭据预检请求）"
  fi
  printf 'case=e2e-wrong-instance\nexit=%s\npost=%s\nlogin=%s\ntotal=%s\n' "$rc" "$post" "$login" "$total" >"$dir/result.txt"
}

case_parsed_target_e2e() {
  local dir="$OUT/e2e-parsed-target" log="$OUT/e2e-parsed-target.jsonl"
  mkdir -p "$dir"
  local port; port="$(start_sentinel sentinel-A "$log")"
  local rc=0
  # 带路径的目标：解析 origin 可能命中 allowlist，但必须在发请求前拒绝。
  YAJI_BASE_URL="http://127.0.0.1:$port/evil-path" YAJI_PREVIEW_BASE_URL="http://127.0.0.1:$port" \
    YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:$port" YAJI_E2E_EXPECT_INSTANCE_ID="sentinel-A" \
    YAJI_E2E_STRICT=1 YAJI_E2E_OUT="$dir/evidence" ./scripts/p1-e2e.sh >"$dir/run.log" 2>&1 || rc=$?
  sleep 0.3
  kill "$SENTINEL_PID" 2>/dev/null || true; SENTINEL_PID=""
  read -r post login total <<<"$(sentinel_counts "$log")"
  CASES=$((CASES+1))
  if [[ "$rc" -eq 0 ]]; then
    fail_case e2e-parsed-target "应失败却 exit 0"
  elif [[ "$total" -ne 0 ]]; then
    fail_case e2e-parsed-target "exit=$rc 但哨兵收到 $total 个请求（应零请求）"
  else
    pass_case e2e-parsed-target "exit=${rc}，非法目标在发请求前拒绝（零请求）"
  fi
  printf 'case=e2e-parsed-target\nexit=%s\ntotal=%s\n' "$rc" "$total" >"$dir/result.txt"
}

case_wrong_project_docker_smoke() {
  local dir="$OUT/docker-smoke-wrong-project" log="$OUT/docker-smoke-wrong-project.jsonl"
  mkdir -p "$dir"
  local port; port="$(start_sentinel sentinel-A "$log")"
  local rc=0
  YAJI_DOCKER_SMOKE_PROJECT="definitely-not-a-project" \
    YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID="sentinel-A" \
    YAJI_SMOKE_BASE_URL="http://127.0.0.1:$port" YAJI_PREVIEW_BASE_URL="http://127.0.0.1:$port" \
    YAJI_SMOKE_FULL=1 bash scripts/docker-smoke.sh >"$dir/run.log" 2>&1 || rc=$?
  sleep 0.3
  kill "$SENTINEL_PID" 2>/dev/null || true; SENTINEL_PID=""
  read -r post login total <<<"$(sentinel_counts "$log")"
  CASES=$((CASES+1))
  if [[ "$rc" -eq 0 ]]; then
    fail_case docker-smoke-wrong-project "应失败却 exit 0"
  elif [[ "$total" -ne 0 ]]; then
    fail_case docker-smoke-wrong-project "exit=$rc 但哨兵收到 $total 个请求（应零请求）"
  else
    pass_case docker-smoke-wrong-project "exit=${rc}，project 校验先于任何 HTTP 请求"
  fi
  printf 'case=docker-smoke-wrong-project\nexit=%s\ntotal=%s\n' "$rc" "$total" >"$dir/result.txt"
}

case_legacy_dsn() {
  local dir="$OUT/test-integration-legacy-dsn" log="$OUT/dsn-connections.txt"
  mkdir -p "$dir"
  local port; port="$(free_port)"
  python3 - "$port" "$log" >/dev/null 2>&1 <<'PY' &
import socket, sys
port=int(sys.argv[1]); log=sys.argv[2]
s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind(("127.0.0.1",port)); s.listen(5)
open(log,"w").write("")
while True:
    c,_=s.accept()
    with open(log,"a") as fh: fh.write("connection\n")
    c.close()
PY
  DSN_PID=$!
  sleep 0.4
  local rc=0
  YAJI_TEST_DATABASE_URL="postgres://yaji:secret@127.0.0.1:$port/yaji_test?sslmode=disable" \
    YAJI_TEST_S3_ENDPOINT="http://127.0.0.1:1" bash scripts/test-integration.sh >"$dir/run.log" 2>&1 || rc=$?
  sleep 0.3
  kill "$DSN_PID" 2>/dev/null || true; DSN_PID=""
  local conns=0
  [[ -f "$log" ]] && conns="$(wc -l <"$log" | tr -d ' ')"
  CASES=$((CASES+1))
  if [[ "$rc" -eq 0 ]]; then
    fail_case test-integration-legacy-dsn "应拒绝却 exit 0"
  elif [[ "$conns" -ne 0 ]]; then
    fail_case test-integration-legacy-dsn "exit=$rc 但遗留 DSN 收到 $conns 个连接（应零连接）"
  else
    pass_case test-integration-legacy-dsn "exit=${rc}，未连接遗留 DSN"
  fi
  printf 'case=test-integration-legacy-dsn\nexit=%s\nconnections=%s\n' "$rc" "$conns" >"$dir/result.txt"
}

case_q01_log_checker() {
  local dir="$OUT/q01-log-checker"; mkdir -p "$dir"
  CASES=$((CASES+1))
  local ok=1
  python3 scripts/p1-test-log-check.py --selftest >"$dir/selftest.log" 2>&1 || ok=0
  printf '%s\n' "--- PASS: TestA (0.1s)" "--- SKIP: TestInjectedProductError (0.0s)" "    reason: kind_pending" >"$dir/product-error.log"
  if python3 scripts/p1-test-log-check.py "$dir/product-error.log" >"$dir/product-error-check.log" 2>&1; then ok=0; fi
  printf '%s\n' "--- PASS: TestA (0.1s)" >"$dir/missing-required.log"
  if python3 scripts/p1-test-log-check.py "$dir/missing-required.log" >"$dir/missing-check.log" 2>&1; then ok=0; fi
  if [[ "$ok" == "1" ]]; then
    pass_case q01-log-checker "产品错误 SKIP/必跑缺失均非零，环境型 selftest 通过"
  else
    fail_case q01-log-checker "日志检查器存在应失败却通过的场景"
  fi
  printf 'case=q01-log-checker\nresult=%s\n' "$([[ "$ok" == 1 ]] && echo PASS || echo FAIL)" >"$dir/result.txt"
}

case_direct_entry() {
  CASES=$((CASES+1))
  local dir="$OUT/direct-entry"; mkdir -p "$dir"
  if [[ -x scripts/p1-e2e.sh && -x scripts/docker-smoke.sh && -x scripts/test-integration.sh ]]; then
    pass_case direct-entry "p1-e2e/docker-smoke/test-integration 均有执行位，可直接执行"
    printf 'case=direct-entry\nresult=PASS\n' >"$dir/result.txt"
  else
    fail_case direct-entry "脚本缺少执行位（N-03）"
    printf 'case=direct-entry\nresult=FAIL\n' >"$dir/result.txt"
  fi
}

case_wrong_instance_e2e
case_parsed_target_e2e
case_wrong_project_docker_smoke
case_legacy_dsn
case_q01_log_checker
case_direct_entry

printf '\n二轮整改负控：%d 个 case，%d 个失败\n' "$CASES" "$FAILED"
printf '证据：%s\n' "$OUT"
if [[ "$FAILED" -gt 0 ]]; then
  printf '负控未通过：存在应拒绝却通过/存在写请求的场景。\n' >&2
  exit 1
fi
printf '二轮整改负控通过：错误目标/实例/project/遗留 DSN/产品错误均被拒绝，零认证零写。\n'
exit 0
