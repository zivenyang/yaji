# AR-3 容量/泄漏隔离验证（ar3-cap-reclaim2-20261203T120324Z）

- **总体判定：FAIL**（PASS=24 / NOTE=15 / FAIL=1）
- **绑定 git SHA：** `dd3d6ae446f00fd187a9430edb84b82e4e328a2a`（快照/绑定 HEAD 构建；工作树产品 diff 见下行；不得外推为生产容量承诺）
- **宿主：** Darwin 25.6.0 arm64，CPU=10，内存=17179869184 bytes，docker=29.9.3，`Python 3.12.7`
- **工作树：** dirtyFiles=48；productTreeDiffSha=0e7aa2043a0fdb24208ed8783729ee15e1800f522a71f5f63282cadbf35087e6（构建绑定 HEAD+未提交产品代码 diff，避免并行改动混淆）
- **环境：** 每个变量各起一套独立 compose project（独立 PG/RustFS/卷/随机端口/独立库桶，put_grant=true）；yajid 为宿主进程（非容器），PG/RustFS 在容器。

## 判定表

| 状态 | 检查 | 说明 |
|---|---|---|
| PASS | `SCAN-POST` | 运行后证据/日志/栈门禁目录凭据扫描 0 命中（已知运行时 secret + 通用模式） |
| PASS | `SCAN-PRE` | 运行前已有 evidence-candidate 通用凭据模式扫描 0 命中 |
| PASS | `CLEANUP-RESIDUE` | 1 个隔离栈 down 后 container/volume/network/宿主 yajid 全部 0 残留 |
| PASS | `BIND-SHA` | 三次运行绑定同一 git SHA=dd3d6ae446f0 |
| PASS | `BIND-TREE` | 三次运行绑定同一产品树 diff sha=0e7aa2043a0f（HEAD + 未提交产品代码改动） |
| PASS | `CAP-MIXED-MCP-READ` | MCP 读 whoami 并发负载 n=60 errRate=0 p95=36.9ms（阈值 2000ms） |
| PASS | `CAP-MIXED-MCP-WRITE` | MCP 写 create_work 并发负载 n=16 errRate=0 p95=74.5ms（阈值 2000ms） |
| PASS | `CAP-MIXED-UPLOAD` | 混合并发上传生命周期 14 个全部成功（单包 8 + 4 片 6） |
| PASS | `CAP-P95-SINGLE` | 单包生命周期 p95=574.7ms（本机保守阈值 15000ms） |
| PASS | `CAP-P95-MULTI` | 4 片生命周期 p95=1916.1ms（本机保守阈值 30000ms） |
| PASS | `CAP-LOAD-429` | 目标混合负载期间 429=0（未触发限流） |
| PASS | `CAP-UPLOAD-BUDGET-256` | 默认 256MiB 预算：6 个并发 100MiB 声明恰好 2 成功/4 个 429 upload_budget_exceeded，DB 声明合计=200MiB |
| PASS | `CAP-LIMIT-413` | 单包 >10MiB / 分片 >100MiB 拒绝 upload_too_large；ingress 超声明 413 upload_size_mismatch |
| PASS | `CAP-SLOW-CLIENT` | 慢客户端被服务端在 61.61s 关闭（应用 ReadTimeout=60s），未无限占用连接 |
| NOTE | `CAP-EDGE-PROXY` | 边缘 nginx 的 413/429/慢客户端与请求缓冲未在本直连隔离栈复测；边界见 TLS 证据候选（本脚本只验证应用层） |
| PASS | `CAP-CLEANUP-DRYRUN` | cleanup-uploads dry-run 候选=5 删除=0、行计数不变（零写） |
| PASS | `CAP-SESSION-50` | 50 个有效上传会话恰好可达；第 51 个 429 rate_limited，DB active=50 |
| NOTE | `CAP-SESSION-DETAIL` | MCP 工具错误包络未携带 details.limit/active（仅 code），上限由 DB active=50 + 429 反证 |
| PASS | `CAP-429` | 传输层 429 生效：{'200': 559, '429': 141}，Retry-After=141，rps=1067.1 |
| NOTE | `CAP-INFLIGHT-ORPHAN` | 本次未在 PUT 窗口内命中清退谓词；修复后 trackUploadObject 宽限仅用于调度，正确性由持久认领+登记 CAS 保证（不写 PASS） 细节：{"created": true, "grant": true, "putStatus": 200, "cleanupPredicateSelectedDuringPut": false, "selectedAtMs": 5006.1, "triggerOk": true, "completeOk": true, "completeCode": "", "completeDetails": "null"} |
| PASS | `CAP-RECYCLE-RACE` | 注入已提交槽位的到期台账行后，复扫按引用保护跳过（claimed_at 为空），complete/重试成功且槽位保持 1 条 |
| PASS | `CAP-RECLAIM-REG-FIRST` | 登记先完成：注入到期台账+触发复扫后对象未被删（complete 成功）、槽位=1、台账未被认领（put=200） |
| PASS | `CAP-RECLAIM-LATE-WRITE` | 回收先认领（Delete 未完成的确定性窗口）后迟到写入 409 upload_object_reclaimed、槽位=0，未产生成功登记缺字节 |
| PASS | `CAP-RECLAIM-BACKGROUND` | 无前台请求时后台生命周期 ticker 清除迟到对象（6.2s ≤ 预算 75.0s） |
| FAIL | `CAP-RECLAIM-DELETE-FAILURE` | 删除明确失败后责任未保留或恢复后队列未推进 细节：{"leftoversExpired": {"why": "before reclaim failure probe", "expired": 0}, "definiteFailure": {"triggerOk": true, "rowPresent": true, "attempts": 1, "claimedAt": null, "lastError": "删除对象失败: operation error S3: DeleteObject, exceeded maximum number of attempts, 3, https response error StatusCode: 0, RequestID: , HostID: , request send failed, Delete \"http://127.0.0.1:49195/yaji-p4-capmain-c502fa2e/tmp/uploads/up_ab3tm44n6d66fqct1qmg/synthetic-failure-probe?x-id=DeleteObject\": dial tcp 127.0.0. |
| NOTE | `CAP-RECLAIM-UNKNOWN` | 结果不明路径未在容量栈注入（默认关闭；Go 回归用超时错误确定性覆盖）；CAP_RECLAIM_UNKNOWN=1 可打开 |
| PASS | `CAP-BOUNDARY-LEGAL` | 临界合法包全生命周期通过：单包 10485760B + 4 片 15730244B |
| NOTE | `CAP-SOAK` | 长稳未执行（CAP_SOAK_SECONDS=0）；脚本支持 CAP_SOAK_SECONDS=<秒> 对新 RC 复跑 |
| NOTE | `CAP-BUDGET-SKIPPED` | 聚焦模式（--focus reclaim）未起 floor/cap 预算钳位栈；完整运行去掉 --focus 复跑 |
| PASS | `CAP-RES-RSS` | yajid RSS 峰值 184.4MiB（本机保守阈值 2048MiB），样本 124 |
| NOTE | `CAP-RES-PG` | PG 连接峰值 18.0 高于 pgxpool MaxConns=12 账面值；样本含 pg_stat_activity 后台 worker/采样连接，且混合负载无连接耗尽错误。不写 PASS，建议 Linux 专项复核 |
| NOTE | `CAP-RES-PG-WAIT` | PG 等待会话峰值 17（pg_stat_activity wait_event_type 非空，含采样自身；不作为 PASS 依据） |
| PASS | `CAP-ORPHAN-AGE` | 待清对象最老年龄峰值 3714s（采样口径；复扫预算 75s） |
| NOTE | `CAP-TMP-DISK` | /tmp 可用空间最小 6911884.0KB（采样口径；put_grant 路径不落本机临时文件） |
| NOTE | `CAP-RES-TMP` | yajid 打开的 /tmp 或 /var/folders 文件峰值=3.0；put_grant 上传/complete 路径不做本机临时落盘（源码核对），该计数疑似运行时/系统文件，未识别为上传临时盘增长。不写 PASS |
| NOTE | `CAP-RES-GOROUTINES` | 进程未暴露 pprof/debug 端点，未直接采样 goroutine；threads/fds 仅作 OS 级近似，不写 PASS |
| NOTE | `CAP-OBJECT-IO` | 对象 I/O 以 RustFS 容器近似：netRx=NoneMB netTx=NoneMB blockRead=0.0MB blockWrite=NoneMB（docker stats 累计值，无对象级计数器） |
| NOTE | `CAP-LONG-SOAK` | 本 run 未执行长稳（CAP_SOAK_SECONDS=0）；脚本已支持 CAP_SOAK_SECONDS=<秒> 生成可复跑长稳证据，不把未跑写成 PASS |
| NOTE | `CAP-S3-SLOW` | RustFS 删失败/恢复后推进由 CAP-RECLAIM-DELETE-FAILURE 覆盖；慢盘/容量耗尽/对象级 I/O 计数器仍未测 |
| NOTE | `CAP-APM` | 无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录 |

## 负载指标（main 栈，真实 HTTP/进程内 MCP）

| op | n | errors | errRate | p50ms | p95ms | p99ms | maxms | codes |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| ingress_put_part | 28 | 0 | 0.0 | 83.5 | 205.2 | 213.0 | 213.0 | `{}` |
| ingress_put_single | 9 | 0 | 0.0 | 48.1 | 382.8 | 382.8 | 382.8 | `{}` |
| mcp_complete_upload | 16 | 0 | 0.0 | 83.9 | 523.3 | 532.5 | 532.5 | `{}` |
| mcp_create_upload | 16 | 0 | 0.0 | 24.0 | 55.3 | 59.9 | 59.9 | `{}` |
| mcp_create_version | 16 | 0 | 0.0 | 332.8 | 786.9 | 1055.2 | 1055.2 | `{}` |
| mcp_issue_grant | 37 | 0 | 0.0 | 5.0 | 20.2 | 21.4 | 21.4 | `{}` |
| mcp_read | 60 | 0 | 0.0 | 12.9 | 36.9 | 44.6 | 45.5 | `{}` |
| mcp_write | 16 | 0 | 0.0 | 38.6 | 74.5 | 90.8 | 90.8 | `{}` |
| upload_multipart4_total | 6 | 0 | 0.0 | 1082.7 | 1916.1 | 1916.1 | 1916.1 | `{}` |
| upload_single_total | 8 | 0 | 0.0 | 370.1 | 574.7 | 574.7 | 574.7 | `{}` |

## 资源与预算

- yajid RSS 峰值 184.4 MiB；CPU 峰值 82.1%；线程峰值 15.0；FD 峰值 45.0；PG 连接峰值 18.0；临时文件峰值 3.0；资源样本 124 个，docker stats 62 个。
- 预算边界：默认 256MiB、钳位下限 100MiB、钳位上限 1GiB、50 会话上限、单包 10MiB/分片 100MiB、ingress 超声明 413、应用 ReadTimeout 60s、MCP 429 均见判定表。
- 采样限制：yajid 为宿主进程，docker stats 只能覆盖 PG/RustFS；RSS/CPU 由 `ps` 1s 采样，线程/FD/临时文件每 5s，PG 连接数每 ~1s，docker stats 每 ~4s，均为瞬时采样而非 Prometheus 连续指标。

## 限制与未测项（不写 PASS）

- `CAP-EDGE-PROXY`：边缘 nginx 的 413/429/慢客户端与请求缓冲未在本直连隔离栈复测；边界见 TLS 证据候选（本脚本只验证应用层）
- `CAP-SESSION-DETAIL`：MCP 工具错误包络未携带 details.limit/active（仅 code），上限由 DB active=50 + 429 反证
- `CAP-INFLIGHT-ORPHAN`：本次未在 PUT 窗口内命中清退谓词；修复后 trackUploadObject 宽限仅用于调度，正确性由持久认领+登记 CAS 保证（不写 PASS）
- `CAP-RECLAIM-UNKNOWN`：结果不明路径未在容量栈注入（默认关闭；Go 回归用超时错误确定性覆盖）；CAP_RECLAIM_UNKNOWN=1 可打开
- `CAP-SOAK`：长稳未执行（CAP_SOAK_SECONDS=0）；脚本支持 CAP_SOAK_SECONDS=<秒> 对新 RC 复跑
- `CAP-BUDGET-SKIPPED`：聚焦模式（--focus reclaim）未起 floor/cap 预算钳位栈；完整运行去掉 --focus 复跑
- `CAP-RES-PG`：PG 连接峰值 18.0 高于 pgxpool MaxConns=12 账面值；样本含 pg_stat_activity 后台 worker/采样连接，且混合负载无连接耗尽错误。不写 PASS，建议 Linux 专项复核
- `CAP-RES-PG-WAIT`：PG 等待会话峰值 17（pg_stat_activity wait_event_type 非空，含采样自身；不作为 PASS 依据）
- `CAP-TMP-DISK`：/tmp 可用空间最小 6911884.0KB（采样口径；put_grant 路径不落本机临时文件）
- `CAP-RES-TMP`：yajid 打开的 /tmp 或 /var/folders 文件峰值=3.0；put_grant 上传/complete 路径不做本机临时落盘（源码核对），该计数疑似运行时/系统文件，未识别为上传临时盘增长。不写 PASS
- `CAP-RES-GOROUTINES`：进程未暴露 pprof/debug 端点，未直接采样 goroutine；threads/fds 仅作 OS 级近似，不写 PASS
- `CAP-OBJECT-IO`：对象 I/O 以 RustFS 容器近似：netRx=NoneMB netTx=NoneMB blockRead=0.0MB blockWrite=NoneMB（docker stats 累计值，无对象级计数器）
- `CAP-LONG-SOAK`：本 run 未执行长稳（CAP_SOAK_SECONDS=0）；脚本已支持 CAP_SOAK_SECONDS=<秒> 生成可复跑长稳证据，不把未跑写成 PASS
- `CAP-S3-SLOW`：RustFS 删失败/恢复后推进由 CAP-RECLAIM-DELETE-FAILURE 覆盖；慢盘/容量耗尽/对象级 I/O 计数器仍未测
- `CAP-APM`：无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录

## 隔离与清理

- capmain: `role=capmain project=yaji-p4-capmain-c502fa2e baseUrl=http://127.0.0.1:49223 instance=yaji-p4-capmain-c502fa2e
pgContainer=yaji-p4-capmain-c502fa2e-postgres-1 s3Container=yaji-p4-capmain-c502fa2e-rustfs-1 appPort=49223 previewPort=49224
migrationHead=19 users=3 works=16
budgetEnv=default(256MiB)
productTreeDiffSha=0e7aa2043a0fdb24208ed8783729ee15e1800f522a71f5f63282cadbf35087e6`
- capmain project=yaji-p4-capmain-c502fa2e downExit=0 containers=0 volumes=0 networks=0 yajidPidAlive=no

## 证据清单

- `commands.log`
- `checks.txt`
- `scan-pre.txt`
- `scan-post.txt`
- `result-summary.json`
- `main/result.json`
- `main/artifacts/resource-samples.csv`
- `main/artifacts/docker-stats.csv`
- `main/artifacts/latency-samples.csv`
- `logs/yajid-capmain.log`

