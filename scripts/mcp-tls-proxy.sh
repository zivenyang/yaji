#!/usr/bin/env bash
# =============================================================================
# 雅集远程 MCP 候选验收：TLS 终止 → nginx → 生产 yajid 隔离夹具。
#
# 架构（保持“TLS 终止 → nginx → yajid”边界）：
#   curl --TLS--> edge nginx (127.0.0.1:随机端口, 自签 CA)
#                    |
#                    +--> compose 私网（静态 IP）--> frontend nginx
#                                                      |
#                                                      +--> host.docker.internal:<GA_APP_PORT>
#                                                           = 隔离 ga-isolated-stack 的 yajid
#
# 隔离保证：
#   - yajid/PG/RustFS 复用 scripts/ga-isolated-stack.sh：独立 compose project、
#     随机卷/库/桶/端口；本脚本再附加独立 compose project（edge/frontend）。
#   - 禁止共享 project yaji / yaji-ga；项目名固定前缀 yaji-mcp-tls-verify-<hex>。
#   - edge 只发布 127.0.0.1:<tls-port>；frontend 不发布任何宿主端口；
#     预览站/调试直连端口不在本入口路由。
#   - 自签 CA/服务器证书只生成在 /tmp 运行目录（chmod 700），不进仓、不进证据。
#
# 用法：
#   bash scripts/mcp-tls-proxy.sh up     [--run-id ID] [--host H] [--tls-port P] [--keep]
#   bash scripts/mcp-tls-proxy.sh smoke  [--run-id ID|--state FILE]
#   bash scripts/mcp-tls-proxy.sh down   [--run-id ID|--state FILE] [--keep]
#   bash scripts/mcp-tls-proxy.sh run    [--run-id ID] [--keep]
#   bash scripts/mcp-tls-proxy.sh status [--run-id ID|--state FILE]
#   bash scripts/mcp-tls-proxy.sh --help
#
# 退出码：0 成功；1 smoke/清理失败；2 前置/隔离/运行态不满足；3 构建或启动失败；4 用法错误。
# =============================================================================
set -uo pipefail
umask 077

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT" || exit 2
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"
GA_ROOT="$ROOT"

EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/tls"
DEPLOY_DIR="$ROOT/deploy/verify-tls"
RUNTIME_ROOT="${MCP_TLS_RUNTIME_ROOT:-/tmp/yaji-mcp-tls}"
NGINX_IMAGE="${MCP_TLS_NGINX_IMAGE:-nginx:alpine}"
DEFAULT_TLS_HOST="yaji-mcp.test"
FORBIDDEN_EXTRA_PROJECTS=("yaji-mcp-tls-proto")

CMD=""
RUN_ID=""
STATE_IN=""
KEEP="${MCP_TLS_KEEP:-0}"
TLS_HOST_OPT=""
TLS_PORT_OPT=""

# 运行时全局（load_state 后填充）
PROJECT=""
RUNTIME_DIR=""
EVID_DIR=""
STATE_FILE=""
RUNTIME_ENV=""
TLS_HOST=""
TLS_PORT=""
TLS_ORIGIN=""
SUBNET=""
EDGE_IP=""
FRONTEND_IP=""
CERT_DIR=""
CA_CERT=""
GA_STATE_FILE=""
GA_PROJECT=""
GA_APP_PORT=""
GA_INSTANCE=""
GA_DB_NAME=""
GA_BUCKET=""
GA_YAJID_LOG=""
GA_COMPOSE_FILE=""
GA_BIN_DIR=""
EXPECT_HEAD="${MCP_TLS_EXPECT_HEAD:-}"
BUILD_HEAD=""
BUILD_PRODUCT_CHANGED=""
BUILD_PRODUCT_UNTRACKED=""
BUILD_PRODUCT_DIFF_SHA=""
BUILD_BINARY_SHA=""
BUILD_BINARY_SIZE=""
BUILD_BINARY_MTIME=""

TMP_SMOKE=""
SMOKE_TOTAL=0
SMOKE_PASS=0
SMOKE_FAIL_REQUIRED=0
SMOKE_BLOCK_REQUIRED=0
SMOKE_SKIP=0
SMOKE_OPTIONAL_ISSUES=0

usage() {
  awk '
    /^# =+$/ { n++; next }
    n == 1 { sub(/^# ?/, ""); print }
  ' "$0"
}

say() { printf '[mcp-tls] %s\n' "$*"; }

die() {
  local rc="$1"; shift
  printf 'FAIL  %s\n' "$*" >&2
  exit "$rc"
}

need_tools() {
  local t
  for t in docker go python3 openssl curl; do
    command -v "$t" >/dev/null 2>&1 || die 2 "缺少命令：$t"
  done
  docker info >/dev/null 2>&1 || die 2 "docker daemon 不可用"
  docker compose version >/dev/null 2>&1 || die 2 "docker compose 不可用"
}

safe_run_id() {
  [[ "$1" =~ ^[A-Za-z0-9._-]+$ ]] || die 4 "非法 run id：$1"
}

new_run_id() {
  printf '%s-%s' "$(date -u +%Y%m%dT%H%M%SZ)" "$(ga_random_hex)"
}

pick_free_port() {
  local i p f bad
  for _ in $(seq 1 60); do
    p="$(ga_free_port)" || continue
    bad=0
    for f in "${GA_FORBIDDEN_PORTS[@]}"; do
      [[ "$p" == "$f" ]] && bad=1
    done
    [[ "$bad" == "0" ]] && { printf '%s' "$p"; return 0; }
  done
  return 1
}

port_bindable() {
  python3 - "$1" <<'PY'
import socket, sys
port = int(sys.argv[1])
s = socket.socket()
try:
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("127.0.0.1", port))
except OSError:
    sys.exit(1)
finally:
    s.close()
PY
}

wait_port_released() {
  local i
  for i in $(seq 1 20); do
    port_bindable "$1" && return 0
    sleep 0.5
  done
  return 1
}

pick_subnet() {
  local used i a b s
  used="$(docker network ls -q 2>/dev/null | while read -r id; do
    [[ -n "$id" ]] && docker network inspect "$id" --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}' 2>/dev/null
  done)"
  for _ in $(seq 1 90); do
    a=$((200 + RANDOM % 40))
    b=$((2 + RANDOM % 250))
    s="10.${a}.${b}.0/24"
    [[ " ${used} " == *" ${s} "* ]] && continue
    printf '%s' "$s"
    return 0
  done
  return 1
}

assert_project_isolation() {
  local p
  [[ "$PROJECT" =~ ^yaji-mcp-tls-verify-[0-9a-f]{8}$ ]] || die 2 "项目名不符合隔离前缀：$PROJECT"
  [[ "$PROJECT" != "yaji" && "$PROJECT" != "yaji-ga" ]] || die 2 "拒绝共享 project：$PROJECT"
  for p in "${GA_FORBIDDEN_PROJECTS[@]}" "${FORBIDDEN_EXTRA_PROJECTS[@]}"; do
    [[ "$PROJECT" == "$p" ]] && die 2 "拒绝复用受保护 project：$PROJECT"
  done
  if docker ps -a --format '{{.Names}}' 2>/dev/null | grep -q "^${PROJECT}-"; then
    die 2 "项目已存在容器：$PROJECT"
  fi
  if docker volume ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_"; then
    die 2 "项目已存在卷：$PROJECT"
  fi
  if docker network ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_"; then
    die 2 "项目已存在网络：$PROJECT"
  fi
}

assert_tls_port_isolation() {
  local p
  [[ "$TLS_PORT" =~ ^[0-9]+$ ]] || die 2 "非法 TLS 端口：$TLS_PORT"
  (( TLS_PORT > 1024 && TLS_PORT < 65536 )) || die 2 "TLS 端口越界：$TLS_PORT"
  for p in "${GA_FORBIDDEN_PORTS[@]}"; do
    [[ "$TLS_PORT" == "$p" ]] && die 2 "TLS 端口与共享端口冲突：$TLS_PORT"
  done
  port_bindable "$TLS_PORT" || die 2 "TLS 端口已被占用：$TLS_PORT"
}

render_template() {
  local src="$1" dst="$2"; shift 2
  python3 - "$src" "$dst" "$@" <<'PY'
import sys
src, dst = sys.argv[1], sys.argv[2]
text = open(src, encoding="utf-8").read()
for pair in sys.argv[3:]:
    key, val = pair.split("=", 1)
    text = text.replace("@" + key + "@", val)
open(dst, "w", encoding="utf-8").write(text)
PY
  if grep -qE '@[A-Z0-9_]+@' "$dst"; then
    die 2 "模板仍有未替换 token：$dst"
  fi
}

gen_certs() {
  local dir="$1" cfg="$1/openssl.cnf"
  mkdir -p "$dir" || die 2 "无法创建证书目录：$dir"
  chmod 700 "$dir"
  openssl genrsa -out "$dir/ca.key" 2048 >/dev/null 2>"$dir/openssl.err" \
    || die 2 "生成 CA 私钥失败"
  openssl req -x509 -new -nodes -key "$dir/ca.key" -sha256 -days 30 \
    -subj "/CN=Yaji Verify TLS CA" \
    -addext "basicConstraints=critical,CA:TRUE" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" \
    -out "$dir/ca.crt" >>"$dir/openssl.err" 2>&1 \
    || die 2 "生成 CA 证书失败"
  openssl genrsa -out "$dir/server.key" 2048 >>"$dir/openssl.err" 2>&1 \
    || die 2 "生成服务器私钥失败"
  openssl req -new -key "$dir/server.key" -subj "/CN=${TLS_HOST}" \
    -out "$dir/server.csr" >>"$dir/openssl.err" 2>&1 \
    || die 2 "生成服务器 CSR 失败"
  cat >"$cfg" <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:${TLS_HOST},IP:127.0.0.1
EOF
  openssl x509 -req -in "$dir/server.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" \
    -CAcreateserial -out "$dir/server.crt" -days 30 -sha256 -extfile "$cfg" \
    >>"$dir/openssl.err" 2>&1 || die 2 "签发服务器证书失败"
  openssl verify -CAfile "$dir/ca.crt" "$dir/server.crt" >/dev/null 2>&1 \
    || die 2 "自签证书链校验失败"
  chmod 600 "$dir/ca.key" "$dir/server.key" "$dir/server.csr" "$dir/openssl.cnf"
}

sha256_cert() {
  openssl x509 -in "$1" -noout -fingerprint -sha256 2>/dev/null | sed 's/^.*=//' | tr -d ':'
}

compose_cmd() {
  docker compose --env-file "$RUNTIME_ENV" -p "$PROJECT" -f "$DEPLOY_DIR/compose.yml" "$@"
}

write_runtime_env() {
  {
    printf 'YAJI_TLS_NGINX_IMAGE=%s\n' "$NGINX_IMAGE"
    printf 'YAJI_TLS_FRONTEND_CONF=%s\n' "$RUNTIME_DIR/conf/frontend.conf"
    printf 'YAJI_TLS_EDGE_CONF=%s\n' "$RUNTIME_DIR/conf/edge.conf"
    printf 'YAJI_TLS_CERT_DIR=%s\n' "$CERT_DIR"
    printf 'YAJI_TLS_PORT=%s\n' "$TLS_PORT"
    printf 'YAJI_TLS_SUBNET=%s\n' "$SUBNET"
    printf 'YAJI_TLS_EDGE_IP=%s\n' "$EDGE_IP"
    printf 'YAJI_TLS_FRONTEND_IP=%s\n' "$FRONTEND_IP"
  } >"$RUNTIME_ENV"
  chmod 600 "$RUNTIME_ENV"
}

write_state() {
  local status="$1"
  local tmp="$STATE_FILE.tmp"
  {
    printf 'MCP_TLS_STATE_VERSION=1\n'
    printf 'MCP_TLS_STATUS=%s\n' "$status"
    printf 'MCP_TLS_RUN_ID=%s\n' "$RUN_ID"
    printf 'MCP_TLS_PROJECT=%s\n' "$PROJECT"
    printf 'MCP_TLS_RUNTIME_DIR=%s\n' "$RUNTIME_DIR"
    printf 'MCP_TLS_EVIDENCE_DIR=%s\n' "$EVID_DIR"
    printf 'MCP_TLS_STATE_FILE=%s\n' "$STATE_FILE"
    printf 'MCP_TLS_RUNTIME_ENV=%s\n' "$RUNTIME_ENV"
    printf 'MCP_TLS_TLS_HOST=%s\n' "$TLS_HOST"
    printf 'MCP_TLS_TLS_PORT=%s\n' "$TLS_PORT"
    printf 'MCP_TLS_ORIGIN=%s\n' "$TLS_ORIGIN"
    printf 'MCP_TLS_SUBNET=%s\n' "$SUBNET"
    printf 'MCP_TLS_EDGE_IP=%s\n' "$EDGE_IP"
    printf 'MCP_TLS_FRONTEND_IP=%s\n' "$FRONTEND_IP"
    printf 'MCP_TLS_CERT_DIR=%s\n' "$CERT_DIR"
    printf 'MCP_TLS_CA_CERT=%s\n' "$CA_CERT"
    printf 'MCP_TLS_GA_STATE_FILE=%s\n' "$GA_STATE_FILE"
    printf 'MCP_TLS_GA_PROJECT=%s\n' "$GA_PROJECT"
    printf 'MCP_TLS_GA_APP_PORT=%s\n' "$GA_APP_PORT"
    printf 'MCP_TLS_GA_INSTANCE=%s\n' "$GA_INSTANCE"
    printf 'MCP_TLS_GA_DB_NAME=%s\n' "$GA_DB_NAME"
    printf 'MCP_TLS_GA_BUCKET=%s\n' "$GA_BUCKET"
    printf 'MCP_TLS_GA_YAJID_LOG=%s\n' "$GA_YAJID_LOG"
    printf 'MCP_TLS_GA_COMPOSE_FILE=%s\n' "$GA_COMPOSE_FILE"
    printf 'MCP_TLS_GA_BIN_DIR=%s\n' "$GA_BIN_DIR"
  } >"$tmp"
  chmod 600 "$tmp"
  mv -f "$tmp" "$STATE_FILE"
}

load_state() {
  local f="$1"
  [[ -f "$f" ]] || die 2 "state 文件不存在：$f"
  # shellcheck disable=SC1090
  source "$f"
  RUN_ID="${MCP_TLS_RUN_ID:-}"
  PROJECT="${MCP_TLS_PROJECT:-}"
  RUNTIME_DIR="${MCP_TLS_RUNTIME_DIR:-}"
  EVID_DIR="${MCP_TLS_EVIDENCE_DIR:-}"
  STATE_FILE="${MCP_TLS_STATE_FILE:-$f}"
  RUNTIME_ENV="${MCP_TLS_RUNTIME_ENV:-}"
  TLS_HOST="${MCP_TLS_TLS_HOST:-}"
  TLS_PORT="${MCP_TLS_TLS_PORT:-}"
  TLS_ORIGIN="${MCP_TLS_ORIGIN:-}"
  SUBNET="${MCP_TLS_SUBNET:-}"
  EDGE_IP="${MCP_TLS_EDGE_IP:-}"
  FRONTEND_IP="${MCP_TLS_FRONTEND_IP:-}"
  CERT_DIR="${MCP_TLS_CERT_DIR:-}"
  CA_CERT="${MCP_TLS_CA_CERT:-}"
  GA_STATE_FILE="${MCP_TLS_GA_STATE_FILE:-}"
  GA_PROJECT="${MCP_TLS_GA_PROJECT:-}"
  GA_APP_PORT="${MCP_TLS_GA_APP_PORT:-}"
  GA_INSTANCE="${MCP_TLS_GA_INSTANCE:-}"
  GA_DB_NAME="${MCP_TLS_GA_DB_NAME:-}"
  GA_BUCKET="${MCP_TLS_GA_BUCKET:-}"
  GA_YAJID_LOG="${MCP_TLS_GA_YAJID_LOG:-}"
  GA_COMPOSE_FILE="${MCP_TLS_GA_COMPOSE_FILE:-}"
  GA_BIN_DIR="${MCP_TLS_GA_BIN_DIR:-}"
}

resolve_state() {
  if [[ -n "$STATE_IN" ]]; then
    STATE_FILE="$STATE_IN"
  elif [[ -n "$RUN_ID" ]]; then
    STATE_FILE="$RUNTIME_ROOT/$RUN_ID/state.env"
  elif [[ -f "$RUNTIME_ROOT/latest" ]]; then
    STATE_FILE="$(cat "$RUNTIME_ROOT/latest" 2>/dev/null || true)"
  else
    STATE_FILE="$(ls -1dt "$RUNTIME_ROOT"/*/state.env 2>/dev/null | head -1 || true)"
  fi
  [[ -n "$STATE_FILE" && -f "$STATE_FILE" ]] || die 2 "找不到运行中的夹具 state；先执行 up 或传 --state"
  load_state "$STATE_FILE"
}

ga_field() {
  sed -n "s/^$1=//p" "$GA_STATE_FILE" 2>/dev/null | head -1
}

# 在构建完成后固定当时的 HEAD/产品 diff 输入，避免证据写入前工作树又变化。
compute_build_inputs() {
  local bin="$1"
  BUILD_HEAD="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
  BUILD_PRODUCT_CHANGED="$(git -C "$ROOT" status --porcelain -- backend web deploy docker-compose.yml 2>/dev/null | wc -l | tr -d ' ')"
  BUILD_PRODUCT_UNTRACKED="$(git -C "$ROOT" ls-files --others --exclude-standard -- backend web deploy docker-compose.yml 2>/dev/null | wc -l | tr -d ' ')"
  BUILD_PRODUCT_DIFF_SHA="$(git -C "$ROOT" diff -- backend web deploy docker-compose.yml 2>/dev/null | shasum -a 256 | awk '{print $1}')"
  if [[ -f "$bin" ]]; then
    BUILD_BINARY_SHA="$(shasum -a 256 "$bin" | awk '{print $1}')"
    BUILD_BINARY_SIZE="$(wc -c <"$bin" | tr -d ' ')"
    BUILD_BINARY_MTIME="$(python3 - "$bin" <<'PY'
import datetime, os, sys
p = sys.argv[1]
print(datetime.datetime.fromtimestamp(os.path.getmtime(p), datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"))
PY
)"
  fi
}

write_build_provenance() {
  [[ -n "$GA_BIN_DIR" && -d "$GA_BIN_DIR" ]] || return 0
  local bin="$GA_BIN_DIR/yajid"
  if [[ -z "$BUILD_HEAD" ]]; then
    compute_build_inputs "$bin"
  fi
  local product_state="clean"
  [[ "${BUILD_PRODUCT_CHANGED:-0}" == "0" && "${BUILD_PRODUCT_UNTRACKED:-0}" == "0" ]] || product_state="dirty"
  {
    echo "candidateHeadExpected=${EXPECT_HEAD:-<not asserted>}"
    echo "buildHead=${BUILD_HEAD:-unknown}"
    echo "buildHeadShort=${BUILD_HEAD:0:7}"
    echo "buildHeadMatchesExpected=$([[ -n "$EXPECT_HEAD" && "$BUILD_HEAD" == "$EXPECT_HEAD" ]] && echo 1 || echo 0)"
    echo "buildSource=current-worktree (ga-isolated-stack.sh go build)"
    echo "buildCompletedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "productPaths=backend,web,deploy,docker-compose.yml"
    echo "productChangedEntries=${BUILD_PRODUCT_CHANGED:-0}"
    echo "productUntrackedEntries=${BUILD_PRODUCT_UNTRACKED:-0}"
    echo "productDiffState=$product_state"
    echo "productDiffSha256=${BUILD_PRODUCT_DIFF_SHA:-}"
    echo "yajidBinaryPath=$bin"
    echo "yajidBinarySha256=${BUILD_BINARY_SHA:-}"
    echo "yajidBinarySizeBytes=${BUILD_BINARY_SIZE:-}"
    echo "yajidBinaryBuiltAt=${BUILD_BINARY_MTIME:-}"
    echo "yajidRuntime=host-process"
    echo "yajidImage=none (no app container; binary built from current worktree)"
    echo "nginxImage=$NGINX_IMAGE"
    echo "nginxImageDigest=$(docker image inspect "$NGINX_IMAGE" --format '{{index .RepoDigests 0}}' 2>/dev/null || echo unknown)"
  } >"$EVID_DIR/build-provenance.txt"
  chmod 600 "$EVID_DIR/build-provenance.txt"
}

write_env_evidence() {
  local digest commit branch dirty server compose_ver
  digest="$(docker image inspect "$NGINX_IMAGE" --format '{{index .RepoDigests 0}}' 2>/dev/null || true)"
  [[ -n "$digest" ]] || digest="local-or-untagged"
  commit="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
  branch="$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
  dirty="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
  server="$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo unknown)"
  compose_ver="$(docker compose version --short 2>/dev/null || echo unknown)"
  {
    echo "runId=$RUN_ID"
    echo "createdAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "commit=$commit"
    echo "branch=$branch"
    echo "worktreeDirtyFiles=$dirty"
    echo "buildHead=${BUILD_HEAD:-$commit}"
    echo "buildHeadMatchesExpected=$( [[ -n "$EXPECT_HEAD" && "${BUILD_HEAD:-$commit}" == "$EXPECT_HEAD" ]] && echo 1 || echo 0 )"
    echo "productDiffState=$( [[ "${BUILD_PRODUCT_CHANGED:-0}" == "0" && "${BUILD_PRODUCT_UNTRACKED:-0}" == "0" ]] && echo clean || echo dirty )"
    echo "productDiffChangedEntries=${BUILD_PRODUCT_CHANGED:-0}"
    echo "productDiffUntrackedEntries=${BUILD_PRODUCT_UNTRACKED:-0}"
    echo "productDiffSha256=${BUILD_PRODUCT_DIFF_SHA:-}"
    echo "yajidBinarySha256=${BUILD_BINARY_SHA:-}"
    echo "yajidBinarySizeBytes=${BUILD_BINARY_SIZE:-}"
    echo "yajidImage=none (host process; current-worktree go build)"
    echo "host=$(uname -srm)"
    echo "dockerServer=$server"
    echo "dockerCompose=$compose_ver"
    echo "nginxImage=$NGINX_IMAGE"
    echo "nginxImageDigest=$digest"
    echo "tlsHost=$TLS_HOST"
    echo "tlsPort=$TLS_PORT"
    echo "tlsOrigin=$TLS_ORIGIN"
    echo "tlsProtocols=TLSv1.2,TLSv1.3"
    echo "edgePublished=127.0.0.1:${TLS_PORT}->8443/tcp"
    echo "frontendPublished=none"
    echo "previewOrDebugRoutedThroughEdge=none"
    echo "isolatedComposeProject=$PROJECT"
    echo "isolatedComposeNetwork=${PROJECT}_tls"
    echo "isolatedSubnet=$SUBNET"
    echo "edgeIp=$EDGE_IP"
    echo "frontendIp=$FRONTEND_IP"
    echo "gaComposeProject=$GA_PROJECT"
    echo "gaInstanceId=$GA_INSTANCE"
    echo "gaAppPort=$GA_APP_PORT (127.0.0.1 only)"
    echo "gaDbName=$GA_DB_NAME"
    echo "gaBucket=$GA_BUCKET"
    echo "certSha256=$(sha256_cert "$CA_CERT")"
    echo "serverCertSha256=$(sha256_cert "$CERT_DIR/server.crt")"
  } >"$EVID_DIR/env.txt"
  chmod 600 "$EVID_DIR/env.txt"
  {
    echo "subject=$(openssl x509 -in "$CERT_DIR/server.crt" -noout -subject 2>/dev/null | sed 's/^subject=//')"
    echo "issuer=$(openssl x509 -in "$CERT_DIR/server.crt" -noout -issuer 2>/dev/null | sed 's/^issuer=//')"
    echo "notBefore=$(openssl x509 -in "$CERT_DIR/server.crt" -noout -startdate 2>/dev/null | sed 's/^notBefore=//')"
    echo "notAfter=$(openssl x509 -in "$CERT_DIR/server.crt" -noout -enddate 2>/dev/null | sed 's/^notAfter=//')"
    echo "subjectAltName=$(openssl x509 -in "$CERT_DIR/server.crt" -noout -ext subjectAltName 2>/dev/null | tail -1 | tr -d ' ')"
    echo "caSha256=$(sha256_cert "$CERT_DIR/ca.crt")"
    echo "serverSha256=$(sha256_cert "$CERT_DIR/server.crt")"
    echo "privateKeyCommitted=false"
  } >"$EVID_DIR/cert-metadata.txt"
  chmod 600 "$EVID_DIR/cert-metadata.txt"
  write_build_provenance
}

write_blocked_result() {
  local rc="$1" reason="$2"
  mkdir -p "$EVID_DIR"
  python3 - "$EVID_DIR" "$RUN_ID" "$rc" "$reason" "$TLS_ORIGIN" "$PROJECT" <<'PY'
import json, os, re, sys
evid, run_id, rc, reason, origin, project = sys.argv[1:7]
sens = re.compile(r"(?i)(?<![A-Za-z0-9_])(authorization|x-yaji-transfer-token|access_token|refresh_token)(?![A-Za-z0-9_])")
reason = sens.sub("[redacted]", reason)
data = {
    "runId": run_id,
    "status": "BLOCKED",
    "exitCode": int(rc),
    "reason": reason,
    "tlsOrigin": origin,
    "isolatedComposeProject": project,
    "checks": [],
}
with open(os.path.join(evid, "result.json"), "w", encoding="utf-8") as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
with open(os.path.join(evid, "summary.md"), "w", encoding="utf-8") as f:
    f.write("# TLS 隔离夹具启动 — BLOCKED\n\n")
    f.write(f"- runId: `{run_id}`\n")
    f.write(f"- 退出码: `{rc}`\n")
    f.write(f"- 原因: {reason}\n")
PY
}

cleanup_fixture() {
  local failed=0
  if [[ -n "$PROJECT" && -n "$RUNTIME_ENV" && -f "$RUNTIME_ENV" ]]; then
    compose_cmd down -v --remove-orphans >/dev/null 2>&1 || failed=$((failed + 1))
  fi
  if [[ -n "$GA_STATE_FILE" && -f "$GA_STATE_FILE" ]]; then
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$GA_STATE_FILE" >/dev/null 2>&1 || failed=$((failed + 1))
  fi
  return "$failed"
}

up_blocked() {
  local rc="$1"; shift
  local reason="$*"
  printf 'FAIL  %s\n' "$reason" >&2
  write_blocked_result "$rc" "$reason"
  cleanup_fixture || true
  if [[ "$KEEP" != "1" && -n "$RUNTIME_DIR" && -d "$RUNTIME_DIR" ]]; then
    safe_rm_runtime
  fi
  exit "$rc"
}

safe_rm_runtime() {
  local d="${1:-$RUNTIME_DIR}"
  [[ -n "$d" && "$d" == "$RUNTIME_ROOT"/* ]] || return 0
  rm -rf "$d"
}

tls_health_code() {
  curl -sS --cacert "$CA_CERT" --resolve "$TLS_HOST:$TLS_PORT:127.0.0.1" \
    --max-time 3 -o /dev/null -w '%{http_code}' \
    "https://$TLS_HOST:$TLS_PORT/healthz" 2>/dev/null || true
}

# ---------------------------------------------------------------------------
# up
# ---------------------------------------------------------------------------
cmd_up() {
  need_tools
  RUN_ID="${RUN_ID:-$(new_run_id)}"
  safe_run_id "$RUN_ID"
  RUNTIME_DIR="$RUNTIME_ROOT/$RUN_ID"
  EVID_DIR="$EVID_ROOT/$RUN_ID"
  STATE_FILE="$RUNTIME_DIR/state.env"
  RUNTIME_ENV="$RUNTIME_DIR/runtime.env"
  [[ ! -e "$RUNTIME_DIR" ]] || die 2 "运行目录已存在：$RUNTIME_DIR"
  [[ ! -e "$EVID_DIR" ]] || die 2 "证据目录已存在：$EVID_DIR"
  mkdir -p "$RUNTIME_DIR/conf" "$EVID_DIR" || die 2 "无法创建运行/证据目录"
  chmod 700 "$RUNTIME_DIR"
  chmod 755 "$EVID_DIR"
  chmod 700 "$RUNTIME_ROOT" 2>/dev/null || true

  PROJECT="yaji-mcp-tls-verify-$(ga_random_hex)"
  TLS_PORT="${TLS_PORT_OPT:-$(pick_free_port)}"
  TLS_HOST="${TLS_HOST_OPT:-$DEFAULT_TLS_HOST}"
  [[ "$TLS_HOST" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || die 2 "非法 TLS 主机名：$TLS_HOST"
  TLS_ORIGIN="https://${TLS_HOST}:${TLS_PORT}"
  SUBNET="$(pick_subnet)" || die 2 "无法选择未占用的 Docker 子网"
  EDGE_IP="${SUBNET%.0/24}.10"
  FRONTEND_IP="${SUBNET%.0/24}.20"
  CERT_DIR="$RUNTIME_DIR/certs"
  CA_CERT="$CERT_DIR/ca.crt"

  assert_project_isolation
  assert_tls_port_isolation

  say "生成自签 CA/服务器证书（仅 /tmp，不进仓）"
  gen_certs "$CERT_DIR"
  say "渲染 edge/frontend nginx 配置"
  render_template "$DEPLOY_DIR/edge.conf.template" "$RUNTIME_DIR/conf/edge.conf" \
    "YAJI_TLS_EDGE_IP=$EDGE_IP"
  # frontend 的 upstream 端口依赖隔离栈启动后分配的随机 app 端口，稍后再渲染。
  write_runtime_env

  say "启动隔离 ga-isolated-stack（独立 project/PG/RustFS/yajid）"
  local ga_log="$RUNTIME_DIR/ga-up.log"
  GA_RUN_ID="$RUN_ID" GA_OUT="$EVID_DIR/stack-gate" \
    GA_STACK_PUBLIC_ORIGIN="$TLS_ORIGIN" \
    YAJI_UPLOAD_PUT_GRANT_ENABLED=1 \
    bash "$ROOT/scripts/ga-isolated-stack.sh" up --role tls >"$ga_log" 2>&1
  local rc=$?
  if [[ $rc -ne 0 ]]; then
    tail -40 "$ga_log" >&2 || true
    up_blocked 3 "隔离 ga-isolated-stack 启动失败（rc=${rc}），见 stack-gate 证据"
  fi
  GA_STATE_FILE="$(sed -n 's/^STATE_FILE=//p' "$ga_log" | tail -1)"
  if [[ -z "$GA_STATE_FILE" || ! -f "$GA_STATE_FILE" ]]; then
    tail -40 "$ga_log" >&2 || true
    up_blocked 3 "未解析到隔离栈 STATE_FILE"
  fi
  GA_APP_PORT="$(ga_field GA_APP_PORT)"
  GA_PROJECT="$(ga_field GA_PROJECT)"
  GA_INSTANCE="$(ga_field GA_INSTANCE_ID)"
  GA_BUCKET="$(ga_field GA_S3_BUCKET)"
  GA_YAJID_LOG="$(ga_field GA_YAJID_LOG)"
  GA_COMPOSE_FILE="$(ga_field GA_COMPOSE_FILE)"
  GA_BIN_DIR="$(ga_field GA_BIN_DIR)"
  GA_DB_NAME="$(ga_field GA_DATABASE_URL | sed 's/.*\///; s/?.*//')"
  local ga_public_origin
  ga_public_origin="$(ga_field GA_PUBLIC_ORIGIN)"
  [[ -n "$GA_APP_PORT" && -n "$GA_PROJECT" && -n "$GA_INSTANCE" ]] \
    || up_blocked 3 "隔离栈 state 缺少关键字段"
  [[ -n "$GA_BIN_DIR" && -x "$GA_BIN_DIR/yajid" ]] \
    || up_blocked 3 "隔离栈未产出可执行 yajid 二进制（GA_BIN_DIR=${GA_BIN_DIR:-empty}）"
  compute_build_inputs "$GA_BIN_DIR/yajid"
  if [[ -n "$EXPECT_HEAD" && "$BUILD_HEAD" != "$EXPECT_HEAD" ]]; then
    up_blocked 3 "实际构建 HEAD=${BUILD_HEAD} 与期望候选 HEAD=${EXPECT_HEAD} 不一致"
  fi
  [[ "$ga_public_origin" == "$TLS_ORIGIN" ]] \
    || up_blocked 3 "隔离 yajid canonical origin 未指向 TLS 入口（got=${ga_public_origin}）"
  [[ "$GA_APP_PORT" != "$TLS_PORT" ]] \
    || up_blocked 3 "TLS 端口与隔离 yajid 调试端口冲突（${TLS_PORT}）"
  [[ "$GA_PROJECT" != "yaji" && "$GA_PROJECT" != "yaji-ga" ]] \
    || up_blocked 3 "隔离栈 project 命中受保护值：$GA_PROJECT"

  say "校验容器到宿主隔离 yajid 的受控上一跳可达性"
  if ! docker run --rm --add-host host.docker.internal:host-gateway "$NGINX_IMAGE" \
      sh -c "wget -q -T 5 -O /dev/null http://host.docker.internal:${GA_APP_PORT}/healthz" >/dev/null 2>&1; then
    up_blocked 3 "frontend 容器无法访问宿主隔离 yajid（host.docker.internal:${GA_APP_PORT} 不可达）"
  fi

  # 用真实 app 端口重新渲染内层配置并刷新 compose env。
  render_template "$DEPLOY_DIR/frontend.conf.template" "$RUNTIME_DIR/conf/frontend.conf" \
    "YAJI_TLS_EDGE_IP=$EDGE_IP" "YAJI_TLS_APP_PORT=$GA_APP_PORT"
  write_runtime_env
  write_state "STARTING"

  say "启动 edge/frontend compose project=${PROJECT}（TLS 127.0.0.1:${TLS_PORT}）"
  local clog="$RUNTIME_DIR/compose-up.log"
  compose_cmd up -d --wait --wait-timeout 180 >"$clog" 2>&1
  rc=$?
  if [[ $rc -ne 0 ]]; then
    tail -60 "$clog" >&2 || true
    up_blocked 3 "edge/frontend compose 启动失败（rc=${rc}）"
  fi
  local i code=""
  for i in $(seq 1 60); do
    code="$(tls_health_code)"
    [[ "$code" == "200" ]] && break
    sleep 1
  done
  if [[ "$code" != "200" ]]; then
    compose_cmd logs --no-color >"$RUNTIME_DIR/edge-startup.log" 2>&1 || true
    tail -40 "$RUNTIME_DIR/edge-startup.log" >&2 || true
    up_blocked 3 "TLS 入口 /healthz 未就绪（last=${code:-000}）"
  fi
  # 必须同时看到 edge 与 frontend 两跳标记，证明不是直连 yajid。
  local hdrs
  hdrs="$(curl -sS -D - -o /dev/null --cacert "$CA_CERT" \
    --resolve "$TLS_HOST:$TLS_PORT:127.0.0.1" --max-time 5 \
    "https://$TLS_HOST:$TLS_PORT/healthz" 2>/dev/null || true)"
  if ! grep -qi '^X-Yaji-Tls-Edge: 1' <<<"$hdrs" || ! grep -qi '^X-Yaji-Tls-Frontend: 1' <<<"$hdrs"; then
    up_blocked 3 "TLS 入口未同时经过 edge/frontend 两跳（hop headers 缺失）"
  fi

  write_state "UP"
  write_env_evidence
  printf '%s\n' "$STATE_FILE" >"$RUNTIME_ROOT/latest"
  {
    echo "upAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "tlsOrigin=$TLS_ORIGIN"
    echo "project=$PROJECT"
    echo "runId=$RUN_ID"
    echo "stateFile=$STATE_FILE"
  } >"$EVID_DIR/up.txt"
  chmod 600 "$EVID_DIR/up.txt"
  printf 'STATE_FILE=%s\n' "$STATE_FILE"
  printf 'TLS_ORIGIN=%s\n' "$TLS_ORIGIN"
  printf 'RUN_ID=%s\n' "$RUN_ID"
  say "up 完成：证据目录 $EVID_DIR"
  exit 0
}

# ---------------------------------------------------------------------------
# smoke 公共辅助
# ---------------------------------------------------------------------------
begin_smoke() {
  local state_status
  state_status="$(sed -n 's/^MCP_TLS_STATUS=//p' "$STATE_FILE" 2>/dev/null || true)"
  [[ "$state_status" == "UP" || "$state_status" == "SMOKE_PASS" || "$state_status" == "SMOKE_FAIL" ]] \
    || die 2 "夹具状态不是 UP：$state_status"
  [[ -d "$EVID_DIR" ]] || die 2 "证据目录不存在：$EVID_DIR"
  mkdir -p "$EVID_DIR/responses" "$EVID_DIR/logs"
  : >"$EVID_DIR/checks.jsonl"
  : >"$EVID_DIR/requests.log"
  : >"$EVID_DIR/commands.txt"
  {
    echo "# smoke 高层命令/断言（请求头与请求体不写入证据）"
    echo "runId=$RUN_ID"
    echo "curl --cacert <run>/certs/ca.crt --resolve ${TLS_HOST}:${TLS_PORT}:127.0.0.1 https://${TLS_HOST}:${TLS_PORT}<path>"
    echo "requests=anonymous-post-mcp, canonical-origin, untrusted-origin, get-mcp, invalid-protocol-version, cli-ping-no-origin"
    echo "requests+=ingress-get, ingress-put-no-credential, oversized-json, direct-inner-hop, slow-client, rate-limit, credential-sentinels"
    echo "assertions=status/headers/body + log-and-evidence leak scan"
  } >>"$EVID_DIR/commands.txt"
  rm -f "$EVID_DIR/logs/"*.log
  TMP_SMOKE="$(mktemp -d "${TMPDIR:-/tmp}/yaji-mcp-tls-smoke.XXXXXX")" || die 2 "无法创建 smoke 临时目录"
  chmod 700 "$TMP_SMOKE"
  SMOKE_TOTAL=0; SMOKE_PASS=0; SMOKE_FAIL_REQUIRED=0; SMOKE_BLOCK_REQUIRED=0
  SMOKE_SKIP=0; SMOKE_OPTIONAL_ISSUES=0
}

cleanup_smoke_tmp() {
  [[ -n "$TMP_SMOKE" && -d "$TMP_SMOKE" ]] && rm -rf "$TMP_SMOKE"
}

check_record() {
  local result="$1" id="$2" desc="$3" detail="${4:-}"
  python3 - "$EVID_DIR/checks.jsonl" "$id" "$result" "$desc" "$detail" <<'PY'
import json, re, sys
path, cid, result, desc, detail = sys.argv[1:6]
sens = re.compile(r"(?i)(?<![A-Za-z0-9_])(authorization|x-yaji-transfer-token|access_token|refresh_token)(?![A-Za-z0-9_])")
with open(path, "a", encoding="utf-8") as f:
    f.write(json.dumps({
        "id": cid,
        "result": result,
        "description": sens.sub("[redacted]", desc),
        "detail": sens.sub("[redacted]", detail),
    }, ensure_ascii=False) + "\n")
PY
  SMOKE_TOTAL=$((SMOKE_TOTAL + 1))
  case "$result" in
    PASS) SMOKE_PASS=$((SMOKE_PASS + 1)) ;;
    FAIL) SMOKE_FAIL_REQUIRED=$((SMOKE_FAIL_REQUIRED + 1)) ;;
    BLOCKED) SMOKE_BLOCK_REQUIRED=$((SMOKE_BLOCK_REQUIRED + 1)) ;;
    SKIP) SMOKE_SKIP=$((SMOKE_SKIP + 1)) ;;
    *) ;;
  esac
  printf '%-7s %-34s %s\n' "$result" "$id" "$desc"
}

check_pass() { check_record PASS "$1" "$2" "${3:-}"; }
check_fail() { check_record FAIL "$1" "$2" "${3:-}"; }
check_skip() { check_record SKIP "$1" "$2" "${3:-}"; }
check_blocked() { check_record BLOCKED "$1" "$2" "${3:-}"; }
check_optional_blocked() {
  SMOKE_OPTIONAL_ISSUES=$((SMOKE_OPTIONAL_ISSUES + 1))
  check_record BLOCKED "$1" "$2" "（范围外，不计入本轮必需项）${3:-}"
  # check_record 默认把 BLOCKED 计入必需失败；范围外项回退该计数。
  SMOKE_BLOCK_REQUIRED=$((SMOKE_BLOCK_REQUIRED - 1))
}

probe() {
  local id="$1" label="$2" method="$3" path="$4"; shift 4
  local h="$TMP_SMOKE/${id}.headers" b="$TMP_SMOKE/${id}.body" e="$TMP_SMOKE/${id}.curl.err"
  local status
  status="$(curl -sS --cacert "$CA_CERT" --resolve "$TLS_HOST:$TLS_PORT:127.0.0.1" \
    --connect-timeout 5 --max-time 30 -X "$method" -D "$h" -o "$b" -w '%{http_code}' \
    "$@" "https://${TLS_HOST}:${TLS_PORT}${path}" 2>"$e" || true)"
  [[ "$status" =~ ^[0-9]{3}$ ]] || status="000"
  RESP_STATUS="$status"
  RESP_HEADERS="$h"
  RESP_BODY="$b"
  RESP_PATH="${path%%\?*}"
  RESP_LABEL="$label"
  printf '%s\t%s %s\tstatus=%s\n' "$id" "$method" "$RESP_PATH" "$status" >>"$EVID_DIR/requests.log"
}

record_response() {
  python3 - "$EVID_DIR/responses/$1.json" "$1" "$RESP_LABEL" "$RESP_METHOD" "$RESP_PATH" \
    "$RESP_STATUS" "$RESP_HEADERS" "$RESP_BODY" <<'PY'
import json, re, sys
out, cid, label, method, path, status, headers_path, body_path = sys.argv[1:9]
sens = re.compile(r"(?i)(?<![A-Za-z0-9_])(authorization|x-yaji-transfer-token|access_token|refresh_token)(?![A-Za-z0-9_])")
def clean(s):
    return sens.sub("[redacted]", s)
allow = {"content-type", "www-authenticate", "allow", "cache-control", "x-request-id",
         "x-yaji-tls-edge", "x-yaji-tls-frontend", "content-length", "retry-after",
         "location", "server"}
blocks, cur = [], {}
try:
    lines = open(headers_path, encoding="utf-8", errors="replace").read().splitlines()
except OSError:
    lines = []
for line in lines:
    if not line.strip():
        if cur:
            blocks.append(cur); cur = {}
        continue
    if line.lower().startswith("http/"):
        if cur:
            blocks.append(cur)
        cur = {}
        continue
    if ":" in line:
        k, v = line.split(":", 1)
        cur[k.strip().lower()] = v.strip()
if cur:
    blocks.append(cur)
hdrs = blocks[-1] if blocks else {}
try:
    raw = open(body_path, "rb").read()
except OSError:
    raw = b""
text = raw.decode("utf-8", errors="replace")
truncated = len(text) > 4096
text = text[:4096]
data = {
    "id": cid,
    "label": clean(label),
    "method": method,
    "path": clean(path),
    "status": int(status) if status.isdigit() else 0,
    "headers": {k: clean(v)[:1024] for k, v in hdrs.items() if k in allow},
    "body": clean(text),
    "bodyTruncated": truncated,
}
with open(out, "w", encoding="utf-8") as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
PY
}

header_get() {
  python3 - "$1" "$2" <<'PY'
import sys
path, name = sys.argv[1], sys.argv[2].lower()
val = ""
try:
    lines = open(path, encoding="utf-8", errors="replace").read().splitlines()
except OSError:
    lines = []
for line in lines:
    if ":" in line:
        k, v = line.split(":", 1)
        if k.strip().lower() == name:
            val = v.strip()
print(val)
PY
}

json_get() {
  python3 - "$1" "$2" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print("")
    sys.exit(0)
for part in sys.argv[2].split("."):
    if isinstance(cur, list):
        try:
            cur = cur[int(part)]
        except Exception:
            cur = None; break
    elif isinstance(cur, dict):
        cur = cur.get(part)
    else:
        cur = None; break
if cur is None:
    print("")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
else:
    print(cur)
PY
}

smoke_blocked() {
  local rc="$1"; shift
  write_blocked_result "$rc" "$*"
  cleanup_smoke_tmp
  printf 'SMOKE_RESULT=BLOCKED rc=%s\n' "$rc"
  exit "$rc"
}

# ---------------------------------------------------------------------------
# smoke
# ---------------------------------------------------------------------------
cmd_smoke() {
  need_tools
  resolve_state
  begin_smoke

  local edge_cid front_cid code
  edge_cid="$(compose_cmd ps -q edge 2>/dev/null || true)"
  front_cid="$(compose_cmd ps -q frontend 2>/dev/null || true)"
  [[ -n "$edge_cid" && -n "$front_cid" ]] || smoke_blocked 2 "edge/frontend 容器未运行"
  code="$(tls_health_code)"
  [[ "$code" == "200" ]] || smoke_blocked 2 "TLS 入口 /healthz 不可用（${code:-000}）"

  printf 'SMOKE_START runId=%s origin=%s\n' "$RUN_ID" "$TLS_ORIGIN"

  # ---- 1. TLS 终止 → edge → frontend → yajid 全链路 ----
  RESP_METHOD="GET"
  probe "CHAIN-HEALTH" "TLS health through both nginx hops" "GET" "/healthz"
  record_response "CHAIN-HEALTH"
  local hop_edge hop_front inst
  hop_edge="$(header_get "$RESP_HEADERS" "x-yaji-tls-edge")"
  hop_front="$(header_get "$RESP_HEADERS" "x-yaji-tls-frontend")"
  inst="$(json_get "$RESP_BODY" instance)"
  if [[ "$RESP_STATUS" == "200" && "$hop_edge" == "1" && "$hop_front" == "1" && "$inst" == "$GA_INSTANCE" ]]; then
    check_pass "CHAIN-HEALTH" "TLS 入口经 edge+frontend 两跳到达隔离 yajid（instance=${GA_INSTANCE}）" \
      "status=200 edgeHop=${hop_edge} frontendHop=${hop_front}"
  else
    check_fail "CHAIN-HEALTH" "TLS 入口未按预期经过两跳到达隔离实例" \
      "status=${RESP_STATUS} edgeHop=${hop_edge} frontendHop=${hop_front} instance=${inst} want=${GA_INSTANCE}"
  fi

  # ---- 2. /mcp 的 canonical resource 元数据（HTTPS 路径） ----
  RESP_METHOD="GET"
  probe "MCP-PROTECTED-RESOURCE" "GET protected resource metadata via TLS" "GET" \
    "/.well-known/oauth-protected-resource/mcp"
  record_response "MCP-PROTECTED-RESOURCE"
  local md_resource md_auth
  md_resource="$(json_get "$RESP_BODY" resource)"
  md_auth="$(json_get "$RESP_BODY" authorization_servers.0)"
  if [[ "$RESP_STATUS" == "200" && "$md_resource" == "${TLS_ORIGIN}/mcp" && "$md_auth" == "$TLS_ORIGIN" ]]; then
    check_pass "MCP-PROTECTED-RESOURCE" "受保护的 /mcp resource 元数据指向 TLS canonical origin" \
      "resource=${md_resource}"
  else
    check_fail "MCP-PROTECTED-RESOURCE" "resource 元数据与 TLS canonical origin 不一致" \
      "status=${RESP_STATUS} resource=${md_resource} authorizationServers0=${md_auth}"
  fi

  # ---- 3. 无凭据 POST /mcp → 401 + WWW-Authenticate(resource_metadata=/mcp) ----
  cat >"$TMP_SMOKE/init.json" <<'JSON'
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"yaji-tls-smoke","version":"0"}}}
JSON
  RESP_METHOD="POST"
  probe "MCP-401-CHALLENGE" "anonymous POST /mcp initialize" "POST" "/mcp" \
    -H 'Content-Type: application/json' --data-binary "@$TMP_SMOKE/init.json"
  record_response "MCP-401-CHALLENGE"
  local www code_body expected_meta
  www="$(header_get "$RESP_HEADERS" "www-authenticate")"
  code_body="$(json_get "$RESP_BODY" error.code)"
  expected_meta="resource_metadata=\"${TLS_ORIGIN}/.well-known/oauth-protected-resource/mcp\""
  if [[ "$RESP_STATUS" == "401" && "$www" == Bearer* && "$www" == *"$expected_meta"* && "$code_body" == "invalid_token" ]]; then
    check_pass "MCP-401-CHALLENGE" "无凭据 → 401，WWW-Authenticate.resource_metadata 指向 ${TLS_ORIGIN}/mcp" \
      "status=401 error=${code_body}"
  else
    check_fail "MCP-401-CHALLENGE" "无凭据 401/challenge 不符合 MCP resource 元数据要求" \
      "status=${RESP_STATUS} error=${code_body} WWW-Authenticate=${www}"
  fi

  # ---- 4. 受信 canonical Origin 仍进入认证（不是 403） ----
  RESP_METHOD="POST"
  probe "MCP-ORIGIN-CANONICAL" "POST /mcp with canonical TLS Origin" "POST" "/mcp" \
    -H 'Content-Type: application/json' -H "Origin: ${TLS_ORIGIN}" \
    --data-binary "@$TMP_SMOKE/init.json"
  record_response "MCP-ORIGIN-CANONICAL"
  www="$(header_get "$RESP_HEADERS" "www-authenticate")"
  if [[ "$RESP_STATUS" == "401" && "$www" == *"$expected_meta"* ]]; then
    check_pass "MCP-ORIGIN-CANONICAL" "受信 canonical Origin 未被误拒（401 而非 403）" "status=401"
  else
    check_fail "MCP-ORIGIN-CANONICAL" "受信 canonical Origin 被错误拒绝或 challenge 异常" \
      "status=${RESP_STATUS}"
  fi

  # ---- 5. 错误 Origin → 403 且无 OAuth challenge ----
  RESP_METHOD="POST"
  probe "MCP-ORIGIN-DENY" "POST /mcp with untrusted Origin" "POST" "/mcp" \
    -H 'Content-Type: application/json' -H 'Origin: https://evil.invalid' \
    --data-binary "@$TMP_SMOKE/init.json"
  record_response "MCP-ORIGIN-DENY"
  www="$(header_get "$RESP_HEADERS" "www-authenticate")"
  code_body="$(json_get "$RESP_BODY" error.code)"
  if [[ "$RESP_STATUS" == "403" && "$code_body" == "origin_not_allowed" && -z "$www" ]]; then
    check_pass "MCP-ORIGIN-DENY" "错误 Origin → 403 且无 WWW-Authenticate（不诱导重授权）" \
      "status=403 error=${code_body}"
  else
    check_fail "MCP-ORIGIN-DENY" "错误 Origin 未被 403 拒绝或无 challenge 约束不满足" \
      "status=${RESP_STATUS} error=${code_body} WWW-Authenticate=${www:-<none>}"
  fi

  # ---- 6. GET /mcp → 405 ----
  RESP_METHOD="GET"
  probe "MCP-GET-405" "GET /mcp" "GET" "/mcp"
  record_response "MCP-GET-405"
  local allow_hdr
  allow_hdr="$(header_get "$RESP_HEADERS" "allow")"
  www="$(header_get "$RESP_HEADERS" "www-authenticate")"
  if [[ "$RESP_STATUS" == "405" && "$allow_hdr" == *POST* && -z "$www" ]]; then
    check_pass "MCP-GET-405" "GET /mcp → 405 且 Allow: POST" "status=405 allow=${allow_hdr}"
  else
    check_fail "MCP-GET-405" "GET /mcp 状态或 Allow 头不符合要求" \
      "status=${RESP_STATUS} allow=${allow_hdr}"
  fi

  # ---- 7. 无效 MCP-Protocol-Version → 400 ----
  RESP_METHOD="POST"
  probe "MCP-PROTOCOL-VERSION" "POST /mcp invalid protocol version" "POST" "/mcp" \
    -H 'Content-Type: application/json' -H 'MCP-Protocol-Version: 1999-01-01' \
    --data-binary "@$TMP_SMOKE/init.json"
  record_response "MCP-PROTOCOL-VERSION"
  code_body="$(json_get "$RESP_BODY" error.code)"
  if [[ "$RESP_STATUS" == "400" && "$code_body" == "unsupported_protocol_version" ]]; then
    check_pass "MCP-PROTOCOL-VERSION" "无效 MCP-Protocol-Version → 400" "status=400 error=${code_body}"
  else
    check_fail "MCP-PROTOCOL-VERSION" "无效协议版本未被 400 拒绝" \
      "status=${RESP_STATUS} error=${code_body}"
  fi

  # ---- 8. 无 Origin CLI 传输层可达 ----
  cat >"$TMP_SMOKE/ping.json" <<'JSON'
{"jsonrpc":"2.0","id":7,"method":"ping"}
JSON
  RESP_METHOD="POST"
  probe "CLI-PING-NO-ORIGIN" "POST /mcp ping without Origin (anonymous)" "POST" "/mcp" \
    -H 'Content-Type: application/json' --data-binary "@$TMP_SMOKE/ping.json"
  record_response "CLI-PING-NO-ORIGIN"
  local ctype
  ctype="$(header_get "$RESP_HEADERS" "content-type")"
  code_body="$(json_get "$RESP_BODY" error.code)"
  if [[ "$RESP_STATUS" == "401" && "$ctype" == *application/json* && "$code_body" == "invalid_token" ]]; then
    check_pass "CLI-PING-NO-ORIGIN" "无 Origin CLI 请求穿过 TLS/nginx 到达 yajid 认证层（401 为预期；鉴权未演练）" \
      "status=401 contentType=application/json"
  else
    check_fail "CLI-PING-NO-ORIGIN" "无 Origin CLI 请求未按预期到达 yajid 认证层" \
      "status=${RESP_STATUS} contentType=${ctype} error=${code_body}"
  fi
  check_skip "CLI-PING-AUTHENTICATED" "合法 MCP resource access token 的 ping（本轮不伪造/不复制 OAuth 凭据）" \
    "按 lead 指示仅验证传输层可达；未创建真实 OAuth MCP token，故不写 PASS"

  # ---- 8b. 通知入口：未认证通知必须先被拒绝；已认证通知无业务写入需真实 token，标 SKIP ----
  cat >"$TMP_SMOKE/notification.json" <<'JSON'
{"jsonrpc":"2.0","method":"notifications/initialized"}
JSON
  RESP_METHOD="POST"
  probe "MCP-NOTIFICATION-UNAUTH" "notification without credentials" "POST" "/mcp" \
    -H 'Content-Type: application/json' --data-binary "@$TMP_SMOKE/notification.json"
  record_response "MCP-NOTIFICATION-UNAUTH"
  code_body="$(json_get "$RESP_BODY" error.code)"
  if [[ "$RESP_STATUS" == "401" && "$code_body" == "invalid_token" ]]; then
    check_pass "MCP-NOTIFICATION-UNAUTH" "未认证通知被 401 拒绝，未进入通知/业务写入路径" \
      "status=401 error=${code_body}"
  else
    check_fail "MCP-NOTIFICATION-UNAUTH" "未认证通知未被 401 拒绝" \
      "status=${RESP_STATUS} error=${code_body}"
  fi
  check_skip "MCP-NOTIFICATION-NO-WRITE" "已认证通知不产生业务写入（需合法 MCP resource token）" \
    "未创建真实 OAuth MCP token，无法验证已认证通知路径；未伪造凭据，故不写 PASS"

  # ---- 9. ingress 入口经 TLS 只接受 PUT ----
  local ingress_path="/api/transfers/ingress/tls-smoke-$(ga_random_hex)"
  RESP_METHOD="GET"
  probe "INGRESS-GET-405" "GET ingress entry via TLS" "GET" "$ingress_path"
  record_response "INGRESS-GET-405"
  allow_hdr="$(header_get "$RESP_HEADERS" "allow")"
  if [[ "$RESP_STATUS" == "405" && "$allow_hdr" == *PUT* ]]; then
    check_pass "INGRESS-GET-405" "ingress 字节入口经 TLS 仅接受 PUT（GET → 405）" \
      "status=405 allow=${allow_hdr}"
  else
    check_fail "INGRESS-GET-405" "ingress 字节入口 GET 未返回 405/PUT" \
      "status=${RESP_STATUS} allow=${allow_hdr}"
  fi
  RESP_METHOD="PUT"
  probe "INGRESS-PUT-NO-CRED" "PUT ingress entry without transfer credential" "PUT" "$ingress_path" \
    -H 'Content-Type: application/octet-stream' --data-binary 'x'
  record_response "INGRESS-PUT-NO-CRED"
  if [[ "$RESP_STATUS" == "401" || "$RESP_STATUS" == "403" ]]; then
    check_pass "INGRESS-PUT-NO-CRED" "ingress 字节入口无凭据 PUT 被拒绝（401/403，不是 2xx）" \
      "status=${RESP_STATUS}"
  else
    check_fail "INGRESS-PUT-NO-CRED" "ingress 字节入口无凭据 PUT 未被拒绝" \
      "status=${RESP_STATUS}"
  fi
  check_optional_blocked "INGRESS-PLAINTEXT-UNTRUSTED-403" \
    "非受信明文直连 ingress 期望 403" \
    "yajid 仅监听 127.0.0.1，容器/宿主 loopback 均被产品视为隔离可信；无法在不放宽监听的前提下构造非受信明文源，故未验证"

  # ---- 10. 代理拒绝超大 JSON → 413（在 edge 层） ----
  python3 - "$TMP_SMOKE/oversize.json" <<'PY'
import sys
payload = '{"jsonrpc":"2.0","id":9,"method":"ping","padding":"' + 'x' * (3 * 1024 * 1024) + '"}'
open(sys.argv[1], "w", encoding="utf-8").write(payload)
PY
  RESP_METHOD="POST"
  probe "PROXY-413-OVERSIZE" "POST /mcp oversized JSON via TLS" "POST" "/mcp" \
    -H 'Content-Type: application/json' --data-binary "@$TMP_SMOKE/oversize.json"
  record_response "PROXY-413-OVERSIZE"
  local edge_hdr front_hdr
  edge_hdr="$(header_get "$RESP_HEADERS" "x-yaji-tls-edge")"
  front_hdr="$(header_get "$RESP_HEADERS" "x-yaji-tls-frontend")"
  if [[ "$RESP_STATUS" == "413" && "$edge_hdr" == "1" && -z "$front_hdr" ]]; then
    check_pass "PROXY-413-OVERSIZE" "超大 JSON 在 edge 代理层被 413 拒绝（未进入内层/yajid）" \
      "status=413 edgeHop=1 frontendHop=<none>"
  else
    check_fail "PROXY-413-OVERSIZE" "超大 JSON 未被 edge 层 413 拒绝" \
      "status=${RESP_STATUS} edgeHop=${edge_hdr:-<none>} frontendHop=${front_hdr:-<none>}"
  fi

  # ---- 11. 内层 nginx 只信任 edge 上一跳 ----
  local network direct_out
  network="$(docker network ls --filter "label=com.docker.compose.project=${PROJECT}" \
    --format '{{.Name}}' 2>/dev/null | head -1)"
  if [[ -n "$network" ]] && docker run --rm --network "$network" "$NGINX_IMAGE" \
      sh -c 'wget -S -O /dev/null http://frontend/healthz' >"$TMP_SMOKE/direct-inner.log" 2>&1; then
    :
  fi
  direct_out="$(cat "$TMP_SMOKE/direct-inner.log" 2>/dev/null || true)"
  if grep -q '403 Forbidden' <<<"$direct_out"; then
    check_pass "INNER-HOP-ONLY" "内层 frontend 拒绝非 edge 来源直连（403）" \
      "network=${network}"
  else
    check_fail "INNER-HOP-ONLY" "内层 frontend 未拒绝非 edge 来源直连" \
      "network=${network:-<none>} output=$(head -c 200 <<<"$direct_out" | tr '\n' ' ')"
  fi

  # ---- 12. 慢客户端：TLS 连接只发部分请求头，应在 client_header_timeout 内被关闭 ----
  local slow_res slow_pass slow_secs slow_detail
  slow_res="$(python3 - "$TLS_HOST" "$TLS_PORT" "$CA_CERT" <<'PY'
import socket, ssl, sys, time
host, port, ca = sys.argv[1], int(sys.argv[2]), sys.argv[3]
ctx = ssl.create_default_context(cafile=ca)
start = time.time()
try:
    sock = socket.create_connection(("127.0.0.1", port), timeout=5)
    ss = ctx.wrap_socket(sock, server_hostname=host)
    ss.sendall(("POST /mcp HTTP/1.1\r\nHost: %s:%d\r\nContent-Length: 100\r\n" % (host, port)).encode())
    time.sleep(12)
    ss.settimeout(3)
    try:
        data = ss.recv(4096)
        closed = (data == b"") or (b"408" in data) or (b"400" in data)
        detail = "recvBytes=%d closed=%s" % (len(data), closed)
    except socket.timeout:
        closed = False
        detail = "recvTimeout"
    except OSError as e:
        closed = True
        detail = "recvError=" + type(e).__name__
    ss.close()
except Exception as e:
    closed = False
    detail = "connectError=" + type(e).__name__
print(("PASS" if closed else "FAIL") + "\t%.1f\t%s" % (time.time() - start, detail))
PY
)"
  slow_pass="$(cut -f1 <<<"$slow_res")"
  slow_secs="$(cut -f2 <<<"$slow_res")"
  slow_detail="$(cut -f3 <<<"$slow_res")"
  if [[ "$slow_pass" == "PASS" ]]; then
    check_pass "PROXY-SLOW-CLIENT" "慢客户端（部分请求头）被 edge 超时关闭，未拖住代理" \
      "elapsed=${slow_secs}s ${slow_detail}"
  else
    check_fail "PROXY-SLOW-CLIENT" "慢客户端未被 edge 及时关闭" "elapsed=${slow_secs}s ${slow_detail}"
  fi

  # ---- 13. 凭据 sentinel 不进入日志/证据 ----
  local sent_auth sent_xfer sent_at sent_rt
  sent_auth="tls-smoke-auth-$(ga_random_hex)-$(ga_random_hex)"
  sent_xfer="tls-smoke-xfer-$(ga_random_hex)-$(ga_random_hex)"
  sent_at="tls-smoke-at-$(ga_random_hex)-$(ga_random_hex)"
  sent_rt="tls-smoke-rt-$(ga_random_hex)-$(ga_random_hex)"
  RESP_METHOD="POST"
  probe "LEAK-CRED-HEADER" "sentinel credential header through TLS" "POST" "/mcp" \
    -H 'Content-Type: application/json' \
    -H "Authorization: Bearer ${sent_auth}" \
    --data-binary "@$TMP_SMOKE/ping.json"
  record_response "LEAK-CRED-HEADER"
  RESP_METHOD="PUT"
  probe "LEAK-TRANSFER-HEADER" "sentinel transfer header via ingress" "PUT" \
    "/api/transfers/ingress/tls-smoke-$(ga_random_hex)" \
    -H 'Content-Type: application/octet-stream' \
    -H "X-Yaji-Transfer-Token: ${sent_xfer}" \
    --data-binary 'x'
  record_response "LEAK-TRANSFER-HEADER"
  RESP_METHOD="GET"
  probe "LEAK-QUERY-TOKEN" "sentinel query credentials on OAuth path" "GET" \
    "/oauth/authorize?client_id=tls-smoke&access_token=${sent_at}&refresh_token=${sent_rt}"
  record_response "LEAK-QUERY-TOKEN"

  # ---- 14. 代理限流 429 ----
  cat >"$TMP_SMOKE/rate-once.sh" <<EOF
#!/bin/sh
curl -sS --cacert '${CA_CERT}' --resolve '${TLS_HOST}:${TLS_PORT}:127.0.0.1' \\
  --connect-timeout 5 --max-time 15 -o /dev/null -w '%{http_code}\n' \\
  -X POST -H 'Content-Type: application/json' \\
  --data-binary '{"jsonrpc":"2.0","id":11,"method":"ping"}' \\
  'https://${TLS_HOST}:${TLS_PORT}/mcp'
EOF
  chmod 700 "$TMP_SMOKE/rate-once.sh"
  : >"$TMP_SMOKE/rate.codes"
  seq 1 120 | xargs -P 20 -n 1 "$TMP_SMOKE/rate-once.sh" >"$TMP_SMOKE/rate.codes" 2>/dev/null || true
  local n401 n429
  n401="$(grep -c '^401$' "$TMP_SMOKE/rate.codes" 2>/dev/null || true)"
  n429="$(grep -c '^429$' "$TMP_SMOKE/rate.codes" 2>/dev/null || true)"
  if [[ "${n429:-0}" -gt 0 && "${n401:-0}" -gt 0 ]]; then
    check_pass "PROXY-RATE-LIMIT-429" "edge /mcp 限流触发 429，其余请求仍按 401 处理" \
      "responses401=${n401} responses429=${n429}"
  else
    check_fail "PROXY-RATE-LIMIT-429" "edge /mcp 限流未按预期触发 429" \
      "responses401=${n401:-0} responses429=${n429:-0}"
  fi

  # ---- 15. 收集并扫描日志（nginx access + yajid） ----
  sleep 1
  local edge_log="$TMP_SMOKE/edge.log" front_log="$TMP_SMOKE/frontend.log" yajid_log="$TMP_SMOKE/yajid.log"
  docker logs "$edge_cid" >"$edge_log" 2>&1 || true
  docker logs "$front_cid" >"$front_log" 2>&1 || true
  if [[ -n "$GA_YAJID_LOG" && -f "$GA_YAJID_LOG" ]]; then
    tail -c 2000000 "$GA_YAJID_LOG" >"$yajid_log" 2>/dev/null || true
  else
    : >"$yajid_log"
  fi
  cat >"$RUNTIME_DIR/scan.py" <<'PY'
import os, re, sys
sentinels = [v for v in [
    os.environ.get("MCP_TLS_SENT_AUTH", ""),
    os.environ.get("MCP_TLS_SENT_XFER", ""),
    os.environ.get("MCP_TLS_SENT_AT", ""),
    os.environ.get("MCP_TLS_SENT_RT", ""),
] if v]
patterns = {
    "credentialHeader": re.compile(r"(?i)(?<![A-Za-z0-9_])authorization(?![A-Za-z0-9_])"),
    "transferHeader": re.compile(r"(?i)x-yaji-transfer-token"),
    "accessTokenParam": re.compile(r"(?i)(?<![A-Za-z0-9_])access_token(?![A-Za-z0-9_])"),
    "refreshTokenParam": re.compile(r"(?i)(?<![A-Za-z0-9_])refresh_token(?![A-Za-z0-9_])"),
}
counts = {k: 0 for k in patterns}
sent = 0
files = sys.argv[1:]
for path in files:
    try:
        data = open(path, "rb").read().decode("utf-8", "replace")
    except OSError:
        continue
    for k, rx in patterns.items():
        counts[k] += len(rx.findall(data))
    for s in sentinels:
        sent += data.count(s)
print("FILES=%d" % len(files))
for k in ("credentialHeader", "transferHeader", "accessTokenParam", "refreshTokenParam"):
    print("COUNT_%s=%d" % (k, counts[k]))
print("COUNT_sentinels=%d" % sent)
sys.exit(1 if (sent or any(counts.values())) else 0)
PY
  chmod 700 "$RUNTIME_DIR/scan.py"
  local scan_out scan_rc
  scan_out="$(MCP_TLS_SENT_AUTH="$sent_auth" MCP_TLS_SENT_XFER="$sent_xfer" \
    MCP_TLS_SENT_AT="$sent_at" MCP_TLS_SENT_RT="$sent_rt" \
    python3 "$RUNTIME_DIR/scan.py" "$edge_log" "$front_log" "$yajid_log" 2>/dev/null)"
  scan_rc=$?
  local c_cred c_xfer c_at c_rt c_sent
  c_cred="$(sed -n 's/^COUNT_credentialHeader=//p' <<<"$scan_out" | head -1)"
  c_xfer="$(sed -n 's/^COUNT_transferHeader=//p' <<<"$scan_out" | head -1)"
  c_at="$(sed -n 's/^COUNT_accessTokenParam=//p' <<<"$scan_out" | head -1)"
  c_rt="$(sed -n 's/^COUNT_refreshTokenParam=//p' <<<"$scan_out" | head -1)"
  c_sent="$(sed -n 's/^COUNT_sentinels=//p' <<<"$scan_out" | head -1)"
  if [[ "$scan_rc" == "0" ]]; then
    cp "$edge_log" "$EVID_DIR/logs/edge-access.log"
    cp "$front_log" "$EVID_DIR/logs/frontend-access.log"
    cp "$yajid_log" "$EVID_DIR/logs/yajid.log"
    check_pass "LEAK-LOGS" "edge/frontend/yajid 日志不含凭据头、OAuth token 查询参数或 sentinel" \
      "scanned=3 credential=${c_cred:-0} transfer=${c_xfer:-0} queryAt=${c_at:-0} queryRt=${c_rt:-0} sentinels=${c_sent:-0}"
  else
    # 即使失败也先脱敏再入证据（不得把泄漏原文写进证据）。
    MCP_TLS_SENT_AUTH="$sent_auth" MCP_TLS_SENT_XFER="$sent_xfer" \
      MCP_TLS_SENT_AT="$sent_at" MCP_TLS_SENT_RT="$sent_rt" \
      python3 - "$edge_log" "$front_log" "$yajid_log" <<'PY'
import os, re, sys
rx = re.compile(r"(?i)(?<![A-Za-z0-9_])(authorization|x-yaji-transfer-token|access_token|refresh_token)(?![A-Za-z0-9_])")
sentinels = [v for v in [os.environ.get("MCP_TLS_SENT_AUTH", ""), os.environ.get("MCP_TLS_SENT_XFER", ""),
                         os.environ.get("MCP_TLS_SENT_AT", ""), os.environ.get("MCP_TLS_SENT_RT", "")] if v]
for path in sys.argv[1:]:
    try:
        text = open(path, encoding="utf-8", errors="replace").read()
    except OSError:
        continue
    for s in sentinels:
        text = text.replace(s, "[redacted]")
    text = rx.sub("[redacted]", text)
    open(path + ".sanitized", "w", encoding="utf-8").write(text)
PY
    cp "$edge_log.sanitized" "$EVID_DIR/logs/edge-access.log" 2>/dev/null || true
    cp "$front_log.sanitized" "$EVID_DIR/logs/frontend-access.log" 2>/dev/null || true
    cp "$yajid_log.sanitized" "$EVID_DIR/logs/yajid.log" 2>/dev/null || true
    check_fail "LEAK-LOGS" "日志命中凭据/token sentinel（证据已脱敏，仍判失败）" \
      "credential=${c_cred:-0} transfer=${c_xfer:-0} queryAt=${c_at:-0} queryRt=${c_rt:-0} sentinels=${c_sent:-0}"
  fi

  # ---- 16. 日志格式自证：查询串/凭据头没有可记录字段，OAuth 路径脱敏 ----
  if grep -q '/oauth/\[redacted\]' "$EVID_DIR/logs/edge-access.log" 2>/dev/null; then
    check_pass "LEAK-LOG-FORMAT" "edge access log 使用归一化路径，OAuth 路径脱敏" \
      "oauthPathRedacted=1"
  else
    check_fail "LEAK-LOG-FORMAT" "edge access log 未观察到 OAuth 路径脱敏记录" "oauthPathRedacted=0"
  fi

  # ---- 17. 入口只暴露 TLS 端口 / frontend 不发布端口 ----
  local edge_pub front_pub
  edge_pub="$(docker port "$edge_cid" 2>/dev/null | tr '\n' ' ')"
  front_pub="$(docker port "$front_cid" 2>/dev/null | tr '\n' ' ')"
  if [[ "$edge_pub" == *"8443/tcp -> 127.0.0.1:${TLS_PORT}"* && -z "$front_pub" ]]; then
    check_pass "ENTRY-ONLY-TLS" "只发布 edge 的 TLS 端口；frontend 无宿主端口；预览/调试口不经入口" \
      "edge=${edge_pub% } frontend=<none>"
  else
    check_fail "ENTRY-ONLY-TLS" "入口端口暴露不符合预期" \
      "edge=${edge_pub:-<none>} frontend=${front_pub:-<none>}"
  fi

  # ---- 18. 隔离事实（独立 project / 库 / 桶 / 端口） ----
  if [[ "$PROJECT" != "$GA_PROJECT" && "$PROJECT" != "yaji" && "$GA_PROJECT" != "yaji" \
        && "$GA_DB_NAME" != "yaji" && "$GA_BUCKET" != "yaji" ]]; then
    check_pass "ISOLATION-FACTS" "独立 compose project、独立库/桶、随机端口；未使用共享 GA 资源" \
      "project=${PROJECT} gaProject=${GA_PROJECT} db=${GA_DB_NAME} bucket=${GA_BUCKET} tlsPort=${TLS_PORT} appPort=${GA_APP_PORT}"
  else
    check_fail "ISOLATION-FACTS" "隔离资源与共享 GA 资源重叠" \
      "project=${PROJECT} gaProject=${GA_PROJECT} db=${GA_DB_NAME} bucket=${GA_BUCKET}"
  fi

  # ---- 19. 最终证据扫描（仅计数，不回显命中内容） ----
  local final_out final_rc f_cred f_xfer f_at f_rt f_sent
  final_out="$(MCP_TLS_SENT_AUTH="$sent_auth" MCP_TLS_SENT_XFER="$sent_xfer" \
    MCP_TLS_SENT_AT="$sent_at" MCP_TLS_SENT_RT="$sent_rt" \
    find "$EVID_DIR" -type f ! -name 'leak-scan.json' -print0 | \
    xargs -0 python3 "$RUNTIME_DIR/scan.py" 2>/dev/null)"
  final_rc=$?
  f_cred="$(sed -n 's/^COUNT_credentialHeader=//p' <<<"$final_out" | head -1)"
  f_xfer="$(sed -n 's/^COUNT_transferHeader=//p' <<<"$final_out" | head -1)"
  f_at="$(sed -n 's/^COUNT_accessTokenParam=//p' <<<"$final_out" | head -1)"
  f_rt="$(sed -n 's/^COUNT_refreshTokenParam=//p' <<<"$final_out" | head -1)"
  f_sent="$(sed -n 's/^COUNT_sentinels=//p' <<<"$final_out" | head -1)"
  if [[ "$final_rc" == "0" ]]; then
    check_pass "LEAK-EVIDENCE" "证据目录不含凭据头/传输票据头/OAuth token 查询参数/sentinel" \
      "credential=0 transfer=0 queryAt=0 queryRt=0 sentinels=0"
  else
    check_fail "LEAK-EVIDENCE" "证据目录命中敏感模式（未回显命中内容）" \
      "credential=${f_cred:-0} transfer=${f_xfer:-0} queryAt=${f_at:-0} queryRt=${f_rt:-0} sentinels=${f_sent:-0}"
  fi

  # 写泄漏扫描摘要（只计数，不含模式原文）。
  python3 - "$EVID_DIR/leak-scan.json" "$scan_out" "$final_out" <<'PY'
import json, re, sys
def parse(text):
    out = {}
    for line in text.splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            out[k] = int(v) if v.isdigit() else v
    return out
logs = parse(sys.argv[2])
evid = parse(sys.argv[3])
data = {
    "logs": {
        "scannedFiles": logs.get("FILES", 0),
        "credentialHeaderMatches": logs.get("COUNT_credentialHeader", 0),
        "transferHeaderMatches": logs.get("COUNT_transferHeader", 0),
        "accessTokenParamMatches": logs.get("COUNT_accessTokenParam", 0),
        "refreshTokenParamMatches": logs.get("COUNT_refreshTokenParam", 0),
        "sentinelMatches": logs.get("COUNT_sentinels", 0),
    },
    "evidence": {
        "scannedFiles": evid.get("FILES", 0),
        "credentialHeaderMatches": evid.get("COUNT_credentialHeader", 0),
        "transferHeaderMatches": evid.get("COUNT_transferHeader", 0),
        "accessTokenParamMatches": evid.get("COUNT_accessTokenParam", 0),
        "refreshTokenParamMatches": evid.get("COUNT_refreshTokenParam", 0),
        "sentinelMatches": evid.get("COUNT_sentinels", 0),
    },
    "result": "PASS" if all(int(v) == 0 for v in [
        logs.get("COUNT_credentialHeader", 0), logs.get("COUNT_transferHeader", 0),
        logs.get("COUNT_accessTokenParam", 0), logs.get("COUNT_refreshTokenParam", 0),
        logs.get("COUNT_sentinels", 0), evid.get("COUNT_credentialHeader", 0),
        evid.get("COUNT_transferHeader", 0), evid.get("COUNT_accessTokenParam", 0),
        evid.get("COUNT_refreshTokenParam", 0), evid.get("COUNT_sentinels", 0),
    ]) else "FAIL",
}
json.dump(data, open(sys.argv[1], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY

  # ---- 结果 ----
  local overall="PASS" rc=0
  if [[ "$SMOKE_FAIL_REQUIRED" -gt 0 || "$SMOKE_BLOCK_REQUIRED" -gt 0 ]]; then
    overall="FAIL"; rc=1
  fi
  if [[ "$final_rc" != "0" ]]; then
    overall="FAIL"; rc=1
  fi
  write_smoke_outputs "$overall" "$rc"
  printf 'SMOKE_RESULT=%s checks=%s pass=%s fail=%s blocked=%s skip=%s optionalIssues=%s rc=%s\n' \
    "$overall" "$SMOKE_TOTAL" "$SMOKE_PASS" "$SMOKE_FAIL_REQUIRED" "$SMOKE_BLOCK_REQUIRED" \
    "$SMOKE_SKIP" "$SMOKE_OPTIONAL_ISSUES" "$rc"
  printf 'EVIDENCE_DIR=%s\n' "$EVID_DIR"
  cleanup_smoke_tmp
  exit "$rc"
}

write_smoke_outputs() {
  local overall="$1" rc="$2"
  python3 - "$EVID_DIR" "$RUN_ID" "$overall" "$rc" "$TLS_ORIGIN" "$PROJECT" "$GA_INSTANCE" <<'PY'
import json, os, re, sys
evid, run_id, overall, rc, origin, project, instance = sys.argv[1:8]
sens = re.compile(r"(?i)(?<![A-Za-z0-9_])(authorization|x-yaji-transfer-token|access_token|refresh_token)(?![A-Za-z0-9_])")
checks = []
with open(os.path.join(evid, "checks.jsonl"), encoding="utf-8") as f:
    for line in f:
        line = line.strip()
        if line:
            checks.append(json.loads(line))
counts = {"PASS": 0, "FAIL": 0, "BLOCKED": 0, "SKIP": 0}
for c in checks:
    counts[c["result"]] = counts.get(c["result"], 0) + 1
result = {
    "runId": run_id,
    "status": overall,
    "exitCode": int(rc),
    "tlsOrigin": origin,
    "isolatedComposeProject": project,
    "gaInstanceId": instance,
    "counts": counts,
    "checks": checks,
}
json.dump(result, open(os.path.join(evid, "result.json"), "w", encoding="utf-8"),
          ensure_ascii=False, indent=2)
with open(os.path.join(evid, "summary.md"), "w", encoding="utf-8") as f:
    f.write("# 远程 MCP TLS 隔离夹具 smoke — %s\n\n" % run_id)
    f.write("- 结果: **%s**（退出码 %s）\n" % (overall, rc))
    f.write("- TLS canonical origin: `%s`\n" % sens.sub("[redacted]", origin))
    f.write("- 隔离 compose project: `%s`；yajid instance: `%s`\n" % (project, instance))
    f.write("- 架构: 自签 TLS edge → 内层 frontend nginx（仅 allow edge IP）→ 隔离 yajid\n")
    f.write("- 已认证 MCP 路径（合法 resource token 的 CLI ping、已认证通知无写入）由同候选 "
            "`clients-tls-final` 证据覆盖；本 smoke 只验证 TLS 传输层与未认证/负例边界，"
            "相关 SKIP 不写 PASS。\n\n")
    f.write("| 结果 | 检查 | 说明 |\n|---|---|---|\n")
    for c in checks:
        desc = c["description"].replace("|", "\\|")
        detail = c["detail"].replace("|", "\\|")
        f.write("| %s | %s | %s |\n" % (c["result"], c["id"], desc + ("；" + detail if detail else "")))
    f.write("\n> SKIP/BLOCKED 项不计为 PASS；必需项全部 PASS 时整体才为 PASS。\n")
PY
}

# ---------------------------------------------------------------------------
# down
# ---------------------------------------------------------------------------
cmd_down() {
  need_tools
  resolve_state
  local compose_rc=0 ga_rc=0
  say "清理 edge/frontend compose project=${PROJECT}"
  compose_cmd down -v --remove-orphans >"$RUNTIME_DIR/compose-down.log" 2>&1 || compose_rc=$?
  say "清理隔离 ga-isolated-stack（${GA_PROJECT}）"
  if [[ -n "$GA_STATE_FILE" && -f "$GA_STATE_FILE" ]]; then
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$GA_STATE_FILE" \
      >"$RUNTIME_DIR/ga-down.log" 2>&1 || ga_rc=$?
  fi

  local resid_c resid_n resid_v ga_c ga_n ga_v port_ok=1 key_gone=1
  resid_c="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${PROJECT}-" || true)"
  resid_n="$(docker network ls --format '{{.Name}}' 2>/dev/null | grep -c "^${PROJECT}_" || true)"
  resid_v="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "^${PROJECT}_" || true)"
  ga_c=0; ga_n=0; ga_v=0
  if [[ -n "$GA_PROJECT" ]]; then
    ga_c="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${GA_PROJECT}-" || true)"
    ga_n="$(docker network ls --format '{{.Name}}' 2>/dev/null | grep -c "^${GA_PROJECT}_" || true)"
    ga_v="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "^${GA_PROJECT}_" || true)"
  fi
  # 私钥在清理过程中先删除；证书（公钥）可保留用于核对。
  rm -f "$CERT_DIR/ca.key" "$CERT_DIR/server.key" 2>/dev/null || true
  key_gone=1
  [[ ! -e "$CERT_DIR/server.key" && ! -e "$CERT_DIR/ca.key" ]] || key_gone=0
  wait_port_released "$TLS_PORT" || port_ok=0

  local failed=0
  [[ "$compose_rc" == "0" && "$ga_rc" == "0" ]] || failed=1
  [[ "$resid_c" == "0" && "$resid_n" == "0" && "$resid_v" == "0" ]] || failed=1
  [[ "$ga_c" == "0" && "$ga_n" == "0" && "$ga_v" == "0" ]] || failed=1
  [[ "$port_ok" == "1" ]] || failed=1
  [[ "$key_gone" == "1" ]] || failed=1

  local result="PASS"
  [[ "$failed" == "0" ]] || result="FAIL"
  if [[ -d "$EVID_DIR" ]]; then
    {
      echo "cleanedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
      echo "runId=$RUN_ID"
      echo "project=$PROJECT"
      echo "gaProject=$GA_PROJECT"
      echo "composeDownRc=$compose_rc"
      echo "gaDownRc=$ga_rc"
      echo "residualContainers=$resid_c"
      echo "residualNetworks=$resid_n"
      echo "residualVolumes=$resid_v"
      echo "gaResidualContainers=$ga_c"
      echo "gaResidualNetworks=$ga_n"
      echo "gaResidualVolumes=$ga_v"
      echo "tlsPortReleased=$port_ok"
      echo "privateKeysRemoved=$key_gone"
      echo "result=$result"
    } >"$EVID_DIR/cleanup.txt"
    chmod 600 "$EVID_DIR/cleanup.txt"
  fi

  # 私钥/sentinel 临时文件不留在 /tmp。
  if [[ "$KEEP" == "1" ]]; then
    rm -f "$RUNTIME_DIR/sentinels.env" 2>/dev/null || true
    rm -rf "$CERT_DIR" 2>/dev/null || true
    say "--keep：保留运行目录（已删除私钥/sentinel）：$RUNTIME_DIR"
  else
    if [[ -f "$RUNTIME_ROOT/latest" && "$(cat "$RUNTIME_ROOT/latest" 2>/dev/null)" == "$STATE_FILE" ]]; then
      rm -f "$RUNTIME_ROOT/latest"
    fi
    safe_rm_runtime
  fi
  if [[ "$failed" != "0" ]]; then
    printf 'CLEANUP_RESULT=FAIL composeRc=%s gaRc=%s containers=%s networks=%s volumes=%s gaContainers=%s gaNetworks=%s gaVolumes=%s\n' \
      "$compose_rc" "$ga_rc" "$resid_c" "$resid_n" "$resid_v" "$ga_c" "$ga_n" "$ga_v" >&2
    exit 1
  fi
  printf 'CLEANUP_RESULT=PASS containers=0 networks=0 volumes=0 gaContainers=0 gaNetworks=0 gaVolumes=0 tlsPortReleased=1\n'
  exit 0
}

# ---------------------------------------------------------------------------
# status
# ---------------------------------------------------------------------------
cmd_status() {
  resolve_state
  printf 'runId=%s\n' "$RUN_ID"
  printf 'status=%s\n' "$(sed -n 's/^MCP_TLS_STATUS=//p' "$STATE_FILE")"
  printf 'tlsOrigin=%s\n' "$TLS_ORIGIN"
  printf 'project=%s\n' "$PROJECT"
  printf 'gaProject=%s\n' "$GA_PROJECT"
  printf 'instance=%s\n' "$GA_INSTANCE"
  printf 'edge=%s\n' "$(compose_cmd ps --status running --services 2>/dev/null | tr '\n' ',' || true)"
  printf 'healthz=%s\n' "$(tls_health_code)"
  printf 'stateFile=%s\n' "$STATE_FILE"
}

# ---------------------------------------------------------------------------
# run
# ---------------------------------------------------------------------------
cmd_run() {
  local rid="${RUN_ID:-$(new_run_id)}"
  RUN_ID="$rid"
  local up_args=(up --run-id "$rid")
  [[ -n "$TLS_HOST_OPT" ]] && up_args+=(--host "$TLS_HOST_OPT")
  [[ -n "$TLS_PORT_OPT" ]] && up_args+=(--tls-port "$TLS_PORT_OPT")
  local rc=0 down_rc=0
  local state="$RUNTIME_ROOT/$rid/state.env"
  bash "$0" "${up_args[@]}" || rc=$?
  if [[ "$rc" == "0" ]]; then
    bash "$0" smoke --state "$state" || rc=$?
    if [[ "$KEEP" == "1" ]]; then
      bash "$0" down --state "$state" --keep || down_rc=$?
    else
      bash "$0" down --state "$state" || down_rc=$?
    fi
  fi
  if [[ "$rc" == "0" && "$down_rc" != "0" ]]; then
    rc="$down_rc"
  fi
  exit "$rc"
}

# ---------------------------------------------------------------------------
# 入口
# ---------------------------------------------------------------------------
[[ $# -gt 0 ]] || { usage >&2; exit 4; }
CMD="$1"; shift
case "$CMD" in
  up|smoke|down|run|status) ;;
  -h|--help|help) usage; exit 0 ;;
  *) usage >&2; exit 4 ;;
esac
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) RUN_ID="${2:-}"; shift 2 ;;
    --state) STATE_IN="${2:-}"; shift 2 ;;
    --host) TLS_HOST_OPT="${2:-}"; shift 2 ;;
    --tls-port) TLS_PORT_OPT="${2:-}"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die 4 "未知参数：$1" ;;
  esac
done

case "$CMD" in
  up) cmd_up ;;
  smoke) cmd_smoke ;;
  down) cmd_down ;;
  run) cmd_run ;;
  status) cmd_status ;;
esac
