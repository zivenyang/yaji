#!/usr/bin/env bash
# =============================================================================
# 真实客户端（Claude Code / Codex CLI）远程 MCP 端到端验收入口。
#
# 每个客户端独占一套隔离栈（独立 compose project/PG/RustFS/端口/库/桶）与
# 独立工作目录，使用真实 OAuth 正常同意，由客户端自己的 MCP 工具与 Bash
# 完成：whoami → 创建作品 → 整包 put_grant 上传 → 建版/发布/公开 →
# 固定版匿名下载校验 → Issue → 分片 put_grant 修复版 → resolve 关闭。
#
# 用法：
#   bash scripts/agent-client-e2e/run.sh [options]
#
# 选项：
#   --client cc|codex|both   运行哪些客户端（默认 both）
#   --work-root DIR          客户端工作目录根（默认 /tmp/yaji-agent-client-e2e-<ts>）
#   --evidence-root DIR      证据输出根（默认 docs/.../evidence-candidate/clients）
#   --timeout-min N          单个客户端运行超时分钟（默认 60）
#   --keep                   保留隔离栈（打印 STATE_FILE 路径），默认收尾 down
#   --keep-auth              保留客户端登录态/配置（默认清理）
#   -h, --help
#
# 前置：docker 可用；仓库 HEAD 产品代码已实现 put_grant/远程 MCP 修复；
#       $HOME/.codex/config.toml 提供本机模型配置（只用于派生隔离 CODEX_HOME，
#       不会被写入证据）；CLAUDE_BIN/CODEX_BIN 可用。
#
# 退出码：0 全部客户端 PASS；1 存在 FAIL/BLOCKED；2 前置或栈启动失败。
# =============================================================================
set -uo pipefail
umask 022

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

CLIENTS="both"
WORK_ROOT=""
EVIDENCE_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients"
TIMEOUT_MIN=60
KEEP=0
KEEP_AUTH=0

CLAUDE_BIN="${E2E_CLAUDE_BIN:-$HOME/.local/bin/claude}"
CODEX_BIN="${E2E_CODEX_BIN:-$HOME/.nvm/versions/node/v24.19.0/bin/codex}"
export E2E_CLAUDE_BIN="$CLAUDE_BIN" E2E_CODEX_BIN="$CODEX_BIN"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --client) CLIENTS="$2"; shift 2 ;;
    --work-root) WORK_ROOT="$2"; shift 2 ;;
    --evidence-root) EVIDENCE_ROOT="$2"; shift 2 ;;
    --timeout-min) TIMEOUT_MIN="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --keep-auth) KEEP_AUTH=1; shift ;;
    -h|--help) sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

case "$CLIENTS" in both|cc|codex) : ;; *) echo "--client 只能是 both/cc/codex" >&2; exit 2 ;; esac
[[ -x "$CLAUDE_BIN" ]] || { echo "缺少 claude 可执行文件：$CLAUDE_BIN" >&2; exit 2; }
[[ -x "$CODEX_BIN" ]] || { echo "缺少 codex 可执行文件：$CODEX_BIN" >&2; exit 2; }
command -v docker >/dev/null || { echo "缺少 docker" >&2; exit 2; }

STAMP="$(date +%Y%m%dT%H%M%S)"
[[ -n "$WORK_ROOT" ]] || WORK_ROOT="/tmp/yaji-agent-client-e2e-${STAMP}"
mkdir -p "$WORK_ROOT" "$EVIDENCE_ROOT"

# 候选元数据（HEAD/产品 diff/镜像/发行包）在启动任何隔离栈之前捕获；失败不阻断。
python3 "$ROOT/scripts/agent-client-e2e/record_candidate_metadata.py" --phase start \
  --transport http --evidence-root "$EVIDENCE_ROOT" >"$EVIDENCE_ROOT/metadata-start.log" 2>&1 || true

CURRENT_STATE=""
CURRENT_WORKDIR=""
CURRENT_CLIENT=""

cleanup_client_auth() {
  local client="$1" workdir="$2"
  [[ "$KEEP_AUTH" == "1" ]] && return 0
  if [[ "$client" == "cc" && -d "$workdir/work" ]]; then
    ( cd "$workdir/work" && "$CLAUDE_BIN" mcp logout yaji >/dev/null 2>&1 || true
      "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true ) || true
  fi
  if [[ "$client" == "codex" ]]; then
    rm -rf "$workdir/codex-home" 2>/dev/null || true
  fi
}

cleanup() {
  local rc=$?
  if [[ -n "$CURRENT_STATE" && -f "$CURRENT_STATE" && "$KEEP" != "1" ]]; then
    echo "==> 收尾：down 隔离栈 $CURRENT_STATE"
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$CURRENT_STATE" >/dev/null 2>&1 || true
  fi
  if [[ -n "$CURRENT_CLIENT" && -n "$CURRENT_WORKDIR" ]]; then
    cleanup_client_auth "$CURRENT_CLIENT" "$CURRENT_WORKDIR"
  fi
  exit "$rc"
}
trap cleanup EXIT INT TERM

say() { printf '==> %s\n' "$*"; }

start_stack() {
  local role="$1" log="$2"
  local out
  out="$(YAJI_UPLOAD_PUT_GRANT_ENABLED=true bash "$ROOT/scripts/ga-isolated-stack.sh" up --role "$role" 2>&1)"
  local rc=$?
  printf '%s\n' "$out" >"$log"
  if [[ $rc -ne 0 ]]; then
    echo "隔离栈启动失败（role=${role}, rc=${rc}），日志：${log}" >&2
    return 1
  fi
  local state
  state="$(printf '%s\n' "$out" | sed -n 's/^STATE_FILE=//p' | tail -1)"
  [[ -n "$state" && -f "$state" ]] || { echo "未找到 STATE_FILE（role=${role}）" >&2; return 1; }
  printf '%s\n' "$state"
}

render_prompt() {
  local client="$1" workdir="$2" title="$3" out="$4"
  E2E_CLIENT="$client" E2E_BASE_URL="$E2E_BASE_URL" E2E_OWNER="$E2E_OWNER" \
  E2E_WORKDIR="$workdir" E2E_TITLE="$title" python3 - "$ROOT/scripts/agent-client-e2e/prompt.md" "$out" <<'PY'
import os, sys
tpl = open(sys.argv[1], encoding="utf-8").read()
client = os.environ["E2E_CLIENT"]
if client == "cc":
    note = "在 Claude Code 中，MCP 工具名为 `mcp__yaji__<工具名>`（例如 `mcp__yaji__yaji_whoami`）。"
else:
    note = "在 Codex 中，MCP 工具由 server `yaji` 暴露（例如工具名 `yaji_whoami`），直接按工具名调用。"
names = ("yaji_whoami / yaji_create_work / yaji_create_upload / yaji_issue_upload_grant / "
         "yaji_complete_upload / yaji_create_version / yaji_publish_version / "
         "yaji_set_work_visibility / yaji_resolve_package / yaji_create_issue / "
         "yaji_manage_issue / yaji_get_issue")
subs = {
    "__CLIENT__": client,
    "__BASE_URL__": os.environ["E2E_BASE_URL"],
    "__OWNER__": os.environ["E2E_OWNER"],
    "__WORKDIR__": os.environ["E2E_WORKDIR"],
    "__WORK_TITLE_V1__": os.environ["E2E_TITLE"],
    "__TOOL_CALL_NOTE__": note,
    "__TOOL_NAMES__": names,
}
for k, v in subs.items():
    tpl = tpl.replace(k, v)
open(sys.argv[2], "w", encoding="utf-8").write(tpl)
PY
}

capture_build_facts() {
  # 记录本次隔离栈实际使用的 yajid 二进制与 compose 镜像（仅本地事实）。
  local client="$1" dir="$2" transport="${3:-http}"
  {
    echo "client=$client"
    echo "transport=$transport"
    echo "capturedAtUtc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "commit=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
    echo "branch=$(git -C "$ROOT" rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
    echo "worktreeDirtyFiles=$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
    echo "gaBinDir=${GA_BIN_DIR:-}"
    if [[ -n "${GA_BIN_DIR:-}" && -f "$GA_BIN_DIR/yajid" ]]; then
      echo "yajidBinarySha256=$(shasum -a 256 "$GA_BIN_DIR/yajid" 2>/dev/null | awk '{print $1}')"
      echo "yajidBinarySizeBytes=$(stat -f%z "$GA_BIN_DIR/yajid" 2>/dev/null || echo unknown)"
      echo "yajidBuildInfoBegin"
      go version -m "$GA_BIN_DIR/yajid" 2>/dev/null || true
      echo "yajidBuildInfoEnd"
    fi
    if [[ -n "${GA_COMPOSE_FILE:-}" ]]; then
      echo "composeImagesBegin"
      docker compose --env-file "${GA_COMPOSE_ENV:-/dev/null}" -f "$GA_COMPOSE_FILE" config --images 2>/dev/null | sort -u || true
      echo "composeImagesEnd"
    fi
    if [[ "$transport" == "tls" ]]; then
      echo "tlsOrigin=${TLS_ORIGIN:-}"
      echo "tlsProject=${MCP_TLS_PROJECT:-}"
      echo "tlsHost=${TLS_HOST:-}"
      if [[ -n "${MCP_TLS_CA_CERT:-}" && -f "${MCP_TLS_CA_CERT:-}" ]]; then
        echo "caSha256=$(shasum -a 256 "$MCP_TLS_CA_CERT" 2>/dev/null | awk '{print $1}')"
      fi
    fi
  } >"$dir/build-facts.txt"
}

prepare_codex_home() {
  local home="$1"
  mkdir -p "$home"
  python3 - "$HOME/.codex/config.toml" "$home/config.toml" <<'PY'
import os, re, sys
src_path, dst_path = sys.argv[1], sys.argv[2]
if not os.path.exists(src_path):
    raise SystemExit("缺少 ~/.codex/config.toml（需要本机模型配置）")
lines = []
skip = False
for line in open(src_path, encoding="utf-8"):
    stripped = line.strip()
    if re.match(r"^\[mcp_servers", stripped):
        skip = True
        continue
    if skip and stripped.startswith("[") and not re.match(r"^\[mcp_servers", stripped):
        skip = False
    if skip:
        continue
    if re.match(r"^(network_access|windows_wsl_setup_acknowledged)\s*=", stripped):
        continue
    lines.append(line.rstrip("\n"))
text = "\n".join(lines).rstrip() + "\n"
with open(dst_path, "w", encoding="utf-8") as fh:
    fh.write(text)
PY
  cat >>"$home/config.toml" <<EOF

[mcp_servers.yaji]
url = "${E2E_BASE_URL}/mcp"
EOF
}

run_one_client() {
  local client="$1"
  local role="client${client}"
  local dir="$WORK_ROOT/$client"
  local evidence="$EVIDENCE_ROOT/$client"
  mkdir -p "$dir/work" "$dir/scratch" "$evidence"
  CURRENT_CLIENT="$client"
  CURRENT_WORKDIR="$dir"

  say "[$client] 启动隔离栈（put_grant=true, role=${role}）"
  local state
  state="$(start_stack "$role" "$dir/stack-up.log")" || return 2
  CURRENT_STATE="$state"
  # shellcheck disable=SC1090
  source "$state"
  E2E_BASE_URL="$GA_BASE_URL"
  E2E_OWNER="linjian"
  capture_build_facts "$client" "$dir"

  local started_at; started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  python3 - "$evidence/run-meta.json" "$client" "$GA_INSTANCE_ID" "$GA_BASE_URL" "$started_at" <<'PY'
import json, sys
path, client, instance, base, started = sys.argv[1:6]
json.dump({"client": client, "instance": instance, "baseUrl": base, "startedAt": started},
          open(path, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY

  say "[$client] 配置 MCP（仅 URL/服务器名）"
  if [[ "$client" == "cc" ]]; then
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp remove yaji -s local >/dev/null 2>&1 || true )
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp add --transport http --scope local yaji "$GA_BASE_URL/mcp" ) \
      >"$dir/setup.log" 2>&1 || { echo "[$client] claude mcp add 失败" >&2; return 1; }
    ( cd "$dir/work" && "$CLAUDE_BIN" mcp list ) >>"$dir/setup.log" 2>&1 || true
  else
    prepare_codex_home "$dir/codex-home"
    CODEX_HOME="$dir/codex-home" "$CODEX_BIN" mcp list >"$dir/setup.log" 2>&1 || true
  fi

  say "[$client] 真实 OAuth 正常同意（--no-browser + 服务端表单）"
  local oauth_args=(--session-file "${YAJI_SMOKE_OWNER_SESSION_FILE:?需要隔离实例 OIDC 测试会话}" --client "$client" --state-file "$state" --workdir "$dir/work" --log "$evidence/oauth.json")
  if [[ "$client" == "codex" ]]; then
    oauth_args+=(--client-home "$dir/codex-home")
  fi
  if ! python3 "$ROOT/scripts/agent-client-e2e/oauth_login.py" "${oauth_args[@]}" >>"$dir/oauth-run.log" 2>&1; then
    echo "[$client] OAuth 登录失败（见 $evidence/oauth.json）" >&2
  fi
  cp -f "$dir/oauth-run.log" "$evidence/oauth-run.log" 2>/dev/null || true

  say "[$client] 渲染提示词并以非交互模式运行真实客户端"
  local title="Agent E2E $(printf %s "$client" | tr "[:lower:]" "[:upper:]") ${STAMP}"
  local prompt="$dir/work/prompt.md"
  E2E_BASE_URL="$E2E_BASE_URL" E2E_OWNER="$E2E_OWNER" E2E_WORKDIR="$dir/work" E2E_TITLE="$title" \
    render_prompt "$client" "$dir/work" "$title" "$prompt"
  cp -f "$prompt" "$evidence/prompt.md"

  local run_args=(--client "$client" --workdir "$dir/work" --prompt-file "$prompt"
    --stdout "$dir/work/raw.jsonl" --stderr "$dir/work/stderr.log"
    --meta "$dir/work/agent-meta.json" --timeout "$((TIMEOUT_MIN * 60))")
  if [[ "$client" == "codex" ]]; then
    run_args+=(--codex-home "$dir/codex-home")
  fi
  python3 "$ROOT/scripts/agent-client-e2e/run_agent.py" "${run_args[@]}" >"$dir/agent-run.log" 2>&1 || true

  say "[$client] 脱敏客户端转录"
  python3 "$ROOT/scripts/agent-client-e2e/sanitize.py" --client "$client" \
    --raw "$dir/work/raw.jsonl" --out-dir "$evidence" >>"$dir/agent-run.log" 2>&1 || true

  if [[ -f "$dir/work/agent-result.json" ]]; then
    python3 - "$dir/work/agent-result.json" "$evidence/agent-result.json" <<'PY'
import json, sys
sys.path.insert(0, "scripts/agent-client-e2e")
from sanitize import redact
data = json.load(open(sys.argv[1], encoding="utf-8"))
text = redact(json.dumps(data, ensure_ascii=False, indent=2))
open(sys.argv[2], "w", encoding="utf-8").write(text + "\n")
PY
  fi

  say "[$client] 独立校验（DB 只读 + 匿名 dist 下载 SHA）"
  local validate_rc=0
  python3 "$ROOT/scripts/agent-client-e2e/validate.py" --client "$client" \
    --state-file "$state" --workdir "$dir/work" --evidence-dir "$evidence" \
    --oauth-log "$evidence/oauth.json" --yajid-log "$GA_YAJID_LOG" \
    --scratch-dir "$dir/scratch" >>"$dir/agent-run.log" 2>&1 || validate_rc=$?
  local scan_rc=0
  python3 "$ROOT/scripts/agent-client-e2e/scan_secrets.py" --dir "$evidence" >"$evidence/scan-secrets.txt" 2>&1 || scan_rc=$?
  cat "$evidence/scan-secrets.txt" >>"$dir/agent-run.log" 2>/dev/null || true
  if [[ $scan_rc -ne 0 ]]; then
    echo "[$client] 证据凭据扫描失败（见 $evidence/scan-secrets.txt）" >&2
  fi
  cp -f "$dir/agent-run.log" "$evidence/run.log" 2>/dev/null || true
  cp -f "$dir/build-facts.txt" "$evidence/build-facts.txt" 2>/dev/null || true

  cleanup_client_auth "$client" "$dir"
  if [[ "$KEEP" == "1" ]]; then
    echo "[$client] 保留隔离栈：STATE_FILE=$state"
  else
    say "[$client] down 隔离栈"
    bash "$ROOT/scripts/ga-isolated-stack.sh" down --state "$state" >/dev/null 2>&1 || true
  fi
  CURRENT_STATE=""
  CURRENT_CLIENT=""
  CURRENT_WORKDIR=""

  local result="FAIL"
  [[ -f "$evidence/result.json" ]] && result="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["result"])' "$evidence/result.json" 2>/dev/null || echo FAIL)"
  [[ $scan_rc -ne 0 ]] && result="FAIL"
  say "[$client] 结果：${result}（证据：${evidence}）"
  [[ "$result" == "PASS" ]] && return 0
  [[ "$result" == "BLOCKED" ]] && return 3
  return 1
}

overall=0
results=()
for c in cc codex; do
  case "$CLIENTS" in both) : ;; "$c") : ;; *) continue ;; esac
  run_one_client "$c"
  rc=$?
  results+=("$c:$rc")
  [[ $rc -ne 0 ]] && overall=1
done

python3 - "$EVIDENCE_ROOT" "${results[@]}" <<'PY'
import json, os, sys
root, *items = sys.argv[1:]
summary = {"generatedAt": None, "clients": []}
import datetime
summary["generatedAt"] = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
for item in items:
    client, rc = item.split(":", 1)
    path = os.path.join(root, client, "result.json")
    entry = {"client": client, "harnessExit": int(rc)}
    if os.path.exists(path):
        data = json.load(open(path, encoding="utf-8"))
        entry.update({k: data.get(k) for k in ("result", "clientVersion", "mcpProtocolVersion", "instance", "checksPassed", "checksFailed")})
        entry["evidence"] = os.path.join(root, client)
    summary["clients"].append(entry)
json.dump(summary, open(os.path.join(root, "summary.json"), "w", encoding="utf-8"), ensure_ascii=False, indent=2)
print(json.dumps(summary, ensure_ascii=False, indent=2))
PY

python3 "$ROOT/scripts/agent-client-e2e/record_candidate_metadata.py" --phase final \
  --transport http --evidence-root "$EVIDENCE_ROOT" --work-root "$WORK_ROOT" \
  >"$EVIDENCE_ROOT/metadata-final.log" 2>&1 || true

say "全部完成：overall=${overall}；workRoot=${WORK_ROOT}"
exit "$overall"
