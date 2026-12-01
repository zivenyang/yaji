# 雅集 API 契约（P1 当前版本，current-only）

**状态：** P1 发布治理模型 v1.5 的当前契约。**不再兼容 pre-P1**：旧字段、旧路由、quality 工作流、by-id 下载协议、旧审批语义均已删除；发送旧字段按严格 JSON 处理。历史契约见 [legacy/api-contract-first-slice.md](legacy/api-contract-first-slice.md)（无效，仅追溯）。
**实现事实源：** `backend/internal/api/server.go`、`backend/internal/registry`、`backend/internal/mcp`、`backend/internal/preview`；冲突时以代码+本契约为准，任何新路由必须同步本文件与静态守卫。

## 0. 运行拓扑与配置

- Web/API 同源 `/api`；独立预览站 `YAJI_PREVIEW_BASE_URL`（不同 origin，ticket 能力 URL）；Registry 只读 `/api/registry`。
- 关键配置：`YAJI_MODE=intranet|public`、`YAJI_PUBLISH_REVIEW=auto|manual`、`YAJI_TAKEDOWN_PUBLIC_STATUS=410|404`、`YAJI_PREVIEW_ENABLED`、`YAJI_PUBLIC_ORIGIN`、S3/DB/session secret。
- 实例信息：`GET /api/auth/session` 返回 `instance{id,mode,registrationEnabled,ldapEnabled,oidcEnabled,previewEnabled,publishReview}`；健康检查 `GET /healthz`。

## 1. 通用约定

- 响应 JSON；错误统一 `{"error":{"code","message","details","operationId"}}`。`details` 可含 `suggestions/candidates/evidenceFiles/nextSteps/field/findings`；不得回显秘密、Cookie、Bearer、原始 IP/UA。
- 认证：Web 用 `yaji_session` Cookie + CSRF（写请求 `X-CSRF-Token`）；Agent/CLI 用 OAuth 2.1 Bearer（PKCE）；scope `yaji:read|social|feedback|publish|admin`。MCP `tools/call` 每次校验 scope。
- 分页：`limit`（1–100，默认 20）+ `cursor`；响应 `{items,nextCursor?}`；游标非法 `400 invalid_cursor`。
- **严格 JSON（P1 起）**：`PATCH` 作品/版本只接受本契约列出的字段；未知字段（含 `recommendedVersionId`/`visibleVersionId`/`packageSha256` 等旧字段）一律 `400 unknown_field`，不做旧客户端兼容/自动转换。
- **缓存（唯一策略由 `internal/policy` 产生）：**
  - 完全匿名、无特权字段的公开元数据：`Cache-Control: public, max-age=30, must-revalidate`；
  - 包固定版 dist（匿名公开）：`public, max-age=60, must-revalidate`；
  - Registry packument/manifest/dist/files（匿名公开）：`public, max-age=30, must-revalidate`；**禁止 `immutable`**；
  - 预览票据兑换、下载票据兑换、任何凭证/owner/admin/含 `legalDetection`/未发布版本/私有来源/拒绝响应：`Cache-Control: private, no-store`，按身份裁剪时 `Vary: Cookie, Authorization`。
- 分发授权：仅 `visibility=public`、`moderation_state=clear`、版本 `published`、作品 `allowDownload=true`、版本通过法务+扫描暴露资格时可出字节；下架 `410`（或配置 `404`）、私有 `404`、隔离 `409/404`、撤回/未发布 `404`、关闭下载 `403 download_disabled`。公开归档仍可读/可分发。

### 1.1 错误码（当前）

`invalid` 400、`unknown_field` 400、`invalid_slug` 400、`invalid_version` 400、`slug_taken` 409、`slug_locked` 409、`kind_pending` 409、`kind_mismatch` 400、`legal_confirmation_required` 409、`license_conflict` 409、`secret_detected` 409、`work_archived` 409、`work_taken_down` 410/404、`work_quarantined` 409、`version_not_found` 404、`no_stable_version` 404、`no_prerelease` 404、`no_published_version` 409、`work_published_immutable` 409、`download_disabled` 403、`upload_incomplete` 409、`upload_part_mismatch` 400、`upload_expired` 409、`upload_too_large` 413、`upload_not_found` 404、`file_not_found` 404、`manual_mode_disabled` 409、`insufficient_scope` 403、`method_not_allowed` 405、`invalid_cursor` 400、`rate_limited` 429、`internal` 500。

## 2. 身份与会话

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/register` | 注册（用户名小写）；受实例开关/限流 |
| POST | `/api/auth/login` | 密码登录，设 Cookie + CSRF |
| POST | `/api/auth/logout` | 注销 |
| GET | `/api/auth/session` | 会话/实例信息/CSRF |
| GET/POST | `/api/auth/ldap` | LDAP 登录（实例启用时） |
| GET/POST | `/api/auth/oidc` | OIDC 登录（实例启用时） |
| GET | `/api/me` | 当前用户 |
| POST | `/api/me/password` | 改密 |
| GET | `/api/me/identities` | 已绑定身份 |
| POST | `/api/me/identities/ldap/bind` | 绑定 LDAP |

## 3. 作品与版本

### 3.1 作品

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works` | 公开发现（归档默认带徽标可见；`includeArchived=false` 可排除；下架由实例配置 410/404） |
| POST | `/api/works` | 创建（无 kind；`title/summary/tags/...`），返回作品 |
| GET | `/api/works/{workId}` | 详情；`?version=<id|semver>` 固定版，必须完整匹配（含 build metadata），不存在/歧义/撤回/隔离/未确认法务 `404 version_not_found`，不回退 |
| PATCH | `/api/works/{workId}` | owner；字段：`summary,tags,allowFork,allowDownload,showInstallCount,issuesEnabled,issuesVisibility,visibility,slug,kind,docSubtype,legalDefaults`；严格 JSON；`visibility=public` 校验至少一个 published + **所有将公开版本**法务/扫描资格；manual 首次公开返回 `202 approval_required` |
| DELETE | `/api/works/{workId}` | owner 永久删除（释放引用、写 slug 墓碑） |
| POST | `/api/works/{workId}/archive` / `unarchive` | 归档只读 / 解档；归档不撤票据 |
| POST | `/api/works/{workId}/likes` | 点赞/取消（toggle；DELETE 已删除，不保留旧路由） |
| PUT/DELETE | `/api/works/{workId}/bookmark` | **作品级**收藏/取消；请求体不接受 `versionId` |
| GET | `/api/me/bookmarks` | 我的作品级收藏 |
| POST/DELETE | `/api/users/{userId}/follow` | 关注/取关 |
| GET | `/api/me/following` | 关注流 |
| GET | `/api/users/{userId}`、`/api/users/{userId}/works`、`/api/me/works` | 用户页/作品列表（私有作品仅本人/授权） |
| GET | `/api/works/{workId}/stats` | `{likes,bookmarks,forks,installs,views,installCountVisible}`；views 仅 owner/admin |
| GET | `/api/works/{workId}/moderation` | 作者摘要（公开理由、状态、申诉）；管理员额外内部理由；匿名 404；private,no-store |
| POST | `/api/works/{workId}/appeals` | 作者申诉（下架后 30 天内） |
| GET | `/api/me/appeals` | 我的申诉 |

**WorkCard（列表/详情）：** `id,packageName,title,summary,tags,visibility,state,archivedAt,moderation,publishedAt,updatedAt,kind,kindStatus,kindSource,kindConfidence,docSubtype,owner,defaultVersionId,latestVersion,license,licenseSource,copyright,licenseConflict,legalDefaults,stats,allowDownload,showInstallCount,issuesEnabled,issuesVisibility,capabilities{canFork,canBookmark,canAppeal,...},bookmarked,featured`；空值字段显式 `null`（不省略）。

### 3.2 版本与文件

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works/{workId}/versions` | 版本摘要；default/latest 仅指向可暴露版本，不可暴露版本不出现 |
| POST | `/api/works/{workId}/versions` | owner；`{semver,notes?,prerelease?,uploadId?,sourceType?,...}`；类型/法务/扫描/确定性 tarball 在创建管线完成；非法/超限/空包/失败不创建 |
| PATCH | `/api/works/{workId}/versions/{versionId}` | owner；ready 阶段可改 `notes/prerelease/license/copyright/source*`；已发布改法务 `409 work_published_immutable`；严格 JSON |
| POST | `/api/works/{workId}/versions/{versionId}/publish` | ready→published；公开作品发版必须通过完整法务+扫描守卫；`409` 冲突/未确认/scan |
| POST | `/api/works/{workId}/versions/{versionId}/withdraw` | 撤回；从 default/latest 移除；撤回后所有票/预览失效 |
| GET | `/api/works/{workId}/versions/{versionId}/files` / `.../file?path=` | 文件清单/单文件内容；按版本可读资格 |
| POST | `/api/works/{workId}/versions/{versionId}/download-ticket` | 签发下载票据（token URL）；所有者/公开读者；`403 download_disabled`、下架/私有/隔离/撤回按上 |
| POST | `/api/works/{workId}/versions/{versionId}/preview-ticket` | 签发预览票据（独立 origin）；`private,no-store` |
| POST | `/api/works/{workId}/versions/{versionId}/evidence` | 记录真实执行结果（Agent 证据；不构成平台验证） |
| POST | `/api/works/{workId}/versions/{versionId}/fork` | Fork 单版为私有独立作品（需公开+allowFork+published） |
| POST | `/api/works/{workId}/git-import` | Git 导入（sourceType=git）；同版本管线 |

**VersionView：** `id,semver,prerelease,status,isDefault,isLatest,notes,publishedAt,withdrawnAt,digest,files,dist{sha256(bare hex),size,format},license{customId?,spdxId?,name,text?,file?},licenseSource,copyright,legalDetection,sourceType,sourceLabel,previewEntry,requirements,dependencies,formatCheck`。

## 4. 包与只读 Registry

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/packages/{owner}/{slug}` | packument（仅公开可暴露版本） |
| GET | `/api/packages/{owner}/{slug}/{versionOrTag}` | `latest`/`next`/精确 SemVer（含 build）；固定版严格身份 |
| GET | `/api/packages/{owner}/{slug}/{version}/dist` | 确定性 tarball；匿名公开 `public,60s`；凭证/拒绝 private,no-store |
| GET | `/api/packages/availability?slug=` | 登录；slug 可用性/建议/墓碑/别名 |
| GET | `/api/registry/.well-known`、`/catalog`、`/packages/{owner}/{slug}`、`/{versionOrTag}`、`/{version}/dist`、`/{version}/files/{path...}` | 只读 Registry；未确认/扫描阻断/撤回/隔离/未发布不出现在任何入口；private 404、takedown 410/404；`X-Yaji-Protocol: 1`、ETag/条件请求、30s 可撤销缓存 |
| GET | `/api/licenses` | SPDX 协议清单 |

## 5. 上传（单文件/分片/MCP 同一套）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/transfers/uploads` | `{filename,size,sha256,mode?:"single\|multipart",partSize?}`；单文件≤10MiB；multipart 合并后包≤100MiB；超限建会话即 `413 upload_too_large` |
| PUT | `/api/transfers/uploads/{uploadId}` | 单文件原始字节（≤10MiB）；校验主体/大小/摘要 |
| PUT | `/api/transfers/uploads/{uploadId}/parts/{partNo}` | 分片 + `X-Part-Sha256`；5–10MiB；幂等覆盖 |
| POST | `/api/transfers/uploads/{uploadId}/complete` | 连续性/大小/总摘要；成功后 `uploaded`，供建版消费 |
| GET | `/api/transfers/uploads/{uploadId}` | 状态（ID 本身不授权） |
| GET | `/api/transfers/downloads/{token}` | 下载票据兑换；每次重验状态/allowDownload/暴露资格；tarball 字节校验；`private,no-store` |

## 6. 反馈（report-only）、治理、审批、审计

- **旧 quality 工作流已删除**：`/api/me/feedback/todo`、`/api/feedback/{id}/track|resolve|dismiss`、quality 提交不再存在；只保留举报（report）兜底，P2 由 Issues/Reports 替换。
- `POST /api/works/{workId}/feedback` → `{kind:"report",title,body?}`（report-only）；`GET /api/feedback/{id}`、`GET /api/me/feedback`；`POST /api/feedback/{id}/dismiss` 管理员处置（内部理由不进入提交者可见回复）。
- 举报/申诉/治理：
  - `GET /api/admin/reports`、`POST /api/feedback/{id}/dismiss`；
  - `GET /api/admin/overview`（不含 quality 计数；manual 模式才含 `pendingApprovals`）、`/api/admin/works`、`/api/admin/moderation`、`/api/admin/appeals`、`POST /api/admin/appeals/{id}/decide`；
  - `POST /api/admin/works/{id}/takedown|restore|feature`、`POST /api/admin/works/{id}/versions/{vid}/takedown|restore`（直接生效，写审计）；
  - `GET/POST /api/approvals*` 仅 `manual` 模式；auto 下遗留 pending 的 approve/deny/list 返回 `409 manual_mode_disabled`。
- 成员：`GET /api/admin/members`、`POST /api/admin/members/{id}/disable|enable`。
- Registry 健康：`GET /api/admin/registry`（只读管理摘要）。
- 审计/操作：`GET /api/audit`、`GET /api/operations/{id}`、`GET /api/jobs`。
- 管理员治理读：公开+已下架元数据可读（private,no-store）；**从未公开 private 不读**；字节/预览仍按分发资格。

## 7. MCP（Streamable HTTP）

`POST /mcp`（另 `/.well-known/oauth-*` OAuth 2.1 PKCE）。工具按 scope 分类，当前约 62 个（以 `tools/list` 为唯一清单）：read 查询/包/版本/操作；social 收藏；feedback：`yaji_submit_report`、`yaji_list_my_reports`、`yaji_get_feedback`、`yaji_list_reports`、`yaji_dismiss_report`；publish 上传/建版/发布/归档/settings/slug/删除；admin 审批/治理/申诉/成员/registry 健康/feature。**已删除**：quality 工作流工具、`yaji_submit_feedback`、`yaji_list_my_feedback`、旧管理员版本 withdraw 别名、by-id 下载协议。工具错误 `{isError,code,nextSteps?}`；协议/参数错误用 JSON-RPC error，不混业务错误。

## 8. 独立预览站

- `GET /pv/{ticket}`（独立 origin）：票据单次/短时兑换；校验作品可见/治理/版本状态/暴露资格；`private,no-store`、CSP sandbox、nosniff、`Referrer-Policy:no-referrer`、`Cross-Origin-Resource-Policy:cross-origin`；不携带 Cookie。
- 撤回/下架/转私/隔离立即撤销旧票；归档不撤票。

## 9. Git 导入

`POST /api/works/{workId}/git-import`：owner；`sourceType=git`，按版本管线生成确定性 tarball/manifest/文件 blobs；类型/法务/扫描门禁与上传一致；失败不创建版本。

## 10. 明确删除/不再兼容

- 字段：`recommendedVersionId`、`visibleVersionId`、`packageSha256`、`packageFilename`、`packageContentType`、`storagePrefix`、收藏 `versionId`、旧 approval `202` 首次公开语义。
- 路由/协议：`/api/transfers/downloads/by-id/{id}`、quality 反馈工作流、`/api/admin/quality`、旧 MCP 工具/别名、旧 `versions/<verId>/...` 运行时读取/回退。
- 数据：quality feedback 行与 quality 专用列由迁移 `0012` 删除；旧 feedback/report 兜底保留到 P2；存量旧布局只能由一次性 LEGACY 迁移工具在离线阶段处理，不属于运行时兼容。
- 未纳入 P1：Issues/新举报/通知（P2）、镜像 proxy/sync、break-glass、异步恶意扫描、日聚合看板、SPA 专用预览、OIDC/LDAP 现场、生产 TLS/容量/多架构。
