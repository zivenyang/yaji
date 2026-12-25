#!/usr/bin/env bash
# =============================================================================
# 雅集恢复后核对（AR-6 拆分：只读快照阶段 + 独立授权阶段）。
#
# 阶段 1（默认，restore.sh 自动调用）：只读快照完整性
#   - 目标 project/instance/healthz 顶层 status 必须匹配（status=ok，instance 与渲染配置一致）；
#   - migration head、全量表计数、verify-storage 全量版本对象 SHA-256/大小/引用；
#   - RustFS 匿名对象 GET/LIST 必须被拒；
#   - 不读取、不要求、不打印 owner Cookie，也不选择“任意第一条私有作品”；
#     私有授权正负控明确 DEFERRED 到治理对账/撤销后的授权核对阶段（见阶段 2），
#     不属于快照阶段 INCOMPLETE，但 Runbook 未完成阶段 2 不得切流。
#
# 阶段 2（显式 --auth-verify）：恢复目标正常登录后的授权正负控
#   - 必须显式 --private-work-id、--owner-id、--session-file；属主非管理员时另需 --admin-session-file。
#   - 用恢复目标上的正常登录接口新签发短期 Cookie 会话（fixture 合成账号），
#     不注入数据库会话、不使用生产 Cookie、不读取备份中旧会话；
#   - 核对 /api/me 属主 == --owner-id；私有作品 owner 访问 200、匿名 404；
#   - 演练后经正常 logout 撤销短期会话，并复核该 Cookie 已失效；
#   - 凭据不写入证据/报告/标准输出。
#
# 用法：
#   # 阶段 1：只读快照完整性（无 owner 凭据）
#   bash verify-restore.sh --env <restore.env> --backup <dir> --project <new-project> \
#        [--compose <compose.yml>] [--overlay <override.yml>] [--base-url http://127.0.0.1:PORT] \
#        [--object-limit 0] [--json] [--report <path>]
#   # 阶段 2：授权正负控（治理对账/撤销之后执行）
#   bash verify-restore.sh --env <restore.env> --backup <dir> --project <new-project> \
#        --auth-verify --private-work-id wk_... --owner-id usr_... \
#        --session-file <0600-file> [--admin-session-file <0600-file>] [--base-url ...] \
#        [--json] [--report <path>]
#
# 退出码：0=全部 PASS；1=FAIL；3=INCOMPLETE（SKIP/不确定/覆盖不完整，不得视为通过）；2=用法/前置错误。
# 只读：不写数据库、不写对象存储、不修改备份目录（auth 阶段仅正常登录/logout 与只读 GET）。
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
AUTH_VERIFY=0
PRIVATE_WORK_ID=""
OWNER_ID=""
SESSION_FILE=""
ADMIN_SESSION_FILE=""
ALLOW_HEAD_DRIFT="${YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT:-0}"

usage() { sed -n '2,48p' "$0" | sed 's/^# \{0,1\}//'; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --object-limit) OBJECT_LIMIT="$2"; shift 2 ;;
    --auth-verify) AUTH_VERIFY=1; shift ;;
    --private-work-id) PRIVATE_WORK_ID="$2"; shift 2 ;;
    --owner-id) OWNER_ID="$2"; shift 2 ;;
    --session-file) SESSION_FILE="$2"; shift 2 ;;
    --admin-session-file) ADMIN_SESSION_FILE="$2"; shift 2 ;;
    --report) REPORT="$2"; shift 2 ;;
    --json) JSON_OUT=1; shift ;;
    -h|--help) usage; exit 0 ;;
    --owner-cookie|--owner-cookie-file)
      echo "拒绝：--owner-cookie/--owner-cookie-file 已移除；私有授权正负控必须用 --auth-verify 在恢复目标正常登录取得短期会话，禁止复用旧/生产 Cookie。" >&2
      exit 2 ;;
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
if [[ "$AUTH_VERIFY" -eq 1 ]]; then
  need --private-work-id "$PRIVATE_WORK_ID"
  need --owner-id "$OWNER_ID"
  need --session-file "$SESSION_FILE"
  [[ "$PRIVATE_WORK_ID" =~ ^wk_[A-Za-z0-9]+$ ]] || fail "--private-work-id 格式不合法：$PRIVATE_WORK_ID"
  [[ "$OWNER_ID" =~ ^usr_[A-Za-z0-9]+$ ]] || fail "--owner-id 格式不合法：$OWNER_ID"
  python3 - "$SESSION_FILE" "$ADMIN_SESSION_FILE" <<'PYFILE' || fail "会话文件必须为本人所有的普通文件，权限 600/400"
import os, stat, sys
for path in filter(None, sys.argv[1:]):
    try:
        f = os.lstat(path)
    except OSError:
        sys.exit(1)
    if not stat.S_ISREG(f.st_mode) or f.st_uid != os.getuid() or stat.S_IMODE(f.st_mode) not in (0o600, 0o400):
        sys.exit(1)
PYFILE
  AUTH_TMP="$(mktemp -d)"
  chmod 700 "$AUTH_TMP"
  trap 'rm -rf "$AUTH_TMP"' EXIT
else
  if [[ -n "$PRIVATE_WORK_ID$OWNER_ID$SESSION_FILE$ADMIN_SESSION_FILE" ]]; then
    fail "--private-work-id/--owner-id/--session-file/--admin-session-file 只能与 --auth-verify 一起使用"
  fi
fi

COMPOSE=(docker compose --profile stack --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || fail "overlay 不存在：$OVERLAY"
  COMPOSE+=(-f "$OVERLAY")
fi
had_fail=0
uncertain=0
deferred_count=0
declare -a RESULTS=()
pass() { RESULTS+=("PASS|$1|$2"); printf 'PASS  %s  %s\n' "$1" "$2"; }
checkfail() { RESULTS+=("FAIL|$1|$2"); printf 'FAIL  %s  %s\n' "$1" "$2"; had_fail=1; }
incomplete() { RESULTS+=("INCOMPLETE|$1|$2"); printf 'INCOMPLETE  %s  %s\n' "$1" "$2"; uncertain=1; }
deferred() { RESULTS+=("DEFERRED|$1|$2"); printf 'DEFERRED  %s  %s\n' "$1" "$2"; deferred_count=$((deferred_count + 1)); }
if [[ "$AUTH_VERIFY" -eq 1 ]]; then
  echo "== 授权核对阶段（--auth-verify）：显式 workId/owner + 恢复目标正常登录短期会话 =="
else
  echo "== 快照核对阶段：只读完整性（不读取 owner Cookie；授权核对见 --auth-verify）=="
fi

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
if [[ -z "$BASE_URL" && "$AUTH_VERIFY" -eq 0 ]]; then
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
# 3. 全量版本对象清单（授权路径：容器内 verify-storage；仅快照阶段）
# ---------------------------------------------------------------------------
if [[ "$AUTH_VERIFY" -eq 0 ]]; then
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
if [[ "${meta_head:-0}" -ge 45 ]]; then
  check_count_exact count_m5_streams "M5 streams" m5_streams "$(meta_get tableCounts.m5Streams)"
  check_count_exact count_m5_registrations "M5 registrations" m5_registrations "$(meta_get tableCounts.m5Registrations)"
  check_count_exact count_m5_proofs "M5 proofs" m5_proofs "$(meta_get tableCounts.m5Proofs)"
  check_count_exact count_m5_events "M5 events" m5_events "$(meta_get tableCounts.m5Events)"
  check_count_exact count_m5_key_uses "M5 key_uses" m5_key_uses "$(meta_get tableCounts.m5KeyUses)"
  if [[ "$(db_scalar "select (select count(*) from m5_tokens where revoked_at is null)+(select count(*) from m5_registrations where enabled or not suspended)+(select count(*) from m5_streams where checked_at is not null)")" != 0 ]]; then checkfail count_m5_live "残留 M5 授权"; else pass count_m5_live "M5 已撤销并等待对账"; fi
fi
if [[ "${meta_head:-0}" -ge 44 ]]; then
  check_count_exact count_reviewed "写入步骤与结果" reviewed_steps "$(meta_get tableCounts.reviewedSteps)"
  check_count_exact count_write_events "写入事件流" write_events "$(meta_get tableCounts.writeEvents)"
  check_count_exact count_write_floors "写入失效水位" write_floors "$(meta_get tableCounts.writeFloors)"
  if [[ "$(db_scalar "select count(*) from write_tokens where revoked_at is null")" != 0 ]]; then checkfail count_write_live "残留写令牌"; else pass count_write_live "原写入令牌全部失效"; fi
fi
check_count_exact "count_works" "作品行数一致" "works" "$meta_works"
check_count_exact "count_versions" "版本行数一致" "work_versions" "$meta_versions"
check_count_exact "count_issues" "P2 issues 行数一致" "issues" "$meta_issues"
check_count_exact "count_reports" "P2 reports 行数一致" "reports" "$meta_reports"
check_count_atleast "count_notifications" "通知投递后行数不少于启动前快照" "notifications" "$meta_notifications"
if [[ "$AUTH_VERIFY" -eq 1 ]]; then
  check_count_atleast "count_audit" "重新登录后审计行数不少于快照" "audit" "$meta_audit"
else
  check_count_exact "count_audit" "审计行数一致" "audit" "$meta_audit"
fi
check_count_exact "count_blobs" "blobs 行数一致" "blobs" "$meta_blobs"
check_count_exact "count_uploads" "uploads 行数一致" "uploads" "$meta_uploads"
check_count_exact "count_baseline" "P3 计数基线行数一致" "work_stats_baseline" "$meta_stats_baseline"
check_count_atleast "count_events" "P3 原始事件不少于备份" "analytics_events" "$meta_events"
check_count_atleast "count_stats_daily" "P3 日聚合不少于备份" "work_stats_daily" "$meta_stats_daily"
job_rows="$(db_scalar "select count(*) from analytics_job_state where job in ('aggregate','cleanup')")"
if [[ "${job_rows:-0}" -ge 2 ]]; then pass "p3_job_state" "analytics_job_state aggregate/cleanup 可读"; else checkfail "p3_job_state" "analytics_job_state 行数=$job_rows"; fi
fi # AUTH_VERIFY=0：快照阶段的对象/计数核对

# ---------------------------------------------------------------------------
# 5. 只读对象桶匿名拒绝（两阶段都执行）+ 私有授权正负控（仅 --auth-verify）
# ---------------------------------------------------------------------------
if [[ "$AUTH_VERIFY" -eq 1 ]]; then
  # ---- 显式 workId + 实际 owner：缺失/不匹配一律 fail-closed ----
  db_private="$(db_scalar "select id||'|'||owner_id||'|'||visibility from works where id='$PRIVATE_WORK_ID'")"
  if [[ -z "$db_private" ]]; then
    checkfail "auth_private_work" "恢复实例不存在 --private-work-id=$PRIVATE_WORK_ID（fail-closed，不任选第一条）"
  else
    IFS='|' read -r db_wid db_owner db_vis <<<"$db_private"
    if [[ "$db_owner" == "$OWNER_ID" ]]; then
      pass "auth_private_owner" "私有作品 $db_wid 的实际 owner == --owner-id（显式核对）"
    else
      checkfail "auth_private_owner" "私有作品 $db_wid 实际 owner=$db_owner 与 --owner-id=$OWNER_ID 不匹配（fail-closed）"
    fi
    if [[ "$db_vis" == "private" ]]; then
      pass "auth_private_visibility" "作品 $db_wid visibility=private"
    else
      checkfail "auth_private_visibility" "作品 $db_wid visibility=$db_vis（期望 private；公开作品不能作为私有正例）"
    fi
  fi

  # Fresh, restore-only browser session obtained from an enabled login source. No database injection.
  [[ "$BASE_URL" == https://* ]] || fail "身份验收要求恢复目标 HTTPS origin"
  [[ "$had_fail" -eq 0 && "$BASE_URL" == "$(sed -n 's/^YAJI_PUBLIC_ORIGIN=//p' "$ENV_FILE" | tail -1)" ]] || fail "授权阶段要求已核对的恢复目标公开 origin"
  COOKIE_JAR="$AUTH_TMP/cookies.txt"
  cp "$SESSION_FILE" "$COOKIE_JAR" || fail "无法读取属主会话"
  ADMIN_JAR="$COOKIE_JAR"
  if [[ -n "$ADMIN_SESSION_FILE" ]] && ! cmp -s "$SESSION_FILE" "$ADMIN_SESSION_FILE"; then
    ADMIN_JAR="$AUTH_TMP/admin.txt"
    cp "$ADMIN_SESSION_FILE" "$ADMIN_JAR" || fail "无法读取管理员会话"
  fi
  admin_code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 -b "$ADMIN_JAR" "$BASE_URL/api/admin/overview" 2>/dev/null || echo 000)"
  if [[ "$admin_code" == 200 ]]; then
    pass "auth_admin" "管理员新会话访问管理端=200"
  else
    checkfail "auth_admin" "管理端访问失败，属主非管理员时须提供独立的 --admin-session-file"
  fi
  me_code="$(curl -sS -o "$AUTH_TMP/me.out" -w '%{http_code}' --max-time 10 -b "$COOKIE_JAR" "$BASE_URL/api/me" 2>/dev/null || echo 000)"
  me_id="$(python3 - "$AUTH_TMP/me.out" <<'PY' 2>/dev/null
import json, sys
try:
  d = json.load(open(sys.argv[1], encoding="utf-8"))
  u = d.get("user") or {}
  print(u.get("id", ""))
except Exception:
  print("")
PY
)"
  if [[ "$me_code" == "200" && "$me_id" == "$OWNER_ID" ]]; then
    pass "auth_owner_identity" "新短期会话 /api/me=200 且服务端用户 == --owner-id"
  else
    checkfail "auth_owner_identity" "新会话 /api/me=${me_code} 用户=${me_id:-missing}，与 --owner-id=${OWNER_ID} 不符"
  fi
  owner_code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 -b "$COOKIE_JAR" "$BASE_URL/api/works/$PRIVATE_WORK_ID" 2>/dev/null || echo 000)"
  anon_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$BASE_URL/api/works/$PRIVATE_WORK_ID" 2>/dev/null || echo 000)"
  if [[ "$owner_code" == "200" ]]; then pass "private_owner_200" "owner 新会话访问私有作品=200"; else checkfail "private_owner_200" "owner 新会话访问私有作品=${owner_code}"; fi
  if [[ "$anon_code" == "404" ]]; then pass "private_work_404" "匿名访问私有作品=404"; else checkfail "private_work_404" "匿名访问私有作品=${anon_code}（期望 404）"; fi

  logout_and_check() {
    local COOKIE_JAR="$1" check_prefix="$2" csrf logout_code after_code
    # ---- logout：撤销短期会话并复核 Cookie 不再可用 ----
    csrf="$(awk -F'\t' '$6=="yaji_csrf"{print $7}' "$COOKIE_JAR" 2>/dev/null | tail -1)"
    : >"$AUTH_TMP/csrf.cfg"
    if [[ "$csrf" =~ ^[A-Za-z0-9_-]+$ ]]; then
      printf 'header = "X-CSRF-Token: %s"\n' "$csrf" >"$AUTH_TMP/csrf.cfg"
    fi
    chmod 600 "$AUTH_TMP/csrf.cfg" 2>/dev/null || true
    logout_code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 -b "$COOKIE_JAR" -H "Origin: $BASE_URL" \
      -X POST --config "$AUTH_TMP/csrf.cfg" "$BASE_URL/api/auth/logout" 2>/dev/null || echo 000)"
    if [[ "$logout_code" == "200" ]]; then
      pass "${check_prefix}_session_revoked" "演练后正常 logout=200（短期会话已撤销）"
    else
      checkfail "${check_prefix}_session_revoked" "正常 logout=${logout_code}；短期会话未能撤销"
    fi
    after_code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -b "$COOKIE_JAR" "$BASE_URL/api/me" 2>/dev/null || echo 000)"
    if [[ "$after_code" == "401" ]]; then
      pass "${check_prefix}_session_after_logout" "logout 后原 Cookie 访问 /api/me=401（会话不可复用）"
    else
      checkfail "${check_prefix}_session_after_logout" "logout 后原 Cookie 访问 /api/me=${after_code}（期望 401）"
    fi
  }
  logout_and_check "$COOKIE_JAR" auth
  if [[ "$ADMIN_JAR" != "$COOKIE_JAR" ]]; then
    logout_and_check "$ADMIN_JAR" auth_admin
  fi
else
  # 快照阶段明确声明授权核对延后，不读取 owner Cookie，也不判 INCOMPLETE。
  private_total="$(db_scalar "select count(*) from works where visibility='private'")"
  if [[ "${private_total:-0}" -gt 0 ]]; then
    deferred "auth_phase" "快照阶段不读取 owner Cookie；私有作品 ${private_total} 个的 owner 200/匿名 404 正负控由治理对账/撤销后的 --auth-verify 阶段执行（缺失阶段 2 不得切流）"
  else
    deferred "auth_phase" "快照无私有作品；授权核对阶段仍需以 fixture workId + owner 验证正负控"
  fi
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
import json, sys
rows = []
for line in sys.stdin:
    line = line.rstrip("\n")
    if not line:
        continue
    status, check, detail = line.split("|", 2)
    rows.append({"status": status, "check": check, "detail": detail})
mode = "auth-verify" if sys.argv[1] == "1" else "snapshot"
print(json.dumps({
    "mode": mode,
    "checks": rows,
    "failures": sum(1 for r in rows if r["status"] == "FAIL"),
    "incomplete": sum(1 for r in rows if r["status"] == "INCOMPLETE"),
    "passed": sum(1 for r in rows if r["status"] == "PASS"),
    "deferred": sum(1 for r in rows if r["status"] == "DEFERRED"),
}, ensure_ascii=False))
' "$AUTH_VERIFY" 2>/dev/null || echo '{}')"
if [[ -n "$REPORT" ]]; then
  printf '%s\n' "$json_files" >"$REPORT" 2>/dev/null || fail "无法写报告：$REPORT"
fi
if [[ "$JSON_OUT" == "1" ]]; then printf '%s\n' "$json_files"; fi
if [[ "$AUTH_VERIFY" -eq 1 ]]; then
  echo "== 授权核对汇总：failures=${had_fail} incomplete=${uncertain} =="
  if [[ "$had_fail" -ne 0 ]]; then
    echo "授权核对 FAIL：不得切流；请保留恢复实例现场并按 FAIL 项处理（禁止注入会话/Cookie 伪造 PASS）。"
    exit 1
  fi
  if [[ "$uncertain" -ne 0 ]]; then
    echo "授权核对 INCOMPLETE：存在 SKIP/不确定项，不得视为 PASS（退出码 3）。"
    exit 3
  fi
  echo "授权核对通过：管理员访问 200、显式 workId/owner 匹配、正常登录新会话 200/匿名 404、短期会话已撤销。"
  exit 0
fi
echo "== 快照核对汇总：failures=${had_fail} incomplete=${uncertain} deferred=${deferred_count} =="
if [[ "$had_fail" -ne 0 ]]; then
  echo "快照核对 FAIL：请保留恢复实例现场并按 FAIL 项修复或重新恢复。"
  exit 1
fi
if [[ "$uncertain" -ne 0 ]]; then
  echo "快照核对 INCOMPLETE：存在 SKIP/不确定项，不得视为 PASS（退出码 3）。"
  exit 3
fi
if [[ "$deferred_count" -ne 0 ]]; then
  echo "快照核对通过（授权核对 DEFERRED）：切流前必须再执行 --auth-verify 阶段；未完成阶段 2 不得切流。"
  exit 0
fi
echo "快照核对通过：目标身份/健康/迁移 head/全量对象 SHA-256/表计数/桶匿名拒绝全部 PASS。"
exit 0
