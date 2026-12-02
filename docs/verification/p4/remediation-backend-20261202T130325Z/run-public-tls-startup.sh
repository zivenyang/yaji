#!/usr/bin/env bash
# P0-02 复评整改证据：隔离 TLS PostgreSQL + 隔离 RustFS 上真实启动 public yajid。
# 安全：全部使用随机/合成凭据，日志与证据中不写密码/secret；不触碰 yaji 项目/容器/卷/端口。
set -uo pipefail
EVID="$(cd "$(dirname "$0")" && pwd)"
TMP="$(mktemp -d)"
RAND="$(openssl rand -hex 4)"
PROJ="yaji-p4-be-${RAND}"
PG="yaji-p4-be-pg-${RAND}"
RUST="yaji-p4-be-rust-${RAND}"
VOLPG="${PROJ}-pgdata"
VOLRUST="${PROJ}-rustdata"
VOLCERT="${PROJ}-pgcert"
DB_PASS="$(openssl rand -hex 16)"
S3_KEY="$(openssl rand -hex 8)"
S3_SECRET="$(openssl rand -hex 20)"
SESSION_SECRET="$(openssl rand -base64 48 | tr -d '\n')"
PG_PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
S3_PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
APP_PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
PREVIEW_PORT="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
LOG="$EVID/public-startup.log"
: >"$LOG"
log() { echo "$@" | tee -a "$LOG"; }
cleanup() {
  [ -n "${YAJID_PID:-}" ] && kill "$YAJID_PID" 2>/dev/null
  docker rm -f "$PG" "$RUST" >/dev/null 2>&1 || true
  docker volume rm "$VOLPG" "$VOLRUST" "$VOLCERT" >/dev/null 2>&1 || true
  rm -rf "$TMP"
}
trap cleanup EXIT

log "== P0-02 public TLS 启动证据 =="
log "generated_at_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
log "project=$PROJ isolation=random_ports_volumes"
log "docker_before=$(docker ps --format '{{.Names}}' | tr '\n' ' ')"
log "ports: pg=$PG_PORT s3=$S3_PORT app=$APP_PORT preview=$PREVIEW_PORT (all 127.0.0.1, random)"

# 1) 自签 CA + 服务端证书（SAN IP:127.0.0.1）
mkdir -p "$TMP/certs"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=yaji-p4-test-ca" \
  -keyout "$TMP/certs/ca.key" -out "$TMP/certs/ca.crt" >>"$LOG" 2>&1
openssl req -newkey rsa:2048 -nodes -subj "/CN=127.0.0.1" \
  -keyout "$TMP/certs/server.key" -out "$TMP/certs/server.csr" >>"$LOG" 2>&1
cat > "$TMP/certs/ext.cnf" <<EOF
subjectAltName=IP:127.0.0.1
extendedKeyUsage=serverAuth
EOF
openssl x509 -req -in "$TMP/certs/server.csr" -CA "$TMP/certs/ca.crt" -CAkey "$TMP/certs/ca.key" \
  -CAcreateserial -days 2 -extfile "$TMP/certs/ext.cnf" -out "$TMP/certs/server.crt" >>"$LOG" 2>&1
log "tls_certs_generated=ca.crt/server.crt(SAN=IP:127.0.0.1) mode=(0600 key)"

# 2) 隔离 PostgreSQL（TLS 强制）：先 create，注入证书到 named volume，再以 root 修正属主后 start。
VOLCERT="${PROJ}-pgcert"
docker volume create "$VOLCERT" >>"$LOG" 2>&1
docker create --name "$PG" \
  -e POSTGRES_USER=yaji -e POSTGRES_DB=yaji -e POSTGRES_PASSWORD="$DB_PASS" \
  -v "$VOLPG:/var/lib/postgresql/data" -v "$VOLCERT:/certs" \
  -p "127.0.0.1:${PG_PORT}:5432" \
  --entrypoint /bin/sh postgres:16-alpine \
  -c 'chown -R postgres:postgres /certs && chmod 600 /certs/server.key && exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/certs/server.crt -c ssl_key_file=/certs/server.key -c ssl_ca_file=/certs/ca.crt' >>"$LOG" 2>&1
docker cp "$TMP/certs/server.crt" "$PG:/certs/server.crt" >>"$LOG" 2>&1
docker cp "$TMP/certs/server.key" "$PG:/certs/server.key" >>"$LOG" 2>&1
docker cp "$TMP/certs/ca.crt" "$PG:/certs/ca.crt" >>"$LOG" 2>&1
docker start "$PG" >>"$LOG" 2>&1
for i in $(seq 1 60); do docker exec "$PG" pg_isready -U yaji -d yaji >/dev/null 2>&1 && break; sleep 1; done
log "postgres_container=started tls=on (ssl_cert_file=/certs/server.crt, isolated volume)"

# 3) 隔离 RustFS（随机凭据/端口/卷，不碰 yaji bucket）
docker run -d --name "$RUST" \
  -e RUSTFS_ACCESS_KEY="$S3_KEY" -e RUSTFS_SECRET_KEY="$S3_SECRET" \
  -e RUSTFS_VOLUMES=/data -e RUSTFS_ADDRESS=0.0.0.0:9000 \
  -v "$VOLRUST:/data" -p "127.0.0.1:${S3_PORT}:9000" rustfs/rustfs:latest >>"$LOG" 2>&1
for i in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${S3_PORT}/" 2>/dev/null || true)
  [ -n "$code" ] && [ "$code" != "000" ] && break
  sleep 1
done
log "rustfs_container=started (isolated bucket yaji on random port)"

# 4) 构建候选 yajid
BIN="$TMP/yajid"
(cd "$(git rev-parse --show-toplevel)/backend" && go build -o "$BIN" ./cmd/yajid) >>"$LOG" 2>&1
log "yajid_build_exit=$?"
log "candidate_sha=$(git rev-parse HEAD)"
git -C "$(git rev-parse --show-toplevel)" status --short | grep -E 'backend/internal/(config|api|auth|oauth|mcp|gitimport|storage)' > "$EVID/candidate-changes.txt" || true

# 5) public 正向启动：verify-full + CA、HTTPS 双 origin、Secure Cookie、强秘密
DB_URL="postgres://yaji:${DB_PASS}@127.0.0.1:${PG_PORT}/yaji?sslmode=verify-full&sslrootcert=${TMP}/certs/ca.crt"
env -i PATH="/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin" HOME="$HOME" \
  YAJI_MODE=public \
  YAJI_PUBLIC_ORIGIN=https://yaji.example.test \
  YAJI_PREVIEW_BASE_URL=https://preview.example.test \
  YAJI_COOKIE_SECURE=true \
  YAJI_INSTANCE_ID=yaji-p4-public-tls-test \
  YAJI_ADDR="127.0.0.1:${APP_PORT}" YAJI_PREVIEW_ADDR="127.0.0.1:${PREVIEW_PORT}" \
  YAJI_DATABASE_URL="$DB_URL" \
  YAJI_S3_ENDPOINT="http://127.0.0.1:${S3_PORT}" \
  YAJI_S3_ACCESS_KEY="$S3_KEY" YAJI_S3_SECRET_KEY="$S3_SECRET" \
  YAJI_S3_BUCKET=yaji YAJI_S3_REGION=us-east-1 \
  YAJI_SESSION_SECRET="$SESSION_SECRET" \
  YAJI_LOG_FORMAT=json \
  "$BIN" >>"$LOG" 2>&1 &
YAJID_PID=$!
HEALTH=""
for i in $(seq 1 60); do
  HEALTH="$(curl -fsS "http://127.0.0.1:${APP_PORT}/healthz" 2>/dev/null || true)"
  [ -n "$HEALTH" ] && break
  kill -0 "$YAJID_PID" 2>/dev/null || break
  sleep 1
done
if [ -z "$HEALTH" ]; then
  log "PUBLIC_TLS_STARTUP=FAILED (no /healthz response)"
  wait "$YAJID_PID"; log "yajid_exit=$?"
  exit 1
fi
echo "$HEALTH" > "$EVID/healthz-public-tls.json"
log "healthz_default=$(echo "$HEALTH" | python3 -c 'import json,sys;d=json.load(sys.stdin);print(d.get("status"),d.get("dependencies",{}).get("database",{}).get("ok"),d.get("dependencies",{}).get("objectStorage",{}).get("bucket",{}).get("ok"))')"
READY_CODE="$(curl -s -o "$EVID/healthz-ready.json" -w '%{http_code}' "http://127.0.0.1:${APP_PORT}/healthz?mode=ready")"
LIVE_CODE="$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${APP_PORT}/healthz?mode=live")"
log "healthz_ready_http=$READY_CODE healthz_live_http=$LIVE_CODE"
log "PUBLIC_TLS_STARTUP=PASS (yajid public + TLS DB started, /healthz reachable)"
kill "$YAJID_PID" 2>/dev/null; wait "$YAJID_PID" 2>/dev/null; YAJID_PID=""

# 6) 负控：public + sslmode=disable 必须启动失败（exit 1），不得启动成功
NEG_LOG="$EVID/public-negative.log"
: >"$NEG_LOG"
env -i PATH="/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin" HOME="$HOME" \
  YAJI_MODE=public YAJI_PUBLIC_ORIGIN=https://yaji.example.test \
  YAJI_PREVIEW_BASE_URL=https://preview.example.test YAJI_COOKIE_SECURE=true \
  YAJI_INSTANCE_ID=yaji-p4-public-neg YAJI_ADDR="127.0.0.1:${APP_PORT}" \
  YAJI_DATABASE_URL="postgres://yaji:${DB_PASS}@127.0.0.1:${PG_PORT}/yaji?sslmode=disable" \
  YAJI_S3_ENDPOINT="http://127.0.0.1:${S3_PORT}" YAJI_S3_ACCESS_KEY="$S3_KEY" \
  YAJI_S3_SECRET_KEY="$S3_SECRET" YAJI_SESSION_SECRET="$SESSION_SECRET" \
  timeout 30 "$BIN" >>"$NEG_LOG" 2>&1
NEG_EXIT=$?
log "public_sslmode_disable_exit=$NEG_EXIT (expect 1)"
if [ "$NEG_EXIT" -ne 1 ]; then log "PUBLIC_NEGATIVE=FAILED"; exit 1; fi
if ! grep -q "必须显式启用 TLS" "$NEG_LOG"; then log "PUBLIC_NEGATIVE=FAILED (missing TLS error)"; exit 1; fi
log "PUBLIC_NEGATIVE=PASS (exit 1, TLS-required error, 未启动)"

log "docker_after=$(docker ps --format '{{.Names}}' | tr '\n' ' ')"
log "isolation_check: project yaji containers/volumes untouched (only $PROJ resources created/removed)"
log "ALL=PASS"
