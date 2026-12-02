#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 门禁自检（负控）：证明“未执行/跳过/假计数/清理失败/原始凭据”不会
# 被写成 PASS。自身是真实 gate：checks 必须全部 PASS，否则 exit 1。
#
# 覆盖：空 checks / 提前退出 rc≠0 / 必跑 ID 缺失 / SKIP=FAIL / checks 行数不一致 /
# cleanup 失败 / 原始 cookie+CSRF+Bearer 写入证据 / 干净证据 PASS / 子进程假 PASS /
# docker-smoke 内层 SKIP 日志解析 / 静态禁止 --build+DONE 吞失败 / 清理先于落盘 /
# fresh 不写 cookie jar / （--with-docker）真实 YAJI_SMOKE_FULL=0 动态负控。
#
# 用法：bash scripts/ga-gate-selfcheck.sh [--with-docker]
# 退出码：0 所有负控按预期；1 有负控未按预期；2 前置失败。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

WITH_DOCKER=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --with-docker) WITH_DOCKER=1; shift ;;
    -h|--help) sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "gate-selfcheck" "ga-gate-selfcheck.sh"
ga_setup_trap
CASE_ROOT="$(ga_mktemp_dir)"
ga_require_min_checks 18

CASE_OUT=""; CASE_LOG=""; CASE_STATUS=""
run_case() { # run_case <name> <rc> <body-fn>
  local name="$1" rc="$2" body="$3"
  CASE_OUT="$CASE_ROOT/$name"; CASE_LOG="$CASE_ROOT/$name.log"
  (
    export GA_OUT="$CASE_OUT" GA_RUN_ID="$name"
    # shellcheck disable=SC1090
    source "$ROOT/scripts/ga-lib.sh"
    ga_gate_init "selfcheck" "ga-gate-selfcheck.sh"
    "$body"
    ga_gate_finish "$rc" ""
  ) >"$CASE_LOG" 2>&1
  CASE_STATUS=""
  [[ -f "$CASE_OUT/selfcheck/result.txt" ]] && CASE_STATUS="$(sed -n 's/^result=//p' "$CASE_OUT/selfcheck/result.txt" | head -1)"
  printf 'case=%s rc=%s actual=%s expected-log=%s\n' "$name" "$rc" "${CASE_STATUS:-missing}" "$CASE_LOG" >>"$GA_GATE_DIR/logs/cases.log"
}
expect_case() { # expect_case <name> <expected> <rc> <body-fn>
  local name="$1" expected="$2" rc="$3" body="$4"
  run_case "$name" "$rc" "$body"
  if [[ "$CASE_STATUS" == "$expected" ]]; then
    ga_check_pass "SELF-$name" "负控 $name 结果符合预期（${expected}）"
  else
    ga_check_fail "SELF-$name" "负控 $name 结果不符" "expected=$expected actual=${CASE_STATUS:-missing} log=$CASE_LOG"
  fi
}

body_empty() { :; }
body_one() { ga_check_pass "EARLY-MARK" "提前退出前只有一个断言"; }
body_required() { ga_check_pass "SOME-PASS" "存在一个断言"; ga_require "REQUIRED-NOT-RUN"; }
body_skip() { ga_check_pass "SOME-PASS" "存在一个断言"; ga_check_skip "SKIPPED-CASE" "本应执行但被跳过"; }
body_mismatch() { ga_check_pass "COUNT-A" "正常断言"; printf 'PASS  COUNT-FAKE  手工伪造行\n' >>"$GA_CHECKS"; }
body_cleanup() { ga_check_pass "CLEANUP-BEFORE" "清理前断言"; ga_check_fail "ISO-STACK-CLEANUP" "模拟清理残留"; }
body_rawcred() {
  ga_check_pass "RAWCRED-MARK" "写入原始凭据前断言"
  mkdir -p "$GA_GATE_DIR/artifacts"
  printf 'GET /api/me?token=SYNTHSECRET_TOKEN_abcdefghijklmnop\nCookie: yaji_session=SYNTHSECRET_SESSION_abcdefghijklmnop; yaji_csrf=SYNTHSECRET_CSRF_abcdefghijklmnop\nAuthorization: Bearer SYNTHSECRET_BEARER_abcdefghijklmnop\nX-CSRF-Token: SYNTHSECRET_HEADER_abcdefghijklmnop\n' \
    >"$GA_GATE_DIR/artifacts/raw.txt"
  printf '#HttpOnly_127.0.0.1\tFALSE\t/\tFALSE\t0\tyaji_session\tSYNTHSECRET_JAR_abcdefghijklmnop\n' \
    >"$GA_GATE_DIR/artifacts/cookies.jar"
}
body_clean() { ga_check_pass "CLEAN-MARK" "干净证据 PASS 基线"; }
body_subprocess() {
  ga_check_pass "SUB-MARK" "子进程负控前断言"
  ga_run_strict "fake-subprocess" "$GA_GATE_DIR/logs/fake.log" 'PASS' 1 \
    bash -c 'echo "PASS  fake"; exit 7' || true
}
body_smoke_parser() {
  local good bad
  good="$GA_GATE_DIR/logs/good.log"; bad="$GA_GATE_DIR/logs/bad.log"
  printf '结果：PASS 53 / FAIL 0\nPASS  完整 yaji-smoke 通过\n结果：PASS 40 / FAIL 0\n容器栈验收通过\n' >"$good"
  printf 'SKIP  完整 yaji-smoke（按 YAJI_SMOKE_FULL=0 跳过）\n结果：PASS 39 / FAIL 0\n' >"$bad"
  if ga_validate_docker_smoke_log "$good" >/dev/null 2>&1; then
    ga_check_pass "SMOKE-PARSER-GOOD" "完整 40/0+53/0 日志判定通过"
  else
    ga_check_fail "SMOKE-PARSER-GOOD" "完整 40/0+53/0 日志被误判失败"
  fi
  if ga_validate_docker_smoke_log "$bad" >/dev/null 2>&1; then
    ga_check_fail "SMOKE-PARSER-SKIP" "含 SKIP 的日志被误判通过（假 PASS 未修复）"
  else
    ga_check_pass "SMOKE-PARSER-SKIP" "含 SKIP/缺完整 smoke 的日志被拒绝"
  fi
}

# 1-9：库级负控
expect_case empty-checks FAIL 0 body_empty
expect_case early-exit FAIL 3 body_one
expect_case required-missing FAIL 0 body_required
expect_case skip-fails FAIL 0 body_skip
expect_case count-mismatch FAIL 0 body_mismatch
expect_case cleanup-fail FAIL 0 body_cleanup
expect_case raw-credentials FAIL 0 body_rawcred
raw_out="$CASE_OUT"
expect_case clean-evidence PASS 0 body_clean
clean_out="$CASE_OUT"
expect_case subprocess-fake-pass FAIL 0 body_subprocess
expect_case smoke-parser PASS 0 body_smoke_parser

# 原始凭据脱敏后必须消失
if [[ -d "$raw_out/selfcheck" ]] && ! grep -rqE 'SYNTHSECRET_(SESSION|CSRF|BEARER|HEADER|JAR|TOKEN)' "$raw_out/selfcheck" 2>/dev/null; then
  ga_check_pass "SELF-redaction-post" "脱敏后证据目录无原始合成凭据（cookie/CSRF/Bearer/jar）"
else
  ga_check_fail "SELF-redaction-post" "脱敏后仍残留原始合成凭据"
fi
# 干净证据：result 计数与 checks 行数一致 + 无残留临时文件 + 含脱敏 PASS
clean_ok=1
[[ -f "$clean_out/selfcheck/checks.txt" ]] || clean_ok=0
if [[ "$clean_ok" == "1" ]]; then
  cl="$(wc -l <"$clean_out/selfcheck/checks.txt" | tr -d ' ')"
  rl="$(sed -n 's/^checksLines=//p' "$clean_out/selfcheck/result.txt" | head -1)"
  [[ "$cl" == "$rl" ]] && ga_check_pass "SELF-atomic-count" "result.checksLines 与 checks 行数一致（${cl}）" \
    || ga_check_fail "SELF-atomic-count" "result.checksLines 与 checks 行数不一致" "lines=$cl result=$rl"
  ls "$clean_out/selfcheck"/.result.* >/dev/null 2>&1 \
    && ga_check_fail "SELF-atomic-temp" "残留半成品 .result.* 临时文件" \
    || ga_check_pass "SELF-atomic-temp" "无残留半成品 result 临时文件"
  grep -q 'SEC-EVIDENCE-REDACTION' "$clean_out/selfcheck/checks.txt" \
    && ga_check_pass "SELF-clean-redaction" "干净证据含 SEC-EVIDENCE-REDACTION PASS" \
    || ga_check_fail "SELF-clean-redaction" "干净证据缺少脱敏 PASS 断言"
else
  ga_check_fail "SELF-atomic-count" "干净证据 checks.txt 缺失"
fi

# 10：静态约束
ds="scripts/ga-docker-smoke.sh"
grep -qE -- '--build' "$ds" && ga_check_fail "SELF-no-build-option" "ga-docker-smoke.sh 仍有 --build（可能吞构建失败）" \
  || ga_check_pass "SELF-no-build-option" "ga-docker-smoke.sh 已无 --build 选项"
grep -qE 'DONE' "$ds" && ga_check_fail "SELF-no-done-match" "ga-docker-smoke.sh 仍以 DONE 匹配构建成功" \
  || ga_check_pass "SELF-no-done-match" "ga-docker-smoke.sh 不再以 DONE 匹配成功"
grep -qE 'YAJI_SMOKE_FULL(:-|\s*=\s*"\$\{YAJI_SMOKE_FULL:-)' "$ds" \
  && ga_check_fail "SELF-full-explicit" "ga-docker-smoke.sh 仍允许 YAJI_SMOKE_FULL=auto" \
  || ga_check_pass "SELF-full-explicit" "ga-docker-smoke.sh 显式固定完整 smoke 执行"
grep -qE 'artifacts/cookies\.' scripts/ga-fresh-e2e.sh \
  && ga_check_fail "SELF-fresh-no-cookie-artifact" "ga-fresh-e2e.sh 仍把 cookie jar 写进证据" \
  || ga_check_pass "SELF-fresh-no-cookie-artifact" "ga-fresh-e2e.sh cookie jar 只写权限隔离临时目录"
for sc in ga-fresh-e2e ga-security ga-load ga-browser; do
  f="scripts/${sc}.sh"
  down_line="$(grep -n 'ga_stack_down' "$f" | tail -1 | cut -d: -f1 || true)"
  fin_line="$(grep -n 'ga_gate_finish 0 "PASS"' "$f" | tail -1 | cut -d: -f1 || true)"
  if [[ -n "$down_line" && -n "$fin_line" && "$down_line" -lt "$fin_line" ]]; then
    ga_check_pass "SELF-cleanup-order-${sc}" "${sc} 在最终 PASS 落盘前执行 stack_down"
  else
    ga_check_fail "SELF-cleanup-order-${sc}" "${sc} 未在最终落盘前清理" "down=${down_line:-none} finish=${fin_line:-none}"
  fi
done

# 11：动态负控（真实 compose；YAJI_SMOKE_FULL=0 必须被外层判失败）
if [[ "$WITH_DOCKER" == "1" ]]; then
  if docker info >/dev/null 2>&1; then
    NEG_RUN="${GA_RUN_ID}-neg-full0"
    set +e
    GA_RUN_ID="$NEG_RUN" GA_DOCKER_SMOKE_NEG_FULL0=1 bash scripts/ga-docker-smoke.sh \
      >"$GA_GATE_DIR/logs/neg-full0.log" 2>&1
    neg_rc=$?
    set -e 2>/dev/null || true
    neg_result="$ROOT/docs/verification/p4/$NEG_RUN/docker-smoke/result.txt"
    neg_checks="$ROOT/docs/verification/p4/$NEG_RUN/docker-smoke/checks.txt"
    if [[ "$neg_rc" -eq 0 && -f "$neg_result" ]] && grep -q '^result=PASS' "$neg_result" \
      && grep -q 'DOCKER-SMOKE-NEG-FULL0' "$neg_checks" 2>/dev/null; then
      ga_check_pass "SELF-dynamic-full0" "动态负控：YAJI_SMOKE_FULL=0 被严格校验判失败（NEG-FULL0 PASS）"
    else
      ga_check_fail "SELF-dynamic-full0" "动态负控失败：FULL=0 未被正确判定" "neg_rc=$neg_rc evidence=$neg_result"
    fi
  else
    ga_check_fail "SELF-dynamic-full0" "docker 不可用，动态负控无法执行"
  fi
else
  ga_check_fail "SELF-dynamic-full0" "未使用 --with-docker，动态 YAJI_SMOKE_FULL=0 负控未执行（不得写 PASS）"
fi

if [[ "$GA_FAIL" -gt 0 ]]; then
  ga_gate_finish 1 "FAIL"
  exit 1
fi
ga_gate_finish 0 "PASS"
exit 0
