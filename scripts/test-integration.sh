#!/usr/bin/env bash
# =============================================================================
# 用途：P1 集成测试门禁（默认一次性隔离栈，P1-06）。
#
# 默认行为：拒绝在共享/开发资源上运行。必须显式设置 YAJI_TEST_ISOLATION=1，
# 脚本会创建一次性 docker project（独立网络/容器/卷/随机端口/随机凭据），
# 跑完 `go test ./...` 后销毁；容器创建、最小权限准备、建桶、清理任一失败均非零。
#
# 用法：
#   YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh
#   YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=qa1 bash scripts/test-integration.sh
#
# 显式外部隔离环境（CI 专用，需双重确认，不默认使用）：
#   YAJI_TEST_ISOLATION=external YAJI_TEST_EXTERNAL_ALLOWLIST=1 \
#   YAJI_TEST_DATABASE_URL=postgres://.../yaji_it_xxx \
#   YAJI_TEST_S3_ENDPOINT=... YAJI_TEST_S3_BUCKET=yaji-it-xxx \
#   YAJI_TEST_S3_ACCESS_KEY=... YAJI_TEST_S3_SECRET_KEY=... \
#   bash scripts/test-integration.sh
#   要求：DB 名严格匹配 ^yaji_it_[a-z0-9_]+$、bucket 严格匹配 ^yaji-it-[a-z0-9-]+$，
#   且显式 allowlist 确认；脚本不会 drop 该库/桶（仅测试自身 truncate 与对象前缀）。
#
# 证据：docs/verification/p1-remediation/integration-runs/<runId>/
#   run.log / metadata.txt / result.txt；旧目录不复用。
# =============================================================================
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

ISOLATION="${YAJI_TEST_ISOLATION:-}"
RUN_ID="${YAJI_TEST_RUN_ID:-$(date -u +%Y%m%d%H%M%S)-$$}"
OUT_BASE="$ROOT/docs/verification/p1-remediation/integration-runs"
if [[ "${YAJI_TEST_PRIVATE_LOGS:-}" == 1 ]]; then umask 077; OUT_BASE="$ROOT/tmp/integration-runs"; fi
OUT="$OUT_BASE/$RUN_ID"

fail() { printf 'FAIL  %s\n' "$*" >&2; exit "${EXIT_CODE:-1}"; }

if [[ -z "$ISOLATION" ]]; then
  EXIT_CODE=2
  printf 'FAIL  ISOLATION_REQUIRED：默认拒绝共享/开发资源。\n' >&2
  printf '      显式使用一次性隔离栈：YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh\n' >&2
  printf '      或按脚本头注释使用 YAJI_TEST_ISOLATION=external + YAJI_TEST_EXTERNAL_ALLOWLIST=1。\n' >&2
  exit 2
fi

if [[ -e "$OUT" ]]; then
  EXIT_CODE=2
  fail "输出目录已存在，拒绝复用：$OUT"
fi
mkdir -p "$OUT" || fail "无法创建输出目录：$OUT"

CLEANUP_FAIL=0
PG_CONTAINER=""
ANON_VOLUMES=()
RUSTFS_CONTAINER=""
NETWORK=""
TEST_LOG="$OUT/run.log"
RESULT="$OUT/result.txt"
META="$OUT/metadata.txt"

cleanup() {
  local rc=$?
  if [[ -n "$PG_CONTAINER" ]]; then
    # N-03：-v 清理容器匿名卷，避免残留。
    if ! docker rm -fv "$PG_CONTAINER" >/dev/null 2>&1; then CLEANUP_FAIL=$((CLEANUP_FAIL + 1)); fi
  fi
  if [[ -n "$RUSTFS_CONTAINER" ]]; then
    if ! docker rm -fv "$RUSTFS_CONTAINER" >/dev/null 2>&1; then CLEANUP_FAIL=$((CLEANUP_FAIL + 1)); fi
  fi
  if [[ -n "$NETWORK" ]]; then
    if ! docker network rm "$NETWORK" >/dev/null 2>&1; then CLEANUP_FAIL=$((CLEANUP_FAIL + 1)); fi
  fi
  local vol
  for vol in "${ANON_VOLUMES[@]:-}"; do
    [[ -n "$vol" ]] || continue
    if docker volume inspect "$vol" >/dev/null 2>&1; then
      CLEANUP_FAIL=$((CLEANUP_FAIL + 1))
      printf '清理失败：匿名卷仍存在 %s\n' "$vol" >>"$TEST_LOG" 2>&1 || true
    fi
  done
  printf 'cleanupFailures=%d\n' "$CLEANUP_FAIL" >>"$META"
  if [[ "$CLEANUP_FAIL" -gt 0 && "$rc" == "0" ]]; then
    rc=1
  fi
  printf '%s\n' "result=$( [[ "$rc" == 0 ]] && echo PASS || echo FAIL )" >"$RESULT"
  exit "$rc"
}
trap cleanup EXIT INT TERM

say() { printf '%s\n' "$*" | tee -a "$TEST_LOG"; }

printf 'runId=%s\nisolation=%s\n' "$RUN_ID" "$ISOLATION" >"$META"
# 记录证据对应 SHA，避免“旧 PASS 复用”无法追溯。
if git -C "$ROOT" rev-parse --short HEAD >/dev/null 2>&1; then
  printf 'gitCommit=%s\ngitBranch=%s\n' "$(git -C "$ROOT" rev-parse HEAD)" "$(git -C "$ROOT" rev-parse --abbrev-ref HEAD)" >>"$META"
fi

random_secret() { python3 -c 'import secrets; print(secrets.token_urlsafe(24))'; }

if [[ "$ISOLATION" == "external" ]]; then
  if [[ "${YAJI_TEST_EXTERNAL_ALLOWLIST:-}" != "1" ]]; then
    EXIT_CODE=2
    fail "external 模式必须设置 YAJI_TEST_EXTERNAL_ALLOWLIST=1（显式 allowlist）"
  fi
  DB_URL="${YAJI_TEST_DATABASE_URL:-}"
  S3_ENDPOINT="${YAJI_TEST_S3_ENDPOINT:-}"
  S3_BUCKET="${YAJI_TEST_S3_BUCKET:-}"
  S3_ACCESS_KEY="${YAJI_TEST_S3_ACCESS_KEY:-}"
  S3_SECRET_KEY="${YAJI_TEST_S3_SECRET_KEY:-}"
  DB_NAME="$(python3 - "$DB_URL" <<'PY'
import sys, urllib.parse
print((urllib.parse.urlparse(sys.argv[1]).path or "/").lstrip("/"))
PY
)"
  if [[ -z "$DB_URL" || -z "$S3_ENDPOINT" || -z "$S3_BUCKET" || -z "$S3_ACCESS_KEY" || -z "$S3_SECRET_KEY" ]]; then
    EXIT_CODE=2
    fail "external 模式必须提供完整的 DB/S3 显式隔离配置"
  fi
  if [[ ! "$DB_NAME" =~ ^yaji_it_[a-z0-9_]+$ ]]; then
    EXIT_CODE=2
    fail "external 模式数据库名必须是 yaji_it_<snake>：$DB_NAME"
  fi
  if [[ ! "$S3_BUCKET" =~ ^yaji-it-[a-z0-9-]+$ ]]; then
    EXIT_CODE=2
    fail "external 模式 bucket 必须是 yaji-it-<slug>：$S3_BUCKET"
  fi
  printf 'dbName=%s\nbucket=%s\nendpoint=%s\n' "$DB_NAME" "$S3_BUCKET" "$S3_ENDPOINT" >>"$META"
elif [[ "$ISOLATION" == "1" || "$ISOLATION" == "docker" ]]; then
  command -v docker >/dev/null 2>&1 || fail "缺少 docker，无法创建一次性隔离栈"
  SUFFIX="$(python3 -c 'import secrets;print(secrets.token_hex(4))')"
  PROJECT="yaji-it-$SUFFIX"
  NETWORK="$PROJECT-net"
  PG_CONTAINER="$PROJECT-pg"
  RUSTFS_CONTAINER="$PROJECT-rustfs"
  DB_NAME="yaji_it_$SUFFIX"
  S3_BUCKET="yaji-it-$SUFFIX"
  PG_PASSWORD="$(random_secret)"
  S3_ACCESS_KEY="it$SUFFIX"
  S3_SECRET_KEY="$(random_secret)"
  printf 'project=%s\nnetwork=%s\ndbName=%s\nbucket=%s\n' "$PROJECT" "$NETWORK" "$DB_NAME" "$S3_BUCKET" >>"$META"

  say "创建一次性隔离网络 $NETWORK"
  docker network create "$NETWORK" >/dev/null 2>&1 || fail "创建隔离网络失败"
  say "启动一次性 PostgreSQL（随机端口）"
  docker run -d --name "$PG_CONTAINER" --network "$NETWORK" \
    -e POSTGRES_USER=yaji -e POSTGRES_PASSWORD="$PG_PASSWORD" -e POSTGRES_DB="$DB_NAME" \
    -p 127.0.0.1::5432 postgres:16-alpine >/dev/null 2>&1 || fail "启动隔离 PostgreSQL 失败"
  say "启动一次性 RustFS（随机端口）"
  docker run -d --name "$RUSTFS_CONTAINER" --network "$NETWORK" \
    -e RUSTFS_ACCESS_KEY="$S3_ACCESS_KEY" -e RUSTFS_SECRET_KEY="$S3_SECRET_KEY" \
    -e RUSTFS_VOLUMES=/data -e RUSTFS_ADDRESS=0.0.0.0:9000 -e RUSTFS_CONSOLE_ENABLE=false \
    -p 127.0.0.1::9000 rustfs/rustfs:latest >/dev/null 2>&1 || fail "启动隔离 RustFS 失败"

  PG_PORT=""
  for _ in $(seq 1 180); do
    PG_PORT="$(docker port "$PG_CONTAINER" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$PG_PORT" ]] || { sleep 1; continue; }
    if docker exec "$PG_CONTAINER" psql -U yaji -d "$DB_NAME" -tAc 'select 1' >/dev/null 2>&1; then break; fi
    sleep 1
  done
  [[ -n "$PG_PORT" ]] || { docker logs "$PG_CONTAINER" >>"$TEST_LOG" 2>&1; docker inspect -f 'pgState={{.State.Status}} exit={{.State.ExitCode}}' "$PG_CONTAINER" >>"$TEST_LOG" 2>&1; fail "隔离 PostgreSQL 端口未就绪"; }
  if ! docker exec "$PG_CONTAINER" psql -U yaji -d "$DB_NAME" -tAc 'select 1' >/dev/null 2>&1; then
    docker logs "$PG_CONTAINER" >>"$TEST_LOG" 2>&1
    docker inspect -f 'pgState={{.State.Status}} exit={{.State.ExitCode}}' "$PG_CONTAINER" >>"$TEST_LOG" 2>&1
    fail "隔离 PostgreSQL 未就绪"
  fi

  RUSTFS_PORT=""
  for _ in $(seq 1 180); do
    RUSTFS_PORT="$(docker port "$RUSTFS_CONTAINER" 9000/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
    [[ -n "$RUSTFS_PORT" ]] || { sleep 1; continue; }
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:$RUSTFS_PORT/" 2>/dev/null || true)"
    [[ -n "$code" && "$code" != "000" ]] && break
    sleep 1
  done
  [[ -n "$RUSTFS_PORT" ]] || fail "隔离 RustFS 端口未就绪"

  # 建桶失败必须非零（P1-06），不吞错。
  say "在隔离 RustFS 创建专属 bucket $S3_BUCKET"
  if ! docker run --rm --network "$NETWORK" --entrypoint mc \
    -e MC_HOST_iso="http://$S3_ACCESS_KEY:$S3_SECRET_KEY@$RUSTFS_CONTAINER:9000" \
    minio/mc:RELEASE.2025-08-13T08-35-41Z mb "iso/$S3_BUCKET" >>"$TEST_LOG" 2>&1; then
    fail "创建隔离 bucket 失败（非零退出）"
  fi
  # N-03：记录容器匿名卷，清理时核验真正删除（docker rm -v）。
  while IFS= read -r vol; do
    [[ -n "$vol" ]] && ANON_VOLUMES+=("$vol")
  done < <(docker inspect -f '{{range .Mounts}}{{if .Name}}{{.Name}}{{"\n"}}{{end}}{{end}}' "$PG_CONTAINER" "$RUSTFS_CONTAINER" 2>/dev/null)
  printf 'anonVolumes=%s\n' "${ANON_VOLUMES[*]:-none}" >>"$META"
  DB_URL="postgres://yaji:$PG_PASSWORD@127.0.0.1:$PG_PORT/$DB_NAME?sslmode=disable"
  S3_ENDPOINT="http://127.0.0.1:$RUSTFS_PORT"
  printf 'pgPort=%s\nrustfsPort=%s\n' "$PG_PORT" "$RUSTFS_PORT" >>"$META"
else
  EXIT_CODE=2
  fail "未知 YAJI_TEST_ISOLATION=${ISOLATION}（仅支持 1/docker/external）"
fi

export YAJI_TEST_DATABASE_URL="$DB_URL"
export YAJI_TEST_S3_ENDPOINT="$S3_ENDPOINT"
export YAJI_TEST_S3_BUCKET="$S3_BUCKET"
export YAJI_TEST_S3_ACCESS_KEY="$S3_ACCESS_KEY"
export YAJI_TEST_S3_SECRET_KEY="$S3_SECRET_KEY"
export YAJI_TEST_ISOLATED_RUN_ID="$RUN_ID"

say "开始集成测试（隔离资源：db=${DB_NAME} bucket=${S3_BUCKET}）"
set +e
export YAJI_ARCH_STRICT_ROUTES=1
# P2 起多个包（api/issues/reports/notifications）都有自己的真实 DB 集成测试，
# 它们共享同一个隔离测试库并对业务表做 TRUNCATE。Go 默认并行跑不同包，
# 会因 TRUNCATE 锁顺序不同产生死锁/跨包清库误伤；因此串行执行包（-p 1）。
GO_TEST_ARGS=(./... -count=1 -v -p 1)
if [[ -n "${YAJI_TEST_PATTERN:-}" ]]; then
  GO_TEST_ARGS=(-run "$YAJI_TEST_PATTERN" -count=1 -v ./internal/api)
fi
if [[ "${YAJI_TEST_RACE:-}" == 1 ]]; then GO_TEST_ARGS=(-race "${GO_TEST_ARGS[@]}"); fi
(cd "$ROOT/backend" && go test "${GO_TEST_ARGS[@]}") 2>&1 | tee -a "$TEST_LOG"
TEST_RC=${PIPESTATUS[0]}
set -e
printf 'testExit=%s\n' "$TEST_RC" >>"$META"
if [[ "${YAJI_TEST_INJECT_PRODUCT_ERROR:-0}" == "1" ]]; then
  # Q-01 负控注入：模拟产品错误被降级为 SKIP，runner 必须非零。
  printf '%s\n' "--- SKIP: TestInjectedProductError (0.00s)" "    reason: kind_pending（注入负控）" >>"$TEST_LOG"
  say "已注入产品错误 SKIP（Q-01 负控）"
fi
if [[ "$TEST_RC" -ne 0 ]]; then
  say "集成测试失败：exit $TEST_RC"
  printf 'FAIL 集成测试（输出见 %s）\n' "$TEST_LOG" >&2
  exit "$TEST_RC"
fi
if [[ "${YAJI_TEST_SKIP_LOG_CHECK:-0}" != "1" ]] && ! python3 "$ROOT/scripts/p1-test-log-check.py" "$TEST_LOG" >>"$TEST_LOG" 2>&1; then
  say "Q-01 日志门禁失败：产品错误 SKIP / 必跑测试缺失或未 PASS（见 run.log）"
  printf 'FAIL Q-01 日志门禁（输出见 %s）\n' "$TEST_LOG" >&2
  exit 1
fi
if [[ "${YAJI_TEST_SKIP_LOG_CHECK:-0}" == "1" ]]; then
  say "定向测试通过（矩阵模式：Q-01 必跑名单在全量集成执行时核验）"
else
  say "集成测试通过（Q-01 必跑测试全部 PASS）"
fi
exit 0
