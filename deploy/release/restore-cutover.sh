#!/usr/bin/env bash
# =============================================================================
# 雅集恢复实例切流门禁（远程 MCP 候选 AR-6）
#
# 用途：在“备份 → 全新实例恢复 → verify-restore/verify-install”之后、切换生产
# 流量之前，强制执行旧凭据撤销与备份后治理变更重放，并复核最终状态。
#
# 安全语义（fail-closed）：
#   - 默认 dry-run：只做 head/表/输入校验并打印将执行的变更，不写库；
#   - --execute 才在单个 PostgreSQL 事务内执行撤销 + 变更重放，任一目标不命中
#     或状态未达成即整体回滚，脚本非零退出；
#   - 必须显式提供 --changes（备份后变更单，JSON）；缺失/未知 kind/空变更集
#     一律拒绝，不允许“缺证据直接切流”；
#   - 不启动/停止业务容器、不切流量、不改 env；成功后由操作员再跑
#     verify-install 并完成独立评审，方可切流。
#
# 用法：
#   bash restore-cutover.sh --env yaji.env --project yaji \
#       --changes /srv/yaji-cutover/changes.json [--execute] [--json-report FILE]
#
# changes.json 结构：
# {
#   "cutoverId": "2026-12-03T...Z",
#   "changes": [
#     {"kind":"work_takedown","workId":"wk_...","reason":"..."},
#     {"kind":"work_private","workId":"wk_..."},
#     {"kind":"work_download_disabled","workId":"wk_..."},
#     {"kind":"version_takedown","versionId":"ver_...","reason":"..."},
#     {"kind":"version_withdraw","versionId":"ver_...","reason":"..."},
#     {"kind":"user_disable","userId":"usr_...","reason":"..."},
#     {"kind":"admin_demote","userId":"usr_...","reason":"..."},
#     {"kind":"approval_cancel","approvalId":"apr_...","reason":"..."}
#   ]
# }
# 每个 kind 必须命中恰好 1 行，否则视为无法对账并保持隔离。
# =============================================================================
set -euo pipefail

DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
CHANGES=""
EXECUTE=0
REPORT=""

usage() {
  sed -n '2,40p' "$0" | sed 's/^# \{0,1\}//'
}

die() { printf '拒绝切流：%s\n' "$*" >&2; exit 2; }
say() { printf '==> %s\n' "$*"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --changes) CHANGES="$2"; shift 2 ;;
    --execute) EXECUTE=1; shift ;;
    --json-report) REPORT="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数：$1" ;;
  esac
done

[[ -f "$ENV_FILE" ]] || die "env 文件不存在：$ENV_FILE"
[[ -n "$CHANGES" && -f "$CHANGES" ]] || die "必须提供 --changes（备份后变更单 JSON）；缺失证据不得切流"
command -v docker >/dev/null 2>&1 || die "缺少 docker"
command -v python3 >/dev/null 2>&1 || die "缺少 python3（解析变更单/生成 SQL）"

set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
PROJECT="${PROJECT:-${YAJI_COMPOSE_PROJECT:-yaji}}"
DB_USER="${YAJI_DB_USER:-yaji}"
DB_NAME="${YAJI_DB_NAME:-yaji}"
PG_CONTAINER="${PROJECT}-postgres-1"
[[ -n "${YAJI_DB_PASSWORD:-}" ]] || die "YAJI_DB_PASSWORD 未配置；无法只读/受控执行数据库门禁"

docker inspect "$PG_CONTAINER" >/dev/null 2>&1 || die "PostgreSQL 容器不存在：$PG_CONTAINER（恢复实例未运行？）"

psql_at() { # sql
  docker exec -i -e PGPASSWORD="$YAJI_DB_PASSWORD" "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -tA -c "$1"
}

# ---------- 1) 目标实例与迁移 head ----------
say "1/5 校验恢复实例与迁移 head"
HEAD="$(psql_at "select coalesce(max(version),0) from schema_migrations" | tr -d '[:space:]')"
[[ "$HEAD" =~ ^[0-9]+$ ]] || die "无法读取 schema_migrations head"
(( HEAD >= 17 )) || die "恢复实例 head=${HEAD}，低于候选 0017；不得用本门禁切流"
for table in sessions oauth_tokens oauth_codes download_tickets preview_tickets uploads upload_grants notification_outbox; do
  exists="$(psql_at "select to_regclass('${table}') is not null" | tr -d '[:space:]')"
  [[ "$exists" == "t" ]] || die "缺少表 ${table}；恢复实例与候选版本不匹配"
done
say "   project=${PROJECT} head=${HEAD}（>= 0017）"

# ---------- 2) 变更单校验与 SQL 生成 ----------
say "2/5 解析备份后变更单并生成事务 SQL"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
SQLFILE="$TMP/cutover.sql"
VERIFYFILE="$TMP/verify.sql"
python3 - "$CHANGES" "$SQLFILE" "$VERIFYFILE" <<'PY'
import json, sys

src, out_sql, out_verify = sys.argv[1:4]
try:
    doc = json.load(open(src, encoding="utf-8"))
except Exception as exc:
    print(f"变更单不是合法 JSON：{exc}", file=sys.stderr)
    sys.exit(2)
changes = doc.get("changes") or []
cutover = str(doc.get("cutoverId") or "").strip()
if not cutover:
    print("变更单缺少 cutoverId", file=sys.stderr); sys.exit(2)
if not isinstance(changes, list) or len(changes) == 0:
    print("变更单 changes 为空：没有可对账的备份后变更，拒绝切流", file=sys.stderr); sys.exit(2)

def lit(v):
    if v is None:
        return "null"
    return "'" + str(v).replace("'", "''") + "'"

def req(item, key):
    v = item.get(key)
    if not isinstance(v, str) or not v.strip():
        raise ValueError(f"{item.get('kind')} 缺少 {key}")
    return v.strip()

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
        changes_sql.append(f"update users set status='disabled', updated_at=now() where id={u} and status <> 'disabled';")
        verify.append(f"if (select count(*) from users where id={u} and status='disabled') <> 1 then raise exception 'user_disable 未达成: %', {u}; end if;")
    elif kind == "admin_demote":
        u = lit(req(item, "userId"))
        changes_sql.append(f"update users set role='member', updated_at=now() where id={u} and role='admin';")
        verify.append(f"if (select count(*) from users where id={u} and role='member') <> 1 then raise exception 'admin_demote 未达成: %', {u}; end if;")
    elif kind == "approval_cancel":
        a = lit(req(item, "approvalId"))
        changes_sql.append(f"update approvals set status='denied', decision_reason={reason}, decided_at=now() where id={a} and status='pending';")
        verify.append(f"if (select count(*) from approvals where id={a} and status='denied') <> 1 then raise exception 'approval_cancel 未达成: %', {a}; end if;")
    else:
        raise ValueError(f"未知变更 kind={kind!r}；缺映射即拒绝切流")
verify.append("end $$;")

# 撤销必须在任何重放之前：旧会话/OAuth/票据/未完成上传/当前 PUT 授权
revoke = """
-- 1) 撤销全部旧 Web 会话与 OAuth 凭据（保留行/历史）
update sessions set revoked_at=now() where revoked_at is null;
update oauth_tokens set revoked_at=now() where revoked_at is null;
update oauth_codes set consumed_at=now() where consumed_at is null;
-- 2) 撤销下载/预览票据
update download_tickets set revoked_at=now() where revoked_at is null;
update preview_tickets set revoked_at=now() where revoked_at is null;
-- 3) 未完成上传过期；当前 PUT 授权撤销
update uploads set expires_at=least(expires_at, now()) where status in ('pending','uploaded');
update upload_grants set revoked_at=now() where revoked_at is null and consumed_at is null;
"""
out = "begin;\n" + revoke + "\n" + "\n".join(changes_sql) + "\n" + "\n".join(verify) + "\ncommit;\n"
open(out_sql, "w", encoding="utf-8").write(out)
open(out_verify, "w", encoding="utf-8").write("\n".join(verify) + "\n")
print(f"cutoverId={cutover} changes={len(changes)}")
PY
CHANGE_COUNT="$(python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1],encoding="utf-8")).get("changes") or []))' "$CHANGES")"
say "   撤销范围：sessions / oauth_tokens / oauth_codes / download_tickets / preview_tickets / uploads / upload_grants"
say "   治理重放变更数：${CHANGE_COUNT}（每项必须命中恰好 1 行且在提交后复核）"

if [[ "$EXECUTE" -ne 1 ]]; then
  say "3/5 DRY-RUN：不写库；将执行（节选）"
  sed -n '1,12p' "$SQLFILE" | sed 's/^/   /'
  say "   使用 --execute 才会执行；未执行前不得切流。"
  exit 0
fi

# ---------- 3) 事务执行 ----------
say "3/5 在单个事务内执行撤销 + 治理重放（失败整体回滚）"
if ! docker exec -i -e PGPASSWORD="$YAJI_DB_PASSWORD" "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -f - <"$SQLFILE" >"$TMP/execute.out" 2>"$TMP/execute.err"; then
  cat "$TMP/execute.err" >&2 || true
  die "撤销/治理重放失败或目标未命中；事务已回滚，保持隔离"
fi
say "   执行成功"

# ---------- 4) 复核：活动凭据必须归零 ----------
say "4/5 复核撤销后活动凭据与治理终态"
ACTIVE="$(psql_at "select
  (select count(*) from sessions where revoked_at is null) || ',' ||
  (select count(*) from oauth_tokens where revoked_at is null) || ',' ||
  (select count(*) from oauth_codes where consumed_at is null) || ',' ||
  (select count(*) from download_tickets where revoked_at is null) || ',' ||
  (select count(*) from preview_tickets where revoked_at is null) || ',' ||
  (select count(*) from upload_grants where revoked_at is null and consumed_at is null)")"
IFS=',' read -r S T C D P G <<<"$ACTIVE"
[[ "$S$T$C$D$P$G" == "000000" ]] || die "撤销后仍有活动凭据：sessions=${S} tokens=${T} codes=${C} downloadTickets=${D} previewTickets=${P} putGrants=${G}"
if ! docker exec -i -e PGPASSWORD="$YAJI_DB_PASSWORD" "$PG_CONTAINER" \
    psql -X -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" -f - <"$VERIFYFILE" >"$TMP/verify.out" 2>"$TMP/verify.err"; then
  cat "$TMP/verify.err" >&2 || true
  die "治理重放后状态复核失败；保持隔离，不得切流"
fi

# ---------- 5) 报告 ----------
WORKSPACE="$(psql_at "select
  (select count(*) from works) || ',' ||
  (select count(*) from work_versions) || ',' ||
  (select count(*) from users) || ',' ||
  (select count(*) from audit)")"
IFS=',' read -r WORKS VERSIONS USERS AUDIT <<<"$WORKSPACE"
SUMMARY="cutoverId=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1],encoding="utf-8")).get("cutoverId",""))' "$CHANGES")
project=${PROJECT}
head=${HEAD}
changes=${CHANGE_COUNT}
activeSessions=${S}
activeAccessTokens=${T}
unconsumedCodes=${C}
activeDownloadTickets=${D}
activePreviewTickets=${P}
activePutGrants=${G}
worksRetained=${WORKS}
versionsRetained=${VERSIONS}
usersRetained=${USERS}
auditRetained=${AUDIT}
result=PASS"
say "5/5 切流门禁通过（未切流）"
printf '%s\n' "$SUMMARY"
if [[ -n "$REPORT" ]]; then
  printf '%s\n' "$SUMMARY" >"$REPORT"
  chmod 600 "$REPORT" 2>/dev/null || true
  say "   报告已写入：$REPORT"
fi
say "下一步：运行同版 verify-install.sh，并由独立评审核对变更单/审计/镜像 SHA 后才能切流。"
