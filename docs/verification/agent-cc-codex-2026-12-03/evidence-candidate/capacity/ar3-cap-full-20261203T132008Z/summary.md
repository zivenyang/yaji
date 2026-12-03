# AR-3 容量/泄漏隔离验证（ar3-cap-full-20261203T132008Z）

- **总体判定：FAIL**（PASS=27 / NOTE=14 / FAIL=3）
- **绑定 git SHA：** `acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（快照/绑定 HEAD 构建；工作树产品 diff 见下行；不得外推为生产容量承诺）
- **宿主：** Darwin 25.6.0 arm64，CPU=10，内存=17179869184 bytes，docker=29.9.3，`Python 3.12.7`
- **工作树：** dirtyFiles=30；productTreeDiffSha=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855；testScriptsDiffSha=49b95d85da484f06df981203e0f575771da1491634569a3310ad1f59c96dc147（BIND-TREE 绑定产品代码/部署输入；并发 agent 对 scripts/* 的改动单独记录，另以三栈 yajid 二进制 SHA 一致证明同一产品构建）
- **运行模式：** focus=full；soakSeconds=1800；reclaimUnknownInjection=1；bgWaitSec=75
- **环境：** 每个变量各起一套独立 compose project（独立 PG/RustFS/卷/随机端口/独立库桶，put_grant=true）；yajid 为宿主进程（非容器），PG/RustFS 在容器。

## 判定表

| 状态 | 检查 | 说明 |
|---|---|---|
| PASS | `SCAN-POST` | 运行后证据/日志/栈门禁目录凭据扫描 0 命中（已知运行时 secret + 通用模式） |
| PASS | `SCAN-PRE` | 运行前已有 evidence-candidate 通用凭据模式扫描 0 命中 |
| PASS | `CLEANUP-RESIDUE` | 3 个隔离栈 down 后 container/volume/network/宿主 yajid 全部 0 残留 |
| PASS | `BIND-SHA` | 3 个运行栈绑定同一 git SHA=acee7b8e1cce |
| FAIL | `BIND-SHA` | 运行栈数量与绑定 SHA 数量不一致 stacks=3 shas=['acee7b8e1cce692f7e7c537a6bbf78689f88fbfa'] |
| FAIL | `BIND-TREE` | 产品树 diff sha 不一致/缺失（并行改动会改变构建）：['1624fb52d08a421cbc0957aa37256d1aaf7a03438418efce2369e8e57aa2a733', 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'] |
| FAIL | `BIND-BINARY` | yajid 二进制 SHA 不一致/缺失：[] |
| NOTE | `BIND-TEST-SCRIPTS` | 并发 agent 运行期间修改了非发行测试脚本，三栈 scripts diff 不一致：['1f87e043bcf3', '49b95d85da48']（不改变产品构建；BIND-TREE/BIND-BINARY 已严格绑定产品） |
| PASS | `CAP-MIXED-MCP-READ` | MCP 读 whoami 并发负载 n=60 errRate=0 p95=24.7ms（阈值 2000ms） |
| PASS | `CAP-MIXED-MCP-WRITE` | MCP 写 create_work 并发负载 n=16 errRate=0 p95=66.8ms（阈值 2000ms） |
| PASS | `CAP-MIXED-UPLOAD` | 混合并发上传生命周期 14 个全部成功（单包 8 + 4 片 6） |
| PASS | `CAP-P95-SINGLE` | 单包生命周期 p95=501.7ms（本机保守阈值 15000ms） |
| PASS | `CAP-P95-MULTI` | 4 片生命周期 p95=1706.9ms（本机保守阈值 30000ms） |
| PASS | `CAP-LOAD-429` | 目标混合负载期间 429=0（未触发限流） |
| PASS | `CAP-UPLOAD-BUDGET-256` | 默认 256MiB 预算：6 个并发 100MiB 声明恰好 2 成功/4 个 429 upload_budget_exceeded，DB 声明合计=200MiB |
| PASS | `CAP-LIMIT-413` | 单包 >10MiB / 分片 >100MiB 拒绝 upload_too_large；ingress 超声明 413 upload_size_mismatch |
| PASS | `CAP-SLOW-CLIENT` | 慢客户端被服务端在 61.59s 关闭（应用 ReadTimeout=60s），未无限占用连接 |
| NOTE | `CAP-EDGE-PROXY` | 边缘 nginx 的 413/429/慢客户端与请求缓冲未在本直连隔离栈复测；边界见 TLS 证据候选（本脚本只验证应用层） |
| PASS | `CAP-CLEANUP-DRYRUN` | cleanup-uploads dry-run 候选=5 删除=0、行计数不变（零写） |
| PASS | `CAP-SESSION-50` | 50 个有效上传会话恰好可达；第 51 个 429 rate_limited，DB active=50 |
| NOTE | `CAP-SESSION-DETAIL` | MCP 工具错误包络未携带 details.limit/active（仅 code），上限由 DB active=50 + 429 反证 |
| PASS | `CAP-429` | 传输层 429 生效：{'200': 556, '429': 144}，Retry-After=144，rps=1947.0 |
| NOTE | `CAP-INFLIGHT-ORPHAN` | 本次未在 PUT 窗口内命中清退谓词；修复后 trackUploadObject 宽限仅用于调度，正确性由持久认领+登记 CAS 保证（不写 PASS） 细节：{"created": true, "grant": true, "putStatus": 200, "cleanupPredicateSelectedDuringPut": false, "selectedAtMs": 5019.6, "triggerOk": true, "completeOk": true, "completeCode": "", "completeDetails": "null"} |
| PASS | `CAP-RECYCLE-RACE` | 注入已提交槽位的到期台账行后，复扫按引用保护跳过（claimed_at 为空），complete/重试成功且槽位保持 1 条 |
| PASS | `CAP-RECLAIM-REG-FIRST` | 登记先完成：注入到期台账+触发复扫后对象未被删（complete 成功）、槽位=1、台账未被认领（put=200） |
| PASS | `CAP-RECLAIM-LATE-WRITE` | 回收先认领（Delete 未完成的确定性窗口）后迟到写入 409 upload_object_reclaimed、槽位=0，未产生成功登记缺字节 |
| PASS | `CAP-RECLAIM-BACKGROUND` | 无前台请求时后台生命周期 ticker 清除迟到对象（6.3s ≤ 预算 75.0s） |
| PASS | `CAP-RECLAIM-DELETE-FAILURE` | 对象存储明确失败：责任保留（attempts/backoff/last_error、claim 已清），失败不阻塞同批其它责任行，运维修复 key 后同一复扫继续推进 |
| PASS | `CAP-RECLAIM-UNKNOWN` | 结果不明（对象 I/O 悬挂、客户端短超时取消）后责任保留；依赖恢复/认领租约接管后同一复扫销账，未永久丢责任 |
| PASS | `CAP-BOUNDARY-LEGAL` | 临界合法包全生命周期通过：单包 10485760B + 4 片 15730244B |
| PASS | `CAP-SOAK` | 长稳 1800s：iterations=1672 失败=0，待清对象最老 0s |
| PASS | `CAP-BUDGET-FLOOR` | env=1MiB 被钳到 100MiB 下限：60+40MiB 成功、第 100MiB+1B 429 upload_budget_exceeded，DB 合计=100MiB |
| PASS | `CAP-BUDGET-CAP` | env=2GiB 被钳到 1GiB 上限：10×100MiB 成功、第 11 个 429 upload_budget_exceeded，DB 合计=1000MiB |
| PASS | `CAP-RES-RSS` | yajid RSS 峰值 178.6MiB（本机保守阈值 2048MiB），样本 1198 |
| NOTE | `CAP-RES-PG` | PG 连接峰值 18.0 高于 pgxpool MaxConns=12 账面值；样本含 pg_stat_activity 后台 worker/采样连接，且混合负载无连接耗尽错误。不写 PASS，建议 Linux 专项复核 |
| NOTE | `CAP-RES-PG-WAIT` | PG 等待会话峰值 15（pg_stat_activity wait_event_type 非空，含采样自身；不作为 PASS 依据） |
| NOTE | `CAP-ORPHAN-AGE` | 待清对象最老年龄峰值 2s（采样口径；含探针注入的合成到期行，仅记录不作 PASS） |
| NOTE | `CAP-TMP-DISK` | /tmp 可用空间最小 4652088.0KB（采样口径；put_grant 路径不落本机临时文件） |
| NOTE | `CAP-RES-TMP` | yajid 打开的 /tmp 或 /var/folders 文件峰值=3.0；put_grant 上传/complete 路径不做本机临时落盘（源码核对），该计数疑似运行时/系统文件，未识别为上传临时盘增长。不写 PASS |
| NOTE | `CAP-RES-GOROUTINES` | 进程未暴露 pprof/debug 端点，未直接采样 goroutine；threads/fds 仅作 OS 级近似，不写 PASS |
| NOTE | `CAP-OBJECT-IO` | 对象 I/O 以 RustFS 容器近似：netRx=701.0MB netTx=570.0MB blockRead=NoneMB blockWrite=726.0MB（docker stats 累计值，无对象级计数器） |
| NOTE | `CAP-LONG-SOAK` | 已执行 1800s 短长稳（iterations=1672、失败=0）；完整长稳/多实例/连接池耗尽/百万级事件专项未覆盖，可用 CAP_SOAK_SECONDS 复跑 |
| NOTE | `CAP-S3-SLOW` | RustFS 删失败/恢复后推进由 CAP-RECLAIM-DELETE-FAILURE 覆盖；慢盘/容量耗尽/对象级 I/O 计数器仍未测 |
| NOTE | `CAP-APM` | 无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录 |

## 负载指标（main 栈，真实 HTTP/进程内 MCP）

| op | n | errors | errRate | p50ms | p95ms | p99ms | maxms | codes |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| ingress_put_part | 28 | 0 | 0.0 | 77.0 | 156.9 | 170.5 | 170.5 | `{}` |
| ingress_put_single | 566 | 0 | 0.0 | 22.2 | 59.2 | 146.4 | 499.9 | `{}` |
| mcp_complete_upload | 573 | 0 | 0.0 | 13.8 | 52.1 | 317.7 | 551.0 | `{}` |
| mcp_create_upload | 573 | 0 | 0.0 | 12.2 | 26.9 | 58.3 | 123.2 | `{}` |
| mcp_create_version | 573 | 0 | 0.0 | 79.2 | 171.2 | 449.9 | 702.7 | `{}` |
| mcp_issue_grant | 594 | 0 | 0.0 | 6.5 | 14.6 | 34.1 | 77.0 | `{}` |
| mcp_read | 60 | 0 | 0.0 | 11.1 | 24.7 | 32.9 | 34.1 | `{}` |
| mcp_write | 16 | 0 | 0.0 | 54.4 | 66.8 | 79.8 | 79.8 | `{}` |
| soak_read | 1672 | 0 | 0.0 | 7.1 | 19.6 | 143.8 | 733.8 | `{}` |
| upload_multipart4_total | 6 | 0 | 0.0 | 1057.5 | 1706.9 | 1706.9 | 1706.9 | `{}` |
| upload_single_total | 8 | 0 | 0.0 | 422.1 | 501.7 | 501.7 | 501.7 | `{}` |

## 资源与预算

- yajid RSS 峰值 178.6 MiB；CPU 峰值 91.9%；线程峰值 16.0；FD 峰值 29.0；PG 连接峰值 18.0；临时文件峰值 3.0；资源样本 1198 个，docker stats 598 个。
- 预算边界：默认 256MiB、钳位下限 100MiB、钳位上限 1GiB、50 会话上限、单包 10MiB/分片 100MiB、ingress 超声明 413、应用 ReadTimeout 60s、MCP 429 均见判定表。
- 采样限制：yajid 为宿主进程，docker stats 只能覆盖 PG/RustFS；RSS/CPU 由 `ps` 1s 采样，线程/FD/临时文件每 5s，PG 连接数每 ~1s，docker stats 每 ~4s，均为瞬时采样而非 Prometheus 连续指标。

## 限制与未测项（不写 PASS）

- `BIND-TEST-SCRIPTS`：并发 agent 运行期间修改了非发行测试脚本，三栈 scripts diff 不一致：['1f87e043bcf3', '49b95d85da48']（不改变产品构建；BIND-TREE/BIND-BINARY 已严格绑定产品）
- `CAP-EDGE-PROXY`：边缘 nginx 的 413/429/慢客户端与请求缓冲未在本直连隔离栈复测；边界见 TLS 证据候选（本脚本只验证应用层）
- `CAP-SESSION-DETAIL`：MCP 工具错误包络未携带 details.limit/active（仅 code），上限由 DB active=50 + 429 反证
- `CAP-INFLIGHT-ORPHAN`：本次未在 PUT 窗口内命中清退谓词；修复后 trackUploadObject 宽限仅用于调度，正确性由持久认领+登记 CAS 保证（不写 PASS）
- `CAP-RES-PG`：PG 连接峰值 18.0 高于 pgxpool MaxConns=12 账面值；样本含 pg_stat_activity 后台 worker/采样连接，且混合负载无连接耗尽错误。不写 PASS，建议 Linux 专项复核
- `CAP-RES-PG-WAIT`：PG 等待会话峰值 15（pg_stat_activity wait_event_type 非空，含采样自身；不作为 PASS 依据）
- `CAP-ORPHAN-AGE`：待清对象最老年龄峰值 2s（采样口径；含探针注入的合成到期行，仅记录不作 PASS）
- `CAP-TMP-DISK`：/tmp 可用空间最小 4652088.0KB（采样口径；put_grant 路径不落本机临时文件）
- `CAP-RES-TMP`：yajid 打开的 /tmp 或 /var/folders 文件峰值=3.0；put_grant 上传/complete 路径不做本机临时落盘（源码核对），该计数疑似运行时/系统文件，未识别为上传临时盘增长。不写 PASS
- `CAP-RES-GOROUTINES`：进程未暴露 pprof/debug 端点，未直接采样 goroutine；threads/fds 仅作 OS 级近似，不写 PASS
- `CAP-OBJECT-IO`：对象 I/O 以 RustFS 容器近似：netRx=701.0MB netTx=570.0MB blockRead=NoneMB blockWrite=726.0MB（docker stats 累计值，无对象级计数器）
- `CAP-LONG-SOAK`：已执行 1800s 短长稳（iterations=1672、失败=0）；完整长稳/多实例/连接池耗尽/百万级事件专项未覆盖，可用 CAP_SOAK_SECONDS 复跑
- `CAP-S3-SLOW`：RustFS 删失败/恢复后推进由 CAP-RECLAIM-DELETE-FAILURE 覆盖；慢盘/容量耗尽/对象级 I/O 计数器仍未测
- `CAP-APM`：无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录

## 隔离与清理

- capmain: `role=capmain project=yaji-p4-capmain-99527bbd baseUrl=http://127.0.0.1:50537 instance=yaji-p4-capmain-99527bbd
pgContainer=yaji-p4-capmain-99527bbd-postgres-1 s3Container=yaji-p4-capmain-99527bbd-rustfs-1 appPort=50537 previewPort=50538
migrationHead=19 users=3 works=16
budgetEnv=default(256MiB)
productTreeDiffSha=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
testScriptsDiffSha=49b95d85da484f06df981203e0f575771da1491634569a3310ad1f59c96dc147
yajidBinarySha256=`
- capfloor: `role=capfloor project=yaji-p4-capfloor-d519aa6a baseUrl=http://127.0.0.1:62323 instance=yaji-p4-capfloor-d519aa6a
pgContainer=yaji-p4-capfloor-d519aa6a-postgres-1 s3Container=yaji-p4-capfloor-d519aa6a-rustfs-1 appPort=62323 previewPort=62324
migrationHead=19 users=3 works=16
budgetEnv=YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=1048576
productTreeDiffSha=1624fb52d08a421cbc0957aa37256d1aaf7a03438418efce2369e8e57aa2a733
testScriptsDiffSha=1f87e043bcf3347be37c333296f2afe6fd4fc72cc7deb862578fc554a32fceb8
yajidBinarySha256=`
- capcap: `role=capcap project=yaji-p4-capcap-f5d554c3 baseUrl=http://127.0.0.1:62365 instance=yaji-p4-capcap-f5d554c3
pgContainer=yaji-p4-capcap-f5d554c3-postgres-1 s3Container=yaji-p4-capcap-f5d554c3-rustfs-1 appPort=62365 previewPort=62366
migrationHead=19 users=3 works=16
budgetEnv=YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER=2147483648
productTreeDiffSha=1624fb52d08a421cbc0957aa37256d1aaf7a03438418efce2369e8e57aa2a733
testScriptsDiffSha=1f87e043bcf3347be37c333296f2afe6fd4fc72cc7deb862578fc554a32fceb8
yajidBinarySha256=`
- capmain project=yaji-p4-capmain-99527bbd downExit=0 containers=0 volumes=0 networks=0 yajidPidAlive=no
- capfloor project=yaji-p4-capfloor-d519aa6a downExit=0 containers=0 volumes=0 networks=0 yajidPidAlive=no
- capcap project=yaji-p4-capcap-f5d554c3 downExit=0 containers=0 volumes=0 networks=0 yajidPidAlive=no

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
- `floor/result.json`
- `cap/result.json`
- `logs/yajid-capmain.log`

