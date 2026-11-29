#!/usr/bin/env bash
# 本地 Gitea 测试源。仅用于验证 Git 导入链路，不是生产实例。
set -euo pipefail
cd "$(dirname "$0")/.."
GITEA_URL=${GITEA_URL:-http://127.0.0.1:13000}
ADMIN_USER=${GITEA_ADMIN_USER:-yaji}
ADMIN_PASS=${GITEA_ADMIN_PASS:-Yaji-gitea-dev-only-9x}
REPO=${GITEA_REPO:-ridge-site}

echo "等待 Gitea：$GITEA_URL"
for i in $(seq 1 90); do
  if curl -fsS "$GITEA_URL/api/v1/version" >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -fsS "$GITEA_URL/api/v1/version" >/dev/null || { echo "Gitea 不可达"; exit 1; }

CONTAINER=${GITEA_CONTAINER:-}
if [ -z "$CONTAINER" ]; then
  if docker ps --format '{{.Names}}' | grep -qx 'yaji-gitea'; then CONTAINER=yaji-gitea
  elif docker ps --format '{{.Names}}' | grep -qx 'yaji-gitea-1'; then CONTAINER=yaji-gitea-1
  else echo "未找到 Gitea 容器（yaji-gitea 或 yaji-gitea-1）"; exit 1; fi
fi
if ! docker exec -u git "$CONTAINER" gitea admin user list 2>/dev/null | grep -q " $ADMIN_USER "; then
  docker exec -u git "$CONTAINER" gitea admin user create \
    --username "$ADMIN_USER" --password "$ADMIN_PASS" \
    --email "$ADMIN_USER@example.invalid" --admin --must-change-password=false
fi

if ! curl -fsS -u "$ADMIN_USER:$ADMIN_PASS" "$GITEA_URL/api/v1/repos/$ADMIN_USER/$REPO" >/dev/null 2>&1; then
  curl -fsS -u "$ADMIN_USER:$ADMIN_PASS" -H 'Content-Type: application/json' \
    -X POST "$GITEA_URL/api/v1/user/repos" \
    -d "{\"name\":\"$REPO\",\"private\":false,\"auto_init\":false,\"default_branch\":\"main\"}" >/dev/null
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git clone -q "http://$ADMIN_USER:$ADMIN_PASS@127.0.0.1:13000/$ADMIN_USER/$REPO.git" "$work/repo" 2>/dev/null || {
  mkdir -p "$work/repo" && git -C "$work/repo" init -q -b main && git -C "$work/repo" remote add origin "http://$ADMIN_USER:$ADMIN_PASS@127.0.0.1:13000/$ADMIN_USER/$REPO.git"
}
mkdir -p "$work/repo/dist/assets"
if [ ! -f "$work/repo/dist/index.html" ]; then
  cp -R deploy/samples/gitea-dist/. "$work/repo/dist/"
  git -C "$work/repo" add dist
  git -C "$work/repo" -c user.name=yaji -c user.email=yaji@example.invalid commit -q -m 'add internal gitea static snapshot'
  git -C "$work/repo" push -q origin main
fi
commit=$(git -C "$work/repo" rev-parse HEAD)
echo "Gitea 测试源就绪：$GITEA_URL/$ADMIN_USER/$REPO.git @ $commit"
