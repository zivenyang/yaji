#!/usr/bin/env bash
# =============================================================================
# 雅集恢复实例切流门禁（远程 MCP 候选 AR-6）
#
# 用途：在“备份 → 全新实例恢复 → 只读快照 verify → 治理对账/撤销”之后、切换生产
# 流量之前，强制撤销旧凭据、重放仍生效的备份后治理限制，并复核终态。
#
# 安全语义（fail-closed，全部校验在首次写入前完成）：
#   - 默认 dry-run：只读校验并打印将执行内容，不写数据库；--execute 才在单个
#     PostgreSQL 事务内执行撤销 + 变更重放，任一目标不命中/终态不满足整体回滚；
#   - 显式 --schema head16|head17|head18|head19|head40|head41|head42|head43|head44|head45|auto：head16 路径只操作 head16
#     存在的表/列，不要求 upload_grants/notification_outbox 等 0017 新表；
#     head17/18/19 撤销/治理 SQL 只使用各自已存在的列（0018/0019 只加列/约束，
#     不改变撤销/治理语义），并校验对应迁移标记列；未知或更高 head（>45）
#     一律阻断，不猜测兼容；
#   - 写前绑定备份证据：postgresDumpSha256 / rustfsDataSha256 / metadata
#     migrationHead/createdAt；与 --backup 目录实际值不一致即拒绝；
#   - 写前绑定目标：compose project label、实际数据卷 driver/label/mount、健康
#     实例 ID、实际 PG head；错项目/错实例/错卷/错 head 在任何写入前拒绝；
#   - 必须提供 --changes（备份后变更单，JSON）且包含独立对账记录；缺变更单、
#     missingRecords=true、空变更集又未显式声明“已核实零变更 + 证据”一律拒绝；
#   - 结果不明的旧操作只登记、不自动补做；未知 kind 拒绝；
#   - 不启动/停止业务容器、不切流量、不改 env；成功后由操作员再跑 verify-install
#     与授权核对阶段，并经独立评审后方可切流。
#
# 用法：
#   bash restore-cutover.sh --env yaji.env --project yaji-restore-<ts> \
#       --backup /srv/yaji-backup/<ts> --schema head16|head17|head18|head19|head40|head41|head42|head43|head44|head45|auto \
#       --changes /srv/yaji-cutover/changes.json [--expect-head 16|17|18|19|40|41|42|43|44|45] \
#       [--expected-instance <id>] [--base-url http://127.0.0.1:PORT] \
#       [--execute] [--json-report FILE]
#
# changes.json 结构（对账记录为必填，不作为“零变更”的替代）：
# {
#   "cutoverId": "2026-12-03T...Z",
#   "backup": {"postgresDumpSha256":"…","rustfsDataSha256":"…","migrationHead":16,
#              "createdAt":"…"},
#   "reconciliation": {
#     "scope": "works/versions/users/approvals/sessions/oauth/tickets/uploads",
#     "recordsSource": "独立审计+变更单",
#     "missingRecords": false,
#     "verifiedZeroChanges": false,
#     "evidenceRefs": ["audit:…", "change-ticket:…"],
#     "unresolvedOperations": [{"operationId":"op_…","reason":"outcome_unknown"}]
#   },
#   "changes": [
#     {"kind":"work_takedown","workId":"wk_…","reason":"…"},
#     {"kind":"work_private","workId":"wk_…"},
#     {"kind":"work_download_disabled","workId":"wk_…"},
#     {"kind":"version_takedown","versionId":"ver_…","reason":"…"},
#     {"kind":"version_withdraw","versionId":"ver_…","reason":"…"},
#     {"kind":"user_disable","userId":"usr_…","reason":"…"},
#     {"kind":"admin_demote","userId":"usr_…","reason":"…"},
#     {"kind":"approval_cancel","approvalId":"apr_…","reason":"…"}
#   ]
# }
# 每个 kind 必须命中恰好 1 行；重放后仍须至少保留 1 个 role=admin/status=active 账号。
# =============================================================================
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
BACKUP=""
SCHEMA="auto"
CHANGES=""
EXECUTE=0
REPORT=""
EXPECTED_INSTANCE=""
EXPECT_HEAD=""
BASE_URL=""

usage() { sed -n '2,64p' "$0" | sed 's/^# \{0,1\}//'; }
die() { printf '拒绝切流：%s\n' "$*" >&2; exit 2; }
say() { printf '==> %s\n' "$*"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --schema) SCHEMA="$2"; shift 2 ;;
    --changes) CHANGES="$2"; shift 2 ;;
    --expect-head) EXPECT_HEAD="$2"; shift 2 ;;
    --expected-instance) EXPECTED_INSTANCE="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --execute) EXECUTE=1; shift ;;
    --json-report) REPORT="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数：$1" ;;
  esac
done

case "$SCHEMA" in head16|head17|head18|head19|head40|head41|head42|head43|head44|head45|auto) ;; *) die "--schema 必须是 head16|head17|head18|head19|head40|head41|head42|head43|head44|head45|auto（当前 '$SCHEMA'）" ;; esac
[[ -f "$ENV_FILE" ]] || die "env 文件不存在：$ENV_FILE"
[[ -n "$BACKUP" && -d "$BACKUP" ]] || die "必须提供 --backup（恢复来源备份目录）；缺失证据不得切流"
[[ -n "$CHANGES" && -f "$CHANGES" ]] || die "必须提供 --changes（备份后变更单 JSON）；缺失证据不得切流"
command -v docker >/dev/null 2>&1 || die "缺少 docker"
command -v python3 >/dev/null 2>&1 || die "缺少 python3（解析变更单/生成 SQL）"
command -v curl >/dev/null 2>&1 || die "缺少 curl（目标实例身份校验）"

set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
PROJECT="${PROJECT:-${YAJI_COMPOSE_PROJECT:-yaji}}"
DB_USER="${YAJI_DB_USER:-yaji}"
DB_NAME="${YAJI_DB_NAME:-yaji}"
PG_CONTAINER="${PROJECT}-postgres-1"
APP_CONTAINER="${PROJECT}-app-1"
[[ -n "${YAJI_DB_PASSWORD:-}" ]] || die "YAJI_DB_PASSWORD 未配置；无法只读/受控执行数据库门禁"
EXPECTED_INSTANCE="${EXPECTED_INSTANCE:-${YAJI_INSTANCE_ID:-}}"
BASE_URL="${BASE_URL:-${YAJI_PUBLIC_ORIGIN:-}}"

docker inspect "$PG_CONTAINER" >/dev/null 2>&1 || die "PostgreSQL 容器不存在：$PG_CONTAINER（恢复实例未运行？）"
docker inspect "$APP_CONTAINER" >/dev/null 2>&1 || die "app 容器不存在：$APP_CONTAINER（恢复实例未运行？）"

psql_at() { # sql（只读/受控）
  PGPASSWORD="$YAJI_DB_PASSWORD" docker exec -i -e PGPASSWORD "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -tA -c "$1"
}

meta_get() { # key（点路径，仅标量）
  python3 - "$BACKUP/metadata.json" "$1" <<'PY'
import json, sys
try:
    doc = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print(""); raise SystemExit(0)
cur = doc
for part in sys.argv[2].split("."):
    if isinstance(cur, dict) and part in cur:
        cur = cur[part]
    else:
        print(""); raise SystemExit(0)
print("" if cur is None else cur)
PY
}
sha_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

# ---------- 1) 备份证据绑定（任何写入之前） ----------
say "1/8 校验备份目录哈希/元数据/预期 head"
for f in postgres.dump rustfs-data.tar.gz metadata.json; do
  [[ -f "$BACKUP/$f" ]] || die "备份缺少 $f：$BACKUP"
done
META_FORMAT="$(meta_get formatVersion)"
[[ "$META_FORMAT" =~ ^[0-9]+$ && "$META_FORMAT" -ge 2 ]] || die "备份 metadata formatVersion=${META_FORMAT:-missing}，无法绑定恢复证据"
PG_SHA="$(sha_of "$BACKUP/postgres.dump")"
RUSTFS_SHA="$(sha_of "$BACKUP/rustfs-data.tar.gz")"
META_PG_SHA="$(meta_get postgresDumpSha256)"
META_RUSTFS_SHA="$(meta_get rustfsDataSha256)"
[[ "$META_PG_SHA" == "$PG_SHA" ]] || die "postgres.dump SHA-256 与 metadata 不一致（want=${META_PG_SHA:-missing} got=$PG_SHA）"
[[ "$META_RUSTFS_SHA" == "$RUSTFS_SHA" ]] || die "rustfs-data.tar.gz SHA-256 与 metadata 不一致（want=${META_RUSTFS_SHA:-missing} got=$RUSTFS_SHA）"
META_HEAD="$(meta_get migrationHead.version)"
[[ "$META_HEAD" =~ ^[0-9]+$ ]] || die "备份 metadata 无有效 migrationHead.version"
META_CREATED="$(meta_get createdAt)"
[[ -n "$META_CREATED" ]] || die "备份 metadata 缺少 createdAt"
SOURCE_PROJECT="$(meta_get project)"
[[ -n "$SOURCE_PROJECT" ]] || die "备份 metadata 缺少来源 project"
[[ "$SOURCE_PROJECT" != "$PROJECT" ]] || die "目标 project 与备份来源相同（${PROJECT}）；必须恢复到新项目"
case "$SCHEMA" in
  head16) SCHEMA_HEAD=16 ;;
  head17) SCHEMA_HEAD=17 ;;
  head18) SCHEMA_HEAD=18 ;;
  head19) SCHEMA_HEAD=19 ;;
  head40) SCHEMA_HEAD=40 ;;
  head41) SCHEMA_HEAD=41 ;;
  head42) SCHEMA_HEAD=42 ;;
  head43) SCHEMA_HEAD=43 ;;
  head44) SCHEMA_HEAD=44 ;;
  head45) SCHEMA_HEAD=45 ;;
  auto) SCHEMA_HEAD="$META_HEAD" ;;
esac
if [[ ! "$META_HEAD" =~ ^(16|17|18|19|40|41|42|43|44|45)$ ]]; then
  die "备份迁移 head=${META_HEAD}：只支持 head16/head17/head18/head19/head40/head41/head42/head43/head44/head45；未知/更高 head 一律阻断，不猜测兼容"
fi
[[ "$SCHEMA_HEAD" =~ ^(16|17|18|19|40|41|42|43|44|45)$ ]] || die "无法从备份推导受支持 head（schema=${SCHEMA}）"
[[ "$META_HEAD" == "$SCHEMA_HEAD" ]] || die "备份 head=${META_HEAD} 与 --schema ${SCHEMA}（预期 ${SCHEMA_HEAD}）不一致"
if [[ -n "$EXPECT_HEAD" ]]; then
  [[ "$EXPECT_HEAD" =~ ^[0-9]+$ ]] || die "--expect-head 必须是整数"
  [[ "$EXPECT_HEAD" == "$SCHEMA_HEAD" ]] || die "--expect-head=${EXPECT_HEAD} 与 schema 预期 ${SCHEMA_HEAD} 不一致"
fi
say "   来源 project=${SOURCE_PROJECT} 备份点=${META_CREATED} schema=head${SCHEMA_HEAD}（备份摘要已绑定）"

# ---------- 2) 目标 project / 实际卷 / 实例身份（只读） ----------
say "2/8 校验目标 project/卷/实例身份"
pg_project_label="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$PG_CONTAINER" 2>/dev/null || true)"
app_project_label="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$APP_CONTAINER" 2>/dev/null || true)"
[[ "$pg_project_label" == "$PROJECT" ]] || die "PostgreSQL 容器 project label=${pg_project_label:-missing} 与 --project=${PROJECT} 不匹配"
[[ "$app_project_label" == "$PROJECT" ]] || die "app 容器 project label=${app_project_label:-missing} 与 --project=${PROJECT} 不匹配"
PG_VOLUME="${PROJECT}_yaji-postgres"
RUSTFS_VOLUME="${PROJECT}_yaji-rustfs"
for pair in "postgres:$PG_VOLUME:/var/lib/postgresql/data" "rustfs:$RUSTFS_VOLUME:/data"; do
  IFS=':' read -r svc volume target <<<"$pair"
  inspect="$(docker volume inspect "$volume" 2>/dev/null || true)"
  [[ -n "$inspect" ]] || die "目标实际卷不存在：$volume"
  driver="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(d.get("Driver",""))')"
  opts="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(json.dumps(d.get("Options") or {}))')"
  owner="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print((d.get("Labels") or {}).get("com.docker.compose.project",""))')"
  [[ "$driver" == "local" && "$opts" == "{}" && "$owner" == "$PROJECT" ]] || die "目标卷 $volume 不是本项目新建 local 卷（driver=$driver options=$opts projectLabel=${owner:-missing}）"
  if [[ "$svc" == "postgres" ]]; then cname="$PG_CONTAINER"; else cname="${PROJECT}-rustfs-1"; fi
  docker inspect "$cname" >/dev/null 2>&1 || die "目标容器不存在：$cname"
  mounted="$(docker inspect -f '{{json .Mounts}}' "$cname" 2>/dev/null | python3 -c '
import json, sys
want = sys.argv[1]
try:
    data = json.load(sys.stdin)
except Exception:
    data = []
for m in data:
    if m.get("Type") == "volume" and m.get("Destination") == want:
        print(m.get("Name", "")); break
' "$target" 2>/dev/null)"
  [[ "$mounted" == "$volume" ]] || die "$svc 容器实际挂载=${mounted:-none}，期望 $volume（target=$target）"
done
[[ -n "$BASE_URL" ]] || die "无法确定目标 base URL（--base-url 或 env YAJI_PUBLIC_ORIGIN）"
HEALTH="$(curl -sS --max-time 10 "$BASE_URL/healthz" 2>/dev/null || true)"
HEALTH_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/healthz" 2>/dev/null || echo 000)"
if [[ "$HEALTH_CODE" != "200" && "${YAJI_ALLOW_INSECURE_PUBLIC_HTTP:-false}" == "true" ]]; then
  HEALTH="$(curl -k -sS --max-time 10 "$BASE_URL/healthz" 2>/dev/null || true)"
  HEALTH_CODE="$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/healthz" 2>/dev/null || echo 000)"
fi
HEALTH_PARSED="$(printf '%s' "$HEALTH" | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    print("ERR||"); raise SystemExit(0)
print("%s|%s" % (d.get("status", ""), d.get("instance", "")))
' 2>/dev/null || echo "ERR|")"
IFS='|' read -r H_STATUS H_INSTANCE <<<"$HEALTH_PARSED"
[[ "$HEALTH_CODE" == "200" && "$H_STATUS" == "ok" ]] || die "目标 /healthz=${HEALTH_CODE} status=${H_STATUS:-missing}（degraded/unhealthy 不得切流）"
[[ -n "$EXPECTED_INSTANCE" && "$H_INSTANCE" == "$EXPECTED_INSTANCE" ]] || die "目标 healthz.instance=${H_INSTANCE:-missing} 与预期 ${EXPECTED_INSTANCE:-<空>} 不匹配（错实例拒绝）"
say "   project=${PROJECT} instance=${H_INSTANCE} 实际卷/挂载已绑定"

# ---------- 3) 实际 head 与 schema 兼容门禁 ----------
say "3/8 校验实际迁移 head 与 schema 兼容性"
HEAD="$(psql_at "select coalesce(max(version),0) from schema_migrations" | tr -d '[:space:]')"
[[ "$HEAD" =~ ^[0-9]+$ ]] || die "无法读取 schema_migrations head"
[[ "$HEAD" == "$SCHEMA_HEAD" ]] || die "目标实际 head=${HEAD} 与预期 ${SCHEMA_HEAD}（备份 head=${META_HEAD}）不一致"
if (( HEAD > 45 )); then
  die "目标实际 head=${HEAD} 高于已支持 head45；未知更高 head 一律阻断"
fi
base_tables=(sessions oauth_tokens oauth_codes download_tickets preview_tickets uploads users works work_versions approvals)
if (( SCHEMA_HEAD >= 40 )); then
  base_tables+=(oidc_transactions oauth_decisions identity_events revoked_platform_sessions platform_subjects)
fi
if (( SCHEMA_HEAD >= 41 )); then
  base_tables+=(delegation_tokens delegation_proofs)
fi
if (( SCHEMA_HEAD >= 42 )); then
  base_tables+=(user_identities user_credentials identity_sources trusted_clients direct_streams direct_events direct_floors)
fi
if (( SCHEMA_HEAD >= 45 )); then
  base_tables+=(m5_tokens m5_streams m5_registrations m5_proofs m5_events m5_key_uses)
fi
if (( SCHEMA_HEAD >= 44 )); then
  base_tables+=(write_tokens write_registrations write_events write_floors reviewed_steps)
fi
for table in "${base_tables[@]}"; do
  exists="$(psql_at "select to_regclass('${table}') is not null" | tr -d '[:space:]')"
  [[ "$exists" == "t" ]] || die "缺少目标版本必需表 ${table}；恢复实例与备份不匹配"
done
column_exists() { psql_at "select exists(select 1 from information_schema.columns where table_schema='public' and table_name='$1' and column_name='$2')" | tr -d '[:space:]'; }
if (( SCHEMA_HEAD >= 40 )); then
  for pair in users.issuer users.subject sessions.platform_sid sessions.subject_version sessions.policy_version oauth_tokens.subject_version oauth_tokens.policy_version; do
    [[ "$(column_exists "${pair%.*}" "${pair#*.}")" == t ]] || die "身份迁移缺少 $pair"
  done
fi
if (( SCHEMA_HEAD >= 42 )); then
  for table in sessions oauth_codes oauth_tokens delegation_tokens; do
    [[ "$(column_exists "$table" identity_id)" == t ]] || die "身份迁移缺少 $table.identity_id"
  done
fi
if (( SCHEMA_HEAD >= 43 )); then
  [[ "$(column_exists user_identities retired_at)" == t ]] || die "身份迁移缺少 user_identities.retired_at"
fi
if [[ "$SCHEMA_HEAD" == "16" ]]; then
  # head16 不允许出现 0017 新表/列；出现即说明迁移历史与 head 不一致，拒绝猜测。
  for table in upload_grants notification_outbox upload_slots upload_orphan_objects; do
    exists="$(psql_at "select to_regclass('${table}') is not null" | tr -d '[:space:]')"
    [[ "$exists" == "f" ]] || die "head16 路径发现 0017 新表 ${table}；迁移历史不一致，拒绝切流"
  done
  [[ "$(column_exists uploads transfer_mode)" == "f" ]] || die "head16 路径发现 uploads.transfer_mode；迁移历史不一致"
  [[ "$(column_exists oauth_tokens resource)" == "f" ]] || die "head16 路径发现 oauth_tokens.resource；迁移历史不一致"
  say "   实际 head=16：只撤销 head16 存在的表；不要求 0017 新表"
else
  for table in upload_grants notification_outbox upload_slots upload_orphan_objects; do
    exists="$(psql_at "select to_regclass('${table}') is not null" | tr -d '[:space:]')"
    [[ "$exists" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 0017 新表 ${table}；恢复实例与候选版本不匹配"
  done
  [[ "$(column_exists uploads transfer_mode)" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 uploads.transfer_mode"
  [[ "$(column_exists oauth_tokens resource)" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 oauth_tokens.resource"
  if (( SCHEMA_HEAD >= 18 )); then
    [[ "$(column_exists upload_orphan_objects claimed_at)" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 0018 upload_orphan_objects.claimed_at"
    [[ "$(column_exists upload_orphan_objects claim_token)" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 0018 upload_orphan_objects.claim_token"
  fi
  if (( SCHEMA_HEAD >= 19 )); then
    [[ "$(column_exists notification_outbox suppressed_at)" == "t" ]] || die "head${SCHEMA_HEAD} 路径缺少 0019 notification_outbox.suppressed_at"
    status_def="$(psql_at "select pg_get_constraintdef(oid) from pg_constraint where conrelid='notification_outbox'::regclass and contype='c'")"
    [[ "$status_def" == *suppressed* ]] || die "head19 路径 notification_outbox status 约束缺少 suppressed"
  fi
  say "   实际 head=${SCHEMA_HEAD}：撤销包含 upload_grants；0017/0018/0019 标记齐全"
fi

# ---------- 4) 变更单/对账记录校验与 SQL 生成（此时仍未写库） ----------
say "4/8 解析备份后变更单与独立对账记录"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
SQLFILE="$TMP/cutover.sql"
VERIFYFILE="$TMP/verify.sql"
SUMMARYFILE="$TMP/summary.json"
ADMINFILE="$TMP/admin.json"
PREFLIGHT="$TMP/admin.sql"
if (( SCHEMA_HEAD >= 42 )); then
  docker exec "$APP_CONTAINER" /app/yaji-admin restore-admin-check -json >"$ADMINFILE" ||
    die "无法核实当前网页登录策略下的管理员，请检查来源、配置与管理命令版本"
fi
python3 - "$CHANGES" "$SQLFILE" "$VERIFYFILE" "$SUMMARYFILE" "$PG_SHA" "$RUSTFS_SHA" "$META_HEAD" "$META_CREATED" "$SCHEMA_HEAD" "$ADMINFILE" "$PREFLIGHT" <<'PY'
import json, sys

(src, out_sql, out_verify, out_summary, exp_pg, exp_rustfs, exp_head, exp_created, schema) = sys.argv[1:10]
try:
    doc = json.load(open(src, encoding="utf-8"))
except Exception as exc:
    print(f"变更单不是合法 JSON：{exc}", file=sys.stderr)
    sys.exit(2)
cutover = str(doc.get("cutoverId") or "").strip()
if not cutover:
    print("变更单缺少 cutoverId", file=sys.stderr); sys.exit(2)

backup = doc.get("backup")
if not isinstance(backup, dict):
    print("变更单缺少 backup 证据块（postgresDumpSha256/rustfsDataSha256/migrationHead/createdAt）", file=sys.stderr); sys.exit(2)
for key, want in (("postgresDumpSha256", exp_pg), ("rustfsDataSha256", exp_rustfs), ("createdAt", exp_created)):
    got = str(backup.get(key) or "").strip()
    if got != want:
        print(f"变更单 backup.{key} 与 --backup 实际值不一致（want={want} got={got or 'missing'}）", file=sys.stderr); sys.exit(2)
try:
    got_head = int(backup.get("migrationHead"))
except Exception:
    print("变更单 backup.migrationHead 不是整数", file=sys.stderr); sys.exit(2)
if got_head != int(exp_head):
    print(f"变更单 backup.migrationHead={got_head} 与实际 {exp_head} 不一致", file=sys.stderr); sys.exit(2)

recon = doc.get("reconciliation")
if not isinstance(recon, dict):
    print("变更单缺少 reconciliation 对账块；缺记录不得当零变更", file=sys.stderr); sys.exit(2)
for key in ("scope", "recordsSource"):
    if not isinstance(recon.get(key), str) or not recon[key].strip():
        print(f"reconciliation.{key} 缺失/为空；缺记录不得当零变更", file=sys.stderr); sys.exit(2)
if recon.get("missingRecords") is True:
    print("reconciliation.missingRecords=true：停写后记录不全，保持隔离，不得切流", file=sys.stderr); sys.exit(2)
if recon.get("missingRecords") is not False:
    print("reconciliation.missingRecords 必须显式为 false（缺记录不得当零变更）", file=sys.stderr); sys.exit(2)
refs = recon.get("evidenceRefs")
if not isinstance(refs, list) or not [r for r in refs if isinstance(r, str) and r.strip()]:
    print("reconciliation.evidenceRefs 为空：缺独立变更/审计证据，不得切流", file=sys.stderr); sys.exit(2)
unresolved = recon.get("unresolvedOperations") or []
if not isinstance(unresolved, list):
    print("reconciliation.unresolvedOperations 必须是数组", file=sys.stderr); sys.exit(2)
noop = []
for u in unresolved:
    if not isinstance(u, dict) or not isinstance(u.get("operationId"), str) or not u["operationId"].strip():
        print("unresolvedOperations[] 必须是含 operationId 的对象", file=sys.stderr); sys.exit(2)
    noop.append(u["operationId"].strip())

changes = doc.get("changes") or []
if not isinstance(changes, list):
    print("changes 必须是数组", file=sys.stderr); sys.exit(2)
if len(changes) == 0:
    if recon.get("verifiedZeroChanges") is not True:
        print("changes 为空但未声明 verifiedZeroChanges=true + 证据；缺变更不等于已核实零变更", file=sys.stderr); sys.exit(2)
    if not refs:
        print("changes 为空但无 evidenceRefs，无法证明零变更", file=sys.stderr); sys.exit(2)

def lit(v):
    if v is None:
        return "null"
    return "'" + str(v).replace("'", "''") + "'"

def req(item, key):
    v = item.get(key)
    if not isinstance(v, str) or not v.strip():
        raise ValueError(f"{item.get('kind')} 缺少 {key}")
    return v.strip()

excluded = []
changes_sql = []
verify = ["do $$ begin"]
for item in changes:
    if not isinstance(item, dict):
        raise ValueError("changes[] 必须是对象")
    kind = item.get("kind")
    reason = lit(item.get("reason") or "cutover_replay")
    if kind == "work_takedown":
        w = lit(req(item, "workId"))
        changes_sql.append(f"update works set moderation_state='taken_down', taken_down_at=coalesce(taken_down_at, now()), revision=revision+1, updated_at=now() where id={w} and moderation_state <> 'taken_down';")
        verify.append(f"if (select count(*) from works where id={w} and moderation_state='taken_down') <> 1 then raise exception 'work_takedown 未达成: %', {w}; end if;")
    elif kind == "work_private":
        w = lit(req(item, "workId"))
        changes_sql.append(f"update works set visibility='private', revision=case when visibility='public' then revision+1 else revision end, updated_at=now() where id={w} and visibility <> 'private';")
        verify.append(f"if (select count(*) from works where id={w} and visibility='private') <> 1 then raise exception 'work_private 未达成: %', {w}; end if;")
    elif kind == "work_download_disabled":
        w = lit(req(item, "workId"))
        changes_sql.append(f"update works set allow_download=false, updated_at=now() where id={w} and allow_download is distinct from false;")
        verify.append(f"if (select count(*) from works where id={w} and allow_download=false) <> 1 then raise exception 'work_download_disabled 未达成: %', {w}; end if;")
    elif kind == "version_takedown":
        v = lit(req(item, "versionId"))
        changes_sql.append(f"update work_versions set status='quarantined' where id={v} and status='published';")
        verify.append(f"if (select count(*) from work_versions where id={v} and status='quarantined') <> 1 then raise exception 'version_takedown 未达成: %', {v}; end if;")
    elif kind == "version_withdraw":
        v = lit(req(item, "versionId"))
        changes_sql.append(f"update work_versions set status='withdrawn', withdrawn_at=coalesce(withdrawn_at, now()) where id={v} and status in ('published','quarantined');")
        verify.append(f"if (select count(*) from work_versions where id={v} and status='withdrawn') <> 1 then raise exception 'version_withdraw 未达成: %', {v}; end if;")
    elif kind == "user_disable":
        u = lit(req(item, "userId"))
        excluded.append(u)
        changes_sql.append(f"update users set status='disabled', updated_at=now() where id={u} and status <> 'disabled';")
        verify.append(f"if (select count(*) from users where id={u} and status='disabled') <> 1 then raise exception 'user_disable 未达成: %', {u}; end if;")
    elif kind == "admin_demote":
        u = lit(req(item, "userId"))
        excluded.append(u)
        changes_sql.append(f"update users set role='member', updated_at=now() where id={u} and role='admin';")
        verify.append(f"if (select count(*) from users where id={u} and role='member') <> 1 then raise exception 'admin_demote 未达成: %', {u}; end if;")
    elif kind == "approval_cancel":
        a = lit(req(item, "approvalId"))
        changes_sql.append(f"update approvals set status='denied', decision_reason={reason}, decided_at=now() where id={a} and status='pending';")
        verify.append(f"if (select count(*) from approvals where id={a} and status='denied') <> 1 then raise exception 'approval_cancel 未达成: %', {a}; end if;")
    else:
        raise ValueError(f"未知变更 kind={kind!r}；缺映射即拒绝切流")

# 撤销必须在任何重放之前；head16 只操作 head16 存在的表，不要求 0017 表。
revoke = """
update sessions set revoked_at=now() where revoked_at is null;
update oauth_tokens set revoked_at=now() where revoked_at is null;
update oauth_codes set consumed_at=now() where consumed_at is null;
update download_tickets set revoked_at=now() where revoked_at is null;
update preview_tickets set revoked_at=now() where revoked_at is null;
update uploads set expires_at=least(expires_at, now()) where status in ('pending','uploaded');
"""
if int(schema) >= 45:
    revoke += "update m5_tokens set revoked_at=now() where revoked_at is null; update m5_registrations set enabled=false,suspended=true,epoch=epoch+1; update m5_streams set checked_at=null;\n"
    verify.append("if exists(select from m5_tokens where revoked_at is null) or exists(select from m5_registrations where enabled or not suspended) then raise exception '未隔离 M5 授权'; end if;")
if int(schema) >= 44:
    revoke += "update write_tokens set revoked_at=now() where revoked_at is null; update write_registrations set enabled=false, epoch=epoch+1,checked_at=null;\n"
    verify.append("if exists(select from write_tokens where revoked_at is null) then raise exception '未撤销写入委托'; end if;")
if int(schema) >= 41:
    revoke += "update delegation_tokens set revoked_at=now() where revoked_at is null;\n"
    verify.append("if exists(select from delegation_tokens where revoked_at is null) then raise exception '未撤销内置委托令牌'; end if;")
if int(schema) >= 40:
    revoke += "delete from oidc_transactions;\n"
    verify.append("if exists(select from oidc_transactions) then raise exception '未清除 OIDC 待处理事务'; end if;")
if schema != "16":
    revoke += "update upload_grants set revoked_at=now() where revoked_at is null and consumed_at is null;\n"

# 撤销后活动凭据必须归零；至少保留 1 个合法活跃管理员。
verify.append("if (select count(*) from sessions where revoked_at is null) <> 0 then raise exception '撤销后仍有活动 sessions'; end if;")
verify.append("if (select count(*) from oauth_tokens where revoked_at is null) <> 0 then raise exception '撤销后仍有活动 oauth_tokens'; end if;")
verify.append("if (select count(*) from oauth_codes where consumed_at is null) <> 0 then raise exception '撤销后仍有未消费 oauth_codes'; end if;")
verify.append("if (select count(*) from download_tickets where revoked_at is null) <> 0 then raise exception '撤销后仍有活动 download_tickets'; end if;")
verify.append("if (select count(*) from preview_tickets where revoked_at is null) <> 0 then raise exception '撤销后仍有活动 preview_tickets'; end if;")
if schema != "16":
    verify.append("if (select count(*) from upload_grants where revoked_at is null and consumed_at is null) <> 0 then raise exception '撤销后仍有活动 upload_grants'; end if;")
verify.append("if (select count(*) from users where role='admin' and status='active') < 1 then raise exception '重放后无合法活跃管理员，拒绝切流'; end if;")
if int(schema) >= 42:
    revoke += "delete from oauth_decisions; update direct_streams set checked_at=null; update trusted_clients set enabled=false,epoch=epoch+1 where enabled and profile='yaji-direct-read-v1';\n"
    import re
    bindings = json.load(open(sys.argv[10], encoding="utf-8"))
    if not isinstance(bindings, list) or not bindings or not all(
            isinstance(x, str) and re.fullmatch("[0-9a-f]{64}", x) for x in bindings):
        sys.exit("无法核验管理员绑定")
    allowed = ",".join(map(lit, bindings))
    eligible = f"""select from users u join user_identities i on u.id=i.user_id
        join identity_sources s on i.issuer=s.issuer
        where u.role='admin' and u.status='active' and i.enabled
        and encode(sha256(convert_to(i.id,'UTF8')),'hex') in ({allowed})
        and (i.source<>'local' or exists(select from user_credentials c where c.user_id=u.id and c.enabled))"""
    planned = " and u.id not in (" + ",".join(excluded) + ")" if excluded else ""
    with open(sys.argv[11], "w", encoding="utf-8") as check:
        check.write(f"select exists({eligible}{planned});")
    verify.append(f"if not exists({eligible}) then raise exception '无可用管理员绑定'; end if;")
    revoke = "lock table users, user_identities, user_credentials, identity_sources in share row exclusive mode;\n" + revoke
verify.append("end $$;")

out = "begin;\n" + revoke + "\n" + "\n".join(changes_sql) + "\n" + "\n".join(verify) + "\ncommit;\n"
open(out_sql, "w", encoding="utf-8").write(out)
open(out_verify, "w", encoding="utf-8").write("\n".join(verify) + "\n")
summary = {
    "cutoverId": cutover,
    "changes": len(changes),
    "verifiedZeroChanges": bool(recon.get("verifiedZeroChanges")),
    "missingRecords": False,
    "unresolvedNotReplayed": len(noop),
    "unresolvedOperationIds": noop,
    "schema": "head" + schema,
}
json.dump(summary, open(out_summary, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
print(f"cutoverId={cutover} changes={len(changes)} unresolvedNotReplayed={len(noop)}")
PY
if (( SCHEMA_HEAD >= 42 )); then
  eligible="$(PGPASSWORD="$YAJI_DB_PASSWORD" docker exec -i -e PGPASSWORD "$PG_CONTAINER" \
    psql -XAtq -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -f - <"$PREFLIGHT")"
  [[ "$eligible" == t ]] || die "变更后无符合当前网页登录策略的活跃管理员"
  say "   重放后仍有符合网页登录策略的管理员，切流前须实际登录"
fi
CHANGE_COUNT="$(python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1],encoding="utf-8")).get("changes") or []))' "$CHANGES")"
UNRESOLVED_COUNT="$(python3 -c 'import json,sys; print(len((json.load(open(sys.argv[1],encoding="utf-8")).get("reconciliation") or {}).get("unresolvedOperations") or []))' "$CHANGES")"
VERIFIED_ZERO="$(python3 -c 'import json,sys; print("1" if (json.load(open(sys.argv[1],encoding="utf-8")).get("reconciliation") or {}).get("verifiedZeroChanges") else "0")' "$CHANGES")"
say "   撤销范围（head${SCHEMA_HEAD}）：sessions / oauth_tokens $([[ "$SCHEMA_HEAD" -ge 41 ]] && echo "/ delegation_tokens ")/ oauth_codes / download_tickets / preview_tickets / uploads$([[ "$SCHEMA_HEAD" != "16" ]] && echo " / upload_grants")"
say "   治理重放变更数：${CHANGE_COUNT}（每项必须命中恰好 1 行并在提交后复核）"
say "   对账：verifiedZeroChanges=${VERIFIED_ZERO} 结果不明未补做=${UNRESOLVED_COUNT}（只登记不执行）"

if [[ "$EXECUTE" -ne 1 ]]; then
  say "5/8 DRY-RUN：不写数据库；将执行（节选）"
  sed -n '1,10p' "$SQLFILE" | sed 's/^/   /'
  say "   未执行任何数据库写入；使用 --execute 才会执行。未执行前不得切流。"
  if [[ -n "$REPORT" ]]; then
    python3 - "$SUMMARYFILE" "$REPORT" "$PROJECT" "$SCHEMA_HEAD" "$META_HEAD" "$PG_SHA" "$RUSTFS_SHA" "$H_INSTANCE" <<'PY'
import json, sys
summary = json.load(open(sys.argv[1], encoding="utf-8"))
summary.update({"project": sys.argv[3], "actualHead": int(sys.argv[4]), "backupHead": int(sys.argv[5]),
                "postgresDumpSha256": sys.argv[6], "rustfsDataSha256": sys.argv[7],
                "instance": sys.argv[8], "dryRun": True, "result": "DRY_RUN_PASS"})
json.dump(summary, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
    chmod 600 "$REPORT" 2>/dev/null || true
    say "   报告已写入：$REPORT"
  fi
  exit 0
fi

# ---------- 5) 事务执行 ----------
say "5/8 在单个事务内执行撤销 + 治理重放（失败整体回滚）"
if ! PGPASSWORD="$YAJI_DB_PASSWORD" docker exec -i -e PGPASSWORD "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -f - <"$SQLFILE" >"$TMP/execute.out" 2>"$TMP/execute.err"; then
  cat "$TMP/execute.err" >&2 || true
  die "撤销/治理重放失败或目标未命中；事务已回滚，保持隔离"
fi
say "   执行成功"

# ---------- 6) 终态复核 ----------
say "6/8 复核撤销后活动凭据、治理终态与合法活跃管理员"
ACTIVE="$(psql_at "select
  (select count(*) from sessions where revoked_at is null) || ',' ||
  (select count(*) from oauth_tokens where revoked_at is null) || ',' ||
  (select count(*) from oauth_codes where consumed_at is null) || ',' ||
  (select count(*) from download_tickets where revoked_at is null) || ',' ||
  (select count(*) from preview_tickets where revoked_at is null)")"
IFS=',' read -r S T C D P <<<"$ACTIVE"
G=0
if [[ "$SCHEMA_HEAD" != "16" ]]; then
  G="$(psql_at "select count(*) from upload_grants where revoked_at is null and consumed_at is null")"
fi
[[ "$S$T$C$D$P$G" == "000000" ]] || die "撤销后仍有活动凭据：sessions=${S} tokens=${T} codes=${C} downloadTickets=${D} previewTickets=${P} putGrants=${G}"
ADMINS="$(psql_at "select count(*) from users where role='admin' and status='active'")"
[[ "${ADMINS:-0}" -ge 1 ]] || die "重放后无合法活跃管理员（activeAdmins=${ADMINS}）；保持隔离"
if ! PGPASSWORD="$YAJI_DB_PASSWORD" docker exec -i -e PGPASSWORD "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -f - <"$VERIFYFILE" >"$TMP/verify.out" 2>"$TMP/verify.err"; then
  cat "$TMP/verify.err" >&2 || true
  die "治理重放后状态复核失败；保持隔离，不得切流"
fi

if (( SCHEMA_HEAD >= 42 )); then
  docker exec "$APP_CONTAINER" /app/yaji-admin restore-admin-check >/dev/null ||
    die "提交后管理员登录策略复核失败，保持隔离"
fi

# ---------- 7) 报告 ----------
WORKSPACE="$(psql_at "select
  (select count(*) from works) || ',' ||
  (select count(*) from work_versions) || ',' ||
  (select count(*) from users) || ',' ||
  (select count(*) from audit)")"
IFS=',' read -r WORKS VERSIONS USERS AUDIT <<<"$WORKSPACE"
say "7/8 汇总" >/dev/null
SUMMARY="$(python3 - "$SUMMARYFILE" "$PROJECT" "$SCHEMA_HEAD" "$PG_SHA" "$RUSTFS_SHA" "$H_INSTANCE" "$S" "$T" "$C" "$D" "$P" "$G" "$ADMINS" "$WORKS" "$VERSIONS" "$USERS" "$AUDIT" <<'PY'
import json, sys
summary = json.load(open(sys.argv[1], encoding="utf-8"))
summary.update({
    "project": sys.argv[2], "actualHead": int(sys.argv[3]),
    "postgresDumpSha256": sys.argv[4], "rustfsDataSha256": sys.argv[5], "instance": sys.argv[6],
    "activeSessions": int(sys.argv[7]), "activeAccessTokens": int(sys.argv[8]),
    "unconsumedCodes": int(sys.argv[9]), "activeDownloadTickets": int(sys.argv[10]),
    "activePreviewTickets": int(sys.argv[11]), "activePutGrants": int(sys.argv[12]),
    "activeAdmins": int(sys.argv[13]), "worksRetained": int(sys.argv[14]),
    "versionsRetained": int(sys.argv[15]), "usersRetained": int(sys.argv[16]),
    "auditRetained": int(sys.argv[17]), "dryRun": False, "result": "PASS",
})
print(json.dumps(summary, ensure_ascii=False, indent=2))
PY
)"
say "8/8 切流门禁通过（未切流）"
printf '%s\n' "$SUMMARY"
if [[ -n "$REPORT" ]]; then
  printf '%s\n' "$SUMMARY" >"$REPORT"
  chmod 600 "$REPORT" 2>/dev/null || true
  say "   报告已写入：$REPORT"
fi
say "下一步：运行同版 verify-install.sh 与授权核对阶段（verify-restore.sh --auth-verify），并由独立评审核对变更单/审计/镜像 SHA 后才能切流。"
