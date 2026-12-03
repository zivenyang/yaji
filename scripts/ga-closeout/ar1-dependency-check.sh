#!/usr/bin/env bash
# =============================================================================
# GA 收口：AR-1 OAuth/依赖故障负控（实际解包镜像上的 TLS 入口）
#
# 断言：
#   1) 基线：正常登录（fixture 账号）后 /api/me=200；未认证 /mcp=401 + Bearer
#      resource_metadata；/healthz=ok。
#   2) 停 PostgreSQL（认证/授权数据源故障）后：带有效会话的 /api/me 必须是暂时性
#      5xx，且不得伪装成 invalid_token/invalid_session/unauthorized（不得诱导重新
#      授权）、不得带 OAuth challenge；/healthz 必须非 ok。
#   3) 恢复 PostgreSQL 后：同一会话 /api/me=200（无需重新登录）、/mcp 回到 401
#      challenge、/healthz=ok。
#
# 用法：bash scripts/ga-closeout/ar1-dependency-check.sh --state <package-stack-state.env>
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
OUT="$GA_EVIDENCE_DIR/ar1-dependency"
mkdir -p "$OUT"
PG="${GA_PG_CONTAINER:-${GA_PROJECT}-postgres-1}"
docker inspect "$PG" >/dev/null 2>&1 || { echo "PostgreSQL 容器不存在：$PG" >&2; exit 2; }

python3 - "$GA_TLS_ORIGIN" "$GA_CA_CERT" "$GA_DEV_PASSWORD" "$OUT" "$PG" <<'PY'
import sys, json, http.cookiejar, urllib.request, urllib.error, ssl, subprocess, time

base, ca, pw, out, pg = sys.argv[1:6]
ctx = ssl.create_default_context(cafile=ca)
jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar),
                                 urllib.request.HTTPSHandler(context=ctx))
checks = []

def check(cid, ok, detail):
    checks.append((cid, "PASS" if ok else "FAIL", detail))

def req(method, path, body=None, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"}
    h.update(headers or {})
    r = urllib.request.Request(base + path, data=data, headers=h, method=method)
    try:
        with op.open(r, timeout=15) as resp:
            hdrs = {k.lower(): v for k, v in resp.headers.items()}
            return resp.status, hdrs, resp.read().decode()
    except urllib.error.HTTPError as e:
        hdrs = {k.lower(): v for k, v in e.headers.items()}
        return e.code, hdrs, e.read().decode()

def healthz():
    st, _, body = req("GET", "/healthz")
    try:
        return st, json.loads(body).get("status", ""), body[:300]
    except Exception:
        return st, "", body[:300]

def probe_mcp():
    return req("POST", "/mcp", {"jsonrpc": "2.0", "id": 1, "method": "initialize",
        "params": {"protocolVersion": "2025-11-25", "capabilities": {},
                   "clientInfo": {"name": "ar1-dep", "version": "1"}}})

art = {"project": sys.argv[5], "origin": base}

# 1) 基线
st, _, body = req("POST", "/api/auth/login", {"username": "linjian", "password": pw})
art["loginStatus"] = st
check("BASE-LOGIN", st == 200, "login status=%s" % st)
me_st, me_h, me_body = req("GET", "/api/me")
art["meStatusBefore"] = me_st
check("BASE-ME", me_st == 200, "/api/me status=%s" % me_st)
mcp_st, mcp_h, _ = probe_mcp()
art["mcpStatusBefore"] = mcp_st
art["mcpChallengeBefore"] = mcp_h.get("www-authenticate", "")
check("BASE-MCP-401", mcp_st == 401, "unauthenticated /mcp status=%s" % mcp_st)
check("BASE-MCP-CHALLENGE", "bearer" in mcp_h.get("www-authenticate", "").lower(),
      mcp_h.get("www-authenticate", "")[:140])
hz_st, hz_status, _ = healthz()
check("BASE-HEALTHZ", hz_st == 200 and hz_status == "ok", "healthz=%s/%s" % (hz_st, hz_status))

# 2) 停 PostgreSQL，用同一会话探测
subprocess.run(["docker", "stop", pg], capture_output=True)
time.sleep(3)
me_st, me_h, me_body = req("GET", "/api/me")
art["meStatusDown"] = me_st
art["meBodyDown"] = me_body[:500]
check("DOWN-ME-5XX", 500 <= me_st < 600, "authenticated /api/me status=%s (expect 5xx)" % me_st)
bad_words = ("invalid_token", "invalid_session", "unauthorized", "重新授权", "重新登录")
lower = me_body.lower()
check("DOWN-ME-NO-REAUTH-HINT", not any(w.lower() in lower for w in bad_words),
      "body has no credential-invalid hint: %s" % me_body[:200].replace("\n", " "))
check("DOWN-ME-NO-CHALLENGE", me_h.get("www-authenticate", "") == "",
      "5xx WWW-Authenticate=%r" % me_h.get("www-authenticate", ""))
hz_st, hz_status, hz_body = healthz()
check("DOWN-HEALTHZ-NOT-OK", not (hz_st == 200 and hz_status == "ok"),
      "healthz=%s/%s body=%s" % (hz_st, hz_status, hz_body[:160].replace("\n", " ")))

# 3) 恢复 PostgreSQL，同一会话（cookie jar 未清）无需重新登录
subprocess.run(["docker", "start", pg], capture_output=True)
ok = False
for _ in range(120):
    st, status, _ = healthz()
    if st == 200 and status == "ok":
        ok = True
        break
    time.sleep(1)
check("RECOVER-HEALTHZ", ok, "healthz recovered ok=%s" % ok)
me_st, _, _ = req("GET", "/api/me")
art["meStatusAfter"] = me_st
check("RECOVER-ME-200", me_st == 200, "same session /api/me status=%s (no re-login)" % me_st)
mcp_st, mcp_h, _ = probe_mcp()
check("RECOVER-MCP-401", mcp_st == 401, "unauthenticated /mcp status=%s" % mcp_st)
check("RECOVER-MCP-CHALLENGE", "bearer" in mcp_h.get("www-authenticate", "").lower(),
      mcp_h.get("www-authenticate", "")[:140])

failed = sum(1 for c in checks if c[1] == "FAIL")
result = "PASS" if failed == 0 else "FAIL"
with open(out + "/checks.tsv", "w", encoding="utf-8") as fh:
    for c in checks:
        fh.write("\t".join(c) + "\n")
art["result"] = result
art["failed"] = failed
art["packageVersion"] = __import__("os").environ.get("GA_PACKAGE_VERSION", "")
art["migrationHead"] = __import__("os").environ.get("GA_MIGRATION_HEAD", "")
art["generatedAt"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
json.dump(art, open(out + "/ar1-dependency.json", "w"), ensure_ascii=False, indent=2)
print("AR-1 dependency result=%s failed=%d" % (result, failed))
sys.exit(0 if result == "PASS" else 1)
PY
RC=$?
if [[ "$RC" -eq 0 ]]; then
  printf 'result=PASS\n' >"$OUT/result.txt"
else
  printf 'result=FAIL\n' >"$OUT/result.txt"
fi
echo "AR-1 依赖故障证据：$OUT"
exit "$RC"
