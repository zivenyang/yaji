#!/usr/bin/env python3
"""独立校验真实客户端 E2E 结果并生成 result.json（证据）。

校验不信任客户端自述：只读查询隔离栈 PostgreSQL，并对公开 dist 做一次
**匿名** HTTP 下载 + SHA/大小比对。所有 ID/SHA 同时对照客户端最终 JSON。

用法：
  validate.py --client cc --state-file state.env --workdir /tmp/.../work \
      --evidence-dir docs/.../clients/cc --oauth-log /tmp/.../oauth.json \
      --yajid-log /tmp/.../yajid.log --scratch-dir /tmp/.../scratch
"""

import argparse
import hashlib
import json
import os
import re
import ssl
import subprocess
import sys
import time
import urllib.parse
import urllib.request

ID_RE = re.compile(r"^[A-Za-z0-9_\-]+$")


def load_state(path):
    out = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                key, value = line.split("=", 1)
                out[key] = value
    return out


def db_name(database_url):
    path = database_url.split("?", 1)[0]
    return path.rsplit("/", 1)[-1]


class DB:
    def __init__(self, state):
        self.container = state["GA_PG_CONTAINER"]
        self.database = db_name(state["GA_DATABASE_URL"])

    def rows(self, sql):
        proc = subprocess.run(
            ["docker", "exec", self.container, "psql", "-U", "yaji", "-d", self.database, "-tA", "-F", "|", "-c", sql],
            capture_output=True, text=True, timeout=60,
        )
        if proc.returncode != 0:
            raise RuntimeError(f"psql 失败: {proc.stderr.strip()[:400]}")
        out = []
        for line in proc.stdout.splitlines():
            line = line.rstrip("\r")
            if line == "":
                continue
            out.append(line.split("|"))
        return out

    def scalar(self, sql):
        rows = self.rows(sql)
        return rows[0][0] if rows else ""


def safe_id(value):
    if not value or not ID_RE.match(str(value)):
        raise ValueError(f"非法 ID: {value!r}")
    return str(value)


def norm_sha(value):
    if not value:
        return ""
    text = str(value).strip().lower()
    if text.startswith("sha256:"):
        text = text[len("sha256:"):]
    return text


def cert_sha256(path):
    """自签 CA 证书 SHA-256（公开信息，仅用于证据关联）。"""
    if not path:
        return ""
    try:
        with open(path, encoding="utf-8") as fh:
            der = ssl.PEM_cert_to_DER_cert(fh.read())
        return hashlib.sha256(der).hexdigest()
    except Exception:  # noqa: BLE001
        return ""


def fetch_anonymous(url, dest, ca_cert=""):
    # 仅匿名 GET：不附加任何 Cookie/Authorization；HTTPS 时用 cafile 真实校验证书。
    opener = urllib.request.build_opener()
    if ca_cert and urllib.parse.urlparse(url).scheme == "https":
        ctx = ssl.create_default_context(cafile=ca_cert)
        opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=ctx))
    started = time.time()
    with opener.open(urllib.request.Request(url), timeout=120) as resp:
        status = resp.status
        tls_version = ""
        try:
            tls_version = resp.fp.raw._sock.version() or ""
        except Exception:  # noqa: BLE001
            tls_version = ""
        h = hashlib.sha256()
        size = 0
        with open(dest, "wb") as fh:
            while True:
                chunk = resp.read(1 << 20)
                if not chunk:
                    break
                h.update(chunk)
                size += len(chunk)
                fh.write(chunk)
    return {
        "status": status,
        "sha256": h.hexdigest(),
        "size": size,
        "seconds": round(time.time() - started, 2),
        "urlScheme": urllib.parse.urlparse(url).scheme,
        "tlsVerified": bool(ca_cert and urllib.parse.urlparse(url).scheme == "https"),
        "tlsVersion": tls_version,
    }


def normalize_tool(name):
    if not name:
        return ""
    if name.startswith("mcp__yaji__"):
        return name[len("mcp__yaji__"):]
    if name.startswith("mcp:yaji:"):
        return name[len("mcp:yaji:"):]
    return name


def collect_tool_calls(transcript_path, client):
    calls = []
    if not os.path.exists(transcript_path):
        return calls
    with open(transcript_path, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            try:
                rec = json.loads(line)
            except json.JSONDecodeError:
                continue
            if client == "cc" and rec.get("type") == "assistant":
                for block in rec.get("blocks", []) or []:
                    if block.get("kind") == "tool_use":
                        calls.append({"name": normalize_tool(block.get("name")), "input": block.get("input") or {}})
            if client == "codex" and rec.get("item", {}).get("kind") == "mcp_tool_call":
                calls.append({"name": normalize_tool(rec["item"].get("tool")), "input": rec["item"].get("arguments") or {}})
    return calls


def find_work_id(db, claimed, owner_username):
    claimed_id = (claimed or {}).get("workId") or ""
    if claimed_id and ID_RE.match(str(claimed_id)):
        rows = db.rows(f"select id from works where id='{safe_id(claimed_id)}'")
        if rows:
            return claimed_id
    owner_id = db.scalar(f"select id from users where username='{owner_username}'")
    if not owner_id:
        return ""
    rows = db.rows(
        "select id from works where owner_id='%s' and title like 'Agent E2E%%' order by created_at desc limit 1" % owner_id
    )
    if rows:
        return rows[0][0]
    rows = db.rows("select id from works where owner_id='%s' order by created_at desc limit 1" % owner_id)
    return rows[0][0] if rows else ""


def mcp_protocol_version(log_path, started_epoch):
    if not log_path or not os.path.exists(log_path):
        return ""
    versions = []
    with open(log_path, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            m = re.search(r"MCP initialize.*protocolVersion=([0-9-]+)", line)
            if m:
                ts = re.search(r"time=(\S+)", line)
                versions.append((ts.group(1) if ts else "", m.group(1)))
    return versions[-1][1] if versions else ""


def check(checks, cid, ok, detail):
    checks.append({"id": cid, "status": "PASS" if ok else "FAIL", "detail": detail})
    return ok


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--client", required=True, choices=["cc", "codex"])
    ap.add_argument("--state-file", required=True)
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--evidence-dir", required=True)
    ap.add_argument("--oauth-log", required=True)
    ap.add_argument("--yajid-log", default="")
    ap.add_argument("--scratch-dir", required=True)
    ap.add_argument("--owner", default="linjian")
    # TLS 模式（A6-TLS）：--base-url 指向 https canonical origin；--ca-cert 为隔离栈
    # 自签 CA，匿名下载用 cafile 真实校验证书（不关闭校验、不改系统信任）。
    ap.add_argument("--base-url", default="")
    ap.add_argument("--ca-cert", default="")
    # TLS 模式下由 nginx edge 访问日志独立证明客户端确实发起了 ingress PUT。
    ap.add_argument("--edge-log", default="")
    args = ap.parse_args()

    state = load_state(args.state_file)
    db = DB(state)
    base = (args.base_url or state["GA_BASE_URL"]).rstrip("/")
    base_scheme = urllib.parse.urlparse(base).scheme
    https_required = base_scheme == "https"
    instance = state.get("GA_INSTANCE_ID", "")
    os.makedirs(args.evidence_dir, exist_ok=True)
    os.makedirs(args.scratch_dir, exist_ok=True)

    claimed = {}
    claimed_path = os.path.join(args.workdir, "agent-result.json")
    agent_result_present = os.path.exists(claimed_path)
    if agent_result_present:
        try:
            claimed = json.load(open(claimed_path, encoding="utf-8"))
        except json.JSONDecodeError:
            claimed = {"_parseError": True}

    oauth = {}
    if os.path.exists(args.oauth_log):
        try:
            oauth = json.load(open(args.oauth_log, encoding="utf-8"))
        except json.JSONDecodeError:
            oauth = {"status": "FAIL", "_parseError": True}

    calls = collect_tool_calls(os.path.join(args.evidence_dir, "transcript.sanitized.jsonl"), args.client)
    by_tool = {}
    for call in calls:
        by_tool.setdefault(call["name"], []).append(call)

    commands_log = os.path.join(args.evidence_dir, "commands.log")
    commands_text = open(commands_log, encoding="utf-8", errors="replace").read() if os.path.exists(commands_log) else ""
    ingress_puts = commands_text.count("/api/transfers/ingress/")

    # TLS 模式：edge nginx 访问日志独立记录客户端发起的 ingress PUT（方法/路径/状态），
    # 不依赖客户端转录对命令的截断情况。只计 200，证明字节确实经 TLS 入口写入。
    edge_ingress_puts = 0
    if args.edge_log and os.path.exists(args.edge_log):
        with open(args.edge_log, encoding="utf-8", errors="replace") as fh:
            for line in fh:
                if re.match(r"^PUT /api/transfers/ingress/", line) and re.search(r"\s200\s", line):
                    edge_ingress_puts += 1

    checks = []
    mismatches = []
    work_id = find_work_id(db, claimed, args.owner)
    work = {}
    versions = []
    uploads = []
    issues = []
    owner_username = ""
    if work_id:
        row = db.rows(
            "select id,owner_id,coalesce(slug,''),visibility,coalesce(kind,''),title from works where id='%s'" % safe_id(work_id)
        )
        if row:
            work = {"id": row[0][0], "ownerId": row[0][1], "slug": row[0][2], "visibility": row[0][3], "kind": row[0][4], "title": row[0][5]}
        owner_username = db.scalar(f"select username from users where id='{safe_id(work.get('ownerId', ''))}'") if work else ""
        for r in db.rows(
            "select id,semver,status,coalesce(dist_sha256,''),coalesce(dist_size::text,'0') from work_versions "
            "where work_id='%s' order by created_at" % safe_id(work_id)
        ):
            versions.append({"id": r[0], "semver": r[1], "status": r[2], "distSha256": norm_sha(r[3]), "distSize": int(r[4] or 0)})
        for r in db.rows(
            "select id,mode,coalesce(transfer_mode,''),coalesce(part_count::text,'0'),status,coalesce(consumed_version_id,'') "
            "from uploads where consumed_version_id in (select id from work_versions where work_id='%s')" % safe_id(work_id)
        ):
            entry = {"id": r[0], "mode": r[1], "transferMode": r[2], "partCount": int(r[3] or 0),
                     "status": r[4], "consumedVersionId": r[5], "slots": 0, "grants": 0}
            for sr in db.rows(
                "select count(*), coalesce(min(part_no),-1), coalesce(max(part_no),-1) from upload_slots where upload_id='%s'"
                % safe_id(entry["id"])
            ):
                entry["slots"] = int(sr[0] or 0)
                entry["slotMin"] = int(sr[1] if len(sr) > 1 else -1)
                entry["slotMax"] = int(sr[2] if len(sr) > 2 else -1)
            for gr in db.rows("select count(*) from upload_grants where upload_id='%s'" % safe_id(entry["id"])):
                entry["grants"] = int(gr[0] or 0)
            uploads.append(entry)
        for r in db.rows(
            "select coalesce(number::text,''),state,coalesce(state_reason,''),coalesce(fixed_version_id,'') "
            "from issues where work_id='%s' order by number" % safe_id(work_id)
        ):
            issues.append({"number": int(r[0] or 0), "state": r[1], "stateReason": r[2], "fixedVersionId": r[3]})

    by_semver = {v["semver"].lstrip("v"): v for v in versions}
    v100 = by_semver.get("1.0.0", {})
    v101 = by_semver.get("1.0.1", {})
    single_upload = next((u for u in uploads if u["mode"] == "single"), {})
    multipart_upload = next((u for u in uploads if u["mode"] == "multipart"), {})

    # 1) OAuth 登录
    oauth_ok = oauth.get("status") == "PASS" and oauth.get("callbackHasCode") is True
    if https_required:
        # TLS 模式：OAuth resource/authorize 必须走 https，不得退回明文。
        oauth_ok = (
            oauth_ok
            and str(oauth.get("resource") or "").startswith("https://")
            and oauth.get("authorizationEndpointScheme") == "https"
        )
    check(checks, "oauth-normal-consent", oauth_ok,
          f"client={oauth.get('clientVersion')} exit={oauth.get('exitCode')} "
          f"requested={oauth.get('requestedScopes')} resource={oauth.get('resource')} "
          f"callback={oauth.get('callbackDelivery')}")

    # 2) whoami
    whoami_ok = "yaji_whoami" in by_tool
    check(checks, "mcp-whoami", whoami_ok, f"calls={len(by_tool.get('yaji_whoami', []))}")

    # 3) 创建作品
    work_ok = bool(work) and work.get("visibility") == "public"
    check(checks, "create-work-and-public", work_ok,
          f"workId={work.get('id')} slug={work.get('slug')} visibility={work.get('visibility')} kind={work.get('kind')}")

    # 4) 整包 put_grant 上传
    single_call = next((c for c in by_tool.get("yaji_create_upload", [])
                        if str((c.get("input") or {}).get("transferMode")) == "put_grant"
                        and str((c.get("input") or {}).get("mode") or "single") == "single"), None)
    single_ok = bool(single_call) and single_upload.get("transferMode") == "put_grant" \
        and single_upload.get("status") == "used" and single_upload.get("consumedVersionId") == v100.get("id") \
        and single_upload.get("slots", 0) >= 1 and single_upload.get("grants", 0) >= 1 \
        and "yaji_issue_upload_grant" in by_tool and "yaji_complete_upload" in by_tool
    check(checks, "upload-single-put-grant", single_ok,
          f"uploadId={single_upload.get('id')} mode={single_upload.get('mode')} "
          f"transferMode={single_upload.get('transferMode')} status={single_upload.get('status')} "
          f"slots={single_upload.get('slots')} grants={single_upload.get('grants')} consumed={single_upload.get('consumedVersionId')}")

    # 5) v1.0.0 创建/发布/公开
    v100_ok = v100.get("status") == "published" and bool(v100.get("distSha256"))
    check(checks, "version-v100-published", v100_ok,
          f"versionId={v100.get('id')} status={v100.get('status')} distSha={v100.get('distSha256')}")

    # 6) 固定版解析 + 匿名下载校验
    resolve_calls = by_tool.get("yaji_resolve_package", [])
    v100_scratch = os.path.join(args.scratch_dir, "anonymous-v1.0.0.dist.tgz")
    anon100 = {}
    url100 = ""
    if work.get("slug") and v100.get("id"):
        url100 = f"{base}/api/packages/{owner_username}/{work['slug']}/1.0.0/dist"
        try:
            anon100 = fetch_anonymous(url100, v100_scratch, args.ca_cert)
        except Exception as exc:  # noqa: BLE001
            anon100 = {"error": type(exc).__name__ + ": " + str(exc)[:200]}
    download_ok = (
        bool(anon100.get("sha256"))
        and anon100["sha256"] == v100["distSha256"]
        and anon100["size"] == v100["distSize"]
        and norm_sha(claimed.get("downloadSha256Expected")) == v100["distSha256"]
        and norm_sha(claimed.get("downloadSha256Actual")) == v100["distSha256"]
        and any(str((c.get("input") or {}).get("versionOrTag", "")).lstrip("v") == "1.0.0" for c in resolve_calls)
    )
    if https_required:
        # 固定版匿名下载必须经 https 且真实校验证书。
        download_ok = (
            download_ok
            and url100.startswith("https://")
            and anon100.get("status") == 200
            and anon100.get("urlScheme") == "https"
            and anon100.get("tlsVerified") is True
        )
    check(checks, "resolve-and-anonymous-download-sha", download_ok,
          f"resolveCalls={len(resolve_calls)} anonymousStatus={anon100.get('status')} "
          f"downloadScheme={urllib.parse.urlparse(url100).scheme if url100 else ''} "
          f"tlsVerified={anon100.get('tlsVerified')} tlsVersion={anon100.get('tlsVersion')} "
          f"dbDistSha={v100.get('distSha256')} anonSha={anon100.get('sha256')} anonSize={anon100.get('size')} "
          f"claimedActual={norm_sha(claimed.get('downloadSha256Actual'))}")

    # 7) Issue 创建
    issue_number = int(claimed.get("issueNumber") or 0)
    db_issue = next((i for i in issues if i["number"] == issue_number), None) if issue_number else None
    issue_ok = "yaji_create_issue" in by_tool and db_issue is not None
    check(checks, "issue-created", issue_ok,
          f"issueNumber={issue_number} dbState={db_issue.get('state') if db_issue else None}")

    # 8) 分片 put_grant 上传
    multipart_call = next((c for c in by_tool.get("yaji_create_upload", [])
                           if str((c.get("input") or {}).get("transferMode")) == "put_grant"
                           and str((c.get("input") or {}).get("mode")) == "multipart"), None)
    part_grants = [c for c in by_tool.get("yaji_issue_upload_grant", [])
                   if str((c.get("input") or {}).get("partNo", "")) not in ("", "None")]
    expected_parts = multipart_upload.get("partCount", 0)
    # 客户端侧字节写入痕迹：curl/urllib/上传脚本；TLS 模式再加 edge 访问日志中的
    # ingress PUT 200 计数（独立于客户端转录截断）。字节是否真的到达仍以 upload_slots 为准。
    put_command_evidence = ingress_puts + edge_ingress_puts
    for token in ("-X PUT", "method='PUT'", 'method="PUT"', "put-from-yaji", "do_put",
                  "urllib.request", "requests.put", "put-grant.sh", "grant-part-",
                  "--upload-file", "-T "):
        put_command_evidence += commands_text.count(token)
    multipart_ok = (
        bool(multipart_call)
        and multipart_upload.get("transferMode") == "put_grant"
        and multipart_upload.get("status") == "used"
        and multipart_upload.get("consumedVersionId") == v101.get("id")
        and expected_parts >= 2
        and len(part_grants) >= expected_parts
        and multipart_upload.get("slots", 0) >= expected_parts
        and multipart_upload.get("grants", 0) >= expected_parts
        and put_command_evidence >= 1
        # TLS 模式：edge 日志须证明每个分片至少有一次 200 的 ingress PUT。
        and (not args.edge_log or edge_ingress_puts >= expected_parts)
    )
    check(checks, "upload-multipart-put-grant", multipart_ok,
          f"uploadId={multipart_upload.get('id')} partCount={expected_parts} partGrants={len(part_grants)} "
          f"slots={multipart_upload.get('slots')} grants={multipart_upload.get('grants')} "
          f"ingressPutCommands={ingress_puts} edgeIngressPuts200={edge_ingress_puts} "
          f"putCommandEvidence={put_command_evidence} "
          f"consumed={multipart_upload.get('consumedVersionId')}")

    # 9) 修复版创建/发布
    v101_ok = v101.get("status") == "published" and bool(v101.get("distSha256"))
    check(checks, "version-v101-published", v101_ok,
          f"versionId={v101.get('id')} status={v101.get('status')} distSha={v101.get('distSha256')} "
          f"distSize={v101.get('distSize')}")

    # 10) atomic resolve 关闭 Issue
    resolve_issue_calls = [
        c for c in by_tool.get("yaji_manage_issue", [])
        if str((c.get("input") or {}).get("action")) == "resolve"
        and str((c.get("input") or {}).get("number", "")) == str(issue_number)
        and (c.get("input") or {}).get("fixedVersionId") == v101.get("id")
    ]
    issue_closed_ok = (
        bool(resolve_issue_calls)
        and db_issue is not None
        and db_issue.get("state") == "closed"
        and db_issue.get("stateReason") == "completed"
        and db_issue.get("fixedVersionId") == v101.get("id")
    )
    check(checks, "issue-resolve-atomic", issue_closed_ok,
          f"resolveCalls={len(resolve_issue_calls)} dbState={db_issue.get('state') if db_issue else None} "
          f"dbFixedVersion={db_issue.get('fixedVersionId') if db_issue else None}")

    # 11) 客户端自述一致性
    pairs = [
        ("workId", claimed.get("workId"), work.get("id")),
        ("versionV100", claimed.get("versionV100"), v100.get("id")),
        ("versionV101", claimed.get("versionV101"), v101.get("id")),
        ("uploadIdSingle", claimed.get("uploadIdSingle"), single_upload.get("id")),
        ("uploadIdMultipart", claimed.get("uploadIdMultipart"), multipart_upload.get("id")),
        ("fixedVersionId", claimed.get("fixedVersionId"), v101.get("id")),
        ("issueNumber", str(claimed.get("issueNumber") or ""), str(issue_number)),
    ]
    for name, claim, real in pairs:
        if claim in (None, "") or str(claim) != str(real or ""):
            mismatches.append({"field": name, "claimed": claim, "actual": real})
    check(checks, "agent-claim-vs-db", not mismatches, f"mismatches={mismatches}")

    # 12) 弃用旧上传模式检查（真实客户端不得用 legacy 上传承载字节）
    legacy_used = [u for u in uploads if u.get("transferMode") != "put_grant"]
    check(checks, "no-legacy-upload", not legacy_used, f"legacyUploads={legacy_used}")

    # 13) 客户端工具发现：不应暴露管理员工具（普通成员）
    tools = set(by_tool)
    admin_tools = [t for t in tools if "admin" in t or t in ("yaji_list_reports", "yaji_search_audit", "yaji_list_pending_approvals")]
    check(checks, "admin-tools-not-called", not admin_tools, f"adminToolsCalled={admin_tools}")

    passed = sum(1 for c in checks if c["status"] == "PASS")
    failed = [c for c in checks if c["status"] == "FAIL"]
    result = "PASS" if not failed and work_id and not claimed.get("blockedStep") else "FAIL"
    if claimed.get("blockedStep"):
        result = "BLOCKED"

    protocol = mcp_protocol_version(args.yajid_log, 0)
    out = {
        "client": args.client,
        "clientVersion": oauth.get("clientVersion", ""),
        "mcpProtocolVersion": protocol,
        "instance": instance,
        "baseUrl": base,
        "tls": {
            "baseUrl": base,
            "scheme": base_scheme,
            "caTrustMode": "cafile" if args.ca_cert else "system",
            "caSha256": cert_sha256(args.ca_cert),
            "systemTrustStoreModified": False,
            "tlsVerificationDisabled": False,
            "oauthResource": oauth.get("resource", ""),
            "oauthAuthorizationEndpointScheme": oauth.get("authorizationEndpointScheme", ""),
            "anonymousDownload": {
                "urlScheme": anon100.get("urlScheme", ""),
                "tlsVerified": anon100.get("tlsVerified", False),
                "tlsVersion": anon100.get("tlsVersion", ""),
                "status": anon100.get("status"),
            },
        },
        "generatedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "result": result,
        "checksPassed": passed,
        "checksFailed": len(failed),
        "checks": checks,
        "agentResultPresent": agent_result_present,
        "agentClaimed": claimed,
        "db": {
            "ownerUsername": owner_username,
            "work": work,
            "versions": versions,
            "uploads": uploads,
            "issues": issues,
            "anonymousDownloadV100": anon100,
        },
        "mcpToolsCalled": sorted(t for t in tools if t.startswith("yaji_")),
        "mcpCallCount": len(calls),
        "ingressPutCommands": ingress_puts,
        "edgeIngressPuts200": edge_ingress_puts,
        "evidence": {
            "oauth": os.path.relpath(args.oauth_log, args.evidence_dir),
            "commands": "commands.log",
            "transcript": "transcript.sanitized.jsonl",
            "agentFinal": "agent-final.md",
            "toolCalls": "tool-calls.json",
        },
    }
    result_path = os.path.join(args.evidence_dir, "result.json")
    with open(result_path, "w", encoding="utf-8") as fh:
        json.dump(out, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    print(json.dumps({
        "result": result, "checksPassed": passed, "checksFailed": len(failed),
        "mismatches": mismatches, "workId": work_id,
        "clientVersion": out["clientVersion"], "mcpProtocolVersion": protocol,
    }, ensure_ascii=False))
    return 0 if result == "PASS" else 1


if __name__ == "__main__":
    sys.exit(main())
