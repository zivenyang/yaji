# P1 API 权限/治理/票据复审（task-19 滚动评审）

**评审人：** agent-1（reviewer，只读评审）
**任务：** task-19（task-3 滚动评审）· **状态：滚动中（非最终签署）**
**评审快照：** 2026-12-01 10:22（Asia/Shanghai）工作区，task-3 仍 in_progress
**对照：** 设计 §3.2/§3.4/§3.5/§3.6/§5.4、api-contract §10、task-19 任务描述、lead 裁决 D-01..D-08
**边界：** 只读评审；未改生产代码；只写 `docs/review/`。

**快照哈希（滚动基线；task-3 complete 后重取）：**

| 文件 | sha256 |
|---|---|
| `backend/internal/api/works_handlers.go` | `0e5c33f8845af6251410df8b866d1c17dc8204a85c10a827128ddc7942b25131` |
| `backend/internal/api/works_service.go` | `7534d994f0abdb7c34082bc70ec95a507c2ff7dbccbfbd808395a5b9680d5986` |
| `backend/internal/api/works_access.go` | `1e83a729194618eb3d355c1de67ae375477cf65c5b5f82c898b743f8a64ce286` |
| `backend/internal/api/work_lifecycle.go` | `5c88b573e3d1649efd1f4b72fe10690c67691e576ee44d3a3fb60e379c60ba7e` |
| `backend/internal/api/admin.go` | `9292f42b82824316f40ad8c7df2c54cce3476cec7661fbfe2dc051364546973a` |
| `backend/internal/api/approvals.go` | `fe3e1bc4ee12298e113539f3c32dab15d8142103d5b3a557c9ad4d7cd571cdc1` |
| `backend/internal/api/feedback.go` | `632e0b59c8785cfce7acea00e337971b4bf6c98e182b057e53d683acf4f23bda` |
| `backend/internal/workstate/guard.go` | `074a7ec9e0b59bbf34fc1abb85b147a21620f6d5418d14939bf51ff8b43d0afd` |
| `backend/internal/api/transfers.go` | `5d14fe26df24711ee934fb18586ec44833ef8c8655e582bb9be99eb3b223ebc5` |
| `backend/internal/preview/server.go` | `04957bc2a404b75c77ce5e7326f9f47682e87eb712e96b42ffd7e9e77a478865` |
| `backend/internal/api/integration_test.go` | `bb2522ae7806bb7b3007088fa23cebe09404752804794de74924b2fadadcc33a` |
| `backend/internal/api/p1_integration_test.go` | `c426bd6a070b70aa8c32c7658e05815b0da0e8a2a05a8be7b89c52f839b93954` |

> **滚动说明：** 第一轮阻塞项 1-5 已报告 agent-2/lead；当前快照中 1-3 已修（见 §3），4-5 仍待修；6 经 lead 裁决归 task-17。task-3 complete 后我会在同一门禁上重跑并出最终签署（本文件届时更新为「最终」）。

---

## 0. 结论摘要（滚动）

- **已 PASS 的主干：** 默认公开 200/manual 202、公开需已发布版本、归档只读 200+写 409+票据不撤、下架 410/404+治理动作+票据撤销+owner 文件清单、单版隔离=quarantined、作品级收藏+旧 versionId 400、反馈写守卫、指针同事务 `for update` 全量重算、固定版不回退、N1 旧列 SQL 清零、preview 兑换双侧、model/workstate 接入。
- **仍阻塞/待修（滚动快照）：**
  1. `PATCH issuesVisibility=public` 到私有作品仍会 500（未做应用层校验，DB check 23514 未映射）。
  2. `serveDownload` 下载票据兑换仍无 taken_down 第二道闸（agent-7 处理中）。
  3. admin works 列表仍含从未公开的私有 `taken_down` 作品（lead 裁决 `ever_public=true`，未落）。
  4. 测试缺口：上述负向与 withdrawn/ready 边界、旧票据兑换、manual 法务复查等尚无断言（详见 §5）。
- **已修复（当前快照，待测试/最终复跑确认）：** withdrawn 不可复活（guard + transition + restoreVersionTx）；单版隔离只允许 published；restore actionId 归属校验。
- **跨任务延后：** kind 省略→上传→类型自动识别/法务发现（task-17），非 task-3 阻塞；本报告只记录接口现状（`artifacts.Analyze("")` 返回 400）。

---

## 0.1 10:24 滚动状态更新（以本节为准）

10:22 快照后 agent-2 已快速修复多项；10:24 复核：

**已修复（当前快照，待测试/最终复跑）：**
- B-API-01 withdrawn 恢复：`guard.go:214-224` 仅 quarantined 可恢复、`guard.go:243` `VersionWithdrawn: {}`、`admin.go:505-506` WHERE `status='quarantined'`。
- B-API-03 restore actionId 归属：`admin.go:309-320`（work）、`admin.go:484-497`（version）校验 work/version/scope/action，revoke 语句亦带归属条件。
- B-API-04 私有 issuesVisibility：`works_handlers.go:434-451` 应用层 400，不再落 DB check。
- B-API-05 admin works：`admin.go:74-76` 已加 `(moderation_state='taken_down' and ever_public)`。
- N-API-01 重复 publish/withdraw 不写 success audit：`works_handlers.go:1170-1178`、`:1265-1273` 增加幂等早退。
- N-API-02 manual 审批复查法务：`approvals.go:353-354` 调 `legalConfirmationRequired`。
- N-API-03 admin appeals packageName：`admin.go:759` 已取 owner username。
- N-API-04 BookmarkView.bookmarkedAt：`model.go:751-756`。
- N-API-05 Capabilities.canAppeal：`model.go:473`、`works_service.go:556`。
- N-API-06 stats.installs/showInstallCount：`works_service.go:506+`。
- N-API-08 legacy `v` 前缀 SemVer：`works_handlers.go:215-219` 双格式查询。
- N-API-09 治理 denied/failed 审计：`admin.go:159`、`:189-199`、`:600` 等已补。
- `handleFeatureWork` 已拒绝 taken_down（`admin.go:114-119`）。

**仍待修/待验：**
- **B-API-02（agent-7，代码已落）**：`transfers.go:855-871` 已在兑换前检查 `ModerationState='taken_down'`（410/404 `work_taken_down`），下架优先于票据撤销；需等 build 恢复并补旧票据兑换负向测试。
- **B-API-07 测试**：上述 1-5 修复尚无对应负向断言（withdrawn/ready/actionId/issuesVisibility/旧票据兑换）；§5 清单仍适用。
- **N-API-07**：`preview.kind` 仍未区分 `collection/file`（`works_service.go:694-703`）。
- **N-API-10**：`handleWorkModeration.canAppeal` 仍未考虑 30 天/open 申诉（`admin.go` 对应行）。
- **N-API-11**：未知 PATCH 字段忽略（lead 已裁决可接受）。
- **N-API-13**：首次公开未置 `issues_visibility=public`（P2 前置）。
- **N-API-14**：`CanFork` 仍要求 DefaultVersionID（预发布可 Fork 的 API 与能力位不一致）。
- **N-API-15**：dist 未生成时下载 sha256 为空（P1-06/task-17）。

**新发现（10:24）：**
- **N-API-17（中）**：`handleAdminModeration` 的下架作品列表 `where moderation_state='taken_down'`（`admin.go:866-868`）未按 lead 裁决加 `ever_public`，从未公开的私有 taken_down 仍会出现在治理列表；建议与 admin works 同口径。
- **N-API-18（低）**：`handleAdminModeration` 的 `quarantinedRow.QuarantinedAt time.Time`（`admin.go` 左连接 `a.created_at`）在「quarantined 但无 active action」的脏数据下会扫 NULL 失败 → 500；建议 `*time.Time` 或 `coalesce`。
- **N-API-19（低）**：`handleAdminModeration` 隔离列表含私有作品 `workTitle`；设计要求管理员不日常浏览私有内容，若 P1 无 break-glass，建议仅展示 hashed/受限标题或明确例外。

**当前工作区编译状态：** 10:24-10:26 因并行任务 `packages_handlers.go:303 unknown field UpdatedAt`、`transfers.go` 中 `canUseAgentTransfer`/`json` 未定义等**在途编辑**而 `go build ./...` 瞬时失败（不是 task-3 设计缺陷，是多人同文件/相邻文件未收口）。合并/最终复审前必须恢复全仓 `go build ./...` + `go vet ./...` 绿；最终复审会以 task-3 complete 时的全仓绿为准。

> 以下 §1-§6 为 10:22 快照的详细证据；状态以本节为准，行号可能因后续编辑位移，最终复审会重取。

---


## 1. 逐项验证矩阵（task-19 重点；10:22 快照，状态见 §0.1）

| # | 验收点 | 结论（滚动） | 证据 |
|---|---|---|---|
| 1 | 默认公开 200、无 202；manual 202 保留 | **PASS** | auto：`works_handlers.go:584-597`（manual 分支前）；manual：`:584-587`；测试 `integration_test.go:418-449`（200/no approvalId）、`:533+`（`setPublishReview("manual")`，202） |
| 2 | 公开需 published 版本，`no_published_version` | **PASS（缺负向测试）** | `works_handlers.go:567-583` 调 `workstate.PublicVisibilityError`；错误码 `workstate.go:48`；测试尚无「无版本公开 409」断言（§5） |
| 3 | default/latest 同事务 `for update` 全量重算 | **PASS** | `works_service.go:208-239`（锁 works 行 + 全量 SelectVersions + UPDATE）；调用点 `works_handlers.go:1179`（发布）、`:1258`（撤回）、`:1363`（改 prerelease）、`:1508`（Fork）、`admin.go:407/499`（隔离/恢复）；测试 `p1_integration_test.go:232-316` |
| 4 | 固定版不回退（撤回/隔离） | **PASS** | `works_handlers.go:226-228` 统一 `requireReadableVersion`；`visibleVersion` `works_service.go:185-200` 只认 published+非预发布；测试 `p1_integration_test.go:307-315` |
| 5 | 预发布切换与标签 | **PASS** | `works_handlers.go:1317-1326`、`:1361-1364`；`p1_integration_test.go:253-305`（latest/next/exact） |
| 6 | 归档 200+徽标、写 409、票据不撤、解档/删除允许 | **PASS（缺删除/反馈负向）** | `work_lifecycle.go:19-63`（不撤票）、`:66-99`（解档）、`:103-145`（删除）；写守卫 `works_handlers.go:373`、`:931` 等；测试 `integration_test.go:452-514`（200/state/409 work_archived/票据可签发/解档可写） |
| 7 | 下架立即 410/404、发现流消失、票据签发拒绝、owner 详情/文件清单、恢复原状态 | **PARTIAL** | 下架事务+撤票 `admin.go:155-235`；发现流过滤 `works_handlers.go:109/113/115`；票据签发守卫 `works_access.go:341-376`；恢复 `admin.go:239-325`；测试 `p1_integration_test.go:608-642`、`:674-712`；**缺**：下载票据**兑换**负向（见 §3 B-API-02）、发现流/收藏/用户空间移除断言不全 |
| 8 | 单版下架=quarantined 可恢复；withdrawn 不可复活 | **PASS（当前快照，待测试）** | `guard.go:205-224`（quarantine 仅 published；restore 仅 quarantined；withdrawn 返回 invalid_state）；`admin.go:396-421`（WHERE `status='published'`）、`:477-520`（WHERE `status='quarantined'`、withdrawn 不可恢复）；`p1_integration_test.go:714-727` 正向 |
| 9 | 作品级收藏；显式 versionId 400 invalid | **PASS** | `works_access.go:67-101`（无 body/versionId→400 invalid）、`:464-534`（作品级列表+不可读原因）；测试 `integration_test.go:498-507`、`p1_integration_test.go` bookmark 持久化 |
| 10 | 错误码与 §10.1 一致 | **PARTIAL** | 已实现：field_removed/slug_taken/slug_locked/kind_pending/legal_confirmation_required/no_published_version/work_archived/work_taken_down/work_quarantined/version_not_found；缺：kind_mismatch/invalid_license/no_stable_version/no_prerelease（依赖 task-17/package 任务）；`work_published_immutable` 为 §10.3 允许 |
| 11 | N1 旧列 SQL 清零 | **PASS** | `grep -rn "recommended_version_id" backend --include='*.go'` → 仅 `works_handlers.go:358` 的 field_removed 字符串；无 SQL 引用；`go build ./...` exit 0 |
| 12 | 反馈写守卫 409 | **PASS（缺测试）** | `feedback.go:149-152` guard ActionCreateIssue（归档→work_archived、下架→work_taken_down）；`feedback.go:158` 仅 published；无对应集成断言（§5） |
| 13 | 预览站兑换双侧 | **PASS** | `preview/server.go:122-131`（每次兑换校验 taken_down、410/404）、`:132-149`（私有/绑定）；`transfers.go:258-261`（版本状态） |
| 14 | 下载票据兑换双侧 | **FAIL（agent-7 处理中）** | `transfers.go:238-283` 无 `ModerationState` 检查；仅靠下架撤票（`admin.go:211-214`）兜底 |
| 15 | 恢复时 `moderation_state`/`takedown_action_id` 一致 | **PASS** | `admin.go:327-334` 同事务 `moderation_state='clear', taken_down_at=null, takedown_action_id=null`；`p1_integration_test.go:636-641` 恢复后公开 200 |
| 16 | 单版隔离/恢复 actionId 归属校验 | **PASS（当前快照）** | `admin.go:309-320`（work 级校验 work_id/scope/action）、`:484-497`（version 级校验 work_id/version_id/scope/action）；待补负向测试 |
| 17 | 审计成功/拒绝/失败区分；operationId | **PARTIAL** | 成功审计已覆盖治理/发布/归档/收藏等；**拒绝/失败路径多数未写 audit**（如 guard 失败、参数非法）；写入响应普遍带 `operationId`（函数内显式或 WorkCard.OperationID） |
| 18 | 测试真实性（不假通过） | **PARTIAL** | 新增 `integration_test.go`/`p1_integration_test.go` 断言正文与错误码（例 `integration_test.go:425-448`、`p1_integration_test.go:609-627`）；但任务相关的负向清单仍缺（§5）；`make verify` 仍会在无 env 时 skip 集成测试 |

---

## 2. 关键代码证据（PASS 摘要）

- **默认放行**：`works_handlers.go:547-614`；auto 直接 `update works visibility='public' ... returning *`（`:588-597`），随后 200 WorkCard；manual 仅在 `Cfg.PublishReview=="manual"` 走 202（`:584-587` + `:663-708`）。
- **公开完整性**：`PublicVisibilityError` 由 workstate 统一；`workHasPublishedVersion`（`:750-754`）用于编辑时 kind 确认；`legalConfirmationRequired`（`:712-747`）。
- **指针**：`recomputeVersionPointers`（`works_service.go:208-239`）先 `select id from works where id=$1 for update`，再全量读取版本、`workstate.SelectVersions`、同语句写 default/latest；发布/撤回/改预发布/隔离/恢复/Fork 都在事务内调用。
- **归档**：`work_lifecycle.go:19-63` 只更新 `archived_at`，取消 pending 审批，**不调用** `revokeWorkTickets`；`guardWorkWrite` 在 `works_handlers.go:373/566/599/931/1154/1243/1297` 等接入。
- **下架/恢复**：`admin.go:155-235`（action + state + revoke + cancel approvals 同事务）、`:239-290`、`:292-336`（restore 同事务清三字段）、`:330-421`（单版 quarantine + 指针重算 + revoke 版本票）、`:414-520`（restore 仅 quarantined + 指针重算）。
- **票据签发**：`works_access.go:341-376` 统一 `ReadError`→410/404、taken_down→410（owner）、quarantined→409（owner）/404（其他）、published+可读才签发；归档按可见性正常签发（`:340` 注释）。
- **收藏**：`works_access.go:67-101`；`/api/me/bookmarks` 保留 taken_down/转私作品并给不可读原因（`:486-527`）。
- **旧列**：grep 证据见 §1 第 11 项；`go build ./...` exit 0；`go test ./internal/api -run 'TestCanRead...'` 通过。

---

## 3. 阻塞/待修项（滚动快照）

| ID | 严重度 | 问题 | 证据 | 状态/owner |
|---|---|---|---|---|
| **B-API-01** | **高（已修，待测）** | withdrawn 恢复曾会 500（guard/transition 允许 withdrawn→published，DB 触发器拒绝） | 快照已改为 `guard.go:214-224` 仅 quarantined；`guard.go:243` `VersionWithdrawn: {}`；`admin.go:505-506` WHERE `status='quarantined'` | **FIXED（agent-2）**；需补 409 断言 + 0008 触发器回归 |
| **B-API-02** | **高（待修）** | 下载票据兑换未校验 taken_down；预览站有 | `transfers.go:238-283`；对照 `preview/server.go:122-131`；下架撤票在 `admin.go:211-214` | **PENDING agent-7**；建议 owner 410（`YAJI_TAKEDOWN_PUBLIC_STATUS`）/非 owner 404，并加旧票据兑换测试 |
| **B-API-03** | **高（已修，待测）** | restore actionId 未绑定 work/version，可能撤销别的治理动作 | 快照已校验：`admin.go:309-320`、`:484-497`；revoke 语句含 `work_id/version_id`（`:332-334`、`:513-517`） | **FIXED（agent-2）**；需补「错 actionId → 409 且其他动作未被 revoked」负向 |
| **B-API-04** | **中（待修）** | 私有作品 `PATCH issuesVisibility=public` → DB check 23514 → 500 | `works_handlers.go:434-442`；DB `0008:97-99`；错误映射 `works_handlers.go:531-535` | **PENDING agent-2**；建议按 visibility 返回 400 invalid，并加测试 |
| **B-API-05** | **中（待修）** | admin works 列表含从未公开的私有 taken_down 作品 | `admin.go:74-76`：`visibility='public' or moderation_state='taken_down'` | **PENDING agent-2**（lead 裁决：加 `ever_public=true` 条件）；补私有下架不进列表测试 |
| **B-API-06** | **跨任务（已裁决）** | kind 省略→上传→创建版本走不通（`artifacts.Analyze("")` 400）；typedetect/legaldoc 未接 | `works_handlers.go:273-304`、`:1042`；`artifacts.go:270-273` | **DEFERRED task-17**（lead 裁决）；本报告不阻塞 task-3 |
| **B-API-07** | **中（待补）** | 测试缺口（见 §5） | — | **PENDING agent-2/task-3 complete 前** |

---

## 4. 非阻塞发现（滚动；lead 已逐条分派）

| ID | 问题 | 证据 | 处理 |
|---|---|---|---|
| N-API-01 | publish/withdraw 重复调用仍写 `success` 审计（幂等路径不应重复成功审计） | `works_handlers.go:1159-1196`（publish）、`:1248-1271`（withdraw），guard 对 published/withdrawn 幂等返回 nil | lead 已要求修 |
| N-API-02 | manual 审批执行不复查 legal/kind/版本前置；版本法务修改不 bump works.revision | `approvals.go:337-347` 只查 kind+published；`works_handlers.go:1353-1366` 法务修改不 bump revision | lead 已要求修 |
| N-API-03 | `handleAdminAppeals` packageName 用空 username 生成 → 空串 | `admin.go:730` `packageName("", work.Slug)` | lead 已要求修 |
| N-API-04 | `BookmarkView` 缺 `bookmarkedAt`（契约 §10.4） | `model.go:747-751`；handler `works_access.go:522` 未赋值 | lead 已要求修 |
| N-API-05 | `Capabilities` 缺 `canAppeal`（契约 §10.2） | `model.go:467-473`；后端 buildCards `works_service.go:529-535` 未填；web 期望 `canAppeal` | lead 已要求修 |
| N-API-06 | `stats.installs` 未按 `showInstallCount` 对非 owner 隐藏（契约 §10.2） | `works_service.go:487-490` 始终填 Installs；`ShowInstallCount` 未使用 | lead 已要求修 |
| N-API-07 | `preview.kind` 未区分 `collection/file`（doc/collection、bundle） | `works_service.go:672-681` 仅 site→web/doc→document/default→file | lead 已要求修（依赖 docSubtype/kind） |
| N-API-08 | legacy `v` 前缀 semver 精确查询兼容风险：存储可能 `v1.2.0`、选择器归一为 `1.2.0`，`lower(semver)=lower($2)` 不匹配 | `works_handlers.go:212-224`、`isSemverSelector` `:1534-1538` | lead 已要求 SemVer 归一（P1-02/后续） |
| N-API-09 | 治理动作的拒绝/失败审计缺失（guard 失败、参数非法不写 audit） | 如 `admin.go:161-168`、`works_handlers.go:547-566` 失败分支无 `s.audit(...,"denied"/"failed",...)` | lead 已要求「治理动作三类审计」 |
| N-API-10 | `handleWorkModeration` 的 `canAppeal` 未考虑 30 天/已有 open 申诉 | `admin.go:694` 仅 state+owner | 低；建议与 appeal 创建校验一致 |
| N-API-11 | `handlePatchWork` 未知字段静默忽略（旧实现会 400；已删字段仍 field_removed） | `works_handlers.go:357-363` 只拦截两个删字段；其余按需读取 | lead 裁决：可接受；记录 |
| N-API-12 | 创建作品时不传 kind 时 `kindSource='legacy'`（新作品宜 `auto/low`） | `works_handlers.go:296-311` | 低；task-17 接线时统一 |
| N-API-13 | 首次公开不设置 `issues_visibility='public'`（设计 §3.7.2；P2 Issues 未启用） | `works_handlers.go:588-597` 未更新 issues_visibility | P2 前置；记录 |
| N-API-14 | `CanFork` 要求 DefaultVersionID 非空，但 Fork API 允许 published 预发布（预发布可 Fork） | `works_service.go:527-528`；`works_handlers.go:1414-1417` | 低；能力位与 API 不一致 |
| N-API-15 | 下载票据/下载响应 `sha256` 在 dist 未生成时为空串（TODO P1-06） | `works_access.go:284-292`、`transfers.go:289-291` | P1-06/task-17 接 tarball 时改为 dist_sha256 或显式 409 |
| N-API-16 | `handleAdminWorks` 含私有 taken_down（同 B-API-05） | `admin.go:74-76` | 归 B-API-05 |

---

## 5. 缺失测试清单（task-3 complete 前建议补齐）

> 已有测试显著改善：`integration_test.go:418-514` 覆盖默认放行/field_removed/归档只读/收藏；`p1_integration_test.go:232-316` 覆盖默认/最新/预发布/固定版；`:608-738` 覆盖下架/恢复/申诉/隔离正向。以下为仍缺的负向/边界：

1. **公开完整性**：无 published 版本 `PATCH visibility=public` → 409 `no_published_version`；manual 模式批准时版本全部撤回 → 审批 stale/cancelled（`approvals.go:341-347`）。
2. **withdrawn/ready 边界**：`POST /admin/.../versions/{id}/restore` 对 withdrawn → 409（不能 500）；对 ready 版本 `/takedown` → 409；隔离 ready 后再恢复不得 published。
3. **restore actionId**：传别的作品/版本 actionId → 409，且原治理动作 `revoked_at` 保持 null（覆盖 work/version 两条）。
4. **票据双侧**：下架前签发的下载/预览票据，下架后兑换 → 410/404；隔离版本旧票据 → 404；归档作品旧票据仍可用（对照 §3.4）。预览站已有，下载站待 agent-7 修复后加。
5. **发现流/用户空间/收藏**：下架后 `/api/works`、`/api/users/{id}/works`、`/api/works?view=following` 均不含；`/api/me/bookmarks` 含且 `readable=false`/reason。
6. **收藏**：显式 versionId 400 invalid（已有）；无 body PUT + DELETE；收藏转私/下架/恢复后的状态。
7. **反馈写守卫**：归档/下架作品提交 feedback → 409 work_archived/work_taken_down（当前无测试）。
8. **错误码矩阵**：field_removed/slug_taken/slug_locked/kind_pending/legal_confirmation_required/work_archived/work_taken_down/work_quarantined/no_published_version 至少各一个断言 `error.code`。
9. **manual 法务复查**：审批前版本法务被改/新发布版本后 revision 变化 → 审批 superseded，不执行公开。
10. **issuesVisibility**：私有作品 PATCH public → 400（而非 500）；公开作品转私后同事务 internal。
11. **审计**：下架/恢复/隔离/申诉成功有 audit success + operationId；拒绝路径（非 admin/参数非法）有 denied/failed（按 lead 要求）。
12. **响应契约**：BookmarkView.bookmarkedAt、Capabilities.canAppeal、stats.installs 按 showInstallCount、preview.kind collection/file。

**假通过风险：** `make verify` 在无 `YAJI_TEST_DATABASE_URL/S3` 时集成测试仍 `t.Skip`（`integration_test.go:54-69`）；最终验收必须附 `make test-integration` 原始输出。`mustStatus` 只断言状态码，新增用例需同时断言 body/code（已有部分做得好，保持）。

---

## 6. 数据库一致性/审计专项

- **指针与版本状态同事务**：PASS（`recomputeVersionPointers` 在 tx 内、先锁 works 行；publish/withdraw/quarantine/restore/patch-prerelease/Fork 全部同一事务）。
- **takedown_action_id/moderation_state**：PASS（下架/恢复同事务写两者；D-07 恢复清空；`admin.go:327-334`）。
- **票据撤销与状态变更同事务**：下架/转私/隔离分别 `revokeWorkTickets`/`revokeVersionTickets` 在 tx 内（`admin.go:211-214`、`works_handlers.go:646`、`admin.go:414-418`）。
- **审计**：成功路径覆盖较全；**拒绝/失败路径不足**（N-API-09），且部分 handler 先 guard 后 audit，guard 失败无记录。
- **operationId**：写响应普遍显式带 `operationId` 或 WorkCard.OperationID；中间件 `X-Operation-Id` 兜底。
- **并发**：发布/撤回基于行锁 + `where status=...` 条件更新；下架/恢复/隔离事务内 `for update`；Fork 源作品/版本事务内 `for update`（`works_handlers.go:1471-1477`）。**建议补并发发布同一版本测试**。

---

## 7. 合并门禁（task-3 complete 条件）

1. **B-API-01/03 测试确认修复**：withdrawn restore 409 不 500；错误 actionId 409 且原动作未 revoked（work/version 两条）。
2. **B-API-02 完成**：serveDownload 双侧检查 + 旧票据兑换 410/404 测试。
3. **B-API-04/05 完成**：私有 issuesVisibility 400；admin works 仅 ever_public 的下架作品 + 测试。
4. **§5 负向测试补齐**（至少 1-9 项）；`make test-integration` 真实环境通过。
5. **审计**：治理动作三类审计（lead 已要求）。
6. **N-API-01..09 修复**（lead 已分派；未知字段忽略可接受）。
7. `go build ./...`、`go test ./internal/api`、gofmt/go vet；task-3 最终快照哈希记录到本文件并复跑 §1 矩阵。

> **当前不建议 task-3 complete**；以上门禁完成后再由 lead 触发最终签署。本滚动报告不替代最终 `p1-api-review.md` 签署。

---

## 8. 复评命令（最终用）

```bash
shasum -a 256 backend/internal/api/{works_handlers,works_service,works_access,work_lifecycle,admin,approvals,feedback}.go \
  backend/internal/workstate/guard.go backend/internal/api/transfers.go backend/internal/preview/server.go
grep -rn "recommended_version_id" backend --include='*.go' | grep -v vendor | grep -v _test   # 应仅 field_removed 字符串
cd backend && go build ./... && gofmt -l . | grep -v vendor
make test-integration     # 真实 PG + RustFS；附原始输出
make smoke                # 运行中实例
```

---

**滚动签署：** agent-1（reviewer）· 2026-12-01 10:22
**下一步：** 等 agent-2/agent-7 修复后按同一矩阵复跑，task-3 complete 后更新本文件为最终 PASS/FAIL + 合并门禁并 message lead；之后待命 Registry（internal/registry：private/takedown/ETag/摘要校验）与 task-13 回填复审。
