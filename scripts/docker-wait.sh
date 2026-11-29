#!/usr/bin/env bash
# 等待 docker compose 栈就绪：frontend 首页、app /healthz（经 nginx），
# 以及一次性 seed 任务以 0 退出。失败时打印容器状态与最近日志并返回非零。
# 由 make docker-up 调用；可用 YAJI_SMOKE_BASE_URL / YAJI_DOCKER_WAIT_TIMEOUT 覆盖。
set -uo pipefail
cd "$(dirname "$0")/.."

COMPOSE=(docker compose --profile stack)
BASE_URL="${YAJI_SMOKE_BASE_URL:-http://localhost:18080}"
TIMEOUT="${YAJI_DOCKER_WAIT_TIMEOUT:-180}"
deadline=$((SECONDS + TIMEOUT))

fail() {
  printf '启动检查失败：%s\n' "$*" >&2
  "${COMPOSE[@]}" ps >&2 || true
  "${COMPOSE[@]}" logs --tail=80 app frontend seed >&2 || true
  exit 1
}

printf '等待 frontend 首页就绪（最多 %ss）：%s/\n' "$TIMEOUT" "$BASE_URL"
while ! curl -fsS -o /dev/null --max-time 5 "$BASE_URL/" 2>/dev/null; do
  (( SECONDS < deadline )) || fail "frontend ${BASE_URL}/ 在 ${TIMEOUT}s 内未就绪（端口被占用？）"
  sleep 1
done

printf '等待 app /healthz（经 nginx 代理）...\n'
while ! curl -fsS -o /dev/null --max-time 5 "$BASE_URL/healthz" 2>/dev/null; do
  (( SECONDS < deadline )) || fail "app /healthz 在 ${TIMEOUT}s 内未就绪"
  sleep 1
done

printf '等待 seed 一次性任务成功退出...\n'
cid="$("${COMPOSE[@]}" ps -a -q seed 2>/dev/null | head -n 1)"
[[ -n "$cid" ]] || fail "找不到 seed 容器；请确认启动时使用了 --profile stack"

while :; do
  read -r status exit_code <<<"$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$cid" 2>/dev/null || echo unknown 0)"
  if [[ "$status" == "exited" ]]; then
    if [[ "$exit_code" == "0" ]]; then
      printf '就绪：frontend %s，app /healthz 正常，seed 已完成。\n' "$BASE_URL"
      exit 0
    fi
    docker logs "$cid" >&2 || true
    fail "seed 退出码 ${exit_code}（常见原因：数据库未就绪或 MODE=public）"
  fi
  (( SECONDS < deadline )) || fail "seed 在 ${TIMEOUT}s 内未完成（状态：${status}）"
  sleep 1
done
