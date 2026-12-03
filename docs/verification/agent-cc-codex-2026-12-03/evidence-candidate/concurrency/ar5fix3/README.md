# AR-5 并发治理 / 审批 / 通知补证

- runId：`ar5fix3`
- 结论：**PASS**（PASS=128 FAIL=0，共 128 项断言）
- git HEAD：`20489fcab0b44b70c03ab8d816cf243ea10cbfda`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）
- 时间：2026-12-03T08:17:47Z → 2026-12-03T08:19:12Z
- 隔离：独立 docker compose project（`yaji-p4-ar5con-*`，随机端口/卷/库/桶），不接触 yaji-ga/生产数据
- 清理：project=yaji-p4-ar5con-e8483024；containers=0；volumes=0；network=0
- 脱敏：scannedFiles=54 knownSecretValues=4 redactedFiles=0 residualHits=0；RESULT=PASS
- 阶段退出码：auto=0 manual=0；deadlock 日志命中：yajid=0 / PostgreSQL=0

## 覆盖与断言汇总

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| A1 | A1 并发发布 vs 归档 | 10 | 0 |
| A2 | A2 并发撤回 vs 发布 | 9 | 0 |
| A3 | A3 并发下架(作品) vs 发布 | 6 | 0 |
| A4 | A4 并发下架(版本隔离) vs 撤回 | 12 | 0 |
| A5 | A5 并发下架 vs 消费(Issue resolve) | 9 | 0 |
| A6 | A6 并发归档 vs 消费(Issue resolve) | 9 | 0 |
| B1 | B1 幂等同键同参并发 | 4 | 0 |
| B2 | B2 幂等同键异参并发 | 3 | 0 |
| B3 | B3 类型化 outcome 与并发消费 | 6 | 0 |
| C1 | C1 outbox 多接收人去重 | 4 | 0 |
| C2 | C2 outbox 投递失败重试/业务不回滚 | 4 | 0 |
| D1 | D1 类型化 pending_approval 与消费 | 5 | 0 |
| D2 | D2 并发批准 vs 归档撤销 | 12 | 0 |
| D3 | D3 撤销后批准不复活（确定性） | 2 | 0 |
| D4 | D4 并发首次公开重复 pending 审批 | 4 | 0 |
| D5 | D5 并发批准 vs 转私撤销 | 12 | 0 |
| D6 | D6 过期审批拒绝且不复活 | 2 | 0 |
| D7 | D7 MCP 类型化 outcome | 2 | 0 |
| PHASE | 阶段生命周期证据 | 1 | 0 |
| ISO-STACK | 隔离栈启动/清理 | 5 | 0 |
| CLEANUP | 隔离 project 残留核对 | 1 | 0 |
| SEC | 证据脱敏/泄漏审计 | 2 | 0 |
| WORKTREE | 工作树/产品代码未改动 | 2 | 0 |

## 发现 / NOTE（不计 PASS）

- NOTE  A1  A1 分支覆盖 publishStatus=[200, 409, 200, 200]（200=发布先于归档；409=归档先提交，版本保持 ready）
- NOTE  D2  D2 分支覆盖 approveHttp/approvalStatus=['409/cancelled', '409/cancelled', '409/cancelled', '409/cancelled']

## 断言明细

- [PASS] `ISO-STACK-UP` 独立 compose project 就绪（yaji-p4-ar5con-e8483024，PG:58899 S3:58898 app:58905）
- [PASS] `ISO-STACK-EMPTY-DB` 安装前空库（public tables=0）
- [PASS] `ISO-STACK-INSTANCE` 实例 ID 校验通过（yaji-p4-ar5con-e8483024）
- [PASS] `ISO-STACK-SEED` 启动迁移+seed 完成（head=17 users=3 works=16）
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
- [PASS] `A2-1-TERM` 第1轮撤回 v1 vs 发布 v2：两版本各自终态一致
- [PASS] `A2-1-POINTER` 第1轮：default/latest 指针只指向已发布 v2
- [PASS] `A2-1-AUDIT` 第1轮：撤回与发布各恰好一条 success 审计
- [PASS] `A2-2-TERM` 第2轮撤回 v1 vs 发布 v2：两版本各自终态一致
- [PASS] `A2-2-POINTER` 第2轮：default/latest 指针只指向已发布 v2
- [PASS] `A2-2-AUDIT` 第2轮：撤回与发布各恰好一条 success 审计
- [PASS] `A2-3-TERM` 第3轮撤回 v1 vs 发布 v2：两版本各自终态一致
- [PASS] `A2-3-POINTER` 第3轮：default/latest 指针只指向已发布 v2
- [PASS] `A2-3-AUDIT` 第3轮：撤回与发布各恰好一条 success 审计
- [PASS] `A3-1-TERM` 第1轮下架 vs 发布：作品 taken_down 且版本状态与响应一致
- [PASS] `A3-1-AUDIT` 第1轮：下架/发布成功动作各恰好一条 success 审计
- [PASS] `A3-2-TERM` 第2轮下架 vs 发布：作品 taken_down 且版本状态与响应一致
- [PASS] `A3-2-AUDIT` 第2轮：下架/发布成功动作各恰好一条 success 审计
- [PASS] `A3-3-TERM` 第3轮下架 vs 发布：作品 taken_down 且版本状态与响应一致
- [PASS] `A3-3-AUDIT` 第3轮：下架/发布成功动作各恰好一条 success 审计
- [PASS] `A4-1-TERM` 第1轮版本隔离 vs 撤回：只产生一个一致终态
- [PASS] `A4-1-AUDIT` 第1轮：仅赢家产生一条 success 审计
- [PASS] `A4-1-LOSER` 第1轮：并发败者返回类型化 409（不得 500）
- [PASS] `A4-2-TERM` 第2轮版本隔离 vs 撤回：只产生一个一致终态
- [PASS] `A4-2-AUDIT` 第2轮：仅赢家产生一条 success 审计
- [PASS] `A4-2-LOSER` 第2轮：并发败者返回类型化 409（不得 500）
- [PASS] `A4-3-TERM` 第3轮版本隔离 vs 撤回：只产生一个一致终态
- [PASS] `A4-3-AUDIT` 第3轮：仅赢家产生一条 success 审计
- [PASS] `A4-3-LOSER` 第3轮：并发败者返回类型化 409（不得 500）
- [PASS] `A4-4-TERM` 第4轮版本隔离 vs 撤回：只产生一个一致终态
- [PASS] `A4-4-AUDIT` 第4轮：仅赢家产生一条 success 审计
- [PASS] `A4-4-LOSER` 第4轮：并发败者返回类型化 409（不得 500）
- [PASS] `A5-1-TERM` 第1轮下架 vs 消费：Issue 关闭与 resolve 响应一致、无半状态
- [PASS] `A5-1-AUDIT` 第1轮：下架/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A5-1-OUTBOX` 第1轮：仅 issue 关闭时登记每个接收方一条 outbox
- [PASS] `A5-2-TERM` 第2轮下架 vs 消费：Issue 关闭与 resolve 响应一致、无半状态
- [PASS] `A5-2-AUDIT` 第2轮：下架/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A5-2-OUTBOX` 第2轮：仅 issue 关闭时登记每个接收方一条 outbox
- [PASS] `A5-3-TERM` 第3轮下架 vs 消费：Issue 关闭与 resolve 响应一致、无半状态
- [PASS] `A5-3-AUDIT` 第3轮：下架/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A5-3-OUTBOX` 第3轮：仅 issue 关闭时登记每个接收方一条 outbox
- [PASS] `A6-1-TERM` 第1轮归档 vs 消费：归档终态且 Issue 关闭与 resolve 响应一致
- [PASS] `A6-1-AUDIT` 第1轮：归档/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A6-1-OUTBOX` 第1轮：仅 issue 关闭时登记指派人一条 outbox
- [PASS] `A6-2-TERM` 第2轮归档 vs 消费：归档终态且 Issue 关闭与 resolve 响应一致
- [PASS] `A6-2-AUDIT` 第2轮：归档/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A6-2-OUTBOX` 第2轮：仅 issue 关闭时登记指派人一条 outbox
- [PASS] `A6-3-TERM` 第3轮归档 vs 消费：归档终态且 Issue 关闭与 resolve 响应一致
- [PASS] `A6-3-AUDIT` 第3轮：归档/关闭 Issue 成功动作各恰好一条 success 审计
- [PASS] `A6-3-OUTBOX` 第3轮：仅 issue 关闭时登记指派人一条 outbox
- [PASS] `B1-CONC` 同键同参并发：一次执行，其余为重放或 processing
- [PASS] `B1-RETRY` 同键同参重试：200 重放且不新增 success 审计
- [PASS] `B1-CONFLICT` 同键异参：409 idempotency_conflict / payload_mismatch
- [PASS] `B1-AUDIT` 幂等记录唯一且版本只发布一次
- [PASS] `B2-CONC` 同键异参并发：恰一个请求执行，无重复发布审计
- [PASS] `B2-WINNER` 并发后按原参数重试仅赢家重放，另一方为安全冲突信息
- [PASS] `B2-AUDIT` 同键异参并发后仍只有一条发布 success 审计
- [PASS] `B3-PUBLISH-OUTCOME` 发布 200：outcome.kind=applied 且带版本/作品引用
- [PASS] `B3-VIS-OUTCOME` auto 首次公开 200：outcome.kind=applied visibility=public
- [PASS] `B3-RESOLVE-OUTCOME` Issue resolve：outcome.kind=applied 且带 closed/completed/fixedVersionId
- [PASS] `B3-CONC` 并发同键消费：一次执行 + 重放，Issue 只关闭一次
- [PASS] `B3-OUTBOX` 并发消费只登记每个接收方一条 outbox（作者+指派人）
- [PASS] `B3-DELIVERY` 并发消费后每接收方恰好一条 issue_closed 通知
- [PASS] `C1-FANOUT` 多接收人（作者兼指派人）：同一用户只一条 outbox
- [PASS] `C1-DEDUPE` outbox (user,dedupe_key) 唯一；各接收方共享事件 dedupe 前缀
- [PASS] `C1-DELIVERY` 投递后每接收方恰好一条 issue_closed 通知
- [PASS] `C1-REPLAY` 同键重放不新增 outbox/通知/审计
- [PASS] `C2-BUSINESS` 投递失败不回滚业务：Issue 已关闭、修复版已关联、审计/幂等已提交
- [PASS] `C2-FAILSTATE` 首次投递失败：outbox 保留 failed 且无通知落库
- [PASS] `C2-RETRY` 恢复后重投：每个接收方恰好一条，outbox 全部 sent，业务终态不变
- [PASS] `C2-REPLAY` 成功终态同键重放：不重复投递、不新增 outbox
- [PASS] `PHASE-MANUAL-RESTART` manual 模式 yajid 重启就绪（实例 ID 匹配；会话仍有效由 D 组验证）
- [PASS] `D1-PENDING` manual 首次公开返回 202 且 outcome.kind=pending_approval
- [PASS] `D1-PRIVATE` 审批等待期间作品保持私有、审批 pending
- [PASS] `D1-CONSUME` 管理员批准：审批 consumed、作品公开、恰一条 success 审计
- [PASS] `D1-RETRY` 已消费审批重试：409 approval_consumed 且审计不增
- [PASS] `D1-REAPPLY` 已公开作品再次设公开：outcome.kind=applied 且不产生新 pending
- [PASS] `D2-1-TERM` 第1轮批准 vs 归档撤销：单一审批终态且作品未违规复活
- [PASS] `D2-1-AUDIT` 第1轮：批准/归档成功动作各恰好一条 success 审计
- [PASS] `D2-1-NOREVIVE` 第1轮：撤销/消费后重试不复活、不新增审计
- [PASS] `D2-2-TERM` 第2轮批准 vs 归档撤销：单一审批终态且作品未违规复活
- [PASS] `D2-2-AUDIT` 第2轮：批准/归档成功动作各恰好一条 success 审计
- [PASS] `D2-2-NOREVIVE` 第2轮：撤销/消费后重试不复活、不新增审计
- [PASS] `D2-3-TERM` 第3轮批准 vs 归档撤销：单一审批终态且作品未违规复活
- [PASS] `D2-3-AUDIT` 第3轮：批准/归档成功动作各恰好一条 success 审计
- [PASS] `D2-3-NOREVIVE` 第3轮：撤销/消费后重试不复活、不新增审计
- [PASS] `D2-4-TERM` 第4轮批准 vs 归档撤销：单一审批终态且作品未违规复活
- [PASS] `D2-4-AUDIT` 第4轮：批准/归档成功动作各恰好一条 success 审计
- [PASS] `D2-4-NOREVIVE` 第4轮：撤销/消费后重试不复活、不新增审计
- [PASS] `D3-CANCEL` 归档撤销 pending 审批后再批准：409 approval_cancelled 且权限不复活
- [PASS] `D3-NOREVIVE` 已撤销审批再次批准仍 409 且作品保持非公开
- [PASS] `D4-1-PENDING` 第1轮并发首次公开：同一作品只应保留 1 条 pending 审批
- [PASS] `D4-1-CONSUME` 第1轮重复审批并发消费：公开只生效一次、仅一条 success 审计
- [PASS] `D4-2-PENDING` 第2轮并发首次公开：同一作品只应保留 1 条 pending 审批
- [PASS] `D4-2-CONSUME` 第2轮重复审批并发消费：公开只生效一次、仅一条 success 审计
- [PASS] `D5-1-TERM` 第1轮批准 vs 转私撤销：单一终态且撤销后不复活公开
- [PASS] `D5-1-AUDIT` 第1轮：批准成功才有一条 success 审计
- [PASS] `D5-1-NOREVIVE` 第1轮：撤销后重试批准不复活公开状态
- [PASS] `D5-2-TERM` 第2轮批准 vs 转私撤销：单一终态且撤销后不复活公开
- [PASS] `D5-2-AUDIT` 第2轮：批准成功才有一条 success 审计
- [PASS] `D5-2-NOREVIVE` 第2轮：撤销后重试批准不复活公开状态
- [PASS] `D5-3-TERM` 第3轮批准 vs 转私撤销：单一终态且撤销后不复活公开
- [PASS] `D5-3-AUDIT` 第3轮：批准成功才有一条 success 审计
- [PASS] `D5-3-NOREVIVE` 第3轮：撤销后重试批准不复活公开状态
- [PASS] `D5-4-TERM` 第4轮批准 vs 转私撤销：单一终态且撤销后不复活公开
- [PASS] `D5-4-AUDIT` 第4轮：批准成功才有一条 success 审计
- [PASS] `D5-4-NOREVIVE` 第4轮：撤销后重试批准不复活公开状态
- [PASS] `D6-EXPIRED` 过期审批批准被拒：409 approval_expired、状态 expired、作品不公开
- [PASS] `D6-NOREVIVE` 过期审批重试仍被拒且不复活公开
- [PASS] `D7-MCP-PENDING` MCP yaji_set_work_visibility：structuredContent.outcome.kind=pending_approval
- [PASS] `D7-MCP-CONSUMED` MCP 审批消费后 yaji_get_approval 显示 consumed
- [PASS] `OBS-DEADLOCK` 记录 yajid 应用侧 deadlock 日志命中数（0）
- [PASS] `ISO-STACK-CLEANUP` 隔离栈清理完成（container/volume/network 无残留）
- [PASS] `OBS-PG-DEADLOCK` 记录隔离 PostgreSQL deadlock 日志命中数（0）
- [PASS] `CLEANUP` 隔离 project 清理完成，container/volume/network 无残留（yaji-p4-ar5con-e8483024）
- [PASS] `WORKTREE-BACKEND` backend/** 工作树在 run 前后一致（dirtyLines=7）
- [PASS] `WORKTREE-DELTA` 除本 run 证据目录外，共享工作树无新增变化
- [PASS] `SEC-SCAN` 证据目录凭据模式扫描/脱敏后无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏

## 参考实现（只读审阅，未修改）

- `backend/internal/issues/close_fixed.go` / `notifier.go`：ResolveIssue 事务内关闭+修复版+事件+outbox 登记，提交后投递。
- `backend/internal/api/approvals.go`：approve 事务 `select ... for update`、执行动作、consumed、stale→cancelled。
- `backend/internal/notifications/outbox.go`：Enqueue 与业务同事务；Dispatch 失败只更新 attempts/next_attempt_at；notifications.dedupe 唯一索引保幂等。
- `backend/internal/api/integration_remote_mcp_test.go::TestIssueResolveNotificationOutboxRetry`、`integration_agent_approval_test.go`：通知重投与 manual 审批基线。
- `backend/internal/api/server.go` 幂等中间件 + `idempotency.go`：同键并发/冲突/重放语义。

## 未覆盖 / 范围外（NOT PASS）

- HTTP 混合 PATCH（resolve + 其他字段同请求失败整体不落库）的并发版本：本 run 未覆盖，历史集成测试有覆盖，不计入本证据 PASS。
- MCP 工具级幂等同键异参冲突：本 run 覆盖 HTTP 幂等冲突；MCP 幂等冲突由既有集成测试覆盖，不计入本证据 PASS。
- 通知投递时的可见性复核、历史事件不批量重投、auto→manual 切换后遗留审批（A-06）：不在本 run 场景内，未计 PASS。
- 版本隔离/撤回 deadlock 与重复 pending 审批为本次发现项（见上），未以 PASS 表述。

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

