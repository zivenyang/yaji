#!/usr/bin/env bash
# 对 docker compose 容器栈做 P1 真实验收：前端静态 / SPA 回退 / 缓存、会话与登录、
# seed 数据、P1 公开契约（默认版本/包解析/归档可见/下架边界）、tarball 摘要、
# 只读 Registry、MCP 经 nginx 的代理、预览票据；任一项失败返回非零。
#
# P1 契约以 docs/api-contract.md §10 为准：首次公开 200（无审批）、
# @owner/slug 解析、归档默认可见、作品级收藏、确定性 tarball、只读 Registry。
# 本脚本不使用 SKIP 冒充通过；唯一允许的"跳过"是可选完整 smoke（无 Go 时），
# 且会明确打印 SKIP，不增加 PASS 计数。
#
# 依赖：curl、python3；若本机有 Go，还会额外运行 backend 的完整 yaji-smoke
# （HTTP + 带认证 MCP 全链路，可用 YAJI_SMOKE_FULL=0 跳过）。
#
# 环境变量：
#   YAJI_SMOKE_BASE_URL     默认 http://localhost:18080（必须与 PUBLIC_ORIGIN 一致）
#   YAJI_PREVIEW_BASE_URL   默认 http://127.0.0.1:18081
#   YAJI_SMOKE_FULL         auto|1|0，默认 auto（有 Go 就跑完整 smoke）
#
# 注意：yaji-smoke 使用三份隔离平台测试会话，仅创建并清理临时作品；审计记录保留。
set -uo pipefail
cd "$(dirname "$0")/.."
ROOT="$(pwd)"

BASE_URL="${YAJI_SMOKE_BASE_URL:-http://localhost:18080}"
BASE_URL="${BASE_URL%/}"
PREVIEW_BASE_URL="${YAJI_PREVIEW_BASE_URL:-http://127.0.0.1:18081}"
PREVIEW_BASE_URL="${PREVIEW_BASE_URL%/}"
# P1-06 隔离默认：必须显式指定一次性 docker project，且该 project 正在运行；
# 拒绝"默认项目名/共享栈"静默验收。
DOCKER_SMOKE_PROJECT="${YAJI_DOCKER_SMOKE_PROJECT:-}"
if [[ -z "$DOCKER_SMOKE_PROJECT" ]]; then
  printf 'FAIL  ISOLATION_REQUIRED：必须显式 YAJI_DOCKER_SMOKE_PROJECT=<一次性 compose project>（默认拒绝共享栈）\n' >&2
  exit 2
fi
if ! docker ps --format '{{.Names}}' 2>/dev/null | grep -qx "${DOCKER_SMOKE_PROJECT}-frontend-1"; then
  printf 'FAIL  project 未运行：%s（期望容器 %s-frontend-1）\n' "$DOCKER_SMOKE_PROJECT" "$DOCKER_SMOKE_PROJECT" >&2
  exit 2
fi
for origin in "$BASE_URL" "$PREVIEW_BASE_URL"; do
  case "$origin" in
    https://127.0.0.1:*|https://localhost:*|http://127.0.0.1:*|http://localhost:*) ;;
    *) printf 'FAIL  TARGET_REJECTED：非本机目标 %s（docker-smoke 仅限一次性本机隔离栈）\n' "$origin" >&2; exit 2 ;;
  esac
done
# R-05：在第一条带凭据/写请求前校验 project↔目标端口↔会话实例 ID。
DOCKER_EXPECT_INSTANCE="${YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID:-}"
if [[ -z "$DOCKER_EXPECT_INSTANCE" ]]; then
  printf 'FAIL  ISOLATION_REQUIRED：必须显式 YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID（R-05 外层实例校验）\n' >&2
  exit 2
fi
frontend_port="$(docker port "${DOCKER_SMOKE_PROJECT}-frontend-1" 80/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
app_port="$(docker port "${DOCKER_SMOKE_PROJECT}-app-1" 8089/tcp 2>/dev/null | awk -F: 'NF>1{print $NF; exit}')"
if [[ -z "$frontend_port" || -z "$app_port" ]]; then
  printf 'FAIL  PROJECT_PORT_UNRESOLVED：project %s 缺少 80/8089 published port（R-05）\n' "$DOCKER_SMOKE_PROJECT" >&2
  exit 2
fi
python3 - "$BASE_URL" "$PREVIEW_BASE_URL" "$frontend_port" "$app_port" <<'PY'
import sys, urllib.parse
base, preview, fport, aport = sys.argv[1:5]
def port_of(raw):
    u=urllib.parse.urlsplit(raw)
    return u.port or (443 if u.scheme=="https" else 80)
if urllib.parse.urlsplit(base).scheme!="https" and port_of(base) != int(fport):
    print(f"FAIL  PROJECT_TARGET_MISMATCH：BASE_URL 端口 {port_of(base)} != project frontend 映射 {fport}（R-05）", file=sys.stderr)
    raise SystemExit(2)
if urllib.parse.urlsplit(preview).scheme!="https" and port_of(preview) != int(aport):
    print(f"FAIL  PROJECT_TARGET_MISMATCH：PREVIEW URL 端口 {port_of(preview)} != project app 映射 {aport}（R-05）", file=sys.stderr)
    raise SystemExit(2)
PY
if [[ $? -ne 0 ]]; then exit 2; fi
if [[ "$BASE_URL" == https://* ]]; then
  actual_origin="$(docker exec "$DOCKER_SMOKE_PROJECT-app-1" printenv YAJI_PUBLIC_ORIGIN)"
  [[ "$actual_origin" == "$BASE_URL" ]] || { echo 'HTTPS origin 与项目配置不符'; exit 2; }
fi
if [[ "$PREVIEW_BASE_URL" == https://* ]]; then
  [[ "$(docker exec "$DOCKER_SMOKE_PROJECT-app-1" printenv YAJI_PREVIEW_BASE_URL)" == "$PREVIEW_BASE_URL" ]] || exit 2
fi
session_json="$(mktemp)"
code="$(curl -sS --max-redirs 0 -o "$session_json" -w '%{http_code}' --max-time 10 "$BASE_URL/api/auth/session" 2>/dev/null || true)"
actual_inst="$(python3 - "$session_json" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1],encoding="utf-8")); print((d.get("instance") or {}).get("id") or "")
except Exception: print("")
PY
)"
if [[ "$code" != "200" || -z "$actual_inst" ]]; then
  printf 'FAIL  SESSION_UNREADABLE：外层实例预检失败 HTTP=%s（R-05；未登录/未写）\n' "$code" >&2
  exit 2
fi
if [[ "$actual_inst" != "$DOCKER_EXPECT_INSTANCE" ]]; then
  printf 'FAIL  ISOLATION_INSTANCE_MISMATCH：project %s 实际实例 %s，期望 %s（R-05；未登录/未写）\n' "$DOCKER_SMOKE_PROJECT" "$actual_inst" "$DOCKER_EXPECT_INSTANCE" >&2
  exit 2
fi
rm -f "$session_json"
SMOKE_ALLOWED="${YAJI_SMOKE_ALLOWED_ORIGINS:-}"
SMOKE_INSTANCE="${YAJI_SMOKE_EXPECT_INSTANCE_ID:-}"
FULL_SMOKE="${YAJI_SMOKE_FULL:-auto}"

PASS=0
FAIL=0
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
COOKIES="$TMP/cookies.txt"
: >"$COOKIES"

ok() { PASS=$((PASS + 1)); printf 'PASS  %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL  %s：%s\n' "$1" "$2" >&2; }
skip() { printf 'SKIP  %s：%s\n' "$1" "$2"; }
section() { printf '\n== %s ==\n' "$1"; }

json_val() { # json_val <file> <dotted.path>；数组用数字下标
  python3 - "$1" "$2" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        cur = json.load(fh)
except Exception:
    sys.exit(1)
missing=False
for part in sys.argv[2].split("."):
    if part == "":
        continue
    if isinstance(cur, list):
        try:
            cur = cur[int(part)]
        except Exception:
            sys.exit(1)
    elif isinstance(cur, dict):
        if part not in cur:
            sys.exit(1)
        cur = cur.get(part)
    else:
        sys.exit(1)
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

json_has() { # 路径存在即为真（含 null）
  python3 - "$1" "$2" <<'PY'
import json,sys
try:
    cur=json.load(open(sys.argv[1],encoding="utf-8"))
except Exception:
    sys.exit(1)
for part in sys.argv[2].split("."):
    if part=="":
        continue
    if isinstance(cur,list):
        try: cur=cur[int(part)]
        except Exception: sys.exit(1)
    elif isinstance(cur,dict):
        if part not in cur: sys.exit(1)
        cur=cur[part]
    else:
        sys.exit(1)
sys.exit(0)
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


# pick_public_work <works.json>：输出 work_id|version_id|owner|slug|default_semver
pick_public_work() {
  python3 - "$1" <<'PY'
import json,sys
try:
    data=json.load(open(sys.argv[1],encoding='utf-8'))
except Exception:
    sys.exit(1)
for work in data.get("items", []):
    pkg=str(work.get("packageName") or "")
    if not pkg.startswith("@") or "/" not in pkg:
        continue
    ver=work.get("defaultVersionId") or ""
    if not ver:
        continue
    owner, slug = pkg[1:].split("/", 1)
    latest=work.get("latestVersion") or {}
    semver=str(latest.get("semver") or "")
    print("|".join([str(work.get("id","")), str(ver), owner, slug, semver]))
    break
PY
}

pick_preview_work() { # 输出 work_id|version_id
  python3 - "$1" <<'PY'
import json,sys
try:
    data=json.load(open(sys.argv[1],encoding="utf-8"))
except Exception:
    sys.exit(1)
for work in data.get("items", []):
    if work.get("previewAvailable") is True and work.get("defaultVersionId"):
        print(str(work.get("id",""))+"|"+str(work["defaultVersionId"]))
        break
PY
}

printf '雅集 P1 docker stack 验收：%s（预览 %s）\n' "$BASE_URL" "$PREVIEW_BASE_URL"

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

# ---------- 2. Agent 接入 / llms.txt / 接入包 ----------
section "Agent 接入 / llms.txt / 接入包"

code=$(http_get "$TMP/connect.html" "$BASE_URL/connect")
if [[ "$code" == "200" ]] && grep -q 'id="root"' "$TMP/connect.html"; then
  ok "Agent 接入页 /connect 由 SPA 提供"
else
  bad "Agent 接入页" "HTTP ${code}"
fi

code=$(curl -sS -D "$TMP/llms.headers" -o "$TMP/llms.txt" -w '%{http_code}' --max-time 30 "$BASE_URL/llms.txt" 2>/dev/null) || code="000"
if [[ "$code" == "200" ]] && grep -Fq 'yaji_whoami' "$TMP/llms.txt" \
  && grep -Fq 'yaji_get_package' "$TMP/llms.txt" \
  && grep -Fq 'yaji_archive_work' "$TMP/llms.txt" \
  && grep -Fq 'claude mcp add' "$TMP/llms.txt" \
  && grep -Fq 'codex mcp add' "$TMP/llms.txt" \
  && grep -qi '^content-type: text/plain; charset=utf-8' "$TMP/llms.headers"; then
  ok "llms.txt 返回 UTF-8 text/plain 且含 P1 工具与客户端接入指引"
else
  bad "llms.txt" "HTTP ${code}、缺少 charset 或 P1 工具/接入指引"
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

# ---------- 3. 会话 / 登录 / seed 数据 ----------
section "会话 / 登录 / seed 数据"

code=$(http_get "$TMP/session.json" "$BASE_URL/api/auth/session")
mode="$(json_val "$TMP/session.json" "instance.mode" 2>/dev/null || true)"
publish_review="$(json_val "$TMP/session.json" "instance.publishReview" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ "$mode" == "intranet" ]]; then
  ok "GET /api/auth/session 经代理返回 200（mode=intranet）"
else
  bad "GET /api/auth/session" "HTTP ${code}，instance.mode=${mode:-<空>}"
fi
if [[ "$publish_review" == "auto" ]]; then
  ok "会话暴露 P1 发布模式 publishReview=auto（默认放行）"
else
  bad "instance.publishReview" "期望 auto，实际 ${publish_review:-<空>}"
fi

[[ "$BASE_URL" == https://* ]] || { echo "需要 HTTPS 隔离测试实例"; exit 1; }
python3 - "${YAJI_SMOKE_OWNER_SESSION_FILE:?需要登录后的专用 Netscape Cookie 文件}" "$COOKIES" "$BASE_URL" <<'PYCOOKIE' || exit 2
import os, stat, sys, urllib.parse
src, dst, origin = sys.argv[1:]
info = os.lstat(src)
if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
    raise SystemExit("需要仅本人可读的 Cookie 文件")
with open(src) as f, open(dst, 'w') as out:
    print('# Netscape HTTP Cookie File',file=out)
    for line in f:
        fields = line.removeprefix('#HttpOnly_').rstrip().split('\t')
        if len(fields)==7 and fields[:4]==[urllib.parse.urlsplit(origin).hostname,'FALSE','/','TRUE'] and fields[5] in ('yaji_session','yaji_csrf'):
            out.write(line)
PYCOOKIE
CSRF="$(awk '$6 == "yaji_csrf" { v = $7 } END { print v }' "$COOKIES")"
if [[ -n "$CSRF" ]]; then
  ok "登录返回 yaji_csrf Cookie"
else
  bad "yaji_csrf Cookie" "Cookie jar 中没有 yaji_csrf；后续写请求无法带 CSRF"
fi

code=$(http_get "$TMP/me.json" "$BASE_URL/api/me" -b "$COOKIES")
me_user="$(json_val "$TMP/me.json" "user.username" 2>/dev/null || true)"
if [[ "$code" == "200" ]] && [[ -n "$me_user" ]]; then
  ok "GET /api/me 会话有效"
else
  bad "GET /api/me" "HTTP ${code}，user.username=${me_user:-<空>}"
fi

code=$(http_get "$TMP/my-works.json" "$BASE_URL/api/me/works" -b "$COOKIES")
my_count="$(json_val "$TMP/my-works.json" "items" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
if [[ "$code" == "200" ]] && [[ "${my_count:-0}" -gt 0 ]]; then
  ok "平台成员 名下作品 ${my_count} 件"
else
  bad "请先以平台验收账号创建至少一件作品（/api/me/works）" "HTTP ${code}，作品数 ${my_count:-0}"
fi

# P3 运营统计主路径（容器内 0014 + worker + HTTP/CSV）。
code=$(http_get "$TMP/account-analytics.json" "$BASE_URL/api/me/analytics?range=7d" -b "$COOKIES")
tz="$(json_val "$TMP/account-analytics.json" "timezone" 2>/dev/null || true)"
series_len="$(json_val "$TMP/account-analytics.json" "series" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
if [[ "$code" == "200" ]] && [[ "$tz" == "UTC" ]] && [[ "${series_len:-0}" == "7" ]]; then
  ok "P3 账户统计 GET /api/me/analytics?range=7d（UTC、7 行零填充）"
else
  bad "P3 账户统计" "HTTP ${code}，timezone=${tz:-<空>}，series=${series_len:-0}"
fi
p3_work_id="$(json_val "$TMP/my-works.json" "items.0.id" 2>/dev/null || true)"
if [[ -n "$p3_work_id" ]]; then
  code=$(http_get "$TMP/work-analytics.json" "$BASE_URL/api/works/${p3_work_id}/analytics?range=7d" -b "$COOKIES")
  recent_len="$(json_val "$TMP/work-analytics.json" "recent" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
  if [[ "$code" == "200" ]] && [[ "${recent_len:-0}" == "30" ]]; then
    ok "P3 作品统计 /api/works/{id}/analytics?range=7d（recent 固定 30 行）"
  else
    bad "P3 作品统计" "HTTP ${code}，recent=${recent_len:-0}"
  fi
  code=$(http_get "$TMP/work-analytics.csv" "$BASE_URL/api/works/${p3_work_id}/analytics/export.csv?range=7d" -b "$COOKIES")
  if [[ "$code" == "200" ]] && head -c 120 "$TMP/work-analytics.csv" | grep -q '^work_id,work_title,day,views,viewers,previews,installs'; then
    ok "P3 作品 CSV 列冻结"
  else
    bad "P3 作品 CSV" "HTTP ${code} 或表头不符"
  fi
else
  bad "P3 作品统计" "平台验收账号下没有可用于统计的作品 ID"
fi
code=$(http_get "$TMP/health.json" "$BASE_URL/healthz")
health_analytics="$(json_val "$TMP/health.json" "analytics.enabled" 2>/dev/null || true)"
if [[ "$health_analytics" == "true" || "$health_analytics" == "True" ]]; then
  ok "P3 /healthz analytics.enabled=true（worker 已接线）"
else
  bad "P3 /healthz analytics" "analytics.enabled=${health_analytics:-<空>}"
fi

code=$(http_get "$TMP/works.json" "$BASE_URL/api/works?limit=50")
discover_count="$(json_val "$TMP/works.json" "items" 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
if [[ "$code" == "200" ]] && [[ "${discover_count:-0}" -gt 0 ]]; then
  ok "公开发现流返回 ${discover_count} 件作品"
else
  bad "公开发现流 /api/works" "HTTP ${code}，作品数 ${discover_count:-0}"
fi

# ---------- 4. P1 公开契约：卡片字段 / 包解析 / 默认版本 ----------
section "P1 公开契约：卡片 / 包解析 / 默认版本"

target="$(pick_public_work "$TMP/works.json" 2>/dev/null || true)"
if [[ -z "$target" ]]; then
  bad "P1 发现流卡片" "缺少含 packageName+defaultVersionId 的公开作品"
else
  IFS='|' read -r work_id version_id owner slug default_semver <<<"$target"
  enc_owner="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$owner")"
  enc_slug="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$slug")"
  enc_work="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$work_id")"

  card="$(python3 - "$TMP/works.json" "$work_id" <<'PY'
import json,sys
data=json.load(open(sys.argv[1],encoding="utf-8"))
for w in data.get("items", []):
    if w.get("id")==sys.argv[2]:
        print(json.dumps(w, ensure_ascii=False))
        break
PY
)"
  echo "$card" >"$TMP/card.json"
  state="$(json_val "$TMP/card.json" "state" 2>/dev/null || true)"
  archived_flag="$(json_val "$TMP/card.json" "archived" 2>/dev/null || true)"
  if [[ "$state" == "active" ]] && [[ "$archived_flag" == "False" || "$archived_flag" == "false" ]]; then
    ok "WorkCard 含 state/archived（公开作品 state=active）"
  else
    bad "WorkCard state/archived" "state=${state:-<空>} archived=${archived_flag:-<空>}"
  fi
  if json_has "$TMP/card.json" "recommendedVersionId" || json_has "$TMP/card.json" "visibleVersionId"; then
    bad "WorkCard 旧字段" "仍返回 recommendedVersionId/visibleVersionId"
  else
    ok "WorkCard 不再返回 recommendedVersionId/visibleVersionId"
  fi
  if json_has "$TMP/card.json" "moderation"; then
    ok "WorkCard 含 moderation 状态"
  else
    bad "WorkCard moderation" "缺少 moderation 字段"
  fi

  # 固定版/默认版读取。
  code=$(http_get "$TMP/detail.json" "$BASE_URL/api/works/$enc_work?version=$version_id")
  v_id="$(json_val "$TMP/detail.json" "version.id" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ "$v_id" == "$version_id" ]]; then
    ok "作品详情固定版读取成功（work=${work_id} version=${version_id}）"
  else
    bad "作品详情固定版" "HTTP ${code}，version.id=${v_id:-<空>}"
  fi
  code=$(http_get "$TMP/detail-missing.json" "$BASE_URL/api/works/$enc_work?version=9.9.9")
  if [[ "$code" == "404" ]] && [[ "$(json_val "$TMP/detail-missing.json" "error.code" 2>/dev/null || true)" == "version_not_found" ]]; then
    ok "不存在的固定版返回 404 version_not_found（不回退）"
  else
    bad "固定版不回退" "HTTP ${code}，error.code=$(json_val "$TMP/detail-missing.json" "error.code" 2>/dev/null || echo '<空>')"
  fi

  # 包元数据 / latest / 精确版解析。
  code=$(http_get "$TMP/pkg.json" "$BASE_URL/api/packages/$enc_owner/$enc_slug")
  pkg_name="$(json_val "$TMP/pkg.json" "package" 2>/dev/null || true)"
  latest_tag="$(json_val "$TMP/pkg.json" "distTags.latest" 2>/dev/null || json_val "$TMP/pkg.json" "dist-tags.latest" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ "$pkg_name" == "@$owner/$slug" ]] && [[ -n "$latest_tag" ]]; then
    ok "包元数据可读：${pkg_name}，latest=${latest_tag}"
  else
    bad "包元数据" "HTTP ${code}，package=${pkg_name:-<空>}，latest=${latest_tag:-<空>}"
  fi
  code=$(http_get "$TMP/resolve.json" "$BASE_URL/api/packages/$enc_owner/$enc_slug/latest")
  resolved_id="$(json_val "$TMP/resolve.json" "versionId" 2>/dev/null || true)"
  resolved_dist="$(json_val "$TMP/resolve.json" "dist.sha256" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ -n "$resolved_id" ]] && [[ -n "$resolved_dist" ]]; then
    ok "@latest 解析到 versionId（dist.sha256 存在）"
  else
    bad "包解析 @latest" "HTTP ${code}，versionId=${resolved_id:-<空>} dist=${resolved_dist:-<空>}"
  fi

  # 归档默认可见（设计 §6.1）。
  archived_card="$(python3 - "$TMP/works.json" <<'PY'
import json,sys
data=json.load(open(sys.argv[1],encoding="utf-8"))
for w in data.get("items", []):
    if w.get("archived") is True:
        print(w.get("id",""))
        break
PY
)"
  if [[ -n "$archived_card" ]]; then
    enc_arch="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$archived_card")"
    code=$(http_get "$TMP/archived.json" "$BASE_URL/api/works/$enc_arch")
    if [[ "$code" == "200" ]] && [[ "$(json_val "$TMP/archived.json" "work.archived" 2>/dev/null || true)" == "True" || "$(json_val "$TMP/archived.json" "work.archived" 2>/dev/null || true)" == "true" ]]; then
      ok "归档作品默认出现在发现流且详情 200 + 徽标"
    else
      bad "归档可见性" "归档作品详情 HTTP ${code}（应 200+archived）"
    fi
  else
    bad "归档可见性" "seed 中没有归档作品；先 make docker-seed"
  fi
fi

# ---------- 5. tarball 下载摘要 / 预览票据 / 日志脱敏 ----------
section "确定性 tarball / 预览票据 / 传输日志脱敏"

if [[ -n "${work_id:-}" && -n "${version_id:-}" ]]; then
  code=$(http_post_json "$TMP/dl-ticket.json" "$BASE_URL/api/works/$enc_work/versions/$version_id/download-ticket" '{}' -b "$COOKIES" -H "X-CSRF-Token: ${CSRF}")
  dl_url="$(json_val "$TMP/dl-ticket.json" "url" 2>/dev/null || true)"
  dl_sha="$(json_val "$TMP/dl-ticket.json" "sha256" 2>/dev/null || true)"
  ver_sha="$(json_val "$TMP/detail.json" "version.dist.sha256" 2>/dev/null || true)"
  if [[ "$code" == "200" && -n "$dl_url" && -n "$dl_sha" && "$dl_sha" == "$ver_sha" ]]; then
    ok "下载票据 sha256 等于版本 dist.sha256"
    code=$(curl -sS -o "$TMP/dist.tgz" -w '%{http_code}' --max-time 60 -b "$COOKIES" -c "$COOKIES" "$dl_url" 2>/dev/null) || code="000"
    actual_sha="sha256:$(python3 -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],"rb").read()).hexdigest())' "$TMP/dist.tgz")"
    if [[ "$code" == "200" ]] && [[ "$actual_sha" == "$dl_sha" ]]; then
      ok "tarball 字节 sha256 与 dist_sha256 一致"
    else
      bad "tarball 摘要" "HTTP ${code}，实际 ${actual_sha}，期望 ${dl_sha}"
    fi
    dl_token="${dl_url##*/}"
    curl -sS -o /dev/null --max-time 30 -b "$COOKIES" "$dl_url" >/dev/null 2>&1 || true
    sleep 0.5
    # 选择正在运行的容器栈 project（默认 yaji；P1 专用 project 为 yaji-p1）。
    compose_project="$DOCKER_SMOKE_PROJECT"
    nginx_logs="$(COMPOSE_PROJECT_NAME="$compose_project" docker compose --profile stack logs --no-color --tail=300 frontend 2>/dev/null || true)"
    if [[ -n "$nginx_logs" ]] && printf '%s' "$nginx_logs" | grep -Fq "$dl_token"; then
      bad "传输票据日志" "nginx 日志包含完整下载票据"
    elif [[ -n "$nginx_logs" ]] && printf '%s' "$nginx_logs" | grep -Eq 'downloads/\[redacted\]|tarballs?/\[redacted\]'; then
      ok "nginx 访问日志只记录脱敏后的传输路径"
    else
      bad "传输票据日志" "未在 nginx 日志中看到脱敏记录"
    fi
  else
    bad "下载票据" "HTTP ${code}，sha256=${dl_sha:-<空>}，版本 dist=${ver_sha:-<空>}"
  fi

  # 预览票据（独立预览站）：选 seed 中 previewAvailable=true 的作品。
  preview_target="$(pick_preview_work "$TMP/works.json" 2>/dev/null || true)"
  if [[ -n "$preview_target" ]]; then
    IFS='|' read -r preview_work preview_version <<<"$preview_target"
    enc_pw="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$preview_work")"
    code=$(http_post_json "$TMP/ticket.json" "$BASE_URL/api/works/$enc_pw/versions/$preview_version/preview-ticket" '{}' -b "$COOKIES" -H "X-CSRF-Token: ${CSRF}")
    preview_url="$(json_val "$TMP/ticket.json" "url" 2>/dev/null || true)"
    if [[ "$code" == "200" && -n "$preview_url" ]]; then
      ok "创建预览票据成功（work=${preview_work}）"
      code=$(http_get "$TMP/preview.html" "$preview_url" -D "$TMP/preview.headers" -b "$COOKIES")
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
    bad "创建预览票据" "seed 中没有 previewAvailable=true 的公开作品；先 make docker-seed"
  fi
else
  bad "tarball 下载" "缺少可用的公开作品/默认版本"
fi

code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 15 "$PREVIEW_BASE_URL/healthz" 2>/dev/null) || code="000"
if [[ "$code" == "200" ]]; then
  ok "独立预览站 ${PREVIEW_BASE_URL}/healthz 正常"
else
  bad "独立预览站 healthz" "HTTP ${code}"
fi

# ---------- 6. 只读 Registry（公开可拉、私有/下架不可读） ----------
section "只读 Registry"

code=$(http_get "$TMP/registry-wellknown.json" "$BASE_URL/api/registry/.well-known")
if [[ "$code" == "200" ]] && json_has "$TMP/registry-wellknown.json" "protocol"; then
  ok "Registry .well-known 可读（protocol 字段存在）"
else
  bad "Registry .well-known" "HTTP ${code}"
fi

if [[ -n "${enc_owner:-}" && -n "${enc_slug:-}" ]]; then
  code=$(http_get "$TMP/packument.json" "$BASE_URL/api/registry/packages/$enc_owner/$enc_slug")
  registry_latest="$(json_val "$TMP/packument.json" "dist-tags.latest" 2>/dev/null || json_val "$TMP/packument.json" "distTags.latest" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ -n "$registry_latest" ]]; then
    ok "Registry packument 公开可读（latest=${registry_latest}）"
  else
    bad "Registry packument" "HTTP ${code}，latest=${registry_latest:-<空>}"
  fi
  reg_version="${default_semver#v}"
  enc_reg_version="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$reg_version")"
  code=$(http_get "$TMP/manifest.json" "$BASE_URL/api/registry/packages/$enc_owner/$enc_slug/$enc_reg_version" -D "$TMP/manifest.headers")
  manifest_sha="$(json_val "$TMP/manifest.json" "dist.sha256" 2>/dev/null || true)"
  if [[ "$code" == "200" ]] && [[ -n "$manifest_sha" ]]; then
    ok "Registry manifest 公开可读（dist.sha256 存在）"
  else
    bad "Registry manifest" "HTTP ${code}，dist.sha256=${manifest_sha:-<空>}"
  fi
else
  bad "Registry 包路径" "缺少 owner/slug"
fi

# 下架作品的公开面与 Registry 不可读。
cp "${YAJI_SMOKE_ADMIN_SESSION_FILE:?需要管理员测试会话文件}" "$TMP/admin-cookies.txt"
code=$(http_get "$TMP/admin-works.json" "$BASE_URL/api/admin/works" -b "$TMP/admin-cookies.txt")
takedown_pkg="$(python3 - "$TMP/admin-works.json" <<'PY'
import json,sys
try:
    data=json.load(open(sys.argv[1],encoding="utf-8"))
except Exception:
    sys.exit(0)
for w in data.get("items", []):
    if w.get("state")=="taken_down":
        print(w.get("packageName") or "")
        break
PY
)"
if [[ -n "$takedown_pkg" ]]; then
  td_owner="${takedown_pkg#@}"; td_owner="${td_owner%%/*}"; td_slug="${takedown_pkg##*/}"
  enc_td_owner="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$td_owner")"
  enc_td_slug="$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$td_slug")"
  code=$(http_get "$TMP/takedown-registry.json" "$BASE_URL/api/registry/packages/$enc_td_owner/$enc_td_slug")
  if [[ "$code" == "410" || "$code" == "404" ]]; then
    ok "已下架作品的 Registry 返回 410/404（不泄露）"
  else
    bad "下架 Registry 边界" "HTTP ${code}"
  fi
  code=$(http_get "$TMP/takedown-pkg.json" "$BASE_URL/api/packages/$enc_td_owner/$enc_td_slug")
  if [[ "$code" == "410" || "$code" == "404" ]]; then
    ok "已下架作品的包解析返回 410/404（不泄露）"
  else
    bad "下架包解析边界" "HTTP ${code}"
  fi
else
  bad "下架 Registry 边界" "seed 中没有 taken_down 作品；先 make docker-seed"
fi

# ---------- 7. MCP 经 nginx 代理 ----------
section "MCP 代理"

mcp_init='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"docker-smoke","version":"0.1"}}}'
code=$(http_post_json "$TMP/mcp-init.json" "$BASE_URL/mcp" "$mcp_init" \
  -H 'Accept: application/json, text/event-stream' -D "$TMP/mcp-init.headers")
if [[ "$code" == "401" ]] && grep -qi '^www-authenticate:.*resource_metadata=' "$TMP/mcp-init.headers"; then
  ok "MCP 未授权 initialize 经 nginx 返回 401 + WWW-Authenticate resource_metadata"
else
  bad "MCP 未授权 initialize" "HTTP ${code}，缺少期望的 WWW-Authenticate"
fi
# 认证后的 initialize / tools/list / 新工具清单由下节完整 yaji-smoke 覆盖；此处不伪造令牌。

# ---------- 8. 完整 yaji-smoke（可选） ----------
section "完整 yaji-smoke（HTTP + OAuth + MCP P1 全链路）"
run_full=0
case "$FULL_SMOKE" in
  0) skip "完整 yaji-smoke" "按 YAJI_SMOKE_FULL=0 跳过（不算通过）" ;;
  1) run_full=1 ;;
  auto)
    if command -v go >/dev/null 2>&1; then
      run_full=1
    else
      bad "完整 yaji-smoke" "正式门禁必须有 Go 才能跑完整 smoke；YAJI_SMOKE_FULL=auto 不允许以 SKIP 冒充通过"
    fi
    ;;
  *) bad "完整 yaji-smoke" "未知 YAJI_SMOKE_FULL=${FULL_SMOKE}（正式门禁不允许跳过）" ;;
esac

if [[ "$run_full" == "1" ]]; then
  # P1-06：内层 yaji-smoke 默认拒绝未显式 allowlist 的目标，docker-smoke 必须
  # 显式传入期望实例与允许来源，不能靠脚本默认值绕过。
  if [[ -z "$SMOKE_ALLOWED" || -z "$SMOKE_INSTANCE" ]]; then
    bad "完整 yaji-smoke" "必须显式设置 YAJI_SMOKE_ALLOWED_ORIGINS 与 YAJI_SMOKE_EXPECT_INSTANCE_ID（P1-06 隔离默认）"
  elif (cd "$ROOT/backend" && \
      YAJI_SMOKE_BASE_URL="$BASE_URL" \
      YAJI_PREVIEW_BASE_URL="$PREVIEW_BASE_URL" \
      YAJI_SMOKE_ALLOWED_ORIGINS="$SMOKE_ALLOWED" \
      YAJI_SMOKE_EXPECT_INSTANCE_ID="$SMOKE_INSTANCE" \
      go run ./cmd/yaji-smoke "$@"); then
    ok "完整 yaji-smoke 通过（HTTP + OAuth + MCP P1 全链路）"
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
