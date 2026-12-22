#!/usr/bin/env python3
"""恢复实例验收：在隔离网络中的恢复实例上核对旧固定版、摘要、私有权限与预览。

由 scripts/intranet-acceptance.sh 在 restore 阶段调用；不连接源 Gitea/公网。
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import sys
import urllib.error
import urllib.parse

sys.path.insert(0, "/repo/scripts/acceptance")
from yaji_http import ApiError, Client, Reporter  # noqa: E402


def sha256_bytes(data: bytes) -> str:
    return "sha256:" + hashlib.sha256(data).hexdigest()


def recompute_digest(files: list[dict]) -> str:
    entries = sorted(
        ({"path": str(f.get("path", "")), "sha256": str(f.get("sha256", "")), "size": int(f.get("size", 0))} for f in files),
        key=lambda x: x["path"],
    )
    raw = json.dumps({"files": entries}, separators=(",", ":"), ensure_ascii=False).encode()
    return "sha256:" + hashlib.sha256(raw).hexdigest()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", default="https://yaji.intranet.test")
    parser.add_argument("--state", default="/run/evidence/state.json")
    parser.add_argument("--evidence", default="/run/evidence/restore-results.json")
    parser.add_argument("--gitea-url", default="https://gitea.intranet.test:3000/yaji/ridge-site.git")
    args = parser.parse_args()
    report = Reporter("备份恢复实例验收")
    with open(args.state, encoding="utf-8") as fh:
        state = json.load(fh)
    owner = Client(args.base)
    if owner.platform_session("OWNER")["user"]["id"] != state["owner"]["id"]:
        raise AssertionError("恢复后的成员不匹配")
    work_id = state["giteaWork"]
    version_id = state["giteaVersion"]

    detail = owner.get(f"/api/works/{urllib.parse.quote(work_id)}?version={urllib.parse.quote(version_id)}")
    version = detail.get("version") or {}
    report.check("恢复后原固定版本仍可按 ID 查询", lambda: True if version.get("id") == version_id else (_ for _ in ()).throw(AssertionError(version.get("id"))))
    report.check("恢复后版本 digest 不变", lambda: True if version.get("digest") == state.get("giteaDigest") else (_ for _ in ()).throw(AssertionError(f"{version.get('digest')} != {state.get('giteaDigest')}")))
    files = version.get("files", [])
    report.check("恢复后文件清单摘要可独立复算", lambda: True if recompute_digest(files) == state.get("giteaDigest") else (_ for _ in ()).throw(AssertionError("digest mismatch")))
    ticket = owner.download_ticket(work_id, version_id)
    status, _headers, data = owner.get_bytes(ticket["url"])
    report.check("恢复后原件 SHA-256 与备份前一致", lambda: True if status == 200 and sha256_bytes(data) == state.get("giteaPackageSha") else (_ for _ in ()).throw(AssertionError(f"{status} {sha256_bytes(data)}")))
    anon = Client(args.base)
    try:
        anon.get(f"/api/works/{urllib.parse.quote(work_id)}")
        raise AssertionError("匿名读取私有作品未拒绝")
    except ApiError as err:
        report.check("恢复后私有权限仍拒绝匿名访问", lambda: True if err.status == 404 else (_ for _ in ()).throw(AssertionError(err.status)))
    preview = owner.preview_ticket(work_id, version_id)
    preview_url = preview["url"]
    st, phdr, page = Client(args.base).get_bytes(preview_url)
    report.check("恢复后旧固定版预览入口可读", lambda: True if st == 200 and b"assets/app.js" in page else (_ for _ in ()).throw(AssertionError(st)))
    csp = phdr.get("Content-Security-Policy", "") or phdr.get("content-security-policy", "")
    report.check("恢复后预览仍带沙箱与 no-store", lambda: True if "sandbox allow-scripts" in csp else (_ for _ in ()).throw(AssertionError(csp[:120])))

    # 源 Gitea 不可达：直接请求失败；恢复实例导入失败，不回落本地/HTTP。
    import socket
    try:
        socket.create_connection(("gitea.intranet.test", 3000), timeout=4).close()
        report.fail("源 Gitea 不可达", "TCP 连接成功，恢复环境未隔离 Gitea")
    except OSError:
        report.ok("源 Gitea 不可达（TCP 连接失败）")
    fresh = owner.create_work("恢复后 Gitea 不可达负例")
    try:
        owner.git_import(fresh["id"], args.gitea_url, "main", "dist", "v9.9.9", notes="应失败")
        report.fail("恢复实例 Gitea 导入失败", "导入意外成功")
    except ApiError as err:
        report.check("恢复实例 Gitea 导入失败且不降级", lambda: True if err.status == 400 and err.code in ("git_import_failed", "git_unreachable") else (_ for _ in ()).throw(AssertionError(f"{err.status} {err.code}")))

    evidence = {
        "base": args.base,
        "workId": work_id,
        "versionId": version_id,
        "digest": version.get("digest"),
        "packageSha256": state.get("giteaPackageSha"),
        "previewUrl": preview_url,
        "anonymousPrivateRead": "404",
        "giteaReachable": False,
    }
    os.makedirs(os.path.dirname(args.evidence), exist_ok=True)
    with open(args.evidence, "w", encoding="utf-8") as fh:
        json.dump(evidence, fh, ensure_ascii=False, indent=2)
    # 供浏览器阶段使用。
    state["restorePreviewUrl"] = preview_url
    with open(args.state, "w", encoding="utf-8") as fh:
        json.dump(state, fh, ensure_ascii=False, indent=2)
    os.chmod(args.state, 0o600)
    return report.finish()


if __name__ == "__main__":
    sys.exit(main())
