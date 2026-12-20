#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 验收共享库（被 scripts/ga-*.sh source）。
#
# 统一约定（与 docs/ga-evidence.md 一致）：
#   docs/verification/p4/<GA_RUN_ID>/
#     summary.md / env.txt / commands.txt
#     <gate>/command.txt metadata.txt run.log result.txt checks.txt logs/ artifacts/
#
# 隔离：所有真实 PG/RustFS 服务都跑在独立 docker compose project
#   yaji-p4-<role>-<randomhex>，随机 host 端口、独立卷、独立库/桶；
#   默认拒绝 project yaji 与 18080/18081/18088/55432/59000/18090 等共享端口。
#
# 本库不打印 secret：state.env 只写 /tmp 运行目录（chmod 700），证据只记录脱敏摘要。
# =============================================================================

GA_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GA_RUN_ID="${GA_RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-qa}"
GA_OUT="${GA_OUT:-$GA_ROOT/docs/verification/p4/$GA_RUN_ID}"
GA_RUNTIME_ROOT="${GA_RUNTIME_ROOT:-${TMPDIR:-/tmp}/yaji-ga}"
GA_STACK_RUNNING=0
GA_GATE_DONE=0
GA_GATE=""
GA_GATE_DIR=""
GA_GATE_RC=0
GA_PASS=0
GA_FAIL=0
GA_SKIP=0
GA_CHECKS=""
GA_ENV_FILE=""
GA_STACK_STATE=""
GA_REQUIRED_CHECKS=()
GA_MIN_CHECKS=0
GA_LEAK_PRE=0
GA_LEAK_POST=0
GA_VALIDATION_FAIL=0
GA_BLOCKED=0
GA_ABORT_STATUS=""
GA_TMP_DIRS=()

# 共享 project 保护：出现即拒绝。
GA_FORBIDDEN_PROJECTS=(yaji)
GA_FORBIDDEN_PORTS=(18080 18081 18088 18090 55432 59000 59001 13000)

ga_die() { printf 'FAIL  %s\n' "$*" >&2; exit 2; }

# 提前中止：设置期望状态后退出，由 trap 先 cleanup 再 finish（禁止先写 PASS 再清理）。
ga_abort() {
  local rc="${1:-2}" status="${2:-FAIL}"
  GA_ABORT_STATUS="$status"
  if [[ "$status" == "BLOCKED" ]]; then GA_BLOCKED=1; fi
  exit "$rc"
}

ga_now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

ga_random_hex() { python3 -c 'import secrets;print(secrets.token_hex(4))'; }

# 权限隔离的临时目录（cookie jar/未脱敏响应只放这里，trap 必清理，不进证据）。
ga_mktemp_dir() {
  local d
  d="$(mktemp -d "${TMPDIR:-/tmp}/yaji-ga-run.XXXXXX")" || return 1
  chmod 700 "$d"
  GA_TMP_DIRS+=("$d")
  printf '%s' "$d"
}
ga_random_secret() { python3 -c 'import secrets;print(secrets.token_urlsafe(24))'; }
ga_free_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

ga_versions() {
  {
    echo "host=$(uname -srm)"
    echo "cpus=$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo unknown)"
    echo "go=$(go version 2>/dev/null | awk '{print $3}' || echo missing)"
    echo "node=$(node --version 2>/dev/null || echo missing)"
    echo "pnpm=$(pnpm --version 2>/dev/null || echo missing)"
    echo "docker=$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
    echo "compose=$(docker compose version --short 2>/dev/null || echo missing)"
    local chrome_bin="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
    if [[ -x "$chrome_bin" ]]; then
      echo "chrome=$("$chrome_bin" --version 2>/dev/null | sed 's/^Google Chrome //' || echo present)"
    else
      echo "chrome=missing"
    fi
  }
}

# ---------------------------------------------------------------------------
# gate 生命周期
# ---------------------------------------------------------------------------

ga_gate_init() {
  local gate="$1"
  local script="$2"
  GA_GATE="$gate"
  GA_GATE_DIR="$GA_OUT/$gate"
  if [[ -e "$GA_GATE_DIR" ]]; then
    ga_die "证据目录已存在，拒绝复用（换 GA_RUN_ID 或删除旧目录）：$GA_GATE_DIR"
  fi
  mkdir -p "$GA_GATE_DIR/logs" "$GA_GATE_DIR/artifacts" || ga_die "无法创建证据目录：$GA_GATE_DIR"
  GA_CHECKS="$GA_GATE_DIR/checks.txt"
  : >"$GA_CHECKS"
  : >"$GA_GATE_DIR/run.log"
  printf 'gate=%s\nscript=%s\n' "$gate" "$script" >"$GA_GATE_DIR/metadata.txt"
  printf 'started=%s\n' "$(ga_now)" >>"$GA_GATE_DIR/metadata.txt"
  printf 'commit=%s\nbranch=%s\n' "$(git -C "$GA_ROOT" rev-parse HEAD 2>/dev/null || echo unknown)" \
    "$(git -C "$GA_ROOT" branch --show-current 2>/dev/null || echo unknown)" >>"$GA_GATE_DIR/metadata.txt"
  local dirty
  dirty="$(git -C "$GA_ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
  printf 'worktreeDirtyFiles=%s\n' "$dirty" >>"$GA_GATE_DIR/metadata.txt"
  ga_versions >>"$GA_GATE_DIR/metadata.txt"
  mkdir -p "$GA_OUT"
  if [[ ! -f "$GA_OUT/summary.md" ]]; then
    {
      echo "# P4 GA run $GA_RUN_ID"
      echo
      echo "| gate | status | exit | command | evidence |"
      echo "|---|---|---|---|---|"
    } >"$GA_OUT/summary.md"
  fi
  GA_STARTED_AT="$(ga_now)"
  printf 'runId=%s\nout=%s\n' "$GA_RUN_ID" "$GA_OUT" >"$GA_GATE_DIR/command.txt"
  printf 'runId=%s\n' "$GA_RUN_ID" >"$GA_OUT/env.txt.tmp" 2>/dev/null || true
  ga_say "== P4 GA gate: ${gate}（run=${GA_RUN_ID}）=="
  ga_say "commit=$(git -C "$GA_ROOT" rev-parse --short HEAD 2>/dev/null) dirtyFiles=$dirty"
}

ga_say() { printf '%s\n' "$*" | tee -a "$GA_GATE_DIR/run.log"; }

# 记录“将执行命令 + 实际退出码”到 command.txt/commands.txt。
ga_cmdline() {
  local label="$1"
  local rc="$2"
  shift 2
  {
    printf '%s | %s | exit=%s | at=%s\n' "$label" "$*" "$rc" "$(ga_now)"
  } >>"$GA_GATE_DIR/command.txt"
  {
    printf '%s | %s | exit=%s\n' "$label" "$*" "$rc"
  } >>"$GA_OUT/commands.txt"
}

# ga_run_logged <label> <logfile> <cmd...>：执行并记录，输出同时进 run.log。
ga_run_logged() {
  local label="$1" logfile="$2"; shift 2
  ga_say "-- [$label] $*"
  "$@" >"$logfile" 2>&1
  local rc=$?
  cat "$logfile" >>"$GA_GATE_DIR/run.log"
  ga_cmdline "$label" "$rc" "$*"
  ga_say "-- [$label] exit=$rc"
  return "$rc"
}

# 断言：写 checks.txt 并计数。SKIP 一律计失败（禁止 SKIP 充通过）。
ga_check_pass() {
  local id="$1" desc="$2"
  GA_PASS=$((GA_PASS + 1))
  printf 'PASS  %s  %s\n' "$id" "$desc" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
}

ga_check_fail() {
  local id="$1" desc="$2" detail="${3:-}"
  GA_FAIL=$((GA_FAIL + 1))
  printf 'FAIL  %s  %s%s\n' "$id" "$desc" "${detail:+（${detail}）}" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
}

ga_check_skip() {
  local id="$1" desc="$2" detail="${3:-}"
  # SKIP 不是通过：计失败，并明确记录原因（GA 门禁不允许 SKIP 冒充 PASS）。
  GA_FAIL=$((GA_FAIL + 1))
  printf 'FAIL  %s  %s [SKIP=FAIL]%s\n' "$id" "$desc" "${detail:+（${detail}）}" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
}

ga_check_eq() {
  local id="$1" desc="$2" expected="$3" actual="$4"
  if [[ "$expected" == "$actual" ]]; then
    ga_check_pass "$id" "$desc"
  else
    ga_check_fail "$id" "$desc" "expected=$expected actual=$actual"
  fi
}

ga_check_ne() {
  local id="$1" desc="$2" unexpected="$3" actual="$4"
  if [[ "$unexpected" != "$actual" ]]; then
    ga_check_pass "$id" "$desc"
  else
    ga_check_fail "$id" "$desc" "不应等于 $unexpected"
  fi
}

ga_check_contains() {
  local id="$1" desc="$2" file="$3" pattern="$4"
  if grep -qiE -- "$pattern" "$file" 2>/dev/null; then
    ga_check_pass "$id" "$desc"
  else
    ga_check_fail "$id" "$desc" "未匹配 pattern=$pattern file=$file"
  fi
}

ga_check_not_contains() {
  local id="$1" desc="$2" file="$3" pattern="$4"
  if grep -qiE -- "$pattern" "$file" 2>/dev/null; then
    ga_check_fail "$id" "$desc" "出现禁止 pattern=$pattern file=$file"
  else
    ga_check_pass "$id" "$desc"
  fi
}

ga_check_rc() {
  local id="$1" desc="$2" expected="$3" actual="$4"
  ga_check_eq "$id" "$desc" "$expected" "$actual"
}


# 断言必跑项：finish 时校验 checks.txt 中存在对应 PASS 行。
ga_require() { GA_REQUIRED_CHECKS+=("$1"); }

# 要求最少 PASS 数（防止空 checks/提前退出被写成 PASS）。
ga_require_min_checks() { GA_MIN_CHECKS="${1:-1}"; }

# 扫描证据目录中的“原始凭据”模式；返回命中数（不修改文件）。
# 合成测试/自检可通过 GA_AUDIT_ALLOW_SYNTHETIC=1 关闭，但正式 gate 必须开启。
ga_audit_secrets() {
  [[ -d "$GA_GATE_DIR" ]] || { printf '0'; return 0; }
  local allow_syn="${GA_AUDIT_ALLOW_SYNTHETIC:-0}"
  GA_SECRETS_FILE="${GA_SECRETS_FILE:-}" python3 - "$GA_GATE_DIR" "$allow_syn" <<'PY'
import os, re, sys
root, allow = sys.argv[1], sys.argv[2] == "1"
patterns = [
    re.compile(rb'(?i)(authorization:\s*bearer\s+)(?!<redacted>)[A-Za-z0-9._~+/=-]{12,}'),
    re.compile(rb'(?i)(x-csrf-token:\s*)(?!<redacted>)[A-Za-z0-9._~+/=-]{8,}'),
    re.compile(rb'(?i)(set-cookie:[^\r\n]*?(?:yaji_session|yaji_csrf)=)(?!<redacted>)[^;\r\n]+'),
    re.compile(rb'(yaji_session=)(?!<redacted>)[^;,\s"\\]+'),
    re.compile(rb'(yaji_csrf=)(?!<redacted>)[^;,\s"\\]+'),
    re.compile(rb'(?i)([?&](?:token|ticket|sig|signature|download_token|access_token|refresh_token|id_token|code|code_verifier|state|csrf|password)=)(?!<redacted>)[^&\s"\\]+'),
    re.compile(rb'("(?:password|secret|accessKey|secretKey|sessionSecret|csrfToken|access_token|refresh_token|id_token|code_verifier|token)"\s*:\s*")(?!<redacted>)[^"]+(")'),
    re.compile(rb'(postgres://[^:/@\s]+:)(?!<redacted>)[^@\s]+(@)'),
    re.compile(rb'(?i)(RUSTFS_SECRET_KEY=|YAJI_S3_SECRET_KEY=|YAJI_SESSION_SECRET=|YAJI_DB_PASSWORD=|YAJI_DEV_PASSWORD=)(?!<redacted>)[^\s]+'),
    # Netscape cookie jar 行：domain \t flag \t path \t secure \t expiry \t name \t value
    re.compile(rb'(?m)^((?:#HttpOnly_)?[^\t#][^\t]*|#HttpOnly_[^\t]*)(?:\t[^\t]*){4}\t(yaji_(?:session|csrf))\t(?!<redacted>)[^\r\n]+'),
    re.compile(rb'(/api/transfers/downloads/)[A-Za-z0-9_-]{16,}'),
    re.compile(rb'(/pv/)[A-Za-z0-9_-]{16,}'),
    re.compile(rb'(/api/transfers/uploads/[^/\s"?]+\?token=)(?!<redacted>)[^\s"&]+'),
]
hits = 0
for dirpath, _dirs, files in os.walk(root):
    for name in files:
        if name.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
            continue
        path = os.path.join(dirpath, name)
        try:
            data = open(path, 'rb').read()
        except OSError:
            continue
        for pat in patterns:
            hits += len(pat.findall(data))
# 已知运行期 secret 原文
sf = os.environ.get("GA_SECRETS_FILE", "")
if sf and os.path.exists(sf):
    known = [line.strip() for line in open(sf, encoding='utf-8', errors='replace') if len(line.strip()) >= 8]
    for dirpath, _dirs, files in os.walk(root):
        for name in files:
            if name.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
                continue
            path = os.path.join(dirpath, name)
            try:
                data = open(path, 'rb').read()
            except OSError:
                continue
            for v in known:
                hits += data.count(v.encode())
print(hits)
PY
}

# 校验 checks.txt 完整性与必跑项；返回失败数（同时写 FAIL 行，计数一致）。
ga_validate_checks() {
  local pass_lines fail_lines skip_lines
  if [[ ! -s "$GA_CHECKS" ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  GATE-EMPTY-CHECKS  证据 checks.txt 为空（未执行任何断言即结束）\n' | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi
  # 先核对内部计数与文件行数；不一致说明有伪造/漏记，必须失败。
  pass_lines="$(grep -c '^PASS  ' "$GA_CHECKS" 2>/dev/null || true)"
  fail_lines="$(grep -c '^FAIL  ' "$GA_CHECKS" 2>/dev/null || true)"
  if [[ "${pass_lines:-0}" -ne "$GA_PASS" || "${fail_lines:-0}" -ne "$GA_FAIL" ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  GATE-COUNT-MISMATCH  断言行数与内部计数不一致（passLines=%s pass=%s failLines=%s fail=%s）\n' \
      "${pass_lines:-0}" "$GA_PASS" "${fail_lines:-0}" "$GA_FAIL" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi
  skip_lines="$(grep -cE '\[SKIP=FAIL\]|^SKIP  ' "$GA_CHECKS" 2>/dev/null || true)"
  if [[ "${skip_lines:-0}" -gt 0 ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  GATE-SKIP  checks 出现 SKIP（SKIP=FAIL）\n' | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi
  if [[ "$GA_PASS" -lt "$GA_MIN_CHECKS" ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  GATE-MIN-CHECKS  PASS=%s < 要求 %s（疑似提前退出/空跑）\n' "$GA_PASS" "$GA_MIN_CHECKS" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi
  local id
  for id in "${GA_REQUIRED_CHECKS[@]:-}"; do
    [[ -n "$id" ]] || continue
    if ! grep -qE "^PASS  ${id}  " "$GA_CHECKS" 2>/dev/null; then
      GA_FAIL=$((GA_FAIL + 1))
      printf 'FAIL  GATE-REQUIRED-MISSING  必跑断言未 PASS：%s\n' "$id" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
    fi
  done
  # 以 checks 文件为唯一事实源重算计数，保证 result 的 pass/fail 与 checks 行数一致。
  GA_PASS="$(grep -c '^PASS  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_PASS="${GA_PASS:-0}"
  GA_FAIL="$(grep -c '^FAIL  ' "$GA_CHECKS" 2>/dev/null || true)"; GA_FAIL="${GA_FAIL:-0}"
  return 0
}

# 校验 docker-smoke 内层日志：必须真实出现 40/0（容器栈）+ 53/0（完整 smoke）
# + “完整 yaji-smoke 通过”，且不得出现 SKIP/跳过。返回 0=严格通过。
ga_validate_docker_smoke_log() {
  python3 - "$1" <<'PY'
import re,sys
text=open(sys.argv[1],encoding="utf-8",errors="replace").read() if sys.argv[1] else ""
pairs=[(int(a),int(b)) for a,b in re.findall(r'结果：PASS\s*(\d+)\s*/\s*FAIL\s*(\d+)', text)]
if (40,0) not in pairs:
    print("missing 40/0 container result"); raise SystemExit(1)
if (53,0) not in pairs:
    print("missing 53/0 full smoke result（完整 yaji-smoke 未执行）"); raise SystemExit(1)
if '完整 yaji-smoke 通过' not in text:
    print("missing 完整 yaji-smoke 通过"); raise SystemExit(1)
if re.search(r'(?m)^SKIP|跳过|SKIP\s+完整', text):
    print("SKIP present"); raise SystemExit(1)
print("ok")
PY
}

# 执行子命令并做“严格通过”校验：真实 rc=0 + 日志非空 + summary 正则 + 禁止 SKIP。
# ga_run_strict <label> <logfile> <pass-regex> <min-pass-count> <cmd...>
ga_run_strict() {
  local label="$1" logfile="$2" pass_re="$3" min_pass="$4"; shift 4
  local rc
  ga_run_logged "$label" "$logfile" "$@"; rc=$?
  if [[ "$rc" -ne 0 ]]; then
    ga_check_fail "${label}-EXIT" "${label} 子命令真实退出码必须为 0" "rc=$rc"
    return 1
  fi
  if [[ ! -s "$logfile" ]]; then
    ga_check_fail "${label}-LOG" "${label} 日志为空" "log=$logfile"
    return 1
  fi
  if grep -qE 'SKIP|skip=' "$logfile" && ! grep -qE 'SKIP=0|skip=0|FAIL 0 / SKIP 0' "$logfile"; then
    ga_check_fail "${label}-SKIP" "${label} 日志出现 SKIP（SKIP 不算通过）"
    return 1
  fi
  local n
  n="$(grep -cE "$pass_re" "$logfile" || true)"
  if [[ "${n:-0}" -lt "$min_pass" ]]; then
    ga_check_fail "${label}-COUNT" "${label} 通过计数不足" "matched=$n expected>=$min_pass"
    return 1
  fi
  ga_check_pass "${label}-STRICT" "${label} 严格通过（rc=0，匹配 ${n} 行）"
  return 0
}

ga_gate_finish() {
  local rc="${1:-0}" status="${2:-}"
  [[ "$GA_GATE_DONE" == "1" ]] && return 0
  GA_GATE_DONE=1

  local pre_checks
  pre_checks="$(wc -l <"$GA_CHECKS" 2>/dev/null | tr -d ' ' || echo 0)"

  # 1) 脱敏前审计：原始凭据写入证据 = FAIL（先记录，再脱敏）。
  # secrets 临时文件必须放在证据目录之外，否则自身会被泄漏审计命中。
  local sf; sf="$(mktemp "${TMPDIR:-/tmp}/ga-secrets.XXXXXX")"
  chmod 600 "$sf" 2>/dev/null || true
  ga_secret_values >"$sf" 2>/dev/null || true
  GA_SECRETS_FILE="$sf" ga_audit_secrets >"$GA_GATE_DIR/.leak-pre.$$" 2>/dev/null || true
  GA_LEAK_PRE="$(tr -dc '0-9' <"$GA_GATE_DIR/.leak-pre.$$" 2>/dev/null)"; GA_LEAK_PRE="${GA_LEAK_PRE:-0}"
  rm -f "$GA_GATE_DIR/.leak-pre.$$"

  # 2) 脱敏所有证据文件（含 cookie jar/netscape 格式、header、query、JSON）。
  ga_redact_gate_dir

  # 3) 脱敏后复核：仍有已知 secret/凭据模式 = FAIL。
  GA_SECRETS_FILE="$sf" ga_audit_secrets >"$GA_GATE_DIR/.leak-post.$$" 2>/dev/null || true
  GA_LEAK_POST="$(tr -dc '0-9' <"$GA_GATE_DIR/.leak-post.$$" 2>/dev/null)"; GA_LEAK_POST="${GA_LEAK_POST:-0}"
  rm -f "$GA_GATE_DIR/.leak-post.$$" "$sf"

  if [[ "${GA_LEAK_POST:-0}" -gt 0 ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  SEC-EVIDENCE-LEAK  脱敏后证据仍含原始凭据模式（%s 处）\n' "$GA_LEAK_POST" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  elif [[ "${GA_LEAK_PRE:-0}" -gt 0 ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  SEC-EVIDENCE-RAW-CREDENTIAL  脱敏前证据含原始凭据模式（%s 处，已脱敏；禁止把原始 cookie/token 写入证据）\n' "$GA_LEAK_PRE" | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  else
    GA_PASS=$((GA_PASS + 1))
    printf 'PASS  SEC-EVIDENCE-REDACTION  证据脱敏后无原始凭据模式\n' | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi

  # 4) 空 checks 硬失败：未执行任何断言就结束，不允许 PASS。
  if [[ "${pre_checks:-0}" -eq 0 ]]; then
    GA_FAIL=$((GA_FAIL + 1))
    printf 'FAIL  GATE-EMPTY-CHECKS  结束前未执行任何断言（空 checks）\n' | tee -a "$GA_CHECKS" >>"$GA_GATE_DIR/run.log"
  fi

  # 5) 校验 checks 完整性/必跑项/计数一致（追加的 FAIL 也纳入计数）。
  ga_validate_checks

  # 5) 状态以 rc + 内部失败 + 校验失败综合；BLOCKED 优先。
  if [[ -z "$status" ]]; then
    if [[ "$GA_BLOCKED" == "1" ]]; then
      status="BLOCKED"
    elif [[ "$rc" -ne 0 || "$GA_FAIL" -gt 0 ]]; then
      status="FAIL"
    else
      status="PASS"
    fi
  fi
  if [[ "$status" == "PASS" && ( "$rc" -ne 0 || "$GA_FAIL" -gt 0 ) ]]; then status="FAIL"; fi

  # 6) 原子落结果：临时文件 + mv；任何中途失败不会留下“半 PASS”。
  local tmp="$GA_GATE_DIR/.result.$$"
  {
    echo "gate=$GA_GATE"
    echo "result=$status"
    echo "exitCode=$rc"
    echo "pass=$GA_PASS"
    echo "fail=$GA_FAIL"
    echo "skip=$GA_SKIP"
    echo "checksLines=$(wc -l <"$GA_CHECKS" 2>/dev/null | tr -d ' ')"
    echo "leakPre=$GA_LEAK_PRE"
    echo "leakPost=$GA_LEAK_POST"
    echo "requiredChecks=${#GA_REQUIRED_CHECKS[@]}"
    echo "minChecks=$GA_MIN_CHECKS"
    echo "finished=$(ga_now)"
    echo "evidence=$GA_GATE_DIR"
  } >"$tmp" && mv -f "$tmp" "$GA_GATE_DIR/result.txt" || { rm -f "$tmp"; printf 'FAIL 结果落盘失败\n' >&2; }
  {
    echo "gate=$GA_GATE"
    echo "status=$status"
    echo "exitCode=$rc"
    echo "pass=$GA_PASS"
    echo "fail=$GA_FAIL"
    echo "skip=$GA_SKIP"
    echo "checksLines=$(wc -l <"$GA_CHECKS" 2>/dev/null | tr -d ' ')"
    echo "leakPre=$GA_LEAK_PRE"
    echo "leakPost=$GA_LEAK_POST"
    echo "finished=$(ga_now)"
  } >>"$GA_GATE_DIR/metadata.txt"
  printf '| %s | %s | %s | %s | %s |\n' "$GA_GATE" "$status" "$rc" \
    "$(sed -n 's/^runId=//p' "$GA_GATE_DIR/command.txt" 2>/dev/null)" "$GA_GATE_DIR" >>"$GA_OUT/summary.md" 2>/dev/null || true
  printf '| %s | %s | %s | pass=%s fail=%s | %s |\n' "$GA_GATE" "$status" "$rc" "$GA_PASS" "$GA_FAIL" "$GA_GATE_DIR" >>"$GA_OUT/gate-index.md" 2>/dev/null || true
  ga_say "== RESULT $GA_GATE: $status (exit=$rc pass=$GA_PASS fail=$GA_FAIL skip=$GA_SKIP checks=$(wc -l <"$GA_CHECKS" | tr -d ' ') leak pre/post=$GA_LEAK_PRE/$GA_LEAK_POST) =="
}

# ---------------------------------------------------------------------------
# 证据脱敏/泄漏审计
# ---------------------------------------------------------------------------

# 已知 secret 值（来自当前 stack state）；用于证据泄漏审计 + 精确脱敏。
ga_secret_values() {
  [[ -n "$GA_STACK_STATE" && -f "$GA_STACK_STATE" ]] || return 0
  # shellcheck disable=SC1090
  (
    set +u
    source "$GA_STACK_STATE"
    printf '%s\n' "${GA_PG_PASSWORD:-}" "${GA_S3_SECRET_KEY:-}" "${GA_S3_ACCESS_KEY:-}" \
      "${GA_SESSION_SECRET:-}" "${GA_DEV_PASSWORD:-}" "${GA_MIRROR_ADMIN_TOKEN:-}"
  ) | awk 'length($0) >= 8'
}

ga_redact_file() {
  local file="$1"
  [[ -f "$file" ]] || return 0
  GA_SECRETS_FILE="${GA_SECRETS_FILE:-}" python3 - "$file" <<'PY'
import os, re, sys
p = sys.argv[1]
if p.endswith(('.png', '.jpg', '.jpeg', '.gif', '.zip', '.gz', '.tgz', '.bin')):
    raise SystemExit(0)
try:
    data = open(p, "r", encoding="utf-8", errors="replace").read()
except FileNotFoundError:
    raise SystemExit(0)
orig = data
secrets = []
sf = os.environ.get("GA_SECRETS_FILE", "")
if sf and os.path.exists(sf):
    for line in open(sf, encoding="utf-8", errors="replace"):
        for tok in line.strip().split("\t"):
            if len(tok) >= 8:
                secrets.append(tok)
secrets += [v for v in os.environ.get("GA_REDACT_VALUES", "").split("\n") if len(v) >= 8]
for s in secrets:
    data = data.replace(s, "<redacted>")
# Netscape cookie jar：仅保留 name，redact value（含 #HttpOnly_ 前缀行）。
def _cookie(m):
    return "\t".join(m.group(1).split("\t")[:6]) + "\t<redacted>"
data = re.sub(r'(?m)^((?:#HttpOnly_)?[^\t\r\n]*(?:\t[^\t\r\n]*){4}\t(?:yaji_(?:session|csrf)))\t[^\r\n]+', _cookie, data)
data = re.sub(r'(?i)(authorization:\s*bearer\s+)[A-Za-z0-9._~+/=-]{8,}', r'\1<redacted>', data)
data = re.sub(r'(?i)(x-csrf-token:\s*)[A-Za-z0-9._~+/=-]{8,}', r'\1<redacted>', data)
data = re.sub(r'(?i)(set-cookie:[^\r\n]*?(?:yaji_session|yaji_csrf)=)[^;\r\n]+', r'\1<redacted>', data)
data = re.sub(r'(yaji_session=)[^;,\s"\\]+', r'\1<redacted>', data)
data = re.sub(r'(yaji_csrf=)[^;,\s"\\]+', r'\1<redacted>', data)
data = re.sub(r'(postgres://[^:/@\s]+:)[^@\s]+(@)', r'\1<redacted>\2', data)
data = re.sub(r'(?i)([?&](?:token|ticket|sig|signature|download_token|access_token|refresh_token|id_token|code|code_verifier|state|csrf|password)=)[^&\s"\\]+', r'\1<redacted>', data)
data = re.sub(r'("(?:password|secret|accessKey|secretKey|sessionSecret|csrfToken|access_token|refresh_token|id_token|code_verifier|token)"\s*:\s*")[^"]+(")', r'\1<redacted>\2', data)
data = re.sub(r'(RUSTFS_SECRET_KEY=|YAJI_S3_SECRET_KEY=|YAJI_SESSION_SECRET=|YAJI_DB_PASSWORD=|YAJI_DEV_PASSWORD=)[^\s]+', r'\1<redacted>', data)
data = re.sub(r'(/api/transfers/downloads/)[A-Za-z0-9_-]{16,}', r'\1<redacted>', data)
data = re.sub(r'(/pv/)[A-Za-z0-9_-]{16,}', r'\1<redacted>', data)
data = re.sub(r'(/api/transfers/uploads/[^/\s"?]+\?token=)[^\s"&]+', r'\1<redacted>', data)
if data != orig:
    open(p, "w", encoding="utf-8").write(data)
PY
}

ga_redact_gate_dir() {
  [[ -d "$GA_GATE_DIR" ]] || return 0
  # secrets 临时文件必须放在证据目录之外，否则自身会被泄漏审计命中。
  local sf; sf="$(mktemp "${TMPDIR:-/tmp}/ga-secrets.XXXXXX")"
  chmod 600 "$sf" 2>/dev/null || true
  ga_secret_values >"$sf" 2>/dev/null || true
  local f
  while IFS= read -r -d "" f; do
    GA_SECRETS_FILE="$sf" ga_redact_file "$f"
  done < <(find "$GA_GATE_DIR" -type f ! -name "*.png" ! -name "*.jpg" ! -name "*.jpeg" ! -name "*.gif" ! -name "*.zip" ! -name "*.gz" ! -name "*.tgz" ! -name "*.bin" -print0 2>/dev/null)
  rm -f "$sf"
}

# 证据泄漏审计：已知 secret 出现在证据目录即 FAIL（先扫描再脱敏）。
ga_secret_leak_audit() {
  [[ -d "$GA_GATE_DIR" ]] || return 0
  local tmp leaks=0 v
  tmp="$(mktemp)"
  ga_secret_values >"$tmp"
  while IFS= read -r v; do
    [[ -n "$v" ]] || continue
    if grep -rqF -- "$v" "$GA_GATE_DIR" 2>/dev/null; then
      leaks=$((leaks + 1))
    fi
  done <"$tmp"
  rm -f "$tmp"
  if [[ "$leaks" -gt 0 ]]; then
    ga_check_fail "SEC-LEAK" "证据目录出现运行时 secret（已脱敏，计数 ${leaks}）"
  else
    ga_check_pass "SEC-LEAK" "证据目录无运行时 secret 泄漏"
  fi
}

# ---------------------------------------------------------------------------
# 隔离栈：独立 compose project + 随机端口/卷/库/桶 + 本地 yajid（当前工作树）
# ---------------------------------------------------------------------------

ga_stack_up() {
  local role="${1:-qa}"
  local tag; tag="$(ga_random_hex)"
  local project="yaji-p4-${role}-${tag}"
  local inst="yaji-p4-${role}-${tag}"
  local stack_dir="$GA_RUNTIME_ROOT/stack-$project"
  local p
  for p in "${GA_FORBIDDEN_PROJECTS[@]}"; do
    [[ "$project" == "$p" ]] && ga_die "拒绝在共享 project $p 上启动隔离栈"
  done
  command -v docker >/dev/null 2>&1 || ga_die "缺少 docker"
  docker info >/dev/null 2>&1 || ga_die "docker daemon 不可用"
  command -v go >/dev/null 2>&1 || ga_die "缺少 go（需要构建当前工作树 yajid）"
  command -v python3 >/dev/null 2>&1 || ga_die "缺少 python3"
  [[ "${GA_ALLOW_SHARED_PROJECT:-0}" == "1" ]] && ga_die "--allow-shared 已移除：GA 框架禁止共享 project"

  mkdir -p "$stack_dir/bin" || ga_die "无法创建运行目录 $stack_dir"
  chmod 700 "$stack_dir"
  local pg_pass s3_ak s3_sk sess devpass db_name bucket
  pg_pass="$(ga_random_secret)"
  s3_ak="p4${tag}"
  s3_sk="$(ga_random_secret)"
  sess="$(ga_random_secret)"
  devpass="$(ga_random_secret)"
  db_name="yaji_p4_${role//[^a-z0-9]/_}_${tag}"
  bucket="yaji-p4-${role//[^a-z0-9]/}-${tag}"

  local envf="$stack_dir/compose.env"
  {
    echo "GA_PROJECT=$project"
    echo "GA_PG_PASSWORD=$pg_pass"
    echo "GA_DB_NAME=$db_name"
    echo "GA_S3_ACCESS_KEY=$s3_ak"
    echo "GA_S3_SECRET_KEY=$s3_sk"
  } >"$envf"
  chmod 600 "$envf"

  cat >"$stack_dir/compose.yml" <<'YAML'
services:
  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: yaji
      POSTGRES_PASSWORD: "${GA_PG_PASSWORD}"
      POSTGRES_DB: "${GA_DB_NAME}"
    ports:
      - "127.0.0.1::5432"
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U yaji -d ${GA_DB_NAME}"]
      interval: 2s
      timeout: 3s
      retries: 90
    command: ["postgres", "-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"]
  rustfs:
    image: rustfs/rustfs:1.0.7
    environment:
      RUSTFS_ACCESS_KEY: "${GA_S3_ACCESS_KEY}"
      RUSTFS_SECRET_KEY: "${GA_S3_SECRET_KEY}"
      RUSTFS_VOLUMES: /data
      RUSTFS_ADDRESS: 0.0.0.0:9000
      RUSTFS_CONSOLE_ENABLE: "false"
    ports:
      - "127.0.0.1::9000"
    volumes:
      - rustfsdata:/data
volumes:
  pgdata:
  rustfsdata:
YAML

  GA_STACK_STATE="$stack_dir/state.env"
  {
    echo "GA_PROJECT=$project"
    echo "GA_STACK_DIR=$stack_dir"
    echo "GA_COMPOSE_FILE=$stack_dir/compose.yml"
    echo "GA_COMPOSE_ENV=$envf"
    echo "GA_YAJID_PID="
    echo "GA_YAJID_LOG=$stack_dir/yajid.log"
  } >"$GA_STACK_STATE"
  chmod 600 "$GA_STACK_STATE"
  GA_STACK_RUNNING=1

  local dlog="$stack_dir/compose-up.log"
  ga_say "启动隔离 compose project=${project}（PG/RustFS 随机端口）"
  docker compose --env-file "$envf" -p "$project" -f "$stack_dir/compose.yml" \
    up -d --wait --wait-timeout 240 >"$dlog" 2>&1
  local rc=$?
  if [[ $rc -ne 0 ]]; then
    cat "$dlog" >>"$GA_GATE_DIR/run.log" 2>/dev/null || true
    ga_check_fail "ISO-STACK-UP" "隔离 compose project 启动失败（rc=${rc}）" "log=$dlog"
    return 2
  fi
  local pg_port s3_port
  pg_port="$(docker port "${project}-postgres-1" 5432/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  s3_port="$(docker port "${project}-rustfs-1" 9000/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
  [[ -n "$pg_port" && -n "$s3_port" ]] || { ga_check_fail "ISO-STACK-PORTS" "未解析到隔离端口"; return 2; }
  local port
  for port in "$pg_port" "$s3_port"; do
    for p in "${GA_FORBIDDEN_PORTS[@]}"; do
      [[ "$port" == "$p" ]] && { ga_check_fail "ISO-STACK-PORT-SAFETY" "隔离端口与共享端口冲突：$port"; return 2; }
    done
  done

  local pg_url="postgres://yaji:${pg_pass}@127.0.0.1:${pg_port}/${db_name}?sslmode=disable"
  local s3_url="http://127.0.0.1:${s3_port}"
  # 空库证据：app 启动前 public schema 表数必须为 0。
  local i tables=""
  for i in $(seq 1 60); do
    tables="$(docker compose --env-file "$envf" -p "$project" -f "$stack_dir/compose.yml" \
      exec -T postgres psql -U yaji -d "$db_name" -tAc \
      "select count(*) from information_schema.tables where table_schema='public'" 2>/dev/null | tr -d '[:space:]')"
    [[ "$tables" == "0" ]] && break
    sleep 1
  done
  [[ "$tables" == "0" ]] || { ga_check_fail "ISO-STACK-EMPTY" "隔离库非空（public tables=${tables}）"; return 2; }

  # RustFS 就绪
  local code=""
  for i in $(seq 1 60); do
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "$s3_url/" 2>/dev/null || true)"
    [[ -n "$code" && "$code" != "000" ]] && break
    sleep 1
  done
  [[ -n "$code" && "$code" != "000" ]] || { ga_check_fail "ISO-STACK-S3" "RustFS 未就绪"; return 2; }

  # 构建当前工作树二进制（构建失败 = 实现不可验收，明确 FAIL/BLOCKED）。
  ga_say "构建当前工作树命令（yajid/analytics/admin/smoke/mirror）…"
  (cd "$GA_ROOT/backend" && go build -o "$stack_dir/bin/" ./cmd/yajid ./cmd/yaji-analytics ./cmd/yaji-admin ./cmd/yaji-smoke ./cmd/yaji-mirror) \
    >"$stack_dir/build.log" 2>&1
  rc=$?
  if [[ $rc -ne 0 ]]; then
    cat "$stack_dir/build.log" >>"$GA_GATE_DIR/run.log" 2>/dev/null || true
    ga_check_fail "ISO-STACK-BUILD" "当前工作树 go build 失败（rc=${rc}）" "log=$stack_dir/build.log"
    return 3
  fi

  local app_port; app_port="$(ga_free_port)"
  local preview_port; preview_port="$(ga_free_port)"
  [[ "$app_port" != "$preview_port" ]] || preview_port="$(ga_free_port)"
  # 默认 canonical origin 仍是宿主机调试直连地址；TLS 隔离验收可通过
  # GA_STACK_PUBLIC_ORIGIN 把 canonical origin 指向受控 TLS 入口（默认行为不变）。
  local public_origin="${GA_STACK_PUBLIC_ORIGIN:-http://127.0.0.1:$app_port}"
  public_origin="${public_origin%/}"
  local web_dist=""
  [[ -f "$GA_ROOT/web/dist/index.html" ]] && web_dist="$GA_ROOT/web/dist"
  local jlog="$stack_dir/yajid.log"
  ga_say "启动隔离 yajid（app=127.0.0.1:$app_port preview=127.0.0.1:$preview_port publicOrigin=$public_origin instance=${inst}）"
  env YAJI_ADDR="127.0.0.1:$app_port" \
      YAJI_PREVIEW_ADDR="127.0.0.1:$preview_port" \
      YAJI_PUBLIC_ORIGIN="$public_origin" \
      YAJI_PREVIEW_BASE_URL="http://127.0.0.1:$preview_port" \
      YAJI_DATABASE_URL="$pg_url" \
      YAJI_S3_ENDPOINT="$s3_url" YAJI_S3_ACCESS_KEY="$s3_ak" YAJI_S3_SECRET_KEY="$s3_sk" \
      YAJI_S3_BUCKET="$bucket" YAJI_S3_REGION="us-east-1" \
      YAJI_SESSION_SECRET="$sess" YAJI_INSTANCE_ID="$inst" \
      YAJI_MODE=intranet YAJI_PUBLISH_REVIEW="${GA_STACK_PUBLISH_REVIEW:-auto}" YAJI_TAKEDOWN_PUBLIC_STATUS=410 \
      YAJI_DEV_SEED=1 YAJI_DEV_PASSWORD="$devpass" \
      YAJI_ANALYTICS_ENABLED=true \
      YAJI_RATE_LIMIT_ENABLED=true \
      YAJI_UPLOAD_PUT_GRANT_ENABLED="${YAJI_UPLOAD_PUT_GRANT_ENABLED:-false}" \
      YAJI_UPLOAD_GRANT_TTL="${YAJI_UPLOAD_GRANT_TTL:-5m}" \
      YAJI_UPLOAD_STATE_TTL="${YAJI_UPLOAD_STATE_TTL:-24h}" \
      YAJI_UPLOAD_COMPLETION_LEASE="${YAJI_UPLOAD_COMPLETION_LEASE:-2m}" \
      YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER="${YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER:-268435456}" \
      YAJI_MCP_ALLOWED_ORIGINS="${YAJI_MCP_ALLOWED_ORIGINS:-}" \
      ${web_dist:+YAJI_WEB_DIST="$web_dist"} \
      "$stack_dir/bin/yajid" >"$jlog" 2>&1 &
  local pid=$!
  local ready=0
  for i in $(seq 1 240); do
    if [[ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:$app_port/healthz" 2>/dev/null || true)" == "200" ]]; then ready=1; break; fi
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 0.5
  done
  if [[ "$ready" != "1" ]]; then
    tail -60 "$jlog" >>"$GA_GATE_DIR/run.log" 2>/dev/null || true
    cp -f "$jlog" "$GA_GATE_DIR/logs/yajid-startup-failure.log" 2>/dev/null || true
    ga_check_fail "ISO-STACK-APP" "隔离 yajid 未就绪/提前退出" "log=$jlog"
    return 3
  fi

  # 实例 ID 校验（防止指向别的实例）。
  local session_file="$stack_dir/session.json"
  curl -sS --max-time 10 -o "$session_file" "http://127.0.0.1:$app_port/api/auth/session" 2>/dev/null || true
  local got_inst
  got_inst="$(python3 - "$session_file" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1],encoding="utf-8"))
    print((d.get("instance") or {}).get("id") or "")
except Exception:
    print("")
PY
)"
  [[ "$got_inst" == "$inst" ]] || { ga_check_fail "ISO-STACK-INSTANCE" "实例 ID 不匹配（got=${got_inst:-none} want=${inst}）"; return 2; }

  # 迁移头/seed 计数
  local psql_cmd=(docker compose --env-file "$envf" -p "$project" -f "$stack_dir/compose.yml" exec -T postgres psql -U yaji -d "$db_name" -tAc)
  local head count head_name users works
  head="$("${psql_cmd[@]}" "select max(version) from schema_migrations" 2>/dev/null | tr -d '[:space:]')"
  count="$("${psql_cmd[@]}" "select count(*) from schema_migrations" 2>/dev/null | tr -d '[:space:]')"
  head_name="$("${psql_cmd[@]}" "select name from schema_migrations order by version desc limit 1" 2>/dev/null | tr -d '[:space:]')"
  users="$("${psql_cmd[@]}" "select count(*) from users" 2>/dev/null | tr -d '[:space:]')"
  works="$("${psql_cmd[@]}" "select count(*) from works" 2>/dev/null | tr -d '[:space:]')"

  {
    echo "GA_STACK_RUNNING=1"
    echo "GA_PROJECT=$project"
    echo "GA_STACK_DIR=$stack_dir"
    echo "GA_APP_PORT=$app_port"
    echo "GA_PREVIEW_PORT=$preview_port"
    echo "GA_BASE_URL=http://127.0.0.1:$app_port"
    echo "GA_PUBLIC_ORIGIN=$public_origin"
    echo "GA_PREVIEW_BASE_URL=http://127.0.0.1:$preview_port"
    echo "GA_INSTANCE_ID=$inst"
    echo "GA_DATABASE_URL=$pg_url"
    echo "GA_S3_ENDPOINT=$s3_url"
    echo "GA_S3_BUCKET=$bucket"
    echo "GA_S3_ACCESS_KEY=$s3_ak"
    echo "GA_S3_SECRET_KEY=$s3_sk"
    echo "GA_SESSION_SECRET=$sess"
    echo "GA_DEV_PASSWORD=$devpass"
    echo "GA_PG_CONTAINER=${project}-postgres-1"
    echo "GA_S3_CONTAINER=${project}-rustfs-1"
    echo "GA_COMPOSE_FILE=$stack_dir/compose.yml"
    echo "GA_COMPOSE_ENV=$envf"
    echo "GA_YAJID_PID=$pid"
    echo "GA_YAJID_LOG=$jlog"
    echo "GA_PRE_MIGRATION_TABLES=0"
    echo "GA_MIGRATION_HEAD=$head"
    echo "GA_MIGRATION_COUNT=$count"
    echo "GA_MIGRATION_HEAD_NAME=$head_name"
    echo "GA_SEED_USERS=$users"
    echo "GA_SEED_WORKS=$works"
    echo "GA_WEB_DIST=$web_dist"
    echo "GA_BIN_DIR=$stack_dir/bin"
  } >"$GA_STACK_STATE"
  chmod 600 "$GA_STACK_STATE"

  {
    echo "isolation=independent-compose-project"
    echo "project=$project"
    echo "network=${project}_default"
    echo "pgContainer=${project}-postgres-1"
    echo "rustfsContainer=${project}-rustfs-1"
    echo "pgPort=$pg_port"
    echo "s3Port=$s3_port"
    echo "appPort=$app_port"
    echo "previewPort=$preview_port"
    echo "dbName=$db_name"
    echo "bucket=$bucket"
    echo "instanceId=$inst"
    echo "preMigrationPublicTables=$tables"
    echo "migrationHead=$head ($head_name)"
    echo "migrationCount=$count"
    echo "seedUsers=$users"
    echo "seedWorks=$works"
    echo "webDist=$web_dist"
    echo "yajidLog=$jlog"
  } >>"$GA_GATE_DIR/metadata.txt"

  ga_check_pass "ISO-STACK-UP" "独立 compose project 就绪（${project}，PG:$pg_port S3:$s3_port app:${app_port}）"
  ga_check_pass "ISO-STACK-EMPTY-DB" "安装前空库（public tables=0）"
  ga_check_pass "ISO-STACK-INSTANCE" "实例 ID 校验通过（${inst}）"
  ga_check_pass "ISO-STACK-SEED" "启动迁移+seed 完成（head=$head users=$users works=${works}）"
  return 0
}

ga_stack_down() {
  [[ "$GA_STACK_RUNNING" == "1" ]] || return 0
  [[ -n "$GA_STACK_STATE" && -f "$GA_STACK_STATE" ]] || return 0
  local pid log compose_file compose_env project stack_dir
  pid="$(sed -n 's/^GA_YAJID_PID=//p' "$GA_STACK_STATE")"
  log="$(sed -n 's/^GA_YAJID_LOG=//p' "$GA_STACK_STATE")"
  compose_file="$(sed -n 's/^GA_COMPOSE_FILE=//p' "$GA_STACK_STATE")"
  compose_env="$(sed -n 's/^GA_COMPOSE_ENV=//p' "$GA_STACK_STATE")"
  project="$(sed -n 's/^GA_PROJECT=//p' "$GA_STACK_STATE")"
  stack_dir="$(sed -n 's/^GA_STACK_DIR=//p' "$GA_STACK_STATE")"
  local failed=0
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 40); do kill -0 "$pid" 2>/dev/null || break; sleep 0.25; done
    kill -9 "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  if [[ -n "$log" && -f "$log" && -n "$GA_GATE_DIR" && -d "$GA_GATE_DIR" ]]; then
    cp -f "$log" "$GA_GATE_DIR/logs/yajid.log" 2>/dev/null || failed=$((failed + 1))
  fi
  if [[ -n "$compose_file" && -n "$compose_env" && -n "$project" ]]; then
    if [[ -n "$GA_GATE_DIR" && -d "$GA_GATE_DIR" ]]; then
      docker compose --env-file "$compose_env" -p "$project" -f "$compose_file" logs >"$GA_GATE_DIR/logs/docker-compose.log" 2>&1 || true
    fi
    docker compose --env-file "$compose_env" -p "$project" -f "$compose_file" down -v --remove-orphans >/dev/null 2>&1 || failed=$((failed + 1))
  fi
  local residue
  residue="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c "^${project}-" || true)"
  [[ "$residue" == "0" ]] || failed=$((failed + 1))
  residue="$(docker volume ls --format '{{.Name}}' 2>/dev/null | grep -c "${project}_" || true)"
  [[ "$residue" == "0" ]] || failed=$((failed + 1))
  if docker network inspect "${project}_default" >/dev/null 2>&1; then failed=$((failed + 1)); fi
  if [[ "${GA_STACK_KEEP:-0}" == "1" ]]; then
    ga_say "GA_STACK_KEEP=1：保留运行目录 $stack_dir"
  else
    rm -rf "$stack_dir"
  fi
  GA_STACK_RUNNING=0
  if [[ "$failed" -gt 0 ]]; then
    [[ -n "$GA_GATE_DIR" ]] && ga_check_fail "ISO-STACK-CLEANUP" "隔离栈清理失败（残留计数 ${failed}）"
    return 1
  fi
  [[ -n "$GA_GATE_DIR" ]] && ga_check_pass "ISO-STACK-CLEANUP" "隔离栈清理完成（container/volume/network 无残留）"
  return 0
}

# 在隔离 PG 上执行只读 SQL（证据可记录；不打印连接串/密码）。
ga_psql() {
  [[ -f "$GA_STACK_STATE" ]] || ga_die "隔离栈 state 不存在"
  local compose_file compose_env project
  compose_file="$(sed -n 's/^GA_COMPOSE_FILE=//p' "$GA_STACK_STATE")"
  compose_env="$(sed -n 's/^GA_COMPOSE_ENV=//p' "$GA_STACK_STATE")"
  project="$(sed -n 's/^GA_PROJECT=//p' "$GA_STACK_STATE")"
  local db_name
  db_name="$(sed -n 's/^GA_DATABASE_URL=//p' "$GA_STACK_STATE" | sed 's/.*\///; s/?.*//')"
  docker compose --env-file "$compose_env" -p "$project" -f "$compose_file" \
    exec -T postgres psql -U yaji -d "$db_name" -tAc "$1" 2>/dev/null | tr -d '[:space:]'
}

# 在隔离栈上执行命令：source state 后把常用 env 导出，执行 "$@"。
ga_with_stack_env() {
  [[ -f "$GA_STACK_STATE" ]] || ga_die "隔离栈 state 不存在"
  (
    set +u
    # shellcheck disable=SC1090
    source "$GA_STACK_STATE"
    export YAJI_E2E_BASE_URL="$GA_BASE_URL"
    export YAJI_E2E_EXPECT_INSTANCE_ID="$GA_INSTANCE_ID"
    export YAJI_E2E_ALLOWED_ORIGINS="$GA_BASE_URL"
    export YAJI_PREVIEW_BASE_URL="$GA_PREVIEW_BASE_URL"
    export YAJI_DEV_PASSWORD="$GA_DEV_PASSWORD"
    export YAJI_DATABASE_URL="$GA_DATABASE_URL"
    export DATABASE_URL="$GA_DATABASE_URL"
    export YAJI_TEST_DATABASE_URL="$GA_DATABASE_URL"
    export YAJI_S3_ENDPOINT="$GA_S3_ENDPOINT"
    export YAJI_S3_BUCKET="$GA_S3_BUCKET"
    export YAJI_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY"
    export YAJI_S3_SECRET_KEY="$GA_S3_SECRET_KEY"
    export YAJI_INSTANCE_ID="$GA_INSTANCE_ID"
    export YAJI_BASE_URL="$GA_BASE_URL"
    export YAJI_SMOKE_BASE_URL="$GA_BASE_URL"
    export YAJI_SMOKE_PREVIEW_URL="$GA_PREVIEW_BASE_URL"
    export YAJI_SMOKE_EXPECT_INSTANCE_ID="$GA_INSTANCE_ID"
    export YAJI_SMOKE_ALLOWED_ORIGINS="$GA_BASE_URL"
    export GA_BASE_URL GA_PREVIEW_BASE_URL GA_DATABASE_URL GA_S3_ENDPOINT GA_S3_BUCKET
    export GA_S3_ACCESS_KEY GA_S3_SECRET_KEY GA_INSTANCE_ID GA_DEV_PASSWORD GA_MIGRATION_HEAD
    cd "$GA_ROOT" || exit 2
    "$@"
  )
}

# 兼容旧脚本使用的 GET only：返回 JSON 文件路径 + 打印 http code。
ga_setup_trap() {
  trap 'ga_on_exit' EXIT
}

ga_on_exit() {
  local rc=$?
  trap - EXIT
  if [[ "$GA_STACK_RUNNING" == "1" ]]; then
    ga_stack_down || true
  fi
  local d
  for d in "${GA_TMP_DIRS[@]:-}"; do [[ -n "$d" ]] && rm -rf "$d"; done
  if [[ "$GA_GATE_DONE" != "1" ]]; then
    ga_gate_finish "$rc" "${GA_ABORT_STATUS:-}"
  fi
  exit "$rc"
}
