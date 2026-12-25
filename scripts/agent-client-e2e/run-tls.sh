#!/usr/bin/env bash
# =============================================================================
# A6-TLS：真实客户端（Claude Code 2.1.318 / Codex CLI 0.173.0）经隔离 TLS
# 入口的端到端验收。
#
# 架构（每个客户端各起一套独立 TLS 夹具）：
#   client --https（自签 CA）--> edge nginx（127.0.0.1:随机端口）
#          --compose 私网--> frontend nginx --> 隔离 ga-isolated-stack 的 yajid
#
# 与 run.sh（明文基线）的区别：
#   - 栈来自 scripts/mcp-tls-proxy.sh up（edge TLS + 内层 frontend + 独立 yajid）；
#   - 客户端 MCP URL / OAuth token 端点 / 匿名下载全部走 https canonical origin；
#   - CA 信任只通过进程环境变量注入（不关闭校验、不改系统信任、不改 /etc/hosts）：
#       SSL_CERT_FILE / NODE_EXTRA_CA_CERTS / CODEX_CA_CERTIFICATE /
#       CURL_CA_BUNDLE / REQUESTS_CA_BUNDLE = <run>/certs/ca.crt
#   - 证据额外记录 TLS 事实（CA SHA、握手版本、两跳头、无 CA 拒绝、明文入口拒绝、
#     edge access log 中的真实 POST /mcp、PUT ingress、GET dist）。
#
# 用法：
#   bash scripts/agent-client-e2e/run-tls.sh [options]
#
# 选项：
#   --client cc|codex|both   运行哪些客户端（默认 both）
#   --work-root DIR          客户端工作目录根（默认 /tmp/yaji-agent-client-tls-e2e-<ts>）
#   --evidence-root DIR      证据输出根（默认 docs/.../evidence-candidate/clients-tls）
#   --timeout-min N          单个客户端 Agent 运行超时分钟（默认 60）
#   --tls-host H             TLS 主机名（默认 127.0.0.1；证书含 DNS/IP SAN）
#   --keep                   保留 TLS 夹具（打印 STATE_FILE），默认收尾 down
#   --keep-auth              保留客户端登录态/配置（默认清理）
#   --summarize-only         仅按已有证据重生成 summary.json/summary.md（不跑夹具）
#   -h, --help
#
# 退出码：0 全部客户端 PASS；1 存在 FAIL/BLOCKED；2 前置或 TLS 夹具启动失败。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT" || exit 2

CLIENTS="both"
WORK_ROOT=""
EVIDENCE_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-tls"
TIMEOUT_MIN=60
KEEP=0
KEEP_AUTH=0
SUMMARIZE_ONLY=0
TLS_HOST="${E2E_TLS_HOST:-127.0.0.1}"

CLAUDE_BIN="${E2E_CLAUDE_BIN:-$HOME/.local/bin/claude}"
CODEX_BIN="${E2E_CODEX_BIN:-$HOME/.nvm/versions/node/v24.19.0/bin/codex}"
export E2E_CLAUDE_BIN="$CLAUDE_BIN" E2E_CODEX_BIN="$CODEX_BIN"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --client) CLIENTS="$2"; shift 2 ;;
    --work-root) WORK_ROOT="$2"; shift 2 ;;
    --evidence-root) EVIDENCE_ROOT="$2"; shift 2 ;;
    --timeout-min) TIMEOUT_MIN="$2"; shift 2 ;;
    --tls-host) TLS_HOST="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --keep-auth) KEEP_AUTH=1; shift ;;
    --summarize-only) SUMMARIZE_ONLY=1; shift ;;
    -h|--help) sed -n '2,34p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

case "$CLIENTS" in both|cc|codex) : ;; *) echo "--client 只能是 both/cc/codex" >&2; exit 2 ;; esac
if [[ "$SUMMARIZE_ONLY" != "1" ]]; then
  [[ -x "$CLAUDE_BIN" ]] || { echo "缺少 claude 可执行文件：$CLAUDE_BIN" >&2; exit 2; }
  [[ -x "$CODEX_BIN" ]] || { echo "缺少 codex 可执行文件：$CODEX_BIN" >&2; exit 2; }
  command -v docker >/dev/null || { echo "缺少 docker" >&2; exit 2; }
  [[ -f "$ROOT/scripts/mcp-tls-proxy.sh" ]] || { echo "缺少 scripts/mcp-tls-proxy.sh" >&2; exit 2; }
fi

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
[[ -n "$WORK_ROOT" ]] || WORK_ROOT="/tmp/yaji-agent-client-tls-e2e-${STAMP}"
[[ "$SUMMARIZE_ONLY" == "1" ]] || mkdir -p "$WORK_ROOT"
mkdir -p "$EVIDENCE_ROOT"

# 候选元数据（HEAD/产品 diff/镜像/发行包）在启动任何 TLS 夹具之前捕获；失败不阻断。
if [[ "$SUMMARIZE_ONLY" != "1" ]]; then
  python3 "$ROOT/scripts/agent-client-e2e/record_candidate_metadata.py" --phase start \
    --transport tls --evidence-root "$EVIDENCE_ROOT" >"$EVIDENCE_ROOT/metadata-start.log" 2>&1 || true
fi

CURRENT_CLIENT=""
CURRENT_DIR=""
CURRENT_TLS_STATE=""
CURRENT_TLS_PROJECT=""
CURRENT_GA_PROJECT=""
TLS_STATE_FILE=""
TLS_ORIGIN=""
TLS_RUN_ID=""

say() { printf '==> %s\n' "$*"; }

cleanup_client_auth() {
  local client="$1" workdir="$2"
  [[ "$KEEP_AUTH" == "1" ]] && return 0
  if [[ "$client" == "cc" && -d "$workdir/work" ]]; then
    ( cd "$workdir/work" && "$CLAUDE_BIN" mcp logout yaji >/dev/null 2>&1 || true
      "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true ) || true
  fi
  if [[ "$client" == "codex" ]]; then
    rm -rf "$workdir/codex-home" 2>/dev/null || true
  fi
}

cleanup() {
  local rc=$?
  if [[ -n "$CURRENT_TLS_STATE" && -f "$CURRENT_TLS_STATE" && "$KEEP" != "1" ]]; then
    echo "==> 收尾：down TLS 夹具 $CURRENT_TLS_STATE"
    bash "$ROOT/scripts/mcp-tls-proxy.sh" down --state "$CURRENT_TLS_STATE" >/dev/null 2>&1 || true
  fi
  if [[ -n "$CURRENT_CLIENT" && -n "$CURRENT_DIR" ]]; then
    cleanup_client_auth "$CURRENT_CLIENT" "$CURRENT_DIR"
  fi
  exit "$rc"
}
trap cleanup EXIT INT TERM

start_tls_stack() {
  local client="$1" log="$2"
  local run_id="a6tls-${client}-$(date -u +%Y%m%dT%H%M%SZ)"
  local out rc
  out="$(YAJI_UPLOAD_PUT_GRANT_ENABLED=true bash "$ROOT/scripts/mcp-tls-proxy.sh" up \
    --run-id "$run_id" --host "$TLS_HOST" 2>&1)"
  rc=$?
  printf '%s\n' "$out" >"$log"
  if [[ $rc -ne 0 ]]; then
    echo "TLS 夹具启动失败（client=${client}, rc=${rc}），日志：${log}" >&2
    return 1
  fi
  TLS_STATE_FILE="$(printf '%s\n' "$out" | sed -n 's/^STATE_FILE=//p' | tail -1)"
  TLS_ORIGIN="$(printf '%s\n' "$out" | sed -n 's/^TLS_ORIGIN=//p' | tail -1)"
  TLS_RUN_ID="$run_id"
  [[ -n "$TLS_STATE_FILE" && -f "$TLS_STATE_FILE" && -n "$TLS_ORIGIN" ]] || {
    echo "未解析到 TLS STATE_FILE/TLS_ORIGIN（client=${client}）" >&2
    return 1
  }
  return 0
}

write_precheck_blocked() {
  local client="$1" ev="$2" reason="$3"
  mkdir -p "$ev"
  python3 - "$ev/result.json" "$client" "$reason" "$TLS_ORIGIN" <<'PY'
import json, sys
path, client, reason, origin = sys.argv[1:5]
data = {
    "client": client,
    "result": "BLOCKED",
    "reason": reason,
    "baseUrl": origin,
    "checksPassed": 0,
    "checksFailed": 0,
    "checks": [],
    "generatedAt": None,
}
json.dump(data, open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
}

capture_build_facts() {
  # 记录本次 TLS 夹具实际使用的 yajid 二进制与 compose 镜像（仅本地事实）。
  local client="$1" dir="$2"
  {
    echo "client=$client"
    echo "transport=tls"
    echo "capturedAtUtc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "commit=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
    echo "branch=$(git -C "$ROOT" rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
    echo "worktreeDirtyFiles=$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
    echo "gaBinDir=${GA_BIN_DIR:-}"
    if [[ -n "${GA_BIN_DIR:-}" && -f "$GA_BIN_DIR/yajid" ]]; then
      echo "yajidBinarySha256=$(shasum -a 256 "$GA_BIN_DIR/yajid" 2>/dev/null | awk '{print $1}')"
      echo "yajidBinarySizeBytes=$(stat -f%z "$GA_BIN_DIR/yajid" 2>/dev/null || echo unknown)"
      echo "yajidBuildInfoBegin"
      go version -m "$GA_BIN_DIR/yajid" 2>/dev/null || true
      echo "yajidBuildInfoEnd"
    fi
    if [[ -n "${GA_COMPOSE_FILE:-}" ]]; then
      echo "composeImagesBegin"
      docker compose --env-file "${GA_COMPOSE_ENV:-/dev/null}" -f "$GA_COMPOSE_FILE" config --images 2>/dev/null | sort -u || true
      echo "composeImagesEnd"
    fi
    echo "tlsOrigin=${TLS_ORIGIN:-}"
    echo "tlsProject=${MCP_TLS_PROJECT:-}"
    echo "tlsHost=${TLS_HOST:-}"
    if [[ -n "${MCP_TLS_CA_CERT:-}" && -f "${MCP_TLS_CA_CERT:-}" ]]; then
      echo "caSha256=$(shasum -a 256 "$MCP_TLS_CA_CERT" 2>/dev/null | awk '{print $1}')"
    fi
  } >"$dir/build-facts.txt"
}

prepare_codex_home() {
  local home="$1" origin="$2"
  mkdir -p "$home"
  python3 - "$HOME/.codex/config.toml" "$home/config.toml" "$origin" <<'PY'
import os, re, sys
src_path, dst_path, origin = sys.argv[1], sys.argv[2], sys.argv[3]
if not os.path.exists(src_path):
    raise SystemExit("缺少 ~/.codex/config.toml（需要本机模型配置）")
lines = []
skip = False
for line in open(src_path, encoding="utf-8"):
    stripped = line.strip()
    if re.match(r"^\[mcp_servers", stripped):
        skip = True
        continue
    if skip and stripped.startswith("[") and not re.match(r"^\[mcp_servers", stripped):
        skip = False
    if skip:
        continue
    if re.match(r"^(network_access|windows_wsl_setup_acknowledged)\s*=", stripped):
        continue
    lines.append(line.rstrip("\n"))
text = "\n".join(lines).rstrip() + "\n"
with open(dst_path, "w", encoding="utf-8") as fh:
    fh.write(text)
    fh.write('\n[mcp_servers.yaji]\nurl = "%s/mcp"\n' % origin)
PY
}

render_prompt_tls() {
  local client="$1" workdir="$2" title="$3" out="$4"
  E2E_CLIENT="$client" E2E_BASE_URL="$E2E_BASE_URL" E2E_OWNER="$E2E_OWNER" \
  E2E_WORKDIR="$workdir" E2E_TITLE="$title" python3 - "$ROOT/scripts/agent-client-e2e/prompt.md" "$out" <<'PY'
import os, sys
tpl = open(sys.argv[1], encoding="utf-8").read()
client = os.environ["E2E_CLIENT"]
if client == "cc":
    note = "在 Claude Code 中，MCP 工具名为 `mcp__yaji__<工具名>`（例如 `mcp__yaji__yaji_whoami`）。"
else:
    note = "在 Codex 中，MCP 工具由 server `yaji` 暴露（例如工具名 `yaji_whoami`），直接按工具名调用。"
names = ("yaji_whoami / yaji_create_work / yaji_create_upload / yaji_issue_upload_grant / "
         "yaji_complete_upload / yaji_create_version / yaji_publish_version / "
         "yaji_set_work_visibility / yaji_resolve_package / yaji_create_issue / "
         "yaji_manage_issue / yaji_get_issue")
subs = {
    "__CLIENT__": client,
    "__BASE_URL__": os.environ["E2E_BASE_URL"],
    "__OWNER__": os.environ["E2E_OWNER"],
    "__WORKDIR__": os.environ["E2E_WORKDIR"],
    "__WORK_TITLE_V1__": os.environ["E2E_TITLE"],
    "__TOOL_CALL_NOTE__": note,
    "__TOOL_NAMES__": names,
}
for k, v in subs.items():
    tpl = tpl.replace(k, v)
tls_note = """

## TLS 环境（本实例强制，仅 A6-TLS 夹具追加）

- 本实例 canonical origin 为 `__BASE_URL__`（**https**，隔离自签 CA）。
- 当前进程环境已注入 CA 信任变量：`SSL_CERT_FILE`、`NODE_EXTRA_CA_CERTS`、
  `CODEX_CA_CERTIFICATE`、`CURL_CA_BUNDLE`（均指向本夹具的 CA 证书）。
- Bash 里的 `curl` 直接继承 `CURL_CA_BUNDLE`，按正常命令请求即可；**禁止**使用
  `-k`/`--insecure` 关闭证书校验，**禁止**改用 http 或直连其它端口。
- 若 curl 报证书错误，先检查 `CURL_CA_BUNDLE` 是否继承成功（`echo $CURL_CA_BUNDLE`），
  不要绕过校验。
"""
tls_note = tls_note.replace("__BASE_URL__", os.environ["E2E_BASE_URL"])
tpl = tpl + tls_note
open(sys.argv[2], "w", encoding="utf-8").write(tpl)
PY
}

# capture_tls_preflight <client> <tls-stack-dir>
capture_tls_preflight() {
  local client="$1" facts="$2"
  local ca="$MCP_TLS_CA_CERT"
  mkdir -p "$facts"
  python3 - "$TLS_ORIGIN" "$ca" "$client" "$facts/preflight.json" <<'PY'
import json, os, socket, ssl, sys, time, urllib.parse

origin, ca_path, client, out_path = sys.argv[1:5]
parsed = urllib.parse.urlparse(origin)
host, port = parsed.hostname, parsed.port
facts = {
    "client": client,
    "tlsOrigin": origin,
    "tlsHost": host,
    "tlsPort": port,
    "scheme": parsed.scheme,
    "caTrustMode": "cafile",
    "caTrustEnv": ["SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "CODEX_CA_CERTIFICATE",
                    "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE"],
    "systemTrustStoreModified": False,
    "tlsVerificationDisabled": False,
    "generatedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
}
with open(ca_path, encoding="utf-8") as fh:
    pem = fh.read()
import hashlib

facts["caSha256"] = hashlib.sha256(ssl.PEM_cert_to_DER_cert(pem)).hexdigest()
facts["caCertBlockCount"] = pem.count("BEGIN CERTIFICATE")

# 1) 真实握手 + 证书链/主机名校验（cafile 信任）
ctx = ssl.create_default_context(cafile=ca_path)
try:
    with socket.create_connection((host, port), timeout=10) as raw:
        with ctx.wrap_socket(raw, server_hostname=host) as ss:
            cert = ss.getpeercert()
            facts["handshake"] = {
                "ok": True,
                "tlsVersion": ss.version(),
                "cipher": ss.cipher()[0],
                "serverCertificateVerified": True,
                "subjectAltName": [v for k, v in cert.get("subjectAltName", ()) if k.startswith("DNS") or k.startswith("IP")],
                "notAfter": cert.get("notAfter"),
            }
except Exception as exc:  # noqa: BLE001
    facts["handshake"] = {"ok": False, "error": type(exc).__name__ + ": " + str(exc)[:200]}

# 2) 负控：仅系统根（剥离 cafile 相关环境变量）必须校验失败，证明没有关闭校验
import re  # noqa: E402

saved_env = {k: os.environ.pop(k) for k in ("SSL_CERT_FILE", "SSL_CERT_DIR") if k in os.environ}
try:
    sysctx = ssl.create_default_context()
    try:
        with socket.create_connection((host, port), timeout=10) as raw:
            with sysctx.wrap_socket(raw, server_hostname=host):
                facts["systemRootsVerification"] = {"verified": True, "expected": False}
    except ssl.SSLCertVerificationError as exc:
        facts["systemRootsVerification"] = {
            "verified": False, "expected": True,
            "verifyMessage": getattr(exc, "verify_message", "certificate verify failed"),
        }
    except Exception as exc:  # noqa: BLE001
        facts["systemRootsVerification"] = {
            "verified": False, "expected": True,
            "error": type(exc).__name__ + ": " + str(exc)[:120],
        }
finally:
    os.environ.update(saved_env)

# 3) 负控：同一端口明文 HTTP 必须被拒绝（nginx 对 HTTPS 端口的明文请求只回 400，
#    不提供任何业务内容；2xx/3xx 才视为明文入口被接受）。
plaintext = {"attempted": True, "plaintextStatus": None, "plaintextRejected": False}
try:
    with socket.create_connection((host, port), timeout=5) as s:
        s.sendall(b"GET /healthz HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n" % host.encode())
        data = s.recv(256)
    first = data.split(b"\r\n", 1)[0] if data else b""
    match = re.match(rb"HTTP/1\.[01] (\d{3})", first)
    status = int(match.group(1)) if match else None
    plaintext.update({
        "plaintextStatus": status,
        "plaintextRejected": status is None or status >= 400,
    })
except Exception as exc:  # noqa: BLE001
    plaintext.update({"plaintextRejected": True, "error": type(exc).__name__})
facts["plaintextProbe"] = plaintext

facts["preflightPass"] = bool(
    facts.get("handshake", {}).get("ok")
    and facts.get("systemRootsVerification", {}).get("verified") is False
    and facts.get("plaintextProbe", {}).get("plaintextRejected") is True
)
json.dump(facts, open(out_path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY

  curl -sS --cacert "$ca" -D "$facts/healthz.headers" -o /dev/null \
    -w 'httpCode=%{http_code}\nhttpVersion=%{http_version}\nsslVerifyResult=%{ssl_verify_result}\nremoteIp=%{remote_ip}\n' \
    "$TLS_ORIGIN/healthz" >"$facts/healthz.curl.txt" 2>&1 || true
  curl -sS --cacert "$ca" --max-time 15 \
    "$TLS_ORIGIN/.well-known/oauth-protected-resource" -o "$facts/protected-resource.json" 2>/dev/null || true

  {
    echo "tlsProject=$MCP_TLS_PROJECT"
    echo "gaProject=$MCP_TLS_GA_PROJECT"
    echo "edgePublished=$(docker port "${MCP_TLS_PROJECT}-edge-1" 2>/dev/null | tr '\n' ' ')"
    echo "frontendPublished=$(docker port "${MCP_TLS_PROJECT}-frontend-1" 2>/dev/null | tr '\n' ' ')"
    echo "edgeHopHeader=$(grep -ci '^X-Yaji-Tls-Edge: 1' "$facts/healthz.headers" 2>/dev/null || true)"
    echo "frontendHopHeader=$(grep -ci '^X-Yaji-Tls-Frontend: 1' "$facts/healthz.headers" 2>/dev/null || true)"
  } >"$facts/entry-exposure.txt"
}

# capture_edge_log <raw> <sanitized> <counts-json>
capture_edge_log() {
  local raw="$1" out="$2" counts="$3"
  docker logs "${MCP_TLS_PROJECT}-edge-1" >"$raw" 2>&1 || true
  python3 - "$raw" "$out" "$counts" <<'PY'
import json, re, sys
raw_path, out_path, counts_path = sys.argv[1:4]
try:
    text = open(raw_path, encoding="utf-8", errors="replace").read()
except OSError:
    text = ""
# nginx 安全日志本不含头/查询串；再做一次防御性脱敏。
redactions = [
    (re.compile(r"(?i)(authorization\s*[:=]\s*bearer\s+)(\S+)"), r"\1<redacted>"),
    (re.compile(r"(?i)(x-yaji-transfer-token\s*[:=]\s*)(\S+)"), r"\1<redacted>"),
    (re.compile(r"([?&](?:code|code_verifier|state|access_token|refresh_token|id_token)=)[^&\s\"'<>]+"), r"\1<redacted>"),
    (re.compile(r"(?i)(cookie\s*:\s*)([^\r\n]+)"), r"\1<redacted>"),
]
hits = 0
for pattern, repl in redactions:
    text, n = pattern.subn(repl, text)
    hits += n
open(out_path, "w", encoding="utf-8").write(text)
lines = text.splitlines()
counts = {
    "rawBytes": len(text.encode("utf-8")),
    "lines": len(lines),
    "redactionHits": hits,
    "mcpRequests": sum(1 for l in lines if re.match(r"^POST /mcp ", l)),
    "mcpRequests200": sum(1 for l in lines if re.match(r"^POST /mcp .* 200 ", l)),
    "ingressPuts": sum(1 for l in lines if re.match(r"^PUT /api/transfers/ingress/", l)),
    "ingressPuts200": sum(1 for l in lines if re.match(r"^PUT /api/transfers/ingress/.* 200 ", l)),
    "distAnonymousGets": sum(1 for l in lines if re.match(r"^GET /api/packages/", l)),
    "distAnonymousGets200": sum(1 for l in lines if re.match(r"^GET /api/packages/.* 200 ", l)),
    "oauthGets": sum(1 for l in lines if re.match(r"^GET /oauth/\[redacted\] ", l)),
}
json.dump(counts, open(counts_path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
}

residual_counts() {
  local project="$1" kind="$2"
  case "$kind" in
    c) docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true ;;
    n) docker network ls --format '{{.Name}}' 2>/dev/null | grep -c "^${project}_" || true ;;
    v) docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "^${project}_" || true ;;
  esac
}

run_one_client() {
  local client="$1"
  local dir="$WORK_ROOT/$client"
  local ev="$EVIDENCE_ROOT/$client"
  mkdir -p "$dir/work" "$dir/scratch" "$ev/tls-stack"
  CURRENT_CLIENT="$client"
  CURRENT_DIR="$dir"

  say "[$client] 启动独立 TLS 夹具（edge TLS → frontend → yajid，put_grant=true）"
  if ! start_tls_stack "$client" "$dir/tls-up.log"; then
    write_precheck_blocked "$client" "$ev" "tls-stack-up-failed"
    say "[$client] 结果：BLOCKED（TLS 夹具启动失败）"
    return 2
  fi
  CURRENT_TLS_STATE="$TLS_STATE_FILE"
  # shellcheck disable=SC1090
  source "$TLS_STATE_FILE"
  local ga_state="$MCP_TLS_GA_STATE_FILE"
  if [[ -z "$ga_state" || ! -f "$ga_state" ]]; then
    write_precheck_blocked "$client" "$ev" "isolated-stack-state-missing"
    say "[$client] 结果：BLOCKED（隔离栈 state 缺失）"
    return 2
  fi
  # shellcheck disable=SC1090
  source "$ga_state"
  E2E_BASE_URL="$TLS_ORIGIN"
  E2E_OWNER="linjian"
  export E2E_BASE_URL E2E_OWNER
  CURRENT_TLS_PROJECT="$MCP_TLS_PROJECT"
  CURRENT_GA_PROJECT="$MCP_TLS_GA_PROJECT"
  local ca="$MCP_TLS_CA_CERT"

  # CA 信任只经进程环境注入；不关闭校验、不改系统信任。
  export SSL_CERT_FILE="$ca" NODE_EXTRA_CA_CERTS="$ca" CODEX_CA_CERTIFICATE="$ca" \
    CURL_CA_BUNDLE="$ca" REQUESTS_CA_BUNDLE="$ca"
  capture_build_facts "$client" "$dir"

  say "[$client] 记录 TLS 事实（握手/CA/两跳/负控/入口暴露）"
  capture_tls_preflight "$client" "$ev/tls-stack"
  cp -f "$MCP_TLS_EVIDENCE_DIR/up.txt" "$ev/tls-stack/tls-stack-up.txt" 2>/dev/null || true
  cp -f "$MCP_TLS_EVIDENCE_DIR/cert-metadata.txt" "$ev/tls-stack/cert-metadata.txt" 2>/dev/null || true
  cp -f "$MCP_TLS_EVIDENCE_DIR/env.txt" "$ev/tls-stack/tls-stack-env.txt" 2>/dev/null || true

  local started_at
  started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  python3 - "$ev/run-meta.json" "$client" "$MCP_TLS_GA_INSTANCE" "$TLS_ORIGIN" "$TLS_RUN_ID" \
    "$MCP_TLS_PROJECT" "$MCP_TLS_GA_PROJECT" "$started_at" "$ca" <<'PY'
import hashlib, json, ssl, sys
path, client, instance, origin, run_id, project, ga_project, started, ca_path = sys.argv[1:10]
with open(ca_path, encoding="utf-8") as fh:
    ca_sha = hashlib.sha256(ssl.PEM_cert_to_DER_cert(fh.read())).hexdigest()
json.dump({
    "client": client, "instance": instance, "baseUrl": origin,
    "tls": True, "tlsRunId": run_id, "tlsProject": project, "gaProject": ga_project,
    "caSha256": ca_sha, "startedAt": started,
    "caTrustEnv": ["SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "CODEX_CA_CERTIFICATE",
                   "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE"],
    "systemTrustStoreModified": False, "tlsVerificationDisabled": False,
}, open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY

  say "[$client] 配置 MCP（https URL）"
  if [[ "$client" == "cc" ]]; then
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true )
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp add --transport http --scope local yaji "$TLS_ORIGIN/mcp" ) \
      >"$dir/setup.log" 2>&1 || { echo "[$client] claude mcp add 失败" >&2; write_precheck_blocked "$client" "$ev" "mcp-add-failed"; return 1; }
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp list ) >>"$dir/setup.log" 2>&1 || true
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp get yaji ) >>"$dir/setup.log" 2>&1 || true
  else
    prepare_codex_home "$dir/codex-home" "$TLS_ORIGIN"
    CODEX_HOME="$dir/codex-home" "$CODEX_BIN" mcp list >"$dir/setup.log" 2>&1 || true
  fi
  cp -f "$dir/setup.log" "$ev/setup.log" 2>/dev/null || true

  say "[$client] 真实 OAuth 正常同意（--no-browser + 服务端表单，TLS）"
  local oauth_args=(--session-file "${YAJI_SMOKE_OWNER_SESSION_FILE:?需要隔离实例 OIDC 测试会话}" --client "$client" --state-file "$ga_state" --workdir "$dir/work" \
    --log "$ev/oauth.json" --base-url "$TLS_ORIGIN" --ca-cert "$ca")
  if [[ "$client" == "codex" ]]; then
    oauth_args+=(--client-home "$dir/codex-home")
  fi
  local oauth_rc=0
  python3 "$ROOT/scripts/agent-client-e2e/oauth_login.py" "${oauth_args[@]}" \
    >>"$dir/oauth-run.log" 2>&1 || oauth_rc=$?
  cp -f "$dir/oauth-run.log" "$ev/oauth-run.log" 2>/dev/null || true

  say "[$client] 渲染 TLS 提示词并以非交互模式运行真实客户端"
  local title="Agent TLS E2E $(printf %s "$client" | tr '[:lower:]' '[:upper:]') ${STAMP}"
  local prompt="$dir/work/prompt.md"
  E2E_BASE_URL="$E2E_BASE_URL" E2E_OWNER="$E2E_OWNER" E2E_WORKDIR="$dir/work" E2E_TITLE="$title" \
    render_prompt_tls "$client" "$dir/work" "$title" "$prompt"
  cp -f "$prompt" "$ev/prompt.md"

  local run_args=(--client "$client" --workdir "$dir/work" --prompt-file "$prompt"
    --stdout "$dir/work/raw.jsonl" --stderr "$dir/work/stderr.log"
    --meta "$dir/work/agent-meta.json" --timeout "$((TIMEOUT_MIN * 60))")
  if [[ "$client" == "codex" ]]; then
    run_args+=(--codex-home "$dir/codex-home")
  fi
  python3 "$ROOT/scripts/agent-client-e2e/run_agent.py" "${run_args[@]}" >"$dir/agent-run.log" 2>&1 || true

  say "[$client] 脱敏客户端转录"
  python3 "$ROOT/scripts/agent-client-e2e/sanitize.py" --client "$client" \
    --raw "$dir/work/raw.jsonl" --out-dir "$ev" >>"$dir/agent-run.log" 2>&1 || true
  # 仓库 .gitignore 忽略 *.log；同时落一份 .txt 副本使命令证据可入库。
  cp -f "$ev/commands.log" "$ev/commands.txt" 2>/dev/null || true

  if [[ -f "$dir/work/agent-result.json" ]]; then
    python3 - "$dir/work/agent-result.json" "$ev/agent-result.json" <<'PY'
import json, sys
sys.path.insert(0, "scripts/agent-client-e2e")
from sanitize import redact
data = json.load(open(sys.argv[1], encoding="utf-8"))
text = redact(json.dumps(data, ensure_ascii=False, indent=2))
open(sys.argv[2], "w", encoding="utf-8").write(text + "\n")
PY
  fi

  say "[$client] 采集 TLS edge access log（证明流量确实经 TLS 入口）"
  capture_edge_log "$dir/edge-access.raw.log" "$ev/tls-stack/edge-access.log" \
    "$ev/tls-stack/edge-request-counts.json"
  # 仓库 .gitignore 忽略 *.log；同时落一份 .txt 副本使 TLS 入口流量证据可入库。
  cp -f "$ev/tls-stack/edge-access.log" "$ev/tls-stack/edge-access.txt" 2>/dev/null || true

  say "[$client] 独立校验（DB 只读 + 匿名 HTTPS 下载 SHA/大小）"
  local validate_rc=0
  python3 "$ROOT/scripts/agent-client-e2e/validate.py" --client "$client" \
    --state-file "$ga_state" --workdir "$dir/work" --evidence-dir "$ev" \
    --oauth-log "$ev/oauth.json" --yajid-log "$GA_YAJID_LOG" \
    --scratch-dir "$dir/scratch" --base-url "$TLS_ORIGIN" --ca-cert "$ca" \
    --edge-log "$ev/tls-stack/edge-access.log" \
    >>"$dir/agent-run.log" 2>&1 || validate_rc=$?

  cleanup_client_auth "$client" "$dir"

  local down_rc="" down_out=""
  if [[ "$KEEP" == "1" ]]; then
    echo "[$client] 保留 TLS 夹具：STATE_FILE=$TLS_STATE_FILE"
  else
    say "[$client] down TLS 夹具（edge/frontend + 隔离栈）"
    down_out="$(bash "$ROOT/scripts/mcp-tls-proxy.sh" down --state "$TLS_STATE_FILE" 2>&1)"
    down_rc=$?
    printf '%s\n' "$down_out" >"$ev/tls-stack/tls-down.log"
    cp -f "$MCP_TLS_EVIDENCE_DIR/cleanup.txt" "$ev/tls-stack/tls-stack-cleanup.txt" 2>/dev/null || true
    {
      echo "composeDownRc=$down_rc"
      echo "cleanupResult=$(printf '%s\n' "$down_out" | grep '^CLEANUP_RESULT=' | tail -1)"
      echo "tlsProject=$MCP_TLS_PROJECT containers=$(residual_counts "$MCP_TLS_PROJECT" c) networks=$(residual_counts "$MCP_TLS_PROJECT" n) volumes=$(residual_counts "$MCP_TLS_PROJECT" v)"
      echo "gaProject=$MCP_TLS_GA_PROJECT containers=$(residual_counts "$MCP_TLS_GA_PROJECT" c) networks=$(residual_counts "$MCP_TLS_GA_PROJECT" n) volumes=$(residual_counts "$MCP_TLS_GA_PROJECT" v)"
    } >"$ev/tls-stack/cleanup-verification.txt"
  fi
  CURRENT_TLS_STATE=""
  CURRENT_TLS_PROJECT=""
  CURRENT_GA_PROJECT=""
  cp -f "$dir/agent-run.log" "$ev/run.log" 2>/dev/null || true
  cp -f "$dir/build-facts.txt" "$ev/build-facts.txt" 2>/dev/null || true

  local scan_rc=0
  python3 "$ROOT/scripts/agent-client-e2e/scan_secrets.py" --dir "$ev" >"$ev/scan-secrets.txt" 2>&1 || scan_rc=$?
  cat "$ev/scan-secrets.txt" >>"$dir/agent-run.log" 2>/dev/null || true
  if [[ $scan_rc -ne 0 ]]; then
    echo "[$client] 证据凭据扫描失败（见 $ev/scan-secrets.txt）" >&2
  fi

  local result="FAIL"
  [[ -f "$ev/result.json" ]] && result="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["result"])' "$ev/result.json" 2>/dev/null || echo FAIL)"
  [[ $scan_rc -ne 0 ]] && result="FAIL"

  # TLS 硬门禁：预检必须 PASS；若业务 PASS 但 TLS 证据缺失则判 FAIL。
  local tls_gate="false"
  tls_gate="$(python3 -c 'import json,sys;print(str(json.load(open(sys.argv[1])).get("preflightPass", False)).lower())' \
    "$ev/tls-stack/preflight.json" 2>/dev/null || echo false)"
  if [[ "$tls_gate" != "true" && -f "$ev/result.json" ]]; then
    python3 - "$ev/result.json" "$ev/tls-stack/preflight.json" <<'PY'
import json, sys
path, pre = sys.argv[1], sys.argv[2]
data = json.load(open(path, encoding="utf-8"))
data["tlsEvidenceGate"] = False
data["result"] = "FAIL"
try:
    data["reason"] = "TLS 预检未通过：" + json.dumps(json.load(open(pre, encoding="utf-8")), ensure_ascii=False)[:400]
except Exception:
    data["reason"] = "TLS 预检未通过（preflight.json 缺失或不可读）"
json.dump(data, open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
    result="FAIL"
  fi
  say "[$client] 结果：${result}（oauthRc=${oauth_rc} validateRc=${validate_rc} scanRc=${scan_rc} tlsGate=${tls_gate}）"
  [[ "$result" == "PASS" ]] && return 0
  [[ "$result" == "BLOCKED" ]] && return 3
  return 1
}

overall=0
results=()
if [[ "$SUMMARIZE_ONLY" != "1" ]]; then
  for c in cc codex; do
    case "$CLIENTS" in both) : ;; "$c") : ;; *) continue ;; esac
    run_one_client "$c"
    rc=$?
    results+=("$c:$rc")
    [[ $rc -ne 0 ]] && overall=1
  done
fi

python3 - "$EVIDENCE_ROOT" ${results[@]+"${results[@]}"} <<'PY'
import datetime, json, os, sys
root, *items = sys.argv[1:]
current = {}
for item in items:
    client, rc = item.split(":", 1)
    current[client] = int(rc)
summary = {"generatedAt": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
           "transport": "isolated TLS edge (self-signed CA) → nginx frontend → isolated yajid",
           "evidenceRoot": root,
           "checksTotal": 13,
           "caTrust": {
               "mode": "cafile",
               "clientEnvVars": ["SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS",
                                 "CODEX_CA_CERTIFICATE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE"],
               "systemTrustStoreModified": False,
               "tlsVerificationDisabled": False,
               "hostsFileModified": False,
           },
           "clients": []}
# 汇总证据根下所有有 result.json 的客户端（允许分次运行 cc / codex 后合并总结）。
for client in ("cc", "codex"):
    client_dir = os.path.join(root, client)
    if not os.path.isdir(client_dir):
        continue
    entry = {"client": client, "harnessExit": current.get(client)}
    result_path = os.path.join(client_dir, "result.json")
    meta_path = os.path.join(client_dir, "run-meta.json")
    pre_path = os.path.join(client_dir, "tls-stack/preflight.json")
    counts_path = os.path.join(client_dir, "tls-stack/edge-request-counts.json")
    if os.path.exists(result_path):
        data = json.load(open(result_path, encoding="utf-8"))
        entry.update({k: data.get(k) for k in
                      ("result", "clientVersion", "mcpProtocolVersion", "instance",
                       "checksPassed", "checksFailed")})
        entry["tls"] = data.get("tls")
    # 分次运行时未在本次 invocation 内跑的客户端：按既有 result 推断 harness 退出码。
    entry["harnessExit"] = current.get(client, 0 if entry.get("result") == "PASS" else 1)
    if os.path.exists(meta_path):
        meta = json.load(open(meta_path, encoding="utf-8"))
        entry["baseUrl"] = meta.get("baseUrl")
        entry["caSha256"] = meta.get("caSha256")
    if os.path.exists(pre_path):
        pre = json.load(open(pre_path, encoding="utf-8"))
        entry["tlsPreflightPass"] = pre.get("preflightPass")
        entry["tlsHandshake"] = pre.get("handshake")
    if os.path.exists(counts_path):
        entry["edgeTraffic"] = json.load(open(counts_path, encoding="utf-8"))
    cleanup_path = os.path.join(client_dir, "tls-stack/cleanup-verification.txt")
    if os.path.exists(cleanup_path):
        entry["cleanup"] = open(cleanup_path, encoding="utf-8").read().strip().splitlines()
    entry["evidence"] = client_dir
    summary["clients"].append(entry)
statuses = [e.get("result") for e in summary["clients"]]
summary["overall"] = "PASS" if statuses and all(s == "PASS" for s in statuses) else "FAIL"
json.dump(summary, open(os.path.join(root, "summary.json"), "w", encoding="utf-8"),
          ensure_ascii=False, indent=2)

lines = ["# A6-TLS 真实客户端经隔离 TLS 入口闭环 — 汇总", ""]
lines.append("- 生成时间：`%s`" % summary["generatedAt"])
lines.append("- 总结果：**%s**（每客户端 13 项独立校验全部 PASS 才记 PASS）" % summary["overall"])
lines.append("- 传输边界：`client --https(自签CA)--> edge nginx --> frontend nginx --> 隔离 yajid`")
lines.append("- CA 信任方式：cafile 经 `SSL_CERT_FILE`/`NODE_EXTRA_CA_CERTS`/`CODEX_CA_CERTIFICATE`/"
             "`CURL_CA_BUNDLE`/`REQUESTS_CA_BUNDLE` 注入；未关闭证书校验、未改系统信任、未改 `/etc/hosts`。")
lines.append("")
table = ["| 客户端 | 结果 | 版本 | MCP 协议 | 检查 | TLS 握手 | CA SHA-256 | 清理 |",
         "|---|---|---|---|---|---|---|---|"]
bullets = []
for e in summary["clients"]:
    hs = e.get("tlsHandshake") or {}
    traffic = e.get("edgeTraffic") or {}
    cleanup_ok = any("tlsProject" in l and "containers=0" in l for l in (e.get("cleanup") or []))
    table.append("| %s | **%s** | %s | %s | %s/%s | %s | `%s` | %s |" % (
        e["client"], e.get("result"), e.get("clientVersion", ""),
        e.get("mcpProtocolVersion", ""), e.get("checksPassed"),
        (e.get("checksPassed") or 0) + (e.get("checksFailed") or 0),
        (hs.get("tlsVersion") or "n/a"), e.get("caSha256") or "",
        "PASS" if cleanup_ok else "见证据/kept"))
    bullets.append("")
    bullets.append("- `%s` TLS origin：`%s`；握手：%s / %s；TLS 预检：%s" % (
        e["client"], e.get("baseUrl"), hs.get("tlsVersion") or "n/a",
        hs.get("cipher") or "n/a", "PASS" if e.get("tlsPreflightPass") else "FAIL"))
    bullets.append("- `%s` 匿名 HTTPS 下载：%s" % (
        e["client"], json.dumps((e.get("tls") or {}).get("anonymousDownload"), ensure_ascii=False)))
    if traffic:
        bullets.append("- `%s` edge 流量：POST /mcp=%s（200=%s），PUT ingress=%s（200=%s），"
                       "匿名 GET dist=%s（200=%s），OAuth GET=%s；日志脱敏命中=%s" % (
                           e["client"], traffic.get("mcpRequests"), traffic.get("mcpRequests200"),
                           traffic.get("ingressPuts"), traffic.get("ingressPuts200"),
                           traffic.get("distAnonymousGets"), traffic.get("distAnonymousGets200"),
                           traffic.get("oauthGets"), traffic.get("redactionHits")))
    bullets.append("- `%s` 证据目录：`%s`" % (e["client"], os.path.relpath(e["evidence"], root)))
lines.extend(table)
lines.extend(bullets)
lines.append("")
lines.append("> SKIP/BLOCKED 不计为 PASS；脱敏扫描见各客户端 `scan-secrets.txt`；清理残留计数见")
lines.append("> 各客户端 `tls-stack/cleanup-verification.txt`。")
open(os.path.join(root, "summary.md"), "w", encoding="utf-8").write("\n".join(lines) + "\n")
print(json.dumps(summary, ensure_ascii=False, indent=2))
PY

if [[ "$SUMMARIZE_ONLY" != "1" ]]; then
  python3 "$ROOT/scripts/agent-client-e2e/record_candidate_metadata.py" --phase final \
    --transport tls --evidence-root "$EVIDENCE_ROOT" --work-root "$WORK_ROOT" \
    >"$EVIDENCE_ROOT/metadata-final.log" 2>&1 || true
fi

say "全部完成：overall=${overall}；workRoot=${WORK_ROOT}；evidence=${EVIDENCE_ROOT}"
exit "$overall"
