# P1 最终评审（task-31，最终签署）

> **STATUS: REJECTED / VOID（2026-12-01 独立评审后）**：独立评审对候选签署 **REJECT**；本文件的历史 PASS 与旧验收结论**全部作废**，不得作为合并/发布依据。整改与逐项复评见 [p1-independent-review-remediation.md](p1-independent-review-remediation.md)；task-32 仅完成其中 7 项复评，P1 整体仍为 REJECT，待全部 P0/P1 清零后重新整体复评。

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
| D-1 WorkCard null 字段 | `model.go:505-506`（views）、`:533-534`（license/copyright）、`:542-543`（archivedAt）已去 `omitempty`；nil 指针/`json.RawMessage(nil)` 序列化为 `null` | 8088 实例 `/api/works?limit=1` 实测：`archivedAt:null`、`license:null`、`copyright:null`、`stats.views:null`（`/tmp/p1review/live-works.json`）；`TestWorkCardNullShape` 独立 PASS（works_unit_test.go:329-344） | **PASS** |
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

## 4. M 项收口（最终状态）

### M-1（已修复，commit `7232c80`）：`make p1-backfill APPLY=1` 参数
- 原问题：`Makefile:61-62` 在 APPLY 时传 `-apply`，cmd 没有该 flag，`make p1-backfill APPLY=1` 会失败。
- 现状（commit `7232c80`）：Makefile 已改为 `$(if $(APPLY),-dry-run=false,-dry-run)`；`docs/p1-migration-runbook.md:41` 的命令因此可用。
- 独立复验（lead 的 drill + 我的 scratch `yaji_review_make_apply`/`yaji-review-make-apply`）：
  - `make p1-backfill APPLY=1` → **exit 0**，APPLY 摘要 + `schema 已收紧：works.slug NOT NULL`；`schema_migrations=9`、`works.slug attnotnull=t`；
  - `make p1-backfill`（默认）→ **exit 0**，DRY-RUN 摘要；
  - 反向确认 `go run ./cmd/yaji-backfill-p1 -apply` 仍按设计报未定义 flag（不再被 runbook 使用）。
- 证据：`docs/verification/p1-migration-drill/13-m1-makefile-verify.txt`；本机日志 `/tmp/p1review/make-p1-backfill-apply.log`、`make-p1-backfill-dry.log`。**M-1 PASS，解除门禁。**

### M-2（已修复）：`docs/contract-audit-p1.md` DIFF-1 已标已修
- `docs/contract-audit-p1.md:22` 已改为 `定向检查 DIFF（非阻断） 0（原 D-1 已修复）`；`:26` 明确“没有发现阻断差异，D-1 已于 2026-12-01 修复”；`:49` 标“已修复”；`:144` D-1 行标“已修复 2026-12-01”；`p1-acceptance.md:60` 同步。
- 仅 §6 第 2 条仍保留“建议修掉”的历史措辞（D-1 行本身已标历史记录），属非阻断文档 nit，建议顺手统一为“已修复”；**不影响 P1 PASS**。

### M-3（已修复）：`QuarantinedAt *time.Time`
- `admin.go:906` 已改 `QuarantinedAt *time.Time`；`:933` 注释“无 active action 的脏数据为 null，不 panic”。N-API-18/U-2 关闭。

### M-4（已修复）：WorkCard 形状测试
- 新增 `TestWorkCardNullShape`（`works_unit_test.go:329-344`），断言 `archivedAt/license/copyright/stats.views` 显式 `null`；独立执行 `go test ./internal/api -run TestWorkCardNullShape` → **PASS**（ok 2.669s）。

### M-5（lead 明示接受）：R-03 失败事务 S3 孤儿对象
- lead 已明示接受 P1 不做桶级列举清理（P2 补），已写入 `docs/verification/p1-acceptance.md` §3 风险 #7；`blobs.go` 注释、agent-4 note 同步。P1 仅处理 blobs 表内 `ref_count=0` 对象；R-02 Release/R-11 GC 保留行已通过测试。

### M-6（PASS）：最终冻结批次已完成
- `make verify` **exit 0**（Go 全包 + Web typecheck/test/build）。
- `make smoke`（最终实例 8088，新库 `yaji_p1_final`/新桶 `yaji-p1-final`）**PASS 52 / FAIL 0，exit 0**。
- strict e2e（同最终实例）**PASS 64 / FAIL 0 / PEND 0 / SKIP 2，exit 0**（SKIP 为 Issues/P2 与旧对象物理审计）。
- `make test-integration`（真实 PG+RustFS，串行）**exit 0，21 包 ok**。
- `make docker-smoke`（18080/18081，最终镜像）**PASS 36 / FAIL 0，exit 0（inner yaji-smoke 52/0）**；Docker 栈标准端口/新卷/seed 16/19 通过。
- 证据：`docs/verification/p1-acceptance.md` §4.1；`/tmp/p1-final-smoke.log`、`/tmp/p1-final-e2e.log`、`/tmp/p1-final-integration2.log`、`/tmp/p1qa/final-docker-smoke.log`。

---

## 5. 合并门禁结论

- **代码/构建/测试：PASS。** task-19 API、task-21 存储/回填、task-27 R-01/R-04/R-08、D-1/M-3/M-4 全部通过；`go build/vet` 绿、`make verify` exit 0；旧字段/旧路由 0。
- **M-1（APPLY 参数）：PASS**（commit `7232c80`，独立 `make p1-backfill APPLY=1` exit 0、schema=9、slug NOT NULL）。
- **M-2（契约审计文档）：PASS**（DIFF-1 已标已修；仅 §6 历史措辞建议统一）。
- **M-3（QuarantinedAt）：PASS**（`*time.Time`，脏数据 null 不 panic）。
- **M-4（WorkCard 形状测试）：PASS**（`TestWorkCardNullShape` 独立 PASS）。
- **M-5（R-03 孤儿对象）：lead 已明示接受 P1/P2 限制**，验收文档 §3 风险 #7 已记录；P1 不阻断。
- **M-6（最终冻结批次）：PASS**（verify 0 / smoke 52-0 / strict e2e 64-0-0-2 / test-integration 21 包 / docker-smoke 36-0）。
- **后续不阻断项：** R-09/R-10 Registry 边界一致性、R-12/R-13 幂等对象校验、R-05/R-06 runbook 细化、`contract-audit-p1.md` §6 历史措辞；均 P2/低风险。

**最终判定：P1 PASS。** 没有剩余代码/操作合并阻断；M-5 为 lead 已接受的 P1 已知限制（失败事务 S3 孤儿对象桶级扫描留 P2）。建议按 lead 计划提交冻结候选。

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
| M-1 APPLY 复验 | `docs/verification/p1-migration-drill/13-m1-makefile-verify.txt`；`/tmp/p1review/make-p1-backfill-apply.log`、`make-p1-backfill-dry.log` |
| M-4 WorkCard 形状测试 | `backend/internal/api/works_unit_test.go:329-344`；`go test ./internal/api -run TestWorkCardNullShape` PASS |
| M-6 最终批次 | `docs/verification/p1-acceptance.md` §4.1；`/tmp/p1-final-smoke.log`、`/tmp/p1-final-e2e.log`、`/tmp/p1-final-integration2.log`、`/tmp/p1qa/final-docker-smoke.log` |
| D-1 live 形状 | `/tmp/p1review/live-works.json` |
| 独立 scratch 库/桶 | `yaji_review_t27`/`yaji-review-t27`；`yaji_review_final_api2`/`yaji-review-final2`；`yaji_review_manual`/`yaji-review-manual`（未碰共享 `yaji`/`yaji_seedtest`） |
| 迁移演练/验收 | `docs/verification/p1-migration-drill/`、`docs/verification/p1-acceptance.md`、`docs/contract-audit-p1.md` |
