#!/usr/bin/env bash
# =============================================================================
# GA 收口：AR-1 实际解包镜像 TLS 入口负控（不含有效 MCP token 的入口边界）
#
# 覆盖（全部对实际 app/frontend 镜像的 TLS 入口）：
#   1) 未认证 POST /mcp → 401 + Bearer resource_metadata（无 5xx）；
#   2) 错误 Origin（未列入 YAJI_MCP_ALLOWED_ORIGINS） → 403，且不带 OAuth challenge；
#   3) 显式无效 MCP-Protocol-Version → 400（协议错误，不是 401 诱导授权）；
#   4) GET /mcp 无 SSE → 405；
#   5) /mcp 不接受 Cookie 会话（登录 Cookie 直送 /mcp → 401/challenge），但同一 Cookie
#      对 /api/me 正常（正控，证明 Cookie 本身有效）；
#   6) 新字节 ingress 不接受 Cookie/旧票据（无 X-Yaji-Transfer-Token → 401/403）；
#   7) TLS 握手 TLSv1.2/1.3 + 证书由隔离 CA 签发、校验开启（不用 -k）；
#   8) RustFS 无宿主发布端口（匿名对象直连不可达）。
#
# 用法：bash scripts/ga-closeout/ar1-tls-negatives.sh --state <package-stack-state.env>
# 退出码：0 全部 PASS；1 FAIL；2 前置失败。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT" || exit 2
STATE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --state) STATE="$2"; shift 2 ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[[ -n "$STATE" && -f "$STATE" ]] || { echo "需要 --state <package-stack state.env>" >&2; exit 2; }
# shellcheck disable=SC1090
set -a; . "$STATE"; set +a
[[ -n "${GA_PROJECT:-}" && -n "${GA_TLS_ORIGIN:-}" && -n "${GA_CA_CERT:-}" && -n "${GA_EVIDENCE_DIR:-}" ]] \
  || { echo "state 缺少 GA_PROJECT/GA_TLS_ORIGIN/GA_CA_CERT/GA_EVIDENCE_DIR" >&2; exit 2; }
OUT="$GA_EVIDENCE_DIR/ar1-tls-negatives"
mkdir -p "$OUT"
python3 - "$GA_TLS_ORIGIN" "$GA_CA_CERT" "$GA_DEV_PASSWORD" "$OUT" "$GA_PROJECT" <<'PY'
import sys, json, ssl, http.cookiejar, urllib.request, urllib.error, subprocess, hashlib
base, ca, pw, out, project = sys.argv[1:6]
ctx = ssl.create_default_context(cafile=ca)
jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), urllib.request.HTTPSHandler(context=ctx))
checks = []
def check(cid, ok, detail):
    checks.append((cid, "PASS" if ok else "FAIL", detail))
def req(method, path, body=None, headers=None, use_jar=True):
    if body is None:
        data = None
    elif isinstance(body, (bytes, bytearray)):
        data = bytes(body)
    else:
        data = json.dumps(body).encode()
    h = {"Content-Type": "application/json"}
    h.update(headers or {})
    r = urllib.request.Request(base + path, data=data, headers=h, method=method)
    opener = op if use_jar else urllib.request.build_opener(urllib.request.HTTPSHandler(context=ctx))
    try:
        with opener.open(r, timeout=20) as resp:
            return resp.status, {k.lower(): v for k, v in resp.headers.items()}, resp.read().decode(errors="replace")
    except urllib.error.HTTPError as e:
        return e.code, {k.lower(): v for k, v in e.headers.items()}, e.read().decode(errors="replace")

init = {"jsonrpc": "2.0", "id": 1, "method": "initialize",
        "params": {"protocolVersion": "2025-11-25", "capabilities": {},
                   "clientInfo": {"name": "ar1-tls-neg", "version": "1"}}}

# 1) TLS 握手（校验开启）
res = subprocess.run(["openssl", "s_client", "-connect", base.split("://",1)[1].split("/")[0],
                      "-servername", "127.0.0.1", "-CAfile", ca, "-verify_return_error", "-brief"],
                     input="", capture_output=True, text=True, timeout=30)
hs = (res.stdout or "") + (res.stderr or "")
check("TLS-HANDSHAKE-VERIFIED", res.returncode == 0 and "Verification: OK" in hs or "Verify return code: 0" in hs,
      "openssl rc=%s %s" % (res.returncode, hs.replace("\n", " ")[:200]))
check("TLS-VERSION", "TLSv1.3" in hs or "TLSv1.2" in hs,
      "protocol=" + ("TLSv1.3" if "TLSv1.3" in hs else ("TLSv1.2" if "TLSv1.2" in hs else "unknown")))

# 2) 未认证 /mcp 401 + challenge
st, h, body = req("POST", "/mcp", init, use_jar=False)
check("UNAUTH-MCP-401", st == 401, "status=%d" % st)
check("UNAUTH-MCP-CHALLENGE", "bearer" in h.get("www-authenticate", "").lower() and
      "resource_metadata=" in h.get("www-authenticate", ""), h.get("www-authenticate", "")[:160])

# 3) 错误 Origin → 403 且不带 challenge
st, h, body = req("POST", "/mcp", init, headers={"Origin": "https://evil.invalid"}, use_jar=False)
check("BAD-ORIGIN-403", st == 403, "status=%d" % st)
check("BAD-ORIGIN-NO-CHALLENGE", "www-authenticate" not in {k.lower() for k in h},
      "WWW-Authenticate=%r" % h.get("www-authenticate", ""))

# 4) 无效协议版本 → 400
st, h, body = req("POST", "/mcp", init,
                  headers={"MCP-Protocol-Version": "1999-01-01"}, use_jar=False)
check("BAD-PROTOCOL-VERSION-400", st == 400, "status=%d body=%s" % (st, body[:160]))

# 5) GET /mcp → 405
st, h, body = req("GET", "/mcp", None, use_jar=False)
check("GET-MCP-405", st == 405, "status=%d" % st)

# 6) Cookie 会话对 /mcp 不被接受；同一 Cookie 对 /api/me 200（正控）
login_status, _, login_body = req("POST", "/api/auth/login", {"username": "linjian", "password": pw})
check("SESSION-LOGIN", login_status == 200, "login=%d" % login_status)
st, h, body = req("GET", "/api/me")
check("SESSION-API-ME-200", st == 200, "status=%d" % st)
st, h, body = req("POST", "/mcp", init)
check("COOKIE-MCP-REJECTED", st == 401, "status=%d challenge=%r" % (st, h.get("www-authenticate", "")[:100]))
check("COOKIE-MCP-NO-SESSION-ACCEPT", st != 200 and "session" not in body.lower()[:200], body[:160])

# 7) 新字节 ingress 不接受 Cookie（无 transfer token）
st, h, body = req("PUT", "/api/transfers/ingress/some-upload", b"x", headers={"Content-Type": "application/octet-stream"})
check("INGRESS-COOKIE-REJECTED", st in (401, 403), "status=%d" % st)

# 8) RustFS 未发布宿主端口
ports = subprocess.run(["docker", "port", project + "-rustfs-1", "9000/tcp"], capture_output=True, text=True)
check("RUSTFS-NOT-PUBLISHED", ports.returncode != 0 or not (ports.stdout or "").strip(),
      "docker port rustfs=%r rc=%d" % ((ports.stdout or "").strip(), ports.returncode))

failed = sum(1 for c in checks if c[1] == "FAIL")
result = "PASS" if failed == 0 else "FAIL"
with open(out + "/checks.tsv", "w", encoding="utf-8") as fh:
    for c in checks:
        fh.write("\t".join(c) + "\n")
art = {"result": result, "failed": failed, "project": project, "origin": base,
       "packageVersion": __import__("os").environ.get("GA_PACKAGE_VERSION", ""),
       "migrationHead": __import__("os").environ.get("GA_MIGRATION_HEAD", ""),
       "checks": [{"id": c[0], "status": c[1], "detail": c[2]} for c in checks]}
json.dump(art, open(out + "/ar1-tls-negatives.json", "w"), ensure_ascii=False, indent=2)
print("AR-1 TLS negatives result=%s failed=%d" % (result, failed))
for c in checks:
    print("%s\t%s\t%s" % (c[1], c[0], c[2][:120]))
sys.exit(0 if result == "PASS" else 1)
PY
RC=$?
printf 'result=%s\n' "$([[ "$RC" -eq 0 ]] && echo PASS || echo FAIL)" >"$OUT/result.txt"
echo "AR-1 TLS 负控证据：$OUT"
exit "$RC"
