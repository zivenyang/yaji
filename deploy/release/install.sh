#!/usr/bin/env bash
# 雅集离线发行包安装：只加载/使用预载镜像，不构建、不拉取、不安装依赖。
# 不做自动 seed，不创建默认管理员；首次管理员由 admin-init.sh 显式初始化。
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
PROJECT=""
OVERLAY=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --overlay) OVERLAY="$2"; shift 2 ;;
    -h|--help) sed -n '1,18p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || { echo "缺少 docker" >&2; exit 1; }
docker compose version >/dev/null 2>&1 || { echo "缺少 Docker Compose v2" >&2; exit 1; }
[[ -f "$ENV_FILE" ]] || { echo "缺少配置：${ENV_FILE}（从 yaji.env.example 复制并填写）" >&2; exit 1; }
if grep -q 'CHANGE_ME' "$ENV_FILE"; then
  echo "配置仍包含 CHANGE_ME 占位符：$ENV_FILE" >&2
  exit 1
fi
if [[ -z "$PROJECT" ]]; then
  PROJECT="$(sed -n 's/^YAJI_COMPOSE_PROJECT=//p' "$ENV_FILE" | tail -1)"
  PROJECT="${PROJECT:-yaji}"
fi

echo "校验发行包文件摘要…"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$DIR" && sha256sum -c SHA256SUMS >/dev/null)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$DIR" && shasum -a 256 -c SHA256SUMS >/dev/null)
else
  echo "缺少 sha256sum/shasum，无法校验发行包；拒绝继续。" >&2
  exit 1
fi

echo "检查预载镜像（不联网、不构建）…"
if [[ ! -f "$DIR/images.manifest.tsv" ]]; then
  echo "缺少 images.manifest.tsv；发行包不完整。" >&2
  exit 1
fi
missing=0
while IFS=$'\t' read -r image _digest _arch _role; do
  [[ -z "$image" || "$image" == \#* ]] && continue
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    echo "缺少镜像：${image}（先 docker load -i images.tar.gz）" >&2
    missing=1
  fi
done < "$DIR/images.manifest.tsv"
[[ "$missing" -eq 0 ]] || exit 1

COMPOSE_ARGS=(--env-file "$ENV_FILE" -p "$PROJECT" -f "$DIR/docker-compose.yml")
if [[ -n "$OVERLAY" ]]; then
  [[ -f "$OVERLAY" ]] || { echo "overlay 不存在：$OVERLAY" >&2; exit 1; }
  COMPOSE_ARGS+=(-f "$OVERLAY")
fi

echo "启动雅集（project=${PROJECT}，配置=${ENV_FILE}）…"
docker compose "${COMPOSE_ARGS[@]}" up -d --pull never --no-build

echo "等待前端容器健康检查…"
for _ in $(seq 1 180); do
  state="$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo starting)"
  [[ "$state" == "healthy" ]] && break
  sleep 1
done
if [[ "$(docker inspect -f '{{.State.Health.Status}}' "${PROJECT}-frontend-1" 2>/dev/null || echo unknown)" == "healthy" ]]; then
  echo "雅集已启动。"
  echo "  Web 入口（经反向代理/TLS 暴露）：请按 YAJI_PUBLIC_ORIGIN 访问"
  if [[ -z "$OVERLAY" ]]; then
    WEB_PORT="$(sed -n 's/^YAJI_WEB_PORT=//p' "$ENV_FILE" | tail -1)"; WEB_PORT="${WEB_PORT:-18080}"
    echo "  本机直连：http://127.0.0.1:${WEB_PORT}"
  fi
  echo "  首次管理员：bash admin-init.sh --env \"$ENV_FILE\" --password-file /受控路径/admin-password"
  echo "  未自动写入开发样例，也不会自动创建账号；本地注册按 YAJI_REGISTRATION_ENABLED 生效。"
  exit 0
fi
echo "启动后健康检查失败；查看：docker compose ${COMPOSE_ARGS[*]} logs --tail=80" >&2
exit 1
