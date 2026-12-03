#!/usr/bin/env python3
"""扫描证据目录中的凭据泄漏（证据出厂门禁）。

用法：
  scan_secrets.py --dir docs/.../clients
  scan_secrets.py --dir DIR --allow-missing

退出码：0 未发现；1 发现疑似泄漏；2 参数/目录错误。
只打印文件名、行号与脱敏后的上下文，不回显原始秘密。
"""

import argparse
import os
import re
import sys

TEXT_EXT = {".json", ".jsonl", ".log", ".md", ".txt", ".sh", ".yaml", ".yml", ".tsv", ".csv"}

PATTERNS = [
    ("jwt", re.compile(r"eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}")),
    ("transfer-token", re.compile(r"X-Yaji-Transfer-Token[\"']?\s*[:=]\s*[\"']?(?!<redacted>)([A-Za-z0-9._~+/=-]{8,})")),
    ("bearer", re.compile(r"(?i)authorization\s*:\s*bearer\s+(?!<redacted>)([A-Za-z0-9._~+/=-]{10,})")),
    ("access-token-field", re.compile(r"(?i)[\"'](?:access|refresh|id)_token[\"']\s*:\s*[\"'](?!<redacted>)([A-Za-z0-9._~+/=-]{12,})[\"']")),
    ("client-secret-field", re.compile(r"(?i)[\"']client_secret[\"']\s*:\s*[\"'](?!<redacted>)([^\"']{8,})[\"']")),
    ("cookie-header", re.compile(r"(?i)cookie\s*:\s*(?!<redacted>)((?:yaji|session|__Host)[A-Za-z0-9_=-]{8,})")),
    ("oauth-code-url", re.compile(r"[?&]code=(?!<redacted>)[A-Za-z0-9._~-]{16,}")),
]

ALLOW_SUBSTRINGS = ("<redacted>",)


def scan_file(path):
    findings = []
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            for lineno, line in enumerate(fh, 1):
                for name, pattern in PATTERNS:
                    for match in pattern.finditer(line):
                        value = match.group(0)
                        if any(a in value for a in ALLOW_SUBSTRINGS):
                            continue
                        start = max(0, match.start() - 20)
                        end = min(len(line), match.end() + 20)
                        context = line[start:end].strip()
                        context = re.sub(r"[A-Za-z0-9_-]{20,}", "<long>", context)
                        findings.append((path, lineno, name, context))
    except OSError:
        return findings
    return findings


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", required=True)
    ap.add_argument("--allow-missing", action="store_true")
    args = ap.parse_args()
    if not os.path.isdir(args.dir):
        if args.allow_missing:
            print(f"scan: directory missing (allowed): {args.dir}")
            return 0
        print(f"scan: directory missing: {args.dir}", file=sys.stderr)
        return 2
    findings = []
    for root, _dirs, files in os.walk(args.dir):
        for name in sorted(files):
            ext = os.path.splitext(name)[1].lower()
            if ext not in TEXT_EXT:
                continue
            findings.extend(scan_file(os.path.join(root, name)))
    if findings:
        print(f"scan: FAIL {len(findings)} 处疑似凭据泄漏", file=sys.stderr)
        for path, lineno, kind, context in findings[:50]:
            print(f"  {os.path.relpath(path)}:{lineno} [{kind}] {context}", file=sys.stderr)
        return 1
    print(f"scan: PASS 未发现凭据泄漏（{args.dir}）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
