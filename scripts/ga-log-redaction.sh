#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 日志脱敏验收（nginx 白名单 + app/preview/oauth 日志字段）。
#
# 在独立 compose project 上（真实 frontend nginx + app）：
#   1) 用合成秘密标记发请求：query token/code/state、cookie、Authorization Bearer、
#      Referer、User-Agent、X-Forwarded-For、/pv/<ticket>、transfer token、404 错误路由；
#   2) 断言 frontend access/error 日志与 app（含 preview/oauth）日志中合成标记 0 命中，
#      access 行只含白名单字段（method 规范化 path status bytes request_time request_id），
#      不含 query/referer/UA/对端 IP；
#   3) 负控：构造旧格式脏日志行，断言扫描器必须报错（证明本 gate 能失败）；
#   4) 停 app 制造 502 后重发，确认 nginx error 路径也不泄漏请求内容；
#   5) 清理 down -v 并校验零残留。
#
# 前置：frontend 镜像必须包含 web/nginx.conf 白名单模板（GA_LOG_REDACT_FRONTEND_IMAGE 可覆盖）。
# 用法：bash scripts/ga-log-redaction.sh [--run-id ID]
# 退出码：0 PASS；1 FAIL；2 前置错误；3 BLOCKED（镜像/compose 不可用）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    -h|--help) sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "log-redaction" "ga-log-redaction.sh"
for id in LOG-REDACTION-UP LOG-REDACTION-SENT LOG-REDACTION-ACCESS-CLEAN \
          LOG-REDACTION-APP-CLEAN LOG-REDACTION-WHITELIST LOG-REDACTION-SELFTEST \
          LOG-REDACTION-ERROR-PATH LOG-REDACTION-CLEANUP; do
  ga_require "$id"
done
ga_require_min_checks 8

PROJECT="yaji-p4-redact-$(ga_random_hex)"
STACK_DIR="$(ga_mktemp_dir)"
ENV_FILE="$STACK_DIR/compose.env"
OVERRIDE="$STACK_DIR/override.yml"
FRONTEND_IMAGE="${GA_LOG_REDACT_FRONTEND_IMAGE:-yaji-frontend:local}"
APP_IMAGE="${GA_LOG_REDACT_APP_IMAGE:-yaji-app:local}"
WEB_PORT="$(ga_free_port)"; PREVIEW_PORT="$(ga_free_port)"; APP_DEBUG_PORT="$(ga_free_port)"
PG_PORT="$(ga_free_port)"; S3_PORT="$(ga_free_port)"; S3_CONSOLE_PORT="$(ga_free_port)"
{
  echo "YAJI_INSTANCE_ID=$PROJECT"
  echo "YAJI_DB_PASSWORD=$(ga_random_secret)"
  echo "YAJI_S3_ACCESS_KEY=r$(ga_random_hex)"
  echo "YAJI_S3_SECRET_KEY=$(ga_random_secret)"
  echo "YAJI_SESSION_SECRET=$(ga_random_secret)"
  echo "YAJI_DEV_PASSWORD=$(ga_random_secret)"
  echo "YAJI_WEB_PORT=$WEB_PORT"
  echo "YAJI_PREVIEW_PORT=$PREVIEW_PORT"
  echo "YAJI_APP_DEBUG_PORT=$APP_DEBUG_PORT"
  echo "YAJI_POSTGRES_PORT=$PG_PORT"
  echo "YAJI_RUSTFS_PORT=$S3_PORT"
  echo "YAJI_RUSTFS_CONSOLE_PORT=$S3_CONSOLE_PORT"
  echo "YAJI_DOCKER_PUBLIC_ORIGIN=http://127.0.0.1:$WEB_PORT"
  echo "YAJI_DOCKER_PREVIEW_BASE_URL=http://127.0.0.1:$PREVIEW_PORT"
  echo "YAJI_MODE=intranet"
  echo "YAJI_PUBLISH_REVIEW=auto"
  echo "YAJI_COOKIE_SECURE=false"
} >"$ENV_FILE"
chmod 600 "$ENV_FILE"
{
  echo "services:"
  echo "  app:"
  echo "    image: ${APP_IMAGE}"
  echo "  frontend:"
  echo "    image: ${FRONTEND_IMAGE}"
} >"$OVERRIDE"
{
  echo "isolation=independent-compose-project"
  echo "project=$PROJECT"
  echo "webPort=$WEB_PORT"
  echo "previewPort=$PREVIEW_PORT"
  echo "frontendImage=$FRONTEND_IMAGE $(docker image inspect "$FRONTEND_IMAGE" --format '{{.Id}}' 2>/dev/null || echo missing)"
  echo "appImage=$APP_IMAGE $(docker image inspect "$APP_IMAGE" --format '{{.Id}}' 2>/dev/null || echo missing)"
  echo "runnerSha256=$(shasum -a 256 "$ROOT/scripts/ga-log-redaction.sh" | awk '{print $1}')"
} >>"$GA_GATE_DIR/metadata.txt"

compose() { docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$ROOT/docker-compose.yml" -f "$OVERRIDE" "$@"; }
CLEANED=0
FINALIZED=0
FINAL_STATUS=""
cleanup_run() {
  [[ "$CLEANED" == "1" ]] && return 0
  CLEANED=1
  compose --profile stack logs --no-color >"$GA_GATE_DIR/logs/docker-compose.log" 2>&1 || true
  compose --profile stack down -v --remove-orphans >/dev/null 2>&1 || true
  local residue=0
  docker ps -a --format '{{.Names}}' 2>/dev/null | grep -q "^${PROJECT}-" && residue=$((residue + 1))
  docker volume ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_" && residue=$((residue + 1))
  docker network inspect "${PROJECT}_default" >/dev/null 2>&1 && residue=$((residue + 1))
  rm -rf "$STACK_DIR"
  if [[ "$residue" -gt 0 ]]; then
    ga_check_fail "LOG-REDACTION-CLEANUP" "隔离 project 清理后仍有残留（${residue}）"
    return 1
  fi
  ga_check_pass "LOG-REDACTION-CLEANUP" "隔离 compose project 已清理（零残留）"
  return 0
}
finalize() {
  local rc="$1"
  [[ "$FINALIZED" == "1" ]] && return 0
  FINALIZED=1
  cleanup_run || true
  local st="$FINAL_STATUS"
  if [[ -z "$st" ]]; then
    if [[ "$rc" -ne 0 || "$GA_FAIL" -gt 0 ]]; then st="FAIL"; else st="PASS"; fi
  fi
  ga_gate_finish "$rc" "$st"
}
trap 'rc=$?; trap - EXIT; finalize "$rc"; exit "$rc"' EXIT

for img in "$APP_IMAGE" "$FRONTEND_IMAGE"; do
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    ga_check_fail "LOG-REDACTION-IMAGE" "缺少镜像 ${img}"
    FINAL_STATUS="BLOCKED"; GA_BLOCKED=1; exit 3
  fi
done
if ! compose config --quiet >/dev/null 2>&1; then
  ga_check_fail "LOG-REDACTION-CONFIG" "compose 配置不可渲染"
  FINAL_STATUS="BLOCKED"; GA_BLOCKED=1; exit 2
fi

compose --profile stack up -d --no-build --wait --wait-timeout 300 postgres rustfs app frontend \
  >"$GA_GATE_DIR/logs/compose-up.log" 2>&1
up_rc=$?
if [[ "$up_rc" -ne 0 ]]; then
  tail -40 "$GA_GATE_DIR/logs/compose-up.log" >>"$GA_GATE_DIR/run.log"
  ga_check_fail "LOG-REDACTION-UP" "独立 compose stack 启动失败（exit=${up_rc}）"
  exit 1
fi
BASE="http://127.0.0.1:$WEB_PORT"
for i in $(seq 1 60); do
  code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "$BASE/healthz" 2>/dev/null || true)"
  [[ "$code" == "200" ]] && break
  sleep 1
done
if [[ "$code" == "200" ]]; then
  ga_check_pass "LOG-REDACTION-UP" "frontend /healthz 200（真实 nginx 路径）"
else
  ga_check_fail "LOG-REDACTION-UP" "frontend 未就绪（healthz=${code:-000}）"
  exit 1
fi

# ---------- 合成秘密标记：发真实请求 ----------
M="SYNTH_LOG_$(ga_random_hex | tr '[:lower:]' '[:upper:]')"
MT="${M}_TOKEN"; MC="${M}_CODE"; MCK="${M}_COOKIE"; MB="${M}_BEARER"; MR="${M}_REFERER"; MU="${M}_UA"
SENT=0
req() { # req <method> <path> [extra curl args...]
  local method="$1" path="$2"; shift 2
  curl -sS -o /dev/null --max-time 10 -X "$method" --path-as-is \
    -H "User-Agent: ${MU}" -H "Referer: https://ref.example/${MR}" -H "X-Forwarded-For: 203.0.113.77" \
    "$@" "http://127.0.0.1:$WEB_PORT${path}" >/dev/null 2>&1 || true
  SENT=$((SENT + 1))
}
req GET "/?token=${MT}"
req GET "/api/works?token=${MT}"
req GET "/oauth/authorize?response_type=code&client_id=${MC}&state=${MT}&code=${MC}"
req GET "/pv/${MT}/README.md"
req GET "/api/transfers/downloads/${MT}"
req GET "/api/transfers/uploads/x?token=${MT}"
req GET "/does-not-exist-${MT}?token=${MT}"
req GET "/api/me" -H "Cookie: yaji_session=${MCK}; yaji_csrf=${MT}" -H "Authorization: Bearer ${MB}"
req POST "/mcp" -H "Authorization: Bearer ${MB}" -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'
if [[ "$SENT" -ge 8 ]]; then
  ga_check_pass "LOG-REDACTION-SENT" "已发送 ${SENT} 个带合成秘密标记的真实请求"
else
  ga_check_fail "LOG-REDACTION-SENT" "请求发送数量不足（${SENT}）"
fi

# ---------- 扫描器（正反控复用） ----------
scan_log_clean() { # scan_log_clean <file> <markers...>；0=干净
  python3 - "$@" <<'PY'
import re,sys
path=sys.argv[1]; markers=[m for m in sys.argv[2:] if m]
text=open(path,encoding="utf-8",errors="replace").read() if path else ""
issues=[]
for m in markers:
    if m in text:
        issues.append(f"marker leaked: {m}")
# access 行（docker logs 中 method ... HTTP/1.1 形态）
access=[ln for ln in text.splitlines() if re.search(r' (GET|POST|HEAD|PUT|DELETE|OPTIONS) ', ln) or re.match(r'^(GET|POST|HEAD|PUT|DELETE|OPTIONS) ', ln)]
allowed=re.compile(r'^(GET|POST|HEAD|PUT|DELETE|OPTIONS) (\S+) HTTP/\d\.\d (\d{3}) (\d+) request_time=[0-9.]+ request_id=\S+$')
for ln in access:
    line=ln.strip()
    # docker compose logs 前缀（frontend-1  | ）允许存在
    if ' | ' in line:
        line=line.split(' | ',1)[1].strip()
    if '?' in line:
        issues.append(f"query in access log: {line[:160]}")
    if not allowed.match(line):
        issues.append(f"non-whitelisted access line: {line[:160]}")
    for bad in ('referer.example', 'Mozilla', 'SYNTH'):
        if bad in line:
            issues.append(f"forbidden field value {bad}: {line[:160]}")
# app 日志字段白名单（msg=http 行）
for ln in text.splitlines():
    if 'msg=http' not in ln:
        continue
    for bad in ('url=', 'query=', 'cookie=', 'authorization=', 'referer=', 'user_agent=', 'client_ip=', 'remote_addr='):
        if bad in ln:
            issues.append(f"app log forbidden field {bad}: {ln[:160]}")
if issues:
    for i in issues[:10]:
        print(i)
    raise SystemExit(1)
print("clean")
PY
}

# 负控自测：旧格式脏日志必须被检出，白名单干净行必须通过。
SELFTEST="$STACK_DIR/selftest.log"
printf 'GET /api/me?token=%s HTTP/1.1 200 1 "https://ref.example/%s" "Mozilla %s"\n' "$MT" "$MR" "$MU" >"$SELFTEST"
printf 'GET /api/works HTTP/1.1 200 12 request_time=0.001 request_id=abc123\n' >>"$SELFTEST"
if scan_log_clean "$SELFTEST" "$MT" "$MR" "$MU" >/dev/null 2>&1; then
  ga_check_fail "LOG-REDACTION-SELFTEST" "旧格式脏日志未被扫描器检出（负控失效）"
else
  ga_check_pass "LOG-REDACTION-SELFTEST" "旧格式脏日志被扫描器检出（负控有效）"
fi

# ---------- 采集日志并断言 ----------
compose logs --no-color --no-log-prefix frontend >"$GA_GATE_DIR/logs/frontend.log" 2>&1 || true
compose logs --no-color --no-log-prefix app >"$GA_GATE_DIR/logs/app.log" 2>&1 || true
compose logs --no-color --no-log-prefix --since 24h frontend >"$GA_GATE_DIR/logs/frontend-all.log" 2>&1 || true

if scan_log_clean "$GA_GATE_DIR/logs/frontend.log" "$MT" "$MC" "$MCK" "$MB" "$MR" "$MU" >"$GA_GATE_DIR/logs/frontend-scan.log" 2>&1; then
  ga_check_pass "LOG-REDACTION-ACCESS-CLEAN" "nginx access/error 日志无合成秘密标记且字段白名单"
else
  ga_check_fail "LOG-REDACTION-ACCESS-CLEAN" "nginx 日志泄漏/字段超白名单" "$(head -3 "$GA_GATE_DIR/logs/frontend-scan.log" | tr '\n' ' ')"
fi
if scan_log_clean "$GA_GATE_DIR/logs/app.log" "$MT" "$MC" "$MCK" "$MB" "$MR" "$MU" >"$GA_GATE_DIR/logs/app-scan.log" 2>&1; then
  ga_check_pass "LOG-REDACTION-APP-CLEAN" "app/preview/oauth 日志无合成秘密标记"
else
  ga_check_fail "LOG-REDACTION-APP-CLEAN" "app 日志泄漏合成秘密标记" "$(head -3 "$GA_GATE_DIR/logs/app-scan.log" | tr '\n' ' ')"
fi
# 白名单实证：至少 N 行 access 行（证明日志确实在记，不是空文件误判干净）
access_count="$(grep -cE '(GET|POST) .* HTTP/1\.[01] [0-9]{3} ' "$GA_GATE_DIR/logs/frontend.log" 2>/dev/null || true)"
if [[ "${access_count:-0}" -ge 5 ]]; then
  ga_check_pass "LOG-REDACTION-WHITELIST" "采集到 ${access_count} 条白名单 access 行（日志真实生效）"
else
  ga_check_fail "LOG-REDACTION-WHITELIST" "access 行过少（${access_count:-0}），无法证明白名单生效"
fi

# ---------- 502 错误路径：停 app 后 nginx error 日志不得含请求内容 ----------
compose stop app >/dev/null 2>&1 || true
sleep 2
BEFORE_LINES="$(compose logs --no-color --no-log-prefix frontend 2>/dev/null | wc -l | tr -d ' ')"
curl -sS -o /dev/null --max-time 10 "http://127.0.0.1:$WEB_PORT/api/works?token=${MT}" \
  -H "User-Agent: ${MU}" -H "Referer: https://ref.example/${MR}" >/dev/null 2>&1 || true
sleep 2
compose logs --no-color --no-log-prefix frontend >"$GA_GATE_DIR/logs/frontend-errorpath.log" 2>&1 || true
TAIL="$(tail -n +$((BEFORE_LINES + 1)) "$GA_GATE_DIR/logs/frontend-errorpath.log" 2>/dev/null || true)"
printf '%s\n' "$TAIL" >"$STACK_DIR/frontend-errorpath-tail.log"
if scan_log_clean "$STACK_DIR/frontend-errorpath-tail.log" "$MT" "$MU" "$MR" >"$GA_GATE_DIR/logs/errorpath-scan.log" 2>&1; then
  ga_check_pass "LOG-REDACTION-ERROR-PATH" "app 502 错误路径的 nginx 日志不含请求内容/合成标记"
else
  ga_check_fail "LOG-REDACTION-ERROR-PATH" "502 错误路径日志泄漏请求内容" "$(head -3 "$GA_GATE_DIR/logs/errorpath-scan.log" | tr '\n' ' ')"
fi

# 清理由 trap 在 finish 前完成。
if [[ "$GA_FAIL" -gt 0 ]]; then exit 1; fi
exit 0
