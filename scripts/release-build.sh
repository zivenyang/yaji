#!/usr/bin/env bash
# 生成可重复的雅集内网离线发行包。
#
# 构建端允许联网（拉取固定基础镜像/依赖）；产物在目标端只需 docker load。
# 版本默认取 git 短 SHA；同一版本重复构建会覆盖同目录。
#
# 用法：bash scripts/release-build.sh [--version VERSION] [--arch arm64|amd64]
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${YAJI_RELEASE_VERSION:-0.1.0-intranet-$(git rev-parse --short HEAD 2>/dev/null || echo nogit)}"
ARCH="$(uname -m)"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --arch) ARCH="$2"; shift 2 ;;
    -h|--help) sed -n '1,14p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
case "$ARCH" in
  arm64|aarch64) ARCH=arm64; PLATFORM=linux/arm64 ;;
  x86_64|amd64) ARCH=amd64; PLATFORM=linux/amd64 ;;
  *) echo "不支持的架构：$ARCH" >&2; exit 1 ;;
esac

# 固定构建/运行基础镜像（2026-11-30 实测 digest）。
GO_IMAGE="${YAJI_GO_IMAGE:-golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280}"
RUNTIME_IMAGE="${YAJI_RUNTIME_IMAGE:-alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f}"
NODE_IMAGE="${YAJI_NODE_IMAGE:-node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5}"
NGINX_IMAGE="${YAJI_NGINX_IMAGE:-nginx:alpine@sha256:785835ea65db4bba6f021acc0f3be91b0fef76a53fe41f8588c6698d2aed0606}"
POSTGRES_IMAGE="${YAJI_POSTGRES_IMAGE:-postgres:16-alpine}"
RUSTFS_IMAGE="${YAJI_RUSTFS_IMAGE:-rustfs/rustfs:1.0.7}"

for img in "$POSTGRES_IMAGE" "$RUSTFS_IMAGE"; do
  docker image inspect "$img" >/dev/null 2>&1 || docker pull "$img"
done

DIST="dist"
STAGE="$DIST/yaji-release-$VERSION-$ARCH"
PKG="$STAGE"
rm -rf "$PKG"
mkdir -p "$PKG/ca"

echo "== 构建后端镜像 yaji-app:${VERSION}（${PLATFORM}） =="
docker build --platform "$PLATFORM" \
  --build-arg GO_IMAGE="$GO_IMAGE" \
  --build-arg RUNTIME_IMAGE="$RUNTIME_IMAGE" \
  -t "yaji-app:$VERSION" backend

echo "== 构建前端镜像 yaji-frontend:${VERSION}（${PLATFORM}） =="
docker build --platform "$PLATFORM" \
  --build-arg NODE_IMAGE="$NODE_IMAGE" \
  --build-arg NGINX_IMAGE="$NGINX_IMAGE" \
  -t "yaji-frontend:$VERSION" web

echo "== 打包预载镜像 =="
docker save -o "$PKG/images.tar" \
  "yaji-app:$VERSION" "yaji-frontend:$VERSION" "$POSTGRES_IMAGE" "$RUSTFS_IMAGE"
gzip -9 "$PKG/images.tar"

cp deploy/release/docker-compose.yml "$PKG/"
cp deploy/release/yaji.env.example "$PKG/"
cp deploy/release/install.sh deploy/release/admin-init.sh "$PKG/"
cp deploy/release/README.md "$PKG/README.md"
cp deploy/empty-ca.pem "$PKG/ca/empty-ca.pem"
cp scripts/backup.sh scripts/restore.sh "$PKG/" 2>/dev/null || {
  echo "缺少 scripts/backup.sh 或 scripts/restore.sh；发行包需要备份恢复脚本" >&2
  exit 1
}
chmod +x "$PKG/install.sh" "$PKG/admin-init.sh" "$PKG/backup.sh" "$PKG/restore.sh"

image_digest() {
  local img="$1"
  local digest
  digest="$(docker image inspect "$img" --format '{{index .RepoDigests 0}}' 2>/dev/null || true)"
  if [[ -n "$digest" ]]; then echo "$digest"; else echo "sha256:$(docker image inspect "$img" --format '{{.Id}}' | sed 's/^sha256://')"; fi
}
{
  printf '# image\tdigest\tarch\trole\n'
  printf 'yaji-app:%s\t%s\tlinux/%s\tyaji-app\n' "$VERSION" "$(image_digest "yaji-app:$VERSION")" "$ARCH"
  printf 'yaji-frontend:%s\t%s\tlinux/%s\tyaji-frontend\n' "$VERSION" "$(image_digest "yaji-frontend:$VERSION")" "$ARCH"
  printf '%s\t%s\tlinux/%s\truntime-db\n' "$POSTGRES_IMAGE" "$(image_digest "$POSTGRES_IMAGE")" "$ARCH"
  printf '%s\t%s\tlinux/%s\truntime-object-store\n' "$RUSTFS_IMAGE" "$(image_digest "$RUSTFS_IMAGE")" "$ARCH"
} >"$PKG/images.manifest.tsv"

cat >"$PKG/images.manifest.md" <<EOF
# 镜像清单

| 角色 | 镜像 | digest | 架构 |
|---|---|---|---|
| 雅集后端 | yaji-app:$VERSION | $(image_digest "yaji-app:$VERSION") | linux/$ARCH |
| 雅集前端 | yaji-frontend:$VERSION | $(image_digest "yaji-frontend:$VERSION") | linux/$ARCH |
| PostgreSQL | $POSTGRES_IMAGE | $(image_digest "$POSTGRES_IMAGE") | linux/$ARCH |
| RustFS | $RUSTFS_IMAGE | $(image_digest "$RUSTFS_IMAGE") | linux/$ARCH |

构建基础镜像（仅构建端使用，不随包分发）：

- Go：\`$GO_IMAGE\`
- 后端运行：\`$RUNTIME_IMAGE\`
- Node：\`$NODE_IMAGE\`
- nginx：\`$NGINX_IMAGE\`

构建时间（UTC）：$(date -u +%Y-%m-%dT%H:%M:%SZ)
EOF

printf 'version=%s\narch=linux/%s\nbuilt_at=%s\n' "$VERSION" "$ARCH" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$PKG/VERSION"

# 禁止把秘密/测试材料带进发行包。
if grep -rIl --exclude='images.tar.gz' -e 'BEGIN OPENSSH PRIVATE KEY' -e 'BEGIN RSA PRIVATE KEY' -e 'BEGIN EC PRIVATE KEY' "$PKG" >/dev/null 2>&1; then
  echo "发行包中出现私钥材料；拒绝发布" >&2
  exit 1
fi
if find "$PKG" -name '*.key' -o -name 'ca.key' | grep -q .; then
  echo "发行包中出现 .key 文件；拒绝发布" >&2
  exit 1
fi

echo "== 生成校验和 =="
(
  cd "$PKG"
  find . -type f ! -name SHA256SUMS -print | LC_ALL=C sort | while IFS= read -r f; do
    if command -v sha256sum >/dev/null 2>&1; then sha256sum "$f"; else shasum -a 256 "$f"; fi
  done >SHA256SUMS
)

echo "== 生成外层归档 =="
tar -C "$DIST" -czf "$DIST/yaji-release-$VERSION-$ARCH.tar.gz" "yaji-release-$VERSION-$ARCH"
(
  cd "$DIST"
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "yaji-release-$VERSION-$ARCH.tar.gz" >"yaji-release-$VERSION-$ARCH.tar.gz.sha256"
  else shasum -a 256 "yaji-release-$VERSION-$ARCH.tar.gz" >"yaji-release-$VERSION-$ARCH.tar.gz.sha256"; fi
)

echo "发行包：$DIST/yaji-release-$VERSION-$ARCH.tar.gz"
cat "$DIST/yaji-release-$VERSION-$ARCH.tar.gz.sha256"
echo "目录：${PKG}（含预载镜像 images.tar.gz、镜像清单、SHA256SUMS）"
