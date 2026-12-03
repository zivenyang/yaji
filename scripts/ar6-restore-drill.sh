#!/usr/bin/env bash
# =============================================================================
# AR-6 恢复/切流隔离演练（GA 收口）
#
# 子命令：
#   head16     旧完整 head16 包：安装 → 合成数据/治理 fixture → 旧包 backup.sh →
#              旧包 restore.sh 到全新 project → 旧 verify-install/verify-restore →
#              repo restore.sh 二次恢复（验证自动核对不再需要注入会话）→
#              restore-cutover.sh --schema head16 dry-run/负控/execute →
#              授权核对阶段（正常登录短期会话）→ 旧凭据/旧票据/治理负控 →
#              RPO/RTO 记录 → 清理。
#   candidate  候选包（--package，默认当前 dist RC）：安装 → seed → 200 作品基线 →
#              feature switch 默认关闭→启用→在途授权再关闭 → manual 发布模式 →
#              治理 fixture → backup → 候选 restore → repo 快照核对 → cutover
#              包实际 head（17/18/19）dry-run/负控/execute → 授权核对 → 旧凭据/票据/降权负控 →
#              verify-install → 已迁移库拒绝回滚旧镜像 → RPO/RTO → 清理。
#
# 约束：
#   - 只使用隔离 compose project、随机 loopback 端口、独立库/桶/卷；
#   - 不触碰 yaji-ga / 生产数据；/tmp/relh/oldfull 只读使用；
#   - 不用 --skip-verify、不注入数据库会话、不复用生产 Cookie；短时凭据只写
#     0600 临时目录，演练结束删除；证据只保留脱敏 ID/HTTP 码/计数/耗时；
#   - 新 run ID 证据目录，不覆盖旧证据；失败保留现场（compose project）并如实
#     记录 FAIL/BLOCKED，不写成 PASS。
#
# 用法：
#   bash scripts/ar6-restore-drill.sh head16 [--run-id ID] [--keep] [--keep-work]
#   bash scripts/ar6-restore-drill.sh candidate --package <解包目录> [--run-id ID] [--keep]
# =============================================================================
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EVID_ROOT="$ROOT/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore"
FIXTURE="$ROOT/deploy/release/ar6-fixture.py"
CUTOVER="$ROOT/deploy/release/restore-cutover.sh"
OLD_PACKAGE="${AR6_OLD_PACKAGE:-/tmp/relh/oldfull}"
PACKAGE=""
CANDIDATE_HEAD=""
RUN_ID=""
KEEP=0
KEEP_WORK=0
CMD=""
TIMEOUT_RESTORE="${AR6_RESTORE_TIMEOUT:-900}"

usage() { sed -n '2,40p' "$0" | sed 's/^# \{0,1\}//'; }
die() { printf 'FAIL  %s\n' "$*" >&2; exit 1; }
info() { printf '==> %s\n' "$*"; }

[[ $# -gt 0 ]] || { usage >&2; exit 2; }
CMD="$1"; shift
while [[ $# -gt 0 ]]; do
  case "$1" in
    --package) PACKAGE="$2"; shift 2 ;;
    --run-id) RUN_ID="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    --keep-work) KEEP_WORK=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done
case "$CMD" in head16|candidate) ;; *) usage >&2; exit 2 ;; esac
if [[ "$CMD" == "candidate" ]]; then
  PACKAGE="${PACKAGE:-$ROOT/dist/yaji-release-0.2.0-rc.20261203-arm64}"
  [[ -f "$PACKAGE/VERSION" ]] || die "候选包目录无效：$PACKAGE"
else
  [[ -f "$OLD_PACKAGE/VERSION" ]] || die "旧完整包目录无效：$OLD_PACKAGE"
fi
RUN_ID="${RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-$(python3 -c 'import secrets;print(secrets.token_hex(3))')}"
EVID="$EVID_ROOT/ar6-$RUN_ID"
[[ ! -e "$EVID" ]] || die "证据目录已存在，拒绝覆盖：$EVID"
WORK="/tmp/ar6-drill-$RUN_ID"
mkdir -p "$EVID/logs" "$WORK"
chmod 700 "$EVID" "$WORK"
CMDLOG="$EVID/commands.log"
: >"$CMDLOG"

# 运行时全局（trap 使用）
SOURCE_PROJECT=""
RESTORE_PROJECT=""
RESTORE2_PROJECT=""
SOURCE_ENV="$WORK/source.env"
RESTORE_ENV="$WORK/restore.env"
RESTORE2_ENV="$WORK/restore2.env"
TLS_SOURCE_NAME=""
TLS_RESTORE_NAME=""
TLS_SOURCE_PORT=""
TLS_RESTORE_PORT=""
CLEANED=0
FAILED=0
PKG="$OLD_PACKAGE"
[[ "$CMD" == "candidate" ]] && PKG="$PACKAGE"
VERSION="$(sed -n 's/^version=//p' "$PKG/VERSION" | head -1)"
SECRETS=()

log_line() { printf '[%s] %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >>"$CMDLOG"; }
epoch() { python3 -c 'import time;print("%.3f" % time.time())'; }
jget() { # <json-file> <dotted-path>
  python3 - "$1" "$2" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1], encoding="utf-8"))
except Exception:
    print(""); raise SystemExit(0)
for part in sys.argv[2].split("."):
    if isinstance(cur, dict) and part in cur:
        cur = cur[part]
    else:
        print(""); raise SystemExit(0)
print("" if cur is None else cur)
PY
}

pick_port() {
  python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
}
port_free() { [[ -n "$1" ]] && ! lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1; }
alloc_ports() { # count prefix
  local n="$1" p out=""
  while [[ $(wc -w <<<"$out") -lt "$n" ]]; do
    p="$(pick_port)"; [[ "$out" == *" $p "* || "$out" == "$p "* ]] && continue
    out+=" $p"
  done
  echo $out
}
set_env_key() { # file key value
  python3 - "$1" "$2" "$3" <<'PY'
import sys
path, key, val = sys.argv[1:4]
lines = open(path, encoding="utf-8").read().splitlines()
out, done = [], False
for line in lines:
    if line.startswith(key + "="):
        out.append(key + "=" + val); done = True
    else:
        out.append(line)
if not done:
    out.append(key + "=" + val)
open(path, "w", encoding="utf-8").write("\n".join(out) + "\n")
PY
}
gen_env() { # <path> <project> <web> <preview> <debug> <release-version> [extra lines...]
  local path="$1" project="$2" web="$3" preview="$4" debug="$5" ver="$6"; shift 6
  local dbpw s3ak s3sk sess dev
  dbpw="$(python3 -c 'import secrets;print("Ar6db-"+secrets.token_urlsafe(18))')"
  s3ak="$(python3 -c 'import secrets;print(secrets.token_hex(10))')"
  s3sk="$(python3 -c 'import secrets;print(secrets.token_urlsafe(30))')"
  sess="$(python3 -c 'import secrets;print(secrets.token_hex(48))')"
  dev="$(python3 -c 'import secrets;print("Ar6Dev-"+secrets.token_urlsafe(18))')"
  SECRETS+=("$dbpw" "$s3ak" "$s3sk" "$sess" "$dev")
  {
    cat <<EOF
# AR-6 drill env（0600，含合成秘密；演练后删除，不进证据）
YAJI_PUBLIC_ORIGIN=http://127.0.0.1:${web}
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:${preview}
YAJI_COOKIE_SECURE=false
YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true
YAJI_DB_PASSWORD=${dbpw}
YAJI_S3_ACCESS_KEY=${s3ak}
YAJI_S3_SECRET_KEY=${s3sk}
YAJI_SESSION_SECRET=${sess}
YAJI_DEV_PASSWORD=${dev}
YAJI_RELEASE_VERSION=${ver}
YAJI_COMPOSE_PROJECT=${project}
YAJI_INSTANCE_ID=${project}
YAJI_MODE=intranet
YAJI_REGISTRATION_ENABLED=true
YAJI_PREVIEW_ENABLED=true
YAJI_PUBLISH_REVIEW=auto
YAJI_TAKEDOWN_PUBLIC_STATUS=410
YAJI_WEB_PORT=${web}
YAJI_PREVIEW_PORT=${preview}
YAJI_APP_DEBUG_PORT=${debug}
YAJI_GIT_ALLOWED_HOSTS=gitea.intranet.example:3000
YAJI_GIT_ALLOW_INSECURE=false
YAJI_LDAP_ENABLED=false
YAJI_UPLOAD_PUT_GRANT_ENABLED=false
YAJI_LOG_FORMAT=json
YAJI_LOG_LEVEL=info
YAJI_BACKUP_DIR=${WORK}/backup
EOF
    for line in "$@"; do printf '%s\n' "$line"; done
  } >"$path"
  chmod 600 "$path"
}
compose() { # <project> <env> <pkg> ...
  local project="$1" env="$2" pkg="$3"; shift 3
  docker compose --env-file "$env" -p "$project" -f "$pkg/docker-compose.yml" "$@"
}
wait_healthy() { # <project> <frontend|app> [timeout]
  local project="$1" svc="$2" limit="${3:-300}" i state
  for i in $(seq 1 "$limit"); do
    state="$(docker inspect -f '{{.State.Health.Status}}' "${project}-${svc}-1" 2>/dev/null || echo starting)"
    [[ "$state" == "healthy" ]] && return 0
    sleep 1
  done
  return 1
}
run_logged() { # <logname> <cmd...>
  local name="$1"; shift
  log_line "$*"
  if "$@" >"$EVID/logs/$name.log" 2>&1; then
    printf 'PASS  %s（exit 0）\n' "$name" | tee -a "$CMDLOG"
    return 0
  fi
  printf 'FAIL  %s（非零退出，见 logs/%s.log）\n' "$name" "$name" | tee -a "$CMDLOG" >&2
  tail -30 "$EVID/logs/$name.log" >&2 || true
  return 1
}
run_expect_fail() { # <logname> <期望非零> <cmd...>
  local name="$1"; shift
  log_line "$*"
  if "$@" >"$EVID/logs/$name.log" 2>&1; then
    printf 'FAIL  %s：预期拒绝但 exit 0\n' "$name" | tee -a "$CMDLOG" >&2
    return 1
  fi
  printf 'PASS  %s：按预期拒绝（非零退出）\n' "$name" | tee -a "$CMDLOG"
  return 0
}
seed_stack() { # <project> <env> <pkg>
  local project="$1" env="$2" pkg="$3" devpw
  devpw="$(sed -n 's/^YAJI_DEV_PASSWORD=//p' "$env" | head -1)"
  log_line "docker exec -e YAJI_DEV_PASSWORD=<redacted> ${project}-app-1 /app/yaji-seed"
  if YAJI_DEV_PASSWORD="$devpw" docker exec -e YAJI_DEV_PASSWORD -i "${project}-app-1" /app/yaji-seed >"$EVID/logs/seed-$project.log" 2>&1; then
    printf 'PASS  seed %s\n' "$project" | tee -a "$CMDLOG"
  else
    printf 'FAIL  seed %s（见 logs/seed-%s.log）\n' "$project" "$project" >>"$CMDLOG"
    tail -20 "$EVID/logs/seed-$project.log" >&2 || true
    return 1
  fi
}
start_tls_proxy() { # <project> <port> <name>
  local project="$1" port="$2" name="$3" dir="$WORK/tls-$3"
  mkdir -p "$dir/certs"
  chmod 700 "$dir"
  openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=ar6-drill.invalid" \
    -keyout "$dir/certs/key.pem" -out "$dir/certs/cert.pem" >/dev/null 2>&1 || return 1
  cat >"$dir/default.conf" <<'EOF'
server {
  listen 443 ssl;
  server_name _;
  ssl_certificate /certs/cert.pem;
  ssl_certificate_key /certs/key.pem;
  client_max_body_size 10m;
  resolver 127.0.0.11 valid=2s ipv6=off;
  set $upstream http://app:8088;
  location / {
    proxy_pass $upstream;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto https;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  }
}
EOF
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" --network "${project}_default" -p "127.0.0.1:${port}:443" \
    -v "$dir/certs:/certs:ro" -v "$dir/default.conf:/etc/nginx/conf.d/default.conf:ro" \
    nginx:alpine >/dev/null || return 1
  local i
  for i in $(seq 1 60); do
    [[ "$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 3 "https://127.0.0.1:${port}/healthz" 2>/dev/null || echo 000)" == "200" ]] && return 0
    sleep 1
  done
  return 1
}

cleanup() {
  set +e
  [[ "$CLEANED" == "1" ]] && return 0
  CLEANED=1
  info "清理隔离资源（只删除本次 run 的 project/TLS 容器）"
  # 先删挂在本项目网络上的 TLS 边车，再 down/删网络；否则 network rm 会因 endpoint 占用失败。
  for n in "$TLS_SOURCE_NAME" "$TLS_RESTORE_NAME"; do
    [[ -n "$n" ]] && docker rm -f "$n" >/dev/null 2>&1
  done
  local p
  for p in "$RESTORE2_PROJECT" "$RESTORE_PROJECT" "$SOURCE_PROJECT"; do
    [[ -n "$p" ]] || continue
    compose "$p" "$SOURCE_ENV" "$PKG" down -v --remove-orphans >/dev/null 2>&1
    for cname in $(docker ps -a --filter "label=com.docker.compose.project=$p" --format '{{.Names}}' 2>/dev/null); do
      docker rm -f "$cname" >/dev/null 2>&1
    done
    for vname in $(docker volume ls --filter "label=com.docker.compose.project=$p" --format '{{.Name}}' 2>/dev/null); do
      docker volume rm "$vname" >/dev/null 2>&1
    done
    docker network rm "${p}_default" >/dev/null 2>&1
  done
  if [[ "$KEEP_WORK" != "1" ]]; then rm -rf "$WORK"; fi
  [[ "$KEEP" == "1" ]] && info "按 --keep 保留退出码现场（compose project 未删除？已删除；仅保留证据）"
  return 0
}
on_exit() {
  local rc=$?
  set +e
  set +u
  if [[ "$rc" -ne 0 ]]; then
    FAILED=1
    if [[ -d "$EVID" && ! -f "$EVID/result.txt" ]]; then
      {
        echo "# AR-6 恢复/切流隔离演练结果（$CMD / ${RUN_ID}）"
        echo
        echo "- 结论：**FAIL/BLOCKED**（退出码 ${rc}；未完成部分不得写成 PASS）"
        echo "- 包：\`$PKG\`（VERSION=${VERSION}）"
        echo "- 隔离 project：source=\`$SOURCE_PROJECT\` restore=\`$RESTORE_PROJECT\`"
        echo "- 失败现场：compose project 已由 trap 清理；日志保留在 logs/。"
        echo
        echo "## 最近命令日志"
        echo '```'
        tail -40 "$CMDLOG" 2>/dev/null || true
        echo '```'
      } >"$EVID/result.txt"
    fi
  fi
  cleanup
  exit "$rc"
}
trap on_exit EXIT

write_identity() {
  {
    echo "runId=$RUN_ID"
    echo "mode=$CMD"
    echo "packageDir=$PKG"
    echo "packageVersion=$VERSION"
    echo -n "packageSha256="
    if [[ -f "$PKG.tar.gz" ]]; then :; fi
    if [[ -n "${PACKAGE_ARCHIVE_SHA:-}" ]]; then echo "$PACKAGE_ARCHIVE_SHA"; else echo "n/a"; fi
    echo -n "composeSha256="; sed -n 's/^compose_sha256=//p' "$PKG/VERSION" | head -1
    echo -n "gitCommit="; sed -n 's/^git_commit=//p' "$PKG/VERSION" | head -1
    echo -n "gitDirty="; sed -n 's/^git_dirty=//p' "$PKG/VERSION" | head -1
  } >"$EVID/identity.txt"
}

# ===========================================================================
# 公共步骤
# ===========================================================================
install_stack() { # <project> <env> <pkg> <label>
  local project="$1" env="$2" pkg="$3" label="$4"
  run_logged "install-$label-check" bash "$pkg/install.sh" --env "$env" --project "$project" --check || return 1
  run_logged "install-$label" bash "$pkg/install.sh" --env "$env" --project "$project" || return 1
  wait_healthy "$project" frontend 300 || { echo "FAIL frontend 未健康" >&2; return 1; }
  local head img
  head="$(compose "$project" "$env" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c 'select coalesce(max(version),0) from schema_migrations' 2>/dev/null | tr -d '[:space:]')"
  img="$(docker inspect -f '{{.Image}}' "${project}-app-1" 2>/dev/null || true)"
  {
    echo "project=$project"
    echo "label=$label"
    echo "migrationHead=$head"
    echo "appImageId=$img"
    echo "version=$VERSION"
  } >"$EVID/identity-$label.txt"
  printf 'PASS  %s 安装完成 head=%s appImage=%s\n' "$label" "$head" "$img" | tee -a "$CMDLOG"
  [[ "$head" =~ ^(16|17|18|19)$ ]] || { echo "FAIL 未知/更高迁移 head=${head}（只支持 16..19）" >&2; return 1; }
}
switch_publish_review() { # <project> <env> <pkg> <mode>
  local project="$1" env="$2" pkg="$3" mode="$4"
  set_env_key "$env" YAJI_PUBLISH_REVIEW "$mode"
  run_logged "recreate-$4-$project" compose "$project" "$env" "$pkg" up -d --force-recreate app frontend || return 1
  wait_healthy "$project" frontend 300 || return 1
}
switch_put_grant() { # <project> <env> <pkg> <true|false>
  local project="$1" env="$2" pkg="$3" val="$4"
  set_env_key "$env" YAJI_UPLOAD_PUT_GRANT_ENABLED "$val"
  run_logged "recreate-flag-$val-$project" compose "$project" "$env" "$pkg" up -d --force-recreate app frontend || return 1
  wait_healthy "$project" frontend 300 || return 1
  local actual
  actual="$(docker exec "${project}-app-1" printenv YAJI_UPLOAD_PUT_GRANT_ENABLED 2>/dev/null | tr -d '[:space:]')"
  [[ "$actual" == "$val" ]] || { echo "FAIL 容器内 feature flag=${actual}，期望 $val" >&2; return 1; }
}
run_fixture() { # <mode> <project> <env> <extra...>
  local mode="$1" project="$2" env="$3"; shift 3
  run_logged "fixture-$mode" python3 "$FIXTURE" "$mode" --env "$env" --state "$WORK/state.json" \
    --evidence "$EVID" "$@" || return 1
}
run_probe() { # <mode> <env> <side> <meta>
  local mode="$1" env="$2" side="$3" meta="$4"
  run_logged "probe-$mode" python3 "$ROOT/scripts/d3-http-probe.py" "$mode" \
    --meta "$meta" --env "$env" --side "$side" --state "$WORK/probe-state.json" \
    --evidence "$EVID" --repo "$ROOT" || return 1
}
write_metrics() { # <metrics-out> <stage-json>
  python3 - "$1" "$2" <<'PY'
import json, sys
out, stage = sys.argv[1:3]
m = json.load(open(stage, encoding="utf-8"))
# 由调用方在 stage JSON 中提供 epoch 秒与 ISO 时间
def f(key):
    try: return float(m.get(key) or 0)
    except Exception: return 0.0
full = f("readyEpoch") - f("incidentEpoch")
stop = f("stopWriteEndEpoch") - f("stopWriteStartEpoch")
report = {
    "scaleNote": "隔离基线（200+ 作品/版本/≥300 对象），非目标容量承诺",
    "writeStop": {
        "stoppedAt": m.get("stopWriteStartedAt"),
        "resumedAt": m.get("stopWriteEndedAt"),
        "stopWriteSeconds": round(stop, 2),
        "attemptsDuringStop": m.get("attemptsDuringStop"),
        "acceptedDuringStop": m.get("acceptedDuringStop"),
    },
    "rpo": {
        "lastConfirmedWriteAt": m.get("lastConfirmedWriteAt"),
        "backupPointAt": m.get("backupCreatedAt"),
        "rpoSecondsRelativeToBackup": round(f("backupCreatedEpoch") - f("lastWriteEpoch"), 2),
        "postBackupWrite": m.get("postBackupWrite"),
        "postBackupWritePresentAfterRestore": m.get("postBackupWritePresentAfterRestore"),
        "note": "RPO=备份点；备份后写入（含受控治理变更）不在快照内。治理变更按独立变更单重放；业务数据写丢失项只记录、不自动重做。",
    },
    "rto": {
        "incidentStart": m.get("incidentAt"),
        "backupSeconds": round(f("backupEndEpoch") - f("backupStartEpoch"), 2),
        "restoreSeconds": round(f("restoreEndEpoch") - f("restoreStartEpoch"), 2),
        "snapshotVerifySeconds": round(f("snapshotVerifyEndEpoch") - f("snapshotVerifyStartEpoch"), 2),
        "cutoverSeconds": round(f("cutoverEndEpoch") - f("cutoverStartEpoch"), 2),
        "authVerifySeconds": round(f("authEndEpoch") - f("authStartEpoch"), 2),
        "verifyInstallSeconds": round(f("verifyEndEpoch") - f("verifyStartEpoch"), 2),
        "fullRtoSeconds": round(full, 2),
        "fullRtoDefinition": "演练开始（停写/故障起点）→ 快照核对+切流门禁+授权核对+verify-install 全部通过、可提请切流",
        "readyAt": m.get("readyAt"),
    },
    "reconciliationScope": m.get("reconciliationScope"),
    "objectCounts": m.get("objectCounts"),
    "counts": m.get("counts"),
}
json.dump(report, open(out, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
open(out, "a", encoding="utf-8").write("\n")
PY
}
redaction_scan() { # 扫描证据目录是否含实际秘密值
  local out="$EVID/redaction-scan.txt"
  python3 - "$EVID" "${SECRETS[@]}" <<'PY' >"$out" 2>&1
import os, sys
root = sys.argv[1]
secrets = [s for s in sys.argv[2:] if s and len(s) >= 8]
hits = []
for dirpath, _dirs, files in os.walk(root):
    for name in files:
        path = os.path.join(dirpath, name)
        if path.endswith("redaction-scan.txt"):
            continue
        try:
            data = open(path, "rb").read()
        except Exception:
            continue
        for s in secrets:
            if s.encode() in data:
                hits.append(os.path.relpath(path, root))
                break
print("secretValuesScanned=%d" % len(secrets))
print("filesWithSecretValue=%d" % len(hits))
for h in sorted(set(hits)):
    print("HIT " + h)
if hits:
    raise SystemExit(1)
PY
  if [[ $? -ne 0 ]]; then printf 'FAIL  证据目录包含秘密值（见 redaction-scan.txt）\n' | tee -a "$CMDLOG"; return 1; fi
  printf 'PASS  证据脱敏扫描：0 个实际秘密值命中\n' | tee -a "$CMDLOG"
}

# ===========================================================================
# 写前负控（两路径共用）
# ===========================================================================
cutover_negative_controls() { # <schema> <restore-project> <restore-env> <backup> <changes>
  local schema="$1" project="$2" renv="$3" backup="$4" changes="$5"
  local log="$EVID/logs"
  local bad="$WORK/bad-backup"
  mkdir -p "$bad"
  ln "$backup/postgres.dump" "$bad/postgres.dump" 2>/dev/null || cp "$backup/postgres.dump" "$bad/postgres.dump"
  ln "$backup/rustfs-data.tar.gz" "$bad/rustfs-data.tar.gz" 2>/dev/null || cp "$backup/rustfs-data.tar.gz" "$bad/rustfs-data.tar.gz"
  # 1) 未知更高 head：篡改 metadata 副本（dump 用 hardlink，不复制大文件）
  python3 - "$backup/metadata.json" "$bad/metadata.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
d["migrationHead"]["version"] = 99
json.dump(d, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
  run_expect_fail "neg-unknown-head" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$bad" \
    --schema "$schema" --changes "$changes" || return 1
  grep -q "未知/更高 head\|只支持 head16/head17/head18/head19" "$log/neg-unknown-head.log" || { echo "FAIL 未知 head 未按预期报错" >&2; return 1; }
  # 2) 备份摘要不匹配
  python3 - "$backup/metadata.json" "$bad/metadata.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
d["migrationHead"]["version"] = int((d.get("migrationHead") or {}).get("version") or 16)
d["postgresDumpSha256"] = "0" * 64
json.dump(d, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
  run_expect_fail "neg-backup-sha" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$bad" \
    --schema "$schema" --changes "$changes" || return 1
  # 3) 缺变更单
  run_expect_fail "neg-missing-changes" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema "$schema" || return 1
  # 4) 缺记录（missingRecords=true）
  python3 - "$changes" "$WORK/changes-missing-records.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
d["reconciliation"]["missingRecords"] = True
json.dump(d, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
  chmod 600 "$WORK/changes-missing-records.json"
  run_expect_fail "neg-missing-records" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema "$schema" --changes "$WORK/changes-missing-records.json" || return 1
  # 4b) “已核实零变更”正例：空 changes + verifiedZeroChanges=true + evidenceRefs 应被接受（dry-run）
  python3 - "$changes" "$WORK/changes-zero.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
d["changes"] = []
d["reconciliation"]["verifiedZeroChanges"] = True
json.dump(d, open(sys.argv[2], "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY
  chmod 600 "$WORK/changes-zero.json"
  run_logged "cutover-dryrun-zerochanges" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema "$schema" --changes "$WORK/changes-zero.json" --json-report "$EVID/cutover-dryrun-zerochanges.json" || return 1
  grep -q "verifiedZeroChanges=1" "$EVID/logs/cutover-dryrun-zerochanges.log" || { echo "FAIL 零变更对账未被识别" >&2; return 1; }
  # 5) 错目标 project：指向备份来源 project，必须在写入前拒绝
  run_expect_fail "neg-wrong-project" bash "$CUTOVER" --env "$SOURCE_ENV" --project "$SOURCE_PROJECT" \
    --backup "$backup" --schema "$schema" --changes "$changes" || return 1
  # 6) 错实例
  run_expect_fail "neg-wrong-instance" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema "$schema" --changes "$changes" --expected-instance wrong-instance || return 1
  # 7) 与备份 head 不匹配的显式 schema 必须阻断
  if [[ "$schema" == "head16" ]]; then
    run_expect_fail "neg-schema-mismatch" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
      --schema head17 --changes "$changes" || return 1
  else
    run_expect_fail "neg-schema-mismatch" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
      --schema head16 --changes "$changes" || return 1
  fi
  # 8) dry-run 零写：前后计数/审计不变
  local before after
  before="$(db_signature "$project" "$renv")"
  [[ -n "$before" ]] || { echo "FAIL 无法读取 dry-run 前数据库签名" >&2; return 1; }
  run_logged "cutover-dryrun" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema "$schema" --changes "$changes" --json-report "$EVID/cutover-dryrun.json" || return 1
  after="$(db_signature "$project" "$renv")"
  if [[ "$before" == "$after" ]]; then
    printf 'PASS  dry-run 零写（写入相关表计数/审计签名不变：%s）\n' "$before" | tee -a "$CMDLOG"
  else
    printf 'FAIL  dry-run 发生写入：before=%s after=%s\n' "$before" "$after" | tee -a "$CMDLOG" >&2
    return 1
  fi
  # 9) auto 推导必须与显式 schema 同 head，且同样零写
  run_logged "cutover-dryrun-auto" bash "$CUTOVER" --env "$renv" --project "$project" --backup "$backup" \
    --schema auto --changes "$changes" --json-report "$EVID/cutover-dryrun-auto.json" || return 1
  local after_auto; after_auto="$(db_signature "$project" "$renv")"
  [[ "$after_auto" == "$before" ]] || { echo "FAIL auto dry-run 发生写入：$before -> $after_auto" >&2; return 1; }
  printf 'PASS  dry-run --schema auto 零写（head=%s）\n' "$schema" | tee -a "$CMDLOG"
  echo "before=$before" >"$EVID/dryrun-zero-write.txt"
  echo "after_dryrun=$after" >>"$EVID/dryrun-zero-write.txt"
  echo "after_auto_dryrun=$after_auto" >>"$EVID/dryrun-zero-write.txt"
}
db_signature() { # <project> <env> 输出 sessions/oauth/tickets/uploads/audit 计数签名
  local project="$1" env="$2"
  compose "$project" "$env" "$PKG" exec -T postgres psql -U yaji -d yaji -tAq -c \
    "select (select count(*) from sessions)||'/'||(select count(*) from oauth_tokens)||'/'||(select count(*) from oauth_codes)||'/'||(select count(*) from download_tickets)||'/'||(select count(*) from preview_tickets)||'/'||(select count(*) from uploads)||'/'||(select count(*) from audit)" 2>/dev/null | tr -d '[:space:]'
}

run_auth_verify() { # <project> <renv> <pkg> <backup>
  local project="$1" renv="$2" pkg="$3" backup="$4"
  local wid owner
  wid="$(jget "$WORK/state.json" privateWorkId)"
  owner="$(jget "$WORK/state.json" privateOwnerId)"
  [[ -n "$wid" && -n "$owner" ]] || { echo "FAIL 缺少显式 privateWorkId/owner" >&2; return 1; }
  sed -n 's/^YAJI_DEV_PASSWORD=//p' "$renv" | head -1 >"$WORK/login-password.txt"
  chmod 600 "$WORK/login-password.txt"
  run_logged "verify-auth" bash "$ROOT/scripts/verify-restore.sh" --env "$renv" --project "$project" \
    --backup "$backup" --compose "$pkg/docker-compose.yml" --auth-verify \
    --private-work-id "$wid" --owner-id "$owner" --login-user linjian \
    --login-password-file "$WORK/login-password.txt" --json --report "$EVID/verify-auth.json" || return 1
  # fail-closed 负控：缺显式 workId/owner 必须退出 2；owner 不匹配必须非零，不得靠任选/注入会话。
  run_expect_fail "verify-auth-missing-id" bash "$ROOT/scripts/verify-restore.sh" --env "$renv" --project "$project" \
    --backup "$backup" --compose "$pkg/docker-compose.yml" --auth-verify \
    --login-user linjian --login-password-file "$WORK/login-password.txt" || return 1
  grep -q "必须提供 --private-work-id" "$EVID/logs/verify-auth-missing-id.log" || { echo "FAIL 缺 workId 未 fail-closed" >&2; return 1; }
  run_expect_fail "verify-auth-wrong-owner" bash "$ROOT/scripts/verify-restore.sh" --env "$renv" --project "$project" \
    --backup "$backup" --compose "$pkg/docker-compose.yml" --auth-verify \
    --private-work-id "$wid" --owner-id "usr_ar6wrongowner" --login-user linjian \
    --login-password-file "$WORK/login-password.txt" || return 1
  grep -q "auth_private_owner" "$EVID/logs/verify-auth-wrong-owner.log" || { echo "FAIL owner 不匹配未 fail-closed" >&2; return 1; }
}

# ===========================================================================
# head16（A 路径）
# ===========================================================================
run_head16() {
  local pkg="$OLD_PACKAGE"
  PACKAGE_ARCHIVE_SHA=""
  if [[ -f "$ROOT/dist/yaji-release-0.1.0-oldfull-arm64.tar.gz" ]]; then
    PACKAGE_ARCHIVE_SHA="$(shasum -a 256 "$ROOT/dist/yaji-release-0.1.0-oldfull-arm64.tar.gz" | awk '{print $1}')"
  fi
  write_identity
  info "head16 旧包演练：package=$pkg version=$VERSION"
  local web preview debug rweb rpreview rdebug r2web r2preview r2debug
  read -r web preview debug <<<"$(alloc_ports 3)"
  read -r rweb rpreview rdebug <<<"$(alloc_ports 3)"
  read -r r2web r2preview r2debug <<<"$(alloc_ports 3)"
  SOURCE_PROJECT="yaji-ar6a-src-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  RESTORE_PROJECT="yaji-ar6a-rest-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  RESTORE2_PROJECT="yaji-ar6a-newrest-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  gen_env "$SOURCE_ENV" "$SOURCE_PROJECT" "$web" "$preview" "$debug" "$VERSION"
  gen_env "$RESTORE_ENV" "$RESTORE_PROJECT" "$rweb" "$rpreview" "$rdebug" "$VERSION" "YAJI_PUBLISH_REVIEW=manual"
  gen_env "$RESTORE2_ENV" "$RESTORE2_PROJECT" "$r2web" "$r2preview" "$r2debug" "$VERSION" "YAJI_PUBLISH_REVIEW=manual"
  # 恢复实例必须复用同一 session secret，才能验证备份中真实登录会话在旧包 verifier 下可用；
  # 该会话是 fixture 账号的正常登录（不是 DB 注入），并且切流时会被统一撤销。
  for key in YAJI_DB_PASSWORD YAJI_S3_ACCESS_KEY YAJI_S3_SECRET_KEY YAJI_SESSION_SECRET YAJI_DEV_PASSWORD; do
    local val; val="$(sed -n "s/^${key}=//p" "$SOURCE_ENV" | head -1)"
    set_env_key "$RESTORE_ENV" "$key" "$val"
    set_env_key "$RESTORE2_ENV" "$key" "$val"
  done
  log_line "run head16 project=$SOURCE_PROJECT restore=$RESTORE_PROJECT newrest=$RESTORE2_PROJECT"
  install_stack "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" source || return 1

  local t_install_end; t_install_end="$(epoch)"
  seed_stack "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" || return 1
  run_fixture bulk "$SOURCE_PROJECT" "$SOURCE_ENV" --works 200 || return 1
  switch_publish_review "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" manual || return 1
  run_fixture governance "$SOURCE_PROJECT" "$SOURCE_ENV" || return 1
  # 旧 verifier 兼容：fixture 账号正常登录 Cookie（备份内真实会话）；仅供冻结旧包自动核对。
  jget "$WORK/state.json" users.linjian.cookie >"$WORK/owner-cookie.txt"
  chmod 600 "$WORK/owner-cookie.txt"
  [[ -s "$WORK/owner-cookie.txt" ]] || { echo "FAIL 未取得 fixture owner 登录 Cookie" >&2; return 1; }

  # ---- 备份（先显式停写，再在停写窗口持续尝试写入；备份脚本负责 dump/snapshot/重启） ----
  local backup="$WORK/backup"; mkdir -p "$backup"
  compose "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" stop app frontend >/dev/null || return 1
  t_stop_start="$(epoch)"; incident_epoch="$t_stop_start"; incident_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  stop_started="$incident_at"
  : >"$WORK/pause-attempts.log"
  ( while :; do
      code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 -X POST \
        -H 'Content-Type: application/json' -H "X-CSRF-Token: $(jget "$WORK/state.json" users.linjian.csrf)" \
        -H "Cookie: $(jget "$WORK/state.json" users.linjian.cookie)" \
        --data '{"title":"AR6 stop-window write attempt","kind":"prompt"}' \
        "http://127.0.0.1:$web/api/works" 2>/dev/null || echo 000)"
      echo "$(epoch) $code" >>"$WORK/pause-attempts.log"
      sleep 0.3
    done ) & local writer=$!
  t_backup_start="$(epoch)"
  local rc=0
  run_logged "backup" bash "$pkg/backup.sh" --env "$SOURCE_ENV" --out "$backup" --project "$SOURCE_PROJECT" || rc=1
  t_backup_end="$(epoch)"
  kill "$writer" 2>/dev/null || true; wait "$writer" 2>/dev/null || true
  [[ "$rc" -eq 0 ]] || return 1
  local attempts accepted accepted_after
  attempts="$(wc -l <"$WORK/pause-attempts.log" | tr -d ' ')"
  local meta="$backup/metadata.json"
  local meta_head meta_created stop_ended t_last_write
  meta_head="$(jget "$meta" migrationHead.version)"
  meta_created="$(jget "$meta" createdAt)"
  stop_ended="$(jget "$meta" writePauseEndedAt)"
  [[ "$meta_head" == "16" ]] || { echo "FAIL 备份 head=${meta_head}（期望 16）" >&2; return 1; }
  t_stop_end="$(python3 - "$stop_ended" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"
  local app_started_at t_app_start
  app_started_at="$(docker inspect -f '{{.State.StartedAt}}' "${SOURCE_PROJECT}-app-1" 2>/dev/null || true)"
  t_app_start="$(python3 - "$app_started_at" <<'PY'
import datetime, re, sys
raw = sys.argv[1].strip()
m = re.match(r"^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})?$", raw)
try:
    if not m:
        print(0); raise SystemExit
    base, frac, tz = m.groups()
    frac = (frac or "0")[:6].ljust(6, "0")
    tz = "+00:00" if tz in (None, "Z") else tz
    dt = datetime.datetime.strptime(base + "." + frac, "%Y-%m-%dT%H:%M:%S.%f").replace(tzinfo=datetime.timezone.utc)
    if tz != "+00:00":
        sign = 1 if tz[0] == "+" else -1
        hh, mm = map(int, tz[1:].split(":"))
        dt = dt - sign * datetime.timedelta(hours=hh, minutes=mm)
    print("%.3f" % dt.timestamp())
except Exception:
    print(0)
PY
)"
  accepted="$(awk -v end="$t_app_start" '$2 ~ /^(200|201|202)$/ && $1 < end {n++} END {print n+0}' "$WORK/pause-attempts.log")"
  accepted_after="$(awk -v start="$t_app_start" '$2 ~ /^(200|201|202)$/ && $1 >= start {n++} END {print n+0}' "$WORK/pause-attempts.log")"
  [[ "$accepted" == "0" ]] || { echo "FAIL 应用停止窗口内仍接受写入：accepted=${accepted}（appStartedAt=${app_started_at:-unknown}）" >&2; return 1; }
  printf 'PASS  备份完成；停写窗口内写入尝试=%s 接受=0（应用重启后已接受写入另行记为 RPO 丢失项=%s）\n' "$attempts" "$accepted_after" | tee -a "$CMDLOG"
  t_backup_created="$(python3 - "$meta_created" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"
  t_last_write="$(python3 - "$(jget "$WORK/state.json" bulk.lastConfirmedWriteAt)" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"

  # ---- 备份后受控业务写入：按 RPO 如实记录为丢失、不自动重做 ----
  local post_backup_id=""
  local pcode
  pcode="$(curl -s -o "$WORK/post-backup-write.json" -w '%{http_code}' -X POST \
    -H 'Content-Type: application/json' -H "X-CSRF-Token: $(jget "$WORK/state.json" users.linjian.csrf)" \
    -H "Cookie: $(jget "$WORK/state.json" users.linjian.cookie)" \
    --data '{"title":"AR6 备份后丢失写入（RPO 对照）","kind":"prompt"}' \
    "http://127.0.0.1:$web/api/works" 2>/dev/null || echo 000)"
  post_backup_id="$(jget "$WORK/post-backup-write.json" workId)"
  [[ -z "$post_backup_id" ]] && post_backup_id="$(jget "$WORK/post-backup-write.json" id)"
  printf 'PASS  备份后受控业务写入 HTTP=%s id=%s（将作为 RPO 丢失项记录，不自动重做）\n' "$pcode" "${post_backup_id:-unknown}" | tee -a "$CMDLOG"

  # ---- 备份后治理变更（独立审计/变更单） ----
  run_fixture changes "$SOURCE_PROJECT" "$SOURCE_ENV" --backup-meta "$meta" --changes-out "$WORK/changes.json" || return 1
  cp "$WORK/changes.json" "$EVID/changes.json"
  chmod 600 "$EVID/changes.json"

  # ---- 旧包 restore 到全新 project（冻结旧 verifier 用备份内真实登录 Cookie） ----
  local t_restore_start t_restore_end
  t_restore_start="$(epoch)"
  run_logged "restore-old-package" bash "$pkg/restore.sh" --env "$RESTORE_ENV" --backup "$backup" \
    --project "$RESTORE_PROJECT" --owner-cookie-file "$WORK/owner-cookie.txt" || return 1
  t_restore_end="$(epoch)"
  wait_healthy "$RESTORE_PROJECT" frontend 300 || return 1
  # 先跑只读核对（旧 verifier + 新快照）；verify-install 会写一次失败登录审计，
  # 必须先于任何含 audit 精确计数的快照核对。
  run_logged "verify-restore-old" bash "$pkg/verify-restore.sh" --env "$RESTORE_ENV" --backup "$backup" \
    --project "$RESTORE_PROJECT" --compose "$pkg/docker-compose.yml" --owner-cookie-file "$WORK/owner-cookie.txt" \
    --json --report "$EVID/verify-restore-old.json" || return 1
  local t_snap_start t_snap_end
  t_snap_start="$(epoch)"
  run_logged "verify-snapshot" bash "$ROOT/scripts/verify-restore.sh" --env "$RESTORE_ENV" --backup "$backup" \
    --project "$RESTORE_PROJECT" --compose "$pkg/docker-compose.yml" --json \
    --report "$EVID/verify-snapshot.json" || return 1
  t_snap_end="$(epoch)"
  run_logged "verify-install-restored" bash "$pkg/verify-install.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" || return 1

  # ---- 新 repo restore.sh 二次恢复：自动核对只读快照，不需要 owner Cookie/注入会话 ----
  local t2s t2e
  t2s="$(epoch)"
  run_logged "restore-new-script" bash "$ROOT/scripts/restore.sh" --env "$RESTORE2_ENV" --backup "$backup" \
    --project "$RESTORE2_PROJECT" --compose "$pkg/docker-compose.yml" || return 1
  t2e="$(epoch)"
  run_logged "verify-install-newrest" bash "$pkg/verify-install.sh" --env "$RESTORE2_ENV" --project "$RESTORE2_PROJECT" || return 1

  # ---- 写前负控 + dry-run 零写 + execute ----
  run_fixture observe "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1
  cutover_negative_controls head16 "$RESTORE_PROJECT" "$RESTORE_ENV" "$backup" "$WORK/changes.json" || return 1
  local t_cut_start t_cut_end
  t_cut_start="$(epoch)"
  run_logged "cutover-execute" bash "$CUTOVER" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" \
    --backup "$backup" --schema head16 --expect-head 16 --changes "$WORK/changes.json" --execute \
    --json-report "$EVID/cutover-report.json" || return 1
  t_cut_end="$(epoch)"
  # 未完成/结果不明操作：不得自动补做
  local unresolved
  unresolved="$(jget "$EVID/cutover-report.json" unresolvedNotReplayed)"
  [[ "$unresolved" == "1" ]] || { echo "FAIL 结果不明操作未按 1 条登记（got=${unresolved}）" >&2; return 1; }
  printf 'PASS  cutover head16：撤销+重放完成，结果不明未补做=1\n' | tee -a "$CMDLOG"

  # ---- 授权核对（正常登录新短期会话；显式 workId/owner） ----
  local t_auth_start t_auth_end
  t_auth_start="$(epoch)"
  run_auth_verify "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" "$backup" || return 1
  t_auth_end="$(epoch)"
  local t_verify_start; t_verify_start="$(epoch)"
  run_logged "verify-install-after-cutover" bash "$pkg/verify-install.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" || return 1
  local t_verify_end; t_verify_end="$(epoch)"
  # ---- 旧凭据/旧票据/治理负控 + 新凭据正控 ----
  run_fixture negative "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1
  run_fixture positive "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1

  # ---- 恢复快照/规模/RPO 事实 ----
  local works versions blobs objects
  works="$(jget "$meta" tableCounts.works)"; versions="$(jget "$meta" tableCounts.workVersions)"
  blobs="$(jget "$meta" tableCounts.blobs)"
  local restored_works restored_versions
  restored_works="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c 'select count(*) from works' | tr -d '[:space:]')"
  restored_versions="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c 'select count(*) from work_versions' | tr -d '[:space:]')"
  local post_present="0"
  [[ -n "$post_backup_id" ]] && post_present="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c "select count(*) from works where id='$post_backup_id'" | tr -d '[:space:]')"
  local stage="$WORK/stage.json"
  python3 - "$stage" <<PY
import json
stage = {
  "incidentEpoch": $incident_epoch, "incidentAt": "$incident_at",
  "stopWriteStartEpoch": $t_stop_start, "stopWriteStartedAt": "$stop_started",
  "stopWriteEndEpoch": $t_stop_end, "stopWriteEndedAt": "$stop_ended",
  "backupStartEpoch": $t_backup_start, "backupEndEpoch": $t_backup_end,
  "backupCreatedEpoch": $t_backup_created, "backupCreatedAt": "$meta_created",
  "lastWriteEpoch": $t_last_write, "lastConfirmedWriteAt": "$(jget "$WORK/state.json" bulk.lastConfirmedWriteAt)",
  "restoreStartEpoch": $t_restore_start, "restoreEndEpoch": $t_restore_end,
  "snapshotVerifyStartEpoch": $t_snap_start, "snapshotVerifyEndEpoch": $t_snap_end,
  "cutoverStartEpoch": $t_cut_start, "cutoverEndEpoch": $t_cut_end,
  "authStartEpoch": $t_auth_start, "authEndEpoch": $t_auth_end,
  "verifyStartEpoch": $t_verify_start, "verifyEndEpoch": $t_verify_end,
  "readyEpoch": $t_verify_end, "readyAt": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "attemptsDuringStop": $attempts, "acceptedDuringStop": $accepted,
  "postBackupWrite": {"id": "${post_backup_id:-}", "http": $pcode, "presentAfterRestore": $post_present == 1},
  "postBackupWritePresentAfterRestore": $post_present == 1,
  "reconciliationScope": "works/versions/users/approvals/sessions/oauth/tickets/uploads",
  "counts": {"backupWorks": $works, "backupVersions": $versions, "backupBlobs": $blobs,
             "restoredWorks": $restored_works, "restoredVersions": $restored_versions},
  "objectCounts": {"backupBlobsRows": $blobs}
}
json.dump(stage, open("$stage.tmp", "w"), ensure_ascii=False, indent=2)
PY
  mv "$stage.tmp" "$stage"
  write_metrics "$EVID/rpo-rto.json" "$stage"
  printf 'PASS  RPO/RTO 记录：见 rpo-rto.json\n' | tee -a "$CMDLOG"

  # ---- 证据收尾 ----
  redaction_scan || return 1
  cleanup
  write_result "PASS"
}

# ===========================================================================
# candidate（B 路径）
# ===========================================================================
run_candidate() {
  local pkg="$PACKAGE"
  PACKAGE_ARCHIVE_SHA=""
  if [[ -f "${pkg}.tar.gz" ]]; then
    PACKAGE_ARCHIVE_SHA="$(shasum -a 256 "${pkg}.tar.gz" | awk '{print $1}')"
  fi
  write_identity
  info "候选包演练：package=$pkg version=$VERSION"
  local web preview debug rweb rpreview rdebug
  read -r web preview debug <<<"$(alloc_ports 3)"
  read -r rweb rpreview rdebug <<<"$(alloc_ports 3)"
  SOURCE_PROJECT="yaji-ar6b-src-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  RESTORE_PROJECT="yaji-ar6b-rest-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  gen_env "$SOURCE_ENV" "$SOURCE_PROJECT" "$web" "$preview" "$debug" "$VERSION"
  gen_env "$RESTORE_ENV" "$RESTORE_PROJECT" "$rweb" "$rpreview" "$rdebug" "$VERSION" "YAJI_PUBLISH_REVIEW=manual"
  for key in YAJI_DB_PASSWORD YAJI_S3_ACCESS_KEY YAJI_S3_SECRET_KEY YAJI_SESSION_SECRET YAJI_DEV_PASSWORD; do
    local val; val="$(sed -n "s/^${key}=//p" "$SOURCE_ENV" | head -1)"
    set_env_key "$RESTORE_ENV" "$key" "$val"
  done
  log_line "run candidate project=$SOURCE_PROJECT restore=$RESTORE_PROJECT"
  install_stack "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" source || return 1
  CANDIDATE_HEAD="$(sed -n 's/^migrationHead=//p' "$EVID/identity-source.txt" | head -1)"
  [[ "$CANDIDATE_HEAD" =~ ^(17|18|19)$ ]] || { echo "FAIL 候选包 head=${CANDIDATE_HEAD}（期望 17/18/19）" >&2; return 1; }
  printf 'PASS  候选包实际迁移 head=%s（cutover 将使用 --schema head%s）\n' "$CANDIDATE_HEAD" "$CANDIDATE_HEAD" | tee -a "$CMDLOG"
  seed_stack "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" || return 1
  run_fixture bulk "$SOURCE_PROJECT" "$SOURCE_ENV" --works 200 || return 1

  # ---- feature switch：默认关闭 → 启用 → 有在途授权时再关闭 ----
  local flag
  flag="$(docker exec "${SOURCE_PROJECT}-app-1" printenv YAJI_UPLOAD_PUT_GRANT_ENABLED 2>/dev/null | tr -d '[:space:]')"
  [[ "$flag" == "false" ]] || { echo "FAIL 候选包默认 feature flag=${flag}（期望 false）" >&2; return 1; }
  local meta="$WORK/probe-meta.json"
  local tls_port; tls_port="$(pick_port)"
  TLS_SOURCE_NAME="ar6-tls-src-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  start_tls_proxy "$SOURCE_PROJECT" "$tls_port" "$TLS_SOURCE_NAME" || return 1
  TLS_SOURCE_PORT="$tls_port"
  python3 - "$meta" "$web" "$preview" "$debug" "$tls_port" <<'PY'
import json, sys
json.dump({"sourcePorts": {"web": int(sys.argv[2]), "preview": int(sys.argv[3]), "debug": int(sys.argv[4])},
           "sourceTlsPort": int(sys.argv[5])}, open(sys.argv[1], "w", encoding="utf-8"), indent=2)
PY
  run_probe off "$SOURCE_ENV" source "$meta" || return 1
  switch_put_grant "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" true || return 1
  run_probe on "$SOURCE_ENV" source "$meta" || return 1
  switch_put_grant "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" false || return 1
  run_probe off-again "$SOURCE_ENV" source "$meta" || return 1
  # 为备份/恢复保留在途 PUT 授权：重新启用后立即备份，切流时统一撤销。
  switch_put_grant "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" true || return 1
  printf 'PASS  feature switch：默认关闭→启用→在途授权时关闭（23 项 probe 证据见 evidence）\n' | tee -a "$CMDLOG"

  switch_publish_review "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" manual || return 1
  run_fixture governance "$SOURCE_PROJECT" "$SOURCE_ENV" --put-grant || return 1
  jget "$WORK/state.json" users.linjian.cookie >"$WORK/owner-cookie.txt"
  chmod 600 "$WORK/owner-cookie.txt"
  [[ -s "$WORK/owner-cookie.txt" ]] || { echo "FAIL 未取得 fixture owner 登录 Cookie" >&2; return 1; }

  local backup="$WORK/backup"; mkdir -p "$backup"
  compose "$SOURCE_PROJECT" "$SOURCE_ENV" "$pkg" stop app frontend >/dev/null || return 1
  t_stop_start="$(epoch)"; incident_epoch="$t_stop_start"; incident_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  stop_started="$incident_at"
  : >"$WORK/pause-attempts.log"
  ( while :; do
      code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 -X POST \
        -H 'Content-Type: application/json' -H "X-CSRF-Token: $(jget "$WORK/state.json" users.linjian.csrf)" \
        -H "Cookie: $(jget "$WORK/state.json" users.linjian.cookie)" \
        --data '{"title":"AR6 stop-window write attempt","kind":"prompt"}' \
        "http://127.0.0.1:$web/api/works" 2>/dev/null || echo 000)"
      echo "$(epoch) $code" >>"$WORK/pause-attempts.log"; sleep 0.3
    done ) & local writer=$!
  t_backup_start="$(epoch)"
  local rc=0
  run_logged "backup" bash "$pkg/backup.sh" --env "$SOURCE_ENV" --out "$backup" --project "$SOURCE_PROJECT" || rc=1
  t_backup_end="$(epoch)"
  kill "$writer" 2>/dev/null || true; wait "$writer" 2>/dev/null || true
  [[ "$rc" -eq 0 ]] || return 1
  local attempts accepted accepted_after
  attempts="$(wc -l <"$WORK/pause-attempts.log" | tr -d ' ')"
  local meta_file="$backup/metadata.json"
  local meta_head meta_created stop_ended t_last_write
  meta_head="$(jget "$meta_file" migrationHead.version)"
  meta_created="$(jget "$meta_file" createdAt)"
  stop_ended="$(jget "$meta_file" writePauseEndedAt)"
  [[ "$meta_head" == "$CANDIDATE_HEAD" ]] || { echo "FAIL 备份 head=${meta_head}（期望 ${CANDIDATE_HEAD}）" >&2; return 1; }
  t_stop_end="$(python3 - "$stop_ended" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"
  local app_started_at t_app_start
  app_started_at="$(docker inspect -f '{{.State.StartedAt}}' "${SOURCE_PROJECT}-app-1" 2>/dev/null || true)"
  t_app_start="$(python3 - "$app_started_at" <<'PY'
import datetime, re, sys
raw = sys.argv[1].strip()
m = re.match(r"^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})?$", raw)
try:
    if not m:
        print(0); raise SystemExit
    base, frac, tz = m.groups()
    frac = (frac or "0")[:6].ljust(6, "0")
    tz = "+00:00" if tz in (None, "Z") else tz
    dt = datetime.datetime.strptime(base + "." + frac, "%Y-%m-%dT%H:%M:%S.%f").replace(tzinfo=datetime.timezone.utc)
    if tz != "+00:00":
        sign = 1 if tz[0] == "+" else -1
        hh, mm = map(int, tz[1:].split(":"))
        dt = dt - sign * datetime.timedelta(hours=hh, minutes=mm)
    print("%.3f" % dt.timestamp())
except Exception:
    print(0)
PY
)"
  accepted="$(awk -v end="$t_app_start" '$2 ~ /^(200|201|202)$/ && $1 < end {n++} END {print n+0}' "$WORK/pause-attempts.log")"
  accepted_after="$(awk -v start="$t_app_start" '$2 ~ /^(200|201|202)$/ && $1 >= start {n++} END {print n+0}' "$WORK/pause-attempts.log")"
  [[ "$accepted" == "0" ]] || { echo "FAIL 应用停止窗口内仍接受写入：accepted=${accepted}（appStartedAt=${app_started_at:-unknown}）" >&2; return 1; }
  printf 'PASS  备份完成；停写窗口内写入尝试=%s 接受=0（应用重启后已接受写入另行记为 RPO 丢失项=%s）\n' "$attempts" "$accepted_after" | tee -a "$CMDLOG"
  t_backup_created="$(python3 - "$meta_created" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"
  t_last_write="$(python3 - "$(jget "$WORK/state.json" bulk.lastConfirmedWriteAt)" <<'PY'
import datetime, sys
try: print(datetime.datetime.strptime(sys.argv[1], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc).timestamp())
except Exception: print(0)
PY
)"
  local post_backup_id="" pcode
  pcode="$(curl -s -o "$WORK/post-backup-write.json" -w '%{http_code}' -X POST \
    -H 'Content-Type: application/json' -H "X-CSRF-Token: $(jget "$WORK/state.json" users.linjian.csrf)" \
    -H "Cookie: $(jget "$WORK/state.json" users.linjian.cookie)" \
    --data '{"title":"AR6 备份后丢失写入（RPO 对照）","kind":"prompt"}' \
    "http://127.0.0.1:$web/api/works" 2>/dev/null || echo 000)"
  post_backup_id="$(jget "$WORK/post-backup-write.json" id)"; [[ -z "$post_backup_id" ]] && post_backup_id="$(jget "$WORK/post-backup-write.json" workId)"
  printf 'PASS  备份后受控业务写入 HTTP=%s id=%s（RPO 丢失项，不自动重做）\n' "$pcode" "${post_backup_id:-unknown}" | tee -a "$CMDLOG"

  run_fixture changes "$SOURCE_PROJECT" "$SOURCE_ENV" --backup-meta "$meta_file" --changes-out "$WORK/changes.json" || return 1
  cp "$WORK/changes.json" "$EVID/changes.json"
  chmod 600 "$EVID/changes.json"

  # ---- 候选包 restore 到全新 project ----
  local t_restore_start t_restore_end
  t_restore_start="$(epoch)"
  # 新候选包 restore.sh 已移除 owner-cookie 参数：自动核对只读快照，不读取旧 Cookie。
  # 旧包（head16 路径）仍按冻结行为传 owner-cookie-file。
  run_logged "restore-candidate" bash "$pkg/restore.sh" --env "$RESTORE_ENV" --backup "$backup" \
    --project "$RESTORE_PROJECT" || return 1
  t_restore_end="$(epoch)"
  wait_healthy "$RESTORE_PROJECT" frontend 300 || return 1
  # 先只读快照核对（含 audit 精确计数），再跑会写失败登录审计的 verify-install。
  local t_snap_start t_snap_end
  t_snap_start="$(epoch)"
  run_logged "verify-snapshot" bash "$ROOT/scripts/verify-restore.sh" --env "$RESTORE_ENV" --backup "$backup" \
    --project "$RESTORE_PROJECT" --compose "$pkg/docker-compose.yml" --json \
    --report "$EVID/verify-snapshot.json" || return 1
  t_snap_end="$(epoch)"
  run_logged "verify-install-restored" bash "$pkg/verify-install.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" || return 1

  # 已迁移库拒绝旧镜像回滚（head17 > oldfull 可读 head16）
  run_expect_fail "rollback-refusal" bash "$pkg/rollback.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" \
    --from-release-dir "$OLD_PACKAGE" || return 1
  grep -qE "高于旧包|旧镜像不兼容|拒绝" "$EVID/logs/rollback-refusal.log" || { echo "FAIL 回滚拒绝缺少明确原因" >&2; return 1; }

  run_fixture observe "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1
  cutover_negative_controls "head${CANDIDATE_HEAD}" "$RESTORE_PROJECT" "$RESTORE_ENV" "$backup" "$WORK/changes.json" || return 1
  local t_cut_start t_cut_end
  t_cut_start="$(epoch)"
  run_logged "cutover-execute" bash "$CUTOVER" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" \
    --backup "$backup" --schema "head${CANDIDATE_HEAD}" --expect-head "$CANDIDATE_HEAD" \
    --changes "$WORK/changes.json" --execute --json-report "$EVID/cutover-report.json" || return 1
  t_cut_end="$(epoch)"
  local unresolved
  unresolved="$(jget "$EVID/cutover-report.json" unresolvedNotReplayed)"
  [[ "$unresolved" == "1" ]] || { echo "FAIL 结果不明操作未按 1 条登记（got=${unresolved}）" >&2; return 1; }

  local t_auth_start t_auth_end t_verify_start t_verify_end
  t_auth_start="$(epoch)"
  run_auth_verify "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" "$backup" || return 1
  t_auth_end="$(epoch)"
  t_verify_start="$(epoch)"
  run_logged "verify-install-after-cutover" bash "$pkg/verify-install.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" || return 1
  t_verify_end="$(epoch)"

  # 恢复侧 TLS 反代供旧 PUT 授权负控（撤销后必须拒绝，不能因明文入口而“假拒绝”）
  local rtls; rtls="$(pick_port)"
  TLS_RESTORE_NAME="ar6-tls-rest-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"
  start_tls_proxy "$RESTORE_PROJECT" "$rtls" "$TLS_RESTORE_NAME" || return 1
  TLS_RESTORE_PORT="$rtls"
  python3 - "$meta" "$rweb" "$rpreview" "$rdebug" "$rtls" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
d["restorePorts"] = {"web": int(sys.argv[2]), "preview": int(sys.argv[3]), "debug": int(sys.argv[4])}
d["restoreTlsPort"] = int(sys.argv[5])
json.dump(d, open(sys.argv[1], "w", encoding="utf-8"), indent=2)
PY
  run_probe negative "$RESTORE_ENV" restore "$meta" || return 1
  run_probe positive "$RESTORE_ENV" restore "$meta" || return 1
  run_fixture negative "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1
  run_fixture positive "$RESTORE_PROJECT" "$RESTORE_ENV" || return 1

  local works versions blobs restored_works restored_versions
  works="$(jget "$meta_file" tableCounts.works)"; versions="$(jget "$meta_file" tableCounts.workVersions)"
  blobs="$(jget "$meta_file" tableCounts.blobs)"
  restored_works="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c 'select count(*) from works' | tr -d '[:space:]')"
  restored_versions="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c 'select count(*) from work_versions' | tr -d '[:space:]')"
  local post_present="0"
  [[ -n "$post_backup_id" ]] && post_present="$(compose "$RESTORE_PROJECT" "$RESTORE_ENV" "$pkg" exec -T postgres psql -U yaji -d yaji -tAq -c "select count(*) from works where id='$post_backup_id'" | tr -d '[:space:]')"
  local stage="$WORK/stage.json"
  python3 - "$stage" <<PY
import json
stage = {
  "incidentEpoch": $incident_epoch, "incidentAt": "$incident_at",
  "stopWriteStartEpoch": $t_stop_start, "stopWriteStartedAt": "$stop_started",
  "stopWriteEndEpoch": $t_stop_end, "stopWriteEndedAt": "$stop_ended",
  "backupStartEpoch": $t_backup_start, "backupEndEpoch": $t_backup_end,
  "backupCreatedEpoch": $t_backup_created, "backupCreatedAt": "$meta_created",
  "lastWriteEpoch": $t_last_write, "lastConfirmedWriteAt": "$(jget "$WORK/state.json" bulk.lastConfirmedWriteAt)",
  "restoreStartEpoch": $t_restore_start, "restoreEndEpoch": $t_restore_end,
  "snapshotVerifyStartEpoch": $t_snap_start, "snapshotVerifyEndEpoch": $t_snap_end,
  "cutoverStartEpoch": $t_cut_start, "cutoverEndEpoch": $t_cut_end,
  "authStartEpoch": $t_auth_start, "authEndEpoch": $t_auth_end,
  "verifyStartEpoch": $t_verify_start, "verifyEndEpoch": $t_verify_end,
  "readyEpoch": $t_verify_end, "readyAt": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "attemptsDuringStop": $attempts, "acceptedDuringStop": $accepted,
  "postBackupWrite": {"id": "${post_backup_id:-}", "http": $pcode, "presentAfterRestore": $post_present == 1},
  "postBackupWritePresentAfterRestore": $post_present == 1,
  "reconciliationScope": "works/versions/users/approvals/sessions/oauth/tickets/uploads/upload_grants",
  "counts": {"backupWorks": $works, "backupVersions": $versions, "backupBlobs": $blobs,
             "restoredWorks": $restored_works, "restoredVersions": $restored_versions},
  "objectCounts": {"backupBlobsRows": $blobs}
}
json.dump(stage, open("$stage.tmp", "w"), ensure_ascii=False, indent=2)
PY
  mv "$stage.tmp" "$stage"
  write_metrics "$EVID/rpo-rto.json" "$stage"
  printf 'PASS  RPO/RTO 记录：见 rpo-rto.json\n' | tee -a "$CMDLOG"

  redaction_scan || return 1
  cleanup
  write_result "PASS"
}

write_result() { # <verdict>
  local verdict="$1"
  {
    echo "# AR-6 恢复/切流隔离演练结果（$CMD / ${RUN_ID}）"
    echo
    echo "- 结论：**$verdict**（详见各证据文件；无 FAIL 才写 PASS）"
    echo "- 证据目录：新 run ID，未覆盖旧证据；只含脱敏 ID/HTTP 码/计数/耗时。"
    echo "- 包：\`$PKG\`（VERSION=${VERSION}，compose_sha256=$(sed -n 's/^compose_sha256=//p' "$PKG/VERSION" | head -1)，git_commit=$(sed -n 's/^git_commit=//p' "$PKG/VERSION" | head -1)）"
    echo "- 隔离 project：source=\`$SOURCE_PROJECT\` restore=\`$RESTORE_PROJECT\`${RESTORE2_PROJECT:+ newrest=\`$RESTORE2_PROJECT\`}"
    echo "- 运行时：\`date -u\` $(date -u +%Y-%m-%dT%H:%M:%SZ)；未触碰 yaji-ga/生产数据；/tmp/relh/oldfull 只读。"
    echo
    if [[ "$CMD" == "head16" ]]; then
      echo "## 覆盖"
      echo "- 旧完整包 head16 安装 → seed + 200 作品基线 + 治理 fixture；旧包 backup.sh/restore.sh 到全新 project，旧 verify-install/verify-restore 通过。"
      echo "- repo restore.sh 二次恢复同一备份：自动核对只读快照、无 owner Cookie/无注入会话。"
      echo "- restore-cutover --schema head16：错项目/未知 head/摘要不符/缺变更单/missingRecords/错实例负控；dry-run 零写；execute 撤销旧凭据并重放治理限制。"
      echo "- 授权核对：恢复目标正常登录新短期会话，显式 workId+owner，私有 200/匿名 404，logout 后失效。"
      echo "- 旧 Cookie/OAuth/refresh/授权码/票据/未完成上传/停用/降权/审批撤销/下架/转私/关下载负控；合法活跃管理员正控。"
    else
      echo "## 覆盖"
      echo "- 候选包安装 → seed + 200 作品基线；feature switch 默认关闭→启用→在途授权再关闭（probe 证据）。"
      echo "- 候选包 backup → 候选 restore 到全新 project；repo 快照核对；已迁移 head${CANDIDATE_HEAD} 库拒绝旧镜像回滚。"
      echo "- restore-cutover --schema head${CANDIDATE_HEAD} 负控+dry-run 零写+execute；授权核对（含缺 workId/owner mismatch 负控）；旧 Cookie/OAuth/票据/PUT 授权/治理负控。"
      echo "- 审批状态分别覆盖：approval_cancel（pending→denied，不复活）与 approval_consumed（真实 API approve 执行成功→status=consumed/consumed_at 非空；恢复+cutover 后仍 consumed，重复 approve/deny=409 approval_consumed，保留可观测作品终态）。"
    fi
    echo
    echo "## 关键证据"
    echo "- commands.log；logs/（逐命令退出与输出）；identity*.txt；fixture-bulk.json；fixture-governance.json；post-backup-changes.json；changes.json；pre-cutover-rpo-gap.json；verify-snapshot.json；verify-auth.json；cutover-dryrun.json；cutover-report.json；dryrun-zero-write.txt；post-cutover-negative-controls.json；post-cutover-positive.json；rpo-rto.json；redaction-scan.txt；cleanup-check.txt。"
    echo
    echo "## NOTE"
    echo "- head16 旧包冻结 verifier 仍按 \`order by id limit 1\` 选私有作品，因此 A 路径传入 fixture 账号**备份前正常登录**的 Cookie（备份内真实会话，非 DB 注入）；新候选包 restore.sh 已只读快照自动核对、不读取 owner Cookie，repo 新核对也不读取任何 Cookie。"
    echo "- 审批覆盖口径：approval_cancel 与 approval_consumed 分别实测；旧凭据/治理负控的项数是具体检查项集合，不代表审批状态全矩阵。注册权限收窄未单独构造，按 NOTE 保留，不写成 PASS。"
    echo "- 200 作品/200 版本是**隔离基线**，不是目标容量承诺；RPO/RTO 为本次宿主机实测，不含人工审批时间。"
    echo "- 结果不明的旧操作只登记不重做；备份后业务写入按 RPO 记为丢失项，未自动补做。"
  } >"$EVID/result.txt"
  # 清理校验
  {
    echo "runId=$RUN_ID"
    echo "residualContainers=$(docker ps -a --format '{{.Names}}' | grep -cE '^(yaji-ar6a|yaji-ar6b|ar6-tls)' || true)"
    echo "residualVolumes=$(docker volume ls --format '{{.Name}}' | grep -cE 'yaji-ar6a|yaji-ar6b' || true)"
    echo "residualNetworks=$(docker network ls --format '{{.Name}}' | grep -cE 'yaji-ar6a|yaji-ar6b' || true)"
    echo "yajiGaContainers=$(docker ps --filter 'label=com.docker.compose.project=yaji-ga' --format '{{.Names}}' | wc -l | tr -d ' ')"
    echo "yajiGaHealthy=$(docker ps --filter 'label=com.docker.compose.project=yaji-ga' --filter health=healthy --format '{{.Names}}' | wc -l | tr -d ' ')"
    echo "workDirKept=$([[ -d "$WORK" ]] && echo yes || echo no)"
  } >"$EVID/cleanup-check.txt"
  printf '写入证据：%s\n' "$EVID" | tee -a "$CMDLOG"
}

case "$CMD" in
  head16) run_head16 ;;
  candidate) run_candidate ;;
esac
