#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA docker-smoke（独立 compose project + 真实 nginx 前端栈）。
#
# 用仓库 docker-compose.yml（stack profile）起一次性 compose project：
#   - project/实例/端口/DB/S3/会话密码全部随机，独立卷与网络；不触碰 project yaji；
#   - 复用已构建的 yaji-app:local / yaji-frontend:local 镜像（--no-build），
#     镜像对应代码 SHA 记录在 metadata；本 gate 不做构建，缺镜像即 BLOCKED；
#   - 起 postgres/rustfs/app/frontend → 跑 seed → 对真实 frontend 端口执行
#     scripts/docker-smoke.sh（必须显式 project/instance/allowlist，禁止共享栈）；
#   - 结束 down -v 并校验 container/volume/network 零残留。
#
# 用法：bash scripts/ga-docker-smoke.sh [--run-id ID]
# 退出码：0 PASS；1 FAIL；2 前置/隔离拒绝；3 BLOCKED（镜像/构建缺失）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

ROLE="smoke"
NEG_FULL0="${GA_DOCKER_SMOKE_NEG_FULL0:-0}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    -h|--help) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "docker-smoke" "ga-docker-smoke.sh"
ga_require DOCKER-SMOKE-UP
ga_require DOCKER-SMOKE-HEALTHZ
ga_require DOCKER-SMOKE-INSTANCE
ga_require DOCKER-SMOKE-SEED
ga_require DOCKER-SMOKE-RUN
ga_require DOCKER-SMOKE-INNER
ga_require DOCKER-SMOKE-CLEANUP
ga_require_min_checks 8

FINALIZED=0
FINAL_STATUS=""
CLEANED=0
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
on_exit() {
  local rc=$?
  trap - EXIT
  finalize "$rc"
  exit "$rc"
}
trap on_exit EXIT

COMPOSE=(docker compose)
PROJECT="yaji-p4-smoke-$(ga_random_hex)"
INSTANCE="yaji-p4-smoke-$(ga_random_hex)"
STACK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/yaji-ga-smoke.XXXXXX")"
ENV_FILE="$STACK_DIR/compose.env"
chmod 700 "$STACK_DIR"

pick_port() {
  local p i
  for i in $(seq 1 30); do
    p="$(ga_free_port)"
    case " ${GA_FORBIDDEN_PORTS[*]} " in *" $p "*) continue ;; esac
    printf '%s' "$p"; return 0
  done
  printf '%s' "$p"
}
ensure_unique_port() { # <new> <existing...>
  local candidate="$1"; shift
  local existing
  for existing in "$@"; do
    [[ -n "$existing" && "$existing" == "$candidate" ]] && { ga_free_port; return 0; }
  done
  printf '%s' "$candidate"
}
WEB_PORT="$(pick_port)"; PREVIEW_PORT="$(pick_port)"; APP_DEBUG_PORT="$(pick_port)"
PG_PORT="$(pick_port)"; S3_PORT="$(pick_port)"; S3_CONSOLE_PORT="$(pick_port)"
WEB_PORT="$(ensure_unique_port "$WEB_PORT" "$PREVIEW_PORT" "$APP_DEBUG_PORT" "$PG_PORT" "$S3_PORT" "$S3_CONSOLE_PORT")"
PREVIEW_PORT="$(ensure_unique_port "$PREVIEW_PORT" "$WEB_PORT" "$APP_DEBUG_PORT" "$PG_PORT" "$S3_PORT" "$S3_CONSOLE_PORT")"
APP_DEBUG_PORT="$(ensure_unique_port "$APP_DEBUG_PORT" "$WEB_PORT" "$PREVIEW_PORT" "$PG_PORT" "$S3_PORT" "$S3_CONSOLE_PORT")"
PG_PORT="$(ensure_unique_port "$PG_PORT" "$WEB_PORT" "$PREVIEW_PORT" "$APP_DEBUG_PORT" "$S3_PORT" "$S3_CONSOLE_PORT")"
S3_PORT="$(ensure_unique_port "$S3_PORT" "$WEB_PORT" "$PREVIEW_PORT" "$APP_DEBUG_PORT" "$PG_PORT" "$S3_CONSOLE_PORT")"
S3_CONSOLE_PORT="$(ensure_unique_port "$S3_CONSOLE_PORT" "$WEB_PORT" "$PREVIEW_PORT" "$APP_DEBUG_PORT" "$PG_PORT" "$S3_PORT")"
DB_PASSWORD="$(ga_random_secret)"; S3_AK="smk$(ga_random_hex)"; S3_SK="$(ga_random_secret)"
SESSION_SECRET="$(ga_random_secret)"; DEV_PASSWORD="$(ga_random_secret)"

{
  echo "YAJI_INSTANCE_ID=$INSTANCE"
  echo "YAJI_DB_PASSWORD=$DB_PASSWORD"
  echo "YAJI_S3_ACCESS_KEY=$S3_AK"
  echo "YAJI_S3_SECRET_KEY=$S3_SK"
  echo "YAJI_SESSION_SECRET=$SESSION_SECRET"
  echo "YAJI_DEV_PASSWORD=$DEV_PASSWORD"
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
  echo "YAJI_INSTANCE_ALIAS="
} >"$ENV_FILE"
chmod 600 "$ENV_FILE"

{
  echo "isolation=independent-compose-project"
  echo "project=$PROJECT"
  echo "instanceId=$INSTANCE"
  echo "webPort=$WEB_PORT"
  echo "previewPort=$PREVIEW_PORT"
  echo "appDebugPort=$APP_DEBUG_PORT"
  echo "pgPort=$PG_PORT"
  echo "s3Port=$S3_PORT"
  echo "commit=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "worktreeDirty=$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
  echo "appImage=${GA_DOCKER_SMOKE_APP_IMAGE:-yaji-app:local} $(docker image inspect "${GA_DOCKER_SMOKE_APP_IMAGE:-yaji-app:local}" --format '{{.Id}}' 2>/dev/null || echo missing)"
  echo "frontendImage=${GA_DOCKER_SMOKE_FRONTEND_IMAGE:-yaji-frontend:local} $(docker image inspect "${GA_DOCKER_SMOKE_FRONTEND_IMAGE:-yaji-frontend:local}" --format '{{.Id}}' 2>/dev/null || echo missing)"
  echo "appImageRevision=$(docker image inspect "${GA_DOCKER_SMOKE_APP_IMAGE:-yaji-app:local}" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null || echo none)"
  echo "frontendImageRevision=$(docker image inspect "${GA_DOCKER_SMOKE_FRONTEND_IMAGE:-yaji-frontend:local}" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null || echo none)"
  echo "runnerSha256=$(shasum -a 256 "$ROOT/scripts/ga-docker-smoke.sh" | awk '{print $1}')"
  echo "innerRunnerSha256=$(shasum -a 256 "$ROOT/scripts/docker-smoke.sh" | awk '{print $1}')"
} >>"$GA_GATE_DIR/metadata.txt"

FRONTEND_IMAGE="${GA_DOCKER_SMOKE_FRONTEND_IMAGE:-yaji-frontend:local}"
APP_IMAGE="${GA_DOCKER_SMOKE_APP_IMAGE:-yaji-app:local}"
OVERRIDE="$STACK_DIR/override.yml"
{
  echo "services:"
  echo "  app:"
  echo "    image: ${APP_IMAGE}"
  echo "  frontend:"
  echo "    image: ${FRONTEND_IMAGE}"
} >"$OVERRIDE"
compose() { docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$ROOT/docker-compose.yml" -f "$OVERRIDE" "$@"; }

for img in "$APP_IMAGE" "$FRONTEND_IMAGE"; do
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    ga_check_fail "DOCKER-SMOKE-IMAGE" "缺少镜像 ${img}（BLOCKED：不提供构建选项，禁止构建失败被吞）"
    GA_BLOCKED=1
    GA_ABORT_STATUS="BLOCKED"
    exit 3
  fi
done

cleanup_run() {
  [[ "$CLEANED" == "1" ]] && return 0
  CLEANED=1
  set +u
  compose --profile stack logs >"$GA_GATE_DIR/logs/docker-compose.log" 2>&1 || true
  compose --profile stack ps -a >"$GA_GATE_DIR/logs/docker-compose-ps.log" 2>&1 || true
  compose --profile stack down -v --remove-orphans >/dev/null 2>&1 || true
  local residue=0
  docker ps -a --format '{{.Names}}' 2>/dev/null | grep -q "^${PROJECT}-" && residue=$((residue + 1))
  docker volume ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_" && residue=$((residue + 1))
  docker network inspect "${PROJECT}_default" >/dev/null 2>&1 && residue=$((residue + 1))
  rm -rf "$STACK_DIR"
  if [[ "$residue" -gt 0 ]]; then
    ga_check_fail "DOCKER-SMOKE-CLEANUP" "隔离 compose project 清理后仍有残留（${residue}）"
    return 1
  fi
  ga_check_pass "DOCKER-SMOKE-CLEANUP" "隔离 compose project 已清理（container/volume/network 零残留）"
  return 0
}

# 展开 compose 校验（fail-closed，不触碰共享 project）。
if ! compose config --quiet >/dev/null 2>&1; then
  ga_check_fail "DOCKER-SMOKE-CONFIG" "docker compose config 渲染失败"
  FINAL_STATUS="BLOCKED"
  exit 2
fi

ga_say "启动隔离 compose stack（project=$PROJECT web=$WEB_PORT preview=${PREVIEW_PORT}）"
compose --profile stack up -d --no-build --wait --wait-timeout 300 postgres rustfs app frontend \
  >"$GA_GATE_DIR/logs/compose-up.log" 2>&1
up_rc=$?
if [[ "$up_rc" -ne 0 ]]; then
  tail -40 "$GA_GATE_DIR/logs/compose-up.log" >>"$GA_GATE_DIR/run.log"
  ga_check_fail "DOCKER-SMOKE-UP" "compose stack 启动失败（exit=${up_rc}）"
  exit 1
fi
ga_check_pass "DOCKER-SMOKE-UP" "compose stack app/frontend 健康（frontend 127.0.0.1:${WEB_PORT}）"

# 前端可达 + 实例 ID 校验（docker-smoke 之前先证明目标正确）。
BASE="http://127.0.0.1:$WEB_PORT"
PREVIEW="http://127.0.0.1:$PREVIEW_PORT"
for i in $(seq 1 60); do
  code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "$BASE/healthz" 2>/dev/null || true)"
  [[ "$code" == "200" ]] && break
  sleep 1
done
ga_check_eq "DOCKER-SMOKE-HEALTHZ" "frontend /healthz 200" "200" "${code:-000}"
got_inst="$(curl -sS --max-time 10 "$BASE/api/auth/session" 2>/dev/null | python3 -c 'import json,sys;print((json.load(sys.stdin).get("instance") or {}).get("id") or "")' 2>/dev/null || true)"
ga_check_eq "DOCKER-SMOKE-INSTANCE" "实例 ID 与本 project 一致" "$INSTANCE" "$got_inst"

# 写入开发样例（幂等；仅隔离库）。
if ga_run_logged "compose-seed" "$GA_GATE_DIR/logs/seed.log" compose --profile stack run --rm --no-deps seed; then
  ga_check_pass "DOCKER-SMOKE-SEED" "隔离栈 seed 完成"
else
  ga_check_fail "DOCKER-SMOKE-SEED" "隔离栈 seed 失败（见 logs/seed.log）"
fi

# 正式 docker-smoke（必须显式 project/instance/allowlist；完整 smoke 必须真实执行）。
export YAJI_DOCKER_SMOKE_PROJECT="$PROJECT"
export YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID="$INSTANCE"
export YAJI_SMOKE_BASE_URL="$BASE"
export YAJI_PREVIEW_BASE_URL="$PREVIEW"
export YAJI_DEV_PASSWORD="$DEV_PASSWORD"
export YAJI_SMOKE_ALLOWED_ORIGINS="$BASE"
export YAJI_SMOKE_EXPECT_INSTANCE_ID="$INSTANCE"
if [[ "$NEG_FULL0" == "1" ]]; then
  # 负控：YAJI_SMOKE_FULL=0 时内层会跳过完整 smoke；本 gate 的校验必须判失败。
  export YAJI_SMOKE_FULL=0
else
  export YAJI_SMOKE_FULL=1
fi

ga_run_logged "docker-smoke" "$GA_GATE_DIR/logs/docker-smoke.log" bash scripts/docker-smoke.sh
smoke_rc=$?

# 严格校验内层输出（实现集中在 ga-lib，供 selfcheck 复用）。
ga_validate_docker_smoke_log "$GA_GATE_DIR/logs/docker-smoke.log" >"$GA_GATE_DIR/logs/inner-validation.log" 2>&1
inner_ok=$?
cat "$GA_GATE_DIR/logs/inner-validation.log" >>"$GA_GATE_DIR/run.log"
if [[ "$NEG_FULL0" == "1" ]]; then
  if [[ "$inner_ok" -ne 0 ]]; then
    ga_check_pass "DOCKER-SMOKE-NEG-FULL0" "负控正确：YAJI_SMOKE_FULL=0 的 SKIP 输出被严格校验判失败"
    ga_check_pass "DOCKER-SMOKE-RUN" "负控运行完成（内层 SKIP 被检出）"
    ga_check_pass "DOCKER-SMOKE-INNER" "负控模式：以严格校验成功检出 SKIP 为通过"
  else
    ga_check_fail "DOCKER-SMOKE-NEG-FULL0" "负控失败：YAJI_SMOKE_FULL=0 的 SKIP 输出被当成 PASS（假 PASS 未修复）"
    ga_check_fail "DOCKER-SMOKE-RUN" "负控未检出 SKIP"
  fi
else
  if [[ "$smoke_rc" -ne 0 ]]; then
    ga_check_fail "DOCKER-SMOKE-RUN" "docker-smoke.sh 真实退出码非零" "rc=$smoke_rc"
  elif [[ "$inner_ok" -ne 0 ]]; then
    ga_check_fail "DOCKER-SMOKE-RUN" "docker-smoke 输出不满足严格通过（40/0 + 53/0 + 完整 smoke）" "rc=$smoke_rc"
  else
    ga_check_pass "DOCKER-SMOKE-RUN" "docker-smoke.sh 严格通过（真实 rc=0 + 40/0 + 完整 smoke 53/0）"
  fi
fi
if [[ "$NEG_FULL0" != "1" ]]; then
  if [[ "$smoke_rc" -eq 0 && "$inner_ok" -eq 0 ]]; then
    ga_check_pass "DOCKER-SMOKE-INNER" "内层 docker-smoke/full-smoke 计数与完整执行校验通过"
  else
    ga_check_fail "DOCKER-SMOKE-INNER" "内层计数/完整执行校验失败" "rc=$smoke_rc"
  fi
fi
pass_n="$(grep -cE '^PASS' "$GA_GATE_DIR/logs/docker-smoke.log" 2>/dev/null || true)"
fail_n="$(grep -cE '^FAIL' "$GA_GATE_DIR/logs/docker-smoke.log" 2>/dev/null || true)"
{
  echo "smokePassLines=${pass_n:-0}"
  echo "smokeFailLines=${fail_n:-0}"
  echo "smokeFull=${YAJI_SMOKE_FULL}"
  echo "negativeFull0=${NEG_FULL0}"
} >>"$GA_GATE_DIR/metadata.txt"

# 结束由 EXIT trap 统一 cleanup + finish（先清理再原子落结果）。
if [[ "$NEG_FULL0" == "1" ]]; then
  if [[ "$inner_ok" -ne 0 ]]; then exit 0; else exit 1; fi
fi
if [[ "$GA_FAIL" -gt 0 ]]; then
  exit 1
fi
exit 0
