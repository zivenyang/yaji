# AR-5 并发治理 / 审批 / 通知补证

- runId：`ar5-e-20261203T115936Z`
- 结论：**FAIL**（PASS=71 FAIL=6，共 77 项断言）
- 范围：**子集运行 ONLY=E1,E2,E3,E4,E5**（未运行场景不计 PASS；本结论不构成全量 AR-5 PASS）
- git HEAD：`dd3d6ae446f00fd187a9430edb84b82e4e328a2a`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）
- 时间：2026-12-03T11:59:36Z → 2026-12-03T12:00:00Z
- 隔离：独立 docker compose project（`yaji-p4-ar5con-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据
- 清理：project=yaji-p4-ar5con-fd616072；containers=0；volumes=0；network=0
- 脱敏：scannedFiles=30 knownSecretValues=4 redactedFiles=0 residualHits=0；RESULT=PASS
- 阶段退出码：auto=1 manual=0；deadlock 日志命中：yajid=0 / PostgreSQL=0

## 覆盖与断言汇总

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| E1 | E1 HTTP 混合 PATCH vs 归档/撤回（原子/类型化冲突） | 14 | 1 |
| E2 | E2 MCP resolve vs 归档/撤回 | 10 | 0 |
| E3 | E3 MCP 同工具同键同参/异参 + 披露负控 | 5 | 2 |
| E4 | E4 失权后操作查询/重放/冲突负控 | 7 | 0 |
| E5 | E5 通知投递可见性复核与重试 | 7 | 2 |
| PHASE | 阶段生命周期证据 | 1 | 0 |
| ISO-STACK | 隔离栈启动/清理 | 5 | 0 |
| CLEANUP | 隔离 project 残留核对 | 1 | 0 |
| SEC | 证据脱敏/泄漏审计 | 2 | 0 |
| WORKTREE | 工作树/产品代码未改动 | 2 | 0 |

## 发现 / NOTE（不计 PASS）

- NOTE  E1  E1-2-OUTBOX FAIL：closed=True rows=1 users=['usr_seedmingjing']
- NOTE  E1  E1W-1-OUTBOX FAIL：closed=True rows=1
- NOTE  E3  E3-REPLAY FAIL：http=200 isError=True replayed=None opMatch=False audit=1 outbox=2
- NOTE  E3  E3-CONFLICT-REDACTED FAIL：http=200 isError=True code=idempotency_conflict details={"originalOperationId": "op_jelse2s8qh3n8mj67bc0", "reason": "payload_mismatch"} leak={"body": false, "iid": false, "op": true, "title": false, "wid": false}
- NOTE  E5  E5-VIS-UNREAD FAIL：item=False unread=5 leakIssueId=False
- NOTE  E5  E5-SUPPRESS FAIL：state={"attempts": 0, "last_error": "issue_not_readable:issue_not_found", "status": "suppressed", "suppressed_at": "2026-12-03 11:59:56.47075+00"} notif=0 unread=5
- NOTE  子集运行 ONLY=E1,E2,E3,E4,E5：仅覆盖选中场景，未套用全量必跑清单/最小断言数；不得作为全量 PASS。

## 断言明细

- [PASS] `ISO-STACK-UP` 独立 compose project 就绪（yaji-p4-ar5con-fd616072，PG:63668 S3:63667 app:63678）
- [PASS] `ISO-STACK-EMPTY-DB` 安装前空库（public tables=0）
- [PASS] `ISO-STACK-INSTANCE` 实例 ID 校验通过（yaji-p4-ar5con-fd616072）
- [PASS] `ISO-STACK-SEED` 启动迁移+seed 完成（head=19 users=3 works=16）
- [PASS] `E1-1-TERM` 第1轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-1-ATOMIC` 第1轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-1-AUDIT` 第1轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [PASS] `E1-1-OUTBOX` 第1轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）
- [PASS] `E1-2-TERM` 第2轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-2-ATOMIC` 第2轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-2-AUDIT` 第2轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [FAIL] `E1-2-OUTBOX` 第2轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）（closed=True rows=1 users=['usr_seedmingjing']）
- [PASS] `E1-3-TERM` 第3轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-3-ATOMIC` 第3轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-3-AUDIT` 第3轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [PASS] `E1-3-OUTBOX` 第3轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）
- [PASS] `E1W-1-TERM` 第1轮混合 PATCH vs 撤回：撤回终态，关闭只允许原子成功或类型化 409
- [PASS] `E1W-1-ATOMIC` 第1轮：失败分支关闭/修复版/指派/锁定全部不落库
- [PASS] `E1W-1-AUDIT` 第1轮：撤回/关闭 success 审计与提交结果一致
- [FAIL] `E1W-1-OUTBOX` 第1轮：仅关闭成功时登记 outbox（closed=True rows=1）
- [PASS] `E1W-2-TERM` 第2轮混合 PATCH vs 撤回：撤回终态，关闭只允许原子成功或类型化 409
- [PASS] `E1W-2-ATOMIC` 第2轮：失败分支关闭/修复版/指派/锁定全部不落库
- [PASS] `E1W-2-AUDIT` 第2轮：撤回/关闭 success 审计与提交结果一致
- [PASS] `E1W-2-OUTBOX` 第2轮：仅关闭成功时登记 outbox
- [PASS] `E1-DET-ARCHIVED` 归档后混合 PATCH：409 work_archived，Issue 保持 open 且无部分写入
- [PASS] `E1-DET-APPLIED` 混合 PATCH 先提交后归档：关闭/修复版/指派/锁定保留，归档成功
- [PASS] `E1-NO-500` E1 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E2-1-TERM` 第1轮 MCP resolve vs 归档：成功才关闭，失败类型化且无副作用
- [PASS] `E2-1-AUDIT` 第1轮：每成功动作恰一条审计（resolve 成功=issue.resolve×1）
- [PASS] `E2-1-OUTBOX` 第1轮：resolve 成功才登记 outbox（作者+指派人各一条）
- [PASS] `E2-2-TERM` 第2轮 MCP resolve vs 归档：成功才关闭，失败类型化且无副作用
- [PASS] `E2-2-AUDIT` 第2轮：每成功动作恰一条审计（resolve 成功=issue.resolve×1）
- [PASS] `E2-2-OUTBOX` 第2轮：resolve 成功才登记 outbox（作者+指派人各一条）
- [PASS] `E2-3-TERM` 第3轮 MCP resolve vs 归档：成功才关闭，失败类型化且无副作用
- [PASS] `E2-3-AUDIT` 第3轮：每成功动作恰一条审计（resolve 成功=issue.resolve×1）
- [PASS] `E2-3-OUTBOX` 第3轮：resolve 成功才登记 outbox（作者+指派人各一条）
- [PASS] `E2W-1-TERM` 第1轮 MCP resolve vs 撤回：撤回终态，关闭只允许原子成功或类型化失败
- [PASS] `E2W-1-AUDIT` 第1轮：撤回/成功 resolve 各恰一条审计
- [PASS] `E2W-1-OUTBOX` 第1轮：仅 resolve 成功时登记 outbox
- [PASS] `E2W-2-TERM` 第2轮 MCP resolve vs 撤回：撤回终态，关闭只允许原子成功或类型化失败
- [PASS] `E2W-2-AUDIT` 第2轮：撤回/成功 resolve 各恰一条审计
- [PASS] `E2W-2-OUTBOX` 第2轮：仅 resolve 成功时登记 outbox
- [PASS] `E2-NO-500` E2 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E3-FIRST` MCP manage_issue resolve 首次成功：outcome.kind=applied 且带 operationId
- [FAIL] `E3-REPLAY` 同工具同键同参重放：返回原结果 + idempotentReplayed，不重复副作用（http=200 isError=True replayed=None opMatch=False audit=1 outbox=2）
- [PASS] `E3-CONFLICT` 同键异参：idempotency_conflict/payload_mismatch，可披露时给 originalOperationId
- [PASS] `E3-NO-LEAK` 冲突提示不回显幂等键/请求 hash/历史正文
- [FAIL] `E3-CONFLICT-REDACTED` 无可披露原操作：同键异参仍 idempotency_conflict，但不给 originalOperationId/目标引用（http=200 isError=True code=idempotency_conflict details={"originalOperationId": "op_jelse2s8qh3n8mj67bc0", "reason": "payload_mismatch"} leak={"body": false, "iid": false, "op": true, "title": false, "wid": false}）
- [PASS] `E3-CONFLICT-NOOP` 冲突提示无副作用：目标作品 Issue 数不变
- [PASS] `E3-NO-500` E3 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E4-OP-VISIBLE` 失权前 GET /api/operations/{id}：可按当前授权披露结果
- [PASS] `E4-CONFLICT-VISIBLE` 失权前同键异参：payload_mismatch + 可披露 originalOperationId
- [PASS] `E4-REDACTED` 失权后 GET /api/operations/{id}：redacted 且不返回旧正文/目标引用
- [PASS] `E4-REPLAY-DENY` 失权后同键同参重放：按当前授权拒绝，不泄露旧正文/目标引用
- [PASS] `E4-CONFLICT-REDACTED` 失权后同键异参：payload_mismatch 且不给 originalOperationId/目标引用
- [PASS] `E4-CROSS-SUBJECT` 跨主体按操作 ID 查询：不因作品所有权泄露他人操作
- [PASS] `E4-NO-500` E4 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E5-DELIVERED` Issue 关闭通知投递到作者+指派人各一条
- [PASS] `E5-VISIBLE-BEFORE` 失权前：作者与指派人通知列表均可看到该 Issue 通知
- [FAIL] `E5-VIS-UNREAD` 投递后失权：读取侧不可见且未读数不泄露（无正文/issueId/标题）（item=False unread=5 leakIssueId=False）
- [PASS] `E5-ADMIN-VISIBLE` 管理员治理读正控：隐藏 Issue 通知仍可见且计入未读
- [FAIL] `E5-SUPPRESS` 投递前失权：outbox suppressed（可审计）且无通知行/未读侧漏（state={"attempts": 0, "last_error": "issue_not_readable:issue_not_found", "status": "suppressed", "suppressed_at": "2026-12-03 11:59:56.47075+00"} notif=0 unread=5）
- [PASS] `E5-RETRY-PENDING` 依赖故障：保留 failed+attempts 且不投递（不得 500）
- [PASS] `E5-RETRY` 恢复后合法投递且恰一份；重复 Dispatch 不重复
- [PASS] `E5-RETRY-DEDUPE` 同 dedupe_key 重复投递仍至多一份
- [PASS] `E5-NO-500` E5 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E-GLOBAL-NO-500` E 系列运行期间无 HTTP 5xx（全局）
- [PASS] `PHASE-MANUAL-RESTART` manual 模式 yajid 重启就绪（实例 ID 匹配；会话仍有效由 D 组验证）
- [PASS] `OBS-DEADLOCK` 记录 yajid 应用侧 deadlock 日志命中数（0）
- [PASS] `ISO-STACK-CLEANUP` 隔离栈清理完成（container/volume/network 无残留）
- [PASS] `OBS-PG-DEADLOCK` 记录隔离 PostgreSQL deadlock 日志命中数（0）
- [PASS] `E-GLOBAL-NO-DEADLOCK` E 场景运行后 yajid/PG deadlock 日志命中均为 0
- [PASS] `CLEANUP` 隔离 project 清理完成，container/volume/network 无残留（yaji-p4-ar5con-fd616072）
- [PASS] `WORKTREE-BACKEND` backend/** 工作树在 run 前后一致（dirtyLines=20）
- [PASS] `WORKTREE-DELTA` 除本 run 证据目录外，共享工作树无新增变化
- [PASS] `SEC-SCAN` 证据目录凭据模式扫描/脱敏后无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏

## 发现项（FAIL，需修复/裁决）

- `E1-2-OUTBOX` 第2轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）（closed=True rows=1 users=['usr_seedmingjing']）
- `E1W-1-OUTBOX` 第1轮：仅关闭成功时登记 outbox（closed=True rows=1）
- `E3-REPLAY` 同工具同键同参重放：返回原结果 + idempotentReplayed，不重复副作用（http=200 isError=True replayed=None opMatch=False audit=1 outbox=2）
- `E3-CONFLICT-REDACTED` 无可披露原操作：同键异参仍 idempotency_conflict，但不给 originalOperationId/目标引用（http=200 isError=True code=idempotency_conflict details={"originalOperationId": "op_jelse2s8qh3n8mj67bc0", "reason": "payload_mismatch"} leak={"body": false, "iid": false, "op": true, "title": false, "wid": false}）
- `E5-VIS-UNREAD` 投递后失权：读取侧不可见且未读数不泄露（无正文/issueId/标题）（item=False unread=5 leakIssueId=False）
- `E5-SUPPRESS` 投递前失权：outbox suppressed（可审计）且无通知行/未读侧漏（state={"attempts": 0, "last_error": "issue_not_readable:issue_not_found", "status": "suppressed", "suppressed_at": "2026-12-03 11:59:56.47075+00"} notif=0 unread=5）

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

