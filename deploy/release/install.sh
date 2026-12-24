#!/usr/bin/env bash
# 雅集离线发行包安装（GA）：只加载/使用预载镜像，不构建、不拉取、不安装依赖。
# 不做自动 seed，不创建默认管理员；首次管理员由 admin-init.sh 显式初始化。
#
# 启动前强制校验（任一失败即拒绝启动）：
#   1) SHA256SUMS 覆盖包内全部文件，VERSION 中的 compose_sha256 与文件一致；
#   2) images.manifest.tsv 中每个镜像已 docker load，且 image ID/架构与清单一致；
#   3) 包架构与宿主机 Docker 架构一致（避免 arm64 包在 amd64 上“装上了但跑不起来”）；
#   4) yaji.env 不含 CHANGE_ME、不含已知 dev 弱默认秘密，YAJI_RELEASE_VERSION == 包版本；
#   5) docker compose config 可渲染（含必需变量），再以 --pull never --no-build 启动。
#
# 幂等/失败语义：
#   - 同版本重复执行是幂等的（compose up -d 收敛到期望状态）；
#   - 检测到不同版本在运行会拒绝，要求走 upgrade.sh（备份先行）或 rollback.sh；
#   - 健康检查失败打印 docker compose ps/logs 后退出 1，不删除数据卷、不回滚配置。
#
# 用法：
#   bash install.sh --env yaji.env [--project yaji] [--overlay extra.yml]
#   bash install.sh --env yaji.env --check     # 只做全部预检，不启动
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
OVERLAY=""
CHECK_ONLY=0
ALLOW_ARCH_MISMATCH=0
ALLOW_PRELOADED=0
HEALTH_TIMEOUT="${YAJI_INSTALL_HEALTH_TIMEOUT:-300}"

usage() {
  cat <<'EOF'
雅集离线发行包安装
用法：bash install.sh [选项]
  --env <file>        配置文件（默认 <包目录>/yaji.env，权限应 600）
  --project <name>    compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --overlay <file>    额外 compose override（可选）
  --check             只做校验并打印摘要，不启动容器
  --allow-arch-mismatch  允许包架构与宿主机不一致（仅排障，生产禁止）
  --allow-preloaded-images  允许 layout-only 验证包在镜像已预载时安装（正式分发禁止）
  -h, --help          显示帮助
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
warn() { printf '警告：%s\n' "$*" >&2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --check) CHECK_ONLY=1; shift ;;
    --allow-arch-mismatch) ALLOW_ARCH_MISMATCH=1; shift ;;
    --allow-preloaded-images) ALLOW_PRELOADED=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

# ---------- 基础工具/文件 ----------
command -v docker >/dev/null 2>&1 || die "缺少 docker"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
command -v python3 >/dev/null 2>&1 || die "缺少 python3：install.sh 需要结构化校验 compose 渲染/overlay（拒绝用 grep 猜配置）"
[[ -f "$DIR/docker-compose.yml" ]] || die "发行包不完整：缺少 docker-compose.yml"
[[ -f "$DIR/VERSION" ]] || die "发行包不完整：缺少 VERSION"
[[ -f "$DIR/SHA256SUMS" ]] || die "发行包不完整：缺少 SHA256SUMS"
[[ -f "$DIR/images.manifest.tsv" ]] || die "发行包不完整：缺少 images.manifest.tsv"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}（从 yaji.env.example 复制并填写）"

VERSION_VALUE() { sed -n "s/^$1=//p" "$DIR/VERSION" | tail -1; }
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }

PKG_VERSION="$(VERSION_VALUE version)"
PKG_ARCH_RAW="$(VERSION_VALUE arch)"
PKG_COMPOSE_SHA="$(VERSION_VALUE compose_sha256)"
[[ -n "$PKG_VERSION" ]] || die "VERSION 缺少 version="
[[ "$PKG_ARCH_RAW" == linux/* ]] || die "VERSION 中 arch 必须是 linux/<arch>（当前 '${PKG_ARCH_RAW}'）"
PKG_ARCH="${PKG_ARCH_RAW#linux/}"
PKG_BUILD_MODE="$(VERSION_VALUE build_mode)"
if [[ "$PKG_BUILD_MODE" == "layout-only" ]]; then
  if [[ -f "$DIR/images.tar.gz" ]]; then
    die "VERSION 标记 layout-only 但包含 images.tar.gz；包元数据不一致"
  fi
  if [[ "$ALLOW_PRELOADED" -ne 1 ]]; then
    die "该包为 layout-only 验证包（不含 images.tar.gz），禁止用于正式安装；如确认镜像已在目标机预载，加 --allow-preloaded-images（仅演练）"
  fi
  warn "layout-only 验证包：不包含预载镜像，依赖目标机已有镜像；不得作为正式分发包"
elif [[ ! -f "$DIR/images.tar.gz" ]]; then
  die "发行包不完整：缺少 images.tar.gz（正式包必须包含预载镜像）"
fi

# 损坏/不完整介质：必需文件缺失或 SHA256SUMS 未覆盖即拒绝（layout-only 会单独提示）。
REQUIRED_FILES=(docker-compose.yml yaji.env.example install.sh admin-init.sh verify-install.sh upgrade.sh rollback.sh backup.sh restore.sh README.md VERSION SHA256SUMS images.manifest.tsv ca/empty-ca.pem)
for f in "${REQUIRED_FILES[@]}"; do
  [[ -f "$DIR/$f" ]] || die "发行包不完整/损坏：缺少 $f"
done
for f in "${REQUIRED_FILES[@]}"; do
  [[ "$f" == "SHA256SUMS" ]] && continue
  awk -v f="./$f" '$2==f{found=1} END{exit !found}' "$DIR/SHA256SUMS" \
    || die "SHA256SUMS 未覆盖 ${f}；介质可能被裁剪/损坏"
done

# ---------- 配置文件与项目名 ----------
if grep -qE '^[[:space:]]*[A-Za-z_][A-Za-z0-9_]*=.*CHANGE_ME' "$ENV_FILE"; then
  grep -n 'CHANGE_ME' "$ENV_FILE" | cut -d= -f1 | sed 's/^/  /' >&2
  die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}（上面是行号:键名，值未打印）"
fi

ENV_VERSION="$(ENV_VALUE YAJI_RELEASE_VERSION)"
[[ -n "$ENV_VERSION" ]] || die "yaji.env 缺少 YAJI_RELEASE_VERSION；本包版本为 ${PKG_VERSION}"
[[ "$ENV_VERSION" == "$PKG_VERSION" ]] || die "YAJI_RELEASE_VERSION=${ENV_VERSION} 与包版本 ${PKG_VERSION} 不一致；请先确认使用正确的发行包/配置"
if [[ -n "${YAJI_RELEASE_VERSION:-}" && "${YAJI_RELEASE_VERSION}" != "$PKG_VERSION" ]]; then
  die "shell 环境中的 YAJI_RELEASE_VERSION=${YAJI_RELEASE_VERSION} 会覆盖配置文件，且与包版本 ${PKG_VERSION} 不一致"
fi

if [[ -z "$PROJECT" ]]; then
  PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"
fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'（只允许字母/数字/._-）"

PERM="$(stat -c '%a' "$ENV_FILE" 2>/dev/null || stat -f '%Lp' "$ENV_FILE" 2>/dev/null || echo '')"
if [[ -n "$PERM" && "$PERM" != "600" && "$PERM" != "400" ]]; then
  warn "配置文件权限为 ${PERM}，建议 chmod 600 ${ENV_FILE}（文件含秘密）"
fi

# 已知 dev 弱默认值/占位秘密一律拒绝（发行包模板只有 CHANGE_ME，不应出现这些值）。
reject_weak() {
  local key="$1" val="$2" minlen="${3:-1}"
  case "$val" in
    CHANGE_ME*|change-me*|changeme*|yaji-dev-only|yajiadmin|yaji-dev-secret-change-me|minioadmin|admin|password|123456*)
      die "${key} 仍是弱默认/占位值；请使用受控强秘密" ;;
  esac
  if (( ${#val} < minlen )); then
    die "${key} 长度不足 ${minlen} 字符（当前 ${#val}）"
  fi
}
reject_weak YAJI_DB_PASSWORD "$(ENV_VALUE YAJI_DB_PASSWORD)" 12
reject_weak YAJI_S3_ACCESS_KEY "$(ENV_VALUE YAJI_S3_ACCESS_KEY)" 3
reject_weak YAJI_S3_SECRET_KEY "$(ENV_VALUE YAJI_S3_SECRET_KEY)" 12
reject_weak YAJI_SESSION_SECRET "$(ENV_VALUE YAJI_SESSION_SECRET)" 32
[[ -n "$(ENV_VALUE YAJI_PUBLIC_ORIGIN)" ]] || die "yaji.env 缺少 YAJI_PUBLIC_ORIGIN"
[[ -n "$(ENV_VALUE YAJI_PREVIEW_BASE_URL)" ]] || die "yaji.env 缺少 YAJI_PREVIEW_BASE_URL"

# ---------- 包完整性（SHA256SUMS + compose 摘要） ----------
echo "校验发行包文件摘要…"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$DIR" && sha256sum -c SHA256SUMS >/dev/null) || die "SHA256SUMS 校验失败；发行包可能损坏或被替换"
elif command -v shasum >/dev/null 2>&1; then
  (cd "$DIR" && shasum -a 256 -c SHA256SUMS >/dev/null) || die "SHA256SUMS 校验失败；发行包可能损坏或被替换"
else
  die "缺少 sha256sum/shasum，无法校验发行包；拒绝继续"
fi
if [[ -n "$PKG_COMPOSE_SHA" ]]; then
  if command -v sha256sum >/dev/null 2>&1; then
    COMPOSE_SHA="$(sha256sum "$DIR/docker-compose.yml" | awk '{print $1}')"
  else
    COMPOSE_SHA="$(shasum -a 256 "$DIR/docker-compose.yml" | awk '{print $1}')"
  fi
  [[ "$COMPOSE_SHA" == "$PKG_COMPOSE_SHA" ]] || die "docker-compose.yml 与 VERSION 记录的 compose_sha256 不一致"
fi

# ---------- 架构 ----------
HOST_ARCH_RAW="$(docker info --format '{{.Architecture}}' 2>/dev/null || true)"
case "$HOST_ARCH_RAW" in
  aarch64|arm64) HOST_ARCH=arm64 ;;
  x86_64|amd64) HOST_ARCH=amd64 ;;
  *) HOST_ARCH="$HOST_ARCH_RAW" ;;
esac
if [[ "$HOST_ARCH" != "$PKG_ARCH" ]]; then
  if [[ "$ALLOW_ARCH_MISMATCH" -eq 1 ]]; then
    warn "包架构 linux/${PKG_ARCH} 与宿主机架构 ${HOST_ARCH} 不一致（--allow-arch-mismatch 仅排障）"
  else
    die "包架构 linux/${PKG_ARCH} 与宿主机 Docker 架构 ${HOST_ARCH} 不一致；请使用对应架构的发行包"
  fi
fi

# ---------- 预载镜像清单核对（格式/image ID/架构/角色唯一） ----------
echo "检查预载镜像清单（不联网、不构建）…"
TMP_DIR="$(mktemp -d)"
cleanup_tmp() { rm -rf "$TMP_DIR"; }
trap cleanup_tmp EXIT
MANIFEST_FMT="$(awk -F'\t' 'NR==1{if ($0 ~ /^# image\timage_id\t/) print 5; else print 4; exit}' "$DIR/images.manifest.tsv")"
[[ "$MANIFEST_FMT" == "5" ]] || die "images.manifest.tsv 不是当前 5 列格式（安装包必须由当前 release-build.sh 生成）；拒绝旧格式安装"
manifest_expected_id() { awk -F'\t' -v role="$1" '/^#/ {next} $5==role {print $2; exit}' "$DIR/images.manifest.tsv"; }
manifest_image_ref() { awk -F'\t' -v role="$1" '/^#/ {next} $5==role {print $1; exit}' "$DIR/images.manifest.tsv"; }
missing=0
image_count=0
seen_roles=" "
while IFS=$'\t' read -r image image_id repo_digest arch role; do
  [[ -z "$image" || "$image" == \#* ]] && continue
  [[ -n "$image_id" && -n "$arch" && -n "$role" ]] || die "images.manifest.tsv 行字段不足：${image}"
  [[ "$image_id" == sha256:* ]] || die "images.manifest.tsv 缺少 sha256 image ID：${image}（拒绝无法绑定实际镜像的清单）"
  case "$role" in
    yaji-app|yaji-frontend|runtime-db|runtime-object-store) : ;;
    *) die "images.manifest.tsv 未知角色：${role}" ;;
  esac
  case "$seen_roles" in *" $role "*) die "images.manifest.tsv 角色重复：${role}" ;; esac
  seen_roles="${seen_roles}${role} "
  image_count=$((image_count + 1))
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    printf '  缺少镜像：%s（先 docker load -i images.tar.gz）\n' "$image" >&2
    missing=1
    continue
  fi
  actual_id="$(docker image inspect "$image" --format '{{.Id}}')"
  if [[ "$(norm_sha "$actual_id")" != "$(norm_sha "$image_id")" ]]; then
    die "镜像 ${image} 与清单不一致（同 tag 不同 image ID：清单 $(norm_sha "$image_id")，实际 $(norm_sha "$actual_id")）；拒绝启动，请重新 docker load 或更换介质"
  fi
  actual_arch="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
  [[ "$actual_arch" == "$arch" ]] || die "镜像 ${image} 架构 ${actual_arch} 与清单 ${arch} 不一致"
done <"$DIR/images.manifest.tsv"
[[ "$missing" -eq 0 ]] || die "预载镜像不完整：先 docker load -i images.tar.gz 后重试"
[[ "$image_count" -eq 4 ]] || die "images.manifest.tsv 必须且只能包含 4 个运行时镜像（当前 ${image_count}）"

# ---------- compose 渲染校验 ----------
COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$DIR/docker-compose.yml")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || die "overlay 不存在：$OVERLAY"
  COMPOSE+=(-f "$OVERLAY")
fi
echo "校验渲染后的 compose（基础 compose + 可选 overlay；project=${PROJECT}）…"
if ! "${COMPOSE[@]}" config --quiet >/dev/null; then
  die "docker compose config 校验失败；请检查 ${ENV_FILE} 与 compose 文件"
fi
if ! "${COMPOSE[@]}" config --format json >"$TMP_DIR/rendered.json" 2>"$TMP_DIR/config.err"; then
  cat "$TMP_DIR/config.err" >&2 || true
  die "docker compose config 渲染失败；请检查 ${ENV_FILE} 与 compose 文件"
fi
EXPECTED_APP_IMAGE="yaji-app:${PKG_VERSION}"
EXPECTED_FRONTEND_IMAGE="yaji-frontend:${PKG_VERSION}"
EXPECTED_POSTGRES_IMAGE="$(manifest_image_ref runtime-db)"
EXPECTED_RUSTFS_IMAGE="$(manifest_image_ref runtime-object-store)"
if ! EXPECTED_APP_IMAGE="$EXPECTED_APP_IMAGE" EXPECTED_FRONTEND_IMAGE="$EXPECTED_FRONTEND_IMAGE" \
     EXPECTED_POSTGRES_IMAGE="$EXPECTED_POSTGRES_IMAGE" EXPECTED_RUSTFS_IMAGE="$EXPECTED_RUSTFS_IMAGE" \
     python3 - "$TMP_DIR/rendered.json" "$PROJECT" <<'PYCFG'
import json, os, sys
path, project = sys.argv[1], sys.argv[2]
cfg = json.load(open(path, encoding="utf-8"))
services = cfg.get("services") or {}
allowed = {"postgres", "rustfs", "app", "frontend", "admin-init"}
expected = {
    "postgres": os.environ["EXPECTED_POSTGRES_IMAGE"],
    "rustfs": os.environ["EXPECTED_RUSTFS_IMAGE"],
    "app": os.environ["EXPECTED_APP_IMAGE"],
    "frontend": os.environ["EXPECTED_FRONTEND_IMAGE"],
}
errors = []
auth = (services.get("app") or {}).get("environment") or {}
central = auth.get("YAJI_OIAM_ENABLED") == "true" or (not auth.get("YAJI_OIAM_ENABLED") and auth.get("YAJI_OIAM_ISSUER"))
if not (central or auth.get("YAJI_LOCAL_LOGIN") == "true" or auth.get("YAJI_PROVIDERS_FILE")):
    errors.append("请明确启用至少一个登录来源")
if central and not (auth.get("YAJI_OIAM_ISSUER") and auth.get("YAJI_OIAM_INTERNAL_ORIGIN")):
    errors.append("oiam 配置不完整")
for name, svc in services.items():
    if name not in allowed:
        errors.append(f"overlay/配置新增未知服务：{name}")
        continue
    if "build" in svc:
        errors.append(f"{name} 含 build：发行部署禁止构建")
    want = expected.get(name)
    got = svc.get("image")
    if want and got != want:
        errors.append(f"{name} image={got!r} 与清单期望 {want!r} 不一致（overlay 不得替换镜像）")
for name in ("postgres", "rustfs"):
    svc = services.get(name) or {}
    vols = svc.get("volumes") or []
    if len(vols) != 1 or not isinstance(vols[0], dict):
        errors.append(f"{name} 必须恰好挂载一个项目本地命名卷（实际 {vols!r}）")
        continue
    v = vols[0]
    if v.get("type") != "volume":
        errors.append(f"{name} 只允许命名卷，拒绝 bind/tmpfs（实际 {v.get('type')!r}）")
        continue
    src = v.get("source")
    decl = (cfg.get("volumes") or {}).get(src) or {}
    if decl.get("external"):
        errors.append(f"{name} 卷 {src} 是 external（可能复用旧实例数据卷）")
    expected_volume = f"{project}_yaji-{'postgres' if name == 'postgres' else 'rustfs'}"
    if decl.get("name") and decl.get("name") != expected_volume:
        errors.append(f"{name} 卷 {src} 实际名 {decl.get('name')!r} != {expected_volume}（拒绝自定义卷名/复用旧卷）")
    if decl.get("driver_opts"):
        errors.append(f"{name} 卷 {src} 含 driver_opts（拒绝自定义挂载）")
for v in (services.get("app") or {}).get("volumes") or []:
    if isinstance(v, dict) and v.get("type") == "bind":
        tgt = str(v.get("target") or "")
        if (not tgt.startswith("/etc/yaji/") and tgt != "/run/yaji-identity") or v.get("read_only") is not True:
            errors.append(f"app 存在未经许可的 CA 或身份目录挂载：{v!r}")
for name, svc in services.items():
    for p in svc.get("ports") or []:
        if isinstance(p, dict):
            host_ip = p.get("host_ip")
            if host_ip not in ("127.0.0.1", "::1"):
                errors.append(f"{name} 端口 {p.get('published')} host_ip={host_ip!r} 不是 loopback")
if errors:
    print("CONFIG_REJECT: " + "; ".join(errors), file=sys.stderr)
    sys.exit(1)
print("CONFIG_OK")
PYCFG
then
  die "渲染后的 compose 未通过防篡改/overlay 校验（拒绝替换镜像、复用旧卷、非回环端口、额外服务）"
fi

# ---------- 已运行版本/镜像检测（升级必须走 upgrade.sh；同 tag 不同 ID 拒绝） ----------
existing_id="$(docker inspect -f '{{.Image}}' "${PROJECT}-app-1" 2>/dev/null || true)"
if [[ -n "$existing_id" ]]; then
  expected_id="$(manifest_expected_id yaji-app)"
  if [[ "$(norm_sha "$existing_id")" != "$(norm_sha "$expected_id")" ]]; then
    die "项目 ${PROJECT} 运行中的 app 镜像 ID($(norm_sha "$existing_id")) 与本包清单($(norm_sha "$expected_id")) 不一致（同 tag 不同镜像或版本不同）；升级请用 upgrade.sh（会先备份），回滚请用 rollback.sh"
  fi
fi

if [[ "$CHECK_ONLY" -eq 1 ]]; then
  echo "预检通过："
  echo "  发行版本：${PKG_VERSION}（linux/${PKG_ARCH}）"
  echo "  compose 项目：${PROJECT}"
  echo "  预载镜像：${image_count} 个（ID/架构均与清单一致）"
  echo "  配置文件：${ENV_FILE}"
  echo "  未启动任何容器（--check）"
  exit 0
fi

# ---------- 启动 ----------
echo "启动雅集（project=${PROJECT}，不拉取、不构建）…"
if ! "${COMPOSE[@]}" up -d --pull never --no-build; then
  printf '启动命令失败；查看：docker compose --env-file %s -p %s -f %s/docker-compose.yml logs\n' "$ENV_FILE" "$PROJECT" "$DIR" >&2
  "${COMPOSE[@]}" ps >&2 || true
  exit 1
fi

wait_healthy() {
  local service="$1" timeout="$2" name="${PROJECT}-$1-1" deadline state
  deadline=$((SECONDS + timeout))
  while (( SECONDS < deadline )); do
    state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$name" 2>/dev/null || echo missing)"
    case "$state" in
      healthy) return 0 ;;
      exited|dead|missing) return 1 ;;
    esac
    sleep 2
  done
  return 1
}
fail_health() {
  printf '启动后健康检查失败：%s\n' "$*" >&2
  "${COMPOSE[@]}" ps >&2 || true
  "${COMPOSE[@]}" logs --tail=120 postgres rustfs app frontend >&2 || true
  exit 1
}
for svc in postgres rustfs app frontend; do
  echo "等待 ${svc} 健康…"
  # shellcheck disable=SC2086
  wait_healthy "$svc" "$HEALTH_TIMEOUT" || fail_health "${svc} 在 ${HEALTH_TIMEOUT}s 内未健康"
done

WEB_PORT="$(ENV_VALUE YAJI_WEB_PORT)"; WEB_PORT="${WEB_PORT:-18080}"
if command -v curl >/dev/null 2>&1; then
  curl -fsS -o /dev/null --max-time 5 "http://127.0.0.1:${WEB_PORT}/healthz" \
    || fail_health "经 frontend 访问 http://127.0.0.1:${WEB_PORT}/healthz 失败"
fi

# 启动后绑定校验：实际运行容器 Image ID 必须与包内清单一致（防止渲染后同 tag 被替换）。
verify_runtime_images() {
  local role svc cid expected actual
  for pair in "yaji-app:app" "yaji-frontend:frontend" "runtime-db:postgres" "runtime-object-store:rustfs"; do
    role="${pair%%:*}"; svc="${pair##*:}"
    cid="${PROJECT}-${svc}-1"
    expected="$(manifest_expected_id "$role")"
    [[ -n "$expected" ]] || { printf 'FAIL 清单缺少角色 %s，无法校验运行镜像\n' "$role" >&2; return 1; }
    actual="$(docker inspect -f '{{.Image}}' "$cid" 2>/dev/null || true)"
    if [[ -z "$actual" || "$(norm_sha "$actual")" != "$(norm_sha "$expected")" ]]; then
      printf 'FAIL 运行容器 %s 的 Image ID(%s) 与包内清单(%s) 不一致\n' "$cid" "$(norm_sha "${actual:-missing}")" "$(norm_sha "$expected")" >&2
      return 1
    fi
    printf 'PASS 运行镜像绑定 %s image_id=%s\n' "$cid" "$(norm_sha "$expected")"
  done
  return 0
}
if ! verify_runtime_images; then
  fail_health "运行容器 Image ID 与发行包清单不一致（可能同 tag 被替换）；拒绝把该栈当作安装成功"
fi
printf 'RESULT runtime_image_binding=PASS\n'

echo "雅集已启动：版本 ${PKG_VERSION}，project=${PROJECT}"
echo "  Web 入口（经反向代理/TLS 暴露）：请按 YAJI_PUBLIC_ORIGIN 访问"
echo "  本机直连：http://127.0.0.1:${WEB_PORT}"
echo "  安装后校验：bash ${DIR}/verify-install.sh --env \"${ENV_FILE}\" --project ${PROJECT}"
echo "  本地管理员请使用 admin-init.sh --local 用户名，从标准输入提供密码"
echo "  平台管理员：bash admin-init.sh --env \"${ENV_FILE}\" --issuer https://oiam.example --subject UUID"
echo "  未自动写入开发样例，也不会自动创建账号；平台登录后自动创建普通成员。"
echo "  升级前必须先备份：bash backup.sh --env \"${ENV_FILE}\" --out <备份目录>"
