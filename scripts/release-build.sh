#!/usr/bin/env bash
# 生成可校验、可离线部署的雅集发行包（GA）。
#
# 构建端允许联网（拉取固定基础镜像/依赖）；产物在目标端只需 docker load。
# 版本默认取 git 短 SHA；同一版本重复构建会覆盖同目录。
#
# P4 硬化：
#   - 构建/运行基础镜像固定 tag+digest（可用 YAJI_*_IMAGE 覆盖）；PostgreSQL/RustFS 也固定 digest；
#   - 所有镜像记录 image ID（docker save/load 后不变）、RepoDigest（如有）、linux/<arch>；
#   - 打包前校验 4 个运行时镜像 Os/Arch 与目标架构一致；
#   - VERSION 记录 git commit、是否 dirty、构建模式、compose_sha256、built_at；
#   - 包内文件白名单 + 私钥/令牌扫描；出现 .env、私钥、token、测试 CA 即拒绝发布；
#   - SHA256SUMS 覆盖除自身外全部文件（按字典序，可重复校验）；支持 --verify-package 独立复核；
#   - 可选 SOURCE_DATE_EPOCH：固定 gzip 时间戳（-n）与 built_at，减少构建产物差异。
#   - --layout-only：仅生成脚本/compose/清单/校验和（不含 images.tar.gz），用于离线包布局/校验/安装
#     演练；安装端必须已有预载镜像且显式 --allow-preloaded-images。正式分发必须去掉该参数。
#
# 用法：
#   bash scripts/release-build.sh [--version VERSION] [--arch arm64|amd64]
#   bash scripts/release-build.sh --version V --skip-build        # 复用已存在的镜像 tag
#   bash scripts/release-build.sh --version V --skip-build --layout-only
#   bash scripts/release-build.sh --verify-package dist/yaji-release-<version>-<arch>
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${YAJI_RELEASE_VERSION:-0.1.0-$(git rev-parse --short HEAD 2>/dev/null || echo nogit)}"
ARCH="$(uname -m)"
SKIP_BUILD=0
LAYOUT_ONLY=0
VERIFY_PKG=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --arch) ARCH="$2"; shift 2 ;;
    --skip-build) SKIP_BUILD=1; shift ;;
    --layout-only) LAYOUT_ONLY=1; shift ;;
    --verify-package) VERIFY_PKG="$2"; shift 2 ;;
    -h|--help) sed -n '1,30p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
case "$VERSION" in
  ''|*[!A-Za-z0-9._-]*) echo "版本号非法（只允许字母/数字/._-）：'${VERSION}'" >&2; exit 2 ;;
esac
case "$ARCH" in
  arm64|aarch64) ARCH=arm64; PLATFORM=linux/arm64 ;;
  x86_64|amd64) ARCH=amd64; PLATFORM=linux/amd64 ;;
  *) echo "不支持的架构：$ARCH" >&2; exit 1 ;;
esac
# SBOM/清单生成依赖 python3（目标端安装脚本同样依赖 python3 解析健康/配置）。
[[ -n "$VERIFY_PKG" ]] || command -v python3 >/dev/null 2>&1 || { echo "缺少 python3：发行包需要生成 images.sbom.json" >&2; exit 1; }
# 本机 Docker 实际可运行架构（用于 --skip-build 的预检）。
DOCKER_ARCH="$(docker info --format '{{.Architecture}}' 2>/dev/null || true)"
case "$DOCKER_ARCH" in
  aarch64|arm64) DOCKER_ARCH=arm64 ;;
  x86_64|amd64) DOCKER_ARCH=amd64 ;;
esac

# 固定构建/运行基础镜像（2026-11-30 实测 digest；多架构 manifest digest）。
GO_IMAGE="${YAJI_GO_IMAGE:-golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280}"
RUNTIME_IMAGE="${YAJI_RUNTIME_IMAGE:-alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f}"
NODE_IMAGE="${YAJI_NODE_IMAGE:-node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5}"
NGINX_IMAGE="${YAJI_NGINX_IMAGE:-nginx:alpine@sha256:785835ea65db4bba6f021acc0f3be91b0fef76a53fe41f8588c6698d2aed0606}"
POSTGRES_IMAGE="${YAJI_POSTGRES_IMAGE:-postgres:16-alpine@sha256:f4610795587492cd4fb887c2dc3de301b813278bb6f616992061141b5f15ac36}"
RUSTFS_IMAGE="${YAJI_RUSTFS_IMAGE:-rustfs/rustfs:1.0.7@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c}"

DIST="dist"
STAGE="$DIST/yaji-release-$VERSION-$ARCH"
PKG="$STAGE"

norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }
image_field() { docker image inspect "$1" --format "$2"; }
image_os_arch() { image_field "$1" '{{.Os}}/{{.Architecture}}'; }
image_id() { image_field "$1" '{{.Id}}'; }
image_repo_digest() {
  local d
  d="$(image_field "$1" '{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}' 2>/dev/null || true)"
  printf '%s' "${d:--}"
}
sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  else shasum -a 256 "$1" | awk '{print $1}'; fi
}
sha256_check() {
  if command -v sha256sum >/dev/null 2>&1; then (cd "$1" && sha256sum -c SHA256SUMS >/dev/null)
  else (cd "$1" && shasum -a 256 -c SHA256SUMS >/dev/null); fi
}
have_gnu_tar() { tar --version 2>/dev/null | grep -q 'GNU tar'; }

# ---------- 独立校验一个已生成/解包的发行包目录 ----------
verify_package() {
  local dir="$1" key value pkg_version pkg_arch pkg_compose_sha
  dir="$(cd "$dir" && pwd)"
  for f in VERSION SHA256SUMS images.manifest.tsv images.manifest.md images.sbom.json docker-compose.yml yaji.env.example direct.example.json enterprise.example.json cloud-pairing.example.json writers.example.json m5.example.json install.sh admin-init.sh verify-install.sh upgrade.sh rollback.sh backup.sh restore.sh restore-cutover.sh README.md ca/empty-ca.pem; do
    [[ -f "$dir/$f" ]] || { echo "FAIL 发行包缺少 $f" >&2; return 1; }
  done
  pkg_version="$(sed -n 's/^version=//p' "$dir/VERSION" | tail -1)"
  pkg_arch="$(sed -n 's/^arch=//p' "$dir/VERSION" | tail -1)"
  pkg_compose_sha="$(sed -n 's/^compose_sha256=//p' "$dir/VERSION" | tail -1)"
  [[ -n "$pkg_version" ]] || { echo "FAIL VERSION 缺少 version=" >&2; return 1; }
  [[ "$pkg_arch" == linux/* ]] || { echo "FAIL VERSION arch 必须是 linux/<arch>" >&2; return 1; }

  echo "校验 SHA256SUMS…"
  sha256_check "$dir" || { echo "FAIL SHA256SUMS 校验失败" >&2; return 1; }
  [[ -z "$pkg_compose_sha" || "$(sha256_file "$dir/docker-compose.yml")" == "$pkg_compose_sha" ]] \
    || { echo "FAIL docker-compose.yml 与 VERSION.compose_sha256 不一致" >&2; return 1; }

  echo "校验白名单（拒绝未预期文件/私钥/令牌）…"
  local allowed actual f pkg_build_mode
  pkg_build_mode="$(sed -n 's/^build_mode=//p' "$dir/VERSION" | tail -1)"
  allowed="README.md VERSION SHA256SUMS images.manifest.tsv images.manifest.md images.sbom.json docker-compose.yml yaji.env.example direct.example.json enterprise.example.json cloud-pairing.example.json writers.example.json m5.example.json install.sh admin-init.sh verify-install.sh upgrade.sh rollback.sh backup.sh restore.sh restore-cutover.sh verify-restore.sh ca/empty-ca.pem"
  if [[ -f "$dir/images.tar.gz" ]]; then allowed="$allowed images.tar.gz"; fi
  if [[ "$pkg_build_mode" == "layout-only" ]]; then
    [[ ! -f "$dir/images.tar.gz" ]] || { echo "FAIL layout-only 包不得包含 images.tar.gz" >&2; return 1; }
  else
    [[ -f "$dir/images.tar.gz" ]] || { echo "FAIL 正式包缺少 images.tar.gz（build_mode=${pkg_build_mode}）" >&2; return 1; }
  fi
  actual="$(cd "$dir" && find . -type f ! -name SHA256SUMS | sed 's|^\./||' | LC_ALL=C sort)"
  while IFS= read -r f; do
    [[ -z "$f" ]] && continue
    case " $allowed " in *" $f "*) : ;; *) echo "FAIL 发行包包含未预期文件：$f" >&2; return 1 ;; esac
  done <<<"$actual"
  [[ -z "$(find "$dir" -type l -print -quit)" ]] || { echo "FAIL 发行包包含符号链接" >&2; return 1; }
  if find "$dir" \( -name 'yaji.env' -o -name '*.key' -o -name 'id_rsa*' -o -name '*.p12' -o -name '*.jks' \) | grep -q .; then
    echo "FAIL 发行包包含 secret/私钥类文件" >&2; return 1
  fi
  if grep -rIn --exclude='images.tar.gz' \
      -e 'BEGIN [A-Z ]*PRIVATE KEY' -e 'AKIA[0-9A-Z]\{16\}' -e 'ghp_[A-Za-z0-9]\{20,\}' \
      -e 'github_pat_[A-Za-z0-9_]\{20,\}' -e 'xox[baprs]-' \
      "$dir" >/dev/null 2>&1; then
    echo "FAIL 发行包文本中出现私钥/访问令牌特征" >&2; return 1
  fi

  echo "校验镜像清单…"
  local count=0 image image_id_v repo_digest arch role
  head -n 1 "$dir/images.manifest.tsv" | grep -q '^# image' || { echo "FAIL 镜像清单格式过旧" >&2; return 1; }
  while IFS=$'\t' read -r image image_id_v repo_digest arch role; do
    [[ -z "$image" || "$image" == \#* ]] && continue
    [[ "$image_id_v" == sha256:* ]] || { echo "FAIL 镜像清单 ${image} 缺少 sha256 image ID" >&2; return 1; }
    [[ "$arch" == "linux/${pkg_arch#linux/}" ]] || { echo "FAIL 镜像 ${image} 架构 ${arch} 与包架构 ${pkg_arch} 不一致" >&2; return 1; }
    count=$((count + 1))
  done <"$dir/images.manifest.tsv"
  [[ "$count" -ge 4 ]] || { echo "FAIL 镜像清单少于 4 个运行时镜像" >&2; return 1; }

  echo "校验 compose 渲染…"
  local tmp_env
  tmp_env="$(mktemp)"
  write_dummy_env "$tmp_env" "$pkg_version"
  if ! docker compose --env-file "$tmp_env" -p yaji-release-verify -f "$dir/docker-compose.yml" config --quiet >/dev/null 2>"$tmp_env.err"; then
    cat "$tmp_env.err" >&2 || true
    rm -f "$tmp_env" "$tmp_env.err"
    echo "FAIL compose 配置无法渲染" >&2; return 1
  fi
  rm -f "$tmp_env" "$tmp_env.err"
  echo "PASS 发行包校验通过：version=${pkg_version} arch=${pkg_arch} images=${count}"
  return 0
}

# 生成仅用于 compose 渲染校验的临时 env（不是真实秘密，文件权限 600，用完删除）。
write_dummy_env() {
  local f="$1" v="$2"
  (
  umask 077
  cat >"$f" <<EOF
YAJI_DB_PASSWORD=verify-only-db-password
YAJI_S3_ACCESS_KEY=verify-only-access
YAJI_S3_SECRET_KEY=verify-only-secret-key
YAJI_SESSION_SECRET=verify-only-session-secret-at-least-32-bytes
YAJI_PUBLIC_ORIGIN=https://verify.invalid
YAJI_PREVIEW_BASE_URL=https://preview.verify.invalid
YAJI_RELEASE_VERSION=${v}
YAJI_COMPOSE_PROJECT=yaji-release-verify
EOF
  )
}

if [[ -n "$VERIFY_PKG" ]]; then
  verify_package "$VERIFY_PKG"
  exit $?
fi

# ---------- 构建/复用镜像 ----------
GIT_COMMIT="$(git rev-parse HEAD 2>/dev/null || echo nogit)"
if git rev-parse --is-inside-work-tree >/dev/null 2>&1 && [[ -n "$(git status --porcelain 2>/dev/null | head -1)" ]]; then
  GIT_DIRTY=1
else
  GIT_DIRTY=0
fi
if [[ -n "${SOURCE_DATE_EPOCH:-}" ]]; then
  if date -u -r "$SOURCE_DATE_EPOCH" +%Y-%m-%dT%H:%M:%SZ >/dev/null 2>&1; then
    BUILT_AT="$(date -u -r "$SOURCE_DATE_EPOCH" +%Y-%m-%dT%H:%M:%SZ)"
  else
    BUILT_AT="$(date -u -d "@$SOURCE_DATE_EPOCH" +%Y-%m-%dT%H:%M:%SZ)"
  fi
else
  BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
fi
if [[ "$LAYOUT_ONLY" -eq 1 ]]; then BUILD_MODE=layout-only; elif [[ "$SKIP_BUILD" -eq 1 ]]; then BUILD_MODE=reuse; else BUILD_MODE=build; fi
IMAGE_LABELS=(--label "org.opencontainers.image.version=$VERSION" --label "org.opencontainers.image.revision=$GIT_COMMIT" --label "org.opencontainers.image.created=$BUILT_AT" --label "org.opencontainers.image.title=yaji" --label "yaji.build.mode=$BUILD_MODE")

if [[ "$SKIP_BUILD" -eq 1 ]]; then
  echo "== 复用已存在镜像（--skip-build）：yaji-app:${VERSION} / yaji-frontend:${VERSION} =="
  for img in "yaji-app:${VERSION}" "yaji-frontend:${VERSION}"; do
    docker image inspect "$img" >/dev/null 2>&1 || {
      echo "缺少镜像 ${img}；--skip-build 需先 docker tag 对应镜像。" >&2; exit 1; }
  done
else
  echo "== 构建后端镜像 yaji-app:${VERSION}（${PLATFORM}） =="
  docker build --platform "$PLATFORM" \
    --build-arg GO_IMAGE="$GO_IMAGE" \
    --build-arg RUNTIME_IMAGE="$RUNTIME_IMAGE" \
    "${IMAGE_LABELS[@]}" \
    -t "yaji-app:$VERSION" backend
  echo "== 构建前端镜像 yaji-frontend:${VERSION}（${PLATFORM}） =="
  docker build --platform "$PLATFORM" \
    --build-arg NODE_IMAGE="$NODE_IMAGE" \
    --build-arg NGINX_IMAGE="$NGINX_IMAGE" \
    "${IMAGE_LABELS[@]}" \
    -t "yaji-frontend:$VERSION" web
fi

# 运行时镜像：固定 digest 的 PostgreSQL/RustFS 必须已在构建端存在。
for img in "$POSTGRES_IMAGE" "$RUSTFS_IMAGE"; do
  docker image inspect "$img" >/dev/null 2>&1 || docker pull --platform "$PLATFORM" "$img"
done

# 架构校验：4 个运行时镜像都必须是目标 linux/<arch>。
for img in "yaji-app:${VERSION}" "yaji-frontend:${VERSION}" "$POSTGRES_IMAGE" "$RUSTFS_IMAGE"; do
  actual_arch="$(image_os_arch "$img" 2>/dev/null || true)"
  [[ "$actual_arch" == "$PLATFORM" ]] || {
    echo "镜像 ${img} 架构为 ${actual_arch:-unknown}，期望 ${PLATFORM}；请先构建/拉取正确架构镜像（--platform）" >&2
    exit 1
  }
done
if [[ "$SKIP_BUILD" -eq 1 && "$DOCKER_ARCH" != "$ARCH" ]]; then
  echo "提示：--skip-build 复用镜像为目标架构 ${ARCH}，但本机 Docker 架构为 ${DOCKER_ARCH}；仅打包校验可继续。" >&2
fi

# ---------- 生成包目录 ----------
echo "== 生成发行包目录 ${PKG} =="
rm -rf "$PKG"
mkdir -p "$PKG/ca"
cp deploy/release/docker-compose.yml "$PKG/"
cp deploy/release/yaji.env.example deploy/release/{enterprise,direct,cloud-pairing,writers,m5}.example.json "$PKG/"
cp deploy/release/install.sh deploy/release/admin-init.sh deploy/release/verify-install.sh \
   deploy/release/upgrade.sh deploy/release/rollback.sh deploy/release/restore-cutover.sh "$PKG/"
cp deploy/release/README.md "$PKG/README.md"
cp deploy/empty-ca.pem "$PKG/ca/empty-ca.pem"
cp scripts/backup.sh scripts/restore.sh "$PKG/" 2>/dev/null || {
  echo "缺少 scripts/backup.sh 或 scripts/restore.sh；发行包需要备份恢复脚本" >&2; exit 1; }
if [[ -f scripts/verify-restore.sh ]]; then
  cp scripts/verify-restore.sh "$PKG/"
fi
# 包内脚本必须 755（目标机可能以不同运维用户解包/执行）；配置模板/文档 644。
chmod 755 "$PKG/install.sh" "$PKG/admin-init.sh" "$PKG/verify-install.sh" \
  "$PKG/upgrade.sh" "$PKG/rollback.sh" "$PKG/backup.sh" "$PKG/restore.sh"
chmod 644 "$PKG/README.md" "$PKG/docker-compose.yml" "$PKG/yaji.env.example" "$PKG/ca/empty-ca.pem"
if [[ -f "$PKG/verify-restore.sh" ]]; then chmod +x "$PKG/verify-restore.sh"; fi

COMPOSE_SHA="$(sha256_file "$PKG/docker-compose.yml")"

# 镜像清单（image ID 在 docker save/load 后保持不变，安装端据此核对）。
{
  printf '# image\timage_id\trepo_digest\tarch\trole\n'
  printf 'yaji-app:%s\t%s\t%s\t%s\tyaji-app\n' "$VERSION" "$(image_id "yaji-app:${VERSION}")" "$(image_repo_digest "yaji-app:${VERSION}")" "$PLATFORM"
  printf 'yaji-frontend:%s\t%s\t%s\t%s\tyaji-frontend\n' "$VERSION" "$(image_id "yaji-frontend:${VERSION}")" "$(image_repo_digest "yaji-frontend:${VERSION}")" "$PLATFORM"
  printf '%s\t%s\t%s\t%s\truntime-db\n' "$POSTGRES_IMAGE" "$(image_id "$POSTGRES_IMAGE")" "$(image_repo_digest "$POSTGRES_IMAGE")" "$PLATFORM"
  printf '%s\t%s\t%s\t%s\truntime-object-store\n' "$RUSTFS_IMAGE" "$(image_id "$RUSTFS_IMAGE")" "$(image_repo_digest "$RUSTFS_IMAGE")" "$PLATFORM"
} >"$PKG/images.manifest.tsv"

cat >"$PKG/images.manifest.md" <<EOF
# 镜像清单

| 角色 | 镜像 | image ID | RepoDigest | 架构 |
|---|---|---|---|---|
| 雅集后端 | yaji-app:$VERSION | $(image_id "yaji-app:${VERSION}") | $(image_repo_digest "yaji-app:${VERSION}") | $PLATFORM |
| 雅集前端 | yaji-frontend:$VERSION | $(image_id "yaji-frontend:${VERSION}") | $(image_repo_digest "yaji-frontend:${VERSION}") | $PLATFORM |
| PostgreSQL | $POSTGRES_IMAGE | $(image_id "$POSTGRES_IMAGE") | $(image_repo_digest "$POSTGRES_IMAGE") | $PLATFORM |
| RustFS | $RUSTFS_IMAGE | $(image_id "$RUSTFS_IMAGE") | $(image_repo_digest "$RUSTFS_IMAGE") | $PLATFORM |

构建基础镜像（仅构建端使用，不随包分发）：Go=\`$GO_IMAGE\`，后端运行=\`$RUNTIME_IMAGE\`，
Node=\`$NODE_IMAGE\`，nginx=\`$NGINX_IMAGE\`。

安装端 \`install.sh\` 会核对 image ID 与架构；image ID 在 \`docker save\`/\`docker load\` 后不变。
EOF

printf 'version=%s\narch=%s\nbuild_mode=%s\ngit_commit=%s\ngit_dirty=%s\nbuilt_at=%s\ncompose_sha256=%s\n' \
  "$VERSION" "$PLATFORM" "$BUILD_MODE" "$GIT_COMMIT" "$GIT_DIRTY" "$BUILT_AT" "$COMPOSE_SHA" >"$PKG/VERSION"
chmod 644 "$PKG/VERSION" "$PKG/images.manifest.tsv" "$PKG/images.manifest.md"

# ---------- 镜像 inventory / OS 包 SBOM（可追溯产物；不是 SPDX/CycloneDX 全量 SBOM） ----------
echo "== 生成 images.sbom.json（镜像 ID/layer/labels + 容器内 OS 包清单） =="
SBOM_TMP="$(mktemp -d)"
cleanup_sbom() { rm -rf "$SBOM_TMP"; }
trap cleanup_sbom EXIT
# 不运行容器进程（避免 apk/dpkg 在受限环境挂起）：create 后只 cp 包数据库文件。
sbom_pkglist() {
  local image="$1" cid=""
  cid="$(docker create "$image" 2>/dev/null || true)"
  [[ -n "$cid" ]] || return 0
  docker cp "$cid:/lib/apk/db/installed" - 2>/dev/null | tar -xO 2>/dev/null | \
    awk '/^P:/{name=substr($0,3)} /^V:/{ver=substr($0,3); if(name!=""){print name "\t" ver; name=""}}' || true
  docker cp "$cid:/var/lib/dpkg/status" - 2>/dev/null | tar -xO 2>/dev/null | \
    awk '/^Package:/{name=$2} /^Version:/{ver=$2; if(name!=""){print name "\t" ver; name=""}}' || true
  docker container rm --volumes "$cid" >/dev/null 2>&1 || true
}
for pair in "yaji-app:yaji-app:${VERSION}" "yaji-frontend:yaji-frontend:${VERSION}" "runtime-db:${POSTGRES_IMAGE}" "runtime-object-store:${RUSTFS_IMAGE}"; do
  role="${pair%%:*}"; image="${pair#*:}"
  docker image inspect "$image" >"$SBOM_TMP/${role}.inspect.json"
  sbom_pkglist "$image" >"$SBOM_TMP/${role}.packages.txt"
done
python3 - "$PKG/images.sbom.json" "$SBOM_TMP" "$VERSION" "$BUILD_MODE" "$GIT_COMMIT" "$GIT_DIRTY" "$BUILT_AT" "$PLATFORM" <<'PYSBOM'
import json, sys, os
out, tmp, version, mode, commit, dirty, built, platform = sys.argv[1:9]
roles = [("yaji-app", "yaji-app"), ("yaji-frontend", "yaji-frontend"),
         ("runtime-db", "runtime-db"), ("runtime-object-store", "runtime-object-store")]
images = []
for role, _ in roles:
    inspect = json.load(open(os.path.join(tmp, role + ".inspect.json")))
    info = inspect[0] if isinstance(inspect, list) and inspect else {}
    cfg = info.get("Config") or {}
    labels = cfg.get("Labels") or {}
    raw_pkgs = [ln.strip() for ln in open(os.path.join(tmp, role + ".packages.txt"), encoding="utf-8", errors="replace") if ln.strip()]
    packages = []
    for ln in raw_pkgs:
        if "	" in ln:
            name, ver = ln.split("	", 1)
        else:
            # apk: name-version-release，取第一个数字前的最后一段作为 name 的粗略切分
            cut = ln.rfind("-")
            cut2 = ln[:cut].rfind("-") if cut > 0 else -1
            if cut2 > 0:
                name, ver = ln[:cut2], ln[cut2+1:]
            else:
                name, ver = ln, ""
        packages.append({"name": name, "version": ver})
    images.append({
        "role": role,
        "image": (info.get("RepoTags") or [""])[0],
        "imageId": info.get("Id"),
        "repoDigests": info.get("RepoDigests") or [],
        "os": info.get("Os"),
        "architecture": info.get("Architecture"),
        "labels": labels,
        "layers": (info.get("RootFS") or {}).get("Layers") or [],
        "osPackages": packages,
    })
doc = {
    "schema": "yaji-image-inventory/v1",
    "note": "镜像 ID/layer/labels 与容器内 OS 包清单；不是 SPDX/CycloneDX 全量 SBOM。应用依赖见 backend/vendor、go.sum、web/pnpm-lock.yaml。",
    "version": version,
    "buildMode": mode,
    "gitCommit": commit,
    "gitDirty": dirty == "1",
    "builtAt": built,
    "platform": platform,
    "images": images,
}
json.dump(doc, open(out, "w", encoding="utf-8"), indent=2, ensure_ascii=False)
print(f"SBOM 写入 {out}：images={len(images)} packages={sum(len(i['osPackages']) for i in images)}")
PYSBOM
chmod 644 "$PKG/images.sbom.json"
trap - EXIT
cleanup_sbom

# ---------- 预载镜像（正式包） ----------
if [[ "$LAYOUT_ONLY" -eq 1 ]]; then
  echo "== --layout-only：不写入 images.tar.gz（验证/布局用途，正式分发禁止） =="
else
  echo "== 打包预载镜像（docker save，四个运行时镜像） =="
  docker save -o "$PKG/images.tar" \
    "yaji-app:${VERSION}" "yaji-frontend:${VERSION}" "$POSTGRES_IMAGE" "$RUSTFS_IMAGE"
  # gzip -n：不写入时间戳，配合 SOURCE_DATE_EPOCH 可减小构建差异。
  gzip -9 -n "$PKG/images.tar"
fi

# ---------- 校验和 ----------
echo "== 生成包内 SHA256SUMS =="
(
  cd "$PKG"
  find . -type f ! -name SHA256SUMS -print | LC_ALL=C sort | while IFS= read -r f; do
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$f"; else shasum -a 256 "$f"; fi
  done >SHA256SUMS
)

# ---------- 自校验（白名单/秘密/清单/compose/SHA256SUMS） ----------
echo "== 自校验发行包 =="
verify_package "$PKG" || { echo "发行包自校验失败；拒绝生成外层归档" >&2; exit 1; }

# ---------- 外层归档 ----------
echo "== 生成外层归档 =="
TAR_OPTS=()
if have_gnu_tar; then
  TAR_OPTS+=(--sort=name --owner=0 --group=0 --numeric-owner)
  if [[ -n "${SOURCE_DATE_EPOCH:-}" ]]; then TAR_OPTS+=(--mtime="@${SOURCE_DATE_EPOCH}"); fi
elif [[ "$(uname -s)" == "Darwin" ]]; then
  # bsdtar：排除 macOS xattr/AppleDouble 文件；时间戳仍由文件系统决定（见 docs/offline-release.md）。
  export COPYFILE_DISABLE=1
fi
(
  cd "$DIST"
  # bsdtar(macOS) 的 -f 路径不受 -C 影响，必须在目标目录内执行。
  tar ${TAR_OPTS[@]+"${TAR_OPTS[@]}"} -czf "yaji-release-$VERSION-$ARCH.tar.gz" "yaji-release-$VERSION-$ARCH"
  sha256_file "yaji-release-$VERSION-$ARCH.tar.gz" >"yaji-release-$VERSION-$ARCH.tar.gz.sha256"
)

# ---------- 包摘要（build labels / SBOM / 包 SHA / 实际镜像 ID） ----------
ARCHIVE_SHA="$(sha256_file "$DIST/yaji-release-$VERSION-$ARCH.tar.gz")"
PACKAGE_SUMS_SHA="$(sha256_file "$PKG/SHA256SUMS")"
SBOM_SHA="$(sha256_file "$PKG/images.sbom.json")"
python3 - "$DIST/yaji-release-$VERSION-$ARCH.summary.json" <<PYSUMMARY
import json
doc = {
    "schema": "yaji-release-summary/v1",
    "version": "${VERSION}",
    "arch": "${PLATFORM}",
    "buildMode": "${BUILD_MODE}",
    "gitCommit": "${GIT_COMMIT}",
    "gitDirty": ${GIT_DIRTY},
    "builtAt": "${BUILT_AT}",
    "composeSha256": "${COMPOSE_SHA}",
    "archiveFile": "yaji-release-${VERSION}-${ARCH}.tar.gz",
    "archiveSha256": "${ARCHIVE_SHA}",
    "packageSha256SumsSha256": "${PACKAGE_SUMS_SHA}",
    "imagesSbomSha256": "${SBOM_SHA}",
    "images": [
        {"role": "yaji-app", "image": "yaji-app:${VERSION}", "imageId": "$(image_id "yaji-app:${VERSION}")"},
        {"role": "yaji-frontend", "image": "yaji-frontend:${VERSION}", "imageId": "$(image_id "yaji-frontend:${VERSION}")"},
        {"role": "runtime-db", "image": "${POSTGRES_IMAGE}", "imageId": "$(image_id "$POSTGRES_IMAGE")"},
        {"role": "runtime-object-store", "image": "${RUSTFS_IMAGE}", "imageId": "$(image_id "$RUSTFS_IMAGE")"},
    ],
    "layoutOnly": ${LAYOUT_ONLY},
    "hasImagesTarGz": $( [[ "$LAYOUT_ONLY" -eq 1 ]] && echo False || echo True ),
}
json.dump(doc, open("$DIST/yaji-release-${VERSION}-${ARCH}.summary.json", "w", encoding="utf-8"), indent=2, ensure_ascii=False)
PYSUMMARY

echo "发行包：$DIST/yaji-release-$VERSION-$ARCH.tar.gz"
cat "$DIST/yaji-release-$VERSION-$ARCH.tar.gz.sha256"
echo "包摘要：$DIST/yaji-release-$VERSION-$ARCH.summary.json"
echo "目录：${PKG}（$( [[ "$LAYOUT_ONLY" -eq 1 ]] && echo 'layout-only：不含预载镜像（非正式包）' || echo '含预载镜像 images.tar.gz' )）"
