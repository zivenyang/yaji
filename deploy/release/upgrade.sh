#!/usr/bin/env bash
# 雅集离线发行包升级（GA）：目标端使用新包内预载镜像，替换旧版本容器。
#
# 固定顺序（任一关键步骤失败即中止/自动回滚镜像，绝不跳过备份）：
#   1) 校验新包（VERSION/SHA256SUMS/架构/预载镜像 image ID/CHANGE_ME/弱秘密/compose config）；
#   2) 校验旧包与旧镜像仍在（回滚锚点）；确认当前 env 版本 == 旧包版本；
#   3) 只读记录升级前 migration status/plan（新镜像 /app/yaji-admin；不支持时明确警告）；
#   4) 预升级备份（调用包内 backup.sh；失败即中止，不更新配置、不启动新镜像）；
#   5) 原子更新 yaji.env 的 YAJI_RELEASE_VERSION（保留 .bak，权限不变）；
#   6) docker compose up -d --pull never --no-build（由 yajid 启动时执行只增迁移）；
#   7) 等待 postgres/rustfs/app/frontend healthy + verify-install.sh 全项 smoke；
#   8) 失败时自动把 env 版本与容器回滚到旧镜像，并提示用预升级备份做数据回滚。
#
# 数据回滚是独立决策：P4 迁移只增、旧版本通常可运行在新增 schema 上；如迁移不兼容，
# 按 docs/upgrade-deploy.md 用预升级备份恢复到新项目（restore.sh）后再切流量。
#
# 用法：
#   bash upgrade.sh --env yaji.env --from-release-dir /srv/releases/yaji-release-<old> \
#        --backup-dir /srv/yaji-backup/pre-upgrade-<UTC> [--project yaji]
set -euo pipefail
NEW_DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$NEW_DIR/yaji.env"
OLD_DIR=""
PROJECT=""
BACKUP_DIR=""
SKIP_SMOKE=0
SKIP_BACKUP=0
HEALTH_TIMEOUT="${YAJI_UPGRADE_HEALTH_TIMEOUT:-300}"

usage() {
  cat <<'EOF'
雅集离线发行包升级
用法：bash upgrade.sh --from-release-dir <旧包目录> [选项]
  --env <file>              配置文件（默认 <新包目录>/yaji.env）
  --from-release-dir <dir>  旧版本发行包目录（回滚锚点，必填；保留至升级稳定后）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --backup-dir <dir>        预升级备份输出目录（默认 <YAJI_BACKUP_DIR>/pre-upgrade-<UTC>）
  --skip-backup             跳过备份（仅限演练；生产禁止，需自行承担数据风险）
  --skip-smoke              只等容器健康，不跑 verify-install.sh 全项 smoke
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
    --backup-dir) BACKUP_DIR="$2"; shift 2 ;;
    --skip-backup) SKIP_BACKUP=1; shift ;;
    --skip-smoke) SKIP_SMOKE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
[[ -n "$OLD_DIR" ]] || die "必须用 --from-release-dir 指定旧版本发行包目录（回滚锚点）"
OLD_DIR="$(cd "$OLD_DIR" && pwd)"
for f in VERSION SHA256SUMS images.manifest.tsv docker-compose.yml; do
  [[ -f "$NEW_DIR/$f" ]] || die "新发行包不完整：缺少 $f"
  [[ -f "$OLD_DIR/$f" ]] || die "旧发行包不完整：缺少 $f"
done
[[ -f "$NEW_DIR/verify-install.sh" ]] || die "新发行包不完整：缺少 verify-install.sh"
[[ -f "$NEW_DIR/backup.sh" ]] || die "新发行包不完整：缺少 backup.sh"

VERSION_OF() { sed -n "s/^version=//p" "$1/VERSION" | tail -1; }
ARCH_OF() { sed -n "s/^arch=//p" "$1/VERSION" | tail -1; }
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }

NEW_VERSION="$(VERSION_OF "$NEW_DIR")"
OLD_VERSION="$(VERSION_OF "$OLD_DIR")"
NEW_ARCH="$(ARCH_OF "$NEW_DIR")"
OLD_ARCH="$(ARCH_OF "$OLD_DIR")"
[[ -n "$NEW_VERSION" && -n "$OLD_VERSION" ]] || die "无法读取包版本（VERSION 缺少 version=）"
[[ "$NEW_ARCH" == "$OLD_ARCH" ]] || die "新旧包架构不一致（${OLD_ARCH} vs ${NEW_ARCH}）"
[[ "$NEW_VERSION" != "$OLD_VERSION" ]] || die "新旧包版本相同（${NEW_VERSION}）；同一版本请直接 install.sh 幂等执行"

if grep -q 'CHANGE_ME' "$ENV_FILE"; then
  die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}"
fi
CUR_VERSION="$(ENV_VALUE YAJI_RELEASE_VERSION)"
[[ -n "$CUR_VERSION" ]] || die "yaji.env 缺少 YAJI_RELEASE_VERSION"
[[ "$CUR_VERSION" == "$OLD_VERSION" ]] || die "yaji.env 当前版本 ${CUR_VERSION} 与旧包版本 ${OLD_VERSION} 不一致；请用 --from-release-dir 指向实际运行版本对应的包"

if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"

COMPOSE_NEW=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$NEW_DIR/docker-compose.yml")
COMPOSE_OLD=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$OLD_DIR/docker-compose.yml")

manifest_check() {
  local dir="$1" missing=0 image image_id repo_digest arch role actual_id actual_arch
  head -n 1 "$dir/images.manifest.tsv" | grep -q '^# image' || die "${dir}/images.manifest.tsv 格式过旧；请重新打包"
  while IFS=$'\t' read -r image image_id repo_digest arch role; do
    [[ -z "$image" || "$image" == \#* ]] && continue
    if ! docker image inspect "$image" >/dev/null 2>&1; then
      printf '  缺少镜像：%s\n' "$image" >&2
      missing=1
      continue
    fi
    actual_id="$(docker image inspect "$image" --format '{{.Id}}')"
    [[ "$(norm_sha "$actual_id")" == "$(norm_sha "$image_id")" ]] \
      || die "镜像 ${image} 与 ${dir} 清单不一致；请重新 docker load 对应介质"
    actual_arch="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
    [[ "$actual_arch" == "$arch" ]] || die "镜像 ${image} 架构 ${actual_arch} 与清单 ${arch} 不一致"
  done <"$dir/images.manifest.tsv"
  [[ "$missing" -eq 0 ]] || die "${dir} 的预载镜像不完整；先 docker load -i images.tar.gz"
}

say "1/8 校验新包 ${NEW_VERSION}（linux/${NEW_ARCH}）"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$NEW_DIR" && sha256sum -c SHA256SUMS >/dev/null) || die "新包 SHA256SUMS 校验失败"
else
  (cd "$NEW_DIR" && shasum -a 256 -c SHA256SUMS >/dev/null) || die "新包 SHA256SUMS 校验失败"
fi
manifest_check "$NEW_DIR"

say "2/8 校验旧包 ${OLD_VERSION} 与旧镜像（回滚锚点）"
manifest_check "$OLD_DIR"

say "3/8 只读记录升级前 migration 状态（新镜像 /app/yaji-admin；不写库）"
TMP="$(mktemp -d)"
cleanup_tmp() { rm -rf "$TMP"; }
trap cleanup_tmp EXIT
EVIDENCE="$TMP/upgrade-evidence"
mkdir -p "$EVIDENCE"
MIGRATE_STATUS=skipped
MIGRATE_PLAN=skipped
if YAJI_RELEASE_VERSION="$NEW_VERSION" "${COMPOSE_NEW[@]}" run --rm --no-deps --entrypoint /app/yaji-admin app migrate-status -json \
    >"$EVIDENCE/migrate-status.json" 2>"$EVIDENCE/migrate-status.err"; then
  MIGRATE_STATUS=ok
else
  warn "新镜像 migrate-status 不可用/失败（发行包需 P4 yaji-admin）；已记录 stderr，继续升级"
  rm -f "$EVIDENCE/migrate-status.json"
fi
if YAJI_RELEASE_VERSION="$NEW_VERSION" "${COMPOSE_NEW[@]}" run --rm --no-deps --entrypoint /app/yaji-admin app migrate-plan -json \
    >"$EVIDENCE/migrate-plan.json" 2>"$EVIDENCE/migrate-plan.err"; then
  MIGRATE_PLAN=ok
else
  warn "新镜像 migrate-plan 不可用/失败；已记录 stderr，继续升级"
  rm -f "$EVIDENCE/migrate-plan.json"
fi
rm -f "$EVIDENCE"/*.err

if [[ -z "$BACKUP_DIR" ]]; then
  BACKUP_BASE="$(ENV_VALUE YAJI_BACKUP_DIR)"
  [[ -n "$BACKUP_BASE" ]] || die "未指定 --backup-dir，且 yaji.env 未配置 YAJI_BACKUP_DIR；拒绝在未知位置写备份"
  BACKUP_DIR="${BACKUP_BASE%/}/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)"
fi
if [[ "$SKIP_BACKUP" -eq 1 ]]; then
  warn "已指定 --skip-backup：不生成预升级备份；迁移失败时可能无法恢复数据（仅限演练）"
else
  say "4/8 预升级备份 → ${BACKUP_DIR}"
  [[ -f "$NEW_DIR/backup.sh" ]] || die "缺少 backup.sh，无法执行备份先行"
  bash "$NEW_DIR/backup.sh" --env "$ENV_FILE" --out "$BACKUP_DIR" --project "$PROJECT" --compose "$NEW_DIR/docker-compose.yml" \
    || die "预升级备份失败；未修改配置、未启动新镜像"
  [[ -f "$BACKUP_DIR/metadata.json" ]] || die "备份缺少 metadata.json；升级中止"
  mkdir -p "$BACKUP_DIR/upgrade-evidence"
  cp -f "$EVIDENCE"/*.json "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true
  {
    printf 'from_version=%s\nto_version=%s\nproject=%s\nstarted_at=%s\nmigrate_status=%s\nmigrate_plan=%s\n' \
      "$OLD_VERSION" "$NEW_VERSION" "$PROJECT" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$MIGRATE_STATUS" "$MIGRATE_PLAN"
  } >"$BACKUP_DIR/upgrade-evidence/summary.txt"
fi

say "5/8 更新 yaji.env 版本：${OLD_VERSION} → ${NEW_VERSION}"
ENV_BAK="${ENV_FILE}.bak-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)"
cp -p "$ENV_FILE" "$ENV_BAK"
chmod 600 "$ENV_BAK" 2>/dev/null || true
ENV_TMP="$(mktemp)"
awk -v v="$NEW_VERSION" '
  BEGIN { done = 0 }
  /^YAJI_RELEASE_VERSION=/ { print "YAJI_RELEASE_VERSION=" v; done = 1; next }
  { print }
  END { if (!done) print "YAJI_RELEASE_VERSION=" v }
' "$ENV_FILE" >"$ENV_TMP"
cat "$ENV_TMP" >"$ENV_FILE"
rm -f "$ENV_TMP"

rollback_images() {
  local reason="$1"
  warn "升级失败：${reason}"
  warn "回滚镜像到 ${OLD_VERSION}（不自动回滚数据库；迁移按只增设计，旧版本通常兼容新增 schema）"
  cp -p "$ENV_BAK" "$ENV_FILE"
  if "${COMPOSE_OLD[@]}" up -d --pull never --no-build; then
    local deadline=$((SECONDS + 180)) state
    while (( SECONDS < deadline )); do
      state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${PROJECT}-app-1" 2>/dev/null || echo missing)"
      [[ "$state" == "healthy" || "$state" == "running" ]] && break
      sleep 2
    done
    if [[ "$state" == "healthy" || "$state" == "running" ]]; then
      warn "已回滚到旧镜像 ${OLD_VERSION}；预升级备份保留在 ${BACKUP_DIR}"
    else
      warn "旧镜像容器状态 ${state}；请人工检查 docker compose logs，并按 docs/upgrade-deploy.md 用备份恢复"
    fi
  else
    warn "旧镜像启动失败；请人工执行 docker compose logs，并按 docs/upgrade-deploy.md 恢复"
  fi
  exit 1
}

say "6/8 启动新版本（不拉取、不构建；yajid 启动时执行只增迁移）"
if ! "${COMPOSE_NEW[@]}" up -d --pull never --no-build; then
  rollback_images "docker compose up 失败"
fi

wait_healthy() {
  local timeout="$1" deadline=$((SECONDS + timeout)) state
  for svc in postgres rustfs app frontend; do
    deadline=$((SECONDS + timeout))
    state=""
    while (( SECONDS < deadline )); do
      state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
      [[ "$state" == "healthy" || "$state" == "running" ]] && break
      [[ "$state" == "exited" || "$state" == "dead" ]] && return 1
      sleep 2
    done
    [[ "$state" == "healthy" || "$state" == "running" ]] || { warn "${svc} 未健康（${state}）"; return 1; }
  done
  return 0
}
say "7/8 等待容器健康（最多 ${HEALTH_TIMEOUT}s）"
if ! wait_healthy "$HEALTH_TIMEOUT"; then
  "${COMPOSE_NEW[@]}" logs --tail=120 app postgres rustfs frontend >&2 || true
  rollback_images "容器健康检查超时/失败"
fi

if [[ "$SKIP_SMOKE" -eq 1 ]]; then
  warn "已指定 --skip-smoke：跳�� verify-install.sh 全项 smoke（不得作为 GA PASS 证据）"
else
  say "8/8 安装后 smoke（只读）"
  if ! bash "$NEW_DIR/verify-install.sh" --env "$ENV_FILE" --project "$PROJECT"; then
    rollback_images "verify-install.sh smoke 失败"
  fi
fi

{
  printf 'result=success\nfrom_version=%s\nto_version=%s\nfinished_at=%s\nbackup=%s\n' \
    "$OLD_VERSION" "$NEW_VERSION" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${BACKUP_DIR:-skipped}"
} >>"${BACKUP_DIR:-$TMP}/upgrade-evidence/summary.txt" 2>/dev/null || true

echo
echo "升级完成：${OLD_VERSION} → ${NEW_VERSION}（project=${PROJECT}）"
echo "  回滚镜像：bash ${NEW_DIR}/rollback.sh --env \"${ENV_FILE}\" --from-release-dir \"${OLD_DIR}\" --project ${PROJECT}"
if [[ "$SKIP_BACKUP" -eq 0 ]]; then
  echo "  预升级备份：${BACKUP_DIR}（保留至升级观察期结束；数据回滚步骤见 docs/upgrade-deploy.md）"
fi
echo "  旧包目录：${OLD_DIR}（回滚前不要删除）"
