#!/usr/bin/env python3
"""以真实客户端非交互模式运行 E2E 提示词，带超时与进程组清理。

只负责启动客户端并落 raw stdout/stderr；不注入任何 OAuth/PUT 凭据。
"""

import argparse
import json
import os
import signal
import subprocess
import sys
import time

CC_BIN = os.environ.get("E2E_CLAUDE_BIN", os.path.expanduser("~/.local/bin/claude"))
CODEX_BIN = os.environ.get("E2E_CODEX_BIN", os.path.expanduser("~/.nvm/versions/node/v24.19.0/bin/codex"))


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--client", required=True, choices=["cc", "codex"])
    ap.add_argument("--workdir", required=True)
    ap.add_argument("--prompt-file", required=True)
    ap.add_argument("--stdout", required=True)
    ap.add_argument("--stderr", required=True)
    ap.add_argument("--meta", required=True)
    ap.add_argument("--timeout", type=int, default=1800)
    ap.add_argument("--max-turns", type=int, default=150)
    ap.add_argument("--codex-home", default="")
    args = ap.parse_args()

    prompt = open(args.prompt_file, encoding="utf-8").read()
    env = os.environ.copy()
    if args.client == "cc":
        cmd = [
            CC_BIN, "-p", prompt, "--dangerously-skip-permissions",
            "--output-format", "stream-json", "--verbose",
            "--max-turns", str(args.max_turns),
        ]
    else:
        if not args.codex_home:
            raise SystemExit("codex 需要 --codex-home")
        env["CODEX_HOME"] = args.codex_home
        cmd = [
            CODEX_BIN, "exec", "--dangerously-bypass-approvals-and-sandbox",
            "--skip-git-repo-check", "--json", "-C", args.workdir, prompt,
        ]

    started = time.time()
    meta = {"client": args.client, "command": cmd[0:2] + ["<prompt>"], "startedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
    with open(args.stdout, "wb") as out_fh, open(args.stderr, "wb") as err_fh:
        proc = subprocess.Popen(
            cmd, cwd=args.workdir, stdin=subprocess.DEVNULL,
            stdout=out_fh, stderr=err_fh, env=env, start_new_session=True,
        )
        timed_out = False
        try:
            rc = proc.wait(timeout=args.timeout)
        except subprocess.TimeoutExpired:
            timed_out = True
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            try:
                rc = proc.wait(timeout=20)
            except subprocess.TimeoutExpired:
                try:
                    os.killpg(proc.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                rc = proc.wait(timeout=10)
        meta.update({
            "exitCode": rc,
            "timedOut": timed_out,
            "durationSec": round(time.time() - started, 1),
            "stdoutBytes": os.path.getsize(args.stdout),
            "stderrBytes": os.path.getsize(args.stderr),
        })
    with open(args.meta, "w", encoding="utf-8") as fh:
        json.dump(meta, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    print(json.dumps(meta, ensure_ascii=False))
    return 0 if rc == 0 and not timed_out else 1


if __name__ == "__main__":
    sys.exit(main())
