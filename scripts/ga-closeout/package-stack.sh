#!/usr/bin/env bash
# =============================================================================
# GA 收口：实际解包发行镜像的隔离验收栈（内网范围）
#
# 目的：把 `dist/yaji-release-<version>-<arch>` **解包后的实际镜像**安装到独立
# compose project，再在前端之前加真实 TLS edge，供 AR 门槛与双真实客户端验证。
# 与 ga-isolated-stack.sh 的区别：后者从当前工作树 go build；本脚本只用发行包
# images.tar.gz 里的 image ID（启动前用 images.manifest.tsv 核对），不构建。
#
# 用法：
#   bash scripts/ga-closeout/package-stack.sh up \
#        --package dist/yaji-release-0.2.0-rc2.20261203-arm64 [--run-id ID] [--project P]
#   bash scripts/ga-closeout/package-stack.sh status --state <state.env>
#   bash scripts/ga-closeout/package-stack.sh smoke  --state <state.env>
#   bash scripts/ga-closeout/package-stack.sh clients --state <state.env> [--client cc|codex|both]
#   bash scripts/ga-closeout/package-stack.sh down   --state <state.env>
#
# 隔离保证：
#   - 独立 compose project（前缀 yaji-gapkg-）、随机回环端口、独立卷/库/桶；
#   - 拒绝 project=yaji / yaji-ga，拒绝共享端口；不触碰生产容器与数据；
#   - 随机 DB/S3/Session/dev 密码只写 /tmp 运行目录（chmod 700/600）；
#     证据只记录脱敏摘要与公开证书 SHA。
#   - TLS edge 为验收夹具（自签 CA，仅 127.0.0.1/localhost 回环），不是生产证书。
#
# 退出码：0 成功；1 校验/运行失败；2 前置或隔离拒绝；3 安装/启动失败。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT" || exit 2

EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-ga-closeout"
RUNTIME_ROOT="${TMPDIR:-/tmp}/yaji-ga-closeout"
FORBIDDEN_PROJECTS=(yaji yaji-ga)
FORBIDDEN_PORTS=(18080 18081 18088 55432 59000 59001 13000)
EDGE_IMAGE="${GA_CLOSEOUT_EDGE_IMAGE:-nginx:alpine}"

CMD="${1:-}"
[[ $# -gt 0 ]] && shift || true
PACKAGE=""
PROJECT=""
RUN_ID=""
STATE_IN=""
CLIENT="both"
KEEP=0
ENV_EXTRAS=()

usage() { sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; }
die() { printf 'FAIL  %s\n' "$*" >&2; exit 2; }
fail() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
rand_hex() { python3 -c 'import secrets;print(secrets.token_hex(4))'; }
rand_secret() { python3 -c 'import secrets;print(secrets.token_urlsafe(24))'; }
free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}
sha_of() { shasum -a 256 "$1" | awk '{print $1}'; }
file_size() { stat -f%z "$1" 2>/dev/null || stat -c%s "$1"; }
state_get() { sed -n "s/^$2=//p" "$1" 2>/dev/null | head -1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --package) PACKAGE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --run-id) RUN_ID="$2"; shift 2 ;;
    --state) STATE_IN="$2"; shift 2 ;;
    --client) CLIENT="$2"; shift 2 ;;
    --env-extra) ENV_EXTRAS+=("$2"); shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数：$1" ;;
  esac
done

case "$CMD" in up|down|status|smoke|clients) : ;; *) usage >&2; exit 4 ;; esac
[[ "$CLIENT" == "both" || "$CLIENT" == "cc" || "$CLIENT" == "codex" ]] || die "--client 只能是 both/cc/codex"

# ---------------------------------------------------------------------------
# 公共：解析 state.env
# ---------------------------------------------------------------------------
load_state() {
  [[ -n "$STATE_IN" && -f "$STATE_IN" ]] || die "需要 --state <state.env>（由 up 输出）"
  # shellcheck disable=SC1090
  set -a; . "$STATE_IN"; set +a
  [[ -n "${GA_PROJECT:-}" && -n "${GA_BASE_URL:-}" ]] || die "state 缺少 GA_PROJECT/GA_BASE_URL"
}

# ---------------------------------------------------------------------------
# up
# ---------------------------------------------------------------------------
cmd_up() {
  [[ -n "$PACKAGE" ]] || die "up 需要 --package <解包目录>"
  PACKAGE="$(cd "$PACKAGE" && pwd)"
  [[ -f "$PACKAGE/VERSION" && -f "$PACKAGE/docker-compose.yml" && -f "$PACKAGE/install.sh" ]] \
    || die "不是完整发行包目录：$PACKAGE"
  local version arch
  version="$(sed -n 's/^version=//p' "$PACKAGE/VERSION" | tail -1)"
  arch="$(sed -n 's/^arch=//p' "$PACKAGE/VERSION" | tail -1)"
  [[ -n "$version" && "$arch" == "linux/arm64" ]] || die "发行包 VERSION 非法（version=${version:-} arch=${arch:-}）"
  docker info >/dev/null 2>&1 || die "docker daemon 不可用"

  [[ -n "$PROJECT" ]] || PROJECT="yaji-gapkg-$(rand_hex)"
  local p
  for p in "${FORBIDDEN_PROJECTS[@]}"; do
    [[ "$PROJECT" == "$p" ]] && die "拒绝使用共享 project：$PROJECT"
  done
  [[ "$PROJECT" =~ ^[A-Za-z0-9_.-]+$ ]] || die "project 名非法：$PROJECT"
  docker ps -a --format '{{.Names}}' | grep -q "^${PROJECT}-" && die "project 已存在容器：${PROJECT}（先 down 或换名）"

  [[ -n "$RUN_ID" ]] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$(rand_hex)"
  local evid="$EVID_ROOT/$RUN_ID"
  [[ -e "$evid" ]] && die "证据目录已存在，拒绝复用：$evid"
  mkdir -p "$evid/logs" || fail "无法创建证据目录"
  local rt="$RUNTIME_ROOT/$PROJECT"
  mkdir -p "$rt" && chmod 700 "$rt" || fail "无法创建运行目录"
  local envf="$rt/yaji.env" overlay="$rt/overlay.yml"
  local secretf="$rt/secrets.env"
  : >"$secretf"; chmod 600 "$secretf"

  # 端口：全部回环随机；避开共享端口。
  local web_port preview_port debug_port tls_port preview_tls_port
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    web_port="$(free_port)"; preview_port="$(free_port)"; debug_port="$(free_port)"
    tls_port="$(free_port)"; preview_tls_port="$(free_port)"
    local clash=0 q
    for q in "$web_port" "$preview_port" "$debug_port" "$tls_port" "$preview_tls_port"; do
      for p in "${FORBIDDEN_PORTS[@]}"; do [[ "$q" == "$p" ]] && clash=1; done
    done
    [[ "$(printf '%s\n' "$web_port" "$preview_port" "$debug_port" "$tls_port" "$preview_tls_port" | sort -u | wc -l | tr -d ' ')" == "5" ]] || clash=1
    [[ "$clash" == "0" ]] && break
  done
  [[ "$clash" == "0" ]] || fail "无法分配不冲突端口"

  local db_pass s3_ak s3_sk sess devpass
  db_pass="$(rand_secret)"; s3_ak="gapkg$(rand_hex)"; s3_sk="$(rand_secret)"
  sess="$(rand_secret)"; devpass="$(rand_secret)"
  {
    echo "GA_DB_PASSWORD=$db_pass"
    echo "GA_S3_ACCESS_KEY=$s3_ak"
    echo "GA_S3_SECRET_KEY=$s3_sk"
    echo "GA_SESSION_SECRET=$sess"
    echo "GA_DEV_PASSWORD=$devpass"
  } >"$secretf"; chmod 600 "$secretf"
  # shellcheck disable=SC1090
  set -a; . "$secretf"; set +a

  local origin="https://127.0.0.1:$tls_port"
  local preview_origin="https://localhost:$preview_tls_port"

  cat >"$envf" <<EOF
YAJI_DB_PASSWORD=$db_pass
YAJI_S3_ACCESS_KEY=$s3_ak
YAJI_S3_SECRET_KEY=$s3_sk
YAJI_SESSION_SECRET=$sess
YAJI_PUBLIC_ORIGIN=$origin
YAJI_PREVIEW_BASE_URL=$preview_origin
YAJI_COOKIE_SECURE=true
YAJI_ALLOW_INSECURE_PUBLIC_HTTP=false
YAJI_RELEASE_VERSION=$version
YAJI_COMPOSE_PROJECT=$PROJECT
YAJI_INSTANCE_ID=$PROJECT
YAJI_MODE=intranet
YAJI_REGISTRATION_ENABLED=true
YAJI_PREVIEW_ENABLED=true
YAJI_WEB_PORT=$web_port
YAJI_PREVIEW_PORT=$preview_port
YAJI_APP_DEBUG_PORT=$debug_port
YAJI_LOG_FORMAT=text
YAJI_LOG_LEVEL=info
YAJI_UPLOAD_PUT_GRANT_ENABLED=true
YAJI_DEV_PASSWORD=$devpass
EOF
  local extra
  for extra in "${ENV_EXTRAS[@]:-}"; do
    [[ -n "$extra" ]] && printf '%s\n' "$extra" >>"$envf"
  done
  chmod 600 "$envf"

  # overlay：只在既有 app 服务上打开隔离样例数据（不新增服务/不改镜像）。
  cat >"$overlay" <<'YAML'
services:
  app:
    environment:
      YAJI_DEV_SEED: "true"
      YAJI_DEV_PASSWORD: "${YAJI_DEV_PASSWORD}"
YAML

  # 证书：自签 CA + 服务器证书（SAN 127.0.0.1 / localhost），只在运行目录。
  local certs="$rt/certs"; mkdir -p "$certs" && chmod 700 "$certs"
  openssl req -x509 -newkey rsa:2048 -nodes -days 3 -sha256 \
    -keyout "$certs/ca.key" -out "$certs/ca.crt" \
    -subj "/CN=Yaji GA Closeout Isolated CA" >"$evid/logs/openssl-ca.log" 2>&1 \
    || fail "生成自签 CA 失败"
  openssl req -newkey rsa:2048 -nodes \
    -keyout "$certs/server.key" -out "$certs/server.csr" \
    -subj "/CN=127.0.0.1" >"$evid/logs/openssl-server.log" 2>&1 \
    || fail "生成服务器 CSR 失败"
  cat >"$certs/server.ext" <<'EOF'
subjectAltName=IP:127.0.0.1,DNS:localhost
extendedKeyUsage=serverAuth
keyUsage=digitalSignature,keyEncipherment
EOF
  openssl x509 -req -in "$certs/server.csr" -CA "$certs/ca.crt" -CAkey "$certs/ca.key" \
    -CAcreateserial -days 3 -sha256 -extfile "$certs/server.ext" \
    -out "$certs/server.crt" >>"$evid/logs/openssl-server.log" 2>&1 \
    || fail "签发服务器证书失败"

  # edge nginx：真实 TLS 终止 → 解包镜像的 frontend 容器（宿主回环端口）。
  local edge_conf="$rt/edge.conf"
  cat >"$edge_conf" <<EOF
log_format yaji_edge_safe '\$request_method \$uri \$server_protocol \$status \$body_bytes_sent request_time=\$request_time request_id=\$request_id';
upstream yaji_pkg_frontend { server host.docker.internal:$web_port; keepalive 16; }
server {
    listen 8443 ssl;
    server_name _;
    ssl_certificate     /etc/nginx/tls/server.crt;
    ssl_certificate_key /etc/nginx/tls/server.key;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers HIGH:!aNULL:!MD5:!3DES;
    ssl_session_cache shared:YAJI_GACLOSE:10m;
    ssl_session_timeout 10m;
    server_tokens off;
    client_header_timeout 10s;
    client_body_timeout 30s;
    keepalive_timeout 30s;
    client_max_body_size 12m;
    access_log /dev/stdout yaji_edge_safe;
    error_log stderr crit;
    add_header X-Yaji-Tls-Edge "1" always;
    location = /healthz {
        proxy_pass http://yaji_pkg_frontend;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host \$http_host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host \$http_host;
        proxy_read_timeout 10s;
        proxy_send_timeout 10s;
    }
    location = /mcp {
        client_max_body_size 2m;
        proxy_pass http://yaji_pkg_frontend;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host \$http_host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host \$http_host;
        proxy_request_buffering off;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
    location ~ ^/api/transfers/ingress/[^/]+/parts/[0-9]+\$ {
        client_max_body_size 10m;
        proxy_pass http://yaji_pkg_frontend;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host \$http_host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host \$http_host;
        proxy_request_buffering off;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
    location ~ ^/api/transfers/ingress/[^/]+\$ {
        client_max_body_size 100m;
        proxy_pass http://yaji_pkg_frontend;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host \$http_host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host \$http_host;
        proxy_request_buffering off;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
    location / {
        proxy_pass http://yaji_pkg_frontend;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host \$http_host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-Host \$http_host;
        proxy_read_timeout 120s;
        proxy_send_timeout 120s;
    }
}
EOF
  local preview_conf="$rt/preview-edge.conf"
  sed "s|upstream yaji_pkg_frontend { server host.docker.internal:$web_port; keepalive 16; }|upstream yaji_pkg_frontend { server host.docker.internal:$preview_port; keepalive 16; }|" \
    "$edge_conf" >"$preview_conf" || fail "生成预览 edge 配置失败"
  mkdir -p "$rt/edge-conf.d" "$rt/preview-conf.d"
  mv "$edge_conf" "$rt/edge-conf.d/default.conf"
  mv "$preview_conf" "$rt/preview-conf.d/default.conf"

  local edge_name="${PROJECT}-edge" preview_edge_name="${PROJECT}-preview-edge"
  docker rm -f "$edge_name" "$preview_edge_name" >/dev/null 2>&1 || true
  docker run -d --name "$edge_name" --label "yaji.ga-closeout=$PROJECT" \
    --add-host=host.docker.internal:host-gateway \
    -p "127.0.0.1:$tls_port:8443" \
    -v "$rt/edge-conf.d/default.conf:/etc/nginx/conf.d/default.conf:ro" \
    -v "$certs:/etc/nginx/tls:ro" "$EDGE_IMAGE" >"$evid/logs/edge-up.log" 2>&1 \
    || fail "启动 TLS edge 失败（见 $evid/logs/edge-up.log）"
  docker run -d --name "$preview_edge_name" --label "yaji.ga-closeout=$PROJECT" \
    --add-host=host.docker.internal:host-gateway \
    -p "127.0.0.1:$preview_tls_port:8443" \
    -v "$rt/preview-conf.d/default.conf:/etc/nginx/conf.d/default.conf:ro" \
    -v "$certs:/etc/nginx/tls:ro" "$EDGE_IMAGE" >"$evid/logs/preview-edge-up.log" 2>&1 \
    || fail "启动预览 TLS edge 失败（见 $evid/logs/preview-edge-up.log）"

  # 先写 state（便于失败时清理）；随后安装发行包。
  local state="$rt/state.env"
  cat >"$state" <<EOF
GA_PROJECT=$PROJECT
GA_PACKAGE_DIR=$PACKAGE
GA_PACKAGE_VERSION=$version
GA_PACKAGE_ARCH=$arch
GA_RUN_ID=$RUN_ID
GA_EVIDENCE_DIR=$evid
GA_RUNTIME_DIR=$rt
GA_BASE_URL=$origin
GA_TLS_ORIGIN=$origin
GA_HTTP_BASE_URL=http://127.0.0.1:$web_port
GA_APP_DEBUG_URL=http://127.0.0.1:$debug_port
GA_APP_PORT=$debug_port
GA_PREVIEW_URL=$preview_origin
GA_PREVIEW_HTTP_URL=http://127.0.0.1:$preview_port
GA_DEV_PASSWORD=$devpass
GA_INSTANCE_ID=$PROJECT
GA_COMPOSE_PROJECT=$PROJECT
GA_COMPOSE_FILE=$PACKAGE/docker-compose.yml
GA_COMPOSE_ENV=$envf
GA_OVERLAY=$overlay
GA_WEB_PORT=$web_port
GA_PREVIEW_PORT=$preview_port
GA_APP_DEBUG_PORT=$debug_port
GA_TLS_PORT=$tls_port
GA_PREVIEW_TLS_PORT=$preview_tls_port
GA_CA_CERT=$certs/ca.crt
GA_SERVER_CERT=$certs/server.crt
GA_EDGE_CONTAINER=$edge_name
GA_PREVIEW_EDGE_CONTAINER=$preview_edge_name
GA_YAJID_LOG=$evid/logs/app.log
EOF
  chmod 600 "$state"
  CURRENT_STATE="$state"
  echo "STATE_FILE=$state" | tee "$evid/state-file.txt"

  # 镜像：按 manifest 核对，必要时 docker load。
  local need_load=0 line ref id
  while IFS=$'\t' read -r ref id rest; do
    [[ -z "$ref" || "$ref" == \#* ]] && continue
    ref="${ref% }"
    if ! docker image inspect "$ref" >/dev/null 2>&1; then need_load=1; break; fi
    local actual
    actual="$(docker image inspect "$ref" --format '{{.Id}}')"
    [[ "${actual#sha256:}" == "${id#sha256:}" ]] || need_load=1
  done <"$PACKAGE/images.manifest.tsv"
  if [[ "$need_load" == "1" ]]; then
    say "docker load 发行包镜像（$PACKAGE/images.tar.gz）"
    docker load -i "$PACKAGE/images.tar.gz" >"$evid/logs/docker-load.log" 2>&1 \
      || fail "docker load 失败（见 $evid/logs/docker-load.log）"
  else
    echo "images already loaded and match manifest" >"$evid/logs/docker-load.log"
  fi
  # 复核 manifest image ID 与本地实际一致。
  while IFS=$'\t' read -r ref id rest; do
    [[ -z "$ref" || "$ref" == \#* ]] && continue
    local actual
    actual="$(docker image inspect "$ref" --format '{{.Id}}')"
    [[ "${actual#sha256:}" == "${id#sha256:}" ]] || fail "镜像 ${ref} ID 与清单不一致：want=$id got=$actual"
  done <"$PACKAGE/images.manifest.tsv"

  say "安装发行包到隔离 project ${PROJECT}（版本 ${version}）"
  if ! bash "$PACKAGE/install.sh" --env "$envf" --project "$PROJECT" --overlay "$overlay" \
      >"$evid/logs/install.log" 2>&1; then
    tail -40 "$evid/logs/install.log" >&2 || true
    fail "发行包安装失败（见 $evid/logs/install.log）"
  fi

  # 等待 TLS 入口健康（edge → frontend → app → PG/S3）。
  local code="" tries
  for tries in $(seq 1 180); do
    code="$(curl -sS --cacert "$certs/ca.crt" -o /dev/null -w '%{http_code}' --max-time 3 "$origin/healthz" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && break
    sleep 1
  done
  [[ "$code" == "200" ]] || fail "TLS 入口 healthz 未就绪（last=${code}）"

  # 迁移 head / 容器 identity。
  local head="" pgc="${PROJECT}-postgres-1"
  for tries in $(seq 1 60); do
    head="$(docker exec "$pgc" psql -U yaji -d yaji -tAc 'select coalesce(max(version),0) from schema_migrations' 2>/dev/null | tr -d '[:space:]')"
    [[ "$head" =~ ^[0-9]+$ ]] && break
    sleep 1
  done
  [[ "$head" =~ ^[0-9]+$ ]] || fail "读取迁移 head 失败"
  local pg_host_port
  pg_host_port="$(docker port "$pgc" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  echo "GA_MIGRATION_HEAD=$head" >>"$state"
  echo "GA_PG_CONTAINER=$pgc" >>"$state"
  echo "GA_DATABASE_URL=postgres://yaji:${db_pass}@127.0.0.1:${pg_host_port:-0}/yaji?sslmode=disable" >>"$state"
  # 例：GA_YAJID_LOG 指向本脚本从 app 容器导出的日志文件（clients/smoke 会刷新）。

  # 包/镜像/环境证据（脱敏）。
  local archive="$PACKAGE/../$(basename "$PACKAGE").tar.gz"
  local archive_sha="not-present" archive_size="0"
  if [[ -f "$archive" ]]; then archive_sha="$(sha_of "$archive")"; archive_size="$(file_size "$archive")"; fi
  {
    echo "runId=$RUN_ID"
    echo "createdAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "scope=intranet (public GA out of scope: no authorized non-prod domain/cert)"
    echo "packageDir=$PACKAGE"
    echo "packageVersion=$version"
    echo "packageArch=$arch"
    echo "packageArchive=$archive"
    echo "packageArchiveSha256=$archive_sha"
    echo "packageArchiveSizeBytes=$archive_size"
    echo "gitCommitAtBuild=$(sed -n 's/^git_commit=//p' "$PACKAGE/VERSION" | tail -1)"
    echo "gitDirtyAtBuild=$(sed -n 's/^git_dirty=//p' "$PACKAGE/VERSION" | tail -1)"
    echo "composeProject=$PROJECT"
    echo "instanceId=$PROJECT"
    echo "migrationHead=$head"
    echo "publicOrigin=$origin"
    echo "previewOrigin=$preview_origin"
    echo "tlsTermination=edge nginx (isolated self-signed CA) -> release frontend container -> yajid"
    echo "tlsProtocols=TLSv1.2,TLSv1.3"
    echo "caSha256=$(openssl x509 -in "$certs/ca.crt" -outform DER | shasum -a 256 | awk '{print $1}')"
    echo "serverCertSha256=$(openssl x509 -in "$certs/server.crt" -outform DER | shasum -a 256 | awk '{print $1}')"
    echo "edgeImage=$(docker image inspect "$EDGE_IMAGE" --format '{{.Id}}' 2>/dev/null)"
    echo "edgeContainer=$edge_name port=127.0.0.1:$tls_port->8443"
    echo "devSeed=true (synthetic isolated data only)"
    echo "uploadPutGrantEnabled=true"
    echo "logFormat=text"
    echo "imagesManifestBegin"
    cat "$PACKAGE/images.manifest.tsv" | grep -v '^#' | sed 's/^/  /'
    echo "imagesManifestEnd"
    echo "runningImagesBegin"
    for svc in app frontend postgres rustfs; do
      local cid image_id repo_digest
      cid="$(docker inspect -f '{{.Image}}' "${PROJECT}-${svc}-1" 2>/dev/null || true)"
      image_id="$(docker image inspect "${PROJECT}-${svc}-1" 2>/dev/null --format '{{.Id}}' || true)"
      [[ -n "$cid" ]] && image_id="$cid"
      echo "  ${svc}: imageId=${image_id:-missing}"
    done
    echo "runningImagesEnd"
  } >"$evid/package-identity.txt"
  chmod 600 "$evid/package-identity.txt" 2>/dev/null || true

  curl -sS --cacert "$certs/ca.crt" -D "$evid/logs/health-headers.txt" -o /dev/null "$origin/healthz" || true

  # 代理/镜像/缓存配置证据（不含秘密）：edge 配置、frontend 容器内渲染后的 nginx 配置、
  # compose 镜像与端口清单、脱敏后的 env 键摘要。
  mkdir -p "$evid/config"
  cp -f "$rt/edge-conf.d/default.conf" "$evid/config/tls-edge.conf" 2>/dev/null || true
  cp -f "$rt/preview-conf.d/default.conf" "$evid/config/tls-preview-edge.conf" 2>/dev/null || true
  docker exec "${PROJECT}-frontend-1" cat /etc/nginx/conf.d/default.conf >"$evid/config/frontend-nginx.conf" 2>/dev/null || true
  docker exec "${PROJECT}-frontend-1" sh -c 'ls -l /etc/nginx/conf.d/ 2>/dev/null' >"$evid/config/frontend-nginx-files.txt" 2>/dev/null || true
  docker compose --env-file "$envf" -p "$PROJECT" -f "$PACKAGE/docker-compose.yml" -f "$overlay" config --images >"$evid/config/compose-images.txt" 2>/dev/null || true
  docker compose --env-file "$envf" -p "$PROJECT" -f "$PACKAGE/docker-compose.yml" -f "$overlay" config --format json 2>/dev/null \
    | python3 -c 'import json,sys
cfg=json.load(sys.stdin)
rp={}
for name,svc in (cfg.get("services") or {}).items():
    rp[name]={"image":svc.get("image"),"ports":svc.get("ports"),"healthcheck":bool(svc.get("healthcheck"))}
print(json.dumps(rp,ensure_ascii=False,indent=2))' >"$evid/config/compose-services.json" 2>/dev/null || true
  python3 - "$envf" "$evid/config/env-keys.txt" <<'PYENV'
import sys
keys=[]
for line in open(sys.argv[1],encoding="utf-8"):
    line=line.strip()
    if not line or line.startswith("#") or "=" not in line: continue
    k=line.split("=",1)[0]
    keys.append(k)
open(sys.argv[2],"w",encoding="utf-8").write("\n".join(sorted(set(keys))) + "\n")
PYENV
  say "隔离包栈已就绪：origin=$origin project=$PROJECT head=$head"
  echo "STATE_FILE=$state"
  return 0
}

# ---------------------------------------------------------------------------
# down
# ---------------------------------------------------------------------------
cmd_down() {
  load_state
  local failed=0
  say "清理 TLS edge 与发行包 project ${GA_PROJECT}"
  docker rm -f "${GA_EDGE_CONTAINER:-}" "${GA_PREVIEW_EDGE_CONTAINER:-}" >/dev/null 2>&1 || failed=$((failed + 1))
  if [[ -f "${GA_COMPOSE_FILE:-}" && -f "${GA_COMPOSE_ENV:-}" ]]; then
    docker compose --env-file "$GA_COMPOSE_ENV" -p "$GA_PROJECT" -f "$GA_COMPOSE_FILE" \
      down -v --remove-orphans >>"${GA_EVIDENCE_DIR:-/tmp}/logs/down.log" 2>&1 || failed=$((failed + 1))
  fi
  local left
  left="$(docker ps -a --filter "label=yaji.ga-closeout=$GA_PROJECT" --format '{{.Names}}' | wc -l | tr -d ' ')"
  local vols
  vols="$(docker volume ls --filter "label=com.docker.compose.project=$GA_PROJECT" --format '{{.Name}}' | wc -l | tr -d ' ')"
  local conts
  conts="$(docker ps -a --filter "label=com.docker.compose.project=$GA_PROJECT" --format '{{.Names}}' | wc -l | tr -d ' ')"
  {
    echo "cleanupAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "edgeContainersLeft=$left"
    echo "composeContainersLeft=$conts"
    echo "composeVolumesLeft=$vols"
    echo "cleanupResult=$([[ "$left" == "0" && "$conts" == "0" && "$vols" == "0" ]] && echo PASS || echo FAIL)"
  } >"${GA_EVIDENCE_DIR:-/tmp}/cleanup.txt"
  [[ "$left" == "0" && "$conts" == "0" && "$vols" == "0" ]] || failed=$((failed + 1))
  # 运行目录含秘密/私钥：清理。
  [[ -n "${GA_RUNTIME_DIR:-}" && -d "$GA_RUNTIME_DIR" ]] && rm -rf "$GA_RUNTIME_DIR"
  if [[ "$failed" -eq 0 ]]; then echo "CLEANUP_RESULT=PASS"; return 0; fi
  echo "CLEANUP_RESULT=FAIL"
  return 1
}

# ---------------------------------------------------------------------------
# status / smoke
# ---------------------------------------------------------------------------
cmd_status() {
  load_state
  echo "project=$GA_PROJECT"
  echo "origin=$GA_BASE_URL"
  echo "package=$GA_PACKAGE_VERSION"
  echo "head=${GA_MIGRATION_HEAD:-unknown}"
  echo "healthz=$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 3 "$GA_BASE_URL/healthz" 2>/dev/null || echo 000)"
  echo "stateFile=$STATE_IN"
}

cmd_smoke() {
  load_state
  local ev="$GA_EVIDENCE_DIR"
  local ca="$GA_CA_CERT"
  local out="$ev/smoke"
  mkdir -p "$out"
  : >"$out/checks.tsv"
  local failed=0
  check() { local id="$1" ok="$2" detail="$3"; printf '%s\t%s\t%s\n' "$id" "$([[ "$ok" == "1" ]] && echo PASS || echo FAIL)" "$detail" >>"$out/checks.tsv"; [[ "$ok" == "1" ]] || failed=$((failed + 1)); }

  echo | openssl s_client -connect "127.0.0.1:${GA_TLS_PORT}" -servername 127.0.0.1 -CAfile "$ca" -brief >"$out/tls-handshake.txt" 2>&1
  check "TLS-HANDSHAKE" "$([[ $? -eq 0 ]] && echo 1 || echo 0)" "openssl s_client -brief"
  local ver
  ver="$(grep -o 'Protocol version: [^ ]*' "$out/tls-handshake.txt" 2>/dev/null | head -1 || true)"
  check "TLS-VERSION" "$([[ "$ver" == *TLSv1.3* || "$ver" == *TLSv1.2* ]] && echo 1 || echo 0)" "$ver"

  local hdr="$out/healthz.headers.txt" body="$out/healthz.body.json"
  curl -sS --cacert "$ca" -D "$hdr" -o "$body" "$GA_BASE_URL/healthz" || true
  local st
  st="$(awk 'NR==1{print $2}' "$hdr" 2>/dev/null)"
  check "HEALTHZ-200" "$([[ "$st" == "200" ]] && echo 1 || echo 0)" "status=$st"
  check "HEALTHZ-INSTANCE" "$(grep -q "\"instance\":\"$GA_INSTANCE_ID\"" "$body" 2>/dev/null && echo 1 || echo 0)" "instance=$GA_INSTANCE_ID"

  local mcp_hdr="$out/mcp-unauth.headers.txt"
  curl -sS --cacert "$ca" -o /dev/null -D "$mcp_hdr" -X POST "$GA_BASE_URL/mcp" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"ga-smoke","version":"1"}}}' || true
  local mcp_st
  mcp_st="$(awk 'NR==1{print $2}' "$mcp_hdr" 2>/dev/null)"
  check "MCP-401" "$([[ "$mcp_st" == "401" ]] && echo 1 || echo 0)" "status=$mcp_st"
  check "MCP-RESOURCE-METADATA" "$(grep -qi 'resource_metadata=' "$mcp_hdr" && echo 1 || echo 0)" "WWW-Authenticate resource_metadata"
  check "MCP-EDGE-HEADER" "$(grep -qi 'X-Yaji-Tls-Edge: 1' "$mcp_hdr" && echo 1 || echo 0)" "request traversed edge"

  local pr="$out/oauth-protected-resource-mcp.json" pr_st
  pr_st="$(curl -sS --cacert "$ca" -o "$pr" -w '%{http_code}' "$GA_BASE_URL/.well-known/oauth-protected-resource/mcp" 2>/dev/null || true)"
  check "OAUTH-RESOURCE-META" "$([[ "$pr_st" == "200" ]] && echo 1 || echo 0)" "status=$pr_st"
  check "OAUTH-RESOURCE-URL" "$(grep -q "\"resource\":\"$GA_BASE_URL/mcp\"" "$pr" 2>/dev/null && echo 1 || echo 0)" "resource=$GA_BASE_URL/mcp"

  # 匿名对象桶访问：包栈只发布回环端口；RustFS 端口未发布，宿主机不可直连。
  if docker port "${GA_PROJECT}-rustfs-1" 9000/tcp >/dev/null 2>&1; then
    check "RUSTFS-NOT-PUBLISHED" 0 "rustfs 端口被发布到宿主机"
  else
    check "RUSTFS-NOT-PUBLISHED" 1 "no host port for rustfs"
  fi

  # 匿名 dist：登录页可用、未登录访问包 API 受策略约束。
  local anon_st
  anon_st="$(curl -sS --cacert "$ca" -o /dev/null -w '%{http_code}' "$GA_BASE_URL/api/packages/__none__" 2>/dev/null || true)"
  check "ANON-PKG-DENIED" "$([[ "$anon_st" == "401" || "$anon_st" == "404" ]] && echo 1 || echo 0)" "status=$anon_st"

  local result="PASS"
  [[ "$failed" -eq 0 ]] || result="FAIL"
  printf 'result=%s\npass=%s\nfail=%s\n' "$result" \
    "$(grep -c $'\tPASS\t' "$out/checks.tsv" || true)" "$failed" >"$out/result.txt"
  say "smoke 结果：${result}（checks 见 $out/checks.tsv）"
  [[ "$result" == "PASS" ]]
}

# ---------------------------------------------------------------------------
# clients
# ---------------------------------------------------------------------------
prepare_codex_home() {
  local home="$1" origin="$2"
  mkdir -p "$home"
  python3 - "$HOME/.codex/config.toml" "$home/config.toml" "$origin" <<'PY'
import os, re, sys
src_path, dst_path, origin = sys.argv[1], sys.argv[2], sys.argv[3]
if not os.path.exists(src_path):
    raise SystemExit("缺少 ~/.codex/config.toml（需要本机模型配置）")
lines = []
skip = False
for line in open(src_path, encoding="utf-8"):
    stripped = line.strip()
    if re.match(r"^\[mcp_servers", stripped):
        skip = True
        continue
    if skip and stripped.startswith("[") and not re.match(r"^\[mcp_servers", stripped):
        skip = False
    if skip:
        continue
    if re.match(r"^(network_access|windows_wsl_setup_acknowledged)\s*=", stripped):
        continue
    lines.append(line.rstrip("\n"))
text = "\n".join(lines).rstrip() + "\n"
with open(dst_path, "w", encoding="utf-8") as fh:
    fh.write(text)
    fh.write('\n[mcp_servers.yaji]\nurl = "%s/mcp"\n' % origin)
PY
}

render_prompt_tls() {
  local client="$1" workdir="$2" title="$3" out="$4"
  E2E_CLIENT="$client" E2E_BASE_URL="$GA_BASE_URL" E2E_OWNER="linjian" \
  E2E_WORKDIR="$workdir" E2E_TITLE="$title" python3 - "$ROOT/scripts/agent-client-e2e/prompt.md" "$out" <<'PY'
import os, sys
tpl = open(sys.argv[1], encoding="utf-8").read()
client = os.environ["E2E_CLIENT"]
if client == "cc":
    note = "在 Claude Code 中，MCP 工具名为 `mcp__yaji__<工具名>`（例如 `mcp__yaji__yaji_whoami`）。"
else:
    note = "在 Codex 中，MCP 工具由 server `yaji` 暴露（例如工具名 `yaji_whoami`），直接按工具名调用。"
names = ("yaji_whoami / yaji_create_work / yaji_create_upload / yaji_issue_upload_grant / "
         "yaji_complete_upload / yaji_create_version / yaji_publish_version / "
         "yaji_set_work_visibility / yaji_resolve_package / yaji_create_issue / "
         "yaji_manage_issue / yaji_get_issue")
subs = {
    "__CLIENT__": client,
    "__BASE_URL__": os.environ["E2E_BASE_URL"],
    "__OWNER__": os.environ["E2E_OWNER"],
    "__WORKDIR__": os.environ["E2E_WORKDIR"],
    "__WORK_TITLE_V1__": os.environ["E2E_TITLE"],
    "__TOOL_CALL_NOTE__": note,
    "__TOOL_NAMES__": names,
}
for k, v in subs.items():
    tpl = tpl.replace(k, v)
tls_note = """

## TLS 环境（本实例强制，GA 收口夹具追加）

- 本实例 canonical origin 为 `__BASE_URL__`（**https**，隔离自签 CA）。
- 当前进程环境已注入 CA 信任变量：`SSL_CERT_FILE`、`NODE_EXTRA_CA_CERTS`、
  `CODEX_CA_CERTIFICATE`、`CURL_CA_BUNDLE`（均指向本夹具的 CA 证书）。
- Bash 里的 `curl` 直接继承 `CURL_CA_BUNDLE`，按正常命令请求即可；**禁止**使用
  `-k`/`--insecure` 关闭证书校验，**禁止**改用 http 或直连其它端口。
- 若 curl 报证书错误，先检查 `CURL_CA_BUNDLE` 是否继承成功（`echo $CURL_CA_BUNDLE`），
  不要绕过校验。
"""
tls_note = tls_note.replace("__BASE_URL__", os.environ["E2E_BASE_URL"])
tpl = tpl + tls_note
open(sys.argv[2], "w", encoding="utf-8").write(tpl)
PY
}

cmd_clients() {
  load_state
  [[ -x "${E2E_CLAUDE_BIN:-$HOME/.local/bin/claude}" ]] || true
  local CLAUDE_BIN="${E2E_CLAUDE_BIN:-$HOME/.local/bin/claude}"
  local CODEX_BIN="${E2E_CODEX_BIN:-$HOME/.nvm/versions/node/v24.19.0/bin/codex}"
  [[ -x "$CLAUDE_BIN" ]] || fail "缺少 claude：$CLAUDE_BIN"
  [[ -x "$CODEX_BIN" ]] || fail "缺少 codex：$CODEX_BIN"
  local stamp; stamp="$(date +%Y%m%dT%H%M%S)"
  local work_root="${GA_CLOSEOUT_CLIENT_WORK_ROOT:-/tmp/yaji-ga-closeout-clients-${stamp}}"
  mkdir -p "$work_root"
  local ca="$GA_CA_CERT"
  export SSL_CERT_FILE="$ca" NODE_EXTRA_CA_CERTS="$ca" CODEX_CA_CERTIFICATE="$ca" \
    CURL_CA_BUNDLE="$ca" REQUESTS_CA_BUNDLE="$ca"
  python3 "$ROOT/scripts/agent-client-e2e/record_candidate_metadata.py" --phase start \
    --transport tls --evidence-root "$GA_EVIDENCE_DIR" >"$GA_EVIDENCE_DIR/logs/metadata-start.log" 2>&1 || true
  local overall=0
  local c
  for c in cc codex; do
    [[ "$CLIENT" == "both" || "$CLIENT" == "$c" ]] || continue
    local dir="$work_root/$c" ev="$GA_EVIDENCE_DIR/clients/$c"
    mkdir -p "$dir/work" "$dir/scratch" "$ev/tls-stack"
    say "[$c] 配置 MCP（$GA_BASE_URL/mcp）"
    if [[ "$c" == "cc" ]]; then
      ( cd "$dir/work" && "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true )
      ( cd "$dir/work" && "$CLAUDE_BIN" mcp add --transport http --scope local yaji "$GA_BASE_URL/mcp" ) \
        >"$dir/setup.log" 2>&1 || { echo "[$c] claude mcp add 失败" >&2; overall=1; continue; }
      ( cd "$dir/work" && "$CLAUDE_BIN" mcp list ) >>"$dir/setup.log" 2>&1 || true
      ( cd "$dir/work" && "$CLAUDE_BIN" mcp get yaji ) >>"$dir/setup.log" 2>&1 || true
    else
      prepare_codex_home "$dir/codex-home" "$GA_BASE_URL" >>"$dir/setup.log" 2>&1 \
        || { echo "[$c] codex 配置准备失败" >&2; overall=1; continue; }
      CODEX_HOME="$dir/codex-home" "$CODEX_BIN" mcp list >"$dir/setup.log" 2>&1 || true
    fi
    cp -f "$dir/setup.log" "$ev/setup.log" 2>/dev/null || true

    say "[$c] 真实 OAuth 正常同意（--no-browser + 服务端表单，TLS）"
    local oauth_args=(--client "$c" --state-file "$STATE_IN" --workdir "$dir/work" \
      --log "$ev/oauth.json" --base-url "$GA_BASE_URL" --ca-cert "$ca")
    [[ "$c" == "codex" ]] && oauth_args+=(--client-home "$dir/codex-home")
    local oauth_rc=0
    python3 "$ROOT/scripts/agent-client-e2e/oauth_login.py" "${oauth_args[@]}" \
      >>"$dir/oauth-run.log" 2>&1 || oauth_rc=$?
    cp -f "$dir/oauth-run.log" "$ev/oauth-run.log" 2>/dev/null || true

    say "[$c] 运行真实客户端（非交互）"
    local title="GA Closeout ${c} ${stamp}"
    local prompt="$dir/work/prompt.md"
    render_prompt_tls "$c" "$dir/work" "$title" "$prompt"
    cp -f "$prompt" "$ev/prompt.md"
    local run_args=(--client "$c" --workdir "$dir/work" --prompt-file "$prompt"
      --stdout "$dir/work/raw.jsonl" --stderr "$dir/work/stderr.log"
      --meta "$dir/work/agent-meta.json" --timeout "${GA_CLOSEOUT_CLIENT_TIMEOUT:-3600}")
    [[ "$c" == "codex" ]] && run_args+=(--codex-home "$dir/codex-home")
    python3 "$ROOT/scripts/agent-client-e2e/run_agent.py" "${run_args[@]}" >"$dir/agent-run.log" 2>&1 || true
    python3 "$ROOT/scripts/agent-client-e2e/sanitize.py" --client "$c" \
      --raw "$dir/work/raw.jsonl" --out-dir "$ev" >>"$dir/agent-run.log" 2>&1 || true
    [[ -f "$ev/commands.log" ]] && cp -f "$ev/commands.log" "$ev/commands.txt" 2>/dev/null || true

    # 实际流量：edge access log + app 日志（协议版本/请求事实）。
    docker logs "${GA_EDGE_CONTAINER}" >"$ev/tls-stack/edge-access.log" 2>&1 || true
    cp -f "$ev/tls-stack/edge-access.log" "$ev/tls-stack/edge-access.txt" 2>/dev/null || true
    docker logs "${GA_PROJECT}-app-1" >"$GA_YAJID_LOG" 2>&1 || true
    curl -sS --cacert "$ca" -D "$ev/tls-stack/origin-headers.txt" -o /dev/null "$GA_BASE_URL/healthz" || true
    echo "tlsOrigin=$GA_BASE_URL" >"$ev/tls-stack/tls-facts.txt"
    echo "caSha256=$(openssl x509 -in "$ca" -outform DER | shasum -a 256 | awk '{print $1}')" >>"$ev/tls-stack/tls-facts.txt"
    echo "edgeContainer=${GA_EDGE_CONTAINER}" >>"$ev/tls-stack/tls-facts.txt"
    echo "edgePublished=127.0.0.1:${GA_TLS_PORT}->8443" >>"$ev/tls-stack/tls-facts.txt"

    if [[ -f "$dir/work/agent-result.json" ]]; then
      python3 - "$dir/work/agent-result.json" "$ev/agent-result.json" <<'PY'
import json, sys
sys.path.insert(0, "scripts/agent-client-e2e")
from sanitize import redact
data = json.load(open(sys.argv[1], encoding="utf-8"))
text = redact(json.dumps(data, ensure_ascii=False, indent=2))
open(sys.argv[2], "w", encoding="utf-8").write(text + "\n")
PY
    fi

    say "[$c] 独立校验（DB 只读 + 匿名 HTTPS 下载 SHA/大小 + TLS edge 证据）"
    local validate_rc=0
    python3 "$ROOT/scripts/agent-client-e2e/validate.py" --client "$c" \
      --state-file "$STATE_IN" --workdir "$dir/work" --evidence-dir "$ev" \
      --oauth-log "$ev/oauth.json" --yajid-log "$GA_YAJID_LOG" \
      --scratch-dir "$dir/scratch" --base-url "$GA_BASE_URL" --ca-cert "$ca" \
      --edge-log "$ev/tls-stack/edge-access.log" >>"$dir/agent-run.log" 2>&1 || validate_rc=$?
    cp -f "$dir/agent-run.log" "$ev/run.log" 2>/dev/null || true
    local scan_rc=0
    python3 "$ROOT/scripts/agent-client-e2e/scan_secrets.py" --dir "$ev" >"$ev/scan-secrets.txt" 2>&1 || scan_rc=$?
    local result="FAIL"
    [[ -f "$ev/result.json" ]] && result="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["result"])' "$ev/result.json" 2>/dev/null || echo FAIL)"
    [[ $scan_rc -ne 0 ]] && result="FAIL"
    echo "[$c] result=$result oauthRc=$oauth_rc validateRc=$validate_rc scanRc=$scan_rc"
    [[ "$result" == "PASS" ]] || overall=1
    if [[ "$KEEP" != "1" && "$c" == "cc" ]]; then
      ( cd "$dir/work" && "$CLAUDE_BIN" mcp logout yaji >/dev/null 2>&1 || true
        "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true ) || true
    fi
  done
  return "$overall"
}

case "$CMD" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) cmd_status ;;
  smoke) cmd_smoke ;;
  clients) cmd_clients ;;
esac
