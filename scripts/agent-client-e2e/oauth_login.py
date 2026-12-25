#!/usr/bin/env python3
"""真实客户端 OAuth 正常同意驱动器（Claude Code / Codex CLI）。

职责边界：
  - 浏览器代办仅使用指定隔离实例的新测试会话，提交雅集同意表单。
  - 一次性授权码只通过注册的回调交给客户端。令牌由客户端保管。
  - 输出脱敏 JSON（请求 scope/resource/回调 host/各步状态码/退出码）。

用法：
  oauth_login.py --client cc --state-file /path/state.env --workdir /tmp/x/work \
      --log /tmp/x/oauth.json [--client-home /tmp/x/codex-home] --session-file /private/test.cookies
"""

import argparse
import hashlib
import html
import http.cookiejar
import json
import os
import pty
import re
import select
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

OSC_RE = re.compile(r"\x1b\]8;;.*?\x07")
ANSI_RE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")
CTRL_RE = re.compile(r"[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]")
URL_RE = re.compile(r"https?://[^\s<>\"'\x1b]+")
STATE_TOKEN_RE = re.compile(r'name="state_token" value="([^"]+)"')


def clean(raw: bytes) -> str:
    text = raw.decode("utf-8", "replace")
    text = OSC_RE.sub("", text)
    text = ANSI_RE.sub("", text)
    return CTRL_RE.sub("", text)


def load_state(path: str) -> dict:
    out = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            key, value = line.split("=", 1)
            out[key] = value
    if not out.get("GA_BASE_URL"):
        raise SystemExit("state.env 缺少 GA_BASE_URL")
    return out


def client_version(client: str) -> str:
    binary = CLIENT_BIN[client]
    try:
        proc = subprocess.run([binary, "--version"], capture_output=True, text=True, timeout=30)
        return (proc.stdout or proc.stderr).strip().splitlines()[0]
    except Exception as exc:  # noqa: BLE001
        return f"unknown ({exc})"


CLIENT_BIN = {
    "cc": os.environ.get("E2E_CLAUDE_BIN", os.path.expanduser("~/.local/bin/claude")),
    "codex": os.environ.get("E2E_CODEX_BIN", os.path.expanduser("~/.nvm/versions/node/v24.19.0/bin/codex")),
}


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: D401
        return None


def read_until_url(master_fd: int, proc: subprocess.Popen, deadline: float):
    buf = b""
    while time.time() < deadline:
        ready, _, _ = select.select([master_fd], [], [], 1)
        if ready:
            try:
                chunk = os.read(master_fd, 65536)
            except OSError:
                break
            if not chunk:
                break
            buf += chunk
            text = clean(buf)
            for match in URL_RE.finditer(text):
                url = match.group(0).rstrip(".,")
                if "/oauth/authorize?" in url:
                    return url, buf
        if proc.poll() is not None:
            break
    return None, buf


def build_opener(jar: http.cookiejar.CookieJar, ca_cert: str):
    """构造不跟随重定向的 opener；给出自签 CA 时只经 cafile 信任，不改系统信任。"""
    handlers = [urllib.request.HTTPCookieProcessor(jar), NoRedirect]
    if ca_cert:
        ctx = ssl.create_default_context(cafile=ca_cert)
        handlers.append(urllib.request.HTTPSHandler(context=ctx))
    return urllib.request.build_opener(*handlers)


def cert_sha256(path: str) -> str:
    """自签 CA 证书 SHA-256（公开信息，仅用于证据关联）。"""
    try:
        with open(path, encoding="utf-8") as fh:
            pem = fh.read()
        der = ssl.PEM_cert_to_DER_cert(pem)
        return hashlib.sha256(der).hexdigest()
    except Exception:  # noqa: BLE001
        return ""


def consent(base: str, auth_url: str, session_file: str, ca_cert: str = "") -> dict:
    parsed = urllib.parse.urlparse(auth_url)
    query = urllib.parse.parse_qs(parsed.query)
    result = {
        "authorizationEndpoint": parsed.scheme + "://" + parsed.netloc + parsed.path,
        "authorizationEndpointScheme": parsed.scheme,
        "requestedScopes": (query.get("scope") or [""])[0].split(),
        "resource": (query.get("resource") or [None])[0],
        "redirectHost": urllib.parse.urlparse((query.get("redirect_uri") or [""])[0]).netloc,
        "pkce": query.get("code_challenge_method", [None])[0],
    }
    if parsed.scheme!="https" or parsed.scheme+"://"+parsed.netloc!=base or parsed.path!="/oauth/authorize":
        raise ValueError("unexpected client origin")
    if os.stat(session_file).st_mode & 0o077:
        raise ValueError("session file must be private")
    jar = http.cookiejar.MozillaCookieJar(session_file)
    jar.load(ignore_discard=True)
    opener = build_opener(jar, ca_cert)
    page_resp = opener.open(urllib.request.Request(auth_url), timeout=30)
    page = page_resp.read().decode("utf-8", "replace")
    result["authorizeGet"] = page_resp.status
    match = STATE_TOKEN_RE.search(page)
    if not match:
        result["error"] = "authorization page missing state_token"
        return result
    state_token = html.unescape(match.group(1))
    form = urllib.parse.urlencode(
        {"state_token": state_token, "decision": "approve"}
    ).encode()
    # 同意表单与授权页同 origin；TLS 模式即 TLS canonical origin。
    submit_url = parsed.scheme + "://" + parsed.netloc + "/oauth/authorize"
    result["authorizeSubmitSameOrigin"] = submit_url.startswith(
        urllib.parse.urlparse(base).scheme + "://" + urllib.parse.urlparse(base).netloc
    )
    try:
        opener.open(
            urllib.request.Request(
                submit_url,
                data=form,
                headers={"Content-Type": "application/x-www-form-urlencoded"},
            ),
            timeout=30,
        )
        result["error"] = "authorize submit did not redirect"
        return result
    except urllib.error.HTTPError as exc:
        location = exc.headers.get("Location")
        result["authorizePost"] = exc.code
        if not location:
            result["error"] = "authorize submit missing Location"
            return result
        cb_query = urllib.parse.parse_qs(urllib.parse.urlparse(location).query)
        result["callbackHasCode"] = bool(cb_query.get("code"))
        result["callbackStateEcho"] = bool(cb_query.get("state"))
        callback = urllib.parse.urlparse(location)
        if callback.hostname not in ("localhost", "127.0.0.1", "::1") or callback.scheme != "http" or cb_query.get("state") != query.get("state"):
            raise ValueError("unexpected callback")
        result["callbackUrl"] = location
        try:
            cb = urllib.request.urlopen(location, timeout=30)
            result["callbackDelivery"] = cb.status
            cb.read()
        except urllib.error.HTTPError as cb_exc:
            result["callbackDelivery"] = cb_exc.code
        except Exception as cb_exc:  # noqa: BLE001
            result["callbackDelivery"] = f"error:{type(cb_exc).__name__}"
    return result


def drain(master_fd: int, proc: subprocess.Popen, seconds: float) -> str:
    buf = b""
    deadline = time.time() + seconds
    while time.time() < deadline:
        ready, _, _ = select.select([master_fd], [], [], 0.5)
        if ready:
            try:
                chunk = os.read(master_fd, 65536)
            except OSError:
                break
            if not chunk:
                break
            buf += chunk
        if proc.poll() is not None:
            break
    return clean(buf)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--client", required=True, choices=["cc", "codex"])
    ap.add_argument("--state-file", required=True)
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--log", required=True)
    ap.add_argument("--client-home", default="")
    ap.add_argument("--publish-only", action="store_true", help="Codex 仅申请 read 和 publish scope")
    ap.add_argument("--session-file", required=True)
    ap.add_argument("--timeout", type=int, default=180)
    # TLS 模式（A6-TLS）：--base-url 指向 https canonical origin，--ca-cert 为
    # 隔离栈自签 CA。仅通过 SSL_CERT_FILE/NODE_EXTRA_CA_CERTS/CODEX_CA_CERTIFICATE
    # /CURL_CA_BUNDLE 给本进程子客户端增加信任；不关闭证书校验、不改系统信任。
    ap.add_argument("--base-url", default="")
    ap.add_argument("--ca-cert", default="")
    args = ap.parse_args()

    state = load_state(args.state_file)
    base = (args.base_url or state["GA_BASE_URL"]).rstrip("/")
    scheme = urllib.parse.urlparse(base).scheme
    ca_cert = args.ca_cert
    version = client_version(args.client)
    started = time.time()
    summary = {
        "client": args.client,
        "clientVersion": version,
        "mcpServer": "yaji",
        "baseUrl": base,
        "startedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }
    if ca_cert:
        summary["caTrust"] = {
            "mode": "cafile",
            "caSha256": cert_sha256(ca_cert),
            "systemTrustStoreModified": False,
            "tlsVerificationDisabled": False,
            "clientEnvVars": ["SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS", "CODEX_CA_CERTIFICATE", "CURL_CA_BUNDLE"],
        }

    env = os.environ.copy()
    if ca_cert:
        # 显式给真实客户端进程注入 CA 信任（客户端自身的 OAuth token 交换也走 TLS）。
        env["SSL_CERT_FILE"] = ca_cert
        env["NODE_EXTRA_CA_CERTS"] = ca_cert
        env["CODEX_CA_CERTIFICATE"] = ca_cert
        env["CURL_CA_BUNDLE"] = ca_cert
        env["REQUESTS_CA_BUNDLE"] = ca_cert
    if args.client == "codex":
        if not args.client_home:
            raise SystemExit("codex 需要 --client-home（独立 CODEX_HOME）")
        env["CODEX_HOME"] = args.client_home
        cmd = [
            CLIENT_BIN["codex"], "mcp", "login", "yaji", "--no-browser",
            "--oauth-client-registration", "dcr", "--scopes",
            "yaji:read,yaji:publish" if args.publish_only else "yaji:read,yaji:social,yaji:feedback,yaji:publish",
        ]
    else:
        cmd = [CLIENT_BIN["cc"], "mcp", "login", "--no-browser", "yaji"]

    summary["command"] = " ".join(cmd)
    master_fd, slave_fd = pty.openpty()
    proc = subprocess.Popen(
        cmd, cwd=args.workdir, stdin=slave_fd, stdout=slave_fd, stderr=slave_fd,
        env=env, close_fds=True,
    )
    os.close(slave_fd)
    try:
        auth_url, _ = read_until_url(master_fd, proc, time.time() + 90)
        if not auth_url:
            summary["status"] = "FAIL"
            summary["error"] = "client did not print an authorization URL"
            summary["exitCode"] = proc.poll()
            summary["durationSec"] = round(time.time() - started, 1)
            write_log(args.log, summary)
            drain(master_fd, proc, 1)
            proc.kill()
            return 2
        consent_info = consent(base, auth_url, args.session_file, ca_cert=ca_cert)
        callback_url = consent_info.pop("callbackUrl", None)
        # 授权码只用于交给客户端自己的 loopback 监听器；绝不写入日志。
        summary.update(consent_info)
        if proc.poll() is None and callback_url:
            # 正常浏览器语义已完成回调；若客户端仍等待粘贴则补一次（不含凭据，仅授权码重放）。
            time.sleep(2)
            if proc.poll() is None:
                try:
                    os.write(master_fd, (callback_url + "\n").encode())
                except OSError:
                    pass
        tail = drain(master_fd, proc, 45)
        # 终端尾部的授权码/state 一律脱敏，避免进入证据。
        tail = re.sub(r"([?&](?:code|state|access_token|refresh_token|id_token)=)[^&\s\"'<>]+",
                      r"\1<redacted>", tail)
        tail = re.sub(r"(?i)(authorization\s*:\s*bearer\s+)\S+", r"\1<redacted>", tail)
        try:
            rc = proc.wait(timeout=30)
        except subprocess.TimeoutExpired:
            proc.kill()
            rc = proc.wait(timeout=10)
        summary["exitCode"] = rc
        summary["status"] = "PASS" if rc == 0 else "FAIL"
        summary["postLoginOutputTail"] = tail[-400:]
        summary["durationSec"] = round(time.time() - started, 1)
        write_log(args.log, summary)
        return 0 if rc == 0 else 1
    finally:
        try:
            os.close(master_fd)
        except OSError:
            pass


def write_log(path: str, summary: dict) -> None:
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(summary, fh, ensure_ascii=False, indent=2)
        fh.write("\n")


if __name__ == "__main__":
    sys.exit(main())
