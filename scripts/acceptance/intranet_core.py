#!/usr/bin/env python3
"""内网冷启动核心验收（在隔离网络的 acceptance-client 容器内运行）。

阶段（由 scripts/intranet-acceptance.sh 编排）：
  core    本地注册、LDAP 登录、Gitea HTTPS 导入/固定版下载/预览、撤回旧票据、
          MCP OAuth/续期/撤销、私有上传下载、同键重放、首次公开审批（保持 pending）
  offline Gitea 停止后：本地上传、旧版下载、旧版预览仍可用；Gitea 导入失败
  mcp     以上部分在 core；本阶段做错误 CA/HTTP 降级负例（app-badca）

只用确定性 HTTP/MCP 客户端，不代表真实模型/客户端现场。
"""
from __future__ import annotations

import argparse
import hashlib
import io
import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

sys.path.insert(0, "/repo/scripts/acceptance")
sys.path.insert(0, os.path.join(os.path.dirname(__file__)))
from yaji_http import ApiError, Client, Reporter  # noqa: E402


def sha256_bytes(data: bytes) -> str:
    return "sha256:" + hashlib.sha256(data).hexdigest()


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return "sha256:" + h.hexdigest()


def build_fixture_zip(root: str = "/fixture") -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        for base, _, names in os.walk(root):
            for name in sorted(names):
                full = os.path.join(base, name)
                rel = os.path.relpath(full, root).replace(os.sep, "/")
                zf.write(full, rel)
    return buf.getvalue()


def recompute_digest(files: list[dict]) -> str:
    entries = sorted(
        ({"path": str(f.get("path", "")), "sha256": str(f.get("sha256", "")), "size": int(f.get("size", 0))} for f in files),
        key=lambda x: x["path"],
    )
    raw = json.dumps({"files": entries}, separators=(",", ":"), ensure_ascii=False).encode()
    return "sha256:" + hashlib.sha256(raw).hexdigest()


def mcp_object(client: Client, token: str, name: str, arguments: dict | None = None) -> dict:
    payload = client.mcp_tool_raw(token, name, arguments or {}, request_id=int(time.time() * 1000) % 100000)
    result = payload.get("result", {})
    if payload.get("error") or result.get("isError"):
        raise AssertionError(f"MCP 工具 {name} 失败：{json.dumps(payload, ensure_ascii=False)[:400]}")
    structured = result.get("structuredContent")
    if structured is None:
        raise AssertionError(f"MCP 工具 {name} 缺少 structuredContent")
    obj = structured.get("object") if isinstance(structured, dict) else None
    if isinstance(obj, dict):
        return obj
    return structured


def unwrap_version(payload: dict) -> dict:
    if isinstance(payload, dict) and isinstance(payload.get("version"), dict):
        return payload["version"]
    return payload


def mcp_expect_error(client: Client, token: str, name: str, arguments: dict, code: str):
    payload = client.mcp_tool_raw(token, name, arguments, request_id=int(time.time() * 1000) % 100000)
    result = payload.get("result", {})
    structured = result.get("structuredContent") or {}
    actual = structured.get("code") if isinstance(structured, dict) else None
    if isinstance(actual, str) and (actual == code or code in actual):
        return
    raise AssertionError(f"期望 MCP 错误 {code}，实际：{json.dumps(payload, ensure_ascii=False)[:400]}")


def oauth_code_token(base: str, client_id: str, redirect_uri: str, *, username: str, password: str,
                     use_ldap: bool = False) -> dict:
    page = Client(base)
    verifier = secrets.token_urlsafe(48)
    state_token, _ = page.oauth_authorize_get(client_id, redirect_uri, verifier, secrets.token_hex(8))
    status, query, body = page.oauth_authorize_post(state_token, username=username, password=password, use_ldap=use_ldap)
    if status not in (302, 303) or not query or "code" not in query:
        raise AssertionError(f"OAuth 授权失败：{status} {str(body)[:200]}")
    return page.oauth_token(client_id, query["code"], redirect_uri, verifier)


def fetch_url(client: Client, url: str, headers: dict | None = None, expect: int = 200):
    status, hdrs, data = client.get_bytes(url, headers=headers)
    if status != expect:
        raise AssertionError(f"GET {url} 期望 {expect}，实际 {status}")
    return hdrs, data


def read_admin_password(path: str) -> str:
    with open(path, encoding="utf-8") as fh:
        return fh.read().rstrip("\r\n")


def save_state(path: str, state: dict) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(state, fh, ensure_ascii=False, indent=2)
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)


def load_state(path: str) -> dict:
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def login_local(base: str, username: str, password: str) -> Client:
    client = Client(base)
    client.login_local(username, password)
    return client


def phase_core(args, report: Reporter) -> int:
    base = args.base
    admin = Client(base)
    admin.login_local(args.admin_username, read_admin_password(args.admin_password_file))
    instance = admin.instance()
    report.check("实例已启动且 LDAP/预览已配置", lambda: True if instance.get("ldapEnabled") and instance.get("previewEnabled") else (_ for _ in ()).throw(AssertionError(instance)))

    # 本地注册（保留本地开放注册）。
    owner_user = f"intranet-owner-{secrets.token_hex(3)}"
    owner_pass = "owner-local-pass-" + secrets.token_hex(6)
    owner_client = Client(base)
    owner = owner_client.register_local(owner_user, "内网作品维护者", owner_pass)["user"]
    report.check("本地开放注册可用", lambda: owner.get("id"))

    # LDAP 首次开户 + 重复登录 + OAuth 目录登录。
    alice = Client(base)
    alice_user = alice.login_ldap("alice", args.ldap_password)["user"]
    report.check("LDAP 目录账号首次登录开户", lambda: alice_user.get("id"))
    alice_again = Client(base)
    report.check("LDAP 重复登录沿用同一账号", lambda: True if alice_again.login_ldap("alice", args.ldap_password)["user"]["id"] == alice_user["id"] else (_ for _ in ()).throw(AssertionError("ID 变化")))
    oauth_client = Client(base)
    owner_client_id = oauth_client.oauth_register("intranet-owner", "http://localhost:19999/cb")
    owner_token = oauth_code_token(base, owner_client_id, "http://localhost:19999/cb",
                                   username=owner_user, password=owner_pass)
    whoami = oauth_client.mcp_tool(owner_token["access_token"], "yaji_whoami")
    report.check("本地账号 OAuth 授权后可调用官方 MCP", lambda: True if whoami.get("object", {}).get("user", {}).get("id") == owner["id"] else (_ for _ in ()).throw(AssertionError(whoami)))
    refreshed = oauth_client.oauth_refresh(owner_client_id, owner_token["refresh_token"])
    report.check("MCP OAuth 刷新令牌可续期", lambda: refreshed.get("access_token"))

    # Gitea HTTPS 导入：commit/文件清单/摘要核对。
    work = owner_client.create_work("内网 Gitea 固定版", kind="site", summary="HTTPS Gitea 导入验收")
    work_id = work["id"]
    imported = owner_client.git_import(work_id, args.gitea_url, "main", "dist", "v1.0.0",
                                       notes="来自内网 Gitea 指定提交", preview_entry="index.html")
    version = imported.get("version", {})
    version_id = version.get("id", "")
    report.check("Gitea HTTPS 导入生成 ready 版本", lambda: True if version.get("status") == "ready" and version_id else (_ for _ in ()).throw(AssertionError(imported)))
    report.check("导入 commit 与测试源一致", lambda: True if imported.get("commit") == args.gitea_commit else (_ for _ in ()).throw(AssertionError(f"{imported.get('commit')} != {args.gitea_commit}")))
    files = version.get("files", [])
    paths = sorted(f.get("path", "") for f in files)
    report.check("导入文件清单包含入口与包内脚本", lambda: True if "index.html" in paths and "assets/app.js" in paths else (_ for _ in ()).throw(AssertionError(paths)))
    report.check("制品 digest 可按文件清单独立复算", lambda: True if recompute_digest(files) == version.get("digest") else (_ for _ in ()).throw(AssertionError(f"{recompute_digest(files)} != {version.get('digest')}")))
    package_sha = version.get("packageSha256", "")
    owner_client.publish(work_id, version_id)
    ticket = owner_client.download_ticket(work_id, version_id)
    headers, data = fetch_url(owner_client, ticket["url"])
    report.check("固定版实际下载 SHA-256 与声明一致", lambda: True if sha256_bytes(data) == package_sha else (_ for _ in ()).throw(AssertionError(f"{sha256_bytes(data)} != {package_sha}")))
    preview = owner_client.preview_ticket(work_id, version_id)
    preview_url = preview["url"]
    phdrs, pdata = fetch_url(Client(base), preview_url)
    csp = phdrs.get("Content-Security-Policy", "") or phdrs.get("content-security-policy", "")
    cache = phdrs.get("Cache-Control", "") or phdrs.get("cache-control", "")
    report.check("独立预览站返回 CSP sandbox + no-store", lambda: True if "sandbox allow-scripts" in csp and "no-store" in cache else (_ for _ in ()).throw(AssertionError(f"csp={csp[:120]} cache={cache}")))
    report.check("预览入口包含包内脚本引用", lambda: True if b"assets/app.js" in pdata else (_ for _ in ()).throw(AssertionError("缺少 app.js")))

    # 撤回旧票据：本地新版本（与 Gitea 旧版无关）撤回后旧票据拒绝。
    local_zip = build_fixture_zip()
    status, text = owner_client.post_multipart(f"/api/works/{urllib.parse.quote(work_id)}/versions",
                                               {"semver": "v1.0.1", "notes": "本地上传用于撤回票据负例", "previewEntry": "index.html"},
                                               "artifact.zip", local_zip)
    if status not in (200, 201):
        raise AssertionError(f"本地版本上传失败 {status}: {text[:300]}")
    local_version = json.loads(text)
    if "version" in local_version:
        local_version = local_version["version"]
    local_vid = local_version["id"]
    owner_client.publish(work_id, local_vid)
    local_dl = owner_client.download_ticket(work_id, local_vid)
    local_pv = owner_client.preview_ticket(work_id, local_vid)
    owner_client.withdraw(work_id, local_vid, "撤回票据失效验收")
    st_dl, _, _ = owner_client.get_bytes(local_dl["url"])
    st_pv, _, _ = Client(base).get_bytes(local_pv["url"])
    report.check("撤回后旧下载票据不能再取资源", lambda: True if st_dl in (404, 410) else (_ for _ in ()).throw(AssertionError(st_dl)))
    report.check("撤回后旧预览票据不能再取资源", lambda: True if st_pv in (404, 410) else (_ for _ in ()).throw(AssertionError(st_pv)))

    # MCP：私有上传/下载、同键重放、跨主体拒绝、首次公开审批待定。
    token = owner_token["access_token"]
    upload = mcp_object(oauth_client, token, "yaji_create_upload", {
        "filename": "mcp-private.zip", "size": len(local_zip), "sha256": sha256_bytes(local_zip),
    })
    put_status, put_body = oauth_client.put_bytes(upload["url"], local_zip, headers={"Authorization": f"Bearer {token}"})
    report.check("MCP 签发私有上传任务并完成字节 PUT", lambda: True if put_status in (200, 204) else (_ for _ in ()).throw(AssertionError(f"{put_status} {put_body[:200]}")))
    mcp_work = mcp_object(oauth_client, token, "yaji_create_work", {"title": "MCP 私有传输样本", "kind": "site"})
    mcp_version = unwrap_version(mcp_object(oauth_client, token, "yaji_create_version", {
        "workId": mcp_work["id"], "semver": "v2.0.0", "uploadId": upload["uploadId"], "previewEntry": "index.html",
    }))
    mcp_object(oauth_client, token, "yaji_publish_version", {"workId": mcp_work["id"], "versionId": mcp_version["id"]})
    dl = mcp_object(oauth_client, token, "yaji_create_download_ticket", {"workId": mcp_work["id"], "versionId": mcp_version["id"]})
    dl_headers = {"Authorization": f"Bearer {token}"}
    _, fetched = fetch_url(oauth_client, dl["url"], headers=dl_headers)
    report.check("私有上传经 MCP 下载摘要一致", lambda: True if sha256_bytes(fetched) == dl.get("sha256") else (_ for _ in ()).throw(AssertionError(f"{sha256_bytes(fetched)} != {dl.get('sha256')}")))
    st_anon, _, _ = Client(base).get_bytes(dl["url"])
    report.check("Agent 下载任务不能匿名取件", lambda: True if st_anon in (401, 403, 404) else (_ for _ in ()).throw(AssertionError(st_anon)))
    alice_token = oauth_code_token(base, oauth_client.oauth_register("intranet-alice", "http://localhost:19999/cb3"),
                                   "http://localhost:19999/cb3", username="alice", password=args.ldap_password, use_ldap=True)
    st_other, _, _ = oauth_client.get_bytes(dl["url"], headers={"Authorization": f"Bearer {alice_token['access_token']}"})
    report.check("不同主体不能使用他人的 Agent 下载任务", lambda: True if st_other in (401, 403, 404) else (_ for _ in ()).throw(AssertionError(st_other)))

    key = "idem-" + secrets.token_hex(6)
    first = mcp_object(oauth_client, token, "yaji_create_work", {"title": "同键续办样本", "kind": "doc", "idempotency_key": key})
    replay_payload = oauth_client.mcp_tool_raw(token, "yaji_create_work", {"title": "同键续办样本", "kind": "doc", "idempotency_key": key})
    replay = replay_payload.get("result", {}).get("structuredContent", {})
    report.check("同键同参重放返回原对象且标记重放", lambda: True if replay.get("object", {}).get("id") == first["id"] and replay.get("idempotentReplayed") is True else (_ for _ in ()).throw(AssertionError(json.dumps(replay, ensure_ascii=False)[:300])))
    mcp_expect_error(oauth_client, token, "yaji_create_work", {"title": "同键不同参", "kind": "doc", "idempotency_key": key}, "idempotency_conflict")
    report.check("同键不同参被拒绝", lambda: True)

    # 首次公开审批：申请保持私有、审批 pending；可信渠道缺失，本轮不冒充批准。
    approval_work = mcp_object(oauth_client, token, "yaji_create_work", {"title": "首次公开审批样本", "kind": "site"})
    ap_upload = mcp_object(oauth_client, token, "yaji_create_upload", {
        "filename": "approval.zip", "size": len(local_zip), "sha256": sha256_bytes(local_zip)})
    oauth_client.put_bytes(ap_upload["url"], local_zip, headers={"Authorization": f"Bearer {token}"})
    ap_version = unwrap_version(mcp_object(oauth_client, token, "yaji_create_version", {
        "workId": approval_work["id"], "semver": "v3.0.0", "uploadId": ap_upload["uploadId"], "previewEntry": "index.html"}))
    mcp_object(oauth_client, token, "yaji_publish_version", {"workId": approval_work["id"], "versionId": ap_version["id"]})
    approval = mcp_object(oauth_client, token, "yaji_set_work_visibility", {"workId": approval_work["id"], "visibility": "public"})
    approval_id = approval.get("approvalId", "")
    def still_private() -> bool:
        detail = mcp_object(oauth_client, token, "yaji_get_work", {"workId": approval_work["id"]})
        work_obj = detail.get("work", detail) if isinstance(detail, dict) else {}
        return approval_id != "" and work_obj.get("visibility") == "private"

    report.check("首次公开返回待审批且保持私有", lambda: True if still_private() else (_ for _ in ()).throw(AssertionError(approval)))
    report.note(f"首次公开审批 {approval_id} 保持 pending；缺少可信、可审计的独立审批渠道，待现场验收，不冒充批准。")

    # 撤销访问令牌后 MCP 拒绝。
    oauth_client.oauth_revoke(owner_client_id, token)
    report.check("撤销 OAuth 访问令牌后 MCP 拒绝", lambda: _expect_mcp_401(oauth_client, token))

    state = {
        "base": base,
        "owner": {"username": owner_user, "password": owner_pass, "id": owner["id"]},
        "alice": {"username": "alice", "password": args.ldap_password, "id": alice_user["id"]},
        "giteaWork": work_id,
        "giteaVersion": version_id,
        "giteaDigest": version.get("digest"),
        "giteaPackageSha": package_sha,
        "giteaCommit": imported.get("commit"),
        "previewUrl": preview_url,
        "downloadUrl": ticket["url"],
        "withdrawnPreviewUrl": local_pv["url"],
        "withdrawnDownloadUrl": local_dl["url"],
        "mcpWork": mcp_work["id"],
        "mcpVersion": mcp_version["id"],
        "approvalId": approval_id,
        "oauthClientId": owner_client_id,
        "adminUsername": args.admin_username,
    }
    save_state(args.state, state)
    return report.finish()


def _expect_mcp_401(client: Client, token: str) -> bool:
    try:
        client.mcp_tool_raw(token, "yaji_whoami")
    except ApiError as err:
        if err.status in (401, 403):
            return True
        raise
    raise AssertionError("撤销后 MCP 仍可用")


def phase_offline(args, report: Reporter) -> int:
    state = load_state(args.state)
    owner = login_local(args.base, state["owner"]["username"], state["owner"]["password"])
    work_id = state["giteaWork"]
    # 旧固定版：重新签发下载票据，验证字节仍一致。
    dl = owner.download_ticket(work_id, state["giteaVersion"])
    _, data = fetch_url(owner, dl["url"])
    report.check("Gitea 不可达时旧固定版仍可下载且 SHA 一致", lambda: True if sha256_bytes(data) == state["giteaPackageSha"] else (_ for _ in ()).throw(AssertionError("SHA 变化")))
    pv = owner.preview_ticket(work_id, state["giteaVersion"])
    _, page = fetch_url(Client(args.base), pv["url"])
    report.check("Gitea 不可达时旧固定版预览仍可用", lambda: True if b"assets/app.js" in page else (_ for _ in ()).throw(AssertionError("预览内容异常")))
    # 本地上传新版本可用。
    local_zip = build_fixture_zip()
    status, text = owner.post_multipart(f"/api/works/{urllib.parse.quote(work_id)}/versions",
                                        {"semver": "v1.0.2", "notes": "Gitea 停止时的本地上传", "previewEntry": "index.html"},
                                        "artifact.zip", local_zip)
    report.check("Gitea 不可达时本地上传仍可用", lambda: True if status in (200, 201) else (_ for _ in ()).throw(AssertionError(f"{status} {text[:200]}")))
    if status in (200, 201):
        version = json.loads(text)
        version = version.get("version", version)
        owner.publish(work_id, version["id"])
    # 新版本导入失败。
    work2 = owner.create_work("Gitea 不可达负例")
    try:
        owner.git_import(work2["id"], args.gitea_url, "main", "dist", "v9.9.9", notes="应失败")
        raise AssertionError("Gitea 不可达时导入未失败")
    except ApiError as err:
        report.check("Gitea 不可达时导入失败而非回落本地/HTTP", lambda: True if err.status == 400 and err.code in ("git_import_failed", "git_unreachable") else (_ for _ in ()).throw(AssertionError(f"{err.status} {err.code}")))
    state["offlinePreviewUrl"] = pv["url"]
    save_state(args.state, state)
    return report.finish()


def phase_badca(args, report: Reporter) -> int:
    base = args.badca_base
    client = Client(base)
    user = f"badca-{secrets.token_hex(3)}"
    client.register_local(user, "错误 CA 测试", "badca-pass-" + secrets.token_hex(6))
    work = client.create_work("错误 CA 负例")
    try:
        client.git_import(work["id"], args.gitea_url, "main", "dist", "v9.9.9", notes="应失败")
        raise AssertionError("错误 CA 下导入未失败")
    except ApiError as err:
        report.check("证书不受信时 Gitea 导入失败", lambda: True if err.status == 400 and err.code in ("git_import_failed", "git_unreachable") else (_ for _ in ()).throw(AssertionError(f"{err.status} {err.code}")))
    try:
        client.git_import(work["id"], args.gitea_url.replace("https://", "http://"), "main", "dist", "v9.9.8", notes="应失败")
        raise AssertionError("HTTP 降级未被拒绝")
    except ApiError as err:
        report.check("不降级到 HTTP（insecure_git_url）", lambda: True if err.status == 400 and err.code in ("insecure_git_url", "git_host_not_allowed") else (_ for _ in ()).throw(AssertionError(f"{err.status} {err.code}")))
    versions = client.get(f"/api/works/{urllib.parse.quote(work['id'])}/versions")
    items = versions.get("items") or versions.get("versions") or []
    report.check("证书失败后没有登记任何版本", lambda: True if len(items) == 0 else (_ for _ in ()).throw(AssertionError(items)))
    return report.finish()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--phase", required=True, choices=["core", "offline", "badca"])
    parser.add_argument("--base", default="http://yaji.intranet.test")
    parser.add_argument("--badca-base", default="http://app-badca.intranet.test:8088")
    parser.add_argument("--gitea-url", default="https://gitea.intranet.test:3000/yaji/ridge-site.git")
    parser.add_argument("--gitea-commit-file", default="/run/evidence/gitea-commit.txt")
    parser.add_argument("--admin-password-file", default="/run/admin-password")
    parser.add_argument("--admin-username", default="admin")
    parser.add_argument("--ldap-password", default=os.environ.get("YAJI_MOCK_LDAP_USER_PASSWORD", "mock-ldap-user-pass-123"))
    parser.add_argument("--state", default="/run/evidence/state.json")
    args = parser.parse_args()
    if args.phase in ("core", "offline") and not os.path.exists(args.gitea_commit_file):
        print(f"缺少 {args.gitea_commit_file}", file=sys.stderr)
        return 2
    if args.phase == "core":
        with open(args.gitea_commit_file, encoding="utf-8") as fh:
            args.gitea_commit = fh.read().strip()
    report = Reporter({"core": "内网冷启动核心链路验收", "offline": "Gitea 不可达核心链路验收", "badca": "错误 CA/HTTP 降级负例验收"}[args.phase])
    if args.phase == "core":
        return phase_core(args, report)
    if args.phase == "offline":
        return phase_offline(args, report)
    return phase_badca(args, report)


if __name__ == "__main__":
    sys.exit(main())
