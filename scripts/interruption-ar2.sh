#!/usr/bin/env bash
# =============================================================================
# AR-2 跨存储中断与原键续办：进程级证据（隔离 PG + RustFS + 当前工作树 yajid）
#
# 覆盖（任务 task-7）：
#   S1  put_grant 槽位已登记、complete/消费前 SIGKILL yajid → 重启后无半登记、
#       原 uploadId + 原幂等键 complete / create_version 成功且只有 1 个版本。
#   S1L 旧单包 PUT 写 RustFS 成功后、业务提交事务中 SIGKILL → 重启后责任台账
#       保留对象、原 URL/原字节重试成功、运维清理器可复扫，消费只产生 1 个版本。
#   S2A create_version 消费事务注错（trigger 抛错）→ 同键重试成功、唯一版本。
#   S2B 消费事务进行中终止 DB 连接（pg_terminate_backend）→ 同键重试成功。
#   S2C 消费事务进行中 SIGKILL yajid → 重启后同键重试成功、唯一版本。
#   S2D 消费请求已完整发送但客户端断开（提交结果未知）→ 同键重试收敛到唯一版本。
#   S3  complete 与撤销/停用竞态：撤销先提交则迟到 complete 失败；complete 先
#       提交不因撤销回退；消费先提交的版本不因撤销回退；停用不因重新启用复活。
#   S4  缺片 complete 4xx 不落幂等快照 → 补齐后同键 complete 成功、唯一版本。
#   S1C（task-11/AR2-FIX）无幂等键 complete 终态事务中 SIGKILL → 重启 yajid
#       （启动清退上一进程 completion claim）后原 uploadId 立即重试成功、
#       唯一版本、无重复审计；并用 completion_expires_at 证明短租约生效。
#
# 隔离保证：复用 scripts/ga-lib.sh 的独立 compose project（yaji-p4-ar2-<role>-<hex>）、
# 随机端口/卷/库/桶；绝不触碰 yaji-ga/生产数据；不修改 backend/**；不 git commit。
# 证据目录：docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/interruption/<run-id>/
#   所有 access/refresh token、PUT 授权 token 只留在 /tmp 运行目录（chmod 700/600），
#   证据只写脱敏摘要；结束时用 ga_redact_gate_dir + 自定义扫描复核无凭据泄漏。
#
# 用法：
#   bash scripts/interruption-ar2.sh [--run-id ID] [--keep] [--only s1,s2c,...,cap]
#   bash scripts/interruption-ar2.sh --package-state <state.env> [--run-id ID] [--only ...]
#
# package-state 模式（AR-2 P0 复审）：不启动 ga-isolated-stack、不做宿主 go build，
# 只使用 scripts/ga-closeout/package-stack.sh up 解包启动的**实际发行镜像**容器：
#   - HTTP/MCP 走 GA_TLS_ORIGIN（curl/urllib 用 GA_CA_CERT 真校验）；
#   - DB 注入/事实查询走 docker exec GA_PG_CONTAINER；
#   - SIGKILL 用 docker kill app 容器；为在重启前取得崩溃现场 DB 事实，kill 前临时
#     restart=no，restart 阶段恢复 unless-stopped 并 docker start，随后 healthz/head=19/
#     实例校验（等价于宿主进程 SIGKILL→重启，产品/镜像未改）；
#   - app 日志用 docker logs；S3 证据用 minio/mc 容器（包栈 RustFS 不发布宿主端口）；
#   - yaji-admin 用 app 容器内 /app/yaji-admin（实际镜像二进制）。
#
# 退出码：0 全部 PASS；1 存在 FAIL；2 前置/BLOCKED（栈未就绪等）。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

RUN_ID=""
KEEP=0
ONLY=""
PACKAGE_STATE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) RUN_ID="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --only) ONLY="$2"; shift 2 ;;
    --package-state) PACKAGE_STATE="$2"; shift 2 ;;
    -h|--help) sed -n '2,48p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done
PACKAGE_MODE=0
if [[ -n "$PACKAGE_STATE" ]]; then
  [[ -f "$PACKAGE_STATE" ]] || { printf 'package-state 不存在：%s\n' "$PACKAGE_STATE" >&2; exit 2; }
  PACKAGE_MODE=1
fi
[[ -n "$RUN_ID" ]] || RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-ar2"

EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/interruption"
EVID="$EVID_ROOT/$RUN_ID"
RUNTIME_ROOT="${TMPDIR:-/tmp}/yaji-ar2/$RUN_ID"
RUN_DIR="$RUNTIME_ROOT/run"
if [[ -e "$EVID/checks.txt" ]]; then
  printf '证据目录已存在，拒绝复用：%s\n' "$EVID" >&2
  exit 4
fi
mkdir -p "$EVID/logs" "$EVID/artifacts" "$RUN_DIR"
chmod 700 "$RUNTIME_ROOT" "$RUN_DIR" 2>/dev/null || true

# ga-lib 期望的全局变量（本脚本自行管理 gate 生命周期，不调用 ga_gate_init/finish）。
GA_OUT="$EVID"
GA_GATE_DIR="$EVID"
GA_CHECKS="$EVID/checks.txt"
GA_RUNTIME_ROOT="$RUNTIME_ROOT/stacks"
GA_STACK_RUNNING=0
GA_STACK_STATE=""
GA_PASS=0
GA_FAIL=0
GA_SKIP=0
mkdir -p "$GA_RUNTIME_ROOT"
: >"$GA_CHECKS"
STARTED_AT="$(ga_now)"
YAJID_PID=""
BG_PID=""
BG_OUT=""
DB_NAME=""
PROJECT=""
# package-state 模式全局
APP_CONTAINER=""
CA_FILE=""
CURL_CA=()
MC_IMAGE="minio/mc:RELEASE.2025-08-13T08-35-41Z"
MC_NET=""
MC_HOST=""
S3_BUCKET=""
PKG_DIR=""
PKG_ARCHIVE_SHA=""
PKG_VERSION=""
PKG_GIT_COMMIT=""
PKG_GIT_DIRTY=""
PKG_APP_IMAGE_ID=""
PKG_FRONTEND_IMAGE_ID=""
PKG_HEAD=""
APP_STARTED_BEFORE_CRASH=""
CURL_CONFIG="$RUN_DIR/curlrc"
TRIGGER_SLEEP_USED=0
TRIGGER_SLEEP_CLAIM=0
TRIGGER_SLEEP_UPLOADED=0
REJECT_TRIGGER_ACTIVE=0
ABORT_REASON=""
FINALIZED=0

say() { ga_say "$*"; }
note() { printf '%s\n' "$*" | tee -a "$EVID/notes.log" >>"$GA_GATE_DIR/run.log"; }
die() {
  ABORT_REASON="${2:-$1}"
  printf 'ABORT  %s\n' "$1" >&2
  exit 3
}
count_pass() { grep -c '^PASS  ' "$GA_CHECKS" 2>/dev/null || true; }
count_fail() { grep -c '^FAIL  ' "$GA_CHECKS" 2>/dev/null || true; }

# ---------- 公共 HTTP（package 模式用 CA 真校验） ----------
http_status() { # http_status <path> [timeoutSec]
  local path="$1" timeout="${2:-3}"
  if [[ ${#CURL_CA[@]} -gt 0 ]]; then
    curl -sS "${CURL_CA[@]}" -o /dev/null -w '%{http_code}' --max-time "$timeout" "$GA_BASE_URL$path" 2>/dev/null || true
  else
    curl -sS -o /dev/null -w '%{http_code}' --max-time "$timeout" "$GA_BASE_URL$path" 2>/dev/null || true
  fi
}
http_body() { # http_body <path> [timeoutSec]
  local path="$1" timeout="${2:-5}"
  if [[ ${#CURL_CA[@]} -gt 0 ]]; then
    curl -sS "${CURL_CA[@]}" --max-time "$timeout" "$GA_BASE_URL$path" 2>/dev/null || true
  else
    curl -sS --max-time "$timeout" "$GA_BASE_URL$path" 2>/dev/null || true
  fi
}
refresh_app_log() {
  if [[ "$PACKAGE_MODE" == "1" && -n "$APP_CONTAINER" ]]; then
    docker logs --tail 2000 "$APP_CONTAINER" >"$GA_YAJID_LOG" 2>&1 || true
  fi
}
container_running() { docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || echo unknown; }
container_started_at() { docker inspect -f '{{.State.StartedAt}}' "$1" 2>/dev/null || echo unknown; }
container_exit_code() { docker inspect -f '{{.State.ExitCode}}' "$1" 2>/dev/null || echo unknown; }

# ---------- 元数据（绑定 git SHA） ----------
write_meta() {
  {
    echo "runId=$RUN_ID"
    echo "startedAt=$STARTED_AT"
    echo "purpose=AR-2 跨存储中断与原键续办进程级证据"
    if [[ "$PACKAGE_MODE" == "1" ]]; then
      echo "mode=actual-unpacked-release-package（package-state；无宿主 go build）; no backend code changes; no git commit"
      echo "packageState=$(printf '%s' "$PACKAGE_STATE" | sed "s#$ROOT/#./#")"
    else
      echo "mode=isolated-compose-project; worktree go build; no backend code changes; no git commit"
    fi
  } >"$EVID/metadata.txt"
  {
    echo "branch=$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
    echo "head=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
    echo "headShort=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
    echo "headSubject=$(git -C "$ROOT" log -1 --format=%s 2>/dev/null || echo unknown)"
    echo "dirtyFiles=$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
    echo "candidateTree=运行期 HEAD（git-head.txt）+ 工作树状态（git-status.txt）；AR-1/AR-6 修复已包含在 HEAD 提交中；本 run 未修改 backend/**"
    echo "go=$(go version 2>/dev/null || echo missing)"
    echo "docker=$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
    echo "compose=$(docker compose version --short 2>/dev/null || echo missing)"
    echo "host=$(uname -srm)"
    echo "backendDirtyFiles=$(git -C "$ROOT" status --porcelain -- backend 2>/dev/null | wc -l | tr -d ' ')"
    echo "backendModifiedFiles=$(git -C "$ROOT" status --porcelain -- backend 2>/dev/null | awk '{print $2}' | tr '\n' ',' | sed 's/,$//')"
    echo "backendDiffSha256=$(git -C "$ROOT" diff -- backend 2>/dev/null | shasum -a 256 | awk '{print $1}')"
    echo "orchestrator=scripts/interruption-ar2.sh"
  } >>"$EVID/metadata.txt"
  shasum -a 256 "$ROOT/scripts/interruption-ar2.sh" 2>/dev/null | awk '{print "orchestratorSha256="$1}' >>"$EVID/metadata.txt"
  git -C "$ROOT" diff --stat -- backend >"$EVID/backend-diff-stat.txt" 2>/dev/null || true
  git -C "$ROOT" status --porcelain >"$EVID/git-status.txt" 2>/dev/null || true
  git -C "$ROOT" rev-parse HEAD >"$EVID/git-head.txt" 2>/dev/null || true
}

# ---------- 隔离栈生命周期 ----------
start_isolated_stack() {
  export YAJI_UPLOAD_PUT_GRANT_ENABLED=true
  say "== 启动隔离栈（独立 compose project；put_grant 开启） =="
  ga_stack_up ar2int || die "隔离栈启动失败（见 $EVID/run.log）" "isolated stack up failed"
  GA_STACK_RUNNING=1
  # state.env 含随机凭据；只在脚本进程内 source，不打印。
  # shellcheck disable=SC1090
  {
    set +u
    source "$GA_STACK_STATE"
    set -u
  }
  YAJID_PID="$GA_YAJID_PID"
  DB_NAME="$(printf '%s\n' "$GA_DATABASE_URL" | sed 's#.*/##; s/?.*//')"
  PROJECT="$GA_PROJECT"
  cat >"$CURL_CONFIG" <<EOF
user = "$GA_S3_ACCESS_KEY:$GA_S3_SECRET_KEY"
aws-sigv4 = "aws:amz:us-east-1:s3"
silent
show-error
EOF
  chmod 600 "$CURL_CONFIG"
  # 绑定本次实际构建产物与候选发行包（证据仍使用当前工作树 go build，不使用发行包执行）。
  local pkg="" summary="" pkgsha="" pkgcommit="" pkgdirty=""
  pkg="$(ls -t "$ROOT"/dist/yaji-release-*.tar.gz 2>/dev/null | head -1 || true)"
  if [[ -n "$pkg" ]]; then
    pkgsha="$(shasum -a 256 "$pkg" | awk '{print $1}')"
    summary="${pkg%.tar.gz}.summary.json"
    if [[ -f "$summary" ]]; then
      pkgcommit="$(python3 -c 'import json,sys
try: print(json.load(open(sys.argv[1])).get("gitCommit",""))
except Exception: print("")' "$summary")"
      pkgdirty="$(python3 -c 'import json,sys
try: print(json.load(open(sys.argv[1])).get("gitDirty",""))
except Exception: print("")' "$summary")"
    fi
    {
      echo "candidateReleasePackage=${pkg#"$ROOT"/}"
      echo "candidateReleasePackageSha256=$pkgsha"
      echo "candidateReleaseGitCommit=$pkgcommit"
      echo "candidateReleaseGitDirty=$pkgdirty"
    } >>"$EVID/metadata.txt"
  fi
  {
    echo "evidenceBuild=worktree go build from current HEAD（未执行发行包；发行包仅作候选绑定记录）"
    echo "yajidBinSha256=$(shasum -a 256 "$GA_BIN_DIR/yajid" | awk '{print $1}')"
    echo "yajidBinBytes=$(wc -c <"$GA_BIN_DIR/yajid" | tr -d ' ')"
  } >>"$EVID/metadata.txt"
  say "隔离栈就绪 project=$PROJECT db=$DB_NAME app=$GA_BASE_URL bucket=$GA_S3_BUCKET instance=$GA_INSTANCE_ID"
}

start_package_stack() {
  say "== 加载实际解包发行包栈 state（package-state；不启动 ga-isolated-stack、不宿主 go build） =="
  # state.env 含随机凭据；只在脚本进程内 source，不打印。
  # shellcheck disable=SC1090
  set -a; source "$PACKAGE_STATE"; set +a
  [[ -n "${GA_TLS_ORIGIN:-}" && -n "${GA_CA_CERT:-}" && -n "${GA_PG_CONTAINER:-}" && -n "${GA_PROJECT:-}" ]] \
    || die "package state 缺少 GA_TLS_ORIGIN/GA_CA_CERT/GA_PG_CONTAINER/GA_PROJECT" "package state invalid"
  [[ "$GA_PROJECT" == yaji-gapkg-* ]] || die "拒绝非包栈 project：$GA_PROJECT" "unexpected package project"
  GA_STACK_STATE="$PACKAGE_STATE"
  GA_STACK_RUNNING=1
  PROJECT="$GA_PROJECT"
  GA_BASE_URL="$GA_TLS_ORIGIN"
  CA_FILE="$GA_CA_CERT"
  CURL_CA=(--cacert "$CA_FILE")
  APP_CONTAINER="${GA_PROJECT}-app-1"
  DB_NAME="$(printf '%s\n' "$GA_DATABASE_URL" | sed 's#.*/##; s/?.*//')"
  DB_NAME="${DB_NAME:-yaji}"
  GA_YAJID_LOG="$EVID/logs/app.log"
  mkdir -p "$EVID/logs"
  PKG_DIR="$(cd "$GA_PACKAGE_DIR" && pwd)"
  PKG_VERSION="$(sed -n 's/^version=//p' "$PKG_DIR/VERSION" | tail -1)"
  PKG_GIT_COMMIT="$(sed -n 's/^git_commit=//p' "$PKG_DIR/VERSION" | tail -1)"
  PKG_GIT_DIRTY="$(sed -n 's/^git_dirty=//p' "$PKG_DIR/VERSION" | tail -1)"
  PKG_ARCHIVE_SHA="$(shasum -a 256 "$PKG_DIR/../$(basename "$PKG_DIR").tar.gz" 2>/dev/null | awk '{print $1}')"
  PKG_APP_IMAGE_ID="$(docker inspect -f '{{.Image}}' "$APP_CONTAINER" 2>/dev/null || true)"
  PKG_FRONTEND_IMAGE_ID="$(docker inspect -f '{{.Image}}' "${GA_PROJECT}-frontend-1" 2>/dev/null || true)"
  local expected_app_id expected_frontend_id app_bin_sha ca_sha restart_policy
  expected_app_id="$(awk -F'\t' '$1 ~ /^yaji-app:/ {print $2; exit}' "$PKG_DIR/images.manifest.tsv")"
  expected_frontend_id="$(awk -F'\t' '$1 ~ /^yaji-frontend:/ {print $2; exit}' "$PKG_DIR/images.manifest.tsv")"
  app_bin_sha="$(docker exec "$APP_CONTAINER" sha256sum /app/yajid 2>/dev/null | awk '{print $1}' || true)"
  ca_sha="$(openssl x509 -in "$CA_FILE" -outform DER 2>/dev/null | shasum -a 256 | awk '{print $1}' || true)"
  restart_policy="$(docker inspect -f '{{.HostConfig.RestartPolicy.Name}}' "$APP_CONTAINER" 2>/dev/null || echo unknown)"
  # S3 证据走 minio/mc 容器（包栈 RustFS 不发布宿主端口）。
  MC_NET="$(docker network ls --format '{{.Name}}' 2>/dev/null | grep -E "^${GA_PROJECT}_default$" | head -1)"
  [[ -n "$MC_NET" ]] || die "未找到包栈默认网络（${GA_PROJECT}_default）" "package network missing"
  S3_BUCKET="$(docker exec "$APP_CONTAINER" printenv YAJI_S3_BUCKET 2>/dev/null || true)"
  S3_BUCKET="${S3_BUCKET:-yaji}"
  local s3_ak s3_sk
  s3_ak="$(docker exec "$APP_CONTAINER" printenv YAJI_S3_ACCESS_KEY 2>/dev/null || true)"
  s3_sk="$(docker exec "$APP_CONTAINER" printenv YAJI_S3_SECRET_KEY 2>/dev/null || true)"
  [[ -n "$s3_ak" && -n "$s3_sk" ]] || die "无法从 app 容器读取 S3 凭据" "s3 env missing"
  MC_HOST="http://${s3_ak}:${s3_sk}@rustfs:9000"
  chmod 600 "$CA_FILE" 2>/dev/null || true
  : >"$EVID/logs/app.log"
  refresh_app_log

  # 绑定证据：package/archive/VERSION/实际运行 image ID/迁移 head/TLS CA。
  {
    echo "evidenceBuild=actual unpacked release package images（非宿主 go build；不重编译产品）"
    echo "packageDir=${PKG_DIR#"$ROOT"/}"
    echo "packageVersion=$PKG_VERSION"
    echo "packageArchiveSha256=$PKG_ARCHIVE_SHA"
    echo "packageGitCommit=$PKG_GIT_COMMIT"
    echo "packageGitDirty=$PKG_GIT_DIRTY"
    echo "tlsOrigin=$GA_TLS_ORIGIN"
    echo "tlsCaSha256=$(openssl x509 -in "$CA_FILE" -outform DER 2>/dev/null | shasum -a 256 | awk '{print $1}')"
    echo "appContainer=$APP_CONTAINER"
    echo "appImageId=$PKG_APP_IMAGE_ID"
    echo "expectedAppImageId=$expected_app_id"
    echo "frontendImageId=$PKG_FRONTEND_IMAGE_ID"
    echo "expectedFrontendImageId=$expected_frontend_id"
    echo "appBinarySha256=$app_bin_sha"
    echo "dbContainer=$GA_PG_CONTAINER"
    echo "containerRestartPolicyBeforeRun=$restart_policy"
  } >>"$EVID/metadata.txt"
  printf 'packageMode=1\npackageState=%s\ntlsOrigin=%s\ncaSha256=%s\n' \
    "$(printf '%s' "$PACKAGE_STATE" | sed "s#$ROOT/#./#")" "$GA_TLS_ORIGIN" "$ca_sha" >"$EVID/package-mode.txt"

  # 身份/迁移/健康断言（绑定实际镜像，不是宿主构建）。
  local head health instance seen_head
  head="$(sqlq 'select coalesce(max(version),0) from schema_migrations')"
  health="$(http_status /healthz 5)"
  instance="$(http_body /api/auth/session 5 | python3 -c 'import json,sys
try: print((json.load(sys.stdin).get("instance") or {}).get("id") or "")
except Exception: print("")')"
  chk_eq "AR2-IMG-APP-ID" "运行 app 容器 image ID 与包 images.manifest.tsv 一致" "$expected_app_id" "$PKG_APP_IMAGE_ID"
  chk_eq "AR2-IMG-FRONTEND-ID" "运行 frontend 容器 image ID 与包 images.manifest.tsv 一致" "$expected_frontend_id" "$PKG_FRONTEND_IMAGE_ID"
  chk_eq "AR2-PKG-VERSION" "包 VERSION 绑定（version/git_commit/git_dirty）" \
    "0.2.0-rc2.20261203|acee7b8e1cce692f7e7c537a6bbf78689f88fbfa|0" "$PKG_VERSION|$PKG_GIT_COMMIT|$PKG_GIT_DIRTY"
  chk_eq "AR2-PKG-ARCHIVE-SHA" "发行包 archive SHA-256 绑定" \
    "f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af" "$PKG_ARCHIVE_SHA"
  chk_eq "AR2-MIGRATION-HEAD" "实际镜像数据库迁移 head=19" "19" "$head"
  chk_eq "AR2-TLS-HEALTH" "TLS 入口 healthz=200 且实例 ID 匹配" "200|$GA_INSTANCE_ID" "$health|$instance"
  head="$(sqlq 'select coalesce(max(version),0) from schema_migrations')"
  seen_head="${head:-unknown}"
  say "包栈就绪 project=$PROJECT app=$APP_CONTAINER head=$seen_head tls=$GA_TLS_ORIGIN appImage=$PKG_APP_IMAGE_ID"
}

restart_yajid() {
  local dir="$1" label="$2" tag="$3"
  local jlog="$GA_YAJID_LOG" health ok=0 rc=0 instance head started_at
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    refresh_app_log
    # 恢复 restart policy 并启动被 crash_yajid 停止的 app 容器（等价宿主重启 yajid）。
    docker update --restart=unless-stopped "$APP_CONTAINER" >/dev/null 2>&1 || rc=$?
    if [[ "$(container_running "$APP_CONTAINER")" != "true" ]]; then
      docker start "$APP_CONTAINER" >/dev/null 2>&1 || rc=$?
    fi
    for _ in $(seq 1 240); do
      health="$(http_status /healthz 2)"
      if [[ "$health" == "200" ]]; then ok=1; break; fi
      sleep 0.5
    done
    started_at="$(container_started_at "$APP_CONTAINER")"
    local restarted_ok=1
    if [[ -n "$APP_STARTED_BEFORE_CRASH" && "$started_at" == "$APP_STARTED_BEFORE_CRASH" ]]; then
      restarted_ok=0
    fi
    refresh_app_log
    instance=""
    if [[ "$ok" == "1" ]]; then
      instance="$(http_body /api/auth/session 5 | python3 -c 'import json,sys
try: print((json.load(sys.stdin).get("instance") or {}).get("id") or "")
except Exception: print("")')"
    fi
    head="$(sqlq 'select coalesce(max(version),0) from schema_migrations')"
    {
      printf '\n## restart[%s] at=%s\n' "$label" "$(ga_now)"
      printf 'runtime=package-image container=%s startRc=%s startedAt=%s startedBeforeCrash=%s restarted=%s healthz=%s instance=%s expectedInstance=%s migrationHead=%s\n' \
        "$APP_CONTAINER" "$rc" "$started_at" "$APP_STARTED_BEFORE_CRASH" "$restarted_ok" "$health" "${instance:-none}" "$GA_INSTANCE_ID" "${head:-unknown}"
      printf -- '--- docker logs tail ---\n'
      tail -n 30 "$GA_YAJID_LOG" 2>/dev/null || true
    } >>"$dir/crash.txt"
    printf 'restart-app-container %s | container=%s | startRc=%s | healthz=%s | instanceMatch=%s | head=%s\n' \
      "$label" "$APP_CONTAINER" "$rc" "$health" "$([[ "$instance" == "$GA_INSTANCE_ID" ]] && echo 1 || echo 0)" "${head:-unknown}" >>"$EVID/commands.log"
    if [[ "$ok" != "1" || "$instance" != "$GA_INSTANCE_ID" || "$head" != "19" || "$restarted_ok" != "1" ]]; then
      ga_check_fail "AR2-RESTART-${tag}" "实际镜像 app 容器重启未就绪/实例/head/StartedAt 不匹配" \
        "healthz=${health} instance=${instance:-none} head=${head:-unknown} startRc=$rc restarted=$restarted_ok"
      return 1
    fi
    ga_check_pass "AR2-RESTART-${tag}" "实际镜像 app 容器重启就绪（新 StartedAt；healthz=200；instance/head=19 匹配）"
    return 0
  fi
  local jlog_pid
  env YAJI_ADDR="127.0.0.1:$GA_APP_PORT" \
    YAJI_PREVIEW_ADDR="127.0.0.1:$GA_PREVIEW_PORT" \
    YAJI_PUBLIC_ORIGIN="$GA_PUBLIC_ORIGIN" \
    YAJI_PREVIEW_BASE_URL="$GA_PREVIEW_BASE_URL" \
    YAJI_DATABASE_URL="$GA_DATABASE_URL" \
    YAJI_S3_ENDPOINT="$GA_S3_ENDPOINT" YAJI_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY" \
    YAJI_S3_SECRET_KEY="$GA_S3_SECRET_KEY" YAJI_S3_BUCKET="$GA_S3_BUCKET" \
    YAJI_S3_REGION=us-east-1 YAJI_SESSION_SECRET="$GA_SESSION_SECRET" \
    YAJI_INSTANCE_ID="$GA_INSTANCE_ID" YAJI_MODE=intranet YAJI_PUBLISH_REVIEW=auto \
    YAJI_TAKEDOWN_PUBLIC_STATUS=410 YAJI_DEV_SEED=1 YAJI_DEV_PASSWORD="$GA_DEV_PASSWORD" \
    YAJI_ANALYTICS_ENABLED=true YAJI_RATE_LIMIT_ENABLED=true \
    YAJI_UPLOAD_PUT_GRANT_ENABLED=true YAJI_UPLOAD_GRANT_TTL=5m \
    YAJI_UPLOAD_STATE_TTL=24h YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=268435456 \
    YAJI_MCP_ALLOWED_ORIGINS="" ${GA_WEB_DIST:+YAJI_WEB_DIST="$GA_WEB_DIST"} \
    "$GA_BIN_DIR/yajid" >>"$jlog" 2>&1 &
  jlog_pid=$!
  YAJID_PID="$jlog_pid"
  sed -i '' "s/^GA_YAJID_PID=.*/GA_YAJID_PID=$jlog_pid/" "$GA_STACK_STATE"
  for _ in $(seq 1 240); do
    health="$(http_status /healthz 2)"
    if [[ "$health" == "200" ]] && kill -0 "$jlog_pid" 2>/dev/null; then ok=1; break; fi
    sleep 0.5
  done
  local got_inst=""
  if [[ "$ok" == "1" ]]; then
    got_inst="$(http_body /api/auth/session 5 | python3 -c 'import json,sys
try:
    print((json.load(sys.stdin).get("instance") or {}).get("id") or "")
except Exception:
    print("")')"
  fi
  {
    printf '\n## restart[%s] at=%s\n' "$label" "$(ga_now)"
    printf 'pid=%s healthz=%s instance=%s expectedInstance=%s\n' "$jlog_pid" "$health" "${got_inst:-none}" "$GA_INSTANCE_ID"
  } >>"$dir/crash.txt"
  printf 'restart-yajid %s | pid=%s | healthz=%s | instanceMatch=%s\n' \
    "$label" "$jlog_pid" "$health" "$([[ "$got_inst" == "$GA_INSTANCE_ID" ]] && echo 1 || echo 0)" >>"$EVID/commands.log"
  if [[ "$ok" != "1" || "$got_inst" != "$GA_INSTANCE_ID" ]]; then
    ga_check_fail "AR2-RESTART-${tag}" "yajid 重启未就绪/实例不匹配" "healthz=${health} instance=${got_inst:-none}"
    return 1
  fi
  ga_check_pass "AR2-RESTART-${tag}" "yajid 重启就绪（pid=${jlog_pid}；实例 ID 匹配）"
  return 0
}

crash_yajid() {
  local dir="$1" label="$2" tag="$3"
  local pid="$YAJID_PID" wrc health
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    local running rc=0 exit_code down_seen=0 before_policy
    if [[ "$(container_running "$APP_CONTAINER")" != "true" ]]; then
      ga_check_fail "AR2-CRASH-${tag}" "SIGKILL 前 app 容器不在运行" "container=$APP_CONTAINER"
      return 1
    fi
    before_policy="$(docker inspect -f '{{.HostConfig.RestartPolicy.Name}}' "$APP_CONTAINER" 2>/dev/null || echo unknown)"
    APP_STARTED_BEFORE_CRASH="$(container_started_at "$APP_CONTAINER")"
    refresh_app_log
    # 为在容器自动重启前取得崩溃现场 DB 事实：临时 restart=no；restart_yajid 恢复
    # unless-stopped 并 docker start（见脚本头注释；产品/镜像未改）。
    docker update --restart=no "$APP_CONTAINER" >/dev/null 2>&1 || rc=$?
    docker kill --signal KILL "$APP_CONTAINER" >/dev/null 2>&1 || rc=$?
    for _ in $(seq 1 100); do
      running="$(container_running "$APP_CONTAINER")"
      if [[ "$running" == "false" ]]; then down_seen=1; break; fi
      sleep 0.2
    done
    exit_code="$(container_exit_code "$APP_CONTAINER")"
    sleep 0.3
    health="$(http_status /healthz 2)"
    refresh_app_log
    {
      printf '\n## crash[%s] at=%s\n' "$label" "$(ga_now)"
      printf 'runtime=package-image container=%s dockerKillRc=%s stateRunning=%s stateExitCode=%s healthzAfter=%s\n' \
        "$APP_CONTAINER" "$rc" "$running" "$exit_code" "$health"
      printf 'restartPolicyBefore=%s restartPolicyDuringCrash=no（restart_yajid 恢复）\n' "$before_policy"
      printf -- '--- docker logs tail ---\n'
      tail -n 30 "$GA_YAJID_LOG" 2>/dev/null || true
    } >>"$dir/crash.txt"
    printf 'kill-app-container %s | container=%s | dockerKillRc=%s | exitCode=%s | healthz=%s\n' \
      "$label" "$APP_CONTAINER" "$rc" "$exit_code" "$health" >>"$EVID/commands.log"
    YAJID_PID=""
    if [[ "$rc" != "0" || "$down_seen" != "1" || "$exit_code" != "137" || "$health" == "200" ]]; then
      ga_check_fail "AR2-CRASH-${tag}" "docker kill app 容器结果不符（期望 exitCode=137 且 healthz!=200）" \
        "rc=$rc running=$running exitCode=$exit_code healthz=$health"
      return 1
    fi
    ga_check_pass "AR2-CRASH-${tag}" "docker kill --signal KILL 生效（exitCode=137，healthz=${health}）"
    return 0
  fi
  if [[ -z "$pid" ]] || ! kill -0 "$pid" 2>/dev/null; then
    ga_check_fail "AR2-CRASH-${tag}" "SIGKILL 前 yajid 不在运行" "pid=${pid:-none}"
    return 1
  fi
  kill -9 "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  wrc=$?
  sleep 1
  health="$(http_status /healthz 2)"
  {
    printf '\n## crash[%s] at=%s\n' "$label" "$(ga_now)"
    printf 'pid=%s signal=SIGKILL waitStatus=%s healthzAfter=%s\n' "$pid" "$wrc" "$health"
    printf -- '--- yajid.log tail ---\n'
    tail -n 30 "$GA_YAJID_LOG" 2>/dev/null || true
  } >>"$dir/crash.txt"
  printf 'kill-yajid %s | pid=%s | SIGKILL | waitStatus=%s | healthz=%s\n' \
    "$label" "$pid" "$wrc" "$health" >>"$EVID/commands.log"
  sed -i '' 's/^GA_YAJID_PID=.*/GA_YAJID_PID=/' "$GA_STACK_STATE"
  YAJID_PID=""
  if [[ "$wrc" != "137" || "$health" == "200" ]]; then
    ga_check_fail "AR2-CRASH-${tag}" "SIGKILL 结果不符（期望 waitStatus=137 且 healthz!=200）" "waitStatus=$wrc healthz=$health"
    return 1
  fi
  ga_check_pass "AR2-CRASH-${tag}" "SIGKILL yajid 生效（waitStatus=137，healthz=${health}）"
  return 0
}

stop_everything() {
  local rc=0 project="$PROJECT"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    refresh_app_log
    if [[ -z "$project" && -n "${PACKAGE_STATE:-}" && -f "$PACKAGE_STATE" ]]; then
      project="$(sed -n 's/^GA_PROJECT=//p' "$PACKAGE_STATE")"
    fi
    if [[ "$KEEP" == "1" ]]; then
      note "KEEP=1：保留实际解包包栈 ${project}（不执行 down；收尾需人工 down）"
      {
        echo "packageStack=${project:-<none>}"
        echo "packageStackDown=skipped(keep)"
      } >"$EVID/cleanup.txt"
      return 0
    fi
    local down_rc=0 containers volumes network edge_containers
    if [[ -n "${PACKAGE_STATE:-}" && -f "$PACKAGE_STATE" ]]; then
      bash "$ROOT/scripts/ga-closeout/package-stack.sh" down --state "$PACKAGE_STATE" \
        >"$EVID/logs/package-stack-down.log" 2>&1 || down_rc=$?
    else
      down_rc=2
    fi
    containers="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true)"
    edge_containers="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-edge" || true)"
    volumes="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "${project}" || true)"
    network="$(docker network inspect "${project}_default" >/dev/null 2>&1 && echo 1 || echo 0)"
    {
      echo "packageStack=${project:-<none>}"
      echo "packageStackDownRc=$down_rc"
      echo "containers=${containers:-0} edgeContainers=${edge_containers:-0} volumes=${volumes:-0} network=${network:-0}"
    } >"$EVID/cleanup.txt"
    if [[ "$down_rc" == "0" && "${containers:-0}" == "0" && "${volumes:-0}" == "0" && "${network:-0}" == "0" ]]; then
      ga_check_pass "AR2-CLEANUP" "实际解包包栈 down 清理完成，container/volume/network 无残留（${project}）"
    else
      ga_check_fail "AR2-CLEANUP" "实际解包包栈清理后仍有残留" "downRc=$down_rc containers=${containers:-0} volumes=${volumes:-0} network=${network:-0}"
    fi
    GA_STACK_RUNNING=0
    return 0
  fi
  if [[ -n "$YAJID_PID" ]] && kill -0 "$YAJID_PID" 2>/dev/null; then
    kill "$YAJID_PID" 2>/dev/null
    for _ in $(seq 1 40); do kill -0 "$YAJID_PID" 2>/dev/null || break; sleep 0.25; done
    kill -9 "$YAJID_PID" 2>/dev/null
    wait "$YAJID_PID" 2>/dev/null
    YAJID_PID=""
  fi
  if [[ "$GA_STACK_RUNNING" == "1" && -n "$GA_STACK_STATE" && -f "$GA_STACK_STATE" ]]; then
    GA_STACK_KEEP=1
    ga_stack_down >/dev/null 2>&1 || rc=$?
    GA_STACK_RUNNING=0
  fi
  local residues=""
  if [[ -n "$project" ]]; then
    local containers volumes network
    containers="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true)"
    volumes="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "^${project}_" || true)"
    network="$(docker network inspect "${project}_default" >/dev/null 2>&1 && echo 1 || echo 0)"
    residues="containers=${containers:-0} volumes=${volumes:-0} network=${network:-0}"
    if [[ "${containers:-0}" == "0" && "${volumes:-0}" == "0" && "${network:-0}" == "0" && "$rc" == "0" ]]; then
      ga_check_pass "AR2-CLEANUP" "隔离 project 清理完成，container/volume/network 无残留（${project}）"
    else
      ga_check_fail "AR2-CLEANUP" "隔离 project 清理后仍有残留" "$residues rc=$rc"
    fi
  fi
  {
    echo "project=${project:-<none>}"
    echo "composeDownRc=$rc"
    echo "${residues:-containers=0 volumes=0 network=0}"
  } >"$EVID/cleanup.txt"
}

# ---------- PG / S3 / 证据辅助 ----------
psql_raw() {
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    docker exec "$GA_PG_CONTAINER" psql -U yaji -d "$DB_NAME" -A -F '|' -t -c "$1"
    return $?
  fi
  docker compose --env-file "$GA_COMPOSE_ENV" -p "$GA_PROJECT" -f "$GA_COMPOSE_FILE" \
    exec -T postgres psql -U yaji -d "$DB_NAME" -A -F '|' -t -c "$1"
}
sqlq() { psql_raw "$1" 2>/dev/null | sed '/^[[:space:]]*$/d'; }

sql_do() {
  local dir="$1" label="$2" sql="$3" out rc
  out="$(psql_raw "$sql" 2>&1)"
  rc=$?
  {
    printf '\n### db-write %s rc=%s at=%s\n--sql--\n%s\n--out--\n%s\n' "$label" "$rc" "$(ga_now)" "$sql" "$out"
  } >>"$dir/db.txt"
  printf 'psql-write %s | rc=%s\n' "$label" "$rc" >>"$EVID/commands.log"
  return "$rc"
}

fact() {
  local dir="$1" label="$2" sql="$3" out rc
  out="$(sqlq "$sql")"
  rc=$?
  {
    printf '\n### fact %s rc=%s at=%s\n--sql--\n%s\n--rows--\n%s\n' "$label" "$rc" "$(ga_now)" "$sql" "$out"
  } >>"$dir/db.txt"
  printf 'psql %s | rc=%s | %s\n' "$label" "$rc" "$(printf '%s' "$out" | tr '\n' ';' | head -c 300)" >>"$EVID/commands.log"
  printf '%s' "$out"
}

# 包栈 RustFS 不发布宿主端口：S3 证据通过 minio/mc 容器在包栈网络内执行。
s3_mc() {
  docker run --rm -i --network "$MC_NET" --entrypoint mc \
    -e "MC_HOST_iso=$MC_HOST" "$MC_IMAGE" "$@" 2>>"$EVID/logs/mc.err"
}
s3_list_mc() {
  local prefix="$1"
  s3_mc ls -r --json "iso/$S3_BUCKET/$prefix" 2>/dev/null | python3 -c 'import json,sys
for line in sys.stdin:
    try:
        d=json.loads(line)
    except Exception:
        continue
    key=d.get("key") or ""
    if not key:
        continue
    if d.get("type") == "dir":
        continue
    print(key, d.get("size", 0))'
}
s3_head_mc() {
  local key="$1"
  if s3_mc stat "iso/$S3_BUCKET/$key" >/dev/null 2>&1; then printf '200'; else printf '404'; fi
}
s3_sha_mc() {
  local key="$1"
  s3_mc cat "iso/$S3_BUCKET/$key" 2>/dev/null | shasum -a 256 | awk '{print $1}'
}

s3_list() {
  local dir="$1" label="$2" prefix="$3" enc out rc
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    out="$(s3_list_mc "$prefix")"
    rc=$?
    {
      printf '\n## objects %s prefix=%s rc=%s（package-image via mc）\n' "$label" "$prefix" "$rc"
      printf '%s\n' "$out"
    } >>"$dir/objects.txt"
    printf 's3-list %s | rc=%s | count=%s\n' "$label" "$rc" "$(printf '%s\n' "$out" | grep -c . || true)" >>"$EVID/commands.log"
    printf '%s' "$out"
    return 0
  fi
  enc="$(python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1],safe=""))' "$prefix")"
  out="$(curl -sS --config "$CURL_CONFIG" \
    "$GA_S3_ENDPOINT/$GA_S3_BUCKET?list-type=2&prefix=$enc" 2>/dev/null |
    python3 -c 'import sys,xml.etree.ElementTree as ET
ns={"s":"http://s3.amazonaws.com/doc/2006-03-01/"}
try:
    root=ET.fromstring(sys.stdin.buffer.read())
except Exception:
    raise SystemExit(0)
for item in root.findall("s:Contents",ns):
    print(item.findtext("s:Key",default="",namespaces=ns), item.findtext("s:Size",default="",namespaces=ns))' 2>/dev/null)"
  rc=$?
  {
    printf '\n## objects %s prefix=%s rc=%s\n' "$label" "$prefix" "$rc"
    printf '%s\n' "$out"
  } >>"$dir/objects.txt"
  printf 's3-list %s | rc=%s | count=%s\n' "$label" "$rc" "$(printf '%s\n' "$out" | grep -c . || true)" >>"$EVID/commands.log"
  printf '%s' "$out"
}

s3_head() {
  local key="$1"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    s3_head_mc "$key"
    return 0
  fi
  curl -sS --config "$CURL_CONFIG" -o /dev/null -w '%{http_code}' \
    "$GA_S3_ENDPOINT/$GA_S3_BUCKET/$key" 2>/dev/null || true
}

s3_sha() {
  local key="$1"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    s3_sha_mc "$key"
    return 0
  fi
  curl -sS --config "$CURL_CONFIG" "$GA_S3_ENDPOINT/$GA_S3_BUCKET/$key" 2>/dev/null |
    shasum -a 256 | awk '{print $1}'
}

# harness（Python 夹具，见文件末尾 write_harness）调用与记录。
hrun() {
  local label="$1" dir="$2" out rc
  shift 2
  local -a ca_args=()
  [[ "$PACKAGE_MODE" == "1" ]] && ca_args=(--ca "$CA_FILE")
  out="$(python3 "$RUN_DIR/harness.py" --base "$GA_BASE_URL" --runtime "$RUN_DIR" \
    --run-id "$RUN_ID" --dev-password "$GA_DEV_PASSWORD" "${ca_args[@]}" "$@" 2>&1)"
  rc=$?
  {
    printf '%s | harness %s | exit=%s | %s\n' "$(ga_now)" "$label" "$rc" "$out"
  } >>"$dir/steps.log"
  printf 'harness %s | args=%s | exit=%s\n' "$label" "$*" "$rc" >>"$EVID/commands.log"
  if [[ $rc -ne 0 ]]; then
    printf 'HARNESS-ERROR %s rc=%s out=%s\n' "$label" "$rc" "$out" >>"$EVID/harness-errors.log"
  fi
  printf '%s' "$out"
  return "$rc"
}

bg_harness() {
  local label="$1" dir="$2" outfile="$3"
  shift 3
  local -a ca_args=()
  [[ "$PACKAGE_MODE" == "1" ]] && ca_args=(--ca "$CA_FILE")
  python3 "$RUN_DIR/harness.py" --base "$GA_BASE_URL" --runtime "$RUN_DIR" \
    --run-id "$RUN_ID" --dev-password "$GA_DEV_PASSWORD" "${ca_args[@]}" "$@" >"$outfile" 2>&1 &
  BG_PID=$!
  printf 'harness-bg %s | pid=%s | args=%s\n' "$label" "$BG_PID" "$*" >>"$EVID/commands.log"
}

wait_bg() {
  # 注意：必须在当前 shell 直接调用（不能用 $(...) 捕获），否则 wait 拿不到后台子进程。
  local label="$1" dir="$2" outfile="$3" rc
  wait "$BG_PID" 2>/dev/null
  rc=$?
  BG_OUT="$(cat "$outfile" 2>/dev/null || true)"
  {
    printf '%s | harness-bg %s | exit=%s | %s\n' "$(ga_now)" "$label" "$rc" "$BG_OUT"
  } >>"$dir/steps.log"
  printf 'harness-bg %s | exit=%s\n' "$label" "$rc" >>"$EVID/commands.log"
  return 0
}

jv() {
  python3 -c 'import json,sys
d=json.load(sys.stdin)
for part in sys.argv[1].split("."):
    if isinstance(d,list):
        d=d[int(part)]
    else:
        d=d[part]
print(d)' "$1"
}

# 从 state.json 读一个已脱敏标识（workId/uploadId）。
hstate() {
  python3 -c 'import json,sys
d=json.load(open(sys.argv[1]))
kind,key,field=sys.argv[2],sys.argv[3],sys.argv[4]
print(d.get(kind,{}).get(key,{}).get(field,""))' "$RUN_DIR/state.json" "$1" "$2" "$3"
}

new_work_upload() { # scenario-dir key name mode transfer_mode cred semver
  local dir="$1" key="$2" name="$3" mode="$4" tmode="$5" cred="$6"
  hrun "${name}-create-work" "$dir" create-work --key "wk-${key}" \
    --title "AR2 ${key} ${RUN_ID:0:20}" --cred "$cred" >/dev/null || return 1
  hrun "${name}-create-upload" "$dir" create-upload --name "$name" --mode "$mode" \
    --transfer-mode "$tmode" --work-key "wk-${key}" --cred "$cred" --tag "$key" \
    --idem-key "ar2-${RUN_ID}-${name}-create" >/dev/null || return 1
  return 0
}

# 安装/清除注入用触发器（均按 uploadId 限定，避免跨场景影响）。
fn_install_helpers() {
  sql_do "$1" "install-trigger-functions" \
    "create or replace function yaji_ar2_reject_consume() returns trigger language plpgsql as 'begin raise exception ''yaji_ar2 injected consume failure''; return new; end';
     create or replace function yaji_ar2_sleep_used() returns trigger language plpgsql as 'begin perform pg_sleep(8); return new; end';
     create or replace function yaji_ar2_sleep_claim() returns trigger language plpgsql as 'begin perform pg_sleep(4); return new; end';
     create or replace function yaji_ar2_sleep_uploaded() returns trigger language plpgsql as 'begin perform pg_sleep(8); return new; end'" >/dev/null
}

trigger_reject_consume_install() {
  local dir="$1" upload="$2"
  sql_do "$dir" "install-reject-consume-trigger" \
    "drop trigger if exists yaji_ar2_reject_consume on uploads;
     create trigger yaji_ar2_reject_consume before update on uploads for each row
     when (old.id = '$upload' and old.status = 'uploaded' and new.status = 'used')
     execute function yaji_ar2_reject_consume()" >/dev/null && REJECT_TRIGGER_ACTIVE=1
}
trigger_reject_consume_drop() {
  sql_do "$1" "drop-reject-consume-trigger" "drop trigger if exists yaji_ar2_reject_consume on uploads" >/dev/null
  REJECT_TRIGGER_ACTIVE=0
}
trigger_sleep_used_install() {
  local dir="$1" upload="$2"
  sql_do "$dir" "install-sleep-used-trigger" \
    "drop trigger if exists yaji_ar2_sleep_used on uploads;
     create trigger yaji_ar2_sleep_used before update on uploads for each row
     when (old.id = '$upload' and old.status = 'uploaded' and new.status = 'used')
     execute function yaji_ar2_sleep_used()" >/dev/null && TRIGGER_SLEEP_USED=1
}
trigger_sleep_used_drop() {
  sql_do "$1" "drop-sleep-used-trigger" "drop trigger if exists yaji_ar2_sleep_used on uploads" >/dev/null
  TRIGGER_SLEEP_USED=0
}
trigger_sleep_claim_install() {
  local dir="$1" upload="$2"
  sql_do "$dir" "install-sleep-claim-trigger" \
    "drop trigger if exists yaji_ar2_sleep_claim on uploads;
     create trigger yaji_ar2_sleep_claim before update on uploads for each row
     when (old.id = '$upload' and old.completion_id is null and new.completion_id is not null)
     execute function yaji_ar2_sleep_claim()" >/dev/null && TRIGGER_SLEEP_CLAIM=1
}
trigger_sleep_claim_drop() {
  sql_do "$1" "drop-sleep-claim-trigger" "drop trigger if exists yaji_ar2_sleep_claim on uploads" >/dev/null
  TRIGGER_SLEEP_CLAIM=0
}
trigger_sleep_uploaded_install() {
  local dir="$1" upload="$2"
  sql_do "$dir" "install-sleep-uploaded-trigger" \
    "drop trigger if exists yaji_ar2_sleep_uploaded on uploads;
     create trigger yaji_ar2_sleep_uploaded before update on uploads for each row
     when (old.id = '$upload' and old.status = 'pending' and new.status = 'uploaded')
     execute function yaji_ar2_sleep_uploaded()" >/dev/null && TRIGGER_SLEEP_UPLOADED=1
}
trigger_sleep_uploaded_drop() {
  sql_do "$1" "drop-sleep-uploaded-trigger" "drop trigger if exists yaji_ar2_sleep_uploaded on uploads" >/dev/null
  TRIGGER_SLEEP_UPLOADED=0
}
drop_all_triggers() {
  if [[ -z "${GA_COMPOSE_ENV:-}" || ! -f "${GA_COMPOSE_ENV:-/nonexistent}" ]]; then return 0; fi
  sql_do "${1:-$EVID/artifacts}" "drop-all-ar2-triggers" \
    "drop trigger if exists yaji_ar2_reject_consume on uploads;
     drop trigger if exists yaji_ar2_sleep_used on uploads;
     drop trigger if exists yaji_ar2_sleep_claim on uploads;
     drop trigger if exists yaji_ar2_sleep_uploaded on uploads" >/dev/null 2>&1 || true
}

# =============================================================================
# 断言辅助
# =============================================================================
chk_eq() {
  local id="$1" desc="$2" exp="$3" act="$4"
  if [[ "$exp" == "$act" ]]; then ga_check_pass "$id" "$desc"; else ga_check_fail "$id" "$desc" "expected=$exp actual=$act"; fi
}
chk_in() { # id desc actual allowed...
  local id="$1" desc="$2" act="$3" detail="${4:-}"
  shift 3
  local v
  for v in "$@"; do
    if [[ "$act" == "$v" ]]; then ga_check_pass "$id" "$desc"; return 0; fi
  done
  ga_check_fail "$id" "$desc" "actual=$act ${detail}"
}
chk_true() {
  local id="$1" desc="$2" cond="$3" detail="${4:-}"
  if [[ "$cond" == "1" ]]; then ga_check_pass "$id" "$desc"; else ga_check_fail "$id" "$desc" "$detail"; fi
}

run_admin() { # label outfile args...
  local label="$1" outfile="$2" rc
  shift 2
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    docker exec "$APP_CONTAINER" /app/yaji-admin "$@" >"$outfile" 2>&1
    rc=$?
    cat "$outfile" >>"$GA_GATE_DIR/run.log"
    printf 'yaji-admin(package-image) %s | container=%s | args=%s | exit=%s\n' "$label" "$APP_CONTAINER" "$*" "$rc" >>"$EVID/commands.log"
    printf '%s' "$(cat "$outfile")"
    return "$rc"
  fi
  (
    export YAJI_DATABASE_URL="$GA_DATABASE_URL" YAJI_S3_ENDPOINT="$GA_S3_ENDPOINT" \
      YAJI_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY" YAJI_S3_SECRET_KEY="$GA_S3_SECRET_KEY" \
      YAJI_S3_BUCKET="$GA_S3_BUCKET" YAJI_S3_REGION=us-east-1 \
      YAJI_SESSION_SECRET="$GA_SESSION_SECRET" YAJI_INSTANCE_ID="$GA_INSTANCE_ID"
    "$GA_BIN_DIR/yaji-admin" "$@"
  ) >"$outfile" 2>&1
  rc=$?
  cat "$outfile" >>"$GA_GATE_DIR/run.log"
  printf 'yaji-admin %s | args=%s | exit=%s\n' "$label" "$*" "$rc" >>"$EVID/commands.log"
  ga_cmdline "yaji-admin-$label" "$rc" "$GA_BIN_DIR/yaji-admin $*"
  printf '%s' "$(cat "$outfile")"
  return "$rc"
}

# =============================================================================
# CAP：实际解包镜像容量 smoke（8 并发混合上传生命周期；不替代 30min 宿主容量）
# =============================================================================
scenario_capacity_smoke() {
  local dir="$EVID/scenario-capacity-smoke"
  local outfile="$dir/capacity.json"
  local rc sampler peak
  mkdir -p "$dir"
  say "== CAP：实际镜像容量 smoke：8 并发混合上传（单包 + 4 片，经 TLS edge）=="
  : >"$dir/rss-samples.txt"
  # 先同步采一次，避免 harness 快速失败时 RSS 峰值为空。
  docker stats --no-stream --format '{{.MemUsage}}' "$APP_CONTAINER" 2>/dev/null | awk '{print $1}' |
    while read -r mem; do printf '%s %s\n' "$(ga_now)" "${mem:-}" >>"$dir/rss-samples.txt"; done
  (
    while :; do
      mem="$(docker stats --no-stream --format '{{.MemUsage}}' "$APP_CONTAINER" 2>/dev/null | awk '{print $1}')"
      printf '%s %s\n' "$(ga_now)" "${mem:-}" >>"$dir/rss-samples.txt"
      sleep 1
    done
  ) &
  sampler=$!
  local -a ca_args=()
  [[ "$PACKAGE_MODE" == "1" ]] && ca_args=(--ca "$CA_FILE")
  if command -v timeout >/dev/null 2>&1; then
    timeout 300 python3 "$RUN_DIR/harness.py" --base "$GA_BASE_URL" --runtime "$RUN_DIR" \
      --run-id "$RUN_ID" --dev-password "$GA_DEV_PASSWORD" "${ca_args[@]}" capacity --concurrency 8 \
      >"$outfile" 2>"$dir/capacity.err"
    rc=$?
  else
    python3 "$RUN_DIR/harness.py" --base "$GA_BASE_URL" --runtime "$RUN_DIR" \
      --run-id "$RUN_ID" --dev-password "$GA_DEV_PASSWORD" "${ca_args[@]}" capacity --concurrency 8 \
      >"$outfile" 2>"$dir/capacity.err"
    rc=$?
  fi
  kill "$sampler" 2>/dev/null
  wait "$sampler" 2>/dev/null
  printf 'capacity-smoke | harness exit=%s\n' "$rc" >>"$EVID/commands.log"
  peak="$(python3 - "$dir/rss-samples.txt" <<'PYRSS'
import re, sys
peak = 0.0
try:
    lines = open(sys.argv[1], encoding="utf-8", errors="replace").read().splitlines()
except OSError:
    lines = []
for line in lines:
    parts = line.split()
    if len(parts) < 2:
        continue
    m = re.match(r"([0-9.]+)([KMG]i?B)", parts[1])
    if not m:
        continue
    v = float(m.group(1)); u = m.group(2)
    if u.startswith("K"):
        v /= 1024.0
    elif u.startswith("G"):
        v *= 1024.0
    peak = max(peak, v)
print(round(peak, 1))
PYRSS
)"
  local ok success errors http5xx p95 single multi
  if [[ ! -s "$outfile" ]]; then
    ga_check_fail "AR2-CAP-01" "容量 smoke 未产出结果（harness exit=${rc}）" "见 capacity.err / capacity.json"
    ga_check_fail "AR2-CAP-02" "容量 smoke p95 缺失" "no result"
    ga_check_fail "AR2-CAP-03" "容量 smoke RSS 峰值缺失" "no result"
    ga_check_fail "AR2-CAP-04" "容量 smoke 单包/4 片分项缺失" "no result"
    return 1
  fi
  ok="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("ok"))' "$outfile" 2>/dev/null || echo "")"
  success="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("success",-1))' "$outfile" 2>/dev/null || echo -1)"
  errors="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("errors",-1))' "$outfile" 2>/dev/null || echo -1)"
  http5xx="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("http5xx",-1))' "$outfile" 2>/dev/null || echo -1)"
  p95="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("p95ms",-1))' "$outfile" 2>/dev/null || echo -1)"
  single="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("successSingle",-1))' "$outfile" 2>/dev/null || echo -1)"
  multi="$(python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d.get("successMultipart",-1))' "$outfile" 2>/dev/null || echo -1)"
  {
    echo "harnessExit=$rc"
    echo "ok=$ok success=$success/8 errors=$errors http5xx=$http5xx"
    echo "successSingle=$single successMultipart=$multi"
    echo "p95ms=$p95 rssPeakMiB=$peak"
    echo "rssSampleCount=$(grep -c . "$dir/rss-samples.txt" || true)"
  } >"$dir/capacity-summary.txt"
  chk_true "AR2-CAP-01" "8 并发混合生命周期全部成功、错误率 0、HTTP 5xx=0" \
    "$([[ "$rc" == "0" && "$ok" == "True" && "$success" == "8" && "$errors" == "0" && "$http5xx" == "0" ]] && echo 1)" \
    "harnessExit=$rc ok=$ok success=$success errors=$errors http5xx=$http5xx"
  chk_true "AR2-CAP-02" "实际镜像容量 smoke p95 ≤ 15000ms（本机保守阈值）" \
    "$([[ "$p95" =~ ^[0-9.]+$ && "$(python3 -c "print(1 if float('$p95')<=15000 else 0)" 2>/dev/null || echo 0)" == "1" ]] && echo 1)" \
    "p95ms=$p95"
  chk_true "AR2-CAP-03" "app 容器 RSS 峰值已采样且 ≤ 2048MiB（docker stats 1s 采样）" \
    "$([[ "$peak" =~ ^[0-9.]+$ && "$(python3 -c "print(1 if 0<float('$peak')<=2048 else 0)" 2>/dev/null || echo 0)" == "1" ]] && echo 1)" \
    "rssPeakMiB=$peak samples=$(grep -c . "$dir/rss-samples.txt" || true)"
  chk_true "AR2-CAP-04" "混合并发分项：4 单包 + 4 个 4 片生命周期均成功" \
    "$([[ "$single" == "4" && "$multi" == "4" ]] && echo 1)" \
    "successSingle=$single successMultipart=$multi"
  if [[ "$PACKAGE_MODE" != "1" ]]; then
    note "CAP 为 package-state 实镜像容量 smoke；本 run 非 package 模式，仅作开发自检"
  fi
  return 0
}

# =============================================================================
# S1：put_grant 槽位已登记、complete/消费前 SIGKILL yajid
# =============================================================================
scenario_s1() {
  local dir="$EVID/scenario-1-putgrant-kill" name="s1" up wid sha bare st
  mkdir -p "$dir"
  say "== S1：put_grant 槽位登记后、complete 前 SIGKILL yajid =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp ||
    { ga_check_fail "AR2-S1-00" "S1 前置（作品/上传会话）失败" "见 steps.log"; return 1; }
  hrun "s1-put" "$dir" put --name "$name" >/dev/null ||
    { ga_check_fail "AR2-S1-00" "S1 入站 PUT 失败" "见 steps.log"; return 1; }
  up="$(hstate uploads "$name" id)"
  wid="$(hstate uploads "$name" workId)"
  sha="$(hstate uploads "$name" sha256)"
  bare="${sha#sha256:}"
  local slotkey objhead objsha listcnt
  slotkey="$(fact "$dir" "slot-key" "select storage_key from upload_slots where upload_id='$up' and part_no=0")"
  objhead="$(s3_head "$slotkey")"
  objsha="$(s3_sha "$slotkey")"
  s3_list "$dir" "objects-before-kill" "tmp/uploads/$up/" >/dev/null
  st="$(fact "$dir" "uploads-before-kill" "select status from uploads where id='$up'")"
  local slots orphans versions auditc
  slots="$(fact "$dir" "slots-before-kill" "select count(*) from upload_slots where upload_id='$up'")"
  orphans="$(fact "$dir" "orphans-before-kill" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  versions="$(fact "$dir" "versions-before-kill" "select count(*) from work_versions where work_id='$wid'")"
  auditc="$(fact "$dir" "audit-complete-before-kill" "select count(*) from audit where action='transfer.upload_complete' and target_id='$up' and result='success'")"
  printf 'object-sha before-kill key=%s head=%s sha256=%s expected=%s match=%s\n' \
    "$slotkey" "$objhead" "$objsha" "$bare" "$([[ "$objsha" == "$bare" ]] && echo 1 || echo 0)" >>"$dir/objects.txt"
  chk_true "AR2-S1-01" "槽位已登记、暂存对象责任台账无孤立项" \
    "$([[ "$st" == "pending" && "$slots" == "1" && "$orphans" == "0" ]] && echo 1)" \
    "status=$st slots=$slots orphans=$orphans"
  chk_true "AR2-S1-02" "RustFS 暂存对象存在且 SHA-256 与声明一致" \
    "$([[ "$objhead" == "200" && "$objsha" == "$bare" ]] && echo 1)" \
    "head=$objhead sha=$objsha expected=$bare key=$slotkey"
  chk_eq "AR2-S1-03" "kill 前无版本、未写完成审计" "0/0" "$versions/$auditc"

  crash_yajid "$dir" "S1" "S1" || true
  # 崩溃后（重启前）事实：槽位与对象都在，状态未半提交。
  st="$(fact "$dir" "uploads-after-crash" "select status from uploads where id='$up'")"
  slots="$(fact "$dir" "slots-after-crash" "select count(*) from upload_slots where upload_id='$up'")"
  orphans="$(fact "$dir" "orphans-after-crash" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  versions="$(fact "$dir" "versions-after-crash" "select count(*) from work_versions where work_id='$wid'")"
  objhead="$(s3_head "$slotkey")"
  chk_true "AR2-S1-04" "崩溃后无半登记（pending + 槽位 1 + 无孤立/版本 + 对象在）" \
    "$([[ "$st" == "pending" && "$slots" == "1" && "$orphans" == "0" && "$versions" == "0" && "$objhead" == "200" ]] && echo 1)" \
    "status=$st slots=$slots orphans=$orphans versions=$versions objectHead=$objhead"

  restart_yajid "$dir" "S1" "S1" || return 1
  st="$(fact "$dir" "uploads-after-restart" "select status||'|'||coalesce(completion_id,'') from uploads where id='$up'")"
  slots="$(fact "$dir" "slots-after-restart" "select count(*) from upload_slots where upload_id='$up'")"
  versions="$(fact "$dir" "versions-after-restart" "select count(*) from work_versions where work_id='$wid'")"
  objsha="$(s3_sha "$slotkey")"
  local objhead2; objhead2="$(s3_head "$slotkey")"
  printf 'object-sha after-restart key=%s head=%s sha256=%s expected=%s match=%s\n' \
    "$slotkey" "$objhead2" "$objsha" "$bare" "$([[ "$objsha" == "$bare" ]] && echo 1 || echo 0)" >>"$dir/objects.txt"
  chk_true "AR2-S1-05" "重启后状态/槽位/对象保持（原键可续办）" \
    "$([[ "$st" == "pending|" && "$slots" == "1" && "$versions" == "0" && "$objsha" == "$bare" ]] && echo 1)" \
    "status|completion=$st slots=$slots versions=$versions sha=$objsha"

  local out status iserr
  out="$(hrun "s1-status-after-restart" "$dir" status --name "$name")"
  status="$(printf '%s' "$out" | jv status)"
  chk_eq "AR2-S1-06" "重启后 MCP 状态查询为 pending（可续办）" "pending" "$status"

  out="$(hrun "s1-complete-same-key" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete")"
  iserr="$(printf '%s' "$out" | jv isError)"
  status="$(printf '%s' "$out" | jv status)"
  auditc="$(fact "$dir" "audit-complete-after" "select count(*) from audit where action='transfer.upload_complete' and target_id='$up' and result='success'")"
  chk_true "AR2-S1-07" "原 uploadId + 原幂等键 complete 成功且只写一次审计" \
    "$([[ "$iserr" == "False" && "$status" == "uploaded" && "$auditc" == "1" ]] && echo 1)" \
    "isError=$iserr status=$status audit=$auditc"

  out="$(hrun "s1-create-version-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"
  local vid; vid="$(printf '%s' "$out" | jv versionId)"
  versions="$(fact "$dir" "versions-after-create" "select count(*) from work_versions where work_id='$wid'")"
  local consumed receipt
  consumed="$(fact "$dir" "consumption-row" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  out="$(hrun "s1-status-after-consume" "$dir" status --name "$name")"
  receipt="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  local auditv; auditv="$(fact "$dir" "audit-version-after" "select count(*) from audit where action='version.create' and target_id='$vid' and result='success'")"
  chk_true "AR2-S1-08" "create_version 成功：唯一版本、upload used、回执 versionId 一致" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" && "$receipt" == "$vid" && "$auditv" == "1" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed receipt=$receipt audit=$auditv"

  local out2 vid2 replay
  out2="$(hrun "s1-create-version-replay" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  vid2="$(printf '%s' "$out2" | jv versionId)"
  replay="$(printf '%s' "$out2" | jv idempotentReplayed)"
  versions="$(fact "$dir" "versions-after-replay" "select count(*) from work_versions where work_id='$wid'")"
  chk_true "AR2-S1-09" "同键重放返回原版本（idempotentReplayed=true），没有第二个版本" \
    "$([[ "$replay" == "True" && "$vid2" == "$vid" && "$versions" == "1" ]] && echo 1)" \
    "replay=$replay vid=$vid2 versions=$versions"

  out="$(hrun "s1-complete-replay" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete")"
  replay="$(printf '%s' "$out" | jv idempotentReplayed)"
  status="$(printf '%s' "$out" | jv status)"
  auditc="$(fact "$dir" "audit-complete-after-replay" "select count(*) from audit where action='transfer.upload_complete' and target_id='$up' and result='success'")"
  chk_true "AR2-S1-10" "重复 complete 幂等重放，不重复写审计" \
    "$([[ "$replay" == "True" && "$status" == "uploaded" && "$auditc" == "1" ]] && echo 1)" \
    "replay=$replay status=$status audit=$auditc"

  sleep 1
  local tail_objects orphan_left storage_left
  tail_objects="$(s3_list "$dir" "objects-after-consume" "tmp/uploads/$up/" | grep -c . || true)"
  orphan_left="$(fact "$dir" "orphans-after-consume" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  storage_left="$(fact "$dir" "storage-key-after-consume" "select case when coalesce(storage_key,'')='' then 'empty' else 'present' end from uploads where id='$up'")"
  chk_true "AR2-S1-11" "消费后暂存对象回收、无孤立台账、回执行不再持有字节引用" \
    "$([[ "$tail_objects" == "0" && "$orphan_left" == "0" && "$storage_left" == "empty" ]] && echo 1)" \
    "objects=$tail_objects orphans=$orphan_left storageKey=$storage_left"
  return 0
}

# =============================================================================
# S1L：旧单包 PUT 写对象成功、业务提交事务中 SIGKILL → 责任台账 + 原键重试
# =============================================================================
scenario_s1_legacy() {
  local dir="$EVID/scenario-1l-legacy-kill" name="s1l" up wid sha bare
  mkdir -p "$dir"
  say "== S1L：旧单包 PUT 写 RustFS 后、业务提交事务中 SIGKILL yajid =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single legacy mcp ||
    { ga_check_fail "AR2-S1L-00" "S1L 前置失败" "见 steps.log"; return 1; }
  up="$(hstate uploads "$name" id)"
  wid="$(hstate uploads "$name" workId)"
  sha="$(hstate uploads "$name" sha256)"
  bare="${sha#sha256:}"
  trigger_sleep_uploaded_install "$dir" "$up" ||
    { ga_check_fail "AR2-S1L-00" "S1L 注入触发器安装失败" "见 db.txt"; return 1; }
  local putout="$dir/legacy-put.json"
  bg_harness "s1l-put-inflight" "$dir" "$putout" put --name "$name"
  local bgpid="$BG_PID"
  sleep 3
  local blocked objects_before upstatus storage_before
  blocked="$(fact "$dir" "blocked-transaction" "select count(*) from pg_stat_activity where datname=current_database() and state='active' and wait_event='PgSleep' and query like '%set status=''uploaded''%' and pid<>pg_backend_pid()")"
  objects_before="$(s3_list "$dir" "objects-during-window" "tmp/uploads/$up/")"
  upstatus="$(fact "$dir" "status-during-window" "select status from uploads where id='$up'")"
  storage_before="$(fact "$dir" "storage-key-during-window" "select coalesce(storage_key,'<empty>') from uploads where id='$up'")"
  local objkey objsha
  objkey="$(printf '%s\n' "$objects_before" | awk 'NF>=2{print $1; exit}')"
  objsha="$(s3_sha "$objkey" 2>/dev/null || true)"
  printf 'object-sha during-window key=%s sha256=%s expected=%s match=%s\n' \
    "$objkey" "$objsha" "$bare" "$([[ "$objsha" == "$bare" ]] && echo 1 || echo 0)" >>"$dir/objects.txt"
  chk_true "AR2-S1L-01" "崩溃窗口真实：对象已写、业务提交事务阻塞、uploads 仍未 uploaded" \
    "$([[ "$blocked" == "1" && -n "$objkey" && "$upstatus" == "pending" ]] && echo 1)" \
    "blocked=$blocked key=$objkey status=$upstatus storage=$storage_before"

  crash_yajid "$dir" "S1L" "S1L" || true
  wait_bg "s1l-put-crashed" "$dir" "$putout"
  local client; client="$(cat "$putout" 2>/dev/null || true)"
  local orphans ledger_key
  upstatus="$(fact "$dir" "status-after-crash" "select status from uploads where id='$up'")"
  orphans="$(fact "$dir" "orphans-after-crash" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  ledger_key="$(fact "$dir" "orphan-ledger-key" "select key from upload_orphan_objects where upload_id='$up' order by created_at limit 1")"
  objsha="$(s3_sha "$ledger_key" 2>/dev/null || true)"
  local versions; versions="$(fact "$dir" "versions-after-crash" "select count(*) from work_versions where work_id='$wid'")"
  printf 'object-sha orphan-ledger key=%s sha256=%s expected=%s match=%s\n' \
    "$ledger_key" "$objsha" "$bare" "$([[ "$objsha" == "$bare" ]] && echo 1 || echo 0)" >>"$dir/objects.txt"
  chk_true "AR2-S1L-02" "崩溃后无半登记：uploads 仍 pending，无版本/无 uploaded 审计" \
    "$([[ "$upstatus" == "pending" && "$versions" == "0" ]] && echo 1)" \
    "status=$upstatus versions=$versions client=$(printf '%s' "$client" | head -c 200)"
  chk_true "AR2-S1L-03" "丢失责任被保留：对象在 RustFS 且 upload_orphan_objects 台账有同一 key" \
    "$([[ "$orphans" == "1" && -n "$ledger_key" && "$objsha" == "$bare" ]] && echo 1)" \
    "orphans=$orphans key=$ledger_key sha=$objsha expected=$bare"

  trigger_sleep_uploaded_drop "$dir"
  restart_yajid "$dir" "S1L" "S1L" || return 1
  # 原 URL / 原字节 / 同一实例 API Bearer 重试：旧单包 PUT 上传即完成。
  local retry; retry="$(hrun "s1l-put-retry" "$dir" put --name "$name")"
  local retrystatus; retrystatus="$(printf '%s' "$retry" | jv status)"
  upstatus="$(fact "$dir" "status-after-retry" "select status||'|'||storage_key from uploads where id='$up'")"
  local objects_after_retry retry_key
  objects_after_retry="$(s3_list "$dir" "objects-after-retry" "tmp/uploads/$up/")"
  retry_key="$(printf '%s' "$upstatus" | sed 's/^uploaded|//')"
  orphans="$(fact "$dir" "orphans-after-retry" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  local retry_sha; retry_sha="$(s3_sha "$retry_key" 2>/dev/null || true)"
  printf 'object-sha after-retry key=%s sha256=%s expected=%s match=%s\n' \
    "$retry_key" "$retry_sha" "$bare" "$([[ "$retry_sha" == "$bare" ]] && echo 1 || echo 0)" >>"$dir/objects.txt"
  chk_true "AR2-S1L-04" "重启后原 URL/原字节重试成功（uploaded，新唯一 key），旧台账仍在" \
    "$([[ "$retrystatus" == "uploaded" && "$upstatus" == uploaded\|* && "$orphans" == "1" && "$retry_sha" == "$bare" ]] && echo 1)" \
    "retryStatus=$retrystatus upload=$upstatus orphans=$orphans retrySha=$retry_sha"

  local adminout adminrc deleted orphans upstatus objs_after_cleanup orphan_due
  orphan_due="$(fact "$dir" "orphan-grace-remaining" "select coalesce(round(extract(epoch from next_attempt_at-now()))::text,'<none>') from upload_orphan_objects where upload_id='$up' order by created_at limit 1")"
  adminout="$(run_admin "cleanup-uploads" "$dir/admin-cleanup.json" cleanup-uploads -execute -json)"; adminrc=$?
  deleted="$(printf '%s' "$adminout" | python3 -c 'import json,sys
try:
    d=json.load(sys.stdin)
    print((d.get("orphanObjects") or {}).get("deleted",-1))
except Exception:
    print(-1)')"
  orphans="$(fact "$dir" "orphans-after-immediate-admin-cleanup" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  upstatus="$(fact "$dir" "status-after-immediate-admin-cleanup" "select status from uploads where id='$up'")"
  objs_after_cleanup="$(s3_list "$dir" "objects-after-immediate-admin-cleanup" "tmp/uploads/$up/" | grep -c . || true)"
  chk_true "AR2-S1L-05" "即时清理不误删 grace 窗口内的暂存对象（台账保留，上传会话不受影响）" \
    "$([[ "$adminrc" == "0" && "$deleted" == "0" && "$orphans" == "1" && "$upstatus" == "uploaded" && "$objs_after_cleanup" == "2" && "$orphan_due" =~ ^[0-9]+$ && "$orphan_due" -ge 60 && "$orphan_due" -le 180 ]] && echo 1)" \
    "adminRc=$adminrc deleted=$deleted orphans=$orphans status=$upstatus objects=$objs_after_cleanup orphanDueSeconds=$orphan_due"

  # 测试时钟推进：只把本场景孤儿台账的 next_attempt_at 置为 now()，验证 grace 到期后的
  # 有界复扫会删除该对象，不等待真实 2 分钟（属测试注入，不改变产品代码）。
  sql_do "$dir" "expire-orphan-grace-for-test" "update upload_orphan_objects set next_attempt_at=now() where upload_id='$up'" >/dev/null
  adminout="$(run_admin "cleanup-uploads-after-grace" "$dir/admin-cleanup-after-grace.json" cleanup-uploads -execute -json)"; adminrc=$?
  deleted="$(printf '%s' "$adminout" | python3 -c 'import json,sys
try:
    d=json.load(sys.stdin)
    print((d.get("orphanObjects") or {}).get("deleted",-1))
except Exception:
    print(-1)')"
  orphans="$(fact "$dir" "orphans-after-grace-cleanup" "select count(*) from upload_orphan_objects where upload_id='$up'")"
  upstatus="$(fact "$dir" "status-after-grace-cleanup" "select status from uploads where id='$up'")"
  objs_after_cleanup="$(s3_list "$dir" "objects-after-grace-cleanup" "tmp/uploads/$up/" | grep -c . || true)"
  chk_true "AR2-S1L-05B" "grace 到期后运维清理器复扫删除孤儿对象（deleted=1），已上传会话不受影响" \
    "$([[ "$adminrc" == "0" && "$deleted" == "1" && "$orphans" == "0" && "$upstatus" == "uploaded" && "$objs_after_cleanup" == "1" ]] && echo 1)" \
    "adminRc=$adminrc deleted=$deleted orphans=$orphans status=$upstatus objects=$objs_after_cleanup"

  local out; out="$(hrun "s1l-create-version" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local iserr vid; iserr="$(printf '%s' "$out" | jv isError)"; vid="$(printf '%s' "$out" | jv versionId)"
  sleep 1
  versions="$(fact "$dir" "versions-after-consume" "select count(*) from work_versions where work_id='$wid'")"
  local uploadrows; uploadrows="$(fact "$dir" "upload-row-after-consume" "select count(*) from uploads where id='$up'")"
  local objleft; objleft="$(s3_list "$dir" "objects-after-consume" "tmp/uploads/$up/" | grep -c . || true)"
  chk_true "AR2-S1L-06" "旧模式消费只产生 1 个版本，原上传行/对象被清理" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$uploadrows" == "0" && "$objleft" == "0" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions uploadRows=$uploadrows objects=$objleft"
  return 0
}

# =============================================================================
# S2A：create_version 消费事务注错 → 同键续办
# =============================================================================
scenario_s2a() {
  local dir="$EVID/scenario-2a-consume-tx-error" name="s2a" up wid
  mkdir -p "$dir"
  say "== S2A：create_version 消费事务注错（trigger 抛异常） =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp || { ga_check_fail "AR2-S2A-00" "S2A 前置失败" "见 steps.log"; return 1; }
  hrun "s2a-put" "$dir" put --name "$name" >/dev/null
  hrun "s2a-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" >/dev/null
  up="$(hstate uploads "$name" id)"; wid="$(hstate uploads "$name" workId)"
  trigger_reject_consume_install "$dir" "$up" || { ga_check_fail "AR2-S2A-00" "注入触发器安装失败" "见 db.txt"; return 1; }
  local out iserr code
  out="$(hrun "s2a-consume-injected-failure" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; code="$(printf '%s' "$out" | jv code)"
  local versions upstatus idem
  versions="$(fact "$dir" "versions-after-failure" "select count(*) from work_versions where work_id='$wid'")"
  upstatus="$(fact "$dir" "upload-after-failure" "select status from uploads where id='$up'")"
  idem="$(fact "$dir" "idem-rows-after-failure" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-version'")"
  chk_true "AR2-S2A-01" "消费事务失败返回可重试错误，且不落半成品版本/未消费上传" \
    "$([[ "$iserr" == "True" && "$code" == "retry_same_key" && "$versions" == "0" && "$upstatus" == "uploaded" && "$idem" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code versions=$versions upload=$upstatus idemRows=$idem"
  trigger_reject_consume_drop "$dir"
  out="$(hrun "s2a-retry-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; local vid; vid="$(printf '%s' "$out" | jv versionId)"
  versions="$(fact "$dir" "versions-after-retry" "select count(*) from work_versions where work_id='$wid'")"
  local consumed; consumed="$(fact "$dir" "consumption-after-retry" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  idem="$(fact "$dir" "idem-rows-after-retry" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-version'")"
  chk_true "AR2-S2A-02" "故障解除后同一 uploadId + 同一幂等键成功，唯一版本且 upload used" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" && "$idem" == "1" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed idemRows=$idem"
  out="$(hrun "s2a-replay-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local vid2 replay; vid2="$(printf '%s' "$out" | jv versionId)"; replay="$(printf '%s' "$out" | jv idempotentReplayed)"
  versions="$(fact "$dir" "versions-after-replay" "select count(*) from work_versions where work_id='$wid'")"
  chk_true "AR2-S2A-03" "再次同键重放仍为唯一版本（不重复建版）" \
    "$([[ "$replay" == "True" && "$vid2" == "$vid" && "$versions" == "1" ]] && echo 1)" \
    "replay=$replay vid=$vid2 versions=$versions"
  out="$(hrun "s2a-status-receipt" "$dir" status --name "$name")"
  local rst rvid; rst="$(printf '%s' "$out" | jv status)"; rvid="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  chk_true "AR2-S2A-04" "MCP 状态回执与已提交版本一致（used + consumption.versionId）" \
    "$([[ "$rst" == "used" && "$rvid" == "$vid" ]] && echo 1)" "status=$rst receiptVersion=$rvid version=$vid"
  return 0
}

# =============================================================================
# S2B：消费事务进行中终止 DB 连接 → 同键续办
# =============================================================================
scenario_s2b() {
  local dir="$EVID/scenario-2b-db-connection" name="s2b" up wid
  mkdir -p "$dir"
  say "== S2B：create_version 消费事务中 DB 连接被终止 =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp || { ga_check_fail "AR2-S2B-00" "S2B 前置失败" "见 steps.log"; return 1; }
  hrun "s2b-put" "$dir" put --name "$name" >/dev/null
  hrun "s2b-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" >/dev/null
  up="$(hstate uploads "$name" id)"; wid="$(hstate uploads "$name" workId)"
  trigger_sleep_used_install "$dir" "$up" || { ga_check_fail "AR2-S2B-00" "注入触发器安装失败" "见 db.txt"; return 1; }
  local outfile="$dir/consume-inflight.json"
  bg_harness "s2b-consume-inflight" "$dir" "$outfile" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version"
  sleep 2
  local backend_pid; backend_pid="$(fact "$dir" "consume-backend-pid" "select pid from pg_stat_activity where datname=current_database() and state='active' and query like '%set status=''used''%' and pid<>pg_backend_pid() limit 1" | tr -d '[:space:]')"
  chk_true "AR2-S2B-01" "消费事务真实在途（PG 后端正在执行 uploads→used 且处于 pg_sleep 窗口）" \
    "$([[ -n "$backend_pid" ]] && echo 1)" "backendPid=$backend_pid"
  sql_do "$dir" "terminate-consume-backend" "select pg_terminate_backend(${backend_pid:-0})" >/dev/null
  wait_bg "s2b-consume-terminated" "$dir" "$outfile"
  local client="$BG_OUT"
  local iserr code versions upstatus idem
  iserr="$(printf '%s' "$client" | jv isError 2>/dev/null || true)"
  code="$(printf '%s' "$client" | jv code 2>/dev/null || true)"
  versions="$(fact "$dir" "versions-after-disconnect" "select count(*) from work_versions where work_id='$wid'")"
  upstatus="$(fact "$dir" "upload-after-disconnect" "select status from uploads where id='$up'")"
  idem="$(fact "$dir" "idem-rows-after-disconnect" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-version'")"
  chk_true "AR2-S2B-02" "连接中断导致提交结果未知（retry_same_key），DB 无半成品版本且 upload 仍 uploaded" \
    "$([[ "$code" == "retry_same_key" && "$versions" == "0" && "$upstatus" == "uploaded" && "$idem" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code versions=$versions upload=$upstatus idemRows=$idem client=$(printf '%s' "$client" | head -c 200)"
  trigger_sleep_used_drop "$dir"
  local out; out="$(hrun "s2b-retry-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local vid; vid="$(printf '%s' "$out" | jv versionId)"; iserr="$(printf '%s' "$out" | jv isError)"
  versions="$(fact "$dir" "versions-after-retry" "select count(*) from work_versions where work_id='$wid'")"
  local consumed; consumed="$(fact "$dir" "consumption-after-retry" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  chk_true "AR2-S2B-03" "同键重试成功：唯一版本、upload used、回执一致" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed"
  out="$(hrun "s2b-status-receipt" "$dir" status --name "$name")"
  local rst rvid; rst="$(printf '%s' "$out" | jv status)"; rvid="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  chk_true "AR2-S2B-04" "MCP 状态回执与已提交版本一致（used + consumption.versionId）" \
    "$([[ "$rst" == "used" && "$rvid" == "$vid" ]] && echo 1)" "status=$rst receiptVersion=$rvid version=$vid"
  return 0
}

# =============================================================================
# S2C：消费事务进行中 SIGKILL yajid → 重启后同键续办
# =============================================================================
scenario_s2c() {
  local dir="$EVID/scenario-2c-process-kill-consume" name="s2c" up wid
  mkdir -p "$dir"
  say "== S2C：create_version 消费事务中 SIGKILL yajid =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp || { ga_check_fail "AR2-S2C-00" "S2C 前置失败" "见 steps.log"; return 1; }
  hrun "s2c-put" "$dir" put --name "$name" >/dev/null
  hrun "s2c-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" >/dev/null
  up="$(hstate uploads "$name" id)"; wid="$(hstate uploads "$name" workId)"
  trigger_sleep_used_install "$dir" "$up" || { ga_check_fail "AR2-S2C-00" "注入触发器安装失败" "见 db.txt"; return 1; }
  local outfile="$dir/consume-inflight.json"
  bg_harness "s2c-consume-inflight" "$dir" "$outfile" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version"
  sleep 2
  crash_yajid "$dir" "S2C" "S2C" || true
  wait_bg "s2c-consume-crashed" "$dir" "$outfile"
  local client="$BG_OUT"
  sleep 1
  local versions upstatus idem
  versions="$(fact "$dir" "versions-after-kill" "select count(*) from work_versions where work_id='$wid'")"
  upstatus="$(fact "$dir" "upload-after-kill" "select status from uploads where id='$up'")"
  idem="$(fact "$dir" "idem-rows-after-kill" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-version'")"
  chk_true "AR2-S2C-01" "进程被杀后 DB 回滚：0 版本、upload 仍 uploaded、无幂等结果行" \
    "$([[ "$versions" == "0" && "$upstatus" == "uploaded" && "$idem" == "0" ]] && echo 1)" \
    "versions=$versions upload=$upstatus idemRows=$idem client=$(printf '%s' "$client" | head -c 200)"
  trigger_sleep_used_drop "$dir"
  restart_yajid "$dir" "S2C" "S2C" || return 1
  local out; out="$(hrun "s2c-retry-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local iserr vid; iserr="$(printf '%s' "$out" | jv isError)"; vid="$(printf '%s' "$out" | jv versionId)"
  versions="$(fact "$dir" "versions-after-retry" "select count(*) from work_versions where work_id='$wid'")"
  local consumed; consumed="$(fact "$dir" "consumption-after-retry" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  chk_true "AR2-S2C-02" "重启后同一 uploadId + 同一幂等键成功，且只有 1 个版本" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed"
  out="$(hrun "s2c-status-receipt" "$dir" status --name "$name")"
  local rst rvid; rst="$(printf '%s' "$out" | jv status)"; rvid="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  chk_true "AR2-S2C-03" "MCP 状态回执与已提交版本一致（used + consumption.versionId）" \
    "$([[ "$rst" == "used" && "$rvid" == "$vid" ]] && echo 1)" "status=$rst receiptVersion=$rvid version=$vid"
  return 0
}

# =============================================================================
# S2D：请求已发送但响应丢失（提交结果未知）→ 同键重试收敛唯一版本
# =============================================================================
scenario_s2d() {
  local dir="$EVID/scenario-2d-response-lost" name="s2d" up wid
  mkdir -p "$dir"
  say "== S2D：create_version 请求完整发送后客户端断开 =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp || { ga_check_fail "AR2-S2D-00" "S2D 前置失败" "见 steps.log"; return 1; }
  hrun "s2d-put" "$dir" put --name "$name" >/dev/null
  hrun "s2d-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" >/dev/null
  up="$(hstate uploads "$name" id)"; wid="$(hstate uploads "$name" workId)"
  hrun "s2d-request-abort" "$dir" create-version-abort --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version" >/dev/null
  sleep 3
  local before_versions before_idem
  before_versions="$(fact "$dir" "versions-after-abort" "select count(*) from work_versions where work_id='$wid'")"
  before_idem="$(fact "$dir" "idem-rows-after-abort" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-version'")"
  note "S2D 断开后提交结果未知：versions=$before_versions idemRows=${before_idem}（0 或 1 都是允许的未知结果）"
  local out iserr vid versions consumed
  out="$(hrun "s2d-retry-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; vid="$(printf '%s' "$out" | jv versionId)"
  versions="$(fact "$dir" "versions-after-retry" "select count(*) from work_versions where work_id='$wid'")"
  consumed="$(fact "$dir" "consumption-after-retry" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  chk_true "AR2-S2D-01" "结果未知后用同键重试：仍只有 1 个版本，upload used 且回执一致" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed unknownBefore=$before_versions/$before_idem"
  out="$(hrun "s2d-replay-same-key" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local vid2 replay; vid2="$(printf '%s' "$out" | jv versionId)"; replay="$(printf '%s' "$out" | jv idempotentReplayed)"
  versions="$(fact "$dir" "versions-after-replay" "select count(*) from work_versions where work_id='$wid'")"
  chk_true "AR2-S2D-02" "再次同键调用返回原回执（同一 versionId，无第二版本）" \
    "$([[ "$replay" == "True" && "$vid2" == "$vid" && "$versions" == "1" ]] && echo 1)" \
    "replay=$replay vid=$vid2 versions=$versions"
  out="$(hrun "s2d-status-receipt" "$dir" status --name "$name")"
  local rst rvid; rst="$(printf '%s' "$out" | jv status)"; rvid="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  chk_true "AR2-S2D-03" "MCP 状态回执与已提交版本一致（used + consumption.versionId）" \
    "$([[ "$rst" == "used" && "$rvid" == "$vid" ]] && echo 1)" "status=$rst receiptVersion=$rvid version=$vid"
  return 0
}

# =============================================================================
# S1C（task-11/AR2-FIX）：complete 不带幂等键，终态事务中 SIGKILL → 重启 yajid
# 立即清退上一进程遗留 claim → 原 uploadId 立即重试成功、唯一版本、无重复审计
# =============================================================================
scenario_s1c_no_idem_complete_kill() {
  local dir="$EVID/scenario-1c-no-idem-complete-kill" name="s1c" up wid
  mkdir -p "$dir"
  say "== S1C（AR2-FIX）：无幂等键 complete 终态事务中 SIGKILL → 重启立即重试 =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" single put_grant mcp ||
    { ga_check_fail "AR2-S1C-00" "S1C 前置（作品/上传会话）失败" "见 steps.log"; return 1; }
  hrun "s1c-put" "$dir" put --name "$name" >/dev/null ||
    { ga_check_fail "AR2-S1C-00" "S1C 入站 PUT 失败" "见 steps.log"; return 1; }
  up="$(hstate uploads "$name" id)"
  wid="$(hstate uploads "$name" workId)"
  # 复用 pending→uploaded 的 sleep 触发器：无幂等键 complete 的终态事务会经过该 update。
  trigger_sleep_uploaded_install "$dir" "$up" ||
    { ga_check_fail "AR2-S1C-00" "S1C 注入触发器安装失败" "见 db.txt"; return 1; }
  local outfile="$dir/complete-inflight-noidem.json"
  # 关键：不带 _meta.idempotency_key，complete 不被外层幂等事务包裹，claim 短事务会独立提交。
  bg_harness "s1c-complete-noidem-inflight" "$dir" "$outfile" complete --name "$name"
  sleep 3
  local blocked claim_row st cid lease_s
  blocked="$(fact "$dir" "final-tx-blocked" "select count(*) from pg_stat_activity where datname=current_database() and state='active' and wait_event='PgSleep' and query like '%set status=''uploaded''%' and pid<>pg_backend_pid()")"
  claim_row="$(fact "$dir" "claim-before-kill" "select status||'|'||coalesce(completion_id,'<none>')||'|'||coalesce(round(extract(epoch from completion_expires_at-now()))::text,'<none>') from uploads where id='$up'")"
  IFS='|' read -r st cid lease_s <<<"$claim_row"
  chk_true "AR2-S1C-01" "无幂等键 complete 在途：终态 uploads→uploaded 事务处于 PgSleep 且 claim 已独立提交" \
    "$([[ "$blocked" == "1" && "$st" == "pending" && -n "$cid" && "$cid" != "<none>" ]] && echo 1)" \
    "blocked=$blocked row=$claim_row"
  chk_true "AR2-S1C-02" "完成代次使用短租约（YAJI_UPLOAD_COMPLETION_LEASE；剩余 60–180s，默认 2m）" \
    "$([[ "$lease_s" =~ ^[0-9]+$ && "$lease_s" -ge 60 && "$lease_s" -le 180 ]] && echo 1)" \
    "leaseRemainingSeconds=$lease_s"

  crash_yajid "$dir" "S1C" "S1C" || true
  wait_bg "s1c-complete-crashed" "$dir" "$outfile"
  local client="$BG_OUT"
  sleep 1
  local stale
  stale="$(fact "$dir" "stale-claim-after-kill" "select status||'|'||coalesce(completion_id,'<none>')||'|'||case when completion_expires_at>now() then 'future' else 'expired' end from uploads where id='$up'")"
  chk_true "AR2-S1C-03" "崩溃后残留未过期 claim（修复前现场：同参重试会返回 processing）" \
    "$([[ "$stale" == pending\|* && "$stale" == *"|future" && "$stale" != *"|<none>|"* ]] && echo 1)" \
    "row=$stale client=$(printf '%s' "$client" | head -c 200)"

  local rel_before rel_after
  rel_before="$(grep -c '启动清退遗留上传完成代次' "$GA_YAJID_LOG" 2>/dev/null || true)"
  restart_yajid "$dir" "S1C" "S1C" || return 1
  rel_after="$(grep -c '启动清退遗留上传完成代次' "$GA_YAJID_LOG" 2>/dev/null || true)"
  {
    echo "## claim-release log（restart 前后计数：${rel_before} -> ${rel_after}）"
    grep '启动清退遗留上传完成代次' "$GA_YAJID_LOG" 2>/dev/null | tail -3 || true
  } >>"$dir/claim-release.txt"
  local after_restart
  after_restart="$(fact "$dir" "claim-after-restart" "select status||'|'||coalesce(completion_id,'<none>') from uploads where id='$up'")"
  chk_true "AR2-S1C-04" "重启即清退上一进程遗留 claim（completion_id 置空，无需等满 2m 租约）" \
    "$([[ "$after_restart" == "pending|<none>" && "$rel_after" -gt "$rel_before" ]] && echo 1)" \
    "row=$after_restart startupReleaseLog=${rel_before}->${rel_after}"

  trigger_sleep_uploaded_drop "$dir"
  local t0 t1 retry retry_ms retry_iserr retry_status
  t0="$(python3 -c 'import time;print(time.time())')"
  retry="$(hrun "s1c-complete-retry-same-upload-no-idem" "$dir" complete --name "$name")"
  t1="$(python3 -c 'import time;print(time.time())')"
  retry_ms="$(python3 -c "print(int((float('$t1')-float('$t0'))*1000))")"
  retry_iserr="$(printf '%s' "$retry" | jv isError)"
  retry_status="$(printf '%s' "$retry" | jv status)"
  local row_after cid_after
  row_after="$(fact "$dir" "upload-after-retry" "select status||'|'||coalesce(completion_id,'<none>') from uploads where id='$up'")"
  cid_after="${row_after#uploaded|}"
  {
    echo "staleCompletionId=$cid"
    echo "newCompletionId=$cid_after"
    echo "retryElapsedMs=$retry_ms"
    echo "retryIsError=$retry_iserr"
    echo "retryStatus=$retry_status"
    echo "uploadRowAfterRetry=$row_after"
    echo "startupReleaseLogCount=${rel_before}->${rel_after}"
    echo "note=retryElapsedMs 为 complete 调用耗时（不含重启等待）；重启后未等待租约到期即重试"
  } >"$dir/retry-latency.txt"
  chk_true "AR2-S1C-05" "重启后原 uploadId 立即重试成功（uploaded，新完成代次接管旧 claim，耗时 <5000ms）" \
    "$([[ "$retry_iserr" == "False" && "$retry_status" == "uploaded" && "$row_after" == uploaded\|* && -n "$cid_after" && "$cid_after" != "<none>" && "$cid_after" != "$cid" && "$retry_ms" -lt 5000 ]] && echo 1)" \
    "isError=$retry_iserr status=$retry_status row=$row_after staleClaim=$cid retryMs=$retry_ms"

  local out audit_complete audit_version replay_iserr replay_status
  out="$(hrun "s1c-complete-replay-no-idem" "$dir" complete --name "$name")"
  replay_iserr="$(printf '%s' "$out" | jv isError)"
  replay_status="$(printf '%s' "$out" | jv status)"
  audit_complete="$(fact "$dir" "audit-complete-after-replay" "select count(*) from audit where action='transfer.upload_complete' and target_id='$up' and result='success'")"
  chk_true "AR2-S1C-06" "重复 complete（无幂等键）幂等返回 uploaded，不重复写完成审计" \
    "$([[ "$replay_iserr" == "False" && "$replay_status" == "uploaded" && "$audit_complete" == "1" ]] && echo 1)" \
    "isError=$replay_iserr status=$replay_status audit=$audit_complete"

  local vid versions consumed receipt
  out="$(hrun "s1c-create-version" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  vid="$(printf '%s' "$out" | jv versionId)"
  versions="$(fact "$dir" "versions-after-create" "select count(*) from work_versions where work_id='$wid'")"
  consumed="$(fact "$dir" "consumption-row" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  out="$(hrun "s1c-status-after-consume" "$dir" status --name "$name")"
  receipt="$(printf '%s' "$out" | jv 'consumption.versionId' 2>/dev/null || true)"
  chk_true "AR2-S1C-07" "create_version 唯一版本、upload used、MCP 回执 versionId 一致" \
    "$([[ -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" && "$receipt" == "$vid" ]] && echo 1)" \
    "vid=$vid versions=$versions upload=$consumed receipt=$receipt"

  audit_complete="$(fact "$dir" "audit-complete-final" "select count(*) from audit where action='transfer.upload_complete' and target_id='$up' and result='success'")"
  audit_version="$(fact "$dir" "audit-version" "select count(*) from audit where action='version.create' and target_id='$vid' and result='success'")"
  chk_true "AR2-S1C-08" "审计无重复：transfer.upload_complete=1、version.create=1（崩溃尝试未提交审计）" \
    "$([[ "$audit_complete" == "1" && "$audit_version" == "1" ]] && echo 1)" \
    "uploadCompleteAudit=$audit_complete versionCreateAudit=$audit_version"
  return 0
}

# =============================================================================
# S4：缺片 → complete 4xx（同键不落快照）→ 补齐 → 同键 complete 成功
# =============================================================================
scenario_s4_missing_part() {
  local dir="$EVID/scenario-4-missing-part" name="s4" up wid
  mkdir -p "$dir"
  say "== S4：缺片 → 补齐 → 原键 complete =="
  fn_install_helpers "$dir"
  new_work_upload "$dir" "$name" "$name" multipart put_grant mcp || { ga_check_fail "AR2-S4-00" "S4 前置失败" "见 steps.log"; return 1; }
  up="$(hstate uploads "$name" id)"; wid="$(hstate uploads "$name" workId)"
  hrun "s4-put-part1" "$dir" put --name "$name" --part 1 >/dev/null
  local out iserr code idem slots
  out="$(hrun "s4-complete-missing-part" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete")"
  iserr="$(printf '%s' "$out" | jv isError)"; code="$(printf '%s' "$out" | jv code)"
  idem="$(fact "$dir" "idem-rows-after-4xx" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-complete'")"
  slots="$(fact "$dir" "slots-after-missing" "select count(*) from upload_slots where upload_id='$up'")"
  chk_true "AR2-S4-01" "缺片 complete 返回 upload_incomplete，且 4xx 不落幂等快照" \
    "$([[ "$iserr" == "True" && "$code" == "upload_incomplete" && "$idem" == "0" && "$slots" == "1" ]] && echo 1)" \
    "isError=$iserr code=$code idemRows=$idem slots=$slots"
  hrun "s4-put-part2" "$dir" put --name "$name" --part 2 >/dev/null
  out="$(hrun "s4-complete-same-key-after-fill" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete")"
  iserr="$(printf '%s' "$out" | jv isError)"; local status; status="$(printf '%s' "$out" | jv status)"
  idem="$(fact "$dir" "idem-rows-after-success" "select count(*) from idempotency_keys where key='ar2-${RUN_ID}-${name}-complete'")"
  slots="$(fact "$dir" "slots-after-fill" "select count(*) from upload_slots where upload_id='$up'")"
  chk_true "AR2-S4-02" "补齐分片后同一幂等键 complete 成功（uploaded），幂等快照此时才写入" \
    "$([[ "$iserr" == "False" && "$status" == "uploaded" && "$idem" == "1" && "$slots" == "2" ]] && echo 1)" \
    "isError=$iserr status=$status idemRows=$idem slots=$slots"
  out="$(hrun "s4-create-version" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; local vid; vid="$(printf '%s' "$out" | jv versionId)"
  local versions consumed
  versions="$(fact "$dir" "versions-after-create" "select count(*) from work_versions where work_id='$wid'")"
  consumed="$(fact "$dir" "consumption-row" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  chk_true "AR2-S4-03" "补齐后消费成功：唯一版本、upload used、回执一致" \
    "$([[ "$iserr" == "False" && -n "$vid" && "$versions" == "1" && "$consumed" == "used|$vid" ]] && echo 1)" \
    "isError=$iserr vid=$vid versions=$versions upload=$consumed"
  return 0
}

# =============================================================================
# S3：complete 与撤销竞态（撤销先提交 / complete 先提交 / 消费先提交后撤销）
# =============================================================================
scenario_s3_revoke() {
  local dir="$EVID/scenario-3-complete-vs-revoke" name
  mkdir -p "$dir"
  say "== S3：complete 与撤销竞态 =="
  fn_install_helpers "$dir"

  # 3A 撤销先提交：complete 的 claim 事务被拖慢，撤销在最终短事务前提交。
  name="r3a"
  hrun "s3a-new-cred" "$dir" new-cred --name "cred-${name}" --resource mcp >/dev/null
  new_work_upload "$dir" "$name" "$name" single put_grant "cred-${name}" || { ga_check_fail "AR2-S3A-00" "S3A 前置失败" "见 steps.log"; return 1; }
  hrun "s3a-put" "$dir" put --name "$name" >/dev/null
  local up; up="$(hstate uploads "$name" id)"
  trigger_sleep_claim_install "$dir" "$up" || { ga_check_fail "AR2-S3A-00" "S3A 注入失败" "见 db.txt"; return 1; }
  local outfile="$dir/complete-inflight.json"
  bg_harness "s3a-complete-inflight" "$dir" "$outfile" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete"
  sleep 1
  hrun "s3a-revoke" "$dir" revoke --cred "cred-${name}" >/dev/null
  wait_bg "s3a-complete-late" "$dir" "$outfile"
  local out="$BG_OUT"
  trigger_sleep_claim_drop "$dir"
  local iserr code status completion versions
  iserr="$(printf '%s' "$out" | jv isError 2>/dev/null || true)"; code="$(printf '%s' "$out" | jv code 2>/dev/null || true)"
  status="$(fact "$dir" "upload-status" "select status from uploads where id='$up'")"
  completion="$(fact "$dir" "completion-id" "select coalesce(completion_id,'<empty>') from uploads where id='$up'")"
  versions="$(fact "$dir" "versions" "select count(*) from work_versions where work_id='$(hstate uploads "$name" workId)'")"
  out="$(hrun "s3a-status-old-token" "$dir" status --name "$name" --cred-override "cred-${name}")"
  local oldok oldcode; oldok="$(printf '%s' "$out" | jv ok)"; oldcode="$(printf '%s' "$out" | jv code)"
  chk_true "AR2-S3A-01" "撤销先提交：迟到 complete 被拒（not_found/invalid_token），无 uploaded/版本" \
    "$([[ "$iserr" == "True" && ( "$code" == "not_found" || "$code" == "invalid_token" ) && "$status" == "pending" && "$completion" == "<empty>" && "$versions" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code status=$status completion=$completion versions=$versions"
  chk_true "AR2-S3A-02" "撤销后的旧 access token 无法读取该上传会话" \
    "$([[ "$oldok" == "False" && ( "$oldcode" == "invalid_token" || "$oldcode" == "not_found" ) ]] && echo 1)" \
    "statusOk=$oldok code=$oldcode"

  # 3B complete 先提交：撤销不回退已提交的 uploaded 状态；消费被拒。
  name="r3b"
  hrun "s3b-new-cred" "$dir" new-cred --name "cred-${name}" --resource mcp >/dev/null
  new_work_upload "$dir" "$name" "$name" single put_grant "cred-${name}" || { ga_check_fail "AR2-S3B-00" "S3B 前置失败" "见 steps.log"; return 1; }
  hrun "s3b-put" "$dir" put --name "$name" >/dev/null
  local outb; outb="$(hrun "s3b-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete")"
  local bstatus; bstatus="$(printf '%s' "$outb" | jv status)"
  hrun "s3b-revoke" "$dir" revoke --cred "cred-${name}" >/dev/null
  up="$(hstate uploads "$name" id)"
  versions="$(fact "$dir" "versions-before-consume" "select count(*) from work_versions where work_id='$(hstate uploads "$name" workId)'")"
  out="$(hrun "s3b-consume-after-revoke" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; code="$(printf '%s' "$out" | jv code)"
  status="$(fact "$dir" "upload-status-after-revoke" "select status from uploads where id='$up'")"
  local versions2; versions2="$(fact "$dir" "versions-after-revoke" "select count(*) from work_versions where work_id='$(hstate uploads "$name" workId)'")"
  chk_true "AR2-S3B-01" "complete 先提交则 uploaded 不因撤销回退（保存终态）" \
    "$([[ "$bstatus" == "uploaded" && "$status" == "uploaded" ]] && echo 1)" \
    "completeStatus=$bstatus uploadAfterRevoke=$status"
  chk_true "AR2-S3B-02" "撤销后消费被拒（invalid_token），不产生版本" \
    "$([[ "$iserr" == "True" && "$code" == "invalid_token" && "$versions" == "0" && "$versions2" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code versions=$versions/$versions2"

  # 3C 消费先提交：版本与 used 回执不因后续撤销回退；旧凭据不能再建版。
  name="r3c"
  hrun "s3c-new-cred" "$dir" new-cred --name "cred-${name}" --resource mcp >/dev/null
  new_work_upload "$dir" "$name" "$name" single put_grant "cred-${name}" || { ga_check_fail "AR2-S3C-00" "S3C 前置失败" "见 steps.log"; return 1; }
  hrun "s3c-put" "$dir" put --name "$name" >/dev/null
  hrun "s3c-complete" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" >/dev/null
  local outc; outc="$(hrun "s3c-create-version" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  local cvid; cvid="$(printf '%s' "$outc" | jv versionId)"
  hrun "s3c-revoke" "$dir" revoke --cred "cred-${name}" >/dev/null
  up="$(hstate uploads "$name" id)"
  local consumed vrows vstate
  consumed="$(fact "$dir" "consumption-after-revoke" "select status||'|'||coalesce(consumed_version_id,'') from uploads where id='$up'")"
  vrows="$(fact "$dir" "version-state-after-revoke" "select id||'|'||status from work_versions where id='$cvid'")"
  out="$(hrun "s3c-create-version-after-revoke" "$dir" create-version --name "$name" --semver v1.0.0 --idem-key "ar2-${RUN_ID}-${name}-version")"
  iserr="$(printf '%s' "$out" | jv isError)"; code="$(printf '%s' "$out" | jv code)"
  vrows="$(fact "$dir" "version-state-final" "select id||'|'||status from work_versions where id='$cvid'")"
  chk_true "AR2-S3C-01" "消费已提交：upload used + consumed_version_id 指向版本，撤销后版本仍 ready" \
    "$([[ "$consumed" == "used|$cvid" && "$vrows" == "$cvid|ready" ]] && echo 1)" \
    "upload=$consumed version=$vrows"
  chk_true "AR2-S3C-02" "撤销后旧凭据无法再次建版（invalid_token），终态未被改写" \
    "$([[ "$iserr" == "True" && "$code" == "invalid_token" && "$vrows" == "$cvid|ready" ]] && echo 1)" \
    "isError=$iserr code=$code version=$vrows"
  return 0
}

# =============================================================================
# S5（最后执行）：complete 与停用竞态；重新启用不复活旧凭据/新族不能接管
# =============================================================================
scenario_s5_disable() {
  local dir="$EVID/scenario-5-complete-vs-disable" name="r5a"
  mkdir -p "$dir"
  say "== S5：complete 与停用竞态（本场景最后执行，停用会撤销该账号全部凭据） =="
  fn_install_helpers "$dir"
  hrun "s5-new-cred" "$dir" new-cred --name "cred-${name}" --resource mcp >/dev/null
  new_work_upload "$dir" "$name" "$name" single put_grant "cred-${name}" || { ga_check_fail "AR2-S5-00" "S5 前置失败" "见 steps.log"; return 1; }
  hrun "s5-put" "$dir" put --name "$name" >/dev/null
  local up; up="$(hstate uploads "$name" id)"
  trigger_sleep_claim_install "$dir" "$up" || { ga_check_fail "AR2-S5-00" "S5 注入失败" "见 db.txt"; return 1; }
  local outfile="$dir/complete-inflight.json"
  bg_harness "s5-complete-inflight" "$dir" "$outfile" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete"
  sleep 1
  sql_do "$dir" "disable-user" "update users set status='disabled' where username='linjian'" >/dev/null
  wait_bg "s5-complete-while-disabled" "$dir" "$outfile"
  local out="$BG_OUT"
  trigger_sleep_claim_drop "$dir"
  local iserr code status completion versions
  iserr="$(printf '%s' "$out" | jv isError 2>/dev/null || true)"; code="$(printf '%s' "$out" | jv code 2>/dev/null || true)"
  status="$(fact "$dir" "upload-status" "select status from uploads where id='$up'")"
  completion="$(fact "$dir" "completion-id" "select coalesce(completion_id,'<empty>') from uploads where id='$up'")"
  versions="$(fact "$dir" "versions" "select count(*) from work_versions where work_id='$(hstate uploads "$name" workId)'")"
  chk_true "AR2-S5-01" "停用先提交：迟到 complete 被拒，uploads 仍 pending、无版本" \
    "$([[ "$iserr" == "True" && ( "$code" == "not_found" || "$code" == "invalid_token" ) && "$status" == "pending" && "$completion" == "<empty>" && "$versions" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code status=$status completion=$completion versions=$versions"

  sql_do "$dir" "re-enable-user" "update users set status='active' where username='linjian'" >/dev/null
  out="$(hrun "s5-new-cred-after-reenable" "$dir" new-cred --name "cred-${name}-b" --resource mcp)"
  local newcredok; newcredok="$(printf '%s' "$out" | jv ok)"
  out="$(hrun "s5-status-old-token" "$dir" status --name "$name" --cred-override "cred-${name}")"
  local oldok oldcode; oldok="$(printf '%s' "$out" | jv ok)"; oldcode="$(printf '%s' "$out" | jv code)"
  chk_true "AR2-S5-02" "重新启用后旧 access token 不复活（无法读取上传会话）" \
    "$([[ "$oldok" == "False" && ( "$oldcode" == "invalid_token" || "$oldcode" == "not_found" ) ]] && echo 1)" \
    "oldTokenOk=$oldok code=$oldcode newCredOk=$newcredok"
  out="$(hrun "s5-complete-new-family" "$dir" complete --name "$name" --idem-key "ar2-${RUN_ID}-${name}-complete" --cred "cred-${name}-b")"
  iserr="$(printf '%s' "$out" | jv isError)"; code="$(printf '%s' "$out" | jv code)"
  status="$(fact "$dir" "upload-status-after-new-family" "select status from uploads where id='$up'")"
  versions="$(fact "$dir" "versions-after-new-family" "select count(*) from work_versions where work_id='$(hstate uploads "$name" workId)'")"
  chk_true "AR2-S5-03" "停用后新登录族不能接管旧会话（complete 被拒），无 uploaded/版本" \
    "$([[ "$iserr" == "True" && ( "$code" == "not_found" || "$code" == "forbidden" ) && "$status" == "pending" && "$versions" == "0" ]] && echo 1)" \
    "isError=$iserr code=$code status=$status versions=$versions"
  return 0
}

# =============================================================================
# 证据脱敏：已知运行时凭据 + 通用凭据模式；返回 0=PASS
# =============================================================================
sanitize_evidence() {
  local stack_state_arg="${1:-$GA_STACK_STATE}" compose_env_arg="${2:-$GA_COMPOSE_ENV}"
  python3 - "$EVID" "$RUN_DIR/state.json" "$stack_state_arg" "$compose_env_arg" <<'PY'
import json
import os
import re
import sys

evid, state_path, stack_state, compose_env = sys.argv[1:5]
secrets = set()


def add(value):
    value = (value or "").strip()
    if len(value) >= 8:
        secrets.add(value)


try:
    data = json.load(open(state_path, encoding="utf-8"))
    for cred in (data.get("creds") or {}).values():
        add(cred.get("access_token"))
        add(cred.get("refresh_token"))
except Exception:
    pass
for path in (stack_state, compose_env):
    try:
        for line in open(path, encoding="utf-8", errors="replace"):
            line = line.strip()
            if "=" in line:
                key, value = line.split("=", 1)
                if key in ("GA_PG_PASSWORD", "GA_S3_SECRET_KEY", "GA_SESSION_SECRET",
                           "GA_DEV_PASSWORD", "GA_S3_ACCESS_KEY", "POSTGRES_PASSWORD",
                           "RUSTFS_SECRET_KEY", "RUSTFS_ACCESS_KEY",
                           "YAJI_S3_SECRET_KEY", "YAJI_S3_ACCESS_KEY", "YAJI_DEV_PASSWORD",
                           "YAJI_SESSION_SECRET", "YAJI_DB_PASSWORD"):
                    add(value)
    except Exception:
        pass

patterns = {
    "authorization-bearer": re.compile(r"(?i)(authorization:\s*bearer\s+)(?!<redacted>)\S+"),
    "transfer-token": re.compile(r"(?i)(x-yaji-transfer-token\s*[:=]\s*[\"']?)(?!<redacted>)[^\s\"',}]+"),
    "oauth-token-field": re.compile(r"(?i)(\"(?:access_token|refresh_token|id_token|code_verifier)\"\s*:\s*\")(?!<redacted>)[^\"]+"),
    "cookie": re.compile(r"(?i)(cookie:\s*)(?!<redacted>)[^\r\n]+"),
    "private-key": re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----"),
    "jwt": re.compile(r"(?<![A-Za-z0-9_-])eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),
    "postgres-url-password": re.compile(r"(postgres://[^:/@\s]+:)(?!<redacted>)[^@\s]+(@)"),
}
skip_ext = (".png", ".jpg", ".jpeg", ".gif", ".zip", ".gz", ".tgz", ".bin")
redacted_files = 0
residual = 0
scanned = 0
for root, _dirs, files in os.walk(evid):
    for name in files:
        path = os.path.join(root, name)
        if name.endswith(skip_ext):
            continue
        try:
            text = open(path, encoding="utf-8", errors="replace").read()
        except OSError:
            continue
        scanned += 1
        original = text
        for value in secrets:
            text = text.replace(value, "<redacted>")
        for pat in patterns.values():
            def _repl(m, _pat=pat):
                return ((m.group(1) if _pat.groups else "") + "<redacted>")
            text = pat.sub(_repl, text)
        if text != original:
            with open(path, "w", encoding="utf-8") as fh:
                fh.write(text)
            redacted_files += 1
        for label, pat in patterns.items():
            found = pat.findall(text)
            if found:
                residual += len(found)
                print("RESIDUAL_PATTERN=%s file=%s count=%d" % (label, os.path.relpath(path, evid), len(found)))
print("scannedFiles=%d knownSecretValues=%d redactedFiles=%d residualHits=%d"
      % (scanned, len(secrets), redacted_files, residual))
print("RESULT=%s" % ("PASS" if residual == 0 else "FAIL"))
PY
}

# =============================================================================
# 结果汇总（result.txt / result.json / README.md）
# =============================================================================
write_results() {
  local ended; ended="$(ga_now)"
  python3 - "$EVID" "$RUN_ID" "$STARTED_AT" "$ended" "$ABORT_REASON" <<'PY'
import json
import os
import re
import sys

evid, run_id, started, ended, abort = sys.argv[1:6]
checks = []
path = os.path.join(evid, "checks.txt")
if os.path.exists(path):
    for line in open(path, encoding="utf-8", errors="replace"):
        line = line.rstrip("\n")
        m = re.match(r"^(PASS|FAIL)  (\S+)  (.*)$", line)
        if m:
            checks.append({"status": m.group(1), "id": m.group(2), "desc": m.group(3)})
passed = sum(1 for c in checks if c["status"] == "PASS")
failed = sum(1 for c in checks if c["status"] == "FAIL")
status = "BLOCKED" if abort else ("PASS" if failed == 0 and passed > 0 else "FAIL")
if failed > 0:
    status = "FAIL"

groups = [
    ("AR2-S1-", "S1 put_grant 槽位登记后/complete 前 SIGKILL，重启原键续办"),
    ("AR2-S1L-", "S1L 旧单包 PUT 写对象后业务提交中 SIGKILL，责任台账 + 原键重试"),
    ("AR2-S2A-", "S2A create_version 消费事务注错 → 同键续办"),
    ("AR2-S2B-", "S2B 消费事务中 DB 连接被终止 → 同键续办"),
    ("AR2-S2C-", "S2C 消费事务中 SIGKILL yajid → 重启同键续办"),
    ("AR2-S2D-", "S2D 消费请求响应丢失（结果未知）→ 同键重试收敛唯一版本"),
    ("AR2-S1C-", "S1C（AR2-FIX）无幂等键 complete 终态事务中 SIGKILL → 重启立即重试成功"),
    ("AR2-S3A-", "S3A complete 与撤销竞态：撤销先提交"),
    ("AR2-S3B-", "S3B complete 先提交不被撤销回退；消费被拒"),
    ("AR2-S3C-", "S3C 消费先提交的版本不被撤销回退"),
    ("AR2-S4-", "S4 缺片 → complete 4xx → 补齐 → 同键 complete 成功"),
    ("AR2-S5-", "S5 complete 与停用竞态；重新启用不复活旧凭据"),
    ("AR2-CRASH-", "SIGKILL/docker kill 证据"),
    ("AR2-RESTART-", "重启就绪/实例/head 匹配证据"),
    ("AR2-IMG-", "实际运行镜像 ID 与包清单绑定"),
    ("AR2-PKG-", "发行包 archive SHA / VERSION 绑定"),
    ("AR2-MIGRATION-", "迁移 head=19 绑定"),
    ("AR2-TLS-", "TLS 入口 healthz/实例绑定"),
    ("AR2-CAP-", "实际解包镜像容量 smoke（8 并发混合上传）"),
    ("AR2-CLEANUP", "隔离栈/包栈清理无残留"),
    ("SEC-LEAK", "证据凭据泄漏审计"),
]
group_rows = []
for prefix, desc in groups:
    items = [c for c in checks if c["id"].startswith(prefix)]
    if not items:
        continue
    p = sum(1 for c in items if c["status"] == "PASS")
    f = sum(1 for c in items if c["status"] == "FAIL")
    group_rows.append((prefix.rstrip("-"), desc, p, f))

branch = ""
head = ""
meta = os.path.join(evid, "metadata.txt")
if os.path.exists(meta):
    for line in open(meta, encoding="utf-8", errors="replace"):
        if line.startswith("branch="):
            branch = line.strip().split("=", 1)[1]
if os.path.exists(os.path.join(evid, "git-head.txt")):
    head = open(os.path.join(evid, "git-head.txt"), encoding="utf-8").read().strip()

result = {
    "runId": run_id,
    "status": status,
    "pass": passed,
    "fail": failed,
    "checks": len(checks),
    "abortReason": abort or None,
    "startedAt": started,
    "finishedAt": ended,
    "gitHead": head,
    "branch": branch,
    "evidenceDir": evid,
}
with open(os.path.join(evid, "result.json"), "w", encoding="utf-8") as fh:
    json.dump({"result": result, "groups": [
        {"group": g[0], "desc": g[1], "pass": g[2], "fail": g[3]} for g in group_rows],
        "checks": checks}, fh, ensure_ascii=False, indent=2)
    fh.write("\n")

cleanup = ""
cleanup_path = os.path.join(evid, "cleanup.txt")
if os.path.exists(cleanup_path):
    cleanup = open(cleanup_path, encoding="utf-8", errors="replace").read().strip().replace("\n", "；")

lines = []
lines.append("# AR-2 跨存储中断与原键续办：进程级证据")
if os.path.exists(os.path.join(evid, "package-mode.txt")):
    lines.append("")
    lines.append("> 本 run 使用 **实际解包发行镜像**（package-stack.sh）执行中断/续办与容量 smoke。")
lines.append("")
lines.append("- runId：`%s`" % run_id)
lines.append("- 结论：**%s**（PASS=%d FAIL=%d，共 %d 项断言）" % (status, passed, failed, len(checks)))
lines.append("- git HEAD：`%s`（分支 `%s`；运行期 HEAD + 工作树状态，详见 metadata.txt / git-status.txt；AR-1/AR-6 修复已在 HEAD 提交中）" % (head or "unknown", branch or "unknown"))
lines.append("- 时间：%s → %s" % (started, ended))
package_mode_path = os.path.join(evid, "package-mode.txt")
if os.path.exists(package_mode_path):
    pm = dict(l.split("=", 1) for l in open(package_mode_path, encoding="utf-8", errors="replace").read().splitlines() if "=" in l)
    md = {}
    for line in open(meta, encoding="utf-8", errors="replace") if os.path.exists(meta) else []:
        if "=" in line:
            k, v = line.strip().split("=", 1)
            md[k] = v
    lines.append("- 实际运行：**发行包解包镜像**（package-state 模式；无宿主 go build）")
    lines.append("  - package/archive：`%s` / `%s`" % (md.get("packageVersion", ""), md.get("packageArchiveSha256", "")))
    lines.append("  - package git：`%s`（dirty=%s）；当前脚本 HEAD：`%s`" % (md.get("packageGitCommit", ""), md.get("packageGitDirty", ""), head or "unknown"))
    lines.append("  - 实际 image：app `%s`；frontend `%s`；migration head=%s" % (md.get("appImageId", ""), md.get("frontendImageId", ""), md.get("migrationHead", "")))
    lines.append("  - TLS：`%s`；CA sha256=`%s`" % (pm.get("tlsOrigin", ""), pm.get("caSha256", "")))
    lines.append("- 隔离：独立发行包包栈（随机端口/卷/库/桶 + 自签 CA 的 TLS edge），不接触 yaji-ga/生产数据")
else:
    lines.append("- 隔离：独立 docker compose project（`yaji-p4-ar2int-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据")
lines.append("- 清理：%s" % (cleanup or "见 cleanup.txt"))
if abort:
    lines.append("- 中止原因：%s" % abort)
lines.append("")
lines.append("## 场景与断言")
lines.append("")
lines.append("| 场景 | 说明 | PASS | FAIL |")
lines.append("|---|---|---|---|")
for g in group_rows:
    lines.append("| %s | %s | %d | %d |" % g)
lines.append("")
lines.append("## 断言明细")
lines.append("")
for c in checks:
    lines.append("- [%s] `%s` %s" % (c["status"], c["id"], c["desc"]))
lines.append("")
lines.append("## 证据文件")
lines.append("")
lines.append("| 文件 | 内容 |")
lines.append("|---|---|")
lines.append("| `commands.log` / `command.txt` / `commands.txt` | 实际执行命令与退出码 |")
lines.append("| `run.log` | 全量运行日志（脱敏） |")
lines.append("| `metadata.txt` / `git-head.txt` / `git-status.txt` | 绑定 git SHA、工作树状态、环境版本 |")
lines.append("| `scenario-*/db.txt` | 每个场景的 SQL 与 PG 行事实（uploads/upload_slots/upload_orphan_objects/work_versions/idempotency_keys/audit） |")
lines.append("| `scenario-*/objects.txt` | RustFS 对象清单/SHA 证据 |")
lines.append("| `scenario-*/steps.log` | MCP/HTTP 响应摘要（无凭据） |")
lines.append("| `scenario-*/crash.txt` | SIGKILL 的 pid/signal/waitStatus/healthz 与重启记录 |")
lines.append("| `scenario-*/claim-release.txt` | yajid 启动清退遗留完成代次的日志（S1C） |")
lines.append("| `scenario-*/retry-latency.txt` | S1C 旧/新完成代次与重启后立即重试耗时 |")
lines.append("| `backend-diff-stat.txt` | 运行期未提交 backend 修复的 diff stat（绑定工作树） |")
lines.append("| `sanitization.txt` | 凭据模式扫描与脱敏结果 |")
lines.append("| `cleanup.txt` | 隔离 project 清理与残留核对 |")
lines.append("| `logs/yajid.log` | 隔离 yajid 运行日志（结束时归档） |")
lines.append("| `artifacts/harness.py` | 本次运行使用的 RPC 夹具副本（仅标准库；凭据不落证据） |")
lines.append("")
lines.append("## 判定口径")
lines.append("")
lines.append("- 仅 PASS 计通过；FAIL 逐条列出；BLOCKED/未执行项不写成 PASS。")
lines.append("- 「原键」指相同 `uploadId` + 相同幂等键（MCP `_meta.idempotency_key`）；旧单包 PUT 指相同会话 URL + 同一实例 API Bearer + 相同字节。")
lines.append("- 进程级证据使用真实 HTTP + 真实 PostgreSQL/RustFS（非 httptest、非 fake origin），通过 SIGKILL、DB 事务注错、pg_terminate_backend、客户端断连注入中断。")
with open(os.path.join(evid, "result.txt"), "w", encoding="utf-8") as fh:
    fh.write("\n".join(lines) + "\n")
with open(os.path.join(evid, "README.md"), "w", encoding="utf-8") as fh:
    fh.write("\n".join(lines) + "\n")
print("STATUS=%s PASS=%d FAIL=%d CHECKS=%d" % (status, passed, failed, len(checks)))
PY
}

# =============================================================================
# 收尾与主流程
# =============================================================================
finish_evidence() {
  local rc="${1:-0}"
  drop_all_triggers "$EVID/artifacts" || true
  refresh_app_log || true
  local sanitize_stack="$GA_STACK_STATE" sanitize_env="$GA_COMPOSE_ENV"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    # down 会删除包栈运行目录（含 state/compose env）：先复制仅用于脱敏的副本。
    if cp -f "$PACKAGE_STATE" "$RUN_DIR/package-state.env" 2>/dev/null; then sanitize_stack="$RUN_DIR/package-state.env"; fi
    if cp -f "$GA_COMPOSE_ENV" "$RUN_DIR/compose-env.env" 2>/dev/null; then sanitize_env="$RUN_DIR/compose-env.env"; fi
    chmod 600 "$RUN_DIR/package-state.env" "$RUN_DIR/compose-env.env" 2>/dev/null || true
  fi
  stop_everything
  sanitize_evidence "$sanitize_stack" "$sanitize_env" >"$EVID/sanitization.txt" 2>&1 || true
  if grep -q '^RESULT=PASS' "$EVID/sanitization.txt" 2>/dev/null; then
    ga_check_pass "AR2-SECRET-SCAN" "证据目录通用凭据模式扫描无残留"
  else
    ga_check_fail "AR2-SECRET-SCAN" "证据目录仍存在凭据模式命中" "见 sanitization.txt"
  fi
  # ga-lib 的已知 secret 脱敏 + 泄漏审计（state.env 在 stop_everything 后仍保留）
  cp "$RUN_DIR/harness.py" "$EVID/artifacts/harness.py" 2>/dev/null || true
  shasum -a 256 "$RUN_DIR/harness.py" 2>/dev/null | awk '{print "harnessSha256="$1}' >>"$EVID/metadata.txt"
  ga_redact_gate_dir 2>/dev/null || true
  ga_secret_leak_audit 2>/dev/null || true
  write_results
  if [[ "$KEEP" != "1" ]]; then
    rm -rf "$RUNTIME_ROOT"
  else
    note "KEEP=1：保留运行目录 ${RUNTIME_ROOT}（含 state.env 与临时 state.json，均 chmod 600）"
  fi
  FINALIZED=1
}

on_exit() {
  local rc=$?
  trap - EXIT
  if [[ "$FINALIZED" == "1" ]]; then
    exit "$rc"
  fi
  printf 'on_exit rc=%s abort=%s\n' "$rc" "${ABORT_REASON:-none}" >>"$EVID/run.log"
  if [[ -n "$GA_STACK_STATE" && -f "$GA_STACK_STATE" ]]; then
    finish_evidence "$rc" || true
  else
    sanitize_evidence >"$EVID/sanitization.txt" 2>&1 || true
    write_results || true
  fi
  exit "$rc"
}

should_run() {
  [[ -z "$ONLY" ]] && return 0
  [[ ",$ONLY," == *",$1,"* ]]
}

main() {
  trap on_exit EXIT INT TERM
  mkdir -p "$EVID/artifacts"
  write_meta
  write_harness
  printf 'ar2 runId=%s started=%s head=%s\n' "$RUN_ID" "$STARTED_AT" "$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null)" >>"$EVID/commands.log"
  if [[ "$PACKAGE_MODE" == "1" ]]; then
    start_package_stack
  else
    start_isolated_stack
  fi
  hrun "bootstrap" "$EVID/artifacts" bootstrap --work-title "" >/dev/null ||
    die "OAuth/MCP 引导失败（栈不可用）" "bootstrap failed"

  # 容量 smoke 放在最前：S3 revoke / S5 disable 会撤销/停用本账号凭据，必须在之前完成。
  should_run cap && scenario_capacity_smoke

  should_run s1 && scenario_s1
  should_run s1l && scenario_s1_legacy
  should_run s2a && scenario_s2a
  should_run s2b && scenario_s2b
  should_run s2c && scenario_s2c
  should_run s2d && scenario_s2d
  should_run s1c && scenario_s1c_no_idem_complete_kill
  should_run s4 && scenario_s4_missing_part
  should_run s3 && scenario_s3_revoke
  should_run s5 && scenario_s5_disable

  finish_evidence 0
  local fails; fails="$(count_fail)"
  local passes; passes="$(count_pass)"
  say "== AR-2 证据完成：PASS=$passes FAIL=$fails 证据=$EVID =="
  trap - EXIT
  if [[ "$fails" != "0" ]]; then exit 1; fi
  exit 0
}

# =============================================================================
# Python 夹具（写入 /tmp 运行目录；只通过公开 HTTP 操作，凭据不落证据）
# =============================================================================
write_harness() {
  cat >"$RUN_DIR/harness.py" <<'HARNESS_EOF'
#!/usr/bin/env python3
"""AR-2 跨存储中断证据的进程级 RPC 夹具（仅标准库）。

只通过隔离实例的公开 HTTP 接口操作：OAuth 正常同意（PKCE）→ MCP 控制面
→ 新字节入口 PUT。所有 access/refresh token、PUT 授权 token 只写入
$RUNTIME/state.json（chmod 600），stdout/证据只输出脱敏摘要。
"""

import argparse
import base64
import hashlib
import http.cookiejar
import io
import json
import os
import re
import secrets
import socket
import ssl
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

REDIRECT = "http://127.0.0.1:53682/callback"
SCOPES = "yaji:read yaji:publish"
STATE_NAME = "state.json"
# package-state 模式：--ca 指定自签 CA 时显式校验 TLS（不关闭证书验证）。
SSL_CTX = None


# ---------------------------------------------------------------------------
# HTTP / OAuth
# ---------------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: D401
        return None


class Client:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        handlers = [urllib.request.HTTPCookieProcessor(self.jar), NoRedirect()]
        if SSL_CTX is not None:
            handlers.append(urllib.request.HTTPSHandler(context=SSL_CTX))
        self.opener = urllib.request.build_opener(*handlers)

    def request(self, method, url, body=None, headers=None, timeout=120):
        req = urllib.request.Request(url, data=body, method=method)
        for key, value in (headers or {}).items():
            req.add_header(key, value)
        try:
            resp = self.opener.open(req, timeout=timeout)
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as exc:
            return exc.code, dict(exc.headers or {}), exc.read()
        except Exception as exc:  # noqa: BLE001
            raise RuntimeError("http_request_failed: %s" % type(exc).__name__) from exc


def b64url(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def load_state(runtime):
    path = os.path.join(runtime, STATE_NAME)
    if not os.path.exists(path):
        return {"base": None, "creds": {}, "works": {}, "uploads": {}}
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def save_state(runtime, state):
    path = os.path.join(runtime, STATE_NAME)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(state, fh, ensure_ascii=False, indent=2)
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)


def login(base, username, password):
    client = Client()
    status, _headers, body = client.request(
        "POST",
        base + "/api/auth/login",
        json.dumps({"username": username, "password": password}).encode(),
        {"Content-Type": "application/json"},
    )
    if status != 200:
        raise SystemExit("dev 账号登录失败：HTTP %s" % status)
    return client


def oauth_consent(client, base, resource):
    """正常 OAuth 同意：DCR + PKCE + 授权页批准 + token 交换。"""
    status, _headers, body = client.request(
        "POST",
        base + "/oauth/register",
        json.dumps(
            {
                "client_name": "ar2-interruption-probe",
                "redirect_uris": [REDIRECT],
                "grant_types": ["authorization_code", "refresh_token"],
                "response_types": ["code"],
                "token_endpoint_auth_method": "none",
                "scope": SCOPES,
            }
        ).encode(),
        {"Content-Type": "application/json"},
    )
    if status not in (200, 201):
        raise SystemExit("OAuth 客户端注册失败：HTTP %s" % status)
    client_id = json.loads(body)["client_id"]
    verifier = b64url(secrets.token_bytes(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    query = {
        "response_type": "code",
        "client_id": client_id,
        "redirect_uri": REDIRECT,
        "state": secrets.token_urlsafe(16),
        "code_challenge": challenge,
        "code_challenge_method": "S256",
        "scope": SCOPES,
    }
    if resource:
        query["resource"] = base + "/mcp"
    status, _headers, page = client.request(
        "GET", base + "/oauth/authorize?" + urllib.parse.urlencode(query)
    )
    if status != 200:
        raise SystemExit("OAuth 授权页失败：HTTP %s" % status)
    match = re.search(rb'name="state_token" value="([^"]*)"', page)
    if not match:
        raise SystemExit("OAuth 授权页缺少 state_token")
    status, headers, _body = client.request(
        "POST",
        base + "/oauth/authorize",
        urllib.parse.urlencode(
            {"state_token": match.group(1).decode(), "decision": "approve"}
        ).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    location = headers.get("Location", "") if isinstance(headers, dict) else ""
    code = urllib.parse.parse_qs(urllib.parse.urlparse(location).query).get("code", [""])[0]
    if not code:
        raise SystemExit("OAuth 批准未返回授权码（HTTP %s）" % status)
    form = {
        "grant_type": "authorization_code",
        "code": code,
        "redirect_uri": REDIRECT,
        "client_id": client_id,
        "code_verifier": verifier,
    }
    if resource:
        form["resource"] = base + "/mcp"
    status, _headers, body = client.request(
        "POST",
        base + "/oauth/token",
        urllib.parse.urlencode(form).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    if status != 200:
        raise SystemExit("OAuth token 交换失败：HTTP %s" % status)
    token = json.loads(body)
    return {
        "access_token": token.get("access_token", ""),
        "refresh_token": token.get("refresh_token", ""),
        "client_id": client_id,
        "redirect_uri": REDIRECT,
        "resource": (base + "/mcp") if resource else base,
        "scope": token.get("scope", ""),
    }


# ---------------------------------------------------------------------------
# 脱敏摘要
# ---------------------------------------------------------------------------
def find_value(obj, prefix):
    """递归查找指定前缀的第一个字符串（works/versions/uploads ID）。"""
    if isinstance(obj, dict):
        for value in obj.values():
            found = find_value(value, prefix)
            if found:
                return found
    elif isinstance(obj, list):
        for value in obj:
            found = find_value(value, prefix)
            if found:
                return found
    elif isinstance(obj, str) and obj.startswith(prefix) and len(obj) <= 64:
        return obj
    return ""


def summarize_mcp(status, data):
    """把 MCP 响应压成无秘密、可写入证据的摘要。"""
    if isinstance(data, dict) and "result" not in data and isinstance(data.get("error"), dict):
        env = data["error"]
        code = env.get("code", "")
        inner = env.get("data") if isinstance(env.get("data"), dict) else {}
        return (
            {
                "transportStatus": status,
                "isError": True,
                "code": str(inner.get("code") or code or ""),
                "objectStatus": "",
                "idempotentReplayed": False,
                "operationId": inner.get("operationId", "") or "",
                "httpLevel": True,
            },
            {},
            str(inner.get("code") or code or ""),
        )
    result = (data or {}).get("result") or {}
    is_error = bool(result.get("isError"))
    structured = result.get("structuredContent") or {}
    error_code = ""
    details = {}
    obj = {}
    if is_error:
        error_code = structured.get("code", "") or ""
        details = structured.get("details") if isinstance(structured.get("details"), dict) else {}
    else:
        obj = structured.get("object") if isinstance(structured.get("object"), dict) else structured
        if not isinstance(obj, dict):
            obj = {}
    summary = {
        "transportStatus": status,
        "isError": is_error,
        "code": error_code,
        "objectStatus": obj.get("status", ""),
        "idempotentReplayed": bool(structured.get("idempotentReplayed")),
        "operationId": structured.get("operationId", "") or obj.get("operationId", ""),
    }
    if details:
        for key in ("missingParts", "receivedParts", "expectedSha256", "expectedSize", "partNo"):
            if key in details:
                summary[key] = details[key]
        summary["detailsKeys"] = sorted(details.keys())
    return summary, (obj if not is_error else {}), error_code


def json_out(obj):
    print(json.dumps(obj, ensure_ascii=False, sort_keys=True))
    return 0


# ---------------------------------------------------------------------------
# 业务操作
# ---------------------------------------------------------------------------
def mcp_call(base, cred, tool, args, idem_key=""):
    payload = {"jsonrpc": "2.0", "id": 1, "method": "tools/call"}
    params = {"name": tool, "arguments": args}
    if idem_key:
        params["_meta"] = {"idempotency_key": idem_key}
    payload["params"] = params
    client = Client()
    status, _headers, body = client.request(
        "POST",
        base + "/mcp",
        json.dumps(payload).encode(),
        {
            "Authorization": "Bearer " + cred["access_token"],
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        },
    )
    try:
        data = json.loads(body)
    except Exception:  # noqa: BLE001
        data = {"_unparsedStatus": status}
    return summarize_mcp(status, data)


def load_cred(state, name):
    cred = (state.get("creds") or {}).get(name)
    if not cred or not cred.get("access_token"):
        raise SystemExit("凭据不存在：%s" % name)
    return cred


def make_html(name, tag):
    title = "AR2 %s %s" % (tag, name)
    return (
        '<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head>'
        "<body><h1>%s</h1></body></html>" % (title, title)
    ).encode()


def make_multipart(name, tag, part_size, total_extra=123):
    head = (
        '<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head><body>'
        % ("AR2 %s %s" % (tag, name))
    ).encode()
    tail = b"</body></html>"
    total = part_size + total_extra
    filler = b"x" * (total - len(head) - len(tail))
    return head + filler + tail


def make_zip_package(name, tag, target_size):
    """合法 ZIP 包（index.html + assets，每文件 <10MiB，总约 target_size）。"""
    files = {"index.html": "<!doctype html><html><body><h1>AR2 %s %s</h1></body></html>" % (tag, name)}
    per = min(5 << 20, max(1 << 20, (target_size - 4096) // 3))
    total = sum(len(v.encode()) for v in files.values())
    i = 0
    while total < target_size - (1 << 20):
        i += 1
        body = ("asset-%02d " % i) + ("y" * max(0, per - 32))
        files["assets/file-%02d.txt" % i] = body
        total += len(body.encode())
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_STORED) as z:
        for fname, content in files.items():
            z.writestr(fname, content)
    return buf.getvalue()


def sha_prefixed(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def data_path(runtime, name):
    return os.path.join(runtime, "data", name + ".bin")


def cmd_bootstrap(args, state):
    base = args.base
    state["base"] = base
    client = login(base, args.user, args.dev_password)
    for name, resource in (("mcp", True), ("api", False)):
        if name not in state["creds"]:
            state["creds"][name] = oauth_consent(client, base, resource)
    out = {
        "ok": True,
        "workIds": {key: value.get("id") for key, value in (state.get("works") or {}).items()},
        "credResources": {
            name: ("mcp" if cred.get("resource", "").endswith("/mcp") else "api")
            for name, cred in state["creds"].items()
        },
        "mcpScope": state["creds"]["mcp"].get("scope", ""),
        "apiScope": state["creds"]["api"].get("scope", ""),
    }
    if args.work_title:
        key = args.work_key or "main"
        if key not in state["works"]:
            summary, obj, _code = mcp_call(
                base,
                state["creds"]["mcp"],
                "yaji_create_work",
                {"title": args.work_title},
                "ar2-work-%s-%s" % (args.run_id, key),
            )
            work_id = find_value(obj, "wk_") or obj.get("id", "")
            if summary["isError"] or not work_id:
                raise SystemExit("创建作品失败：%s" % json.dumps(summary))
            state["works"][key] = {"id": work_id, "title": args.work_title}
        out["workIds"] = {key: value.get("id") for key, value in state["works"].items()}
    save_state(args.runtime, state)
    return json_out(out)


def cmd_create_work(args, state):
    if args.key in (state.get("works") or {}):
        return json_out({"ok": True, "workId": state["works"][args.key]["id"], "reused": True})
    summary, obj, _code = mcp_call(
        args.base,
        load_cred(state, getattr(args, "cred", "mcp")),
        "yaji_create_work",
        {"title": args.title},
        "ar2-work-%s-%s" % (args.run_id, args.key),
    )
    work_id = find_value(obj, "wk_") or obj.get("id", "")
    if summary["isError"] or not work_id:
        raise SystemExit("创建作品失败：%s" % json.dumps(summary))
    state.setdefault("works", {})[args.key] = {"id": work_id, "title": args.title}
    save_state(args.runtime, state)
    return json_out({"ok": True, "workId": work_id, "reused": False})


def cmd_new_cred(args, state):
    client = login(args.base, args.user, args.dev_password)
    cred = oauth_consent(client, args.base, args.resource == "mcp")
    state["creds"][args.name] = cred
    save_state(args.runtime, state)
    return json_out(
        {
            "ok": True,
            "name": args.name,
            "resource": args.resource,
            "scope": cred.get("scope", ""),
        }
    )


def cmd_create_upload(args, state):
    upload = (state.get("uploads") or {}).get(args.name) or {"name": args.name}
    work = (state.get("works") or {}).get(args.work_key or "main")
    if not work:
        raise SystemExit("缺少作品")
    cred = load_cred(state, args.cred)
    os.makedirs(os.path.join(args.runtime, "data"), exist_ok=True)
    if args.mode == "multipart":
        part_size = args.part_size or (5 << 20)
        data = make_multipart(args.name, args.tag, part_size)
        layout = {"partSize": part_size, "partCount": 2}
    else:
        data = make_html(args.name, args.tag)
        layout = {"partSize": None, "partCount": 1}
    path = data_path(args.runtime, args.name)
    with open(path, "wb") as fh:
        fh.write(data)
    sha = sha_prefixed(data)
    call_args = {
        "filename": "index.html",
        "size": len(data),
        "sha256": sha,
        "mode": args.mode,
    }
    if args.mode == "multipart":
        call_args["partSize"] = layout["partSize"]
    if args.transfer_mode == "put_grant":
        call_args["transferMode"] = "put_grant"
    summary, obj, _code = mcp_call(
        args.base, cred, "yaji_create_upload", call_args, args.idem_key or ("ar2-create-%s" % args.name)
    )
    upload.update(
        {
            "name": args.name,
            "workKey": args.work_key or "main",
            "workId": work["id"],
            "cred": args.cred,
            "mode": args.mode,
            "transferMode": args.transfer_mode,
            "filename": "index.html",
            "size": len(data),
            "sha256": sha,
            "dataFile": path,
            "layout": layout,
            "create": summary,
            "id": obj.get("uploadId", "") or find_value(obj, "up_"),
        }
    )
    if not upload["id"]:
        raise SystemExit("创建上传会话失败：%s" % json.dumps(summary))
    if args.transfer_mode == "legacy":
        upload["legacyUrl"] = obj.get("url", "")
        upload["legacyPartsUrl"] = obj.get("partsUrlTemplate", "") or obj.get("parts_url_template", "")
        upload["legacyTransportAuth"] = obj.get("transportAuth", "")
    state.setdefault("uploads", {})[args.name] = upload
    save_state(args.runtime, state)
    return json_out(
        {
            "ok": True,
            "uploadId": upload["id"],
            "mode": upload["mode"],
            "transferMode": upload["transferMode"],
            "size": upload["size"],
            "sha256": upload["sha256"],
            "partSize": layout["partSize"],
            "partCount": layout["partCount"],
            "create": summary,
        }
    )


def http_put(url, data, headers, timeout=120):
    client = Client()
    return client.request("PUT", url, data, headers, timeout)


def upload_cred(state, upload):
    return load_cred(state, upload.get("cred") or "mcp")


def ingress_put(upload, part_no, args, state):
    """签发一次性 PUT 授权并写入字节（整包 part_no=0）。"""
    data = open(upload["dataFile"], "rb").read()
    if upload["mode"] == "multipart":
        part_size = int(upload["layout"]["partSize"])
        chunk = data[(part_no - 1) * part_size: part_no * part_size]
        part_sha = sha_prefixed(chunk)
    else:
        chunk = data
        part_sha = upload["sha256"]
    issue_args = {"uploadId": upload["id"], "sha256": part_sha}
    if upload["mode"] == "multipart":
        issue_args["partNo"] = part_no
    summary, obj, _code = mcp_call(
        args.base, upload_cred(state, upload), "yaji_issue_upload_grant", issue_args, ""
    )
    if summary["isError"]:
        raise SystemExit("签发 PUT 授权失败：%s" % json.dumps(summary))
    headers = {key: value for key, value in (obj.get("headers") or {}).items()}
    if not headers.get("X-Yaji-Transfer-Token"):
        raise SystemExit("PUT 授权响应缺少 X-Yaji-Transfer-Token")
    if upload["mode"] == "multipart":
        headers["X-Part-Sha256"] = part_sha.split(":", 1)[1]
    headers.setdefault("Content-Type", "application/octet-stream")
    status, _hdrs, body = http_put(obj.get("url", ""), chunk, headers)
    try:
        parsed = json.loads(body)
    except Exception:  # noqa: BLE001
        parsed = {}
    return {
        "ok": status == 200,
        "httpStatus": status,
        "partNo": part_no,
        "size": len(chunk),
        "sha256": part_sha,
        "reused": bool(parsed.get("reused")),
        "status": parsed.get("status", ""),
        "code": (parsed.get("error") or {}).get("code", "") if isinstance(parsed.get("error"), dict) else parsed.get("code", ""),
    }


def cmd_put(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    if upload["transferMode"] == "legacy":
        data = open(upload["dataFile"], "rb").read()
        cred = load_cred(state, args.cred)
        url = upload.get("legacyUrl", "")
        if not url:
            raise SystemExit("旧模式缺少上传 URL")
        if upload["mode"] == "multipart":
            if not args.part:
                raise SystemExit("旧分片模式需要 --part")
            part_size = int(upload["layout"]["partSize"])
            chunk = data[(args.part - 1) * part_size: args.part * part_size]
            parts_url = upload.get("legacyPartsUrl", "")
            url = parts_url.replace("{partNo}", str(args.part))
            headers = {
                "Authorization": "Bearer " + cred["access_token"],
                "Content-Type": "application/octet-stream",
                "X-Part-Sha256": hashlib.sha256(chunk).hexdigest(),
            }
        else:
            chunk = data
            headers = {
                "Authorization": "Bearer " + cred["access_token"],
                "Content-Type": "application/octet-stream",
            }
        status, _hdrs, body = http_put(url, chunk, headers)
        try:
            parsed = json.loads(body)
        except Exception:  # noqa: BLE001
            parsed = {}
        return json_out(
            {
                "ok": status in (200, 201),
                "httpStatus": status,
                "size": len(chunk),
                "sha256": upload["sha256"],
                "status": parsed.get("status", ""),
                "mode": parsed.get("mode", ""),
            }
        )
    parts = args.parts or ([args.part] if args.part else [0])
    results = []
    for part_no in parts:
        results.append(ingress_put(upload, part_no, args, state))
    upload["lastPut"] = results
    state["uploads"][args.name] = upload
    save_state(args.runtime, state)
    return json_out({"ok": all(item["ok"] for item in results), "parts": results})


def cmd_status(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    if args.cred_override:
        cred = load_cred(state, args.cred_override)
    else:
        cred = upload_cred(state, upload)
    summary, obj, code = mcp_call(args.base, cred, "yaji_get_upload_status", {"uploadId": upload["id"]}, "")
    out = {
        "ok": not summary["isError"],
        "httpStatus": summary["transportStatus"],
        "isError": summary["isError"],
        "code": code or summary["code"],
        "status": obj.get("status", ""),
        "mode": obj.get("mode", ""),
        "transferMode": obj.get("transferMode", ""),
        "receivedParts": obj.get("receivedParts", []),
        "missingParts": obj.get("missingParts", []),
        "size": obj.get("size", 0),
        "sha256": obj.get("sha256", ""),
    }
    consumption = obj.get("consumption") if isinstance(obj.get("consumption"), dict) else {}
    if consumption:
        out["consumption"] = {
            "status": consumption.get("status", ""),
            "versionId": consumption.get("versionId", ""),
            "operationId": consumption.get("operationId", ""),
        }
    return json_out(out)


def cmd_complete(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    cred = load_cred(state, args.cred or upload.get("cred") or "mcp")
    summary, obj, code = mcp_call(
        args.base,
        cred,
        "yaji_complete_upload",
        {"uploadId": upload["id"], "sha256": upload["sha256"], "size": upload["size"]},
        args.idem_key,
    )
    out = {
        "ok": not summary["isError"],
        "isError": summary["isError"],
        "code": code or summary["code"],
        "transportStatus": summary["transportStatus"],
        "status": obj.get("status", ""),
        "uploadId": obj.get("uploadId", ""),
        "sha256": obj.get("sha256", ""),
        "size": obj.get("size", 0),
        "idempotentReplayed": summary["idempotentReplayed"],
        "operationId": summary["operationId"],
        "missingParts": summary.get("missingParts", []),
    }
    upload["lastComplete"] = out
    state["uploads"][args.name] = upload
    save_state(args.runtime, state)
    return json_out(out)


def cmd_create_version(args, state, abort=False):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    cred = load_cred(state, args.cred or upload.get("cred") or "mcp")
    args_obj = {"workId": upload["workId"], "semver": args.semver, "uploadId": upload["id"]}
    if not abort:
        summary, obj, code = mcp_call(
            args.base, cred, "yaji_create_version", args_obj, args.idem_key
        )
        version = obj.get("version") if isinstance(obj.get("version"), dict) else {}
        version_id = version.get("id", "") or find_value(obj, "ver_")
        out = {
            "ok": not summary["isError"],
            "isError": summary["isError"],
            "code": code or summary["code"],
            "transportStatus": summary["transportStatus"],
            "versionId": version_id,
            "versionStatus": version.get("status", ""),
            "idempotentReplayed": summary["idempotentReplayed"],
            "operationId": summary["operationId"] or obj.get("operationId", ""),
        }
        if not summary["isError"]:
            upload.setdefault("versions", []).append(
                {"semver": args.semver, "versionId": version_id, "operationId": out["operationId"]}
            )
            state["uploads"][args.name] = upload
            save_state(args.runtime, state)
        return json_out(out)
    # 提交结果未知：完整发送请求后立即断开 TCP（不读取响应）。
    payload = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "yaji_create_version",
            "arguments": args_obj,
            "_meta": {"idempotency_key": args.idem_key},
        },
    }
    body = json.dumps(payload).encode()
    parsed = urllib.parse.urlparse(args.base)
    host, port = parsed.hostname, parsed.port or (443 if parsed.scheme == "https" else 80)
    request = (
        "POST /mcp HTTP/1.1\r\nHost: %s:%s\r\nAuthorization: Bearer %s\r\n"
        "Content-Type: application/json\r\nAccept: application/json, text/event-stream\r\n"
        "Content-Length: %d\r\nConnection: close\r\n\r\n"
        % (host, port, cred["access_token"], len(body))
    ).encode() + body
    sock = socket.create_connection((host, port), timeout=10)
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, b"\x01\x00\x00\x00\x00\x00\x00\x00")
    sock.sendall(request)
    time.sleep(0.35)
    sock.close()
    return json_out({"ok": True, "aborted": True, "requestSent": True, "responseRead": False})


def cmd_revoke(args, state):
    cred = load_cred(state, args.cred)
    client = Client()
    status, _headers, body = client.request(
        "POST",
        args.base + "/oauth/revoke",
        urllib.parse.urlencode(
            {"token": cred["access_token"], "client_id": cred["client_id"]}
        ).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    cred["revoked"] = True
    state["creds"][args.cred] = cred
    save_state(args.runtime, state)
    return json_out({"ok": status == 200, "httpStatus": status, "cred": args.cred})


def cmd_info(args, state):
    out = {"base": state.get("base"), "works": {}, "uploads": {}}
    for key, work in (state.get("works") or {}).items():
        out["works"][key] = {"id": work.get("id"), "title": work.get("title")}
    for key, upload in (state.get("uploads") or {}).items():
        out["uploads"][key] = {
            "uploadId": upload.get("id"),
            "workId": upload.get("workId"),
            "mode": upload.get("mode"),
            "transferMode": upload.get("transferMode"),
            "size": upload.get("size"),
            "sha256": upload.get("sha256"),
            "partSize": (upload.get("layout") or {}).get("partSize"),
            "versions": upload.get("versions", []),
        }
    return json_out(out)


def cmd_issue_only(args, state):
    """只签发 PUT 授权，不写字节（证据里只记录非秘密字段）。"""
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    issue_args = {"uploadId": upload["id"], "sha256": upload["sha256"]}
    if upload["mode"] == "multipart":
        issue_args["partNo"] = args.part or 1
    summary, obj, code = mcp_call(
        args.base, load_cred(state, "mcp"), "yaji_issue_upload_grant", issue_args, ""
    )
    headers = obj.get("headers") or {}
    return json_out(
        {
            "ok": not summary["isError"],
            "isError": summary["isError"],
            "code": code or summary["code"],
            "expiresAt": obj.get("expiresAt", ""),
            "hasUrl": bool(obj.get("url")),
            "hasTransferToken": bool(headers.get("X-Yaji-Transfer-Token")),
        }
    )


def cmd_capacity(args, state):
    """实际镜像容量 smoke：并发混合上传生命周期（单包 + 4 片，走真实 TLS 入口）。

    仅用当前 login/MCP cred；每个线程独立 Client；返回 p95/错误率/5xx 计数。
    """
    base = args.base
    cred = load_cred(state, "mcp")
    conc = int(args.concurrency or 8)
    part_size = int(args.part_size or (5 << 20))
    if conc < 1 or conc > 32:
        raise SystemExit("concurrency 必须在 1..32")
    # 每次容量 smoke 使用唯一标签，避免重复运行的幂等键/作品冲突（同 run-id 可复跑）。
    run_tag = hashlib.sha256((args.run_id + secrets.token_hex(8)).encode()).hexdigest()[:16]
    summary, obj, _code = mcp_call(
        base, cred, "yaji_create_work",
        {"title": "AR2 capacity smoke %s" % run_tag},
        "ar2-cap-work-%s" % run_tag,
    )
    work_id = find_value(obj, "wk_") or obj.get("id", "")
    if summary["isError"] or not work_id:
        raise SystemExit("容量 smoke 创建作品失败：%s" % json.dumps(summary))

    results = []
    lock = threading.Lock()
    barrier = threading.Barrier(conc)

    def one(idx):
        mode = "single" if idx % 2 == 0 else "multipart"
        http5xx = 0
        failures = []
        ok = True
        t0 = time.perf_counter()
        try:
            if mode == "single":
                data = make_html("cap%d" % idx, run_tag)
                chunks = [data]
                layout_part = None
            else:
                # 4 片合法 ZIP 包（index.html + assets；总长约 3*partSize → partCount=4）。
                data = make_zip_package("cap%d" % idx, run_tag, part_size * 3 + 123)
                chunks = [data[i:i + part_size] for i in range(0, len(data), part_size)]
                layout_part = part_size
            size = len(data)
            sha = sha_prefixed(data)
            create_args = {"filename": "index.html", "size": size, "sha256": sha,
                           "mode": mode, "transferMode": "put_grant"}
            if layout_part:
                create_args["partSize"] = layout_part
            sm, ob, _c = mcp_call(base, cred, "yaji_create_upload", create_args,
                                  "ar2-cap-%s-%d-create" % (run_tag, idx))
            http5xx += 1 if int(sm.get("transportStatus") or 0) >= 500 else 0
            up_id = ob.get("uploadId", "") or find_value(ob, "up_")
            if sm["isError"] or not up_id:
                failures.append("create:%s" % (sm.get("code") or "no-upload"))
                ok = False
            if ok:
                for pno, chunk in enumerate(chunks, start=1):
                    part_sha = sha_prefixed(chunk)
                    iargs = {"uploadId": up_id, "sha256": part_sha}
                    if mode == "multipart":
                        iargs["partNo"] = pno
                    sm2, ob2, _c = mcp_call(base, cred, "yaji_issue_upload_grant", iargs, "")
                    http5xx += 1 if int(sm2.get("transportStatus") or 0) >= 500 else 0
                    if sm2["isError"]:
                        failures.append("grant:%s" % sm2.get("code")); ok = False; break
                    headers = {k: v for k, v in (ob2.get("headers") or {}).items()}
                    if not headers.get("X-Yaji-Transfer-Token"):
                        failures.append("grant:no-token"); ok = False; break
                    if mode == "multipart":
                        headers["X-Part-Sha256"] = part_sha.split(":", 1)[1]
                    headers.setdefault("Content-Type", "application/octet-stream")
                    try:
                        st, _h, _b = http_put(ob2.get("url", ""), chunk, headers)
                    except RuntimeError:
                        st = 0
                    if st >= 500:
                        http5xx += 1
                    if st != 200:
                        failures.append("put:%s" % st); ok = False; break
            if ok:
                sm3, ob3, _c = mcp_call(base, cred, "yaji_complete_upload",
                                        {"uploadId": up_id, "sha256": sha, "size": size},
                                        "ar2-cap-%s-%d-complete" % (run_tag, idx))
                http5xx += 1 if int(sm3.get("transportStatus") or 0) >= 500 else 0
                if sm3["isError"]:
                    failures.append("complete:%s" % sm3.get("code")); ok = False
            if ok:
                sm4, ob4, _c = mcp_call(base, cred, "yaji_create_version",
                                        {"workId": work_id, "semver": "v0.9.%d" % idx,
                                         "uploadId": up_id},
                                        "ar2-cap-%s-%d-version" % (run_tag, idx))
                http5xx += 1 if int(sm4.get("transportStatus") or 0) >= 500 else 0
                if sm4["isError"]:
                    failures.append("version:%s" % sm4.get("code")); ok = False
        except Exception as exc:  # noqa: BLE001
            ok = False
            failures.append("exception:%s" % type(exc).__name__)
        elapsed_ms = round((time.perf_counter() - t0) * 1000, 2)
        with lock:
            results.append({"index": idx, "mode": mode, "ok": ok, "ms": elapsed_ms,
                            "http5xx": http5xx, "failures": failures[:3]})

    threads = []
    for i in range(conc):
        th = threading.Thread(target=one, args=(i,))
        threads.append(th)
    for th in threads:
        th.start()
    # 等待所有线程（barrier 内并发开始吞吐阶段）
    for th in threads:
        th.join()
    ms = sorted(r["ms"] for r in results)

    def pct(p):
        if not ms:
            return 0.0
        idx = min(len(ms) - 1, int(round((p / 100.0) * (len(ms) - 1))))
        return ms[idx]

    ok_rows = [r for r in results if r["ok"]]
    out = {
        "ok": len(ok_rows) == conc,
        "concurrency": conc,
        "workId": work_id,
        "partSize": part_size if any(r["mode"] == "multipart" for r in results) else 0,
        "lifecycles": len(results),
        "success": len(ok_rows),
        "successSingle": sum(1 for r in ok_rows if r["mode"] == "single"),
        "successMultipart": sum(1 for r in ok_rows if r["mode"] == "multipart"),
        "errors": len(results) - len(ok_rows),
        "http5xx": sum(r["http5xx"] for r in results),
        "p50ms": round(pct(50), 1),
        "p95ms": round(pct(95), 1),
        "maxMs": round(ms[-1], 1) if ms else 0.0,
        "failures": [r for r in results if not r["ok"]][:5],
    }
    return json_out(out)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", required=True)
    parser.add_argument("--runtime", required=True)
    parser.add_argument("--user", default="linjian")
    parser.add_argument("--dev-password", default=os.environ.get("YAJI_DEV_PASSWORD", ""))
    parser.add_argument("--ca", default="", help="package 模式自签 CA 文件（显式证书校验）")
    parser.add_argument("--run-id", default="ar2")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("bootstrap")
    p.add_argument("--work-title", default="")
    p.add_argument("--work-key", default="main")
    p.set_defaults(func=cmd_bootstrap)

    p = sub.add_parser("create-work")
    p.add_argument("--key", required=True)
    p.add_argument("--title", required=True)
    p.add_argument("--cred", default="mcp")
    p.set_defaults(func=cmd_create_work)

    p = sub.add_parser("new-cred")
    p.add_argument("--name", required=True)
    p.add_argument("--resource", choices=["mcp", "api"], default="mcp")
    p.set_defaults(func=cmd_new_cred)

    p = sub.add_parser("create-upload")
    p.add_argument("--name", required=True)
    p.add_argument("--mode", choices=["single", "multipart"], default="single")
    p.add_argument("--transfer-mode", choices=["put_grant", "legacy"], default="put_grant")
    p.add_argument("--work-key", default="main")
    p.add_argument("--cred", default="mcp")
    p.add_argument("--part-size", type=int, default=0)
    p.add_argument("--tag", default="probe")
    p.add_argument("--idem-key", default="")
    p.set_defaults(func=cmd_create_upload)

    p = sub.add_parser("put")
    p.add_argument("--name", required=True)
    p.add_argument("--part", type=int, default=0)
    p.add_argument("--parts", type=int, nargs="+", default=None)
    p.add_argument("--cred", default="api")
    p.set_defaults(func=cmd_put)

    p = sub.add_parser("status")
    p.add_argument("--name", required=True)
    p.add_argument("--cred-override", default="")
    p.set_defaults(func=cmd_status)

    p = sub.add_parser("complete")
    p.add_argument("--name", required=True)
    p.add_argument("--idem-key", default="")
    p.add_argument("--cred", default="")
    p.set_defaults(func=cmd_complete)

    p = sub.add_parser("create-version")
    p.add_argument("--name", required=True)
    p.add_argument("--semver", required=True)
    p.add_argument("--idem-key", required=True)
    p.add_argument("--cred", default="")
    p.set_defaults(func=cmd_create_version)

    p = sub.add_parser("create-version-abort")
    p.add_argument("--name", required=True)
    p.add_argument("--semver", required=True)
    p.add_argument("--idem-key", required=True)
    p.add_argument("--cred", default="")
    p.set_defaults(func=lambda a, s: cmd_create_version(a, s, abort=True))

    p = sub.add_parser("revoke")
    p.add_argument("--cred", default="mcp")
    p.set_defaults(func=cmd_revoke)

    p = sub.add_parser("issue-only")
    p.add_argument("--name", required=True)
    p.add_argument("--part", type=int, default=0)
    p.set_defaults(func=cmd_issue_only)

    p = sub.add_parser("info")
    p.set_defaults(func=cmd_info)

    p = sub.add_parser("capacity")
    p.add_argument("--concurrency", type=int, default=8)
    p.add_argument("--part-size", type=int, default=5 << 20)
    p.set_defaults(func=cmd_capacity)

    args = parser.parse_args()
    global SSL_CTX
    if args.ca:
        SSL_CTX = ssl.create_default_context(cafile=args.ca)
    os.makedirs(args.runtime, exist_ok=True)
    if args.cmd != "bootstrap" and not os.path.exists(os.path.join(args.runtime, STATE_NAME)):
        raise SystemExit("state.json 不存在，先执行 bootstrap")
    state = load_state(args.runtime)
    if not args.base:
        args.base = state.get("base") or ""
    try:
        return args.func(args, state)
    except RuntimeError as exc:
        return json_out({"ok": False, "fatal": str(exc)})


if __name__ == "__main__":
    sys.exit(main())
HARNESS_EOF
  chmod 700 "$RUN_DIR/harness.py"
}

main "$@"
