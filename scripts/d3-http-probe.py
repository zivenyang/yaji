#!/usr/bin/env python3
"""D3 隔离演练 HTTP/MCP 探针（远程 MCP 候选）。

只对隔离 compose 项目使用；不出网、不使用仓库 .env。
状态文件（含短时凭据）只写 /tmp 且 0600，不写证据目录。
证据只记录检查 ID、状态码、领域错误码，不记录 Bearer/Cookie/票据/PUT token。

模式：
  off             功能开关关闭：创建/签发/字节/完成/消费拒绝 + 旧 Web/Agent 模式可用；
                  同时生成备份前凭据与票据，写入状态文件。
  on              功能开关开启：put_grant 会话创建 + 签发 + 最小 PUT 正控。
  off-again       开关再次关闭：既有 put_grant 会话的签发/字节/完成/消费拒绝，读状态仍可用。
  negative        恢复实例撤销后：旧 Bearer/Cookie/授权码/refresh/票据/PUT 授权/PUT 字节负控。
  positive        恢复实例：新 Web 会话、新 OAuth 同意、MCP whoami、新上传会话正控。
  governance-source  备份后治理变更（下架/转私/停用），记录变更单；
  governance-replay  恢复后先观察快照（RPO），再重放变更并验证未复活。
"""
import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import stat
import sys
import urllib.error
import urllib.parse
import ssl
import urllib.request
from http.cookiejar import CookieJar

# 隔离演练：TLS 反代使用自签证书，仅本进程关闭校验；不用于任何非隔离目标。
ssl._create_default_https_context = ssl._create_unverified_context

REDIRECT = "http://127.0.0.1:53682/d3-callback"
SCOPES = "yaji:read yaji:social yaji:feedback yaji:publish"
SENSITIVE_KEYS = {"authorization", "cookie", "setcookie", "access_token", "refresh_token",
                  "token", "x-yaji-transfer-token", "headers", "url"}


def die(msg):
    print("BLOCKED " + msg, file=sys.stderr)
    sys.exit(2)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class HTTP:
    def __init__(self, base, jar=None):
        self.base = base.rstrip("/")
        self.jar = jar or CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def request(self, method, path, body=None, headers=None, json_body=False, form=False, timeout=40):
        url = path if path.startswith("http") else self.base + path
        h = {"Accept": "application/json"}
        data = None
        if body is not None:
            if isinstance(body, bytes):
                data = body
            elif form:
                data = urllib.parse.urlencode(body).encode()
                h["Content-Type"] = "application/x-www-form-urlencoded"
            elif json_body:
                data = json.dumps(body).encode()
                h["Content-Type"] = "application/json"
            else:
                data = body if isinstance(body, bytes) else json.dumps(body).encode()
                h.setdefault("Content-Type", "application/json")
        if headers:
            h.update(headers)
        req = urllib.request.Request(url, data=data, headers=h, method=method)
        try:
            resp = self.opener.open(req, timeout=timeout)
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as err:
            return err.code, dict(err.headers), err.read()

    def json(self, method, path, body=None, headers=None, form=False):
        st, h, raw = self.request(method, path, body, headers, json_body=True, form=form)
        try:
            data = json.loads(raw.decode("utf-8")) if raw else {}
        except Exception:
            data = {"_raw": raw[:200].decode("utf-8", "replace")}
        return st, data, raw

    def cookie_header(self):
        return "; ".join("%s=%s" % (c.name, c.value) for c in self.jar if c.value)

    def csrf(self):
        for c in self.jar:
            if c.name == "yaji_csrf":
                return c.value
        return ""


def find_key(obj, key):
    """在嵌套 JSON 中递归查找第一个 key 的值。"""
    if isinstance(obj, dict):
        if key in obj:
            return obj[key]
        for v in obj.values():
            got = find_key(v, key)
            if got is not None:
                return got
    elif isinstance(obj, list):
        for v in obj:
            got = find_key(v, key)
            if got is not None:
                return got
    return None


def load_env(path):
    env = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            k, v = line.split("=", 1)
            env[k.strip()] = v.strip()
    return env


class Drill:
    def __init__(self, args):
        self.args = args
        self.meta = json.load(open(args.meta, encoding="utf-8"))
        side = args.side
        ports = self.meta["sourcePorts" if side == "source" else "restorePorts"]
        self.base = "http://127.0.0.1:%d" % ports["web"]
        self.preview_base = "http://127.0.0.1:%d" % ports["preview"]
        self.debug_base = "http://127.0.0.1:%d" % ports["debug"]
        tls_port = self.meta.get("sourceTlsPort" if side == "source" else "restoreTlsPort")
        self.tls_base = ("https://127.0.0.1:%d" % tls_port) if tls_port else ""
        self.env = load_env(args.env)
        self.password = self.env.get("YAJI_DEV_PASSWORD", "")
        self.state_path = args.state
        self.state = {}
        if os.path.exists(self.state_path):
            self.state = json.load(open(self.state_path, encoding="utf-8"))
        self.checks = []
        os.makedirs(os.path.dirname(os.path.abspath(self.state_path)), exist_ok=True)

    # -- state -------------------------------------------------------------
    def save_state(self):
        tmp = self.state_path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as fh:
            json.dump(self.state, fh, ensure_ascii=False, indent=2)
        os.chmod(tmp, stat.S_IRUSR | stat.S_IWUSR)
        os.replace(tmp, self.state_path)

    def check(self, cid, desc, ok, detail=""):
        rec = {"id": cid, "desc": desc, "result": "PASS" if ok else "FAIL", "detail": detail}
        self.checks.append(rec)
        print("%s  %s  %s%s" % (rec["result"], cid, desc, ("（%s）" % detail) if detail else ""))
        return ok

    # -- auth --------------------------------------------------------------
    def login(self, username, password=None):
        web = HTTP(self.base)
        st, data, _ = web.json("POST", "/api/auth/login",
                               {"username": username, "password": password or self.password})
        if st != 200:
            return None, st
        return web, st

    def oauth_consent(self, web, exchange=True, resource=True):
        """正常 OAuth 同意（PKCE；resource=True 时绑定 <origin>/mcp，False 为实例 API 缺省）。"""
        client = self.state.get("oauth_client")
        if not client:
            st, data, _ = web.json("POST", "/oauth/register", {
                "client_name": "d3-drill",
                "redirect_uris": [REDIRECT],
                "grant_types": ["authorization_code", "refresh_token"],
                "response_types": ["code"],
                "token_endpoint_auth_method": "none",
                "scope": SCOPES,
            })
            if st not in (200, 201):
                return {"error": "register_http_%s" % st}
            client = {"client_id": data["client_id"], "redirect_uri": REDIRECT}
            self.state["oauth_client"] = client
        verifier = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
        qd = {
            "response_type": "code", "client_id": client["client_id"],
            "redirect_uri": client["redirect_uri"], "state": secrets.token_urlsafe(16),
            "code_challenge": challenge, "code_challenge_method": "S256",
            "scope": SCOPES,
        }
        if resource:
            qd["resource"] = self.base + "/mcp"
        q = urllib.parse.urlencode(qd)
        st, h, raw = web.request("GET", "/oauth/authorize?" + q)
        if st != 200:
            return {"error": "authorize_http_%s" % st}
        m = re.search(rb'name="state_token" value="([^"]*)"', raw)
        if not m:
            return {"error": "authorize_no_state_token"}
        st, h, _ = web.request("POST", "/oauth/authorize", urllib.parse.urlencode({
            "state_token": m.group(1).decode(), "decision": "approve",
        }).encode(), {"Content-Type": "application/x-www-form-urlencoded"})
        if st != 302:
            return {"error": "approve_http_%s" % st}
        loc = h.get("Location", "")
        code = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query).get("code", [""])[0]
        if not code:
            return {"error": "approve_no_code"}
        if not exchange:
            return {"code": code, "verifier": verifier, "client_id": client["client_id"],
                    "redirect_uri": client["redirect_uri"]}
        tokform = {
            "grant_type": "authorization_code", "code": code,
            "redirect_uri": client["redirect_uri"], "client_id": client["client_id"],
            "code_verifier": verifier,
        }
        if resource:
            tokform["resource"] = self.base + "/mcp"
        st, data, _ = HTTP(self.base).json("POST", "/oauth/token", tokform, form=True)
        if st != 200:
            return {"error": "token_http_%s" % st}
        return {"access_token": data["access_token"],
                "refresh_token": data.get("refresh_token", ""),
                "client_id": client["client_id"], "redirect_uri": client["redirect_uri"],
                "scope": data.get("scope", "")}

    # -- MCP ---------------------------------------------------------------
    def mcp(self, token, method, params=None, req_id=1):
        h = {"Authorization": "Bearer " + token, "Content-Type": "application/json",
             "Accept": "application/json, text/event-stream"}
        payload = {"jsonrpc": "2.0", "id": req_id, "method": method}
        if params is not None:
            payload["params"] = params
        st, hdr, raw = HTTP(self.base).request("POST", "/mcp", json.dumps(payload).encode(), h)
        try:
            data = json.loads(raw.decode("utf-8"))
        except Exception:
            data = {"_unparsed": True, "status": st}
        return st, data

    def tool(self, token, name, arguments):
        st, data = self.mcp(token, "tools/call", {"name": name, "arguments": arguments}, 77)
        res = (data or {}).get("result") or {}
        sc = res.get("structuredContent") or {}
        text = ""
        content = res.get("content") or []
        if content and isinstance(content, list) and isinstance(content[0], dict):
            text = content[0].get("text", "")
        return st, data, bool(res.get("isError")), sc, text

    def raw_put(self, url, data, headers):
        h = dict(headers or {})
        h.setdefault("Content-Type", "application/octet-stream")
        st, _, raw = HTTP(url).request("PUT", url, data, h)
        try:
            body = json.loads(raw.decode("utf-8")) if raw else {}
        except Exception:
            body = {}
        return st, body

    def raw_get(self, url, cookie=None):
        h = {}
        if cookie:
            h["Cookie"] = cookie
        st, _, raw = HTTP(self.base).request("GET", url, None, h)
        return st, len(raw)

    def anon(self, method, path, body=None):
        return HTTP(self.base).json(method, path, body)


# ---------------------------------------------------------------------------
# 公共检查辅助
# ---------------------------------------------------------------------------
def store_owner_cookie(d, web):
    cookie = web.cookie_header()
    path = os.path.join(os.path.dirname(os.path.abspath(d.state_path)), "owner-cookie.txt")
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(cookie + "\n")
    os.chmod(path, stat.S_IRUSR | stat.S_IWUSR)
    d.state["owner_cookie"] = cookie
    return path


def write_evidence(d, sub, name):
    outdir = os.path.join(d.args.evidence, sub)
    os.makedirs(outdir, exist_ok=True)
    payload = {"mode": name, "checkedAt": __import__("datetime").datetime.utcnow().isoformat() + "Z",
               "checks": d.checks,
               "pass": sum(1 for c in d.checks if c["result"] == "PASS"),
               "fail": sum(1 for c in d.checks if c["result"] == "FAIL")}
    path = os.path.join(outdir, name + ".json")
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(payload, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    with open(os.path.join(d.args.evidence, "commands.log"), "a", encoding="utf-8") as fh:
        fh.write("[%s] d3-http-probe %s side=%s pass=%d fail=%d evidence=%s\n" % (
            __import__("datetime").datetime.utcnow().isoformat() + "Z", name, d.args.side,
            payload["pass"], payload["fail"], os.path.relpath(path, d.args.repo)))
    print("evidence=%s PASS=%d FAIL=%d" % (path, payload["pass"], payload["fail"]))
    return payload["fail"]


# ---------------------------------------------------------------------------
# 模式实现
# ---------------------------------------------------------------------------
def mode_off(d):
    web, st = d.login("linjian")
    d.check("OFF.0", "旧 Web 登录可用", web is not None and st == 200, "HTTP %s" % st)
    if not web:
        return 1
    store_owner_cookie(d, web)
    # 私有作品 owner 200 / 匿名 404（备份前基线）
    private_id = d.args.private_work
    st_owner, _, _ = web.request("GET", "/api/works/" + private_id)
    st_anon, _, _ = HTTP(d.base).request("GET", "/api/works/" + private_id)
    d.check("OFF.1", "旧 Web 会话可读私有作品（owner）", st_owner == 200, "HTTP %s" % st_owner)
    d.check("OFF.2", "匿名访问私有作品被拒", st_anon == 404, "HTTP %s" % st_anon)

    oauth = d.oauth_consent(web)
    if "access_token" not in oauth:
        d.check("OFF.3", "正常 OAuth 同意取得 MCP resource token", False, oauth.get("error", "unknown"))
        return 1
    token = oauth["access_token"]
    d.state.update({"linjian_cookie": web.cookie_header(), "linjian_csrf": web.csrf(),
                    "bearer": token, "refresh": oauth["refresh_token"],
                    "oauth_client_id": oauth["client_id"], "oauth_redirect": oauth["redirect_uri"]})
    d.check("OFF.3", "正常 OAuth 同意取得 MCP resource token", True)

    st, data = d.mcp(token, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                           "clientInfo": {"name": "d3-drill", "version": "0"}}, 1)
    d.check("OFF.4", "MCP initialize（resource Bearer）", st == 200 and "result" in data, "HTTP %s" % st)
    st, data = d.mcp(token, "tools/list", None, 2)
    tools = ((data.get("result") or {}).get("tools") or [])
    names = [t.get("name") for t in tools]
    d.check("OFF.5", "开关关闭时 tools/list 隐藏 yaji_issue_upload_grant",
            "yaji_issue_upload_grant" not in names, "tools=%d" % len(names))
    d.check("OFF.6", "开关关闭时 yaji_create_upload 仍列出（旧模式）",
            "yaji_create_upload" in names)

    payload = b"d3-off-probe\n"
    sha = "sha256:" + hashlib.sha256(payload).hexdigest()
    st, _, is_err, sc, text = d.tool(token, "yaji_create_upload",
                                     {"filename": "d3-off.txt", "size": len(payload), "sha256": sha,
                                      "transferMode": "put_grant"})
    d.check("OFF.7", "关闭时 put_grant 创建被拒绝", is_err and sc.get("code") == "put_grant_disabled",
            "code=%s" % sc.get("code", "?"))
    st, _, is_err, sc, text = d.tool(token, "yaji_issue_upload_grant",
                                     {"uploadId": "up_d3_none", "sha256": sha[7:]})
    d.check("OFF.8", "关闭时 PUT 授权签发被拒绝", is_err,
            "code=%s" % sc.get("code", "?"))

    # 新字节 ingress：无/伪造 transfer token 都必须被拒（不读满 body、不写业务）
    st_no, _ = d.raw_put(d.base + "/api/transfers/ingress/up_d3_none", b"x", {})
    d.check("OFF.9", "关闭时 ingress 无凭据被拒", 400 <= st_no < 500, "HTTP %s" % st_no)
    st_bad, _ = d.raw_put(d.base + "/api/transfers/ingress/up_d3_none", b"x",
                          {"X-Yaji-Transfer-Token": "d3-invalid-token"})
    d.check("OFF.10", "关闭时 ingress 伪造 PUT 授权被拒", 400 <= st_bad < 500, "HTTP %s" % st_bad)
    st_oauth, _ = d.raw_put(d.base + "/api/transfers/ingress/up_d3_none", b"x",
                            {"Authorization": "Bearer " + token})
    d.check("OFF.11", "ingress 不接受 OAuth Bearer 代替 PUT 授权", 400 <= st_oauth < 500,
            "HTTP %s" % st_oauth)

    # 旧 Agent 模式：MCP 控制面创建会话（旧模式）仍可用
    st, _, is_err, sc, text = d.tool(token, "yaji_create_upload",
                                     {"filename": "d3-old.txt", "size": len(payload), "sha256": sha})
    old_upload = find_key(sc, "uploadId") or ""
    old_url = find_key(sc, "url") or ""
    d.check("OFF.12", "旧 Agent 模式 MCP 创建上传会话可用",
            (not is_err) and bool(old_upload) and bool(old_url), "uploadId=present")

    # 旧 Agent 字节面：实例 API Bearer（不带 MCP resource）经 HTTP create -> PUT -> complete
    inst = d.oauth_consent(web, resource=False)
    inst_token = inst.get("access_token", "")
    d.check("OFF.12b", "旧式实例 API OAuth 同意取得 Bearer", bool(inst_token),
            "error=%s" % inst.get("error", ""))
    legacy_upload = ""
    if inst_token:
        st, data, _ = HTTP(d.base).json("POST", "/api/transfers/uploads",
                                        {"filename": "d3-old-legacy.txt", "size": len(payload),
                                         "sha256": sha}, {"Authorization": "Bearer " + inst_token})
        legacy_upload = data.get("uploadId") or ""
        legacy_url = data.get("url") or ""
        if legacy_url and not legacy_url.startswith("http"):
            legacy_url = d.base + legacy_url
        d.check("OFF.13", "旧 Agent 实例 Bearer 创建上传会话", st in (200, 201) and bool(legacy_upload),
                "HTTP %s" % st)
        if legacy_upload and legacy_url:
            st_put, _ = d.raw_put(legacy_url, payload, {"Authorization": "Bearer " + inst_token})
            d.check("OFF.14", "旧 Agent 实例 Bearer PUT 字节可用", st_put == 200, "HTTP %s" % st_put)
            st_c, data, _ = HTTP(d.base).json("POST", "/api/transfers/uploads/%s/complete" % legacy_upload,
                                              {"sha256": sha, "size": len(payload)},
                                              {"Authorization": "Bearer " + inst_token})
            d.check("OFF.14b", "旧 Agent 实例 Bearer complete 可用", st_c == 200,
                    "HTTP %s" % st_c)

    # 旧 Web 模式创建未完成上传（用于恢复后撤销）
    st, data, _ = web.json("POST", "/api/transfers/uploads",
                           {"filename": "d3-web-pending.bin", "size": 64,
                            "sha256": "sha256:" + "1" * 64},
                           {"X-CSRF-Token": web.csrf()})
    web_upload = data.get("uploadId") or ""
    d.check("OFF.15", "旧 Web 模式创建上传会话可用", st in (200, 201) and bool(web_upload),
            "HTTP %s" % st)

    # 下载/预览票据（备份前有效；恢复后撤销）
    version_work, version_id = d.args.public_work, d.args.public_version
    st, data, _ = web.json("POST", "/api/works/%s/versions/%s/download-ticket" % (version_work, version_id),
                           {}, {"X-CSRF-Token": web.csrf()})
    dl_url = data.get("url", "")
    d.check("OFF.16", "下载票据可创建", st == 200 and bool(dl_url), "HTTP %s" % st)
    st, data, _ = web.json("POST", "/api/works/%s/versions/%s/preview-ticket" % (version_work, version_id),
                           {}, {"X-CSRF-Token": web.csrf()})
    pv_url = data.get("url", "")
    d.check("OFF.17", "预览票据可创建", st == 200 and bool(pv_url), "HTTP %s" % st)
    if dl_url:
        st_dl, _ = d.raw_get(dl_url, cookie=web.cookie_header())
        d.check("OFF.18", "备份前下载票据可兑换（同会话 Cookie）", st_dl == 200, "HTTP %s" % st_dl)
    if pv_url:
        st_pv, _ = d.raw_get(pv_url)
        d.check("OFF.19", "备份前预览票据可兑换", st_pv == 200, "HTTP %s" % st_pv)

    # 未消费授权码（恢复后应 invalid_grant）
    code_rec = d.oauth_consent(web, exchange=False)
    d.check("OFF.20", "未消费授权码可生成", bool(code_rec.get("code")),
            "error=%s" % code_rec.get("error", ""))
    d.state.update({
        "instance_bearer": inst_token,
        "legacy_completed_upload": legacy_upload,
        "legacy_pending_upload": web_upload,
        "download_url": dl_url,
        "preview_url": pv_url,
        "unconsumed_code": code_rec,
        "fixtures": {"publicWork": d.args.public_work, "publicVersion": d.args.public_version,
                     "privateWork": d.args.private_work},
    })
    d.save_state()
    return write_evidence(d, "feature-switch", "off")


def mode_on(d):
    token = d.state.get("bearer", "")
    if not token:
        d.check("ON.0", "缺少关闭阶段 OAuth Bearer", False)
        return write_evidence(d, "feature-switch", "on")
    st, data = d.mcp(token, "tools/list", None, 2)
    names = [t.get("name") for t in ((data.get("result") or {}).get("tools") or [])]
    d.check("ON.1", "开关开启后 tools/list 暴露 yaji_issue_upload_grant",
            "yaji_issue_upload_grant" in names, "tools=%d" % len(names))
    payload = b"d3-putgrant-probe\n"
    sha = "sha256:" + hashlib.sha256(payload).hexdigest()
    st, _, is_err, sc, text = d.tool(token, "yaji_create_upload",
                                     {"filename": "d3-putgrant.bin", "size": len(payload), "sha256": sha,
                                      "transferMode": "put_grant"})
    upload_id = find_key(sc, "uploadId") or ""
    mode = find_key(sc, "transferMode") or ""
    d.check("ON.2", "开关开启后 put_grant 会话创建成功",
            (not is_err) and bool(upload_id) and mode == "put_grant",
            "transferMode=%s" % mode)
    st, _, is_err, sc, text = d.tool(token, "yaji_issue_upload_grant",
                                     {"uploadId": upload_id, "sha256": sha[7:]})
    url = find_key(sc, "url") or ""
    headers = find_key(sc, "headers") or {}
    grant_token = headers.get("X-Yaji-Transfer-Token", "") if isinstance(headers, dict) else ""
    d.check("ON.3", "PUT 授权签发成功（敏感返回不落证据）", (not is_err) and bool(url) and bool(grant_token),
            "code=%s" % sc.get("code", "ok"))
    if grant_token:
        st_plain, _ = d.raw_put(url, payload, headers)
        d.check("ON.4a", "经明文 frontend 的 ingress 被拒（insecure_transport，符合契约）",
                st_plain == 403, "HTTP %s" % st_plain)
        tls_url = url.replace(d.base, d.tls_base, 1) if d.tls_base else url.replace(d.base, d.debug_base, 1)
        st_put, _ = d.raw_put(tls_url, payload, headers)
        d.check("ON.4b", "真实 TLS 反代下 PUT 授权最小正控：字节写入被接受",
                st_put == 200, "HTTP %s" % st_put)
    st, _, is_err, sc, text = d.tool(token, "yaji_get_upload_status", {"uploadId": upload_id})
    d.check("ON.5", "上传状态可读（写入后 pending/已收片）", not is_err,
            "code=%s" % sc.get("code", "ok"))
    tls_url = url.replace(d.base, d.tls_base, 1) if d.tls_base else url.replace(d.base, d.debug_base, 1)
    d.state.update({"put_grant_upload": upload_id, "source_base": d.base,
                    "put_grant": {
        "url": url, "tls_url": tls_url, "headers": headers,
        "sha256": sha, "size": len(payload)}})
    d.save_state()
    return write_evidence(d, "feature-switch", "on")


def mode_off_again(d):
    token = d.state.get("bearer", "")
    upload_id = d.state.get("put_grant_upload", "")
    grant = d.state.get("put_grant") or {}
    payload = {"filename": "d3-putgrant.bin", "size": grant.get("size", 1),
               "sha256": grant.get("sha256", "sha256:" + "0" * 64)}
    st, _, is_err, sc, text = d.tool(token, "yaji_issue_upload_grant",
                                     {"uploadId": upload_id, "sha256": payload["sha256"][7:]})
    d.check("OFF2.1", "关闭后既有 put_grant 会话签发被拒绝", is_err,
            "code=%s" % sc.get("code", "?"))
    st, _, is_err, sc, text = d.tool(token, "yaji_complete_upload",
                                     {"uploadId": upload_id, "size": payload["size"],
                                      "sha256": payload["sha256"]})
    d.check("OFF2.2", "关闭后 put_grant complete 被拒绝", is_err,
            "code=%s" % sc.get("code", "?"))
    st, _, is_err, sc, text = d.tool(token, "yaji_create_version",
                                     {"workId": d.args.takedown_work, "semver": "v9.9.9",
                                      "uploadId": upload_id})
    d.check("OFF2.3", "关闭后 put_grant 消费/建版被拒绝",
            is_err and sc.get("code") == "put_grant_disabled",
            "code=%s" % sc.get("code", "?"))
    if grant.get("tls_url") and grant.get("headers"):
        st_put, _ = d.raw_put(grant["tls_url"], b"late-bytes", grant["headers"])
        d.check("OFF2.4", "关闭后既有 PUT 授权字节写入被拒绝", 400 <= st_put < 500,
                "HTTP %s" % st_put)
    st, _, is_err, sc, text = d.tool(token, "yaji_get_upload_status", {"uploadId": upload_id})
    d.check("OFF2.5", "关闭只停写：put_grant 状态仍可读（回执/状态保留）", not is_err,
            "code=%s" % sc.get("code", "ok"))
    payload2 = b"d3-legacy-after-off\n"
    sha2 = "sha256:" + hashlib.sha256(payload2).hexdigest()
    st, _, is_err, sc, text = d.tool(token, "yaji_create_upload",
                                     {"filename": "d3-legacy-after-off.txt", "size": len(payload2),
                                      "sha256": sha2})
    d.check("OFF2.6", "关闭期间旧 Agent 上传模式仍可用",
            (not is_err) and bool(find_key(sc, "uploadId")), "code=%s" % sc.get("code", "ok"))
    d.save_state()
    return write_evidence(d, "feature-switch", "off-again")


def mode_negative(d):
    token = d.state.get("bearer", "")
    cookie = d.state.get("owner_cookie", "")
    st, _, _ = HTTP(d.base).request("GET", "/api/me", headers={"Authorization": "Bearer " + token})
    d.check("NEG.1", "撤销后旧 OAuth Bearer 访问 /api/me 被拒", st == 401, "HTTP %s" % st)
    st, _, _ = HTTP(d.base).request("GET", "/api/me", headers={"Cookie": cookie})
    d.check("NEG.2", "撤销后旧 Web 会话 Cookie 被拒", st == 401, "HTTP %s" % st)
    st, data = d.mcp(token, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                           "clientInfo": {"name": "d3", "version": "0"}}, 1)
    d.check("NEG.3", "撤销后旧 Bearer 调用 /mcp 被拒", st == 401, "HTTP %s" % st)
    st, data, _ = HTTP(d.base).json("POST", "/oauth/token", {
        "grant_type": "refresh_token", "refresh_token": d.state.get("refresh", ""),
        "client_id": d.state.get("oauth_client_id", ""), "resource": d.base + "/mcp",
    }, form=True)
    d.check("NEG.4", "撤销后旧 refresh token 兑换被拒", st == 400 and data.get("error") == "invalid_grant",
            "HTTP %s error=%s" % (st, data.get("error", "?")))
    code_rec = d.state.get("unconsumed_code") or {}
    st, data, _ = HTTP(d.base).json("POST", "/oauth/token", {
        "grant_type": "authorization_code", "code": code_rec.get("code", ""),
        "redirect_uri": code_rec.get("redirect_uri", REDIRECT),
        "client_id": code_rec.get("client_id", ""), "code_verifier": code_rec.get("verifier", ""),
        "resource": d.base + "/mcp",
    }, form=True)
    d.check("NEG.5", "撤销后未消费授权码兑换被拒", st == 400 and data.get("error") == "invalid_grant",
            "HTTP %s error=%s" % (st, data.get("error", "?")))
    def rw(u, target):
        if not u or not target:
            return u
        p = urllib.parse.urlsplit(u)
        return target.rstrip("/") + p.path + (("?" + p.query) if p.query else "")

    dl = rw(d.state.get("download_url", ""), d.base)
    if dl:
        st_dl, _ = d.raw_get(dl, cookie=cookie)
        d.check("NEG.6", "撤销后旧下载票据+旧 Cookie 失效", st_dl in (401, 403, 404, 410), "HTTP %s" % st_dl)
    inst_token = d.state.get("instance_bearer", "")
    if inst_token:
        st_inst, _, _ = HTTP(d.base).request("GET", "/api/me",
                                            headers={"Authorization": "Bearer " + inst_token})
        d.check("NEG.6b", "撤销后旧实例 API Bearer 被拒", st_inst == 401, "HTTP %s" % st_inst)
    pv = rw(d.state.get("preview_url", ""), d.preview_base)
    if pv:
        st_pv, _ = d.raw_get(pv)
        d.check("NEG.7", "撤销后旧预览票据失效", st_pv in (401, 403, 404, 410), "HTTP %s" % st_pv)
    grant = d.state.get("put_grant") or {}
    grant_url = rw(grant.get("url", ""), d.tls_base or d.debug_base)
    if grant_url:
        st_put, _ = d.raw_put(grant_url, b"revoked-probe", grant.get("headers") or {})
        d.check("NEG.8", "撤销后旧 PUT 授权/未完成上传字节写入被拒", 400 <= st_put < 500,
                "HTTP %s" % st_put)
    private_id = d.args.private_work
    st, _, _ = HTTP(d.base).request("GET", "/api/works/" + private_id, headers={"Cookie": cookie})
    d.check("NEG.9", "撤销后旧 Cookie 不能读取私有作品", st in (401, 404), "HTTP %s" % st)
    return write_evidence(d, "revocation", "negative")


def mode_positive(d):
    web, st = d.login("linjian")
    d.check("POS.1", "恢复实例新 Web 登录成功", web is not None and st == 200, "HTTP %s" % st)
    if not web:
        return write_evidence(d, "revocation", "positive")
    store_owner_cookie(d, web)
    st_me, data, _ = web.json("GET", "/api/me")
    d.check("POS.2", "新 Web 会话 /api/me 成功", st_me == 200 and bool(data.get("user") or data.get("id")),
            "HTTP %s" % st_me)
    st_priv, _, _ = web.request("GET", "/api/works/" + d.args.private_work)
    d.check("POS.3", "新 Web 会话可读私有作品", st_priv == 200, "HTTP %s" % st_priv)
    oauth = d.oauth_consent(web)
    token = oauth.get("access_token", "")
    d.check("POS.4", "重新同意获得新 OAuth MCP resource token", bool(token),
            "error=%s" % oauth.get("error", ""))
    if token:
        st, data = d.mcp(token, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                               "clientInfo": {"name": "d3", "version": "0"}}, 1)
        d.check("POS.5", "新 Bearer MCP initialize 成功", st == 200 and "result" in data, "HTTP %s" % st)
        st, _, is_err, sc, text = d.tool(token, "yaji_whoami", {})
        d.check("POS.6", "新 Bearer MCP whoami 成功", not is_err,
                "code=%s" % sc.get("code", "ok"))
        st, _, is_err, sc, text = d.tool(token, "yaji_create_upload",
                                         {"filename": "d3-positive.txt", "size": 3,
                                          "sha256": "sha256:" + "2" * 64})
        d.check("POS.7", "新凭据可创建新的上传会话", (not is_err) and bool(find_key(sc, "uploadId")),
                "code=%s" % sc.get("code", "ok"))
    admin, ast = d.login("admin")
    d.check("POS.8", "恢复实例管理员重新登录成功", admin is not None and ast == 200, "HTTP %s" % ast)
    d.save_state()
    return write_evidence(d, "revocation", "positive")


def _governance_apply(d, stage):
    """在给定实例执行下架/转私/停用，并返回变更记录。"""
    changes = {}
    # 1) 转私：owner 账号 linjian
    owner, st = d.login(d.args.privatize_user)
    d.check("%s.1" % stage, "owner 登录（转私操作前）", owner is not None and st == 200, "HTTP %s" % st)
    if owner:
        sv, data, _ = owner.json("PATCH", "/api/works/" + d.args.privatize_work,
                                 {"visibility": "private"}, {"X-CSRF-Token": owner.csrf()})
        changes["privatize"] = {"workId": d.args.privatize_work, "http": sv,
                                "operationId": (data.get("operationId") or "")}
        d.check("%s.2" % stage, "备份后转私操作成功", sv == 200 and data.get("visibility") == "private",
                "HTTP %s" % sv)
    # 2) 下架：cityindex
    admin, ast = d.login("admin")
    d.check("%s.3" % stage, "管理员登录（下架/停用操作）", admin is not None and ast == 200, "HTTP %s" % ast)
    if admin:
        st_td, data, _ = admin.json("POST", "/api/admin/works/%s/takedown" % d.args.takedown_work, {
            "category": "other", "internalReason": "D3 升级恢复演练：备份后受控下架重放 2026-12-03",
            "publicNotice": "D3 演练下架",
        }, {"X-CSRF-Token": admin.csrf()})
        changes["takedown"] = {"workId": d.args.takedown_work, "http": st_td,
                               "actionId": data.get("actionId", "")}
        d.check("%s.4" % stage, "备份后下架操作成功", st_td == 200 and bool(data.get("actionId")),
                "HTTP %s" % st_td)
        st_dis, data, _ = admin.json("POST", "/api/admin/members/%s/disable" % d.args.disable_user,
                                     {"reason": "D3 升级恢复演练：备份后受控停用重放"},
                                     {"X-CSRF-Token": admin.csrf()})
        changes["disable"] = {"userId": d.args.disable_user, "http": st_dis}
        d.check("%s.5" % stage, "备份后停用账号成功", st_dis == 200, "HTTP %s" % st_dis)
    d.state.setdefault("governance", {})[stage] = changes
    d.save_state()
    return changes


def _governance_verify(d, stage):
    st_td, _, _ = HTTP(d.base).request("GET", "/api/works/" + d.args.takedown_work)
    d.check("%s.6" % stage, "下架作品匿名访问被拒（410/404）", st_td in (404, 410), "HTTP %s" % st_td)
    st_pv, _, _ = HTTP(d.base).request("GET", "/api/works/" + d.args.privatize_work)
    d.check("%s.7" % stage, "转私作品匿名访问 404", st_pv == 404, "HTTP %s" % st_pv)
    st, _ = d.login("mingjing")
    d.check("%s.8" % stage, "停用账号重新登录被拒", st is None or st != 200, "HTTP %s" % (st or 0))
    admin, ast = d.login("admin")
    d.check("%s.9" % stage, "管理员仍可正常登录（未误停用）", admin is not None and ast == 200,
            "HTTP %s" % ast)


def mode_governance_source(d):
    _governance_apply(d, "GOV-SRC")
    _governance_verify(d, "GOV-SRC")
    return write_evidence(d, "governance", "source-changes")


def mode_governance_replay(d):
    # 恢复后、重放前：备份快照必然早于备份后的治理变更 → 观察 RPO 缺口，不得误记为“已安全”。
    st_td, _, _ = HTTP(d.base).request("GET", "/api/works/" + d.args.takedown_work)
    st_pv, _, _ = HTTP(d.base).request("GET", "/api/works/" + d.args.privatize_work)
    ming, st = d.login("mingjing")
    d.check("GOV-RPL.0a", "恢复快照早于备份后变更：下架作品暂时公开（RPO 缺口如实记录）",
            st_td == 200, "HTTP %s" % st_td)
    d.check("GOV-RPL.0b", "恢复快照早于备份后变更：转私作品暂时公开（RPO 缺口如实记录）",
            st_pv == 200, "HTTP %s" % st_pv)
    d.check("GOV-RPL.0c", "恢复快照早于备份后变更：停用账号暂时可登录（RPO 缺口如实记录）",
            ming is not None and st == 200, "HTTP %s" % (st or 0))
    # 按独立保留的变更记录重放（同一账号密码/同一作品 ID 在恢复实例有效）
    _governance_apply(d, "GOV-RPL")
    _governance_verify(d, "GOV-RPL")
    d.state["governanceReplay"] = {"note": "快照早于备份后治理变更；已按变更记录重放，未复活。",
                                   "takedownWork": d.args.takedown_work,
                                   "privatizeWork": d.args.privatize_work,
                                   "disabledUser": d.args.disable_user}
    d.save_state()
    return write_evidence(d, "governance", "replay")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("mode", choices=["off", "on", "off-again", "negative", "positive",
                                     "governance-source", "governance-replay"])
    ap.add_argument("--meta", required=True)
    ap.add_argument("--env", required=True)
    ap.add_argument("--side", choices=["source", "restore"], default="source")
    ap.add_argument("--state", default="/tmp/d3-drill/state/probe-state.json")
    ap.add_argument("--evidence", required=True)
    ap.add_argument("--repo", required=True)
    ap.add_argument("--private-work", default="wk_seedprivatenotes")
    ap.add_argument("--public-work", default="wk_seedridge")
    ap.add_argument("--public-version", default="ver_seedridgev120")
    ap.add_argument("--takedown-work", default="wk_seedcityindex")
    ap.add_argument("--privatize-work", default="wk_seedpalettelab")
    ap.add_argument("--disable-user", default="usr_seedmingjing")
    ap.add_argument("--privatize-user", default="linjian")
    args = ap.parse_args()
    d = Drill(args)
    fn = {"off": mode_off, "on": mode_on, "off-again": mode_off_again,
          "negative": mode_negative, "positive": mode_positive,
          "governance-source": mode_governance_source,
          "governance-replay": mode_governance_replay}[args.mode]
    fails = fn(d)
    sys.exit(1 if fails else 0)


if __name__ == "__main__":
    main()
