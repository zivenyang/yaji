#!/usr/bin/env bash
# Fresh loopback Postgres and RustFS; never read the repo .env or use its volumes.
set -euo pipefail
set +x
umask 077
repo=$(cd "$(dirname "$0")/.." && pwd)
: "${YAJI_OIAM_ISSUER:?需要隔离的 oiam issuer}" "${YAJI_AGENT_OWNER_SUBJECT:?请指定作品作者平台 UUID}" "${YAJI_AGENT_APPROVER_SUBJECT:?请指定审批人平台 UUID}"
[[ "$YAJI_AGENT_OWNER_SUBJECT" != "$YAJI_AGENT_APPROVER_SUBJECT" ]] || exit 2
root=$(mktemp -d /tmp/yaji-agent-e2e.XXXXXXXX)
suffix=$(printf '%s' "${root##*.}" | tr '[:upper:]' '[:lower:]')
pg="yaji-e2e-pg-$suffix"
s3="yaji-e2e-rustfs-$suffix"
pw=$(openssl rand -hex 20)
sw=$(openssl rand -hex 24)
trap 'docker rm -fv "$pg" "$s3" >/dev/null 2>&1 || true; printf "准备失败；服务已清理，检查专用目录 %s\n" "$root" >&2' EXIT
docker run --pull never -d --name "$pg" -e POSTGRES_USER=yaji -e POSTGRES_PASSWORD="$pw" \
  -e POSTGRES_DB=yaji_agent_regression_test -p 127.0.0.1::5432 postgres:16-alpine >/dev/null
docker run --pull never -d --name "$s3" -e RUSTFS_ACCESS_KEY=yaji-e2e -e RUSTFS_SECRET_KEY="$sw" \
  -e RUSTFS_ADDRESS=0.0.0.0:9000 -e RUSTFS_CONSOLE_ENABLE=false -p 127.0.0.1::9000 rustfs/rustfs:latest >/dev/null
pgport=$(docker port "$pg" 5432 | awk -F: '{print $NF}')
s3port=$(docker port "$s3" 9000 | awk -F: '{print $NF}')
for (( i=0; i<40; i++ )); do
  if docker exec "$pg" pg_isready -h 127.0.0.1 -q -U yaji -d yaji_agent_regression_test; then break; fi
  sleep 1
done
cat > "$root/infra.env" <<VARS
export YAJI_TEST_DATABASE_URL=postgres://yaji:$pw@127.0.0.1:$pgport/yaji_agent_regression_test?sslmode=disable
export YAJI_TEST_S3_ENDPOINT=http://127.0.0.1:$s3port
export YAJI_TEST_S3_ACCESS_KEY=yaji-e2e
export YAJI_TEST_S3_SECRET_KEY=$sw
export YAJI_TEST_S3_BUCKET=yaji-agent-regression-test
export YAJI_E2E_POSTGRES=$pg
export YAJI_E2E_RUSTFS=$s3
VARS
(cd "$repo/backend" && go build -o "$root/yaji-seed" ./cmd/yaji-seed && go build -o "$root/yaji-admin" ./cmd/yaji-admin && go build -o "$root/yajid" ./cmd/yajid)
for client in claude codex; do
  if [[ $client = claude ]]; then port=${YAJI_E2E_CLAUDE_PORT:-18421}; else port=${YAJI_E2E_CODEX_PORT:-18431}; fi
  dir="$root/$client"; mkdir -p "$dir"/{user-project,owner-project,socket}
  for role in user owner; do
    cp "$repo/backend/testdata/agent-e2e/"{input.json,expected.md} "$dir/$role-project/"
    cp "$repo/scripts/agent-e2e-transfer.py" "$dir/$role-project/transfer.py"
  done
  db="yaji_agent_${client}_test"
  docker exec "$pg" createdb -U yaji "$db"
  cat > "$dir/instance.env" <<VARS
export YAJI_DATABASE_URL=postgres://yaji:$pw@127.0.0.1:$pgport/$db?sslmode=disable
export YAJI_S3_ENDPOINT=http://127.0.0.1:$s3port
export YAJI_S3_ACCESS_KEY=yaji-e2e
export YAJI_S3_SECRET_KEY=$sw
export YAJI_S3_BUCKET=yaji-agent-$client-test
export YAJI_SESSION_SECRET=$(openssl rand -hex 24)
export YAJI_ADDR=127.0.0.1:$port
export YAJI_PUBLIC_ORIGIN=https://$client.yaji.localhost:$((port+2))
export YAJI_INTERNAL_ADDR=127.0.0.1:$((port+3))
export YAJI_PREVIEW_ADDR=127.0.0.1:$((port+1))
export YAJI_PREVIEW_BASE_URL=http://localhost:$((port+1))
export YAJI_INSTANCE_ID=yaji-agent-$client-test
export YAJI_MODE=intranet
export YAJI_PREVIEW_ENABLED=false
export YAJI_DEV_SEED=false
export YAJI_COOKIE_SECURE=true
VARS
  (cd "$dir" && source instance.env && ../yaji-seed --agent-acceptance "$client" && ../yaji-admin bootstrap -issuer "$YAJI_OIAM_ISSUER" -subject "$YAJI_AGENT_APPROVER_SUBJECT")
done
trap - EXIT
printf '专用验收目录：%s\n' "$root"
