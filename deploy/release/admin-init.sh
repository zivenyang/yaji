#!/usr/bin/env bash
# 受控首次管理员初始化。密码必须由运维从受控渠道提供，脚本不生成、不打印默认密码。
# 重复执行是幂等的：已有管理员时不会创建第二个账号（由 /app/yaji-admin bootstrap 保证）。
#
# 加固：
#   - 密码只能通过文件提供（不使用环境变量/命令行参数，避免进入 ps/日志/镜像层）；
#   - 密码文件必须是普通文件（拒绝符号链接）、权限 400/600、1–4096 字节、密码 10–200 字符；
#   - 只用只读 bind mount 把密码文件交给一次性容器，密码不进入 compose 环境变量；
#   - 执行前校验 yaji.env / compose config / 目标栈正在运行，避免误初始化到错误项目；
#   - 初始化后用只读 status 复核，确认存在管理员且不打印任何秘密。
#
# 用法：bash admin-init.sh --env yaji.env --password-file /受控路径/admin-password
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PASSWORD_FILE=""
OVERLAY=""
PROJECT=""
USERNAME="${YAJI_ADMIN_USERNAME:-admin}"
DISPLAY_NAME="${YAJI_ADMIN_DISPLAY_NAME:-雅集管理员}"

usage() {
  cat <<'EOF'
雅集首次管理员初始化
用法：bash admin-init.sh --password-file <file> [选项]
  --env <file>          配置文件（默认 <包目录>/yaji.env）
  --password-file <f>   初始管理员密码文件（必须 600/400，密码 10–200 字符）
  --username <name>     管理员用户名（默认 admin；3–32 位字母/数字/._-）
  --display-name <name> 显示名（默认“雅集管理员”）
  --project <name>      compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --overlay <file>      额外 compose override（可选）
  -h, --help            显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 1; }
warn() { printf '警告：%s\n' "$*" >&2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --password-file) PASSWORD_FILE="$2"; shift 2 ;;
    --username) USERNAME="$2"; shift 2 ;;
    --display-name) DISPLAY_NAME="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
if grep -qE '^[[:space:]]*[A-Za-z_][A-Za-z0-9_]*=.*CHANGE_ME' "$ENV_FILE"; then
  die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}（先完成 install.sh 的配置）"
fi
[[ -n "$PASSWORD_FILE" ]] || die "必须用 --password-file 提供初始管理员密码（10–200 字符）"
[[ -f "$PASSWORD_FILE" ]] || die "密码文件不存在：${PASSWORD_FILE}"
[[ ! -L "$PASSWORD_FILE" ]] || die "密码文件不能是符号链接：${PASSWORD_FILE}"
PERM="$(stat -c '%a' "$PASSWORD_FILE" 2>/dev/null || stat -f '%Lp' "$PASSWORD_FILE" 2>/dev/null || echo '')"
if [[ -n "$PERM" && "$PERM" != "600" && "$PERM" != "400" ]]; then
  die "密码文件权限为 ${PERM}；必须为 600 或 400（chmod 600 ${PASSWORD_FILE}）"
fi
SIZE="$(wc -c <"$PASSWORD_FILE" | tr -d ' ')"
(( SIZE >= 1 && SIZE <= 4096 )) || die "密码文件大小异常（${SIZE} 字节，应为 1–4096）"
NONNUL_SIZE="$(tr -d '\000' <"$PASSWORD_FILE" | wc -c | tr -d ' ')"
if [[ "$NONNUL_SIZE" != "$SIZE" ]]; then
  die "密码文件包含 NUL 字节；必须是纯文本密码"
fi
PASSWORD_RAW="$(cat "$PASSWORD_FILE")"
PASSWORD_LEN="$(printf '%s' "$PASSWORD_RAW" | LC_ALL=C wc -c | tr -d ' ')"
if [[ "$PASSWORD_LEN" -lt 10 || "$PASSWORD_LEN" -gt 200 ]]; then
  die "初始管理员密码长度必须为 10–200 个字符（按 UTF-8 字节计）"
fi

if [[ -z "$PROJECT" ]]; then
  PROJECT="$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)"
fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"

COMPOSE=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$DIR/docker-compose.yml")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || die "overlay 不存在：$OVERLAY"
  COMPOSE+=(-f "$OVERLAY")
fi
"${COMPOSE[@]}" config --quiet >/dev/null || die "docker compose config 校验失败"
for c in "${PROJECT}-postgres-1" "${PROJECT}-app-1"; do
  docker ps --format '{{.Names}}' | grep -qx "$c" || die "容器 ${c} 未运行；先执行 install.sh 启动栈"
done
PG_STATE="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${PROJECT}-postgres-1" 2>/dev/null || echo unknown)"
[[ "$PG_STATE" == "healthy" ]] || die "PostgreSQL 未健康（${PG_STATE}）；先完成 install.sh/verify-install.sh"

echo "初始化管理员（username=${USERNAME}；密码只读挂载，不回显、不落盘到容器外）…"
ABS_PW="$(cd "$(dirname "$PASSWORD_FILE")" && pwd)/$(basename "$PASSWORD_FILE")"
if ! "${COMPOSE[@]}" --profile init run --rm --no-deps \
    -v "${ABS_PW}:/run/yaji-admin-password:ro" \
    -e YAJI_ADMIN_PASSWORD_FILE=/run/yaji-admin-password \
    -e YAJI_ADMIN_USERNAME="$USERNAME" \
    -e YAJI_ADMIN_DISPLAY_NAME="$DISPLAY_NAME" \
    admin-init; then
  die "管理员初始化命令失败；未创建任何管理员时修复配置后重试（命令幂等）"
fi

echo "复核管理员状态…"
"${COMPOSE[@]}" --profile init run --rm --no-deps --entrypoint /app/yaji-admin admin-init status

echo "完成：管理员初始化命令已幂等执行。"
echo "  请立即通过受控渠道交付初始凭据，并在首次登录后按部署策略轮换。"
echo "  密码文件由运维自行销毁（例如 shred -u / rm -f）；脚本不会改动机器上的原文件。"
