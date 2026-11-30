#!/usr/bin/env bash
# 对 docker compose 容器栈做真实验收：前端静态 / SPA 回退 / 缓存、会话与登录、
# seed 数据、MCP 经 nginx 的代理、预览票据；任一项失败返回非零。
#
# 依赖：curl、python3；若本机有 Go，还会额外运行 backend 的完整 yaji-smoke
# （HTTP + MCP 32 项，可用 YAJI_SMOKE_FULL=0 跳过）。
#
# 环境变量：
#   YAJI_SMOKE_BASE_URL     默认 http://localhost:18080（必须与 PUBLIC_ORIGIN 一致）
#   YAJI_PREVIEW_BASE_URL   默认 http://127.0.0.1:18081
#   YAJI_DEV_PASSWORD       默认 yaji-dev-only（仅本地开发）
#   YAJI_SMOKE_FULL         auto|1|0，默认 auto（有 Go 就跑完整 smoke）
#
# 注意：yaji-smoke 会创建并清理 smoke-* 临时账号/作品；审计记录保留。
set -uo pipefail
cd "$(dirname "$0")/.."
ROOT="$(pwd)"

BASE_URL="${YAJI_SMOKE_BASE_URL:-http://localhost:18080}"
BASE_URL="${BASE_URL%/}"
PREVIEW_BASE_URL="${YAJI_PREVIEW_BASE_URL:-http://127.0.0.1:18081}"
PREVIEW_BASE_URL="${PREVIEW_BASE_URL%/}"
DEV_PASSWORD="${YAJI_DEV_PASSWORD:-yaji-dev-only}"
FULL_SMOKE="${YAJI_SMOKE_FULL:-auto}"

PASS=0
FAIL=0
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
COOKIES="$TMP/cookies.txt"
: >"$COOKIES"

ok() { PASS=$((PASS + 1)); printf 'PASS  %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL  %s：%s\n' "$1" "$2" >&2; }
section() { printf '\n== %s ==\n' "$1"; }

json_val() { # json_val <file> <dotted.path>
  python3 - "$1" "$2" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        cur = json.load(fh)
except Exception:
    sys.exit(1)
for part in sys.argv[2].split("."):
    if part == "":
        continue
    if isinstance(cur, list):
        cur = cur[int(part)]
    elif isinstance(cur, dict):
        cur = cur.get(part)
    else:
        cur = None
    if cur is None:
        break
if isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
elif cur is None:
    print("")
else:
    print(cur)
PY
}

http_get() { # http_get <outfile> <url> [curl args...]
  local out="$1" url="$2"
  shift 2
  local code
  code=$(curl -sS -o "$out" -w '%{http_code}' --max-time 30 "$@" "$url" 2>/dev/null) || code="000"
  printf '%s' "$code"
}

http_post_json() { # http_post_json <outfile> <url> <json> [curl args...]
  local out="$1" url="$2" body="$3"
  shift 3
  local code
  code=$(curl -sS -o "$out" -w '%{http_code}' --max-time 60 \
    -H 'Content-Type: application/json' -X POST --data "$body" "$@" "$url" 2>/dev/null) || code="000"
  printf '%s' "$code"
}

json_body() { python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$1" "$2"; }

printf '雅集 docker stack 验收：%s（预览 %s）\n' "$BASE_URL" "$PREVIEW_BASE_URL"

# ---------- 1. 前端静态、SPA 回退与缓存 ----------
section "前端静态 / SPA 回退 / 缓存"

code=$(http_get "$TMP/index.html" "$BASE_URL/")
if [[ "$code" == "200" ]] && grep -q 'id="root"' "$TMP/index.html"; then
  ok "前端 / 返回 200 且包含 SPA 挂载点"
else
  bad "前端 /" "HTTP ${code}（是否已 make docker-up？）"
fi

code=$(http_get "$TMP/spa.html" "$BASE_URL/works/docker-smoke-not-a-real-route")
if [[ "$code" == "200" ]] && grep -q 'id="root"' "$TMP/spa.html"; then
  ok "SPA try_files 回退到 index.html（/works/... 200）"
else
  bad "SPA try_files 回退" "HTTP ${code}"
fi

code=$(http_get "$TMP/cover.svg" "$BASE_URL/covers/ridge.svg")
if [[ "$code" == "200" ]] && grep -q '<svg' "$TMP/cover.svg"; then
  ok "/covers 由前端静态提供（未代理到后端）"
else
  bad "/covers 静态资源" "HTTP ${code}"
fi

asset="$(grep -oE '/assets/[A-Za-z0-9._-]+\.(js|css)' "$TMP/index.html" 2>/dev/null | head -n 1 || true)"
if [[ -n "$asset" ]]; then
  code=$(http_get "$TMP/asset.bin" "$BASE_URL$asset" -D "$TMP/asset.headers")
  if [[ "$code" == "200" ]] && grep -qi '^cache-control:.*immutable' "$TMP/asset.headers"; then
    ok "hashed asset 长缓存（${asset}）"
  else
    bad "hashed asset 长缓存" "HTTP ${code}，缺少 immutable Cache-Control"
  fi
else
  bad "hashed asset 长缓存" "index.html 中找不到 /assets/*.js|css"
fi

# ---------- 1.1 Agent 接入静态入口 ----------
section "Agent 接入 / llms.txt / 接入包"

code=$(http_get "$TMP/connect.html" "$BASE_URL/connect")
if [[ "$code" == "200" ]] && grep -q 'id="root"' "$TMP/connect.html"; then
  ok "Agent 接入页 /connect 由 SPA 提供"
else
  bad "Agent 接入页" "HTTP ${code}"
fi

code=$(curl -sS -D "$TMP/llms.headers" -o "$TMP/llms.txt" -w '%{http_code}' --max-time 30 "$BASE_URL/llms.txt" 2>/dev/null) || code="000"
if [[ "$code" == "200" ]] && grep -Fq 'yaji_whoami' "$TMP/llms.txt" && grep -Fq 'claude mcp add' "$TMP/llms.txt" && grep -Fq 'codex mcp add' "$TMP/llms.txt" && grep -qi '^content-type: text/plain; charset=utf-8' "$TMP/llms.headers"; then
  ok "llms.txt 返回 UTF-8 text/plain 与客户端接入指引"
else
  bad "llms.txt" "HTTP ${code}、缺少 charset 或关键内容"
fi

code=$(curl -sS -o "$TMP/yaji-agent-kit.zip" -w '%{http_code}' --max-time 30 "$BASE_URL/agent-kit/yaji-agent-kit.zip" 2>/dev/null) || code="000"
if [[ "$code" == "200" ]] && [[ "$(head -c 2 "$TMP/yaji-agent-kit.zip")" == "PK" ]]; then
  ok "Agent 接入包 ZIP 可下载"
else
  bad "Agent 接入包" "HTTP ${code} 或不是 ZIP"
fi

code=$(http_get "$TMP/llm-alias.html" "$BASE_URL/llm.txt")
if [[ "$code" == "404" ]]; then
  ok "非标准 /llm.txt 明确 404（不会回退成 index.html）"
else
  bad "/llm.txt" "HTTP ${code}，非约定路径应删除"
fi

# ---------- 2. 会话 / 登录 / seed 数据 ----------
section "会话 / 登录 / seed 数据"

code=$(http_get "$TMP/session.json" "$BASE_URL/api/auth/session")
mode="$(json_val "$TMP/session.json" "instance.mode" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ "$mode" == "intranet" ]] && [[ -n "$(json_val "$TMP/session.json" "instance" 2>/dev/null || true)" ]]; then
  ok "GET /api/auth/session 经代理返回 200（mode=intranet）"
else
  bad "GET /api/auth/session" "HTTP ${code}，instance.mode=${mode:-<空>}"
fi

login_body="$(json_body linjian "$DEV_PASSWORD")"
code=$(http_post_json "$TMP/login.json" "$BASE_URL/api/auth/login" "$login_body" -c "$COOKIES" -b "$COOKIES")
login_user="$(json_val "$TMP/login.json" "user.username" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ "$login_user" == "linjian" ]]; then
  ok "开发账号 linjian 登录成功（seed 已执行）"
else
  bad "linjian 登录" "HTTP ${code}，user.username=${login_user:-<空>}；先执行 make docker-seed"
fi

CSRF="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$COOKIES")"
if [[ -n "$CSRF" ]]; then
  ok "登录返回 yaji_csrf Cookie"
else
  bad "yaji_csrf Cookie" "Cookie jar 中没有 yaji_csrf；后续写请求无法带 CSRF"
fi

code=$(http_get "$TMP/me.json" "$BASE_URL/api/me" -b "$COOKIES")
me_user="$(json_val "$TMP/me.json" "user.username" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ "$me_user" == "linjian" ]]; then
  ok "GET /api/me 会话有效"
else
  bad "GET /api/me" "HTTP ${code}，user.username=${me_user:-<空>}"
fi

code=$(http_get "$TMP/my-works.json" "$BASE_URL/api/me/works" -b "$COOKIES")
my_count="$(json_val "$TMP/my-works.json" "items" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
if [[ "$code" == "200" ]] && [[ "${my_count:-0}" -gt 0 ]]; then
  ok "seed 数据可见：linjian 名下作品 ${my_count} 件"
else
  bad "seed 数据（/api/me/works）" "HTTP ${code}，作品数 ${my_count:-0}"
fi

code=$(http_get "$TMP/works.json" "$BASE_URL/api/works?limit=50")
discover_count="$(json_val "$TMP/works.json" "items" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
if [[ "$code" == "200" ]] && [[ "${discover_count:-0}" -gt 0 ]]; then
  ok "公开发现流返回 ${discover_count} 件作品"
else
  bad "公开发现流 /api/works" "HTTP ${code}，作品数 ${discover_count:-0}"
fi

# ---------- 2.1 传输票据日志脱敏 ----------
section "传输票据日志脱敏"

pair="$(python3 - "$TMP/my-works.json" <<'PY'
import json,sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        data=json.load(fh)
except Exception:
    sys.exit(0)
for item in data.get("items", []):
    if isinstance(item, dict) and item.get("visibleVersionId"):
        print(str(item.get("id",""))+"|"+str(item["visibleVersionId"]))
        break
PY
)"
work_id="${pair%%|*}"
version_id="${pair##*|}"
if [[ -z "$work_id" || -z "$version_id" || "$work_id" == "$version_id" ]]; then
  bad "传输日志脱敏" "缺少带已发布固定版的作品"
else
  enc_work="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$work_id")"
  enc_ver="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$version_id")"
  code=$(http_post_json "$TMP/dl-ticket.json" "$BASE_URL/api/works/$enc_work/versions/$enc_ver/download-ticket" '{}' -b "$COOKIES" -H "X-CSRF-Token: $CSRF")
  dl_url="$(json_val "$TMP/dl-ticket.json" "url" 2>/dev/null || true)"
  if [[ "$code" == "200" && -n "$dl_url" ]]; then
    dl_token="${dl_url##*/}"
    curl -sS -o /dev/null --max-time 30 -b "$COOKIES" "$dl_url" >/dev/null 2>&1 || true
    sleep 0.5
    nginx_logs="$(docker compose --profile stack logs --no-color --tail=300 frontend 2>/dev/null || true)"
    if [[ -n "$nginx_logs" ]] && printf '%s' "$nginx_logs" | grep -Fq "$dl_token"; then
      bad "传输票据日志" "nginx 日志包含完整下载票据"
    elif [[ -n "$nginx_logs" ]] && printf '%s' "$nginx_logs" | grep -Fq 'downloads/[redacted]'; then
      ok "nginx 访问日志只记录脱敏后的传输路径"
    else
      bad "传输票据日志" "未在 nginx 日志中看到脱敏记录"
    fi
  else
    bad "传输票据日志" "创建下载票据失败 HTTP ${code}"
  fi
fi

# ---------- 3. MCP 经 nginx 代理 ----------
section "MCP 代理"

mcp_init='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"docker-smoke","version":"0.1"}}}'
code=$(http_post_json "$TMP/mcp-init.json" "$BASE_URL/mcp" "$mcp_init" \
  -H 'Accept: application/json, text/event-stream' -D "$TMP/mcp-init.headers")
if [[ "$code" == "401" ]] && grep -qi '^www-authenticate:.*resource_metadata=' "$TMP/mcp-init.headers"; then
  ok "MCP 未授权 initialize 经 nginx 返回 401 + WWW-Authenticate resource_metadata"
else
  bad "MCP 未授权 initialize" "HTTP ${code}，缺少期望的 WWW-Authenticate"
fi
# 认证后的 initialize / tools/list 由下节完整 yaji-smoke 覆盖；此处不伪造令牌。

# ---------- 4. 独立预览站与预览票据 ----------
section "独立预览站 / 预览票据"

code=$(http_get "$TMP/pv-health.json" "$PREVIEW_BASE_URL/healthz")
pv_enabled="$(json_val "$TMP/pv-health.json" "previewEnabled" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ "$pv_enabled" == "True" || "$pv_enabled" == "true" ]]; then
  ok "预览站 ${PREVIEW_BASE_URL}/healthz 正常"
else
  bad "预览站 healthz" "HTTP ${code}，previewEnabled=${pv_enabled:-<空>}"
fi

target="$(python3 - "$TMP/works.json" <<'PY' 2>/dev/null || true
import json, sys
with open(sys.argv[1], encoding="utf-8") as fh:
    data = json.load(fh)
for work in data.get("items", []):
    if work.get("previewAvailable") and work.get("recommendedVersionId"):
        print(work["id"], work["recommendedVersionId"])
        break
PY
)"
if [[ -n "$target" ]]; then
  read -r work_id version_id <<<"$target"
  code=$(http_post_json "$TMP/ticket.json" \
    "$BASE_URL/api/works/${work_id}/versions/${version_id}/preview-ticket" '{}' \
    -b "$COOKIES" -H "X-CSRF-Token: ${CSRF}")
  preview_url="$(json_val "$TMP/ticket.json" "url" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ -n "$preview_url" ]]; then
    ok "创建预览票据成功（work=${work_id} version=${version_id}）"
    code=$(http_get "$TMP/preview.html" "$preview_url" -D "$TMP/preview.headers")
    if [[ "$code" == "200" ]] && grep -qi '^content-security-policy:.*sandbox allow-scripts' "$TMP/preview.headers" \
       && grep -qi '^cache-control:.*no-store' "$TMP/preview.headers"; then
      ok "票据 URL 可取回预览内容（CSP sandbox + no-store）"
    else
      bad "预览票据访问" "HTTP ${code}，CSP/no-store 不符"
    fi
  else
    bad "创建预览票据" "HTTP ${code}，url=${preview_url:-<空>}"
  fi
else
  bad "预览票据" "没有 previewAvailable 的 seed 作品；先执行 make docker-seed"
fi

# ---------- 5. 完整 yaji-smoke（可选） ----------
section "完整 yaji-smoke（HTTP + MCP 32 项）"
run_full=0
case "$FULL_SMOKE" in
  0) printf 'SKIP  按 YAJI_SMOKE_FULL=0 跳过完整 smoke\n' ;;
  1) run_full=1 ;;
  auto) command -v go >/dev/null 2>&1 && run_full=1 || printf 'SKIP  未找到 go，跳过完整 smoke（可安装 Go 或设置 YAJI_SMOKE_FULL=1）\n' ;;
  *) printf 'SKIP  未知 YAJI_SMOKE_FULL=%s\n' "$FULL_SMOKE" ;;
esac

if [[ "$run_full" == "1" ]]; then
  if (cd "$ROOT/backend" && \
      YAJI_SMOKE_BASE_URL="$BASE_URL" \
      YAJI_PREVIEW_BASE_URL="$PREVIEW_BASE_URL" \
      YAJI_DEV_PASSWORD="$DEV_PASSWORD" \
      go run ./cmd/yaji-smoke "$@"); then
    ok "完整 yaji-smoke 通过（HTTP + OAuth + MCP + 票据全链路）"
  else
    bad "完整 yaji-smoke" "见上方失败项"
  fi
fi

printf '\n结果：PASS %d / FAIL %d\n' "$PASS" "$FAIL"
if ((FAIL > 0)); then
  printf '容器栈验收未通过；排查：docker compose --profile stack ps && docker compose --profile stack logs app frontend\n' >&2
  exit 1
fi
printf '容器栈验收通过：%s\n' "$BASE_URL"
