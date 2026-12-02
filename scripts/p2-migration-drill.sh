#!/usr/bin/env bash
# =============================================================================
# 用途：雅集 P2 迁移 0013 演练（隔离 PostgreSQL，默认自建一次性容器）。
#
# 场景（每个场景内部再拆 PASS/FAIL 断言）：
#   S1  P1 库（0001→0012 + 旧 report fixture）→ 真实迁移器应用 0013：
#       report 行迁移到 reports、feedback 表删除、状态映射、内部理由/时间戳保留。
#   S2  0013 的数据约束/触发器：私有作品禁止公开 Issue（DB 兜底）；
#       works 转私时强制 issues_visibility=internal；约束/索引/触发器存在。
#   S3  幂等：再次运行迁移器不新增迁移/不重复迁移 report。
#   S4  空库 0001→0013：真实迁移器一次跑完，schema 完整、feedback 不存在。
#   S5  备份恢复：pg_dump -Fc → pg_restore 到独立库 → 迁移器可读、数据一致。
#   S6  失败整体回滚：预置冲突对象使 0013 失败，schema_migrations 无 13、
#       feedback 仍存在、issues 未半建。
#
# 用法：
#   bash scripts/p2-migration-drill.sh            # live：自建一次性隔离 PG 并演练
#   bash scripts/p2-migration-drill.sh --dry-run  # 自检：依赖/迁移文件/脚本语法（不连库）
#   bash scripts/p2-migration-drill.sh --self-verify
#        负控自检：在未迁移 0012 库上运行“迁移后校验”，必须被判失败（证明
#        “迁移漏 drop / 漏迁移”会被本脚本发现）。不需要 0013 文件即可运行。
#   bash scripts/p2-migration-drill.sh --help
#
# 环境变量：
#   YAJI_P2_EVIDENCE_ROOT   证据根目录，默认 docs/verification/p2
#   YAJI_P2_RUN_ID          共享 runId：证据写到 <root>/<runId>/migration/
#                           （缺省：<root>/<UTC时间>-<pid>-migration/）
#   YAJI_DRILL_PG_IMAGE     PostgreSQL 镜像，默认 postgres:16-alpine
#   YAJI_DRILL_KEEP         1 = 保留容器/网络（默认清理；仅调试用）
#   YAJI_DRILL_EXTERNAL_DATABASE_URL / YAJI_DRILL_EXTERNAL_ALLOWLIST=1
#       高级 CI：显式提供外部隔离库（库名必须 ^yaji_p2_drill_[a-z0-9_]+$）。
#       默认不使用；脚本绝不连接开发库/共享库。
#
# 隔离：默认自建一次性 docker 容器（随机端口/随机密码/独立库名
#       yaji_p2_drill_*），结束 docker rm -fv；拒绝 yaji 开发库名与
#       yaji-p1-* 容器；不读写共享实例。
# 证据：<out>/run.log、<out>/metadata.txt、<out>/result.txt、<out>/sql/*.log。
#       报告迁移真实行数/映射；不记录密码。
#
# 退出码：0 通过；1 契约/演练失败；2 拒绝运行/前置不满足；
#         3 阻塞（实现缺失，如 0013 迁移文件不存在）；4 用法错误。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_DRILL_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# 动态迁移头：P2 时代脚本曾硬编码 0013；P4 head 已是 0016。
# 以 backend/migrations 的实际编号为准（迁移器会应用全部迁移），避免再次随 head 漂移失效。
CURRENT_HEAD="${CURRENT_HEAD:-$(ls backend/migrations/[0-9][0-9][0-9][0-9]_*.sql 2>/dev/null | sed 's|.*/||; s|_.*||; s|^0*||' | sort -n | tail -1)}"
MIGRATION_COUNT="${MIGRATION_COUNT:-$(ls backend/migrations/[0-9][0-9][0-9][0-9]_*.sql 2>/dev/null | wc -l | tr -d ' ')}"
if [[ -z "$CURRENT_HEAD" ]]; then
  printf 'FAIL  无法从 backend/migrations 计算当前迁移头\n' >&2
  exit 2
fi

TAG="migration"
SCRIPT_NAME="p2-migration-drill.sh"
EVIDENCE_ROOT="${YAJI_P2_EVIDENCE_ROOT:-$ROOT/docs/verification/p2}"
MIGRATIONS_DIR="$ROOT/backend/migrations"
PG_IMAGE="${YAJI_DRILL_PG_IMAGE:-postgres:16-alpine}"
KEEP="${YAJI_DRILL_KEEP:-0}"
EXTERNAL_DB_URL="${YAJI_DRILL_EXTERNAL_DATABASE_URL:-}"
EXTERNAL_ALLOWLIST="${YAJI_DRILL_EXTERNAL_ALLOWLIST:-0}"

MODE="live"
for arg in "$@"; do
  case "$arg" in
    --dry-run|--self-check) MODE="self-check" ;;
    --self-verify) MODE="self-verify" ;;
    --live) MODE="live" ;;
    -h|--help)
      sed -n '2,50p' "$0" | sed 's/^# \{0,1\}//'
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
mkdir -p "$OUT/sql" 2>/dev/null || {
  printf 'FAIL  证据目录不可写：%s\n' "$OUT" >&2
  exit 2
}
RUN_LOG="$OUT/run.log"
META="$OUT/metadata.txt"
RESULT="$OUT/result.txt"
: >"$RUN_LOG"
: >"$META"

PASS=0
FAIL=0
SKIP=0
BLOCKED=0
CHECK_TOTAL=0
PASS_IDS=()
FAIL_IDS=()
BLOCK_ITEMS=()
FINISHED=0
CLEANUP_FAIL=0

say() { printf '%s\n' "$*" | tee -a "$RUN_LOG"; }
section() { say ""; say "== $* =="; }

write_result() {
  local rc="$1" status="$2"
  {
    echo "script=$SCRIPT_NAME"
    echo "mode=$MODE"
    echo "result=$status"
    echo "exitCode=$rc"
    echo "pass=$PASS"
    echo "fail=$FAIL"
    echo "skip=$SKIP"
    echo "blocked=$BLOCKED"
    echo "checks=$CHECK_TOTAL"
    echo "failedIds=${FAIL_IDS[*]:-}"
    echo "blockers=${BLOCK_ITEMS[*]:-}"
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$RESULT"
  {
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "pass=$PASS fail=$FAIL skip=$SKIP blocked=$BLOCKED checks=$CHECK_TOTAL"
    echo "result=$status"
  } >>"$META"
}

finish() {
  local rc=$?
  set +e
  if [[ "$FINISHED" == "1" ]]; then return; fi
  FINISHED=1
  if ! cleanup_resources; then
    CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
  fi
  [[ "$CLEANUP_FAIL" -eq 0 ]] || rc=1
  local status
  case "$MODE" in
    self-check)
      if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-CHECK-PASS"; else status="SELF-CHECK-FAIL"; fi
      ;;
    self-verify)
      if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-VERIFY-PASS"; else status="SELF-VERIFY-FAIL"; fi
      ;;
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
  if [[ "$rc" -eq 0 && "$MODE" == "live" && ( "$FAIL" -gt 0 || "$SKIP" -gt 0 || "$BLOCKED" -gt 0 ) ]]; then
    rc=1
  fi
  exit "$rc"
}
trap finish EXIT

# ---------------------------------------------------------------------------
# 结果记录（PASS/FAIL/SKIP 显式计数；SKIP 永不折算为 PASS）
# ---------------------------------------------------------------------------

# 注意：Bash 3.2（macOS）中 "${var:+（…）}" 的多字节字符会被误解析为变量名，
# 因此统一先拼好后缀再输出（不要写 ${note:+（$note）} 这类展开）。
pass_check() {
  local id="$1" label="$2" note="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  PASS=$((PASS + 1))
  PASS_IDS+=("$id")
  [ -n "$note" ] && suffix="（${note}）"
  say "PASS  $id  $label$suffix"
}

fail_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  FAIL=$((FAIL + 1))
  FAIL_IDS+=("$id")
  [ -n "$reason" ] && suffix="：${reason}"
  say "FAIL  $id  $label$suffix"
}

skip_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  SKIP=$((SKIP + 1))
  [ -n "$reason" ] && suffix="：${reason}"
  say "SKIP  $id  $label$suffix"
}

blocked_item() {
  local id="$1" reason="$2"
  BLOCKED=$((BLOCKED + 1))
  BLOCK_ITEMS+=("$id: $reason")
  say "BLOCKED  $id  $reason"
}

# check_eq <id> <label> <expected> <actual>
check_eq() {
  local id="$1" label="$2" want="$3" got="$4"
  if [[ "$want" == "$got" ]]; then
    pass_check "$id" "$label" "=$got"
  else
    fail_check "$id" "$label" "期望 [$want] 实际 [$got]"
  fi
}

check_contains() {
  local id="$1" label="$2" want="$3" haystack="$4"
  if [[ "$haystack" == *"$want"* ]]; then
    pass_check "$id" "$label"
  else
    fail_check "$id" "$label" "输出缺少 [$want]"
  fi
}

# ---------------------------------------------------------------------------
# 基础工具
# ---------------------------------------------------------------------------

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || {
    say "FAIL  PRECHECK_MISSING_TOOL：缺少命令 $1"
    exit 2
  }
}

random_hex() { python3 -c 'import secrets;print(secrets.token_hex(4))'; }
random_secret() { python3 -c 'import secrets;print(secrets.token_urlsafe(24))'; }

PG_CONTAINER=""
NETWORK=""
MAIN_DB=""
DB_HOST="127.0.0.1"
DB_PORT=""
DB_USER="yaji"
DB_PASS=""
PSQL_MODE="" # local|docker

cleanup_resources() {
  [[ "$KEEP" == "1" ]] && { say "保留隔离资源（YAJI_DRILL_KEEP=1）：container=${PG_CONTAINER:-无}"; return 0; }
  local failed=0
  if [[ -n "$PG_CONTAINER" ]] && docker inspect "$PG_CONTAINER" >/dev/null 2>&1; then
    docker rm -fv "$PG_CONTAINER" >>"$RUN_LOG" 2>&1 || { say "WARN 清理容器失败：$PG_CONTAINER"; failed=$((failed + 1)); }
  fi
  if [[ -n "$NETWORK" ]] && docker network inspect "$NETWORK" >/dev/null 2>&1; then
    docker network rm "$NETWORK" >>"$RUN_LOG" 2>&1 || { say "WARN 清理网络失败：$NETWORK"; failed=$((failed + 1)); }
  fi
  return "$failed"
}

db_url() { printf 'postgres://%s:%s@%s:%s/%s?sslmode=disable' "$DB_USER" "$DB_PASS" "$DB_HOST" "$DB_PORT" "$1"; }
admin_url() { printf 'postgres://%s:%s@%s:%s/postgres?sslmode=disable' "$DB_USER" "$DB_PASS" "$DB_HOST" "$DB_PORT"; }

# psql_db <dbname> <args...>：本地 psql 优先，否则 docker exec（隔离容器内）。
psql_db() {
  local db="$1"
  shift
  if [[ "$PSQL_MODE" == "local" ]]; then
    psql "$(db_url "$db")" -v ON_ERROR_STOP=1 "$@"
  else
    docker exec -i "$PG_CONTAINER" psql -U "$DB_USER" -d "$db" -v ON_ERROR_STOP=1 "$@"
  fi
}

# psql_admin <args...>：连 postgres 维护库（CREATE DATABASE 等）。
psql_admin() {
  if [[ "$PSQL_MODE" == "local" ]]; then
    psql "$(admin_url)" -v ON_ERROR_STOP=1 "$@"
  else
    docker exec -i "$PG_CONTAINER" psql -U "$DB_USER" -d postgres -v ON_ERROR_STOP=1 "$@"
  fi
}

sql_scalar() { psql_db "$1" -tAq -c "$2" 2>>"$OUT/sql/psql.err"; }

# create_database <dbname>：幂等创建。
create_database() {
  local name="$1" attempt exists
  for attempt in 1 2 3 4 5; do
    exists="$(psql_admin -tAq -c "select 1 from pg_database where datname='$name'" 2>>"$OUT/sql/psql.err" || true)"
    if [[ "$exists" == "1" ]]; then
      # external 模式只允许使用本轮尚未存在的库；预存库不得 DROP。
      if [[ -n "$EXTERNAL_DB_URL" ]]; then
        say "FAIL  外部隔离库已存在，拒绝 DROP：${name}；请使用全新的 yaji_p2_drill_* 库名"
        return 1
      fi
      psql_admin -q -c "drop database \"$name\"" >>"$OUT/sql/psql.err" 2>&1 || { sleep 1; continue; }
    fi
    if psql_admin -q -c "create database \"$name\"" >>"$OUT/sql/psql.err" 2>&1; then
      return 0
    fi
    sleep 1
  done
  return 1
}

# ---------------------------------------------------------------------------
# 隔离栈
# ---------------------------------------------------------------------------

start_isolated_pg() {
  if [[ -n "$EXTERNAL_DB_URL" ]]; then
    [[ "$EXTERNAL_ALLOWLIST" == "1" ]] || {
      say "FAIL  ISOLATION_REQUIRED：提供 YAJI_DRILL_EXTERNAL_DATABASE_URL 时必须同时 YAJI_DRILL_EXTERNAL_ALLOWLIST=1"
      exit 2
    }
    local parsed
    parsed="$(python3 - "$EXTERNAL_DB_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1])
name = (u.path or "/").lstrip("/")
if not u.hostname or not name:
    raise SystemExit(1)
if u.username is None or u.password is None:
    raise SystemExit(2)
print(f"{u.hostname}\t{u.port or 5432}\t{u.username}\t{u.password}\t{name}")
PY
)" || { say "FAIL  EXTERNAL_DB_URL 非法（需要完整 user/pass/host/db）"; exit 2; }
    IFS=$'\t' read -r DB_HOST DB_PORT DB_USER DB_PASS MAIN_DB <<<"$parsed"
    if [[ ! "$MAIN_DB" =~ ^yaji_p2_drill_[a-z0-9_]+$ ]]; then
      say "FAIL  ISOLATION_REQUIRED：外部库名必须匹配 ^yaji_p2_drill_[a-z0-9_]+$（当前 ${MAIN_DB}）"
      exit 2
    fi
    case "$MAIN_DB" in
      yaji|yaji_dev|yaji_development|yaji_p1*|yaji_prod*)
        say "FAIL  ISOLATION_REQUIRED：拒绝开发/共享库名 ${MAIN_DB}"
        exit 2
        ;;
    esac
    PSQL_MODE="local"
    if ! command -v psql >/dev/null 2>&1; then
      say "FAIL  外部隔离库模式需要本机 psql"
      exit 2
    fi
    say "使用显式外部隔离库：${MAIN_DB}（host=${DB_HOST} port=${DB_PORT}，不删除库）"
    return 0
  fi

  require_cmd docker
  if ! docker info >/dev/null 2>&1; then
    say "BLOCKED  DOCKER_UNAVAILABLE：无法连接 docker daemon，迁移演练需要一次性隔离 PostgreSQL"
    blocked_item "docker" "docker daemon 不可用"
    exit 3
  fi
  local suffix project
  suffix="$(random_hex)"
  project="yaji-p2-drill-${suffix}"
  if docker ps -a --format '{{.Names}}' | grep -qx "${project}-pg"; then
    say "FAIL  隔离容器名冲突：${project}-pg"
    exit 2
  fi
  NETWORK="${project}-net"
  PG_CONTAINER="${project}-pg"
  MAIN_DB="yaji_p2_drill_${suffix}"
  DB_PASS="$(random_secret)"
  docker network create "$NETWORK" >>"$RUN_LOG" 2>&1 || {
    say "FAIL  创建一次性隔离网络失败：$NETWORK"
    exit 2
  }
  docker run -d --name "$PG_CONTAINER" --network "$NETWORK" \
    -e POSTGRES_USER="$DB_USER" -e POSTGRES_PASSWORD="$DB_PASS" -e POSTGRES_DB="$MAIN_DB" \
    -p 127.0.0.1::5432 "$PG_IMAGE" >>"$RUN_LOG" 2>&1 || {
    say "FAIL  启动一次性隔离 PostgreSQL 失败（image=${PG_IMAGE}）"
    exit 2
  }
  DB_PORT=""
  for _ in $(seq 1 120); do
    DB_PORT="$(docker port "$PG_CONTAINER" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$DB_PORT" ]] || { sleep 1; continue; }
    if docker exec "$PG_CONTAINER" pg_isready -U "$DB_USER" -d "$MAIN_DB" >/dev/null 2>&1; then break; fi
    sleep 1
  done
  [[ -n "$DB_PORT" ]] || { say "FAIL  隔离 PostgreSQL 端口未就绪"; docker logs "$PG_CONTAINER" >>"$RUN_LOG" 2>&1; exit 2; }
  # postgres 镜像 init 阶段会先起临时 server（pg_isready 可能通过但 POSTGRES_DB 尚未创建），
  # 必须等到能在目标库执行 select 1 才视为就绪。
  local db_ready=0
  for _ in $(seq 1 240); do
    if docker exec "$PG_CONTAINER" psql -U "$DB_USER" -d "$MAIN_DB" -tAc 'select 1' >/dev/null 2>&1; then
      db_ready=1
      break
    fi
    sleep 1
  done
  if [[ "$db_ready" != "1" ]]; then
    say "FAIL  隔离 PostgreSQL 未就绪（目标库 ${MAIN_DB} 不可连接）"
    docker logs "$PG_CONTAINER" >>"$RUN_LOG" 2>&1
    exit 2
  fi
  if command -v psql >/dev/null 2>&1; then PSQL_MODE="local"; else PSQL_MODE="docker"; fi
  # postgres 镜像在 init 完成后可能重启进程：pg_isready 通过后仍需确认 TCP 连接
  # 真正可用，避免紧接着的 psql 撞上 "server closed the connection unexpectedly"。
  local ready=0
  for _ in $(seq 1 120); do
    if psql_admin -tAq -c 'select 1' >/dev/null 2>&1; then ready=1; break; fi
    sleep 0.5
  done
  [[ "$ready" == "1" ]] || { say "FAIL  隔离 PostgreSQL TCP 未就绪"; docker logs "$PG_CONTAINER" >>"$RUN_LOG" 2>&1; exit 2; }
  say "一次性隔离 PostgreSQL：container=${PG_CONTAINER} db=${MAIN_DB} port=${DB_PORT} psql=${PSQL_MODE}"
}

# ---------------------------------------------------------------------------
# 迁移文件 / fixture
# ---------------------------------------------------------------------------

migration_files_upto() { # <max version>：按数字前缀升序输出文件
  local max="$1" f v
  for f in "$MIGRATIONS_DIR"/*.sql; do
    [[ -e "$f" ]] || continue
    v="$(basename "$f" | cut -d_ -f1)"
    [[ "$v" =~ ^[0-9]+$ ]] || continue
    ((10#$v <= 10#$max)) && printf '%s\n' "$f"
  done | sort -t/ -k1
}

latest_migration_version() {
  local max=0 v
  for f in "$MIGRATIONS_DIR"/*.sql; do
    [[ -e "$f" ]] || continue
    v="$(basename "$f" | cut -d_ -f1)"
    [[ "$v" =~ ^[0-9]+$ ]] || continue
    ((10#$v > max)) && max=$((10#$v))
  done
  printf '%s' "$max"
}

# apply_migrations_upto <dbname> <max>：psql 逐文件事务应用并登记 schema_migrations。
apply_migrations_upto() {
  local db="$1" max="$2" f name version
  psql_db "$db" -q -c 'create table if not exists schema_migrations (
    version bigint primary key,
    name text not null,
    applied_at timestamptz not null default now()
  )' >>"$OUT/sql/migrate-base.log" 2>&1 || return 1
  while IFS= read -r f; do
    [[ -n "$f" ]] || continue
    name="$(basename "$f")"
    version="$(printf '%s' "$name" | cut -d_ -f1)"
    version=$((10#$version))
    if ! psql_db "$db" --single-transaction -q -f "$f" >>"$OUT/sql/migrate-base.log" 2>&1; then
      say "FAIL  应用迁移失败：${name}（详见 $OUT/sql/migrate-base.log）"
      return 1
    fi
    psql_db "$db" -q -c "insert into schema_migrations(version,name) values($version,'$name') on conflict (version) do nothing" >>"$OUT/sql/migrate-base.log" 2>&1 || return 1
  done < <(migration_files_upto "$max")
  return 0
}

# write_p1_fixtures：生成旧 feedback report fixture（0001→0012 的 P1 库状态）。
write_p1_fixtures() {
  local fixture_sql="$OUT/sql/fixtures.sql"
  python3 - "$fixture_sql" <<'PY'
import hashlib, json, sys

path = sys.argv[1]
created = "2026-11-20T08:00:00Z"
updated = "2026-11-21T09:30:00Z"
reports = [
    # id, status, title, expected, actual, environment, internal_reason, version
    ("fb_p2_open", "open", "举报标题-待处理", "预期A", "实际A", "环境A", "内部理由-待处理", "ver_p2_pub"),
    ("fb_p2_tracking", "tracking", "举报标题-处理中", "", "", "", "内部理由-处理中", "ver_p2_pub"),
    ("fb_p2_resolved", "resolved", "举报标题-已解决", "预期C", "实际C", "环境C", "内部理由-已解决", "ver_p2_pub"),
    ("fb_p2_dismissed", "dismissed", "举报标题-已驳回", "", "", "", "内部理由-已驳回", "ver_p2_priv"),
]
status_map = {"open": "open", "tracking": "reviewing", "resolved": "resolved", "dismissed": "dismissed"}
expected = []
for (fid, status, title, exp, act, env, reason, ver) in reports:
    migrated = "rpt_" + hashlib.md5(("feedback:" + fid).encode()).hexdigest()[:20]
    detail = "\n\n".join(x for x in (title, exp, act, env) if x)
    expected.append({
        "feedbackId": fid, "reportId": migrated, "status": status_map[status],
        "title": title, "detail": detail, "internalReason": reason,
        "versionId": ver, "createdAt": created, "updatedAt": updated,
    })

lines = []
lines.append("-- P2 迁移演练：P1 库旧 feedback(report) fixture；由 p2-migration-drill.sh 生成。")
lines.append("insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values")
lines.append(f"  ('usr_p2_owner','p2owner','P2 Owner','x','member','active','{created}','{created}'),")
lines.append(f"  ('usr_p2_reporter','p2reporter','P2 Reporter','x','member','active','{created}','{created}');")
lines.append("insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_enabled,issues_visibility,created_at,updated_at) values")
lines.append(f"  ('wk_p2_pub','usr_p2_owner','P2 公开作品','doc','p2-public','','public',false,false,'{{}}','','','',1,true,true,'public','{created}','{created}'),")
lines.append(f"  ('wk_p2_priv','usr_p2_owner','P2 私有作品','doc','p2-private','','private',false,false,'{{}}','','','',1,false,true,'internal','{created}','{created}');")
lines.append("insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at) values")
lines.append(f"  ('ver_p2_pub','wk_p2_pub','1.0.0','','published','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','passed','upload','本地上传','[]'::jsonb,'{created}'),")
lines.append(f"  ('ver_p2_priv','wk_p2_priv','1.0.0','','published','sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','passed','upload','本地上传','[]'::jsonb,'{created}');")
lines.append("insert into feedback(id,work_id,version_id,kind,reporter_id,title,expected,actual,environment,status,internal_reason,created_at,updated_at) values")
vals = []
for (fid, status, title, exp, act, env, reason, ver) in reports:
    wid = "wk_p2_pub" if ver == "ver_p2_pub" else "wk_p2_priv"
    vals.append(
        f"  ('{fid}','{wid}','{ver}','report','usr_p2_reporter','{title}',"
        f"'{exp}','{act}','{env}','{status}',{'NULL' if not reason else repr(reason).replace(chr(39)+chr(39), chr(39)+chr(39))},'{created}','{updated}')"
    )
lines.append(",\n".join(vals) + ";")
with open(path, "w", encoding="utf-8") as fh:
    fh.write("\n".join(lines) + "\n")
json.dump({"reports": expected, "count": len(expected)}, open(path + ".json", "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
  [[ $? -eq 0 ]] || { say "FAIL  生成 P1 fixture SQL 失败"; return 1; }
  psql_db "$1" -q -f "$fixture_sql" >>"$OUT/sql/fixtures.log" 2>&1
}

# ---------------------------------------------------------------------------
# 迁移后校验（live 与 self-verify 共用）
# ---------------------------------------------------------------------------

# fixture_expect：从 fixture JSON 读期望，设置全局 EXPECTED_COUNT/EXPECTED_ROWS。
load_fixture_expectations() {
  local json="$OUT/sql/fixtures.sql.json"
  EXPECTED_COUNT="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["count"])' "$json")"
  EXPECTED_ROWS="$(python3 - "$json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
for r in d["reports"]:
    print("\t".join([r["feedbackId"], r["reportId"], r["status"], r["internalReason"], r["versionId"]]))
PY
)"
}

# verify_post_migration <dbname>：对 0013 后状态逐条断言。返回非零=有 FAIL。
verify_post_migration() {
  local db="$1" start_fail="$FAIL" v c

  v="$(sql_scalar "$db" "select count(*) from schema_migrations where version=13")"
  check_eq "schema_migrations_13" "schema_migrations 记录 0013 且仅一条" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from schema_migrations where version>${CURRENT_HEAD}")"
  check_eq "schema_migrations_no_future" "schema_migrations 无 >${CURRENT_HEAD} 版本" "0" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.feedback') is null")"
  check_eq "feedback_dropped" "旧 feedback 表已删除" "t" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.reports') is not null")"
  check_eq "reports_table" "reports 表存在" "t" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.issues') is not null")"
  check_eq "issues_table" "issues 表存在" "t" "$v"

  local tables="issues issue_comments issue_labels issue_label_links issue_assignees issue_events reports notifications"
  local missing=""
  for c in $tables; do
    v="$(sql_scalar "$db" "select to_regclass('public.$c') is not null")"
    [[ "$v" == "t" ]] || missing="$missing $c"
  done
  if [[ -z "$missing" ]]; then pass_check "p2_tables" "0013 的 8 张表全部存在"; else fail_check "p2_tables" "0013 表缺失" "$missing"; fi

  v="$(sql_scalar "$db" "select count(*) from reports")"
  check_eq "reports_migrated_count" "report 行全部迁移（无丢失/无重复）" "$EXPECTED_COUNT" "$v"

  if [[ -n "${EXPECTED_ROWS:-}" ]]; then
    while IFS=$'\t' read -r fid rid status reason verid; do
      [[ -n "${rid:-}" ]] || continue
      v="$(sql_scalar "$db" "select count(*) from reports where id='$rid' and category='other' and status='$status' and work_id is not null and reporter_id is not null")"
      check_eq "report_row_${fid}" "旧 report ${fid} → ${rid} 分类/状态映射" "1" "$v"
      if [[ -n "${verid:-}" ]]; then
        v="$(sql_scalar "$db" "select count(*) from reports where id='$rid' and version_id='$verid'")"
        check_eq "report_version_${fid}" "version_id 保留（${fid}）" "1" "$v"
      fi
      if [[ -n "${reason:-}" ]]; then
        v="$(sql_scalar "$db" "select count(*) from reports where id='$rid' and internal_reason='$reason'")"
        check_eq "report_internal_${fid}" "internal_reason 保留（${fid}）" "1" "$v"
      fi
    done <<<"$EXPECTED_ROWS"
  fi

  v="$(sql_scalar "$db" "select count(*) from reports where category <> 'other'")"
  check_eq "report_category_other" "迁移分类默认 other" "0" "$v"

  # 合并 detail：title + expected/actual/environment（空格/换行不敏感）。
  v="$(sql_scalar "$db" "select count(*) from reports where id='rpt_'||substr(md5('feedback:fb_p2_open'),1,20) and position('举报标题-待处理' in detail)>0 and position('预期A' in detail)>0 and position('实际A' in detail)>0 and position('环境A' in detail)>0")"
  check_eq "report_detail_concat" "detail 合并 title/expected/actual/environment" "1" "$v"

  v="$(sql_scalar "$db" "select count(*) from reports where id='rpt_'||substr(md5('feedback:fb_p2_open'),1,20) and reporter_id='usr_p2_reporter' and work_id='wk_p2_pub' and created_at='2026-11-20T08:00:00Z'::timestamptz and updated_at='2026-11-21T09:30:00Z'::timestamptz")"
  check_eq "report_meta_preserved" "reporter/work/createdAt/updatedAt 保留" "1" "$v"

  # 索引/约束/触发器（契约 §1.2）。
  v="$(sql_scalar "$db" "select count(*) from pg_indexes where schemaname='public' and indexname in ('reports_status_created_idx','reports_work_created_idx','reports_reporter_created_idx','notifications_user_created_idx','issues_work_state_number_idx')")"
  check_eq "p2_indexes" "关键索引存在（5/5）" "5" "$v"
  v="$(sql_scalar "$db" "select count(*) from pg_indexes where schemaname='public' and indexname='notifications_user_dedupe_idx'")"
  check_eq "notification_dedupe_index" "notifications 去重唯一索引存在" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from pg_constraint where conname='works_issues_visibility_check'")"
  check_eq "works_visibility_constraint" "works_issues_visibility_check 约束存在" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from pg_trigger where tgname in ('works_issues_visibility_trg','issues_visibility_trg') and not tgisinternal")"
  check_eq "p2_triggers" "works/issues 可见性触发器存在（2/2）" "2" "$v"

  # DB 兜底：私有作品不能插入公开 Issue（触发器 raise 23514）。
  local out rc
  out="$(psql_db "$db" -c "insert into issues(id,work_id,number,author_id,title,visibility,created_at,updated_at) values ('iss_guard','wk_p2_priv',1,'usr_p2_owner','guard','public',now(),now())" 2>&1)"
  rc=$?
  if [[ "$rc" -ne 0 && "$out" == *"private work cannot have public issues"* ]]; then
    pass_check "private_public_issue_guard" "私有作品公开 Issue 被 DB 触发器拒绝"
  else
    fail_check "private_public_issue_guard" "私有作品公开 Issue 未被拒绝" "exit=$rc out=$(printf '%s' "$out" | tail -1)"
  fi

  # 转私强制 issues_visibility=internal。
  psql_db "$db" -q -c "update works set visibility='private' where id='wk_p2_pub'" >>"$OUT/sql/psql.log" 2>&1
  v="$(sql_scalar "$db" "select issues_visibility from works where id='wk_p2_pub'")"
  check_eq "privatize_forces_internal" "公开作品转私后 issues_visibility 强制 internal" "internal" "$v"
  psql_db "$db" -q -c "update works set visibility='public' where id='wk_p2_pub'" >>"$OUT/sql/psql.log" 2>&1

  # soft-delete/hidden 等 P2 列存在（防止 0013 半实现）。
  v="$(sql_scalar "$db" "select count(*) from information_schema.columns where table_name='issues' and column_name in ('hidden_at','deleted_at','state_reason','locked','version_context_id','fixed_version_id')")"
  check_eq "issues_columns" "issues 关键列存在（6/6）" "6" "$v"
  v="$(sql_scalar "$db" "select count(*) from information_schema.columns where table_name='notifications' and column_name in ('type','work_id','issue_id','actor_id','payload','dedupe_key','read_at')")"
  check_eq "notifications_columns" "notifications 关键列存在（7/7）" "7" "$v"
  v="$(sql_scalar "$db" "select count(*) from information_schema.columns where table_name='reports' and column_name in ('category','detail','status','internal_reason','resolution','handled_by','handled_at')")"
  check_eq "reports_columns" "reports 关键列存在（7/7）" "7" "$v"

  [[ "$FAIL" -eq "$start_fail" ]]
}

# run_migrator <dbname> <logfile>：用真实 Go 迁移器（yaji-admin status）应用待执行迁移。
run_migrator() {
  local db="$1" log="$2" secret
  secret="$(random_secret)"
  (
    cd "$ROOT/backend" || exit 1
    env YAJI_DATABASE_URL="$(db_url "$db")" \
        YAJI_SESSION_SECRET="$secret" \
        YAJI_S3_ACCESS_KEY="drill" \
        YAJI_S3_SECRET_KEY="drill" \
        YAJI_INSTANCE_ID="yaji-p2-drill" \
        go run ./cmd/yaji-admin status
  ) >"$log" 2>&1
}

# ---------------------------------------------------------------------------
# live 场景
# ---------------------------------------------------------------------------

scenario_base_p1_db() {
  section "S1 P1 库（0001→0012 + 旧 report fixture）→ 0013"
  local db="${MAIN_DB}"
  create_database "$db" || { fail_check "s1_create_db" "创建隔离库失败" "$db"; return; }
  if ! apply_migrations_upto "$db" 12; then
    fail_check "s1_base_migrations" "0001→0012 应用失败（见 sql/migrate-base.log）"
    return
  fi
  pass_check "s1_base_migrations" "0001→0012 在隔离库应用成功"
  if ! write_p1_fixtures "$db"; then
    fail_check "s1_fixture_write" "旧 report fixture 写入失败"
    return
  fi
  local before
  before="$(sql_scalar "$db" "select count(*) from feedback where kind='report'")"
  check_eq "s1_fixture_reports" "旧 feedback(report) fixture 行数" "4" "$before"
  pass_check "s1_fixture_write" "P1 旧库 fixture 写入成功（4 条 report）"
  load_fixture_expectations

  local miglog="$OUT/sql/migrate-0013.log"
  if run_migrator "$db" "$miglog"; then
    pass_check "s1_migrator_0013" "真实迁移器应用 0013 成功"
  else
    fail_check "s1_migrator_0013" "真实迁移器应用 0013 失败" "见 sql/migrate-0013.log"
    return
  fi
  verify_post_migration "$db"

  # 幂等重跑。
  local count_before count_after mig_before mig_after
  count_before="$(sql_scalar "$db" "select count(*) from reports")"
  mig_before="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  if run_migrator "$db" "$OUT/sql/migrate-0013-rerun.log"; then
    pass_check "s1_idempotent_rerun" "迁移器重复执行成功（幂等）"
  else
    fail_check "s1_idempotent_rerun" "迁移器重复执行失败" "见 sql/migrate-0013-rerun.log"
  fi
  count_after="$(sql_scalar "$db" "select count(*) from reports")"
  mig_after="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  check_eq "s1_rerun_no_dup_reports" "重跑不重复迁移 report" "$count_before" "$count_after"
  check_eq "s1_rerun_no_new_migration" "重跑不新增 schema_migrations" "$mig_before" "$mig_after"
}

scenario_empty_db() {
  section "S4 空库 0001→${CURRENT_HEAD}（真实迁移器一次跑完）"
  local db="${MAIN_DB}_empty" miglog="$OUT/sql/migrate-empty.log"
  create_database "$db" || { fail_check "s4_create_db" "创建空库失败" "$db"; return; }
  local tables_before
  tables_before="$(sql_scalar "$db" "select count(*) from information_schema.tables where table_schema='public'")"
  check_eq "s4_really_empty" "空库初始无业务表" "0" "$tables_before"
  if run_migrator "$db" "$miglog"; then
    pass_check "s4_migrator_all" "空库 0001→${CURRENT_HEAD} 迁移成功"
  else
    fail_check "s4_migrator_all" "空库 0001→${CURRENT_HEAD} 迁移失败" "见 sql/migrate-empty.log"
    return
  fi
  local v
  v="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  check_eq "s4_migration_count" "空库迁移到 ${CURRENT_HEAD}（${MIGRATION_COUNT} 个版本）" "${MIGRATION_COUNT}" "$v"
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "s4_max_version" "最高迁移版本为 ${CURRENT_HEAD}" "${CURRENT_HEAD}" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.feedback') is null")"
  check_eq "s4_feedback_absent" "空库无 feedback 表" "t" "$v"
  v="$(sql_scalar "$db" "select count(*) from information_schema.tables where table_schema='public' and table_name in ('issues','issue_comments','issue_labels','issue_label_links','issue_assignees','issue_events','reports','notifications')")"
  check_eq "s4_p2_tables" "空库 P2 表全部创建" "8" "$v"
  v="$(sql_scalar "$db" "select count(*) from reports")"
  check_eq "s4_no_legacy_rows" "空库 reports 无历史行" "0" "$v"
}

scenario_backup_restore() {
  section "S5 备份恢复（pg_dump → pg_restore 到独立库）"
  local src="$MAIN_DB" dst="${MAIN_DB}_restore"
  local dump="$OUT/sql/postgres.dump"
  # S5 不只验证表存在：写入 Issue/评论/通知/软删与 fixedVersion 状态后，
  # 恢复库必须逐项保留，避免“备份可执行但 P2 核心数据未验证”。
  psql_db "$src" -q -c "insert into issues(id,work_id,number,author_id,title,body,state,state_reason,visibility,fixed_version_id,closed_at,created_at,updated_at)
    values ('iss_p2_backup','wk_p2_pub',99,'usr_p2_owner','备份 Issue','正文','closed','completed','public','ver_p2_pub',now(),now(),now())
    on conflict (id) do nothing;
    insert into issue_comments(id,issue_id,author_id,body,created_at,deleted_at)
    values ('cmt_p2_backup','iss_p2_backup','usr_p2_reporter','备份评论',now(),now())
    on conflict (id) do nothing;
    insert into notifications(id,user_id,type,work_id,issue_id,payload,dedupe_key,created_at)
    values ('ntf_p2_backup','usr_p2_owner','issue_opened','wk_p2_pub','iss_p2_backup','{\"title\":\"备份 Issue\"}','s5-backup',now())
    on conflict (id) do nothing;" >>"$OUT/sql/psql.log" 2>&1 || { fail_check "s5_fixture_write" "写入备份夹具失败"; return; }

  if pg_dump_cmd "$src" "$dump"; then
    pass_check "s5_dump" "pg_dump -Fc 备份成功" "$(wc -c <"$dump" | tr -d ' ') bytes"
  else
    fail_check "s5_dump" "pg_dump 备份失败"
    return
  fi
  create_database "$dst" || { fail_check "s5_create_restore_db" "创建恢复库失败" "$dst"; return; }
  if pg_restore_cmd "$dst" "$dump"; then
    pass_check "s5_restore" "pg_restore 到独立库成功"
  else
    fail_check "s5_restore" "pg_restore 失败"
    return
  fi
  local v
  v="$(sql_scalar "$dst" "select count(*) from reports")"
  check_eq "s5_reports_count" "恢复后 reports 行数一致" "$EXPECTED_COUNT" "$v"
  v="$(sql_scalar "$dst" "select to_regclass('public.feedback') is null")"
  check_eq "s5_feedback_absent" "恢复后无 feedback 表" "t" "$v"
  v="$(sql_scalar "$dst" "select count(*) from schema_migrations where version=13")"
  check_eq "s5_migration13" "恢复后 schema_migrations 含 0013" "1" "$v"
  if run_migrator "$dst" "$OUT/sql/migrate-restored.log"; then
    pass_check "s5_migrator_readable" "恢复库可被真实迁移器读取（幂等无待执行）"
  else
    fail_check "s5_migrator_readable" "恢复库迁移器读取失败" "见 sql/migrate-restored.log"
  fi
  v="$(sql_scalar "$dst" "select count(*) from users where username in ('p2owner','p2reporter')")"
  check_eq "s5_users_readable" "恢复库用户数据可读" "2" "$v"
  v="$(sql_scalar "$dst" "select count(*) from issues where id='iss_p2_backup' and work_id='wk_p2_pub' and number=99 and author_id='usr_p2_owner' and state='closed' and state_reason='completed' and fixed_version_id='ver_p2_pub' and visibility='public' and closed_at is not null")"
  check_eq "s5_issue_restored" "恢复后合法闭环 Issue/fixedVersion 状态保留" "1" "$v"
  v="$(sql_scalar "$dst" "select count(*) from issue_comments where id='cmt_p2_backup' and deleted_at is not null")"
  check_eq "s5_comment_restored" "恢复后软删评论保留" "1" "$v"
  v="$(sql_scalar "$dst" "select count(*) from notifications where id='ntf_p2_backup' and issue_id='iss_p2_backup' and payload->>'title'='备份 Issue'")"
  check_eq "s5_notification_restored" "恢复后通知 payload 保留" "1" "$v"
}

# 备份/恢复优先使用隔离容器内的 pg_dump/pg_restore（与服务端同版本，避免
# 客户端 18 写入的 "SET transaction_timeout" 在 PG16 服务端失败）。
pg_dump_cmd() { # <dbname> <outfile>
  local db="$1" out="$2"
  if [[ -n "$PG_CONTAINER" ]]; then
    docker exec "$PG_CONTAINER" pg_dump -U "$DB_USER" -Fc -d "$db" >"$out" 2>>"$OUT/sql/pg_dump.err"
  else
    PGPASSWORD="$DB_PASS" pg_dump -Fc -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$db" -f "$out" 2>>"$OUT/sql/pg_dump.err"
  fi
}

pg_restore_cmd() {
  local db="$1" dump="$2"
  local rc=0
  if [[ -n "$PG_CONTAINER" ]]; then
    docker exec -i "$PG_CONTAINER" pg_restore -U "$DB_USER" --no-owner --no-privileges -d "$db" <"$dump" 2>>"$OUT/sql/pg_restore.err" || rc=$?
  else
    PGPASSWORD="$DB_PASS" pg_restore --no-owner --no-privileges -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$db" "$dump" 2>>"$OUT/sql/pg_restore.err" || rc=$?
  fi
  [[ "$rc" -eq 0 ]] && return 0
  # 外部隔离库回退：SQL 文本恢复并过滤客户端版本独有的 SET（不改变数据语义）。
  if grep -q 'transaction_timeout' "$OUT/sql/pg_restore.err" 2>/dev/null; then
    local tmp_sql="$OUT/sql/restore-filtered.sql"
    if [[ -n "$PG_CONTAINER" ]]; then
      docker exec -i "$PG_CONTAINER" pg_restore -U "$DB_USER" --no-owner --no-privileges -f - <"$dump" >"$tmp_sql" 2>>"$OUT/sql/pg_restore.err" || true
    else
      pg_restore --no-owner --no-privileges -f "$tmp_sql" "$dump" 2>>"$OUT/sql/pg_restore.err" || true
    fi
    grep -v -E "^SET .*transaction_timeout" "$tmp_sql" >"${tmp_sql}.clean" || true
    psql_db "$db" -q -f "${tmp_sql}.clean" >>"$OUT/sql/pg_restore.err" 2>&1 && return 0
  fi
  return "$rc"
}

scenario_failure_rollback() {
  section "S6 0013 失败整体回滚（预置冲突对象）"
  local db="${MAIN_DB}_fail" miglog="$OUT/sql/migrate-fail.log"
  create_database "$db" || { fail_check "s6_create_db" "创建失败演练库失败" "$db"; return; }
  if ! apply_migrations_upto "$db" 12; then
    fail_check "s6_base_migrations" "0001→0012 应用失败"
    return
  fi
  if ! write_p1_fixtures "$db"; then
    fail_check "s6_fixture_write" "失败演练 fixture 写入失败"
    return
  fi
  # 冲突对象：预先存在的 reports 表列不匹配 → 0013 的 create index 失败 → 整支事务回滚。
  psql_db "$db" -q -c "create table reports(id text primary key, marker text)" >>"$OUT/sql/psql.log" 2>&1 || {
    fail_check "s6_conflict_object" "预置冲突 reports 表失败"
    return
  }
  local rc=0 out
  out="$(run_migrator "$db" "$miglog")" || rc=$?
  if [[ "$rc" -ne 0 ]]; then
    pass_check "s6_failure_nonzero" "0013 失败时迁移器非零退出（rc=${rc}）"
  else
    fail_check "s6_failure_nonzero" "0013 应失败却成功（迁移器 rc=0）"
  fi
  local v
  v="$(sql_scalar "$db" "select count(*) from schema_migrations where version=13")"
  check_eq "s6_no_partial_13" "失败后 schema_migrations 无 0013（事务回滚）" "0" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.feedback') is not null")"
  check_eq "s6_feedback_retained" "失败后旧 feedback 表仍存在（未半删）" "t" "$v"
  v="$(sql_scalar "$db" "select to_regclass('public.issues') is null")"
  check_eq "s6_no_partial_issues" "失败后 issues 表未半建" "t" "$v"
  v="$(sql_scalar "$db" "select count(*) from feedback where kind='report'")"
  check_eq "s6_fixture_intact" "失败后 report fixture 未丢失" "4" "$v"
}

# ---------------------------------------------------------------------------
# self-check / self-verify
# ---------------------------------------------------------------------------

self_check() {
  section "自检（不连接实例/数据库）"
  local self_rc=0
  if bash -n "$0"; then pass_check "self_bash_n" "本脚本 bash -n 语法检查"; else fail_check "self_bash_n" "本脚本语法检查失败"; self_rc=1; fi
  local other
  for other in p2-e2e.sh p2-mirror-e2e.sh p2-negative-controls.sh; do
    if [[ -f "$ROOT/scripts/$other" ]]; then
      if bash -n "$ROOT/scripts/$other"; then pass_check "self_bash_n_${other}" "$other 语法检查"; else fail_check "self_bash_n_${other}" "$other 语法检查失败"; self_rc=1; fi
    else
      skip_check "self_bash_n_${other}" "$other 不存在（由同批 QA 脚本提供）"
    fi
  done
  if command -v shellcheck >/dev/null 2>&1; then
    if shellcheck -S error "$0"; then pass_check "self_shellcheck" "shellcheck -S error"; else fail_check "self_shellcheck" "shellcheck 报错"; self_rc=1; fi
  else
    skip_check "self_shellcheck" "shellcheck 未安装（不阻断）"
  fi
  require_cmd docker >/dev/null 2>&1 && pass_check "self_docker" "docker 可用" || { skip_check "self_docker" "docker 不可用（live 无法运行）"; }
  if command -v psql >/dev/null 2>&1; then pass_check "self_psql" "本机 psql 可用"; else skip_check "self_psql" "本机 psql 不可用（live 将使用 docker exec）"; fi
  if command -v pg_dump >/dev/null 2>&1; then pass_check "self_pg_dump" "本机 pg_dump 可用"; else skip_check "self_pg_dump" "本机 pg_dump 不可用（live 将使用 docker exec）"; fi

  local f count=0
  while IFS= read -r f; do count=$((count + 1)); done < <(migration_files_upto 12)
  if [[ "$count" -ge 12 ]]; then pass_check "self_p1_migrations" "P1 迁移 0001→0012 文件齐全（$count 个）"; else fail_check "self_p1_migrations" "P1 迁移文件不足（$count < 12）"; self_rc=1; fi
  local latest; latest="$(latest_migration_version)"
  if [[ "$latest" -ge 13 ]]; then
    pass_check "self_0013_present" "0013 迁移文件存在（latest=${latest}）"
  else
    blocked_item "0013" "backend/migrations/0013_*.sql 不存在（task-2 尚未合并）；live 迁移演练无法执行，--self-verify 仍可运行"
    self_rc=0
  fi
  if command -v go >/dev/null 2>&1; then
    if (cd "$ROOT/backend" && go list ./cmd/yaji-admin >/dev/null 2>&1); then
      pass_check "self_migrator_buildable" "真实迁移器 cmd/yaji-admin 可构建"
    else
      blocked_item "migrator" "backend 当前不可构建（跨 owner 实现中或未合并）；live 迁移演练需可构建"
    fi
  else
    blocked_item "go" "缺少 go，无法运行真实迁移器"
  fi
  return "$self_rc"
}

# run_injected_verify <logfile>：运行迁移后校验（预期失败），把其 PASS/FAIL 计数
# 快照后还原（注入失败是“期望的失败”，不能计入门禁最终失败），返回校验函数 rc，
# 把校验实际报出的 FAIL IDs 放入 INJECTED_IDS。
run_injected_verify() {
  local log="$1"
  local saved_fail="$FAIL" saved_pass="$PASS" saved_skip="$SKIP" saved_total="$CHECK_TOTAL"
  local -a saved_fail_ids=() saved_pass_ids=()
  ((${#FAIL_IDS[@]} > 0)) && saved_fail_ids=("${FAIL_IDS[@]}")
  ((${#PASS_IDS[@]} > 0)) && saved_pass_ids=("${PASS_IDS[@]}")
  verify_post_migration "$1" >"$log" 2>&1
  local rc=$?
  INJECTED_IDS="${FAIL_IDS[*]:-}"
  FAIL="$saved_fail"
  PASS="$saved_pass"
  SKIP="$saved_skip"
  CHECK_TOTAL="$saved_total"
  FAIL_IDS=()
  ((${#saved_fail_ids[@]} > 0)) && FAIL_IDS=("${saved_fail_ids[@]}")
  PASS_IDS=()
  ((${#saved_pass_ids[@]} > 0)) && PASS_IDS=("${saved_pass_ids[@]}")
  return "$rc"
}

self_verify() {
  section "负控自检（证明迁移漏 drop/漏迁移会被判失败）"
  if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
    say "BLOCKED  DOCKER_UNAVAILABLE：self-verify 需要一次性隔离 PostgreSQL"
    blocked_item "docker" "docker daemon 不可用"
    exit 3
  fi
  start_isolated_pg
  local db="${MAIN_DB}_sv"
  create_database "$db" || { fail_check "sv_create_db" "self-verify 隔离库创建失败"; return 1; }
  apply_migrations_upto "$db" 12 || { fail_check "sv_base_migrations" "0001→0012 应用失败"; return 1; }
  write_p1_fixtures "$db" || { fail_check "sv_fixture" "fixture 写入失败"; return 1; }
  load_fixture_expectations
  local rc=0 detected="" log="$OUT/sql/selfverify.log"
  : >"$log"

  # 注入 1：迁移完全未执行（feedback 未 drop、reports 未建）→ 校验必须失败。
  run_injected_verify "$log" || rc=$?
  detected=" ${INJECTED_IDS:-} "
  if [[ "$rc" -ne 0 ]]; then
    pass_check "sv_detects_unmigrated" "未执行 0013 时迁移后校验被判失败（rc=${rc}）"
  else
    fail_check "sv_detects_unmigrated" "未执行 0013 时迁移后校验竟通过（负控失效）"
  fi
  if [[ "$detected" == *" feedback_dropped "* ]]; then
    pass_check "sv_detects_missing_drop" "检出 feedback 未删除（迁移漏 drop）"
  else
    fail_check "sv_detects_missing_drop" "未检出 feedback 未删除（实际失败项：${detected}）"
  fi
  if [[ "$detected" == *" reports_table "* ]]; then
    pass_check "sv_detects_missing_reports" "检出 reports 表未创建"
  else
    fail_check "sv_detects_missing_reports" "未检出 reports 表缺失"
  fi
  if [[ "$detected" == *" reports_migrated_count "* ]]; then
    pass_check "sv_detects_missing_rows" "检出 report 行未迁移（计数不符）"
  else
    fail_check "sv_detects_missing_rows" "未检出 report 行缺失"
  fi
  if [[ "$detected" == *" schema_migrations_13 "* ]]; then
    pass_check "sv_detects_missing_migration_record" "检出 schema_migrations 未记录 0013"
  else
    fail_check "sv_detects_missing_migration_record" "未检出迁移记录缺失"
  fi

  # 注入 2：手工造 reports 表但保留 feedback → 仍须失败（漏 drop）。
  psql_db "$db" -q -c "create table reports(id text primary key, work_id text, version_id text, reporter_id text, category text, detail text, status text, internal_reason text, resolution text, handled_by text, handled_at timestamptz, created_at timestamptz, updated_at timestamptz)" >>"$log" 2>&1
  rc=0
  run_injected_verify "$log" || rc=$?
  detected=" ${INJECTED_IDS:-} "
  if [[ "$rc" -ne 0 && "$detected" == *" feedback_dropped "* ]]; then
    pass_check "sv_detects_feedback_retained" "reports 已建但 feedback 未 drop 仍被判失败"
  else
    fail_check "sv_detects_feedback_retained" "reports 已建后未检出 feedback 残留（rc=${rc}）"
  fi

  # 注入 3：错误状态映射必须被检出（tracking→reviewing）。
  psql_db "$db" -q -c "update reports set status='open' where id='rpt_'||substr(md5('feedback:fb_p2_tracking'),1,20)" >>"$log" 2>&1
  rc=0
  run_injected_verify "$log" || rc=$?
  detected=" ${INJECTED_IDS:-} "
  if [[ "$detected" == *" report_row_fb_p2_tracking "* ]]; then
    pass_check "sv_detects_status_mapping" "检出错误状态映射（tracking→reviewing 不符）"
  else
    fail_check "sv_detects_status_mapping" "未检出状态映射错误（实际失败项：${detected}）"
  fi

  # 注入 4：迁移漏建触发器/约束必须被检出（未迁移库没有 issues/触发器）。
  rc=0
  run_injected_verify "$log" || rc=$?
  detected=" ${INJECTED_IDS:-} "
  if [[ "$detected" == *" p2_triggers "* && "$detected" == *" private_public_issue_guard "* ]]; then
    pass_check "sv_detects_missing_trigger" "迁移漏建可见性触发器/DB 兜底被检出"
  else
    fail_check "sv_detects_missing_trigger" "未检出迁移漏建触发器/DB 兜底"
  fi

  if declare -F verify_post_migration >/dev/null 2>&1; then
    pass_check "sv_meta" "负控自身依赖的校验函数存在且可被注入失败"
  else
    fail_check "sv_meta" "校验函数缺失，负控无法工作"
  fi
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
  echo "startedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "gitBranch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "pgImage=$PG_IMAGE"
  echo "migrationsDir=$MIGRATIONS_DIR"
  echo "evidenceDir=$OUT"
  echo "psql=$(command -v psql || echo none)"
  echo "pgDump=$(command -v pg_dump || echo none)"
  echo "docker=$(command -v docker || echo none)"
  echo "go=$(command -v go || echo none)"
  echo "bootstrap=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
} >"$META"

say "雅集 P2 迁移演练（mode=${MODE}）"
say "证据目录：$OUT"

case "$MODE" in
  self-check)
    self_check
    say ""
    say "自检完成：PASS=$PASS FAIL=$FAIL SKIP=$SKIP BLOCKED=$BLOCKED"
    if [[ "${#BLOCK_ITEMS[@]}" -gt 0 ]]; then
      say "阻塞项（live 迁移演练需要实现合并后执行）："
      local_item=""
      for local_item in "${BLOCK_ITEMS[@]}"; do say "  - $local_item"; done
    fi
    [[ "$FAIL" -eq 0 ]] || exit 1
    exit 0
    ;;
  self-verify)
    self_verify
    say ""
    say "负控自检完成：PASS=${PASS} FAIL=${FAIL}（PASS 表示注入的“漏 drop/漏迁移”均被检出）"
    [[ "$FAIL" -eq 0 ]] || exit 1
    exit 0
    ;;
esac

# live：先做与 self-check 相同的前置检查（阻塞项直接退出 3）。
if ! command -v go >/dev/null 2>&1; then
  blocked_item "go" "缺少 go，无法运行真实迁移器"
  exit 3
fi
latest="$(latest_migration_version)"
if [[ "$latest" -lt 13 ]]; then
  blocked_item "0013" "backend/migrations/0013_*.sql 不存在（latest=${latest}）；实现合并后重跑"
  say "BLOCKED  0013 迁移文件不存在：live 演练无法执行。已记录 blocker，不会假 PASS。"
  exit 3
fi

start_isolated_pg
scenario_base_p1_db
scenario_empty_db
scenario_backup_restore
scenario_failure_rollback

section "汇总"
say "PASS=$PASS FAIL=$FAIL SKIP=$SKIP BLOCKED=$BLOCKED"
if [[ "$FAIL" -gt 0 ]]; then
  say "失败项：${FAIL_IDS[*]}"
  exit 1
fi
if [[ "$SKIP" -gt 0 ]]; then
  say "存在 SKIP：SKIP 不计为 PASS，迁移演练不完整。"
  exit 1
fi
say "迁移演练通过：P1→0013/空库/备份恢复/失败回滚全部真实断言通过。"
exit 0
