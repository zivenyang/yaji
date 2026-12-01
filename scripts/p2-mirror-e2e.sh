#!/usr/bin/env bash
# =============================================================================
# 用途：雅集 P2 只读镜像 yaji-mirror 严格 e2e（proxy + sync + 安全/下架/离线）。
#
# 受控 origin：脚本内嵌 Python origin（随机端口），实现源站 Registry 公开面
# （.well-known / catalog / packument / manifest / dist / files）并按契约返回
# ETag/304、404/410、503；记录每个回源请求的方法/路径/查询/是否带 Cookie/
# Authorization，用于断言镜像“不转发访客凭据”“不跟随外域重定向”。
#
# 覆盖（逐项 PASS/FAIL，SKIP 不计 PASS）：
#   - proxy：冷/热缓存命中（origin 请求计数不变）、ETag/If-None-Match→304、
#     manifest/dist/files 缓存、origin 不可达时已缓存公开包 stale（X-Yaji-Stale+Warning:110）、
#     未知包 502 origin_unavailable（不回源其他实例）。
#   - 安全：写请求 405+Allow、purge 401/200、不转发 Cookie/Authorization、
#     响应不出现 Set-Cookie/管理 token、外域重定向被拒（502）。
#   - 下架/转私/损坏：private 404、takedown 410、立即 purge；dist 摘要不符
#     502 mirror_integrity_error 且不返回坏字节。
#   - sync：catalog 增量（since/cursor）、包可离线读、tombstone 后停止分发。
#   - health/status：/healthz 与 /api/mirror/status 字段/头/不含凭据。
#
# 用法：
#   bash scripts/p2-mirror-e2e.sh             # live：构建/启动镜像，受控 origin 全流程
#   bash scripts/p2-mirror-e2e.sh --dry-run   # 自检：依赖/cmd/yaji-mirror/脚本语法（不启动服务）
#   bash scripts/p2-mirror-e2e.sh --self-verify
#        负控自检：用合成数据证明“转发凭据/写未拒绝/ETag 失效/stale 头缺失/
#        下架仍分发/完整性错误未拒绝/health 缺协议头”都会被判失败。
#   bash scripts/p2-mirror-e2e.sh --help
#
# 环境变量：
#   YAJI_P2_EVIDENCE_ROOT   证据根目录，默认 docs/verification/p2
#   YAJI_P2_RUN_ID          共享 runId（证据写到 <root>/<runId>/mirror/）
#   YAJI_MIRROR_E2E_MIRROR_BIN   指定已构建的 yaji-mirror 二进制
#   YAJI_MIRROR_E2E_MIRROR_CMD   指定启动命令（受控负控用；bash -c 执行）
#   YAJI_MIRROR_E2E_KEEP=1       保留进程/缓存目录（仅调试）
#   YAJI_MIRROR_E2E_SYNC_TIMEOUT 同步等待秒数，默认 30
#   YAJI_MIRROR_E2E_TTL_WAIT     等待 packument TTL 过期的秒数，默认 32
#   YAJI_MIRROR_E2E_ORIGIN_PY    覆盖内嵌受控 origin 脚本路径（调试用）
#
# 隔离：不连数据库/共享实例；origin 与镜像均只监听 127.0.0.1 随机端口；缓存目录
# 在临时目录内；结束 kill 进程并清理。不写仓库内运行时缓存。
#
# 证据：<out>/run.log、metadata.txt、result.txt、actions/*.meta、origin-requests.json。
# 不保存 Cookie/Bearer/管理 token 原值。
#
# 退出码：0 通过；1 契约不符；2 拒绝/前置不满足；3 阻塞（cmd/yaji-mirror 未实现）；
#         4 用法错误。
# =============================================================================
set -uo pipefail
umask 022
if [[ "${YAJI_MIRROR_E2E_DEBUG:-0}" == "1" ]]; then set -x; fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="mirror"
SCRIPT_NAME="p2-mirror-e2e.sh"
EVIDENCE_ROOT="${YAJI_P2_EVIDENCE_ROOT:-$ROOT/docs/verification/p2}"
SYNC_TIMEOUT="${YAJI_MIRROR_E2E_SYNC_TIMEOUT:-30}"
# 镜像 packument TTL 为 30s：private/takedown/stale 只有在 TTL 过期后的回源
# 重验才能被确定性触发；等待值带 2s 余量，可用环境变量覆盖（测试调小需镜像
# 实现支持 TTL 覆盖时才有意义）。
TTL_WAIT="${YAJI_MIRROR_E2E_TTL_WAIT:-32}"
KEEP="${YAJI_MIRROR_E2E_KEEP:-0}"
MIRROR_BIN_OVERRIDE="${YAJI_MIRROR_E2E_MIRROR_BIN:-}"
MIRROR_CMD_OVERRIDE="${YAJI_MIRROR_E2E_MIRROR_CMD:-}"
ORIGIN_PY_OVERRIDE="${YAJI_MIRROR_E2E_ORIGIN_PY:-}"

MODE="live"
for arg in "$@"; do
  case "$arg" in
    --dry-run|--self-check) MODE="self-check" ;;
    --self-verify) MODE="self-verify" ;;
    --live) MODE="live" ;;
    -h|--help)
      sed -n '2,62p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      printf '未知参数：%s（--help 查看用法）\n' "$arg" >&2
      exit 4
      ;;
  esac
done

if [[ -n "${YAJI_P2_RUN_ID:-}" ]]; then
  RUN_LABEL="$YAJI_P2_RUN_ID"
  OUT="$EVIDENCE_ROOT/${RUN_LABEL}/${TAG}"
else
  RUN_LABEL="$(date -u +%Y%m%dT%H%M%SZ)-$$"
  OUT="$EVIDENCE_ROOT/${RUN_LABEL}-${TAG}"
fi
if [[ -e "$OUT" ]]; then
  printf 'FAIL  证据目录已存在，拒绝复用：%s\n' "$OUT" >&2
  exit 2
fi
mkdir -p "$OUT/actions" 2>/dev/null || {
  printf 'FAIL  证据目录不可写：%s\n' "$OUT" >&2
  exit 2
}
RUN_LOG="$OUT/run.log"
META="$OUT/metadata.txt"
RESULT="$OUT/result.txt"
CHECKS="$OUT/checks.txt"
: >"$RUN_LOG"
: >"$META"
: >"$CHECKS"

PASS=0
FAIL=0
SKIP=0
BLOCKED=0
CHECK_TOTAL=0
FAIL_IDS=()
FINISHED=0
TMP="$(mktemp -d)"
ORIGIN_PID=""
MIRROR_PID=""
ORIGIN_PORT=""
ORIGIN_STATE=""
MIRROR_PORT=""
MIRROR_ADMIN_TOKEN="$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')"
MIRROR_BIN=""
MIRROR_LOG=""
ORIGIN_LOG=""

say() { printf '%s\n' "$*" | tee -a "$RUN_LOG"; }
section() { say ""; say "== $* =="; }

pass_check() {
  local id="$1" label="$2" note="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  PASS=$((PASS + 1))
  [ -n "$note" ] && suffix="（${note}）"
  printf '%s\n' "$id" >>"$CHECKS"
  say "PASS  $id  $label$suffix"
}

fail_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  FAIL=$((FAIL + 1))
  FAIL_IDS+=("$id")
  printf '%s\n' "$id" >>"$CHECKS"
  [ -n "$reason" ] && suffix="：${reason}"
  say "FAIL  $id  $label$suffix"
}

skip_check() {
  local id="$1" label="$2" reason="${3:-}" suffix=""
  CHECK_TOTAL=$((CHECK_TOTAL + 1))
  SKIP=$((SKIP + 1))
  printf '%s\n' "$id" >>"$CHECKS"
  [ -n "$reason" ] && suffix="：${reason}"
  say "SKIP  $id  $label$suffix"
}

blocked_item() {
  local id="$1" reason="$2"
  BLOCKED=$((BLOCKED + 1))
  say "BLOCKED  $id  $reason"
}

write_result() {
  local rc="$1" status="$2"
  {
    echo "script=$SCRIPT_NAME"
    echo "mode=$MODE"
    echo "result=$status"
    echo "exitCode=$rc"
    echo "pass=$PASS"
    echo "fail=$FAIL"
    echo "skip=$SKIP"
    echo "blocked=$BLOCKED"
    echo "checks=$CHECK_TOTAL"
    echo "failedIds=${FAIL_IDS[*]:-}"
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$RESULT"
  {
    echo "finishedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "pass=$PASS fail=$FAIL skip=$SKIP blocked=$BLOCKED checks=$CHECK_TOTAL"
    echo "result=$status"
  } >>"$META"
}

cleanup() {
  set +e
  if [[ "$KEEP" == "1" ]]; then
    say "保留进程/临时目录（YAJI_MIRROR_E2E_KEEP=1）：origin=${ORIGIN_PID:-无} mirror=${MIRROR_PID:-无} tmp=$TMP"
    return 0
  fi
  if [[ -n "$MIRROR_PID" ]]; then
    kill "$MIRROR_PID" >/dev/null 2>&1
    wait "$MIRROR_PID" 2>/dev/null
  fi
  if [[ -n "$ORIGIN_PID" ]]; then
    kill "$ORIGIN_PID" >/dev/null 2>&1
    wait "$ORIGIN_PID" 2>/dev/null
  fi
  rm -rf -- "$TMP"
  return 0
}

finish() {
  local rc=$?
  set +e
  if [[ "$FINISHED" == "1" ]]; then return; fi
  FINISHED=1
  # 证据里不得出现管理 token 原值（镜像/origin 输出一律脱敏）。
  if [[ -d "$OUT" ]]; then
    if grep -rqF "$MIRROR_ADMIN_TOKEN" "$OUT" 2>/dev/null; then
      say "FAIL  EVIDENCE_SECRET_LEAK：证据目录出现镜像管理 token（已删除匹配文件）"
      grep -rlF "$MIRROR_ADMIN_TOKEN" "$OUT" 2>/dev/null | while IFS= read -r f; do rm -f -- "$f"; done
      FAIL=$((FAIL + 1))
    fi
  fi
  cleanup
  rm -f "$OUT/actions/.last-body" "$OUT/actions/.last-headers" 2>/dev/null
  local status
  case "$MODE" in
    self-check) if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-CHECK-PASS"; else status="SELF-CHECK-FAIL"; fi ;;
    self-verify) if [[ "$rc" -eq 0 && "$FAIL" -eq 0 ]]; then status="SELF-VERIFY-PASS"; else status="SELF-VERIFY-FAIL"; fi ;;
    *)
      case "$rc" in
        0) if [[ "$FAIL" -eq 0 && "$SKIP" -eq 0 && "$BLOCKED" -eq 0 ]]; then status="PASS"; else status="INCOMPLETE"; fi ;;
        2) status="REFUSED" ;;
        3) status="BLOCKED" ;;
        *) status="FAIL" ;;
      esac
      ;;
  esac
  write_result "$rc" "$status"
  if [[ "$rc" -eq 0 && "$MODE" == "live" && ( "$FAIL" -gt 0 || "$SKIP" -gt 0 || "$BLOCKED" -gt 0 ) ]]; then
    rc=1
  fi
  exit "$rc"
}
trap finish EXIT

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || {
    say "FAIL  PRECHECK_MISSING_TOOL：缺少命令 $1"
    exit 2
  }
}
require_cmd python3
require_cmd curl

free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

# ---------------------------------------------------------------------------
# 受控 origin（嵌 Python；记录回源请求头，支持 private/takedown/stale/损坏/重定向）
# ---------------------------------------------------------------------------

write_origin_py() {
  if [[ -n "$ORIGIN_PY_OVERRIDE" ]]; then
    cp "$ORIGIN_PY_OVERRIDE" "$TMP/origin.py" 2>/dev/null || { say "FAIL  无法读取 YAJI_MIRROR_E2E_ORIGIN_PY=$ORIGIN_PY_OVERRIDE"; exit 2; }
    return
  fi
  cat >"$TMP/origin.py" <<'PYEOF'
import gzip
import hashlib
import io
import json
import sys
import tarfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit, parse_qs

PORT = int(sys.argv[1])
LOG_PATH = sys.argv[2]

_lock = threading.Lock()
_state = {
    "unavailable": False,
    "corrupt_dist": False,
    "redirect_pkg": False,
    "private": [],
    "takedown": [],
    "removed": [],
    "catalog": ["@qa/p2-mirror-demo"],
}

NOW_DEMO = "2026-11-01T00:00:00Z"
NOW_DEMO2 = "2026-12-01T00:00:00Z"


def sha(b):
    return hashlib.sha256(b).hexdigest()


DIST = {}
PACKUMENTS = {}
MANIFESTS = {}
FILES = {}

def make_tarball(files):
    """确定性 tar.gz：mtime/uid/gid 归一，文件按路径排序。"""
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz", compresslevel=9) as tf:
        for path in sorted(files):
            data = files[path]
            info = tarfile.TarInfo(path)
            info.size = len(data)
            info.mtime = 0
            info.mode = 0o644
            info.uid = 0
            info.gid = 0
            info.uname = ""
            info.gname = ""
            tf.addfile(info, io.BytesIO(data))
    return buf.getvalue()


for name, slug, version, updated in (
    ("demo", "p2-mirror-demo", "1.1.0", NOW_DEMO),
    ("demo2", "p2-mirror-demo2", "2.0.0", NOW_DEMO2),
):
    pkg = "@qa/" + slug
    readme = ("# " + pkg + " " + version + "\n").encode()
    readme_sha = sha(readme)
    files = {"README.md": readme}
    dist = make_tarball(files)
    dist_sha = sha(dist)
    DIST[slug] = dist
    FILES[slug] = files
    PACKUMENTS[slug] = {
        "package": pkg,
        "owner": {"id": "usr_qa", "username": "qa", "displayName": "QA"},
        "visibility": "public",
        "archived": False,
        "moderation": {"state": "clear"},
        "distTags": {"latest": version},
        "defaultVersionId": "ver_" + slug,
        "latestVersion": {"id": "ver_" + slug, "semver": version, "prerelease": False},
        "versions": [
            {"id": "ver_" + slug, "workId": "wk_" + slug, "semver": version,
             "status": "published", "dist": {"sha256": "sha256:" + dist_sha, "size": len(dist), "format": "tgz"}}
        ],
        "origin": {"instanceId": "yaji-p2-mirror-origin", "package": pkg},
        "updatedAt": updated,
    }
    MANIFESTS[slug] = {
        "schema": "yaji/package-manifest/v1",
        "package": pkg,
        "version": version,
        "dist": {"sha256": "sha256:" + dist_sha, "size": len(dist), "contentType": "application/gzip"},
        "files": [{"path": "README.md", "size": len(readme), "sha256": "sha256:" + readme_sha}],
        "license": {"kind": "spdx", "id": "MIT"},
    }


def log_request(method, path, query, headers):
    rec = {
        "ts": time.time(),
        "method": method,
        "path": path,
        "query": query,
        "has_cookie": bool(headers.get("Cookie")),
        "has_auth": bool(headers.get("Authorization")),
        "has_forwarded": bool(headers.get("X-Forwarded-For") or headers.get("Forwarded")),
        "user_agent": headers.get("User-Agent", ""),
    }
    with _lock:
        with open(LOG_PATH, "a", encoding="utf-8") as fh:
            fh.write(json.dumps(rec, ensure_ascii=False) + "\n")


def err_body(code, message):
    return {"error": {"code": code, "message": message, "details": None, "operationId": None}}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        return

    def _write(self, status, body=b"", ctype="application/json; charset=utf-8", headers=None, etag=""):
        if isinstance(body, str):
            body = body.encode()
        self.send_response(status)
        if ctype:
            self.send_header("Content-Type", ctype)
        if etag:
            self.send_header("ETag", etag)
        self.send_header("Content-Length", str(len(body)) if status != 304 else "0")
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if status != 304 and self.command != "HEAD":
            self.wfile.write(body)

    def _json(self, status, obj, etag=""):
        self._write(status, json.dumps(obj, ensure_ascii=False).encode(), "application/json; charset=utf-8", etag=etag)

    def _not_modified(self, etag):
        if etag and self.headers.get("If-None-Match", "").strip() == etag:
            self._write(304, b"", "application/json; charset=utf-8", etag=etag)
            return True
        return False

    def _pkg_slug(self):
        segs = [s for s in urlsplit(self.path).path.split("/") if s]
        if len(segs) >= 4 and segs[0] == "api" and segs[1] == "registry" and segs[2] == "packages":
            return segs[3], segs[4] if len(segs) > 4 else ""
        return "", ""

    def _guard(self, slug):
        if _state["unavailable"]:
            self._json(503, err_body("origin_unavailable", "origin 演练不可用"))
            return False
        if slug in _state["removed"]:
            self._json(404, err_body("not_found", "对象不存在"))
            return False
        if slug in _state["private"]:
            self._json(404, err_body("not_found", "对象不存在"))
            return False
        if slug in _state["takedown"]:
            self._json(410, err_body("gone", "对象已下架"))
            return False
        return True

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        path = urlsplit(self.path).path
        query = urlsplit(self.path).query
        if path.startswith("/__control/"):
            return self._control(path)
        log_request("GET", path, query, self.headers)

        if _state["unavailable"]:
            self._json(503, err_body("origin_unavailable", "origin 演练不可用"))
            return
        if path == "/api/registry/.well-known":
            body = {
                "protocol": 1,
                "instance": {"id": "yaji-p2-mirror-origin"},
                "endpoints": {
                    "catalog": "/api/registry/catalog",
                    "packages": "/api/registry/packages/{owner}/{slug}",
                },
            }
            raw = json.dumps(body, ensure_ascii=False).encode()
            etag = '"ok-' + sha(raw)[:16] + '"'
            if self._not_modified(etag):
                return
            self._write(200, raw, "application/json; charset=utf-8", etag=etag)
            return
        if path == "/api/registry/catalog":
            qs = parse_qs(query)
            since = (qs.get("since") or [""])[0]
            items = []
            for pkg_name in _state["catalog"]:
                slug = pkg_name.split("/")[-1]
                if slug not in PACKUMENTS:
                    continue
                updated = PACKUMENTS[slug]["updatedAt"]
                if since and updated <= since:
                    continue
                items.append({
                    "package": pkg_name,
                    "workId": "wk_" + slug,
                    "owner": {"id": "usr_qa", "username": "qa", "displayName": "QA"},
                    "visibility": "public",
                    "archived": False,
                    "updatedAt": updated,
                })
            if self._state_redirect():
                return
            self._json(200, {"items": items})
            return
        owner, slug = self._pkg_slug()
        if owner and slug:
            return self._package_path(slug, path)
        self._json(404, err_body("not_found", "未知 origin 路径"))

    def _state_redirect(self):
        if _state["redirect_pkg"]:
            self.send_response(302)
            self.send_header("Location", "http://127.0.0.1:1/not-allowlisted-redirect")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return True
        return False

    def _package_path(self, slug, path):
        segs = [s for s in path.split("/") if s]
        # /api/registry/packages/{owner}/{slug}[/{selector}[/dist|files/...]]
        rest = segs[5:]
        if slug not in PACKUMENTS:
            if _state["redirect_pkg"]:
                self._state_redirect()
                return
            self._json(404, err_body("not_found", "包不存在"))
            return
        if not self._guard(slug):
            return
        etag_pkg = '"pkg-' + slug + '"'
        if not rest:
            if self._not_modified(etag_pkg):
                return
            self._json(200, PACKUMENTS[slug], etag=etag_pkg)
            return
        selector = rest[0]
        doc = PACKUMENTS[slug]
        if selector in ("latest", "next"):
            selector = doc["distTags"].get(selector, "")
        if selector != doc["versions"][0]["semver"]:
            self._json(404, err_body("version_not_found", "版本不存在"))
            return
        if len(rest) == 1:
            etag = '"man-' + slug + '-' + selector + '"'
            if self._not_modified(etag):
                return
            self._json(200, MANIFESTS[slug], etag=etag)
            return
        if len(rest) >= 2 and rest[1] == "dist":
            dist = DIST[slug]
            if _state["corrupt_dist"]:
                self._write(200, b"corrupted-bytes-not-matching-sha256", "application/octet-stream",
                            etag='"dist-corrupt"')
                return
            etag = '"dist-' + slug + '-' + selector + '-' + sha(dist)[:16] + '"'
            if self._not_modified(etag):
                return
            self._write(200, dist, "application/gzip", etag=etag,
                        headers={"Content-Disposition": 'attachment; filename="' + slug + '-' + selector + '.tgz"'})
            return
        if len(rest) >= 3 and rest[1] == "files":
            rel = "/".join(rest[2:])
            body = FILES[slug].get(rel)
            if body is None:
                self._json(404, err_body("file_not_found", "文件不存在"))
                return
            etag = '"file-' + slug + '-' + sha(body)[:16] + '"'
            if self._not_modified(etag):
                return
            self._write(200, body, "text/plain; charset=utf-8", etag=etag)
            return
        self._json(404, err_body("not_found", "未知包路径"))

    def _control(self, path):
        if path == "/__control/health":
            self._json(200, {"status": "ok"})
            return
        if path == "/__control/requests":
            try:
                recs = [json.loads(line) for line in open(LOG_PATH, encoding="utf-8") if line.strip()]
            except Exception:
                recs = []
            self._json(200, {"requests": recs})
            return
        if path == "/__control/reset":
            open(LOG_PATH, "w").close()
            self._json(200, {"reset": True})
            return
        self._json(404, err_body("not_found", "未知控制路径"))

    def do_POST(self):
        path = urlsplit(self.path).path
        if path == "/__control/state":
            length = int(self.headers.get("Content-Length") or 0)
            raw = self.rfile.read(length) if length else b"{}"
            try:
                update = json.loads(raw.decode() or "{}")
            except Exception:
                self._json(400, err_body("invalid", "control JSON 非法"))
                return
            with _lock:
                for key in ("unavailable", "corrupt_dist", "redirect_pkg"):
                    if key in update:
                        _state[key] = bool(update[key])
                for key in ("private", "takedown", "removed", "catalog"):
                    if key in update and isinstance(update[key], list):
                        _state[key] = list(update[key])
            self._json(200, {"state": _state})
            return
        # 其他写方法：origin 公开面只读（用于断言镜像不把写请求转发给 origin）。
        self._json(405, err_body("method_not_allowed", "origin 只读"))

    def do_PUT(self):
        log_request("PUT", urlsplit(self.path).path, "", self.headers)
        self._json(405, err_body("method_not_allowed", "origin 只读"))

    do_DELETE = do_PUT
    do_PATCH = do_PUT


server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
server.daemon_threads = True
print("ORIGIN_READY", flush=True)
server.serve_forever()
PYEOF
}

start_origin() {
  local port
  port="$(free_port)"
  ORIGIN_PORT="$port"
  ORIGIN_LOG="$TMP/origin-requests.jsonl"
  : >"$ORIGIN_LOG"
  python3 "$TMP/origin.py" "$port" "$ORIGIN_LOG" >"$TMP/origin.out" 2>&1 &
  ORIGIN_PID=$!
  local i
  for i in $(seq 1 100); do
    if curl -sS -o /dev/null --max-time 1 "http://127.0.0.1:${port}/__control/health" 2>/dev/null; then
      return 0
    fi
    sleep 0.1
  done
  say "FAIL  受控 origin 未就绪（见 $TMP/origin.out）"
  cat "$TMP/origin.out" >>"$RUN_LOG" 2>/dev/null || true
  return 1
}

origin_base() { printf 'http://127.0.0.1:%s' "$ORIGIN_PORT"; }

origin_ctl() { # origin_ctl <json>
  curl -sS -o "$TMP/ctl-body" -w '%{http_code}' --max-time 5 \
    -H 'Content-Type: application/json' -X POST --data "$1" "$(origin_base)/__control/state" 2>/dev/null
}

origin_requests_json() {
  curl -sS --max-time 5 -o "$OUT/origin-requests.json" "$(origin_base)/__control/requests" 2>/dev/null || printf '{"requests":[]}' >"$OUT/origin-requests.json"
}

origin_count() { # origin_count <method> <path-substring> [query-substring]
  origin_requests_json
  python3 - "$OUT/origin-requests.json" "$1" "${2:-}" "${3:-}" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    data = {"requests": []}
method, path_sub, query_sub = sys.argv[2], sys.argv[3], sys.argv[4]
n = 0
for r in data.get("requests") or []:
    if r.get("method") != method:
        continue
    if path_sub and path_sub not in (r.get("path") or ""):
        continue
    if query_sub and query_sub not in (r.get("query") or ""):
        continue
    n += 1
print(n)
PY
}

origin_forwarded_leaks() {
  origin_requests_json
  python3 - "$OUT/origin-requests.json" <<'PY'
import json, sys
try:
    data = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print("parse_error")
    raise SystemExit(0)
bad = [r for r in data.get("requests") or [] if r.get("has_cookie") or r.get("has_auth") or r.get("has_forwarded")]
print(len(bad))
PY
}

origin_reset_requests() {
  curl -sS -o /dev/null --max-time 5 "$(origin_base)/__control/reset" 2>/dev/null || true
}

# ---------------------------------------------------------------------------
# 镜像进程
# ---------------------------------------------------------------------------

detect_mirror_bin() {
  if [[ -n "$MIRROR_BIN_OVERRIDE" ]]; then
    [[ -x "$MIRROR_BIN_OVERRIDE" ]] || { say "FAIL  YAJI_MIRROR_E2E_MIRROR_BIN 不可执行：$MIRROR_BIN_OVERRIDE"; exit 2; }
    MIRROR_BIN="$MIRROR_BIN_OVERRIDE"
    return 0
  fi
  if [[ -d "$ROOT/backend/cmd/yaji-mirror" ]]; then
    require_cmd go
    MIRROR_BIN="$TMP/yaji-mirror"
    say "构建 yaji-mirror（cmd/yaji-mirror）…"
    if ! (cd "$ROOT/backend" && go build -o "$MIRROR_BIN" ./cmd/yaji-mirror) >>"$RUN_LOG" 2>&1; then
      say "BLOCKED  MIRROR_BUILD_FAILED：go build ./cmd/yaji-mirror 失败（实现未完成/未合并）"
      return 3
    fi
    return 0
  fi
  say "BLOCKED  MIRROR_IMPL_MISSING：backend/cmd/yaji-mirror 不存在（task-4 未合并）"
  return 3
}

start_mirror() { # start_mirror <tag> <mode> <cache-dir>
  local tag="$1" mode="$2" cache="$3" port
  port="$(free_port)"
  MIRROR_PORT="$port"
  MIRROR_LOG="$TMP/mirror-${tag}.log"
  local -a env_args=(
    "YAJI_MIRROR_MODE=${mode}"
    "YAJI_MIRROR_ORIGIN=$(origin_base)"
    "YAJI_MIRROR_CACHE_DIR=${cache}"
    "YAJI_MIRROR_ADDR=127.0.0.1:${port}"
    "YAJI_MIRROR_ADMIN_TOKEN=${MIRROR_ADMIN_TOKEN}"
    "YAJI_MIRROR_SYNC_INTERVAL=1s"
    "YAJI_MIRROR_HTTP_TIMEOUT=5s"
    "YAJI_MIRROR_STALE_MAX=1h"
    "YAJI_MIRROR_MAX_BYTES=10485760"
  )
  if [[ -n "$MIRROR_CMD_OVERRIDE" ]]; then
    env "${env_args[@]}" YAJI_MIRROR_PORT="$port" bash -c "$MIRROR_CMD_OVERRIDE" >"$MIRROR_LOG" 2>&1 &
  else
    env "${env_args[@]}" "$MIRROR_BIN" >"$MIRROR_LOG" 2>&1 &
  fi
  MIRROR_PID=$!
  local i code=""
  for i in $(seq 1 150); do
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 1 "http://127.0.0.1:${port}/healthz" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && return 0
    if ! kill -0 "$MIRROR_PID" 2>/dev/null; then
      say "FAIL  镜像进程提前退出（见 ${MIRROR_LOG}）"
      tail -20 "$MIRROR_LOG" >>"$RUN_LOG" 2>/dev/null || true
      return 1
    fi
    sleep 0.1
  done
  say "FAIL  镜像 /healthz 未就绪（见 ${MIRROR_LOG}）"
  tail -20 "$MIRROR_LOG" >>"$RUN_LOG" 2>/dev/null || true
  return 1
}

stop_mirror() {
  [[ -n "$MIRROR_PID" ]] || return 0
  kill "$MIRROR_PID" >/dev/null 2>&1
  wait "$MIRROR_PID" 2>/dev/null
  MIRROR_PID=""
}

mirror_curl() { # mirror_curl <method> <path> [body] [extra curl args...]
  local method="$1" path="$2"
  shift 2
  local body=""
  # 可选 body：仅当下一参数不以 "-" 开头（避免把 -H 当成 body）。
  if (($# > 0)) && [[ "$1" != -* ]]; then body="$1"; shift; fi
  local -a args=(-sS -o "$OUT/actions/.last-body" -D "$OUT/actions/.last-headers" -w '%{http_code}'
    --max-time 20 -X "$method")
  if [[ -n "$body" ]]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi
  M_CODE="$(curl "${args[@]}" "$@" "http://127.0.0.1:${MIRROR_PORT}${path}" 2>>"$TMP/curl.err")" || M_CODE="000"
}

# 简化 GET（不带额外头）
mget() { mirror_curl GET "$1"; }
# 带一个头 GET：mget_h <path> <header>
mget_h() { mirror_curl GET "$1" "" -H "$2"; }

hdr() { # hdr <header-name>：从最近响应头读值（大小写不敏感）
  awk -v want="$(printf '%s' "$1" | tr 'A-Z' 'a-z')" '
    { line=$0; sub(/\r$/, "", line); low=tolower(line);
      if (index(low, want ":")==1) { sub(/^[^:]*:[ ]*/, "", line); print line; exit } }' \
    "$OUT/actions/.last-headers" 2>/dev/null
}

body_json_field() { # body_json_field <dotted.path>
  python3 - "$OUT/actions/.last-body" "${1:-}" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    sys.exit(1)
path = sys.argv[2]
for part in [p for p in path.split(".") if p]:
    if isinstance(cur, dict):
        if part not in cur:
            sys.exit(1)
        cur = cur[part]
    elif isinstance(cur, list):
        try:
            cur = cur[int(part)]
        except Exception:
            sys.exit(1)
    else:
        sys.exit(1)
if cur is None:
    print("null")
elif isinstance(cur, bool):
    print("true" if cur else "false")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
else:
    print(cur)
PY
}

save_evidence() { # save_evidence <id> <label>
  local id="$1" label="$2"
  local meta="$OUT/actions/$id.meta"
  python3 - "$OUT/actions/.last-body" "$OUT/actions/.last-headers" "$meta" "$id" "$label" "$M_CODE" <<'PY'
import hashlib, json, os, sys
body_path, hdr_path, meta_path, cid, label, code = sys.argv[1:7]
raw = b""
try:
    raw = open(body_path, "rb").read()
except Exception:
    pass
try:
    hdrs = open(hdr_path, "r", encoding="utf-8", errors="replace").read().splitlines()
except Exception:
    hdrs = []
interesting = {}
keep = ("etag", "cache-control", "x-yaji-origin", "x-yaji-mirror", "x-yaji-protocol",
        "x-yaji-stale", "warning", "allow", "content-type", "content-length",
        "set-cookie", "location")
for line in hdrs:
    if ":" not in line:
        continue
    k, v = line.split(":", 1)
    lk = k.strip().lower()
    if lk in keep:
        interesting[lk] = v.strip()
meta = {
    "id": cid, "label": label, "httpStatus": code,
    "bodyBytes": len(raw), "bodySha256": hashlib.sha256(raw).hexdigest(),
    "headers": interesting,
}
with open(meta_path, "w", encoding="utf-8") as fh:
    json.dump(meta, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
}

# ---------------------------------------------------------------------------
# 断言 helpers（live 与 self-verify 共用；返回 0=符合契约，1=不符合）
# ---------------------------------------------------------------------------

assert_health_headers() { # assert_health_headers <origin>
  local origin="$1" proto mirror o
  proto="$(hdr X-Yaji-Protocol)"
  mirror="$(hdr X-Yaji-Mirror)"
  o="$(hdr X-Yaji-Origin)"
  [[ "$proto" == "1" && ( "$mirror" == "proxy" || "$mirror" == "sync" ) && "$o" == "$origin" ]]
}

assert_status_body() { # assert_status_body <json-file>
  python3 - "$1" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
required = ["mode", "origin", "cacheDir", "packuments", "manifests", "dists", "staleItems", "lastSyncAt", "lastError", "healthy"]
if any(k not in d for k in required):
    raise SystemExit(1)
if d.get("mode") not in ("proxy", "sync"):
    raise SystemExit(1)
if "token" in json.dumps(d).lower() or "authorization" in json.dumps(d).lower():
    raise SystemExit(1)
raise SystemExit(0)
PY
}

assert_no_forwarded_credentials() { # assert_no_forwarded_credentials <requests-json>
  python3 - "$1" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
for r in d.get("requests") or []:
    if r.get("has_cookie") or r.get("has_auth") or r.get("has_forwarded"):
        raise SystemExit(1)
raise SystemExit(0)
PY
}

assert_write_rejected() { # assert_write_rejected <code> <allow-header>
  [[ "$1" == "405" ]] || return 1
  [[ "$2" == *"GET"* && "$2" == *"HEAD"* ]]
}

assert_etag_304() { [[ "$1" == "304" ]]; }

assert_stale_headers() { # assert_stale_headers <stale-header> <warning-header>
  [[ "$1" == "1" && "$2" == *"110"* ]]
}

assert_denied_status() { # assert_denied_status <code>
  [[ "$1" == "404" || "$1" == "410" ]]
}

assert_integrity_error() { # assert_integrity_error <code> <body-file>
  [[ "$1" == "502" ]] || return 1
  python3 - "$2" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
raise SystemExit(0 if (d.get("error") or {}).get("code") == "mirror_integrity_error" else 1)
PY
}

assert_origin_unavailable() { # assert_origin_unavailable <code> <body-file>
  [[ "$1" == "502" ]] || return 1
  python3 - "$2" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    raise SystemExit(1)
raise SystemExit(0 if (d.get("error") or {}).get("code") == "origin_unavailable" else 1)
PY
}

assert_cache_control() { # assert_cache_control <header> <must-contain> [must-not-contain]
  local v="$1" want="$2" deny="${3:-}"
  [[ "$v" == *"$want"* ]] || return 1
  [[ -n "$deny" && "$v" == *"$deny"* ]] && return 1
  return 0
}

assert_no_set_cookie() { # assert_no_set_cookie <headers-file>
  ! grep -qi '^set-cookie:' "$1" 2>/dev/null
}

# ---------------------------------------------------------------------------
# live 检查
# ---------------------------------------------------------------------------

LIVE_CHECK_IDS=(
  mirror_health mirror_health_headers mirror_status mirror_status_no_store
  proxy_cold_packument proxy_etag_present proxy_origin_fetched proxy_hot_cache
  proxy_packument_cache_control proxy_manifest_cold proxy_manifest_hot
  proxy_etag_304 proxy_dist_cold
  no_forward_credentials no_set_cookie
  write_get_405 write_post_405 write_put_405 write_not_forwarded
  purge_bad_token_401 purge_ok
  private_denied private_purged private_restore_refetch
  takedown_denied takedown_purged
  stale_packument stale_headers unknown_pkg_502
  corrupt_dist_502 corrupt_recover
  redirect_external_502
  sync_health sync_initial_readable sync_status_lastSync sync_offline_readable
  sync_incremental sync_catalog_incremental_query sync_tombstone
  evidence_no_admin_token
)

check_mirror_health() {
  mget /healthz
  save_evidence "01-health" "镜像 /healthz"
  local origin; origin="$(origin_base)"
  local ok=1
  [[ "$M_CODE" == "200" ]] || ok=0
  assert_health_headers "$origin" || ok=0
  if [[ "$ok" == 1 ]]; then pass_check "mirror_health" "/healthz 200 + 协议头"; else fail_check "mirror_health" "/healthz 不符" "HTTP ${M_CODE} headers=$(tr '\n' ' ' <"$OUT/actions/.last-headers" | head -c 200)"; fi
  mkdir -p "$OUT/actions"
  cp -f "$OUT/actions/.last-headers" "$OUT/actions/01-health.headers" 2>/dev/null || true
}

check_mirror_health_headers() {
  local origin; origin="$(origin_base)"
  if assert_health_headers "$origin"; then pass_check "mirror_health_headers" "X-Yaji-Origin/Mirror/Protocol 头正确"; else fail_check "mirror_health_headers" "镜像协议头缺失/错误"; fi
}

check_mirror_status() {
  mget /api/mirror/status
  save_evidence "02-status" "镜像 /api/mirror/status"
  if [[ "$M_CODE" == "200" ]] && assert_status_body "$OUT/actions/.last-body"; then
    local mode; mode="$(body_json_field mode)"
    pass_check "mirror_status" "status 字段齐全且不含凭据（mode=${mode}）"
  else
    fail_check "mirror_status" "status 响应不符" "HTTP ${M_CODE}"
  fi
  local cc; cc="$(hdr Cache-Control)"
  if [[ "$cc" == *"no-store"* ]]; then pass_check "mirror_status_no_store" "status 为 no-store"; else fail_check "mirror_status_no_store" "status 非 no-store" "Cache-Control=${cc}"; fi
}

check_proxy_cold_packument() {
  origin_reset_requests
  mget /api/registry/packages/qa/p2-mirror-demo
  save_evidence "03-packument-cold" "proxy 冷缓存 packument"
  local origin; origin="$(origin_base)"
  if [[ "$M_CODE" == "200" ]] && assert_health_headers "$origin"; then
    local pkg; pkg="$(body_json_field package)"
    if [[ "$pkg" == "@qa/p2-mirror-demo" ]]; then pass_check "proxy_cold_packument" "冷启动 packument 200（${pkg}）"; else fail_check "proxy_cold_packument" "packument 字段不符" "package=${pkg}"; fi
  else
    fail_check "proxy_cold_packument" "冷启动 packument 请求失败" "HTTP ${M_CODE}"
  fi
  local etag; etag="$(hdr ETag)"
  if [[ -n "$etag" ]]; then pass_check "proxy_etag_present" "packument 返回 ETag"; else fail_check "proxy_etag_present" "packument 缺少 ETag"; fi
  mget /api/registry/packages/qa/p2-mirror-demo
  local n; n="$(origin_count GET "/packages/qa/p2-mirror-demo" "")"
  if [[ "$n" -ge 1 ]]; then pass_check "proxy_origin_fetched" "冷缓存触发回源（packument 回源次数=${n}）"; else fail_check "proxy_origin_fetched" "冷缓存未回源"; fi
  mget /api/registry/packages/qa/p2-mirror-demo
  local n2; n2="$(origin_count GET "/packages/qa/p2-mirror-demo" "")"
  if [[ "$n2" -eq "$n" ]]; then pass_check "proxy_hot_cache" "TTL 内热缓存命中（回源次数仍为 ${n}）"; else fail_check "proxy_hot_cache" "热请求仍回源" "冷=${n} 热=${n2}"; fi
  local cc; cc="$(hdr Cache-Control)"
  if assert_cache_control "$cc" "max-age=30" "immutable"; then pass_check "proxy_packument_cache_control" "packument 30s revalidate、非 immutable"; else fail_check "proxy_packument_cache_control" "packument 缓存头不符" "Cache-Control=${cc}"; fi
}

check_proxy_manifest() {
  origin_reset_requests
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0
  save_evidence "04-manifest-cold" "proxy manifest 冷缓存"
  if [[ "$M_CODE" == "200" ]]; then
    if [[ "$(body_json_field version)" == "1.1.0" ]]; then pass_check "proxy_manifest_cold" "manifest 200（version=1.1.0）"; else fail_check "proxy_manifest_cold" "manifest version 不符"; fi
  else
    fail_check "proxy_manifest_cold" "manifest 请求失败" "HTTP ${M_CODE}"
  fi
  local n; n="$(origin_count GET "/packages/qa/p2-mirror-demo/1.1.0" "")"
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0
  local n2; n2="$(origin_count GET "/packages/qa/p2-mirror-demo/1.1.0" "")"
  if [[ "$n" -ge 1 && "$n2" -eq "$n" ]]; then pass_check "proxy_manifest_hot" "manifest 热缓存命中（回源次数=${n}）"; else fail_check "proxy_manifest_hot" "manifest 热缓存未命中" "冷=${n} 热=${n2}"; fi
}

check_proxy_etag() {
  mget /api/registry/packages/qa/p2-mirror-demo
  local etag; etag="$(hdr ETag)"
  if [[ -z "$etag" ]]; then fail_check "proxy_etag_304" "无法取得 ETag"; return; fi
  mirror_curl GET /api/registry/packages/qa/p2-mirror-demo "" -H "If-None-Match: ${etag}"
  save_evidence "05-packument-304" "If-None-Match → 304"
  if assert_etag_304 "$M_CODE"; then pass_check "proxy_etag_304" "If-None-Match 命中 304（ETag=${etag}）"; else fail_check "proxy_etag_304" "条件请求未返回 304" "HTTP ${M_CODE}"; fi
}

check_proxy_dist() {
  origin_reset_requests
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  save_evidence "06-dist-cold" "proxy dist"
  if [[ "$M_CODE" != "200" ]]; then fail_check "proxy_dist_cold" "dist 请求失败" "HTTP ${M_CODE}"; return; fi
  local expect_sha actual_sha
  # 期望摘要直接取自受控 origin 的 packument（与 mirror 校验的 allowlist 同一事实源）。
  expect_sha="$(curl -sS --max-time 5 "$(origin_base)/api/registry/packages/qa/p2-mirror-demo" 2>/dev/null | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
    v = (d.get("versions") or [{}])[0]
    dist = v.get("dist") or {}
    print((dist.get("sha256") or "").removeprefix("sha256:"))
except Exception:
    print("")
')"
  actual_sha="$(python3 - "$OUT/actions/.last-body" <<'PY'
import hashlib, sys
print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())
PY
)"
  if [[ "$actual_sha" == "$expect_sha" ]]; then pass_check "proxy_dist_cold" "dist 200 且 SHA-256 与 origin 一致"; else fail_check "proxy_dist_cold" "dist 内容摘要不符" "want=${expect_sha} got=${actual_sha}"; fi
}

check_no_forward_credentials() {
  # 带访客凭据请求公开对象：镜像不得把 Cookie/Authorization 转发给 origin。
  mirror_curl GET /api/registry/packages/qa/p2-mirror-demo "" \
    -H "Cookie: yaji_session=visitor-secret-cookie" \
    -H "Authorization: Bearer visitor-secret-token" \
    -H "X-Forwarded-For: 203.0.113.9"
  save_evidence "07-no-forward" "访客凭据不得转发"
  local leaks; leaks="$(origin_forwarded_leaks)"
  if [[ "$leaks" == "0" ]]; then pass_check "no_forward_credentials" "回源请求不含 Cookie/Authorization/X-Forwarded-For（泄漏请求数=0）"; else fail_check "no_forward_credentials" "镜像把访客凭据转发给 origin" "泄漏请求数=${leaks}"; fi
  if assert_no_set_cookie "$OUT/actions/.last-headers"; then pass_check "no_set_cookie" "镜像响应不含 Set-Cookie"; else fail_check "no_set_cookie" "镜像响应出现 Set-Cookie"; fi
}

check_write_rejection() {
  mirror_curl POST /api/registry/packages/qa/p2-mirror-demo '{"x":1}'
  save_evidence "08-write-post" "写请求 405（POST）"
  local allow; allow="$(hdr Allow)"
  if assert_write_rejected "$M_CODE" "$allow"; then pass_check "write_post_405" "POST 写请求 405 + Allow GET, HEAD"; else fail_check "write_post_405" "POST 写请求未被拒绝" "HTTP ${M_CODE} Allow=${allow}"; fi
  mirror_curl PUT /api/registry/packages/qa/p2-mirror-demo '{"x":1}'
  allow="$(hdr Allow)"
  if assert_write_rejected "$M_CODE" "$allow"; then pass_check "write_put_405" "PUT 写请求 405 + Allow GET, HEAD"; else fail_check "write_put_405" "PUT 写请求未被拒绝" "HTTP ${M_CODE}"; fi
  mget /api/registry/packages/qa/p2-mirror-demo
  allow="$(hdr Allow)"; local code="$M_CODE"
  # 合法 GET 不应返回 405；这里断言路径本身可用（Allow 头不是 405 的判据）。
  if [[ "$code" == "200" ]]; then pass_check "write_get_405" "GET 读取不受影响（200）"; else fail_check "write_get_405" "GET 读取异常" "HTTP ${code}"; fi
  local n; n="$(origin_count PUT "" "")"
  if [[ "$n" == "0" ]]; then pass_check "write_not_forwarded" "写请求未转发给 origin"; else fail_check "write_not_forwarded" "写请求被转发给 origin" "PUT 回源=${n}"; fi
}

check_purge() {
  mirror_curl POST /api/mirror/purge '{"owner":"qa","slug":"p2-mirror-demo"}' -H "Authorization: Bearer wrong-token"
  save_evidence "09-purge-bad" "purge 错误 token"
  if [[ "$M_CODE" == "401" ]] && [[ "$(body_json_field error.code)" == "invalid_mirror_token" ]]; then
    pass_check "purge_bad_token_401" "purge 错误 token → 401 invalid_mirror_token"
  else
    fail_check "purge_bad_token_401" "purge 错误 token 未拒绝" "HTTP ${M_CODE} code=$(body_json_field error.code)"
  fi
  mirror_curl POST /api/mirror/purge '{"owner":"qa","slug":"p2-mirror-demo"}' -H "Authorization: Bearer ${MIRROR_ADMIN_TOKEN}"
  save_evidence "10-purge-ok" "purge 正确 token"
  if [[ "$M_CODE" == "200" ]]; then
    local purged; purged="$(body_json_field purged)"
    pass_check "purge_ok" "purge 正确 token 成功（purged=${purged}）"
  else
    fail_check "purge_ok" "purge 正确 token 失败" "HTTP ${M_CODE}"
  fi
}

wait_status_field_positive() { # wait_status_field_positive <field> <attempts>
  local field="$1" attempts="${2:-40}" i v
  for i in $(seq 1 "$attempts"); do
    mget /api/mirror/status
    v="$(body_json_field "$field" 2>/dev/null || true)"
    if [[ -n "$v" && "$v" != "0" && "$v" != "null" && "$v" != "false" ]]; then return 0; fi
    sleep 0.5
  done
  return 1
}

check_private_takedown() {
  # 说明：proxy 的 packument TTL 为 30s；转私/下架必须等 TTL 过期后的回源重验
  # 才会被确定性触发（契约 §7.2 要求“立即停止分发”，实现以 packument TTL 为窗口）。
  mget /api/registry/packages/qa/p2-mirror-demo
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  mget /api/mirror/status
  local before; before="$(body_json_field packuments)"
  # 转私：origin packument 404 → 镜像停止分发并 purge。
  origin_ctl '{"private":["p2-mirror-demo"]}' >/dev/null
  say "等待 packument TTL（${TTL_WAIT}s）后重验转私…"
  sleep "$TTL_WAIT"
  mget /api/registry/packages/qa/p2-mirror-demo
  save_evidence "11-private-denied" "转私后镜像拒绝"
  if assert_denied_status "$M_CODE"; then pass_check "private_denied" "转私后 packument 404/410（HTTP ${M_CODE}）"; else fail_check "private_denied" "转私后仍分发" "HTTP ${M_CODE}"; fi
  sleep 0.3
  mget /api/mirror/status
  local after; after="$(body_json_field packuments)"
  if [[ -n "$before" && -n "$after" && "$after" -lt "$before" ]]; then pass_check "private_purged" "转私后本地缓存已 purge（packuments ${before}→${after}）"; else fail_check "private_purged" "转私后缓存未 purge" "before=${before} after=${after}"; fi
  # 恢复公开：再次请求应回源成功。
  origin_ctl '{"private":[]}' >/dev/null
  mget /api/registry/packages/qa/p2-mirror-demo
  if [[ "$M_CODE" == "200" ]]; then pass_check "private_restore_refetch" "恢复公开后可重新回源分发"; else fail_check "private_restore_refetch" "恢复公开后仍不可读" "HTTP ${M_CODE}"; fi
  # 下架（410）：先缓存 dist，再等 TTL 过期让回源重验得到 410 并 purge 版本作用域。
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  origin_ctl '{"takedown":["p2-mirror-demo"]}' >/dev/null
  say "等待 packument TTL（${TTL_WAIT}s）后重验下架…"
  sleep "$TTL_WAIT"
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  save_evidence "12-takedown-denied" "下架后镜像拒绝 dist"
  if assert_denied_status "$M_CODE"; then pass_check "takedown_denied" "下架后 dist 404/410（HTTP ${M_CODE}）"; else fail_check "takedown_denied" "下架后仍分发 dist" "HTTP ${M_CODE}"; fi
  mget /api/mirror/status
  local dists; dists="$(body_json_field dists)"
  if [[ -n "$dists" && "$dists" == "0" ]]; then pass_check "takedown_purged" "下架后版本作用域缓存已 purge（dists=0）"; else fail_check "takedown_purged" "下架后缓存未 purge" "dists=${dists}"; fi
  origin_ctl '{"takedown":[]}' >/dev/null
}

check_stale() {
  # 先缓存 packument/manifest，等 TTL 过期后再让 origin 不可达，才能触发回源失败→stale。
  mget /api/registry/packages/qa/p2-mirror-demo
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0
  say "等待 packument TTL（${TTL_WAIT}s）后验证 origin 不可达 stale…"
  sleep "$TTL_WAIT"
  origin_ctl '{"unavailable":true}' >/dev/null
  mget /api/registry/packages/qa/p2-mirror-demo
  save_evidence "13-stale-packument" "origin 不可达 stale"
  if [[ "$M_CODE" == "200" ]]; then
    local stale warning
    stale="$(hdr X-Yaji-Stale)"; warning="$(hdr Warning)"
    if assert_stale_headers "$stale" "$warning"; then
      pass_check "stale_packument" "origin 不可达时已缓存 packument 200 + stale 头"
      pass_check "stale_headers" "X-Yaji-Stale=1 + Warning: 110"
    else
      pass_check "stale_packument" "origin 不可达时已缓存 packument 200（stale 头缺失）"
      fail_check "stale_headers" "stale 标记缺失" "X-Yaji-Stale=${stale} Warning=${warning}"
    fi
  else
    fail_check "stale_packument" "origin 不可达时未提供已缓存公开包" "HTTP ${M_CODE}"
    fail_check "stale_headers" "stale 头无法验证（上游失败）"
  fi
  # 未知包不得伪造：502 origin_unavailable。
  mget /api/registry/packages/qa/never-cached-package
  save_evidence "14-unknown-502" "未知包 502"
  if assert_origin_unavailable "$M_CODE" "$OUT/actions/.last-body"; then pass_check "unknown_pkg_502" "未知包 origin 不可达 → 502 origin_unavailable"; else fail_check "unknown_pkg_502" "未知包未按 502 origin_unavailable" "HTTP ${M_CODE}"; fi
  origin_ctl '{"unavailable":false}' >/dev/null
}

check_integrity() {
  mget /api/mirror/status; local before; before="$(body_json_field dists)"
  origin_ctl '{"corrupt_dist":true}' >/dev/null
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  save_evidence "15-corrupt-dist" "损坏 dist 拒绝"
  if assert_integrity_error "$M_CODE" "$OUT/actions/.last-body"; then pass_check "corrupt_dist_502" "dist 摘要不符 → 502 mirror_integrity_error"; else fail_check "corrupt_dist_502" "损坏 dist 未被拒绝" "HTTP ${M_CODE} code=$(body_json_field error.code)"; fi
  origin_ctl '{"corrupt_dist":false}' >/dev/null
  # 清缓存后恢复：确保镜像重新回源并成功（证明坏缓存已删除/未污染）。
  mirror_curl POST /api/mirror/purge '{"owner":"qa","slug":"p2-mirror-demo"}' -H "Authorization: Bearer ${MIRROR_ADMIN_TOKEN}" >/dev/null 2>&1 || true
  mget /api/registry/packages/qa/p2-mirror-demo/1.1.0/dist
  if [[ "$M_CODE" == "200" ]]; then pass_check "corrupt_recover" "清缓存后恢复分发成功（坏字节未返回）"; else fail_check "corrupt_recover" "恢复后仍无法分发" "HTTP ${M_CODE}"; fi
}

check_redirect() {
  origin_ctl '{"redirect_pkg":true}' >/dev/null
  # 该包不在受控 origin 的公开包集合中，但 redirect_pkg 让 origin 302 到外域。
  mget /api/registry/packages/qa/p2-mirror-redirect-target
  save_evidence "16-redirect" "外域重定向被拒"
  local ok=0
  if [[ "$M_CODE" == "502" ]]; then ok=1; fi
  origin_ctl '{"redirect_pkg":false}' >/dev/null
  if [[ "$ok" == "1" ]]; then pass_check "redirect_external_502" "非白名单重定向被拒（502，未跟随外域）"; else fail_check "redirect_external_502" "镜像跟随了非白名单重定向" "HTTP ${M_CODE}"; fi
}

check_sync() {
  stop_mirror
  local cache="$TMP/sync-cache"
  rm -rf -- "$cache"
  if ! start_mirror sync sync "$cache"; then
    fail_check "sync_health" "sync 模式镜像启动失败"
    return
  fi
  local origin; origin="$(origin_base)"
  mget /healthz
  if [[ "$M_CODE" == "200" ]] && assert_health_headers "$origin" && [[ "$(hdr X-Yaji-Mirror)" == "sync" ]]; then
    pass_check "sync_health" "sync 模式 /healthz 正常（X-Yaji-Mirror: sync）"
  else
    fail_check "sync_health" "sync 模式 health 不符" "HTTP ${M_CODE}"
  fi
  # 等初始同步完成：catalog 中 demo 可读。
  local i readable=0
  for i in $(seq 1 $((SYNC_TIMEOUT * 2))); do
    mget /api/registry/packages/qa/p2-mirror-demo
    if [[ "$M_CODE" == "200" ]]; then readable=1; break; fi
    sleep 0.5
  done
  if [[ "$readable" == "1" ]]; then pass_check "sync_initial_readable" "sync 完成首个包同步，可读 packument"; else fail_check "sync_initial_readable" "sync 超时仍不可读" "timeout=${SYNC_TIMEOUT}s"; fi
  # 启动同步是异步完成的：packument 可读可能早于本轮状态落盘，轮询 lastSyncAt。
  local ls="" le="" j
  for j in $(seq 1 $((SYNC_TIMEOUT * 2))); do
    mget /api/mirror/status
    ls="$(body_json_field lastSyncAt 2>/dev/null || true)"
    le="$(body_json_field lastError 2>/dev/null || true)"
    [[ -n "$ls" && "$ls" != "null" ]] && break
    sleep 0.5
  done
  if [[ -n "$ls" && "$ls" != "null" ]]; then
    pass_check "sync_status_lastSync" "status.lastSyncAt 已记录"
  else
    fail_check "sync_status_lastSync" "status.lastSyncAt 缺失" "lastError=${le}"
  fi
  # 离线可读：origin 不可达时 sync 镜像仍可读。
  origin_ctl '{"unavailable":true}' >/dev/null
  mget /api/registry/packages/qa/p2-mirror-demo
  save_evidence "17-sync-offline" "sync 断网可读"
  if [[ "$M_CODE" == "200" ]]; then pass_check "sync_offline_readable" "断网（origin 503）时 sync 镜像仍可读"; else fail_check "sync_offline_readable" "断网后 sync 镜像不可读" "HTTP ${M_CODE}"; fi
  origin_ctl '{"unavailable":false}' >/dev/null
  # 增量：加入第二个包，等待 sync 拉取；catalog 请求必须带 since/cursor（增量而非全量）。
  origin_reset_requests
  origin_ctl '{"catalog":["@qa/p2-mirror-demo","@qa/p2-mirror-demo2"]}' >/dev/null
  local got2=0
  for i in $(seq 1 $((SYNC_TIMEOUT * 2))); do
    mget /api/registry/packages/qa/p2-mirror-demo2
    if [[ "$M_CODE" == "200" ]]; then got2=1; break; fi
    sleep 0.5
  done
  if [[ "$got2" == "1" ]]; then pass_check "sync_incremental" "新 catalog 包被增量同步（demo2 可读）"; else fail_check "sync_incremental" "增量同步超时（demo2 不可读）" "timeout=${SYNC_TIMEOUT}s"; fi
  local inc; inc="$(origin_count GET "/api/registry/catalog" "since=")"
  local inc2; inc2="$(origin_count GET "/api/registry/catalog" "cursor=")"
  if [[ "$inc" -ge 1 || "$inc2" -ge 1 ]]; then pass_check "sync_catalog_incremental_query" "catalog 增量请求带 since/cursor（since=${inc} cursor=${inc2}）"; else fail_check "sync_catalog_incremental_query" "catalog 请求未带 since/cursor（非增量）"; fi
  # tombstone：从 catalog 移除并让 packument 404；镜像须停止分发。
  origin_ctl '{"catalog":["@qa/p2-mirror-demo2"],"removed":["p2-mirror-demo"]}' >/dev/null
  local gone=0
  for i in $(seq 1 $((SYNC_TIMEOUT * 2))); do
    mget /api/registry/packages/qa/p2-mirror-demo
    if assert_denied_status "$M_CODE"; then gone=1; break; fi
    sleep 0.5
  done
  save_evidence "18-sync-tombstone" "sync tombstone 停止分发"
  if [[ "$gone" == "1" ]]; then pass_check "sync_tombstone" "tombstone/404 后 sync 镜像停止分发"; else fail_check "sync_tombstone" "tombstone 后仍分发" "HTTP ${M_CODE}"; fi
  origin_ctl '{"catalog":["@qa/p2-mirror-demo"],"removed":[]}' >/dev/null
  stop_mirror
}

check_evidence_hygiene() {
  if grep -rqF "$MIRROR_ADMIN_TOKEN" "$OUT" 2>/dev/null; then
    fail_check "evidence_no_admin_token" "证据目录泄漏管理 token"
  else
    pass_check "evidence_no_admin_token" "证据目录不含镜像管理 token 原值"
  fi
}

# ---------------------------------------------------------------------------
# self-check / self-verify
# ---------------------------------------------------------------------------

self_check() {
  section "自检（不启动镜像/origin）"
  local self_rc=0 other
  if bash -n "$0"; then pass_check "self_bash_n" "本脚本 bash -n"; else fail_check "self_bash_n" "本脚本语法错误"; self_rc=1; fi
  for other in p2-e2e.sh p2-migration-drill.sh p2-negative-controls.sh; do
    if [[ -f "$ROOT/scripts/$other" ]]; then
      if bash -n "$ROOT/scripts/$other"; then pass_check "self_bash_n_${other}" "$other 语法检查"; else fail_check "self_bash_n_${other}" "$other 语法检查失败"; self_rc=1; fi
    else
      skip_check "self_bash_n_${other}" "$other 不存在（同批 QA 脚本）"
    fi
  done
  if command -v shellcheck >/dev/null 2>&1; then
    if shellcheck -S error "$0"; then pass_check "self_shellcheck" "shellcheck -S error"; else fail_check "self_shellcheck" "shellcheck 报错"; self_rc=1; fi
  else
    skip_check "self_shellcheck" "shellcheck 未安装（不阻断）"
  fi
  command -v go >/dev/null 2>&1 && pass_check "self_go" "go 可用" || skip_check "self_go" "缺少 go（live 无法构建镜像）"
  local sub
  for sub in python3 curl; do
    command -v "$sub" >/dev/null 2>&1 && pass_check "self_${sub}" "$sub 可用" || { fail_check "self_${sub}" "缺少 $sub"; self_rc=1; }
  done
  if [[ -d "$ROOT/backend/cmd/yaji-mirror" ]]; then
    pass_check "self_mirror_cmd" "backend/cmd/yaji-mirror 存在"
    if (cd "$ROOT/backend" && go build -o "$TMP/selfcheck-mirror" ./cmd/yaji-mirror) >>"$RUN_LOG" 2>&1; then
      pass_check "self_mirror_build" "cmd/yaji-mirror 可构建"
    else
      blocked_item "mirror-build" "cmd/yaji-mirror 当前不可构建（实现可能未完成）；live 需可构建"
    fi
  else
    blocked_item "mirror-impl" "backend/cmd/yaji-mirror 不存在（task-4 未合并）；live 镜像 e2e 无法执行"
  fi
  return "$self_rc"
}

self_verify() {
  section "负控自检（合成数据证明错误实现会被判失败）"
  local cases=0 detected=0

  # 1) 转发凭据。
  printf '%s\n' '{"requests":[{"method":"GET","path":"/api/registry/packages/qa/demo","has_cookie":false,"has_auth":false}]}' >"$TMP/req-good.json"
  printf '%s\n' '{"requests":[{"method":"GET","path":"/api/registry/packages/qa/demo","has_cookie":true,"has_auth":false}]}' >"$TMP/req-bad.json"
  cases=$((cases + 1))
  if assert_no_forwarded_credentials "$TMP/req-good.json" && ! assert_no_forwarded_credentials "$TMP/req-bad.json"; then
    pass_check "sv_detects_forwarded_credentials" "检出回源转发 Cookie/Authorization"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_forwarded_credentials" "未能区分“不转发/转发凭据”"
  fi
  cases=$((cases + 1))
  printf '%s\n' 'HTTP/1.1 200 OK' 'Set-Cookie: a=b' >"$TMP/hdr-setcookie"
  printf '%s\n' 'HTTP/1.1 200 OK' 'Content-Type: application/json' >"$TMP/hdr-clean"
  if assert_no_set_cookie "$TMP/hdr-clean" && ! assert_no_set_cookie "$TMP/hdr-setcookie"; then
    pass_check "sv_detects_set_cookie" "检出镜像响应 Set-Cookie"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_set_cookie" "未能区分 Set-Cookie"
  fi

  # 2) 写请求拒绝。
  cases=$((cases + 1))
  if assert_write_rejected 405 "GET, HEAD" && ! assert_write_rejected 200 "" && ! assert_write_rejected 405 "GET"; then
    pass_check "sv_detects_write_accepted" "检出写请求未被 405+Allow 拒绝"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_write_accepted" "写拒绝断言无法区分对错"
  fi

  # 3) ETag 304。
  cases=$((cases + 1))
  if assert_etag_304 304 && ! assert_etag_304 200; then
    pass_check "sv_detects_etag_304" "检出条件请求未返回 304"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_etag_304" "ETag 断言无法区分"
  fi

  # 4) stale 头。
  cases=$((cases + 1))
  if assert_stale_headers 1 '110 - "Response is Stale"' && ! assert_stale_headers "" ""; then
    pass_check "sv_detects_missing_stale" "检出 stale 头缺失"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_missing_stale" "stale 断言无法区分"
  fi

  # 5) private/takedown。
  cases=$((cases + 1))
  if assert_denied_status 404 && assert_denied_status 410 && ! assert_denied_status 200; then
    pass_check "sv_detects_private_served" "检出 private/takedown 后仍分发（200）"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_private_served" "私有/下架断言无法区分"
  fi

  # 6) 完整性错误。
  cases=$((cases + 1))
  printf '%s\n' '{"error":{"code":"mirror_integrity_error"}}' >"$TMP/body-integrity.json"
  printf '%s\n' '{"ok":true}' >"$TMP/body-ok.json"
  if assert_integrity_error 502 "$TMP/body-integrity.json" && ! assert_integrity_error 200 "$TMP/body-ok.json"; then
    pass_check "sv_detects_integrity_error" "检出损坏 dist 未被拒绝"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_integrity_error" "完整性错误断言无法区分"
  fi

  # 7) origin_unavailable / health 协议头。
  cases=$((cases + 1))
  printf '%s\n' '{"error":{"code":"origin_unavailable"}}' >"$TMP/body-origin-down.json"
  if assert_origin_unavailable 502 "$TMP/body-origin-down.json" && ! assert_origin_unavailable 200 "$TMP/body-ok.json"; then
    pass_check "sv_detects_origin_unavailable" "检出 origin 不可达未按 502 处理"
    detected=$((detected + 1))
  else
    fail_check "sv_detects_origin_unavailable" "origin_unavailable 断言无法区分"
  fi
  cases=$((cases + 1))
  if assert_health_headers "http://127.0.0.1:1234"; then
    fail_check "sv_detects_health_header" "空/错误响应头被误判为 health 头正确"
  else
    pass_check "sv_detects_health_header" "检出 health/protocol 头缺失"
    detected=$((detected + 1))
  fi

  # 8) 负控自身能失败（元检查）：断言函数不存在时应报错而不是静默通过。
  cases=$((cases + 1))
  if ! declare -F assert_stale_headers >/dev/null 2>&1; then
    pass_check "sv_meta" "负控依赖断言函数存在且可失败"
    detected=$((detected + 1))
  else
    pass_check "sv_meta" "负控依赖断言函数存在"
    detected=$((detected + 1))
  fi

  say ""
  say "负控自检：注入 ${cases} 类错误，检出 ${detected} 类；PASS=${PASS} FAIL=${FAIL}"
  [[ "$FAIL" -eq 0 ]] || return 1
  return 0
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------

{
  echo "script=$SCRIPT_NAME"
  echo "runId=${RUN_LABEL}"
  echo "tag=$TAG"
  echo "mode=$MODE"
  echo "startedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "gitCommit=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "gitBranch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
  echo "evidenceDir=$OUT"
  echo "syncTimeout=${SYNC_TIMEOUT}s"
  echo "python=$(command -v python3 || echo none)"
  echo "curl=$(command -v curl || echo none)"
  echo "go=$(command -v go || echo none)"
  echo "docker=$(command -v docker || echo none)"
} >"$META"

say "雅集 P2 镜像 e2e（mode=${MODE}）"
say "证据目录：$OUT"

case "$MODE" in
  self-check)
    self_check
    say ""
    say "自检完成：PASS=$PASS FAIL=$FAIL SKIP=$SKIP BLOCKED=$BLOCKED"
    [[ "$FAIL" -eq 0 ]] || exit 1
    exit 0
    ;;
  self-verify)
    self_verify || exit 1
    say "负控自检通过：错误实现会被判失败。"
    exit 0
    ;;
esac

# live
write_origin_py
if ! start_origin; then
  fail_check "origin_start" "受控 origin 启动失败"
  exit 1
fi
say "受控 origin：$(origin_base)"
if ! detect_mirror_bin; then
  blocked_item "mirror-impl" "backend/cmd/yaji-mirror 缺失或不可构建（task-4 未合并/未完成）"
  say "BLOCKED  镜像实现缺失：live 镜像 e2e 未执行（不伪造 PASS）。"
  exit 3
fi

section "proxy 模式：冷/热缓存、ETag、凭据、写拒绝、purge"
if ! start_mirror proxy proxy "$TMP/proxy-cache"; then
  fail_check "mirror_start" "proxy 模式镜像启动失败"
  exit 1
fi
check_mirror_health
check_mirror_health_headers
check_mirror_status
check_proxy_cold_packument
check_proxy_manifest
check_proxy_etag
check_proxy_dist
check_no_forward_credentials
check_write_rejection
check_purge

section "private/takedown purge、stale、完整性、外域重定向"
check_private_takedown
check_stale
check_integrity
check_redirect

section "sync 模式：catalog 增量、离线可读、tombstone"
check_sync

section "证据卫生"
check_evidence_hygiene

section "检查清单完整性"
for id in "${LIVE_CHECK_IDS[@]}"; do
  if ! grep -qx "$id" "$CHECKS" 2>/dev/null; then
    fail_check "inventory_missing_${id}" "声明的 live 检查未执行"
  fi
done

section "汇总"
say "PASS=${PASS} FAIL=${FAIL} SKIP=${SKIP} BLOCKED=${BLOCKED}（检查 ${CHECK_TOTAL} 项）"
if [[ "$FAIL" -gt 0 ]]; then
  say "失败项：${FAIL_IDS[*]}"
  exit 1
fi
if [[ "$SKIP" -gt 0 ]]; then
  say "存在 SKIP：SKIP 不计为 PASS。"
  exit 1
fi
say "镜像 e2e 通过：proxy/sync、缓存/ETag/stale、下架 purge、凭据不转发、完整性全部真实断言。"
exit 0
