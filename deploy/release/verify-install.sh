#!/usr/bin/env bash
# 雅集离线发行包安装后校验（GA）：只做只读 HTTP / 容器健康检查，不写业务数据、不打印秘密。
#
# 用于 install.sh 之后的验收、升级/回滚后的 smoke，以及运维日常巡检。
# 检查项（全部必须 PASS，不提供 SKIP）：
#   1) compose config 可渲染；postgres/rustfs/app/frontend 运行且健康；
#   2) 经 frontend 访问 GET /healthz 返回 200 且 status=ok；
#   3) GET /（SPA）200 且包含挂载点；GET /api/auth/session 200 且实例 ID 与配置一致；
#   4) 独立预览站 /healthz 200；
#   5) 发行包实例不存在默认开发样例账号（linjian + 默认开发密码必须登录失败）。
#
# 用法：bash verify-install.sh --env yaji.env [--project yaji] [--expect-instance ID]
set -uo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
EXPECT_INSTANCE=""
TIMEOUT="${YAJI_VERIFY_TIMEOUT:-120}"

usage() {
  cat <<'EOF'
雅集安装后校验
用法：bash verify-install.sh [选项]
  --env <file>              配置文件（默认 <包目录>/yaji.env）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --expect-instance <id>    期望实例 ID（默认取 YAJI_INSTANCE_ID，再默认 yaji-intranet）
  -h, --help                显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --expect-instance) EXPECT_INSTANCE="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
command -v curl >/dev/null 2>&1 || die "缺少 curl（安装后校验依赖 curl）"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"
if [[ -z "$EXPECT_INSTANCE" ]]; then EXPECT_INSTANCE="$(ENV_VALUE YAJI_INSTANCE_ID)"; fi
EXPECT_INSTANCE="${EXPECT_INSTANCE:-yaji-intranet}"
WEB_PORT="$(ENV_VALUE YAJI_WEB_PORT)"; WEB_PORT="${WEB_PORT:-18080}"
BASE_URL="http://127.0.0.1:${WEB_PORT}"

COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$DIR/docker-compose.yml")
TMP="$(mktemp -d)"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf 'PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL  %s\n' "$*" >&2; }
http_get() { curl -sS --max-time 15 -o "$2" -w '%{http_code}' "$1" 2>/dev/null || echo 000; }

echo "雅集安装后校验：project=${PROJECT}，入口 ${BASE_URL}，期望实例 ${EXPECT_INSTANCE}"

if "${COMPOSE[@]}" config --quiet >/dev/null 2>&1; then
  pass "compose config 可渲染"
else
  fail "compose config 渲染失败（检查 yaji.env / docker-compose.yml）"
  printf '结果：PASS %d / FAIL %d\n' "$PASS" "$FAIL"
  exit 1
fi

for svc in postgres rustfs app frontend; do
  c="${PROJECT}-${svc}-1"
  if ! docker ps --format '{{.Names}}' | grep -qx "$c"; then
    fail "容器 ${c} 未运行"
    continue
  fi
  state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$c" 2>/dev/null || echo unknown)"
  if [[ "$state" == "healthy" || "$state" == "running" ]]; then
    pass "容器 ${c} 状态 ${state}"
  else
    fail "容器 ${c} 状态 ${state}"
  fi
done

deadline=$((SECONDS + TIMEOUT))
health_code=000 health_status=""
while (( SECONDS < deadline )); do
  health_code="$(http_get "$BASE_URL/healthz" "$TMP/health.json")"
  health_status="$(grep -o '"status":"[^"]*"' "$TMP/health.json" 2>/dev/null | head -1 | cut -d'"' -f4)"
  [[ "$health_code" == "200" && "$health_status" == "ok" ]] && break
  sleep 2
done
if [[ "$health_code" == "200" && "$health_status" == "ok" ]]; then
  pass "GET /healthz 200 且 status=ok"
else
  fail "GET /healthz 200+status=ok（实际 code=${health_code} status=${health_status:-empty}；degraded 表示依赖异常，详见 docs/observability.md）"
fi

code="$(http_get "$BASE_URL/" "$TMP/index.html")"
if [[ "$code" == "200" ]] && grep -qi 'id="root"' "$TMP/index.html"; then
  pass "GET / 200 且包含 SPA 挂载点"
else
  fail "GET / 200 且包含 SPA 挂载点（实际 code=${code}）"
fi

code="$(http_get "$BASE_URL/api/auth/session" "$TMP/session.json")"
instance="$(grep -o '"instance":{[^}]*}' "$TMP/session.json" 2>/dev/null | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)"
if [[ "$code" == "200" && "$instance" == "$EXPECT_INSTANCE" ]]; then
  pass "GET /api/auth/session 200 且 instance=${EXPECT_INSTANCE}"
else
  fail "GET /api/auth/session 实例校验（code=${code} instance=${instance:-empty}，期望 ${EXPECT_INSTANCE}）"
fi

preview_port="$(docker port "${PROJECT}-app-1" 8089/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
if [[ -n "$preview_port" ]] && curl -fsS -o /dev/null --max-time 10 "http://127.0.0.1:${preview_port}/healthz" 2>/dev/null; then
  pass "独立预览站 /healthz 200（127.0.0.1:${preview_port}）"
else
  fail "独立预览站 /healthz（端口 ${preview_port:-未解析}）"
fi

# 发行包不 seed；出现默认开发样例账号说明部署方式被误用。
code="$(curl -sS --max-time 10 -o "$TMP/devlogin.json" -w '%{http_code}' \
  -H 'Content-Type: application/json' \
  --data '{"username":"linjian","password":"yaji-dev-only"}' \
  "$BASE_URL/api/auth/login" 2>/dev/null || echo 000)"
if [[ "$code" == "401" || "$code" == "403" || "$code" == "429" ]]; then
  pass "默认开发样例账号不存在/不可登录（HTTP ${code}）"
else
  fail "默认开发样例账号登录返回 HTTP ${code}（发行包实例不应含 seed 账号）"
fi

printf '结果：PASS %d / FAIL %d\n' "$PASS" "$FAIL"
if (( FAIL > 0 )); then
  printf '提示：docker compose --env-file %s -p %s -f %s/docker-compose.yml logs --tail=120\n' "$ENV_FILE" "$PROJECT" "$DIR" >&2
  exit 1
fi
exit 0
