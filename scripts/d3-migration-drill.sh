#!/usr/bin/env bash
# =============================================================================
# D3 升级演练（远程 MCP 候选，head 0016 -> 0017）：一次性隔离 PostgreSQL。
#
# 覆盖：
#   S1 用内置 head=16 的旧 yaji-admin 在空库应用 0001–0016（构造存量库）；
#   S2 候选只读 migrate-status / migrate-plan：appliedHead=16、pending=0017、零写；
#   S3 候选应用 0017：appliedHead=17、pending=0、checksum 与文件 SHA-256 一致；
#   S4 幂等：候选迁移重跑零变化；0017 SQL 直接复跑可重复执行；
#   S5 冲突注入使 0017 部分失败：schema_migrations 不前进、该文件事务回滚；
#      移除冲突后重试成功；
#   S6 旧二进制（内置 head=16）连接 head=17：migrate-status 报 unknownApplied=[17]、
#      -require-current 非零、status（会执行迁移）拒绝且不修改 head。
#
# 隔离保证：独立 docker 容器 + 独立命名卷 + 随机 loopback 端口；结束时删除容器/卷。
# 证据：docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/
# 不含密码/DB URL/Token。退出码：0=全部 PASS；1=存在 FAIL；2=前置错误。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EVID_DEFAULT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore"
EVID="${D3_EVID:-$EVID_DEFAULT}"
OUT="$EVID/migration"
WORK="${D3_WORK:-/tmp/d3-drill}"
CAND_SRC="${D3_CANDIDATE_SRC:-$ROOT/backend}"
OLD_SRC="${D3_OLD_SRC:-/tmp/yaji-old/backend}"
CAND_BIN="${D3_CANDIDATE_BIN:-$WORK/snap-bin}"
OLD_BIN="${D3_OLD_BIN:-$WORK/bin-old}"
PG_IMAGE="postgres:16-alpine"

mkdir -p "$OUT" "$WORK"
CMDS="$EVID/commands.log"
RESULT="$OUT/result.txt"
KEYSQL="$OUT/key-sql.txt"
: >"$RESULT"
: >"$KEYSQL"
logcmd() { printf '[%s] d3-migration-drill: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >>"$CMDS"; }
note() { printf '%s\n' "$*" | tee -a "$RESULT"; }
PASS=0; FAIL=0; BLOCKED=0
check() { # check <id> <desc> <expect> <actual>
  local id="$1" desc="$2" want="$3" got="$4"
  if [[ "$got" == "$want" ]]; then
    PASS=$((PASS+1)); printf 'PASS  %s  %s（%s）\n' "$id" "$desc" "$got" | tee -a "$RESULT"
  else
    FAIL=$((FAIL+1)); printf 'FAIL  %s  %s（期望 %s，实际 %s）\n' "$id" "$desc" "$want" "$got" | tee -a "$RESULT"
  fi
}
blocked() { BLOCKED=$((BLOCKED+1)); printf 'BLOCKED  %s  %s\n' "$1" "$2" | tee -a "$RESULT"; }
die() { printf '前置失败：%s\n' "$*" >&2; exit 2; }

command -v docker >/dev/null 2>&1 || die "缺少 docker"
command -v python3 >/dev/null 2>&1 || die "缺少 python3"
[[ -f "$CAND_SRC/migrations/0017_remote_mcp.sql" ]] || die "缺少候选迁移快照 $CAND_SRC/migrations/0017_remote_mcp.sql"
[[ -f "$OLD_SRC/cmd/yaji-admin/main.go" ]] || die "缺少旧版本源码 ${OLD_SRC}（git worktree add /tmp/yaji-old d995a51）"

logcmd "S0 准备：冻结候选快照与旧版本二进制"
# 构建（若未就绪）；构建日志不含秘密。
if [[ ! -x "$CAND_BIN/yaji-admin" ]]; then
  mkdir -p "$CAND_BIN"
  (cd "$CAND_SRC" && go build -mod=vendor -trimpath -buildvcs=false -o "$CAND_BIN/yaji-admin" ./cmd/yaji-admin) \
    >"$OUT/build-candidate.log" 2>&1 || die "候选 yaji-admin 构建失败"
fi
if [[ ! -x "$OLD_BIN/yaji-admin" ]]; then
  mkdir -p "$OLD_BIN"
  (cd "$OLD_SRC" && go build -mod=vendor -trimpath -buildvcs=false -o "$OLD_BIN/yaji-admin" ./cmd/yaji-admin) \
    >"$OUT/build-old.log" 2>&1 || die "旧版 yaji-admin 构建失败"
fi
CAND_HEAD="$("$CAND_BIN/yaji-admin" -h 2>&1 | head -1 || true)"
OLD_GIT="$(git -C "$OLD_SRC/.." rev-parse --short HEAD 2>/dev/null || echo unknown)"
CAND_GIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
MIG_SHA="$(shasum -a 256 "$CAND_SRC/migrations/0017_remote_mcp.sql" | awk '{print $1}')"
{
  echo "# D3 迁移演练输入"
  echo "candidateGitHead=$CAND_GIT"
  echo "candidateSnapshotFile0017Sha256=$MIG_SHA"
  echo "oldGitHead=$OLD_GIT"
  echo "oldYajiAdminSha256=$(shasum -a 256 "$OLD_BIN/yaji-admin" | awk '{print $1}')"
  echo "candidateYajiAdminSha256=$(shasum -a 256 "$CAND_BIN/yaji-admin" | awk '{print $1}')"
  echo "candidateStatusHelp=${CAND_HEAD:-n/a}"
} >"$OUT/inputs.txt"
note "== D3 迁移演练：候选 head=0017_remote_mcp，旧版 head=0016（${OLD_GIT}），候选工作树 $CAND_GIT =="

# ---------------------------------------------------------------------------
# 一次性 PostgreSQL（独立容器/卷/随机端口）
# ---------------------------------------------------------------------------
hex="$(openssl rand -hex 4)"
PG="yaji-d3-mig-$hex"
VOL="yaji-d3-mig-$hex-pgdata"
PGPW="$(openssl rand -hex 20)"
cleanup() {
  set +e
  docker rm -f "$PG" >/dev/null 2>&1
  docker volume rm "$VOL" >/dev/null 2>&1
  if docker ps -a --format '{{.Names}}' | grep -q "^${PG}$"; then
    printf 'WARN 清洁失败：容器 %s 仍存在\n' "$PG" | tee -a "$RESULT"
  fi
  if docker volume ls --format '{{.Name}}' | grep -q "^${VOL}$"; then
    printf 'WARN 清洁失败：卷 %s 仍存在\n' "$VOL" | tee -a "$RESULT"
  fi
}
trap cleanup EXIT
logcmd "S0 docker run ${PG}（隔离 PG，随机 loopback 端口，独立卷 ${VOL}）"
docker volume create "$VOL" >/dev/null || die "创建卷失败"
docker run --pull never -d --name "$PG" \
  -e POSTGRES_USER=yaji -e POSTGRES_PASSWORD="$PGPW" -e POSTGRES_DB=yaji \
  -p 127.0.0.1::5432 -v "$VOL:/var/lib/postgresql/data" "$PG_IMAGE" >/dev/null || die "启动 PG 失败"
PORT="$(docker port "$PG" 5432 | awk -F: '{print $NF}')"
for _ in $(seq 1 60); do docker exec "$PG" pg_isready -U yaji -d yaji -q 2>/dev/null && break; sleep 1; done
docker exec "$PG" pg_isready -U yaji -d yaji -q || die "PG 未就绪"
note "隔离 PostgreSQL：container=$PG volume=$VOL port=127.0.0.1:${PORT}（密码不记录）"

dburl() { printf 'postgres://yaji:%s@127.0.0.1:%s/%s?sslmode=disable' "$PGPW" "$PORT" "$1"; }
psql_db() { docker exec -i "$PG" psql -U yaji -d "$1" -tAq -v ON_ERROR_STOP=1 -c "$2" 2>/dev/null | tr -d '[:space:]'; }
run_cand() { # run_cand <db> <args...> ; 输出到 $OUT/last-cand.{out,err}
  local db="$1"; shift
  local url; url="$(dburl "$db")"
  ( export YAJI_DATABASE_URL="$url" YAJI_MODE=intranet \
      YAJI_SESSION_SECRET=d3-migration-drill-session-secret-0000000000 \
      YAJI_S3_ENDPOINT=http://127.0.0.1:39000 YAJI_S3_ACCESS_KEY=d3-drill YAJI_S3_SECRET_KEY=d3-drill-secret
    "$CAND_BIN/yaji-admin" "$@" ) >"$OUT/last-cand.out" 2>"$OUT/last-cand.err"
}
run_old() { # run_old <db> <args...> ; 输出到 $OUT/last-old.{out,err}
  local db="$1"; shift
  local url; url="$(dburl "$db")"
  ( export YAJI_DATABASE_URL="$url" YAJI_MODE=intranet \
      YAJI_SESSION_SECRET=d3-migration-drill-session-secret-0000000000 \
      YAJI_S3_ENDPOINT=http://127.0.0.1:39000 YAJI_S3_ACCESS_KEY=d3-drill YAJI_S3_SECRET_KEY=d3-drill-secret
    "$OLD_BIN/yaji-admin" "$@" ) >"$OUT/last-old.out" 2>"$OUT/last-old.err"
}
json_get() { python3 - "$1" "$2" <<'PY'
import json,sys
d=json.load(open(sys.argv[1]))
cur=d
for part in sys.argv[2].split('.'):
    if not part: continue
    if isinstance(cur,list): cur=cur[int(part)]
    else: cur=cur[part]
print(cur)
PY
}

# ---------------------------------------------------------------------------
# S1 构造 head=16 存量库
# ---------------------------------------------------------------------------
logcmd "S1 旧 yaji-admin status 应用 0001–0016（container=${PG}）"
run_old yaji status; rc=$?
[[ $rc -eq 0 ]] || { cat "$OUT/last-old.err" >&2; die "旧版应用 0001–0016 失败 rc=$rc"; }
H16="$(psql_db yaji 'select max(version) from schema_migrations')"
C16="$(psql_db yaji 'select count(*) from schema_migrations')"
N16="$(psql_db yaji 'select name from schema_migrations order by version desc limit 1')"
check "S1.1" "旧版应用完成" "0" "$rc"
check "S1.2" "存量库 migration head" "16" "$H16"
check "S1.3" "存量库已应用迁移数" "16" "$C16"
check "S1.4" "存量库 head 文件名" "0016_p4_retention.sql" "$N16"
psql_db yaji "select version||'|'||name||'|'||checksum from schema_migrations order by version" >"$OUT/applied-0016.txt" 2>/dev/null || true
printf '%s\n' "select max(version), count(*) from schema_migrations; -- S1" >>"$KEYSQL"
printf '%s\n' "-- S6: select version,name,checksum from schema_migrations order by version desc limit 1;" >>"$KEYSQL"

# ---------------------------------------------------------------------------
# S2 候选只读预检
# ---------------------------------------------------------------------------
logcmd "S2 候选 migrate-status -json / migrate-plan -json（只读）"
run_cand yaji migrate-status -json; rc=$?
cp "$OUT/last-cand.out" "$OUT/status-pre.json" 2>/dev/null || true
check "S2.1" "候选 migrate-status 只读查询退出码" "0" "$rc"
check "S2.2" "候选前 appliedHead" "16" "$(json_get "$OUT/status-pre.json" appliedHead)"
check "S2.3" "候选前 head" "17" "$(json_get "$OUT/status-pre.json" head)"
check "S2.4" "候选前 pending" "1" "$(json_get "$OUT/status-pre.json" pending)"
check "S2.5" "候选前 upToDate" "False" "$(json_get "$OUT/status-pre.json" upToDate)"
run_cand yaji migrate-plan -json; rc=$?
cp "$OUT/last-cand.out" "$OUT/plan-pre.json" 2>/dev/null || true
check "S2.6" "候选 migrate-plan 只读退出码" "0" "$rc"
check "S2.7" "计划 dryRun" "True" "$(json_get "$OUT/plan-pre.json" dryRun)"
check "S2.8" "计划待应用版本" "17" "$(json_get "$OUT/plan-pre.json" pending.0.version)"
check "S2.9" "计划待应用文件" "0017_remote_mcp.sql" "$(json_get "$OUT/plan-pre.json" pending.0.name)"
check "S2.10" "只读操作零写（head 仍 16）" "16" "$(psql_db yaji 'select max(version) from schema_migrations')"

# ---------------------------------------------------------------------------
# S3 候选应用 0017
# ---------------------------------------------------------------------------
logcmd "S3 候选 status（执行待应用迁移 0017）"
run_cand yaji status; rc=$?
[[ $rc -eq 0 ]] || { cat "$OUT/last-cand.err" >&2; }
check "S3.1" "候选迁移执行退出码" "0" "$rc"
H17="$(psql_db yaji 'select max(version) from schema_migrations')"
C17="$(psql_db yaji 'select count(*) from schema_migrations')"
N17="$(psql_db yaji 'select name from schema_migrations order by version desc limit 1')"
DB_SHA="$(psql_db yaji "select checksum from schema_migrations where version=17")"
check "S3.2" "升级后 migration head" "17" "$H17"
check "S3.3" "升级后已应用迁移数" "17" "$C17"
check "S3.4" "升级后 head 文件名" "0017_remote_mcp.sql" "$N17"
check "S3.5" "0017 记录校验和与文件 SHA-256 一致" "$MIG_SHA" "$DB_SHA"
run_cand yaji migrate-status -json -require-current; rc=$?
cp "$OUT/last-cand.out" "$OUT/status-post.json" 2>/dev/null || true
check "S3.6" "migrate-status -require-current 退出码" "0" "$rc"
check "S3.7" "升级后 appliedHead" "17" "$(json_get "$OUT/status-post.json" appliedHead)"
check "S3.8" "升级后 pending" "0" "$(json_get "$OUT/status-post.json" pending)"
check "S3.9" "升级后 upToDate" "True" "$(json_get "$OUT/status-post.json" upToDate)"
run_cand yaji migrate-plan -json; rc=$?
cp "$OUT/last-cand.out" "$OUT/plan-post.json" 2>/dev/null || true
python3 - "$OUT/plan-post.json" <<'PY' >>"$OUT/checksum-summary.txt" 2>&1
import json,sys
d=json.load(open(sys.argv[1]))
apps=d.get("applied") or []
bad=[a for a in apps if a.get("checksumMatches") is not True]
print("applied=%d checksumOK=%d checksumBad=%d unknownApplied=%s" % (len(apps),len(apps)-len(bad),len(bad),d.get("unknownApplied")))
print("0017=%s" % [a for a in apps if a.get("version")==17])
PY
CHECKSUM_SUM="$(tail -1 "$OUT/checksum-summary.txt" 2>/dev/null || true)"
CHECKSUM_OK="$(head -1 "$OUT/checksum-summary.txt" | sed -n 's/.*checksumOK=\([0-9]*\).*/\1/p')"
check "S3.10" "plan 全部 17 个迁移 checksumMatches=true" "17" "${CHECKSUM_OK:-0}"
printf '%s\n' "select version,name,checksum from schema_migrations where version=17;" >>"$KEYSQL"
printf '%s\n' "select max(version),count(*) from schema_migrations;" >>"$KEYSQL"

# ---------------------------------------------------------------------------
# S4 幂等（迁移器重跑 + 0017 SQL 复跑）
# ---------------------------------------------------------------------------
logcmd "S4 幂等：候选 status 重跑 + 0017 SQL 直接复跑"
run_cand yaji status; rc=$?
check "S4.1" "候选迁移重跑退出码" "0" "$rc"
check "S4.2" "重跑后 head 不变" "17" "$(psql_db yaji 'select max(version) from schema_migrations')"
check "S4.3" "重跑后迁移数不变" "17" "$(psql_db yaji 'select count(*) from schema_migrations')"
docker exec -i "$PG" psql -U yaji -d yaji -v ON_ERROR_STOP=1 \
  <"$CAND_SRC/migrations/0017_remote_mcp.sql" >"$OUT/sql17-rerun.out" 2>"$OUT/sql17-rerun.err"; rc=$?
check "S4.4" "0017 SQL 直接复跑退出码（幂等）" "0" "$rc"
check "S4.5" "SQL 复跑后 head 不变" "17" "$(psql_db yaji 'select max(version) from schema_migrations')"
check "S4.6" "SQL 复跑后 0017 表存在" "notification_outbox,upload_grants,upload_orphan_objects,upload_slots" \
  "$(psql_db yaji "select string_agg(t,',' order by t) from (values ('upload_slots'),('upload_grants'),('upload_orphan_objects'),('notification_outbox')) v(t) where to_regclass('public.'||t) is not null")"

# ---------------------------------------------------------------------------
# S5 冲突注入 → 部分失败 → schema_migrations 不前进 → 修复后重试
# ---------------------------------------------------------------------------
logcmd "S5 新建独立库 yaji_d3_partial，应用 0001–0016 后注入 upload_grants 冲突表"
docker exec "$PG" createdb -U yaji yaji_d3_partial >/dev/null || die "createdb 失败"
run_old yaji_d3_partial status; rc=$?
[[ $rc -eq 0 ]] || die "partial 库旧版迁移失败"
check "S5.1" "冲突演练库起始 head" "16" "$(psql_db yaji_d3_partial 'select max(version) from schema_migrations')"
docker exec "$PG" psql -U yaji -d yaji_d3_partial -q -v ON_ERROR_STOP=1 \
  -c 'create table upload_grants (id text primary key);' >/dev/null
run_cand yaji_d3_partial status; rc=$?
cp "$OUT/last-cand.err" "$OUT/partial-failure.err" 2>/dev/null || true
[[ $rc -ne 0 ]] && FR_NE=1 || FR_NE=0
check "S5.2" "冲突注入后迁移失败（非零）" "1" "$FR_NE"
grep -q "0017_remote_mcp.sql" "$OUT/partial-failure.err" && MSG_FILE=1 || MSG_FILE=0
check "S5.3" "失败信息指向 0017 文件" "1" "$MSG_FILE"
grep -q "修复后重试" "$OUT/partial-failure.err" && MSG_RETRY=1 || MSG_RETRY=0
check "S5.4" "失败信息提示修复后重试" "1" "$MSG_RETRY"
check "S5.5" "失败后 schema_migrations 不前进（仍 16）" "16" "$(psql_db yaji_d3_partial 'select max(version) from schema_migrations')"
check "S5.6" "失败后 0017 未记录" "0" "$(psql_db yaji_d3_partial 'select count(*) from schema_migrations where version=17')"
check "S5.7" "同文件事务回滚（upload_slots 不存在）" "t" "$(psql_db yaji_d3_partial "select to_regclass('public.upload_slots') is null")"
check "S5.8" "同文件事务回滚（oauth_codes.resource 未新增）" "0" "$(psql_db yaji_d3_partial "select count(*) from information_schema.columns where table_schema='public' and table_name='oauth_codes' and column_name='resource'")"
docker exec "$PG" psql -U yaji -d yaji_d3_partial -q -c 'drop table upload_grants;' >/dev/null
logcmd "S5 修复冲突对象后重试候选迁移"
run_cand yaji_d3_partial status; rc=$?
check "S5.9" "修复后重试退出码" "0" "$rc"
check "S5.10" "修复后 head" "17" "$(psql_db yaji_d3_partial 'select max(version) from schema_migrations')"
check "S5.11" "修复后 0017 已记录" "1" "$(psql_db yaji_d3_partial 'select count(*) from schema_migrations where version=17')"
check "S5.12" "修复后 0017 对象已创建" "t" "$(psql_db yaji_d3_partial "select to_regclass('public.upload_grants') is not null and to_regclass('public.upload_slots') is not null")"
check "S5.13" "修复后校验和一致" "$MIG_SHA" "$(psql_db yaji_d3_partial 'select checksum from schema_migrations where version=17')"
printf '%s\n' "-- S5 冲突注入（隔离演练库）：create table upload_grants (id text primary key);" >>"$KEYSQL"
printf '%s\n' "-- S5 修复：drop table upload_grants; 然后重跑迁移" >>"$KEYSQL"

# ---------------------------------------------------------------------------
# S6 旧二进制拒绝 head=17 库
# ---------------------------------------------------------------------------
logcmd "S6 旧 yaji-admin（head 16）连接 head=17 库：migrate-status / -require-current / status"
run_old yaji migrate-status -json; rc=$?
cp "$OUT/last-old.out" "$OUT/old-status17.json" 2>/dev/null || true
check "S6.1" "旧 migrate-status 查询退出码（JSON 仍可读）" "0" "$rc"
check "S6.2" "旧 migrate-status 报 unknownApplied=[17]" "[17]" "$(json_get "$OUT/old-status17.json" unknownApplied)"
check "S6.3" "旧 migrate-status 不把 17 当作已应用" "16" "$(json_get "$OUT/old-status17.json" appliedHead)"
run_old yaji migrate-status -json -require-current; rc=$?
check "S6.4" "旧 migrate-status -require-current 非零（3）" "3" "$rc"
run_old yaji status; rc=$?
cp "$OUT/last-old.err" "$OUT/old-status-refusal.err" 2>/dev/null || true
[[ $rc -ne 0 ]] && OLD_NE=1 || OLD_NE=0
check "S6.5" "旧二进制执行迁移被拒绝（非零）" "1" "$OLD_NE"
grep -q "没有对应迁移文件" "$OUT/old-status-refusal.err" && OLD_MSG=1 || OLD_MSG=0
check "S6.6" "拒绝原因：数据库已应用版本高于程序" "1" "$OLD_MSG"
check "S6.7" "旧二进制拒绝后 head 仍 17" "17" "$(psql_db yaji 'select max(version) from schema_migrations')"

# ---------------------------------------------------------------------------
# 汇总
# ---------------------------------------------------------------------------
note ""
note "隔离资源已清理：container=$PG volume=${VOL}（trap）"
note "PASS=$PASS FAIL=$FAIL BLOCKED=$BLOCKED"
{
  echo "# 输入"
  cat "$OUT/inputs.txt"
  echo "# 实际 head：$H17 0017_remote_mcp.sql（升级前 $H16 0016_p4_retention.sql）"
  echo "# 0017 文件 SHA-256：$MIG_SHA"
  echo "# 结果：PASS=$PASS FAIL=$FAIL BLOCKED=$BLOCKED"
  echo "# 证据：$OUT/{status-pre.json,plan-pre.json,status-post.json,plan-post.json,checksum-summary.txt,partial-failure.err,old-status17.json,old-status-refusal.err,sql17-rerun.*}"
} >>"$RESULT"
if [[ $FAIL -ne 0 ]]; then exit 1; fi
exit 0
