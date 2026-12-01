# P1 API 权限/治理/票据复审（task-19 最终签署）

**评审人：** agent-1（reviewer，只读评审）
**任务：** task-19（task-3 最终签署）· **状态：FINAL**
**依据：** task-3 complete（revision 6）、设计 §3.2/§3.4/§3.5/§3.6/§5.4、api-contract §10、lead 裁决 D-01..D-08
**评审时间：** 2026-12-01 10:52（Asia/Shanghai）
**边界：** 只读评审；未改生产代码；只写 `docs/review/`；git 未提交（由 lead 统一提交）。

**task-3 完成哈希（最终）：**

| 文件 | sha256 |
|---|---|
| `backend/internal/api/works_handlers.go` | `ef7f714bfb39bbd56bbbd86a71855d6c9f95a9fed53cfffc513adada9075a11d` |
| `backend/internal/api/works_service.go` | `5190da325788798d6e30053d271d623039b90ba7c9013c2253b5a2c85dd5abee` |
| `backend/internal/api/works_access.go` | `a2966f51116c9acf9bb637bbfd615b5dd76a435d9036ae2e895a96fb7448be68` |
| `backend/internal/api/work_lifecycle.go` | `5c88b573e3d1649efd1f4b72fe10690c67691e576ee44d3a3fb60e379c60ba7e` |
| `backend/internal/api/admin.go` | `33b99608f5d2ff9c3eab15d4aef61641c157cc9c07fbef9726ffda19a4ab65c3` |
| `backend/internal/api/approvals.go` | `7f5d5a86e6baf10e17d68736a5609647d932eb815d3c07797a42eca97dfabf29` |
| `backend/internal/api/feedback.go` | `632e0b59c8785cfce7acea00e337971b4bf6c98e182b057e53d683acf4f23bda` |
| `backend/internal/preview/server.go` | `09649d296cf97f5bc57995e90ff92be9a3140772fc9a6bb1c2254fa6c00b61e5` |
| `backend/internal/api/integration_test.go` | `9251afd777b3dbc6fd750ec1b207f4673a8b82f5b0f950aba0fd1420fd5bbe47` |

---

## 0. 最终结论

### PASS（task-3 功能范围）

默认公开 200/manual 202；公开需已发布版本；默认/最新指针同事务 `for update` 全量重算；固定版不回退；预发布切换；归档只读（200+徽标、写 409、不撤票、解档/删除允许）；下架立即 410/404、发现流消失、票据签发/兑换拒绝、owner 详情与文件清单、恢复回原状态并清三字段；单版下架=quarantined、withdrawn 不可复活；作品级收藏与旧 `versionId` 400；反馈写守卫 409；N1 旧列 SQL 清零；旧 admin withdraw 路由删除；错误码主干符合 §10.1；负向集成测试全部真实通过。

### 未修/延后（不影响 task-3 签署，但列入合并门禁）

| ID | 级别 | 问题 | 位置 |
|---|---|---|---|
| U-1 | 中 | **admin moderation 的下架计数仍统计全部 `taken_down`（含从未公开的私有作品），列表已按 `ever_public` 过滤 → 计数与列表不一致** | `admin.go:807-815`（计数）vs `:819`（列表 `and ever_public`） |
| U-2 | 中 | **N-API-18 未修**：`handleAdminModeration` 的 `QuarantinedAt time.Time` 来自 `left join` 治理动作；脏数据（quarantined 无 active action）扫 NULL 会 500 | `admin.go:882`、`:909` |
| U-3 | 低（P2） | 首次公开未把 `issues_visibility` 置 public（P1 无 Issues，P2 前置） | `works_handlers.go:599-601`（auto） |
| U-4 | 低 | `CanFork` 要求 `DefaultVersionID != nil`，但 Fork API 允许 published 预发布（仅有预发布时能力位与 API 不一致） | `works_service.go:547-548`；`works_handlers.go:1414-1417` |
| U-5 | 跨任务 | 下载票据 `sha256` 在 dist 未生成时为空串；`packageSize` 仍读旧 package key；普通上传尚未接 `PersistVersionArtifacts` | `works_access.go:287-299`；跨 task-17/task-8 |
| U-6 | 跨任务 | `kind_mismatch`/`invalid_license`/`no_stable_version`/`no_prerelease` 等错误码依赖 task-17/包解析接线 | task-17/task-24 |
| U-7 | 已接受 | 未知 PATCH 字段静默忽略（lead 已裁决可接受；已删字段仍 `400 field_removed`） | `works_handlers.go:357-363` |

### 合并门禁（P1 整体，不针对 task-3 单独）

1. **全仓 build/vet 绿**：task-3 完成时（10:33 前后）`go build ./...`、`go vet ./...`、`go test ./internal/api`（无集成 env）为绿；**当前工作区**因 task-17/24 在途新增 `internal/versionpipe`（`resolveLegal` 未定义）、`internal/api/version_pipeline.go`（`KindHint` 未定义）及 task-15 `mcp_backend.go` 在途编辑而瞬时红，属并行任务未收口，**不是 task-3 缺陷**。合并前必须恢复全仓绿（lead/task-17/15/24 收口后复核）。
2. **U-1/U-2 修复或显式接受**：admin moderation 计数与列表同口径；`QuarantinedAt` 改 `*time.Time` 或 `coalesce`。
3. **N1 门禁保持**：`grep -rn "recommended_version_id|package_sha256|package_filename|package_content_type|storage_prefix" backend --include='*.go' | grep -v vendor | grep -v _test` = 0（本次已 0）。
4. 旧 admin withdraw 路由不得回流：`server.go` 仅保留所有者 `/api/works/{id}/versions/{vid}/withdraw`，无 `/api/admin/.../withdraw`。
5. task-17 完成后重跑 `TestP1DefaultLatestPrereleaseResolution`/`TestP1TarballAndRegistry`/`TestP1KindDetectionFixtures`、`make test-integration`；task-18 的 smoke/docker-smoke/P1 e2e 作为最终验收证据。

---

## 1. 逐项 PASS/FAIL（最终）

| # | 验收点 | 最终结论 | 证据 |
|---|---|---|---|
| 1 | 默认公开 200，无 202；manual 202 | **PASS** | auto `works_handlers.go:564-601`；manual `:595-597`；`TestDefaultPublishImmediateAndFieldRemoved`、`TestManualPublishReturns202`（真实 PG+RustFS PASS） |
| 2 | 公开需 published，`no_published_version` | **PASS** | `works_handlers.go:578-590`（`workstate.PublicVisibilityError`）；`TestPublicRequiresPublishedVersion` PASS |
| 3 | default/latest 同事务 `for update` 全量重算 | **PASS** | `works_service.go:209-239`；发布/撤回/改预发布/隔离/恢复/Fork 均在 tx 调用（`works_handlers.go:1190`、`:1269`、`:1374`、`:1519`；`admin.go` quarantine/restore） |
| 4 | 固定版不回退 | **PASS** | `works_handlers.go:226-228`；`TestP1DefaultLatestPrereleaseResolution`（撤回后固定版 404）PASS |
| 5 | 预发布 | **PASS** | `works_handlers.go:1328-1337`、`:1372`；`TestP1DefaultLatestPrereleaseResolution` PASS |
| 6 | 归档 200+徽标、写 409、票据不撤、解档/删除 | **PASS** | `work_lifecycle.go:19-99`；写守卫 `works_handlers.go:373/931`；`TestArchiveReadOnlyAndBookmark` PASS |
| 7 | 下架 410/404、发现流消失、票据签发/兑换拒绝、owner 文件清单、恢复原状态 | **PASS** | 下架 `admin.go:155-235`；发现流 `works_handlers.go:109/113/115`；票据签发 `works_access.go:341-376`；兑换 `transfers.go:855-871`、`preview/server.go:122-131`；`TestGovernanceTakedownRestoreAppeal` PASS |
| 8 | 单版下架=quarantined；withdrawn 不可复活 | **PASS** | `workstate/guard.go:205-224`；`admin.go:407-421`（仅 published）、`:487-520`（仅 quarantined）；`TestVersionQuarantineAndRestore`、`TestGovernanceNegativeGuards` 的 withdrawn/ready 用例 PASS |
| 9 | 作品级收藏；显式 versionId 400 invalid | **PASS** | `works_access.go:67-101`；`TestArchiveReadOnlyAndBookmark` 断言 400 invalid PASS |
| 10 | 错误码 §10.1 | **PARTIAL（主干 PASS）** | field_removed/slug_taken/slug_locked/kind_pending/legal_confirmation_required/no_published_version/work_archived/work_taken_down/work_quarantined/version_not_found 已实现；kind_mismatch/invalid_license/no_stable/no_prerelease 依赖 task-17/包解析（U-6） |
| 11 | N1 旧列 SQL 清零 | **PASS** | 见 §5 grep=0（仅 field_removed 字符串） |
| 12 | 反馈写守卫 409 | **PASS** | `feedback.go:149-152`；`TestFeedbackStopsWhenArchived` PASS |
| 13 | 预览站兑换双侧 | **PASS** | `preview/server.go:122-149` 每次兑换校验 taken_down/私有/绑定 |
| 14 | 下载票据兑换双侧 | **PASS** | `transfers.go:855-871` taken_down 410/404（优先于票据撤销）；`:874-885` 版本非 published 404；`TestGovernanceNegativeGuards` 下架后旧预览/下载票据 410 PASS |
| 15 | 恢复三字段一致（D-07） | **PASS** | `admin.go:327-334`（事务清三字段）；`TestGovernanceNegativeGuards` DB 断言 `state=clear, taken_down_at=nil, action_id=nil` PASS |
| 16 | restore actionId 归属 | **PASS** | `admin.go:309-320`（work）、`:484-497`（version）；`TestGovernanceNegativeGuards` 错 actionId 409 / 已撤销 409 PASS |
| 17 | 审计/operationId | **PARTIAL（可接受）** | 成功/治理拒绝路径多数已审计；`TestGovernanceTakedownRestoreAppeal` 断言 audit success；普通 guard 失败的 denied 审计仍有遗漏（非阻塞） |
| 18 | 旧 admin withdraw 路由 | **PASS（已删除）** | `server.go:116` 仅所有者 withdraw；无 `/api/admin/.../withdraw` |

---

## 2. 负向测试独立复跑（真实 PG+RustFS）

**命令（独立 scratch 库 `yaji_review_api_final` + bucket `yaji-review-api`，未动共享库）：**
```bash
cd backend
YAJI_TEST_DATABASE_URL=postgres://yaji:***@127.0.0.1:55432/yaji_review_api_final?sslmode=disable \
YAJI_TEST_S3_ENDPOINT=http://127.0.0.1:59000 YAJI_TEST_S3_BUCKET=yaji-review-api ... \
go test ./internal/api -run 'Test(PublicRequiresPublishedVersion|ManualPublishReturns202|GovernanceTakedownRestoreAppeal|VersionQuarantineAndRestore|FeedbackStopsWhenArchived|GovernanceNegativeGuards|ArchiveReadOnlyAndBookmark|DefaultPublishImmediateAndFieldRemoved)$' -count=1 -v
```
结果（原始日志 `/tmp/p1review/api-final-negative.log`）：
```
--- PASS: TestDefaultPublishImmediateAndFieldRemoved (3.06s)
--- PASS: TestArchiveReadOnlyAndBookmark (0.83s)
--- PASS: TestPublicRequiresPublishedVersion (0.36s)
--- PASS: TestManualPublishReturns202 (0.63s)
--- PASS: TestGovernanceTakedownRestoreAppeal (0.90s)
--- PASS: TestVersionQuarantineAndRestore (0.59s)
--- PASS: TestFeedbackStopsWhenArchived (0.63s)
--- PASS: TestGovernanceNegativeGuards (1.60s)
ok yaji/internal/api 9.196s
```

**`TestGovernanceNegativeGuards`（`integration_test.go:1218-1358`）逐项覆盖：**
1. withdrawn 版本 restore → 409（`:1227-1237`）；
2. ready 版本 takedown → 409（`:1239-1246`）；
3. 错归属/已撤销 actionId restore → 409（`:1248-1275`）；
4. 恢复后 DB 三字段清零断言（`:1276-1290`）；
5. 私有作品 `issuesVisibility=public` → 400 `invalid`（`:1292-1300`）；
6. 下架后旧预览/下载票据 → 410；归档后旧预览票据 → 200（`:1302-1334`）；
7. 非 owner 读下架作品 410、owner 200 + 治理/申诉信息（`:1336+`）。

**其他新增覆盖：** `TestPublicRequiresPublishedVersion`（无 published 公开 409）、`TestManualPublishReturns202`（manual 202）、`TestGovernanceTakedownRestoreAppeal`（下架/恢复/申诉）、`TestVersionQuarantineAndRestore`（隔离/恢复/指针回退）、`TestFeedbackStopsWhenArchived`（反馈 409）。**测试不是只断言 200：关键用例断言 `error.code`/DB 字段/票据状态。**

---

## 3. 已确认修复（滚动阻塞 → 最终）

| 原问题 | 最终代码证据 | 验证 |
|---|---|---|
| withdrawn 恢复 500/违反 D-02 | `workstate/guard.go:214-224` 仅 quarantined；`Versions: VersionWithdrawn {}`；`admin.go:505-506` WHERE quarantined | 负向测试 1 PASS（409） |
| ready 可被隔离再恢复为 published | `guard.go:205-211` 仅 published；`admin.go:406-407` WHERE published | 负向测试 2 PASS（409） |
| restore actionId 可撤销别的治理动作 | `admin.go:309-320`、`:484-497` 校验 work/version/scope/action；revoke 带归属 | 负向测试 3 PASS（409） |
| 私有 issuesVisibility→DB 500 | `works_handlers.go:449-455` 应用层 400 | 负向测试 5 PASS |
| 下载票据兑换无 taken_down 闸 | `transfers.go:855-871` 每次兑换校验；优先于 revoked | 负向测试 6 PASS（旧下载票据 410） |
| publish/withdraw 重复写 success 审计 | `works_handlers.go:1170-1178`、`:1265-1273` 幂等早退 | 代码复核 |
| manual 审批不复查法务 | `approvals.go:353-354` 调 `legalConfirmationRequired` | 代码复核 |
| admin appeals packageName 空 | `admin.go:713` 取 owner username | 代码复核 |
| bookmark bookmarkedAt / capabilities canAppeal / installs 开关 | `model.go:751-756`、`:473`；`works_service.go:506-556` | 代码复核 |
| SemVer v 前缀查询 | `works_handlers.go:215-219` 双格式查询 | 代码复核 |
| preview.kind collection/file | `works_service.go:661` 改用 `typedetect.PreviewKind(kind, docSubtype)` | 代码复核 |

---

## 4. 未修/延后项（最终）

- **U-1（中）** admin moderation 计数与列表口径不一致：`admin.go:811` 计数全部 `taken_down`，`:819` 列表 `and ever_public`；建议计数同加 `ever_public`，并加测试。
- **U-2（中）** `QuarantinedAt time.Time`（`admin.go:882`）左连接可能 NULL；建议 `*time.Time`/`coalesce`，加脏数据测试。
- **U-3（低/P2）** 首次公开未置 `issues_visibility=public`（`works_handlers.go:599-601`）；P2 Issues 前置。
- **U-4（低）** `CanFork` 仍要求 `DefaultVersionID`（`works_service.go:547-548`），与预发布可 Fork 的 API 不一致；建议改为「存在 published 版本」。
- **U-5（跨任务）** 下载票据 `sha256` 空/旧 `packageSize`：`works_access.go:287-299` 待 task-17/8 接 `PersistVersionArtifacts` 后改为 `dist_sha256`/内容寻址大小；当前普通上传未走确定性 tarball。
- **U-6（跨任务）** `kind_mismatch`/`invalid_license`/`no_stable_version`/`no_prerelease` 待 task-17/task-24/包解析接线。
- **U-7（已接受）** 未知 PATCH 字段忽略；lead 已裁决可接受（已删字段仍 400 field_removed）。

---

## 5. 编译/静态检查/旧列证据

**task-3 完成时（10:33 前后，工作区尚无 task-17/24 versionpipe 文件）：**
```bash
cd backend
go build ./...      # exit 0
go vet ./...        # exit 0
env -u YAJI_TEST_DATABASE_URL -u YAJI_TEST_S3_ENDPOINT go test ./internal/api -count=1  # PASS（集成测试按约定 skip）
gofmt -l . | grep -v '^vendor/'   # 空
```
**最终签署时（10:52 后）当前工作区：** task-17/15 在途编辑导致全仓 `go build`/`go test` 瞬时红（滚动复核时见 `works_access.go` 的 `storage` 未使用、`mcp_contract_p1_unit_test.go` 对 `yaji_deny_action` 的 nextSteps 新断言等；此前另见 `internal/versionpipe resolveLegal`、`internal/api/version_pipeline.go KindHint` 未定义）。**这些均非 task-3 文件的设计缺陷**；lead 已确认 task-17/15 并行不影响这两份签署。合并前由 lead/task-17/15/24 恢复全仓绿后复核；task-3 文件在完成时（10:33）`go build`/`go vet`/`go test ./internal/api`（无集成 env）为绿，且负向集成测试已独立通过。

**旧列/旧路由：**
```bash
grep -rn "recommended_version_id|package_sha256|package_filename|package_content_type|storage_prefix" \
  backend --include='*.go' | grep -v vendor | grep -v _test   # 0（仅 works_handlers.go:358 field_removed 字符串）
grep -n "admin/works/.*withdraw" backend/internal/api/server.go  # 无；仅 owner /api/works/{id}/versions/{vid}/withdraw
```

---

## 6. 合并门禁（给 lead）

- [x] task-3 负向测试真实存在且在真实 PG+RustFS 通过（独立复跑）。
- [x] withdrawn/ready/actionId/issuesVisibility/旧票据双侧/恢复三字段 DB 断言 PASS。
- [x] N1 旧列 SQL grep=0；旧 admin withdraw 路由删除。
- [ ] U-1/U-2 修复或 lead 显式接受（建议修，改动小）。
- [ ] 全仓 `go build ./...`、`go vet ./...` 在 task-17/15/24 收口后恢复绿（当前红为并行任务，非 task-3）。
- [ ] task-17 完成后重跑 `TestP1DefaultLatestPrereleaseResolution`/`TestP1TarballAndRegistry`/`TestP1KindDetectionFixtures` 与 `make test-integration`/smoke/e2e（作为 P1 最终验收，不替代本签署）。

**签署：** task-3 功能范围 **PASS**；未修项 U-1/U-2 与全仓 build 恢复列为 P1 整体合并门禁。
