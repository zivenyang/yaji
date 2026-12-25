# 雅集 API 契约（P4 GA 冻结基线，current-only）

**M5 本人查询**　见[接入、拒绝条件和撤销矩阵](m5-identity.md)及[冻结向量](../backend/internal/api/testdata/oiam-m5.json)。新增可选 `YAJI_M5_FILE`。登记的 `m5-read-1` 客户端使用精确七项表单 POST /oauth/token、双 RS256 证明和每次在线回查。短票最长 60 秒，不刷新。POST /mcp 使用协议 2025-06-18，仅开放无参 `yaji_whoami` 和 `yaji_list_my_works`，投影 user.id 和前 50 项 id、title。内网 mTLS 的 POST /internal/m5/capabilities 和 /internal/m5/events 分别接收能力探测和撤销，出站仅向登记权威 POST /internal/m5/jwks、/internal/m5/access-status、/internal/m5/reconcile。M5 请求上限 16 KiB，MCP 响应上限 1 MiB，其他响应上限 16 KiB。M4 同键按写登记隔离。

**M4 新增受控分支**　[报文、操作表、时限和错误恢复](m4-identity.md)。`YAJI_WRITERS_FILE` 为空时关闭。`POST /oauth/token` 的写分支只接受 16 KiB 内七项 JWT 兑换表单。`POST /mcp` 写票仅使用协议 2025-06-18 和获准的单一步骤，tools/call 上限 1 MiB，其余 16 KiB。成功只投影 member_id、state 和 receipt。审批等待返回 waiting 与 approval_id。独立 OAuth 的通用工具契约 v16 保持原样。

内部独立 mTLS 监听在 `/internal/v3/` 和 `/internal/direct/write/v1/` 下仅接收 POST delegation-capabilities、review-facts、review-receipt。双边另收 identity-events。雅集调用 review-status、access-status，双边另调 reconcile。公开入口不转发。逐字段样例见[集中](../backend/internal/platform/testdata/m4/m4.json)和[双边](../backend/internal/platform/testdata/m4/m4-direct.json)。

**当前工具契约 v16** · 新增[版本差异、验证与维护状态](rc10-quality-trust.md) · v15 [创作发现与署名预览](rc9-creation-reuse.md) · v14 [公开话题跟进与通知偏好](rc8-community.md) · 详见[版本声明、样例与关系](architecture/creation.md)。创建版本和 Git 导入统一传 `creation`，移除旧 `taskSpec` 和顶层 `dependencies`。WorkCard 增加 `showcase`、`hasCapability`，版本详情增加 `showcase`、`capability`。`yaji:read` 新增 `yaji_search_capabilities`、`yaji_get_capability`、`yaji_resolve_dependencies`、`yaji_get_creation_recipe`。`yaji:publish` 新增 `yaji_set_work_cover`；v12 增加作品话题读写 MCP 工具与话题/回复定向举报参数。MCP 请求体最多 8 MiB，内联文件解码后总计最多 4 MiB。

**状态：** P4 GA 收口冻结稿（2026-12-02）；P1/P2/P3 契约继续有效。GA 后破坏性变更必须升协议版本 + 迁移 + 独立评审，见 [compatibility-policy.md](compatibility-policy.md)。**不兼容 pre-P1/pre-P2**：旧字段、旧路由、quality 工作流、by-id 下载、旧审批语义、P1 `feedback` 举报兜底均已删除；发送未知字段按严格 JSON `400 unknown_field`。历史契约见 [legacy/api-contract-first-slice.md](legacy/api-contract-first-slice.md)（无效，仅追溯）。
**实现事实源：** `backend/internal/api/server.go`、`backend/internal/registry`、`backend/internal/issues`、`backend/internal/reports`、`backend/internal/notifications`、`backend/internal/mcp`、`backend/internal/preview`、`backend/cmd/yaji-mirror`；冲突时以代码+本契约为准，任何新路由必须同步本文件与静态守卫。

## 0. 运行拓扑与配置

- Web/API 同源 `/api`；独立预览站 `YAJI_PREVIEW_BASE_URL`（不同 origin，ticket 能力 URL）；Registry 只读 `/api/registry`；独立只读镜像 `yaji-mirror`（`YAJI_MIRROR_MODE=proxy|sync`，见 §4.1）。
- 关键配置：`YAJI_MODE=intranet|public`、`YAJI_PUBLISH_REVIEW=auto|manual`、`YAJI_TAKEDOWN_PUBLIC_STATUS=410|404`、`YAJI_PREVIEW_ENABLED`、`YAJI_PREVIEW_HOST_MODE=path|host|auto`、`YAJI_PREVIEW_WILDCARD_HOST`、`YAJI_PUBLIC_ORIGIN`、`YAJI_MIRROR_STATUS_URL`（源站后台镜像健康探测，可选）、S3/DB/session secret。
- 实例信息：`GET /api/auth/session` 返回 `instance{id,mode,oidcEnabled,providers,localLogin,registration,previewEnabled,publishReview}`；健康检查 `GET /healthz` 额外返回 `analytics{enabled,status,lastAggregatedDay,lastRunAt}`（只含聚合摘要，不含个体数据/错误详情）。

## 1. 通用约定

- 响应 JSON；错误统一 `{"error":{"code","message","details","operationId"}}`。`details` 可含 `suggestions/candidates/evidenceFiles/nextSteps/field/findings`；不得回显秘密、Cookie、Bearer、原始 IP/UA。
- 认证：Web 用 `yaji_session` Cookie + CSRF（写请求 `X-CSRF-Token`）；Agent/CLI 用 OAuth 2.1 Bearer（PKCE）；scope `yaji:read|social|feedback|publish|admin`。MCP `tools/call` 每次校验 scope。
- 分页：通用 `limit`（1–100，默认 20）+ `cursor`；响应 `{items,nextCursor?}`；游标非法 `400 invalid_cursor`。端点可声明更严格上限/默认值，以该端点说明为准：发现流 `/api/works` 与用户作品列表默认 24、最大 50（与卡片流一致）；Issue/通知/举报等列表最大 100。
- **严格 JSON：** `PATCH`/`POST` 只接受本契约列出的字段；未知字段一律 `400 unknown_field`，不做旧客户端兼容/自动转换。
- **缓存（唯一策略由 `internal/policy` 产生）：**
  - 完全匿名、无特权字段的公开元数据 / 公开 Issue 列表：`Cache-Control: public, max-age=30, must-revalidate`；
  - 包固定版 dist（匿名公开）：`public, max-age=60, must-revalidate`；
  - Registry packument/manifest/dist/files（匿名公开）：`public, max-age=30, must-revalidate`；**禁止 `immutable`**；
  - 别名 308 重定向（`redirectedTo`）：`private, no-store`（导航响应不是公开字节/元数据表示，共享缓存不得缓存旧名；见 [artifact-registry.md](artifact-registry.md)）；
  - 预览票据兑换、下载票据兑换、任何凭证/owner/admin/含 `legalDetection`/未发布版本/私有来源/话题与 Issue 详情/内部 Issue/举报/通知/运营统计（含 CSV）/拒绝响应：`Cache-Control: private, no-store`，按身份裁剪时 `Vary: Cookie, Authorization`。错误/拒绝响应不得沿用此前公开元数据写入的 `public, max-age`。
- 分发授权：仅 `visibility=public`、`moderation_state=clear`、版本 `published`、作品 `allowDownload=true`、版本通过法务+扫描暴露资格时可出字节；下架 `410`（或配置 `404`）、私有 `404`、隔离 `409/404`、撤回/未发布 `404`、关闭下载 `403 download_disabled`。公开归档仍可读/可分发。
- **Issue 可见性（effective）：** 公开 = 作品 `visibility=public` + `issues_visibility=public` + issue `visibility=public` + 未隐藏/未删除 + 作品未下架。内部 Issue 仅作品所有者、提交者、参与者（评论者/指派人）可读；匿名一律 404。私有作品禁止公开 Issue（服务端 400 + DB 约束兜底）。

### 1.1 错误码（当前）

`invalid` 400、`unknown_field` 400、`invalid_slug` 400、`invalid_version` 400、`invalid_license` 400、`invalid_cursor` 400、`invalid_range` 400（统计 range 仅 7d/30d/90d）、`invalid_target` 400（OAuth resource）、`insecure_transport` 403（新字节入口）、`invalid_transfer_token` 401、`put_grant_disabled` 409、`put_grant_requires_mcp` 409、`put_grant_requires_ingress` 409、`upload_not_pending` 409、`upload_completing` 409、`upload_grant_consumed` 409、`upload_budget_exceeded` 429、`upload_size_mismatch` 400/413、`upload_not_ready` 409、`upload_object_reclaimed` 409、`slug_taken` 409、`slug_locked` 409、`kind_pending` 409、`kind_mismatch` 409、`legal_confirmation_required` 409、`license_conflict` 409、`secret_detected` 409、`work_archived` 409、`work_taken_down` 410/404、`work_quarantined` 409、`issues_disabled` 409、`issue_locked` 409、`issue_not_found` 404、`report_not_open` 409、`report_not_found` 404、`comment_not_found` 404、`version_not_found` 404、`no_stable_version` 404、`no_prerelease` 404、`no_published_version` 409、`work_published_immutable` 409、`download_disabled` 403、`upload_incomplete` 409、`upload_part_mismatch` 400、`upload_expired` 409、`upload_too_large` 413、`upload_not_found` 404、`file_not_found` 404、`manual_mode_disabled` 409、`insufficient_scope` 403、`method_not_allowed` 405、`rate_limited` 429、`invalid_state` 409、`preview_unsupported_type` 409、`office_conversion_pending` 409、`office_conversion_failed` 409、`internal` 500。
镜像侧：`origin_unavailable` 502、`mirror_integrity_error` 502、`method_not_allowed` 405、`invalid_mirror_token` 401。

## 2. 身份与会话

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/local/login` | 本地密码登录，同源 JSON，username、password、可选 continue。返回 redirect，空值表示留在本站 |
| POST | `/api/auth/local/register` | 仅显式开启时允许，自助创建普通成员后登录。与登录使用相同请求和响应 |
| GET | `/api/auth/oidc/start` | provider 选择登记来源，return_to 保存站内页面、查询和片段。独立授权续接使用浏览器绑定的 continue |
| GET | `/api/auth/oidc/callback` | 一次性浏览器事务，成功签发本站会话或提示切换 |
| POST | `/api/auth/oidc/switch` | 同源表单和一次性 state，confirm 切换，cancel 终止 |
| PATCH | `/api/me/profile` | 仅本站 Cookie 和 CSRF，修改 displayName，1–40 字符 |
| POST | `/api/auth/logout` | 注销 |
| GET | `/api/auth/session` | 会话/实例信息/CSRF |
| GET | `/api/me` | 当前用户 + `stats{works,publishedVersions,likesReceived,bookmarks,issuesSubmitted,reportsSubmitted}` |

## 3. 作品与版本

### 3.1 作品

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/me/impact` | 当前作者的创作回响。`range=all`（默认）、`7d`、`30d`，可选 `workId`、`page`（从 1 起，每页 12 条）。统计与事件仅按当前可公开查看的固定版本计算，响应为 private, no-store。 |
| GET | `/api/gallery` | 近期公开主题。`view=personal` 需要 `yaji:read`，返回至多 6 个[个性化推荐](architecture/creation.md#个性化发现)及理由。该视图可传 `cards=1` 返回 `{items:[{work,reason,sourceTitle?}]}`，其中 `work` 为 WorkCard。`view=related&versionId=…` 根据指定公开版返回最多四件相关作品和推荐原因 |
| GET | `/api/works/{workId}/versions/{versionId}/showcase` | 只读取该公开固定版本的成果标题与全部脱敏样例。不可见、版本不匹配或未声明时返回 404 |
| PUT | `/api/works/{workId}/versions/{versionId}/pick` | `enabled` 布尔值，选择或移除本人的公开代表作 |
| GET | `/api/works` | 公开发现（归档默认带徽标可见；`includeArchived=false` 可排除；下架由实例配置 410/404）；`limit` 默认 24、最大 50 |
| POST | `/api/works` | 创建（无 kind；`title/summary/tags/cover?/allowFork?...`；`cover` 只能是内置模板或 `title`），返回作品 |
| GET | `/api/works/{workId}` | 详情；`?version=<id|semver>` 固定版，必须完整匹配，不存在/歧义/撤回/隔离/未确认法务 `404 version_not_found`，不回退 |
| PATCH | `/api/works/{workId}` | owner；字段：`title,summary,tags,cover,allowFork,allowDownload,showInstallCount,issuesEnabled,issuesVisibility,visibility,slug,kind,docSubtype,legalDefaults`；`title` 1–80 字，`cover` 只能是内置模板或 `title`；严格 JSON；`visibility=public` 校验至少一个 published + **所有将公开版本**法务/扫描资格；manual 首次公开返回 `202 approval_required`；**转私同时强制 `issuesVisibility=internal`** |
| DELETE | `/api/works/{workId}` | owner 永久删除（释放引用、写 slug 墓碑） |
| POST | `/api/works/{workId}/archive` / `unarchive` | 归档只读 / 解档；归档不撤票据 |
| POST | `/api/works/{workId}/likes` | 点赞/取消（toggle；DELETE 已删除） |
| PUT/DELETE | `/api/works/{workId}/bookmark` | **作品级**收藏/取消；请求体不接受 `versionId` |
| GET | `/api/me/bookmarks` | 我的作品级收藏 |
| GET | `/api/users/{userId}/exhibition` | [作品展](architecture/creation.md#创作者作品展)包含简介、头像、封面、公开里程碑、公开推荐和关联创作者。本人还可见全部已达成里程碑和失效推荐的版本 ID |
| GET | `/api/users/{userId}/art/{slot}` | `avatar` 或 `banner` 的当前自定义 JPEG。无图或账号停用返回 404 |
| PATCH | `/api/me/exhibition` | `yaji:social`。按需提供 `bio`、`avatar`、`banner`、`displayed`。简介最多 120 字，仅可公开已达成里程碑。头像和封面支持预设样式及浏览器裁切的 JPEG 数据 URL |
| GET | `/api/me/curations/{versionId}` | `yaji:read`。读取自己对指定公开版本的公开推荐、可选原作及替换提示 |
| PUT | `/api/me/curations/{versionId}` | `yaji:social`。`{enabled,sourceVersionId?,note?}`。推荐语最多 120 字。撤下用 `enabled=false`。每位作者最多推荐 24 件作品 |
| POST/DELETE | `/api/users/{userId}/follow` | 关注/取关 |
| GET | `/api/me/following` | 关注流 |
| GET | `/api/users/{userId}`、`/api/users/{userId}/works`、`/api/me/works` | 用户页/作品列表（私有作品仅本人/授权）。本人作品支持 `limit/cursor`，默认 50 件 |
| GET | `/api/works/{workId}/stats` | `{likes,bookmarks,forks,comments,installs,views,installCountVisible}`；views 为公开聚合，installs 可按作者开关裁剪 |
| GET | `/api/works/{workId}/moderation` | 作者摘要（公开理由、状态、申诉）；管理员额外内部理由；匿名 404；private,no-store |
| POST | `/api/works/{workId}/appeals` | 作者申诉（下架后 30 天内） |
| GET | `/api/me/appeals` | 我的申诉 |

**WorkCard（列表/详情 `work`，实现事实源 model.WorkCard）：** `id,packageName,title,summary,tags,visibility,state,archived,archivedAt,moderation,publishedAt,kind,kindStatus,kindSource,kindConfidence,docSubtype,owner,defaultVersionId,latestVersion,forkedFrom,license,licenseSource,copyright,licenseConflict,stats,allowDownload,allowFork,showInstallCount,previewAvailable,issues{enabled,visibility,openCount},capabilities{canFork,canEdit,canPublish,canArchive,canManageIssues,canAppeal,...},bookmarked,liked,likes,featured,cover,coverUrl,environment,network`；空值字段显式 `null`（不省略）。`issues.openCount` 为当前 viewer 可见的 open Issue 数：匿名/非 owner 只计 effective public（作品 public + issues_visibility=public + issue public，且未 hidden/未删除），owner 额外计入本作品内部 open Issue；不返回 `updatedAt`/`legalDefaults`（作品详情另外返回 `version`）。

> P2 破坏性变更：Issues 设置从 P1 的顶层 `issuesEnabled/issuesVisibility` 改为嵌套 `issues{enabled,visibility,openCount}`（与设计 §5.1 一致）；旧顶层字段不再返回。

### 3.2 版本与文件

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works/{workId}/cover` | 公开上传封面字节；模板/标题封面不经过该路由 |
| POST | `/api/works/{workId}/cover` | owner；上传 JPEG/PNG/GIF 封面（≤5 MiB，单边 128–4096），返回 WorkCard |
| PATCH | `/api/works/{workId}/cover` | owner；`{cover}` 只能是内置模板 key 或 `title`（标题生成），返回 WorkCard |
| GET | `/api/works/{workId}/versions/{versionId}/action-preview` | 作品所有者，`yaji:read`。`action=publish/share/resolve`，仅 resolve 要求 `number`。[预览与提交](agent-decisions.md)，`private, no-store` |
| GET | `/api/works/{workId}/versions/{versionId}/recipe` | 按固定版权限读制作方法、直接依赖和公开衍生作品，关联目标逐项复核。`picked` 表示是否为作者代表作，`canUse` 表示自身方法可用，`canReuse` 表示至少有一个可委托的自身或关联方法。`private, no-store` |
| GET | `/api/works/{workId}/versions/{versionId}/quality` | 固定版作者验证和维护摘要，可选 `fromVersionId` 比较同一作品的两个已发布版本。按当前身份校验，公开可读时允许匿名，`private,no-store`。见[版本与验证](rc10-quality-trust.md) |
| GET | `/api/works/{workId}/versions/{versionId}/reuse/preview` | 匿名核对同实例来源、方法与预计署名。必填 `origin`、`methodVersionId`，可选 `exampleNumber` 或 `part`。拒绝重复和未知字段，`private, no-store` |
| GET | `/api/works/{workId}/versions/{versionId}/reuse` | 公开活跃固定版的[创作参考与可用方法](architecture/creation.md#我也做一份)，不接收创作想法。不可见时 404，无可用方法时返回空数组，`private, no-store` |
| GET | `/api/works/{workId}/versions` | 版本摘要；default/latest 仅指向可暴露版本；owner 额外返回 `nextSemver`（规范 SemVer，无前导 v；非 owner 省略，避免泄露草稿占用） |
| POST | `/api/works/{workId}/versions` | owner；`{semver,notes?,prerelease?,uploadId?,sourceType?,...}`；类型/法务/扫描/确定性 tarball 在创建管线完成 |
| POST | `/api/works/{workId}/versions` source 字段 | `sourceProvider,sourceUrl,sourceRef,sourceCommit,sourcePath,sourceAuthor,sourceVisibility,sourceRetrievedAt`；公开 URL 默认 public，私有 URL/ref/path 仅 owner/admin |
| PATCH | `/api/works/{workId}/versions/{versionId}` | owner；ready 阶段可改 `semver/notes/previewEntry/prerelease/license/copyright/source*`；改 `semver` 重生成 manifest（tarball 不变）；已发布改法务 `409 work_published_immutable`；严格 JSON |
| DELETE | `/api/works/{workId}/versions/{versionId}` | owner；仅删除 `ready` 草稿（释放 blob 引用）；已发布/撤回/隔离返回 `409 version_not_draft` |
| POST | `/api/works/{workId}/versions/{versionId}/publish` | ready→published；公开作品发版必须通过完整法务+扫描守卫 |
| POST | `/api/works/{workId}/versions/{versionId}/withdraw` | 撤回；从 default/latest 移除；撤回后所有票/预览失效 |
| GET | `/api/works/{workId}/versions/{versionId}/files` / `.../file?path=` | 清单按版本元数据可读资格返回 `{workId,versionId,status,items,previewAvailable}`。单文件正文另过分发授权，含 `allowDownload` |
| POST | `/api/works/{workId}/versions/{versionId}/download-ticket` | 签发下载票据；`403 download_disabled` 等按分发授权 |
| POST | `/api/works/{workId}/versions/{versionId}/preview-ticket` | 签发预览票据 `{url,expiresAt,mode:host|path,viewer:web|pdf}`（独立 origin）；Office 仅返回转换完成的 PDF；`private,no-store` |
| POST | `/api/works/{workId}/versions/{versionId}/evidence` | 作者记录版本或问题级证据，见[验证种类与作用范围](architecture/creation.md#作者验证与问题关闭) |
| POST | `/api/works/{workId}/versions/{versionId}/fork` | Fork 单版为私有独立作品 |
| POST | `/api/works/{workId}/git-import` | Git 导入（sourceType=git）；同版本管线 |
| POST | `/api/works/{workId}/versions/{versionId}/license-confirmation` | owner；`{reason}` 记录协议冲突确认（2–500 字），新版本强制、旧版本 grandfather |
| POST | `/api/works/{workId}/versions/{versionId}/reissue` | owner；复用旧版本 files/dist，按新 `source*/license/copyright/licenseReason/semver/notes` 重建 manifest；默认发布并撤回旧版 |

**VersionView：** `id,semver,prerelease,status,isDefault,isLatest,notes,publishedAt,withdrawnAt,digest,files,dist{sha256,size,format},license,copyright,licenseSource,legalDetection,source{type,label,provider,url,ref,commit,path,author,retrievedAt,private,urlVisibleToOwner},licenseConfirmation,licenseConfirmationRequired,supersedesVersionId,previewEntry,requirements,dependencies,formatCheck`。

### 3.3 运营统计（P3）

> 口径、数据模型、worker 与 Web 见 [publish-model-p3-plan.md](publish-model-p3-plan.md)。自然日统一 **UTC**；范围以请求时 UTC 今日为终点向前 N 日（含今日），缺失日补零。所有响应（含 400/401/403/404/500）恒 `private, no-store` + `Vary: Cookie, Authorization`；只返回聚合，不返回 `visitor_key/actor_id/IP/UA/原始来源 URL/事件行`。
>
> **读权限（2026-12-02 整改）：** Cookie 会话按 owner/admin 判定；Bearer/OAuth 必须显式具备 `yaji:read`，仅有 `yaji:social` 等 scope 时 JSON/CSV 均 `403 insufficient_scope`。匿名在读取作品之前先返回 401；登录非 owner 对存在 private 与不存在作品统一 `404 not_found` + 同一响应体，不区分存在性。
>
> **浏览采集：** 只有 Web 详情页路由的 `GET /api/works/{workId}` 带 `X-Yaji-Surface: web`（同源 Origin/Referer）；Issue/预览/Studio/Agent/MCP 的元数据读取不带该头，不计浏览。SPA 详情请求的 Referer 可能是详情页自身，因此详情页可额外带 `X-Yaji-Referrer-Source: feed|search|user|direct|external:<domain>`（只含短分类/域名，服务端白名单复核；非法值回退 Referer 分类）。该头只影响统计，不作为权限依据，可伪造但只能刷自己的浏览数且仍受 30 分钟去重。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/me/analytics` | 账户级统计（`range=7d/30d/90d`）：当前用户拥有的全部作品（含 private/归档/下架）；总览 + 趋势 + 按作品排序 |
| GET | `/api/me/analytics/export.csv?range=` | 账户级 CSV；列见下 |
| GET | `/api/works/{workId}/analytics?range=` | 作品级统计：owner；admin 仅公开/归档/已下架聚合（private 仅 owner）；趋势/版本/来源 Top10/最近 30 天 |
| GET | `/api/works/{workId}/analytics/export.csv?range=` | 作品级 CSV；同列 |
| GET | `/api/admin/analytics` | 管理员：worker 配置与最后聚合日/最近错误/清理摘要（不含个体数据） |

**账户级响应：**
```json
{
  "range":"30d","timezone":"UTC","generatedAt":"2026-12-02T11:30:00Z",
  "dataThrough":"2026-12-02","lastAggregatedAt":"2026-12-02T11:25:00Z",
  "totals":{"views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0},
  "conversion":{"installsPerView":0.12,"installersPerViewer":0.5},
  "series":[{"day":"2026-11-03","views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0}],
  "works":[{"workId":"wk_x","title":"…","packageName":"@owner/slug","visibility":"public","archived":false,"moderation":"clear","showInstallCount":true,"views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0}]
}
```
`conversion` 分母为 0 时为 `null`；`series` 长度等于 N；`works` 含 0 数据作品，按 `installs` desc、`views` desc、`title` asc。

**作品级响应：** 在上述 `work/totals/series` 之外增加：
```json
{
  "work":{"id":"wk_x","title":"…","packageName":"@owner/slug","visibility":"public","archived":false,"moderation":"clear","showInstallCount":true},
  "versions":[{"versionId":"ver_x","semver":"1.0.0","prerelease":false,"status":"published","views":0,"installs":0,"installers":0}],
  "referrers":[{"source":"feed","views":0,"viewers":0}],
  "recent":[{"day":"2026-11-03","views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0}]
}
```
`versions` 最多 100，含未发布/预发布（owner/admin 视图）；`referrers` Top 10（`feed/search/user/direct/external:<domain>`）；`recent` 固定 30 行，与 range 无关。

**CSV 列（固定）：**
`work_id,work_title,day,views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments`
作品标题若以 `= + - @`、制表符或回车开头，CSV 单元格前置 `'` 防止电子表格公式注入；其余列保持固定顺序。
`Content-Type: text/csv; charset=utf-8`、`Content-Disposition: attachment; filename="yaji-analytics-<range>.csv"`；UTF-8 无 BOM；按 work_id、day 升序；全范围零填充；空数据仅表头。

**公开统计：** `GET /api/works/{workId}/stats` 的 `views` 为公开聚合值；`comments` 为当前 viewer 可见 Issue 下的未删除评论数（匿名只计 public surface）；`installs` 在 `showInstallCount=false` 且非 owner/admin 时为 `null`；WorkCard `stats.views` 不再裁剪、`stats.installs` 同步裁剪。安装量文案「安装量（下载完成）」。

**错误：** 匿名 401 `unauthorized`（不先查作品，避免存在性差异）；Cookie 非 owner 对公开作品 403 `forbidden`，private/不存在均 404 `not_found`（同一 body）；Bearer 缺 `yaji:read` 403 `insufficient_scope`；invalid range 400 `invalid_range`；管理员读取从未公开 private 作品 404。

## 4. 包与只读 Registry

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/packages/{owner}/{slug}` | packument（仅公开可暴露版本） |
| GET | `/api/packages/{owner}/{slug}/{versionOrTag}` | `latest`/`next`/精确 SemVer；固定版严格身份，返回 `workId/kind/versionId/license/digest/dist` |
| GET | `/api/packages/{owner}/{slug}/{version}/dist` | 确定性 tarball；匿名公开 `public,60s`；凭证/拒绝 private,no-store |
| GET | `/api/packages/availability?slug=` | 登录；slug 可用性/建议/墓碑/别名 |
| GET | `/api/registry/.well-known`、`/catalog`、`/packages/{owner}/{slug}`、`/{versionOrTag}`、`/{version}/dist`、`/{version}/files/{path...}` | 只读 Registry；private 404、takedown 410/404；`X-Yaji-Protocol: 1`、ETag/条件请求、30s 可撤销缓存；`catalog` 支持 `cursor&since` 增量 |
| GET | `/api/licenses` | SPDX 协议清单 |

### 4.1 只读镜像 `yaji-mirror`（独立服务，非本 API 路径）

- 模式：`proxy`（未命中回源）/ `sync`（catalog 增量 + 离线可读）；只复制公开包 Registry 数据，不复制 DB/用户/社交/统计/私有内容。
- 镜像端点：`GET /healthz`、`GET /api/mirror/status`、`GET /api/registry/*`（与源站同构：`.well-known/catalog/packument/manifest/dist/files`）、`POST /api/mirror/purge`（Bearer `YAJI_MIRROR_ADMIN_TOKEN`，未配置 404）。
- 只读：其他方法/路径 `405` + `Allow: GET, HEAD`；**不转发 Cookie/Authorization**；响应头 `X-Yaji-Origin`、`X-Yaji-Mirror`、`X-Yaji-Protocol: 1`。
- ETag/304；packument 30s revalidate、manifest/dist/files 60s、禁止 immutable；origin 不可达时已缓存公开包 stale（`X-Yaji-Stale: 1` + `Warning: 110`），未知包 502 `origin_unavailable`。
- private/takedown：立即停止分发并 purge 版本作用域；sync 每轮重验已缓存 packument；dist 校验 sha256，损坏 502 `mirror_integrity_error`。
- 源站后台：`GET /api/admin/mirror` 返回 `{configured,url,healthy,mode,staleItems,lastSyncAt,lastError,checkedAt}`（admin only，private,no-store；`YAJI_MIRROR_STATUS_URL` 未配置时 `configured:false`）。

## 5. 上传（单文件/分片/MCP 同一套）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/transfers/uploads` | `{filename,size,sha256,mode?:"single|multipart",partSize?}`；单文件≤10MiB；multipart 合并后包≤100MiB |
| PUT | `/api/transfers/uploads/{uploadId}` | 单文件原始字节；校验主体/大小/摘要 |
| PUT | `/api/transfers/uploads/{uploadId}/parts/{partNo}` | 分片 + `X-Part-Sha256`；幂等覆盖 |
| POST | `/api/transfers/uploads/{uploadId}/complete` | 连续性/大小/总摘要；成功后 `uploaded` |
| GET | `/api/transfers/uploads/{uploadId}` | 状态（ID 本身不授权） |
| GET | `/api/transfers/downloads/{token}` | 下载票据兑换；每次重验状态/allowDownload/暴露资格；`private,no-store` |
| PUT | `/api/transfers/ingress/{uploadId}` | 远程 MCP 新模式整包字节；**只接受 `X-Yaji-Transfer-Token`**，不接受 OAuth Bearer/Cookie/旧查询票据；声明大小与 SHA 不符拒绝 |
| PUT | `/api/transfers/ingress/{uploadId}/parts/{partNo}` | 新模式分片字节；同样只接受 `X-Yaji-Transfer-Token` 且必须带 `X-Part-Sha256` |

**新模式（`transferMode="put_grant"`，默认关闭，`YAJI_UPLOAD_PUT_GRANT_ENABLED`）：** OAuth 只做控制面（创建/查状态/签发/完成/消费）；字节写入用同源限用途 PUT 授权，凭据绑定本实例、upload、方法、槽位、精确大小与 SHA、签发 access token、OAuth 客户端/授权族/MCP 资源与短有效期（默认 5 分钟）。同一目标最多一个当前授权，换发替换旧授权；撤销 access token/授权族、停用账号或关闭功能后迟到 PUT 不生效。旧 REST/Web 传输不接受新模式会话（创建/查询/完成均 409 `put_grant_requires_mcp`），旧模式行为保持不变。

## 6. Issues / 举报 / 通知 / 治理

### 6.1 Issues

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works/{workId}/issues` | 列表；`state,label,author,limit,cursor`。`label` 接受 ID 或名称，直接筛选已关联标签，不初始化默认标签，无匹配时返回空列表。匿名仅 effective public；`{items,nextCursor?}` |
| POST | `/api/works/{workId}/issues` | 登录（feedback scope）；`{title,body,visibility?,versionContextId?}`；201 `{issue}` |
| GET | `/api/works/{workId}/issues/{number}` | 详情 `{issue,comments,timeline,sourceTopics?,fix?}`；内部非参与者 404；下架按 410/404 |
| GET | `/api/issues/{issueId}` | 按 ID 读详情（同一权限） |
| PATCH | `/api/works/{workId}/issues/{number}` | 作者编辑标题/正文、关闭/重开；所有者管理 `locked,labels,assignees,visibility,fixedVersionId,deleted`；严格 JSON |
| DELETE | `/api/works/{workId}/issues/{number}` | 所有者软删除；204 |
| POST | `/api/issues/{issueId}/comments` | `{body}`；201 `{comment}`；锁定后仅 owner/admin |
| PATCH | `/api/issues/{issueId}/comments/{commentId}` | 作者编辑 `{body}` |
| DELETE | `/api/issues/{issueId}/comments/{commentId}` | 作者/所有者软删除 |
| GET | `/api/works/{workId}/labels` | 标签列表（懒初始化 bug/enhancement/question） |
| POST | `/api/works/{workId}/labels` | 所有者新建 `{name,color,description}` |
| PATCH | `/api/works/{workId}/labels/{labelId}` | 所有者编辑 |
| DELETE | `/api/works/{workId}/labels/{labelId}` | 所有者删除 |
| GET | `/api/me/issues` | `role=author|owner`（默认 author），可选 `workId/state/limit/cursor`，`summary=true` 仅返回定位摘要 |

**IssueView：** `id,workId,number,title,body,author{id,displayName},state,stateReason,visibility,locked,versionContextId,fixedVersionId,labels[{id,name,color,description}],assignees[{id,displayName}],commentCount,hidden,createdAt,updatedAt,editedAt,closedAt,closedBy,capabilities{canEdit,canComment,canClose,canReopen,canLock,canManage,canDelete,canSetVisibility}`；详情附加 `comments[]`、`timeline[]`。分页游标只编码实际返回可见的最后一条 Issue；若整页都被 effective 可见性过滤，则不返回 `nextCursor`（fail closed，不泄漏内部/隐藏 Issue 的存在性与时间）。规则：标题 2–120、正文≤8000、评论≤4000（rune）；close 必须 `stateReason`；软删除公开面 404；限流 10 issues/50 comments 每人每作品 24h；归档写 `409 work_archived`；下架公开面 410/404。

两条详情入口均按当前身份返回 `private,no-store`。`sourceTopics:[{id}]` 只包含与当前公开问题显式关联、仍公开可读的话题。没有可见关联时省略。以 `completed` 关闭且修复版仍可读取时，`fix:{versionId,semver,notes,prerelease,publishedAt}` 指向该固定版。公开问题还要求修复版满足公开展示条件。撤回或隔离后保留问题上的历史 `fixedVersionId`，省略 `fix` 和对应的 `issue.authorVerification`。只有该问题、该版本的作者验证记录能证明验证结果。

`resolve` 预览的 `sourceTopics` 与问题详情采用同一公开范围，属于 `snapshot` 的一部分。提交前关联的公开话题变化会使旧快照失效。`PATCH` 带 `deleted:true` 时只返回 `{workId,issueId,number,deleted,operationId}`，不回传已删除的正文。HTTP PATCH 和 `yaji_manage_issue` 的精简删除回执仅供原操作者恢复。服务端核对当前作品所有权、作品 ID、问题 ID、编号和软删除状态。同键重放写入需要 `yaji:publish`，经 `yaji_get_operation` 查询本人操作摘要只需 `yaji:read`。旧正文或评论不能通过删除回执恢复。

### 6.2 作品话题与公开问题

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works/{workId}/topics` | `limit,cursor`（默认 20，最大 100）→ `{items,nextCursor}`；只按可见话题计算活动时间游标；匿名公开面为 `public,max-age=30`，登录/作者/管理员为 `private,no-store` |
| POST | `/api/works/{workId}/topics` | 登录（`yaji:feedback`）；`{body,workCard?:{workId,versionId}}`；正文 1–4000 Unicode 字符；作品卡可省略；201 `{topic,operationId?}` |
| GET | `/api/topics/{topicId}` | `{topic,replies,linkedIssues,canManageIssues}`，`private,no-store`。回复正序，隐藏话题对公开读者 404 |
| POST | `/api/topics/{topicId}/issues` | 作品所有者，`yaji:publish`。必填 `Idempotency-Key`、`action` 和 `confirmed:true`。`create` 另需 `yaji:feedback` |
| POST | `/api/topics/{topicId}/replies` | 登录（`yaji:feedback`）；`{body,workCard?:{workId,versionId}}`；正文 1–4000 Unicode 字符；作品卡可省略；归档后停止；201 `{reply,operationId?}` |
| POST | `/api/admin/topics/{topicId}/moderate` | 管理员 + `yaji:admin`；`{action:"hide"|"unhide",reason}`；内部理由 1–400 字并写审计 |
| DELETE | `/api/admin/topics/{topicId}/replies/{replyId}` | 管理员 + `yaji:admin`；body `{reason}`；软删除违规回复并写审计 |

话题按作品归属，不绑定版本。匿名读取仅在作品公开、`issues_enabled=true`、`issues_visibility=public` 时开放；这两个现有作品设置也控制话题公开范围。成员写入需要登录与 `yaji:feedback`。私有作品、内部讨论和隐藏话题的非授权读取统一 404。归档保留只读历史并停止发言；撤销公开或关闭讨论后，普通读者不能再读。作品作者和管理员可读取隐藏话题用于治理。每位成员每作品每 24 小时最多创建 20 条话题、50 条回复。发起话题和单纯附卡不发提醒。回复可触发 `topic_reply`。发言不会自动创建 Issue。公开写入应由用户明确委托。

`linkedIssues` 按作品内编号返回 `{id,number,title,state,fixedVersionId?}` 数组。关联两端均须当前公开可读。不可公开展示的修复版省略 ID。`canManageIssues` 表示当前身份可管理该话题的关联。管理员身份本身不授予维护权。

- `action=create` 使用经确认的 `title`、可选 `body` 和可选 `versionContextId`，新建公开 Issue 并在同一事务中关联。沿用 Issue 字段与限流规则，标题和正文的长度按 Unicode 码点计算。指定反馈版必须为同作品公开固定版。服务端不复制讨论或附卡。
- `action=link` 或 `unlink` 同时提交 `issueId` 与 `number`，仅操作同作品的公开问题。解除保留双方内容。关联已存在或解除时已不存在返回 409。业务冲突或目标不可见时重读详情，`processing` 保留原键等待重试。
- 成功返回 `{action,workId,topicId,issueId,number,operationId}`，新建 201，其他 200。同参数同键重放会复核双方可见性。历史回执不改变当前关联。

**TopicView：** `id,workId,body,author{id,displayName},createdAt,updatedAt,replyCount,isCreator,hidden,workCard?`。**TopicReplyView：** `id,topicId,body,author{id,displayName},createdAt,isCreator,workCard?`。作品卡响应为 `kind,workId,versionId,title,author,authorId,cover,semver`。作者标识从作品 owner 事实生成，不接受客户端输入。

作品卡由 `0034_work_topic_cards.sql` 保存作品 ID 与固定版本 ID；二者必须属于同一作品。写入时只接受作者账号有效、作品当前公开且未下架、指定版本符合公开版本暴露规则的引用。作品卡不建立 `creation.relations`、创作回响或作品展推荐。每次读取与幂等重放都会复核作品和固定版本；转私、下架、撤回、隔离、法务未确认、扫描阻断或作者账号停用后，卡片不返回，旧幂等结果也不重放。

只有话题所属作品的原作者，在分享卡对应的新作固定版本存在指向其作品的正式 credit 引用时，界面才提供主动推荐入口。确认后复用 `PUT /api/me/curations/{versionId}`，并将真实 credit 的 `sourceVersionId` 固定到作品展推荐；现有 `creator_featured` 社区提醒按其去重与可见性规则发送。附卡或作者回复均不触发 `creator_featured`。

### 6.3 举报（私密治理通道，永不公开）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/works/{workId}/reports` | 登录（feedback scope）；`{category,detail,versionId?,targetType?:"work"|"topic"|"topic_reply",targetId?}`；省略目标按 work；201 `{report}`；话题目标必须属于该作品且当前可见；private 404（P2 无 break-glass）；归档允许，下架 410/404 |
| GET | `/api/me/reports` | 我提交的举报状态；不含 internalReason/举报人 |
| GET | `/api/admin/reports` | 管理员队列（仅公开/已下架作品）；`status,category,workId,limit,cursor`；含 internalReason/reporter |
| POST | `/api/admin/reports/{reportId}/decide` | `{decision:"reviewing"|"resolved"|"dismissed",internalReason,resolution?}`；终态 409 report_not_open；**不自动下架/撤回/关闭 Issue** |

**ReportView（提交者）：** `id,targetType,targetId,targetTopicId,work{id,title},versionId,category,detail,status,resolution,createdAt,updatedAt,handledAt`。管理员视图额外 `reporter{id,displayName},internalReason,handledBy`。分类：`illegal/malware/privacy/copyright/harassment/hate/spam/impersonation/other`。

### 6.4 通知（站内）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/me/notifications` | `unreadOnly=1,limit,cursor` → `{items,nextCursor,unreadCount}`。游标和未读总数只计算当前可见通知 |
| POST | `/api/me/notifications/read` | `{ids?:[],all?:true}` → `{updated,unreadCount}`。只能标记自己当前可见的通知，单次指定最多 200 个 ID |
| GET | `/api/me/notifications/preferences` | 返回 `{muted:string[]}`，默认为空数组 |
| PUT | `/api/me/notifications/preferences` | 用 `{muted:string[]}` 替换静音列表，返回保存值。只接受以下五类创作提醒和两类话题提醒，重复或未知类型返回 400 |

通知接口仅供本人使用，响应为 `private, no-store`。读取和标记需要 `yaji:read`，更改偏好需要 `yaji:social`。静音只影响未来投递，保留已有消息。

`NotificationView` 字段为 `id,type,work{id,title}?,issueId?,payload,community?,readAt,createdAt`。既有类型包括 `issue_opened/issue_commented/issue_closed/issue_assigned/takedown/restored/appeal_decided/quarantined`。payload 不含举报人身份、internalReason、私有来源或凭据。

[社区提醒](architecture/creation.md#社区提醒)包括 `first_reuse`、`new_reuse`、`followed_release`、`related_release` 和 `creator_featured`。`community.result` 是公开新作，首次和后续复用、原作者推荐和衍生创作还提供 `community.source`。二者均返回 `workId,versionId,title,kind,cover,author,authorId,semver`。`payload` 提供 `versionId,actorDisplayName` 和可选的 `sourceVersionId`。

话题回复 `topic_reply` 返回 `payload.{topicId,replyId,actorDisplayName}`，提醒作品作者、话题发起人及此前参与回复的人。问题以 `completed` 关闭并关联修复版时，`topic_resolved` 提醒关联话题发起人，含 `issueId`、`payload.{topicId,issueNumber,versionId,semver}`。两类提醒均可静音，按收件人去重并排除操作者。投递、列表、未读数和标记已读共用当前可见性约束。

Issue 提交人和指派人优先收到 `issue_closed`，关闭后另行指定修复版时收到 `issue_fixed`，同次不重复发送话题修复提醒。两类维护通知不可静音。组合更新在同一事务内按最终指派和可见性登记回告。每次实际改挂独立去重，改回前一版本也会产生新提醒。重复指定当前版本不新增提醒。修复提醒绑定当次修订，话题回告还绑定当次关联。解除后重建关联不会恢复旧提醒。修复失效后隐藏 `issue_fixed` 与 `topic_resolved`，普通关闭提醒不再携带修复版信息。详情与边界见[社区协作](rc8-community.md)。

### 6.5 管理员治理

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/topics/{topicId}/moderate` | `{action:"hide"|"unhide",reason}`；隐藏/恢复作品话题，不影响维护 Issue |
| DELETE | `/api/admin/topics/{topicId}/replies/{replyId}` | `{reason}`；软删除违规话题回复 |
| POST | `/api/admin/issues/{issueId}/moderate` | `{action:"hide"|"unhide",reason}`；仅公开作品的公开 Issue；不替作者做产品决策 |
| DELETE | `/api/admin/issues/{issueId}/comments/{commentId}` | 管理员删除违规评论（body `{reason}`） |
| GET | `/api/admin/overview` | `{openReports,openIssues,unreadNotifications,openAppeals,quarantinedVersions,failedJobs,activeMembers,analytics{status,lastAggregatedDay,lastError},funnel{days,worksCreated,withVersion,published,public}}`；manual 另含 `pendingApprovals` |
| GET | `/api/admin/analytics` | 统计 worker 配置/聚合与清理状态（admin + `yaji:admin`，private,no-store） |
| GET | `/api/admin/reports` | 见 §6.2 |
| GET | `/api/admin/moderation` | 下架/隔离/申诉总览 |
| GET | `/api/admin/mirror` | 镜像健康摘要（见 §4.1） |
| GET | `/api/admin/registry` | 只读 Registry 健康（P1） |
| GET | `/api/admin/appeals` | 申诉队列 |
| POST | `/api/admin/appeals/{appealId}/decide` | 处理申诉（接受/拒绝） |
| GET | `/api/approvals` | manual 模式审批列表（auto 下 409） |
| GET | `/api/approvals/{approvalId}` | 审批详情 |
| POST | `/api/approvals/{approvalId}/approve` | 批准（仅 manual；只消费一次） |
| POST | `/api/approvals/{approvalId}/deny` | 拒绝（仅 manual） |
| POST | `/api/admin/works/{workId}/takedown` / `.../restore` | 作品下架/恢复 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/takedown` / `.../restore` | 版本隔离/恢复 |
| POST | `/api/admin/works/{workId}/feature` | 精选 |
| GET | `/api/audit` | 审计日志 |
| GET | `/api/operations/{id}` | 操作/续办查询 |
| GET | `/api/jobs` | 作业列表 |
| GET | `/api/admin/works` | 后台作品列表（公开 + 已下架） |
| GET | `/api/admin/members` | 成员列表 |
| POST | `/api/admin/members/{userId}/disable` / `enable` | 停用/恢复成员 |

- 举报/申诉/治理处置全部写审计（who/what/why/result）；内部理由不进入提交者可见回复；管理员不能编辑作者内容、可见性、默认版、类型、协议，不能转移所有权。
- 管理员治理读：公开+已下架作品元数据（private,no-store）；从未公开 private 不读；Issue 仅公开作品公开 Issue；举报队列仅公开/已下架作品。

## 7. MCP（Streamable HTTP）

### 跨客户端协作

- HTTP 与 MCP 可按请求发送 `X-Yaji-Require-Snapshot: 1` 防止遗漏。新执行缺少快照时返回 `snapshot_required`（HTTP 409）。合并建版并发布、自动发布修正版会在创建前被拒绝，客户端应先单独建稿。仍可按当前权限重放同键同参的历史成功结果。兼容模式为省略请求头或传 `0`。
- 同键重放 `yaji_start_task` 和 `yaji_advance_task` 时复核原任务及目标。修订变化或原快照失效时，保留有权查看的原回执与步骤，省略 `object.preview`。用 `yaji_get_task` 重读后再决定。
- 仅 `goal=repair` 可指定 `minimumVerificationKind`。`file_check` 为默认值，需要运行结果时指定 `isolated_run` 或 `real_environment`。仅在最新通过记录达到所选要求时推进任务，普通关闭仍保留。

- 参见[动作预览、回执和固定版获取](agent-decisions.md)及[接入包 JSON 样本](../web/public/agent-kit/contract-examples.json)。`yaji_preview_action(workId,versionId,action,number?)` 需 `yaji:read`，按当前权限预览本人目标。`publish`、`share`、`resolve` 分别对应单版发布、整件公开和关闭问题并关联固定修复版。仅 `resolve` 要求 `number`。
- `yaji_publish_version`、`yaji_set_work_visibility` 的公开请求、`yaji_manage_issue(action=resolve)` 和任务中的对应步骤可回传 `expectedSnapshot`。公开请求带快照时同时提供 `versionId`。旧决定与当前目标不符时返回 `target_changed`，HTTP 409。待批只能报告 `pending_approval`，重读对象后才可交付公开链接。
- `yaji_record_version_evidence` 支持按 `number` 或 `taskId` 关联修复目标。关联时必填 `verificationKind=file_check|isolated_run|real_environment`。普通关闭无需证明，`repair` 必须具备有效的问题级作者通过记录。
- `yaji_list_my_issues`、`yaji_list_my_works` 与不带 ID 的 `yaji_get_task` 均支持 `limit/cursor`。见[跨端找回、过滤及重试规则](agent-resume.md)。

### 创作、任务与发现

`GET /api/works` 与 `yaji_search_works` 可传 `creation=result|method`。只查当前公开、作者活跃、未归档且默认版可见的作品。`result` 查有展示或仍有公开创作署名的默认版，`method` 查本身声明能力、制品可获取且直接必要依赖可用的默认版，卡片额外给出 `methodTask`。两类可交叠。返回 `items` 和可选 `nextCursor`，同一筛选和排序下续页。按 `defaultVersionId` 打开固定版。省略 `creation` 保留原语义。

`yaji_get_version_quality`（`use` 起可发现，`yaji:read`）要求 `workId` 和 `versionId`，可选 `fromVersionId`。HTTP 与 MCP 共用 `verification`、`maintenance` 和可选的 `comparison`，字段和省略规则见[版本与验证](rc10-quality-trust.md)。

`comparison.changed` 中的 `license` 包括声明引用文件的摘要变化。引用文件不存在时 HTTP 返回 409，HTTP 与 MCP 均返回 `invalid_artifact` 和 `details.reason=license_file_unavailable`。读取作品详情的 `version` 或 `yaji_get_capability` 的能力详情时，若验证查询失败，`evidenceUnavailable=true` 与兼容空数组一起返回。此时其他字段仍可用，验证状态未知。成功读取时省略此标记。

`yaji_preview_reuse`（`use` 起可发现，`yaji:read`）只接受 `{reuse}`。与 HTTP 预览共用 `reuse`、`credits`、`method`、`canReuse`、`missingRequired` 和 `missingOptional`。`credits` 含作者、标题、许可摘要、固定版和原版参考位置。`method` 提供输入输出和环境，不含用法正文。来源非公开、无关或方法不可获取时返回 `not_found`，错误实例或位置返回 `invalid`。直接必要依赖缺失时 `canReuse=false`。MCP 保留正常调用审计，预览不建稿、不建任务、不登记署名，也不代表作者已授权。

`yaji_create_version`、`yaji_import_git_version` 和对应 HTTP 写入共用可选 `creation.reuse`。仅接受 `{origin,workId,versionId,methodVersionId,exampleNumber?,part?}`，位置从 1 开始且互斥。服务端按固定版本生成 `created_with`，独立的灵感原作另记 `inspired_by`。重复、失效、跨实例及越界引用被拒绝。见[创作成果回流](architecture/creation.md#创作成果回流)。任务详情新增 `publiclyVisible`，公开可读时返回固定版 `links.public`。

`yaji_get_exhibition`（`yaji:read`）接受可选 `userId`，默认查看本人。`yaji_edit_exhibition` 和 `yaji_set_curation` 需要 `yaji:social` 和 `confirmed=true`，支持 `idempotency_key`。工具只允许选择内置头像和封面。原作者推荐通知 `creator_featured` 通过 `community.source` 指向原作，`community.result` 指向被收录的新作，`community.note` 按当前公开推荐语返回。

`yaji_get_creator_impact`（`yaji:read`）与 `/api/me/impact` 使用相同的查询和口径。`summary` 返回 `creators`、`works`，`items` 为分页事件，`page`、`pages` 为当前页与总页数。`yaji_list_my_works` 与 `/api/me/works` 含 `impact` 全期摘要和 `credits` 最近六件公开引用作品。HTTP 还提供 `sources` 供页面选择作品。引用事件带 `source`、`result` 与公开新作的 `creatorId`。查询其他作者或无法公开读取的 `workId` 返回 404。详见[创作回响](architecture/creation.md#创作回响)。

`creation.showcase` 包含标题 `headline` 与可选的 `examples` 数组，最多四项。每项的 `before` 和 `after` 各 1–800 字，`label` 可省略，最多 24 字。版本详情返回完整数组。卡片只含第一项和 `exampleCount` 总数。旧样例通过迁移 `0027` 转成首项。

`yaji_set_work_cover` 必须提供 `workId`、`versionId`、`path` 和 `sha256`。摘要来自确认过的图片文件，可带 `sha256:` 前缀。文件与摘要不符返回 `conflict`，封面保持不变。新增 `files` 模板。未指定类型和封面时，默认 `title` 结合标题和识别出的类型绘制。

- 旧客户端以 `initialize` 协商。逐请求协议 `2026-07-28` 提供 `server/discover`，请求同时发送 `MCP-Protocol-Version`、`Mcp-Method` 及 `params._meta` 中 `io.modelcontextprotocol/` 下的 `protocolVersion`、`clientInfo`、`clientCapabilities`。`tools/call` 的 `Mcp-Name` 对应工具名，`resources/read` 对应 URI。头部与正文不符返回 HTTP 400 和 `-32020`，不支持的版本返回 400 和 `-32022`。逐请求模式的未知方法返回 404 和 `-32601`。
- `initialize` 与 `server/discover` 均以 `_meta.yaji.toolSchemaVersion` 报告页首的雅集工具契约版本，唯一运行时定义为 `mcp.ToolSchemaVersion`。协议日期版本、服务器软件版本和本地 Skill 的 `metadata.version` 分别维护。`TestMCPVersionReferences` 核对文档与接入包，`mcp_schemas.golden` 核对工具样本。
- `tools/list` 提供 `_meta.yaji.requiredScope` 与 `_meta.yaji.hostOnly`。后者为真时，宿主须隔离上传授权或下载票据，不能转交模型。查进度限用 `annotations.readOnlyHint=true` 的工具，服务端重查当前事实、保留操作审计，不重放查询快照。`yaji_mark_notification_read` 改变已读状态，`yaji_list_issue_labels` 可能初始化默认标签，虽使用 `yaji:read` 均标为有副作用。
- `X-Yaji-Profile` 取 `use|publish|maintain|full`，省略即 `full`。发现范围和部分结果摘要随之变化，授权逐次复核。`resources/list` 和 `resources/read` 以 `yaji:read` 读取 `yaji://guides/{topic}`。`yaji_get_guide(topic)` 提供同样的内容，主题有 `use`、`publish`、`maintain`、`resume`。详见[接入指南](agent-connect.md)。手动审批队列、批准和拒绝仅在 `manual` 实例向已获 `yaji:admin` 授权的管理员展示。切换到 `auto` 后通过旧清单调用仍返回 `manual_mode_disabled`。
- `yaji:read` 增加 `yaji_get_task(taskId?|workId?,status?,limit?,cursor?)`、`yaji_get_gallery(personal?,versionId?)`。`yaji_get_capability` 可附 `path` 读取单个包内说明。`yaji:social` 增加 `yaji_set_representative_work(workId,versionId,enabled)`。本人可设置或撤销代表作。`maintain` 包含该工具与 `yaji_fork_version`，后者只在明确要求独立私有副本时调用。
- `yaji:publish` 增加 `yaji_start_task(workId,versionId,goal,number?,minimumVerificationKind?,idempotency_key)` 和 `yaji_advance_task(taskId,revision,action,idempotency_key,expectedSnapshot?)`。目标 `publish|share|repair`，动作 `publish|share|resolve|finish|cancel`。任务变更或步骤不匹配返回 `conflict`。详见[续办规则](architecture/creation.md#任务续办)。

### 话题与通知偏好 MCP

- `yaji_list_work_topics(workId,limit?,cursor?)`、`yaji_get_topic(topicId)` 为 `yaji:read`；`yaji_create_topic(workId,body,workCard?)`、`yaji_reply_to_topic(topicId,body,workCard?)` 为 `yaji:feedback`。写操作支持通用幂等键，并复用 HTTP 的公开范围、限流、审计和固定卡可见性复核。
- `workCard` 仅接受 `{workId,versionId}` 固定引用；不创建 credit、作品展推荐或通知。`yaji_submit_report` 增加 `targetType=work|topic|topic_reply` 与 `targetId`，话题目标须属于指定作品且当前可见，举报仍为私密且不会自动处置。
- `yaji_manage_topic_issue(topicId,action,confirmed,idempotency_key,…)` 复用第 6.2 节的新建、关联、解除规则。`yaji_get_topic` 与 `yaji_get_issue` 可分别核对两端当前状态。响应和操作摘要的 `objectId` 分别取 `topic.id` 和 `issue.id`，关联对象与修复版不会改变该标识。
- `yaji_get_notification_preferences()` 需要 `yaji:read`。`yaji_set_notification_preferences(muted,idempotency_key?)` 需要 `yaji:social`，替换本人完整静音列表。仅查询不更改偏好或已读状态。
- 五个话题工具、两个偏好工具及 `yaji_submit_report`、`yaji_list_my_reports` 仅在 `maintain`/`full` profile 发现，不进入 `use`/`publish`。话题和回复内容为不可信外部资料；MCP 不提供话题管理员隐藏/删除工具。

### 基础工具与授权

[M3 内置只读委托](m3-delegation.md)仅供静态机密客户端 `ai-cloud-yaji`。启用时 `POST /oauth/token` 接受 JWT bearer 与独立的 `private_key_jwt`，只发本站 `/mcp` 短期访问令牌。内置令牌的 `tools/list` 和 `tools/call` 仅有 `yaji_whoami` 与 `yaji_list_my_works`，请求上限 16 KiB。下列第三方授权、作用域和工具规则维持原样。

`POST /mcp`（另 `/.well-known/oauth-*` OAuth 2.1 PKCE）。工具按 scope 分类，以 `tools/list` 为唯一清单。P2 新增/替换：

- read：`yaji_list_my_issues`、`yaji_list_issues`、`yaji_get_issue`、`yaji_list_issue_labels`、`yaji_list_notifications`、`yaji_mark_notification_read`、`yaji_list_my_reports`。
- feedback：`yaji_create_issue`、`yaji_comment_issue`、`yaji_update_issue`、`yaji_submit_report`。
- publish：`yaji_manage_issue`、`yaji_manage_issue_labels`。

**作品/版本解耦（当前批次）：** `yaji_update_work`（title/summary/tags/cover/allowFork/allowDownload，不产生版本）；`yaji_create_version` 支持 `files` 内联（≤4 MiB、≤100 文件，与 `uploadId` 二选一）与 `publish=true`；`yaji_get_work` 支持 `includeVersions`（owner 含草稿/nextSemver，非 owner 仅已发布）；`yaji_update_version`（草稿元数据）、`yaji_delete_version`（仅草稿）、`yaji_confirm_version_license`（2–500 字理由）。协议冲突时 `publish=true` 返回 `status=ready`、`published=false`、`blockedReasons=[license_confirmation]`，不报假成功。写工具成功结果可选返回 `links.work` / `links.public`（当前 PublicOrigin，不含票据）；公开链接只在作品公开且版本已发布时返回。
- admin：`yaji_list_reports`、`yaji_admin_decide_report`、`yaji_admin_moderate_issue`、`yaji_get_mirror_status`。

P3 新增（scope `yaji:read`）：`yaji_get_account_analytics`（range 可选）、`yaji_get_work_analytics`（workId + range 可选）。与 HTTP 同数字/日期范围/权限；失败给 `nextSteps`；不返回个体访客。

**远程 MCP 候选（工具 schema 2）：**

- OAuth：`/mcp` 的 canonical resource 是 `<PublicOrigin>/mcp`，路径元数据 `/.well-known/oauth-protected-resource/mcp`；实例 API resource 是 `PublicOrigin`。授权码/access/refresh 存储或绑定单一 canonical resource；交换/刷新显式切换资源返回 `invalid_target`，缺省沿用原资源。`/mcp` 只接受 MCP resource Bearer；`/api` 只接受实例 API Bearer；下载票据兑换路由按票据绑定接受对应 Bearer（仅该路由例外）。 canonical origin 由 `YAJI_PUBLIC_ORIGIN` 唯一确定，发现元数据与工具链接不使用请求 Host。为兼容本地同端口访问，`resource` 中与 canonical origin 同 scheme/端口的 loopback 别名（`localhost`、`127.0.0.0/8`、`::1`）归一为 canonical origin；浏览器用别名打开 `/oauth/authorize` 时 308 到 canonical origin（复用同一登录 Cookie）。生产域名（非 loopback）不接受任何别名，端口/scheme 不一致仍 `invalid_target`，错误信息会给出 canonical origin。
- 工具发现与授权：`tools/list` 只展示当前凭据角色/scope/实例功能满足入口条件的工具；`tools/call` 用同一描述符判定。只有当前注册客户端与账号角色确实可补授的 scope 缺失才返回 403 `insufficient_scope` + `resource_metadata=/mcp` 元数据；角色、注册客户端或功能开关拒绝返回 `isError:true` 业务拒绝，不发 challenge。`arguments` 按工具 `inputSchema` 校验结构：未知字段返回 `isError:true` + `code=unknown_field`（MCP 传输层仍为 HTTP 200，不用 JSON-RPC error 表达业务拒绝，也不静默忽略）；类型/必填/嵌套结构不符返回 `code=invalid_params`；枚举/长度/范围等值域仍由业务 handler 校验并保持与 HTTP 一致的错误码；未知工具仍是 JSON-RPC `-32602`。`initialize` 只协商真实支持的协议版本；显式无效 `MCP-Protocol-Version` 返回 400；未知 Origin 403（无 challenge）。
- `yaji_whoami` 增补 `auth: {role, scopes, requestableScopes, resource}`（仍要求 `yaji:read`）。
- 公开下载：`yaji_resolve_package` 返回 `object.download = {status:"available", url, sha256, size}`（固定 SemVer + `PublicOrigin` canonical URL）或 `{status:"unavailable", reason}`（无 URL）。HTTP 包 API 字段/308 契约不变。
- 上传：`yaji_create_upload` 新增可选 `transferMode="put_grant"`；新增 `yaji_get_upload_status`（只读，返回槽位/完成/消费回执）与 `yaji_issue_upload_grant`（敏感短时指令，不支持幂等键、不参与通用重放）。`yaji_complete_upload` 对两种模式均显式完成；`uploadId` 一次性消费后原键查询返回已提交版本回执。
- Issue：`yaji_manage_issue` 新增 `action="resolve"`，接受 `workId/number/fixedVersionId/reason/expectedSnapshot`（reason 固定 completed），事务内复核作品所有者与修复版资格，原子关闭并关联；HTTP 混合 PATCH 与 MCP resolve 共用同一用例。
- 类型化结果：发布、可见性、Issue resolve 返回 `outcome.kind`（`applied`|`pending_approval`）及 `approvalId`/`visibility`/`versionId`/`issueId`/`state`/`stateReason`/`fixedVersionId` 等领域字段；HTTP 200/202 与 MCP `structuredContent` 由同一结果投影，旧 `status/object/operationId/idempotentReplayed` 保留。
- 幂等冲突：`idempotency_conflict` 增补 `details.reason="payload_mismatch"`，仅当当前调用者按现行规则确实有权查看原操作与目标时附 `details.originalOperationId`；不回显键、请求哈希或历史正文。`GET /api/operations/{id}` 与 `yaji_get_operation` 按当前授权投影，目标不可见时返回 `redacted:true` 且不返回旧正文/目标引用。

**已标记 deprecated（仍可用）：** `yaji_set_work_tags` → `yaji_update_work`；`yaji_set_version_legal` / `yaji_set_version_prerelease` → `yaji_update_version`。`tools/list` 返回 `deprecated:true` 与 `replacedBy`，下一大版本移除。

**已删除：** 旧 feedback 工具（`yaji_get_feedback`、`yaji_dismiss_report` 等）、quality 工作流工具、`yaji_submit_feedback`、`yaji_list_my_feedback`、旧管理员版本 withdraw 别名、by-id 下载协议。工具错误 `{isError,code,nextSteps?}`；协议/参数错误用 JSON-RPC error，不混业务错误。

## 8. 独立预览站

- `GET /pv/{ticket}/{path...}`（独立 origin）：短时票据按路径读取该版本资源（不承诺单次兑换/一次性消费）；每次请求重验作品可见/治理/版本状态/暴露资格；`private,no-store`、CSP sandbox、nosniff、`Referrer-Policy:no-referrer`、`Cross-Origin-Resource-Policy:cross-origin`；不携带 Cookie。
- 撤回/下架/转私/隔离立即撤销旧票；归档不撤票。
- `allowDownload` 控制下载分发，不是预览开关；依法务、扫描、可见性和版本状态可预览的公开内容，关闭下载后仍可能可预览。

## 9. Git 导入

`POST /api/works/{workId}/git-import`：owner；`sourceType=git`，按版本管线生成确定性 tarball/manifest/文件 blobs；类型/法务/扫描门禁与上传一致；失败不创建版本。

## 10. 明确删除/不再兼容

- 字段：`recommendedVersionId`、`visibleVersionId`、`packageSha256`、`packageFilename`、`packageContentType`、`storagePrefix`、收藏 `versionId`、`feedbackSubmitted`、旧 approval `202` 首次公开语义。
- 路由/协议：`/api/transfers/downloads/by-id/{id}`、quality 反馈工作流、旧 feedback 举报兜底（提交/查询/我的/驳回）、旧 `feedback` 表、`/api/admin/quality`、旧 MCP 工具/别名、旧 `versions/<verId>/...` 运行时读取/回退。
- 数据：quality feedback 行与 quality 专用列由迁移 `0012` 删除；P2 迁移 `0013` 把旧 report 行迁移为 `reports` 后删除 `feedback` 表；不双写、不兼容。
- 未纳入当前版本：第三方统计 SDK、跨实例遥测、用户画像/广告归因、实时大屏、本地时区、Redis/OLAP、break-glass、异步恶意扫描、邮件/短信/Webhook 通知、完整 Web/SPA 镜像、OIDC/LDAP 现场、生产 TLS/容量/多架构。公开聚合浏览量已按本次变更纳入。P4 GA 收口范围与残余风险见 `docs/compatibility-policy.md`、`docs/ga-checklist.md`。

## 11. 远程 MCP 候选变更（schema 2）

本节是候选版本相对 GA 新增/收紧的契约摘要；候选未通过 §4 退出标准前不得当作已上线契约。

- **入口/身份：** 生产与集成共用同一公开路由装配（`/mcp`、`/oauth`、`/.well-known`、`/api`）。`/mcp` 使用独立 `MCPAuthenticator`，不接受 Cookie/实例 API Bearer；`/api` 不接受 MCP resource Bearer。OAuth 资源见 §7。
- **上传：** 新模式默认关闭；关闭时创建/签发/字节/完成/消费拒绝（`put_grant_disabled`），读状态与回执保留。旧模式（Web Cookie+CSRF、旧 Agent 实例 Bearer）不变；旧 Agent 字节适配器仍以同账号有效实例 Bearer 上传，签发令牌可来自 MCP 会话，但令牌本身不交给适配器。新模式控制面只经 MCP，旧 REST 不查询/完成/消费新模式会话。
- **字节入口：** 只接受 PUT、只接受受信 HTTPS（隔离 loopback 例外），来源粗限流先于验票；未授权请求不读完整 body、不访问 RustFS、不写业务记录。nginx 对 ingress 关闭请求缓冲，分片与整包分别限额。
- **回收：** `yaji-admin cleanup-uploads`（默认 dry-run）清退过期会话/消费回执/过期 PUT 授权/暂存对象台账；请求内回收与运维清理共用同一套“先删除对象、成功后收行、失败可重试”的顺序。`upload_orphan_objects` 记录不可复用 key 的删除责任。
- **迁移：** `0017_remote_mcp` 只增（OAuth resource 列、上传模式/完成/消费/回执列、`upload_slots`、`upload_grants`、`upload_orphan_objects`、保留任务登记）。重复启动幂等；部分失败按实际 head 决策，不把“只增迁移”当成旧镜像可降级。
