#!/usr/bin/env bash
# =============================================================================
# AR-3 实际解包发行镜像复核（head19 候选 0.2.0-rc2.20261203）
#
# 依赖 scripts/ga-closeout/package-stack.sh up 生成的 state.env；只使用实际解包
# 镜像启动的容器，不重新构建产品、不改发行包内文件。
#
# 覆盖：
#   1) 身份绑定：包 archive SHA-256、VERSION git_commit/git_dirty、images.manifest.tsv
#      与实际运行 app/frontend 容器 image ID、DB 迁移 head=19、0018 列存在；
#   2) app 容器内 /app/yaji-admin cleanup-uploads --dry-run 前后 DB 行指纹/S3 对象数零变化；
#   3) seed 孤儿对象 + upload_orphan_objects 台账后 cleanup-uploads --execute 真实删除并销账
#      （与后台 30s 复扫竞争时记录并重试，避免把后台进度误记为 CLI 进度）；
#   4) 删除明确失败（停 RustFS）：责任保留 attempts/backoff/last_error、claim 清空；
#      恢复后同一复扫推进销账；
#   5) 删除结果不明（pause RustFS 悬挂对象 I/O）：按默认 30s DeleteTimeout 有界失败并保留责任，
#      恢复后销账；
#   6) 上传预算 429 与 413 边界（真实 TLS 入口 + Web 会话）。
#
# 用法：
#   bash scripts/ga-closeout/ar3-package-image-check.sh --state <state.env> [--out <dir>]
# 退出码：0 全部 PASS（NOTE 不算失败）；1 存在 FAIL；2 前置/隔离拒绝。
# 证据只写聚合结果/状态码/对象计数，不含 DB/S3/Cookie/OAuth 秘密。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT" || exit 2

STATE_IN=""
OUT_OVERRIDE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --state) STATE_IN="$2"; shift 2 ;;
    --out) OUT_OVERRIDE="$2"; shift 2 ;;
    -h|--help) sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 2 ;;
  esac
done
[[ -n "$STATE_IN" && -f "$STATE_IN" ]] || { printf 'FAIL  需要 --state <state.env>（package-stack.sh up 输出）\n' >&2; exit 2; }
# shellcheck disable=SC1090
set -a; . "$STATE_IN"; set +a
[[ -n "${GA_PROJECT:-}" && -n "${GA_TLS_ORIGIN:-}" && -n "${GA_PG_CONTAINER:-}" ]] \
  || { printf 'FAIL  state 缺少 GA_PROJECT/GA_TLS_ORIGIN/GA_PG_CONTAINER\n' >&2; exit 2; }
[[ "$GA_PROJECT" == yaji-gapkg-* ]] || { printf 'FAIL  拒绝非包栈 project：%s\n' "$GA_PROJECT" >&2; exit 2; }
[[ "$GA_PROJECT" == *fda541c6* ]] && { printf 'FAIL  拒绝复用 lead 正在使用的包栈：%s\n' "$GA_PROJECT" >&2; exit 2; }

OUT="${OUT_OVERRIDE:-$GA_EVIDENCE_DIR/ar3-image-check}"
[[ -e "$OUT" ]] && { printf 'FAIL  证据目录已存在，拒绝复用：%s\n' "$OUT" >&2; exit 2; }
mkdir -p "$OUT/logs" || exit 2
CHECKS="$OUT/checks.tsv"
COMMANDS="$OUT/commands.log"
: >"$CHECKS"; : >"$COMMANDS"
PASS_N=0; FAIL_N=0; NOTE_N=0
FAIL_DETAILS=()

check() { # id ok detail
  local id="$1" ok="$2" detail="${3:-}"
  if [[ "$ok" == "1" ]]; then
    printf 'PASS\t%s\t%s\n' "$id" "$detail" >>"$CHECKS"; PASS_N=$((PASS_N + 1))
  else
    printf 'FAIL\t%s\t%s\n' "$id" "$detail" >>"$CHECKS"; FAIL_N=$((FAIL_N + 1)); FAIL_DETAILS+=("$id: $detail")
  fi
}
note() { printf 'NOTE\t%s\t%s\n' "$1" "${2:-}" >>"$CHECKS"; NOTE_N=$((NOTE_N + 1)); }
record() { printf '%s | exit=%s | %s\n' "$1" "$2" "$3" >>"$COMMANDS"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
say() { printf '==> %s\n' "$*"; }
rand_hex() { python3 -c 'import secrets;print(secrets.token_hex(6))'; }

APP="${GA_PROJECT}-app-1"
FRONTEND="${GA_PROJECT}-frontend-1"
RUSTFS="${GA_PROJECT}-rustfs-1"
PG="${GA_PG_CONTAINER}"
COMPOSE=(docker compose --env-file "$GA_COMPOSE_ENV" -p "$GA_PROJECT" -f "$GA_COMPOSE_FILE" --progress quiet)

# ---- 从实际 app 容器解析 S3 访问信息（不打印；与运行镜像 env 一致） ----
S3_BUCKET="$(docker exec "$APP" printenv YAJI_S3_BUCKET 2>/dev/null || true)"
S3_BUCKET="${S3_BUCKET:-yaji}"
S3_AK="$(docker exec "$APP" printenv YAJI_S3_ACCESS_KEY 2>/dev/null || true)"
S3_SK="$(docker exec "$APP" printenv YAJI_S3_SECRET_KEY 2>/dev/null || true)"
[[ -n "$S3_AK" && -n "$S3_SK" ]] || { printf 'FAIL  无法从 app 容器读取 S3 凭据（不打印值）\n' >&2; exit 2; }
MC_IMAGE="minio/mc:RELEASE.2025-08-13T08-35-41Z"
NETWORK="$(docker network ls --format '{{.Name}}' | grep -E "^${GA_PROJECT}_default$" | head -1)"
[[ -n "$NETWORK" ]] || NETWORK="$(docker network ls --format '{{.Name}}' | grep -E "${GA_PROJECT}.*default" | head -1)"
[[ -n "$NETWORK" ]] || { printf 'FAIL  未找到包栈网络（project=%s）\n' "$GA_PROJECT" >&2; exit 2; }

db_scalar() { docker exec "$PG" psql -U yaji -d yaji -tAc "$1" 2>>"$OUT/logs/psql.err" | tr -d '[:space:]'; }
db_row() { docker exec "$PG" psql -U yaji -d yaji -tAc "$1" 2>>"$OUT/logs/psql.err" | sed -n '1p'; }

s3_mc() { # 参数是 mc 子命令；返回 CLI 退出码
  docker run --rm -i --network "$NETWORK" --entrypoint mc \
    -e "MC_HOST_iso=http://${S3_AK}:${S3_SK}@rustfs:9000" \
    "$MC_IMAGE" "$@" 2>>"$OUT/logs/mc.err"
}
s3_put() { printf 'ar3-image-orphan-%s' "$(now)" | s3_mc pipe "iso/$S3_BUCKET/$1" >/dev/null; }
s3_exists() { s3_mc stat "iso/$S3_BUCKET/$1" >/dev/null 2>&1; }
s3_count() { s3_mc ls -r --json "iso/$S3_BUCKET" 2>/dev/null | grep -c '"key"' || true; }

admin_exec() { # admin_exec <args...>；在 app 容器内运行实际镜像的 /app/yaji-admin
  docker exec "$APP" /app/yaji-admin "$@" >"$OUT/logs/admin.out" 2>"$OUT/logs/admin.err"
  local rc=$?
  cp -f "$OUT/logs/admin.out" "$OUT/logs/admin-$(now).out" 2>/dev/null || true
  return "$rc"
}

wait_health() { # wait_health <seconds>
  local deadline=$((SECONDS + $1)) code=""
  while [[ $SECONDS -lt $deadline ]]; do
    code="$(curl -sS --cacert "$GA_CA_CERT" -o /dev/null -w '%{http_code}' --max-time 3 "$GA_TLS_ORIGIN/healthz" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && return 0
    sleep 1
  done
  return 1
}

db_counts_fingerprint() {
  echo "uploads=$(db_scalar 'select count(*) from uploads')"
  echo "upload_slots=$(db_scalar 'select count(*) from upload_slots')"
  echo "upload_grants=$(db_scalar 'select count(*) from upload_grants')"
  echo "orphan_rows=$(db_scalar 'select count(*) from upload_orphan_objects')"
  echo "orphan_fingerprint=$(db_scalar "select coalesce(sum(hashtext(o::text)),0) from upload_orphan_objects o")"
  echo "migrations=$(db_scalar 'select count(*) from schema_migrations')"
}

# ===========================================================================
# 1) 身份与迁移绑定
# ===========================================================================
say "1) 身份绑定（包 SHA / VERSION / 实际镜像 ID / 迁移 head）"
PKG="${GA_PACKAGE_DIR:?missing GA_PACKAGE_DIR}"
ARCHIVE="$PKG/../$(basename "$PKG").tar.gz"
ARCHIVE_SHA="$(shasum -a 256 "$ARCHIVE" 2>/dev/null | awk '{print $1}')"
EXPECTED_ARCHIVE_SHA="f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af"
VERSION_GIT="$(sed -n 's/^git_commit=//p' "$PKG/VERSION" | tail -1)"
VERSION_DIRTY="$(sed -n 's/^git_dirty=//p' "$PKG/VERSION" | tail -1)"
PKG_VERSION="$(sed -n 's/^version=//p' "$PKG/VERSION" | tail -1)"
EXPECTED_APP_ID="$(awk -F'\t' '$1 ~ /^yaji-app:/ {print $2; exit}' "$PKG/images.manifest.tsv")"
EXPECTED_FE_ID="$(awk -F'\t' '$1 ~ /^yaji-frontend:/ {print $2; exit}' "$PKG/images.manifest.tsv")"
ACTUAL_APP_ID="$(docker inspect -f '{{.Image}}' "$APP" 2>/dev/null)"
ACTUAL_FE_ID="$(docker inspect -f '{{.Image}}' "$FRONTEND" 2>/dev/null)"
HEAD="$(db_scalar 'select coalesce(max(version),0) from schema_migrations')"
CLAIM_COLS="$(db_scalar "select count(*) from information_schema.columns where table_name='upload_orphan_objects' and column_name in ('claimed_at','claim_token')")"
{
  echo "checkedAt=$(now)"
  echo "packageVersion=$PKG_VERSION"
  echo "packageDir=$PKG"
  echo "packageArchive=$ARCHIVE"
  echo "packageArchiveSha256=$ARCHIVE_SHA"
  echo "expectedArchiveSha256=$EXPECTED_ARCHIVE_SHA"
  echo "versionGitCommit=$VERSION_GIT"
  echo "versionGitDirty=$VERSION_DIRTY"
  echo "expectedAppImageId=$EXPECTED_APP_ID"
  echo "actualAppContainerImageId=$ACTUAL_APP_ID"
  echo "expectedFrontendImageId=$EXPECTED_FE_ID"
  echo "actualFrontendContainerImageId=$ACTUAL_FE_ID"
  echo "composeProject=$GA_PROJECT"
  echo "tlsOrigin=$GA_TLS_ORIGIN"
  echo "migrationHead=$HEAD"
  echo "uploadOrphanClaimColumns=$CLAIM_COLS"
  echo "databaseUrlHostPresent=$([[ -n "${GA_DATABASE_URL:-}" ]] && echo yes || echo no)"
} >"$OUT/package-identity.txt"
check "PKG-ARCHIVE-SHA" "$([[ "$ARCHIVE_SHA" == "$EXPECTED_ARCHIVE_SHA" ]] && echo 1 || echo 0)" "sha256=$ARCHIVE_SHA"
check "PKG-VERSION" "$([[ "$PKG_VERSION" == "0.2.0-rc2.20261203" ]] && echo 1 || echo 0)" "version=$PKG_VERSION"
check "PKG-GIT-COMMIT" "$([[ "$VERSION_GIT" == acee7b8* && "$VERSION_DIRTY" == "0" ]] && echo 1 || echo 0)" "git=$VERSION_GIT dirty=$VERSION_DIRTY"
check "IMG-APP-ID" "$([[ "$ACTUAL_APP_ID" == "$EXPECTED_APP_ID" ]] && echo 1 || echo 0)" "expected=$EXPECTED_APP_ID actual=$ACTUAL_APP_ID"
check "IMG-FRONTEND-ID" "$([[ "$ACTUAL_FE_ID" == "$EXPECTED_FE_ID" ]] && echo 1 || echo 0)" "expected=$EXPECTED_FE_ID actual=$ACTUAL_FE_ID"
check "DB-MIGRATION-HEAD-19" "$([[ "$HEAD" == "19" ]] && echo 1 || echo 0)" "head=$HEAD"
check "DB-0018-CLAIM-COLUMNS" "$([[ "$CLAIM_COLS" == "2" ]] && echo 1 || echo 0)" "claimed_at/claim_token present=$CLAIM_COLS/2"
check "APP-ADMIN-BINARY" "$(docker exec "$APP" sh -c 'test -x /app/yaji-admin' >/dev/null 2>&1 && echo 1 || echo 0)" "/app/yaji-admin"

# ===========================================================================
# 2) cleanup-uploads dry-run 零写（app 容器内实际二进制）
# ===========================================================================
say "2) app 容器内 yaji-admin cleanup-uploads --dry-run 零写"
BEFORE_DB="$(db_counts_fingerprint)"
BEFORE_S3="$(s3_count)"
# yaji-admin 的 cleanup-uploads 默认即 dry-run（无 --dry-run 旗标，只有 --execute）。
admin_exec cleanup-uploads --json --upload-grace 0s --limit 100
DRY_RC=$?
cp -f "$OUT/logs/admin.out" "$OUT/dryrun.json" 2>/dev/null || true
cp -f "$OUT/logs/admin.err" "$OUT/dryrun.err" 2>/dev/null || true
AFTER_DB="$(db_counts_fingerprint)"
AFTER_S3="$(s3_count)"
record "docker exec $APP /app/yaji-admin cleanup-uploads --json --upload-grace 0s --limit 100（默认 dry-run）" "$DRY_RC" "dry-run 零写检查"
DRY_DELETED_ZERO="$(python3 - "$OUT/dryrun.json" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1],encoding="utf-8"))
except Exception:
    print("parse-error"); raise SystemExit
parts=[d.get("expiredSessions") or {}, d.get("consumedReceipts") or {}, d.get("uploadGrants") or {}, d.get("orphanObjects") or {}]
print("ok" if all(int(p.get("deleted") or 0)==0 for p in parts) and d.get("dryRun") is True else "bad")
PY
)"
check "DRYRUN-EXIT-0" "$([[ "$DRY_RC" == "0" ]] && echo 1 || echo 0)" "exit=$DRY_RC"
check "DRYRUN-DB-ZERO-WRITE" "$([[ "$BEFORE_DB" == "$AFTER_DB" ]] && echo 1 || echo 0)" "db fingerprint unchanged=$([[ "$BEFORE_DB" == "$AFTER_DB" ]] && echo yes || echo no)"
check "DRYRUN-S3-ZERO-WRITE" "$([[ "$BEFORE_S3" == "$AFTER_S3" ]] && echo 1 || echo 0)" "s3Objects before=$BEFORE_S3 after=$AFTER_S3"
check "DRYRUN-REPORT-DELETED-0" "$([[ "$DRY_DELETED_ZERO" == "ok" ]] && echo 1 || echo 0)" "dryRun=true & deleted=0"

# ===========================================================================
# 3) seed 孤儿对象 + 台账 → cleanup-uploads --execute 真实删除并销账
# ===========================================================================
say "3) seed 孤儿对象 + 台账 → cleanup-uploads --execute 真实删除并销账"
ORPHAN_KEY="tmp/uploads/ar3img-$(rand_hex)/orphan-$(rand_hex)"
ORPHAN_OK=0; ORPHAN_ATTEMPTS=0
for attempt in 1 2 3; do
  ORPHAN_ATTEMPTS=$attempt
  # 清理上一轮残留（如果后台先处理了对象但留下台账等）
  db_scalar "delete from upload_orphan_objects where key='$ORPHAN_KEY'" >/dev/null 2>&1 || true
  s3_mc rm --force "iso/$S3_BUCKET/$ORPHAN_KEY" >/dev/null 2>&1 || true
  s3_put "$ORPHAN_KEY" || { note "ORPHAN-SEED" "s3 写入失败（attempt=${attempt}）"; break; }
  db_scalar "insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at) values('$ORPHAN_KEY','up_ar3img_seed',now()-interval '1 hour',now()-interval '1 hour') on conflict (key) do update set next_attempt_at=now()-interval '1 hour', claimed_at=null, claim_token=null, attempts=0, last_error=null" >/dev/null || { note "ORPHAN-SEED" "台账写入失败"; break; }
  admin_exec cleanup-uploads --execute --json --upload-grace 0s --limit 100
  rc=$?
  cp -f "$OUT/logs/admin.out" "$OUT/orphan-execute-attempt$attempt.json" 2>/dev/null || true
  CAND="$(python3 -c 'import json,sys
try: d=json.load(open(sys.argv[1]))
except Exception: print(-1); raise SystemExit
print(((d.get("orphanObjects") or {}).get("candidates")) if ((d.get("orphanObjects") or {}).get("candidates")) is not None else -1)' "$OUT/orphan-execute-attempt$attempt.json" 2>/dev/null || echo -1)"
  DEL="$(python3 -c 'import json,sys
try: d=json.load(open(sys.argv[1]))
except Exception: print(-1); raise SystemExit
print(((d.get("orphanObjects") or {}).get("deleted")) if ((d.get("orphanObjects") or {}).get("deleted")) is not None else -1)' "$OUT/orphan-execute-attempt$attempt.json" 2>/dev/null || echo -1)"
  ROW_LEFT="$(db_scalar "select count(*) from upload_orphan_objects where key='$ORPHAN_KEY'")"
  if s3_exists "$ORPHAN_KEY"; then OBJ_GONE=0; else OBJ_GONE=1; fi
  record "docker exec $APP /app/yaji-admin cleanup-uploads --execute --json --upload-grace 0s --limit 100（attempt=${attempt}）" "$rc" "candidates=$CAND deleted=$DEL rowLeft=$ROW_LEFT objectGone=$OBJ_GONE"
  if [[ "$rc" == "0" && "$CAND" -ge 1 && "$DEL" -ge 1 && "$ROW_LEFT" == "0" && "$OBJ_GONE" == "1" ]]; then
    ORPHAN_OK=1; break
  fi
  if [[ "$CAND" == "0" && "$ROW_LEFT" == "0" && "$OBJ_GONE" == "1" ]]; then
    note "ORPHAN-BACKGROUND-RACE" "attempt=${attempt}：后台 30s 复扫先于 CLI 处理了 seed 责任行（candidates=0）；重试以取得 CLI 归因"
    continue
  fi
  break
done
check "ORPHAN-EXECUTE-DELETE" "$ORPHAN_OK" "key=$ORPHAN_KEY attempts=$ORPHAN_ATTEMPTS"

# ===========================================================================
# 4) 删除明确失败（停 RustFS）→ 责任保留 → 恢复后推进
# ===========================================================================
say "4) 删除明确失败（docker stop rustfs）：责任保留，恢复后复扫推进"
FAIL_KEY="tmp/uploads/ar3img-$(rand_hex)/orphan-definite-fail-$(rand_hex)"
db_scalar "insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at) values('$FAIL_KEY','up_ar3img_seed',now()-interval '1 hour',now()-interval '1 hour') on conflict (key) do update set next_attempt_at=now()-interval '1 hour', claimed_at=null, claim_token=null, attempts=0, last_error=null" >/dev/null
docker stop "$RUSTFS" >"$OUT/logs/rustfs-stop.log" 2>&1
STOP_RC=$?
STOP_STATE="$(docker inspect -f '{{.State.Running}}' "$RUSTFS" 2>/dev/null)"
record "docker stop $RUSTFS" "$STOP_RC" "stateRunning=$STOP_STATE"
admin_exec cleanup-uploads --execute --json --upload-grace 0s --limit 100
FAIL_RC=$?
cp -f "$OUT/logs/admin.out" "$OUT/definite-failure.json" 2>/dev/null || true
FAIL_ROW="$(db_row "select concat(coalesce(attempts,0),'|',coalesce(claimed_at::text,''),'|',coalesce(last_error,''),'|',case when next_attempt_at>now() then 't' else 'f' end) from upload_orphan_objects where key='$FAIL_KEY'")"
FAIL_ATTEMPTS="${FAIL_ROW%%|*}"; FAIL_REST="${FAIL_ROW#*|}"; FAIL_CLAIMED="${FAIL_REST%%|*}"; FAIL_REST2="${FAIL_REST#*|}"; FAIL_ERROR="${FAIL_REST2%%|*}"; FAIL_FUTURE="${FAIL_REST2##*|}"
FAILED_COUNT="$(python3 -c 'import json,sys
try: d=json.load(open(sys.argv[1]))
except Exception: print(-1); raise SystemExit
print(((d.get("orphanObjects") or {}).get("failed")) if ((d.get("orphanObjects") or {}).get("failed")) is not None else -1)' "$OUT/definite-failure.json" 2>/dev/null || echo -1)"
record "docker exec $APP /app/yaji-admin cleanup-uploads --execute（rustfs stopped）" "$FAIL_RC" "attempts=$FAIL_ATTEMPTS claimed=$FAIL_CLAIMED future=$FAIL_FUTURE orphanFailed=$FAILED_COUNT"
check "FAIL-EXIT-NONZERO" "$([[ "$FAIL_RC" != "0" ]] && echo 1 || echo 0)" "exit=${FAIL_RC}（预期非零）"
check "FAIL-RESPONSIBILITY-KEPT" "$([[ -n "$FAIL_ATTEMPTS" && "$FAIL_ATTEMPTS" -ge 1 && -z "$FAIL_CLAIMED" && -n "$FAIL_ERROR" && "$FAIL_FUTURE" == "t" ]] && echo 1 || echo 0)" "attempts=$FAIL_ATTEMPTS claimed=${FAIL_CLAIMED:-<null>} nextFuture=$FAIL_FUTURE lastErrorPresent=$([[ -n "$FAIL_ERROR" ]] && echo yes || echo no)"
check "FAIL-REPORT-FAILED" "$([[ "$FAILED_COUNT" -ge 1 ]] && echo 1 || echo 0)" "orphanObjects.failed=$FAILED_COUNT"
docker start "$RUSTFS" >"$OUT/logs/rustfs-start.log" 2>&1
START_RC=$?
record "docker start $RUSTFS" "$START_RC" "等待 S3 恢复"
if wait_health 240; then S3_RECOVERED=1; else S3_RECOVERED=0; fi
# S3 内部就绪独立确认
S3_INTERNAL_READY=0
for _ in $(seq 1 60); do if s3_mc ls "iso/$S3_BUCKET" >/dev/null 2>&1; then S3_INTERNAL_READY=1; break; fi; sleep 1; done
check "FAIL-S3-RECOVERED" "$([[ "$S3_RECOVERED" == "1" && "$S3_INTERNAL_READY" == "1" ]] && echo 1 || echo 0)" "healthz=$S3_RECOVERED s3Internal=$S3_INTERNAL_READY"
db_scalar "update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key='$FAIL_KEY'" >/dev/null
admin_exec cleanup-uploads --execute --json --upload-grace 0s --limit 100
RECOVER_RC=$?
ROW_LEFT="$(db_scalar "select count(*) from upload_orphan_objects where key='$FAIL_KEY'")"
record "docker exec $APP /app/yaji-admin cleanup-uploads --execute（S3 恢复，强制到期）" "$RECOVER_RC" "rowLeft=$ROW_LEFT"
check "FAIL-RECOVERED-SETTLED" "$([[ "$RECOVER_RC" == "0" && "$ROW_LEFT" == "0" ]] && echo 1 || echo 0)" "exit=$RECOVER_RC rowLeft=$ROW_LEFT"

# ===========================================================================
# 5) 删除结果不明（pause RustFS，对象 I/O 悬挂）→ 30s 有界超时保留责任 → 恢复后推进
# ===========================================================================
say "5) 删除结果不明（docker pause rustfs）：30s 有界超时保留责任，恢复后推进"
UNK_KEY="tmp/uploads/ar3img-$(rand_hex)/orphan-unknown-$(rand_hex)"
db_scalar "insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at) values('$UNK_KEY','up_ar3img_seed',now()-interval '1 hour',now()-interval '1 hour') on conflict (key) do update set next_attempt_at=now()-interval '1 hour', claimed_at=null, claim_token=null, attempts=0, last_error=null" >/dev/null
docker pause "$RUSTFS" >"$OUT/logs/rustfs-pause.log" 2>&1
PAUSE_RC=$?
record "docker pause $RUSTFS" "$PAUSE_RC" "注入对象 I/O 悬挂"
UNK_START=$SECONDS
admin_exec cleanup-uploads --execute --json --upload-grace 0s --limit 100
UNK_RC=$?
UNK_ELAPSED=$((SECONDS - UNK_START))
cp -f "$OUT/logs/admin.out" "$OUT/unknown-result.json" 2>/dev/null || true
UNK_ROW="$(db_row "select concat(coalesce(attempts,0),'|',coalesce(claimed_at::text,''),'|',coalesce(last_error,'')) from upload_orphan_objects where key='$UNK_KEY'")"
UNK_ATTEMPTS="${UNK_ROW%%|*}"; UNK_REST="${UNK_ROW#*|}"; UNK_CLAIMED="${UNK_REST%%|*}"; UNK_ERROR="${UNK_REST#*|}"
UNK_ERROR_LC="$(printf '%s' "$UNK_ERROR" | tr '[:upper:]' '[:lower:]')"
UNK_TIMEOUT_MARK=0
case "$UNK_ERROR_LC" in *timeout*|*deadline*|*"context canceled"*|*canceled*) UNK_TIMEOUT_MARK=1 ;; esac
docker unpause "$RUSTFS" >"$OUT/logs/rustfs-unpause.log" 2>&1
UNPAUSE_RC=$?
record "docker unpause $RUSTFS" "$UNPAUSE_RC" "恢复对象存储"
record "docker exec $APP /app/yaji-admin cleanup-uploads --execute（rustfs paused）" "$UNK_RC" "elapsed=${UNK_ELAPSED}s attempts=$UNK_ATTEMPTS claimed=$UNK_CLAIMED timeoutMark=$UNK_TIMEOUT_MARK"
check "UNKNOWN-EXIT-NONZERO" "$([[ "$UNK_RC" != "0" ]] && echo 1 || echo 0)" "exit=${UNK_RC}（预期非零）"
check "UNKNOWN-BOUNDED-IO" "$([[ "$UNK_ELAPSED" -ge 20 && "$UNK_ELAPSED" -le 120 ]] && echo 1 || echo 0)" "elapsed=${UNK_ELAPSED}s（默认 30s DeleteTimeout 有界；允许 20–120s）"
check "UNKNOWN-RESPONSIBILITY-KEPT" "$([[ -n "$UNK_ATTEMPTS" && "$UNK_ATTEMPTS" -ge 1 && -z "$UNK_CLAIMED" && "$UNK_TIMEOUT_MARK" == "1" ]] && echo 1 || echo 0)" "attempts=$UNK_ATTEMPTS claimed=${UNK_CLAIMED:-<null>} timeoutMark=$UNK_TIMEOUT_MARK"
if wait_health 240; then UNK_S3_OK=1; else UNK_S3_OK=0; fi
db_scalar "update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key='$UNK_KEY'" >/dev/null
admin_exec cleanup-uploads --execute --json --upload-grace 0s --limit 100
UNK_RECOVER_RC=$?
UNK_LEFT="$(db_scalar "select count(*) from upload_orphan_objects where key='$UNK_KEY'")"
record "docker exec $APP /app/yaji-admin cleanup-uploads --execute（unpause + 强制到期）" "$UNK_RECOVER_RC" "rowLeft=$UNK_LEFT healthz=$UNK_S3_OK"
check "UNKNOWN-RECOVERED-SETTLED" "$([[ "$UNK_RECOVER_RC" == "0" && "$UNK_LEFT" == "0" && "$UNK_S3_OK" == "1" ]] && echo 1 || echo 0)" "exit=$UNK_RECOVER_RC rowLeft=$UNK_LEFT healthz=$UNK_S3_OK"

# ===========================================================================
# 6) 上传预算 429 与 413 边界（真实 TLS 入口 + Web 会话）
# ===========================================================================
say "6) 上传预算 429 / 413 边界（实际镜像 TLS 入口）"
# 前序夹具/重试可能留下 pending/uploaded 会话占用 256MiB 声明预算；隔离夹具内
# 先让历史会话过期（不改产品配置），使预算边界从 0 声明字节开始，可重复复跑。
PRE_ACTIVE="$(db_scalar "select count(*) from uploads where expires_at>now() and status in ('pending','uploaded')")"
db_scalar "update uploads set expires_at=now()-interval '1 hour' where status in ('pending','uploaded')" >/dev/null
ACTIVE_BYTES="$(db_scalar "select coalesce(sum(expected_size),0) from uploads where expires_at>now() and status in ('pending','uploaded')")"
record "隔离夹具：使历史 pending/uploaded 会话过期" "0" "preActive=$PRE_ACTIVE activeDeclaredBytesAfter=$ACTIVE_BYTES"
note "LIMITS-BUDGET-PREP" "预算边界测试前在隔离夹具内使历史 pending/uploaded 会话过期（preActive=${PRE_ACTIVE}，之后 activeDeclaredBytes=${ACTIVE_BYTES}），避免前序夹具残留耗尽 256MiB 预算；产品配置未改"
cat >"$OUT/upload_limits.py" <<'PY'
import hashlib, http.client, json, os, ssl, sys
base=os.environ["AR3_BASE_URL"]
ca=os.environ["AR3_CA_CERT"]
pw=os.environ["AR3_DEV_PASSWORD"]
out=os.environ["AR3_OUT"]
u=__import__("urllib.parse",fromlist=["urlsplit"]).urlsplit(base)
ctx=ssl.create_default_context(cafile=ca)
cookies={}
def req(method, path, payload=None, extra=None):
    body=None; headers={"Accept":"application/json"}
    if payload is not None:
        body=json.dumps(payload).encode(); headers["Content-Type"]="application/json"
    if cookies:
        headers["Cookie"]="; ".join(f"{k}={v}" for k,v in cookies.items())
    if extra: headers.update(extra)
    conn=http.client.HTTPSConnection(u.hostname,u.port,timeout=30,context=ctx)
    conn.request(method,path,body=body,headers=headers)
    r=conn.getresponse(); data=r.read()
    for k,v in r.getheaders():
        if k.lower()=="set-cookie":
            for part in v.split(","):
                kv=part.split(";",1)[0]
                if "=" in kv:
                    n,val=kv.split("=",1); cookies[n.strip()]=val.strip()
    try: obj=json.loads(data or b"{}")
    except Exception: obj={}
    conn.close()
    return r.status, obj
def code(obj):
    e=obj.get("error") or {}
    return e.get("code") or obj.get("code") or ""
res={}
st,login=req("POST","/api/auth/login",{"username":"linjian","password":pw})
csrf=login.get("csrfToken","")
res["login"]={"status":st,"hasCsrf":bool(csrf)}
if st!=200 or not csrf:
    json.dump(res,open(os.path.join(out,"upload-limits.json"),"w"),ensure_ascii=False); print(json.dumps(res)); sys.exit(1)
hx={"X-CSRF-Token":csrf}
sha="sha256:"+hashlib.sha256(b"ar3-image-limits").hexdigest()
def create(size, mode, part_size=None):
    payload={"filename":"index.html","size":size,"sha256":sha,"mode":mode}
    if part_size: payload["partSize"]=part_size
    st,obj=req("POST","/api/transfers/uploads",payload,hx)
    return {"status":st,"code":code(obj)}
res["singleTooLarge"]=create((10<<20)+1,"single")
res["multipartTooLarge"]=create((100<<20)+1,"multipart",10<<20)
budget=[]
for i in range(3):
    budget.append(create(100<<20,"multipart",10<<20))
res["budgetThree100MiB"]=budget
json.dump(res,open(os.path.join(out,"upload-limits.json"),"w"),ensure_ascii=False,indent=2)
ok=(res["singleTooLarge"]=={"status":413,"code":"upload_too_large"}
    and res["multipartTooLarge"]=={"status":413,"code":"upload_too_large"}
    and [b["status"] for b in budget]==[201,201,429]
    and budget[2]["code"]=="upload_budget_exceeded")
print(json.dumps(res,ensure_ascii=False))
sys.exit(0 if ok else 1)
PY
AR3_BASE_URL="$GA_TLS_ORIGIN" AR3_CA_CERT="$GA_CA_CERT" AR3_DEV_PASSWORD="$GA_DEV_PASSWORD" AR3_OUT="$OUT" \
  python3 "$OUT/upload_limits.py" >"$OUT/logs/upload-limits.out" 2>"$OUT/logs/upload-limits.err"
LIMITS_RC=$?
record "python3 $OUT/upload_limits.py（TLS 入口：413 单包/分片 + 3×100MiB 预算 429）" "$LIMITS_RC" "见 upload-limits.json"
python3 - "$OUT/upload-limits.json" <<'PY' >>"$OUT/logs/upload-limits.result"
import json,sys
try: d=json.load(open(sys.argv[1]))
except Exception: print("parse-error"); raise SystemExit
print("login=",d.get("login"))
print("singleTooLarge=",d.get("singleTooLarge"))
print("multipartTooLarge=",d.get("multipartTooLarge"))
print("budgetThree100MiB=",d.get("budgetThree100MiB"))
PY
LIMITS_OK=0; [[ "$LIMITS_RC" == "0" ]] && LIMITS_OK=1
check "LIMITS-413-429" "$LIMITS_OK" "see upload-limits.json（413 upload_too_large ×2；3×100MiB 声明 = 201/201/429 upload_budget_exceeded）"

# ===========================================================================
# 汇总
# ===========================================================================
RESULT="PASS"; [[ "$FAIL_N" -eq 0 ]] || RESULT="FAIL"
{
  echo "runId=${GA_RUN_ID:-}"
  echo "checkedAt=$(now)"
  echo "project=$GA_PROJECT"
  echo "packageVersion=$PKG_VERSION"
  echo "packageArchiveSha256=$ARCHIVE_SHA"
  echo "appImageId=$ACTUAL_APP_ID"
  echo "frontendImageId=$ACTUAL_FE_ID"
  echo "migrationHead=$HEAD"
  echo "pass=$PASS_N"
  echo "fail=$FAIL_N"
  echo "note=$NOTE_N"
  echo "result=$RESULT"
} >"$OUT/result.txt"
cat "$CHECKS" >&2
[[ "$FAIL_N" -eq 0 ]] || { printf 'FAIL 项：\n' >&2; printf '  - %s\n' "${FAIL_DETAILS[@]}" >&2; }
printf 'RESULT=%s PASS=%d FAIL=%d NOTE=%d\n' "$RESULT" "$PASS_N" "$FAIL_N" "$NOTE_N"
[[ "$FAIL_N" -eq 0 ]]
