#!/usr/bin/env bash
# 雅集离线发行包回滚（GA）：把容器镜像切回旧版本发行包，并做只读健康/smoke 复核。
#
# 回滚分两层，脚本只自动做第一层（安全、可逆）：
#   1) 镜像回滚（本脚本）：把 yaji.env 的 YAJI_RELEASE_VERSION 切回旧包版本，
#      用旧包 docker-compose.yml 启动旧镜像，等待健康并跑 verify-install.sh。
#      P4 迁移按只增设计，旧二进制通常可运行在新增列/表之上。
#   2) 数据回滚（人工决策，见 docs/upgrade-deploy.md）：若迁移不兼容或数据已损坏，
#      用预升级备份按 restore.sh 恢复到全新 compose 项目，再把反向代理/端口切到恢复实例；
#      不要在旧实例上直接覆盖数据卷（会破坏回滚失败时的最后现场）。
#
# 用法：
#   bash rollback.sh --env yaji.env --from-release-dir /srv/releases/yaji-release-<old> [--project yaji]
#   bash rollback.sh --env yaji.env --from-release-dir ... --backup /srv/yaji-backup/pre-upgrade-<UTC>
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
OLD_DIR=""
PROJECT=""
BACKUP=""
SKIP_SMOKE=0
HEALTH_TIMEOUT="${YAJI_ROLLBACK_HEALTH_TIMEOUT:-240}"

usage() {
  cat <<'EOF'
雅集离线发行包回滚（镜像层）
用法：bash rollback.sh --from-release-dir <旧包目录> [选项]
  --env <file>              配置文件（默认 <当前包目录>/yaji.env）
  --from-release-dir <dir>  要回滚到的旧版本发行包目录（必填）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --backup <dir>            预升级备份目录（只做存在性/元数据校验并打印数据回滚提示）
  --skip-smoke              只等容器健康，不跑 verify-install.sh
  -h, --help                显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 1; }
warn() { printf '警告：%s\n' "$*" >&2; }
say() { printf '==> %s\n' "$*"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --from-release-dir) OLD_DIR="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --skip-smoke) SKIP_SMOKE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
[[ -n "$OLD_DIR" ]] || die "必须用 --from-release-dir 指定旧版本发行包目录"
OLD_DIR="$(cd "$OLD_DIR" && pwd)"
for f in VERSION SHA256SUMS images.manifest.tsv docker-compose.yml verify-install.sh; do
  [[ -f "$OLD_DIR/$f" ]] || die "旧发行包不完整：缺少 $f"
done

VERSION_OF() { sed -n "s/^version=//p" "$1/VERSION" | tail -1; }
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }
OLD_VERSION="$(VERSION_OF "$OLD_DIR")"
[[ -n "$OLD_VERSION" ]] || die "旧包 VERSION 缺少 version="

if grep -q 'CHANGE_ME' "$ENV_FILE"; then
  die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}"
fi
if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"
CUR_VERSION="$(ENV_VALUE YAJI_RELEASE_VERSION)"
[[ -n "$CUR_VERSION" ]] || die "yaji.env 缺少 YAJI_RELEASE_VERSION"

say "1/5 校验旧包 ${OLD_VERSION} 与旧镜像（回滚锚点）"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$OLD_DIR" && sha256sum -c SHA256SUMS >/dev/null) || die "旧包 SHA256SUMS 校验失败"
else
  (cd "$OLD_DIR" && shasum -a 256 -c SHA256SUMS >/dev/null) || die "旧包 SHA256SUMS 校验失败"
fi
head -n 1 "$OLD_DIR/images.manifest.tsv" | grep -q '^# image' || die "旧包镜像清单格式过旧"
missing=0
while IFS=$'\t' read -r image image_id repo_digest arch role; do
  [[ -z "$image" || "$image" == \#* ]] && continue
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    printf '  缺少旧镜像：%s\n' "$image" >&2
    missing=1
    continue
  fi
  actual_id="$(docker image inspect "$image" --format '{{.Id}}')"
  [[ "$(norm_sha "$actual_id")" == "$(norm_sha "$image_id")" ]] \
    || die "旧镜像 ${image} 与清单不一致；请重新 docker load 旧包介质"
  actual_arch="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
  [[ "$actual_arch" == "$arch" ]] || die "旧镜像 ${image} 架构 ${actual_arch} 与清单 ${arch} 不一致"
done <"$OLD_DIR/images.manifest.tsv"
[[ "$missing" -eq 0 ]] || die "旧包预载镜像不完整；先 docker load -i <旧包>/images.tar.gz"

COMPOSE_OLD=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$OLD_DIR/docker-compose.yml")
say "2/5 校验旧 compose 配置与备份引用"
if ! YAJI_RELEASE_VERSION="$OLD_VERSION" "${COMPOSE_OLD[@]}" config --quiet >/dev/null; then
  die "旧 compose 配置渲染失败；检查 yaji.env（新版本新增的必填变量旧 compose 不会读取，但不应报错）"
fi
if [[ -n "$BACKUP" ]]; then
  [[ -d "$BACKUP" ]] || die "备份目录不存在：$BACKUP"
  for f in postgres.dump rustfs-data.tar.gz metadata.json; do
    [[ -f "$BACKUP/$f" ]] || die "备份不完整：缺少 $f"
  done
  say "   预升级备份存在：$BACKUP（数据回滚步骤见 docs/upgrade-deploy.md）"
else
  warn "未提供 --backup：仅做镜像回滚；若迁移不兼容需人工用预升级备份恢复"
fi

if [[ "$CUR_VERSION" == "$OLD_VERSION" ]]; then
  say "3/5 当前已是目标版本 ${OLD_VERSION}（幂等）：只做健康复核"
else
  say "3/5 更新 yaji.env 版本：${CUR_VERSION} → ${OLD_VERSION}"
  ENV_BAK="${ENV_FILE}.bak-pre-rollback-$(date -u +%Y%m%dT%H%M%SZ)"
  cp -p "$ENV_FILE" "$ENV_BAK"
  chmod 600 "$ENV_BAK" 2>/dev/null || true
  ENV_TMP="$(mktemp)"
  awk -v v="$OLD_VERSION" '
    BEGIN { done = 0 }
    /^YAJI_RELEASE_VERSION=/ { print "YAJI_RELEASE_VERSION=" v; done = 1; next }
    { print }
    END { if (!done) print "YAJI_RELEASE_VERSION=" v }
  ' "$ENV_FILE" >"$ENV_TMP"
  cat "$ENV_TMP" >"$ENV_FILE"
  rm -f "$ENV_TMP"
  say "4/5 启动旧版本容器（不拉取、不构建）"
  if ! "${COMPOSE_OLD[@]}" up -d --pull never --no-build; then
    warn "旧镜像启动失败；请人工检查。可尝试：bash ${OLD_DIR}/install.sh --env \"${ENV_FILE}\" --project ${PROJECT}"
    exit 1
  fi
fi

say "5/5 等待健康并复核"
deadline=$((SECONDS + HEALTH_TIMEOUT))
for svc in postgres rustfs app frontend; do
  state=""
  until (( SECONDS >= deadline )); do
    state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
    [[ "$state" == "healthy" || "$state" == "running" ]] && break
    [[ "$state" == "exited" || "$state" == "dead" ]] && break
    sleep 2
  done
  if [[ "$state" != "healthy" && "$state" != "running" ]]; then
    "${COMPOSE_OLD[@]}" logs --tail=120 app postgres rustfs frontend >&2 || true
    die "回滚后 ${svc} 未健康（${state}）；保留现场，按 docs/upgrade-deploy.md 用备份恢复"
  fi
done

if [[ "$SKIP_SMOKE" -eq 1 ]]; then
  warn "已指定 --skip-smoke：不跑 verify-install.sh（不得作为 GA PASS 证据）"
else
  if ! bash "$OLD_DIR/verify-install.sh" --env "$ENV_FILE" --project "$PROJECT"; then
    warn "镜像已回滚到 ${OLD_VERSION}，但 verify-install.sh 有 FAIL；请人工核对，必要时用备份恢复到新项目"
    exit 1
  fi
fi

echo
echo "回滚完成：${CUR_VERSION} → ${OLD_VERSION}（project=${PROJECT}）"
echo "  当前包目录：${OLD_DIR}"
if [[ -n "$BACKUP" ]]; then
  echo "  数据回滚（如需）：按 docs/upgrade-deploy.md 用 ${BACKUP} 恢复到全新项目；不要覆盖当前现场卷。"
fi
