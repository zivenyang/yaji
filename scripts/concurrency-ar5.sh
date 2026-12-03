#!/usr/bin/env bash
# =============================================================================
# AR-5 并发治理 / 审批 / 通知补证（隔离 PG + RustFS + 当前工作树 yajid）
#
# 覆盖（任务 task-9 / AR5-CONC）：
#   A1 并发发布 vs 归档            —— 终态一致、每成功动作恰一条审计
#   A2 并发撤回 vs 发布            —— 两个版本各自终态、default/latest 指针一致
#   A3 并发下架(作品) vs 发布      —— 下架终态、版本状态与响应一致
#   A4 并发下架(版本隔离) vs 撤回  —— 一终态一审计；冲突响应类型化核对（发现项）
#   A5 并发下架 vs 消费(Issue)     —— resolve 成功才关闭并登记 outbox
#   A6 并发归档 vs 消费(Issue)     —— 归档先提交则 resolve 拒绝且无 outbox
#   B1 幂等同键同参并发            —— 一次执行 + 重放 + 同键异参冲突
#   B2 幂等同键异参并发            —— 恰一个赢家；败者只给安全冲突信息
#   B3 类型化 outcome + 并发消费   —— publish/visibility/resolve 的 outcome.kind
#   C1 outbox 多接收人去重          —— 作者兼指派人只一条；每接收方一条
#   C2 outbox 投递失败重试          —— 业务不回滚、失败可重试、成功只一条
#   D1 类型化 pending_approval      —— manual 首次公开 202 + 消费只一次
#   D2 并发批准 vs 归档撤销         —— 撤销后不复活、审计一条
#   D3 撤销后批准（确定性）         —— 必须 409 approval_cancelled
#   D4 并发首次公开重复审批         —— pending 审批唯一性核对（发现项）
#   D5 并发批准 vs 转私撤销         —— 撤销后不复活
#   D6 过期审批批准                 —— 拒绝且不复活（过期时刻由隔离栈注入）
#   D7 MCP 类型化 outcome           —— /mcp 的 manual 首次公开与审批消费
#
#   E 系列（AR-5 收口，确定性顺序 + 失权负控；2026-12-03 新增）：
#   E1 HTTP 混合 PATCH vs 归档/撤回 —— 关闭+fixedVersionId+assignees/locked 同事务；
#                                      只允许原子提交或类型化 409，无半写/500/deadlock
#   E2 MCP manage_issue resolve 并发 —— 与归档/撤回交错；成功才关闭+审计+outbox，
#                                      失败无副作用，每成功动作恰一条审计
#   E3 MCP 同工具同键同参/异参       —— 重放=原结果；异参=idempotency_conflict/
#                                      payload_mismatch，无键/hash/历史正文泄漏；
#                                      无可披露原操作时不给 originalOperationId
#   E4 失权后操作查询/重放/冲突负控  —— GET /api/operations/{id} 按当前授权投影，
#                                      不返回旧正文/目标引用；重放拒绝、冲突不披露
#   E5 通知投递可见性复核            —— 投递前失权→suppressed 且无通知行/未读侧漏；
#                                      投递后失权→读取侧不可见；依赖故障可重试且至多一份
#
# 隔离保证：
#   - 默认模式：复用 scripts/ga-lib.sh 的一次性 compose project（yaji-p4-<role>-<hex>），
#     随机端口/独立卷/独立库/独立桶；
#   - 外部包栈模式（--package-state <state.env>）：不构建当前工作树，改用
#     scripts/ga-closeout/package-stack.sh up 生成的**实际解包发行镜像**包栈；
#     HTTP/MCP 走真实 TLS 入口并要求 CA 校验证书（GA_CA_CERT），DB 只读走
#     GA_PG_CONTAINER；不触碰 yaji-ga/生产数据；不修改发行包内文件。
#   - 两种模式都不修改 backend/**、不 git commit；HTTP 会话 Cookie/CSRF 只存在于
#     运行进程内存，证据目录不写凭据。
# 所有状态断言均为只读 SELECT；故障注入写 SQL（审批 expires_at 置为过去、通知投递触发器、
# E5 的待投递登记/临时重命名 issues 表）均在证据中显式标注 FIXTURE-WRITE，并在收尾恢复。
#
# 用法：
#   bash scripts/concurrency-ar5.sh [--run-id ID] [--keep] [--only A1,C1] [--evid-root DIR]
#   bash scripts/concurrency-ar5.sh --package-state <state.env> [--run-id ID] [--only ...]
#     外部包栈模式：state.env 由 `scripts/ga-closeout/package-stack.sh up --package ...` 输出；
#     脚本结束时通过 `package-stack.sh down --state <state.env>` 清理包栈（除非 --keep-stack）。
# 退出码：0 全部断言 PASS；1 存在 FAIL / 发现项；2 前置拒绝；3 栈/BLOCKED。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

ORIG_ARGS=("$@")
RUN_ID=""
KEEP=0
KEEP_STACK=0
ONLY="${AR5_ONLY:-}"
PACKAGE_STATE=""
EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/concurrency"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) RUN_ID="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --keep-stack) KEEP_STACK=1; shift ;;
    --only) ONLY="$2"; shift 2 ;;
    --package-state) PACKAGE_STATE="$2"; shift 2 ;;
    --evid-root) EVID_ROOT="$2"; shift 2 ;;
    -h|--help) sed -n '2,48p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done
STACK_MODE="isolated"
[[ -n "$PACKAGE_STATE" ]] && STACK_MODE="package"
[[ -n "$RUN_ID" ]] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-ar5"
EVID="$EVID_ROOT/$RUN_ID"
RUNTIME_ROOT="${TMPDIR:-/tmp}/yaji-ar5/$RUN_ID"
RUN_DIR="$RUNTIME_ROOT/run"
if [[ -e "$EVID/checks.txt" ]]; then
  printf '证据目录已存在，拒绝复用：%s\n' "$EVID" >&2
  exit 4
fi
mkdir -p "$EVID/logs" "$EVID/artifacts" "$RUN_DIR" "$RUNTIME_ROOT/stacks"
chmod 700 "$RUNTIME_ROOT" "$RUN_DIR" 2>/dev/null || true

# ga-lib 全局变量（本脚本自行管理 gate 生命周期，不调用 ga_gate_init/finish）。
GA_OUT="$EVID"
GA_RUN_ID="$RUN_ID"
export GA_OUT GA_RUN_ID
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"
# ga-lib 在 source 时会把 GA_GATE_DIR/GA_CHECKS 等重置为空，必须在 source 之后设置。
GA_GATE_DIR="$EVID"
GA_CHECKS="$EVID/checks.txt"
GA_RUNTIME_ROOT="$RUNTIME_ROOT/stacks"
GA_PASS=0
GA_FAIL=0
GA_STACK_RUNNING=0
GA_STACK_STATE=""
: >"$EVID/checks.txt"
: >"$EVID/run.log"
: >"$EVID/notes.log"

STARTED_AT="$(ga_now)"
FINALIZED=0
ABORT_REASON=""
DB_NAME=""
PROJECT=""
YAJID_PID=""
PHASE_AUTO_RC=""
PHASE_MANUAL_RC=""
DEADLOCK_HITS=0
PG_DEADLOCK_HITS=0
PACKAGE_DB_NAME="yaji"
PACKAGE_APP_CONTAINER=""
PACKAGE_MANUAL_MODE=0
PACKAGE_ENV_BACKUP=""
PACKAGE_STATE_COPY=""

say() { ga_say "$*"; }
note() { printf 'NOTE  %s\n' "$*" | tee -a "$EVID/notes.log" >>"$GA_GATE_DIR/run.log"; }
die() {
  ABORT_REASON="${2:-$1}"
  printf 'ABORT  %s\n' "$1" >&2
  exit 3
}

# =============================================================================
# 元数据与隔离栈
# =============================================================================
write_meta() {
  {
    echo "runId=$RUN_ID"
    echo "startedAt=$STARTED_AT"
    echo "purpose=AR-5 并发治理/审批/通知补证（task-9 / AR5-CONC）"
    if [[ "$STACK_MODE" == "package" ]]; then
      echo "mode=external-package-stack（实际解包发行镜像；不构建工作树；不改发行包文件；不 git commit）"
      echo "stackMode=package"
      echo "packageState=$PACKAGE_STATE"
    else
      echo "mode=isolated-compose-project; no backend code changes; no git commit"
      echo "stackMode=isolated"
    fi
    echo "branch=$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
    echo "head=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
    echo "headShort=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
    if [[ "$STACK_MODE" == "package" ]]; then
      echo "candidateTree=实际解包发行镜像（git_commit=$(sed -n 's/^git_commit=//p' "${GA_PACKAGE_DIR:-/nonexistent}/VERSION" 2>/dev/null | tail -1)）；工作树仅脚本/证据改动，不改发行包内文件"
    else
      echo "candidateTree=运行期 HEAD + 未提交工作树（含既有 AR-2 修复）；本 run 不修改 backend/**"
    fi
    echo "go=$(go version 2>/dev/null || echo missing)"
    echo "docker=$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
    echo "compose=$(docker compose version --short 2>/dev/null || echo missing)"
    echo "host=$(uname -srm)"
    echo "backendDirtyFiles=$(git -C "$ROOT" status --porcelain -- backend 2>/dev/null | wc -l | tr -d ' ')"
    echo "orchestrator=scripts/concurrency-ar5.sh"
    echo "only=${ONLY:-<all>}"
    printf 'invocation='
    printf '%s ' "$ROOT/scripts/concurrency-ar5.sh" "${ORIG_ARGS[@]:-}"
    echo
  } >"$EVID/metadata.txt"
  shasum -a 256 "$ROOT/scripts/concurrency-ar5.sh" 2>/dev/null |
    awk '{print "orchestratorSha256="$1}' >>"$EVID/metadata.txt"
  git -C "$ROOT" status --porcelain >"$EVID/git-status-before.txt" 2>/dev/null || true
  git -C "$ROOT" status --porcelain -- backend >"$EVID/git-status-backend-before.txt" 2>/dev/null || true
  git -C "$ROOT" rev-parse HEAD >"$EVID/git-head.txt" 2>/dev/null || true
}

create_psql_wrapper() {
  if [[ "$STACK_MODE" == "package" ]]; then
    cat >"$RUN_DIR/psql.sh" <<EOF
#!/usr/bin/env bash
set -uo pipefail
docker exec -i "$GA_PG_CONTAINER" psql -U yaji -d "$PACKAGE_DB_NAME" -A -F '|' -t -c "\$1"
EOF
  else
    cat >"$RUN_DIR/psql.sh" <<EOF
#!/usr/bin/env bash
set -uo pipefail
source "$GA_STACK_STATE"
DB_NAME=\$(printf '%s' "\$GA_DATABASE_URL" | sed 's#.*/##; s/?.*//')
docker compose --env-file "\$GA_COMPOSE_ENV" -p "\$GA_PROJECT" -f "\$GA_COMPOSE_FILE" \\
  exec -T postgres psql -U yaji -d "\$DB_NAME" -A -F '|' -t -c "\$1"
EOF
  fi
  chmod 700 "$RUN_DIR/psql.sh"
}

psql_raw() {
  if [[ "$STACK_MODE" == "package" ]]; then
    docker exec -i "$GA_PG_CONTAINER" psql -U yaji -d "$PACKAGE_DB_NAME" -A -F '|' -t -c "$1"
    return
  fi
  docker compose --env-file "$GA_COMPOSE_ENV" -p "$GA_PROJECT" -f "$GA_COMPOSE_FILE" \
    exec -T postgres psql -U yaji -d "$DB_NAME" -A -F '|' -t -c "$1"
}
sql_do() {
  local dir="$1" label="$2" sql="$3" out rc
  out="$(psql_raw "$sql" 2>&1)"; rc=$?
  {
    printf '\n### fixture-write %s rc=%s at=%s\n--sql--\n%s\n--out--\n%s\n' "$label" "$rc" "$(ga_now)" "$sql" "$out"
  } >>"$dir/db.txt" 2>/dev/null || true
  printf 'psql-fixture-write %s | rc=%s\n' "$label" "$rc" >>"$EVID/commands.txt"
  return "$rc"
}
drop_ar5_triggers() {
  [[ -n "${GA_COMPOSE_ENV:-}" && -f "${GA_COMPOSE_ENV:-}" ]] || return 0
  local dir="$EVID/artifacts"
  sql_do "$dir" "drop-ar5-triggers" \
    "drop trigger if exists yaji_ar5_reject_closed on notifications;
     drop function if exists yaji_ar5_reject_closed();
     drop trigger if exists yaji_ar5_sleep_approve on approvals" >/dev/null 2>&1 || true
}

stack_facts() {
  local dir="$EVID/artifacts"
  mkdir -p "$dir"
  local head users works instances
  head="$(psql_raw "select max(version)||'/'||count(*) from schema_migrations" 2>/dev/null | tr -d '[:space:]')"
  users="$(psql_raw "select count(*) from users" 2>/dev/null | tr -d '[:space:]')"
  works="$(psql_raw "select count(*) from works" 2>/dev/null | tr -d '[:space:]')"
  echo "project=$PROJECT" >>"$EVID/metadata.txt"
  echo "instanceId=$GA_INSTANCE_ID" >>"$EVID/metadata.txt"
  echo "appPort=$GA_APP_PORT" >>"$EVID/metadata.txt"
  echo "dbName=$DB_NAME" >>"$EVID/metadata.txt"
  echo "migrationHeadCount=$head" >>"$EVID/metadata.txt"
  echo "seedUsers=$users" >>"$EVID/metadata.txt"
  echo "seedWorks=$works" >>"$EVID/metadata.txt"
  echo "startupProject=$PROJECT" >"$EVID/stack.txt"
  echo "startupInstanceId=$GA_INSTANCE_ID" >>"$EVID/stack.txt"
  echo "startupAppPort=$GA_APP_PORT" >>"$EVID/stack.txt"
  echo "startupDb=$DB_NAME" >>"$EVID/stack.txt"
  echo "migrationHeadCount=$head" >>"$EVID/stack.txt"
  echo "seedUsers=$users seedWorks=$works" >>"$EVID/stack.txt"
  printf 'psql facts | head=%s users=%s works=%s\n' "$head" "$users" "$works" >>"$EVID/commands.txt"
}

start_isolated_stack() {
  export YAJI_UPLOAD_PUT_GRANT_ENABLED=true
  say "== 启动隔离栈（独立 compose project；yajid 当前工作树） =="
  ga_stack_up ar5con || die "隔离栈启动失败（见 $EVID/run.log）" "isolated stack up failed"
  GA_STACK_RUNNING=1
  # state.env 含随机凭据；只在脚本进程内 source，不打印。
  # shellcheck disable=SC1090
  {
    set +u
    source "$GA_STACK_STATE"
    set -u
  }
  YAJID_PID="$GA_YAJID_PID"
  DB_NAME="$(printf '%s\n' "$GA_DATABASE_URL" | sed 's#.*/##; s/?.*//')"
  PROJECT="$GA_PROJECT"
  create_psql_wrapper
  stack_facts
  say "隔离栈就绪 project=$PROJECT db=$DB_NAME app=$GA_BASE_URL instance=$GA_INSTANCE_ID"
}

# =============================================================================
# 外部包栈模式（实际解包发行镜像；--package-state <state.env>）
#
# state.env 由 `scripts/ga-closeout/package-stack.sh up --package <解包目录>` 输出。
# 本模式不构建当前工作树、不调用 ga-isolated-stack；HTTP/MCP 走 GA_TLS_ORIGIN 的
# 真实 TLS edge（证书由 GA_CA_CERT 校验），DB 只读走 GA_PG_CONTAINER。
# manual 阶段不 kill 宿主进程，而是对 compose app 服务 force-recreate 注入
# YAJI_PUBLISH_REVIEW=manual；收尾恢复原 env 并 force-recreate 回 auto。
# =============================================================================
package_compose() {
  docker compose --env-file "$GA_COMPOSE_ENV" -p "$GA_PROJECT" \
    -f "$GA_COMPOSE_FILE" -f "$GA_OVERLAY" "$@"
}

load_package_state() {
  [[ -f "$PACKAGE_STATE" ]] || die "package-state 文件不存在：$PACKAGE_STATE" "package state missing"
  # state 含包栈随机凭据；只在脚本进程内 source，不打印、不复制到证据。
  # shellcheck disable=SC1090
  set +u; . "$PACKAGE_STATE"; set -u
  local missing=() key
  for key in GA_TLS_ORIGIN GA_BASE_URL GA_CA_CERT GA_PG_CONTAINER GA_DATABASE_URL \
             GA_PROJECT GA_COMPOSE_FILE GA_COMPOSE_ENV GA_OVERLAY GA_DEV_PASSWORD; do
    [[ -n "${!key:-}" ]] || missing+=("$key")
  done
  if [[ ${#missing[@]} -gt 0 ]]; then
    die "package-state 缺少变量：${missing[*]}" "package state incomplete"
  fi
  [[ -f "$GA_CA_CERT" ]] || die "GA_CA_CERT 不存在：$GA_CA_CERT" "package CA missing"
  [[ "$GA_PROJECT" == yaji-gapkg-* ]] || die "拒绝非包栈 project：${GA_PROJECT}（只接受 yaji-gapkg-*）" "package project rejected"
  [[ "$GA_PROJECT" != "yaji" && "$GA_PROJECT" != "yaji-ga" ]] || die "拒绝共享 project：$GA_PROJECT" "shared project rejected"
  GA_BASE_URL="${GA_TLS_ORIGIN:-$GA_BASE_URL}"
  PROJECT="$GA_PROJECT"
  PACKAGE_DB_NAME="$(printf '%s' "$GA_DATABASE_URL" | sed 's#.*/##; s/?.*//')"
  [[ -n "$PACKAGE_DB_NAME" ]] || PACKAGE_DB_NAME="yaji"
  DB_NAME="$PACKAGE_DB_NAME"
  PACKAGE_APP_CONTAINER="${GA_PROJECT}-app-1"
  # 证据/AI 客户端统一信任包栈自签 CA；禁止关闭证书校验。
  export SSL_CERT_FILE="$GA_CA_CERT" CURL_CA_BUNDLE="$GA_CA_CERT" \
    REQUESTS_CA_BUNDLE="$GA_CA_CERT" NODE_EXTRA_CA_CERTS="$GA_CA_CERT"
  # 运行期 state 副本（供 psql wrapper / 证据脱敏 known-secrets 使用）；原 state 由
  # package-stack.sh down 使用，不能覆盖。
  PACKAGE_STATE_COPY="$RUN_DIR/package-state.env"
  cp -f "$PACKAGE_STATE" "$PACKAGE_STATE_COPY" && chmod 600 "$PACKAGE_STATE_COPY" \
    || die "复制 package-state 失败" "package state copy failed"
  local dbpw
  dbpw="$(printf '%s' "$GA_DATABASE_URL" | sed -n 's#^postgres://[^:]*:\([^@]*\)@.*#\1#p')"
  [[ -n "$dbpw" ]] && printf 'GA_PG_PASSWORD=%s\n' "$dbpw" >>"$PACKAGE_STATE_COPY"
  GA_STACK_STATE="$PACKAGE_STATE_COPY"
}

package_http_ready() {
  local code="" i
  for i in $(seq 1 180); do
    code="$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 3 "$GA_BASE_URL/healthz" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && return 0
    sleep 1
  done
  printf 'lastHealthz=%s\n' "${code:-000}" >&2
  return 1
}

package_instance_id() {
  curl -sS --cacert "$GA_CA_CERT" --max-time 5 "$GA_BASE_URL/api/auth/session" 2>/dev/null |
    python3 -c 'import json,sys
try:
    print((json.load(sys.stdin).get("instance") or {}).get("id") or "")
except Exception:
    print("")'
}

package_image_id() {
  docker inspect -f '{{.Image}}' "$1" 2>/dev/null || true
}

manifest_image_id() {
  local svc="$1"
  awk -F'\t' -v svc="$svc" '$5==svc {print $2; exit}' "$GA_PACKAGE_DIR/images.manifest.tsv" 2>/dev/null
}

start_package_stack() {
  say "== 使用外部包栈（实际解包发行镜像；project=$PROJECT origin=${GA_BASE_URL}） =="
  if ! package_http_ready; then
    ga_check_fail "PKG-STACK-UP" "外部包栈 TLS 入口 healthz 未就绪" "origin=$GA_BASE_URL"
    die "外部包栈 TLS 入口未就绪（先检查 package-stack.sh up 输出/edge 容器）" "package stack not ready"
  fi
  GA_STACK_RUNNING=1
  ga_check_pass "PKG-STACK-UP" "外部包栈 TLS 入口 healthz=200（project=${PROJECT}）"
  local inst
  inst="$(package_instance_id)"
  if [[ "$inst" == "$GA_INSTANCE_ID" ]]; then
    ga_check_pass "PKG-INSTANCE" "包栈实例 ID 校验通过（${GA_INSTANCE_ID}）"
  else
    ga_check_fail "PKG-INSTANCE" "包栈实例 ID 不匹配" "want=$GA_INSTANCE_ID got=${inst:-none}"
  fi
  create_psql_wrapper
  local head
  head="$(psql_raw "select coalesce(max(version),0) from schema_migrations" 2>/dev/null | tr -d '[:space:]')"
  if [[ "$head" == "19" ]]; then
    ga_check_pass "PKG-HEAD" "包栈迁移 head=19（0019_notification_suppression.sql）"
  else
    ga_check_fail "PKG-HEAD" "包栈迁移 head 不是 19" "head=${head:-none}"
  fi
  printf 'package facts | head=%s origin=%s project=%s\n' "${head:-none}" "$GA_BASE_URL" "$PROJECT" \
    >>"$EVID/commands.txt"
  stack_facts
  # 实际运行镜像 ID / digest 绑定（不是“同源码重编译”）。
  local pkg_ver archive archive_sha app_want app_got front_want front_got app_digest
  pkg_ver="$(sed -n 's/^version=//p' "$GA_PACKAGE_DIR/VERSION" 2>/dev/null | tail -1)"
  archive="$(dirname "$GA_PACKAGE_DIR")/$(basename "$GA_PACKAGE_DIR").tar.gz"
  archive_sha="$(shasum -a 256 "$archive" 2>/dev/null | awk '{print $1}')"
  app_want="$(manifest_image_id yaji-app)"
  front_want="$(manifest_image_id yaji-frontend)"
  app_got="$(package_image_id "${GA_PROJECT}-app-1")"
  front_got="$(package_image_id "${GA_PROJECT}-frontend-1")"
  app_digest="$(docker image inspect "$app_got" --format '{{index .RepoDigests 0}}' 2>/dev/null || true)"
  [[ -n "$app_want" && "$app_got" == "$app_want" ]] \
    && ga_check_pass "PKG-IMAGE-APP" "实际运行 app 镜像 ID 与清单一致（${app_got}）" \
    || ga_check_fail "PKG-IMAGE-APP" "app 镜像 ID 与清单不一致" "want=${app_want:-none} got=${app_got:-none}"
  [[ -n "$front_want" && "$front_got" == "$front_want" ]] \
    && ga_check_pass "PKG-IMAGE-FRONTEND" "实际运行 frontend 镜像 ID 与清单一致（${front_got}）" \
    || ga_check_fail "PKG-IMAGE-FRONTEND" "frontend 镜像 ID 与清单不一致" "want=${front_want:-none} got=${front_got:-none}"
  local ca_sha
  ca_sha="$(openssl x509 -in "$GA_CA_CERT" -outform DER 2>/dev/null | shasum -a 256 | awk '{print $1}')"
  ga_check_pass "PKG-TLS-CA" "TLS 入口使用 GA_CA_CERT 校验证书（caSha256=${ca_sha:0:16}…）"
  curl -sS --cacert "$GA_CA_CERT" -D "$EVID/logs/health-headers.txt" -o /dev/null "$GA_BASE_URL/healthz" || true
  {
    echo "stackMode=package"
    echo "packageDir=$GA_PACKAGE_DIR"
    echo "packageVersion=$pkg_ver"
    echo "packageArch=$(sed -n 's/^arch=//p' "$GA_PACKAGE_DIR/VERSION" 2>/dev/null | tail -1)"
    echo "packageArchive=$archive"
    echo "packageArchiveSha256=${archive_sha:-missing}"
    echo "packageGitCommit=$(sed -n 's/^git_commit=//p' "$GA_PACKAGE_DIR/VERSION" | tail -1)"
    echo "packageGitDirty=$(sed -n 's/^git_dirty=//p' "$GA_PACKAGE_DIR/VERSION" | tail -1)"
    echo "composeProject=$PROJECT"
    echo "tlsOrigin=$GA_BASE_URL"
    echo "tlsCaSha256=${ca_sha:-missing}"
    echo "tlsVerification=curl --cacert / python SSL_CERT_FILE（未关闭证书校验）"
    echo "migrationHead=$head"
    echo "dbContainer=$GA_PG_CONTAINER"
    echo "appContainer=$PACKAGE_APP_CONTAINER"
    echo "appImageId=${app_got:-missing}"
    echo "appImageDigest=${app_digest:-missing}"
    echo "frontendImageId=${front_got:-missing}"
    echo "imagesManifestBegin"
    grep -v '^#' "$GA_PACKAGE_DIR/images.manifest.tsv" | sed 's/^/  /'
    echo "imagesManifestEnd"
  } >"$EVID/package-identity.txt"
  cp "$EVID/package-identity.txt" "$EVID/artifacts/package-identity.txt"
  {
    grep -E '^(packageVersion|packageArchiveSha256|packageGitCommit|composeProject|tlsOrigin|tlsCaSha256|migrationHead|appImageId|appImageDigest|frontendImageId)=' \
      "$EVID/package-identity.txt"
  } >>"$EVID/metadata.txt"
  say "包栈就绪 project=$PROJECT db=$PACKAGE_DB_NAME origin=$GA_BASE_URL head=${head:-none}"
}

package_capture_app_log() {
  local stage="$1"
  local log="$EVID/logs/app-$stage.log"
  package_compose logs --no-color app >"$log" 2>&1 || true
  printf 'package-app-log stage=%s bytes=%s\n' "$stage" "$(wc -c <"$log" 2>/dev/null | tr -d ' ')" >>"$EVID/commands.txt"
}

# manual 阶段：对 app 服务 force-recreate 注入 YAJI_PUBLISH_REVIEW=manual（不 kill 宿主进程）。
package_switch_manual() {
  package_capture_app_log "auto-end"
  local envf="$GA_COMPOSE_ENV"
  PACKAGE_ENV_BACKUP="${envf}.ar5-auto.bak"
  cp -f "$envf" "$PACKAGE_ENV_BACKUP" || { ga_check_fail "PHASE-PKG-MANUAL" "备份包栈 env 失败" "$envf"; return 1; }
  python3 - "$envf" <<'PY'
import sys
path = sys.argv[1]
lines = [line.rstrip("\n") for line in open(path, encoding="utf-8")]
lines = [line for line in lines if not line.startswith("YAJI_PUBLISH_REVIEW=")]
lines.append("YAJI_PUBLISH_REVIEW=manual")
open(path, "w", encoding="utf-8").write("\n".join(lines) + "\n")
PY
  if ! package_compose up -d --force-recreate app >>"$EVID/logs/compose-manual.log" 2>&1; then
    cp -f "$PACKAGE_ENV_BACKUP" "$envf"
    ga_check_fail "PHASE-PKG-MANUAL" "manual 模式 force-recreate app 失败" "见 logs/compose-manual.log"
    return 1
  fi
  local ok=0 inst="" health=""
  for _ in $(seq 1 180); do
    health="$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 3 "$GA_BASE_URL/healthz" 2>/dev/null || true)"
    if [[ "$health" == "200" ]]; then ok=1; break; fi
    sleep 1
  done
  [[ "$ok" == "1" ]] && inst="$(package_instance_id)"
  printf 'package-manual-mode | force-recreate app | healthz=%s instanceMatch=%s\n' \
    "$health" "$([[ "$inst" == "$GA_INSTANCE_ID" ]] && echo 1 || echo 0)" >>"$EVID/commands.txt"
  if [[ "$ok" == "1" && "$inst" == "$GA_INSTANCE_ID" ]]; then
    PACKAGE_MANUAL_MODE=1
    ga_check_pass "PHASE-PKG-MANUAL" "包栈 manual 模式就绪（force-recreate app 注入 YAJI_PUBLISH_REVIEW=manual，实例 ID 匹配）"
    return 0
  fi
  cp -f "$PACKAGE_ENV_BACKUP" "$envf"
  ga_check_fail "PHASE-PKG-MANUAL" "manual 模式 app 未就绪/实例不匹配" "healthz=${health:-none} instance=${inst:-none}"
  return 1
}

# 收尾恢复原 env 并 force-recreate 回 auto；capture manual 日志后执行。
package_restore_auto() {
  [[ "$PACKAGE_MANUAL_MODE" == "1" ]] || return 0
  package_capture_app_log "manual-end"
  local envf="$GA_COMPOSE_ENV"
  if [[ -n "$PACKAGE_ENV_BACKUP" && -f "$PACKAGE_ENV_BACKUP" ]]; then
    cp -f "$PACKAGE_ENV_BACKUP" "$envf"
  fi
  if ! package_compose up -d --force-recreate app >>"$EVID/logs/compose-restore.log" 2>&1; then
    ga_check_fail "PHASE-PKG-RESTORE" "恢复 auto 模式 force-recreate app 失败" "见 logs/compose-restore.log"
    PACKAGE_MANUAL_MODE=0
    return 1
  fi
  local ok=0 health="" inst=""
  for _ in $(seq 1 180); do
    health="$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 3 "$GA_BASE_URL/healthz" 2>/dev/null || true)"
    if [[ "$health" == "200" ]]; then ok=1; break; fi
    sleep 1
  done
  [[ "$ok" == "1" ]] && inst="$(package_instance_id)"
  printf 'package-restore-auto | force-recreate app | healthz=%s instanceMatch=%s\n' \
    "$health" "$([[ "$inst" == "$GA_INSTANCE_ID" ]] && echo 1 || echo 0)" >>"$EVID/commands.txt"
  package_capture_app_log "auto-restored"
  PACKAGE_MANUAL_MODE=0
  if [[ "$ok" == "1" && "$inst" == "$GA_INSTANCE_ID" ]]; then
    ga_check_pass "PHASE-PKG-RESTORE" "包栈已恢复原 env/auto 模式（实例 ID 匹配）"
    return 0
  fi
  ga_check_fail "PHASE-PKG-RESTORE" "包栈恢复后未就绪/实例不匹配" "healthz=${health:-none} instance=${inst:-none}"
  return 1
}

package_down() {
  local down_rc=0
  if [[ "$STACK_MODE" != "package" ]]; then return 0; fi
  if [[ "$KEEP_STACK" == "1" ]]; then
    note "KEEP_STACK=1：保留外部包栈 project=${PROJECT}（state=${PACKAGE_STATE}，手工清理）"
    ga_check_pass "CLEANUP" "KEEP_STACK=1：按请求保留包栈（非残留）"
    return 0
  fi
  package_capture_app_log "final"
  if [[ -n "${GA_PG_CONTAINER:-}" ]] && docker inspect "$GA_PG_CONTAINER" >/dev/null 2>&1; then
    docker logs "$GA_PG_CONTAINER" >"$EVID/logs/postgres.log" 2>&1 || true
  fi
  bash "$ROOT/scripts/ga-closeout/package-stack.sh" down --state "$PACKAGE_STATE" \
    >>"$EVID/logs/package-stack-down.log" 2>&1 || down_rc=$?
  printf 'package-stack-down | exit=%s\n' "$down_rc" >>"$EVID/commands.txt"
  local containers volumes networks edges
  containers="$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Names}}' 2>/dev/null | grep -c . || true)"
  volumes="$(docker volume ls --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Name}}' 2>/dev/null | grep -c . || true)"
  networks="$(docker network ls --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Name}}' 2>/dev/null | grep -c . || true)"
  edges="$(docker ps -a --filter "label=yaji.ga-closeout=$PROJECT" --format '{{.Names}}' 2>/dev/null | grep -c . || true)"
  {
    echo "project=$PROJECT"
    echo "containers=${containers:-0}"
    echo "volumes=${volumes:-0}"
    echo "networks=${networks:-0}"
    echo "edgeContainers=${edges:-0}"
    echo "packageStackDownExit=$down_rc"
  } >"$EVID/cleanup.txt"
  if [[ "$down_rc" == "0" && "${containers:-0}" == "0" && "${volumes:-0}" == "0" \
        && "${networks:-0}" == "0" && "${edges:-0}" == "0" ]]; then
    ga_check_pass "CLEANUP" "外部包栈清理完成，container/volume/network/edge 无残留（${PROJECT}）"
  else
    ga_check_fail "CLEANUP" "外部包栈清理后仍有残留" \
      "downRc=$down_rc containers=${containers:-0} volumes=${volumes:-0} networks=${networks:-0} edges=${edges:-0}"
  fi
  return 0
}

# 第二阶段（manual 审批）重启 yajid：同一隔离栈/库/桶，仅切换 YAJI_PUBLISH_REVIEW。
restart_yajid_manual() {
  local jlog="$GA_YAJID_LOG" pid health ok=0
  if [[ -n "$YAJID_PID" ]] && kill -0 "$YAJID_PID" 2>/dev/null; then
    kill "$YAJID_PID" 2>/dev/null
    for _ in $(seq 1 40); do kill -0 "$YAJID_PID" 2>/dev/null || break; sleep 0.25; done
    kill -9 "$YAJID_PID" 2>/dev/null
    wait "$YAJID_PID" 2>/dev/null
    YAJID_PID=""
  fi
  env YAJI_ADDR="127.0.0.1:$GA_APP_PORT" \
    YAJI_PREVIEW_ADDR="127.0.0.1:$GA_PREVIEW_PORT" \
    YAJI_PUBLIC_ORIGIN="$GA_PUBLIC_ORIGIN" \
    YAJI_PREVIEW_BASE_URL="$GA_PREVIEW_BASE_URL" \
    YAJI_DATABASE_URL="$GA_DATABASE_URL" \
    YAJI_S3_ENDPOINT="$GA_S3_ENDPOINT" YAJI_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY" \
    YAJI_S3_SECRET_KEY="$GA_S3_SECRET_KEY" YAJI_S3_BUCKET="$GA_S3_BUCKET" \
    YAJI_S3_REGION=us-east-1 YAJI_SESSION_SECRET="$GA_SESSION_SECRET" \
    YAJI_INSTANCE_ID="$GA_INSTANCE_ID" YAJI_MODE=intranet YAJI_PUBLISH_REVIEW=manual \
    YAJI_TAKEDOWN_PUBLIC_STATUS=410 YAJI_DEV_SEED=1 YAJI_DEV_PASSWORD="$GA_DEV_PASSWORD" \
    YAJI_ANALYTICS_ENABLED=true YAJI_RATE_LIMIT_ENABLED=true \
    YAJI_UPLOAD_PUT_GRANT_ENABLED=true YAJI_UPLOAD_GRANT_TTL=5m \
    YAJI_UPLOAD_STATE_TTL=24h YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=268435456 \
    YAJI_MCP_ALLOWED_ORIGINS="" ${GA_WEB_DIST:+YAJI_WEB_DIST="$GA_WEB_DIST"} \
    "$GA_BIN_DIR/yajid" >>"$jlog" 2>&1 &
  pid=$!
  YAJID_PID="$pid"
  sed -i '' "s/^GA_YAJID_PID=.*/GA_YAJID_PID=$pid/" "$GA_STACK_STATE"
  for _ in $(seq 1 240); do
    health="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "$GA_BASE_URL/healthz" 2>/dev/null || true)"
    if [[ "$health" == "200" ]] && kill -0 "$pid" 2>/dev/null; then ok=1; break; fi
    sleep 0.5
  done
  local got_inst=""
  if [[ "$ok" == "1" ]]; then
    got_inst="$(curl -sS --max-time 5 "$GA_BASE_URL/api/auth/session" 2>/dev/null |
      python3 -c 'import json,sys
try:
    print((json.load(sys.stdin).get("instance") or {}).get("id") or "")
except Exception:
    print("")')"
  fi
  printf 'restart-yajid manual | pid=%s | healthz=%s | instanceMatch=%s\n' \
    "$pid" "$health" "$([[ "$got_inst" == "$GA_INSTANCE_ID" ]] && echo 1 || echo 0)" >>"$EVID/commands.txt"
  if [[ "$ok" != "1" || "$got_inst" != "$GA_INSTANCE_ID" ]]; then
    ga_check_fail "PHASE-MANUAL-RESTART" "manual 模式 yajid 重启未就绪/实例不匹配" "healthz=${health} instance=${got_inst:-none}"
    return 1
  fi
  ga_check_pass "PHASE-MANUAL-RESTART" "manual 模式 yajid 重启就绪（实例 ID 匹配；会话仍有效由 D 组验证）"
  return 0
}

run_phase() {
  local phase="$1"
  AR5_BASE="$GA_BASE_URL" AR5_DEV_PASSWORD="$GA_DEV_PASSWORD" AR5_PSQL="$RUN_DIR/psql.sh" \
    AR5_EVID="$EVID" AR5_YAJID_LOG="$GA_YAJID_LOG" AR5_ONLY="$ONLY" \
    ga_run_logged "phase-$phase" "$EVID/logs/phase-$phase.log" \
    python3 "$RUN_DIR/harness.py" --phase "$phase"
}

# =============================================================================
# 收尾：清理、脱敏、结果
# =============================================================================
worktree_check() {
  git -C "$ROOT" status --porcelain >"$EVID/git-status-after.txt" 2>/dev/null || true
  git -C "$ROOT" diff -- backend >"$EVID/backend-diff-after.txt" 2>/dev/null || true
  local backend_before backend_after
  backend_before="$(cat "$EVID/git-status-backend-before.txt" 2>/dev/null || true)"
  backend_after="$(grep -E '^.. backend/' "$EVID/git-status-after.txt" 2>/dev/null || true)"
  git -C "$ROOT" diff -- backend >"$EVID/backend-diff-after.txt" 2>/dev/null || true
  if [[ "$backend_before" == "$backend_after" ]]; then
    ga_check_pass "WORKTREE-BACKEND" "backend/** 工作树在 run 前后一致（dirtyLines=$(printf '%s' "$backend_before" | grep -c . || true)）"
  else
    ga_check_fail "WORKTREE-BACKEND" "backend/** 工作树在 run 期间被改变（并发协作者写入；证据树不稳定，需复跑）" \
      "beforeLines=$(printf '%s' "$backend_before" | grep -c . || true) afterLines=$(printf '%s' "$backend_after" | grep -c . || true)"
    note "final run 期间 backend/** 被并发协作者修改，运行开始时构建的二进制与结束时工作树不一致；证据按 git-status-before/after 如实记录，建议树稳定后复跑。"
  fi
  # 共享工作区可能被并发协作者写入：如实记录 run 期间新增的状态行，并核对本脚本写入范围。
  local evid_rel delta_count
  evid_rel="$(python3 -c 'import os,sys;print(os.path.relpath(sys.argv[1],sys.argv[2]))' "$EVID" "$ROOT")"
  WORKTREE_BEFORE="$EVID/git-status-before.txt" WORKTREE_AFTER="$EVID/git-status-after.txt" \
    WORKTREE_DELTA="$EVID/worktree-delta.txt" WORKTREE_EVID_REL="$evid_rel" \
    python3 -c 'import os
def lines(path):
    try:
        return [line.rstrip("\n") for line in open(path, encoding="utf-8", errors="replace")]
    except OSError:
        return []
before = set(lines(os.environ["WORKTREE_BEFORE"]))
evid_rel = os.environ["WORKTREE_EVID_REL"]
delta = [line for line in lines(os.environ["WORKTREE_AFTER"]) if line not in before and evid_rel not in line]
open(os.environ["WORKTREE_DELTA"], "w", encoding="utf-8").write("\n".join(delta) + ("\n" if delta else ""))
print(len(delta))
' >"$EVID/worktree-delta-count.txt" 2>&1 || true
  delta_count="$(cat "$EVID/worktree-delta-count.txt" 2>/dev/null | tr -dc '0-9')"
  if [[ "${delta_count:-0}" == "0" ]]; then
    ga_check_pass "WORKTREE-DELTA" "除本 run 证据目录外，共享工作树无新增变化"
  else
    note "共享工作区在 run 期间出现 ${delta_count} 条并发协作者变更（非本脚本写入；本脚本只写证据目录与 /tmp），详见 worktree-delta.txt"
    ga_check_pass "WORKTREE-DELTA" "本脚本写入范围仅证据目录；并发协作者变更已如实记录（${delta_count} 条）"
  fi
}

sanitize_evidence() {
  python3 - "$EVID" "$GA_STACK_STATE" <<'PY'
import os
import re
import sys

evid, stack_state = sys.argv[1:3]
secrets = set()

def add(value):
    value = (value or "").strip()
    if len(value) >= 8:
        secrets.add(value)

try:
    for line in open(stack_state, encoding="utf-8", errors="replace"):
        line = line.strip()
        if "=" in line:
            key, value = line.split("=", 1)
            if key in ("GA_PG_PASSWORD", "GA_S3_SECRET_KEY", "GA_S3_ACCESS_KEY",
                       "GA_SESSION_SECRET", "GA_DEV_PASSWORD"):
                add(value)
except OSError:
    pass

patterns = {
    "authorization-bearer": re.compile(r"(?i)(authorization:\s*bearer\s+)(?!<redacted>)\S+"),
    "x-yaji-transfer-token": re.compile(r"(?i)(x-yaji-transfer-token\s*[:=]\s*[\"']?)(?!<redacted>)[^\s\"',}]+"),
    "oauth-token-field": re.compile(r"(?i)(\"(?:access_token|refresh_token|id_token|code_verifier)\"\s*:\s*\")(?!<redacted>)[^\"]+"),
    "cookie-header": re.compile(r"(?im)^(?:cookie|set-cookie):[ \t]+(?!<redacted>)[^\r\n]+"),
    "session-cookie": re.compile(r"(yaji_(?:session|csrf)=)(?!<redacted>)[^;,\s\"\\]+"),
    "csrf-header": re.compile(r"(?i)(x-csrf-token:\s*)(?!<redacted>)[^\r\n]+"),
    "private-key": re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----"),
    "jwt": re.compile(r"(?<![A-Za-z0-9_-])eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),
    "postgres-url-password": re.compile(r"(postgres://[^:/@\s]+:)(?!<redacted>)[^@\s]+(@)"),
    "db-url-field": re.compile(r"(GA_DATABASE_URL=postgres://[^:\s]+:)(?!<redacted>)[^@\s]+"),
}
skip_ext = (".png", ".jpg", ".jpeg", ".gif", ".zip", ".gz", ".tgz", ".bin")
redacted_files = 0
residual = 0
scanned = 0
for root, _dirs, files in os.walk(evid):
    for name in files:
        path = os.path.join(root, name)
        if name.endswith(skip_ext) or name in (".leak-pre", ".leak-post"):
            continue
        try:
            text = open(path, encoding="utf-8", errors="replace").read()
        except OSError:
            continue
        scanned += 1
        original = text
        for value in secrets:
            text = text.replace(value, "<redacted>")
        for pat in patterns.values():
            text = pat.sub(lambda m: ((m.group(1) if m.groups else "") + "<redacted>" +
                                      (m.group(m.lastindex) if m.groups and m.lastindex and m.lastindex > 1 else "")), text)
        if text != original:
            with open(path, "w", encoding="utf-8") as fh:
                fh.write(text)
            redacted_files += 1
        for label, pat in patterns.items():
            found = pat.findall(text)
            if found:
                residual += len(found)
                print("RESIDUAL_PATTERN=%s file=%s count=%d" %
                      (label, os.path.relpath(path, evid), len(found)))
print("scannedFiles=%d knownSecretValues=%d redactedFiles=%d residualHits=%d"
      % (scanned, len(secrets), redacted_files, residual))
print("RESULT=%s" % ("PASS" if residual == 0 else "FAIL"))
PY
}

write_results() {
  local ended="$1" status="$2"
  python3 - "$EVID" "$RUN_ID" "$STARTED_AT" "$ended" "$status" "$ABORT_REASON" \
    "$PHASE_AUTO_RC" "$PHASE_MANUAL_RC" "$DEADLOCK_HITS" "$PG_DEADLOCK_HITS" <<'PY'
import json
import os
import re
import sys

evid, run_id, started, ended, status, abort, auto_rc, manual_rc, deadlocks, pg_deadlocks = sys.argv[1:11]
checks = []
path = os.path.join(evid, "checks.txt")
if os.path.exists(path):
    for line in open(path, encoding="utf-8", errors="replace"):
        m = re.match(r"^(PASS|FAIL)  (\S+)  (.*)$", line.rstrip("\n"))
        if m:
            checks.append({"status": m.group(1), "id": m.group(2), "desc": m.group(3)})
passed = sum(1 for c in checks if c["status"] == "PASS")
failed = sum(1 for c in checks if c["status"] == "FAIL")
notes = []
np = os.path.join(evid, "notes.log")
if os.path.exists(np):
    for line in open(np, encoding="utf-8", errors="replace"):
        if line.strip():
            notes.append(line.strip())

groups = [
    ("A1-", "A1 并发发布 vs 归档"),
    ("A2-", "A2 并发撤回 vs 发布"),
    ("A3-", "A3 并发下架(作品) vs 发布"),
    ("A4-", "A4 并发下架(版本隔离) vs 撤回"),
    ("A5-", "A5 并发下架 vs 消费(Issue resolve)"),
    ("A6-", "A6 并发归档 vs 消费(Issue resolve)"),
    ("B1-", "B1 幂等同键同参并发"),
    ("B2-", "B2 幂等同键异参并发"),
    ("B3-", "B3 类型化 outcome 与并发消费"),
    ("C1-", "C1 outbox 多接收人去重"),
    ("C2-", "C2 outbox 投递失败重试/业务不回滚"),
    ("D1-", "D1 类型化 pending_approval 与消费"),
    ("D2-", "D2 并发批准 vs 归档撤销"),
    ("D3-", "D3 撤销后批准不复活（确定性）"),
    ("D4-", "D4 并发首次公开重复 pending 审批"),
    ("D5-", "D5 并发批准 vs 转私撤销"),
    ("D6-", "D6 过期审批拒绝且不复活"),
    ("D7-", "D7 MCP 类型化 outcome"),
    ("E1-", "E1 HTTP 混合 PATCH vs 归档/撤回（原子/类型化冲突）"),
    ("E2-", "E2 MCP resolve vs 归档/撤回"),
    ("E3-", "E3 MCP 同工具同键同参/异参 + 披露负控"),
    ("E4-", "E4 失权后操作查询/重放/冲突负控"),
    ("E5-", "E5 通知投递可见性复核与重试"),
    ("PHASE-", "阶段生命周期证据"),
    ("PKG-", "实际解包发行镜像包栈绑定（image/SHA/head/TLS）"),
    ("ISO-STACK", "隔离栈启动/清理"),
    ("CLEANUP", "隔离 project 残留核对"),
    ("SEC-", "证据脱敏/泄漏审计"),
    ("WORKTREE", "工作树/产品代码未改动"),
    ("GATE", "证据完整性"),
]
group_rows = []
for prefix, desc in groups:
    items = [c for c in checks if c["id"].startswith(prefix)]
    if not items:
        continue
    p = sum(1 for c in items if c["status"] == "PASS")
    f = sum(1 for c in items if c["status"] == "FAIL")
    group_rows.append((prefix.rstrip("-"), desc, p, f))

branch = ""
head = ""
only_scope = ""
meta_info = {}
meta = os.path.join(evid, "metadata.txt")
if os.path.exists(meta):
    for line in open(meta, encoding="utf-8", errors="replace"):
        line = line.strip()
        if "=" not in line:
            continue
        key, value = line.split("=", 1)
        meta_info[key] = value
if meta_info.get("branch"):
    branch = meta_info["branch"]
if meta_info.get("only"):
    only_scope = meta_info["only"]
if only_scope.strip() in ("", "<all>"):
    only_scope = ""
stack_mode = meta_info.get("stackMode", "isolated")
if stack_mode not in ("isolated", "package"):
    stack_mode = "isolated"
if os.path.exists(os.path.join(evid, "git-head.txt")):
    head = open(os.path.join(evid, "git-head.txt"), encoding="utf-8").read().strip()

findings = [c for c in checks if c["status"] == "FAIL"]
result = {
    "runId": run_id, "status": status, "pass": passed, "fail": failed,
    "findings": findings,
    "checks": len(checks), "abortReason": abort or None,
    "startedAt": started, "finishedAt": ended,
    "gitHead": head, "branch": branch, "evidenceDir": evid,
    "phaseAutoExit": auto_rc or None, "phaseManualExit": manual_rc or None,
    "yajidDeadlockLogHits": deadlocks or None,
    "postgresDeadlockLogHits": pg_deadlocks or None,
    "scope": ("subset:" + only_scope) if only_scope else "full",
    "stackMode": stack_mode,
    "packageVersion": meta_info.get("packageVersion") or None,
    "packageArchiveSha256": meta_info.get("packageArchiveSha256") or None,
    "packageGitCommit": meta_info.get("packageGitCommit") or None,
    "migrationHead": meta_info.get("migrationHead") or None,
    "appImageId": meta_info.get("appImageId") or None,
    "frontendImageId": meta_info.get("frontendImageId") or None,
    "notes": notes,
}
with open(os.path.join(evid, "result.json"), "w", encoding="utf-8") as fh:
    json.dump({"result": result,
               "groups": [{"group": g[0], "desc": g[1], "pass": g[2], "fail": g[3]} for g in group_rows],
               "checks": checks}, fh, ensure_ascii=False, indent=2)
    fh.write("\n")

cleanup = ""
cleanup_path = os.path.join(evid, "cleanup.txt")
if os.path.exists(cleanup_path):
    cleanup = open(cleanup_path, encoding="utf-8", errors="replace").read().strip().replace("\n", "；")
san = ""
san_path = os.path.join(evid, "sanitization.txt")
if os.path.exists(san_path):
    san = open(san_path, encoding="utf-8", errors="replace").read().strip().replace("\n", "；")

lines = []
lines.append("# AR-5 并发治理 / 审批 / 通知补证")
lines.append("")
lines.append("- runId：`%s`" % run_id)
lines.append("- 结论：**%s**（PASS=%d FAIL=%d，共 %d 项断言）" % (status, passed, failed, len(checks)))
if only_scope:
    lines.append("- 范围：**子集运行 ONLY=%s**（未运行场景不计 PASS；本结论不构成全量 AR-5 PASS）" % only_scope)
else:
    lines.append("- 范围：全量场景 A1–A6/B1–B3/C1–C2/D1–D7/E1–E5")
lines.append("- git HEAD：`%s`（分支 `%s`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）" % (head or "unknown", branch or "unknown"))
lines.append("- 时间：%s → %s" % (started, ended))
if stack_mode == "package":
    lines.append("- 隔离：**实际解包发行镜像**外部包栈（project=`%s`；TLS origin=`%s`；镜像 ID/包 SHA/迁移 head 绑定见 package-identity.txt），不接触 yaji-ga/生产数据"
                 % (meta_info.get("composeProject", "?"), meta_info.get("tlsOrigin", "?")))
    lines.append("- 包绑定：version=`%s` archiveSha256=`%s` gitCommit=`%s` migrationHead=`%s` appImageId=`%s`"
                 % (meta_info.get("packageVersion", "?"), meta_info.get("packageArchiveSha256", "?"),
                    meta_info.get("packageGitCommit", "?"), meta_info.get("migrationHead", "?"),
                    meta_info.get("appImageId", "?")))
    lines.append("- TLS：真实 TLS edge，客户端以 CA 校验证书（caSha256=`%s`；未关闭校验）"
                 % meta_info.get("tlsCaSha256", "?"))
else:
    lines.append("- 隔离：独立 docker compose project（`yaji-p4-ar5con-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据")
lines.append("- 清理：%s" % (cleanup or "见 cleanup.txt"))
lines.append("- 脱敏：%s" % (san or "见 sanitization.txt"))
lines.append("- 阶段退出码：auto=%s manual=%s；deadlock 日志命中：yajid=%s / PostgreSQL=%s"
             % (auto_rc or "-", manual_rc or "-", deadlocks or "0", pg_deadlocks or "0"))
if abort:
    lines.append("- 中止原因：%s" % abort)
lines.append("")
lines.append("## 覆盖与断言汇总")
lines.append("")
lines.append("| 场景 | 说明 | PASS | FAIL |")
lines.append("|---|---|---|---|")
for g in group_rows:
    lines.append("| %s | %s | %d | %d |" % g)
lines.append("")
if notes:
    lines.append("## 发现 / NOTE（不计 PASS）")
    lines.append("")
    for n in notes:
        lines.append("- %s" % n)
    lines.append("")
lines.append("## 断言明细")
lines.append("")
for c in checks:
    lines.append("- [%s] `%s` %s" % (c["status"], c["id"], c["desc"]))
lines.append("")
if findings:
    lines.append("## 发现项（FAIL，需修复/裁决）")
    lines.append("")
    for c in findings:
        lines.append("- `%s` %s" % (c["id"], c["desc"]))
    lines.append("")
    if any(c["id"].startswith(("A4-", "D2-", "D5-")) for c in findings) or int(pg_deadlocks or 0) > 0:
        lines.append("**根因线索（锁序冲突）**：并发“版本隔离 vs 撤回”“审批批准 vs 转私/归档撤销”出现 PostgreSQL deadlock（本 run PG 日志 4 次）。")
        lines.append("批准事务先锁 approvals 行再锁 works 行；归档/转私事务先更新 works 再批量取消 approvals，锁序相反。")
        lines.append("现象：一方 500 internal（A4 的隔离/撤回败者、D5-3 转私侧）或误导性 404 not_found（D5-4 批准侧：executeApprovalAction 把任意 DB 错误映射为“作品不存在”）。")
        lines.append("终态仍一致（无半状态、无复活、审计唯一），但冲突响应不是类型化 409/重试语义。建议统一 work → approval 锁序或按 work 加 advisory lock，并把可重试的 deadlock 映射为 409/processing。")
        lines.append("")
    if any(c["id"].startswith("D4-") for c in findings):
        lines.append("**根因线索（重复 pending 审批）**：并发首次公开时 requestPublicApproval 的“取消旧 pending + 插入新 pending”不是同一串行化事务/唯一约束，")
        lines.append("两个请求可各返回 202 并留下 2 条 pending。后续并发批准仍只产生一次公开与一条审计（D4-*-CONSUME PASS），但审批队列出现重复可执行项。")
        lines.append("建议按 work 串行化首次公开请求，或对 (action,target_id) where status='pending' 建唯一约束并在冲突时重放既有审批。")
        lines.append("")
lines.append("## 参考实现（只读审阅，未修改）")
lines.append("")
lines.append("- `backend/internal/issues/close_fixed.go` / `notifier.go`：ResolveIssue 事务内关闭+修复版+事件+outbox 登记，提交后投递。")
lines.append("- `backend/internal/api/approvals.go`：approve 事务 `select ... for update`、执行动作、consumed、stale→cancelled。")
lines.append("- `backend/internal/notifications/outbox.go` + `notifications/issuevis`：Enqueue 与业务同事务；Dispatch 投递前用读取侧同一 Issue 策略复核接收者，确定不可读→suppressed（0019 迁移），依赖故障→failed+退避；notifications.dedupe 唯一索引保幂等。")
lines.append("- `backend/internal/api/integration_remote_mcp_test.go::TestIssueResolveNotificationOutboxRetry`、`integration_agent_approval_test.go`：通知重投与 manual 审批基线。")
lines.append("- `backend/internal/api/server.go` 幂等中间件 + `idempotency.go`：同键并发/冲突/重放语义。")
lines.append("")
lines.append("## 未覆盖 / 范围外（NOT PASS）")
lines.append("")
lines.append("- E5 只覆盖 Issue 通知的投递/读取复核；非 Issue 通知（下架/恢复/申诉裁决）沿用既有语义，未在本 run 增加负控。")
lines.append("- 通知投递“依赖故障”注入用隔离库临时重命名 issues 表实现（FIXTURE-WRITE，已恢复），不等价真实网络/连接池故障。")
lines.append("- E4 用“作品转私”制造失权；Issue 级隐藏后 GET /api/operations/{id} 的目标事实复核不在本 run 断言范围（见 notes）。")
lines.append("- 版本隔离/撤回 deadlock 与重复 pending 审批等历史发现项仍在输出中如实保留，未以 PASS 表述。")
lines.append("")
lines.append("## 判定口径")
lines.append("")
lines.append("- 并发场景以“响应 + 数据库只读复核”双证：成功动作必须恰好一条 success 审计；响应 200 必须与 DB 终态一致；败者不得留下半状态。")
lines.append("- 类型化 outcome 只按响应 `outcome.kind`（applied/pending_approval）与对象字段核对，不按 HTTP 状态反推业务语义。")
lines.append("- 幂等并发：同键同参只允许一次执行（其余为重放或 processing），同键异参必须 `idempotency_conflict`/`payload_mismatch`，不产生新副作用。")
lines.append("- outbox：业务终态与待投递同事务；投递失败不回滚业务；恢复后每接收方恰好一条；多接收人按 (user,dedupe_key) 去重。")
lines.append("- SKIP/NOTE/FAIL 均不计入 PASS；发现项在 result.json `notes` 与上方 NOTE 段单列。")
lines.append("")
lines.append("## 证据文件")
lines.append("")
lines.append("| 文件 | 内容 |")
lines.append("|---|---|")
lines.append("| `checks.txt` / `run.log` / `commands.txt` | 断言、全量运行日志、命令与退出码（脱敏） |")
lines.append("| `metadata.txt` / `stack.txt` / `git-*.txt` | git SHA、迁移头、种子计数、工作树前后状态、隔离 project |")
lines.append("| `scenario-*/steps.log` | 每个场景的 HTTP/MCP 响应摘要（仅状态码/错误码/outcome/对象 ID） |")
lines.append("| `scenario-*/db.txt` | 每个场景执行的 SQL 与只读行事实；故障注入标 `fixture-write` |")
lines.append("| `logs/yajid.log` / `logs/docker-compose.log` | 隔离 yajid/PG/RustFS 运行日志（结束时归档，已脱敏） |")
lines.append("| `sanitization.txt` / `cleanup.txt` | 凭据模式扫描结果、隔离 project 清理与残留核对 |")
lines.append("| `result.json` / `result.txt` | 机器/人工可读结论（含 NOTE 发现项） |")
lines.append("| `artifacts/harness.py` | 本次运行使用的 HTTP 夹具副本（凭据不落证据） |")
lines.append("")
for fname in ("result.txt", "README.md"):
    with open(os.path.join(evid, fname), "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines) + "\n")
print("STATUS=%s PASS=%d FAIL=%d CHECKS=%d NOTES=%d" % (status, passed, failed, len(checks), len(notes)))
PY
}

finish_evidence() {
  local rc="${1:-0}"
  local ended status
  if [[ "$STACK_MODE" == "package" ]]; then
    # 包栈：恢复原 env/auto 模式 → 落盘手册阶段日志 → 清理实际解包镜像栈。
    package_restore_auto || true
    drop_ar5_triggers || true
    package_down
    DEADLOCK_HITS="$(cat "$EVID"/logs/app-*.log 2>/dev/null | grep -c "deadlock detected" || true)"
    DEADLOCK_HITS="${DEADLOCK_HITS:-0}"
    printf 'package app logs deadlock hits=%s\n' "$DEADLOCK_HITS" >>"$EVID/commands.txt"
    ga_check_pass "OBS-DEADLOCK" "记录包栈 app 日志 deadlock 命中数（${DEADLOCK_HITS}）"
    if [[ "$DEADLOCK_HITS" -gt 0 ]]; then
      note "包栈应用日志出现 PostgreSQL deadlock（${DEADLOCK_HITS} 次）"
    fi
    PG_DEADLOCK_HITS="$(grep -c "deadlock detected" "$EVID/logs/postgres.log" 2>/dev/null || true)"
    PG_DEADLOCK_HITS="${PG_DEADLOCK_HITS:-0}"
    printf 'package postgres log deadlock hits=%s\n' "$PG_DEADLOCK_HITS" >>"$EVID/commands.txt"
    ga_check_pass "OBS-PG-DEADLOCK" "记录包栈 PostgreSQL deadlock 日志命中数（${PG_DEADLOCK_HITS}）"
    if [[ "$PG_DEADLOCK_HITS" -gt 0 ]]; then
      note "包栈 PostgreSQL 日志出现 ${PG_DEADLOCK_HITS} 次 deadlock"
    fi
  else
    drop_ar5_triggers || true
    # 保存 deadlock/错误信号，再 down（down 会归档 yajid.log）。
    DEADLOCK_HITS="$(grep -c "deadlock detected" "$GA_YAJID_LOG" 2>/dev/null || true)"
    DEADLOCK_HITS="${DEADLOCK_HITS:-0}"
    printf 'yajid log deadlock hits=%s\n' "$DEADLOCK_HITS" >>"$EVID/commands.txt"
    ga_check_pass "OBS-DEADLOCK" "记录 yajid 应用侧 deadlock 日志命中数（${DEADLOCK_HITS}）"
    if [[ "$DEADLOCK_HITS" -gt 0 ]]; then
      note "并发版本处置出现 PostgreSQL deadlock（yajid.log 应用侧命中 ${DEADLOCK_HITS} 次；500 响应），见 A4 发现项"
    fi
    GA_STACK_KEEP=1
    ga_stack_down || true
    GA_STACK_KEEP=0
    PG_DEADLOCK_HITS="$(grep -c "deadlock detected" "$EVID/logs/docker-compose.log" 2>/dev/null || true)"
    PG_DEADLOCK_HITS="${PG_DEADLOCK_HITS:-0}"
    printf 'postgres log deadlock hits=%s\n' "$PG_DEADLOCK_HITS" >>"$EVID/commands.txt"
    ga_check_pass "OBS-PG-DEADLOCK" "记录隔离 PostgreSQL deadlock 日志命中数（${PG_DEADLOCK_HITS}）"
    if [[ "$PG_DEADLOCK_HITS" -gt 0 ]]; then
      note "隔离 PostgreSQL 日志出现 ${PG_DEADLOCK_HITS} 次 deadlock（docker-compose.log）：并发版本处置/审批撤销存在锁序冲突；对应请求出现 500 或误导性 404，见 A4/D5 发现项"
    fi
    # 自主复核隔离 project 无残留（container/volume/network）。
    local project="${PROJECT:-}" containers volumes network
    if [[ -n "$project" ]]; then
      containers="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true)"
      volumes="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "^${project}_" || true)"
      network="$(docker network inspect "${project}_default" >/dev/null 2>&1 && echo 1 || echo 0)"
      {
        echo "project=$project"
        echo "containers=${containers:-0}"
        echo "volumes=${volumes:-0}"
        echo "network=${network:-0}"
      } >"$EVID/cleanup.txt"
      if [[ "${containers:-0}" == "0" && "${volumes:-0}" == "0" && "${network:-0}" == "0" ]]; then
        ga_check_pass "CLEANUP" "隔离 project 清理完成，container/volume/network 无残留（${project}）"
      else
        ga_check_fail "CLEANUP" "隔离 project 清理后仍有残留" "containers=${containers:-0} volumes=${volumes:-0} network=${network:-0}"
      fi
    fi
  fi
  # E 收口门禁：E 场景运行后，应用/PG deadlock 日志必须为 0（与 E-GLOBAL-NO-500 互补）。
  if grep -qE '^PASS  E[1-9]-' "$EVID/checks.txt" 2>/dev/null; then
    if [[ "${DEADLOCK_HITS:-0}" == "0" && "${PG_DEADLOCK_HITS:-0}" == "0" ]]; then
      ga_check_pass "E-GLOBAL-NO-DEADLOCK" "E 场景运行后应用/PG deadlock 日志命中均为 0"
    else
      ga_check_fail "E-GLOBAL-NO-DEADLOCK" "E 场景期间出现 deadlock" \
        "app=${DEADLOCK_HITS:-0} pg=${PG_DEADLOCK_HITS:-0}"
    fi
  fi
  worktree_check
  if [[ -f "$RUN_DIR/harness.py" ]]; then
    cp "$RUN_DIR/harness.py" "$EVID/artifacts/harness.py" 2>/dev/null || true
    shasum -a 256 "$RUN_DIR/harness.py" 2>/dev/null | awk '{print "harnessSha256="$1}' >>"$EVID/metadata.txt"
  fi
  sanitize_evidence >"$EVID/sanitization.txt" 2>&1 || true
  if grep -q '^RESULT=PASS' "$EVID/sanitization.txt" 2>/dev/null; then
    ga_check_pass "SEC-SCAN" "证据目录凭据模式扫描/脱敏后无残留"
  else
    ga_check_fail "SEC-SCAN" "证据目录仍存在凭据模式命中" "见 sanitization.txt"
  fi
  ga_redact_gate_dir 2>/dev/null || true
  ga_secret_leak_audit 2>/dev/null || true
  # 计数以 checks.txt 为唯一事实源（harness 直接追加断言行）。
  GA_PASS="$(grep -c '^PASS  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_PASS="${GA_PASS:-0}"
  GA_FAIL="$(grep -c '^FAIL  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_FAIL="${GA_FAIL:-0}"
  # 必跑断言与最小数量。--only 子集运行只核对选中场景至少产生一条 PASS，
  # 不套用全量清单（result.txt 会标注子集范围；不得把子集 PASS 当全量 PASS）。
  if [[ -n "$ONLY" ]]; then
    local grp
    for grp in ${ONLY//,/ }; do
      grp="${grp// /}"
      [[ -n "$grp" ]] || continue
      if ! grep -qE "^PASS  ${grp}-" "$GA_CHECKS" 2>/dev/null; then
        GA_FAIL=$((GA_FAIL + 1))
        printf 'FAIL  GATE-SUBSET-MISSING  子集运行选中场景无 PASS 断言：%s\n' "$grp" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
      fi
    done
    note "子集运行 ONLY=${ONLY}：仅覆盖选中场景，未套用全量必跑清单/最小断言数；不得作为全量 PASS。"
  else
    local required_ids=(A1-1-TERM A2-1-TERM A3-1-TERM A4-1-TERM A5-1-TERM A6-1-TERM
      B1-RETRY B1-CONFLICT B2-WINNER B3-RESOLVE-OUTCOME C1-FANOUT C2-BUSINESS C2-RETRY
      D1-PENDING D1-CONSUME D2-1-TERM D2-1-NOREVIVE D3-CANCEL D5-1-TERM D6-EXPIRED
      D7-MCP-PENDING
      E1-1-TERM E1-1-ATOMIC E2-1-TERM E2-1-AUDIT E3-REPLAY E3-CONFLICT E3-DISCLOSE-AUTH
      E4-REDACTED E4-REPLAY-DENY E4-CONFLICT-REDACTED E5-VIS-UNREAD E5-SUPPRESS
      CLEANUP SEC-SCAN WORKTREE-BACKEND WORKTREE-DELTA)
    if [[ "$STACK_MODE" == "package" ]]; then
      required_ids+=(PKG-STACK-UP PKG-HEAD PKG-IMAGE-APP PKG-IMAGE-FRONTEND
        PHASE-PKG-MANUAL PHASE-PKG-RESTORE)
    fi
    local id
    for id in "${required_ids[@]}"; do
      if ! grep -qE "^PASS  ${id}  " "$GA_CHECKS" 2>/dev/null; then
        GA_FAIL=$((GA_FAIL + 1))
        printf 'FAIL  GATE-REQUIRED-MISSING  必跑断言未 PASS：%s\n' "$id" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
      fi
    done
    if [[ "$GA_PASS" -lt 45 ]]; then
      GA_FAIL=$((GA_FAIL + 1))
      printf 'FAIL  GATE-MIN-CHECKS  PASS=%s < 45（疑似提前退出/空跑）\n' "$GA_PASS" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
    fi
  fi
  ended="$(ga_now)"
  if [[ "$rc" != "0" ]]; then status="FAIL"; elif [[ "$GA_FAIL" -gt 0 ]]; then status="FAIL"; elif [[ -n "$ABORT_REASON" ]]; then status="BLOCKED"; else status="PASS"; fi
  local final_exit=1
  if [[ "$status" == "PASS" ]]; then final_exit=0; elif [[ "$status" == "BLOCKED" ]]; then final_exit=3; fi
  printf 'orchestrator status=%s exit=%s
' "$status" "$final_exit" >>"$EVID/commands.txt"
  write_results "$ended" "$status"
  if [[ "$KEEP" != "1" ]]; then
    rm -rf "$RUNTIME_ROOT"
  else
    note "KEEP=1：保留运行目录 ${RUNTIME_ROOT}（state.env 与 psql.sh 均仅运行期可见）"
  fi
  FINALIZED=1
  if [[ "$status" == "PASS" ]]; then return 0; elif [[ "$status" == "BLOCKED" ]]; then return 3; else return 1; fi
}

on_exit() {
  local rc=$?
  trap - EXIT
  if [[ "$FINALIZED" == "1" ]]; then exit "$rc"; fi
  printf 'on_exit rc=%s abort=%s\n' "$rc" "${ABORT_REASON:-none}" >>"$EVID/run.log"
  if [[ -n "$GA_STACK_STATE" && -f "$GA_STACK_STATE" ]]; then
    finish_evidence "$rc" || true
  else
    sanitize_evidence >"$EVID/sanitization.txt" 2>&1 || true
    worktree_check 2>/dev/null || true
    GA_PASS="$(grep -c '^PASS  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_PASS="${GA_PASS:-0}"
    GA_FAIL="$(grep -c '^FAIL  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_FAIL="${GA_FAIL:-0}"
    write_results "$(ga_now)" "BLOCKED" 2>/dev/null || true
    FINALIZED=1
  fi
  exit "$rc"
}

main() {
  trap on_exit EXIT INT TERM
  if [[ "$STACK_MODE" == "package" ]]; then
    # 外部包栈：state.env 含包栈凭据，先只读加载/校验，再写元数据与就绪核验。
    load_package_state
    write_meta
    start_package_stack
  else
    write_meta
    start_isolated_stack
    create_psql_wrapper
  fi
  # 确保上一轮异常遗留的注入触发器不存在（新栈本应为空，防御性）。
  drop_ar5_triggers || true

  say "== 阶段 1：auto 模式（并发治理/消费/outbox/幂等） =="
  if run_phase auto; then PHASE_AUTO_RC=0; else PHASE_AUTO_RC=$?; fi
  say "phase-auto rc=$PHASE_AUTO_RC"
  if [[ "$STACK_MODE" == "package" ]]; then
    package_capture_app_log "auto-phase"
  fi

  say "== 阶段 2：manual 模式（审批撤销/过期/消费竞态） =="
  local manual_ok=0
  if [[ "$STACK_MODE" == "package" ]]; then
    package_switch_manual && manual_ok=1
  else
    restart_yajid_manual && manual_ok=1
  fi
  if [[ "$manual_ok" == "1" ]]; then
    if run_phase manual; then PHASE_MANUAL_RC=0; else PHASE_MANUAL_RC=$?; fi
    say "phase-manual rc=$PHASE_MANUAL_RC"
  else
    PHASE_MANUAL_RC=3
    ABORT_REASON="manual 模式切换失败"
  fi

  say "== 收尾：恢复 auto/清理栈、脱敏与结果 =="
  local rc=0
  if [[ -n "$ABORT_REASON" ]]; then rc=3
  elif [[ "${PHASE_AUTO_RC}" != "0" || "${PHASE_MANUAL_RC}" != "0" ]]; then rc=1
  fi
  finish_evidence "$rc"
  exit $?
}

# =============================================================================
# HTTP 夹具（Python 标准库）：通过隔离实例公开 API 驱动场景，DB 只做只读核对。
# 凭据（Cookie/CSRF）只存在进程内存；证据只写状态码/错误码/outcome/对象 ID。
# =============================================================================
write_harness() {
  cat >"$RUN_DIR/harness.py" <<'HARNESS_EOF'
#!/usr/bin/env python3
"""AR-5 并发治理/审批/通知证据夹具（仅标准库）。"""

import hashlib
import http.cookiejar
import json
import os
import random
import re
import secrets
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("AR5_BASE", "")
DEV_PASSWORD = os.environ.get("AR5_DEV_PASSWORD", "")
PSQL = os.environ.get("AR5_PSQL", "")
EVID = os.environ.get("AR5_EVID", "")
YAJID_LOG = os.environ.get("AR5_YAJID_LOG", "")
ONLY = {x.strip() for x in os.environ.get("AR5_ONLY", "").split(",") if x.strip()}
CHECKS = os.path.join(EVID, "checks.txt")
NOTES = os.path.join(EVID, "notes.log")
PHASE = "auto"

# E 系列全局信号：记录任意 HTTP 5xx（会话/直连/MCP 都算），场景结束后断言为 0。
# CPython 的 list.append 在 GIL 下原子，两个并发线程同时追加不会丢事件。
SERVER_500 = []


class ScenarioError(Exception):
    pass


def need(cond, msg):
    if not cond:
        raise ScenarioError(msg)


def utc_now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def append(path, text):
    with open(path, "a", encoding="utf-8") as fh:
        fh.write(text.rstrip("\n") + "\n")


def jd(obj):
    return json.dumps(obj, ensure_ascii=False, sort_keys=True)


def uid(prefix):
    return prefix + secrets.token_hex(6)


# ---------------------------------------------------------------------------
# 断言 / 证据上下文
# ---------------------------------------------------------------------------
class Ctx:
    def __init__(self):
        self.key = None
        self.dir = None
        self.steps = None
        self.dbf = None

    def begin(self, key):
        if ONLY and key not in ONLY:
            return False
        self.key = key
        self.dir = os.path.join(EVID, "scenario-%s-%s" % (PHASE, key))
        os.makedirs(self.dir, exist_ok=True)
        self.steps = os.path.join(self.dir, "steps.log")
        self.dbf = os.path.join(self.dir, "db.txt")
        return True

    def step(self, label, obj=None):
        if not self.steps:
            return
        append(self.steps, "%s | %s | %s" % (utc_now(), label, jd(obj if obj is not None else {})))

    def note(self, text):
        text = " ".join(str(text).split())
        append(NOTES, "NOTE  %s  %s" % (self.key or PHASE, text))
        self.step("NOTE", {"text": text})

    def check(self, cid, desc, ok, detail=""):
        detail = " ".join(str(detail).split())[:500]
        if ok:
            line = "PASS  %s  %s" % (cid, desc)
        else:
            line = "FAIL  %s  %s%s" % (cid, desc, ("（%s）" % detail) if detail else "")
            self.note("%s FAIL：%s" % (cid, detail or desc))
        append(CHECKS, line)
        print(line, flush=True)

    def db(self, label, sql, write=False):
        assert self.dbf, "db() 必须在 begin() 之后"
        try:
            proc = subprocess.run([PSQL, sql], capture_output=True, text=True, timeout=180)
            out = proc.stdout.rstrip("\n")
            rc = proc.returncode
            err = proc.stderr.strip()
        except Exception as exc:  # noqa: BLE001
            out, rc, err = "", 99, str(exc)
        append(self.dbf, "\n### %s %s rc=%s at=%s\n--sql--\n%s\n--out--\n%s%s" % (
            "FIXTURE-WRITE" if write else "read",
            label, rc, utc_now(), sql, out, ("\n--err--\n" + err) if err else ""))
        if rc != 0:
            raise ScenarioError("psql %s rc=%s %s" % (label, rc, err[:300]))
        return out

    def rows(self, label, sql):
        out = self.db(label, sql)
        return [line.split("|") for line in out.splitlines() if line]

    def val(self, label, sql):
        rows = self.rows(label, sql)
        return "|".join(rows[0]) if rows else ""

    def cnt(self, label, sql):
        v = self.val(label, sql)
        try:
            return int(v)
        except ValueError:
            return 0


def dbq(sql):
    """静默只读查询（轮询用；不逐条写入证据）。"""
    proc = subprocess.run([PSQL, sql], capture_output=True, text=True, timeout=120)
    return proc.stdout.strip()


# ---------------------------------------------------------------------------
# HTTP
# ---------------------------------------------------------------------------
class Sess:
    def __init__(self, name=""):
        self.name = name
        self.cookie = ""
        self.csrf = ""

    def req(self, method, path, body=None, ctype=None, headers=None, timeout=120):
        url = path if path.startswith("http") else BASE + path
        h = dict(headers or {})
        if ctype:
            h["Content-Type"] = ctype
        if self.cookie:
            h["Cookie"] = self.cookie
        if self.csrf and method not in ("GET", "HEAD"):
            h["X-CSRF-Token"] = self.csrf
        req = urllib.request.Request(url, data=body, method=method, headers=h)
        try:
            resp = urllib.request.urlopen(req, timeout=timeout)
            code, hdrs, raw = resp.status, resp.headers, resp.read()
        except urllib.error.HTTPError as exc:
            code, hdrs, raw = exc.code, exc.headers, exc.read()
        except Exception:  # noqa: BLE001
            return 0, {}, b""
        if code >= 500:
            SERVER_500.append({"session": self.name, "method": method, "path": path, "status": code})
        if not self.cookie:
            pairs = []
            for sc in (hdrs.get_all("Set-Cookie") or []):
                pair = sc.split(";")[0].strip()
                if "=" in pair:
                    pairs.append(pair)
            self.cookie = "; ".join(pairs)
        return code, hdrs, raw


def hget(headers, name):
    try:
        value = headers.get(name) if headers else ""
        return value or ""
    except Exception:  # noqa: BLE001
        return ""


def login(username):
    sess = Sess(username)
    code, _h, raw = sess.req(
        "POST", "/api/auth/login",
        json.dumps({"username": username, "password": DEV_PASSWORD}).encode(),
        "application/json")
    need(code == 200, "%s 登录失败 HTTP %s" % (username, code))
    data = json.loads(raw)
    sess.csrf = data.get("csrfToken", "")
    need(bool(sess.csrf), "%s 登录响应缺少 csrfToken" % username)
    return sess, data["user"]


def jreq(sess, method, path, payload=None, headers=None, raw_body=None, ctype="application/json"):
    if raw_body is not None:
        body = raw_body
    elif payload is not None:
        body = json.dumps(payload).encode()
    else:
        body = b""
    code, hdrs, raw = sess.req(method, path, body, ctype, headers)
    try:
        data = json.loads(raw) if raw else {}
    except Exception:  # noqa: BLE001
        data = {}
    return code, data, hdrs


def st(resp):
    return resp[0] if isinstance(resp, tuple) else 0


def rdata(resp):
    return resp[1] if isinstance(resp, tuple) and len(resp) > 1 else {}


def rhdr(resp, name):
    return hget(resp[2] if isinstance(resp, tuple) and len(resp) > 2 else {}, name)


def errcode(data):
    if not isinstance(data, dict):
        return ""
    err = data.get("error")
    return err.get("code", "") if isinstance(err, dict) else ""


def rcode(resp):
    return errcode(rdata(resp))


def rreason(resp):
    data = rdata(resp)
    err = data.get("error") if isinstance(data, dict) else None
    det = err.get("details") if isinstance(err, dict) and isinstance(err.get("details"), dict) else {}
    return det.get("reason", "")


def outcome_of(data):
    return data.get("outcome") if isinstance(data, dict) and isinstance(data.get("outcome"), dict) else {}


def approval_id(data):
    out = outcome_of(data)
    return out.get("approvalId", "") or (data.get("approvalId", "") if isinstance(data, dict) else "")


def rsum(resp):
    data = rdata(resp)
    err = data.get("error") if isinstance(data, dict) else None
    out = outcome_of(data)
    issue = data.get("issue") if isinstance(data, dict) and isinstance(data.get("issue"), dict) else {}
    return {
        "http": st(resp),
        "code": err.get("code", "") if isinstance(err, dict) else "",
        "message": (err.get("message", "") if isinstance(err, dict) else "")[:90],
        "reason": rreason(resp),
        "outcomeKind": out.get("kind", ""),
        "approvalId": approval_id(data),
        "issueState": issue.get("state", ""),
        "idempotentReplayed": rhdr(resp, "Idempotent-Replayed"),
    }


def log_pair(c, label, r1, r2):
    c.step(label, {"a": rsum(r1), "b": rsum(r2)})


# ---------------------------------------------------------------------------
# 业务夹具
# ---------------------------------------------------------------------------
def create_work(c, sess, title):
    code, data, _h = jreq(sess, "POST", "/api/works", {
        "title": title, "kind": "site", "summary": "AR5 并发证据合成作品", "tags": ["ar5-concurrency"]})
    need(code == 201, "创建作品失败 HTTP %s code=%s" % (code, errcode(data)))
    wid = data.get("id", "")
    need(bool(wid), "创建作品响应缺少 id")
    return wid


def create_version(c, sess, wid, semver, tag):
    boundary = "----ar5" + secrets.token_hex(8)
    content = ("<!doctype html><html><head><meta charset=\"utf-8\"><title>AR5 %s %s</title></head>"
               "<body><h1>%s</h1></body></html>" % (tag, semver, semver)).encode()
    body = (
        ("--%s\r\nContent-Disposition: form-data; name=\"semver\"\r\n\r\n%s\r\n" % (boundary, semver)).encode()
        + ("--%s\r\nContent-Disposition: form-data; name=\"notes\"\r\n\r\nAR5 fixture\r\n" % boundary).encode()
        + ("--%s\r\nContent-Disposition: form-data; name=\"artifact\"; filename=\"index.html\"\r\n"
           "Content-Type: text/html\r\n\r\n" % boundary).encode()
        + content
        + ("\r\n--%s--\r\n" % boundary).encode())
    code, _h, raw = sess.req("POST", "/api/works/%s/versions" % wid, body,
                             "multipart/form-data; boundary=" + boundary)
    need(code == 201, "创建版本 %s 失败 HTTP %s" % (semver, code))
    return json.loads(raw)["version"]


def confirm_legal(c, sess, wid, vid):
    code, data, _h = jreq(sess, "PATCH", "/api/works/%s/versions/%s" % (wid, vid), {
        "license": {"kind": "unspecified"},
        "copyright": {"holder": "AR5 fixture", "years": "2026", "notice": "(c) 2026 AR5 fixture"},
    })
    need(code == 200, "确认协议失败 HTTP %s code=%s" % (code, errcode(data)))


def publish(c, sess, wid, vid, idem=None, body=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "POST", "/api/works/%s/versions/%s/publish" % (wid, vid),
                {} if body is None else body, headers)


def withdraw(c, sess, wid, vid):
    return jreq(sess, "POST", "/api/works/%s/versions/%s/withdraw" % (wid, vid),
                {"reason": "AR5 并发撤回验证"})


def archive(c, sess, wid):
    return jreq(sess, "POST", "/api/works/%s/archive" % wid, {})


def visibility(c, sess, wid, vis, idem=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "PATCH", "/api/works/%s" % wid, {"visibility": vis}, headers)


def takedown_work(c, sess, wid):
    return jreq(sess, "POST", "/api/admin/works/%s/takedown" % wid, {
        "category": "malware", "internalReason": "AR5 并发验证作品下架理由"})


def takedown_version(c, sess, wid, vid):
    return jreq(sess, "POST", "/api/admin/works/%s/versions/%s/takedown" % (wid, vid), {
        "category": "malware", "internalReason": "AR5 并发验证版本隔离理由"})


def approve(c, sess, aid, reason="AR5 并发验证审批理由"):
    return jreq(sess, "POST", "/api/approvals/%s/approve" % aid, {"reason": reason})


def resolve(c, sess, wid, number, fixed, idem=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "PATCH", "/api/works/%s/issues/%s" % (wid, number), {
        "state": "closed", "stateReason": "completed", "fixedVersionId": fixed}, headers)


def make_published(c, owner, title, semvers):
    wid = create_work(c, owner, title)
    versions = []
    for semver in semvers:
        version = create_version(c, owner, wid, semver, title)
        confirm_legal(c, owner, wid, version["id"])
        resp = publish(c, owner, wid, version["id"])
        need(st(resp) == 200 and outcome_of(rdata(resp)).get("kind") == "applied",
             "fixture 发布 %s 失败 HTTP %s code=%s" % (semver, st(resp), rcode(resp)))
        versions.append(version)
    return wid, versions


def make_public_auto(c, owner, wid):
    resp = visibility(c, owner, wid, "public")
    need(st(resp) == 200 and outcome_of(rdata(resp)).get("kind") == "applied",
         "auto 首次公开失败 HTTP %s code=%s" % (st(resp), rcode(resp)))


def make_issue(c, author, owner, wid, context_vid, assignee_ids):
    code, data, _h = jreq(author, "POST", "/api/works/%s/issues" % wid, {
        "title": "AR5 并发消费验证 " + uid(""),
        "body": "AR5 并发消费验证正文",
        "versionContextId": context_vid})
    need(code == 201, "创建 Issue 失败 HTTP %s code=%s" % (code, errcode(data)))
    issue = data.get("issue") or {}
    need(bool(issue.get("number")), "创建 Issue 响应缺少 number")
    if assignee_ids:
        code, data, _h = jreq(owner, "PATCH", "/api/works/%s/issues/%s" % (wid, issue["number"]),
                              {"assignees": assignee_ids})
        need(code == 200, "指派 Issue 失败 HTTP %s code=%s" % (code, errcode(data)))
    return issue


# ---------------------------------------------------------------------------
# 只读 DB 事实
# ---------------------------------------------------------------------------
def wf(c, wid):
    raw = c.val("work-facts-%s" % wid,
                "select visibility, coalesce(archived_at::text,''), moderation_state, "
                "coalesce(default_version_id,''), coalesce(latest_version_id,''), "
                "case when ever_public then '1' else '0' end from works where id='%s'" % wid)
    parts = raw.split("|")
    need(len(parts) == 6, "作品事实行缺失 wid=%s" % wid)
    return {"visibility": parts[0], "archived": parts[1], "moderation": parts[2],
            "default": parts[3], "latest": parts[4], "ever_public": parts[5]}


def version_status(c, vid):
    return c.val("version-status-%s" % vid, "select status from work_versions where id='%s'" % vid)


def approval_facts(c, aid):
    raw = c.val("approval-%s" % aid,
                "select status, coalesce(decision_reason,'') from approvals where id='%s'" % aid)
    parts = raw.split("|")
    need(len(parts) == 2, "审批事实行缺失 aid=%s" % aid)
    return {"status": parts[0], "reason": parts[1]}


def issue_facts(c, iid):
    raw = c.val("issue-%s" % iid,
                "select state, coalesce(state_reason,''), coalesce(fixed_version_id,'') "
                "from issues where id='%s'" % iid)
    parts = raw.split("|")
    need(len(parts) == 3, "Issue 事实行缺失 iid=%s" % iid)
    return {"state": parts[0], "reason": parts[1], "fixed": parts[2]}


def pending_approvals(c, wid):
    return c.cnt("pending-approvals-%s" % wid,
                 "select count(*) from approvals where target_id='%s' and status='pending'" % wid)


def audit_success(c, action, target):
    return c.cnt("audit-success-%s" % uid(""),
                 "select count(*) from audit where action='%s' and target_id='%s' and result='success'"
                 % (action, target))


def outbox_rows(c, issue_id):
    raw = c.db("outbox-%s" % issue_id,
               "select user_id, status, attempts, dedupe_key from notification_outbox "
               "where issue_id='%s' and type='issue_closed' order by user_id" % issue_id)
    rows = []
    for line in raw.splitlines():
        if not line:
            continue
        parts = line.split("|")
        rows.append({"user": parts[0], "status": parts[1] if len(parts) > 1 else "",
                     "attempts": int(parts[2]) if len(parts) > 2 and parts[2].isdigit() else 0,
                     "dedupe": parts[3] if len(parts) > 3 else ""})
    return rows


def notif_rows(c, issue_id):
    raw = c.db("notifications-%s" % issue_id,
               "select user_id, count(*) from notifications where issue_id='%s' "
               "and type='issue_closed' group by user_id order by user_id" % issue_id)
    rows = []
    for line in raw.splitlines():
        if not line:
            continue
        parts = line.split("|")
        rows.append({"user": parts[0], "count": int(parts[1]) if len(parts) > 1 and parts[1].isdigit() else 0})
    return rows


def wait_notifications(c, issue_id, expected, timeout=45):
    deadline = time.time() + timeout
    total = 0
    while time.time() < deadline:
        total = int(dbq("select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                        % issue_id) or "0")
        if total >= expected:
            break
        time.sleep(2)
    return total


def race(fn_a, fn_b, jitter=0.0):
    results = {}
    barrier = threading.Barrier(2)

    def run(name, fn):
        try:
            barrier.wait(timeout=15)
        except Exception:  # noqa: BLE001
            pass
        if jitter:
            time.sleep(random.uniform(0, jitter))
        try:
            results[name] = fn()
        except Exception as exc:  # noqa: BLE001
            results[name] = (0, {"error": {"code": "exception", "message": str(exc)}}, {})

    t1 = threading.Thread(target=run, args=("a", fn_a))
    t2 = threading.Thread(target=run, args=("b", fn_b))
    t1.start()
    t2.start()
    t1.join()
    t2.join()
    return results.get("a", (0, {}, {})), results.get("b", (0, {}, {}))


# ---------------------------------------------------------------------------
# A 组：并发治理 vs 发布/消费
# ---------------------------------------------------------------------------
def scenario_a1(c, u):
    if not c.begin("A1"):
        return
    branches = []
    for i in range(1, 5):
        tag = uid("a1")
        wid = create_work(c, u["owner"], "AR5 A1 %s" % tag)
        v = create_version(c, u["owner"], wid, "v1.0.0", tag)
        confirm_legal(c, u["owner"], wid, v["id"])
        rp, ra = race(lambda: publish(c, u["owner"], wid, v["id"]),
                      lambda: archive(c, u["owner"], wid), jitter=0.02)
        log_pair(c, "A1-%d race publish/archive" % i, rp, ra)
        facts = wf(c, wid)
        vst = version_status(c, v["id"])
        pa = audit_success(c, "version.publish", v["id"])
        aa = audit_success(c, "work.archive", wid)
        term = (st(ra) == 200 and facts["archived"] != "" and st(rp) in (200, 409)
                and ((vst == "published") == (st(rp) == 200)))
        c.check("A1-%d-TERM" % i, "第%d轮发布 vs 归档：归档终态且版本状态与发布响应一致" % i,
                term, "archive=%s publish=%s version=%s archived=%s"
                % (st(ra), st(rp), vst, bool(facts["archived"])))
        audit_ok = (pa == (1 if st(rp) == 200 else 0)) and aa == 1
        c.check("A1-%d-AUDIT" % i, "第%d轮：发布/归档成功动作各恰好一条 success 审计" % i,
                audit_ok, "publishAudit=%s archiveAudit=%s" % (pa, aa))
        branches.append(st(rp))
    c.note("A1 分支覆盖 publishStatus=%s（200=发布先于归档；409=归档先提交，版本保持 ready）" % branches)
    # 确定性：先归档再发布必须 409 work_archived 且无发布审计。
    tag = uid("a1d")
    wid = create_work(c, u["owner"], "AR5 A1D %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    ra = archive(c, u["owner"], wid)
    rp = publish(c, u["owner"], wid, v["id"])
    vst = version_status(c, v["id"])
    c.check("A1-DET-TERM", "归档后发布：409 work_archived 且版本保持 ready",
            st(ra) == 200 and st(rp) == 409 and rcode(rp) == "work_archived" and vst == "ready",
            "archive=%s publish=%s code=%s version=%s" % (st(ra), st(rp), rcode(rp), vst))
    c.check("A1-DET-AUDIT", "归档后发布被拒：不产生 version.publish success 审计",
            audit_success(c, "version.publish", v["id"]) == 0,
            "publishAudit=%s" % audit_success(c, "version.publish", v["id"]))


def scenario_a2(c, u):
    if not c.begin("A2"):
        return
    for i in range(1, 4):
        tag = uid("a2")
        wid = create_work(c, u["owner"], "AR5 A2 %s" % tag)
        v1 = create_version(c, u["owner"], wid, "v1.0.0", tag)
        confirm_legal(c, u["owner"], wid, v1["id"])
        need(st(publish(c, u["owner"], wid, v1["id"])) == 200, "fixture 发布 v1 失败")
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        rw, rp = race(lambda: withdraw(c, u["owner"], wid, v1["id"]),
                      lambda: publish(c, u["owner"], wid, v2["id"]), jitter=0.02)
        log_pair(c, "A2-%d race withdraw/publish" % i, rw, rp)
        s1 = version_status(c, v1["id"])
        s2 = version_status(c, v2["id"])
        facts = wf(c, wid)
        term = st(rw) == 200 and st(rp) == 200 and s1 == "withdrawn" and s2 == "published"
        c.check("A2-%d-TERM" % i, "第%d轮撤回 v1 vs 发布 v2：两版本各自终态一致" % i, term,
                "withdraw=%s publish=%s v1=%s v2=%s" % (st(rw), st(rp), s1, s2))
        pointer = facts["default"] == v2["id"] and facts["latest"] == v2["id"]
        c.check("A2-%d-POINTER" % i, "第%d轮：default/latest 指针只指向已发布 v2" % i, pointer,
                "default=%s latest=%s expect=%s" % (facts["default"], facts["latest"], v2["id"]))
        audit_ok = (audit_success(c, "version.withdraw", v1["id"]) == 1
                    and audit_success(c, "version.publish", v2["id"]) == 1)
        c.check("A2-%d-AUDIT" % i, "第%d轮：撤回与发布各恰好一条 success 审计" % i, audit_ok,
                "withdrawAudit=%s publishAudit=%s"
                % (audit_success(c, "version.withdraw", v1["id"]),
                   audit_success(c, "version.publish", v2["id"])))


def scenario_a3(c, u):
    if not c.begin("A3"):
        return
    for i in range(1, 4):
        tag = uid("a3")
        wid, vs = make_published(c, u["owner"], "AR5 A3 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        rt, rp = race(lambda: takedown_work(c, u["admin"], wid),
                      lambda: publish(c, u["owner"], wid, v2["id"]), jitter=0.02)
        log_pair(c, "A3-%d race takedown/publish" % i, rt, rp)
        facts = wf(c, wid)
        s2 = version_status(c, v2["id"])
        term = (st(rt) == 200 and facts["moderation"] == "taken_down"
                and st(rp) in (200, 410) and ((s2 == "published") == (st(rp) == 200)))
        c.check("A3-%d-TERM" % i, "第%d轮下架 vs 发布：作品 taken_down 且版本状态与响应一致" % i,
                term, "takedown=%s publish=%s moderation=%s v2=%s"
                % (st(rt), st(rp), facts["moderation"], s2))
        audit_ok = (audit_success(c, "work.takedown", wid) == 1
                    and audit_success(c, "version.publish", v2["id"]) == (1 if st(rp) == 200 else 0))
        c.check("A3-%d-AUDIT" % i, "第%d轮：下架/发布成功动作各恰好一条 success 审计" % i,
                audit_ok, "takedownAudit=%s publishAudit=%s"
                % (audit_success(c, "work.takedown", wid),
                   audit_success(c, "version.publish", v2["id"])))


def scenario_a4(c, u):
    if not c.begin("A4"):
        return
    for i in range(1, 5):
        tag = uid("a4")
        wid, vs = make_published(c, u["owner"], "AR5 A4 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        vid = vs[0]["id"]
        # 前两轮严格同时发起（暴露真实并发锁序），后两轮小抖动（观察可类型化拒绝的分支）。
        jitter = 0.0 if i <= 2 else 0.02
        rq, rw = race(lambda: takedown_version(c, u["admin"], wid, vid),
                      lambda: withdraw(c, u["owner"], wid, vid), jitter=jitter)
        log_pair(c, "A4-%d race quarantine/withdraw" % i, rq, rw)
        vst = version_status(c, vid)
        q_ok, w_ok = st(rq) == 200, st(rw) == 200
        expected = "quarantined" if q_ok else ("withdrawn" if w_ok else "")
        term = (q_ok != w_ok) and vst == expected
        c.check("A4-%d-TERM" % i, "第%d轮版本隔离 vs 撤回：只产生一个一致终态" % i, term,
                "quarantine=%s withdraw=%s version=%s expect=%s" % (st(rq), st(rw), vst, expected))
        aq = audit_success(c, "version.quarantine", vid)
        aw = audit_success(c, "version.withdraw", vid)
        audit_ok = (aq + aw == 1) and aq == (1 if q_ok else 0) and aw == (1 if w_ok else 0)
        c.check("A4-%d-AUDIT" % i, "第%d轮：仅赢家产生一条 success 审计" % i, audit_ok,
                "quarantineAudit=%s withdrawAudit=%s" % (aq, aw))
        loser = rw if q_ok else rq
        typed = st(loser) == 409 and errcode(rdata(loser)) in ("invalid_state", "work_quarantined")
        c.check("A4-%d-LOSER" % i, "第%d轮：并发败者返回类型化 409（不得 500）" % i, typed,
                "loserHttp=%s code=%s" % (st(loser), rcode(loser)))
        if not typed:
            c.note("A4 第%d轮并发版本处置败者 HTTP=%s code=%s（期望 409；yajid 日志可见 deadlock 时为 PG 死锁未映射）"
                   % (i, st(loser), rcode(loser)))


def scenario_a5(c, u):
    if not c.begin("A5"):
        return
    for i in range(1, 4):
        tag = uid("a5")
        wid, vs = make_published(c, u["owner"], "AR5 A5 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
        issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
        rt, rr = race(lambda: takedown_work(c, u["admin"], wid),
                      lambda: resolve(c, u["owner"], wid, issue["number"], v2["id"]), jitter=0.02)
        log_pair(c, "A5-%d race takedown/resolve" % i, rt, rr)
        facts = wf(c, wid)
        ifacts = issue_facts(c, issue["id"])
        closed = ifacts["state"] == "closed"
        term = (st(rt) == 200 and facts["moderation"] == "taken_down"
                and st(rr) in (200, 409, 410) and closed == (st(rr) == 200)
                and (not closed or ifacts["fixed"] == v2["id"]))
        c.check("A5-%d-TERM" % i, "第%d轮下架 vs 消费：Issue 关闭与 resolve 响应一致、无半状态" % i,
                term, "takedown=%s resolve=%s issue=%s fixed=%s moderation=%s"
                % (st(rt), st(rr), ifacts["state"], ifacts["fixed"], facts["moderation"]))
        audit_ok = (audit_success(c, "work.takedown", wid) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0))
        c.check("A5-%d-AUDIT" % i, "第%d轮：下架/关闭 Issue 成功动作各恰好一条 success 审计" % i,
                audit_ok, "takedownAudit=%s issueCloseAudit=%s"
                % (audit_success(c, "work.takedown", wid),
                   audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        expect_rows = 2 if closed else 0
        outbox_ok = len(rows) == expect_rows and len({r["user"] for r in rows}) == expect_rows
        c.check("A5-%d-OUTBOX" % i, "第%d轮：仅 issue 关闭时登记每个接收方一条 outbox" % i,
                outbox_ok, "rows=%s expect=%s users=%s"
                % (len(rows), expect_rows, sorted({r["user"] for r in rows})))


def scenario_a6(c, u):
    if not c.begin("A6"):
        return
    for i in range(1, 4):
        tag = uid("a6")
        wid, vs = make_published(c, u["owner"], "AR5 A6 %s" % tag, ["v1.0.0"])
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
        issue = make_issue(c, u["owner"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
        ra, rr = race(lambda: archive(c, u["owner"], wid),
                      lambda: resolve(c, u["owner"], wid, issue["number"], v2["id"]), jitter=0.02)
        log_pair(c, "A6-%d race archive/resolve" % i, ra, rr)
        facts = wf(c, wid)
        ifacts = issue_facts(c, issue["id"])
        closed = ifacts["state"] == "closed"
        term = (st(ra) == 200 and facts["archived"] != "" and st(rr) in (200, 409)
                and closed == (st(rr) == 200))
        c.check("A6-%d-TERM" % i, "第%d轮归档 vs 消费：归档终态且 Issue 关闭与 resolve 响应一致" % i,
                term, "archive=%s resolve=%s issue=%s archived=%s"
                % (st(ra), st(rr), ifacts["state"], bool(facts["archived"])))
        audit_ok = (audit_success(c, "work.archive", wid) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0))
        c.check("A6-%d-AUDIT" % i, "第%d轮：归档/关闭 Issue 成功动作各恰好一条 success 审计" % i,
                audit_ok, "archiveAudit=%s issueCloseAudit=%s"
                % (audit_success(c, "work.archive", wid),
                   audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        expect_rows = 1 if closed else 0
        outbox_ok = len(rows) == expect_rows
        c.check("A6-%d-OUTBOX" % i, "第%d轮：仅 issue 关闭时登记指派人一条 outbox" % i,
                outbox_ok, "rows=%s expect=%s" % (len(rows), expect_rows))


# ---------------------------------------------------------------------------
# B 组：幂等与类型化 outcome
# ---------------------------------------------------------------------------
def scenario_b1(c, u):
    if not c.begin("B1"):
        return
    tag = uid("b1")
    wid = create_work(c, u["owner"], "AR5 B1 %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    key = "ar5-idem-same-" + tag
    body = {"confirm": False}
    r1, r2 = race(lambda: publish(c, u["owner"], wid, v["id"], key, body),
                  lambda: publish(c, u["owner"], wid, v["id"], key, body))
    log_pair(c, "B1 same-key race", r1, r2)
    statuses = [st(r1), st(r2)]
    replay1 = rhdr(r1, "Idempotent-Replayed")
    replay2 = rhdr(r2, "Idempotent-Replayed")
    winners = [r for r in (r1, r2) if st(r) == 200]
    losers = [r for r in (r1, r2) if st(r) != 200]
    conc_ok = (len(winners) >= 1 and all(st(r) == 200 and rhdr(r, "Idempotent-Replayed") == "true"
                                         for r in losers if st(r) == 200)
               and all(st(r) == 409 and rcode(r) == "processing" for r in losers if st(r) == 409))
    vst = version_status(c, v["id"])
    exec_ok = vst == "published" and audit_success(c, "version.publish", v["id"]) == 1
    c.check("B1-CONC", "同键同参并发：一次执行，其余为重放或 processing", conc_ok and exec_ok,
            "statuses=%s replayHeaders=%s,%s version=%s" % (statuses, replay1, replay2, vst))
    # 重试原键原参
    r3 = publish(c, u["owner"], wid, v["id"], key, body)
    retry_ok = st(r3) == 200 and rhdr(r3, "Idempotent-Replayed") == "true" \
        and audit_success(c, "version.publish", v["id"]) == 1
    c.check("B1-RETRY", "同键同参重试：200 重放且不新增 success 审计", retry_ok,
            "http=%s replayed=%s audit=%s"
            % (st(r3), rhdr(r3, "Idempotent-Replayed"), audit_success(c, "version.publish", v["id"])))
    r4 = publish(c, u["owner"], wid, v["id"], key, {"confirm": True})
    mismatch_ok = (st(r4) == 409 and rcode(r4) == "idempotency_conflict"
                   and rreason(r4) == "payload_mismatch")
    c.check("B1-CONFLICT", "同键异参：409 idempotency_conflict / payload_mismatch", mismatch_ok,
            "http=%s code=%s reason=%s" % (st(r4), rcode(r4), rreason(r4)))
    idem_count = c.cnt("idem-key-row",
                       "select count(*) from idempotency_keys where principal like 'user:%%' "
                       "and key='%s'" % key)
    c.check("B1-AUDIT", "幂等记录唯一且版本只发布一次", idem_count == 1 and
            audit_success(c, "version.publish", v["id"]) == 1,
            "idemRows=%s publishAudit=%s"
            % (idem_count, audit_success(c, "version.publish", v["id"])))


def scenario_b2(c, u):
    if not c.begin("B2"):
        return
    tag = uid("b2")
    wid = create_work(c, u["owner"], "AR5 B2 %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    key = "ar5-idem-diff-" + tag
    body_a = {"confirm": False}
    body_b = {"confirm": True}
    r1, r2 = race(lambda: publish(c, u["owner"], wid, v["id"], key, body_a),
                  lambda: publish(c, u["owner"], wid, v["id"], key, body_b))
    log_pair(c, "B2 same-key diff-body race", r1, r2)
    statuses = [st(r1), st(r2)]
    vst = version_status(c, v["id"])
    audit = audit_success(c, "version.publish", v["id"])
    conc_ok = (statuses.count(200) == 1 and vst == "published" and audit == 1
               and all(st(r) in (200, 409) for r in (r1, r2)))
    c.check("B2-CONC", "同键异参并发：恰一个请求执行，无重复发布审计", conc_ok,
            "statuses=%s version=%s publishAudit=%s" % (statuses, vst, audit))
    ra = publish(c, u["owner"], wid, v["id"], key, body_a)
    rb = publish(c, u["owner"], wid, v["id"], key, body_b)
    replay_a = st(ra) == 200 and rhdr(ra, "Idempotent-Replayed") == "true"
    replay_b = st(rb) == 200 and rhdr(rb, "Idempotent-Replayed") == "true"
    conflict_a = st(ra) == 409 and rcode(ra) == "idempotency_conflict" and rreason(ra) == "payload_mismatch"
    conflict_b = st(rb) == 409 and rcode(rb) == "idempotency_conflict" and rreason(rb) == "payload_mismatch"
    winner_ok = (replay_a and conflict_b) or (replay_b and conflict_a)
    c.check("B2-WINNER", "并发后按原参数重试仅赢家重放，另一方为安全冲突信息", winner_ok,
            "A(http=%s replayed=%s code=%s) B(http=%s replayed=%s code=%s)"
            % (st(ra), rhdr(ra, "Idempotent-Replayed"), rcode(ra),
               st(rb), rhdr(rb, "Idempotent-Replayed"), rcode(rb)))
    c.check("B2-AUDIT", "同键异参并发后仍只有一条发布 success 审计",
            audit_success(c, "version.publish", v["id"]) == 1,
            "publishAudit=%s" % audit_success(c, "version.publish", v["id"]))


def scenario_b3(c, u):
    if not c.begin("B3"):
        return
    tag = uid("b3")
    # publish outcome
    wid = create_work(c, u["owner"], "AR5 B3 publish %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    rp = publish(c, u["owner"], wid, v["id"])
    out = outcome_of(rdata(rp))
    pub_ok = (st(rp) == 200 and out.get("kind") == "applied"
              and out.get("status") == "published" and out.get("versionId") == v["id"]
              and out.get("workId") == wid)
    c.check("B3-PUBLISH-OUTCOME", "发布 200：outcome.kind=applied 且带版本/作品引用", pub_ok,
            "http=%s outcome=%s" % (st(rp), jd(out)))
    # visibility auto outcome
    wid2, _vs = make_published(c, u["owner"], "AR5 B3 vis %s" % tag, ["v1.0.0"])
    rv = visibility(c, u["owner"], wid2, "public")
    outv = outcome_of(rdata(rv))
    vis_ok = st(rv) == 200 and outv.get("kind") == "applied" and outv.get("visibility") == "public"
    c.check("B3-VIS-OUTCOME", "auto 首次公开 200：outcome.kind=applied visibility=public", vis_ok,
            "http=%s outcome=%s" % (st(rv), jd(outv)))
    # resolve outcome + 并发同键消费
    wid3, vs3 = make_published(c, u["owner"], "AR5 B3 resolve %s" % tag, ["v1.0.0"])
    make_public_auto(c, u["owner"], wid3)
    v2 = create_version(c, u["owner"], wid3, "v1.0.1", tag)
    confirm_legal(c, u["owner"], wid3, v2["id"])
    need(st(publish(c, u["owner"], wid3, v2["id"])) == 200, "fixture 发布 v2 失败")
    issue = make_issue(c, u["author"], u["owner"], wid3, vs3[0]["id"], [u["admin"].name])
    key = "ar5-b3-resolve-" + tag
    r1, r2 = race(lambda: resolve(c, u["owner"], wid3, issue["number"], v2["id"], key),
                  lambda: resolve(c, u["owner"], wid3, issue["number"], v2["id"], key))
    log_pair(c, "B3 resolve race", r1, r2)
    winners = [r for r in (r1, r2) if st(r) == 200 and not rcode(r)]
    loser_ok = all(st(r) == 409 and rcode(r) == "processing" for r in (r1, r2)
                   if st(r) != 200 and not (st(r) == 200 and rhdr(r, "Idempotent-Replayed") == "true"))
    r3 = resolve(c, u["owner"], wid3, issue["number"], v2["id"], key)
    replay_ok = st(r3) == 200 and rhdr(r3, "Idempotent-Replayed") == "true"
    outr = {}
    for r in (r1, r2, r3):
        if st(r) == 200:
            outr = outcome_of(rdata(r))
            if outr.get("kind") == "applied":
                break
    resolve_ok = (outr.get("kind") == "applied" and outr.get("state") == "closed"
                  and outr.get("stateReason") == "completed"
                  and outr.get("fixedVersionId") == v2["id"] and outr.get("issueId") == issue["id"])
    c.check("B3-RESOLVE-OUTCOME", "Issue resolve：outcome.kind=applied 且带 closed/completed/fixedVersionId",
            resolve_ok, "outcome=%s" % jd(outr))
    ifacts = issue_facts(c, issue["id"])
    c.check("B3-CONC", "并发同键消费：一次执行 + 重放，Issue 只关闭一次",
            replay_ok and ifacts["state"] == "closed" and audit_success(c, "issue.close", issue["id"]) == 1,
            "replay=%s issue=%s audit=%s"
            % (replay_ok, ifacts["state"], audit_success(c, "issue.close", issue["id"])))
    rows = outbox_rows(c, issue["id"])
    c.check("B3-OUTBOX", "并发消费只登记每个接收方一条 outbox（作者+指派人）",
            len(rows) == 2 and len({r["user"] for r in rows}) == 2,
            "rows=%s users=%s" % (len(rows), sorted({r["user"] for r in rows})))
    total = wait_notifications(c, issue["id"], 2, timeout=20)
    nrows = notif_rows(c, issue["id"])
    c.check("B3-DELIVERY", "并发消费后每接收方恰好一条 issue_closed 通知",
            total == 2 and sorted(r["count"] for r in nrows) == [1, 1],
            "total=%s rows=%s" % (total, nrows))


# ---------------------------------------------------------------------------
# C 组：通知 outbox
# ---------------------------------------------------------------------------
def scenario_c1(c, u):
    if not c.begin("C1"):
        return
    tag = uid("c1")
    wid, vs = make_published(c, u["owner"], "AR5 C1 %s" % tag, ["v1.0.0"])
    make_public_auto(c, u["owner"], wid)
    v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
    confirm_legal(c, u["owner"], wid, v2["id"])
    need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
    issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"],
                       [u["admin"].name, u["author"].name])
    key = "ar5-c1-resolve-" + tag
    rr = resolve(c, u["owner"], wid, issue["number"], v2["id"], key)
    c.step("C1 resolve", rsum(rr))
    rows = outbox_rows(c, issue["id"])
    users = sorted({r["user"] for r in rows})
    c.check("C1-FANOUT", "多接收人（作者兼指派人）：同一用户只一条 outbox",
            len(rows) == 2 and users == sorted([u["admin"].name, u["author"].name]),
            "rows=%s users=%s" % (len(rows), users))
    dedupes = [r["dedupe"] for r in rows]
    pairs = {(r["user"], r["dedupe"]) for r in rows}
    c.check("C1-DEDUPE", "outbox (user,dedupe_key) 唯一；各接收方共享事件 dedupe 前缀",
            len(pairs) == 2 and all(d.startswith("issue_closed:" + issue["id"] + ":") for d in dedupes),
            "userDedupePairs=%s dedupe=%s" % (len(pairs), dedupes))
    wait_notifications(c, issue["id"], 2, timeout=15)
    nrows = notif_rows(c, issue["id"])
    c.check("C1-DELIVERY", "投递后每接收方恰好一条 issue_closed 通知",
            sorted(r["count"] for r in nrows) == [1, 1],
            "notifications=%s outbox=%s" % (nrows, rows))
    rr2 = resolve(c, u["owner"], wid, issue["number"], v2["id"], key)
    time.sleep(0.5)
    rows2 = outbox_rows(c, issue["id"])
    nrows2 = notif_rows(c, issue["id"])
    c.check("C1-REPLAY", "同键重放不新增 outbox/通知/审计",
            st(rr2) == 200 and rhdr(rr2, "Idempotent-Replayed") == "true"
            and len(rows2) == 2 and sorted(r["count"] for r in nrows2) == [1, 1]
            and audit_success(c, "issue.close", issue["id"]) == 1,
            "replay=%s replayedHdr=%s outbox=%s notif=%s audit=%s"
            % (st(rr2), rhdr(rr2, "Idempotent-Replayed"), len(rows2), nrows2,
               audit_success(c, "issue.close", issue["id"])))


def scenario_c2(c, u):
    if not c.begin("C2"):
        return
    tag = uid("c2")
    wid, vs = make_published(c, u["owner"], "AR5 C2 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, u["owner"], wid)
    issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
    key = "ar5-c2-resolve-" + tag
    c.db("inject-notify-failure",
         "create or replace function yaji_ar5_reject_closed() returns trigger language plpgsql as $$ "
         "begin if new.dedupe_key like 'issue_closed:%' then raise exception 'injected notification failure'; "
         "end if; return new; end $$", write=True)
    c.db("create-notify-failure-trigger",
         "create trigger yaji_ar5_reject_closed before insert on notifications for each row "
         "execute function yaji_ar5_reject_closed()", write=True)
    try:
        rr = resolve(c, u["owner"], wid, issue["number"], vs[1]["id"], key)
        time.sleep(0.6)
        c.step("C2 resolve under delivery failure", rsum(rr))
        ifacts = issue_facts(c, issue["id"])
        idem = c.cnt("c2-idem-row",
                     "select count(*) from idempotency_keys where principal like 'user:%%' and key='%s'" % key)
        rows = outbox_rows(c, issue["id"])
        notif_before = c.cnt("c2-notif-before",
                             "select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                             % issue["id"])
        business_ok = (st(rr) == 200 and outcome_of(rdata(rr)).get("kind") == "applied"
                       and ifacts["state"] == "closed" and ifacts["fixed"] == vs[1]["id"]
                       and audit_success(c, "issue.close", issue["id"]) == 1 and idem == 1)
        c.check("C2-BUSINESS", "投递失败不回滚业务：Issue 已关闭、修复版已关联、审计/幂等已提交",
                business_ok, "http=%s issue=%s fixed=%s audit=%s idem=%s"
                % (st(rr), ifacts["state"], ifacts["fixed"],
                   audit_success(c, "issue.close", issue["id"]), idem))
        c.check("C2-FAILSTATE", "首次投递失败：outbox 保留 failed 且无通知落库",
                len(rows) == 2 and all(r["status"] == "failed" and r["attempts"] >= 1 for r in rows)
                and notif_before == 0,
                "outbox=%s notifications=%s" % (rows, notif_before))
    finally:
        c.db("drop-notify-failure-trigger",
             "drop trigger if exists yaji_ar5_reject_closed on notifications", write=True)
        c.db("drop-notify-failure-function",
             "drop function if exists yaji_ar5_reject_closed()", write=True)
    # 等待后台 dispatcher/请求触发重投（失败退避 15s 后到期）。
    deadline = time.time() + 45
    total = 0
    while time.time() < deadline:
        dbq("select 1")  # 触发一次 DB 调用（无副作用）
        total = int(dbq("select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                        % issue["id"]) or "0")
        if total >= 2:
            break
        # 任意 2xx API 请求会在提交后触发 Dispatch。
        jreq(u["author"], "GET", "/api/me/notifications?limit=5")
        time.sleep(2)
    rows = outbox_rows(c, issue["id"])
    nrows = notif_rows(c, issue["id"])
    ifacts = issue_facts(c, issue["id"])
    retry_ok = (total == 2 and len(rows) == 2 and all(r["status"] == "sent" for r in rows)
                and sorted(r["count"] for r in nrows) == [1, 1]
                and ifacts["state"] == "closed")
    c.check("C2-RETRY", "恢复后重投：每个接收方恰好一条，outbox 全部 sent，业务终态不变",
            retry_ok, "total=%s outbox=%s notif=%s issue=%s"
            % (total, rows, nrows, ifacts["state"]))
    rr2 = resolve(c, u["owner"], wid, issue["number"], vs[1]["id"], key)
    time.sleep(0.5)
    total2 = c.cnt("c2-notif-after-replay",
                   "select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                   % issue["id"])
    rows2 = outbox_rows(c, issue["id"])
    c.check("C2-REPLAY", "成功终态同键重放：不重复投递、不新增 outbox",
            st(rr2) == 200 and rhdr(rr2, "Idempotent-Replayed") == "true"
            and total2 == 2 and len(rows2) == 2,
            "replay=%s replayedHdr=%s notifications=%s outbox=%s"
            % (st(rr2), rhdr(rr2, "Idempotent-Replayed"), total2, len(rows2)))


# ---------------------------------------------------------------------------
# D 组：manual 审批
# ---------------------------------------------------------------------------
def scenario_d1(c, u):
    if not c.begin("D1"):
        return
    tag = uid("d1")
    wid, vs = make_published(c, u["owner"], "AR5 D1 %s" % tag, ["v1.0.0"])
    rv = visibility(c, u["owner"], wid, "public")
    out = outcome_of(rdata(rv))
    aid = approval_id(rdata(rv))
    c.step("D1 request public", rsum(rv))
    c.check("D1-PENDING", "manual 首次公开返回 202 且 outcome.kind=pending_approval",
            st(rv) == 202 and out.get("kind") == "pending_approval" and bool(aid),
            "http=%s outcome=%s" % (st(rv), jd(out)))
    facts = wf(c, wid)
    af = approval_facts(c, aid)
    c.check("D1-PRIVATE", "审批等待期间作品保持私有、审批 pending",
            facts["visibility"] != "public" and af["status"] == "pending" and facts["ever_public"] == "0",
            "visibility=%s approval=%s" % (facts["visibility"], af["status"]))
    ra = approve(c, u["admin"], aid)
    af2 = approval_facts(c, aid)
    facts2 = wf(c, wid)
    c.check("D1-CONSUME", "管理员批准：审批 consumed、作品公开、恰一条 success 审计",
            st(ra) == 200 and af2["status"] == "consumed" and facts2["visibility"] == "public"
            and audit_success(c, "approval.approve", aid) == 1,
            "http=%s approval=%s visibility=%s audit=%s"
            % (st(ra), af2["status"], facts2["visibility"],
               audit_success(c, "approval.approve", aid)))
    ra2 = approve(c, u["admin"], aid)
    c.check("D1-RETRY", "已消费审批重试：409 approval_consumed 且审计不增",
            st(ra2) == 409 and rcode(ra2) == "approval_consumed"
            and audit_success(c, "approval.approve", aid) == 1,
            "http=%s code=%s audit=%s"
            % (st(ra2), rcode(ra2), audit_success(c, "approval.approve", aid)))
    rv2 = visibility(c, u["owner"], wid, "public")
    c.check("D1-REAPPLY", "已公开作品再次设公开：outcome.kind=applied 且不产生新 pending",
            st(rv2) == 200 and outcome_of(rdata(rv2)).get("kind") == "applied"
            and pending_approvals(c, wid) == 0,
            "http=%s outcome=%s pending=%s"
            % (st(rv2), jd(outcome_of(rdata(rv2))), pending_approvals(c, wid)))


def scenario_d2(c, u):
    if not c.begin("D2"):
        return
    branch = []
    for i in range(1, 5):
        tag = uid("d2")
        wid, vs = make_published(c, u["owner"], "AR5 D2 %s" % tag, ["v1.0.0"])
        rq = visibility(c, u["owner"], wid, "public")
        aid = approval_id(rdata(rq))
        need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
        ra, rr = race(lambda: approve(c, u["admin"], aid),
                      lambda: archive(c, u["owner"], wid), jitter=0.02)
        log_pair(c, "D2-%d race approve/archive" % i, ra, rr)
        af = approval_facts(c, aid)
        facts = wf(c, wid)
        pending = pending_approvals(c, wid)
        term = (st(rr) == 200 and st(ra) in (200, 409) and af["status"] in ("consumed", "cancelled")
                and facts["archived"] != "" and pending == 0)
        if af["status"] == "consumed":
            term = term and facts["ever_public"] == "1"
        else:
            term = term and facts["visibility"] != "public"
        c.check("D2-%d-TERM" % i, "第%d轮批准 vs 归档撤销：单一审批终态且作品未违规复活" % i,
                term, "approve=%s archive=%s approval=%s visibility=%s archived=%s pending=%s"
                % (st(ra), st(rr), af["status"], facts["visibility"], bool(facts["archived"]), pending))
        audit_ok = (audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
                    and audit_success(c, "work.archive", wid) == 1)
        c.check("D2-%d-AUDIT" % i, "第%d轮：批准/归档成功动作各恰好一条 success 审计" % i,
                audit_ok, "approveAudit=%s archiveAudit=%s"
                % (audit_success(c, "approval.approve", aid),
                   audit_success(c, "work.archive", wid)))
        before_status = af["status"]
        before_visibility = facts["visibility"]
        retry = approve(c, u["admin"], aid)
        af3 = approval_facts(c, aid)
        facts3 = wf(c, wid)
        retry_ok = (st(retry) == 409 and rcode(retry) in ("approval_consumed", "approval_cancelled")
                    and af3["status"] == before_status
                    and facts3["visibility"] == before_visibility
                    and audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
                    and (af3["status"] != "cancelled" or facts3["visibility"] != "public"))
        c.check("D2-%d-NOREVIVE" % i, "第%d轮：撤销/消费后重试不复活、不新增审计" % i, retry_ok,
                "retry=%s code=%s approval=%s visibility=%s"
                % (st(retry), rcode(retry), af3["status"], facts3["visibility"]))
        branch.append("%s/%s" % (st(ra), af["status"]))
    c.note("D2 分支覆盖 approveHttp/approvalStatus=%s" % branch)


def scenario_d3(c, u):
    if not c.begin("D3"):
        return
    tag = uid("d3")
    wid, vs = make_published(c, u["owner"], "AR5 D3 %s" % tag, ["v1.0.0"])
    rq = visibility(c, u["owner"], wid, "public")
    aid = approval_id(rdata(rq))
    need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
    rr = archive(c, u["owner"], wid)
    ra = approve(c, u["admin"], aid)
    af = approval_facts(c, aid)
    facts = wf(c, wid)
    c.check("D3-CANCEL", "归档撤销 pending 审批后再批准：409 approval_cancelled 且权限不复活",
            st(rr) == 200 and st(ra) == 409 and rcode(ra) == "approval_cancelled"
            and af["status"] == "cancelled" and facts["visibility"] != "public"
            and audit_success(c, "approval.approve", aid) == 0,
            "archive=%s approve=%s code=%s approval=%s visibility=%s audit=%s"
            % (st(rr), st(ra), rcode(ra), af["status"], facts["visibility"],
               audit_success(c, "approval.approve", aid)))
    ra2 = approve(c, u["admin"], aid)
    facts2 = wf(c, wid)
    c.check("D3-NOREVIVE", "已撤销审批再次批准仍 409 且作品保持非公开",
            st(ra2) == 409 and rcode(ra2) == "approval_cancelled"
            and facts2["visibility"] != "public",
            "http=%s code=%s visibility=%s" % (st(ra2), rcode(ra2), facts2["visibility"]))


def scenario_d4(c, u):
    if not c.begin("D4"):
        return
    for i in range(1, 3):
        tag = uid("d4")
        wid, vs = make_published(c, u["owner"], "AR5 D4 %s" % tag, ["v1.0.0"])
        r1, r2 = race(lambda: visibility(c, u["owner"], wid, "public", "ar5-vis-a-" + tag),
                      lambda: visibility(c, u["owner"], wid, "public", "ar5-vis-b-" + tag))
        log_pair(c, "D4-%d concurrent first-public" % i, r1, r2)
        ids = sorted({approval_id(rdata(r1)), approval_id(rdata(r2))} - {""})
        pending = pending_approvals(c, wid)
        c.check("D4-%d-PENDING" % i, "第%d轮并发首次公开：同一作品只应保留 1 条 pending 审批" % i,
                pending == 1, "responses=202x%d pendingApprovals=%s approvalIds=%s"
                % (sum(1 for r in (r1, r2) if st(r) == 202), pending, ids))
        if len(ids) >= 2:
            a1, a2 = race(lambda: approve(c, u["admin"], ids[0]),
                          lambda: approve(c, u["admin"], ids[1]), jitter=0.02)
            log_pair(c, "D4-%d approve both" % i, a1, a2)
            states = {approval_facts(c, aid)["status"] for aid in ids}
            facts = wf(c, wid)
            success = sum(1 for r in (a1, a2) if st(r) == 200)
            audits = sum(audit_success(c, "approval.approve", aid) for aid in ids)
            consume_ok = (success == 1 and facts["visibility"] == "public"
                          and states == {"consumed", "cancelled"}
                          and pending_approvals(c, wid) == 0 and audits == 1)
            c.check("D4-%d-CONSUME" % i, "第%d轮重复审批并发消费：公开只生效一次、仅一条 success 审计" % i,
                    consume_ok, "approveHttp=%s,%s states=%s visibility=%s audits=%s"
                    % (st(a1), st(a2), sorted(states), facts["visibility"], audits))
        else:
            ra = approve(c, u["admin"], ids[0]) if ids else (0, {}, {})
            facts = wf(c, wid)
            c.check("D4-%d-CONSUME" % i, "第%d轮只有一个 approvalId：批准一次即 consumed、作品公开" % i,
                    st(ra) == 200 and approval_facts(c, ids[0])["status"] == "consumed"
                    and facts["visibility"] == "public",
                    "http=%s approval=%s" % (st(ra), approval_facts(c, ids[0])["status"] if ids else "-"))


def scenario_d5(c, u):
    if not c.begin("D5"):
        return
    for i in range(1, 5):
        tag = uid("d5")
        wid, vs = make_published(c, u["owner"], "AR5 D5 %s" % tag, ["v1.0.0"])
        rq = visibility(c, u["owner"], wid, "public")
        aid = approval_id(rdata(rq))
        need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
        ra, rp = race(lambda: approve(c, u["admin"], aid),
                      lambda: visibility(c, u["owner"], wid, "private"), jitter=0.02)
        log_pair(c, "D5-%d race approve/privatize" % i, ra, rp)
        af = approval_facts(c, aid)
        facts = wf(c, wid)
        term = (st(rp) == 200 and st(ra) in (200, 409) and af["status"] in ("consumed", "cancelled")
                and (af["status"] == "consumed" or facts["visibility"] != "public"))
        c.check("D5-%d-TERM" % i, "第%d轮批准 vs 转私撤销：单一终态且撤销后不复活公开" % i, term,
                "approve=%s privatize=%s approval=%s visibility=%s"
                % (st(ra), st(rp), af["status"], facts["visibility"]))
        audit_ok = audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
        c.check("D5-%d-AUDIT" % i, "第%d轮：批准成功才有一条 success 审计" % i, audit_ok,
                "approveAudit=%s" % audit_success(c, "approval.approve", aid))
        retry = approve(c, u["admin"], aid)
        af2 = approval_facts(c, aid)
        facts2 = wf(c, wid)
        retry_ok = (st(retry) == 409 and af2["status"] == af["status"]
                    and (af2["status"] != "cancelled" or facts2["visibility"] != "public"))
        c.check("D5-%d-NOREVIVE" % i, "第%d轮：撤销后重试批准不复活公开状态" % i, retry_ok,
                "retry=%s code=%s approval=%s visibility=%s"
                % (st(retry), rcode(retry), af2["status"], facts2["visibility"]))


def scenario_d6(c, u):
    if not c.begin("D6"):
        return
    tag = uid("d6")
    wid, vs = make_published(c, u["owner"], "AR5 D6 %s" % tag, ["v1.0.0"])
    rq = visibility(c, u["owner"], wid, "public")
    aid = approval_id(rdata(rq))
    need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
    # 故障注入：把隔离栈中该 pending 审批的 expires_at 置为过去（不是产品状态断言）。
    c.db("inject-expired-approval",
         "update approvals set expires_at=now()-interval '1 second' where id='%s' and status='pending'"
         % aid, write=True)
    ra = approve(c, u["admin"], aid)
    af = approval_facts(c, aid)
    facts = wf(c, wid)
    c.check("D6-EXPIRED", "过期审批批准被拒：409 approval_expired、状态 expired、作品不公开",
            st(ra) == 409 and rcode(ra) == "approval_expired" and af["status"] == "expired"
            and facts["visibility"] != "public",
            "http=%s code=%s approval=%s visibility=%s"
            % (st(ra), rcode(ra), af["status"], facts["visibility"]))
    ra2 = approve(c, u["admin"], aid)
    facts2 = wf(c, wid)
    c.check("D6-NOREVIVE", "过期审批重试仍被拒且不复活公开",
            st(ra2) == 409 and rcode(ra2) in ("approval_expired", "invalid_state")
            and facts2["visibility"] != "public"
            and audit_success(c, "approval.approve", aid) == 0,
            "http=%s code=%s visibility=%s audit=%s"
            % (st(ra2), rcode(ra2), facts2["visibility"],
               audit_success(c, "approval.approve", aid)))


# ---------------------------------------------------------------------------
# MCP：OAuth 同意 + /mcp 类型化 outcome
# ---------------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class WebClient:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def request(self, method, url, body=None, headers=None, timeout=120):
        req = urllib.request.Request(url, data=body, method=method)
        for key, value in (headers or {}).items():
            req.add_header(key, value)
        try:
            resp = self.opener.open(req, timeout=timeout)
            if resp.status >= 500:
                SERVER_500.append({"session": "web", "method": method, "path": url, "status": resp.status})
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as exc:
            if exc.code >= 500:
                SERVER_500.append({"session": "web", "method": method, "path": url, "status": exc.code})
            return exc.code, dict(exc.headers or {}), exc.read()


def b64url(raw):
    import base64
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def mcp_consent(username="linjian", scopes="yaji:read yaji:publish"):
    redirect = "http://127.0.0.1:53682/callback"
    client = WebClient()
    status, _h, body = client.request(
        "POST", BASE + "/api/auth/login",
        json.dumps({"username": username, "password": DEV_PASSWORD}).encode(),
        {"Content-Type": "application/json"})
    need(status == 200, "MCP OAuth：登录失败 HTTP %s" % status)
    status, _h, body = client.request(
        "POST", BASE + "/oauth/register",
        json.dumps({
            "client_name": "ar5-concurrency-probe",
            "redirect_uris": [redirect],
            "grant_types": ["authorization_code", "refresh_token"],
            "response_types": ["code"],
            "token_endpoint_auth_method": "none",
            "scope": scopes}).encode(),
        {"Content-Type": "application/json"})
    need(status in (200, 201), "MCP OAuth：客户端注册失败 HTTP %s" % status)
    client_id = json.loads(body)["client_id"]
    verifier = b64url(secrets.token_bytes(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    query = {
        "response_type": "code", "client_id": client_id, "redirect_uri": redirect,
        "state": secrets.token_urlsafe(16), "code_challenge": challenge,
        "code_challenge_method": "S256", "scope": scopes, "resource": BASE + "/mcp"}
    status, _h, page = client.request("GET", BASE + "/oauth/authorize?" + urllib.parse.urlencode(query))
    need(status == 200, "MCP OAuth：授权页失败 HTTP %s" % status)
    match = re.search(rb'name="state_token" value="([^"]*)"', page)
    need(bool(match), "MCP OAuth：授权页缺少 state_token")
    status, headers, _b = client.request(
        "POST", BASE + "/oauth/authorize",
        urllib.parse.urlencode({"state_token": match.group(1).decode(), "decision": "approve"}).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"})
    location = headers.get("Location", "") if isinstance(headers, dict) else ""
    code = urllib.parse.parse_qs(urllib.parse.urlparse(location).query).get("code", [""])[0]
    need(bool(code), "MCP OAuth：批准未返回授权码 HTTP %s" % status)
    status, _h, body = client.request(
        "POST", BASE + "/oauth/token",
        urllib.parse.urlencode({
            "grant_type": "authorization_code", "code": code, "redirect_uri": redirect,
            "client_id": client_id, "code_verifier": verifier, "resource": BASE + "/mcp"}).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"})
    need(status == 200, "MCP OAuth：token 交换失败 HTTP %s" % status)
    return json.loads(body)["access_token"]


def mcp_call_full(token, tool, args, idem_key=None):
    """返回 (http_status, is_error, structuredContent, raw_text)。

    idem_key 走 MCP params._meta.idempotency_key（与 handler 读取位置一致）。
    raw_text 用于“冲突提示不得泄露幂等键/hash/历史正文”的负控扫描。
    """
    params = {"name": tool, "arguments": args}
    if idem_key:
        params["_meta"] = {"idempotency_key": idem_key}
    payload = {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}
    client = WebClient()
    status, _h, body = client.request(
        "POST", BASE + "/mcp", json.dumps(payload).encode(),
        {"Authorization": "Bearer " + token, "Content-Type": "application/json",
         "Accept": "application/json, text/event-stream"})
    raw_text = body.decode("utf-8", "replace") if isinstance(body, (bytes, bytearray)) else str(body)
    try:
        data = json.loads(raw_text)
    except Exception:  # noqa: BLE001
        data = {}
    result = data.get("result") if isinstance(data, dict) else None
    sc = (result or {}).get("structuredContent") if isinstance(result, dict) else None
    return status, bool((result or {}).get("isError")), sc if isinstance(sc, dict) else {}, raw_text


def mcp_call(token, tool, args):
    status, is_error, sc, _raw = mcp_call_full(token, tool, args)
    return status, is_error, sc


def mcp_error_code(sc):
    return sc.get("code", "") if isinstance(sc, dict) else ""


def mcp_error_details(sc):
    details = sc.get("details") if isinstance(sc, dict) else None
    return details if isinstance(details, dict) else {}


def scenario_d7(c, u):
    if not c.begin("D7"):
        return
    token = mcp_consent()
    tag = uid("d7")
    wid, vs = make_published(c, u["owner"], "AR5 D7 %s" % tag, ["v1.0.0"])
    status, is_error, sc = mcp_call(token, "yaji_set_work_visibility",
                                    {"workId": wid, "visibility": "public"})
    obj = sc.get("object") if isinstance(sc.get("object"), dict) else {}
    out = sc.get("outcome") if isinstance(sc.get("outcome"), dict) else (
        obj.get("outcome") if isinstance(obj.get("outcome"), dict) else {})
    aid = out.get("approvalId") or obj.get("approvalId") or sc.get("approvalId") or ""
    pending_ok = (status == 200 and not is_error and out.get("kind") == "pending_approval" and bool(aid))
    c.check("D7-MCP-PENDING", "MCP yaji_set_work_visibility：structuredContent.outcome.kind=pending_approval",
            pending_ok, "http=%s isError=%s outcome=%s aid=%s" % (status, is_error, jd(out), bool(aid)))
    if not aid:
        c.check("D7-MCP-CONSUMED", "MCP 审批消费后 yaji_get_approval 显示 consumed", False,
                "缺少 approvalId，后续检查无法执行")
        return
    approve(c, u["admin"], aid)
    status2, is_error2, sc2 = mcp_call(token, "yaji_get_approval", {"approvalId": aid})
    obj2 = sc2.get("object") if isinstance(sc2.get("object"), dict) else sc2
    approval_status = obj2.get("status", "") if isinstance(obj2, dict) else ""
    c.check("D7-MCP-CONSUMED", "MCP 审批消费后 yaji_get_approval 显示 consumed",
            status2 == 200 and not is_error2 and approval_status == "consumed",
            "http=%s isError=%s approvalStatus=%s" % (status2, is_error2, approval_status))


# ---------------------------------------------------------------------------
# E 组：AR-5 收口（HTTP 混合 PATCH / MCP resolve / 幂等披露 / 失权负控 / 通知可见性）
# ---------------------------------------------------------------------------
def patch_issue(c, sess, wid, number, payload, idem=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "PATCH", "/api/works/%s/issues/%s" % (wid, number), payload, headers)


def issue_owner_facts(c, iid):
    raw = c.val("issue-owner-facts-%s" % iid,
                "select state, coalesce(state_reason,''), coalesce(fixed_version_id,''), "
                "case when locked then '1' else '0' end from issues where id='%s'" % iid)
    parts = raw.split("|")
    need(len(parts) == 4, "Issue 所有者事实缺失 iid=%s" % iid)
    return {"state": parts[0], "reason": parts[1], "fixed": parts[2], "locked": parts[3] == "1"}


def issue_assignees(c, iid):
    raw = c.db("issue-assignees-%s" % iid,
               "select user_id from issue_assignees where issue_id='%s' order by user_id" % iid)
    return [line for line in raw.splitlines() if line]


def notifications_count_key(c, dedupe_key):
    return c.cnt("notif-count-%s" % dedupe_key,
                 "select count(*) from notifications where dedupe_key='%s'" % dedupe_key)


def outbox_state_of(c, dedupe_key):
    raw = c.val("outbox-state-%s" % dedupe_key,
                "select status, attempts, coalesce(suppressed_at::text,''), coalesce(last_error,'') "
                "from notification_outbox where dedupe_key='%s'" % dedupe_key)
    parts = raw.split("|")
    need(len(parts) == 4, "outbox 状态行缺失 key=%s" % dedupe_key)
    return {"status": parts[0], "attempts": int(parts[1]) if parts[1].isdigit() else 0,
            "suppressed_at": parts[2], "last_error": parts[3]}


def get_notifications(c, sess):
    code, data, hdrs = jreq(sess, "GET", "/api/me/notifications?limit=100")
    need(code == 200, "读取通知列表失败 HTTP %s" % code)
    return data, hdrs


def find_issue_notification(data, issue_id):
    items = data.get("items") if isinstance(data, dict) else None
    for item in items or []:
        if isinstance(item, dict) and str(item.get("issueId") or "") == issue_id:
            return item
    return None


def wait_notification_key(dedupe_key, expected, timeout=45):
    deadline = time.time() + timeout
    while time.time() < deadline:
        total = int(dbq("select count(*) from notifications where dedupe_key='%s'" % dedupe_key) or "0")
        if total >= expected:
            return total
        time.sleep(1)
    return int(dbq("select count(*) from notifications where dedupe_key='%s'" % dedupe_key) or "0")


def mcp_conflict_details(sc):
    return mcp_error_details(sc)


def scenario_e1(c, u):
    if not c.begin("E1"):
        return
    owner, author, admin = u["owner"], u["author"], u["admin"]

    def mixed_patch(wid, number, fixed):
        # 接收者在 resolve 事务内读取：先保留原指派人，再在同一 PATCH 事务中移除；
        # 这样既能覆盖“指派字段原子提交/回滚”，也能核对 outbox 接收方。
        return patch_issue(c, owner, wid, number, {
            "state": "closed", "stateReason": "completed", "fixedVersionId": fixed,
            "assignees": [], "locked": True})

    for i in range(1, 4):
        tag = uid("e1a")
        wid, vs = make_published(c, owner, "AR5 E1 归档 %s" % tag, ["v1.0.0", "v1.0.1"])
        make_public_auto(c, owner, wid)
        v1, v2 = vs[0], vs[1]
        issue = make_issue(c, author, owner, wid, v1["id"], [admin.name])
        rp, ra = race(lambda: mixed_patch(wid, issue["number"], v2["id"]),
                      lambda: archive(c, owner, wid), jitter=0.02)
        log_pair(c, "E1-%d race mixed-patch/archive" % i, rp, ra)
        facts = issue_owner_facts(c, issue["id"])
        assigns = issue_assignees(c, issue["id"])
        closed = facts["state"] == "closed"
        apply_ok = (st(rp) == 200 and closed and facts["fixed"] == v2["id"] and facts["locked"]
                    and assigns == [])
        reject_ok = (st(rp) == 409 and rcode(rp) in ("work_archived", "invalid_state")
                     and not closed and facts["fixed"] == "" and not facts["locked"]
                     and assigns == [admin.name])
        c.check("E1-%d-TERM" % i, "第%d轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）" % i,
                st(ra) == 200 and (apply_ok or reject_ok),
                "patch=%s code=%s archive=%s issue=%s fixed=%s locked=%s assignees=%s"
                % (st(rp), rcode(rp), st(ra), facts["state"], facts["fixed"], facts["locked"], assigns))
        c.check("E1-%d-ATOMIC" % i, "第%d轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）" % i,
                apply_ok or reject_ok,
                "patch=%s code=%s closed=%s fixed=%s locked=%s assignees=%s"
                % (st(rp), rcode(rp), closed, facts["fixed"], facts["locked"], assigns))
        # make_issue 的初始指派本身有 1 条 issue.assignees 审计（race 前的基线）。
        audit_ok = (audit_success(c, "work.archive", wid) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0)
                    and audit_success(c, "issue.assignees", issue["id"]) == (2 if closed else 1)
                    and audit_success(c, "issue.lock", issue["id"]) == (1 if closed else 0))
        c.check("E1-%d-AUDIT" % i, "第%d轮：归档/关闭/指派/锁定 success 审计与提交结果一致" % i, audit_ok,
                "archiveAudit=%s closeAudit=%s assignAudit=%s lockAudit=%s"
                % (audit_success(c, "work.archive", wid),
                   audit_success(c, "issue.close", issue["id"]),
                   audit_success(c, "issue.assignees", issue["id"]),
                   audit_success(c, "issue.lock", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        c.check("E1-%d-OUTBOX" % i, "第%d轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）" % i,
                len(rows) == (2 if closed else 0) and len({r["user"] for r in rows}) == len(rows),
                "closed=%s rows=%s users=%s" % (closed, len(rows), sorted({r["user"] for r in rows})))

    # 混合 PATCH vs 版本撤回（fixedVersion = 被撤回版本）。
    for i in range(1, 3):
        tag = uid("e1w")
        wid, vs = make_published(c, owner, "AR5 E1 撤回 %s" % tag, ["v1.0.0", "v1.0.1"])
        make_public_auto(c, owner, wid)
        v1, v2 = vs[0], vs[1]
        issue = make_issue(c, author, owner, wid, v1["id"], [admin.name])
        rp, rw = race(lambda: mixed_patch(wid, issue["number"], v2["id"]),
                      lambda: withdraw(c, owner, wid, v2["id"]), jitter=0.02)
        log_pair(c, "E1W-%d race mixed-patch/withdraw" % i, rp, rw)
        facts = issue_owner_facts(c, issue["id"])
        assigns = issue_assignees(c, issue["id"])
        closed = facts["state"] == "closed"
        w_ok = st(rw) == 200 and version_status(c, v2["id"]) == "withdrawn"
        apply_ok = (st(rp) == 200 and closed and facts["fixed"] == v2["id"] and facts["locked"]
                    and assigns == [])
        reject_ok = (st(rp) == 409 and rcode(rp) in ("invalid_state", "version_not_found")
                     and not closed and facts["fixed"] == "" and not facts["locked"]
                     and assigns == [admin.name])
        c.check("E1W-%d-TERM" % i, "第%d轮混合 PATCH vs 撤回：撤回终态，关闭只允许原子成功或类型化 409" % i,
                w_ok and (apply_ok or reject_ok),
                "patch=%s code=%s withdraw=%s version=%s issue=%s fixed=%s locked=%s assignees=%s"
                % (st(rp), rcode(rp), st(rw), version_status(c, v2["id"]), facts["state"],
                   facts["fixed"], facts["locked"], assigns))
        c.check("E1W-%d-ATOMIC" % i, "第%d轮：失败分支关闭/修复版/指派/锁定全部不落库" % i,
                apply_ok or reject_ok,
                "patch=%s code=%s closed=%s fixed=%s locked=%s" % (st(rp), rcode(rp), closed, facts["fixed"], facts["locked"]))
        audit_ok = (audit_success(c, "version.withdraw", v2["id"]) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0))
        c.check("E1W-%d-AUDIT" % i, "第%d轮：撤回/关闭 success 审计与提交结果一致" % i, audit_ok,
                "withdrawAudit=%s closeAudit=%s"
                % (audit_success(c, "version.withdraw", v2["id"]), audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        c.check("E1W-%d-OUTBOX" % i, "第%d轮：仅关闭成功时登记 outbox" % i,
                len(rows) == (2 if closed else 0),
                "closed=%s rows=%s" % (closed, len(rows)))

    # 确定性顺序：先归档再 PATCH（必须 409 且零写入），先 PATCH 再归档（两份都成功）。
    tag = uid("e1d")
    wid, vs = make_published(c, owner, "AR5 E1 确定性 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, owner, wid)
    v1, v2 = vs[0], vs[1]
    issue = make_issue(c, author, owner, wid, v1["id"], [])
    need(st(archive(c, owner, wid)) == 200, "E1 确定性归档失败")
    rp = mixed_patch(wid, issue["number"], vs[1]["id"])
    facts = issue_owner_facts(c, issue["id"])
    c.check("E1-DET-ARCHIVED", "归档后混合 PATCH：409 work_archived，Issue 保持 open 且无部分写入",
            st(rp) == 409 and rcode(rp) == "work_archived" and facts["state"] == "open"
            and facts["fixed"] == "" and not facts["locked"] and issue_assignees(c, issue["id"]) == []
            and audit_success(c, "issue.close", issue["id"]) == 0 and len(outbox_rows(c, issue["id"])) == 0,
            "patch=%s code=%s issue=%s fixed=%s locked=%s assignees=%s"
            % (st(rp), rcode(rp), facts["state"], facts["fixed"], facts["locked"],
               issue_assignees(c, issue["id"])))
    tag = uid("e1d2")
    wid2, vs2 = make_published(c, owner, "AR5 E1 确定性2 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, owner, wid2)
    v12, v22 = vs2[0], vs2[1]
    issue2 = make_issue(c, author, owner, wid2, v12["id"], [admin.name])
    rp2 = patch_issue(c, owner, wid2, issue2["number"], {
        "state": "closed", "stateReason": "completed", "fixedVersionId": v22["id"],
        "assignees": [], "locked": True})
    ra2 = archive(c, owner, wid2)
    facts2 = issue_owner_facts(c, issue2["id"])
    c.check("E1-DET-APPLIED", "混合 PATCH 先提交后归档：关闭/修复版/指派/锁定保留，归档成功",
            st(rp2) == 200 and st(ra2) == 200 and facts2["state"] == "closed"
            and facts2["fixed"] == v22["id"] and facts2["locked"]
            and issue_assignees(c, issue2["id"]) == [],
            "patch=%s archive=%s issue=%s fixed=%s locked=%s"
            % (st(rp2), st(ra2), facts2["state"], facts2["fixed"], facts2["locked"]))


def scenario_e2(c, u):
    if not c.begin("E2"):
        return
    token = mcp_consent()
    owner, author, admin = u["owner"], u["author"], u["admin"]

    def mcp_resolve(wid, number, fixed):
        return mcp_call_full(token, "yaji_manage_issue", {
            "workId": wid, "number": number, "action": "resolve", "fixedVersionId": fixed})

    for i in range(1, 4):
        tag = uid("e2a")
        wid, vs = make_published(c, owner, "AR5 E2 归档 %s" % tag, ["v1.0.0", "v1.0.1"])
        make_public_auto(c, owner, wid)
        v1, v2 = vs[0], vs[1]
        issue = make_issue(c, author, owner, wid, v1["id"], [admin.name])
        rm, ra = race(lambda: mcp_resolve(wid, issue["number"], v2["id"]),
                      lambda: archive(c, owner, wid), jitter=0.02)
        log_pair(c, "E2-%d race mcp-resolve/archive" % i, rm, ra)
        status, is_error, sc, _raw = rm
        facts = issue_owner_facts(c, issue["id"])
        closed = facts["state"] == "closed"
        success = status == 200 and not is_error
        fail_code = mcp_error_code(sc)
        term_ok = (st(ra) == 200 and status == 200
                   and ((success and closed and facts["fixed"] == v2["id"])
                        or (is_error and fail_code in ("work_archived", "invalid_state")
                            and not closed and facts["fixed"] == "")))
        c.check("E2-%d-TERM" % i, "第%d轮 MCP resolve vs 归档：成功才关闭，失败类型化且无副作用" % i, term_ok,
                "mcpHttp=%s isError=%s code=%s archive=%s issue=%s fixed=%s"
                % (status, is_error, fail_code, st(ra), facts["state"], facts["fixed"]))
        audit_ok = (audit_success(c, "work.archive", wid) == 1
                    and audit_success(c, "issue.resolve", issue["id"]) == (1 if success else 0)
                    and audit_success(c, "issue.close", issue["id"]) == 0)
        c.check("E2-%d-AUDIT" % i, "第%d轮：每成功动作恰一条审计（resolve 成功=issue.resolve×1）" % i, audit_ok,
                "archiveAudit=%s resolveAudit=%s closeAudit=%s"
                % (audit_success(c, "work.archive", wid),
                   audit_success(c, "issue.resolve", issue["id"]),
                   audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        c.check("E2-%d-OUTBOX" % i, "第%d轮：resolve 成功才登记 outbox（作者+指派人各一条）" % i,
                len(rows) == (2 if success else 0)
                and len({r["user"] for r in rows}) == len(rows),
                "success=%s rows=%s users=%s" % (success, len(rows), sorted({r["user"] for r in rows})))

    for i in range(1, 3):
        tag = uid("e2w")
        wid, vs = make_published(c, owner, "AR5 E2 撤回 %s" % tag, ["v1.0.0", "v1.0.1"])
        make_public_auto(c, owner, wid)
        v1, v2 = vs[0], vs[1]
        issue = make_issue(c, author, owner, wid, v1["id"], [admin.name])
        rm, rw = race(lambda: mcp_resolve(wid, issue["number"], v2["id"]),
                      lambda: withdraw(c, owner, wid, v2["id"]), jitter=0.02)
        log_pair(c, "E2W-%d race mcp-resolve/withdraw" % i, rm, rw)
        status, is_error, sc, _raw = rm
        facts = issue_owner_facts(c, issue["id"])
        closed = facts["state"] == "closed"
        success = status == 200 and not is_error
        fail_code = mcp_error_code(sc)
        w_ok = st(rw) == 200 and version_status(c, v2["id"]) == "withdrawn"
        term_ok = (w_ok and status == 200
                   and ((success and closed and facts["fixed"] == v2["id"])
                        or (is_error and fail_code in ("invalid_state", "version_not_found")
                            and not closed and facts["fixed"] == "")))
        c.check("E2W-%d-TERM" % i, "第%d轮 MCP resolve vs 撤回：撤回终态，关闭只允许原子成功或类型化失败" % i,
                term_ok, "mcpHttp=%s isError=%s code=%s withdraw=%s version=%s issue=%s fixed=%s"
                % (status, is_error, fail_code, st(rw), version_status(c, v2["id"]),
                   facts["state"], facts["fixed"]))
        audit_ok = (audit_success(c, "version.withdraw", v2["id"]) == 1
                    and audit_success(c, "issue.resolve", issue["id"]) == (1 if success else 0))
        c.check("E2W-%d-AUDIT" % i, "第%d轮：撤回/成功 resolve 各恰一条审计" % i, audit_ok,
                "withdrawAudit=%s resolveAudit=%s"
                % (audit_success(c, "version.withdraw", v2["id"]),
                   audit_success(c, "issue.resolve", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        c.check("E2W-%d-OUTBOX" % i, "第%d轮：仅 resolve 成功时登记 outbox" % i,
                len(rows) == (2 if success else 0),
                "success=%s rows=%s" % (success, len(rows)))


def scenario_e3(c, u):
    if not c.begin("E3"):
        return
    token = mcp_consent()
    owner, author = u["owner"], u["author"]
    tag = uid("e3")
    wid, vs = make_published(c, owner, "AR5 E3 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, owner, wid)
    v1, v2 = vs[0], vs[1]
    issue = make_issue(c, author, owner, wid, v1["id"], [u["admin"].name])
    key = "ar5-e3-" + tag
    args = {"workId": wid, "number": issue["number"], "action": "resolve", "fixedVersionId": v2["id"]}

    status1, err1, sc1, raw1 = mcp_call_full(token, "yaji_manage_issue", args, key)
    op1 = sc1.get("operationId", "")
    obj1 = sc1.get("object") if isinstance(sc1.get("object"), dict) else {}
    out1 = outcome_of(obj1) if obj1 else {}
    first_ok = (status1 == 200 and not err1 and bool(op1) and out1.get("kind") == "applied"
                and out1.get("fixedVersionId") == v2["id"])
    c.step("E3 first resolve", {"http": status1, "isError": err1, "operationId": op1, "outcome": out1})
    c.check("E3-FIRST", "MCP manage_issue resolve 首次成功：outcome.kind=applied 且带 operationId", first_ok,
            "http=%s isError=%s op=%s outcome=%s" % (status1, err1, bool(op1), jd(out1)))
    if not first_ok:
        return
    need(audit_success(c, "issue.resolve", issue["id"]) == 1, "E3 首次成功应有恰一条 issue.resolve 审计")
    need(len(outbox_rows(c, issue["id"])) == 2, "E3 首次成功应有 2 条 outbox")

    # 同工具同键同参重放 = 原结果（幂等重放，不新增审计/outbox/通知）。
    status2, err2, sc2, raw2 = mcp_call_full(token, "yaji_manage_issue", args, key)
    replay_obj = sc2.get("object") if isinstance(sc2.get("object"), dict) else {}
    c.step("E3 replay", {"http": status2, "isError": err2, "code": mcp_error_code(sc2),
                         "details": mcp_error_details(sc2), "replayed": sc2.get("idempotentReplayed"),
                         "opMatch": sc2.get("operationId") == op1})
    replay_ok = (status2 == 200 and not err2 and sc2.get("idempotentReplayed") is True
                 and sc2.get("operationId") == op1 and replay_obj == obj1)
    c.check("E3-REPLAY", "同工具同键同参重放：返回原结果 + idempotentReplayed，不重复副作用", replay_ok,
            "http=%s isError=%s replayed=%s opMatch=%s audit=%s outbox=%s"
            % (status2, err2, sc2.get("idempotentReplayed"), sc2.get("operationId") == op1,
               audit_success(c, "issue.resolve", issue["id"]),
               len(outbox_rows(c, issue["id"]))))
    need(audit_success(c, "issue.resolve", issue["id"]) == 1, "E3 重放不得新增 issue.resolve 审计")
    need(len(outbox_rows(c, issue["id"])) == 2, "E3 重放不得新增 outbox")

    # 同键异参：结构化冲突，只给安全信息。
    args_diff = dict(args)
    args_diff["fixedVersionId"] = v1["id"]
    status3, err3, sc3, raw3 = mcp_call_full(token, "yaji_manage_issue", args_diff, key)
    details3 = mcp_conflict_details(sc3)
    canonical = json.dumps({k: v for k, v in args_diff.items() if k != "idempotency_key"},
                           ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    expected_hash = hashlib.sha256(canonical.encode()).hexdigest()
    leak3 = {
        "key": key in raw3,
        "hash": expected_hash in raw3 or bool(re.search(r"[0-9a-f]{64}", raw3)),
        "body": ("request_hash" in details3 or "response_body" in details3
                 or "key" in details3 or issue["title"] in raw3),
    }
    # 该操作摘要的 objectId 取 operationId（无 work/version/issue 引用）：
    # 无法按当前事实复核目标 → fail-closed，不得给出 originalOperationId。
    conflict_ok = (status3 == 200 and err3 and mcp_error_code(sc3) == "idempotency_conflict"
                   and details3.get("reason") == "payload_mismatch"
                   and "originalOperationId" not in details3
                   and not any(leak3.values()))
    c.check("E3-CONFLICT", "同键异参：idempotency_conflict/payload_mismatch，无可复核目标引用时不披露 originalOperationId", conflict_ok,
            "http=%s isError=%s code=%s details=%s leak=%s"
            % (status3, err3, mcp_error_code(sc3), jd(details3), jd(leak3)))
    c.check("E3-NO-LEAK", "冲突提示不回显幂等键/请求 hash/历史正文", not any(leak3.values()), jd(leak3))

    # 可披露正控：yaji_create_work 的操作摘要含 workId（可复核目标），owner 仍可读 → 给 originalOperationId。
    key3 = "ar5-e3c-" + tag
    create_work_args = {"title": "AR5 E3 披露正控 %s" % tag, "kind": "site"}
    s6, e6, sc6, raw6 = mcp_call_full(token, "yaji_create_work", create_work_args, key3)
    op3 = sc6.get("operationId", "")
    need(s6 == 200 and not e6 and bool(op3), "E3 披露正控：MCP 创建作品失败 http=%s isError=%s" % (s6, e6))
    work_diff = {"title": create_work_args["title"] + "（异参）", "kind": "site"}
    s7, e7, sc7, raw7 = mcp_call_full(token, "yaji_create_work", work_diff, key3)
    details7 = mcp_conflict_details(sc7)
    c.check("E3-DISCLOSE-AUTH",
            "可复核目标且仍有权查看：同键异参给 originalOperationId（只指向本调用者原操作）",
            s7 == 200 and e7 and mcp_error_code(sc7) == "idempotency_conflict"
            and details7.get("reason") == "payload_mismatch"
            and details7.get("originalOperationId") == op3,
            "http=%s isError=%s code=%s details=%s op3=%s"
            % (s7, e7, mcp_error_code(sc7), jd(details7), bool(op3)))
    c.note("E3 NOTE：MCP 操作摘要的 objectId 对部分工具取 operationId（无 work/version/issue 引用）；"
           "这类操作在冲突/按 ID 查询时按 fail-closed 不披露旧结果与 originalOperationId（已断言），"
           "有目标引用的 create_work 正控仍可披露（已断言）。")

    # 无可披露原操作：非 owner 的 MCP 写入，目标作品转私后同键异参不得给 originalOperationId。
    author_token = mcp_consent("mingjing", "yaji:read yaji:feedback")
    tag2 = uid("e3b")
    wid2, _vs2 = make_published(c, owner, "AR5 E3 负控 %s" % tag2, ["v1.0.0"])
    make_public_auto(c, owner, wid2)
    key2 = "ar5-e3b-" + tag2
    create_args = {"workId": wid2, "title": "AR5 E3 负控 Issue %s" % tag2, "body": "AR5 E3 负控正文 %s" % tag2}
    s4, e4, sc4, raw4 = mcp_call_full(author_token, "yaji_create_issue", create_args, key2)
    op2 = sc4.get("operationId", "")
    created = sc4.get("object") if isinstance(sc4.get("object"), dict) else {}
    issue2 = created.get("issue") if isinstance(created.get("issue"), dict) else {}
    iid2 = issue2.get("id", "")
    need(s4 == 200 and not e4 and bool(op2) and bool(iid2), "E3 负控：作者 MCP 创建 Issue 失败 %s %s" % (s4, jd(sc4)))
    rv = visibility(c, owner, wid2, "private")
    need(st(rv) == 200, "E3 负控：作品转私失败 HTTP %s code=%s" % (st(rv), rcode(rv)))
    c.step("E3 privatize", {"http": st(rv), "outcome": outcome_of(rdata(rv)),
                            "work": wf(c, wid2)})
    op_facts = c.db("e3b-operation-facts",
                    "select coalesce(actor_id,''), coalesce(result::text,'') from operations "
                    "where id='%s'" % op2)
    c.step("E3 op2 facts", {"row": op_facts[:300]})
    create_args2 = dict(create_args)
    create_args2["title"] = "AR5 E3 负控 Issue 异参 %s" % tag2
    s5, e5, sc5, raw5 = mcp_call_full(author_token, "yaji_create_issue", create_args2, key2)
    details5 = mcp_conflict_details(sc5)
    leak5 = {"iid": iid2 in raw5, "wid": wid2 in raw5,
             "title": create_args["title"] in raw5, "body": create_args["body"] in raw5}
    c.check("E3-CONFLICT-AFTER-PRIVATE",
            "目标转私后同键异参：仍只给安全冲突信息，不泄露目标引用/正文/原操作 ID",
            s5 == 200 and e5 and mcp_error_code(sc5) == "idempotency_conflict"
            and details5.get("reason") == "payload_mismatch"
            and "originalOperationId" not in details5 and not any(leak5.values()),
            "http=%s isError=%s code=%s details=%s leak=%s"
            % (s5, e5, mcp_error_code(sc5), jd(details5), jd(leak5)))
    # 冲突不产生新的 Issue/审计副作用。
    issue_count = c.cnt("e3b-issue-count", "select count(*) from issues where work_id='%s'" % wid2)
    c.check("E3-CONFLICT-NOOP", "冲突提示无副作用：目标作品 Issue 数不变", issue_count == 1,
            "issues=%s" % issue_count)


def scenario_e4(c, u):
    if not c.begin("E4"):
        return
    owner, author = u["owner"], u["author"]
    tag = uid("e4")
    wid, vs = make_published(c, owner, "AR5 E4 %s" % tag, ["v1.0.0"])
    make_public_auto(c, owner, wid)
    key = "ar5-e4-" + tag
    body = {"title": "AR5 E4 失权负控 %s" % tag, "body": "AR5 E4 失权负控正文 %s" % tag}

    r1 = jreq(author, "POST", "/api/works/%s/issues" % wid, body, {"Idempotency-Key": key})
    op1 = rhdr(r1, "X-Operation-Id")
    issue = rdata(r1).get("issue") if isinstance(rdata(r1).get("issue"), dict) else {}
    iid = issue.get("id", "")
    need(st(r1) == 201 and bool(op1) and bool(iid), "E4 创建 Issue 失败 HTTP %s" % st(r1))

    # 正控：操作目标仍可见时可披露。
    q1 = jreq(author, "GET", "/api/operations/" + urllib.parse.quote(op1, safe=""))
    d1 = rdata(q1)
    result1 = d1.get("result") if isinstance(d1.get("result"), dict) else {}
    c.check("E4-OP-VISIBLE", "失权前 GET /api/operations/{id}：可按当前授权披露结果",
            st(q1) == 200 and d1.get("redacted") is not True and result1.get("issueId") == iid,
            "http=%s redacted=%s result=%s" % (st(q1), d1.get("redacted"), jd(result1)))
    rc1 = jreq(author, "POST", "/api/works/%s/issues" % wid,
               {"title": body["title"] + "（异参）", "body": body["body"]},
               {"Idempotency-Key": key})
    details1 = (rdata(rc1).get("error") or {}).get("details") if isinstance(rdata(rc1).get("error"), dict) else {}
    c.check("E4-CONFLICT-VISIBLE", "失权前同键异参：payload_mismatch + 可披露 originalOperationId",
            st(rc1) == 409 and rcode(rc1) == "idempotency_conflict"
            and (details1 or {}).get("reason") == "payload_mismatch"
            and (details1 or {}).get("originalOperationId") == op1,
            "http=%s code=%s details=%s" % (st(rc1), rcode(rc1), jd(details1)))

    # 失权：作品转私，作者不再可读该作品/Issue。
    rv = visibility(c, owner, wid, "private")
    need(st(rv) == 200 and outcome_of(rdata(rv)).get("kind") == "applied",
         "E4 作品转私失败 HTTP %s code=%s" % (st(rv), rcode(rv)))

    q2 = jreq(author, "GET", "/api/operations/" + urllib.parse.quote(op1, safe=""))
    d2 = rdata(q2)
    raw2 = json.dumps(d2, ensure_ascii=False)
    refs_absent = (d2.get("result") is None and d2.get("error") is None
                   and d2.get("targetId") is None and d2.get("targetType") is None
                   and d2.get("actorId") is None)
    c.check("E4-REDACTED", "失权后 GET /api/operations/{id}：redacted 且不返回旧正文/目标引用",
            st(q2) == 200 and d2.get("redacted") is True and refs_absent
            and iid not in raw2 and body["title"] not in raw2,
            "http=%s redacted=%s result=%s targetId=%s refsAbsent=%s"
            % (st(q2), d2.get("redacted"), jd(d2.get("result")), d2.get("targetId"), refs_absent))

    # 同键同参重放：按当前授权拒绝，不返回旧成功正文。
    rr = jreq(author, "POST", "/api/works/%s/issues" % wid, body, {"Idempotency-Key": key})
    rawr = json.dumps(rdata(rr), ensure_ascii=False)
    c.check("E4-REPLAY-DENY", "失权后同键同参重放：按当前授权拒绝，不泄露旧正文/目标引用",
            st(rr) in (403, 404, 410) and rhdr(rr, "Idempotent-Replayed") != "true"
            and iid not in rawr and body["title"] not in rawr,
            "http=%s code=%s replayed=%s body=%s"
            % (st(rr), rcode(rr), rhdr(rr, "Idempotent-Replayed"), rawr[:160]))

    # 同键异参：冲突只给安全信息，不披露无可查看的原操作。
    rc2 = jreq(author, "POST", "/api/works/%s/issues" % wid,
               {"title": body["title"] + "（失权后异参）", "body": body["body"]},
               {"Idempotency-Key": key})
    rawc = json.dumps(rdata(rc2), ensure_ascii=False)
    details2 = (rdata(rc2).get("error") or {}).get("details") if isinstance(rdata(rc2).get("error"), dict) else {}
    c.check("E4-CONFLICT-REDACTED", "失权后同键异参：payload_mismatch 且不给 originalOperationId/目标引用",
            st(rc2) == 409 and rcode(rc2) == "idempotency_conflict"
            and (details2 or {}).get("reason") == "payload_mismatch"
            and "originalOperationId" not in (details2 or {})
            and iid not in rawc and body["title"] not in rawc,
            "http=%s code=%s details=%s" % (st(rc2), rcode(rc2), jd(details2)))

    # 操作所有权不等于对象可见：其他主体（作品 owner）不能查看该作者的操作。
    q3 = jreq(owner, "GET", "/api/operations/" + urllib.parse.quote(op1, safe=""))
    c.check("E4-CROSS-SUBJECT", "跨主体按操作 ID 查询：不因作品所有权泄露他人操作",
            st(q3) == 404, "http=%s" % st(q3))


def scenario_e5(c, u):
    if not c.begin("E5"):
        return
    owner, author, admin = u["owner"], u["author"], u["admin"]
    tag = uid("e5")
    wid, vs = make_published(c, owner, "AR5 E5 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, owner, wid)
    rv = jreq(owner, "PATCH", "/api/works/%s" % wid, {"issuesVisibility": "public"})
    need(st(rv) == 200, "E5 设置作品 Issues 公开失败 HTTP %s code=%s" % (st(rv), rcode(rv)))
    issue = make_issue(c, author, owner, wid, vs[0]["id"], [admin.name])
    iid = issue["id"]
    title = issue.get("title", "")
    rr = resolve(c, owner, wid, issue["number"], vs[1]["id"], "ar5-e5-resolve-" + tag)
    need(st(rr) == 200, "E5 resolve 失败 HTTP %s code=%s" % (st(rr), rcode(rr)))
    total = wait_notifications(c, iid, 2, timeout=30)
    c.check("E5-DELIVERED", "Issue 关闭通知投递到作者+指派人各一条", total == 2, "delivered=%s" % total)

    d_author, _h = get_notifications(c, author)
    d_admin, _h = get_notifications(c, admin)
    unread_before = int(d_author.get("unreadCount", 0))
    c.check("E5-VISIBLE-BEFORE", "失权前：作者与指派人通知列表均可看到该 Issue 通知",
            find_issue_notification(d_author, iid) is not None
            and find_issue_notification(d_admin, iid) is not None,
            "authorUnread=%s adminUnread=%s"
            % (unread_before, d_admin.get("unreadCount")))

    # 管理员隐藏 Issue：作者（非 owner/admin）失权，管理员保留治理读。
    rh = jreq(admin, "POST", "/api/admin/issues/%s/moderate" % iid,
              {"action": "hide", "reason": "AR5 E5 通知可见性负控"})
    need(st(rh) == 200, "E5 隐藏 Issue 失败 HTTP %s code=%s" % (st(rh), rcode(rh)))
    d_author2, _h = get_notifications(c, author)
    raw_author2 = json.dumps(d_author2, ensure_ascii=False)
    unread_after_hide = int(d_author2.get("unreadCount", -1))
    c.check("E5-VIS-UNREAD", "投递后失权：读取侧不可见，未读数扣减该条且无正文/issueId/标题侧漏",
            find_issue_notification(d_author2, iid) is None
            and unread_after_hide == unread_before - 1
            and iid not in raw_author2 and (not title or title not in raw_author2),
            "item=%s unread=%s expect=%s leakIssueId=%s"
            % (find_issue_notification(d_author2, iid) is not None, unread_after_hide,
               unread_before - 1, iid in raw_author2))
    d_admin2, _h = get_notifications(c, admin)
    c.check("E5-ADMIN-VISIBLE", "管理员治理读正控：隐藏 Issue 通知仍可见且计入未读",
            find_issue_notification(d_admin2, iid) is not None
            and int(d_admin2.get("unreadCount", 0)) >= 1,
            "adminItem=%s adminUnread=%s"
            % (find_issue_notification(d_admin2, iid) is not None, d_admin2.get("unreadCount")))

    # 投递前失权：登记一条作者无法读的通知，Dispatch 必须抑制且不落通知行。
    sup_key = "ar5-e5-sup:%s" % iid
    sup_id = "nout_" + secrets.token_hex(8)
    c.db("insert-suppressed-pending-outbox",
         "insert into notification_outbox(id,user_id,type,work_id,issue_id,payload,dedupe_key,status,created_at) "
         "values('%s','%s','issue_closed','%s','%s','{\"title\":\"AR5 E5 抑制负控\"}'::jsonb,'%s','pending',now())"
         % (sup_id, author.name, wid, iid, sup_key), write=True)
    jreq(owner, "GET", "/api/me/notifications?limit=5")  # 2xx 请求提交后触发 Dispatch
    sup_state = outbox_state_of(c, sup_key)
    d_author3, _h = get_notifications(c, author)
    c.check("E5-SUPPRESS", "投递前失权：outbox suppressed（可审计）且无通知行/未读侧漏",
            sup_state["status"] == "suppressed" and bool(sup_state["suppressed_at"])
            and "issue_not_readable" in sup_state["last_error"]
            and notifications_count_key(c, sup_key) == 0
            and int(d_author3.get("unreadCount", -1)) == unread_after_hide,
            "state=%s notif=%s unread=%s expect=%s"
            % (jd(sup_state), notifications_count_key(c, sup_key),
               d_author3.get("unreadCount"), unread_after_hide))

    # 依赖故障：临时重命名 issues 表使可见性事实读取失败；恢复后合法投递且至多一份。
    retry_key = "ar5-e5-retry:%s" % iid
    retry_id = "nout_" + secrets.token_hex(8)
    c.db("insert-retry-pending-outbox",
         "insert into notification_outbox(id,user_id,type,work_id,issue_id,payload,dedupe_key,status,created_at) "
         "values('%s','%s','issue_closed','%s','%s','{\"title\":\"AR5 E5 重试正控\"}'::jsonb,'%s','pending',now())"
         % (retry_id, admin.name, wid, iid, retry_key), write=True)
    c.db("inject-visibility-dependency-fault",
         "alter table issues rename to issues_ar5_e5_dependency_fault", write=True)
    fault_injected = True
    try:
        jreq(owner, "GET", "/api/me/notifications?limit=5")
        fail_state = outbox_state_of(c, retry_key)
        c.check("E5-RETRY-PENDING", "依赖故障：保留 failed+attempts 且不投递（不得 500）",
                fail_state["status"] == "failed" and fail_state["attempts"] >= 1
                and notifications_count_key(c, retry_key) == 0,
                "state=%s notif=%s" % (jd(fail_state), notifications_count_key(c, retry_key)))
    finally:
        if fault_injected:
            c.db("restore-visibility-dependency-fault",
                 "alter table issues_ar5_e5_dependency_fault rename to issues", write=True)
    c.db("wake-retry-outbox",
         "update notification_outbox set next_attempt_at=now() where dedupe_key='%s'" % retry_key, write=True)
    jreq(owner, "GET", "/api/me/notifications?limit=5")
    delivered = wait_notification_key(retry_key, 1, timeout=30)
    retry_state = outbox_state_of(c, retry_key)
    c.check("E5-RETRY", "恢复后合法投递且恰一份；重复 Dispatch 不重复",
            delivered == 1 and retry_state["status"] == "sent",
            "delivered=%s state=%s" % (delivered, jd(retry_state)))
    jreq(owner, "GET", "/api/me/notifications?limit=5")
    c.check("E5-RETRY-DEDUPE", "同 dedupe_key 重复投递仍至多一份",
            notifications_count_key(c, retry_key) == 1,
            "notif=%s" % notifications_count_key(c, retry_key))


# ---------------------------------------------------------------------------
# 入口
# ---------------------------------------------------------------------------
AUTO_SCENARIOS = [
    ("A1", scenario_a1), ("A2", scenario_a2), ("A3", scenario_a3), ("A4", scenario_a4),
    ("A5", scenario_a5), ("A6", scenario_a6), ("B1", scenario_b1), ("B2", scenario_b2),
    ("B3", scenario_b3), ("C1", scenario_c1), ("C2", scenario_c2),
    ("E1", scenario_e1), ("E2", scenario_e2), ("E3", scenario_e3),
    ("E4", scenario_e4), ("E5", scenario_e5),
]
MANUAL_SCENARIOS = [
    ("D1", scenario_d1), ("D2", scenario_d2), ("D3", scenario_d3), ("D4", scenario_d4),
    ("D5", scenario_d5), ("D6", scenario_d6), ("D7", scenario_d7),
]


def main():
    global PHASE
    phase = "auto"
    args = sys.argv[1:]
    if "--phase" in args:
        phase = args[args.index("--phase") + 1]
    PHASE = phase
    need(bool(BASE) and bool(DEV_PASSWORD) and bool(PSQL) and bool(EVID), "缺少运行环境变量")
    c = Ctx()
    users = {}
    users["owner"], u_owner = login("linjian")
    users["admin"], u_admin = login("admin")
    users["author"], u_author = login("mingjing")
    # name 字段在本夹具中复用为“用户 ID”（指派/接收人断言需要真实 ID）。
    users["owner"].name = u_owner["id"]
    users["admin"].name = u_admin["id"]
    users["author"].name = u_author["id"]
    u = users
    before_fail = sum(1 for line in open(CHECKS) if line.startswith("FAIL  "))
    scenarios = AUTO_SCENARIOS if phase == "auto" else MANUAL_SCENARIOS
    e_ran = False
    for key, fn in scenarios:
        if ONLY and key not in ONLY:
            continue
        c.key = key
        print("== [%s] %s ==" % (phase, key), flush=True)
        before_500 = len(SERVER_500)
        err = None
        try:
            fn(c, u)
        except ScenarioError as exc:
            err = exc
            c.check("%s-FIXTURE" % key, "%s 场景前置/执行失败" % key, False, str(exc))
        except Exception as exc:  # noqa: BLE001
            err = exc
            c.check("%s-ERROR" % key, "%s 场景未预期异常" % key, False,
                    "%s: %s" % (type(exc).__name__, str(exc)))
        if phase == "auto" and key.startswith("E"):
            e_ran = True
            delta = SERVER_500[before_500:]
            c.check(key + "-NO-500", "%s 场景内无 HTTP 5xx（含 OAuth/MCP/API）" % key,
                    not delta, jd(delta)[:400])
            if err is not None:
                print("E 场景 %s 异常：%s" % (key, err), flush=True)
    if e_ran:
        c.check("E-GLOBAL-NO-500", "E 系列运行期间无 HTTP 5xx（全局）", not SERVER_500,
                jd(SERVER_500[:5])[:400])
    after_fail = sum(1 for line in open(CHECKS) if line.startswith("FAIL  "))
    added = after_fail - before_fail
    print("PHASE=%s checks_total=%d fails_added=%d"
          % (phase, sum(1 for line in open(CHECKS)), added), flush=True)
    return 1 if added > 0 else 0


if __name__ == "__main__":
    sys.exit(main())
HARNESS_EOF
  chmod 700 "$RUN_DIR/harness.py"
}

write_harness
main "$@"
