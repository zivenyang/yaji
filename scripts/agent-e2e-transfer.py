#!/usr/bin/env python3
"""Loopback acceptance only: carry bytes, not MCP/business operations.

Run `serve` in an operator terminal; the Agent is given only the socket path.
OAuth is completed in the browser and the access token stays in this process.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import socket
import socketserver
import stat
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import webbrowser
from http.server import BaseHTTPRequestHandler, HTTPServer

LIMIT = 10 << 20


class TransferError(Exception):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


# Never send a credential through a system proxy, to a redirect, or to an
# address supplied by the model. This adapter is for the isolated test only.
HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


def request(origin, path, method, data=None, content_type=None, token=None, limit=LIMIT):
    headers = {}
    if content_type:
        headers["Content-Type"] = content_type
    if token:
        headers["Authorization"] = "Bearer " + token
    try:
        with HTTP.open(urllib.request.Request(origin + path, data=data, headers=headers, method=method), timeout=25) as response:
            out = response.read(limit + 1)
    except urllib.error.HTTPError as err:
        raise TransferError(f"HTTP {err.code}") from None
    except (OSError, ValueError):
        raise TransferError("HTTP transport error") from None
    if len(out) > limit:
        raise TransferError("response exceeds byte limit")
    return out


def login(origin, scope):
    state, verifier = secrets.token_urlsafe(32), secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    code = None
    finished = False

    class Callback(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass  # the raw request line contains the authorization code

        def do_GET(self):
            nonlocal code, finished
            route = urllib.parse.urlsplit(self.path)
            args = urllib.parse.parse_qs(route.query)
            if route.path != "/callback" or not secrets.compare_digest(args.get("state", [""])[0], state):
                self.send_error(400, "Invalid callback")
                return
            code = args.get("code", [None])[0]
            finished = True
            self.send_response(200)
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.end_headers()
            self.wfile.write(b"Yaji test transfer: you may close this tab.")

    with HTTPServer(("127.0.0.1", 0), Callback) as server:
        callback = f"http://127.0.0.1:{server.server_port}/callback"
        registered = json.loads(request(origin, "/oauth/register", "POST", json.dumps({
            "client_name": "Yaji acceptance byte carrier", "redirect_uris": [callback],
            "grant_types": ["authorization_code"], "response_types": ["code"],
            "token_endpoint_auth_method": "none", "scope": scope,
        }).encode(), "application/json", limit=32768))
        client_id = registered["client_id"]
        url = origin + "/oauth/authorize?" + urllib.parse.urlencode({
            "response_type": "code", "client_id": client_id, "redirect_uri": callback,
            "state": state, "code_challenge": challenge, "code_challenge_method": "S256", "scope": scope,
        })
        # This URL contains no code/token, and is sent only to the browser by
        # the human operator (do not run `serve` inside an Agent tool).
        if not webbrowser.open(url):
            raise TransferError("could not open the operator browser")
        server.timeout = 1
        until = time.monotonic() + 180
        while not finished and time.monotonic() < until:
            server.handle_request()
    if not code:
        raise TransferError("operator OAuth denied or timed out")
    creds = json.loads(request(origin, "/oauth/token", "POST", urllib.parse.urlencode({
        "grant_type": "authorization_code", "client_id": client_id, "redirect_uri": callback,
        "code_verifier": verifier, "code": code,
    }).encode(), "application/x-www-form-urlencoded", limit=32768))
    return creds["access_token"], creds.get("refresh_token", creds["access_token"]), client_id


def checksum(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def move(origin, token, root, command):
    action, sha = command["action"], command["sha256"]
    if action not in ("get", "put") or not re.fullmatch(r"[0-9a-f]{64}", sha.removeprefix("sha256:")):
        raise TransferError("invalid action or SHA-256")
    sha = "sha256:" + sha.removeprefix("sha256:")
    # Work on a single named file at the root. No symlink following, no
    # existing-file overwrite, no arbitrary path or custom method/URL.
    name = command["file"]
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,119}", name):
        raise TransferError("use a plain file name in the approved workspace root")
    if action == "get":
        # 架构收敛：旧 by-id 下载协议已删除；MCP 下载票只返回 capability token URL，
        # 适配器只接受本实例 /api/transfers/downloads/{token} 的绝对/相对 URL，禁止任意 URL。
        raw = command.get("url", "")
        parsed = urllib.parse.urlsplit(raw)
        if parsed.scheme or parsed.netloc:
            if f"{parsed.scheme}://{parsed.netloc}" != origin:
                raise TransferError("download URL is not this instance")
        if parsed.query or parsed.fragment or parsed.username or parsed.password:
            raise TransferError("download URL must not contain query/fragment/credentials")
        path = parsed.path
        if not re.fullmatch(r"/api/transfers/downloads/[A-Za-z0-9_-]{20,}", path):
            raise TransferError("download URL must be a capability ticket")
        data = request(origin, path, "GET", token=token)
        if checksum(data) != sha:
            raise TransferError("download SHA-256 mismatch")
        fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=root)
        with os.fdopen(fd, "wb") as f:
            f.write(data)
        transfer_id = path.rsplit("/", 1)[-1]
    else:
        task = command["id"]
        if not re.fullmatch(r"up_[a-z0-9]{20}", task):
            raise TransferError("invalid upload ID")
        fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=root)
        with os.fdopen(fd, "rb") as f:
            if not stat.S_ISREG(os.fstat(f.fileno()).st_mode):
                raise TransferError("source is not a regular file")
            data = f.read(LIMIT + 1)
        if not (0 < len(data) <= LIMIT) or checksum(data) != sha:
            raise TransferError("upload size or SHA-256 mismatch")
        out = json.loads(request(origin, "/api/transfers/uploads/" + task, "PUT", data,
                                 "application/octet-stream", token, limit=32768))
        if out.get("uploadId") != task or out.get("status") != "uploaded" or out.get("sha256") != sha:
            raise TransferError("unexpected upload acknowledgement")
        transfer_id = task
    return {"status": "sha256_verified" if action == "get" else "uploaded", "transferId": transfer_id,
            "sha256": sha, "bytes": len(data)}


def serve(args):
    origin = args.origin.rstrip("/")
    if not re.fullmatch(r"http://127\.0\.0\.1:[0-9]{1,5}", origin):
        raise TransferError("acceptance adapter requires an explicit IPv4 loopback HTTP origin")
    sock = Path(args.socket).absolute()
    if sock.parent.stat().st_mode & 0o077 or sock.exists():
        raise TransferError("use a fresh socket under a 0700 directory")
    root = os.open(Path(args.workspace).resolve(strict=True), os.O_DIRECTORY | os.O_NOFOLLOW)
    token, revocable, client = login(origin, "yaji:read yaji:publish" if args.publish else "yaji:read")

    class LocalHandler(socketserver.StreamRequestHandler):
        def handle(self):
            self.connection.settimeout(5)
            try:
                command = json.loads(self.rfile.readline(4096))
                out = move(origin, token, root, command)
            except TransferError as err:
                out = {"error": str(err)}
            except (OSError, ValueError, KeyError, TypeError):
                out = {"error": "invalid local transfer or file already exists"}
            self.wfile.write(json.dumps(out).encode() + b"\n")

    class LocalServer(socketserver.UnixStreamServer):
        def handle_error(self, *args):
            pass  # a broken local socket is not permission to log request data

    os.umask(0o077)
    try:
        with LocalServer(str(sock), LocalHandler) as server:
            print("Yaji test byte carrier ready", flush=True)
            try:
                server.serve_forever()
            except KeyboardInterrupt:
                pass
            finally:
                sock.unlink(missing_ok=True)
    finally:
        os.close(root)
        try:
            request(origin, "/oauth/revoke", "POST", urllib.parse.urlencode({
                "token": revocable, "client_id": client,
            }).encode(), "application/x-www-form-urlencoded", limit=32768)
        except TransferError:
            print("Test credential revocation was not confirmed", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    for action in ("serve", "get", "put"):
        p = sub.add_parser(action)
        p.add_argument("--socket", required=True)
        if action == "serve":
            p.add_argument("--origin", required=True)
            p.add_argument("--workspace", required=True)
            p.add_argument("--publish", action="store_true")
        elif action == "get":
            p.add_argument("url")
            p.add_argument("file")
            p.add_argument("sha256")
        else:
            p.add_argument("id")
            p.add_argument("file")
            p.add_argument("sha256")
    args = parser.parse_args()
    if args.action == "serve":
        serve(args)
        return
    keys = ("action", "file", "sha256")
    if args.action == "get":
        keys = ("action", "url", "file", "sha256")
    else:
        keys = ("action", "id", "file", "sha256")
    data = {k: getattr(args, k) for k in keys}
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(35)
        s.connect(args.socket)
        s.sendall(json.dumps(data).encode() + b"\n")
        with s.makefile("rb") as f:
            reply = json.loads(f.readline(4096))
    print(json.dumps(reply))
    if "error" in reply:
        sys.exit(1)


if __name__ == "__main__":
    try:
        main()
    except TransferError as exc:
        sys.exit(str(exc))
    except (OSError, KeyError, ValueError, TypeError):
        sys.exit("test transfer stopped: invalid configuration, socket, or OAuth response")
