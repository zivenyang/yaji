#!/usr/bin/env python3
"""AR-6 恢复/切流隔离演练 fixture 与正负控驱动。

只对隔离 compose 项目使用；不使用生产数据/Cookie，不把凭据写入证据目录。
状态文件（含 Cookie/Bearer/票据/PUT 授权）只写 0600 临时目录，由演练脚本收尾删除。

模式：
  bulk            在 auto 发布模式实例上创建 200 作品/200 版本（真实上传/发布），
                  并写入"最后确认写入"标记；记录耗时。
  governance      切到 manual 发布模式后创建治理 fixture：私有作品、待审批作品、
                  下载/预览票据、未完成旧上传、OAuth access/refresh、未消费授权码、
                  PUT 授权（可选）、第二管理员。
  changes         备份后治理变更：下架/转私/关下载/版本隔离/撤回/停用/降权/审批撤销；
                  从审计表与变更单生成 --changes JSON（绑定备份摘要/head）。
  observe         恢复后、撤销/重放前观察快照早于备份后变更（RPO 缺口，不写成安全 PASS）。
  negative        撤销/重放后的旧凭据/旧票据/旧审批/降权/下架/转私负控 + 合法活跃管理员正控。
  positive        撤销后新登录/公开读取正控（旧 Web/已发布版本不受影响）。

证据只写 ID、HTTP 码、领域状态、计数与耗时；不含密码、Cookie、Bearer、票据、
PUT token、URL query。状态文件包含秘密，调用方负责删除。
"""
import argparse
import base64
import hashlib
import http.cookiejar
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

REDIRECT = "http://127.0.0.1:53683/ar6-callback"
SCOPES = "yaji:read yaji:social yaji:feedback yaji:publish"
SENSITIVE_KEYS = {"authorization", "cookie", "setcookie", "access_token", "refresh_token",
                  "token", "x-yaji-transfer-token", "headers", "url", "password", "csrf"}


def now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class HTTP:
    def __init__(self, base, jar=None):
        self.base = base.rstrip("/")
        self.jar = jar or http.cookiejar.CookieJar()
        self.op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def request(self, method, url, body=None, headers=None, timeout=60, form=False):
        if not url.startswith("http"):
            url = self.base + url
        h = {"Accept": "application/json"}
        data = None
        if body is not None:
            if isinstance(body, bytes):
                data = body
            elif isinstance(body, tuple):  # (bytes, content_type)
                data, h["Content-Type"] = body
            elif form:
                data = urllib.parse.urlencode(body).encode()
                h["Content-Type"] = "application/x-www-form-urlencoded"
            else:
                data = json.dumps(body).encode()
                h["Content-Type"] = "application/json"
        if headers:
            h.update(headers)
        req = urllib.request.Request(url, data=data, headers=h, method=method)
        try:
            resp = self.op.open(req, timeout=timeout)
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as err:
            return err.code, dict(err.headers), err.read()

    def json(self, method, url, body=None, headers=None, timeout=60, form=False):
        st, h, raw = self.request(method, url, body, headers, timeout, form=form)
        try:
            doc = json.loads(raw.decode("utf-8")) if raw else {}
        except Exception:
            doc = {"_raw": raw[:300].decode("utf-8", "replace")}
        return st, doc, raw

    def csrf(self):
        for c in self.jar:
            if c.name == "yaji_csrf":
                return c.value
        return ""

    def cookie_header(self):
        return "; ".join("%s=%s" % (c.name, c.value) for c in self.jar if c.value)


def load_env(path):
    env = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                env[k.strip()] = v.strip()
    return env


def find_key(obj, key):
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


def sha256(data):
    if isinstance(data, str):
        data = data.encode()
    return hashlib.sha256(data).hexdigest()


def multipart(fields):
    boundary = "----ar6" + secrets.token_hex(8)
    parts = []
    for name, value in fields.items():
        parts.append(("--" + boundary + "\r\n").encode())
        parts.append(('Content-Disposition: form-data; name="%s"\r\n\r\n' % name).encode())
        parts.append((str(value) + "\r\n").encode())
    parts.append(("--" + boundary + "--\r\n").encode())
    return b"".join(parts), "multipart/form-data; boundary=" + boundary


class Drill:
    def __init__(self, args):
        self.args = args
        self.env = load_env(args.env)
        self.base = args.base or ("http://127.0.0.1:%s" % self.env.get("YAJI_WEB_PORT", "18080"))
        self.preview_base = self.env.get("YAJI_PREVIEW_BASE_URL") or self.base
        self.password = self.env.get("YAJI_DEV_PASSWORD", "")
        self.project = self.env.get("YAJI_COMPOSE_PROJECT", "")
        self.state_path = args.state
        self.state = {}
        if args.state and os.path.exists(args.state):
            self.state = json.load(open(args.state, encoding="utf-8"))
        self.checks = []
        self.evidence = args.evidence

    # -- state / evidence -------------------------------------------------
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

    def write_evidence(self, name, extra=None):
        os.makedirs(self.evidence, exist_ok=True)
        payload = {
            "mode": name,
            "checkedAt": now(),
            "base": self.base,
            "checks": self.checks,
            "pass": sum(1 for c in self.checks if c["result"] == "PASS"),
            "fail": sum(1 for c in self.checks if c["result"] == "FAIL"),
        }
        if extra:
            payload.update(extra)
        path = os.path.join(self.evidence, name + ".json")
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(payload, fh, ensure_ascii=False, indent=2)
            fh.write("\n")
        print("evidence=%s PASS=%d FAIL=%d" % (path, payload["pass"], payload["fail"]))
        return 1 if payload["fail"] else 0

    # -- db ---------------------------------------------------------------
    def psql(self, sql):
        pw = self.env.get("YAJI_DB_PASSWORD", "")
        proc = subprocess.run(
            ["docker", "exec", "-i", "-e", "PGPASSWORD=" + pw, self.project + "-postgres-1",
             "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "yaji", "-d", "yaji", "-tA", "-c", sql],
            capture_output=True, text=True, timeout=120)
        if proc.returncode != 0:
            raise RuntimeError("psql 失败：" + proc.stderr.strip()[:400])
        return proc.stdout.strip()

    # -- auth -------------------------------------------------------------
    def login(self, username, password=None):
        web = HTTP(self.base)
        st, data, _ = web.json("POST", "/api/auth/login",
                               {"username": username, "password": password or self.password})
        if st != 200:
            return None, st
        return web, st

    def oauth_consent(self, web, scope=SCOPES, resource=True, exchange=True):
        client = self.state.get("oauth_client")
        if not client:
            st, data, _ = web.json("POST", "/oauth/register", {
                "client_name": "ar6-drill",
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
            self.save_state()
        verifier = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
        challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
        qd = {
            "response_type": "code", "client_id": client["client_id"],
            "redirect_uri": client["redirect_uri"], "state": secrets.token_urlsafe(16),
            "code_challenge": challenge, "code_challenge_method": "S256", "scope": scope,
        }
        if resource:
            qd["resource"] = self.base + "/mcp"
        st, _h, raw = web.request("GET", "/oauth/authorize?" + urllib.parse.urlencode(qd))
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
        form = {"grant_type": "authorization_code", "code": code,
                "redirect_uri": client["redirect_uri"], "client_id": client["client_id"],
                "code_verifier": verifier}
        if resource:
            form["resource"] = self.base + "/mcp"
        st, data, _ = HTTP(self.base).json("POST", "/oauth/token", form, form=True)
        if st != 200:
            return {"error": "token_http_%s" % st}
        return {"access_token": data["access_token"], "refresh_token": data.get("refresh_token", ""),
                "client_id": client["client_id"], "redirect_uri": client["redirect_uri"],
                "scope": data.get("scope", "")}

    def mcp(self, token, payload):
        h = {"Authorization": "Bearer " + token, "Content-Type": "application/json",
             "Accept": "application/json, text/event-stream"}
        st, _h, raw = HTTP(self.base).request("POST", "/mcp", json.dumps(payload).encode(), h)
        try:
            return st, json.loads(raw.decode("utf-8"))
        except Exception:
            return st, {}

    def tool(self, token, name, arguments):
        st, data = self.mcp(token, {"jsonrpc": "2.0", "id": 7, "method": "tools/call",
                                    "params": {"name": name, "arguments": arguments}})
        res = (data or {}).get("result") or {}
        return st, bool(res.get("isError")), res.get("structuredContent") or {}

    # -- content helpers ---------------------------------------------------
    def upload_file(self, web, filename, payload):
        sha = "sha256:" + sha256(payload)
        st, up, _ = web.json("POST", "/api/transfers/uploads",
                             {"filename": filename, "size": len(payload), "sha256": sha},
                             {"X-CSRF-Token": web.csrf()})
        if st not in (200, 201):
            return None, "create_upload_http_%s" % st
        upload_id, url = up.get("uploadId"), up.get("url", "")
        st2, _, raw2 = web.request("PUT", url, payload,
                                   {"Content-Type": "application/octet-stream",
                                    "X-CSRF-Token": web.csrf()})
        if st2 != 200:
            return None, "put_http_%s body=%s" % (st2, raw2[:160].decode("utf-8", "replace"))
        st3, comp, _ = web.json("POST", "/api/transfers/uploads/%s/complete" % upload_id,
                                {"size": len(payload), "sha256": sha},
                                {"X-CSRF-Token": web.csrf()})
        if st3 not in (200, 201):
            return None, "complete_http_%s" % st3
        return {"uploadId": upload_id, "sha256": sha, "size": len(payload)}, ""

    def create_work_and_version(self, web, title, payload, semver="v1.0.0"):
        st, work, _ = web.json("POST", "/api/works", {"title": title, "kind": "prompt",
                                                     "summary": "AR-6 隔离基线 fixture"},
                               {"X-CSRF-Token": web.csrf()})
        if st not in (200, 201):
            return None, "create_work_http_%s" % st
        wid = work.get("id") or work.get("workId")
        up, err = self.upload_file(web, "prompt.md", payload)
        if err:
            return None, err
        form, ctype = multipart({"semver": semver, "notes": "AR-6 drill", "uploadId": up["uploadId"]})
        st, ver, _ = web.json("POST", "/api/works/%s/versions" % wid, (form, ctype),
                              {"X-CSRF-Token": web.csrf()})
        if st not in (200, 201):
            return None, "create_version_http_%s" % st
        ver_obj = ver.get("version") or {}
        vid = ver_obj.get("id") or ver.get("versionId") or ver.get("id")
        return {"workId": wid, "versionId": vid, "uploadId": up["uploadId"]}, ""

    def publish(self, web, wid, vid):
        return web.json("POST", "/api/works/%s/versions/%s/publish" % (wid, vid), {},
                        {"X-CSRF-Token": web.csrf()})

    def approve(self, admin, approval_id, reason="AR-6 drill 批准"):
        return admin.json("POST", "/api/approvals/%s/approve" % approval_id, {"reason": reason},
                          {"X-CSRF-Token": admin.csrf()})


# ---------------------------------------------------------------------------
# modes
# ---------------------------------------------------------------------------
def mode_bulk(d):
    count = int(d.args.works)
    web, st = d.login("linjian")
    d.check("BULK.1", "linjian 登录", web is not None and st == 200, "HTTP %s" % st)
    if not web:
        return d.write_evidence("fixture-bulk")
    admin, ast = d.login("admin")
    d.check("BULK.2", "admin 登录", admin is not None and ast == 200, "HTTP %s" % ast)
    t0 = time.time()
    works = []
    for i in range(count):
        payload = ("# AR-6 baseline %04d\n\n隔离基线 fixture，非目标容量承诺。\n" % i).encode()
        rec, err = d.create_work_and_version(web, "AR-6 基线作品 %04d" % i, payload)
        if err:
            d.check("BULK.work.%04d" % i, "创建作品/版本", False, err)
            return d.write_evidence("fixture-bulk")
        st, pub, _ = d.publish(web, rec["workId"], rec["versionId"])
        vstatus = (pub.get("version") or {}).get("status") or pub.get("status")
        if st != 200 or vstatus != "published":
            d.check("BULK.publish.%04d" % i, "发布版本", False, "HTTP %s status=%s" % (st, vstatus))
            return d.write_evidence("fixture-bulk")
        stvis, vis, _ = web.json("PATCH", "/api/works/" + rec["workId"], {"visibility": "public"},
                                 {"X-CSRF-Token": web.csrf()})
        if stvis != 200 or (vis.get("visibility") or "").lower() != "public":
            d.check("BULK.public.%04d" % i, "作品公开", False, "HTTP %s visibility=%s" % (stvis, vis.get("visibility")))
            return d.write_evidence("fixture-bulk")
        works.append(rec)
        if i % 40 == 39:
            print("  已创建 %d/%d 作品" % (i + 1, count))
        time.sleep(0.28)
    # 最后确认写入：标记作品 + 版本（记录 timestamp，用于 RPO 说明）
    marker_payload = ("AR6-LAST-CONFIRMED-WRITE %s\n" % now()).encode()
    marker, err = d.create_work_and_version(web, "AR6 最后确认写入标记", marker_payload)
    if err:
        d.check("BULK.marker", "最后确认写入标记", False, err)
        return d.write_evidence("fixture-bulk")
    st, _pub, _ = d.publish(web, marker["workId"], marker["versionId"])
    st2, _vis, _ = web.json("PATCH", "/api/works/" + marker["workId"], {"visibility": "public"},
                            {"X-CSRF-Token": web.csrf()})
    marker["publishedHttp"] = st
    marker["writtenAt"] = now()
    d.check("BULK.marker", "最后确认写入标记已发布并公开", st == 200 and st2 == 200,
            "publish=%s public=%s" % (st, st2))
    elapsed = round(time.time() - t0, 2)
    d.state["bulk"] = {"works": [w["workId"] for w in works], "count": len(works),
                       "marker": marker, "elapsedSec": elapsed, "lastConfirmedWriteAt": marker["writtenAt"]}
    d.save_state()
    counts = d.psql("select (select count(*) from works)||','||(select count(*) from work_versions)")
    works_n, versions_n = counts.split(",")
    d.check("BULK.scale", "隔离基线规模达到 ≥200 作品/版本（含 seed 16/19）",
            int(works_n) >= 200 and int(versions_n) >= 200, "works=%s versions=%s" % (works_n, versions_n))
    return d.write_evidence("fixture-bulk", {
        "createdWorks": len(works), "createdVersions": len(works),
        "dbWorks": int(works_n), "dbVersions": int(versions_n),
        "elapsedSec": elapsed, "lastConfirmedWriteAt": marker["writtenAt"],
        "scaleNote": "隔离基线（200+ 作品/版本），非目标容量承诺",
        "markerWorkId": marker["workId"],
    })


def mode_governance(d):
    web, st = d.login("linjian")
    d.check("GOV.1", "linjian 登录", web is not None and st == 200, "HTTP %s" % st)
    ming, mst = d.login("mingjing")
    d.check("GOV.2", "mingjing 登录", ming is not None and mst == 200, "HTTP %s" % mst)
    admin, ast = d.login("admin")
    d.check("GOV.3", "admin 登录", admin is not None and ast == 200, "HTTP %s" % ast)
    if not (web and ming and admin):
        return d.write_evidence("fixture-governance")
    # 1) 私有作品：所有私有作品均属 linjian，避免旧包 verifier 任选第一条时属主漂移；
    #    新流程仍用显式 workId/owner。
    bulk = d.state.get("bulk") or {}
    privates = bulk.get("works", [])[:2]
    for idx, wid in enumerate(privates):
        st, data, _ = web.json("PATCH", "/api/works/" + wid, {"visibility": "private"},
                               {"X-CSRF-Token": web.csrf()})
        d.check("GOV.private.%d" % idx, "作品转私（owner linjian）", st == 200, "HTTP %s" % st)
    # 2) 待审批作品（manual 模式 publish 返回 pending approval）
    pend, err = d.create_work_and_version(web, "AR6 待审批作品（备份后撤销目标）",
                                          b"# AR6 pending approval\n")
    if err:
        d.check("GOV.pending", "待审批作品创建", False, err)
        pending = {}
    else:
        st_pub, pub, _ = d.publish(web, pend["workId"], pend["versionId"])
        # manual 模式下“首次公开”产生 work.publish 审批（版本发布本身可直接生效）。
        st_vis, vis, _ = web.json("PATCH", "/api/works/" + pend["workId"], {"visibility": "public"},
                                  {"X-CSRF-Token": web.csrf()})
        approval_id = vis.get("approvalId", "") if isinstance(vis, dict) else ""
        pending = {"workId": pend["workId"], "versionId": pend["versionId"],
                   "approvalId": approval_id, "http": st_vis,
                   "publishHttp": st_pub, "status": vis.get("status", "") if isinstance(vis, dict) else ""}
        d.check("GOV.pending", "manual 模式首次公开产生待审批",
                st_vis in (200, 202) and bool(approval_id),
                "publish=%s public=%s status=%s approval=%s" % (
                    st_pub, st_vis, pending["status"], approval_id or "missing"))
    # 2b) 已消费审批 fixture：manual 发起首次公开审批 → 管理员真实 API approve
    #     （审批执行成功后状态 consumed、consumed_at 非空）。备份→恢复→cutover 后
    #     必须仍为 consumed，再次 approve/deny 必须 409 approval_consumed。
    consumed_approval = {}
    cons, err = d.create_work_and_version(web, "AR6 已消费审批作品",
                                          b"# AR6 consumed approval fixture\n")
    if err:
        d.check("GOV.consumed_approval", "已消费审批作品创建", False, err)
    else:
        st_pub, _pub, _ = d.publish(web, cons["workId"], cons["versionId"])
        st_vis, vis, _ = web.json("PATCH", "/api/works/" + cons["workId"], {"visibility": "public"},
                                  {"X-CSRF-Token": web.csrf()})
        cid = vis.get("approvalId", "") if isinstance(vis, dict) else ""
        if not cid:
            d.check("GOV.consumed_approval", "已消费审批发起", False,
                    "publish=%s public=%s approval=missing" % (st_pub, st_vis))
        else:
            st_ap, adoc, _ = d.approve(admin, cid, "AR-6 已消费审批 fixture：批准并消费")
            row = d.psql("select status||'|'||coalesce(extract(epoch from consumed_at)::text,'') "
                         "from approvals where id='%s'" % cid)
            parts = row.split("|", 1)
            status = parts[0] if parts else ""
            consumed_epoch = parts[1] if len(parts) > 1 else ""
            consumed_approval = {"approvalId": cid, "workId": cons["workId"],
                                 "versionId": cons["versionId"], "approveHttp": st_ap,
                                 "status": status, "consumedAtPresent": bool(consumed_epoch),
                                 "requestHttp": st_vis}
            d.check("GOV.consumed_approval", "manual 审批经真实 API 批准并消费",
                    st_ap == 200 and status == "consumed" and bool(consumed_epoch),
                    "approve=%s status=%s consumed_at=%s" % (
                        st_ap, status, "present" if consumed_epoch else "missing"))
    # 3) 下载/预览票据（选择未被后续治理变更的 public 作品 citywalk，确保撤销负控不混入
    #    “版本已撤回”的 404；票据由 owner linjian 正常登录签发）
    tickets = {}
    for kind in ("download", "preview"):
        st, doc, _ = web.json("POST", "/api/works/wk_seedcitywalk/versions/ver_seedcitywalkv100/%s-ticket" % kind,
                              {}, {"X-CSRF-Token": web.csrf()})
        tickets[kind] = {"http": st, "url": doc.get("url", "")}
        d.check("GOV.ticket_%s" % kind, "创建%s票据" % kind, st == 200 and bool(doc.get("url")), "HTTP %s" % st)
    # 4) 未完成旧上传
    st, up, _ = web.json("POST", "/api/transfers/uploads",
                         {"filename": "ar6-pending.bin", "size": 64, "sha256": "sha256:" + "3" * 64},
                         {"X-CSRF-Token": web.csrf()})
    pending_upload = {"uploadId": up.get("uploadId", ""), "url": up.get("url", ""), "http": st}
    d.check("GOV.pending_upload", "未完成旧上传", st in (200, 201) and bool(pending_upload["uploadId"]), "HTTP %s" % st)
    # 5) OAuth access/refresh + 未消费授权码（正常同意）
    inst_tok = d.oauth_consent(web, resource=False)
    mcp_tok = d.oauth_consent(web, resource=True)
    if not mcp_tok.get("access_token"):
        # head16 旧包没有 resource 绑定参数；instance API token 足以覆盖撤销负控。
        mcp_tok = d.oauth_consent(web, resource=False)
    code = d.oauth_consent(web, resource=True, exchange=False)
    if not code.get("code"):
        code = d.oauth_consent(web, resource=False, exchange=False)
    d.check("GOV.oauth_instance", "实例 API OAuth token", bool(inst_tok.get("access_token")))
    d.check("GOV.oauth_mcp", "MCP resource OAuth token", bool(mcp_tok.get("access_token")))
    d.check("GOV.oauth_code", "未消费授权码", bool(code.get("code")))
    # 6) PUT 授权（仅候选 head17 + 开关已启用时）
    put_grant = {}
    if d.args.put_grant:
        sha = "sha256:" + sha256(b"ar6 unconsumed put grant\n")
        st, is_err, sc = d.tool(mcp_tok.get("access_token", ""), "yaji_create_upload",
                                {"filename": "ar6-grant.txt", "size": 26, "sha256": sha,
                                 "transferMode": "put_grant"})
        grant_upload = find_key(sc, "uploadId")
        d.check("GOV.put_grant_session", "put_grant 会话创建", (not is_err) and bool(grant_upload),
                "code=%s" % sc.get("code", "ok"))
        st, is_err, sc = d.tool(mcp_tok.get("access_token", ""), "yaji_issue_upload_grant",
                                {"uploadId": grant_upload, "sha256": sha[7:]})
        url, headers = find_key(sc, "url"), find_key(sc, "headers") or {}
        d.check("GOV.put_grant_issued", "PUT 授权签发（敏感返回不落证据）",
                (not is_err) and bool(url) and bool(headers.get("X-Yaji-Transfer-Token")),
                "code=%s" % sc.get("code", "ok"))
        put_grant = {"uploadId": grant_upload, "url": url, "headers": headers,
                     "sha256": sha, "size": 26}
    # 7) 第二管理员：注册后由 fixture 提升（无公开提权 API），用于备份后降权重放。
    admin2_pw = "Ar6Fixture-" + secrets.token_urlsafe(12)
    st, reg, _ = HTTP(d.base).json("POST", "/api/auth/register",
                                   {"username": "ar6admin2", "displayName": "AR6 第二管理员",
                                    "password": admin2_pw})
    admin2 = {"username": "ar6admin2", "password": admin2_pw, "http": st}
    if st in (200, 201):
        uid = (reg.get("user") or {}).get("id") or reg.get("userId") or ""
        if not uid:
            uid = d.psql("select id from users where username='ar6admin2'")
        d.psql("update users set role='admin' where id='%s'" % uid.replace("'", "''"))
        a2, a2st = d.login("ar6admin2", admin2_pw)
        admin2.update({"id": uid, "loginHttp": a2st})
        d.check("GOV.admin2", "第二管理员注册并提升（fixture）", a2st == 200 and bool(uid), "HTTP %s" % a2st)
    else:
        d.check("GOV.admin2", "第二管理员注册", False, "HTTP %s" % st)
    # 8) 保存状态（0600，秘密只在临时目录）
    d.state["users"] = {
        "linjian": {"cookie": web.cookie_header(), "csrf": web.csrf()},
        "mingjing": {"cookie": ming.cookie_header(), "csrf": ming.csrf()},
        "admin": {"cookie": admin.cookie_header(), "csrf": admin.csrf()},
        "admin2": admin2,
    }
    d.state["privateWorkId"] = privates[0] if privates else ""
    d.state["privateOwnerId"] = d.psql("select owner_id from works where id='%s'" % d.state["privateWorkId"]) if privates else ""
    d.state["pendingApproval"] = pending
    d.state["consumedApproval"] = consumed_approval
    d.state["tickets"] = tickets
    d.state["pendingUpload"] = pending_upload
    d.state["oauth"] = {"instance": inst_tok, "mcp": mcp_tok, "code": code}
    d.state["putGrant"] = put_grant
    d.save_state()
    priv_count = d.psql("select count(*) from works where visibility='private'")
    multi_owner = d.psql("select count(distinct owner_id) from works where visibility='private'")
    d.check("GOV.private_scope", "私有作品全部属于同一 fixture owner",
            multi_owner == "1", "privateWorks=%s owners=%s" % (priv_count, multi_owner))
    return d.write_evidence("fixture-governance", {
        "privateWorkId": d.state["privateWorkId"], "privateOwnerId": d.state["privateOwnerId"],
        "privateCount": int(priv_count),
        "pendingApprovalId": pending.get("approvalId", ""),
        "consumedApproval": consumed_approval,
        "tickets": {k: {"http": v["http"], "issued": bool(v["url"])} for k, v in tickets.items()},
        "pendingUpload": bool(pending_upload["uploadId"]),
        "oauthIssued": bool(inst_tok.get("access_token")) and bool(mcp_tok.get("access_token")),
        "unconsumedCode": bool(code.get("code")),
        "putGrantIssued": bool(put_grant.get("url")),
        "secondAdmin": admin2.get("loginHttp") == 200,
    })


def mode_changes(d):
    admin, ast = d.login("admin")
    ming, mst = d.login("mingjing")
    web, wst = d.login("linjian")
    d.check("CHG.1", "admin/mingjing/linjian 登录", ast == 200 and mst == 200 and wst == 200,
            "admin=%s mingjing=%s linjian=%s" % (ast, mst, wst))
    if not (admin and ming and web):
        return d.write_evidence("post-backup-changes")
    results = {}

    def record(kind, key, st, extra=None):
        results[key] = {"kind": kind, "http": st}
        if extra:
            results[key].update(extra)

    # 1) 下架作品
    st, doc, _ = admin.json("POST", "/api/admin/works/wk_seedcityindex/takedown", {
        "category": "other", "internalReason": "AR-6 备份后受控下架重放",
        "publicNotice": "AR-6 演练下架"}, {"X-CSRF-Token": admin.csrf()})
    record("work_takedown", "takedown", st)
    # 2) 转私
    st, doc, _ = ming.json("PATCH", "/api/works/wk_seedpalettelab", {"visibility": "private"},
                           {"X-CSRF-Token": ming.csrf()})
    record("work_private", "privatize", st)
    # 3) 关下载
    st, doc, _ = web.json("PATCH", "/api/works/wk_seedtrailspa", {"allowDownload": False},
                          {"X-CSRF-Token": web.csrf()})
    record("work_download_disabled", "download_disabled", st)
    # 4) 版本撤回
    st, doc, _ = ming.json("POST", "/api/works/wk_seedridge/versions/ver_seedridgev120/withdraw",
                           {"reason": "AR-6 备份后受控撤回"}, {"X-CSRF-Token": ming.csrf()})
    record("version_withdraw", "withdraw", st)
    # 5) 版本隔离
    st, doc, _ = admin.json("POST", "/api/admin/works/wk_seedridge/versions/ver_seedridgev130/takedown", {
        "category": "other", "internalReason": "AR-6 备份后受控隔离"}, {"X-CSRF-Token": admin.csrf()})
    record("version_takedown", "quarantine", st)
    # 6) 停用账号（mingjing 的相关操作已完成）
    st, doc, _ = admin.json("POST", "/api/admin/members/usr_seedmingjing/disable",
                            {"reason": "AR-6 备份后受控停用"}, {"X-CSRF-Token": admin.csrf()})
    record("user_disable", "disable_user", st)
    # 7) 管理员降权（无公开 API：由变更单/运维 SQL 执行；记录独立变更单）
    a2 = (d.state.get("users") or {}).get("admin2") or {}
    a2id = a2.get("id", "")
    st = 0
    if a2id:
        d.psql("update users set role='member' where id='%s' and role='admin'" % a2id.replace("'", "''"))
        st = 200
    record("admin_demote", "demote_admin", st, {"userId": a2id})
    # 8) 审批撤销
    appr = (d.state.get("pendingApproval") or {}).get("approvalId", "")
    st, doc, _ = admin.json("POST", "/api/approvals/%s/deny" % appr,
                            {"reason": "AR-6 备份后受控撤销审批"}, {"X-CSRF-Token": admin.csrf()})
    record("approval_cancel", "cancel_approval", st, {"approvalId": appr})
    # 9) 审计证据：备份点之后的治理审计行（独立记录，不含秘密）
    meta = json.load(open(d.args.backup_meta, encoding="utf-8"))
    created = meta.get("createdAt", "")
    audit_rows = []
    try:
        raw = d.psql("select action||'|'||coalesce(target_type,'')||'|'||coalesce(target_id,'')||'|'||created_at "
                     "from audit where created_at >= '%s' order by created_at" % created.replace("'", "''"))
        for line in raw.splitlines():
            parts = line.split("|")
            if len(parts) >= 4:
                audit_rows.append({"action": parts[0], "targetType": parts[1],
                                   "targetId": parts[2], "createdAt": parts[3]})
    except Exception as exc:
        d.check("CHG.audit", "读取备份后审计记录", False, str(exc)[:200])
    d.check("CHG.audit", "读取备份后审计记录", len(audit_rows) > 0, "rows=%d" % len(audit_rows))
    for key, want in (("takedown", 200), ("privatize", 200), ("download_disabled", 200),
                      ("withdraw", 200), ("quarantine", 200), ("disable_user", 200),
                      ("demote_admin", 200), ("cancel_approval", 200)):
        d.check("CHG.%s" % key, "备份后治理变更 %s" % results[key]["kind"],
                results[key]["http"] == want, "HTTP %s" % results[key]["http"])
    # 10) 生成 --changes JSON（ID/摘要绑定；无秘密）
    doc = {
        "cutoverId": "ar6-drill-" + time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()),
        "backup": {
            "postgresDumpSha256": meta.get("postgresDumpSha256", ""),
            "rustfsDataSha256": meta.get("rustfsDataSha256", ""),
            "migrationHead": (meta.get("migrationHead") or {}).get("version"),
            "createdAt": created,
        },
        "reconciliation": {
            "scope": "works/versions/users/approvals/sessions/oauth/tickets/uploads",
            "recordsSource": "独立审计 audit 表（备份点后）+ 变更单 AR6-DRILL-CHG",
            "missingRecords": False,
            "verifiedZeroChanges": False,
            "evidenceRefs": ["audit:%d rows after %s" % (len(audit_rows), created),
                             "change-ticket:AR6-DRILL-CHG"],
            "unresolvedOperations": [
                {"operationId": "op_ar6_outcome_unknown_fixture",
                 "reason": "模拟响应丢失/结果不明：只登记待对账，不自动补做"}
            ],
        },
        "changes": [
            {"kind": "work_takedown", "workId": "wk_seedcityindex", "reason": "AR-6 备份后下架"},
            {"kind": "work_private", "workId": "wk_seedpalettelab", "reason": "AR-6 备份后转私"},
            {"kind": "work_download_disabled", "workId": "wk_seedtrailspa", "reason": "AR-6 备份后关下载"},
            {"kind": "version_withdraw", "versionId": "ver_seedridgev120", "reason": "AR-6 备份后撤回"},
            {"kind": "version_takedown", "versionId": "ver_seedridgev130", "reason": "AR-6 备份后隔离"},
            {"kind": "user_disable", "userId": "usr_seedmingjing", "reason": "AR-6 备份后停用"},
            {"kind": "admin_demote", "userId": a2id, "reason": "AR-6 备份后管理员降权"},
            {"kind": "approval_cancel", "approvalId": appr, "reason": "AR-6 备份后撤销审批"},
        ],
    }
    os.makedirs(os.path.dirname(os.path.abspath(d.args.changes_out)), exist_ok=True)
    with open(d.args.changes_out, "w", encoding="utf-8") as fh:
        json.dump(doc, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    os.chmod(d.args.changes_out, stat.S_IRUSR | stat.S_IWUSR)
    d.state["postBackupChanges"] = results
    d.state["cutoverId"] = doc["cutoverId"]
    d.save_state()
    return d.write_evidence("post-backup-changes", {
        "cutoverId": doc["cutoverId"], "changes": len(doc["changes"]),
        "auditRowsAfterBackup": len(audit_rows),
        "auditSample": audit_rows[:12],
        "unresolvedNotReplayed": 1,
        "changesSha256": sha256(open(d.args.changes_out, "rb").read()),
    })


def mode_observe(d):
    # 恢复实例：快照早于备份后治理变更，安全状态尚未恢复 —— 如实记录 RPO 缺口，不作为安全 PASS。
    st, anon, _ = HTTP(d.base).json("GET", "/api/works/wk_seedcityindex")
    stp, anonp, _ = HTTP(d.base).json("GET", "/api/works/wk_seedpalettelab")
    add = d.psql("select allow_download from works where id='wk_seedtrailspa'")
    v12 = d.psql("select status from work_versions where id='ver_seedridgev120'")
    v13 = d.psql("select status from work_versions where id='ver_seedridgev130'")
    ming, mst = d.login("mingjing")
    old_session = d.state.get("users", {}).get("linjian", {}).get("cookie", "")
    me_code = 0
    if old_session:
        me_code = HTTP(d.base).request("GET", "/api/me", headers={"Cookie": old_session})[0]
    ticket = (d.state.get("tickets", {}).get("download", {}) or {}).get("url", "")
    ticket_code = 0
    if ticket:
        ticket_code = HTTP(d.base).request("GET", shop_url(d.base, ticket),
                                           headers={"Cookie": old_session})[0]
    observations = [
        {"id": "RPO.1", "desc": "下架作品在恢复快照中仍匿名可读（RPO 缺口）", "http": st},
        {"id": "RPO.2", "desc": "转私作品在恢复快照中仍匿名可读（RPO 缺口）", "http": stp},
        {"id": "RPO.3", "desc": "关下载作品在恢复快照中 allow_download", "value": add},
        {"id": "RPO.4", "desc": "撤回版本在恢复快照中状态", "value": v12},
        {"id": "RPO.5", "desc": "隔离版本在恢复快照中状态", "value": v13},
        {"id": "RPO.6", "desc": "停用账号在恢复快照中仍可登录", "http": mst},
        {"id": "RPO.7", "desc": "备份前旧会话在撤销前仍有效", "http": me_code},
        {"id": "RPO.8", "desc": "备份前下载票据在撤销前仍可兑换", "http": ticket_code},
    ]
    d.check("RPO.gap", "恢复快照确实早于备份后治理变更（RPO 缺口已实测，不写成安全 PASS）",
            st == 200 and stp == 200 and add == "t" and v12 == "published" and v13 == "published"
            and mst == 200 and me_code == 200,
            "takedown=%s private=%s allowDownload=%s v120=%s v130=%s disabledLogin=%s oldSession=%s oldTicket=%s" % (
                st, stp, add, v12, v13, mst, me_code, ticket_code))
    return d.write_evidence("pre-cutover-rpo-gap", {"observations": observations, "checkedAt": now()})


def shop_url(base, url):
    """把源实例绝对 URL 改写为恢复实例 base，仅保留 path/query（票据/上传路径）。"""
    p = urllib.parse.urlparse(url)
    return base + p.path + (("?" + p.query) if p.query else "")


def mode_negative(d):
    lin = d.state.get("users", {}).get("linjian", {})
    ming = d.state.get("users", {}).get("mingjing", {})
    a2 = d.state.get("users", {}).get("admin2", {})
    oauth = d.state.get("oauth", {})
    results = []

    def chk(cid, desc, ok, detail=""):
        results.append({"id": cid, "desc": desc, "result": "PASS" if ok else "FAIL", "detail": detail})
        print("%s  %s  %s%s" % (results[-1]["result"], cid, desc, ("（%s）" % detail) if detail else ""))

    # 1) 旧 Cookie / OAuth / refresh / 授权码
    for name, cookie in (("linjian", lin.get("cookie", "")), ("mingjing", ming.get("cookie", ""))):
        st = HTTP(d.base).request("GET", "/api/me", headers={"Cookie": cookie})[0] if cookie else 0
        chk("NEG.cookie_%s" % name, "撤销后旧 %s Cookie=401" % name, st == 401, "HTTP %s" % st)
    inst = (oauth.get("instance") or {}).get("access_token", "")
    st = HTTP(d.base).request("GET", "/api/me", headers={"Authorization": "Bearer " + inst})[0] if inst else 0
    chk("NEG.instance_bearer", "撤销后旧实例 API Bearer=401", st == 401, "HTTP %s" % st)
    refresh = (oauth.get("mcp") or {}).get("refresh_token", "")
    if refresh:
        st, doc, _ = HTTP(d.base).json("POST", "/oauth/token", {
            "grant_type": "refresh_token", "refresh_token": refresh,
            "client_id": (oauth.get("mcp") or {}).get("client_id", "")}, form=True)
        chk("NEG.refresh", "撤销后旧 refresh=invalid_grant", st in (400, 401) and doc.get("error") == "invalid_grant",
            "HTTP %s error=%s" % (st, doc.get("error", "")))
    code = (oauth.get("code") or {})
    if code.get("code"):
        st, doc, _ = HTTP(d.base).json("POST", "/oauth/token", {
            "grant_type": "authorization_code", "code": code["code"],
            "redirect_uri": code.get("redirect_uri", ""), "client_id": code.get("client_id", ""),
            "code_verifier": code.get("verifier", "")}, form=True)
        chk("NEG.code", "撤销后未消费授权码=invalid_grant", st in (400, 401) and doc.get("error") == "invalid_grant",
            "HTTP %s error=%s" % (st, doc.get("error", "")))
    # 2) 旧票据（旧 Cookie 仍不能兑换；撤销/过期返回 404/410 均表示无字节）
    for kind in ("download", "preview"):
        url = (d.state.get("tickets", {}).get(kind, {}) or {}).get("url", "")
        tbase = d.preview_base if kind == "preview" else d.base
        st = HTTP(d.base).request("GET", shop_url(tbase, url),
                                  headers={"Cookie": lin.get("cookie", "")})[0] if url else 0
        chk("NEG.ticket_%s" % kind, "撤销后旧%s票据不可兑换" % kind, st in (404, 410), "HTTP %s" % st)
    # 3) 旧未完成上传（legacy）：PUT/complete 均拒绝
    up = d.state.get("pendingUpload") or {}
    if up.get("uploadId"):
        st, _, _ = HTTP(d.base).request("PUT", shop_url(d.base, up.get("url", "")), b"late-bytes",
                                        {"Content-Type": "application/octet-stream"})
        chk("NEG.pending_upload_put", "撤销后旧未完成上传 PUT 被拒", 400 <= st < 500, "HTTP %s" % st)
        st, doc, _ = HTTP(d.base).json("POST", "/api/transfers/uploads/%s/complete" % up["uploadId"],
                                       {"size": 64, "sha256": "sha256:" + "3" * 64},
                                       {"Cookie": lin.get("cookie", "")})
        chk("NEG.pending_upload_complete", "撤销后旧未完成上传 complete 被拒", 400 <= st < 500, "HTTP %s" % st)
    # 4) 停用账号 / 降权管理员
    ming_web, ming_st = d.login("mingjing")
    chk("NEG.disabled_login", "停用账号登录被拒", ming_web is None and ming_st in (401, 403), "HTTP %s" % ming_st)
    admin_new, ast = d.login("admin")
    chk("NEG.active_admin", "合法活跃管理员仍可登录", admin_new is not None and ast == 200, "HTTP %s" % ast)
    if admin_new:
        st = admin_new.request("GET", "/api/admin/overview")[0]
        chk("NEG.active_admin_api", "合法活跃管理员 /api/admin/overview=200", st == 200, "HTTP %s" % st)
    if a2.get("username"):
        a2web, a2st = d.login(a2["username"], a2.get("password"))
        chk("NEG.demoted_login", "降权管理员新登录=200（角色不再为 admin）", a2web is not None and a2st == 200, "HTTP %s" % a2st)
        if a2web:
            st = a2web.request("GET", "/api/admin/overview")[0]
            chk("NEG.demoted_admin_api", "降权管理员 /api/admin/overview=403", st == 403, "HTTP %s" % st)
    # 5) 治理终态不复活（HTTP 可观察面）
    st, doc, _ = HTTP(d.base).json("GET", "/api/works/wk_seedcityindex")
    chk("NEG.takedown", "下架作品匿名访问=410", st == 410, "HTTP %s" % st)
    st = HTTP(d.base).json("GET", "/api/works/wk_seedpalettelab")[0]
    chk("NEG.private", "转私作品匿名访问=404", st == 404, "HTTP %s" % st)
    if admin_new:
        st = admin_new.request("GET", "/api/works/wk_seedtrailspa")[0]
        ad = d.psql("select allow_download from works where id='wk_seedtrailspa'")
        chk("NEG.download_disabled", "关下载作品 allow_download=false", st == 200 and ad == "f",
            "HTTP %s allow_download=%s" % (st, ad))
        for vid, want in (("ver_seedridgev120", "withdrawn"), ("ver_seedridgev130", "quarantined")):
            status = d.psql("select status from work_versions where id='%s'" % vid)
            chk("NEG.version_%s" % want, "版本 %s 状态=%s" % (vid, want), status == want, "status=%s" % status)
        appr = (d.state.get("pendingApproval") or {}).get("approvalId", "")
        if appr:
            st, doc, _ = admin_new.json("GET", "/api/approvals/" + appr)
            status = doc.get("status") if isinstance(doc, dict) else ""
            chk("NEG.approval_cancel", "旧待审批经 approval_cancel 后=denied（不复活）",
                st == 200 and status == "denied", "HTTP %s status=%s" % (st, status))
        ca = d.state.get("consumedApproval") or {}
        cid = ca.get("approvalId", "")
        if cid:
            row = d.psql("select status||'|'||coalesce(extract(epoch from consumed_at)::text,'') "
                         "from approvals where id='%s'" % cid)
            parts = row.split("|", 1)
            cstatus = parts[0] if parts else ""
            cconsumed = parts[1] if len(parts) > 1 else ""
            chk("NEG.approval_consumed_state",
                "备份前已消费审批恢复/切流后仍=consumed 且 consumed_at 非空",
                cstatus == "consumed" and bool(cconsumed),
                "status=%s consumed_at=%s" % (cstatus, "present" if cconsumed else "missing"))
            st, doc, _ = admin_new.json("POST", "/api/approvals/%s/approve" % cid,
                                        {"reason": "AR-6 已消费审批重复 approve 负控"},
                                        {"X-CSRF-Token": admin_new.csrf()})
            code = ""
            if isinstance(doc, dict):
                code = (doc.get("error") or {}).get("code", "") if isinstance(doc.get("error"), dict) else doc.get("code", "")
            chk("NEG.approval_consumed_reapprove",
                "已消费审批再次 approve=409 approval_consumed（不复活可执行）",
                st == 409 and code == "approval_consumed", "HTTP %s code=%s" % (st, code))
            st, doc, _ = admin_new.json("POST", "/api/approvals/%s/deny" % cid,
                                        {"reason": "AR-6 已消费审批重复 deny 负控"},
                                        {"X-CSRF-Token": admin_new.csrf()})
            code = ""
            if isinstance(doc, dict):
                code = (doc.get("error") or {}).get("code", "") if isinstance(doc.get("error"), dict) else doc.get("code", "")
            chk("NEG.approval_consumed_deny",
                "已消费审批再次 deny=409 approval_consumed（不改变终态）",
                st == 409 and code == "approval_consumed", "HTTP %s code=%s" % (st, code))
            stw, wdoc, _ = HTTP(d.base).json("GET", "/api/works/" + ca.get("workId", ""))
            wobj = wdoc.get("work") if isinstance(wdoc, dict) and isinstance(wdoc.get("work"), dict) else wdoc
            wvis = wobj.get("visibility") if isinstance(wobj, dict) else ""
            chk("NEG.approval_consumed_work_state",
                "已消费审批对应作品保持公开（未重复执行/回退 pending）",
                stw == 200 and wvis == "public", "HTTP %s visibility=%s" % (stw, wvis))
    # 6) 已发布公开内容不受影响（新匿名读取）
    st = HTTP(d.base).json("GET", "/api/works/wk_seedcitywalk")[0]
    chk("NEG.published_unaffected", "未治理的已发布公开作品匿名 200", st == 200, "HTTP %s" % st)
    fails = sum(1 for r in results if r["result"] == "FAIL")
    payload = {"mode": "negative", "checkedAt": now(), "base": d.base, "checks": results,
               "pass": len(results) - fails, "fail": fails}
    os.makedirs(d.evidence, exist_ok=True)
    path = os.path.join(d.evidence, "post-cutover-negative-controls.json")
    with open(path, "w", encoding="utf-8") as fh:
        json.dump(payload, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    print("evidence=%s PASS=%d FAIL=%d" % (path, payload["pass"], fails))
    return 1 if fails else 0


def mode_positive(d):
    lin, st = d.login("linjian")
    d.check("POS.login", "撤销后新 Web 登录=200", lin is not None and st == 200, "HTTP %s" % st)
    if lin:
        st, data, _ = lin.json("GET", "/api/me")
        d.check("POS.me", "/api/me=200", st == 200 and bool(data.get("user")), "HTTP %s" % st)
        pw = d.state.get("privateWorkId", "")
        st = lin.json("GET", "/api/works/" + pw)[0]
        d.check("POS.private_owner", "新会话读私有作品=200", st == 200, "HTTP %s" % st)
        payload = b"# AR6 post-cutover upload\n"
        rec, err = d.upload_file(lin, "post-cutover.md", payload)
        d.check("POS.new_upload", "新会话可创建并写入上传", bool(rec), err or "uploadId present")
    st = HTTP(d.base).json("GET", "/api/works/wk_seedcitywalk")[0]
    d.check("POS.published", "已发布公开作品匿名 200", st == 200, "HTTP %s" % st)
    return d.write_evidence("post-cutover-positive")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("mode", choices=["bulk", "governance", "changes", "observe", "negative", "positive"])
    ap.add_argument("--env", required=True)
    ap.add_argument("--state", required=True)
    ap.add_argument("--evidence", required=True)
    ap.add_argument("--base", default="")
    ap.add_argument("--works", type=int, default=200)
    ap.add_argument("--put-grant", action="store_true")
    ap.add_argument("--backup-meta", default="")
    ap.add_argument("--changes-out", default="")
    args = ap.parse_args()
    d = Drill(args)
    fn = {"bulk": mode_bulk, "governance": mode_governance, "changes": mode_changes,
          "observe": mode_observe, "negative": mode_negative, "positive": mode_positive}[args.mode]
    if args.mode == "changes" and (not args.backup_meta or not args.changes_out):
        print("changes 模式需要 --backup-meta 与 --changes-out", file=sys.stderr)
        return 2
    return fn(d)


if __name__ == "__main__":
    sys.exit(main())
