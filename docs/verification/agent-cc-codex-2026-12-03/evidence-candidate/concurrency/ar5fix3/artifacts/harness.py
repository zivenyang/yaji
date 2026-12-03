#!/usr/bin/env python3
"""AR-5 并发治理/审批/通知证据夹具（仅标准库）。"""

import hashlib
import http.cookiejar
import json
import os
import random
import re
import secrets
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("AR5_BASE", "")
DEV_PASSWORD = os.environ.get("AR5_DEV_PASSWORD", "")
PSQL = os.environ.get("AR5_PSQL", "")
EVID = os.environ.get("AR5_EVID", "")
YAJID_LOG = os.environ.get("AR5_YAJID_LOG", "")
ONLY = {x.strip() for x in os.environ.get("AR5_ONLY", "").split(",") if x.strip()}
CHECKS = os.path.join(EVID, "checks.txt")
NOTES = os.path.join(EVID, "notes.log")
PHASE = "auto"


class ScenarioError(Exception):
    pass


def need(cond, msg):
    if not cond:
        raise ScenarioError(msg)


def utc_now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def append(path, text):
    with open(path, "a", encoding="utf-8") as fh:
        fh.write(text.rstrip("\n") + "\n")


def jd(obj):
    return json.dumps(obj, ensure_ascii=False, sort_keys=True)


def uid(prefix):
    return prefix + secrets.token_hex(6)


# ---------------------------------------------------------------------------
# 断言 / 证据上下文
# ---------------------------------------------------------------------------
class Ctx:
    def __init__(self):
        self.key = None
        self.dir = None
        self.steps = None
        self.dbf = None

    def begin(self, key):
        if ONLY and key not in ONLY:
            return False
        self.key = key
        self.dir = os.path.join(EVID, "scenario-%s-%s" % (PHASE, key))
        os.makedirs(self.dir, exist_ok=True)
        self.steps = os.path.join(self.dir, "steps.log")
        self.dbf = os.path.join(self.dir, "db.txt")
        return True

    def step(self, label, obj=None):
        if not self.steps:
            return
        append(self.steps, "%s | %s | %s" % (utc_now(), label, jd(obj if obj is not None else {})))

    def note(self, text):
        text = " ".join(str(text).split())
        append(NOTES, "NOTE  %s  %s" % (self.key or PHASE, text))
        self.step("NOTE", {"text": text})

    def check(self, cid, desc, ok, detail=""):
        detail = " ".join(str(detail).split())[:500]
        if ok:
            line = "PASS  %s  %s" % (cid, desc)
        else:
            line = "FAIL  %s  %s%s" % (cid, desc, ("（%s）" % detail) if detail else "")
            self.note("%s FAIL：%s" % (cid, detail or desc))
        append(CHECKS, line)
        print(line, flush=True)

    def db(self, label, sql, write=False):
        assert self.dbf, "db() 必须在 begin() 之后"
        try:
            proc = subprocess.run([PSQL, sql], capture_output=True, text=True, timeout=180)
            out = proc.stdout.rstrip("\n")
            rc = proc.returncode
            err = proc.stderr.strip()
        except Exception as exc:  # noqa: BLE001
            out, rc, err = "", 99, str(exc)
        append(self.dbf, "\n### %s %s rc=%s at=%s\n--sql--\n%s\n--out--\n%s%s" % (
            "FIXTURE-WRITE" if write else "read",
            label, rc, utc_now(), sql, out, ("\n--err--\n" + err) if err else ""))
        if rc != 0:
            raise ScenarioError("psql %s rc=%s %s" % (label, rc, err[:300]))
        return out

    def rows(self, label, sql):
        out = self.db(label, sql)
        return [line.split("|") for line in out.splitlines() if line]

    def val(self, label, sql):
        rows = self.rows(label, sql)
        return "|".join(rows[0]) if rows else ""

    def cnt(self, label, sql):
        v = self.val(label, sql)
        try:
            return int(v)
        except ValueError:
            return 0


def dbq(sql):
    """静默只读查询（轮询用；不逐条写入证据）。"""
    proc = subprocess.run([PSQL, sql], capture_output=True, text=True, timeout=120)
    return proc.stdout.strip()


# ---------------------------------------------------------------------------
# HTTP
# ---------------------------------------------------------------------------
class Sess:
    def __init__(self, name=""):
        self.name = name
        self.cookie = ""
        self.csrf = ""

    def req(self, method, path, body=None, ctype=None, headers=None, timeout=120):
        url = path if path.startswith("http") else BASE + path
        h = dict(headers or {})
        if ctype:
            h["Content-Type"] = ctype
        if self.cookie:
            h["Cookie"] = self.cookie
        if self.csrf and method not in ("GET", "HEAD"):
            h["X-CSRF-Token"] = self.csrf
        req = urllib.request.Request(url, data=body, method=method, headers=h)
        try:
            resp = urllib.request.urlopen(req, timeout=timeout)
            code, hdrs, raw = resp.status, resp.headers, resp.read()
        except urllib.error.HTTPError as exc:
            code, hdrs, raw = exc.code, exc.headers, exc.read()
        except Exception:  # noqa: BLE001
            return 0, {}, b""
        if not self.cookie:
            pairs = []
            for sc in (hdrs.get_all("Set-Cookie") or []):
                pair = sc.split(";")[0].strip()
                if "=" in pair:
                    pairs.append(pair)
            self.cookie = "; ".join(pairs)
        return code, hdrs, raw


def hget(headers, name):
    try:
        value = headers.get(name) if headers else ""
        return value or ""
    except Exception:  # noqa: BLE001
        return ""


def login(username):
    sess = Sess(username)
    code, _h, raw = sess.req(
        "POST", "/api/auth/login",
        json.dumps({"username": username, "password": DEV_PASSWORD}).encode(),
        "application/json")
    need(code == 200, "%s 登录失败 HTTP %s" % (username, code))
    data = json.loads(raw)
    sess.csrf = data.get("csrfToken", "")
    need(bool(sess.csrf), "%s 登录响应缺少 csrfToken" % username)
    return sess, data["user"]


def jreq(sess, method, path, payload=None, headers=None, raw_body=None, ctype="application/json"):
    if raw_body is not None:
        body = raw_body
    elif payload is not None:
        body = json.dumps(payload).encode()
    else:
        body = b""
    code, hdrs, raw = sess.req(method, path, body, ctype, headers)
    try:
        data = json.loads(raw) if raw else {}
    except Exception:  # noqa: BLE001
        data = {}
    return code, data, hdrs


def st(resp):
    return resp[0] if isinstance(resp, tuple) else 0


def rdata(resp):
    return resp[1] if isinstance(resp, tuple) and len(resp) > 1 else {}


def rhdr(resp, name):
    return hget(resp[2] if isinstance(resp, tuple) and len(resp) > 2 else {}, name)


def errcode(data):
    if not isinstance(data, dict):
        return ""
    err = data.get("error")
    return err.get("code", "") if isinstance(err, dict) else ""


def rcode(resp):
    return errcode(rdata(resp))


def rreason(resp):
    data = rdata(resp)
    err = data.get("error") if isinstance(data, dict) else None
    det = err.get("details") if isinstance(err, dict) and isinstance(err.get("details"), dict) else {}
    return det.get("reason", "")


def outcome_of(data):
    return data.get("outcome") if isinstance(data, dict) and isinstance(data.get("outcome"), dict) else {}


def approval_id(data):
    out = outcome_of(data)
    return out.get("approvalId", "") or (data.get("approvalId", "") if isinstance(data, dict) else "")


def rsum(resp):
    data = rdata(resp)
    err = data.get("error") if isinstance(data, dict) else None
    out = outcome_of(data)
    issue = data.get("issue") if isinstance(data, dict) and isinstance(data.get("issue"), dict) else {}
    return {
        "http": st(resp),
        "code": err.get("code", "") if isinstance(err, dict) else "",
        "message": (err.get("message", "") if isinstance(err, dict) else "")[:90],
        "reason": rreason(resp),
        "outcomeKind": out.get("kind", ""),
        "approvalId": approval_id(data),
        "issueState": issue.get("state", ""),
        "idempotentReplayed": rhdr(resp, "Idempotent-Replayed"),
    }


def log_pair(c, label, r1, r2):
    c.step(label, {"a": rsum(r1), "b": rsum(r2)})


# ---------------------------------------------------------------------------
# 业务夹具
# ---------------------------------------------------------------------------
def create_work(c, sess, title):
    code, data, _h = jreq(sess, "POST", "/api/works", {
        "title": title, "kind": "site", "summary": "AR5 并发证据合成作品", "tags": ["ar5-concurrency"]})
    need(code == 201, "创建作品失败 HTTP %s code=%s" % (code, errcode(data)))
    wid = data.get("id", "")
    need(bool(wid), "创建作品响应缺少 id")
    return wid


def create_version(c, sess, wid, semver, tag):
    boundary = "----ar5" + secrets.token_hex(8)
    content = ("<!doctype html><html><head><meta charset=\"utf-8\"><title>AR5 %s %s</title></head>"
               "<body><h1>%s</h1></body></html>" % (tag, semver, semver)).encode()
    body = (
        ("--%s\r\nContent-Disposition: form-data; name=\"semver\"\r\n\r\n%s\r\n" % (boundary, semver)).encode()
        + ("--%s\r\nContent-Disposition: form-data; name=\"notes\"\r\n\r\nAR5 fixture\r\n" % boundary).encode()
        + ("--%s\r\nContent-Disposition: form-data; name=\"artifact\"; filename=\"index.html\"\r\n"
           "Content-Type: text/html\r\n\r\n" % boundary).encode()
        + content
        + ("\r\n--%s--\r\n" % boundary).encode())
    code, _h, raw = sess.req("POST", "/api/works/%s/versions" % wid, body,
                             "multipart/form-data; boundary=" + boundary)
    need(code == 201, "创建版本 %s 失败 HTTP %s" % (semver, code))
    return json.loads(raw)["version"]


def confirm_legal(c, sess, wid, vid):
    code, data, _h = jreq(sess, "PATCH", "/api/works/%s/versions/%s" % (wid, vid), {
        "license": {"kind": "unspecified"},
        "copyright": {"holder": "AR5 fixture", "years": "2026", "notice": "(c) 2026 AR5 fixture"},
    })
    need(code == 200, "确认协议失败 HTTP %s code=%s" % (code, errcode(data)))


def publish(c, sess, wid, vid, idem=None, body=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "POST", "/api/works/%s/versions/%s/publish" % (wid, vid),
                {} if body is None else body, headers)


def withdraw(c, sess, wid, vid):
    return jreq(sess, "POST", "/api/works/%s/versions/%s/withdraw" % (wid, vid),
                {"reason": "AR5 并发撤回验证"})


def archive(c, sess, wid):
    return jreq(sess, "POST", "/api/works/%s/archive" % wid, {})


def visibility(c, sess, wid, vis, idem=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "PATCH", "/api/works/%s" % wid, {"visibility": vis}, headers)


def takedown_work(c, sess, wid):
    return jreq(sess, "POST", "/api/admin/works/%s/takedown" % wid, {
        "category": "malware", "internalReason": "AR5 并发验证作品下架理由"})


def takedown_version(c, sess, wid, vid):
    return jreq(sess, "POST", "/api/admin/works/%s/versions/%s/takedown" % (wid, vid), {
        "category": "malware", "internalReason": "AR5 并发验证版本隔离理由"})


def approve(c, sess, aid, reason="AR5 并发验证审批理由"):
    return jreq(sess, "POST", "/api/approvals/%s/approve" % aid, {"reason": reason})


def resolve(c, sess, wid, number, fixed, idem=None):
    headers = {"Idempotency-Key": idem} if idem else None
    return jreq(sess, "PATCH", "/api/works/%s/issues/%s" % (wid, number), {
        "state": "closed", "stateReason": "completed", "fixedVersionId": fixed}, headers)


def make_published(c, owner, title, semvers):
    wid = create_work(c, owner, title)
    versions = []
    for semver in semvers:
        version = create_version(c, owner, wid, semver, title)
        confirm_legal(c, owner, wid, version["id"])
        resp = publish(c, owner, wid, version["id"])
        need(st(resp) == 200 and outcome_of(rdata(resp)).get("kind") == "applied",
             "fixture 发布 %s 失败 HTTP %s code=%s" % (semver, st(resp), rcode(resp)))
        versions.append(version)
    return wid, versions


def make_public_auto(c, owner, wid):
    resp = visibility(c, owner, wid, "public")
    need(st(resp) == 200 and outcome_of(rdata(resp)).get("kind") == "applied",
         "auto 首次公开失败 HTTP %s code=%s" % (st(resp), rcode(resp)))


def make_issue(c, author, owner, wid, context_vid, assignee_ids):
    code, data, _h = jreq(author, "POST", "/api/works/%s/issues" % wid, {
        "title": "AR5 并发消费验证 " + uid(""),
        "body": "AR5 并发消费验证正文",
        "versionContextId": context_vid})
    need(code == 201, "创建 Issue 失败 HTTP %s code=%s" % (code, errcode(data)))
    issue = data.get("issue") or {}
    need(bool(issue.get("number")), "创建 Issue 响应缺少 number")
    if assignee_ids:
        code, data, _h = jreq(owner, "PATCH", "/api/works/%s/issues/%s" % (wid, issue["number"]),
                              {"assignees": assignee_ids})
        need(code == 200, "指派 Issue 失败 HTTP %s code=%s" % (code, errcode(data)))
    return issue


# ---------------------------------------------------------------------------
# 只读 DB 事实
# ---------------------------------------------------------------------------
def wf(c, wid):
    raw = c.val("work-facts-%s" % wid,
                "select visibility, coalesce(archived_at::text,''), moderation_state, "
                "coalesce(default_version_id,''), coalesce(latest_version_id,''), "
                "case when ever_public then '1' else '0' end from works where id='%s'" % wid)
    parts = raw.split("|")
    need(len(parts) == 6, "作品事实行缺失 wid=%s" % wid)
    return {"visibility": parts[0], "archived": parts[1], "moderation": parts[2],
            "default": parts[3], "latest": parts[4], "ever_public": parts[5]}


def version_status(c, vid):
    return c.val("version-status-%s" % vid, "select status from work_versions where id='%s'" % vid)


def approval_facts(c, aid):
    raw = c.val("approval-%s" % aid,
                "select status, coalesce(decision_reason,'') from approvals where id='%s'" % aid)
    parts = raw.split("|")
    need(len(parts) == 2, "审批事实行缺失 aid=%s" % aid)
    return {"status": parts[0], "reason": parts[1]}


def issue_facts(c, iid):
    raw = c.val("issue-%s" % iid,
                "select state, coalesce(state_reason,''), coalesce(fixed_version_id,'') "
                "from issues where id='%s'" % iid)
    parts = raw.split("|")
    need(len(parts) == 3, "Issue 事实行缺失 iid=%s" % iid)
    return {"state": parts[0], "reason": parts[1], "fixed": parts[2]}


def pending_approvals(c, wid):
    return c.cnt("pending-approvals-%s" % wid,
                 "select count(*) from approvals where target_id='%s' and status='pending'" % wid)


def audit_success(c, action, target):
    return c.cnt("audit-success-%s" % uid(""),
                 "select count(*) from audit where action='%s' and target_id='%s' and result='success'"
                 % (action, target))


def outbox_rows(c, issue_id):
    raw = c.db("outbox-%s" % issue_id,
               "select user_id, status, attempts, dedupe_key from notification_outbox "
               "where issue_id='%s' and type='issue_closed' order by user_id" % issue_id)
    rows = []
    for line in raw.splitlines():
        if not line:
            continue
        parts = line.split("|")
        rows.append({"user": parts[0], "status": parts[1] if len(parts) > 1 else "",
                     "attempts": int(parts[2]) if len(parts) > 2 and parts[2].isdigit() else 0,
                     "dedupe": parts[3] if len(parts) > 3 else ""})
    return rows


def notif_rows(c, issue_id):
    raw = c.db("notifications-%s" % issue_id,
               "select user_id, count(*) from notifications where issue_id='%s' "
               "and type='issue_closed' group by user_id order by user_id" % issue_id)
    rows = []
    for line in raw.splitlines():
        if not line:
            continue
        parts = line.split("|")
        rows.append({"user": parts[0], "count": int(parts[1]) if len(parts) > 1 and parts[1].isdigit() else 0})
    return rows


def wait_notifications(c, issue_id, expected, timeout=45):
    deadline = time.time() + timeout
    total = 0
    while time.time() < deadline:
        total = int(dbq("select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                        % issue_id) or "0")
        if total >= expected:
            break
        time.sleep(2)
    return total


def race(fn_a, fn_b, jitter=0.0):
    results = {}
    barrier = threading.Barrier(2)

    def run(name, fn):
        try:
            barrier.wait(timeout=15)
        except Exception:  # noqa: BLE001
            pass
        if jitter:
            time.sleep(random.uniform(0, jitter))
        try:
            results[name] = fn()
        except Exception as exc:  # noqa: BLE001
            results[name] = (0, {"error": {"code": "exception", "message": str(exc)}}, {})

    t1 = threading.Thread(target=run, args=("a", fn_a))
    t2 = threading.Thread(target=run, args=("b", fn_b))
    t1.start()
    t2.start()
    t1.join()
    t2.join()
    return results.get("a", (0, {}, {})), results.get("b", (0, {}, {}))


# ---------------------------------------------------------------------------
# A 组：并发治理 vs 发布/消费
# ---------------------------------------------------------------------------
def scenario_a1(c, u):
    if not c.begin("A1"):
        return
    branches = []
    for i in range(1, 5):
        tag = uid("a1")
        wid = create_work(c, u["owner"], "AR5 A1 %s" % tag)
        v = create_version(c, u["owner"], wid, "v1.0.0", tag)
        confirm_legal(c, u["owner"], wid, v["id"])
        rp, ra = race(lambda: publish(c, u["owner"], wid, v["id"]),
                      lambda: archive(c, u["owner"], wid), jitter=0.02)
        log_pair(c, "A1-%d race publish/archive" % i, rp, ra)
        facts = wf(c, wid)
        vst = version_status(c, v["id"])
        pa = audit_success(c, "version.publish", v["id"])
        aa = audit_success(c, "work.archive", wid)
        term = (st(ra) == 200 and facts["archived"] != "" and st(rp) in (200, 409)
                and ((vst == "published") == (st(rp) == 200)))
        c.check("A1-%d-TERM" % i, "第%d轮发布 vs 归档：归档终态且版本状态与发布响应一致" % i,
                term, "archive=%s publish=%s version=%s archived=%s"
                % (st(ra), st(rp), vst, bool(facts["archived"])))
        audit_ok = (pa == (1 if st(rp) == 200 else 0)) and aa == 1
        c.check("A1-%d-AUDIT" % i, "第%d轮：发布/归档成功动作各恰好一条 success 审计" % i,
                audit_ok, "publishAudit=%s archiveAudit=%s" % (pa, aa))
        branches.append(st(rp))
    c.note("A1 分支覆盖 publishStatus=%s（200=发布先于归档；409=归档先提交，版本保持 ready）" % branches)
    # 确定性：先归档再发布必须 409 work_archived 且无发布审计。
    tag = uid("a1d")
    wid = create_work(c, u["owner"], "AR5 A1D %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    ra = archive(c, u["owner"], wid)
    rp = publish(c, u["owner"], wid, v["id"])
    vst = version_status(c, v["id"])
    c.check("A1-DET-TERM", "归档后发布：409 work_archived 且版本保持 ready",
            st(ra) == 200 and st(rp) == 409 and rcode(rp) == "work_archived" and vst == "ready",
            "archive=%s publish=%s code=%s version=%s" % (st(ra), st(rp), rcode(rp), vst))
    c.check("A1-DET-AUDIT", "归档后发布被拒：不产生 version.publish success 审计",
            audit_success(c, "version.publish", v["id"]) == 0,
            "publishAudit=%s" % audit_success(c, "version.publish", v["id"]))


def scenario_a2(c, u):
    if not c.begin("A2"):
        return
    for i in range(1, 4):
        tag = uid("a2")
        wid = create_work(c, u["owner"], "AR5 A2 %s" % tag)
        v1 = create_version(c, u["owner"], wid, "v1.0.0", tag)
        confirm_legal(c, u["owner"], wid, v1["id"])
        need(st(publish(c, u["owner"], wid, v1["id"])) == 200, "fixture 发布 v1 失败")
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        rw, rp = race(lambda: withdraw(c, u["owner"], wid, v1["id"]),
                      lambda: publish(c, u["owner"], wid, v2["id"]), jitter=0.02)
        log_pair(c, "A2-%d race withdraw/publish" % i, rw, rp)
        s1 = version_status(c, v1["id"])
        s2 = version_status(c, v2["id"])
        facts = wf(c, wid)
        term = st(rw) == 200 and st(rp) == 200 and s1 == "withdrawn" and s2 == "published"
        c.check("A2-%d-TERM" % i, "第%d轮撤回 v1 vs 发布 v2：两版本各自终态一致" % i, term,
                "withdraw=%s publish=%s v1=%s v2=%s" % (st(rw), st(rp), s1, s2))
        pointer = facts["default"] == v2["id"] and facts["latest"] == v2["id"]
        c.check("A2-%d-POINTER" % i, "第%d轮：default/latest 指针只指向已发布 v2" % i, pointer,
                "default=%s latest=%s expect=%s" % (facts["default"], facts["latest"], v2["id"]))
        audit_ok = (audit_success(c, "version.withdraw", v1["id"]) == 1
                    and audit_success(c, "version.publish", v2["id"]) == 1)
        c.check("A2-%d-AUDIT" % i, "第%d轮：撤回与发布各恰好一条 success 审计" % i, audit_ok,
                "withdrawAudit=%s publishAudit=%s"
                % (audit_success(c, "version.withdraw", v1["id"]),
                   audit_success(c, "version.publish", v2["id"])))


def scenario_a3(c, u):
    if not c.begin("A3"):
        return
    for i in range(1, 4):
        tag = uid("a3")
        wid, vs = make_published(c, u["owner"], "AR5 A3 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        rt, rp = race(lambda: takedown_work(c, u["admin"], wid),
                      lambda: publish(c, u["owner"], wid, v2["id"]), jitter=0.02)
        log_pair(c, "A3-%d race takedown/publish" % i, rt, rp)
        facts = wf(c, wid)
        s2 = version_status(c, v2["id"])
        term = (st(rt) == 200 and facts["moderation"] == "taken_down"
                and st(rp) in (200, 410) and ((s2 == "published") == (st(rp) == 200)))
        c.check("A3-%d-TERM" % i, "第%d轮下架 vs 发布：作品 taken_down 且版本状态与响应一致" % i,
                term, "takedown=%s publish=%s moderation=%s v2=%s"
                % (st(rt), st(rp), facts["moderation"], s2))
        audit_ok = (audit_success(c, "work.takedown", wid) == 1
                    and audit_success(c, "version.publish", v2["id"]) == (1 if st(rp) == 200 else 0))
        c.check("A3-%d-AUDIT" % i, "第%d轮：下架/发布成功动作各恰好一条 success 审计" % i,
                audit_ok, "takedownAudit=%s publishAudit=%s"
                % (audit_success(c, "work.takedown", wid),
                   audit_success(c, "version.publish", v2["id"])))


def scenario_a4(c, u):
    if not c.begin("A4"):
        return
    for i in range(1, 5):
        tag = uid("a4")
        wid, vs = make_published(c, u["owner"], "AR5 A4 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        vid = vs[0]["id"]
        # 前两轮严格同时发起（暴露真实并发锁序），后两轮小抖动（观察可类型化拒绝的分支）。
        jitter = 0.0 if i <= 2 else 0.02
        rq, rw = race(lambda: takedown_version(c, u["admin"], wid, vid),
                      lambda: withdraw(c, u["owner"], wid, vid), jitter=jitter)
        log_pair(c, "A4-%d race quarantine/withdraw" % i, rq, rw)
        vst = version_status(c, vid)
        q_ok, w_ok = st(rq) == 200, st(rw) == 200
        expected = "quarantined" if q_ok else ("withdrawn" if w_ok else "")
        term = (q_ok != w_ok) and vst == expected
        c.check("A4-%d-TERM" % i, "第%d轮版本隔离 vs 撤回：只产生一个一致终态" % i, term,
                "quarantine=%s withdraw=%s version=%s expect=%s" % (st(rq), st(rw), vst, expected))
        aq = audit_success(c, "version.quarantine", vid)
        aw = audit_success(c, "version.withdraw", vid)
        audit_ok = (aq + aw == 1) and aq == (1 if q_ok else 0) and aw == (1 if w_ok else 0)
        c.check("A4-%d-AUDIT" % i, "第%d轮：仅赢家产生一条 success 审计" % i, audit_ok,
                "quarantineAudit=%s withdrawAudit=%s" % (aq, aw))
        loser = rw if q_ok else rq
        typed = st(loser) == 409 and errcode(rdata(loser)) in ("invalid_state", "work_quarantined")
        c.check("A4-%d-LOSER" % i, "第%d轮：并发败者返回类型化 409（不得 500）" % i, typed,
                "loserHttp=%s code=%s" % (st(loser), rcode(loser)))
        if not typed:
            c.note("A4 第%d轮并发版本处置败者 HTTP=%s code=%s（期望 409；yajid 日志可见 deadlock 时为 PG 死锁未映射）"
                   % (i, st(loser), rcode(loser)))


def scenario_a5(c, u):
    if not c.begin("A5"):
        return
    for i in range(1, 4):
        tag = uid("a5")
        wid, vs = make_published(c, u["owner"], "AR5 A5 %s" % tag, ["v1.0.0"])
        make_public_auto(c, u["owner"], wid)
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
        issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
        rt, rr = race(lambda: takedown_work(c, u["admin"], wid),
                      lambda: resolve(c, u["owner"], wid, issue["number"], v2["id"]), jitter=0.02)
        log_pair(c, "A5-%d race takedown/resolve" % i, rt, rr)
        facts = wf(c, wid)
        ifacts = issue_facts(c, issue["id"])
        closed = ifacts["state"] == "closed"
        term = (st(rt) == 200 and facts["moderation"] == "taken_down"
                and st(rr) in (200, 409, 410) and closed == (st(rr) == 200)
                and (not closed or ifacts["fixed"] == v2["id"]))
        c.check("A5-%d-TERM" % i, "第%d轮下架 vs 消费：Issue 关闭与 resolve 响应一致、无半状态" % i,
                term, "takedown=%s resolve=%s issue=%s fixed=%s moderation=%s"
                % (st(rt), st(rr), ifacts["state"], ifacts["fixed"], facts["moderation"]))
        audit_ok = (audit_success(c, "work.takedown", wid) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0))
        c.check("A5-%d-AUDIT" % i, "第%d轮：下架/关闭 Issue 成功动作各恰好一条 success 审计" % i,
                audit_ok, "takedownAudit=%s issueCloseAudit=%s"
                % (audit_success(c, "work.takedown", wid),
                   audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        expect_rows = 2 if closed else 0
        outbox_ok = len(rows) == expect_rows and len({r["user"] for r in rows}) == expect_rows
        c.check("A5-%d-OUTBOX" % i, "第%d轮：仅 issue 关闭时登记每个接收方一条 outbox" % i,
                outbox_ok, "rows=%s expect=%s users=%s"
                % (len(rows), expect_rows, sorted({r["user"] for r in rows})))


def scenario_a6(c, u):
    if not c.begin("A6"):
        return
    for i in range(1, 4):
        tag = uid("a6")
        wid, vs = make_published(c, u["owner"], "AR5 A6 %s" % tag, ["v1.0.0"])
        v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
        confirm_legal(c, u["owner"], wid, v2["id"])
        need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
        issue = make_issue(c, u["owner"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
        ra, rr = race(lambda: archive(c, u["owner"], wid),
                      lambda: resolve(c, u["owner"], wid, issue["number"], v2["id"]), jitter=0.02)
        log_pair(c, "A6-%d race archive/resolve" % i, ra, rr)
        facts = wf(c, wid)
        ifacts = issue_facts(c, issue["id"])
        closed = ifacts["state"] == "closed"
        term = (st(ra) == 200 and facts["archived"] != "" and st(rr) in (200, 409)
                and closed == (st(rr) == 200))
        c.check("A6-%d-TERM" % i, "第%d轮归档 vs 消费：归档终态且 Issue 关闭与 resolve 响应一致" % i,
                term, "archive=%s resolve=%s issue=%s archived=%s"
                % (st(ra), st(rr), ifacts["state"], bool(facts["archived"])))
        audit_ok = (audit_success(c, "work.archive", wid) == 1
                    and audit_success(c, "issue.close", issue["id"]) == (1 if closed else 0))
        c.check("A6-%d-AUDIT" % i, "第%d轮：归档/关闭 Issue 成功动作各恰好一条 success 审计" % i,
                audit_ok, "archiveAudit=%s issueCloseAudit=%s"
                % (audit_success(c, "work.archive", wid),
                   audit_success(c, "issue.close", issue["id"])))
        rows = outbox_rows(c, issue["id"])
        expect_rows = 1 if closed else 0
        outbox_ok = len(rows) == expect_rows
        c.check("A6-%d-OUTBOX" % i, "第%d轮：仅 issue 关闭时登记指派人一条 outbox" % i,
                outbox_ok, "rows=%s expect=%s" % (len(rows), expect_rows))


# ---------------------------------------------------------------------------
# B 组：幂等与类型化 outcome
# ---------------------------------------------------------------------------
def scenario_b1(c, u):
    if not c.begin("B1"):
        return
    tag = uid("b1")
    wid = create_work(c, u["owner"], "AR5 B1 %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    key = "ar5-idem-same-" + tag
    body = {"confirm": False}
    r1, r2 = race(lambda: publish(c, u["owner"], wid, v["id"], key, body),
                  lambda: publish(c, u["owner"], wid, v["id"], key, body))
    log_pair(c, "B1 same-key race", r1, r2)
    statuses = [st(r1), st(r2)]
    replay1 = rhdr(r1, "Idempotent-Replayed")
    replay2 = rhdr(r2, "Idempotent-Replayed")
    winners = [r for r in (r1, r2) if st(r) == 200]
    losers = [r for r in (r1, r2) if st(r) != 200]
    conc_ok = (len(winners) >= 1 and all(st(r) == 200 and rhdr(r, "Idempotent-Replayed") == "true"
                                         for r in losers if st(r) == 200)
               and all(st(r) == 409 and rcode(r) == "processing" for r in losers if st(r) == 409))
    vst = version_status(c, v["id"])
    exec_ok = vst == "published" and audit_success(c, "version.publish", v["id"]) == 1
    c.check("B1-CONC", "同键同参并发：一次执行，其余为重放或 processing", conc_ok and exec_ok,
            "statuses=%s replayHeaders=%s,%s version=%s" % (statuses, replay1, replay2, vst))
    # 重试原键原参
    r3 = publish(c, u["owner"], wid, v["id"], key, body)
    retry_ok = st(r3) == 200 and rhdr(r3, "Idempotent-Replayed") == "true" \
        and audit_success(c, "version.publish", v["id"]) == 1
    c.check("B1-RETRY", "同键同参重试：200 重放且不新增 success 审计", retry_ok,
            "http=%s replayed=%s audit=%s"
            % (st(r3), rhdr(r3, "Idempotent-Replayed"), audit_success(c, "version.publish", v["id"])))
    r4 = publish(c, u["owner"], wid, v["id"], key, {"confirm": True})
    mismatch_ok = (st(r4) == 409 and rcode(r4) == "idempotency_conflict"
                   and rreason(r4) == "payload_mismatch")
    c.check("B1-CONFLICT", "同键异参：409 idempotency_conflict / payload_mismatch", mismatch_ok,
            "http=%s code=%s reason=%s" % (st(r4), rcode(r4), rreason(r4)))
    idem_count = c.cnt("idem-key-row",
                       "select count(*) from idempotency_keys where principal like 'user:%%' "
                       "and key='%s'" % key)
    c.check("B1-AUDIT", "幂等记录唯一且版本只发布一次", idem_count == 1 and
            audit_success(c, "version.publish", v["id"]) == 1,
            "idemRows=%s publishAudit=%s"
            % (idem_count, audit_success(c, "version.publish", v["id"])))


def scenario_b2(c, u):
    if not c.begin("B2"):
        return
    tag = uid("b2")
    wid = create_work(c, u["owner"], "AR5 B2 %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    key = "ar5-idem-diff-" + tag
    body_a = {"confirm": False}
    body_b = {"confirm": True}
    r1, r2 = race(lambda: publish(c, u["owner"], wid, v["id"], key, body_a),
                  lambda: publish(c, u["owner"], wid, v["id"], key, body_b))
    log_pair(c, "B2 same-key diff-body race", r1, r2)
    statuses = [st(r1), st(r2)]
    vst = version_status(c, v["id"])
    audit = audit_success(c, "version.publish", v["id"])
    conc_ok = (statuses.count(200) == 1 and vst == "published" and audit == 1
               and all(st(r) in (200, 409) for r in (r1, r2)))
    c.check("B2-CONC", "同键异参并发：恰一个请求执行，无重复发布审计", conc_ok,
            "statuses=%s version=%s publishAudit=%s" % (statuses, vst, audit))
    ra = publish(c, u["owner"], wid, v["id"], key, body_a)
    rb = publish(c, u["owner"], wid, v["id"], key, body_b)
    replay_a = st(ra) == 200 and rhdr(ra, "Idempotent-Replayed") == "true"
    replay_b = st(rb) == 200 and rhdr(rb, "Idempotent-Replayed") == "true"
    conflict_a = st(ra) == 409 and rcode(ra) == "idempotency_conflict" and rreason(ra) == "payload_mismatch"
    conflict_b = st(rb) == 409 and rcode(rb) == "idempotency_conflict" and rreason(rb) == "payload_mismatch"
    winner_ok = (replay_a and conflict_b) or (replay_b and conflict_a)
    c.check("B2-WINNER", "并发后按原参数重试仅赢家重放，另一方为安全冲突信息", winner_ok,
            "A(http=%s replayed=%s code=%s) B(http=%s replayed=%s code=%s)"
            % (st(ra), rhdr(ra, "Idempotent-Replayed"), rcode(ra),
               st(rb), rhdr(rb, "Idempotent-Replayed"), rcode(rb)))
    c.check("B2-AUDIT", "同键异参并发后仍只有一条发布 success 审计",
            audit_success(c, "version.publish", v["id"]) == 1,
            "publishAudit=%s" % audit_success(c, "version.publish", v["id"]))


def scenario_b3(c, u):
    if not c.begin("B3"):
        return
    tag = uid("b3")
    # publish outcome
    wid = create_work(c, u["owner"], "AR5 B3 publish %s" % tag)
    v = create_version(c, u["owner"], wid, "v1.0.0", tag)
    confirm_legal(c, u["owner"], wid, v["id"])
    rp = publish(c, u["owner"], wid, v["id"])
    out = outcome_of(rdata(rp))
    pub_ok = (st(rp) == 200 and out.get("kind") == "applied"
              and out.get("status") == "published" and out.get("versionId") == v["id"]
              and out.get("workId") == wid)
    c.check("B3-PUBLISH-OUTCOME", "发布 200：outcome.kind=applied 且带版本/作品引用", pub_ok,
            "http=%s outcome=%s" % (st(rp), jd(out)))
    # visibility auto outcome
    wid2, _vs = make_published(c, u["owner"], "AR5 B3 vis %s" % tag, ["v1.0.0"])
    rv = visibility(c, u["owner"], wid2, "public")
    outv = outcome_of(rdata(rv))
    vis_ok = st(rv) == 200 and outv.get("kind") == "applied" and outv.get("visibility") == "public"
    c.check("B3-VIS-OUTCOME", "auto 首次公开 200：outcome.kind=applied visibility=public", vis_ok,
            "http=%s outcome=%s" % (st(rv), jd(outv)))
    # resolve outcome + 并发同键消费
    wid3, vs3 = make_published(c, u["owner"], "AR5 B3 resolve %s" % tag, ["v1.0.0"])
    make_public_auto(c, u["owner"], wid3)
    v2 = create_version(c, u["owner"], wid3, "v1.0.1", tag)
    confirm_legal(c, u["owner"], wid3, v2["id"])
    need(st(publish(c, u["owner"], wid3, v2["id"])) == 200, "fixture 发布 v2 失败")
    issue = make_issue(c, u["author"], u["owner"], wid3, vs3[0]["id"], [u["admin"].name])
    key = "ar5-b3-resolve-" + tag
    r1, r2 = race(lambda: resolve(c, u["owner"], wid3, issue["number"], v2["id"], key),
                  lambda: resolve(c, u["owner"], wid3, issue["number"], v2["id"], key))
    log_pair(c, "B3 resolve race", r1, r2)
    winners = [r for r in (r1, r2) if st(r) == 200 and not rcode(r)]
    loser_ok = all(st(r) == 409 and rcode(r) == "processing" for r in (r1, r2)
                   if st(r) != 200 and not (st(r) == 200 and rhdr(r, "Idempotent-Replayed") == "true"))
    r3 = resolve(c, u["owner"], wid3, issue["number"], v2["id"], key)
    replay_ok = st(r3) == 200 and rhdr(r3, "Idempotent-Replayed") == "true"
    outr = {}
    for r in (r1, r2, r3):
        if st(r) == 200:
            outr = outcome_of(rdata(r))
            if outr.get("kind") == "applied":
                break
    resolve_ok = (outr.get("kind") == "applied" and outr.get("state") == "closed"
                  and outr.get("stateReason") == "completed"
                  and outr.get("fixedVersionId") == v2["id"] and outr.get("issueId") == issue["id"])
    c.check("B3-RESOLVE-OUTCOME", "Issue resolve：outcome.kind=applied 且带 closed/completed/fixedVersionId",
            resolve_ok, "outcome=%s" % jd(outr))
    ifacts = issue_facts(c, issue["id"])
    c.check("B3-CONC", "并发同键消费：一次执行 + 重放，Issue 只关闭一次",
            replay_ok and ifacts["state"] == "closed" and audit_success(c, "issue.close", issue["id"]) == 1,
            "replay=%s issue=%s audit=%s"
            % (replay_ok, ifacts["state"], audit_success(c, "issue.close", issue["id"])))
    rows = outbox_rows(c, issue["id"])
    c.check("B3-OUTBOX", "并发消费只登记每个接收方一条 outbox（作者+指派人）",
            len(rows) == 2 and len({r["user"] for r in rows}) == 2,
            "rows=%s users=%s" % (len(rows), sorted({r["user"] for r in rows})))
    total = wait_notifications(c, issue["id"], 2, timeout=20)
    nrows = notif_rows(c, issue["id"])
    c.check("B3-DELIVERY", "并发消费后每接收方恰好一条 issue_closed 通知",
            total == 2 and sorted(r["count"] for r in nrows) == [1, 1],
            "total=%s rows=%s" % (total, nrows))


# ---------------------------------------------------------------------------
# C 组：通知 outbox
# ---------------------------------------------------------------------------
def scenario_c1(c, u):
    if not c.begin("C1"):
        return
    tag = uid("c1")
    wid, vs = make_published(c, u["owner"], "AR5 C1 %s" % tag, ["v1.0.0"])
    make_public_auto(c, u["owner"], wid)
    v2 = create_version(c, u["owner"], wid, "v1.0.1", tag)
    confirm_legal(c, u["owner"], wid, v2["id"])
    need(st(publish(c, u["owner"], wid, v2["id"])) == 200, "fixture 发布 v2 失败")
    issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"],
                       [u["admin"].name, u["author"].name])
    key = "ar5-c1-resolve-" + tag
    rr = resolve(c, u["owner"], wid, issue["number"], v2["id"], key)
    c.step("C1 resolve", rsum(rr))
    rows = outbox_rows(c, issue["id"])
    users = sorted({r["user"] for r in rows})
    c.check("C1-FANOUT", "多接收人（作者兼指派人）：同一用户只一条 outbox",
            len(rows) == 2 and users == sorted([u["admin"].name, u["author"].name]),
            "rows=%s users=%s" % (len(rows), users))
    dedupes = [r["dedupe"] for r in rows]
    pairs = {(r["user"], r["dedupe"]) for r in rows}
    c.check("C1-DEDUPE", "outbox (user,dedupe_key) 唯一；各接收方共享事件 dedupe 前缀",
            len(pairs) == 2 and all(d.startswith("issue_closed:" + issue["id"] + ":") for d in dedupes),
            "userDedupePairs=%s dedupe=%s" % (len(pairs), dedupes))
    wait_notifications(c, issue["id"], 2, timeout=15)
    nrows = notif_rows(c, issue["id"])
    c.check("C1-DELIVERY", "投递后每接收方恰好一条 issue_closed 通知",
            sorted(r["count"] for r in nrows) == [1, 1],
            "notifications=%s outbox=%s" % (nrows, rows))
    rr2 = resolve(c, u["owner"], wid, issue["number"], v2["id"], key)
    time.sleep(0.5)
    rows2 = outbox_rows(c, issue["id"])
    nrows2 = notif_rows(c, issue["id"])
    c.check("C1-REPLAY", "同键重放不新增 outbox/通知/审计",
            st(rr2) == 200 and rhdr(rr2, "Idempotent-Replayed") == "true"
            and len(rows2) == 2 and sorted(r["count"] for r in nrows2) == [1, 1]
            and audit_success(c, "issue.close", issue["id"]) == 1,
            "replay=%s replayedHdr=%s outbox=%s notif=%s audit=%s"
            % (st(rr2), rhdr(rr2, "Idempotent-Replayed"), len(rows2), nrows2,
               audit_success(c, "issue.close", issue["id"])))


def scenario_c2(c, u):
    if not c.begin("C2"):
        return
    tag = uid("c2")
    wid, vs = make_published(c, u["owner"], "AR5 C2 %s" % tag, ["v1.0.0", "v1.0.1"])
    make_public_auto(c, u["owner"], wid)
    issue = make_issue(c, u["author"], u["owner"], wid, vs[0]["id"], [u["admin"].name])
    key = "ar5-c2-resolve-" + tag
    c.db("inject-notify-failure",
         "create or replace function yaji_ar5_reject_closed() returns trigger language plpgsql as $$ "
         "begin if new.dedupe_key like 'issue_closed:%' then raise exception 'injected notification failure'; "
         "end if; return new; end $$", write=True)
    c.db("create-notify-failure-trigger",
         "create trigger yaji_ar5_reject_closed before insert on notifications for each row "
         "execute function yaji_ar5_reject_closed()", write=True)
    try:
        rr = resolve(c, u["owner"], wid, issue["number"], vs[1]["id"], key)
        time.sleep(0.6)
        c.step("C2 resolve under delivery failure", rsum(rr))
        ifacts = issue_facts(c, issue["id"])
        idem = c.cnt("c2-idem-row",
                     "select count(*) from idempotency_keys where principal like 'user:%%' and key='%s'" % key)
        rows = outbox_rows(c, issue["id"])
        notif_before = c.cnt("c2-notif-before",
                             "select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                             % issue["id"])
        business_ok = (st(rr) == 200 and outcome_of(rdata(rr)).get("kind") == "applied"
                       and ifacts["state"] == "closed" and ifacts["fixed"] == vs[1]["id"]
                       and audit_success(c, "issue.close", issue["id"]) == 1 and idem == 1)
        c.check("C2-BUSINESS", "投递失败不回滚业务：Issue 已关闭、修复版已关联、审计/幂等已提交",
                business_ok, "http=%s issue=%s fixed=%s audit=%s idem=%s"
                % (st(rr), ifacts["state"], ifacts["fixed"],
                   audit_success(c, "issue.close", issue["id"]), idem))
        c.check("C2-FAILSTATE", "首次投递失败：outbox 保留 failed 且无通知落库",
                len(rows) == 2 and all(r["status"] == "failed" and r["attempts"] >= 1 for r in rows)
                and notif_before == 0,
                "outbox=%s notifications=%s" % (rows, notif_before))
    finally:
        c.db("drop-notify-failure-trigger",
             "drop trigger if exists yaji_ar5_reject_closed on notifications", write=True)
        c.db("drop-notify-failure-function",
             "drop function if exists yaji_ar5_reject_closed()", write=True)
    # 等待后台 dispatcher/请求触发重投（失败退避 15s 后到期）。
    deadline = time.time() + 45
    total = 0
    while time.time() < deadline:
        dbq("select 1")  # 触发一次 DB 调用（无副作用）
        total = int(dbq("select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                        % issue["id"]) or "0")
        if total >= 2:
            break
        # 任意 2xx API 请求会在提交后触发 Dispatch。
        jreq(u["author"], "GET", "/api/me/notifications?limit=5")
        time.sleep(2)
    rows = outbox_rows(c, issue["id"])
    nrows = notif_rows(c, issue["id"])
    ifacts = issue_facts(c, issue["id"])
    retry_ok = (total == 2 and len(rows) == 2 and all(r["status"] == "sent" for r in rows)
                and sorted(r["count"] for r in nrows) == [1, 1]
                and ifacts["state"] == "closed")
    c.check("C2-RETRY", "恢复后重投：每个接收方恰好一条，outbox 全部 sent，业务终态不变",
            retry_ok, "total=%s outbox=%s notif=%s issue=%s"
            % (total, rows, nrows, ifacts["state"]))
    rr2 = resolve(c, u["owner"], wid, issue["number"], vs[1]["id"], key)
    time.sleep(0.5)
    total2 = c.cnt("c2-notif-after-replay",
                   "select count(*) from notifications where issue_id='%s' and type='issue_closed'"
                   % issue["id"])
    rows2 = outbox_rows(c, issue["id"])
    c.check("C2-REPLAY", "成功终态同键重放：不重复投递、不新增 outbox",
            st(rr2) == 200 and rhdr(rr2, "Idempotent-Replayed") == "true"
            and total2 == 2 and len(rows2) == 2,
            "replay=%s replayedHdr=%s notifications=%s outbox=%s"
            % (st(rr2), rhdr(rr2, "Idempotent-Replayed"), total2, len(rows2)))


# ---------------------------------------------------------------------------
# D 组：manual 审批
# ---------------------------------------------------------------------------
def scenario_d1(c, u):
    if not c.begin("D1"):
        return
    tag = uid("d1")
    wid, vs = make_published(c, u["owner"], "AR5 D1 %s" % tag, ["v1.0.0"])
    rv = visibility(c, u["owner"], wid, "public")
    out = outcome_of(rdata(rv))
    aid = approval_id(rdata(rv))
    c.step("D1 request public", rsum(rv))
    c.check("D1-PENDING", "manual 首次公开返回 202 且 outcome.kind=pending_approval",
            st(rv) == 202 and out.get("kind") == "pending_approval" and bool(aid),
            "http=%s outcome=%s" % (st(rv), jd(out)))
    facts = wf(c, wid)
    af = approval_facts(c, aid)
    c.check("D1-PRIVATE", "审批等待期间作品保持私有、审批 pending",
            facts["visibility"] != "public" and af["status"] == "pending" and facts["ever_public"] == "0",
            "visibility=%s approval=%s" % (facts["visibility"], af["status"]))
    ra = approve(c, u["admin"], aid)
    af2 = approval_facts(c, aid)
    facts2 = wf(c, wid)
    c.check("D1-CONSUME", "管理员批准：审批 consumed、作品公开、恰一条 success 审计",
            st(ra) == 200 and af2["status"] == "consumed" and facts2["visibility"] == "public"
            and audit_success(c, "approval.approve", aid) == 1,
            "http=%s approval=%s visibility=%s audit=%s"
            % (st(ra), af2["status"], facts2["visibility"],
               audit_success(c, "approval.approve", aid)))
    ra2 = approve(c, u["admin"], aid)
    c.check("D1-RETRY", "已消费审批重试：409 approval_consumed 且审计不增",
            st(ra2) == 409 and rcode(ra2) == "approval_consumed"
            and audit_success(c, "approval.approve", aid) == 1,
            "http=%s code=%s audit=%s"
            % (st(ra2), rcode(ra2), audit_success(c, "approval.approve", aid)))
    rv2 = visibility(c, u["owner"], wid, "public")
    c.check("D1-REAPPLY", "已公开作品再次设公开：outcome.kind=applied 且不产生新 pending",
            st(rv2) == 200 and outcome_of(rdata(rv2)).get("kind") == "applied"
            and pending_approvals(c, wid) == 0,
            "http=%s outcome=%s pending=%s"
            % (st(rv2), jd(outcome_of(rdata(rv2))), pending_approvals(c, wid)))


def scenario_d2(c, u):
    if not c.begin("D2"):
        return
    branch = []
    for i in range(1, 5):
        tag = uid("d2")
        wid, vs = make_published(c, u["owner"], "AR5 D2 %s" % tag, ["v1.0.0"])
        rq = visibility(c, u["owner"], wid, "public")
        aid = approval_id(rdata(rq))
        need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
        ra, rr = race(lambda: approve(c, u["admin"], aid),
                      lambda: archive(c, u["owner"], wid), jitter=0.02)
        log_pair(c, "D2-%d race approve/archive" % i, ra, rr)
        af = approval_facts(c, aid)
        facts = wf(c, wid)
        pending = pending_approvals(c, wid)
        term = (st(rr) == 200 and st(ra) in (200, 409) and af["status"] in ("consumed", "cancelled")
                and facts["archived"] != "" and pending == 0)
        if af["status"] == "consumed":
            term = term and facts["ever_public"] == "1"
        else:
            term = term and facts["visibility"] != "public"
        c.check("D2-%d-TERM" % i, "第%d轮批准 vs 归档撤销：单一审批终态且作品未违规复活" % i,
                term, "approve=%s archive=%s approval=%s visibility=%s archived=%s pending=%s"
                % (st(ra), st(rr), af["status"], facts["visibility"], bool(facts["archived"]), pending))
        audit_ok = (audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
                    and audit_success(c, "work.archive", wid) == 1)
        c.check("D2-%d-AUDIT" % i, "第%d轮：批准/归档成功动作各恰好一条 success 审计" % i,
                audit_ok, "approveAudit=%s archiveAudit=%s"
                % (audit_success(c, "approval.approve", aid),
                   audit_success(c, "work.archive", wid)))
        before_status = af["status"]
        before_visibility = facts["visibility"]
        retry = approve(c, u["admin"], aid)
        af3 = approval_facts(c, aid)
        facts3 = wf(c, wid)
        retry_ok = (st(retry) == 409 and rcode(retry) in ("approval_consumed", "approval_cancelled")
                    and af3["status"] == before_status
                    and facts3["visibility"] == before_visibility
                    and audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
                    and (af3["status"] != "cancelled" or facts3["visibility"] != "public"))
        c.check("D2-%d-NOREVIVE" % i, "第%d轮：撤销/消费后重试不复活、不新增审计" % i, retry_ok,
                "retry=%s code=%s approval=%s visibility=%s"
                % (st(retry), rcode(retry), af3["status"], facts3["visibility"]))
        branch.append("%s/%s" % (st(ra), af["status"]))
    c.note("D2 分支覆盖 approveHttp/approvalStatus=%s" % branch)


def scenario_d3(c, u):
    if not c.begin("D3"):
        return
    tag = uid("d3")
    wid, vs = make_published(c, u["owner"], "AR5 D3 %s" % tag, ["v1.0.0"])
    rq = visibility(c, u["owner"], wid, "public")
    aid = approval_id(rdata(rq))
    need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
    rr = archive(c, u["owner"], wid)
    ra = approve(c, u["admin"], aid)
    af = approval_facts(c, aid)
    facts = wf(c, wid)
    c.check("D3-CANCEL", "归档撤销 pending 审批后再批准：409 approval_cancelled 且权限不复活",
            st(rr) == 200 and st(ra) == 409 and rcode(ra) == "approval_cancelled"
            and af["status"] == "cancelled" and facts["visibility"] != "public"
            and audit_success(c, "approval.approve", aid) == 0,
            "archive=%s approve=%s code=%s approval=%s visibility=%s audit=%s"
            % (st(rr), st(ra), rcode(ra), af["status"], facts["visibility"],
               audit_success(c, "approval.approve", aid)))
    ra2 = approve(c, u["admin"], aid)
    facts2 = wf(c, wid)
    c.check("D3-NOREVIVE", "已撤销审批再次批准仍 409 且作品保持非公开",
            st(ra2) == 409 and rcode(ra2) == "approval_cancelled"
            and facts2["visibility"] != "public",
            "http=%s code=%s visibility=%s" % (st(ra2), rcode(ra2), facts2["visibility"]))


def scenario_d4(c, u):
    if not c.begin("D4"):
        return
    for i in range(1, 3):
        tag = uid("d4")
        wid, vs = make_published(c, u["owner"], "AR5 D4 %s" % tag, ["v1.0.0"])
        r1, r2 = race(lambda: visibility(c, u["owner"], wid, "public", "ar5-vis-a-" + tag),
                      lambda: visibility(c, u["owner"], wid, "public", "ar5-vis-b-" + tag))
        log_pair(c, "D4-%d concurrent first-public" % i, r1, r2)
        ids = sorted({approval_id(rdata(r1)), approval_id(rdata(r2))} - {""})
        pending = pending_approvals(c, wid)
        c.check("D4-%d-PENDING" % i, "第%d轮并发首次公开：同一作品只应保留 1 条 pending 审批" % i,
                pending == 1, "responses=202x%d pendingApprovals=%s approvalIds=%s"
                % (sum(1 for r in (r1, r2) if st(r) == 202), pending, ids))
        if len(ids) >= 2:
            a1, a2 = race(lambda: approve(c, u["admin"], ids[0]),
                          lambda: approve(c, u["admin"], ids[1]), jitter=0.02)
            log_pair(c, "D4-%d approve both" % i, a1, a2)
            states = {approval_facts(c, aid)["status"] for aid in ids}
            facts = wf(c, wid)
            success = sum(1 for r in (a1, a2) if st(r) == 200)
            audits = sum(audit_success(c, "approval.approve", aid) for aid in ids)
            consume_ok = (success == 1 and facts["visibility"] == "public"
                          and states == {"consumed", "cancelled"}
                          and pending_approvals(c, wid) == 0 and audits == 1)
            c.check("D4-%d-CONSUME" % i, "第%d轮重复审批并发消费：公开只生效一次、仅一条 success 审计" % i,
                    consume_ok, "approveHttp=%s,%s states=%s visibility=%s audits=%s"
                    % (st(a1), st(a2), sorted(states), facts["visibility"], audits))
        else:
            ra = approve(c, u["admin"], ids[0]) if ids else (0, {}, {})
            facts = wf(c, wid)
            c.check("D4-%d-CONSUME" % i, "第%d轮只有一个 approvalId：批准一次即 consumed、作品公开" % i,
                    st(ra) == 200 and approval_facts(c, ids[0])["status"] == "consumed"
                    and facts["visibility"] == "public",
                    "http=%s approval=%s" % (st(ra), approval_facts(c, ids[0])["status"] if ids else "-"))


def scenario_d5(c, u):
    if not c.begin("D5"):
        return
    for i in range(1, 5):
        tag = uid("d5")
        wid, vs = make_published(c, u["owner"], "AR5 D5 %s" % tag, ["v1.0.0"])
        rq = visibility(c, u["owner"], wid, "public")
        aid = approval_id(rdata(rq))
        need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
        ra, rp = race(lambda: approve(c, u["admin"], aid),
                      lambda: visibility(c, u["owner"], wid, "private"), jitter=0.02)
        log_pair(c, "D5-%d race approve/privatize" % i, ra, rp)
        af = approval_facts(c, aid)
        facts = wf(c, wid)
        term = (st(rp) == 200 and st(ra) in (200, 409) and af["status"] in ("consumed", "cancelled")
                and (af["status"] == "consumed" or facts["visibility"] != "public"))
        c.check("D5-%d-TERM" % i, "第%d轮批准 vs 转私撤销：单一终态且撤销后不复活公开" % i, term,
                "approve=%s privatize=%s approval=%s visibility=%s"
                % (st(ra), st(rp), af["status"], facts["visibility"]))
        audit_ok = audit_success(c, "approval.approve", aid) == (1 if st(ra) == 200 else 0)
        c.check("D5-%d-AUDIT" % i, "第%d轮：批准成功才有一条 success 审计" % i, audit_ok,
                "approveAudit=%s" % audit_success(c, "approval.approve", aid))
        retry = approve(c, u["admin"], aid)
        af2 = approval_facts(c, aid)
        facts2 = wf(c, wid)
        retry_ok = (st(retry) == 409 and af2["status"] == af["status"]
                    and (af2["status"] != "cancelled" or facts2["visibility"] != "public"))
        c.check("D5-%d-NOREVIVE" % i, "第%d轮：撤销后重试批准不复活公开状态" % i, retry_ok,
                "retry=%s code=%s approval=%s visibility=%s"
                % (st(retry), rcode(retry), af2["status"], facts2["visibility"]))


def scenario_d6(c, u):
    if not c.begin("D6"):
        return
    tag = uid("d6")
    wid, vs = make_published(c, u["owner"], "AR5 D6 %s" % tag, ["v1.0.0"])
    rq = visibility(c, u["owner"], wid, "public")
    aid = approval_id(rdata(rq))
    need(st(rq) == 202 and bool(aid), "fixture 首次公开审批失败 http=%s" % st(rq))
    # 故障注入：把隔离栈中该 pending 审批的 expires_at 置为过去（不是产品状态断言）。
    c.db("inject-expired-approval",
         "update approvals set expires_at=now()-interval '1 second' where id='%s' and status='pending'"
         % aid, write=True)
    ra = approve(c, u["admin"], aid)
    af = approval_facts(c, aid)
    facts = wf(c, wid)
    c.check("D6-EXPIRED", "过期审批批准被拒：409 approval_expired、状态 expired、作品不公开",
            st(ra) == 409 and rcode(ra) == "approval_expired" and af["status"] == "expired"
            and facts["visibility"] != "public",
            "http=%s code=%s approval=%s visibility=%s"
            % (st(ra), rcode(ra), af["status"], facts["visibility"]))
    ra2 = approve(c, u["admin"], aid)
    facts2 = wf(c, wid)
    c.check("D6-NOREVIVE", "过期审批重试仍被拒且不复活公开",
            st(ra2) == 409 and rcode(ra2) in ("approval_expired", "invalid_state")
            and facts2["visibility"] != "public"
            and audit_success(c, "approval.approve", aid) == 0,
            "http=%s code=%s visibility=%s audit=%s"
            % (st(ra2), rcode(ra2), facts2["visibility"],
               audit_success(c, "approval.approve", aid)))


# ---------------------------------------------------------------------------
# MCP：OAuth 同意 + /mcp 类型化 outcome
# ---------------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class WebClient:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())

    def request(self, method, url, body=None, headers=None, timeout=120):
        req = urllib.request.Request(url, data=body, method=method)
        for key, value in (headers or {}).items():
            req.add_header(key, value)
        try:
            resp = self.opener.open(req, timeout=timeout)
            return resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as exc:
            return exc.code, dict(exc.headers or {}), exc.read()


def b64url(raw):
    import base64
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def mcp_consent():
    redirect = "http://127.0.0.1:53682/callback"
    scopes = "yaji:read yaji:publish"
    client = WebClient()
    status, _h, body = client.request(
        "POST", BASE + "/api/auth/login",
        json.dumps({"username": "linjian", "password": DEV_PASSWORD}).encode(),
        {"Content-Type": "application/json"})
    need(status == 200, "MCP OAuth：登录失败 HTTP %s" % status)
    status, _h, body = client.request(
        "POST", BASE + "/oauth/register",
        json.dumps({
            "client_name": "ar5-concurrency-probe",
            "redirect_uris": [redirect],
            "grant_types": ["authorization_code", "refresh_token"],
            "response_types": ["code"],
            "token_endpoint_auth_method": "none",
            "scope": scopes}).encode(),
        {"Content-Type": "application/json"})
    need(status in (200, 201), "MCP OAuth：客户端注册失败 HTTP %s" % status)
    client_id = json.loads(body)["client_id"]
    verifier = b64url(secrets.token_bytes(32))
    challenge = b64url(hashlib.sha256(verifier.encode()).digest())
    query = {
        "response_type": "code", "client_id": client_id, "redirect_uri": redirect,
        "state": secrets.token_urlsafe(16), "code_challenge": challenge,
        "code_challenge_method": "S256", "scope": scopes, "resource": BASE + "/mcp"}
    status, _h, page = client.request("GET", BASE + "/oauth/authorize?" + urllib.parse.urlencode(query))
    need(status == 200, "MCP OAuth：授权页失败 HTTP %s" % status)
    match = re.search(rb'name="state_token" value="([^"]*)"', page)
    need(bool(match), "MCP OAuth：授权页缺少 state_token")
    status, headers, _b = client.request(
        "POST", BASE + "/oauth/authorize",
        urllib.parse.urlencode({"state_token": match.group(1).decode(), "decision": "approve"}).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"})
    location = headers.get("Location", "") if isinstance(headers, dict) else ""
    code = urllib.parse.parse_qs(urllib.parse.urlparse(location).query).get("code", [""])[0]
    need(bool(code), "MCP OAuth：批准未返回授权码 HTTP %s" % status)
    status, _h, body = client.request(
        "POST", BASE + "/oauth/token",
        urllib.parse.urlencode({
            "grant_type": "authorization_code", "code": code, "redirect_uri": redirect,
            "client_id": client_id, "code_verifier": verifier, "resource": BASE + "/mcp"}).encode(),
        {"Content-Type": "application/x-www-form-urlencoded"})
    need(status == 200, "MCP OAuth：token 交换失败 HTTP %s" % status)
    return json.loads(body)["access_token"]


def mcp_call(token, tool, args):
    payload = {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
               "params": {"name": tool, "arguments": args}}
    client = WebClient()
    status, _h, body = client.request(
        "POST", BASE + "/mcp", json.dumps(payload).encode(),
        {"Authorization": "Bearer " + token, "Content-Type": "application/json",
         "Accept": "application/json, text/event-stream"})
    try:
        data = json.loads(body)
    except Exception:  # noqa: BLE001
        data = {}
    result = data.get("result") if isinstance(data, dict) else None
    sc = (result or {}).get("structuredContent") if isinstance(result, dict) else None
    return status, bool((result or {}).get("isError")), sc if isinstance(sc, dict) else {}


def scenario_d7(c, u):
    if not c.begin("D7"):
        return
    token = mcp_consent()
    tag = uid("d7")
    wid, vs = make_published(c, u["owner"], "AR5 D7 %s" % tag, ["v1.0.0"])
    status, is_error, sc = mcp_call(token, "yaji_set_work_visibility",
                                    {"workId": wid, "visibility": "public"})
    obj = sc.get("object") if isinstance(sc.get("object"), dict) else {}
    out = sc.get("outcome") if isinstance(sc.get("outcome"), dict) else (
        obj.get("outcome") if isinstance(obj.get("outcome"), dict) else {})
    aid = out.get("approvalId") or obj.get("approvalId") or sc.get("approvalId") or ""
    pending_ok = (status == 200 and not is_error and out.get("kind") == "pending_approval" and bool(aid))
    c.check("D7-MCP-PENDING", "MCP yaji_set_work_visibility：structuredContent.outcome.kind=pending_approval",
            pending_ok, "http=%s isError=%s outcome=%s aid=%s" % (status, is_error, jd(out), bool(aid)))
    if not aid:
        c.check("D7-MCP-CONSUMED", "MCP 审批消费后 yaji_get_approval 显示 consumed", False,
                "缺少 approvalId，后续检查无法执行")
        return
    approve(c, u["admin"], aid)
    status2, is_error2, sc2 = mcp_call(token, "yaji_get_approval", {"approvalId": aid})
    obj2 = sc2.get("object") if isinstance(sc2.get("object"), dict) else sc2
    approval_status = obj2.get("status", "") if isinstance(obj2, dict) else ""
    c.check("D7-MCP-CONSUMED", "MCP 审批消费后 yaji_get_approval 显示 consumed",
            status2 == 200 and not is_error2 and approval_status == "consumed",
            "http=%s isError=%s approvalStatus=%s" % (status2, is_error2, approval_status))


# ---------------------------------------------------------------------------
# 入口
# ---------------------------------------------------------------------------
AUTO_SCENARIOS = [
    ("A1", scenario_a1), ("A2", scenario_a2), ("A3", scenario_a3), ("A4", scenario_a4),
    ("A5", scenario_a5), ("A6", scenario_a6), ("B1", scenario_b1), ("B2", scenario_b2),
    ("B3", scenario_b3), ("C1", scenario_c1), ("C2", scenario_c2),
]
MANUAL_SCENARIOS = [
    ("D1", scenario_d1), ("D2", scenario_d2), ("D3", scenario_d3), ("D4", scenario_d4),
    ("D5", scenario_d5), ("D6", scenario_d6), ("D7", scenario_d7),
]


def main():
    global PHASE
    phase = "auto"
    args = sys.argv[1:]
    if "--phase" in args:
        phase = args[args.index("--phase") + 1]
    PHASE = phase
    need(bool(BASE) and bool(DEV_PASSWORD) and bool(PSQL) and bool(EVID), "缺少运行环境变量")
    c = Ctx()
    users = {}
    users["owner"], u_owner = login("linjian")
    users["admin"], u_admin = login("admin")
    users["author"], u_author = login("mingjing")
    # name 字段在本夹具中复用为“用户 ID”（指派/接收人断言需要真实 ID）。
    users["owner"].name = u_owner["id"]
    users["admin"].name = u_admin["id"]
    users["author"].name = u_author["id"]
    u = users
    before_fail = sum(1 for line in open(CHECKS) if line.startswith("FAIL  "))
    scenarios = AUTO_SCENARIOS if phase == "auto" else MANUAL_SCENARIOS
    for key, fn in scenarios:
        if ONLY and key not in ONLY:
            continue
        c.key = key
        print("== [%s] %s ==" % (phase, key), flush=True)
        try:
            fn(c, u)
        except ScenarioError as exc:
            c.check("%s-FIXTURE" % key, "%s 场景前置/执行失败" % key, False, str(exc))
        except Exception as exc:  # noqa: BLE001
            c.check("%s-ERROR" % key, "%s 场景未预期异常" % key, False,
                    "%s: %s" % (type(exc).__name__, str(exc)))
    after_fail = sum(1 for line in open(CHECKS) if line.startswith("FAIL  "))
    added = after_fail - before_fail
    print("PHASE=%s checks_total=%d fails_added=%d"
          % (phase, sum(1 for line in open(CHECKS)), added), flush=True)
    return 1 if added > 0 else 0


if __name__ == "__main__":
    sys.exit(main())
