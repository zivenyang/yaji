#!/usr/bin/env bash
# 雅集离线发行包回滚（P1-01 复评整改版）：把运行栈切回旧版本发行包并验证。
#
# 兼容性：
#   - 旧包 images.manifest.tsv 支持 5 列与基线 4 列（4 列 RepoDigest 形式无法在
#     docker load 后复核 image ID，会显式提示“不可验证”而不是伪造 PASS）；
#   - 旧包可以没有 verify-install.sh：回滚后使用内置 legacy smoke（200+status=ok+
#     instance+SPA）；有旧 verifier 时优先运行旧 verifier。
#   - 使用旧包自带的 docker-compose.yml 与实际旧镜像回滚，不套用新 compose。
#
# 安全语义：
#   - 回滚前校验旧包 SHA256SUMS / 清单 / 已加载镜像 Image ID / 旧 compose 渲染；
#   - 回滚后校验实际运行容器 Image ID 与旧清单一致，再跑 smoke；
#   - 失败保留现场并给出备份恢复指引，不继续反复启动；
#   - 与 upgrade.sh 共用 <env>.upgrade.lock，禁止并发变更。
#
# 数据回滚（迁移不兼容/数据损坏）不在本脚本自动执行：按 docs/upgrade-deploy.md
# 用预升级备份通过 restore.sh 恢复到全新项目，再切流量。
#
# 用法：
#   bash rollback.sh --env yaji.env --from-release-dir /srv/releases/yaji-release-<old> \
#        [--project yaji] [--backup /srv/yaji-backup/pre-upgrade-<UTC>]
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$DIR/yaji.env"
OLD_DIR=""
PROJECT=""
BACKUP=""
SKIP_SMOKE=0
HEALTH_TIMEOUT="${YAJI_ROLLBACK_HEALTH_TIMEOUT:-240}"

usage() {
  cat <<'EOF'
雅集离线发行包回滚（镜像层）
用法：bash rollback.sh --from-release-dir <旧包目录> [选项]
  --env <file>              配置文件（默认 <当前包目录>/yaji.env）
  --from-release-dir <dir>  要回滚到的旧版本发行包目录（必填）
  --project <name>          compose 项目名（默认取 YAJI_COMPOSE_PROJECT，再默认 yaji）
  --backup <dir>            预升级备份目录（只做存在性/元数据校验并打印数据回滚提示）
  --skip-smoke              跳过回滚后 smoke（仅演练；不得作为 GA PASS 证据）
  -h, --help                显示帮助
EOF
}
die() { printf '错误：%s\n' "$*" >&2; exit 1; }
warn() { printf '警告：%s\n' "$*" >&2; }
say() { printf '==> %s\n' "$*"; }
norm_sha() { local v="$1"; v="${v#*@}"; v="${v#sha256:}"; printf '%s' "$v"; }
sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  else shasum -a 256 "$1" | awk '{print $1}'; fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --from-release-dir) OLD_DIR="$2"; shift 2 ;;
    --project) PROJECT="$2"; shift 2 ;;
    --backup) BACKUP="$2"; shift 2 ;;
    --skip-smoke) SKIP_SMOKE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

command -v docker >/dev/null 2>&1 || die "缺少 docker"
docker compose version >/dev/null 2>&1 || die "缺少 Docker Compose v2"
command -v python3 >/dev/null 2>&1 || die "缺少 python3：回滚需要结构化解析 healthz/session（拒绝 grep 猜测）"
[[ -f "$ENV_FILE" ]] || die "缺少配置：${ENV_FILE}"
[[ -n "$OLD_DIR" ]] || die "必须用 --from-release-dir 指定旧版本发行包目录"
OLD_DIR="$(cd "$OLD_DIR" && pwd)"
for f in VERSION SHA256SUMS images.manifest.tsv docker-compose.yml; do
  [[ -f "$OLD_DIR/$f" ]] || die "旧发行包不完整：缺少 $f"
done

VERSION_OF() { sed -n "s/^version=//p" "$1/VERSION" | tail -1; }
ENV_VALUE() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
OLD_VERSION="$(VERSION_OF "$OLD_DIR")"
[[ -n "$OLD_VERSION" ]] || die "旧包 VERSION 缺少 version="
if grep -qE '^[[:space:]]*[A-Za-z_][A-Za-z0-9_]*=.*CHANGE_ME' "$ENV_FILE"; then die "配置仍包含 CHANGE_ME 占位符：${ENV_FILE}"; fi
if [[ -z "$PROJECT" ]]; then PROJECT="$(ENV_VALUE YAJI_COMPOSE_PROJECT)"; fi
PROJECT="${PROJECT:-yaji}"
[[ "$PROJECT" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die "compose 项目名非法：'${PROJECT}'"
CUR_VERSION="$(ENV_VALUE YAJI_RELEASE_VERSION)"
[[ -n "$CUR_VERSION" ]] || die "yaji.env 缺少 YAJI_RELEASE_VERSION"
EXPECT_INSTANCE="$(ENV_VALUE YAJI_INSTANCE_ID)"; EXPECT_INSTANCE="${EXPECT_INSTANCE:-$PROJECT}"

COMPOSE_OLD=(docker compose --env-file "$ENV_FILE" -p "$PROJECT" -f "$OLD_DIR/docker-compose.yml")

manifest_format() {
  awk -F'\t' 'NR==1{if ($0 ~ /^# image\timage_id\t/) print 5; else if ($0 ~ /^# image\tdigest\t/) print 4; else print 0; exit}' "$1/images.manifest.tsv"
}
manifest_image_ref() { awk -F'\t' -v role="$2" '/^#/ {next} $NF==role {print $1; exit}' "$1/images.manifest.tsv"; }
manifest_expected_id() {
  local fmt field
  fmt="$(manifest_format "$1")"
  field="$(awk -F'\t' -v role="$2" '/^#/ {next} $NF==role {print $2; exit}' "$1/images.manifest.tsv")"
  [[ -n "$field" ]] || return 0
  if [[ "$fmt" == "5" ]]; then printf '%s' "$field"
  elif [[ "$field" =~ ^sha256:[0-9a-f]{64}$ ]]; then printf '%s' "$field"; fi
}
manifest_validate() {
  local dir="$1" fmt roles="" image id_field arch role count=0 f=()
  fmt="$(manifest_format "$dir")"
  [[ "$fmt" == "5" || "$fmt" == "4" ]] || die "${dir}/images.manifest.tsv 格式无法识别（5 列/基线 4 列都不是）"
  while IFS=$'\t' read -r -a f; do
    [[ "${#f[@]}" -eq 0 || "${f[0]}" == \#* ]] && continue
    image="${f[0]}"
    if [[ "$fmt" == "5" ]]; then id_field="${f[1]:-}"; arch="${f[3]:-}"; role="${f[4]:-}"
    else id_field="${f[1]:-}"; arch="${f[2]:-}"; role="${f[3]:-}"; fi
    [[ -n "$image" && -n "$arch" && -n "$role" ]] || die "${dir}/images.manifest.tsv 行字段不足：${image}"
    case "$role" in yaji-app|yaji-frontend|runtime-db|runtime-object-store) : ;; *) die "${dir}/images.manifest.tsv 未知角色：${role}" ;; esac
    case " $roles " in *" $role "*) die "${dir}/images.manifest.tsv 角色重复：${role}" ;; esac
    roles="$roles $role"
    count=$((count + 1))
  done <"$dir/images.manifest.tsv"
  [[ "$count" -eq 4 ]] || die "${dir}/images.manifest.tsv 必须包含 4 个运行时镜像（当前 ${count}）"
}
image_loaded_binding() { # 校验已加载镜像存在/架构/可验证的 image ID
  local dir="$1" image id_field arch role actual expected fmt f=() missing=0
  fmt="$(manifest_format "$dir")"
  while IFS=$'\t' read -r -a f; do
    [[ "${#f[@]}" -eq 0 || "${f[0]}" == \#* ]] && continue
    image="${f[0]}"
    if [[ "$fmt" == "5" ]]; then arch="${f[3]:-}"; role="${f[4]:-}"; else arch="${f[2]:-}"; role="${f[3]:-}"; fi
    if ! docker image inspect "$image" >/dev/null 2>&1; then
      printf '  缺少旧镜像：%s（先 docker load -i <旧包>/images.tar.gz）\n' "$image" >&2
      missing=1; continue
    fi
    actual="$(docker image inspect "$image" --format '{{.Os}}/{{.Architecture}}')"
    [[ "$actual" == "$arch" ]] || die "旧镜像 ${image} 架构 ${actual} 与清单 ${arch} 不一致"
    expected="$(manifest_expected_id "$dir" "$role")"
    if [[ -n "$expected" ]]; then
      actual="$(docker image inspect "$image" --format '{{.Id}}')"
      [[ "$(norm_sha "$actual")" == "$(norm_sha "$expected")" ]] \
        || die "旧镜像 ${image} 与清单 image ID 不一致（同 tag 不同镜像/介质损坏）；拒绝回滚"
    else
      warn "旧清单角色 ${role} 为 RepoDigest 形式，无法在 docker load 后复核 image ID；仅校验镜像存在/架构"
    fi
  done <"$dir/images.manifest.tsv"
  [[ "$missing" -eq 0 ]] || die "旧包预载镜像不完整；先 docker load 旧包 images.tar.gz"
}
verify_runtime_images_old() {
  local role svc cid expected want_ref actual_ref actual_id
  for pair in "yaji-app:app" "yaji-frontend:frontend" "runtime-db:postgres" "runtime-object-store:rustfs"; do
    role="${pair%%:*}"; svc="${pair##*:}"
    cid="${PROJECT}-${svc}-1"
    expected="$(manifest_expected_id "$OLD_DIR" "$role")"
    want_ref="$(manifest_image_ref "$OLD_DIR" "$role")"
    actual_ref="$(docker inspect -f '{{.Config.Image}}' "$cid" 2>/dev/null || true)"
    actual_id="$(docker inspect -f '{{.Image}}' "$cid" 2>/dev/null || true)"
    [[ -n "$actual_id" ]] || { warn "无法读取容器 ${cid} 镜像"; return 1; }
    if [[ -n "$want_ref" && "$actual_ref" != "$want_ref" ]]; then
      warn "运行容器 ${cid} image=${actual_ref} 与旧清单 ${want_ref} 不一致"; return 1
    fi
    if [[ -n "$expected" ]]; then
      [[ "$(norm_sha "$actual_id")" == "$(norm_sha "$expected")" ]] \
        || { warn "运行容器 ${cid} Image ID $(norm_sha "$actual_id") 与旧清单 $(norm_sha "$expected") 不一致"; return 1; }
      printf 'PASS 运行镜像绑定 %s image_id=%s\n' "$cid" "$(norm_sha "$expected")"
    else
      printf 'WARN 旧清单角色 %s 无法复核 image ID；已校验 image ref=%s\n' "$role" "$actual_ref"
    fi
  done
  return 0
}
wait_healthy() {
  local timeout="$1" deadline state runstate svc
  for svc in postgres rustfs app frontend; do
    deadline=$((SECONDS + timeout)); state=""
    while (( SECONDS < deadline )); do
      state="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
      runstate="$(docker inspect -f '{{.State.Status}}' "${PROJECT}-${svc}-1" 2>/dev/null || echo missing)"
      if [[ "$state" == "healthy" ]] || { [[ "$state" == "none" ]] && [[ "$runstate" == "running" ]]; }; then break; fi
      [[ "$state" == "exited" || "$state" == "dead" || "$runstate" == "exited" ]] && return 1
      sleep 2
    done
    if [[ "$state" != "healthy" ]] && ! { [[ "$state" == "none" ]] && [[ "$runstate" == "running" ]]; }; then
      warn "${svc} 未健康（health=${state} run=${runstate}）"; return 1
    fi
  done
  return 0
}
legacy_smoke() {
  local port base tmp code inst
  port="$(ENV_VALUE YAJI_WEB_PORT)"; port="${port:-18080}"
  base="http://127.0.0.1:${port}"
  tmp="$(mktemp -d)"
  code="$(curl -sS --max-time 10 -o "$tmp/health.json" -w '%{http_code}' "$base/healthz" 2>/dev/null || echo 000)"
  if [[ "$code" != "200" ]]; then rm -rf "$tmp"; warn "legacy smoke /healthz HTTP ${code}"; return 1; fi
  inst="$(python3 - "$tmp/health.json" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1])); print(d.get("instance","") if isinstance(d,dict) else "")
except Exception:
    print("")
PY
)"
  if [[ -n "$EXPECT_INSTANCE" && "$inst" != "$EXPECT_INSTANCE" ]]; then rm -rf "$tmp"; warn "legacy smoke instance=${inst} 期望 ${EXPECT_INSTANCE}"; return 1; fi
  code="$(curl -sS --max-time 10 -o "$tmp/index.html" -w '%{http_code}' "$base/" 2>/dev/null || echo 000)"
  if [[ "$code" != "200" ]] || ! grep -qi 'id="root"' "$tmp/index.html"; then rm -rf "$tmp"; warn "legacy smoke SPA 失败（HTTP ${code}）"; return 1; fi
  rm -rf "$tmp"
  return 0
}
smoke_old() {
  if [[ "$SKIP_SMOKE" -eq 1 ]]; then
    warn "已指定 --skip-smoke：跳过回滚后 smoke（不得作为 GA PASS 证据）"; return 0
  fi
  if [[ -f "$OLD_DIR/verify-install.sh" ]]; then
    # 旧包自带 verifier 与旧镜像匹配；若它为旧版脚本即按旧版语义执行。
    bash "$OLD_DIR/verify-install.sh" --env "$ENV_FILE" --project "$PROJECT"
  else
    legacy_smoke
  fi
}

# probe_old_migration_head 用旧镜像只读查询实际数据库 head；无法确认时 fail-closed。
probe_old_migration_head() {
  local out="$TMP/old-migrate-status.json"
  if ! YAJI_RELEASE_VERSION="$OLD_VERSION" "${COMPOSE_OLD[@]}" run --rm --no-deps \
      --entrypoint /app/yaji-admin app migrate-status -json >"$out" 2>"$out.err"; then
    return 2
  fi
  python3 - "$out" <<'PY'
import json, sys
raw = open(sys.argv[1], encoding="utf-8", errors="replace").read()
start, end = raw.find("{"), raw.rfind("}")
if start < 0 or end < 0:
    sys.exit(2)
try:
    d = json.loads(raw[start:end+1])
except Exception:
    sys.exit(2)
known = int(d.get("head") or 0)
actual = known
for v in (d.get("unknownApplied") or []):
    try:
        actual = max(actual, int(v))
    except Exception:
        sys.exit(2)
print(actual)
print(known)
PY
}

# ---------- 0) 锁 ----------
TMP="$(mktemp -d)"
LOCK_DIR="${ENV_FILE}.upgrade.lock"
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
  die "检测到 ${LOCK_DIR}：已有升级/回滚进程在运行；禁止并发变更同一实例"
fi
trap 'rm -rf "$TMP"; rm -rf "$LOCK_DIR"' EXIT

say "1/6 校验旧包 ${OLD_VERSION}（SHA256SUMS/清单/镜像绑定）"
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$OLD_DIR" && sha256sum -c SHA256SUMS >/dev/null) || die "旧包 SHA256SUMS 校验失败"
else
  (cd "$OLD_DIR" && shasum -a 256 -c SHA256SUMS >/dev/null) || die "旧包 SHA256SUMS 校验失败"
fi
manifest_validate "$OLD_DIR"
image_loaded_binding "$OLD_DIR"

say "2/6 校验旧 compose 渲染与备份引用"
if ! YAJI_RELEASE_VERSION="$OLD_VERSION" "${COMPOSE_OLD[@]}" config --quiet >/dev/null; then
  die "旧 compose 无法用当前 env 渲染；请确认 --from-release-dir 与实际旧栈匹配"
fi
if [[ -n "$BACKUP" ]]; then
  [[ -d "$BACKUP" ]] || die "备份目录不存在：$BACKUP"
  for f in postgres.dump rustfs-data.tar.gz metadata.json; do
    [[ -f "$BACKUP/$f" ]] || die "备份不完整：缺少 $f"
  done
  say "   预升级备份存在：${BACKUP}（数据回滚步骤见 docs/upgrade-deploy.md）"
else
  warn "未提供 --backup：仅做镜像回滚；若迁移不兼容需人工用预升级备份恢复"
fi

say "2b/6 迁移 head 兼容性探测（旧镜像只读 migrate-status；fail-closed）"
PROBE="$(probe_old_migration_head)" || die "无法用旧镜像确认数据库迁移 head；拒绝启动旧镜像（保留现场，按备份恢复到匹配旧包的新实例）"
ACTUAL_HEAD="$(printf '%s\n' "$PROBE" | sed -n '1p')"
OLD_HEAD="$(printf '%s\n' "$PROBE" | sed -n '2p')"
[[ "$ACTUAL_HEAD" =~ ^[0-9]+$ && "$OLD_HEAD" =~ ^[0-9]+$ ]] || die "迁移 head 探测结果非法（actual=${ACTUAL_HEAD:-empty} old=${OLD_HEAD:-empty}）"
if (( ACTUAL_HEAD > OLD_HEAD )); then
  die "数据库实际 head=${ACTUAL_HEAD} 高于旧包可读 head=${OLD_HEAD}；旧镜像不兼容新库，禁止回滚。用匹配旧包的备份恢复到新实例后再切流。"
fi
say "   迁移 head 兼容：数据库=${ACTUAL_HEAD} 旧镜像=${OLD_HEAD}"

if [[ "$CUR_VERSION" == "$OLD_VERSION" ]]; then
  say "3/6 当前已是目标版本 ${OLD_VERSION}（幂等）：只做健康/镜像/ smoke 复核"
  wait_healthy "$HEALTH_TIMEOUT" || die "当前旧版本栈未健康；先人工排查，不得视作回滚成功"
  verify_runtime_images_old || die "当前运行镜像与旧清单不一致；拒绝把该状态当作回滚成功"
  if ! smoke_old; then die "当前旧版本 smoke 失败；回滚未闭环"; fi
  echo "回滚复核完成：${OLD_VERSION}（project=${PROJECT}）"
  exit 0
fi

say "3/6 切换 env 版本：${CUR_VERSION} → ${OLD_VERSION}"
ENV_BAK="${ENV_FILE}.bak-pre-rollback-$(date -u +%Y%m%dT%H%M%SZ)"
cp -p "$ENV_FILE" "$ENV_BAK"
chmod 600 "$ENV_BAK" 2>/dev/null || true
ENV_TMP="$(mktemp)"
awk -v v="$OLD_VERSION" 'BEGIN{done=0} /^YAJI_RELEASE_VERSION=/{print "YAJI_RELEASE_VERSION=" v; done=1; next} {print} END{if(!done) print "YAJI_RELEASE_VERSION=" v}' "$ENV_FILE" >"$ENV_TMP"
cat "$ENV_TMP" >"$ENV_FILE"; rm -f "$ENV_TMP"
[[ "$(ENV_VALUE YAJI_RELEASE_VERSION)" == "$OLD_VERSION" ]] || die "env 版本写入校验失败"

say "4/6 启动旧版本（旧 compose，不拉取、不构建）"
if ! "${COMPOSE_OLD[@]}" up -d --pull never --no-build; then
  warn "旧镜像启动失败；请人工检查。可尝试：bash ${OLD_DIR}/install.sh --env \"${ENV_FILE}\" --project ${PROJECT}"
  exit 1
fi

say "5/6 等待健康并核对实际运行镜像 ID"
if ! wait_healthy "$HEALTH_TIMEOUT"; then
  "${COMPOSE_OLD[@]}" logs --tail=160 app postgres rustfs frontend >&2 || true
  die "回滚后容器未健康；保留现场，按 docs/upgrade-deploy.md 用备份恢复"
fi
verify_runtime_images_old || die "回滚后运行容器 Image ID 与旧清单不一致；保留现场，不得视作回滚成功"

say "6/6 回滚后 smoke"
if ! smoke_old; then
  die "镜像已回滚到 ${OLD_VERSION}，但 smoke 失败；保留现场，必要时用备份恢复到新项目"
fi

echo
echo "回滚完成：${CUR_VERSION} → ${OLD_VERSION}（project=${PROJECT}）"
echo "  当前包目录：${OLD_DIR}"
echo "  env 备份：${ENV_BAK}"
if [[ -n "$BACKUP" ]]; then
  echo "  数据回滚（如需）：按 docs/upgrade-deploy.md 用 ${BACKUP} 恢复到全新项目；不要覆盖当前现场卷。"
fi
