#!/usr/bin/env python3
"""AR-4 多入口真实 TLS + 共享缓存矩阵。

被 scripts/ar4-cache-matrix.sh 调用：
    python3 deploy/verify-cache/matrix.py run <evidence-dir> <runtime-dir> <state-file> \
        <app-host> <preview-host> <tls-port> <app-port> <preview-port> \
        <binary-sha> <binary-source> <compose-project> <migration-head>
    python3 deploy/verify-cache/matrix.py finalize <evidence-dir> [exit-code]

设计原则：
  - 只通过真实 TLS 入口（curl/自签 CA 等价的 http.client TLS）与 origin 调试直连取证；
    共享缓存/源站的每次响应头、字节 SHA/大小、缓存状态都写 headers.jsonl；
  - 票据 token / Cookie / S3 凭据只存在内存与 0700 运行目录，证据统一脱敏；
  - 每个断言一行写入 checks.tsv；PASS/FAIL/SKIP/NOTE 分开，SKIP/BLOCKED 不算 PASS；
  - 等待 TTL 到期按 origin 的 Cache-Control max-age 计算，不放宽阈值。
"""

from __future__ import annotations

import hashlib
import http.client
import json
import os
import re
import socket
import ssl
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import quote, urlsplit

DIST_TTL = 60          # 包固定版 dist / 分发字节 origin max-age
META_TTL = 30          # Registry / 匿名元数据 origin max-age
WAIT_PAD = 2.0

APP_HOST = PREVIEW_HOST = ""
TLS_PORT = APP_PORT = PREVIEW_PORT = 0
CA_FILE = ""
APP_ORIGIN = PREVIEW_ORIGIN = ORIGIN = PREVIEW_DIRECT = S3_ENDPOINT = ""
BUCKET = ""
PROJECT = ""
BIN_SHA = BIN_SOURCE = MIG_HEAD = ""
EVID: Path | None = None
RUNTIME: Path | None = None
CTL: Path | None = None

CHECKS: list[tuple[str, str, str, str]] = []
SEQ = 0
SECRETS: list[str] = []
WARM: dict[str, float] = {}
CMD_LOG = None
HDR_LOG = None
S3 = None
DEV_PASSWORD = ""


# ---------------------------------------------------------------------------
# 脱敏 / 记录
# ---------------------------------------------------------------------------

def add_secret(value: str) -> None:
    if value and len(value) >= 8 and value not in SECRETS:
        SECRETS.append(value)


_TOKEN_PATH_PATTERNS = [
    (re.compile(r"(/api/transfers/downloads/)[^/?#\s\"']+"), r"\1[redacted]"),
    (re.compile(r"(/api/transfers/uploads/)[^/?#\s\"']+"), r"\1[redacted]"),
    (re.compile(r"(/api/transfers/ingress/)[^/?#\s\"']+"), r"\1[redacted]"),
    (re.compile(r"(/pv/)[^/?#\s\"']+"), r"\1[redacted]"),
    (re.compile(r"(/oauth/)[^/?#\s\"']+"), r"\1[redacted]"),
]


def sanitize(text: str) -> str:
    if not isinstance(text, str):
        return text
    for pat, repl in _TOKEN_PATH_PATTERNS:
        text = pat.sub(repl, text)
    for sec in SECRETS:
        if sec and sec in text:
            text = text.replace(sec, "[redacted]")
    return text


def now_iso() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def log_cmd(line: str) -> None:
    if CMD_LOG is not None:
        CMD_LOG.write("[%s] %s\n" % (now_iso(), sanitize(line)))
        CMD_LOG.flush()


def _write_check_row(result: str, cid: str, expected: str, actual: str) -> None:
    path = EVID / "checks.tsv"
    with open(path, "a", encoding="utf-8") as f:
        f.write("%s\t%s\t%s\t%s\n" % (
            result, cid, sanitize(expected).replace("\t", " "), sanitize(actual).replace("\t", " ")))


def check(cid: str, ok: bool, expected: str, actual: str, required: bool = True) -> bool:
    result = "PASS" if ok else ("FAIL" if required else "NOTE")
    CHECKS.append((result, cid, expected, actual))
    _write_check_row(result, cid, expected, actual)
    print("%-5s %-38s %s" % (result, cid, actual if not ok else ""))
    return ok


def note(cid: str, observed: str) -> None:
    CHECKS.append(("NOTE", cid, observed, observed))
    _write_check_row("NOTE", cid, observed, observed)
    print("%-5s %-38s %s" % ("NOTE", cid, observed))


def skip(cid: str, reason: str) -> None:
    CHECKS.append(("SKIP", cid, reason, reason))
    _write_check_row("SKIP", cid, reason, reason)
    print("%-5s %-38s %s" % ("SKIP", cid, reason))


def fail_counts() -> dict:
    out = {"PASS": 0, "FAIL": 0, "SKIP": 0, "NOTE": 0, "BLOCKED": 0}
    for row in CHECKS:
        out[row[0]] = out.get(row[0], 0) + 1
    return out


# ---------------------------------------------------------------------------
# HTTP（真实 TLS / 明文 origin / 匿名桶）
# ---------------------------------------------------------------------------

class Resp:
    def __init__(self, status: int, headers: list[tuple[str, str]], body: bytes,
                 elapsed: float, error: str = ""):
        self.status = status
        self.raw_headers = headers
        self.body = body
        self.elapsed = elapsed
        self.error = error
        self.h: dict[str, str] = {}
        for k, v in headers:
            lk = k.lower()
            if lk not in self.h:
                self.h[lk] = v

    def header(self, name: str) -> str:
        return self.h.get(name.lower(), "")

    @property
    def cache(self) -> str:
        return self.header("x-yaji-cache")

    def json(self):
        try:
            return json.loads(self.body.decode("utf-8"))
        except Exception:
            return None

    def err_code(self) -> str:
        data = self.json()
        if isinstance(data, dict) and isinstance(data.get("error"), dict):
            return str(data["error"].get("code") or "")
        return ""


class _TLSConnection(http.client.HTTPSConnection):
    def __init__(self, sni: str, port: int, context: ssl.SSLContext, timeout: float):
        super().__init__("127.0.0.1", port, timeout=timeout, context=context)
        self._sni = sni

    def connect(self):  # noqa: D401
        sock = socket.create_connection(("127.0.0.1", self.port), self.timeout)
        self.sock = self._context.wrap_socket(sock, server_hostname=self._sni)


SAFE_HEADER_DROP = {
    "set-cookie", "cookie", "authorization", "x-csrf-token",
    "connection", "date", "server", "keep-alive", "transfer-encoding",
}


def _record(tag: str, via: str, method: str, path: str, resp: Resp,
            save_body: bool = True) -> None:
    global SEQ
    SEQ += 1
    headers = {}
    for k, v in resp.raw_headers:
        lk = k.lower()
        if lk in SAFE_HEADER_DROP:
            headers[lk] = "[redacted]"
            continue
        headers[lk] = sanitize(v)[:600]
    rec = {
        "seq": SEQ,
        "tag": sanitize(tag),
        "t": now_iso(),
        "via": via,
        "method": method,
        "path": sanitize(path),
        "status": resp.status,
        "cache": resp.cache or "-",
        "headers": headers,
        "bodySha256": hashlib.sha256(resp.body).hexdigest() if resp.body else "",
        "bodySize": len(resp.body),
        "elapsedMs": int(resp.elapsed * 1000),
        "error": sanitize(resp.error) if resp.error else "",
    }
    if HDR_LOG is not None:
        HDR_LOG.write(json.dumps(rec, ensure_ascii=False, sort_keys=True) + "\n")
        HDR_LOG.flush()
    if save_body and resp.body and len(resp.body) <= 262144:
        ctype = resp.header("content-type").lower()
        if any(t in ctype for t in ("json", "text/", "html", "xml")):
            try:
                text = resp.body.decode("utf-8")
            except UnicodeDecodeError:
                return
            safe = sanitize(text)
            try:
                (EVID / "bodies" / ("%03d-%s.txt" % (SEQ, re.sub(r"[^A-Za-z0-9_.-]+", "_", tag)))).write_text(
                    safe, encoding="utf-8")
            except OSError:
                pass


def perform(via: str, path: str, method: str = "GET",
            headers: dict[str, str] | None = None,
            body: bytes | None = None, timeout: float = 60.0) -> Resp:
    headers = dict(headers or {})
    started = time.monotonic()
    try:
        if via == "tls":
            ctx = ssl.create_default_context(cafile=CA_FILE)
            conn = _TLSConnection(APP_HOST, TLS_PORT, ctx, timeout)
            headers.setdefault("Host", "%s:%d" % (APP_HOST, TLS_PORT))
        elif via == "preview":
            ctx = ssl.create_default_context(cafile=CA_FILE)
            conn = _TLSConnection(PREVIEW_HOST, TLS_PORT, ctx, timeout)
            headers.setdefault("Host", "%s:%d" % (PREVIEW_HOST, TLS_PORT))
        elif via == "origin":
            conn = http.client.HTTPConnection("127.0.0.1", APP_PORT, timeout=timeout)
            headers.setdefault("Host", "127.0.0.1:%d" % APP_PORT)
        elif via == "preview_direct":
            conn = http.client.HTTPConnection("127.0.0.1", PREVIEW_PORT, timeout=timeout)
            headers.setdefault("Host", "127.0.0.1:%d" % PREVIEW_PORT)
        elif via == "bucket":
            parsed = urlsplit(S3_ENDPOINT)
            conn = http.client.HTTPConnection(parsed.hostname, parsed.port or 80, timeout=timeout)
            headers.setdefault("Host", "%s:%s" % (parsed.hostname, parsed.port or 80))
        else:
            raise ValueError("unknown via %r" % via)
        conn.request(method, path, body=body, headers=headers)
        raw = conn.getresponse()
        data = raw.read()
        hdrs = raw.getheaders()
        conn.close()
        return Resp(raw.status, hdrs, data, time.monotonic() - started)
    except Exception as exc:  # noqa: BLE001
        return Resp(0, [], b"", time.monotonic() - started, "%s: %s" % (type(exc).__name__, exc))


def get(via: str, path: str, tag: str, method: str = "GET",
        headers: dict[str, str] | None = None, save_body: bool = True) -> Resp:
    resp = perform(via, path, method=method, headers=headers)
    _record(tag, via, method, path, resp, save_body=save_body)
    return resp


def api_get(session: "Api", path: str, tag: str) -> Resp:
    return session.request("GET", path, tag)


# ---------------------------------------------------------------------------
# 会话（登录 / 写操作 / CSRF / Cookie；秘密只留内存）
# ---------------------------------------------------------------------------

class Api:
    def __init__(self, username: str):
        self.username = username
        self.cookies: dict[str, str] = {}
        self.req = 0
        resp = self.request("POST", "/api/auth/login",
                            tag="login-%s" % username,
                            json_body={"username": username, "password": DEV_PASSWORD},
                            save_body=False)
        if resp.status != 200:
            raise SystemExit("BLOCKED: 用户 %s 登录失败 status=%s err=%s" % (
                username, resp.status, resp.err_code()))

    def request(self, method: str, path: str, tag: str = "",
                json_body=None, headers: dict[str, str] | None = None,
                save_body: bool = True) -> Resp:
        hdrs = dict(headers or {})
        body = None
        if json_body is not None:
            body = json.dumps(json_body, ensure_ascii=False).encode()
            hdrs["Content-Type"] = "application/json"
        if self.cookies:
            hdrs["Cookie"] = "; ".join("%s=%s" % (k, v) for k, v in self.cookies.items())
        csrf = self.cookies.get("yaji_csrf")
        if csrf and method.upper() not in ("GET", "HEAD", "OPTIONS"):
            hdrs["X-CSRF-Token"] = csrf
        resp = perform("tls", path, method=method, headers=hdrs, body=body)
        self._absorb_cookies(resp)
        _record(tag or ("%s-%s" % (method.lower(), path.split("?")[0])), "tls", method,
                path, resp, save_body=save_body)
        return resp

    def _absorb_cookies(self, resp: Resp) -> None:
        for k, v in resp.raw_headers:
            if k.lower() != "set-cookie":
                continue
            pair = v.split(";", 1)[0]
            if "=" not in pair:
                continue
            name, val = pair.split("=", 1)
            name = name.strip()
            val = val.strip()
            if not name:
                continue
            self.cookies[name] = val
            add_secret(val)

    def json(self, path: str, tag: str = "") -> dict:
        resp = self.request("GET", path, tag or "get")
        if resp.status != 200:
            raise SystemExit("BLOCKED: GET %s status=%s code=%s" % (path, resp.status, resp.err_code()))
        data = resp.json()
        if not isinstance(data, dict):
            raise SystemExit("BLOCKED: GET %s 非 JSON" % path)
        return data

    def post(self, path: str, json_body, tag: str) -> Resp:
        return self.request("POST", path, tag=tag, json_body=json_body)

    def patch(self, path: str, json_body, tag: str) -> Resp:
        return self.request("PATCH", path, tag=tag, json_body=json_body)


# ---------------------------------------------------------------------------
# 工具
# ---------------------------------------------------------------------------

def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def bare_sha(value: str) -> str:
    v = (value or "").strip()
    if v.startswith("W/"):
        v = v[2:]
    v = v.strip().strip('"').strip().lower()
    if v.startswith("sha256:"):
        v = v[7:]
    return v


def expect_status(cid: str, resp: Resp, want: int | tuple, fatal_required: bool = True) -> bool:
    wants = want if isinstance(want, tuple) else (want,)
    ok = resp.status in wants
    check(cid, ok, "HTTP " + "/".join(str(w) for w in wants),
          "HTTP %d%s" % (resp.status, (" code=" + resp.err_code()) if resp.err_code() else ""),
          required=fatal_required)
    return ok


def expect_public(resp: Resp, max_age: int) -> bool:
    cc = resp.header("cache-control")
    return ("public" in cc and ("max-age=%d" % max_age) in cc and "no-store" not in cc
            and "private" not in cc)


def expect_private_no_store(resp: Resp) -> bool:
    cc = resp.header("cache-control").lower()
    return "private" in cc and "no-store" in cc


def expect_error_code(cid: str, resp: Resp, want: set[str]) -> bool:
    got = resp.err_code()
    return check(cid, got in want, "error.code in %s" % sorted(want), "code=%s" % (got or "-"))


def wait_until_expiry(tag: str, src_paths: list[str], ttl: int) -> None:
    now = time.monotonic()
    remaining = 0.0
    for p in src_paths:
        t0 = WARM.get(p)
        if t0 is None:
            continue
        remaining = max(remaining, (t0 + ttl) - now)
    remaining = max(0.0, remaining)
    note("WINDOW-%s" % tag,
         "治理拒绝后旧缓存窗口上限 %ds；实测距上次预热剩余 %.1fs（缓存可能继续提供旧 200，边界见 summary.md）"
         % (ttl, remaining))
    # 即使 remaining=0（预热后已耗时接近 TTL），也至少等待 TTL 边界余量：
    # nginx 以秒粒度判断新鲜度，边界时刻仍可能命中。
    sleep_for = remaining + WAIT_PAD
    log_cmd("wait TTL %s: sleep %.1fs（按 origin max-age=%ds，不放宽）" % (tag, sleep_for, ttl))
    time.sleep(sleep_for)


def parse_state(path: str) -> dict[str, str]:
    out = {}
    try:
        for line in Path(path).read_text(encoding="utf-8").splitlines():
            if "=" in line and not line.startswith("#"):
                k, v = line.split("=", 1)
                out[k.strip()] = v
    except OSError:
        pass
    return out


# ---------------------------------------------------------------------------
# S3（签名读写用于合成“对象缺/坏”场景；匿名请求另走 perform("bucket")）
# ---------------------------------------------------------------------------

class S3Client:
    def __init__(self, endpoint: str, ak: str, sk: str, bucket: str):
        from botocore.config import Config
        from botocore.session import get_session
        sess = get_session()
        cfg = Config(signature_version="s3v4", s3={"addressing_style": "path"},
                     retries={"max_attempts": 2}, connect_timeout=5, read_timeout=20)
        self.client = sess.create_client(
            "s3", endpoint_url=endpoint, aws_access_key_id=ak, aws_secret_access_key=sk,
            region_name="us-east-1", config=cfg)
        self.bucket = bucket

    def get(self, key: str) -> bytes:
        obj = self.client.get_object(Bucket=self.bucket, Key=key)
        return obj["Body"].read()

    def put(self, key: str, data: bytes, content_type: str = "application/octet-stream") -> None:
        self.client.put_object(Bucket=self.bucket, Key=key, Body=data, ContentType=content_type)

    def delete(self, key: str) -> None:
        self.client.delete_object(Bucket=self.bucket, Key=key)


# ---------------------------------------------------------------------------
# 阶段
# ---------------------------------------------------------------------------

def discover(linjian: Api, mingjing: Api, admin: Api) -> dict:
    ctx: dict = {"linjian": linjian, "mingjing": mingjing, "admin": admin}
    owners = {"weekly": ("linjian", "wk_seedweeklynotes"),
              "ridge": ("mingjing", "wk_seedridge"),
              "trailspa": ("linjian", "wk_seedtrailspa"),
              "title": ("linjian", "wk_seedtitlehelper"),
              "cityindex": ("linjian", "wk_seedcityindex"),
              "noversion": ("linjian", "wk_seednoversion"),
              "private": ("linjian", "wk_seedprivatenotes"),
              "takedown": ("linjian", "wk_seedtakedownsample"),
              "archived": ("linjian", "wk_seedarchivedsample")}
    for key, (owner, wid) in owners.items():
        api = ctx[owner]
        work = api.json("/api/works/%s" % wid, tag="discover-%s-work" % key)["work"]
        versions = api.json("/api/works/%s/versions" % wid, tag="discover-%s-versions" % key)["items"]
        ctx[key] = {"work": work, "versions": versions, "owner": owner, "id": wid}
        log_cmd("discover %s work=%s package=%s versions=%s allowDownload=%s visibility=%s" % (
            key, wid, work.get("packageName"), [v.get("semver") for v in versions],
            work.get("allowDownload"), work.get("visibility")))
    # 已知 seed 校验：AR-4 依赖多版本公开作品与独立预览作品。
    weekly_sems = {bare_semver(v.get("semver", "")) for v in ctx["weekly"]["versions"]}
    if not {"1.1.0", "1.2.0"} <= weekly_sems:
        raise SystemExit("BLOCKED: seed weekly-notes 缺少 1.1.0/1.2.0 多版本")
    ridge_sems = {bare_semver(v.get("semver", "")) for v in ctx["ridge"]["versions"]}
    if not {"1.2.0", "1.3.0"} <= ridge_sems:
        raise SystemExit("BLOCKED: seed ridge 缺少 1.2.0/1.3.0")
    return ctx


def bare_semver(s: str) -> str:
    return (s or "").strip().removeprefix("v")


def version_of(ctx_work: dict, semver: str) -> dict:
    for v in ctx_work["versions"]:
        if bare_semver(v.get("semver", "")) == semver:
            return v
    raise SystemExit("BLOCKED: 作品 %s 缺少版本 %s" % (ctx_work["id"], semver))


def dist_of(ctx_work: dict, semver: str) -> tuple[str, int]:
    v = version_of(ctx_work, semver)
    dist = v.get("dist") or {}
    return bare_sha(dist.get("sha256", "")), int(dist.get("size") or 0)


def pkg_path(ctx_work: dict, semver: str) -> str:
    work = ctx_work["work"]
    pkg = work.get("packageName") or ""
    owner, slug = pkg.lstrip("@").split("/", 1)
    return "/api/packages/%s/%s/%s" % (quote(owner), quote(slug), quote(semver))


def reg_path(ctx_work: dict, suffix: str = "") -> str:
    work = ctx_work["work"]
    owner, slug = (work.get("packageName") or "").lstrip("@").split("/", 1)
    base = "/api/registry/packages/%s/%s" % (quote(owner), quote(slug))
    return base + suffix


def works_file_path(ctx_work: dict, semver: str, file_path: str) -> str:
    v = version_of(ctx_work, semver)
    return "/api/works/%s/versions/%s/file?path=%s" % (
        ctx_work["id"], v["id"], quote(file_path))


def owner_cookie_header(api: "Api") -> dict[str, str]:
    if not api.cookies:
        return {}
    return {"Cookie": "; ".join("%s=%s" % (k, v) for k, v in api.cookies.items())}


def issue_ticket(api: Api, ctx_work: dict, semver: str, kind: str) -> str:
    v = version_of(ctx_work, semver)
    path = "/api/works/%s/versions/%s/%s-ticket" % (ctx_work["id"], v["id"], kind)
    resp = api.post(path, {}, tag="issue-%s-%s-%s" % (kind, ctx_work["id"], semver))
    if resp.status != 200:
        raise SystemExit("BLOCKED: 签发 %s 票据失败 %s %s" % (kind, resp.status, resp.err_code()))
    data = resp.json() or {}
    url = data.get("url") or ""
    token_path = urlsplit(url).path
    add_secret(token_path.rsplit("/", 1)[-1])
    return token_path


# ---------------------------------------------------------------------------
# A. 公开正例 + 缓存机制
# ---------------------------------------------------------------------------

def phase_public(ctx: dict) -> None:
    print("\n== A. 公开入口正例 / GET / HEAD / If-None-Match / 共享缓存 ==")
    wk = ctx["weekly"]
    d1_sha, d1_size = dist_of(wk, "1.1.0")
    d2_sha, d2_size = dist_of(wk, "1.2.0")
    origin_direct_dist = ORIGIN + pkg_path(wk, "1.1.0") + "/dist"

    # 先经 origin 直连确认平台原生响应头（缓存层不改变 origin 语义）。
    raw = perform("origin", pkg_path(wk, "1.1.0") + "/dist")
    _record("origin-pkg-dist-v1", "origin", "GET", pkg_path(wk, "1.1.0") + "/dist", raw)
    check("A-ORIGIN-DIST-CC60", expect_public(raw, DIST_TTL),
          "origin dist Cache-Control public,max-age=60,must-revalidate", raw.header("cache-control"))
    check("A-ORIGIN-DIST-ETAG", bare_sha(raw.header("etag")) == d1_sha,
          "ETag 与 dist_sha256 一致", raw.header("etag"))
    check("A-ORIGIN-DIST-SHA", sha256_hex(raw.body) == d1_sha and len(raw.body) == d1_size,
          "bytes sha/size = dist %s/%d" % (d1_sha[:16], d1_size),
          "%s/%d" % (sha256_hex(raw.body)[:16], len(raw.body)))

    # TLS 入口：MISS → HIT。
    path = pkg_path(wk, "1.1.0") + "/dist"
    r1 = get("tls", path, "tls-pkg-dist-v1-1")
    WARM[path] = time.monotonic()
    expect_status("A-PKG-DIST-V1-200", r1, 200)
    check("A-PKG-DIST-V1-CC60", expect_public(r1, DIST_TTL),
          "public, max-age=60, must-revalidate", r1.header("cache-control"))
    check("A-PKG-DIST-V1-ETAG", bare_sha(r1.header("etag")) == d1_sha,
          "ETag=dist sha", r1.header("etag"))
    check("A-PKG-DIST-V1-SHA", sha256_hex(r1.body) == d1_sha and len(r1.body) == d1_size,
          "bytes sha/size = %s/%d" % (d1_sha[:16], d1_size),
          "%s/%d" % (sha256_hex(r1.body)[:16], len(r1.body)))
    check("A-PKG-DIST-V1-MISS", r1.cache == "MISS", "首次匿名 GET 回源 MISS", "cache=%s" % (r1.cache or "-"))

    r2 = get("tls", path, "tls-pkg-dist-v1-2")
    check("A-PKG-DIST-V1-HIT", r2.cache == "HIT" and sha256_hex(r2.body) == d1_sha,
          "第二次匿名 GET 命中共享缓存且字节一致", "cache=%s sha=%s" % (r2.cache, sha256_hex(r2.body)[:16]))

    r_head = get("tls", path, "tls-pkg-dist-v1-head", method="HEAD")
    check("A-PKG-DIST-V1-HEAD-200", r_head.status == 200 and r_head.body == b"",
          "HEAD 200 且无响应体", "status=%d body=%d" % (r_head.status, len(r_head.body)))
    check("A-PKG-DIST-V1-HEAD-LEN", r_head.header("content-length") == str(d1_size),
          "HEAD Content-Length=%d" % d1_size, r_head.header("content-length"))
    note("A-PKG-DIST-V1-HEAD-CACHE",
         "HEAD cache=%s（nginx 缓存键含请求方法，HEAD 不复用 GET 条目；因此治理拒绝后 HEAD 立即回源，见 D/E）"
         % (r_head.cache or "-"))

    etag = r1.header("etag")
    r_inm = get("tls", path, "tls-pkg-dist-v1-inm", headers={"If-None-Match": etag})
    check("A-PKG-DIST-V1-INM-304", r_inm.status == 304 and r_inm.body == b""
          and expect_public(r_inm, DIST_TTL) and r_inm.cache in ("HIT", "REVALIDATED"),
          "If-None-Match 命中缓存条目 → 304 + public 头",
          "status=%d cache=%s cc=%s" % (r_inm.status, r_inm.cache, r_inm.header("cache-control")))

    # 包 dist v2（多版本）。
    path2 = pkg_path(wk, "1.2.0") + "/dist"
    a = get("tls", path2, "tls-pkg-dist-v2-1")
    WARM[path2] = time.monotonic()
    b = get("tls", path2, "tls-pkg-dist-v2-2")
    check("A-PKG-DIST-V2-200-HIT", a.status == 200 and b.cache == "HIT"
          and sha256_hex(b.body) == d2_sha and expect_public(b, DIST_TTL),
          "v1.2.0 dist 200→HIT 且字节/CC 正确",
          "status=%d cache=%s cc=%s" % (b.status, b.cache, b.header("cache-control")))

    # Registry packument / manifest / dist / file。
    rp1 = get("tls", reg_path(wk), "tls-reg-packument-1")
    WARM[reg_path(wk)] = time.monotonic()
    rp2 = get("tls", reg_path(wk), "tls-reg-packument-2")
    expect_status("A-REG-PACKUMENT-200", rp1, 200)
    check("A-REG-PACKUMENT-CC30", expect_public(rp1, META_TTL),
          "public, max-age=30, must-revalidate", rp1.header("cache-control"))
    check("A-REG-PACKUMENT-ETAG", bool(rp1.header("etag")), "ETag 存在", rp1.header("etag"))
    check("A-REG-PACKUMENT-PROTO", rp1.header("x-yaji-protocol") == "1",
          "X-Yaji-Protocol: 1", rp1.header("x-yaji-protocol"))
    check("A-REG-PACKUMENT-HIT", rp2.cache == "HIT", "第二次匿名 GET HIT", "cache=%s" % rp2.cache)
    pack = rp1.json() or {}
    check("A-REG-PACKUMENT-DIST-TAGS", (pack.get("distTags") or {}).get("latest") == "1.2.0",
          "distTags.latest=1.2.0", json.dumps(pack.get("distTags")))

    latest_path = reg_path(wk, "/latest")
    rl1 = get("tls", latest_path, "tls-reg-manifest-latest-1")
    WARM[latest_path] = time.monotonic()
    rl2 = get("tls", latest_path, "tls-reg-manifest-latest-2")
    check("A-REG-MANIFEST-LATEST-200-HIT", rl1.status == 200 and rl2.cache == "HIT"
          and expect_public(rl1, META_TTL),
          "latest manifest 200 + HIT + public30",
          "status=%d cache=%s cc=%s" % (rl1.status, rl2.cache, rl1.header("cache-control")))
    m = rl1.json() or {}
    check("A-REG-MANIFEST-LATEST-VERSION", m.get("version") == "1.2.0"
          and m.get("schema") == "yaji/package-manifest/v1",
          "latest manifest version=1.2.0 schema=v1",
          "version=%s schema=%s" % (m.get("version"), m.get("schema")))
    mfiles = {f.get("path"): f for f in (m.get("files") or [])}
    skill_sha = bare_sha((mfiles.get("SKILL.md") or {}).get("sha256", ""))
    check("A-REG-MANIFEST-FILES", "SKILL.md" in mfiles and bool(skill_sha),
          "manifest 含 SKILL.md 及 sha256", "files=%s" % sorted(mfiles))

    mp = reg_path(wk, "/1.1.0")
    rm1 = get("tls", mp, "tls-reg-manifest-v1-1")
    WARM[mp] = time.monotonic()
    rm2 = get("tls", mp, "tls-reg-manifest-v1-2")
    expect_status("A-REG-MANIFEST-V1-200", rm1, 200)
    check("A-REG-MANIFEST-V1-HIT", rm2.cache == "HIT" and expect_public(rm1, META_TTL),
          "精确版 manifest 200→HIT + public30", "cache=%s cc=%s" % (rm2.cache, rm1.header("cache-control")))
    mv1 = rm1.json() or {}
    check("A-REG-MANIFEST-V1-DIST", bare_sha((mv1.get("dist") or {}).get("sha256", "")) == d1_sha,
          "manifest dist.sha256 与版本 dist 一致", (mv1.get("dist") or {}).get("sha256"))
    v1_files = {f.get("path"): f for f in (mv1.get("files") or [])}
    v1_skill_sha = bare_sha((v1_files.get("SKILL.md") or {}).get("sha256", ""))
    check("A-REG-MANIFEST-V1-FILES", bool(v1_skill_sha),
          "v1.1.0 manifest 含 SKILL.md sha256", "files=%s" % sorted(v1_files))
    rmi = get("tls", mp, "tls-reg-manifest-v1-inm", headers={"If-None-Match": rm1.header("etag")})
    check("A-REG-MANIFEST-V1-INM-304", rmi.status == 304 and rmi.body == b""
          and expect_public(rmi, META_TTL) and rmi.cache in ("HIT", "REVALIDATED"),
          "缓存条目条件请求 → 304 + public 头",
          "status=%d cache=%s" % (rmi.status, rmi.cache))
    rmo = perform("origin", mp, headers={"If-None-Match": rm1.header("etag")})
    _record("origin-reg-manifest-v1-inm", "origin", "GET", mp, rmo)
    check("A-ORIGIN-MANIFEST-INM-304", rmo.status == 304 and expect_public(rmo, META_TTL),
          "origin 先过策略再 304（Registry 契约）",
          "status=%d cc=%s" % (rmo.status, rmo.header("cache-control")))

    rdp = reg_path(wk, "/1.1.0/dist")
    rd1 = get("tls", rdp, "tls-reg-dist-v1-1")
    WARM[rdp] = time.monotonic()
    rd2 = get("tls", rdp, "tls-reg-dist-v1-2")
    check("A-REG-DIST-V1-200-HIT", rd1.status == 200 and rd2.cache == "HIT"
          and sha256_hex(rd1.body) == d1_sha and expect_public(rd1, META_TTL),
          "Registry dist 200→HIT，字节=dist sha，public30",
          "status=%d cache=%s sha=%s" % (rd1.status, rd2.cache, sha256_hex(rd1.body)[:16]))

    rfp = reg_path(wk, "/1.1.0/files/SKILL.md")
    rf1 = get("tls", rfp, "tls-reg-file-1")
    WARM[rfp] = time.monotonic()
    rf2 = get("tls", rfp, "tls-reg-file-2")
    check("A-REG-FILE-200-HIT", rf1.status == 200 and rf2.cache == "HIT"
          and sha256_hex(rf1.body) == v1_skill_sha and expect_public(rf1, META_TTL),
          "Registry 文件 200→HIT，字节=v1.1.0 manifest 文件 sha，public30",
          "status=%d cache=%s sha=%s" % (rf1.status, rf2.cache, sha256_hex(rf1.body)[:16]))
    check("A-REG-FILE-HEADERS", "attachment" in rf1.header("content-disposition")
          and "nosniff" in rf1.header("x-content-type-options")
          and "sandbox" in rf1.header("content-security-policy"),
          "附件下载 + nosniff + CSP sandbox", "cd=%s csp=%s" % (
              rf1.header("content-disposition")[:60], rf1.header("content-security-policy")[:40]))
    rf_head = get("tls", rfp, "tls-reg-file-head", method="HEAD")
    check("A-REG-FILE-HEAD", rf_head.status == 200 and rf_head.body == b""
          and "attachment" in rf_head.header("content-disposition"),
          "HEAD 200 无响应体且表示头一致",
          "status=%d body=%d" % (rf_head.status, len(rf_head.body)))

    # works 文件正文（匿名公开）。
    wfp = works_file_path(wk, "1.1.0", "SKILL.md")
    wf1 = get("tls", wfp, "tls-works-file-1")
    WARM[wfp.split("?")[0]] = time.monotonic()
    wf2 = get("tls", wfp, "tls-works-file-2")
    wf = wf1.json() or {}
    check("A-WORKS-FILE-200-HIT", wf1.status == 200 and wf2.cache == "HIT"
          and wf.get("sha256", "").endswith(v1_skill_sha) and expect_public(wf1, META_TTL),
          "works 文件正文 200→HIT，sha 与 v1.1.0 manifest 一致，public30",
          "status=%d cache=%s sha=%s cc=%s" % (wf1.status, wf2.cache, str(wf.get("sha256"))[:20],
                                              wf1.header("cache-control")))
    wf_head = get("tls", wfp, "tls-works-file-head", method="HEAD")
    check("A-WORKS-FILE-HEAD", wf_head.status == 200 and wf_head.body == b"",
          "HEAD 200 无响应体", "status=%d body=%d" % (wf_head.status, len(wf_head.body)))

    # 下载票据兑换（capability URL + 同会话绑定）。
    ctx["ticket_v1"] = issue_ticket(ctx["linjian"], wk, "1.1.0", "download")
    ctx["ticket_v2"] = issue_ticket(ctx["linjian"], wk, "1.2.0", "download")
    tr1 = ctx["linjian"].request("GET", ctx["ticket_v1"], tag="tls-ticket-v1-exchange", save_body=False)
    tr2 = ctx["linjian"].request("GET", ctx["ticket_v1"], tag="tls-ticket-v1-repeat", save_body=False)
    check("A-TICKET-V1-EXCHANGE", tr1.status == 200 and sha256_hex(tr1.body) == d1_sha
          and expect_private_no_store(tr1),
          "票据兑换 200，字节=dist sha，private,no-store",
          "status=%d sha=%s cc=%s" % (tr1.status, sha256_hex(tr1.body)[:16], tr1.header("cache-control")))
    check("A-TICKET-V1-NOT-CACHED", tr1.cache in ("off", "") and tr2.cache == tr1.cache,
          "票据路由共享缓存关闭（cache=off，重复请求不命中）",
          "cache1=%s cache2=%s" % (tr1.cache or "-", tr2.cache or "-"))
    note("A-TICKET-V1-NO-304", "票据兑换响应不含 ETag/304 语义（capability 每次重新校验与读字节）")

    # 独立 origin 预览（ridge v1.2.0 index.html）。
    rg = ctx["ridge"]
    ctx["preview_path"] = issue_ticket(ctx["mingjing"], rg, "1.2.0", "preview")
    pv1 = get("preview", ctx["preview_path"], "tls-preview-1")
    pv2 = get("preview", ctx["preview_path"], "tls-preview-2")
    check("A-PREVIEW-200", pv1.status == 200 and b"RIDGE 1.2.0" in pv1.body,
          "独立 origin 预览 200（内容为 ridge v1.2.0）",
          "status=%d body=%d" % (pv1.status, len(pv1.body)))
    check("A-PREVIEW-PRIVATE-NOSTORE", expect_private_no_store(pv1),
          "预览 capability 响应 private,no-store", pv1.header("cache-control"))
    check("A-PREVIEW-NO-CACHE", pv1.cache in ("off", "") and pv2.cache == pv1.cache,
          "预览 origin 共享缓存关闭，重复请求不命中",
          "cache1=%s cache2=%s" % (pv1.cache or "-", pv2.cache or "-"))
    note("A-PREVIEW-NO-304",
         "预览响应无 ETag/304；If-None-Match 不改变表示（capability + no-store）")


# ---------------------------------------------------------------------------
# B. 基线拒绝（未变更治理态）+ C. 凭证隔离
# ---------------------------------------------------------------------------

def phase_baseline_denials(ctx: dict) -> None:
    print("\n== B. 基线拒绝（私有/下架/撤回/预发布）与缓存负控 ==")
    private = ctx["private"]
    pkg = pkg_path(private, "1.0.0")
    r = get("tls", pkg + "/dist", "tls-private-dist")
    check("B-PRIVATE-DIST-404",
          r.status == 404 and expect_private_no_store(r),
          "私有作品 package dist 404 + private,no-store",
          "status=%d cc=%s" % (r.status, r.header("cache-control")))
    r2 = get("tls", pkg + "/dist", "tls-private-dist-repeat")
    check("B-PRIVATE-DIST-NOT-CACHED", r2.cache != "HIT",
          "私有拒绝不进入共享缓存（重复请求不 HIT）", "cache=%s" % (r2.cache or "-"))
    rp = get("tls", reg_path(private), "tls-private-packument")
    check("B-PRIVATE-PACKUMENT-404", rp.status == 404 and expect_private_no_store(rp),
          "私有作品 Registry packument 404 + private,no-store",
          "status=%d cc=%s" % (rp.status, rp.header("cache-control")))
    rwf = get("tls", works_file_path(private, "1.0.0", "SKILL.md"), "tls-private-works-file")
    check("B-PRIVATE-WORKS-FILE-404-ANON", rwf.status == 404 and expect_private_no_store(rwf),
          "匿名读私有作品文件正文 404 + private,no-store",
          "status=%d cc=%s" % (rwf.status, rwf.header("cache-control")))

    # 特权(owner)读私有字节：必须拒绝且不得被共享缓存复用。
    add_secret(ctx["linjian"].cookies.get("yaji_session", ""))
    owner_headers = {"Cookie": "; ".join("%s=%s" % (k, v) for k, v in ctx["linjian"].cookies.items())}
    ro = perform("tls", works_file_path(private, "1.0.0", "SKILL.md"), headers=owner_headers)
    _record("tls-private-works-file-owner", "tls", "GET",
            works_file_path(private, "1.0.0", "SKILL.md"), ro)
    check("B-PRIVATE-OWNER-BYTES-403", ro.status == 403 and ro.err_code() == "download_disabled"
          and expect_private_no_store(ro) and ro.cache in ("BYPASS", "MISS"),
          "owner 读私有作品字节 403 download_disabled + private,no-store + 缓存 BYPASS",
          "status=%d code=%s cc=%s cache=%s" % (ro.status, ro.err_code(), ro.header("cache-control"), ro.cache))
    rafter = get("tls", works_file_path(private, "1.0.0", "SKILL.md"), "tls-private-works-file-after-owner")
    check("B-PRIVATE-NO-CROSS-IDENTITY-REUSE", rafter.status == 404
          and rafter.cache != "HIT" and rafter.err_code() != ro.err_code(),
          "owner 响应未污染匿名共享缓存（匿名仍 404、不命中 owner 的拒绝表示）",
          "status=%d cache=%s code=%s ownerCode=%s" % (
              rafter.status, rafter.cache, rafter.err_code(), ro.err_code()))

    # 已下架作品：全部入口 410（实例配置 410），且不得 304/公共缓存。
    td = ctx["takedown"]
    td_paths = [
        ("takedown-pkg-dist", pkg_path(td, "1.0.0") + "/dist"),
        ("takedown-reg-packument", reg_path(td)),
        ("takedown-reg-manifest", reg_path(td, "/1.0.0")),
        ("takedown-reg-dist", reg_path(td, "/1.0.0/dist")),
        ("takedown-reg-file", reg_path(td, "/1.0.0/files/index.html")),
        ("takedown-works-file", works_file_path(td, "1.0.0", "index.html")),
    ]
    for tag, path in td_paths:
        rr = get("tls", path, "tls-" + tag)
        check("B-TAKEDOWN-%s-410" % tag.upper().replace("TAKEDOWN-", ""), rr.status == 410
              and expect_private_no_store(rr) and "public" not in rr.header("cache-control"),
              "下架入口 410 + private,no-store（无公共缓存头）",
              "status=%d cc=%s code=%s" % (rr.status, rr.header("cache-control"), rr.err_code()))
        rcond = get("tls", path, "tls-" + tag + "-inm",
                    headers={"If-None-Match": '"deadbeef"'})
        check("B-TAKEDOWN-%s-INM-NOT-304" % tag.upper().replace("TAKEDOWN-", ""), rcond.status == 410,
              "带 If-None-Match 的拒绝响应仍 410（不得 304）",
              "status=%d cache=%s" % (rcond.status, rcond.cache))

    # 已撤回版本：404 version_not_found；works packument 仍公开（可被发现）。
    nv = ctx["noversion"]
    rr = get("tls", reg_path(nv, "/1.0.0"), "tls-withdrawn-manifest")
    check("B-WITHDRAWN-MANIFEST-404", rr.status == 404 and rr.err_code() == "version_not_found"
          and expect_private_no_store(rr),
          "已撤回版本 manifest 404 version_not_found + private,no-store",
          "status=%d code=%s cc=%s" % (rr.status, rr.err_code(), rr.header("cache-control")))
    rd = get("tls", pkg_path(nv, "1.0.0") + "/dist", "tls-withdrawn-dist")
    check("B-WITHDRAWN-DIST-404", rd.status == 404, "已撤回版本 dist 404",
          "status=%d code=%s" % (rd.status, rd.err_code()))
    rpk = get("tls", reg_path(nv), "tls-withdrawn-packument")
    ok_pack = ((rpk.status == 200 and expect_public(rpk, META_TTL))
               or (rpk.status == 404 and expect_private_no_store(rpk)))
    check("B-WITHDRAWN-PACKUMENT-POLICY", ok_pack,
          "无可用版本作品元数据按当前策略表达（200 public30 或 404 private,no-store），不得公共缓存拒绝",
          "status=%d cc=%s" % (rpk.status, rpk.header("cache-control")))

    # 归档公开作品仍可分发。
    ar = ctx["archived"]
    ra = get("tls", pkg_path(ar, "1.0.0") + "/dist", "tls-archived-dist")
    check("B-ARCHIVED-DIST-200", ra.status == 200 and expect_public(ra, DIST_TTL),
          "公开归档作品仍可分发（dist 200 public60）",
          "status=%d cc=%s" % (ra.status, ra.header("cache-control")))

    # C. 凭证/特权结果不经共享缓存。
    print("\n== C. 凭证/特权结果与共享缓存隔离 ==")
    wk = ctx["weekly"]
    path = pkg_path(wk, "1.1.0") + "/dist"
    d1_sha, _ = dist_of(wk, "1.1.0")
    before = get("tls", path, "tls-cred-anon-before")
    _ = before
    cred = perform("tls", path, headers={"Cookie": owner_headers["Cookie"]})
    _record("tls-cred-with-cookie", "tls", "GET", path, cred)
    check("C-CREDENTIAL-BYPASS", cred.status == 200 and cred.cache in ("BYPASS", "MISS"),
          "带 Cookie 的公开 dist 请求绕过共享缓存（BYPASS）",
          "status=%d cache=%s" % (cred.status, cred.cache))
    after = get("tls", path, "tls-cred-anon-after")
    check("C-CREDENTIAL-NO-POISON", after.cache == "HIT" and sha256_hex(after.body) == d1_sha,
          "凭证请求不改变匿名缓存条目（仍 HIT 原字节）",
          "cache=%s sha=%s" % (after.cache, sha256_hex(after.body)[:16]))
    # 登录/认证路由不得被缓存。
    rs = get("tls", "/api/auth/session", "tls-auth-session")
    check("C-AUTH-NOT-CACHED", rs.cache in ("off", "") and expect_private_no_store(rs),
          "认证路由 cache=off 且 no-store", "cache=%s cc=%s" % (rs.cache or "-", rs.header("cache-control")))


# ---------------------------------------------------------------------------
# D. 关下载（多版本）+ TTL/拒绝/恢复
# ---------------------------------------------------------------------------

def phase_download_disabled(ctx: dict) -> None:
    print("\n== D. 关下载（多版本）：TTL 窗口、到期重验、拒绝不回退、恢复 ==")
    wk = ctx["weekly"]
    api = ctx["linjian"]
    r = api.patch("/api/works/%s" % wk["id"], {"allowDownload": False}, "patch-allow-download-false")
    expect_status("D-PATCH-ALLOW-FALSE", r, 200)
    d1_sha, d1_size = dist_of(wk, "1.1.0")
    d2_sha, _ = dist_of(wk, "1.2.0")

    # origin 直连：策略立即拒绝，且带旧 ETag 的条件请求不得 304。
    for sem, tag, sha in (("1.1.0", "D-ORIGIN-DIST-V1-403", d1_sha),
                          ("1.2.0", "D-ORIGIN-DIST-V2-403", d2_sha)):
        rr = perform("origin", pkg_path(wk, sem) + "/dist")
        _record("origin-" + tag.lower(), "origin", "GET", pkg_path(wk, sem) + "/dist", rr)
        check(tag, rr.status == 403 and rr.err_code() == "download_disabled"
              and expect_private_no_store(rr) and sha256_hex(rr.body) != sha,
              "origin dist 403 download_disabled + private,no-store（无旧字节）",
              "status=%d code=%s cc=%s" % (rr.status, rr.err_code(), rr.header("cache-control")))
        cond = perform("origin", pkg_path(wk, sem) + "/dist",
                       headers={"If-None-Match": '"sha256:%s"' % sha})
        _record("origin-" + tag.lower() + "-inm", "origin", "GET",
                pkg_path(wk, sem) + "/dist", cond)
        check(tag.replace("403", "INM-NOT-304"), cond.status == 403,
              "旧 ETag 条件请求在关下载后仍 403（不得错误 304）",
              "status=%d code=%s" % (cond.status, cond.err_code()))
    for path, tag in ((reg_path(wk, "/1.1.0"), "D-ORIGIN-REG-MANIFEST-403"),
                      (reg_path(wk, "/1.1.0/dist"), "D-ORIGIN-REG-DIST-403"),
                      (reg_path(wk, "/1.1.0/files/SKILL.md"), "D-ORIGIN-REG-FILE-403")):
        rr = perform("origin", path)
        _record("origin-" + tag.lower(), "origin", "GET", path, rr)
        check(tag, rr.status == 403 and rr.err_code() == "download_disabled"
              and expect_private_no_store(rr),
              "origin Registry 字节入口 403 download_disabled + private,no-store",
              "status=%d code=%s" % (rr.status, rr.err_code()))
    wfp = works_file_path(wk, "1.1.0", "SKILL.md")
    rr = perform("origin", wfp)
    _record("origin-d-works-file", "origin", "GET", wfp, rr)
    check("D-ORIGIN-WORKS-FILE-403", rr.status == 403 and rr.err_code() == "download_disabled",
          "origin works 文件正文 403 download_disabled",
          "status=%d code=%s" % (rr.status, rr.err_code()))
    tk = ctx["linjian"].request("GET", ctx["ticket_v1"], tag="tls-d-ticket-v1", save_body=False)
    check("D-ORIGIN-TICKET-403", tk.status == 403 and tk.err_code() == "download_disabled"
          and sha256_hex(tk.body) != d1_sha,
          "旧下载票据在关下载后停止兑换（403，不出旧字节）",
          "status=%d code=%s" % (tk.status, tk.err_code()))
    pk = get("tls", reg_path(wk), "tls-d-packument")
    check("D-PACKUMENT-STILL-PUBLIC", pk.status == 200 and expect_public(pk, META_TTL),
          "关下载不等于撤包：packument 仍 200 public30",
          "status=%d cc=%s" % (pk.status, pk.header("cache-control")))

    # TTL 内：共享缓存可能仍给旧字节（可度量窗口）；HEAD 因独立键立即回源。
    path = pkg_path(wk, "1.1.0") + "/dist"
    within = get("tls", path, "tls-d-dist-v1-within-ttl")
    if within.status == 200:
        check("D-WITHIN-TTL-WINDOW-DOCUMENTED", within.cache in ("HIT", "EXPIRED", "REVALIDATED"),
              "TTL 内共享缓存可继续提供旧公开字节（有限窗口，记录不视为通过撤销 SLA）",
              "status=200 cache=%s sha=%s" % (within.cache, sha256_hex(within.body)[:16]))
    else:
        note("D-WITHIN-TTL-WINDOW-DOCUMENTED",
             "TTL 内缓存未命中旧条目（status=%d cache=%s），窗口已过期，直接进入拒绝断言"
             % (within.status, within.cache))
    head = get("tls", path, "tls-d-dist-v1-head", method="HEAD")
    note("D-HEAD-CACHED-WINDOW",
         "HEAD 与 GET 使用不同缓存键；先前 HEAD 已缓存的 200 在 TTL 内仍可能返回（status=%d cache=%s，"
         "与 GET 同属有限窗口）；未缓存的 HEAD 立即回源拒绝" % (head.status, head.cache))
    head_fresh = get("tls", pkg_path(wk, "1.2.0") + "/dist", "tls-d-head-v2-never-head", method="HEAD")
    check("D-HEAD-FRESH-NOT-CACHED-DENIED", head_fresh.status == 403,
          "从未 HEAD 过的分发路径在关下载后立即 403（HEAD 回源按当前策略）",
          "status=%d cache=%s" % (head_fresh.status, head_fresh.cache))

    wait_until_expiry("DOWNLOAD-DISABLED", [path, pkg_path(wk, "1.2.0") + "/dist",
                                            reg_path(wk, "/1.1.0"), reg_path(wk, "/1.1.0/dist"),
                                            reg_path(wk, "/1.1.0/files/SKILL.md"),
                                            wfp.split("?")[0]], DIST_TTL)

    after_paths = [
        ("D-POST-TTL-DIST-V1-403", pkg_path(wk, "1.1.0") + "/dist"),
        ("D-POST-TTL-DIST-V2-403", pkg_path(wk, "1.2.0") + "/dist"),
        ("D-POST-TTL-REG-MANIFEST-403", reg_path(wk, "/1.1.0")),
        ("D-POST-TTL-REG-DIST-403", reg_path(wk, "/1.1.0/dist")),
        ("D-POST-TTL-REG-FILE-403", reg_path(wk, "/1.1.0/files/SKILL.md")),
        ("D-POST-TTL-WORKS-FILE-403", wfp),
    ]
    for tag, p in after_paths:
        rr = get("tls", p, "tls-" + tag.lower())
        ok = (rr.status == 403 and rr.err_code() == "download_disabled"
              and expect_private_no_store(rr) and "public" not in rr.header("cache-control")
              and not rr.header("x-yaji-stale") and sha256_hex(rr.body) not in (d1_sha, d2_sha))
        check(tag, ok, "TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale",
              "status=%d cache=%s code=%s cc=%s stale=%s" % (
                  rr.status, rr.cache, rr.err_code(), rr.header("cache-control"),
                  rr.header("x-yaji-stale") or "-"))
    cond = get("tls", pkg_path(wk, "1.1.0") + "/dist", "tls-d-dist-v1-inm-after",
               headers={"If-None-Match": '"sha256:%s"' % d1_sha})
    check("D-POST-TTL-INM-NOT-304", cond.status == 403,
          "缓存到期后的条件请求不得由旧条目返回 304",
          "status=%d cache=%s" % (cond.status, cond.cache))
    repeat = get("tls", pkg_path(wk, "1.1.0") + "/dist", "tls-d-dist-v1-repeat")
    check("D-NO-STALE-FALLBACK", repeat.status == 403,
          "拒绝后重复请求仍 403（缓存不回退旧字节）",
          "status=%d cache=%s" % (repeat.status, repeat.cache))

    # 恢复：只有权威允许结果恢复字节（重新打开下载）。
    r = api.patch("/api/works/%s" % wk["id"], {"allowDownload": True}, "patch-allow-download-true")
    expect_status("D-RECOVERY-PATCH", r, 200)
    od = perform("origin", pkg_path(wk, "1.1.0") + "/dist")
    _record("origin-recovery-dist-v1", "origin", "GET", pkg_path(wk, "1.1.0") + "/dist", od)
    check("D-RECOVERY-ORIGIN-200", od.status == 200 and sha256_hex(od.body) == d1_sha,
          "恢复后 origin 权威 200 + 精确版字节", "status=%d sha=%s" % (od.status, sha256_hex(od.body)[:16]))
    t = get("tls", pkg_path(wk, "1.1.0") + "/dist", "tls-d-recovery-dist")
    t2 = get("tls", pkg_path(wk, "1.1.0") + "/dist", "tls-d-recovery-dist-2")
    WARM[pkg_path(wk, "1.1.0") + "/dist"] = time.monotonic()
    check("D-RECOVERY-CACHE-200", t.status == 200 and sha256_hex(t.body) == d1_sha
          and t2.cache == "HIT" and expect_public(t, DIST_TTL),
          "恢复后缓存重新取权威 200 且字节一致（REVALIDATED/MISS→HIT）",
          "status=%d cache=%s->%s sha=%s" % (t.status, t.cache, t2.cache, sha256_hex(t.body)[:16]))
    for tag, p in (("D-RECOVERY-MANIFEST", reg_path(wk, "/1.1.0")),
                   ("D-RECOVERY-REG-DIST", reg_path(wk, "/1.1.0/dist")),
                   ("D-RECOVERY-WORKS-FILE", wfp)):
        rr = get("tls", p, "tls-" + tag.lower())
        check(tag, rr.status == 200, "恢复后入口 200", "status=%d cache=%s" % (rr.status, rr.cache))
    tk2 = ctx["linjian"].request("GET", ctx["ticket_v1"], tag="tls-d-ticket-v1-recovery", save_body=False)
    check("D-RECOVERY-TICKET", tk2.status == 200 and sha256_hex(tk2.body) == d1_sha,
          "恢复下载后旧票据按当前权威策略可再次兑换（未被治理撤销）",
          "status=%d sha=%s" % (tk2.status, sha256_hex(tk2.body)[:16]))
    # 未恢复的拒绝不得被批量恢复。
    td = get("tls", pkg_path(ctx["takedown"], "1.0.0") + "/dist", "tls-d-takedown-still-410")
    check("D-RECOVERY-NO-BLANKET", td.status == 410,
          "恢复单个作品不复活下架作品（仍 410）", "status=%d" % td.status)


# ---------------------------------------------------------------------------
# E. 单版隔离 + 标签指针 + 恢复
# ---------------------------------------------------------------------------

def phase_quarantine(ctx: dict) -> None:
    print("\n== E. 单版隔离/恢复 + latest 标签指针 + 旧票据撤销 ==")
    wk = ctx["weekly"]
    admin = ctx["admin"]
    v2 = version_of(wk, "1.2.0")
    d1_sha, _ = dist_of(wk, "1.1.0")
    d2_sha, _ = dist_of(wk, "1.2.0")
    path_v2 = pkg_path(wk, "1.2.0") + "/dist"
    rr = admin.post("/api/admin/works/%s/versions/%s/takedown" % (wk["id"], v2["id"]),
                    {"category": "other", "internalReason": "AR-4 隔离语义隔离测试（合成数据）"},
                    "admin-quarantine-v2")
    expect_status("E-QUARANTINE-ADMIN", rr, 200)
    action_id = (rr.json() or {}).get("actionId") or ""
    add_secret(action_id)
    get("tls", reg_path(wk, "/1.2.0"), "tls-e-manifest-v2")
    rd = get("tls", path_v2, "tls-e-dist-v2")
    check("E-Q-DIST-V2-404", rd.status == 404 and rd.err_code() in ("version_not_found",),
          "隔离版本 dist 匿名 404 version_not_found",
          "status=%d code=%s cache=%s" % (rd.status, rd.err_code(), rd.cache))
    check("E-Q-DENIAL-PRIVATE-NOSTORE", expect_private_no_store(rd),
          "隔离版本拒绝响应必须 private,no-store（不得公共缓存）",
          "cc=%s cache=%s" % (rd.header("cache-control"), rd.cache))
    rd_repeat = get("tls", path_v2, "tls-e-dist-v2-repeat")
    check("E-Q-DENIAL-NOT-CACHED", rd_repeat.status == 404 and rd_repeat.cache != "HIT",
          "隔离版本拒绝响应不得进入共享缓存（重复请求不 HIT）",
          "status=%d cache=%s" % (rd_repeat.status, rd_repeat.cache))
    rdm = get("tls", reg_path(wk, "/1.2.0"), "tls-e-manifest-v2-again")
    check("E-Q-MANIFEST-V2-404", rdm.status == 404, "隔离版本 manifest 404",
          "status=%d code=%s" % (rdm.status, rdm.err_code()))
    rv1 = get("tls", pkg_path(wk, "1.1.0") + "/dist", "tls-e-dist-v1-still")
    check("E-Q-OTHER-VERSION-200", rv1.status == 200 and sha256_hex(rv1.body) == d1_sha,
          "同作品其他版本不受单版隔离影响（v1.1.0 200）",
          "status=%d sha=%s" % (rv1.status, sha256_hex(rv1.body)[:16]))
    qt = ctx["linjian"].request("GET", ctx["ticket_v2"], tag="tls-e-ticket-v2", save_body=False)
    check("E-Q-OLD-TICKET-REVOKED", qt.status in (404, 409),
          "隔离撤销该版本旧下载票据（404/409）",
          "status=%d code=%s" % (qt.status, qt.err_code()))
    # 标签指针：latest 立即回退到 v1.1.0（origin 权威）。
    latest = perform("origin", reg_path(wk, "/latest"))
    _record("origin-e-latest", "origin", "GET", reg_path(wk, "/latest"), latest)
    lm = latest.json() or {}
    check("E-Q-LATEST-POINTER", latest.status == 200 and lm.get("version") == "1.1.0",
          "隔离 latest 版本后 latest 指针回退到 1.1.0（不悬空、不回退旧字节）",
          "status=%d version=%s" % (latest.status, lm.get("version")))
    tl = get("tls", reg_path(wk, "/latest"), "tls-e-latest")
    tlm = tl.json() or {}
    check("E-Q-LATEST-CACHE", tl.status == 200 and tlm.get("version") == "1.1.0",
          "TLS 缓存入口 latest 也返回 1.1.0（到期后不返回隔离版）",
          "status=%d cache=%s version=%s" % (tl.status, tl.cache, tlm.get("version")))
    # 恢复版本。
    rr = admin.post("/api/admin/works/%s/versions/%s/restore" % (wk["id"], v2["id"]),
                    {"actionId": action_id, "internalReason": "AR-4 恢复语义测试"},
                    "admin-restore-v2")
    expect_status("E-RESTORE-ADMIN", rr, 200)
    # origin 权威恢复（直接回源）。
    o2 = perform("origin", path_v2)
    _record("origin-e-restored", "origin", "GET", path_v2, o2)
    check("E-RESTORE-ORIGIN-200", o2.status == 200 and sha256_hex(o2.body) == d2_sha,
          "恢复版本后 origin 权威 200 + 原字节",
          "status=%d sha=%s" % (o2.status, sha256_hex(o2.body)[:16]))
    # 带 Cookie 的请求 BYPASS 共享缓存，应取到恢复后的权威字节。
    byp = perform("tls", path_v2, headers=owner_cookie_header(ctx["linjian"]))
    _record("tls-e-restored-bypass", "tls", "GET", path_v2, byp)
    check("E-RESTORE-BYPASS-200", byp.status == 200 and sha256_hex(byp.body) == d2_sha,
          "恢复后 bypass 请求取到 200 + 原字节", "status=%d cache=%s" % (byp.status, byp.cache))
    # 匿名共享缓存：若此前错误响应被公共缓存，会继续返回旧 404 → 记为产品缺陷。
    r2 = get("tls", path_v2, "tls-e-dist-v2-restored")
    WARM[path_v2] = time.monotonic()
    check("E-RESTORE-CACHE-NOT-STALE", r2.status == 200 and sha256_hex(r2.body) == d2_sha,
          "恢复后匿名共享缓存取到权威 200 + 原字节（旧拒绝未进入公共缓存）",
          "status=%d cache=%s cc=%s" % (r2.status, r2.cache, r2.header("cache-control")))
    note("E-RESTORE-WINDOW",
         "隔离期错误响应被共享缓存后的自愈窗口：即使版本恢复，旧 404 最多持续 origin 声明 max-age=30s；"
         "本断言在恢复后立即取证。")
    latest2 = perform("origin", reg_path(wk, "/latest"))
    _record("origin-e-latest-restored", "origin", "GET", reg_path(wk, "/latest"), latest2)
    lm2 = latest2.json() or {}
    check("E-RESTORE-LATEST", lm2.get("version") == "1.2.0",
          "恢复后 latest 指针回到 1.2.0", "version=%s" % lm2.get("version"))
    qt2 = ctx["linjian"].request("GET", ctx["ticket_v2"], tag="tls-e-ticket-v2-restored", save_body=False)
    check("E-RESTORE-TICKET-STAYS-REVOKED", qt2.status in (404, 409),
          "已撤销旧票据不因版本恢复而复活（404/409）",
          "status=%d code=%s" % (qt2.status, qt2.err_code()))


# ---------------------------------------------------------------------------
# F. 转私 / 复公开（作品级）
# ---------------------------------------------------------------------------

def phase_private(ctx: dict) -> None:
    print("\n== F. 转私/复公开：全部字节入口拒绝、旧票据撤销、缓存不回退 ==")
    wk = ctx["weekly"]
    api = ctx["linjian"]
    d1_sha, _ = dist_of(wk, "1.1.0")
    path = pkg_path(wk, "1.1.0") + "/dist"
    warm = get("tls", path, "tls-f-before-private")
    WARM[path] = time.monotonic()
    check("F-BEFORE-PRIVATE-200", warm.status == 200, "转私前 dist 200", "status=%d" % warm.status)
    r = api.patch("/api/works/%s" % wk["id"], {"visibility": "private"}, "patch-private")
    expect_status("F-PATCH-PRIVATE", r, 200)

    origin_paths = [
        ("F-PRIVATE-DIST-404", pkg_path(wk, "1.1.0") + "/dist", 404),
        ("F-PRIVATE-REG-PACKUMENT-404", reg_path(wk), 404),
        ("F-PRIVATE-REG-MANIFEST-404", reg_path(wk, "/1.1.0"), 404),
        ("F-PRIVATE-REG-DIST-404", reg_path(wk, "/1.1.0/dist"), 404),
        ("F-PRIVATE-REG-FILE-404", reg_path(wk, "/1.1.0/files/SKILL.md"), 404),
        ("F-PRIVATE-WORKS-FILE-404", works_file_path(wk, "1.1.0", "SKILL.md"), 404),
    ]
    for tag, p, want in origin_paths:
        rr = perform("origin", p)
        _record("origin-" + tag.lower(), "origin", "GET", p, rr)
        check(tag, rr.status == want and expect_private_no_store(rr)
              and sha256_hex(rr.body) != d1_sha,
              "转私后 origin 404 + private,no-store（无旧字节）",
              "status=%d cc=%s code=%s" % (rr.status, rr.header("cache-control"), rr.err_code()))
        cond = perform("origin", p, headers={"If-None-Match": '"sha256:%s"' % d1_sha})
        _record("origin-" + tag.lower() + "-inm", "origin", "GET", p, cond)
        check(tag.replace("-404", "-INM-NOT-304"), cond.status == want,
              "旧验证器条件请求仍按当前策略拒绝（不得 304）",
              "status=%d" % cond.status)
    for tn, tok in (("V1", ctx["ticket_v1"]), ("V2", ctx["ticket_v2"])):
        tr = ctx["linjian"].request("GET", tok, tag="tls-f-ticket-%s" % tn.lower(), save_body=False)
        check("F-TICKET-%s-REVOKED" % tn, tr.status in (403, 404, 410)
              and expect_private_no_store(tr) and not tr.body[:2] == b"\x1f\x8b",
              "转私后旧票据停止兑换（403/404/410 + private,no-store，不出旧字节）",
              "status=%d code=%s cc=%s" % (tr.status, tr.err_code(), tr.header("cache-control")))
    within = get("tls", path, "tls-f-within-ttl")
    if within.status == 200:
        note("F-WITHIN-TTL-WINDOW",
             "转私后 TTL 内共享缓存仍可能给旧 200（cache=%s）；这是已声明的有限窗口" % within.cache)
    else:
        note("F-WITHIN-TTL-WINDOW", "转私后 TTL 内共享缓存已拒绝（status=%d cache=%s）" % (
            within.status, within.cache))
    wait_until_expiry("PRIVATE", [path, reg_path(wk), reg_path(wk, "/1.1.0"),
                                  works_file_path(wk, "1.1.0", "SKILL.md").split("?")[0]], DIST_TTL)
    for tag, p, want in origin_paths:
        rr = get("tls", p, "tls-f-post-" + tag.lower())
        check(tag.replace("-404", "-POST-TTL-404"), rr.status == want
              and expect_private_no_store(rr) and "public" not in rr.header("cache-control")
              and not rr.header("x-yaji-stale"),
              "TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale",
              "status=%d cache=%s cc=%s" % (rr.status, rr.cache, rr.header("cache-control")))

    # 复公开（ever_public 作品直接生效）。
    r = api.patch("/api/works/%s" % wk["id"], {"visibility": "public"}, "patch-public-again")
    expect_status("F-REPUBLIC-PATCH", r, 200)
    re = get("tls", path, "tls-f-republic-dist")
    WARM[path] = time.monotonic()
    check("F-REPUBLIC-DIST-200", re.status == 200 and sha256_hex(re.body) == d1_sha
          and expect_public(re, DIST_TTL),
          "复公开后 dist 200 + public60 + 原字节",
          "status=%d cache=%s sha=%s" % (re.status, re.cache, sha256_hex(re.body)[:16]))
    rp = get("tls", reg_path(wk), "tls-f-republic-packument")
    check("F-REPUBLIC-PACKUMENT-200", rp.status == 200 and expect_public(rp, META_TTL),
          "复公开后 packument 200 public30", "status=%d" % rp.status)


# ---------------------------------------------------------------------------
# G. 预览入口治理：关下载≠关预览；转私/撤回后旧预览票据停止兑换
# ---------------------------------------------------------------------------

def phase_preview(ctx: dict) -> None:
    print("\n== G. 独立 origin 预览：关下载≠关预览、转私/撤回后旧票据停止 ==")
    rg = ctx["ridge"]
    api = ctx["mingjing"]
    pv_ticket = ctx.get("preview_path")
    if not pv_ticket:
        skip("G-PREVIEW", "未取得预览票据（seed 无预览入口）")
        return
    # 关下载：预览仍合法；下载字节拒绝。
    d_ridge_sha, _ = dist_of(rg, "1.2.0")
    dl_ticket = issue_ticket(api, rg, "1.2.0", "download")
    r = api.patch("/api/works/%s" % rg["id"], {"allowDownload": False}, "patch-ridge-download-false")
    expect_status("G-RIDGE-ALLOW-FALSE", r, 200)
    pv = get("preview", pv_ticket, "tls-g-preview-after-download-off")
    check("G-PREVIEW-WITH-DOWNLOAD-OFF-200", pv.status == 200 and b"RIDGE 1.2.0" in pv.body,
          "关下载后预览仍合法（200，仅关下载≠关预览）",
          "status=%d body=%d" % (pv.status, len(pv.body)))
    dt = get("tls", pkg_path(rg, "1.2.0") + "/dist", "tls-g-ridge-dist-off")
    check("G-DOWNLOAD-OFF-DIST-403", dt.status == 403 and dt.err_code() == "download_disabled",
          "同一作品下载字节 403 download_disabled",
          "status=%d code=%s" % (dt.status, dt.err_code()))
    tk = api.request("GET", dl_ticket, tag="tls-g-ridge-ticket-off", save_body=False)
    check("G-DOWNLOAD-OFF-TICKET-403", tk.status == 403, "旧下载票据 403",
          "status=%d code=%s" % (tk.status, tk.err_code()))

    # 转私：旧预览票据必须停止兑换。
    r = api.patch("/api/works/%s" % rg["id"], {"visibility": "private"}, "patch-ridge-private")
    expect_status("G-RIDGE-PRIVATE", r, 200)
    pv = get("preview", pv_ticket, "tls-g-preview-after-private")
    check("G-PREVIEW-PRIVATE-STOPS", pv.status == 404 and expect_private_no_store(pv),
          "转私后旧预览票据 404 + private,no-store（停止兑换）",
          "status=%d cc=%s" % (pv.status, pv.header("cache-control")))
    pvd = get("preview_direct", ctx.get("preview_path", "/"), "preview-direct-after-private")
    check("G-PREVIEW-DIRECT-STOPS", pvd.status == 404,
          "预览 origin 直连同样 404（非仅 TLS 层拦截）", "status=%d" % pvd.status)

    # 复公开 + 新票据可预览。
    r = api.patch("/api/works/%s" % rg["id"], {"visibility": "public"}, "patch-ridge-public")
    expect_status("G-RIDGE-REPUBLIC", r, 200)
    new_pv = issue_ticket(api, rg, "1.2.0", "preview")
    pv2 = get("preview", new_pv, "tls-g-preview-new")
    check("G-PREVIEW-NEW-TICKET", pv2.status == 200, "复公开后新预览票据 200",
          "status=%d" % pv2.status)
    r = api.patch("/api/works/%s" % rg["id"], {"allowDownload": True}, "patch-ridge-download-true")
    expect_status("G-RIDGE-ALLOW-TRUE", r, 200)

    # 撤回版本：旧预览票据停止；latest 标签切到 1.3.0；其他版本不受影响。
    v120 = version_of(rg, "1.2.0")
    wr = api.post("/api/works/%s/versions/%s/withdraw" % (rg["id"], v120["id"]),
                  {"reason": "AR-4 预览撤销测试"}, "withdraw-ridge-v120")
    expect_status("G-RIDGE-WITHDRAW", wr, 200)
    pv3 = get("preview", new_pv, "tls-g-preview-after-withdraw")
    check("G-PREVIEW-WITHDRAW-STOPS", pv3.status == 404 and expect_private_no_store(pv3),
          "撤回版本后旧预览票据 404（能力 URL 停止兑换）",
          "status=%d cc=%s" % (pv3.status, pv3.header("cache-control")))
    rman = get("tls", reg_path(rg, "/1.2.0"), "tls-g-ridge-manifest-withdrawn")
    check("G-WITHDRAWN-MANIFEST-404", rman.status == 404, "撤回版本 manifest 404",
          "status=%d code=%s" % (rman.status, rman.err_code()))
    latest = perform("origin", reg_path(rg, "/latest"))
    _record("origin-g-ridge-latest", "origin", "GET", reg_path(rg, "/latest"), latest)
    lm = latest.json() or {}
    check("G-LATEST-TAG-MOVED", latest.status == 200 and lm.get("version") == "1.3.0",
          "撤回 latest 版本后标签指向 1.3.0", "status=%d version=%s" % (latest.status, lm.get("version")))
    pv130 = issue_ticket(api, rg, "1.3.0", "preview")
    pv4 = get("preview", pv130, "tls-g-preview-v130")
    check("G-OTHER-VERSION-PREVIEW-200", pv4.status == 200,
          "撤回单版不影响同作品其他版本预览（1.3.0 200）", "status=%d" % pv4.status)
    # 预览响应从未进入共享缓存（配置 off + private,no-store）。
    check("G-PREVIEW-NEVER-CACHED", pv.cache in ("off", "") and pv2.cache in ("off", ""),
          "预览路由共享缓存 off（任何状态都不产生 HIT）",
          "cache-after-private=%s cache-new=%s" % (pv.cache or "-", pv2.cache or "-"))


# ---------------------------------------------------------------------------
# H. 作品级下架（可恢复）：拒绝语义 + TTL + 恢复
# ---------------------------------------------------------------------------

def phase_takedown(ctx: dict) -> None:
    print("\n== H. 作品级下架：缓存窗口/到期拒绝/恢复（可逆） ==")
    th = ctx["title"]
    admin = ctx["admin"]
    d_sha, _ = dist_of(th, "1.0.0")
    paths = [pkg_path(th, "1.0.0") + "/dist", reg_path(th), reg_path(th, "/1.0.0"),
             reg_path(th, "/1.0.0/dist"), reg_path(th, "/1.0.0/files/prompt.md")]
    for p in paths:
        warm = get("tls", p, "tls-h-warm-" + re.sub(r"[^a-z0-9]+", "-", p.lower())[-40:])
        WARM[p.split("?")[0]] = time.monotonic()
        if warm.status != 200:
            check("H-WARM-" + re.sub(r"[^A-Z0-9]+", "-", p.upper())[-30:], False,
                  "下架前入口 200（缓存预热）", "status=%d" % warm.status)
    tk = issue_ticket(ctx["linjian"], th, "1.0.0", "download")
    rr = admin.post("/api/admin/works/%s/takedown" % th["id"],
                    {"category": "other", "internalReason": "AR-4 可逆下架矩阵测试（合成数据）",
                     "publicNotice": "矩阵测试临时下架"},
                    "admin-takedown-work")
    expect_status("H-TAKEDOWN-ADMIN", rr, 200)
    action_id = (rr.json() or {}).get("actionId") or ""
    add_secret(action_id)
    for tag, p in zip(("H-ORIGIN-DIST-410", "H-ORIGIN-PACKUMENT-410", "H-ORIGIN-MANIFEST-410",
                       "H-ORIGIN-REG-DIST-410", "H-ORIGIN-REG-FILE-410"), paths):
        o = perform("origin", p)
        _record("origin-" + tag.lower(), "origin", "GET", p, o)
        check(tag, o.status == 410 and expect_private_no_store(o)
              and "public" not in o.header("cache-control") and sha256_hex(o.body) != d_sha,
              "下架后 origin 410 + private,no-store（无旧字节）",
              "status=%d cc=%s code=%s" % (o.status, o.header("cache-control"), o.err_code()))
    ocond = perform("origin", paths[0], headers={"If-None-Match": '"sha256:%s"' % d_sha})
    _record("origin-h-inm", "origin", "GET", paths[0], ocond)
    check("H-ORIGIN-INM-NOT-304", ocond.status == 410,
          "旧 ETag 条件请求下架后 410（不得 304）", "status=%d" % ocond.status)
    tk_resp = ctx["linjian"].request("GET", tk, tag="tls-h-ticket-410", save_body=False)
    check("H-TICKET-410", tk_resp.status == 410, "下架撤销票据，旧票据兑换 410",
          "status=%d code=%s" % (tk_resp.status, tk_resp.err_code()))
    wait_until_expiry("TAKEDOWN", paths, DIST_TTL)
    for tag, p in zip(("H-POST-TTL-DIST-410", "H-POST-TTL-PACKUMENT-410", "H-POST-TTL-MANIFEST-410",
                       "H-POST-TTL-REG-DIST-410", "H-POST-TTL-REG-FILE-410"), paths):
        rr2 = get("tls", p, "tls-" + tag.lower())
        check(tag, rr2.status == 410 and expect_private_no_store(rr2)
              and "public" not in rr2.header("cache-control") and not rr2.header("x-yaji-stale"),
              "TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale",
              "status=%d cache=%s cc=%s" % (rr2.status, rr2.cache, rr2.header("cache-control")))

    # 恢复作品：权威精确版允许结果后字节恢复。
    rr = admin.post("/api/admin/works/%s/restore" % th["id"],
                    {"actionId": action_id, "internalReason": "AR-4 矩阵恢复测试"},
                    "admin-restore-work")
    expect_status("H-RESTORE-ADMIN", rr, 200)
    o = perform("origin", paths[0])
    _record("origin-h-restored", "origin", "GET", paths[0], o)
    check("H-RESTORE-ORIGIN-200", o.status == 200 and sha256_hex(o.body) == d_sha,
          "恢复后 origin 200 + 原字节", "status=%d sha=%s" % (o.status, sha256_hex(o.body)[:16]))
    t = get("tls", paths[0], "tls-h-restored-dist")
    WARM[paths[0]] = time.monotonic()
    check("H-RESTORE-CACHE-200", t.status == 200 and sha256_hex(t.body) == d_sha
          and expect_public(t, DIST_TTL),
          "恢复后 TLS 缓存入口 200 + public60 + 原字节",
          "status=%d cache=%s sha=%s" % (t.status, t.cache, sha256_hex(t.body)[:16]))
    pk = get("tls", reg_path(th), "tls-h-restored-packument")
    check("H-RESTORE-PACKUMENT-200", pk.status == 200 and expect_public(pk, META_TTL),
          "恢复后 packument 200 public30", "status=%d cache=%s" % (pk.status, pk.cache))


# ---------------------------------------------------------------------------
# I. 别名 / 标签 / 未命中
# ---------------------------------------------------------------------------

def phase_alias_tags(ctx: dict) -> None:
    print("\n== I. 别名 308 / 标签 / 未命中 ==")
    nv = ctx["noversion"]
    api = ctx["linjian"]
    old_pkg = nv["work"].get("packageName") or ""
    old_slug = old_pkg.split("/")[-1]
    new_slug = "no-version-renamed"
    rr = api.patch("/api/works/%s" % nv["id"], {"slug": new_slug}, "patch-slug-rename")
    if rr.status != 200:
        skip("I-ALIAS-308", "slug 改名不可用（status=%d code=%s）" % (rr.status, rr.err_code()))
    else:
        for tag, path, kind in (
                ("I-ALIAS-PKG-308", "/api/packages/linjian/%s" % old_slug, "pkg"),
                ("I-ALIAS-PKG-DIST-308", "/api/packages/linjian/%s/1.0.0/dist" % old_slug, "pkg"),
                ("I-ALIAS-REG-308", "/api/registry/packages/linjian/%s" % old_slug, "reg")):
            r = get("tls", path, "tls-" + tag.lower())
            loc = r.header("location")
            check(tag, r.status == 308 and new_slug in loc,
                  "308 到 canonical slug（Location 含 %s）" % new_slug,
                  "status=%d location=%s" % (r.status, loc))
            cc = r.header("cache-control")
            # 产品语义（api-contract/§2.1）：别名重定向是导航响应，不是公开字节/元数据
            # 成功表示；308 必须 private,no-store，不能被共享缓存缓存。
            check(tag + "-POLICY", expect_private_no_store(r),
                  "别名 308 必须 private, no-store（不得公共缓存）",
                  "cache=%s cc=%s" % (r.cache or "-", cc))
            check(tag + "-NOT-CACHED", r.cache != "HIT",
                  "别名 308 不得命中共享缓存", "cache=%s" % (r.cache or "-"))
        r2 = get("tls", "/api/registry/packages/linjian/%s" % old_slug, "tls-alias-reg-repeat")
        check("I-ALIAS-REPEAT-POLICY", r2.status == 308 and r2.cache != "HIT"
              and expect_private_no_store(r2),
              "重复别名请求仍 308 + private,no-store + 不命中共享缓存",
              "status=%d cache=%s cc=%s" % (r2.status, r2.cache or "-", r2.header("cache-control")))
        new_pack = get("tls", "/api/registry/packages/linjian/%s" % new_slug, "tls-alias-target-packument")
        check("I-ALIAS-TARGET-READABLE", new_pack.status in (200, 404),
              "别名目标可解析（200/404 均按当前策略，无旧字节）",
              "status=%d code=%s" % (new_pack.status, new_pack.err_code()))

    # 标签未命中：仅预发布作品 latest 不指向预发布。
    beta_work = {"work": {"packageName": "@mingjing/beta-only"}, "id": "wk_seedbetaonly",
                 "versions": []}
    r = get("tls", "/api/registry/packages/mingjing/beta-only/latest", "tls-tag-beta-latest")
    check("I-TAG-PRERELEASE-NO-STABLE", r.status == 404,
          "仅预发布作品 latest 标签 404（no_stable_version）",
          "status=%d code=%s" % (r.status, r.err_code()))
    r2 = get("tls", "/api/packages/mingjing/beta-only/latest", "tls-tag-beta-resolve")
    check("I-TAG-PRERELEASE-RESOLVE-404", r2.status == 404,
          "包解析 latest 仅预发布 404", "status=%d code=%s" % (r2.status, r2.err_code()))
    # 恢复 latest 标签正常（weekly 此刻已恢复 1.2.0；E 已验证），补充匿名 package resolve。
    wk = ctx["weekly"]
    rr = get("tls", pkg_path(wk, "latest").rsplit("/", 1)[0] + "/latest", "tls-resolve-latest")
    data = rr.json() or {}
    check("I-LATEST-RESOLVE", rr.status == 200 and data.get("version") == "1.2.0",
          "公开作品 latest 解析到 1.2.0", "status=%d version=%s" % (rr.status, data.get("version")))


# ---------------------------------------------------------------------------
# J. 对象桶匿名拒绝 + 缺失/损坏对象
# ---------------------------------------------------------------------------

def phase_objects(ctx: dict) -> None:
    print("\n== J. 匿名对象桶拒绝 + 缺失/损坏对象语义 ==")
    wk = ctx["weekly"]
    d1_sha, d1_size = dist_of(wk, "1.1.0")
    dist_key = "blobs/sha256/%s/%s/%s" % (d1_sha[:2], d1_sha[2:4], d1_sha)
    manifest_key = "manifests/sha256/%s/%s/%s.json" % (d1_sha[:2], d1_sha[2:4], d1_sha)

    # 匿名直读对象桶必须拒绝（RustFS 私有 bucket）。
    for tag, path in (("J-BUCKET-ANON-GET-403", "/%s/%s" % (BUCKET, dist_key)),
                      ("J-BUCKET-ANON-MANIFEST-403", "/%s/%s" % (BUCKET, manifest_key)),
                      ("J-BUCKET-ANON-LIST-403", "/%s?list-type=2" % BUCKET)):
        r = perform("bucket", path)
        _record("bucket-" + tag.lower(), "bucket", "GET", path, r)
        body_txt = r.body[:200].decode("utf-8", "replace")
        check(tag, r.status in (401, 403) and d1_sha[:16] not in body_txt,
              "匿名对象桶直读被拒（401/403）且不返回对象字节",
              "status=%d body=%s" % (r.status, body_txt.replace("\n", " ")[:80]))
    r = perform("bucket", "/%s/%s" % (BUCKET, dist_key), method="HEAD")
    _record("bucket-head", "bucket", "HEAD", "/%s/%s" % (BUCKET, dist_key), r)
    check("J-BUCKET-ANON-HEAD-403", r.status in (401, 403), "匿名 HEAD 对象桶被拒",
          "status=%d" % r.status)
    signed = S3.get(dist_key)
    check("J-BUCKET-SIGNED-OK", sha256_hex(signed) == d1_sha and len(signed) == d1_size,
          "签名读取对象成功（对照：桶私有而非对象缺失）", "sha=%s size=%d" % (
              sha256_hex(signed)[:16], len(signed)))

    # 损坏 dist 对象（同长度不同字节）→ 源站 500 + 不缓存；恢复后 200。
    ts = ctx["trailspa"]
    tsha, tsize = dist_of(ts, "1.0.0")
    tkey = "blobs/sha256/%s/%s/%s" % (tsha[:2], tsha[2:4], tsha)
    orig = S3.get(tkey)
    corrupt = bytearray(orig)
    corrupt[0] ^= 0xFF
    try:
        S3.put(tkey, bytes(corrupt))
        # 包 dist（api 层）：损坏对象 → 500；但错误响应缓存头/缓存行为暴露 api 缺陷。
        rr = get("tls", pkg_path(ts, "1.0.0") + "/dist", "tls-j-corrupt-pkg-dist")
        check("J-CORRUPT-PKG-DIST-500", rr.status == 500 and sha256_hex(rr.body) != tsha,
              "损坏对象 package dist 500（不返回旧/坏字节）",
              "status=%d body=%d" % (rr.status, len(rr.body)))
        check("J-CORRUPT-PKG-DIST-CC", expect_private_no_store(rr),
              "损坏对象 500 响应必须 private,no-store（不得公共缓存）",
              "cc=%s" % rr.header("cache-control"))
        rr2 = get("tls", pkg_path(ts, "1.0.0") + "/dist", "tls-j-corrupt-pkg-dist-repeat")
        check("J-CORRUPT-PKG-DIST-NOT-CACHED", rr2.cache != "HIT",
              "500 错误响应不得进入共享缓存",
              "cache=%s" % (rr2.cache or "-"))
        # Registry dist：writeRegistryError 恒 private,no-store，作为正确语义对照。
        rr = get("tls", reg_path(ts, "/1.0.0/dist"), "tls-j-corrupt-reg-dist")
        check("J-CORRUPT-REG-DIST-500", rr.status == 500 and expect_private_no_store(rr)
              and sha256_hex(rr.body) != tsha,
              "损坏对象 Registry dist 500 + private,no-store（不返回旧/坏字节）",
              "status=%d cc=%s" % (rr.status, rr.header("cache-control")))
        rr3 = get("tls", reg_path(ts, "/1.0.0/dist"), "tls-j-corrupt-reg-dist-repeat")
        check("J-CORRUPT-REG-DIST-NOT-CACHED", rr3.cache != "HIT",
              "Registry 500 不进入共享缓存", "cache=%s" % (rr3.cache or "-"))
        cond = perform("origin", pkg_path(ts, "1.0.0") + "/dist",
                       headers={"If-None-Match": '"sha256:%s"' % tsha})
        _record("origin-corrupt-inm", "origin", "GET", pkg_path(ts, "1.0.0") + "/dist", cond)
        check("J-CORRUPT-INM-NOT-304", cond.status == 500,
              "损坏对象条件请求 500（不得 304）", "status=%d" % cond.status)
    finally:
        S3.put(tkey, orig)
    # 恢复后 origin/BYPASS 立即恢复；匿名共享缓存若曾缓存 500，会延迟自愈（缺陷）。
    o_rest = perform("origin", pkg_path(ts, "1.0.0") + "/dist")
    _record("origin-corrupt-restored", "origin", "GET", pkg_path(ts, "1.0.0") + "/dist", o_rest)
    check("J-CORRUPT-RESTORED-ORIGIN-200", o_rest.status == 200 and sha256_hex(o_rest.body) == tsha,
          "恢复对象后 origin 200 + 原字节",
          "status=%d sha=%s" % (o_rest.status, sha256_hex(o_rest.body)[:16]))
    byp = perform("tls", pkg_path(ts, "1.0.0") + "/dist", headers=owner_cookie_header(ctx["linjian"]))
    _record("tls-corrupt-restored-bypass", "tls", "GET", pkg_path(ts, "1.0.0") + "/dist", byp)
    check("J-CORRUPT-RESTORED-BYPASS-200", byp.status == 200 and sha256_hex(byp.body) == tsha,
          "恢复后 BYPASS 请求取到 200 + 原字节",
          "status=%d cache=%s" % (byp.status, byp.cache))
    restored = get("tls", pkg_path(ts, "1.0.0") + "/dist", "tls-corrupt-restored")
    check("J-CORRUPT-RESTORED-CACHE", restored.status == 200
          and sha256_hex(restored.body) == tsha,
          "恢复后匿名共享缓存不得继续返回旧 500（200 + 原字节）",
          "status=%d cache=%s" % (restored.status, restored.cache))

    # 损坏文件对象 → Registry 文件/works 文件正文 500；恢复后 200。
    man = perform("origin", reg_path(ts, "/1.0.0"))
    _record("origin-trailspa-manifest", "origin", "GET", reg_path(ts, "/1.0.0"), man)
    mm = man.json() or {}
    files = mm.get("files") or []
    target = next((f for f in files if f.get("path") == "index.html"), files[0] if files else None)
    if not target:
        skip("J-CORRUPT-FILE-500", "trailspa manifest 无文件")
    else:
        fsha = bare_sha(target.get("sha256", ""))
        fkey = "blobs/sha256/%s/%s/%s" % (fsha[:2], fsha[2:4], fsha)
        forig = S3.get(fkey)
        fbad = bytearray(forig)
        fbad[0] ^= 0xFF
        try:
            S3.put(fkey, bytes(fbad))
            rr = get("tls", reg_path(ts, "/1.0.0/files/index.html"), "tls-j-corrupt-reg-file")
            check("J-CORRUPT-REG-FILE-500", rr.status == 500 and expect_private_no_store(rr),
                  "损坏文件对象 Registry 文件 500 + private,no-store",
                  "status=%d cc=%s" % (rr.status, rr.header("cache-control")))
            rr = get("tls", works_file_path(ts, "1.0.0", "index.html"), "tls-j-corrupt-works-file")
            check("J-CORRUPT-WORKS-FILE-500", rr.status == 500 and expect_private_no_store(rr),
                  "损坏文件对象 works 文件正文应 500 + private,no-store",
                  "status=%d cc=%s" % (rr.status, rr.header("cache-control")))
            check("J-CORRUPT-WORKS-FILE-CC", expect_private_no_store(rr),
                  "works 文件对象错误响应不得带公共缓存头",
                  "cc=%s" % rr.header("cache-control"))
            rr_repeat = get("tls", works_file_path(ts, "1.0.0", "index.html"),
                            "tls-j-corrupt-works-file-repeat")
            check("J-CORRUPT-WORKS-FILE-NOT-CACHED", rr_repeat.cache != "HIT",
                  "works 文件对象错误响应不得进入共享缓存（重复请求不 HIT）",
                  "cache=%s" % (rr_repeat.cache or "-"))
        finally:
            S3.put(fkey, forig)
        okf = get("tls", reg_path(ts, "/1.0.0/files/index.html"), "tls-j-file-restored")
        check("J-CORRUPT-FILE-RESTORED-200", okf.status == 200 and sha256_hex(okf.body) == fsha,
              "恢复文件对象后 Registry 文件 200 + 原字节",
              "status=%d sha=%s" % (okf.status, sha256_hex(okf.body)[:16]))
        byf = perform("tls", works_file_path(ts, "1.0.0", "index.html"),
                      headers=owner_cookie_header(ctx["linjian"]))
        _record("tls-j-works-file-restored-bypass", "tls", "GET",
                works_file_path(ts, "1.0.0", "index.html"), byf)
        check("J-CORRUPT-WORKS-FILE-RESTORED-BYPASS", byf.status == 200,
              "恢复后 BYPASS 请求 works 文件正文 200", "status=%d" % byf.status)
        anonf = get("tls", works_file_path(ts, "1.0.0", "index.html"),
                    "tls-j-works-file-restored-anon")
        check("J-CORRUPT-WORKS-FILE-RESTORED-CACHE", anonf.status == 200,
              "恢复后匿名共享缓存不得继续返回旧错误（200）",
              "status=%d cache=%s" % (anonf.status, anonf.cache))

    # 拒绝先于对象读取：关下载 + 文件对象缺失 → 403 download_disabled（而非 500）。
    api = ctx["linjian"]
    r = api.patch("/api/works/%s" % ts["id"], {"allowDownload": False}, "patch-trailspa-download-false")
    expect_status("J-DENY-PATCH", r, 200)
    if target:
        fsha = bare_sha(target.get("sha256", ""))
        fkey = "blobs/sha256/%s/%s/%s" % (fsha[:2], fsha[2:4], fsha)
        fbytes = S3.get(fkey)
        try:
            S3.delete(fkey)
            ro = perform("origin", reg_path(ts, "/1.0.0/files/index.html"))
            _record("origin-j-deny-before-missing", "origin", "GET",
                    reg_path(ts, "/1.0.0/files/index.html"), ro)
            check("J-DENY-BEFORE-MISSING-OBJECT-403", ro.status == 403
                  and ro.err_code() == "download_disabled" and expect_private_no_store(ro),
                  "关下载时即使对象缺失也返回 403 download_disabled（策略先于对象读取）",
                  "status=%d code=%s cc=%s" % (ro.status, ro.err_code(), ro.header("cache-control")))
            rw = get("tls", reg_path(ts, "/1.0.0/files/index.html"), "tls-j-deny-before-missing")
            note("J-DENY-BEFORE-MISSING-CACHE-WINDOW",
                 "同一路径此前已缓存的公开 200 在 TTL 内仍可能返回（status=%d cache=%s），"
                 "属共享缓存有限窗口；origin 已按当前策略拒绝" % (rw.status, rw.cache))
        finally:
            S3.put(fkey, fbytes)
    r = api.patch("/api/works/%s" % ts["id"], {"allowDownload": True}, "patch-trailspa-download-true")
    expect_status("J-DENY-RESTORE", r, 200)


# ---------------------------------------------------------------------------
# K. 源站不可达 / 恢复
# ---------------------------------------------------------------------------

def phase_origin_down(ctx: dict) -> None:
    print("\n== K. 源站不可达：TTL 内新鲜缓存 / 到期不回退 / 恢复后权威允许 ==")
    wk = ctx["weekly"]
    d1_sha, _ = dist_of(wk, "1.1.0")
    path = pkg_path(wk, "1.1.0") + "/dist"
    mp = reg_path(wk, "/1.1.0")
    a = get("tls", path, "tls-k-warm-dist")
    b = get("tls", path, "tls-k-warm-dist-2")
    c = get("tls", mp, "tls-k-warm-manifest")
    WARM[path] = time.monotonic(); WARM[mp] = time.monotonic()
    check("K-WARM-CACHE", a.status == 200 and b.cache == "HIT" and c.status == 200,
          "故障前预热共享缓存（dist HIT、manifest 200）",
          "dist=%d/%s manifest=%d" % (b.status, b.cache, c.status))

    rc = subprocess.run(["bash", str(CTL), "stop"], capture_output=True, text=True, timeout=60)
    log_cmd("yajid stop rc=%d（模拟源站不可达）" % rc.returncode)
    deadline = time.time() + 15
    direct = perform("origin", "/healthz")
    while direct.status == 200 and time.time() < deadline:
        time.sleep(0.5)
        direct = perform("origin", "/healthz")
    st = subprocess.run(["bash", str(CTL), "status"], capture_output=True, text=True, timeout=30)
    check("K-ORIGIN-DOWN", direct.status != 200 and (st.stdout or "").strip() == "stopped",
          "origin 直连不可达且 ctl status=stopped",
          "status=%d ctl=%s err=%s" % (direct.status, (st.stdout or "").strip(),
                                       (direct.error or "")[:60]))

    fresh = get("tls", path, "tls-k-dist-fresh-while-down")
    check("K-FRESH-CACHE-DURING-OUTAGE", fresh.status == 200 and fresh.cache == "HIT"
          and sha256_hex(fresh.body) == d1_sha,
          "TTL 内新鲜缓存可继续服务已确认公开字节（HIT，有限窗口）",
          "status=%d cache=%s sha=%s" % (fresh.status, fresh.cache, sha256_hex(fresh.body)[:16]))
    cond = get("tls", path, "tls-k-inm-while-down", headers={"If-None-Match": '"sha256:%s"' % d1_sha})
    check("K-FRESH-INM-304", cond.status == 304 and cond.cache in ("HIT", "REVALIDATED"),
          "TTL 内条件请求可由新鲜缓存返回 304", "status=%d cache=%s" % (cond.status, cond.cache))

    wait_until_expiry("ORIGIN-DOWN", [path, mp], DIST_TTL)
    for tag, p in (("K-POST-TTL-DIST-502", path), ("K-POST-TTL-MANIFEST-502", mp)):
        rr = get("tls", p, "tls-" + tag.lower())
        check(tag, rr.status in (500, 502, 503, 504) and sha256_hex(rr.body) != d1_sha
              and not rr.header("x-yaji-stale"),
              "TTL 到期且源站不可达 → 5xx，无 stale/旧字节回退",
              "status=%d cache=%s stale=%s body=%d" % (
                  rr.status, rr.cache, rr.header("x-yaji-stale") or "-", len(rr.body)))
    rep = get("tls", path, "tls-k-repeat-while-down")
    check("K-NO-STALE-FALLBACK", rep.status in (500, 502, 503, 504) and rep.status != 200,
          "源站不可达期间绝不回退旧 200", "status=%d" % rep.status)

    rc = subprocess.run(["bash", str(CTL), "start"], capture_output=True, text=True, timeout=180)
    log_cmd("yajid start rc=%d（恢复源站）" % rc.returncode)
    if rc.returncode != 0:
        check("K-ORIGIN-RESTART", False, "源站恢复启动成功", "rc=%d" % rc.returncode)
        return
    health = perform("origin", "/healthz")
    check("K-ORIGIN-RESTART", health.status == 200, "origin 恢复后 healthz=200",
          "status=%d" % health.status)
    def retry_tls(path: str, tag: str, predicate, timeout: float = 45.0) -> Resp:
        """nginx upstream 默认 max_fails=1/fail_timeout=10s：源站恢复后最多 10s 内
        仍可能 502。这里按文档化窗口重试，超过窗口仍失败则断言失败。"""
        deadline = time.time() + timeout
        attempt = 0
        while True:
            rr = get("tls", path, tag + ("" if attempt == 0 else "-retry%d" % attempt))
            if predicate(rr):
                return rr
            attempt += 1
            if time.time() >= deadline:
                return rr
            time.sleep(2.0)

    rec = retry_tls(path, "tls-k-recovered-dist",
                    lambda r: r.status == 200 and sha256_hex(r.body) == d1_sha)
    rec2 = get("tls", path, "tls-k-recovered-dist-2")
    WARM[path] = time.monotonic()
    check("K-RECOVERED-DIST-200", rec.status == 200 and sha256_hex(rec.body) == d1_sha
          and rec2.cache in ("HIT", "REVALIDATED", "EXPIRED", "MISS"),
          "恢复后重新取得权威精确版 200 + 原字节，且可再次缓存",
          "status=%d cache=%s->%s sha=%s" % (rec.status, rec.cache, rec2.cache,
                                            sha256_hex(rec.body)[:16]))
    note("K-UPSTREAM-FAIL-WINDOW",
         "nginx upstream 默认 max_fails=1/fail_timeout=10s：源站不可达被判定失败后，"
         "即使源站恢复，边缘也可能在 ≤10s 内继续返回 502；矩阵在窗口内重试并等待权威 200，"
         "不把该窗口误记为永久失败。")
    # 权威拒绝未因重启/恢复被复活（同样在 upstream 恢复窗口内重试）。
    rd = perform("origin", pkg_path(ctx["ridge"], "1.2.0") + "/dist")
    _record("origin-k-ridge-withdrawn", "origin", "GET", pkg_path(ctx["ridge"], "1.2.0") + "/dist", rd)
    check("K-DENIAL-PERSISTS-RIDGE", rd.status == 404,
          "恢复后已撤回版本仍 404（不因源站重启复活）",
          "status=%d code=%s" % (rd.status, rd.err_code()))
    td = retry_tls(pkg_path(ctx["takedown"], "1.0.0") + "/dist", "tls-k-takedown-still-410",
                   lambda r: r.status in (410, 404))
    check("K-DENIAL-PERSISTS-TAKEDOWN", td.status == 410, "下架作品恢复后仍 410",
          "status=%d" % td.status)
    pv = retry_tls(reg_path(ctx["private"]), "tls-k-private-still-404",
                   lambda r: r.status == 404)
    check("K-DENIAL-PERSISTS-PRIVATE", pv.status == 404, "私有作品恢复后仍 404",
          "status=%d" % pv.status)


# ---------------------------------------------------------------------------
# L. 缓存配置与观测证据
# ---------------------------------------------------------------------------

def phase_config_evidence(ctx: dict) -> None:
    print("\n== L. 缓存配置/命中/验证器证据 ==")
    edge_conf = (EVID / "config" / "edge.conf").read_text(encoding="utf-8") if (
        EVID / "config" / "edge.conf").exists() else ""
    check("L-CONFIG-CACHE-ZONE", "proxy_cache_path" in edge_conf and "keys_zone=yaji_public" in edge_conf,
          "实际配置含 proxy_cache_path/keys_zone=yaji_public", "present=%s" % ("proxy_cache_path" in edge_conf))
    key_line = next((ln.strip() for ln in edge_conf.splitlines() if ln.strip().startswith("proxy_cache_key")), "")
    check("L-CONFIG-KEY-ANON-URL", key_line.startswith('proxy_cache_key "$request_method$host$request_uri"'),
          "缓存键只用匿名 URL（method+host+uri，无 Cookie/Authorization/转发头）", key_line)
    check("L-CONFIG-KEY-NO-IDENTITY",
          not re.search(r"\$http_(cookie|authorization|x_forwarded|referer)", key_line),
          "缓存键不含任何身份/请求头变量", key_line)
    directives = "\n".join(l for l in edge_conf.splitlines() if not l.strip().startswith("#"))
    check("L-CONFIG-NO-IGNORE-HEADERS", "proxy_ignore_headers" not in directives,
          "未配置 proxy_ignore_headers（origin private/no-store/Set-Cookie/Vary 原样生效）",
          "present=%s" % ("proxy_ignore_headers" in directives))
    downloads_block = re.search(r"location \^~ /api/transfers/downloads/ \{(.*?)\n    \}", edge_conf, re.S)
    preview_block = re.search(r"location /pv/ \{(.*?)\n    \}", edge_conf, re.S)
    check("L-CONFIG-TICKET-CACHE-OFF",
          bool(downloads_block) and "proxy_cache off;" in downloads_block.group(1),
          "下载票据兑换 location 显式 proxy_cache off", "blockFound=%s" % bool(downloads_block))
    check("L-CONFIG-PREVIEW-CACHE-OFF",
          bool(preview_block) and "proxy_cache off;" in preview_block.group(1),
          "预览 capability location 显式 proxy_cache off", "blockFound=%s" % bool(preview_block))
    # 记录实际观察到的缓存状态分布。
    statuses: dict[str, int] = {}
    try:
        for line in (EVID / "headers.jsonl").read_text(encoding="utf-8").splitlines():
            rec = json.loads(line)
            st = rec.get("cache") or "-"
            statuses[st] = statuses.get(st, 0) + 1
    except OSError:
        pass
    note("L-CACHE-STATUS-SERIES", "观察到的 X-Yaji-Cache 状态分布：%s" % json.dumps(statuses, sort_keys=True))
    # Age 头：nginx proxy_cache 默认不补 Age；记录原始证据与边界。
    age_missing = True
    try:
        first = json.loads((EVID / "headers.jsonl").read_text(encoding="utf-8").splitlines()[0])
        age_missing = "age" not in first.get("headers", {})
    except (OSError, IndexError, json.JSONDecodeError):
        pass
    note("L-AGE-HEADER-ABSENT",
         "nginx 共享缓存命中响应未新增 Age 头（sent_http_age 为空）；缓存年龄由 origin max-age 与验证器/304、"
         "edge access log 的 cache= 状态度量。边界：服务器不提供精确 Age，TTL 窗口按 max-age 计算。")
    # 快照 edge access log 与缓存目录元数据（脱敏；在清理前）。
    cache_dir = EVID / "cache"
    cache_dir.mkdir(parents=True, exist_ok=True)
    try:
        logs = subprocess.run(
            ["docker", "compose", "--env-file", str(RUNTIME / "compose.env"), "-p", PROJECT,
             "-f", str(Path(__file__).resolve().parent / "compose.yml"), "logs", "--no-color", "edge"],
            capture_output=True, text=True, timeout=60)
        (cache_dir / "edge-access.log").write_text(sanitize(logs.stdout or ""), encoding="utf-8")
        check("L-EDGE-ACCESS-LOG", "cache=" in (logs.stdout or ""),
              "edge access log 记录 cache=/upstream= 状态", "lines=%d" % len((logs.stdout or "").splitlines()))
    except Exception as exc:  # noqa: BLE001
        note("L-EDGE-ACCESS-LOG", "无法抓取 edge access log：%s" % type(exc).__name__)
    try:
        cnt = subprocess.run(
            ["docker", "exec", "%s-edge-1" % PROJECT, "sh", "-c",
             "find /var/cache/nginx/ar4 -type f 2>/dev/null | wc -l"],
            capture_output=True, text=True, timeout=30)
        (cache_dir / "entries.txt").write_text(
            "cacheEntries=%s\n%s\n" % ((cnt.stdout or "?").strip(),
                                       "exec rc=%d stderr=%s" % (cnt.returncode, (cnt.stderr or "").strip()[:200])),
            encoding="utf-8")
        note("L-CACHE-ENTRY-COUNT", "edge 缓存卷文件计数=%s（%s）" % (
            (cnt.stdout or "?").strip(), "ok" if cnt.returncode == 0 else "无法读取容器缓存目录"))
    except Exception as exc:  # noqa: BLE001
        note("L-CACHE-ENTRY-COUNT", "无法读取 edge 缓存卷：%s" % type(exc).__name__)


# ---------------------------------------------------------------------------
# finalize / summary
# ---------------------------------------------------------------------------

def read_rows(path: Path, cols: int) -> list[list[str]]:
    rows = []
    if not path.exists():
        return rows
    for line in path.read_text(encoding="utf-8", errors="replace").splitlines():
        if not line.strip():
            continue
        parts = line.split("\t")
        while len(parts) < cols:
            parts.append("")
        rows.append(parts[:cols])
    return rows


def finalize(evid: Path, rc: int = 0) -> int:
    pre = read_rows(evid / "prechecks.tsv", 3)
    checks = read_rows(evid / "checks.tsv", 4)
    allrows = [("PRE", r[0], r[1], r[2]) for r in pre] + \
              [("MATRIX", r[0], r[1], (r[2] + " | " + r[3]) if r[2] or r[3] else "") for r in checks]
    counts = {"PASS": 0, "FAIL": 0, "SKIP": 0, "NOTE": 0, "BLOCKED": 0}
    fails, skips, blocked = [], [], []
    for kind, result, cid, detail in allrows:
        counts[result] = counts.get(result, 0) + 1
        if result == "FAIL":
            fails.append((kind, cid, detail))
        elif result == "SKIP":
            skips.append((kind, cid, detail))
        elif result == "BLOCKED":
            blocked.append((kind, cid, detail))
    pre_ids = {r[1] for r in pre}
    matrix_ran = "MATRIX" in pre_ids or bool(checks)
    if not matrix_ran:
        blocked.append(("PRE", "MATRIX-NOT-RUN", "矩阵未执行（脚本提前中止），不得判定通过"))
    if fails:
        status = "FAIL"
    elif blocked:
        status = "BLOCKED"
    elif not matrix_ran:
        status = "BLOCKED"
    elif skips:
        status = "PARTIAL"
    else:
        status = "PASS"
    if status == "PASS" and rc not in (0, None):
        status = "FAIL"
        fails.append(("SCRIPT", "SCRIPT-EXIT", "脚本退出码 rc=%d，不得判定通过" % rc))

    lines = []
    lines.append("# AR-4 多入口真实 TLS + 共享缓存矩阵：%s" % status)
    lines.append("")
    lines.append("- 生成时间：%s" % now_iso())
    lines.append("- 结果：PASS=%d FAIL=%d SKIP=%d NOTE=%d BLOCKED=%d" % (
        counts.get("PASS", 0), counts.get("FAIL", 0), counts.get("SKIP", 0),
        counts.get("NOTE", 0), counts.get("BLOCKED", 0)))
    lines.append("- 证据语义：只有真实运行通过才 PASS；SKIP/BLOCKED 不计入 PASS；NOTE 为已声明的窗口/边界。")
    env = (evid / "env.txt").read_text(encoding="utf-8") if (evid / "env.txt").exists() else ""
    if env:
        lines.append("")
        lines.append("## 环境与构建（脱敏）")
        lines.append("")
        lines.append("```")
        lines += [l for l in env.splitlines() if l.strip() and not l.startswith("#")]
        lines.append("```")
    lines.append("")
    lines.append("## 检查明细（prechecks + matrix）")
    lines.append("")
    lines.append("| 阶段 | 结果 | 检查 | 说明 |")
    lines.append("|---|---|---|---|")
    for kind, result, cid, detail in allrows:
        detail = sanitize(detail).replace("|", "/")
        lines.append("| %s | %s | %s | %s |" % (kind, result, cid, detail[:500]))
    lines.append("")
    lines.append("## 缓存 / 时间语义与边界")
    lines.append("")
    lines.append("- 共享缓存：edge nginx `proxy_cache_path /var/cache/nginx/ar4 ... keys_zone=yaji_public`；"
                 "缓存键 `$request_method$host$request_uri`（仅匿名 URL）；带 Cookie/Authorization 的请求 "
                 "BYPASS 且不落盘；票据/预览/上传/OAuth/MCP 路由 `proxy_cache off`。")
    lines.append("- TTL：包 dist 与分发字节 origin `public, max-age=60, must-revalidate`；Registry/匿名元数据 "
                 "`public, max-age=30, must-revalidate`。`proxy_cache_revalidate on`：到期用 If-None-Match 回源重验；"
                 "未启用 `proxy_cache_use_stale`，源站明确拒绝/不可达时不回退旧字节。")
    lines.append("- 旧缓存窗口：治理拒绝前的已缓存 200 在 TTL 内仍可能被共享缓存返回（WINDOW-* 行实测剩余秒数），"
                 "到期后必须回源并按当前策略拒绝（D/F/H 阶段断言）；nginx 不为缓存响应补 Age 头，窗口按 origin max-age 度量。")
    lines.append("- 预览：独立 origin（`YAJI_PREVIEW_BASE_URL` 指向 TLS 预览主机），capability 响应 `private, no-store`、"
                 "共享缓存 off；仅关下载不影响预览，转私/撤回后旧预览票据停止兑换（G 阶段）。")
    lines.append("- 匿名对象桶：RustFS 私有 bucket，匿名 GET/HEAD/List 均拒绝；合成对象损坏只用于隔离 bucket，"
                 "恢复后逐字节核对（J 阶段）。")
    lines.append("")
    if fails:
        lines.append("## FAIL 明细")
        lines.append("")
        for kind, cid, detail in fails:
            lines.append("- %s %s：%s" % (kind, cid, sanitize(detail)[:800]))
        lines.append("")
    if skips:
        lines.append("## SKIP 明细（不计入 PASS）")
        lines.append("")
        for kind, cid, detail in skips:
            lines.append("- %s %s：%s" % (kind, cid, sanitize(detail)[:400]))
        lines.append("")
    cleanup = evid / "cleanup.log"
    if cleanup.exists():
        lines.append("## 清理与残留")
        lines.append("")
        lines.append("```")
        lines += cleanup.read_text(encoding="utf-8", errors="replace").splitlines()[-20:]
        lines.append("```")
        lines.append("")

    defect_ids = {
        "J-CORRUPT-PKG-DIST-CC", "J-CORRUPT-PKG-DIST-NOT-CACHED",
        "J-CORRUPT-RESTORED-CACHE", "E-Q-DENIAL-PUBLIC-CACHE-DEFECT",
        "E-RESTORE-CACHE-NOT-STALE", "J-CORRUPT-WORKS-FILE-500",
        "J-CORRUPT-WORKS-FILE-NOT-CACHED", "J-CORRUPT-WORKS-FILE-RESTORED-CACHE",
    }
    failed_ids = {cid for _k, cid, _d in fails}
    if failed_ids & defect_ids:
        defects = []
        defects.append("# AR-4 观察到的 api 层缓存头缺陷（本任务 scope 外，只报告不改）")
        defects.append("")
        defects.append("## D1 包 dist 错误响应保留元数据公共缓存头 → 共享缓存缓存 404/500")
        defects.append("")
        defects.append("- 相关检查：%s" % ", ".join(sorted(failed_ids & {
            "J-CORRUPT-PKG-DIST-CC", "J-CORRUPT-PKG-DIST-NOT-CACHED",
            "J-CORRUPT-RESTORED-CACHE", "E-Q-DENIAL-PUBLIC-CACHE-DEFECT",
            "E-RESTORE-CACHE-NOT-STALE"})))
        defects.append("- 文件/行：`backend/internal/api/packages_handlers.go:271`（入口 private,no-store）、"
                       "`:295`（requireReadableWork 覆盖为 public, max-age=30）、"
                       "`:318/:323/:328/:336`（错误路径 WriteError 未重置缓存头）；"
                       "覆盖点 `backend/internal/api/works_service.go:153-162`。")
        defects.append("- 复现：隔离版本/撤回版本请求固定版 dist → 404，响应 `Cache-Control: public, max-age=30`；"
                       "nginx 共享缓存按 origin max-age 缓存该 404（实测 cache=EXPIRED/HIT）；"
                       "恢复版本后匿名请求仍命中旧 404（E-RESTORE-CACHE-STALE-REJECT-DEFECT）。"
                       "损坏 dist 对象 → 500 public30 且被缓存（J-CORRUPT-PKG-DIST-CACHED-DEFECT）。")
        defects.append("- 最小修复点：字节 handler 在 `requireReadableWork`/`requireReadableVersion` 后重新置 "
                       "`private, no-store`，只在策略通过且字节校验成功后写最终公共 TTL；或为字节 handler 使用"
                       "不写元数据缓存头的只读权限检查；错误/拒绝路径统一 private,no-store。")
        defects.append("")
        defects.append("## D2 works 文件正文对象读取失败被映射 404 且保留公共缓存头")
        defects.append("")
        defects.append("- 相关检查：%s" % ", ".join(sorted(failed_ids & {
            "J-CORRUPT-WORKS-FILE-500", "J-CORRUPT-WORKS-FILE-NOT-CACHED",
            "J-CORRUPT-WORKS-FILE-RESTORED-CACHE"})))
        defects.append("- 文件/行：`backend/internal/api/works_access.go:161`（requireReadableWork 写 public30）、"
                       "`:202-205`（readVersionFileBlob 任意错误—含对象缺失/摘要不符—映射 404 file_not_found）。")
        defects.append("- 复现：损坏/删除文件对象后请求 `/api/works/{id}/versions/{vid}/file` → 404 + "
                       "`Cache-Control: public, max-age=30`，共享缓存缓存该 404；恢复对象后匿名请求仍命中旧 404。")
        defects.append("- 最小修复点：对象读取/摘要校验失败返回 500（对象暂不可用/完整性失败）+ private,no-store；"
                       "仅文件清单中确实不存在该 path 时才 404。")
        defects.append("")
        defects.append("## 本任务 scope 内已修复（backend/internal/registry）")
        defects.append("")
        defects.append("- `backend/internal/registry/handlers.go` handleFile：先 `distributionError` 再读对象，"
                       "避免关下载/隔离/撤回时因对象缺失返回 500 泄漏对象状态；新增 "
                       "`backend/internal/registry/ar4_denial_test.go` 回归用例（隔离 PG+RustFS 实测通过）。")
        defects.append("")
        (evid / "defects.md").write_text("\n".join(defects), encoding="utf-8")
        lines.append("")
        lines.append("## 产品缺陷 / blocker（api scope 外，报告不改）")
        lines.append("")
        lines.append("见同目录 `defects.md`：包 dist 错误响应保留 `public, max-age=30` 且共享缓存实测缓存 404/500；"
                     "works 文件正文对象错误被映射 404 且保留公共缓存头。最小修复点与复现步骤已记录。")
        lines.append("")

    (evid / "summary.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    (evid / "status.txt").write_text(status + "\n", encoding="utf-8")
    if status == "PASS":
        headline = "# AR-4 多入口 TLS + 共享缓存矩阵：PASS"
        body = "全部必需检查通过：PASS=%d FAIL=0 SKIP=0。\n" % counts.get("PASS", 0)
    elif status == "FAIL":
        headline = "# AR-4 多入口 TLS + 共享缓存矩阵：FAIL"
        body = "存在 FAIL=%d；详见 summary.md / checks.tsv。\n" % counts.get("FAIL", 0)
    elif status == "BLOCKED":
        headline = "# AR-4 多入口 TLS + 共享缓存矩阵：BLOCKED"
        body = "夹具/前置不可用（BLOCKED=%d），不得记作通过。\n" % counts.get("BLOCKED", 0)
    else:
        headline = "# AR-4 多入口 TLS + 共享缓存矩阵：PARTIAL"
        body = "部分检查 SKIP（%d），未完整覆盖，不得记作 PASS。\n" % counts.get("SKIP", 0)
    (evid / "result.txt").write_text(headline + "\n\n" + body, encoding="utf-8")
    print("FINALIZE status=%s pass=%d fail=%d skip=%d blocked=%d note=%d" % (
        status, counts.get("PASS", 0), counts.get("FAIL", 0), counts.get("SKIP", 0),
        counts.get("BLOCKED", 0), counts.get("NOTE", 0)))
    return 0


# ---------------------------------------------------------------------------
# main
# ---------------------------------------------------------------------------

def main(argv: list[str]) -> int:
    global EVID, RUNTIME, CTL, APP_HOST, PREVIEW_HOST, TLS_PORT, APP_PORT, PREVIEW_PORT, \
        CA_FILE, ORIGIN, PREVIEW_DIRECT, S3_ENDPOINT, BUCKET, PROJECT, BIN_SHA, BIN_SOURCE, \
        MIG_HEAD, CMD_LOG, HDR_LOG, S3, DEV_PASSWORD

    if len(argv) < 2 or argv[1] not in ("run", "finalize"):
        print("usage: matrix.py run <evidence> <runtime> <state> <app-host> <preview-host> "
              "<tls-port> <app-port> <preview-port> <binary-sha> <binary-source> "
              "<compose-project> <migration-head>\n       matrix.py finalize <evidence> [rc]",
              file=sys.stderr)
        return 4
    if argv[1] == "finalize":
        return finalize(Path(argv[2]), int(argv[3]) if len(argv) > 3 else 0)

    EVID = Path(argv[2])
    RUNTIME = Path(argv[3])
    state_path = argv[4]
    APP_HOST, PREVIEW_HOST = argv[5], argv[6]
    TLS_PORT, APP_PORT, PREVIEW_PORT = int(argv[7]), int(argv[8]), int(argv[9])
    BIN_SHA, BIN_SOURCE = argv[10], argv[11]
    PROJECT, MIG_HEAD = argv[12], argv[13]
    CA_FILE = str(RUNTIME / "certs" / "ca.crt")
    ORIGIN = "http://127.0.0.1:%d" % APP_PORT
    PREVIEW_DIRECT = "http://127.0.0.1:%d" % PREVIEW_PORT
    CTL = RUNTIME / "yajid-ctl.sh"
    EVID.mkdir(parents=True, exist_ok=True)
    CMD_LOG = open(EVID / "commands.log", "a", encoding="utf-8")
    HDR_LOG = open(EVID / "headers.jsonl", "a", encoding="utf-8")
    (EVID / "checks.tsv").write_text("", encoding="utf-8")

    state = parse_state(state_path)
    S3_ENDPOINT = state.get("GA_S3_ENDPOINT", "")
    BUCKET = state.get("GA_S3_BUCKET", "")
    DEV_PASSWORD = state.get("GA_DEV_PASSWORD", "")
    add_secret(DEV_PASSWORD)
    for key in ("GA_PG_PASSWORD", "GA_S3_ACCESS_KEY", "GA_S3_SECRET_KEY", "GA_SESSION_SECRET"):
        add_secret(state.get(key, ""))
    if not (S3_ENDPOINT and BUCKET and state.get("GA_S3_ACCESS_KEY")):
        print("BLOCKED: 隔离栈 state 缺少 S3 字段", file=sys.stderr)
        return 2
    S3 = S3Client(S3_ENDPOINT, state["GA_S3_ACCESS_KEY"], state["GA_S3_SECRET_KEY"], BUCKET)

    try:
        linjian = Api("linjian")
        mingjing = Api("mingjing")
        admin = Api("admin")
        ctx = discover(linjian, mingjing, admin)
        phase_public(ctx)
        phase_baseline_denials(ctx)
        phase_download_disabled(ctx)
        phase_quarantine(ctx)
        phase_private(ctx)
        phase_preview(ctx)
        phase_takedown(ctx)
        phase_alias_tags(ctx)
        phase_objects(ctx)
        phase_origin_down(ctx)
        phase_config_evidence(ctx)
    except SystemExit as exc:
        msg = str(exc)
        if msg.startswith("BLOCKED"):
            CHECKS.append(("BLOCKED", "MATRIX-PRECONDITION", msg, msg))
            _write_check_row("BLOCKED", "MATRIX-PRECONDITION", msg, msg)
            log_cmd("BLOCKED: " + msg)
            return 2
        raise
    except Exception as exc:  # noqa: BLE001
        import traceback
        tb = traceback.format_exc()
        log_cmd("matrix exception: %s" % tb)
        check("MATRIX-EXCEPTION", False, "矩阵无未处理异常", "%s: %s" % (type(exc).__name__, exc))
        return 1
    counts = fail_counts()
    print("\n矩阵完成：PASS=%d FAIL=%d SKIP=%d NOTE=%d" % (
        counts.get("PASS", 0), counts.get("FAIL", 0), counts.get("SKIP", 0), counts.get("NOTE", 0)))
    return 0 if counts.get("FAIL", 0) == 0 else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
