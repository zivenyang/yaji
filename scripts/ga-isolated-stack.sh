#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 隔离验收栈（独立 docker compose project + 当前工作树 yajid）。
#
# 用途：为 fresh-e2e / security / upgrade-drill / load 提供一个可复跑、
# 与共享 project yaji 完全隔离的真实 PG + RustFS + 主站/预览站实例。
#
# 隔离保证：
#   - compose project: yaji-p4-<role>-<randomhex>（拒绝 yaji）；
#   - PostgreSQL/RustFS 随机 host 端口（拒绝 55432/59000/18080 等共享端口）；
#   - 独立命名卷（down -v 删除）、独立库 yaji_p4_<role>_<hex>、独立私有桶；
#   - 随机 DB/S3/session/dev 密码，只写入 /tmp 运行目录（chmod 600），
#     证据只记录脱敏 metadata。
#
# 用法：
#   bash scripts/ga-isolated-stack.sh up [--role qa] [--run-id ID]
#       # 启动并保留，stdout 最后一行 STATE_FILE=<path>（source 后含 GA_* 变量）
#   bash scripts/ga-isolated-stack.sh run [--role qa] [--run-id ID] -- <cmd...>
#       # 启动 → 在隔离栈环境执行命令 → 退出时清理；返回命令退出码
#   bash scripts/ga-isolated-stack.sh status --state <state.env>
#   bash scripts/ga-isolated-stack.sh down --state <state.env>
#   bash scripts/ga-isolated-stack.sh --help
#
# 退出码：0 成功；1 命令失败/清理失败；2 前置/隔离拒绝；3 当前代码构建失败。
# =============================================================================
set -uo pipefail
umask 022
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=scripts/ga-lib.sh
source "$ROOT/scripts/ga-lib.sh"

usage() { sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; }

CMD=""
ROLE="qa"
STATE_IN=""
ARGS=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    up|down|status|run|env) CMD="$1"; shift ;;
    --role) ROLE="$2"; shift 2 ;;
    --run-id) GA_RUN_ID="$2"; GA_OUT="$ROOT/docs/verification/p4/$GA_RUN_ID"; shift 2 ;;
    --state) STATE_IN="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    --) shift; ARGS=("$@"); break ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 4 ;;
  esac
done
[[ -n "$CMD" ]] || { usage >&2; exit 4; }

sanitized_status() {
  local state="$1"
  [[ -f "$state" ]] || { echo "state not found: $state" >&2; return 2; }
  local project base inst head pid health
  project="$(sed -n 's/^GA_PROJECT=//p' "$state")"
  base="$(sed -n 's/^GA_BASE_URL=//p' "$state")"
  inst="$(sed -n 's/^GA_INSTANCE_ID=//p' "$state")"
  head="$(sed -n 's/^GA_MIGRATION_HEAD=//p' "$state")"
  pid="$(sed -n 's/^GA_YAJID_PID=//p' "$state")"
  health="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$base/healthz" 2>/dev/null || true)"
  echo "project=$project"
  echo "baseUrl=$base"
  echo "instanceId=$inst"
  echo "migrationHead=$head"
  echo "healthz=${health:-000}"
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then echo "yajid=alive(pid=$pid)"; else echo "yajid=dead"; fi
  echo "stateFile=$state"
}

case "$CMD" in
  up)
    ga_gate_init "isolated-stack-${ROLE}" "ga-isolated-stack.sh"
    ga_setup_trap
    ga_stack_up "$ROLE"
    rc=$?
    if [[ $rc -ne 0 ]]; then ga_gate_finish "$rc" "BLOCKED"; exit "$rc"; fi
    # 保留栈：不在退出时 down（清除 trap 中的清理逻辑）。
    GA_STACK_RUNNING=0
    ga_gate_finish 0 "PASS"
    printf 'STATE_FILE=%s\n' "$GA_STACK_STATE"
    exit 0
    ;;
  down)
    [[ -n "$STATE_IN" ]] || STATE_IN="${GA_STACK_STATE:-}"
    [[ -n "$STATE_IN" && -f "$STATE_IN" ]] || { echo "缺 --state <state.env>" >&2; exit 4; }
    GA_STACK_STATE="$STATE_IN"
    GA_STACK_RUNNING=1
    GA_GATE_DIR=""
    GA_CHECKS="/dev/null"
    ga_stack_down
    rc=$?
    echo "清理完成 rc=$rc"
    exit "$rc"
    ;;
  status)
    [[ -n "$STATE_IN" ]] || { echo "缺 --state <state.env>" >&2; exit 4; }
    sanitized_status "$STATE_IN"
    ;;
  run)
    [[ ${#ARGS[@]} -gt 0 ]] || { echo "run 需要 -- <cmd...>" >&2; exit 4; }
    ga_gate_init "isolated-stack-run-${ROLE}" "ga-isolated-stack.sh"
    ga_setup_trap
    ga_stack_up "$ROLE" || { rc=$?; ga_gate_finish "$rc" "BLOCKED"; exit "$rc"; }
    ga_run_logged "isolated-command" "$GA_GATE_DIR/logs/command.log" \
      ga_with_stack_env "${ARGS[@]}"
    rc=$?
    ga_check_eq "RUN-CMD-EXIT" "隔离栈内命令退出码" "0" "$rc"
    ga_stack_down || true
    ga_gate_finish "$rc" ""
    exit "$rc"
    ;;
  env)
    [[ -n "$STATE_IN" ]] || { echo "缺 --state <state.env>" >&2; exit 4; }
    # 仅用于脚本内部 source；打印会包含凭据，终端使用请谨慎。
    cat "$STATE_IN"
    ;;
esac
