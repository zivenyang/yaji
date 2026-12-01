#!/usr/bin/env bash
# =============================================================================
# 用途：P1 验收门禁（scripts/p1-e2e.sh）的负向控制。
#
# 独立评审 P1-05 要求门禁"可失败"：错误凭据、错误正文、证据写入失败、错误目标、
# 未授权实例都必须让 e2e 以非零退出并输出缺项。本脚本对每种情况运行一次
# STRICT 模式 e2e，断言"必须非零"，否则视为门禁失效（本脚本自身退出非零）。
#
# 使用（只对一次性隔离实例运行，禁止指向共享/开发实例）：
#   YAJI_E2E_BASE_URL=http://127.0.0.1:28092 \
#   YAJI_E2E_PREVIEW_BASE_URL=http://127.0.0.1:28093 \
#   YAJI_E2E_ALLOWED_ORIGINS=http://127.0.0.1:28092 \
#   YAJI_E2E_EXPECT_INSTANCE_ID=yaji-p1-qa-final2 \
#   YAJI_E2E_OUT_DIR=docs/verification/p1-remediation/negative-controls \
#   bash scripts/p1-e2e-negative-controls.sh
#
# 环境变量（本脚本）：
#   YAJI_E2E_BASE_URL / YAJI_E2E_PREVIEW_BASE_URL  隔离实例地址（必填）
#   YAJI_E2E_ALLOWED_ORIGINS                        e2e 允许目标 allowlist（必填）
#   YAJI_E2E_EXPECT_INSTANCE_ID                     e2e 期望实例 ID（必填）
#   YAJI_E2E_CORRECT_PASSWORD                       正确密码（默认 yaji-dev-only）
#   YAJI_E2E_OUT_DIR                                负控证据目录（必填，唯一新建）
#
# 每个 case：写 <out>/<case>/e2e.log 与 result.txt；失败用例列出证据路径。
# 全部 case 都按预期非零 → exit 0；任一 case 意外为 0 → exit 1（门禁漏洞）。
# =============================================================================
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE="${YAJI_E2E_BASE_URL:-}"
PREVIEW="${YAJI_E2E_PREVIEW_BASE_URL:-}"
ALLOWED="${YAJI_E2E_ALLOWED_ORIGINS:-}"
EXPECT_ID="${YAJI_E2E_EXPECT_INSTANCE_ID:-}"
PASS="${YAJI_E2E_CORRECT_PASSWORD:-yaji-dev-only}"
OUT_ROOT="${YAJI_E2E_OUT_DIR:-}"
RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"

fail() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }

[[ -n "$BASE" && -n "$PREVIEW" ]] || fail "必须显式提供 YAJI_E2E_BASE_URL / YAJI_E2E_PREVIEW_BASE_URL（隔离实例）"
[[ -n "$ALLOWED" && -n "$EXPECT_ID" ]] || fail "必须显式提供 YAJI_E2E_ALLOWED_ORIGINS / YAJI_E2E_EXPECT_INSTANCE_ID"
[[ -n "$OUT_ROOT" ]] || fail "必须显式提供 YAJI_E2E_OUT_DIR（唯一输出目录）"
if [[ -e "$OUT_ROOT" ]]; then
  fail "输出目录已存在，拒绝复用：${OUT_ROOT}（每次负控使用唯一目录）"
fi
mkdir -p "$OUT_ROOT/$RUN_ID" || fail "无法创建输出目录"
OUT="$OUT_ROOT/$RUN_ID"
printf 'runId=%s\nbase=%s\npreview=%s\n' "$RUN_ID" "$BASE" "$PREVIEW" >"$OUT/context.txt"

FAILED=0
declare -a CASES=()

# run_case <name> <expect-contains> [env assignments...]
# 说明：<expect-contains> 为期望出现在 e2e 日志中的关键缺失项/错误文本（空表示不校验）。
run_case() {
  local name="$1" want="$2"
  shift 2
  local dir="$OUT/$name"
  mkdir -p "$dir"
  local log="$dir/e2e.log"
  local rc=0
  env YAJI_BASE_URL="$BASE" YAJI_PREVIEW_BASE_URL="$PREVIEW" \
    YAJI_E2E_ALLOWED_ORIGINS="$ALLOWED" YAJI_E2E_EXPECT_INSTANCE_ID="$EXPECT_ID" \
    YAJI_E2E_STRICT=1 YAJI_E2E_KEEP=0 YAJI_E2E_OUT="$dir/evidence" "$@" \
    bash scripts/p1-e2e.sh >"$log" 2>&1 || rc=$?
  local ok=0
  if [[ "$rc" -eq 0 ]]; then
    ok=0
    printf 'FAIL  负控 %s：e2e 在应失败场景下仍 exit 0（门禁失效）\n' "$name" >&2
  else
    ok=1
    if [[ -n "$want" ]] && ! grep -Fq "$want" "$log"; then
      ok=0
      printf 'FAIL  负控 %s：exit %s 但日志缺少期望文本 %q\n' "$name" "$rc" "$want" >&2
    else
      printf 'PASS  负控 %s：exit %s%s\n' "$name" "$rc" "${want:+（含「${want}」）}"
    fi
  fi
  printf 'case=%s\nexit=%s\nexpectNonZero=yes\nexpectText=%s\nresult=%s\n' \
    "$name" "$rc" "$want" "$([[ "$ok" == 1 ]] && echo PASS || echo FAIL)" >"$dir/result.txt"
  CASES+=("$name")
  [[ "$ok" == 1 ]] || FAILED=$((FAILED + 1))
}

# case 1：错误 admin 凭据 —— 严格模式必须非零并输出缺项标记。
run_case "wrong-admin-password" "ADMIN_CREDENTIALS_MISSING" \
  YAJI_E2E_ADMIN=admin YAJI_E2E_ADMIN_PASSWORD="definitely-wrong-$(date +%s)"

# case 2：错误目标（端口不可达）—— 必须非零。
run_case "unreachable-target" "SESSION_UNREADABLE" \
  YAJI_BASE_URL="http://127.0.0.1:1" YAJI_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:1"

# case 3：错误正文（健康检查 200 但 JSON 全错）—— 必须非零并识别会话 JSON 非法。
STUB_PORT="$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
)"
python3 - "$STUB_PORT" <<'PY' &
import http.server, json, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body=json.dumps({"unexpected":True}).encode()
        self.send_response(200); self.send_header("Content-Type","application/json")
        self.send_header("Content-Length",str(len(body))); self.end_headers(); self.wfile.write(body)
    do_POST=do_PATCH=do_PUT=do_DELETE=do_GET
    def log_message(self,*a): pass
http.server.HTTPServer(("127.0.0.1",int(sys.argv[1])),H).serve_forever()
PY
STUB_PID=$!
sleep 0.5
run_case "wrong-body-stub" "INSTANCE_SESSION_INVALID" \
  YAJI_BASE_URL="http://127.0.0.1:$STUB_PORT" YAJI_PREVIEW_BASE_URL="$PREVIEW" \
  YAJI_E2E_ALLOWED_ORIGINS="http://127.0.0.1:$STUB_PORT"
kill "$STUB_PID" 2>/dev/null || true
wait "$STUB_PID" 2>/dev/null || true

# case 4：证据目录不可写 —— 必须非零（不能因证据写失败而假通过）。
run_case "unwritable-evidence" "证据" \
  YAJI_E2E_OUT="/proc/p1-e2e-unwritable-$RUN_ID"

# case 5：目标不在 allowlist —— 必须非零（P1-06 隔离默认）。
run_case "origin-not-allowlisted" "allowlist" \
  YAJI_E2E_ALLOWED_ORIGINS="http://not-the-target.invalid"

printf '\n负向控制结果：%d 个 case，%d 个未按预期失败\n' "${#CASES[@]}" "$FAILED"
printf '证据：%s\n' "$OUT"
if ((FAILED > 0)); then
  printf '门禁负向控制未通过：存在应失败却通过的场景。\n' >&2
  exit 1
fi
printf '门禁负向控制通过：所有应失败场景均非零且有关键缺项。\n'
exit 0
