#!/usr/bin/env python3
"""AR-2 跨存储中断证据的进程级 RPC 夹具（仅标准库）。

只通过隔离实例的公开 HTTP 接口操作：OAuth 正常同意（PKCE）→ MCP 控制面
→ 新字节入口 PUT。所有 access/refresh token、PUT 授权 token 只写入
$RUNTIME/state.json（chmod 600），stdout/证据只输出脱敏摘要。
"""

import argparse
import base64
import hashlib
import http.cookiejar
import io
import json
import os
import re
import secrets
import socket
import ssl
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

REDIRECT = "http://127.0.0.1:53682/callback"
SCOPES = "yaji:read yaji:publish"
STATE_NAME = "state.json"
# package-state 模式：--ca 指定自签 CA 时显式校验 TLS（不关闭证书验证）。
SSL_CTX = None


# ---------------------------------------------------------------------------
# HTTP / OAuth
# ---------------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: D401
        return None


class Client:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        handlers = [urllib.request.HTTPCookieProcessor(self.jar), NoRedirect()]
        if SSL_CTX is not None:
            handlers.append(urllib.request.HTTPSHandler(context=SSL_CTX))
        self.opener = urllib.request.build_opener(*handlers)

    def request(self, method, url, body=None, headers=None, timeout=120):
        req = urllib.request.Request(url, data=body, method=method)
        for key, value in (headers or {}).items():
            req.add_header(key, value)
        try:
            resp = self.opener.open(req, timeout=timeout)
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as exc:
            return exc.code, dict(exc.headers or {}), exc.read()
        except Exception as exc:  # noqa: BLE001
            raise RuntimeError("http_request_failed: %s" % type(exc).__name__) from exc


def b64url(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def load_state(runtime):
    path = os.path.join(runtime, STATE_NAME)
    if not os.path.exists(path):
        return {"base": None, "creds": {}, "works": {}, "uploads": {}}
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def save_state(runtime, state):
    path = os.path.join(runtime, STATE_NAME)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(state, fh, ensure_ascii=False, indent=2)
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)


def login(base, username, password):
    client = Client()
    status, _headers, body = client.request(
        "POST",
        base + "/api/auth/login",
        json.dumps({"username": username, "password": password}).encode(),
        {"Content-Type": "application/json"},
    )
    if status != 200:
        raise SystemExit("dev 账号登录失败：HTTP %s" % status)
    return client


def oauth_consent(client, base, resource):
    """正常 OAuth 同意：DCR + PKCE + 授权页批准 + token 交换。"""
    status, _headers, body = client.request(
        "POST",
        base + "/oauth/register",
        json.dumps(
            {
                "client_name": "ar2-interruption-probe",
                "redirect_uris": [REDIRECT],
                "grant_types": ["authorization_code", "refresh_token"],
                "response_types": ["code"],
                "token_endpoint_auth_method": "none",
                "scope": SCOPES,
            }
        ).encode(),
        {"Content-Type": "application/json"},
    )
    if status not in (200, 201):
        raise SystemExit("OAuth 客户端注册失败：HTTP %s" % status)
    client_id = json.loads(body)["client_id"]
    verifier = b64url(secrets.token_bytes(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    query = {
        "response_type": "code",
        "client_id": client_id,
        "redirect_uri": REDIRECT,
        "state": secrets.token_urlsafe(16),
        "code_challenge": challenge,
        "code_challenge_method": "S256",
        "scope": SCOPES,
    }
    if resource:
        query["resource"] = base + "/mcp"
    status, _headers, page = client.request(
        "GET", base + "/oauth/authorize?" + urllib.parse.urlencode(query)
    )
    if status != 200:
        raise SystemExit("OAuth 授权页失败：HTTP %s" % status)
    match = re.search(rb'name="state_token" value="([^"]*)"', page)
    if not match:
        raise SystemExit("OAuth 授权页缺少 state_token")
    status, headers, _body = client.request(
        "POST",
        base + "/oauth/authorize",
        urllib.parse.urlencode(
            {"state_token": match.group(1).decode(), "decision": "approve"}
        ).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    location = headers.get("Location", "") if isinstance(headers, dict) else ""
    code = urllib.parse.parse_qs(urllib.parse.urlparse(location).query).get("code", [""])[0]
    if not code:
        raise SystemExit("OAuth 批准未返回授权码（HTTP %s）" % status)
    form = {
        "grant_type": "authorization_code",
        "code": code,
        "redirect_uri": REDIRECT,
        "client_id": client_id,
        "code_verifier": verifier,
    }
    if resource:
        form["resource"] = base + "/mcp"
    status, _headers, body = client.request(
        "POST",
        base + "/oauth/token",
        urllib.parse.urlencode(form).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    if status != 200:
        raise SystemExit("OAuth token 交换失败：HTTP %s" % status)
    token = json.loads(body)
    return {
        "access_token": token.get("access_token", ""),
        "refresh_token": token.get("refresh_token", ""),
        "client_id": client_id,
        "redirect_uri": REDIRECT,
        "resource": (base + "/mcp") if resource else base,
        "scope": token.get("scope", ""),
    }


# ---------------------------------------------------------------------------
# 脱敏摘要
# ---------------------------------------------------------------------------
def find_value(obj, prefix):
    """递归查找指定前缀的第一个字符串（works/versions/uploads ID）。"""
    if isinstance(obj, dict):
        for value in obj.values():
            found = find_value(value, prefix)
            if found:
                return found
    elif isinstance(obj, list):
        for value in obj:
            found = find_value(value, prefix)
            if found:
                return found
    elif isinstance(obj, str) and obj.startswith(prefix) and len(obj) <= 64:
        return obj
    return ""


def summarize_mcp(status, data):
    """把 MCP 响应压成无秘密、可写入证据的摘要。"""
    if isinstance(data, dict) and "result" not in data and isinstance(data.get("error"), dict):
        env = data["error"]
        code = env.get("code", "")
        inner = env.get("data") if isinstance(env.get("data"), dict) else {}
        return (
            {
                "transportStatus": status,
                "isError": True,
                "code": str(inner.get("code") or code or ""),
                "objectStatus": "",
                "idempotentReplayed": False,
                "operationId": inner.get("operationId", "") or "",
                "httpLevel": True,
            },
            {},
            str(inner.get("code") or code or ""),
        )
    result = (data or {}).get("result") or {}
    is_error = bool(result.get("isError"))
    structured = result.get("structuredContent") or {}
    error_code = ""
    details = {}
    obj = {}
    if is_error:
        error_code = structured.get("code", "") or ""
        details = structured.get("details") if isinstance(structured.get("details"), dict) else {}
    else:
        obj = structured.get("object") if isinstance(structured.get("object"), dict) else structured
        if not isinstance(obj, dict):
            obj = {}
    summary = {
        "transportStatus": status,
        "isError": is_error,
        "code": error_code,
        "objectStatus": obj.get("status", ""),
        "idempotentReplayed": bool(structured.get("idempotentReplayed")),
        "operationId": structured.get("operationId", "") or obj.get("operationId", ""),
    }
    if details:
        for key in ("missingParts", "receivedParts", "expectedSha256", "expectedSize", "partNo"):
            if key in details:
                summary[key] = details[key]
        summary["detailsKeys"] = sorted(details.keys())
    return summary, (obj if not is_error else {}), error_code


def json_out(obj):
    print(json.dumps(obj, ensure_ascii=False, sort_keys=True))
    return 0


# ---------------------------------------------------------------------------
# 业务操作
# ---------------------------------------------------------------------------
def mcp_call(base, cred, tool, args, idem_key=""):
    payload = {"jsonrpc": "2.0", "id": 1, "method": "tools/call"}
    params = {"name": tool, "arguments": args}
    if idem_key:
        params["_meta"] = {"idempotency_key": idem_key}
    payload["params"] = params
    client = Client()
    status, _headers, body = client.request(
        "POST",
        base + "/mcp",
        json.dumps(payload).encode(),
        {
            "Authorization": "Bearer " + cred["access_token"],
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        },
    )
    try:
        data = json.loads(body)
    except Exception:  # noqa: BLE001
        data = {"_unparsedStatus": status}
    return summarize_mcp(status, data)


def load_cred(state, name):
    cred = (state.get("creds") or {}).get(name)
    if not cred or not cred.get("access_token"):
        raise SystemExit("凭据不存在：%s" % name)
    return cred


def make_html(name, tag):
    title = "AR2 %s %s" % (tag, name)
    return (
        '<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head>'
        "<body><h1>%s</h1></body></html>" % (title, title)
    ).encode()


def make_multipart(name, tag, part_size, total_extra=123):
    head = (
        '<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head><body>'
        % ("AR2 %s %s" % (tag, name))
    ).encode()
    tail = b"</body></html>"
    total = part_size + total_extra
    filler = b"x" * (total - len(head) - len(tail))
    return head + filler + tail


def make_zip_package(name, tag, target_size):
    """合法 ZIP 包（index.html + assets，每文件 <10MiB，总约 target_size）。"""
    files = {"index.html": "<!doctype html><html><body><h1>AR2 %s %s</h1></body></html>" % (tag, name)}
    per = min(5 << 20, max(1 << 20, (target_size - 4096) // 3))
    total = sum(len(v.encode()) for v in files.values())
    i = 0
    while total < target_size - (1 << 20):
        i += 1
        body = ("asset-%02d " % i) + ("y" * max(0, per - 32))
        files["assets/file-%02d.txt" % i] = body
        total += len(body.encode())
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_STORED) as z:
        for fname, content in files.items():
            z.writestr(fname, content)
    return buf.getvalue()


def sha_prefixed(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def data_path(runtime, name):
    return os.path.join(runtime, "data", name + ".bin")


def cmd_bootstrap(args, state):
    base = args.base
    state["base"] = base
    client = login(base, args.user, args.dev_password)
    for name, resource in (("mcp", True), ("api", False)):
        if name not in state["creds"]:
            state["creds"][name] = oauth_consent(client, base, resource)
    out = {
        "ok": True,
        "workIds": {key: value.get("id") for key, value in (state.get("works") or {}).items()},
        "credResources": {
            name: ("mcp" if cred.get("resource", "").endswith("/mcp") else "api")
            for name, cred in state["creds"].items()
        },
        "mcpScope": state["creds"]["mcp"].get("scope", ""),
        "apiScope": state["creds"]["api"].get("scope", ""),
    }
    if args.work_title:
        key = args.work_key or "main"
        if key not in state["works"]:
            summary, obj, _code = mcp_call(
                base,
                state["creds"]["mcp"],
                "yaji_create_work",
                {"title": args.work_title},
                "ar2-work-%s-%s" % (args.run_id, key),
            )
            work_id = find_value(obj, "wk_") or obj.get("id", "")
            if summary["isError"] or not work_id:
                raise SystemExit("创建作品失败：%s" % json.dumps(summary))
            state["works"][key] = {"id": work_id, "title": args.work_title}
        out["workIds"] = {key: value.get("id") for key, value in state["works"].items()}
    save_state(args.runtime, state)
    return json_out(out)


def cmd_create_work(args, state):
    if args.key in (state.get("works") or {}):
        return json_out({"ok": True, "workId": state["works"][args.key]["id"], "reused": True})
    summary, obj, _code = mcp_call(
        args.base,
        load_cred(state, getattr(args, "cred", "mcp")),
        "yaji_create_work",
        {"title": args.title},
        "ar2-work-%s-%s" % (args.run_id, args.key),
    )
    work_id = find_value(obj, "wk_") or obj.get("id", "")
    if summary["isError"] or not work_id:
        raise SystemExit("创建作品失败：%s" % json.dumps(summary))
    state.setdefault("works", {})[args.key] = {"id": work_id, "title": args.title}
    save_state(args.runtime, state)
    return json_out({"ok": True, "workId": work_id, "reused": False})


def cmd_new_cred(args, state):
    client = login(args.base, args.user, args.dev_password)
    cred = oauth_consent(client, args.base, args.resource == "mcp")
    state["creds"][args.name] = cred
    save_state(args.runtime, state)
    return json_out(
        {
            "ok": True,
            "name": args.name,
            "resource": args.resource,
            "scope": cred.get("scope", ""),
        }
    )


def cmd_create_upload(args, state):
    upload = (state.get("uploads") or {}).get(args.name) or {"name": args.name}
    work = (state.get("works") or {}).get(args.work_key or "main")
    if not work:
        raise SystemExit("缺少作品")
    cred = load_cred(state, args.cred)
    os.makedirs(os.path.join(args.runtime, "data"), exist_ok=True)
    if args.mode == "multipart":
        part_size = args.part_size or (5 << 20)
        data = make_multipart(args.name, args.tag, part_size)
        layout = {"partSize": part_size, "partCount": 2}
    else:
        data = make_html(args.name, args.tag)
        layout = {"partSize": None, "partCount": 1}
    path = data_path(args.runtime, args.name)
    with open(path, "wb") as fh:
        fh.write(data)
    sha = sha_prefixed(data)
    call_args = {
        "filename": "index.html",
        "size": len(data),
        "sha256": sha,
        "mode": args.mode,
    }
    if args.mode == "multipart":
        call_args["partSize"] = layout["partSize"]
    if args.transfer_mode == "put_grant":
        call_args["transferMode"] = "put_grant"
    summary, obj, _code = mcp_call(
        args.base, cred, "yaji_create_upload", call_args, args.idem_key or ("ar2-create-%s" % args.name)
    )
    upload.update(
        {
            "name": args.name,
            "workKey": args.work_key or "main",
            "workId": work["id"],
            "cred": args.cred,
            "mode": args.mode,
            "transferMode": args.transfer_mode,
            "filename": "index.html",
            "size": len(data),
            "sha256": sha,
            "dataFile": path,
            "layout": layout,
            "create": summary,
            "id": obj.get("uploadId", "") or find_value(obj, "up_"),
        }
    )
    if not upload["id"]:
        raise SystemExit("创建上传会话失败：%s" % json.dumps(summary))
    if args.transfer_mode == "legacy":
        upload["legacyUrl"] = obj.get("url", "")
        upload["legacyPartsUrl"] = obj.get("partsUrlTemplate", "") or obj.get("parts_url_template", "")
        upload["legacyTransportAuth"] = obj.get("transportAuth", "")
    state.setdefault("uploads", {})[args.name] = upload
    save_state(args.runtime, state)
    return json_out(
        {
            "ok": True,
            "uploadId": upload["id"],
            "mode": upload["mode"],
            "transferMode": upload["transferMode"],
            "size": upload["size"],
            "sha256": upload["sha256"],
            "partSize": layout["partSize"],
            "partCount": layout["partCount"],
            "create": summary,
        }
    )


def http_put(url, data, headers, timeout=120):
    client = Client()
    return client.request("PUT", url, data, headers, timeout)


def upload_cred(state, upload):
    return load_cred(state, upload.get("cred") or "mcp")


def ingress_put(upload, part_no, args, state):
    """签发一次性 PUT 授权并写入字节（整包 part_no=0）。"""
    data = open(upload["dataFile"], "rb").read()
    if upload["mode"] == "multipart":
        part_size = int(upload["layout"]["partSize"])
        chunk = data[(part_no - 1) * part_size: part_no * part_size]
        part_sha = sha_prefixed(chunk)
    else:
        chunk = data
        part_sha = upload["sha256"]
    issue_args = {"uploadId": upload["id"], "sha256": part_sha}
    if upload["mode"] == "multipart":
        issue_args["partNo"] = part_no
    summary, obj, _code = mcp_call(
        args.base, upload_cred(state, upload), "yaji_issue_upload_grant", issue_args, ""
    )
    if summary["isError"]:
        raise SystemExit("签发 PUT 授权失败：%s" % json.dumps(summary))
    headers = {key: value for key, value in (obj.get("headers") or {}).items()}
    if not headers.get("X-Yaji-Transfer-Token"):
        raise SystemExit("PUT 授权响应缺少 X-Yaji-Transfer-Token")
    if upload["mode"] == "multipart":
        headers["X-Part-Sha256"] = part_sha.split(":", 1)[1]
    headers.setdefault("Content-Type", "application/octet-stream")
    status, _hdrs, body = http_put(obj.get("url", ""), chunk, headers)
    try:
        parsed = json.loads(body)
    except Exception:  # noqa: BLE001
        parsed = {}
    return {
        "ok": status == 200,
        "httpStatus": status,
        "partNo": part_no,
        "size": len(chunk),
        "sha256": part_sha,
        "reused": bool(parsed.get("reused")),
        "status": parsed.get("status", ""),
        "code": (parsed.get("error") or {}).get("code", "") if isinstance(parsed.get("error"), dict) else parsed.get("code", ""),
    }


def cmd_put(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    if upload["transferMode"] == "legacy":
        data = open(upload["dataFile"], "rb").read()
        cred = load_cred(state, args.cred)
        url = upload.get("legacyUrl", "")
        if not url:
            raise SystemExit("旧模式缺少上传 URL")
        if upload["mode"] == "multipart":
            if not args.part:
                raise SystemExit("旧分片模式需要 --part")
            part_size = int(upload["layout"]["partSize"])
            chunk = data[(args.part - 1) * part_size: args.part * part_size]
            parts_url = upload.get("legacyPartsUrl", "")
            url = parts_url.replace("{partNo}", str(args.part))
            headers = {
                "Authorization": "Bearer " + cred["access_token"],
                "Content-Type": "application/octet-stream",
                "X-Part-Sha256": hashlib.sha256(chunk).hexdigest(),
            }
        else:
            chunk = data
            headers = {
                "Authorization": "Bearer " + cred["access_token"],
                "Content-Type": "application/octet-stream",
            }
        status, _hdrs, body = http_put(url, chunk, headers)
        try:
            parsed = json.loads(body)
        except Exception:  # noqa: BLE001
            parsed = {}
        return json_out(
            {
                "ok": status in (200, 201),
                "httpStatus": status,
                "size": len(chunk),
                "sha256": upload["sha256"],
                "status": parsed.get("status", ""),
                "mode": parsed.get("mode", ""),
            }
        )
    parts = args.parts or ([args.part] if args.part else [0])
    results = []
    for part_no in parts:
        results.append(ingress_put(upload, part_no, args, state))
    upload["lastPut"] = results
    state["uploads"][args.name] = upload
    save_state(args.runtime, state)
    return json_out({"ok": all(item["ok"] for item in results), "parts": results})


def cmd_status(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    if args.cred_override:
        cred = load_cred(state, args.cred_override)
    else:
        cred = upload_cred(state, upload)
    summary, obj, code = mcp_call(args.base, cred, "yaji_get_upload_status", {"uploadId": upload["id"]}, "")
    out = {
        "ok": not summary["isError"],
        "httpStatus": summary["transportStatus"],
        "isError": summary["isError"],
        "code": code or summary["code"],
        "status": obj.get("status", ""),
        "mode": obj.get("mode", ""),
        "transferMode": obj.get("transferMode", ""),
        "receivedParts": obj.get("receivedParts", []),
        "missingParts": obj.get("missingParts", []),
        "size": obj.get("size", 0),
        "sha256": obj.get("sha256", ""),
    }
    consumption = obj.get("consumption") if isinstance(obj.get("consumption"), dict) else {}
    if consumption:
        out["consumption"] = {
            "status": consumption.get("status", ""),
            "versionId": consumption.get("versionId", ""),
            "operationId": consumption.get("operationId", ""),
        }
    return json_out(out)


def cmd_complete(args, state):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    cred = load_cred(state, args.cred or upload.get("cred") or "mcp")
    summary, obj, code = mcp_call(
        args.base,
        cred,
        "yaji_complete_upload",
        {"uploadId": upload["id"], "sha256": upload["sha256"], "size": upload["size"]},
        args.idem_key,
    )
    out = {
        "ok": not summary["isError"],
        "isError": summary["isError"],
        "code": code or summary["code"],
        "transportStatus": summary["transportStatus"],
        "status": obj.get("status", ""),
        "uploadId": obj.get("uploadId", ""),
        "sha256": obj.get("sha256", ""),
        "size": obj.get("size", 0),
        "idempotentReplayed": summary["idempotentReplayed"],
        "operationId": summary["operationId"],
        "missingParts": summary.get("missingParts", []),
    }
    upload["lastComplete"] = out
    state["uploads"][args.name] = upload
    save_state(args.runtime, state)
    return json_out(out)


def cmd_create_version(args, state, abort=False):
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    cred = load_cred(state, args.cred or upload.get("cred") or "mcp")
    args_obj = {"workId": upload["workId"], "semver": args.semver, "uploadId": upload["id"]}
    if not abort:
        summary, obj, code = mcp_call(
            args.base, cred, "yaji_create_version", args_obj, args.idem_key
        )
        version = obj.get("version") if isinstance(obj.get("version"), dict) else {}
        version_id = version.get("id", "") or find_value(obj, "ver_")
        out = {
            "ok": not summary["isError"],
            "isError": summary["isError"],
            "code": code or summary["code"],
            "transportStatus": summary["transportStatus"],
            "versionId": version_id,
            "versionStatus": version.get("status", ""),
            "idempotentReplayed": summary["idempotentReplayed"],
            "operationId": summary["operationId"] or obj.get("operationId", ""),
        }
        if not summary["isError"]:
            upload.setdefault("versions", []).append(
                {"semver": args.semver, "versionId": version_id, "operationId": out["operationId"]}
            )
            state["uploads"][args.name] = upload
            save_state(args.runtime, state)
        return json_out(out)
    # 提交结果未知：完整发送请求后立即断开 TCP（不读取响应）。
    payload = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "yaji_create_version",
            "arguments": args_obj,
            "_meta": {"idempotency_key": args.idem_key},
        },
    }
    body = json.dumps(payload).encode()
    parsed = urllib.parse.urlparse(args.base)
    host, port = parsed.hostname, parsed.port or (443 if parsed.scheme == "https" else 80)
    request = (
        "POST /mcp HTTP/1.1\r\nHost: %s:%s\r\nAuthorization: Bearer %s\r\n"
        "Content-Type: application/json\r\nAccept: application/json, text/event-stream\r\n"
        "Content-Length: %d\r\nConnection: close\r\n\r\n"
        % (host, port, cred["access_token"], len(body))
    ).encode() + body
    sock = socket.create_connection((host, port), timeout=10)
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, b"\x01\x00\x00\x00\x00\x00\x00\x00")
    sock.sendall(request)
    time.sleep(0.35)
    sock.close()
    return json_out({"ok": True, "aborted": True, "requestSent": True, "responseRead": False})


def cmd_revoke(args, state):
    cred = load_cred(state, args.cred)
    client = Client()
    status, _headers, body = client.request(
        "POST",
        args.base + "/oauth/revoke",
        urllib.parse.urlencode(
            {"token": cred["access_token"], "client_id": cred["client_id"]}
        ).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"},
    )
    cred["revoked"] = True
    state["creds"][args.cred] = cred
    save_state(args.runtime, state)
    return json_out({"ok": status == 200, "httpStatus": status, "cred": args.cred})


def cmd_info(args, state):
    out = {"base": state.get("base"), "works": {}, "uploads": {}}
    for key, work in (state.get("works") or {}).items():
        out["works"][key] = {"id": work.get("id"), "title": work.get("title")}
    for key, upload in (state.get("uploads") or {}).items():
        out["uploads"][key] = {
            "uploadId": upload.get("id"),
            "workId": upload.get("workId"),
            "mode": upload.get("mode"),
            "transferMode": upload.get("transferMode"),
            "size": upload.get("size"),
            "sha256": upload.get("sha256"),
            "partSize": (upload.get("layout") or {}).get("partSize"),
            "versions": upload.get("versions", []),
        }
    return json_out(out)


def cmd_issue_only(args, state):
    """只签发 PUT 授权，不写字节（证据里只记录非秘密字段）。"""
    upload = (state.get("uploads") or {}).get(args.name)
    if not upload:
        raise SystemExit("上传会话不存在：%s" % args.name)
    issue_args = {"uploadId": upload["id"], "sha256": upload["sha256"]}
    if upload["mode"] == "multipart":
        issue_args["partNo"] = args.part or 1
    summary, obj, code = mcp_call(
        args.base, load_cred(state, "mcp"), "yaji_issue_upload_grant", issue_args, ""
    )
    headers = obj.get("headers") or {}
    return json_out(
        {
            "ok": not summary["isError"],
            "isError": summary["isError"],
            "code": code or summary["code"],
            "expiresAt": obj.get("expiresAt", ""),
            "hasUrl": bool(obj.get("url")),
            "hasTransferToken": bool(headers.get("X-Yaji-Transfer-Token")),
        }
    )


def cmd_capacity(args, state):
    """实际镜像容量 smoke：并发混合上传生命周期（单包 + 4 片，走真实 TLS 入口）。

    仅用当前 login/MCP cred；每个线程独立 Client；返回 p95/错误率/5xx 计数。
    """
    base = args.base
    cred = load_cred(state, "mcp")
    conc = int(args.concurrency or 8)
    part_size = int(args.part_size or (5 << 20))
    if conc < 1 or conc > 32:
        raise SystemExit("concurrency 必须在 1..32")
    # 每次容量 smoke 使用唯一标签，避免重复运行的幂等键/作品冲突（同 run-id 可复跑）。
    run_tag = hashlib.sha256((args.run_id + secrets.token_hex(8)).encode()).hexdigest()[:16]
    summary, obj, _code = mcp_call(
        base, cred, "yaji_create_work",
        {"title": "AR2 capacity smoke %s" % run_tag},
        "ar2-cap-work-%s" % run_tag,
    )
    work_id = find_value(obj, "wk_") or obj.get("id", "")
    if summary["isError"] or not work_id:
        raise SystemExit("容量 smoke 创建作品失败：%s" % json.dumps(summary))

    results = []
    lock = threading.Lock()
    barrier = threading.Barrier(conc)

    def one(idx):
        mode = "single" if idx % 2 == 0 else "multipart"
        http5xx = 0
        failures = []
        ok = True
        t0 = time.perf_counter()
        try:
            if mode == "single":
                data = make_html("cap%d" % idx, run_tag)
                chunks = [data]
                layout_part = None
            else:
                # 4 片合法 ZIP 包（index.html + assets；总长约 3*partSize → partCount=4）。
                data = make_zip_package("cap%d" % idx, run_tag, part_size * 3 + 123)
                chunks = [data[i:i + part_size] for i in range(0, len(data), part_size)]
                layout_part = part_size
            size = len(data)
            sha = sha_prefixed(data)
            create_args = {"filename": "index.html", "size": size, "sha256": sha,
                           "mode": mode, "transferMode": "put_grant"}
            if layout_part:
                create_args["partSize"] = layout_part
            sm, ob, _c = mcp_call(base, cred, "yaji_create_upload", create_args,
                                  "ar2-cap-%s-%d-create" % (run_tag, idx))
            http5xx += 1 if int(sm.get("transportStatus") or 0) >= 500 else 0
            up_id = ob.get("uploadId", "") or find_value(ob, "up_")
            if sm["isError"] or not up_id:
                failures.append("create:%s" % (sm.get("code") or "no-upload"))
                ok = False
            if ok:
                for pno, chunk in enumerate(chunks, start=1):
                    part_sha = sha_prefixed(chunk)
                    iargs = {"uploadId": up_id, "sha256": part_sha}
                    if mode == "multipart":
                        iargs["partNo"] = pno
                    sm2, ob2, _c = mcp_call(base, cred, "yaji_issue_upload_grant", iargs, "")
                    http5xx += 1 if int(sm2.get("transportStatus") or 0) >= 500 else 0
                    if sm2["isError"]:
                        failures.append("grant:%s" % sm2.get("code")); ok = False; break
                    headers = {k: v for k, v in (ob2.get("headers") or {}).items()}
                    if not headers.get("X-Yaji-Transfer-Token"):
                        failures.append("grant:no-token"); ok = False; break
                    if mode == "multipart":
                        headers["X-Part-Sha256"] = part_sha.split(":", 1)[1]
                    headers.setdefault("Content-Type", "application/octet-stream")
                    try:
                        st, _h, _b = http_put(ob2.get("url", ""), chunk, headers)
                    except RuntimeError:
                        st = 0
                    if st >= 500:
                        http5xx += 1
                    if st != 200:
                        failures.append("put:%s" % st); ok = False; break
            if ok:
                sm3, ob3, _c = mcp_call(base, cred, "yaji_complete_upload",
                                        {"uploadId": up_id, "sha256": sha, "size": size},
                                        "ar2-cap-%s-%d-complete" % (run_tag, idx))
                http5xx += 1 if int(sm3.get("transportStatus") or 0) >= 500 else 0
                if sm3["isError"]:
                    failures.append("complete:%s" % sm3.get("code")); ok = False
            if ok:
                sm4, ob4, _c = mcp_call(base, cred, "yaji_create_version",
                                        {"workId": work_id, "semver": "v0.9.%d" % idx,
                                         "uploadId": up_id},
                                        "ar2-cap-%s-%d-version" % (run_tag, idx))
                http5xx += 1 if int(sm4.get("transportStatus") or 0) >= 500 else 0
                if sm4["isError"]:
                    failures.append("version:%s" % sm4.get("code")); ok = False
        except Exception as exc:  # noqa: BLE001
            ok = False
            failures.append("exception:%s" % type(exc).__name__)
        elapsed_ms = round((time.perf_counter() - t0) * 1000, 2)
        with lock:
            results.append({"index": idx, "mode": mode, "ok": ok, "ms": elapsed_ms,
                            "http5xx": http5xx, "failures": failures[:3]})

    threads = []
    for i in range(conc):
        th = threading.Thread(target=one, args=(i,))
        threads.append(th)
    for th in threads:
        th.start()
    # 等待所有线程（barrier 内并发开始吞吐阶段）
    for th in threads:
        th.join()
    ms = sorted(r["ms"] for r in results)

    def pct(p):
        if not ms:
            return 0.0
        idx = min(len(ms) - 1, int(round((p / 100.0) * (len(ms) - 1))))
        return ms[idx]

    ok_rows = [r for r in results if r["ok"]]
    out = {
        "ok": len(ok_rows) == conc,
        "concurrency": conc,
        "workId": work_id,
        "partSize": part_size if any(r["mode"] == "multipart" for r in results) else 0,
        "lifecycles": len(results),
        "success": len(ok_rows),
        "successSingle": sum(1 for r in ok_rows if r["mode"] == "single"),
        "successMultipart": sum(1 for r in ok_rows if r["mode"] == "multipart"),
        "errors": len(results) - len(ok_rows),
        "http5xx": sum(r["http5xx"] for r in results),
        "p50ms": round(pct(50), 1),
        "p95ms": round(pct(95), 1),
        "maxMs": round(ms[-1], 1) if ms else 0.0,
        "failures": [r for r in results if not r["ok"]][:5],
    }
    return json_out(out)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", required=True)
    parser.add_argument("--runtime", required=True)
    parser.add_argument("--user", default="linjian")
    parser.add_argument("--dev-password", default=os.environ.get("YAJI_DEV_PASSWORD", ""))
    parser.add_argument("--ca", default="", help="package 模式自签 CA 文件（显式证书校验）")
    parser.add_argument("--run-id", default="ar2")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("bootstrap")
    p.add_argument("--work-title", default="")
    p.add_argument("--work-key", default="main")
    p.set_defaults(func=cmd_bootstrap)

    p = sub.add_parser("create-work")
    p.add_argument("--key", required=True)
    p.add_argument("--title", required=True)
    p.add_argument("--cred", default="mcp")
    p.set_defaults(func=cmd_create_work)

    p = sub.add_parser("new-cred")
    p.add_argument("--name", required=True)
    p.add_argument("--resource", choices=["mcp", "api"], default="mcp")
    p.set_defaults(func=cmd_new_cred)

    p = sub.add_parser("create-upload")
    p.add_argument("--name", required=True)
    p.add_argument("--mode", choices=["single", "multipart"], default="single")
    p.add_argument("--transfer-mode", choices=["put_grant", "legacy"], default="put_grant")
    p.add_argument("--work-key", default="main")
    p.add_argument("--cred", default="mcp")
    p.add_argument("--part-size", type=int, default=0)
    p.add_argument("--tag", default="probe")
    p.add_argument("--idem-key", default="")
    p.set_defaults(func=cmd_create_upload)

    p = sub.add_parser("put")
    p.add_argument("--name", required=True)
    p.add_argument("--part", type=int, default=0)
    p.add_argument("--parts", type=int, nargs="+", default=None)
    p.add_argument("--cred", default="api")
    p.set_defaults(func=cmd_put)

    p = sub.add_parser("status")
    p.add_argument("--name", required=True)
    p.add_argument("--cred-override", default="")
    p.set_defaults(func=cmd_status)

    p = sub.add_parser("complete")
    p.add_argument("--name", required=True)
    p.add_argument("--idem-key", default="")
    p.add_argument("--cred", default="")
    p.set_defaults(func=cmd_complete)

    p = sub.add_parser("create-version")
    p.add_argument("--name", required=True)
    p.add_argument("--semver", required=True)
    p.add_argument("--idem-key", required=True)
    p.add_argument("--cred", default="")
    p.set_defaults(func=cmd_create_version)

    p = sub.add_parser("create-version-abort")
    p.add_argument("--name", required=True)
    p.add_argument("--semver", required=True)
    p.add_argument("--idem-key", required=True)
    p.add_argument("--cred", default="")
    p.set_defaults(func=lambda a, s: cmd_create_version(a, s, abort=True))

    p = sub.add_parser("revoke")
    p.add_argument("--cred", default="mcp")
    p.set_defaults(func=cmd_revoke)

    p = sub.add_parser("issue-only")
    p.add_argument("--name", required=True)
    p.add_argument("--part", type=int, default=0)
    p.set_defaults(func=cmd_issue_only)

    p = sub.add_parser("info")
    p.set_defaults(func=cmd_info)

    p = sub.add_parser("capacity")
    p.add_argument("--concurrency", type=int, default=8)
    p.add_argument("--part-size", type=int, default=5 << 20)
    p.set_defaults(func=cmd_capacity)

    args = parser.parse_args()
    global SSL_CTX
    if args.ca:
        SSL_CTX = ssl.create_default_context(cafile=args.ca)
    os.makedirs(args.runtime, exist_ok=True)
    if args.cmd != "bootstrap" and not os.path.exists(os.path.join(args.runtime, STATE_NAME)):
        raise SystemExit("state.json 不存在，先执行 bootstrap")
    state = load_state(args.runtime)
    if not args.base:
        args.base = state.get("base") or ""
    try:
        return args.func(args, state)
    except RuntimeError as exc:
        return json_out({"ok": False, "fatal": str(exc)})


if __name__ == "__main__":
    sys.exit(main())
