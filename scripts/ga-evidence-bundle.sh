#!/usr/bin/env bash
# =============================================================================
# 雅集 P4 GA 证据归档清单（P1-12）：为一次 run 生成可追溯的 SHA256 清单与候选元数据。
#
# 产物（写入 docs/verification/p4/<run>/）：
#   CANDIDATE.txt     Git HEAD/分支/dirty 列表、runner 脚本 SHA256、关键镜像 ID/标签、
#                     工具版本、runId、生成时间；
#   MANIFEST.sha256   该 run 下所有证据文件（含原始 .log）的 sha256 + 相对路径；
#   EVIDENCE-INDEX.md 门禁列表（读取各 gate result.txt）与日志/清单入口。
# 只读 + 写上述三个文件；不修改/删除任何证据。
#
# 用法：bash scripts/ga-evidence-bundle.sh <runId>
# 退出码：0 成功；2 用法/目录错误。
# =============================================================================
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
RUN="${1:-}"
[[ -n "$RUN" ]] || { echo "用法：bash scripts/ga-evidence-bundle.sh <runId>" >&2; exit 2; }
OUT="$ROOT/docs/verification/p4/$RUN"
[[ -d "$OUT" ]] || { echo "run 目录不存在：$OUT" >&2; exit 2; }

now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
{
  echo "# P4 GA 证据候选元数据"
  echo "runId=$RUN"
  echo "generatedAt=$now"
  echo "gitHead=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "productSha=${PRODUCT_SHA:-unknown}"
  echo "gitBranch=$(git branch --show-current 2>/dev/null || echo unknown)"
  dirty_raw="$(git status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
  # 源码 clean 判定：忽略本轮 QA 自身新增/修改的证据与脚本（lead 约定证据生成后不算源码 dirty）。
  source_dirty="$(git status --porcelain 2>/dev/null | sed -E 's/^...//' | grep -vE '^(docs/verification/|docs/ga-evidence.md|scripts/ga-|scripts/p1-e2e.sh|scripts/p2-e2e.sh|scripts/p3-e2e.sh)' | wc -l | tr -d ' ')"
  echo "gitDirtyFiles=$dirty_raw"
  echo "gitSourceDirtyFiles=$source_dirty"
  if [[ "$source_dirty" == "0" ]]; then echo "gitStatus=clean"; else echo "gitStatus=dirty"; fi
  echo "gitStatusBegin"
  git status --porcelain 2>/dev/null | sed -n '1,200p'
  echo "gitStatusEnd"
  echo "go=$(/tmp/go1.27.4/bin/go version 2>/dev/null || go version 2>/dev/null || echo missing)"
  echo "node=$(node --version 2>/dev/null || echo missing)"
  echo "pnpm=$(pnpm --version 2>/dev/null || echo missing)"
  echo "docker=$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo missing)"
  echo "compose=$(docker compose version --short 2>/dev/null || echo missing)"
  echo "chrome=$(/Applications/Google\ Chrome.app/Contents/MacOS/Google\ Chrome --version 2>/dev/null || echo missing)"
  echo "runnerSha256Begin"
  for f in scripts/ga-*.sh scripts/ga-*.py scripts/ga-browser-cdp.mjs scripts/docker-smoke.sh scripts/p1-e2e.sh scripts/p2-e2e.sh scripts/p3-e2e.sh; do
    [[ -f "$f" ]] && printf '%s  %s\n' "$(shasum -a 256 "$f" | awk '{print $1}')" "$f"
  done
  echo "runnerSha256End"
  echo "imagesBegin"
  for img in yaji-app:local yaji-frontend:local yaji-frontend:p4-redactfix yaji-app:p4-ga yaji-frontend:p4-ga; do
    if docker image inspect "$img" >/dev/null 2>&1; then
      printf '%s  id=%s  revision=%s\n' "$img" \
        "$(docker image inspect "$img" --format '{{.Id}}')" \
        "$(docker image inspect "$img" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null || echo none)"
    else
      printf '%s  missing\n' "$img"
    fi
  done
  echo "imagesEnd"
} >"$OUT/CANDIDATE.txt"

# MANIFEST：所有证据文件（含 .log/.png/JSON），跳过本脚本自身产物避免自引用。
MANIFEST_TMP="$(mktemp "${TMPDIR:-/tmp}/ga-manifest.XXXXXX")"
: >"$MANIFEST_TMP"
while IFS= read -r -d '' f; do
  rel="${f#"$OUT"/}"
  case "$rel" in
    MANIFEST.sha256|EVIDENCE-INDEX.md|CANDIDATE.txt) continue ;;
    .MANIFEST*|*.tmp) continue ;;
  esac
  printf '%s  %s\n' "$(shasum -a 256 "$f" | awk '{print $1}')" "$rel" >>"$MANIFEST_TMP"
done < <(find "$OUT" -type f -print0 | sort -z)
sort -k2 "$MANIFEST_TMP" >"$OUT/MANIFEST.sha256"
rm -f "$MANIFEST_TMP"

{
  echo "# P4 GA 证据索引（${RUN}）"
  echo
  echo "- 候选元数据：\`CANDIDATE.txt\`（Git HEAD/dirty、runner SHA256、镜像 ID）"
  echo "- 文件清单：\`MANIFEST.sha256\`（含原始 .log/截图，可用 \`shasum -a 256 -c\` 复核）"
  echo "- 生成时间：$now"
  echo
  echo "| gate | result | exitCode | pass | fail | checksLines | evidence |"
  echo "|---|---|---|---|---|---|---|"
  for r in "$OUT"/*/result.txt; do
    [[ -f "$r" ]] || continue
    g="$(dirname "$r")"
    gname="$(basename "$g")"
    res="$(sed -n 's/^result=//p' "$r" | head -1)"
    ec="$(sed -n 's/^exitCode=//p' "$r" | head -1)"
    p="$(sed -n 's/^pass=//p' "$r" | head -1)"
    fl="$(sed -n 's/^fail=//p' "$r" | head -1)"
    cl="$(sed -n 's/^checksLines=//p' "$r" | head -1)"
    echo "| $gname | ${res:-?} | ${ec:-?} | ${p:-?} | ${fl:-?} | ${cl:-?} | \`$gname/\` |"
  done
  echo
  echo "## 关键原始日志（已入库或可按 MANIFEST SHA 取回）"
  find "$OUT" -type f -name '*.log' | sed "s|^$OUT/|- \`|; s|$|\`|" | sort | head -200
} >"$OUT/EVIDENCE-INDEX.md"

files="$(wc -l <"$OUT/MANIFEST.sha256" | tr -d ' ')"
logs="$(find "$OUT" -type f -name '*.log' | wc -l | tr -d ' ')"
echo "bundle ok: run=$RUN files=$files logs=$logs dir=$OUT"
