#!/usr/bin/env bash
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
ISSUER=""
SUBJECT=""
OVERLAY=""
PROJECT=""
usage() {
  cat <<'EOF'
雅集首次管理员初始化
用法 bash admin-init.sh --env yaji.env --issuer https://oiam.example --subject UUID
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
    --issuer) ISSUER="$2"; shift 2 ;;
    --subject) SUBJECT="$2"; shift 2 ;;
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
[[ -n "$ISSUER" && -n "$SUBJECT" ]] || die "请指定平台 --issuer 和 --subject"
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

"${COMPOSE[@]}" --profile init run --rm --no-deps admin-init -issuer "$ISSUER" -subject "$SUBJECT"
"${COMPOSE[@]}" --profile init run --rm --no-deps --entrypoint /app/yaji-admin admin-init status
