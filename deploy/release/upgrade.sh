#!/usr/bin/env bash
# 雅集离线发行包升级（P1-01 复评整改版）。
#
# 兼容性：
#   - 旧包 images.manifest.tsv 支持 5 列（image/image_id/repo_digest/arch/role）与
#     基线 4 列（image/digest/arch/role）；4 列 digest 只有明确是 sha256:<imageID>
#     时才可用于实际镜像绑定，RepoDigest 形式在 docker load 后不可复核，按“无法验证”处理。
#   - 旧包可以没有 verify-install.sh：升级失败回退时改用内置 legacy smoke
#     （HTTP 200 + 顶层 status=ok + session instance + SPA）。
#
# 固定顺序（关键步骤失败即中止，绝不跳过备份或迁移预检）：
#   1) 锁 + 校验新包（SHA256SUMS/架构/manifest image ID/compose 模板/compose 渲染）；
#   2) 校验旧包与旧镜像，解析实际运行容器镜像与真实数据卷作为备份/回滚锚点；
#   3) 迁移预检（新镜像只读 migrate-status/migrate-plan）：失败必须停止；
#   4) 备份先行（旧 compose + 实际运行 app 镜像 + 实际 rustfs 卷）；备份/收尾失败停止；
#   5) 锁定 env 与镜像（env 哈希、旧/新 image ID 二次核对）；不一致停止；
#   6) 原子切换 env 版本并启动新镜像；启动后核对实际运行 Image ID 与清单一致；
#   7) 健康 + verify-install 严格 smoke（200+degraded 不得 PASS）；
#   8) 任一步失败：先探测数据库实际迁移 head；只有旧镜像认识该 head 才自动回退，
#      否则保持新栈/现场并要求用匹配旧包的备份恢复到新实例（旧镜像不兼容新库）；回退后验证旧栈健康/镜像绑定/legacy smoke，
#      证据写入备份目录 upgrade-evidence/；回退失败明确要求人工按备份恢复。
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
雅集离线发行包升级（备份先行 + 迁移预检 fail-closed）
用法：bash upgrade.sh --from-release-dir <旧包目录> [选项]
  --env <file>              配置文件（默认 <新包目录>/yaji.env）
  --from-release-dir <dir>  旧版本发行包目录（回滚锚点，必填；保留至升级稳定后）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --backup-dir <dir>        预升级备份输出目录（默认 <YAJI_BACKUP_DIR>/pre-upgrade-<UTC>）
  --skip-backup             跳过备份（仅限演练；证据中标记 skipped，禁止用于生产）
  --skip-smoke              跳过 verify-install（仅限演练；不得作为 GA PASS 证据）
  -h, --help                显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 1; }
warn() { printf '警告：%s\n' "$*" >&2; }
say() { printf '==> %s\n' "$*"; }
norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }
sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  else shasum -a 256 "$1" | awk '{print $1}'; fi
}
sha256_check() {
  if command -v sha256sum >/dev/null 2>&1; then (cd "$1" && sha256sum -c SHA256SUMS >/dev/null)
  else (cd "$1" && shasum -a 256 -c SHA256SUMS >/dev/null); fi
}
container_running() { [[ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || echo false)" == "true" ]]; }
container_healthy_or_running() {
  local state
  state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$1" 2>/dev/null || echo missing)"
  [[ "$state" == "healthy" || "$state" == "running" ]]
}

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
command -v python3 >/dev/null 2>&1 || die "缺少 python3：升级需要结构化解析迁移预检 JSON（拒绝 grep 猜测）"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
[[ -n "$OLD_DIR" ]] || die "必须用 --from-release-dir 指定旧版本发行包目录（回滚锚点）"
OLD_DIR="$(cd "$OLD_DIR" && pwd)"
for f in VERSION SHA256SUMS images.manifest.tsv docker-compose.yml; do
  [[ -f "$NEW_DIR/$f" ]] || die "新发行包不完整：缺少 $f"
  [[ -f "$OLD_DIR/$f" ]] || die "旧发行包不完整：缺少 $f"
done
[[ -f "$NEW_DIR/verify-install.sh" ]] || die "新发行包不完整：缺少 verify-install.sh（新版本升级必须带严格 smoke）"
[[ -f "$NEW_DIR/backup.sh" ]] || die "新发行包不完整：缺少 backup.sh"

VERSION_OF() { sed -n "s/^version=//p" "$1/VERSION" | tail -1; }
ARCH_OF() { sed -n "s/^arch=//p" "$1/VERSION" | tail -1; }
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }

NEW_VERSION="$(VERSION_OF "$NEW_DIR")"
OLD_VERSION="$(VERSION_OF "$OLD_DIR")"
NEW_ARCH="$(ARCH_OF "$NEW_DIR")"
OLD_ARCH="$(ARCH_OF "$OLD_DIR")"
[[ -n "$NEW_VERSION" && -n "$OLD_VERSION" ]] || die "无法读取包版本（VERSION 缺少 version=）"
[[ "$NEW_ARCH" == "$OLD_ARCH" ]] || die "新旧包架构不一致（${OLD_ARCH} vs ${NEW_ARCH}）"
[[ "$NEW_VERSION" != "$OLD_VERSION" ]] || die "新旧包版本相同（${NEW_VERSION}）；同一版本请直接 install.sh 幂等执行"
if grep -qE '^[[:space:]]*[A-Za-z_][A-Za-z0-9_]*=.*CHANGE_ME' "$ENV_FILE"; then die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}"; fi
CUR_VERSION="$(ENV_VALUE YAJI_RELEASE_VERSION)"
[[ -n "$CUR_VERSION" ]] || die "yaji.env 缺少 YAJI_RELEASE_VERSION"
[[ "$CUR_VERSION" == "$OLD_VERSION" ]] || die "yaji.env 当前版本 ${CUR_VERSION} 与旧包版本 ${OLD_VERSION} 不一致；请用 --from-release-dir 指向实际运行版本对应的包"
if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"

COMPOSE_NEW=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$NEW_DIR/docker-compose.yml")
COMPOSE_OLD=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$OLD_DIR/docker-compose.yml")

# ---------------------------------------------------------------------------
# 清单解析：5 列 / 基线 4 列兼容
# ---------------------------------------------------------------------------
manifest_format() {
  awk -F'\t' 'NR==1{ if ($0 ~ /^# image\timage_id\t/) print 5; else if ($0 ~ /^# image\tdigest\t/) print 4; else print 0; exit }' "$1/images.manifest.tsv"
}
manifest_image_ref() { awk -F'\t' -v role="$2" '/^#/ {next} $NF==role {print $1; exit}' "$1/images.manifest.tsv"; }
manifest_expected_id() { # 仅 5 列或 4 列里的 sha256:imageID 可验证
  local fmt dir="$1" role="$2" field
  fmt="$(manifest_format "$dir")"
  field="$(awk -F'\t' -v role="$role" '/^#/ {next} $NF==role {print $2; exit}' "$dir/images.manifest.tsv")"
  [[ -n "$field" ]] || return 0
  if [[ "$fmt" == "5" ]]; then
    printf '%s' "$field"
  elif [[ "$field" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    printf '%s' "$field"
  fi
  # 4 列 RepoDigest（repo@sha256:...）在 docker load 后不可复核，返回空。
}
manifest_validate() {
  local dir="$1" fmt roles="" image id_field arch role count=0 f=()
  fmt="$(manifest_format "$dir")"
  [[ "$fmt" == "5" || "$fmt" == "4" ]] || die "${dir}/images.manifest.tsv 格式无法识别（既不是当前 5 列也不是基线 4 列）"
  while IFS=$'\t' read -r -a f; do
    [[ "${#f[@]}" -eq 0 || "${f[0]}" == \#* ]] && continue
    image="${f[0]}"
    if [[ "$fmt" == "5" ]]; then
      id_field="${f[1]:-}"; arch="${f[3]:-}"; role="${f[4]:-}"
      [[ "$id_field" == sha256:* ]] || die "${dir}/images.manifest.tsv 5 列清单缺少 sha256 image ID：${image}"
    else
      id_field="${f[1]:-}"; arch="${f[2]:-}"; role="${f[3]:-}"
    fi
    [[ -n "$image" && -n "$arch" && -n "$role" ]] || die "${dir}/images.manifest.tsv 行字段不足：${image}"
    [[ "$arch" == "linux/${NEW_ARCH#linux/}" ]] || die "${dir}/images.manifest.tsv 架构 ${arch} 与包架构 linux/${NEW_ARCH#linux/} 不一致"
    case "$role" in
      yaji-app|yaji-frontend|runtime-db|runtime-object-store) : ;;
      *) die "${dir}/images.manifest.tsv 未知角色：${role}（4 列旧格式请确认第 4 列是 role）" ;;
    esac
    case " $roles " in *" $role "*) die "${dir}/images.manifest.tsv 角色重复：${role}" ;; esac
    roles="$roles $role"
    count=$((count + 1))
  done <"$dir/images.manifest.tsv"
  [[ "$count" -eq 4 ]] || die "${dir}/images.manifest.tsv 必须包含 4 个运行时镜像（当前 ${count}）"
}
images_loaded_check() {
  local dir="$1" image id_field arch role actual missing=0 fmt f=() expected
  fmt="$(manifest_format "$dir")"
  while IFS=$'\t' read -r -a f; do
    [[ "${#f[@]}" -eq 0 || "${f[0]}" == \#* ]] && continue
    image="${f[0]}"
    if [[ "$fmt" == "5" ]]; then id_field="${f[1]:-}"; arch="${f[3]:-}"; role="${f[4]:-}"
    else id_field="${f[1]:-}"; arch="${f[2]:-}"; role="${f[3]:-}"; fi
    if ! docker image inspect "$image" >/dev/null 2>&1; then
      printf '  缺少镜像：%s（先 docker load -i images.tar.gz）\n' "$image" >&2
      missing=1; continue
    fi
    actual="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
    [[ "$actual" == "$arch" ]] || die "镜像 ${image} 架构 ${actual} 与清单 ${arch} 不一致"
    expected="$(manifest_expected_id "$dir" "$role")"
    if [[ -n "$expected" ]]; then
      actual="$(docker image inspect "$image" --format '{{.Id}}')"
      [[ "$(norm_sha "$actual")" == "$(norm_sha "$expected")" ]] \
        || die "镜像 ${image} 与清单 image ID 不一致（同 tag 不同镜像，拒绝升级）"
    fi
  done <"$dir/images.manifest.tsv"
  [[ "$missing" -eq 0 ]] || die "${dir} 的预载镜像不完整；先 docker load -i images.tar.gz"
}
verify_runtime_images() { # dir；校验实际运行容器 Image ID / image ref 与清单绑定
  local dir="$1" role svc cid expected actual_ref actual_id
  for pair in "yaji-app:app" "yaji-frontend:frontend" "runtime-db:postgres" "runtime-object-store:rustfs"; do
    role="${pair%%:*}"; svc="${pair##*:}"
    cid="${PROJECT}-${svc}-1"
    expected="$(manifest_expected_id "$dir" "$role")"
    local want_ref; want_ref="$(manifest_image_ref "$dir" "$role")"
    actual_ref="$(docker inspect -f '{{.Config.Image}}' "$cid" 2>/dev/null || true)"
    actual_id="$(docker inspect -f '{{.Image}}' "$cid" 2>/dev/null || true)"
    [[ -n "$actual_id" ]] || { warn "无法读取运行容器 ${cid} 镜像"; return 1; }
    if [[ -n "$want_ref" && "$actual_ref" != "$want_ref" ]]; then
      warn "运行容器 ${cid} image=${actual_ref} 与清单 ${want_ref} 不一致"; return 1
    fi
    if [[ -n "$expected" ]]; then
      [[ "$(norm_sha "$actual_id")" == "$(norm_sha "$expected")" ]] \
        || { warn "运行容器 ${cid} Image ID $(norm_sha "$actual_id") 与清单 $(norm_sha "$expected") 不一致"; return 1; }
      printf 'PASS 运行镜像绑定 %s image_id=%s\n' "$cid" "$(norm_sha "$expected")"
    else
      printf 'WARN 旧清单角色 %s 为 RepoDigest 形式，docker load 后无法复核 image ID；已校验 image ref=%s\n' "$role" "$actual_ref"
    fi
  done
  return 0
}
wait_healthy() {
  local timeout="$1" deadline state runstate svc
  for svc in postgres rustfs app frontend; do
    deadline=$((SECONDS + timeout))
    state=""
    while (( SECONDS < deadline )); do
      state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
      runstate="$(docker inspect -f '{{.State.Status}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
      if [[ "$state" == "healthy" ]] || { [[ "$state" == "none" ]] && [[ "$runstate" == "running" ]]; }; then break; fi
      [[ "$state" == "exited" || "$state" == "dead" || "$runstate" == "exited" ]] && return 1
      sleep 2
    done
    if [[ "$state" != "healthy" ]] && ! { [[ "$state" == "none" ]] && [[ "$runstate" == "running" ]]; }; then
      warn "${svc} 未健康（health=${state} run=${runstate}）"; return 1
    fi
  done
  return 0
}
legacy_smoke() { # 旧镜像无 dependencies 的兼容 smoke
  local port base tmp
  port="$(ENV_VALUE YAJI_WEB_PORT)"; port="${port:-18080}"
  base="http://127.0.0.1:${port}"
  tmp="$(mktemp -d)"
  local code inst
  code="$(curl -sS --max-time 10 -o "$tmp/health.json" -w '%{http_code}' "$base/healthz" 2>/dev/null || echo 000)"
  [[ "$code" == "200" ]] || { rm -rf "$tmp"; warn "legacy smoke /healthz HTTP ${code}"; return 1; }
  inst="$(python3 - "$tmp/health.json" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1])); print(d.get("instance","") if isinstance(d,dict) else "")
except Exception:
    print("")
PY
)"
  [[ -z "${EXPECT_INSTANCE:-}" || "$inst" == "$EXPECT_INSTANCE" ]] || { rm -rf "$tmp"; warn "legacy smoke instance=${inst} 期望 ${EXPECT_INSTANCE}"; return 1; }
  code="$(curl -sS --max-time 10 -o "$tmp/index.html" -w '%{http_code}' "$base/" 2>/dev/null || echo 000)"
  if [[ "$code" != "200" ]] || ! grep -qi 'id="root"' "$tmp/index.html"; then
    rm -rf "$tmp"; warn "legacy smoke SPA 检查失败（HTTP ${code}）"; return 1
  fi
  rm -rf "$tmp"
  return 0
}

# ---------- 0) 锁 ----------
LOCK_DIR="${ENV_FILE}.upgrade.lock"
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
  die "检测到 ${LOCK_DIR}：已有升级/回滚进程在运行；禁止并发变更同一实例"
fi
cleanup_lock() { rm -rf "$LOCK_DIR"; }
trap cleanup_lock EXIT
ENV_SHA_START="$(sha256_file "$ENV_FILE")"
EXPECT_INSTANCE="$(ENV_VALUE YAJI_INSTANCE_ID)"; EXPECT_INSTANCE="${EXPECT_INSTANCE:-$PROJECT}"
TMP="$(mktemp -d)"
cleanup_tmp() { rm -rf "$TMP"; }
trap 'cleanup_tmp; cleanup_lock' EXIT
EVIDENCE="$TMP/upgrade-evidence"
mkdir -p "$EVIDENCE"

# ---------- 1) 新包 ----------
say "1/9 校验新包 ${NEW_VERSION}（${NEW_ARCH}）"
sha256_check "$NEW_DIR" || die "新包 SHA256SUMS 校验失败"
manifest_validate "$NEW_DIR"
images_loaded_check "$NEW_DIR"
if ! "${COMPOSE_NEW[@]}" config --quiet >/dev/null 2>"$EVIDENCE/new-compose.err"; then
  cat "$EVIDENCE/new-compose.err" >&2 || true
  die "新 compose 无法渲染（检查 yaji.env / 模板变量）"
fi
rm -f "$EVIDENCE/new-compose.err"

# ---------- 2) 旧包 + 实际运行锚点 ----------
say "2/9 校验旧包 ${OLD_VERSION} 与运行中镜像/数据卷锚点"
sha256_check "$OLD_DIR" || die "旧包 SHA256SUMS 校验失败（回滚锚点不可信）"
manifest_validate "$OLD_DIR"
images_loaded_check "$OLD_DIR"
for svc in postgres rustfs app frontend; do
  container_running "${PROJECT}-${svc}-1" || die "运行中缺少 ${PROJECT}-${svc}-1；拒绝在未知状态上升级"
done
ACTUAL_APP_IMAGE="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-app-1")"
ACTUAL_APP_ID="$(docker inspect -f '{{.Image}}' "${PROJECT}-app-1")"
ACTUAL_FRONTEND_IMAGE="$(docker inspect -f '{{.Config.Image}}' "${PROJECT}-frontend-1")"
ACTUAL_FRONTEND_ID="$(docker inspect -f '{{.Image}}' "${PROJECT}-frontend-1")"
EXPECTED_OLD_APP_ID="$(manifest_expected_id "$OLD_DIR" yaji-app)"
[[ -n "$EXPECTED_OLD_APP_ID" ]] || die "旧包清单无法给出 yaji-app 的 image ID（4 列 RepoDigest 形式）；无法建立可信回滚/备份锚点，拒绝升级"
[[ "$(norm_sha "$ACTUAL_APP_ID")" == "$(norm_sha "$EXPECTED_OLD_APP_ID")" ]] \
  || die "实际运行 app 镜像 ID($(norm_sha "$ACTUAL_APP_ID")) 与旧包清单($(norm_sha "$EXPECTED_OLD_APP_ID")) 不一致；拒绝升级"
ACTUAL_RUSTFS_VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "${PROJECT}-rustfs-1")"
ACTUAL_PG_VOLUME="$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "${PROJECT}-postgres-1")"
[[ -n "$ACTUAL_RUSTFS_VOLUME" ]] || die "无法解析实际 rustfs 数据卷（/data）"
[[ -n "$ACTUAL_PG_VOLUME" ]] || die "无法解析实际 PostgreSQL 数据卷（/var/lib/postgresql/data）"
[[ "$ACTUAL_RUSTFS_VOLUME" == "${PROJECT}_yaji-rustfs" ]] || die "实际 rustfs 卷 ${ACTUAL_RUSTFS_VOLUME} 不是项目专属卷"
[[ "$ACTUAL_PG_VOLUME" == "${PROJECT}_yaji-postgres" ]] || die "实际 PostgreSQL 卷 ${ACTUAL_PG_VOLUME} 不是项目专属卷"
# 旧 compose 用当前 env（旧版本）渲染必须通过
if ! YAJI_RELEASE_VERSION="$OLD_VERSION" "${COMPOSE_OLD[@]}" config --quiet >/dev/null 2>"$EVIDENCE/old-compose.err"; then
  cat "$EVIDENCE/old-compose.err" >&2 || true
  die "旧 compose 无法用当前 env 渲染；请确认 --from-release-dir 对应实际运行栈"
fi
rm -f "$EVIDENCE/old-compose.err"
{
  printf 'old_version=%s\nnew_version=%s\nactual_app_image=%s\nactual_app_id=%s\nactual_frontend_image=%s\nactual_frontend_id=%s\nactual_pg_volume=%s\nactual_rustfs_volume=%s\n' \
    "$OLD_VERSION" "$NEW_VERSION" "$ACTUAL_APP_IMAGE" "$(norm_sha "$ACTUAL_APP_ID")" "$ACTUAL_FRONTEND_IMAGE" "$(norm_sha "$ACTUAL_FRONTEND_ID")" "$ACTUAL_PG_VOLUME" "$ACTUAL_RUSTFS_VOLUME"
} >"$EVIDENCE/anchors.txt"

# ---------- 3) 迁移预检（失败停止） ----------
say "3/9 迁移预检（新镜像只读 migrate-status/migrate-plan；失败即停止）"
run_admin_json() { # cmd outfile
  local cmd="$1" out="$2"
  YAJI_RELEASE_VERSION="$NEW_VERSION" "${COMPOSE_NEW[@]}" run --rm --no-deps \
    --entrypoint /app/yaji-admin app "$cmd" -json >"$out" 2>"${out}.err"
}
if ! run_admin_json migrate-status "$EVIDENCE/migrate-status.raw.json"; then
  cat "$EVIDENCE/migrate-status.raw.json.err" >&2 || true
  die "迁移预检失败：新镜像 migrate-status 不可用或 DB 不可达；升级中止（不修改配置、不启动新镜像）"
fi
if ! run_admin_json migrate-plan "$EVIDENCE/migrate-plan.raw.json"; then
  cat "$EVIDENCE/migrate-plan.raw.json.err" >&2 || true
  die "迁移预检失败：新镜像 migrate-plan 不可用；升级中止"
fi
rm -f "$EVIDENCE"/*.err
python3 - "$EVIDENCE/migrate-status.raw.json" <<'PYSTATUS'
import json, sys
raw = open(sys.argv[1], encoding="utf-8", errors="replace").read()
start, end = raw.find("{"), raw.rfind("}")
if start < 0 or end < 0:
    print("迁移预检 malformed：migrate-status 输出不是 JSON", file=sys.stderr); sys.exit(1)
try:
    d = json.loads(raw[start:end+1])
except Exception as exc:
    print(f"迁移预检 malformed：{exc}", file=sys.stderr); sys.exit(1)
problems = []
if d.get("migrationLockHeld") is True:
    problems.append("migrationLockHeld=true（已有迁移进程）")
for key in ("checksumMismatches", "nameMismatches", "unknownApplied"):
    v = d.get(key)
    if v not in (None, [], 0, False):
        problems.append(f"{key}={v!r}（迁移历史异常）")
if problems:
    print("迁移预检拒绝：" + "; ".join(problems), file=sys.stderr); sys.exit(1)
# 旧库（checksum 列引入前）的未回填版本是预期状态：新迁移器会在下次执行迁移时
# 自动回填；记录数量与版本，不阻断升级（否则所有 P2/P3 老库都无法升级）。
unrecorded = d.get("unrecordedChecksums") or []
if unrecorded:
    print(f"迁移预检提示：{len(unrecorded)} 条历史迁移尚无 checksum（旧库预期，启动迁移时自动回填）")
print(f"迁移预检通过：head={d.get('head')} appliedHead={d.get('appliedHead')} pending={d.get('pending')} upToDate={d.get('upToDate')}")
PYSTATUS
cp "$EVIDENCE/migrate-status.raw.json" "$EVIDENCE/migrate-status.json"
cp "$EVIDENCE/migrate-plan.raw.json" "$EVIDENCE/migrate-plan.json"
rm -f "$EVIDENCE"/*.raw.json

# ---------- 4) 备份先行 ----------
if [[ -z "$BACKUP_DIR" ]]; then
  BACKUP_BASE="$(ENV_VALUE YAJI_BACKUP_DIR)"
  [[ -n "$BACKUP_BASE" ]] || die "未指定 --backup-dir，且 yaji.env 未配置 YAJI_BACKUP_DIR；拒绝在未知位置写备份"
  BACKUP_DIR="${BACKUP_BASE%/}/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)"
fi
if [[ "$SKIP_BACKUP" -eq 1 ]]; then
  warn "已指定 --skip-backup：不生成预升级备份（仅限演练；证据标记 skipped）"
  BACKUP_RESULT=skipped
else
  say "4/9 预升级备份（旧 compose + 实际运行镜像/卷）→ ${BACKUP_DIR}"
  [[ -f "$NEW_DIR/backup.sh" ]] || die "缺少 backup.sh，无法执行备份先行"
  if ! YAJI_RUSTFS_VOLUME="$ACTUAL_RUSTFS_VOLUME" bash "$NEW_DIR/backup.sh" \
      --env "$ENV_FILE" --out "$BACKUP_DIR" --project "$PROJECT" \
      --compose "$OLD_DIR/docker-compose.yml" --app-image "$ACTUAL_APP_IMAGE"; then
    die "预升级备份失败；未修改配置、未启动新镜像"
  fi
  for f in postgres.dump rustfs-data.tar.gz metadata.json; do
    [[ -f "$BACKUP_DIR/$f" ]] || die "备份缺少 ${f}；升级中止"
  done
  BACKUP_RESULT=ok
  # 备份后旧栈必须重新健康，且实际镜像未被替换（备份收尾失败不得继续）。
  for svc in postgres rustfs app frontend; do
    container_healthy_or_running "${PROJECT}-${svc}-1" || die "备份收尾后 ${svc} 未恢复运行；升级中止，先人工恢复旧栈"
  done
  [[ "$(norm_sha "$(docker inspect -f '{{.Image}}' "${PROJECT}-app-1" 2>/dev/null || true)")" == "$(norm_sha "$ACTUAL_APP_ID")" ]] \
    || die "备份收尾后 app 运行镜像 ID 变化；升级中止"
  mkdir -p "$BACKUP_DIR/upgrade-evidence"
  cp -f "$EVIDENCE"/* "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true
  printf 'backup_result=%s\nbackup_dir=%s\n' "$BACKUP_RESULT" "$BACKUP_DIR" >"$BACKUP_DIR/upgrade-evidence/backup.txt"
fi

# ---------- 5) 锁定 env 与镜像 ----------
say "5/9 锁定 env/镜像（切换前二次核对）"
ENV_SHA_NOW="$(sha256_file "$ENV_FILE")"
[[ "$ENV_SHA_NOW" == "$ENV_SHA_START" ]] || die "yaji.env 在升级期间被并发修改；升级中止（未切换）"
images_loaded_check "$NEW_DIR" >/dev/null
images_loaded_check "$OLD_DIR" >/dev/null
ENV_BAK="${ENV_FILE}.bak-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)"
cp -p "$ENV_FILE" "$ENV_BAK"
chmod 600 "$ENV_BAK" 2>/dev/null || true
printf 'env_sha256=%s\nenv_backup=%s\nnew_app_id=%s\n' "$ENV_SHA_NOW" "$ENV_BAK" "$(norm_sha "$(manifest_expected_id "$NEW_DIR" yaji-app)")" >>"$EVIDENCE/lock.txt"

restore_env_old() {
  local tmpf
  tmpf="$(mktemp)"
  awk -v v="$OLD_VERSION" 'BEGIN{done=0} /^YAJI_RELEASE_VERSION=/{print "YAJI_RELEASE_VERSION=" v; done=1; next} {print} END{if(!done) print "YAJI_RELEASE_VERSION=" v}' "$ENV_BAK" >"$tmpf"
  cat "$tmpf" >"$ENV_FILE"; rm -f "$tmpf"
  [[ "$(sha256_file "$ENV_FILE")" == "$(sha256_file "$ENV_BAK")" ]] || warn "恢复的 env 与备份哈希不一致（请人工检查）"
}

# probe_old_migration_head 用旧镜像只读查询实际数据库 head：
# 输出两行 actual_head / old_known_head。旧包不提供 -json 或无法连接时返回非零，
# 调用方必须 fail-closed，不得凭“只增迁移”假设旧镜像可用。
probe_old_migration_head() {
  local out="$EVIDENCE/old-migrate-status.rollback.json"
  if ! YAJI_RELEASE_VERSION="$OLD_VERSION" "${COMPOSE_OLD[@]}" run --rm --no-deps \
      --entrypoint /app/yaji-admin app migrate-status -json >"$out" 2>"$out.err"; then
    return 2
  fi
  python3 - "$out" <<'PY'
import json, sys
raw = open(sys.argv[1], encoding="utf-8", errors="replace").read()
start, end = raw.find("{"), raw.rfind("}")
if start < 0 or end < 0:
    sys.exit(2)
try:
    d = json.loads(raw[start:end+1])
except Exception:
    sys.exit(2)
known = int(d.get("head") or 0)
actual = known
for v in (d.get("unknownApplied") or []):
    try:
        actual = max(actual, int(v))
    except Exception:
        sys.exit(2)
print(actual)
print(known)
PY
}

rollback_and_exit() {
  local reason="$1" rb_ok=0
  warn "升级失败：${reason}"
  local probe actual_head old_head
  if ! probe="$(probe_old_migration_head)"; then
    warn "无法用旧镜像确认数据库迁移 head：不启动旧镜像（fail-closed）。"
    warn "请保留现场，按 docs/upgrade-deploy.md 用预升级备份恢复到匹配旧包的新隔离实例；确认前不得切流。"
    {
      printf 'rollback_reason=%s\nrollback_ok=0\ndb_head=unknown\nold_head=unknown\nrollback_at=%s\nbackup=%s\n' \
        "$reason" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${BACKUP_DIR:-skipped}"
      printf 'note=旧镜像无法读取迁移 head；拒绝自动回退\n'
    } >"$EVIDENCE/rollback.txt"
    if [[ -n "${BACKUP_DIR:-}" && -d "$BACKUP_DIR/upgrade-evidence" ]]; then cp -f "$EVIDENCE/rollback.txt" "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true; fi
    exit 1
  fi
  actual_head="$(printf '%s\n' "$probe" | sed -n '1p')"
  old_head="$(printf '%s\n' "$probe" | sed -n '2p')"
  if [[ ! "$actual_head" =~ ^[0-9]+$ || ! "$old_head" =~ ^[0-9]+$ ]]; then
    warn "迁移 head 探测结果非法（actual=${actual_head:-empty} old=${old_head:-empty}）；不启动旧镜像"
    exit 1
  fi
  if (( actual_head > old_head )); then
    warn "数据库实际 head=${actual_head} 高于旧镜像可读 head=${old_head}：旧镜像与新库不兼容，禁止自动回退。"
    warn "保持现场；按 docs/upgrade-deploy.md 用预升级备份恢复到匹配旧包的新隔离实例后再切流。"
    {
      printf 'rollback_reason=%s\nrollback_ok=0\ndb_head=%s\nold_head=%s\nrollback_at=%s\nbackup=%s\n' \
        "$reason" "$actual_head" "$old_head" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${BACKUP_DIR:-skipped}"
      printf 'note=数据库 head 高于旧包；拒绝启动旧镜像\n'
    } >"$EVIDENCE/rollback.txt"
    if [[ -n "${BACKUP_DIR:-}" && -d "$BACKUP_DIR/upgrade-evidence" ]]; then cp -f "$EVIDENCE/rollback.txt" "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true; fi
    exit 1
  fi
  warn "数据库 head=${actual_head} 可由旧镜像 ${OLD_VERSION}（head=${old_head}）读取；开始自动回退"
  restore_env_old
  export YAJI_RELEASE_VERSION="$OLD_VERSION"
  if "${COMPOSE_OLD[@]}" up -d --pull never --no-build; then
    if wait_healthy 240; then
      if verify_runtime_images "$OLD_DIR"; then
        if [[ -f "$OLD_DIR/verify-install.sh" ]]; then
          if bash "$OLD_DIR/verify-install.sh" --env "$ENV_FILE" --project "$PROJECT"; then rb_ok=1; fi
        elif legacy_smoke; then
          rb_ok=1
        fi
      fi
    fi
  fi
  {
    printf 'rollback_reason=%s\nrollback_ok=%s\ndb_head=%s\nold_head=%s\nrollback_at=%s\nbackup=%s\n' "$reason" "$rb_ok" "$actual_head" "$old_head" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${BACKUP_DIR:-skipped}"
  } >"$EVIDENCE/rollback.txt"
  if [[ -n "${BACKUP_DIR:-}" && -d "$BACKUP_DIR/upgrade-evidence" ]]; then cp -f "$EVIDENCE/rollback.txt" "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true; fi
  if [[ "$rb_ok" -eq 1 ]]; then
    warn "已回退到 ${OLD_VERSION} 并通过健康/镜像绑定/legacy smoke；预升级备份保留在 ${BACKUP_DIR:-skipped}"
    exit 1
  fi
  warn "自动回退后验证失败！请勿继续重试；按 docs/upgrade-deploy.md 用预升级备份恢复到新项目，保留现场。"
  exit 1
}

# ---------- 6) 切换 ----------
say "6/9 切换 env 版本：${OLD_VERSION} → ${NEW_VERSION}"
ENV_TMP="$(mktemp)"
awk -v v="$NEW_VERSION" 'BEGIN{done=0} /^YAJI_RELEASE_VERSION=/{print "YAJI_RELEASE_VERSION=" v; done=1; next} {print} END{if(!done) print "YAJI_RELEASE_VERSION=" v}' "$ENV_FILE" >"$ENV_TMP"
cat "$ENV_TMP" >"$ENV_FILE"; rm -f "$ENV_TMP"
[[ "$(ENV_VALUE YAJI_RELEASE_VERSION)" == "$NEW_VERSION" ]] || rollback_and_exit "env 版本写入后校验失败"
if ! "${COMPOSE_NEW[@]}" config --quiet >/dev/null; then
  rollback_and_exit "新 compose 在切换后渲染失败"
fi
say "启动新版本（不拉取、不构建；yajid 启动时执行只增迁移）"
if ! "${COMPOSE_NEW[@]}" up -d --pull never --no-build; then
  rollback_and_exit "docker compose up 失败"
fi

say "7/9 等待健康并绑定运行镜像"
if ! wait_healthy "$HEALTH_TIMEOUT"; then
  "${COMPOSE_NEW[@]}" logs --tail=160 app postgres rustfs frontend >&2 || true
  rollback_and_exit "容器健康检查超时/失败"
fi
if ! verify_runtime_images "$NEW_DIR"; then
  rollback_and_exit "运行容器 Image ID 与新包清单不一致（同 tag 被替换/镜像混入）"
fi
if ! "${COMPOSE_NEW[@]}" config --format json >"$EVIDENCE/runtime-compose.json" 2>/dev/null; then
  rollback_and_exit "运行期 compose 渲染失败"
fi
python3 - "$EVIDENCE/runtime-compose.json" "$NEW_VERSION" <<'PYRUN'
import json, sys
cfg = json.load(open(sys.argv[1], encoding="utf-8"))
version = sys.argv[2]
app = (cfg.get("services") or {}).get("app") or {}
want = f"yaji-app:{version}"
if app.get("image") != want:
    print(f"运行期 compose app.image={app.get('image')!r} != {want!r}", file=sys.stderr); sys.exit(1)
PYRUN

# ---------- 8) 严格 smoke ----------
if [[ "$SKIP_SMOKE" -eq 1 ]]; then
  warn "已指定 --skip-smoke：跳过 verify-install（不得作为 GA PASS 证据）"
else
  say "8/9 安装后严格 smoke（200+degraded 不得 PASS）"
  if ! bash "$NEW_DIR/verify-install.sh" --env "$ENV_FILE" --project "$PROJECT"; then
    rollback_and_exit "verify-install 严格 smoke 失败"
  fi
fi

# ---------- 9) 成功 ----------
{
  printf 'result=success\nfrom_version=%s\nto_version=%s\nfinished_at=%s\nbackup=%s\nbackup_result=%s\n' \
    "$OLD_VERSION" "$NEW_VERSION" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${BACKUP_DIR:-skipped}" "$BACKUP_RESULT"
} >"$EVIDENCE/summary.txt"
if [[ -n "${BACKUP_DIR:-}" && -d "$BACKUP_DIR/upgrade-evidence" ]]; then cp -f "$EVIDENCE/summary.txt" "$BACKUP_DIR/upgrade-evidence/" 2>/dev/null || true; fi
if [[ -n "${BACKUP_DIR:-}" ]]; then
  echo
  echo "升级完成：${OLD_VERSION} → ${NEW_VERSION}（project=${PROJECT}）"
  echo "  预升级备份：${BACKUP_DIR}（含 upgrade-evidence/）"
else
  echo "升级完成：${OLD_VERSION} → ${NEW_VERSION}（project=${PROJECT}；未生成备份：--skip-backup）"
fi
echo "  回滚镜像：bash ${NEW_DIR}/rollback.sh --env \"${ENV_FILE}\" --from-release-dir \"${OLD_DIR}\" --project ${PROJECT}"
echo "  旧包目录：${OLD_DIR}（回滚前不要删除）"
