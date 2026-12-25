#!/usr/bin/env bash
# 内网首版冷启动验收：只用预打包发行物，在隔离 internal 网络（服务端与验收端
# 均无公网路由）启动，并跑通 oiam、HTTPS Gitea 导入、固定版下载、独立预览、
# MCP 边界与备份恢复。证据写入 docs/verification/intranet-acceptance-<日期>/。
#
# 用法：
#   bash scripts/intranet-acceptance.sh [发行包 tar.gz]
# 环境变量：
#   YAJI_ACCEPTANCE_KEEP=1  保留 /tmp 运行目录（含测试凭据，勿提交）
#   YAJI_ACCEPTANCE_RUN=... 指定运行目录
set -euo pipefail
umask 077
# Site fixture joins only this run's internal network, terminates HTTPS and
# exports fresh Netscape sessions after real OIDC. No passwords or DB injection.
: "${YAJI_ACCEPTANCE_SSO:?需要隔离的 oiam 和 HTTPS 测试部署适配器，见 docs/m2-identity.md}"
: "${YAJI_IDENTITY_DIR:?需要专用证书目录}" "${YAJI_OIAM_ISSUER:?}" "${YAJI_OIAM_INTERNAL_ORIGIN:?}" "${YAJI_ADMIN_SUBJECT:?}"
[[ -x "$YAJI_ACCEPTANCE_SSO" && -r "$YAJI_IDENTITY_DIR/public-ca.pem" ]] || exit 2
REPO="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO"

RUN="${YAJI_ACCEPTANCE_RUN:-/tmp/yaji-intranet-acceptance.$(date +%s)}"
PROJECT="yaji-intranet-$(openssl rand -hex 6)"
RESTORE_PROJECT="$PROJECT-restore"
EVIDENCE="$RUN/evidence"
mkdir -p "$RUN" "$EVIDENCE"
chmod 700 "$RUN"
DATE="$(date +%Y%m%d)"
PKG_TARBALL="${1:-$(ls -1t dist/yaji-release-*.tar.gz 2>/dev/null | grep -v '\.sha256$' | head -1)}"
[[ -n "$PKG_TARBALL" && -f "$PKG_TARBALL" ]] || { echo "找不到发行包（先运行 scripts/release-build.sh）" >&2; exit 1; }
PKG_TARBALL="$(cd "$(dirname "$PKG_TARBALL")" && pwd)/$(basename "$PKG_TARBALL")"
GITEA_PASS="gitea-$(openssl rand -hex 10)"
mkdir "$RUN/sessions"
cp "$YAJI_IDENTITY_DIR/public-ca.pem" "$RUN/sessions/public-ca.pem"
log() { printf '\n== %s ==\n' "$*"; }
fail() { echo "FAIL：$*" >&2; exit 1; }
compose_accept() { docker compose --env-file "$RUN/yaji.env" -p "$PROJECT" -f "$RUN/package/docker-compose.yml" -f "$RUN/compose.acceptance.yml" "$@"; }
compose_restore() { docker compose --env-file "$RUN/restore.env" -p "$RESTORE_PROJECT" -f "$RUN/package/docker-compose.yml" -f "$RUN/compose.acceptance.yml" "$@"; }
container() { echo "$1-$2-1"; }
wait_health() { # wait_health <project> <service> <seconds>
  local project="$1" service="$2" limit="${3:-120}" state
  for _ in $(seq 1 "$limit"); do
    state="$(docker inspect -f '{{.State.Health.Status}}' "$(container "$project" "$service")" 2>/dev/null || echo starting)"
    [[ "$state" == "healthy" ]] && return 0
    sleep 1
  done
  echo "容器未健康：$(container "$project" "$service")（${state}）" >&2
  return 1
}

# ---------- 0. 校验并解包发行物 ----------
log "校验发行包"
if [[ -f "$PKG_TARBALL.sha256" ]]; then
  (cd "$(dirname "$PKG_TARBALL")" && shasum -a 256 -c "$(basename "$PKG_TARBALL").sha256" >/dev/null 2>&1 || sha256sum -c "$(basename "$PKG_TARBALL").sha256" >/dev/null)
fi
tar -C "$RUN" -xzf "$PKG_TARBALL"
PKG_DIR="$(find "$RUN" -maxdepth 1 -type d -name 'yaji-release-*' | head -1)"
[[ -d "$PKG_DIR" ]] || fail "解包后找不到发行目录"
ln -sfn "$PKG_DIR" "$RUN/package"
VERSION="$(sed -n 's/^version=//p' "$PKG_DIR/VERSION")"
ARCH="$(sed -n 's/^arch=//p' "$PKG_DIR/VERSION")"
cp "$PKG_DIR/images.manifest.tsv" "$PKG_DIR/images.manifest.md" "$PKG_DIR/SHA256SUMS" "$PKG_DIR/VERSION" "$EVIDENCE/"
cp "$PKG_TARBALL.sha256" "$EVIDENCE/" 2>/dev/null || true

# 测试 CA 与测试镜像（仅验收端使用，绝不进入发行包）。
bash scripts/test-ca.sh >/dev/null
docker build -q -t yaji-acceptance-tools:local -f deploy/intranet-acceptance/Dockerfile.tools deploy/intranet-acceptance >/dev/null

# 预载发行镜像（目标端唯一的外部介质步骤）；校验与清单一致。
log "预载发行镜像"
docker load -i "$PKG_DIR/images.tar.gz" >"$EVIDENCE/docker-load.log" 2>&1
while IFS=$'\t' read -r image digest _arch _role; do
  [[ -z "$image" || "$image" == \#* ]] && continue
  docker image inspect "$image" >/dev/null 2>&1 || fail "缺少发行镜像 $image"
  actual="sha256:$(docker image inspect "$image" --format '{{.Id}}' | sed 's/^sha256://')"
  case "$digest" in
    *@sha256:*) continue ;;
    sha256:*) [[ "$actual" == "$digest" ]] || fail "镜像 ID 与清单不一致：$image $actual != $digest" ;;
  esac
done <"$PKG_DIR/images.manifest.tsv"

# ---------- 1. 生成隔离环境并冷启动 ----------
log "生成验收配置与隔离 overlay"
cat >"$RUN/yaji.env" <<EOF
YAJI_DB_PASSWORD=$(openssl rand -hex 16)
YAJI_S3_ACCESS_KEY=yaji-intranet
YAJI_S3_SECRET_KEY=$(openssl rand -hex 20)
YAJI_SESSION_SECRET=$(openssl rand -hex 32)
YAJI_PUBLIC_ORIGIN=https://yaji.intranet.test
YAJI_PREVIEW_BASE_URL=http://preview.intranet.test:8089
YAJI_PREVIEW_FRAME_ANCESTORS=https://yaji.intranet.test
YAJI_COOKIE_SECURE=true
YAJI_RELEASE_VERSION=$VERSION
YAJI_COMPOSE_PROJECT=$PROJECT
YAJI_INSTANCE_ID=yaji-intranet-acceptance
YAJI_MODE=intranet
YAJI_PUBLISH_REVIEW=manual
YAJI_PREVIEW_ENABLED=true
YAJI_WEB_PORT=28080
YAJI_PREVIEW_PORT=28081
YAJI_APP_DEBUG_PORT=28088
YAJI_GIT_ALLOWED_HOSTS=gitea.intranet.test:3000
YAJI_GIT_ALLOW_INSECURE=false
YAJI_OIAM_ISSUER=$YAJI_OIAM_ISSUER
YAJI_OIAM_INTERNAL_ORIGIN=$YAJI_OIAM_INTERNAL_ORIGIN
YAJI_IDENTITY_DIR=$YAJI_IDENTITY_DIR
YAJI_INTERNAL_PORT=28445
YAJI_DOCKER_OIAM_PUBLIC_CA_FILE=/run/yaji-identity/public-ca.pem
YAJI_GIT_CA_HOST_FILE=$REPO/deploy/test-ca/ca.crt
YAJI_GIT_CA_FILE=/etc/yaji/git-ca.pem
YAJI_TEST_CA_DIR=$REPO/deploy/test-ca
YAJI_REPO_ROOT=$REPO
YAJI_RUN_DIR=$RUN
YAJI_FIXTURE_DIR=$REPO/deploy/intranet-acceptance/site
EOF
chmod 600 "$RUN/yaji.env"
printf 'networks:\n  default:\n    internal: true\n' > "$RUN/network.yml"
cp deploy/intranet-acceptance/compose.acceptance.yml "$RUN/compose.acceptance.yml"

log "冷启动（阻断公网前的准备：镜像已预载，compose pull_policy=never）"
docker compose --env-file "$RUN/yaji.env" -p "$PROJECT" -f "$RUN/package/docker-compose.yml" -f "$RUN/compose.acceptance.yml" config >"$RUN/compose-effective.yml"
grep -q 'internal: true' "$RUN/compose-effective.yml" || fail "有效 compose 未声明 internal 网络"
grep -E 'internal: true|pull_policy: never' "$RUN/compose-effective.yml" | sort -u >"$EVIDENCE/network-config-proof.txt"
docker events --filter 'type=image' --format '{{.Action}} {{.Actor.Attributes.name}}' >"$EVIDENCE/docker-image-events.log" 2>&1 &
EVENTS_PID=$!
bash "$PKG_DIR/install.sh" --env "$RUN/yaji.env" --overlay "$RUN/network.yml" | tee "$EVIDENCE/install.log"
sleep 1
kill "$EVENTS_PID" 2>/dev/null || true
wait "$EVENTS_PID" 2>/dev/null || true
if grep -E '^(pull|build)' "$EVIDENCE/docker-image-events.log" >/dev/null 2>&1; then
  fail "冷启动期间出现镜像拉取/构建事件"
fi
echo "冷启动期间无 pull/build 镜像事件" >>"$EVIDENCE/install.log"

log "首次管理员初始化（受控、无默认密码）"
bash "$PKG_DIR/admin-init.sh" --env "$RUN/yaji.env" --overlay "$RUN/network.yml" \
  --issuer "$YAJI_OIAM_ISSUER" --subject "$YAJI_ADMIN_SUBJECT" | tee "$EVIDENCE/admin-init.log"
compose_accept up -d --no-build --no-deps app-badca gitea acceptance-client acceptance-browser
"$YAJI_ACCEPTANCE_SSO" login "$PROJECT" "$RUN/sessions"

# ---------- 2. 内网可达与公网阻断证据 ----------
log "记录断网拓扑与可达性证据"
docker network inspect "${PROJECT}_default" --format '{{json .Internal}}' >"$EVIDENCE/network-internal.json"
probe() { # probe <container> <label>
  local c="$1" label="$2"
  {
    echo "### $label"
    if [[ "$label" == "app" ]]; then
      docker exec "$c" sh -c '
        echo "== ip route =="; ip route 2>/dev/null || true
        if wget -q -T 6 -O /dev/null https://example.com >/dev/null 2>&1; then echo EXTERNAL_HTTPS=REACHABLE; else echo EXTERNAL_HTTPS=BLOCKED; fi
        if wget -q -T 6 -O /dev/null http://1.1.1.1 >/dev/null 2>&1; then echo EXTERNAL_IP=REACHABLE; else echo EXTERNAL_IP=BLOCKED; fi
        if wget -q -T 6 -O /dev/null http://127.0.0.1:8088/healthz >/dev/null 2>&1; then echo INTERNAL_APP=OK; else echo INTERNAL_APP=FAIL; fi
      ' 2>&1
    else
      docker exec "$c" sh -c '
        echo "== ip route =="; ip route 2>/dev/null || true
        echo "== resolv.conf =="; cat /etc/resolv.conf 2>/dev/null || true
        if curl -sS -m 6 https://example.com >/dev/null 2>&1; then echo EXTERNAL_HTTPS=REACHABLE; else echo EXTERNAL_HTTPS=BLOCKED; fi
        if curl -sS -m 6 http://1.1.1.1 >/dev/null 2>&1; then echo EXTERNAL_IP=REACHABLE; else echo EXTERNAL_IP=BLOCKED; fi
        if getent hosts example.com >/dev/null 2>&1; then echo EXTERNAL_DNS=REACHABLE; else echo EXTERNAL_DNS=BLOCKED; fi
        if curl -fsS -m 6 https://yaji.intranet.test/healthz >/dev/null 2>&1; then echo INTERNAL_WEB=OK; else echo INTERNAL_WEB=FAIL; fi
        if curl --cacert /certs/ca.crt -fsS -m 6 https://gitea.intranet.test:3000/api/v1/version >/dev/null 2>&1; then echo INTERNAL_GITEA_TLS=OK; else echo INTERNAL_GITEA_TLS=FAIL; fi
        if curl -fsS -m 6 "$YAJI_OIAM_ISSUER/.well-known/openid-configuration" >/dev/null 2>&1; then echo INTERNAL_OIAM_TLS=OK; else echo INTERNAL_OIAM_TLS=FAIL; fi
      ' 2>&1
    fi
  } >"$EVIDENCE/network-${label}.txt"
  if grep -q '=REACHABLE' "$EVIDENCE/network-${label}.txt"; then fail "$label 仍可访问公网"; fi
  if [[ "$label" == "app" ]]; then
    grep -q 'INTERNAL_APP=OK' "$EVIDENCE/network-${label}.txt" || fail "app 自身健康检查失败"
  else
    if grep -qE 'INTERNAL_(WEB|GITEA_TLS|OIAM_TLS)=FAIL' "$EVIDENCE/network-${label}.txt"; then fail "$label 内网服务不可达"; fi
  fi
  echo "PASS 断网证据：${label}（公网 BLOCKED，内网服务 OK）"
}
probe "$(container "$PROJECT" acceptance-client)" client
probe "$(container "$PROJECT" app)" app
probe "$(container "$PROJECT" acceptance-browser)" browser

# ---------- 3. HTTPS Gitea 测试源 ----------
log "准备 HTTPS Gitea 测试源（内网测试 CA）"
wait_health "$PROJECT" gitea 90
docker exec -u git "$(container "$PROJECT" gitea)" gitea admin user create \
  --username yaji --password "$GITEA_PASS" --email yaji@example.invalid --admin --must-change-password=false \
  >/dev/null 2>&1 || true
docker exec "$(container "$PROJECT" acceptance-client)" sh -c "curl --cacert /certs/ca.crt -fsS -m 20 https://gitea.intranet.test:3000/api/v1/version" >"$EVIDENCE/gitea-version.json"
docker exec "$(container "$PROJECT" acceptance-client)" sh -c \
  "curl --cacert /certs/ca.crt -fsS -m 20 -u yaji:$GITEA_PASS -H 'Content-Type: application/json' -X POST https://gitea.intranet.test:3000/api/v1/user/repos -d '{\"name\":\"ridge-site\",\"private\":false,\"auto_init\":false,\"default_branch\":\"main\"}'" >/dev/null 2>&1 || true
COMMIT="$(docker exec -e GP="$GITEA_PASS" "$(container "$PROJECT" acceptance-client)" sh -c '
  set -e
  rm -rf /tmp/gitea-repo && mkdir -p /tmp/gitea-repo && cd /tmp/gitea-repo
  mkdir -p dist && cp -R /fixture/. dist/
  git init -q -b main
  git -c user.name=yaji -c user.email=yaji@example.invalid add .
  git -c user.name=yaji -c user.email=yaji@example.invalid commit -q -m "intranet acceptance fixture"
  git remote add origin "https://yaji:$GP@gitea.intranet.test:3000/yaji/ridge-site.git"
  GIT_SSL_CAINFO=/certs/ca.crt git push -q -f origin main >/dev/null 2>&1
  git rev-parse HEAD
')"
[[ "$COMMIT" =~ ^[0-9a-f]{40}$ ]] || fail "Gitea 提交解析失败"
echo "$COMMIT" >"$EVIDENCE/gitea-commit.txt"
docker exec "$(container "$PROJECT" acceptance-client)" sh -c \
  'openssl s_client -connect gitea.intranet.test:3000 -CAfile /certs/ca.crt -servername gitea.intranet.test </dev/null 2>/dev/null | openssl x509 -noout -subject -fingerprint -sha256' \
  >"$EVIDENCE/gitea-cert.txt"
if docker exec "$(container "$PROJECT" acceptance-client)" sh -c 'curl -fsS -m 6 https://gitea.intranet.test:3000/api/v1/version' >/dev/null 2>&1; then
  fail "不信任测试 CA 的客户端仍能访问 Gitea HTTPS"
fi
echo "PASS 未信任测试 CA 时 Gitea HTTPS 访问失败（证书校验生效）" | tee -a "$EVIDENCE/gitea-setup.log"
echo "PASS Gitea HTTPS 测试源就绪：$COMMIT" | tee -a "$EVIDENCE/gitea-setup.log"

# ---------- 4. 核心链路（容器内确定性客户端） ----------
log "核心链路验收：平台登录/Gitea 导入/下载/预览/撤回/MCP"
docker exec "$(container "$PROJECT" acceptance-client)" python3 /repo/scripts/acceptance/intranet_core.py \
  --phase core --base https://yaji.intranet.test \
  --gitea-url https://gitea.intranet.test:3000/yaji/ridge-site.git \
  --gitea-commit-file /run/evidence/gitea-commit.txt \
  --admin-password-file /run/admin-password --state /run/evidence/state.json \
  2>&1 | tee "$EVIDENCE/core.log"

# 浏览器在独立预览域执行包内 JS（直接打开票据 URL，验证 DOM 标记）。
cd "$REPO"
PREVIEW_URL="$(python3 -c 'import json;print(json.load(open("'"$EVIDENCE"'/state.json"))["previewUrl"])')"
BROWSER="$(container "$PROJECT" acceptance-browser)"
CHROME="$(docker exec "$BROWSER" sh -c 'command -v chromium || command -v chromium-browser')"
docker exec "$BROWSER" sh -c "mkdir -p /tmp/chrome-preview && HOME=/tmp/chrome-preview $CHROME --headless=new --no-sandbox --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/chrome-preview --virtual-time-budget=8000 --dump-dom '$PREVIEW_URL'" >"$EVIDENCE/browser-preview.html" 2>"$EVIDENCE/browser-preview.err"
grep -q 'preview-js-ok:42' "$EVIDENCE/browser-preview.html" || fail "浏览器未在独立预览域执行包内 JS"
echo "PASS 浏览器在独立预览域执行包内 JS（DOM 标记 preview-js-ok:42）" | tee -a "$EVIDENCE/browser.log"
WITHDRAWN_URL="$(python3 -c 'import json;print(json.load(open("'"$EVIDENCE"'/state.json"))["withdrawnPreviewUrl"])')"
docker exec "$BROWSER" sh -c "rm -rf /tmp/chrome-withdrawn && mkdir -p /tmp/chrome-withdrawn && HOME=/tmp/chrome-withdrawn $CHROME --headless=new --no-sandbox --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/chrome-withdrawn --virtual-time-budget=5000 --dump-dom '$WITHDRAWN_URL'" >"$EVIDENCE/browser-withdrawn.html" 2>/dev/null || true
if grep -q 'preview-js-ok:42' "$EVIDENCE/browser-withdrawn.html"; then fail "撤回后旧预览票据仍执行包内 JS"; fi
echo "PASS 撤回后旧预览票据不再提供资源" | tee -a "$EVIDENCE/browser.log"

# ---------- 5. Gitea 停止 / 恢复 / 错误 CA ----------
log "停止测试 Gitea，验证本地上传与旧版可用"
compose_accept stop gitea >/dev/null
docker exec "$(container "$PROJECT" acceptance-client)" python3 /repo/scripts/acceptance/intranet_core.py \
  --phase offline --base https://yaji.intranet.test \
  --gitea-url https://gitea.intranet.test:3000/yaji/ridge-site.git \
  --gitea-commit-file /run/evidence/gitea-commit.txt \
  --admin-password-file /run/admin-password --state /run/evidence/state.json \
  2>&1 | tee "$EVIDENCE/offline.log"
compose_accept start gitea >/dev/null
wait_health "$PROJECT" gitea 90

log "错误 CA/HTTP 降级负例（独立 app-badca 实例）"
docker exec "$(container "$PROJECT" acceptance-client)" python3 /repo/scripts/acceptance/intranet_core.py \
  --phase badca --badca-base https://app-badca.intranet.test \
  --gitea-url https://gitea.intranet.test:3000/yaji/ridge-site.git \
  --state /run/evidence/state.json 2>&1 | tee "$EVIDENCE/badca.log"

# ---------- 6. 一致备份 + 空实例恢复 ----------
log "短暂停写备份（PostgreSQL + RustFS）"
bash "$PKG_DIR/backup.sh" --env "$RUN/yaji.env" --out "$RUN/backup" --overlay "$RUN/network.yml" 2>&1 | tee "$EVIDENCE/backup.log"
cp "$RUN/backup/metadata.json" "$EVIDENCE/backup-metadata.json"

log "恢复到空项目 ${RESTORE_PROJECT}（源 Gitea 不启动）"
sed -e "s/^YAJI_COMPOSE_PROJECT=.*/YAJI_COMPOSE_PROJECT=$RESTORE_PROJECT/" -e 's/^YAJI_WEB_PORT=.*/YAJI_WEB_PORT=28180/' -e 's/^YAJI_APP_DEBUG_PORT=.*/YAJI_APP_DEBUG_PORT=28188/' -e 's/^YAJI_PREVIEW_PORT=.*/YAJI_PREVIEW_PORT=28181/' -e 's/^YAJI_INTERNAL_PORT=.*/YAJI_INTERNAL_PORT=28545/' "$RUN/yaji.env" > "$RUN/restore.env"
bash "$PKG_DIR/restore.sh" --env "$RUN/restore.env" --backup "$RUN/backup" --project "$RESTORE_PROJECT" --overlay "$RUN/network.yml" 2>&1 | tee "$EVIDENCE/restore.log"
compose_restore up -d --no-build acceptance-client acceptance-browser >/dev/null
"$YAJI_ACCEPTANCE_SSO" restore "$RESTORE_PROJECT" "$RUN/sessions"
sleep 3
# 恢复项目的 Gitea 始终不启动：验证服务端与验收端都不可达源 Gitea。
if docker exec "$(container "$RESTORE_PROJECT" acceptance-client)" sh -c 'curl --cacert /certs/ca.crt -fsS -m 5 https://gitea.intranet.test:3000/api/v1/version' >/dev/null 2>&1; then
  fail "恢复环境仍可访问源 Gitea"
fi
{
  echo "### restore-client"
  docker exec "$(container "$RESTORE_PROJECT" acceptance-client)" sh -c '
    if curl -sS -m 6 https://example.com >/dev/null 2>&1; then echo EXTERNAL_HTTPS=REACHABLE; else echo EXTERNAL_HTTPS=BLOCKED; fi
    if curl --cacert /certs/ca.crt -fsS -m 5 https://gitea.intranet.test:3000/api/v1/version >/dev/null 2>&1; then echo SOURCE_GITEA=REACHABLE; else echo SOURCE_GITEA=BLOCKED; fi
    if curl -fsS -m 6 https://yaji.intranet.test/healthz >/dev/null 2>&1; then echo RESTORE_WEB=OK; else echo RESTORE_WEB=FAIL; fi
  '
} >"$EVIDENCE/network-restore.txt"
grep -q 'SOURCE_GITEA=BLOCKED' "$EVIDENCE/network-restore.txt" || fail "恢复环境源 Gitea 可达"
grep -q 'EXTERNAL_HTTPS=BLOCKED' "$EVIDENCE/network-restore.txt" || fail "恢复环境公网可达"
docker exec "$(container "$RESTORE_PROJECT" acceptance-client)" python3 /repo/scripts/acceptance/intranet_restore.py \
  --base https://yaji.intranet.test --state /run/evidence/state.json \
  --evidence /run/evidence/restore-results.json 2>&1 | tee "$EVIDENCE/restore-verify.log"

# 恢复实例浏览器运行同一固定版。
RESTORE_PREVIEW="$(python3 -c 'import json;print(json.load(open("'"$EVIDENCE"'/state.json"))["restorePreviewUrl"])')"
RBROWSER="$(container "$RESTORE_PROJECT" acceptance-browser)"
docker exec "$RBROWSER" sh -c "rm -rf /tmp/chrome-restore && mkdir -p /tmp/chrome-restore && HOME=/tmp/chrome-restore $CHROME --headless=new --no-sandbox --disable-gpu --disable-dev-shm-usage --user-data-dir=/tmp/chrome-restore --virtual-time-budget=8000 --dump-dom '$RESTORE_PREVIEW'" >"$EVIDENCE/browser-restore.html" 2>/dev/null
grep -q 'preview-js-ok:42' "$EVIDENCE/browser-restore.html" || fail "恢复实例浏览器未执行固定版包内 JS"
echo "PASS 恢复实例浏览器运行同一固定版包内 JS" | tee -a "$EVIDENCE/browser.log"

# ---------- 7. 证据归档与清理 ----------
log "归档证据"
EVID_DIR="$REPO/docs/verification/intranet-acceptance-$DATE"
mkdir -p "$EVID_DIR"
rm -f "$EVID_DIR"/* 2>/dev/null || true
for f in "$EVIDENCE"/*; do
  base="$(basename "$f")"
  case "$base" in
    state.json) continue ;;
  esac
  if [[ -f "$f" ]]; then cp "$f" "$EVID_DIR/"; fi
done
cp "$RUN/compose.acceptance.yml" "$EVID_DIR/compose.acceptance.yml"
cat >"$EVID_DIR/README.txt" <<EOF
雅集内网首版验收证据（$(date -u +%Y-%m-%dT%H:%M:%SZ)）
发行包：$(basename "$PKG_TARBALL")
发行版本：$VERSION
架构：$ARCH
compose 项目：$PROJECT / $RESTORE_PROJECT
网络：internal=true；服务端与验收端公网 BLOCKED，内网 DNS/CA/Gitea/oiam 可达。
测试 Gitea commit：$COMMIT
说明：本目录不含目录密码、管理员密码、Cookie、Bearer 或备份数据；state.json 已排除。
平台账号为合成验收成员；首次公开审批保持 pending，未冒充可信批准。
EOF

if [[ "${YAJI_ACCEPTANCE_KEEP:-0}" != "1" ]]; then
  log "清理专用验收项目（仅 $PROJECT / ${RESTORE_PROJECT}）"
  "$YAJI_ACCEPTANCE_SSO" down "$RESTORE_PROJECT" "$RUN/sessions"
  "$YAJI_ACCEPTANCE_SSO" down "$PROJECT" "$RUN/sessions"
  compose_restore down -v >/dev/null 2>&1 || true
  compose_accept down -v >/dev/null 2>&1 || true
  rm -f "$RUN/yaji.env" "$RUN/restore.env" "$EVIDENCE/state.json"
  rm -rf "$RUN"
fi

log "验收完成"
echo "证据：$EVID_DIR"
echo "发行包：$PKG_TARBALL"
echo "查看 PASS/FAIL：$EVID_DIR/core.log、offline.log、badca.log、restore-verify.log、browser.log"
