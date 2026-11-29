#!/usr/bin/env bash
# 使用专用测试数据库和 bucket 运行后端集成测试。会 TRUNCATE 测试库，禁止指向开发/生产库。
set -euo pipefail
cd "$(dirname "$0")/../backend"

DB_URL=${YAJI_TEST_DATABASE_URL:-postgres://yaji:yaji-dev-only@127.0.0.1:55432/yaji_test?sslmode=disable}
S3_ENDPOINT=${YAJI_TEST_S3_ENDPOINT:-http://127.0.0.1:59000}
S3_BUCKET=${YAJI_TEST_S3_BUCKET:-yaji-test}
S3_ACCESS_KEY=${YAJI_TEST_S3_ACCESS_KEY:-yajiadmin}
S3_SECRET_KEY=${YAJI_TEST_S3_SECRET_KEY:-yaji-dev-secret-change-me}

# 从 DSN 解析数据库名；默认只处理本地测试库。
DB_NAME=$(python3 - "$DB_URL" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
print((u.path or '/yaji_test').lstrip('/') or 'yaji_test')
PY
)
if [[ "$DB_NAME" != *test* ]]; then
  echo "拒绝：测试数据库名必须包含 test，当前为 $DB_NAME" >&2
  exit 1
fi
BASE_URL=${DB_URL%/*}/postgres
if ! psql "$BASE_URL" -tAc "select 1 from pg_database where datname='$DB_NAME'" | grep -q 1; then
  psql "$BASE_URL" -c "create database \"$DB_NAME\"" >/dev/null
fi
docker run --rm --entrypoint mc --network yaji_default \
  -e MC_HOST_yaji="http://$S3_ACCESS_KEY:$S3_SECRET_KEY@rustfs:9000" \
  minio/mc:RELEASE.2025-08-13T08-35-41Z mb --ignore-existing "yaji/$S3_BUCKET" >/dev/null 2>&1 || true

export YAJI_TEST_DATABASE_URL="$DB_URL"
export YAJI_TEST_S3_ENDPOINT="$S3_ENDPOINT"
export YAJI_TEST_S3_BUCKET="$S3_BUCKET"
export YAJI_TEST_S3_ACCESS_KEY="$S3_ACCESS_KEY"
export YAJI_TEST_S3_SECRET_KEY="$S3_SECRET_KEY"
go test ./... -count=1 -v
