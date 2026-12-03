#!/usr/bin/env python3
"""记录候选证据元数据：git HEAD / 工作树产品 diff / 运行时构建 / 发行包 / 客户端结果。

用法：
  # 运行前（捕获 HEAD、产品 diff、运行时镜像、候选发行包）
  record_candidate_metadata.py --phase start  --transport http --evidence-root DIR
  # 运行后（合并各客户端 result.json、构建事实、清理残留）
  record_candidate_metadata.py --phase final  --transport http --evidence-root DIR --work-root DIR
  # 一次完成（若无 start 记录，final 会即时补捕获并标注）
  record_candidate_metadata.py --phase all    --transport tls  --evidence-root DIR --work-root DIR

输出：
  <evidence-root>/candidate-metadata.json
  <evidence-root>/candidate-metadata.md

不包含任何凭据；只读 git/docker/go 本地事实。
"""

import argparse
import datetime
import glob
import hashlib
import json
import os
import re
import subprocess
import sys

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))

PRODUCT_PREFIXES = (
    "backend/", "web/", "deploy/", "go.mod", "go.sum", "Makefile",
    "docker-compose", ".env.example", "api-contract.md", "architecture/",
)
RUNTIME_IMAGES = ("postgres:16-alpine", "rustfs/rustfs:1.0.7", "nginx:alpine")


def now_utc():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def run(cmd, cwd=ROOT, timeout=120):
    try:
        proc = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=timeout)
        return proc.returncode, proc.stdout.rstrip(), proc.stderr.rstrip()
    except Exception as exc:  # noqa: BLE001
        return 127, "", f"{type(exc).__name__}: {exc}"


def git(*args):
    return run(["git", "-C", ROOT] + list(args))


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def is_product_path(path):
    return any(path == p.rstrip("/") or path.startswith(p) for p in PRODUCT_PREFIXES)


def git_snapshot():
    rc, head, _ = git("rev-parse", "HEAD")
    rc2, branch, _ = git("rev-parse", "--abbrev-ref", "HEAD")
    _, subject, _ = git("log", "-1", "--format=%s")
    _, status_out, _ = git("status", "--porcelain=v1")
    entries = [line for line in status_out.splitlines() if line.strip()]
    parsed = []
    product_entries, tooling_entries, docs_entries, other_entries = [], [], [], []
    for line in entries:
        path = line[3:].strip() if len(line) > 3 else line.strip()
        # rename 形式 "old -> new" 取新路径
        if " -> " in path:
            path = path.split(" -> ", 1)[1]
        item = {"status": line[:2].strip(), "path": path}
        parsed.append(item)
        if is_product_path(path):
            product_entries.append(item)
        elif path.startswith("scripts/"):
            tooling_entries.append(item)
        elif path.startswith("docs/"):
            docs_entries.append(item)
        else:
            other_entries.append(item)
    _, product_diff_stat, _ = git("diff", "--stat", "HEAD", "--", "backend", "web", "deploy",
                                  "go.mod", "go.sum", "Makefile", "docker-compose.yml")
    _, product_diff_sha, _ = git("diff", "HEAD", "--", "backend", "web", "deploy",
                                 "go.mod", "go.sum", "Makefile", "docker-compose.yml")
    _, staged_stat, _ = git("diff", "--cached", "--stat")
    return {
        "head": head if rc == 0 else "unknown",
        "headShort": (head[:7] if rc == 0 and head else "unknown"),
        "branch": branch if rc2 == 0 else "unknown",
        "headSubject": subject,
        "worktreeDirty": bool(entries),
        "worktreeDirtyCount": len(entries),
        "productDirty": bool(product_entries),
        "productDirtyEntries": product_entries,
        "productUntrackedEntries": [e for e in product_entries if e["status"] == "??"],
        "productDiffStat": product_diff_stat,
        "productDiffSha256": hashlib.sha256(product_diff_sha.encode("utf-8")).hexdigest() if product_diff_sha else "",
        "productClean": not product_entries,
        "toolingDirtyEntries": tooling_entries,
        "docsDirtyEntries": docs_entries,
        "otherDirtyEntries": other_entries,
        "stagedDiffStat": staged_stat,
        "allEntries": parsed,
    }


def docker_image_facts():
    facts = []
    for image in RUNTIME_IMAGES:
        rc, out, _ = run(["docker", "image", "inspect", image,
                          "--format", "{{.Id}}|{{join .RepoDigests \",\"}}"])
        if rc != 0 or not out:
            facts.append({"image": image, "present": False})
            continue
        image_id, _, digests = out.partition("|")
        facts.append({"image": image, "present": True, "imageId": image_id,
                      "repoDigests": [d for d in digests.split(",") if d]})
    return facts


def candidate_release_package():
    archives = sorted(glob.glob(os.path.join(ROOT, "dist", "yaji-release-*.tar.gz")),
                      key=os.path.getmtime, reverse=True)
    if not archives:
        return {"present": False}
    archive = archives[0]
    summary_candidates = [archive.replace(".tar.gz", ".summary.json"), archive + ".summary.json"]
    summary_path = next((p for p in summary_candidates if os.path.exists(p)), "")
    sha_path = archive + ".sha256"
    result = {
        "present": True,
        "archive": os.path.relpath(archive, ROOT),
        "sizeBytes": os.path.getsize(archive),
        "sha256": sha256_file(archive),
        "builtAt": datetime.datetime.fromtimestamp(os.path.getmtime(archive)).astimezone(
            datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    if os.path.exists(sha_path):
        try:
            result["sha256File"] = open(sha_path, encoding="utf-8").read().strip()
        except OSError:
            pass
    if summary_path and os.path.exists(summary_path):
        try:
            summary = json.load(open(summary_path, encoding="utf-8"))
            result.update({
                "version": summary.get("version"),
                "gitCommit": summary.get("gitCommit"),
                "gitDirty": summary.get("gitDirty"),
                "archiveSha256FromSummary": summary.get("archiveSha256"),
                "images": summary.get("images"),
                "summaryFile": os.path.basename(summary_path),
            })
        except (json.JSONDecodeError, OSError):
            pass
    return result


def parse_build_facts(path):
    facts = {"path": path, "present": False}
    if not os.path.exists(path):
        return facts
    facts["present"] = True
    facts["raw"] = open(path, encoding="utf-8", errors="replace").read().strip()
    info, images, in_info, in_images = [], [], False, False
    for line in facts["raw"].splitlines():
        if line == "yajidBuildInfoBegin":
            in_info = True
            continue
        if line == "yajidBuildInfoEnd":
            in_info = False
            continue
        if line == "composeImagesBegin":
            in_images = True
            continue
        if line == "composeImagesEnd":
            in_images = False
            continue
        if in_info:
            info.append(line)
        elif in_images:
            images.append(line)
        elif "=" in line:
            key, value = line.split("=", 1)
            facts[key] = value
    facts["yajidBuildInfo"] = info
    facts["composeImages"] = images
    return facts


def client_result(evidence_root, work_root, client):
    entry = {"client": client, "evidence": os.path.join(evidence_root, client)}
    result_path = os.path.join(evidence_root, client, "result.json")
    if os.path.exists(result_path):
        try:
            result = json.load(open(result_path, encoding="utf-8"))
        except json.JSONDecodeError:
            result = {}
        entry.update({k: result.get(k) for k in
                      ("result", "clientVersion", "mcpProtocolVersion", "instance",
                       "checksPassed", "checksFailed", "tlsEvidenceGate")})
        entry["checks"] = [{"id": c.get("id"), "status": c.get("status")}
                           for c in result.get("checks", [])]
        entry["baseUrl"] = result.get("baseUrl")
        tls = result.get("tls") or {}
        if tls:
            entry["tls"] = {
                "baseUrl": tls.get("baseUrl"),
                "caSha256": tls.get("caSha256"),
                "caTrustMode": tls.get("caTrustMode"),
                "tlsVerificationDisabled": tls.get("tlsVerificationDisabled"),
                "anonymousDownload": tls.get("anonymousDownload"),
            }
    oauth_path = os.path.join(evidence_root, client, "oauth.json")
    if os.path.exists(oauth_path):
        try:
            oauth = json.load(open(oauth_path, encoding="utf-8"))
            entry["oauth"] = {
                "requestedScopes": oauth.get("requestedScopes"),
                "resource": oauth.get("resource"),
                "redirectHost": oauth.get("redirectHost"),
                "status": oauth.get("status"),
                "exitCode": oauth.get("exitCode"),
            }
        except json.JSONDecodeError:
            pass
    if work_root:
        entry["buildFacts"] = parse_build_facts(os.path.join(work_root, client, "build-facts.txt"))
    else:
        entry["buildFacts"] = {"present": False}
    # TLS 预检/入口流量（如存在）
    tls_stack = os.path.join(evidence_root, client, "tls-stack")
    pre_path = os.path.join(tls_stack, "preflight.json")
    if os.path.exists(pre_path):
        try:
            pre = json.load(open(pre_path, encoding="utf-8"))
            entry["tlsFacts"] = {
                "preflightPass": pre.get("preflightPass"),
                "handshake": pre.get("handshake"),
                "systemRootsVerification": pre.get("systemRootsVerification"),
                "plaintextProbe": pre.get("plaintextProbe"),
                "caSha256": pre.get("caSha256"),
            }
        except json.JSONDecodeError:
            pass
    counts_path = os.path.join(tls_stack, "edge-request-counts.json")
    if os.path.exists(counts_path):
        try:
            entry["edgeTraffic"] = json.load(open(counts_path, encoding="utf-8"))
        except json.JSONDecodeError:
            pass
    # 清理残留：按 instance/项目名前缀检查容器/网络/卷
    instance = entry.get("instance") or ""
    residual = {"instance": instance, "containers": 0, "networks": 0, "volumes": 0}
    if instance:
        for kind, cmd in (("containers", ["docker", "ps", "-a", "--format", "{{.Names}}"]),
                          ("networks", ["docker", "network", "ls", "--format", "{{.Name}}"]),
                          ("volumes", ["docker", "volume", "ls", "--format", "{{.Name}}"])):
            rc, out, _ = run(cmd)
            if rc == 0:
                residual[kind] = sum(1 for line in out.splitlines() if instance in line)
    entry["residual"] = residual
    return entry


def harness_scripts():
    paths = [
        "scripts/agent-client-e2e/run.sh",
        "scripts/agent-client-e2e/run-tls.sh",
        "scripts/agent-client-e2e/prompt.md",
        "scripts/agent-client-e2e/oauth_login.py",
        "scripts/agent-client-e2e/validate.py",
        "scripts/agent-client-e2e/sanitize.py",
        "scripts/agent-client-e2e/scan_secrets.py",
        "scripts/agent-client-e2e/record_candidate_metadata.py",
        "scripts/ga-lib.sh",
        "scripts/ga-isolated-stack.sh",
        "scripts/mcp-tls-proxy.sh",
    ]
    facts = []
    for rel in paths:
        full = os.path.join(ROOT, rel)
        if os.path.exists(full):
            facts.append({"path": rel, "sha256": sha256_file(full), "sizeBytes": os.path.getsize(full)})
    return facts


PRODUCT_DIFF_ARGS = ["backend", "web", "deploy", "go.mod", "go.sum", "Makefile", "docker-compose.yml"]


def post_candidate_commits(candidate_head):
    """记录候选 HEAD 之后（证据/脚本提交）到当前 HEAD 的差异，证明产品代码未变。"""
    rc, current, _ = git("rev-parse", "HEAD")
    if rc != 0 or not current:
        return {"available": False}
    if current == candidate_head:
        return {"available": True, "candidateHead": candidate_head, "currentHead": current,
                "headChanged": False, "productDiffClean": True}
    _, diff_stat, _ = git("diff", "--stat", candidate_head + ".." + current, "--", *PRODUCT_DIFF_ARGS)
    _, diff_text, _ = git("diff", candidate_head + ".." + current, "--", *PRODUCT_DIFF_ARGS)
    _, names, _ = git("diff", "--name-only", candidate_head + ".." + current)
    files = [f for f in names.splitlines() if f.strip()]
    docs = [f for f in files if f.startswith("docs/")]
    scripts = [f for f in files if f.startswith("scripts/")]
    other = [f for f in files if not f.startswith("docs/") and not f.startswith("scripts/")]
    return {
        "available": True,
        "candidateHead": candidate_head,
        "currentHead": current,
        "headChanged": True,
        "changedFiles": len(files),
        "docsFiles": len(docs),
        "scriptsFiles": len(scripts),
        "otherFiles": other,
        "productDiffStat": diff_stat,
        "productDiffSha256": hashlib.sha256(diff_text.encode("utf-8")).hexdigest() if diff_text else "",
        "productDiffClean": not diff_stat,
    }


def build_markdown(meta):
    git = meta.get("git") or {}
    lines = ["# 候选证据元数据（机器生成）", ""]
    lines.append(f"- 生成时间（UTC）：`{meta.get('capturedAtUtc')}`；阶段：`{meta.get('phase')}`；传输：`{meta.get('transport')}`")
    lines.append(f"- 证据根：`{meta.get('evidenceRoot')}`")
    lines.append(f"- Git HEAD：`{git.get('head')}`（`{git.get('headShort')}`，分支 `{git.get('branch')}`）")
    lines.append(f"- HEAD 提交：{git.get('headSubject')}")
    lines.append(f"- 工作树脏文件数：{git.get('worktreeDirtyCount')}；**产品树 clean：{git.get('productClean')}**"
                 f"（backend/web/deploy/go.mod 等；产品 diff SHA-256 `{git.get('productDiffSha256') or '空'}`）")
    if git.get("productDiffStat"):
        lines.append("")
        lines.append("```")
        lines.append(git["productDiffStat"])
        lines.append("```")
    others = (git.get("toolingDirtyEntries") or []) + (git.get("docsDirtyEntries") or []) + (git.get("otherDirtyEntries") or [])
    if others:
        lines.append("- 非产品（scripts/docs/其它）脏文件（不改变运行时产品代码）：")
        for item in others:
            lines.append(f"  - `{item['status']}` `{item['path']}`")
    post = meta.get("postCandidateCommits") or {}
    if post.get("available") and post.get("headChanged"):
        lines.append("")
        lines.append("## 候选后提交（证据/脚本）")
        lines.append("")
        lines.append(f"- 运行期候选 HEAD：`{post.get('candidateHead')}`；本元数据补记时仓库 HEAD：`{post.get('currentHead')}`")
        lines.append(f"- 两 HEAD 之间改动文件 {post.get('changedFiles')} 个（docs {post.get('docsFiles')} / scripts {post.get('scriptsFiles')} / 其它 {len(post.get('otherFiles') or [])}）；"
                     f"**产品路径 diff clean={post.get('productDiffClean')}**（diff SHA-256 `{post.get('productDiffSha256') or '空'}`）")
    lines.append("")
    scripts = meta.get("harnessScripts") or []
    if scripts:
        lines.append("## 验收脚本（本次实际执行版本）")
        for item in scripts:
            lines.append(f"- `{item['path']}`：SHA-256 `{item['sha256']}`（{item['sizeBytes']} 字节）")
        lines.append("")
    lines.append("## 运行时构建（隔离栈）")
    images = meta.get("runtimeImages") or []
    for img in images:
        if img.get("present"):
            lines.append(f"- `{img['image']}`：`{img.get('imageId')}`；digest `{(img.get('repoDigests') or [''])[0]}`")
        else:
            lines.append(f"- `{img['image']}`：本地不存在（记录为未解析）")
    for client in meta.get("results", {}).get("clients", []):
        bf = client.get("buildFacts") or {}
        if bf.get("present"):
            lines.append(f"- `{client['client']}` yajid 二进制：SHA-256 `{bf.get('yajidBinarySha256')}`，"
                         f"{bf.get('yajidBinarySizeBytes')} 字节；栈内 compose images："
                         f"{', '.join(f'`{i}`' for i in (bf.get('composeImages') or []))}")
            info = bf.get("yajidBuildInfo") or []
            for line in info:
                if "vcs.revision=" in line or "vcs.modified=" in line or line.startswith("go\t") or line.startswith("path\t"):
                    lines.append(f"  - `{line}`")
    lines.append("")
    lines.append("## 候选发行包")
    pkg = meta.get("candidateReleasePackage") or {}
    if pkg.get("present"):
        lines.append(f"- archive：`{pkg.get('archive')}`（{pkg.get('sizeBytes')} 字节）")
        lines.append(f"- archive SHA-256：`{pkg.get('sha256')}`；summary gitCommit=`{pkg.get('gitCommit')}`，"
                     f"gitDirty=`{pkg.get('gitDirty')}`，version=`{pkg.get('version')}`")
        lines.append(f"- 与当前 HEAD 一致：`{str(pkg.get('gitCommit') == git.get('head')).lower()}`")
    else:
        lines.append("- 未找到 `dist/yaji-release-*.tar.gz`")
    lines.append("")
    clients = (meta.get("results") or {}).get("clients") or []
    if clients:
        lines.append("## 客户端结果")
        lines.append("")
        lines.append("| 客户端 | 版本 | MCP 协议 | 结果 | 检查 | TLS 预检 | ingress 200 | 清理残留 |")
        lines.append("|---|---|---|---|---|---|---|---|")
        for c in clients:
            tls_facts = c.get("tlsFacts") or {}
            traffic = c.get("edgeTraffic") or {}
            residual = c.get("residual") or {}
            total = (c.get("checksPassed") or 0) + (c.get("checksFailed") or 0)
            lines.append("| {client} | {ver} | {proto} | **{res}** | {p}/{t} | {tls} | {put} | {residual} |".format(
                client=c.get("client"), ver=c.get("clientVersion") or "", proto=c.get("mcpProtocolVersion") or "",
                res=c.get("result") or "MISSING", p=c.get("checksPassed"), t=total,
                tls=("PASS" if tls_facts.get("preflightPass") else ("FAIL" if tls_facts else "n/a")),
                put=traffic.get("ingressPuts200", "n/a"),
                residual=(residual.get("containers") if residual else "n/a")))
        for c in clients:
            if c.get("residual"):
                lines.append(f"- `{c['client']}` 清理残留：containers={c['residual'].get('containers')} "
                             f"networks={c['residual'].get('networks')} volumes={c['residual'].get('volumes')}"
                             f"（instance `{c['residual'].get('instance')}`）")
    lines.append("")
    lines.append("> 本文件由 `scripts/agent-client-e2e/record_candidate_metadata.py` 生成；只含 git/docker/go 本地事实与脱敏结果摘要。")
    return "\n".join(lines) + "\n"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--phase", required=True, choices=["start", "final", "all"])
    ap.add_argument("--transport", required=True, choices=["http", "tls"])
    ap.add_argument("--evidence-root", required=True)
    ap.add_argument("--work-root", default="")
    args = ap.parse_args()
    evidence_root = os.path.abspath(args.evidence_root)
    os.makedirs(evidence_root, exist_ok=True)
    meta_path = os.path.join(evidence_root, "candidate-metadata.json")
    start_path = os.path.join(evidence_root, "candidate-metadata.start.json")

    def capture() -> dict:
        return {
            "schema": "yaji-candidate-metadata/v1",
            "phase": "start",
            "transport": args.transport,
            "capturedAtUtc": now_utc(),
            "repo": ROOT,
            "evidenceRoot": evidence_root,
            "git": git_snapshot(),
            "runtimeImages": docker_image_facts(),
            "candidateReleasePackage": candidate_release_package(),
            "harnessScripts": harness_scripts(),
        }

    if args.phase in ("start", "all"):
        meta = capture()
        json.dump(meta, open(start_path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
        if args.phase == "start":
            print(json.dumps({"phase": "start", "head": meta["git"]["head"],
                              "productClean": meta["git"]["productClean"]}, ensure_ascii=False))
            return 0

    if os.path.exists(start_path):
        meta = json.load(open(start_path, encoding="utf-8"))
        meta["phase"] = "final"
    else:
        meta = capture()
        meta["phase"] = "final"
        meta["startCapturedAtFinal"] = True
        meta["note"] = "未找到开始阶段快照；git/包事实为收尾时捕获"
    if args.phase == "all" and not meta.get("results"):
        meta["startCapturedAtFinal"] = False

    clients = [client_result(evidence_root, args.work_root, "cc"),
               client_result(evidence_root, args.work_root, "codex")]
    meta["finishedAtUtc"] = now_utc()
    meta["postCandidateCommits"] = post_candidate_commits(meta.get("git", {}).get("head", ""))
    meta["results"] = {
        "transport": args.transport,
        "clients": clients,
        "summaryJson": os.path.exists(os.path.join(evidence_root, "summary.json")),
        "summaryMd": os.path.exists(os.path.join(evidence_root, "summary.md")),
        "gitAtFinal": git_snapshot(),
    }
    json.dump(meta, open(meta_path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
    open(os.path.join(evidence_root, "candidate-metadata.md"), "w", encoding="utf-8").write(build_markdown(meta))
    statuses = [c.get("result") for c in clients]
    overall = "PASS" if statuses and all(s == "PASS" for s in statuses) else "FAIL"
    print(json.dumps({
        "phase": "final",
        "transport": args.transport,
        "head": meta["git"]["head"],
        "productClean": meta["git"]["productClean"],
        "productDiffSha256": meta["git"]["productDiffSha256"],
        "candidatePackageSha256": (meta.get("candidateReleasePackage") or {}).get("sha256"),
        "clients": [{"client": c["client"], "result": c.get("result"),
                     "checksPassed": c.get("checksPassed"), "checksFailed": c.get("checksFailed"),
                     "clientVersion": c.get("clientVersion"), "mcpProtocolVersion": c.get("mcpProtocolVersion")}
                    for c in clients],
        "overall": overall,
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
