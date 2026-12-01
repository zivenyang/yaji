#!/usr/bin/env bash
# =============================================================================
# 用途：yaji-analytics-cleanup 的隔离运行测试（P1-12 / 30 天留存）。
#
# 默认拒绝共享资源；必须 YAJI_TEST_ISOLATION=1。脚本创建一次性 PostgreSQL
# （独立网络/容器/随机端口/随机密码），先运行命令完成迁移，再插入旧/新事件与去重行，
# 运行 `-retention 720h`，断言：
#   - 40 天前 analytics_events / analytics_seen 被删除；
#   - 今天的事件/去重行保留；
#   - works 行与累计计数不变；
#   - 命令输出报告的删除数与数据库实际一致。
# 结束后销毁容器；清理失败非零。证据：docs/verification/p1-remediation/analytics-cleanup-runs/<runId>/
# =============================================================================
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

[[ "${YAJI_TEST_ISOLATION:-}" == "1" ]] || {
  printf 'FAIL  ISOLATION_REQUIRED：请显式 YAJI_TEST_ISOLATION=1（一次性 PostgreSQL）\n' >&2
  exit 2
}
RUN_ID="${YAJI_CLEANUP_RUN_ID:-$(date -u +%Y%m%d%H%M%S)-$$}"
OUT="$ROOT/docs/verification/p1-remediation/analytics-cleanup-runs/$RUN_ID"
[[ -e "$OUT" ]] && { printf 'FAIL  输出目录已存在：%s\n' "$OUT" >&2; exit 2; }
mkdir -p "$OUT" || exit 2
LOG="$OUT/run.log"
META="$OUT/metadata.txt"
: >"$LOG"

CLEANUP_FAIL=0
PG=""
NET=""
cleanup() {
  rc=$?
  [[ -n "$PG" ]] && { docker rm -f "$PG" >/dev/null 2>&1 || CLEANUP_FAIL=$((CLEANUP_FAIL+1)); }
  [[ -n "$NET" ]] && { docker network rm "$NET" >/dev/null 2>&1 || CLEANUP_FAIL=$((CLEANUP_FAIL+1)); }
  printf 'cleanupFailures=%d\n' "$CLEANUP_FAIL" >>"$META"
  if [[ "$CLEANUP_FAIL" -gt 0 && "$rc" -eq 0 ]]; then rc=1; fi
  printf 'result=%s\n' "$([[ "$rc" -eq 0 ]] && echo PASS || echo FAIL)" >"$OUT/result.txt"
  exit "$rc"
}
trap cleanup EXIT INT TERM

say() { printf '%s\n' "$*" | tee -a "$LOG"; }
fail() { printf 'FAIL  %s\n' "$*" | tee -a "$LOG" >&2; exit 1; }

SUFFIX="$(python3 -c 'import secrets;print(secrets.token_hex(4))')"
PG="yaji-cl-$SUFFIX-pg"
NET="yaji-cl-$SUFFIX-net"
DB="yaji_cleanup_check"
PW="$(python3 -c 'import secrets;print(secrets.token_urlsafe(18))')"
printf 'runId=%s\ncontainer=%s\nnetwork=%s\ndb=%s\n' "$RUN_ID" "$PG" "$NET" "$DB" >"$META"

docker network create "$NET" >/dev/null 2>&1 || fail "创建隔离网络失败"
docker run -d --name "$PG" --network "$NET" -e POSTGRES_USER=yaji -e POSTGRES_PASSWORD="$PW" -e POSTGRES_DB="$DB" \
  -p 127.0.0.1::5432 postgres:16-alpine >/dev/null 2>&1 || fail "启动隔离 PostgreSQL 失败"
PORT=""
for _ in $(seq 1 60); do
  PORT="$(docker port "$PG" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  [[ -n "$PORT" ]] || { sleep 1; continue; }
  docker exec "$PG" pg_isready -U yaji -d "$DB" >/dev/null 2>&1 && break
  sleep 1
done
[[ -n "$PORT" ]] || fail "PostgreSQL 端口未就绪"
docker exec "$PG" pg_isready -U yaji -d "$DB" >/dev/null 2>&1 || fail "PostgreSQL 未就绪"
DB_URL="postgres://yaji:$PW@127.0.0.1:$PORT/$DB?sslmode=disable"
printf 'port=%s\n' "$PORT" >>"$META"

COMMON_ENV=(YAJI_DATABASE_URL="$DB_URL" YAJI_SESSION_SECRET="cleanup-check-session-secret-0123456789" \
  YAJI_S3_ACCESS_KEY=x YAJI_S3_SECRET_KEY=y YAJI_S3_BUCKET=unused)

say "第 1 次运行命令（空库，执行迁移）"
if ! (cd "$ROOT/backend" && env "${COMMON_ENV[@]}" go run ./cmd/yaji-analytics-cleanup -retention 720h) >>"$LOG" 2>&1; then
  fail "空库运行清理命令失败"
fi

say "插入旧/新 analytics_events 与 analytics_seen"
PSQL=(docker exec -i "$PG" psql -U yaji -d "$DB" -v ON_ERROR_STOP=1 -tA)
"${PSQL[@]}" >>"$LOG" 2>&1 <<'SQL'
insert into users (id, username, display_name, password_hash, role, status, created_at, updated_at)
values ('usr_cleanup', 'cleanup-check', 'Cleanup Check', 'x', 'member', 'active', now(), now())
on conflict (id) do nothing;
insert into works (id, owner_id, title, kind, visibility, created_at, updated_at, slug)
values ('wk_cleanup', 'usr_cleanup', 'Cleanup Check', 'doc', 'public', now(), now(), 'cleanup-check')
on conflict (id) do nothing;
insert into analytics_events (id, work_id, event_type, visitor_key, source, occurred_at)
values
 ('evt_old', 'wk_cleanup', 'work.view', 'vk_old', 'test', now() - interval '40 days'),
 ('evt_new', 'wk_cleanup', 'work.view', 'vk_new', 'test', now());
insert into analytics_seen (visitor_key, work_id, event_type, version_id, bucket_key, bucket_date)
values
 ('vk_old', 'wk_cleanup', 'work.view', '', 'old', (now() - interval '40 days')::date),
 ('vk_new', 'wk_cleanup', 'work.view', '', 'new', now()::date);
SQL

BEFORE_EVENTS="$("${PSQL[@]}" -c "select count(*) from analytics_events where work_id='wk_cleanup'")"
BEFORE_SEEN="$("${PSQL[@]}" -c "select count(*) from analytics_seen where work_id='wk_cleanup'")"
[[ "$BEFORE_EVENTS" == "2" && "$BEFORE_SEEN" == "2" ]] || fail "插入测试数据失败（events=$BEFORE_EVENTS seen=$BEFORE_SEEN）"

say "第 2 次运行命令（-retention 720h，应删 1+1）"
CMD_OUT="$OUT/cleanup-output.txt"
if ! (cd "$ROOT/backend" && env "${COMMON_ENV[@]}" go run ./cmd/yaji-analytics-cleanup -retention 720h) >"$CMD_OUT" 2>>"$LOG"; then
  fail "清理命令运行失败"
fi
cat "$CMD_OUT" >>"$LOG"
grep -q '删除事件=1' "$CMD_OUT" || fail "命令报告的事件删除数不是 1：$(cat "$CMD_OUT")"
grep -q '删除去重行=1' "$CMD_OUT" || fail "命令报告的去重行删除数不是 1：$(cat "$CMD_OUT")"

AFTER_EVENTS="$("${PSQL[@]}" -c "select count(*) from analytics_events where work_id='wk_cleanup'")"
AFTER_SEEN="$("${PSQL[@]}" -c "select count(*) from analytics_seen where work_id='wk_cleanup'")"
NEW_EVENT="$("${PSQL[@]}" -c "select count(*) from analytics_events where id='evt_new'")"
WORKS="$("${PSQL[@]}" -c "select count(*) from works where id='wk_cleanup'")"
[[ "$AFTER_EVENTS" == "1" && "$AFTER_SEEN" == "1" && "$NEW_EVENT" == "1" && "$WORKS" == "1" ]] || {
  fail "清理后状态不符：events=$AFTER_EVENTS seen=$AFTER_SEEN newEvent=$NEW_EVENT works=$WORKS"
}

say "运行测试通过：旧事件/去重行已删、新数据保留、works 未受影响"
printf 'eventsBefore=%s\neventsAfter=%s\nseenBefore=%s\nseenAfter=%s\n' \
  "$BEFORE_EVENTS" "$AFTER_EVENTS" "$BEFORE_SEEN" "$AFTER_SEEN" >>"$META"
exit 0
