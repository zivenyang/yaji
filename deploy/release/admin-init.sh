#!/usr/bin/env bash
# 受控首次管理员初始化。密码必须由运维从受控渠道提供，脚本不生成、不打印默认密码。
# 重复执行是幂等的：已有管理员时不会创建第二个账号。
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PASSWORD_FILE=""
OVERLAY=""
USERNAME="${YAJI_ADMIN_USERNAME:-admin}"
DISPLAY_NAME="${YAJI_ADMIN_DISPLAY_NAME:-雅集管理员}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --password-file) PASSWORD_FILE="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    --username) USERNAME="$2"; shift 2 ;;
    --display-name) DISPLAY_NAME="$2"; shift 2 ;;
    -h|--help) sed -n '1,16p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

[[ -f "$ENV_FILE" ]] || { echo "缺少配置：$ENV_FILE" >&2; exit 1; }
[[ -n "$PASSWORD_FILE" ]] || { echo "必须用 --password-file 提供初始管理员密码（≥10 字符）" >&2; exit 1; }
[[ -f "$PASSWORD_FILE" ]] || { echo "密码文件不存在：$PASSWORD_FILE" >&2; exit 1; }
PERM="$(stat -c '%a' "$PASSWORD_FILE" 2>/dev/null || stat -f '%Lp' "$PASSWORD_FILE" 2>/dev/null || echo '')"
if [[ -n "$PERM" && "$PERM" != "600" && "$PERM" != "400" ]]; then
  echo "警告：密码文件权限为 ${PERM}，建议 chmod 600。" >&2
fi
PROJECT="$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)"; PROJECT="${PROJECT:-yaji}"

# 只挂载密码文件；密码不进入 compose 环境变量、不进入镜像、不写日志。
COMPOSE_ARGS=(--env-file "$ENV_FILE" -p "$PROJECT" -f "$DIR/docker-compose.yml")
if [[ -n "$OVERLAY" ]]; then COMPOSE_ARGS+=(-f "$OVERLAY"); fi
docker compose "${COMPOSE_ARGS[@]}" --profile init run --rm \
  -v "$(cd "$(dirname "$PASSWORD_FILE")" && pwd)/$(basename "$PASSWORD_FILE"):/run/yaji-admin-password:ro" \
  -e YAJI_ADMIN_PASSWORD_FILE=/run/yaji-admin-password \
  -e YAJI_ADMIN_USERNAME="$USERNAME" \
  -e YAJI_ADMIN_DISPLAY_NAME="$DISPLAY_NAME" \
  admin-init
