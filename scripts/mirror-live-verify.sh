#!/usr/bin/env bash
# =============================================================================
# AR-4 真实镜像 proxy/sync 撤销补证（隔离栈 + 当前工作树 yaji-mirror）
#
# 目标（docs/verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md
# §2.1 / §4 AR-4）：
#   1. 用 scripts/ga-isolated-stack.sh 起独立 compose project（真实 PG + RustFS
#      + 当前工作树 yajid、公开 seed 作品/版本；随机端口/密码，禁止共享 project）；
#   2. 用当前工作树 go build ./cmd/yaji-mirror 构建镜像，文件系统缓存 + 独立端口；
#   3. 源站是真实 HTTP yajid（每个回源响应都由真实 origin 产生；前置 gate 只做
#      透明转发 + 故障注入：延迟已取得的响应、对指定路径返回 5xx、记录镜像是否
#      转发了访客凭据头）；
#   4. proxy 与 sync 分别验证：缓存公开版本字节 → allowDownload=false（源站
#      403 download_disabled）→ 镜像停止该作品字节且不回退缓存、packument 仍公开、
#      重启仍拒绝、拒绝落盘失败/缓存清理失败/迟到回源不复活、恢复后逐精确版恢复；
#      sync 另验证部分失败不刷新全量窗口；
#   5. 证据写 docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/
#      mirror-live/（命令、退出码、脱敏响应头、字节 SHA、重启前后状态），
#      不含任何凭据；SKIP/BLOCKED 不写 PASS；
#   6. 收尾 down 掉本脚本启动的隔离 project/卷并核对无残留。
#
# 用法：
#   bash scripts/mirror-live-verify.sh
#   MIRROR_LIVE_REUSE_STATE=/path/state.env bash scripts/mirror-live-verify.sh
#       # 仅开发调试：复用已存在的隔离栈（不重复 up/down，也不清理该栈）
#
# 退出码：0 全部 PASS 且清理无残留；1 存在 FAIL；2 前置 BLOCKED；3 栈/构建失败。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EVID="${MIRROR_LIVE_EVIDENCE:-$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/mirror-live}"
EVID="${EVID%/}"
REUSE_STATE="${MIRROR_LIVE_REUSE_STATE:-}"

RUNTIME="$(mktemp -d "${TMPDIR:-/tmp}/yaji-mirror-live.XXXXXX")" || { echo "FAIL 无法创建运行目录" >&2; exit 2; }
chmod 700 "$RUNTIME"
mkdir -p "$RUNTIME/bin" "$RUNTIME/pids" "$RUNTIME/caches" "$RUNTIME/stack-gate"

CMDS="$EVID/commands.log"
PRE="$RUNTIME/pre-checks.txt"
STATE_FILE=""
OWN_STACK=1
CLEANED=0
DOWN_RC=""
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)"

ts() { date -u +%Y-%m-%dT%H:%M:%SZ; }
log_cmd() { printf '[%s] %s\n' "$(ts)" "$*" >>"$CMDS"; }
pre_check() { printf '%s %s :: %s\n' "$1" "$2" "$3" >>"$PRE"; }
state_get() { sed -n "s/^$1=//p" "$STATE_FILE" 2>/dev/null | head -1; }

# 证据目录默认不覆盖：保护既有证据（原 mirror-live 对照）。显式 REPLACE=1 才移动旧目录。
if [[ -e "$EVID" ]]; then
  if [[ "${MIRROR_LIVE_EVIDENCE_REPLACE:-0}" != "1" ]]; then
    echo "FAIL 证据目录已存在，拒绝覆盖（保护既有证据）：$EVID" >&2
    echo "如需同目录重跑：MIRROR_LIVE_EVIDENCE_REPLACE=1 MIRROR_LIVE_EVIDENCE=<dir> bash scripts/mirror-live-verify.sh" >&2
    exit 2
  fi
  mv "$EVID" "$RUNTIME/evidence-previous-$(date +%s)" 2>/dev/null || true
fi
mkdir -p "$EVID"
: >"$CMDS"
: >"$PRE"
CODE_HEAD="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
CODE_DIRTY="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
CODE_BRANCH="$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
EXPECT_HEAD="${MIRROR_LIVE_EXPECT_HEAD:-}"
log_cmd "run-id=$RUN_ID script=scripts/mirror-live-verify.sh runtime=<tmp>"
log_cmd "git HEAD=$CODE_HEAD branch=$CODE_BRANCH dirtyFiles=$CODE_DIRTY"
if [[ -n "$EXPECT_HEAD" && "$CODE_HEAD" != "$EXPECT_HEAD" ]]; then
  echo "FAIL 当前 HEAD=$CODE_HEAD 与期望 $EXPECT_HEAD 不一致（拒绝产生错绑证据）" >&2
  exit 3
fi
log_cmd "baseline HEAD=$CODE_HEAD expectedHead=${EXPECT_HEAD:-未指定} branch=$CODE_BRANCH dirtyFiles=$CODE_DIRTY"

# ---------------------------------------------------------------------------
# 1) 隔离栈（PG + RustFS + 当前工作树 yajid + seed）
# ---------------------------------------------------------------------------
if [[ -n "$REUSE_STATE" ]]; then
  STATE_FILE="$REUSE_STATE"
  OWN_STACK=0
  log_cmd "DEV-REUSE state=<given>（仅调试；正式证据运行不得使用）"
  pre_check PASS STACK-UP "复用既有隔离栈（开发模式，未由本脚本启动）"
else
  log_cmd "bash scripts/ga-isolated-stack.sh up --role mirlive  (GA_OUT=<runtime>/stack-gate)"
  GA_OUT="$RUNTIME/stack-gate" bash "$ROOT/scripts/ga-isolated-stack.sh" up --role mirlive >"$RUNTIME/stack-up.log" 2>&1
  rc=$?
  log_cmd "  -> rc=$rc"
  STATE_FILE="$(sed -n 's/^STATE_FILE=//p' "$RUNTIME/stack-up.log" | tail -1)"
  if [[ $rc -ne 0 ]]; then
    pre_check FAIL STACK-UP "ga-isolated-stack.sh up rc=$rc"
  else
    pre_check PASS STACK-UP "隔离 compose project 启动完成（rc=0）"
  fi
fi

if [[ -z "${STATE_FILE:-}" || ! -f "$STATE_FILE" ]]; then
  pre_check FAIL STACK-STATE "缺少隔离栈 state 文件（栈启动失败）"
  {
    echo "# mirror-live result: BLOCKED"
    echo "stack state missing; see $RUNTIME/stack-up.log"
  } >"$EVID/result.txt"
  rm -rf "$EVID"
  echo "FAIL 隔离栈未就绪（BLOCKED），见 $RUNTIME/stack-up.log" >&2
  exit 3
fi

PROJECT="$(state_get GA_PROJECT)"
APP_PORT="$(state_get GA_APP_PORT)"
PREVIEW_PORT="$(state_get GA_PREVIEW_PORT)"
BASE_URL="$(state_get GA_BASE_URL)"
MIG_HEAD="$(state_get GA_MIGRATION_HEAD)"
MIG_COUNT="$(state_get GA_MIGRATION_COUNT)"
SEED_USERS="$(state_get GA_SEED_USERS)"
SEED_WORKS="$(state_get GA_SEED_WORKS)"
INSTANCE_ID="$(state_get GA_INSTANCE_ID)"
BASE_URL="${BASE_URL%/}"
YAJID_PID="$(state_get GA_YAJID_PID)"

SECRETS_FILE="$RUNTIME/secret-values.env"
{
  echo "GA_DEV_PASSWORD=$(state_get GA_DEV_PASSWORD)"
  echo "GA_SESSION_SECRET=$(state_get GA_SESSION_SECRET)"
  echo "GA_PG_PASSWORD=$(state_get GA_PG_PASSWORD)"
  echo "GA_S3_SECRET_KEY=$(state_get GA_S3_SECRET_KEY)"
  echo "GA_DATABASE_URL=$(state_get GA_DATABASE_URL)"
} >"$SECRETS_FILE" 2>/dev/null || true
chmod 600 "$SECRETS_FILE" 2>/dev/null || true

if [[ "$PROJECT" == "yaji" || -z "$PROJECT" ]]; then
  pre_check FAIL STACK-ISOLATION "拒绝共享 project（${PROJECT:-空}）"
else
  pre_check PASS STACK-ISOLATION "独立 compose project=${PROJECT}（非 yaji）"
fi
if [[ "$MIG_HEAD" == "17" ]]; then
  pre_check PASS STACK-MIGRATION-HEAD "迁移 head=17（count=${MIG_COUNT}）"
else
  pre_check FAIL STACK-MIGRATION-HEAD "实际 head=${MIG_HEAD:-空}，期望 17"
fi
if [[ "${SEED_WORKS:-0}" -ge 1 ]]; then
  pre_check PASS STACK-SEED "seed works=${SEED_WORKS} users=${SEED_USERS}"
else
  pre_check FAIL STACK-SEED "seed works=${SEED_WORKS:-0}"
fi

# ---------------------------------------------------------------------------
# 2) 当前工作树构建 yaji-mirror
# ---------------------------------------------------------------------------
log_cmd "cd backend && go build -o <runtime>/bin/yaji-mirror ./cmd/yaji-mirror"
( cd "$ROOT/backend" && go build -o "$RUNTIME/bin/yaji-mirror" ./cmd/yaji-mirror ) >"$RUNTIME/build-mirror.log" 2>&1
BUILD_RC=$?
MIRROR_SHA="$(shasum -a 256 "$RUNTIME/bin/yaji-mirror" 2>/dev/null | awk '{print $1}')"
GO_VERSION="$(go version 2>/dev/null || echo missing)"
log_cmd "  -> rc=$BUILD_RC mirrorBinarySha256=${MIRROR_SHA:-none}"
if [[ $BUILD_RC -eq 0 && -n "$MIRROR_SHA" ]]; then
  pre_check PASS BUILD-MIRROR "当前工作树 go build ./cmd/yaji-mirror rc=0 sha256=${MIRROR_SHA:0:16}…"
else
  pre_check FAIL BUILD-MIRROR "go build rc=$BUILD_RC（实现不可验收）"
fi

# ---------------------------------------------------------------------------
# 3) 脱敏环境信息
# ---------------------------------------------------------------------------
{
  echo "# mirror-live environment（脱敏；凭据只存在 /tmp state/cache，不进证据）"
  echo "runId=$RUN_ID"
  echo "generatedAt=$(ts)"
  echo "gitBranch=$CODE_BRANCH"
  echo "gitHead=$CODE_HEAD"
  echo "gitDirtyFiles=$CODE_DIRTY"
  echo "expectedHead=${EXPECT_HEAD:-}"
  echo "goVersion=$GO_VERSION"
  echo "dockerVersion=$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
  echo "composeVersion=$(docker compose version --short 2>/dev/null || echo missing)"
  echo "pythonVersion=$(python3 --version 2>/dev/null || echo missing)"
  echo "curlVersion=$(curl --version 2>/dev/null | head -1 || echo missing)"
  echo "stackProject=$PROJECT"
  echo "stackOwned=$OWN_STACK"
  echo "appPort=$APP_PORT"
  echo "previewPort=$PREVIEW_PORT"
  echo "migrationHead=$MIG_HEAD"
  echo "migrationCount=$MIG_COUNT"
  echo "seedUsers=$SEED_USERS"
  echo "seedWorks=$SEED_WORKS"
  echo "instanceId=$INSTANCE_ID"
  echo "mirrorBinarySha256=$MIRROR_SHA"
  echo "mirrorBuildRc=$BUILD_RC"
} >"$EVID/env.txt"
cp "$RUNTIME/build-mirror.log" "$EVID/build-mirror.log" 2>/dev/null || true

# ---------------------------------------------------------------------------
# 4) 运行验证器（脚本自带 python 主体，见文件尾部标记）
# ---------------------------------------------------------------------------
PY_MARK_LINE="$(grep -n '^# __PYTHON_BEGIN__$' "$0" | head -1 | cut -d: -f1)"
if [[ -z "$PY_MARK_LINE" ]]; then
  echo "FAIL 脚本内部缺少 python 主体标记" >&2
  exit 2
fi
tail -n +"$((PY_MARK_LINE + 1))" "$0" >"$RUNTIME/verify.py"
python3 -m py_compile "$RUNTIME/verify.py" >"$RUNTIME/py-compile.log" 2>&1
if [[ $? -ne 0 ]]; then
  echo "FAIL 验证器 python 语法错误，见 $RUNTIME/py-compile.log" >&2
  cat "$RUNTIME/py-compile.log" >&2
  exit 2
fi
log_cmd "python3 <runtime>/verify.py（真实隔离源站 + 当前工作树镜像 + 透明故障 gate）"

python3 "$RUNTIME/verify.py" "$STATE_FILE" "$EVID" "$RUNTIME" "$ROOT" "$RUNTIME/bin/yaji-mirror" 2>&1 | tee "$EVID/verifier.log"
VERIFY_RC="${PIPESTATUS[0]}"
log_cmd "python3 verify.py -> rc=$VERIFY_RC"

# ---------------------------------------------------------------------------
# 5) 清理：镜像/代理进程、本脚本启动的隔离 project/卷/网络
# ---------------------------------------------------------------------------
cleanup_evidence() {
  local out="$EVID/cleanup.txt"
  {
    echo "# 清理与残留核对（$(ts)）"
    echo "ownStack=$OWN_STACK project=$PROJECT"
  } >"$out"

  # 5.1 验证器/调试残留进程（按镜像二进制绝对路径与 pid 文件）
  local f pid pids_alive=0
  for f in "$RUNTIME"/pids/*.pid; do
    [[ -f "$f" ]] || continue
    pid="$(cat "$f" 2>/dev/null || true)"
    [[ -n "$pid" ]] || continue
    if kill -0 "$pid" 2>/dev/null; then
      kill -9 "$pid" 2>/dev/null || true
      pids_alive=$((pids_alive + 1))
    fi
  done
  local mirror_procs
  mirror_procs="$(pgrep -f "$RUNTIME/bin/yaji-mirror" 2>/dev/null | wc -l | tr -d ' ')"
  {
    echo "leftoverMirrorPidsKilled=$pids_alive"
    echo "mirrorProcessesAfterCleanup=$mirror_procs"
  } >>"$out"

  # 5.2 down 隔离栈（只 down 本脚本启动的 project）
  if [[ "$OWN_STACK" == "1" && -n "${STATE_FILE:-}" && -f "$STATE_FILE" ]] && ! grep -q '^GA_PROJECT=yaji$' "$STATE_FILE" 2>/dev/null; then
    echo "downCommand=bash scripts/ga-isolated-stack.sh down --state <state>" >>"$out"
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$STATE_FILE" >"$RUNTIME/stack-down.log" 2>&1
    DOWN_RC=$?
    echo "downRc=$DOWN_RC" >>"$out"
    tail -5 "$RUNTIME/stack-down.log" >>"$out" 2>/dev/null || true
  else
    echo "downRc=skipped（未由本脚本启动的栈）" >>"$out"
    DOWN_RC=0
  fi

  # 5.3 独立残留核对（容器/卷/网络/镜像端口）
  local c_res v_res n_res=0
  c_res="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${PROJECT}-" || true)"
  v_res="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -cE "^${PROJECT}(_|-)" || true)"
  if docker network inspect "${PROJECT}_default" >/dev/null 2>&1; then n_res=1; fi
  {
    echo "residueContainers=$c_res"
    echo "residueVolumes=$v_res"
    echo "residueNetwork=${n_res}"
  } >>"$out"
  if [[ -n "${YAJID_PID:-}" ]]; then
    if kill -0 "$YAJID_PID" 2>/dev/null; then
      echo "yajidProcessAfterDown=alive(pid=$YAJID_PID)" >>"$out"
    else
      echo "yajidProcessAfterDown=dead" >>"$out"
    fi
  fi
  # 5.4 镜像端口关闭核对（验证器记录的每个实例端口）
  if [[ -f "$RUNTIME/mirror-ports.txt" ]]; then
    local port code bad=0
    while IFS=' ' read -r port _; do
      [[ -n "$port" ]] || continue
      code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 1 "http://127.0.0.1:${port}/healthz" 2>/dev/null || true)"
      [[ "$code" == "000" || -z "$code" ]] || bad=$((bad + 1))
      echo "mirrorPort=$port afterCleanupHttp=${code:-000}" >>"$out"
    done <"$RUNTIME/mirror-ports.txt"
    echo "residueMirrorPorts=$bad" >>"$out"
  fi
  local clean=1
  [[ "${c_res:-1}" == "0" && "${v_res:-1}" == "0" && "$n_res" == "0" && "${mirror_procs:-1}" == "0" ]] || clean=0
  if [[ "$OWN_STACK" == "1" && "${DOWN_RC:-1}" != "0" ]]; then clean=0; fi
  echo "cleanupOk=$clean" >>"$out"
  CLEANED=1
}

cleanup_evidence

# ---------------------------------------------------------------------------
# 6) 证据脱敏扫描（凭据值/令牌模式；命中即 FAIL，不打印具体秘密）
# ---------------------------------------------------------------------------
python3 - "$EVID" "$SECRETS_FILE" <<'PYSCAN'
import re, sys
from pathlib import Path
evid = Path(sys.argv[1])
state_path = Path(sys.argv[2])
secret_values = []
try:
    state = {}
    for line in state_path.read_text(errors="ignore").splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            state[k] = v
    for k in ("GA_DEV_PASSWORD", "GA_SESSION_SECRET", "GA_PG_PASSWORD", "GA_S3_SECRET_KEY"):
        v = state.get(k, "")
        if len(v) >= 8:
            secret_values.append((k, v))
    # DATABASE_URL 中的口令
    m = re.search(r"postgres://[^:]+:([^@]+)@", state.get("GA_DATABASE_URL", ""))
    if m and len(m.group(1)) >= 8:
        secret_values.append(("GA_DATABASE_URL.password", m.group(1)))
except Exception:
    pass
patterns = [
    ("authorization_bearer", re.compile(r"(?i)authorization\s*:\s*bearer\s+(?!\[REDACTED\])\S+")),
    ("bearer_token_word", re.compile(r"bearer\s+(?!\[REDACTED\])[A-Za-z0-9._~+/=-]{8,}")),
    ("cookie_header", re.compile(r"(?i)cookie:\s*(?!\[REDACTED\])\S+")),
    ("refresh_token", re.compile(r"(?i)refresh_token\s*[\"':=]\s*[A-Za-z0-9._~+/=-]{6,}")),
    ("transfer_token_header", re.compile(r"(?i)x-yaji-transfer-token\s*:\s*(?!\[REDACTED\])\S+")),
    ("private_key", re.compile(r"BEGIN [A-Z ]*PRIVATE KEY")),
]
scan_ext = {".txt", ".log", ".json", ".jsonl", ".md", ".env", ".sha256", ".yaml", ".yml"}
files = [p for p in evid.rglob("*") if p.is_file() and (p.suffix in scan_ext or p.name in ("result.json", "cleanup.txt"))]
hits = []
for p in files:
    try:
        text = p.read_text(errors="ignore")
    except Exception:
        continue
    for label, rx in patterns:
        for m in rx.finditer(text):
            line = text.count("\n", 0, m.start()) + 1
            hits.append(f"{p.relative_to(evid)}:{line} pattern={label}")
    for label, val in secret_values:
        if val in text:
            line = text.count("\n", 0, text.find(val)) + 1
            hits.append(f"{p.relative_to(evid)}:{line} pattern=state_secret:{label}")
report = ["# 证据脱敏扫描", f"filesScanned={len(files)}", f"secretValuesChecked={len(secret_values)}", f"patterns={len(patterns)}", f"hits={len(hits)}"]
report += hits[:200]
(evid / "scan-secrets.txt").write_text("\n".join(report) + "\n", encoding="utf-8")
print("\n".join(report[:5]))
sys.exit(0 if not hits else 1)
PYSCAN
SCAN_RC=$?
log_cmd "证据脱敏扫描 -> rc=$SCAN_RC"

# ---------------------------------------------------------------------------
# 7) 汇总清理/扫描到 summary.md，返回总退出码
# ---------------------------------------------------------------------------
{
  echo
  echo "## 清理与残留核对"
  echo
  echo '```'
  cat "$EVID/cleanup.txt" 2>/dev/null || true
  echo '```'
  echo
  echo "## 脱敏扫描"
  echo
  echo '```'
  cat "$EVID/scan-secrets.txt" 2>/dev/null || true
  echo '```'
} >>"$EVID/summary.md" 2>/dev/null || true

CLEAN_OK=1
grep -q '^cleanupOk=1$' "$EVID/cleanup.txt" 2>/dev/null || CLEAN_OK=0
# 运行目录含隔离栈凭据/缓存（只在 /tmp），证据落盘与扫描完成后删除。
if [[ "${MIRROR_LIVE_KEEP_RUNTIME:-0}" != "1" ]]; then
  rm -rf "$RUNTIME"
fi
FINAL=0
if [[ "$VERIFY_RC" -ne 0 ]]; then FINAL=1; fi
if [[ "$SCAN_RC" -ne 0 ]]; then FINAL=1; fi
if [[ "$CLEAN_OK" -ne 1 ]]; then FINAL=1; fi
log_cmd "final verifyRc=$VERIFY_RC scanRc=$SCAN_RC cleanupOk=$CLEAN_OK exit=$FINAL"
echo
echo "== mirror-live verify: verifyRc=$VERIFY_RC scanRc=$SCAN_RC cleanupOk=$CLEAN_OK exit=$FINAL =="
if [[ "$VERIFY_RC" -eq 2 ]]; then exit 2; fi
if [[ "$VERIFY_RC" -eq 3 ]]; then exit 3; fi
exit "$FINAL"
# __PYTHON_BEGIN__
#!/usr/bin/env python3
"""AR-4 live 镜像撤销补证验证器（由 scripts/mirror-live-verify.sh 自提取运行）。

所有回源响应来自真实隔离 yajid；本地透明 gate 只做：
  - 记录镜像回源请求是否携带访客凭据头（只记布尔，不记值）；
  - 对指定路径返回 5xx（模拟部分源站故障）；
  - 在真实 origin 已返回 200 后延迟投递（模拟撤销后到达的迟到在途响应）。
"""

import hashlib
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import threading
import time
import traceback
import urllib.error
import urllib.request
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

STATE_FILE = Path(sys.argv[1])
EVID = Path(sys.argv[2])
RUNTIME = Path(sys.argv[3])
ROOT = Path(sys.argv[4])
MIRROR_BIN = Path(sys.argv[5])

TARGET_OWNER = "linjian"
TARGET_SLUG = "weekly-notes"
WORK_ID = "wk_seedweeklynotes"
PKG = "@linjian/weekly-notes"
PREFIX = "/api/registry/packages/%s/%s" % (TARGET_OWNER, TARGET_SLUG)
V1 = "v1.1.0"
V2 = "v1.2.0"
VRC = "v1.3.0-rc.1"

_DEC_MU = threading.Lock()
_COMMAND_COUNT = 0
CHECKS = []
NOTES = []
_BLOCKED = False


def iso_now():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


def read_state(path):
    out = {}
    for line in Path(path).read_text(encoding="utf-8", errors="replace").splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            out[k] = v
    return out


def log_cmd(text, rc=0, note=""):
    global _COMMAND_COUNT
    with _DEC_MU:
        _COMMAND_COUNT += 1
        line = "[%s] RUN %s -> rc=%s%s" % (iso_now(), text, rc, (" " + note) if note else "")
        with open(EVID / "commands.log", "a", encoding="utf-8") as f:
            f.write(line + "\n")


def record(entry):
    with _DEC_MU:
        CHECKS.append(entry)
    with open(EVID / "checks.txt", "a", encoding="utf-8") as f:
        f.write("%s %s :: expected=%s actual=%s\n" % (entry["status"], entry["name"], entry["expected"], entry["actual"]))
    print("%s %s :: expected=%s actual=%s" % (entry["status"], entry["name"], entry["expected"], entry["actual"]), flush=True)


def check(name, ok, expected, actual):
    record({"name": name, "status": "PASS" if ok else "FAIL", "expected": str(expected), "actual": str(actual)})


def note(name, detail):
    NOTES.append({"name": name, "detail": detail})
    with _DEC_MU:
        with open(EVID / "checks.txt", "a", encoding="utf-8") as f:
            f.write("NOTE %s :: %s\n" % (name, detail))
    print("NOTE %s :: %s" % (name, detail), flush=True)


class Blocked(Exception):
    pass


def require(name, ok, expected, actual="", fail_detail=None):
    """断言并记录 expected/actual。

    语义（评审 P1-2 修正）：
      - expected 是期望值；
      - actual 是实测值（PASS 行只显示实测值，允许为空字符串，绝不写失败提示）；
      - fail_detail 仅在失败/BLOCKED 时作为诊断信息使用。
    """
    if ok:
        check(name, True, expected, actual)
    else:
        detail = fail_detail or actual or "不满足期望"
        check(name, False, expected, detail)
        raise Blocked("%s: expected=%s actual=%s" % (name, expected, detail))


def require_mirror_start(name, m, marker="initial", expected="healthz=200"):
    """镜像启动断言：PASS 记录 healthz=200 + pid；FAIL 才记录“未就绪”诊断。"""
    ok = m.start(marker)
    pid = m.proc.pid if (ok and getattr(m, "proc", None) is not None) else None
    require(name, ok, expected, ("healthz=200 pid=%s" % pid) if ok else "",
            fail_detail="healthz 未就绪")
    return ok


def require_mirror_health(name, m, expected):
    """镜像重启后 healthz 断言：PASS 记录实测 healthz/pid，FAIL 才记录“未就绪”。"""
    ok = bool(m.waited)
    pid = m.proc.pid if (ok and getattr(m, "proc", None) is not None) else None
    require(name, ok, expected, ("healthz=200 pid=%s" % pid) if ok else "",
            fail_detail="healthz 未就绪")
    return ok


def case_dir(case):
    d = EVID / case
    d.mkdir(parents=True, exist_ok=True)
    return d


def save_json(case, name, obj):
    p = case_dir(case) / ("%s.json" % name)
    p.write_text(json.dumps(obj, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    return p


def read_json_file(path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    except Exception:
        return None


def read_decisions(cache):
    return read_json_file(Path(cache) / "distribution-decisions.json")


def read_index(cache):
    return read_json_file(Path(cache) / "index.json")


def decision_pkg(dec, pkg=PKG):
    if not dec:
        return None
    return (dec.get("packages") or {}).get(pkg)


def index_kinds_for(index, pkg=PKG):
    kinds = []
    if not index:
        return kinds
    for e in (index.get("entries") or {}).values():
        if e.get("package") == pkg:
            kinds.append(e.get("kind"))
    return sorted(kinds)


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def wait_until(fn, timeout, interval=0.5):
    start = time.time()
    last = None
    while time.time() - start < timeout:
        last = fn()
        if last:
            return True, time.time() - start
        time.sleep(interval)
    return False, time.time() - start


def sanitize_headers_text(status, headers):
    lines = ["HTTP %d" % status]
    for k in sorted(headers):
        if k.lower() in ("set-cookie",):
            lines.append("%s: [REDACTED-PRESENT]" % k)
            continue
        lines.append("%s: %s" % (k, headers[k]))
    return "\n".join(lines) + "\n"


def parse_header_file(path):
    headers = {}
    if not path.exists():
        return headers
    for line in path.read_text(encoding="utf-8", errors="replace").splitlines():
        if not line.strip() or line.startswith("HTTP/"):
            continue
        if ":" not in line:
            continue
        k, v = line.split(":", 1)
        headers[k.strip()] = v.strip()
    return headers


class ReqResult:
    def __init__(self, status, headers, body, rc, elapsed, error=None):
        self.status = status
        self.headers = headers
        self.body = body
        self.rc = rc
        self.elapsed = elapsed
        self.error = error

    def json(self):
        try:
            return json.loads(self.body.decode("utf-8", errors="replace"))
        except Exception:
            return None

    def header(self, name, default=""):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return default

    def error_code(self):
        doc = self.json()
        if isinstance(doc, dict) and isinstance(doc.get("error"), dict):
            return str(doc["error"].get("code") or "")
        return ""


SENSITIVE_HEADER_NAMES = {"authorization", "cookie", "x-yaji-transfer-token"}


def header_display(header):
    name = header.split(":", 1)[0].strip()
    if name.lower() in SENSITIVE_HEADER_NAMES:
        return "%s: [REDACTED]" % name
    return header


def curl_get(url, case, name, headers=None, timeout=60, quiet=False):
    """用 curl 发真实 HTTP 请求；保留脱敏响应头/响应体/SHA 与 curl 退出码。"""
    cd = case_dir(case)
    hdr_path = cd / ("headers-%s.txt" % name)
    body_path = cd / ("body-%s.bin" % name)
    cmd = [
        "curl", "-sS", "--max-time", str(timeout),
        "-D", str(hdr_path), "-o", str(body_path),
        "-w", "%{http_code} %{time_total}", url,
    ]
    display = "curl -sS --max-time %d -D headers-%s.txt -o body-%s.bin -w '%%{http_code} %%{time_total}' %s" % (
        timeout, name, name, url)
    for h in headers or []:
        cmd.extend(["-H", h])
        display += " -H '%s'" % header_display(h)
    started = time.time()
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout + 30)
        rc = proc.returncode
        parts = (proc.stdout or "").strip().split()
        status = int(parts[0]) if parts and parts[0].isdigit() else 0
        elapsed = float(parts[1]) if len(parts) > 1 else (time.time() - started)
        stderr = (proc.stderr or "").strip()
    except Exception as exc:  # noqa: BLE001
        rc = -1
        status = 0
        elapsed = time.time() - started
        stderr = str(exc)
    raw = body_path.read_bytes() if body_path.exists() else b""
    headers_map = parse_header_file(hdr_path)
    hdr_path.write_text(sanitize_headers_text(status, headers_map), encoding="utf-8")
    if not quiet:
        log_cmd(display, rc, "http_status=%d bytes=%d elapsed=%.3fs" % (status, len(raw), elapsed))
    return ReqResult(status, headers_map, raw, rc, elapsed, stderr)


# ---------------------------------------------------------------------------
# 透明 gate：真实 origin + 故障注入
# ---------------------------------------------------------------------------

class Gate:
    def __init__(self, origin, runtime):
        self.origin = urlsplit(origin)
        self.origin_host = self.origin.hostname
        self.origin_port = self.origin.port or (443 if self.origin.scheme == "https" else 80)
        self.origin_prefix = self.origin.path.rstrip("/")
        self.state_path = runtime / "gate-state.json"
        self.log_path = EVID / "gate" / "request-log.jsonl"
        self.log_path.parent.mkdir(parents=True, exist_ok=True)
        self.log_path.write_text("", encoding="utf-8")
        self.set_rules()
        self._log_mu = threading.Lock()
        gate = self

        class GateServer(ThreadingHTTPServer):
            daemon_threads = True
            allow_reuse_address = True

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt, *args):
                return

            def do_HEAD(self):
                self.handle_req(head=True)

            def do_GET(self):
                self.handle_req(head=False)

            def handle_req(self, head=False):
                started = time.time()
                st = gate.load_state()
                path = self.path
                fail = None
                for rule in st.get("fail", []):
                    if rule.get("path_contains") and rule["path_contains"] in path:
                        fail = rule
                        break
                delay = 0.0
                delay_rule = None
                for rule in st.get("delay", []):
                    if rule.get("path_contains") and rule["path_contains"] in path:
                        delay = float(rule.get("seconds", 0))
                        delay_rule = rule
                        break
                pri = {
                    "has_authorization": self.headers.get("Authorization") is not None,
                    "has_cookie": self.headers.get("Cookie") is not None,
                    "has_transfer_token": self.headers.get("X-Yaji-Transfer-Token") is not None,
                    "has_forwarded": self.headers.get("X-Forwarded-For") is not None,
                    "if_none_match": self.headers.get("If-None-Match"),
                }
                if fail is not None:
                    body = json.dumps({"error": {"code": "injected_gateway_failure",
                                                  "message": "gateway failure injection", "details": {}}}).encode()
                    status = int(fail.get("status", 500))
                    self.send_response(status)
                    self.send_header("Content-Type", "application/json; charset=utf-8")
                    self.send_header("Content-Length", str(len(body)))
                    self.send_header("Cache-Control", "no-store")
                    self.end_headers()
                    if not head:
                        self.wfile.write(body)
                    gate.write_log({"t": round(started, 3), "event": "request", "method": self.command,
                                    "path": path, "request": pri, "upstream": "injected", "status": status,
                                    "bytes": len(body), "delay_s": 0,
                                    "duration_s": round(time.time() - started, 3)})
                    return

                import http.client
                resp_headers = []
                body = b""
                status = 599
                conn = None
                try:
                    conn = http.client.HTTPConnection(gate.origin_host, gate.origin_port, timeout=60)
                    fwd = {}
                    for k, v in self.headers.items():
                        if k.lower() in ("accept", "accept-encoding", "if-none-match", "user-agent", "range"):
                            fwd[k] = v
                    # 故障注入：模拟 origin/CDN 忽略条件请求而返回完整 200。
                    # 仅在延迟规则显式声明时剥离 If-None-Match，用于构造“迟到的 200 字节响应”。
                    if delay_rule and delay_rule.get("strip_if_none_match"):
                        fwd.pop("If-None-Match", None)
                    conn.request(self.command, gate.origin_prefix + path, headers=fwd)
                    resp = conn.getresponse()
                    body = resp.read()
                    status = resp.status
                    resp_headers = list(resp.getheaders())
                except Exception as exc:  # noqa: BLE001
                    status = 599
                    body = json.dumps({"error": {"code": "gate_upstream_error", "message": str(exc)}}).encode()
                    resp_headers = [("Content-Type", "application/json; charset=utf-8")]
                finally:
                    if conn is not None:
                        try:
                            conn.close()
                        except Exception:
                            pass

                if delay > 0:
                    gate.write_log({"t": round(started, 3), "event": "delay_hold", "method": self.command,
                                    "path": path, "upstream_status": status, "status": status,
                                    "bytes": len(body), "delay_s": delay})
                    time.sleep(delay)

                self.send_response(status)
                seen = set()
                for k, v in resp_headers:
                    lk = k.lower()
                    if lk in ("connection", "transfer-encoding", "date", "server"):
                        continue
                    if lk in seen:
                        continue
                    seen.add(lk)
                    self.send_header(k, v)
                self.end_headers()
                if not head:
                    self.wfile.write(body)
                gate.write_log({"t": round(started, 3), "event": "request", "method": self.command,
                                "path": path, "request": pri, "upstream": "real", "status": status,
                                "bytes": len(body), "delay_s": delay,
                                "duration_s": round(time.time() - started, 3)})

        self.httpd = GateServer(("127.0.0.1", 0), Handler)
        self.port = self.httpd.server_address[1]
        self.url = "http://127.0.0.1:%d" % self.port
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()

    def set_rules(self, delay=None, fail=None):
        payload = {"delay": delay or [], "fail": fail or []}
        tmp = self.state_path.with_suffix(".tmp")
        tmp.write_text(json.dumps(payload, ensure_ascii=False), encoding="utf-8")
        os.replace(tmp, self.state_path)

    def load_state(self):
        try:
            return json.loads(self.state_path.read_text(encoding="utf-8"))
        except Exception:
            return {}

    def write_log(self, rec):
        with self._log_mu:
            with open(self.log_path, "a", encoding="utf-8") as f:
                f.write(json.dumps(rec, ensure_ascii=False, sort_keys=True) + "\n")

    def entries(self):
        out = []
        try:
            for line in self.log_path.read_text(encoding="utf-8", errors="replace").splitlines():
                line = line.strip()
                if not line:
                    continue
                try:
                    out.append(json.loads(line))
                except Exception:
                    pass
        except FileNotFoundError:
            pass
        return out

    def wait_event(self, predicate, timeout):
        start = time.time()
        while time.time() - start < timeout:
            for entry in self.entries():
                if predicate(entry):
                    return True, entry
            time.sleep(0.2)
        return False, None

    def shutdown(self):
        try:
            self.httpd.shutdown()
            self.httpd.server_close()
        except Exception:
            pass


# ---------------------------------------------------------------------------
# 镜像进程
# ---------------------------------------------------------------------------

class Mirror:
    def __init__(self, case, mode, cache_name, extra_env=None):
        self.case = case
        self.mode = mode
        self.cache = RUNTIME / "caches" / cache_name
        shutil.rmtree(self.cache, ignore_errors=True)
        self.cache.mkdir(parents=True, exist_ok=True)
        self.port = free_port()
        with open(RUNTIME / "mirror-ports.txt", "a", encoding="utf-8") as f:
            f.write("%d %s %s\n" % (self.port, case, mode))
        self.base = "http://127.0.0.1:%d" % self.port
        self.log_path = case_dir(case) / "mirror.log"
        self.proc = None
        self.extra_env = dict(extra_env or {})
        self.waited = False

    def start(self, marker=""):
        with open(self.log_path, "a", encoding="utf-8") as f:
            f.write("==== mirror start marker=%s at %s mode=%s port=%d cacheDir=%s\n" %
                    (marker, iso_now(), self.mode, self.port, self.cache))
        env = {
            "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
            "HOME": os.environ.get("HOME", str(RUNTIME)),
            "TMPDIR": os.environ.get("TMPDIR", "/tmp"),
            "YAJI_MIRROR_MODE": self.mode,
            "YAJI_MIRROR_ORIGIN": CTX["gate"].url,
            "YAJI_MIRROR_CACHE_DIR": str(self.cache),
            "YAJI_MIRROR_ADDR": "127.0.0.1:%d" % self.port,
            "YAJI_MIRROR_HTTP_TIMEOUT": "30s",
        }
        env.update(self.extra_env)
        logf = open(self.log_path, "a", encoding="utf-8")
        self.proc = subprocess.Popen([str(MIRROR_BIN)], env=env, stdout=logf, stderr=logf, cwd=str(RUNTIME))
        (RUNTIME / "pids" / ("%s-%d.pid" % (self.case, self.port))).write_text(str(self.proc.pid), encoding="utf-8")
        log_cmd("YAJI_MIRROR_MODE=%s YAJI_MIRROR_ORIGIN=<gate:%d> YAJI_MIRROR_CACHE_DIR=<runtime>/caches/%s "
                "YAJI_MIRROR_ADDR=127.0.0.1:%d %s <yaji-mirror>" %
                (self.mode, CTX["gate"].port, self.cache.name, self.port,
                 " ".join("%s=%s" % (k, v) for k, v in sorted(self.extra_env.items()))),
                0, "pid=%d" % self.proc.pid)
        ok, elapsed = wait_until(lambda: curl_get(self.base + "/healthz", self.case, "health", timeout=5, quiet=True).status == 200, 25)
        self.waited = ok
        log_cmd("curl ... %s/healthz" % self.base, 0 if ok else 1, "health=200" if ok else "health=unreachable")
        return ok

    def stop(self, marker=""):
        if self.proc is None:
            return
        if self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=10)
            except Exception:
                self.proc.kill()
                self.proc.wait(timeout=5)
        with open(self.log_path, "a", encoding="utf-8") as f:
            f.write("==== mirror stop marker=%s at %s rc=%s\n" % (marker, iso_now(), self.proc.returncode))
        log_cmd("kill <mirror pid=%d> marker=%s" % (self.proc.pid, marker), 0, "exit=%s" % self.proc.returncode)
        self.proc = None

    def restart(self, case=None):
        case = case or self.case
        self.stop("pre-restart")
        return self.start("post-restart")

    def get(self, path, name=None, headers=None, timeout=60, quiet=False):
        return curl_get(self.base + path, self.case, name or "get", headers=headers, timeout=timeout, quiet=quiet)

    def status_obj(self):
        return self.get("/api/mirror/status", "status", quiet=True).json() or {}

    def artifact_status(self, name="status"):
        r = self.get("/api/mirror/status", name)
        if r.json() is not None:
            save_json(self.case, name, r.json())
        return r


# ---------------------------------------------------------------------------
# 源站 API（登录/PATCH；只用于隔离栈 seed 账号，不打印凭据）
# ---------------------------------------------------------------------------

class OriginAPI:
    def __init__(self, base, dev_password):
        sys.path.insert(0, str(ROOT / "scripts" / "acceptance"))
        from yaji_http import Client, ApiError  # noqa: PLC0415
        self.Client = Client
        self.ApiError = ApiError
        self.base = base
        self.password = dev_password
        self.client = Client(base)

    def login(self):
        try:
            self.client.login_local(TARGET_OWNER, self.password)
            log_cmd("acceptance-api POST /api/auth/login user=%s（密码不记录）" % TARGET_OWNER, 0, "http_status=200")
            return True
        except Exception as exc:  # noqa: BLE001
            log_cmd("acceptance-api POST /api/auth/login user=%s（密码不记录）" % TARGET_OWNER, 1, "error=%s" % type(exc).__name__)
            return False

    def get_work(self):
        try:
            payload = self.client.get("/api/works/%s" % WORK_ID)
            return payload.get("work") if isinstance(payload, dict) else None
        except Exception:
            return None

    def patch_allow_download(self, allow):
        ok = True
        status = 200
        actual = None
        detail = ""
        try:
            payload = self.client.json("PATCH", "/api/works/%s" % WORK_ID, json_body={"allowDownload": bool(allow)})
            if isinstance(payload, dict) and "work" in payload:
                payload = payload["work"]
            actual = payload.get("allowDownload") if isinstance(payload, dict) else None
        except self.ApiError as exc:  # type: ignore[attr-defined]
            ok = False
            status = exc.status
            detail = exc.code
        except Exception as exc:  # noqa: BLE001
            ok = False
            status = 0
            detail = type(exc).__name__
        log_cmd("acceptance-api PATCH /api/works/%s body={\"allowDownload\":%s} user=%s" %
                (WORK_ID, "true" if allow else "false", TARGET_OWNER),
                0 if ok else 1, "http_status=%s allowDownload=%s%s" % (status, actual, (" error=" + detail) if detail else ""))
        return ok, actual, status


# ---------------------------------------------------------------------------
# 通用工具
# ---------------------------------------------------------------------------

def origin_get(path, case, name, timeout=60, quiet=False):
    return curl_get(CTX["origin"] + path, case, name, timeout=timeout, quiet=quiet)


def pkg_decisions(dec):
    return decision_pkg(dec, PKG)


def cache_index_kinds(m):
    return index_kinds_for(read_index(m.cache))


def decisions_snapshot(m, case, name):
    dec = read_decisions(m.cache)
    if dec is not None:
        save_json(case, name, dec)
    return dec


def index_snapshot(m, case, name):
    idx = read_index(m.cache)
    if idx is not None:
        save_json(case, name, idx)
    return idx


def status_snapshot(m, case, name):
    st = m.status_obj()
    save_json(case, name, st)
    return st


def versions_of(pkg_dec):
    return (pkg_dec or {}).get("versions") or {}


def version_confirmed(pkg_dec, version):
    v = versions_of(pkg_dec).get(version) or {}
    return bool(v.get("confirmed")), int(v.get("confirmedGeneration") or 0), v.get("checkedAt")


def version_checked_at(pkg_dec, version):
    return (versions_of(pkg_dec).get(version) or {}).get("checkedAt")


def count_dir_files(d):
    return sum(1 for _ in Path(d).rglob("*") if _.is_file())


CTX = {}


# ---------------------------------------------------------------------------
# 各阶段
# ---------------------------------------------------------------------------

def phase_pre():
    origin = CTX["origin"]
    api = CTX["api"]
    gate = CTX["gate"]

    login_ok = api.login()
    require("API-LOGIN", login_ok, "linjian 登录成功", "HTTP 200/会话已建立" if login_ok else "",
            fail_detail="登录失败（BLOCKED）")
    work = api.get_work()
    require("PRE-WORK-SEEDED",
            bool(work) and work.get("packageName") == PKG,
            "公开 seed 作品 %s / packageName=%s" % (WORK_ID, PKG),
            "work=%s packageName=%s" % (bool(work), (work or {}).get("packageName")))

    ok, actual, status = api.patch_allow_download(True)
    require("PRE-ALLOW-DOWNLOAD-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))

    r_pk = origin_get(PREFIX, "origin", "packument")
    require("ORIGIN-PACKUMENT-200", r_pk.status == 200, "HTTP 200", "HTTP %d" % r_pk.status)
    r_mf = origin_get("%s/%s" % (PREFIX, V1), "origin", "manifest-v1")
    require("ORIGIN-MANIFEST-V1-200", r_mf.status == 200, "HTTP 200", "HTTP %d" % r_mf.status)
    r_d1 = origin_get("%s/%s/dist" % (PREFIX, V1), "origin", "dist-v1")
    require("ORIGIN-DIST-V1-200", r_d1.status == 200, "HTTP 200", "HTTP %d" % r_d1.status)
    r_d2 = origin_get("%s/%s/dist" % (PREFIX, V2), "origin", "dist-v2")
    require("ORIGIN-DIST-V2-200", r_d2.status == 200, "HTTP 200", "HTTP %d" % r_d2.status)
    CTX["origin_sha_v1"] = sha256_bytes(r_d1.body)
    CTX["origin_sha_v2"] = sha256_bytes(r_d2.body)
    (case_dir("origin") / "byte-sha256.txt").write_text(
        "v1.1.0 dist sha256=%s size=%d\nv1.2.0 dist sha256=%s size=%d\n" %
        (CTX["origin_sha_v1"], len(r_d1.body), CTX["origin_sha_v2"], len(r_d2.body)), encoding="utf-8")
    log_cmd("shasum -a 256 <origin dist bytes>", 0,
            "v1.1.0=%s v1.2.0=%s" % (CTX["origin_sha_v1"], CTX["origin_sha_v2"]))

    # 透明 gate 确实把真实 origin 响应原样转发（同一条 packument 字节 SHA 相同）。
    g_pk = curl_get(gate.url + PREFIX, "gate", "packument")
    require("GATE-FORWARDS-REAL-ORIGIN", g_pk.status == 200 and sha256_bytes(g_pk.body) == sha256_bytes(r_pk.body),
            "gate 200 且字节与真实 origin 一致",
            "http=%d sha_equal=%s" % (g_pk.status, sha256_bytes(g_pk.body) == sha256_bytes(r_pk.body)))


def phase_proxy_basic():
    origin = CTX["origin"]
    api = CTX["api"]
    m = Mirror("proxy-basic", "proxy", "proxy-basic")
    CTX["mirrors"].append(m)
    require_mirror_start("PROXY-START", m, "initial")

    warm_pk = m.get(PREFIX, "packument")
    require("PROXY-WARM-PACKUMENT-200", warm_pk.status == 200, "HTTP 200", "HTTP %d" % warm_pk.status)
    warm_m1 = m.get("%s/%s" % (PREFIX, V1), "manifest-v1")
    require("PROXY-WARM-MANIFEST-V1-200", warm_m1.status == 200, "HTTP 200", "HTTP %d" % warm_m1.status)
    warm_d1 = m.get("%s/%s/dist" % (PREFIX, V1), "dist-v1")
    require("PROXY-WARM-DIST-V1-200-SHA", warm_d1.status == 200 and sha256_bytes(warm_d1.body) == CTX["origin_sha_v1"],
            "HTTP 200 + sha256=%s" % CTX["origin_sha_v1"],
            "HTTP %d sha=%s" % (warm_d1.status, sha256_bytes(warm_d1.body)))
    warm_d2 = m.get("%s/%s/dist" % (PREFIX, V2), "dist-v2")
    require("PROXY-WARM-DIST-V2-200-SHA", warm_d2.status == 200 and sha256_bytes(warm_d2.body) == CTX["origin_sha_v2"],
            "HTTP 200 + sha256=%s" % CTX["origin_sha_v2"],
            "HTTP %d sha=%s" % (warm_d2.status, sha256_bytes(warm_d2.body)))
    before_status = status_snapshot(m, "proxy-basic", "status-before-deny")
    index_snapshot(m, "proxy-basic", "index-warm")

    # 源站关闭下载：真实 origin 的 manifest/dist 都是 403 download_disabled，packument 仍 200。
    ok, actual, status = api.patch_allow_download(False)
    require("PROXY-SOURCE-ALLOW-FALSE", ok and actual is False, "PATCH allowDownload=false 成功",
            "http_status=%s allowDownload=%s" % (status, actual))
    src_deny = origin_get("%s/%s/dist" % (PREFIX, V1), "proxy-basic", "origin-dist-deny")
    require("PROXY-SOURCE-DIST-403-DOWNLOAD_DISABLED",
            src_deny.status == 403 and src_deny.error_code() == "download_disabled",
            "HTTP 403 error.code=download_disabled",
            "HTTP %d code=%s" % (src_deny.status, src_deny.error_code()))
    src_pk = origin_get(PREFIX, "proxy-basic", "origin-packument-still-public")
    require("PROXY-SOURCE-PACKUMENT-STILL-200", src_pk.status == 200, "HTTP 200",
            "HTTP %d" % src_pk.status)

    # TTL 窗口内的已缓存字节请求：如实记录为已知残余窗口（不计 PASS）。
    ttl_window = m.get("%s/%s/dist" % (PREFIX, V1), "dist-within-ttl")
    note("PROXY-TTL-WINDOW-RESIDUAL",
         "关闭下载后、镜像尚未观察权威拒绝前，已缓存 dist 仍返回 HTTP %d（缓存窗口残余；随后一次权威拒绝会收敛，"
         "不得据此宣称即时撤销）" % ttl_window.status)

    before = decisions_snapshot(m, "proxy-basic", "decisions-before-deny")
    # 用未缓存版本触发一次真实回源，让镜像观察到 403 download_disabled（下次权威检查）。
    trig = m.get("%s/%s/dist" % (PREFIX, VRC), "dist-fresh-version-trigger")
    require("PROXY-FRESH-VERSION-TRIGGERS-DENIAL-403",
            trig.status == 403 and trig.error_code() == "download_disabled",
            "HTTP 403 error.code=download_disabled",
            "HTTP %d code=%s" % (trig.status, trig.error_code()))

    denied = m.get("%s/%s/dist" % (PREFIX, V1), "dist-v1-after-denial")
    require("PROXY-DIST-V1-DENIED-403",
            denied.status == 403 and denied.error_code() == "download_disabled" and not denied.header("X-Yaji-Stale"),
            "HTTP 403 download_disabled，且无 X-Yaji-Stale 回退",
            "HTTP %d code=%s stale=%r" % (denied.status, denied.error_code(), denied.header("X-Yaji-Stale")))
    denied_mf = m.get("%s/%s" % (PREFIX, V1), "manifest-v1-after-denial")
    require("PROXY-MANIFEST-V1-DENIED-403",
            denied_mf.status == 403 and denied_mf.error_code() == "download_disabled",
            "HTTP 403 download_disabled", "HTTP %d code=%s" % (denied_mf.status, denied_mf.error_code()))

    idx = index_snapshot(m, "proxy-basic", "index-after-denial")
    kinds = index_kinds_for(idx)
    require("PROXY-CACHE-BYTES-PURGED",
            kinds == ["packument"], "仅保留 packument，manifest/dist/file 全部清理", "kinds=%s" % kinds)
    dec = decisions_snapshot(m, "proxy-basic", "decisions-after-denial")
    dp = pkg_decisions(dec) or {}
    bytes_ref = dp.get("bytes") or {}
    require("PROXY-DECISION-BYTES-PERSISTED",
            bytes_ref.get("scope") == "bytes" and bytes_ref.get("status") == 403 and bytes_ref.get("code") == "download_disabled",
            "distribution-decisions.json 记录 bytes/403/download_disabled",
            "scope=%s status=%s code=%s generation=%s" %
            (bytes_ref.get("scope"), bytes_ref.get("status"), bytes_ref.get("code"), bytes_ref.get("generation")))

    pk = m.get(PREFIX, "packument-after-denial")
    require("PROXY-PACKUMENT-STILL-PUBLIC",
            pk.status == 200 and (pk.json() or {}).get("package") == PKG,
            "HTTP 200 且 package=%s" % PKG,
            "HTTP %d package=%s" % (pk.status, (pk.json() or {}).get("package")))
    save_json("proxy-basic", "status-after-denial", m.status_obj())

    # 重启：拒绝已持久化，重启后仍拒绝，packument 仍可读。
    dec_before_restart = read_decisions(m.cache)
    gen_before = (pkg_decisions(dec_before_restart) or {}).get("generation")
    status_snapshot(m, "proxy-basic", "status-before-restart")
    index_snapshot(m, "proxy-basic", "index-before-restart")
    m.restart()
    require_mirror_health("PROXY-RESTART-HEALTHZ", m, "重启后 healthz=200")
    restart_dist = m.get("%s/%s/dist" % (PREFIX, V1), "dist-after-restart")
    require("PROXY-RESTART-DIST-DENIED-403",
            restart_dist.status == 403 and restart_dist.error_code() == "download_disabled" and not restart_dist.header("X-Yaji-Stale"),
            "重启后 HTTP 403 download_disabled（不得回退缓存/stale）",
            "HTTP %d code=%s stale=%r" % (restart_dist.status, restart_dist.error_code(), restart_dist.header("X-Yaji-Stale")))
    dec_after_restart = decisions_snapshot(m, "proxy-basic", "decisions-after-restart")
    gen_after = (pkg_decisions(dec_after_restart) or {}).get("generation")
    require("PROXY-RESTART-DECISION-PERSISTED",
            bool((pkg_decisions(dec_after_restart) or {}).get("bytes")) and gen_after == gen_before,
            "重启后 bytes 拒绝仍在且 generation=%s 不变" % gen_before,
            "bytes=%s generation=%s" % (bool((pkg_decisions(dec_after_restart) or {}).get("bytes")), gen_after))
    restart_pk = m.get(PREFIX, "packument-after-restart")
    require("PROXY-RESTART-PACKUMENT-200", restart_pk.status == 200, "HTTP 200", "HTTP %d" % restart_pk.status)
    status_snapshot(m, "proxy-basic", "status-after-restart")
    index_snapshot(m, "proxy-basic", "index-after-restart")

    # 恢复 allowDownload：packument 200 不足以恢复字节；逐精确版确认后才恢复。
    ok, actual, status = api.patch_allow_download(True)
    require("PROXY-RECOVERY-ALLOW-TRUE", ok and actual is True, "PATCH allowDownload=true 成功",
            "http_status=%s allowDownload=%s" % (status, actual))
    rec_pk = m.get(PREFIX, "packument-after-restore")
    require("PROXY-RECOVERY-PACKUMENT-200", rec_pk.status == 200, "HTTP 200", "HTTP %d" % rec_pk.status)
    dec_after_pk = decisions_snapshot(m, "proxy-basic", "decisions-after-packument-restore")
    still_bytes = bool((pkg_decisions(dec_after_pk) or {}).get("bytes"))
    require("PROXY-RECOVERY-PACKUMENT-DOES-NOT-RESTORE-BYTES",
            still_bytes, "仅 packument 200 后 bytes 拒绝仍在（不得批量恢复）",
            "bytesRefusalPresent=%s" % still_bytes)

    v1_mf = m.get("%s/%s" % (PREFIX, V1), "manifest-v1-recovery")
    require("PROXY-RECOVERY-V1-EXACT-MANIFEST-200", v1_mf.status == 200, "HTTP 200", "HTTP %d" % v1_mf.status)
    dec_v1 = decisions_snapshot(m, "proxy-basic", "decisions-after-v1-manifest")
    d_v1 = pkg_decisions(dec_v1) or {}
    floor = int(d_v1.get("bytesFloor") or 0)
    conf1, gen1, _ = version_confirmed(d_v1, V1)
    conf2, gen2, _ = version_confirmed(d_v1, V2)
    require("PROXY-RECOVERY-V1-CONFIRMED-ONLY",
            conf1 and gen1 > floor and (not conf2 or gen2 <= floor),
            "%s confirmedGeneration>bytesFloor(%d)，且 %s 尚未确认" % (V1, floor, V2),
            "v1(conf=%s gen=%s) v2(conf=%s gen=%s) floor=%s" % (conf1, gen1, conf2, gen2, floor))
    v1_dist = m.get("%s/%s/dist" % (PREFIX, V1), "dist-v1-recovery")
    require("PROXY-RECOVERY-V1-DIST-200-SHA",
            v1_dist.status == 200 and sha256_bytes(v1_dist.body) == CTX["origin_sha_v1"] and not v1_dist.header("X-Yaji-Stale"),
            "HTTP 200 sha256=%s" % CTX["origin_sha_v1"],
            "HTTP %d sha=%s" % (v1_dist.status, sha256_bytes(v1_dist.body)))
    v2_mf = m.get("%s/%s" % (PREFIX, V2), "manifest-v2-recovery")
    require("PROXY-RECOVERY-V2-EXACT-MANIFEST-200", v2_mf.status == 200, "HTTP 200", "HTTP %d" % v2_mf.status)
    dec_v2 = decisions_snapshot(m, "proxy-basic", "decisions-after-v2-manifest")
    d_v2 = pkg_decisions(dec_v2) or {}
    floor2 = int(d_v2.get("bytesFloor") or 0)
    conf1b, gen1b, ts1 = version_confirmed(d_v2, V1)
    conf2b, gen2b, ts2 = version_confirmed(d_v2, V2)
    require("PROXY-RECOVERY-V2-CONFIRMED",
            conf1b and gen1b > floor2 and conf2b and gen2b > floor2 and ts1 and ts2,
            "%s、%s 各自 confirmedGeneration>bytesFloor 且有逐版 checkedAt" % (V1, V2),
            "v1(gen=%s at=%s) v2(gen=%s at=%s) floor=%s" % (gen1b, ts1, gen2b, ts2, floor2))
    v2_dist = m.get("%s/%s/dist" % (PREFIX, V2), "dist-v2-recovery")
    require("PROXY-RECOVERY-V2-DIST-200-SHA",
            v2_dist.status == 200 and sha256_bytes(v2_dist.body) == CTX["origin_sha_v2"] and not v2_dist.header("X-Yaji-Stale"),
            "HTTP 200 sha256=%s" % CTX["origin_sha_v2"],
            "HTTP %d sha=%s" % (v2_dist.status, sha256_bytes(v2_dist.body)))
    save_json("proxy-basic", "status-after-recovery", m.status_obj())

    # 访客凭据不转发：镜像带 dummy 凭据头访问未缓存资源，gate 只看到布尔=false。
    cred_headers = [
        "Authorization: Bearer dummy-not-a-real-token",
        "Cookie: yaji_session=dummy-not-a-real-cookie",
        "X-Yaji-Transfer-Token: dummy-not-a-real-transfer-token",
    ]
    n_before = len(CTX["gate"].entries())
    cred_req = m.get("/api/registry/.well-known", "credential-forwarding-probe", headers=cred_headers)
    new_entries = CTX["gate"].entries()[n_before:]
    probe_entries = [e for e in new_entries if e.get("path") == "/api/registry/.well-known"]
    leaked = [e for e in probe_entries
              if (e.get("request") or {}).get("has_authorization") or (e.get("request") or {}).get("has_cookie")
              or (e.get("request") or {}).get("has_transfer_token")]
    require("PROXY-NO-CREDENTIAL-FORWARDING",
            cred_req.status == 200 and len(probe_entries) >= 1 and not leaked,
            "镜像回源请求不带访客 authorization/cookie/transfer-token",
            "mirrorHttp=%d gateProbeRequests=%d leaked=%d" % (cred_req.status, len(probe_entries), len(leaked)))
    m.stop("phase-done")


def phase_persist_fail():
    api = CTX["api"]
    ok, actual, status = api.patch_allow_download(True)
    require("PF-PRE-ALLOW-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))
    m = Mirror("proxy-persist-fail", "proxy", "proxy-persist-fail")
    CTX["mirrors"].append(m)
    require_mirror_start("PF-START", m, "initial")
    for path, name in ((PREFIX, "packument"), ("%s/%s" % (PREFIX, V1), "manifest-v1"),
                       ("%s/%s/dist" % (PREFIX, V1), "dist-v1")):
        r = m.get(path, name)
        require("PF-WARM-" + name.upper(), r.status == 200, "HTTP 200", "HTTP %d" % r.status)

    # 注入“判定落盘失败”：用目录占住 distribution-decisions.json，原子 rename 必失败；
    # index.json 仍可写，因此缓存清理可成功 —— 与单测的 persistDecisions 注入对应。
    decision_path = m.cache / "distribution-decisions.json"
    if decision_path.exists():
        decision_path.rename(m.cache / "distribution-decisions.json.preserved-before-fault")
    decision_path.mkdir()
    require("PF-PRECONDITION-DECISION-PATH-BLOCKED",
            decision_path.is_dir(), "distribution-decisions.json 被目录占位（写入必失败）",
            "isDir=%s" % decision_path.is_dir())

    ok, actual, status = api.patch_allow_download(False)
    require("PF-SOURCE-ALLOW-FALSE", ok and actual is False, "allowDownload=false",
            "http_status=%s allowDownload=%s" % (status, actual))
    trig = m.get("%s/%s/dist" % (PREFIX, VRC), "dist-fresh-version-trigger")
    require("PF-DENIAL-OBSERVED-403",
            trig.status == 403 and trig.error_code() == "download_disabled",
            "HTTP 403 download_disabled", "HTTP %d code=%s" % (trig.status, trig.error_code()))
    log_text = (case_dir("proxy-persist-fail") / "mirror.log").read_text(encoding="utf-8", errors="replace")
    require("PF-PERSIST-FAILURE-LOGGED",
            ("持久化镜像分发判定失败" in log_text) and ("拒绝未能持久化" in log_text),
            "镜像日志出现判定落盘失败且拒绝仍在内存生效",
            "persistFailureLogged=%s inMemoryRefusalLogged=%s" %
            ("持久化镜像分发判定失败" in log_text, "拒绝未能持久化" in log_text))
    inproc = m.get("%s/%s/dist" % (PREFIX, V1), "dist-cached-in-process")
    require("PF-INPROCESS-CACHED-DIST-DENIED-403",
            inproc.status == 403 and inproc.error_code() == "download_disabled" and not inproc.header("X-Yaji-Stale"),
            "落盘失败但拒绝在内存生效：HTTP 403 download_disabled",
            "HTTP %d code=%s stale=%r" % (inproc.status, inproc.error_code(), inproc.header("X-Yaji-Stale")))
    kinds = cache_index_kinds(m)
    require("PF-CACHE-BYTES-PURGED",
            kinds == ["packument"], "清理仍成功：仅 packument 保留", "kinds=%s" % kinds)
    phase_started = iso_now()

    # 重启：判定未落盘 → 必须重新权威确认（真实 origin 仍 403），不能服务旧字节。
    status_snapshot(m, "proxy-persist-fail", "status-before-restart")
    decisions_snapshot(m, "proxy-persist-fail", "decisions-before-restart")
    m.stop("pre-restart")
    decision_path.rmdir()
    if (m.cache / "distribution-decisions.json.preserved-before-fault").exists():
        (m.cache / "distribution-decisions.json.preserved-before-fault").rename(
            m.cache / "distribution-decisions.json.preserved-before-fault")
    require_mirror_start("PF-RESTART", m, "post-restart", "重启后 healthz=200")
    after = m.get("%s/%s/dist" % (PREFIX, V1), "dist-after-restart")
    require("PF-RESTART-DIST-DENIED-403",
            after.status == 403 and after.error_code() == "download_disabled" and not after.header("X-Yaji-Stale"),
            "重启后重新权威确认 → HTTP 403 download_disabled（不得服务未复核旧字节）",
            "HTTP %d code=%s stale=%r" % (after.status, after.error_code(), after.header("X-Yaji-Stale")))
    dec = read_decisions(m.cache)
    recref = ((pkg_decisions(dec) or {}).get("bytes")) or {}
    observed = str(recref.get("observedAt") or "")
    require("PF-RESTART-DECISION-REVALIDATED",
            bool(recref) and observed >= phase_started,
            "重启后重新回源并落盘新的 bytes 拒绝（observedAt>=%s）" % phase_started,
            "bytesPresent=%s observedAt=%s" % (bool(recref), observed))
    pk = m.get(PREFIX, "packument-after-restart")
    require("PF-RESTART-PACKUMENT-200", pk.status == 200, "HTTP 200", "HTTP %d" % pk.status)
    decisions_snapshot(m, "proxy-persist-fail", "decisions-after-restart")
    status_snapshot(m, "proxy-persist-fail", "status-after-restart")
    index_snapshot(m, "proxy-persist-fail", "index-after-restart")
    m.stop("phase-done")
    api.patch_allow_download(True)


def phase_cleanup_fail():
    api = CTX["api"]
    ok, actual, status = api.patch_allow_download(True)
    require("CF-PRE-ALLOW-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))
    m = Mirror("proxy-cleanup-fail", "proxy", "proxy-cleanup-fail")
    CTX["mirrors"].append(m)
    require_mirror_start("CF-START", m, "initial")
    for path, name in ((PREFIX, "packument"), ("%s/%s" % (PREFIX, V1), "manifest-v1"),
                       ("%s/%s/dist" % (PREFIX, V1), "dist-v1")):
        r = m.get(path, name)
        require("CF-WARM-" + name.upper(), r.status == 200, "HTTP 200", "HTTP %d" % r.status)

    backup_dir = RUNTIME / "artifacts" / "cleanup-fail-backup"
    shutil.rmtree(backup_dir, ignore_errors=True)
    backup_dir.mkdir(parents=True)
    shutil.copy2(m.cache / "index.json", backup_dir / "index.json")
    shutil.copytree(m.cache / "objects", backup_dir / "objects")
    decisions_before = read_decisions(m.cache)

    # 注入“缓存清理失败”：用目录占住 index.json，原子替换必失败；decisions 仍可写。
    index_path = m.cache / "index.json"
    index_path.rename(m.cache / "index.json.moved-before-fault")
    index_path.mkdir()
    require("CF-PRECONDITION-INDEX-BLOCKED", index_path.is_dir(),
            "index.json 被目录占位（清理/索引落盘必失败）", "isDir=%s" % index_path.is_dir())

    ok, actual, status = api.patch_allow_download(False)
    require("CF-SOURCE-ALLOW-FALSE", ok and actual is False, "allowDownload=false",
            "http_status=%s allowDownload=%s" % (status, actual))
    trig = m.get("%s/%s/dist" % (PREFIX, VRC), "dist-fresh-version-trigger")
    require("CF-DENIAL-OBSERVED-403",
            trig.status == 403 and trig.error_code() == "download_disabled",
            "HTTP 403 download_disabled", "HTTP %d code=%s" % (trig.status, trig.error_code()))
    time.sleep(0.5)
    log_text = (case_dir("proxy-cleanup-fail") / "mirror.log").read_text(encoding="utf-8", errors="replace")
    require("CF-CLEANUP-FAILURE-LOGGED",
            "清理作品字节缓存失败，分发拒绝保持生效" in log_text,
            "镜像日志出现清理失败但拒绝保持生效",
            "cleanupFailureLogged=%s" % ("清理作品字节缓存失败，分发拒绝保持生效" in log_text))
    dec = read_decisions(m.cache)
    bytes_ref = ((pkg_decisions(dec) or {}).get("bytes")) or {}
    require("CF-DECISION-PERSISTED",
            bytes_ref.get("scope") == "bytes" and bytes_ref.get("code") == "download_disabled",
            "清理失败但 bytes 拒绝已落盘", "scope=%s code=%s" % (bytes_ref.get("scope"), bytes_ref.get("code")))
    inproc = m.get("%s/%s/dist" % (PREFIX, V1), "dist-cached-in-process")
    require("CF-INPROCESS-CACHED-DIST-DENIED-403",
            inproc.status == 403 and inproc.error_code() == "download_disabled",
            "进程内 HTTP 403 download_disabled（不回退旧字节）",
            "HTTP %d code=%s" % (inproc.status, inproc.error_code()))

    # 停止后恢复“未清理的旧缓存”（旧 index + 旧 objects），重启验证持久化拒绝优先于缓存。
    status_snapshot(m, "proxy-cleanup-fail", "status-before-restart")
    m.stop("pre-restart")
    index_path.rmdir()
    (m.cache / "index.json.moved-before-fault").rename(m.cache / "index.json")
    shutil.rmtree(m.cache / "objects", ignore_errors=True)
    shutil.copytree(backup_dir / "objects", m.cache / "objects")
    restored_index = read_index(m.cache)
    restored_kinds = index_kinds_for(restored_index)
    require("CF-OLD-CACHE-RESTORED",
            "dist" in restored_kinds and "manifest" in restored_kinds,
            "重启前旧 index/objects 恢复（模拟清理失败后旧字节仍在）", "kinds=%s" % restored_kinds)
    require_mirror_start("CF-RESTART", m, "post-restart", "重启后 healthz=200")
    after = m.get("%s/%s/dist" % (PREFIX, V1), "dist-after-restart")
    require("CF-RESTART-DIST-DENIED-403",
            after.status == 403 and after.error_code() == "download_disabled" and not after.header("X-Yaji-Stale"),
            "重启后持久化拒绝先于缓存：HTTP 403 download_disabled，无 stale",
            "HTTP %d code=%s stale=%r" % (after.status, after.error_code(), after.header("X-Yaji-Stale")))
    pk = m.get(PREFIX, "packument-after-restart")
    require("CF-RESTART-PACKUMENT-200", pk.status == 200, "HTTP 200", "HTTP %d" % pk.status)
    decisions_snapshot(m, "proxy-cleanup-fail", "decisions-after-restart")
    status_snapshot(m, "proxy-cleanup-fail", "status-after-restart")
    index_snapshot(m, "proxy-cleanup-fail", "index-after-restart")
    m.stop("phase-done")
    api.patch_allow_download(True)


def phase_late_flight():
    api = CTX["api"]
    ok, actual, status = api.patch_allow_download(True)
    require("LF-PRE-ALLOW-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))
    m = Mirror("proxy-late", "proxy", "proxy-late")
    CTX["mirrors"].append(m)
    require_mirror_start("LF-START", m, "initial")
    warm_pk = m.get(PREFIX, "packument")
    warm_mf = m.get("%s/%s" % (PREFIX, V1), "manifest-v1")
    warm_d = m.get("%s/%s/dist" % (PREFIX, V1), "dist-v1")
    require("LF-WARM-DIST-V1-200-SHA",
            warm_pk.status == 200 and warm_mf.status == 200 and warm_d.status == 200
            and sha256_bytes(warm_d.body) == CTX["origin_sha_v1"],
            "warm 200 且 sha256=%s" % CTX["origin_sha_v1"],
            "pk=%d mf=%d dist=%d sha=%s" % (warm_pk.status, warm_mf.status, warm_d.status,
                                            sha256_bytes(warm_d.body)))

    # 等过 packument(30s)/manifest(60s)/dist(60s) TTL，使下一次 dist 请求必须回源重验。
    ttl_wait = 62.0
    time.sleep(ttl_wait)
    require("LF-TTL-EXPIRED", ttl_wait >= 61.0, "等待 >=61s 使镜像 TTL 过期", "elapsed=%.1fs" % ttl_wait)
    log_cmd("sleep %.0f  # 等镜像 packument/manifest/dist TTL 过期" % ttl_wait, 0)

    gate = CTX["gate"]
    gate.set_rules(delay=[{"path_contains": "/%s/dist" % V1, "seconds": 6, "strip_if_none_match": True}])
    log_cmd("gate: 对 %s/%s/dist 去掉条件头并延迟 6s 投递真实 origin 的 200 字节响应"
            "（模拟 origin/CDN 忽略 If-None-Match 的迟到在途响应）" % (PREFIX, V1), 0)
    holder = {}

    def bg_late():
        holder["r"] = m.get("%s/%s/dist" % (PREFIX, V1), "dist-late-inflight", timeout=60)

    th = threading.Thread(target=bg_late, daemon=True)
    launched = time.time()
    th.start()
    ok, held = gate.wait_event(
        lambda e: e.get("event") == "delay_hold" and e.get("path") == "%s/%s/dist" % (PREFIX, V1), timeout=30)
    require("LF-LATE-RESPONSE-HELD",
            ok and (held or {}).get("upstream_status") == 200,
            "真实 origin 的 200 被 gate 捕获后延迟投递",
            "held=%s upstreamStatus=%s" % (ok, (held or {}).get("upstream_status")))

    ok, actual, status = api.patch_allow_download(False)
    require("LF-SOURCE-DENIED-BEFORE-LATE-DELIVERY", ok and actual is False,
            "迟到响应投递前源站已关闭下载", "http_status=%s allowDownload=%s" % (status, actual))
    src_deny = origin_get("%s/%s/dist" % (PREFIX, V1), "proxy-late", "origin-dist-deny")
    require("LF-SOURCE-DIST-403-DOWNLOAD_DISABLED",
            src_deny.status == 403 and src_deny.error_code() == "download_disabled",
            "HTTP 403 download_disabled", "HTTP %d code=%s" % (src_deny.status, src_deny.error_code()))
    trig = m.get("%s/%s/dist" % (PREFIX, VRC), "dist-fresh-version-trigger")
    require("LF-DENIAL-OBSERVED-403",
            trig.status == 403 and trig.error_code() == "download_disabled",
            "新权威拒绝已记录：HTTP 403 download_disabled",
            "HTTP %d code=%s" % (trig.status, trig.error_code()))

    th.join(timeout=60)
    r_late = holder.get("r")
    require("LF-LATE-FLIGHT-FINAL-403",
            r_late is not None and r_late.status == 403 and r_late.error_code() == "download_disabled",
            "迟到在途请求最终 HTTP 403 download_disabled（迟到 200 被丢弃/重取）",
            "finalStatus=%s code=%s elapsed=%.1fs" %
            (getattr(r_late, "status", None), getattr(r_late, "error_code", lambda: "")() if r_late else "",
             time.time() - launched))
    holds = [e for e in gate.entries()
             if e.get("event") == "delay_hold" and e.get("path") == "%s/%s/dist" % (PREFIX, V1)]
    upstream_statuses = [e.get("upstream_status") for e in holds]
    kinds = cache_index_kinds(m)
    gate.set_rules()
    require("LF-LATE-200-DID-NOT-RESURRECT",
            upstream_statuses[:1] == [200] and 403 in upstream_statuses
            and kinds == ["packument"],
            "gate 观察到迟到 200 被拒后重取 403；缓存无 dist/manifest 复活",
            "holdStatuses=%s cacheKinds=%s" % (upstream_statuses, kinds))
    post = m.get("%s/%s/dist" % (PREFIX, V1), "dist-post-late")
    require("LF-POST-DIST-DENIED-403",
            post.status == 403 and post.error_code() == "download_disabled" and not post.header("X-Yaji-Stale"),
            "迟到响应之后 HTTP 403 download_disabled（无回退）",
            "HTTP %d code=%s stale=%r" % (post.status, post.error_code(), post.header("X-Yaji-Stale")))
    decisions_snapshot(m, "proxy-late", "decisions-after-late")
    save_json("proxy-late", "status-after-late", m.status_obj())
    m.stop("phase-done")
    api.patch_allow_download(True)


def phase_sync():
    api = CTX["api"]
    ok, actual, status = api.patch_allow_download(True)
    require("SYNC-PRE-ALLOW-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))
    m = Mirror("sync-main", "sync", "sync-main", extra_env={"YAJI_MIRROR_SYNC_INTERVAL": "3s"})
    CTX["mirrors"].append(m)
    require_mirror_start("SYNC-START", m, "initial")

    ok, elapsed = wait_until(lambda: bool(m.status_obj().get("lastSyncAt")) and m.status_obj().get("healthy") is True, 180)
    st0 = status_snapshot(m, "sync-main", "status-initial")
    require("SYNC-INITIAL-COMPLETE",
            ok and bool(st0.get("lastSyncAt")),
            "首轮同步完成（lastSyncAt 非空、healthy=true）",
            "lastSyncAt=%s healthy=%s packuments=%s" % (st0.get("lastSyncAt"), st0.get("healthy"), st0.get("packuments")))
    init_d = m.get("%s/%s/dist" % (PREFIX, V1), "dist-initial")
    require("SYNC-INITIAL-DIST-V1-200-SHA",
            init_d.status == 200 and sha256_bytes(init_d.body) == CTX["origin_sha_v1"],
            "HTTP 200 sha256=%s" % CTX["origin_sha_v1"],
            "HTTP %d sha=%s" % (init_d.status, sha256_bytes(init_d.body)))
    init_mf = m.get("%s/%s" % (PREFIX, V1), "manifest-initial")
    require("SYNC-INITIAL-MANIFEST-200", init_mf.status == 200, "HTTP 200", "HTTP %d" % init_mf.status)
    init_pk = m.get(PREFIX, "packument-initial")
    require("SYNC-INITIAL-PACKUMENT-200", init_pk.status == 200, "HTTP 200", "HTTP %d" % init_pk.status)

    # 源站关闭下载：下一轮同步观察到 403 download_disabled，字节停止，packument 保留。
    ok, actual, status = api.patch_allow_download(False)
    require("SYNC-SOURCE-ALLOW-FALSE", ok and actual is False, "allowDownload=false",
            "http_status=%s allowDownload=%s" % (status, actual))
    ok, elapsed = wait_until(
        lambda: m.get("%s/%s/dist" % (PREFIX, V1), "poll-dist-denied", quiet=True).status == 403, 90)
    log_cmd("poll mirror dist until 403（同步轮次观察拒绝）-> %s" % ("403" if ok else "timeout"), 0,
            "elapsed=%.1fs" % elapsed)
    require("SYNC-DENIAL-ROUND-OBSERVED", ok, "≤90s 内同步轮次观察到源站拒绝并停止字节", "elapsed=%.1fs" % elapsed)
    denied = m.get("%s/%s/dist" % (PREFIX, V1), "dist-denied")
    require("SYNC-DIST-DENIED-403",
            denied.status == 403 and denied.error_code() == "download_disabled" and not denied.header("X-Yaji-Stale"),
            "HTTP 403 download_disabled（offline 缓存不得回退）",
            "HTTP %d code=%s stale=%r" % (denied.status, denied.error_code(), denied.header("X-Yaji-Stale")))
    denied_mf = m.get("%s/%s" % (PREFIX, V1), "manifest-denied")
    require("SYNC-MANIFEST-DENIED-403",
            denied_mf.status == 403 and denied_mf.error_code() == "download_disabled",
            "HTTP 403 download_disabled", "HTTP %d code=%s" % (denied_mf.status, denied_mf.error_code()))
    denied_pk = m.get(PREFIX, "packument-still-public")
    require("SYNC-PACKUMENT-STILL-200", denied_pk.status == 200, "HTTP 200", "HTTP %d" % denied_pk.status)
    idx = index_snapshot(m, "sync-main", "index-after-denial")
    kinds = index_kinds_for(idx)
    require("SYNC-CACHE-BYTES-PURGED", kinds == ["packument"], "仅 packument 保留", "kinds=%s" % kinds)
    dec = decisions_snapshot(m, "sync-main", "decisions-after-denial")
    bytes_ref = ((pkg_decisions(dec) or {}).get("bytes")) or {}
    require("SYNC-DECISION-BYTES-PERSISTED",
            bytes_ref.get("scope") == "bytes" and bytes_ref.get("code") == "download_disabled",
            "distribution-decisions.json 记录 bytes/download_disabled",
            "scope=%s code=%s" % (bytes_ref.get("scope"), bytes_ref.get("code")))

    # 重启 sync 镜像：持久化拒绝仍生效（启动同步再复核），packument 仍公开。
    gen_before = (pkg_decisions(dec) or {}).get("generation")
    status_snapshot(m, "sync-main", "status-before-restart")
    index_snapshot(m, "sync-main", "index-before-restart")
    m.restart()
    require_mirror_health("SYNC-RESTART-HEALTHZ", m, "重启后 healthz=200")
    restart_d = m.get("%s/%s/dist" % (PREFIX, V1), "dist-after-restart")
    require("SYNC-RESTART-DIST-DENIED-403",
            restart_d.status == 403 and restart_d.error_code() == "download_disabled" and not restart_d.header("X-Yaji-Stale"),
            "重启后 HTTP 403 download_disabled（持久化拒绝，不回退缓存）",
            "HTTP %d code=%s stale=%r" % (restart_d.status, restart_d.error_code(), restart_d.header("X-Yaji-Stale")))
    restart_pk = m.get(PREFIX, "packument-after-restart")
    require("SYNC-RESTART-PACKUMENT-200", restart_pk.status == 200, "HTTP 200", "HTTP %d" % restart_pk.status)
    status_snapshot(m, "sync-main", "status-after-restart")
    index_snapshot(m, "sync-main", "index-after-restart")
    dec_r = decisions_snapshot(m, "sync-main", "decisions-after-restart")
    require("SYNC-RESTART-DECISION-PERSISTED",
            bool((decision_pkg(dec_r) or {}).get("bytes")) and (decision_pkg(dec_r) or {}).get("generation") == gen_before,
            "重启后 bytes 拒绝仍在且 generation=%s 不变" % gen_before,
            "bytes=%s generation=%s" % (bool((decision_pkg(dec_r) or {}).get("bytes")),
                                        (decision_pkg(dec_r) or {}).get("generation")))

    # 恢复 allowDownload：sync 轮次逐版条件 manifest 复核后恢复字节。
    ok, actual, status = api.patch_allow_download(True)
    require("SYNC-RECOVERY-ALLOW-TRUE", ok and actual is True, "allowDownload=true",
            "http_status=%s allowDownload=%s" % (status, actual))
    ok, elapsed = wait_until(
        lambda: m.get("%s/%s/dist" % (PREFIX, V1), "poll-dist-recovered", quiet=True).status == 200, 90)
    log_cmd("poll mirror dist until 200（恢复同步轮次）-> %s" % ("200" if ok else "timeout"), 0,
            "elapsed=%.1fs" % elapsed)
    rec_d = m.get("%s/%s/dist" % (PREFIX, V1), "dist-recovered")
    require("SYNC-RECOVERY-DIST-200-SHA",
            ok and rec_d.status == 200 and sha256_bytes(rec_d.body) == CTX["origin_sha_v1"] and not rec_d.header("X-Yaji-Stale"),
            "HTTP 200 sha256=%s" % CTX["origin_sha_v1"],
            "HTTP %d sha=%s stale=%r" % (rec_d.status, sha256_bytes(rec_d.body), rec_d.header("X-Yaji-Stale")))
    dec_rec = decisions_snapshot(m, "sync-main", "decisions-after-recovery")
    drec = decision_pkg(dec_rec) or {}
    floor = int(drec.get("bytesFloor") or 0)
    v1c, v1g, v1t = version_confirmed(drec, V1)
    v2c, v2g, v2t = version_confirmed(drec, V2)
    require("SYNC-RECOVERY-PER-VERSION-CONFIRMED",
            v1c and v1g > floor and v2c and v2g > floor and v1t and v2t,
            "逐版权威 manifest 允许：v1.1.0/v1.2.0 confirmedGeneration>bytesFloor",
            "v1(conf=%s gen=%s at=%s) v2(conf=%s gen=%s at=%s) floor=%s" %
            (v1c, v1g, v1t, v2c, v2g, v2t, floor))
    status_snapshot(m, "sync-main", "status-after-recovery")

    # 部分失败：只让 v1.1.0 manifest 回源 500。部分成功不得刷新全量窗口/按版本进度。
    d_before_partial = read_decisions(m.cache)
    checked_before = version_checked_at(decision_pkg(d_before_partial) or {}, V1)
    st_before = m.status_obj()
    gate = CTX["gate"]
    gate.set_rules(fail=[{"path_contains": "%s/%s" % (PREFIX, V1), "status": 500}])
    log_cmd("gate: 对 %s/%s 返回 500（模拟部分源站故障）" % (PREFIX, V1), 0)
    ok, elapsed = wait_until(lambda: bool(m.status_obj().get("lastError")), 60)
    st_err = m.status_obj()
    save_json("sync-main", "status-partial-error", st_err)
    require("SYNC-PARTIAL-ERROR-OBSERVED", ok and bool(st_err.get("lastError")),
            "一轮同步出现部分失败（lastError 非空）",
            "lastError=%r elapsed=%.1fs" % (st_err.get("lastError", "")[:160], elapsed))
    require("SYNC-PARTIAL-HEALTHY-FALSE", st_err.get("healthy") is False, "healthy=false",
            "healthy=%s" % st_err.get("healthy"))
    # 再等一个同步间隔，确认失败轮次持续不推进全量窗口。
    time.sleep(4.0)
    st_err2 = m.status_obj()
    save_json("sync-main", "status-partial-error-2", st_err2)
    require("SYNC-PARTIAL-WINDOW-NOT-ADVANCED",
            bool(st_err2.get("lastError")) and st_err2.get("lastSyncAt") == st_err.get("lastSyncAt"),
            "部分失败轮次不刷新 lastSyncAt（%s 保持不变）" % st_err.get("lastSyncAt"),
            "lastSyncAt=%s -> %s lastErrorPreserved=%s" %
            (st_err.get("lastSyncAt"), st_err2.get("lastSyncAt"), bool(st_err2.get("lastError"))))
    dec_partial = decisions_snapshot(m, "sync-main", "decisions-partial-error")
    checked_after = version_checked_at(decision_pkg(dec_partial) or {}, V1)
    require("SYNC-PARTIAL-VERSION-PROGRESS-NOT-REFRESHED",
            checked_before is not None and checked_after == checked_before,
            "失败版本 %s 的按版本权威检查时间不刷新" % V1,
            "checkedAt=%s -> %s" % (checked_before, checked_after))
    stale_read = m.get("%s/%s/dist" % (PREFIX, V1), "dist-partial-stale")
    require("SYNC-PARTIAL-STALE-READ-MARKED",
            stale_read.status == 200 and stale_read.header("X-Yaji-Stale") == "1",
            "已缓存字节可按离线规则读取但标记 X-Yaji-Stale: 1",
            "HTTP %d stale=%r" % (stale_read.status, stale_read.header("X-Yaji-Stale")))

    # 清除故障：下一轮全量成功才推进窗口并清除 stale。
    gate.set_rules()
    log_cmd("gate: 清除 500 注入", 0)
    ok, elapsed = wait_until(
        lambda: (not m.status_obj().get("lastError")) and m.status_obj().get("lastSyncAt") != st_err.get("lastSyncAt"), 90)
    st_rec = m.status_obj()
    save_json("sync-main", "status-after-partial-recovered", st_rec)
    require("SYNC-PARTIAL-RECOVERED",
            ok and not st_rec.get("lastError") and st_rec.get("lastSyncAt") != st_err.get("lastSyncAt") and st_rec.get("healthy") is True,
            "故障清除后下一轮成功，lastSyncAt 推进且 healthy=true",
            "lastSyncAt=%s lastError=%r healthy=%s" %
            (st_rec.get("lastSyncAt"), st_rec.get("lastError", "")[:120], st_rec.get("healthy")))
    ok_read = m.get("%s/%s/dist" % (PREFIX, V1), "dist-partial-recovered")
    require("SYNC-PARTIAL-STALE-CLEARED",
            ok_read.status == 200 and not ok_read.header("X-Yaji-Stale"),
            "恢复后缓存字节不再带 stale 标记", "HTTP %d stale=%r" % (ok_read.status, ok_read.header("X-Yaji-Stale")))
    m.stop("phase-done")
    api.patch_allow_download(True)


# ---------------------------------------------------------------------------
# 汇总/落盘
# ---------------------------------------------------------------------------

def read_pre_checks():
    out = []
    try:
        for line in Path(RUNTIME / "pre-checks.txt").read_text(encoding="utf-8").splitlines():
            m = re.match(r"^(PASS|FAIL|BLOCKED|NOTE) ([^:]+) :: (.*)$", line)
            if m:
                out.append({"name": m.group(2).strip(), "status": m.group(1),
                            "expected": "", "actual": m.group(3)})
    except FileNotFoundError:
        pass
    return out


def finalize(exit_code):
    pre = read_pre_checks()
    all_checks = pre + CHECKS
    with open(EVID / "checks.txt", "w", encoding="utf-8") as f:
        for c in all_checks:
            if c["status"] == "NOTE":
                f.write("NOTE %s :: %s\n" % (c["name"], c["actual"]))
            else:
                f.write("%s %s :: expected=%s actual=%s\n" %
                        (c["status"], c["name"], c.get("expected", ""), c.get("actual", "")))
    passed = sum(1 for c in all_checks if c["status"] == "PASS")
    failed = sum(1 for c in all_checks if c["status"] == "FAIL")
    blocked = sum(1 for c in all_checks if c["status"] == "BLOCKED")
    result = {
        "verifierExit": exit_code,
        "generatedAt": iso_now(),
        "pass": passed,
        "fail": failed,
        "blocked": blocked,
        "checks": all_checks,
        "notes": NOTES,
        "state": {k: CTX.get(k) for k in ("origin",)},
    }
    (EVID / "result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    lines = [
        "# AR-4 真实镜像 proxy/sync 撤销补证（live）",
        "",
        "- 生成时间：%s" % result["generatedAt"],
        "- 结果：PASS %d / FAIL %d / BLOCKED %d" % (passed, failed, blocked),
        "- 环境与构建：见 env.txt、commands.log、build-mirror.log",
        "- 源站：隔离 compose project 内真实 yajid（PG + RustFS + 公开 seed 作品/版本）",
        "- 镜像：当前工作树 go build ./cmd/yaji-mirror，文件系统缓存 + 独立端口",
        "- 透明 gate：真实 origin 原样转发；仅记录访客凭据头是否被镜像转发、按路径注入 5xx、"
        "对已取得的 200 延迟投递（迟到在途响应）",
        "",
        "## 检查结果",
        "",
        "| 结果 | 检查 | 期望 | 实际 |",
        "|---|---|---|---|",
    ]
    for c in all_checks:
        esc = lambda s: str(s).replace("|", "\\|").replace("\n", " ")
        lines.append("| %s | %s | %s | %s |" %
                     (c["status"], esc(c["name"]), esc(c.get("expected", "")), esc(c.get("actual", ""))))
    if NOTES:
        lines += ["", "## 备注 / 已知残余窗口", ""]
        for n in NOTES:
            lines.append("- **%s**：%s" % (n["name"], n["detail"]))
    lines += ["", "## 证据文件", ""]
    for d in sorted(EVID.iterdir()):
        if d.is_dir():
            lines.append("- `%s/`（%d 个文件）" % (d.name, count_dir_files(d)))
    lines += ["- `commands.log`、`checks.txt`、`result.json`、`env.txt`、`verifier.log`"]
    (EVID / "summary.md").write_text("\n".join(lines) + "\n", encoding="utf-8")


# ---------------------------------------------------------------------------
# main
# ---------------------------------------------------------------------------

def main():
    state = read_state(STATE_FILE)
    origin = state.get("GA_BASE_URL", "").rstrip("/")
    if not origin:
        print("BLOCKED 缺少 GA_BASE_URL", file=sys.stderr)
        return 2
    dev_password = state.get("GA_DEV_PASSWORD", "")
    CTX.update({"origin": origin, "state": state, "gate": None, "mirrors": [], "origin_sha_v1": "", "origin_sha_v2": ""})

    gate = None
    try:
        gate = Gate(origin, RUNTIME)
        CTX["gate"] = gate
        log_cmd("透明 gate 启动 origin=%s gate=%s（真实 origin 转发 + 故障注入）" % (origin, gate.url), 0)
        CTX["api"] = OriginAPI(origin, dev_password)

        phase_pre()
        phase_proxy_basic()
        phase_persist_fail()
        phase_cleanup_fail()
        phase_late_flight()
        phase_sync()

        # 最终全局检查：所有回源请求都不得携带访客凭据头。
        entries = gate.entries()
        leaked = [e for e in entries if (e.get("request") or {}).get("has_authorization")
                  or (e.get("request") or {}).get("has_cookie")
                  or (e.get("request") or {}).get("has_transfer_token")]
        check("GLOBAL-NO-CREDENTIAL-FORWARDING",
              len(entries) > 0 and not leaked,
              "gate 观测到 %d 个镜像回源请求，均无访客 authorization/cookie/transfer-token" % len(entries),
              "observed=%d leaked=%d" % (len(entries), len(leaked)))
    except Blocked as exc:
        record({"name": "VERIFIER-BLOCKED", "status": "BLOCKED", "expected": "完成全部阶段",
                "actual": str(exc)[:500]})
        print("BLOCKED %s" % exc, flush=True)
        finalize(2)
        return 2
    except Exception as exc:  # noqa: BLE001
        traceback.print_exc()
        record({"name": "VERIFIER-EXCEPTION", "status": "FAIL", "expected": "验证器正常完成",
                "actual": "%s: %s" % (type(exc).__name__, str(exc)[:300])})
        finalize(1)
        return 1
    finally:
        for m in CTX.get("mirrors", []):
            try:
                m.stop("final-cleanup")
            except Exception:
                pass
        if gate is not None:
            gate.shutdown()

    failed = sum(1 for c in CHECKS if c["status"] == "FAIL")
    finalize(1 if failed else 0)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
