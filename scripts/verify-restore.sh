#!/usr/bin/env bash
# =============================================================================
# 雅集恢复后自动核对（P4 GA）：在全新 compose 项目上验证恢复数据完整、可读、不可泄露。
#
# 核对项：
#   1) 实例健康：GET <base>/healthz 返回 200；
#   2) 迁移 head：restored appliedHead == 备份 metadata.migrationHead.version，pending=0；
#      （允许显式 YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT=1 接受“用新镜像恢复旧备份并自动迁移”）
#   3) 固定版本对象 SHA-256：容器内 /app/yaji-admin verify-storage 回读 dist/manifest/files
#      并校验摘要/大小/blobs 引用行（抽样上限 --limit/--object-limit）；
#   4) 表计数：works/work_versions/issues/reports/notifications/audit/blobs/uploads 与备份一致；
#      P3 analytics 事件/日表 >= 备份、计数基线 == 备份、analytics job 状态存在；
#   5) 私有权限：私有作品匿名访问 404；对象存储匿名 GET 非 200。
#
# 用法：
#   bash verify-restore.sh --env <restore.env> --backup <dir> --project <new-project> \
#        [--compose <compose.yml>] [--overlay <override.yml>] [--base-url http://127.0.0.1:PORT] \
#        [--limit 50] [--object-limit 500] [--json] [--report <path>]
#
# 退出码：0=全部通过（SKIP 单独列出，不计为 PASS）；1=核对失败；2=用法/前置错误。
# 只读：不写数据库、不写对象存储、不修改备份目录。
# =============================================================================
set -uo pipefail
umask 022

DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
COMPOSE_FILE="$DIR/../docker-compose.yml"
BACKUP=""
PROJECT=""
OVERLAY=""
BASE_URL=""
LIMIT=50
OBJECT_LIMIT=500
JSON_OUT=0
REPORT=""
ALLOW_HEAD_DRIFT="${YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT:-0}"

usage() { sed -n '2,28p' "$0" | sed 's/^# \{0,1\}//'; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --limit) LIMIT="$2"; shift 2 ;;
    --object-limit) OBJECT_LIMIT="$2"; shift 2 ;;
    --report) REPORT="$2"; shift 2 ;;
    --json) JSON_OUT=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1（--help 查看用法）" >&2; exit 2 ;;
  esac
done

fail() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }
need() { [[ -n "${2:-}" ]] || { echo "必须提供 $1" >&2; exit 2; }; }

need --backup "$BACKUP"
need --project "$PROJECT"
[[ "$PROJECT" != "yaji" ]] || fail "拒绝核对默认项目 yaji；恢复目标必须是新项目名"
[[ -f "$ENV_FILE" ]] || { echo "缺少目标配置：$ENV_FILE" >&2; exit 2; }
[[ -f "$COMPOSE_FILE" ]] || { echo "缺少 compose：$COMPOSE_FILE" >&2; exit 2; }
[[ -f "$BACKUP/metadata.json" ]] || { echo "备份缺少 metadata.json" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "需要 python3 解析 metadata/JSON" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "需要 curl 做健康/匿名权限检查" >&2; exit 2; }

COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 2; }
  COMPOSE+=(-f "$OVERLAY")
fi
had_fail=0
skipped=0
declare -a RESULTS=()
pass() { RESULTS+=("PASS|$1|$2"); printf 'PASS  %s  %s\n' "$1" "$2"; }
checkfail() { RESULTS+=("FAIL|$1|$2"); printf 'FAIL  %s  %s\n' "$1" "$2"; had_fail=1; }
skip() { RESULTS+=("SKIP|$1|$2"); skipped=$((skipped + 1)); printf 'SKIP  %s  %s\n' "$1" "$2"; }

meta_get() { python3 - "$BACKUP/metadata.json" "$1" <<'PY'
import json, sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
path = sys.argv[2].split(".")
cur = payload
for part in path:
    if isinstance(cur, dict) and part in cur:
        cur = cur[part]
    else:
        print("")
        raise SystemExit(0)
if isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
elif isinstance(cur, bool):
    print("true" if cur else "false")
else:
    print(cur)
PY
}

meta_format="$(meta_get formatVersion)"
meta_head="$(meta_get migrationHead.version)"
meta_works="$(meta_get tableCounts.works)"
meta_versions="$(meta_get tableCounts.workVersions)"
meta_issues="$(meta_get tableCounts.issues)"
meta_reports="$(meta_get tableCounts.reports)"
meta_notifications="$(meta_get tableCounts.notifications)"
meta_audit="$(meta_get tableCounts.audit)"
meta_events="$(meta_get tableCounts.analyticsEvents)"
meta_stats_daily="$(meta_get tableCounts.workStatsDaily)"
meta_stats_baseline="$(meta_get tableCounts.workStatsBaseline)"
meta_blobs="$(meta_get tableCounts.blobs)"
meta_uploads="$(meta_get tableCounts.uploads)"
meta_manifest_versions="$(meta_get objectStats.versionsWithManifest)"

db_scalar() {
  "${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "$1" 2>/dev/null | tr -d '[:space:]'
}
db_table_count() {
  local table="$1" exists
  exists="$(db_scalar "select to_regclass('public.${table}') is not null")"
  if [[ "$exists" == "t" ]]; then db_scalar "select count(*) from public.${table}"; else echo 0; fi
}

# ---------------------------------------------------------------------------
# 0. 容器状态与健康
# ---------------------------------------------------------------------------
echo "== 恢复实例核对：project=${PROJECT} backup=${BACKUP} =="
for svc in postgres rustfs app frontend; do
  state="$("${COMPOSE[@]}" ps --format '{{.Service}}={{.State}}' 2>/dev/null | awk -F= -v s="$svc" '$1==s{print $2}')"
  if [[ "$state" == "running" ]]; then pass "container_$svc" "服务 $svc running"; else checkfail "container_$svc" "服务 $svc 状态=${state:-missing}"; fi
done
if [[ -z "$BASE_URL" ]]; then
  port="$("${COMPOSE[@]}" port frontend 80 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  if [[ -n "$port" ]]; then BASE_URL="http://127.0.0.1:${port}"; fi
fi
if [[ -z "$BASE_URL" ]]; then
  BASE_URL="$(sed -n 's/^YAJI_PUBLIC_ORIGIN=//p' "$ENV_FILE" | tail -1)"
fi
if [[ -n "$BASE_URL" ]]; then
  health_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/healthz" 2>/dev/null || echo 000)"
  if [[ "$health_code" == "200" ]]; then pass "healthz" "GET $BASE_URL/healthz = 200"; else checkfail "healthz" "GET $BASE_URL/healthz = $health_code"; fi
else
  checkfail "healthz" "无法确定 base URL（--base-url 或 env YAJI_PUBLIC_ORIGIN）"
fi

# ---------------------------------------------------------------------------
# 1. 迁移 head
# ---------------------------------------------------------------------------
if [[ -n "$meta_head" && "$meta_head" != "0" ]]; then
  mig_json="$("${COMPOSE[@]}" exec -T app /app/yaji-admin migrate-status -json 2>/dev/null || true)"
  mig_parsed="$(printf '%s' "$mig_json" | python3 -c '
import json,sys
try:
    d=json.load(sys.stdin)
except Exception:
    print("ERR|")
    raise SystemExit(0)
print("OK|%s|%s|%s|%s" % (d.get("appliedHead",""), d.get("pending",""), d.get("upToDate",""), ",".join(str(x) for x in (d.get("checksumMismatches") or []))))
' 2>/dev/null || echo "ERR|")"
  if [[ "$mig_parsed" == OK\|* ]]; then
    IFS='|' read -r _ applied pending uptodate mismatch <<<"$mig_parsed"
    if [[ "$applied" == "$meta_head" && "$pending" == "0" && "$uptodate" == "True" && -z "$mismatch" ]]; then
      pass "migration_head" "appliedHead=$applied pending=0 upToDate=true checksum=ok"
    elif [[ "$ALLOW_HEAD_DRIFT" == "1" && "$pending" == "0" && -z "$mismatch" ]]; then
      printf 'WARN  migration_head  appliedHead=%s 与备份 %s 不同（显式允许 drift；请确认是升级恢复）\n' "$applied" "$meta_head"
      pass "migration_head" "appliedHead=${applied}（允许 drift）"
    else
      checkfail "migration_head" "appliedHead=$applied 备份=$meta_head pending=$pending upToDate=$uptodate checksumMismatch=[$mismatch]"
    fi
  else
    checkfail "migration_head" "migrate-status 无法读取（app 容器内 /app/yaji-admin 不可用？）"
  fi
else
  skip "migration_head" "旧版备份 metadata 无 migrationHead（formatVersion=${meta_format:-1}）"
fi

# ---------------------------------------------------------------------------
# 2. 固定版本对象 SHA-256（容器内 verify-storage，只读）
# ---------------------------------------------------------------------------
if [[ "${meta_versions:-0}" != "0" ]]; then
  stor_json="$("${COMPOSE[@]}" exec -T app /app/yaji-admin verify-storage -json -limit "$LIMIT" -object-limit "$OBJECT_LIMIT" 2>/dev/null || true)"
  stor_parsed="$(printf '%s' "$stor_json" | python3 -c '
import json,sys
try:
    d=json.load(sys.stdin)
except Exception:
    print("ERR|")
    raise SystemExit(0)
print("OK|%s|%s|%s|%s|%s" % (d.get("versionsChecked",0), d.get("objectsChecked",0), len(d.get("failures") or []), len(d.get("missingBlobRows") or []), len(d.get("refCountZero") or [])))
' 2>/dev/null || echo "ERR|")"
  if [[ "$stor_parsed" == OK\|* ]]; then
    IFS='|' read -r _ sver sobj sfail smiss sref <<<"$stor_parsed"
    if [[ "$sfail" == "0" && "$smiss" == "0" && "$sref" == "0" && "$sobj" != "0" ]]; then
      pass "object_sha256" "核对版本=$sver 对象=$sobj SHA-256/大小/blobs 引用全部一致"
    else
      checkfail "object_sha256" "版本=$sver 对象=$sobj 失败=$sfail 缺blobs行=$smiss ref_count0=$sref"
    fi
    if [[ "$sver" -lt "$meta_versions" ]]; then
      printf 'WARN  object_sha256  仅抽样 %s/%s 个版本（--limit 可调大）\n' "$sver" "$meta_versions"
    fi
  else
    checkfail "object_sha256" "verify-storage 无法读取（app 容器内 /app/yaji-admin 不可用？）"
  fi
else
  skip "object_sha256" "备份中无固定版本对象（workVersions=0）"
fi

# ---------------------------------------------------------------------------
# 3. 表计数：核心表精确一致，P3 聚合按语义容忍
# ---------------------------------------------------------------------------
check_count_exact() {
  local id="$1" label="$2" table="$3" want="$4" got
  got="$(db_table_count "$table")"
  if [[ -z "$want" ]]; then skip "$id" "旧版备份无 $table 计数"; return; fi
  if [[ "$got" == "$want" ]]; then pass "$id" "$label restored=$got"; else checkfail "$id" "$label restored=${got:-?} 备份=$want"; fi
}
check_count_atleast() {
  local id="$1" label="$2" table="$3" want="$4" got
  got="$(db_table_count "$table")"
  if [[ -z "$want" ]]; then skip "$id" "旧版备份无 $table 计数"; return; fi
  if [[ "${got:-0}" -ge "$want" ]]; then pass "$id" "$label restored=$got >= 备份=$want"; else checkfail "$id" "$label restored=${got:-0} < 备份=$want"; fi
}
check_count_exact "count_works" "作品行数一致" "works" "$meta_works"
check_count_exact "count_versions" "版本行数一致" "work_versions" "$meta_versions"
check_count_exact "count_issues" "P2 issues 行数一致" "issues" "$meta_issues"
check_count_exact "count_reports" "P2 reports 行数一致" "reports" "$meta_reports"
check_count_exact "count_notifications" "P2 notifications 行数一致" "notifications" "$meta_notifications"
check_count_exact "count_audit" "审计行数一致" "audit" "$meta_audit"
check_count_exact "count_blobs" "blobs 行数一致" "blobs" "$meta_blobs"
check_count_exact "count_uploads" "uploads 行数一致" "uploads" "$meta_uploads"
check_count_exact "count_baseline" "P3 计数基线行数一致" "work_stats_baseline" "$meta_stats_baseline"
check_count_atleast "count_events" "P3 原始事件不少于备份" "analytics_events" "$meta_events"
check_count_atleast "count_stats_daily" "P3 日聚合不少于备份" "work_stats_daily" "$meta_stats_daily"
job_rows="$(db_scalar "select count(*) from analytics_job_state where job in ('aggregate','cleanup')")"
if [[ "${job_rows:-0}" -ge 2 ]]; then pass "p3_job_state" "analytics_job_state aggregate/cleanup 可读"; else checkfail "p3_job_state" "analytics_job_state 行数=$job_rows"; fi
if [[ "${meta_stats_baseline:-0}" != "0" ]]; then
  base_ok="$(db_scalar "select count(*) from work_stats_baseline b join works w on w.id=b.work_id")"
  if [[ "${base_ok:-0}" -ge "$meta_stats_baseline" ]]; then pass "p3_baseline_join" "基线 work 外键可联接"; else checkfail "p3_baseline_join" "基线可联接行=$base_ok < $meta_stats_baseline"; fi
fi

# ---------------------------------------------------------------------------
# 4. 私有权限：私有作品匿名 404；对象匿名 GET 非 200
# ---------------------------------------------------------------------------
private_id="$(db_scalar "select id from works where visibility='private' order by id limit 1")"
if [[ -n "$private_id" && -n "${BASE_URL:-}" ]]; then
  code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/api/works/$private_id" 2>/dev/null || echo 000)"
  if [[ "$code" == "404" ]]; then pass "private_work_404" "私有作品匿名访问 404（work=${private_id}）"; else checkfail "private_work_404" "私有作品匿名访问返回 $code（期望 404）"; fi
elif [[ -z "$private_id" ]]; then
  skip "private_work_404" "备份中无私有作品（无法验证）"
else
  checkfail "private_work_404" "无 base URL，无法验证私有作品匿名访问"
fi

blob_digest="$(db_scalar "select sha256 from blobs limit 1")"
if [[ -n "$blob_digest" ]]; then
  digest="${blob_digest#sha256:}"
  obj_key="blobs/sha256/${digest:0:2}/${digest:2:2}/${digest}"
  anon_out="$("${COMPOSE[@]}" exec -T rustfs wget -S -O /dev/null "http://127.0.0.1:9000/yaji/${obj_key}" 2>&1 || true)"
  if [[ "$anon_out" == *"403"* || "$anon_out" == *"404"* ]]; then
    pass "bucket_private" "对象匿名 GET 被拒（403/404）"
  elif [[ "$anon_out" == *"200"* ]]; then
    checkfail "bucket_private" "对象匿名 GET 返回 200：bucket/对象可公开读取"
  else
    checkfail "bucket_private" "无法确认匿名访问结果（wget 输出：$(printf '%s' "$anon_out" | head -1)）"
  fi
else
  skip "bucket_private" "备份中无 blobs 对象（无法验证私有权限）"
fi

# ---------------------------------------------------------------------------
# 汇总
# ---------------------------------------------------------------------------
json_files="$(printf '%s\n' "${RESULTS[@]}" | python3 -c '
import json,sys
rows=[]
for line in sys.stdin:
    line=line.rstrip("\n")
    if not line: continue
    status, check, detail = line.split("|", 2)
    rows.append({"status": status, "check": check, "detail": detail})
print(json.dumps({"checks": rows, "failures": sum(1 for r in rows if r["status"]=="FAIL"), "skips": sum(1 for r in rows if r["status"]=="SKIP")}, ensure_ascii=False))
' 2>/dev/null || echo '{}')"
if [[ -n "$REPORT" ]]; then
  printf '%s\n' "$json_files" >"$REPORT" 2>/dev/null || { echo "无法写报告：$REPORT" >&2; exit 2; }
fi
if [[ "$JSON_OUT" == "1" ]]; then printf '%s\n' "$json_files"; fi
echo "== 汇总：failures=${had_fail} skips=${skipped} =="
if [[ "$had_fail" -ne 0 ]]; then
  echo "恢复核对失败：请保留恢复实例现场并用备份重新恢复；未通过项见上。"
  exit 1
fi
if [[ "$skipped" -gt 0 ]]; then
  echo "恢复核对通过（含 ${skipped} 个 SKIP；SKIP 不计为 PASS，GA 门禁需人工确认）。"
else
  echo "恢复核对通过：健康/迁移 head/P2/P3 数据/对象 SHA-256/私有权限全部 PASS。"
fi
exit 0
