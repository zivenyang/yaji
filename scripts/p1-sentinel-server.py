#!/usr/bin/env python3
"""P1 门禁哨兵：记录到达目标的每个 HTTP 请求，用于证明"错实例/错目标时零认证、零写"。

用法：
  python3 scripts/p1-sentinel-server.py --port 18099 --instance sentinel-A --log /tmp/sentinel.jsonl

行为：
  - GET /healthz → 200 text/plain（模拟存活）
  - GET /api/auth/session → 200 JSON，instance.id 固定为 --instance
  - 其它任何请求 → 记录后 404 JSON（不实现登录/写接口）
记录格式：JSONL，每行包含 method/path/query/headers（脱敏）/time。
"""
import argparse
import json
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

SENSITIVE_HEADERS = {"authorization", "cookie", "x-csrf-token", "set-cookie"}


class Handler(BaseHTTPRequestHandler):
    instance = "sentinel"
    logfile = None

    def _record(self):
        parsed = urlparse(self.path)
        headers = {}
        for key in ("user-agent", "origin", "referer", "content-type"):
            val = self.headers.get(key)
            if val:
                headers[key] = val
        if self.headers.get("Authorization"):
            headers["authorization"] = "<redacted>"
        if self.headers.get("Cookie"):
            headers["cookie"] = "<redacted>"
        if self.headers.get("X-CSRF-Token"):
            headers["x-csrf-token"] = "<redacted>"
        rec = {
            "time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "method": self.command,
            "path": parsed.path,
            "query": parsed.query,
            "headers": headers,
        }
        with open(self.logfile, "a", encoding="utf-8") as fh:
            fh.write(json.dumps(rec, ensure_ascii=False) + "\n")
            fh.flush()

    def _send(self, code, body, ctype="application/json"):
        raw = body.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _handle(self):
        self._record()
        parsed = urlparse(self.path)
        if parsed.path == "/healthz":
            self._send(200, "ok", "text/plain")
            return
        if parsed.path == "/api/auth/session":
            self._send(200, json.dumps({"instance": {"id": self.instance, "mode": "intranet", "publishReview": "auto"}, "user": None}))
            return
        self._send(404, json.dumps({"error": {"code": "not_found", "message": "sentinel: 不实现该接口"}}))

    do_GET = _handle
    do_POST = _handle
    do_PUT = _handle
    do_PATCH = _handle
    do_DELETE = _handle
    do_HEAD = _handle

    def log_message(self, *args):
        pass


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, required=True)
    ap.add_argument("--instance", required=True)
    ap.add_argument("--log", required=True)
    args = ap.parse_args()
    Handler.instance = args.instance
    Handler.logfile = args.log
    open(args.log, "w", encoding="utf-8").close()
    srv = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    srv.serve_forever()


if __name__ == "__main__":
    main()
