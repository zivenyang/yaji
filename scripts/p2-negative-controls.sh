#!/usr/bin/env bash
# =============================================================================
# 用途：P2 门禁的负向控制（negative controls）——证明“错误实现会被判失败”。
#
# 不修改生产代码；用受控 stub/合成数据让每个门禁面对已知错误，断言门禁非零：
#   1) p2-e2e.sh --self-verify：旧 feedback 路由、旧 MCP 工具、私密泄漏
#      （reporter/internalReason）、/api/me 旧字段、admin overview quality 计数、
#      管理员越权、缓存头混淆、SKIP/FAIL 假 PASS、检查清单漏项 必须被检出。
#   2) p2-mirror-e2e.sh --self-verify：回源转发 Cookie/Authorization、写请求未拒绝、
#      ETag/304 失效、stale 头缺失、private/takedown 仍分发、完整性错误未拒绝。
#   3) p2-migration-drill.sh --self-verify（真实一次性 PG）：迁移漏 drop feedback、
#      漏迁移 report 行、错误状态映射、漏建触发器 必须被判失败。
#   4) p2-e2e.sh live 对受控 “P1-only 产品” stub（旧 feedback 路由 200、无 P2 路由）：
#      严格 e2e 必须非零。
#   5) p2-mirror-e2e.sh live 对受控“坏镜像” stub（无协议头、接受写、POST 200）：
#      镜像 e2e 必须非零。
#   6) 默认拒绝开发实例/缺参数/复用旧证据目录：门禁必须拒绝（exit 2）。
#   7) 证据审计：伪造 result=PASS 但日志含 FAIL/SKIP 的证据必须被拒绝
#      （防止旧日志/假 PASS 冒充通过）。
#   8) 负控自身能失败：--self-test 用一个“永远 exit 0”的假门禁跑同一用例，
#      负控必须报告失败并 exit 1；本脚本再用用例 9 验证 --self-test 确实非零。
#
# 用法：
#   bash scripts/p2-negative-controls.sh            # 跑全部负控（需要 docker/本机 go）
#   bash scripts/p2-negative-controls.sh --dry-run  # 自检：脚本语法/依赖/用例清单（不执行）
#   bash scripts/p2-negative-controls.sh --self-test # 内部自测：假门禁必须被判失败（应 exit 1）
#   bash scripts/p2-negative-controls.sh --help
#
# 环境变量：
#   YAJI_P2_EVIDENCE_ROOT  证据根目录，默认 docs/verification/p2
#   YAJI_P2_RUN_ID         共享 runId（证据写到 <root>/<runId>/negative/）
#   YAJI_NC_KEEP=1         保留受控 stub 进程/临时目录（仅调试）
#
# 证据：<out>/run.log、metadata.txt、result.txt、cases/<case>/gate.log。
# 退出码：0 全部按预期；1 有门禁未按预期失败/通过；2 拒绝/前置不满足；
#         3 阻塞（docker/实现缺失导致关键负控无法执行）；4 用法错误。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_NC_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="negative"
SCRIPT_NAME="p2-negative-controls.sh"
EVIDENCE_ROOT="${YAJI_P2_EVIDENCE_ROOT:-$ROOT/docs/verification/p2}"
KEEP="${YAJI_NC_KEEP:-0}"

MODE="live"
for arg in "$@"; do
  case "$arg" in
    --dry-run|--self-check) MODE="self-check" ;;
    --self-test) MODE="self-test" ;;
    --live) MODE="live" ;;
    -h|--help)
      sed -n '2,52p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      printf '未知参数：%s（--help 查看用法）\n' "$arg" >&2
      exit 4
      ;;
  esac
done

if [[ -n "${YAJI_P2_RUN_ID:-}" ]]; then
  RUN_LABEL="$YAJI_P2_RUN_ID"
  OUT="$EVIDENCE_ROOT/${RUN_LABEL}/${TAG}"
else
  RUN_LABEL="$(date -u +%Y%m%dT%H%M%SZ)-$$"
  OUT="$EVIDENCE_ROOT/${RUN_LABEL}-${TAG}"
fi
if [[ -e "$OUT" ]]; then
  printf 'FAIL  证据目录已存在，拒绝复用：%s\n' "$OUT" >&2
  exit 2
fi
mkdir -p "$OUT/cases" 2>/dev/null || {
  printf 'FAIL  证据目录不可写：%s\n' "$OUT" >&2
  exit 2
}
RUN_LOG="$OUT/run.log"
META="$OUT/metadata.txt"
RESULT="$OUT/result.txt"
: >"$RUN_LOG"
: >"$META"

CASE_TOTAL=0
CASE_OK=0
CASE_BAD=0
CASE_SKIP=0
BAD_NAMES=()
SKIP_NAMES=()
FINISHED=0
TMP="$(mktemp -d)"
STUB_PIDS=()

say() { printf '%s\n' "$*" | tee -a "$RUN_LOG"; }
section() { say ""; say "== $* =="; }

write_result() {
  local rc="$1" status="$2"
  {
    echo "script=$SCRIPT_NAME"
    echo "mode=$MODE"
    echo "result=$status"
    echo "exitCode=$rc"
    echo "cases=$CASE_TOTAL"
    echo "asExpected=$CASE_OK"
    echo "unexpected=$CASE_BAD"
    echo "skipped=$CASE_SKIP"
    echo "unexpectedCases=${BAD_NAMES[*]:-}"
    echo "skippedCases=${SKIP_NAMES[*]:-}"
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$RESULT"
  {
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "cases=$CASE_TOTAL asExpected=$CASE_OK unexpected=$CASE_BAD skipped=$CASE_SKIP"
    echo "result=$status"
  } >>"$META"
}

cleanup() {
  set +e
  local pid
  for pid in "${STUB_PIDS[@]:-}"; do
    [[ -n "$pid" ]] && kill "$pid" >/dev/null 2>&1
  done
  for pid in "${STUB_PIDS[@]:-}"; do
    [[ -n "$pid" ]] && wait "$pid" 2>/dev/null
  done
  [[ "$KEEP" == "1" ]] || rm -rf -- "$TMP"
  return 0
}

finish() {
  local rc=$?
  set +e
  if [[ "$FINISHED" == "1" ]]; then return; fi
  FINISHED=1
  cleanup
  local status
  case "$MODE" in
    self-check) if [[ "$rc" -eq 0 && "$CASE_BAD" -eq 0 ]]; then status="SELF-CHECK-PASS"; else status="SELF-CHECK-FAIL"; fi ;;
    self-test) status="SELF-TEST-EXPECTED-FAIL(${rc})" ;;
    *)
      case "$rc" in
        0) if [[ "$CASE_BAD" -eq 0 && "$CASE_SKIP" -eq 0 ]]; then status="PASS"; else status="INCOMPLETE"; fi ;;
        2) status="REFUSED" ;;
        3) status="BLOCKED" ;;
        *) status="FAIL" ;;
      esac
      ;;
  esac
  write_result "$rc" "$status"
  if [[ "$rc" -eq 0 && "$MODE" == "live" && ( "$CASE_BAD" -gt 0 || "$CASE_SKIP" -gt 0 ) ]]; then
    rc=1
  fi
  exit "$rc"
}
trap finish EXIT

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || {
    say "FAIL  PRECHECK_MISSING_TOOL：缺少命令 $1"
    exit 2
  }
}

free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

start_stub() { # start_stub <name> <ready-url> <cmd...>：启动受控 stub 并等待就绪
  local name="$1" ready_url="$2"
  shift 2
  mkdir -p "$OUT/cases/$name"
  "$@" >"$OUT/cases/$name/stub.log" 2>&1 &
  local pid=$!
  STUB_PIDS+=("$pid")
  local i
  for i in $(seq 1 100); do
    if curl -sS -o /dev/null --max-time 1 "$ready_url" 2>/dev/null; then
      printf '%s' "$pid"
      return 0
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      say "FAIL  受控 stub ${name} 启动失败（见 cases/${name}/stub.log）"
      return 1
    fi
    sleep 0.1
  done
  say "FAIL  受控 stub ${name} 未就绪"
  return 1
}

# run_case <name> <expect: zero|one|two> <expect-text> <cmd...>
# 期望 zero 的用例：命令必须 exit 0 且输出含 expect-text；
# 期望 one/two：命令必须 exit 对应码（或 BLOCKED=3 → SKIP），且输出含 expect-text。
run_case() {
  local name="$1" expect="$2" want="$3"
  shift 3
  CASE_TOTAL=$((CASE_TOTAL + 1))
  local dir="$OUT/cases/$name"
  local log="$dir/gate.log" rc=0
  mkdir -p "$dir"
  env YAJI_P2_EVIDENCE_ROOT="$OUT/gate-evidence" \
      YAJI_P2_RUN_ID="nc-${name}" \
      "$@" >"$log" 2>&1 || rc=$?
  local ok=0 reason=""
  case "$expect" in
    zero)
      if [[ "$rc" -eq 0 ]]; then ok=1; else reason="期望 exit 0，实际 ${rc}"; fi
      ;;
    one)
      if [[ "$rc" -eq 1 ]]; then ok=1; elif [[ "$rc" -eq 3 ]]; then CASE_SKIP=$((CASE_SKIP + 1)); SKIP_NAMES+=("$name"); reason="门禁 BLOCKED（rc=3，环境/实现缺失）"; else reason="期望门禁失败 exit 1，实际 ${rc}（门禁未按预期失败）"; fi
      ;;
    two)
      if [[ "$rc" -eq 2 ]]; then ok=1; else reason="期望拒绝 exit 2，实际 ${rc}"; fi
      ;;
    *) reason="未知期望 ${expect}" ;;
  esac
  if [[ "$ok" == "1" && -n "$want" ]] && ! grep -Fq "$want" "$log"; then
    ok=0
    reason="exit=${rc} 但日志缺少关键文本 [${want}]"
  fi
  local verdict
  if [[ "$ok" == "1" ]]; then
    CASE_OK=$((CASE_OK + 1)); verdict="AS-EXPECTED"
    printf 'case=%s\nexpect=%s\nactualExit=%s\nresult=AS_EXPECTED\n' "$name" "$expect" "$rc" >"$dir/result.txt"
    say "PASS  负控 ${name}：门禁 exit ${rc}${want:+，含「${want}」}"
  else
    CASE_BAD=$((CASE_BAD + 1)); BAD_NAMES+=("$name"); verdict="UNEXPECTED"
    printf 'case=%s\nexpect=%s\nactualExit=%s\nresult=UNEXPECTED\nreason=%s\n' "$name" "$expect" "$rc" "$reason" >"$dir/result.txt"
    say "FAIL  负控 ${name}：${reason}"
  fi
  return 0
}

# ---------------------------------------------------------------------------
# 受控 stub：P1-only 产品（旧 feedback 路由 200，无 P2 路由）
# ---------------------------------------------------------------------------

write_p1_only_stub() {
  cat >"$TMP/p1-only-stub.py" <<'PYEOF'
import json
import sys
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
INSTANCE = "yaji-p2-negative-stub"


def err(code, message="接口不存在"):
    return json.dumps({"error": {"code": code, "message": message, "details": None, "operationId": None}}).encode()


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        return

    def send_json(self, status, obj, cookies=()):
        raw = json.dumps(obj, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        for c in cookies:
            self.send_header("Set-Cookie", c)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(raw)

    def do_GET(self):
        path = urllib.parse.urlsplit(self.path).path
        if path == "/healthz":
            self.send_json(200, {"status": "ok"})
            return
        if path == "/api/auth/session":
            self.send_json(200, {"instance": {"id": INSTANCE, "mode": "intranet"}, "user": None})
            return
        # P1 旧反馈路由仍然 200（错误实现：P2 未删除）。
        if path.startswith("/api/works/") and path.endswith("/feedback"):
            self.send_json(200, {"items": []})
            return
        if path == "/api/me/feedback":
            self.send_json(200, {"items": []})
            return
        if path.startswith("/api/feedback/"):
            self.send_json(200, {"id": "fb_legacy"})
            return
        self.send_json(404, {"error": {"code": "not_found", "message": "接口不存在"}})

    def do_POST(self):
        path = urllib.parse.urlsplit(self.path).path
        if path == "/api/auth/login":
            length = int(self.headers.get("Content-Length") or 0)
            self.rfile.read(length)
            self.send_json(200, {"user": {"id": "usr_stub", "username": "linjian", "role": "member"}, "csrfToken": "stub-csrf"},
                           cookies=("yaji_session=stub; Path=/", "yaji_csrf=stub-csrf; Path=/"))
            return
        if path.endswith("/feedback") or path.startswith("/api/feedback/"):
            self.send_json(200, {"ok": True})
            return
        # 无 P2 路由：创建作品/Issue/举报全部 404（严格 e2e 必须失败）。
        self.send_json(404, {"error": {"code": "not_found", "message": "接口不存在"}})

    do_PUT = do_POST
    do_PATCH = do_POST
    do_DELETE = do_POST


ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
PYEOF
}

# ---------------------------------------------------------------------------
# 受控 stub：坏镜像（无协议头、写请求 200、GET 返回假数据）
# ---------------------------------------------------------------------------

write_bad_mirror_stub() {
  cat >"$TMP/bad-mirror.py" <<'PYEOF'
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("YAJI_MIRROR_PORT", sys.argv[1] if len(sys.argv) > 1 else "0"))


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        return

    def send_json(self, status, obj):
        raw = json.dumps(obj, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(raw)

    def do_GET(self):
        # 无 X-Yaji-Protocol/Origin/Mirror；无 ETag；所有 GET 200 假数据。
        self.send_json(200, {"fake": True})

    def do_POST(self):
        # 错误实现：写请求也被接受（契约要求 405）。
        self.send_json(200, {"accepted": True})

    do_PUT = do_POST
    do_DELETE = do_POST
    do_PATCH = do_POST


ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
PYEOF
}

# ---------------------------------------------------------------------------
# 证据审计（假 PASS 检测）：result=PASS 但日志含 FAIL/SKIP/BLOCKED 或零检查必须拒绝
# ---------------------------------------------------------------------------

write_audit_py() {
  cat >"$TMP/audit-evidence.py" <<'PYEOF'
import re
import sys

path = sys.argv[1]
try:
    result = {}
    for line in open(path + "/result.txt", encoding="utf-8"):
        if "=" in line:
            k, v = line.strip().split("=", 1)
            result[k] = v
except Exception:
    print("拒收：缺少 result.txt")
    raise SystemExit(1)
if result.get("result") != "PASS":
    print("拒收：result 不是 PASS（%s）" % result.get("result"))
    raise SystemExit(2)
try:
    fail = int(result.get("fail", "-1"))
    skip = int(result.get("skip", "-1"))
    checks = int(result.get("checks", "0"))
    passed = int(result.get("pass", "-1"))
    exit_code = int(result.get("exitCode", "-1"))
except Exception:
    print("拒收：计数缺失/非法")
    raise SystemExit(1)
if fail != 0 or skip != 0:
    print("拒收：PASS 但 fail=%d skip=%d（SKIP/FAIL 不得算 PASS）" % (fail, skip))
    raise SystemExit(1)
if exit_code != 0:
    print("拒收：PASS 但 exitCode=%d" % exit_code)
    raise SystemExit(1)
if checks <= 0 or passed <= 0:
    print("拒收：PASS 但 checks=%d pass=%d（无真实断言）" % (checks, passed))
    raise SystemExit(1)
if passed != checks:
    print("拒收：PASS 但 pass=%d != checks=%d" % (passed, checks))
    raise SystemExit(1)
try:
    log = open(path + "/run.log", encoding="utf-8", errors="replace").read()
    checks_file = open(path + "/checks.txt", encoding="utf-8", errors="replace").read()
except Exception:
    print("拒收：缺少 run.log/checks.txt")
    raise SystemExit(1)
if re.search(r"^(FAIL|SKIP|BLOCKED)\s", log, re.M):
    print("拒收：PASS 但 run.log 存在 FAIL/SKIP/BLOCKED 行（旧日志/假 PASS）")
    raise SystemExit(1)
if "未通过" in log or "B禁" in log:
    print("拒收：PASS 但 run.log 记录未通过")
    raise SystemExit(1)
ids = [ln.strip() for ln in checks_file.splitlines() if ln.strip()]
if len(ids) != checks or len(set(ids)) != len(ids):
    print("拒收：checks.txt 条目=%d 唯一=%d，声明 checks=%d" % (len(ids), len(set(ids)), checks))
    raise SystemExit(1)
log_ids = re.findall(r"^PASS\s+(\S+)\s", log, re.M)
if len(log_ids) != passed or len(set(log_ids)) != len(log_ids):
    print("拒收：run.log PASS 行=%d 唯一=%d，声明 pass=%d" % (len(log_ids), len(set(log_ids)), passed))
    raise SystemExit(1)
if set(log_ids) != set(ids):
    missing = sorted(set(ids) - set(log_ids))
    extra = sorted(set(log_ids) - set(ids))
    print("拒收：checks/run.log 不一致 missing=%s extra=%s" % (missing[:5], extra[:5]))
    raise SystemExit(1)
print("接受：证据与计数一致")
raise SystemExit(0)
PYEOF
}

# ---------------------------------------------------------------------------
# 用例
# ---------------------------------------------------------------------------

case_self_verifies() {
  run_case "e2e-self-verify" zero "sv_detects_legacy_routes" \
    bash scripts/p2-e2e.sh --self-verify
  run_case "e2e-self-verify-private-leak" zero "sv_detects_reporter_leak" \
    bash scripts/p2-e2e.sh --self-verify
  run_case "e2e-self-verify-fake-pass" zero "sv_detects_fake_pass" \
    bash scripts/p2-e2e.sh --self-verify
  run_case "mirror-self-verify" zero "sv_detects_forwarded_credentials" \
    bash scripts/p2-mirror-e2e.sh --self-verify
  run_case "mirror-self-verify-write" zero "sv_detects_write_accepted" \
    bash scripts/p2-mirror-e2e.sh --self-verify
}

case_migration_missed_drop() {
  run_case "migration-self-verify-missed-drop" zero "sv_detects_missing_drop" \
    bash scripts/p2-migration-drill.sh --self-verify
}

case_e2e_p1_only_product() {
  local port
  port="$(free_port)"
  local pid
  pid="$(start_stub "e2e-p1-only-product" "http://127.0.0.1:${port}/healthz" \
    bash -c "exec python3 '$TMP/p1-only-stub.py' '$port'")" || {
    CASE_TOTAL=$((CASE_TOTAL + 1)); CASE_BAD=$((CASE_BAD + 1)); BAD_NAMES+=("e2e-p1-only-product")
    return 0
  }
  run_case "e2e-p1-only-product" one "S05_public_work" \
    env YAJI_E2E_BASE_URL="http://127.0.0.1:${port}" \
        YAJI_E2E_EXPECT_INSTANCE_ID="yaji-p2-negative-stub" \
        YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:${port}" \
        YAJI_E2E_STRICT=1 YAJI_E2E_KEEP=1 \
        bash scripts/p2-e2e.sh
  kill "$pid" >/dev/null 2>&1 || true
}

case_bad_mirror() {
  run_case "mirror-bad-implementation" one "FAIL" \
    env YAJI_MIRROR_E2E_MIRROR_CMD="python3 '$TMP/bad-mirror.py'" \
        YAJI_MIRROR_E2E_TTL_WAIT=1 \
        YAJI_MIRROR_E2E_SYNC_TIMEOUT=3 \
        bash scripts/p2-mirror-e2e.sh
}

case_refusals() {
  run_case "e2e-refuse-dev-instance" two "DEV_INSTANCE_REFUSED" \
    env YAJI_E2E_BASE_URL="http://127.0.0.1:8088" \
        YAJI_E2E_EXPECT_INSTANCE_ID="yaji-local" \
        YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:8088" \
        YAJI_E2E_STRICT=1 bash scripts/p2-e2e.sh
  run_case "e2e-refuse-missing-params" two "ISOLATION_REQUIRED" \
    env -u YAJI_E2E_BASE_URL -u YAJI_E2E_EXPECT_INSTANCE_ID -u YAJI_E2E_ALLOWED_ORIGINS \
        bash scripts/p2-e2e.sh
  # 复用旧证据目录必须拒绝（不得用旧日志冒充新 PASS）。
  mkdir -p "$OUT/gate-evidence/nc-reuse-old/e2e"
  run_case "e2e-refuse-old-evidence-dir" two "拒绝复用" \
    env YAJI_E2E_BASE_URL="http://127.0.0.1:1" \
        YAJI_E2E_EXPECT_INSTANCE_ID="yaji-p2-qa-reuse" \
        YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:1" \
        YAJI_P2_EVIDENCE_ROOT="$OUT/gate-evidence" \
        YAJI_P2_RUN_ID="nc-reuse-old" \
        bash scripts/p2-e2e.sh
}

case_fake_pass_auditor() {
  local dir="$OUT/cases/fake-pass-auditor"
  mkdir -p "$dir/forged" "$dir/clean" "$dir/forged-dup" "$dir/forged-count"
  # 伪造：result=PASS 但 run.log 含 FAIL、且 pass/skip 计数被篡改。
  printf 'script=fake\nresult=PASS\npass=3\nfail=0\nskip=0\nchecks=3\nexitCode=0\n' >"$dir/forged/result.txt"
  printf 'PASS M01.1 ok\nFAIL M01.2 契约不符\nPASS M01.3 ok\n' >"$dir/forged/run.log"
  printf 'M01.1\nM01.2\nM01.3\n' >"$dir/forged/checks.txt"
  # 干净证据：必须被接受。
  printf 'script=fake\nresult=PASS\npass=2\nfail=0\nskip=0\nchecks=2\nexitCode=0\n' >"$dir/clean/result.txt"
  printf 'PASS M01.1 ok\nPASS M01.2 ok\n' >"$dir/clean/run.log"
  printf 'M01.1\nM01.2\n' >"$dir/clean/checks.txt"
  # 新审计断言：重复 ID、pass/checks 不一致必须各自被拒。
  printf 'script=fake\nresult=PASS\npass=3\nfail=0\nskip=0\nchecks=3\nexitCode=0\n' >"$dir/forged-dup/result.txt"
  printf 'PASS M01.1 ok\nPASS M01.1 dup\nPASS M01.2 ok\n' >"$dir/forged-dup/run.log"
  printf 'M01.1\nM01.1\nM01.2\n' >"$dir/forged-dup/checks.txt"
  printf 'script=fake\nresult=PASS\npass=2\nfail=0\nskip=0\nchecks=3\nexitCode=0\n' >"$dir/forged-count/result.txt"
  printf 'PASS M01.1 ok\nPASS M01.2 ok\nPASS M01.3 ok\n' >"$dir/forged-count/run.log"
  printf 'M01.1\nM01.2\nM01.3\n' >"$dir/forged-count/checks.txt"
  local rc=0
  python3 "$TMP/audit-evidence.py" "$dir/forged" >"$dir/forged.audit.log" 2>&1 || rc=$?
  local rc2=0
  python3 "$TMP/audit-evidence.py" "$dir/clean" >"$dir/clean.audit.log" 2>&1 || rc2=$?
  local rc3=0 rc4=0
  python3 "$TMP/audit-evidence.py" "$dir/forged-dup" >"$dir/forged-dup.audit.log" 2>&1 || rc3=$?
  python3 "$TMP/audit-evidence.py" "$dir/forged-count" >"$dir/forged-count.audit.log" 2>&1 || rc4=$?
  CASE_TOTAL=$((CASE_TOTAL + 1))
  if [[ "$rc" -ne 0 && "$rc2" -eq 0 && "$rc3" -ne 0 && "$rc4" -ne 0 ]]; then
    CASE_OK=$((CASE_OK + 1))
    printf 'case=fake-pass-auditor\nresult=AS_EXPECTED\nforgedExit=%s cleanExit=%s dupExit=%s countExit=%s\n' "$rc" "$rc2" "$rc3" "$rc4" >"$dir/result.txt"
    say "PASS  负控 fake-pass-auditor：伪造/重复 ID/计数不符均被拒（${rc}/${rc3}/${rc4}），干净证据被接受"
  else
    CASE_BAD=$((CASE_BAD + 1)); BAD_NAMES+=("fake-pass-auditor")
    printf 'case=fake-pass-auditor\nresult=UNEXPECTED\nforgedExit=%s cleanExit=%s dupExit=%s countExit=%s\n' "$rc" "$rc2" "$rc3" "$rc4" >"$dir/result.txt"
    say "FAIL  负控 fake-pass-auditor：审计未能区分伪造/干净证据（forged=${rc} clean=${rc2}）"
  fi
}

case_nc_self_test() {
  run_case "nc-self-test" one "门禁未按预期失败" \
    bash scripts/p2-negative-controls.sh --self-test
}

nc_self_test_mode() {
  section "自测：用“永远 exit 0”的假门禁验证负控自身会失败"
  run_case "selftest-broken-gate" one "" true
  say ""
  say "自测期望本脚本以非零退出（用例标记了假门禁未按预期失败）"
}

# ---------------------------------------------------------------------------
# self-check（不执行门禁）
# ---------------------------------------------------------------------------

self_check() {
  section "自检（不执行门禁）"
  local self_rc=0 script
  for script in p2-e2e.sh p2-mirror-e2e.sh p2-migration-drill.sh p2-negative-controls.sh; do
    if [[ -f "$ROOT/scripts/$script" ]]; then
      if bash -n "$ROOT/scripts/$script"; then say "PASS  自检 ${script} bash -n"; else say "FAIL  自检 ${script} bash -n"; self_rc=1; fi
    else
      say "SKIP  自检 ${script} 不存在（同批脚本缺失）"
    fi
  done
  if command -v shellcheck >/dev/null 2>&1; then
    shellcheck -S error "$0" && say "PASS  自检 shellcheck" || { say "FAIL  自检 shellcheck"; self_rc=1; }
  else
    say "SKIP  自检 shellcheck 未安装"
  fi
  command -v python3 >/dev/null 2>&1 && say "PASS  自检 python3" || self_rc=1
  command -v curl >/dev/null 2>&1 && say "PASS  自检 curl" || self_rc=1
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    say "PASS  自检 docker（migration-self-verify 需要）"
  else
    say "BLOCKED  自检 docker 不可用：migration 负控无法执行（记录 blocker）"
  fi
  say ""
  say "用例清单："
  say "  e2e-self-verify ×3 / mirror-self-verify ×2 / migration-self-verify"
  say "  e2e-p1-only-product / mirror-bad-implementation"
  say "  e2e-refuse-dev-instance / e2e-refuse-missing-params / e2e-refuse-old-evidence-dir"
  say "  fake-pass-auditor / nc-self-test"
  return "$self_rc"
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------

{
  echo "script=$SCRIPT_NAME"
  echo "runId=${RUN_LABEL}"
  echo "tag=$TAG"
  echo "mode=$MODE"
  echo "startedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "gitBranch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "evidenceDir=$OUT"
  echo "python=$(command -v python3 || echo none)"
  echo "curl=$(command -v curl || echo none)"
  echo "docker=$(command -v docker || echo none)"
  echo "go=$(command -v go || echo none)"
} >"$META"

say "雅集 P2 负向控制（mode=${MODE}）"
say "证据目录：$OUT"

case "$MODE" in
  self-check)
    if ! self_check; then
      say "自检失败。"
      exit 1
    fi
    say ""
    say "自检完成：用例脚本语法/依赖满足。"
    exit 0
    ;;
  self-test)
    nc_self_test_mode
    say ""
    say "自测结束：若用例全部按预期失败，本脚本 exit 1。"
    exit 1
    ;;
esac

require_cmd python3
require_cmd curl

# live 前置：4 个门禁脚本必须存在；migration-self-verify 需要 docker。
missing=()
for script in p2-e2e.sh p2-mirror-e2e.sh p2-migration-drill.sh; do
  [[ -f "$ROOT/scripts/$script" ]] || missing+=("$script")
done
if ((${#missing[@]} > 0)); then
  say "BLOCKED  GATES_MISSING：缺少门禁脚本 ${missing[*]}"
  exit 3
fi
if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  say "BLOCKED  DOCKER_UNAVAILABLE：无法执行真实迁移漏 drop 负控（需要一次性 PG）"
  exit 3
fi

write_p1_only_stub
write_bad_mirror_stub
write_audit_py

section "A. 门禁自检负控（合成错误必须被检出）"
case_self_verifies
case_migration_missed_drop

section "B. 受控错误产品/坏镜像（live 门禁必须非零）"
case_e2e_p1_only_product
case_bad_mirror

section "C. 默认拒绝（开发实例/缺参数/复用旧证据）"
case_refusals

section "D. 假 PASS 证据审计"
case_fake_pass_auditor

section "E. 负控自身能失败（元负控）"
case_nc_self_test

section "汇总"
say "用例 ${CASE_TOTAL} 个：按预期 ${CASE_OK}，未按预期 ${CASE_BAD}，SKIP ${CASE_SKIP}"
if [[ "$CASE_BAD" -gt 0 ]]; then
  say "未按预期的用例：${BAD_NAMES[*]}"
  exit 1
fi
if [[ "$CASE_SKIP" -gt 0 ]]; then
  say "存在 SKIP 用例（不算通过）：${SKIP_NAMES[*]}"
  exit 3
fi
say "负向控制通过：所有应失败场景均被判失败，且负控自身可失败。"
exit 0
