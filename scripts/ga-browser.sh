#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 浏览器矩阵验收（Chrome CDP，无需 Playwright）。
#
# 覆盖：1440/390/320 × light/dark × zh/en 的发现/详情；登录后 Studio/统计/管理/
#       治理/Issue/预览；真实预览票据（200 + CSP sandbox + nosniff）。
# 断言：DOM 渲染、html lang、dark class、横向溢出、路由、console/uncaught 错误、
#       CSP violation（=FAIL）、页面 API 4xx/5xx、截图数量；全部写入 BCHECK 行。
# 证据：<run>/browser/{run.log,checks.txt,result.txt,artifacts/browser-screenshots/*.png}
#
# 用法：bash scripts/ga-browser.sh [--run-id ID]
# 退出码：0 全部 PASS；1 有 FAIL；2 前置/隔离拒绝；3 BLOCKED（构建/Chrome 不可用）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

ROLE="browser"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    -h|--help) sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

CHROME_BIN="${CHROME_BIN:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
[[ -x "$CHROME_BIN" ]] || { echo "BLOCKED 缺少 Chrome：$CHROME_BIN" >&2; exit 3; }
command -v node >/dev/null 2>&1 || { echo "BLOCKED 缺少 node" >&2; exit 3; }

ga_gate_init "browser" "ga-browser.sh"
ga_setup_trap
ga_require BROWSER-WEB-BUILD
ga_require BROWSER-EXIT
ga_require BROWSER-MATRIX
ga_require BROWSER-SUMMARY-VALID
ga_require BROWSER-SHOTS
ga_require ISO-STACK-CLEANUP
ga_require_min_checks 300
BROWSER_MIN_SHOTS="${BROWSER_MIN_SHOTS:-48}"
{
  echo "chromeBin=$CHROME_BIN"
  echo "chromeVersion=$("$CHROME_BIN" --version 2>/dev/null || echo unknown)"
  echo "node=$(node --version)"
  echo "cdp=Chrome DevTools Protocol via Node24 built-in WebSocket (no Playwright)"
} >>"$GA_GATE_DIR/metadata.txt"

# 构建当前工作树 SPA（同源由 Go 托管，YAJI_WEB_DIST=web/dist）。
(
  cd "$ROOT/web" && pnpm build
) >"$GA_GATE_DIR/logs/web-build.log" 2>&1
web_rc=$?
if [[ "$web_rc" -ne 0 ]]; then
  tail -30 "$GA_GATE_DIR/logs/web-build.log" >>"$GA_GATE_DIR/run.log"
  ga_check_fail "BROWSER-WEB-BUILD" "web 构建失败（exit=${web_rc}，见 logs/web-build.log）"
  ga_gate_finish 3 "BLOCKED"
  exit 3
fi
ga_check_pass "BROWSER-WEB-BUILD" "web 构建通过（pnpm build）"

ga_stack_up "$ROLE" || { rc=$?; ga_gate_finish "$rc" "BLOCKED"; exit "$rc"; }

(
  set +u
  # shellcheck disable=SC1090
  source "$GA_STACK_STATE"
  export GA_BASE_URL GA_PREVIEW_BASE_URL GA_DEV_PASSWORD GA_INSTANCE_ID
  export CHROME_BIN
  export BROWSER_OUT="$GA_GATE_DIR"
  node "$GA_ROOT/scripts/ga-browser-cdp.mjs"
) >"$GA_GATE_DIR/logs/browser.log" 2>&1
browser_rc=$?
cat "$GA_GATE_DIR/logs/browser.log" >>"$GA_GATE_DIR/run.log"

bpass="$(grep -c '^BCHECK|PASS|' "$GA_GATE_DIR/logs/browser.log" || true)"
bfail="$(grep -c '^BCHECK|FAIL|' "$GA_GATE_DIR/logs/browser.log" || true)"
if [[ "${bpass:-0}" -gt 0 ]]; then
  grep '^BCHECK|PASS|' "$GA_GATE_DIR/logs/browser.log" | awk -F'|' '{printf "PASS  %s  %s\n", $3, $4}' >>"$GA_CHECKS"
  GA_PASS=$((GA_PASS + bpass))
fi
if [[ "${bfail:-0}" -gt 0 ]]; then
  grep '^BCHECK|FAIL|' "$GA_GATE_DIR/logs/browser.log" | awk -F'|' '{printf "FAIL  %s  %s（%s）\n", $3, $4, $5}' >>"$GA_CHECKS"
  GA_FAIL=$((GA_FAIL + bfail))
fi
shots="$(grep -oE 'screenshots=[0-9]+' "$GA_GATE_DIR/logs/browser.log" | tail -1 | cut -d= -f2 || true)"
[[ -n "$shots" ]] && echo "screenshots=$shots" >>"$GA_GATE_DIR/metadata.txt"
csp="$(grep -oE 'cspViolations=[0-9]+' "$GA_GATE_DIR/logs/browser.log" | tail -1 | cut -d= -f2 || true)"
[[ -n "$csp" ]] && echo "cspViolations=$csp" >>"$GA_GATE_DIR/metadata.txt"

if [[ "$browser_rc" -eq 0 ]]; then
  ga_check_pass "BROWSER-EXIT" "浏览器脚本真实退出码 0"
else
  ga_check_fail "BROWSER-EXIT" "浏览器脚本异常退出（exit=${browser_rc}，见 logs/browser.log）"
fi
if [[ "${bfail:-0}" -gt 0 ]]; then
  ga_check_fail "BROWSER-MATRIX" "浏览器矩阵存在失败项（${bfail}）"
else
  ga_check_pass "BROWSER-MATRIX" "浏览器矩阵 0 失败项"
fi
[[ -n "$shots" && "${shots:-0}" -ge "$BROWSER_MIN_SHOTS" ]] && ga_check_pass "BROWSER-SHOTS" "截图数量达标（${shots} >= ${BROWSER_MIN_SHOTS}）" || ga_check_fail "BROWSER-SHOTS" "截图数量不足（${shots:-0} < ${BROWSER_MIN_SHOTS}）"
summary="$(grep -E '^BROWSER-SUMMARY ' "$GA_GATE_DIR/logs/browser.log" | tail -1 || true)"
console_err="$(grep -oE 'consoleErrors=[0-9]+' "$GA_GATE_DIR/logs/browser.log" | tail -1 | cut -d= -f2 || true)"
if [[ -n "$summary" ]] && printf '%s' "$summary" | grep -qE 'fail=0' && printf '%s' "$summary" | grep -qE 'cspViolations=0' && [[ "${console_err:-1}" == "0" ]] && printf '%s' "$summary" | grep -qE "pass=([3-9][0-9]{2,})"; then
  ga_check_pass "BROWSER-SUMMARY-VALID" "浏览器汇总严格通过（fail=0 cspViolations=0 consoleErrors=0 pass>=294）"
else
  ga_check_fail "BROWSER-SUMMARY-VALID" "浏览器汇总不满足严格通过" "summary=${summary:-none} consoleErrors=${console_err:-?}"
fi

ga_stack_down || true

if [[ "$GA_FAIL" -gt 0 ]]; then
  ga_gate_finish 1 "FAIL"
  exit 1
fi
ga_gate_finish 0 "PASS"
exit 0
