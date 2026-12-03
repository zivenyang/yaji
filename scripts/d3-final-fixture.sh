#!/usr/bin/env bash
# AR-6 最终同包演练：在已运行的同包（或升级后）实例上制造隔离 fixture。
#
# 产出（只写隔离环境）：
#   - /tmp 状态文件（0600，含短时凭据，不写入证据）
#   - 证据目录 fixture-summary.json（仅 ID/状态/HTTP 码，不含秘密）
#
# 覆盖 fixture：3 个作品（2 个经人工审批公开、1 个 pending 审批）、下载/预览票据、
# 未完成旧上传、未消费 PUT 授权、成员/管理员 OAuth token、未消费授权码、
# 一个用于停用的额外账号。
set -euo pipefail
ENV_FILE="${1:?usage: d3-final-fixture.sh <env> <meta.json> <state.json> <evidence-dir> <admin-password-file> <project>}"
META="${2:?meta.json}"
STATE="${3:?state.json}"
EVID="${4:?evidence dir}"
ADMIN_PW_FILE="${5:?admin password file}"
PROJECT="${6:?project}"

mkdir -p "$(dirname "$STATE")" "$EVID"
chmod 700 "$(dirname "$STATE")" 2>/dev/null || true

export AR6_ENV_FILE="$ENV_FILE" AR6_META="$META" AR6_STATE="$STATE" AR6_EVID="$EVID" \
       AR6_ADMIN_PW_FILE="$ADMIN_PW_FILE" AR6_PROJECT="$PROJECT"
python3 - <<'PY'
import base64, hashlib, http.cookiejar, json, os, re, secrets, subprocess, time, urllib.error, urllib.parse, urllib.request

env = {}
for line in open(os.environ["AR6_ENV_FILE"], encoding="utf-8"):
    line = line.strip()
    if line and not line.startswith("#") and "=" in line:
        k, v = line.split("=", 1); env[k] = v.strip()
meta = json.load(open(os.environ["AR6_META"], encoding="utf-8"))
base = "http://127.0.0.1:%d" % meta["ports"]["web"]
project = os.environ["AR6_PROJECT"]
admin_pw = open(os.environ["AR6_ADMIN_PW_FILE"], encoding="utf-8").read().strip()

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs): return None

class Web:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())
    def request(self, method, path, body=None, headers=None, form=False):
        url = path if path.startswith("http") else base + path
        h = {"Accept": "application/json"}; h.update(headers or {})
        data = None
        if body is not None:
            if isinstance(body, bytes): data = body
            elif form:
                data = urllib.parse.urlencode(body).encode()
                h["Content-Type"] = "application/x-www-form-urlencoded"
            else:
                data = json.dumps(body).encode(); h["Content-Type"] = "application/json"
        try:
            r = self.op.open(urllib.request.Request(url, data=data, headers=h, method=method), timeout=60)
            return r.status, dict(r.headers), r.read()
        except urllib.error.HTTPError as e:
            return e.code, dict(e.headers), e.read()
    def json(self, method, path, body=None, headers=None, form=False):
        st, h, raw = self.request(method, path, body, headers, form)
        try: doc = json.loads(raw) if raw else {}
        except Exception: doc = {"_raw": raw[:300].decode("utf-8", "replace")}
        return st, doc, raw
    def csrf(self):
        for c in self.jar:
            if c.name == "yaji_csrf": return c.value
        return ""
    def cookie_header(self):
        return "; ".join("%s=%s" % (c.name, c.value) for c in self.jar if c.value)

def find_key(obj, key):
    if isinstance(obj, dict):
        if key in obj: return obj[key]
        for v in obj.values():
            got = find_key(v, key)
            if got is not None: return got
    elif isinstance(obj, list):
        for v in obj:
            got = find_key(v, key)
            if got is not None: return got
    return None

def psql(sql):
    out = subprocess.check_output(
        ["docker", "exec", "%s-postgres-1" % project, "psql", "-U", "yaji", "-d", "yaji", "-tAq", "-c", sql])
    return out.decode().strip()

def multipart(fields):
    boundary = "----ar6" + secrets.token_hex(10)
    out = b""
    for k, v in fields.items():
        out += ('--%s\r\nContent-Disposition: form-data; name="%s"\r\n\r\n%s\r\n' % (boundary, k, v)).encode()
    out += ("--%s--\r\n" % boundary).encode()
    return out, "multipart/form-data; boundary=%s" % boundary

def oauth(web, scope, resource=True, exchange=True):
    st, reg, _ = web.json("POST", "/oauth/register", {
        "client_name": "ar6-final-fixture", "redirect_uris": ["http://127.0.0.1:53682/ar6-cb"],
        "grant_types": ["authorization_code", "refresh_token"], "response_types": ["code"],
        "token_endpoint_auth_method": "none", "scope": scope,
    })
    if st not in (200, 201): raise RuntimeError("oauth register HTTP %s %s" % (st, reg))
    cid = reg["client_id"]
    verifier = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    q = {"response_type": "code", "client_id": cid, "redirect_uri": "http://127.0.0.1:53682/ar6-cb",
         "state": secrets.token_urlsafe(16), "code_challenge": challenge, "code_challenge_method": "S256",
         "scope": scope}
    if resource: q["resource"] = base + "/mcp"
    st, h, raw = web.request("GET", "/oauth/authorize?" + urllib.parse.urlencode(q))
    m = re.search(rb'name="state_token" value="([^"]*)"', raw)
    if not m: raise RuntimeError("authorize no state_token HTTP %s" % st)
    st, h, _ = web.request("POST", "/oauth/authorize", urllib.parse.urlencode({
        "state_token": m.group(1).decode(), "decision": "approve"}).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"})
    if st != 302: raise RuntimeError("authorize approve HTTP %s" % st)
    code = urllib.parse.parse_qs(urllib.parse.urlparse(h.get("Location", "")).query).get("code", [""])[0]
    if not code: raise RuntimeError("approve no code")
    if not exchange:
        return {"code": code, "verifier": verifier, "client_id": cid, "redirect_uri": "http://127.0.0.1:53682/ar6-cb"}
    form = {"grant_type": "authorization_code", "code": code,
            "redirect_uri": "http://127.0.0.1:53682/ar6-cb", "client_id": cid, "code_verifier": verifier}
    if resource: form["resource"] = base + "/mcp"
    st, tok, _ = Web().json("POST", "/oauth/token", form, form=True)
    if st != 200: raise RuntimeError("token HTTP %s %s" % (st, tok))
    return tok

def mcp(token, payload):
    r = urllib.request.urlopen(urllib.request.Request(
        base + "/mcp", data=json.dumps(payload).encode(), method="POST",
        headers={"Authorization": "Bearer " + token, "Content-Type": "application/json",
                 "Accept": "application/json, text/event-stream"}), timeout=60)
    return json.loads(r.read())

def create_work(web, admin, title, semver, payload_text, approve_public):
    csrf = web.csrf()
    st, work, _ = web.json("POST", "/api/works", {"title": title, "kind": "prompt",
                                                 "summary": "AR-6 final same-package fixture"}, {"X-CSRF-Token": csrf})
    if st != 201: raise RuntimeError("create work HTTP %s %s" % (st, work))
    work_id = work["id"]
    payload = payload_text.encode()
    sha = "sha256:" + hashlib.sha256(payload).hexdigest()
    st, up, _ = web.json("POST", "/api/transfers/uploads", {"filename": "prompt.md", "size": len(payload),
                                                            "sha256": sha}, {"X-CSRF-Token": csrf})
    if st not in (200, 201): raise RuntimeError("create upload HTTP %s %s" % (st, up))
    upload_id, url = up["uploadId"], up["url"]
    st, _, _ = Web().request("PUT", url, payload, {"Content-Type": "application/octet-stream"})
    if st != 200: raise RuntimeError("upload put HTTP %s" % st)
    st, comp, _ = web.json("POST", "/api/transfers/uploads/%s/complete" % upload_id,
                           {"sha256": sha, "size": len(payload)}, {"X-CSRF-Token": csrf})
    if st != 200: raise RuntimeError("upload complete HTTP %s %s" % (st, comp))
    body, ctype = multipart({"semver": semver, "notes": "AR-6 final fixture", "uploadId": upload_id})
    st, ver, _ = web.json("POST", "/api/works/%s/versions" % work_id, body,
                          {"X-CSRF-Token": csrf, "Content-Type": ctype})
    if st != 201: raise RuntimeError("create version HTTP %s %s" % (st, ver))
    version_id = ver["version"]["id"]
    st, pub, _ = web.json("POST", "/api/works/%s/versions/%s/publish" % (work_id, version_id), {},
                          {"X-CSRF-Token": csrf})
    if st != 200: raise RuntimeError("publish HTTP %s %s" % (st, pub))
    st, vis, _ = web.json("PATCH", "/api/works/%s" % work_id, {"visibility": "public"},
                          {"X-CSRF-Token": csrf})
    if st != 202 or not vis.get("approvalId"):
        raise RuntimeError("request public HTTP %s %s" % (st, vis))
    approval_id = vis["approvalId"]
    if approve_public:
        st, dec, _ = admin.json("POST", "/api/approvals/%s/approve" % approval_id,
                                {"reason": "AR-6 fixture: approve public"}, {"X-CSRF-Token": admin.csrf()})
        if st != 200: raise RuntimeError("approve HTTP %s %s" % (st, dec))
    return {"workId": work_id, "versionId": version_id, "approvalId": approval_id,
            "uploadId": upload_id, "approved": bool(approve_public)}

result = {"base": base, "steps": [], "state": {}}
def step(name, ok, detail=""):
    result["steps"].append({"name": name, "result": "PASS" if ok else "FAIL", "detail": detail})
    print(("PASS  " if ok else "FAIL  ") + name + (("（%s）" % detail) if detail else ""))

# 1) member + extra disabled account
member_name = "ar6fix" + secrets.token_hex(3)
member_pw = secrets.token_urlsafe(20)
m = Web()
st, reg, _ = m.json("POST", "/api/auth/register", {"username": member_name, "password": member_pw,
                                                   "displayName": "AR-6 Fixture Member"})
step("member_register", st == 201, "HTTP %s" % st)
st, _, _ = m.json("POST", "/api/auth/login", {"username": member_name, "password": member_pw})
step("member_login", st == 200, "HTTP %s" % st)
csrf = m.csrf()
disabled_name = "ar6dis" + secrets.token_hex(3)
d = Web()
st, dis, _ = d.json("POST", "/api/auth/register", {"username": disabled_name,
                                                   "password": secrets.token_urlsafe(20),
                                                   "displayName": "AR-6 Fixture Disabled"})
step("extra_user_register", st == 201, "HTTP %s" % st)
disabled_user_id = dis.get("user", {}).get("id") if isinstance(dis.get("user"), dict) else None
if not disabled_user_id:
    disabled_user_id = psql("select id from users where username='%s'" % disabled_name.replace("'", "''"))

# 2) admin session + admin OAuth token
admin = Web()
st, _, _ = admin.json("POST", "/api/auth/login", {"username": "admin", "password": admin_pw})
step("admin_login", st == 200, "HTTP %s" % st)
admin_id = psql("select id from users where username='admin'")
admin_token = oauth(admin, "yaji:read yaji:admin yaji:publish", resource=False)
step("admin_oauth_token", bool(admin_token.get("access_token")), "scope=%s" % admin_token.get("scope", ""))

# 3) works: A approved public (takedown + tickets), B pending (approval cancel), C approved public (privatize)
work_a = create_work(m, admin, "AR-6 公开作品 A（下架目标）", "v1.0.0", "# AR-6 A\n\npublic fixture A\n", True)
step("work_A_approve_public", True, "work=%s approval=%s" % (work_a["workId"], work_a["approvalId"]))
work_b = create_work(m, admin, "AR-6 待审作品 B（审批撤销目标）", "v1.0.0", "# AR-6 B\n\npending approval fixture\n", False)
step("work_B_pending_approval", True, "work=%s approval=%s" % (work_b["workId"], work_b["approvalId"]))
work_c = create_work(m, admin, "AR-6 公开作品 C（转私目标）", "v1.0.0", "# AR-6 C\n\npublic fixture C\n", True)
step("work_C_approve_public", True, "work=%s approval=%s" % (work_c["workId"], work_c["approvalId"]))

# 4) tickets on public work A
tickets = {}
for kind in ("download", "preview"):
    st, doc, _ = m.json("POST", "/api/works/%s/versions/%s/%s-ticket" % (
        work_a["workId"], work_a["versionId"], kind), {}, {"X-CSRF-Token": csrf})
    tickets[kind] = {"http": st, "url": doc.get("url", "")}
    step("ticket_%s" % kind, st == 200 and bool(doc.get("url")), "HTTP %s" % st)

# 5) unfinished legacy upload (no PUT)
st, up, _ = m.json("POST", "/api/transfers/uploads", {"filename": "ar6-pending.bin", "size": 64,
                                                     "sha256": "sha256:" + "3" * 64}, {"X-CSRF-Token": csrf})
pending_upload = up.get("uploadId", "")
step("pending_legacy_upload", st in (200, 201) and bool(pending_upload), "HTTP %s" % st)

# 6) OAuth member tokens + unconsumed code + PUT grant
mcp_tok = oauth(m, "yaji:read yaji:social yaji:feedback yaji:publish", resource=True)
instance_tok = oauth(m, "yaji:read yaji:social yaji:feedback yaji:publish", resource=False)
unconsumed = oauth(m, "yaji:read yaji:publish", resource=True, exchange=False)
step("member_mcp_token", bool(mcp_tok.get("access_token")))
step("member_instance_token", bool(instance_tok.get("access_token")))
step("unconsumed_code", bool(unconsumed.get("code")))
payload = b"ar6 unconsumed put grant\n"; sha = "sha256:" + hashlib.sha256(payload).hexdigest()
r = mcp(mcp_tok["access_token"], {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {
    "name": "yaji_create_upload", "arguments": {"filename": "ar6-grant.txt", "size": len(payload),
                                                "sha256": sha, "transferMode": "put_grant"}}})
grant_upload = find_key(r.get("result", {}).get("structuredContent") or {}, "uploadId")
step("put_grant_session", bool(grant_upload))
r = mcp(mcp_tok["access_token"], {"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {
    "name": "yaji_issue_upload_grant", "arguments": {"uploadId": grant_upload, "sha256": sha[7:]}}})
sc = r.get("result", {}).get("structuredContent") or {}
grant_url, grant_headers = find_key(sc, "url"), find_key(sc, "headers") or {}
step("put_grant_issued", bool(grant_url) and bool(grant_headers.get("X-Yaji-Transfer-Token")),
     "no consumption")

state = {
    "member": {"username": member_name, "password": member_pw},
    "admin": {"username": "admin", "password": admin_pw},
    "admin_user_id": admin_id,
    "disabled_user_id": disabled_user_id,
    "works": {"A": work_a, "B": work_b, "C": work_c},
    "tickets": tickets,
    "pending_upload": pending_upload,
    "member_cookie": m.cookie_header(),
    "admin_cookie": admin.cookie_header(),
    "mcp_token": mcp_tok,
    "instance_token": instance_tok,
    "admin_token": admin_token,
    "unconsumed_code": unconsumed,
    "put_grant": {"uploadId": grant_upload, "url": grant_url, "headers": grant_headers,
                  "sha256": sha, "size": len(payload)},
}
with open(os.environ["AR6_STATE"], "w", encoding="utf-8") as fh:
    json.dump(state, fh, ensure_ascii=False, indent=2)
os.chmod(os.environ["AR6_STATE"], 0o600)

summary = {"fixtureAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
           "base": base, "member": member_name, "adminUserId": admin_id,
           "disabledUserId": disabled_user_id,
           "works": {"A": work_a, "B": work_b, "C": work_c},
           "tickets": {k: {"http": v["http"], "issued": bool(v["url"])} for k, v in tickets.items()},
           "pendingUpload": bool(pending_upload), "putGrantIssued": bool(grant_url),
           "steps": result["steps"],
           "pass": sum(1 for s in result["steps"] if s["result"] == "PASS"),
           "fail": sum(1 for s in result["steps"] if s["result"] == "FAIL")}
with open(os.path.join(os.environ["AR6_EVID"], "fixture-summary.json"), "w", encoding="utf-8") as fh:
    json.dump(summary, fh, ensure_ascii=False, indent=2); fh.write("\n")
print(json.dumps({"state": os.environ["AR6_STATE"], "evidence": os.environ["AR6_EVID"],
                  "pass": summary["pass"], "fail": summary["fail"]}, ensure_ascii=False))
if summary["fail"]:
    raise SystemExit(1)
PY
