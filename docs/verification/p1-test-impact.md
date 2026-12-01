# P1 旧断言影响清单（测试审计）

**用途：** 供 P1 各 owner 在改造契约时同步改写会被破坏的既有测试/冒烟断言，避免"生产改了、测试还在断言旧行为"或反过来"测试把旧行为当契约"。**结论先行：** 后端可先用一个辅助函数（`publishPublic`）一次性消化 15 处 `202` 断言中的大部分；真正需要人工重写的是**归档语义、下载语义、收藏语义、审批测试的归类**与 **MCP 工具清单**。

- **审计基线：** `a67673c`（`docs: 补齐后台治理流程并统一 P1 口径`），2026-12-01。
- **审计对象：** `scripts/smoke.sh`（实际断言在其调用的 `backend/cmd/yaji-smoke`）、`scripts/docker-smoke.sh`、`backend/internal/api/*_test.go`、`web/tests/*`。
- **设计依据：** [api-contract.md](../api-contract.md) §10（P1 增量契约，冲突时以 §10 为准）、[publish-model-redesign.md](../publish-model-redesign.md) §5/§8.2/§11.2、[publish-model-p1-plan.md](../publish-model-p1-plan.md) §1.2/§5、[publish-model-p1-handoff.md](../publish-model-p1-handoff.md) §5、[registry-storage-mirror.md](../registry-storage-mirror.md) §4/§5。
- **边界：** 本文只给改写建议，不改生产代码；各 owner 在自己的写入范围内落改。

## 0. 总览

| 类别 | 命中文件 | 主要风险 | 建议 owner |
|---|---|---|---|
| 首次公开 `202` + 审批 | 后端 4 个测试文件、yaji-smoke、docker-smoke 无 | 默认路径改 200 后大面积失败 | backend-publish |
| 归档可见性 | `lifecycle_integration_test.go`、web `api-mapping`/`api-client` | 归档改只读后"404/隐藏"断言反转；默认发现流**包含**归档（降权），`state=active` 才排除 | backend-publish / frontend |
| 收藏版本级 | web `api-client`/`api-mapping`/`saved-feed`/`feed-snapshot`；后端无覆盖 | 请求体**显式 `versionId` 返回 400 invalid**（不忽略/不映射）；返回 `versionStatus/readable` 被删 | backend-publish / frontend |
| `recommendedVersionId` | web 4 个测试 + 生产代码多处；`docker-smoke.sh:275` | 字段删除后前端映射/样例崩 | backend-publish / frontend |
| 旧下载字段/路由 | 后端 3 个测试文件 + yaji-smoke + `agent-e2e-transfer.py` 链路 | 原始上传包 → 确定性 tarball；`packageSha256` 删除 | backend-platform |
| 旧 feedback | 后端 4 个测试文件 + yaji-smoke + web 2 个测试 | P1 改审批/公开流程会连带；P2 才删除端点 | backend-publish（P2 前保持可用）/ frontend |
| 旧审批 | 后端 3 个测试文件 + yaji-smoke 治理段 | `manual` 模式保留审批，默认必须不产生审批 | backend-publish |
| 其他契约 | 类型必选、MCP 工具名、llms.txt、测试库 truncate 表清单、状态矩阵单测 | 编译/运行期遗漏 | backend-platform / frontend / qa |

**基线命中数（`git grep ... HEAD`，审计时快照；P1 并行改造会持续减少，复核时以基线 commit 或最新 diff 为准）：**

| 模式 | 基线命中 |
|---|---|
| `StatusAccepted`（backend tests） | 15 行 / 4 个文件 |
| `recommendedVersionId\|visibleVersionId`（web tests） | 6 行 / 3 个文件 |
| `packageSha256`（api tests + yaji-smoke） | 2 行 |
| `feedback`（backend 测试文件） | 4 个文件 |
| `download-ticket`（api tests + yaji-smoke） | 6 行 |
| `recommendedVersionId`（docker-smoke） | 2 行（275–276） |
| 旧审批 MCP 工具名（yaji-smoke） | 3 行 |

> 注：审计后 frontend/backend 各 owner 已开始改写 `web/tests/*` 与 `backend/internal/api/*`；本清单的行号以审计基线 `a67673c` 为准，重写时若行号漂移，以函数名/断言文本定位。

**复核命令（本文清单与代码逐条对得上）：**

```bash
cd backend/internal/api
grep -n 'StatusAccepted' *_test.go
grep -n 'recommendedVersionId\|visibleVersionId' *_test.go
grep -n 'packageSha256\|download-ticket\|/downloads/' *_test.go
grep -rn 'feedback' *_test.go | wc -l
cd ../../../web/tests
grep -n 'recommendedVersionId\|visibleVersionId\|versionId\|202\|approval\|feedback' *.ts
cd ../..
grep -n 'recommendedVersionId' scripts/docker-smoke.sh
grep -n '202\|approval\|packageSha256\|feedback' backend/cmd/yaji-smoke/main.go
```

---

## 1. 首次公开 `202` / 审批（P0，必须先改）

P1 默认首次公开**立即生效返回 200（WorkCard）**，不再产生 `approvalId`；只有实例配置 `manual` 模式才走审批（设计 §3.3.3、§5.1、§5.3；交接 §5 节点 1/4）。

### 1.1 单点修复：`publishPublic` 辅助函数

`backend/internal/api/integration_test.go:288-297` 的 `publishPublic` 现在断言 `202`、取 `approvalId`、调用 `/api/approvals/{id}/approve`。
**建议改写：** 直接 `PATCH {"visibility":"public"}` 断言 `200` 且响应 `visibility=="public"`；删除 approval 调用。`manual` 模式另写独立用例（见 §7）。
**收益：** 以下 9 处调用点自动恢复：

- `backend/internal/api/integration_test.go:335`、`:525`
- `backend/internal/api/integration_review_agents_test.go:58`、`:99`
- `backend/internal/api/integration_review_tickets_test.go:462`
- `backend/internal/api/integration_agent_recovery_test.go:70`
- `backend/internal/api/lifecycle_integration_test.go:19`
- `backend/internal/api/social_integration_test.go:17`

### 1.2 直接断言 `202` 的位置（helper 之外的 15 处）

| 文件:行 | 现状断言 | P1 建议 |
|---|---|---|
| `integration_test.go:291` | helper 内 `StatusAccepted` + `approvalId` | 见 §1.1 |
| `integration_test.go:422-423` | `TestApprovalOneTimeExpiryAndFeedback` 首次公开期望 202 | 改为 200；该测试拆成"默认放行"与"manual 审批"两个用例 |
| `integration_test.go:450`、`:461` | 分别用 202 取审批做 deny/expire | 归入 manual 模式用例；默认用例删除 |
| `integration_review_agents_test.go:75` | 202 取 `apr` 再查审批 | 改为 200 直接断言公开；`yaji_get_approval` 断言移到 manual 用例 |
| `integration_review_tickets_test.go:258`、`:303` | 申请公开→批准→恢复公开（票据测试） | 改为 200 直接公开；私有→公开不再需要 admin |
| `integration_review_tickets_test.go:330`、`:333` | `TestApprovalLifecycle` 重提审批 | 整测试改为 `manual` 模式专属（设置实例 mode 或直接测 approvals 业务动作） |
| `integration_review_tickets_test.go:362`、`:367`、`:381`、`:399`、`:411`、`:421` | 审批生命周期多条路径 | 同上；默认路径只保留"200 + 无 approvalId" |

### 1.3 MCP 断言

- `backend/internal/api/integration_agent_approval_test.go:11-82`：整文件是"首次公开必须 pending_approval"的旧契约。**建议：** 改名/改语义为 `TestAgentManualModeApproval`，在 manual 模式实例下跑；另加默认模式用例断言 `yaji_set_work_visibility` 返回公开 WorkCard 且无 `approvalId`。
- `backend/internal/api/integration_review_agents_test.go:118-123`：管理员撤回推荐版要求"另一名管理员审批"（`pending_approval`）。P1 治理撤回为直接生效（设计 §3.5.2、§5.1 `/api/admin/works/{workId}/versions/{versionId}/takedown`）。**建议：** 改为断言直接 `withdrawn` + `defaultVersionId` 重算，不再期待 `approvalId`。
- `backend/internal/api/integration_review_tickets_test.go:317-451`：`TestApprovalLifecycle` 整体是 manual 语义，默认实例下会失败。**建议：** 用 `manual` 模式专属 env/实例跑，或迁移成 approvals 单元/集成测试并标注"仅 manual"。

### 1.4 前端测试

- `web/tests/api-mapping.test.ts:146-153`：`parseApprovalOutcome(202,...)` 用例保留没问题（manual 模式仍可能 200/202），但**默认公开路径的断言要改**：新增/改写为"200 + WorkCard 即公开，无 approvalId"。建议把测试标题改为 `manual 模式下 202 暴露 approvalId`，并在同文件补 200 的默认路径用例（`immediate` 断言已有，可扩展为完整 WorkCard 状态）。
- `web/tests/i18n.test.ts:85`：`approvalStatusText(en,'consumed')` 可保留（manual 模式 UI 仍需要状态文案）；若 P1 Web 默认隐藏审批入口，则只保留文案函数测试，不删。

---

## 2. 归档：从"隐藏/404"改为"只读/200"（P0）

P1 归档后：公开详情仍 `200` + 徽标，预览/下载/Fork/收藏可用；**归档不撤销票据**。写操作矩阵（设计 §3.4、api-contract §10.4）：
- **允许**：解档、删除作品（所有者）。
- **409 `work_archived`**：发版、编辑、转私、归档（重复）、新讨论/评论。
- **发现流/用户空间/关注流默认包含归档作品**（排序低于活跃），带 `archived`/`state=archived` 徽标；`state=active` 或 `includeArchived=false` 排除（设计 §6.1、api-contract §10.4）。

| 文件:行 | 现状断言 | 建议改写 |
|---|---|---|
| `backend/internal/api/lifecycle_integration_test.go:28-30` | 归档返回 `archived=true` | 保留；补断言响应为 WorkCard 且 `state=="archived"` |
| `backend/internal/api/lifecycle_integration_test.go:32-34` | 归档后非所有者读取期望 **404** | 改为 **200** + `archived==true`；补预览/下载/Fork/收藏仍可用断言 |
| `backend/internal/api/lifecycle_integration_test.go:36-38` | 所有者能看到 `archived` | 保留 |
| `backend/internal/api/lifecycle_integration_test.go:39-49` | 我的作品保留归档项 | 保留；补 `state` 字段 |
| `backend/internal/api/lifecycle_integration_test.go:50-53` | `publicWorks==0`（归档不计入公开作品数） | 改为断言作者空间默认包含归档作品并带 `archived`/`state` 徽标；用户空间/关注流与发现流同口径（api-contract §10.4） |
| `backend/internal/api/lifecycle_integration_test.go:54-59` | 归档作品**不进入发现流** | 设计 §6.1 明确默认**包含**并按活跃度降权：改为断言默认发现流含归档+徽标；`?state=active`（或 `includeArchived=false`）时排除；删除"绝不出现"断言 |
| `backend/internal/api/lifecycle_integration_test.go:61-64` | 解档恢复 200 | 保留；补写操作恢复可用 |
| `backend/internal/api/lifecycle_integration_test.go:66-73` | 归档后删除作品（当前允许） | **保留**：操作矩阵中删除=所有者允许，归档只拦发版/编辑/转私/评论；可补断言删除仍 200，另补发版/编辑/转私 409 `work_archived` |
| `backend/internal/api/lifecycle_integration_test.go:16-19` | 创建用 `kind:"site"` 并走 202 公开 | 改用 `publishPublic` 新实现；kind 可选后保留显式 kind 作为兼容输入 |
| `web/tests/api-mapping.test.ts:237-239` | `archived` 布尔映射 | 保留；补 `state`/`archivedAt`/`moderation` 映射断言 |
| `web/tests/api-client.test.ts:122-132` | archive/unarchive 返回 `{archived}` | 改为返回 WorkCard（含 archived/state）；`deleteWork` 仍断言 `{deleted:true}`（若 P1 保留删除） |
| `web/tests/api-mapping.test.ts:61` | `mapped.archived==false` | 保留 |

**新增测试（P1-13/P1-61）：** 归档后发版 409、PATCH 409、转私 409、评论（P2 前为 feedback）409；预览/下载/Fork/收藏成功；解档后恢复写操作；删除归档作品仍成功；默认发现流包含归档、`state=active` 排除。

### 2.1 下架/隔离的读权限与票据边界（实现口径，P1-14/P1-61）

- **公开面**：作品详情 `410/404`（`YAJI_TAKEDOWN_PUBLIC_STATUS`）、发现/用户空间/关注流/收藏列表移除或标「已下架」；**公开面固定版本一律 `404 version_not_found`**（不因 410 泄露版本存在性，也绝不回退到默认版）。
- **owner/管理员**：仍可读作品详情、版本**文件清单**与 version `source` 元数据、下架理由摘要、申诉入口；不能发版/编辑/转私/归档。
- **票据**：下架/隔离作品**不签发下载/预览票据**；已签发旧票据立即失效。单版本隔离时，`version_not_found` 优先于 `work_quarantined`（预览/下载/发布均拒绝）。
- 对应断言应放在 P1 集成测试与 `scripts/p1-e2e.sh` N04：`owner files 200`、`owner download/preview ticket 非 2xx`、`匿名 ?version=<固定版> 404 version_not_found`。

---

## 3. 收藏：版本级 → 作品级（P0）

P1：`PUT /api/works/{workId}/bookmark` 请求体可省略；**显式发送 `versionId` 返回 `400 invalid`（不忽略、不做兼容映射）**；`GET /api/me/bookmarks` 返回作品级收藏 `{work,bookmarkedAt,readable,unavailableReason?}`，去掉版本级 `versionStatus/versionId` 语义（设计 §3.6、api-contract §10.4/§10.11）。

| 文件:行 | 现状断言 | 建议改写 |
|---|---|---|
| `web/tests/api-client.test.ts:55-77` | `/api/me/bookmarks` 返回 `{work,versionId,versionStatus,readable,unavailableReason}`，断言固定版本与不可读分类 | 改为作品级：响应 `{items:[WorkCard...]}`（含 `bookmarked:true`）；删除 `versionId/versionStatus/readable` 断言；分页 `nextCursor` 保留 |
| `web/tests/api-mapping.test.ts:100-118` | `mapBookmarkView` 固定版/可读性判定 | 改为 `mapBookmarkWork`（若仍需要坏链提示，只保留"作品不可读"一种分类）；删除 `versionStatus` 未知状态用例 |
| `web/tests/saved-feed.test.ts:9-22` | 样例卡带 `recommendedVersionId`/`visibleVersionId` | 换成 `defaultVersionId`/`latestVersion`；`rawWork` 去旧字段 |
| `web/tests/saved-feed.test.ts:26-29` | `BookmarkView {versionId,versionStatus,readable}` | 类型改为作品级（`{work, bookmarkedAt?}`） |
| `web/tests/saved-feed.test.ts:31-45` | 收藏卡链到固定版、绝不回退推荐 | P1 收藏无固定版：卡片链到作品（默认版本）；删除"fixed version 优先"断言，改为"收藏作品链不带 version 参数" |
| `web/tests/saved-feed.test.ts:47-64` | 不可读收藏按 withdrawn/missing/unpublished/permission 分类 | 改为作品级可见性分类（private/takedown/archived 可见）；删除版级状态 |
| `web/tests/feed-snapshot.test.ts:10` | `FeedItem.bookmark=null` | 若 `FeedItem` 定义随作品级收藏调整，同步类型；测试本身可保留 |
| `backend/internal/api/*_test.go` | **无收藏行为测试**（仅 `integration_test.go:141` truncate 表清单含 `bookmarks`） | 新增：收藏→发新版→撤回旧版→转私再公开，收藏仍在；`PUT {}` 成功；**显式 `{"versionId":...}` → 400 invalid**；非登录 401；迁移后 `bookmarks.version_id` 列不存在 |

**注意：** P1 删除 `bookmarks.version_id` 后 `integration_test.go:141` 的 truncate 语句仍可保留 `bookmarks`；迁移 0008 若删列，数据库层测试需同步。

---

## 4. `recommendedVersionId` / `visibleVersionId`（P0）

P1：删除 `recommendedVersionId`/`visibleVersionId`，改 `defaultVersionId`/`latestVersion`；旧字段请求返回 `400 field_removed`（设计 §5.1、§5.3）。后端测试居然**没有**直接断言这两个字段（只生产代码用），风险集中在前端测试与 docker-smoke。

| 文件:行 | 现状 | 建议改写 |
|---|---|---|
| `web/tests/api-mapping.test.ts:16` | 样例 `recommendedVersionId/visibleVersionId` | 换 `defaultVersionId:'ver_2'`、`latestVersion:{id:'ver_3',semver:'v1.3.0-beta.1',prerelease:true}` |
| `web/tests/api-mapping.test.ts:63` | `mapped.recommendedVersionId=='ver_2'` | 改 `mapped.defaultVersionId=='ver_2'` + `latestVersion.prerelease` |
| `web/tests/api-types` 相关调用（`web/src/lib/api-mapping.ts:168` 生产实现） | 生产代码仍读旧字段 | frontend owner 同步；测试先改断言，避免"假绿" |
| `web/tests/api-client.test.ts:61`、`:92` | 样例带 `recommendedVersionId/visibleVersionId` | 同上换新字段 |
| `web/tests/saved-feed.test.ts:14` | 样例旧字段 | 同上 |
| `web/tests/domain.test.ts:15-18` | `recommendedAfterWithdrawal`：撤回推荐版置空、不回退 | P1 改"撤回默认版后自动切到最高正式版"（设计 §8.2"默认版本撤回/隔离"）。改写函数与断言：撤回 `v1.3.0` → 默认 `v1.2.0`；固定版 `v1.3.0` 仍 `version_not_found` |
| `web/tests/domain.test.ts:32-41` | 无 version 查询跟随推荐版 | 改为跟随 `defaultVersionId`；无正式版时 `version:null` 且不猜 |
| `web/tests/domain.test.ts:125` | `recommended:null` 不进发现流 | 改为"无正式版（仅预发布）仍在发现流，带仅预发布徽标"；只有下架/私有无推荐版不进 |
| `scripts/docker-smoke.sh:275-276` | 用 `recommendedVersionId` 找预览目标 | 改用 `defaultVersionId`（无正式版时回退 `latestVersion.id`）；或直接用 seed 作品的 `visibleVersionId` 替代字段（若后端保留兼容则注明） |
| `backend/cmd/yaji-smoke/main.go` | 未直接断言 recommended 字段 | 无需改字段；但需按 §1 改 202 流程 |

**新增测试：** `PATCH {"recommendedVersionId":...}` → `400 field_removed`；响应无该字段；发布正式版自动成为默认、预发布不改变默认、撤回默认后回退（后端 + Web 映射）。

---

## 5. 旧下载字段 / 路由：原始包 → 确定性 tarball（P0）

P1：每版本对外唯一包是确定性 `.tgz`；`work_versions` 删除 `package_sha256/package_filename/package_content_type/storage_prefix`，新增 `dist_sha256/dist_size/manifest_sha256/dist_format`；`download-ticket` 保留但返回 tarball（`sha256=dist_sha256`），Registry `/dist` 是公开拉取路径；原始上传不长期保留（api-contract §10.4/§10.11、registry-storage-mirror §3/§5/§7）。归档不使票据失效，转私/撤回/下架才失效。

| 文件:行 | 现状断言 | 建议改写 |
|---|---|---|
| `backend/internal/api/integration_test.go:344` | `version["packageSha256"] != nil` | 改 `version["dist"]` 存在且 `dist.sha256`/`size` 合法；删除 `packageSha256` |
| `backend/internal/api/integration_test.go:572-575` | 匿名 `download-ticket` 取原始包成功 | 保留端点，但断言返回确定性 tarball：字节 SHA-256 等于版本 `dist.sha256`；公开包也可走 Registry `/dist` 拉取 |
| `backend/internal/api/integration_review_agents_test.go:193-233` | 单 HTML 下载 Content-Type `text/html`、文件名 `index.html`、字节等于上传原文；ZIP 同理 | 整测试重写为 tarball 语义：`Content-Type: application/gzip`、文件名含 `.tgz`、字节 SHA-256 等于 `dist.sha256`；单 HTML 的 `.html` 原始下载不再保证 |
| `backend/internal/api/integration_review_tickets_test.go:175-320` | 下载票据绑定/撤销（原始字节） | 保留票据绑定/撤销语义，但下载内容改 tarball；转私/退出后 404 断言保留 |
| `backend/internal/api/integration_agent_transfer_test.go:100-140` | `yaji_create_download_ticket` 的 `sha256` = 原始上传字节 sha；下载字节等于上传原文 | 改为 tarball 摘要：`yaji_create_download_ticket` 结果应与版本 `dist.sha256` 一致；下载字节为 tarball；上传侧断言不变 |
| `backend/cmd/yaji-smoke/main.go:604` | `version["packageSha256"] == nil` 失败 | 改 `version["dist"]["sha256"]`；`digest` 仍校验 |
| `backend/cmd/yaji-smoke/main.go:798-876` | 下载票据 + 撤回后旧票据失效 | 保留撤回失效；下载改为 tarball 路由/摘要 |
| `scripts/docker-smoke.sh:204-247` | 下载票据 URL 的 nginx 日志脱敏 | 路径可能改变；断言"日志不含完整 token"不变，更新 redacted 路径匹配 |
| `scripts/agent-e2e-transfer.py`（经 `integration_agent_transfer_test.go` 使用） | 下载字节 = 原始上传字节、文件名保留 | 适配 tarball：本地落地 `.tgz` 并核对 `dist.sha256`；若 Agent 下载仍指原始包则与 P1 冲突 |

**新增测试（P1-06/P1-61）：** 同文件两次生成 tarball SHA-256 相同；Registry packument/manifest/dist 可拉取；private/takedown 404/410；旧 `versions/<verId>/...` 对象迁移后不存在（需 DB/S3 断言，放在迁移演练 P1-65）。

---

## 6. 旧 feedback（P1 边界：保留端点到 P2，但耦合断言的测试必须拆）

设计 §5.3 写明"旧 `feedback` 端点在 P2 被 Issues/Reports 替换并删除"；§5.2 说 `yaji_submit_feedback` 拆成 `yaji_create_issue`/`yaji_submit_report` 且"旧工具保留一个版本，按 kind 映射"。**因此 P1 期间 feedback HTTP 端点可继续工作，但所有把 feedback 与"首次公开审批"捆在一起的测试会先失败；MCP 工具清单断言会失败。** 各 owner 按下面拆分，避免把 P2 工作误塞进 P1。

| 文件:行 | 现状 | 建议 |
|---|---|---|
| `backend/internal/api/integration_test.go:410-506` | `TestApprovalOneTimeExpiryAndFeedback` 把审批 + 反馈闭环写在一个测试 | 拆：审批部分改 manual 用例（§1）；反馈部分独立成 `TestFeedbackLifecycle`，去掉 202 依赖，P1 保留 |
| `backend/internal/api/integration_test.go:474-506` | quality 提交/track/resolve/修复版 | P1 保留；修复版校验"同作品、已发布、未撤回、发布时间更晚"仍有效；补"仅预发布不能当修复版" |
| `backend/internal/api/integration_review_agents_test.go:34` | tools/list 必须含 `yaji_list_feedback_todo` | P1 保留兼容工具名 + 新增 `yaji_create_issue` 等（若 P1 实现）；至少断言新工具存在、旧工具过渡期仍在，不能只断言旧名 |
| `backend/internal/api/integration_review_agents_test.go:58-65` | 提交 quality 后 `yaji_list_feedback_todo` 可见 | P1 保留（端点未删）；若 MCP 改名，则改用新工具 |
| `backend/internal/api/integration_review_tickets_test.go:453-520` | 举报/quality 的 admin scope、内部理由 | P1 保留；P2 改 Reports 时再迁移 |
| `backend/internal/api/integration_agent_recovery_test.go:89-107`、`:213` | 原子性动作列表含 `feedback.submit` + `feedback` 表 | P1 保留反馈路径；P2 替换为 `yaji_create_issue` 后同步 |
| `backend/cmd/yaji-smoke/main.go:616-796` | 反馈/举报 10 项检查 | P1 保留（端点未删），但把 §1 审批检查拆走；P2 再改工具名 |
| `web/tests/api-mapping.test.ts:164-176` | `mapFeedback` 解析 | P1 保留；P2 删除/替换为 Issue/Report 映射 |
| `web/tests/domain.test.ts:43-67` | `updateQualityFeedback` 闭环 | P1 保留（若 Web 保留反馈入口）；否则按 P1 Web 范围标记删除，注意与 backend 同步 |
| `web/tests/admin-actions.test.ts:66-71` | `applyAdminCommand` report 处置 | P1 保留；P2 改举报队列时迁移 |

**判断标准：** P1 交付前，`grep -rn 'feedback' backend web | grep -v P2` 的剩余项必须都能在 P1 实例上跑通，或明确标注"P2 迁移"；不得让旧测试因 202 改动误红。

---

## 7. 旧审批（P0：默认路径不产生审批；manual 保留）

| 文件:行 | 现状 | 建议 |
|---|---|---|
| `backend/internal/api/integration_test.go:288-297` | `publishPublic` helper 走 202+审批 | 改为 200 直公开（§1.1） |
| `backend/internal/api/integration_agent_approval_test.go:11-82` | 首次公开必须 pending + 审批状态机 | 保留为 manual 模式测试；补默认模式"无审批"回归 |
| `backend/internal/api/integration_review_tickets_test.go:317-451` | `TestApprovalLifecycle` | 标注 manual 专属；默认实例跳过或使用 `manual` 模式 setup |
| `backend/internal/api/integration_review_agents_test.go:75-79` | `yaji_get_approval` pending | 移到 manual 用例 |
| `backend/internal/api/integration_review_agents_test.go:112-123` | 管理员撤回推荐版走审批 | 按 §1.3 改直接撤回 |
| `backend/cmd/yaji-smoke/main.go:542-583` | "首次公开：202 审批 + 批准 + 一次性消费"检查 | 默认实例改"首次公开 200 即时生效、发现流立即可见"；manual 审批另设检查/另跑 manual 实例 |
| `backend/cmd/yaji-smoke/main.go:917-960` | 管理员审批工具 + `approval.approve` 审计 | 默认模式不再有审批；改为治理动作审计（takedown/restore）或标 manual |
| `web/tests/api-mapping.test.ts:200-203` | `mapApproval` 保留 | 可保留（manual UI 仍用）；不要把它作为默认公开流程的断言 |
| `web/tests/i18n.test.ts:85` | `approvalStatusText` | 保留（manual 文案） |
| `web/tests/admin-actions.test.ts` | 无审批断言 | 无需改 |

**新增测试：** 默认模式 `PATCH visibility=public` 200 且 `approvals` 表无 pending；manual 模式 202/审批仍可用；`/api/admin/overview` 默认不统计首次公开审批，manual 才显示。

---

## 8. 其他会破坏或需补的断言

### 8.1 后端测试环境（必改，否则 P1 测试互相污染）

- `backend/internal/api/integration_test.go:140-142`：`reset()` 的 truncate 表清单缺 P1 新表：`work_slug_aliases`、`work_moderation_actions`、`work_appeals`、`analytics_events`、`analytics_seen`、`blobs`、`upload_parts`（以及迁移后重命名的列）。**建议：** 迁移 0008 落地后由 backend-platform 提供完整 truncate 列表；qa 在 P1-61 集成测试里同步。

### 8.2 类型自动识别（P1 新行为，当前测试无覆盖）

- `backend/internal/api/integration_test.go:325+` 等创建版本都用显式 `kind` 创建作品：`createWork(title, "site")` 共 29 处。P1 `kind` 可选后建议保留显式 kind 作为回归输入，另加"不传 kind → 上传后识别"用例：
  - 多文档 ZIP → `doc/collection`（夹具 `backend/testdata/p1/zips/doc-collection.zip`）
  - 根 `index.html` → `site`（`zips/site-root-index.zip`）
  - 混合包 → `bundle`（`zips/mixed-bundle.zip`）
- 夹具与生成脚本见 `scripts/p1-fixtures.sh`、`backend/testdata/p1/fixtures.json`。

### 8.3 版权协议（P1 新行为，当前测试无覆盖）

- 新增用例：MIT 双证据（`license-mit.zip`）、自定义协议（`license-custom.zip`）、冲突（`license-conflict.zip`：`package.json` MIT + `LICENSE` Apache-2.0 → 未确认公开 409、手动选择后 `source=user`、原文件保留）。
- 相关前端：`web/tests/api-mapping.test.ts` 的 `mapVersionView` 需补 `license/copyright/licenseConflict/licenseSource/dist` 映射断言。

### 8.4 MCP 工具清单（P1 新工具）

- `backend/cmd/yaji-smoke/main.go:430`：旧工具清单缺少 P1 新工具（`yaji_archive_work`、`yaji_unarchive_work`、`yaji_bookmark_work`、`yaji_get_package`、`yaji_resolve_package`、`yaji_set_version_legal`、`yaji_list_licenses` 等）。**建议：** 拆成"P1 必含新工具 + 旧工具过渡"两组断言；`yaji_bookmark_version` 原型阶段不保留旧名别名（设计 §5.2）。
- `backend/internal/api/integration_review_agents_test.go:34` 同上。
- `web/tests/agent-connect.test.ts:29`：llms.txt 必须提到 `yaji_submit_feedback`；P1 若工具改名需同步 `web/public/llms.txt:44-56`、`web/public/agent-kit/llms.txt` 与测试（frontend/文档 owner）。

### 8.5 状态/权限单测扩展

- `backend/internal/api/works_unit_test.go:16-40`：`canReadWork/canReadVersion` 只覆盖私有/公开/撤回。P1 需补六种有效状态矩阵：public/private/archived/takedown/quarantined/owner；归档可读、下架 410、隔离不可读。**不是删除，是扩展。**

### 8.6 docker-smoke 其他

- `scripts/docker-smoke.sh:153-201` 依赖 seed 数据与旧字段；发现流/我的作品断言保留，但注意 P1 seed 需按新契约重新生成（`backend/internal/seed` 属 backend-platform/seed owner）。
- `scripts/docker-smoke.sh:249-260` 未授权 MCP 401 断言不受 P1 影响，保留。
- `scripts/smoke.sh:1-4` 只是 `go run ./cmd/yaji-smoke` 的包装；**改断言要去 `backend/cmd/yaji-smoke/main.go`**，别只改脚本。

---

## 9. P1 新增测试缺口（建议由 qa 补、各 owner 配合）

1. 发布默认放行：创建（不传 kind）→ 上传 → 发布 → 公开 200；approvals 表无 pending。
2. 默认/最新/预发布：`defaultVersionId`/`latestVersion` 自动计算；撤回/隔离/预发布切换后重算；固定链接不回退（含 `version_not_found`）。
3. 包标识：中文标题拼音 slug、重名 `-2`、`@owner/slug@1.0.0` 解析、`latest`/`next`、首次发布后改 slug 409、别名 308/`redirectedTo`、`availability` 建议。
4. 类型/法务：见 §8.2/§8.3。
5. 归档只读：见 §2。
6. 下架/恢复/申诉：公开面 410/404、owner 看到理由/申诉、恢复原状态、审计；默认无首次公开审批。
7. 收藏作品级：见 §3。
8. 存储/Registry：确定性 tarball 重复一致、Registry 拉取、private/takedown 404/410、旧对象清理。
9. Agent-only 全流程：MCP 创建→分片上传→发布→公开→归档→收藏→统计；失败有 `nextSteps`（脚本 `scripts/p1-e2e.sh` 节点 8）。
10. 事件采集：同访客 30 分钟浏览去重、同日安装去重、owner 不计、无原始 IP（P1-20 单测）。

## 10. 建议改写顺序（与 P1 关键路径一致）

1. **backend-publish（Sprint 1 一起）**：`publishPublic` helper → 15 处 202 → 拆分审批/反馈测试 → 归档语义 → `works_unit_test` 状态矩阵。
2. **backend-platform（Sprint 1）**：下载/摘要 → tarball/Registry 断言 → truncate 表清单 → seed 新契约。
3. **frontend（Sprint 3）**：`recommendedVersionId/visibleVersionId` → 收藏作品级 → 归档状态 → llms/工具名。
4. **qa（随批次）**：`scripts/p1-e2e.sh` 逐节点实跑；`make smoke`/`make docker-smoke` 按新契约重写后验证；旧断言清单每批次 grep 复核一次。

---

**维护：** 本清单随契约落地更新；每项改写后在 commit message/任务 note 中引用本文行号，避免"改了但没覆盖"。复核时以本文 §0 的 grep 命令为准。
