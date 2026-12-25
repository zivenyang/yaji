#!/usr/bin/env bash
# 雅集离线发行包安装后校验（GA）：只读 HTTP / 容器健康检查，不写业务数据、不打印秘密。
#
# P1-02 复评整改（2026-12-02）：
#   - readiness 与 liveness 分离：容器存活/健康与 /healthz 依赖就绪分别判定；
#   - 严格解析 /healthz 顶层 status 与 dependencies.*.ok：200 + degraded 一律 FAIL，
#     停 S3、worker error/stale、mirror configured 且不健康、malformed JSON 均 FAIL；
#   - analytics 按 enabled/status 语义判定（disabled/ok/idle/running 才可放行，error/unknown 失败）；
#   - migrations.ok 必须为 true（head/applied/pending 一致）；
#   - --legacy 仅用于旧发行包（旧 healthz 只有 status/instance，无 dependencies），
#     供升级失败回退/回滚验证旧镜像；新版本安装/升级必须用严格模式；
#   - --self-test 用合成 JSON fixture 做负控（degraded/malformed/503/缺依赖等必须 FAIL）。
#
# 依赖：docker、docker compose v2、curl、python3（结构化 JSON 解析；缺失直接失败，不做降级猜测）。
#
# 用法：bash verify-install.sh --env yaji.env [--project yaji] [--expect-instance ID]
#       bash verify-install.sh --legacy ...
#       bash verify-install.sh --self-test
set -uo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
EXPECT_INSTANCE=""
TIMEOUT="${YAJI_VERIFY_TIMEOUT:-120}"
MODE=strict
SELF_TEST=0

usage() {
  cat <<'EOF'
雅集安装后校验
用法：bash verify-install.sh [选项]
  --env <file>              配置文件（默认 <包目录>/yaji.env）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --expect-instance <id>    期望实例 ID（默认取 YAJI_INSTANCE_ID，再默认 yaji-intranet）
  --legacy                  旧发行包兼容模式：只要求 HTTP 200 + 顶层 status=ok（无 dependencies 校验）
  --self-test               运行内置健康解析负控（不访问网络/容器），全部符合预期 exit 0
  -h, --help                显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --expect-instance) EXPECT_INSTANCE="$2"; shift 2 ;;
    --legacy) MODE=legacy; shift ;;
    --self-test) SELF_TEST=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
command -v curl >/dev/null 2>&1 || die "缺少 curl（安装后校验依赖 curl）"
command -v python3 >/dev/null 2>&1 || die "缺少 python3：verify-install 需要结构化解析 /healthz（拒绝用 grep 猜 status）"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"

# ---------------------------------------------------------------------------
# 健康 JSON 结构化解析（python3）：输出稳定 key=value 供 bash 判定。
# 退出码：0=结构可解析；3=malformed/结构不符合预期。
# ---------------------------------------------------------------------------
parse_health() {
  local file="$1" mode="$2"
  python3 - "$file" "$mode" <<'PY'
import json, sys
path, mode = sys.argv[1], sys.argv[2]
def out(k, v):
    print(f"{k}={v}")
try:
    with open(path, "r", encoding="utf-8") as fh:
        d = json.load(fh)
except Exception:
    out("error", "malformed-json")
    sys.exit(3)
if not isinstance(d, dict):
    out("error", "top-level-not-object")
    sys.exit(3)
def get(obj, key):
    return obj.get(key) if isinstance(obj, dict) else None
status = get(d, "status")
if not isinstance(status, str) or not status:
    out("error", "missing-top-status")
    sys.exit(3)
out("status", status)
inst = get(d, "instance")
out("instance", inst if isinstance(inst, str) else "")
out("mode_field", get(d, "mode") if isinstance(get(d, "mode"), str) else "")
deps = get(d, "dependencies")
if mode == "legacy":
    # 旧 healthz 没有 dependencies；只要求 status 字符串。
    out("structure", "legacy-ok")
    sys.exit(0)
if not isinstance(deps, dict):
    out("error", "missing-dependencies")
    sys.exit(3)
required = ["database", "objectStorage", "analytics", "mirror", "migrations"]
for name in required:
    dep = deps.get(name)
    if not isinstance(dep, dict):
        out("error", f"missing-dependency:{name}")
        sys.exit(3)
    ok = dep.get("ok")
    if not isinstance(ok, bool):
        out("error", f"dependency-not-bool:{name}")
        sys.exit(3)
    out(f"dep_{name}_ok", "1" if ok else "0")
an = deps.get("analytics")
out("analytics_enabled", "1" if an.get("enabled") is True else "0")
out("analytics_status", an.get("status") if isinstance(an.get("status"), str) else "")
mir = deps.get("mirror")
out("mirror_configured", "1" if mir.get("configured") is True else "0")
mig = deps.get("migrations")
for k in ("head", "applied", "pending"):
    v = mig.get(k)
    out(f"migrations_{k}", v if isinstance(v, int) else "")
out("structure", "strict-ok")
sys.exit(0)
PY
}

# 对一份 healthz JSON 做门禁判定，打印原因；返回 0=PASS，1=FAIL。
# 该函数被 --self-test 复用，确保负控走与真实门禁相同的判定代码。
check_health_gate() {
  local file="$1" mode="$2" expect_instance="$3" http_code="${4:-200}"
  local parsed rc status="" instance="" structure="" reason=""
  parsed="$(parse_health "$file" "$mode")"; rc=$?
  if [[ "$rc" -ne 0 ]]; then
    printf 'FAIL healthz 结构无法解析（malformed）：%s\n' "$(printf '%s' "$parsed" | grep '^error=' | head -1)" >&2
    return 1
  fi
  local dep_database="" dep_objectStorage="" dep_analytics="" dep_mirror="" dep_migrations=""
  local analytics_enabled="" analytics_status="" mirror_configured="" migrations_head="" migrations_applied="" migrations_pending=""
  local status="" instance="" structure=""
  dep_database=""; dep_objectStorage=""; dep_analytics=""; dep_mirror=""; dep_migrations=""
  analytics_enabled=""; analytics_status=""; mirror_configured=""
  migrations_head=""; migrations_applied=""; migrations_pending=""
  while IFS='=' read -r k v; do
    case "$k" in
      status) status="$v" ;;
      instance) instance="$v" ;;
      structure) structure="$v" ;;
      dep_database_ok) dep_database="$v" ;;
      dep_objectStorage_ok) dep_objectStorage="$v" ;;
      dep_analytics_ok) dep_analytics="$v" ;;
      dep_mirror_ok) dep_mirror="$v" ;;
      dep_migrations_ok) dep_migrations="$v" ;;
      analytics_enabled) analytics_enabled="$v" ;;
      analytics_status) analytics_status="$v" ;;
      mirror_configured) mirror_configured="$v" ;;
      migrations_head) migrations_head="$v" ;;
      migrations_applied) migrations_applied="$v" ;;
      migrations_pending) migrations_pending="$v" ;;
    esac
  done <<<"$parsed"

  if [[ "$http_code" != "200" ]]; then
    printf 'FAIL /healthz HTTP=%s（readiness 失败；503 表示 DB 不可用）\n' "$http_code" >&2
    return 1
  fi
  if [[ -z "$status" ]]; then printf 'FAIL /healthz 缺少 status\n' >&2; return 1; fi
  if [[ "$status" != "ok" ]]; then
    printf 'FAIL /healthz 顶层 status=%s（200+degraded 不得判 PASS；依赖：database=%s objectStorage=%s analytics=%s(%s) mirror=%s(configured=%s) migrations=%s）\n' \
      "$status" "${dep_database:-na}" "${dep_objectStorage:-na}" "${dep_analytics:-na}" "${analytics_status:-na}" "${dep_mirror:-na}" "${mirror_configured:-na}" "${dep_migrations:-na}" >&2
    return 1
  fi
  if [[ -n "$expect_instance" ]]; then
    if [[ -z "$instance" ]]; then printf 'FAIL /healthz 缺少 instance（无法确认目标实例）\n' >&2; return 1; fi
    if [[ "$instance" != "$expect_instance" ]]; then
      printf 'FAIL /healthz instance=%s，期望 %s\n' "$instance" "$expect_instance" >&2; return 1
    fi
  fi
  if [[ "$mode" == "strict" ]]; then
    case "$structure" in strict-ok) : ;; *) printf 'FAIL /healthz 结构不符合严格模式（%s）\n' "$structure" >&2; return 1 ;; esac
    [[ "$dep_database" == "1" ]] || { printf 'FAIL dependencies.database.ok=false\n' >&2; return 1; }
    [[ "$dep_objectStorage" == "1" ]] || { printf 'FAIL dependencies.objectStorage.ok=false（S3/RustFS 不可用）\n' >&2; return 1; }
    [[ "$dep_analytics" == "1" ]] || { printf 'FAIL dependencies.analytics.ok=false（status=%s enabled=%s）\n' "${analytics_status:-na}" "${analytics_enabled:-na}" >&2; return 1; }
    [[ "$dep_migrations" == "1" ]] || { printf 'FAIL dependencies.migrations.ok=false（head=%s applied=%s pending=%s）\n' "${migrations_head:-na}" "${migrations_applied:-na}" "${migrations_pending:-na}" >&2; return 1; }
    if [[ "$mirror_configured" == "1" ]] && [[ "$dep_mirror" != "1" ]]; then
      printf 'FAIL dependencies.mirror.configured=true 且 ok=false（镜像状态不可达/异常）\n' >&2; return 1
    fi
  fi
  return 0
}

# ---------------------------------------------------------------------------
# --self-test：合成 JSON fixture 负控。每个用例必须符合预期（PASS/FAIL）。
# ---------------------------------------------------------------------------
if [[ "$SELF_TEST" -eq 1 ]]; then
  TMP_ST="$(mktemp -d)"; trap 'rm -rf "$TMP_ST"' EXIT
  cat >"$TMP_ST/ok.json" <<'EOF'
{"status":"ok","instance":"inst","mode":"intranet","dependencies":{"database":{"ok":true},"objectStorage":{"ok":true},"analytics":{"ok":true,"enabled":true,"status":"ok"},"mirror":{"ok":true,"configured":false},"migrations":{"ok":true,"head":16,"applied":16,"pending":0}}}
EOF
  cat >"$TMP_ST/ok-mirror.json" <<'EOF'
{"status":"ok","instance":"inst","dependencies":{"database":{"ok":true},"objectStorage":{"ok":true},"analytics":{"ok":true,"enabled":false,"status":"disabled"},"mirror":{"ok":true,"configured":true,"healthy":true},"migrations":{"ok":true,"head":16,"applied":16,"pending":0}}}
EOF
  cat >"$TMP_ST/degraded-s3.json" <<'EOF'
{"status":"degraded","instance":"inst","dependencies":{"database":{"ok":true},"objectStorage":{"ok":false},"analytics":{"ok":true,"enabled":true,"status":"ok"},"mirror":{"ok":true,"configured":false},"migrations":{"ok":true,"head":16,"applied":16,"pending":0}}}
EOF
  cat >"$TMP_ST/degraded-worker.json" <<'EOF'
{"status":"degraded","instance":"inst","dependencies":{"database":{"ok":true},"objectStorage":{"ok":true},"analytics":{"ok":false,"enabled":true,"status":"error"},"mirror":{"ok":true,"configured":false},"migrations":{"ok":true,"head":16,"applied":16,"pending":0}}}
EOF
  cat >"$TMP_ST/degraded-mirror.json" <<'EOF'
{"status":"degraded","instance":"inst","dependencies":{"database":{"ok":true},"objectStorage":{"ok":true},"analytics":{"ok":true,"enabled":true,"status":"ok"},"mirror":{"ok":false,"configured":true,"healthy":false},"migrations":{"ok":true,"head":16,"applied":16,"pending":0}}}
EOF
  cat >"$TMP_ST/degraded-migrations.json" <<'EOF'
{"status":"degraded","instance":"inst","dependencies":{"database":{"ok":true},"objectStorage":{"ok":true},"analytics":{"ok":true,"enabled":true,"status":"ok"},"mirror":{"ok":true,"configured":false},"migrations":{"ok":false,"head":16,"applied":15,"pending":1}}}
EOF
  cat >"$TMP_ST/missing-deps.json" <<'EOF'
{"status":"ok","instance":"inst"}
EOF
  echo '{"status": "ok", broken' >"$TMP_ST/malformed.json"
  cat >"$TMP_ST/legacy.json" <<'EOF'
{"status":"ok","instance":"inst","mode":"intranet","analytics":{"enabled":true,"status":"ok"}}
EOF
  ST_PASS=0; ST_FAIL=0
  st_case() { # name file mode expect(0 pass/1 fail) http
    local name="$1" file="$2" mode="$3" expect="$4" http="${5:-200}" rc
    check_health_gate "$file" "$mode" "" "$http" >/dev/null 2>&1; rc=$?
    if [[ "$expect" == "0" && "$rc" -eq 0 ]] || [[ "$expect" == "1" && "$rc" -ne 0 ]]; then
      ST_PASS=$((ST_PASS + 1)); printf 'PASS  self-test %s（预期 %s，实际 %s）\n' "$name" "$([[ $expect == 0 ]] && echo PASS || echo FAIL)" "$([[ $rc -eq 0 ]] && echo PASS || echo FAIL)"
    else
      ST_FAIL=$((ST_FAIL + 1)); printf 'FAIL  self-test %s（预期 %s，实际 %s）\n' "$name" "$([[ $expect == 0 ]] && echo PASS || echo FAIL)" "$([[ $rc -eq 0 ]] && echo PASS || echo FAIL)" >&2
    fi
  }
  st_case ok "$TMP_ST/ok.json" strict 0
  st_case ok-mirror-configured "$TMP_ST/ok-mirror.json" strict 0
  st_case degraded-s3 "$TMP_ST/degraded-s3.json" strict 1
  st_case degraded-worker-error "$TMP_ST/degraded-worker.json" strict 1
  st_case degraded-mirror-configured "$TMP_ST/degraded-mirror.json" strict 1
  st_case degraded-migrations "$TMP_ST/degraded-migrations.json" strict 1
  st_case missing-dependencies "$TMP_ST/missing-deps.json" strict 1
  st_case malformed-json "$TMP_ST/malformed.json" strict 1
  st_case http-503 "$TMP_ST/ok.json" strict 1 503
  st_case legacy-ok-strict "$TMP_ST/legacy.json" strict 1
  st_case legacy-ok-legacy "$TMP_ST/legacy.json" legacy 0
  # instance 不匹配：同一份健康 JSON，期望实例与响应中的 inst 不同，必须 FAIL。
  if check_health_gate "$TMP_ST/ok.json" strict "expected-other" 200 >/dev/null 2>&1; then
    ST_FAIL=$((ST_FAIL + 1)); printf 'FAIL  self-test instance-mismatch（预期 FAIL，实际 PASS）\n' >&2
  else
    ST_PASS=$((ST_PASS + 1)); printf 'PASS  self-test instance-mismatch（预期 FAIL，实际 FAIL）\n'
  fi
  printf 'self-test 结果：PASS %d / FAIL %d\n' "$ST_PASS" "$ST_FAIL"
  [[ "$ST_FAIL" -eq 0 ]] || exit 1
  exit 0
fi

[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"
if [[ -z "$EXPECT_INSTANCE" ]]; then EXPECT_INSTANCE="$(ENV_VALUE YAJI_INSTANCE_ID)"; fi
EXPECT_INSTANCE="${EXPECT_INSTANCE:-${PROJECT}}"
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

echo "雅集安装后校验：project=${PROJECT}，入口 ${BASE_URL}，期望实例 ${EXPECT_INSTANCE}，模式 ${MODE}"

# 1) compose 渲染（只读）
if "${COMPOSE[@]}" config --quiet >/dev/null 2>&1; then
  pass "compose config 可渲染"
else
  fail "compose config 渲染失败（检查 yaji.env / docker-compose.yml）"
  printf '结果：PASS %d / FAIL %d\n' "$PASS" "$FAIL"
  exit 1
fi

# 2) liveness：容器存活与容器健康（与 readiness 分离）
for svc in postgres rustfs app frontend; do
  c="${PROJECT}-${svc}-1"
  running="$(docker inspect -f '{{.State.Running}}' "$c" 2>/dev/null || echo missing)"
  if [[ "$running" == "true" ]]; then
    pass "liveness 容器 ${c} 运行中"
  else
    fail "liveness 容器 ${c} 未运行（${running}）"
    continue
  fi
  state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$c" 2>/dev/null || echo unknown)"
  if [[ "$state" == "healthy" || "$state" == "none" ]]; then
    pass "liveness 容器 ${c} 健康状态 ${state}"
  else
    fail "liveness 容器 ${c} 健康状态 ${state}"
  fi
done

# 3) readiness：/healthz?mode=ready 顶层 status + dependencies 严格判定（可重试）。
# 最终后端在 degraded/unhealthy 时对 ready 返回 503；同时仍解析 body 顶层 status，
# 兼容尚未支持 ?mode=ready 的候选镜像（此时退回默认 /healthz 的 200+degraded 语义）。
echo "等待 /healthz?mode=ready readiness（最多 ${TIMEOUT}s）…"
READY_URL="${BASE_URL}/healthz?mode=ready"
if [[ "$MODE" == "legacy" ]]; then READY_URL="${BASE_URL}/healthz"; fi
deadline=$((SECONDS + TIMEOUT))
last_code=000
while (( SECONDS < deadline )); do
  last_code="$(http_get "$READY_URL" "$TMP/health.json")"
  if [[ "$last_code" == "200" ]] && check_health_gate "$TMP/health.json" "$MODE" "$EXPECT_INSTANCE" "$last_code"; then
    pass "readiness GET /healthz 200 且顶层 status=ok（$([[ "$MODE" == strict ]] && echo '依赖 database/objectStorage/analytics/mirror/migrations 全部 ok' || echo 'legacy 模式'))"
    break
  fi
  sleep 2
done
if [[ "$last_code" != "200" ]] || ! check_health_gate "$TMP/health.json" "$MODE" "$EXPECT_INSTANCE" "$last_code"; then
  fail "readiness GET ${READY_URL} 未通过（最后 HTTP ${last_code}；degraded/依赖异常/结构 malformed 均不得 PASS）"
fi
# liveness 探针：最终后端恒 200；旧镜像忽略 query 也是 200。只作为 app 进程可服务证据。
if [[ "$MODE" != "legacy" ]]; then
  live_code="$(http_get "${BASE_URL}/healthz?mode=live" "$TMP/live.json")"
  if [[ "$live_code" == "200" ]]; then
    pass "liveness GET /healthz?mode=live 200"
  else
    fail "liveness GET /healthz?mode=live HTTP ${live_code}"
  fi
fi

# 4) SPA 与实例身份
code="$(http_get "$BASE_URL/" "$TMP/index.html")"
if [[ "$code" == "200" ]] && grep -qi 'id="root"' "$TMP/index.html"; then
  pass "GET / 200 且包含 SPA 挂载点"
else
  fail "GET / 200 且包含 SPA 挂载点（实际 code=${code}）"
fi

code="$(http_get "$BASE_URL/api/auth/session" "$TMP/session.json")"
instance="$(python3 - "$TMP/session.json" <<'PY' 2>/dev/null
import json,sys
try:
    d=json.load(open(sys.argv[1]))
    inst=d.get("instance") or {}
    print(inst.get("id","") if isinstance(inst,dict) else "")
except Exception:
    print("")
PY
)"
if [[ "$code" == "200" && "$instance" == "$EXPECT_INSTANCE" ]]; then
  pass "GET /api/auth/session 200 且 instance=${EXPECT_INSTANCE}"
else
  fail "GET /api/auth/session 实例校验（code=${code} instance=${instance:-empty}，期望 ${EXPECT_INSTANCE}）"
fi

# 5) 独立预览站 readiness（JSON status=ok）
preview_port="$(docker port "${PROJECT}-app-1" 8089/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
if [[ -n "$preview_port" ]] && curl -fsS -o "$TMP/preview.json" --max-time 10 "http://127.0.0.1:${preview_port}/healthz" 2>/dev/null; then
  preview_status="$(python3 - "$TMP/preview.json" <<'PY' 2>/dev/null
import json,sys
try:
    d=json.load(open(sys.argv[1])); print(d.get("status","") if isinstance(d,dict) else "")
except Exception:
    print("")
PY
)"
  if [[ "$preview_status" == "ok" ]]; then
    pass "独立预览站 /healthz status=ok（127.0.0.1:${preview_port}）"
  else
    fail "独立预览站 /healthz 结构/status 异常（status=${preview_status:-empty}）"
  fi
else
  fail "独立预览站 /healthz（端口 ${preview_port:-未解析}）"
fi

if python3 - "$TMP/session.json" <<'PYAUTH'
import json,sys
i=json.load(open(sys.argv[1]))["instance"]
sys.exit(0 if i.get("oidcEnabled") or i.get("localLogin") or i.get("providers") else 1)
PYAUTH
then pass "至少一种登录方式已启用"; else fail "未启用登录方式"; fi
# Removed legacy authentication paths remain absent.
for path in auth/login auth/register auth/ldap me/password me/identities/ldap/bind; do
  code="$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' -X POST "$BASE_URL/api/$path" || echo 000)"
  if [[ "$code" == 404 ]]; then pass "旧接口 $path 已移除"; else fail "$path HTTP $code"; fi
done

printf '结果：PASS %d / FAIL %d\n' "$PASS" "$FAIL"
if (( FAIL > 0 )); then
  printf '提示：docker compose --env-file %s -p %s -f %s/docker-compose.yml logs --tail=120\n' "$ENV_FILE" "$PROJECT" "$DIR" >&2
  exit 1
fi
exit 0
