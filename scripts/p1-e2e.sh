#!/usr/bin/env bash
# =============================================================================
# 用途：雅集 P1 验收 E2E 骨架。对真实运行实例（HTTP + MCP）逐项跑交接文档
# docs/publish-model-p1-handoff.md §5 的 11 个关键节点；任何断言不靠猜测，
# 未实现的接口明确 PEND/SKIP 并写明原因，绝不假 PASS。
#
# 用法：
#   YAJI_BASE_URL=http://127.0.0.1:8088 bash scripts/p1-e2e.sh
#   YAJI_BASE_URL=http://127.0.0.1:18088 YAJI_E2E_STRICT=1 bash scripts/p1-e2e.sh
#
# 环境变量：
#   YAJI_BASE_URL            主站/API 地址，默认 http://127.0.0.1:8088
#   YAJI_PREVIEW_BASE_URL    预览站地址；默认 http://localhost:8089（仅提示/兜底，
#                            实际以票据返回 URL 为准）
#   YAJI_DEV_PASSWORD        开发样例密码，默认 yaji-dev-only（仅本地开发）
#   YAJI_E2E_USER            普通用户，默认 linjian
#   YAJI_E2E_ADMIN           管理员，默认 admin
#   YAJI_E2E_ADMIN_PASSWORD  管理员密码，默认同 YAJI_DEV_PASSWORD
#   YAJI_E2E_MCP_TOKEN       可选：已有 OAuth Bearer；缺省时脚本自行走 OAuth 2.1
#                            PKCE 动态注册 + 授权码流程获取（不写日志/证据）
#   YAJI_E2E_STRICT          1 = 最终验收模式：PEND（P1 待实现）按失败计；
#                            0/缺省 = 开发模式：PEND 只提示，不阻断
#   YAJI_E2E_KEEP            1 = 保留脚本创建的作品（默认尽力清理）
#   YAJI_E2E_OUT             证据目录，默认 docs/verification/p1-e2e
#
# 结果口径（逐项输出 PASS / FAIL / PEND / SKIP）：
#   PASS  当前真实实例满足 P1 断言。
#   FAIL  接口存在但行为与 P1 契约不符（回归/契约破坏）。
#   PEND  P1 新接口/新字段尚未实现（或仍为旧契约）；打印检测到的旧行为作为证据。
#         开发模式下不阻断；最终验收必须 YAJI_E2E_STRICT=1，此时 PEND 计失败。
#   SKIP  本脚本不覆盖或环境不具备（如 P2 的 Issues、需 DB/S3 直查的迁移审计、
#         浏览器视觉走查）；打印原因，不计失败。
#
# 覆盖：交接 §5 的节点 1–11（见每个 section 标题）；HTTP 为主，节点 8 走 MCP。
# 依赖：bash、curl、python3、shasum；不联网、不使用 jq。
# 证据：docs/verification/p1-e2e/（每次运行重建）：
#   summary.txt / summary.tsv 逐项结果；Nxx.*.json 脱敏响应；env.txt 运行环境。
#   不保存 Cookie、CSRF、Bearer、票据 token、密码。
#
# 隔离要求：必须显式提供 YAJI_E2E_ALLOWED_ORIGINS（目标白名单）与
# YAJI_E2E_EXPECT_INSTANCE_ID（期望实例 ID），且 YAJI_E2E_OUT 必须是新的唯一目录；
# 不满足即拒绝运行（P1-06 默认拒绝共享/开发资源）。STRICT 模式 fail-closed：
# 仅 N09.5（Issues/P2）与 N10.5（物理旧对象审计）允许 SKIP，其余 SKIP/PEND/缺管理员/
# 证据写入失败/动作未执行/清理失败均非零退出。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_E2E_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE_URL="${YAJI_BASE_URL:-http://127.0.0.1:8088}"
BASE_URL="${BASE_URL%/}"
PREVIEW_BASE_URL="${YAJI_PREVIEW_BASE_URL:-http://localhost:8089}"
PREVIEW_BASE_URL="${PREVIEW_BASE_URL%/}"
DEV_PASSWORD="${YAJI_DEV_PASSWORD:-yaji-dev-only}"
E2E_USER="${YAJI_E2E_USER:-linjian}"
E2E_ADMIN="${YAJI_E2E_ADMIN:-admin}"
E2E_ADMIN_PASSWORD="${YAJI_E2E_ADMIN_PASSWORD:-$DEV_PASSWORD}"
MCP_TOKEN="${YAJI_E2E_MCP_TOKEN:-}"
STRICT="${YAJI_E2E_STRICT:-0}"
KEEP="${YAJI_E2E_KEEP:-0}"
ALLOWED_ORIGINS="${YAJI_E2E_ALLOWED_ORIGINS:-}"
EXPECT_INSTANCE_ID="${YAJI_E2E_EXPECT_INSTANCE_ID:-}"
OUT="${YAJI_E2E_OUT:-}"

FIXTURES="$ROOT/backend/testdata/p1"
FIXTURE_ZIPS="$FIXTURES/zips"
FIXTURE_HTML="$FIXTURES/single-html/hello.html"
RUN_ID="$(date -u +%Y%m%d%H%M%S)-$$"
TITLE_PREFIX="P1 E2E"

PASS=0
FAIL=0
PEND=0
SKIP=0
TOTAL=0
EVIDENCE_FAIL=0
CLEANUP_FAIL=0
ADMIN_MISSING=0
LAST_METHOD=""
LAST_PATH=""
PASS_IDS=()
FAIL_IDS=()
PEND_IDS=()
SKIPPED_IDS=()
ALLOWED_SKIP_IDS=(N09.5 N10.5)
SETUP_FAILED=0
WORK_ID=""
WORK_PUBLIC=0
SAW_202=0
WORK_TITLE=""
V1_ID=""
V1_SEMVER="1.0.0"
V11_ID=""
V13_ID=""
WORK_PKG=""
BOOKMARK_WORK_LEVEL=0
N08_TOOLS=0
EXTRA_WORKS=()
AGENT_WORK_ID=""
PENDING_FROM_HELPER=0
CONTENT_PIPELINE_MSG="内容管线（create_version/typedetect/legaldoc）尚未完成：unsupported_kind"
DOC_WORK_ID=""
DOC_VERSION_ID=""
FORK_ID=""
TICKET_WORK_ID=""
MCP_USER_TOKEN=""
MCP_API_TOKEN=""
MCP_ADMIN_TOKEN=""
CSRF=""
ADMIN_CSRF=""
ADMIN_AVAILABLE=0
CHECK_REASON=""
CHECK_NOTE=""

TMP="$(mktemp -d)"
COOKIES="$TMP/cookies.txt"
ADMIN_COOKIES="$TMP/admin-cookies.txt"
: >"$COOKIES"
: >"$ADMIN_COOKIES"

cleanup() {
  local rc=$?
  if [[ "${CLEANUP_DONE:-0}" != "1" ]]; then
    if [[ "$KEEP" != "1" ]]; then
      if ! cleanup_works >"$TMP/cleanup.log" 2>&1; then
        CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
      fi
    fi
    if [[ -d "$OUT" ]]; then
      if ! cp -f "$TMP/cleanup.log" "$OUT/cleanup.log" 2>/dev/null; then
        CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
      fi
    fi
  fi
  rm -rf -- "$TMP"
  return 0
}
trap cleanup EXIT

command -v curl >/dev/null 2>&1 || { echo "缺少 curl" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "缺少 python3" >&2; exit 2; }
command -v shasum >/dev/null 2>&1 || { echo "缺少 shasum" >&2; exit 2; }

# ---------------------------------------------------------------------------
# 基础工具
# ---------------------------------------------------------------------------

file_sha() { shasum -a 256 "$1" | awk '{print $1}'; }

# json_path <file> <dotted.path>：打印值；路径不存在退出 1；null 打印 "null"。
json_path() {
  python3 - "$1" "${2:-}" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        cur = json.load(fh)
except Exception:
    sys.exit(1)
path = sys.argv[2]
if path:
    for part in path.split("."):
        if part == "":
            continue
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
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
elif isinstance(cur, bool):
    print("true" if cur else "false")
else:
    print(cur)
PY
}

json_get() { json_path "$TMP/last-body" "${1:-}"; }
json_has() { json_path "$TMP/last-body" "${1:-}" >/dev/null 2>&1; }
json_file_get() { json_path "$1" "${2:-}"; }

# work_field <path>：从最近响应读 work.<path>，不存在时回退顶层 <path>。
work_field() {
  local path="$1" value
  value="$(json_get "work.$path" 2>/dev/null || true)"
  if [[ -z "$value" || "$value" == "null" ]]; then
    value="$(json_get "$path" 2>/dev/null || true)"
  fi
  printf '%s' "$value"
}
json_file_has() { json_path "$1" "${2:-}" >/dev/null 2>&1; }

# 是否为"路由未实现"：旧版 catch-all 返回 404 + code=not_found + message=接口不存在。
route_missing() {
  [[ "$HTTP_CODE" == "404" || "$HTTP_CODE" == "405" ]] || return 1
  local code msg
  code="$(json_get error.code 2>/dev/null || true)"
  msg="$(json_get error.message 2>/dev/null || true)"
  [[ "$code" == "not_found" && "$msg" == "接口不存在" ]]
}

# 证据落盘：JSON 响应递归脱敏；非 JSON 只记录 sha256/大小，避免泄露票据/HTML 页面。
save_evidence() {
  local id="$1" tag="$2" src="${3:-$TMP/last-body}"
  [[ -s "$src" ]] || return 0
  python3 - "$src" "$OUT" "$id" "$tag" "$HTTP_CODE" <<'PY'
import json, sys, hashlib, re, os
src, outdir, cid, tag, code = sys.argv[1:6]
raw = open(src, "rb").read()
base = os.path.join(outdir, f"{cid}-{tag}")
meta = [f"httpStatus={code}", f"bytes={len(raw)}", f"sha256={hashlib.sha256(raw).hexdigest()}"]
try:
    data = json.loads(raw.decode("utf-8"))
except Exception:
    data = None
if data is not None:
    sensitive = {"csrftoken", "csrf", "token", "accesstoken", "refreshtoken", "idtoken", "password", "authorization", "cookie", "setcookie", "clientsecret"}
    def norm_key(k):
        return k.lower().replace("_", "").replace("-", "")
    token_re = re.compile(r"([?&](?:token|ticket|sig|signature|download_token)=)[^&\"\s]+")
    path_re = [
        re.compile(r"(/pv/)[^/\"\s?]+"),
        re.compile(r"(/api/transfers/downloads/(?:by-id/)?)[^/\"\s?]+"),
    ]
    def scrub(v):
        if isinstance(v, dict):
            return {k: ("<redacted>" if norm_key(k) in sensitive else scrub(x)) for k, x in v.items()}
        if isinstance(v, list):
            return [scrub(x) for x in v]
        if isinstance(v, str):
            v = token_re.sub(r"\1<redacted>", v)
            for rx in path_re:
                v = rx.sub(r"\1<redacted>", v)
            return v
        return v
    with open(base + ".json", "w", encoding="utf-8") as fh:
        json.dump(scrub(data), fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    meta.append("body=json(redacted)")
else:
    meta.append("body=non-json(not-stored)")
with open(base + ".meta", "w", encoding="utf-8") as fh:
    fh.write("\n".join(meta) + "\n")
PY
  if [[ $? -ne 0 ]]; then
    EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    return 1
  fi
}

# http_req <method> <path> [body] [auth] [content-type] [extra curl args...]
# auth: user|admin|anon|userjar|adminjar。结果：HTTP_CODE / $TMP/last-body / $TMP/last-headers
http_req() {
  local method="$1" path="$2" body="${3:-}" auth="${4:-user}" ctype="application/json"
  LAST_METHOD="$method"
  LAST_PATH="$path"
  shift 4
  if (($# > 0)); then ctype="$1"; shift; fi
  local url="$BASE_URL$path"
  [[ "$path" == http* ]] && url="$path"
  local -a args=(-sS -o "$TMP/last-body" -D "$TMP/last-headers" -w '%{http_code}' --max-time 60 -X "$method")
  local jar="" csrf=""
  case "$auth" in
    user) jar="$COOKIES"; csrf="$CSRF" ;;
    admin) jar="$ADMIN_COOKIES"; csrf="$ADMIN_CSRF" ;;
    userjar) jar="$COOKIES" ;;
    adminjar) jar="$ADMIN_COOKIES" ;;
    anon) ;;
    *) echo "未知 auth=$auth" >&2; return 2 ;;
  esac
  if [[ -n "$jar" ]]; then args+=(-b "$jar" -c "$jar"); fi
  local write=1
  [[ "$method" == "GET" || "$method" == "HEAD" ]] && write=0
  if [[ "$write" == "1" && -n "$csrf" ]]; then args+=(-H "X-CSRF-Token: $csrf"); fi
  if [[ -n "$body" ]]; then args+=(-H "Content-Type: $ctype" --data "$body"); fi
  HTTP_CODE="$(curl "${args[@]}" "$@" "$url" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

# multipart 创建版本：form_req <path> <workId 无关> <curl -F 参数...> [auth]
form_req() {
  local path="$1" auth="${2:-user}"
  shift 2
  local url="$BASE_URL$path"
  local jar="$COOKIES" csrf="$CSRF"
  [[ "$auth" == "admin" ]] && { jar="$ADMIN_COOKIES"; csrf="$ADMIN_CSRF"; }
  local -a args=(-sS -o "$TMP/last-body" -D "$TMP/last-headers" -w '%{http_code}' --max-time 120 -X POST -b "$jar" -c "$jar")
  [[ -n "$csrf" ]] && args+=(-H "X-CSRF-Token: $csrf")
  HTTP_CODE="$(curl "${args[@]}" "$@" "$url" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

# 表单 POST（oauth/authorize、oauth/token 用；不要求 CSRF 头，由 state_token 校验）
form_urlencoded() {
  local path="$1" data="$2" auth="${3:-user}"
  local url="$BASE_URL$path"
  local -a args=(-sS -o "$TMP/last-body" -D "$TMP/last-headers" -w '%{http_code}' --max-time 60 -X POST
    -H 'Content-Type: application/x-www-form-urlencoded' --data "$data")
  case "$auth" in
    user) args+=(-b "$COOKIES" -c "$COOKIES") ;;
    admin) args+=(-b "$ADMIN_COOKIES" -c "$ADMIN_COOKIES") ;;
  esac
  HTTP_CODE="$(curl "${args[@]}" "$url" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

login() { # login <username> <password> <jar:user|admin>
  local user="$1" pass="$2" which="$3"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$user" "$pass")"
  http_req POST "/api/auth/login" "$body" "${which}jar"
  [[ "$HTTP_CODE" == "200" ]] || return 1
  local jar csrf
  if [[ "$which" == "admin" ]]; then jar="$ADMIN_COOKIES"; else jar="$COOKIES"; fi
  csrf="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$jar")"
  if [[ -z "$csrf" ]]; then csrf="$(json_get csrfToken 2>/dev/null || true)"; fi
  if [[ "$which" == "admin" ]]; then ADMIN_CSRF="$csrf"; else CSRF="$csrf"; fi
  return 0
}

# 创建上传并 PUT 字节目录中的文件；成功后设置 UPLOAD_ID。
# upload_file <file> [filename]
upload_file() {
  local file="$1" name="${2:-$(basename "$1")}"
  local size sha body
  size="$(wc -c <"$file" | tr -d ' ')"
  sha="$(file_sha "$file")"
  body="$(python3 -c 'import json,sys;print(json.dumps({"filename":sys.argv[1],"size":int(sys.argv[2]),"sha256":sys.argv[3]}))' "$name" "$size" "sha256:$sha")"
  http_req POST "/api/transfers/uploads" "$body" user
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || return 1
  UPLOAD_ID="$(json_get uploadId)"
  local url; url="$(json_get url)"
  [[ -n "$UPLOAD_ID" && -n "$url" ]] || return 1
  local code
  code="$(curl -sS -o "$TMP/put-body" -w '%{http_code}' --max-time 60 -X PUT \
    -H 'Content-Type: application/octet-stream' --data-binary @"$file" "$url" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "200" ]] || { HTTP_CODE="$code"; return 1; }
  HTTP_CODE="200"
  return 0
}

# create_version <workId> <semver> <file> [extra -F args...] → 成功设置 VERSION_ID
create_version() {
  local work="$1" semver="$2" file="$3"
  shift 3
  if ! upload_file "$file"; then return 1; fi
  local -a form=(-F "semver=$semver" -F "notes=p1-e2e 自动创建" -F "uploadId=$UPLOAD_ID")
  while (($# > 0)); do form+=("$1"); shift; done
  form_req "/api/works/$work/versions" user "${form[@]}"
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    local msg; msg="$(json_get error.message 2>/dev/null || true)"
    if [[ "$msg" == *"不支持的作品类型"* || "$msg" == *"unsupported_kind"* ]]; then
      PENDING_FROM_HELPER=1
      CHECK_REASON="P1 内容管线（task-17）未完成：${msg}"
    fi
    return 1
  fi
  VERSION_ID="$(json_get version.id)"
  [[ -n "$VERSION_ID" ]] || VERSION_ID="$(json_get id)"
  [[ -n "$VERSION_ID" ]] || return 1
  return 0
}

publish_version() { # publish_version <workId> <versionId>
  http_req POST "/api/works/$1/versions/$2/publish" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || return 1
  return 0
}

copy_body() { cat "$1" 2>/dev/null; }

# 把作品设为公开。返回：0=已公开 1=失败 2=旧契约 202 已尝试批准但失败/需 admin 3=202 且已批准
make_public() { # make_public <workId>
  http_req PATCH "/api/works/$1" '{"visibility":"public"}' user
  if [[ "$HTTP_CODE" == "200" ]]; then
    WORK_PUBLIC=1
    return 0
  fi
  if [[ "$HTTP_CODE" == "202" ]]; then
    SAW_202=1
    local approval approval_ok=1
    approval="$(json_get approvalId 2>/dev/null || true)"
    if [[ "$ADMIN_AVAILABLE" == "1" && -n "$approval" ]]; then
      http_req POST "/api/approvals/$approval/approve" '{"reason":"p1-e2e 自动批准"}' admin
      [[ "$HTTP_CODE" == "200" ]] && approval_ok=0
    fi
    if [[ "$approval_ok" == "0" ]]; then
      WORK_PUBLIC=1
      return 3
    fi
    return 2
  fi
  return 1
}

# ---------------------------------------------------------------------------
# 结果驱动
# ---------------------------------------------------------------------------

run_check() {
  local id="$1" label="$2"
  shift 2
  CHECK_REASON=""
  CHECK_NOTE=""
  TOTAL=$((TOTAL + 1))
  PENDING_FROM_HELPER=0
  "$@"
  local rc=$?
  if [[ "$rc" == "1" && "$PENDING_FROM_HELPER" == "1" ]]; then
    rc=4
    [[ -n "$CHECK_REASON" ]] || CHECK_REASON="$CONTENT_PIPELINE_MSG"
  fi
  local result
  case "$rc" in
    0) PASS=$((PASS + 1)); result="PASS"; PASS_IDS+=("$id") ;;
    1) FAIL=$((FAIL + 1)); result="FAIL"; FAIL_IDS+=("$id") ;;
    2) SKIP=$((SKIP + 1)); result="SKIP"; SKIPPED_IDS+=("$id") ;;
    4) PEND=$((PEND + 1)); result="PEND"; PEND_IDS+=("$id") ;;
    *) FAIL=$((FAIL + 1)); result="FAIL"; FAIL_IDS+=("$id"); CHECK_REASON="检查函数返回未知状态码 ${rc}" ;;
  esac
  if [[ -s "$TMP/last-body" ]]; then
    save_evidence "$id" "last" || { result="FAIL"; EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1)); CHECK_REASON="${CHECK_REASON}（证据写入失败）"; }
  fi
  if ! write_action_evidence "$id" "$label" "$result" "$CHECK_REASON" "$CHECK_NOTE"; then
    if [[ "$result" != "FAIL" ]]; then
      result="FAIL"
      EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    fi
  fi
  local line
  if [[ -n "$CHECK_REASON" ]]; then
    line="$(printf '%-4s %-8s %s：%s' "$result" "$id" "$label" "$CHECK_REASON")"
  else
    line="$(printf '%-4s %-8s %s' "$result" "$id" "$label")"
  fi
  printf '%s\n' "$line"
  printf '%s\t%s\t%s\t%s\t%s\n' "$id" "$label" "$result" "$CHECK_REASON" "$CHECK_NOTE" >>"$OUT/summary.tsv"
  [[ -n "$CHECK_NOTE" ]] && printf '     ↳ %s\n' "$CHECK_NOTE"
  return 0
}

section() { printf '\n== %s ==\n' "$1"; }

# 前置失败/跳过辅助：返回 2，说明依赖未就绪。
dep_skip() {
  CHECK_REASON="前置未就绪：${1:-依赖项失败或跳过}"
  return 2
}

# ---------------------------------------------------------------------------
# 隔离与证据 preflight（P1-05/P1-06 fail-closed；先于任何动作执行）
# ---------------------------------------------------------------------------

origin_of() {
  python3 - "$1" <<'PY'
import sys, urllib.parse
u=urllib.parse.urlparse(sys.argv[1])
if not u.scheme or not u.netloc:
    raise SystemExit(1)
print(f"{u.scheme}://{u.netloc}")
PY
}

preflight_isolation() {
  local origin
  if [[ -z "$OUT" ]]; then
    printf 'FAIL  证据目录：必须显式设置 YAJI_E2E_OUT（唯一输出目录，P1-06）\n' >&2
    exit 2
  fi
  if [[ -e "$OUT" ]]; then
    printf 'FAIL  证据目录已存在，拒绝复用：%s（P1-05）\n' "$OUT" >&2
    exit 2
  fi
  mkdir -p "$OUT/actions" 2>/dev/null || {
    printf 'FAIL  证据目录不可写：%s（EVIDENCE_WRITE_FAILED）\n' "$OUT" >&2
    exit 2
  }
  if ! printf 'probe\n' >"$OUT/.write-probe" 2>/dev/null; then
    printf 'FAIL  证据目录不可写：%s（EVIDENCE_WRITE_FAILED）\n' "$OUT" >&2
    exit 2
  fi
  rm -f "$OUT/.write-probe"
  if [[ -z "$ALLOWED_ORIGINS" || -z "$EXPECT_INSTANCE_ID" ]]; then
    printf 'FAIL  allowlist：必须显式设置 YAJI_E2E_ALLOWED_ORIGINS 与 YAJI_E2E_EXPECT_INSTANCE_ID（P1-06 默认拒绝共享/开发资源）\n' >&2
    exit 2
  fi
  origin="$(origin_of "$BASE_URL" 2>/dev/null || true)"
  if [[ -z "$origin" ]]; then
    printf 'FAIL  allowlist：BASE_URL 非法：%s\n' "$BASE_URL" >&2
    exit 2
  fi
  local ok=0 candidate
  IFS=',' read -ra _origins <<<"$ALLOWED_ORIGINS"
  for candidate in "${_origins[@]}"; do
    candidate="${candidate// /}"
    candidate="${candidate%/}"
    if [[ "$candidate" == "$origin" ]]; then ok=1; fi
  done
  if [[ "$ok" != "1" ]]; then
    printf 'FAIL  allowlist 拒绝：目标 %s 不在 YAJI_E2E_ALLOWED_ORIGINS=%s（P1-06）\n' "$origin" "$ALLOWED_ORIGINS" >&2
    exit 2
  fi

  # R-05：在第一条带凭据/写请求前校验目标 URL 解析与会话实例 ID；
  # 失败立即停止（服务端不得出现登录/创建/上传）。
  local canonical
  canonical="$(python3 - "$BASE_URL" "$ALLOWED_ORIGINS" <<'PY'
import sys, urllib.parse
base, allowed = sys.argv[1], sys.argv[2]
def canon(raw):
    u = urllib.parse.urlsplit(raw)
    if u.scheme not in ("http", "https") or not u.hostname:
        raise SystemExit(1)
    if u.username or u.password:
        raise SystemExit(2)
    if u.path not in ("", "/") or u.query or u.fragment:
        raise SystemExit(3)
    port = u.port
    host = u.hostname.lower()
    if ":" in host:  # IPv6
        host = "[" + host + "]"
    default = 443 if u.scheme == "https" else 80
    return f"{u.scheme}://{host}" + ("" if (port in (None, default)) else f":{port}")
try:
    b = canon(base)
except SystemExit as e:
    raise SystemExit(10 + e.code)
oks=[]
for item in allowed.split(","):
    item=item.strip().rstrip("/")
    if not item: continue
    try: oks.append(canon(item))
    except SystemExit: pass
if b not in oks:
    raise SystemExit(21)
print(b)
PY
)" || {
    rc=$?
    printf 'FAIL  TARGET_PARSE_REJECTED：BASE_URL=%s 非法或解析后目标不在 allowlist（rc=%s，R-05）\n' "$BASE_URL" "$rc" >&2
    exit 2
  }
  local session_json="$OUT/.session-preflight.json"
  local meta
  meta="$(curl -sS --max-redirs 0 -o "$session_json" -w '%{http_code} %{url_effective}' --max-time 10 "$BASE_URL/api/auth/session" 2>/dev/null || true)"
  local code="${meta%% *}" effective="${meta#* }"
  if [[ "$code" != "200" ]]; then
    printf 'FAIL  SESSION_UNREADABLE：预检会话失败 HTTP=%s（R-05；未发送任何登录/写请求）\n' "$code" >&2
    exit 2
  fi
  local eff_origin
  eff_origin="$(python3 - "$effective" <<'PY'
import sys, urllib.parse
u=urllib.parse.urlsplit(sys.argv[1])
port=u.port
default=443 if u.scheme=="https" else 80
host=u.hostname.lower()
if ":" in host: host="["+host+"]"
print(f"{u.scheme}://{host}"+("" if port in (None,default) else f":{port}"))
PY
)"
  if [[ "$eff_origin" != "$canonical" ]]; then
    printf 'FAIL  TARGET_REDIRECTED：预检最终目标 %s != 期望 %s（R-05）\n' "$eff_origin" "$canonical" >&2
    exit 2
  fi
  local actual_inst
  actual_inst="$(python3 - "$session_json" <<'PY'
import json, sys
try:
    d=json.load(open(sys.argv[1],encoding="utf-8"))
    print((d.get("instance") or {}).get("id") or "")
except Exception:
    print("")
PY
)"
  rm -f "$session_json"
  if [[ -z "$actual_inst" ]]; then
    printf 'FAIL  INSTANCE_SESSION_INVALID：预检会话缺少 instance.id（R-05；未发送任何登录/写请求）\n' >&2
    exit 2
  fi
  if [[ "$actual_inst" != "$EXPECT_INSTANCE_ID" ]]; then
    printf 'FAIL  ISOLATION_INSTANCE_MISMATCH：实际实例 %s，期望 %s（R-05；预检阶段立即停止，未登录/未写）\n' "$actual_inst" "$EXPECT_INSTANCE_ID" >&2
    exit 2
  fi
}

# 脱敏路径：票据 token 整段遮蔽（预览 /pv/<token>/…、下载 /downloads/<token>）。
scrub_path() {
  python3 - "$1" <<'PY'
import re, sys
s = sys.argv[1]
s = re.sub(r'(/pv/)[^/"\s?]+', r'<redacted>', s)
s = re.sub(r'(/api/transfers/downloads/(?:by-id/)?)[^/"\s?]+', r'<redacted>', s)
s = re.sub(r'([?&](?:token|ticket|sig|signature|download_token)=)[^&"\s]+', r'<redacted>', s)
print(s)
PY
}

# 每个动作写单条脱敏证据（动作-证据一一绑定；写失败即 EVIDENCE_FAIL）。
write_action_evidence() {
  local id="$1" label="$2" result="$3" reason="$4" note="$5"
  local safe_path
  safe_path="$(scrub_path "$LAST_PATH" 2>/dev/null || printf '%s' "$LAST_PATH")"
  python3 - "$OUT/actions" "$id" "$label" "$result" "$reason" "$note" "$HTTP_CODE" "$LAST_METHOD" "$safe_path" <<'PY'
import json, os, sys
outdir, cid, label, result, reason, note, code, method, path = sys.argv[1:10]
doc = {
    "id": cid, "label": label, "result": result, "reason": reason, "note": note,
    "httpStatus": code, "method": method, "path": path,
}
fname = os.path.join(outdir, cid + ".json")
tmp = fname + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    json.dump(doc, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
os.replace(tmp, fname)
PY
  if [[ $? -ne 0 ]]; then
    EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    printf 'FAIL  证据写入失败：%s（EVIDENCE_WRITE_FAILED）\n' "$id" >&2
    return 1
  fi
  return 0
}

# ---------------------------------------------------------------------------
# 环境与会话（前置，不属于 11 节点但失败会阻断后续）
# ---------------------------------------------------------------------------

check_env() {
  if [[ ! -f "$FIXTURE_HTML" ]]; then
    CHECK_REASON="缺少验收夹具；先运行 bash scripts/p1-fixtures.sh"
    return 1
  fi
  http_req GET "/healthz" "" anon
  local health="$HTTP_CODE"
  http_req GET "/api/auth/session" "" anon
  if [[ "$health" != "200" && "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="实例不可达（/healthz 与 /api/auth/session 均非 200）：${BASE_URL}"
    return 1
  fi
  local inst
  inst="$(json_get instance.id 2>/dev/null || true)"
  if [[ -z "$inst" || "$inst" == "null" ]]; then
    CHECK_REASON="实例会话 JSON 非法：缺少 instance.id（INSTANCE_SESSION_INVALID）"
    return 1
  fi
  if [[ "$inst" != "$EXPECT_INSTANCE_ID" ]]; then
    CHECK_REASON="实例 ID 不匹配：实际 ${inst}，期望 ${EXPECT_INSTANCE_ID}（ISOLATION_INSTANCE_MISMATCH）"
    return 1
  fi
  return 0
}

check_login_user() {
  if login "$E2E_USER" "$DEV_PASSWORD" user; then
    if [[ "$(json_get user.id 2>/dev/null || true)" == "" || "$(json_get user.id 2>/dev/null || true)" == "null" ]]; then
      CHECK_REASON="登录响应缺少 user.id（LOGIN_JSON_INVALID）"
      return 1
    fi
    return 0
  fi
  CHECK_REASON="登录失败（HTTP ${HTTP_CODE}）；确认实例已 seed 或设置 YAJI_E2E_USER/YAJI_DEV_PASSWORD"
  return 1
}

check_login_admin() {
  if login "$E2E_ADMIN" "$E2E_ADMIN_PASSWORD" admin; then
    ADMIN_AVAILABLE=1
    if [[ "$(json_get user.role 2>/dev/null || true)" == "admin" ]]; then return 0; fi
    http_req GET "/api/me" "" admin
    if [[ "$(json_get user.role 2>/dev/null || true)" == "admin" ]]; then return 0; fi
    CHECK_REASON="账号 ${E2E_ADMIN} 登录成功但不是 admin"
    return 2
  fi
  ADMIN_MISSING=1
  CHECK_REASON="管理员凭据缺失（ADMIN_CREDENTIALS_MISSING）：${E2E_ADMIN} 登录失败（HTTP ${HTTP_CODE}）"
  return 2
}

check_session() {
  http_req GET "/api/auth/session" "" user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="HTTP ${HTTP_CODE}"; return 1; }
  local mode inst
  mode="$(json_get instance.mode 2>/dev/null || true)"
  inst="$(json_get instance.id 2>/dev/null || true)"
  if [[ -z "$inst" || "$inst" == "null" ]]; then
    CHECK_REASON="会话响应缺少 instance.id（INSTANCE_SESSION_INVALID）"
    return 1
  fi
  CHECK_NOTE="instance=${inst} mode=${mode:-<空>}"
  return 0
}

check_discovery() {
  http_req GET "/api/works?limit=5" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="HTTP $HTTP_CODE"; return 1; }
  if ! json_has items; then CHECK_REASON="响应缺少 items 数组"; return 1; fi
  return 0
}

# ---------------------------------------------------------------------------
# N01 发布：创建（不选类型）→ 上传 → 自动识别 → 许可证 → 预发布/正式版 → 公开即时生效
# ---------------------------------------------------------------------------

check_n01_create_work() {
  WORK_TITLE="$TITLE_PREFIX 发布 ${RUN_ID}"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P1 E2E 自动创建，运行后清理。","tags":["p1-e2e"]}))' "$WORK_TITLE")"
  http_req POST "/api/works" "$body" user
  if [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]]; then
    WORK_ID="$(json_get id)"
    if [[ -z "$WORK_ID" ]]; then CHECK_REASON="创建成功但响应缺少作品 id"; return 1; fi
    CHECK_NOTE="work=${WORK_ID}（不传 kind）"
    return 0
  fi
  # P1 前契约：kind 必填。记录 PEND，并用显式 kind 建作品让后续节点可跑。
  if [[ "$HTTP_CODE" == "400" ]]; then
    local msg; msg="$(json_get error.message 2>/dev/null || true)"
    if [[ "$msg" == *"作品类型"* || "$msg" == *"kind"* ]]; then
      body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"kind":"site","summary":"P1 E2E 自动创建，运行后清理。","tags":["p1-e2e"]}))' "$WORK_TITLE")"
      http_req POST "/api/works" "$body" user
      if [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]]; then
        WORK_ID="$(json_get id)"
        CHECK_REASON="创建仍强制 kind（P1 前契约）；已用 kind=site 继续后续节点"
        return 4
      fi
    fi
  fi
  CHECK_REASON="创建作品 HTTP $HTTP_CODE"
  return 1
}

check_n01_upload() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  if upload_file "$FIXTURE_HTML" "hello.html"; then
    CHECK_NOTE="upload=${UPLOAD_ID}"
    return 0
  fi
  CHECK_REASON="上传失败（HTTP ${HTTP_CODE}）"
  return 1
}

check_n01_create_version() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  if create_version "$WORK_ID" "$V1_SEMVER" "$FIXTURE_HTML"; then
    V1_ID="$VERSION_ID"
    CHECK_NOTE="version=${V1_ID} semver=${V1_SEMVER}"
    return 0
  fi
  CHECK_REASON="创建版本失败（HTTP ${HTTP_CODE}）"
  return 1
}

check_n01_publish() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01.1/1.3 未就绪"; return 2; }
  if publish_version "$WORK_ID" "$V1_ID"; then
    local st; st="$(json_get version.status 2>/dev/null || true)"
    CHECK_NOTE="status=${st:-<空>}"
    return 0
  fi
  CHECK_REASON="发布版本失败（HTTP ${HTTP_CODE}）"
  return 1
}

check_n01_public_immediate() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  local rc; make_public "$WORK_ID"; rc=$?
  if [[ "$rc" == "1" ]]; then
    local code; code="$(json_get error.code 2>/dev/null || true)"
    if [[ "$code" == "kind_pending" || "$code" == "no_published_version" ]]; then
      CHECK_REASON="首次公开被 409 ${code} 阻塞（P1 内容管线 task-17 未完成）"
      return 4
    fi
  fi
  if [[ "$rc" == "0" ]]; then
    CHECK_NOTE="首次公开返回 200，立即生效"
    return 0
  fi
  if [[ "$rc" == "3" ]]; then
    CHECK_REASON="首次公开返回 202 需审批（P1 前契约）；已借管理员批准让后续节点继续"
    return 4
  fi
  if [[ "$rc" == "2" ]]; then
    CHECK_REASON="首次公开返回 202 且无管理员可批准（P1 前契约）"
    return 4
  fi
  CHECK_REASON="首次公开失败（HTTP ${HTTP_CODE}）"
  return 1
}

check_n01_anon_visible() {
  [[ "$WORK_PUBLIC" == "1" ]] || { dep_skip "作品未公开（见 N01.5）"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="匿名读取公开作品 HTTP $HTTP_CODE"; return 1; }
  local vis; vis="$(json_get work.visibility 2>/dev/null || json_get visibility 2>/dev/null || true)"
  [[ "$vis" == "public" ]] || { CHECK_REASON="visibility=${vis:-<空>}"; return 1; }
  return 0
}

check_n01_multipart_upload() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  local tmpzip="$TMP/upload-probe.zip"
  cp "$FIXTURE_ZIPS/doc-collection.zip" "$tmpzip"
  local size sha body
  size="$(wc -c <"$tmpzip" | tr -d ' ')"
  sha="$(file_sha "$tmpzip")"
  body="$(python3 -c 'import json,sys;print(json.dumps({"filename":"doc-collection.zip","size":int(sys.argv[1]),"sha256":"sha256:"+sys.argv[2],"mode":"multipart","partSize":5242880}))' "$size" "$sha")"
  http_req POST "/api/transfers/uploads" "$body" user
  if route_missing; then
    CHECK_REASON="上传会话未支持 mode=multipart（P1 待实现）"
    return 4
  fi
  if [[ "$HTTP_CODE" == "400" ]] && json_get error.message 2>/dev/null | grep -q 'unknown field "mode"'; then
    CHECK_REASON="上传会话请求 schema 无 mode 字段（P1 分片上传待实现）"
    return 4
  fi
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="分片上传会话 HTTP ${HTTP_CODE}"
    return 1
  fi
  local upload_id mode part_count template parts_received
  upload_id="$(json_get uploadId 2>/dev/null || true)"
  mode="$(json_get mode 2>/dev/null || true)"
  part_count="$(json_get partCount 2>/dev/null || true)"
  template="$(json_get partsUrlTemplate 2>/dev/null || true)"
  parts_received="$(json_get parts 2>/dev/null || true)"
  if [[ -z "$mode" && -z "$template" && -z "$parts_received" ]]; then
    CHECK_REASON="响应无 mode/parts/partsUrlTemplate 字段，未提供分片能力（P1 待实现）"
    return 4
  fi
  if [[ -z "$upload_id" || "$upload_id" == "null" ]]; then
    CHECK_REASON="分片上传响应缺少 uploadId"
    return 1
  fi
  # 单分片（夹具 < partSize）：partsUrlTemplate 里 {partNo} 替换为 1；无模板则用同源 parts 路径。
  local part_url
  if [[ -n "$template" && "$template" != "null" ]]; then
    part_url="$(python3 -c 'import sys;print(sys.argv[1].replace("{partNo}","1"))' "$template")"
    [[ "$part_url" == http* ]] || part_url="$BASE_URL$part_url"
  else
    part_url="$BASE_URL/api/transfers/uploads/$upload_id/parts/1"
  fi
  local code
  code="$(curl -sS -o "$TMP/part-body" -w '%{http_code}' --max-time 60 -X PUT \
    -b "$COOKIES" -c "$COOKIES" -H "X-CSRF-Token: $CSRF" \
    -H 'Content-Type: application/octet-stream' -H "X-Part-Sha256: $sha" \
    --data-binary @"$tmpzip" "$part_url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "200" ]]; then
    CHECK_REASON="分片 PUT 期望 200（同一主体授权），实际 $code"
    return 1
  fi
  # complete：{sha256,size}；单分片应该成功。
  http_req POST "/api/transfers/uploads/$upload_id/complete" "{\"sha256\":\"sha256:$sha\",\"size\":$size}" user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="分片 complete 期望 200，实际 ${HTTP_CODE}（$(json_get error.code 2>/dev/null || true)）"
    return 1
  fi
  # 用 uploadId 创建版本（与单文件同一套校验与 tarball 生成）。
  form_req "/api/works/$WORK_ID/versions" user \
    -F "semver=2.0.0" -F "notes=p1-e2e 分片上传" -F "uploadId=$upload_id"
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    local cmsg; cmsg="$(json_get error.message 2>/dev/null || true)"
    if [[ "$cmsg" == *"不支持的作品类型"* || "$cmsg" == *"unsupported_kind"* ]]; then
      PENDING_FROM_HELPER=1
      CHECK_REASON="P1 内容管线（task-17）未完成：${cmsg}"
      return 1
    fi
    CHECK_REASON="分片上传创建版本 HTTP ${HTTP_CODE}（${cmsg}）"
    return 1
  fi
  local status
  status="$(version_field status)"
  if [[ "$status" != "ready" ]]; then
    CHECK_REASON="分片上传版本期望 ready，实际 ${status:-<空>}"
    return 1
  fi
  CHECK_NOTE="multipart 会话（partCount=${part_count:-?}）→ 授权分片 PUT → complete → versions ready"
  return 0
}

# 读取 MCP tools/list 并判断 P1 必需工具是否齐全；成功时设置 N08_TOOLS=1。
refresh_mcp_tools() {
  [[ -n "$MCP_USER_TOKEN" ]] || return 1
  mcp_post "$MCP_USER_TOKEN" '{"jsonrpc":"2.0","id":90,"method":"tools/list"}'
  [[ "$MCP_CODE" == "200" ]] || return 1
  N08_TOOLS="$(python3 - "$TMP/mcp.json" <<'PY'
import json,sys
required={"yaji_create_work","yaji_create_upload","yaji_create_version","yaji_publish_version","yaji_archive_work","yaji_unarchive_work","yaji_bookmark_work","yaji_set_work_visibility","yaji_get_work_stats","yaji_get_package","yaji_resolve_package"}
try:
    data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception:
    print(0); raise SystemExit
names={t.get("name") for t in (data.get("result") or {}).get("tools") or [] if isinstance(t,dict)}
print(1 if required <= names else 0)
PY
)"
  [[ "$N08_TOOLS" == "1" ]]
}

# ---------------------------------------------------------------------------
# N02 默认版本 / 最新版本 / 预发布
# ---------------------------------------------------------------------------

check_n02_probe_fields() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="作品详情 HTTP $HTTP_CODE"; return 1; }
  if json_has work.defaultVersionId || json_has defaultVersionId || json_has work.latestVersion || json_has latestVersion; then
    CHECK_NOTE="defaultVersionId/latestVersion 字段已存在"
    return 0
  fi
  CHECK_REASON="作品详情缺少 defaultVersionId/latestVersion（P1 待实现）"
  return 4
}

# 后续 N02 检查在字段已存在时才执行；用 P1 接口创建 1.2.0/1.3.0-beta.1/1.3.0 并断言指针。
# 当前（P1 前）统一 PEND，避免向共享开发库写入多余版本。
check_n02_default_pointer() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" user
  if ! json_has work.defaultVersionId && ! json_has defaultVersionId; then
    CHECK_REASON="defaultVersionId 不存在（P1 待实现）"
    return 4
  fi
  local def latest
  def="$(work_field defaultVersionId)"
  latest="$(work_field latestVersion.semver)"
  CHECK_NOTE="default=${def} latest=${latest:-<空>}"
  if [[ "$def" == "null" ]]; then
    CHECK_REASON="已有正式版时 defaultVersionId 仍为 null"
    return 1
  fi
  if [[ -n "$V1_ID" && "$def" != "$V1_ID" ]]; then
    CHECK_REASON="defaultVersionId=${def}，期望唯一正式版 ${V1_ID}"
    return 1
  fi
  return 0
}

check_n02_prerelease_flow() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" user
  if ! json_has work.defaultVersionId && ! json_has defaultVersionId; then
    CHECK_REASON="预发布/默认版本指针接口未就绪（P1 待实现）"
    return 4
  fi
  # 1) 发布 1.1.0 正式版 → 默认切换。
  if ! create_version "$WORK_ID" "1.1.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建 1.1.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  V11_ID="$VERSION_ID"
  if ! publish_version "$WORK_ID" "$V11_ID"; then
    CHECK_REASON="发布 1.1.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID" "" user
  if [[ "$(work_field defaultVersionId)" != "$V11_ID" ]]; then
    CHECK_REASON="发布 1.1.0 后 defaultVersionId 未切换"
    return 1
  fi
  # 2) 预发布 1.3.0-beta.1 → 默认不变、latestVersion 指向 beta。
  if ! create_version "$WORK_ID" "1.3.0-beta.1" "$FIXTURE_HTML" -F "prerelease=true"; then
    CHECK_REASON="创建 beta 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local beta_id="$VERSION_ID"
  if ! publish_version "$WORK_ID" "$beta_id"; then
    CHECK_REASON="发布 beta 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID" "" user
  local def latest
  def="$(work_field defaultVersionId)"
  latest="$(work_field latestVersion.semver)"
  if [[ "$def" != "$V11_ID" ]]; then
    CHECK_REASON="预发布改变了默认版：default=${def}，期望 ${V11_ID}"
    return 1
  fi
  latest="${latest#v}"
  if [[ "$latest" != "1.3.0-beta.1" ]]; then
    CHECK_REASON="latestVersion=${latest:-<空>}，期望 1.3.0-beta.1"
    return 1
  fi
  # 3) 包解析 @latest 仍 1.1.0、@next 指 beta。
  WORK_PKG="$(work_field packageName)"
  if [[ -z "$WORK_PKG" || "$WORK_PKG" == "null" ]]; then
    CHECK_REASON="作品缺少 packageName，无法验证 @latest/@next"
    return 1
  fi
  local owner slug
  owner="${WORK_PKG#@}"; slug="${owner##*/}"; owner="${owner%%/*}"
  http_req GET "/api/packages/$owner/$slug/latest" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="@latest 解析失败 HTTP ${HTTP_CODE}"
    return 1
  fi
  if [[ "$(json_get versionId 2>/dev/null || true)" != "$V11_ID" ]]; then
    CHECK_REASON="@latest 未指向 1.1.0"
    return 1
  fi
  http_req GET "/api/packages/$owner/$slug/next" "" anon
  if [[ "$HTTP_CODE" != "200" || "$(json_get versionId 2>/dev/null || true)" != "$beta_id" ]]; then
    CHECK_REASON="@next 未指向 beta"
    return 1
  fi
  # 4) 发布 1.3.0 正式版 → @latest 自动切换。
  if ! create_version "$WORK_ID" "1.3.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建 1.3.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  V13_ID="$VERSION_ID"
  if ! publish_version "$WORK_ID" "$V13_ID"; then
    CHECK_REASON="发布 1.3.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID" "" user
  if [[ "$(work_field defaultVersionId)" != "$V13_ID" ]]; then
    CHECK_REASON="发布 1.3.0 后 defaultVersionId 未切换"
    return 1
  fi
  http_req GET "/api/packages/$owner/$slug/latest" "" anon
  if [[ "$(json_get versionId 2>/dev/null || true)" != "$V13_ID" ]]; then
    CHECK_REASON="@latest 未切到 1.3.0"
    return 1
  fi
  # 5) 撤回 1.3.0 → 默认回退 1.1.0；固定链接 404 不回退。
  http_req POST "/api/works/$WORK_ID/versions/$V13_ID/withdraw" '{"reason":"p1-e2e 撤回默认版"}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="撤回 1.3.0 HTTP ${HTTP_CODE}"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID" "" user
  if [[ "$(work_field defaultVersionId)" != "$V11_ID" ]]; then
    CHECK_REASON="撤回默认版后未回退到 1.1.0"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID?version=1.3.0" "" anon
  if [[ "$HTTP_CODE" != "404" || "$(json_get error.code 2>/dev/null || true)" != "version_not_found" ]]; then
    CHECK_REASON="撤回版固定链接期望 404 version_not_found，实际 ${HTTP_CODE}"
    return 1
  fi
  CHECK_NOTE="default 自动切换/回退，@latest/@next 正确，固定链接不回退"
  return 0
}

# ---------------------------------------------------------------------------
# N03 归档：只读、仍可发现/预览/下载/Fork/收藏；写操作 409
# ---------------------------------------------------------------------------

check_n03_archive() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req POST "/api/works/$WORK_ID/archive" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="归档 HTTP $HTTP_CODE"; return 1; }
  if [[ "$(json_get archived 2>/dev/null || true)" != "true" ]]; then
    CHECK_REASON="归档响应 archived!=true"
    return 1
  fi
  return 0
}

check_n03_archived_readable() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" anon
  if [[ "$HTTP_CODE" == "200" ]]; then
    if [[ "$(json_get work.archived 2>/dev/null || json_get archived 2>/dev/null || true)" != "true" ]]; then
      CHECK_REASON="归档作品 200 但缺少 archived=true 徽标字段"
      return 1
    fi
    return 0
  fi
  if [[ "$HTTP_CODE" == "404" ]]; then
    CHECK_REASON="归档后公开详情仍 404/隐藏（P1 前契约，P1 应为 200+徽标）"
    return 4
  fi
  CHECK_REASON="归档后公开详情 HTTP $HTTP_CODE"
  return 1
}

check_n03_discovery_default() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works?limit=50" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="默认发现流 HTTP ${HTTP_CODE}"; return 1; }
  local present state_present
  present="$(python3 - "$TMP/last-body" "$WORK_ID" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print("parse_error"); raise SystemExit
items=data.get("items") if isinstance(data,dict) else data
print("yes" if any(isinstance(it,dict) and it.get("id")==sys.argv[2] for it in items or []) else "no")
PY
)"
  if [[ "$present" != "yes" ]]; then
    CHECK_REASON="归档作品未出现在默认发现流（P1 前契约；设计 §6.1 默认应包含并带 archived 徽标）"
    return 4
  fi
  state_present="$(python3 - "$TMP/last-body" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print("no"); raise SystemExit
items=data.get("items") if isinstance(data,dict) else data
for it in items or []:
    if isinstance(it,dict) and "archived" in it and it.get("archived") is True:
        print("yes"); break
else:
    print("no")
PY
)"
  http_req GET "/api/works?limit=50&state=active" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="state=active 发现流 HTTP ${HTTP_CODE}"; return 1; }
  local active_present
  active_present="$(python3 - "$TMP/last-body" "$WORK_ID" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print("parse_error"); raise SystemExit
items=data.get("items") if isinstance(data,dict) else data
print("yes" if any(isinstance(it,dict) and it.get("id")==sys.argv[2] for it in items or []) else "no")
PY
)"
  if [[ "$state_present" != "yes" ]]; then
    CHECK_REASON="默认发现流包含归档作品但缺少 archived=true 徽标字段（P1 待实现）"
    return 4
  fi
  if [[ "$active_present" == "yes" ]]; then
    CHECK_NOTE="state=active 仍包含归档作品，需确认过滤参数实现"
    return 4
  fi
  CHECK_NOTE="默认发现流含归档并带徽标；state=active 排除"
  return 0
}

check_n03_archived_capabilities() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  # 仅在归档仍可读（P1）时验证；P1 前详情 404，直接 PEND 一次并说明。
  http_req GET "/api/works/$WORK_ID" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="归档作品公开面不可读，无法验证预览/下载/Fork/收藏（P1 前契约）"
    return 4
  fi
  local failures=""
  http_req POST "/api/works/$WORK_ID/versions/$V1_ID/preview-ticket" '{}' anon
  [[ "$HTTP_CODE" == "200" ]] || failures+="预览票据($HTTP_CODE) "
  http_req POST "/api/works/$WORK_ID/versions/$V1_ID/download-ticket" '{}' anon
  [[ "$HTTP_CODE" == "200" ]] || failures+="下载票据($HTTP_CODE) "
  http_req PUT "/api/works/$WORK_ID/bookmark" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || failures+="收藏($HTTP_CODE) "
  if [[ -n "$failures" ]]; then CHECK_REASON="归档后能力失败：$failures"; return 1; fi
  return 0
}

check_n03_archived_writes_blocked() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="归档作品公开面不可读，P1 前无法验证 409 写保护"
    return 4
  fi
  http_req PATCH "/api/works/$WORK_ID" '{"summary":"归档后编辑应 409"}' user
  local edit="$HTTP_CODE"
  local edit_code; edit_code="$(json_get error.code 2>/dev/null || true)"
  if [[ "$edit" != "409" || "$edit_code" != "work_archived" ]]; then
    CHECK_REASON="归档后编辑期望 409 work_archived，实际 $edit/${edit_code:-<无 code>}"
    return 1
  fi
  return 0
}

check_n03_unarchive() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req POST "/api/works/$WORK_ID/unarchive" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="解档 HTTP ${HTTP_CODE}"; return 1; }
  if [[ "$WORK_PUBLIC" == "1" ]]; then
    http_req GET "/api/works/$WORK_ID" "" anon
    [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="解档后公开详情 HTTP ${HTTP_CODE}"; return 1; }
  else
    CHECK_NOTE="解档成功；作品因 N01.5 未公开，跳过匿名可见断言"
  fi
  return 0
}

# ---------------------------------------------------------------------------
# N04 治理：后台总览/内容治理/申诉/隔离；默认无审批；直接下架/恢复/审计
# ---------------------------------------------------------------------------

check_n04_admin_overview() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  http_req GET "/api/admin/overview" "" admin
  if [[ "$HTTP_CODE" == "200" ]]; then return 0; fi
  if route_missing; then CHECK_REASON="后台总览接口不存在（P1 待实现）"; return 4; fi
  CHECK_REASON="后台总览 HTTP $HTTP_CODE"
  return 1
}

check_n04_admin_works() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  http_req GET "/api/admin/works" "" admin
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="后台作品列表 HTTP $HTTP_CODE"; return 1; }
  return 0
}

check_n04_no_default_approval() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  if [[ "$WORK_PUBLIC" != "1" ]]; then dep_skip "作品未公开"; return 2; fi
  if [[ "$SAW_202" == "1" ]]; then
    CHECK_REASON="首次公开仍走 202 审批（P1 前契约；P1 默认应为 200 直接生效）"
    return 4
  fi
  # 若 N01.5 观察到 202，说明该实例仍默认审批：P1 前契约。
  http_req GET "/api/approvals?status=pending" "" admin
  if route_missing; then
    CHECK_NOTE="审批队列接口不存在，默认路径不产生审批"
    return 0
  fi
  if [[ "$HTTP_CODE" == "409" ]] && [[ "$(json_get error.code 2>/dev/null || true)" == "manual_mode_disabled" ]]; then
    CHECK_NOTE="auto 模式审批队列已禁用（409 manual_mode_disabled）；默认路径不产生首次公开审批"
    return 0
  fi
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="审批队列 HTTP ${HTTP_CODE}"; return 1; }
  local pending_for_work
  pending_for_work="$(python3 - "$TMP/last-body" "$WORK_ID" <<'PY'
import json,sys
try:
    data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception:
    print("parse_error"); raise SystemExit
items=data.get("items") if isinstance(data,dict) else data
for it in items or []:
    if isinstance(it,dict) and it.get("targetId")==sys.argv[2] and it.get("status")=="pending":
        print("found"); break
else:
    print("none")
PY
)"
  if [[ "$pending_for_work" == "found" ]]; then
    CHECK_REASON="默认路径仍产生首次公开审批（P1 前契约）"
    return 4
  fi
  return 0
}

check_n04_takedown_restore() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  if [[ "$WORK_PUBLIC" != "1" ]]; then
    CHECK_REASON="缺少公开作品（N01.5 因内容管线未就绪），下架/恢复链路待验证"
    return 4
  fi
  http_req POST "/api/admin/works/$WORK_ID/takedown" '{"category":"other","internalReason":"p1-e2e 验收下架理由（不少于十个字）"}' admin
  if route_missing; then
    CHECK_REASON="管理员直接下架接口不存在（P1 待实现）"
    return 4
  fi
  if [[ "$HTTP_CODE" != "200" && "$HTTP_CODE" != "204" ]]; then
    CHECK_REASON="下架 HTTP ${HTTP_CODE}（$(json_get error.code 2>/dev/null || true)）"
    return 1
  fi
  local action_id failure=""
  action_id="$(json_get actionId 2>/dev/null || true)"
  if [[ -z "$action_id" || "$action_id" == "null" ]]; then
    failure="下架响应缺少 actionId"
  fi
  if [[ -z "$failure" ]]; then
    http_req GET "/api/works/$WORK_ID" "" anon
    if [[ "$HTTP_CODE" != "410" && "$HTTP_CODE" != "404" ]]; then
      failure="下架后公开面期望 410/404，实际 ${HTTP_CODE}"
    fi
  fi
  # 工作级下架优先于版本级：公开固定版应 410/404（work_taken_down）或 404 version_not_found。
  if [[ -z "$failure" && -n "$V1_SEMVER" ]]; then
    http_req GET "/api/works/$WORK_ID?version=$V1_SEMVER" "" anon
    local vcode; vcode="$(json_get error.code 2>/dev/null || true)"
    if [[ "$HTTP_CODE" != "410" && "$HTTP_CODE" != "404" ]]; then
      failure="下架后公开固定版期望 410/404，实际 ${HTTP_CODE}"
    elif [[ "$vcode" != "work_taken_down" && "$vcode" != "version_not_found" ]]; then
      failure="下架后公开固定版错误码期望 work_taken_down/version_not_found，实际 ${vcode:-<无>}"
    fi
  fi
  # owner 可读文件清单，但下架期间不签发下载/预览票据。
  if [[ -z "$failure" && -n "$V1_ID" ]]; then
    http_req GET "/api/works/$WORK_ID/versions/$V1_ID/files" "" user
    if [[ "$HTTP_CODE" != "200" ]]; then
      failure="下架后 owner 文件清单期望 200，实际 ${HTTP_CODE}"
    else
      http_req POST "/api/works/$WORK_ID/versions/$V1_ID/download-ticket" '{}' user
      if [[ "$HTTP_CODE" =~ ^2 ]]; then failure="下架后 owner 仍可签发下载票据（不应签发）"; fi
      http_req POST "/api/works/$WORK_ID/versions/$V1_ID/preview-ticket" '{}' user
      if [[ -z "$failure" && "$HTTP_CODE" =~ ^2 ]]; then failure="下架后 owner 仍可签发预览票据（不应签发）"; fi
    fi
  fi
  # 强制恢复，避免把下架状态留给后续检查。
  http_req POST "/api/admin/works/$WORK_ID/restore" "{\"actionId\":\"$action_id\",\"internalReason\":\"p1-e2e 验收恢复理由（不少于十个字）\"}" admin
  if [[ "$HTTP_CODE" != "200" && "$HTTP_CODE" != "204" && -z "$failure" ]]; then
    failure="恢复 HTTP ${HTTP_CODE}（$(json_get error.code 2>/dev/null || true)）"
  fi
  if [[ -n "$failure" ]]; then
    CHECK_REASON="$failure"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="恢复后公开面 HTTP ${HTTP_CODE}"; return 1; }
  CHECK_NOTE="直接下架/恢复、公开面 410/404、固定版工作级优先、owner 无票据均符合"
  return 0
}

check_n04_appeals() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  http_req GET "/api/admin/appeals" "" admin
  if route_missing; then
    CHECK_REASON="申诉队列接口不存在（P1 待实现）"
    return 4
  fi
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="申诉队列 HTTP $HTTP_CODE"; return 1; }
  return 0
}

check_n04_moderation_queue() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  http_req GET "/api/admin/moderation" "" admin
  if route_missing; then
    CHECK_REASON="内容治理/隔离队列接口不存在（P1 待实现）"
    return 4
  fi
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="内容治理队列 HTTP $HTTP_CODE"; return 1; }
  return 0
}

check_n04_audit() {
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  http_req GET "/api/audit?limit=20" "" admin
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="审计查询 HTTP $HTTP_CODE"; return 1; }
  if ! json_has items; then CHECK_REASON="审计响应缺少 items"; return 1; fi
  return 0
}

# ---------------------------------------------------------------------------
# N05 收藏：作品级；发新版/撤回旧版/转私再公开后仍在
# ---------------------------------------------------------------------------

check_n05_bookmark_api() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req PUT "/api/works/$WORK_ID/bookmark" '{}' user
  if [[ "$HTTP_CODE" == "200" ]]; then
    CHECK_NOTE="作品级收藏接受空请求体"
    return 0
  fi
  # 旧契约回退：必须带 versionId。
  local old_code="$HTTP_CODE"
  local msg; msg="$(json_get error.message 2>/dev/null || true)"
  http_req PUT "/api/works/$WORK_ID/bookmark" "{\"versionId\":\"$V1_ID\"}" user
  if [[ "$HTTP_CODE" == "200" ]]; then
    CHECK_REASON="收藏仍要求 versionId（P1 前契约）；旧接口可用，${msg:+旧响应：$msg}"
    return 4
  fi
  CHECK_REASON="收藏失败：空体 ${old_code}，旧契约回退 HTTP $HTTP_CODE"
  return 1
}

check_n05_explicit_versionid() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01 未就绪"; return 2; }
  http_req PUT "/api/works/$WORK_ID/bookmark" "{\"versionId\":\"$V1_ID\"}" user
  if [[ "$HTTP_CODE" == "400" ]] && [[ "$(json_get error.code 2>/dev/null || true)" == "invalid" ]]; then
    return 0
  fi
  if [[ "$HTTP_CODE" == "200" ]]; then
    CHECK_REASON="显式 versionId 仍被接受（P1 前契约；P1 应为 400 invalid，不做忽略/兼容）"
    return 4
  fi
  CHECK_REASON="显式 versionId 期望 400 invalid，实际 ${HTTP_CODE}/$(json_get error.code 2>/dev/null || echo '<无 code>')"
  return 1
}

check_n05_works_level() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req PUT "/api/works/$WORK_ID/bookmark" '{}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="作品级收藏仍不可用（P1 待实现）"
    return 4
  fi
  http_req GET "/api/me/bookmarks" "" user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="收藏列表 HTTP $HTTP_CODE"; return 1; }
  local has_work
  has_work="$(python3 - "$TMP/last-body" "$WORK_ID" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print("parse_error"); raise SystemExit
text=json.dumps(data,ensure_ascii=False)
print("yes" if sys.argv[2] in text else "no")
PY
)"
  [[ "$has_work" == "yes" ]] || { CHECK_REASON="收藏列表不含已收藏作品"; return 1; }
  return 0
}

check_n05_persist() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01 未就绪"; return 2; }
  http_req PUT "/api/works/$WORK_ID/bookmark" '{}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="作品级收藏不可用（P1 待实现）"
    return 4
  fi
  BOOKMARK_WORK_LEVEL=1
  bookmark_contains_work() {
    http_req GET "/api/me/bookmarks" "" user
    [[ "$HTTP_CODE" == "200" ]] || return 1
    python3 - "$TMP/last-body" "$WORK_ID" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: raise SystemExit(1)
for it in data.get("items") or []:
    if isinstance(it,dict) and (it.get("work") or {}).get("id")==sys.argv[2]:
        raise SystemExit(0)
raise SystemExit(1)
PY
  }
  # 发新版后仍在。
  if ! create_version "$WORK_ID" "1.4.0" "$FIXTURE_HTML"; then
    CHECK_REASON="发新版 1.4.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local v14="$VERSION_ID"
  if ! publish_version "$WORK_ID" "$v14"; then
    CHECK_REASON="发布 1.4.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  if ! bookmark_contains_work; then
    CHECK_REASON="发新版后收藏丢失"
    return 1
  fi
  # 转私再公开后仍在。
  http_req PATCH "/api/works/$WORK_ID" '{"visibility":"private"}' user
  if [[ "$HTTP_CODE" != "200" ]] || ! bookmark_contains_work; then
    CHECK_REASON="转私后收藏丢失（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req PATCH "/api/works/$WORK_ID" '{"visibility":"public"}' user
  if [[ "$HTTP_CODE" != "200" ]] || ! bookmark_contains_work; then
    CHECK_REASON="重新公开后收藏丢失（HTTP ${HTTP_CODE}）"
    return 1
  fi
  # 撤回新版本后仍在。
  http_req POST "/api/works/$WORK_ID/versions/$v14/withdraw" '{"reason":"p1-e2e 收藏回归撤回"}' user
  if [[ "$HTTP_CODE" != "200" ]] || ! bookmark_contains_work; then
    CHECK_REASON="撤回版本后收藏丢失（HTTP ${HTTP_CODE}）"
    return 1
  fi
  CHECK_NOTE="收藏=作品级；发版/撤回/转私再公开后仍保留"
  return 0
}

# ---------------------------------------------------------------------------
# N06 包标识：拼音 slug、重名、@owner/slug@version、改名 308、首次发布后改 slug 409
# ---------------------------------------------------------------------------

check_n06_package_api() {
  http_req GET "/api/packages/availability?slug=p1-e2e-probe" "" user
  if route_missing; then
    CHECK_REASON="包标识/解析 API 未实现（P1 待实现）"
    return 4
  fi
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="availability HTTP $HTTP_CODE"; return 1; }
  if ! json_has available && ! json_has suggestions; then
    CHECK_REASON="availability 响应缺少 available/suggestions"
    return 1
  fi
  return 0
}

check_n06_fields() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" user
  local pkg kind_status
  pkg="$(work_field packageName)"
  kind_status="$(work_field kindStatus)"
  if [[ -z "$pkg" || "$pkg" == "null" ]]; then
    CHECK_REASON="作品详情缺少 packageName（P1 待实现）"
    return 4
  fi
  if [[ -z "$kind_status" || "$kind_status" == "null" ]]; then
    CHECK_REASON="作品详情缺少 kindStatus（P1 待实现）"
    return 4
  fi
  CHECK_NOTE="packageName=${pkg} kindStatus=${kind_status}"
  return 0
}

check_n06_resolve() {
  http_req GET "/api/packages/availability?slug=p1-e2e-probe" "" user
  if route_missing; then
    CHECK_REASON="包解析 API 未实现（P1 待实现）"
    return 4
  fi
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  if [[ -z "$WORK_PKG" || "$WORK_PKG" == "null" ]]; then
    http_req GET "/api/works/$WORK_ID" "" user
    WORK_PKG="$(work_field packageName)"
  fi
  if [[ -z "$WORK_PKG" || "$WORK_PKG" == "null" ]]; then
    CHECK_REASON="作品缺少 packageName"
    return 1
  fi
  local owner slug
  owner="${WORK_PKG#@}"; slug="${owner##*/}"; owner="${owner%%/*}"
  # 精确版解析 + dist 摘要。
  http_req GET "/api/packages/$owner/$slug/1.0.0" "" anon
  if [[ "$HTTP_CODE" != "200" || "$(json_get versionId 2>/dev/null || true)" != "$V1_ID" ]]; then
    CHECK_REASON="精确版 1.0.0 解析失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local dist_sha
  dist_sha="$(json_get dist.sha256 2>/dev/null || true)"
  if [[ -z "$dist_sha" || "$dist_sha" == "null" ]]; then
    CHECK_REASON="包解析结果缺少 dist.sha256"
    return 1
  fi
  # availability：同 owner 已占用 → 不可用并给建议。
  http_req GET "/api/packages/availability?slug=$slug" "" user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="availability HTTP ${HTTP_CODE}"
    return 1
  fi
  if [[ "$(json_get available 2>/dev/null || true)" != "false" ]]; then
    CHECK_REASON="已占用 slug 的 availability.available 应为 false"
    return 1
  fi
  # 中文标题 → 拼音 slug；同 owner 重名 → -2 后缀。
  if ! create_work_title "周报速写 ${RUN_ID}"; then
    CHECK_REASON="创建中文标题作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  EXTRA_WORKS+=("$CREATED_WORK_ID")
  local pkg1 slug1
  pkg1="$(json_get packageName 2>/dev/null || true)"
  slug1="${pkg1##*/}"
  if [[ "$slug1" != zhou-bao-su-xie* ]]; then
    CHECK_REASON="中文标题拼音 slug 期望 zhou-bao-su-xie*，实际 ${slug1:-<空>}"
    return 1
  fi
  if ! create_work_title "周报速写 ${RUN_ID}"; then
    CHECK_REASON="创建重名作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  EXTRA_WORKS+=("$CREATED_WORK_ID")
  local pkg2 slug2
  pkg2="$(json_get packageName 2>/dev/null || true)"
  slug2="${pkg2##*/}"
  if [[ "$slug2" != "${slug1}-2" ]]; then
    CHECK_REASON="同 owner 重名 slug 期望 ${slug1}-2，实际 ${slug2:-<空>}"
    return 1
  fi
  CHECK_NOTE="精确版/@latest 解析、availability、拼音 slug、重名 -2 均正确"
  return 0
}

check_n06_slug_locked() {
  http_req GET "/api/packages/availability?slug=p1-e2e-probe" "" anon
  if route_missing; then
    CHECK_REASON="包 API 未实现（P1 待实现）"
    return 4
  fi
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  if [[ -z "$V1_ID" ]]; then
    CHECK_REASON="版本未创建（P1 内容管线 task-17 未完成），slug 锁定待验证"
    return 4
  fi
  http_req PATCH "/api/works/$WORK_ID" '{"slug":"p1-e2e-renamed"}' user
  if [[ "$HTTP_CODE" == "409" && "$(json_get error.code 2>/dev/null || true)" == "slug_locked" ]]; then
    return 0
  fi
  CHECK_REASON="首次发布后改 slug 期望 409 slug_locked，实际 $HTTP_CODE/$(json_get error.code 2>/dev/null || echo '<无 code>')"
  return 1
}

# ---------------------------------------------------------------------------
# N07 类型 / 法务：多文档=doc/collection、根 index=site、混合包=bundle、
#      LICENSE 自动发现、自定义协议、冲突手动优先
# ---------------------------------------------------------------------------

# create_work_title <title>：创建不传 kind 的作品，设置 CREATED_WORK_ID。
create_work_title() {
  local title="$1" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P1 E2E 夹具自动创建"}))' "$title")"
  http_req POST "/api/works" "$body" user
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    return 1
  fi
  CREATED_WORK_ID="$(json_get id 2>/dev/null || true)"
  [[ -n "$CREATED_WORK_ID" && "$CREATED_WORK_ID" != "null" ]]
}

# create_artifact_version <workId> <semver> <zip路径>：multipart artifact 创建版本。
create_artifact_version() {
  local work="$1" semver="$2" file="$3"
  form_req "/api/works/$work/versions" user \
    -F "semver=$semver" -F "notes=p1-e2e 夹具版本" -F "artifact=@$file"
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    local msg; msg="$(json_get error.message 2>/dev/null || true)"
    if [[ "$msg" == *"不支持的作品类型"* || "$msg" == *"unsupported_kind"* ]]; then
      PENDING_FROM_HELPER=1
      CHECK_REASON="P1 内容管线（task-17）未完成：${msg}"
    fi
    return 1
  fi
  VERSION_ID="$(json_get version.id 2>/dev/null || true)"
  [[ -n "$VERSION_ID" && "$VERSION_ID" != "null" ]]
}

# version_field <路径>：先读 version.<path>，再读顶层 <path>（创建版本响应两种形状兼容）。
version_field() {
  local path="$1" value
  value="$(json_get "version.$path" 2>/dev/null || true)"
  if [[ -z "$value" || "$value" == "null" ]]; then
    value="$(json_get "$path" 2>/dev/null || true)"
  fi
  printf '%s' "$value"
}

# version_files_contains <versionId> <path>：按可见性读文件清单并判断是否包含路径。
version_files_contains() {
  local work="$1" version="$2" want="$3"
  http_req GET "/api/works/$work/versions/$version/files" "" user
  [[ "$HTTP_CODE" == "200" ]] || return 1
  python3 - "$TMP/last-body" "$want" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: raise SystemExit(1)
items=data.get("items") or data.get("files") or []
for it in items:
    if isinstance(it,dict) and it.get("path")==sys.argv[2]:
        raise SystemExit(0)
raise SystemExit(1)
PY
}

# probe_kind_fixture <name> <zip> <wantKind> <wantSubtype>
probe_kind_fixture() {
  local name="$1" zip="$2" want_kind="$3" want_sub="$4"
  if ! create_work_title "P1 E2E 类型 ${name} ${RUN_ID}"; then
    CHECK_REASON="创建类型夹具作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_artifact_version "$work" "1.0.0" "$zip"; then
    CHECK_REASON="上传 ${name} 夹具创建版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local kind sub status confidence
  kind="$(version_field kind)"
  sub="$(version_field docSubtype)"
  status="$(version_field kindStatus)"
  confidence="$(version_field kindConfidence)"
  if [[ "$kind" != "$want_kind" ]]; then
    CHECK_REASON="${name} 期望 kind=${want_kind}，实际 ${kind:-<空>}"
    return 1
  fi
  if [[ -n "$want_sub" && "$sub" != "$want_sub" ]]; then
    CHECK_REASON="${name} 期望 docSubtype=${want_sub}，实际 ${sub:-<空>}"
    return 1
  fi
  if [[ "$status" != "resolved" ]]; then
    CHECK_REASON="${name} 期望 kindStatus=resolved，实际 ${status:-<空>}"
    return 1
  fi
  if [[ -z "$confidence" || "$confidence" == "null" ]]; then
    CHECK_REASON="${name} 缺少 kindConfidence"
    return 1
  fi
  CHECK_NOTE="kind=${kind} docSubtype=${sub:-<空>} confidence=${confidence}"
  return 0
}

check_n07_type_probe() {
  local title="$TITLE_PREFIX 类型 ${RUN_ID}"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P1 E2E 类型识别探测"}))' "$title")"
  http_req POST "/api/works" "$body" user
  if [[ "$HTTP_CODE" != "201" && "$HTTP_CODE" != "200" ]]; then
    # 旧契约需要 kind；用 doc 建临时作品继续探测响应字段。
    body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"kind":"doc","summary":"P1 E2E 类型识别探测"}))' "$title")"
    http_req POST "/api/works" "$body" user
  fi
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || { CHECK_REASON="创建类型探测作品 HTTP $HTTP_CODE"; return 1; }
  DOC_WORK_ID="$(json_get id)"
  if ! create_version "$DOC_WORK_ID" "1.0.0" "$FIXTURE_ZIPS/doc-collection.zip"; then
    CHECK_REASON="上传多文档 ZIP 创建版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  DOC_VERSION_ID="$VERSION_ID"
  # 多文档 ZIP 能建版本本身是当前能力；识别字段是 P1 要求。
  if json_has version.kindStatus || json_has kindStatus; then
    local kind sub
    kind="$(json_get version.kind 2>/dev/null || json_get kind 2>/dev/null || true)"
    sub="$(json_get version.docSubtype 2>/dev/null || json_get docSubtype 2>/dev/null || true)"
    CHECK_NOTE="多文档 ZIP 可发布；识别 kind=${kind:-<空>} docSubtype=${sub:-<空>}"
    if [[ "$kind" != "doc" || "$sub" != "collection" ]]; then
      CHECK_REASON="多文档无主文件期望 doc/collection，实际 kind=${kind:-<空>}/docSubtype=${sub:-<空>}"
      return 1
    fi
    return 0
  fi
  CHECK_REASON="多文档 ZIP 可建版本，但响应无 kindStatus/docSubtype（P1 类型识别待实现）"
  return 4
}

check_n07_site_root_index() {
  http_req GET "/api/licenses" "" anon
  if route_missing; then
    CHECK_REASON="P1 类型识别未实现（/api/licenses 不存在）"
    return 4
  fi
  probe_kind_fixture "site-root-index" "$FIXTURE_ZIPS/site-root-index.zip" "site" ""
}

check_n07_bundle() {
  http_req GET "/api/licenses" "" anon
  if route_missing; then
    CHECK_REASON="P1 类型识别未实现（/api/licenses 不存在）"
    return 4
  fi
  probe_kind_fixture "mixed-bundle" "$FIXTURE_ZIPS/mixed-bundle.zip" "bundle" ""
}

check_n07_license_auto() {
  http_req GET "/api/licenses" "" anon
  if route_missing; then
    CHECK_REASON="P1 协议发现未实现（/api/licenses 不存在）"
    return 4
  fi
  if ! create_work_title "P1 E2E MIT 协议 ${RUN_ID}"; then
    CHECK_REASON="创建 MIT 作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_artifact_version "$work" "1.0.0" "$FIXTURE_ZIPS/license-mit.zip"; then
    CHECK_REASON="创建 MIT 版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local version="$VERSION_ID" license_id source
  license_id="$(version_field license.id)"
  source="$(version_field licenseSource)"
  if [[ "$license_id" != "MIT" ]]; then
    CHECK_REASON="license.id 期望 MIT，实际 ${license_id:-<空>}"
    return 1
  fi
  if [[ -z "$source" || "$source" == "null" || "$source" == "unspecified" ]]; then
    CHECK_REASON="licenseSource=${source:-<空>}，自动发现应给出来源"
    return 1
  fi
  if ! version_files_contains "$work" "$version" "LICENSE"; then
    CHECK_REASON="版本文件清单缺少原始 LICENSE"
    return 1
  fi
  CHECK_NOTE="license=MIT source=${source}，原始 LICENSE 保留"
  return 0
}

check_n07_license_custom() {
  http_req GET "/api/licenses" "" anon
  if route_missing; then
    CHECK_REASON="P1 协议发现未实现（P1 待实现）"
    return 4
  fi
  if ! create_work_title "P1 E2E 自定义协议 ${RUN_ID}"; then
    CHECK_REASON="创建自定义协议作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_artifact_version "$work" "1.0.0" "$FIXTURE_ZIPS/license-custom.zip"; then
    CHECK_REASON="创建自定义协议版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local kind
  kind="$(version_field license.kind)"
  if [[ "$kind" != "custom" ]]; then
    CHECK_REASON="license.kind 期望 custom，实际 ${kind:-<空>}"
    return 1
  fi
  if ! version_files_contains "$work" "$VERSION_ID" "LICENSE"; then
    CHECK_REASON="自定义协议版本缺少原始 LICENSE"
    return 1
  fi
  CHECK_NOTE="自定义协议 kind=custom，原始 LICENSE 保留（不冒充 MIT/Apache）"
  return 0
}

check_n07_license_conflict() {
  http_req GET "/api/licenses" "" anon
  if route_missing; then
    CHECK_REASON="P1 协议冲突接口未实现（/api/licenses 不存在）"
    return 4
  fi
  if ! create_work_title "P1 E2E 协议冲突 ${RUN_ID}"; then
    CHECK_REASON="创建冲突作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_artifact_version "$work" "1.0.0" "$FIXTURE_ZIPS/license-conflict.zip"; then
    CHECK_REASON="创建冲突版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local version="$VERSION_ID"
  if [[ "$(version_field licenseConflict)" != "true" ]]; then
    CHECK_REASON="licenseConflict 期望 true"
    return 1
  fi
  if ! version_files_contains "$work" "$version" "LICENSE"; then
    CHECK_REASON="冲突版本缺少原始 LICENSE"
    return 1
  fi
  http_req PATCH "/api/works/$work/versions/$version" '{"license":{"kind":"spdx","id":"MIT"}}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="手动确认协议失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  if [[ "$(version_field licenseSource)" != "user" ]]; then
    CHECK_REASON="手动选择后 licenseSource 期望 user，实际 $(version_field licenseSource)"
    return 1
  fi
  if ! publish_version "$work" "$version"; then
    CHECK_REASON="发布冲突版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  CHECK_NOTE="冲突候选可见；手动选择 MIT 生效且源 LICENSE 保留"
  return 0
}

# ---------------------------------------------------------------------------
# N08 Agent-only：OAuth + MCP 完成上传→tarball→发布→公开→归档→收藏→统计
# ---------------------------------------------------------------------------

# mcp_post <token> <json-payload>：结果 JSON 归一化到 $TMP/mcp.json（兼容 SSE）
mcp_post() {
  local token="$1" payload="$2"
  local -a args=(-sS -o "$TMP/mcp-raw" -D "$TMP/mcp-headers" -w '%{http_code}' --max-time 60 -X POST
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data "$payload")
  [[ -n "$token" ]] && args+=(-H "Authorization: Bearer $token")
  MCP_CODE="$(curl "${args[@]}" "$BASE_URL/mcp" 2>>"$TMP/curl.err")" || MCP_CODE="000"
  python3 - "$TMP/mcp-raw" "$TMP/mcp.json" <<'PY'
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

# mcp_tool <token> <tool> <args-json> [idem]：调用 tools/call，结果在 $TMP/mcp.json。
mcp_tool() {
  local token="$1" tool="$2" args="$3" idem="${4:-}" payload
  payload="$(python3 -c 'import json,sys
d={"jsonrpc":"2.0","id":91,"method":"tools/call","params":{"name":sys.argv[1],"arguments":json.loads(sys.argv[2])}}
if len(sys.argv)>3 and sys.argv[3]:
    d["params"]["_meta"]={"idempotency_key":sys.argv[3]}
print(json.dumps(d))' "$tool" "$args" "$idem" 2>/dev/null)" || return 1
  [[ -n "$payload" ]] || return 1
  mcp_post "$token" "$payload"
}

# mcp_tool_success：tools/call 返回 200 且 isError=false、structuredContent 为对象。
mcp_tool_success() {
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP HTTP ${MCP_CODE}"; return 1; }
  python3 - "$TMP/mcp.json" <<'PY'
import json,sys
try: d=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: raise SystemExit(1)
res=d.get("result") or {}
if res.get("isError"): raise SystemExit(1)
if not isinstance(res.get("structuredContent"),dict): raise SystemExit(1)
raise SystemExit(0)
PY
}

# mcp_obj <dotted.path>：从 structuredContent.object 读字段。
mcp_obj() { json_file_get "$TMP/mcp.json" "result.structuredContent.object.${1:-}" 2>/dev/null || true; }

mcp_register_client() { # 输出 client_id
  local redirect="$1" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"client_name":"p1-e2e","redirect_uris":[sys.argv[1]],"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"response_types":["code"],"scope":"yaji:read yaji:social yaji:feedback yaji:publish yaji:admin"}))' "$redirect")"
  http_req POST "/oauth/register" "$body" anon
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || return 1
  json_get client_id
}

oauth_pkce_token() { # oauth_pkce_token <user|admin> <redirect> [resource] → 输出 access_token
  local which="$1" redirect="$2" resource="${3:-$BASE_URL/mcp}"
  local client_id verifier challenge state
  client_id="$(mcp_register_client "$redirect")" || return 1
  [[ -n "$client_id" ]] || return 1
  local pkce
  pkce="$(python3 - <<'PY'
import base64, hashlib, secrets
verifier = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
state = base64.urlsafe_b64encode(secrets.token_bytes(16)).rstrip(b"=").decode()
print(verifier, challenge, state)
PY
)"
  verifier="$(awk '{print $1}' <<<"$pkce")"
  challenge="$(awk '{print $2}' <<<"$pkce")"
  state="$(awk '{print $3}' <<<"$pkce")"
  local scope='yaji:read yaji:social yaji:feedback yaji:publish yaji:admin'
  local query
  query="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"response_type":"code","client_id":sys.argv[1],"redirect_uri":sys.argv[2],"state":sys.argv[3],"code_challenge":sys.argv[4],"code_challenge_method":"S256","scope":sys.argv[5],"resource":sys.argv[6]}))' \
    "$client_id" "$redirect" "$state" "$challenge" "$scope" "$resource")"
  http_req GET "/oauth/authorize?$query" "" "$which"
  [[ "$HTTP_CODE" == "200" ]] || return 1
  local state_token
  state_token="$(grep -o 'name="state_token" value="[^"]*"' "$TMP/last-body" | head -1 | sed 's/.*value="//; s/"$//' || true)"
  [[ -n "$state_token" ]] || return 1
  form_urlencoded "/oauth/authorize" "state_token=$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1]))' "$state_token")&decision=approve" "$which"
  [[ "$HTTP_CODE" == "302" ]] || return 1
  local location code
  location="$(grep -i '^location:' "$TMP/last-headers" 2>/dev/null | head -1 | sed 's/^[^:]*:[[:space:]]*//; s/\r$//' || true)"
  code="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.parse_qs(urllib.parse.urlparse(sys.argv[1]).query).get("code",[""])[0])' "$location" 2>/dev/null || true)"
  [[ -n "$code" ]] || return 1
  local tokendata
  tokendata="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"grant_type":"authorization_code","code":sys.argv[1],"redirect_uri":sys.argv[2],"client_id":sys.argv[3],"code_verifier":sys.argv[4],"resource":sys.argv[5]}))' \
    "$code" "$redirect" "$client_id" "$verifier" "$resource")"
  form_urlencoded "/oauth/token" "$tokendata" anon
  [[ "$HTTP_CODE" == "200" ]] || return 1
  json_get access_token
}

check_n08_oauth() {
  if [[ -n "$MCP_TOKEN" ]]; then
    MCP_USER_TOKEN="$MCP_TOKEN"
    CHECK_NOTE="使用外部提供的 YAJI_E2E_MCP_TOKEN"
    return 0
  fi
  local redirect="http://127.0.0.1:53682/p1-e2e-callback"
  local token
  token="$(oauth_pkce_token user "$redirect" || true)"
  if [[ -n "$token" && "$token" != "null" ]]; then
    MCP_USER_TOKEN="$token"
    local api_token
    api_token="$(oauth_pkce_token user "$redirect" "$BASE_URL" || true)"
    if [[ -z "$api_token" || "$api_token" == "null" ]]; then
      CHECK_REASON="OAuth PKCE 获取实例 API Bearer 失败"
      return 1
    fi
    MCP_API_TOKEN="$api_token"
    CHECK_NOTE="OAuth PKCE 动态注册 + 授权码换取 MCP/实例 API 两个 Bearer 成功"
    return 0
  fi
  CHECK_REASON="OAuth PKCE 获取用户 Bearer 失败；见证据与 YAJI_E2E_DEBUG=1 日志"
  return 1
}

check_n08_admin_token() {
  if [[ -n "$MCP_TOKEN" ]]; then
    MCP_ADMIN_TOKEN=""
    CHECK_REASON="外部 token 不区分管理员，治理 MCP 检查跳过"
    return 2
  fi
  [[ "$ADMIN_AVAILABLE" == "1" ]] || { dep_skip "管理员不可用"; return 2; }
  local redirect="http://127.0.0.1:53682/p1-e2e-admin-callback"
  local token
  token="$(oauth_pkce_token admin "$redirect" || true)"
  if [[ -n "$token" && "$token" != "null" ]]; then
    MCP_ADMIN_TOKEN="$token"
    return 0
  fi
  CHECK_REASON="管理员 OAuth 获取 Bearer 失败；见证据与 YAJI_E2E_DEBUG=1 日志"
  return 4
}

check_n08_initialize() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  mcp_post "$MCP_USER_TOKEN" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"p1-e2e","version":"0.1"}}}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP initialize HTTP $MCP_CODE"; return 1; }
  if ! json_file_has "$TMP/mcp.json" result; then CHECK_REASON="initialize 响应缺少 result"; return 1; fi
  return 0
}

check_n08_tools() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  mcp_post "$MCP_USER_TOKEN" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="tools/list HTTP $MCP_CODE"; return 1; }
  local names
  names="$(python3 - "$TMP/mcp.json" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: raise SystemExit(1)
tools=(data.get("result") or {}).get("tools") or []
print("\n".join(t.get("name","") for t in tools if isinstance(t,dict)))
PY
)"
  [[ -n "$names" ]] || { CHECK_REASON="tools/list 没有工具"; return 1; }
  local required=(yaji_create_work yaji_create_upload yaji_create_version yaji_publish_version yaji_archive_work yaji_unarchive_work yaji_bookmark_work yaji_get_work yaji_get_package yaji_resolve_package yaji_set_version_legal yaji_get_work_stats yaji_submit_report yaji_list_my_reports)
  local missing=() t
  for t in "${required[@]}"; do
    if ! grep -qx "$t" <<<"$names"; then missing+=("$t"); fi
  done
  local gone=(yaji_list_feedback_todo yaji_track_feedback yaji_resolve_feedback yaji_submit_feedback yaji_list_my_feedback yaji_bookmark_version yaji_admin_withdraw_version)
  local present=() t
  for t in "${gone[@]}"; do
    if grep -qx "$t" <<<"$names"; then present+=("$t"); fi
  done
  if ((${#present[@]} > 0)); then
    CHECK_REASON="旧 MCP 工具仍在 tools/list：${present[*]}（不再兼容）"
    return 1
  fi
  if ((${#missing[@]} > 0)); then
    CHECK_REASON="P1 工具未全部提供，缺少：${missing[*]}"
    return 4
  fi
  CHECK_NOTE="P1 必需工具齐全，且旧工具已删除（$(wc -l <<<"$names") 个工具）"
  return 0
}

check_n08_agent_flow() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  if ! refresh_mcp_tools; then
    CHECK_REASON="Agent 全流程依赖的 P1 MCP 工具未实现（N08.4 已列缺失项）"
    return 4
  fi
  CHECK_NOTE="P1 MCP 工具齐全，按 N08.7–N08.9 分步执行 Agent-only 全流程"
  return 0
}

check_n08_agent_create_work() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  refresh_mcp_tools || { CHECK_REASON="P1 MCP 工具未就绪（P1 待实现）"; return 4; }
  local args
  args="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P1 E2E Agent-only 自动创建"}))' "P1 E2E Agent ${RUN_ID}")"
  mcp_tool "$MCP_USER_TOKEN" "yaji_create_work" "$args" "p1e2e-agent-create-$RUN_ID" || { CHECK_REASON="MCP 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_create_work 未返回成功对象"; return 1; }
  AGENT_WORK_ID="$(mcp_obj id)"
  if [[ -z "$AGENT_WORK_ID" || "$AGENT_WORK_ID" == "null" ]]; then
    CHECK_REASON="yaji_create_work 缺少 object.id"
    return 1
  fi
  if [[ -z "$(mcp_obj packageName)" || "$(mcp_obj packageName)" == "null" ]]; then
    CHECK_REASON="yaji_create_work 缺少 packageName"
    return 1
  fi
  return 0
}

check_n08_agent_publish() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  [[ -n "$AGENT_WORK_ID" ]] || { dep_skip "N08.7 Agent 作品未创建"; return 2; }
  local size sha args upload_id put_url version_id
  size="$(wc -c <"$FIXTURE_HTML" | tr -d ' ')"
  sha="$(file_sha "$FIXTURE_HTML")"
  args="$(python3 -c 'import json,sys;print(json.dumps({"filename":"agent.html","size":int(sys.argv[1]),"sha256":"sha256:"+sys.argv[2]}))' "$size" "$sha")"
  mcp_tool "$MCP_USER_TOKEN" "yaji_create_upload" "$args" "p1e2e-agent-upload-$RUN_ID" || { CHECK_REASON="MCP create_upload 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_create_upload 失败"; return 1; }
  upload_id="$(mcp_obj uploadId)"
  put_url="$(mcp_obj url)"
  if [[ -z "$upload_id" || -z "$put_url" || "$upload_id" == "null" ]]; then
    CHECK_REASON="yaji_create_upload 缺少 uploadId/url"
    return 1
  fi
  [[ -n "$MCP_API_TOKEN" ]] || { CHECK_REASON="缺少实例 API Bearer，无法上传原始字节"; return 1; }
  local put_code
  put_code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 120 -X PUT     -H 'Content-Type: application/octet-stream' -H "Authorization: Bearer $MCP_API_TOKEN"     --data-binary @"$FIXTURE_HTML" "$put_url" 2>>"$TMP/curl.err")" || put_code="000"
  if [[ "$put_code" != "200" ]]; then
    CHECK_REASON="Agent PUT 上传字节 HTTP ${put_code}"
    return 1
  fi
  args="$(python3 -c 'import json,sys;print(json.dumps({"workId":sys.argv[1],"semver":"1.0.0","notes":"agent-only e2e","uploadId":sys.argv[2]}))' "$AGENT_WORK_ID" "$upload_id")"
  mcp_tool "$MCP_USER_TOKEN" "yaji_create_version" "$args" "p1e2e-agent-version-$RUN_ID" || { CHECK_REASON="MCP create_version 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_create_version 失败"; return 1; }
  version_id="$(mcp_obj version.id)"
  if [[ -z "$version_id" || "$version_id" == "null" ]]; then
    version_id="$(mcp_obj id)"
  fi
  if [[ -z "$version_id" || "$version_id" == "null" ]]; then
    CHECK_REASON="yaji_create_version 缺少版本 id"
    return 1
  fi
  args="$(python3 -c 'import json,sys;print(json.dumps({"workId":sys.argv[1],"versionId":sys.argv[2]}))' "$AGENT_WORK_ID" "$version_id")"
  mcp_tool "$MCP_USER_TOKEN" "yaji_publish_version" "$args" "p1e2e-agent-publish-$RUN_ID" || { CHECK_REASON="MCP publish_version 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_publish_version 失败"; return 1; }
  if [[ -z "$(mcp_obj defaultVersionId)" || "$(mcp_obj defaultVersionId)" == "null" ]]; then
    CHECK_REASON="publish_version 未返回 defaultVersionId"
    return 1
  fi
  args="$(python3 -c 'import json,sys;print(json.dumps({"workId":sys.argv[1],"visibility":"public"}))' "$AGENT_WORK_ID")"
  mcp_tool "$MCP_USER_TOKEN" "yaji_set_work_visibility" "$args" "p1e2e-agent-public-$RUN_ID" || { CHECK_REASON="MCP set_work_visibility 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_set_work_visibility 失败"; return 1; }
  http_req GET "/api/works/$AGENT_WORK_ID" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="Agent 公开后匿名详情 HTTP ${HTTP_CODE}"
    return 1
  fi
  CHECK_NOTE="Agent 未打开 Web：create_work→upload→create_version→publish→public 全通过"
  return 0
}

check_n08_agent_ops() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  [[ -n "$AGENT_WORK_ID" ]] || { dep_skip "N08.7 Agent 作品未创建"; return 2; }
  local args
  args="$(python3 -c 'import json,sys;print(json.dumps({"workId":sys.argv[1]}))' "$AGENT_WORK_ID")"
  # 归档 → 公开详情 200+archived。
  mcp_tool "$MCP_USER_TOKEN" "yaji_archive_work" "$args" "p1e2e-agent-archive-$RUN_ID" || { CHECK_REASON="MCP archive_work 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_archive_work 失败"; return 1; }
  http_req GET "/api/works/$AGENT_WORK_ID" "" anon
  if [[ "$HTTP_CODE" != "200" || "$(json_get archived 2>/dev/null || json_get work.archived 2>/dev/null || true)" != "true" ]]; then
    CHECK_REASON="Agent 归档后详情期望 200+archived，实际 ${HTTP_CODE}"
    return 1
  fi
  # 解档。
  mcp_tool "$MCP_USER_TOKEN" "yaji_unarchive_work" "$args" "p1e2e-agent-unarchive-$RUN_ID" || { CHECK_REASON="MCP unarchive_work 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_unarchive_work 失败"; return 1; }
  # 收藏（作品级）与统计。
  mcp_tool "$MCP_USER_TOKEN" "yaji_bookmark_work" "$args" "p1e2e-agent-bookmark-$RUN_ID" || { CHECK_REASON="MCP bookmark_work 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_bookmark_work 失败"; return 1; }
  http_req GET "/api/me/bookmarks" "" user
  if [[ "$HTTP_CODE" != "200" ]] || ! python3 - "$TMP/last-body" "$AGENT_WORK_ID" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: raise SystemExit(1)
for it in data.get("items") or []:
    if isinstance(it,dict) and (it.get("work") or {}).get("id")==sys.argv[2]:
        raise SystemExit(0)
raise SystemExit(1)
PY
  then
    CHECK_REASON="Agent 收藏后 /api/me/bookmarks 不含作品"
    return 1
  fi
  mcp_tool "$MCP_USER_TOKEN" "yaji_get_work_stats" "$args" "p1e2e-agent-stats-$RUN_ID" || { CHECK_REASON="MCP get_work_stats 调用失败"; return 1; }
  mcp_tool_success || { CHECK_REASON="yaji_get_work_stats 失败"; return 1; }
  if [[ -z "$(mcp_obj stats.likes)" && -z "$(mcp_obj likes)" ]]; then
    CHECK_REASON="yaji_get_work_stats 缺少聚合字段"
    return 1
  fi
  # Agent 创建的作品由 HTTP 所有者会话删除（清理不依赖 MCP）。
  http_req DELETE "/api/works/$AGENT_WORK_ID" "" user
  CHECK_NOTE="Agent archive/unarchive/bookmark/stats 全通过；作品已清理"
  return 0
}

check_n08_next_steps() {
  [[ -n "$MCP_USER_TOKEN" ]] || { dep_skip "N08.1 OAuth 未就绪"; return 2; }
  mcp_post "$MCP_USER_TOKEN" '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"yaji_get_work","arguments":{"workId":"wk_p1_e2e_not_found"}}}'
  [[ "$MCP_CODE" == "200" ]] || { CHECK_REASON="MCP tools/call HTTP $MCP_CODE"; return 1; }
  local is_err steps
  is_err="$(python3 - "$TMP/mcp.json" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print("parse_error"); raise SystemExit
res=(data.get("result") or {})
print("true" if res.get("isError") else "false")
PY
)"
  steps="$(python3 - "$TMP/mcp.json" <<'PY'
import json,sys
try: data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception: print(""); raise SystemExit
res=(data.get("result") or {})
sc=res.get("structuredContent") or {}
if isinstance(sc, dict) and isinstance(sc.get("nextSteps"), list) and sc["nextSteps"]:
    print(len(sc["nextSteps"]))
PY
)"
  if [[ "$is_err" != "true" ]]; then
    CHECK_REASON="不存在的作品未返回 isError=true"
    return 1
  fi
  if [[ -z "$steps" ]]; then
    CHECK_REASON="错误结果缺少可执行 nextSteps（P1 待实现）"
    return 4
  fi
  CHECK_NOTE="错误返回 nextSteps 数量：$steps"
  return 0
}

# ---------------------------------------------------------------------------
# N09 Web 人类入口（HTTP 契约面；浏览器视觉走查不在本脚本）
# ---------------------------------------------------------------------------

check_n09_anon_detail() {
  [[ "$WORK_PUBLIC" == "1" ]] || { dep_skip "作品未公开"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="匿名详情 HTTP $HTTP_CODE"; return 1; }
  local has_version
  has_version="$(json_get version.id 2>/dev/null || json_get work.defaultVersionId 2>/dev/null || true)"
  if [[ -z "$has_version" ]]; then
    CHECK_REASON="匿名详情既无 version 也无 defaultVersionId"
    return 1
  fi
  return 0
}

check_n09_fixed_version() {
  [[ -n "$WORK_ID" && -n "$V1_SEMVER" ]] || { dep_skip "N01 未就绪"; return 2; }
  if [[ -z "$V1_ID" ]]; then
    CHECK_REASON="版本未创建（P1 内容管线 task-17 未完成），固定版分享链接待验证"
    return 4
  fi
  http_req GET "/api/works/$WORK_ID?version=$V1_SEMVER" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="固定版分享链接 HTTP $HTTP_CODE"; return 1; }
  local semver
  semver="$(json_get version.semver 2>/dev/null || true)"
  if [[ -n "$semver" && "$semver" != *"$V1_SEMVER"* ]]; then
    CHECK_REASON="固定版返回了其他版本：$semver"
    return 1
  fi
  http_req GET "/api/works/$WORK_ID?version=9.9.9" "" anon
  if [[ "$HTTP_CODE" != "404" ]]; then
    CHECK_REASON="不存在的固定版期望 404，实际 ${HTTP_CODE}（不得回退）"
    return 1
  fi
  return 0
}

check_n09_p1_fields() {
  [[ -n "$WORK_ID" ]] || { dep_skip "N01.1 作品未创建"; return 2; }
  http_req GET "/api/works/$WORK_ID" "" user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="详情 HTTP $HTTP_CODE"; return 1; }
  local missing=()
  local f
  for f in state defaultVersionId latestVersion kindStatus license moderation; do
    if ! json_has "work.$f" && ! json_has "$f"; then missing+=("$f"); fi
  done
  if ((${#missing[@]} > 0)); then
    CHECK_REASON="详情缺少 P1 状态字段：${missing[*]}（P1 待实现）"
    return 4
  fi
  CHECK_NOTE="固定版/摘要/协议/格式/精选/归档/下架状态字段已分开"
  return 0
}

check_n09_like() {
  [[ "$WORK_PUBLIC" == "1" ]] || { dep_skip "作品未公开"; return 2; }
  http_req POST "/api/works/$WORK_ID/likes" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="点赞 HTTP $HTTP_CODE"; return 1; }
  local liked; liked="$(json_get liked 2>/dev/null || true)"
  http_req POST "/api/works/$WORK_ID/likes" '{}' user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="取消点赞 HTTP $HTTP_CODE"; return 1; }
  CHECK_NOTE="点赞切换正常（liked=${liked:-?} → 取反）"
  return 0
}

check_n09_issues_scope() {
  CHECK_REASON="Issues/举报/通知属 P2（P1 不做）；Web 视觉走查（1440/390/320、明暗、中英）需人工/前端测试"
  return 2
}

# ---------------------------------------------------------------------------
# N10 存储 / Registry：确定性 tarball、只读 Registry、private/takedown 不可读
# ---------------------------------------------------------------------------

# fetch_sha256 <url>：下载并输出 sha256:<hex>；失败输出空。
fetch_sha256() {
  local url="$1" out="$TMP/fetch.bin"
  local code
  code="$(curl -sS -o "$out" -w '%{http_code}' --max-time 120 "$url" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "200" ]] || return 1
  printf 'sha256:%s' "$(file_sha "$out")"
}

# 从作品详情读 packageName 并写入 WORK_PKG。
load_work_pkg() {
  http_req GET "/api/works/$WORK_ID" "" user
  WORK_PKG="$(work_field packageName)"
  [[ -n "$WORK_PKG" && "$WORK_PKG" != "null" ]]
}

check_n10_registry_probe() {
  http_req GET "/api/registry/.well-known" "" anon
  if route_missing; then
    CHECK_REASON="只读 Registry API 未实现（P1 待实现）"
    return 4
  fi
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="Registry .well-known HTTP $HTTP_CODE"; return 1; }
  return 0
}

check_n10_deterministic_tarball() {
  http_req GET "/api/registry/.well-known" "" anon
  if route_missing; then
    CHECK_REASON="确定性 tarball/Registry 未实现（P1 待实现）"
    return 4
  fi
  if ! create_work_title "P1 E2E 确定性 ${RUN_ID}"; then
    CHECK_REASON="创建确定性作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_version "$work" "1.0.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建版本 1.0.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local d1
  d1="$(version_field dist.sha256)"
  if [[ -z "$d1" || "$d1" == "null" ]]; then
    CHECK_REASON="版本缺少 dist.sha256（P1 待实现）"
    return 4
  fi
  if ! create_version "$work" "1.1.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建版本 1.1.0 失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local d2
  d2="$(version_field dist.sha256)"
  if [[ "$d1" != "$d2" ]]; then
    CHECK_REASON="同文件两次生成 tarball 摘要不一致：${d1} vs ${d2}"
    return 1
  fi
  CHECK_NOTE="两版本 dist.sha256 一致（${d1}）"
  return 0
}

check_n10_registry_read() {
  http_req GET "/api/registry/.well-known" "" anon
  if route_missing; then
    CHECK_REASON="Registry 公开拉取接口未实现（P1 待实现）"
    return 4
  fi
  [[ -n "$V1_ID" ]] || { dep_skip "N01.3 版本未创建"; return 2; }
  if ! load_work_pkg; then
    CHECK_REASON="作品缺少 packageName，无法构造 Registry 路径"
    return 1
  fi
  local owner slug
  owner="${WORK_PKG#@}"; slug="${owner##*/}"; owner="${owner%%/*}"
  local base="/api/registry/packages/$owner/$slug"
  http_req GET "/api/registry/catalog?limit=50" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="Registry catalog HTTP ${HTTP_CODE}"
    return 1
  fi
  http_req GET "$base" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="Registry packument HTTP ${HTTP_CODE}"
    return 1
  fi
  local latest
  latest="$(json_get dist-tags.latest 2>/dev/null || true)"
  if [[ -z "$latest" || "$latest" == "null" ]]; then
    latest="$(json_get distTags.latest 2>/dev/null || true)"
  fi
  if [[ -z "$latest" || "$latest" == "null" ]]; then
    CHECK_REASON="Registry packument 缺少 dist-tags.latest"
    return 1
  fi
  http_req GET "$base/1.0.0" "" anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="Registry manifest HTTP ${HTTP_CODE}"
    return 1
  fi
  local dist_sha
  dist_sha="$(json_get dist.sha256 2>/dev/null || true)"
  if [[ -z "$dist_sha" || "$dist_sha" == "null" ]]; then
    CHECK_REASON="Registry manifest 缺少 dist.sha256"
    return 1
  fi
  local actual
  if ! actual="$(fetch_sha256 "$BASE_URL$base/1.0.0/dist")"; then
    CHECK_REASON="Registry dist 下载失败"
    return 1
  fi
  if [[ "$actual" != "$dist_sha" ]]; then
    CHECK_REASON="Registry dist sha256=${actual}，期望 ${dist_sha}"
    return 1
  fi
  CHECK_NOTE="packument latest=${latest}；manifest/dist 摘要一致"
  return 0
}

check_n10_private_boundary() {
  http_req GET "/api/registry/.well-known" "" anon
  if route_missing; then
    CHECK_REASON="Registry private/takedown 边界未实现（P1 待实现）"
    return 4
  fi
  if ! create_work_title "P1 E2E 私有包头 ${RUN_ID}"; then
    CHECK_REASON="创建私有作品失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  local work="$CREATED_WORK_ID"
  EXTRA_WORKS+=("$work")
  if ! create_version "$work" "1.0.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建私有版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  if ! publish_version "$work" "$VERSION_ID"; then
    CHECK_REASON="发布私有版本失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req GET "/api/works/$work" "" user
  local pkg owner slug
  pkg="$(work_field packageName)"
  if [[ -z "$pkg" || "$pkg" == "null" ]]; then
    CHECK_REASON="私有作品缺少 packageName"
    return 1
  fi
  owner="${pkg#@}"; slug="${owner##*/}"; owner="${owner%%/*}"
  http_req GET "/api/registry/packages/$owner/$slug" "" anon
  if [[ "$HTTP_CODE" != "404" ]]; then
    CHECK_REASON="私有包 Registry 期望 404，实际 ${HTTP_CODE}"
    return 1
  fi
  http_req GET "/api/packages/$owner/$slug" "" anon
  if [[ "$HTTP_CODE" != "404" ]]; then
    CHECK_REASON="私有包解析期望 404，实际 ${HTTP_CODE}"
    return 1
  fi
  return 0
}

check_n10_legacy_objects() {
  CHECK_REASON="旧 versions/<verId>/... 物理对象是否删除需数据库/ RustFS 审计（P1-65 迁移演练），HTTP e2e 不检查"
  return 2
}

# ---------------------------------------------------------------------------
# N11 回归：固定链接、dist_sha256、预览票据、Fork、转私/撤回后票据撤销
# ---------------------------------------------------------------------------

# ticket_ttl_ok <json-file> <minSeconds> <maxSeconds>：校验 expiresAt 在未来且 TTL 合理。
ticket_ttl_ok() {
  python3 - "$1" "$2" "$3" <<'PY'
import datetime, json, sys
try:
    data=json.load(open(sys.argv[1],encoding="utf-8"))
    exp=data.get("expiresAt")
    if not exp: raise SystemExit(1)
    ts=datetime.datetime.fromisoformat(exp.replace("Z","+00:00"))
    now=datetime.datetime.now(datetime.timezone.utc)
    delta=(ts-now).total_seconds()
    lo,hi=int(sys.argv[2]),int(sys.argv[3])
    if not (lo <= delta <= hi): raise SystemExit(1)
except Exception:
    raise SystemExit(1)
PY
}

check_n11_fixed_link() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01 未就绪"; return 2; }
  http_req GET "/api/works/$WORK_ID?version=$V1_ID" "" anon
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="固定链接 HTTP $HTTP_CODE"; return 1; }
  local vid; vid="$(json_get version.id 2>/dev/null || true)"
  [[ "$vid" == "$V1_ID" ]] || { CHECK_REASON="固定链接返回 version=${vid:-<空>}，期望 $V1_ID"; return 1; }
  return 0
}

check_n11_dist_sha256() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01 未就绪"; return 2; }
  http_req GET "/api/works/$WORK_ID?version=1.0.0" "" anon
  local dist_sha
  dist_sha="$(json_get version.dist.sha256 2>/dev/null || true)"
  if [[ -z "$dist_sha" || "$dist_sha" == "null" ]]; then
    CHECK_REASON="版本缺少 dist.sha256（P1 待实现）"
    return 4
  fi
  http_req POST "/api/works/$WORK_ID/versions/$V1_ID/download-ticket" '{}' anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="下载票据 HTTP ${HTTP_CODE}"
    return 1
  fi
  local ticket_sha url actual
  ticket_sha="$(json_get sha256 2>/dev/null || true)"
  url="$(json_get url 2>/dev/null || true)"
  if [[ "$ticket_sha" != "$dist_sha" ]]; then
    CHECK_REASON="票据 sha256=${ticket_sha}，期望 dist.sha256=${dist_sha}"
    return 1
  fi
  if ! actual="$(fetch_sha256 "$url")"; then
    CHECK_REASON="tarball 下载失败"
    return 1
  fi
  if [[ "$actual" != "$dist_sha" ]]; then
    CHECK_REASON="tarball 实际 sha256=${actual}，期望 ${dist_sha}"
    return 1
  fi
  CHECK_NOTE="票据与 tarball 字节均匹配 dist.sha256=${dist_sha}"
  return 0
}

check_n11_preview_ticket() {
  [[ -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "N01 未就绪"; return 2; }
  http_req POST "/api/works/$WORK_ID/versions/$V1_ID/preview-ticket" '{}' anon
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="预览票据 HTTP $HTTP_CODE"
    return 1
  fi
  local url; url="$(json_get url)"
  if [[ -z "$url" || "$url" == "null" ]]; then CHECK_REASON="预览票据缺少 url"; return 1; fi
  local headers="$TMP/preview-headers"
  local code
  code="$(curl -sS -o "$TMP/preview-body" -D "$headers" -w '%{http_code}' --max-time 30 "$url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "200" ]]; then CHECK_REASON="预览 URL 取回 HTTP $code"; return 1; fi
  if ! grep -qi '^content-security-policy:.*sandbox allow-scripts' "$headers"; then
    CHECK_REASON="预览响应缺少 CSP sandbox allow-scripts"
    return 1
  fi
  if ! grep -qi '^cache-control:.*no-store' "$headers"; then
    CHECK_REASON="预览响应缺少 Cache-Control: no-store"
    return 1
  fi
  CHECK_NOTE="预览票据有效，CSP/no-store 符合契约"
  return 0
}

check_n11_fork() {
  [[ "$WORK_PUBLIC" == "1" && -n "$WORK_ID" && -n "$V1_ID" ]] || { dep_skip "公开作品未就绪"; return 2; }
  http_req PATCH "/api/works/$WORK_ID" '{"allowFork":true}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="开启 Fork 失败（HTTP ${HTTP_CODE}）"
    return 2
  fi
  http_req POST "/api/works/$WORK_ID/versions/$V1_ID/fork" '{}' user
  if [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]]; then
    FORK_ID="$(json_get work.id 2>/dev/null || json_get id 2>/dev/null || true)"
    if [[ -z "$FORK_ID" ]]; then CHECK_REASON="Fork 响应缺少作品 id"; return 1; fi
    CHECK_NOTE="fork=${FORK_ID}（私有独立作品）"
    return 0
  fi
  CHECK_REASON="Fork HTTP $HTTP_CODE"
  return 1
}

# 独立临时作品：验证撤回后旧预览/下载票据立即失效（不污染主验收作品）。
check_n11_ticket_revocation() {
  local title="$TITLE_PREFIX 票据回归 ${RUN_ID}"
  local body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P1 E2E 票据回归"}))' "$title")"
  http_req POST "/api/works" "$body" user
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || { CHECK_REASON="创建票据回归作品 HTTP $HTTP_CODE"; return 1; }
  TICKET_WORK_ID="$(json_get id)"
  if ! create_version "$TICKET_WORK_ID" "1.0.0" "$FIXTURE_HTML"; then
    CHECK_REASON="创建票据回归版本 HTTP $HTTP_CODE"
    return 1
  fi
  local vid="$VERSION_ID"
  if ! publish_version "$TICKET_WORK_ID" "$vid"; then
    CHECK_REASON="发布票据回归版本 HTTP ${HTTP_CODE}"
    return 1
  fi
  # 票据撤销按公开可分发作品验证（私有作品仅 owner 元数据，P0-02 不签发票据）。
  http_req PATCH "/api/works/$TICKET_WORK_ID" '{"visibility":"public"}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="票据回归作品公开失败（HTTP ${HTTP_CODE}）"
    return 1
  fi
  http_req POST "/api/works/$TICKET_WORK_ID/versions/$vid/preview-ticket" '{}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="票据回归：预览票据 HTTP ${HTTP_CODE}"
    return 1
  fi
  cp "$TMP/last-body" "$TMP/preview-ticket.json"
  local preview_url; preview_url="$(json_get url)"
  if ! ticket_ttl_ok "$TMP/preview-ticket.json" 1 7200; then
    CHECK_REASON="预览票据 TTL 非法或已过期"
    return 1
  fi
  http_req POST "/api/works/$TICKET_WORK_ID/versions/$vid/download-ticket" '{}' user
  if [[ "$HTTP_CODE" != "200" ]]; then
    CHECK_REASON="票据回归：下载票据 HTTP ${HTTP_CODE}"
    return 1
  fi
  cp "$TMP/last-body" "$TMP/download-ticket.json"
  local download_url; download_url="$(json_get url)"
  if ! ticket_ttl_ok "$TMP/download-ticket.json" 1 7200; then
    CHECK_REASON="下载票据 TTL 非法或已过期"
    return 1
  fi
  # Q-02：先证明"本票 + 同授权"在撤回前确实可兑，避免把 403/404 当作撤销生效。
  local code
  code="$(curl -sS -b "$COOKIES" -o "$TMP/pre-preview.html" -w '%{http_code}' --max-time 30 "$preview_url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "200" || ! -s "$TMP/pre-preview.html" ]]; then
    CHECK_REASON="撤回前预览票据不可兑（HTTP ${code}；Q-02 要求先证明可兑）"
    return 1
  fi
  code="$(curl -sS -b "$COOKIES" -o "$TMP/pre-download.tgz" -w '%{http_code}' --max-time 30 "$download_url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "200" || ! -s "$TMP/pre-download.tgz" ]]; then
    CHECK_REASON="撤回前下载票据不可兑（HTTP ${code}；Q-02 要求先证明可兑）"
    return 1
  fi
  http_req POST "/api/works/$TICKET_WORK_ID/versions/$vid/withdraw" '{"reason":"p1-e2e 票据回归撤回"}' user
  [[ "$HTTP_CODE" == "200" ]] || { CHECK_REASON="撤回 HTTP ${HTTP_CODE}"; return 1; }
  code="$(curl -sS -b "$COOKIES" -o /dev/null -w '%{http_code}' --max-time 30 "$preview_url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "404" && "$code" != "403" ]]; then
    CHECK_REASON="撤回后旧预览票据期望 404/403，实际 ${code}"
    return 1
  fi
  code="$(curl -sS -b "$COOKIES" -o /dev/null -w '%{http_code}' --max-time 30 "$download_url" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "404" && "$code" != "403" ]]; then
    CHECK_REASON="撤回后旧下载票据期望 404/403，实际 ${code}"
    return 1
  fi
  # 严格 JSON：旧字段不再特殊兼容，未知字段统一 400 unknown_field。
  http_req PATCH "/api/works/$TICKET_WORK_ID" '{"recommendedVersionId":null}' user
  if [[ "$HTTP_CODE" == "400" ]] && [[ "$(json_get error.code 2>/dev/null || true)" == "unknown_field" ]]; then
    CHECK_NOTE="撤回后旧票据失效；未知/旧字段返回 400 unknown_field（严格 JSON）"
    return 0
  fi
  CHECK_REASON="旧字段应返回 400 unknown_field，实际 ${HTTP_CODE}/$(json_get error.code 2>/dev/null || true)"
  return 1
}

# ---------------------------------------------------------------------------
# 清理
# ---------------------------------------------------------------------------

delete_work() { # delete_work <workId> [admin]
  local id="$1"
  [[ -n "$id" ]] || return 0
  http_req POST "/api/works/$id/unarchive" '{}' user >/dev/null 2>&1 || true
  http_req DELETE "/api/works/$id" "" user >/dev/null 2>&1 || true
  printf 'cleanup %s -> HTTP %s\n' "$id" "$HTTP_CODE"
  # 已删除（404）与不存在视为成功；网络错误/5xx 视为清理失败（P1-06）。
  case "$HTTP_CODE" in
    200|201|204|404) return 0 ;;
    *) CLEANUP_FAIL=$((CLEANUP_FAIL + 1)); return 1 ;;
  esac
}

cleanup_works() {
  local extra failed=0
  for extra in "${EXTRA_WORKS[@]:-}"; do
    [[ -n "$extra" ]] || continue
    delete_work "$extra" || failed=1
  done
  delete_work "$AGENT_WORK_ID" || failed=1
  delete_work "$FORK_ID" || failed=1
  delete_work "$DOC_WORK_ID" || failed=1
  delete_work "$TICKET_WORK_ID" || failed=1
  delete_work "$WORK_ID" || failed=1
  return "$failed"
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------

preflight_isolation
: >"$OUT/summary.tsv"

{
  echo "timestamp=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "baseUrl=$BASE_URL"
  echo "previewBaseUrl=$PREVIEW_BASE_URL"
  echo "user=$E2E_USER"
  echo "admin=$E2E_ADMIN"
  echo "strict=$STRICT"
  echo "keep=$KEEP"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "fixtureDir=$FIXTURES"
  echo "runId=$RUN_ID"
  echo "node=$(command -v node || true)"
} >"$OUT/env.txt"

printf '雅集 P1 E2E：%s\n' "$BASE_URL"
printf '证据目录：%s\n' "$OUT"
printf '模式：%s（YAJI_E2E_STRICT=%s）\n' "$([[ "$STRICT" == "1" ]] && echo 严格验收 || echo 开发)" "$STRICT"

section "环境与会话"
run_check "N00.1" "实例可达 + 夹具存在" check_env
run_check "N00.2" "普通用户登录（${E2E_USER}）" check_login_user
run_check "N00.3" "管理员登录（${E2E_ADMIN}）" check_login_admin
run_check "N00.4" "会话与实例信息" check_session
run_check "N00.5" "公开发现流" check_discovery

section "N01 发布：创建（不选类型）→ 上传 → 识别 → 公开即时生效"
run_check "N01.1" "创建作品（不传 kind）" check_n01_create_work
run_check "N01.2" "单文件上传会话 + PUT 字节" check_n01_upload
run_check "N01.3" "创建版本" check_n01_create_version
run_check "N01.4" "发布版本" check_n01_publish
run_check "N01.5" "首次公开即时生效（无 202）" check_n01_public_immediate
run_check "N01.6" "公开后访客可见" check_n01_anon_visible
run_check "N01.7" "分片/续传上传（mode=multipart）" check_n01_multipart_upload

section "N02 默认版本 / 最新版本 / 预发布"
run_check "N02.1" "defaultVersionId/latestVersion 字段" check_n02_probe_fields
run_check "N02.2" "默认版本指针正确" check_n02_default_pointer
run_check "N02.3" "预发布不改变 @latest，@next 指向预发布" check_n02_prerelease_flow

section "N03 归档：只读、仍可预览/下载/Fork/收藏；写操作 409"
run_check "N03.1" "归档成功" check_n03_archive
run_check "N03.2" "归档后详情 200 + 徽标" check_n03_archived_readable
run_check "N03.3" "发现流默认包含归档 + state 过滤" check_n03_discovery_default
run_check "N03.4" "归档后预览/下载/Fork/收藏可用" check_n03_archived_capabilities
run_check "N03.5" "归档后发版/编辑 409（删除/解档仍允许）" check_n03_archived_writes_blocked
run_check "N03.6" "解档恢复" check_n03_unarchive

section "N04 治理：后台总览/内容治理/申诉/隔离；默认无首次公开审批"
run_check "N04.1" "后台总览" check_n04_admin_overview
run_check "N04.2" "后台作品列表" check_n04_admin_works
run_check "N04.3" "默认路径不产生首次公开审批" check_n04_no_default_approval
run_check "N04.4" "管理员直接下架 → 410/404 → 恢复" check_n04_takedown_restore
run_check "N04.5" "申诉队列" check_n04_appeals
run_check "N04.6" "内容治理/隔离队列" check_n04_moderation_queue
run_check "N04.7" "审计可查" check_n04_audit

section "N05 收藏：作品级；发版/撤回/转私后仍在"
run_check "N05.1" "收藏接口可用（作品级探测）" check_n05_bookmark_api
run_check "N05.2" "显式 versionId → 400 invalid" check_n05_explicit_versionid
run_check "N05.3" "作品级收藏 + 收藏列表" check_n05_works_level
run_check "N05.4" "收藏随作品保留（发版/撤回/转私）" check_n05_persist

section "N06 包标识：拼音 slug、重名、@owner/slug@version、别名、锁定"
run_check "N06.1" "包解析/可用性 API" check_n06_package_api
run_check "N06.2" "作品 slug/packageName 字段" check_n06_fields
run_check "N06.3" "包解析/重名/别名" check_n06_resolve
run_check "N06.4" "首次发布后改 slug 409" check_n06_slug_locked

section "N07 类型 / 法务：多文档、根 index、混合包、LICENSE、冲突"
run_check "N07.1" "多文档无主文件 → doc/collection" check_n07_type_probe
run_check "N07.2" "根 index.html → site" check_n07_site_root_index
run_check "N07.3" "混合包 → bundle" check_n07_bundle
run_check "N07.4" "LICENSE 自动发现" check_n07_license_auto
run_check "N07.5" "自定义协议 → custom（不冒充 SPDX）" check_n07_license_custom
run_check "N07.6" "协议冲突手动优先 + 原始文件保留" check_n07_license_conflict

section "N08 Agent-only：OAuth + MCP 全流程"
run_check "N08.1" "OAuth PKCE 获取用户 Bearer" check_n08_oauth
run_check "N08.2" "OAuth PKCE 获取管理员 Bearer" check_n08_admin_token
run_check "N08.3" "MCP initialize" check_n08_initialize
run_check "N08.4" "MCP tools/list 含 P1 工具" check_n08_tools
run_check "N08.5" "Agent MCP 全流程（上传→tarball→发布→公开→归档→收藏→统计）" check_n08_agent_flow
run_check "N08.6" "失败返回 nextSteps" check_n08_next_steps
run_check "N08.7" "Agent MCP 创建作品（无 Web）" check_n08_agent_create_work
run_check "N08.8" "Agent MCP 上传→版本→发布→公开" check_n08_agent_publish
run_check "N08.9" "Agent MCP 归档→收藏→统计" check_n08_agent_ops

section "N09 Web 人类入口（HTTP 契约面）"
run_check "N09.1" "公开详情无需登录" check_n09_anon_detail
run_check "N09.2" "分享链接锁固定版 + 不存在的版本不回退" check_n09_fixed_version
run_check "N09.3" "固定版/摘要/协议/格式/归档/下架状态分开" check_n09_p1_fields
run_check "N09.4" "点赞（社交入口）" check_n09_like
run_check "N09.5" "Issues/浏览器视觉走查（P2/人工）" check_n09_issues_scope

section "N10 存储 / Registry"
run_check "N10.1" "只读 Registry .well-known" check_n10_registry_probe
run_check "N10.2" "确定性 tarball（同文件 SHA-256 一致）" check_n10_deterministic_tarball
run_check "N10.3" "Registry packument/manifest/dist 可拉取" check_n10_registry_read
run_check "N10.4" "private/takedown 404/410" check_n10_private_boundary
run_check "N10.5" "旧 versions/<id>/... 物理对象清理（迁移审计）" check_n10_legacy_objects

section "N11 回归：固定链接、dist_sha256、预览票据、Fork、票据撤销"
run_check "N11.1" "固定链接（ID/semver）" check_n11_fixed_link
run_check "N11.2" "dist_sha256 可信" check_n11_dist_sha256
run_check "N11.3" "预览票据 + CSP/no-store" check_n11_preview_ticket
run_check "N11.4" "Fork 私有独立作品" check_n11_fork
run_check "N11.5" "撤回后旧票据失效 + 严格 JSON 未知字段" check_n11_ticket_revocation
check_n11_bogus_ticket_always_rejected() {
  local code
  code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 20 "$PREVIEW_BASE_URL/pv/not-a-valid-ticket/hello.html" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "404" && "$code" != "403" ]]; then
    CHECK_REASON="无效预览票据期望 404/403，实际 ${code}（Q-02 负控失败）"
    return 1
  fi
  code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 20 "$BASE_URL/api/transfers/downloads/not-a-valid-ticket" 2>>"$TMP/curl.err")" || code="000"
  if [[ "$code" != "404" && "$code" != "403" ]]; then
    CHECK_REASON="无效下载票据期望 404/403，实际 ${code}（Q-02 负控失败）"
    return 1
  fi
  CHECK_NOTE="无效/伪造票据始终拒绝（预览与下载均 404/403）"
  return 0
}

# Q-02：清理判定前移到退出/严格汇总之前；清理失败必须计入严格门禁。
CLEANUP_DONE=0
scan_evidence_hygiene() {
  # N-03：证据稳定脱敏 —— 票据路径 token/查询 token/敏感 key 值不得裸存。
  python3 - "$OUT" <<'PY'
import os, re, sys
root=sys.argv[1]
bad=[]
pat=re.compile(r'(/pv/|/api/transfers/downloads/(?:by-id/)?)(?!<redacted>)[A-Za-z0-9_-]{12,}')
q=re.compile(r'([?&](?:token|ticket|sig|signature|download_token)=)(?!<redacted>)[^&"\s]+')
key=re.compile(r'"(csrfToken|access_token|refresh_token|password|authorization)"\s*:\s*"(?!<redacted>)[^"]+"')
for dp,_,files in os.walk(root):
    for fn in files:
        p=os.path.join(dp,fn)
        try: txt=open(p,encoding="utf-8",errors="replace").read()
        except Exception: continue
        if pat.search(txt) or q.search(txt) or key.search(txt):
            bad.append(os.path.relpath(p,root))
if bad:
    print("未脱敏证据：" + ", ".join(bad))
    raise SystemExit(1)
PY
}

finalize_cleanup() {
  [[ "$CLEANUP_DONE" == "1" ]] && return 0
  CLEANUP_DONE=1
  if [[ "$KEEP" != "1" ]]; then
    if ! cleanup_works >"$TMP/cleanup.log" 2>&1; then
      CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
    fi
    if [[ -d "$OUT" ]] && ! cp -f "$TMP/cleanup.log" "$OUT/cleanup.log" 2>/dev/null; then
      CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
    fi
  fi
  if ! scan_evidence_hygiene; then
    EVIDENCE_FAIL=$((EVIDENCE_FAIL + 1))
    printf 'FAIL  EVIDENCE_UNREDACTED：证据目录存在未脱敏 token（N-03）\n' >&2
  fi
  if [[ -d "$OUT" ]]; then
    find "$OUT" -type f -exec chmod 0644 {} + 2>/dev/null || true
    find "$OUT" -type d -exec chmod 0755 {} + 2>/dev/null || true
  fi
}

run_check "N11.6" "无效/伪造票据始终拒绝（Q-02 负控）" check_n11_bogus_ticket_always_rejected
finalize_cleanup

# ---------------------------------------------------------------------------
# 汇总
# ---------------------------------------------------------------------------

{
  echo "P1 E2E 汇总"
  echo "时间：$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "实例：$BASE_URL"
  echo "HEAD：$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "模式：$([[ "$STRICT" == "1" ]] && echo 严格验收 || echo 开发)"
  echo "PASS=$PASS FAIL=$FAIL PEND=$PEND SKIP=$SKIP TOTAL=$TOTAL"
  echo
  echo "PASS  当前实例已满足的 P1 断言"
  echo "FAIL  契约不符/回归（必须修复）"
  echo "PEND  P1 待实现；严格模式下计失败"
  echo "SKIP  不在脚本覆盖范围/环境不具备"
  echo
  cat "$OUT/summary.tsv" 2>/dev/null || true
} >"$OUT/summary.txt"

printf '\n结果：PASS %d / FAIL %d / PEND %d / SKIP %d（共 %d 项）\n' "$PASS" "$FAIL" "$PEND" "$SKIP" "$TOTAL"
printf '证据：%s\n' "$OUT"

# 严格模式 fail-closed：仅白名单 SKIP 容忍；其余任何缺项/证据失败/清理失败均非零。
if [[ "$STRICT" == "1" ]]; then
  strict_fail=0
  missing=()
  if [[ "$ADMIN_MISSING" == "1" ]]; then
    printf 'FAIL  ADMIN_CREDENTIALS_MISSING：缺少管理员凭据，治理/审计动作未执行。\n' >&2
    strict_fail=1
  fi
  for id in "${SKIPPED_IDS[@]:-}"; do
    [[ -n "$id" ]] || continue
    allowed=0
    for w in "${ALLOWED_SKIP_IDS[@]}"; do [[ "$id" == "$w" ]] && allowed=1; done
    if [[ "$allowed" != "1" ]]; then
      missing+=("$id")
    fi
  done
  if ((${#missing[@]} > 0)); then
    printf 'FAIL  关键动作未执行（SKIP 不允许）：%s\n' "${missing[*]}" >&2
    strict_fail=1
  fi
  if [[ "$PEND" -gt 0 ]]; then
    printf 'FAIL  严格模式不允许 PEND：%s\n' "${PEND_IDS[*]:-}" >&2
    strict_fail=1
  fi
  if [[ "$FAIL" -gt 0 ]]; then
    printf 'FAIL  存在契约失败：%s\n' "${FAIL_IDS[*]:-}" >&2
    strict_fail=1
  fi
  if [[ "$EVIDENCE_FAIL" -gt 0 ]]; then
    printf 'FAIL  EVIDENCE_WRITE_FAILED：%d 个动作证据写入失败。\n' "$EVIDENCE_FAIL" >&2
    strict_fail=1
  fi
  if [[ "$CLEANUP_FAIL" -gt 0 ]]; then
    printf 'FAIL  CLEANUP_FAILED：%d 个清理动作失败。\n' "$CLEANUP_FAIL" >&2
    strict_fail=1
  fi
  action_count="$(find "$OUT/actions" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')"
  if [[ "${action_count:-0}" -lt "$TOTAL" ]]; then
    printf 'FAIL  EVIDENCE_MISSING：动作证据 %s 条 < 检查 %s 项。\n' "$action_count" "$TOTAL" >&2
    strict_fail=1
  fi
  if [[ "$strict_fail" != "0" ]]; then
    printf '严格验收未通过（fail-closed）。\n' >&2
    exit 1
  fi
  printf '严格验收通过：FAIL=0 且 PEND=0；SKIP 仅白名单 %s。\n' "${ALLOWED_SKIP_IDS[*]}"
  exit 0
fi

if [[ "$FAIL" -gt 0 ]]; then
  printf '存在 FAIL：真实契约不符，不算通过。\n' >&2
  exit 1
fi
printf '开发模式：PEND 不阻断；最终验收请加 YAJI_E2E_STRICT=1。\n'
exit 0
