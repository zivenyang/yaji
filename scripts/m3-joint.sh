#!/usr/bin/env bash
# Local synthetic acceptance. All generated files and database clusters live
# under this repository. Do not load application .env files or existing DSNs.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
cloud="$root/../ai-cloud/backend"
iam="$root/../oiam"
python="$cloud/.venv/bin/python"
for cmd in pg_ctl initdb createdb openssl go rsync; do
  command -v "$cmd" >/dev/null || { echo "缺少 $cmd" >&2; exit 1; }
done
for file in "$python" "$iam/scripts/m2-certs.sh" "$iam/bin/oiamd" "$iam/bin/oiam-admin"; do
  [[ -x "$file" ]] || { echo "缺少联调程序 $file" >&2; exit 1; }
done
[[ -f "$cloud/tests/verify_yaji_joint.py" ]] || { echo '缺少并蒂莲 M3 联调夹具' >&2; exit 1; }
mkdir -p tmp
work=$(mktemp -d "$root/tmp/m3.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
(cd backend && go build -o "$work/yajid" ./cmd/yajid)
cp "$iam/bin/oiamd" "$iam/bin/oiam-admin" "$work/"
# Alembic starts a separate interpreter in the backend directory. Stage
# source files only so it cannot load a developer .env or write bytecode there.
stage="$work/ai-cloud/backend"
mkdir -p "$stage/static" "$work/ai-cloud/agent" "$work/oiam/scripts"
cp "$iam/scripts/m2-certs.sh" "$work/oiam/scripts/"
cp "$cloud/pyproject.toml" "$cloud/alembic.ini" "$stage/"
rsync -r --include='*/' --include='*.py' --exclude='*' \
  "$cloud/app" "$cloud/tests" "$cloud/alembic" "$stage/"
rsync -r --include='*/' --include='*.py' --exclude='*' \
  "$cloud/../agent/features" "$work/ai-cloud/agent/"
cloud=$stage
cd "$work"
# The peer fixture creates only temporary, socket-only PostgreSQL clusters,
# ephemeral CAs and synthetic users. Keep caches out of sibling repositories.
env -i PATH="$PATH" LC_ALL=C HOME="$work" TMPDIR="$work" M3_BIN_DIR="$work" \
  PYTHONPATH="$cloud" HYPOTHESIS_STORAGE_DIRECTORY="$work/hypothesis" \
  DATABASE_URL='sqlite+aiosqlite:///:memory:' JWT_SECRET="$(openssl rand -hex 32)" \
  "$python" -B -m pytest -p no:cacheprovider --tb=no --show-capture=no -v \
  "$cloud/tests/verify_yaji_joint.py"
