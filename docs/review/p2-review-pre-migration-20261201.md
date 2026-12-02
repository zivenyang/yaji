# P2 独立预评审：迁移 0013 / 旧契约清理 / 文档一致（task-13）

**评审人：** agent-7（独立 reviewer，只读；未改生产代码/测试/配置，未提交 git）
**评审时间：** 2026-12-01 20:30–20:45（Asia/Shanghai，含收口更新）
**代码验证 SHA：** 首轮 `aff5672c211ad0435264801e1a7af054010197a0`（WorkCard openCount 真实计数）；收口复跑 `c450fcdbb2f333b0eea8a5f7a5ec310769d51b0d`（当前 HEAD；生产代码含 admin 治理/镜像缓存/policy 守卫修复；**0013 自 `184c74c` 未变**）。
其间 `3b23761`/`2488f76` 为**纯文档提交**（plan §11、implementation-readiness P2 进度），`eb6c4bd` 为 QA 脚本/测试提交（finish 顺序、runId 元数据、openCount e2e 断言），均不改变迁移结论；文档结论按 HEAD 核对。
**工作区状态（20:43 收口时）：** HEAD `c450fcd` 之后仍有 `backend/internal/api/{issues_handlers,reports_handlers,p2_handlers_integration_test}.go` 未提交修改（其他 agent 在修，属 task-12 范围）→ **最终 SHA 未定，迁移与门禁结论应在最终 SHA 再跑一次**；`docs/verification/p2/*` 与 `integration-runs/*` 证据目录未跟踪（详见 §5）。
**范围：** ①0013 迁移；②旧 feedback 契约清理；③独立执行迁移演练/架构门禁；④文档与实现一致（api-contract/server.go、WorkCard、/api/me、admin overview、迁移编号、agent 文档）。
**证据附件：** `evidence/p2-review-pre-migration-20261201/`（命令原始输出、直接 psql 复跑、plan↔SQL 机械对照、旧契约 grep、QA 证据审计、openCount SQL 验证）。

## 0. 结论摘要

| 范围 | 结论 | 说明 |
|---|---|---|
| A. 迁移 0013 | **PASS** | 顺序/事务/幂等/旧 report 映射/DROP feedback/FK/索引/触发器/去重索引/空库+P1 库升级均独立复核通过；0013 与 plan §1.2/§1.3 机械对照 0 漂移 |
| B. 旧契约清理 | **PASS（含 minor 注释/历史文档残留）** | 运行时 Go（非测试/非 legacy/非迁移）无旧路由/工具/字段；`feedback.go` 已删；web 无旧 API/类型/路由；minors 见 §3 |
| C. 独立执行 | **PASS（aff5672 + 收口 c450fcd）** | `go vet ./...`=0；architecture strict=PASS；隔离 PG migrate 测试 5/5 PASS、0 SKIP；migration-drill live 57 PASS/0 FAIL/0 SKIP（gitCommit=aff5672、c450fcd 两次） |
| D. 文档一致 | **PASS（1 major 证据闭环 + minors）** | 路由严格差集 0；WorkCard 嵌套 issues 已真实计数并新增 e2e 值断言；/api/me、admin overview 与契约一致；迁移编号 0013；minor 见 §6 |
| 门禁签署 | **本范围无 blocker；仍不能直接签署** | 复评期间发现并上报的 3 个 blocker 均已修复并复验；剩余 1 个 major 为**最终证据集未闭环/假 PASS 风险**（§4.2 M-1），须新 SHA 新 runId 四门禁齐全后才可签 |

**Blockers（均已修复，评审中实时上报给 lead）：**
- B-1 `6c7da6b` 删除 `model.Feedback` 后 `go vet ./...` 编译失败（`integration_0012_test.go:64` undefined）。→ `fa6e226`。
- B-2 `fa6e226` 用局部结构体只含 `ID/Title` 但仍 `select *`，真实 PG 上 `db.One` 严格映射报 `struct doesn't have corresponding row field work_id`，`TestMigration0012DropsQualityFeedback` FAIL。→ `d73dd32`。
- B-3 `d73dd32` 前 WorkCard `issues.openCount` 恒 0（契约 §3.1 要求该字段）。→ `aff5672`（本报告已复核新实现）；`eb6c4bd` 又补充 e2e 值断言（M01.7 匿名 ≥1、M03.x 内部不泄漏+owner≥公开+1）。

**Open major（1 项，非产品代码）：**
- M-1 最终证据集未闭环：`20261201T1315-final`（eb6c4bd）e2e=94/94 PASS，但 migration=**REFUSED**（0 检查，一次性 PG 竞态）、mirror 无 result、negative 缺失；且 c450fcd 后仍有生产代码未提交修改。须在最终 SHA 用干净环境重跑四门禁。原 `p2-e2e.sh` finish 顺序风险已在 `eb6c4bd` 提交修复；旧 SHA/旧 PASS 一律不可复用。

## 1. 时间线（防止证据复用旧 SHA）

| SHA | 事件 | 证据 |
|---|---|---|
| `3d8ef08` | QA `20261201T1230-final`：e2e **FAIL**（M04.15 合格 fixedVersionId 关闭返回 409） | `docs/verification/p2/20261201T1230-final/e2e/result.txt:4,11` |
| `662b9fd` | fix: 关闭 completed + fixedVersion 原子化（QA 回归） | `git show 662b9fd` |
| `6c7da6b` | refactor: 删除旧 Feedback/Stats 视图模型 → 引入 B-1 | 本报告 §5.1 |
| `fa6e226` | 编译修复 → 引入 B-2（真实 PG 测试失败） | 本报告 §5.1 |
| `d73dd32` | 显式列扫描修复 B-2；QA `20261201T1300-final` 3/4 门禁在 **d73dd32** PASS | `20261201T1300-final/*/metadata.txt` |
| `aff5672` | openCount 真实计数 + 删除 mcp 死 quality 代码 + 注释修正（B-3 修复） | 本报告 §5.2 |
| `eb6c4bd` | QA 修复提交：finish 顺序、runId 元数据、WorkCard openCount e2e 断言（检查数 92→94） | `git show eb6c4bd`；1315-final/e2e PASS 94 |
| `c450fcd` | fix(p2)：admin 治理仅 effective public、镜像缓存常量收口 policy、守卫识别常量比较（生产代码） | 本报告 §4.1 在 c450fcd 复跑全绿 |
| `3b23761` / `2488f76` | 纯文档：plan §11、implementation-readiness P2 进度 | `git show --stat` |

> 评审期间工作区被 lead/QA 高频提交，本报告所有门禁结果在 **aff5672 与 c450fcd 两次实跑**；QA `20261201T1315-final` 记录 eb6c4bd，但收口时 migration=REFUSED、mirror 无 result、negative 缺失（见 §5），不能作为最终证据。

## 2. A. 迁移 0013

**文件：** `backend/migrations/0013_p2_issues_reports_notifications.sql`（231 行，`184c74c` 后未改）。
**执行器：** `backend/internal/db/db.go:181-260`（advisory lock `:189`；每文件一个事务 `:242-257`；`schema_migrations` 记录；简单查询协议执行多语句 `:247`）。`backend/migrations/embed.go:6-9` 为 `//go:embed *.sql`，0013 自动内嵌。

### 2.1 顺序/事务/幂等 —— PASS
- 顺序与契约 §1.1 一致：issues 系列 `0013:27-103` → reports/notifications `:109-143` → 约束/触发器 `:149-183` → 旧 report 迁移 `:200-225` → `drop table feedback` `:231`。
- 幂等：迁移器事务包裹；文件内 `create ... if not exists`、`drop ... if exists`、`on conflict do nothing`；旧 report 迁移包在 `to_regclass('feedback') is not null` 的 DO 块 `:205-225`。
- 独立复跑（不经迁移器）：一次性隔离 PG（postgres:16-alpine）应用 0001→0012 + `feedback(kind='report',status='tracking')` fixture，再 `psql -f 0013` **两次**：
  - 第 1 次 NOTICE：`feedback report 行=1，reports 新插入=1，跳过=0`；
  - 第 2 次 NOTICE：`feedback 表不存在，跳过旧 report 迁移（幂等复跑）`；`reports` 行数仍=1。
  - 证据：`evidence/.../direct-psql-0013-rerun.txt`。
- 集成测试亦直接复跑 SQL 两次断言行数不变：`backend/internal/migrate/integration_0013_test.go:182-205`（本次隔离 PG 实跑 PASS）。

### 2.2 旧 report 映射 —— PASS
- 映射实现 `0013:208-218`：`id='rpt_'+substr(md5('feedback:'||f.id),1,20)`；`category='other'`；`detail=left(trim(concat_ws('\n\n', title,expected,actual,environment)),4000)`；状态 `tracking→reviewing / resolved→resolved / dismissed→dismissed / else open`；保留 `internal_reason`、`reporter_id`、`work_id`、`version_id`、`created_at/updated_at`；`resolution/handled_by/handled_at` 置空；`on conflict (id) do nothing`。
- 独立直接复跑断言（同一 PG）：`reports=1 status=reviewing category=other internal=内部 R version=ver_rev`、`detail_concat=1`、`timestamps=1`、`feedback_regclass=null`（`evidence/.../direct-psql-0013-rerun.txt`）。
- 更完整矩阵（4 条 report 的 open/tracking/resolved/dismissed + 1 条 quality 不迁移、detail 拼接、ID 形状、处置字段为空）：`integration_0013_test.go:94-205`，隔离 PG 实跑 PASS。
- 与 plan §1.3 逐字一致：`evidence/.../plan-vs-0013-diff.txt`（归一化后 insert 语句完全一致）。

### 2.3 feedback DROP / 空库 / P1 库升级 / embed —— PASS
- `drop table if exists feedback` 位于迁移末尾 `0013:231`。
- 真实迁移器（`cmd/yaji-admin status` 启动即 `db.Migrate`，`backend/cmd/yaji-admin/main.go:54-71`）在隔离库执行：
  - 空库 `0001→0013`：`schema_migrations` 13 条、max=13、P2 8 张表齐全、feedback 不存在、reports=0（drill checks `s4_*`，见 `evidence/.../migration-drill-checks-aff5672.txt`）。
  - P1 库 `0001→0012`+fixture → 0013：report 行迁移、feedback 删除（drill `s1_*`、`feedback_dropped`）。
- 由此同时证明 0013 **确实被 embed 自动包含**并被真实迁移器执行（不是测试桩）。

### 2.4 FK / 唯一 / 索引 / 触发器 / notifications 去重 —— PASS
- FK：issues→works/users/work_versions；comments/labels/assignees/events→issues；reports→works/users/versions；notifications→users/works/issues（`0013:27-143`）。
- 索引：`issues_work_state_number_idx`、`issue_comments_issue_created_idx`、`issue_labels_work_lower_name_idx`、`reports_*_idx`、`notifications_user_created_idx` 等 `0013:51-142`。
- notifications dedupe：`notifications_user_dedupe_idx unique (user_id, dedupe_key) where dedupe_key is not null` `0013:142`（独立 psql：`notif_dedupe=1`）。
- works 私有不公开：`works_issues_visibility_check`（not valid+validate 重建）`0013:152-155`；转私触发器 `works_issues_visibility_trg` `0013:158-166`。
- issues 公开仅公开作品：`issues_visibility_trg` `0013:169-183`（raise 23514）。
- drill 真实断言：`private_public_issue_guard`、`privatize_forces_internal`、`p2_indexes`、`notification_dedupe_index`、`works_visibility_constraint`、`p2_triggers` 全部 PASS（证据同上）。

### 2.5 失败整体回滚 —— PASS
- drill S6 预置列不匹配的 `reports` 表使 0013 失败：迁移器非零退出、`schema_migrations` 无 13、feedback 仍存在（4 条 report 未丢）、issues 未半建（`s6_*` 5 项 PASS）。
- 回滚策略与契约 §1.4 一致：无 down migration，发布回滚=镜像回退+`make restore`（`0013:18-19`）。

### 2.6 契约逐字对照 —— PASS
- plan §1.2（`docs/publish-model-p2-plan.md:31-173`）DDL 与本文件归一化比较：**38 条 vs 38 条，plan 缺 0、0013 多 0**（仅多 `comment on` 与 DO 包裹，属计划允许）。
- plan §1.3 insert 语句与本文件 DO 块内 insert **完全一致**，drop 语句一致（`evidence/.../plan-vs-0013-diff.txt`）。

### 2.7 A 范围 minor
- a1 迁移后行数校验在 0013 内只 `raise notice expected/moved/skipped`（`:221`），硬断言在 drill/集成测试；plan 措辞允许“迁移日志/测试断言”，但生产执行时若数据异常只留日志不失败（低风险，可接受）。
- a2 `reports.version_id` 从旧 `feedback.version_id` 的 `on delete cascade` 改为 `on delete set null`（`0013:112`）。作品删除仍经 work_id 级联删 reports，正常路径无差异；仅在直接硬删 work_versions 的非常规操作下语义不同。
- a3 `unique (work_id,name)` + `unique (work_id,lower(name))` 双唯一（`0013:75,77`，与 plan 一致），属冗余但无害。
- a4 历史 report 迁移后 `detail` 可能 < 新提交下限 10 字（旧 title 很短时）；仅影响迁移数据展示，新提交仍按 §6.2 校验。

## 3. B. 旧契约清理

### 3.1 backend 运行时（非 `_test.go`/非 `internal/legacy`/非 migrations）—— PASS
- `backend/internal/api/feedback.go` **不存在**（`internal/architecture/guard_test.go:650` 也把它设为硬失败）。
- `backend/internal/api/server.go` 无 `feedback` 路由（grep 0 命中）。
- 旧 MCP 工具名（`yaji_get_feedback`、`yaji_dismiss_report`、`yaji_submit_feedback`、`yaji_track_feedback`、`yaji_resolve_feedback`、`yaji_list_feedback_todo`、`yaji_list_my_feedback`）在运行时源码 0 命中；仅 `cmd/yaji-smoke` 的“必须不存在”负控名单出现（允许）。
- `model.Feedback`/`FeedbackView`/`FeedbackWorkRef`/`StatsView.FeedbackSubmitted` 已在 `6c7da6b` 删除；当前 `grep -rn "feedbackSubmitted|FeedbackSubmitted" backend --include=*.go | grep -v _test.go` 只剩 `auth_handlers.go:193,217` 两处**说明性注释**。
- `TestLegacyRoutesAndFieldsRemoved`、`TestP2EntrypointsMustUsePolicy` 在 aff5672 PASS（`evidence/.../checks-and-results-aff5672.txt`）。
- 说明：`mcp_backend.go:281,356`、`idempotency.go:242,361,376,403`、`auth.go:34` 中的 “feedback” 是**现行 `yaji:feedback` scope / 幂等分类**，不是旧 API，不算残留。
- 已修复遗留：`mcp_p1_tools.go` 旧 quality 删除死代码与“历史 feedback 表只读保留”陈旧注释已在 `aff5672` 删除（改为直接返回 admin overview 表示）。

### 3.2 `integration_0012_test.go` 仍查 feedback —— 合理（非残留）
- 该测试 `applyMigrationsUpTo(t, store, 12)` 固定校验 P1 历史结构（`integration_0012_test.go:19-90`），随后升级 0013 并断言 feedback 删除、report 迁移。P2 后仍保留它是有意的历史迁移回归。
- 评审期间它两度写坏（B-1/B-2），最终 `d73dd32` 用显式列 + 局部结构体通过，且不再引用旧 model 类型（`integration_0012_test.go:59-70`）。隔离 PG 实跑 PASS。

### 3.3 web/src、web/public、web/tests —— PASS
- 旧 feedback API/类型/路由 grep（`feedbackSubmitted|submitFeedback|listFeedback|FeedbackDialog|/api/.*feedback|yaji_*_feedback|yaji_dismiss_report`）只命中：注释“旧字段已删除”、llms.txt 第 74 行“P2 已删除”清单、`web/tests/p2-issues.test.ts:188-190` 负控（传入 legacy feedbackSubmitted 断言被忽略）。
- `web/src/lib/api-types.ts` 的 `WorkIssues{enabled,visibility,openCount}` 与后端一致；`issuesEnabled/issuesVisibility` 仅存在于 PATCH 输入类型（现行契约 §3.1，合法）。
- i18n 无旧 quality 文案：`web/tests/i18n.test.ts:95-96` 断言 `studio.quality.*` 前缀已移除。
- `web/public/llms.txt` 与 `web/public/agent-kit/llms.txt` **内容一致**（diff 为空）；旧工具名只在“P2 已删除”一行出现；16 个 P2 工具全部真实存在于工具表。

### 3.4 docs 残留 —— 多为历史记录，记 minor
- 旧 feedback 工具在历史验收/审计文档中仍出现（无 stale banner）：`docs/agent-e2e-acceptance.md:45,60,69,86,91,175,176`、`docs/contract-audit-p1.md:114,116`、`docs/review-fix-verification.md:15,47`。它们不是 `docs/legacy/`，严格按“例外只在 legacy/迁移说明”口径算残留，但内容是 P1 历史证据，不影响当前契约。
- `docs/publish-model-redesign.md:1363`“`yaji_submit_feedback` … 旧工具保留一个版本，按 kind 映射”与 P2 plan §5 / api-contract §7“删除旧工具、不做兼容”**冲突**；同文件 `:683,1626` 仍写 quality→issues 迁移，已被 0012 删除 quality 行 + 0013 只迁 report 取代（陈旧设计段；0013 实际实现正确）。
- `docs/docker-deployment.md:278` 仍写“新库：容器启动会执行 0001→0009”（当前迁移链已到 0013）。
- 正向已核对：`docs/publish-model-p2-plan.md:5,20`、`docs/publish-model-p2-handoff.md:5,20`、`docs/publish-model-redesign.md:1193,1218`、`docs/registry-storage-mirror.md:3` 均已是 **0013**；`docs/web-layout.md:75`、`docs/agent-connect.md:36`、`web/public/llms.txt:74` 均把旧 feedback 标为已删除。

## 4. C. 独立执行（不复用旧 PASS）

### 4.1 在 aff5672 与 c450fcd 实跑结果
| 命令 | aff5672 | c450fcd（收口 HEAD，生产代码含 policy/mirror 修复） |
|---|---|---|
| `cd backend && go vet ./...` | exit 0（B-1 已修复） | exit 0 |
| `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | `ok ... 0.310s` PASS；`TestServerRoutesMatchContract` 真实执行（未 SKIP） | `ok ... 0.292s` PASS |
| 隔离一次性 PG：`go test ./internal/migrate -run 'TestMigration0012|TestMigration0013' -count=1 -v` | 5/5 `--- PASS`，`ok ... 4.343s`，SKIP=0 | 5/5 `--- PASS`，`ok ... 5.893s`，SKIP=0 |
| `YAJI_P2_EVIDENCE_ROOT=/tmp/... YAJI_P2_RUN_ID=p2-review-<sha> bash scripts/p2-migration-drill.sh` | exit 0；PASS=57 FAIL=0 SKIP=0；`gitCommit=aff5672` | exit 0；PASS=57 FAIL=0 SKIP=0；`gitCommit=c450fcd` |
| `go test ./internal/model -run 'TestWorkCardJSONShape|TestVersionViewsJSONShape'` | PASS | 未涉 model 变化，继承 PASS |

> 说明：隔离 PG 全部为一次性 `docker postgres:16-alpine` 随机端口/随机库，结束 `docker rm -f`；未连接开发库/共享实例。证据见 `evidence/p2-review-pre-migration-20261201/`。

### 4.2 假 PASS / 证据审计（重点）
1. **评审期间发现 3 个真实问题（非“测试绿”）**：B-1 编译失败 → B-2 真实 PG 测试失败 → B-3 openCount 恒 0。每一步都向 lead 实时上报并被修复；B-3 由 `aff5672` 修复后我复核了实现与 SQL 语义（§6.2）。这正说明“编译绿/单测绿 ≠ 签署”。
2. **`make verify` 看不到迁移测试**：`Makefile:202-211` 的 verify 段 `env -u YAJI_TEST_DATABASE_URL ... YAJI_DISABLE_INTEGRATION=1 go test ./... -short`；`internal/migrate/integration_test.go:33-36` 在无 DSN 时 `t.Skip`。因此 gate 必须看 `make test-integration` 的真实输出（当前 run `20261201123602-46901` result=PASS，PASS=1103/SKIP=3/FAIL=0；3 个 SKIP 为 MockLDAP 环境测试，run.log:2866-2872）。
3. **QA 证据 SHA/门禁不齐**（详见 `evidence/.../qa-evidence-audit-aff5672.txt`）：
   - `20261201T1230-final` e2e **FAIL**（M04.15，3d8ef08），且同 runId 内 negative 记录 da3ce5c（混合 SHA）；
   - `20261201T1245-final`/`1250-final`（fa6e226）、`1300-final`（d73dd32）均早于 aff5672，且**均缺 negative 门禁**；`1300-final` 在 d73dd32 上 e2e=92/92、migration=57/57、mirror=40/40 PASS，但不能代表 aff5672；
   - 最新 `20261201T1315-final`（eb6c4bd）收口时：e2e=**94/94 PASS**（含新增 openCount 值断言），但 migration=**REFUSED**（一次性 PG 初始化竞态，0 检查）、mirror **无 result.txt**、negative **缺目录** → 该 run 不能作为最终证据，必须干净环境重跑。
4. **M-1（major）最终证据集未闭环（原可复现性/顺序问题已部分修复）**：
   - `eb6c4bd` 已提交 `p2-e2e.sh` finish 顺序修复（严格失败覆盖提前，`write_result` 之后）与 openCount 值断言、`p2-mirror-e2e.sh` 临时文件清理、README 计数修正 → 原“result.txt 假 PASS 顺序”风险已修。
   - 但 `20261201T1315-final` 收口时仍不完整：migration REFUSED、mirror 无 result、negative 缺失；且 HEAD 之后仍有 `issues_handlers.go` 等生产代码未提交修改（task-12 修复中）→ 最终 SHA 尚未定格。
   - 证据目录除 `*-final` 外均未跟踪（`?? docs/verification/p2/...`）：最终签署前需在最终 SHA 用干净环境重跑四门禁（含 negative），并记录脚本树是否 dirty；不可复用 1245/1250/1300/1315 的旧 SHAA PASS。
5. **SKIP 处理总体正确**：drill live `SKIP>0` 时 exit 1（`scripts/p2-migration-drill.sh:1013-1017`）；e2e strict 用 `strict_verdict` 覆盖 SKIP/BLOCKED/EVIDENCE_FAIL/CLEANUP_FAIL；我的 drill 实跑 SKIP=0。
6. 另一证据缺口（minor）：`integration-runs/20261201123602-46901/metadata.txt` 未记录 `gitCommit`（只有 runId/隔离资源/testExit），无法自证对应 SHA。

## 5. D. 文档与实现一致

### 5.1 路由严格差集 —— PASS
`YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture` PASS，`TestServerRoutesMatchContract`（`internal/architecture/guard_test.go:596-630`）解析 `server.go`+`registry/handlers.go` 与 `docs/api-contract.md` 表格/正文路由，差集 0；无 SKIP（env 已置 1）。

### 5.2 WorkCard 嵌套 issues / openCount —— 结构 PASS，计数实现已修复（复核 PASS）
- 结构：后端 `model.WorkCard.Issues`（`backend/internal/model/model.go:470-474` 的 `WorkIssuesView{enabled,visibility,openCount}`）、web `WorkIssues`（`web/src/lib/api-types.ts:113-117`）、契约 `docs/api-contract.md:69` 三处一致；旧顶层 `issuesEnabled/issuesVisibility` 不再出现在响应（`TestWorkCardJSONShape` PASS、e2e M10.8 通过）。
- 计数（aff5672）：`works_service.go:495-509` 单条批量 SQL；`:606-613` 赋值（:611）；`:1049-1062` owner→owner_open、其余→public_open。规则=非 owner 仅 effective public（issue public + work public + issues_visibility public），owner 含内部 open issue，二者均排除 hidden/closed/软删。
- 我用真实 0013 schema + 6 条 issue 夹具独立执行该 SQL：`w_pub public_open=1 owner_open=2`、`w_priv public_open=0 owner_open=1`，与实现注释一致（`evidence/.../opencount-sql-check-aff5672.txt`）。
- 回归保护：`eb6c4bd` 已补 e2e 值断言——`M01.7` 匿名 `openCount>=1`、`M03.x` 内部 Issue 不泄漏到匿名计数且 owner≥公开+1（`scripts/p2-e2e.sh` 相关函数；检查数 92→94），QA `1315-final/e2e` 94/94 PASS 验证了这些断言。
- 残留 minor（m1）：契约 `docs/api-contract.md:69` 只列字段名、**仍未写 openCount 的 viewer 语义**（owner 含内部、非 owner 只公开、hidden/软删不计；参与者的内部 Issue 读权是否计入未定义）。建议在契约 §3.1 补一句定义，与实现/e2e 对齐。

### 5.3 /api/me 与 admin overview —— PASS
- `/api/me`：契约 §2 要求 `stats{works,publishedVersions,likesReceived,bookmarks,issuesSubmitted,reportsSubmitted}`；实现 `backend/internal/api/auth_handlers.go:193-231` 用 map 直接输出新字段，数据来自 issues/reports 表，**不再返回 feedbackSubmitted**；e2e M10.1（`scripts/p2-e2e.sh:2276-2282`）负控断言旧字段不存在。
- `GET /api/admin/overview`：契约 §6.4 字段与实现 `backend/internal/api/admin.go:69-97` 一致（openReports/openIssues/unreadNotifications/openAppeals/quarantinedVersions/failedJobs/activeMembers；manual 模式才加 pendingApprovals），无 quality 计数；e2e M10.2 PASS。

### 5.4 其他文档 minor
- **m2** `docs/api-contract.md:69` WorkCard 列出 `updatedAt`、`legalDefaults`，但 `model.WorkCard`（`model.go:493-538`）与 `WorkDetail`（`:621-624`）都不返回这两个字段（`legalDefaults` 仅 PATCH 输入）。建议契约删除或实现补齐。
- **m3** `docs/docker-deployment.md:278` “0001→0009” 已过时（现为 0001→0013）。
- **m4** 设计文档陈旧句/段（§3.4）：`publish-model-redesign.md:1363` 兼容旧工具、`:683,1626` quality→issues 映射，与 P2 plan/api-contract 冲突；建议标注“已被 P2 plan 取代”。
- **m5** 历史验收/审计文档含旧 feedback 工具名且无 stale banner（§3.4）。
- **m6** `docs/agent-connect.md` P2 工具范围摘要缺 4 个真实工具：`yaji_list_issues`、`yaji_get_issue`、`yaji_list_issue_labels`、`yaji_admin_moderate_issue`（`web/public/llms.txt` 已全）；属摘要不完整，minor。
- **m7** `docs/verification/p2/README.md` “当前基线 / 待填写：20261201T1230-final” 已过时（后续已有 1245/1250/1300-final；仍待最终 SHA 新 runId）。
- **m8** `integration-runs/*/metadata.txt` 缺 gitCommit（§4.2 第 6 条）。
- 已核对无问题：迁移编号全部 0013（plan/handoff/redesign/registry）；`implementation-readiness.md` 已由 `2488f76` 补 P2 进度；`docs/web-layout.md:75`、`docs/agent-connect.md:36`、`web/public/llms.txt:74` 旧 feedback 均为“已删除”说明；`docs/publish-model-p2-plan.md` §9 门禁清单与 scripts 对应。

## 6. 签署建议与剩余风险

**本范围（迁移 0013 / 旧契约清理 / 文档一致）没有 blocker；但按当前证据不能签署 P2 整体门禁。** 建议 lead：
1. 先收口 HEAD 之后仍未提交的 `issues_handlers.go`/`reports_handlers.go` 等 task-12 修复并提交，再让 QA 在**最终 SHA** 生成新 runId；四门禁（e2e/mirror/migration/negative）齐全、`gitCommit` 与脚本树一致、failure/SKIP 计数为 0 或已解释。`20261201T1315-final` 的 migration REFUSED + mirror/negative 缺失必须在干净环境重跑。
2. `make test-integration` 新 run 记录 `gitCommit`（当前 PASS run 缺 SHA 字段），并在最终报告中引用该 run。
3. 裁决 m1（openCount 语义补进 api-contract；e2e 值断言已由 eb6c4bd 补齐）与 m2（WorkCard `updatedAt/legalDefaults` 契约漂移）；m3-m8 可在文档收口批处理。
4. 不接受复用 1245/1250/1300-final 的旧 SHA PASS；本轮评审发现的 B-1/B-2/B-3 证明旧 PASS 与当前代码无必然关系。

**剩余风险（已记录）：** ①openCount 语义未入契约且无值断言（中低）；②最终证据可复现性/result.txt 顺序（中）；③历史文档/设计文档旧 feedback 描述可能误导后续实施（低）；④0013 行数校验仅 NOTICE（低）。

## 7. 附录：证据与复现

**证据目录：** `docs/review/evidence/p2-review-pre-migration-20261201/`
- `checks-and-results-aff5672.txt`：vet/architecture/model/migrate/drill 命令与原始结果 + openCount 复核；
- `migration-drill-result-aff5672.txt` / `migration-drill-metadata-aff5672.txt`（gitCommit=aff5672）/ `migration-drill-checks-aff5672.txt`（57 项 check ID 与 PASS）；`migration-drill-*-c450fcd.txt`（收口 SHA 复跑，gitCommit=c450fcd）、`migration-drill-*-d73dd32.txt`（历史）；
- `migrate-tests-aff5672.log`、`migrate-tests-c450fcd.log`：隔离 PG 5/5 PASS 日志；
- `direct-psql-0013-rerun.txt`：0013 SQL 直接复跑两次 + 映射断言；
- `plan-vs-0013-diff.txt`：plan §1.2/§1.3 与 0013 机械对照（0 漂移）；
- `legacy-grep-audit.txt`：旧 feedback 残留 grep 与逐条分类；
- `qa-evidence-audit-aff5672.txt`：QA 四门禁证据 SHA/SKIP/缺口审计；
- `opencount-sql-check-aff5672.txt`：openCount SQL 语义独立验证。

**复现核心命令（在 worktree 根执行）：**
```bash
cd backend && go vet ./...
YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
# 隔离 PG（示例：一次性 docker postgres:16-alpine，随机端口/库，结束 docker rm -f）
YAJI_TEST_DATABASE_URL='postgres://review:***@127.0.0.1:<port>/yaji_review?sslmode=disable' \
  go test ./internal/migrate -count=1 -v -run 'TestMigration0012|TestMigration0013'
cd .. && for sha in aff5672 c450fcd; do YAJI_P2_EVIDENCE_ROOT=/tmp/p2-review-evidence \
  YAJI_P2_RUN_ID=p2-review-$sha bash scripts/p2-migration-drill.sh; done
```
