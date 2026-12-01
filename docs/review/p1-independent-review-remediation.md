# P1 独立评审 REJECT 整改计划（2026-12-01）

**结论：** 独立评审于 2026-12-01 对候选 `45af72d` 签署 **REJECT**；此前 lead/reviewer 的 P1 PASS 与 `p1-acceptance.md` 的全部 PASS **作废**，本文件与整改后的复评证据取代之。
**原则：** 先补失败测试复现（红），再修复（绿），每个 P0/P1 都要有独立可重放证据；不得用旧验收日志、mock 或宽松计数替代。设计事实源仍是 `publish-model-redesign.md` v1.5；涉及设计取舍的项（同步凭据扫描、break-glass、allowDownload 语义）由 lead 显式裁决并同步契约。

## 1. P0（阻断，未清零不得合并/发布）

| ID | 问题 | 必须修复 | 验收证据 |
|---|---|---|---|
| P0-01 | Registry `files` 以原生 MIME 在主站同源内联，活动内容可绕过独立预览沙箱；关闭预览不影响该路径 | Registry 文件一律 `Content-Disposition: attachment`、禁止内联活动类型（HTML/SVG/XML/JS 等降为 `text/plain` 或 `application/octet-stream`）、`nosniff`；主站不提供可执行同源内容；预览只经独立 origin+沙箱 | 无害 HTML/SVG/JS 夹具：HTTP/HEAD/条件请求 Content-Type/Disposition/body 断言；关闭预览后 Registry 文件仍只能附件；主站 iframe 不可执行 |
| P0-02 | 主站分发授权与缓存不闭合：私有/owner 响应 `public, max-age=300`；`allowDownload=false` 在票据/包直出/Registry 仍可下载；下架作品治理可读时可继续出 tarball | 统一分布策略（`internal/workstate` 新增 `CanDistribute` + 缓存策略）：仅公开未下架 + `allowDownload` + 版本 published 可分发；owner/治理读只读元数据；私有/按凭证响应 `Cache-Control: private, no-store`；票据签发/兑换、包 dist、Registry dist 三入口一致 | 匿名/owner/stranger/admin/Agent × 公开/归档/下架/私有/隔离 × allowDownload 开/关 × 条件请求矩阵，断言 200/403/404/410、Cache-Control、字节是否可取；三入口一致 |
| P0-03 | 存量 0007 归档升级后静默重新公开（旧 404 → 新匿名 200/Registry 出包），runbook 未转换 | 新增迁移 `0010_p1_legacy_archived_privatize.sql`：对 `archived_at is not null and kind_source='legacy'`（0008 前存量）置 `visibility='private'` 并撤销该作品票据；回填命令输出清单/数量；runbook 升级前置检查与手工裁决步骤 | 0007 基线夹具含公开归档 → 升级后匿名详情/Registry 均 404，owner 可见并提示；升级后新归档仍公开只读；重复执行 0010 幂等 |
| P0-04 | 精确版忽略 build metadata，`1.0.0+first`/`1.0.0+second` 会静默取错制品；撤回 `first` 后包/Registry 仍给 `second` | 精确版只按完整规范化标识（含 build metadata、仅明确前导 v 规则）匹配；多义/找不到一律 `version_not_found`；works 详情、包 API、Registry、MCP 解析共用纯函数 | 同核心不同 build 并存：逐入口断言返回 versionId/dist.sha256/实际字节；撤回/隔离其中一个后各入口 404；无 build 输入在多义时 404 不回退 |

## 2. P1（必须修复，复审前完成或在复审中显式裁决）

### 后端-发布/治理（owner: backend-publish）
- **P1-01 法务公开门禁**：`loadWorkVersions` 等投影必须读取 `license_source/legal_detection`；公开切换（auto/manual 执行）与**公开作品上的每次发版**都对将公开版本执行完整法务守卫；冲突版本不得被访客读取，提供作者修复路径；补首版/非默认/追加版/manual/未声明正例/确认后发布测试。
- **P1-11 MCP 原子与审计**：`set_work_settings` 合并为单次原子 PATCH 或明确禁止混合；返回真实 `aud_` auditId（非 actionId），审计与治理动作同事务，写审计失败不得假成功。
- **P1-13 侧通道**：收藏不可读返回占位/快照；包解析先鉴权后别名/版本；幂等重放也过角色/状态守卫。
- **P1-14 manual 首次语义**：仅 `ever_public=false` 首次公开走 manual；复公开直接生效；服务端/MCP/路由/导航同一开关；旧 quality 管理队列删除或显式只读裁决。
- **P2-05（后端部分）**：收藏旧 versionId 按“字段出现即 400”；kind 确认以曾发布为准；文档旧样例清理。

### 后端-平台/存储（owner: backend-platform）
- **P1-07 回填完成判定**：报告 `remaining/migrated/verified/deleted/failed`；`-limit` 有剩余必须非零（或显式 `-allow-partial` 且不得签完成）；删旧对象前实际回读校验 dist/manifest/文件；重复清理幂等；注入删除失败/分页/不可达测试。
- **P1-08 引用与 GC**：统一引用计数基数（同摘要跨版本/文件按次数）；删除按次数 Release；提供可执行 GC 命令（dry-run/execute、护栏、代次/锁防竞态）与对账重算；补共享摘要、跨路径、删除顺序、并发、失败保留行测试。
- **P1-15 运维命令**：`make backup/restore` 默认路径可用（或显式 wrapper）；容器镜像包含迁移/回填工具；`-skip-storage` 真正不依赖 S3 且明确不可发布；runbook 的旧列校验 SQL 修正；内网验收文档旧字段/202 更新；按原样跑通离线备份→迁移→校验→恢复。
- **P1-02 manifest 一致性（与 content 协作）**：ready 阶段修改 license/copyright 后，发布事务内重建 manifest 并原子替换，允许 `manifest_sha256` 在 ready→published 同事务更新（迁移 0010 调整触发器），tarball 字节不变；API/下载说明/Registry/MCP 快照一致。
- **P1-03 范围裁决**：管理员治理读需 `yaji:admin` scope 或显式角色策略；break-glass 限目标/理由/期限/审计；作者只给摘要。P1 若无实现，必须在契约/验收中降级并显式裁决，不能默认所有 admin 角色读私有。

### 后端-内容/包标识（owner: backend-content）
- **P0-04 精确版**：`internal/packages/version.go` 去掉按优先级兜底；`internal/registry/service.go` 同步改为完整匹配；补纯函数单测。
- **P1-02 清单重建**：`versionpipe` 提供按最终法务重生成 manifest 的纯函数；不写存储、不重建 tarball；handler 事务内写新 manifest blob/摘要。
- **P1-09 标签与包名生命周期**：`@next` 以显式 `prerelease` 字段为准而非 SemVer 后缀；包解析/MCP/Registry 共用规范解析；删除作品墓碑与 availability；Fork 已发布新作品锁 slug；别名 TTL 统一 90 天并测过期。
- **P1-16 合法包边界**：`dist` 允许空文件（或明确早验拒绝），`Blobs.Put` 不得因空文件 500；按 USTAR 实际边界（单段>100、总长>255）选择 GNU 扩展；补空文件/长 ASCII 段/中英文路径/字节确定性测试。

### 后端-集成/Registry（owner: backend-integration）
- **P0-01**：Registry files 安全响应（见上）。
- **P1-17 缓存分层**：动态标签（latest/next）manifest 短 TTL/重验；精确版与 dist/files 可长缓存；下架/转私/隔离的缓存语义与 ETag 条件请求按入口分层。
- **P1-18 上传清理**：版本 commit 后删除/标记已消费原始上传（可重试、记录完成）；清理查询避免最旧未标记行常驻；补真 S3 消费/到期/分页/并发。
- **P1-10 MCP 覆盖**：补申诉提交、读取作品治理、后台作品列表、Registry 健康、精选/成员处置等契约承诺入口；建立 HTTP↔MCP 动作/角色/scope 对照并真实 OAuth 跑下架→申诉→处置→复核。

### QA/验收（owner: qa）
- **P1-05 e2e 门禁**：`STRICT` fail-closed，仅白名单允许 N09.5/N10.5；缺管理员凭据/关键 SKIP/证据错误必须非零；每动作单条脱敏证据（URL 票据路径必须遮蔽）、TTL/撤销校验；增加错误凭据/错误正文/输出失败负控并保存非零证据。
- **P1-06 隔离默认**：`test-integration`/smoke/e2e 默认拒绝可能触碰既有资源的目标：要求一次性隔离项目/网络/专属最小权限、显式 allowlist、唯一输出目录；建桶/清理失败非零；smoke 不得停用共享 seed admin；补拒绝共享目标与重跑隔离测试。
- **P1-12 事件**：view 去重键固定为 work 维度（跨版本 A/A/B=1）；登录访客键只用 userId+日期；install 覆盖票据/包/Registry 直出成功；Range/304/失败语义；30 天事件/seen 清理任务；补同槽跨版/跨日/入口/owner/admin/Agent/预取/写失败测试。
- 复跑 §2.1/§2.2/§2.3 全部门禁并附原始输出；原 review 的 `/tmp` 证据不复用。

### Web（owner: frontend）
- **P2-02**：320px 英文详情裁切；Studio 用返回 `defaultVersionId` 决定“默认版本”文案，低位版本不得假成功。
- **P2-03**：文档集显式主文档/无主入口预览不再死路（409）；预发布网页整包二次确认；仅预发布页收藏入口；归档旧反馈表单隐藏；登录门槛文案改作品级收藏。
- **P2-04**：版本详情重新载入完整候选/证据（刷新不丢），修 Apache 版权候选人；Studio 接作品级 legalDefaults（只影响新版本）。

### 验证/复审
- **P1-05 门禁可失败**：错误 admin 负控必须非零；任何关键 SKIP 不得计 PASS；证据与动作一一绑定。
- 所有修复完成后由独立 reviewer 按本文件逐项复评，重新签署；未复评不得合并。

## 3. 工作流与写入边界

| 工作流 | owner | 主要文件 | 依赖 |
|---|---|---|---|
| P0-01/P1-17/P1-18/P1-10 | backend-integration | `internal/registry/handlers.go`、`transfers.go`、`mcp_backend.go`、`mcp_p1_tools.go`、`cmd/yaji-migrate-storage` | 无 |
| P0-02/P1-01/P1-11/P1-13/P1-14 | backend-publish | `workstate`（分布策略）、`works_*.go`、`admin.go`、`approvals.go`、`mcp_p1_tools.go`（协调） | workstate 策略先行 |
| P0-03/P1-07/P1-08/P1-15/P1-02 触发器 | backend-platform | `migrations/0010_*`、`internal/migrate`、`registry/blobs.go`、`Makefile`、`Dockerfile` | 无 |
| P0-04/P1-02/P1-09/P1-16 | backend-content | `internal/packages`、`internal/registry/service.go`、`internal/versionpipe`、`internal/dist` | 无 |
| P1-05/P1-06/P1-12 | qa | `scripts/*`、`cmd/yaji-smoke`、`internal/api/p1_*_test.go`、`internal/analytics`（仅测试） | 各修复完成后复跑 |
| P2-02/P2-03/P2-04 | frontend | `web/src/**`、`web/tests/**` | 后端接口就绪 |
| 契约/复评/收口 | lead + reviewer | `docs/**`、`docs/review/**` | 全部 |

**规则：** 每个工作流先写失败复现（测试/探针），再修复；禁止用旧 PASS 证据；跨文件修改先 message lead；不 commit（lead 统一提交）；涉及设计取舍先记录并 message lead 裁决。

## 4. Lead 裁决（2026-12-01，整改前冻结，复审可挑战）

1. **allowDownload**：`allowDownload=false` 是硬门禁——票据签发/兑换、`/api/packages/.../dist`、`/api/registry/.../dist` 与 `files` 都返回 `403 download_disabled`；元数据（详情、包信息、文件清单文本）仍可按可见性读取。公开/匿名响应可短缓存；任何按凭证/owner/admin 响应一律 `Cache-Control: private, no-store`。
2. **P1-03 治理读/break-glass**：P1 **不实现** break-glass；管理员日常只能读公开与「已下架（且 ever_public）」，不得读从未公开的私有作品；作者 `moderation` 只返回公开通知与理由摘要。契约与设计偏差在 §10/验收中显式记录为 P2 补齐，不静默降级。管理员治理读仍需 admin 角色；Agent 需 `yaji:admin` scope（普通 `yaji:read` 不授予治理读）。
3. **P1-04 同步凭据扫描**：列入 P1 必改，不后置。实现最小高置信模式（私钥块、AWS/GitHub/GitLab/Slack token、通用 `api_key=`/Bearer 高熵），文本文件同步检测；公开作品阻断并返回路径/类型（不返回秘密），私有作品警告；上传/Git/公开转换共用。
4. **P1-14 manual**：`manual` 只影响 `ever_public=false` 的首次公开；复公开直接 200；`approvals` HTTP、MCP、路由、导航按 `publishReview` 同一开关裁剪；旧 quality 管理队列删除，旧 `feedback.kind=report` 治理队列保留到 P2。
5. **P2-05 收藏**：请求体出现 `versionId` 字段（无论值是否为空/字符串）即 `400 invalid`。
6. **精确版**：build metadata 参与身份；无 build 输入若与多个 build 版本同核心 → `404 version_not_found`，不回退。
7. **事件**：浏览去重固定作品维度（不因默认版本变化）；登录访客键只用 `userId+UTC 日期`；安装事件覆盖票据兑换、包直出、Registry dist 成功；留存任务 P1 交付命令（30 天事件/seen）。
8. **Registry 文件**：一律附件；活动类型降级安全类型；不提供同源可执行/可内联内容。
9. **0010**：存量归档转私是升级必需步骤；升级验收必须包含匿名 404 对照；升级后新归档语义不变。
10. **P0-03 提示口径（2026-12-01 lead 裁决）**：接受 runbook 人工通知 owner 的方式（设计 §7.2 允许「先转私有或通知 owner」二选一）；0010 已强制转私并撤销票据，升级操作者按清单人工通知；产品内通知列为 P2（与 Issues/通知批次），不阻塞 P1。P0-03 记 PASS（后端/迁移）。

---

## 5. task-32 复评签署（agent-1，2026-12-01 13:30）

**范围：** 仅复评 agent-4 task-32 声明的 7 项（P0-03/P1-02/P1-07/P1-08/P1-15/P1-16/P1-04）。**本签署不改变 P1 整体 REJECT**：§1/§2 其余 P0/P1 未在本轮复评，不能据此合并/发布；旧 `p1-final-review.md` 的 P1 PASS 已被独立评审推翻，最终 PASS 需全部 P0/P1 清零并重新整体复评。

| ID | 复评结论 | 独立证据/说明 |
|---|---|---|
| **P0-03** | **PASS（OBS-1 已由 lead 接受，见 §4 #10）** | `TestMigration0010LegacyArchivedPrivatized` PASS（0007 夹具→0008-0010；legacy public archived→private/issues internal、两类票据 revoked、转换清单 1 条；0010 直接复跑两次幂等；升级后新 auto 归档仍 public）。真实 drill：匿名详情/Registry 404、owner 会话 200；`14-t32-restore-read.txt`、`14-t32-restore-verify.txt`。OBS-1（产品内专属提示）已由 lead 按设计 §7.2 裁定接受 runbook 人工通知，产品内通知归 P2，不阻塞 P1。 |
| **P1-02** | **PASS** | `TestMigration0010AllowsManifestRebuildOnPublish` PASS（0010 前同事务改 manifest 被拒；0010 后 ready→published 同事务成功且 dist_sha256/dist_size 不变；发布后再改 manifest/dist 仍拒）；`TestPublishManifestRegeneratedP1_02` 独立真实 PG+RustFS PASS（改 license 后发布重建 manifest，tarball 不变，API 快照一致）；`TestRegenerateManifestAfterLegalChangeKeepsDist` PASS。 |
| **P1-07** | **PASS** | `TestBackfillRemainingAndCleanupFailure`、`TestBackfillStorageObjectUnreachable`、`TestBackfillSkipStorageWithoutObjectStore` PASS；真实 drill `-limit=2` → `已校验=2 删除=4 剩余=5`、**exit=1**、拒绝收紧；完整 apply → 剩余=0、exit 0、not null；`-cleanup-only` 幂等重试、删除失败保留旧对象且 failed>0（`14-t32-migrate-limit.txt`/`14-t32-migrate-apply.txt`）。 |
| **P1-08** | **PASS** | `TestBlobsReleaseByOccurrenceAndGC`（同摘要跨版本 ref 2、按出现次数释放 8 次归零、GC/失败保留行/advisory lock）、`TestBlobsReconcileRefCounts` PASS；drill `make p1-gc` dry-run/execute、`p1-gc-reconcile` 22 引用/0 差异/0 缺行 `14-t32-gc.txt`。 |
| **P1-15** | **PASS** | `TestBackfillSkipStorageWithoutObjectStore` PASS（blob=nil 不建 S3 客户端/不 EnsureBucket）；镜像 `yaji-app:p1-t32` 实测 `/app` 含 `yajid/yaji-seed/yaji-admin/yaji-backfill-p1/yaji-migrate-storage/yaji-gc-blobs` 6 工具；`make backup` 默认 OUT=`~/yaji-backups/<UTC>`、`make restore` 默认最新备份到新 project 实测 exit 0；源/恢复指纹一致、7/7 版本 dist+manifest SHA-256/size 一致、旧 `versions/`=0（`14-t32-backup.txt`/`14-t32-restore*.txt`）；runbook 旧列 SQL 已修。 |
| **P1-16** | **PASS** | `TestBlobsPutEmptyFile` PASS（0 字节 → `sha256:e3b0c442…`，refcount/GetVerified 正常）；`TestBuildEmptyFile`、`TestBuildLongSingleSegmentASCII`/`TestFormatForBoundaries`/`TestBuildBoundaryDeterministic` PASS。 |
| **P1-04** | **PASS** | `TestLegalAndSecretPublishGates` 独立真实 PG+RustFS PASS（公开作品追加含 AWS token 的版本 → 409 `secret_detected`，响应不含秘密原文；协议冲突/确认路径同时覆盖）；`internal/secretscan` 全量 PASS；`version_pipeline`/git 导入 insert 后同事务 `persistVersionScan` 已接（`version_pipeline.go:404-`、`git_handlers.go:167`）。 |

**独立复跑环境：** PG `yaji_review_task32` + bucket `yaji-review-task32`（`go test ./internal/migrate ./internal/registry ./internal/dist ./internal/versionpipe -count=1 -v` 全 PASS，17.959s/12.173s 等）；API `yaji_review_task32_api` + bucket `yaji-review-task32-api`（P1-02/P1-04 API 用例 PASS）；未使用共享 `yaji`/`yaji_test`/`yaji_seedtest`。原始日志：`/tmp/p1review/task32-full.log`、`task32-api.log`、`task32-secretscan.log`。

**未见证项/外部状态：** 复核期间工作区一度因并行在途 `internal/api/mcp_backend.go` 的 `undefined: workstate` 导致全仓 build 瞬时红；收口后重试 `go build ./...`/`go vet ./...` 已 **exit 0**（task-32 包测试亦全部独立编译通过）。P0-03 OBS-1 已按 §4 #10 lead 裁决接受 runbook 人工通知，产品内提示 P2。

**签署：** task-32 声明范围内 **7/7 PASS**（P0-03 PASS，OBS-1 已由 lead 接受，产品内提示 P2）；P1 整体仍 **REJECT**，待其余 P0/P1 整改及整体复评。

