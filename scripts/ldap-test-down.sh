#!/usr/bin/env bash
# 停止并清理 Mock LDAP 验收栈（仅独立项目 yaji-ldaptest 的容器与卷）。
# 这是专用测试环境，不含任何现有开发库/桶/账号；不要对其它项目执行 -v。
set -euo pipefail
cd "$(dirname "$0")/.."
PROJECT="${YAJI_LDAP_TEST_PROJECT:-yaji-ldaptest}"
if [ "$PROJECT" = "yaji" ]; then
  echo "拒绝：项目名不能是现有开发栈 yaji" >&2
  exit 1
fi
export COMPOSE_FILE="docker-compose.yml:deploy/ldap-test/compose.override.yml"
docker compose -p "$PROJECT" --profile stack --profile ldap-test down -v --remove-orphans
echo "已清理 $PROJECT 的容器与卷。"
