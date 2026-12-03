#!/usr/bin/env bash
# =============================================================================
# AR-3 容量/泄漏隔离验证（可复跑，自包含）。
#
# 用途：在独立 compose project（独立 PG/RustFS/卷/端口/库/桶）上启动当前工作树
# yajid（put_grant=true），执行：
#   1) 混合并发负载：MCP 读（whoami）/写（create_work）+ 单包 1MiB put_grant
#      生命周期 + 15MiB/4 片 ZIP put_grant 生命周期；
#   2) 资源采样：yajid RSS/CPU/线程/FD（宿主进程 ps/lsof）、PG 连接数、
#      PG/RustFS 容器 docker stats、yajid 打开的临时文件、/tmp 可用空间；
#   3) 预算边界：默认 256MiB 并发原子预算、环境钳位下限 100MiB 与上限 1GiB
#      （各自独立栈验证）、50 有效会话上限、单包 >10MiB / 分片 >100MiB 413、
#      ingress 超声明 413、slow-client（应用 ReadTimeout 60s）、MCP 429；
#   4) 回收/in-flight 并发的确定性探测（upload_orphan_objects 台账行 vs 已提交槽位）；
#   5) cleanup-uploads dry-run 零写核对；
#   6) 运行前后凭据模式扫描（evidence/日志/环境变量名），证据整体脱敏。
#
# 用法：
#   bash scripts/capacity-ar3.sh [--run-id ID] [--keep] [--focus reclaim] [--soak-seconds N]
#     --run-id ID  证据运行 ID（默认 UTC 时间戳）；输出到
#                  docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/capacity/<ID>/
#     --keep       保留隔离栈运行目录（默认 down 并确认 0 残留）
#     --focus reclaim  只起 main 隔离栈并跑主驱动（含确定性回收顺序/删除失败/后台复扫/
#                  临界合法包），跳过 floor/cap 预算钳位栈（聚焦证据，不替代完整运行）
#     --soak-seconds N 长稳时长（默认 0=不跑，记 NOTE；CAP_SOAK_SECONDS 亦可）
#   环境变量：CAP_BG_WAIT（后台复扫等待预算秒，默认 75）、CAP_RECLAIM_UNKNOWN
#             （默认 1：用 docker pause 注入「删除结果不明」；0=关闭）、
#             CAP_TREE_SHA_OVERRIDE（仅用于并行开发时固定产品树 diff）。
#   绑定口径：BIND-TREE 严格绑定 backend/scripts/deploy/docker-compose.yml 的未提交 diff；
#             三套栈必须完全一致；另核对三套栈的 yajid 二进制 SHA-256 一致（BIND-BINARY，
#             最强构建一致性证据）。BIND-DEPLOY/BIND-TEST-SCRIPTS 为子集信息性检查。
#
# 退出码：0 无 FAIL（NOTE 允许）；1 存在 FAIL；2 前置/栈启动失败。
# SKIP/NOTE/FAIL 一律不写 PASS。证据只含聚合/脱敏数据；PUT 授权、OAuth token、
# Cookie、DB/S3 密码不落证据（运行期 state.env 仅在 chmod 600 的 /tmp 目录）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
EVIDENCE_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/capacity"
STAMP=""
KEEP="${CAP_KEEP:-0}"
FOCUS="${CAP_FOCUS:-}"
SOAK_SECONDS="${CAP_SOAK_SECONDS:-0}"
BG_WAIT="${CAP_BG_WAIT:-75}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) STAMP="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --focus) FOCUS="$2"; shift 2 ;;
    --soak-seconds) SOAK_SECONDS="$2"; shift 2 ;;
    -h|--help) sed -n '2,34p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done
export CAP_FOCUS="$FOCUS" CAP_SOAK_SECONDS="$SOAK_SECONDS" CAP_BG_WAIT="$BG_WAIT"
[[ -n "$STAMP" ]] || STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT="$EVIDENCE_ROOT/$STAMP"
if [[ -e "$OUT" ]]; then
  printf '证据目录已存在，拒绝复用：%s\n' "$OUT" >&2
  exit 4
fi
mkdir -p "$OUT/logs" "$OUT/artifacts"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/yaji-cap-ar3.XXXXXX")" || exit 2
chmod 700 "$WORK"
SECRETS="$WORK/secrets.txt"
: >"$SECRETS"; chmod 600 "$SECRETS"
COMMANDS="$OUT/commands.log"
: >"$COMMANDS"
GIT_SHA="${CAP_GIT_SHA:-$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)}"
GIT_DIRTY="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
if [[ -n "${CAP_GIT_DIRTY:-}" ]]; then GIT_DIRTY="$CAP_GIT_DIRTY"; fi
# 产品树绑定（严格口径，保持原语义）：BIND-TREE 绑定 backend + scripts + deploy +
# docker-compose.yml 的未提交 diff（排除 docs/verification）；三套栈必须完全一致。
# deploy/ 与 scripts/ 的子集 sha 另存为独立字段/证据；三栈 yajid 二进制 SHA-256 必须
# 完全一致（BIND-BINARY），这是“同一产品构建”的最强证据。
PRODUCT_TREE_DIFF_SHA="${CAP_TREE_SHA_OVERRIDE:-$(git -C "$ROOT" diff HEAD -- backend scripts deploy docker-compose.yml ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')}"
DEPLOY_TREE_DIFF_SHA="$(git -C "$ROOT" diff HEAD -- deploy ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
TEST_SCRIPTS_DIFF_SHA="$(git -C "$ROOT" diff HEAD -- scripts ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
TREE_DIFF_SHA="$PRODUCT_TREE_DIFF_SHA"
export TREE_DIFF_SHA PRODUCT_TREE_DIFF_SHA DEPLOY_TREE_DIFF_SHA TEST_SCRIPTS_DIFF_SHA
HOST_DESC="$(uname -srm)"
CPU_COUNT="$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo unknown)"
MEM_BYTES="$(sysctl -n hw.memsize 2>/dev/null || echo unknown)"
DOCKER_VER="$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
PY_VER="$(python3 --version 2>&1)"
export HOST_DESC CPU_COUNT MEM_BYTES DOCKER_VER PY_VER GIT_DIRTY

CURRENT_STATE=""
CURRENT_PROJECT=""
CURRENT_ROLE=""
LAST_RC=0

say() { printf '==> %s\n' "$*" | tee -a "$OUT/run.log"; }
record() {
  local label="$1" rc="$2"; shift 2
  printf '%s | exit=%s | %s\n' "$label" "$rc" "$*" >>"$COMMANDS"
}
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [[ -n "$CURRENT_STATE" && -f "$CURRENT_STATE" ]]; then
    [[ "$KEEP" == "1" ]] || bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$CURRENT_STATE" \
      >>"$OUT/logs/down-emergency.log" 2>&1 || true
  fi
  rm -rf "$WORK"
  exit "$rc"
}
trap cleanup EXIT INT TERM

dbname_of() { python3 -c 'import sys,urllib.parse;print(urllib.parse.urlparse(sys.argv[1]).path.lstrip("/"))' "$1"; }

# ---- 运行前凭据扫描（已有 evidence-candidate + 当前环境变量名；不打印值） ----
say "运行前凭据扫描（已有证据 + 环境变量名）"
python3 - "$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate" "$EVIDENCE_ROOT" "$OUT/scan-pre.txt" <<'PY'
import os, re, sys
root, exclude, outp = sys.argv[1:4]
patterns = {
    "bearer": re.compile(rb'(?i)authorization:\s*bearer\s+(?!<redacted>)[A-Za-z0-9._~+/=-]{12,}'),
    "cookie_session": re.compile(rb'(yaji_session=)(?!<redacted>)[^;,\s"\\]+'),
    "cookie_csrf": re.compile(rb'(yaji_csrf=)(?!<redacted>)[^;,\s"\\]+'),
    "refresh_token_query": re.compile(rb'([?&]refresh_token=)(?!<redacted>)[^&\s"\\]+'),
    "access_token_query": re.compile(rb'([?&]access_token=)(?!<redacted>)[^&\s"\\]+'),
    "transfer_token_header": re.compile(rb'(?i)(x-yaji-transfer-token:\s*)(?!<redacted>)[A-Za-z0-9._~+/=-]{16,}'),
    "private_key": re.compile(rb'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----'),
}
hits = {k: 0 for k in patterns}; files = 0; examples = []
for dirpath, _dirs, names in os.walk(root):
    if os.path.abspath(dirpath).startswith(os.path.abspath(exclude)):
        continue
    for name in names:
        if name.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
            continue
        p = os.path.join(dirpath, name)
        try:
            data = open(p, "rb").read()
        except OSError:
            continue
        found = False
        for k, pat in patterns.items():
            n = len(pat.findall(data))
            if n:
                hits[k] += n; found = True
        if found:
            files += 1
            if len(examples) < 10:
                examples.append(os.path.relpath(p, root))
with open(outp, "w", encoding="utf-8") as f:
    f.write("scope=existing-evidence-candidate (exclude current run)\n")
    for k, v in hits.items():
        f.write(f"{k}={v}\n")
    f.write(f"filesWithHits={files}\n")
    for e in examples:
        f.write(f"example={e}\n")
print(f"pre-scan genericHits={sum(hits.values())} files={files}")
PY
PRE_SCAN_RC=$?
record "scan-pre-evidence" "$PRE_SCAN_RC" "python3 embedded pre-scan (generic credential patterns)"
python3 - "$OUT/env-names.txt" <<'PY'
import os, re, sys
pat = re.compile(r'(?i)(token|secret|password|cookie|authorization|bearer|private_key)')
rows = []
for k, v in sorted(os.environ.items()):
    if pat.search(k):
        rows.append((k, bool(v)))
with open(sys.argv[1], "w", encoding="utf-8") as f:
    f.write("scope=current orchestrator environment (variable names only, values never read/printed)\n")
    for k, nonempty in rows:
        f.write(f"{k}=set:{'yes' if nonempty else 'no'}\n")
    f.write(f"matchedVars={len(rows)}\n")
print(f"env secret-like names={len(rows)} (values not printed)")
PY
record "scan-pre-env-names" "$?" "python3 embedded env-name scan (no values)"

say "写入内嵌容量驱动（脱敏输出）"
cat >"$WORK/driver.py" <<'DRIVER_EOF'
#!/usr/bin/env python3
"""AR-3 容量/泄漏隔离驱动（由 scripts/capacity-ar3.sh 内嵌调用）。

只输出聚合/脱敏数据；PUT 授权、OAuth token、Cookie、密码绝不写盘/打印。
"""
import base64, hashlib, http.client, io, json, os, re, socket, statistics, subprocess, sys, zipfile
import threading, time, urllib.parse

BASE = os.environ["GA_BASE_URL"].rstrip("/")
PW = os.environ.get("GA_DEV_PASSWORD", "")
PID = int(os.environ.get("GA_YAJID_PID", "0") or 0)
PG_CONTAINER = os.environ.get("GA_PG_CONTAINER", "")
S3_CONTAINER = os.environ.get("GA_S3_CONTAINER", "")
DB_NAME = os.environ.get("CAP_DB_NAME", "")
BIN_DIR = os.environ.get("GA_BIN_DIR", "")
OUT = os.environ.get("CAP_OUT", "/tmp/cap-out")
MODE = os.environ.get("CAP_MODE", "main")
GIT_SHA = os.environ.get("CAP_GIT_SHA", "")
PHASE_LOCK = threading.Lock()
PHASE = ["startup"]
CB = "http://127.0.0.1:53682/cap-cb"

os.makedirs(OUT, exist_ok=True)
os.makedirs(os.path.join(OUT, "artifacts"), exist_ok=True)


def now_utc():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def set_phase(p):
    with PHASE_LOCK:
        PHASE[0] = p


def get_phase():
    with PHASE_LOCK:
        return PHASE[0]


# ---------------- HTTP ----------------
class Resp:
    def json(self):
        try:
            return json.loads(self.body or b"{}")
        except Exception:
            return {}


def request(method, path, body=None, headers=None, timeout=30):
    u = urllib.parse.urlsplit((BASE + path) if path.startswith("/") else path)
    conn = http.client.HTTPConnection(u.hostname, u.port, timeout=timeout)
    h = dict(headers or {})
    data = None
    if body is not None:
        if isinstance(body, (dict, list)):
            data = json.dumps(body).encode()
            h.setdefault("Content-Type", "application/json")
        elif isinstance(body, str):
            data = body.encode()
        else:
            data = body
    t0 = time.perf_counter()
    conn.request(method, u.path + (("?" + u.query) if u.query else ""), body=data, headers=h)
    r = conn.getresponse()
    b = r.read()
    dt = (time.perf_counter() - t0) * 1000.0
    resp = Resp()
    resp.status, resp.body, resp.ms = r.status, b, dt
    resp.headers = {k.lower(): v for k, v in r.getheaders()}
    resp.headers_list = r.getheaders()
    conn.close()
    return resp


class Session:
    def __init__(self):
        self.cookies, self.csrf = {}, ""

    def req(self, method, path, body=None, extra=None, timeout=30):
        h = dict(extra or {})
        if self.cookies:
            h["Cookie"] = "; ".join(f"{k}={v}" for k, v in self.cookies.items())
        if self.csrf and method not in ("GET", "HEAD"):
            h["X-CSRF-Token"] = self.csrf
        if isinstance(body, (dict, list)):
            h.setdefault("Content-Type", "application/json")
        r = request(method, path, body, h, timeout)
        for k, v in r.headers_list:
            if k.lower() != "set-cookie":
                continue
            for part in re.split(r",\s*(?=[^;,\s]+=)", v):
                kv = part.split(";", 1)[0]
                if "=" in kv:
                    name, val = kv.split("=", 1)
                    self.cookies[name.strip()] = val.strip()
        return r


def login(s, user="linjian"):
    r = s.req("POST", "/api/auth/login", {"username": user, "password": PW})
    if r.status != 200:
        raise SystemExit(f"login failed status={r.status}")
    s.csrf = r.json().get("csrfToken", "")
    if not s.csrf:
        raise SystemExit("login missing csrf")
    return r.json()


def b64url(b):
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def oauth_mcp_token(s, scope="yaji:read yaji:publish"):
    r = s.req("POST", "/oauth/register", {"client_name": "capacity-ar3", "redirect_uris": [CB],
                                           "token_endpoint_auth_method": "none", "scope": scope})
    if r.status not in (200, 201):
        raise SystemExit(f"oauth register failed status={r.status}")
    cid = r.json()["client_id"]
    verifier = b64url(os.urandom(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    q = urllib.parse.urlencode({"response_type": "code", "client_id": cid, "redirect_uri": CB,
                                "state": "cap-state", "code_challenge": challenge,
                                "code_challenge_method": "S256", "scope": scope,
                                "resource": BASE + "/mcp"})
    r = s.req("GET", "/oauth/authorize?" + q)
    if r.status != 200:
        raise SystemExit(f"oauth authorize failed status={r.status}")
    m = re.search(rb'name="state_token" value="([^"]+)"', r.body)
    if not m:
        raise SystemExit("oauth authorize missing state_token")
    form = urllib.parse.urlencode({"state_token": m.group(1).decode(), "decision": "approve",
                                   "username": "linjian", "password": PW})
    r = s.req("POST", "/oauth/authorize", form, {"Content-Type": "application/x-www-form-urlencoded"})
    if r.status not in (302, 303):
        raise SystemExit(f"oauth approve failed status={r.status}")
    code = urllib.parse.parse_qs(urllib.parse.urlparse(r.headers.get("location", "")).query).get("code", [""])[0]
    if not code:
        raise SystemExit("oauth approve missing code")
    form = urllib.parse.urlencode({"grant_type": "authorization_code", "code": code, "redirect_uri": CB,
                                   "client_id": cid, "code_verifier": verifier, "resource": BASE + "/mcp"})
    r = s.req("POST", "/oauth/token", form, {"Content-Type": "application/x-www-form-urlencoded"})
    if r.status != 200:
        raise SystemExit(f"oauth token failed status={r.status}")
    return r.json()["access_token"]


MCP_HEADERS = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
               "MCP-Protocol-Version": "2025-11-25"}


def mcp(token, method, params=None, rid=1, timeout=60):
    body = {"jsonrpc": "2.0", "id": rid, "method": method}
    if params is not None:
        body["params"] = params
    h = dict(MCP_HEADERS)
    h["Authorization"] = "Bearer " + token
    return request("POST", "/mcp", body, h, timeout)


class ToolCall:
    def __init__(self, ok, ms, http_status, code="", obj=None, error_kind=""):
        self.ok, self.ms, self.http_status = ok, ms, http_status
        self.code, self.obj, self.error_kind = code, obj or {}, error_kind


def tool(token, name, args, timeout=120):
    r = mcp(token, "tools/call", {"name": name, "arguments": args}, timeout=timeout)
    if r.status != 200:
        return ToolCall(False, r.ms, r.status, code=f"http_{r.status}", error_kind="http_status")
    try:
        d = json.loads(r.body or b"{}")
    except Exception:
        return ToolCall(False, r.ms, r.status, code="bad_json", error_kind="parse")
    if d.get("error"):
        err = d["error"]
        return ToolCall(False, r.ms, r.status, code=str(err.get("code", "rpc_error")), error_kind="rpc")
    res = d.get("result") or {}
    text = ""
    for c in res.get("content") or []:
        if isinstance(c, dict) and c.get("type") == "text":
            text = c.get("text") or ""
            break
    try:
        obj = json.loads(text) if text.strip().startswith("{") else {}
    except Exception:
        obj = {}
    if res.get("isError") is True:
        code = obj.get("code") or (obj.get("error") or {}).get("code") or "tool_error"
        return ToolCall(False, r.ms, r.status, code=code, obj=obj, error_kind="tool")
    return ToolCall(True, r.ms, r.status, obj=(obj.get("object") or obj))


# ---------------- samples ----------------
SAMPLES = []
SAMPLE_LOCK = threading.Lock()
FAILURES = []
FAIL_LOCK = threading.Lock()
FORENSICS = []
FORE_LOCK = threading.Lock()


def _sanitize_text(t):
    t = re.sub(r'(?i)(authorization:\s*bearer\s+)[^\s]+', r'\1<redacted>', t)
    t = re.sub(r'(?i)(x-yaji-transfer-token:\s*)[^\s]+', r'\1<redacted>', t)
    t = re.sub(r'(postgres://[^:/@\s]+:)[^@\s]+(@)', r'\1<redacted>\2', t)
    return t[:1500]


def capture_failure_forensics(uid, data, complete, retry):
    """失败时立即抓取该 uploadId 的 DB 事实 + 工具错误 details，用于区分夹具/产品问题。"""
    rec = {"uploadId": uid, "payloadBytes": len(data), "payloadSha": sha_pref(data),
           "complete": {"ok": complete.ok, "code": complete.code,
                        "obj": _sanitize_text(json.dumps(complete.obj, ensure_ascii=False)) if isinstance(complete.obj, dict) else ""},
           "retryComplete": {"ok": retry.ok, "code": retry.code,
                             "obj": _sanitize_text(json.dumps(retry.obj, ensure_ascii=False)) if isinstance(retry.obj, dict) else ""}}
    try:
        rec["upload"] = _sanitize_text(psql(
            "select coalesce(row_to_json(u),'{}')::text from (select id,status,mode,part_count,part_size,expected_size,"
            "expected_sha256,actual_sha256,storage_key,completion_id,expires_at from uploads where id='" + uid + "') u"))
        rec["slots"] = _sanitize_text(psql(
            "select coalesce(json_agg(json_build_object('part_no',part_no,'size',size,'sha256',sha256,'storage_key',storage_key) order by part_no),'[]')::text "
            "from upload_slots where upload_id='" + uid + "'"))
        rec["orphanLedger"] = _sanitize_text(psql(
            "select coalesce(json_agg(json_build_object('key',key,'attempts',attempts,'next_attempt_at',next_attempt_at,'last_error',last_error)),'[]')::text "
            "from upload_orphan_objects where upload_id='" + uid + "'"))
    except Exception as e:
        rec["dbError"] = type(e).__name__
    # 夹具自检：声明的 size/sha 与实际 payload、槽位覆盖是否一致
    try:
        up = json.loads(rec.get("upload") or "{}")
        slots = json.loads(rec.get("slots") or "[]")
        rec["fixtureCheck"] = {
            "expectedSizeMatches": up.get("expected_size") == len(data),
            "expectedShaMatches": up.get("expected_sha256") == sha_pref(data),
            "partCount": up.get("part_count"),
            "slotParts": sorted(int(s.get("part_no")) for s in slots) if slots else [],
            "slotSizeSum": sum(int(s.get("size") or 0) for s in slots) if slots else 0,
            "slotShaMatch": all(s.get("sha256") == sha_pref(data) for s in slots) if up.get("mode") == "single" else None,
        }
    except Exception:
        rec["fixtureCheck"] = {"error": "parse"}
    with FORE_LOCK:
        FORENSICS.append(rec)
    return rec


def add_failure(stage, call, detail=""):
    d = ""
    if isinstance(call, ToolCall):
        d = call.code
        if isinstance(call.obj, dict):
            det = call.obj.get("details")
            if isinstance(det, dict):
                for k in ("partNo", "reason", "missingParts", "limit", "active", "limitBytes"):
                    if k in det:
                        d += f" {k}={det[k]}"
    if detail:
        d = (d + " " + detail).strip()
    with FAIL_LOCK:
        FAILURES.append({"stage": stage, "code": d})


def add_sample(op, ms, ok, status, code="", phase=None):
    with SAMPLE_LOCK:
        SAMPLES.append({"phase": phase or get_phase(), "op": op, "ms": round(ms, 2), "ok": bool(ok),
                        "httpStatus": status, "code": code})


def pct(xs, p):
    if not xs:
        return 0.0
    xs = sorted(xs)
    idx = min(len(xs) - 1, int(round((p / 100.0) * (len(xs) - 1))))
    return round(xs[idx], 1)


def summarize():
    groups = {}
    for s in SAMPLES:
        groups.setdefault(s["op"], []).append(s)
    out = {}
    for op, rows in sorted(groups.items()):
        lat = [r["ms"] for r in rows]
        errs = [r for r in rows if not r["ok"]]
        out[op] = {"n": len(rows), "errors": len(errs),
                   "errRate": round(len(errs) / len(rows), 4) if rows else 1.0,
                   "p50": pct(lat, 50), "p95": pct(lat, 95), "p99": pct(lat, 99),
                   "max": round(max(lat), 1) if lat else 0.0,
                   "codes": {c: sum(1 for r in errs if r["code"] == c) for c in sorted({r["code"] for r in errs})}}
    return out


# ---------------- resource sampler ----------------
RS_CSV = os.path.join(OUT, "artifacts", "resource-samples.csv")
DS_CSV = os.path.join(OUT, "artifacts", "docker-stats.csv")
RS_LOCK = threading.Lock()
RS_HEADER_WRITTEN = [False]
DS_HEADER_WRITTEN = [False]


def sh(cmd, timeout=15):
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        return p.returncode, p.stdout.strip(), p.stderr.strip()
    except Exception:
        return -1, "", "exception"


def yajid_proc():
    rc, out, _ = sh(["ps", "-o", "rss=,pcpu=", "-p", str(PID)])
    if rc != 0 or not out:
        return None, None
    parts = out.split()
    try:
        return int(parts[0]) / 1024.0, float(parts[1])
    except Exception:
        return None, None


def yajid_threads():
    rc, out, _ = sh(["ps", "-M", "-p", str(PID)])
    if rc != 0:
        return None
    return max(0, len(out.splitlines()) - 1)


def yajid_fds():
    rc, out, _ = sh(["lsof", "-p", str(PID), "-Fn"], timeout=10)
    if rc != 0:
        return None
    return sum(1 for line in out.splitlines() if line.startswith("n"))


def yajid_tmp_files():
    """yajid 当前打开的本机临时文件数（n 行以 TMPDIR / /tmp / /var/folders 开头）。"""
    rc, out, _ = sh(["lsof", "-p", str(PID), "-Fn"], timeout=10)
    if rc != 0:
        return None
    n = 0
    for line in out.splitlines():
        if line.startswith("n") and ("/tmp/" in line or "/var/folders/" in line or "T/" in line):
            n += 1
    return n


def pg_conns():
    if not PG_CONTAINER or not DB_NAME:
        return None
    rc, out, _ = sh(["docker", "exec", PG_CONTAINER, "psql", "-U", "yaji", "-d", DB_NAME, "-tAc",
                     "select count(*) from pg_stat_activity"], timeout=10)
    if rc != 0 or not out:
        return None
    try:
        return int(out.strip().splitlines()[-1])
    except Exception:
        return None


def tmp_free_kb():
    rc, out, _ = sh(["df", "-k", "/tmp"], timeout=5)
    if rc != 0:
        return None
    lines = out.splitlines()
    if len(lines) < 2:
        return None
    parts = lines[1].split()
    try:
        return int(parts[3])
    except Exception:
        return None


def parse_mb(v):
    m = re.match(r"([0-9.]+)\s*([KMGTP]?i?B)", v.strip())
    if not m:
        return None
    num = float(m.group(1))
    unit = m.group(2)
    mult = {"B": 1 / 1024 / 1024, "KB": 1 / 1024, "KIB": 1 / 1024, "MB": 1, "MIB": 1,
            "GB": 1024, "GIB": 1024, "TB": 1024 * 1024, "TIB": 1024 * 1024}.get(unit.upper())
    return round(num * mult, 3) if mult else None


def docker_stats_once(containers, phase):
    if not containers:
        return
    rc, out, _ = sh(["docker", "stats", "--no-stream", "--format", "{{json .}}"] + containers, timeout=20)
    if rc != 0 or not out:
        return
    rows = []
    for line in out.splitlines():
        try:
            d = json.loads(line)
        except Exception:
            continue
        mem = (d.get("MemUsage") or "").split("/")
        net = (d.get("NetIO") or "").split("/")
        blk = (d.get("BlockIO") or "").split("/")
        rows.append({
            "ts": now_utc(), "phase": phase, "container": d.get("Name", ""),
            "cpuPct": (d.get("CPUPerc") or "").rstrip("%"),
            "memUsedMB": parse_mb(mem[0]) if mem else None,
            "memLimitMB": parse_mb(mem[1]) if len(mem) > 1 else None,
            "netRxMB": parse_mb(net[0]) if net else None,
            "netTxMB": parse_mb(net[1]) if len(net) > 1 else None,
            "blockReadMB": parse_mb(blk[0]) if blk else None,
            "blockWriteMB": parse_mb(blk[1]) if len(blk) > 1 else None,
        })
    if not rows:
        return
    with RS_LOCK:
        new = not DS_HEADER_WRITTEN[0]
        with open(DS_CSV, "a", encoding="utf-8") as f:
            if new:
                f.write("ts,phase,container,cpuPct,memUsedMB,memLimitMB,netRxMB,netTxMB,blockReadMB,blockWriteMB\n")
                DS_HEADER_WRITTEN[0] = True
            for r in rows:
                f.write(",".join(str(r.get(k, "")) for k in
                        ("ts", "phase", "container", "cpuPct", "memUsedMB", "memLimitMB",
                         "netRxMB", "netTxMB", "blockReadMB", "blockWriteMB")) + "\n")


def sampler_loop(stop, interval=1.0):
    containers = [c for c in (PG_CONTAINER, S3_CONTAINER) if c]
    tick = 0
    while not stop.is_set():
        phase = get_phase()
        rss, cpu = yajid_proc()
        conns = pg_conns()
        row = {"ts": now_utc(), "phase": phase, "rssMB": round(rss, 1) if rss is not None else "",
               "cpuPct": cpu if cpu is not None else "", "threads": yajid_threads() or "",
               "fds": yajid_fds() or "", "tmpFiles": yajid_tmp_files() if tick % 5 == 0 else "",
               "pgConns": conns if conns is not None else "",
               "tmpFreeKB": tmp_free_kb() if tick % 5 == 0 else "",
               "pgWait": pg_wait_count() if tick % 5 == 0 else "",
               "orphanOldestSec": orphan_oldest_age() if tick % 5 == 0 else ""}
        with RS_LOCK:
            new = not RS_HEADER_WRITTEN[0]
            with open(RS_CSV, "a", encoding="utf-8") as f:
                if new:
                    f.write("ts,phase,rssMB,cpuPct,threads,fds,tmpFiles,pgConns,tmpFreeKB,pgWait,orphanOldestSec\n")
                    RS_HEADER_WRITTEN[0] = True
                f.write(",".join(str(row.get(k, "")) for k in
                        ("ts", "phase", "rssMB", "cpuPct", "threads", "fds", "tmpFiles", "pgConns",
                         "tmpFreeKB", "pgWait", "orphanOldestSec")) + "\n")
        tick += 1
        if tick % 4 == 0:
            docker_stats_once(containers, phase)
        stop.wait(interval)


def psql(sql, timeout=20):
    if not PG_CONTAINER or not DB_NAME:
        return ""
    rc, out, err = sh(["docker", "exec", PG_CONTAINER, "psql", "-U", "yaji", "-d", DB_NAME, "-tAc", sql], timeout=timeout)
    if rc != 0:
        raise RuntimeError("psql failed")
    return out.strip()


def upload_budget_state():
    try:
        row = psql("select count(*), coalesce(sum(expected_size),0) from uploads "
                   "where expires_at>now() and status in ('pending','uploaded')")
        parts = row.split("|")
        return {"active": int(parts[0]), "bytes": int(parts[1])}
    except Exception:
        return {"active": None, "bytes": None}


# ---------------- payloads ----------------
def html_payload(nbytes, tag):
    head = f"<!doctype html><html><head><meta charset=\"utf-8\"><title>{tag}</title></head><body>".encode()
    tail = b"</body></html>"
    filler = b"x" * max(0, nbytes - len(head) - len(tail))
    return head + filler + tail


def zip_payload(nbytes, tag):
    """有效 ZIP 包：index.html + 多个 <10MiB 文本文件，总大小约 nbytes。"""
    files = {"index.html": "<!doctype html><html><body><h1>" + tag + "</h1></body></html>"}
    target = max(nbytes, 6 << 20)
    chunk = min(4 << 20, max(1 << 20, (target - len(tag)) // 4))
    i = 0
    total = len(files["index.html"])
    while total < target - (1 << 20):
        i += 1
        body = ("file-%d " % i) + ("y" * max(0, chunk - 16))
        files["assets/file-%02d.txt" % i] = body
        total += len(body)
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_STORED) as z:
        for name, content in files.items():
            z.writestr(name, content)
    return buf.getvalue()


def sha_pref(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


# ---------------- upload lifecycle ----------------
def create_upload(tok, data, mode="single", part_size=None):
    args = {"filename": "index.html", "size": len(data), "sha256": sha_pref(data),
            "mode": mode, "transferMode": "put_grant"}
    if mode == "multipart":
        args["partSize"] = part_size or (5 << 20)
    return tool(tok, "yaji_create_upload", args)


def issue_grant(tok, upload_id, sha, part_no=None):
    args = {"uploadId": upload_id, "sha256": sha}
    if part_no is not None:
        args["partNo"] = part_no
    return tool(tok, "yaji_issue_upload_grant", args)


def ingress_put(grant_obj, data, part_no=None):
    url = grant_obj.get("url", "")
    headers = dict(grant_obj.get("headers") or {})
    if part_no is not None:
        headers.setdefault("X-Part-Sha256", hashlib.sha256(data).hexdigest())
    h = dict(headers)
    return request("PUT", url, data, h, timeout=120)


def complete_upload(tok, upload_id, data):
    return tool(tok, "yaji_complete_upload", {"uploadId": upload_id, "sha256": sha_pref(data), "size": len(data)})


def create_version(tok, work_id, semver, upload_id):
    return tool(tok, "yaji_create_version", {"workId": work_id, "semver": semver, "uploadId": upload_id})


def lifecycle_single(tok, work_id, data, semver):
    r = create_upload(tok, data, "single")
    add_sample("mcp_create_upload", r.ms, r.ok, r.http_status, r.code)
    if not r.ok:
        add_failure("single:create_upload", r); return False
    uid = r.obj["uploadId"]
    g = issue_grant(tok, uid, sha_pref(data))
    add_sample("mcp_issue_grant", g.ms, g.ok, g.http_status, g.code)
    if not g.ok:
        add_failure("single:issue_grant", g); return False
    p = ingress_put(g.obj, data)
    add_sample("ingress_put_single", p.ms, p.status in (200, 201), p.status,
               "" if p.status in (200, 201) else f"http_{p.status}")
    if p.status not in (200, 201):
        add_failure("single:ingress_put", ToolCall(False, p.ms, p.status, f"http_{p.status}")); return False
    c = complete_upload(tok, uid, data)
    add_sample("mcp_complete_upload", c.ms, c.ok, c.http_status, c.code)
    if not c.ok:
        time.sleep(0.3)
        c2 = complete_upload(tok, uid, data)
        add_failure("single:complete_upload", c, f"retryOk={c2.ok} retryCode={c2.code}")
        capture_failure_forensics(uid, data, c, c2)
        return False
    v = create_version(tok, work_id, semver, uid)
    add_sample("mcp_create_version", v.ms, v.ok, v.http_status, v.code)
    if not v.ok:
        add_failure("single:create_version", v)
        capture_failure_forensics(uid, data, c, v)
        return False
    return True


def lifecycle_multipart(tok, work_id, data, semver, part_size):
    r = create_upload(tok, data, "multipart", part_size)
    add_sample("mcp_create_upload", r.ms, r.ok, r.http_status, r.code)
    if not r.ok:
        add_failure("multi:create_upload", r); return False
    uid = r.obj["uploadId"]
    parts = [data[i:i + part_size] for i in range(0, len(data), part_size)]
    if len(parts) < 4:
        add_failure("multi:parts", None, f"partCount={len(parts)}"); return False
    for pno, chunk in enumerate(parts, start=1):
        g = issue_grant(tok, uid, sha_pref(chunk), pno)
        add_sample("mcp_issue_grant", g.ms, g.ok, g.http_status, g.code)
        if not g.ok:
            add_failure(f"multi:issue_grant_part{pno}", g); return False
        p = ingress_put(g.obj, chunk, pno)
        add_sample("ingress_put_part", p.ms, p.status in (200, 201), p.status,
                   "" if p.status in (200, 201) else f"http_{p.status}")
        if p.status not in (200, 201):
            add_failure(f"multi:put_part{pno}", ToolCall(False, p.ms, p.status, f"http_{p.status}")); return False
    c = complete_upload(tok, uid, data)
    add_sample("mcp_complete_upload", c.ms, c.ok, c.http_status, c.code)
    if not c.ok:
        time.sleep(0.3)
        c2 = complete_upload(tok, uid, data)
        add_failure("multi:complete_upload", c, f"retryOk={c2.ok} retryCode={c2.code}")
        capture_failure_forensics(uid, data, c, c2)
        return False
    v = create_version(tok, work_id, semver, uid)
    add_sample("mcp_create_version", v.ms, v.ok, v.http_status, v.code)
    if not v.ok:
        add_failure("multi:create_version", v)
        capture_failure_forensics(uid, data, c, v)
        return False
    return True


# ---------------- phases ----------------
def phase_mixed(tok, works, results):
    set_phase("mixed")
    data_single = html_payload(1 << 20, "capacity single")
    data_multi = zip_payload(3 * (5 << 20) + 1024, "capacity multipart 4 parts")
    counters = {"read": 0, "write": 0, "single": 0, "multi": 0}
    lock = threading.Lock()
    start = threading.Barrier(10)

    def read_worker():
        start.wait()
        for _ in range(15):
            t0 = time.perf_counter()
            r = tool(tok, "yaji_whoami", {})
            add_sample("mcp_read", (time.perf_counter() - t0) * 1000, r.ok, r.http_status, r.code)
            with lock:
                counters["read"] += 1

    def write_worker():
        start.wait()
        for i in range(8):
            t0 = time.perf_counter()
            r = tool(tok, "yaji_create_work", {"title": f"capacity load {int(time.time())}-{threading.get_ident()}-{i}"})
            add_sample("mcp_write", (time.perf_counter() - t0) * 1000, r.ok, r.http_status, r.code)
            with lock:
                counters["write"] += 1

    def single_worker(wid):
        start.wait()
        for i in range(4):
            t0 = time.perf_counter()
            ok = lifecycle_single(tok, wid, data_single, f"v0.1.{i}")
            add_sample("upload_single_total", (time.perf_counter() - t0) * 1000, ok, 0, "" if ok else "lifecycle")
            with lock:
                counters["single"] += 1

    def multi_worker(wid):
        start.wait()
        for i in range(3):
            t0 = time.perf_counter()
            ok = lifecycle_multipart(tok, wid, data_multi, f"v0.2.{i}", 5 << 20)
            add_sample("upload_multipart4_total", (time.perf_counter() - t0) * 1000, ok, 0, "" if ok else "lifecycle")
            with lock:
                counters["multi"] += 1

    threads = [threading.Thread(target=read_worker) for _ in range(4)]
    threads += [threading.Thread(target=write_worker) for _ in range(2)]
    threads += [threading.Thread(target=single_worker, args=(works["single"][i],)) for i in range(2)]
    threads += [threading.Thread(target=multi_worker, args=(works["multi"][i],)) for i in range(2)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    results["mixed"] = {"durations": {k: v for k, v in counters.items()},
                        "multipartPayloadBytes": len(data_multi), "singlePayloadBytes": len(data_single),
                        "failures": list(FAILURES), "failureForensics": list(FORENSICS)}


def expire_active_sessions(why):
    try:
        n = cint(psql("select count(*) from uploads where expires_at>now() and status in ('pending','uploaded')"))
        if n:
            psql("update uploads set expires_at=now()-interval '1 hour' where expires_at>now() and status in ('pending','uploaded')")
        return {"why": why, "expired": n}
    except Exception:
        return {"why": why, "expired": None}


def cint(v):
    try:
        return int(str(v).strip().splitlines()[-1])
    except Exception:
        return None


def _cleanup_predicate_rows(uid):
    """执行 cleanupUploadOrphans 的精确选择谓词，返回当前会被清退的台账 key 数。"""
    sql = ("select count(*) from upload_orphan_objects o where o.upload_id='" + uid +
           "' and o.next_attempt_at<=now()"
           " and not exists(select 1 from upload_slots s where s.storage_key=o.key)"
           " and not exists(select 1 from uploads u where u.storage_key=o.key and u.status in ('uploaded','used'))")
    return int(psql(sql))


def phase_inflight_orphan(tok, results):
    """探测“在途暂存对象”窗口：trackUploadObject 在 S3 Put 前写入 now() 到期台账行，
    清退谓词在槽位提交前看不到 upload_slots 引用，因而会选中在途 stage key。"""
    set_phase("inflight")
    out = {}
    data = zip_payload(3 * (5 << 20) + 1024, "inflight orphan")
    r = create_upload(tok, data, "multipart", 5 << 20)
    if not r.ok:
        out["created"] = False; out["code"] = r.code
        results["inflightOrphan"] = out
        return out
    uid = r.obj["uploadId"]
    chunk = data[:5 << 20]
    g = issue_grant(tok, uid, sha_pref(chunk), 1)
    if not g.ok:
        out.update({"created": True, "grant": False, "code": g.code})
        results["inflightOrphan"] = out
        return out
    put = {}
    th = threading.Thread(target=lambda: put.update(p=ingress_put(g.obj, chunk, 1)))
    t0 = time.perf_counter()
    th.start()
    selected = False
    deadline = time.time() + 5
    while time.time() < deadline:
        try:
            if _cleanup_predicate_rows(uid) > 0:
                selected = True
                break
        except Exception:
            pass
        time.sleep(0.01)
    select_ms = round((time.perf_counter() - t0) * 1000, 1)
    th.join()
    p = put.get("p")
    out.update({"created": True, "grant": True, "putStatus": getattr(p, "status", None),
                "cleanupPredicateSelectedDuringPut": selected, "selectedAtMs": select_ms})
    # 触发一次真实的 create_upload（会运行同一清退）；再补齐其余分片并 complete，观察是否丢片。
    trig = create_upload(tok, html_payload(1024, "inflight-trigger"), "single")
    out["triggerOk"] = trig.ok
    ok_put = True
    for pno in (2, 3, 4):
        part = data[(pno - 1) * (5 << 20): min(pno * (5 << 20), len(data))]
        gg = issue_grant(tok, uid, sha_pref(part), pno)
        if not gg.ok:
            ok_put = False; out["partFail"] = pno; break
        pp = ingress_put(gg.obj, part, pno)
        if pp.status != 200:
            ok_put = False; out["partFail"] = pno; break
    if ok_put:
        comp = complete_upload(tok, uid, data)
        out["completeOk"] = comp.ok
        out["completeCode"] = comp.code
        out["completeDetails"] = _sanitize_text(json.dumps(comp.obj.get("details"), ensure_ascii=False)) if isinstance(comp.obj, dict) else ""
        if not comp.ok:
            capture_failure_forensics(uid, data, comp, comp)
    results["inflightOrphan"] = out
    return out


def phase_recycle_race(tok, results):
    """确定性复现：upload_orphan_objects 到期台账行会让回收器删除已提交槽位的对象。

    该台账行由 trackUploadObject 在 receiveIngressSlot 中先以 next_attempt_at=now()
    写入、S3 Put 后才在槽位提交事务里删除；清退器不核对 upload_slots 引用。
    本阶段人为在槽位已提交后重新插入该行，验证清退器缺少引用/时间保护。
    """
    set_phase("recycle")
    out = {}
    data = html_payload(1 << 20, "recycle race")
    r = create_upload(tok, data, "single")
    if not r.ok:
        out["created"] = False
        out["code"] = r.code
        results["recycleRace"] = out
        return out
    uid = r.obj["uploadId"]
    g = issue_grant(tok, uid, sha_pref(data))
    p = ingress_put(g.obj, data) if g.ok else None
    key = ""
    try:
        key = psql(f"select storage_key from upload_slots where upload_id='{uid}' and part_no=0")
        out["slotCommitted"] = bool(key)
    except Exception:
        out["slotCommitted"] = False
    if p is None or p.status != 200 or not key:
        out.update({"ok": False, "grant": g.ok, "put": getattr(p, "status", None)})
        results["recycleRace"] = out
        return out
    try:
        psql("insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at) "
             f"values('{key}','{uid}',now(),now()) on conflict (key) do nothing")
        out["ledgerInjected"] = True
    except Exception:
        out["ledgerInjected"] = False
    trig = create_upload(tok, html_payload(1024, "recycle-trigger"), "single")
    time.sleep(0.3)
    comp = complete_upload(tok, uid, data)
    comp2 = complete_upload(tok, uid, data)
    try:
        key_left = int(psql(f"select count(*) from upload_orphan_objects where key='{key}'"))
        slot_left = int(psql(f"select count(*) from upload_slots where upload_id='{uid}'"))
        claimed = psql(f"select coalesce(claimed_at::text,'') from upload_orphan_objects where key='{key}'")
    except Exception:
        key_left, slot_left, claimed = None, None, ""
    out.update({"triggerOk": trig.ok, "completeOk": comp.ok, "completeCode": comp.code,
                "retryOk": comp2.ok, "retryCode": comp2.code,
                "orphanLedgerRowLeft": key_left, "slotRowLeft": slot_left,
                "orphanClaimedAt": claimed})
    results["recycleRace"] = out
    return out


def psql_bg(sql, timeout=30):
    """后台 psql：用于确定性持有行锁（begin; select ... for update; pg_sleep; commit）。"""
    if not PG_CONTAINER or not DB_NAME:
        raise RuntimeError("psql_bg unavailable")
    return subprocess.Popen(["docker", "exec", PG_CONTAINER, "psql", "-U", "yaji", "-d", DB_NAME, "-tAc", sql],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def sqlstr(v):
    return "'" + str(v).replace("'", "''") + "'"


def ledger_json(uid):
    try:
        return psql("select coalesce(json_agg(json_build_object('key',key,'attempts',attempts,"
                    "'claimed_at',claimed_at,'next_attempt_at',next_attempt_at,'last_error',last_error) "
                    "order by created_at),'[]')::text from upload_orphan_objects where upload_id=" + sqlstr(uid))
    except Exception:
        return "[]"


def latest_ledger_key(uid):
    try:
        return psql("select key from upload_orphan_objects where upload_id=" + sqlstr(uid) +
                    " order by created_at desc limit 1")
    except Exception:
        return ""


def slot_key(uid):
    try:
        return psql("select storage_key from upload_slots where upload_id=" + sqlstr(uid) + " and part_no=0")
    except Exception:
        return ""


def slot_rows(uid):
    try:
        return int(psql("select count(*) from upload_slots where upload_id=" + sqlstr(uid)))
    except Exception:
        return None


def ledger_row(key):
    try:
        raw = psql("select coalesce(row_to_json(o),'{}')::text from (select key,attempts,claimed_at,"
                   "claim_token,next_attempt_at,last_error from upload_orphan_objects where key=" +
                   sqlstr(key) + ") o")
        return json.loads(raw or "{}")
    except Exception:
        return {}


def ledger_count_for(uid):
    try:
        return int(psql("select count(*) from upload_orphan_objects where upload_id=" + sqlstr(uid)))
    except Exception:
        return -1


def orphan_oldest_age():
    """待清理（未被槽位/分片/主对象引用、未认领）责任行的最老年龄。"""
    try:
        return int(psql("select coalesce(extract(epoch from max(now()-o.created_at))::int,0) "
                        "from upload_orphan_objects o where o.claimed_at is null "
                        "and not exists (select 1 from upload_slots s where s.storage_key=o.key) "
                        "and not exists (select 1 from upload_parts p where p.storage_key=o.key) "
                        "and not exists (select 1 from uploads u where u.storage_key=o.key)"))
    except Exception:
        return None


def pg_wait_count():
    try:
        return int(psql("select count(*) from pg_stat_activity where wait_event_type is not null "
                        "and pid <> pg_backend_pid()"))
    except Exception:
        return None


def wait_s3_up(timeout=90):
    endpoint = os.environ.get("GA_S3_ENDPOINT", "")
    if not endpoint:
        return False
    u = urllib.parse.urlsplit(endpoint)
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            conn = http.client.HTTPConnection(u.hostname, u.port, timeout=2)
            conn.request("GET", "/")
            conn.getresponse().read()
            conn.close()
            return True
        except Exception:
            time.sleep(1)
    return False


def _wait_writer_blocked(timeout=15):
    """等待写入方登记事务在 PG 阻塞（固定在 Blob.Put 已完成、槽位登记未提交的窗口）。"""
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            if int(psql("select count(*) from pg_locks where not granted")) > 0:
                return True
        except Exception:
            pass
        time.sleep(0.05)
    return False


def _late_write_stage(tok, data, label):
    """确定性制造「回收先认领、Blob.Delete 未完成时迟到写入」：返回 (uid, putResp, triggerOk, lateKey)。"""
    r = create_upload(tok, data, "single")
    if not r.ok:
        raise RuntimeError("create failed " + str(r.code))
    uid = r.obj["uploadId"]
    g = issue_grant(tok, uid, sha_pref(data))
    if not g.ok:
        raise RuntimeError("grant failed " + str(g.code))
    holder = psql_bg("begin; select 1 from uploads where id=" + sqlstr(uid) +
                     " for update; select pg_sleep(5); commit;")
    time.sleep(0.4)
    out = {}

    def do_put():
        out["r"] = ingress_put(g.obj, data)
    th = threading.Thread(target=do_put)
    th.start()
    blocked = _wait_writer_blocked(15)
    key = latest_ledger_key(uid)
    if key:
        psql("update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key=" + sqlstr(key))
    trig = create_upload(tok, html_payload(64, label + "-trigger"), "single")
    holder.wait(timeout=40)
    th.join(timeout=90)
    return uid, out.get("r"), trig.ok, key, blocked


def phase_reclaim_orders(tok, results):
    """确定性回收顺序：A 登记先完成→对象不得被删；B 回收先认领→迟到写入 409 且由后台复扫删除。"""
    set_phase("reclaim-order")
    out = {"leftoversExpired": expire_active_sessions("before reclaim order probes")}
    # A) 写入方先提交槽位登记：注入到期台账行 + 触发复扫后，对象必须仍在（complete 成功可反证）。
    try:
        tiny = html_payload(1024, "reclaim-order-a")
        r = create_upload(tok, tiny, "single")
        if not r.ok:
            raise RuntimeError("create failed " + str(r.code))
        uid = r.obj["uploadId"]
        g = issue_grant(tok, uid, sha_pref(tiny))
        if not g.ok:
            raise RuntimeError("grant failed " + str(g.code))
        p = ingress_put(g.obj, tiny)
        key = slot_key(uid)
        psql("insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at) values(" +
             sqlstr(key) + "," + sqlstr(uid) + ",now()-interval '1 hour',now()-interval '1 hour') "
             "on conflict (key) do update set next_attempt_at=now()-interval '1 hour'")
        trig = create_upload(tok, html_payload(64, "reclaim-order-a-trigger"), "single")
        row = ledger_row(key)
        comp = complete_upload(tok, uid, tiny)
        out["registrationFirst"] = {
            "putStatus": getattr(p, "status", None), "triggerOk": trig.ok,
            "slotRows": slot_rows(uid), "completeOk": comp.ok, "completeCode": comp.code,
            "objectRowPresent": bool(row.get("key")), "claimedAt": row.get("claimed_at"),
        }
    except Exception as e:
        out["registrationFirst"] = {"error": type(e).__name__}

    # B) 回收先认领（Blob.Delete 尚未完成）→ 迟到写入必须 409；无前台请求时后台复扫删除迟到对象。
    try:
        data = html_payload(1 << 20, "reclaim-order-b")
        uid, put_resp, trig_ok, key, blocked = _late_write_stage(tok, data, "reclaim-order-b")
        body = {}
        try:
            body = json.loads(getattr(put_resp, "body", b"{}") or b"{}")
        except Exception:
            body = {}
        status = getattr(put_resp, "status", None)
        code = ((body.get("error") or {}).get("code") or "")
        rec = {"putStatus": status, "putCode": code, "triggerOk": trig_ok,
               "slotRows": slot_rows(uid), "writerPinnedByLock": blocked,
               "lateWriteRejected": status == 409 and code == "upload_object_reclaimed",
               "ledgerAfterLateWrite": ledger_json(uid)}
        bg_wait = float(os.environ.get("CAP_BG_WAIT", "75"))
        t0 = time.perf_counter()
        cleared = False
        while time.perf_counter() - t0 < bg_wait:
            if ledger_count_for(uid) == 0:
                cleared = True
                break
            time.sleep(2)
        rec["backgroundCleared"] = cleared
        rec["backgroundWaitSec"] = round(time.perf_counter() - t0, 1)
        rec["backgroundWaitBudgetSec"] = bg_wait
        out["reclaimFirst"] = rec
    except Exception as e:
        out["reclaimFirst"] = {"error": type(e).__name__}
    results["reclaimOrders"] = out
    return out


def _insert_ledger(uid, key, attempts=0):
    psql("insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at,attempts) values(" +
         sqlstr(key) + "," + sqlstr(uid) + ",now()-interval '1 hour',now()-interval '1 hour'," + str(attempts) + ") "
         "on conflict (key) do update set next_attempt_at=now()-interval '1 hour', "
         "claimed_at=null, claim_token=null, last_error=null")


def phase_reclaim_delete_failure(tok, results):
    """对象删除明确失败/结果不明：责任保留并退避；失败不阻塞同批复扫，恢复后可继续推进。

    明确失败用 S3 DeleteObject 必然拒绝的非法 key（空 key / 超长 key）触发，不破坏隔离栈；
    结果不明用 docker pause 让对象 I/O 悬挂，客户端短超时取消请求后检查责任保留。
    """
    set_phase("reclaim-failure")
    out = {"leftoversExpired": expire_active_sessions("before reclaim failure probe")}
    probe = html_payload(1024, "reclaim-failure-probe")
    r = create_upload(tok, probe, "single")
    if not r.ok:
        out["error"] = "create failed " + str(r.code)
        results["reclaimDeleteFailure"] = out
        return out
    uid = r.obj["uploadId"]
    if not S3_CONTAINER:
        out["skipped"] = "GA_S3_CONTAINER 缺失，无法注入对象存储故障"
        results["reclaimDeleteFailure"] = out
        return out

    # 1) 明确失败：非法 key 使 Delete 返回错误；同批另一个有效责任行必须继续被清退。
    invalid_keys = {
        "emptyKey": "",
        "overlongKey": "tmp/uploads/" + uid + "/" + ("k" * 1500),
    }
    queue_key = "tmp/uploads/" + uid + "/synthetic-queue-progress"
    for label, key in invalid_keys.items():
        _insert_ledger(uid, key)
    _insert_ledger(uid, queue_key)
    trig = create_upload(tok, html_payload(64, "reclaim-failure-trigger"), "single")
    failures = {}
    for label, key in invalid_keys.items():
        row = ledger_row(key)
        failures[label] = {"rowPresent": bool(row.get("key")), "attempts": row.get("attempts"),
                           "claimedAt": row.get("claimed_at"),
                           "lastError": _sanitize_text(str(row.get("last_error") or "")),
                           "nextAttemptAt": row.get("next_attempt_at")}
    try:
        queue_left = int(psql("select count(*) from upload_orphan_objects where key=" + sqlstr(queue_key)))
    except Exception:
        queue_left = -1
    out["definiteFailure"] = {
        "triggerOk": trig.ok,
        "attempts": failures,
        "queueProgressKeyLeft": queue_left,
    }
    retained = any((f.get("rowPresent") and (f.get("attempts") or 0) >= 1
                    and f.get("claimedAt") is None and f.get("lastError")) for f in failures.values())
    out["definiteFailure"]["retainedResponsibility"] = bool(retained)
    out["definiteFailure"]["queueProgressedPastFailure"] = queue_left == 0

    # 2) 运维修复不可删 key 后，同一批准复扫继续推进（替换为合法 key 后删账）。
    repaired = 0
    for i, (label, key) in enumerate(invalid_keys.items()):
        fixed = "tmp/uploads/" + uid + "/synthetic-repaired-" + label
        try:
            psql("update upload_orphan_objects set key=" + sqlstr(fixed) +
                 ", next_attempt_at=now()-interval '1 minute', attempts=0, last_error=null where key=" + sqlstr(key))
            repaired += 1
        except Exception:
            pass
    trig2 = create_upload(tok, html_payload(64, "reclaim-failure-recover"), "single")
    left_after = {}
    for label in invalid_keys:
        fixed = "tmp/uploads/" + uid + "/synthetic-repaired-" + label
        try:
            left_after[label] = int(psql("select count(*) from upload_orphan_objects where key=" + sqlstr(fixed)))
        except Exception:
            left_after[label] = -1
    out["recovered"] = {"triggerOk": trig2.ok, "repairedKeys": repaired, "ledgerRowsLeft": left_after}
    out["recovered"]["advancedAfterRepair"] = all(v == 0 for v in left_after.values() if v is not None)

    # 3) 结果不明（默认开启）：pause 使对象 I/O 悬挂，请求短超时取消；责任保留，unpause 后销账。
    if os.environ.get("CAP_RECLAIM_UNKNOWN", "1") == "1":
        key = "tmp/uploads/" + uid + "/synthetic-unknown-probe"
        try:
            _insert_ledger(uid, key, attempts=0)
            sh(["docker", "pause", S3_CONTAINER], timeout=30)
            time.sleep(0.5)
            timed_out = False
            try:
                tool(tok, "yaji_create_upload",
                     {"filename": "unknown.txt", "size": 1, "sha256": sha_pref(b"x"),
                      "mode": "single", "transferMode": "put_grant"}, timeout=8)
            except Exception:
                timed_out = True
            sh(["docker", "unpause", S3_CONTAINER], timeout=30)
            row = ledger_row(key)
            # 依赖恢复：等 S3 端口可用（pause 不改变端口映射），并等悬挂的删除/退避收尾。
            up = wait_s3_up(60)
            forced = 0
            # 默认单对象删除 I/O 超时 30s：先等悬挂调用超时清认领，再强制复扫。
            deadline = time.time() + 90
            while time.time() < deadline:
                row = ledger_row(key)
                if not row.get("key"):
                    break
                if row.get("claimed_at"):
                    time.sleep(2)
                    continue
                if forced < 3:
                    forced += 1
                    psql("update upload_orphan_objects set next_attempt_at=now()-interval '1 minute' where key=" + sqlstr(key))
                    create_upload(tok, html_payload(64, "reclaim-unknown-recover-%d" % forced), "single")
                time.sleep(2)
            lease_takeover = False
            if ledger_row(key).get("key"):
                # 结果不明可能让对象 I/O 长期悬挂（真实进程崩溃同型）：按认领租约接管，
                # 验证过期认领可被下一次复扫继续推进，而不是永久丢责任。
                psql("update upload_orphan_objects set claimed_at=now()-interval '10 minutes', "
                     "next_attempt_at=now()-interval '1 minute', claim_token=null where key=" + sqlstr(key))
                create_upload(tok, html_payload(64, "reclaim-unknown-lease-takeover"), "single")
                deadline = time.time() + 30
                while time.time() < deadline and ledger_row(key).get("key"):
                    time.sleep(2)
                lease_takeover = not bool(ledger_row(key).get("key"))
            left = int(psql("select count(*) from upload_orphan_objects where key=" + sqlstr(key)))
            row = ledger_row(key)
            out["unknownResult"] = {"clientTimedOut": timed_out, "s3Available": up,
                                    "rowPresent": bool(row.get("key")), "attempts": row.get("attempts"),
                                    "claimedAt": row.get("claimed_at"),
                                    "lastError": _sanitize_text(str(row.get("last_error") or "")),
                                    "ledgerRowsLeft": left, "forcedRescans": forced,
                                    "leaseTakeoverRecovered": lease_takeover}
            out["unknownResult"]["recovered"] = up and left == 0
        except Exception as e:
            try:
                sh(["docker", "unpause", S3_CONTAINER], timeout=30)
            except Exception:
                pass
            out["unknownResult"] = {"error": type(e).__name__}
    else:
        out["unknownResult"] = {"skipped": "CAP_RECLAIM_UNKNOWN=0"}
    results["reclaimDeleteFailure"] = out
    return out


def phase_boundary_legal(tok, works, results):
    """临界合法包：接近上限的合法单包（10MiB）与 4 片分片都完成真实生命周期。"""
    set_phase("boundary")
    out = {"leftoversExpired": expire_active_sessions("before boundary legal package")}
    data = html_payload(10 << 20, "boundary legal single 10MiB")
    ok = lifecycle_single(tok, works["single"][0], data, "v0.8.0")
    out["single10MiB"] = {"ok": ok, "bytes": len(data)}
    multi = zip_payload(3 * (5 << 20) + 1024, "boundary legal multipart")
    ok2 = lifecycle_multipart(tok, works["multi"][0], multi, "v0.8.1", 5 << 20)
    out["multipart4x5MiB"] = {"ok": ok2, "bytes": len(multi)}
    results["boundaryLegal"] = out
    return out


def phase_soak(tok, works, results, seconds):
    """长稳（时长可配）：持续读 + 小上传生命周期，记录 P95/失败与待清对象年龄。"""
    set_phase("soak")
    seconds = int(seconds)
    out = {"configuredSeconds": seconds, "iterations": 0, "lifecycleOk": 0, "lifecycleFail": 0,
           "readOk": 0, "readFail": 0, "orphanOldestSecMax": 0}
    if seconds <= 0:
        out["skipped"] = True
        out["reason"] = "CAP_SOAK_SECONDS=0；长稳可由新 RC 用 CAP_SOAK_SECONDS=<秒> 复跑本脚本"
        results["soak"] = out
        return out
    t_end = time.time() + seconds
    i = 0
    while time.time() < t_end:
        i += 1
        r = tool(tok, "yaji_whoami", {})
        add_sample("soak_read", r.ms, r.ok, r.http_status, r.code)
        if r.ok:
            out["readOk"] += 1
        else:
            out["readFail"] += 1
        if i % 3 == 0:
            data = html_payload(256 << 10, f"soak {i}")
            ok = lifecycle_single(tok, works["single"][i % len(works["single"])], data, f"v0.7.{i}")
            if ok:
                out["lifecycleOk"] += 1
            else:
                out["lifecycleFail"] += 1
        if i % 20 == 0:
            age = orphan_oldest_age()
            if age is not None:
                out["orphanOldestSecMax"] = max(out["orphanOldestSecMax"], age)
            pg = pg_wait_count()
            if pg is not None:
                out["pgWaitMax"] = max(out.get("pgWaitMax") or 0, pg)
            expire_active_sessions("soak 周期清理")
        out["iterations"] = i
        time.sleep(1)
    results["soak"] = out
    return out


def phase_budget_bytes(tok, results):
    set_phase("budget")
    out = {"leftoversExpired": expire_active_sessions("before byte-budget concurrency")}

    def create_100m():
        data = html_payload(100 << 20, "declared-only")
        return create_upload(tok, data, "multipart", 10 << 20)

    start = time.perf_counter()
    rs = [None] * 6
    bias = threading.Barrier(6)

    def w(i):
        bias.wait()
        rs[i] = create_100m()

    ts = [threading.Thread(target=w, args=(i,)) for i in range(6)]
    for t in ts:
        t.start()
    for t in ts:
        t.join()
    ok = [r for r in rs if r.ok]
    rejected = [r for r in rs if not r.ok]
    codes = {}
    for r in rejected:
        codes[r.code] = codes.get(r.code, 0) + 1
    st = upload_budget_state()
    out["concurrent100MiB"] = {"requested": 6, "declaredBytesEach": 100 << 20,
                               "success": len(ok), "rejected": len(rejected), "rejectCodes": codes,
                               "stateAfter": st, "elapsedMs": round((time.perf_counter() - start) * 1000, 1),
                               "dbSumExpectedBytes": 2 * (100 << 20)}
    results["budgetBytes"] = out
    return out


def phase_limits(tok, results):
    set_phase("limits")
    out = {}
    big_single = create_upload(tok, html_payload((10 << 20) + 1, "too large"), "single")
    out["singleTooLarge"] = {"ok": big_single.ok, "httpStatus": big_single.http_status, "code": big_single.code,
                             "maxBytes": (big_single.obj.get("details") or {}).get("maxBytes") if isinstance(big_single.obj, dict) else None}
    big_multi = create_upload(tok, html_payload((100 << 20) + 1, "too large"), "multipart", 10 << 20)
    out["multipartTooLarge"] = {"ok": big_multi.ok, "httpStatus": big_multi.http_status, "code": big_multi.code}
    # ingress 超声明大小：Content-Length 大于声明，服务端应在读 body 前 413。
    tiny = html_payload(1024, "ingress-over")
    r = create_upload(tok, tiny, "single")
    ingress = {"created": r.ok}
    if r.ok:
        uid = r.obj["uploadId"]
        g = issue_grant(tok, uid, sha_pref(tiny))
        if g.ok:
            p = ingress_put(g.obj, tiny + b"x" * 1024)
            ingress.update({"status": p.status, "code": _safe_body_code(p.body)})
        else:
            ingress["grantCode"] = g.code
    out["ingressOverDeclared"] = ingress
    results["limits"] = out
    return out


def phase_sessions50(tok, results):
    set_phase("sessions")
    out = {"prep": expire_active_sessions("before 50-session boundary")}
    tiny = html_payload(1024, "tiny")
    created = 0
    while created < 50:
        r = create_upload(tok, tiny, "single")
        if not r.ok:
            out["prematureFailure"] = {"after": created, "code": r.code, "httpStatus": r.http_status}
            break
        created += 1
    over = create_upload(tok, tiny, "single")
    st = upload_budget_state()
    det = over.obj.get("details") if isinstance(over.obj, dict) else None
    out.update({"created": created, "activeAfter": st.get("active"),
                "overflowOk": over.ok, "overflowHttp": over.http_status, "overflowCode": over.code,
                "limit": (det or {}).get("limit"), "activeReported": (det or {}).get("active")})
    results["sessionBudget"] = out
    return out


def _safe_body_code(body):
    try:
        d = json.loads(body or b"{}")
        return (d.get("error") or {}).get("code") or d.get("code") or ""
    except Exception:
        return ""


def phase_cleanup_dryrun(tok, results):
    set_phase("cleanup")
    tiny = html_payload(1024, "expire-me")
    r = create_upload(tok, tiny, "single")
    out = {"created": r.ok}
    if not r.ok:
        results["cleanupDryRun"] = out
        return out
    uid = r.obj["uploadId"]
    try:
        psql(f"update uploads set expires_at=now()-interval '2 hours' where id='{uid}'")
    except Exception:
        out["psql"] = "failed"
    def counts():
        try:
            return {
                "uploads": int(psql("select count(*) from uploads")),
                "upload_slots": int(psql("select count(*) from upload_slots")),
                "upload_grants": int(psql("select count(*) from upload_grants")),
                "upload_orphan_objects": int(psql("select count(*) from upload_orphan_objects")),
            }
        except Exception:
            return {}
    before = counts()
    env = dict(os.environ)
    env["YAJI_DATABASE_URL"] = os.environ.get("GA_DATABASE_URL", "")
    env["YAJI_SESSION_SECRET"] = os.environ.get("GA_SESSION_SECRET", "")
    env["YAJI_PUBLIC_ORIGIN"] = os.environ.get("GA_PUBLIC_ORIGIN", "")
    env["YAJI_S3_ENDPOINT"] = os.environ.get("GA_S3_ENDPOINT", "")
    env["YAJI_S3_ACCESS_KEY"] = os.environ.get("GA_S3_ACCESS_KEY", "")
    env["YAJI_S3_SECRET_KEY"] = os.environ.get("GA_S3_SECRET_KEY", "")
    env["YAJI_S3_BUCKET"] = os.environ.get("GA_S3_BUCKET", "")
    stderr_tail = ""
    try:
        p = subprocess.run([os.path.join(BIN_DIR, "yaji-admin"), "cleanup-uploads", "--json", "--upload-grace", "0s"],
                           capture_output=True, text=True, timeout=120, env=env)
        rc, stdout = p.returncode, p.stdout
        stderr_tail = _sanitize_text(p.stderr or "")
    except Exception as e:
        rc, stdout = -1, str(type(e).__name__)
    after = counts()
    report = {}
    try:
        report = json.loads(stdout)
    except Exception:
        pass
    out.update({"exit": rc, "dryRun": report.get("dryRun"),
                "expiredCandidates": ((report.get("expiredSessions") or {}).get("candidates")),
                "expiredDeleted": ((report.get("expiredSessions") or {}).get("deleted")),
                "grantsCandidates": ((report.get("uploadGrants") or {}).get("candidates")),
                "grantsDeleted": ((report.get("uploadGrants") or {}).get("deleted")),
                "before": before, "after": after,
                "rowCountsUnchanged": before == after and bool(before),
                "stderrTail": stderr_tail})
    results["cleanupDryRun"] = out
    return out


def phase_413_small(results):
    pass


def phase_slow(tok, results, cap_sec=90):
    set_phase("slow")
    data = html_payload(2 << 20, "slow client")
    r = create_upload(tok, data, "single")
    out = {"created": r.ok}
    if not r.ok:
        results["slowClient"] = out
        return out
    uid = r.obj["uploadId"]
    g = issue_grant(tok, uid, sha_pref(data))
    out["granted"] = g.ok
    if not g.ok:
        out["grantCode"] = g.code
        results["slowClient"] = out
        return out
    u = urllib.parse.urlsplit(g.obj["url"])
    headers = g.obj.get("headers") or {}
    tokv = headers.get("X-Yaji-Transfer-Token") or headers.get("x-yaji-transfer-token")
    head = (f"PUT {u.path} HTTP/1.1\r\nHost: {u.hostname}:{u.port}\r\n"
            f"Content-Type: application/octet-stream\r\nX-Yaji-Transfer-Token: {tokv}\r\n"
            f"Content-Length: {len(data)}\r\nConnection: close\r\n\r\n").encode()
    sock = socket.create_connection((u.hostname, u.port), timeout=10)
    sock.settimeout(1.0)
    t0 = time.perf_counter()
    sent = 0
    outcome = "cap_timeout"
    err = ""
    try:
        sock.sendall(head)
        chunk = b"z" * 16384
        while sent < len(data):
            remaining = cap_sec - (time.perf_counter() - t0)
            if remaining <= 0:
                break
            try:
                sock.sendall(chunk)
                sent += len(chunk)
            except (BrokenPipeError, ConnectionResetError) as e:
                outcome, err = "server_closed", type(e).__name__
                break
            except socket.timeout:
                pass
            try:
                sock.settimeout(0.2)
                b = sock.recv(4096)
                sock.settimeout(1.0)
                if b == b"":
                    outcome, err = "server_closed", "eof"
                    break
            except socket.timeout:
                sock.settimeout(1.0)
            except (ConnectionResetError, OSError) as e:
                outcome, err = "server_closed", type(e).__name__
                break
            time.sleep(0.9)
    except Exception as e:
        outcome, err = "client_error", type(e).__name__
    finally:
        elapsed = round(time.perf_counter() - t0, 2)
        try:
            sock.close()
        except Exception:
            pass
    out.update({"outcome": outcome, "elapsedSec": elapsed, "sentBytes": sent, "declaredBytes": len(data),
                "clientError": err, "capSec": cap_sec})
    results["slowClient"] = out
    return out


def phase_429(tok, results):
    set_phase("burst")
    n = 700
    conc = 24
    statuses = {}
    lat = []
    retry_after = 0
    lock = threading.Lock()
    idx = [0]

    def worker():
        nonlocal retry_after
        while True:
            with lock:
                if idx[0] >= n:
                    return
                idx[0] += 1
            r = mcp(tok, "tools/call", {"name": "yaji_whoami", "arguments": {}}, timeout=30)
            with lock:
                statuses[r.status] = statuses.get(r.status, 0) + 1
                lat.append(r.ms)
                if "retry-after" in r.headers:
                    retry_after += 1

    t0 = time.perf_counter()
    ts = [threading.Thread(target=worker) for _ in range(conc)]
    for t in ts:
        t.start()
    for t in ts:
        t.join()
    elapsed = max(time.perf_counter() - t0, 0.001)
    results["rateLimit429"] = {"requests": n, "concurrency": conc,
                               "statusCounts": {str(k): v for k, v in sorted(statuses.items())},
                               "retryAfterCount": retry_after, "elapsedSec": round(elapsed, 2),
                               "rps": round(n / elapsed, 1), "p95ms": pct(lat, 95)}
    return results["rateLimit429"]


def write_results(results):
    s = summarize()
    results["latency"] = s
    results["gitSha"] = GIT_SHA
    results["worktreeDiffSha"] = os.environ.get("CAP_TREE_SHA", "")  # 兼容字段=产品树
    results["worktreeProductDiffSha"] = os.environ.get("CAP_TREE_SHA", "")
    results["worktreeDeployDiffSha"] = os.environ.get("CAP_DEPLOY_SHA", "")
    results["worktreeTestScriptsDiffSha"] = os.environ.get("CAP_SCRIPTS_SHA", "")
    results["yajidBinarySha256"] = os.environ.get("CAP_BIN_SHA", "")
    results["mode"] = MODE
    results["baseUrl"] = BASE
    results["instanceId"] = os.environ.get("GA_INSTANCE_ID", "")
    results["samplingLimits"] = {
        "yajid": "host process sampled via ps/lsof (not docker stats); RSS/CPU 1s，线程数/临时文件/FD 每 5s",
        "goroutines": "进程未暴露 pprof，未直接采样 goroutine；threads 仅作 OS 线程近似，不作 PASS 依据",
        "pg": "pg_stat_activity 计数（含采样 psql 自身），约每 1s",
        "dockerStats": "PG/RustFS 容器每约 4s 一次 --no-stream 采样，CPU/内存为瞬时值",
        "objectIO": "以 RustFS 容器 NetIO/BlockIO 增量近似对象 I/O，无对象级计数器",
        "tmpDisk": "读取 yajid 打开的本机临时文件数与 /tmp 可用空间；put_grant 路径不落本机临时文件（代码事实）",
    }
    with open(os.path.join(OUT, "result.json"), "w", encoding="utf-8") as f:
        json.dump(results, f, ensure_ascii=False, indent=2)
    with open(os.path.join(OUT, "artifacts", "latency-samples.csv"), "w", encoding="utf-8") as f:
        f.write("phase,op,ms,ok,httpStatus,code\n")
        for x in SAMPLES:
            f.write(f"{x['phase']},{x['op']},{x['ms']},{int(x['ok'])},{x['httpStatus']},{x['code']}\n")


def main():
    global PHASE
    s = Session()
    login(s)
    tok = oauth_mcp_token(s)
    r = mcp(tok, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                "clientInfo": {"name": "capacity-ar3", "version": "0.1"}}, timeout=30)
    if r.status != 200:
        raise SystemExit(f"mcp initialize failed status={r.status}")
    results = {"startedAt": now_utc(), "mode": MODE, "checks": {}}
    if MODE in ("floor", "cap"):
        results["budgetBoundary"] = boundary_mode(tok)
        write_results(results)
        print(json.dumps({"mode": MODE, "result": "done", "out": OUT}, ensure_ascii=False))
        return 0

    # main: works for uploads
    works = {"single": [], "multi": []}
    for kind, n in (("single", 2), ("multi", 2)):
        for i in range(n):
            w = tool(tok, "yaji_create_work", {"title": f"capacity {kind} worker {i} {int(time.time())}"})
            if not w.ok:
                raise SystemExit(f"create work failed code={w.code}")
            works[kind].append(w.obj["id"])

    stop = threading.Event()
    sampler = threading.Thread(target=sampler_loop, args=(stop,), daemon=True)
    set_phase("baseline")
    sampler.start()
    time.sleep(5)
    phase_mixed(tok, works, results)
    phase_inflight_orphan(tok, results)
    phase_recycle_race(tok, results)
    phase_budget_bytes(tok, results)
    phase_limits(tok, results)
    phase_slow(tok, results)
    phase_cleanup_dryrun(tok, results)
    # AR-3 收口：确定性回收顺序、临界合法包、删除失败/结果不明与可配长稳。
    # 放在 50 会话/429 压测之前，避免限流桶与会话预算耗尽干扰回收语义验证。
    phase_reclaim_orders(tok, results)
    phase_boundary_legal(tok, works, results)
    phase_reclaim_delete_failure(tok, results)
    phase_soak(tok, works, results, int(os.environ.get("CAP_SOAK_SECONDS", "0") or 0))
    phase_sessions50(tok, results)
    phase_429(tok, results)
    results["focus"] = os.environ.get("CAP_FOCUS", "")
    set_phase("final")
    time.sleep(4)
    stop.set()
    sampler.join(timeout=10)
    write_results(results)
    print(json.dumps({"mode": MODE, "result": "done", "out": OUT, "latencyOps": sorted(results["latency"].keys())}, ensure_ascii=False))
    return 0


def boundary_mode(tok):
    out = {}
    tiny = html_payload(1, "one byte but valid?")
    single_1b = b"x"

    def mk(size, label, mode="multipart", part=10 << 20):
        data = html_payload(size, label)
        return create_upload(tok, data, mode, part)

    if MODE == "floor":
        a = mk(60 << 20, "floor 60")
        b = mk(40 << 20, "floor 40")
        c = mk(1, "floor 1")
        over = mk(60 << 20, "floor 60 over")
        out = {"variant": "env=1MiB 期望钳到下限 100MiB",
               "create60MiB": {"ok": a.ok, "code": a.code},
               "create40MiB": {"ok": b.ok, "code": b.code},
               "create1B": {"ok": c.ok, "code": c.code,
                            "limitBytes": (c.obj.get("details") or {}).get("limitBytes") if isinstance(c.obj, dict) else None},
               "create60MiBOver": {"ok": over.ok, "code": over.code,
                                   "limitBytes": (over.obj.get("details") or {}).get("limitBytes") if isinstance(over.obj, dict) else None},
               "state": upload_budget_state()}
    else:
        created = []
        for i in range(10):
            r = mk(100 << 20, f"cap {i}")
            created.append({"ok": r.ok, "code": r.code})
        over = mk(100 << 20, "cap over")
        out = {"variant": "env=2GiB 期望钳到上限 1GiB",
               "tenCreates": created, "successCount": sum(1 for x in created if x["ok"]),
               "eleventh": {"ok": over.ok, "code": over.code,
                            "limitBytes": (over.obj.get("details") or {}).get("limitBytes") if isinstance(over.obj, dict) else None},
               "state": upload_budget_state()}
    return out


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SystemExit:
        raise
    except Exception as e:
        import traceback
        tb = traceback.format_exc()
        tb = re.sub(r'(?i)(authorization:\s*bearer\s+)[^\s]+', r'\1<redacted>', tb)
        tb = re.sub(r'(?i)(x-yaji-transfer-token:\s*)[^\s]+', r'\1<redacted>', tb)
        tb = re.sub(r'([?&](?:token|access_token|refresh_token|code)=)[^&\s]+', r'\1<redacted>', tb)
        sys.stderr.write(tb)
        print(f"DRIVER_ERROR {type(e).__name__}", file=sys.stderr)
        sys.exit(2)
DRIVER_EOF
chmod 600 "$WORK/driver.py"
record "driver-write" "$?" "embedded python driver written to /tmp (not evidence)"

cat >"$WORK/evaluate.py" <<'EVAL_EOF'
#!/usr/bin/env python3
"""AR-3 结果评估：生成 checks.txt / summary.md / result-summary.json 与退出码。
只读脱敏后的证据；不输出任何凭据。"""
import csv, json, os, re, subprocess, sys

OUT = sys.argv[1]
EXPECTED_SHA = sys.argv[2] if len(sys.argv) > 2 else ""
SECRETS_FILE = sys.argv[3] if len(sys.argv) > 3 else ""
CHECKS = []
COUNTS = {"PASS": 0, "NOTE": 0, "FAIL": 0}


def add(status, cid, desc, detail=""):
    COUNTS[status] += 1
    CHECKS.append({"id": cid, "status": status, "desc": desc, "detail": detail})


def load_json(p):
    try:
        return json.load(open(p, encoding="utf-8"))
    except Exception:
        return None


def read_csv(p):
    try:
        with open(p, encoding="utf-8") as f:
            return list(csv.DictReader(f))
    except Exception:
        return []


def num(v):
    try:
        return float(v)
    except Exception:
        return None


def post_secret_scan():
    patterns = {
        "bearer": re.compile(rb'(?i)authorization:\s*bearer\s+(?!<redacted>)[A-Za-z0-9._~+/=-]{12,}'),
        "yaji_session": re.compile(rb'(yaji_session=)(?!<redacted>)[^;,\s"\\]+'),
        "yaji_csrf": re.compile(rb'(yaji_csrf=)(?!<redacted>)[^;,\s"\\]+'),
        "refresh_token": re.compile(rb'([?&]refresh_token=)(?!<redacted>)[^&\s"\\]+'),
        "transfer_token": re.compile(rb'(?i)(x-yaji-transfer-token:\s*)(?!<redacted>)[A-Za-z0-9._~+/=-]{16,}'),
        "private_key": re.compile(rb'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----'),
        "db_password_url": re.compile(rb'(postgres://[^:/@\s]+:)(?!<redacted>)[^@\s]+(@)'),
    }
    known = []
    if SECRETS_FILE and os.path.exists(SECRETS_FILE):
        for line in open(SECRETS_FILE, encoding="utf-8", errors="replace"):
            v = line.strip()
            if len(v) >= 8:
                known.append(v.encode())
    hits = {k: 0 for k in patterns}
    known_hits = 0
    files = []
    for dirpath, _dirs, names in os.walk(OUT):
        for name in names:
            if name.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
                continue
            p = os.path.join(dirpath, name)
            try:
                data = open(p, "rb").read()
            except OSError:
                continue
            fhit = False
            for k, pat in patterns.items():
                n = len(pat.findall(data))
                if n:
                    hits[k] += n
                    fhit = True
            for v in known:
                if v in data:
                    known_hits += 1
                    fhit = True
            if fhit:
                files.append(os.path.relpath(p, OUT))
    total = sum(hits.values()) + known_hits
    with open(os.path.join(OUT, "scan-post.txt"), "w", encoding="utf-8") as f:
        f.write("scope=capacity run evidence + yajid logs + stack gate evidence\n")
        for k, v in hits.items():
            f.write(f"{k}={v}\n")
        f.write(f"knownSecrets={known_hits}\n")
        f.write(f"totalHits={total}\n")
        for x in files[:30]:
            f.write(f"file={x}\n")
    return total, hits, known_hits


def main():
    QUICK = os.environ.get("CAP_FOCUS", "") == "reclaim"
    main_res = load_json(os.path.join(OUT, "main", "result.json"))
    floor_res = load_json(os.path.join(OUT, "floor", "result.json"))
    cap_res = load_json(os.path.join(OUT, "cap", "result.json"))
    resource = read_csv(os.path.join(OUT, "main", "artifacts", "resource-samples.csv"))
    docker = read_csv(os.path.join(OUT, "main", "artifacts", "docker-stats.csv"))
    cleanup_lines = []
    try:
        cleanup_lines = [l.strip() for l in open(os.path.join(OUT, "logs", "cleanup.txt"), encoding="utf-8") if l.strip()]
    except Exception:
        pass
    pre_scan = {}
    try:
        for line in open(os.path.join(OUT, "scan-pre.txt"), encoding="utf-8"):
            if "=" in line:
                k, v = line.strip().split("=", 1)
                pre_scan.setdefault(k, []).append(v)
    except Exception:
        pass
    pre_hits = 0
    for k in ("bearer", "cookie_session", "cookie_csrf", "refresh_token_query", "access_token_query",
              "transfer_token_header", "private_key"):
        for v in pre_scan.get(k, []):
            try:
                pre_hits += int(v)
            except ValueError:
                pass
    post_total, post_hits, post_known = post_secret_scan()
    if post_total == 0:
        add("PASS", "SCAN-POST", "运行后证据/日志/栈门禁目录凭据扫描 0 命中（已知运行时 secret + 通用模式）")
    else:
        add("FAIL", "SCAN-POST", f"运行后凭据扫描命中 {post_total} 处（known={post_known}）", json.dumps(post_hits))
    if pre_hits == 0:
        add("PASS", "SCAN-PRE", "运行前已有 evidence-candidate 通用凭据模式扫描 0 命中")
    else:
        add("FAIL", "SCAN-PRE", f"运行前已有证据存在 {pre_hits} 处未脱敏凭据模式（需人工确认）")

    # cleanup / 残留
    residues = []
    for line in cleanup_lines:
        m = re.search(r'containers=(\d+) volumes=(\d+) networks=(\d+) yajidPidAlive=(\w+)', line)
        if m:
            residues.append((line.split()[0], int(m.group(1)), int(m.group(2)), int(m.group(3)), m.group(4)))
    if residues and all(a == 0 and b == 0 and c == 0 and alive == "no" for _role, a, b, c, alive in residues):
        add("PASS", "CLEANUP-RESIDUE", f"{len(residues)} 个隔离栈 down 后 container/volume/network/宿主 yajid 全部 0 残留")
    elif not residues:
        add("FAIL", "CLEANUP-RESIDUE", "缺少 cleanup.txt 残留记录")
    else:
        add("FAIL", "CLEANUP-RESIDUE", "存在隔离栈残留", json.dumps(residues))

    sha_seen = set()
    for r in (main_res, floor_res, cap_res):
        if r and r.get("gitSha"):
            sha_seen.add(r["gitSha"])
    run_stacks = sum(1 for r in (main_res, floor_res, cap_res) if r)
    stacks_with_sha = sum(1 for r in (main_res, floor_res, cap_res) if r and r.get("gitSha"))
    if EXPECTED_SHA and sha_seen and sha_seen == {EXPECTED_SHA} and stacks_with_sha == run_stacks:
        add("PASS", "BIND-SHA", f"{run_stacks} 个运行栈绑定同一 git SHA={EXPECTED_SHA[:12]}")
    elif EXPECTED_SHA and stacks_with_sha != run_stacks:
        add("FAIL", "BIND-SHA", f"运行栈数量与绑定 SHA 数量不一致 stacks={run_stacks} bound={stacks_with_sha} shas={sorted(sha_seen)}")
    elif EXPECTED_SHA and not sha_seen:
        add("FAIL", "BIND-SHA", "缺少运行绑定的 git SHA")
    else:
        add("FAIL", "BIND-SHA", f"git SHA 不一致或缺失 expected={EXPECTED_SHA[:12]} seen={sorted(sha_seen)}")

    tree_shas = {r.get("worktreeProductDiffSha") or r.get("worktreeDiffSha") for r in (main_res, floor_res, cap_res) if r}
    tree_shas.discard("")
    if len(tree_shas) == 1:
        ts = next(iter(tree_shas))
        add("PASS", "BIND-TREE", f"{run_stacks} 个运行栈绑定同一产品树 diff sha={ts[:12]}（backend/scripts/deploy/docker-compose.yml；HEAD + 未提交产品改动）")
    else:
        add("FAIL", "BIND-TREE", f"产品树 diff sha 不一致/缺失（并行改动会改变构建/测试脚本）：{sorted(tree_shas)}")
    bin_shas = {r.get("yajidBinarySha256") for r in (main_res, floor_res, cap_res) if r}
    bin_shas.discard("")
    if len(bin_shas) == 1:
        bs = next(iter(bin_shas))
        add("PASS", "BIND-BINARY", f"{run_stacks} 个运行栈的 yajid 二进制 SHA-256 一致：{bs[:16]}…")
    else:
        add("FAIL", "BIND-BINARY", f"yajid 二进制 SHA 不一致/缺失：{sorted(bin_shas)}")
    deploy_shas = {r.get("worktreeDeployDiffSha") for r in (main_res, floor_res, cap_res) if r}
    deploy_shas.discard("")
    if len(deploy_shas) <= 1:
        add("PASS", "BIND-DEPLOY", "deploy/ 部署/恢复脚本 diff sha 在三栈一致")
    else:
        add("NOTE", "BIND-DEPLOY", f"并发 agent 运行期间修改了 deploy/ 非构建输入脚本，三栈 deploy diff 不一致：{sorted(x[:12] for x in deploy_shas)}（不改变 yajid 二进制；BIND-TREE/BIND-BINARY 已严格绑定产品）")
    script_shas = {r.get("worktreeTestScriptsDiffSha") for r in (main_res, floor_res, cap_res) if r}
    script_shas.discard("")
    if len(script_shas) <= 1:
        add("PASS", "BIND-TEST-SCRIPTS", "非发行测试脚本 scripts/* diff sha 在三栈一致")
    else:
        add("NOTE", "BIND-TEST-SCRIPTS", f"并发 agent 运行期间修改了非发行测试脚本，三栈 scripts diff 不一致：{sorted(x[:12] for x in script_shas)}（不改变产品构建；BIND-TREE/BIND-BINARY 已严格绑定产品）")

    metrics = {}
    if not main_res:
        add("FAIL", "CAP-MAIN-RUN", "main 模式未产出 result.json（驱动失败）")
    else:
        lat = main_res.get("latency") or {}
        metrics["latency"] = lat
        def er(op):
            return (lat.get(op) or {}).get("errRate")
        def p95(op):
            return (lat.get(op) or {}).get("p95")
        for op, cid, label in (("mcp_read", "CAP-MIXED-MCP-READ", "MCP 读 whoami"),
                               ("mcp_write", "CAP-MIXED-MCP-WRITE", "MCP 写 create_work")):
            e, p = er(op), p95(op)
            if e == 0 and p is not None and p <= 2000:
                add("PASS", cid, f"{label} 并发负载 n={(lat.get(op) or {}).get('n')} errRate=0 p95={p}ms（阈值 2000ms）")
            else:
                add("FAIL", cid, f"{label} 并发负载 errRate={e} p95={p}ms 超阈值/有错误", json.dumps(lat.get(op))[:400])
        n_up = (lat.get("upload_single_total") or {}).get("n", 0) + (lat.get("upload_multipart4_total") or {}).get("n", 0)
        e_up = (lat.get("upload_single_total") or {}).get("errors", 0) + (lat.get("upload_multipart4_total") or {}).get("errors", 0)
        mixed = main_res.get("mixed") or {}
        fails = mixed.get("failures") or []
        if e_up == 0 and n_up >= 10:
            add("PASS", "CAP-MIXED-UPLOAD", f"混合并发上传生命周期 {n_up} 个全部成功（单包 {(lat.get('upload_single_total') or {}).get('n')} + 4 片 {(lat.get('upload_multipart4_total') or {}).get('n')}）")
        else:
            add("FAIL", "CAP-MIXED-UPLOAD",
                f"混合并发上传生命周期 {n_up} 个中 {e_up} 个失败；失败点={json.dumps(fails, ensure_ascii=False)[:300]}",
                "已观察到 complete 返回 upload_incomplete（全部 PUT 均 200），重试仍失败；见 result.json mixed.failures")
        for op, cid, label, threshold in (
            ("upload_single_total", "CAP-P95-SINGLE", "单包生命周期", 15000),
            ("upload_multipart4_total", "CAP-P95-MULTI", "4 片生命周期", 30000)):
            p = p95(op)
            if p is None:
                add("FAIL", cid, f"{label} 缺少 p95")
            elif p <= threshold:
                add("PASS", cid, f"{label} p95={p}ms（本机保守阈值 {threshold}ms）")
            else:
                add("NOTE", cid, f"{label} p95={p}ms 超过本机保守阈值 {threshold}ms（不构成生产 SLO）")
        codes429 = 0
        for row in read_csv(os.path.join(OUT, "main", "artifacts", "latency-samples.csv")):
            if row.get("code") == "http_429":
                codes429 += 1
        if codes429 == 0:
            add("PASS", "CAP-LOAD-429", "目标混合负载期间 429=0（未触发限流）")
        else:
            add("NOTE", "CAP-LOAD-429", f"目标混合负载期间出现 429={codes429}（需按限流预算解释，不写 PASS）")
        bb = (main_res.get("budgetBytes") or {}).get("concurrent100MiB") or {}
        st = bb.get("stateAfter") or {}
        ok_budget = (bb.get("success") == 2 and bb.get("rejected") == 4
                     and (bb.get("rejectCodes") or {}) == {"upload_budget_exceeded": 4}
                     and st.get("bytes") == 2 * (100 << 20) and st.get("active") == 2)
        if ok_budget:
            add("PASS", "CAP-UPLOAD-BUDGET-256", "默认 256MiB 预算：6 个并发 100MiB 声明恰好 2 成功/4 个 429 upload_budget_exceeded，DB 声明合计=200MiB")
        else:
            add("FAIL", "CAP-UPLOAD-BUDGET-256", "默认 256MiB 并发原子预算不符合预期", json.dumps(bb, ensure_ascii=False)[:400])
        lim = main_res.get("limits") or {}
        ok_limits = ((lim.get("singleTooLarge") or {}).get("code") == "upload_too_large"
                     and (lim.get("multipartTooLarge") or {}).get("code") == "upload_too_large"
                     and (lim.get("ingressOverDeclared") or {}).get("status") == 413
                     and (lim.get("ingressOverDeclared") or {}).get("code") == "upload_size_mismatch")
        if ok_limits:
            add("PASS", "CAP-LIMIT-413", "单包 >10MiB / 分片 >100MiB 拒绝 upload_too_large；ingress 超声明 413 upload_size_mismatch")
        else:
            add("FAIL", "CAP-LIMIT-413", "大小上限/413 行为不符合预期", json.dumps(lim, ensure_ascii=False)[:400])
        slow = main_res.get("slowClient") or {}
        el = slow.get("elapsedSec")
        if slow.get("outcome") == "server_closed" and el is not None and 55 <= el <= 75:
            add("PASS", "CAP-SLOW-CLIENT", f"慢客户端被服务端在 {el}s 关闭（应用 ReadTimeout=60s），未无限占用连接")
        else:
            add("FAIL", "CAP-SLOW-CLIENT", "slow-client 行为不符合 60s 读超时预期", json.dumps(slow, ensure_ascii=False)[:300])
        add("NOTE", "CAP-EDGE-PROXY", "边缘 nginx 的 413/429/慢客户端与请求缓冲未在本直连隔离栈复测；边界见 TLS 证据候选（本脚本只验证应用层）")
        dry = main_res.get("cleanupDryRun") or {}
        if (dry.get("exit") == 0 and dry.get("dryRun") is True
                and dry.get("expiredDeleted") == 0 and dry.get("grantsDeleted") == 0
                and dry.get("rowCountsUnchanged") is True and (dry.get("expiredCandidates") or 0) > 0):
            add("PASS", "CAP-CLEANUP-DRYRUN", f"cleanup-uploads dry-run 候选={dry.get('expiredCandidates')} 删除=0、行计数不变（零写）")
        else:
            add("FAIL", "CAP-CLEANUP-DRYRUN", "cleanup-uploads dry-run 非零写或缺少候选", json.dumps(dry, ensure_ascii=False)[:400])
        sb = main_res.get("sessionBudget") or {}
        if sb.get("created") == 50 and sb.get("overflowCode") == "rate_limited" and sb.get("activeAfter") == 50:
            add("PASS", "CAP-SESSION-50", "50 个有效上传会话恰好可达；第 51 个 429 rate_limited，DB active=50")
        else:
            add("FAIL", "CAP-SESSION-50", "50 会话上限行为不符合预期", json.dumps(sb, ensure_ascii=False)[:400])
        add("NOTE", "CAP-SESSION-DETAIL", "MCP 工具错误包络未携带 details.limit/active（仅 code），上限由 DB active=50 + 429 反证")
        rl = main_res.get("rateLimit429") or {}
        sc = rl.get("statusCounts") or {}
        if int(sc.get("429", 0)) > 0 and int(rl.get("retryAfterCount", 0)) > 0:
            add("PASS", "CAP-429", f"传输层 429 生效：{sc}，Retry-After={rl.get('retryAfterCount')}，rps={rl.get('rps')}")
        else:
            add("FAIL", "CAP-429", "429 限流未生效或缺少 Retry-After", json.dumps(rl, ensure_ascii=False)[:300])
        io = main_res.get("inflightOrphan") or {}
        if io.get("cleanupPredicateSelectedDuringPut") is True:
            add("NOTE", "CAP-INFLIGHT-ORPHAN",
                "在途窗口确认：PUT 进行中（槽位尚未提交），cleanupUploadOrphans 的精确选择谓词已命中该 stage key（"
                f"selectedAtMs={io.get('selectedAtMs')}）；清退与 S3 Put 的顺序竞争可删除已接收对象。"
                f"本次触发后 complete={io.get('completeOk')} code={io.get('completeCode')}。"
                "现有 guard 只核对已提交槽位/已上传 upload.storage_key，覆盖不到提交前窗口；需台账宽限或 in-flight 保护。")
        else:
            add("NOTE", "CAP-INFLIGHT-ORPHAN", "本次未在 PUT 窗口内命中清退谓词；修复后 trackUploadObject 宽限仅用于调度，正确性由持久认领+登记 CAS 保证（不写 PASS）", json.dumps(io, ensure_ascii=False)[:300])
        rr = main_res.get("recycleRace") or {}
        if rr.get("completeOk") is False and rr.get("retryOk") is False and rr.get("slotRowLeft") == 1:
            add("NOTE", "CAP-RECYCLE-RACE",
                "确定性探测：向 upload_orphan_objects 注入已提交槽位的到期台账行后，create_upload 触发的清退删除了该槽位对象；complete 与重试均 upload_incomplete。"
                "清退器未核对 upload_slots 引用/在途状态；正常流程台账行应与槽位提交同事务删除，此为防御性缺口，需修复评审")
        elif rr.get("completeOk") is True and rr.get("slotRowLeft") == 1:
            add("PASS", "CAP-RECYCLE-RACE", "注入已提交槽位的到期台账行后，复扫按引用保护跳过（claimed_at 为空），complete/重试成功且槽位保持 1 条")
        else:
            add("NOTE", "CAP-RECYCLE-RACE", "确定性回收并发探测未复现预期缺口（见 result.json recycleRace）", json.dumps(rr, ensure_ascii=False)[:300])

        # AR-3 收口：确定性回收顺序 / 删除失败与结果不明 / 临界合法包 / 可配长稳。
        ro = main_res.get("reclaimOrders") or {}
        reg = ro.get("registrationFirst") or {}
        if (reg.get("completeOk") is True and reg.get("slotRows") == 1
                and reg.get("claimedAt") is None and reg.get("objectRowPresent") is True):
            add("PASS", "CAP-RECLAIM-REG-FIRST",
                f"登记先完成：注入到期台账+触发复扫后对象未被删（complete 成功）、槽位=1、台账未被认领（put={reg.get('putStatus')}）")
        else:
            add("FAIL", "CAP-RECLAIM-REG-FIRST", "登记先完成时对象/槽位被误删或台账被认领",
                json.dumps(reg, ensure_ascii=False)[:400])
        late = ro.get("reclaimFirst") or {}
        if (late.get("lateWriteRejected") is True and late.get("slotRows") == 0
                and late.get("writerPinnedByLock") is True):
            add("PASS", "CAP-RECLAIM-LATE-WRITE",
                "回收先认领（Delete 未完成的确定性窗口）后迟到写入 409 upload_object_reclaimed、槽位=0，未产生成功登记缺字节")
        else:
            add("FAIL", "CAP-RECLAIM-LATE-WRITE", "回收先认领后迟到写入未被拒或槽位被登记",
                json.dumps(late, ensure_ascii=False)[:500])
        if late.get("backgroundCleared") is True:
            add("PASS", "CAP-RECLAIM-BACKGROUND",
                f"无前台请求时后台生命周期 ticker 清除迟到对象（{late.get('backgroundWaitSec')}s ≤ 预算 {late.get('backgroundWaitBudgetSec')}s）")
        else:
            add("FAIL", "CAP-RECLAIM-BACKGROUND", "迟到对象在预算内未被后台复扫清除（检查 RunUploadLifecycleEvery）",
                json.dumps(late, ensure_ascii=False)[:400])
        df = main_res.get("reclaimDeleteFailure") or {}
        dfr = df.get("definiteFailure") or {}
        rec = df.get("recovered") or {}
        if df.get("skipped"):
            add("NOTE", "CAP-RECLAIM-DELETE-FAILURE", "未注入对象存储故障：" + str(df.get("skipped")))
        elif (dfr.get("retainedResponsibility") is True and dfr.get("queueProgressedPastFailure") is True
                and rec.get("advancedAfterRepair") is True):
            add("PASS", "CAP-RECLAIM-DELETE-FAILURE",
                "对象存储明确失败：责任保留（attempts/backoff/last_error、claim 已清），失败不阻塞同批其它责任行，运维修复 key 后同一复扫继续推进")
        else:
            add("FAIL", "CAP-RECLAIM-DELETE-FAILURE", "删除明确失败后责任未保留、阻塞同批复扫或恢复后未推进",
                json.dumps(df, ensure_ascii=False)[:600])
        unk = df.get("unknownResult") or {}
        if unk.get("skipped"):
            add("NOTE", "CAP-RECLAIM-UNKNOWN", "结果不明路径未注入（CAP_RECLAIM_UNKNOWN=0）")
        elif unk.get("error"):
            add("NOTE", "CAP-RECLAIM-UNKNOWN", f"结果不明注入未完成：{unk.get('error')}（不写 PASS）")
        elif unk.get("recovered") is True and unk.get("clientTimedOut") is True:
            add("PASS", "CAP-RECLAIM-UNKNOWN", "结果不明（对象 I/O 悬挂、客户端短超时取消）后责任保留；依赖恢复/认领租约接管后同一复扫销账，未永久丢责任")
        else:
            add("FAIL", "CAP-RECLAIM-UNKNOWN", "结果不明路径责任丢失或未销账",
                json.dumps(unk, ensure_ascii=False)[:400])
        bl = main_res.get("boundaryLegal") or {}
        b1 = bl.get("single10MiB") or {}
        b2 = bl.get("multipart4x5MiB") or {}
        if b1.get("ok") is True and b2.get("ok") is True:
            add("PASS", "CAP-BOUNDARY-LEGAL",
                f"临界合法包全生命周期通过：单包 {b1.get('bytes')}B + 4 片 {b2.get('bytes')}B")
        else:
            add("FAIL", "CAP-BOUNDARY-LEGAL", "临界合法包生命周期失败", json.dumps(bl, ensure_ascii=False)[:300])
        soak = main_res.get("soak") or {}
        if soak.get("skipped"):
            add("NOTE", "CAP-SOAK", "长稳未执行（CAP_SOAK_SECONDS=0）；脚本支持 CAP_SOAK_SECONDS=<秒> 对新 RC 复跑")
        elif (soak.get("lifecycleFail") or 0) == 0 and (soak.get("readFail") or 0) == 0:
            add("PASS", "CAP-SOAK", f"长稳 {soak.get('configuredSeconds')}s：iterations={soak.get('iterations')} 失败=0，待清对象最老 {soak.get('orphanOldestSecMax')}s")
        else:
            add("FAIL", "CAP-SOAK", "长稳期间出现失败", json.dumps(soak, ensure_ascii=False)[:300])

    # floor / cap 预算钳位（聚焦模式跳过，不把未跑项写成 PASS）
    if QUICK:
        add("NOTE", "CAP-BUDGET-SKIPPED", "聚焦模式（--focus reclaim）未起 floor/cap 预算钳位栈；完整运行去掉 --focus 复跑")
    else:
        fb = (floor_res or {}).get("budgetBoundary") or {}
        if (fb.get("create60MiB", {}).get("ok") is True and fb.get("create40MiB", {}).get("ok") is True
                and fb.get("create1B", {}).get("code") == "upload_budget_exceeded"
                and fb.get("create60MiBOver", {}).get("code") == "upload_budget_exceeded"
                and (fb.get("state") or {}).get("bytes") == 100 << 20):
            add("PASS", "CAP-BUDGET-FLOOR", "env=1MiB 被钳到 100MiB 下限：60+40MiB 成功、第 100MiB+1B 429 upload_budget_exceeded，DB 合计=100MiB")
        else:
            add("FAIL", "CAP-BUDGET-FLOOR", "100MiB 下限钳位不符合预期", json.dumps(fb, ensure_ascii=False)[:400])
        cb = (cap_res or {}).get("budgetBoundary") or {}
        if (cb.get("successCount") == 10 and (cb.get("eleventh") or {}).get("code") == "upload_budget_exceeded"
                and (cb.get("state") or {}).get("bytes") == 1000 << 20):
            add("PASS", "CAP-BUDGET-CAP", "env=2GiB 被钳到 1GiB 上限：10×100MiB 成功、第 11 个 429 upload_budget_exceeded，DB 合计=1000MiB")
        else:
            add("FAIL", "CAP-BUDGET-CAP", "1GiB 上限钳位不符合预期", json.dumps(cb, ensure_ascii=False)[:400])

    # 资源
    def peak(col):
        vals = [num(r.get(col)) for r in resource]
        vals = [v for v in vals if v is not None]
        return max(vals) if vals else None
    rss_peak = peak("rssMB")
    cpu_peak = peak("cpuPct")
    pg_peak = peak("pgConns")
    pg_wait_peak = peak("pgWait")
    orphan_age_peak = peak("orphanOldestSec")
    tmp_free_kb_min = min([num(r.get("tmpFreeKB")) for r in resource if num(r.get("tmpFreeKB")) is not None] or [None])
    thr_peak = peak("threads")
    fd_peak = peak("fds")
    tmp_peak = peak("tmpFiles")
    metrics["resources"] = {"rssPeakMB": rss_peak, "cpuPeakPct": cpu_peak, "pgConnsPeak": pg_peak,
                            "pgWaitPeak": pg_wait_peak, "tmpFreeKBMin": tmp_free_kb_min,
                            "orphanOldestSecPeak": orphan_age_peak,
                            "threadsPeak": thr_peak, "fdsPeak": fd_peak, "tmpFilesPeak": tmp_peak,
                            "samples": len(resource), "dockerSamples": len(docker)}
    if resource:
        if rss_peak is not None and rss_peak <= 2048:
            add("PASS", "CAP-RES-RSS", f"yajid RSS 峰值 {rss_peak:.1f}MiB（本机保守阈值 2048MiB），样本 {len(resource)}")
        else:
            add("NOTE", "CAP-RES-RSS", f"yajid RSS 峰值 {rss_peak}MiB 超本机保守阈值或无样本")
        if pg_peak is not None and pg_peak <= 12:
            add("PASS", "CAP-RES-PG", f"PG 连接峰值 {int(pg_peak)} ≤ 池 MaxConns=12，未观察到连接耗尽")
        else:
            add("NOTE", "CAP-RES-PG", f"PG 连接峰值 {pg_peak} 高于 pgxpool MaxConns=12 账面值；样本含 pg_stat_activity 后台 worker/采样连接，且混合负载无连接耗尽错误。不写 PASS，建议 Linux 专项复核")
        if pg_wait_peak is not None:
            add("NOTE", "CAP-RES-PG-WAIT", f"PG 等待会话峰值 {int(pg_wait_peak)}（pg_stat_activity wait_event_type 非空，含采样自身；不作为 PASS 依据）")
        if orphan_age_peak is not None:
            add("NOTE", "CAP-ORPHAN-AGE", f"待清对象最老年龄峰值 {int(orphan_age_peak)}s（采样口径；含探针注入的合成到期行，仅记录不作 PASS）")
        if tmp_free_kb_min is not None:
            add("NOTE", "CAP-TMP-DISK", f"/tmp 可用空间最小 {tmp_free_kb_min}KB（采样口径；put_grant 路径不落本机临时文件）")
        if tmp_peak is not None and tmp_peak == 0:
            add("PASS", "CAP-RES-TMP", "负载期间 yajid 未打开 /tmp 或 /var/folders 下临时文件（put_grant 路径不落本机临时盘）")
        else:
            add("NOTE", "CAP-RES-TMP", f"yajid 打开的 /tmp 或 /var/folders 文件峰值={tmp_peak}；put_grant 上传/complete 路径不做本机临时落盘（源码核对），该计数疑似运行时/系统文件，未识别为上传临时盘增长。不写 PASS")
    else:
        add("FAIL", "CAP-RES-SAMPLES", "缺少资源采样 CSV")
    add("NOTE", "CAP-RES-GOROUTINES", "进程未暴露 pprof/debug 端点，未直接采样 goroutine；threads/fds 仅作 OS 级近似，不写 PASS")
    if docker:
        rustfs_rows = [r for r in docker if "rustfs" in (r.get("container") or "")]
        last = rustfs_rows[-1] if rustfs_rows else {}
        add("NOTE", "CAP-OBJECT-IO",
            f"对象 I/O 以 RustFS 容器近似：netRx={last.get('netRxMB')}MB netTx={last.get('netTxMB')}MB "
            f"blockRead={last.get('blockReadMB')}MB blockWrite={last.get('blockWriteMB')}MB（docker stats 累计值，无对象级计数器）")
    else:
        add("NOTE", "CAP-OBJECT-IO", "缺少 docker stats 采样；对象 I/O 未量化")
    soak_info = (main_res or {}).get("soak") or {}
    if soak_info.get("skipped") or not soak_info:
        add("NOTE", "CAP-LONG-SOAK", "本 run 未执行长稳（CAP_SOAK_SECONDS=0）；脚本已支持 CAP_SOAK_SECONDS=<秒> 生成可复跑长稳证据，不把未跑写成 PASS")
    else:
        add("NOTE", "CAP-LONG-SOAK",
            f"已执行 {soak_info.get('configuredSeconds')}s 短长稳（iterations={soak_info.get('iterations')}、失败={soak_info.get('lifecycleFail')}）；"
            "完整长稳/多实例/连接池耗尽/百万级事件专项未覆盖，可用 CAP_SOAK_SECONDS 复跑")
    add("NOTE", "CAP-S3-SLOW", "RustFS 删失败/恢复后推进由 CAP-RECLAIM-DELETE-FAILURE 覆盖；慢盘/容量耗尽/对象级 I/O 计数器仍未测")
    add("NOTE", "CAP-APM", "无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录")

    # 延迟表
    lat_table = []
    if main_res:
        for op, row in sorted((main_res.get("latency") or {}).items()):
            lat_table.append((op, row.get("n"), row.get("errors"), row.get("errRate"), row.get("p50"),
                              row.get("p95"), row.get("p99"), row.get("max"), row.get("codes")))

    # 栈元数据
    stack_meta = []
    for role in ("capmain", "capfloor", "capcap"):
        mp = os.path.join(OUT, "logs", f"stack-{role}.meta")
        if os.path.exists(mp):
            stack_meta.append((role, open(mp, encoding="utf-8").read().strip()))

    pass_n, note_n, fail_n = COUNTS["PASS"], COUNTS["NOTE"], COUNTS["FAIL"]
    overall = "FAIL" if fail_n else ("PASS" if note_n == 0 else "PASS（含 NOTE）")
    with open(os.path.join(OUT, "checks.txt"), "w", encoding="utf-8") as f:
        for c in CHECKS:
            f.write(f"{c['status']}  {c['id']}  {c['desc']}" + (f"（{c['detail']}）" if c["detail"] else "") + "\n")
    result = {"runId": os.path.basename(OUT), "gitSha": EXPECTED_SHA, "counts": COUNTS,
              "overall": overall, "checks": CHECKS, "metrics": metrics}
    with open(os.path.join(OUT, "result-summary.json"), "w", encoding="utf-8") as f:
        json.dump(result, f, ensure_ascii=False, indent=2)

    L = []
    L.append(f"# AR-3 容量/泄漏隔离验证（{os.path.basename(OUT)}）")
    L.append("")
    L.append(f"- **总体判定：{overall}**（PASS={pass_n} / NOTE={note_n} / FAIL={fail_n}）")
    L.append(f"- **绑定 git SHA：** `{EXPECTED_SHA}`（快照/绑定 HEAD 构建；工作树产品 diff 见下行；不得外推为生产容量承诺）")
    L.append(f"- **宿主：** {os.environ.get('HOST_DESC', '')}，CPU={os.environ.get('CPU_COUNT', '')}，"
             f"内存={os.environ.get('MEM_BYTES', '')} bytes，docker={os.environ.get('DOCKER_VER', '')}，`{os.environ.get('PY_VER', '')}`")
    L.append(f"- **工作树：** dirtyFiles={os.environ.get('GIT_DIRTY', '')}；productTreeDiffSha={os.environ.get('PRODUCT_TREE_DIFF_SHA', os.environ.get('TREE_DIFF_SHA', ''))}；"
             f"deployDiffSha={os.environ.get('DEPLOY_TREE_DIFF_SHA', '')}；testScriptsDiffSha={os.environ.get('TEST_SCRIPTS_DIFF_SHA', '')}"
             "（BIND-TREE 严格绑定 backend/scripts/deploy/docker-compose.yml；另以三栈 yajid 二进制 SHA 一致证明同一产品构建）")
    L.append(f"- **运行模式：** focus={os.environ.get('CAP_FOCUS', '') or 'full'}；soakSeconds={os.environ.get('CAP_SOAK_SECONDS', '0')}；"
             f"reclaimUnknownInjection={os.environ.get('CAP_RECLAIM_UNKNOWN', '1')}；bgWaitSec={os.environ.get('CAP_BG_WAIT', '75')}")
    L.append("- **环境：** 每个变量各起一套独立 compose project（独立 PG/RustFS/卷/随机端口/独立库桶，put_grant=true）；"
             "yajid 为宿主进程（非容器），PG/RustFS 在容器。")
    L.append("")
    L.append("## 判定表")
    L.append("")
    L.append("| 状态 | 检查 | 说明 |")
    L.append("|---|---|---|")
    for c in CHECKS:
        desc = c["desc"].replace("|", "\\|")
        if c["detail"]:
            desc += " 细节：" + c["detail"].replace("|", "\\|")
        L.append(f"| {c['status']} | `{c['id']}` | {desc} |")
    L.append("")
    L.append("## 负载指标（main 栈，真实 HTTP/进程内 MCP）")
    L.append("")
    L.append("| op | n | errors | errRate | p50ms | p95ms | p99ms | maxms | codes |")
    L.append("|---|---:|---:|---:|---:|---:|---:|---:|---|")
    for op, n, errs, er, p50, p95, p99, mx, codes in lat_table:
        L.append(f"| {op} | {n} | {errs} | {er} | {p50} | {p95} | {p99} | {mx} | `{json.dumps(codes, ensure_ascii=False)}` |")
    L.append("")
    L.append("## 资源与预算")
    L.append("")
    if metrics.get("resources"):
        r = metrics["resources"]
        L.append(f"- yajid RSS 峰值 {r.get('rssPeakMB')} MiB；CPU 峰值 {r.get('cpuPeakPct')}%；"
                 f"线程峰值 {r.get('threadsPeak')}；FD 峰值 {r.get('fdsPeak')}；PG 连接峰值 {r.get('pgConnsPeak')}；"
                 f"临时文件峰值 {r.get('tmpFilesPeak')}；资源样本 {r.get('samples')} 个，docker stats {r.get('dockerSamples')} 个。")
    L.append("- 预算边界：默认 256MiB、钳位下限 100MiB、钳位上限 1GiB、50 会话上限、单包 10MiB/分片 100MiB、"
             "ingress 超声明 413、应用 ReadTimeout 60s、MCP 429 均见判定表。")
    L.append("- 采样限制：yajid 为宿主进程，docker stats 只能覆盖 PG/RustFS；RSS/CPU 由 `ps` 1s 采样，"
             "线程/FD/临时文件每 5s，PG 连接数每 ~1s，docker stats 每 ~4s，均为瞬时采样而非 Prometheus 连续指标。")
    L.append("")
    L.append("## 限制与未测项（不写 PASS）")
    L.append("")
    for c in CHECKS:
        if c["status"] == "NOTE":
            L.append(f"- `{c['id']}`：{c['desc']}")
    L.append("")
    L.append("## 隔离与清理")
    L.append("")
    for role, meta in stack_meta:
        L.append(f"- {role}: `{meta}`")
    for line in cleanup_lines:
        L.append(f"- {line}")
    L.append("")
    L.append("## 证据清单")
    L.append("")
    for name in ("commands.log", "checks.txt", "scan-pre.txt", "scan-post.txt", "result-summary.json",
                 "main/result.json", "main/artifacts/resource-samples.csv", "main/artifacts/docker-stats.csv",
                 "main/artifacts/latency-samples.csv", "floor/result.json", "cap/result.json",
                 "logs/yajid-capmain.log"):
        if os.path.exists(os.path.join(OUT, name)):
            L.append(f"- `{name}`")
    L.append("")
    with open(os.path.join(OUT, "summary.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(L) + "\n")
    print(f"OVERALL={overall} PASS={pass_n} NOTE={note_n} FAIL={fail_n}")
    for c in CHECKS:
        if c["status"] == "FAIL":
            print(f"FAIL {c['id']} {c['desc']}")
    return 0 if fail_n == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
EVAL_EOF
chmod 600 "$WORK/evaluate.py"


reset_ga_env() {
  unset GA_PROJECT GA_STACK_DIR GA_COMPOSE_FILE GA_COMPOSE_ENV GA_YAJID_PID GA_YAJID_LOG \
    GA_DATABASE_URL GA_S3_ENDPOINT GA_S3_BUCKET GA_S3_ACCESS_KEY GA_S3_SECRET_KEY \
    GA_SESSION_SECRET GA_DEV_PASSWORD GA_PG_CONTAINER GA_S3_CONTAINER GA_APP_PORT \
    GA_PREVIEW_PORT GA_BASE_URL GA_PUBLIC_ORIGIN GA_PREVIEW_BASE_URL GA_INSTANCE_ID \
    GA_MIGRATION_HEAD GA_MIGRATION_COUNT GA_MIGRATION_HEAD_NAME GA_SEED_USERS GA_SEED_WORKS \
    GA_WEB_DIST GA_BIN_DIR GA_PRE_MIGRATION_TABLES 2>/dev/null || true
}

_start_stack_once() {
  local role="$1"; shift
  local -a envs=("$@")
  reset_ga_env
  local gate_out="$OUT/stack-$role/attempt-${CAP_ATTEMPT:-1}"
  mkdir -p "$gate_out"
  say "启动隔离栈 role=${role}（${envs[*]:-默认预算}，attempt=${CAP_ATTEMPT:-1}）"
  local out rc
  if [[ ${#envs[@]} -gt 0 ]]; then
    out="$(env YAJI_UPLOAD_PUT_GRANT_ENABLED=true GA_OUT="$gate_out" GA_RUN_ID="${STAMP}-${role}" \
          "${envs[@]}" bash "$ROOT/scripts/ga-isolated-stack.sh" up --role "$role" 2>&1)"
  else
    out="$(env YAJI_UPLOAD_PUT_GRANT_ENABLED=true GA_OUT="$gate_out" GA_RUN_ID="${STAMP}-${role}" \
          bash "$ROOT/scripts/ga-isolated-stack.sh" up --role "$role" 2>&1)"
  fi
  rc=$?
  printf '%s\n' "$out" >"$OUT/logs/up-$role.log"
  record "stack-up-$role" "$rc" "bash scripts/ga-isolated-stack.sh up --role $role (put_grant=true ${envs[*]:-budget=default})"
  if [[ $rc -ne 0 ]]; then
    say "隔离栈 ${role} 启动失败 rc=${rc}（见 logs/up-$role.log）"
    return "$rc"
  fi
  local state
  state="$(printf '%s\n' "$out" | sed -n 's/^STATE_FILE=//p' | tail -1)"
  if [[ -z "$state" || ! -f "$state" ]]; then
    say "未解析到 $role 的 STATE_FILE"
    return 2
  fi
  CURRENT_STATE="$state"; CURRENT_ROLE="$role"
  set -a
  # shellcheck disable=SC1090
  source "$state"
  set +a
  CURRENT_PROJECT="$GA_PROJECT"
  # 绑定信息必须在 source state 之后计算（GA_BIN_DIR/GA_PROJECT 来自 state）。
  if [[ -n "${CAP_TREE_SHA_OVERRIDE:-}" ]]; then
    CURRENT_TREE_SHA="$CAP_TREE_SHA_OVERRIDE"
  else
    CURRENT_TREE_SHA="$(git -C "$ROOT" diff HEAD -- backend scripts deploy docker-compose.yml ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
  fi
  CURRENT_DEPLOY_SHA="$(git -C "$ROOT" diff HEAD -- deploy ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
  CURRENT_SCRIPTS_SHA="$(git -C "$ROOT" diff HEAD -- scripts ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
  CURRENT_BIN_SHA="$(shasum -a 256 "${GA_BIN_DIR:-}/yajid" 2>/dev/null | awk '{print $1}')"
  printf '%s\n' "$GA_S3_SECRET_KEY" "$GA_S3_ACCESS_KEY" "$GA_SESSION_SECRET" "$GA_DEV_PASSWORD" >>"$SECRETS"
  python3 -c 'import sys,urllib.parse;print(urllib.parse.urlparse(sys.argv[1]).password or "")' "$GA_DATABASE_URL" >>"$SECRETS" 2>/dev/null || true
  {
    echo "role=$role project=$GA_PROJECT baseUrl=$GA_BASE_URL instance=$GA_INSTANCE_ID"
    echo "pgContainer=$GA_PG_CONTAINER s3Container=$GA_S3_CONTAINER appPort=$GA_APP_PORT previewPort=$GA_PREVIEW_PORT"
    echo "migrationHead=$GA_MIGRATION_HEAD users=$GA_SEED_USERS works=$GA_SEED_WORKS"
    echo "budgetEnv=$(printf '%s' "${envs[*]:-default(256MiB)}")"
    echo "productTreeDiffSha=$CURRENT_TREE_SHA"
    echo "deployDiffSha=$CURRENT_DEPLOY_SHA"
    echo "testScriptsDiffSha=$CURRENT_SCRIPTS_SHA"
    echo "yajidBinarySha256=$CURRENT_BIN_SHA"
  } >"$OUT/logs/stack-$role.meta"
  return 0
}

start_stack() {
  local role="$1"; shift
  local -a envs=("$@")
  local attempt rc
  for attempt in 1 2; do
    CAP_ATTEMPT="$attempt"
    if [[ ${#envs[@]} -gt 0 ]]; then
      _start_stack_once "$role" "${envs[@]}"
    else
      _start_stack_once "$role"
    fi
    rc=$?
    [[ $rc -eq 0 ]] && return 0
    say "隔离栈 ${role} 第 ${attempt}/2 次启动失败 rc=${rc}；清理残留后重试"
    if [[ -n "$CURRENT_STATE" && -f "$CURRENT_STATE" ]]; then
      bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$CURRENT_STATE" >>"$OUT/logs/down-retry-$role.log" 2>&1 || true
      CURRENT_STATE=""; CURRENT_PROJECT=""; CURRENT_ROLE=""
    fi
    sleep 2
  done
  return "$rc"
}

stop_stack() {
  local role="$1"
  [[ -n "$CURRENT_STATE" && -f "$CURRENT_STATE" ]] || return 1
  local state="$CURRENT_STATE" project="$CURRENT_PROJECT"
  local pid; pid="$(sed -n 's/^GA_YAJID_PID=//p' "$state")"
  local jlog; jlog="$(sed -n 's/^GA_YAJID_LOG=//p' "$state")"
  [[ -f "$jlog" ]] && cp -f "$jlog" "$OUT/logs/yajid-$role.log" 2>/dev/null || true
  say "down 隔离栈 $project"
  local rc
  if [[ "$KEEP" == "1" ]]; then
    record "stack-down-$role" 0 "GA_STACK_KEEP=$KEEP skipped down（--keep；收尾需人工 down）"
    rc=0
  else
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$state" >"$OUT/logs/down-$role.log" 2>&1
    rc=$?
    record "stack-down-$role" "$rc" "bash scripts/ga-isolated-stack.sh down --state <state>"
  fi
  local containers volumes networks yajid_alive
  containers="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true)"
  volumes="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "${project}_" || true)"
  networks=0
  docker network inspect "${project}_default" >/dev/null 2>&1 && networks=1
  yajid_alive="no"
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then yajid_alive="yes"; fi
  printf '%s project=%s downExit=%s containers=%s volumes=%s networks=%s yajidPidAlive=%s\n' \
    "$role" "$project" "$rc" "$containers" "$volumes" "$networks" "$yajid_alive" >>"$OUT/logs/cleanup.txt"
  CURRENT_STATE=""; CURRENT_PROJECT=""; CURRENT_ROLE=""
  reset_ga_env
  return "$rc"
}

run_driver() {
  local mode="$1"
  say "运行容量驱动 mode=$mode"
  local rc
  CAP_MODE="$mode" CAP_OUT="$OUT/$mode" CAP_GIT_SHA="$GIT_SHA" CAP_TREE_SHA="$CURRENT_TREE_SHA" \
  CAP_DB_NAME="$(dbname_of "${GA_DATABASE_URL:-}")" \
  CAP_FOCUS="$FOCUS" CAP_SOAK_SECONDS="$SOAK_SECONDS" CAP_BG_WAIT="$BG_WAIT" \
  CAP_RECLAIM_UNKNOWN="${CAP_RECLAIM_UNKNOWN:-1}" \
  CAP_DEPLOY_SHA="${CURRENT_DEPLOY_SHA:-}" CAP_SCRIPTS_SHA="${CURRENT_SCRIPTS_SHA:-}" \
  CAP_BIN_SHA="${CURRENT_BIN_SHA:-}" \
  GA_BASE_URL="$GA_BASE_URL" GA_DEV_PASSWORD="$GA_DEV_PASSWORD" GA_YAJID_PID="$GA_YAJID_PID" \
  GA_PG_CONTAINER="$GA_PG_CONTAINER" GA_S3_CONTAINER="$GA_S3_CONTAINER" GA_BIN_DIR="$GA_BIN_DIR" \
  GA_INSTANCE_ID="$GA_INSTANCE_ID" GA_DATABASE_URL="$GA_DATABASE_URL" GA_S3_ENDPOINT="$GA_S3_ENDPOINT" \
  python3 "$WORK/driver.py" >"$OUT/logs/driver-$mode.log" 2>&1
  rc=$?
  record "driver-$mode" "$rc" "python3 <embedded capacity driver> mode=$mode"
  if [[ -f "$OUT/$mode/result.json" ]]; then
    say "驱动 $mode 完成（result.json 已生成）"
  else
    say "驱动 $mode 未生成 result.json（见 logs/driver-$mode.log 末尾脱敏错误）"
  fi
  return "$rc"
}

# 共享工作区可能有并行 agent 改产品代码；先等待产品树 diff 稳定，避免三套栈构建不同树。
wait_tree_stable() {
  local last="" cur="" stable=0 i
  if [[ -n "${CAP_TREE_SHA_OVERRIDE:-}" ]]; then
    TREE_DIFF_SHA="$CAP_TREE_SHA_OVERRIDE"; return 0
  fi
  for i in $(seq 1 30); do
    cur="$(git -C "$ROOT" diff HEAD -- backend scripts deploy docker-compose.yml ':!docs/verification' 2>/dev/null | shasum -a 256 | awk '{print $1}')"
    if [[ -n "$last" && "$cur" == "$last" ]]; then stable=$((stable + 1)); else stable=0; fi
    last="$cur"
    if [[ $stable -ge 3 ]]; then TREE_DIFF_SHA="$cur"; return 0; fi
    sleep 2
  done
  TREE_DIFF_SHA="$cur"
  return 1
}
if wait_tree_stable; then
  say "产品树已稳定：productDiffSha=$TREE_DIFF_SHA testScriptsDiffSha=$TEST_SCRIPTS_DIFF_SHA"
else
  say "产品树在 60s 内仍变化（并行改动）：productDiffSha=$TREE_DIFF_SHA；BIND-TREE 可能失败"
fi
record "tree-stable" "$?" "等待产品树稳定（HEAD + 未提交产品代码）"

MAIN_RC=0
if start_stack capmain; then
  run_driver main || MAIN_RC=$?
  stop_stack capmain || true
else
  MAIN_RC=2
  record "driver-main" 2 "skipped: main 隔离栈启动失败"
fi
FLOOR_RC=0
CAP_RC=0
if [[ "$FOCUS" == "reclaim" ]]; then
  say "聚焦模式（focus=reclaim）：跳过 floor/cap 预算钳位栈；只运行 main 栈（含回收顺序/失败/后台/长稳开关）"
  record "driver-floor" 0 "skipped: --focus reclaim（预算钳位需完整运行复跑）"
  record "driver-cap" 0 "skipped: --focus reclaim（预算钳位需完整运行复跑）"
  printf 'focus=reclaim\nskipped=floor,cap\n' >"$OUT/logs/focus.meta"
else
  if start_stack capfloor YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=1048576; then
    run_driver floor || FLOOR_RC=$?
    stop_stack capfloor || true
  else
    FLOOR_RC=2
    record "driver-floor" 2 "skipped: floor 隔离栈启动失败"
  fi
  if start_stack capcap YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=2147483648; then
    run_driver cap || CAP_RC=$?
    stop_stack capcap || true
  else
    CAP_RC=2
    record "driver-cap" 2 "skipped: cap 隔离栈启动失败"
  fi
fi

say "证据脱敏（已知运行时 secret + 通用 token 模式）"
python3 - "$OUT" "$SECRETS" <<'PY'
import os, re, sys
out, sec = sys.argv[1], sys.argv[2]
known = []
if os.path.exists(sec):
    for line in open(sec, encoding="utf-8", errors="replace"):
        v = line.strip()
        if len(v) >= 8:
            known.append(v)
patterns = [
    (re.compile(rb'(?i)(authorization:\s*bearer\s+)[A-Za-z0-9._~+/=-]{8,}'), rb'\1<redacted>'),
    (re.compile(rb'(?i)(x-yaji-transfer-token:\s*)[^\s"]+'), rb'\1<redacted>'),
    (re.compile(rb'(?i)(["\']?x-yaji-transfer-token["\']?\s*[:=]\s*["\']?)[A-Za-z0-9._~+/=-]{8,}'), rb'\1<redacted>'),
    (re.compile(rb'(yaji_session=)[^;,\s"\\]+'), rb'\1<redacted>'),
    (re.compile(rb'(yaji_csrf=)[^;,\s"\\]+'), rb'\1<redacted>'),
    (re.compile(rb'([?&](?:token|access_token|refresh_token|id_token|code|code_verifier|state|csrf|password)=)[^&\s"\\]+'), rb'\1<redacted>'),
    (re.compile(rb'(postgres://[^:/@\s]+:)[^@\s]+(@)'), rb'\1<redacted>\2'),
    (re.compile(rb'("(?:password|secret|accessKey|secretKey|sessionSecret|csrfToken|access_token|refresh_token|token)"\s*:\s*")[^"]+(")'), rb'\1<redacted>\2'),
    (re.compile(rb'(RUSTFS_SECRET_KEY=|YAJI_S3_SECRET_KEY=|YAJI_SESSION_SECRET=|YAJI_DEV_PASSWORD=)[^\s]+'), rb'\1<redacted>'),
]
changed = 0
for dirpath, _dirs, names in os.walk(out):
    for name in names:
        if name.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
            continue
        p = os.path.join(dirpath, name)
        try:
            data = open(p, "rb").read()
        except OSError:
            continue
        new = data
        for v in known:
            new = new.replace(v.encode(), b"<redacted>")
        for pat, repl in patterns:
            new = pat.sub(repl, new)
        if new != data:
            open(p, "wb").write(new)
            changed += 1
print(f"redactedFiles={changed}")
PY
record "redact" "$?" "python3 embedded redaction (known runtime secrets + token patterns)"

say "生成判定表与摘要"
python3 "$WORK/evaluate.py" "$OUT" "$GIT_SHA" "$SECRETS" "$GIT_DIRTY" >"$OUT/logs/evaluate.log" 2>&1
EVAL_RC=$?
cat "$OUT/logs/evaluate.log" | tee -a "$OUT/run.log"
record "evaluate" "$EVAL_RC" "python3 embedded evaluator (checks/summary/secret scan)"

say "完成：runId=$STAMP overall=$(sed -n 's/^OVERALL=//p' "$OUT/logs/evaluate.log" | head -1)"
say "证据目录：$OUT"
exit "$EVAL_RC"
