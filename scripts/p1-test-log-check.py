#!/usr/bin/env python3
"""Q-01 集成日志门禁：产品错误必须 FAIL，必跑测试名必须真实执行，SKIP 仅限环境型白名单。

用法：
  scripts/p1-test-log-check.py <go-test-verbose.log>
    [--required scripts/p1-required-tests.txt]
    [--allow-skip scripts/p1-allowed-env-skips.txt]

规则（任一违反 → exit 1）：
  1. 出现 `--- FAIL:` → FAIL；
  2. 必跑测试名（required 文件）必须出现 `--- PASS: <name>`；缺失或 `--- SKIP` → FAIL；
  3. 非白名单 `--- SKIP:` → FAIL（只允许明确环境型 SKIP；白名单文件每行
     `TestName<TAB>原因`，原因必填）；
  4. `--- SKIP` / `--- FAIL` 行中出现产品错误标记（kind_pending / invalid_artifact /
     unsupported_kind / no_stable_version / 未接线 / PENDING）→ FAIL；
  5. 日志为空或没有 `PASS` 行 → FAIL（防止空跑）。

退出：0 = 通过；1 = 未通过（stderr 打印缺项）。
"""
import argparse
import re
import sys

PRODUCT_ERROR_MARKERS = (
    "kind_pending",
    "invalid_artifact",
    "unsupported_kind",
    "no_stable_version",
    "未接线",
    "PENDING",
)
FAIL_RE = re.compile(r"^\s*--- FAIL: (\S+)")
PASS_RE = re.compile(r"^\s*--- PASS: (\S+)")
SKIP_RE = re.compile(r"^\s*--- SKIP: (\S+)")


def load_list(path):
    names = []
    reasons = {}
    if not path:
        return names, reasons
    try:
        for raw in open(path, encoding="utf-8"):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split("\t")
            name = parts[0].strip()
            if not name:
                continue
            names.append(name)
            if len(parts) > 1:
                reasons[name] = parts[1].strip()
    except FileNotFoundError:
        pass
    return names, reasons


def analyze(lines, required, allow_skip):
    errors = []
    passed, skipped, failed = set(), set(), set()
    for line in lines:
        m = FAIL_RE.match(line)
        if m:
            failed.add(m.group(1))
            errors.append(f"FAIL 产品/测试失败：{m.group(1)}")
            continue
        m = PASS_RE.match(line)
        if m:
            passed.add(m.group(1))
            continue
        m = SKIP_RE.match(line)
        if m:
            name = m.group(1)
            skipped.add(name)
            if name in allow_skip:
                if not allow_skip[name]:
                    errors.append(f"SKIP 白名单缺少环境原因：{name}")
                continue
            if any(tok in line for tok in PRODUCT_ERROR_MARKERS):
                errors.append(f"SKIP 含产品错误（必须 FAIL）：{line.strip()}")
            else:
                errors.append(f"未授权 SKIP（只允许环境型白名单）：{line.strip()}")
            continue
    for name in required:
        if name in failed:
            continue
        if name in skipped:
            errors.append(f"必跑测试被 SKIP：{name}")
        elif name not in passed:
            errors.append(f"必跑测试未执行/未 PASS：{name}")
    if not passed:
        errors.append("日志没有 PASS 行（空跑/输出异常）")
    return errors, passed, skipped, failed


def selftest():
    fixtures = [
        (
            "clean",
            ["=== RUN   TestA", "--- PASS: TestA (0.1s)", "--- PASS: TestB (0.1s)", "PASS"],
            ["TestA", "TestB"],
            {},
            0,
        ),
        (
            "missing-required",
            ["--- PASS: TestA (0.1s)", "PASS"],
            ["TestA", "TestB"],
            {},
            1,
        ),
        (
            "required-skipped",
            ["--- PASS: TestA (0.1s)", "--- SKIP: TestB (0.0s)", "PASS"],
            ["TestA", "TestB"],
            {},
            1,
        ),
        (
            "product-error-skip",
            ["--- PASS: TestA (0.1s)", "--- SKIP: TestB (0.0s)", "    reason: kind_pending", "PASS"],
            ["TestA"],
            {},
            1,
        ),
        (
            "unknown-skip",
            ["--- PASS: TestA (0.1s)", "--- SKIP: TestC (0.0s)", "PASS"],
            ["TestA"],
            {},
            1,
        ),
        (
            "allowed-env-skip",
            ["--- PASS: TestA (0.1s)", "--- SKIP: TestC (0.0s)", "PASS"],
            ["TestA"],
            {"TestC": "缺少外部 git 命令（环境型）"},
            0,
        ),
    ]
    bad = 0
    for name, lines, required, allow_skip, want in fixtures:
        errs, _, _, _ = analyze(lines, required, allow_skip)
        got = 0 if not errs else 1
        print(f"selftest {name}: got={got} want={want} {'PASS' if got == want else 'FAIL'}")
        if got != want:
            bad += 1
            for e in errs:
                print("   ", e)
    return 0 if bad == 0 else 1


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("log", nargs="?")
    ap.add_argument("--required", default="scripts/p1-required-tests.txt")
    ap.add_argument("--allow-skip", default="scripts/p1-allowed-env-skips.txt")
    ap.add_argument("--selftest", action="store_true")
    args = ap.parse_args()
    if args.selftest:
        return selftest()
    if not args.log:
        print("缺少 go test 日志路径", file=sys.stderr)
        return 1
    required, _ = load_list(args.required)
    allow_names, allow_reasons = load_list(args.allow_skip)
    allow_skip = {n: allow_reasons.get(n, "") for n in allow_names}
    lines = open(args.log, encoding="utf-8", errors="replace").read().splitlines()
    errs, passed, skipped, failed = analyze(lines, required, allow_skip)
    print(f"日志检查：PASS={len(passed)} SKIP={len(skipped)} FAIL={len(failed)} required={len(required)}")
    if errs:
        for e in errs[:200]:
            print(e, file=sys.stderr)
        print(f"Q-01 门禁失败：{len(errs)} 项", file=sys.stderr)
        return 1
    print("Q-01 门禁通过：必跑测试全部 PASS，无产品错误 SKIP。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
