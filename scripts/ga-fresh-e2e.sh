#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA fresh 安装全链路验收（空库 → 迁移 → seed → 全链路）。
#
# 流程：
#   1) 启动独立隔离栈（ga-lib.sh：独立 compose project/随机端口/独立库桶）；
#   2) 断言：安装前空库、迁移 head 与仓库迁移文件一致、P1/P2/P3 核心表存在、
#      seed 账号可登录、/healthz 不含敏感信息；
#   3) 复用既有严格套件（不重复造轮子，SKIP 一律算失败）：
#        - backend/cmd/yaji-smoke（HTTP+MCP 全链路 smoke）
#        - scripts/p2-e2e.sh       发布/公开/下载/归档/下架/申诉/Issue/举报/通知/MCP/Registry
#        - scripts/p3-e2e.sh       运营统计 7/30/90d、CSV、权限、清理边界、MCP 统计
#        - scripts/p2-mirror-e2e.sh 只读镜像 proxy/sync/安全/下架/完整性
#   4) 真实镜像对真实源站：yaji-mirror proxy 拉取 seed 公开包，packument/dist
#      与源站一致、协议头正确、无凭据转发面；
#   5) 聚合：任一子套件非零或任一断言失败 → FAIL；构建失败 → BLOCKED；
#      证据全部落在 docs/verification/p4/<run>/fresh-e2e/。
#
# 用法：
#   bash scripts/ga-fresh-e2e.sh [--run-id ID] [--role fresh]
#   bash scripts/ga-fresh-e2e.sh --help
#
# 退出码：0 PASS；1 FAIL（含子套件失败）；2 前置/隔离拒绝；3 BLOCKED（当前代码构建失败）。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

ROLE="fresh"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    --role) ROLE="$2"; shift 2 ;;
    -h|--help) sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; exit 4 ;;
  esac
done

ga_gate_init "fresh-e2e" "ga-fresh-e2e.sh"
ga_setup_trap
FRESH_TMP="$(ga_mktemp_dir)" || ga_die "无法创建隔离临时目录"
ga_require ISO-STACK-UP
ga_require ISO-STACK-EMPTY-DB
ga_require ISO-STACK-INSTANCE
ga_require ISO-STACK-SEED
ga_require ISO-STACK-CLEANUP
ga_require FRESH-MIGRATION-HEAD
ga_require FRESH-TABLE-works
ga_require FRESH-LOGIN-linjian
ga_require FRESH-HEALTHZ-INSTANCE
ga_require SUITE-yaji-smoke
ga_require SUITE-p2-e2e
ga_require SUITE-p3-e2e
ga_require SUITE-p2-mirror-e2e
ga_require MIRROR-LIVE-UP
ga_require MIRROR-LIVE-PACKUMENT
ga_require MIRROR-LIVE-DIST
ga_require MIRROR-LIVE-PURGE-200
ga_require_min_checks 45

# ---------------------------------------------------------------------------
# 1) 隔离栈 + fresh 安装断言
# ---------------------------------------------------------------------------
ga_stack_up "$ROLE" || { rc=$?; ga_abort "$rc" "BLOCKED"; }

head_expected="$(ls backend/migrations/*.sql 2>/dev/null | sed 's|.*/||' | sort | tail -1)"
head_version="$(printf '%s' "$head_expected" | sed 's/^0*//; s/_.*//')"
mig_files="$(ls backend/migrations/*.sql 2>/dev/null | wc -l | tr -d ' ')"
head_db="$(sed -n 's/^GA_MIGRATION_HEAD=//p' "$GA_STACK_STATE")"
head_name_db="$(sed -n 's/^GA_MIGRATION_HEAD_NAME=//p' "$GA_STACK_STATE")"
mig_count_db="$(sed -n 's/^GA_MIGRATION_COUNT=//p' "$GA_STACK_STATE")"

ga_check_eq "FRESH-MIGRATION-HEAD" "迁移 head 与仓库最新迁移文件一致" "$head_version" "$head_db"
ga_check_eq "FRESH-MIGRATION-NAME" "迁移 head 文件名一致" "$head_expected" "$head_name_db"
ga_check_eq "FRESH-MIGRATION-COUNT" "schema_migrations 行数=迁移文件数" "$mig_files" "$mig_count_db"

for tbl in users works work_versions blobs issues issue_comments reports notifications analytics_events analytics_job_state work_stats_daily work_version_stats_daily work_stats_daily_referrers schema_migrations; do
  exists="$(ga_psql "select to_regclass('public.$tbl') is not null")"
  ga_check_eq "FRESH-TABLE-$tbl" "P1/P2/P3 核心表存在：$tbl" "t" "$exists"
done
if [[ "${head_db:-0}" -ge 16 ]]; then
  exists="$(ga_psql "select to_regclass('public.retention_job_state') is not null")"
  ga_check_eq "FRESH-TABLE-retention_job_state" "P4 0016 保留清理状态表存在：retention_job_state" "t" "$exists"
fi

users="$(sed -n 's/^GA_SEED_USERS=//p' "$GA_STACK_STATE")"
works="$(sed -n 's/^GA_SEED_WORKS=//p' "$GA_STACK_STATE")"
[[ "${users:-0}" -ge 3 ]] && ga_check_pass "FRESH-SEED-USERS" "seed 用户数 >= 3（${users}）" || ga_check_fail "FRESH-SEED-USERS" "seed 用户数不足（${users}）"
[[ "${works:-0}" -ge 1 ]] && ga_check_pass "FRESH-SEED-WORKS" "seed 作品数 >= 1（${works}）" || ga_check_fail "FRESH-SEED-WORKS" "seed 作品数不足（${works}）"

# seed 账号登录：cookie jar 与响应只写权限隔离临时目录（700），结束删除，绝不进证据。
login_check() {
  local user="$1" jar="$2" json code
  json="$(printf '{"username":"%s","password":"%s"}' "$user" "$(sed -n 's/^GA_DEV_PASSWORD=//p' "$GA_STACK_STATE")")"
  code="$(printf '%s' "$json" | curl -sS -c "$jar" -o "$FRESH_TMP/login-$user.json" \
    -w '%{http_code}' --max-time 10 -H 'Content-Type: application/json' --data-binary @- \
    "$(sed -n 's/^GA_BASE_URL=//p' "$GA_STACK_STATE")/api/auth/login" 2>/dev/null || true)"
  ga_check_eq "FRESH-LOGIN-$user" "seed 账号可登录：$user" "200" "$code"
  # 仅把用户的非敏感标识写入证据；cookie/csrf/会话值留在 tmp（随后删除）。
  if [[ -s "$FRESH_TMP/login-$user.json" ]]; then
    python3 - "$FRESH_TMP/login-$user.json" "$GA_GATE_DIR/artifacts/login-${user}-summary.json" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1],encoding='utf-8'))
    u=d.get("user") or {}
    safe={"username":u.get("username"),"id":u.get("id")}
    json.dump(safe,open(sys.argv[2],"w",encoding='utf-8'),ensure_ascii=False)
except Exception:
    pass
PY
  fi
}
for u in linjian mingjing admin; do login_check "$u" "$FRESH_TMP/cookies.$u"; done

base_url="$(sed -n 's/^GA_BASE_URL=//p' "$GA_STACK_STATE")"
inst="$(sed -n 's/^GA_INSTANCE_ID=//p' "$GA_STACK_STATE")"
healthz="$GA_GATE_DIR/artifacts/healthz.json"
hz_code="$(curl -sS -o "$healthz" -w '%{http_code}' --max-time 10 "$base_url/healthz" 2>/dev/null || true)"
ga_check_eq "FRESH-HEALTHZ" "/healthz 返回 200" "200" "$hz_code"
if python3 - "$healthz" "$inst" <<'PY'
import json,sys
d=json.load(open(sys.argv[1],encoding="utf-8"))
got=d.get("instance")
if isinstance(got,dict):
    got=got.get("id")
assert got==sys.argv[2], "instance id mismatch"
PY
then ga_check_pass "FRESH-HEALTHZ-INSTANCE" "/healthz 实例 ID 与本栈一致"; else ga_check_fail "FRESH-HEALTHZ-INSTANCE" "/healthz 实例 ID 不一致"; fi
ga_check_not_contains "FRESH-HEALTHZ-NO-SECRET" "/healthz 不含密码/secret 字段" "$healthz" '(password|secret|access[_-]?key|session[_-]?secret)'

# ---------------------------------------------------------------------------
# 2) 复用既有严格套件
# ---------------------------------------------------------------------------
SUBS="$GA_GATE_DIR/sub-suites"
mkdir -p "$SUBS"
suite_rc=0

# 校验子套件证据文件：exitCode=0 / fail=0 / skip=0 / pass>=min，格式兼容 key=value 与 “PASS n / FAIL 0”。
validate_suite_evidence() {
  local id="$1" file="$2" min_pass="$3"
  if [[ ! -s "$file" ]]; then
    ga_check_fail "${id}-EVIDENCE" "子套件证据缺失/为空" "file=$file"
    return 1
  fi
  local summary rc
  summary="$(python3 - "$file" "$min_pass" <<'PY'
import re,sys
text=open(sys.argv[1],encoding="utf-8",errors="replace").read()
minp=int(sys.argv[2])
kv={}
for m in re.finditer(r'(?m)^([A-Za-z_]+)=([^\s]+)$', text):
    kv[m.group(1).lower()]=m.group(2)
def ints(pat):
    return [int(x) for x in re.findall(pat, text)]
passes=[int(x) for x in re.findall(r'(?i)pass[ =:]+(\d+)', text)]
fails=[int(x) for x in re.findall(r'(?i)fail[ =:]+(\d+)', text)]
skips=[int(x) for x in re.findall(r'(?i)skip[ =:]+(\d+)', text)]
p=kv.get("pass")
if p is None and passes: p=passes[-1]
f=kv.get("fail")
if f is None and fails: f=fails[-1]
sk=kv.get("skip")
if sk is None and skips: sk=skips[-1]
p=int(p) if p is not None and str(p).isdigit() else (max(passes) if passes else -1)
f=int(f) if f is not None and str(f).isdigit() else (max(fails) if fails else -1)
sk=int(sk) if sk is not None and str(sk).isdigit() else (max(skips) if skips else 0)
if "result=FAIL" in text or "result=BLOCKED" in text:
    print(f"result_fail pass={p} fail={f} skip={sk}"); raise SystemExit
if p < minp or f != 0 or sk != 0:
    print(f"count_mismatch pass={p} fail={f} skip={sk} min={minp}"); raise SystemExit
print(f"ok pass={p} fail={f} skip={sk}")
PY
)"
  rc=$?
  if [[ "$rc" -ne 0 ]]; then
    ga_check_fail "${id}-EVIDENCE" "子套件证据不满足严格通过（rc=${rc}）" "${summary}"
    return 1
  fi
  ga_check_pass "${id}-EVIDENCE" "子套件证据严格通过（${summary}）"
  return 0
}

run_suite() { # run_suite <name> <evidence-file> <min-pass> <cmd...>
  local name="$1" evidence="$2" min_pass="$3"; shift 3
  local log="$GA_GATE_DIR/logs/$name.log"
  ga_run_logged "$name" "$log" "$@"
  local rc=$?
  if [[ "$rc" -ne 0 ]]; then
    ga_check_fail "SUITE-$name" "子套件 $name 真实退出码非零（exit ${rc}）" "log=$log"
    suite_rc=1
    return 0
  fi
  if ! validate_suite_evidence "SUITE-$name" "$evidence" "$min_pass"; then
    suite_rc=1
    return 0
  fi
  ga_check_pass "SUITE-$name" "子套件 $name 严格通过（exit 0 + 证据计数校验）"
  return 0
}

# smoke：HTTP+MCP 全链路（publish/public/download/archive/takedown/appeal/issue/registry/preview）。
if [[ -x "$(sed -n 's/^GA_BIN_DIR=//p' "$GA_STACK_STATE")/yaji-smoke" ]]; then
  smoke_bin="$(sed -n 's/^GA_BIN_DIR=//p' "$GA_STACK_STATE")/yaji-smoke"
  run_suite yaji-smoke "$GA_GATE_DIR/logs/yaji-smoke.log" 53 ga_with_stack_env "$smoke_bin"
else
  ga_check_fail "SUITE-yaji-smoke" "隔离栈缺少 yaji-smoke 二进制"
  suite_rc=1
fi

# P2 严格 e2e（Issue/举报/通知/治理/归档/下架/申诉/MCP/Registry/镜像端点等）。
export YAJI_P2_EVIDENCE_ROOT="$SUBS/p2"
export YAJI_P2_RUN_ID=fresh
run_suite p2-e2e "$SUBS/p2/fresh/e2e/result.txt" 100 ga_with_stack_env bash scripts/p2-e2e.sh
unset YAJI_P2_EVIDENCE_ROOT YAJI_P2_RUN_ID

# P3 严格 e2e（运营统计口径/权限/CSV/清理/MCP 统计）。
export YAJI_E2E_OUT="$SUBS/p3-e2e"
run_suite p3-e2e "$SUBS/p3-e2e/summary.txt" 179 ga_with_stack_env bash scripts/p3-e2e.sh
unset YAJI_E2E_OUT

# 镜像严格 e2e（受控 origin：proxy/sync/安全/下架/完整性）。
export YAJI_P2_EVIDENCE_ROOT="$SUBS/mirror"
export YAJI_P2_RUN_ID=fresh
run_suite p2-mirror-e2e "$SUBS/mirror/fresh/mirror/result.txt" 40 ga_with_stack_env bash scripts/p2-mirror-e2e.sh
unset YAJI_P2_EVIDENCE_ROOT YAJI_P2_RUN_ID

# ---------------------------------------------------------------------------
# 3) 真实镜像 ↔ 真实源站（proxy 公开 Registry 链）
# ---------------------------------------------------------------------------
live_mirror() {
  local bin_dir mirror_bin work owner slug pkg_dir code
  bin_dir="$(sed -n 's/^GA_BIN_DIR=//p' "$GA_STACK_STATE")"
  mirror_bin="$bin_dir/yaji-mirror"
  [[ -x "$mirror_bin" ]] || { ga_check_fail "MIRROR-LIVE-BIN" "缺少 yaji-mirror 二进制"; return 1; }
  ga_say "-- 真实镜像 proxy 链路（origin=${base_url}）"
  # 选一个 seed 公开包（registry catalog）。
  curl -sS --max-time 10 "$base_url/api/registry/catalog?snapshot=1" -o "$GA_GATE_DIR/artifacts/catalog.json" 2>/dev/null || true
  pkg="$(python3 - "$GA_GATE_DIR/artifacts/catalog.json" <<'PY'
import json,sys
try:
    items=json.load(open(sys.argv[1],encoding="utf-8")).get("items") or []
    print(items[0]["package"] if items else "")
except Exception:
    print("")
PY
)"
  if [[ -z "$pkg" ]]; then ga_check_fail "MIRROR-LIVE-CATALOG" "源站 catalog 无公开包（seed 未发布？）"; return 1; fi
  ga_check_pass "MIRROR-LIVE-CATALOG" "源站 catalog 有公开包（${pkg}）"
  owner="${pkg#@}"; owner="${owner%%/*}"; slug="${pkg##*/}"
  local mirror_port mirror_token mirror_dir
  mirror_port="$(ga_free_port)"
  mirror_token="$(ga_random_secret)"
  mirror_dir="$(mktemp -d "${TMPDIR:-/tmp}/yaji-ga-mirror.XXXXXX")"
  env YAJI_MIRROR_MODE=proxy YAJI_MIRROR_ORIGIN="$base_url" \
      YAJI_MIRROR_ADDR="127.0.0.1:$mirror_port" YAJI_MIRROR_CACHE_DIR="$mirror_dir" \
      YAJI_MIRROR_ADMIN_TOKEN="$mirror_token" YAJI_MIRROR_SYNC_INTERVAL=30s \
      YAJI_MIRROR_HTTP_TIMEOUT=10s YAJI_MIRROR_STALE_MAX=1h YAJI_MIRROR_MAX_BYTES=10485760 \
      "$mirror_bin" >"$GA_GATE_DIR/logs/live-mirror.log" 2>&1 &
  local mpid=$!
  local i
  for i in $(seq 1 60); do
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:$mirror_port/healthz" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && break
    sleep 0.5
  done
  if [[ "$code" != "200" ]]; then
    kill "$mpid" 2>/dev/null || true
    rm -rf "$mirror_dir"
    ga_check_fail "MIRROR-LIVE-UP" "镜像未就绪（healthz=${code}）" "log=$GA_GATE_DIR/logs/live-mirror.log"
    return 1
  fi
  ga_check_pass "MIRROR-LIVE-UP" "yaji-mirror proxy 就绪（127.0.0.1:${mirror_port}）"

  # packument：镜像与源站同构 + 协议头 + 不出现 Set-Cookie。
  local origin_pm="$GA_GATE_DIR/artifacts/mirror-origin-packument.json"
  local mirror_pm="$GA_GATE_DIR/artifacts/mirror-packument.json"
  local origin_hdr="$GA_GATE_DIR/artifacts/mirror-origin-headers.txt"
  local mirror_hdr="$GA_GATE_DIR/artifacts/mirror-headers.txt"
  curl -sS --max-time 10 -D "$origin_hdr" -o "$origin_pm" "$base_url/api/registry/packages/$owner/$slug" 2>/dev/null || true
  curl -sS --max-time 10 -D "$mirror_hdr" -o "$mirror_pm" "http://127.0.0.1:$mirror_port/api/registry/packages/$owner/$slug" 2>/dev/null || true
  if python3 - "$origin_pm" "$mirror_pm" <<'PY'
import json,sys
a=json.load(open(sys.argv[1],encoding="utf-8")); b=json.load(open(sys.argv[2],encoding="utf-8"))
assert a.get("package")==b.get("package"), "package name mismatch"
def versions(d):
    return sorted([v.get("semver") for v in (d.get("versions") or [])])
assert versions(a)==versions(b), "version set mismatch"
assert (a.get("distTags") or {}).get("latest")==(b.get("distTags") or {}).get("latest"), "latest tag mismatch"
print("ok")
PY
  then ga_check_pass "MIRROR-LIVE-PACKUMENT" "镜像 packument 与源站同构（版本集合一致）"; else ga_check_fail "MIRROR-LIVE-PACKUMENT" "镜像 packument 与源站不一致"; fi
  ga_check_contains "MIRROR-LIVE-PROTOCOL" "镜像响应带 X-Yaji-Protocol: 1" "$mirror_hdr" '^x-yaji-protocol: *1'
  ga_check_not_contains "MIRROR-LIVE-NO-COOKIE" "镜像不向访客下发 Set-Cookie" "$mirror_hdr" '^set-cookie:'
  ga_check_not_contains "MIRROR-LIVE-NO-TOKEN" "镜像响应不泄漏管理 token" "$mirror_pm" '(admin[_-]?token|bearer )'

  # dist 字节一致（确定性 tarball 经镜像不变）。
  local origin_dist="$GA_GATE_DIR/artifacts/mirror-origin-dist.bin"
  local mirror_dist="$GA_GATE_DIR/artifacts/mirror-dist.bin"
  curl -sS --max-time 20 -o "$origin_dist" "$base_url/api/registry/packages/$owner/$slug/latest/dist" 2>/dev/null || true
  curl -sS --max-time 20 -o "$mirror_dist" "http://127.0.0.1:$mirror_port/api/registry/packages/$owner/$slug/latest/dist" 2>/dev/null || true
  local h_origin h_mirror sz_origin
  h_origin="$(shasum -a 256 "$origin_dist" 2>/dev/null | awk '{print $1}')"
  h_mirror="$(shasum -a 256 "$mirror_dist" 2>/dev/null | awk '{print $1}')"
  sz_origin="$(wc -c <"$origin_dist" 2>/dev/null | tr -d ' ')"
  if [[ -n "$h_origin" && "$h_origin" == "$h_mirror" && "${sz_origin:-0}" -gt 0 ]]; then
    ga_check_pass "MIRROR-LIVE-DIST" "镜像 dist 与源站字节一致（sha256=${h_origin:0:12}…，size=${sz_origin}）"
  else
    ga_check_fail "MIRROR-LIVE-DIST" "镜像 dist 与源站不一致（origin=${h_origin:0:12} mirror=${h_mirror:0:12} size=${sz_origin}）"
  fi

  # purge：错误 token 401；正确 token 200。
  local pc
  pc="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 -X POST \
    -H 'Authorization: Bearer wrong-token' -H 'Content-Type: application/json' \
    --data "{\"owner\":\"$owner\",\"slug\":\"$slug\"}" \
    "http://127.0.0.1:$mirror_port/api/mirror/purge" 2>/dev/null || true)"
  ga_check_eq "MIRROR-LIVE-PURGE-401" "镜像 purge 错误 token 返回 401" "401" "$pc"
  pc="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 -X POST \
    -H "Authorization: Bearer $mirror_token" -H 'Content-Type: application/json' \
    --data "{\"owner\":\"$owner\",\"slug\":\"$slug\"}" \
    "http://127.0.0.1:$mirror_port/api/mirror/purge" 2>/dev/null || true)"
  ga_check_eq "MIRROR-LIVE-PURGE-200" "镜像 purge 正确 token 返回 200" "200" "$pc"

  kill "$mpid" 2>/dev/null || true
  wait "$mpid" 2>/dev/null || true
  rm -rf "$mirror_dir"
  return 0
}
live_mirror || suite_rc=1

# ---------------------------------------------------------------------------
# 4) 结果
# ---------------------------------------------------------------------------
# 清理必须先于最终落盘：cleanup 的 PASS/FAIL 也参与计数与状态。
ga_stack_down || suite_rc=1
rm -rf "$FRESH_TMP"

if [[ "$GA_FAIL" -gt 0 || "$suite_rc" -ne 0 ]]; then
  ga_gate_finish 1 "FAIL"
  exit 1
fi
ga_gate_finish 0 "PASS"
exit 0
