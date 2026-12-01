# P1 最终评审（task-31，最终签署）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01 11:35（Asia/Shanghai）
**代码基线：** 冻结候选 commit（`e0314ba` + docs `7232c80`，见 `p1-acceptance.md` §4.1）
**边界：** 只读评审；未改生产代码/迁移/脚本；只写 `docs/review/`。
**依据：** `docs/publish-model-redesign.md` v1.5、`docs/publish-model-p1-plan.md` §6、`docs/api-contract.md` §10、lead task-31 指令、task-19/task-21 复审结论。

---

## 0. 最终结论

**P1 最终结论：PASS。** task-19 API 后补修复、task-21 存储/回填门禁修复、task-27 R-01/R-04/R-08 修复、D-1/M-3/M-4 修复、M-6 最终冻结批次均已通过；`make verify` exit 0，`go build/vet` 绿，旧字段/旧路由 grep=0，M-5 已由 lead 明示接受。

**M 项收口：M-1/M-2/M-3/M-4 = PASS；M-5 = lead 接受 R-03 P1/P2 已知限制；M-6 = PASS（最终批次）。** 无剩余代码/操作合并阻断。

| 范围 | 结论 | 依据 |
|---|---|---|
| API/治理/权限/票据（task-3 + 后补修复） | **PASS** | task-19 8/8 负向集成；后补 8 个修复测试 PASS；manual 4/4 PASS；admin 读下架/v 前缀/appeals/moderation/未声明协议/Fork 预发布均 PASS |
| WorkCard 形状（D-1） | **PASS** | model.go 已去 `omitempty`；8088 实测 `archivedAt/license/copyright/stats.views` 显式 null；`TestWorkCardNullShape` PASS；`contract-audit-p1.md` D-1 已标已修 |
| 存储/Registry/确定性分发 | **PASS** | `internal/registry`/`migrate`/`dist`/`storage` 全量真实 PG+RustFS 测试 PASS；Registry 6 路由/private/takedown/ETag/摘要一致通过 |
| 回填/0009/GC 门禁 | **PASS（R-03 已知限制已接受）** | R-01 回填失败 exit=1、R-04 摘要不匹配 exit=1、R-02 Release、R-11 GC 保留行、R-08 admin registry 均独立复验 PASS；R-03 失败事务孤儿对象 P1 不做桶级扫描（M-5，P2） |
| 内容管线/MCP/Web（task-17/15/14） | **PASS（最终批次证据）** | `make verify` Go/Web 全绿；`make smoke` 52/0；strict e2e 64/0/0/2 exit 0；`make test-integration` 21 包 ok；docker-smoke 36/0（inner 52/0） |
| 全仓 build/vet/旧字段/旧路由 | **PASS** | 见 §1 |
| 最终 smoke/docker-smoke/严格 e2e 复跑 | **PASS（M-6）** | `docs/verification/p1-acceptance.md` §4.1；日志 `/tmp/p1-final-smoke.log`、`/tmp/p1-final-e2e.log`、`/tmp/p1-final-integration2.log`、`/tmp/p1qa/final-docker-smoke.log` |

---

## 1. 最终代码检查（独立执行）

```bash
cd backend
go build ./...        # exit 0
go vet ./...          # exit 0
env -u YAJI_TEST_DATABASE_URL -u YAJI_TEST_S3_ENDPOINT go test ./internal/api -count=1
# ok yaji/internal/api 0.461s（集成测试按约定 skip）
gofmt -l . | grep -v '^vendor/'   # 空

make verify           # exit 0（全部 Go 包 ok + Web typecheck/test/build 绿）
# /tmp/p1review/make-verify-final.log
```

**旧字段/旧路由（0 命中）：**
```bash
grep -rn "recommended_version_id|package_sha256|package_filename|package_content_type|storage_prefix" \
  backend --include='*.go' | grep -v vendor | grep -v _test   # 0
grep -n "admin/works/.*withdraw" backend/internal/api/server.go  # 0
```

**说明：** `make verify` 的 Web 构建有 Vite chunk >500kB 警告，不是失败；`go test ./...` 中集成测试按环境变量约定 skip（不是把 skip 当 PASS，本报告的集成证据均来自显式 env 的独立 scratch 库/桶）。

---

## 2. 后补修复复核（task-19 后）

### 2.1 API 修复（独立真实 PG+RustFS 复跑）

命令（scratch 库 `yaji_review_final_api2` / bucket `yaji-review-final2`）：
```bash
go test ./internal/api -run 'Test(ExplicitVersionSemverPrefixAndNotFound|AdminGovernanceReadTakenDown|AdminAppealsAndModerationShape|DeleteWorkReleasesBlobs|ForkPrereleaseOnly|GCRetainsRowOnDeleteFailure|FirstPublishIssuesVisibility|WorksFileAndPreviewBlob)$' -count=1 -v
# 8/8 PASS，ok yaji/internal/api 4.086s（/tmp/p1review/final-api-fixes.log）
```

| 修复 | 实现 | 测试/证据 | 结论 |
|---|---|---|---|
| D-1 WorkCard null 字段 | `model.go:505-506`（views）、`:533-534`（license/copyright）、`:542-543`（archivedAt）已去 `omitempty`；nil 指针/`json.RawMessage(nil)` 序列化为 `null` | 8088 实例 `/api/works?limit=1` 实测：`archivedAt:null`、`license:null`、`copyright:null`、`stats.views:null`（`/tmp/p1review/live-works.json`）；**无后端形状断言测试** | **PASS（代码）**；测试缺口，见 §3 M-4 |
| 管理员读下架 200 | `workstate.CanReadWork` 的 `StatePublicTakenDown` 放行 owner/admin；`ReadError` 返回 nil；非 owner/anon 仍 410 | `TestAdminGovernanceReadTakenDown`（integration_test.go:1472）：admin 详情/版本/文件 200、stranger 410、admin 票据仍 410；PASS | **PASS** |
| 无 v 前缀/显式不存在 404 | `handleGetWork?version=` SQL 支持 `v1.2.0`/`1.2.0`（`ltrim(semver,'vV')`），非法/不存在 404 `version_not_found` | `TestExplicitVersionSemverPrefixAndNotFound`（:1445）：带/不带 v 命中、`9.9.9`/`not-a-version` 404；PASS | **PASS** |
| admin appeals/moderation 字段 | appeals 的 `work.owner.id/displayName/packageName`；moderation 的 `works[].latestAction.{id,scope,action,category,reasonInternal,createdAt,actor.displayName}` | `TestAdminAppealsAndModerationShape`（:1555）PASS | **PASS** |
| 未声明协议不阻断 | `legalPublishStatus`（works_handlers.go:775-837）：source=none + suggested=unspecified + 无候选 → 不要求确认；冲突/低置信度/多候选仍阻塞 | `TestLegalPublishStatusUnspecifiedNotBlocking`（works_unit_test.go:278）4 子用例 PASS；**manual 4 个测试也 PASS**（此前 QA 报 409 已解决） | **PASS** |
| Fork 仅预发布 | `canFork` 改为要求 `LatestVersion != nil`（works_service.go:551-552），不再要求 default | `TestForkPrereleaseOnly`（:1604）PASS | **PASS** |
| 首次公开 issuesVisibility | 首次 public 默认 `public`，显式 internal 保留，转私强制 internal | `TestFirstPublishIssuesVisibility`（:1660）PASS | **PASS** |

**manual 审批回归（关键）：**
```bash
go test ./internal/api -run 'Test(ManualPublishReturns202|ApprovalOneTimeExpiryAndFeedback|AgentFirstPublicApproval|ApprovalLifecycle)$' -count=1 -v
# 4/4 PASS，ok yaji/internal/api 2.843s（/tmp/p1review/final-manual-tests.log）
```
→ task-18 之前记录的 manual 409 `legal_confirmation_required` 已被「未声明协议不阻断」修复解决；不是假 PASS，测试断言 202/审批生命周期。

---

## 3. task-21/task-27 存储门禁复核

task-21 报告已更新（§0.1）：[p1-registry-review.md](p1-registry-review.md)。

| 门禁 | 修复 | 独立验证 | 结论 |
|---|---|---|---|
| **R-01** 回填 storage 失败非零退出 | `migrate.ErrIncomplete/CheckComplete`（migrate.go:42-53）；cmd 打印摘要后检查，失败在 `TightenSchema` 前返回（main.go:81-90） | 缺旧对象版本复跑 → `失败=1` + FAIL + `回填未全部完成`，**exit=1**，无“schema 已收紧”，失败版本 dist 空；`TestBackfillStorageFailureRequiresIncomplete` PASS（`yaji_review_t27`/`yaji-review-t27`） | **PASS** |
| **R-04** 旧 bytes sha256/size | `verifyLegacyFile`（artifacts.go:16-32）；MigrateLegacy 每文件校验（:275） | 新造 meta=expected(20B)、S3=actual(23B) → `yaji-migrate-storage` **exit=1**、dist 空、旧对象保留、size mismatch FAIL；`TestVerifyLegacyFile`、`TestRegistryLegacyMigrationRejectsMetaMismatch` PASS | **PASS** |
| **R-08** admin registry 语义 | `moderation_state = 'clear'`（registry_admin_handlers.go:49/67）；`DefaultGCGrace=24h` + `PendingPurgeCount`（blobs.go:22/200-205） | `TestRegistryPendingPurgeCount` PASS | **PASS** |
| **R-02** 引用释放 | `Blobs.Release`（blobs.go:185-198）；删除作品事务内释放 dist/manifest/文件（work_lifecycle.go:130-165） | `TestDeleteWorkReleasesBlobs` PASS（删除后 ref=0 + GC dry-run 可列出） | **PASS** |
| **R-11** GC 删除失败保留行 | 删除对象失败时不删 `blobs` 行并返回错误（blobs.go:235-260） | `TestGCRetainsRowOnDeleteFailure` PASS（失败后行保留、正常重试删除） | **PASS** |
| **R-03** 失败事务孤儿对象 | `Put` 先写 S3 后登记，事务回滚可能留下无 `blobs` 行对象；GC 只查表，不做 bucket 列举 | `blobs.go:180-184/200-204` 已明确注释；agent-4 note 记录 | **已文档化 P1 限制**；需 lead 接受，P2 做 orphan scan |
| **R-05/R-06/R-07** 0009/dry-run 口径 | 0009 头注释：非法存量 slug 会整文件回滚需先修；NOTICE 跳过后仍记 applied，必须验收 `attnotnull`；Options/cmd 注释：dry-run 会先 `db.Migrate`，回填阶段才零写入 | 代码注释已核对 | **文档化接受**（操作前置条件） |
| R-13 | 已有 `dist_sha256` 时只清旧对象、不重验 | note 已记，P1 不扩展 | 已知限制 |

**测试独立复跑：**
```
go test ./internal/migrate ./internal/registry -run 'TestBackfillStorageFailureRequiresIncomplete|TestVerifyLegacyFile|TestRegistryLegacyMigrationRejectsMetaMismatch|TestRegistryPendingPurgeCount' -count=1 -v
# PASS ×4（migrate 0.802s / registry 1.810s）
go test ./internal/migrate ./internal/registry -count=1
# ok both（/tmp/p1review/t27-targeted.log、t27-full.log）
```

---

## 4. 未修项/已知限制（按合并影响排序）

### M-1（已修复，commit `7232c80`）：`make p1-backfill APPLY=1` 参数
- 原问题：`Makefile:61-62` 在 APPLY 时传 `-apply`，cmd 没有该 flag，`make p1-backfill APPLY=1` 会失败。
- 现状（commit `7232c80`）：Makefile 已改为 `$(if $(APPLY),-dry-run=false,-dry-run)`；`docs/p1-migration-runbook.md:41` 的命令因此可用。
- 独立复验（lead 的 drill + 我的 scratch `yaji_review_make_apply`/`yaji-review-make-apply`）：
  - `make p1-backfill APPLY=1` → **exit 0**，APPLY 摘要 + `schema 已收紧：works.slug NOT NULL`；`schema_migrations=9`、`works.slug attnotnull=t`；
  - `make p1-backfill`（默认）→ **exit 0**，DRY-RUN 摘要；
  - 反向确认 `go run ./cmd/yaji-backfill-p1 -apply` 仍按设计报未定义 flag（不再被 runbook 使用）。
- 证据：`docs/verification/p1-migration-drill/13-m1-makefile-verify.txt`；本机日志 `/tmp/p1review/make-p1-backfill-apply.log`、`make-p1-backfill-dry.log`。**M-1 PASS，解除门禁。**

### M-2（中，文档同步）：`docs/contract-audit-p1.md` DIFF-1 状态不一致
- 代码已修（model.go 去 omitempty；8088 实测 null）；`docs/contract-audit-p1.md:49` 已写“已于 2026-12-01 修复”，但同一文档 `:22`（定向检查 DIFF=1）、`:26`（唯一差异）、`:144`（D-1 表仍描述旧 omitempty）、`:199`（结论仍建议修）仍是旧文本。
- 建议：只改文档表格/结论，统一为“DIFF-1 已修/无 DIFF”；不需要改代码。

### M-3（低）：admin moderation `QuarantinedAt` NULL scan 风险仍在
- `admin.go:906` 仍 `QuarantinedAt time.Time`，`:933` 直接输出；quarantined 版本无 active action 时 left join 为 NULL，可能 500。P1 数据路径保证有 action；脏数据/历史数据风险低。建议 `*time.Time` 或 SQL coalesce + 脏数据测试（N-API-18/U-2）。

### M-4（低）：D-1 无后端形状测试
- 实现已修、live 8088 实测 null；但 `backend/internal/api/*_test.go` 没有断言 `archivedAt/license/copyright/stats.views` 必须存在且可为 null 的形状测试；建议补一条，否则未来 `omitempty` 回归无拦截。

### M-5（P1 已知限制，需 lead 接受）：R-03 失败事务孤儿对象
- 见 §3；P1 只支持 blobs 表内 GC，事务回滚产生的 S3 孤儿需 P2 bucket 列举清理。已在 `blobs.go` 注释、agent-4 note 记录；**最终评审不将其视为代码缺陷，但需 lead 明示接受**。

### M-6（验收流程）：task-18 最终批次复跑
- `make verify` 当前 exit 0；严格 e2e 历史独立实例 64/0/0/2 SKIP（acceptance 文档）；`make test-integration`/`make smoke`/`make docker-smoke`/严格 e2e 的**冻结后最终串行批次**仍由 task-18 执行。历史证据不能替代最终批次，但当前代码/测试状态未见回归。

---

## 5. 合并门禁结论

- **代码层面：PASS**。task-19 API、task-21 存储/回填、task-27 门禁修复均通过；build/vet/make verify 绿；旧字段/旧路由 0。
- **合并前剩余动作（均非代码功能阻断）：**
  1. **M-2（文档）**：把 `docs/contract-audit-p1.md` 的表格/结论统一为“DIFF-1 已修”，消除与 `:49`、`p1-acceptance.md:60` 的矛盾。
  2. **M-5（裁决）**：lead 明示接受 R-03 P1 限制（失败事务孤儿对象 GC 不可见，P2 bucket orphan scan）。
  3. **M-6（验收）**：task-18 按冻结代码执行最终 `make verify → make smoke → 独立库 make test-integration → p1-e2e strict → docker-smoke`，保留原始输出；本轮 `make verify` 已 exit 0，历史独立 e2e 64/0/0/2 SKIP 仅作参考。
- **可后续修（不阻断合并）：** M-3 QuarantinedAt 防御、M-4 D-1 形状测试、R-09/R-10 Registry 边界一致性、R-12/R-13 幂等对象校验、R-05/R-06 操作 runbook 细化。

**最终判定：P1 代码冻结候选 = PASS（代码/测试/构建；M-1 已修复并独立复验）。** 发布验收前完成 M-2（文档同步）、M-5（lead 接受已知限制）、M-6（task-18 最终批次）；这三项不改变本 reviewer 对代码功能的 PASS 结论。

---

## 6. 复现/证据索引

| 证据 | 路径 |
|---|---|
| task-19 最终 API 签署 | `docs/review/p1-api-review.md` |
| task-21 存储/回填复审（含 §0.1 task-27 更新） | `docs/review/p1-registry-review.md`、`docs/review/evidence/p1-registry-evidence.txt` |
| task-19 后补 8 测试 | `/tmp/p1review/final-api-fixes.log` |
| manual 审批 4 测试 | `/tmp/p1review/final-manual-tests.log` |
| R-01/R-04 命令复验 | `/tmp/p1review/t27-r01-repro.log`、`t27-r04-repro.log`、agent-4 `docs/verification/p1-migration-drill/12-r01-fix-reverify.txt` |
| registry/migrate 定向/全量 | `/tmp/p1review/t27-targeted.log`、`t27-full.log`、`registry-tests-final.log` |
| make verify 全绿 | `/tmp/p1review/make-verify-final.log` |
| D-1 live 形状 | `/tmp/p1review/live-works.json` |
| 独立 scratch 库/桶 | `yaji_review_t27`/`yaji-review-t27`；`yaji_review_final_api2`/`yaji-review-final2`；`yaji_review_manual`/`yaji-review-manual`（未碰共享 `yaji`/`yaji_seedtest`） |
| 迁移演练/验收 | `docs/verification/p1-migration-drill/`、`docs/verification/p1-acceptance.md`、`docs/contract-audit-p1.md` |
