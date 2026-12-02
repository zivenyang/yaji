#!/usr/bin/env bash
# =============================================================================
# 用途：雅集 P4 迁移演练（0016 → head）——空库、P2/P3 存量升级、dry-run 零写、
#       失败整体回滚/可重试、幂等复跑与索引 EXPLAIN 证据。
#
# 场景（每个场景内部再拆 PASS/FAIL 断言；SKIP 不计为 PASS）：
#   S1  空库 0001→head（真实迁移器 yaji-admin status）：
#       16 个版本、0016 表/索引存在、每个迁移记录 checksum。
#   S2  P2/P3 存量库（0001→0015 + issues/reports/notifications/analytics fixture）
#       → 真实迁移器升级到 head：P2/P3 数据逐项保留，0016 只增。
#   S3  dry-run 零写：在 0015 库运行 yaji-admin migrate-plan -json：
#       输出 pending 0016 + 校验和/语句数；schema_migrations 不前进、0016 表不创建。
#   S4  失败整体回滚：预置同名缺列 retention_job_state 使 0016 失败 →
#       schema_migrations 不前进、P2 数据不丢；修复后重试成功（可重试）。
#   S5  幂等：迁移器重跑不新增记录；手工复跑 0016 SQL 不报错、种子行不重复。
#   S6  索引证据：EXPLAIN（enable_seqscan=off）确认保留清理/过期扫描能走 0016 索引；
#       审计清理复用已有 audit_created_idx。
#
# 用法：
#   bash scripts/migration-drill.sh                 # live：自建一次性隔离 PG 并演练
#   bash scripts/migration-drill.sh --dry-run       # 自检：依赖/迁移文件/脚本语法（不连库）
#   bash scripts/migration-drill.sh --self-check    # 同 --dry-run
#   bash scripts/migration-drill.sh --restore-guards # 离线恢复隔离预检负控（不连库；需 docker）
#   bash scripts/migration-drill.sh --help
#
# 环境变量：
#   YAJI_P4_EVIDENCE_ROOT  证据根目录，默认 docs/verification/p4
#   YAJI_P4_RUN_ID         证据子目录标签（默认 data-ops-<UTC>）
#   YAJI_DRILL_PG_IMAGE    PostgreSQL 镜像，默认 postgres:16-alpine
#   YAJI_DRILL_KEEP        1 = 保留容器/网络（默认清理；仅调试用）
#
# 隔离：默认自建一次性 docker 容器（随机端口/密码/库名 yaji_p4_drill_*），
#       结束 docker rm -fv；绝不连接 yaji 开发/共享库或现有卷。
# 证据：<out>/migration/{run.log,metadata.txt,result.txt,sql/*,plan.json,explain/*.txt}
#
# 退出码：0 通过；1 契约/演练失败；2 拒绝运行/前置不满足；4 用法错误。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_DRILL_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

SCRIPT_NAME="migration-drill.sh"
EVIDENCE_ROOT="${YAJI_P4_EVIDENCE_ROOT:-$ROOT/docs/verification/p4}"
RUN_LABEL="${YAJI_P4_RUN_ID:-data-ops-$(date -u +%Y%m%dT%H%M%SZ)}"
MIGRATIONS_DIR="$ROOT/backend/migrations"
PG_IMAGE="${YAJI_DRILL_PG_IMAGE:-postgres:16-alpine}"
KEEP="${YAJI_DRILL_KEEP:-0}"

MODE="live"
for arg in "$@"; do
  case "$arg" in
    --dry-run|--self-check) MODE="self-check" ;;
    --restore-guards) MODE="restore-guards" ;;
    --live) MODE="live" ;;
    -h|--help)
      sed -n '2,45p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      printf '未知参数：%s（--help 查看用法）\n' "$arg" >&2
      exit 4
      ;;
  esac
done

TAG="migration"
[[ "$MODE" == "restore-guards" ]] && TAG="restore-guards"
OUT="$EVIDENCE_ROOT/$RUN_LABEL/$TAG"
if [[ -e "$OUT" ]]; then
  printf 'FAIL  证据目录已存在，拒绝复用：%s\n' "$OUT" >&2
  exit 2
fi
mkdir -p "$OUT/explain" "$OUT/sql" 2>/dev/null || {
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
FINISHED=0
CLEANUP_FAIL=0

say() { printf '%s\n' "$*" | tee -a "$RUN_LOG"; }
section() { say ""; say "== $* =="; }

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
  say "BLOCKED  $id  $reason"
}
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
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$RESULT"
}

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

finish() {
  local rc=$?
  set +e
  if [[ "$FINISHED" == "1" ]]; then return; fi
  FINISHED=1
  if ! cleanup_resources; then CLEANUP_FAIL=$((CLEANUP_FAIL + 1)); fi
  [[ "$CLEANUP_FAIL" -eq 0 ]] || rc=1
  local status
  case "$MODE" in
    self-check)
      if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-CHECK-PASS"; else status="SELF-CHECK-FAIL"; fi
      ;;
    *)
      case "$rc" in
        0) if [[ "$FAIL" -eq 0 && "$SKIP" -eq 0 && "$BLOCKED" -eq 0 ]]; then status="PASS"; else status="INCOMPLETE"; fi ;;
        2) status="REFUSED" ;;
        *) status="FAIL" ;;
      esac
      ;;
  esac
  write_result "$rc" "$status"
  {
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "pass=$PASS fail=$FAIL skip=$SKIP blocked=$BLOCKED checks=$CHECK_TOTAL"
    echo "result=$status"
  } >>"$META"
  if [[ "$rc" -eq 0 && "$MODE" == "live" && ( "$FAIL" -gt 0 || "$SKIP" -gt 0 || "$BLOCKED" -gt 0 ) ]]; then
    rc=1
  fi
  exit "$rc"
}
trap finish EXIT

# ---------------------------------------------------------------------------
# 工具
# ---------------------------------------------------------------------------
require_cmd() {
  command -v "$1" >/dev/null 2>&1 || { say "FAIL  PRECHECK_MISSING_TOOL：缺少命令 $1"; exit 2; }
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
PSQL_MODE=""

db_url() { printf 'postgres://%s:%s@%s:%s/%s?sslmode=disable' "$DB_USER" "$DB_PASS" "$DB_HOST" "$DB_PORT" "$1"; }
admin_url() { printf 'postgres://%s:%s@%s:%s/postgres?sslmode=disable' "$DB_USER" "$DB_PASS" "$DB_HOST" "$DB_PORT"; }

psql_db() {
  local db="$1"; shift
  if [[ "$PSQL_MODE" == "local" ]]; then
    psql "$(db_url "$db")" -v ON_ERROR_STOP=1 "$@"
  else
    docker exec -i "$PG_CONTAINER" psql -U "$DB_USER" -d "$db" -v ON_ERROR_STOP=1 "$@"
  fi
}
psql_admin() {
  if [[ "$PSQL_MODE" == "local" ]]; then
    psql "$(admin_url)" -v ON_ERROR_STOP=1 "$@"
  else
    docker exec -i "$PG_CONTAINER" psql -U "$DB_USER" -d postgres -v ON_ERROR_STOP=1 "$@"
  fi
}
sql_scalar() { psql_db "$1" -tAq -c "$2" 2>>"$OUT/sql/psql.err"; }

create_database() {
  local name="$1" attempt exists
  [[ "$name" =~ ^yaji_p4_drill_[a-z0-9_]+$ ]] || { say "FAIL  拒绝非演练库名：$name"; return 1; }
  [[ "$name" != "yaji" ]] || { say "FAIL  拒绝 yaji 库"; return 1; }
  for attempt in 1 2 3 4 5; do
    exists="$(psql_admin -tAq -c "select 1 from pg_database where datname='$name'" 2>>"$OUT/sql/psql.err" || true)"
    if [[ "$exists" == "1" ]]; then
      psql_admin -q -c "drop database \"$name\"" >>"$OUT/sql/psql.err" 2>&1 || { sleep 1; continue; }
    fi
    psql_admin -q -c "create database \"$name\"" >>"$OUT/sql/psql.err" 2>&1 && return 0
    sleep 1
  done
  return 1
}

latest_migration_version() {
  local max=0 v f
  for f in "$MIGRATIONS_DIR"/*.sql; do
    [[ -e "$f" ]] || continue
    v="$(basename "$f" | cut -d_ -f1)"
    [[ "$v" =~ ^[0-9]+$ ]] || continue
    ((10#$v > max)) && max=$((10#$v))
  done
  printf '%s' "$max"
}
migration_files_upto() {
  local max="$1" f v
  for f in "$MIGRATIONS_DIR"/*.sql; do
    [[ -e "$f" ]] || continue
    v="$(basename "$f" | cut -d_ -f1)"
    [[ "$v" =~ ^[0-9]+$ ]] || continue
    ((10#$v <= 10#$max)) && printf '%s\n' "$f"
  done | sort
}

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

run_migrator() { # <db> <log>：真实迁移器（yaji-admin status 会先迁移）
  local db="$1" log="$2" secret rc=0
  secret="$(random_secret)"
  (
    cd "$ROOT/backend" || exit 1
    env YAJI_DATABASE_URL="$(db_url "$db")" \
        YAJI_SESSION_SECRET="$secret" \
        YAJI_S3_ACCESS_KEY="drill" \
        YAJI_S3_SECRET_KEY="drill" \
        YAJI_INSTANCE_ID="yaji-p4-drill" \
        go run ./cmd/yaji-admin status
  ) >"$log" 2>&1 || rc=$?
  return "$rc"
}

run_plan() { # <db> <jsonfile> <log>
  local db="$1" json="$2" log="$3" secret rc=0
  secret="$(random_secret)"
  (
    cd "$ROOT/backend" || exit 1
    env YAJI_DATABASE_URL="$(db_url "$db")" \
        YAJI_SESSION_SECRET="$secret" \
        YAJI_S3_ACCESS_KEY="drill" \
        YAJI_S3_SECRET_KEY="drill" \
        YAJI_INSTANCE_ID="yaji-p4-drill" \
        go run ./cmd/yaji-admin migrate-plan -json
  ) >"$json" 2>"$log" || rc=$?
  return "$rc"
}

# ---------------------------------------------------------------------------
# 隔离 PostgreSQL
# ---------------------------------------------------------------------------
start_isolated_pg() {
  require_cmd docker
  docker info >/dev/null 2>&1 || { say "BLOCKED  DOCKER_UNAVAILABLE：无法连接 docker daemon"; blocked_item "docker" "docker daemon 不可用"; exit 2; }
  local suffix project
  suffix="$(random_hex)"
  project="yaji-p4-drill-${suffix}"
  [[ "$project" != "yaji" ]] || exit 2
  NETWORK="${project}-net"
  PG_CONTAINER="${project}-pg"
  MAIN_DB="yaji_p4_drill_${suffix}"
  DB_PASS="$(random_secret)"
  docker network create "$NETWORK" >>"$RUN_LOG" 2>&1 || { say "FAIL  创建隔离网络失败"; exit 2; }
  docker run -d --name "$PG_CONTAINER" --network "$NETWORK" \
    -e POSTGRES_USER="$DB_USER" -e POSTGRES_PASSWORD="$DB_PASS" -e POSTGRES_DB="$MAIN_DB" \
    -p 127.0.0.1::5432 "$PG_IMAGE" >>"$RUN_LOG" 2>&1 || { say "FAIL  启动隔离 PG 失败"; exit 2; }
  DB_PORT=""
  for _ in $(seq 1 120); do
    DB_PORT="$(docker port "$PG_CONTAINER" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$DB_PORT" ]] || { sleep 1; continue; }
    docker exec "$PG_CONTAINER" pg_isready -U "$DB_USER" -d "$MAIN_DB" >/dev/null 2>&1 && break
    sleep 1
  done
  [[ -n "$DB_PORT" ]] || { say "FAIL  隔离 PG 端口未就绪"; docker logs "$PG_CONTAINER" >>"$RUN_LOG" 2>&1; exit 2; }
  local db_ready=0
  for _ in $(seq 1 240); do
    docker exec "$PG_CONTAINER" psql -U "$DB_USER" -d "$MAIN_DB" -tAc 'select 1' >/dev/null 2>&1 && { db_ready=1; break; }
    sleep 1
  done
  [[ "$db_ready" == "1" ]] || { say "FAIL  隔离 PG 目标库不可连接"; exit 2; }
  if command -v psql >/dev/null 2>&1; then PSQL_MODE="local"; else PSQL_MODE="docker"; fi
  local ready=0
  for _ in $(seq 1 120); do
    psql_admin -tAq -c 'select 1' >/dev/null 2>&1 && { ready=1; break; }
    sleep 0.5
  done
  [[ "$ready" == "1" ]] || { say "FAIL  隔离 PG TCP 未就绪"; exit 2; }
  say "一次性隔离 PG：container=${PG_CONTAINER} db=${MAIN_DB} port=${DB_PORT} psql=${PSQL_MODE}"
}

# ---------------------------------------------------------------------------
# P2/P3 存量 fixture
# ---------------------------------------------------------------------------
write_p2p3_fixtures() {
  local db="$1" fixture="$OUT/sql/fixtures.sql"
  python3 - "$fixture" <<'PY'
import sys
path = sys.argv[1]
created = "2026-11-20T08:00:00Z"
updated = "2026-11-21T09:30:00Z"
day = "2026-11-20"
lines = []
lines.append("-- P4 迁移演练：P2/P3 存量 fixture（0001→0015 后写入；由 migration-drill.sh 生成）。")
lines.append("insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values")
lines.append(f"  ('usr_p4_owner','p4owner','P4 Owner','x','member','active','{created}','{created}'),")
lines.append(f"  ('usr_p4_reporter','p4reporter','P4 Reporter','x','member','active','{created}','{created}');")
lines.append("insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_enabled,issues_visibility,created_at,updated_at) values")
lines.append(f"  ('wk_p4_pub','usr_p4_owner','P4 公开作品','doc','p4-public','','public',false,false,'{{}}','','','',1,true,true,'public','{created}','{created}'),")
lines.append(f"  ('wk_p4_priv','usr_p4_owner','P4 私有作品','doc','p4-private','','private',false,false,'{{}}','','','',1,false,true,'internal','{created}','{created}');")
lines.append("insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,dist_sha256,manifest_sha256) values")
lines.append(f"  ('ver_p4_pub','wk_p4_pub','1.0.0','','published','sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','passed','upload','本地上传','[]'::jsonb,'{created}',null,null),")
lines.append(f"  ('ver_p4_priv','wk_p4_priv','1.0.0','','published','sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','passed','upload','本地上传','[]'::jsonb,'{created}',null,null);")
lines.append("insert into issues(id,work_id,number,author_id,title,body,state,state_reason,visibility,fixed_version_id,closed_at,created_at,updated_at) values")
lines.append(f"  ('iss_p4_fixture','wk_p4_pub',1,'usr_p4_owner','P4 Issue','正文','closed','completed','public','ver_p4_pub','{updated}','{created}','{updated}');")
lines.append("insert into issue_comments(id,issue_id,author_id,body,created_at,deleted_at) values")
lines.append(f"  ('cmt_p4_fixture','iss_p4_fixture','usr_p4_reporter','评论','{created}',null);")
lines.append("insert into reports(id,work_id,version_id,reporter_id,category,detail,status,internal_reason,created_at,updated_at) values")
lines.append(f"  ('rpt_p4_fixture','wk_p4_pub','ver_p4_pub','usr_p4_reporter','other','举报详情','open','内部理由','{created}','{updated}');")
lines.append("insert into notifications(id,user_id,type,work_id,issue_id,payload,dedupe_key,read_at,created_at) values")
lines.append(f"  ('ntf_p4_fixture','usr_p4_owner','issue_opened','wk_p4_pub','iss_p4_fixture','{{\"title\":\"P4 Issue\"}}','p4-fixture',null,'{created}');")
lines.append("insert into audit(id,operation_id,actor_type,action,target_type,target_id,result,meta,created_at) values")
lines.append(f"  ('aud_p4_fixture','op_p4_fixture','system','test.migration_fixture','work','wk_p4_pub','success','{{}}'::jsonb,'{created}');")
lines.append("insert into download_tickets(id,token_hash,work_id,version_id,user_id,expires_at,created_at,issued_visibility) values")
lines.append(f"  ('dl_p4_fixture','tok_dl_p4_fixture','wk_p4_pub','ver_p4_pub',null,'2026-12-31T00:00:00Z','{created}','public');")
lines.append("insert into preview_tickets(id,token_hash,work_id,version_id,user_id,expires_at,created_at,issued_visibility) values")
lines.append(f"  ('pv_p4_fixture','tok_pv_p4_fixture','wk_p4_pub','ver_p4_pub',null,'2026-12-31T00:00:00Z','{created}','public');")
lines.append("insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at) values")
lines.append(f"  ('up_p4_fixture','usr_p4_owner','p4.bin',4,'sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc','pending','tok_up_p4_fixture','tmp/uploads/up_p4_fixture/package','2026-12-31T00:00:00Z','{created}');")
lines.append("insert into analytics_events(id,work_id,version_id,event_type,visitor_key,actor_id,source,occurred_at) values")
lines.append(f"  ('evt_p4_view','wk_p4_pub','ver_p4_pub','work.view','visitor-p4',null,'feed','{created}'),")
lines.append(f"  ('evt_p4_install','wk_p4_pub','ver_p4_pub','version.install','visitor-p4',null,'download','{created}');")
lines.append("insert into analytics_seen(visitor_key,work_id,event_type,version_id,bucket_key,bucket_date) values")
lines.append(f"  ('visitor-p4','wk_p4_pub','work.view','ver_p4_pub','2026-11-20T08:00','{day}');")
lines.append("insert into work_stats_daily(work_id,day,views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments) values")
lines.append(f"  ('wk_p4_pub','{day}',10,4,2,3,3,1,5,2,1,2);")
lines.append("insert into work_version_stats_daily(work_id,version_id,day,views,installs,installers) values")
lines.append(f"  ('wk_p4_pub','ver_p4_pub','{day}',10,3,3);")
lines.append("insert into work_stats_baseline(work_id,views,installs,captured_at) values")
lines.append(f"  ('wk_p4_pub',7,2,'{created}') on conflict (work_id) do nothing;")
lines.append("insert into analytics_job_state(job,status,last_aggregated_day,last_run_at,last_success_at,last_error,detail) values")
lines.append(f"  ('aggregate','ok','{day}','{created}','{created}','','{{\"startedAt\":\"{created}\"}}')")
lines.append("on conflict (job) do update set status='ok', last_aggregated_day=excluded.last_aggregated_day, last_success_at=excluded.last_success_at;")
with open(path, "w", encoding="utf-8") as fh:
    fh.write("\n".join(lines) + "\n")
PY
  [[ $? -eq 0 ]] || { say "FAIL  生成 fixture 失败"; return 1; }
  psql_db "$db" -q -f "$fixture" >>"$OUT/sql/fixtures.log" 2>&1
}

# ---------------------------------------------------------------------------
# 迁移后校验（S2/S4 复用）
# ---------------------------------------------------------------------------
verify_legacy_upgrade() {
  local db="$1" start_fail="$FAIL" v
  v="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  check_eq "upgrade_migration_count" "存量库迁移后记录 16 个版本" "16" "$v"
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "upgrade_head" "迁移 head=16" "16" "$v"
  v="$(sql_scalar "$db" "select count(*) from schema_migrations where checksum is null or checksum=''")"
  check_eq "upgrade_checksums" "所有迁移记录都有 checksum（旧历史自动回填）" "0" "$v"
  v="$(sql_scalar "$db" "select to_regclass('retention_job_state') is not null")"
  check_eq "upgrade_retention_table" "0016 retention_job_state 已创建" "t" "$v"
  v="$(sql_scalar "$db" "select count(*) from retention_job_state")"
  check_eq "upgrade_retention_seed" "retention_job_state 种子 4 行" "4" "$v"

  # P2 数据完整。
  v="$(sql_scalar "$db" "select count(*) from issues where id='iss_p4_fixture' and state='closed' and state_reason='completed' and fixed_version_id='ver_p4_pub'")"
  check_eq "upgrade_p2_issue" "P2 Issue/fixedVersion/状态保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from issue_comments where id='cmt_p4_fixture'")"
  check_eq "upgrade_p2_comment" "P2 Issue 评论保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from reports where id='rpt_p4_fixture' and internal_reason='内部理由'")"
  check_eq "upgrade_p2_report" "P2 举报内部理由保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from notifications where id='ntf_p4_fixture' and payload->>'title'='P4 Issue'")"
  check_eq "upgrade_p2_notification" "P2 通知 payload 保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from audit where id='aud_p4_fixture'")"
  check_eq "upgrade_audit" "审计记录保留" "1" "$v"
  v=$(( $(sql_scalar "$db" "select count(*) from download_tickets where id='dl_p4_fixture'") + $(sql_scalar "$db" "select count(*) from preview_tickets where id='pv_p4_fixture'") ))
  check_eq "upgrade_tickets" "下载/预览票据保留" "2" "$v"
  v="$(sql_scalar "$db" "select count(*) from uploads where id='up_p4_fixture' and storage_key like 'tmp/uploads/%'")"
  check_eq "upgrade_upload" "上传会话与临时 key 保留" "1" "$v"

  # P3 数据完整。
  v="$(sql_scalar "$db" "select count(*) from analytics_events where id in ('evt_p4_view','evt_p4_install')")"
  check_eq "upgrade_p3_events" "P3 原始事件保留" "2" "$v"
  v="$(sql_scalar "$db" "select count(*) from work_stats_daily where work_id='wk_p4_pub' and day='2026-11-20' and views=10 and installers=3")"
  check_eq "upgrade_p3_daily" "P3 作品日聚合保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from work_version_stats_daily where work_id='wk_p4_pub' and version_id='ver_p4_pub'")"
  check_eq "upgrade_p3_version_daily" "P3 版本日聚合保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from work_stats_baseline where work_id='wk_p4_pub' and views=7 and installs=2")"
  check_eq "upgrade_p3_baseline" "P3 计数基线保留" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from analytics_job_state where job in ('aggregate','cleanup')")"
  check_eq "upgrade_p3_job_state" "P3 analytics job 状态保留" "2" "$v"

  # 0016 索引。
  v="$(sql_scalar "$db" "select count(*) from pg_indexes where schemaname='public' and indexname in ('uploads_expiry_idx','uploads_used_cleanup_idx','download_tickets_expiry_idx','preview_tickets_expiry_idx','notifications_created_idx')")"
  check_eq "upgrade_p4_indexes" "0016 过期扫描索引 5/5 存在" "5" "$v"

  # P2/P3 表计数快照（供备份对比与报告）。
  {
    echo "tableCounts.works=$(sql_scalar "$db" "select count(*) from works")"
    echo "tableCounts.workVersions=$(sql_scalar "$db" "select count(*) from work_versions")"
    echo "tableCounts.issues=$(sql_scalar "$db" "select count(*) from issues")"
    echo "tableCounts.reports=$(sql_scalar "$db" "select count(*) from reports")"
    echo "tableCounts.notifications=$(sql_scalar "$db" "select count(*) from notifications")"
    echo "tableCounts.workStatsDaily=$(sql_scalar "$db" "select count(*) from work_stats_daily")"
  } | tee -a "$META" "$RUN_LOG"

  [[ "$FAIL" -eq "$start_fail" ]]
}

# ---------------------------------------------------------------------------
# 场景
# ---------------------------------------------------------------------------
scenario_empty_db() {
  section "S1 空库 0001→head（真实迁移器一次跑完）"
  local db="${MAIN_DB}_empty" miglog="$OUT/sql/migrate-empty.log"
  create_database "$db" || { fail_check "s1_create_db" "创建空库失败" "$db"; return; }
  local tables_before
  tables_before="$(sql_scalar "$db" "select count(*) from information_schema.tables where table_schema='public'")"
  check_eq "s1_really_empty" "空库初始无业务表" "0" "$tables_before"
  if run_migrator "$db" "$miglog"; then
    pass_check "s1_migrator_all" "空库 0001→head 迁移成功"
  else
    fail_check "s1_migrator_all" "空库迁移失败" "见 sql/migrate-empty.log"
    return
  fi
  local v
  v="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  check_eq "s1_migration_count" "空库迁移记录 16 个版本" "16" "$v"
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "s1_head" "空库 head=16" "16" "$v"
  v="$(sql_scalar "$db" "select count(*) from schema_migrations where checksum is null or checksum=''")"
  check_eq "s1_checksums" "空库所有迁移记录都有 checksum" "0" "$v"
  v="$(sql_scalar "$db" "select count(*) from information_schema.tables where table_schema='public' and table_name='retention_job_state'")"
  check_eq "s1_retention_table" "空库创建 retention_job_state" "1" "$v"
  v="$(sql_scalar "$db" "select count(*) from retention_job_state")"
  check_eq "s1_retention_seed" "retention_job_state 种子 4 行" "4" "$v"
  v="$(sql_scalar "$db" "select count(*) from pg_indexes where schemaname='public' and indexname in ('uploads_expiry_idx','uploads_used_cleanup_idx','download_tickets_expiry_idx','preview_tickets_expiry_idx','notifications_created_idx')")"
  check_eq "s1_p4_indexes" "空库 0016 索引 5/5" "5" "$v"
}

scenario_legacy_upgrade() {
  section "S2 P2/P3 存量库（0001→0015 + fixture）→ head"
  local db="${MAIN_DB}_legacy" miglog="$OUT/sql/migrate-legacy.log"
  create_database "$db" || { fail_check "s2_create_db" "创建存量库失败" "$db"; return; }
  apply_migrations_upto "$db" 15 || { fail_check "s2_base_migrations" "0001→0015 应用失败"; return; }
  pass_check "s2_base_migrations" "0001→0015 在隔离库应用成功"
  write_p2p3_fixtures "$db" || { fail_check "s2_fixture" "P2/P3 fixture 写入失败"; return; }
  local v
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "s2_base_head" "存量库升级前 head=15" "15" "$v"
  v="$(sql_scalar "$db" "select to_regclass('retention_job_state') is null")"
  check_eq "s2_before_0016" "升级前无 0016 表（确认不是空跑）" "t" "$v"
  if run_migrator "$db" "$miglog"; then
    pass_check "s2_migrator_upgrade" "存量库升级到 head 成功"
  else
    fail_check "s2_migrator_upgrade" "存量库升级失败" "见 sql/migrate-legacy.log"
    return
  fi
  verify_legacy_upgrade "$db"
}

scenario_dry_run_zero_write() {
  section "S3 dry-run 零写（migrate-plan 只读）"
  local db="${MAIN_DB}_dryrun" plan="$OUT/plan.json" log="$OUT/sql/migrate-plan.log"
  create_database "$db" || { fail_check "s3_create_db" "创建 dry-run 库失败"; return; }
  apply_migrations_upto "$db" 15 || { fail_check "s3_base_migrations" "0001→0015 应用失败"; return; }
  local before_count before_head before_retention
  before_count="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  before_head="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  before_retention="$(sql_scalar "$db" "select to_regclass('retention_job_state') is null")"
  local rc=0
  run_plan "$db" "$plan" "$log" || rc=$?
  if [[ "$rc" -eq 0 ]]; then
    pass_check "s3_plan_exit" "migrate-plan 退出码 0（只读成功）"
  else
    fail_check "s3_plan_exit" "migrate-plan 非零" "rc=${rc}，见 sql/migrate-plan.log"
    return
  fi
  local after_count after_head after_retention
  after_count="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  after_head="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  after_retention="$(sql_scalar "$db" "select to_regclass('retention_job_state') is null")"
  check_eq "s3_no_new_migration" "dry-run 后 schema_migrations 不前进（count）" "$before_count" "$after_count"
  check_eq "s3_head_unchanged" "dry-run 后 head 仍为 15" "$before_head" "$after_head"
  check_eq "s3_no_0016_table" "dry-run 后 0016 表仍未创建（零写）" "$before_retention" "$after_retention"
  local parsed
  parsed="$(python3 - "$plan" <<'PY'
import json, sys
plan = json.load(open(sys.argv[1]))
pending = plan.get("pending") or []
assert pending and pending[0]["version"] == 16, f"pending={pending}"
assert pending[0]["name"] == "0016_p4_retention.sql", pending[0]["name"]
assert pending[0]["statements"] > 0, pending[0]
assert len(pending[0]["sha256"]) == 64, pending[0]["sha256"]
print(f"pending=1 version=16 statements={pending[0]['statements']} sha256={pending[0]['sha256']}")
print(f"upToDate={plan['upToDate']} appliedHead={plan['appliedHead']} unrecorded={len(plan.get('unrecordedChecksums') or [])}")
PY
)" || { fail_check "s3_plan_json" "迁移计划 JSON 不含预期 pending/校验和/语句数" "见 $plan"; return; }
  pass_check "s3_plan_json" "计划输出 pending 0016 + 校验和 + 预计语句数" "$(printf '%s' "$parsed" | head -1)"
  check_contains "s3_plan_unrecorded" "计划报告旧库 15 个未记录校验和（将回填）" "unrecorded=15" "$parsed"
}

scenario_failure_rollback() {
  section "S4 0016 失败整体回滚 + 修复后可重试"
  local db="${MAIN_DB}_fail" miglog="$OUT/sql/migrate-fail.log"
  create_database "$db" || { fail_check "s4_create_db" "创建失败演练库失败"; return; }
  apply_migrations_upto "$db" 15 || { fail_check "s4_base_migrations" "0001→0015 应用失败"; return; }
  write_p2p3_fixtures "$db" || { fail_check "s4_fixture" "P2/P3 fixture 写入失败"; return; }
  # 冲突对象：预置同名但缺 status/detail 列，0016 的 comment/insert 必然失败 → 整文件事务回滚。
  psql_db "$db" -q -c "create table retention_job_state(job text primary key)" >>"$OUT/sql/psql.err" 2>&1 || {
    fail_check "s4_conflict_object" "预置冲突表失败"; return; }
  local rc=0
  run_migrator "$db" "$miglog" || rc=$?
  if [[ "$rc" -ne 0 ]]; then
    pass_check "s4_failure_nonzero" "0016 失败时迁移器非零退出（rc=${rc}）"
  else
    fail_check "s4_failure_nonzero" "0016 应失败却成功"
  fi
  local v
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "s4_no_partial_0016" "失败后 schema_migrations 未前进（head=15）" "15" "$v"
  v=$(( $(sql_scalar "$db" "select count(*) from issues where id='iss_p4_fixture'") + $(sql_scalar "$db" "select count(*) from reports where id='rpt_p4_fixture'") + $(sql_scalar "$db" "select count(*) from work_stats_daily where work_id='wk_p4_pub'") ))
  check_eq "s4_p2p3_intact" "失败后 P2/P3 fixture 未丢失" "3" "$v"
  v="$(sql_scalar "$db" "select count(*) from information_schema.columns where table_name='retention_job_state' and column_name='status'")"
  check_eq "s4_conflict_untouched" "失败未半建/半改冲突表（仍缺 status 列）" "0" "$v"
  # 修复后重试。
  psql_db "$db" -q -c "drop table retention_job_state" >>"$OUT/sql/psql.err" 2>&1 || { fail_check "s4_fix" "清理冲突表失败"; return; }
  if run_migrator "$db" "$OUT/sql/migrate-retry.log"; then
    pass_check "s4_retry" "修复后重试迁移成功（库可重试，不需要重建）"
  else
    fail_check "s4_retry" "修复后重试仍失败" "见 sql/migrate-retry.log"
    return
  fi
  v="$(sql_scalar "$db" "select max(version) from schema_migrations")"
  check_eq "s4_retry_head" "重试后 head=16" "16" "$v"
  verify_legacy_upgrade "$db"
}

scenario_idempotent() {
  section "S5 幂等：迁移器重跑 + 0016 SQL 手工复跑"
  local db="${MAIN_DB}_legacy"
  local v before after
  before="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  if run_migrator "$db" "$OUT/sql/migrate-rerun.log"; then
    pass_check "s5_rerun" "迁移器在 head 库重跑成功"
  else
    fail_check "s5_rerun" "迁移器在 head 库重跑失败" "见 sql/migrate-rerun.log"
  fi
  after="$(sql_scalar "$db" "select count(*) from schema_migrations")"
  check_eq "s5_rerun_no_new" "重跑不新增迁移记录" "$before" "$after"
  local f0016="$MIGRATIONS_DIR/0016_p4_retention.sql"
  if psql_db "$db" --single-transaction -q -f "$f0016" >>"$OUT/sql/reapply-0016.log" 2>&1; then
    pass_check "s5_0016_reapply" "0016 SQL 手工复跑幂等（create/insert if not exists）"
  else
    fail_check "s5_0016_reapply" "0016 SQL 手工复跑失败" "见 sql/reapply-0016.log"
  fi
  v="$(sql_scalar "$db" "select count(*) from retention_job_state")"
  check_eq "s5_seed_no_dup" "复跑后 job 种子仍为 4 行" "4" "$v"
  v="$(sql_scalar "$db" "select count(*) from pg_indexes where schemaname='public' and indexname in ('uploads_expiry_idx','uploads_used_cleanup_idx','download_tickets_expiry_idx','preview_tickets_expiry_idx','notifications_created_idx')")"
  check_eq "s5_indexes_stable" "复跑后 5 个索引仍存在" "5" "$v"
}

scenario_explain_indexes() {
  section "S6 EXPLAIN：0016 索引可被实际清理 SQL 使用"
  local db="${MAIN_DB}_legacy"
  local q name sql out
  explain_check() {
    local id="$1" label="$2" index="$3" query="$4" file="$OUT/explain/$1.txt"
    local result
    result="$(psql_db "$db" -tAq -c "set enable_seqscan=off; explain $query" 2>>"$OUT/sql/psql.err")" || {
      fail_check "$id" "$label" "EXPLAIN 失败"; return; }
    printf '%s\n' "$result" >"$file"
    if [[ "$result" == *"$index"* ]]; then
      pass_check "$id" "$label" "使用 $index"
    else
      fail_check "$id" "$label" "EXPLAIN 未出现 ${index}（见 explain/$1.txt）"
    fi
  }
  explain_check "s6_uploads_expiry" "过期上传扫描走 uploads_expiry_idx" "uploads_expiry_idx" \
    "select id from uploads where expires_at < now() and status <> 'used' order by expires_at limit 20"
  explain_check "s6_uploads_used" "已消费上传回收走 uploads_used_cleanup_idx" "uploads_used_cleanup_idx" \
    "select id from uploads where status='used' order by used_at desc nulls last, id desc limit 20"
  explain_check "s6_download_tickets" "过期下载票据清理走 download_tickets_expiry_idx" "download_tickets_expiry_idx" \
    "select id from download_tickets where expires_at < now() - interval '1 day' order by expires_at limit 200"
  explain_check "s6_preview_tickets" "过期预览票据清理走 preview_tickets_expiry_idx" "preview_tickets_expiry_idx" \
    "select id from preview_tickets where expires_at < now() - interval '1 day' order by expires_at limit 200"
  explain_check "s6_notifications" "通知保留清理走 notifications_created_idx" "notifications_created_idx" \
    "select id from notifications where created_at < now() - interval '180 days' and read_at is not null order by created_at limit 200"
  explain_check "s6_audit" "审计保留清理复用既有 audit_created_idx" "audit_created_idx" \
    "select id from audit where created_at < now() - interval '400 days' order by created_at limit 200"
}

# ---------------------------------------------------------------------------
# restore-guards：离线恢复隔离预检负控（不创建容器/卷/数据）
# ---------------------------------------------------------------------------
restore_guards() {
  section "恢复隔离预检负控（restore.sh --preflight-only，零资源创建）"
  require_cmd docker >/dev/null 2>&1 || { fail_check "rg_docker" "缺少 docker"; return 1; }
  command -v python3 >/dev/null 2>&1 || { fail_check "rg_python3" "缺少 python3"; return 1; }
  local assets="$OUT/assets" fake="$OUT/fake-backup"
  mkdir -p "$assets" "$fake" || { fail_check "rg_assets" "无法创建证据目录"; return 1; }
  printf 'not-a-real-dump\n' >"$fake/postgres.dump"
  printf 'not-a-real-tar\n' >"$fake/rustfs-data.tar.gz"
  local pg_sha rustfs_sha
  pg_sha="$(sha_of_file "$fake/postgres.dump")"
  rustfs_sha="$(sha_of_file "$fake/rustfs-data.tar.gz")"
  cat >"$fake/metadata.json" <<EOF
{"formatVersion":2,"project":"p4-guard-fake-src","postgresDumpSha256":"$pg_sha","rustfsDataSha256":"$rustfs_sha"}
EOF
  cat >"$assets/preflight.env" <<'EOF'
YAJI_DB_PASSWORD=guard-fake-password
YAJI_S3_ACCESS_KEY=guard-fake-key
YAJI_S3_SECRET_KEY=guard-fake-secret
YAJI_SESSION_SECRET=guard-fake-session-secret-32bytes-long
YAJI_INSTANCE_ID=yaji-p4-guard
YAJI_PUBLIC_ORIGIN=http://127.0.0.1:19999
YAJI_DOCKER_PUBLIC_ORIGIN=http://127.0.0.1:19999
YAJI_DOCKER_PREVIEW_BASE_URL=http://127.0.0.1:19998
YAJI_APP_IMAGE=yaji-app:local
YAJI_COMPOSE_PROJECT=yaji-p4-guard
EOF
  cat >"$assets/bind.yml" <<'EOF'
services:
  postgres:
    volumes:
      - type: bind
        source: /tmp
        target: /var/lib/postgresql/data
EOF
  cat >"$assets/external.yml" <<'EOF'
volumes:
  yaji-postgres:
    external: true
    name: p4-guard-decoy-volume
EOF
  cat >"$assets/name.yml" <<'EOF'
volumes:
  yaji-postgres:
    name: p4-guard-decoy-volume
EOF
  cat >"$assets/target.yml" <<'EOF'
services:
  postgres:
    volumes: !override
      - type: volume
        source: yaji-postgres
        target: /var/lib/postgresql
EOF
  local marker="$(date -u +%H%M%S)-$$"
  run_guard_case() { # <id> <expect:pass|fail> <overlay|->
    local id="$1" expect="$2" overlay="$3"
    local proj="yaji-p4-guard-${id}-${marker}"
    local log="$OUT/${id}.log"
    local args=(--env "$assets/preflight.env" --backup "$fake" --project "$proj" --compose "$ROOT/docker-compose.yml" --app-image yaji-app:local --preflight-only)
    [[ "$overlay" != "-" ]] && args+=(--overlay "$assets/$overlay")
    if bash "$ROOT/scripts/restore.sh" "${args[@]}" >"$log" 2>&1; then rc=0; else rc=$?; fi
    local c v
    c="$(docker ps -a --filter "label=com.docker.compose.project=$proj" --format '{{.Names}}' | wc -l | tr -d ' ')"
    v="$(docker volume ls --filter "label=com.docker.compose.project=$proj" --format '{{.Name}}' | wc -l | tr -d ' ')"
    if [[ "$expect" == "pass" && "$rc" -eq 0 ]]; then pass_check "rg_${id}" "${id}：预检通过（exit 0）"; elif [[ "$expect" == "fail" && "$rc" -ne 0 ]]; then pass_check "rg_${id}" "${id}：写入前拒绝（exit ${rc}）"; else fail_check "rg_${id}" "${id}：期望 ${expect}，实际 exit=${rc}（见 ${id}.log）"; fi
    if [[ "$c" != "0" || "$v" != "0" ]]; then fail_check "rg_${id}_no_resources" "${id}：拒绝后仍创建了资源 containers=$c volumes=$v"; else pass_check "rg_${id}_no_resources" "${id}：零容器/零卷"; fi
  }
  run_guard_case baseline pass -
  run_guard_case bind fail bind.yml
  run_guard_case external fail external.yml
  run_guard_case name_override fail name.yml
  run_guard_case wrong_target fail target.yml
  # 已存在同名项目卷 → 拒绝
  local volproj="yaji-p4-guard-vol-${marker}"
  local vol="${volproj}_yaji-postgres"
  docker volume create "$vol" >/dev/null
  if bash "$ROOT/scripts/restore.sh" --env "$assets/preflight.env" --backup "$fake" --project "$volproj" --compose "$ROOT/docker-compose.yml" --app-image yaji-app:local --preflight-only >"$OUT/existing_volume.log" 2>&1; then
    fail_check "rg_existing_volume" "已存在同名项目卷未被拒绝"
  else
    pass_check "rg_existing_volume" "已存在同名项目卷时写入前拒绝"
  fi
  docker volume rm "$vol" >/dev/null 2>&1 || true
  return 0
}

sha_of_file() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

# ---------------------------------------------------------------------------
# 自检
# ---------------------------------------------------------------------------
self_check() {
  section "自检（不连接实例/数据库）"
  local self_rc=0 f count=0
  if bash -n "$0"; then pass_check "self_bash_n" "本脚本 bash -n 语法检查"; else fail_check "self_bash_n" "本脚本语法检查失败"; self_rc=1; fi
  if command -v docker >/dev/null 2>&1; then pass_check "self_docker" "docker 可用"; else fail_check "self_docker" "docker 不可用（live 无法运行）"; self_rc=1; fi
  if command -v go >/dev/null 2>&1; then pass_check "self_go" "go 可用"; else fail_check "self_go" "go 不可用（无法运行真实迁移器）"; self_rc=1; fi
  if command -v python3 >/dev/null 2>&1; then pass_check "self_python3" "python3 可用"; else fail_check "self_python3" "python3 不可用"; self_rc=1; fi
  local latest; latest="$(latest_migration_version)"
  if [[ "$latest" -ge 16 ]]; then pass_check "self_head" "migration head>=16（latest=${latest}）"; else fail_check "self_head" "migration head=${latest} < 16"; self_rc=1; fi
  for f in "$MIGRATIONS_DIR"/*.sql; do count=$((count + 1)); done
  if [[ "$count" -ge 16 ]]; then pass_check "self_migrations" "迁移文件齐全（${count} 个）"; else fail_check "self_migrations" "迁移文件不足（${count} < 16）"; self_rc=1; fi
  # 0001–0015 不得被修改（P4 只允许新增 0016+）。
  local changed
  changed="$(git -C "$ROOT" status --porcelain --untracked-files=no -- backend/migrations 2>/dev/null | grep -E '00(0[1-9]|1[0-5])_' || true)"
  if [[ -z "$changed" ]]; then pass_check "self_immutable" "0001–0015 未被修改"; else fail_check "self_immutable" "0001–0015 被修改" "$changed"; self_rc=1; fi
  if (cd "$ROOT/backend" && go list ./cmd/yaji-admin >/dev/null 2>&1); then pass_check "self_admin_buildable" "cmd/yaji-admin 可构建"; else fail_check "self_admin_buildable" "cmd/yaji-admin 不可构建"; self_rc=1; fi
  if [[ -f "$MIGRATIONS_DIR/0016_p4_retention.sql" ]]; then pass_check "self_0016" "0016 迁移文件存在"; else fail_check "self_0016" "0016 迁移文件缺失"; self_rc=1; fi
  return "$self_rc"
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------
{
  echo "script=$SCRIPT_NAME"
  echo "runId=$RUN_LABEL"
  echo "mode=$MODE"
  echo "startedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "gitBranch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "pgImage=$PG_IMAGE"
  echo "migrationsDir=$MIGRATIONS_DIR"
  echo "evidenceDir=$OUT"
  echo "go=$(command -v go || echo none)"
  echo "docker=$(command -v docker || echo none)"
} >"$META"

say "雅集 P4 迁移演练（mode=${MODE}）"
say "证据目录：$OUT"

case "$MODE" in
  self-check)
    self_check
    say ""
    say "自检完成：PASS=$PASS FAIL=$FAIL SKIP=$SKIP"
    [[ "$FAIL" -eq 0 ]] || exit 1
    exit 0
    ;;
esac

if [[ "$MODE" == "restore-guards" ]]; then
  restore_guards
  section "汇总"
  say "PASS=$PASS FAIL=$FAIL SKIP=$SKIP"
  [[ "$FAIL" -eq 0 ]] || exit 1
  say "恢复隔离预检负控通过：正常预检 0、bind/external/name/target/已有卷全部写入前拒绝且零资源。"
  exit 0
fi
start_isolated_pg
scenario_empty_db
scenario_legacy_upgrade
scenario_dry_run_zero_write
scenario_failure_rollback
scenario_idempotent
scenario_explain_indexes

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
say "迁移演练通过：空库/存量升级/dry-run 零写/失败回滚/幂等/索引 EXPLAIN 全部真实断言通过。"
exit 0
