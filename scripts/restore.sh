#!/usr/bin/env bash
# 把雅集一致备份恢复到**全新空实例**（独立数据库、对象存储卷与 compose 项目）。
#
# P0-01 整改（恢复隔离）：
#   - 只接受“本项目新建的本地命名卷 + 预期挂载目标”的渲染结果；direct bind / external /
#     自定义 name / 非 local driver / driver_opts / 错误 target 全部在首次写入前拒绝；
#   - 启动空 postgres 后用 docker volume inspect + docker inspect 实际挂载校验
#     Driver/Options/Labels/Mountpoint/容器 Destination，不只看 compose 逻辑名；
#   - 校验实际 PGDATA 与业务库为空（public 表=0、schema_migrations 不存在），不满足即拒绝；
#   - pg_restore 不使用 --clean/--if-exists，使用 --single-transaction 导入空库；
#     失败时事务回滚、源备份（postgres.dump/rustfs tar）SHA 不变；
#   - 恢复后默认自动运行 verify-restore.sh 的**只读快照阶段**（head、表计数、
#     版本对象 SHA、引用、桶匿名拒绝）；不再读取 owner Cookie，也不任选私有作品；
#   - 私有授权正负控是独立阶段：先做治理对账/撤销，再在恢复目标正常登录取得
#     新短期会话，执行 `verify-restore.sh --auth-verify --private-work-id ... --owner-id ...`；
#     禁止注入数据库会话、复用生产 Cookie 或用 --skip-verify 跳过。
#
# 用法：
#   bash restore.sh --env yaji-restore.env --backup /srv/yaji-backup/... --project yaji-restore-<ts> \
#        [--compose <compose.yml>] [--overlay <override.yml>] [--app-image <repo:tag>] \
#        [--verify-object-limit <n>] [--preflight-only] [--keep-on-failure]
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
if [[ -f "$DIR/docker-compose.yml" ]]; then COMPOSE_FILE="$DIR/docker-compose.yml"; else COMPOSE_FILE="$DIR/../docker-compose.yml"; fi
BACKUP=""
PROJECT=""
APP_IMAGE=""
OVERLAY=""
PREFLIGHT_ONLY=0
KEEP_ON_FAILURE=0
VERIFY_OBJECT_LIMIT=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --app-image) APP_IMAGE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --verify-object-limit) VERIFY_OBJECT_LIMIT="$2"; shift 2 ;;
    --skip-verify|--owner-cookie-file)
      echo "拒绝：$1 已移除。自动核对固定为只读快照阶段；私有授权核对请按 Runbook 在治理对账/撤销后运行 verify-restore.sh --auth-verify。" >&2
      exit 2 ;;
    --preflight-only) PREFLIGHT_ONLY=1; shift ;;
    --keep-on-failure) KEEP_ON_FAILURE=1; shift ;;
    -h|--help) sed -n '1,24p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[[ -n "$BACKUP" ]] || { echo "必须用 --backup 指定备份目录" >&2; exit 2; }
[[ -f "$ENV_FILE" ]] || { echo "缺少目标配置：$ENV_FILE" >&2; exit 2; }
[[ -f "$COMPOSE_FILE" ]] || { echo "缺少 compose：$COMPOSE_FILE" >&2; exit 2; }
for f in postgres.dump rustfs-data.tar.gz metadata.json; do
  [[ -f "$BACKUP/$f" ]] || { echo "备份缺少 $f" >&2; exit 2; }
done
command -v python3 >/dev/null 2>&1 || { echo "需要 python3 解析/校验 compose 与 metadata" >&2; exit 2; }

PROJECT="${PROJECT:-$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)}"
PROJECT="${PROJECT:-yaji-restore}"
if [[ "$PROJECT" == "yaji" ]]; then
  echo "拒绝恢复到默认项目 yaji；请为恢复实例指定新的项目名，避免覆盖现有实例。" >&2
  exit 1
fi
if [[ ! "$PROJECT" =~ ^[A-Za-z0-9_.-]+$ ]]; then
  echo "拒绝：--project 只能包含字母/数字/._-（当前 '$PROJECT'）" >&2; exit 1
fi
VERSION="$(sed -n 's/^YAJI_RELEASE_VERSION=//p' "$ENV_FILE" | tail -1)"
resolve_app_image() {
  [[ -n "$APP_IMAGE" ]] && return 0
  if [[ -n "$VERSION" ]]; then APP_IMAGE="yaji-app:${VERSION}"; return 0; fi
  local env_image
  env_image="$(sed -n 's/^YAJI_APP_IMAGE=//p' "$ENV_FILE" | tail -1)"
  if [[ -n "$env_image" ]]; then APP_IMAGE="$env_image"; return 0; fi
  if docker image inspect yaji-app:local >/dev/null 2>&1; then APP_IMAGE="yaji-app:local"; return 0; fi
  echo "错误：无法推导 app 镜像（env 无 YAJI_RELEASE_VERSION/YAJI_APP_IMAGE，也没有 yaji-app:local）；请 --app-image 指定。" >&2
  exit 2
}
resolve_app_image
docker image inspect "$APP_IMAGE" >/dev/null 2>&1 || { echo "找不到 app 镜像 $APP_IMAGE" >&2; exit 2; }

COMPOSE=(docker compose --profile stack --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 2; }
  COMPOSE+=(-f "$OVERLAY")
fi
PG_VOLUME="${PROJECT}_yaji-postgres"
RUSTFS_VOLUME="${PROJECT}_yaji-rustfs"

# 备份摘要：在创建任何资源之前校验，并在脚本退出时复核（源备份必须零修改）。
sha_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}
meta_value() { sed -n "s/.*\"$1\": *\"\\([^\"]*\\)\".*/\\1/p" "$BACKUP/metadata.json" | head -1; }
BACKUP_SHA_PG="$(sha_of "$BACKUP/postgres.dump")"
BACKUP_SHA_RUSTFS="$(sha_of "$BACKUP/rustfs-data.tar.gz")"
BACKUP_SHA_META="$(sha_of "$BACKUP/metadata.json")"
for pair in "postgres.dump:postgresDumpSha256:$BACKUP_SHA_PG" "rustfs-data.tar.gz:rustfsDataSha256:$BACKUP_SHA_RUSTFS"; do
  file="${pair%%:*}"; rest="${pair#*:}"; key="${rest%%:*}"; got="${rest#*:}"
  want="$(meta_value "$key")"
  if [[ -z "$want" || "$want" != "$got" ]]; then
    echo "备份摘要不匹配：$file want=${want:-missing} got=$got" >&2; exit 1
  fi
done
SOURCE_PROJECT="$(sed -n 's/.*"project": *"\([^"]*\)".*/\1/p' "$BACKUP/metadata.json" | head -1)"
if [[ -n "$SOURCE_PROJECT" && "$SOURCE_PROJECT" == "$PROJECT" ]]; then
  echo "拒绝：恢复目标 project 与备份来源相同（${PROJECT}）；恢复必须使用新项目名。" >&2
  exit 1
fi
echo "备份摘要校验通过（postgres/rustfs/metadata）"

TARGET_STARTED=0
RESTORE_OK=0
RENDERED=""
on_exit() {
  local rc=$?
  set +e
  local now_pg now_rustfs now_meta
  now_pg="$(sha_of "$BACKUP/postgres.dump" 2>/dev/null || echo ERR)"
  now_rustfs="$(sha_of "$BACKUP/rustfs-data.tar.gz" 2>/dev/null || echo ERR)"
  now_meta="$(sha_of "$BACKUP/metadata.json" 2>/dev/null || echo ERR)"
  if [[ "$now_pg" != "$BACKUP_SHA_PG" || "$now_rustfs" != "$BACKUP_SHA_RUSTFS" || "$now_meta" != "$BACKUP_SHA_META" ]]; then
    echo "FAIL  源备份 SHA 在恢复过程中发生变化（备份目录被修改）：pg=$now_pg rustfs=$now_rustfs meta=$now_meta" >&2
    rc=1
  fi
  [[ -n "$RENDERED" ]] && rm -f "$RENDERED"
  if [[ "$rc" -ne 0 && "$RESTORE_OK" -eq 0 && "$TARGET_STARTED" -eq 1 && "$KEEP_ON_FAILURE" -eq 0 ]]; then
    echo "清理失败目标项目 ${PROJECT} 的容器与卷（仅本项目；--keep-on-failure 可保留现场）…" >&2
    "${COMPOSE[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  exit "$rc"
}

# ---------------------------------------------------------------------------
# 渲染结果校验：只允许“本项目新建本地命名卷 + 预期 target”
# ---------------------------------------------------------------------------
RENDERED="$(mktemp)"
trap on_exit EXIT
if ! "${COMPOSE[@]}" config --format json >"$RENDERED" 2>/dev/null; then
  echo "拒绝：无法渲染 compose 配置（检查 --compose/--overlay/--env）" >&2; exit 1
fi
if ! python3 - "$RENDERED" "$PROJECT" <<'PY'
import json, sys
from urllib.parse import parse_qsl, urlsplit
path, project = sys.argv[1:3]
cfg = json.load(open(path))
services = cfg.get("services") or {}
volumes_decl = cfg.get("volumes") or {}
expected = {"postgres": ("yaji-postgres", "/var/lib/postgresql/data"), "rustfs": ("yaji-rustfs", "/data")}
for svc, (logical, target) in expected.items():
    svc_cfg = services.get(svc)
    if not svc_cfg:
        print(f"拒绝：compose 缺少服务 {svc}", file=sys.stderr); sys.exit(1)
    mounts = [v for v in (svc_cfg.get("volumes") or []) if isinstance(v, dict)]
    if len(mounts) != 1:
        print(f"拒绝：{svc} 必须且只能有一个数据卷挂载，实际 {mounts}", file=sys.stderr); sys.exit(1)
    vol = mounts[0]
    if vol.get("type") != "volume":
        print(f"拒绝：{svc} 数据挂载必须是 volume（bind/tmpfs 等一律拒绝）：{vol}", file=sys.stderr); sys.exit(1)
    if vol.get("target") != target:
        print(f"拒绝：{svc} 挂载目标 {vol.get('target')!r} != 预期 {target!r}", file=sys.stderr); sys.exit(1)
    src = vol.get("source")
    decl = volumes_decl.get(src) or {}
    if decl.get("external"):
        print(f"拒绝：{svc} 使用 external 卷 {src}（可能复用旧实例数据卷）", file=sys.stderr); sys.exit(1)
    driver = decl.get("driver") or ""
    if driver and driver != "local":
        print(f"拒绝：{svc} 卷 {src} driver={driver}（只允许新建 local 卷）", file=sys.stderr); sys.exit(1)
    if decl.get("driver_opts"):
        print(f"拒绝：{svc} 卷 {src} 存在 driver_opts={decl.get('driver_opts')}（拒绝自定义设备/挂载选项）", file=sys.stderr); sys.exit(1)
    expected_runtime = f"{project}_{logical}"
    decl_name = decl.get("name")
    if decl_name and decl_name != expected_runtime:
        print(f"拒绝：{svc} 卷 name 覆盖为 {decl_name!r}，期望项目专属运行期名 {expected_runtime!r}", file=sys.stderr); sys.exit(1)
    # 只允许恰好一个数据卷声明，且必须是该 logical 卷。
    if src != logical:
        print(f"拒绝：{svc} 挂载卷 source={src!r}，期望 logical={logical!r}", file=sys.stderr); sys.exit(1)
# 顶层 volumes 声明不得 external；所有声明 driver 必须是 local/空。
for name, decl in volumes_decl.items():
    decl = decl or {}
    if decl.get("external"):
        print(f"拒绝：顶层卷 {name} 为 external", file=sys.stderr); sys.exit(1)
    driver = decl.get("driver") or ""
    if driver and driver != "local":
        print(f"拒绝：顶层卷 {name} driver={driver}", file=sys.stderr); sys.exit(1)
    if decl.get("driver_opts"):
        print(f"拒绝：顶层卷 {name} 存在 driver_opts", file=sys.stderr); sys.exit(1)
# postgres 数据目录环境：只允许默认或显式预期值；禁止把 PGDATA 指向挂载之外。
def environment(service):
    values = services.get(service, {}).get("environment") or {}
    if isinstance(values, list):
        return dict(x.split("=", 1) for x in values if "=" in x)
    return values

pg_env = environment("postgres")
pgdata = (pg_env.get("PGDATA") or "/var/lib/postgresql/data")
if pgdata != "/var/lib/postgresql/data":
    print(f"拒绝：postgres PGDATA={pgdata!r} 不在预期挂载内", file=sys.stderr); sys.exit(1)
if (pg_env.get("POSTGRES_DB") or "yaji") != "yaji":
    print(f"拒绝：POSTGRES_DB 必须为 yaji（当前 {pg_env.get('POSTGRES_DB')!r}）", file=sys.stderr); sys.exit(1)
# app 启动即迁移并在关闭模式下撤销内置令牌。先核对最终渲染结果，
# 包括 shell 环境与 overlay 的覆盖。不得在诊断中打印 DSN 或解析异常。
app = environment("app")
app_service = services.get("app", {})
networks = cfg.get("networks") or {}
app_networks = set(app_service.get("networks") or {})
shared = app_networks.intersection(services["postgres"].get("networks") or {})
hosts = app_service.get("extra_hosts") or {}
if isinstance(hosts, list):
    hosts = [h.split("=", 1)[0].split(":", 1)[0] for h in hosts]
if (not shared or any(h.lower() == "postgres" for h in hosts)
        or any(networks[n].get("external") or networks[n].get("name") != f"{project}_{n}" for n in app_networks)):
    sys.exit("拒绝：恢复目标 app 必须通过本项目专属网络访问 postgres，禁止覆盖 postgres 主机名")
try:
    dsn = urlsplit(app.get("YAJI_DATABASE_URL") or "")
    # pgx 会让 URL 查询参数覆盖 authority 和数据库名。
    overrides = {"host", "hostaddr", "port", "dbname", "database", "service", "servicefile"}
    target_ok = (
        dsn.scheme in ("postgres", "postgresql") and dsn.hostname == "postgres"
        and dsn.port in (None, 5432) and dsn.path == "/yaji" and not dsn.fragment
        and not any(k.lower() in overrides for k, _ in parse_qsl(dsn.query, keep_blank_values=True))
        and not any(app.get(k) for k in ("PGSERVICE", "PGSERVICEFILE"))
        and (dsn.port is not None or (app.get("PGPORT") or "5432") == "5432")
    )
except ValueError:
    target_ok = False
if not target_ok:
    sys.exit("拒绝：恢复目标 app 的 YAJI_DATABASE_URL 必须指向本项目 postgres:5432/yaji，禁止连接目标覆盖")
if app.get("YAJI_DELEGATION_ENABLED", "false") not in ("false", ""):
    sys.exit("拒绝：恢复目标 app 必须关闭委托，请设置 YAJI_DELEGATION_ENABLED=false")
if app.get("YAJI_M5_FILE",""):
    sys.exit("拒绝：恢复时须清空 YAJI_M5_FILE 并核对授权、事件和水位")
if app.get("YAJI_WRITERS_FILE",""):
    sys.exit("拒绝：恢复时须清空 YAJI_WRITERS_FILE 并核对撤销和业务回执")
if app.get("YAJI_DIRECT_ENABLED","false") not in ("false",""):
    sys.exit("拒绝：恢复时先关闭 YAJI_DIRECT_ENABLED，待核对来源与撤销后再启用")
if not (app.get("YAJI_PROVIDERS_FILE") or app.get("YAJI_LOCAL_LOGIN")=="true" or (app.get("YAJI_OIAM_ISSUER") and app.get("YAJI_OIAM_ENABLED")!="false")):
    sys.exit("拒绝：恢复目标缺少明确的登录来源")
print("渲染校验通过：本项目专属数据卷、app 数据库目标及委托关闭状态符合要求")
PY
then
  exit 1
fi

# 目标项目必须没有任何容器/卷残留；已有卷（哪怕是同名空卷）也拒绝。
if docker ps -a --filter "label=com.docker.compose.project=${PROJECT}" --format '{{.Names}}' | grep -q .; then
  echo "拒绝：目标项目 $PROJECT 已存在容器；恢复只允许空实例，请先清理或换项目名。" >&2; exit 1
fi
if docker volume ls --filter "label=com.docker.compose.project=${PROJECT}" --format '{{.Name}}' | grep -q .; then
  echo "拒绝：目标项目 $PROJECT 已有带本项目标签的数据卷；恢复只允许空实例。" >&2; exit 1
fi
if docker volume inspect "$PG_VOLUME" >/dev/null 2>&1 || docker volume inspect "$RUSTFS_VOLUME" >/dev/null 2>&1; then
  echo "拒绝：目标项目 $PROJECT 已有数据卷（$PG_VOLUME/${RUSTFS_VOLUME}）；恢复只允许空实例。" >&2; exit 1
fi
echo "目标隔离预检通过：project=${PROJECT} 无容器/无卷/无残留"

if [[ "$PREFLIGHT_ONLY" -eq 1 ]]; then
  echo "PREFLIGHT PASS（--preflight-only，未创建任何容器/卷/数据）"
  exit 0
fi

# ---------------------------------------------------------------------------
# 实际卷/挂载校验工具（对 docker 实际对象，不信任渲染逻辑名）
# ---------------------------------------------------------------------------
verify_actual_volume() { # <svc> <runtime-name> <target>
  local svc="$1" runtime="$2" target="$3" inspect driver opts labels mountpoint rootdir cname mounted mounts_count
  inspect="$(docker volume inspect "$runtime" 2>/dev/null)" || { echo "FAIL  实际卷不存在：$runtime" >&2; return 1; }
  driver="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(d.get("Driver",""))')"
  opts="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(json.dumps(d.get("Options") or {}))')"
  labels="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(json.dumps(d.get("Labels") or {}))')"
  mountpoint="$(printf '%s' "$inspect" | python3 -c 'import json,sys;d=json.load(sys.stdin)[0];print(d.get("Mountpoint",""))')"
  rootdir="$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)"
  local labels_ok mount_ok=0
  labels_ok="$(printf '%s' "$labels" | python3 -c 'import json,sys;d=json.load(sys.stdin);print("1" if d.get("com.docker.compose.project")==sys.argv[1] else "0")' "$PROJECT")"
  [[ -n "$rootdir" && "$mountpoint" == "$rootdir"/* ]] && mount_ok=1
  cname="$(docker ps -a --filter "label=com.docker.compose.project=${PROJECT}" --filter "label=com.docker.compose.service=${svc}" --format '{{.Names}}' | head -1)"
  [[ -n "$cname" ]] || { echo "FAIL  找不到服务 $svc 的容器" >&2; return 1; }
  mounts_count="$(docker inspect -f '{{len .Mounts}}' "$cname" 2>/dev/null || echo 0)"
  mounted="$(docker inspect -f '{{json .Mounts}}' "$cname" 2>/dev/null | python3 -c '
import json,sys
want=sys.argv[1]
try: data=json.load(sys.stdin)
except Exception: data=[]
for m in data:
    if m.get("Type")=="volume" and m.get("Destination")==want:
        print(m.get("Name","")); break
' "$target" 2>/dev/null)"
  if [[ "$driver" != "local" ]]; then echo "FAIL  $svc 卷 $runtime driver=${driver}（期望 local）" >&2; return 1; fi
  if [[ "$opts" != "{}" ]]; then echo "FAIL  $svc 卷 $runtime Options=${opts}（期望空）" >&2; return 1; fi
  if [[ "$labels_ok" != "1" ]]; then echo "FAIL  $svc 卷 $runtime 缺少本项目 label（labels=${labels}）" >&2; return 1; fi
  if [[ "$mount_ok" != "1" ]]; then echo "FAIL  $svc 卷 $runtime Mountpoint=$mountpoint 不在 DockerRootDir=${rootdir} 下" >&2; return 1; fi
  if [[ "$mounted" != "$runtime" ]]; then echo "FAIL  $svc 容器实际挂载=${mounted}，期望卷 ${runtime}（target=${target}）" >&2; return 1; fi
  # postgres/rustfs 只应有一个数据卷；出现额外 bind/volume 均拒绝。
  if [[ "$mounts_count" != "1" ]]; then echo "FAIL  $svc 容器挂载数=${mounts_count}，期望仅 1 个数据卷" >&2; return 1; fi
  echo "PASS  实际卷/挂载校验：$svc -> $runtime ($target, driver=local, labels=project)"
}

# ---------------------------------------------------------------------------
# 启动空 postgres → 校验实际挂载/PGDATA/空库
# ---------------------------------------------------------------------------
echo "启动空 PostgreSQL…"
TARGET_STARTED=1
"${COMPOSE[@]}" up -d --pull never --no-build postgres >/dev/null
for _ in $(seq 1 120); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
[[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo unknown)" == "healthy" ]] || {
  echo "PostgreSQL 未健康，无法恢复" >&2; exit 1; }
verify_actual_volume postgres "$PG_VOLUME" "/var/lib/postgresql/data"
PGDATA_ACTUAL="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c 'show data_directory' | tr -d '[:space:]')"
PGDATA_ENV="$("${COMPOSE[@]}" exec -T postgres printenv PGDATA 2>/dev/null | tr -d '[:space:]' || true)"
if [[ "$PGDATA_ACTUAL" != "/var/lib/postgresql/data" ]]; then
  echo "FAIL  实际 data_directory=${PGDATA_ACTUAL}，不匹配预期挂载 /var/lib/postgresql/data" >&2; exit 1
fi
if [[ -n "$PGDATA_ENV" && "$PGDATA_ENV" != "/var/lib/postgresql/data" ]]; then
  echo "FAIL  容器 PGDATA 环境=${PGDATA_ENV}，不匹配预期挂载" >&2; exit 1
fi
CURRENT_DB="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c 'select current_database()' | tr -d '[:space:]')"
[[ "$CURRENT_DB" == "yaji" ]] || { echo "FAIL  current_database=${CURRENT_DB}（期望 yaji）" >&2; exit 1; }
OTHER_DBS="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "select count(*) from pg_database where datname not in ('template0','template1','postgres')")"
[[ "$OTHER_DBS" == "1" ]] || { echo "FAIL  pg_database 中非模板库数量=${OTHER_DBS}（期望仅 yaji，禁止已存在业务库）" >&2; exit 1; }
PUBLIC_TABLES="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "select count(*) from information_schema.tables where table_schema='public'")"
[[ "$PUBLIC_TABLES" == "0" ]] || { echo "FAIL  目标业务库 public 表数量=${PUBLIC_TABLES}（期望 0，拒绝覆盖已有库）" >&2; exit 1; }
MIG_TABLE="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "select to_regclass('public.schema_migrations') is null")"
[[ "$MIG_TABLE" == "t" ]] || { echo "FAIL  schema_migrations 已存在：目标库不是空库" >&2; exit 1; }
echo "PASS  空库校验：PGDATA=$PGDATA_ACTUAL public 表=0 schema_migrations 不存在"

# ---------------------------------------------------------------------------
# 空库单事务导入（不使用 --clean/--if-exists）
# ---------------------------------------------------------------------------
echo "恢复 PostgreSQL（--single-transaction，空库，无 --clean）…"
set +e
"${COMPOSE[@]}" exec -T postgres pg_restore -U yaji -d yaji --single-transaction --no-owner --no-acl <"$BACKUP/postgres.dump"
PG_RESTORE_RC=$?
set -e
if [[ "$PG_RESTORE_RC" -ne 0 ]]; then
  AFTER_TABLES="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "select count(*) from information_schema.tables where table_schema='public'" 2>/dev/null | tr -d '[:space:]' || echo ERR)"
  echo "FAIL  pg_restore 失败（exit ${PG_RESTORE_RC}）；单事务回滚后 public 表=${AFTER_TABLES}（期望 0）" >&2
  exit 1
fi
RESTORED_MIG="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "select coalesce(max(version),0) from schema_migrations" | tr -d '[:space:]')"
[[ "$RESTORED_MIG" -ge 40 && "$RESTORED_MIG" -le 45 ]] || { echo "仅支持已核验的 0040–0045 快照" >&2; exit 1; }
"${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U yaji -d yaji <<'SQL'
begin;
delete from oidc_transactions;
delete from oauth_decisions;
select max(version)>=45 as has_m5 from schema_migrations \gset
\if :has_m5
update m5_tokens set revoked_at=now() where revoked_at is null;
update m5_registrations set enabled=false,suspended=true,epoch=epoch+1;
update m5_streams set checked_at=null;
\endif
select max(version)>=44 as has_writers from schema_migrations \gset
\if :has_writers
update write_tokens set revoked_at=now() where revoked_at is null;
update write_registrations set enabled=false,checked_at=null,epoch=epoch+1;
\endif
select max(version)>=42 as has_identities from schema_migrations \gset
\if :has_identities
update direct_streams set checked_at=null;
update trusted_clients set enabled=false,epoch=epoch+1 where enabled and profile='yaji-direct-read-v1';
\endif
select max(version)>=41 as has_delegations from schema_migrations \gset
\if :has_delegations
update delegation_tokens set revoked_at=now() where revoked_at is null;
\endif
update sessions set revoked_at=now() where revoked_at is null;
update oauth_codes set consumed_at=now() where consumed_at is null;
update oauth_tokens set revoked_at=now() where revoked_at is null;
update upload_grants set revoked_at=now() where revoked_at is null;
update download_tickets set revoked_at=now() where revoked_at is null;
update preview_tickets set revoked_at=now() where revoked_at is null;
commit;
SQL
# 通知 worker 启动后会投递快照中的待发送通知。启动前先按原值精确核对。
EXPECTED_NOTICES="$(python3 -c 'import json,sys; print(int(json.load(open(sys.argv[1]))["tableCounts"]["notifications"]))' "$BACKUP/metadata.json")"
RESTORED_NOTICES="$("${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c 'select count(*) from notifications')"
[[ "$EXPECTED_NOTICES" == "$RESTORED_NOTICES" ]] || { echo "FAIL  通知快照数不一致"; exit 1; }
echo "PASS  启动前 notifications=$RESTORED_NOTICES"
echo "PASS  PostgreSQL 导入完成（单事务，migration head=${RESTORED_MIG}）"

# ---------------------------------------------------------------------------
# RustFS：启动空卷 → 实际卷/挂载校验 → 解包对象快照
# ---------------------------------------------------------------------------
echo "启动空 RustFS…"
"${COMPOSE[@]}" up -d --pull never --no-build rustfs >/dev/null
for _ in $(seq 1 120); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-rustfs-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
[[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-rustfs-1" 2>/dev/null || echo unknown)" == "healthy" ]] || {
  echo "RustFS 未健康，无法恢复" >&2; exit 1; }
verify_actual_volume rustfs "$RUSTFS_VOLUME" "/data"
# RustFS 运行中直接改写数据目录可能导致其内部元数据/缓存不一致（CreateBucket 503）；
# 解包期间必须先停 rustfs，解包完成后再启动。
echo "停止 RustFS，准备解包对象快照…"
"${COMPOSE[@]}" stop rustfs >/dev/null
verify_actual_volume rustfs "$RUSTFS_VOLUME" "/data"
# 再次确认解包目标就是同一个项目卷（避免 docker run 挂错卷）。
docker volume inspect "$RUSTFS_VOLUME" >/dev/null 2>&1 || { echo "RustFS 项目卷不存在：$RUSTFS_VOLUME" >&2; exit 1; }
echo "解包 RustFS 对象快照到项目卷…"
docker run --rm --user 0:0 --entrypoint sh -v "$RUSTFS_VOLUME:/data" -v "$(cd "$BACKUP" && pwd):/backup:ro" "$APP_IMAGE" \
  -c 'tar xzf /backup/rustfs-data.tar.gz -C /data && chmod -R a+rwX /data'
echo "重新启动 RustFS…"
"${COMPOSE[@]}" up -d --pull never --no-build rustfs >/dev/null
for _ in $(seq 1 120); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-rustfs-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
[[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-rustfs-1" 2>/dev/null || echo unknown)" == "healthy" ]] || {
  echo "RustFS 解包后重启未健康，无法恢复" >&2; exit 1; }

# ---------------------------------------------------------------------------
# 启动应用并等待健康
# ---------------------------------------------------------------------------
echo "启动恢复实例…"
"${COMPOSE[@]}" up -d --pull never --no-build app frontend
for _ in $(seq 1 180); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
if [[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo unknown)" != "healthy" ]]; then
  echo "恢复实例启动后健康检查失败；查看 compose logs。" >&2
  exit 1
fi
RESTORE_OK=1
echo "恢复完成：project=${PROJECT}"

# ---------------------------------------------------------------------------
# 自动核对
# ---------------------------------------------------------------------------
META_FORMAT="$(sed -n 's/.*"formatVersion": *\([0-9]*\).*/\1/p' "$BACKUP/metadata.json" | head -1)"
if [[ -n "$META_FORMAT" && "$META_FORMAT" -ge 2 ]]; then
  echo "运行恢复后自动核对（verify-restore.sh 只读快照阶段，fail-closed；不读取 owner Cookie）…"
  VERIFY_ARGS=(--env "$ENV_FILE" --backup "$BACKUP" --project "$PROJECT" --compose "$COMPOSE_FILE" --object-limit "$VERIFY_OBJECT_LIMIT")
  [[ -n "$OVERLAY" ]] && VERIFY_ARGS+=(--overlay "$OVERLAY")
  if ! bash "$DIR/verify-restore.sh" "${VERIFY_ARGS[@]}"; then
    echo "恢复后自动核对失败：恢复实例保留现场，请按上面 FAIL/INCOMPLETE 项处理或重新恢复。" >&2
    exit 1
  fi
else
  echo "旧版备份（formatVersion=${META_FORMAT:-1}）无结构化 metadata：请手动运行 scripts/verify-restore.sh（会判 INCOMPLETE）。"
fi
echo "下一步（验收必须，按顺序）："
echo "  1) 确认公网与源 Gitea 不可达；"
echo "  2) 从独立变更/审计记录完成备份后治理对账，区分“已核实零变更”和“缺记录”；"
echo "  3) 运行同版 restore-cutover.sh（--schema 显式，默认 dry-run）撤销旧凭据并重放仍生效的治理限制；"
echo "  4) 用恢复目标 fixture 账号正常登录新签发短期会话，运行 verify-restore.sh --auth-verify 跑私有 200/匿名 404 正负控，演练后撤销会话；"
echo "  5) 运行同版 verify-install.sh，并由独立评审后才能切流；本脚本不切流量。"
echo "注意：oiam/CA/会话密钥不在备份中，恢复后由运维重新注入；禁止注入数据库会话或复用生产 Cookie 冒充授权核对。"
