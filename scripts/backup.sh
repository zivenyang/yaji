#!/usr/bin/env bash
# 雅集一致备份：短暂停写后导出 PostgreSQL，并快照 RustFS 数据卷。
#
# 首版允许短暂停写：脚本先停止 app/frontend，再执行 pg_dump；随后停止 rustfs
# 并对数据卷做文件级快照。完成后恢复原服务。备份目录由运维控制，脚本拒绝写入
# Git 工作区；备份数据与密钥分开保管。
#
# 用法：bash backup.sh --env yaji.env --out /srv/yaji-backup/2026-11-30
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
COMPOSE_FILE="$DIR/../docker-compose.yml"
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
    -h|--help) sed -n '1,16p' "$0"; exit 0 ;;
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
APP_IMAGE="${APP_IMAGE:-yaji-app:${VERSION}}"
RUSTFS_VOLUME="${YAJI_RUSTFS_VOLUME:-${PROJECT}_yaji-rustfs}"
COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 1; }
  COMPOSE+=(-f "$OVERLAY")
fi

docker image inspect "$APP_IMAGE" >/dev/null 2>&1 || { echo "找不到 app 镜像 ${APP_IMAGE}（包内 app 镜像用于卷快照）" >&2; exit 1; }

restore_services() {
  set +e
  "${COMPOSE[@]}" up -d --pull never --no-build rustfs >/dev/null 2>&1
  "${COMPOSE[@]}" up -d --pull never --no-build app frontend >/dev/null 2>&1
}
trap restore_services EXIT

echo "暂停写入（停止 app/frontend）…"
"${COMPOSE[@]}" stop app frontend >/dev/null
# 等待现有请求收尾；首版允许短暂停写。
sleep 2

echo "导出 PostgreSQL…"
"${COMPOSE[@]}" exec -T postgres pg_dump -U yaji -Fc -d yaji >"$OUT/postgres.dump"
chmod 600 "$OUT/postgres.dump"

echo "快照 RustFS 数据卷（短暂停止 rustfs）…"
"${COMPOSE[@]}" stop rustfs >/dev/null
docker volume inspect "$RUSTFS_VOLUME" >/dev/null 2>&1 || { echo "找不到 RustFS 卷：$RUSTFS_VOLUME" >&2; exit 1; }
docker run --rm --user 0:0 --entrypoint sh -v "$RUSTFS_VOLUME:/data:ro" -v "$OUT:/backup" "$APP_IMAGE" \
  -c 'tar czf /backup/rustfs-data.tar.gz -C /data .'
chmod 600 "$OUT/rustfs-data.tar.gz"

echo "恢复服务…"
restore_services
trap - EXIT
for _ in $(seq 1 120); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done

PG_SHA="$(if command -v sha256sum >/dev/null 2>&1; then sha256sum "$OUT/postgres.dump" | awk '{print $1}'; else shasum -a 256 "$OUT/postgres.dump" | awk '{print $1}'; fi)"
RUSTFS_SHA="$(if command -v sha256sum >/dev/null 2>&1; then sha256sum "$OUT/rustfs-data.tar.gz" | awk '{print $1}'; else shasum -a 256 "$OUT/rustfs-data.tar.gz" | awk '{print $1}'; fi)"
APP_DIGEST="$(docker image inspect "$APP_IMAGE" --format '{{.Id}}')"
cat >"$OUT/metadata.json" <<EOF
{
  "formatVersion": 1,
  "createdAt": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "project": "$PROJECT",
  "releaseVersion": "$VERSION",
  "appImage": "$APP_IMAGE",
  "appImageId": "$APP_DIGEST",
  "postgresDumpSha256": "$PG_SHA",
  "rustfsDataSha256": "$RUSTFS_SHA",
  "writePause": "app/frontend/rustfs stopped while snapshotting; services restarted",
  "notes": "Backup contains private database and object data. Keep it outside Git and the release package. Directory/LDAP/CA secrets are NOT included and must be kept separately."
}
EOF
cat >"$OUT/README.txt" <<EOF
雅集备份（$(date -u +%Y-%m-%dT%H:%M:%SZ)）
================================================
包含：
  postgres.dump          pg_dump 自定义格式（含账号哈希、作品、版本、审计等）
  rustfs-data.tar.gz     RustFS 数据卷文件级快照（原始包与逐文件预览对象）
  metadata.json          版本/镜像/摘要/停写说明

不包含：YAJI_SESSION_SECRET、数据库/对象存储密码、LDAP 服务账号密码、
内网 CA 私钥、管理员密码。这些由运维独立保管，恢复时重新注入。

恢复：
  bash restore.sh --env <目标实例 env> --backup <本目录> --project <新项目名>
恢复前请确认目标端公网与源 Gitea 不可达，且目标是空实例（脚本会拒绝已有卷）。

本目录属敏感数据：不要提交 Git、不要放进普通发行包、不要通过公开渠道传输。
EOF
chmod 600 "$OUT/README.txt" "$OUT/metadata.json"
echo "备份完成：$OUT"
echo "  postgres.dump       sha256:$PG_SHA"
echo "  rustfs-data.tar.gz  sha256:$RUSTFS_SHA"
echo "  备份含私有数据，请按运维策略加密/离机保存；密钥不在备份中。"
