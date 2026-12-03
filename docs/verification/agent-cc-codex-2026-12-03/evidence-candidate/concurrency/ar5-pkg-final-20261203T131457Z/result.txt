# AR-5 并发治理 / 审批 / 通知补证

- runId：`ar5-pkg-final-20261203T131457Z`
- 结论：**FAIL**（PASS=37 FAIL=51，共 88 项断言）
- 范围：全量场景 A1–A6/B1–B3/C1–C2/D1–D7/E1–E5
- git HEAD：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树，详见 metadata.txt / git-status-before.txt / git-status-after.txt）
- 时间：2026-12-03T13:14:57Z → 2026-12-03T13:15:47Z
- 隔离：**实际解包发行镜像**外部包栈（project=`yaji-gapkg-dcc03dda`；TLS origin=`https://127.0.0.1:61688`；镜像 ID/包 SHA/迁移 head 绑定见 package-identity.txt），不接触 yaji-ga/生产数据
- 包绑定：version=`0.2.0-rc2.20261203` archiveSha256=`f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af` gitCommit=`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa` migrationHead=`` appImageId=`sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`
- TLS：真实 TLS edge，客户端以 CA 校验证书（caSha256=`cfcd04828ba9d7bcc98eb35ac4c11be4d8a3037974b39066cdedec789b33e732`；未关闭校验）
- 清理：project=yaji-gapkg-dcc03dda；containers=0；volumes=0；networks=0；edgeContainers=0；packageStackDownExit=0
- 脱敏：scannedFiles=74 knownSecretValues=2 redactedFiles=0 residualHits=0；RESULT=PASS
- 阶段退出码：auto=1 manual=1；deadlock 日志命中：yajid=0 / PostgreSQL=0

## 覆盖与断言汇总

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| A1 | A1 并发发布 vs 归档 | 0 | 1 |
| A2 | A2 并发撤回 vs 发布 | 0 | 1 |
| A3 | A3 并发下架(作品) vs 发布 | 0 | 1 |
| A4 | A4 并发下架(版本隔离) vs 撤回 | 0 | 1 |
| A5 | A5 并发下架 vs 消费(Issue resolve) | 0 | 1 |
| A6 | A6 并发归档 vs 消费(Issue resolve) | 0 | 1 |
| B1 | B1 幂等同键同参并发 | 0 | 1 |
| B2 | B2 幂等同键异参并发 | 0 | 1 |
| B3 | B3 类型化 outcome 与并发消费 | 3 | 1 |
| C1 | C1 outbox 多接收人去重 | 0 | 1 |
| C2 | C2 outbox 投递失败重试/业务不回滚 | 0 | 1 |
| D1 | D1 类型化 pending_approval 与消费 | 1 | 1 |
| D2 | D2 并发批准 vs 归档撤销 | 0 | 1 |
| D3 | D3 撤销后批准不复活（确定性） | 0 | 1 |
| D4 | D4 并发首次公开重复 pending 审批 | 0 | 1 |
| D5 | D5 并发批准 vs 转私撤销 | 0 | 1 |
| D6 | D6 过期审批拒绝且不复活 | 0 | 1 |
| D7 | D7 MCP 类型化 outcome | 2 | 0 |
| E1 | E1 HTTP 混合 PATCH vs 归档/撤回（原子/类型化冲突） | 1 | 1 |
| E2 | E2 MCP resolve vs 归档/撤回 | 1 | 1 |
| E3 | E3 MCP 同工具同键同参/异参 + 披露负控 | 2 | 1 |
| E4 | E4 失权后操作查询/重放/冲突负控 | 7 | 0 |
| E5 | E5 通知投递可见性复核与重试 | 4 | 2 |
| PHASE | 阶段生命周期证据 | 2 | 0 |
| PKG | 实际解包发行镜像包栈绑定（image/SHA/head/TLS） | 5 | 1 |
| CLEANUP | 隔离 project 残留核对 | 1 | 0 |
| SEC | 证据脱敏/泄漏审计 | 2 | 0 |
| WORKTREE | 工作树/产品代码未改动 | 2 | 0 |
| GATE | 证据完整性 | 0 | 28 |

## 发现 / NOTE（不计 PASS）

- NOTE  A1  A1-FIXTURE FAIL：psql work-facts-wk_pqdrpf9i051j3btib1p0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  A2  A2-FIXTURE FAIL：psql version-status-ver_4188hp237mpnol8p1m90 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  A3  A3-FIXTURE FAIL：psql work-facts-wk_g6eemsf8ff9b3bqqekl0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  A4  A4-FIXTURE FAIL：psql version-status-ver_iee6qgv8cgtt3qu3u6tg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  A5  A5-FIXTURE FAIL：psql work-facts-wk_7r5ukeoucvshqsdoo970 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  A6  A6-FIXTURE FAIL：psql work-facts-wk_djesi3phr0gq6aitvvb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  B1  B1-FIXTURE FAIL：psql version-status-ver_6ju4potig6pgmvo38avg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  B2  B2-FIXTURE FAIL：psql version-status-ver_pqqfsqll2kmr47pd9tq0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  B3  B3-FIXTURE FAIL：psql issue-iss_v5ljuprmb7l7a7als9c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  C1  C1-FIXTURE FAIL：psql outbox-iss_uh1262muqv63vv95a2c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  C2  C2-FIXTURE FAIL：psql inject-notify-failure rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  E1  E1-FIXTURE FAIL：psql issue-owner-facts-iss_2ov94rsaqg1vs5b3bn3g rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  E2  E2-FIXTURE FAIL：psql issue-owner-facts-iss_9fkrbvnk756tkc659gb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  E3  E3-FIXTURE FAIL：psql audit-success-0c29d95ea665 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  E5  E5-DELIVERED FAIL：delivered=0
- NOTE  E5  E5-FIXTURE FAIL：psql insert-suppressed-pending-outbox rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D1  D1-FIXTURE FAIL：psql work-facts-wk_m1ra5top2trm4hj4vvj0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D2  D2-FIXTURE FAIL：psql approval-apr_lq7mfm7b9se1ro14r8f0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D3  D3-FIXTURE FAIL：psql approval-apr_m12lh1j8o7leuur6ms30 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D4  D4-FIXTURE FAIL：psql pending-approvals-wk_gsqv9kj3amht75r2r4qg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D5  D5-FIXTURE FAIL：psql approval-apr_ftburqsh3iajcg38j7v0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  D6  D6-FIXTURE FAIL：psql inject-expired-approval rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information
- NOTE  共享工作区在 run 期间出现 3 条并发协作者变更（非本脚本写入；本脚本只写证据目录与 /tmp），详见 worktree-delta.txt

## 断言明细

- [PASS] `PKG-STACK-UP` 外部包栈 TLS 入口 healthz=200（project=yaji-gapkg-dcc03dda）
- [PASS] `PKG-INSTANCE` 包栈实例 ID 校验通过（yaji-gapkg-dcc03dda）
- [FAIL] `PKG-HEAD` 包栈迁移 head 不是 19（head=none）
- [PASS] `PKG-IMAGE-APP` 实际运行 app 镜像 ID 与清单一致（sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8）
- [PASS] `PKG-IMAGE-FRONTEND` 实际运行 frontend 镜像 ID 与清单一致（sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100）
- [PASS] `PKG-TLS-CA` TLS 入口使用 GA_CA_CERT 校验证书（caSha256=cfcd04828ba9d7bc…）
- [FAIL] `A1-FIXTURE` A1 场景前置/执行失败（psql work-facts-wk_pqdrpf9i051j3btib1p0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `A2-FIXTURE` A2 场景前置/执行失败（psql version-status-ver_4188hp237mpnol8p1m90 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `A3-FIXTURE` A3 场景前置/执行失败（psql work-facts-wk_g6eemsf8ff9b3bqqekl0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `A4-FIXTURE` A4 场景前置/执行失败（psql version-status-ver_iee6qgv8cgtt3qu3u6tg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `A5-FIXTURE` A5 场景前置/执行失败（psql work-facts-wk_7r5ukeoucvshqsdoo970 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `A6-FIXTURE` A6 场景前置/执行失败（psql work-facts-wk_djesi3phr0gq6aitvvb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `B1-FIXTURE` B1 场景前置/执行失败（psql version-status-ver_6ju4potig6pgmvo38avg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `B2-FIXTURE` B2 场景前置/执行失败（psql version-status-ver_pqqfsqll2kmr47pd9tq0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `B3-PUBLISH-OUTCOME` 发布 200：outcome.kind=applied 且带版本/作品引用
- [PASS] `B3-VIS-OUTCOME` auto 首次公开 200：outcome.kind=applied visibility=public
- [PASS] `B3-RESOLVE-OUTCOME` Issue resolve：outcome.kind=applied 且带 closed/completed/fixedVersionId
- [FAIL] `B3-FIXTURE` B3 场景前置/执行失败（psql issue-iss_v5ljuprmb7l7a7als9c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `C1-FIXTURE` C1 场景前置/执行失败（psql outbox-iss_uh1262muqv63vv95a2c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `C2-FIXTURE` C2 场景前置/执行失败（psql inject-notify-failure rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `E1-FIXTURE` E1 场景前置/执行失败（psql issue-owner-facts-iss_2ov94rsaqg1vs5b3bn3g rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `E1-NO-500` E1 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [FAIL] `E2-FIXTURE` E2 场景前置/执行失败（psql issue-owner-facts-iss_9fkrbvnk756tkc659gb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `E2-NO-500` E2 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E3-FIRST` MCP manage_issue resolve 首次成功：outcome.kind=applied 且带 operationId
- [FAIL] `E3-FIXTURE` E3 场景前置/执行失败（psql audit-success-0c29d95ea665 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `E3-NO-500` E3 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E4-OP-VISIBLE` 失权前 GET /api/operations/{id}：可按当前授权披露结果
- [PASS] `E4-CONFLICT-VISIBLE` 失权前同键异参：payload_mismatch + 可披露 originalOperationId
- [PASS] `E4-REDACTED` 失权后 GET /api/operations/{id}：redacted 且不返回旧正文/目标引用
- [PASS] `E4-REPLAY-DENY` 失权后同键同参重放：按当前授权拒绝，不泄露旧正文/目标引用
- [PASS] `E4-CONFLICT-REDACTED` 失权后同键异参：payload_mismatch 且不给 originalOperationId/目标引用
- [PASS] `E4-CROSS-SUBJECT` 跨主体按操作 ID 查询：不因作品所有权泄露他人操作
- [PASS] `E4-NO-500` E4 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [FAIL] `E5-DELIVERED` Issue 关闭通知投递到作者+指派人各一条（delivered=0）
- [PASS] `E5-VISIBLE-BEFORE` 失权前：作者与指派人通知列表均可看到该 Issue 通知
- [PASS] `E5-VIS-UNREAD` 投递后失权：读取侧不可见，未读数扣减该条且无正文/issueId/标题侧漏
- [PASS] `E5-ADMIN-VISIBLE` 管理员治理读正控：隐藏 Issue 通知仍可见且计入未读
- [FAIL] `E5-FIXTURE` E5 场景前置/执行失败（psql insert-suppressed-pending-outbox rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `E5-NO-500` E5 场景内无 HTTP 5xx（含 OAuth/MCP/API）
- [PASS] `E-GLOBAL-NO-500` E 系列运行期间无 HTTP 5xx（全局）
- [PASS] `PHASE-PKG-MANUAL` 包栈 manual 模式就绪（force-recreate app 注入 YAJI_PUBLISH_REVIEW=manual，实例 ID 匹配）
- [PASS] `D1-PENDING` manual 首次公开返回 202 且 outcome.kind=pending_approval
- [FAIL] `D1-FIXTURE` D1 场景前置/执行失败（psql work-facts-wk_m1ra5top2trm4hj4vvj0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `D2-FIXTURE` D2 场景前置/执行失败（psql approval-apr_lq7mfm7b9se1ro14r8f0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `D3-FIXTURE` D3 场景前置/执行失败（psql approval-apr_m12lh1j8o7leuur6ms30 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `D4-FIXTURE` D4 场景前置/执行失败（psql pending-approvals-wk_gsqv9kj3amht75r2r4qg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `D5-FIXTURE` D5 场景前置/执行失败（psql approval-apr_ftburqsh3iajcg38j7v0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [FAIL] `D6-FIXTURE` D6 场景前置/执行失败（psql inject-expired-approval rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- [PASS] `D7-MCP-PENDING` MCP yaji_set_work_visibility：structuredContent.outcome.kind=pending_approval
- [PASS] `D7-MCP-CONSUMED` MCP 审批消费后 yaji_get_approval 显示 consumed
- [PASS] `PHASE-PKG-RESTORE` 包栈已恢复原 env/auto 模式（实例 ID 匹配）
- [PASS] `CLEANUP` 外部包栈清理完成，container/volume/network/edge 无残留（yaji-gapkg-dcc03dda）
- [PASS] `OBS-DEADLOCK` 记录包栈 app 日志 deadlock 命中数（0）
- [PASS] `OBS-PG-DEADLOCK` 记录包栈 PostgreSQL deadlock 日志命中数（0）
- [PASS] `E-GLOBAL-NO-DEADLOCK` E 场景运行后应用/PG deadlock 日志命中均为 0
- [PASS] `WORKTREE-BACKEND` backend/** 工作树在 run 前后一致（dirtyLines=0）
- [PASS] `WORKTREE-DELTA` 本脚本写入范围仅证据目录；并发协作者变更已如实记录（3 条）
- [PASS] `SEC-SCAN` 证据目录凭据模式扫描/脱敏后无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A1-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A2-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A3-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A4-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A5-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A6-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B1-RETRY
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B1-CONFLICT
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B2-WINNER
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C1-FANOUT
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C2-BUSINESS
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C2-RETRY
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D1-CONSUME
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D2-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D2-1-NOREVIVE
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D3-CANCEL
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D5-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D6-EXPIRED
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E1-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E1-1-ATOMIC
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E2-1-TERM
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E2-1-AUDIT
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-REPLAY
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-CONFLICT
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-DISCLOSE-AUTH
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E5-SUPPRESS
- [FAIL] `GATE-REQUIRED-MISSING` 必跑断言未 PASS：PKG-HEAD
- [FAIL] `GATE-MIN-CHECKS` PASS=37 < 45（疑似提前退出/空跑）

## 发现项（FAIL，需修复/裁决）

- `PKG-HEAD` 包栈迁移 head 不是 19（head=none）
- `A1-FIXTURE` A1 场景前置/执行失败（psql work-facts-wk_pqdrpf9i051j3btib1p0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `A2-FIXTURE` A2 场景前置/执行失败（psql version-status-ver_4188hp237mpnol8p1m90 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `A3-FIXTURE` A3 场景前置/执行失败（psql work-facts-wk_g6eemsf8ff9b3bqqekl0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `A4-FIXTURE` A4 场景前置/执行失败（psql version-status-ver_iee6qgv8cgtt3qu3u6tg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `A5-FIXTURE` A5 场景前置/执行失败（psql work-facts-wk_7r5ukeoucvshqsdoo970 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `A6-FIXTURE` A6 场景前置/执行失败（psql work-facts-wk_djesi3phr0gq6aitvvb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `B1-FIXTURE` B1 场景前置/执行失败（psql version-status-ver_6ju4potig6pgmvo38avg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `B2-FIXTURE` B2 场景前置/执行失败（psql version-status-ver_pqqfsqll2kmr47pd9tq0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `B3-FIXTURE` B3 场景前置/执行失败（psql issue-iss_v5ljuprmb7l7a7als9c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `C1-FIXTURE` C1 场景前置/执行失败（psql outbox-iss_uh1262muqv63vv95a2c0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `C2-FIXTURE` C2 场景前置/执行失败（psql inject-notify-failure rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `E1-FIXTURE` E1 场景前置/执行失败（psql issue-owner-facts-iss_2ov94rsaqg1vs5b3bn3g rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `E2-FIXTURE` E2 场景前置/执行失败（psql issue-owner-facts-iss_9fkrbvnk756tkc659gb0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `E3-FIXTURE` E3 场景前置/执行失败（psql audit-success-0c29d95ea665 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `E5-DELIVERED` Issue 关闭通知投递到作者+指派人各一条（delivered=0）
- `E5-FIXTURE` E5 场景前置/执行失败（psql insert-suppressed-pending-outbox rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D1-FIXTURE` D1 场景前置/执行失败（psql work-facts-wk_m1ra5top2trm4hj4vvj0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D2-FIXTURE` D2 场景前置/执行失败（psql approval-apr_lq7mfm7b9se1ro14r8f0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D3-FIXTURE` D3 场景前置/执行失败（psql approval-apr_m12lh1j8o7leuur6ms30 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D4-FIXTURE` D4 场景前置/执行失败（psql pending-approvals-wk_gsqv9kj3amht75r2r4qg rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D5-FIXTURE` D5 场景前置/执行失败（psql approval-apr_ftburqsh3iajcg38j7v0 rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `D6-FIXTURE` D6 场景前置/执行失败（psql inject-expired-approval rc=125 unknown shorthand flag: 'T' in -T Usage: docker exec [OPTIONS] CONTAINER COMMAND [ARG...] Run 'docker exec --help' for more information）
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A1-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A2-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A3-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A4-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A5-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：A6-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B1-RETRY
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B1-CONFLICT
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：B2-WINNER
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C1-FANOUT
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C2-BUSINESS
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：C2-RETRY
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D1-CONSUME
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D2-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D2-1-NOREVIVE
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D3-CANCEL
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D5-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：D6-EXPIRED
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E1-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E1-1-ATOMIC
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E2-1-TERM
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E2-1-AUDIT
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-REPLAY
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-CONFLICT
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E3-DISCLOSE-AUTH
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：E5-SUPPRESS
- `GATE-REQUIRED-MISSING` 必跑断言未 PASS：PKG-HEAD
- `GATE-MIN-CHECKS` PASS=37 < 45（疑似提前退出/空跑）

**根因线索（锁序冲突）**：并发“版本隔离 vs 撤回”“审批批准 vs 转私/归档撤销”出现 PostgreSQL deadlock（本 run PG 日志 4 次）。
批准事务先锁 approvals 行再锁 works 行；归档/转私事务先更新 works 再批量取消 approvals，锁序相反。
现象：一方 500 internal（A4 的隔离/撤回败者、D5-3 转私侧）或误导性 404 not_found（D5-4 批准侧：executeApprovalAction 把任意 DB 错误映射为“作品不存在”）。
终态仍一致（无半状态、无复活、审计唯一），但冲突响应不是类型化 409/重试语义。建议统一 work → approval 锁序或按 work 加 advisory lock，并把可重试的 deadlock 映射为 409/processing。

**根因线索（重复 pending 审批）**：并发首次公开时 requestPublicApproval 的“取消旧 pending + 插入新 pending”不是同一串行化事务/唯一约束，
两个请求可各返回 202 并留下 2 条 pending。后续并发批准仍只产生一次公开与一条审计（D4-*-CONSUME PASS），但审批队列出现重复可执行项。
建议按 work 串行化首次公开请求，或对 (action,target_id) where status='pending' 建唯一约束并在冲突时重放既有审批。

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

