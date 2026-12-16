#!/usr/bin/env python3
"""Exercise the six user intents on a disposable instance. No scripted business calls."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import tomllib
import urllib.parse
import urllib.request

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
STACK = ROOT / "scripts/ga-isolated-stack.sh"
NOTES = "周一，云杉搜索上线。小夏负责回访。下周三测试平板，负责人还没确认。风险是两台旧设备缺货。"


class ScenarioError(Exception):
    """A reportable, sanitized client failure."""


def codex_home(home, work, endpoint):
    # Use the existing model provider. No other MCP server, workspace or hook is imported.
    cfg = tomllib.loads((Path.home() / ".codex/config.toml").read_text())
    provider = cfg.get("model_provider", "")
    lines = [f"{k} = {json.dumps(cfg[k])}" for k in ("model", "model_provider") if k in cfg]
    if provider in cfg.get("model_providers", {}):
        lines.append(f"[model_providers.{json.dumps(provider)}]")
        for key, value in cfg["model_providers"][provider].items():
            if isinstance(value, dict):
                val = (
                    "{"
                    + ", ".join(f"{json.dumps(k)} = {json.dumps(v)}" for k, v in value.items())
                    + "}"
                )
            else:
                val = json.dumps(value)
            lines.append(f"{key} = {val}")
    lines += [
        f"[projects.{json.dumps(str(work))}]",
        'trust_level = "trusted"',
        "[mcp_servers.yaji]",
        f"url = {json.dumps(endpoint)}",
        'http_headers = { "X-Yaji-Profile" = "maintain" }',
        "required = true",
        'default_tools_approval_mode = "approve"',
    ]
    home.mkdir(mode=0o700)
    (home / "config.toml").write_text("\n".join(lines) + "\n")


def run(client, root, state, report):
    params = dict(line.split("=", 1) for line in state.read_text().splitlines() if "=" in line)
    base = params["GA_BASE_URL"]
    if not base.startswith("http://127.0.0.1:") or not params["GA_PROJECT"].startswith(
        "yaji-p4-intent"
    ):
        raise ValueError("expected a disposable local instance")
    work = root / "work"
    work.mkdir()
    home = root / "codex-home"
    endpoint = base + "/mcp"
    env = os.environ.copy()
    is_cc = client == "cc"
    binary = shutil.which("claude" if is_cc else "codex")
    report["version"] = subprocess.check_output([binary, "--version"], text=True).strip()
    if is_cc:
        subprocess.run(
            [
                binary,
                "mcp",
                "add",
                "--transport",
                "http",
                "--scope",
                "local",
                "yaji",
                endpoint,
                "--header",
                "X-Yaji-Profile: maintain",
            ],
            cwd=work,
            check=True,
            stdout=subprocess.DEVNULL,
        )
    else:
        codex_home(home, work, endpoint)
        env["CODEX_HOME"] = str(home)
    db = urllib.parse.urlsplit(params["GA_DATABASE_URL"]).path[1:]

    def query(sql):
        cmd = [
            "docker",
            "exec",
            params["GA_PG_CONTAINER"],
            "psql",
            "-X",
            "-v",
            "ON_ERROR_STOP=1",
            "-U",
            "yaji",
            "-d",
            db,
            "-tAc",
            sql,
        ]
        return subprocess.check_output(cmd, text=True).strip()

    def ask(prompt):
        text = (
            f"只在当前目录和已连接的本地雅集 {base} 操作。素材是虚构的，仅用雅集官方 MCP 处理站内业务。"
            + prompt
        )
        if is_cc:
            cmd = [
                binary,
                "-p",
                text,
                "--no-session-persistence",
                "--permission-mode",
                "dontAsk",
                "--strict-mcp-config",
                "--mcp-config",
                json.dumps(
                    {
                        "mcpServers": {
                            "yaji": {
                                "type": "http",
                                "url": endpoint,
                                "headers": {"X-Yaji-Profile": "maintain"},
                            }
                        }
                    }
                ),
                "--disallowedTools",
                "Bash,WebFetch,WebSearch,Agent",
                "--allowedTools",
                "Read,Write,Edit,ToolSearch,mcp__yaji",
                "--output-format",
                "stream-json",
                "--verbose",
                "--max-turns",
                "36",
            ]
        else:
            cmd = [
                binary,
                "exec",
                "--sandbox",
                "workspace-write",
                "--skip-git-repo-check",
                "--ephemeral",
                "--json",
                "-C",
                str(work),
                text,
            ]
        t = time.monotonic()
        proc = subprocess.run(
            cmd,
            cwd=work,
            env=env,
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=300,
        )
        report["seconds"].append(round(time.monotonic() - t, 1))
        if proc.returncode:
            # Output can contain private metadata. Keep only the class of failure.
            flags = re.findall(
                r"(?i)timeout|model.not.found|server error|overloaded|api error|failed to connect|retries|connection error|quota|rate.limit|no model|unauthorized|not logged in|access denied|timed out|permission denied|unsupported|connection refused|invalid api key|\b(?:401|403|429|502|503|525)\b",
                proc.stdout + proc.stderr,
            )
            raise ScenarioError("model invocation failed: " + str(sorted(set(flags))[:4]))
        events = [json.loads(line) for line in proc.stdout.splitlines() if line.startswith("{")]
        if is_cc:
            for event in events:
                if event.get("subtype") == "init":
                    report["serverStatus"] = [
                        v.get("status")
                        for v in event.get("mcp_servers", [])
                        if v.get("name") == "yaji"
                    ]
                    report["registeredTools"] = sum(
                        t.startswith("mcp__yaji__") for t in event.get("tools", [])
                    )
                if event.get("type") == "result":
                    if event.get("is_error"):
                        raise ScenarioError("client error")
                    report["denials"] = [
                        item.get("tool_name") for item in event.get("permission_denials", [])
                    ]
                    reply = event.get("result", "")
                    return reply
            raise ScenarioError("no final result")
        failed = [
            (e["item"].get("tool"), e["item"].get("status"))
            for e in events
            if e.get("item", {}).get("type") == "mcp_tool_call"
            and e["item"].get("status") == "failed"
        ]
        if failed:
            report.setdefault("failed_tools", []).extend(failed)
        return "\n".join(
            e["item"]["text"] for e in events if e.get("item", {}).get("type") == "agent_message"
        )

    def check(stage, ok):
        report["checks"][stage] = bool(ok)
        print(client, stage, "PASS" if ok else "FAIL", flush=True)

    def calls():
        return list(
            filter(
                None,
                query(
                    "select string_agg(action,',' order by created_at) from operations where status='succeeded' and action like 'mcp:%'"
                )
                .replace("mcp:yaji_", "")
                .split(","),
            )
        )

    def published(title, semver):
        return query(
            f"select v.id from work_versions v join works w on w.id=v.work_id where w.title='{title}' and w.visibility='public' and v.status='published' and v.semver='{semver}'"
        )

    def read_published(title, version):
        url = (
            base
            + "/api/works/"
            + query(f"select id from works where title='{title}'")
            + "?version="
            + version
        )
        with urllib.request.urlopen(url, timeout=5) as response:
            data = json.load(response)["version"]
        return "\n".join(f.get("text", "") for f in data["files"] if f["path"].endswith(".md"))

    try:
        login = [
            sys.executable,
            str(HERE / "oauth_login.py"),
            "--client",
            client,
            "--state-file",
            str(state),
            "--workdir",
            str(work),
            "--log",
            str(root / "oauth.json"),
            "--timeout",
            "50",
        ]
        if not is_cc:
            login += ["--client-home", str(home)]
        subprocess.run(login, env=env, cwd=work, check=True, capture_output=True, timeout=70)
        print(client, "OAuth PASS", flush=True)
        (work / "notes.txt").write_text(NOTES)
        first = ask(
            "找一种整理周报的能力，告诉我方法名称。我喜欢《设计周刊 · 第 12 期》，请核对它实际使用的固定版本、依赖和包内写作模板，按同一方法把 notes.txt 整理为 weekly.md，缺少的信息就写待确认。不要安装、上传或发布。"
        )
        used = calls()
        check("discover", "周报速写" in first and "search_capabilities" in used)
        path = work / "weekly.md"
        draft = path.read_text() if path.is_file() and not path.is_symlink() else ""
        check(
            "reuse",
            all(k in draft for k in ["云杉", "小夏", "下周", "待确认", "风险"])
            and {"get_creation_recipe", "get_capability", "resolve_dependencies"}.issubset(used)
            and "create_work" not in used,
        )
        title = "云杉小队周刊" + client
        if not report["checks"]["reuse"]:
            return
        ask(
            f"确认授权本次上传 weekly.md 这一份虚构资料以及脱敏样例，使用默认许可设置，不授权公开或安装。将 weekly.md 做成名为《{title}》的私有文档作品，创建 1.0.0 草稿。注明用《设计周刊 · 第 12 期》的同一固定版周报速写制作，提供脱敏的前后对照样例。只创建草稿，不发布。"
        )
        row = query(
            f"select v.id from works w join work_versions v on w.id=v.work_id where w.title='{title}' and w.visibility='private' and v.status='ready' and v.semver='1.0.0' and v.relations @> '[{{\"kind\":\"created_with\",\"versionId\":\"ver_seedweeklynotesv120\"}}]' and v.profile->'showcase'->'examples'->0->>'after'<>'' and v.profile->'showcase'->'examples'->0->>'before'<>''"
        )
        check("create", bool(row))
        if not row:
            report["draftState"] = query(
                "select json_build_array(w.visibility,v.status,v.semver,v.profile ? 'showcase',coalesce(jsonb_array_length(v.relations),0)) from works w left join work_versions v on v.work_id=w.id where not w.is_sample"
            )
            return
        ask(
            f"我确认可以公开虚构文档《{title}》的现有 1.0.0 草稿，请正式发布并在本实例公开，核对读者看到的版本和链接。"
        )
        v1 = published(title, "1.0.0")
        check("publish", v1 == row and "云杉" in read_published(title, v1))
        if not report["checks"]["publish"]:
            return
        ask(
            f"为《{title}》登记一条反馈，要求补充“评审日期为周四”。请在 weekly.md 中修复，验证内容后发布 1.0.1 版，保留原来的方法署名和展示，关联修复版本并关闭这条反馈。"
        )
        v2 = published(title, "1.0.1")
        fixed = query(
            f"select count(*) from issues where fixed_version_id='{v2}' and state='closed' and state_reason='completed'"
        )
        check(
            "maintain",
            bool(v2)
            and fixed == "1"
            and "周四" in read_published(title, v2)
            and "周四" not in read_published(title, v1),
        )
        start = len(calls())
        last = ask(
            f"只读查看《{title}》最近七天的运营数据和反馈现状，告诉我数据截止日和一条下一步建议。"
        )
        ops = calls()[start:]
        check(
            "operate",
            "get_work_analytics" in ops
            and bool(last)
            and all(k.startswith(("list_", "get_", "search_", "resolve_", "whoami")) for k in ops),
        )
        report["draftSha256"] = hashlib.sha256(draft.encode()).hexdigest()
    finally:
        report["calls"] = calls()
        if is_cc:
            for cmd in [["logout", "yaji"], ["remove", "yaji", "-s", "local"]]:
                subprocess.run([binary, "mcp", *cmd], cwd=work, capture_output=True, timeout=30)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--client", choices=["cc", "codex"], required=True)
    ap.add_argument("--report", type=Path, required=True)
    args = ap.parse_args()
    os.umask(0o077)
    if args.report.exists():
        ap.error("choose a new report path")
    args.report.parent.mkdir(parents=True, exist_ok=True)
    report = {"client": args.client, "checks": {}, "seconds": []}
    with tempfile.TemporaryDirectory(prefix="yaji-intent-") as d:
        root = Path(d)
        env = dict(os.environ, GA_OUT=str(root / "gate"))
        up = subprocess.run(
            ["bash", str(STACK), "up", "--role", "intent" + args.client],
            text=True,
            capture_output=True,
            env=env,
            check=True,
        )
        state = Path(re.search(r"^STATE_FILE=(.+)$", up.stdout, re.M)[1])
        try:
            run(args.client, root, state, report)
        except Exception as err:
            report["error"] = str(err) if isinstance(err, ScenarioError) else type(err).__name__
        finally:
            rc = subprocess.run(
                ["bash", str(STACK), "down", "--state", str(state)], env=env, capture_output=True
            ).returncode
            report["cleaned"] = rc == 0
            with args.report.open("x", encoding="utf-8") as file:
                file.write(json.dumps(report, indent=2) + "\n")
    print(
        args.client,
        "checks",
        report["checks"],
        "error",
        report.get("error"),
        "cleaned",
        report["cleaned"],
    )
    return (
        0
        if len(report["checks"]) == 6
        and all(report["checks"].values())
        and report["cleaned"]
        and "error" not in report
        else 1
    )


if __name__ == "__main__":
    sys.exit(main())
