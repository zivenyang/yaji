# P1 现状差距评审与评审门禁

**评审人：** agent-1（reviewer，只读评审）
**评审时间：** 2026-12-01 10:00（Asia/Shanghai）
**代码基线：** worktree `p1-publish-model`，HEAD `a67673c`（P1 尚未落地的基线）
**依据：** `docs/publish-model-redesign.md` v1.5（下称「设计」）、`docs/publish-model-p1-plan.md`（下称「计划」）、`docs/artifact-registry.md`、`docs/registry-storage-mirror.md`、`docs/api-contract.md`（含工作区在途的 §10 P1 增量契约）、`docs/publish-model-p1-handoff.md`
**边界：** 只读评审；不修改任何代码/迁移/脚本；本文件是唯一写入（`docs/review/`）。评审意见为差距与门禁，不代表对任何在途实现的最终验收。

**关于并发改动：** 评审期间工作区已有其他 agent 的在途文件（`backend/migrations/0008_p1_publish_model.sql`、`backend/internal/{semver,workstate,packageid,legaldoc}/`、`web/src/lib/api-{types,mapping,ts}`、`docs/api-contract.md`、`scripts/p1-fixtures.sh` 等）。本文件主体针对基线 `a67673c`；§5 的 0008 预审基于 09:59 快照（423 行），若 task-1 已更新请以复审为准。在途改动不视为已验收。

---

## 0. 结论摘要

1. **基线不是「差几个字段」，而是三套核心语义全部相反：** 首次公开走审批（`202`）、归档即隐藏/撤票、收藏绑固定版本，另有手动推荐版本与单一 `feedback` 表。P1 要换成「默认放行 + 三轴正交状态 + 作品级收藏 + 自动默认版本 + 内容寻址存储」，影响范围覆盖 `works_handlers.go`、`works_service.go`、`works_access.go`、`work_lifecycle.go`、`admin.go`、`approvals.go`、`model.go`、`migrations/`、`storage/`、`web/src` 全部主路径。
2. **最高风险是「读/写判定分散」。** 当前可见性判断散落在 `canReadWork`/`canReadVersion`、各 handler 的 `status == "published"` 检查、票据签发与票据兑换（`transfers.go`、`preview/server.go`）以及 SQL 发现流 join。P1 新增下架/隔离后，只要有一个入口漏判，就会出现「已下架仍可下载」「归档仍可发版」「隔离版本经预览站可读」等治理穿透。必须按计划 P1-10 先定唯一 `effectiveState`（task-2 `internal/workstate`），所有入口只调用它。
3. **迁移与回填的可实施性有硬约束：** 迁移器只执行内嵌 SQL、每个文件一个事务且无 dry-run（`backend/internal/db/db.go:183-260`）；而设计 §4.12/§7.2 要求的拼音 slug、default/latest 指针、确定性 tarball/manifest、旧对象删除都需要应用代码（tarball/manifest/旧对象还需要对象存储）。**0008 只能做 schema 与可 SQL 回填；其余必须有独立 P1-02 回填命令与后续收紧迁移，目前任务树里没有 owner。**
4. **0008 草案（09:59 快照）发现 1 个阻塞级 + 1 个高危问题：** 缺 `work_versions.prerelease` 列（迁移会在 `comment/update/index` 处直接失败）；治理/申诉外键 `on delete cascade` 与设计「下架/申诉记录必须保留」冲突。另有不可变触发器阻止 P1-02 回填 `dist_*`、重复执行会误删 manual 审批等，详见 §5.3。
5. **测试真实性有两个系统性漏洞：** `make verify` 只跑 `go test ./...`，缺少 `YAJI_TEST_DATABASE_URL`/`YAJI_TEST_S3_ENDPOINT` 时全部集成测试 `t.Skip`（`backend/internal/api/integration_test.go:54-69`），命令仍会成功；Web 测试是 fetch stub 单测（`web/package.json:9-11`），没有浏览器/真接口验证。门禁必须要求 `make test-integration`、`make smoke`、`p1-e2e.sh`、浏览器走查的**原始输出证据**，而不是只看 `make verify` 绿灯。
6. **有 8 处设计矛盾/未决语义需 lead 决策（§3）**，其中 D-01（收藏旧 `versionId` 是 400 还是忽略）、D-02（管理员单版下架=隔离还是撤回）、D-03（治理记录随用户/作品删除还是保留）、D-05（30 分钟浏览去重的存储口径）会直接决定实现与测试断言。

---

## 1. 现状速览（与 P1 相关的事实）

| # | 事实 | 证据 |
|---|---|---|
| F1 | 首次公开创建 `work.publish` 审批，返回 `202`；批准后才公开 | `backend/internal/api/works_handlers.go:312-355`、`:472-522`（`202` 在 `:518`） |
| F2 | 管理员撤回公开作品的推荐版需另一名管理员审批 | `backend/internal/api/admin.go:158-195` |
| F3 | 归档 = 从发现/用户空间/关注流隐藏 + 撤销全部票据 + 仅所有者可读 | `backend/internal/api/work_lifecycle.go:16-53`；`works_service.go:61-88`；`works_handlers.go:87-95` |
| F4 | 收藏固定版本：请求必须有 `versionId`，列表返回版本状态/不可用原因 | `backend/internal/api/works_access.go:61-102`、`:420-478`；`backend/migrations/0001_init.sql:210-216` |
| F5 | 默认展示版本 = 手动 `recommended_version_id`；发布只在指针为空时填充，撤回置空不回退 | `works_handlers.go:399-417`、`:800-805`、`:881-884`；`works_service.go:97-113` |
| F6 | 版本状态只有 `draft/validating/ready/published/withdrawn`，无 `quarantined`/扫描字段 | `backend/migrations/0001_init.sql:107-134`；`backend/internal/model/model.go:114-144` |
| F7 | 对象键按版本目录 `versions/<verId>/...`，无内容寻址/确定性 tarball/manifest | `backend/internal/storage/storage.go:189-192`；`works_handlers.go:703-713`；`transfers.go:284-308` |
| F8 | 无作品级下架/申诉/治理动作/统计事件/包名/Registry/类型自动识别/版权协议 | 路由 `backend/internal/api/server.go:102-173`；`model.go:83-105`；全仓无 `analytics`/`slug`/`moderation_state` 代码（grep 为空） |
| F9 | 现有可复用的正确基础：幂等中间件、operation/audit、票据绑定、版本不可变触发器、迁移 advisory lock | `idempotency.go:84-159`；`server.go:322-405`；`transfers.go:238-324`；`0001_init.sql:141-177`；`db.go:183-260` |
| F10 | 发现流/用户空间 SQL 强制 `recommended_version_id` 已发布 + `archived_at is null`，导致「仅预发布/无版本」与归档作品不可见 | `works_handlers.go:87-95`；`users_handlers.go:39-49`、`:84-88` |

---

## 2. 差距清单（按分类）

> 每条格式：**现状/证据 → P1 目标（设计章节）→ 影响与建议验收集**。`owner` 指建议承接任务（task-2/3 为当前任务树 ID；未建任务以 P1-xx 表示）。

### 2.1 权限

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| PERM-01 | **归档读权限与票据错误。** 归档后非所有者读作品/版本直接 404（`canReadWork` 归档分支只允许 owner；`canReadVersion` 归档直接 false），归档事务撤销全部票据（`:45`），新票据签发也走上述判定，因此归档后读者既拿不到新票据、旧票据也被撤。设计明确「归档只读可见、不撤票、读者操作保留」。 | `works_service.go:61-88`；`work_lifecycle.go:37-46`；`works_access.go:256-268`、`:314-326` | 设计 §3.4（`:482-506`）、§7.3（`:1663-1664`）、验收 §8.2（`:1722`） |
| PERM-02 | **作品级下架完全缺失。** 无 `moderation_state/taken_down_at/takedown_action_id` 字段、无治理路由、无 410/404 下架语义；所有读路径只看 visibility/archived/status。 | `model.go:83-105`；`server.go:102-173`；`works_service.go:61-88` | 设计 §3.5（`:508-565`）、§4.1（`:836-850`）、§5.4（`:1403`）、验收 §8.2（`:1723`） |
| PERM-03 | **归档写操作守卫缺失。** 归档后所有者仍可创建/发布/撤回版本、改资料（createVersion/publish/withdraw/patch 均不检查 `archived_at`）。设计：归档后所有作品写操作停止，仅解档/删除可用。 | `works_handlers.go:284-299`、`:568-583`、`:761-776`、`:832-857`；`works_access.go:65-102` | 设计 §3.4（`:488-504`）、错误码 `work_archived`（`:1402`） |
| PERM-04 | **管理员默认列表与总览口径未改造。** 管理作品列表要求「有已发布推荐版 + public」，只列公开；总览统计 feedback；设计要「公开 + 已下架」、总览改为举报/申诉/隔离/失败作业/活跃成员，默认无审批。 | `admin.go:15-57`；`model.go:581-586` | 设计 §5.1（`:1255-1256`）、§6.4（`:1499-1508`）；api-contract §10.6（`:452-453`） |
| PERM-05 | **默认放行/manual 配置缺失。** 首次公开无条件走审批，config 无 `PUBLISH_REVIEW`；设计要求 `auto` 默认 200，`manual` 才 202。 | `config.go:114-159`；`works_handlers.go:312-325`、`:518-521` | 设计 §3.3.1（`:256`）、§3.3.3（`:299-302`）；api-contract §10.12（`:517`） |
| PERM-06 | **收藏权限与不可读展示错误。** `PUT bookmark` 强制 `versionId`；`GET /api/me/bookmarks` 对不可读作品直接 `continue` 丢弃，设计要求保留并显示「已下架/已归档/已转私/不可读」状态。 | `works_access.go:61-92`、`:440-474` | 设计 §3.6（`:571-575`）；api-contract §10.4（`:377-379`） |
| PERM-07 | **管理员私有内容边界/break-glass 未决。** 基线管理员不能读私有（正确），但设计 §3.5.4 要求举报/申诉/法务场景可限时 break-glass；P1 任务树无 break-glass，api-contract §10.1（`:283`）却写「P1 先落审计与限时接口」。需明确 P1 是否实现（见 D-04）。 | `works_service.go:61-73`；`feedback.go:429-448`；P1 任务树 | 设计 §3.5.4（`:544-552`） |

### 2.2 数据一致性

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| DATA-01 | **无 default/latest 双指针与 SemVer 重算。** 发布只 `coalesce(recommended_version_id, $2)`；撤回默认版置空不回退；无 SemVer 优先级比较（只有正则 `semverRe`），版本列表按 `published_at desc` 排序。P1 要求发布/撤回/隔离/改预发布时自动重算，且固定版本链接不回退。 | `works_handlers.go:800-805`、`:881-884`、`:540`；`works_service.go:22`、`:97-113` | 设计 §3.3.5（`:319-349`）、§4.2（`:935`）、验收 §8.2（`:1702-1705`） |
| DATA-02 | **预发布/隔离/扫描字段缺失。** 无 `prerelease`、`scan_state`；状态机无 `quarantined`；无 `PATCH /versions/{id}` 入口（不能改预发布或确认法务）。 | `0001_init.sql:112`；`server.go:109-112`；`model.go:114-144` | 设计 §4.2（`:899-938`）、§5.1（`:1244-1248`） |
| DATA-03 | **归档事务语义要改。** 现状归档在事务内撤票并取消 pending 审批；P1 要求不撤票。同时需明确「归档时 pending manual 审批」如何处理（建议取消，避免解档后误执行），并给 audit。 | `work_lifecycle.go:37-46` | 设计 §3.4（`:485`）、§7.3（`:1663-1664`） |
| DATA-04 | **下架/恢复/申诉没有事务模型。** 必须一次事务完成「works 状态 + work_moderation_actions + 票据撤销 + audit」；恢复要按 actionId 回到下架前 visibility+archived；申诉要校验 owner/30 天/未处理，且不自动恢复。 | 无实现；表见 0008 草案 `:354-393` | 设计 §3.5.2-§3.5.5（`:520-559`）、§4.6（`:1045-1073`）、api-contract §10.6（`:441-458`） |
| DATA-05 | **WorkCard/VersionSummary 视图字段缺一大半。** 无 `state/archivedAt/moderation/defaultVersionId/latestVersion/kindStatus/license/copyright/stats/capabilities(canArchive/canAppeal…)`；版本无 `prerelease/isDefault/isLatest/dist`。 | `model.go:346-370`、`:407-441`；`works_service.go:215-246`、`:372-378` | 设计 §5.1（`:1286-1317`）；api-contract §10.2-10.3（`:284-356`） |
| DATA-06 | **可空列与 Go 扫描不兼容（高危）。** `db.One/All` 用 `pgx.RowToStructByNameLax`（多余列可忽略，但 NULL 扫进非指针字段会报错）；`model.Work.Kind string`、`model.Work.Slug` 尚未存在。0008 让 `kind` 可空、`slug` 可空后，任何 pending 作品 `select *` 都会扫描失败。必须改 `*string` 或查询侧 `coalesce`，并同步 JSON 输出（`kind:null`）。 | `db.go:127-155`；`model.go:83-105`；0008 草案 `:40`、`:52` | 设计 §4.1（`:826-850`）、§4.9（`:1101-1103`） |
| DATA-07 | **原始事件采集缺失。** 全仓无 analytics/HMAC 访客键/`X-Yaji-Surface`；config 无统计密钥。设计「浏览 30 分钟窗口、预览/安装按天去重、owner 排除」在存储口径上本身有矛盾（见 D-05）。 | grep `analytics`/`X-Yaji-Surface` 为空；`config.go:114-159` | 设计 §3.8.1-§3.8.3（`:698-775`）、计划 §1.1（`:19`） |
| DATA-08 | **归档作品的发现/计数口径未改。** 发现流、用户空间、公开作品数全部排除归档；设计要默认包含、降权、可筛选，并保留「已归档」徽标。另需明确 `publicWorks` 是否含归档/仅预发布/无版本作品。 | `works_handlers.go:90`、`:94`；`users_handlers.go:39-49`、`:84-88` | 设计 §3.4（`:484`）、§6.1（`:1458`）、§7.3（`:1663`） |
| DATA-09 | **公开版本可读判定分散在 handler。** 下载/预览/文件/Fork/列表各自比较 `status == "published"`，P1 增加 `quarantined`/`taken_down` 后极易漂移；应统一由 `workstate` 纯包判定（task-2），handler 只做 404/410/409 映射。 | `works_access.go:269-272`、`:331-334`；`transfers.go:258-261`；`works_handlers.go:919-922`；`works_service.go:109` | 计划 P1-10（`:66`）；设计 §3.2（`:201-212`） |

### 2.3 迁移

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| MIG-01 | 无 0008；0001 schema 与目标差异见 §5.2。历史迁移不可改，只能新增文件。 | `backend/migrations/`（仅 0001-0007）；`embed.go` | 计划 §5（`:131-140`）、设计 §4.12（`:1212-1220`） |
| MIG-02 | **旧字段/旧行为必须同批删除**：`recommended_version_id`（后端/seed/web/tests/docs 共 40+ 引用）、`package_sha256/package_filename/package_content_type/storage_prefix`、`bookmarks.version_id`、首次公开审批默认路径。谁先合并谁破坏编译/运行，必须同一批并由 lead 控制顺序。 | grep：`recommended_version_id` 命中 `0001_init.sql:90,138`、`model.go:92,355`、`works_handlers.go:87,92,305,399-426,801,882,991`、`works_service.go:99-229`、`admin.go:49,158`、`users_handlers.go:43,87`、`backend/internal/seed/seed.go:211`、`web/src/features/*`、`web/tests/*`、`docs/api-contract.md:64,98` | 设计 §5.3（`:1374-1384`）、§7.2（`:1619`）、计划 §5（`:140`） |
| MIG-03 | **SQL 迁移无法完成回填**：拼音 slug、default/latest（要 SemVer 比较）、tarball/manifest 生成与写 blobs、旧对象删除，都需要应用/S3。迁移器只执行 SQL（`db.go:242-250`）且无 dry-run。 | `db.go:183-260`；设计 §4.12（`:1215-1220`）、§7.2（`:1614-1629`） | 计划 P1-02（`:56`）、P1-65（`:110`）；**当前无任务 owner（见 PLAN-01）** |
| MIG-04 | **回填顺序/幂等/dry-run 无工具支持。** 必须先加 nullable 列 → 回填 → 收紧 not null/唯一索引（slug）；中途失败要可重试；设计要求可 dry-run，但 runner 无此能力。 | 设计 §4.1（`:866`）、§4.12（`:1214-1217`）、§7.1（`:1603`）；`db.go:183-260` | 计划 §5（`:139`）、P1-65 |
| MIG-05 | **索引需重排。** 0007 的 `works_public_active_idx ... where archived_at is null` 建立在「归档隐藏」语义上；P1 默认包含归档，旧索引/查询需替换或明确仅用于「隐藏归档」筛选。设计 §4.8 要求发现流索引含 `moderation_state`。 | `0007_work_archive.sql:4`；设计 §4.8（`:1085`） | 计划 §5（`:137`） |
| MIG-06 | **model 与 DB 一致性门禁缺失。** 0008 新增/删除列后，所有 `select *` struct 必须同步；`package_sha256` 等删除会让 `model.Version` 编译失败/seed 写失败；新增 nullable 列见 DATA-06。 | `db.go:127-155`；`model.go:114-144`；`backend/internal/seed/seed.go:211` | task-1 验收（model 字段 + 编译接线） |
| MIG-07 | **服务启动即迁移，旧二进制与 0008 不兼容。** `db.Migrate` 在启动时执行，0008 删除旧列后旧代码无法运行；原型阶段可接受，但必须保证「代码+迁移+Web+测试同批」，禁止灰度混跑。 | `backend/internal/db/db.go:183-260`；设计 §1.6（`:123-132`）、§7.1（`:1596-1606`） | 计划 §2「发布策略」（`:43`） |
| MIG-08 | **0008 草案本次预审的具体阻塞项**见 §5.3（缺少 `prerelease` 列、治理外键级联删除、回填被触发器阻止、重复执行误删 manual 审批等）。 | 0008 草案 09:59 快照 | task-1 验收 |

### 2.4 错误码与契约

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| ERR-01 | **§5.4 新错误码基本都未实现**，现有代码用 `invalid_state`/`invalid_recommended_version`/`work_not_public` 等泛化码；P1 要用 `slug_taken/slug_locked/kind_mismatch/kind_pending/legal_confirmation_required/license_conflict/no_stable_version/no_prerelease/work_archived/work_taken_down/work_quarantined/field_removed/upload_*`。 | `server.go:492-506`；`works_handlers.go:393`、`:411`、`:788`、`:869`；`admin.go:95` | 设计 §5.4（`:1388-1410`）；api-contract §10.1（`:254-283`） |
| ERR-02 | **`field_removed`/`410`/404 配置缺失。** `PATCH recommendedVersionId` 仍被接受并写库；无 `work_taken_down` 分支；无 `YAJI_TAKEDOWN_PUBLIC_STATUS`。 | `works_handlers.go:305`、`:399-417`；`config.go:114-159` | 设计 §5.3（`:1378`）、§5.4（`:1403`、`:1405`）；api-contract §10.4（`:365`）、§10.11（`:510`） |
| ERR-03 | **`202` 契约切换涉及后端/Web/smoke/测试四处，必须同批。** 默认 auto 返回 200；manual 才 202；管理员撤回不再需要第二管理员审批（设计默认），保留可选配置。 | `works_handlers.go:518-521`；`admin.go:158-195`；`web/src/lib/api-mapping.ts:491-510`；`backend/cmd/yaji-smoke/main.go:542-580` | 设计 §3.3.1（`:256`）、§3.5.6（`:561-565`）、§5.3（`:1381`）；api-contract §10.1（`:255`） |
| ERR-04 | **错误详情形状要复用但需门禁。** `httpx` 已支持 `details/operationId`（`:35-56`、`:106-120`），新错误码要在 `details` 带 `suggestions/candidates/evidenceFiles/detected`；MCP 错误也要带 `nextSteps`。 | `backend/internal/httpx/httpx.go`（`APIError`:35-56、`WriteError`:106-120） | 设计 §5.2（`:1367-1372`）、§5.4（`:1412`）；api-contract §10.9（`:485`） |
| ERR-05 | **幂等语义要覆盖新写操作。** 中间件只在带 `Idempotency-Key` 时生效；发布/归档/下架/恢复/申诉/上传 complete 必须支持重放与同键异体 409，且 MCP 工具同步。 | `idempotency.go:84-159`；设计 §5.4（`:1413`）；api-contract §10.1（`:282`） | task-3 验收 + 新 API 测试 |

### 2.5 存储与 Registry

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| STORE-01 | **无内容寻址 blobs/manifest。** 对象键按版本目录，同一个字节无法去重；存储接口只支持整包 `Get`（上限 32MiB），无 blob/manifest 概念。 | `storage.go:24-31`、`:92-110`、`:189-192`；`works_handlers.go:703-713` | 设计 §3.3.9（`:470-474`）；registry-storage-mirror §2-4（`:17-64`）；计划 P1-06 |
| STORE-02 | **无确定性 tarball。** `PackageSHA256` 是上传原始字节的摘要；下载直接回放原始上传包；无 `dist_sha256/dist_size/dist_format/manifest_sha256`。 | `artifacts.go:70-79`；`works_handlers.go:694-701`；`transfers.go:284-308` | 设计 §3.3.9（`:471`）、§4.2（`:930`）、§4.9（`:1105`）；registry-storage-mirror §3（`:33-57`）；验收 §8.2（`:1709`） |
| STORE-03 | **上传只有单文件。** `POST /api/transfers/uploads` 只接受 ≤10MiB 单文件与一次 PUT；无 `mode/part_size/part_count/upload_parts/complete/状态查询/续传/过期清理`。 | `transfers.go:42-109`；`0001_init.sql:282-298` | 设计 §5.5（`:1418-1433`）；计划 P1-04/P1-19/P1-33；api-contract §10.7（`:460-473`） |
| STORE-04 | **无包/Registry API。** 无 `/api/packages/*`、`/api/registry/*`；无 slug/packageName/ETag/packument/dist-tags。 | `server.go:102-173`；`model.go:83-105` | 设计 §3.3.6（`:351-362`）、§5.1（`:1234-1243`）；artifact-registry §0.6（`:93-104`）；registry-storage-mirror §5（`:66-82`） |
| STORE-05 | **内容寻址后的泄漏面要提前约束。** 私有/公开共享 blob 时，不能提供公共 `/blobs/{hash}`；Registry 的 404/410、缓存、ETag 都不能泄露私有/下架包存在性；镜像 P2。 | registry-storage-mirror §5（`:80-82`）、§2（`:25-28`）、§6.2（`:108`） | 计划 P1-06/P1-32；api-contract §10.5（`:434-435`） |
| STORE-06 | **旧对象迁移/删除无实现、无任务。** 设计要求旧 `versions/<verId>/...` 生成 tarball/manifest 后删除、不双读；当前只有旧键存在。 | `storage.go:190`；设计 §4.12（`:1220`）、§7.2（`:1629`） | 计划 P1-02/P1-65；**无 owner（PLAN-01）** |

### 2.6 Web

> 说明：评审期间 `web/src/lib/api-types.ts`/`api-mapping.ts`/`api.ts` 已有在途改动（agent-5）。以下按基线行为列差距，验收以最终实现 + 门禁为准。

| ID | 差距 | 证据 | P1 目标 |
|---|---|---|---|
| WEB-01 | **审批 UI/202 处理仍是一等路径。** Studio 公开按钮轮询审批状态；后台有审批队列页；`parseApprovalOutcome` 专门解析 202；管理员撤回也解析 202。P1 auto 模式应一次生效、无审批卡片；manual 才显示队列。 | `web/src/features/studio.tsx:175-196`；`web/src/features/admin.tsx:28`、`:37`、`:89-90`、`:136-179`；`web/src/main.tsx:39`；`web/src/lib/api.ts:270-275`、`:427-434`；`api-mapping.ts:491-510` | 设计 §6.3（`:1482`）、§6.4（`:1499`）；api-contract §10.10（`:501`） |
| WEB-02 | **推荐版本 UI 遍布 Studio/详情/证据/后台**（「设为推荐」下拉、推荐徽标、四步发布流程含 recommend 步骤）。P1 删除手动推荐，改默认/最新/预发布徽标。 | `studio.tsx:159`、`:207`、`:412`、`:457`、`:529-537`、`:558-575`；`work-detail.tsx:116`、`:140`；`version-evidence.tsx:47`、`:69`；`admin.tsx:104-127` | 设计 §3.3.5（`:319-324`）、§6.3（`:1490-1491`） |
| WEB-03 | **归档/下架展示不完整。** 只有 Studio 归档页签与徽标；详情无「只读提示/主操作保留」，发现流无「含归档 + 隐藏归档筛选」，无下架 410 页面/owner 通知/申诉入口，无后台治理（申诉/隔离/内容治理）页面。 | `studio.tsx:66-73`、`:155`、`:394-413`、`:486`；`main.tsx:37-44`（无 `/admin/moderation`）；设计 §6.1-6.4 | 设计 §3.4（`:480-486`）、§3.5.3（`:536-542`）、§6.2/§6.4（`:1465-1530`）；api-contract §10.10（`:502-504`） |
| WEB-04 | **收藏仍是固定版本语义。** `api.bookmark(workId, versionId)`；收藏卡显示版本状态/不可用原因；`saved-feed` 用 `versionId` 生成固定版链接，测试断言「推荐版不得覆盖收藏版」。P1 改作品级：收藏跟随作品，状态为归档/下架/转私/不可读。 | `api.ts:317-323`；`api-types.ts` BookmarkView（基线 `:551-557` model）；`community.tsx:687-699`；`saved-feed.ts:3-6`、`:93-101`；`web/tests/api-client.test.ts:55-77`、`saved-feed.test.ts:3-101` | 设计 §3.6（`:571-575`）、§5.1（`:1251-1253`）；api-contract §10.4（`:377-379`） |
| WEB-05 | **创建/详情新能力缺失：** 创建页有类型选择（创建 API 必填 kind）；无 slug/packageName 展示与可复制包引用；无法务卡（LICENSE 发现/冲突确认）；无文档目录（无主文档）；无「仅预发布/暂无可用版本」空状态；无预发布二次确认；无 `dist_sha256` 展示；统计/公开安装量开关缺失。 | `studio.tsx:240`（`kind as WorkKind`）；`web/src/lib/i18n-messages.ts:638,647`（「制品」主名词）；详情/版本组件基线；设计 §3.3.7-§3.3.8、§6.2-6.3 | 设计 §3.3.7（`:401-406`）、§3.3.8（`:485-489`）、§6.2（`:1465-1478`）、§6.3（`:1480-1495`）；api-contract §10.10（`:503-505`） |
| WEB-06 | **错误码/文案/i18n 未同步。** 新错误码缺中文可执行文案；「制品」仍作主名词（`studio.upload.*`、样例数据）；审批/推荐文案需删除。 | `web/src/lib/i18n-messages.ts:638`、`:647`；`sample-data.ts:66-67`；`api-errors.ts` 基线 | 设计 §5.4（`:1388-1410`）、§6.6-6.7（`:1538-1567`）；api-contract §10.10（`:505`） |

### 2.7 测试真实性

测试真实性是 P1 的独立风险类别（现有断言失真 + 假通过），单列在 §4，含「会失效断言清单」「假通过风险」「QA/lead 行动」。此处不重复，门禁见 §6 第 6 项。

### 2.8 计划与覆盖缺口（任务树）

| ID | 差距 | 说明 |
|---|---|---|
| PLAN-01 | **P1 后半段没有任务 owner。** 当前任务树只有：task-1 迁移/model、task-2 semver/workstate、task-3 发布治理 API、task-4 内容纯包、task-5 Web、task-6 QA、task-7 评审。P1-06 存储/确定性 tarball/Registry、P1-04/19/33 上传分片、P1-05/20 事件采集、P1-32 包/Registry API、P1-40 MCP、P1-41 限流/配额、P1-02/P1-65 回填与迁移演练、P1-64 文档同步 **均未建任务**（handoff 建议的 backend-platform 职责尚未落到任务）。**lead 需在第一批完成前补齐，否则 P1 关键路径（迁移→读权限→默认版本→API→MCP→Web→e2e）会断在 Registry/MCP/回填。** |
| PLAN-02 | **验收矩阵未按阶段裁剪。** 设计 §8.2 是整体矩阵，包含 P2 Issues/举报/通知与 P3 统计去重；P1 计划 §6 清单又不含「异步隔离」而设计 §8.2（`:1721`）含。需要 lead 明确 P1 的验收子集与证据映射，否则「PASS」口径不一。具体冲突见 D-06。 |
| PLAN-03 | **新增配置/环境变量无任务。** `YAJI_PUBLISH_REVIEW`、`YAJI_ADMIN_TAKEDOWN_APPROVAL`、`YAJI_TAKEDOWN_PUBLIC_STATUS`、统计 HMAC secret（设计 §3.8.2 `:715`）不在 `config.go`/`.env.example`/部署文档；api-contract §10.12（`:513-519`）已冻结变量名，需随 task-1/task-3 同批接线。 |

---

## 3. 设计矛盾与需 lead 决策（D）

| ID | 矛盾点 | 证据 | 建议 |
|---|---|---|---|
| **D-01** | **收藏旧 `versionId`：400 还是忽略？** 设计 §3.6 明确「旧 `versionId` 请求返回 `400 invalid`」；§5.1「请求体可省略；忽略 `versionId`」；§5.3「视为无效/忽略」；新 api-contract §10.4「忽略 versionId」但 §10.11「`400 invalid`」。四处不一致，直接影响测试断言与 MCP 行为。 | 设计 `:586`、`:1251`、`:1379`；api-contract `:377`、`:510` | 二选一写入 §5.4/api-contract，并由 QA 加负向测试。倾向 **400 invalid**（与「不做兼容层」原则一致，且能尽早暴露旧客户端）。 |
| **D-02** | **管理员「单版下架」= 隔离还是撤回？恢复语义？** §3.5.2 写「单版隔离/撤回」（两个语义混写）；§4.2 明确 `quarantined` 恢复规则；§4.6 动作枚举含 `quarantine/restore_version`。若单版下架把版本置 `withdrawn`，则「恢复单版」会与 0001 不可变触发器「withdrawn 不可复活」冲突；若置 `quarantined`，则「撤回」语义不成立。 | 设计 `:523`、`:525`、`:936`、`:1051`；`0001_init.sql:165-169`；0008 草案 `:207-216` | 建议 P1 明确：**管理员单版下架 = `quarantined`（可恢复）；`withdrawn` 只属于所有者主动撤回（不可恢复）**。同步写清 `work_moderation_actions.action` 与 `scope/version_id` 的对应关系，并据此加 DB CHECK。 |
| **D-03** | **治理记录是否随用户/作品删除而级联删除？** 设计要求强制干预必须留痕、下架数据保留、申诉与审计可恢复；0008 草案 `work_moderation_actions.actor_id ... on delete cascade`、`work_appeals.action_id ... on delete cascade`、`work_appeals.work_id ... on delete cascade`、`work_moderation_actions.work_id ... on delete cascade`。这会导致删用户/删作品时治理历史消失。 | 设计 `:515`、`:532`、`:541`；0008 草案 `:354-367`、`:374-385` | 建议：治理/申诉记录**不随用户级联删除**（`actor_id` 可空 + `on delete set null`；或 `restrict`），`work_id` 删除时**保留**治理记录（可改为 nullable 或独立归档表）。若产品坚持「删除作品即清内容与治理」，必须显式降级验收并告知法务风险。 |
| **D-04** | **「默认放行」前置条件 vs P1 范围。** 设计 §3.3.4 要求公开实例开启默认放行前「举报入口、下架/恢复、申诉、通知」同批可用；P1 计划 §1.2 明确 Issues/举报/通知在 P2；P1 又有下架/申诉。api-contract §10.6 总览仍保留 legacy `reports/quality`，§10.9 说 feedback 工具保留到 P2。需明确 P1 的治理入口是「沿用旧 feedback 举报队列」还是「等 P2」。 | 设计 `:306-315`；计划 `:26-31`；api-contract `:452`、`:495` | 建议 P1 明确「举报入口沿用现有 `feedback.kind=report` + 管理队列（不新增 issues/reports 表），通知用 owner 的 `GET /works/{id}/moderation` + 站内文案替代；P2 再替换」。否则 §3.3.4 无法满足，验收矩阵需注明例外。 |
| **D-05** | **浏览去重「30 分钟窗口」与 `analytics_seen` 按天主键冲突。** §3.8.1 要求浏览按「同访客+同作品+30 分钟」去重；§3.8.2/§3.8.3 的去重表主键只有 `bucket_date`（天），无法表达 30 分钟窗口；api-contract §10.8 同时重复两种口径。 | 设计 `:700`、`:716`、`:765-772`；api-contract `:478`；0008 草案 `:414-421` | 建议 **P1 只落原始事件、不做任何去重/聚合**（P1 计划本就只采集）；把「30 分钟窗口」的落库方式留给 P3 决策（增加 `bucket_30m` 或事件查询），并在 P1 文档标注「口径未实现」。 |
| **D-06** | **P1 是否包含异步隔离？** 设计 §3.3.4 说「异步恶意扫描可以后补，但必须有队列和隔离状态」；§8.2（`:1721`）把「模拟恶意扫描命中 → quarantined → 管理员队列 → 通知」列为验收场景；P1 计划 §6 清单没有该场景，也没有扫描器任务。 | 设计 `:310`、`:1721`；计划 `:142-158`；task 树 | 建议 P1 交付「`quarantined` 状态 + 管理员单版隔离/恢复 API + 对外不可见」；**异步扫描器与通知留 P2**，验收矩阵按此裁剪并标注。若坚持 P1 跑扫描器，需要新增任务与安全评审。 |
| **D-07** | **`works.takedown_action_id` 恢复后置空还是保留历史？** 设计 §4.1：「恢复后置空或保留历史，以 action 状态为准」；0008 草案用 FK `on delete set null`，但未定义恢复时是否清空；不同选择影响 `GET /works/{id}/moderation` 与审计一致性。 | 设计 `:893`；0008 草案 `:391-393`；api-contract `:441-443` | 建议：**恢复时把 `takedown_action_id` 置空，历史动作只通过 `work_moderation_actions` 查询**；`moderation_state='taken_down'` 与指针非空必须由应用在同一事务维护（可加 CHECK 或由 task-7 复审）。 |
| **D-08** | **迁移/回填机制与「dry-run/幂等」承诺不匹配。** 设计 §7.1 要求迁移幂等、可 dry-run；runner 只有一次执行/无 dry-run；拼音/tarball 回填无法 SQL。task-1 已选择「slug 先 nullable」，但设计 §4.12 第 4 步要求 0008 后置 not null。 | `db.go:183-260`；设计 `:1603`、`:1214-1217`；0008 草案 `:9-12` | 建议拆为：**0008 schema（nullable）+ P1-02 应用回填命令（可 dry-run/幂等）+ 0009 收紧约束**，并在计划/验收中写清三步证据。不要把「slug not null / 无旧对象」写成 0008 单文件验收。 |

---

## 4. 测试真实性抽查

> 结论先行：基线测试对旧契约覆盖较扎实，但 P1 会大面积失效；`make verify` 的绿灯不能证明 P1 可用。注意 `scripts/smoke.sh` 只是 4 行包装（`go run ./cmd/yaji-smoke`，`scripts/smoke.sh:1-4`），smoke 的真实断言在 `backend/cmd/yaji-smoke/main.go`，下文统一按后者列。以下「将失效」与「假通过」清单供 lead/QA 建 task 与改写断言。

### 4.1 会因 P1 失效的现有断言

| ID | 文件:行号 | 现有断言 | P1 后应改为 |
|---|---|---|---|
| T-01 | `backend/internal/api/integration_test.go:288-297` | `publishPublic` 辅助固定 `PATCH visibility` 期望 `202` + 审批 | auto 模式改 200；manual 模式另建 fixture/helper |
| T-02 | `integration_test.go:410-472` | `TestApprovalOneTimeExpiryAndFeedback` 全流程依赖首次公开审批 | 拆成「auto 无审批」+「manual 审批语义」两条；后者需实例配置 `YAJI_PUBLISH_REVIEW=manual` |
| T-03 | `integration_test.go:421-423` | 首次公开断言 `202` | 200 + WorkCard `visibility=public` |
| T-04 | `integration_test.go:380-389` | 「撤回推荐版后 version 为空，不回退」 | P1 默认版自动回退到下一个正式版；固定版仍 404；补「无正式版 → defaultVersionId=null」 |
| T-05 | `integration_test.go:344` | `version["packageSha256"] != nil` | 改 `dist.sha256`/`manifestSha256`；旧字段删除 |
| T-06 | `integration_review_tickets_test.go:258`、`:303`、`:330-333`、`:362-367`、`:381`、`:399`、`:411`、`:421` | 多处 `PATCH visibility` 期望 202 + `approvals` 批准 | auto 改 200；manual 用例单独建 fixture |
| T-07 | `integration_review_agents_test.go:75` | 同上 202 | 同上 |
| T-08 | `integration_agent_approval_test.go:10-80` | 整个文件验证首次公开审批/自批/过期/一次性消费 | 仅保留在 manual 模式；必须显式设置配置，避免默认 auto 下失败后误删覆盖 |
| T-09 | `lifecycle_integration_test.go:32-34` | 归档后非 owner 应 404 | 改 200 + `archived=true` + 只读提示；非 owner 预览/下载/Fork 仍可用 |
| T-10 | `lifecycle_integration_test.go:50-59` | 归档不计入 `publicWorks`、不进入发现流 | 默认包含并带徽标/降权；补「隐藏已归档」筛选断言；`publicWorks` 口径需产品确认 |
| T-11 | `works_unit_test.go:16-43` | `canReadWork/canReadVersion` 只覆盖 private/public/withdrawn/ready | 加 archived / taken_down / quarantined / admin 组合矩阵；应与 task-2 `workstate` 表驱动测试对齐（或删除重复单测） |
| T-12 | `integration_test.go:138-146` | `reset` TRUNCATE 列表写死旧表 | 增加 `blobs` 等无 FK 新表（有 FK 的可由 `cascade` 清理），否则跨用例数据泄漏 |
| T-13 | `backend/cmd/yaji-smoke/main.go:542-580` | smoke 首次公开期望 202 + 审批 + 重复批准 409 | auto 改 200；manual 才保留审批；`cleanupSmoke` 里撤回/转私逻辑按新契约调整 |
| T-14 | `backend/cmd/yaji-smoke/main.go:406-425` | `notifications/initialized` 期望 202 | **不要改**（协议层 202，与公开审批无关）；标注避免误改 |
| T-15 | `scripts/docker-smoke.sh:270-280` | 从发现流取 `recommendedVersionId` 作为预览票据目标；取不到时**整段票据测试静默跳过** | 改 `defaultVersionId`；取不到时输出 `SKIP`/`FAIL` 并说明，不得静默 |
| T-16 | `web/tests/api-mapping.test.ts:145-156` | `parseApprovalOutcome(202)` 暴露 approvalId、work=null | auto 改 200 + work；202 仅 manual 分支保留 |
| T-17 | `web/tests/api-mapping.test.ts:100-115` | bookmark 固定版 + readability verdict | 改作品级（`bookmarkedAt/readable/unavailableReason`，无 versionStatus） |
| T-18 | `web/tests/api-client.test.ts:55-77` | `/api/me/bookmarks` 返回固定版本状态 | 改作品级状态；`api.bookmark(workId)` 无 body |
| T-19 | `web/tests/saved-feed.test.ts:3-101` | 收藏固定版链接、「推荐版不得覆盖收藏版」、版本不可用分类 | 按作品级收藏重写；固定版链接改由作品详情选择器承担 |
| T-20 | `web/tests/admin-actions.test.ts:45`、`api-mapping.test.ts:237-239` | `recommended:null`；`archived` 映射 | 删除推荐字段断言；archived/state/moderation 映射按新 WorkCard 重写 |

### 4.2 假通过风险（必须由门禁拦截）

| ID | 风险 | 证据 | 建议 |
|---|---|---|---|
| F-01 | **`make verify` 在集成测试全部 skip 时仍成功。** 缺少 `YAJI_TEST_DATABASE_URL`/`YAJI_TEST_S3_ENDPOINT` 时 `getEnv` 直接 `t.Skip`（不是失败），`go test ./...` 返回 0。 | `integration_test.go:54-69`；`Makefile:139-145` | 门禁要求 `make test-integration` 原始输出（含实际执行用例数与 PASS）；新增 P1 集成测试对必需环境用 `t.Fatal` 而非 `t.Skip`；或 CI 设置强制 env。 |
| F-02 | **只断言状态码、不断言正文/错误码。** `mustStatus` 只比较 status；新契约字段/错误码回归不会失败。 | `integration_test.go:238-245` | 新测试必须断言 `error.code`、关键字段（`defaultVersionId/latestVersionId/dist.sha256/state`）与负向路径；reviewer 抽查。 |
| F-03 | **Web 测试是 fetch stub 单测，不是端到端。** `node --test tests/*.test.ts`；无真实后端/浏览器。 | `web/package.json:9-11`；`web/tests/*` | 证据要求：`pnpm typecheck && pnpm test && pnpm build` + 浏览器走查（1440/390/320、明暗、中英）+ `p1-e2e.sh`。 |
| F-04 | **docker-smoke 的部分段落条件跳过不计数。** 取不到目标作品时预览/票据段不输出 SKIP/FAIL。 | `scripts/docker-smoke.sh:270-280` | 改为显式 SKIP 并计入报告；门禁要求 docker-smoke 输出 PASS/FAIL 计数与退出码。 |
| F-05 | **smoke 清理失败被忽略。** `cleanupSmoke` 全部 `_ =` 忽略错误，可能留下公开资料。 | `backend/cmd/yaji-smoke/main.go` `cleanupSmoke` | 清理失败应至少打印 WARN 并计入证据；不影响 PASS 判定但需可见。 |
| F-06 | **审批/手动模式测试若忘记配置会「失败」或「误删」两种极端。** 需要固定 fixture 方式（独立实例或 config 注入），不能靠默认值。 | `integration_test.go:99-106`（cfg 构造）；`config.go:114-159` | QA 建 manual/auto 两套 fixture；测试名/注释写明模式。 |

### 4.3 给 lead/QA 的行动清单

1. **QA（task-6）**：以 §4.1 表为输入产出 `docs/verification/p1-test-impact.md`（该任务描述已要求）；新增 `p1-e2e.sh` 时把 §4.2 的 F-01/F-02/F-04 作为硬约束（环境缺失=Fail、断言正文、跳过=显式 SKIP 且非 PASS）。
2. **各 owner**：改测试时**不要只改期望状态码**；每条 P1 行为至少一条正向 + 一条负向断言（权限/错误码/字段形状），并保留旧回归（固定版不回退/票据撤销）。
3. **lead**：`make verify` 不作为 P1 验收的唯一依据；最终报告需附 `make test-integration`、`make smoke`、`scripts/p1-e2e.sh`、`docker-smoke`、浏览器走查五类证据（含命令、时间、输出摘要、失败 0）。

---

## 5. 迁移 0008 评审清单（预审）

### 5.1 预审结论

- **对象：** `backend/migrations/0008_p1_publish_model.sql` 09:59 快照（423 行，工作区在途，task-1 尚未 complete）。
- **结论：不建议在修复 §5.3 的 B1-B5 前 complete task-1。** 其中 B1（缺 `prerelease` 列）会让迁移在全新库直接失败；B2（治理外键 cascade）与设计冲突；B3（不可变触发器阻止回填 dist_*）会让 P1-02 无法执行；B4（重复执行误删 manual 审批）破坏「可重复执行」；B5（scope/version_id/action 无约束）会写入非法治理行。
- **正面：** 迁移整体结构清晰；已考虑幂等写法、`issues_visibility` 首跑回填守卫、`recommended_version_id` 删除、触发器替换、状态约束、索引、治理/申诉/事件表；注释质量高，且明确把拼音/tarball 回填留给 P1-02（与 D-08 建议一致）。

### 5.2 检查表（M-01..M-12，复审时逐项给证据）

| # | 检查点 | 方法 | 通过标准 |
|---|---|---|---|
| M-01 | **空库可迁移** | 全新空库启动 `yajid`（或 `make up` 后观察迁移日志），`select * from schema_migrations` | 0001-0008 全部 applied；无错误；0008 version=8 |
| M-02 | **开发夹具可迁移** | 用带 works/versions/bookmarks/feedback/approvals 的夹具库迁移 | 迁移成功；作品/版本/收藏行数与关键字段保留；无数据丢失 |
| M-03 | **幂等（可重复执行）** | 在 scratch 库用 `psql -1 -f 0008_...sql` 连续执行两次（runner 只执行一次，必须直接执行验证） | 两次都成功；第二次不产生重复约束/索引；不误删迁移后新建的 manual 审批 |
| M-04 | **回填正确性** | 查询：`prerelease` 与 SemVer 后缀一致；`issues_visibility` public→public/private→internal；旧 `recommended_version_id` 已删；`kind_source='legacy'`；`license={kind:unspecified}`；计数 0 | 抽样 100% 符合设计 §7.2；无 NULL 违约 |
| M-05 | **约束完整** | `\d works`、`\d work_versions`、`\d bookmarks`、`\d work_moderation_actions` 等；尝试插入非法行 | 枚举/JSONB/跨列/FK 约束齐全；非法治理行被拒；`work_versions.status` 含 quarantined；不可变触发器允许 published↔quarantined |
| M-06 | **旧字段/旧对象** | grep 旧字段（`recommendedVersionId`、`packageSha256`、`packageFilename`、`packageContentType`、`storagePrefix`、`version_id`）于代码/测试/文档；S3 列 `versions/` 前缀 | 旧字段无引用；旧对象按 P1-02 迁移后删除；无 `/blobs/{hash}` 公共入口 |
| M-07 | **事务与顺序** | 审阅迁移文件顺序；确认无 `create index concurrently`/`vacuum`/外部 IO；迁移器单事务 | 单文件一个事务；回填在前、收紧在后；失败整体回滚，无半迁移 |
| M-08 | **索引/查询计划** | `\d` + `explain` 发现流/我的作品/收藏/管理列表/版本默认选择 | 设计 §4.8 索引齐全；关键查询走索引；不保留与「归档默认可见」矛盾的旧 partial 索引（或注明用途） |
| M-09 | **model 一致性** | `go build ./...`；`go test ./...`；逐字段对照 `model.Work/Version` 与 DB；`select *` 扫描 | 编译通过；`select *` 对新增 NULL 列不报错（指针/coalesce）；JSON 视图字段与 api-contract §10.2-10.3 一致 |
| M-10 | **删除旧列后的代码闭环** | grep 旧字段；跑 `yaji-seed`、`yaji-smoke` 编译 | 无编译错误；seed 不写旧列；smoke 按新契约可运行 |
| M-11 | **P1-02 应用侧回填可执行** | 在夹具库跑回填命令（dry-run + apply）；重跑一次 | 拼音 slug 唯一/合法；default/latest 正确（SemVer）；tarball 可复现；旧对象清理；失败可恢复 |
| M-12 | **回滚/演练** | 备份→迁移→失败注入→恢复；记录命令 | 按设计 §7.4：迁移失败回滚事务；开发库可重建；有演练记录 |

### 5.3 当前 0008 草案的具体问题（按严重度）

| ID | 严重度 | 问题 | 证据（草案行号） | 建议 |
|---|---|---|---|---|
| B1 | **阻塞** | **缺 `prerelease` 列定义**，但后面 comment/update/index 都引用它 → 全新库迁移必失败 | `:143-153` 无该列；`:155` comment；`:226-228` update；`:261-262` index | 在 `:143` 前加 `alter table work_versions add column if not exists prerelease boolean not null default false;` |
| B2 | **高** | 治理动作 `actor_id ... on delete cascade`、申诉 `action_id/work_id ... on delete cascade`：删用户/删作品会级联删除治理/申诉记录，与「必须留痕/可审计/申诉记录保留」冲突 | `:354-367`、`:374-385`；设计 `:515`、`:532`、`:541` | actor 改可空 `on delete set null`；治理/申诉记录与 work 解耦（或 restrict）；见 D-03 |
| B3 | **高** | 不可变触发器把 `dist_sha256/dist_size/manifest_sha256/dist_format` 列为**所有状态永远不可变**；P1-02 必须给既有已发布版本回填这些字段 → 回填 UPDATE 会被拒绝 | `:189-192`；设计 §7.2 `:1629` | 回填以受控方式执行（临时 disable trigger/专用函数），完成后恢复触发器；或在触发器允许「旧值为 null 时首次写入 dist_*」；必须写入回填 runbook 与测试 |
| B4 | **高** | 旧审批清理重复：§0 有存在性守卫（只首跑删），§4 又无条件 `delete from approvals ...`；重复执行会删掉迁移后新建的 manual 审批，违反自述「可重复执行」 | `:21-33`、`:282-284`、`:6` | 删除 §4 的重复 delete，或复用同一「首跑标记」 |
| B5 | **中** | `work_moderation_actions` 没有 scope/version_id/action 的组合约束：可写入 `scope=work` + `version_id`、`action=quarantine` + `scope=work`、`restore` + `scope=version` 等非法行 | `:354-367`；设计 §4.6 `:1045-1059` | 增加 CHECK（如 `scope='work' ⇔ version_id is null`；takedown/restore ⇒ work；quarantine/restore_version ⇒ version），或明确由 app 保证并加负向测试（建议 DB 约束） |
| B6 | **中** | `works.takedown_action_id` 仅 FK `on delete set null`；未定义恢复时是否清空；未加 `moderation_state='taken_down' ⇒ 指针非空` 的一致性约束 | `:391-393`；设计 `:893` | 明确 D-07 选择；若「恢复置空」，加 CHECK 或触发器；若「保留历史」，指针语义改为「最近一次动作」并写文档 |
| B7 | **中** | `works_discovery_idx` 含 `archived_at`，但 P1 默认包含归档；0007 的 `works_public_active_idx ... where archived_at is null` 未处理，两个索引语义不一致 | `:134-135`；`0007_work_archive.sql:4` | 明确默认发现查询（含归档、按权重排序）与「隐藏归档」筛选各自使用哪个索引；删除/替换过期 partial 索引或在注释说明 |
| B8 | **低** | `work_versions.license` 的 JSONB CHECK 只验 `kind` 枚举；`kind=custom` 时 `name/text/file` 必填未约束（设计 §4.9 `:1123`） | `:242-246` | 若要做 DB 级校验，补 custom 分支；否则明确「仅 app 校验」并加单测 |
| B9 | **低** | `blobs` 无 FK/引用一致性约束，`ref_count` 依赖应用维护；需 GC 幂等与并发安全设计 | `:290-298` | P1-06 设计 GC/ref_count 事务规则与测试（重复 Put/Delete/Copy） |
| B10 | **低** | 迁移文件自称「可重复执行」，但 runner 以 `schema_migrations` 跳过；复审必须用 psql 直接重复执行验证，不能只看 runner | `:6-8`；`db.go:229-237` | 在 task-1 note 附 psql 重复执行输出；M-03 检查 |

### 5.4 task-1 复审时需要提供的证据

1. 空库迁移日志 + `schema_migrations` 查询结果。
2. 开发夹具库迁移前后行数/关键字段对比（works/versions/bookmarks/approvals/feedback）。
3. `psql -1 -f 0008 ...` **重复执行**输出（证明幂等，尤其 B4）。
4. `\d works`、`\d work_versions`、`\d bookmarks`、`\d work_moderation_actions`、`\d work_appeals`、`\d blobs`、`\d uploads`、`\d analytics_events`/`analytics_seen` 输出。
5. `grep` 旧字段无残留的清单 + `go build ./...` / `go test ./...` 输出。
6. P1-02 回填方案说明（谁执行、如何绕过/处理 B3 触发器、dry-run/失败恢复）。
7. 0008 与 model 的字段对照表（DB 列 ↔ Go 字段 ↔ JSON 名 ↔ nullable）。

### 5.5 状态更新（2026-12-01 10:15，0008 冻结终审后）

本节 §5.3 的 B1-B10 已随 0008 冻结更新，详见 [0008 迁移与 model 一致性复审（冻结终审）](0008-migration-review.md)：

- **B1 已修复**（`prerelease` 列 + 回填；空库/夹具均在冻结哈希 `c071f6e…` 上实测通过）。
- **B2 裁决保留**（lead 确认设计 §4.6 DDL 本身即 `on delete cascade`；不再计冲突，转为风险记录）。
- **B3 已修复**（触发器允许 `dist_*` 一次性回填、生成后不可变；实测 first UPDATE 成功 / second ERROR）。
- **B4 已修复**（仅保留首跑守卫删除；重复执行 2 次 manual 审批保留）。
- **B5 已修复**（scope/action、reason 组合约束；非法插入被拒）。
- **B7/B8/B9** 仍为非阻塞 INFO；**B10 关闭**（psql 连续执行 2 次 PASS）。
- **0008 终审：PASS**（冻结哈希，空库/幂等/回滚/回填/触发器/约束/model 全部通过）。
- 唯一合并门禁 **N1**：API 层仍剩 **2 处** `recommended_version_id` SQL（`approvals.go:374`、`admin.go:49`），须 task-3 清零后 0008 才可单独合并/部署；`go build` 绿属假绿。另有 N2 `bucket_key` 默认值、N3 takedown pointer/state、N4 dist 一次性回填、N8 `YAJI_ADMIN_TAKEDOWN_APPROVAL` 未实现等 WARN，详见该文件 §3.2。

---

## 6. Reviewer 门禁检查表（每个任务 `complete` 前 10 项）

> 用法：任务 owner 在 `complete` 前自查并在任务 note 附证据；reviewer 抽查后回复 lead「通过/打回 + 缺项」。任一项不通过不得 complete（除非 lead 显式接受风险并记录）。

| # | 检查项 | 通过标准（证据） |
|---|---|---|
| 1 | **设计映射** | 任务描述中的每条设计条目（§号）逐条对应实现/测试；无「静默降级」「以后再说」；与 api-contract §10 一致 |
| 2 | **权限与状态矩阵** | 所有新/改写读路径调用统一 `workstate` 判定；所有写操作有 owner/admin 校验 + 归档/下架/隔离守卫；负向测试覆盖访客/非 owner/管理员/所有者；404/410/403/409 语义符合 §3.2 |
| 3 | **数据一致性** | 多表写在一个事务；指针重算、票据撤销、审计、治理动作无半状态；并发用行锁/唯一约束；有失败回滚测试；无「先写对象再写库」造成孤儿（或已有清理） |
| 4 | **迁移与 model** | 空库 + 夹具迁移通过；幂等重复执行通过；约束/索引/回填/删旧字段/事务符合 §5.2；`go build`/`go test`；model 与 DB/JSON 字段一致（含 nullable） |
| 5 | **契约与错误码** | §5.4/api-contract §10.1 错误码逐项实现并测试（断言 `error.code`）；HTTP 状态/字段/JSON 形状一致；`field_removed`/`410`/`202(manual)` 有正反用例；文档同步 |
| 6 | **测试真实性** | 新测试不得静默 skip；断言正文与错误码而非只断言状态；测试数据清理覆盖新表；集成测试在真实 PG/RustFS 跑过并附输出；QA 影响清单已更新 |
| 7 | **MCP/双入口** | 每个 HTTP 动作有对应 MCP 工具（或明确 P1 不做并记录）；scope、结果、错误码、`nextSteps`、幂等参数一致；工具描述更新；无「请到网页继续」 |
| 8 | **Web 可信** | 状态徽标/只读态/空状态/错误文案符合 §6；无假成功/无审批残留（auto）；1440/390/320、明暗、中英走查记录；无「制品」主名词；旧字段/推荐 UI 删除 |
| 9 | **安全与治理** | 审计含 actor/action/target/reason/result/operationId；高风险动作写 `work_moderation_actions`；票据签发与兑换双侧检查下架/隔离；私有内容不在管理员默认列表/公开面泄露；幂等重放；限流/配额（如本任务范围） |
| 10 | **证据与交付** | 附验证命令与原始输出（make verify / test-integration / smoke / p1-e2e / 浏览器走查）、变更文件清单、未完成/风险、回滚说明；lead 可据此复跑 |

**任务类型附加项（叠加在 10 项之上）：**

- **迁移（task-1）**：M-01..M-12 全过；B1-B5 修复；`psql` 重复执行证据；P1-02 方案。
- **API 状态机（task-3）**：状态迁移表驱动测试（每对状态）；并发发布/撤回测试；目录顺序 `default/latest` 计算测试；票据兑换负向测试；MCP 对齐（若本任务含 MCP）。
- **Web（task-5）**：`pnpm typecheck/test/build` 全绿；至少 3 个关键页面走查截图/记录（归档只读、下架 410/owner 通知、仅预发布/无版本空状态）；i18n 中英 key 对齐。
- **QA（task-6）**：`bash -n`；p1-e2e 对真实实例 11 节点 PASS/FAIL/SKIP 汇总；不假 PASS；影响清单与 grep 对得上；基线失败如实记录。
- **文档（lead/P1-64）**：api-contract、artifact-registry、registry-storage-mirror、web-layout、llms.txt、implementation-readiness 与实现一致；旧 202/归档隐藏/收藏固定版/推荐版描述全部替换。

---

## 7. 高风险清单（Top 8，按建议处理顺序）

| # | 风险 | 影响 | 建议动作（owner） |
|---|---|---|---|
| 1 | 0008 B1 缺 `prerelease` 列 | 全新库迁移失败，阻塞全部后端任务 | task-1 立即修；复审用 M-01/M-03（reviewer 已提前指出） |
| 2 | 下架/隔离判定分散，票据兑换/预览站/发现流漏判 | 治理穿透：已下架仍可下载/预览，法务风险 | task-2 先定 `workstate` 唯一判定；task-3 全入口接入；增加「签发+兑换」双负向测试；task-7 复审 |
| 3 | 归档改造漏「写操作守卫」与「新票据签发」 | 归档作品仍可发版/改资料；归档读者无法下载 | task-3 按 PERM-01/PERM-03 全量补；生命周期测试改写（T-09/T-10） |
| 4 | P1-02 回填无 owner + 触发器阻止 `dist_*` 回填 | P1 验收「旧对象删除/确定性 tarball/dist 可复现」无法达成 | lead 建 P1-02/P1-65 任务；task-1 修 B3；回填 runbook |
| 5 | 默认版本/预发布重算错误（SemVer、回退、固定版不回退） | 用户装错版本/默认入口漂移 | task-2 semver + workstate 表驱动；task-3 指针重算事务；T-04 类测试 |
| 6 | 契约切换不同批（202/推荐/收藏/旧字段） | 后端/Web/MCP/smoke/测试互相打架，回归大面积红 | lead 控制合并顺序；ERR-03/T-01..T-20 清单化；API 先冻结再改 Web |
| 7 | 测试真实性（F-01/F-02/F-04） | 「全绿」但 P1 不可用 | 门禁 §6 强制证据；QA 把 skip 改 fail/显式 SKIP |
| 8 | 设计矛盾未决（D-01/D-02/D-05） | 实现/测试返工，验收口径争议 | lead 在第一批完成前给出决定并更新 api-contract/设计/验收矩阵 |

---

## 8. 附录

### 8.1 证据采集命令（供复审复跑）

```bash
# 基线事实
git -C . rev-parse --short HEAD
grep -rn "recommended_version_id\|recommendedVersionId" backend web/src web/tests scripts docs | wc -l
grep -rn "StatusAccepted\|approval_required" backend/internal/api backend/cmd | grep -v _test
grep -rn "archived_at" backend/internal/api backend/migrations
grep -rn "version_id" backend/migrations/0001_init.sql backend/internal/api/works_access.go | head

# 测试真实性
make verify                                 # 注意：可能跳过集成测试
bash scripts/test-integration.sh            # 真实 PG/RustFS；输出实际执行数
make smoke                                  # 运行中实例
bash scripts/docker-smoke.sh                # 容器栈
bash scripts/p1-e2e.sh                      # P1 时新增（task-6）

# 迁移（task-1 交付时）
psql "$YAJI_TEST_DATABASE_URL" -c "select * from schema_migrations order by version"
psql -1 -f backend/migrations/0008_p1_publish_model.sql   # 重复执行验证幂等（scratch 库）
psql "$YAJI_TEST_DATABASE_URL" -c "\d works" -c "\d work_versions" -c "\d bookmarks"
```

### 8.2 文档同步清单（P1 必须同批）

- `docs/api-contract.md`：§3-§6 旧契约与 §10 冲突处需标注/重写；旧 202/归档隐藏/收藏固定版/推荐版/旧下载字段描述全部替换（工作区已有在途 §10，需完成旧章节收敛）。
- `docs/artifact-registry.md`：§0 包标识、§0.5 `yaji-package.json`、类型/法务规则与实现一致；补 `bundle`。
- `docs/registry-storage-mirror.md`：blobs 布局、确定性 tarball、只读 Registry、下架失效、P2 镜像边界。
- `docs/web-layout.md`：审批卡片/推荐版/归档隐藏描述更新为 P1 语义；新增治理/申诉/隔离页。
- `docs/implementation-readiness.md`：§2「首次公开必须授权」与默认放行冲突（设计 §2.3 已声明），需显式改写或标注 P1 例外。
- `web/public/llms.txt`：工具名/推荐版语义更新（`yaji_bookmark_version` → `yaji_bookmark_work`；不再引导推荐版）。
- `.env.example` / 部署文档：新增 `YAJI_PUBLISH_REVIEW`、`YAJI_ADMIN_TAKEDOWN_APPROVAL`、`YAJI_TAKEDOWN_PUBLIC_STATUS`、统计 HMAC secret（如 P1 采集）。
- 迁移 runbook：0008 + P1-02 回填 + 0009 收紧 + 旧对象清理 + 失败恢复。

### 8.3 复评计划

1. **复审 0008（task-1 complete 后）**：按 §5.2 M-01..M-12 + §5.3 B1-B10 逐项出结论；重点 B1/B3/B4、model 一致性、旧字段闭环。
2. **复审 API 权限/状态机（task-3）**：按 §6 门禁 10 项 + PERM/DATA/ERR 清单；重点票据双侧判定、归档写守卫、下架 410、指针重算、错误码。
3. **复审 Registry/存储（P1-06 任务建立后）**：确定性 tarball golden hash、blob 去重/ref_count/GC、Registry private/takedown 404/410、无公共 blob 路由、旧对象删除。
4. **复审 e2e 证据（task-6/P1-63）**：`p1-e2e.sh` 11 节点输出、smoke/docker-smoke/test-integration 原始日志、浏览器走查记录；确认无 skip 冒充 PASS。

---

**附：本轮不写代码、不改迁移、不执行 git commit。** 若 task-1 在复审前继续修改 0008，以 lead 通知的最终版本为准；§5.3 的条目不因文件变动而失效，需逐项确认。
