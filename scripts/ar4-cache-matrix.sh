#!/usr/bin/env bash
# =============================================================================
# AR-4 多入口真实 TLS + 共享缓存矩阵（隔离夹具 + 可复跑证据）
#
# 目标（docs/verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md
# §2.1 / §4 AR-4；GA-CLOSEOUT-PLAN.md §3 AR-4）：
#   1. 用 scripts/ga-isolated-stack.sh 起独立 compose project（真实 PG + RustFS +
#      当前工作树 yajid、公开 seed 作品/版本；随机端口/库/桶/卷）；
#   2. 用 deploy/verify-cache/ 起独立 TLS 入口 + nginx proxy_cache 共享缓存层
#      （edge TLS 终止 + 缓存，frontend 内层，预览站独立 origin），证书只在
#      /tmp 运行目录生成；
#   3. 对包 dist、Registry packument/manifest/dist/files、works 文件正文、
#      下载票据兑换、独立 origin 预览、匿名对象桶直读跑 GET/HEAD/If-None-Match；
#   4. 覆盖治理态：关下载（多版本）、转私、下架、单版隔离/恢复、撤回、别名/标签、
#      缺失/损坏对象、源站不可达；断言策略拒绝时无错误 304/公共缓存头、缓存不回退
#      旧字节、凭证/特权结果不经共享缓存、旧票据在治理撤销后停止兑换；
#   5. 证据写新 run ID 目录（docs/verification/.../evidence-candidate/ar4/<run>），
#      脱敏、不覆盖旧证据；结束清理隔离 project/卷/网络并核对无残留。
#
# 用法：
#   bash scripts/ar4-cache-matrix.sh
#   bash scripts/ar4-cache-matrix.sh --run-id 20261203T120000Z-ar4
#   bash scripts/ar4-cache-matrix.sh --package /path/to/unpacked-rc   # bin/yajid
#   bash scripts/ar4-cache-matrix.sh --yajid-binary /path/to/yajid
#   bash scripts/ar4-cache-matrix.sh --expect-head <git-sha> [--keep]
#
#   --package DIR   解包目录（要求 DIR/bin/yajid 或 DIR/yajid）；用该二进制替换工作树
#                   构建产物并记录 sha256（源码/独立二进制模式）。
#   --yajid-binary  直接指定 yajid 二进制（同上）。
#   --package-state FILE
#                   实际解包镜像模式：FILE 为 scripts/ga-closeout/package-stack.sh up 输出
#                   的 state.env。跳过自建 ga-isolated-stack/yajid，复用包栈的实际
#                   app/frontend/preview 镜像端口与 DB；仍由本脚本提供真实 TLS edge +
#                   nginx proxy_cache 共享缓存，并把包 SHA/实际 image ID/迁移 head 绑定进证据。
#   --expect-package-sha SHA
#                   可选：校验发行包 tar.gz 的 SHA-256（package-state 模式）。
#   --expect-head   绑定候选源码 HEAD；实际 HEAD 不一致时拒绝产生错绑证据。
#   --keep          调试保留 /tmp 运行目录（隔离 docker 资源仍会清理）。
#
# 退出码：0 PASS；1 FAIL（矩阵/测试/清理/脱敏失败）；2 BLOCKED（前置或隔离资源
#         不可用）；3 夹具构建/启动失败（BLOCKED，证据写 result.txt）。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HERE="$ROOT/scripts/ar4-cache-matrix.sh"
DEPLOY_DIR="$ROOT/deploy/verify-cache"
MATRIX_PY="$DEPLOY_DIR/matrix.py"
EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/ar4"
RUNTIME_ROOT="${AR4_RUNTIME_ROOT:-${TMPDIR:-/tmp}/yaji-ar4-cache}"
NGINX_IMAGE="${AR4_NGINX_IMAGE:-nginx:alpine}"
APP_HOST="${AR4_APP_HOST:-yaji-ar4.test}"
PREVIEW_HOST="${AR4_PREVIEW_HOST:-preview.yaji-ar4.test}"

# 共享 ga-lib 仅用于随机数/空闲端口/受保护 project 常量；GA_OUT 指向本脚本 runtime，
# 避免误写 docs/verification/p4。
GA_OUT="$RUNTIME_ROOT/gate"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh" 2>/dev/null || {
  echo "FAIL 无法加载 scripts/ga-lib.sh" >&2
  exit 3
}

RUN_ID=""
KEEP=0
YAJID_BIN_OPT=""
PACKAGE_DIR=""
PACKAGE_STATE="${AR4_PACKAGE_STATE:-}"
EXPECT_PACKAGE_SHA="${AR4_EXPECT_PACKAGE_SHA:-}"
PACKAGE_MODE=0
PKG_VERSION=""
PKG_ARCH=""
PKG_GIT=""
PKG_ARCHIVE_SHA=""
PKG_PACKAGE_DIR=""
S3PROXY_NAME=""
S3PROXY_PORT=""
MATRIX_STATE_FILE=""
PKG_STACK_DOWNED=0
EXPECT_HEAD="${AR4_EXPECT_HEAD:-}"
EVID=""
RUNTIME=""
PROJECT=""
TLS_PORT=""
SUBNET=""
STATE_FILE=""
GA_PROJECT=""
APP_PORT=""
PREVIEW_PORT=""
BINARY_PATH=""
BINARY_SHA=""
BINARY_SOURCE=""
MATRIX_RC=""
GO_TEST_RC=""
FINAL_STATUS=""
CLEANED=0

ts() { date -u +%Y-%m-%dT%H:%M:%SZ; }

usage() { awk '/^# =+$/{n++; next} n==1{sub(/^# ?/,""); print}' "$0"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) RUN_ID="${2:-}"; shift 2 ;;
    --package) PACKAGE_DIR="${2:-}"; shift 2 ;;
    --yajid-binary) YAJID_BIN_OPT="${2:-}"; shift 2 ;;
    --package-state) PACKAGE_STATE="${2:-}"; shift 2 ;;
    --expect-package-sha) EXPECT_PACKAGE_SHA="${2:-}"; shift 2 ;;
    --expect-head) EXPECT_HEAD="${2:-}"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 4 ;;
  esac
done

if [[ -n "$PACKAGE_STATE" ]]; then
  PACKAGE_MODE=1
  [[ -f "$PACKAGE_STATE" ]] || die "package-state 文件不存在：$PACKAGE_STATE"
  [[ -z "$PACKAGE_DIR" && -z "$YAJID_BIN_OPT" ]] \
    || die "--package-state 不能与 --package/--yajid-binary 同时使用"
fi

log()  { printf '%s\n' "$*"; }
say()  { printf '\n== %s ==\n' "$*"; }
die()  { printf 'FAIL  %s\n' "$*" >&2; exit 2; }
log_cmd() {
  [[ -n "$EVID" && -d "$EVID" ]] || return 0
  printf '[%s] %s\n' "$(ts)" "$*" >>"$EVID/commands.log"
}
pre_check() {
  local result="$1" id="$2"; shift 2
  printf '%s\t%s\t%s\n' "$result" "$id" "$*" >>"$EVID/prechecks.tsv"
  printf '%-5s %-32s %s\n' "$result" "$id" "$*"
  log_cmd "check $result $id $*"
}
state_get() { sed -n "s/^$1=//p" "$STATE_FILE" 2>/dev/null | head -1; }

# 证据/运行目录：每次新 run ID，拒绝覆盖旧证据。
if [[ -z "$RUN_ID" ]]; then
  RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-ar4-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
fi
[[ "$RUN_ID" =~ ^[A-Za-z0-9._-]{6,80}$ ]] || die "非法 run ID：$RUN_ID"
EVID="$EVID_ROOT/$RUN_ID"
[[ ! -e "$EVID" ]] || die "证据目录已存在，拒绝覆盖旧证据：${EVID}（请使用新 run ID）"
mkdir -p "$EVID/config" "$EVID/bodies" || die "无法创建证据目录 $EVID"
: >"$EVID/commands.log"
: >"$EVID/prechecks.tsv"

RUNTIME="$(mktemp -d "${RUNTIME_ROOT}.XXXXXX")" || die "无法创建运行目录"
chmod 700 "$RUNTIME"
mkdir -p "$RUNTIME/conf" "$RUNTIME/certs" "$RUNTIME/stack-gate" "$RUNTIME/bin"
log_cmd "run-id=$RUN_ID script=scripts/ar4-cache-matrix.sh runtime=<tmp> evidence=$EVID"

# ---------------------------------------------------------------------------
# 清理：compose/隔离栈/进程/端口/临时目录；证据只记录脱敏结果。
# ---------------------------------------------------------------------------
cleanup_fixture() {
  [[ "$CLEANED" == "1" ]] && return 0
  CLEANED=1
  local failed=0
  if [[ -n "$RUNTIME" && -d "$RUNTIME" && -f "$RUNTIME/compose.env" ]]; then
    docker compose --env-file "$RUNTIME/compose.env" -p "$PROJECT" -f "$DEPLOY_DIR/compose.yml" \
      down -v --remove-orphans >>"$EVID/cleanup.log" 2>&1 || failed=$((failed+1))
  fi
  if [[ -n "$RUNTIME" && -f "$RUNTIME/yajid-ctl.sh" ]]; then
    bash "$RUNTIME/yajid-ctl.sh" stop >>"$EVID/cleanup.log" 2>&1 || true
  fi
  if [[ "$PACKAGE_MODE" != "1" && -n "$STATE_FILE" && -f "$STATE_FILE" ]]; then
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$STATE_FILE" >>"$EVID/cleanup.log" 2>&1 \
      || failed=$((failed+1))
  fi
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    if [[ -n "$S3PROXY_NAME" ]]; then
      docker rm -f "$S3PROXY_NAME" >>"$EVID/cleanup.log" 2>&1 || true
    fi
    if [[ "$PKG_STACK_DOWNED" != "1" && -n "$PACKAGE_STATE" && -f "$PACKAGE_STATE" ]]; then
      PKG_STACK_DOWNED=1
      # down 会删除包栈 runtime（state 文件所在目录），先取出证据目录再 down。
      local pkg_evid
      pkg_evid="$(sed -n 's/^GA_EVIDENCE_DIR=//p' "$PACKAGE_STATE" 2>/dev/null | head -1)"
      bash "$ROOT/scripts/ga-closeout/package-stack.sh" down --state "$PACKAGE_STATE" \
        >>"$EVID/cleanup.log" 2>&1 || failed=$((failed+1))
      if [[ -n "$pkg_evid" && -f "$pkg_evid/cleanup.txt" ]]; then
        cp -f "$pkg_evid/cleanup.txt" "$EVID/package-stack-cleanup.txt" 2>/dev/null || true
        grep -q 'cleanupResult=PASS' "$EVID/package-stack-cleanup.txt" 2>/dev/null \
          || { failed=$((failed+1)); echo "package-stack cleanup not PASS" >>"$EVID/cleanup.log"; }
      else
        failed=$((failed+1))
        echo "package-stack cleanup evidence missing（pkg_evid=${pkg_evid:-empty}）" >>"$EVID/cleanup.log"
      fi
    fi
  fi
  # 残留核对：本 run 的 project 前缀容器/卷/网络必须消失，TLS 端口必须释放。
  local residual=0
  if [[ -n "$PROJECT" ]] && docker ps -a --format '{{.Names}}' 2>/dev/null | grep -q "^${PROJECT}-"; then
    residual=$((residual+1)); echo "residual containers for $PROJECT" >>"$EVID/cleanup.log"
  fi
  if [[ "$PACKAGE_MODE" == "1" && -n "$GA_PROJECT" ]] \
     && docker ps -a --format '{{.Names}}' 2>/dev/null | grep -q "^${GA_PROJECT}-"; then
    residual=$((residual+1)); echo "residual package-stack containers for $GA_PROJECT" >>"$EVID/cleanup.log"
  fi
  if [[ -n "$PROJECT" ]] && docker volume ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_"; then
    residual=$((residual+1)); echo "residual volumes for $PROJECT" >>"$EVID/cleanup.log"
  fi
  if [[ -n "$PROJECT" ]] && docker network ls --format '{{.Name}}' 2>/dev/null | grep -q "^${PROJECT}_"; then
    residual=$((residual+1)); echo "residual networks for $PROJECT" >>"$EVID/cleanup.log"
  fi
  if [[ -n "$TLS_PORT" ]]; then
    local released=0 i
    for i in $(seq 1 20); do
      if port_released "$TLS_PORT"; then released=1; break; fi
      sleep 0.5
    done
    if [[ $released -ne 1 ]]; then
      residual=$((residual+1)); echo "TLS port $TLS_PORT still bound" >>"$EVID/cleanup.log"
    fi
  fi
  {
    echo "compose/stack cleanup failures=$failed"
    echo "residual containers/volumes/networks/ports=$residual"
    echo "isolated project=${PROJECT:-未创建}"
  } >>"$EVID/cleanup.log"
  if [[ $failed -eq 0 && $residual -eq 0 ]]; then
    pre_check PASS CLEANUP "隔离 project/卷/网络/端口已清理且无残留"
  else
    pre_check FAIL CLEANUP "清理失败=${failed} 残留=${residual}（见 cleanup.log）"
  fi
  return 0
}
cleanup_runtime() {
  [[ -n "$RUNTIME" && -d "$RUNTIME" ]] || return 0
  if [[ "$KEEP" == "1" ]]; then
    echo "runtime kept at $RUNTIME" >>"$EVID/cleanup.log" 2>/dev/null || true
    return 0
  fi
  rm -rf "$RUNTIME"
}
on_exit() {
  local rc=$?
  trap - EXIT
  cleanup_fixture || true
  cleanup_runtime || true
  # 清理后重新生成 summary/status，确保清理结果进入最终证据与退出码。
  if [[ -f "$MATRIX_PY" && -d "$EVID" ]]; then
    python3 "$MATRIX_PY" finalize "$EVID" "$rc" >>"$EVID/finalize.log" 2>&1
  fi
  local st=""
  st="$(cat "$EVID/status.txt" 2>/dev/null || echo "")"
  case "$st" in
    PASS) exit 0 ;;
    FAIL) exit 1 ;;
    BLOCKED) exit 3 ;;
    *) exit "$rc" ;;
  esac
}
trap on_exit EXIT

port_released() {
  python3 - "$1" <<'PY'
import socket, sys
port = int(sys.argv[1])
s = socket.socket()
try:
    s.bind(("127.0.0.1", port))
except OSError:
    print("busy")
    sys.exit(1)
finally:
    s.close()
print("free")
PY
}

need_tools() {
  local missing=0 t
  for t in docker curl openssl python3 go gofmt; do
    command -v "$t" >/dev/null 2>&1 || { echo "缺少工具：$t" >&2; missing=1; }
  done
  docker compose version >/dev/null 2>&1 || { echo "docker compose 不可用" >&2; missing=1; }
  docker info >/dev/null 2>&1 || { echo "docker daemon 不可用" >&2; missing=1; }
  [[ $missing -eq 0 ]] || return 1
  python3 - <<'PY' >/dev/null 2>&1 || { echo "python3 缺少 botocore（RustFS 签名读写需要）" >&2; return 1; }
import botocore.session
botocore.session.get_session().create_client("s3", endpoint_url="http://127.0.0.1:9",
    aws_access_key_id="x", aws_secret_access_key="y", region_name="us-east-1")
PY
}

pick_subnet() {
  local used i a b s
  used="$(docker network ls -q 2>/dev/null | while read -r id; do
    [[ -n "$id" ]] && docker network inspect "$id" --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}' 2>/dev/null
  done)"
  for _ in $(seq 1 90); do
    a=$((200 + RANDOM % 40)); b=$((2 + RANDOM % 250))
    s="10.${a}.${b}.0/24"
    [[ " ${used} " == *" ${s} "* ]] && continue
    printf '%s' "$s"; return 0
  done
  return 1
}

gen_certs() {
  local dir="$1"
  mkdir -p "$dir" && chmod 700 "$dir"
  cat >"$dir/openssl.cnf" <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:${APP_HOST},DNS:${PREVIEW_HOST},DNS:localhost,IP:127.0.0.1
EOF
  openssl genrsa -out "$dir/ca.key" 2048 >/dev/null 2>"$dir/openssl.err" || return 1
  openssl req -x509 -new -nodes -key "$dir/ca.key" -sha256 -days 30 \
    -subj "/CN=Yaji AR4 Verify CA" \
    -addext "basicConstraints=critical,CA:TRUE" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" \
    -out "$dir/ca.crt" >>"$dir/openssl.err" 2>&1 || return 1
  openssl genrsa -out "$dir/server.key" 2048 >>"$dir/openssl.err" 2>&1 || return 1
  openssl req -new -key "$dir/server.key" -subj "/CN=${APP_HOST}" \
    -out "$dir/server.csr" >>"$dir/openssl.err" 2>&1 || return 1
  openssl x509 -req -in "$dir/server.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" \
    -CAcreateserial -out "$dir/server.crt" -days 30 -sha256 -extfile "$dir/openssl.cnf" \
    >>"$dir/openssl.err" 2>&1 || return 1
  openssl verify -CAfile "$dir/ca.crt" "$dir/server.crt" >/dev/null 2>&1 || return 1
  chmod 600 "$dir/ca.key" "$dir/server.key" "$dir/server.csr" "$dir/openssl.cnf"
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
    return 1
  fi
}

tls_code() {
  local host="$1" path="${2:-/healthz}"
  curl -sS --cacert "$RUNTIME/certs/ca.crt" --resolve "$host:$TLS_PORT:127.0.0.1" \
    --max-time 4 -o /dev/null -w '%{http_code}' "https://$host:$TLS_PORT$path" 2>/dev/null || true
}

wait_code() {
  local want="$1" host="$2" path="${3:-/healthz}" tries="${4:-90}" code=""
  local i
  for i in $(seq 1 "$tries"); do
    code="$(tls_code "$host" "$path")"
    [[ "$code" == "$want" ]] && return 0
    sleep 0.5
  done
  echo "最后状态码=${code:-000} url=https://$host:$TLS_PORT$path" >&2
  return 1
}

write_yajid_ctl() {
  # 用隔离栈 state 中的环境重启 yajid，并把 canonical origin 固定到 TLS 入口、
  # 预览站 base URL 固定到独立 TLS origin（矩阵以真实入口为准）。
  local ctl="$RUNTIME/yajid-ctl.sh"
  local db s3ep s3ak s3sk bucket session inst devpass bin dir log
  db="$(state_get GA_DATABASE_URL)"; s3ep="$(state_get GA_S3_ENDPOINT)"
  s3ak="$(state_get GA_S3_ACCESS_KEY)"; s3sk="$(state_get GA_S3_SECRET_KEY)"
  bucket="$(state_get GA_S3_BUCKET)"; session="$(state_get GA_SESSION_SECRET)"
  inst="$(state_get GA_INSTANCE_ID)"; devpass="$(state_get GA_DEV_PASSWORD)"
  dir="$(state_get GA_BIN_DIR)"; log="$(state_get GA_YAJID_LOG)"
  bin="${BINARY_PATH:-$dir/yajid}"
  cat >"$ctl" <<EOF
#!/usr/bin/env bash
set -uo pipefail
APP_PORT='$APP_PORT'
PREVIEW_PORT='$PREVIEW_PORT'
BIN='$bin'
LOG='$log'
PIDFILE='$RUNTIME/yajid.pid'
start() {
  [[ -f "\$PIDFILE" ]] && kill -0 "\$(cat "\$PIDFILE")" 2>/dev/null && return 0
  : >"\$LOG"
  env YAJI_ADDR="127.0.0.1:\$APP_PORT" \\
      YAJI_PREVIEW_ADDR="127.0.0.1:\$PREVIEW_PORT" \\
      YAJI_PUBLIC_ORIGIN="https://${APP_HOST}:${TLS_PORT}" \\
      YAJI_PREVIEW_BASE_URL="https://${PREVIEW_HOST}:${TLS_PORT}" \\
      YAJI_DATABASE_URL='$db' \\
      YAJI_S3_ENDPOINT='$s3ep' YAJI_S3_ACCESS_KEY='$s3ak' YAJI_S3_SECRET_KEY='$s3sk' \\
      YAJI_S3_BUCKET='$bucket' YAJI_S3_REGION=us-east-1 \\
      YAJI_SESSION_SECRET='$session' YAJI_INSTANCE_ID='$inst' \\
      YAJI_MODE=intranet YAJI_PUBLISH_REVIEW=auto YAJI_TAKEDOWN_PUBLIC_STATUS=410 \\
      YAJI_DEV_SEED=1 YAJI_DEV_PASSWORD='$devpass' \\
      YAJI_ANALYTICS_ENABLED=true YAJI_RATE_LIMIT_ENABLED=true \\
      \$BIN >"\$LOG" 2>&1 &
  echo \$! >"\$PIDFILE"
  local i code=""
  for i in \$(seq 1 240); do
    code=\$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:\$APP_PORT/healthz" 2>/dev/null || true)
    [[ "\$code" == "200" ]] && return 0
    kill -0 "\$(cat "\$PIDFILE")" 2>/dev/null || return 1
    sleep 0.5
  done
  return 1
}
stop() {
  if [[ -f "\$PIDFILE" ]]; then
    local pid; pid=\$(cat "\$PIDFILE")
    if kill -0 "\$pid" 2>/dev/null; then
      kill "\$pid" 2>/dev/null
      for _ in \$(seq 1 40); do kill -0 "\$pid" 2>/dev/null || break; sleep 0.25; done
      kill -0 "\$pid" 2>/dev/null && kill -9 "\$pid" 2>/dev/null
    fi
    rm -f "\$PIDFILE"
  fi
}
status() {
  [[ -f "\$PIDFILE" ]] && kill -0 "\$(cat "\$PIDFILE")" 2>/dev/null && echo running || echo stopped
}
case "\${1:-}" in
  start) start ;;
  stop) stop ;;
  restart) stop; start ;;
  status) status ;;
  pid) cat "\$PIDFILE" 2>/dev/null ;;
  *) echo "usage: \$0 start|stop|restart|status|pid" >&2; exit 4 ;;
esac
EOF
  chmod 700 "$ctl"
}

compose_cmd() {
  docker compose --env-file "$RUNTIME/compose.env" -p "$PROJECT" -f "$DEPLOY_DIR/compose.yml" "$@"
}

write_compose_env() {
  {
    printf 'YAJI_CACHE_NGINX_IMAGE=%s\n' "$NGINX_IMAGE"
    printf 'YAJI_CACHE_FRONTEND_CONF=%s\n' "$RUNTIME/conf/frontend.conf"
    printf 'YAJI_CACHE_EDGE_CONF=%s\n' "$RUNTIME/conf/edge.conf"
    printf 'YAJI_CACHE_CERT_DIR=%s\n' "$RUNTIME/certs"
    printf 'YAJI_CACHE_TLS_PORT=%s\n' "$TLS_PORT"
    printf 'YAJI_CACHE_SUBNET=%s\n' "$SUBNET"
    printf 'YAJI_CACHE_EDGE_IP=%s\n' "$EDGE_IP"
    printf 'YAJI_CACHE_FRONTEND_IP=%s\n' "$FRONTEND_IP"
    printf 'YAJI_CACHE_APP_PORT=%s\n' "$APP_PORT"
    printf 'YAJI_CACHE_PREVIEW_PORT=%s\n' "$PREVIEW_PORT"
  } >"$RUNTIME/compose.env"
  chmod 600 "$RUNTIME/compose.env"
}

write_blocked_result() {
  local reason="$1"
  {
    echo "# AR-4 多入口 TLS + 共享缓存矩阵：BLOCKED"
    echo
    echo "- run ID：$RUN_ID"
    echo "- 原因：$reason"
    echo "- 生成时间：$(ts)"
    echo "- 说明：BLOCKED 不代表通过；见 commands.log / prechecks.tsv / cleanup.log。"
  } >"$EVID/result.txt"
  echo "BLOCKED" >"$EVID/status.txt"
}

abort_blocked() {
  local reason="$1"
  pre_check BLOCKED FIXTURE "$reason"
  write_blocked_result "$reason"
  log "BLOCKED - $reason"
  exit 3
}
abort_fail() {
  local reason="$1"
  pre_check FAIL FIXTURE "$reason"
  {
    echo "# AR-4 多入口 TLS + 共享缓存矩阵：FAIL"
    echo
    echo "- run ID：${RUN_ID}"
    echo "- 原因：${reason}"
    echo "- 生成时间：$(ts)"
    echo "- 说明：实际解包镜像/夹具前置校验失败，证据不得用于验收通过。"
  } >"$EVID/result.txt"
  echo "FAIL" >"$EVID/status.txt"
  log "FAIL - ${reason}"
  exit 1
}

# ---------------------------------------------------------------------------
# 实际解包镜像模式：复用 scripts/ga-closeout/package-stack.sh 的包栈，
# 仅叠加本脚本的真实 TLS edge + nginx proxy_cache 共享缓存层。
# ---------------------------------------------------------------------------
pkg_state_get() { sed -n "s/^$1=//p" "$PACKAGE_STATE" 2>/dev/null | head -1; }
pkg_env_get() { sed -n "s/^$1=//p" "$GA_COMPOSE_ENV" 2>/dev/null | head -1; }

write_package_ctl() {
  # 源站不可达注入：停止包栈 frontend 入口（nginx 秒级停止，app/DB 保持运行），
  # 从而回源路径快速变为连接失败；edge 的新鲜缓存仍可在 TTL 内命中，
  # 到期后重验失败返回 5xx，恢复时启动 frontend 并按权威结果重新取字节。
  cat >"$RUNTIME/yajid-ctl.sh" <<EOF
#!/usr/bin/env bash
set -uo pipefail
COMPOSE=(docker compose --env-file '${GA_COMPOSE_ENV}' -p '${GA_PROJECT}' -f '${GA_COMPOSE_FILE}')
FRONTEND_NAME='${GA_PROJECT}-frontend-1'
stop() { "\${COMPOSE[@]}" stop --timeout 5 frontend >/dev/null 2>&1; }
start() {
  "\${COMPOSE[@]}" start frontend >/dev/null 2>&1 || return 1
  local i code=""
  for i in \$(seq 1 240); do
    code=\$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:${GA_WEB_PORT}/healthz" 2>/dev/null || true)
    [[ "\$code" == "200" ]] && return 0
    sleep 0.5
  done
  return 1
}
status() {
  if docker inspect -f '{{.State.Running}}' "\$FRONTEND_NAME" 2>/dev/null | grep -qx true; then echo running; else echo stopped; fi
}
case "\${1:-}" in
  start) start ;;
  stop) stop ;;
  restart) stop; start ;;
  status) status ;;
  pid) : ;;
  *) echo "usage: \$0 start|stop|restart|status" >&2; exit 4 ;;
esac
EOF
  chmod 700 "$RUNTIME/yajid-ctl.sh"
}

setup_s3_proxy() {
  local ak sk bucket net
  ak="$(pkg_env_get YAJI_S3_ACCESS_KEY)"
  sk="$(pkg_env_get YAJI_S3_SECRET_KEY)"
  bucket="$(grep -E 'YAJI_S3_BUCKET:' "$GA_COMPOSE_FILE" 2>/dev/null | head -1 | sed -E 's/.*YAJI_S3_BUCKET:[[:space:]]*//; s/[[:space:]]*$//')"
  [[ -n "$bucket" ]] || bucket="yaji"
  net="${GA_PROJECT}_default"
  [[ -n "$ak" && -n "$sk" ]] || { echo "缺少包栈 S3 凭据" >&2; return 2; }
  docker network inspect "$net" >/dev/null 2>&1 || { echo "包栈网络不存在：$net" >&2; return 2; }
  cat >"$RUNTIME/conf/s3-proxy.conf" <<'EOF'
events {}
stream {
    server {
        listen 9000;
        proxy_pass rustfs:9000;
    }
}
EOF
  S3PROXY_NAME="${PROJECT}-s3proxy"
  docker rm -f "$S3PROXY_NAME" >/dev/null 2>&1 || true
  if ! docker run -d --rm --name "$S3PROXY_NAME" --network "$net" -p "127.0.0.1::9000" \
      -v "$RUNTIME/conf/s3-proxy.conf:/etc/nginx/nginx.conf:ro" "$NGINX_IMAGE" \
      >>"$EVID/commands.log" 2>&1; then
    pre_check FAIL PRE-S3-PROXY "启动 S3 stream 代理失败（见 commands.log）"
    return 3
  fi
  local i code=""
  for i in $(seq 1 40); do
    S3PROXY_PORT="$(docker port "$S3PROXY_NAME" 9000/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    if [[ -z "$S3PROXY_PORT" ]]; then sleep 0.5; continue; fi
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:${S3PROXY_PORT}/${bucket}" 2>/dev/null || true)"
    [[ "$code" == "403" || "$code" == "401" ]] && break
    sleep 0.5
  done
  if [[ "$code" != "403" && "$code" != "401" ]]; then
    pre_check FAIL PRE-S3-PROXY "S3 代理匿名访问未返回拒绝（status=${code:-000}）"
    return 3
  fi
  {
    printf 'GA_S3_ENDPOINT=http://127.0.0.1:%s\n' "$S3PROXY_PORT"
    printf 'GA_S3_BUCKET=%s\n' "$bucket"
    printf 'GA_S3_ACCESS_KEY=%s\n' "$ak"
    printf 'GA_S3_SECRET_KEY=%s\n' "$sk"
    printf 'GA_DEV_PASSWORD=%s\n' "$GA_DEV_PASSWORD"
  } >"$RUNTIME/package-matrix-state.env"
  chmod 600 "$RUNTIME/package-matrix-state.env"
  pre_check PASS PRE-S3-PROXY "S3 stream 代理 127.0.0.1:${S3PROXY_PORT} → rustfs:9000（匿名访问 403；bucket=${bucket}）"
  return 0
}

setup_package_mode() {
  local k missing=0
  for k in GA_PROJECT GA_PACKAGE_DIR GA_PACKAGE_VERSION GA_PACKAGE_ARCH GA_WEB_PORT GA_PREVIEW_PORT \
           GA_MIGRATION_HEAD GA_PG_CONTAINER GA_COMPOSE_FILE GA_COMPOSE_ENV GA_TLS_ORIGIN \
           GA_CA_CERT GA_INSTANCE_ID GA_EVIDENCE_DIR; do
    [[ -n "$(pkg_state_get "$k")" ]] || { echo "package state 缺少 ${k}" >&2; missing=1; }
  done
  [[ $missing -eq 0 ]] || return 2
  # shellcheck disable=SC1090
  set -a; . "$PACKAGE_STATE"; set +a
  [[ "$GA_PROJECT" =~ ^yaji-gapkg-[0-9a-f]{8}$ ]] || return 2
  PKG_PACKAGE_DIR="$GA_PACKAGE_DIR"
  APP_PORT="$GA_WEB_PORT"
  PREVIEW_PORT="$GA_PREVIEW_PORT"
  MIG_HEAD="$GA_MIGRATION_HEAD"
  INSTANCE_ID="$GA_INSTANCE_ID"
  PKG_VERSION="$GA_PACKAGE_VERSION"
  PKG_ARCH="$GA_PACKAGE_ARCH"
  mkdir -p "$EVID/package"
  cp -f "$PKG_PACKAGE_DIR/VERSION" "$EVID/package/VERSION" 2>/dev/null || true
  cp -f "$PKG_PACKAGE_DIR/images.manifest.tsv" "$EVID/package/images.manifest.tsv" 2>/dev/null || true
  cp -f "$PKG_PACKAGE_DIR/SHA256SUMS" "$EVID/package/SHA256SUMS" 2>/dev/null || true
  if [[ -f "$GA_EVIDENCE_DIR/package-identity.txt" ]]; then
    cp -f "$GA_EVIDENCE_DIR/package-identity.txt" "$EVID/package/package-identity.txt" 2>/dev/null || true
  fi
  PKG_GIT="$(sed -n 's/^git_commit=//p' "$PKG_PACKAGE_DIR/VERSION" | tail -1)"
  PKG_DIRTY="$(sed -n 's/^git_dirty=//p' "$PKG_PACKAGE_DIR/VERSION" | tail -1)"
  if [[ "$PKG_GIT" == "$CODE_HEAD" && "$PKG_DIRTY" == "0" ]]; then
    pre_check PASS PRE-PACKAGE-COMMIT "包 git_commit=$PKG_GIT dirty=$PKG_DIRTY 与冻结工作树一致"
  else
    pre_check FAIL PRE-PACKAGE-COMMIT "包 git_commit=${PKG_GIT:-空} dirty=${PKG_DIRTY:-?} 与冻结工作树 HEAD=$CODE_HEAD 不一致"
    return 3
  fi
  if [[ "$PKG_ARCH" == "linux/arm64" ]]; then
    pre_check PASS PRE-PACKAGE-ARCH "包 arch=$PKG_ARCH version=$PKG_VERSION"
  else
    pre_check FAIL PRE-PACKAGE-ARCH "包 arch=${PKG_ARCH:-空}（期望 linux/arm64）"
    return 3
  fi
  local archive sha asize
  archive="${PKG_PACKAGE_DIR%/}/../$(basename "$PKG_PACKAGE_DIR").tar.gz"
  if [[ -f "$archive" ]]; then
    sha="$(python3 - "$archive" <<'PY'
import hashlib, sys
h = hashlib.sha256()
with open(sys.argv[1], "rb") as f:
    for chunk in iter(lambda: f.read(1 << 20), b""):
        h.update(chunk)
print(h.hexdigest())
PY
)"
    asize="$(stat -f%z "$archive" 2>/dev/null || stat -c%s "$archive" 2>/dev/null || echo 0)"
    PKG_ARCHIVE_SHA="$sha"
    if [[ -n "$EXPECT_PACKAGE_SHA" && "$sha" != "$EXPECT_PACKAGE_SHA" ]]; then
      pre_check FAIL PRE-PACKAGE-ARCHIVE "archive sha256=$sha 与 --expect-package-sha=$EXPECT_PACKAGE_SHA 不一致"
      return 3
    fi
    pre_check PASS PRE-PACKAGE-ARCHIVE "archive sha256=$sha size=$asize"
  else
    pre_check FAIL PRE-PACKAGE-ARCHIVE "缺少发行包 archive=${archive}"
    return 3
  fi
  local ref mid rest svc cname actual ok=1
  : >"$EVID/package/running-images.txt"
  while IFS=$'\t' read -r ref mid rest; do
    [[ -z "$ref" || "$ref" == \#* ]] && continue
    case "$ref" in
      yaji-app:*) svc=app ;;
      yaji-frontend:*) svc=frontend ;;
      postgres:*) svc=postgres ;;
      rustfs/*) svc=rustfs ;;
      *) continue ;;
    esac
    cname="${GA_PROJECT}-${svc}-1"
    actual="$(docker inspect -f '{{.Image}}' "$cname" 2>/dev/null || true)"
    printf '%s\tmanifest=%s\tcontainer=%s\tactual=%s\n' "$ref" "$mid" "$cname" "$actual" >>"$EVID/package/running-images.txt"
    if [[ "${actual#sha256:}" != "${mid#sha256:}" ]]; then
      ok=0
      echo "MISMATCH ${ref} want=${mid} actual=${actual}" >>"$EVID/package/running-images.txt"
    fi
  done <"$PKG_PACKAGE_DIR/images.manifest.tsv"
  if [[ $ok -eq 1 ]]; then
    pre_check PASS PRE-PACKAGE-IMAGES "app/frontend/postgres/rustfs 实际 image ID 与 images.manifest.tsv 一致"
  else
    pre_check FAIL PRE-PACKAGE-IMAGES "镜像 ID 与清单不一致（见 package/running-images.txt）"
    return 3
  fi
  BINARY_SHA="$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-app-1" 2>/dev/null)"
  BINARY_SOURCE="package-image:yaji-app:${PKG_VERSION}"
  BINARY_SIZE="docker-image"
  pre_check PASS PRE-BINARY "yajid source=${BINARY_SOURCE} image=${BINARY_SHA}"
  local code
  code="$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 5 "$GA_TLS_ORIGIN/healthz" 2>/dev/null || true)"
  if [[ "$code" == "200" ]]; then
    pre_check PASS PRE-STACK-UP "实际包栈就绪 project=${GA_PROJECT} TLS=${GA_TLS_ORIGIN}"
  else
    pre_check FAIL PRE-STACK-UP "包栈 TLS healthz=${code:-000}"
    return 3
  fi
  pre_check PASS PRE-STACK-ISOLATION "独立包栈 project=${GA_PROJECT}（yaji-gapkg- 前缀）"
  local pg_user pg_db head count users works
  read -r pg_user pg_db < <(python3 - "$GA_DATABASE_URL" <<'PY'
import sys
from urllib.parse import urlsplit
u = urlsplit(sys.argv[1])
print(u.username or "yaji", (u.path or "/yaji").lstrip("/") or "yaji")
PY
)
  local -a psql=(docker exec "$GA_PG_CONTAINER" psql -U "$pg_user" -d "$pg_db" -tAc)
  head="$("${psql[@]}" 'select coalesce(max(version),0) from schema_migrations' 2>/dev/null | tr -d '[:space:]')"
  count="$("${psql[@]}" 'select count(*) from schema_migrations' 2>/dev/null | tr -d '[:space:]')"
  users="$("${psql[@]}" 'select count(*) from users' 2>/dev/null | tr -d '[:space:]')"
  works="$("${psql[@]}" 'select count(*) from works' 2>/dev/null | tr -d '[:space:]')"
  if [[ "$head" == "$MIG_HEAD" && "$head" == "19" ]]; then
    pre_check PASS PRE-STACK-HEAD "实际包栈迁移 head=$head count=${count}（候选约定 19）"
  else
    pre_check FAIL PRE-STACK-HEAD "实际 head=${head:-空} state=${MIG_HEAD}（期望 19）"
    return 3
  fi
  MIG_COUNT="$count"
  SEED_USERS="$users"
  SEED_WORKS="$works"
  if [[ "${SEED_WORKS:-0}" -ge 10 && "${SEED_USERS:-0}" -ge 3 ]]; then
    pre_check PASS PRE-STACK-SEED "包栈 seed works=$SEED_WORKS users=${SEED_USERS}（合成数据）"
  else
    pre_check FAIL PRE-STACK-SEED "seed 不足 works=${SEED_WORKS:-0} users=${SEED_USERS:-0}"
    return 3
  fi
  local inst_json got_inst
  inst_json="$(curl -sS --cacert "$GA_CA_CERT" --max-time 5 "$GA_TLS_ORIGIN/api/auth/session" 2>/dev/null || true)"
  printf '%s' "$inst_json" >"$RUNTIME/package-session.json"
  got_inst="$(python3 - "$RUNTIME/package-session.json" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
    print((d.get("instance") or {}).get("id") or "")
except Exception:
    print("")
PY
)"
  if [[ "$got_inst" != "$INSTANCE_ID" ]]; then
    pre_check FAIL PRE-PACKAGE-INSTANCE "实例 ID 不匹配 got=${got_inst:-none} want=${INSTANCE_ID}"
    return 3
  fi
  pre_check PASS PRE-PACKAGE-INSTANCE "包栈实例 ID=${INSTANCE_ID}（经包 TLS）"
  write_package_ctl
  setup_s3_proxy || return 3
  MATRIX_STATE_FILE="$RUNTIME/package-matrix-state.env"
  {
    echo "# AR-4 实际解包镜像证据绑定（run ${RUN_ID}）"
    echo "packageVersion=${PKG_VERSION}"
    echo "packageArch=${PKG_ARCH}"
    echo "packageArchiveSha256=${PKG_ARCHIVE_SHA}"
    echo "packageGitCommit=${PKG_GIT}"
    echo "packageGitDirty=${PKG_DIRTY}"
    echo "migrationHead=${MIG_HEAD}"
    echo "migrationCount=${MIG_COUNT}"
    echo "appImageId=$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-app-1" 2>/dev/null)"
    echo "frontendImageId=$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-frontend-1" 2>/dev/null)"
    echo "postgresImageId=$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-postgres-1" 2>/dev/null)"
    echo "rustfsImageId=$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-rustfs-1" 2>/dev/null)"
    echo "packageStackEvidence=${GA_EVIDENCE_DIR}"
    echo "cacheTlsOrigin=https://${APP_HOST}:${TLS_PORT}（自签 CA 验收夹具；包栈自带 TLS=${GA_TLS_ORIGIN}）"
  } >"$EVID/package/identity-summary.txt"
  return 0
}

# ---------------------------------------------------------------------------
# 0) 前置：工具、隔离、受影响包 gofmt/vet/build
# ---------------------------------------------------------------------------
say "前置检查（工具/隔离/受影响包 gofmt/vet/build）"
if ! need_tools; then
  abort_blocked "缺少 docker/go/python(botocore)/curl/openssl 等必要工具"
fi
pre_check PASS PRE-TOOLS "docker compose/curl/openssl/python3(botocore)/go 可用"

CODE_HEAD="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
CODE_BRANCH="$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
CODE_DIRTY="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
SCRIPT_SHA="$(python3 - "$HERE" "$MATRIX_PY" <<'PY'
import hashlib, sys
for p in sys.argv[1:]:
    try:
        print(hashlib.sha256(open(p, "rb").read()).hexdigest())
    except OSError:
        print("missing")
PY
)"
log_cmd "git HEAD=$CODE_HEAD branch=$CODE_BRANCH dirtyFiles=$CODE_DIRTY"
if [[ -n "$EXPECT_HEAD" && "$CODE_HEAD" != "$EXPECT_HEAD" ]]; then
  abort_blocked "工作树 HEAD=$CODE_HEAD 与 --expect-head=$EXPECT_HEAD 不一致（拒绝错绑证据）"
fi
pre_check PASS PRE-BASELINE "git HEAD=$CODE_HEAD branch=$CODE_BRANCH dirtyFiles=$CODE_DIRTY"

# 受影响包静态门禁（gofmt 无输出、vet/build 通过）。
GOFMT_OUT="$(cd "$ROOT/backend" && gofmt -l internal/registry internal/mirror 2>&1)"
if [[ -z "$GOFMT_OUT" ]]; then
  pre_check PASS PRE-GOFMT "gofmt -l internal/registry internal/mirror 无输出"
else
  pre_check FAIL PRE-GOFMT "gofmt 未格式化文件：$GOFMT_OUT"
fi
if (cd "$ROOT/backend" && go vet ./internal/registry ./internal/mirror) >>"$EVID/config/go-vet.log" 2>&1; then
  pre_check PASS PRE-GOVET "go vet ./internal/registry ./internal/mirror 通过"
else
  pre_check FAIL PRE-GOVET "go vet 失败（见 config/go-vet.log）"
fi
if (cd "$ROOT/backend" && go build ./internal/registry ./internal/mirror) >>"$EVID/config/go-build.log" 2>&1; then
  pre_check PASS PRE-GOBUILD "go build ./internal/registry ./internal/mirror 通过"
else
  pre_check FAIL PRE-GOBUILD "go build 失败（见 config/go-build.log）"
fi

# 隔离端口/子网/token。
PROJECT="yaji-ar4-cache-$(python3 -c 'import secrets;print(secrets.token_hex(4))')"
[[ "$PROJECT" =~ ^yaji-ar4-cache-[0-9a-f]{8}$ ]] || abort_blocked "隔离 project 名不符合前缀：$PROJECT"
TLS_PORT="$(python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
)"
for p in "${GA_FORBIDDEN_PORTS[@]}"; do
  [[ "$TLS_PORT" == "$p" ]] && abort_blocked "TLS 端口命中共享端口：$TLS_PORT"
done
SUBNET="$(pick_subnet)" || abort_blocked "无法选择未占用的 docker 子网"
EDGE_IP="${SUBNET%.0/24}.10"
FRONTEND_IP="${SUBNET%.0/24}.20"
pre_check PASS PRE-ISOLATION "独立 project=$PROJECT TLS=127.0.0.1:$TLS_PORT subnet=$SUBNET"

if [[ "$PACKAGE_MODE" == "1" ]]; then
  setup_package_mode
  PKG_RC=$?
  if [[ $PKG_RC -ne 0 ]]; then
    if [[ $PKG_RC -eq 2 ]]; then
      abort_blocked "package-state 不满足隔离/前置条件（rc=2）"
    else
      abort_fail "实际解包镜像包栈前置校验失败（rc=${PKG_RC}）"
    fi
  fi
fi

# 解析 yajid 二进制来源（工作树构建 / --package / --yajid-binary）。
if [[ "$PACKAGE_MODE" != "1" && -n "$PACKAGE_DIR" ]]; then
  [[ -d "$PACKAGE_DIR" ]] || abort_blocked "--package 目录不存在：$PACKAGE_DIR"
  for cand in "$PACKAGE_DIR/bin/yajid" "$PACKAGE_DIR/yajid"; do
    [[ -x "$cand" ]] && { YAJID_BIN_OPT="$cand"; break; }
  done
  [[ -n "$YAJID_BIN_OPT" ]] || abort_blocked "--package 目录缺少 bin/yajid 或 yajid"
fi
if [[ -z "${BINARY_SOURCE:-}" ]]; then BINARY_SOURCE="worktree-build"; fi
if [[ "$PACKAGE_MODE" != "1" && -n "$YAJID_BIN_OPT" ]]; then
  [[ -x "$YAJID_BIN_OPT" ]] || abort_blocked "--yajid-binary 不存在或不可执行：$YAJID_BIN_OPT"
  BINARY_PATH="$(cd "$(dirname "$YAJID_BIN_OPT")" && pwd)/$(basename "$YAJID_BIN_OPT")"
  BINARY_SHA="$(python3 - "$BINARY_PATH" <<'PY'
import hashlib, sys
print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())
PY
)"
  BINARY_SOURCE="external"
  log_cmd "external yajid binary=$BINARY_PATH sha256=$BINARY_SHA"
fi

say "生成自签 CA/服务器证书（仅 /tmp）"
if ! gen_certs "$RUNTIME/certs"; then
  abort_blocked "自签 CA/服务器证书生成失败（见 /tmp 运行目录 openssl.err）"
fi
CA_FP="$(openssl x509 -in "$RUNTIME/certs/server.crt" -noout -fingerprint -sha256 2>/dev/null | sed 's/^.*=//')"
pre_check PASS PRE-TLS-CERT "TLS 证书 SAN=${APP_HOST},${PREVIEW_HOST},localhost,127.0.0.1 fp=${CA_FP:0:16}…"

# ---------------------------------------------------------------------------
# 1) 隔离栈（PG + RustFS + 当前工作树 yajid + seed）或实际解包镜像包栈
# ---------------------------------------------------------------------------
if [[ "$PACKAGE_MODE" == "1" ]]; then
  say "实际解包镜像模式：复用 package-stack 包栈（跳过自建 ga-isolated-stack/yajid）"
else
say "启动隔离栈（独立 compose project/PG/RustFS/yajid；canonical origin=HTTPS）"
log_cmd "bash scripts/ga-isolated-stack.sh up --role ar4cache (GA_OUT=<runtime>/stack-gate)"
GA_OUT="$RUNTIME/stack-gate" GA_STACK_PUBLIC_ORIGIN="https://${APP_HOST}:${TLS_PORT}" \
  bash "$ROOT/scripts/ga-isolated-stack.sh" up --role ar4cache >"$RUNTIME/stack-up.log" 2>&1
STACK_RC=$?
log_cmd "  -> ga-isolated-stack up rc=$STACK_RC"
STATE_FILE="$(sed -n 's/^STATE_FILE=//p' "$RUNTIME/stack-up.log" | tail -1)"
if [[ $STACK_RC -ne 0 || -z "$STATE_FILE" || ! -f "$STATE_FILE" ]]; then
  tail -30 "$RUNTIME/stack-up.log" >>"$EVID/commands.log" 2>/dev/null || true
  abort_blocked "隔离栈启动失败（rc=${STACK_RC}），见 commands.log"
fi
GA_PROJECT="$(state_get GA_PROJECT)"
APP_PORT="$(state_get GA_APP_PORT)"
PREVIEW_PORT="$(state_get GA_PREVIEW_PORT)"
MIG_HEAD="$(state_get GA_MIGRATION_HEAD)"
MIG_COUNT="$(state_get GA_MIGRATION_COUNT)"
SEED_USERS="$(state_get GA_SEED_USERS)"
SEED_WORKS="$(state_get GA_SEED_WORKS)"
INSTANCE_ID="$(state_get GA_INSTANCE_ID)"
GA_PUBLIC_ORIGIN="$(state_get GA_PUBLIC_ORIGIN)"
[[ -n "$GA_PROJECT" && -n "$APP_PORT" && -n "$PREVIEW_PORT" && -n "$INSTANCE_ID" ]] \
  || abort_blocked "隔离栈 state 缺少关键字段"
[[ "$GA_PROJECT" == "yaji" || "$GA_PROJECT" == "yaji-ga" ]] && abort_blocked "隔离栈命中受保护 project：$GA_PROJECT"
[[ "$GA_PUBLIC_ORIGIN" == "https://${APP_HOST}:${TLS_PORT}" ]] \
  || abort_blocked "隔离 yajid canonical origin 未指向 TLS 入口（got=${GA_PUBLIC_ORIGIN}）"
pre_check PASS PRE-STACK-UP "隔离 compose project=$GA_PROJECT app=$APP_PORT preview=$PREVIEW_PORT"
pre_check PASS PRE-STACK-ISOLATION "独立 project（非 yaji/yaji-ga）"
if [[ -n "$MIG_HEAD" && "$MIG_HEAD" -ge 17 ]]; then
  pre_check PASS PRE-STACK-HEAD "迁移 head=$MIG_HEAD count=$MIG_COUNT"
else
  pre_check FAIL PRE-STACK-HEAD "迁移 head=${MIG_HEAD:-空}（期望 >=17）"
fi
if [[ "${SEED_WORKS:-0}" -ge 10 && "${SEED_USERS:-0}" -ge 3 ]]; then
  pre_check PASS PRE-STACK-SEED "seed works=$SEED_WORKS users=$SEED_USERS"
else
  pre_check FAIL PRE-STACK-SEED "seed 不足 works=${SEED_WORKS:-0} users=${SEED_USERS:-0}"
fi

# 工作树构建产物 sha（若外部二进制则记录替换信息）。
if [[ -z "$BINARY_PATH" ]]; then
  BINARY_PATH="$(state_get GA_BIN_DIR)/yajid"
  [[ -x "$BINARY_PATH" ]] || abort_blocked "隔离栈未构建 yajid 二进制"
fi
if [[ -z "$BINARY_SHA" ]]; then
  BINARY_SHA="$(python3 - "$BINARY_PATH" <<'PY'
import hashlib, sys
print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())
PY
)"
fi
BINARY_SIZE="$(stat -f%z "$BINARY_PATH" 2>/dev/null || stat -c%s "$BINARY_PATH" 2>/dev/null || echo unknown)"
pre_check PASS PRE-BINARY "yajid source=$BINARY_SOURCE sha256=${BINARY_SHA:0:16}… size=$BINARY_SIZE"

say "重启 yajid：canonical origin 与预览 origin 都指向 TLS 入口"
write_yajid_ctl
# 先终止 ga-isolated-stack 启动的 yajid（state 中的 pid），再由 ctl 脚本以 TLS
# canonical origin / TLS 预览 origin 启动；否则旧进程会占用端口导致新配置未生效。
OLD_PID="$(state_get GA_YAJID_PID)"
if [[ -n "$OLD_PID" ]] && kill -0 "$OLD_PID" 2>/dev/null; then
  log_cmd "kill ga-lib yajid pid=${OLD_PID}（切换 canonical/preview origin）"
  kill "$OLD_PID" 2>/dev/null
  for i in $(seq 1 40); do
    kill -0 "$OLD_PID" 2>/dev/null || break
    sleep 0.25
  done
  if kill -0 "$OLD_PID" 2>/dev/null; then kill -9 "$OLD_PID" 2>/dev/null; fi
  for i in $(seq 1 20); do
    kill -0 "$OLD_PID" 2>/dev/null || break
    sleep 0.25
  done
fi
bash "$RUNTIME/yajid-ctl.sh" stop >>"$RUNTIME/yajid-ctl.log" 2>&1
if ! bash "$RUNTIME/yajid-ctl.sh" start >>"$RUNTIME/yajid-ctl.log" 2>&1; then
  tail -40 "$(state_get GA_YAJID_LOG)" >>"$RUNTIME/yajid-ctl.log" 2>/dev/null || true
  abort_blocked "重启 yajid（TLS canonical origin）失败"
fi
PID="$(bash "$RUNTIME/yajid-ctl.sh" pid)"
[[ -n "$PID" ]] || abort_blocked "yajid pid 缺失"
[[ "$PID" != "${OLD_PID:-}" ]] || abort_blocked "yajid pid 未切换（仍是旧进程）"
kill -0 "$PID" 2>/dev/null || abort_blocked "yajid 新进程未存活（pid=${PID}）"
# 实例 ID / 预览站健康
SESSION_JSON="$(curl -sS --max-time 5 "http://127.0.0.1:$APP_PORT/api/auth/session" 2>/dev/null || true)"
printf '%s' "$SESSION_JSON" >"$RUNTIME/session.json"
GOT_INST="$(python3 - "$RUNTIME/session.json" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
    print((d.get("instance") or {}).get("id") or "")
except Exception:
    print("")
PY
)"
[[ "$GOT_INST" == "$INSTANCE_ID" ]] || abort_blocked "重启后实例 ID 不匹配（got=${GOT_INST:-none}）"
PREVIEW_HEALTH="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 4 "http://127.0.0.1:$PREVIEW_PORT/healthz" 2>/dev/null || true)"
[[ "$PREVIEW_HEALTH" == "200" ]] || abort_blocked "重启后预览站未就绪（healthz=${PREVIEW_HEALTH}）"
pre_check PASS PRE-YAJID "yajid 以 TLS canonical origin 重启：pid=$PID instance=$INSTANCE_ID previewHealth=200"
fi

# ---------------------------------------------------------------------------
# 2) TLS 入口 + 共享缓存 compose
# ---------------------------------------------------------------------------
say "渲染并启动 TLS 入口 + nginx 共享缓存"
if ! render_template "$DEPLOY_DIR/edge.conf.template" "$RUNTIME/conf/edge.conf" \
    "YAJI_CACHE_APP_HOST=$APP_HOST" "YAJI_CACHE_PREVIEW_HOST=$PREVIEW_HOST" \
    "YAJI_CACHE_PREVIEW_PORT=$PREVIEW_PORT"; then
  abort_blocked "edge 配置模板渲染失败（仍有未替换 token）"
fi
if ! render_template "$DEPLOY_DIR/frontend.conf.template" "$RUNTIME/conf/frontend.conf" \
    "YAJI_CACHE_EDGE_IP=$EDGE_IP" "YAJI_CACHE_APP_PORT=$APP_PORT"; then
  abort_blocked "frontend 配置模板渲染失败（仍有未替换 token）"
fi
cp "$DEPLOY_DIR/compose.yml" "$RUNTIME/conf/compose.yml"
write_compose_env
cp "$RUNTIME/conf/edge.conf" "$EVID/config/edge.conf"
cp "$RUNTIME/conf/frontend.conf" "$EVID/config/frontend.conf"
cp "$RUNTIME/conf/compose.yml" "$EVID/config/compose.yml"
CONFIG_SHA="$(python3 - "$EVID/config/edge.conf" "$EVID/config/frontend.conf" "$EVID/config/compose.yml" <<'PY'
import hashlib, sys
for p in sys.argv[1:]:
    print(hashlib.sha256(open(p, "rb").read()).hexdigest()[:16], p.rsplit("/", 1)[-1])
PY
)"
log_cmd "rendered cache config sha256(16)=$(echo "$CONFIG_SHA" | tr '\n' ' ')"
compose_cmd up -d --wait --wait-timeout 180 >"$RUNTIME/compose-up.log" 2>&1
COMPOSE_RC=$?
if [[ $COMPOSE_RC -ne 0 ]]; then
  tail -60 "$RUNTIME/compose-up.log" >>"$EVID/commands.log" 2>/dev/null || true
  abort_blocked "TLS/缓存 compose 启动失败（rc=${COMPOSE_RC}）"
fi
if ! wait_code 200 "$APP_HOST" /healthz 60; then
  compose_cmd logs edge frontend >>"$RUNTIME/compose-up.log" 2>&1 || true
  abort_blocked "TLS 主入口健康检查未通过"
fi
if ! wait_code 200 "$PREVIEW_HOST" /healthz 60; then
  abort_blocked "TLS 预览 origin 健康检查未通过"
fi
if compose_cmd exec -T edge nginx -t >>"$EVID/config/nginx-test.log" 2>&1; then
  pre_check PASS PRE-NGINX-T "edge nginx -t 通过"
else
  pre_check FAIL PRE-NGINX-T "edge nginx -t 失败（见 config/nginx-test.log）"
fi
if compose_cmd exec -T frontend nginx -t >>"$EVID/config/nginx-test.log" 2>&1; then
  pre_check PASS PRE-NGINX-T-FRONTEND "frontend nginx -t 通过"
else
  pre_check FAIL PRE-NGINX-T-FRONTEND "frontend nginx -t 失败"
fi
pre_check PASS PRE-TLS-ENTRY "TLS 主入口/预览 origin 均 200（$APP_HOST / $PREVIEW_HOST :${TLS_PORT}）"

# 环境与构建元数据（脱敏：只有 project/端口/配置摘要/二进制摘要）。
{
  echo "# AR-4 缓存矩阵环境（脱敏）"
  echo "generatedAt=$(ts)"
  echo "runId=$RUN_ID"
  echo "gitHead=$CODE_HEAD"
  echo "gitBranch=$CODE_BRANCH"
  echo "gitDirtyFiles=$CODE_DIRTY"
  echo "scriptSha256=$(echo "$SCRIPT_SHA" | head -1)"
  echo "matrixPySha256=$(echo "$SCRIPT_SHA" | tail -1)"
  echo "yajidSource=$BINARY_SOURCE"
  echo "yajidSha256=$BINARY_SHA"
  echo "yajidSize=$BINARY_SIZE"
  echo "appHost=$APP_HOST"
  echo "previewHost=$PREVIEW_HOST"
  echo "tlsPort=$TLS_PORT"
  echo "appDebugPort=$APP_PORT"
  echo "previewDebugPort=$PREVIEW_PORT"
  echo "composeProject=$GA_PROJECT"
  echo "cacheComposeProject=$PROJECT"
  echo "migrationHead=$MIG_HEAD"
  echo "migrationCount=$MIG_COUNT"
  echo "seedUsers=$SEED_USERS"
  echo "seedWorks=$SEED_WORKS"
  echo "tlsCertSha256Fingerprint=$CA_FP"
  echo "nginxImage=$NGINX_IMAGE"
  echo "nginxImageId=$(docker image inspect "$NGINX_IMAGE" --format '{{.Id}}' 2>/dev/null || echo unknown)"
  echo "cacheConfigSha256_16=$(echo "$CONFIG_SHA" | tr '\n' ' ')"
  echo "cacheZone=yaji_public(max_size=256m,inactive=10m)"
  echo "originCacheControl=package-dist:public,max-age=60,must-revalidate;registry:public,max-age=30,must-revalidate"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    echo "packageMode=actual-unpacked-image"
    echo "packageDir=$PKG_PACKAGE_DIR"
    echo "packageVersion=$PKG_VERSION"
    echo "packageArch=$PKG_ARCH"
    echo "packageGitCommit=$PKG_GIT"
    echo "packageArchiveSha256=$PKG_ARCHIVE_SHA"
    echo "packageStackProject=$GA_PROJECT"
    echo "packageTlsOrigin=$GA_TLS_ORIGIN"
    echo "packageStackEvidence=$GA_EVIDENCE_DIR"
    echo "cacheTlsOrigin=https://${APP_HOST}:${TLS_PORT}"
    echo "appPlainUpstreamPort=$APP_PORT"
    echo "previewPlainUpstreamPort=$PREVIEW_PORT"
    if [[ -f "$EVID/package/running-images.txt" ]]; then
      sed 's/^/packageRunningImage=/' "$EVID/package/running-images.txt"
    fi
  fi
} >"$EVID/env.txt"

# ---------------------------------------------------------------------------
# 3) 矩阵执行（真实 HTTP；证据逐请求落 headers.jsonl）
# ---------------------------------------------------------------------------
say "运行多入口矩阵（GET/HEAD/If-None-Match + 治理态 + 故障/时间语义）"
python3 "$MATRIX_PY" run "$EVID" "$RUNTIME" "${MATRIX_STATE_FILE:-$STATE_FILE}" "$APP_HOST" "$PREVIEW_HOST" "$TLS_PORT" \
  "$APP_PORT" "$PREVIEW_PORT" "$BINARY_SHA" "$BINARY_SOURCE" "$PROJECT" "$MIG_HEAD" \
  >"$RUNTIME/matrix.out" 2>"$RUNTIME/matrix.err"
MATRIX_RC=$?
tail -n 80 "$RUNTIME/matrix.out" | tee -a "$EVID/commands.log"
if [[ $MATRIX_RC -ne 0 ]]; then
  tail -n 40 "$RUNTIME/matrix.err" >>"$EVID/commands.log" 2>/dev/null || true
fi
log_cmd "matrix rc=$MATRIX_RC"
if [[ $MATRIX_RC -eq 0 ]]; then
  pre_check PASS MATRIX "多入口矩阵全部必需检查通过（明细见 checks.tsv/summary.md）"
elif [[ $MATRIX_RC -eq 2 ]]; then
  pre_check BLOCKED MATRIX "矩阵因前置/能力缺失中止（rc=2，见 commands.log）"
else
  pre_check FAIL MATRIX "矩阵存在 FAIL（rc=${MATRIX_RC}，见 checks.tsv）"
fi

# ---------------------------------------------------------------------------
# 4) 清理矩阵隔离资源（保留 /tmp 运行目录，供脱敏扫描与最终汇总）
# ---------------------------------------------------------------------------
say "清理矩阵 TLS/缓存与隔离栈（核对无残留）"
SECRET_SCAN="$RUNTIME/secrets.txt"
: >"$SECRET_SCAN"; chmod 600 "$SECRET_SCAN"
if [[ -n "$STATE_FILE" && -f "$STATE_FILE" ]]; then
  sed -n -E 's/^(GA_PG_PASSWORD|GA_S3_SECRET_KEY|GA_S3_ACCESS_KEY|GA_SESSION_SECRET|GA_DEV_PASSWORD)=(.+)$/\2/p' \
    "$STATE_FILE" | while IFS= read -r v; do
      [[ ${#v} -ge 8 ]] && printf '%s\n' "$v" >>"$SECRET_SCAN"
    done
fi
if [[ "$PACKAGE_MODE" == "1" && -f "$PACKAGE_STATE" ]]; then
  # 实际解包镜像模式：把包栈 DB/S3/session/dev 秘密仅加入本地比对清单（不落证据）。
  {
    sed -n 's/^GA_DEV_PASSWORD=//p' "$PACKAGE_STATE"
    python3 - "$PACKAGE_STATE" <<'PY'
import sys
from urllib.parse import urlsplit
try:
    for line in open(sys.argv[1], encoding="utf-8"):
        if line.startswith("GA_DATABASE_URL="):
            pw = urlsplit(line.split("=", 1)[1].strip()).password
            if pw:
                print(pw)
except OSError:
    pass
PY
    if [[ -n "${GA_COMPOSE_ENV:-}" && -f "${GA_COMPOSE_ENV:-}" ]]; then
      sed -n -E 's/^(YAJI_DB_PASSWORD|YAJI_S3_SECRET_KEY|YAJI_S3_ACCESS_KEY|YAJI_SESSION_SECRET|YAJI_DEV_PASSWORD)=(.+)$/\2/p' "$GA_COMPOSE_ENV"
    fi
  } | while IFS= read -r v; do
    [[ ${#v} -ge 8 ]] && printf '%s\n' "$v" >>"$SECRET_SCAN"
  done
fi
cleanup_fixture

# ---------------------------------------------------------------------------
# 5) 受影响包 Go 测试（独立隔离 PG/RustFS；不受共享库影响）
# ---------------------------------------------------------------------------
say "受影响包 Go 测试（独立隔离 PostgreSQL + RustFS）"
mkdir -p "$EVID/go-tests"
GO_TEST_RC=1
export AR4_BACKEND="$ROOT/backend"
if GA_OUT="$RUNTIME/go-gate" bash "$ROOT/scripts/ga-isolated-stack.sh" run --role ar4go -- bash -c '
  set -o pipefail
  cd "$AR4_BACKEND" || exit 2
  YAJI_TEST_DATABASE_URL="$GA_DATABASE_URL" \
  YAJI_TEST_S3_ENDPOINT="$GA_S3_ENDPOINT" \
  YAJI_TEST_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY" \
  YAJI_TEST_S3_SECRET_KEY="$GA_S3_SECRET_KEY" \
  YAJI_TEST_S3_BUCKET="$GA_S3_BUCKET" \
  YAJI_TEST_S3_REGION=us-east-1 \
  go test -count=1 -run "TestAR4ByteErrorCacheHeadersAndObjectIntegrity" -v ./internal/api \
  && go test -count=1 ./internal/httpx ./internal/registry ./internal/mirror
' >"$EVID/go-tests/run.log" 2>&1; then
  GO_TEST_RC=0
  cp -f "$RUNTIME/go-gate/isolated-stack-run-ar4go/logs/command.log" "$EVID/go-tests/command.log" 2>/dev/null || true
  pre_check PASS GO-TESTS "api AR-4 缓存/完整性回归 + httpx/registry/mirror（隔离 PG/RustFS）通过"
else
  cp -f "$RUNTIME/go-gate/isolated-stack-run-ar4go/logs/command.log" "$EVID/go-tests/command.log" 2>/dev/null || true
  pre_check FAIL GO-TESTS "go test 未通过（见 go-tests/run.log 与 command.log）"
fi
tail -n 30 "$EVID/go-tests/run.log" >>"$EVID/commands.log" 2>/dev/null || true

# ---------------------------------------------------------------------------
# 6) 证据脱敏扫描（只比对本地临时秘密清单，不把秘密写入证据）
# ---------------------------------------------------------------------------
say "证据脱敏扫描"
SECRET_HITS="$(python3 - "$EVID" "$SECRET_SCAN" <<'PY'
import pathlib, re, sys
evid = pathlib.Path(sys.argv[1])
secrets = [l.strip() for l in open(sys.argv[2], encoding="utf-8", errors="replace") if len(l.strip()) >= 8]
patterns = [
    re.compile(r"Bearer\s+[A-Za-z0-9._\-]{20,}"),
    re.compile(r"yaji_session=[^\s;\"']{20,}"),
    re.compile(r"yaji_csrf=[^\s;\"']{20,}"),
    re.compile(r"X-Yaji-Transfer-Token:\s*\S{20,}", re.I),
    re.compile(r"access_token=[A-Za-z0-9._\-]{20,}"),
    re.compile(r"refresh_token=[A-Za-z0-9._\-]{20,}"),
]
hits = 0
for p in evid.rglob("*"):
    if not p.is_file() or p.name in {"secrets.txt"}:
        continue
    try:
        text = p.read_text(encoding="utf-8", errors="replace")
    except OSError:
        continue
    for s in secrets:
        if s and s in text:
            hits += 1
            print("secret-value-hit", p.relative_to(evid))
            break
    else:
        for pat in patterns:
            if pat.search(text):
                hits += 1
                print("secret-pattern-hit", p.relative_to(evid), pat.pattern[:24])
                break
print("hits=%d" % hits)
sys.exit(1 if hits else 0)
PY
)"
SECRET_RC=$?
echo "$SECRET_HITS" >>"$EVID/commands.log"
if [[ $SECRET_RC -eq 0 ]]; then
  pre_check PASS REDACTION "证据脱敏扫描通过（无凭据/令牌值命中）"
else
  pre_check FAIL REDACTION "证据脱敏扫描命中（见 commands.log 与 cleanup.log；不打印秘密）"
fi
rm -f "$SECRET_SCAN"

# ---------------------------------------------------------------------------
# 6) 汇总（finalize 由 exit trap 再跑一次，确保清理结果计入）
# ---------------------------------------------------------------------------
say "生成 summary"
python3 "$MATRIX_PY" finalize "$EVID" 0 >"$RUNTIME/finalize.log" 2>&1 || true
FINAL_STATUS="$(cat "$EVID/status.txt" 2>/dev/null || echo FAIL)"
log "STATUS=$FINAL_STATUS"
case "$FINAL_STATUS" in
  PASS) exit 0 ;;
  FAIL) exit 1 ;;
  BLOCKED) exit 3 ;;
  *) exit 1 ;;
esac
