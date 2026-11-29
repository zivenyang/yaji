#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ ! -f .env ]]; then
  cp .env.example .env
  echo "已从 .env.example 生成 .env（开发默认值，请勿用于生产）"
fi
make up
make seed
cd web && pnpm install --frozen-lockfile && pnpm build
cd ..
echo "构建完成。启动：make run（主站 http://127.0.0.1:8088，预览 http://localhost:8089）"
