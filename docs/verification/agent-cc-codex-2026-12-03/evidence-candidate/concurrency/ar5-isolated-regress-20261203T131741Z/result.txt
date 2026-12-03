# AR-5 并发治理 / 审批 / 通知补证

- runId：`ar5-isolated-regress-20261203T131741Z`
- 结论：**PASS**（PASS=23 FAIL=0，共 23 项断言）
- 范围：**子集运行 ONLY=A1**（未运行场景不计 PASS；本结论不构成全量 AR-5 PASS）
- git HEAD：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）
- 时间：2026-12-03T13:17:41Z → 2026-12-03T13:17:57Z
- 隔离：独立 docker compose project（`yaji-p4-ar5con-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据
- 清理：project=yaji-p4-ar5con-cf7069b9；containers=0；volumes=0；network=0
- 脱敏：scannedFiles=24 knownSecretValues=4 redactedFiles=0 residualHits=0；RESULT=PASS
- 阶段退出码：auto=0 manual=0；deadlock 日志命中：yajid=0 / PostgreSQL=0

## 覆盖与断言汇总

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| A1 | A1 并发发布 vs 归档 | 10 | 0 |
| PHASE | 阶段生命周期证据 | 1 | 0 |
| ISO-STACK | 隔离栈启动/清理 | 5 | 0 |
| CLEANUP | 隔离 project 残留核对 | 1 | 0 |
| SEC | 证据脱敏/泄漏审计 | 2 | 0 |
| WORKTREE | 工作树/产品代码未改动 | 2 | 0 |

## 发现 / NOTE（不计 PASS）

- NOTE  A1  A1 分支覆盖 publishStatus=[409, 200, 200, 200]（200=发布先于归档；409=归档先提交，版本保持 ready）
- NOTE  子集运行 ONLY=A1：仅覆盖选中场景，未套用全量必跑清单/最小断言数；不得作为全量 PASS。

## 断言明细

- [PASS] `ISO-STACK-UP` 独立 compose project 就绪（yaji-p4-ar5con-cf7069b9，PG:64862 S3:64860 app:64926）
- [PASS] `ISO-STACK-EMPTY-DB` 安装前空库（public tables=0）
- [PASS] `ISO-STACK-INSTANCE` 实例 ID 校验通过（yaji-p4-ar5con-cf7069b9）
- [PASS] `ISO-STACK-SEED` 启动迁移+seed 完成（head=19 users=3 works=16）
- [PASS] `A1-1-TERM` 第1轮发布 vs 归档：归档终态且版本状态与发布响应一致
- [PASS] `A1-1-AUDIT` 第1轮：发布/归档成功动作各恰好一条 success 审计
- [PASS] `A1-2-TERM` 第2轮发布 vs 归档：归档终态且版本状态与发布响应一致
- [PASS] `A1-2-AUDIT` 第2轮：发布/归档成功动作各恰好一条 success 审计
- [PASS] `A1-3-TERM` 第3轮发布 vs 归档：归档终态且版本状态与发布响应一致
- [PASS] `A1-3-AUDIT` 第3轮：发布/归档成功动作各恰好一条 success 审计
- [PASS] `A1-4-TERM` 第4轮发布 vs 归档：归档终态且版本状态与发布响应一致
- [PASS] `A1-4-AUDIT` 第4轮：发布/归档成功动作各恰好一条 success 审计
- [PASS] `A1-DET-TERM` 归档后发布：409 work_archived 且版本保持 ready
- [PASS] `A1-DET-AUDIT` 归档后发布被拒：不产生 version.publish success 审计
- [PASS] `PHASE-MANUAL-RESTART` manual 模式 yajid 重启就绪（实例 ID 匹配；会话仍有效由 D 组验证）
- [PASS] `OBS-DEADLOCK` 记录 yajid 应用侧 deadlock 日志命中数（0）
- [PASS] `ISO-STACK-CLEANUP` 隔离栈清理完成（container/volume/network 无残留）
- [PASS] `OBS-PG-DEADLOCK` 记录隔离 PostgreSQL deadlock 日志命中数（0）
- [PASS] `CLEANUP` 隔离 project 清理完成，container/volume/network 无残留（yaji-p4-ar5con-cf7069b9）
- [PASS] `WORKTREE-BACKEND` backend/** 工作树在 run 前后一致（dirtyLines=0）
- [PASS] `WORKTREE-DELTA` 除本 run 证据目录外，共享工作树无新增变化
- [PASS] `SEC-SCAN` 证据目录凭据模式扫描/脱敏后无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏

## 参考实现（只读审阅，未修改）

- `backend/internal/issues/close_fixed.go` / `notifier.go`：ResolveIssue 事务内关闭+修复版+事件+outbox 登记，提交后投递。
- `backend/internal/api/approvals.go`：approve 事务 `select ... for update`、执行动作、consumed、stale→cancelled。
- `backend/internal/notifications/outbox.go` + `notifications/issuevis`：Enqueue 与业务同事务；Dispatch 投递前用读取侧同一 Issue 策略复核接收者，确定不可读→suppressed（0019 迁移），依赖故障→failed+退避；notifications.dedupe 唯一索引保幂等。
- `backend/internal/api/integration_remote_mcp_test.go::TestIssueResolveNotificationOutboxRetry`、`integration_agent_approval_test.go`：通知重投与 manual 审批基线。
- `backend/internal/api/server.go` 幂等中间件 + `idempotency.go`：同键并发/冲突/重放语义。

## 未覆盖 / 范围外（NOT PASS）

- E5 只覆盖 Issue 通知的投递/读取复核；非 Issue 通知（下架/恢复/申诉裁决）沿用既有语义，未在本 run 增加负控。
- 通知投递“依赖故障”注入用隔离库临时重命名 issues 表实现（FIXTURE-WRITE，已恢复），不等价真实网络/连接池故障。
- E4 用“作品转私”制造失权；Issue 级隐藏后 GET /api/operations/{id} 的目标事实复核不在本 run 断言范围（见 notes）。
- 版本隔离/撤回 deadlock 与重复 pending 审批等历史发现项仍在输出中如实保留，未以 PASS 表述。

## 判定口径

- 并发场景以“响应 + 数据库只读复核”双证：成功动作必须恰好一条 success 审计；响应 200 必须与 DB 终态一致；败者不得留下半状态。
- 类型化 outcome 只按响应 `outcome.kind`（applied/pending_approval）与对象字段核对，不按 HTTP 状态反推业务语义。
- 幂等并发：同键同参只允许一次执行（其余为重放或 processing），同键异参必须 `idempotency_conflict`/`payload_mismatch`，不产生新副作用。
- outbox：业务终态与待投递同事务；投递失败不回滚业务；恢复后每接收方恰好一条；多接收人按 (user,dedupe_key) 去重。
- SKIP/NOTE/FAIL 均不计入 PASS；发现项在 result.json `notes` 与上方 NOTE 段单列。

## 证据文件

| 文件 | 内容 |
|---|---|
| `checks.txt` / `run.log` / `commands.txt` | 断言、全量运行日志、命令与退出码（脱敏） |
| `metadata.txt` / `stack.txt` / `git-*.txt` | git SHA、迁移头、种子计数、工作树前后状态、隔离 project |
| `scenario-*/steps.log` | 每个场景的 HTTP/MCP 响应摘要（仅状态码/错误码/outcome/对象 ID） |
| `scenario-*/db.txt` | 每个场景执行的 SQL 与只读行事实；故障注入标 `fixture-write` |
| `logs/yajid.log` / `logs/docker-compose.log` | 隔离 yajid/PG/RustFS 运行日志（结束时归档，已脱敏） |
| `sanitization.txt` / `cleanup.txt` | 凭据模式扫描结果、隔离 project 清理与残留核对 |
| `result.json` / `result.txt` | 机器/人工可读结论（含 NOTE 发现项） |
| `artifacts/harness.py` | 本次运行使用的 HTTP 夹具副本（凭据不落证据） |

