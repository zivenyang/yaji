#!/usr/bin/env bash
# Optional product pairing. All writable source trees and secrets are temporary.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
work=$(mktemp -d /tmp/yaji-m5.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
py="$root/../ai-cloud/backend/.venv/bin/python"
mkdir -p "$work"/{bin,oiam/scripts,ai-cloud}
git -C ../ai-cloud archive HEAD backend agent | tar -xf - -C "$work/ai-cloud"
cp -R ../oiam/{examples,contracts} "$work/oiam/"
cp ../oiam/scripts/m5_peers.py "$work/oiam/scripts/"
(cd ../oiam && shasum -a 256 -c contracts/m5.sha256 && python3 -IB contracts/m5/check.py)
cmp backend/internal/api/testdata/oiam-m5.json "$work/oiam/contracts/m5/vectors.json"
cmp backend/internal/api/testdata/oiam-m5.json "$work/ai-cloud/backend/tests/fixtures/m5.json"
export GOPROXY=off GOWORK=off GOTOOLCHAIN=local
(cd backend && go build -mod=vendor -o "$work/bin/" ./cmd/yajid ./cmd/yaji-admin)
(cd ../oiam && go build -mod=readonly -o "$work/bin/" ./cmd/oiamd ./cmd/oiam-admin)
cp scripts/m5_pair.py "$work/ai-cloud/backend/tests/"
cd "$work/ai-cloud/backend"
uv pip install --quiet --offline --python "$py" --target "$work/lib" -r ../agent/requirements.txt 'PyJWT>=2.10,<3'
if [[ -z "${PG_BINDIR:-}" && ! -x "$(dirname "$(command -v pg_ctl)")/postgres" && -x /opt/homebrew/opt/postgresql@14/bin/postgres ]]; then
  PG_BINDIR=/opt/homebrew/opt/postgresql@14/bin
fi
env -i PATH="${PG_BINDIR:-$(dirname "$(command -v pg_ctl)")}:$PATH" HOME="$work" TMPDIR="$work" M3_BIN_DIR="$work/bin" \
  AGENT_TEST_LIB="$work/lib" DATABASE_URL=sqlite+aiosqlite:///:memory: DATABASE_URL_SYNC=sqlite:// \
  "$py" -B -c '
import os, secrets, sys, pytest
sys.path.append(os.environ["AGENT_TEST_LIB"])
os.environ["JWT_SECRET"] = secrets.token_hex(32)
sys.exit(pytest.main(["-q","--tb=short","--show-capture=no","--disable-warnings","tests/m5_pair.py"]))
'
