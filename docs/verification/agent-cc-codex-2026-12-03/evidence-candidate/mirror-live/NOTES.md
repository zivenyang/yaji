# AR-4 镜像 live 补证说明（附加：非脚本生成，供评审对照）

本目录由 `scripts/mirror-live-verify.sh` 在隔离环境一次性生成：
隔离 compose project（真实 PostgreSQL + RustFS + 当前工作树 `yajid` + 公开
seed 作品/版本）→ 当前工作树 `go build ./cmd/yaji-mirror` → 真实 HTTP 回源，
proxy 与 sync 两种模式均覆盖撤销/重启/故障/恢复。脚本运行结果：
**PASS 110 / FAIL 0 / BLOCKED 0**，`cleanupOk=1`，脱敏扫描 `hits=0`。

## 1. 代码与构建绑定

- 运行时刻 `git HEAD=3c18e122c534f1491e38aa6d98d9374d3299990b`
  （见 `env.txt` / `commands.log` 首行）。本任务开始时基线为 `8a2ab98`；
  会话期间另一队友合入 `3c18e12`（release/0017 修复），**不是本任务提交，
  本任务未执行任何 git commit**。
- 镜像产品代码未受该提交影响：
  `git diff 8a2ab98..3c18e12 -- backend/internal/mirror backend/cmd/yaji-mirror`
  输出为空；运行时刻 `git status --porcelain -- backend/internal/mirror
  backend/cmd/yaji-mirror` 也为空。即镜像代码 = 任务基线，未改 `backend/**`。
- 镜像由当前工作树构建：`cd backend && go build -o <runtime>/bin/yaji-mirror
  ./cmd/yaji-mirror`，退出码 0，二进制 SHA-256
  `915b2fd3c28588b72a6068c5624ae349905f45d25e7e3e6b2268386ff984ea1b`
  （见 `commands.log`、`env.txt`、`build-mirror.log`）。
- 源站为隔离栈真实 `yajid`：迁移 head=17、seed users=3 / works=16，
  随机端口/随机口令/独立卷（见 `env.txt`、`cleanup.txt`）。

## 2. 需求 → 检查项对照

| 任务要求 | 证据（checks.txt / result.json） | 结果 |
|---|---|---|
| 缓存公开版本字节 | `PROXY-WARM-DIST-V1-200-SHA`、`PROXY-WARM-DIST-V2-200-SHA`、`SYNC-INITIAL-DIST-V1-200-SHA`（字节 SHA 与源站逐字节一致） | PASS |
| 源站 allowDownload=false → 403 download_disabled | `PROXY-SOURCE-DIST-403-DOWNLOAD_DISABLED`、`LF-SOURCE-DIST-403-DOWNLOAD_DISABLED` | PASS |
| 镜像停止该作品字节、不得回退缓存 | `PROXY-FRESH-VERSION-TRIGGERS-DENIAL-403`、`PROXY-DIST-V1-DENIED-403`、`PROXY-MANIFEST-V1-DENIED-403`、`PROXY-CACHE-BYTES-PURGED`（仅剩 packument）、`SYNC-DIST-DENIED-403`、`SYNC-MANIFEST-DENIED-403`、`SYNC-CACHE-BYTES-PURGED` | PASS |
| 重启镜像后仍拒绝 | `PROXY-RESTART-DIST-DENIED-403`、`PROXY-RESTART-DECISION-PERSISTED`、`SYNC-RESTART-DIST-DENIED-403`、`SYNC-RESTART-DECISION-PERSISTED` | PASS |
| 拒绝落盘失败不得复活 | `PF-PRECONDITION-DECISION-PATH-BLOCKED`、`PF-PERSIST-FAILURE-LOGGED`、`PF-INPROCESS-CACHED-DIST-DENIED-403`、`PF-RESTART-DIST-DENIED-403`、`PF-RESTART-DECISION-REVALIDATED`（重启后重新回源并落盘新拒绝） | PASS |
| 缓存清理失败不得复活 | `CF-PRECONDITION-INDEX-BLOCKED`、`CF-CLEANUP-FAILURE-LOGGED`、`CF-DECISION-PERSISTED`、`CF-OLD-CACHE-RESTORED`、`CF-RESTART-DIST-DENIED-403`（持久化拒绝先于旧缓存，无 stale） | PASS |
| 迟到回源不得复活 | `LF-LATE-RESPONSE-HELD`（真实 origin 的 200 被捕获后延迟投递）、`LF-LATE-FLIGHT-FINAL-403`、`LF-LATE-200-DID-NOT-RESURRECT`（gate hold 状态 `[200, 403]`，缓存无字节复活）、`LF-POST-DIST-DENIED-403` | PASS |
| packument 仍公开 | `PROXY-PACKUMENT-STILL-PUBLIC`、`PROXY-RESTART-PACKUMENT-200`、`SYNC-PACKUMENT-STILL-200`、`SYNC-RESTART-PACKUMENT-200` | PASS |
| 恢复后仅精确版逐版恢复 | `PROXY-RECOVERY-PACKUMENT-DOES-NOT-RESTORE-BYTES`（仅 packument 200 不清字节拒绝）、`PROXY-RECOVERY-V1-CONFIRMED-ONLY`、`PROXY-RECOVERY-V1-DIST-200-SHA`、`PROXY-RECOVERY-V2-CONFIRMED`、`PROXY-RECOVERY-V2-DIST-200-SHA`；sync 对应 `SYNC-RECOVERY-PER-VERSION-CONFIRMED` | PASS |
| sync 部分失败不刷新全量窗口 | `SYNC-PARTIAL-ERROR-OBSERVED`、`SYNC-PARTIAL-WINDOW-NOT-ADVANCED`（连续失败轮次 lastSyncAt 不变）、`SYNC-PARTIAL-VERSION-PROGRESS-NOT-REFRESHED`（失败版本 checkedAt 不刷新）、`SYNC-PARTIAL-STALE-READ-MARKED`、`SYNC-PARTIAL-RECOVERED` | PASS |
| 不转发访客凭据 | `PROXY-NO-CREDENTIAL-FORWARDING`、`GLOBAL-NO-CREDENTIAL-FORWARDING`（278 个镜像回源请求，gate 观测 authorization/cookie/transfer-token 均为 false） | PASS |

## 3. 已知残余窗口（如实记录，不计 PASS）

- 源站对公开 dist 的响应是 `Cache-Control: public, max-age=30, must-revalidate`
  （见 `origin/headers-dist-v1.txt`）；镜像自身 packument 30s / manifest·dist 60s TTL。
- 源站关闭下载后、镜像尚未做下一次权威检查前，已缓存 dist 仍可能返回 200：
  本次实测记录为 `NOTE PROXY-TTL-WINDOW-RESIDUAL`（`proxy-basic/headers-dist-within-ttl.txt`）。
  这不是撤销通过项；一旦镜像下一次回源观察到 `403 download_disabled`（本次用未缓存
  精确版触发，`PROXY-FRESH-VERSION-TRIGGERS-DENIAL-403`），该作品全部已缓存字节
  停止分发并清理，后续请求/重启均 403，不回退缓存或 stale。
- sync 部分失败期间，已缓存公开字节可按离线规则读取，但会标记
  `X-Yaji-Stale: 1`（`SYNC-PARTIAL-STALE-READ-MARKED`）；离线镜像不承诺即时撤销 SLA，
  该行为不视为撤销 PASS。

## 4. 清理与隔离

- 本次运行的隔离 project：`yaji-p4-mirlive-9edded2a`，已
  `down --state`（`downRc=0`）；独立残留核对：containers=0、volumes=0、network=0、
  yajid 进程 dead、5 个镜像实例端口清理后均不可连接（`cleanup.txt`，`cleanupOk=1`）。
- 探索阶段另有一次性隔离 project `yaji-p4-mirlive-166361da`（用于脚本调试），
  也已 down 并核对 0 残留；不作为最终运行主体。
- 未触碰 `yaji-ga`/生产数据、未改 `backend/**`、未 git commit。
- 运行目录（含隔离栈随机口令/缓存）在证据落盘和扫描后由脚本删除，
  `/tmp` 与栈目录均无 `yaji-p4-mirlive` 残留。

## 5. 证据索引

- `env.txt`：脱敏环境、HEAD、镜像构建 SHA、隔离 project/端口/head/seed。
- `commands.log`：118 条命令（栈启动、go build、curl、API、gate/sleep）及退出码
  与 HTTP 状态。
- `checks.txt` / `result.json`：110 项检查（PASS 110 / FAIL 0 / BLOCKED 0）。
- `gate/request-log.jsonl`：278 个镜像回源请求（路径、上游状态、延迟注入、
  访客凭据头布尔标记；不含任何头值/令牌）。
- `origin/`、`proxy-basic/`、`proxy-persist-fail/`、`proxy-cleanup-fail/`、
  `proxy-late/`、`sync-main/`：逐请求脱敏响应头、响应体/SHA、缓存 index、
  `distribution-decisions.json`、镜像日志、重启前后 status/decisions 快照。
- `cleanup.txt`、`scan-secrets.txt`、`summary.md`、`verifier.log`。
