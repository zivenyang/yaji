#!/usr/bin/env bash
# =============================================================================
# 雅集 P3 运营统计严格 e2e（documents/publish-model-p3-plan.md §9.4）。
#
# 真实链路（任何一步失败立即非零退出并打印上下文；禁止假 PASS/静默跳过）：
#   登录 owner/admin/其他用户 → 创建公开作品+固定版本 → 匿名 Web 详情
#   （X-Yaji-Surface: web + 同源 Referer）产生 view/viewer，30 分钟内重复只计 1，
#   owner 打开不计，MCP/Agent 详情不计 → 下载固定版本产生 install/installer，
#   同日重复只计 1 → 预览/Fork/Issue/评论/点赞/收藏关系数据 → CLI 聚合 →
#   /api/me/analytics 与 /api/works/{id}/analytics 的 7/30/90 范围、零填充、
#   dataThrough、totals、版本/来源/最近 30 天 → 幂等重跑、迟到事件回算、
#   works 计数对账 → CSV 列/行数/权限 → showInstallCount 关闭后的公开裁剪 →
#   admin/其他用户/private 权限矩阵 → MCP 两个统计工具（含越权）→
#   cleanup dry-run 不删除，再执行 30 天事件/24 个月日表边界 → 最后审计
#   响应/日志/CSV 无 visitor_key/actor_id/IP/UA/原始 URL。
#
# 用法：
#   BASE_URL=http://127.0.0.1:28091 \
#   YAJI_DATABASE_URL=postgres://yaji:yaji-dev-only@127.0.0.1:55432/yaji_p3_e2e?sslmode=disable \
#   bash scripts/p3-e2e.sh
#
# 环境变量：
#   BASE_URL / YAJI_BASE_URL / YAJI_E2E_BASE_URL  实例地址（三选一，必填）
#   YAJI_DATABASE_URL / DATABASE_URL              同一实例的 PostgreSQL（必填）
#   YAJI_E2E_STRICT        默认 1：缺环境/缺工具/SKIP 一律非零；0=开发模式仅打印 SKIP
#   YAJI_E2E_EXPECT_INSTANCE_ID  可选：/healthz 必须返回该实例 ID
#   YAJI_E2E_ALLOW_REMOTE_DB=1   允许非 localhost 数据库（默认拒绝，防误删共享/生产库）
#   YAJI_E2E_USER / YAJI_E2E_ADMIN / YAJI_E2E_OTHER  可选：已有账号（需密码）
#   YAJI_DEV_PASSWORD      已有账号密码，默认 yaji-dev-only
#   YAJI_E2E_KEEP=1        保留测试作品/账号（默认尽力清理）
#   YAJI_E2E_OUT           证据目录（默认 docs/verification/p3-e2e/<UTC run>）
#   YAJI_E2E_NOW           固定 UTC 时间（RFC3339；默认当前时间，便于复现）
#
# 隔离：本脚本会写入测试作品/用户，并执行 CLI cleanup（会删除数据库内超过 30 天
# 且已聚合的事件、超过 24 个月的日聚合）。严禁指向生产库；默认只允许 localhost/127.0.0.1。
# 证据：<out>/summary.txt、env.txt、responses/、*.log；不保存 Cookie/CSRF/Bearer/密码。
#
# 退出码：0 全部 PASS；1 断言失败；2 缺少环境/工具/前置不可达（严格模式非零）。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_E2E_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE_URL="${BASE_URL:-${YAJI_BASE_URL:-${YAJI_E2E_BASE_URL:-}}}"
BASE_URL="${BASE_URL%/}"
DB_URL="${YAJI_DATABASE_URL:-${DATABASE_URL:-}}"
STRICT="${YAJI_E2E_STRICT:-1}"
case "$STRICT" in
  0|1) ;;
  *) printf 'FAIL  YAJI_E2E_STRICT 只能是 0 或 1（当前 %q）\n' "$STRICT" >&2; exit 2 ;;
esac
EXPECT_INSTANCE_ID="${YAJI_E2E_EXPECT_INSTANCE_ID:-}"
ALLOW_REMOTE_DB="${YAJI_E2E_ALLOW_REMOTE_DB:-0}"
DEV_PASSWORD="${YAJI_DEV_PASSWORD:-yaji-dev-only}"
E2E_USER="${YAJI_E2E_USER:-}"
E2E_ADMIN="${YAJI_E2E_ADMIN:-}"
E2E_OTHER="${YAJI_E2E_OTHER:-}"
KEEP="${YAJI_E2E_KEEP:-0}"
NOW="${YAJI_E2E_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
NOW="${NOW%.*}"
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$$"
TITLE_PREFIX="P3 E2E 统计"
OUT="${YAJI_E2E_OUT:-$ROOT/docs/verification/p3-e2e/$RUN_ID}"
RESP_DIR="$OUT/responses"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/yaji-p3-e2e.XXXXXX")"
CLI="$TMP/yaji-analytics"
CLI_SESSION_SECRET="p3-e2e-cli-session-secret-0123456789abcdef"
CLI_S3_KEY="p3-e2e-cli"
CLI_S3_SECRET="p3-e2e-cli-secret"

PASS=0
FAIL=0
SKIP=0
STEP="preflight"
CLEANUP_DONE=0
CLEANUP_FAIL=0
OWNER_WORK_IDS=""
OTHER_WORK_IDS=""
AUTO_USER_NAMES=""
COOKIES_OWNER="$TMP/owner.jar"
COOKIES_ADMIN="$TMP/admin.jar"
COOKIES_OTHER="$TMP/other.jar"
CSRF_OWNER="$TMP/csrf.owner"
CSRF_ADMIN="$TMP/csrf.admin"
CSRF_OTHER="$TMP/csrf.other"
MCP_OWNER_TOKEN=""
MCP_OTHER_TOKEN=""
MCP_SOCIAL_TOKEN=""

# ---------------------------------------------------------------------------
# 输出/失败上下文
# ---------------------------------------------------------------------------

note() { printf '     %s\n' "$*"; }

redact() {
  python3 - "$1" <<'PY'
import os, re, sys
s = sys.argv[1]
for key in ("YAJI_DATABASE_URL", "DATABASE_URL"):
    v = os.environ.get(key, "")
    if v:
        s = s.replace(v, "<redacted-db-url>")
        # postgres://user:pass@host/db：只保留 host/db，不打印密码。
        try:
            import urllib.parse
            u = urllib.parse.urlsplit(v)
            if u.password:
                s = s.replace(u.password, "<redacted>")
        except Exception:
            pass
s = re.sub(r'(Bearer\s+)[A-Za-z0-9._~+/=-]+', r'\1<redacted>', s)
s = re.sub(r'((?:yaji_session|yaji_csrf)\s*[=:]\s*)[^;,\s]+', r'\1<redacted>', s)
s = re.sub(r'([?&](?:token|ticket|sig|signature|download_token)=)[^&\s"]+', r'\1<redacted>', s)
if len(s) > 1200:
    s = s[:1200] + "…(truncated)"
print(s)
PY
}

summary_line() {
  [[ -d "$OUT" ]] || return 0
  printf '%s\n' "$*" >>"$OUT/summary.txt"
}

die() {
  local msg="$*"
  local ctx=""
  if [[ -f "$TMP/body" ]]; then
    ctx="$(redact "$(head -c 800 "$TMP/body" 2>/dev/null || true)")"
  fi
  printf 'FAIL  [%s] %s\n' "$STEP" "$msg" >&2
  if [[ -n "$ctx" ]]; then
    printf '      HTTP %s %s → %s\n      body: %s\n' "${LAST_METHOD:-?}" "${LAST_PATH:-?}" "${HTTP_CODE:-?}" "$ctx" >&2
  fi
  summary_line "FAIL  [$STEP] $msg"
  FAIL=$((FAIL + 1))
  exit 1
}

pass() {
  local label="$1"
  PASS=$((PASS + 1))
  printf 'PASS  %-8s %s\n' "[$STEP]" "$label"
  summary_line "PASS  [$STEP] $label"
}

step() {
  STEP="$1"
  printf '\n== %s ==\n' "$STEP"
}

skip() {
  local reason="$1"
  SKIP=$((SKIP + 1))
  printf 'SKIP  %s：%s\n' "$STEP" "$reason" >&2
  summary_line "SKIP  [$STEP] $reason"
  if [[ "$STRICT" == "1" ]]; then
    printf '严格模式（YAJI_E2E_STRICT=1）：SKIP 视为门禁失败\n' >&2
    exit 2
  fi
  exit 0
}

# ---------------------------------------------------------------------------
# 环境 preflight（缺环境严格模式非零）
# ---------------------------------------------------------------------------

preflight() {
  local missing=() tools_ok=1 tool
  [[ -n "$BASE_URL" ]] || missing+=("BASE_URL/YAJI_BASE_URL")
  [[ -n "$DB_URL" ]] || missing+=("YAJI_DATABASE_URL")
  for tool in curl python3 psql go; do
    command -v "$tool" >/dev/null 2>&1 || { missing+=("命令:$tool"); tools_ok=0; }
  done
  if ((${#missing[@]} > 0)); then
    skip "P3 e2e 环境不完整：缺少 $(IFS=', '; echo "${missing[*]}")"
  fi

  # 只允许本地库，除非显式放行；避免误删共享/生产数据。
  local host
  host="$(python3 - "$DB_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1])
print((u.hostname or "").lower())
PY
)" || die "YAJI_DATABASE_URL 非法"
  case "$host" in
    localhost|127.0.0.1|::1|"") ;;
    *)
      if [[ "$ALLOW_REMOTE_DB" != "1" ]]; then
        skip "拒绝非本地数据库 host=$host；如确认是隔离测试库，设置 YAJI_E2E_ALLOW_REMOTE_DB=1"
      fi
      ;;
  esac

  if [[ -e "$OUT" ]]; then
    printf 'FAIL  证据目录已存在，拒绝复用：%s\n' "$OUT" >&2
    exit 2
  fi
  mkdir -p "$OUT" "$RESP_DIR" || die "无法创建证据目录 $OUT"
  : >"$OUT/summary.txt"
  cat >"$OUT/env.txt" <<EOF
runId=$RUN_ID
baseUrl=$BASE_URL
strict=$STRICT
now=$NOW
instanceExpect=${EXPECT_INSTANCE_ID:-<any>}
dbHost=$host
dbName=$(python3 - "$DB_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1])
print((u.path or "/").lstrip("/"))
PY
)
EOF
  note "证据目录：$OUT"

  # 实例可达 + 实例 ID 校验（防止打错目标）。
  http_req GET "/healthz" "" anon
  [[ "$HTTP_CODE" == "200" ]] || die "实例不可达：GET /healthz HTTP ${HTTP_CODE}（${BASE_URL}）"
  local inst
  inst="$(jlast instance 2>/dev/null || true)"
  [[ -n "$inst" && "$inst" != "null" ]] || die "/healthz 缺少 instance"
  if [[ -n "$EXPECT_INSTANCE_ID" && "$inst" != "$EXPECT_INSTANCE_ID" ]]; then
    die "实例 ID 不匹配：实际 ${inst}，期望 $EXPECT_INSTANCE_ID"
  fi
  local health_analytics
  health_analytics="$(jlast analytics.enabled 2>/dev/null || true)"
  [[ "$health_analytics" == "true" ]] || die "/healthz analytics.enabled=${health_analytics:-<空>}（P3 统计未启用）"
  pass "实例可达且统计启用（instance=${inst}）"

  # DB 可达（同一实例应连接的库）。
  local db_probe
  db_probe="$(sql "select 1" 2>/dev/null || true)"
  [[ "$db_probe" == "1" ]] || die "数据库不可达（psql 连接失败；不打印连接串）"
  pass "数据库可达（host=${host}）"

  # 聚合 CLI 可构建（真实命令，不 mock）。
  if ! (cd "$ROOT/backend" && go build -o "$CLI" ./cmd/yaji-analytics) >"$OUT/build-cli.log" 2>&1; then
    die "构建 cmd/yaji-analytics 失败：见 $OUT/build-cli.log"
  fi
  pass "cmd/yaji-analytics 构建成功"
}

# ---------------------------------------------------------------------------
# 基础 HTTP/JSON/SQL 辅助
# ---------------------------------------------------------------------------

LAST_METHOD=""
LAST_PATH=""
HTTP_CODE="000"

http_req() { # http_req <method> <path> [body] [auth:owner|admin|other|anon] [extra curl args...]
  local method="$1" path="$2" body="${3:-}" auth="${4:-owner}"
  shift 4 || true
  LAST_METHOD="$method"
  LAST_PATH="$path"
  local url="$BASE_URL$path"
  [[ "$path" == http* ]] && url="$path"
  local jar="" csrf=""
  case "$auth" in
    owner) jar="$COOKIES_OWNER"; csrf="$(cat "$CSRF_OWNER" 2>/dev/null || true)" ;;
    admin) jar="$COOKIES_ADMIN"; csrf="$(cat "$CSRF_ADMIN" 2>/dev/null || true)" ;;
    other) jar="$COOKIES_OTHER"; csrf="$(cat "$CSRF_OTHER" 2>/dev/null || true)" ;;
    anon) ;;
    jar:*) jar="${auth#jar:}" ;;
    *) die "未知 auth=$auth" ;;
  esac
  local -a args=(-sS -o "$TMP/body" -D "$TMP/headers" -w '%{http_code}' --max-time 90 -X "$method")
  [[ -n "$jar" ]] && args+=(-b "$jar" -c "$jar")
  if [[ -n "$body" ]]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi
  if [[ "$method" != "GET" && "$method" != "HEAD" && -n "$csrf" ]]; then
    args+=(-H "X-CSRF-Token: $csrf")
  fi
  HTTP_CODE="$(curl "${args[@]}" "$@" "$url" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

form_urlencoded() { # form_urlencoded <path> <data> <auth>
  local path="$1" data="$2" auth="${3:-owner}"
  LAST_METHOD="POST"
  LAST_PATH="$path"
  local jar="" csrf=""
  case "$auth" in
    owner) jar="$COOKIES_OWNER"; csrf="$(cat "$CSRF_OWNER" 2>/dev/null || true)" ;;
    admin) jar="$COOKIES_ADMIN"; csrf="$(cat "$CSRF_ADMIN" 2>/dev/null || true)" ;;
    other) jar="$COOKIES_OTHER"; csrf="$(cat "$CSRF_OTHER" 2>/dev/null || true)" ;;
    anon) ;;
    *) die "未知 auth=$auth" ;;
  esac
  local -a args=(-sS -o "$TMP/body" -D "$TMP/headers" -w '%{http_code}' --max-time 60 -X POST
    -H 'Content-Type: application/x-www-form-urlencoded' --data "$data")
  [[ -n "$jar" ]] && args+=(-b "$jar" -c "$jar")
  HTTP_CODE="$(curl "${args[@]}" "$BASE_URL$path" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

form_req() { # form_req <path> <auth> <curl -F args...>
  local path="$1" auth="${2:-owner}"
  shift 2 || true
  LAST_METHOD="POST"
  LAST_PATH="$path"
  local jar="$COOKIES_OWNER" csrf="$(cat "$CSRF_OWNER" 2>/dev/null || true)"
  case "$auth" in
    owner) ;;
    admin) jar="$COOKIES_ADMIN"; csrf="$(cat "$CSRF_ADMIN" 2>/dev/null || true)" ;;
    anon) jar=""; csrf="" ;;
    *) die "未知 auth=$auth" ;;
  esac
  local -a args=(-sS -o "$TMP/body" -D "$TMP/headers" -w '%{http_code}' --max-time 120 -X POST)
  [[ -n "$jar" ]] && args+=(-b "$jar" -c "$jar")
  [[ -n "$csrf" ]] && args+=(-H "X-CSRF-Token: $csrf")
  HTTP_CODE="$(curl "${args[@]}" "$@" "$BASE_URL$path" 2>>"$TMP/curl.err")" || HTTP_CODE="000"
}

json_get() { # json_get <file> <dotted.path>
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

json_len() { # json_len <file> <path>
  python3 - "$1" "${2:-}" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        cur = json.load(fh)
except Exception:
    sys.exit(1)
for part in (sys.argv[2] or "").split("."):
    if part == "":
        continue
    cur = cur[int(part)] if isinstance(cur, list) else cur[part]
print(len(cur))
PY
}

jlast() { json_get "$TMP/body" "${1:-}"; }

assert_json() { # assert_json <path> <expected> <label>
  local path="$1" want="$2" label="$3" got
  got="$(jlast "$path" 2>/dev/null || true)"
  [[ "$got" == "$want" ]] || die "${label}：$path 期望 [$want]，实际 [${got:-<缺失>}]"
  pass "$label"
}

assert_http() { # assert_http <expected-code> <label>
  local want="$1" label="$2"
  [[ "$HTTP_CODE" == "$want" ]] || die "${label}：HTTP 期望 ${want}，实际 $HTTP_CODE"
  pass "$label"
}

assert_json_number() { # assert_json_number <path> <expected> <label>
  local path="$1" want="$2" label="$3" got
  got="$(jlast "$path" 2>/dev/null || true)"
  python3 - "$got" "$want" <<'PY' || die "${label}：$path 期望数值 ${want}，实际 [${got:-<缺失>}]"
import sys
try:
    sys.exit(0 if abs(float(sys.argv[1]) - float(sys.argv[2])) <= 1e-6 else 1)
except Exception:
    sys.exit(1)
PY
  pass "$label"
}

assert_json_len() { # assert_json_len <label> <path> <expected-length>
  local label="$1" path="$2" want="$3" got
  got="$(json_len "$TMP/body" "$path" 2>/dev/null || true)"
  [[ "$got" == "$want" ]] || die "${label}：$path 长度期望 ${want}，实际 [${got:-<缺失>}]"
  pass "$label"
}

assert_contains() { # assert_contains <haystack-file> <needle> <label>
  grep -qF -- "$2" "$1" 2>/dev/null || die "$3：缺少 [$2]（文件 $1）"
  pass "$3"
}

header_get() {
  awk -v want="$(printf '%s' "$1" | tr 'A-Z' 'a-z')" '
    BEGIN { IGNORECASE = 1 }
    tolower($0) ~ "^" want ":" { sub(/^[^:]*:[[:space:]]*/, ""); sub(/\r$/, ""); print; exit }
  ' "$TMP/headers" 2>/dev/null
}

sql() { psql "$DB_URL" -X -q -v ON_ERROR_STOP=1 -Atc "$1"; }

sql_eq() { # sql_eq <label> <sql> <expected>
  local label="$1" query="$2" want="$3" got
  got="$(sql "$query" 2>>"$OUT/psql.err")" || die "${label}：SQL 执行失败"
  [[ "$got" == "$want" ]] || die "${label}：期望 [$want]，实际 [$got]（SQL: ${query}）"
  pass "$label"
}

sql_int() { sql "$1" 2>>"$OUT/psql.err"; }

utc_day() { # utc_day <rfc3339-now> <day-offset>
  python3 - "$1" "$2" <<'PY'
import datetime, sys
now = datetime.datetime.fromisoformat(sys.argv[1].replace("Z", "+00:00")).astimezone(datetime.timezone.utc)
day = (now + datetime.timedelta(days=int(sys.argv[2]))).date()
print(day.isoformat())
PY
}

utc_month_first() { # utc_month_first <rfc3339-now> <months-offset>
  python3 - "$1" "$2" <<'PY'
import datetime, sys
now = datetime.datetime.fromisoformat(sys.argv[1].replace("Z", "+00:00")).astimezone(datetime.timezone.utc)
y, m = now.year, now.month + int(sys.argv[2])
while m <= 0:
    m += 12
    y -= 1
print(datetime.date(y, m, 1).isoformat())
PY
}

save_response() { # save_response <name>
  cp -f "$TMP/body" "$RESP_DIR/$1.json" 2>/dev/null || die "保存响应证据失败：$1"
}

run_cli() { # run_cli <args...>：同一 DB 上运行真实 cmd/yaji-analytics（补齐 CLI 必需配置）
  ( cd "$ROOT/backend" && env       YAJI_DATABASE_URL="$DB_URL"       YAJI_SESSION_SECRET="$CLI_SESSION_SECRET"       YAJI_S3_ACCESS_KEY="$CLI_S3_KEY"       YAJI_S3_SECRET_KEY="$CLI_S3_SECRET"       "$CLI" "$@" )
}

# ---------------------------------------------------------------------------
# 登录/注册（owner/admin/other；无预置账号时自动注册，admin 角色用 SQL 提升）
# ---------------------------------------------------------------------------

register_user() { # register_user <jar> <csrf-file> <username> <display>
  local jar="$1" csrf_file="$2" user="$3" display="$4" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"username":sys.argv[1],"displayName":sys.argv[2],"password":sys.argv[3]}))' \
    "$user" "$display" "$DEV_PASSWORD")"
  http_req POST "/api/auth/register" "$body" "jar:$jar"
  if [[ "$HTTP_CODE" != "201" ]]; then
    # jar 仍然要初始化，避免 set -u 后续读文件失败。
    : >"$jar"
    : >"$csrf_file"
    return 1
  fi
  local csrf
  csrf="$(jlast csrfToken 2>/dev/null || true)"
  if [[ -z "$csrf" || "$csrf" == "null" ]]; then
    csrf="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$jar")"
  fi
  [[ -n "$csrf" ]] || return 1
  printf '%s' "$csrf" >"$csrf_file"
  return 0
}

login_user() { # login_user <jar> <csrf-file> <username> <password>
  local jar="$1" csrf_file="$2" user="$3" pass="$4" body csrf
  body="$(python3 -c 'import json,sys;print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$user" "$pass")"
  http_req POST "/api/auth/login" "$body" "jar:$jar"
  if [[ "$HTTP_CODE" != "200" ]]; then
    : >"$jar"
    : >"$csrf_file"
    return 1
  fi
  csrf="$(jlast csrfToken 2>/dev/null || true)"
  if [[ -z "$csrf" || "$csrf" == "null" ]]; then
    csrf="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$jar")"
  fi
  [[ -n "$csrf" ]] || return 1
  printf '%s' "$csrf" >"$csrf_file"
  return 0
}

bootstrap_users() {
  local suffix admin_role
  suffix="$(date -u +%H%M%S)$$"
  : >"$COOKIES_OWNER"
  : >"$COOKIES_ADMIN"
  : >"$COOKIES_OTHER"

  if [[ -n "$E2E_USER" ]]; then
    login_user "$COOKIES_OWNER" "$CSRF_OWNER" "$E2E_USER" "$DEV_PASSWORD" \
      || die "owner 登录失败：YAJI_E2E_USER=$E2E_USER"
    OWNER_NAME="$E2E_USER"
  else
    OWNER_NAME="p3e2e_owner_$suffix"
    register_user "$COOKIES_OWNER" "$CSRF_OWNER" "$OWNER_NAME" "P3 E2E Owner" \
      || die "自动注册 owner 失败（实例禁止注册时可设置 YAJI_E2E_USER/YAJI_DEV_PASSWORD）"
    AUTO_USER_NAMES="$AUTO_USER_NAMES $OWNER_NAME"
  fi
  OWNER_ID="$(jar_user_id "$COOKIES_OWNER")"
  [[ -n "$OWNER_ID" ]] || die "owner 会话缺少 user.id"

  if [[ -n "$E2E_OTHER" ]]; then
    login_user "$COOKIES_OTHER" "$CSRF_OTHER" "$E2E_OTHER" "$DEV_PASSWORD" \
      || die "其他用户登录失败：YAJI_E2E_OTHER=$E2E_OTHER"
    OTHER_NAME="$E2E_OTHER"
  else
    OTHER_NAME="p3e2e_other_$suffix"
    register_user "$COOKIES_OTHER" "$CSRF_OTHER" "$OTHER_NAME" "P3 E2E Other" \
      || die "自动注册其他用户失败"
    AUTO_USER_NAMES="$AUTO_USER_NAMES $OTHER_NAME"
  fi
  OTHER_ID="$(jar_user_id "$COOKIES_OTHER")"
  [[ -n "$OTHER_ID" && "$OTHER_ID" != "$OWNER_ID" ]] || die "其他用户与 owner 相同或缺少 user.id"

  if [[ -n "$E2E_ADMIN" ]]; then
    local admin_pass="${YAJI_E2E_ADMIN_PASSWORD:-$DEV_PASSWORD}"
    login_user "$COOKIES_ADMIN" "$CSRF_ADMIN" "$E2E_ADMIN" "$admin_pass" \
      || die "admin 登录失败：YAJI_E2E_ADMIN=$E2E_ADMIN"
    ADMIN_NAME="$E2E_ADMIN"
    http_req GET "/api/me" "" admin
    [[ "$HTTP_CODE" == "200" ]] || die "admin /api/me HTTP $HTTP_CODE"
    admin_role="$(jlast user.role 2>/dev/null || jlast role 2>/dev/null || true)"
    [[ "$admin_role" == "admin" ]] || die "YAJI_E2E_ADMIN=$E2E_ADMIN 不是 admin（role=${admin_role}）"
  else
    ADMIN_NAME="p3e2e_admin_$suffix"
    register_user "$COOKIES_ADMIN" "$CSRF_ADMIN" "$ADMIN_NAME" "P3 E2E Admin" \
      || die "自动注册 admin 失败"
    AUTO_USER_NAMES="$AUTO_USER_NAMES $ADMIN_NAME"
    sql_eq "提升测试账号为 admin" \
      "update users set role='admin', updated_at=now() where username='$ADMIN_NAME' returning role" "admin"
    # 重新登录以刷新会话角色与 CSRF。
    login_user "$COOKIES_ADMIN" "$CSRF_ADMIN" "$ADMIN_NAME" "$DEV_PASSWORD" \
      || die "提升 admin 后重新登录失败"
  fi
  ADMIN_ID="$(jar_user_id "$COOKIES_ADMIN")"
  [[ -n "$ADMIN_ID" ]] || die "admin 会话缺少 user.id"
  [[ "$ADMIN_ID" != "$OWNER_ID" ]] || die "admin 与 owner 是同一账号，权限矩阵无效"

  pass "登录/注册 owner/admin/其他用户（owner=$OWNER_NAME admin=$ADMIN_NAME other=${OTHER_NAME}）"
}

# 用 curl 读取任意 cookie jar 的 session user.id。
jar_user_id() {
  local jar="$1"
  curl -sS --max-time 30 -b "$jar" -c "$jar" "$BASE_URL/api/auth/session" 2>/dev/null |
    python3 -c 'import json,sys
try:
    d=json.load(sys.stdin); print((d.get("user") or {}).get("id") or "")
except Exception:
    print("")'
}

# ---------------------------------------------------------------------------
# 创建作品/版本/公开
# ---------------------------------------------------------------------------

upload_file() { # upload_file <file> <filename> → 设置 UPLOAD_ID
  local file="$1" name="${2:-$(basename "$1")}" size sha body url code
  size="$(wc -c <"$file" | tr -d ' ')"
  sha="$(shasum -a 256 "$file" | awk '{print $1}')"
  body="$(python3 -c 'import json,sys;print(json.dumps({"filename":sys.argv[1],"size":int(sys.argv[2]),"sha256":"sha256:"+sys.argv[3]}))' \
    "$name" "$size" "$sha")"
  http_req POST "/api/transfers/uploads" "$body" owner
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || die "创建上传会话失败：HTTP $HTTP_CODE"
  UPLOAD_ID="$(jlast uploadId 2>/dev/null || true)"
  url="$(jlast url 2>/dev/null || true)"
  [[ -n "$UPLOAD_ID" && -n "$url" && "$url" != "null" ]] || die "上传会话响应缺少 uploadId/url"
  code="$(curl -sS -o "$TMP/put-body" -w '%{http_code}' --max-time 90 -X PUT \
    -H 'Content-Type: application/octet-stream' --data-binary @"$file" "$url" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "200" ]] || die "上传字节失败：HTTP $code"
}

create_work() { # create_work <title> → 设置 CREATED_WORK_ID
  local title="$1" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"title":sys.argv[1],"summary":"P3 e2e 自动化创建，结束后清理。"}))' "$title")"
  http_req POST "/api/works" "$body" owner
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || die "创建作品失败：HTTP $HTTP_CODE"
  CREATED_WORK_ID="$(jlast id 2>/dev/null || true)"
  [[ -n "$CREATED_WORK_ID" && "$CREATED_WORK_ID" != "null" ]] || die "创建作品响应缺少 id"
}

create_version() { # create_version <work> <semver> <file> → 设置 CREATED_VERSION_ID
  local work="$1" semver="$2" file="$3"
  upload_file "$file" "index.html"
  form_req "/api/works/$work/versions" owner \
    -F "semver=$semver" -F "notes=p3 e2e 固定版本" -F "uploadId=$UPLOAD_ID"
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || die "创建版本失败：HTTP ${HTTP_CODE}（$(redact "$(head -c 300 "$TMP/body")")）"
  CREATED_VERSION_ID="$(jlast version.id 2>/dev/null || jlast id 2>/dev/null || true)"
  [[ -n "$CREATED_VERSION_ID" && "$CREATED_VERSION_ID" != "null" ]] || die "创建版本响应缺少 version.id"
}

publish_version() { # publish_version <work> <version>
  http_req POST "/api/works/$1/versions/$2/publish" '{}' owner
  [[ "$HTTP_CODE" == "200" ]] || die "发布版本失败：HTTP ${HTTP_CODE}（$(redact "$(head -c 300 "$TMP/body")")）"
}

make_public() { # make_public <work>
  local work="$1" approval
  http_req PATCH "/api/works/$work" '{"visibility":"public"}' owner
  if [[ "$HTTP_CODE" == "202" ]]; then
    # manual 发布模式：借管理员批准，随后重新确认公开生效；不把 202 当 PASS。
    approval="$(jlast approvalId 2>/dev/null || true)"
    [[ -n "$approval" && "$approval" != "null" ]] || die "首次公开 202 但响应缺少 approvalId"
    http_req POST "/api/approvals/$approval/approve" '{"reason":"p3-e2e 自动批准"}' admin
    [[ "$HTTP_CODE" == "200" ]] || die "管理员批准首次公开失败：HTTP $HTTP_CODE"
    http_req GET "/api/works/$work" "" owner
    [[ "$HTTP_CODE" == "200" ]] || die "批准后读取作品失败：HTTP $HTTP_CODE"
    [[ "$(jlast work.visibility 2>/dev/null || jlast visibility 2>/dev/null || true)" == "public" ]] \
      || die "批准后作品仍未 public"
    return 0
  fi
  [[ "$HTTP_CODE" == "200" ]] || die "首次公开失败：HTTP ${HTTP_CODE}（$(redact "$(head -c 300 "$TMP/body")")）"
}

# ---------------------------------------------------------------------------
# MCP / OAuth 2.1 PKCE（复用 P1 e2e 流程）
# ---------------------------------------------------------------------------

MCP_CODE="000"

mcp_post() { # mcp_post <token> <json-payload>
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
    data = {"_unparsed": True, "_raw": raw[:2000]}
json.dump(data, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False)
PY
}

mcp_tool() { # mcp_tool <token> <tool> <args-json>
  local token="$1" tool="$2" args="$3" payload
  payload="$(python3 -c 'import json,sys
print(json.dumps({"jsonrpc":"2.0","id":91,"method":"tools/call","params":{"name":sys.argv[1],"arguments":json.loads(sys.argv[2])}}))' \
    "$tool" "$args")" || return 1
  mcp_post "$token" "$payload"
}

mcp_object() { json_get "$TMP/mcp.json" "result.structuredContent.object.${1:-}" 2>/dev/null || true; }
mcp_is_error() { python3 - "$TMP/mcp.json" <<'PY'
import json,sys
try: d=json.load(open(sys.argv[1],encoding="utf-8"))
except Exception: print("parse_error"); raise SystemExit
res=d.get("result") or {}
print("true" if res.get("isError") is True else "false")
PY
}

mcp_register_client() { # mcp_register_client <redirect> [scope] → client_id
  # OAuth 授权收紧后：grant scope 必须 ⊆ 客户端注册 scope，因此按实际请求 scope 注册。
  local redirect="$1" scope="${2:-yaji:read}" body
  body="$(python3 -c 'import json,sys;print(json.dumps({"client_name":"p3-e2e","redirect_uris":[sys.argv[1]],"token_endpoint_auth_method":"none","grant_types":["authorization_code"],"response_types":["code"],"scope":sys.argv[2]}))' "$redirect" "$scope")"
  http_req POST "/oauth/register" "$body" anon
  [[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || return 1
  jlast client_id
}

oauth_token() { # oauth_token <auth:owner|admin|other> <scope> <redirect> → access_token
  local who="$1" scope="$2" redirect="$3" client_id pkce verifier challenge state query state_token location code tokendata
  client_id="$(mcp_register_client "$redirect" "$scope")" || return 1
  [[ -n "$client_id" && "$client_id" != "null" ]] || return 1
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
  query="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"response_type":"code","client_id":sys.argv[1],"redirect_uri":sys.argv[2],"state":sys.argv[3],"code_challenge":sys.argv[4],"code_challenge_method":"S256","scope":sys.argv[5]}))' \
    "$client_id" "$redirect" "$state" "$challenge" "$scope")"
  http_req GET "/oauth/authorize?$query" "" "$who"
  [[ "$HTTP_CODE" == "200" ]] || return 1
  state_token="$(grep -o 'name="state_token" value="[^"]*"' "$TMP/body" | head -1 | sed 's/.*value="//; s/"$//' || true)"
  [[ -n "$state_token" ]] || return 1
  # 表单 POST（authorize/token 不走 CSRF header，由 state_token 校验）。
  form_urlencoded "/oauth/authorize" \
    "state_token=$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1]))' "$state_token")&decision=approve" "$who"
  [[ "$HTTP_CODE" == "302" ]] || return 1
  location="$(header_get location)"
  code="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.parse_qs(urllib.parse.urlparse(sys.argv[1]).query).get("code",[""])[0])' "$location" 2>/dev/null || true)"
  [[ -n "$code" ]] || return 1
  tokendata="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.urlencode({"grant_type":"authorization_code","code":sys.argv[1],"redirect_uri":sys.argv[2],"client_id":sys.argv[3],"code_verifier":sys.argv[4]}))' \
    "$code" "$redirect" "$client_id" "$verifier")"
  form_urlencoded "/oauth/token" "$tokendata" anon
  [[ "$HTTP_CODE" == "200" ]] || return 1
  jlast access_token
}

prepare_mcp_tokens() {
  MCP_OWNER_TOKEN="$(oauth_token owner 'yaji:read' 'http://127.0.0.1:53682/p3-e2e-owner' || true)"
  MCP_OTHER_TOKEN="$(oauth_token other 'yaji:read' 'http://127.0.0.1:53682/p3-e2e-other' || true)"
  MCP_SOCIAL_TOKEN="$(oauth_token owner 'yaji:social' 'http://127.0.0.1:53682/p3-e2e-social' || true)"
  [[ -n "$MCP_OWNER_TOKEN" && "$MCP_OWNER_TOKEN" != "null" ]] || die "OAuth PKCE 获取 owner Bearer 失败"
  [[ -n "$MCP_OTHER_TOKEN" && "$MCP_OTHER_TOKEN" != "null" ]] || die "OAuth PKCE 获取 other Bearer 失败"
  [[ -n "$MCP_SOCIAL_TOKEN" && "$MCP_SOCIAL_TOKEN" != "null" ]] || die "OAuth PKCE 获取 social-scope Bearer 失败"
  pass "OAuth PKCE 获取 owner/other/受限 scope Bearer"
}

# ---------------------------------------------------------------------------
# 断言块
# ---------------------------------------------------------------------------

assert_series() { # assert_series <label> <json-file> <series-path> <days> <totals-path>
  local label="$1" file="$2" series_path="$3" days="$4" totals_path="$5"
  python3 - "$file" "$series_path" "$days" "$totals_path" <<'PY' || die "${label}：series 零填充/totals 校验失败"
import datetime, json, sys
file, spath, days, tpath = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
d = json.load(open(file, encoding="utf-8"))
cur = d
for part in spath.split("."):
    if part:
        cur = cur[part]
if not isinstance(cur, list) or len(cur) != days:
    raise SystemExit(f"series 长度期望 {days}，实际 {len(cur) if isinstance(cur, list) else type(cur)}")
metrics = ["views","viewers","previews","installs","installers","forks","likes","bookmarks","issuesOpened","comments"]
prev = None
for i, row in enumerate(cur):
    day = row.get("day")
    date = datetime.date.fromisoformat(day)
    if prev is not None and date != prev + datetime.timedelta(days=1):
        raise SystemExit(f"series 日期不连续：{prev} → {date}")
    prev = date
    for m in metrics:
        v = row.get(m)
        if not isinstance(v, int) or v < 0:
            raise SystemExit(f"series[{i}].{m} 非法：{v!r}")
tot = d
for part in tpath.split("."):
    if part:
        tot = tot[part]
for m in metrics:
    s = sum(row[m] for row in cur)
    if s != tot.get(m):
        raise SystemExit(f"totals.{m}={tot.get(m)} 与 series 求和 {s} 不一致（零填充/范围错误）")
# series 最后一天必须等于 dataThrough（服务端以请求时 UTC 今日为终点，零填充）。
last = cur[-1]["day"]
through = d.get("dataThrough")
if last != through:
    raise SystemExit(f"series 最后一天应为 dataThrough={through}，实际 {last}")
print("OK")
PY
  pass "$label"
}

assert_referrers() { # assert_referrers <label> <json-file> <path>
  local label="$1" file="$2" path="$3"
  python3 - "$file" "$path" <<'PY' || die "${label}：来源 Top/枚举/排序校验失败"
import json, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
cur = d
for part in sys.argv[2].split("."):
    if part:
        cur = cur[part]
if not isinstance(cur, list):
    raise SystemExit("referrers 不是数组")
if len(cur) > 10:
    raise SystemExit(f"referrers 超过 Top10：{len(cur)}")
allowed = re.compile(r"^(feed|search|user|direct|external:[a-z0-9][a-z0-9.-]{0,118})$")
prev = None
for row in cur:
    src = row.get("source", "")
    if not allowed.match(src):
        raise SystemExit(f"来源枚举非法/疑似原始 URL：{src!r}")
    if not isinstance(row.get("views"), int) or row["views"] < 0:
        raise SystemExit(f"来源 views 非法：{row!r}")
    key = (-row["views"], src)
    if prev is not None and key < prev:
        raise SystemExit(f"来源排序错误（应 views desc/source asc）：{cur}")
    prev = key
print("OK")
PY
  pass "$label"
}

assert_csv() { # assert_csv <label> <csv-file> <days> <expected-rows> <header-file?>
  local label="$1" file="$2" days="$3" want_rows="$4"
  python3 - "$file" "$days" "$want_rows" <<'PY' || die "${label}：CSV 列/行数/排序/敏感字段校验失败"
import csv, io, sys
raw = open(sys.argv[1], "rb").read()
if raw.startswith(b"\xef\xbb\xbf"):
    raise SystemExit("CSV 不得包含 UTF-8 BOM")
text = raw.decode("utf-8")
lines = list(csv.reader(io.StringIO(text)))
header = ["work_id","work_title","day","views","viewers","previews","installs","installers",
          "forks","likes","bookmarks","issues_opened","comments"]
if not lines or lines[0] != header:
    raise SystemExit(f"CSV 列不符：{lines[0] if lines else '<empty>'}")
body = lines[1:]
if len(body) != int(sys.argv[3]):
    raise SystemExit(f"CSV 数据行期望 {sys.argv[3]}，实际 {len(body)}")
prev = None
for row in body:
    if len(row) != len(header):
        raise SystemExit(f"CSV 行列数错误：{row}")
    key = (row[0], row[2])
    if prev is not None and key < prev:
        raise SystemExit(f"CSV 未按 work_id,day 升序：{prev} → {key}")
    prev = key
    for v in row[3:]:
        if not v.isdigit():
            raise SystemExit(f"CSV 指标非非负整数：{row}")
joined = text.lower()
for bad in ("visitor_key", "actor_id", "useragent", "user-agent", "http://", "https://"):
    if bad in joined:
        raise SystemExit(f"CSV 出现敏感字段/原始 URL：{bad}")
print("OK")
PY
  pass "$label"
}

# ---------------------------------------------------------------------------
# 清理（EXIT trap；失败在严格模式计入退出码）
# ---------------------------------------------------------------------------

delete_work_as() { # delete_work_as <work-id> <auth>
  local id="$1" auth="$2"
  [[ -n "$id" ]] || return 0
  http_req DELETE "/api/works/$id" '' "$auth"
  case "$HTTP_CODE" in
    200|204|404) return 0 ;;
    *) return 1 ;;
  esac
}

cleanup() {
  local rc=$?
  if [[ "$CLEANUP_DONE" == "1" ]]; then return; fi
  CLEANUP_DONE=1
  if [[ "$KEEP" != "1" ]]; then
    local id
    for id in $OWNER_WORK_IDS; do
      [[ -n "$id" ]] || continue
      delete_work_as "$id" owner || CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
    done
    for id in $OTHER_WORK_IDS; do
      [[ -n "$id" ]] || continue
      delete_work_as "$id" other || CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
    done
    # 兜底：API 删除失败时只清理本次明确创建的 ID（绝不按前缀误删）。
    local ids=""
    for id in $OWNER_WORK_IDS $OTHER_WORK_IDS; do
      [[ -n "$id" ]] || continue
      ids+="'$id',"
    done
    ids="${ids%,}"
    if [[ -n "$ids" ]]; then
      sql "delete from analytics_seen where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from analytics_events where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from work_stats_daily_referrers where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from work_version_stats_daily where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from work_stats_daily where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from work_stats_baseline where work_id in ($ids)" >/dev/null 2>&1 || true
      sql "delete from works where id in ($ids)" >/dev/null 2>&1 || true
    fi
    if [[ -n "$AUTO_USER_NAMES" ]]; then
      local user_names="" u
      for u in $AUTO_USER_NAMES; do user_names+="'$u',"; done
      user_names="${user_names%,}"
      sql "delete from users where username in ($user_names)" >/dev/null 2>&1 || true
    fi
  fi
  if [[ "$rc" -eq 0 && "$CLEANUP_FAIL" -ne 0 && "$STRICT" == "1" ]]; then
    printf 'FAIL  清理失败 %d 项（严格模式门禁失败）\n' "$CLEANUP_FAIL" >&2
    rc=1
  fi
  printf '\nP3 E2E：PASS=%d FAIL=%d SKIP=%d 证据=%s\n' "$PASS" "$FAIL" "$SKIP" "$OUT"
  summary_line ""
  summary_line "TOTAL pass=$PASS fail=$FAIL skip=$SKIP cleanupFail=$CLEANUP_FAIL"
  rm -rf -- "$TMP"
  exit "$rc"
}
trap cleanup EXIT

# ===========================================================================
# 主流程
# ===========================================================================

preflight
bootstrap_users
prepare_mcp_tokens

TODAY="$(utc_day "$NOW" 0)"
DAY3="$(utc_day "$NOW" -3)"
DAY40="$(utc_day "$NOW" -40)"
MONTH25="$(utc_month_first "$NOW" -25)"
OWNER_USERNAME="$OWNER_NAME"

step "S01 创建公开作品 + 固定版本"
create_work "$TITLE_PREFIX 公开作品 $RUN_ID"
WORK_ID="$CREATED_WORK_ID"
OWNER_WORK_IDS="$OWNER_WORK_IDS $WORK_ID"
pass "创建公开测试作品（work=${WORK_ID}）"

printf '<!doctype html><html><head><meta charset="utf-8"><title>P3 E2E</title></head><body><h1>P3 analytics e2e</h1></body></html>\n' >"$TMP/index.html"
create_version "$WORK_ID" "1.0.0" "$TMP/index.html"
VERSION_ID="$CREATED_VERSION_ID"
pass "上传固定版本（version=${VERSION_ID}）"

publish_version "$WORK_ID" "$VERSION_ID"
pass "发布固定版本"

http_req PATCH "/api/works/$WORK_ID" '{"allowDownload":true,"allowFork":true}' owner
[[ "$HTTP_CODE" == "200" ]] || die "打开 allowDownload/allowFork 失败：HTTP $HTTP_CODE"
make_public "$WORK_ID"
pass "作品公开即时生效"

http_req GET "/api/works/$WORK_ID" "" anon
assert_http 200 "匿名可读公开作品"
[[ "$(jlast work.visibility 2>/dev/null || jlast visibility 2>/dev/null || true)" == "public" ]] \
  || die "匿名详情 visibility 不是 public"
pass "匿名详情 visibility=public"

# 私有作品：用于 admin/private 权限矩阵（从未公开）。
create_work "$TITLE_PREFIX 私有作品 $RUN_ID"
PRIVATE_WORK_ID="$CREATED_WORK_ID"
OWNER_WORK_IDS="$OWNER_WORK_IDS $PRIVATE_WORK_ID"
pass "创建从未公开的私有测试作品（work=${PRIVATE_WORK_ID}）"

step "S02 采集：Web 浏览/去重/owner 排除/Agent 排除"
UA_A="p3e2e-viewer-a/1.0"
UA_B="p3e2e-viewer-b/1.0"
UA_C="p3e2e-viewer-c/1.0"

web_view() { # web_view <ua> <referer> [source-hint]
  if [[ -n "${3:-}" ]]; then
    http_req GET "/api/works/$WORK_ID" "" anon \
      -H "X-Yaji-Surface: web" -H "Origin: $BASE_URL" -H "Referer: $BASE_URL$2" -H "User-Agent: $1" \
      -H "X-Yaji-Referrer-Source: $3"
    return
  fi
  http_req GET "/api/works/$WORK_ID" "" anon \
    -H "X-Yaji-Surface: web" -H "Origin: $BASE_URL" -H "Referer: $BASE_URL$2" -H "User-Agent: $1"
}

web_view "$UA_A" "/"            # A 第 1 次：feed
assert_http 200 "匿名 Web 浏览 A（feed）"
web_view "$UA_A" "/search?q=p3" # A 第 2 次：同 30 分钟窗口，应被去重
assert_http 200 "匿名 Web 浏览 A 重复（search）"
web_view "$UA_B" "/search?q=p3" # B：search
assert_http 200 "匿名 Web 浏览 B（search）"
web_view "$UA_C" "/works/$WORK_ID" "user" # C：SPA Referer 为详情页自身，靠短分类提示覆盖
assert_http 200 "匿名 Web 浏览 C（Referrer-Source 提示）"

sql_eq "30 分钟重复只计 1（3 位访客 3 条 view）" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='work.view'" "3"
sql_eq "viewers 去重（distinct visitor_key=3）" \
  "select count(distinct visitor_key) from analytics_events where work_id='$WORK_ID' and event_type='work.view'" "3"
sql_eq "来源分类 feed/search/user 各 1 条" \
  "select string_agg(source||':'||c, ',' order by source) from (select source,count(*) c from analytics_events where work_id='$WORK_ID' and event_type='work.view' group by source) t" \
  "feed:1,search:1,user:1"

# owner 浏览：必须不计。
http_req GET "/api/works/$WORK_ID" "" owner \
  -H "X-Yaji-Surface: web" -H "Origin: $BASE_URL" -H "Referer: $BASE_URL/" -H "User-Agent: p3e2e-owner/1.0"
assert_http 200 "owner 自己打开详情"
sql_eq "owner 浏览不计 view" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='work.view'" "3"

# Agent/MCP 详情：不带 web surface / 经 MCP 工具，均不计。
http_req GET "/api/works/$WORK_ID" "" anon \
  -H "X-Yaji-Surface: agent" -H "Origin: $BASE_URL" -H "Referer: $BASE_URL/" -H "User-Agent: p3e2e-agent/1.0"
assert_http 200 "Agent surface 读取详情"
mcp_post "$MCP_OWNER_TOKEN" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"p3-e2e","version":"0.1"}}}'
[[ "$MCP_CODE" == "200" ]] || die "MCP initialize HTTP $MCP_CODE"
mcp_tool "$MCP_OWNER_TOKEN" "yaji_get_work" "{\"workId\":\"$WORK_ID\"}"
[[ "$MCP_CODE" == "200" ]] || die "MCP yaji_get_work HTTP $MCP_CODE"
[[ "$(mcp_is_error)" == "false" ]] || die "MCP yaji_get_work 返回错误：$(redact "$(cat "$TMP/mcp.json")")"
sql_eq "MCP/Agent 详情不计 view" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='work.view'" "3"

step "S03 采集：下载安装/同日去重/owner 排除"
download_once() { # download_once <ua> <auth>
  local ua="$1" auth="$2" url
  http_req POST "/api/works/$WORK_ID/versions/$VERSION_ID/download-ticket" '{}' "$auth" -H "User-Agent: $ua"
  [[ "$HTTP_CODE" == "200" ]] || die "签发下载票据失败：HTTP $HTTP_CODE"
  url="$(jlast url 2>/dev/null || true)"
  [[ -n "$url" && "$url" != "null" ]] || die "下载票据响应缺少 url"
  local code
  local -a cargs=(-H "User-Agent: $ua")
  [[ "$auth" == "owner" ]] && cargs+=(-b "$COOKIES_OWNER" -c "$COOKIES_OWNER")
  code="$(curl -sS -o "$TMP/download-body" -w '%{http_code}' --max-time 90 "${cargs[@]}" "$url" 2>>"$TMP/curl.err")" || code="000"
  [[ "$code" == "200" ]] || die "下载固定版本失败：HTTP $code"
  [[ -s "$TMP/download-body" ]] || die "下载固定版本响应为空"
}

download_once "$UA_A" anon
pass "首次下载固定版本（安装事件）"
download_once "$UA_A" anon
pass "同日重复下载成功（应去重）"
sql_eq "同日重复下载只计 1 条 install" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='version.install'" "1"
sql_eq "installer 去重（distinct visitor_key=1）" \
  "select count(distinct visitor_key) from analytics_events where work_id='$WORK_ID' and event_type='version.install'" "1"

# owner 下载：排除。
download_once "p3e2e-owner-dl/1.0" owner
pass "owner 自己下载成功"
sql_eq "owner 下载不计 install" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='version.install'" "1"

step "S04 采集：预览 + 关系数据（Fork/Issue/评论/点赞/收藏）"
http_req POST "/api/works/$WORK_ID/versions/$VERSION_ID/preview-ticket" '{}' anon
assert_http 200 "签发预览票据"
PREVIEW_URL="$(jlast url 2>/dev/null || true)"
[[ -n "$PREVIEW_URL" && "$PREVIEW_URL" != "null" ]] || die "预览票据响应缺少 url"
PREVIEW_CODE="$(curl -sS -o "$TMP/preview-body" -w '%{http_code}' --max-time 60 -H "User-Agent: p3e2e-preview/1.0" "$PREVIEW_URL" 2>>"$TMP/curl.err")" || PREVIEW_CODE="000"
[[ "$PREVIEW_CODE" == "200" ]] || die "预览票据兑换失败：HTTP ${PREVIEW_CODE}（url 已脱敏）"
[[ -s "$TMP/preview-body" ]] || die "预览响应为空"
sql_eq "预览兑换只计 1 条 version.preview" \
  "select count(*) from analytics_events where work_id='$WORK_ID' and event_type='version.preview'" "1"
pass "预览票据首次兑换产生 preview 事件"

http_req POST "/api/works/$WORK_ID/versions/$VERSION_ID/fork" '{}' other
[[ "$HTTP_CODE" == "201" || "$HTTP_CODE" == "200" ]] || die "Fork 失败：HTTP $HTTP_CODE"
FORK_ID="$(jlast work.id 2>/dev/null || jlast id 2>/dev/null || true)"
[[ -n "$FORK_ID" && "$FORK_ID" != "null" ]] || die "Fork 响应缺少新作品 id"
OTHER_WORK_IDS="$OTHER_WORK_IDS $FORK_ID"
pass "Fork 生成独立作品（fork=${FORK_ID}）"

http_req POST "/api/works/$WORK_ID/likes" '{}' other
[[ "$HTTP_CODE" == "200" ]] || die "点赞失败：HTTP $HTTP_CODE"
pass "点赞关系写入"
http_req PUT "/api/works/$WORK_ID/bookmark" '{}' other
[[ "$HTTP_CODE" == "200" ]] || die "收藏失败：HTTP $HTTP_CODE"
pass "作品级收藏写入"

ISSUE_BODY="$(python3 -c 'import json,sys;print(json.dumps({"title":"P3 e2e 统计 Issue","body":"验证 issues_opened/comments 聚合","visibility":"public"}))')"
http_req POST "/api/works/$WORK_ID/issues" "$ISSUE_BODY" other
[[ "$HTTP_CODE" == "201" ]] || die "创建 Issue 失败：HTTP $HTTP_CODE"
ISSUE_ID="$(jlast issue.id 2>/dev/null || jlast id 2>/dev/null || true)"
[[ -n "$ISSUE_ID" && "$ISSUE_ID" != "null" ]] || die "创建 Issue 响应缺少 issue.id"
pass "创建 Issue（issue=${ISSUE_ID}）"
http_req POST "/api/issues/$ISSUE_ID/comments" '{"body":"P3 e2e 评论聚合验证"}' other
[[ "$HTTP_CODE" == "201" ]] || die "创建评论失败：HTTP $HTTP_CODE"
pass "创建 Issue 评论"

step "S05 聚合（真实 CLI）"
run_aggregate() { # run_aggregate <log-name>
  local log="$OUT/$1"
  run_cli -mode aggregate -now "$NOW" >"$log" 2>&1 \
    || die "聚合失败（-mode aggregate -now ${NOW}）：见 $log"
  grep -q '"Skipped":false' "$log" || grep -q '"skipped":false' "$log" \
    || die "聚合输出未确认 Skipped=false：$(head -c 300 "$log" | redact)"
}
run_aggregate "aggregate.log"
pass "首次聚合成功（Skipped=false）"
sql_eq "聚合作业状态 ok + 最后聚合日" \
  "select status||'|'||last_aggregated_day from analytics_job_state where job='aggregate'" "ok|$TODAY"
sql_eq "作品日聚合十项指标" \
  "select views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments from work_stats_daily where work_id='$WORK_ID' and day='$TODAY'" \
  "3|3|1|1|1|1|1|1|1|1"
sql_eq "版本日聚合 views/installs/installers" \
  "select views,installs,installers from work_version_stats_daily where work_id='$WORK_ID' and version_id='$VERSION_ID' and day='$TODAY'" \
  "3|1|1"
sql_eq "来源日聚合 Top（feed/search/user）" \
  "select string_agg(source||':'||views||'/'||viewers, ',' order by source) from work_stats_daily_referrers where work_id='$WORK_ID' and day='$TODAY'" \
  "feed:1/1,search:1/1,user:1/1"
sql_eq "works 累计计数对账（views/installs）" \
  "select view_count,install_count from works where id='$WORK_ID'" "3|1"

# 幂等重跑：结果完全一致。
run_aggregate "aggregate-idempotent.log"
sql_eq "幂等重跑后日聚合不变" \
  "select views,viewers,previews,installs,installers from work_stats_daily where work_id='$WORK_ID' and day='$TODAY'" \
  "3|3|1|1|1"
sql_eq "幂等重跑后 works 计数不变" \
  "select view_count,install_count from works where id='$WORK_ID'" "3|1"
pass "聚合幂等重跑（第二次结果一致）"

step "S06 账户统计 API：7/30/90 范围、零填充、dataThrough"
http_req GET "/api/me/analytics?range=7d" "" owner
assert_http 200 "账户统计 7d 200"
save_response "me-analytics-7d"
assert_json range 7d "range=7d"
assert_json timezone UTC "timezone=UTC"
assert_json dataThrough "$TODAY" "dataThrough=UTC 今日"
[[ "$(jlast generatedAt 2>/dev/null || true)" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T ]] || die "generatedAt 不是 RFC3339"
[[ "$(jlast lastAggregatedAt 2>/dev/null || true)" != "null" && -n "$(jlast lastAggregatedAt 2>/dev/null || true)" ]] || die "lastAggregatedAt 为空"
assert_series "7d series 长度/连续/零填充/totals 一致" "$TMP/body" "series" 7 "totals"
assert_json_number totals.views 3 "totals.views=3"
assert_json_number totals.viewers 3 "totals.viewers=3"
assert_json_number totals.previews 1 "totals.previews=1"
assert_json_number totals.installs 1 "totals.installs=1"
assert_json_number totals.installers 1 "totals.installers=1"
assert_json_number totals.forks 1 "totals.forks=1"
assert_json_number totals.likes 1 "totals.likes=1"
assert_json_number totals.bookmarks 1 "totals.bookmarks=1"
assert_json_number totals.issuesOpened 1 "totals.issuesOpened=1"
assert_json_number totals.comments 1 "totals.comments=1"
assert_json_number conversion.installsPerView 0.3333333 "conversion.installsPerView=1/3"
assert_json_number conversion.installersPerViewer 0.3333333 "conversion.installersPerViewer=1/3"
[[ "$(header_get cache-control)" == "private, no-store" ]] || die "账户统计 Cache-Control=$(header_get cache-control)"
[[ "$(header_get vary)" == *Cookie* && "$(header_get vary)" == *Authorization* ]] || die "账户统计 Vary 缺身份头：$(header_get vary)"
pass "账户统计缓存头 private,no-store + Vary"
assert_json_len "works 含 owner 全部作品（公开+私有）" "works" 2

http_req GET "/api/me/analytics?range=30d" "" owner
assert_http 200 "账户统计 30d 200"
save_response "me-analytics-30d"
assert_series "30d series 长度/连续/零填充/totals 一致" "$TMP/body" "series" 30 "totals"

http_req GET "/api/me/analytics?range=90d" "" owner
assert_http 200 "账户统计 90d 200"
save_response "me-analytics-90d"
assert_series "90d series 长度/连续/零填充/totals 一致" "$TMP/body" "series" 90 "totals"

http_req GET "/api/me/analytics?range=365d" "" owner
assert_http 400 "非法 range 400"
assert_json error.code invalid_range "非法 range 错误码 invalid_range"

# 匿名账户统计：401。
http_req GET "/api/me/analytics?range=7d" "" anon
assert_http 401 "匿名账户统计 401"
assert_json error.code unauthorized "匿名账户统计错误码 unauthorized"

step "S07 作品统计 API：版本/来源/最近 30 天"
OLD10="$(utc_day "$NOW" -10)"
sql "insert into work_version_stats_daily (work_id, version_id, day, views, installs, installers)
     values ('$WORK_ID','$VERSION_ID','$OLD10',99,99,99)" >/dev/null || die "植入 10 天前版本日聚合失败"
sql "insert into work_stats_daily_referrers (work_id, day, source, views, viewers)
     values ('$WORK_ID','$OLD10','feed',99,99)" >/dev/null || die "植入 10 天前来源日聚合失败"
pass "植入 10 天前版本/来源数据（range=7d 回归）"
http_req GET "/api/works/$WORK_ID/analytics?range=7d" "" owner
assert_http 200 "作品统计 7d 200"
save_response "work-analytics-7d"
assert_json work.id "$WORK_ID" "work.id 正确"
assert_json range 7d "作品统计 range=7d"
assert_json timezone UTC "timezone=UTC"
assert_json dataThrough "$TODAY" "作品统计 dataThrough=UTC 今日"
assert_series "作品统计 7d series 零填充/totals 一致" "$TMP/body" "series" 7 "totals"
assert_json_number totals.views 3 "作品 totals.views=3"
assert_json_number totals.installs 1 "作品 totals.installs=1"
assert_json_len "versions 含全部版本" "versions" 1
assert_json versions.0.versionId "$VERSION_ID" "versions[0].versionId 正确"
assert_json_number versions.0.views 3 "版本 views=3（不含 10 天前范围外数据）"
assert_json_number versions.0.installs 1 "版本 installs=1"
assert_json_len "referrers Top 10 内" "referrers" 3
python3 - "$TMP/body" <<'PY' || die "range=7d referrers 不得包含 10 天前数据"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for row in d.get("referrers") or []:
    if int(row.get("views", 0)) > 3:
        raise SystemExit(f"referrer {row.get('source')} views={row.get('views')} 超出 7d 范围")
print("OK")
PY
pass "range=7d 版本/来源不含 10 天前数据"
assert_referrers "referrers 枚举合法且按 views desc/source asc" "$TMP/body" "referrers"
assert_json_len "recent 固定 30 行" "recent" 30
python3 - "$TMP/body" <<'PY' || die "recent 30 行不是连续 UTC 自然日"
import datetime, json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
recent = d.get("recent") or []
if len(recent) != 30:
    raise SystemExit(f"recent 长度 {len(recent)}")
prev = None
for row in recent:
    day = datetime.date.fromisoformat(row["day"])
    if prev is not None and day != prev + datetime.timedelta(days=1):
        raise SystemExit(f"recent 日期不连续：{prev} → {day}")
    prev = day
through = d.get("dataThrough")
if prev is None or str(prev) != str(through):
    raise SystemExit(f"recent 最后一天应为 dataThrough={through}，实际 {prev}")
print("OK")
PY
pass "recent 固定 30 行且连续到 UTC 今日"

# 作品级同样覆盖 30/90 天范围：零填充 + totals 一致。
http_req GET "/api/works/$WORK_ID/analytics?range=30d" "" owner
assert_http 200 "作品统计 30d 200"
save_response "work-analytics-30d"
assert_series "作品统计 30d series 长度/连续/零填充/totals 一致" "$TMP/body" "series" 30 "totals"
http_req GET "/api/works/$WORK_ID/analytics?range=90d" "" owner
assert_http 200 "作品统计 90d 200"
save_response "work-analytics-90d"
assert_series "作品统计 90d series 长度/连续/零填充/totals 一致" "$TMP/body" "series" 90 "totals"

step "S08 迟到事件：旧日期事件回算 + works 计数对账"
LATE_EVENT_ID="evt_p3e2e_late_$RUN_ID"
sql "insert into analytics_events (id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
     values ('$LATE_EVENT_ID','$WORK_ID','$VERSION_ID','work.view','visitor-late','external:news.example.com','$DAY3 12:00:00+00', now())" \
  >/dev/null || die "插入迟到事件失败"
sql_eq "迟到事件 recorded_at 晚于 occurred_at" \
  "select (recorded_at > occurred_at)::text from analytics_events where id='$LATE_EVENT_ID'" "true"
LATE_RECORDED="$(sql "select recorded_at::text from analytics_events where id='$LATE_EVENT_ID'")"
[[ -n "$LATE_RECORDED" ]] || die "迟到事件未落库"
pass "直接 SQL 插入迟到事件（3 天前发生、现在写入）"

run_aggregate "aggregate-late.log"
sql_eq "迟到事件回算：作品日聚合 views=4" \
  "select views,viewers from work_stats_daily where work_id='$WORK_ID' and day='$DAY3'" "1|1"
sql_eq "迟到事件回算：今日视图不变" \
  "select views from work_stats_daily where work_id='$WORK_ID' and day='$TODAY'" "3"
sql_eq "迟到事件后 works.view_count 对账=4" \
  "select view_count from works where id='$WORK_ID'" "4"
http_req GET "/api/me/analytics?range=7d" "" owner
assert_http 200 "迟到事件后账户统计 200"
save_response "me-analytics-7d-late"
assert_json_number totals.views 4 "迟到事件后 totals.views=4"
assert_json_number totals.viewers 4 "迟到事件后 totals.viewers=4"
assert_series "迟到事件后 7d series/totals 一致" "$TMP/body" "series" 7 "totals"
http_req GET "/api/works/$WORK_ID/analytics?range=7d" "" owner
assert_http 200 "迟到事件后作品统计 200"
save_response "work-analytics-7d-late"
assert_json_number totals.views 4 "作品 totals.views=4"
assert_referrers "迟到事件后 referrers 仍为合法来源枚举" "$TMP/body" "referrers"
python3 - "$TMP/body" <<'PY' || die "迟到事件来源 external:news.example.com 未出现在 Top"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
refs = {row["source"]: row for row in d.get("referrers") or []}
row = refs.get("external:news.example.com")
if not row or row.get("views") != 1 or row.get("viewers") != 1:
    raise SystemExit(f"迟到事件来源聚合不符：{d.get('referrers')}")
print("OK")
PY
pass "迟到事件来源 external:<domain> 聚合正确（不含原始 URL）"

# 再跑一次，确认回算后的结果也幂等。
run_aggregate "aggregate-late-idempotent.log"
sql_eq "迟到回算后幂等重跑不变" \
  "select views from work_stats_daily where work_id='$WORK_ID' and day='$DAY3'" "1"
pass "迟到回算后幂等重跑结果一致"

step "S09 公开安装量开关（showInstallCount）"
http_req GET "/api/works/$WORK_ID/stats" "" anon
assert_http 200 "关闭前匿名 /stats 200"
BEFORE_INSTALLS="$(jlast installs 2>/dev/null || true)"
[[ "$BEFORE_INSTALLS" == "1" ]] || die "关闭前匿名 installs 期望 1，实际 ${BEFORE_INSTALLS:-<缺失>}"

http_req PATCH "/api/works/$WORK_ID" '{"showInstallCount":false}' owner
assert_http 200 "关闭 showInstallCount"
pass "owner 关闭公开安装量"

http_req GET "/api/works/$WORK_ID/stats" "" anon
assert_http 200 "关闭后匿名 /stats 200"
assert_json installs null "关闭后匿名 installs=null"
assert_json views null "关闭后匿名 views=null（浏览量不公开）"
assert_json installCountVisible false "关闭后匿名 installCountVisible=false"
save_response "work-stats-anon-hidden"

http_req GET "/api/works/$WORK_ID/stats" "" owner
assert_http 200 "owner /stats 200"
assert_json_number installs 1 "owner 仍可见 installs=1"
assert_json_number views 4 "owner 仍可见 views=4"
assert_json installCountVisible true "owner installCountVisible=true"
save_response "work-stats-owner"

http_req GET "/api/works/$WORK_ID" "" anon
assert_http 200 "关闭后匿名详情 200"
assert_json work.showInstallCount false "匿名详情 showInstallCount=false"
HIDDEN_DETAIL_INSTALLS="$(jlast work.stats.installs 2>/dev/null || true)"
[[ "$HIDDEN_DETAIL_INSTALLS" == "0" || "$HIDDEN_DETAIL_INSTALLS" == "null" || -z "$HIDDEN_DETAIL_INSTALLS" ]] \
  || die "关闭后公开详情仍显示 installs=$HIDDEN_DETAIL_INSTALLS"
pass "公开详情不显示安装量"

http_req GET "/api/works/$WORK_ID" "" owner
assert_http 200 "owner 详情 200"
assert_json_number work.stats.installs 1 "owner 详情仍可见 installs=1"
pass "owner 详情仍显示安装量"

# 恢复开关，避免影响后续 admin 视图（不改变公开面契约断言）。
http_req PATCH "/api/works/$WORK_ID" '{"showInstallCount":true}' owner
assert_http 200 "恢复 showInstallCount"

step "S10 权限矩阵：owner/admin/其他/匿名 + private"
http_req GET "/api/works/$WORK_ID/analytics?range=7d" "" admin
assert_http 200 "admin 读公开作品统计 200"
save_response "work-analytics-admin"
http_req GET "/api/works/$PRIVATE_WORK_ID/analytics?range=7d" "" admin
assert_http 404 "admin 读从未公开 private 统计 404"
http_req GET "/api/works/$PRIVATE_WORK_ID/analytics?range=7d" "" owner
assert_http 200 "owner 读自己的 private 统计 200"
save_response "work-analytics-private-owner"
http_req GET "/api/works/$WORK_ID/analytics?range=7d" "" other
assert_http 403 "其他用户读公开作品统计 403"
assert_json error.code forbidden "其他用户公开作品错误码 forbidden"
http_req GET "/api/works/$PRIVATE_WORK_ID/analytics?range=7d" "" other
assert_http 404 "其他用户读 private 统计 404（不泄露存在性）"
http_req GET "/api/works/$WORK_ID/analytics?range=7d" "" anon
assert_http 401 "匿名作品统计 401"

http_req GET "/api/admin/analytics" "" admin
assert_http 200 "admin /api/admin/analytics 200"
save_response "admin-analytics"
assert_json enabled true "admin analytics enabled=true"
assert_json aggregate.status ok "admin analytics aggregate.status=ok"
[[ "$(jlast intervalSeconds 2>/dev/null || true)" =~ ^[0-9]+$ ]] || die "admin analytics 缺少 intervalSeconds"
[[ "$(jlast aggregate.lastAggregatedDay 2>/dev/null || true)" == "$TODAY" ]] || die "admin analytics lastAggregatedDay 不是今日"
[[ "$(header_get cache-control)" == "private, no-store" ]] || die "admin analytics Cache-Control=$(header_get cache-control)"
http_req GET "/api/admin/analytics" "" other
[[ "$HTTP_CODE" == "403" || "$HTTP_CODE" == "401" ]] || die "非管理员读 admin analytics 期望 403/401，实际 $HTTP_CODE"
pass "非管理员被拒绝 admin analytics"

http_req GET "/healthz" "" anon
assert_http 200 "healthz 200"
save_response "healthz"
assert_json analytics.status ok "healthz analytics.status=ok"
assert_json analytics.lastAggregatedDay "$TODAY" "healthz analytics.lastAggregatedDay=今日"
[[ "$(jlast analytics.lastError 2>/dev/null || echo MISSING)" == "MISSING" ]] || die "healthz 不应返回 lastError 详情"
pass "healthz 只含聚合摘要（无错误详情）"

step "S11 CSV 导出：列/行数/权限/排序"
http_req GET "/api/me/analytics/export.csv?range=7d" "" owner
assert_http 200 "账户 CSV 7d 200"
cp -f "$TMP/body" "$RESP_DIR/me-analytics-7d.csv" || die "保存账户 CSV 失败"
assert_contains "$TMP/headers" "text/csv" "账户 CSV Content-Type text/csv"
DISPOSITION="$(header_get content-disposition)"
[[ "$DISPOSITION" == *'yaji-analytics-7d.csv'* ]] || die "账户 CSV Content-Disposition 不符：$DISPOSITION"
pass "账户 CSV Content-Disposition 文件名正确"
assert_csv "账户 CSV 列/行数/排序/无敏感字段" "$RESP_DIR/me-analytics-7d.csv" 7 14

http_req GET "/api/works/$WORK_ID/analytics/export.csv?range=7d" "" owner
assert_http 200 "作品 CSV 7d 200"
cp -f "$TMP/body" "$RESP_DIR/work-analytics-7d.csv" || die "保存作品 CSV 失败"
assert_csv "作品 CSV 列/行数/排序/无敏感字段" "$RESP_DIR/work-analytics-7d.csv" 7 7

http_req GET "/api/works/$WORK_ID/analytics/export.csv?range=7d" "" other
assert_http 403 "其他用户作品 CSV 403"
http_req GET "/api/works/$WORK_ID/analytics/export.csv?range=7d" "" anon
assert_http 401 "匿名作品 CSV 401"
pass "CSV 权限与 JSON 一致"

step "S12 MCP 统计工具：owner/越权/scope"
mcp_post "$MCP_OWNER_TOKEN" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
[[ "$MCP_CODE" == "200" ]] || die "MCP tools/list HTTP $MCP_CODE"
python3 - "$TMP/mcp.json" <<'PY' || die "MCP tools/list 缺少 P3 统计工具"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
tools = {t.get("name"): t for t in (d.get("result") or {}).get("tools") or []}
for name in ("yaji_get_account_analytics", "yaji_get_work_analytics"):
    if name not in tools:
        raise SystemExit(f"tools/list 缺少 {name}")
    if (tools[name].get("annotations") or {}).get("readOnlyHint") is not True:
        raise SystemExit(f"{name} 应为 readOnly")
print("OK")
PY
pass "MCP tools/list 含两个 P3 统计工具（只读）"

mcp_tool "$MCP_OWNER_TOKEN" "yaji_get_account_analytics" '{"range":"7d"}'
[[ "$MCP_CODE" == "200" ]] || die "MCP 账户统计 HTTP $MCP_CODE"
[[ "$(mcp_is_error)" == "false" ]] || die "MCP 账户统计返回错误：$(redact "$(cat "$TMP/mcp.json")")"
cp -f "$TMP/mcp.json" "$RESP_DIR/mcp-account-analytics.json"
[[ "$(mcp_object range)" == "7d" ]] || die "MCP 账户统计 range 不符：$(mcp_object range)"
[[ "$(mcp_object totals.views)" == "4" ]] || die "MCP 账户统计 views 期望 4，实际 $(mcp_object totals.views)"
[[ "$(mcp_object timezone)" == "UTC" ]] || die "MCP 账户统计 timezone 不是 UTC"
[[ "$(mcp_object dataThrough)" == "$TODAY" ]] || die "MCP 账户统计 dataThrough 不符"
pass "MCP 账户统计与 HTTP 同数字/同 UTC 口径"

mcp_tool "$MCP_OWNER_TOKEN" "yaji_get_work_analytics" "{\"workId\":\"$WORK_ID\",\"range\":\"7d\"}"
[[ "$MCP_CODE" == "200" ]] || die "MCP 作品统计 HTTP $MCP_CODE"
[[ "$(mcp_is_error)" == "false" ]] || die "MCP 作品统计返回错误：$(redact "$(cat "$TMP/mcp.json")")"
cp -f "$TMP/mcp.json" "$RESP_DIR/mcp-work-analytics.json"
[[ "$(mcp_object work.id)" == "$WORK_ID" ]] || die "MCP 作品统计 work.id 不符"
[[ "$(mcp_object totals.views)" == "4" ]] || die "MCP 作品统计 views 期望 4，实际 $(mcp_object totals.views)"
pass "MCP 作品统计 owner 成功且与 HTTP 一致"

mcp_tool "$MCP_OTHER_TOKEN" "yaji_get_work_analytics" "{\"workId\":\"$WORK_ID\"}"
[[ "$MCP_CODE" == "200" ]] || die "MCP 越权工具调用协议层应为 200（业务错误在 result）"
[[ "$(mcp_is_error)" == "true" ]] || die "MCP 非 owner 作品统计应返回 isError=true"
python3 - "$TMP/mcp.json" <<'PY' || die "MCP 越权错误缺少 forbidden/nextSteps"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
obj = (d.get("result") or {}).get("structuredContent") or {}
if obj.get("code") != "forbidden":
    raise SystemExit(f"越权 code 期望 forbidden，实际 {obj.get('code')}")
steps = obj.get("nextSteps") or []
if not steps:
    raise SystemExit("越权错误缺少 nextSteps")
print("OK")
PY
pass "MCP 越权返回 forbidden + nextSteps"

mcp_tool "$MCP_OWNER_TOKEN" "yaji_get_account_analytics" '{"range":"1d"}'
[[ "$(mcp_is_error)" == "true" ]] || die "MCP 非法 range 应返回 isError=true"
python3 - "$TMP/mcp.json" <<'PY' || die "MCP 非法 range 错误码/nextSteps 不符"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
obj = (d.get("result") or {}).get("structuredContent") or {}
if obj.get("code") != "invalid_range":
    raise SystemExit(f"非法 range code 期望 invalid_range，实际 {obj.get('code')}")
if not obj.get("nextSteps"):
    raise SystemExit("非法 range 缺少 nextSteps")
print("OK")
PY
pass "MCP 非法 range 返回 invalid_range + nextSteps"

# 仅有 yaji:social scope：调用 yaji:read 工具必须 insufficient_scope（协议错误 + nextSteps）。
mcp_post "$MCP_SOCIAL_TOKEN" '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"yaji_get_account_analytics","arguments":{"range":"7d"}}}'
[[ "$MCP_CODE" == "403" ]] || die "缺少 yaji:read 的 MCP 调用期望 HTTP 403，实际 $MCP_CODE"
python3 - "$TMP/mcp.json" <<'PY' || die "MCP insufficient_scope 缺少 nextSteps"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
err = d.get("error") or {}
data = err.get("data") or {}
if data.get("code") != "insufficient_scope":
    raise SystemExit(f"期望 insufficient_scope，实际 {data.get('code')} / {err}")
if not data.get("nextSteps"):
    raise SystemExit("insufficient_scope 缺少 nextSteps")
print("OK")
PY
pass "MCP 缺少 yaji:read 返回 insufficient_scope + nextSteps"

step "S13 cleanup dry-run 与 30 天/24 个月边界"
# 40 天前事件（已聚合日期）→ 30 天清理候选；25 个月前日表 → 24 个月清理候选。
sql "insert into work_stats_daily (work_id, day, views, updated_at) values ('$PRIVATE_WORK_ID','$DAY40',5,now())" \
  >/dev/null || die "插入 40 天前日聚合失败"
sql "insert into analytics_events (id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
     values ('evt_p3e2e_old_$RUN_ID','$PRIVATE_WORK_ID','$VERSION_ID','work.view','visitor-old','direct','$DAY40 10:00:00+00','$DAY40 10:00:00+00')" \
  >/dev/null || die "插入 40 天前原始事件失败"
sql "insert into analytics_seen (visitor_key, work_id, event_type, version_id, bucket_key, bucket_date)
     values ('visitor-old','$PRIVATE_WORK_ID','work.view','','${DAY40}T00:00','$DAY40')" \
  >/dev/null || die "插入 40 天前去重行失败"
sql "insert into work_stats_baseline (work_id, views, installs, captured_at, updated_at)
     values ('$PRIVATE_WORK_ID',0,0,now(),now()) on conflict (work_id) do nothing" \
  >/dev/null || die "初始化 baseline 失败"
sql "insert into work_stats_daily (work_id, day, views, updated_at) values ('$PRIVATE_WORK_ID','$MONTH25',6,now())" \
  >/dev/null || die "插入 25 个月前日聚合失败"
pass "植入 40 天事件/去重行与 25 个月日表边界数据"

run_cli -mode cleanup -dry-run -now "$NOW" >"$OUT/cleanup-dry-run.log" 2>&1 \
  || die "cleanup dry-run 失败：见 $OUT/cleanup-dry-run.log"
grep -q '"dryRun":true' "$OUT/cleanup-dry-run.log" || die "cleanup dry-run 输出 dryRun!=true"
sql_eq "dry-run 不删除 40 天前事件" \
  "select count(*) from analytics_events where id='evt_p3e2e_old_$RUN_ID'" "1"
sql_eq "dry-run 不删除 25 个月前日表" \
  "select count(*) from work_stats_daily where work_id='$PRIVATE_WORK_ID' and day='$MONTH25'" "1"
sql_eq "dry-run 不写 baseline" \
  "select views from work_stats_baseline where work_id='$PRIVATE_WORK_ID'" "0"
pass "cleanup dry-run 只统计不删除"

run_cli -mode cleanup -now "$NOW" >"$OUT/cleanup.log" 2>&1 \
  || die "cleanup 执行失败：见 $OUT/cleanup.log"
pass "cleanup 真实执行成功"
python3 - "$OUT/cleanup.log" <<'PY' || die "cleanup CLI JSON seenDeleted 与实际清理不符"
import json, re, sys
text = open(sys.argv[1], encoding="utf-8", errors="replace").read()
m = re.search(r'cleanup:\s*(\{.*\})', text)
if not m:
    raise SystemExit("cleanup 日志缺少 JSON 摘要")
data = json.loads(m.group(1))
if int(data.get("seenDeleted", 0)) < 1:
    raise SystemExit(f"seenDeleted={data.get('seenDeleted')}，期望 >=1")
print("OK")
PY
pass "cleanup CLI 报告 seenDeleted>=1"
sql_eq "30 天前原始事件已删除（已有日聚合）" \
  "select count(*) from analytics_events where id='evt_p3e2e_old_$RUN_ID'" "0"
sql_eq "30 天前去重行已删除" \
  "select count(*) from analytics_seen where visitor_key='visitor-old' and work_id='$PRIVATE_WORK_ID'" "0"
sql_eq "40 天日聚合保留（未超 24 个月）" \
  "select count(*) from work_stats_daily where work_id='$PRIVATE_WORK_ID' and day='$DAY40'" "1"
sql_eq "25 个月前日表已删除" \
  "select count(*) from work_stats_daily where work_id='$PRIVATE_WORK_ID' and day='$MONTH25'" "0"
sql_eq "删除日表前并入 baseline（views=6）" \
  "select views from work_stats_baseline where work_id='$PRIVATE_WORK_ID'" "6"
sql_eq "cleanup 不改变 works 累计计数（private work 0）" \
  "select view_count,install_count from works where id='$PRIVATE_WORK_ID'" "0|0"
sql_eq "cleanup 不改变公开作品累计计数（4/1）" \
  "select view_count,install_count from works where id='$WORK_ID'" "4|1"

step "S14 隐私审计：响应/CSV/日志/DB 无个体访客字段"
# 响应/CSV 只允许聚合；来源不得是原始 URL。
python3 - "$RESP_DIR" <<'PY' || die "API/MCP 响应或 CSV 出现个体访客字段/原始 URL"
import os, re, sys
root = sys.argv[1]
patterns = [
    re.compile(r"visitor[_-]?key", re.I),
    re.compile(r"actor[_-]?id", re.I),
    re.compile(r"user[_-]?agent", re.I),
    re.compile(r"remote[_-]?addr", re.I),
    re.compile(r"client[_-]?ip", re.I),
    re.compile(r"raw[_-]?url", re.I),
    re.compile(r"mozilla/", re.I),
    re.compile(r"\b\d{1,3}(?:\.\d{1,3}){3}\b"),
    re.compile(r"https?://", re.I),
    re.compile(r"\b(?:[0-9a-f]{1,4}:){2,7}[0-9a-f]{1,4}\b", re.I),
]
files = [name for name in sorted(os.listdir(root)) if os.path.isfile(os.path.join(root, name))]
if not files:
    raise SystemExit("响应目录为空：拒绝把空审计当通过")
bad = []
for name in files:
    path = os.path.join(root, name)
    if not os.path.isfile(path):
        continue
    try:
        text = open(path, encoding="utf-8").read()
    except UnicodeDecodeError:
        continue
    for rx in patterns:
        if rx.search(text):
            bad.append(f"{name}: {rx.pattern}")
if bad:
    raise SystemExit("发现敏感内容：\n  " + "\n  ".join(bad))
print(f"OK（{len(files)} 个响应/CSV 文件）")
PY
pass "API/MCP 响应与 CSV 无 visitor_key/actor_id/UA/IP/原始 URL"

# 日志：只检查聚合/清理 CLI 日志（不含个体访客；不得含凭据）。
python3 - "$OUT" <<'PY' || die "CLI 日志出现个体访客字段/凭据/IP/UA/原始 URL"
import os, re, sys
root = sys.argv[1]
patterns = [
    re.compile(r"visitor[_-]?key", re.I),
    re.compile(r"actor[_-]?id", re.I),
    re.compile(r"user[_-]?agent", re.I),
    re.compile(r"mozilla/", re.I),
    re.compile(r"bearer\s+[a-z0-9._~+/=-]{8,}", re.I),
    re.compile(r"yaji_session", re.I),
    re.compile(r"\b\d{1,3}(?:\.\d{1,3}){3}\b"),
]
bad = []
for name in ("aggregate.log", "aggregate-idempotent.log", "aggregate-late.log", "aggregate-late-idempotent.log",
             "cleanup-dry-run.log", "cleanup.log"):
    path = os.path.join(root, name)
    if not os.path.exists(path):
        bad.append(f"{name}: 缺失")
        continue
    text = open(path, encoding="utf-8", errors="replace").read()
    for rx in patterns:
        if rx.search(text):
            bad.append(f"{name}: {rx.pattern}")
if bad:
    raise SystemExit("发现敏感内容：\n  " + "\n  ".join(bad))
print("OK")
PY
pass "聚合/清理日志无 individual 访客/凭据/IP/UA"

# DB：analytics 相关表不得存 IP/UA/Referer/原始 URL（visitor_key/actor_id 只在原始事件内部，不对外）。
sql_eq "analytics 表无 IP/UA/Referer/URL 列" \
  "select count(*) from information_schema.columns where table_schema='public' and table_name like 'analytics%' and column_name in ('ip','ip_address','user_agent','ua','referer','referrer','url','raw_url','remote_addr')" "0"
pass "数据库 analytics 表不保存 IP/UA/Referer/原始 URL"

# 汇总响应中的来源枚举再审计一次（防止外部域名被拼成完整 URL）。
python3 - "$RESP_DIR/work-analytics-7d-late.json" <<'PY' || die "作品统计 referrers 来源非法/含 URL"
import json, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
allowed = re.compile(r"^(feed|search|user|direct|external:[a-z0-9][a-z0-9.-]{0,118})$")
bad = [r.get("source") for r in d.get("referrers") or [] if not allowed.match(str(r.get("source", "")))]
if bad:
    raise SystemExit(f"非法来源：{bad}")
print("OK")
PY
pass "referrers 只含冻结枚举/external:<domain>（无路径/query）"

step "S15 完成"
pass "P3 严格 e2e 全部检查通过（$PASS 项）"
printf '\nP3 E2E PASS（证据：%s）\n' "$OUT"
exit 0
