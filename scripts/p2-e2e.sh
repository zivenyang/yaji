#!/usr/bin/env bash
# =============================================================================
# 用途：雅集 P2 严格验收 e2e（HTTP + MCP）。默认 YAJI_E2E_STRICT=1，SKIP 不算 PASS。
#
# P2 契约事实源：docs/publish-model-p2-plan.md §2/§3/§5/§9 与 docs/api-contract.md §6/§7。
# 覆盖 10 类场景（每类拆多条真实断言；最后核对检查清单无漏项）：
#   1) 公开 Issue：匿名读（列表/详情/缓存头）、登录创建、匿名写 401、按 ID 读、筛选。
#   2) 评论：登录评论/作者编辑/越权拒绝/所有者软删。
#   3) 内部 Issue 可见性：匿名/非参与者 404、指派后参与者可读可评论、不出现在匿名列表；
#      私有作品不能创建 public Issue；作品转私后旧 Issue URL 失效（effective 可见性）。
#   4) 所有者生命周期：编辑/关闭(必填 reason)/重开/锁定/解锁/标签 CRUD/指派/软删/时间线。
#   5) 管理员治理边界：hide/unhide/删违规评论；不能关闭/重开/加标签/改可见性/替作者决策；
#      私有作品 Issue 不可治理；admin overview 计数。
#   6) 举报：提交者只看自己、无 internalReason、管理员队列含 reporter/internalReason、
#      reviewing/resolved/终态 409、处置不自动下架；旧 feedback 路由 404。
#   7) 通知：issue_opened/commented/closed/assigned、takedown/restored/quarantined/
#      appeal_decided、未读/已读/全部已读、无举报人身份/内部理由、不能标记他人通知。
#   8) 归档/下架/隔离冻结与恢复：归档写 409、下架公开面 410/404、owner 可读、写拒绝、
#      恢复、版本隔离/恢复、申诉链路。
#   9) Agent-only MCP：OAuth PKCE → initialize → tools/list（旧工具删除）→
#      创建工作→Issue→评论→关闭→举报→通知已读→查状态，失败带 nextSteps。
#  10) 破坏性计数/Web 语义：/api/me stats、admin overview、分页/游标、IssueView 字段、
#      私有缓存头、严格 JSON unknown_field、admin mirror 端点。
#
# 用法：
#   YAJI_E2E_BASE_URL=http://127.0.0.1:28092 \
#   YAJI_E2E_EXPECT_INSTANCE_ID=yaji-p2-qa-1 \
#   YAJI_E2E_ALLOWED_ORIGINS=http://127.0.0.1:28092 \
#   bash scripts/p2-e2e.sh
#   bash scripts/p2-e2e.sh --dry-run      # 自检：语法/依赖/检查清单覆盖（不联网）
#   bash scripts/p2-e2e.sh --self-verify  # 负控自检：证明隐私/越权/旧路由/假 PASS 会失败
#   bash scripts/p2-e2e.sh --help
#
# 环境变量：
#   YAJI_E2E_BASE_URL / YAJI_E2E_EXPECT_INSTANCE_ID / YAJI_E2E_ALLOWED_ORIGINS（live 必填）
#   YAJI_E2E_STRICT         默认 1（严格）；0=开发模式（SKIP 仍不算 PASS，但退出码可为 0）
#   YAJI_DEV_PASSWORD       开发样例密码，默认 yaji-dev-only
#   YAJI_E2E_USER / YAJI_E2E_OTHER / YAJI_E2E_ADMIN  默认 linjian / mingjing / admin
#   YAJI_E2E_MCP_TOKEN      可选已有用户 Bearer；缺省走 OAuth PKCE
#   YAJI_E2E_KEEP           1=保留创建的作品（默认清理）
#   YAJI_P2_EVIDENCE_ROOT   证据根目录，默认 docs/verification/p2
#   YAJI_P2_RUN_ID          共享 runId（证据写到 <root>/<runId>/e2e/）
#   YAJI_E2E_ALLOW_DEV_INSTANCE=1  显式允许 yaji-local/8088 开发实例（默认拒绝）
#   YAJI_E2E_ISOLATED=1      自建一次性隔离栈（docker PG+RustFS+本地 yajid 随机端口、
#                            随机实例 ID、自动 seed），跑完销毁；此时无需外部 BASE_URL。
#
# 隔离：必须显式目标 + 实例 ID 校验 + origin allowlist；默认拒绝开发实例
# （instance.id 为 yaji-local 系列或 origin 为 8088 且未显式 override）。不连数据库、
# 不触碰共享实例；测试数据用随机标题并在结束时删除。
#
# 证据：<out>/run.log、metadata.txt、result.txt、checks.txt、actions/<id>.json|meta。
# 不保存 Cookie/CSRF/Bearer/密码原值（证据递归脱敏）。
#
# 退出码：0 严格通过；1 契约失败/SKIP/漏项；2 拒绝运行/前置不满足；3 阻塞
#         （实例不可达/实现未合并）；4 用法错误。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_E2E_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="e2e"
SCRIPT_NAME="p2-e2e.sh"
EVIDENCE_ROOT="${YAJI_P2_EVIDENCE_ROOT:-$ROOT/docs/verification/p2}"
BASE_URL="${YAJI_E2E_BASE_URL:-}"
BASE_URL="${BASE_URL%/}"
EXPECT_INSTANCE_ID="${YAJI_E2E_EXPECT_INSTANCE_ID:-}"
ALLOWED_ORIGINS="${YAJI_E2E_ALLOWED_ORIGINS:-}"
STRICT="${YAJI_E2E_STRICT:-1}"
KEEP="${YAJI_E2E_KEEP:-0}"
DEV_PASSWORD="${YAJI_DEV_PASSWORD:-yaji-dev-only}"
E2E_USER="${YAJI_E2E_USER:-linjian}"
E2E_OTHER="${YAJI_E2E_OTHER:-mingjing}"
E2E_ADMIN="${YAJI_E2E_ADMIN:-admin}"
MCP_TOKEN_IN="${YAJI_E2E_MCP_TOKEN:-}"
ALLOW_DEV="${YAJI_E2E_ALLOW_DEV_INSTANCE:-0}"
ISOLATED="${YAJI_E2E_ISOLATED:-0}"
PG_IMAGE="${YAJI_E2E_PG_IMAGE:-postgres:16-alpine}"
RUSTFS_IMAGE="${YAJI_E2E_RUSTFS_IMAGE:-rustfs/rustfs:1.0.7}"
FIXTURE_HTML="$ROOT/backend/testdata/p1/single-html/hello.html"
RUN_TITLE="P2 E2E $(date -u +%Y%m%dT%H%M%SZ) $$"

MODE="live"
for arg in "$@"; do
  case "$arg" in
    --dry-run|--self-check) MODE="self-check" ;;
    --self-verify) MODE="self-verify" ;;
    --live) MODE="live" ;;
    -h|--help)
      sed -n '2,72p' "$0" | sed 's/^# \{0,1\}//'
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
mkdir -p "$OUT/actions" 2>/dev/null || {
  printf 'FAIL  证据目录不可写：%s\n' "$OUT" >&2
  exit 2
}
RUN_LOG="$OUT/run.log"
META="$OUT/metadata.txt"
RESULT="$OUT/result.txt"
CHECKS="$OUT/checks.txt"
: >"$RUN_LOG"
: >"$META"
: >"$CHECKS"

PASS=0
FAIL=0
SKIP=0
BLOCKED=0
CHECK_TOTAL=0
EVIDENCE_FAIL=0
CLEANUP_FAIL=0
SCENARIO_TOTAL=0
FAIL_IDS=()
SKIPPED_IDS=()
FINISHED=0
CLEANUP_DONE=0
ISO_NETWORK=""
ISO_PG=""
ISO_RUSTFS=""
ISO_APP_PID=""
ISO_WORKDIR=""
TMP="$(mktemp -d)"
BODY="$TMP/last-body"
HDRS="$TMP/last-headers"
LAST_METHOD=""
LAST_PATH=""
LAST_CODE="000"
JAR_USER="$TMP/user.cookies"
JAR_OTHER="$TMP/other.cookies"
JAR_ADMIN="$TMP/admin.cookies"
: >"$JAR_USER"; : >"$JAR_OTHER"; : >"$JAR_ADMIN"
CSRF_USER=""
CSRF_OTHER=""
CSRF_ADMIN=""
USER_ID=""
OTHER_ID=""
ADMIN_ID=""
WORK_PUB=""
WORK_PUB2=""
WORK_PRIV=""
PUB_VERSION_ID=""
PUB2_VERSION_ID=""
PRIV_VERSION_ID=""
I1_ID=""; I1_NUM=""
I2_ID=""; I2_NUM=""
I3_ID=""; I3_NUM=""
I4_ID=""; I4_NUM=""
I5_ID=""; I5_NUM=""
I7_ID=""; I7_NUM=""
LABEL_ID=""
PUBLIC_OPEN_COUNT=""
REPORT_ID=""
AGENT_WORK=""
AGENT_ISSUE_ID=""
AGENT_ISSUE_NUM=""
MCP_TOKEN=""
MCP_ADMIN_TOKEN=""
SCOPE_FEEDBACK_TOKEN=""
SCOPE_PUBLISH_TOKEN=""
SCOPE_ISSUE_ID=""
SCOPE_ISSUE_NUM=""
PRIVATE_REPORT_ID=""
ADMIN_READ_TOKEN=""
DEFAULT_OAUTH_SCOPE="yaji:read yaji:social yaji:feedback yaji:publish yaji:admin"
CHECK_REASON=""
CHECK_NOTE=""

say() { printf '%s\n' "$*" | tee -a "$RUN_LOG"; }
section() { say ""; say "== $* =="; }

pass_check() {
  local id="$1" label="$2" note="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  PASS=$((PASS + 1))
  [ -n "$note" ] && suffix="（${note}）"
  printf '%s\n' "$id" >>"$CHECKS"
  say "PASS  $id  $label$suffix"
}

fail_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  FAIL=$((FAIL + 1))
  FAIL_IDS+=("$id")
  printf '%s\n' "$id" >>"$CHECKS"
  [ -n "$reason" ] && suffix="：${reason}"
  say "FAIL  $id  $label$suffix"
}

skip_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  SKIP=$((SKIP + 1))
  SKIPPED_IDS+=("$id")
  printf '%s\n' "$id" >>"$CHECKS"
  [ -n "$reason" ] && suffix="：${reason}"
  say "SKIP  $id  $label$suffix"
}

blocked_item() {
  local id="$1" reason="$2"
  BLOCKED=$((BLOCKED + 1))
  say "BLOCKED  $id  $reason"
}

write_result() {
  local rc="$1" status="$2"
  {
    echo "script=$SCRIPT_NAME"
    echo "mode=$MODE"
    echo "strict=$STRICT"
    echo "result=$status"
    echo "exitCode=$rc"
    echo "pass=$PASS"
    echo "fail=$FAIL"
    echo "skip=$SKIP"
    echo "blocked=$BLOCKED"
    echo "checks=$CHECK_TOTAL"
    echo "failedIds=${FAIL_IDS[*]:-}"
    echo "skippedIds=${SKIPPED_IDS[*]:-}"
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$RESULT"
  {
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "pass=$PASS fail=$FAIL skip=$SKIP blocked=$BLOCKED checks=$CHECK_TOTAL"
    echo "result=$status"
  } >>"$META"
}

cleanup_works() {
  local failed=0 id
  for id in "$AGENT_WORK" "$WORK_PRIV" "$WORK_PUB2" "$WORK_PUB"; do
    [[ -n "$id" ]] || continue
    http_req POST "/api/works/$id/unarchive" '{}' user >/dev/null 2>&1 || true
    http_req DELETE "/api/works/$id" "" user
    case "$LAST_CODE" in
      200|201|204|404) ;;
      *) failed=$((failed + 1)); say "WARN  清理作品失败：${id} HTTP ${LAST_CODE}" ;;
    esac
  done
  return "$failed"
}

cleanup() {
  set +e
  if [[ "$CLEANUP_DONE" == "1" ]]; then rm -rf -- "$TMP"; return 0; fi
  CLEANUP_DONE=1
  if [[ "$MODE" == "live" && "$KEEP" != "1" ]]; then
    if ! cleanup_works >"$TMP/cleanup.log" 2>&1; then
      CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
    fi
    cp -f "$TMP/cleanup.log" "$OUT/cleanup.log" 2>/dev/null || true
  fi
  if ! cleanup_isolated_stack; then
    CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
  fi
  rm -rf -- "$TMP"
  return 0
}

finish() {
  local rc=$?
  set +e
  if [[ "$FINISHED" == "1" ]]; then return; fi
  FINISHED=1
  cleanup
  if [[ "$rc" -eq 0 && "$MODE" == "live" ]]; then
    local minimum_checks=$(( ${#LIVE_CHECK_IDS[@]} + 2 )) # 业务清单 + inventory/evidence 两项
    if [[ "$CHECK_TOTAL" -lt "$minimum_checks" || "$PASS" -eq 0 ]]; then
      say "FAIL  门禁未执行完整：checks=${CHECK_TOTAL} pass=${PASS}，最少 ${minimum_checks}"
      rc=1
    fi
    if [[ "$FAIL" -gt 0 || ( "$STRICT" == "1" && ( "$SKIP" -gt 0 || "$BLOCKED" -gt 0 ) ) || "$EVIDENCE_FAIL" -gt 0 || "$CLEANUP_FAIL" -gt 0 ]]; then
      rc=1
    fi
  fi
  local status
  case "$MODE" in
    self-check) if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-CHECK-PASS"; else status="SELF-CHECK-FAIL"; fi ;;
    self-verify) if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-VERIFY-PASS"; else status="SELF-VERIFY-FAIL"; fi ;;
    *)
      case "$rc" in
        0) if [[ "$FAIL" -eq 0 && "$SKIP" -eq 0 && "$BLOCKED" -eq 0 ]]; then status="PASS"; else status="INCOMPLETE"; fi ;;
        2) status="REFUSED" ;;
        3) status="BLOCKED" ;;
        *) status="FAIL" ;;
      esac
      ;;
  esac
  write_result "$rc" "$status"
  exit "$rc"
}
trap finish EXIT

# ---------------------------------------------------------------------------
# 基础工具
# ---------------------------------------------------------------------------

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || {
    say "FAIL  PRECHECK_MISSING_TOOL：缺少命令 $1"
    exit 2
  }
}
require_cmd curl
require_cmd python3

file_sha() { shasum -a 256 "$1" | awk '{print $1}'; }

json_path() { # json_path <file> <dotted.path>
  python3 - "$1" "${2:-}" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    sys.exit(1)
path = sys.argv[2]
for part in [p for p in path.split(".") if p]:
    if isinstance(cur, list):
        try:
            cur = cur[int(part)]
        except Exception:
            sys.exit(1)
    elif isinstance(cur, dict):
        if part not in cur:
            sys.exit(1)
        cur = cur[part]
    else:
        sys.exit(1)
if cur is None:
    print("null")
elif isinstance(cur, bool):
    print("true" if cur else "false")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
else:
    print(cur)
PY
}

jget() { json_path "$BODY" "${1:-}"; }
jhas() { json_path "$BODY" "${1:-}" >/dev/null 2>&1; }
jlen() { python3 - "$BODY" "${1:-}" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print(-1); raise SystemExit
for part in [p for p in sys.argv[2].split(".") if p]:
    if isinstance(cur, dict) and part in cur:
        cur = cur[part]
    else:
        print(-1); raise SystemExit
print(len(cur) if isinstance(cur, (list, dict)) else -1)
PY
}
hdr() { # hdr <name>
  awk -v want="$(printf '%s' "$1" | tr 'A-Z' 'a-z')" '
    { line=$0; sub(/\r$/, "", line); low=tolower(line);
      if (index(low, want ":")==1) { sub(/^[^:]*:[ ]*/, "", line); print line; exit } }' "$HDRS" 2>/dev/null
}

# http_req <method> <path> [body] [auth: user|other|admin|anon]
http_req() {
  local method="$1" path="$2" body="${3:-}" auth="${4:-user}"
  LAST_METHOD="$method"; LAST_PATH="$path"
  local url="$BASE_URL$path"
  local -a args=(-sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X "$method")
  local jar="" csrf=""
  case "$auth" in
    user) jar="$JAR_USER"; csrf="$CSRF_USER" ;;
    other) jar="$JAR_OTHER"; csrf="$CSRF_OTHER" ;;
    admin) jar="$JAR_ADMIN"; csrf="$CSRF_ADMIN" ;;
    userjar) jar="$JAR_USER" ;;
    otherjar) jar="$JAR_OTHER" ;;
    adminjar) jar="$JAR_ADMIN" ;;
    anon) ;;
    *) say "未知 auth=$auth"; LAST_CODE="000"; return 2 ;;
  esac
  if [[ -n "$jar" ]]; then args+=(-b "$jar" -c "$jar"); fi
  case "$method" in GET|HEAD) ;; *) [[ -n "$csrf" ]] && args+=(-H "X-CSRF-Token: $csrf") ;; esac
  if [[ -n "$body" ]]; then args+=(-H 'Content-Type: application/json' --data "$body"); fi
  LAST_CODE="$(curl "${args[@]}" "$url" 2>>"$TMP/curl.err")" || LAST_CODE="000"
}

# http_bearer <method> <path> <body> <token>：OAuth Bearer 访问 HTTP API（无 Cookie/CSRF）。
http_bearer() {
  local method="$1" path="$2" body="${3:-}" token="$4"
  LAST_METHOD="$method"; LAST_PATH="$path"
  local -a args=(-sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X "$method"
    -H "Authorization: Bearer ${token}")
  [[ -n "$body" ]] && args+=(-H 'Content-Type: application/json' --data "$body")
  LAST_CODE="$(curl "${args[@]}" "$BASE_URL$path" 2>>"$TMP/curl.err")" || LAST_CODE="000"
}

form_req() { # form_req <path> <auth> <curl -F args...>
  local path="$1" auth="$2"; shift 2
  LAST_METHOD="POST"; LAST_PATH="$path"
  local jar="$JAR_USER" csrf="$CSRF_USER"
  [[ "$auth" == "other" ]] && { jar="$JAR_OTHER"; csrf="$CSRF_OTHER"; }
  LAST_CODE="$(curl -sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 120 -X POST \
    -b "$jar" -c "$jar" -H "X-CSRF-Token: $csrf" "$@" "$BASE_URL$path" 2>>"$TMP/curl.err")" || LAST_CODE="000"
}

# 证据落盘（递归脱敏；非 JSON 只记录 sha256/大小）。
save_evidence() { # save_evidence <id> <label>
  local id="$1" label="$2"
  python3 - "$BODY" "$HDRS" "$OUT/actions/$id.json" "$OUT/actions/$id.meta" "$id" "$label" "$LAST_CODE" "$LAST_METHOD" "$LAST_PATH" <<'PY'
import hashlib, json, os, re, sys
body_path, hdr_path, json_out, meta_out, cid, label, code, method, path = sys.argv[1:10]
raw = b""
try:
    raw = open(body_path, "rb").read()
except Exception:
    pass
hdrs = []
try:
    hdrs = open(hdr_path, "r", encoding="utf-8", errors="replace").read().splitlines()
except Exception:
    pass
keep = {"cache-control", "vary", "etag", "content-type", "content-length", "allow", "location"}
selected = {}
for line in hdrs:
    if ":" not in line:
        continue
    k, v = line.split(":", 1)
    lk = k.strip().lower()
    if lk in keep:
        selected[lk] = v.strip()
def scrub_path(p):
    if "?" not in p:
        return p
    base, q = p.split("?", 1)
    masked = []
    for kv in q.split("&"):
        k, sep, v = kv.partition("=")
        if k.lower() in {"state", "code", "token", "ticket", "access_token", "refresh_token",
                         "id_token", "code_verifier", "csrf", "sig", "signature", "password"}:
            masked.append(k + ("=<redacted>" if sep else ""))
        else:
            masked.append(kv)
    return base + "?" + "&".join(masked)
meta = {"id": cid, "label": label, "method": method, "path": scrub_path(path),
        "httpStatus": code, "bytes": len(raw),
        "sha256": hashlib.sha256(raw).hexdigest(), "headers": selected}
try:
    data = json.loads(raw.decode("utf-8"))
except Exception:
    data = None
if data is None:
    with open(meta_out, "w", encoding="utf-8") as fh:
        json.dump(meta, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    sys.exit(0)
sensitive = {"csrf", "csrftoken", "token", "accesstoken", "refreshtoken", "idtoken",
             "password", "authorization", "cookie", "setcookie", "clientsecret", "sessionid"}
def norm(k):
    return k.lower().replace("_", "").replace("-", "")
tok = re.compile(r'(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+')
def scrub(v):
    if isinstance(v, dict):
        return {k: ("<redacted>" if norm(k) in sensitive else scrub(x)) for k, x in v.items()}
    if isinstance(v, list):
        return [scrub(x) for x in v]
    if isinstance(v, str):
        return tok.sub(r'\1<redacted>', v)
    return v
stored = json.dumps(scrub(data), ensure_ascii=False, indent=2) + "\n"
with open(json_out, "w", encoding="utf-8") as fh:
    fh.write(stored)
meta["storedBytes"] = len(stored.encode())
meta["storedSha256"] = hashlib.sha256(stored.encode()).hexdigest()
with open(meta_out, "w", encoding="utf-8") as fh:
    json.dump(meta, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
  if [[ $? -ne 0 ]]; then
    EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    return 1
  fi
  return 0
}

# run_check <id> <label> <function>：函数返回 0=PASS 1=FAIL 2=SKIP；原因写 CHECK_REASON。
run_check() {
  local id="$1" label="$2" fn="$3"
  CHECK_REASON=""
  CHECK_NOTE=""
  SCENARIO_TOTAL=$((SCENARIO_TOTAL + 1))
  "$fn"
  local rc=$?
  case "$rc" in
    0) pass_check "$id" "$label" "$CHECK_NOTE" ;;
    2) skip_check "$id" "$label" "$CHECK_REASON" ;;
    *) fail_check "$id" "$label" "$CHECK_REASON" ;;
  esac
  save_evidence "$id" "$label" || {
    if [[ "$rc" == "0" ]]; then
      # 证据失败必须显式扣分：把 PASS 改判 FAIL 不允许（已计入 EVIDENCE_FAIL，最终失败）。
      EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    fi
  }
  return 0
}

need() { # need <value> <描述>：空值返回 2（SKIP）
  [[ -n "$1" ]] || { CHECK_REASON="前置未就绪：$2"; return 2; }
  return 0
}

# ---------------------------------------------------------------------------
# 断言 helpers（live 与 self-verify 共用）
# ---------------------------------------------------------------------------

assert_status_in() { # assert_status_in <code> <allowed...>
  local code="$1"; shift
  local want
  for want in "$@"; do [[ "$code" == "$want" ]] && return 0; done
  return 1
}

assert_no_private_keys() { # assert_no_private_keys <json-file>：递归扫描禁词/键
  python3 - "$1" <<'PY'
import json, sys
try:
    raw = open(sys.argv[1], encoding="utf-8").read()
    data = json.loads(raw)
except Exception:
    raise SystemExit(1)
banned_keys = {"reporter", "reporterid", "reporter_id", "internalreason", "internal_reason",
               "handledby", "handled_by", "cookie", "authorization", "bearer"}
banned_text = ("reporter", "internalReason", "internal_reason")
def walk(v, path=""):
    if isinstance(v, dict):
        for k, val in v.items():
            if k.lower().replace("_", "") in {"reporter", "reporterid", "internalreason", "handledby"}:
                raise SystemExit(1)
            walk(val, path + "/" + str(k))
    elif isinstance(v, list):
        for i, val in enumerate(v):
            walk(val, path + "/" + str(i))
    elif isinstance(v, str):
        for needle in banned_text:
            if needle in v:
                raise SystemExit(1)
walk(data)
raise SystemExit(0)
PY
}

assert_me_stats() { # assert_me_stats <json-file>
  python3 - "$1" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
stats = (d.get("stats") or d.get("user", {}).get("stats") or {})
if "feedbackSubmitted" in stats or "feedbackSubmitted" in d:
    raise SystemExit(1)
for k in ("issuesSubmitted", "reportsSubmitted"):
    if k not in stats:
        raise SystemExit(1)
raise SystemExit(0)
PY
}

assert_admin_overview() { # assert_admin_overview <json-file>
  python3 - "$1" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
body = d.get("overview") if isinstance(d.get("overview"), dict) else d
for k in ("openReports", "openIssues", "unreadNotifications", "openAppeals",
          "quarantinedVersions", "failedJobs", "activeMembers"):
    if k not in body:
        raise SystemExit(1)
import json as j
raw = j.dumps(d).lower()
if "quality" in raw or "feedback" in raw:
    raise SystemExit(1)
raise SystemExit(0)
PY
}

assert_no_legacy_feedback_routes() { # assert_no_legacy_feedback_routes <code1> <code2> <code3> <code4>
  for code in "$@"; do
    [[ "$code" == "404" || "$code" == "405" ]] || return 1
  done
  return 0
}

assert_admin_denied() { # assert_admin_denied <code>
  [[ "$1" == "403" || "$1" == "404" || "$1" == "401" ]]
}

assert_no_legacy_mcp_tools() { # assert_no_legacy_mcp_tools <tool-names-file>
  local legacy=(yaji_get_feedback yaji_dismiss_report yaji_submit_feedback yaji_list_my_feedback yaji_list_feedback_todo yaji_track_feedback yaji_resolve_feedback)
  local t
  for t in "${legacy[@]}"; do
    grep -qx "$t" "$1" 2>/dev/null && return 1
  done
  return 0
}

assert_cache_private() { # assert_cache_private <cache-control> <vary>
  [[ "$1" == *"no-store"* || "$1" == *"private"* ]] || return 1
  [[ "$2" == *"Cookie"* || "$2" == *"Authorization"* ]]
}

assert_cache_public30() { # assert_cache_public30 <cache-control>
  [[ "$1" == *"public"* && "$1" == *"max-age=30"* ]] && [[ "$1" != *"no-store"* ]] && [[ "$1" != *"immutable"* ]]
}

assert_issue_view_shape() { # assert_issue_view_shape <json-file> <path-to-issue>
  python3 - "$1" "${2:-issue}" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
    issue = d
    for part in [p for p in sys.argv[2].split(".") if p]:
        if isinstance(issue, list):
            issue = issue[int(part)]
        else:
            issue = issue[part]
except Exception:
    raise SystemExit(1)
required = ["id", "workId", "number", "title", "body", "author", "state", "stateReason",
            "visibility", "locked", "versionContextId", "fixedVersionId", "labels", "assignees",
            "commentCount", "hidden", "createdAt", "updatedAt", "editedAt", "closedAt",
            "closedBy", "capabilities"]
missing = [k for k in required if k not in issue]
if missing:
    print("missing:" + ",".join(missing), file=sys.stderr)
    raise SystemExit(1)
caps = issue.get("capabilities") or {}
for k in ("canEdit", "canComment", "canClose", "canReopen", "canLock", "canManage", "canDelete", "canSetVisibility"):
    if k not in caps:
        raise SystemExit(1)
raise SystemExit(0)
PY
}

# 严格判定（self-verify 也用它证明“SKIP 不算 PASS”）。
strict_verdict() { # strict_verdict <strict> <pass> <fail> <skip> <blocked> <evidenceFail> <cleanupFail> <inventoryMissing>
  local strict="$1" f4="$2" f5="$3" f6="$4" f7="$5" ev="$6" cf="$7" inv="$8"
  [[ "$ev" -gt 0 || "$cf" -gt 0 || "$inv" -gt 0 ]] && return 1
  if [[ "$strict" == "1" ]]; then
    [[ "$f5" -eq 0 && "$f6" -eq 0 && "$f7" -eq 0 ]] || return 1
  else
    [[ "$f5" -eq 0 ]] || return 1
  fi
  return 0
}

assert_inventory_complete() { # assert_inventory_complete <checks-file> <id...>
  local file="$1"; shift
  local id
  local missing=""
  for id in "$@"; do
    grep -qx "$id" "$file" 2>/dev/null || missing="$missing $id"
  done
  [[ -z "$missing" ]] || { CHECK_REASON="声明检查未执行：${missing}"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# 自建一次性隔离栈（YAJI_E2E_ISOLATED=1）：docker PG+RustFS + 本地 yajid
# 随机端口 / 随机实例 ID / 自动 seed；不接触开发库或共享实例。
# ---------------------------------------------------------------------------

free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

random_secret() { python3 -c 'import secrets;print(secrets.token_urlsafe(24))'; }
random_hex() { python3 -c 'import secrets;print(secrets.token_hex(4))'; }

cleanup_isolated_stack() {
  set +e
  local failed=0 c
  if [[ -n "$ISO_APP_PID" ]]; then
    kill "$ISO_APP_PID" >/dev/null 2>&1
    wait "$ISO_APP_PID" 2>/dev/null
    ISO_APP_PID=""
  fi
  if [[ "$KEEP" != "1" ]]; then
    for c in "$ISO_PG" "$ISO_RUSTFS"; do
      [[ -n "$c" ]] || continue
      if docker inspect "$c" >/dev/null 2>&1; then
        docker rm -fv "$c" >/dev/null 2>&1 || failed=$((failed + 1))
      fi
    done
    if [[ -n "$ISO_NETWORK" ]] && docker network inspect "$ISO_NETWORK" >/dev/null 2>&1; then
      docker network rm "$ISO_NETWORK" >/dev/null 2>&1 || failed=$((failed + 1))
    fi
  fi
  return "$failed"
}

start_isolated_stack() {
  section "自建一次性隔离栈"
  if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
    say "BLOCKED  DOCKER_UNAVAILABLE：YAJI_E2E_ISOLATED=1 需要一次性隔离 PostgreSQL/RustFS"
    return 3
  fi
  if ! command -v go >/dev/null 2>&1; then
    say "BLOCKED  GO_UNAVAILABLE：自建隔离栈需要 go 构建 yajid"
    return 3
  fi
  [[ -f "$FIXTURE_HTML" ]] || { say "FAIL  FIXTURE_MISSING：缺少 ${FIXTURE_HTML}（先 bash scripts/p1-fixtures.sh）"; return 2; }
  local suffix project pg_pass s3_ak s3_sk app_port preview_port
  suffix="$(random_hex)"
  project="yaji-p2-e2e-${suffix}"
  ISO_NETWORK="${project}-net"
  ISO_PG="${project}-pg"
  ISO_RUSTFS="${project}-rustfs"
  pg_pass="$(random_secret)"
  s3_ak="e2e${suffix}"; s3_sk="$(random_secret)"
  docker network create "$ISO_NETWORK" >>"$RUN_LOG" 2>&1 || { say "FAIL  创建隔离网络失败"; return 2; }
  say "一次性隔离网络：${ISO_NETWORK}"
  docker run -d --name "$ISO_PG" --network "$ISO_NETWORK" \
    -e POSTGRES_USER=yaji -e POSTGRES_PASSWORD="$pg_pass" -e POSTGRES_DB="yaji_p2_e2e_${suffix}" \
    -p 127.0.0.1::5432 "$PG_IMAGE" >>"$RUN_LOG" 2>&1 || { say "FAIL  启动隔离 PostgreSQL 失败（image=${PG_IMAGE}）"; return 2; }
  docker run -d --name "$ISO_RUSTFS" --network "$ISO_NETWORK" \
    -e RUSTFS_ACCESS_KEY="$s3_ak" -e RUSTFS_SECRET_KEY="$s3_sk" \
    -e RUSTFS_VOLUMES=/data -e RUSTFS_ADDRESS=0.0.0.0:9000 -e RUSTFS_CONSOLE_ENABLE=false \
    -p 127.0.0.1::9000 "$RUSTFS_IMAGE" >>"$RUN_LOG" 2>&1 || { say "FAIL  启动隔离 RustFS 失败（image=${RUSTFS_IMAGE}）"; return 2; }
  local pg_port rustfs_port i
  pg_port=""
  for i in $(seq 1 180); do
    pg_port="$(docker port "$ISO_PG" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$pg_port" ]] || { sleep 1; continue; }
    if docker exec "$ISO_PG" psql -U yaji -d "yaji_p2_e2e_${suffix}" -tAc 'select 1' >/dev/null 2>&1; then break; fi
    sleep 1
  done
  [[ -n "$pg_port" ]] || { say "FAIL  隔离 PostgreSQL 未就绪"; docker logs "$ISO_PG" >>"$RUN_LOG" 2>&1; return 2; }
  rustfs_port=""
  for i in $(seq 1 180); do
    rustfs_port="$(docker port "$ISO_RUSTFS" 9000/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$rustfs_port" ]] || { sleep 1; continue; }
    if curl -sS -o /dev/null --max-time 2 "http://127.0.0.1:${rustfs_port}/" 2>/dev/null; then break; fi
    sleep 1
  done
  [[ -n "$rustfs_port" ]] || { say "FAIL  隔离 RustFS 未就绪"; docker logs "$ISO_RUSTFS" >>"$RUN_LOG" 2>&1; return 2; }
  app_port="$(free_port)"; preview_port="$(free_port)"
  local db_url="postgres://yaji:${pg_pass}@127.0.0.1:${pg_port}/yaji_p2_e2e_${suffix}?sslmode=disable"
  local s3_endpoint="http://127.0.0.1:${rustfs_port}"
  local inst="yaji-p2-qa-${suffix}"
  local session_secret; session_secret="$(random_secret)"
  say "构建 yajid…"
  if ! (cd "$ROOT/backend" && go build -o "$TMP/yajid" ./cmd/yajid) >>"$RUN_LOG" 2>&1; then
    say "BLOCKED  APP_BUILD_FAILED：go build ./cmd/yajid 失败（P2 实现未合并/未完成）"
    return 3
  fi
  say "启动隔离 yajid（app=127.0.0.1:${app_port} instance=${inst}）并 seed…"
  env YAJI_ADDR="127.0.0.1:${app_port}" \
      YAJI_PREVIEW_ADDR="127.0.0.1:${preview_port}" \
      YAJI_PUBLIC_ORIGIN="http://127.0.0.1:${app_port}" \
      YAJI_PREVIEW_BASE_URL="http://127.0.0.1:${preview_port}" \
      YAJI_DATABASE_URL="$db_url" \
      YAJI_S3_ENDPOINT="$s3_endpoint" YAJI_S3_ACCESS_KEY="$s3_ak" YAJI_S3_SECRET_KEY="$s3_sk" \
      YAJI_S3_BUCKET="yaji-p2-e2e" YAJI_S3_REGION="us-east-1" \
      YAJI_SESSION_SECRET="$session_secret" YAJI_INSTANCE_ID="$inst" \
      YAJI_MODE=intranet YAJI_PUBLISH_REVIEW=auto YAJI_TAKEDOWN_PUBLIC_STATUS=410 \
      YAJI_DEV_SEED=1 YAJI_DEV_PASSWORD="$DEV_PASSWORD" \
      "$TMP/yajid" >"$TMP/yajid.log" 2>&1 &
  ISO_APP_PID=$!
  local j
  for j in $(seq 1 360); do
    if [[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:${app_port}/healthz" 2>/dev/null || true)" == "200" ]]; then break; fi
    if ! kill -0 "$ISO_APP_PID" 2>/dev/null; then
      say "FAIL  隔离 yajid 提前退出（见 yajid.log）"
      tail -40 "$TMP/yajid.log" >>"$RUN_LOG" 2>&1 || true
      cp -f "$TMP/yajid.log" "$OUT/yajid.log" 2>/dev/null || true
      return 2
    fi
    sleep 0.5
  done
  if [[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:${app_port}/healthz" 2>/dev/null || true)" != "200" ]]; then
    say "FAIL  隔离 yajid 未就绪"
    tail -40 "$TMP/yajid.log" >>"$RUN_LOG" 2>&1 || true
    cp -f "$TMP/yajid.log" "$OUT/yajid.log" 2>/dev/null || true
    return 2
  fi
  cp -f "$TMP/yajid.log" "$OUT/yajid.log" 2>/dev/null || true
  BASE_URL="http://127.0.0.1:${app_port}"
  EXPECT_INSTANCE_ID="$inst"
  ALLOWED_ORIGINS="$BASE_URL"
  {
    echo "isolated=true"
    echo "isolatedNetwork=${ISO_NETWORK}"
    echo "isolatedPg=${ISO_PG}"
    echo "isolatedRustfs=${ISO_RUSTFS}"
    echo "appPort=${app_port}"
    echo "previewPort=${preview_port}"
  } >>"$META"
  say "隔离栈就绪：${BASE_URL} instance=${inst}"
  return 0
}

# ---------------------------------------------------------------------------
# 目标隔离 preflight
# ---------------------------------------------------------------------------

origin_of() {
  python3 - "$1" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1])
if not u.scheme or not u.netloc:
    raise SystemExit(1)
print(f"{u.scheme}://{u.netloc}")
PY
}

preflight_target() {
  if [[ -z "$BASE_URL" ]]; then
    say "FAIL  ISOLATION_REQUIRED：必须显式设置 YAJI_E2E_BASE_URL（不提供默认开发实例）"
    exit 2
  fi
  if [[ -z "$EXPECT_INSTANCE_ID" ]]; then
    say "FAIL  ISOLATION_REQUIRED：必须显式设置 YAJI_E2E_EXPECT_INSTANCE_ID（实例标识校验）"
    exit 2
  fi
  if [[ -z "$ALLOWED_ORIGINS" ]]; then
    say "FAIL  ISOLATION_REQUIRED：必须显式设置 YAJI_E2E_ALLOWED_ORIGINS（目标白名单）"
    exit 2
  fi
  local origin; origin="$(origin_of "$BASE_URL" 2>/dev/null || true)"
  [[ -n "$origin" ]] || { say "FAIL  TARGET_PARSE_REJECTED：BASE_URL 非法：$BASE_URL"; exit 2; }
  local ok=0 candidate
  IFS=',' read -ra _origins <<<"$ALLOWED_ORIGINS"
  for candidate in "${_origins[@]}"; do
    candidate="${candidate// /}"; candidate="${candidate%/}"
    [[ "$candidate" == "$origin" ]] && ok=1
  done
  if [[ "$ok" != "1" ]]; then
    say "FAIL  ORIGIN_NOT_ALLOWLISTED：${origin} 不在 YAJI_E2E_ALLOWED_ORIGINS=${ALLOWED_ORIGINS}"
    exit 2
  fi
  if [[ "$ALLOW_DEV" != "1" ]]; then
    local denied_origin=0
    case "$origin" in
      http://127.0.0.1:8088|http://localhost:8088|http://127.0.0.1:18088|http://localhost:18088) denied_origin=1 ;;
    esac
    if [[ "$denied_origin" == "1" ]]; then
      say "FAIL  DEV_INSTANCE_REFUSED：默认拒绝开发实例 ${origin}；隔离实例请用显式随机端口，或显式 YAJI_E2E_ALLOW_DEV_INSTANCE=1"
      exit 2
    fi
    case "$EXPECT_INSTANCE_ID" in
      yaji-local|yaji-dev|yaji-development|yaji-compose-dev|yaji-p1-dev)
        say "FAIL  DEV_INSTANCE_REFUSED：默认拒绝开发实例 ID ${EXPECT_INSTANCE_ID}；显式 YAJI_E2E_ALLOW_DEV_INSTANCE=1 才能运行"
        exit 2
        ;;
    esac
  fi
  return 0
}

verify_instance() {
  http_req GET /healthz "" anon
  local health="$LAST_CODE"
  http_req GET /api/auth/session "" anon
  local session="$LAST_CODE"
  if [[ "$health" != "200" && "$session" != "200" ]]; then
    say "BLOCKED  INSTANCE_UNREACHABLE：${BASE_URL}（/healthz=${health} /api/auth/session=${session}）"
    return 3
  fi
  local inst; inst="$(jget instance.id 2>/dev/null || true)"
  if [[ -z "$inst" || "$inst" == "null" ]]; then
    say "FAIL  INSTANCE_SESSION_INVALID：/api/auth/session 缺少 instance.id"
    return 1
  fi
  if [[ "$inst" != "$EXPECT_INSTANCE_ID" ]]; then
    say "FAIL  ISOLATION_INSTANCE_MISMATCH：实际实例 ${inst}，期望 ${EXPECT_INSTANCE_ID}"
    return 1
  fi
  say "目标实例校验通过：instance=${inst} origin=$(origin_of "$BASE_URL")"
  return 0
}

# ---------------------------------------------------------------------------
# 登录 / 工作创建
# ---------------------------------------------------------------------------

login() { # login <username> <auth: user|other|admin>
  local username="$1" which="$2" jar="$JAR_USER" csrfvar="CSRF_USER"
  case "$which" in
    other) jar="$JAR_OTHER"; csrfvar="CSRF_OTHER" ;;
    admin) jar="$JAR_ADMIN"; csrfvar="CSRF_ADMIN" ;;
  esac
  : >"$jar"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$username" "$DEV_PASSWORD")"
  http_req POST /api/auth/login "$body" "${which}jar"
  if [[ "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="登录失败（HTTP ${LAST_CODE}）；确认实例已 seed（$(printf '%s' "$username")）"
    return 1
  fi
  local csrf uid
  csrf="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$jar" 2>/dev/null)"
  [[ -n "$csrf" ]] || csrf="$(jget csrfToken 2>/dev/null || true)"
  uid="$(jget user.id 2>/dev/null || true)"
  [[ -n "$uid" && "$uid" != "null" ]] || { CHECK_REASON="登录响应缺少 user.id"; return 1; }
  printf -v "$csrfvar" '%s' "$csrf" 2>/dev/null || true
  case "$which" in
    user) CSRF_USER="$csrf"; USER_ID="$uid" ;;
    other) CSRF_OTHER="$csrf"; OTHER_ID="$uid" ;;
    admin) CSRF_ADMIN="$csrf"; ADMIN_ID="$uid" ;;
  esac
  return 0
}

refresh_csrf() { # 会话 cookie 轮换后从 jar 重读 CSRF（登录响应已给出）
  local which="$1" jar
  case "$which" in
    user) jar="$JAR_USER" ;;
    other) jar="$JAR_OTHER" ;;
    admin) jar="$JAR_ADMIN" ;;
  esac
  local csrf; csrf="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$jar" 2>/dev/null)"
  [[ -n "$csrf" ]] || return 0
  case "$which" in
    user) CSRF_USER="$csrf" ;;
    other) CSRF_OTHER="$csrf" ;;
    admin) CSRF_ADMIN="$csrf" ;;
  esac
}

upload_file() { # upload_file <file> <auth>：成功设置 UPLOAD_ID
  local file="$1" auth="${2:-user}" size sha
  size="$(wc -c <"$file" | tr -d ' ')"
  sha="$(file_sha "$file")"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"filename":sys.argv[1],"size":int(sys.argv[2]),"sha256":"sha256:"+sys.argv[3]}))' "$(basename "$file")" "$size" "$sha")"
  http_req POST /api/transfers/uploads "$body" "$auth"
  if [[ "$LAST_CODE" != "201" && "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="上传会话创建失败 HTTP ${LAST_CODE}"
    return 1
  fi
  UPLOAD_ID="$(jget uploadId 2>/dev/null || true)"
  local url; url="$(jget url 2>/dev/null || true)"
  [[ -n "$UPLOAD_ID" && -n "$url" && "$UPLOAD_ID" != "null" ]] || { CHECK_REASON="上传会话响应缺 uploadId/url"; return 1; }
  local code
  code="$(curl -sS -o "$TMP/put-body" -w '%{http_code}' --max-time 120 -X PUT \
    -b "$JAR_USER" -c "$JAR_USER" -H "X-CSRF-Token: $CSRF_USER" \
    -H 'Content-Type: application/octet-stream' --data-binary @"$file" "$url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "200" ]]; then
    CHECK_REASON="上传字节 PUT HTTP ${code}"
    return 1
  fi
  return 0
}

create_public_work() { # create_public_work <title>：成功设置 WORK_ID/WORK_VERSION
  local title="$1" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P2 e2e 自动创建，运行后清理。","tags":["p2-e2e"]}))' "$title")"
  http_req POST /api/works "$body" user
  if [[ "$LAST_CODE" != "201" && "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="创建作品失败 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"
    return 1
  fi
  local wid; wid="$(jget id 2>/dev/null || true)"
  [[ -n "$wid" && "$wid" != "null" ]] || { CHECK_REASON="创建作品响应缺 id"; return 1; }
  [[ -f "$FIXTURE_HTML" ]] || { CHECK_REASON="缺少夹具 ${FIXTURE_HTML}（可先 bash scripts/p1-fixtures.sh）"; return 1; }
  upload_file "$FIXTURE_HTML" user || { CHECK_REASON="上传夹具失败：${CHECK_REASON}"; return 1; }
  form_req "/api/works/$wid/versions" user -F 'semver=1.0.0' -F 'notes=p2-e2e' -F "uploadId=$UPLOAD_ID"
  if [[ "$LAST_CODE" != "201" && "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="创建版本失败 HTTP ${LAST_CODE}（$(jget error.message 2>/dev/null || true)）"
    return 1
  fi
  local vid; vid="$(jget version.id 2>/dev/null || jget id 2>/dev/null || true)"
  [[ -n "$vid" && "$vid" != "null" ]] || { CHECK_REASON="创建版本响应缺 version.id"; return 1; }
  http_req POST "/api/works/$wid/versions/$vid/publish" '{}' user
  if [[ "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="发布版本失败 HTTP ${LAST_CODE}"
    return 1
  fi
  http_req PATCH "/api/works/$wid" '{"visibility":"public","issuesVisibility":"public"}' user
  if [[ "$LAST_CODE" == "202" ]]; then
    # manual 模式：管理员批准首次公开（P2 e2e 不假设 auto）。
    local approval; approval="$(jget approvalId 2>/dev/null || true)"
    if [[ -n "$approval" && "$approval" != "null" ]]; then
      http_req POST "/api/approvals/$approval/approve" '{"reason":"p2-e2e 自动批准隔离实例公开"}' admin
      http_req PATCH "/api/works/$wid" '{"visibility":"public","issuesVisibility":"public"}' user
    fi
  fi
  if [[ "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="公开作品失败 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"
    return 1
  fi
  WORK_ID="$wid"
  WORK_VERSION="$vid"
  return 0
}

# ---------------------------------------------------------------------------
# Setup 检查
# ---------------------------------------------------------------------------

setup_instance() {
  http_req GET /healthz "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="/healthz HTTP ${LAST_CODE}"; return 1; }
  http_req GET /api/auth/session "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="/api/auth/session HTTP ${LAST_CODE}"; return 1; }
  local inst; inst="$(jget instance.id 2>/dev/null || true)"
  [[ "$inst" == "$EXPECT_INSTANCE_ID" ]] || { CHECK_REASON="instance.id=${inst} != ${EXPECT_INSTANCE_ID}"; return 1; }
  CHECK_NOTE="instance=${inst}"
  return 0
}

setup_login_user() { login "$E2E_USER" user || return 1; CHECK_NOTE="userId=${USER_ID}"; return 0; }
setup_login_other() { login "$E2E_OTHER" other || return 1; CHECK_NOTE="userId=${OTHER_ID}"; return 0; }
setup_login_admin() { login "$E2E_ADMIN" admin || return 1; CHECK_NOTE="userId=${ADMIN_ID}"; return 0; }

setup_public_work() {
  create_public_work "$RUN_TITLE 公开作品" || return 1
  WORK_PUB="$WORK_ID"; PUB_VERSION_ID="$WORK_VERSION"
  CHECK_NOTE="work=${WORK_PUB} version=${PUB_VERSION_ID}"
  return 0
}

setup_public_work2() {
  create_public_work "$RUN_TITLE 公开作品2（归档/治理）" || return 1
  WORK_PUB2="$WORK_ID"; PUB2_VERSION_ID="$WORK_VERSION"
  CHECK_NOTE="work=${WORK_PUB2} version=${PUB2_VERSION_ID}"
  return 0
}

setup_private_work() {
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P2 e2e 私有作品"}))' "$RUN_TITLE 私有作品")"
  http_req POST /api/works "$body" user
  [[ "$LAST_CODE" == "201" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="创建私有作品 HTTP ${LAST_CODE}"; return 1; }
  WORK_PRIV="$(jget id 2>/dev/null || true)"
  [[ -n "$WORK_PRIV" && "$WORK_PRIV" != "null" ]] || { CHECK_REASON="私有作品响应缺 id"; return 1; }
  CHECK_NOTE="work=${WORK_PRIV}"
  return 0
}

# ---------------------------------------------------------------------------
# M01 公开 Issue
# ---------------------------------------------------------------------------

m01_create_public_issue() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":"P2 E2E 公开 Issue "+sys.argv[1],"body":"匿名可读的公开 Issue","visibility":"public"}))' "$RUN_TITLE")"
  http_req POST "/api/works/$WORK_PUB/issues" "$body" user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建公开 Issue HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  I1_ID="$(jget issue.id 2>/dev/null || true)"
  I1_NUM="$(jget issue.number 2>/dev/null || true)"
  [[ -n "$I1_ID" && "$I1_ID" != "null" && -n "$I1_NUM" ]] || { CHECK_REASON="响应缺少 issue.id/number"; return 1; }
  local vis; vis="$(jget issue.visibility 2>/dev/null || true)"
  [[ "$vis" == "public" ]] || { CHECK_REASON="visibility=${vis}（期望 public）"; return 1; }
  [[ "$(jget issue.number)" == "1" ]] || { CHECK_REASON="作品内编号应从 1 开始，实际 $(jget issue.number)"; return 1; }
  assert_issue_view_shape "$BODY" issue 2>>"$RUN_LOG" || { CHECK_REASON="IssueView 字段/能力位缺失"; return 1; }
  CHECK_NOTE="issue=${I1_ID} number=${I1_NUM}"
  return 0
}

m01_anon_list() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名列表 HTTP ${LAST_CODE}"; return 1; }
  local found; found="$(python3 - "$BODY" "$I1_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$found" == "1" ]] || { CHECK_REASON="匿名列表不含公开 Issue"; return 1; }
  local cc; cc="$(hdr Cache-Control)"
  assert_cache_public30 "$cc" || { CHECK_REASON="匿名公开列表缓存头不符：${cc}"; return 1; }
  CHECK_NOTE="items=$(jlen items) Cache-Control=${cc}"
  return 0
}

m01_anon_detail() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名详情 HTTP ${LAST_CODE}"; return 1; }
  jhas issue || { CHECK_REASON="详情缺少 issue"; return 1; }
  jhas comments || { CHECK_REASON="详情缺少 comments"; return 1; }
  jhas timeline || { CHECK_REASON="详情缺少 timeline"; return 1; }
  local cc; cc="$(hdr Cache-Control)"
  assert_cache_public30 "$cc" || { CHECK_REASON="公开详情缓存头不符：${cc}"; return 1; }
  CHECK_NOTE="Cache-Control=${cc}"
  return 0
}

m01_anon_create_401() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/issues" '{"title":"匿名不应成功","body":"x"}' anon
  [[ "$LAST_CODE" == "401" ]] || { CHECK_REASON="匿名创建期望 401，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "unauthorized" ]] || { CHECK_REASON="错误码不是 unauthorized：$(jget error.code 2>/dev/null || true)"; return 1; }
  return 0
}

m01_get_by_id() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req GET "/api/issues/$I1_ID" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="按 ID 读 HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget issue.id)" == "$I1_ID" ]] || { CHECK_REASON="按 ID 读返回的 id 不符"; return 1; }
  return 0
}

m01_replay_hidden_issue() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  local key="p2e2e-replay-${RUN_LABEL}-issue"
  local body title secret jar="$JAR_OTHER" csrf="$CSRF_OTHER"
  title="P2 E2E 幂等隐藏重放 ${RUN_TITLE}"
  secret="Sensitive body must not replay ${RUN_TITLE}"
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"body":sys.argv[2],"visibility":"public"}))' "$title" "$secret")"
  local code
  code="$(curl -sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X POST     -b "$jar" -c "$jar" -H "X-CSRF-Token: $csrf"     -H 'Content-Type: application/json' -H "Idempotency-Key: $key"     --data "$body" "$BASE_URL/api/works/$WORK_PUB/issues" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "201" ]] || { CHECK_REASON="幂等创建 Issue HTTP ${code}"; return 1; }
  local iid; iid="$(jget issue.id 2>/dev/null || true)"
  [[ -n "$iid" && "$iid" != "null" ]] || { CHECK_REASON="幂等创建响应缺 issue.id"; return 1; }
  http_req POST "/api/admin/issues/$iid/moderate" '{"action":"hide","reason":"e2e 幂等重放回归"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="隐藏幂等 Issue HTTP ${LAST_CODE}"; return 1; }
  code="$(curl -sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X POST     -b "$jar" -c "$jar" -H "X-CSRF-Token: $csrf"     -H 'Content-Type: application/json' -H "Idempotency-Key: $key"     --data "$body" "$BASE_URL/api/works/$WORK_PUB/issues" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "404" ]] || { CHECK_REASON="隐藏后同键重放应 404，实际 ${code}"; return 1; }
  if grep -q "$secret" "$BODY" 2>/dev/null; then CHECK_REASON="隐藏后重放泄漏旧正文"; return 1; fi
  # 让 run_check 的 save_evidence 绑定到 replay 请求，而不是上一步 moderate。
  LAST_METHOD="POST"
  LAST_PATH="/api/works/$WORK_PUB/issues"
  LAST_CODE="$code"
  CHECK_NOTE="issue=${iid}"
  return 0
}

m01_work_open_count() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名作品详情 HTTP ${LAST_CODE}"; return 1; }
  local n; n="$(jget work.issues.openCount 2>/dev/null || jget issues.openCount 2>/dev/null || true)"
  [[ "$n" =~ ^[0-9]+$ ]] || { CHECK_REASON="WorkCard issues.openCount 非数字：${n:-<缺>}"; return 1; }
  [[ "$n" -ge 1 ]] || { CHECK_REASON="公开作品至少有 1 个 open Issue，匿名 openCount=${n}"; return 1; }
  PUBLIC_OPEN_COUNT="$n"
  CHECK_NOTE="匿名 issues.openCount=${n}"
  return 0
}

m01_list_filter() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues?state=open&limit=100" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="state=open 列表 HTTP ${LAST_CODE}"; return 1; }
  local n; n="$(jlen items)"
  [[ "$n" -ge 1 ]] || { CHECK_REASON="state=open 未返回 Issue"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues?state=closed" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="state=closed 列表 HTTP ${LAST_CODE}"; return 1; }
  local closed_in_open; closed_in_open="$(python3 - "$BODY" "$I1_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$closed_in_open" == "0" ]] || { CHECK_REASON="state=closed 仍返回 open Issue（筛选失效）"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# M02 评论
# ---------------------------------------------------------------------------

m02_comment_login() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/issues/$I1_ID/comments" '{"body":"其他用户的公开评论"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="登录评论 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  COMMENT1_ID="$(jget comment.id 2>/dev/null || true)"
  [[ -n "$COMMENT1_ID" && "$COMMENT1_ID" != "null" ]] || { CHECK_REASON="评论响应缺 comment.id"; return 1; }
  return 0
}

m02_comment_anon_401() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/issues/$I1_ID/comments" '{"body":"匿名不应成功"}' anon
  [[ "$LAST_CODE" == "401" ]] || { CHECK_REASON="匿名评论期望 401，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m02_detail_comment_count() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="详情 HTTP ${LAST_CODE}"; return 1; }
  local count; count="$(jget issue.commentCount)"
  [[ "$count" -ge 1 ]] || { CHECK_REASON="commentCount=${count}"; return 1; }
  local found; found="$(python3 - "$BODY" "$COMMENT1_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((c.get("id") == sys.argv[2]) for c in d.get("comments") or []) else 0)
PY
)"
  [[ "$found" == "1" ]] || { CHECK_REASON="详情 comments 不含新评论"; return 1; }
  return 0
}

m02_edit_own_comment() {
  need "$COMMENT1_ID" "评论未创建" || return 2
  http_req PATCH "/api/issues/$I1_ID/comments/$COMMENT1_ID" '{"body":"其他用户编辑后的评论"}' other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作者编辑评论 HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget comment.body 2>/dev/null || true)" == "其他用户编辑后的评论" ]] || { CHECK_REASON="评论正文未更新"; return 1; }
  [[ "$(jget comment.editedAt 2>/dev/null || true)" != "null" ]] || { CHECK_REASON="editedAt 未记录"; return 1; }
  return 0
}

m02_edit_others_comment_rejected() {
  need "$COMMENT1_ID" "评论未创建" || return 2
  http_req PATCH "/api/issues/$I1_ID/comments/$COMMENT1_ID" '{"body":"越权编辑"}' user
  if assert_status_in "$LAST_CODE" 403 404; then
    return 0
  fi
  CHECK_REASON="非作者编辑评论未被拒绝（HTTP ${LAST_CODE}）"
  return 1
}

m02_owner_delete_comment() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/issues/$I1_ID/comments" '{"body":"将被所有者删除的评论"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建待删评论 HTTP ${LAST_CODE}"; return 1; }
  local cid; cid="$(jget comment.id)"
  http_req DELETE "/api/issues/$I1_ID/comments/$cid" "" user
  [[ "$LAST_CODE" == "204" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="所有者删除评论 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  local present; present="$(python3 - "$BODY" "$cid" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((c.get("id") == sys.argv[2]) for c in d.get("comments") or []) else 0)
PY
)"
  [[ "$present" == "0" ]] || { CHECK_REASON="软删评论仍出现在详情"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# M03 内部 Issue / 私有作品 / 转私
# ---------------------------------------------------------------------------

m03_create_internal_issue() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/issues" "{\"title\":\"P2 E2E 内部 Issue ${RUN_TITLE: -10}\",\"body\":\"内部 Issue 正文\",\"visibility\":\"internal\"}" user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建内部 Issue HTTP ${LAST_CODE}"; return 1; }
  I2_ID="$(jget issue.id 2>/dev/null || true)"; I2_NUM="$(jget issue.number 2>/dev/null || true)"
  [[ "$(jget issue.visibility)" == "internal" ]] || { CHECK_REASON="visibility 不是 internal"; return 1; }
  return 0
}

m03_cursor_no_internal_id() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  need "$WORK_PUB" "公开作品未创建" || return 2
  # 再造一个公开 Issue，保证 limit=1 时一定有下一页游标。
  http_req POST "/api/works/$WORK_PUB/issues" "{\"title\":\"P2 E2E 游标分页 ${RUN_TITLE: -6}\",\"body\":\"cursor 泄漏检查\",\"visibility\":\"public\"}" user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建游标测试 Issue HTTP ${LAST_CODE}"; return 1; }
  local cid; cid="$(jget issue.id)"
  http_req GET "/api/works/$WORK_PUB/issues?limit=1" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名 limit=1 列表 HTTP ${LAST_CODE}"; return 1; }
  local cursor; cursor="$(jget nextCursor 2>/dev/null || true)"
  if [[ -z "$cursor" || "$cursor" == "null" ]]; then
    CHECK_REASON="公开 Issue ≥2 条时 limit=1 未返回 nextCursor（无法验证游标泄漏）"
    return 1
  fi
  # 内部 Issue 的 id/updatedAt 都不得出现在游标或响应体任何位置。
  http_req GET "/api/issues/$I2_ID" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="owner 读内部 Issue HTTP ${LAST_CODE}"; return 1; }
  local internal_updated; internal_updated="$(jget issue.updatedAt)"
  local page1_ids; page1_ids="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(",".join(it.get("id", "") for it in (d.get("items") or [])))
PY
)"
  # 重新取第一页（上面已被内部 Issue 请求占用 BODY）。
  http_req GET "/api/works/$WORK_PUB/issues?limit=1" "" anon
  cursor="$(jget nextCursor 2>/dev/null || true)"
  page1_ids="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(",".join(it.get("id", "") for it in (d.get("items") or [])))
PY
)"
  if grep -qF "$I2_ID" "$BODY" 2>/dev/null; then CHECK_REASON="匿名列表响应体出现内部 Issue ID（序列化泄漏）"; return 1; fi
  local leak; leak="$(python3 - "$cursor" "$I2_ID" "${internal_updated:-}" "$page1_ids" <<'PY'
import base64, json, sys, urllib.parse
cur, internal, updated, page_ids = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
public_ids = {x for x in page_ids.split(",") if x}
raw = urllib.parse.unquote(cur)
decoded = []
for variant in (raw, raw + "=" * ((4 - len(raw) % 4) % 4)):
    for fn in (base64.urlsafe_b64decode, base64.b64decode):
        try:
            text = fn(variant.encode()).decode("utf-8", "replace")
        except Exception:
            continue
        decoded.append(text)
hay = [raw] + decoded
if any(internal in h for h in hay) or (updated and any(updated in h for h in hay)):
    print("LEAK")
    raise SystemExit
# 游标可解析时，其中的 id 必须是本页 public Issue。
parsed = None
for text in decoded:
    try:
        obj = json.loads(text)
    except Exception:
        continue
    parsed = obj
    break
if isinstance(parsed, dict):
    found_id = parsed.get("id")
    if found_id and found_id not in public_ids:
        print("BAD_ID:" + str(found_id))
        raise SystemExit
elif parsed is None:
    print("UNPARSEABLE")
    raise SystemExit
print("ok")
PY
)"
  if [[ "$leak" != "ok" ]]; then CHECK_REASON="匿名 nextCursor 隐私/可解析性不符：${leak}"; return 1; fi
  # 游标可用且下一页不出现内部 Issue。
  local enc; enc="$(python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1],safe=""))' "$cursor")"
  http_req GET "/api/works/$WORK_PUB/issues?limit=1&cursor=$enc" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="使用 nextCursor 翻页 HTTP ${LAST_CODE}"; return 1; }
  local bad; bad="$(python3 - "$BODY" "$I2_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(1 if any(it.get("id") == sys.argv[2] for it in items) else 0)
PY
)"
  [[ "$bad" == "0" ]] || { CHECK_REASON="匿名翻页结果出现内部 Issue"; return 1; }
  if grep -qF "$I2_ID" "$BODY" 2>/dev/null; then CHECK_REASON="匿名翻页响应体出现内部 Issue ID"; return 1; fi
  # fail-closed：若下一页为空（剩余行全被过滤），不得再返回 nextCursor。
  local page2_items page2_cursor
  page2_items="$(jlen items)"; page2_cursor="$(jget nextCursor 2>/dev/null || true)"
  if [[ "$page2_items" == "0" && -n "$page2_cursor" && "$page2_cursor" != "null" ]]; then
    CHECK_REASON="下一页为空（剩余被过滤）却仍返回 nextCursor（应 fail-closed）"
    return 1
  fi
  [[ -n "$cid" ]] || true
  return 0
}

m03_internal_not_in_open_count() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  need "$PUBLIC_OPEN_COUNT" "公开 Issue openCount 未采集" || return 2
  http_req GET "/api/works/$WORK_PUB" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名作品详情 HTTP ${LAST_CODE}"; return 1; }
  local anon_count; anon_count="$(jget work.issues.openCount 2>/dev/null || jget issues.openCount 2>/dev/null || true)"
  [[ "$anon_count" == "$PUBLIC_OPEN_COUNT" ]] || { CHECK_REASON="内部 Issue 泄漏到匿名 issues.openCount（创建内部 Issue 前 ${PUBLIC_OPEN_COUNT}，之后 ${anon_count:-<缺>}）"; return 1; }
  http_req GET "/api/works/$WORK_PUB" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="所有者作品详情 HTTP ${LAST_CODE}"; return 1; }
  local owner_count; owner_count="$(jget work.issues.openCount 2>/dev/null || jget issues.openCount 2>/dev/null || true)"
  [[ "$owner_count" =~ ^[0-9]+$ ]] || { CHECK_REASON="所有者 issues.openCount 非数字：${owner_count:-<缺>}"; return 1; }
  [[ "$owner_count" -ge $((PUBLIC_OPEN_COUNT + 1)) ]] || { CHECK_REASON="所有者 openCount=${owner_count} 应至少比匿名多 1（含内部 Issue，匿名=${PUBLIC_OPEN_COUNT}）"; return 1; }
  CHECK_NOTE="匿名=${anon_count}（未泄漏内部），owner=${owner_count}"
  return 0
}

m03_anon_internal_404() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues/$I2_NUM" "" anon
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="匿名读内部 Issue 期望 404，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "issue_not_found" ]] || { CHECK_REASON="错误码不是 issue_not_found"; return 1; }
  return 0
}

m03_nonparticipant_404() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues/$I2_NUM" "" other
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="非参与者读内部 Issue 期望 404，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m03_participant_readable() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I2_NUM" "{\"assignees\":[\"$OTHER_ID\"]}" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="指派其他用户 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I2_NUM" "" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="参与者（被指派者）读内部 Issue 期望 200，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m03_participant_comment() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req POST "/api/issues/$I2_ID/comments" '{"body":"参与者（被指派人）的评论"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="参与者评论 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  return 0
}

m03_internal_absent_anon_list() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues?limit=100" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="匿名列表 HTTP ${LAST_CODE}"; return 1; }
  local present; present="$(python3 - "$BODY" "$I2_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$present" == "0" ]] || { CHECK_REASON="匿名列表泄漏内部 Issue"; return 1; }
  return 0
}

m03_private_public_issue_rejected() {
  need "$WORK_PRIV" "私有作品未创建" || return 2
  http_req POST "/api/works/$WORK_PRIV/issues" '{"title":"私有作品公开 Issue","body":"应被拒绝","visibility":"public"}' user
  [[ "$LAST_CODE" == "400" ]] || { CHECK_REASON="私有作品建 public Issue 期望 400，实际 ${LAST_CODE}"; return 1; }
  local code; code="$(jget error.code 2>/dev/null || true)"
  assert_status_in "$code" invalid invalid_state work_archived || { CHECK_REASON="错误码不符：${code}"; return 1; }
  return 0
}

m03_private_anon_list_404() {
  need "$WORK_PRIV" "私有作品未创建" || return 2
  http_req GET "/api/works/$WORK_PRIV/issues" "" anon
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="匿名读私有作品 Issues 期望 404，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m03_privatize_old_url_404() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB2/issues" "{\"title\":\"P2 E2E 转私前公开 Issue ${RUN_TITLE: -8}\",\"body\":\"转私后应失效\",\"visibility\":\"public\"}" user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="转私前创建公开 Issue HTTP ${LAST_CODE}"; return 1; }
  local inum; inum="$(jget issue.number)"
  http_req GET "/api/works/$WORK_PUB2/issues/$inum" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="转私前匿名读 HTTP ${LAST_CODE}"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"private"}' user
  local rc=0
  if [[ "$LAST_CODE" != "200" ]]; then CHECK_REASON="作品转私 HTTP ${LAST_CODE}"; rc=1; fi
  http_req GET "/api/works/$WORK_PUB2/issues/$inum" "" anon
  if [[ "$LAST_CODE" != "404" ]]; then
    CHECK_REASON="转私后旧 Issue URL 期望 404，实际 ${LAST_CODE}"
    rc=1
  fi
  http_req GET "/api/works/$WORK_PUB2" "" user
  if [[ "$LAST_CODE" != "200" ]]; then
    CHECK_REASON="转私后所有者读作品期望 200，实际 ${LAST_CODE}"
    rc=1
  elif [[ "$(jget work.visibility 2>/dev/null || jget visibility 2>/dev/null || true)" != "private" ]]; then
    CHECK_REASON="转私后 visibility 不是 private"
    rc=1
  fi
  # 恢复公开，避免影响后续归档/下架场景（无论断言是否失败都必须恢复）。
  http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user
  if [[ "$LAST_CODE" != "200" ]]; then
    if [[ -n "$CHECK_REASON" ]]; then CHECK_REASON="$CHECK_REASON；恢复公开失败 HTTP ${LAST_CODE}"; else CHECK_REASON="恢复公开失败 HTTP ${LAST_CODE}"; fi
    rc=1
  fi
  # issuesVisibility 强制 internal 属 WorkCard 字段契约（M10.8 单独断言）；此处若字段
  # 存在则顺带校验，不存在不重复扣分。
  local iv; iv="$(jget work.issues.visibility 2>/dev/null || jget issues.visibility 2>/dev/null || true)"
  if [[ "$iv" != "internal" ]]; then
    if [[ -n "$CHECK_REASON" ]]; then CHECK_REASON="$CHECK_REASON；转私后 issues.visibility=${iv:-<缺>}（期望 internal，lead 裁决嵌套字段）"; else CHECK_REASON="转私后 issues.visibility=${iv:-<缺>}（期望 internal，lead 裁决嵌套字段）"; fi
    rc=1
  fi
  [[ "$rc" == "0" ]] || return 1
  return 0
}

# ---------------------------------------------------------------------------
# M04 所有者生命周期
# ---------------------------------------------------------------------------

m04_create_lifecycle_issue() { # 作者=other 的公开 Issue，用于生命周期检查
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/issues" "{\"title\":\"P2 E2E 生命周期 Issue ${RUN_TITLE: -8}\",\"body\":\"生命周期\",\"visibility\":\"public\"}" other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建生命周期 Issue HTTP ${LAST_CODE}"; return 1; }
  I3_ID="$(jget issue.id)"; I3_NUM="$(jget issue.number)"
  [[ -n "$I3_ID" && "$I3_ID" != "null" ]] || { CHECK_REASON="响应缺 issue.id"; return 1; }
  return 0
}

m04_author_edit() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"title":"P2 E2E 生命周期 Issue（已编辑）","body":"编辑后的正文"}' other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作者编辑 HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget issue.editedAt 2>/dev/null || true)" != "null" ]] || { CHECK_REASON="editedAt 未记录"; return 1; }
  return 0
}

m04_close_requires_reason() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"state":"closed"}' other
  [[ "$LAST_CODE" == "400" ]] || { CHECK_REASON="关闭缺 stateReason 期望 400，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m04_close_with_reason() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"state":"closed","stateReason":"completed"}' other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="关闭 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  [[ "$(jget issue.state)" == "closed" ]] || { CHECK_REASON="state 不是 closed"; return 1; }
  [[ "$(jget issue.stateReason)" == "completed" ]] || { CHECK_REASON="stateReason 未保存"; return 1; }
  [[ "$(jget issue.closedAt)" != "null" ]] || { CHECK_REASON="closedAt 缺失"; return 1; }
  return 0
}

m04_reopen() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"state":"open"}' other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="重开 HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget issue.state)" == "open" ]] || { CHECK_REASON="state 不是 open"; return 1; }
  [[ "$(jget issue.stateReason)" == "null" ]] || { CHECK_REASON="重开后 stateReason 未清空"; return 1; }
  return 0
}

m04_lock_and_block() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"locked":true}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="锁定 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  [[ "$(jget issue.locked)" == "true" ]] || { CHECK_REASON="locked 未生效"; return 1; }
  http_req POST "/api/issues/$I3_ID/comments" '{"body":"锁定后普通用户评论"}' anon
  local anon_code="$LAST_CODE"
  http_req POST "/api/issues/$I3_ID/comments" '{"body":"锁定后其他用户评论"}' other
  if [[ "$anon_code" == "401" && "$LAST_CODE" == "409" ]]; then
    CHECK_NOTE="匿名 401、普通用户 409 issue_locked"
  else
    CHECK_REASON="锁定后评论应被拒绝：匿名=${anon_code} 普通=${LAST_CODE}"
    return 1
  fi
  [[ "$(jget error.code 2>/dev/null || true)" == "issue_locked" ]] || { CHECK_REASON="锁定错误码不是 issue_locked"; return 1; }
  return 0
}

m04_owner_comment_locked() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req POST "/api/issues/$I3_ID/comments" '{"body":"锁定后所有者评论"}' user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="锁定后所有者评论 HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m04_unlock() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"locked":false}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="解锁 HTTP ${LAST_CODE}"; return 1; }
  http_req POST "/api/issues/$I3_ID/comments" '{"body":"解锁后其他用户评论"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="解锁后评论 HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m04_labels_lazy_init() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/labels" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="标签列表 HTTP ${LAST_CODE}"; return 1; }
  local names; names="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") if isinstance(d.get("items"), list) else d
print(",".join(sorted(it.get("name", "") for it in items if isinstance(it, dict))))
PY
)"
  [[ "$names" == *"bug"* && "$names" == *"enhancement"* && "$names" == *"question"* ]] || { CHECK_REASON="默认标签未懒初始化：${names}"; return 1; }
  CHECK_NOTE="labels=${names}"
  return 0
}

m04_label_attach() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/labels" '{"name":"p2-e2e","color":"ff0000","description":"e2e 标签"}' user
  [[ "$LAST_CODE" == "201" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="创建标签 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  LABEL_ID="$(jget label.id 2>/dev/null || jget id 2>/dev/null || true)"
  [[ -n "$LABEL_ID" && "$LABEL_ID" != "null" ]] || { CHECK_REASON="标签响应缺 id"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" "{\"labels\":[\"$LABEL_ID\"]}" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="挂标签 HTTP ${LAST_CODE}"; return 1; }
  local has; has="$(python3 - "$BODY" "$LABEL_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
issue = d.get("issue") or d
print(1 if any((l.get("id") == sys.argv[2]) for l in issue.get("labels") or []) else 0)
PY
)"
  [[ "$has" == "1" ]] || { CHECK_REASON="Issue 标签未挂载"; return 1; }
  return 0
}

m04_label_edit_delete() {
  need "$LABEL_ID" "标签未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/labels/$LABEL_ID" '{"color":"00ff00"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="编辑标签 HTTP ${LAST_CODE}"; return 1; }
  http_req DELETE "/api/works/$WORK_PUB/labels/$LABEL_ID" "" user
  [[ "$LAST_CODE" == "204" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="删除标签 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I3_NUM" "" other
  local gone; gone="$(python3 - "$BODY" "$LABEL_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
issue = d.get("issue") or d
print(0 if any((l.get("id") == sys.argv[2]) for l in issue.get("labels") or []) else 1)
PY
)"
  [[ "$gone" == "1" ]] || { CHECK_REASON="删除标签后 Issue 仍挂载该标签"; return 1; }
  return 0
}

m04_assignees() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" "{\"assignees\":[\"$USER_ID\",\"$OTHER_ID\"]}" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="指派 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  local n; n="$(jlen issue.assignees)"
  [[ "$n" == "2" ]] || { CHECK_REASON="指派后人数=${n}"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" "{\"assignees\":[\"$USER_ID\",\"$OTHER_ID\"]}" user
  [[ "$LAST_CODE" == "200" && "$(jlen issue.assignees)" == "2" ]] || { CHECK_REASON="重复指派非幂等"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" "{\"assignees\":[\"$OTHER_ID\"]}" user
  [[ "$LAST_CODE" == "200" && "$(jlen issue.assignees)" == "1" ]] || { CHECK_REASON="取消指派失败"; return 1; }
  return 0
}

m04_timeline() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues/$I3_NUM" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="详情 HTTP ${LAST_CODE}"; return 1; }
  local types; types="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(",".join(sorted({e.get("type", "") for e in d.get("timeline") or []})))
PY
)"
  local want
  for want in opened edited closed reopened locked unlocked labeled assigned; do
    [[ "$types" == *"$want"* ]] || { CHECK_REASON="时间线缺事件 ${want}（已有：${types}）"; return 1; }
  done
  CHECK_NOTE="timeline=${types}"
  return 0
}

m04_invalid_fixed_version() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  # lead 裁决（2026-12-01）：固定版语义与 P1 一致——版本不存在/不属于本作品 →
  # 404 version_not_found；版本存在但不合格（未发布/撤回/隔离/早于 context）→ 409 invalid_state。
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"state":"closed","stateReason":"completed","fixedVersionId":"ver_not_exists"}' user
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="不存在 fixedVersionId 期望 404，实际 ${LAST_CODE}"; return 1; }
  local code; code="$(jget error.code 2>/dev/null || true)"
  [[ "$code" == "version_not_found" ]] || { CHECK_REASON="错误码期望 version_not_found，实际 ${code:-<无>}"; return 1; }
  # 原子性：fixedVersionId 不合法时关闭动作不得部分生效（state 必须仍为 open）。
  http_req GET "/api/works/$WORK_PUB/issues/$I3_NUM" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="404 后读 Issue 详情 HTTP ${LAST_CODE}"; return 1; }
  if [[ "$(jget issue.state)" != "open" ]]; then
    CHECK_REASON="非法 fixedVersionId 返回 404 但 Issue 已被置为 $(jget issue.state)（关闭动作未原子回滚）"
    return 1
  fi
  # 合格版本（已发布、同作品）→ 关闭成功并回填 fixedVersionId。
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" "{\"state\":\"closed\",\"stateReason\":\"completed\",\"fixedVersionId\":\"$PUB_VERSION_ID\"}" user
  if [[ "$LAST_CODE" != "200" ]]; then CHECK_REASON="合格 fixedVersionId 关闭 HTTP ${LAST_CODE}（期望 200）"; return 1; fi
  [[ "$(jget issue.fixedVersionId 2>/dev/null || true)" == "$PUB_VERSION_ID" ]] || { CHECK_REASON="fixedVersionId 未回填"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I3_NUM" '{"state":"open"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="重开 HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m04_soft_delete() {
  need "$I3_ID" "生命周期 Issue 未创建" || return 2
  http_req DELETE "/api/works/$WORK_PUB/issues/$I3_NUM" "" user
  [[ "$LAST_CODE" == "204" ]] || { CHECK_REASON="软删 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I3_NUM" "" anon
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="软删后匿名详情期望 404，实际 ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues?limit=100" "" anon
  local present; present="$(python3 - "$BODY" "$I3_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$present" == "0" ]] || { CHECK_REASON="软删后列表仍出现"; return 1; }
  return 0
}

m04_owner_manage_scope_http() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  # 其他用户创建的公开 Issue（owner=linjian；作者=mingjing），用于验证“所有者管理他人 Issue”。
  http_req POST "/api/works/$WORK_PUB/issues" "{\"title\":\"P2 E2E scope 边界 Issue ${RUN_TITLE: -6}\",\"body\":\"scope 检查\",\"visibility\":\"public\"}" other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建 scope 测试 Issue HTTP ${LAST_CODE}"; return 1; }
  SCOPE_ISSUE_ID="$(jget issue.id)"; SCOPE_ISSUE_NUM="$(jget issue.number)"
  if [[ -z "$SCOPE_FEEDBACK_TOKEN" ]]; then
    SCOPE_FEEDBACK_TOKEN="$(oauth_pkce_token user "yaji:read yaji:feedback" || true)"
    SCOPE_PUBLISH_TOKEN="$(oauth_pkce_token user "yaji:read yaji:feedback yaji:publish" || true)"
  fi
  [[ -n "$SCOPE_FEEDBACK_TOKEN" && "$SCOPE_FEEDBACK_TOKEN" != "null" ]] || { CHECK_REASON="无法获取 feedback-only Bearer"; return 1; }
  [[ -n "$SCOPE_PUBLISH_TOKEN" && "$SCOPE_PUBLISH_TOKEN" != "null" ]] || { CHECK_REASON="无法获取 feedback+publish Bearer"; return 1; }

  local fail=0
  http_bearer PATCH "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" '{"locked":true}' "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "403" && "$(jget error.code 2>/dev/null || true)" == "insufficient_scope" ]] || { CHECK_REASON="feedback-only 锁定未 403 insufficient_scope（HTTP ${LAST_CODE}）"; fail=1; }
  http_bearer PATCH "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" '{"labels":[],"assignees":[]}' "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "403" ]] || { CHECK_REASON="feedback-only labels/assignees 未 403（HTTP ${LAST_CODE}）"; fail=1; }
  http_bearer PATCH "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" '{"state":"closed","stateReason":"completed"}' "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "403" ]] || { CHECK_REASON="feedback-only 关闭他人 Issue 未 403（HTTP ${LAST_CODE}）"; fail=1; }
  http_bearer DELETE "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" "" "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "403" ]] || { CHECK_REASON="feedback-only DELETE Issue 未 403（HTTP ${LAST_CODE}）"; fail=1; }
  http_bearer POST "/api/works/$WORK_PUB/labels" '{"name":"scope-e2e","color":"123456","description":""}' "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "403" ]] || { CHECK_REASON="feedback-only 创建标签未 403（HTTP ${LAST_CODE}）"; fail=1; }
  if [[ "$fail" != "0" ]]; then return 1; fi
  http_req GET "/api/issues/$SCOPE_ISSUE_ID" "" user
  [[ "$LAST_CODE" == "200" && "$(jget issue.locked)" == "false" && "$(jget issue.state)" == "open" ]] || { CHECK_REASON="scope 拒绝后 Issue 状态被改变"; return 1; }
  # 作者本人（feedback scope）编辑自己的 Issue → 200。
  http_bearer PATCH "/api/works/$WORK_PUB/issues/$I1_NUM" '{"title":"P2 E2E 作者 feedback scope 编辑"}' "$SCOPE_FEEDBACK_TOKEN"
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作者 feedback-only 编辑自己 Issue HTTP ${LAST_CODE}"; return 1; }
  # publish+feedback：所有者管理他人 Issue / 标签 CRUD / 软删 → 成功。
  http_bearer PATCH "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" '{"locked":true}' "$SCOPE_PUBLISH_TOKEN"
  [[ "$LAST_CODE" == "200" && "$(jget issue.locked)" == "true" ]] || { CHECK_REASON="publish Bearer 锁定 Issue 失败（HTTP ${LAST_CODE}）"; return 1; }
  http_bearer POST "/api/works/$WORK_PUB/labels" '{"name":"scope-publish","color":"654321","description":"e2e"}' "$SCOPE_PUBLISH_TOKEN"
  [[ "$LAST_CODE" == "201" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="publish Bearer 创建标签 HTTP ${LAST_CODE}"; return 1; }
  local lid; lid="$(jget label.id 2>/dev/null || jget id 2>/dev/null || true)"
  http_bearer DELETE "/api/works/$WORK_PUB/labels/$lid" "" "$SCOPE_PUBLISH_TOKEN"
  [[ "$LAST_CODE" == "204" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="publish Bearer 删除标签 HTTP ${LAST_CODE}"; return 1; }
  http_bearer DELETE "/api/works/$WORK_PUB/issues/$SCOPE_ISSUE_NUM" "" "$SCOPE_PUBLISH_TOKEN"
  [[ "$LAST_CODE" == "204" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="publish Bearer 软删 Issue HTTP ${LAST_CODE}"; return 1; }
  CHECK_NOTE="HTTP：feedback-only 管理动作均 403 且无副作用；publish 200/201/204；作者本人 feedback 可编辑"
  return 0
}

# ---------------------------------------------------------------------------
# M05 管理员治理边界
# ---------------------------------------------------------------------------

m05_admin_hide() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"hide","reason":"e2e 违规内容处置"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="管理员隐藏 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="隐藏后匿名期望 404，实际 ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="隐藏后所有者期望 200，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget issue.hidden)" == "true" ]] || { CHECK_REASON="所有者视图 hidden 不为 true"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="管理员读隐藏 Issue 期望 200，实际 ${LAST_CODE}"; return 1; }
  jhas issue.hiddenReason || { CHECK_REASON="管理员视图缺 hiddenReason"; return 1; }
  return 0
}

m05_admin_unhide() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"unhide","reason":"e2e 解除隐藏"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="管理员解除隐藏 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="解除隐藏后匿名期望 200，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m05_admin_delete_comment() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/issues/$I1_ID/comments" '{"body":"管理员将删除的违规评论"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建待删评论 HTTP ${LAST_CODE}"; return 1; }
  local cid; cid="$(jget comment.id)"
  http_req DELETE "/api/admin/issues/$I1_ID/comments/$cid" '{"reason":"e2e 违规评论删除"}' admin
  [[ "$LAST_CODE" == "204" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="管理员删评论 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" user
  local present; present="$(python3 - "$BODY" "$cid" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((c.get("id") == sys.argv[2]) for c in d.get("comments") or []) else 0)
PY
)"
  [[ "$present" == "0" ]] || { CHECK_REASON="管理员删除的评论仍可读"; return 1; }
  return 0
}

m05_admin_cannot_close() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I1_NUM" '{"state":"closed","stateReason":"completed"}' admin
  assert_admin_denied "$LAST_CODE" || { CHECK_REASON="管理员关闭 Issue 未被拒绝（HTTP ${LAST_CODE}）"; return 1; }
  return 0
}

m05_admin_cannot_label() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/labels" '{"name":"admin-e2e","color":"abcdef","description":""}' user
  local lid; lid="$(jget label.id 2>/dev/null || jget id 2>/dev/null || true)"
  http_req PATCH "/api/works/$WORK_PUB/issues/$I1_NUM" "{\"labels\":[\"$lid\"]}" admin
  assert_admin_denied "$LAST_CODE" || { CHECK_REASON="管理员加标签未被拒绝（HTTP ${LAST_CODE}）"; return 1; }
  return 0
}

m05_admin_cannot_visibility() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req PATCH "/api/works/$WORK_PUB/issues/$I1_NUM" '{"visibility":"internal"}' admin
  assert_admin_denied "$LAST_CODE" || { CHECK_REASON="管理员改 Issue 可见性未被拒绝（HTTP ${LAST_CODE}）"; return 1; }
  return 0
}

m05_admin_internal_issue_404() {
  need "$I2_ID" "内部 Issue 未创建" || return 2
  http_req POST "/api/admin/issues/$I2_ID/moderate" '{"action":"hide","reason":"e2e 内部 Issue 不可由管理员治理"}' admin
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="管理员治理 effective-internal Issue 期望 404，实际 ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I2_NUM" "" user
  [[ "$LAST_CODE" == "200" && "$(jget issue.hidden)" == "false" ]] || { CHECK_REASON="内部 Issue 被管理员隐藏（越权生效）"; return 1; }
  return 0
}

m05_admin_private_issue_404() {
  need "$WORK_PRIV" "私有作品未创建" || return 2
  http_req POST "/api/works/$WORK_PRIV/issues" '{"title":"私有作品内部 Issue","body":"管理员不可治理"}' user
  local code="$LAST_CODE"
  local iid; iid="$(jget issue.id 2>/dev/null || true)"
  if [[ "$code" != "201" || -z "$iid" ]]; then CHECK_REASON="私有作品内部 Issue 创建失败 HTTP ${code}"; return 1; fi
  http_req POST "/api/admin/issues/$iid/moderate" '{"action":"hide","reason":"e2e 私有作品不可治理"}' admin
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="管理员治理私有作品 Issue 期望 404，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m05_admin_moderate_work_internal_404() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  # owner 把作品 issues_visibility 转 internal 后，公开 Issue 不再是 effective public，
  # 管理员不得治理（404），并确认未被隐藏。
  http_req PATCH "/api/works/$WORK_PUB" '{"issuesVisibility":"internal"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作品 issuesVisibility=internal HTTP ${LAST_CODE}"; return 1; }
  http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"hide","reason":"e2e work-internal 不可治理"}' admin
  local code="$LAST_CODE"
  [[ "$code" == "404" ]] || { CHECK_REASON="work issues_visibility=internal 时 admin moderate 期望 404，实际 ${code}"; http_req PATCH "/api/works/$WORK_PUB" '{"issuesVisibility":"public"}' user >/dev/null 2>&1 || true; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" user
  [[ "$LAST_CODE" == "200" && "$(jget issue.hidden)" == "false" ]] || { CHECK_REASON="work-internal 治理请求仍隐藏了 Issue"; http_req PATCH "/api/works/$WORK_PUB" '{"issuesVisibility":"public"}' user >/dev/null 2>&1 || true; return 1; }
  http_req PATCH "/api/works/$WORK_PUB" '{"issuesVisibility":"public"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="恢复 issuesVisibility=public HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m05_admin_read_hidden_requires_admin_scope() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"hide","reason":"e2e hidden 读取 scope 检查"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="隐藏 Issue HTTP ${LAST_CODE}"; return 1; }
  if [[ -z "$ADMIN_READ_TOKEN" ]]; then
    ADMIN_READ_TOKEN="$(oauth_pkce_token admin "yaji:read" || true)"
  fi
  if [[ -z "$ADMIN_READ_TOKEN" || "$ADMIN_READ_TOKEN" == "null" ]]; then
    http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"unhide","reason":"e2e 无法获取只读 admin token，恢复"}' admin >/dev/null 2>&1 || true
    CHECK_REASON="无法获取 role=admin 且 scope=yaji:read 的 Bearer"
    return 1
  fi
  # role=admin + 仅 yaji:read：hidden Issue 不得返回 404（且不得返回 hiddenReason）。
  http_bearer GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" "$ADMIN_READ_TOKEN"
  local code="$LAST_CODE" body_leak=0
  [[ "$code" == "404" ]] || body_leak=1
  if grep -q 'hiddenReason' "$BODY" 2>/dev/null; then body_leak=1; fi
  http_req POST "/api/admin/issues/$I1_ID/moderate" '{"action":"unhide","reason":"e2e hidden 读取 scope 检查恢复"}' admin
  if [[ "$body_leak" != "0" ]]; then CHECK_REASON="仅 yaji:read 的 admin Bearer 读取 hidden Issue 未按 404 裁剪（HTTP ${code}）"; return 1; fi
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="恢复公开后匿名读 HTTP ${LAST_CODE}"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# M06 举报
# ---------------------------------------------------------------------------

m06_report_validation() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/reports" '{"category":"copyright","detail":"太短"}' other
  [[ "$LAST_CODE" == "400" ]] || { CHECK_REASON="过短举报 detail 期望 400，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m06_submit_report() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/reports" '{"category":"copyright","detail":"P2 e2e 举报详情：疑似版权问题，至少十个字符。"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="提交举报 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  REPORT_ID="$(jget report.id 2>/dev/null || true)"
  [[ -n "$REPORT_ID" && "$REPORT_ID" != "null" ]] || { CHECK_REASON="举报响应缺 report.id"; return 1; }
  python3 - "$BODY" <<'PY' || { CHECK_REASON="举报提交响应泄漏 internalReason/reporter"; return 1; }
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
rep = d.get("report") or d
for k in ("reporter", "internalReason", "handledBy"):
    if k in rep:
        raise SystemExit(1)
PY
  return 0
}

m06_my_reports_privacy() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req GET /api/me/reports "" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="我的举报 HTTP ${LAST_CODE}"; return 1; }
  local found; found="$(python3 - "$BODY" "$REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$found" == "1" ]] || { CHECK_REASON="我的举报列表不含刚提交的举报"; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="举报提交者视图泄漏 internalReason/reporter"; return 1; }
  local cc; cc="$(hdr Cache-Control)"
  [[ "$cc" == *"no-store"* ]] || { CHECK_REASON="举报列表非 no-store：${cc}"; return 1; }
  return 0
}

m06_other_user_cannot_see() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req GET /api/me/reports "" user
  local found; found="$(python3 - "$BODY" "$REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any((it.get("id") == sys.argv[2]) for it in d.get("items") or []) else 0)
PY
)"
  [[ "$found" == "0" ]] || { CHECK_REASON="他人能看到不属于自己的举报"; return 1; }
  return 0
}

m06_admin_queue() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req GET "/api/admin/reports?status=open&limit=100" "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="管理员举报队列 HTTP ${LAST_CODE}"; return 1; }
  local ok; ok="$(python3 - "$BODY" "$REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for it in d.get("items") or []:
    if it.get("id") == sys.argv[2]:
        rep = it.get("reporter") or {}
        if not rep.get("id") or not rep.get("displayName"):
            raise SystemExit(2)
        if "internalReason" not in it or "handledBy" not in it:
            raise SystemExit(3)
        raise SystemExit(0)
raise SystemExit(1)
PY
)"; local rc=$?
  [[ "$rc" == "0" ]] || { CHECK_REASON="管理员队列缺 reporter/internalReason（rc=${rc}）"; return 1; }
  local cc; cc="$(hdr Cache-Control)"
  [[ "$cc" == *"no-store"* ]] || { CHECK_REASON="管理员举报队列非 no-store：${cc}"; return 1; }
  return 0
}

m06_decide_reviewing() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req POST "/api/admin/reports/$REPORT_ID/decide" '{"decision":"reviewing","internalReason":"e2e 内部理由：进入复核"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="处置 reviewing HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  http_req GET /api/me/reports "" other
  local ok; ok="$(python3 - "$BODY" "$REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for it in d.get("items") or []:
    if it.get("id") == sys.argv[2]:
        if it.get("status") != "reviewing":
            raise SystemExit(2)
        if it.get("resolution") is not None:
            raise SystemExit(3)
        raise SystemExit(0)
raise SystemExit(1)
PY
)"; local rc=$?
  [[ "$rc" == "0" ]] || { CHECK_REASON="提交者视图状态/结论不符（rc=${rc}）"; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="reviewing 后提交者视图泄漏内部理由"; return 1; }
  return 0
}

m06_decide_resolved_no_auto_takedown() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req POST "/api/admin/reports/$REPORT_ID/decide" '{"decision":"resolved","internalReason":"e2e 内部理由：确认违规","resolution":"已处理，内容保持可见"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="处置 resolved HTTP ${LAST_CODE}"; return 1; }
  http_req GET /api/me/reports "" other
  local ok; ok="$(python3 - "$BODY" "$REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for it in d.get("items") or []:
    if it.get("id") == sys.argv[2]:
        if it.get("status") != "resolved" or it.get("resolution") != "已处理，内容保持可见":
            raise SystemExit(2)
        raise SystemExit(0)
raise SystemExit(1)
PY
)"; local rc=$?
  [[ "$rc" == "0" ]] || { CHECK_REASON="resolved 后提交者视图不符（rc=${rc}）"; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="resolved 后泄漏 internalReason/reporter"; return 1; }
  # 处置不自动下架/不自动关闭 Issue。
  http_req GET "/api/works/$WORK_PUB" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="处置举报后作品被自动下架（HTTP ${LAST_CODE}）"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues/$I1_NUM" "" anon
  [[ "$LAST_CODE" == "200" && "$(jget issue.state)" == "open" ]] || { CHECK_REASON="处置举报后 Issue 被自动关闭/隐藏"; return 1; }
  return 0
}

m06_terminal_409() {
  need "$REPORT_ID" "举报未创建" || return 2
  http_req POST "/api/admin/reports/$REPORT_ID/decide" '{"decision":"dismissed","internalReason":"e2e 重复处置","resolution":"重复"}' admin
  [[ "$LAST_CODE" == "409" ]] || { CHECK_REASON="终态再处置期望 409，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "report_not_open" ]] || { CHECK_REASON="错误码不是 report_not_open"; return 1; }
  return 0
}

m06_private_report_404() {
  need "$WORK_PRIV" "私有作品未创建" || return 2
  http_req POST "/api/works/$WORK_PRIV/reports" '{"category":"spam","detail":"私有作品的举报应不可提交"}' other
  [[ "$LAST_CODE" == "404" ]] || { CHECK_REASON="私有作品举报期望 404，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m06_legacy_feedback_routes() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/feedback" '{"kind":"report","title":"旧路由"}' other
  local c1="$LAST_CODE"
  http_req GET "/api/feedback/legacy-id" "" other
  local c2="$LAST_CODE"
  http_req GET /api/me/feedback "" other
  local c3="$LAST_CODE"
  http_req POST "/api/feedback/legacy-id/dismiss" '{}' admin
  local c4="$LAST_CODE"
  http_req GET /api/admin/quality "" admin
  local c5="$LAST_CODE"
  assert_no_legacy_feedback_routes "$c1" "$c2" "$c3" "$c4" || {
    CHECK_REASON="旧 feedback 路由仍存在：submit=${c1} get=${c2} mine=${c3} dismiss=${c4}"
    return 1
  }
  [[ "$c5" == "404" ]] || { CHECK_REASON="旧 /api/admin/quality 期望 404，实际 ${c5}"; return 1; }
  CHECK_NOTE="旧路由全部 404/405"
  return 0
}

m06_admin_decide_private_work_report() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  # 作品公开时提交举报 → 转私（举报行保留）→ 管理员 decide 必须 404，且不误处置。
  http_req POST "/api/works/$WORK_PUB2/reports" '{"category":"spam","detail":"P2 e2e 私有作品门禁举报详情（至少十个字符）。"}' other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="公开时提交举报 HTTP ${LAST_CODE}"; return 1; }
  PRIVATE_REPORT_ID="$(jget report.id 2>/dev/null || true)"
  [[ -n "$PRIVATE_REPORT_ID" && "$PRIVATE_REPORT_ID" != "null" ]] || { CHECK_REASON="举报响应缺 id"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"private"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作品转私 HTTP ${LAST_CODE}"; return 1; }
  http_req POST "/api/admin/reports/$PRIVATE_REPORT_ID/decide" '{"decision":"resolved","internalReason":"e2e 私有作品不应处置","resolution":"不应生效"}' admin
  if [[ "$LAST_CODE" != "404" ]]; then
    CHECK_REASON="private 作品举报 decide 期望 404，实际 ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"
    http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user >/dev/null 2>&1 || true
    return 1
  fi
  http_req GET "/api/me/reports?limit=100" "" other
  local state; state="$(python3 - "$BODY" "$PRIVATE_REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for it in d.get("items") or []:
    if it.get("id") == sys.argv[2]:
        print((it.get("status") or "") + "|" + str(it.get("resolution")))
        raise SystemExit
print("missing|")
PY
)"
  [[ "$state" == "open|None" ]] || { CHECK_REASON="decide 被拒后举报状态被改变：${state}"; http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user >/dev/null 2>&1 || true; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="举报提交者视图泄漏 internalReason"; http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user >/dev/null 2>&1 || true; return 1; }
  http_req GET "/api/admin/reports?workId=$WORK_PUB2&limit=100" "" admin
  local inq; inq="$(python3 - "$BODY" "$PRIVATE_REPORT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(1 if any(it.get("id") == sys.argv[2] for it in d.get("items") or []) else 0)
PY
)"
  if [[ "$inq" != "0" ]]; then
    CHECK_REASON="private 作品举报仍出现在管理员队列"
    http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user >/dev/null 2>&1 || true
    return 1
  fi
  # 恢复公开供后续归档/下架场景。
  http_req PATCH "/api/works/$WORK_PUB2" '{"visibility":"public"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="恢复公开 HTTP ${LAST_CODE}"; return 1; }
  CHECK_NOTE="decide 404、举报仍 open、无 internalReason、队列不含该举报"
  return 0
}

# ---------------------------------------------------------------------------
# M07 通知（在 M08 之后执行，覆盖 takedown/restored/quarantined/appeal）
# ---------------------------------------------------------------------------

m07_issue_notifications() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/issues" "{\"title\":\"P2 E2E 通知 Issue ${RUN_TITLE: -8}\",\"body\":\"通知\",\"visibility\":\"public\"}" other
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="创建通知 Issue HTTP ${LAST_CODE}"; return 1; }
  I7_ID="$(jget issue.id)"; I7_NUM="$(jget issue.number)"
  http_req POST "/api/issues/$I7_ID/comments" '{"body":"所有者评论触发作者通知"}' user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="所有者评论 HTTP ${LAST_CODE}"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I7_NUM" "{\"assignees\":[\"$OTHER_ID\"]}" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="指派通知 Issue HTTP ${LAST_CODE}"; return 1; }
  http_req PATCH "/api/works/$WORK_PUB/issues/$I7_NUM" '{"state":"closed","stateReason":"completed"}' user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="所有者关闭 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/me/notifications?limit=100" "" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="其他用户通知列表 HTTP ${LAST_CODE}"; return 1; }
  local types; types="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(",".join(sorted({it.get("type", "") for it in d.get("items") or []})))
PY
)"
  local want
  for want in issue_commented issue_assigned issue_closed; do
    [[ "$types" == *"$want"* ]] || { CHECK_REASON="通知缺类型 ${want}（已有：${types}）"; return 1; }
  done
  [[ "$(jget unreadCount)" -ge 3 ]] || { CHECK_REASON="unreadCount < 3（$(jget unreadCount)）"; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="通知泄漏举报人/内部理由"; return 1; }
  local cc; cc="$(hdr Cache-Control)"
  [[ "$cc" == *"no-store"* ]] || { CHECK_REASON="通知列表非 no-store：${cc}"; return 1; }
  CHECK_NOTE="types=${types} unread=$(jget unreadCount)"
  return 0
}

m07_owner_event_notifications() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/me/notifications?limit=100" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="所有者通知列表 HTTP ${LAST_CODE}"; return 1; }
  local types; types="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(",".join(sorted({it.get("type", "") for it in d.get("items") or []})))
PY
)"
  local want
  for want in issue_opened takedown restored quarantined appeal_decided; do
    [[ "$types" == *"$want"* ]] || { CHECK_REASON="所有者通知缺类型 ${want}（已有：${types}）"; return 1; }
  done
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="所有者通知泄漏举报人/内部理由"; return 1; }
  CHECK_NOTE="types=${types}"
  return 0
}

m07_mark_read() {
  http_req GET "/api/me/notifications?limit=100" "" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="通知列表 HTTP ${LAST_CODE}"; return 1; }
  local unread_before; unread_before="$(jget unreadCount)"
  local first; first="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = [it for it in (d.get("items") or []) if not it.get("readAt")]
print(items[0]["id"] if items else "")
PY
)"
  [[ -n "$first" ]] || { skip_check "m07_mark_read" "通知未读为空" "unread=0"; return 0; }
  http_req POST /api/me/notifications/read "{\"ids\":[\"$first\"]}" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="标记单条已读 HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget updated)" -ge 1 ]] || { CHECK_REASON="updated=0"; return 1; }
  local unread_after; unread_after="$(jget unreadCount)"
  [[ "$unread_after" -lt "$unread_before" ]] || { CHECK_REASON="unreadCount 未减少（${unread_before}→${unread_after}）"; return 1; }
  http_req POST /api/me/notifications/read '{"all":true}' other
  [[ "$LAST_CODE" == "200" && "$(jget unreadCount)" == "0" ]] || { CHECK_REASON="全部已读失败"; return 1; }
  http_req GET "/api/me/notifications?unreadOnly=1" "" other
  [[ "$(jlen items)" == "0" ]] || { CHECK_REASON="全部已读后 unreadOnly=1 仍有条目"; return 1; }
  return 0
}

m07_cannot_mark_others() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/me/notifications?limit=100" "" user
  local owner_unread; owner_unread="$(jget unreadCount)"
  local owner_id; owner_id="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = [it for it in (d.get("items") or []) if not it.get("readAt")]
print(items[0]["id"] if items else "")
PY
)"
  if [[ -z "$owner_id" ]]; then skip_check "m07_cannot_mark_others" "所有者无未读通知" "无未读"; return 0; fi
  http_req POST /api/me/notifications/read "{\"ids\":[\"$owner_id\"]}" other
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="他人通知标记 HTTP ${LAST_CODE}"; return 1; }
  local updated; updated="$(jget updated)"
  [[ "$updated" == "0" ]] || { CHECK_REASON="他人通知被标记 updated=${updated}"; return 1; }
  http_req GET "/api/me/notifications?limit=100" "" user
  [[ "$(jget unreadCount)" == "$owner_unread" ]] || { CHECK_REASON="所有者未读数被他用户改变"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# M08 归档 / 下架 / 隔离 / 申诉
# ---------------------------------------------------------------------------

m08_archive() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB2/archive" '{}' user
  [[ "$LAST_CODE" == "200" || "$LAST_CODE" == "204" ]] || { CHECK_REASON="归档 HTTP ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB2/issues" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="归档后所有者读 Issues 期望 200，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m08_archived_writes_blocked() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB2/issues" '{"title":"归档后新建","body":"应拒绝"}' user
  local c1="$LAST_CODE" ec1; ec1="$(jget error.code 2>/dev/null || true)"
  http_req GET "/api/works/$WORK_PUB2/issues?limit=100" "" user
  local iid inum
  iid="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(items[0].get("id", "") if items else "")
PY
)"
  inum="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(items[0].get("number", "") if items else "")
PY
)"
  if [[ -z "$iid" ]]; then CHECK_REASON="归档后无法找到既有 Issue（无法验证写冻结）"; return 1; fi
  http_req POST "/api/issues/$iid/comments" '{"body":"归档后评论"}' user
  local c2="$LAST_CODE" ec2; ec2="$(jget error.code 2>/dev/null || true)"
  http_req PATCH "/api/works/$WORK_PUB2/issues/$inum" '{"locked":true}' user
  local c3="$LAST_CODE" ec3; ec3="$(jget error.code 2>/dev/null || true)"
  if [[ "$c1" == "409" && "$ec1" == "work_archived" && "$c2" == "409" && "$ec2" == "work_archived" && "$c3" == "409" && "$ec3" == "work_archived" ]]; then
    CHECK_NOTE="新建/评论/管理均 409 work_archived"
    return 0
  fi
  CHECK_REASON="归档写冻结不符：create=${c1}/${ec1} comment=${c2}/${ec2} lock=${c3}/${ec3}"
  return 1
}

m08_unarchive() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB2/unarchive" '{}' user
  [[ "$LAST_CODE" == "200" || "$LAST_CODE" == "204" ]] || { CHECK_REASON="解档 HTTP ${LAST_CODE}"; return 1; }
  http_req POST "/api/works/$WORK_PUB2/issues" '{"title":"解档后新建 Issue","body":"恢复可写"}' user
  [[ "$LAST_CODE" == "201" ]] || { CHECK_REASON="解档后新建 Issue HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m08_takedown_restore() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/admin/works/$WORK_PUB2/takedown" '{"category":"other","internalReason":"P2 e2e 下架演练理由（十个字以上）"}' admin
  [[ "$LAST_CODE" == "200" || "$LAST_CODE" == "204" ]] || { CHECK_REASON="管理员下架 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  local action; action="$(jget actionId 2>/dev/null || true)"
  [[ -n "$action" && "$action" != "null" ]] || { CHECK_REASON="下架响应缺 actionId"; return 1; }
  TAKEDOWN_ACTION="$action"
  http_req GET "/api/works/$WORK_PUB2" "" anon
  [[ "$LAST_CODE" == "410" || "$LAST_CODE" == "404" ]] || { CHECK_REASON="下架后公开面期望 410/404，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "work_taken_down" ]] || { CHECK_REASON="下架错误码不是 work_taken_down"; return 1; }
  http_req GET "/api/works/$WORK_PUB2/issues" "" anon
  [[ "$LAST_CODE" == "410" || "$LAST_CODE" == "404" ]] || { CHECK_REASON="下架后匿名 Issues 期望 410/404，实际 ${LAST_CODE}"; return 1; }
  http_req GET "/api/works/$WORK_PUB2/issues" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="下架后所有者读 Issues 期望 200，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m08_takedown_writes_blocked() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/works/$WORK_PUB2/issues" '{"title":"下架后新建","body":"应拒绝"}' user
  local c1="$LAST_CODE"
  http_req GET "/api/works/$WORK_PUB2/issues?limit=100" "" user
  local iid inum
  iid="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(items[0].get("id", "") if items else "")
PY
)"
  inum="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(items[0].get("number", "") if items else "")
PY
)"
  if [[ -z "$iid" ]]; then CHECK_REASON="下架后无法找到既有 Issue"; return 1; fi
  http_req POST "/api/issues/$iid/comments" '{"body":"下架后评论"}' user
  local c2="$LAST_CODE"
  if [[ "$c1" != "2"* && "$c1" != "0" && "$c2" != "2"* && "$c2" != "0" ]]; then
    return 0
  fi
  CHECK_REASON="下架后写操作未被拒绝：create=${c1} comment=${c2}"
  return 1
}

m08_restore() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/admin/works/$WORK_PUB2/restore" "{\"actionId\":\"$TAKEDOWN_ACTION\",\"internalReason\":\"P2 e2e 恢复演练理由（十个字以上）\"}" admin
  [[ "$LAST_CODE" == "200" || "$LAST_CODE" == "204" ]] || { CHECK_REASON="恢复 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  http_req GET "/api/works/$WORK_PUB2" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="恢复后公开面期望 200，实际 ${LAST_CODE}"; return 1; }
  return 0
}

m08_quarantine_restore() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  need "$PUB2_VERSION_ID" "作品2 版本未就绪" || return 2
  http_req POST "/api/admin/works/$WORK_PUB2/versions/$PUB2_VERSION_ID/takedown" '{"category":"malware","internalReason":"P2 e2e 版本隔离理由（十个字以上）"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="隔离版本 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  [[ "$(jget version.status 2>/dev/null || jget status 2>/dev/null || true)" == "quarantined" ]] || { CHECK_REASON="隔离后状态不是 quarantined"; return 1; }
  http_req GET /api/admin/moderation "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="治理队列 HTTP ${LAST_CODE}"; return 1; }
  local qcount; qcount="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
counts = d.get("counts") if isinstance(d.get("counts"), dict) else d
if isinstance(counts.get("quarantinedVersions"), int):
    print(counts["quarantinedVersions"]); raise SystemExit
if isinstance(d.get("quarantined"), list):
    print(len(d["quarantined"])); raise SystemExit
if isinstance(d.get("quarantinedVersions"), int):
    print(d["quarantinedVersions"]); raise SystemExit
print(-1)
PY
)"
  [[ "$qcount" -ge 1 ]] || { CHECK_REASON="治理队列 quarantinedVersions=${qcount}"; return 1; }
  http_req POST "/api/admin/works/$WORK_PUB2/versions/$PUB2_VERSION_ID/restore" '{"internalReason":"P2 e2e 版本恢复理由（十个字以上）"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="恢复版本 HTTP ${LAST_CODE}"; return 1; }
  return 0
}

m08_appeal() {
  need "$WORK_PUB2" "公开作品2 未创建" || return 2
  http_req POST "/api/admin/works/$WORK_PUB2/takedown" '{"category":"harassment","internalReason":"P2 e2e 申诉前下架理由（十个字以上）"}' admin
  [[ "$LAST_CODE" == "200" || "$LAST_CODE" == "204" ]] || { CHECK_REASON="申诉前下架 HTTP ${LAST_CODE}"; return 1; }
  local action; action="$(jget actionId 2>/dev/null || true)"
  http_req POST "/api/works/$WORK_PUB2/appeals" '{"message":"P2 e2e 申诉说明：请求管理员复核下架决定。"}' user
  [[ "$LAST_CODE" == "201" || "$LAST_CODE" == "200" ]] || { CHECK_REASON="提交申诉 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  local appeal; appeal="$(jget appeal.id 2>/dev/null || jget id 2>/dev/null || true)"
  [[ -n "$appeal" && "$appeal" != "null" ]] || { CHECK_REASON="申诉响应缺 id"; return 1; }
  http_req GET /api/admin/appeals "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="申诉队列 HTTP ${LAST_CODE}"; return 1; }
  http_req POST "/api/admin/appeals/$appeal/decide" '{"decision":"accepted","reason":"P2 e2e 申诉通过，恢复作品。"}' admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="申诉处置 HTTP ${LAST_CODE}（$(jget error.code 2>/dev/null || true)）"; return 1; }
  http_req GET "/api/works/$WORK_PUB2" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="申诉通过后作品仍不可读（HTTP ${LAST_CODE}）"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# M09 MCP
# ---------------------------------------------------------------------------

mcp_post() { # mcp_post <token> <payload>
  local token="$1" payload="$2"
  local -a args=(-sS -o "$TMP/mcp-raw" -D "$TMP/mcp-headers" -w '%{http_code}' --max-time 60 -X POST
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data "$payload")
  [[ -n "$token" ]] && args+=(-H "Authorization: Bearer $token")
  MCP_CODE="$(curl "${args[@]}" "$BASE_URL/mcp" 2>>"$TMP/curl.err")" || MCP_CODE="000"
  python3 - "$TMP/mcp-raw" "$BODY" <<'PY'
import json, sys
raw = open(sys.argv[1], "rb").read().decode("utf-8", "replace")
body = raw
if raw.lstrip().startswith("data:") or "\ndata:" in raw:
    parts = [ln[5:].strip() for ln in raw.splitlines() if ln.startswith("data:")]
    body = parts[-1] if parts else ""
try:
    data = json.loads(body)
except Exception:
    data = {"_unparsed": True}
json.dump(data, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False)
PY
}

mcp_tool() { # mcp_tool <token> <tool> <json-args>
  local token="$1" tool="$2" args="$3" payload
  payload="$(python3 -c 'import json,sys
print(json.dumps({"jsonrpc":"2.0","id":91,"method":"tools/call","params":{"name":sys.argv[1],"arguments":json.loads(sys.argv[2])}}))' "$tool" "$args" 2>/dev/null)" || return 1
  mcp_post "$token" "$payload"
}

mcp_success() { # tools/call 成功：HTTP 200、isError=false、structuredContent 对象
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP HTTP ${MCP_CODE}"; return 1; }
  python3 - "$BODY" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print("parse_error", file=sys.stderr); raise SystemExit(1)
res = d.get("result") or {}
if res.get("isError"):
    print(json.dumps(d, ensure_ascii=False)[:500], file=sys.stderr); raise SystemExit(2)
sc = res.get("structuredContent")
if not isinstance(sc, dict):
    print(json.dumps(d, ensure_ascii=False)[:500], file=sys.stderr); raise SystemExit(3)
raise SystemExit(0)
PY
}

mcp_obj() { json_path "$BODY" "result.structuredContent.object.${1:-}" 2>/dev/null || true; }

oauth_pkce_token() { # oauth_pkce_token <user|admin> [scope] → stdout token
  local which="$1" redirect="http://127.0.0.1:53682/p2-e2e-callback" scope_arg="${2:-$DEFAULT_OAUTH_SCOPE}"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"client_name":"p2-e2e","redirect_uris":[sys.argv[1]],"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"response_types":["code"],"scope":sys.argv[2]}))' "$redirect" "$scope_arg")"
  http_req POST /oauth/register "$body" anon
  [[ "$LAST_CODE" == "201" || "$LAST_CODE" == "200" ]] || return 1
  local client_id; client_id="$(jget client_id)"
  [[ -n "$client_id" && "$client_id" != "null" ]] || return 1
  local pkce verifier challenge state
  pkce="$(python3 - <<'PY'
import base64, hashlib, secrets
v = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
c = base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode()
s = base64.urlsafe_b64encode(secrets.token_bytes(16)).rstrip(b"=").decode()
print(v, c, s)
PY
)"
  verifier="$(awk '{print $1}' <<<"$pkce")"
  challenge="$(awk '{print $2}' <<<"$pkce")"
  state="$(awk '{print $3}' <<<"$pkce")"
  local scope="$scope_arg"
  local query
  query="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"response_type":"code","client_id":sys.argv[1],"redirect_uri":sys.argv[2],"state":sys.argv[3],"code_challenge":sys.argv[4],"code_challenge_method":"S256","scope":sys.argv[5]}))' "$client_id" "$redirect" "$state" "$challenge" "$scope")"
  http_req GET "/oauth/authorize?$query" "" "$which"
  [[ "$LAST_CODE" == "200" ]] || return 1
  local state_token
  state_token="$(grep -o 'name="state_token" value="[^"]*"' "$BODY" | head -1 | sed 's/.*value="//; s/"$//')"
  [[ -n "$state_token" ]] || return 1
  local data
  data="state_token=$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1]))' "$state_token")&decision=approve"
  LAST_METHOD="POST"; LAST_PATH="/oauth/authorize"
  local post_jar="$JAR_USER"
  [[ "$which" == "admin" ]] && post_jar="$JAR_ADMIN"
  LAST_CODE="$(curl -sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X POST \
    -H 'Content-Type: application/x-www-form-urlencoded' --data "$data" \
    -b "$post_jar" -c "$post_jar" "$BASE_URL/oauth/authorize" 2>>"$TMP/curl.err")" || LAST_CODE="000"
  [[ "$LAST_CODE" == "302" ]] || return 1
  local location code
  location="$(grep -i '^location:' "$HDRS" 2>/dev/null | head -1 | sed 's/^[^:]*:[[:space:]]*//; s/\r$//')"
  code="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.parse_qs(urllib.parse.urlparse(sys.argv[1]).query).get("code",[""])[0])' "$location" 2>/dev/null || true)"
  [[ -n "$code" ]] || return 1
  local tokendata
  tokendata="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"grant_type":"authorization_code","code":sys.argv[1],"redirect_uri":sys.argv[2],"client_id":sys.argv[3],"code_verifier":sys.argv[4]}))' "$code" "$redirect" "$client_id" "$verifier")"
  LAST_CODE="$(curl -sS -o "$BODY" -D "$HDRS" -w '%{http_code}' --max-time 60 -X POST \
    -H 'Content-Type: application/x-www-form-urlencoded' --data "$tokendata" "$BASE_URL/oauth/token" 2>>"$TMP/curl.err")" || LAST_CODE="000"
  [[ "$LAST_CODE" == "200" ]] || return 1
  json_path "$BODY" access_token
}

m09_oauth() {
  if [[ -n "$MCP_TOKEN_IN" ]]; then MCP_TOKEN="$MCP_TOKEN_IN"; CHECK_NOTE="使用外部 YAJI_E2E_MCP_TOKEN"; return 0; fi
  local token; token="$(oauth_pkce_token user || true)"
  if [[ -n "$token" && "$token" != "null" ]]; then MCP_TOKEN="$token"; CHECK_NOTE="OAuth PKCE 动态注册+授权码换取成功"; return 0; fi
  CHECK_REASON="OAuth PKCE 获取用户 Bearer 失败"
  return 1
}

m09_owner_manage_requires_publish_scope() {
  need "$I1_ID" "公开 Issue 未创建" || return 2
  # 只读+feedback scope 的 Bearer 不得执行 owner 管理动作（yaji:publish）。
  local scoped; scoped="$(oauth_pkce_token user "yaji:read yaji:feedback" || true)"
  if [[ -z "$scoped" || "$scoped" == "null" ]]; then
    CHECK_REASON="无法获取只读+feedback scope 的 Bearer"
    return 1
  fi
  mcp_tool "$scoped" yaji_manage_issue "{\"workId\":\"$WORK_PUB\",\"number\":\"$I1_NUM\",\"locked\":true}"
  local code; code="$(python3 - "$BODY" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print(""); raise SystemExit
err = d.get("error") or {}
data = err.get("data") if isinstance(err.get("data"), dict) else {}
print(data.get("code") or err.get("code") or "")
PY
)"
  if [[ "$MCP_CODE" != "403" && "$code" != "insufficient_scope" ]]; then
    CHECK_REASON="缺 publish scope 的 Bearer 仍可执行 owner 管理（HTTP ${MCP_CODE} code=${code:-<无>}）"
    return 1
  fi
  # 管理动作必须未被部分执行：Issue 仍为未锁定。
  http_req GET "/api/issues/$I1_ID" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="复核 Issue HTTP ${LAST_CODE}"; return 1; }
  [[ "$(jget issue.locked)" == "false" ]] || { CHECK_REASON="缺 scope 的管理请求仍改变了 locked 状态"; return 1; }
  CHECK_NOTE="scope=read+feedback 被拒（insufficient_scope），状态未变"
  return 0
}

m09_initialize() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  mcp_post "$MCP_TOKEN" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"p2-e2e","version":"0.1"}}}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP initialize HTTP ${MCP_CODE}"; return 1; }
  jhas result || { CHECK_REASON="initialize 缺少 result"; return 1; }
  return 0
}

m09_tools_list() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  mcp_post "$MCP_TOKEN" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="tools/list HTTP ${MCP_CODE}"; return 1; }
  local names; names="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
tools = (d.get("result") or {}).get("tools") or []
print("\n".join(t.get("name", "") for t in tools if isinstance(t, dict)))
PY
)"
  local required=(yaji_list_issues yaji_get_issue yaji_list_issue_labels yaji_list_notifications yaji_mark_notification_read yaji_list_my_reports yaji_create_issue yaji_comment_issue yaji_update_issue yaji_submit_report yaji_manage_issue yaji_manage_issue_labels yaji_list_reports yaji_admin_decide_report yaji_admin_moderate_issue yaji_get_mirror_status)
  local missing=() t
  for t in "${required[@]}"; do grep -qx "$t" <<<"$names" || missing+=("$t"); done
  printf '%s\n' "$names" >"$TMP/mcp-tools.txt"
  if ! assert_no_legacy_mcp_tools "$TMP/mcp-tools.txt"; then CHECK_REASON="旧反馈工具仍在 tools/list：$(grep -E '^(yaji_get_feedback|yaji_dismiss_report|yaji_submit_feedback|yaji_list_my_feedback|yaji_list_feedback_todo|yaji_track_feedback|yaji_resolve_feedback)$' "$TMP/mcp-tools.txt" | tr '\n' ' ')"; return 1; fi
  if ((${#missing[@]} > 0)); then CHECK_REASON="P2 工具缺失：${missing[*]}"; return 1; fi
  CHECK_NOTE="16 个 P2 工具齐全，旧工具已删除"
  return 0
}

m09_create_work() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  mcp_tool "$MCP_TOKEN" yaji_create_work "{\"title\":\"P2 E2E Agent 作品 ${RUN_TITLE: -8}\",\"summary\":\"MCP 全流程\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_create_work 失败（MCP ${MCP_CODE}）"; return 1; }
  AGENT_WORK="$(mcp_obj id)"
  [[ -n "$AGENT_WORK" && "$AGENT_WORK" != "null" ]] || { CHECK_REASON="yaji_create_work 缺 object.id"; return 1; }
  return 0
}

m09_create_issue() {
  need "$AGENT_WORK" "Agent 作品未创建" || return 2
  mcp_tool "$MCP_TOKEN" yaji_create_issue "{\"workId\":\"$AGENT_WORK\",\"title\":\"Agent 创建的内部 Issue\",\"body\":\"MCP 全流程\",\"visibility\":\"internal\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_create_issue 失败"; return 1; }
  AGENT_ISSUE_ID="$(mcp_obj issue.id)"
  [[ -z "$AGENT_ISSUE_ID" || "$AGENT_ISSUE_ID" == "null" ]] && AGENT_ISSUE_ID="$(mcp_obj id)"
  AGENT_ISSUE_NUM="$(mcp_obj issue.number)"
  [[ -z "$AGENT_ISSUE_NUM" || "$AGENT_ISSUE_NUM" == "null" ]] && AGENT_ISSUE_NUM="$(mcp_obj number)"
  [[ -n "$AGENT_ISSUE_ID" && "$AGENT_ISSUE_ID" != "null" ]] || { CHECK_REASON="yaji_create_issue 缺 issue id"; return 1; }
  return 0
}

m09_comment() {
  need "$AGENT_ISSUE_ID" "Agent Issue 未创建" || return 2
  mcp_tool "$MCP_TOKEN" yaji_comment_issue "{\"issueId\":\"$AGENT_ISSUE_ID\",\"body\":\"Agent 评论\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_comment_issue 失败"; return 1; }
  return 0
}

m09_close() {
  need "$AGENT_ISSUE_ID" "Agent Issue 未创建" || return 2
  mcp_tool "$MCP_TOKEN" yaji_update_issue "{\"workId\":\"$AGENT_WORK\",\"number\":\"$AGENT_ISSUE_NUM\",\"state\":\"closed\",\"stateReason\":\"completed\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_update_issue 关闭失败"; return 1; }
  mcp_tool "$MCP_TOKEN" yaji_get_issue "{\"workId\":\"$AGENT_WORK\",\"number\":\"$AGENT_ISSUE_NUM\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_get_issue 失败"; return 1; }
  local state; state="$(mcp_obj issue.state)"; [[ -z "$state" || "$state" == "null" ]] && state="$(mcp_obj state)"
  [[ "$state" == "closed" ]] || { CHECK_REASON="MCP 关闭后状态=${state}"; return 1; }
  return 0
}

m09_report_and_notifications() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  need "$WORK_PUB" "公开作品未创建" || return 2
  mcp_tool "$MCP_TOKEN" yaji_submit_report "{\"workId\":\"$WORK_PUB\",\"category\":\"spam\",\"detail\":\"P2 e2e MCP 举报详情，至少十个字符。\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_submit_report 失败"; return 1; }
  local rid; rid="$(mcp_obj report.id)"; [[ -z "$rid" || "$rid" == "null" ]] && rid="$(mcp_obj id)"
  [[ -n "$rid" && "$rid" != "null" ]] || { CHECK_REASON="yaji_submit_report 缺 report id"; return 1; }
  mcp_tool "$MCP_TOKEN" yaji_list_my_reports '{"limit":100}'
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_list_my_reports 失败"; return 1; }
  local ok; ok="$(python3 - "$BODY" "$rid" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
sc = (d.get("result") or {}).get("structuredContent") or {}
obj = sc.get("object") or sc
items = obj.get("items") if isinstance(obj, dict) else None
if items is None and isinstance(sc, dict):
    items = sc.get("items")
print(1 if any((it.get("id") == sys.argv[2]) for it in (items or [])) else 0)
PY
)"
  [[ "$ok" == "1" ]] || { CHECK_REASON="yaji_list_my_reports 不含 MCP 举报"; return 1; }
  mcp_tool "$MCP_TOKEN" yaji_list_notifications '{"limit":100}'
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_list_notifications 失败"; return 1; }
  mcp_tool "$MCP_TOKEN" yaji_mark_notification_read '{"all":true}'
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_mark_notification_read 失败"; return 1; }
  return 0
}

m09_list_and_get() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  need "$WORK_PUB" "公开作品未创建" || return 2
  mcp_tool "$MCP_TOKEN" yaji_list_issues "{\"workId\":\"$WORK_PUB\",\"limit\":100}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_list_issues 失败"; return 1; }
  mcp_tool "$MCP_TOKEN" yaji_list_issue_labels "{\"workId\":\"$WORK_PUB\"}"
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="yaji_list_issue_labels 失败"; return 1; }
  # admin scope 工具必须用管理员 Bearer：普通用户 token 应 insufficient_scope（负控语义），
  # 管理员 token 应成功。这里同时验证两者，防止把 403 当成功或把 admin 工具当 read 工具。
  if [[ -z "$MCP_ADMIN_TOKEN" ]]; then
    local at; at="$(oauth_pkce_token admin || true)"
    if [[ -n "$at" && "$at" != "null" ]]; then MCP_ADMIN_TOKEN="$at"; fi
  fi
  mcp_tool "$MCP_TOKEN" yaji_get_mirror_status '{}'
  local user_code="$MCP_CODE"
  local user_err; user_err="$(python3 - "$BODY" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print(""); raise SystemExit
print(((d.get("error") or {}).get("data") or {}).get("code") or "")
PY
)"
  if [[ "$user_code" == "403" || "$user_err" == "insufficient_scope" ]]; then
    CHECK_NOTE="普通 token 调 admin 工具被拒（insufficient_scope，符合预期）"
  else
    CHECK_REASON="普通 token 调 yaji_get_mirror_status 未被 scope 拒绝（HTTP ${user_code}）"
    return 1
  fi
  need "$MCP_ADMIN_TOKEN" "管理员 MCP token 获取失败" || return 2
  mcp_tool "$MCP_ADMIN_TOKEN" yaji_get_mirror_status '{}'
  mcp_success 2>>"$RUN_LOG" || { CHECK_REASON="管理员 yaji_get_mirror_status 失败"; return 1; }
  return 0
}

m09_next_steps() {
  need "$MCP_TOKEN" "MCP token 未就绪" || return 2
  mcp_tool "$MCP_TOKEN" yaji_get_issue '{"workId":"wk_p2_e2e_missing","number":999999}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP tools/call HTTP ${MCP_CODE}"; return 1; }
  local ok; ok="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
res = d.get("result") or {}
if not res.get("isError"):
    raise SystemExit(1)
sc = res.get("structuredContent") or {}
steps = sc.get("nextSteps") or sc.get("object", {}).get("nextSteps") or []
if not isinstance(steps, list) or not steps:
    raise SystemExit(2)
print(len(steps))
PY
)"; local rc=$?
  if [[ "$rc" -ne 0 ]]; then CHECK_REASON="错误结果缺 nextSteps（rc=${rc}）"; return 1; fi
  # 旧工具必须不存在：调用应失败且不是成功对象。
  mcp_tool "$MCP_TOKEN" yaji_get_feedback '{"id":"x"}'
  local old_ok; old_ok="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
res = d.get("result") or {}
print(1 if (d.get("error") or res.get("isError")) else 0)
PY
)"
  [[ "$old_ok" == "1" ]] || { CHECK_REASON="旧工具 yaji_get_feedback 仍可调用"; return 1; }
  CHECK_NOTE="nextSteps=${ok}"
  return 0
}

# ---------------------------------------------------------------------------
# M10 破坏性计数 / Web 语义
# ---------------------------------------------------------------------------

m10_me_stats() {
  http_req GET /api/me "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="/api/me HTTP ${LAST_CODE}"; return 1; }
  assert_me_stats "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="/api/me stats 缺 issuesSubmitted/reportsSubmitted 或仍含 feedbackSubmitted"; return 1; }
  CHECK_NOTE="issuesSubmitted=$(jget stats.issuesSubmitted) reportsSubmitted=$(jget stats.reportsSubmitted)"
  return 0
}

m10_admin_overview() {
  http_req GET /api/admin/overview "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="admin overview HTTP ${LAST_CODE}"; return 1; }
  assert_admin_overview "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="admin overview 字段/旧 quality 计数不符"; return 1; }
  return 0
}

m10_pagination() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues?limit=1" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="limit=1 HTTP ${LAST_CODE}"; return 1; }
  local n; n="$(jlen items)"
  [[ "$n" -le 1 ]] || { CHECK_REASON="limit=1 返回 ${n} 条"; return 1; }
  http_req GET "/api/works/$WORK_PUB/issues?limit=1&cursor=not-a-valid-cursor" "" anon
  [[ "$LAST_CODE" == "400" ]] || { CHECK_REASON="非法游标期望 400，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "invalid_cursor" ]] || { CHECK_REASON="错误码不是 invalid_cursor"; return 1; }
  return 0
}

m10_issue_view_public() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues?limit=100" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="列表 HTTP ${LAST_CODE}"; return 1; }
  local first; first="$(python3 - "$BODY" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
print(items[0].get("id", "") if items else "")
PY
)"
  [[ -n "$first" ]] || { skip_check "m10_issue_view_public" "无公开 Issue 可校验" "空列表"; return 0; }
  assert_issue_view_shape "$BODY" items.0 2>>"$RUN_LOG" || { CHECK_REASON="列表 IssueView 字段/能力位缺失"; return 1; }
  assert_no_private_keys "$BODY" 2>>"$RUN_LOG" || { CHECK_REASON="公开 Issue 列表泄漏私有字段"; return 1; }
  return 0
}

m10_private_cache_headers() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB/issues" "" user
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="登录列表 HTTP ${LAST_CODE}"; return 1; }
  local cc vary
  cc="$(hdr Cache-Control)"; vary="$(hdr Vary)"
  assert_cache_private "$cc" "$vary" || { CHECK_REASON="登录 Issue 列表未 private/no-store + Vary：Cache-Control=${cc} Vary=${vary}"; return 1; }
  return 0
}

m10_unknown_field() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req POST "/api/works/$WORK_PUB/issues" '{"title":"严格 JSON 检查","body":"x","bogusField":1}' user
  [[ "$LAST_CODE" == "400" ]] || { CHECK_REASON="未知字段期望 400，实际 ${LAST_CODE}"; return 1; }
  [[ "$(jget error.code 2>/dev/null || true)" == "unknown_field" ]] || { CHECK_REASON="错误码不是 unknown_field"; return 1; }
  return 0
}

m10_admin_mirror() {
  http_req GET /api/admin/mirror "" admin
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="/api/admin/mirror HTTP ${LAST_CODE}"; return 1; }
  python3 - "$BODY" <<'PY' || { CHECK_REASON="admin mirror 响应不符（configured 字段/凭据泄漏）"; return 1; }
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
body = d.get("mirror") if isinstance(d.get("mirror"), dict) else d
if "configured" not in body:
    raise SystemExit(1)
if body.get("configured") is True:
    for k in ("healthy", "staleItems", "lastSyncAt", "lastError"):
        if k not in body:
            raise SystemExit(1)
raw = json.dumps(d).lower()
if "token" in raw or "authorization" in raw:
    raise SystemExit(2)
PY
  local cc; cc="$(hdr Cache-Control)"
  [[ "$cc" == *"no-store"* ]] || { CHECK_REASON="admin mirror 非 no-store：${cc}"; return 1; }
  return 0
}

m10_work_card_fields() {
  need "$WORK_PUB" "公开作品未创建" || return 2
  http_req GET "/api/works/$WORK_PUB" "" anon
  [[ "$LAST_CODE" == "200" ]] || { CHECK_REASON="作品详情 HTTP ${LAST_CODE}"; return 1; }
  # lead 裁决（2026-12-01）：WorkCard 以嵌套 issues{enabled,visibility,openCount} 为准
  # （api-contract 顶层 issuesEnabled/issuesVisibility 将同步为嵌套）。
  local w v oc
  w="$(jget work.issues.enabled 2>/dev/null || jget issues.enabled 2>/dev/null || true)"
  v="$(jget work.issues.visibility 2>/dev/null || jget issues.visibility 2>/dev/null || true)"
  oc="$(jget work.issues.openCount 2>/dev/null || jget issues.openCount 2>/dev/null || true)"
  [[ "$w" == "true" ]] || { CHECK_REASON="WorkCard 缺 issues.enabled（实际 ${w:-<缺>}）"; return 1; }
  [[ "$v" == "public" ]] || { CHECK_REASON="WorkCard issues.visibility=${v}（期望 public）"; return 1; }
  [[ "$oc" != "" && "$oc" != "null" ]] || { CHECK_REASON="WorkCard 缺 issues.openCount"; return 1; }
  CHECK_NOTE="issues.enabled=true visibility=${v} openCount=${oc}"
  return 0
}

# ---------------------------------------------------------------------------
# self-check / self-verify
# ---------------------------------------------------------------------------

LIVE_CHECK_IDS=(
  S01_instance S02_login_owner S03_login_other S04_login_admin
  S05_public_work S06_public_work2 S07_private_work
  M01.1 M01.2 M01.3 M01.4 M01.5 M01.6 M01.7 M01.8
  M02.1 M02.2 M02.3 M02.4 M02.5 M02.6
  M03.1 M03.2 M03.3 M03.4 M03.5 M03.6 M03.7 M03.8 M03.9 M03.10 M03.11
  M04.0 M04.1 M04.2 M04.3 M04.4 M04.5 M04.6 M04.7 M04.8 M04.9 M04.10 M04.11 M04.13 M04.15 M04.16 M04.17
  M05.1 M05.2 M05.3 M05.4 M05.5 M05.6 M05.7 M05.9 M05.10 M05.11
  M06.1 M06.2 M06.3 M06.4 M06.5 M06.6 M06.7 M06.8 M06.9 M06.10 M06.13
  M07.1 M07.2 M07.3 M07.4
  M08.1 M08.2 M08.3 M08.4 M08.5 M08.6 M08.7 M08.8
  M09.1 M09.2 M09.3 M09.11 M09.4 M09.5 M09.6 M09.7 M09.8 M09.9 M09.10
  M10.1 M10.2 M10.3 M10.4 M10.5 M10.6 M10.7 M10.8
)

self_check() {
  section "自检（不联网）"
  local self_rc=0 other
  if bash -n "$0"; then pass_check "self_bash_n" "本脚本 bash -n"; else fail_check "self_bash_n" "本脚本语法错误"; self_rc=1; fi
  for other in p2-mirror-e2e.sh p2-migration-drill.sh p2-negative-controls.sh; do
    if [[ -f "$ROOT/scripts/$other" ]]; then
      if bash -n "$ROOT/scripts/$other"; then pass_check "self_bash_n_${other}" "$other 语法检查"; else fail_check "self_bash_n_${other}" "$other 语法检查失败"; self_rc=1; fi
    else
      skip_check "self_bash_n_${other}" "$other 不存在（同批 QA 脚本）"
    fi
  done
  if command -v shellcheck >/dev/null 2>&1; then
    if shellcheck -S error "$0"; then pass_check "self_shellcheck" "shellcheck -S error"; else fail_check "self_shellcheck" "shellcheck 报错"; self_rc=1; fi
  else
    skip_check "self_shellcheck" "shellcheck 未安装（不阻断）"
  fi
  command -v curl >/dev/null 2>&1 && pass_check "self_curl" "curl 可用" || { fail_check "self_curl" "缺少 curl"; self_rc=1; }
  command -v python3 >/dev/null 2>&1 && pass_check "self_python3" "python3 可用" || { fail_check "self_python3" "缺少 python3"; self_rc=1; }
  if [[ -f "$FIXTURE_HTML" ]]; then pass_check "self_fixture" "单文件夹具存在"; else skip_check "self_fixture" "缺少 ${FIXTURE_HTML}（可先 bash scripts/p1-fixtures.sh）"; fi
  local missing=()
  local id
  for id in "${LIVE_CHECK_IDS[@]}"; do
    grep -q "run_check ${id} " "$0" || missing+=("$id")
  done
  if ((${#missing[@]} > 0)); then
    fail_check "self_inventory_declared" "声明的检查 ID 未在脚本中实现：${missing[*]}"; self_rc=1
  else
    pass_check "self_inventory_declared" "声明检查 ${#LIVE_CHECK_IDS[@]} 项均有实现"
  fi
  if [[ -z "$BASE_URL" ]]; then
    say "提示：live 需显式 YAJI_E2E_BASE_URL/YAJI_E2E_EXPECT_INSTANCE_ID/YAJI_E2E_ALLOWED_ORIGINS（默认拒绝开发实例）"
  fi
  return "$self_rc"
}

self_verify() {
  section "负控自检（证明隐私/越权/旧路由/假 PASS 会被判失败）"
  local cases=0 ok=0
  # 1) 隐私：通知/举报视图含 reporter/internalReason → 必须失败。
  printf '%s\n' '{"items":[{"id":"n1","type":"issue_opened","payload":{"workId":"wk_1","title":"t"}}]}' >"$TMP/good-notif.json"
  printf '%s\n' '{"items":[{"id":"n1","type":"issue_opened","payload":{"reporterId":"usr_x"}}]}' >"$TMP/bad-notif.json"
  cases=$((cases + 1))
  if assert_no_private_keys "$TMP/good-notif.json" && ! assert_no_private_keys "$TMP/bad-notif.json"; then
    pass_check "sv_detects_reporter_leak" "检出通知 payload 泄漏举报人"; ok=$((ok + 1))
  else
    fail_check "sv_detects_reporter_leak" "隐私断言无法区分对错"
  fi
  printf '%s\n' '{"items":[{"id":"r1","status":"open"}]}' >"$TMP/good-report.json"
  printf '%s\n' '{"items":[{"id":"r1","internalReason":"内部"}]}' >"$TMP/bad-report.json"
  cases=$((cases + 1))
  if assert_no_private_keys "$TMP/good-report.json" && ! assert_no_private_keys "$TMP/bad-report.json"; then
    pass_check "sv_detects_internal_reason_leak" "检出提交者视图泄漏 internalReason"; ok=$((ok + 1))
  else
    fail_check "sv_detects_internal_reason_leak" "internalReason 断言无法区分"
  fi
  # 2) /api/me 仍含 feedbackSubmitted → 必须失败。
  printf '%s\n' '{"stats":{"issuesSubmitted":1,"reportsSubmitted":1}}' >"$TMP/good-me.json"
  printf '%s\n' '{"stats":{"feedbackSubmitted":1,"issuesSubmitted":1}}' >"$TMP/bad-me.json"
  cases=$((cases + 1))
  if assert_me_stats "$TMP/good-me.json" && ! assert_me_stats "$TMP/bad-me.json"; then
    pass_check "sv_detects_legacy_me_field" "检出 /api/me 仍含 feedbackSubmitted"; ok=$((ok + 1))
  else
    fail_check "sv_detects_legacy_me_field" "/api/me 断言无法区分"
  fi
  # 3) admin overview 仍含 quality 计数 → 必须失败。
  printf '%s\n' '{"openReports":0,"openIssues":0,"unreadNotifications":0,"openAppeals":0,"quarantinedVersions":0,"failedJobs":0,"activeMembers":1}' >"$TMP/good-overview.json"
  printf '%s\n' '{"openReports":0,"openIssues":0,"unreadNotifications":0,"openAppeals":0,"quarantinedVersions":0,"failedJobs":0,"activeMembers":1,"qualityOpen":3}' >"$TMP/bad-overview.json"
  cases=$((cases + 1))
  if assert_admin_overview "$TMP/good-overview.json" && ! assert_admin_overview "$TMP/bad-overview.json"; then
    pass_check "sv_detects_quality_count" "检出 admin overview 遗留 quality 计数"; ok=$((ok + 1))
  else
    fail_check "sv_detects_quality_count" "overview 断言无法区分"
  fi
  # 4) 旧 feedback 路由仍 200 → 必须失败。
  cases=$((cases + 1))
  if assert_no_legacy_feedback_routes 404 404 404 404 && ! assert_no_legacy_feedback_routes 200 404 404 404; then
    pass_check "sv_detects_legacy_routes" "检出旧 feedback 路由仍存在"; ok=$((ok + 1))
  else
    fail_check "sv_detects_legacy_routes" "旧路由断言无法区分"
  fi
  # 5) 管理员越权（关闭 Issue 返回 200）→ 必须失败。
  cases=$((cases + 1))
  if assert_admin_denied 403 && assert_admin_denied 404 && ! assert_admin_denied 200; then
    pass_check "sv_detects_admin_override" "检出管理员替作者决策（200 未被判越权）"; ok=$((ok + 1))
  else
    fail_check "sv_detects_admin_override" "管理员越权断言无法区分"
  fi
  # 6) 严格计数：SKIP 不得算 PASS；FAIL 必须非零。
  cases=$((cases + 1))
  if strict_verdict 1 5 0 0 0 0 0 0 && ! strict_verdict 1 4 0 1 0 0 0 0 && ! strict_verdict 1 4 1 0 0 0 0 0 && ! strict_verdict 1 5 0 0 0 1 0 0; then
    pass_check "sv_detects_fake_pass" "检出 SKIP/FAIL/证据失败被当成 PASS"; ok=$((ok + 1))
  else
    fail_check "sv_detects_fake_pass" "严格计数断言无法区分"
  fi
  # 7) 检查清单漏项 → 必须失败。
  cases=$((cases + 1))
  printf 'M01.1\nM01.2\n' >"$TMP/checks-ok.txt"
  printf 'M01.1\n' >"$TMP/checks-bad.txt"
  if assert_inventory_complete "$TMP/checks-ok.txt" M01.1 M01.2 && ! assert_inventory_complete "$TMP/checks-bad.txt" M01.1 M01.2; then
    pass_check "sv_detects_missing_check" "检出检查清单漏项（未执行项不算 PASS）"; ok=$((ok + 1))
  else
    fail_check "sv_detects_missing_check" "清单断言无法区分"
  fi
  # 8) 缓存头：公开 Issue 被误标 no-store 或私有 Issue 被误标 public → 必须失败。
  cases=$((cases + 1))
  if assert_cache_public30 "public, max-age=30, must-revalidate" && ! assert_cache_public30 "private, no-store" && assert_cache_private "private, no-store" "Cookie, Authorization" && ! assert_cache_private "public, max-age=30" ""; then
    pass_check "sv_detects_cache_header_mixup" "检出缓存头混淆（公开/私有/Vary）"; ok=$((ok + 1))
  else
    fail_check "sv_detects_cache_header_mixup" "缓存头断言无法区分"
  fi
  # 9) IssueView 字段缺失 → 必须失败。
  cases=$((cases + 1))
  printf '%s\n' '{"issue":{"id":"i","workId":"w","number":1,"title":"t","body":"","author":{"id":"u"},"state":"open","stateReason":null,"visibility":"public","locked":false,"versionContextId":null,"fixedVersionId":null,"labels":[],"assignees":[],"commentCount":0,"hidden":false,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","editedAt":null,"closedAt":null,"closedBy":null,"capabilities":{"canEdit":false,"canComment":true,"canClose":false,"canReopen":false,"canLock":false,"canManage":false,"canDelete":false,"canSetVisibility":false}}}' >"$TMP/good-issue.json"
  printf '%s\n' '{"issue":{"id":"i","number":1}}' >"$TMP/bad-issue.json"
  if assert_issue_view_shape "$TMP/good-issue.json" issue 2>/dev/null && ! assert_issue_view_shape "$TMP/bad-issue.json" issue 2>/dev/null; then
    pass_check "sv_detects_issue_shape" "检出 IssueView 字段缺失"; ok=$((ok + 1))
  else
    fail_check "sv_detects_issue_shape" "IssueView 断言无法区分"
  fi
  # 11) 旧 MCP 工具仍出现在 tools/list → 必须失败。
  cases=$((cases + 1))
  printf 'yaji_list_issues\nyaji_create_issue\n' >"$TMP/tools-good.txt"
  printf 'yaji_list_issues\nyaji_get_feedback\n' >"$TMP/tools-bad.txt"
  if assert_no_legacy_mcp_tools "$TMP/tools-good.txt" && ! assert_no_legacy_mcp_tools "$TMP/tools-bad.txt"; then
    pass_check "sv_detects_legacy_tools" "检出旧 MCP 工具仍在 tools/list"; ok=$((ok + 1))
  else
    fail_check "sv_detects_legacy_tools" "旧 MCP 工具断言无法区分"
  fi
  say ""
  say "负控自检：注入 ${cases} 类错误，检出 ${ok} 类；PASS=${PASS} FAIL=${FAIL}"
  [[ "$FAIL" -eq 0 ]] || return 1
  return 0
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------

{
  echo "script=$SCRIPT_NAME"
  echo "runId=${RUN_LABEL}"
  echo "tag=$TAG"
  echo "mode=$MODE"
  echo "strict=$STRICT"
  echo "startedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "gitBranch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "baseUrl=${BASE_URL:-<未设置>}"
  echo "expectInstanceId=${EXPECT_INSTANCE_ID:-<未设置>}"
  echo "evidenceDir=$OUT"
  echo "user=${E2E_USER} other=${E2E_OTHER} admin=${E2E_ADMIN}"
  echo "curl=$(command -v curl || echo none)"
  echo "python=$(command -v python3 || echo none)"
} >"$META"

say "雅集 P2 e2e（mode=${MODE} strict=${STRICT}）"
say "证据目录：$OUT"

case "$MODE" in
  self-check)
    self_check
    say ""
    say "自检完成：PASS=${PASS} FAIL=${FAIL} SKIP=${SKIP}"
    [[ "$FAIL" -eq 0 ]] || exit 1
    exit 0
    ;;
  self-verify)
    self_verify || exit 1
    say "负控自检通过：错误实现会被判失败。"
    exit 0
    ;;
esac

if [[ "$ISOLATED" == "1" ]]; then
  start_isolated_stack || exit $?
fi
preflight_target || exit 2
if ! verify_instance; then
  rc=$?
  [[ "$rc" == "3" ]] && exit 3
  exit 1
fi

section "Setup：登录与夹具"
run_check S01_instance "实例可达 + 实例 ID 匹配" setup_instance
run_check S02_login_owner "所有者登录（${E2E_USER}）" setup_login_user
run_check S03_login_other "参与者登录（${E2E_OTHER}）" setup_login_other
run_check S04_login_admin "管理员登录（${E2E_ADMIN}）" setup_login_admin
if [[ "$FAIL" -gt 0 ]]; then
  say "Setup 登录失败：后续场景无法执行（不伪造 PASS）。"
  exit 1
fi
run_check S05_public_work "创建公开作品（上传→版本→发布→公开+公开 Issues）" setup_public_work
run_check S06_public_work2 "创建公开作品2（归档/下架/隔离）" setup_public_work2
run_check S07_private_work "创建私有作品" setup_private_work
if [[ "$FAIL" -gt 0 ]]; then
  say "Setup 作品创建失败：后续场景无法执行（不伪造 PASS）。"
  exit 1
fi

section "M01 公开 Issue：匿名读/登录写/401"
run_check M01.1 "所有者创建公开 Issue（201、编号从 1）" m01_create_public_issue
run_check M01.2 "匿名列表可见 + public 30s 缓存" m01_anon_list
run_check M01.3 "匿名详情 {issue,comments,timeline} + 缓存" m01_anon_detail
run_check M01.4 "匿名创建 401 unauthorized" m01_anon_create_401
run_check M01.5 "按 issueId 读取（匿名）" m01_get_by_id
run_check M01.6 "列表 state 筛选" m01_list_filter
run_check M01.7 "匿名 WorkCard issues.openCount ≥1" m01_work_open_count
run_check M01.8 "隐藏后同键重放返回 404 且不泄漏正文" m01_replay_hidden_issue

section "M02 评论：登录评论/编辑/越权/软删"
run_check M02.1 "其他用户登录评论 201" m02_comment_login
run_check M02.2 "匿名评论 401" m02_comment_anon_401
run_check M02.3 "详情 commentCount/comments 更新" m02_detail_comment_count
run_check M02.4 "作者编辑自己的评论 + editedAt" m02_edit_own_comment
run_check M02.5 "越权编辑他人评论被拒" m02_edit_others_comment_rejected
run_check M02.6 "所有者软删他人评论" m02_owner_delete_comment

section "M03 内部 Issue / 私有作品 / 转私"
run_check M03.1 "创建内部 Issue" m03_create_internal_issue
run_check M03.10 "内部 Issue 不泄漏到匿名 openCount" m03_internal_not_in_open_count
run_check M03.11 "匿名列表 cursor 不泄漏内部 Issue ID" m03_cursor_no_internal_id
run_check M03.2 "匿名读内部 Issue 404" m03_anon_internal_404
run_check M03.3 "非参与者 404" m03_nonparticipant_404
run_check M03.4 "指派后参与者可读" m03_participant_readable
run_check M03.5 "参与者可评论" m03_participant_comment
run_check M03.6 "内部 Issue 不入匿名列表" m03_internal_absent_anon_list
run_check M03.7 "私有作品不能建 public Issue（400）" m03_private_public_issue_rejected
run_check M03.8 "私有作品匿名列表 404" m03_private_anon_list_404
run_check M03.9 "转私后旧 Issue URL 失效 + issuesVisibility 强制 internal" m03_privatize_old_url_404

section "M04 所有者生命周期：编辑/关闭/重开/锁定/标签/指派/软删/时间线"
run_check M04.0 "创建生命周期 Issue（作者=其他用户）" m04_create_lifecycle_issue
run_check M04.1 "作者编辑标题/正文 + editedAt" m04_author_edit
run_check M04.2 "关闭缺 reason 400" m04_close_requires_reason
run_check M04.3 "关闭 completed + closedAt" m04_close_with_reason
run_check M04.4 "重开清空 reason" m04_reopen
run_check M04.5 "锁定后普通用户评论 409 issue_locked" m04_lock_and_block
run_check M04.6 "锁定后所有者可评论" m04_owner_comment_locked
run_check M04.7 "解锁后恢复评论" m04_unlock
run_check M04.8 "默认标签懒初始化" m04_labels_lazy_init
run_check M04.9 "创建标签并挂载" m04_label_attach
run_check M04.10 "编辑/删除标签并解除挂载" m04_label_edit_delete
run_check M04.11 "多人指派 + 重复幂等" m04_assignees
run_check M04.13 "时间线事件完整" m04_timeline
run_check M04.15 "fixedVersionId：不存在 404 version_not_found、合格版本回填" m04_invalid_fixed_version
run_check M04.16 "所有者软删 Issue（204→404/列表消失）" m04_soft_delete
run_check M04.17 "HTTP owner 管理 scope 边界（feedback-only 403 无副作用；publish 成功）" m04_owner_manage_scope_http

section "M05 管理员治理边界"
run_check M05.1 "隐藏公开 Issue（匿名/参与者 404，owner/admin 可见）" m05_admin_hide
run_check M05.2 "解除隐藏恢复公开" m05_admin_unhide
run_check M05.3 "管理员删除违规评论" m05_admin_delete_comment
run_check M05.4 "管理员不能关闭/重开 Issue" m05_admin_cannot_close
run_check M05.5 "管理员不能加标签" m05_admin_cannot_label
run_check M05.6 "管理员不能改 Issue 可见性" m05_admin_cannot_visibility
run_check M05.7 "管理员不能治理私有作品 Issue（404）" m05_admin_private_issue_404
run_check M05.9 "管理员不能治理 effective-internal Issue（404 且未隐藏）" m05_admin_internal_issue_404
run_check M05.10 "work issues_visibility=internal 时管理员治理 404" m05_admin_moderate_work_internal_404
run_check M05.11 "role=admin+仅 yaji:read 读 hidden Issue 404（无 hiddenReason）" m05_admin_read_hidden_requires_admin_scope

section "M06 举报（私密治理）与旧 feedback 路由"
run_check M06.1 "举报 detail 过短 400" m06_report_validation
run_check M06.2 "提交举报 201（不泄漏 reporter/internalReason）" m06_submit_report
run_check M06.3 "提交者只看自己 + 不含 internalReason + no-store" m06_my_reports_privacy
run_check M06.4 "他人看不到我的举报" m06_other_user_cannot_see
run_check M06.5 "管理员队列含 reporter/internalReason + no-store" m06_admin_queue
run_check M06.6 "处置 reviewing（提交者可见状态/结论）" m06_decide_reviewing
run_check M06.7 "处置 resolved 不自动下架/关闭 + 提交者见结论" m06_decide_resolved_no_auto_takedown
run_check M06.8 "终态再处置 409 report_not_open" m06_terminal_409
run_check M06.9 "私有作品举报 404" m06_private_report_404
run_check M06.10 "旧 feedback 路由 404/405（含 /api/admin/quality）" m06_legacy_feedback_routes
run_check M06.13 "private 作品举报 decide 404 且不误处置" m06_admin_decide_private_work_report

section "M08 归档/下架/隔离/申诉（在通知断言前制造事件）"
run_check M08.1 "归档作品" m08_archive
run_check M08.2 "归档后新建/评论/管理 409 work_archived" m08_archived_writes_blocked
run_check M08.3 "解档恢复可写" m08_unarchive
run_check M08.4 "管理员下架：公开面 410/404，owner 可读" m08_takedown_restore
run_check M08.5 "下架后写操作全部拒绝" m08_takedown_writes_blocked
run_check M08.6 "管理员恢复下架" m08_restore
run_check M08.7 "版本隔离/恢复（quarantined）" m08_quarantine_restore
run_check M08.8 "下架→申诉→管理员通过→恢复" m08_appeal

section "M07 通知：issue 事件 + 治理事件 + 未读/已读 + 无举报人身份"
run_check M07.1 "issue_commented/assigned/closed 通知（其他用户）" m07_issue_notifications
run_check M07.2 "issue_opened/takedown/restored/quarantined/appeal_decided（所有者）" m07_owner_event_notifications
run_check M07.3 "标记已读/全部已读 + unreadOnly 过滤" m07_mark_read
run_check M07.4 "不能标记他人通知" m07_cannot_mark_others

section "M09 Agent-only MCP 全流程"
run_check M09.1 "OAuth PKCE 获取用户 Bearer" m09_oauth
run_check M09.2 "MCP initialize" m09_initialize
run_check M09.3 "tools/list：16 个 P2 工具、旧工具删除" m09_tools_list
run_check M09.11 "owner 管理需 yaji:publish scope（缺 scope 403 且无副作用）" m09_owner_manage_requires_publish_scope
run_check M09.4 "MCP 创建工作" m09_create_work
run_check M09.5 "MCP 创建内部 Issue" m09_create_issue
run_check M09.6 "MCP 评论 Issue" m09_comment
run_check M09.7 "MCP 关闭并查询 Issue" m09_close
run_check M09.8 "MCP 举报 + 我的举报 + 通知已读" m09_report_and_notifications
run_check M09.9 "MCP 列表/标签/镜像状态" m09_list_and_get
run_check M09.10 "失败返回 nextSteps + 旧工具不可用" m09_next_steps

section "M10 破坏性计数 / Web 语义"
run_check M10.1 "/api/me stats：issuesSubmitted/reportsSubmitted、无 feedbackSubmitted" m10_me_stats
run_check M10.2 "admin overview 新计数、无 quality" m10_admin_overview
run_check M10.3 "分页 limit + 非法游标 400 invalid_cursor" m10_pagination
run_check M10.4 "公开 IssueView 字段完整且无私有字段" m10_issue_view_public
run_check M10.5 "登录 Issue 列表 private/no-store + Vary" m10_private_cache_headers
run_check M10.6 "严格 JSON 未知字段 400 unknown_field" m10_unknown_field
run_check M10.7 "admin mirror 端点（configured 字段/无凭据/no-store）" m10_admin_mirror
run_check M10.8 "WorkCard issuesEnabled/issuesVisibility" m10_work_card_fields

section "检查清单完整性"
CHECK_REASON=""
if assert_inventory_complete "$CHECKS" "${LIVE_CHECK_IDS[@]}"; then
  pass_check "inventory_complete" "声明的 ${#LIVE_CHECK_IDS[@]} 项检查全部执行"
else
  fail_check "inventory_complete" "声明检查未执行" "$CHECK_REASON"
fi

section "证据与清理"
action_count="$(find "$OUT/actions" -name '*.meta' 2>/dev/null | wc -l | tr -d ' ')"
if [[ "$action_count" -ge "$SCENARIO_TOTAL" ]]; then
  pass_check "evidence_complete" "动作证据 ${action_count} 条 ≥ 场景检查 ${SCENARIO_TOTAL} 项"
else
  fail_check "evidence_complete" "证据缺失" "${action_count} < ${SCENARIO_TOTAL}"
  EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
fi

section "汇总"
say "PASS=${PASS} FAIL=${FAIL} SKIP=${SKIP}（检查 ${CHECK_TOTAL} 项）"
if [[ "$FAIL" -gt 0 ]]; then
  say "失败项：${FAIL_IDS[*]}"
fi
if [[ "$SKIP" -gt 0 ]]; then
  say "SKIP 项（不算 PASS）：${SKIPPED_IDS[*]}"
fi
if [[ "$EVIDENCE_FAIL" -gt 0 ]]; then
  say "证据写入失败 ${EVIDENCE_FAIL} 次"
fi
if [[ "$CLEANUP_FAIL" -gt 0 ]]; then
  say "清理失败 ${CLEANUP_FAIL} 次（严格模式失败）"
fi
if strict_verdict "$STRICT" "$PASS" "$FAIL" "$SKIP" "$BLOCKED" "$EVIDENCE_FAIL" "$CLEANUP_FAIL" 0; then
  say "严格 e2e 通过：10 类场景全部真实断言通过（SKIP=0）。"
  exit 0
fi
if [[ "$STRICT" != "1" && "$FAIL" -eq 0 ]]; then
  say "开发模式：存在 SKIP 但 FAIL=0；SKIP 不计为 PASS，最终验收必须 YAJI_E2E_STRICT=1。"
  exit 0
fi
say "严格 e2e 未通过。"
exit 1
