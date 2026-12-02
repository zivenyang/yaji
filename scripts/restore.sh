#!/usr/bin/env bash
# 把雅集一致备份恢复到空实例（独立数据库、对象存储卷与 compose 项目）。
#
# 目标是空实例：默认拒绝已存在的 project 卷，避免覆盖原实例。
# 恢复不依赖公网，也不访问源 Gitea；恢复后由验收脚本核对固定版 ID、SHA-256、
# 私有权限并在浏览器运行同一版本。
#
# 恢复后默认自动运行 scripts/verify-restore.sh（formatVersion>=2 备份）：核对 migration head、
# P2/P3 表计数、固定版本对象 SHA-256 与私有权限；--skip-verify 可跳过（不建议）。
#
# 用法：bash restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-11-30 --project yaji-restore
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
COMPOSE_FILE="$DIR/../docker-compose.yml"
BACKUP=""
PROJECT=""
APP_IMAGE=""
OVERLAY=""
SKIP_VERIFY=0
VERIFY_LIMIT=50

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --compose) COMPOSE_FILE="$2"; shift 2 ;;
    --app-image) APP_IMAGE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --skip-verify) SKIP_VERIFY=1; shift ;;
    --verify-limit) VERIFY_LIMIT="$2"; shift 2 ;;
    -h|--help) sed -n '1,20p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[[ -n "$BACKUP" ]] || { echo "必须用 --backup 指定备份目录" >&2; exit 1; }
[[ -f "$ENV_FILE" ]] || { echo "缺少目标配置：$ENV_FILE" >&2; exit 1; }
[[ -f "$COMPOSE_FILE" ]] || { echo "缺少 compose：$COMPOSE_FILE" >&2; exit 1; }
for f in postgres.dump rustfs-data.tar.gz metadata.json; do
  [[ -f "$BACKUP/$f" ]] || { echo "备份缺少 $f" >&2; exit 1; }
done
PROJECT="${PROJECT:-$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)}"
PROJECT="${PROJECT:-yaji-restore}"
if [[ "$PROJECT" == "yaji" ]]; then
  echo "拒绝恢复到默认项目 yaji；请为恢复实例指定新的项目名，避免覆盖现有实例。" >&2
  exit 1
fi
VERSION="$(sed -n 's/^YAJI_RELEASE_VERSION=//p' "$ENV_FILE" | tail -1)"
APP_IMAGE="${APP_IMAGE:-yaji-app:${VERSION}}"
docker image inspect "$APP_IMAGE" >/dev/null 2>&1 || { echo "找不到 app 镜像 $APP_IMAGE" >&2; exit 1; }
COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$COMPOSE_FILE")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 1; }
  COMPOSE+=(-f "$OVERLAY")
fi
if [[ ! "$PROJECT" =~ ^[A-Za-z0-9_.-]+$ ]]; then
  echo "拒绝：--project 只能包含字母/数字/._-（当前 '$PROJECT'）" >&2; exit 1
fi
PG_VOLUME="${PROJECT}_yaji-postgres"
RUSTFS_VOLUME="${PROJECT}_yaji-rustfs"

# S-04 哨兵：在第一次破坏性操作（compose up / pg_restore / 卷写入）前，
# 用渲染后的 compose 配置核对实际挂载卷，防止 override/external 把旧卷挂进恢复实例。
RENDERED="$(mktemp)"
cleanup_rendered() { rm -f "$RENDERED"; }
trap cleanup_rendered EXIT
if ! "${COMPOSE[@]}" config --format json >"$RENDERED" 2>/dev/null; then
  echo "拒绝：无法渲染 compose 配置（检查 --compose/--overlay/--env）" >&2; exit 1
fi
if ! python3 - "$RENDERED" "$PROJECT" "$PG_VOLUME" "$RUSTFS_VOLUME" <<'PY'
import json, sys
path, project, want_pg, want_rustfs = sys.argv[1:5]
cfg = json.load(open(path))
services = cfg.get("services", {})
expected = {"postgres": want_pg, "rustfs": want_rustfs}
for name, want in expected.items():
    svc = services.get(name, {})
    volumes = svc.get("volumes") or []
    sources = []
    actual = []
    for vol in volumes:
        if not isinstance(vol, dict):
            continue
        if vol.get("type") == "bind":
            print(f"拒绝：{name} 存在 bind mount {vol.get('source')}，恢复只允许项目专属命名卷", file=sys.stderr)
            sys.exit(1)
        if vol.get("type") != "volume":
            continue
        src = vol.get("source")
        decl = (cfg.get("volumes") or {}).get(src) or {}
        if decl.get("external"):
            print(f"拒绝：{name} 挂载 external 卷 {src}（可能是旧实例数据卷）", file=sys.stderr)
            sys.exit(1)
        # compose 未写 name 时运行期卷名为 "<project>_<source>"；写了 name 则以其为准。
        runtime_name = decl.get("name") or f"{project}_{src}"
        actual.append(runtime_name)
    if actual != [want]:
        print(f"拒绝：{name} 渲染后实际卷={actual}，期望项目专属卷 {want}", file=sys.stderr)
        sys.exit(1)
print("卷校验通过：", ",".join(f"{k}->{v}" for k, v in expected.items()))
PY
then
  exit 1
fi
SOURCE_PROJECT="$(sed -n 's/.*"project": *"\([^"]*\)".*/\1/p' "$BACKUP/metadata.json" | head -1)"
if [[ -n "$SOURCE_PROJECT" && "$SOURCE_PROJECT" == "$PROJECT" ]]; then
  echo "拒绝：恢复目标 project 与备份来源相同（$PROJECT）；恢复必须使用新项目名。" >&2
  exit 1
fi
if docker ps -a --filter "label=com.docker.compose.project=${PROJECT}" --format '{{.Names}}' | grep -q .; then
  echo "拒绝：目标项目 $PROJECT 已存在容器；恢复只允许空实例，请先清理或换项目名。" >&2
  exit 1
fi

# 校验备份摘要，避免把损坏/被替换的备份恢复进空实例。
sha_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}
meta_value() { sed -n "s/.*\"$1\": *\"\\([^\"]*\\)\".*/\\1/p" "$BACKUP/metadata.json" | head -1; }
for pair in "postgres.dump:postgresDumpSha256" "rustfs-data.tar.gz:rustfsDataSha256"; do
  file="${pair%%:*}"; key="${pair##*:}"
  want="$(meta_value "$key")"; got="$(sha_of "$BACKUP/$file")"
  if [[ -z "$want" || "$want" != "$got" ]]; then
    echo "备份摘要不匹配：$file want=$want got=$got" >&2; exit 1
  fi
done
echo "备份摘要校验通过"

if docker volume inspect "$PG_VOLUME" >/dev/null 2>&1 || docker volume inspect "$RUSTFS_VOLUME" >/dev/null 2>&1; then
  echo "拒绝：目标项目 $PROJECT 已有数据卷；恢复只允许空实例。请使用新的 --project 名称。" >&2
  exit 1
fi

echo "启动空 PostgreSQL…"
"${COMPOSE[@]}" up -d --pull never --no-build postgres
for _ in $(seq 1 90); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
[[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo unknown)" == "healthy" ]] || {
  echo "PostgreSQL 未健康，无法恢复" >&2; exit 1; }

echo "恢复 PostgreSQL…"
"${COMPOSE[@]}" exec -T postgres pg_restore -U yaji -d yaji --clean --if-exists --no-owner --no-acl <"$BACKUP/postgres.dump"

echo "恢复 RustFS 数据卷…"
docker volume create "$RUSTFS_VOLUME" >/dev/null
docker run --rm --user 0:0 --entrypoint sh -v "$RUSTFS_VOLUME:/data" -v "$(cd "$BACKUP" && pwd):/backup:ro" "$APP_IMAGE" \
  -c 'tar xzf /backup/rustfs-data.tar.gz -C /data && chmod -R a+rwX /data' 

echo "启动恢复实例…"
"${COMPOSE[@]}" up -d --pull never --no-build rustfs app frontend
for _ in $(seq 1 180); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
if [[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo unknown)" != "healthy" ]]; then
  echo "恢复实例启动后健康检查失败；查看 compose logs。" >&2
  exit 1
fi
echo "恢复完成：project=${PROJECT}"
META_FORMAT="$(sed -n 's/.*"formatVersion": *\([0-9]*\).*/\1/p' "$BACKUP/metadata.json" | head -1)"
if [[ "$SKIP_VERIFY" == "1" ]]; then
  echo "已按 --skip-verify 跳过恢复后自动核对（GA 验收不得跳过）。"
elif [[ -n "$META_FORMAT" && "$META_FORMAT" -ge 2 ]]; then
  echo "运行恢复后自动核对（verify-restore.sh）…"
  VERIFY_ARGS=(--env "$ENV_FILE" --backup "$BACKUP" --project "$PROJECT" --compose "$COMPOSE_FILE" --limit "$VERIFY_LIMIT")
  [[ -n "$OVERLAY" ]] && VERIFY_ARGS+=(--overlay "$OVERLAY")
  if ! bash "$DIR/verify-restore.sh" "${VERIFY_ARGS[@]}"; then
    echo "恢复后自动核对失败：恢复实例保留现场，请按上面 FAIL 项处理或重新恢复。" >&2
    exit 1
  fi
else
  echo "旧版备份（formatVersion=${META_FORMAT:-1}）无结构化 metadata：请手动运行 scripts/verify-restore.sh 或按文档核对。"
fi
echo "下一步（验收必须）："
echo "  1) 确认公网与源 Gitea 不可达；"
echo "  2) 用备份前的账号与固定版本 ID 查询作品/版本（verify-restore.sh 已自动核对对象 SHA-256 与私有权限）；"
echo "  3) 在浏览器打开同一固定版本的独立预览。"
echo "注意：目录/LDAP/CA/会话密钥不在备份中，恢复后由运维重新注入。"
