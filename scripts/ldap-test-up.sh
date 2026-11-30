#!/usr/bin/env bash
# 启动隔离的 Mock LDAP 验收栈（独立 compose 项目、端口、数据卷）。
# 不触碰现有 yaji 开发栈；使用合成账号与测试 CA。
set -euo pipefail
cd "$(dirname "$0")/.."

PROJECT="${YAJI_LDAP_TEST_PROJECT:-yaji-ldaptest}"
export COMPOSE_FILE="docker-compose.yml:deploy/ldap-test/compose.override.yml"
PROFILES=(--profile stack --profile ldap-test)

bash scripts/test-ca.sh >/dev/null

echo "构建 Mock LDAP 验收镜像（app/frontend/mock-ldap）…"
docker compose -p "$PROJECT" "${PROFILES[@]}" build app frontend mock-ldap

echo "启动 PostgreSQL / RustFS / Mock LDAP…"
docker compose -p "$PROJECT" "${PROFILES[@]}" up -d postgres rustfs mock-ldap

for i in $(seq 1 90); do
  pg=$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo starting)
  ldap=$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-mock-ldap-1" 2>/dev/null || echo starting)
  if [ "$pg" = healthy ] && [ "$ldap" = healthy ]; then break; fi
  sleep 1
done
pg=$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-postgres-1" 2>/dev/null || echo unknown)
ldap=$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-mock-ldap-1" 2>/dev/null || echo unknown)
[ "$pg" = healthy ] || { echo "PostgreSQL 未健康：$pg" >&2; exit 1; }
[ "$ldap" = healthy ] || { echo "Mock LDAP 未健康：$ldap" >&2; exit 1; }

echo "启动 app/frontend…"
docker compose -p "$PROJECT" "${PROFILES[@]}" up -d --no-build app frontend

for i in $(seq 1 120); do
  code=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18180/healthz 2>/dev/null || true)
  if [ "$code" = 200 ]; then break; fi
  sleep 1
done
code=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18180/healthz 2>/dev/null || true)
[ "$code" = 200 ] || { echo "雅集 Web 健康检查失败：$code" >&2; docker compose -p "$PROJECT" "${PROFILES[@]}" logs --tail=40 app frontend; exit 1; }

echo "写入开发本地账号（仅专用测试库）…"
docker compose -p "$PROJECT" "${PROFILES[@]}" run --rm --no-deps seed >/dev/null

echo "Mock LDAP 验收栈已就绪："
echo "  Web        http://127.0.0.1:18180"
echo "  预览       http://127.0.0.1:18181"
echo "  Mock LDAP  ldaps://127.0.0.1:？容器内 1636（不映射宿主端口）"
echo "  项目       ${PROJECT}（独立数据卷，停止用 scripts/ldap-test-down.sh）"
echo "  合成账号   alice/binder/linjian/mirror（准入），bob（非准入）；密码见 deploy/ldap-test/compose.override.yml"
