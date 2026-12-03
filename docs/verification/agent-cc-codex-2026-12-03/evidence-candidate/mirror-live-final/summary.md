# AR-4 真实镜像 proxy/sync 撤销补证（live）

- 生成时间：2026-12-03T08:44:45.903+00:00
- 结果：PASS 110 / FAIL 0 / BLOCKED 0
- 环境与构建：见 env.txt、commands.log、build-mirror.log
- 源站：隔离 compose project 内真实 yajid（PG + RustFS + 公开 seed 作品/版本）
- 镜像：当前工作树 go build ./cmd/yaji-mirror，文件系统缓存 + 独立端口
- 透明 gate：真实 origin 原样转发；仅记录访客凭据头是否被镜像转发、按路径注入 5xx、对已取得的 200 延迟投递（迟到在途响应）

## 检查结果

| 结果 | 检查 | 期望 | 实际 |
|---|---|---|---|
| PASS | STACK-UP |  | 隔离 compose project 启动完成（rc=0） |
| PASS | STACK-ISOLATION |  | 独立 compose project=yaji-p4-mirlive-784dc1e9（非 yaji） |
| PASS | STACK-MIGRATION-HEAD |  | 迁移 head=17（count=17） |
| PASS | STACK-SEED |  | seed works=16 users=3 |
| PASS | BUILD-MIRROR |  | 当前工作树 go build ./cmd/yaji-mirror rc=0 sha256=b90dd24a5fcdd03b… |
| PASS | API-LOGIN | linjian 登录成功 | HTTP 200/会话已建立 |
| PASS | PRE-WORK-SEEDED | 公开 seed 作品 wk_seedweeklynotes / packageName=@linjian/weekly-notes | work=True packageName=@linjian/weekly-notes |
| PASS | PRE-ALLOW-DOWNLOAD-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | ORIGIN-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | ORIGIN-MANIFEST-V1-200 | HTTP 200 | HTTP 200 |
| PASS | ORIGIN-DIST-V1-200 | HTTP 200 | HTTP 200 |
| PASS | ORIGIN-DIST-V2-200 | HTTP 200 | HTTP 200 |
| PASS | GATE-FORWARDS-REAL-ORIGIN | gate 200 且字节与真实 origin 一致 | http=200 sha_equal=True |
| PASS | PROXY-START | healthz=200 | healthz=200 pid=46780 |
| PASS | PROXY-WARM-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-WARM-MANIFEST-V1-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-WARM-DIST-V1-200-SHA | HTTP 200 + sha256=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a | HTTP 200 sha=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a |
| PASS | PROXY-WARM-DIST-V2-200-SHA | HTTP 200 + sha256=ddfed5d100d633a338c7dad983815733e69fe32dc4aeac3b611b6dbe5038bda7 | HTTP 200 sha=ddfed5d100d633a338c7dad983815733e69fe32dc4aeac3b611b6dbe5038bda7 |
| PASS | PROXY-SOURCE-ALLOW-FALSE | PATCH allowDownload=false 成功 | http_status=200 allowDownload=False |
| PASS | PROXY-SOURCE-DIST-403-DOWNLOAD_DISABLED | HTTP 403 error.code=download_disabled | HTTP 403 code=download_disabled |
| PASS | PROXY-SOURCE-PACKUMENT-STILL-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-FRESH-VERSION-TRIGGERS-DENIAL-403 | HTTP 403 error.code=download_disabled | HTTP 403 code=download_disabled |
| PASS | PROXY-DIST-V1-DENIED-403 | HTTP 403 download_disabled，且无 X-Yaji-Stale 回退 | HTTP 403 code=download_disabled stale='' |
| PASS | PROXY-MANIFEST-V1-DENIED-403 | HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | PROXY-CACHE-BYTES-PURGED | 仅保留 packument，manifest/dist/file 全部清理 | kinds=['packument'] |
| PASS | PROXY-DECISION-BYTES-PERSISTED | distribution-decisions.json 记录 bytes/403/download_disabled | scope=bytes status=403 code=download_disabled generation=2 |
| PASS | PROXY-PACKUMENT-STILL-PUBLIC | HTTP 200 且 package=@linjian/weekly-notes | HTTP 200 package=@linjian/weekly-notes |
| PASS | PROXY-RESTART-HEALTHZ | 重启后 healthz=200 | healthz=200 pid=46975 |
| PASS | PROXY-RESTART-DIST-DENIED-403 | 重启后 HTTP 403 download_disabled（不得回退缓存/stale） | HTTP 403 code=download_disabled stale='' |
| PASS | PROXY-RESTART-DECISION-PERSISTED | 重启后 bytes 拒绝仍在且 generation=2 不变 | bytes=True generation=2 |
| PASS | PROXY-RESTART-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-RECOVERY-ALLOW-TRUE | PATCH allowDownload=true 成功 | http_status=200 allowDownload=True |
| PASS | PROXY-RECOVERY-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-RECOVERY-PACKUMENT-DOES-NOT-RESTORE-BYTES | 仅 packument 200 后 bytes 拒绝仍在（不得批量恢复） | bytesRefusalPresent=True |
| PASS | PROXY-RECOVERY-V1-EXACT-MANIFEST-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-RECOVERY-V1-CONFIRMED-ONLY | v1.1.0 confirmedGeneration>bytesFloor(2)，且 v1.2.0 尚未确认 | v1(conf=True gen=3) v2(conf=False gen=1) floor=2 |
| PASS | PROXY-RECOVERY-V1-DIST-200-SHA | HTTP 200 sha256=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a | HTTP 200 sha=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a |
| PASS | PROXY-RECOVERY-V2-EXACT-MANIFEST-200 | HTTP 200 | HTTP 200 |
| PASS | PROXY-RECOVERY-V2-CONFIRMED | v1.1.0、v1.2.0 各自 confirmedGeneration>bytesFloor 且有逐版 checkedAt | v1(gen=3 at=2026-12-03T16:43:07.24508+08:00) v2(gen=3 at=2026-12-03T16:43:07.313455+08:00) floor=2 |
| PASS | PROXY-RECOVERY-V2-DIST-200-SHA | HTTP 200 sha256=ddfed5d100d633a338c7dad983815733e69fe32dc4aeac3b611b6dbe5038bda7 | HTTP 200 sha=ddfed5d100d633a338c7dad983815733e69fe32dc4aeac3b611b6dbe5038bda7 |
| PASS | PROXY-NO-CREDENTIAL-FORWARDING | 镜像回源请求不带访客 authorization/cookie/transfer-token | mirrorHttp=200 gateProbeRequests=1 leaked=0 |
| PASS | PF-PRE-ALLOW-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | PF-START | healthz=200 | healthz=200 pid=47101 |
| PASS | PF-WARM-PACKUMENT | HTTP 200 | HTTP 200 |
| PASS | PF-WARM-MANIFEST-V1 | HTTP 200 | HTTP 200 |
| PASS | PF-WARM-DIST-V1 | HTTP 200 | HTTP 200 |
| PASS | PF-PRECONDITION-DECISION-PATH-BLOCKED | distribution-decisions.json 被目录占位（写入必失败） | isDir=True |
| PASS | PF-SOURCE-ALLOW-FALSE | allowDownload=false | http_status=200 allowDownload=False |
| PASS | PF-DENIAL-OBSERVED-403 | HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | PF-PERSIST-FAILURE-LOGGED | 镜像日志出现判定落盘失败且拒绝仍在内存生效 | persistFailureLogged=True inMemoryRefusalLogged=True |
| PASS | PF-INPROCESS-CACHED-DIST-DENIED-403 | 落盘失败但拒绝在内存生效：HTTP 403 download_disabled | HTTP 403 code=download_disabled stale='' |
| PASS | PF-CACHE-BYTES-PURGED | 清理仍成功：仅 packument 保留 | kinds=['packument'] |
| PASS | PF-RESTART | 重启后 healthz=200 | healthz=200 pid=47145 |
| PASS | PF-RESTART-DIST-DENIED-403 | 重启后重新权威确认 → HTTP 403 download_disabled（不得服务未复核旧字节） | HTTP 403 code=download_disabled stale='' |
| PASS | PF-RESTART-DECISION-REVALIDATED | 重启后重新回源并落盘新的 bytes 拒绝（observedAt>=2026-12-03T08:43:07.966+00:00） | bytesPresent=True observedAt=2026-12-03T16:43:08.056099+08:00 |
| PASS | PF-RESTART-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | CF-PRE-ALLOW-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | CF-START | healthz=200 | healthz=200 pid=47167 |
| PASS | CF-WARM-PACKUMENT | HTTP 200 | HTTP 200 |
| PASS | CF-WARM-MANIFEST-V1 | HTTP 200 | HTTP 200 |
| PASS | CF-WARM-DIST-V1 | HTTP 200 | HTTP 200 |
| PASS | CF-PRECONDITION-INDEX-BLOCKED | index.json 被目录占位（清理/索引落盘必失败） | isDir=True |
| PASS | CF-SOURCE-ALLOW-FALSE | allowDownload=false | http_status=200 allowDownload=False |
| PASS | CF-DENIAL-OBSERVED-403 | HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | CF-CLEANUP-FAILURE-LOGGED | 镜像日志出现清理失败但拒绝保持生效 | cleanupFailureLogged=True |
| PASS | CF-DECISION-PERSISTED | 清理失败但 bytes 拒绝已落盘 | scope=bytes code=download_disabled |
| PASS | CF-INPROCESS-CACHED-DIST-DENIED-403 | 进程内 HTTP 403 download_disabled（不回退旧字节） | HTTP 403 code=download_disabled |
| PASS | CF-OLD-CACHE-RESTORED | 重启前旧 index/objects 恢复（模拟清理失败后旧字节仍在） | kinds=['dist', 'manifest', 'packument'] |
| PASS | CF-RESTART | 重启后 healthz=200 | healthz=200 pid=47335 |
| PASS | CF-RESTART-DIST-DENIED-403 | 重启后持久化拒绝先于缓存：HTTP 403 download_disabled，无 stale | HTTP 403 code=download_disabled stale='' |
| PASS | CF-RESTART-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | LF-PRE-ALLOW-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | LF-START | healthz=200 | healthz=200 pid=47505 |
| PASS | LF-WARM-DIST-V1-200-SHA | warm 200 且 sha256=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a | pk=200 mf=200 dist=200 sha=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a |
| PASS | LF-TTL-EXPIRED | 等待 >=61s 使镜像 TTL 过期 | elapsed=62.0s |
| PASS | LF-LATE-RESPONSE-HELD | 真实 origin 的 200 被 gate 捕获后延迟投递 | held=True upstreamStatus=200 |
| PASS | LF-SOURCE-DENIED-BEFORE-LATE-DELIVERY | 迟到响应投递前源站已关闭下载 | http_status=200 allowDownload=False |
| PASS | LF-SOURCE-DIST-403-DOWNLOAD_DISABLED | HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | LF-DENIAL-OBSERVED-403 | 新权威拒绝已记录：HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | LF-LATE-FLIGHT-FINAL-403 | 迟到在途请求最终 HTTP 403 download_disabled（迟到 200 被丢弃/重取） | finalStatus=403 code=download_disabled elapsed=12.2s |
| PASS | LF-LATE-200-DID-NOT-RESURRECT | gate 观察到迟到 200 被拒后重取 403；缓存无 dist/manifest 复活 | holdStatuses=[200, 403] cacheKinds=['packument'] |
| PASS | LF-POST-DIST-DENIED-403 | 迟到响应之后 HTTP 403 download_disabled（无回退） | HTTP 403 code=download_disabled stale='' |
| PASS | SYNC-PRE-ALLOW-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | SYNC-START | healthz=200 | healthz=200 pid=51616 |
| PASS | SYNC-INITIAL-COMPLETE | 首轮同步完成（lastSyncAt 非空、healthy=true） | lastSyncAt=2026-12-03T16:44:26.818272+08:00 healthy=True packuments=13 |
| PASS | SYNC-INITIAL-DIST-V1-200-SHA | HTTP 200 sha256=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a | HTTP 200 sha=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a |
| PASS | SYNC-INITIAL-MANIFEST-200 | HTTP 200 | HTTP 200 |
| PASS | SYNC-INITIAL-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | SYNC-SOURCE-ALLOW-FALSE | allowDownload=false | http_status=200 allowDownload=False |
| PASS | SYNC-DENIAL-ROUND-OBSERVED | ≤90s 内同步轮次观察到源站拒绝并停止字节 | elapsed=3.8s |
| PASS | SYNC-DIST-DENIED-403 | HTTP 403 download_disabled（offline 缓存不得回退） | HTTP 403 code=download_disabled stale='' |
| PASS | SYNC-MANIFEST-DENIED-403 | HTTP 403 download_disabled | HTTP 403 code=download_disabled |
| PASS | SYNC-PACKUMENT-STILL-200 | HTTP 200 | HTTP 200 |
| PASS | SYNC-CACHE-BYTES-PURGED | 仅 packument 保留 | kinds=['packument'] |
| PASS | SYNC-DECISION-BYTES-PERSISTED | distribution-decisions.json 记录 bytes/download_disabled | scope=bytes code=download_disabled |
| PASS | SYNC-RESTART-HEALTHZ | 重启后 healthz=200 | healthz=200 pid=52306 |
| PASS | SYNC-RESTART-DIST-DENIED-403 | 重启后 HTTP 403 download_disabled（持久化拒绝，不回退缓存） | HTTP 403 code=download_disabled stale='' |
| PASS | SYNC-RESTART-PACKUMENT-200 | HTTP 200 | HTTP 200 |
| PASS | SYNC-RESTART-DECISION-PERSISTED | 重启后 bytes 拒绝仍在且 generation=2 不变 | bytes=True generation=2 |
| PASS | SYNC-RECOVERY-ALLOW-TRUE | allowDownload=true | http_status=200 allowDownload=True |
| PASS | SYNC-RECOVERY-DIST-200-SHA | HTTP 200 sha256=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a | HTTP 200 sha=10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a stale='' |
| PASS | SYNC-RECOVERY-PER-VERSION-CONFIRMED | 逐版权威 manifest 允许：v1.1.0/v1.2.0 confirmedGeneration>bytesFloor | v1(conf=True gen=3 at=2026-12-03T16:44:36.562529+08:00) v2(conf=True gen=3 at=2026-12-03T16:44:36.487037+08:00) floor=2 |
| PASS | SYNC-PARTIAL-ERROR-OBSERVED | 一轮同步出现部分失败（lastError 非空） | lastError='manifest:@linjian/weekly-notes@v1.1.0: origin degraded: origin 状态 500' elapsed=2.2s |
| PASS | SYNC-PARTIAL-HEALTHY-FALSE | healthy=false | healthy=False |
| PASS | SYNC-PARTIAL-WINDOW-NOT-ADVANCED | 部分失败轮次不刷新 lastSyncAt（2026-12-03T16:44:36.607004+08:00 保持不变） | lastSyncAt=2026-12-03T16:44:36.607004+08:00 -> 2026-12-03T16:44:36.607004+08:00 lastErrorPreserved=True |
| PASS | SYNC-PARTIAL-VERSION-PROGRESS-NOT-REFRESHED | 失败版本 v1.1.0 的按版本权威检查时间不刷新 | checkedAt=2026-12-03T16:44:36.562529+08:00 -> 2026-12-03T16:44:36.562529+08:00 |
| PASS | SYNC-PARTIAL-STALE-READ-MARKED | 已缓存字节可按离线规则读取但标记 X-Yaji-Stale: 1 | HTTP 200 stale='1' |
| PASS | SYNC-PARTIAL-RECOVERED | 故障清除后下一轮成功，lastSyncAt 推进且 healthy=true | lastSyncAt=2026-12-03T16:44:44.948654+08:00 lastError='' healthy=True |
| PASS | SYNC-PARTIAL-STALE-CLEARED | 恢复后缓存字节不再带 stale 标记 | HTTP 200 stale='' |
| PASS | GLOBAL-NO-CREDENTIAL-FORWARDING | gate 观测到 278 个镜像回源请求，均无访客 authorization/cookie/transfer-token | observed=278 leaked=0 |

## 备注 / 已知残余窗口

- **PROXY-TTL-WINDOW-RESIDUAL**：关闭下载后、镜像尚未观察权威拒绝前，已缓存 dist 仍返回 HTTP 200（缓存窗口残余；随后一次权威拒绝会收敛，不得据此宣称即时撤销）

## 证据文件

- `gate/`（3 个文件）
- `origin/`（9 个文件）
- `proxy-basic/`（58 个文件）
- `proxy-cleanup-fail/`（23 个文件）
- `proxy-late/`（21 个文件）
- `proxy-persist-fail/`（23 个文件）
- `sync-main/`（45 个文件）
- `commands.log`、`checks.txt`、`result.json`、`env.txt`、`verifier.log`

## 清理与残留核对

```
# 清理与残留核对（2026-12-03T08:44:45Z）
ownStack=1 project=yaji-p4-mirlive-784dc1e9
leftoverMirrorPidsKilled=0
mirrorProcessesAfterCleanup=0
downCommand=bash scripts/ga-isolated-stack.sh down --state <state>
downRc=0
清理完成 rc=0
residueContainers=0
residueVolumes=0
residueNetwork=0
yajidProcessAfterDown=dead
mirrorPort=50268 afterCleanupHttp=000
mirrorPort=50328 afterCleanupHttp=000
mirrorPort=50357 afterCleanupHttp=000
mirrorPort=50394 afterCleanupHttp=000
mirrorPort=50731 afterCleanupHttp=000
residueMirrorPorts=0
cleanupOk=1
```

## 脱敏扫描

```
# 证据脱敏扫描
filesScanned=122
secretValuesChecked=4
patterns=6
hits=0
```

## task-15 修复说明

- `require(expected/actual)` 语义已修复：PASS 行 actual 只写实测值（如 healthz=200 pid=…），失败提示仅用于 FAIL/BLOCKED。
- 代码/基线绑定（HEAD=f5fccd1、dirtyFiles、镜像 binary SHA）、原证据对照、TTL NOTE 位置与清理细节见 `NOTES.md`（写于自动扫描后，已单独复核无敏感模式）。
- 原证据 `../mirror-live/` 保留且未被改写。
