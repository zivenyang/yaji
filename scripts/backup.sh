#!/usr/bin/env bash
# 雅集一致备份：短暂停写后导出 PostgreSQL，并快照 RustFS 数据卷。
#
# 首版允许短暂停写：脚本先停止 app/frontend，再执行 pg_dump；随后停止 rustfs
# 并对数据卷做文件级快照。完成后恢复原服务。备份目录由运维控制，脚本拒绝写入
# Git 工作区；备份数据与密钥分开保管。
#
# P4 GA 扩展（不改变既有参数语义）：
#   - metadata.json formatVersion=2（restore 兼容 v1/v2），记录 migration head、
#     P2/P3 表计数、对象/版本统计、app/frontend/postgres/rustfs 镜像与 digest；
#   - 不把 secret/配置值写进备份或 metadata，只登记“需要独立注入的 key 名”；
#   - app 镜像解析顺序：--app-image > env YAJI_RELEASE_VERSION > 运行中容器镜像 >
#     env YAJI_APP_IMAGE > yaji-app:local；全部失败给出明确错误（避免 yaji-app: 空版本）。
#
# 用法：bash backup.sh --env yaji.env --out /srv/yaji-backup/2026-11-30
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
# 发行包/运维目录中 compose 与脚本同目录；源码树中在上一级。默认两者自动识别。
if [[ -f "$DIR/docker-compose.yml" ]]; then COMPOSE_FILE="$DIR/docker-compose.yml"; else COMPOSE_FILE="$DIR/../docker-compose.yml"; fi
OUT=""
PROJECT=""
APP_IMAGE=""
OVERLAY=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --app-image) APP_IMAGE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    -h|--help) sed -n '1,24p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[[ -n "$OUT" ]] || { echo "必须用 --out 指定备份目录" >&2; exit 1; }
[[ -f "$ENV_FILE" ]] || { echo "缺少配置：$ENV_FILE" >&2; exit 1; }
[[ -f "$COMPOSE_FILE" ]] || { echo "缺少 compose：$COMPOSE_FILE" >&2; exit 1; }

OUT="$(mkdir -p "$OUT" && cd "$OUT" && pwd)"
if git -C "$(dirname "$0")" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
  case "$OUT" in
    "$ROOT"|"$ROOT"/*) echo "拒绝：备份目录在 Git 工作区内（${OUT}）；请使用运维控制的独立目录。" >&2; exit 1 ;;
  esac
fi
chmod 700 "$OUT" 2>/dev/null || true

PROJECT="${PROJECT:-$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)}"
PROJECT="${PROJECT:-yaji}"
if [[ ! "$PROJECT" =~ ^[A-Za-z0-9_.-]+$ ]]; then
  echo "拒绝：project 只能包含字母/数字/._-（当前 '$PROJECT'）" >&2; exit 1
fi
ENV_PROJECT="$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)"
if [[ -n "$ENV_PROJECT" && "$PROJECT" != "$ENV_PROJECT" ]]; then
  echo "拒绝：--project '$PROJECT' 与 env 中 YAJI_COMPOSE_PROJECT='$ENV_PROJECT' 不一致" >&2; exit 1
fi
VERSION="$(sed -n 's/^YAJI_RELEASE_VERSION=//p' "$ENV_FILE" | tail -1)"
RUSTFS_VOLUME="${YAJI_RUSTFS_VOLUME:-${PROJECT}_yaji-rustfs}"
COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 1; }
  COMPOSE+=(-f "$OVERLAY")
fi

# app 镜像用于卷快照容器；必须能解析出真实存在的镜像，不能生成 `yaji-app:` 这类空 tag。
resolve_app_image() {
  if [[ -n "$APP_IMAGE" ]]; then return 0; fi
  if [[ -n "$VERSION" ]]; then APP_IMAGE="yaji-app:${VERSION}"; return 0; fi
  local from_container env_image
  from_container="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-app-1" 2>/dev/null || true)"
  if [[ -n "$from_container" ]]; then APP_IMAGE="$from_container"; return 0; fi
  env_image="$(sed -n 's/^YAJI_APP_IMAGE=//p' "$ENV_FILE" | tail -1)"
  if [[ -n "$env_image" ]]; then APP_IMAGE="$env_image"; return 0; fi
  if docker image inspect yaji-app:local >/dev/null 2>&1; then APP_IMAGE="yaji-app:local"; return 0; fi
  echo "错误：无法推导 app 镜像（env 无 YAJI_RELEASE_VERSION、无运行中 ${PROJECT}-app-1、无 YAJI_APP_IMAGE）；" >&2
  echo "      请显式 --app-image <repo:tag> 指定用于卷快照的镜像。" >&2
  exit 1
}
resolve_app_image
docker image inspect "$APP_IMAGE" >/dev/null 2>&1 || { echo "找不到 app 镜像 ${APP_IMAGE}（包内 app 镜像用于卷快照）" >&2; exit 1; }

restore_services() {
  set +e
  "${COMPOSE[@]}" up -d --pull never --no-build rustfs >/dev/null 2>&1
  "${COMPOSE[@]}" up -d --pull never --no-build app frontend >/dev/null 2>&1
}
trap restore_services EXIT

echo "暂停写入（停止 app/frontend）…"
WRITE_PAUSE_STARTED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
"${COMPOSE[@]}" stop app frontend >/dev/null
# 等待现有请求收尾；首版允许短暂停写。
sleep 2

echo "导出 PostgreSQL…"
"${COMPOSE[@]}" exec -T postgres pg_dump -U yaji -Fc -d yaji >"$OUT/postgres.dump"
chmod 600 "$OUT/postgres.dump"

# ---------------------------------------------------------------------------
# 采集迁移 head / P2/P3 表计数 / 对象统计（postgres 仍运行；app 已停写，快照一致）
# ---------------------------------------------------------------------------
psql_q() { "${COMPOSE[@]}" exec -T postgres psql -U yaji -d yaji -tAq -c "$1"; }
table_count() {
  local table="$1" exists
  exists="$(psql_q "select to_regclass('public.${table}') is not null" 2>/dev/null || echo f)"
  if [[ "$exists" == "t" ]]; then
    psql_q "select count(*) from public.${table}" 2>/dev/null || echo 0
  else
    echo 0
  fi
}
column_exists() {
  local table="$1" column="$2"
  psql_q "select exists(select 1 from information_schema.columns where table_schema='public' and table_name='${table}' and column_name='${column}')" 2>/dev/null || echo f
}

MIG_SCHEMA="$(psql_q "select to_regclass('public.schema_migrations') is not null" 2>/dev/null || echo f)"
MIG_HEAD=0
MIG_NAME=""
MIG_APPLIED=0
if [[ "$MIG_SCHEMA" == "t" ]]; then
  MIG_HEAD="$(psql_q "select coalesce(max(version),0) from schema_migrations" 2>/dev/null || echo 0)"
  MIG_NAME="$(psql_q "select name from schema_migrations order by version desc limit 1" 2>/dev/null || true)"
  MIG_APPLIED="$(psql_q "select count(*) from schema_migrations" 2>/dev/null || echo 0)"
fi
if [[ "$MIG_HEAD" -ge 45 ]]; then
  export META_M5_STREAMS="$(psql_q 'select count(*) from m5_streams')"
  [[ "$META_M5_STREAMS" =~ ^[0-9]+$ ]] || exit 1
  export META_M5_REGISTRATIONS="$(psql_q 'select count(*) from m5_registrations')"
  [[ "$META_M5_REGISTRATIONS" =~ ^[0-9]+$ ]] || exit 1
  export META_M5_PROOFS="$(psql_q 'select count(*) from m5_proofs')"
  [[ "$META_M5_PROOFS" =~ ^[0-9]+$ ]] || exit 1
  export META_M5_EVENTS="$(psql_q 'select count(*) from m5_events')"
  [[ "$META_M5_EVENTS" =~ ^[0-9]+$ ]] || exit 1
  export META_M5_KEY_USES="$(psql_q 'select count(*) from m5_key_uses')"
  [[ "$META_M5_KEY_USES" =~ ^[0-9]+$ ]] || exit 1
fi
if [[ "$MIG_HEAD" -ge 44 ]]; then
  export META_REVIEWED="$(psql_q 'select count(*) from reviewed_steps')"
  export META_WRITE_EVENTS="$(psql_q 'select count(*) from write_events')"
  export META_WRITE_FLOORS="$(psql_q 'select count(*) from write_floors')"
  [[ "$META_REVIEWED" =~ ^[0-9]+$ && "$META_WRITE_EVENTS" =~ ^[0-9]+$ && "$META_WRITE_FLOORS" =~ ^[0-9]+$ ]] || exit 1
fi
C_WORKS="$(table_count works)"
C_VERSIONS="$(table_count work_versions)"
C_ISSUES="$(table_count issues)"
C_REPORTS="$(table_count reports)"
C_NOTIFICATIONS="$(table_count notifications)"
C_AUDIT="$(table_count audit)"
C_ANALYTICS_EVENTS="$(table_count analytics_events)"
C_STATS_DAILY="$(table_count work_stats_daily)"
C_STATS_BASELINE="$(table_count work_stats_baseline)"
C_BLOBS="$(table_count blobs)"
C_UPLOADS="$(table_count uploads)"
C_TIMES="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
OBJ_BLOB_BYTES=0
OBJ_DIST_BYTES=0
OBJ_MANIFEST_VERSIONS=0
if [[ "$C_BLOBS" != "0" ]]; then
  OBJ_BLOB_BYTES="$(psql_q "select coalesce(sum(size),0) from blobs" 2>/dev/null || echo 0)"
fi
if [[ "$(column_exists work_versions dist_size)" == "t" ]]; then
  OBJ_DIST_BYTES="$(psql_q "select coalesce(sum(dist_size),0) from work_versions where dist_size is not null" 2>/dev/null || echo 0)"
fi
if [[ "$(column_exists work_versions manifest_sha256)" == "t" ]]; then
  OBJ_MANIFEST_VERSIONS="$(psql_q "select count(*) from work_versions where manifest_sha256 is not null" 2>/dev/null || echo 0)"
fi

echo "快照 RustFS 数据卷（短暂停止 rustfs）…"
"${COMPOSE[@]}" stop rustfs >/dev/null
docker volume inspect "$RUSTFS_VOLUME" >/dev/null 2>&1 || { echo "找不到 RustFS 卷：$RUSTFS_VOLUME" >&2; exit 1; }
docker run --rm --user 0:0 --entrypoint sh -v "$RUSTFS_VOLUME:/data:ro" -v "$OUT:/backup" "$APP_IMAGE" \
  -c 'tar czf /backup/rustfs-data.tar.gz -C /data .'
chmod 600 "$OUT/rustfs-data.tar.gz"

echo "恢复服务…"
restore_services
WRITE_PAUSE_ENDED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
trap - EXIT
for _ in $(seq 1 120); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done

PG_SHA="$(if command -v sha256sum >/dev/null 2>&1; then sha256sum "$OUT/postgres.dump" | awk '{print $1}'; else shasum -a 256 "$OUT/postgres.dump" | awk '{print $1}'; fi)"
RUSTFS_SHA="$(if command -v sha256sum >/dev/null 2>&1; then sha256sum "$OUT/rustfs-data.tar.gz" | awk '{print $1}'; else shasum -a 256 "$OUT/rustfs-data.tar.gz" | awk '{print $1}'; fi)"

image_meta() { # <container-or-image>：输出 id|repoDigests 逗号分隔
  local ref="$1" id="" digests=""
  id="$(docker inspect -f '{{.Id}}' "$ref" 2>/dev/null || true)"
  if [[ -z "$id" ]]; then
    id="$(docker image inspect -f '{{.Id}}' "$ref" 2>/dev/null || true)"
  fi
  digests="$(docker image inspect -f '{{join .RepoDigests ","}}' "$ref" 2>/dev/null || true)"
  printf '%s|%s' "$id" "$digests"
}
APP_INFO="$(image_meta "$APP_IMAGE")"
APP_DIGEST="${APP_INFO%%|*}"
APP_REPODIGESTS="${APP_INFO#*|}"
FRONTEND_IMAGE="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-frontend-1" 2>/dev/null || true)"
FRONTEND_DIGEST="$(docker inspect -f '{{.Image}}' "${PROJECT}-frontend-1" 2>/dev/null || true)"
POSTGRES_IMAGE="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-postgres-1" 2>/dev/null || true)"
RUSTFS_IMAGE="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-rustfs-1" 2>/dev/null || true)"
INSTANCE_ID="$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "${PROJECT}-app-1" 2>/dev/null | sed -n 's/^YAJI_INSTANCE_ID=//p' | head -1 || true)"

export META_OUT="$OUT/metadata.json" META_CREATED="$C_TIMES"
export META_PROJECT="$PROJECT" META_VERSION="$VERSION" META_INSTANCE="$INSTANCE_ID"
export META_APP_IMAGE="$APP_IMAGE" META_APP_ID="$APP_DIGEST" META_APP_DIGESTS="$APP_REPODIGESTS"
export META_FRONTEND_IMAGE="$FRONTEND_IMAGE" META_FRONTEND_ID="$FRONTEND_DIGEST"
export META_POSTGRES_IMAGE="$POSTGRES_IMAGE" META_RUSTFS_IMAGE="$RUSTFS_IMAGE"
export META_PG_SHA="$PG_SHA" META_RUSTFS_SHA="$RUSTFS_SHA"
export META_MIG_HEAD="$MIG_HEAD" META_MIG_NAME="$MIG_NAME" META_MIG_APPLIED="$MIG_APPLIED"
export META_C_WORKS="$C_WORKS" META_C_VERSIONS="$C_VERSIONS" META_C_ISSUES="$C_ISSUES"
export META_C_REPORTS="$C_REPORTS" META_C_NOTIFICATIONS="$C_NOTIFICATIONS" META_C_AUDIT="$C_AUDIT"
export META_C_ANALYTICS_EVENTS="$C_ANALYTICS_EVENTS" META_C_STATS_DAILY="$C_STATS_DAILY"
export META_C_STATS_BASELINE="$C_STATS_BASELINE" META_C_BLOBS="$C_BLOBS" META_C_UPLOADS="$C_UPLOADS"
export META_OBJ_BLOB_BYTES="$OBJ_BLOB_BYTES" META_OBJ_DIST_BYTES="$OBJ_DIST_BYTES"
export META_OBJ_MANIFEST_VERSIONS="$OBJ_MANIFEST_VERSIONS"
export META_PAUSE_STARTED="$WRITE_PAUSE_STARTED" META_PAUSE_ENDED="$WRITE_PAUSE_ENDED"

echo "写入 metadata.json…"
python3 - <<'PY'
import json, os
def num(name):
    raw = (os.environ.get(name) or "0").strip()
    try:
        return int(raw)
    except ValueError:
        return 0
def text(name):
    return (os.environ.get(name) or "").strip()
meta = {
    "formatVersion": 2,
    "createdAt": text("META_CREATED"),
    "project": text("META_PROJECT"),
    "releaseVersion": text("META_VERSION"),
    "instanceId": text("META_INSTANCE"),
    "migrationHead": {
        "version": num("META_MIG_HEAD"),
        "name": text("META_MIG_NAME"),
        "appliedCount": num("META_MIG_APPLIED"),
    },
    "tableCounts": {
        "reviewedSteps": num("META_REVIEWED"),
        "m5Streams": num("META_M5_STREAMS"),
        "m5Registrations": num("META_M5_REGISTRATIONS"),
        "m5Proofs": num("META_M5_PROOFS"),
        "m5Events": num("META_M5_EVENTS"),
        "m5KeyUses": num("META_M5_KEY_USES"),
        "writeEvents": num("META_WRITE_EVENTS"),
        "writeFloors": num("META_WRITE_FLOORS"),
        "works": num("META_C_WORKS"),
        "workVersions": num("META_C_VERSIONS"),
        "issues": num("META_C_ISSUES"),
        "reports": num("META_C_REPORTS"),
        "notifications": num("META_C_NOTIFICATIONS"),
        "audit": num("META_C_AUDIT"),
        "analyticsEvents": num("META_C_ANALYTICS_EVENTS"),
        "workStatsDaily": num("META_C_STATS_DAILY"),
        "workStatsBaseline": num("META_C_STATS_BASELINE"),
        "blobs": num("META_C_BLOBS"),
        "uploads": num("META_C_UPLOADS"),
    },
    "objectStats": {
        "blobsRows": num("META_C_BLOBS"),
        "blobBytes": num("META_OBJ_BLOB_BYTES"),
        "distBytes": num("META_OBJ_DIST_BYTES"),
        "versionsWithManifest": num("META_OBJ_MANIFEST_VERSIONS"),
    },
    "images": {
        "app": {"image": text("META_APP_IMAGE"), "imageId": text("META_APP_ID"), "repoDigests": [d for d in text("META_APP_DIGESTS").split(",") if d]},
        "frontend": {"image": text("META_FRONTEND_IMAGE"), "imageId": text("META_FRONTEND_ID")},
        "postgres": text("META_POSTGRES_IMAGE"),
        "rustfs": text("META_RUSTFS_IMAGE"),
    },
    "appImage": text("META_APP_IMAGE"),
    "appImageId": text("META_APP_ID"),
    "postgresDumpSha256": text("META_PG_SHA"),
    "rustfsDataSha256": text("META_RUSTFS_SHA"),
    "writePause": "app/frontend/rustfs stopped while snapshotting; services restarted",
    "writePauseStartedAt": text("META_PAUSE_STARTED"),
    "writePauseEndedAt": text("META_PAUSE_ENDED"),
    "configReferences": {
        "secretValuesIncluded": False,
        "requiredSecretKeys": [
            "YAJI_DB_PASSWORD", "YAJI_S3_ACCESS_KEY", "YAJI_S3_SECRET_KEY",
            "YAJI_SESSION_SECRET",
        ],
        "conditionalReferences": {
            "git": ["YAJI_GIT_CA_FILE"],
            "external": ["YAJI_PROVIDERS_FILE", "YAJI_IDENTITY_DIR"],
            "oiam": ["YAJI_OIAM_SECRET_FILE", "YAJI_INTERNAL_CA_FILE",
                     "YAJI_INTERNAL_CERT_FILE", "YAJI_INTERNAL_KEY_FILE", "YAJI_GATEWAY_JWKS_FILE"],
        },
        "note": "备份只含数据，不含配置/密钥值；恢复时由运维从独立秘密管理重新注入。",
    },
    "notes": "Backup contains private database and object data. Keep it outside Git and the release package. OIDC/mTLS/CA secrets are NOT included and must be kept separately.",
}
with open(os.environ["META_OUT"], "w", encoding="utf-8") as fh:
    json.dump(meta, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY

cat >"$OUT/README.txt" <<EOF
雅集备份（${C_TIMES}）
================================================
包含：
  postgres.dump          pg_dump 自定义格式（含账号哈希、作品、版本、P2 Issues/举报/通知、P3 统计、审计等）
  rustfs-data.tar.gz     RustFS 数据卷文件级快照（dist tarball、manifest、逐文件对象）
  metadata.json          格式 v2：迁移 head/表计数/对象统计/镜像与 digest/摘要/停写窗口

不包含：YAJI_SESSION_SECRET、数据库/对象存储密码、oiam 密钥、
内网 CA 私钥、管理员密码。这些由运维独立保管，恢复时重新注入。

恢复：
  bash restore.sh --env <目标实例 env> --backup <本目录> --project <新项目名>
恢复后建议：
  bash verify-restore.sh --env <目标实例 env> --backup <本目录> --project <新项目名>
恢复前请确认目标端公网与源 Gitea 不可达，且目标是空实例（脚本会拒绝已有卷/同名项目）。
恢复后自动核对 migration head、P2/P3 计数、固定版本对象 SHA-256 与私有权限。

本目录属敏感数据：不要提交 Git、不要放进普通发行包、不要通过公开渠道传输。
EOF
chmod 600 "$OUT/README.txt" "$OUT/metadata.json"
echo "备份完成：$OUT"
echo "  postgres.dump       sha256:$PG_SHA"
echo "  rustfs-data.tar.gz  sha256:$RUSTFS_SHA"
echo "  migrationHead       ${MIG_HEAD} ${MIG_NAME}"
echo "  表计数              works=${C_WORKS} versions=${C_VERSIONS} issues=${C_ISSUES} reports=${C_REPORTS} notifications=${C_NOTIFICATIONS}"
echo "  备份含私有数据，请按运维策略加密/离机保存；密钥不在备份中。"
