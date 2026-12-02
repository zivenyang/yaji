#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 安全负控与基线检查（静态 + 真实隔离栈 HTTP/MCP 负控）。
#
# 覆盖：
#   - 静态：0001–0015 迁移不得被重写；release 模板无弱默认值/必需秘密；
#     仓库私钥/云密钥模式扫描；依赖漏洞扫描工具可用性；ZIP/zip-bomb 边界单测。
#   - 配置启动负控：缺 DB、弱 session secret、public+HTTP+非 Secure Cookie 必须拒绝。
#   - 会话/头：HttpOnly/SameSite、CSRF 缺失/错误、CSP/nosniff/Referrer-Policy。
#   - HTTP 权限矩阵：匿名 401/403、私有 404、下架 410/404、版本隔离、票据兑换/篡改/
#     下架撤销、管理员不得改作者内容、旧路由 404、旧字段零出现、Registry 缓存/摘要。
#   - 滥用：上传超限/非法分片、git-import SSRF（云元数据/file://）、登录限流 429。
#   - MCP：OAuth PKCE、tools/list 无旧 feedback 工具、read-only scope 越权拒绝。
#   - 证据：运行日志 secret 泄漏审计（先审计再脱敏）。
#
# 用法：bash scripts/ga-security.sh [--run-id ID] [--role security]
# 退出码：0 全部通过；1 有 FAIL；2 前置/隔离拒绝；3 BLOCKED（当前代码构建失败）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

ROLE="security"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    --role) ROLE="$2"; shift 2 ;;
    -h|--help) sed -n '2,26p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "security" "ga-security.sh"
ga_setup_trap
ga_require SEC-MIGRATIONS-FROZEN
ga_require SEC-DEPSCAN-GO
ga_require SEC-DEPSCAN-PNPM
ga_require SEC-CONFIG-NO-DB
ga_require SEC-CONFIG-SHORT-SESSION
ga_require SEC-CONFIG-PUBLIC-INSECURE
ga_require SEC-HTTP-EXIT
ga_require SEC-HTTP-COUNT
ga_require SEC-CSRF-MISSING
ga_require SEC-PRIVATE-ANON
ga_require SEC-TAKEDOWN-ANON
ga_require SEC-TAKEDOWN-REGISTRY
ga_require SEC-QUARANTINE-ADMIN
ga_require SEC-PREVIEW-TICKET
ga_require SEC-DOWNLOAD-TICKET
ga_require SEC-MCP-SCOPE
ga_require SEC-MCP-OLD-TOOLS
ga_require SEC-RATE-LOGIN
ga_require SEC-S3-PRIVATE
ga_require SEC-LOG-REDACTION
ga_require ISO-STACK-CLEANUP
ga_require_min_checks 95

# ---------------------------------------------------------------------------
# 1) 静态检查（不依赖栈）
# ---------------------------------------------------------------------------
ga_say "== 静态安全基线 =="

# 1.1 迁移历史不可重写（0001–0015 只读；P4 新迁移从 0016 起）。
mig_changed="$( { git diff --name-status main -- backend/migrations 2>/dev/null || true; } \
  | awk '$1 != "A" {print $2}' | grep -E '/00(0[1-9]|1[0-5])_' || true)"
if [[ -z "$mig_changed" ]]; then
  ga_check_pass "SEC-MIGRATIONS-FROZEN" "0001–0015 迁移未被修改/删除（新迁移只增）"
else
  ga_check_fail "SEC-MIGRATIONS-FROZEN" "0001–0015 迁移被重写" "$(echo "$mig_changed" | tr '\n' ' ')"
fi
new_migrations="$(git ls-files --others --exclude-standard backend/migrations 2>/dev/null | grep -E '/[0-9]{4}_.+\.sql$' || true)"
if [[ -z "$new_migrations" ]] || printf '%s' "$new_migrations" | grep -qE '/00(1[6-9]|[2-9][0-9])_'; then
  ga_check_pass "SEC-MIGRATION-NEW-FROM-0016" "新增迁移版本号 >= 0016（$(printf '%s' "$new_migrations" | tr '\n' ' ')）"
else
  ga_check_fail "SEC-MIGRATION-NEW-FROM-0016" "新增迁移版本号不在 0016+"
fi

# 1.2 release 模板无弱默认值 + 必需秘密 fail-closed。
if [[ -f deploy/release/docker-compose.yml ]]; then
  if grep -qE '\$\{YAJI_(DB_PASSWORD|S3_ACCESS_KEY|S3_SECRET_KEY|SESSION_SECRET|DEV_PASSWORD|LDAP_BIND_PASSWORD|MIRROR_ADMIN_TOKEN):-[^}]+\}' deploy/release/docker-compose.yml; then
    weak="$(grep -nE '\$\{YAJI_(DB_PASSWORD|S3_ACCESS_KEY|S3_SECRET_KEY|SESSION_SECRET|DEV_PASSWORD|LDAP_BIND_PASSWORD|MIRROR_ADMIN_TOKEN):-[^}]+\}' deploy/release/docker-compose.yml | head -5 | tr '\n' ' ')"
    ga_check_fail "SEC-RELEASE-NO-WEAK-DEFAULT" "release compose 的秘密项仍含弱默认值" "$weak"
  else
    ga_check_pass "SEC-RELEASE-NO-WEAK-DEFAULT" "release compose 无弱默认值（必需值 fail-closed）"
  fi
  ga_check_contains "SEC-RELEASE-REQUIRED-SECRETS" "release compose 对 DB/S3/SESSION 秘密使用 :? 强校验" deploy/release/docker-compose.yml '\$\{YAJI_(DB_PASSWORD|S3_SECRET_KEY|SESSION_SECRET):\?'
else
  ga_check_fail "SEC-RELEASE-COMPOSE" "缺少 deploy/release/docker-compose.yml"
fi
if [[ -f deploy/release/yaji.env.example ]]; then
  if grep -qE '^(YAJI_(DB_PASSWORD|S3_ACCESS_KEY|S3_SECRET_KEY|SESSION_SECRET))=(CHANGE_ME[^ ]*)$' deploy/release/yaji.env.example; then
    ga_check_pass "SEC-RELEASE-ENV-PLACEHOLDER" "release env 模板秘密均为 CHANGE_ME 占位"
  else
    ga_check_fail "SEC-RELEASE-ENV-PLACEHOLDER" "release env 模板秘密不是 CHANGE_ME 占位（可能有真实值）"
  fi
  ga_check_contains "SEC-RELEASE-INSTALL-REJECTS-CHANGE_ME" "install.sh 拒绝 CHANGE_ME 占位" deploy/release/install.sh 'CHANGE_ME'
else
  ga_check_fail "SEC-RELEASE-ENV" "缺少 deploy/release/yaji.env.example"
fi

# 1.3 仓库私钥/云凭据模式扫描（排除历史证据/示例/迁移夹具）。
secret_hits="$(
  git grep -nEI 'BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{30,}|xox[baprs]-[A-Za-z0-9-]{10,}' \
    -- . ':(exclude)docs/verification/**' ':(exclude)docs/legacy/**' ':(exclude)docs/review/**' \
       ':(exclude)*.example' ':(exclude)backend/testdata/**' ':(exclude)web/node_modules/**' \
       ':(exclude)*_test.go' ':(exclude)backend/internal/secretscan/**' ':(exclude)backend/vendor/**' 2>/dev/null || true
)"
if [[ -z "$secret_hits" ]]; then
  ga_check_pass "SEC-REPO-SECRET-SCAN" "仓库无匹配的私钥/云凭据模式"
else
  ga_check_fail "SEC-REPO-SECRET-SCAN" "仓库检出疑似私钥/云凭据" "$(printf '%s' "$secret_hits" | head -5 | tr '\n' ' ')"
fi

# 1.4 依赖漏洞扫描（Go govulncheck + pnpm audit；工具缺失/扫描失败即 FAIL，不假装通过）。
GOVULNCHECK_BIN="${GOVULNCHECK_BIN:-}"
if [[ -z "$GOVULNCHECK_BIN" ]]; then
  for cand in "$(command -v govulncheck 2>/dev/null || true)" /tmp/p4-bin/govulncheck; do
    [[ -n "$cand" && -x "$cand" ]] && { GOVULNCHECK_BIN="$cand"; break; }
  done
fi
if [[ -n "$GOVULNCHECK_BIN" && -x "$GOVULNCHECK_BIN" ]]; then
  GA_GO_TOOLCHAIN="${GA_GO_TOOLCHAIN:-/tmp/go1.27.4/bin}"
  if ga_run_logged "govulncheck" "$GA_GATE_DIR/logs/govulncheck.log" \
       bash -c "cd backend && PATH='$GA_GO_TOOLCHAIN':\$PATH '$GOVULNCHECK_BIN' ./..."; then
    if grep -qE "No vulnerabilities found|affected by 0 vulnerabilities" "$GA_GATE_DIR/logs/govulncheck.log"; then
      ga_check_pass "SEC-DEPSCAN-GO" "govulncheck：代码可达漏洞 0（$(grep -m1 'affected by' "$GA_GATE_DIR/logs/govulncheck.log" || echo 'No vulnerabilities found')）"
    else
      ga_check_fail "SEC-DEPSCAN-GO" "govulncheck 有可达漏洞（见 logs/govulncheck.log）"
    fi
  else
    ga_check_fail "SEC-DEPSCAN-GO" "govulncheck 执行失败（见 logs/govulncheck.log）"
  fi
else
  ga_check_fail "SEC-DEPSCAN-TOOL" "govulncheck 不可用，Go 依赖漏洞扫描 BLOCKED（环境限制）"
fi
if command -v pnpm >/dev/null 2>&1; then
  if ga_run_logged "pnpm-audit" "$GA_GATE_DIR/logs/pnpm-audit.log" bash -c 'cd web && pnpm audit --prod'; then
    ga_check_pass "SEC-DEPSCAN-PNPM" "pnpm audit --prod：0 已知漏洞"
  else
    ga_check_fail "SEC-DEPSCAN-PNPM" "pnpm audit --prod 失败或有漏洞（见 logs/pnpm-audit.log）"
  fi
else
  ga_check_fail "SEC-DEPSCAN-PNPM" "缺少 pnpm，前端依赖扫描 BLOCKED"
fi

# 1.5 ZIP/zip-bomb 边界单测（真实执行，不是 SKIP）。
if ga_run_logged "zip-boundary-tests" "$GA_GATE_DIR/logs/zipboundary.log" \
     bash -c 'cd backend && go test ./internal/artifacts -run "TestZipSecurity|TestAnalyze12Point5MiBZip|TestBuildZipDeterministic|TestAnalyzeLimits" -count=1 -v'; then
  ga_check_pass "SEC-ZIP-BOUNDARY" "ZIP 路径穿越/超限/12.5MiB zip bomb 单测通过"
else
  ga_check_fail "SEC-ZIP-BOUNDARY" "ZIP 安全边界单测失败（见 logs/zipboundary.log）"
fi

# ---------------------------------------------------------------------------
# 2) 隔离栈
# ---------------------------------------------------------------------------
ga_stack_up "$ROLE" || { rc=$?; ga_gate_finish "$rc" "BLOCKED"; exit "$rc"; }

BIN_DIR="$(sed -n 's/^GA_BIN_DIR=//p' "$GA_STACK_STATE")"
BASE_URL="$(sed -n 's/^GA_BASE_URL=//p' "$GA_STACK_STATE")"
# 导出给 Python 检查（state 中的 secret 只进进程环境，不落证据）。
# shellcheck disable=SC1090
(
  set +u
  # shellcheck disable=SC1090
  source "$GA_STACK_STATE"
  export GA_BASE_URL GA_PREVIEW_BASE_URL GA_INSTANCE_ID GA_DEV_PASSWORD GA_S3_ENDPOINT GA_S3_BUCKET
  export GA_S3_ACCESS_KEY GA_S3_SECRET_KEY
  python3 "$GA_ROOT/scripts/ga-security-checks.py"
) >"$GA_GATE_DIR/logs/security-http.log" 2>&1
http_rc=$?
cat "$GA_GATE_DIR/logs/security-http.log" >>"$GA_GATE_DIR/run.log"
http_pass="$(grep -c '^CHECK|PASS|' "$GA_GATE_DIR/logs/security-http.log" || true)"
http_fail="$(grep -c '^CHECK|FAIL|' "$GA_GATE_DIR/logs/security-http.log" || true)"
if [[ "${http_pass:-0}" -gt 0 ]]; then
  grep '^CHECK|PASS|' "$GA_GATE_DIR/logs/security-http.log" | awk -F'|' '{printf "PASS  %s  %s\n", $3, $4}' >>"$GA_CHECKS"
  GA_PASS=$((GA_PASS + http_pass))
fi
if [[ "${http_fail:-0}" -gt 0 ]]; then
  grep '^CHECK|FAIL|' "$GA_GATE_DIR/logs/security-http.log" | awk -F'|' '{printf "FAIL  %s  %s（%s）\n", $3, $4, $5}' >>"$GA_CHECKS"
  GA_FAIL=$((GA_FAIL + http_fail))
fi
if [[ ! -s "$GA_GATE_DIR/logs/security-http.log" ]]; then
  ga_check_fail "SEC-HTTP-EXIT" "HTTP 安全负控日志为空（未真实执行）"
elif [[ "$http_rc" -eq 0 ]]; then
  ga_check_pass "SEC-HTTP-EXIT" "HTTP 安全负控子进程真实退出码 0"
else
  ga_check_fail "SEC-HTTP-EXIT" "HTTP 安全负控子进程真实退出码非零" "rc=$http_rc"
fi
if [[ "${http_pass:-0}" -ge 70 && "${http_fail:-0}" -eq 0 ]]; then
  ga_check_pass "SEC-HTTP-COUNT" "HTTP 安全负控 PASS=${http_pass} FAIL=0（>=70）"
else
  ga_check_fail "SEC-HTTP-COUNT" "HTTP 安全负控计数不足或存在失败" "pass=${http_pass:-0} fail=${http_fail:-0}"
fi

# ---------------------------------------------------------------------------
# 3) 配置启动负控（用同一隔离栈的合法 DB/S3，只覆盖被测项）
# ---------------------------------------------------------------------------
base_env() {
  local st="$GA_STACK_STATE"
  echo "YAJI_DATABASE_URL=$(sed -n 's/^GA_DATABASE_URL=//p' "$st")"
  echo "YAJI_S3_ENDPOINT=$(sed -n 's/^GA_S3_ENDPOINT=//p' "$st")"
  echo "YAJI_S3_ACCESS_KEY=$(sed -n 's/^GA_S3_ACCESS_KEY=//p' "$st")"
  echo "YAJI_S3_SECRET_KEY=$(sed -n 's/^GA_S3_SECRET_KEY=//p' "$st")"
  echo "YAJI_S3_BUCKET=$(sed -n 's/^GA_S3_BUCKET=//p' "$st")"
  echo "YAJI_SESSION_SECRET=$(sed -n 's/^GA_SESSION_SECRET=//p' "$st")"
  echo "YAJI_ADDR=127.0.0.1:0"
  echo "YAJI_PREVIEW_ADDR=127.0.0.1:0"
  echo "YAJI_PUBLIC_ORIGIN=$(sed -n 's/^GA_BASE_URL=//p' "$st")"
  echo "YAJI_PREVIEW_BASE_URL=$(sed -n 's/^GA_PREVIEW_BASE_URL=//p' "$st")"
  echo "YAJI_INSTANCE_ID=config-probe"
}

# expect_startup_failure <id> <desc> <env overrides...>：进程必须非零退出且不监听。
expect_startup_failure() {
  local id="$1" desc="$2"; shift 2
  local log="$GA_GATE_DIR/logs/$id.log"
  local -a envs=()
  while IFS= read -r kv; do envs+=("$kv"); done < <(base_env)
  envs+=("$@")
  env "${envs[@]}" "$BIN_DIR/yajid" >"$log" 2>&1 &
  local pid=$! rc
  local i
  for i in $(seq 1 40); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
  done
  if kill -0 "$pid" 2>/dev/null; then
    kill -9 "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
    ga_check_fail "$id" "${desc}（进程未按预期退出，可能已开始监听）"
    return 1
  fi
  wait "$pid" 2>/dev/null
  rc=$?
  if [[ "$rc" -ne 0 ]]; then
    ga_check_pass "$id" "${desc}（exit=${rc}）"
    return 0
  fi
  ga_check_fail "$id" "${desc}（配置非法却以 exit=0 启动）"
  return 1
}

expect_startup_failure "SEC-CONFIG-NO-DB" "缺少 YAJI_DATABASE_URL 必须拒绝启动" "YAJI_DATABASE_URL="
expect_startup_failure "SEC-CONFIG-SHORT-SESSION" "session secret < 32 字符必须拒绝启动" "YAJI_SESSION_SECRET=short-secret"
expect_startup_failure "SEC-CONFIG-PUBLIC-INSECURE" "public 模式 + HTTP origin + 非 Secure Cookie 必须拒绝" \
  "YAJI_MODE=public" "YAJI_PUBLIC_ORIGIN=http://127.0.0.1:8080" "YAJI_PREVIEW_BASE_URL=http://127.0.0.1:8081" \
  "YAJI_COOKIE_SECURE=false" "YAJI_ALLOW_INSECURE_PUBLIC_HTTP=false"

# ---------------------------------------------------------------------------
# 4) 安全响应头（主站 SPA / 预览站）
# ---------------------------------------------------------------------------
curl -sS -D "$GA_GATE_DIR/artifacts/main-headers.txt" -o /dev/null --max-time 10 "$BASE_URL/" 2>/dev/null || true
ga_check_contains "SEC-CSP" "主站响应带 Content-Security-Policy" "$GA_GATE_DIR/artifacts/main-headers.txt" '^content-security-policy:'
ga_check_contains "SEC-NOSNIFF" "主站响应带 X-Content-Type-Options: nosniff" "$GA_GATE_DIR/artifacts/main-headers.txt" '^x-content-type-options: *nosniff'
ga_check_contains "SEC-REFERRER-POLICY" "主站响应带 Referrer-Policy" "$GA_GATE_DIR/artifacts/main-headers.txt" '^referrer-policy:'
ga_check_not_contains "SEC-MAIN-NO-SECRET-HEADER" "主站响应头不泄漏 secret/token" "$GA_GATE_DIR/artifacts/main-headers.txt" '(secret|password|bearer)'

# ---------------------------------------------------------------------------
# 5) 日志脱敏 + 证据泄漏审计
# ---------------------------------------------------------------------------
yajid_log="$(sed -n 's/^GA_YAJID_LOG=//p' "$GA_STACK_STATE")"
if [[ -f "$yajid_log" ]]; then
  cp -f "$yajid_log" "$GA_GATE_DIR/logs/yajid.log" 2>/dev/null || true
  leaks=0
  while IFS= read -r v; do
    [[ -n "$v" ]] || continue
    if grep -qF -- "$v" "$yajid_log" 2>/dev/null; then leaks=$((leaks + 1)); fi
  done < <(ga_secret_values)
  if [[ "$leaks" -gt 0 ]]; then
    ga_check_fail "SEC-LOG-REDACTION" "yajid 日志出现运行时 secret（计数 ${leaks}，已脱敏）"
  else
    ga_check_pass "SEC-LOG-REDACTION" "yajid 日志未出现运行时 secret"
  fi
else
  ga_check_fail "SEC-LOG-REDACTION" "缺少 yajid 日志，无法审计"
fi

# ---------------------------------------------------------------------------
# 6) 清理必须先于结果落盘（cleanup 的断言参与最终计数）
# ---------------------------------------------------------------------------
ga_stack_down || true
if [[ "$GA_FAIL" -gt 0 ]]; then
  ga_gate_finish 1 "FAIL"
  exit 1
fi
ga_gate_finish 0 "PASS"
exit 0
