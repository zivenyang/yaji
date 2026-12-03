# AR-5 并发治理 / 审批 / 通知补证

- runId：`ar5-pkg-final2-20261203T132213Z`
- 结论：**PASS**（PASS=195 FAIL=0，共 195 项断言）
- 范围：全量场景 A1–A6/B1–B3/C1–C2/D1–D7/E1–E5
- git HEAD：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）
- 时间：2026-12-03T13:22:13Z → 2026-12-03T13:23:14Z
- 隔离：**实际解包发行镜像**外部包栈（project=`yaji-gapkg-00ce6034`；TLS origin=`https://127.0.0.1:51318`；镜像 ID/包 SHA/迁移 head 绑定见 package-identity.txt），不接触 yaji-ga/生产数据
- 包绑定：version=`0.2.0-rc2.20261203` archiveSha256=`f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af` gitCommit=`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa` migrationHead=`19` appImageId=`sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`
- TLS：真实 TLS edge，客户端以 CA 校验证书（caSha256=`16867e275a285e32fb61f44fc18fd2f316b1aee49a1ca89802685968ffe0ff88`；未关闭校验）
- 清理：project=yaji-gapkg-00ce6034；containers=0；volumes=0；networks=0；edgeContainers=0；packageStackDownExit=0
- 脱敏：scannedFiles=71 knownSecretValues=2 redactedFiles=0 residualHits=0；RESULT=PASS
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
| E1 | E1 HTTP 混合 PATCH vs 归档/撤回（原子/类型化冲突） | 15 | 0 |
| E2 | E2 MCP resolve vs 归档/撤回 | 10 | 0 |
| E3 | E3 MCP 同工具同键同参/异参 + 披露负控 | 8 | 0 |
| E4 | E4 失权后操作查询/重放/冲突负控 | 7 | 0 |
| E5 | E5 通知投递可见性复核与重试 | 9 | 0 |
| PHASE | 阶段生命周期证据 | 2 | 0 |
| PKG | 实际解包发行镜像包栈绑定（image/SHA/head/TLS） | 6 | 0 |
| CLEANUP | 隔离 project 残留核对 | 1 | 0 |
| SEC | 证据脱敏/泄漏审计 | 2 | 0 |
| WORKTREE | 工作树/产品代码未改动 | 2 | 0 |

## 发现 / NOTE（不计 PASS）

- NOTE  A1  A1 分支覆盖 publishStatus=[409, 409, 200, 409]（200=发布先于归档；409=归档先提交，版本保持 ready）
- NOTE  E3  E3 NOTE：MCP 操作摘要的 objectId 对部分工具取 operationId（无 work/version/issue 引用）；这类操作在冲突/按 ID 查询时按 fail-closed 不披露旧结果与 originalOperationId（已断言），有目标引用的 create_work 正控仍可披露（已断言）。
- NOTE  D2  D2 分支覆盖 approveHttp/approvalStatus=['409/cancelled', '200/consumed', '409/cancelled', '409/cancelled']

## 断言明细

- [PASS] `PKG-STACK-UP` 外部包栈 TLS 入口 healthz=200（project=yaji-gapkg-00ce6034）
- [PASS] `PKG-INSTANCE` 包栈实例 ID 校验通过（yaji-gapkg-00ce6034）
- [PASS] `PKG-HEAD` 包栈迁移 head=19（0019_notification_suppression.sql）
- [PASS] `PKG-IMAGE-APP` 实际运行 app 镜像 ID 与清单一致（sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8）
- [PASS] `PKG-IMAGE-FRONTEND` 实际运行 frontend 镜像 ID 与清单一致（sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100）
- [PASS] `PKG-TLS-CA` TLS 入口使用 GA_CA_CERT 校验证书（caSha256=16867e275a285e32…）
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
- [PASS] `E1-1-TERM` 第1轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-1-ATOMIC` 第1轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-1-AUDIT` 第1轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [PASS] `E1-1-OUTBOX` 第1轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）
- [PASS] `E1-2-TERM` 第2轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-2-ATOMIC` 第2轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-2-AUDIT` 第2轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [PASS] `E1-2-OUTBOX` 第2轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）
- [PASS] `E1-3-TERM` 第3轮混合 PATCH vs 归档：终态与响应一致（归档先提交则 ISSUE 保持 open）
- [PASS] `E1-3-ATOMIC` 第3轮：成功则关闭+修复版+指派+锁定全提交；失败则全部不落库（无半写）
- [PASS] `E1-3-AUDIT` 第3轮：归档/关闭/指派/锁定 success 审计与提交结果一致
- [PASS] `E1-3-OUTBOX` 第3轮：仅关闭成功时登记 2 个接收方 outbox（无重复/无半写）
- [PASS] `E1W-1-TERM` 第1轮混合 PATCH vs 撤回：撤回终态，关闭只允许原子成功或类型化 409
- [PASS] `E1W-1-ATOMIC` 第1轮：失败分支关闭/修复版/指派/锁定全部不落库
- [PASS] `E1W-1-AUDIT` 第1轮：撤回/关闭 success 审计与提交结果一致
- [PASS] `E1W-1-OUTBOX` 第1轮：仅关闭成功时登记 outbox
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
- [PASS] `E3-REPLAY` 同工具同键同参重放：返回原结果 + idempotentReplayed，不重复副作用
- [PASS] `E3-CONFLICT` 同键异参：idempotency_conflict/payload_mismatch，无可复核目标引用时不披露 originalOperationId
- [PASS] `E3-NO-LEAK` 冲突提示不回显幂等键/请求 hash/历史正文
- [PASS] `E3-DISCLOSE-AUTH` 可复核目标且仍有权查看：同键异参给 originalOperationId（只指向本调用者原操作）
- [PASS] `E3-CONFLICT-AFTER-PRIVATE` 目标转私后同键异参：仍只给安全冲突信息，不泄露目标引用/正文/原操作 ID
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
- [PASS] `E5-VIS-UNREAD` 投递后失权：读取侧不可见，未读数扣减该条且无正文/issueId/标题侧漏
- [PASS] `E5-ADMIN-VISIBLE` 管理员治理读正控：隐藏 Issue 通知仍可见且计入未读
- [PASS] `E5-SUPPRESS` 投递前失权：outbox suppressed（可审计）且无通知行/未读侧漏
- [PASS] `E5-RETRY-PENDING` 依赖故障：保留 failed+attempts 且不投递（不得 500）
- [PASS] `E5-RETRY` 恢复后合法投递且恰一份；重复 Dispatch 不重复
- [PASS] `E5-RETRY-DEDUPE` 同 dedupe_key 重复投递仍至多一份
- [PASS] `E5-NO-500` E5 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E-GLOBAL-NO-500` E 系列运行期间无 HTTP 5xx（全局）
- [PASS] `PHASE-PKG-MANUAL` 包栈 manual 模式就绪（force-recreate app 注入 YAJI_PUBLISH_REVIEW=manual，实例 ID 匹配）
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
- [PASS] `PHASE-PKG-RESTORE` 包栈已恢复原 env/auto 模式（实例 ID 匹配）
- [PASS] `CLEANUP` 外部包栈清理完成，container/volume/network/edge 无残留（yaji-gapkg-00ce6034）
- [PASS] `OBS-DEADLOCK` 记录包栈 app 日志 deadlock 命中数（0）
- [PASS] `OBS-PG-DEADLOCK` 记录包栈 PostgreSQL deadlock 日志命中数（0）
- [PASS] `E-GLOBAL-NO-DEADLOCK` E 场景运行后应用/PG deadlock 日志命中均为 0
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

