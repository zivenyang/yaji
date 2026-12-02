#!/usr/bin/env bash
# =============================================================================
# 雅集恢复后自动核对（P4 GA / P0-01+P1-04 整改）：在全新 compose 项目上验证
# 目标实例身份、健康、迁移 head、全量版本对象、P2/P3 数据与私有权限。
#
# P1-04 整改要点：
#   - 目标 project/instance/healthz 顶层 status 必须匹配（status=ok，instance 与渲染配置一致）；
#   - verify-storage 全量版本清单：任一 noArtifacts/缺件/引用漂移/预算耗尽 → 不得 PASS；
#   - 私有授权路径 fail-closed：私有作品必须同时验证“owner 授权 200”与“匿名 404”；
#     缺少 owner 凭据时判 INCOMPLETE（退出码 3），不得 exit 0；
#   - 对象双路径：授权读取验 SHA（容器内 yaji-admin verify-storage）+ 匿名 GET/LIST 必须被拒；
#   - 任何 SKIP/不确定都判 INCOMPLETE，不冒充 PASS。
#
# 用法：
#   bash verify-restore.sh --env <restore.env> --backup <dir> --project <new-project> \
#        [--compose <compose.yml>] [--overlay <override.yml>] [--base-url http://127.0.0.1:PORT] \
#        [--object-limit 0] [--owner-cookie-file <file> | --owner-cookie <cookie>] \
#        [--json] [--report <path>]
#
# 退出码：0=全部 PASS；1=FAIL；3=INCOMPLETE（SKIP/不确定/覆盖不完整，不得视为通过）；2=用法/前置错误。
# 只读：不写数据库、不写对象存储、不修改备份目录。
# =============================================================================
set -uo pipefail
umask 022

DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
if [[ -f "$DIR/docker-compose.yml" ]]; then COMPOSE_FILE="$DIR/docker-compose.yml"; else COMPOSE_FILE="$DIR/../docker-compose.yml"; fi
BACKUP=""
PROJECT=""
OVERLAY=""
BASE_URL=""
OBJECT_LIMIT=0
JSON_OUT=0
REPORT=""
OWNER_COOKIE="${YAJI_VERIFY_OWNER_COOKIE:-}"
OWNER_COOKIE_FILE=""
ALLOW_HEAD_DRIFT="${YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT:-0}"

usage() { sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --object-limit) OBJECT_LIMIT="$2"; shift 2 ;;
    --owner-cookie) OWNER_COOKIE="$2"; shift 2 ;;
    --owner-cookie-file) OWNER_COOKIE_FILE="$2"; shift 2 ;;
    --report) REPORT="$2"; shift 2 ;;
    --json) JSON_OUT=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1（--help 查看用法）" >&2; exit 2 ;;
  esac
done

fail() { printf 'FAIL  %s\n' "$*" >&2; exit 2; }
need() { [[ -n "${2:-}" ]] || { echo "必须提供 $1" >&2; exit 2; }; }

need --backup "$BACKUP"
need --project "$PROJECT"
[[ "$PROJECT" != "yaji" ]] || fail "拒绝核对默认项目 yaji；恢复目标必须是新项目名"
[[ -f "$ENV_FILE" ]] || fail "缺少目标配置：$ENV_FILE"
[[ -f "$COMPOSE_FILE" ]] || fail "缺少 compose：$COMPOSE_FILE"
[[ -f "$BACKUP/metadata.json" ]] || fail "备份缺少 metadata.json"
command -v python3 >/dev/null 2>&1 || fail "需要 python3 解析 metadata/JSON"
command -v curl >/dev/null 2>&1 || fail "需要 curl 做健康/匿名权限检查"
if [[ -n "$OWNER_COOKIE_FILE" ]]; then
  [[ -f "$OWNER_COOKIE_FILE" ]] || fail "owner cookie 文件不存在：$OWNER_COOKIE_FILE"
  OWNER_COOKIE="$(tr -d '\r\n' <"$OWNER_COOKIE_FILE")"
fi

COMPOSE=(docker compose --profile stack --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || fail "overlay 不存在：$OVERLAY"
  COMPOSE+=(-f "$OVERLAY")
fi
had_fail=0
uncertain=0
declare -a RESULTS=()
pass() { RESULTS+=("PASS|$1|$2"); printf 'PASS  %s  %s\n' "$1" "$2"; }
checkfail() { RESULTS+=("FAIL|$1|$2"); printf 'FAIL  %s  %s\n' "$1" "$2"; had_fail=1; }
incomplete() { RESULTS+=("INCOMPLETE|$1|$2"); printf 'INCOMPLETE  %s  %s\n' "$1" "$2"; uncertain=1; }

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
meta_instance="$(meta_get instanceId)"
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

db_scalar() {
  "${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "$1" 2>/dev/null | tr -d '[:space:]'
}
db_table_count() {
  local table="$1" exists
  exists="$(db_scalar "select to_regclass('public.${table}') is not null")"
  if [[ "$exists" == "t" ]]; then db_scalar "select count(*) from public.${table}"; else echo 0; fi
}

# ---------------------------------------------------------------------------
# 0. 目标 project / 容器身份 / 卷身份
# ---------------------------------------------------------------------------
echo "== 恢复实例核对：project=${PROJECT} backup=${BACKUP} =="
ps_json="$("${COMPOSE[@]}" ps --format json 2>/dev/null || true)"
if [[ -z "$ps_json" ]]; then checkfail "compose_project" "无法读取 compose 项目容器（project=${PROJECT}）"; fi
for svc in postgres rustfs app frontend; do
  line="$(printf '%s' "$ps_json" | python3 -c '
import json,sys
svc=sys.argv[1]
raw=sys.stdin.read().strip()
data=[]
if raw:
    try:
        data=json.loads(raw)
    except Exception:
        data=[]
        for line in raw.splitlines():
            line=line.strip()
            if not line: continue
            try: data.append(json.loads(line))
            except Exception: pass
if isinstance(data, dict): data=[data]
for r in data:
    if r.get("Service")==svc:
        print("%s|%s|%s" % (r.get("State",""), r.get("Project",""), r.get("Name","")))
        break
' "$svc" 2>/dev/null)"
  state="${line%%|*}"; rest="${line#*|}"; project_label="${rest%%|*}"
  if [[ "$state" == "running" && "$project_label" == "$PROJECT" ]]; then
    pass "container_$svc" "服务 $svc running 且 project=${PROJECT}"
  else
    checkfail "container_$svc" "服务 $svc state=${state:-missing} project=${project_label:-missing}（期望 running/${PROJECT}）"
  fi
done
# 目标卷必须是本项目、local、无自定义 options；容器实际挂载目标必须匹配。
vol_expect="$("${COMPOSE[@]}" config --format json 2>/dev/null | python3 -c '
import json,sys
cfg=json.load(sys.stdin)
project=sys.argv[1] if len(sys.argv)>1 else ""
for svc,want_target in (("postgres","/var/lib/postgresql/data"),("rustfs","/data")):
    svc_cfg=cfg.get("services",{}).get(svc) or {}
    for vol in svc_cfg.get("volumes") or []:
        if isinstance(vol,dict) and vol.get("type")=="volume":
            print("%s|%s|%s" % (svc, vol.get("source",""), vol.get("target","")))
' )"
while IFS='|' read -r svc src target; do
  [[ -n "${svc:-}" ]] || continue
  runtime="${PROJECT}_${src}"
  if [[ "$svc" == "postgres" && "$target" != "/var/lib/postgresql/data" ]] || [[ "$svc" == "rustfs" && "$target" != "/data" ]]; then
    checkfail "volume_target_$svc" "渲染挂载目标=$target 预期不匹配"; continue
  fi
  inspect="$(docker volume inspect "$runtime" 2>/dev/null || true)"
  if [[ -z "$inspect" ]]; then
    checkfail "volume_$svc" "实际卷不存在：$runtime"; continue
  fi
  driver="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(d.get("Driver",""))' 2>/dev/null)"
  opts="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(json.dumps(d.get("Options") or {}))' 2>/dev/null)"
  labels="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(json.dumps(d.get("Labels") or {}))' 2>/dev/null)"
  mountpoint="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(d.get("Mountpoint",""))' 2>/dev/null)"
  labels_ok="$(printf '%s' "$labels" | python3 -c 'import json,sys;d=json.load(sys.stdin);print("1" if d.get("com.docker.compose.project")==sys.argv[1] else "0")' "$PROJECT" 2>/dev/null)"
  rootdir="$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)"
  mount_ok=0
  [[ -n "$mountpoint" && -n "$rootdir" && "$mountpoint" == "$rootdir"/* ]] && mount_ok=1
  cname="$(printf '%s' "$ps_json" | python3 -c '
import json,sys
svc=sys.argv[1]
raw=sys.stdin.read().strip()
data=[]
if raw:
    try: data=json.loads(raw)
    except Exception:
        for line in raw.splitlines():
            line=line.strip()
            if not line: continue
            try: data.append(json.loads(line))
            except Exception: pass
if isinstance(data,dict): data=[data]
for r in data:
    if r.get("Service")==svc: print(r.get("Name","")); break
' "$svc" 2>/dev/null)"
  mounted="$(docker inspect -f '{{json .Mounts}}' "$cname" 2>/dev/null | python3 -c '
import json,sys
want=sys.argv[1]
data=json.load(sys.stdin)
for m in data:
    if m.get("Type")=="volume" and m.get("Destination")==want:
        print(m.get("Name",""))
        break
' "$target" 2>/dev/null)"
  if [[ "$driver" == "local" && "$opts" == "{}" && "$labels_ok" == "1" && "$mount_ok" == "1" && "$mounted" == "$runtime" ]]; then
    pass "volume_$svc" "卷 $runtime driver=local options={} labels=project mount=$target"
  else
    checkfail "volume_$svc" "卷校验失败 runtime=$runtime driver=$driver options=$opts labelsProject=$labels_ok mountpoint=$mountpoint containerMount=${mounted:-none}"
  fi
done <<<"$vol_expect"

# ---------------------------------------------------------------------------
# 1. 健康：顶层 status=ok + instance 与渲染配置一致
# ---------------------------------------------------------------------------
if [[ -z "$BASE_URL" ]]; then
  port="$("${COMPOSE[@]}" port frontend 80 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  if [[ -n "$port" ]]; then BASE_URL="http://127.0.0.1:${port}"; fi
fi
if [[ -z "$BASE_URL" ]]; then
  BASE_URL="$(sed -n 's/^YAJI_PUBLIC_ORIGIN=//p' "$ENV_FILE" | tail -1)"
fi
expected_instance="$("${COMPOSE[@]}" config --format json 2>/dev/null | python3 -c '
import json,sys
cfg=json.load(sys.stdin)
env=(cfg.get("services",{}).get("app") or {}).get("environment") or {}
if isinstance(env, list):
    env=dict(x.split("=",1) for x in env if "=" in x)
print(env.get("YAJI_INSTANCE_ID",""))
' 2>/dev/null)"
if [[ -n "$BASE_URL" ]]; then
  health_body="$(curl -sS --max-time 10 "$BASE_URL/healthz" 2>/dev/null || true)"
  health_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/healthz" 2>/dev/null || echo 000)"
  health_parsed="$(printf '%s' "$health_body" | python3 -c '
import json,sys
try:
    d=json.load(sys.stdin)
except Exception:
    print("ERR|||")
    raise SystemExit(0)
print("OK|%s|%s|%s" % (d.get("status",""), d.get("instance",""), json.dumps(d.get("dependencies") or {}, sort_keys=True)))
' 2>/dev/null || echo "ERR|||")"
  if [[ "$health_parsed" == OK\|* ]]; then
    IFS='|' read -r _ hstatus hinstance hdeps <<<"$health_parsed"
    if [[ "$health_code" == "200" && "$hstatus" == "ok" ]]; then
      pass "healthz" "GET /healthz=200 status=ok"
    else
      checkfail "healthz" "GET /healthz=$health_code status=${hstatus:-missing}（degraded/unhealthy 不得 PASS）"
    fi
    if [[ -n "$expected_instance" && "$hinstance" == "$expected_instance" ]]; then
      pass "instance" "healthz.instance=$hinstance 与渲染配置一致"
    else
      checkfail "instance" "healthz.instance=${hinstance:-missing} 渲染配置=${expected_instance:-missing}"
    fi
    if [[ -n "$meta_instance" ]]; then
      if [[ "$hinstance" == "$meta_instance" ]]; then
        pass "instance_metadata" "healthz.instance 与备份 metadata instanceId 一致"
      else
        echo "WARN  instance_metadata  healthz.instance=$hinstance 备份 instanceId=${meta_instance}（恢复可显式更换实例 ID，记录差异）"
      fi
    fi
    # 依赖不得在“顶层 ok”下伪装：objectStorage/database 必须 ok；migrations.ok=false 不允许。
    deps_ok="$(printf '%s' "$hdeps" | python3 -c '
import json,sys
try: d=json.load(sys.stdin)
except Exception: print("ERR"); raise SystemExit(0)
problems=[]
if not (d.get("database") or {}).get("ok"): problems.append("database")
if not (d.get("objectStorage") or {}).get("ok"): problems.append("objectStorage")
if not (d.get("migrations") or {}).get("ok"): problems.append("migrations")
print("OK" if not problems else "BAD:"+",".join(problems))
' 2>/dev/null)"
    if [[ "$deps_ok" == "OK" ]]; then
      pass "healthz_dependencies" "database/objectStorage/migrations 依赖均 ok"
    else
      checkfail "healthz_dependencies" "关键依赖异常：$deps_ok"
    fi
  else
    checkfail "healthz" "GET $BASE_URL/healthz 响应不可解析或非 200（code=${health_code}）"
  fi
else
  checkfail "healthz" "无法确定 base URL（--base-url 或 env YAJI_PUBLIC_ORIGIN）"
fi

# ---------------------------------------------------------------------------
# 2. 迁移 head（与备份 metadata 对齐）
# ---------------------------------------------------------------------------
if [[ -n "$meta_head" && "$meta_head" != "0" ]]; then
  mig_json="$("${COMPOSE[@]}" exec -T app /app/yaji-admin migrate-status -json 2>/dev/null || true)"
  mig_parsed="$(printf '%s' "$mig_json" | python3 -c '
import json,sys
try: d=json.load(sys.stdin)
except Exception: print("ERR|"); raise SystemExit(0)
print("OK|%s|%s|%s|%s" % (d.get("appliedHead",""), d.get("pending",""), d.get("upToDate",""), ",".join(str(x) for x in (d.get("checksumMismatches") or []))))
' 2>/dev/null || echo "ERR|")"
  if [[ "$mig_parsed" == OK\|* ]]; then
    IFS='|' read -r _ applied pending uptodate mismatch <<<"$mig_parsed"
    if [[ "$applied" == "$meta_head" && "$pending" == "0" && "$uptodate" == "True" && -z "$mismatch" ]]; then
      pass "migration_head" "appliedHead=$applied pending=0 upToDate=true checksum=ok"
    elif [[ "$ALLOW_HEAD_DRIFT" == "1" && "$pending" == "0" && -z "$mismatch" ]]; then
      printf 'WARN  migration_head  appliedHead=%s 与备份 %s 不同（显式允许 drift）\n' "$applied" "$meta_head"
      pass "migration_head" "appliedHead=${applied}（允许 drift）"
    else
      checkfail "migration_head" "appliedHead=$applied 备份=$meta_head pending=$pending upToDate=$uptodate checksumMismatch=[$mismatch]"
    fi
  else
    checkfail "migration_head" "migrate-status 无法读取（app 容器内 /app/yaji-admin 不可用？）"
  fi
else
  incomplete "migration_head" "旧版备份 metadata 无 migrationHead，无法判定"
fi

# ---------------------------------------------------------------------------
# 3. 全量版本对象清单（授权路径：容器内 verify-storage）
# ---------------------------------------------------------------------------
if [[ "${meta_versions:-0}" != "0" ]]; then
  stor_json="$("${COMPOSE[@]}" exec -T app /app/yaji-admin verify-storage -json -object-limit "$OBJECT_LIMIT" 2>/dev/null || true)"
  stor_parsed="$(printf '%s' "$stor_json" | python3 -c '
import json,sys
try: d=json.load(sys.stdin)
except Exception: print("ERR|"); raise SystemExit(0)
print("OK|%s|%s|%s|%s|%s|%s|%s|%s|%s" % (
  d.get("verdict",""), d.get("totalVersions",0), d.get("objectsChecked",0),
  d.get("failureCount",0), d.get("versionsWithoutArtifacts",0),
  "1" if d.get("budgetExhausted") else "0",
  len(d.get("missingBlobRows") or []), len(d.get("refCountDrift") or []),
  d.get("unverifiedVersions",0)))
' 2>/dev/null || echo "ERR|")"
  if [[ "$stor_parsed" == OK\|* ]]; then
    IFS='|' read -r _ verdict total objects failures noartifacts budget missrefs drift unverified <<<"$stor_parsed"
    if [[ "$verdict" == "OK" && "$failures" == "0" && "$missrefs" == "0" && "$drift" == "0" && "$noartifacts" == "0" && "$budget" == "0" && "$unverified" == "0" ]]; then
      pass "object_sha256" "全量版本=$total 对象=${objects}：SHA-256/大小/引用/无清单全部通过"
    else
      checkfail "object_sha256" "verdict=$verdict total=$total objects=$objects failureCount=$failures noArtifacts=$noartifacts budgetExhausted=$budget missingBlobRows=$missrefs refDrift=$drift unverified=$unverified"
    fi
    if [[ "$total" != "$meta_versions" ]]; then
      checkfail "object_version_scope" "verify-storage 清单版本=$total 与备份 workVersions=$meta_versions 不一致（覆盖不完整）"
    else
      pass "object_version_scope" "全量清单版本与备份一致（${total}）"
    fi
  else
    checkfail "object_sha256" "verify-storage 无法读取（app 容器内 /app/yaji-admin 不可用？）"
  fi
else
  incomplete "object_sha256" "备份无版本记录，无法做对象 SHA 核对"
fi

# ---------------------------------------------------------------------------
# 4. 表计数：核心表精确；P3 聚合按语义容忍
# ---------------------------------------------------------------------------
check_count_exact() {
  local id="$1" label="$2" table="$3" want="$4" got
  got="$(db_table_count "$table")"
  if [[ -z "$want" ]]; then incomplete "$id" "备份无 $table 计数"; return; fi
  if [[ "$got" == "$want" ]]; then pass "$id" "$label restored=$got"; else checkfail "$id" "$label restored=${got:-?} 备份=$want"; fi
}
check_count_atleast() {
  local id="$1" label="$2" table="$3" want="$4" got
  got="$(db_table_count "$table")"
  if [[ -z "$want" ]]; then incomplete "$id" "备份无 $table 计数"; return; fi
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

# ---------------------------------------------------------------------------
# 5. 私有权限双路径：owner 授权 200 + 匿名 404；对象匿名 GET/LIST 必须被拒
# ---------------------------------------------------------------------------
private_id="$(db_scalar "select id from works where visibility='private' order by id limit 1")"
if [[ -n "$private_id" ]]; then
  if [[ -z "$OWNER_COOKIE" ]]; then
    incomplete "private_owner_200" "存在私有作品但未提供 owner cookie（--owner-cookie-file / YAJI_VERIFY_OWNER_COOKIE）；fail-closed 不得 PASS"
  else
    me_body="$(curl -sS --max-time 10 -H "Cookie: $OWNER_COOKIE" "$BASE_URL/api/me" 2>/dev/null || true)"
    me_id="$(printf '%s' "$me_body" | python3 -c '
import json,sys
try:
    d=json.load(sys.stdin)
    u=d.get("user") or d
    print(u.get("id",""))
except Exception:
    print("")
' 2>/dev/null)"
    if [[ -z "$me_id" ]]; then
      checkfail "private_owner_200" "owner cookie 无效（/api/me 未返回用户）"
    else
      owned_private="$(db_scalar "select id from works where id='$private_id' and owner_id='$me_id'")"
      if [[ -z "$owned_private" ]]; then
        checkfail "private_owner_200" "cookie 用户 $me_id 不是私有作品 $private_id 的 owner，无法证明授权路径"
      else
        owner_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -H "Cookie: $OWNER_COOKIE" "$BASE_URL/api/works/$private_id" 2>/dev/null || echo 000)"
        anon_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/api/works/$private_id" 2>/dev/null || echo 000)"
        if [[ "$owner_code" == "200" ]]; then pass "private_owner_200" "owner 授权访问私有作品=200"; else checkfail "private_owner_200" "owner 授权访问私有作品=$owner_code"; fi
        if [[ "$anon_code" == "404" ]]; then pass "private_work_404" "匿名访问私有作品=404"; else checkfail "private_work_404" "匿名访问私有作品=${anon_code}（期望 404）"; fi
      fi
    fi
  fi
else
  incomplete "private_work_dual_path" "备份无私有作品，无法验证私有双路径"
fi

blob_digest="$(db_scalar "select sha256 from blobs limit 1")"
if [[ -n "$blob_digest" ]]; then
  digest="${blob_digest#sha256:}"
  obj_key="blobs/sha256/${digest:0:2}/${digest:2:2}/${digest}"
  anon_out="$("${COMPOSE[@]}" exec -T rustfs wget -S -O /dev/null "http://127.0.0.1:9000/yaji/${obj_key}" 2>&1 || true)"
  if [[ "$anon_out" == *"403"* || "$anon_out" == *"404"* ]]; then
    pass "bucket_private_object" "对象匿名 GET 被拒（403/404）"
  elif [[ "$anon_out" == *"200"* ]]; then
    checkfail "bucket_private_object" "对象匿名 GET 返回 200：bucket/对象可公开读取"
  else
    checkfail "bucket_private_object" "无法判定匿名 GET 结果"
  fi
  list_out="$("${COMPOSE[@]}" exec -T rustfs wget -S -O /dev/null "http://127.0.0.1:9000/yaji?list-type=2" 2>&1 || true)"
  if [[ "$list_out" == *"403"* || "$list_out" == *"401"* ]]; then
    pass "bucket_private_list" "匿名 LIST 被拒（401/403）"
  else
    checkfail "bucket_private_list" "匿名 LIST 未被拒绝（匿名桶权限过宽）"
  fi
else
  incomplete "bucket_private_object" "备份无 blobs 对象，无法验证对象私有权限"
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
print(json.dumps({
    "checks": rows,
    "failures": sum(1 for r in rows if r["status"]=="FAIL"),
    "incomplete": sum(1 for r in rows if r["status"]=="INCOMPLETE"),
    "passed": sum(1 for r in rows if r["status"]=="PASS"),
}, ensure_ascii=False))
' 2>/dev/null || echo '{}')"
if [[ -n "$REPORT" ]]; then
  printf '%s\n' "$json_files" >"$REPORT" 2>/dev/null || fail "无法写报告：$REPORT"
fi
if [[ "$JSON_OUT" == "1" ]]; then printf '%s\n' "$json_files"; fi
echo "== 汇总：failures=${had_fail} incomplete=${uncertain} =="
if [[ "$had_fail" -ne 0 ]]; then
  echo "恢复核对 FAIL：请保留恢复实例现场并按 FAIL 项修复或重新恢复。"
  exit 1
fi
if [[ "$uncertain" -ne 0 ]]; then
  echo "恢复核对 INCOMPLETE：存在 SKIP/不确定项，不得视为 PASS（退出码 3）。"
  exit 3
fi
echo "恢复核对通过：目标身份/健康/迁移 head/全量对象 SHA-256/P2P3 计数/私有双路径全部 PASS。"
exit 0
