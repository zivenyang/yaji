# AR-2 跨存储中断与原键续办：进程级证据

- runId：`ar2-final-20261203T131435Z`
- 结论：**PASS**（PASS=68 FAIL=0，共 68 项断言）
- git HEAD：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树状态，详见 metadata.txt / git-status.txt；AR-1/AR-6 修复已在 HEAD 提交中）
- 时间：2026-12-03T13:14:35Z → 2026-12-03T13:15:57Z
- 隔离：独立 docker compose project（`yaji-p4-ar2int-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据
- 清理：project=yaji-p4-ar2int-4ead570d；composeDownRc=0；containers=0 volumes=0 network=0

## 场景与断言

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| AR2-S1 | S1 put_grant 槽位登记后/complete 前 SIGKILL，重启原键续办 | 11 | 0 |
| AR2-S1L | S1L 旧单包 PUT 写对象后业务提交中 SIGKILL，责任台账 + 原键重试 | 7 | 0 |
| AR2-S2A | S2A create_version 消费事务注错 → 同键续办 | 4 | 0 |
| AR2-S2B | S2B 消费事务中 DB 连接被终止 → 同键续办 | 4 | 0 |
| AR2-S2C | S2C 消费事务中 SIGKILL yajid → 重启同键续办 | 3 | 0 |
| AR2-S2D | S2D 消费请求响应丢失（结果未知）→ 同键重试收敛唯一版本 | 3 | 0 |
| AR2-S1C | S1C（AR2-FIX）无幂等键 complete 终态事务中 SIGKILL → 重启立即重试成功 | 8 | 0 |
| AR2-S3A | S3A complete 与撤销竞态：撤销先提交 | 2 | 0 |
| AR2-S3B | S3B complete 先提交不被撤销回退；消费被拒 | 2 | 0 |
| AR2-S3C | S3C 消费先提交的版本不被撤销回退 | 2 | 0 |
| AR2-S4 | S4 缺片 → complete 4xx → 补齐 → 同键 complete 成功 | 3 | 0 |
| AR2-S5 | S5 complete 与停用竞态；重新启用不复活旧凭据 | 3 | 0 |
| AR2-CRASH | SIGKILL 证据 | 4 | 0 |
| AR2-RESTART | 重启就绪/实例匹配证据 | 4 | 0 |
| AR2-CLEANUP | 隔离栈清理无残留 | 1 | 0 |
| SEC-LEAK | 证据凭据泄漏审计 | 1 | 0 |

## 断言明细

- [PASS] `ISO-STACK-UP` 独立 compose project 就绪（yaji-p4-ar2int-4ead570d，PG:61793 S3:61792 app:61900）
- [PASS] `ISO-STACK-EMPTY-DB` 安装前空库（public tables=0）
- [PASS] `ISO-STACK-INSTANCE` 实例 ID 校验通过（yaji-p4-ar2int-4ead570d）
- [PASS] `ISO-STACK-SEED` 启动迁移+seed 完成（head=19 users=3 works=16）
- [PASS] `AR2-S1-01` 槽位已登记、暂存对象责任台账无孤立项
- [PASS] `AR2-S1-02` RustFS 暂存对象存在且 SHA-256 与声明一致
- [PASS] `AR2-S1-03` kill 前无版本、未写完成审计
- [PASS] `AR2-CRASH-S1` SIGKILL yajid 生效（waitStatus=137，healthz=000）
- [PASS] `AR2-S1-04` 崩溃后无半登记（pending + 槽位 1 + 无孤立/版本 + 对象在）
- [PASS] `AR2-RESTART-S1` yajid 重启就绪（pid=8625；实例 ID 匹配）
- [PASS] `AR2-S1-05` 重启后状态/槽位/对象保持（原键可续办）
- [PASS] `AR2-S1-06` 重启后 MCP 状态查询为 pending（可续办）
- [PASS] `AR2-S1-07` 原 uploadId + 原幂等键 complete 成功且只写一次审计
- [PASS] `AR2-S1-08` create_version 成功：唯一版本、upload used、回执 versionId 一致
- [PASS] `AR2-S1-09` 同键重放返回原版本（idempotentReplayed=true），没有第二个版本
- [PASS] `AR2-S1-10` 重复 complete 幂等重放，不重复写审计
- [PASS] `AR2-S1-11` 消费后暂存对象回收、无孤立台账、回执行不再持有字节引用
- [PASS] `AR2-S1L-01` 崩溃窗口真实：对象已写、业务提交事务阻塞、uploads 仍未 uploaded
- [PASS] `AR2-CRASH-S1L` SIGKILL yajid 生效（waitStatus=137，healthz=000）
- [PASS] `AR2-S1L-02` 崩溃后无半登记：uploads 仍 pending，无版本/无 uploaded 审计
- [PASS] `AR2-S1L-03` 丢失责任被保留：对象在 RustFS 且 upload_orphan_objects 台账有同一 key
- [PASS] `AR2-RESTART-S1L` yajid 重启就绪（pid=9777；实例 ID 匹配）
- [PASS] `AR2-S1L-04` 重启后原 URL/原字节重试成功（uploaded，新唯一 key），旧台账仍在
- [PASS] `AR2-S1L-05` 即时清理不误删 grace 窗口内的暂存对象（台账保留，上传会话不受影响）
- [PASS] `AR2-S1L-05B` grace 到期后运维清理器复扫删除孤儿对象（deleted=1），已上传会话不受影响
- [PASS] `AR2-S1L-06` 旧模式消费只产生 1 个版本，原上传行/对象被清理
- [PASS] `AR2-S2A-01` 消费事务失败返回可重试错误，且不落半成品版本/未消费上传
- [PASS] `AR2-S2A-02` 故障解除后同一 uploadId + 同一幂等键成功，唯一版本且 upload used
- [PASS] `AR2-S2A-03` 再次同键重放仍为唯一版本（不重复建版）
- [PASS] `AR2-S2A-04` MCP 状态回执与已提交版本一致（used + consumption.versionId）
- [PASS] `AR2-S2B-01` 消费事务真实在途（PG 后端正在执行 uploads→used 且处于 pg_sleep 窗口）
- [PASS] `AR2-S2B-02` 连接中断导致提交结果未知（retry_same_key），DB 无半成品版本且 upload 仍 uploaded
- [PASS] `AR2-S2B-03` 同键重试成功：唯一版本、upload used、回执一致
- [PASS] `AR2-S2B-04` MCP 状态回执与已提交版本一致（used + consumption.versionId）
- [PASS] `AR2-CRASH-S2C` SIGKILL yajid 生效（waitStatus=137，healthz=000）
- [PASS] `AR2-S2C-01` 进程被杀后 DB 回滚：0 版本、upload 仍 uploaded、无幂等结果行
- [PASS] `AR2-RESTART-S2C` yajid 重启就绪（pid=11451；实例 ID 匹配）
- [PASS] `AR2-S2C-02` 重启后同一 uploadId + 同一幂等键成功，且只有 1 个版本
- [PASS] `AR2-S2C-03` MCP 状态回执与已提交版本一致（used + consumption.versionId）
- [PASS] `AR2-S2D-01` 结果未知后用同键重试：仍只有 1 个版本，upload used 且回执一致
- [PASS] `AR2-S2D-02` 再次同键调用返回原回执（同一 versionId，无第二版本）
- [PASS] `AR2-S2D-03` MCP 状态回执与已提交版本一致（used + consumption.versionId）
- [PASS] `AR2-S1C-01` 无幂等键 complete 在途：终态 uploads→uploaded 事务处于 PgSleep 且 claim 已独立提交
- [PASS] `AR2-S1C-02` 完成代次使用短租约（YAJI_UPLOAD_COMPLETION_LEASE；剩余 60–180s，默认 2m）
- [PASS] `AR2-CRASH-S1C` SIGKILL yajid 生效（waitStatus=137，healthz=000）
- [PASS] `AR2-S1C-03` 崩溃后残留未过期 claim（修复前现场：同参重试会返回 processing）
- [PASS] `AR2-RESTART-S1C` yajid 重启就绪（pid=12255；实例 ID 匹配）
- [PASS] `AR2-S1C-04` 重启即清退上一进程遗留 claim（completion_id 置空，无需等满 2m 租约）
- [PASS] `AR2-S1C-05` 重启后原 uploadId 立即重试成功（uploaded，新完成代次接管旧 claim，耗时 <5000ms）
- [PASS] `AR2-S1C-06` 重复 complete（无幂等键）幂等返回 uploaded，不重复写完成审计
- [PASS] `AR2-S1C-07` create_version 唯一版本、upload used、MCP 回执 versionId 一致
- [PASS] `AR2-S1C-08` 审计无重复：transfer.upload_complete=1、version.create=1（崩溃尝试未提交审计）
- [PASS] `AR2-S4-01` 缺片 complete 返回 upload_incomplete，且 4xx 不落幂等快照
- [PASS] `AR2-S4-02` 补齐分片后同一幂等键 complete 成功（uploaded），幂等快照此时才写入
- [PASS] `AR2-S4-03` 补齐后消费成功：唯一版本、upload used、回执一致
- [PASS] `AR2-S3A-01` 撤销先提交：迟到 complete 被拒（not_found/invalid_token），无 uploaded/版本
- [PASS] `AR2-S3A-02` 撤销后的旧 access token 无法读取该上传会话
- [PASS] `AR2-S3B-01` complete 先提交则 uploaded 不因撤销回退（保存终态）
- [PASS] `AR2-S3B-02` 撤销后消费被拒（invalid_token），不产生版本
- [PASS] `AR2-S3C-01` 消费已提交：upload used + consumed_version_id 指向版本，撤销后版本仍 ready
- [PASS] `AR2-S3C-02` 撤销后旧凭据无法再次建版（invalid_token），终态未被改写
- [PASS] `AR2-S5-01` 停用先提交：迟到 complete 被拒，uploads 仍 pending、无版本
- [PASS] `AR2-S5-02` 重新启用后旧 access token 不复活（无法读取上传会话）
- [PASS] `AR2-S5-03` 停用后新登录族不能接管旧会话（complete 被拒），无 uploaded/版本
- [PASS] `ISO-STACK-CLEANUP` 隔离栈清理完成（container/volume/network 无残留）
- [PASS] `AR2-CLEANUP` 隔离 project 清理完成，container/volume/network 无残留（yaji-p4-ar2int-4ead570d）
- [PASS] `AR2-SECRET-SCAN` 证据目录通用凭据模式扫描无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏

## 证据文件

| 文件 | 内容 |
|---|---|
| `commands.log` / `command.txt` / `commands.txt` | 实际执行命令与退出码 |
| `run.log` | 全量运行日志（脱敏） |
| `metadata.txt` / `git-head.txt` / `git-status.txt` | 绑定 git SHA、工作树状态、环境版本 |
| `scenario-*/db.txt` | 每个场景的 SQL 与 PG 行事实（uploads/upload_slots/upload_orphan_objects/work_versions/idempotency_keys/audit） |
| `scenario-*/objects.txt` | RustFS 对象清单/SHA 证据 |
| `scenario-*/steps.log` | MCP/HTTP 响应摘要（无凭据） |
| `scenario-*/crash.txt` | SIGKILL 的 pid/signal/waitStatus/healthz 与重启记录 |
| `scenario-*/claim-release.txt` | yajid 启动清退遗留完成代次的日志（S1C） |
| `scenario-*/retry-latency.txt` | S1C 旧/新完成代次与重启后立即重试耗时 |
| `backend-diff-stat.txt` | 运行期未提交 backend 修复的 diff stat（绑定工作树） |
| `sanitization.txt` | 凭据模式扫描与脱敏结果 |
| `cleanup.txt` | 隔离 project 清理与残留核对 |
| `logs/yajid.log` | 隔离 yajid 运行日志（结束时归档） |
| `artifacts/harness.py` | 本次运行使用的 RPC 夹具副本（仅标准库；凭据不落证据） |

## 判定口径

- 仅 PASS 计通过；FAIL 逐条列出；BLOCKED/未执行项不写成 PASS。
- 「原键」指相同 `uploadId` + 相同幂等键（MCP `_meta.idempotency_key`）；旧单包 PUT 指相同会话 URL + 同一实例 API Bearer + 相同字节。
- 进程级证据使用真实 HTTP + 真实 PostgreSQL/RustFS（非 httptest、非 fake origin），通过 SIGKILL、DB 事务注错、pg_terminate_backend、客户端断连注入中断。
