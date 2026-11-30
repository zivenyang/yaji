"""雅集验收用的最小 HTTP/MCP 客户端（标准库，无第三方依赖）。

只发送合成测试账号的请求；不读取或打印客户端令牌、Cookie、目录密码。
"""
from __future__ import annotations

import base64
import hashlib
import html
import http.cookiejar
import json
import os
import re
import ssl
import sys
import urllib.error
import urllib.parse
import urllib.request


class ApiError(Exception):
    def __init__(self, status: int, code: str, message: str, body=None):
        super().__init__(f"{status} {code}: {message}")
        self.status = status
        self.code = code
        self.message = message
        self.body = body


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    """同一“浏览器”的 Cookie/CSRF 会话。"""

    def __init__(self, base_url: str, ca_file: str | None = None, timeout: int = 30):
        self.base = base_url.rstrip("/")
        self.timeout = timeout
        self.jar = http.cookiejar.CookieJar()
        handlers: list[urllib.request.BaseHandler] = [
            urllib.request.HTTPCookieProcessor(self.jar),
            _NoRedirect(),
        ]
        self.ctx = ssl.create_default_context()
        if ca_file:
            self.ctx.load_verify_locations(ca_file)
        handlers.append(urllib.request.HTTPSHandler(context=self.ctx))
        self.opener = urllib.request.build_opener(*handlers)

    # ---- 基础请求 ---------------------------------------------------------
    def request(self, method: str, path: str, *, json_body=None, form=None, headers=None,
                follow_redirects: bool = True, raw: bool = False):
        url = path if path.startswith("http") else self.base + path
        data = None
        hdrs = {"User-Agent": "yaji-acceptance/1"}
        if json_body is not None:
            data = json.dumps(json_body).encode()
            hdrs["Content-Type"] = "application/json"
        elif form is not None:
            data = urllib.parse.urlencode(form).encode()
            hdrs["Content-Type"] = "application/x-www-form-urlencoded"
        csrf = self.csrf_token()
        if csrf and method.upper() not in ("GET", "HEAD", "OPTIONS"):
            hdrs["X-CSRF-Token"] = csrf
        if headers:
            hdrs.update(headers)
        req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
        if not follow_redirects:
            # 302 由 _NoRedirect 抛 HTTPError；读取其 headers。
            try:
                resp = self.opener.open(req, timeout=self.timeout)
            except urllib.error.HTTPError as err:
                return err.code, dict(err.headers), err.read().decode(errors="replace")
            with resp:
                return resp.status, dict(resp.headers), resp.read().decode(errors="replace")
        try:
            with self.opener.open(req, timeout=self.timeout) as resp:
                body = resp.read().decode(errors="replace")
                return resp.status, dict(resp.headers), body
        except urllib.error.HTTPError as err:
            body = err.read().decode(errors="replace")
            return err.code, dict(err.headers), body
        except urllib.error.URLError as err:
            raise ApiError(0, "network_error", str(err.reason)) from err

    def json(self, method: str, path: str, *, json_body=None, form=None, expect=None, headers=None):
        status, hdrs, body = self.request(method, path, json_body=json_body, form=form,
                                          headers=headers, follow_redirects=True)
        payload = None
        if body:
            try:
                payload = json.loads(body)
            except json.JSONDecodeError:
                payload = body
        if status >= 400:
            code = "http_error"
            message = body[:300]
            if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
                code = str(payload["error"].get("code", code))
                message = str(payload["error"].get("message", message))
            raise ApiError(status, code, message, payload)
        if expect is not None and status != expect:
            raise ApiError(status, "unexpected_status", f"期望 {expect}，实际 {status}", payload)
        return payload

    def get(self, path, **kw):
        return self.json("GET", path, **kw)

    def post(self, path, **kw):
        return self.json("POST", path, **kw)

    def put(self, path, **kw):
        return self.json("PUT", path, **kw)

    def delete(self, path, **kw):
        return self.json("DELETE", path, **kw)

    def csrf_token(self) -> str | None:
        for cookie in self.jar:
            if cookie.name == "yaji_csrf":
                return cookie.value
        return None

    def has_session(self) -> bool:
        return any(cookie.name == "yaji_session" for cookie in self.jar)

    # ---- 身份 -------------------------------------------------------------
    def session(self):
        return self.get("/api/auth/session")

    def instance(self):
        return self.session().get("instance", {})

    def login_local(self, username: str, password: str):
        return self.post("/api/auth/login", json_body={"username": username, "password": password})

    def login_ldap(self, username: str, password: str):
        return self.post("/api/auth/ldap", json_body={"username": username, "password": password})

    def register_local(self, username: str, display_name: str, password: str):
        return self.post("/api/auth/register", json_body={"username": username, "displayName": display_name, "password": password})

    def logout(self):
        return self.post("/api/auth/logout")

    def me(self):
        return self.get("/api/me")

    def my_works(self):
        return self.get("/api/me/works")

    def identities(self):
        return self.get("/api/me/identities")

    def bind_ldap(self, username: str, password: str):
        return self.post("/api/me/identities/ldap/bind", json_body={"username": username, "password": password})

    def create_work(self, title: str, **extra):
        body = {"title": title, "kind": "skill", "summary": "验收测试作品", **extra}
        return self.post("/api/works", json_body=body)

    def admin_members(self):
        return self.get("/api/admin/members")

    def disable_member(self, user_id: str, reason: str):
        return self.post(f"/api/admin/members/{urllib.parse.quote(user_id)}/disable", json_body={"reason": reason})

    def enable_member(self, user_id: str, reason: str):
        return self.post(f"/api/admin/members/{urllib.parse.quote(user_id)}/enable", json_body={"reason": reason})

    def admin_audit(self, q: str = ""):
        return self.get("/api/audit" + (f"?q={urllib.parse.quote(q)}" if q else ""))

    # ---- OAuth / MCP ------------------------------------------------------
    def oauth_register(self, name: str, redirect_uri: str, scope: str = "yaji:read yaji:publish yaji:feedback yaji:social"):
        payload = self.post("/oauth/register", json_body={
            "client_name": name,
            "redirect_uris": [redirect_uri],
            "grant_types": ["authorization_code", "refresh_token"],
            "response_types": ["code"],
            "token_endpoint_auth_method": "none",
            "scope": scope,
        })
        return payload["client_id"]

    def oauth_authorize_get(self, client_id: str, redirect_uri: str, verifier: str, state: str):
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
        q = urllib.parse.urlencode({
            "response_type": "code", "client_id": client_id, "redirect_uri": redirect_uri,
            "state": state, "code_challenge": challenge, "code_challenge_method": "S256",
            "scope": "yaji:read yaji:social yaji:feedback yaji:publish",
        })
        status, _, body = self.request("GET", "/oauth/authorize?" + q, follow_redirects=False)
        if status != 200:
            raise ApiError(status, "authorize_page", body[:300])
        match = re.search(r'name="state_token" value="([^"]+)"', body)
        if not match:
            raise ApiError(status, "authorize_page", "授权页缺少 state_token")
        return html.unescape(match.group(1)), body

    def oauth_authorize_post(self, state_token: str, *, username: str | None = None,
                             password: str | None = None, use_ldap: bool = False,
                             decision: str = "approve"):
        form = {"state_token": state_token, "decision": decision}
        if username is not None:
            form["username"] = username
            form["password"] = password or ""
            if use_ldap:
                form["use_ldap"] = "1"
        status, headers, body = self.request("POST", "/oauth/authorize", form=form, follow_redirects=False)
        location = headers.get("Location", "")
        if status not in (302, 303):
            return status, None, body
        parsed = urllib.parse.urlparse(location)
        qs = urllib.parse.parse_qs(parsed.query)
        return status, {k: v[0] for k, v in qs.items()}, location

    def oauth_token(self, client_id: str, code: str, redirect_uri: str, verifier: str):
        return self.post("/oauth/token", form={
            "grant_type": "authorization_code", "client_id": client_id, "code": code,
            "redirect_uri": redirect_uri, "code_verifier": verifier,
        })

    def oauth_refresh(self, client_id: str, refresh_token: str):
        return self.post("/oauth/token", form={
            "grant_type": "refresh_token", "client_id": client_id, "refresh_token": refresh_token,
        })

    def oauth_revoke(self, client_id: str, token: str):
        return self.post("/oauth/revoke", form={"client_id": client_id, "token": token})

    def mcp(self, token: str, method: str, params=None, request_id: int = 1):
        payload = {"jsonrpc": "2.0", "id": request_id, "method": method, "params": params or {}}
        return self.post("/mcp", json_body=payload, headers={"Authorization": f"Bearer {token}"})

    def mcp_tool(self, token: str, name: str, arguments: dict | None = None, request_id: int = 2):
        payload = self.mcp(token, "tools/call", {"name": name, "arguments": arguments or {}}, request_id=request_id)
        if isinstance(payload, dict) and payload.get("error"):
            raise ApiError(200, "mcp_error", json.dumps(payload["error"], ensure_ascii=False)[:300], payload)
        result = payload.get("result", {})
        structured = result.get("structuredContent")
        if structured is not None:
            return structured
        try:
            return json.loads(result["content"][0]["text"])
        except (KeyError, IndexError, json.JSONDecodeError):
            return result


class Reporter:
    def __init__(self, title: str):
        self.title = title
        self.passed = 0
        self.failed = 0
        self.notes: list[str] = []

    def ok(self, name: str, detail: str = ""):
        self.passed += 1
        print(f"PASS  {name}" + (f"：{detail}" if detail else ""))

    def fail(self, name: str, detail: str):
        self.failed += 1
        print(f"FAIL  {name}：{detail}", file=sys.stderr)

    def note(self, text: str):
        self.notes.append(text)
        print(f"NOTE  {text}")

    def check(self, name: str, fn):
        try:
            value = fn()
            self.ok(name)
            return value
        except Exception as exc:  # noqa: BLE001 - 验收脚本需要汇总失败
            self.fail(name, str(exc))
            return None

    def finish(self) -> int:
        print(f"\n{self.title}：PASS {self.passed} / FAIL {self.failed}")
        if self.notes:
            print("待现场/未覆盖：")
            for note in self.notes:
                print(f"  - {note}")
        return 0 if self.failed == 0 else 1


def env(name: str, default: str = "") -> str:
    return os.environ.get(name, default)


def _multipart(fields: dict[str, str], filename: str, file_bytes: bytes, content_type: str = "application/zip"):
    boundary = "----yajiaccept" + os.urandom(8).hex()
    out = bytearray()
    for name, value in fields.items():
        out += f"--{boundary}\r\nContent-Disposition: form-data; name=\"{name}\"\r\n\r\n{value}\r\n".encode()
    out += f"--{boundary}\r\nContent-Disposition: form-data; name=\"artifact\"; filename=\"{filename}\"\r\n".encode()
    out += f"Content-Type: {content_type}\r\n\r\n".encode()
    out += file_bytes
    out += f"\r\n--{boundary}--\r\n".encode()
    return bytes(out), f"multipart/form-data; boundary={boundary}"


class ClientExtras:
    """扩展方法；由 `install_extras` 注入 Client，避免基础客户端过长。"""

    def get_bytes(self, path: str, headers: dict | None = None):
        url = path if path.startswith("http") else self.base + path
        req = urllib.request.Request(url, headers={"User-Agent": "yaji-acceptance/1", **(headers or {})})
        try:
            with self.opener.open(req, timeout=self.timeout) as resp:
                return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as err:
            return err.code, dict(err.headers), err.read()

    def put_bytes(self, path: str, data: bytes, headers: dict | None = None):
        url = path if path.startswith("http") else self.base + path
        req = urllib.request.Request(url, data=data, method="PUT",
                                     headers={"User-Agent": "yaji-acceptance/1", **(headers or {})})
        try:
            with self.opener.open(req, timeout=self.timeout) as resp:
                return resp.status, resp.read().decode(errors="replace")
        except urllib.error.HTTPError as err:
            return err.code, err.read().decode(errors="replace")

    def create_upload(self, token: str | None, filename: str, size: int, sha256: str):
        headers = {"Authorization": f"Bearer {token}"} if token else {}
        return self.post("/api/transfers/uploads",
                         json_body={"filename": filename, "size": size, "sha256": sha256},
                         headers=headers)

    def upload_version(self, work_id: str, zip_bytes: bytes, semver: str, notes: str = "",
                       preview_entry: str | None = None):
        fields = {"semver": semver, "notes": notes}
        if preview_entry:
            fields["previewEntry"] = preview_entry
        body, ctype = _multipart(fields, "artifact.zip", zip_bytes)
        status, headers, text = self.request("POST", f"/api/works/{urllib.parse.quote(work_id)}/versions",
                                             headers={"Content-Type": ctype}, follow_redirects=True)
        # request() 不支持任意 body；这里用底层直接发送。
        return status, text

    def post_multipart(self, path: str, fields: dict[str, str], filename: str, file_bytes: bytes):
        body, ctype = _multipart(fields, filename, file_bytes)
        req = urllib.request.Request(self.base + path, data=body, method="POST",
                                     headers={"Content-Type": ctype, "User-Agent": "yaji-acceptance/1",
                                              "X-CSRF-Token": self.csrf_token() or ""})
        try:
            with self.opener.open(req, timeout=self.timeout) as resp:
                return resp.status, resp.read().decode(errors="replace")
        except urllib.error.HTTPError as err:
            return err.code, err.read().decode(errors="replace")

    def get_approval(self, approval_id: str, token: str | None = None):
        headers = {"Authorization": f"Bearer {token}"} if token else {}
        return self.get(f"/api/approvals/{urllib.parse.quote(approval_id)}", headers=headers)

    def list_pending_approvals(self, token: str | None = None):
        headers = {"Authorization": f"Bearer {token}"} if token else {}
        return self.get("/api/approvals?status=pending", headers=headers)

    def approve(self, approval_id: str, reason: str):
        return self.post(f"/api/approvals/{urllib.parse.quote(approval_id)}/approve", json_body={"reason": reason})

    def set_visibility(self, work_id: str, visibility: str):
        return self.json("PATCH", f"/api/works/{urllib.parse.quote(work_id)}", json_body={"visibility": visibility})

    def version_detail(self, work_id: str, version_id: str):
        return self.get(f"/api/works/{urllib.parse.quote(work_id)}?version={urllib.parse.quote(version_id)}")

    def download_ticket(self, work_id: str, version_id: str, token: str | None = None):
        headers = {"Authorization": f"Bearer {token}"} if token else {}
        return self.post(f"/api/works/{urllib.parse.quote(work_id)}/versions/{urllib.parse.quote(version_id)}/download-ticket",
                         headers=headers)

    def preview_ticket(self, work_id: str, version_id: str):
        return self.post(f"/api/works/{urllib.parse.quote(work_id)}/versions/{urllib.parse.quote(version_id)}/preview-ticket")

    def withdraw(self, work_id: str, version_id: str, reason: str) -> None:
        self.post(f"/api/works/{urllib.parse.quote(work_id)}/versions/{urllib.parse.quote(version_id)}/withdraw",
                  json_body={"reason": reason})

    def publish(self, work_id: str, version_id: str):
        return self.post(f"/api/works/{urllib.parse.quote(work_id)}/versions/{urllib.parse.quote(version_id)}/publish")

    def git_import(self, work_id: str, url: str, ref: str, subdir: str, semver: str,
                   notes: str = "", preview_entry: str | None = None):
        body = {"url": url, "ref": ref, "subdir": subdir, "semver": semver, "notes": notes}
        if preview_entry:
            body["previewEntry"] = preview_entry
        return self.post(f"/api/works/{urllib.parse.quote(work_id)}/git-import", json_body=body)

    def mcp_json(self, token: str, method: str, params=None, request_id: int = 1):
        status, _headers, body = self.request(
            "POST", "/mcp",
            json_body={"jsonrpc": "2.0", "id": request_id, "method": method, "params": params or {}},
            headers={"Authorization": f"Bearer {token}"})
        try:
            payload = json.loads(body)
        except json.JSONDecodeError:
            payload = {"raw": body}
        if status >= 400:
            raise ApiError(status, "mcp_http_error", body[:300], payload)
        return payload

    def mcp_tool_raw(self, token: str, name: str, arguments: dict | None = None, request_id: int = 2):
        payload = self.mcp_json(token, "tools/call", {"name": name, "arguments": arguments or {}}, request_id)
        return payload

    def mcp_structured(self, token: str, name: str, arguments: dict | None = None, request_id: int = 2):
        payload = self.mcp_tool_raw(token, name, arguments, request_id)
        if payload.get("error"):
            raise ApiError(200, "mcp_error", json.dumps(payload["error"], ensure_ascii=False)[:300], payload)
        result = payload.get("result", {})
        if result.get("isError"):
            raise ApiError(200, "mcp_tool_error", json.dumps(result, ensure_ascii=False)[:300], payload)
        structured = result.get("structuredContent")
        return structured if structured is not None else result


def install_extras():
    for name in dir(ClientExtras):
        if name.startswith("_"):
            continue
        setattr(Client, name, getattr(ClientExtras, name))


install_extras()
