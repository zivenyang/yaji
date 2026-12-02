#!/usr/bin/env python3
"""雅集 P4 GA 容量基线（真实 HTTP，小规模但断言可失败）。

场景：health / discovery / detail / registry / tarball / analytics / issues /
mcp / publish(创建作品) / upload(上传会话+PUT) / issue-create。
并发线程固定，统计 p50/p95/p99、错误率、吞吐；超过保守阈值非零退出。
不使用 SKIP：样本不足/前置缺失均计 FAIL。证据只写聚合指标，不写 Cookie/Bearer。
"""
import base64
import concurrent.futures
import hashlib
import http.cookiejar
import json
import os
import re
import statistics
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("GA_BASE_URL", "").rstrip("/")
DEV_PASSWORD = os.environ.get("GA_DEV_PASSWORD", "")
CONCURRENCY = int(os.environ.get("LOAD_CONCURRENCY", "8"))
REQUESTS = int(os.environ.get("LOAD_REQUESTS", "80"))
OUT = os.environ.get("LOAD_OUT", "")
SCENARIOS = [s for s in os.environ.get("LOAD_SCENARIOS", "").split(",") if s]

# 保守阈值（本机单实例小规模基线；hardware 见 ga-load.sh metadata）。p95 毫秒。
THRESHOLDS = {
    "health": (500, 0.01),
    "discovery": (800, 0.01),
    "detail": (800, 0.01),
    "registry": (800, 0.01),
    "tarball": (2000, 0.01),
    "analytics": (1000, 0.01),
    "issues": (1000, 0.01),
    "mcp": (1500, 0.01),
    "publish": (1500, 0.01),
    "upload": (2000, 0.01),
    "issue-create": (1500, 0.01),
}


class Client:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def request(self, method, path, body=None, headers=None, timeout=20, raw_url=None):
        url = raw_url or (BASE + path if path.startswith("/") else path)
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
                return r.status, r.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read() or b""
        except Exception:
            return 0, b""


def login(user):
    c = Client()
    st, body = c.request("POST", "/api/auth/login", {"username": user, "password": DEV_PASSWORD})
    if st != 200:
        raise RuntimeError(f"login {user} failed: {st}")
    st, body = c.request("GET", "/api/auth/session")
    d = json.loads(body or b"{}")
    return c, d.get("csrfToken") or ""


def jget(body, *path):
    d = json.loads(body or b"{}")
    for key in path:
        if isinstance(d, dict):
            d = d.get(key)
        else:
            return None
    return d


def oauth_token(client, scope):
    st, body = client.request("POST", "/oauth/register", {
        "client_name": "p4-ga-load", "redirect_uris": ["http://127.0.0.1:53682/ga-load-cb"],
        "token_endpoint_auth_method": "none", "grant_types": ["authorization_code"],
        "response_types": ["code"], "scope": scope})
    if st not in (200, 201):
        return None
    client_id = jget(body, "client_id")
    verifier = base64.urlsafe_b64encode(os.urandom(32)).rstrip(b"=").decode()
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    state = base64.urlsafe_b64encode(os.urandom(16)).rstrip(b"=").decode()
    q = urllib.parse.urlencode({"response_type": "code", "client_id": client_id,
                                "redirect_uri": "http://127.0.0.1:53682/ga-load-cb", "state": state,
                                "code_challenge": challenge, "code_challenge_method": "S256",
                                "scope": scope})
    st, body = client.request("GET", f"/oauth/authorize?{q}")
    if st != 200:
        return None
    m = re.search(rb'name="state_token" value="([^"]+)"', body)
    if not m:
        return None
    st, _ = client.request("POST", "/oauth/authorize",
                           urllib.parse.urlencode({"state_token": m.group(1).decode(), "decision": "approve"}),
                           headers={"Content-Type": "application/x-www-form-urlencoded"})
    # 不跟随跳转：请求方 opener 会跟随，改为直接从最终 URL 提取；这里用 302 的 Location 不可得，
    # 因此改用兜底：authorize 批准后浏览器跳转 callback，服务端不返回 code 给非浏览器客户端。
    return None


def oauth_token2(client, scope):
    st, body = client.request("POST", "/oauth/register", {
        "client_name": "p4-ga-load", "redirect_uris": ["http://127.0.0.1:53682/ga-load-cb"],
        "token_endpoint_auth_method": "none", "grant_types": ["authorization_code"],
        "response_types": ["code"], "scope": scope})
    if st not in (200, 201):
        return None
    client_id = jget(body, "client_id")
    verifier = base64.urlsafe_b64encode(os.urandom(32)).rstrip(b"=").decode()
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    state = base64.urlsafe_b64encode(os.urandom(16)).rstrip(b"=").decode()
    q = urllib.parse.urlencode({"response_type": "code", "client_id": client_id,
                                "redirect_uri": "http://127.0.0.1:53682/ga-load-cb", "state": state,
                                "code_challenge": challenge, "code_challenge_method": "S256",
                                "scope": scope})
    st, body = client.request("GET", f"/oauth/authorize?{q}")
    if st != 200:
        return None
    m = re.search(rb'name="state_token" value="([^"]+)"', body)
    if not m:
        return None
    st, _ = client.request("POST", "/oauth/authorize",
                           urllib.parse.urlencode({"state_token": m.group(1).decode(), "decision": "approve"}),
                           headers={"Content-Type": "application/x-www-form-urlencoded"})
    loc = None
    # NoRedirect opener 对 302 会抛 HTTPError，由 request 捕获为 (302, body)；Location 需要单独拿。
    # 为简化，直接用 fetch 方式重放：通过 urllib 的 error headers 不可得，改用 http.client。
    import http.client
    u = urllib.parse.urlsplit(BASE)
    conn = http.client.HTTPConnection(u.hostname, u.port, timeout=20)
    data = urllib.parse.urlencode({"state_token": m.group(1).decode(), "decision": "approve"})
    cookie = "; ".join(f"{c.name}={c.value}" for c in client.jar)
    conn.request("POST", "/oauth/authorize", body=data,
                 headers={"Content-Type": "application/x-www-form-urlencoded", "Cookie": cookie})
    resp = conn.getresponse()
    if resp.status not in (302, 303):
        conn.close()
        return None
    loc = resp.getheader("Location") or ""
    resp.read()
    conn.close()
    code = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query).get("code", [""])[0]
    if not code:
        return None
    st, body = client.request("POST", "/oauth/token", urllib.parse.urlencode({
        "grant_type": "authorization_code", "code": code,
        "redirect_uri": "http://127.0.0.1:53682/ga-load-cb", "client_id": client_id,
        "code_verifier": verifier}),
        headers={"Content-Type": "application/x-www-form-urlencoded"})
    if st != 200:
        return None
    return jget(body, "access_token")


def percentile(xs, p):
    if not xs:
        return 0.0
    xs = sorted(xs)
    idx = min(len(xs) - 1, int(round((p / 100.0) * (len(xs) - 1))))
    return xs[idx]


def main():
    if not BASE or not DEV_PASSWORD:
        print("前置失败：缺 GA_BASE_URL/GA_DEV_PASSWORD", file=sys.stderr)
        return 2
    user, csrf = login("linjian")
    anon = Client()

    # 准备目标：公开 seed 包/作品（registry catalog + 详情）。
    st, body = anon.request("GET", "/api/registry/catalog?snapshot=1")
    items = (json.loads(body or b"{}").get("items") or [])
    public = [it for it in items if not it.get("archived")]
    if not public:
        print("前置失败：没有公开 seed 包", file=sys.stderr)
        return 2
    pkg = public[0]["package"]
    owner, slug = pkg[1:].split("/", 1)
    st, body = anon.request("GET", f"/api/registry/packages/{owner}/{slug}")
    packument = json.loads(body or b"{}")
    versions = packument.get("versions") or []
    published = [v for v in versions if v.get("status") == "published"] or versions
    semver = published[0].get("semver") if published else None
    dist_sha = ((published[0].get("dist") or {}).get("sha256")) if published else ""
    st, body = anon.request("GET", "/api/works?limit=50")
    works = (json.loads(body or b"{}").get("items") or [])
    work = next((w for w in works if w.get("visibility") == "public" and w.get("id")), None)
    work_id = work.get("id") if work else None
    st, body = user.request("GET", "/api/me/analytics?range=7d")
    analytics_ok = st == 200

    # 创建 load 专用作品（issue-create / issues 场景），结束时删除。
    st, body = user.request("POST", "/api/works", {"title": f"P4 压测作品 {int(time.time())}", "summary": "P4 GA 容量基线"},
                            headers={"X-CSRF-Token": csrf})
    load_work = jget(body, "id") or jget(body, "work", "id")
    load_work_id = load_work if st in (200, 201) else None
    issue_ids = []

    # MCP OAuth token（read+feedback+publish）；先 initialize 再压 tools/call。
    mcp_token = oauth_token2(user, "yaji:read yaji:feedback yaji:social yaji:publish")
    if mcp_token:
        anon.request("POST", "/mcp", {
            "jsonrpc": "2.0", "id": 0, "method": "initialize",
            "params": {"protocolVersion": "2026-07-28", "capabilities": {},
                       "clientInfo": {"name": "p4-ga-load", "version": "0.1"}}},
            headers={"Authorization": f"Bearer {mcp_token}",
                     "Accept": "application/json, text/event-stream"})

    # 上传样例：4KiB 随机字节（每轮新建 upload session）。
    payload = os.urandom(4096)
    payload_sha = "sha256:" + hashlib.sha256(payload).hexdigest()

    def sc_health():
        return anon.request("GET", "/healthz")

    def sc_discovery():
        return anon.request("GET", "/api/works?limit=20")

    def sc_detail():
        if not work_id:
            return 0, b""
        return anon.request("GET", f"/api/works/{work_id}")

    def sc_registry():
        return anon.request("GET", f"/api/registry/packages/{owner}/{slug}")

    def sc_tarball():
        if semver:
            return anon.request("GET", f"/api/registry/packages/{owner}/{slug}/{semver}/dist")
        return anon.request("GET", f"/api/packages/{owner}/{slug}/latest/dist")

    def sc_analytics():
        if not analytics_ok:
            return 0, b""
        return user.request("GET", "/api/me/analytics?range=7d")

    def sc_issues():
        if not work_id:
            return 0, b""
        return anon.request("GET", f"/api/works/{work_id}/issues?limit=20")

    def sc_mcp():
        if not mcp_token:
            return 0, b""
        return anon.request("POST", "/mcp", {
            "jsonrpc": "2.0", "id": 1, "method": "tools/call",
            "params": {"name": "yaji_list_issues",
                       "arguments": {"workId": load_work_id, "limit": 20}}},
            headers={"Authorization": f"Bearer {mcp_token}",
                     "Accept": "application/json, text/event-stream"})

    created = []
    created_lock = threading.Lock()
    publish_seq = [0]

    def sc_publish():
        with created_lock:
            publish_seq[0] += 1
            seq = publish_seq[0]
        st, body = user.request("POST", "/api/works",
                                {"title": f"P4 压测发布 {int(time.time())}-{seq}-{os.urandom(4).hex()}", "summary": "load"},
                                headers={"X-CSRF-Token": csrf})
        if st in (200, 201):
            wid = jget(body, "id") or jget(body, "work", "id")
            if wid:
                with created_lock:
                    created.append(wid)
        return st, body

    def sc_upload():
        st, body = user.request("POST", "/api/transfers/uploads",
                                {"filename": "load.bin", "size": len(payload), "sha256": payload_sha},
                                headers={"X-CSRF-Token": csrf})
        if st not in (200, 201):
            return st, body
        url = jget(body, "url")
        if not url:
            return st, body
        return anon.request("PUT", "", payload, raw_url=url,
                            headers={"Content-Type": "application/octet-stream"})

    issue_counter = [0]
    issue_lock = threading.Lock()

    def sc_issue_create():
        if not load_work_id:
            return 0, b""
        with issue_lock:
            if issue_counter[0] >= 8:  # 每用户每作品 24h 限流是 10，留余量
                return 429, b"quota-guard"
            issue_counter[0] += 1
        return user.request("POST", f"/api/works/{load_work_id}/issues",
                            {"title": f"压测 Issue {int(time.time()*1000)}", "body": "P4 GA 容量基线自动创建"},
                            headers={"X-CSRF-Token": csrf, "Content-Type": "application/json"})

    scenarios = {
        "health": sc_health, "discovery": sc_discovery, "detail": sc_detail,
        "registry": sc_registry, "tarball": sc_tarball, "analytics": sc_analytics,
        "issues": sc_issues, "mcp": sc_mcp, "publish": sc_publish,
        "upload": sc_upload, "issue-create": sc_issue_create,
    }
    names = SCENARIOS or list(scenarios)
    unknown = [n for n in names if n not in scenarios]
    if unknown:
        print(f"未知场景：{unknown}", file=sys.stderr)
        return 2

    reqs_by_scenario = {"issue-create": min(REQUESTS, 8), "mcp": max(REQUESTS // 2, 8)}
    results = {}
    overall_fail = 0
    for name in names:
        fn = scenarios[name]
        reqs = reqs_by_scenario.get(name, REQUESTS)
        samples = []
        errors = 0
        lock = threading.Lock()

        def worker():
            nonlocal errors
            local_err = 0
            local_samples = []
            per_worker = max(1, reqs // CONCURRENCY)
            for _ in range(per_worker):
                t0 = time.perf_counter()
                try:
                    st, _body = fn()
                except Exception:
                    st = 0
                dt = (time.perf_counter() - t0) * 1000.0
                local_samples.append(dt)
                if st < 200 or st >= 300:
                    local_err += 1
            with lock:
                samples.extend(local_samples)
                errors += local_err

        t0 = time.perf_counter()
        with concurrent.futures.ThreadPoolExecutor(max_workers=CONCURRENCY) as ex:
            list(ex.map(lambda _: worker(), range(CONCURRENCY)))
        elapsed = max(time.perf_counter() - t0, 0.001)
        n = len(samples)
        err_rate = errors / n if n else 1.0
        p50 = percentile(samples, 50)
        p95 = percentile(samples, 95)
        p99 = percentile(samples, 99)
        rps = n / elapsed
        max_p95, max_err = THRESHOLDS.get(name, (2000, 0.01))
        ok = n >= CONCURRENCY and err_rate <= max_err and p95 <= max_p95
        if not ok:
            overall_fail += 1
        results[name] = {"n": n, "errors": errors, "errRate": round(err_rate, 4),
                         "p50ms": round(p50, 1), "p95ms": round(p95, 1), "p99ms": round(p99, 1),
                         "rps": round(rps, 1), "maxP95ms": max_p95, "maxErrRate": max_err,
                         "result": "PASS" if ok else "FAIL"}
        print(f"LOAD|{name}|n={n}|errors={errors}|errRate={err_rate:.4f}|p50={p50:.1f}ms|"
              f"p95={p95:.1f}ms|p99={p99:.1f}ms|rps={rps:.1f}|maxP95={max_p95}ms|"
              f"maxErrRate={max_err}|{'PASS' if ok else 'FAIL'}", flush=True)

    # 清理：删除压测创建的作品（级联删除 Issue/版本引用）。
    cleaned = 0
    for wid in list(created):
        st, _ = user.request("DELETE", f"/api/works/{wid}", headers={"X-CSRF-Token": csrf})
        if st in (200, 204):
            cleaned += 1
    if load_work_id:
        st, _ = user.request("DELETE", f"/api/works/{load_work_id}", headers={"X-CSRF-Token": csrf})
        if st in (200, 204):
            cleaned += 1

    summary = {"scenarios": results, "cleanupDeletedWorks": cleaned,
               "requestsPerScenario": REQUESTS, "concurrency": CONCURRENCY,
               "distSha256": dist_sha, "package": pkg, "overall": "PASS" if overall_fail == 0 else "FAIL"}
    if OUT:
        with open(OUT, "w", encoding="utf-8") as f:
            json.dump(summary, f, ensure_ascii=False, indent=2)
    print(f"SUMMARY pass={len(names)-overall_fail} fail={overall_fail}")
    return 0 if overall_fail == 0 else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SystemExit:
        raise
    except Exception as e:
        print(f"UNEXPECTED {type(e).__name__}: {e}", file=sys.stderr)
        sys.exit(2)
