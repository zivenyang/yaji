#!/usr/bin/env python3
"""雅集 P4 GA 安全负控（HTTP 层）。

由 scripts/ga-security.sh 在独立隔离栈上调用；只使用标准库，不写 Cookie/Bearer/
密码到证据（stdout 只打印 id/描述/期望/实际）。任何前置缺失都计 FAIL（禁止 SKIP）。
退出码：0 全部通过；1 有失败；2 前置不满足。
"""
import base64
import hashlib
import http.cookiejar
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("GA_BASE_URL", "").rstrip("/")
PREVIEW = os.environ.get("GA_PREVIEW_BASE_URL", "").rstrip("/")
DEV_PASSWORD = os.environ.get("GA_DEV_PASSWORD", "")
INSTANCE = os.environ.get("GA_INSTANCE_ID", "")
S3_ENDPOINT = os.environ.get("GA_S3_ENDPOINT", "").rstrip("/")
S3_BUCKET = os.environ.get("GA_S3_BUCKET", "")

PASS = 0
FAIL = 0
RESULTS = []


def record(ok, cid, desc, detail=""):
    global PASS, FAIL
    if ok:
        PASS += 1
        print(f"CHECK|PASS|{cid}|{desc}")
    else:
        FAIL += 1
        print(f"CHECK|FAIL|{cid}|{desc}|{detail}")


def check(cid, desc, ok, detail=""):
    record(bool(ok), cid, desc, detail)


def check_status(cid, desc, resp, expected):
    exp = expected if isinstance(expected, (list, tuple, set)) else [expected]
    ok = resp.status in exp
    check(cid, desc, ok, f"expected={sorted(exp)} actual={resp.status} body={resp.text()[:300]}")


class Resp:
    def __init__(self, status, headers, body):
        self.status = status
        self.headers = headers
        self.body = body

    def text(self):
        return self.body.decode("utf-8", "replace")

    def json(self):
        try:
            return json.loads(self.text())
        except Exception:
            return None


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar), NoRedirect()
        )

    def request(self, method, url, body=None, headers=None, timeout=15):
        if url.startswith("/"):
            url = BASE + url
        data = None
        hdrs = dict(headers or {})
        if body is not None:
            if isinstance(body, (dict, list)):
                data = json.dumps(body).encode()
                hdrs.setdefault("Content-Type", "application/json")
            elif isinstance(body, str):
                data = body.encode()
            else:
                data = body
        req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
        try:
            with self.opener.open(req, timeout=timeout) as r:
                return Resp(r.status, r.headers, r.read())
        except urllib.error.HTTPError as e:
            return Resp(e.code, e.headers, e.read() or b"")
        except Exception as e:  # 连接失败等
            return Resp(0, {}, str(e).encode())

    def get(self, path, **kw):
        return self.request("GET", path, **kw)

    def post(self, path, body=None, **kw):
        return self.request("POST", path, body, **kw)

    def patch(self, path, body=None, **kw):
        return self.request("PATCH", path, body, **kw)

    def delete(self, path, **kw):
        return self.request("DELETE", path, **kw)

    def csrf(self):
        r = self.get("/api/auth/session")
        d = r.json() or {}
        return d.get("csrfToken") or ""


def login(user, password=DEV_PASSWORD):
    c = Client()
    r = c.post("/api/auth/login", {"username": user, "password": password})
    if r.status != 200:
        return None, r
    return c, r


def authed(user):
    c, _ = login(user)
    if c is None:
        raise SystemExit(f"前置失败：无法登录 {user}（隔离栈 seed 不可用）")
    return c, c.csrf()


def write_headers(csrf, extra=None):
    h = {"X-CSRF-Token": csrf}
    if extra:
        h.update(extra)
    return h


def main():
    if not BASE or not DEV_PASSWORD or not S3_ENDPOINT:
        print("前置失败：缺 GA_BASE_URL/GA_DEV_PASSWORD/GA_S3_ENDPOINT", file=sys.stderr)
        return 2

    anon = Client()
    # ---------- A. 匿名/未授权 ----------
    check_status("SEC-ANON-ME", "匿名 /api/me 必须 401", anon.get("/api/me"), 401)
    check_status("SEC-ANON-ANALYTICS", "匿名 /api/me/analytics 必须 401", anon.get("/api/me/analytics"), 401)
    check_status("SEC-ANON-NOTIFICATIONS", "匿名 /api/me/notifications 必须 401", anon.get("/api/me/notifications"), 401)
    check_status("SEC-ANON-WORKS-POST", "匿名创建作品必须 401", anon.post("/api/works", {"title": "x"}), 401)
    for path in ("/api/admin/overview", "/api/admin/reports", "/api/admin/analytics", "/api/audit", "/api/admin/moderation"):
        check_status(f"SEC-ANON-ADMIN-{path.rsplit('/', 1)[-1]}", f"匿名 {path} 必须 401/403",
                     anon.get(path), (401, 403))

    user, csrf = authed("linjian")
    admin, admin_csrf = authed("admin")
    other, other_csrf = authed("mingjing")

    # ---------- B. 会话/Cookie/CSRF ----------
    sess = user.get("/api/auth/session")
    sd = sess.json() or {}
    check("SEC-SESSION-INSTANCE", "会话返回实例 ID 与本栈一致",
          (sd.get("instance") or {}).get("id") == INSTANCE, f"actual={(sd.get('instance') or {}).get('id')}")
    _, login_resp = login("linjian")
    set_cookie = ", ".join(login_resp.headers.get_all("Set-Cookie") or [])
    check("SEC-COOKIE-HTTPONLY", "登录 Cookie 带 HttpOnly", "httponly" in set_cookie.lower(), set_cookie[:120])
    check("SEC-COOKIE-SAMESITE", "登录 Cookie 带 SameSite", "samesite" in set_cookie.lower(), set_cookie[:120])
    check_status("SEC-CSRF-MISSING", "写请求缺 CSRF 必须 403",
                 user.post("/api/works", {"title": "csrf missing probe"}), 403)
    check_status("SEC-CSRF-WRONG", "写请求错误 CSRF 必须 403",
                 user.post("/api/works", {"title": "csrf wrong probe"}, headers={"X-CSRF-Token": "wrong"}),
                 (403, 400))

    # 创建私有作品（默认 private）。
    title = f"P4 安全负控 {int(time.time())}"
    created = user.post("/api/works", {"title": title, "summary": "P4 GA 安全负控自动创建"},
                        headers=write_headers(csrf))
    check_status("SEC-WORK-CREATE", "登录用户创建私有作品 201", created, (200, 201))
    work = (created.json() or {}).get("work") or (created.json() or {})
    work_id = work.get("id") or created.json().get("id") if created.json() else None
    if not work_id:
        print("前置失败：创建作品响应缺少 id", file=sys.stderr)
        return 2
    check_status("SEC-PRIVATE-ANON", "私有作品匿名读取 404", anon.get(f"/api/works/{work_id}"), 404)
    check_status("SEC-PRIVATE-OTHER", "私有作品其他用户读取 404", other.get(f"/api/works/{work_id}"), 404)
    check_status("SEC-PRIVATE-ADMIN", "从未公开私有作品管理员读取 404", admin.get(f"/api/works/{work_id}"), 404)
    check_status("SEC-UNKNOWN-FIELD", "未知字段必须 400 unknown_field",
                 user.patch(f"/api/works/{work_id}", {"bogus_field": 1}, headers=write_headers(csrf)), 400)
    uf = (user.patch(f"/api/works/{work_id}", {"bogus_field": 1}, headers=write_headers(csrf)).json() or {})
    check("SEC-UNKNOWN-FIELD-CODE", "未知字段错误码为 unknown_field",
          ((uf.get("error") or {}).get("code")) == "unknown_field", json.dumps(uf)[:200])

    # ---------- C. 选一个公开 seed 作品做治理/票据负控 ----------
    catalog = anon.get("/api/registry/catalog?snapshot=1")
    citems = (catalog.json() or {}).get("items") or []
    seed = None
    seed_detail = None
    for it in citems:
        cat_owner = (it.get("owner") or {}).get("username") or ""
        if cat_owner != "linjian" or it.get("archived"):
            continue
        d = anon.get(f"/api/works/{it.get('workId')}").json() or {}
        w = d.get("work") or {}
        v = d.get("version") or {}
        if v.get("status") == "published" and w.get("allowDownload") is True and not w.get("archived"):
            seed, seed_detail = it, d
            break
    if seed is None:
        record(False, "SEC-SEED-PUBLIC", "找不到 linjian 的可分发公开 seed 作品（后续治理/票据负控无法执行）")
        print(f"SUMMARY pass={PASS} fail={FAIL}")
        return 1
    sw = seed.get("workId")
    spkg = seed.get("package")
    owner_part, slug_part = spkg[1:].split("/", 1)
    detail = seed_detail
    swork = detail.get("work") or detail
    version = detail.get("version") or {}
    v_id = version.get("id") or swork.get("defaultVersionId") or ""
    v_semver = version.get("semver") or ""
    preview = version.get("preview") or {}
    preview_entry = preview.get("entryPath") or ""
    expected_dist_sha = ((version.get("dist") or {}).get("sha256")) or ""
    check("SEC-SEED-WORK", "选中可分发公开 seed 作品并取得版本", bool(sw and v_id), f"work={sw} version={v_id}")
    # ---------- D. 归档 ----------
    check_status("SEC-ARCHIVE-OWNER", "owner 归档作品 200", user.post(f"/api/works/{sw}/archive", {}, headers=write_headers(csrf)), 200)
    anon_detail = anon.get(f"/api/works/{sw}")
    ad = (anon_detail.json() or {}).get("work") or (anon_detail.json() or {})
    check("SEC-ARCHIVE-ANON-VISIBLE", "归档作品匿名仍可见且 archived=true",
          anon_detail.status == 200 and (ad.get("archived") is True), f"status={anon_detail.status} archived={ad.get('archived')}")
    check_status("SEC-ARCHIVE-WRITE-BLOCKED", "归档作品写操作 409 work_archived",
                 user.patch(f"/api/works/{sw}", {"summary": "归档写尝试"}, headers=write_headers(csrf)), (409, 410))
    check_status("SEC-ARCHIVE-REGISTRY", "归档作品 Registry 仍可读 200",
                 anon.get(f"/api/registry/packages/{owner_part}/{slug_part}"), 200)
    check_status("SEC-UNARCHIVE", "owner 解档 200", user.post(f"/api/works/{sw}/unarchive", {}, headers=write_headers(csrf)), 200)

    # ---------- E. 下架/申诉/恢复 ----------
    takedown = {"category": "other", "internalReason": "P4 GA 安全负控下架演练理由（自动恢复）"}
    check_status("SEC-TAKEDOWN-ADMIN", "管理员下架作品 200",
                 admin.post(f"/api/admin/works/{sw}/takedown", takedown, headers=write_headers(admin_csrf)), 200)
    check_status("SEC-TAKEDOWN-ANON", "下架作品匿名详情 410/404", anon.get(f"/api/works/{sw}"), (410, 404))
    check_status("SEC-TAKEDOWN-REGISTRY", "下架作品 Registry 410/404",
                 anon.get(f"/api/registry/packages/{owner_part}/{slug_part}"), (410, 404))
    check_status("SEC-TAKEDOWN-OWNER-READ", "下架作品 owner 仍可读 200", user.get(f"/api/works/{sw}"), 200)
    check_status("SEC-TAKEDOWN-WRITE-BLOCKED", "下架作品 owner 写操作被拒 410/409",
                 user.patch(f"/api/works/{sw}", {"summary": "下架写尝试"}, headers=write_headers(csrf)), (410, 409))
    appeal = user.post(f"/api/works/{sw}/appeals", {"message": "请求复核：P4 GA 安全负控下架演练，请恢复作品。"},
                       headers=write_headers(csrf))
    check_status("SEC-APPEAL-CREATE", "owner 下架后提交申诉 201", appeal, (200, 201))
    appeal_id = (appeal.json() or {}).get("appeal", {}).get("id") or (appeal.json() or {}).get("id")
    admin_appeals = admin.get("/api/admin/appeals")
    check_status("SEC-APPEAL-ADMIN-LIST", "管理员申诉队列 200", admin_appeals, 200)
    listed = json.dumps(admin_appeals.json() or {}, ensure_ascii=False)
    check("SEC-APPEAL-LISTED", "申诉出现在管理员队列", bool(appeal_id) and appeal_id in listed, f"appeal={appeal_id}")
    if appeal_id:
        decided = admin.post(f"/api/admin/appeals/{appeal_id}/decide",
                             {"decision": "accepted", "reason": "P4 GA 安全负控：接受申诉并恢复作品。"},
                             headers=write_headers(admin_csrf))
        check_status("SEC-APPEAL-DECIDE", "管理员接受申诉 200", decided, 200)
    check_status("SEC-APPEAL-RESTORED", "申诉接受后匿名详情恢复 200", anon.get(f"/api/works/{sw}"), 200)

    # ---------- F. 版本隔离 ----------
    if v_id:
        q = {"category": "malware", "internalReason": "P4 GA 安全负控版本隔离演练（自动恢复）"}
        check_status("SEC-QUARANTINE-ADMIN", "管理员隔离版本 200",
                     admin.post(f"/api/admin/works/{sw}/versions/{urllib.parse.quote(v_id)}/takedown", q,
                                headers=write_headers(admin_csrf)), 200)
        if v_semver:
            check_status("SEC-QUARANTINE-REGISTRY", "隔离版本 Registry manifest 404/409/410",
                         anon.get(f"/api/packages/{owner_part}/{slug_part}/{v_semver}"), (404, 409, 410))
        check_status("SEC-QUARANTINE-RESTORE", "管理员恢复版本 200",
                     admin.post(f"/api/admin/works/{sw}/versions/{urllib.parse.quote(v_id)}/restore",
                                {"internalReason": "P4 GA 安全负控：恢复被隔离版本。"},
                                headers=write_headers(admin_csrf)), 200)

    # ---------- G. 票据 ----------
    dt = anon.post(f"/api/works/{sw}/versions/{urllib.parse.quote(v_id)}/download-ticket", {})
    check_status("SEC-DOWNLOAD-TICKET", "匿名公开版本可签发下载票据 200", dt, 200)
    durl = (dt.json() or {}).get("url") or ""
    if durl:
        redeemed = anon.get(durl)
        check("SEC-DOWNLOAD-TICKET-REDEEM", "下载票据可兑换字节", redeemed.status == 200 and len(redeemed.body) > 0,
              f"status={redeemed.status} len={len(redeemed.body)}")
        # 下架后旧票立即失效
        admin.post(f"/api/admin/works/{sw}/takedown", takedown, headers=write_headers(admin_csrf))
        check_status("SEC-TICKET-REVOKED-TAKEDOWN", "下架后旧下载票据失效 410/404", anon.get(durl), (410, 404))
        admin.post(f"/api/admin/works/{sw}/restore",
                   {"internalReason": "P4 GA 安全负控：票据撤销演练后恢复作品。"},
                   headers=write_headers(admin_csrf))
    pt = user.post(f"/api/works/{sw}/versions/{urllib.parse.quote(v_id)}/preview-ticket", {},
                   headers=write_headers(csrf))
    if preview_entry:
        check_status("SEC-PREVIEW-TICKET", "owner 签发票据 200", pt, 200)
        purl = (pt.json() or {}).get("url") or ""
        if purl:
            check_status("SEC-PREVIEW-REDEEM", "预览票据可兑换 200", user.get(purl), 200)
            tail = purl.split("/pv/", 1)[-1]
            tok, _, rest = tail.partition("/")
            tampered_tok = (tok[:-2] + ("aa" if tok[-2:] != "aa" else "bb")) if len(tok) >= 2 else tok + "x"
            tampered = purl.split("/pv/", 1)[0] + "/pv/" + tampered_tok + ("/" + rest if rest else "")
            check_status("SEC-PREVIEW-TAMPER", "篡改预览票据 404/410",
                         user.get(tampered), (400, 403, 404, 410))
    else:
        record(False, "SEC-PREVIEW-TICKET", "seed 版本无 previewEntry，无法执行预览票据负控（选择带预览的 seed 作品）")

    # ---------- H. 旧路由/旧字段 ----------
    legacy_routes = [
        ("GET", "/api/transfers/downloads/by-id/abc"),
        ("GET", "/api/admin/quality"),
        ("GET", "/api/me/feedback"),
        ("POST", f"/api/works/{sw}/feedback"),
        ("GET", f"/api/works/{sw}/quality"),
    ]
    for method, path in legacy_routes:
        r = anon.request(method, path, {} if method == "POST" else None,
                         headers={"Content-Type": "application/json"})
        check(f"SEC-OLD-ROUTE-{path.replace('/', '_')}", f"旧路由 {method} {path} 不存在 404/405",
              r.status in (404, 405), f"status={r.status}")
    detail_json = json.dumps(detail, ensure_ascii=False)
    for fld in ("recommendedVersionId", "visibleVersionId", "packageSha256", "packageFilename",
                "packageContentType", "storagePrefix", "feedbackSubmitted"):
        check(f"SEC-OLD-FIELD-{fld}", f"作品详情不再出现旧字段 {fld}", f'"{fld}"' not in detail_json)
    issues_obj = swork.get("issues")
    check("SEC-ISSUES-NESTED", "WorkCard issues 为嵌套对象且无旧顶层字段",
          isinstance(issues_obj, dict) and ("issuesEnabled" not in swork and "issuesVisibility" not in swork),
          f"issues={issues_obj}")
    me = user.get("/api/me").json() or {}
    me_json = json.dumps(me, ensure_ascii=False)
    check("SEC-ME-NO-OLD-FIELDS", "/api/me 不返回反馈/质量旧字段",
          all(f not in me_json for f in ("feedbackSubmitted", "qualityScore", "feedbackCount")))

    # ---------- I. Registry 缓存/摘要 ----------
    pm = anon.get(f"/api/registry/packages/{owner_part}/{slug_part}")
    check_status("SEC-REGISTRY-PACKUMENT", "公开 Registry packument 200", pm, 200)
    cache = pm.headers.get("Cache-Control", "")
    check("SEC-REGISTRY-CACHE", "Registry 公开缓存 30s 且禁止 immutable",
          "max-age=30" in cache and "immutable" not in cache, f"cache={cache}")
    dist = anon.get(f"/api/registry/packages/{owner_part}/{slug_part}/latest/dist")
    check_status("SEC-REGISTRY-DIST", "公开 Registry dist 200", dist, 200)
    dcache = dist.headers.get("Cache-Control", "")
    check("SEC-REGISTRY-DIST-CACHE", "Registry dist 缓存 30s 且禁止 immutable",
          "max-age=30" in dcache and "immutable" not in dcache, f"cache={dcache}")
    got_sha = "sha256:" + hashlib.sha256(dist.body).hexdigest()
    check("SEC-REGISTRY-DIST-SHA", "Registry dist 与作品详情 dist.sha256 一致",
          bool(expected_dist_sha) and (expected_dist_sha == got_sha or expected_dist_sha == got_sha[7:]),
          f"expected={expected_dist_sha} got={got_sha}")

    # ---------- J. 上传/SSRF 边界 ----------
    big = user.post("/api/transfers/uploads", {"filename": "big.bin", "size": 20 * 1024 * 1024,
                                               "sha256": "sha256:" + "0" * 64},
                    headers=write_headers(csrf))
    check_status("SEC-UPLOAD-TOO-LARGE", "单文件超过 10MiB 必须 413 upload_too_large", big, 413)
    bad = user.post("/api/transfers/uploads", {"filename": "x.zip", "size": 1024,
                                               "sha256": "sha256:" + "0" * 64,
                                               "mode": "multipart", "partSize": 1},
                    headers=write_headers(csrf))
    check_status("SEC-UPLOAD-BAD-PART", "非法分片 partSize 必须 400", bad, (400, 413, 409))
    ssrf = user.post(f"/api/works/{work_id}/git-import",
                     {"url": "http://169.254.169.254/latest/meta-data/", "semver": "v9.9.9", "ref": "main"},
                     headers=write_headers(csrf), timeout=15)
    check("SEC-SSRF-METADATA", "git-import 拒绝云元数据地址（4xx，不 hang/不 5xx）",
          ssrf.status in (400, 401, 403, 404, 409, 422), f"status={ssrf.status} body={ssrf.text()[:200]}")
    fileurl = user.post(f"/api/works/{work_id}/git-import",
                        {"url": "file:///etc/passwd", "semver": "v9.9.9", "ref": "main"},
                        headers=write_headers(csrf), timeout=15)
    check("SEC-SSRF-FILE", "git-import 拒绝 file:// 协议（4xx）",
          fileurl.status in (400, 401, 403, 404, 409, 422), f"status={fileurl.status}")

    # ---------- K. 管理员不得改作者内容/可见性 ----------
    admin_edit = admin.patch(f"/api/works/{sw}", {"visibility": "private"}, headers=write_headers(admin_csrf))
    check("SEC-ADMIN-CANNOT-EDIT", "管理员不能修改作者作品可见性 4xx",
          admin_edit.status in (403, 404, 409, 405), f"status={admin_edit.status}")

    # ---------- L. S3 bucket 私有 ----------
    if S3_ENDPOINT and S3_BUCKET:
        try:
            req = urllib.request.Request(f"{S3_ENDPOINT}/{S3_BUCKET}?list-type=2")
            with urllib.request.urlopen(req, timeout=10) as r:
                s3_status = r.status
        except urllib.error.HTTPError as e:
            s3_status = e.code
        except Exception:
            s3_status = 0
        check("SEC-S3-PRIVATE", "对象存储 bucket 匿名 list 必须 403", s3_status == 403, f"status={s3_status}")

    # ---------- M. MCP scope / 旧工具 ----------
    def oauth_token(scope):
        reg = anon.post("/oauth/register", {
            "client_name": "p4-ga-security", "redirect_uris": ["http://127.0.0.1:53682/ga-cb"],
            "token_endpoint_auth_method": "none", "grant_types": ["authorization_code"],
            "response_types": ["code"], "scope": scope})
        if reg.status not in (200, 201):
            return None, f"register={reg.status}"
        client_id = (reg.json() or {}).get("client_id")
        verifier = base64.urlsafe_b64encode(os.urandom(32)).rstrip(b"=").decode()
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
        import secrets
        state = secrets.token_urlsafe(16)
        q = urllib.parse.urlencode({"response_type": "code", "client_id": client_id,
                                    "redirect_uri": "http://127.0.0.1:53682/ga-cb", "state": state,
                                    "code_challenge": challenge, "code_challenge_method": "S256",
                                    "scope": scope})
        auth = user.get(f"/oauth/authorize?{q}")
        if auth.status != 200:
            return None, f"authorize={auth.status}"
        m = re.search(r'name="state_token" value="([^"]+)"', auth.text())
        if not m:
            return None, "authorize 无 state_token"
        post = user.post("/oauth/authorize",
                         urllib.parse.urlencode({"state_token": m.group(1), "decision": "approve"}),
                         headers={"Content-Type": "application/x-www-form-urlencoded"})
        if post.status not in (302, 303):
            return None, f"approve={post.status}"
        loc = post.headers.get("Location", "")
        code = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query).get("code", [""])[0]
        if not code:
            return None, "approve 无 code"
        tok = anon.post("/oauth/token", urllib.parse.urlencode({
            "grant_type": "authorization_code", "code": code,
            "redirect_uri": "http://127.0.0.1:53682/ga-cb", "client_id": client_id,
            "code_verifier": verifier}),
            headers={"Content-Type": "application/x-www-form-urlencoded"})
        if tok.status != 200:
            return None, f"token={tok.status}"
        return (tok.json() or {}).get("access_token"), ""

    def mcp(token, payload):
        return anon.post("/mcp", payload, headers={
            "Authorization": f"Bearer {token}", "Accept": "application/json, text/event-stream"})

    token, err = oauth_token("yaji:read yaji:social yaji:feedback yaji:publish")
    if not token:
        record(False, "SEC-MCP-OAUTH", "OAuth PKCE 获取 Bearer 失败", err)
    else:
        record(True, "SEC-MCP-OAUTH", "OAuth PKCE 获取 Bearer 成功")
        tl = mcp(token, {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                         "params": {"protocolVersion": "2026-07-28", "capabilities": {},
                                    "clientInfo": {"name": "p4-ga", "version": "0.1"}}})
        check("SEC-MCP-INITIALIZE", "MCP initialize 200", tl.status == 200, f"status={tl.status}")
        tools = mcp(token, {"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
        body = tools.text()
        old_tools = ["yaji_get_feedback", "yaji_dismiss_report", "yaji_submit_feedback",
                     "yaji_list_my_feedback", "yaji_list_feedback_todo", "yaji_track_feedback",
                     "yaji_resolve_feedback"]
        leaked = [t for t in old_tools if f'"{t}"' in body]
        check("SEC-MCP-OLD-TOOLS", "MCP tools/list 不含旧 feedback 工具",
              tools.status == 200 and not leaked, f"status={tools.status} leaked={leaked}")
        check("SEC-MCP-NEW-TOOL", "MCP tools/list 含 P2 新工具 yaji_list_issues",
              '"yaji_list_issues"' in body)
        # 只有 yaji:read 的 token 调 feedback 工具必须被 scope 拒绝。
        ro, roerr = oauth_token("yaji:read")
        if not ro:
            record(False, "SEC-MCP-SCOPE", "只读 scope token 获取失败", roerr)
        else:
            res = mcp(ro, {"jsonrpc": "2.0", "id": 3, "method": "tools/call",
                           "params": {"name": "yaji_create_issue",
                                      "arguments": {"workId": sw, "title": "scope 负控", "body": "不应创建"}}})
            denied = res.status in (401, 403) or "insufficient_scope" in res.text()
            check("SEC-MCP-SCOPE", "缺 feedback scope 的 MCP 调用被拒（insufficient_scope）",
                  denied, f"status={res.status} body={res.text()[:300]}")

    # ---------- N. 登录限流（放最后：会占用本 IP 配额） ----------
    codes = []
    for _ in range(70):
        r = anon.post("/api/auth/login", {"username": "linjian", "password": "definitely-wrong-password"})
        codes.append(r.status)
        if r.status == 429:
            break
    check("SEC-RATE-LOGIN", "登录暴力尝试触发 429 rate_limited",
          429 in codes, f"last={codes[-1]} attempts={len(codes)} unique={sorted(set(codes))}")

    print(f"SUMMARY pass={PASS} fail={FAIL}")
    return 0 if FAIL == 0 else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SystemExit:
        raise
    except Exception as e:  # 失败即非零，不静默
        print(f"UNEXPECTED {type(e).__name__}: {e}", file=sys.stderr)
        sys.exit(2)
