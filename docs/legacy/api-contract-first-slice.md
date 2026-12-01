# 雅集第一批（pre-P1）契约存档

> **历史文档，不再有效、不再兼容。** 本文件保留 P1 之前的 API/字段/协议原文，仅用于追溯；当前契约见 [api-contract.md](../api-contract.md)。P1 已删除 `recommendedVersionId`/`visibleVersionId`/`packageSha256` 等旧字段、quality 工作流、by-id 下载协议与旧审批语义。

# 雅集首版 · 服务端契约（第一批交付）

**状态：** 实施契约，随代码演进。**修订：** 2026-12-01（P1 发布治理模型落地；§10 为 P1 规范性增量，与旧章节冲突以 §10 为准）。
本文件是 Web、MCP 与传输适配器共同遵守的最小契约。服务端实现是唯一业务事实来源；Web 按钮、MCP 工具与传输端点必须调用同一 Go 业务动作。未列出的演示能力不得假装成功。

## 0. 运行拓扑与配置

| 组件 | 本地默认 | 说明 |
|---|---|---|
| 主站/API | `http://127.0.0.1:8088` | 同时服务构建后的 SPA、HTTP API、OAuth、MCP |
| 独立预览站 | `http://localhost:8089` | 不同 host（Cookie 不共享）；只读取版本授权票据 |
| PostgreSQL | `127.0.0.1:55432/yaji` | 不用 Redis |
| RustFS S3 | `http://127.0.0.1:59000` | bucket `yaji`；私有桶，浏览器不直连 |

环境变量（`YAJI_` 前缀）：`ADDR`、`PREVIEW_ADDR`、`PREVIEW_BASE_URL`、`PUBLIC_ORIGIN`、`DATABASE_URL`、`S3_ENDPOINT`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`、`S3_BUCKET`、`S3_REGION`、`SESSION_SECRET`、`COOKIE_SECURE`、`INSTANCE_ID`、`MODE`（`intranet|public`）、`REGISTRATION_ENABLED`、`GIT_ALLOWED_HOSTS`（逗号分隔 host[:port]）、`GIT_ALLOW_FILE`（仅测试）、`LDAP_ENABLED`、`LDAP_URL`、`LDAP_CA_FILE`、`LDAP_BIND_DN`、`LDAP_BIND_PASSWORD`、`LDAP_BASE_DN`、`LDAP_USER_FILTER`、`LDAP_STABLE_ID_ATTR`、`LDAP_GROUP_BASE_DN`、`LDAP_GROUP_FILTER`、`LDAP_INSTANCE_ID`、`PREVIEW_ENABLED`、`WEB_DIST`、`DEV_SEED`、`PUBLISH_REVIEW`（`auto|manual`）、`ADMIN_TAKEDOWN_APPROVAL`（`off|on`）、`TAKEDOWN_PUBLIC_STATUS`（`410|404`）。所有秘密只从环境或本地 `.env`（不提交）读取。

首次启动自动执行迁移；`cmd/yaji-seed` 幂等写入开发样例（仅 `DEV_SEED=true` 或显式调用）。生产不自动写样例账号。

## 1. 通用约定

- JSON 字段使用 camelCase；时间为 RFC3339 UTC；ID 为 `usr_`、`wk_`、`ver_`、`fb_`、`op_`、`aud_`、`apr_`、`up_` 等前缀加随机串。
- 错误统一：`{"error":{"code":"...","message":"中文可读说明","details":{},"operationId":"op_..."}}`。
  HTTP 状态：`400 invalid`、`401 unauthorized`、`403 forbidden`、`404 not_found`、`409 conflict`/`idempotency_conflict`/`stale`、`415 unsupported`、`429 rate_limited`、`202 approval_required`、`500 internal`。
- 会话 Cookie：`yaji_session`（HttpOnly、SameSite=Lax、Path=/），CSRF Cookie：`yaji_csrf`（可读）。Cookie 认证的写请求必须带 `X-CSRF-Token` 且等于 CSRF Cookie。Bearer 认证（Agent）不需要 CSRF。
- 业务写请求可带 `Idempotency-Key`（MCP 用 `idempotency_key`，8–128 字符）。同主体、同入口、同键、同请求体：重放原结果和 `operationId`（HTTP `Idempotent-Replayed: true`，MCP 成功结果 `idempotentReplayed: true`）；不同请求体 `409 idempotency_conflict`。业务 SQL、审计、操作记录、最终响应在同一事务提交，响应在提交后才发送；处理中 `409 processing`。收到 `retry_same_key` 或掉线时必须保留原参数和原键。未提交的事务可安全补做；升级前遗留的不完整记录不能靠租约证明未提交，超时返回 `409 outcome_unknown`（有记录时附 `originalOperationId`），需核对操作和审计，不自动重建。上传字节 PUT 每次重验授权和摘要，不以通用响应缓存替代授权。
- 所有写响应尽量包含 `operationId`；`GET /api/operations/{id}` 可续办。
- 审计：成功动作 `result=success`；无权限 `denied`；失败 `failed`；重放不新增成功审计。审计不保存密码、Cookie、Bearer、上传 token、私有仓库 URL 或完整文件内容。无权限时不得泄露私有对象是否存在：统一 `404 not_found` 或 `403` 但不含对象细节。

## 2. 身份与会话

### 2.1 用户对象

```json
{"id":"usr_...","username":"linjian","displayName":"林见","role":"member","status":"active","createdAt":"2026-11-29T10:00:00Z"}
```

`role` 仅 `member|admin`。`status` 仅 `active|disabled`。LDAP 登录与账号绑定已接入（见 [LDAP 文档](ldap.md)）：身份按「目录实例标识 + 稳定条目 ID」识别，不按用户名/邮箱/DN 合并。OIDC 仍保留 `501` 端点；不得用演示身份切换代替。

### 2.2 端点

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/register` | `{username,displayName,password}`；用户名 `[a-zA-Z0-9_.-]{3,32}`，显示名 1–40，密码 10–200。返回 `{user,csrfToken}` 并设置 Cookie。注册关闭时 `403 registration_disabled`。 |
| POST | `/api/auth/login` | `{username,password}`。失败统一 `401 invalid_credentials`，不区分账号是否存在。禁用账号 `403 account_disabled`。设置会话与 CSRF。 |
| POST | `/api/auth/logout` | 撤销当前会话并清 Cookie。 |
| GET | `/api/auth/session` | `{user|null,csrfToken|null,instance:{id,mode,registrationEnabled,ldapEnabled,oidcEnabled,previewEnabled}}`。 |
| GET | `/api/me` | 登录用户 + 自己的统计。 |
| POST | `/api/me/password` | `{currentPassword,newPassword}`；成功后撤销其他会话。 |
| GET | `/api/me/identities` | 返回本地与已绑定 LDAP 身份摘要；未配置的 OIDC 标记 `available:false`。 |
| POST | `/api/auth/ldap` | `{username,password}`；LDAP/LDAPS 目录登录。首次准入登录创建普通成员账号；未配置返回 `503 ldap_not_configured`，目录不可达 `503 ldap_unavailable`，证书失败 `503 ldap_tls_failed`。 |
| GET | `/api/auth/ldap` | `{enabled,provider:"ldap"}`；不返回目录地址/BaseDN。 |
| POST | `/api/me/identities/ldap/bind` | 已登录 Cookie 会话 + CSRF：`{username,password}`，验证并绑定到当前账号；同一目录身份不能绑定两个账号。 |

密码使用 Argon2id，服务端只存哈希。会话令牌只存 SHA-256。禁用账号立即撤销会话、委托、OAuth 令牌。

## 3. 作品、版本与发现

### 3.1 对象

> **P1 变更：** 下列 WorkCard/VersionView 为第一批旧契约，P1 起由 §10.2/§10.3 取代；`recommendedVersionId`/`visibleVersionId` 已删除。

`WorkCard`（发现流；不执行脚本，不返回文件正文/私有来源）：

```json
{"id":"wk_...","title":"周报速写","kind":"skill","summary":"...","owner":{"id":"usr_...","displayName":"林见"},
 "visibility":"public","allowFork":true,"featured":true,"recommendedVersionId":"ver_...",
 "visibleVersionId":"ver_...","tags":["工作效率"],"cover":"notes","environment":"client","network":"本地工作区",
 "publishedAt":"...","likes":128,"liked":false,"bookmarked":false,"archived":false,"previewAvailable":false,
 "forkedFrom":{"workId":"wk_...","versionId":"ver_...","title":"周报速写","author":"林见"},
 "capabilities":{"canFork":true,"canEdit":false,"canPublish":false}}
```

`VersionView`：

```json
{"id":"ver_...","workId":"wk_...","semver":"v1.2.0","notes":"...","status":"published",
 "digest":"sha256:...","packageSha256":"sha256:...","formatCheck":"passed",
 "createdAt":"...","publishedAt":"...",
 "source":{"type":"upload","label":"本地上传","commit":null,"urlVisibleToOwner":"https://..."},
 "preview":{"kind":"web","entryPath":"weekly-notes/SKILL.md","url":"http://localhost:8089/pv/<ticket>/weekly-notes/SKILL.md"} ,
 "files":[{"path":"weekly-notes/SKILL.md","size":123,"sha256":"sha256:...","contentType":"text/markdown","text":"..."}],
 "requirements":["..."],"dependencies":[{"kind":"yaji","instance":"yaji-local","namespace":"...","name":"...","version":"..."}],
 "yajiManifest":{},"evidence":[],"taskSpec":null}
```

规则：
- `status`: `draft|validating|ready|published|withdrawn`。第一批外部 API 可产生 `ready`（校验通过待发布）、`published`、`withdrawn`；`draft` 用于上传中/校验失败保留。
- 同一作品内 `semver` 唯一，发布后不可覆盖；发布新内容必须新版本。撤回只改状态，不是回退。
- `digest` 是规范化文件清单摘要：`sha256("{\"files\":[{\"path\",\"sha256\",\"size\"}...按 path 排序]}")`；`packageSha256` 是上传原始字节摘要。二者都展示用于核对，不是安全背书。
- `source.url` 只有所有者/管理员可见；公开视图显示 `label` 与 `commit`，不含私有仓库地址或凭据。
- 作品展示名、推荐指针、可见性、允许 Fork、精选、标签是可变的，不属于版本身份。

### 3.2 端点

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/works` | 公开 | 查询 `q,kind,tags(逗号),environment,sort=latest|popular|featured,cursor,limit(1..50),view=public|saved|following`。只返回可读且推荐版本有效公开的作品；`view=saved` 需登录，按收藏版本是否仍可读；`view=following` 需登录，只返回当前用户已关注作者的公开作品并按最新排序。游标不透明，默认 24。 |
| GET | `/api/works/{workId}?version={semver或id}` | 按可见性 | 固定版本语义：显式 `version` 不存在/格式错时 `404 version_not_found`，**绝不回退**到推荐版。未传时用推荐版；推荐为空则返回作品与空 `visibleVersionId`，不猜。 |
| POST | `/api/works` | 登录 | 创建私有作品：`{title,kind,summary,tags,allowFork}`；返回 WorkCard。默认私有、禁止 Fork、无推荐版。 |
| PATCH | `/api/works/{workId}` | 所有者 | 可改 `summary,tags,allowFork,recommendedVersionId`。`visibility` 单独：`PATCH {visibility:"public"}` 首次公开 → `202 approval_required` + `approvalId`；已获批准后才改。转私立即生效。允许 Fork 只在公开时允许设置。 |
| GET | `/api/works/{workId}/versions` | 按可见性 | 版本摘要列表，不含正文。 |
| POST | `/api/works/{workId}/versions` | 所有者/发布委托 | multipart：`semver,notes,artifact`（或 `uploadId`）、`previewEntry?`、`dependencies?`(JSON)、`requirements?`(JSON)、`taskSpec?`(JSON)。同步校验；成功返回 `ready` 版本。格式失败返回 `400 invalid_artifact` 与具体位置。 |
| POST | `/api/works/{workId}/versions/{versionId}/publish` | 所有者/发布委托 | 将 `ready` 版本发布，设置推荐指针（若为空）；同版本重复发布返回原结果。作品私有也可发布（仅自己可见）。 |
| POST | `/api/works/{workId}/versions/{versionId}/withdraw` | 所有者/管理委托 | `{reason}` 必填 2–400。只会撤回指定版；若为推荐版则推荐置空，不回退；已撤回重复调用返回原状态，不写成功审计。 |
| POST | `/api/works/{workId}/archive` | 所有者 | 软归档作品：从发现、用户空间、关注流隐藏，撤销预览/下载票据并取消待审批公开申请；版本、点赞、收藏和审计保留。 |
| POST | `/api/works/{workId}/unarchive` | 所有者 | 恢复归档作品；恢复后的可见性沿用原值，不恢复已取消的审批。 |
| DELETE | `/api/works/{workId}` | 所有者 | 永久删除作品：数据库级联清理版本、收藏、点赞、反馈、票据和审批；对象存储文件尽力清理，无法恢复。 |
| POST | `/api/works/{workId}/versions/{versionId}/fork` | 登录 | 仅公开 + `allowFork` + 已发布未撤回。创建独立私有作品（只复制该版文件/说明/封面/依赖/许可/来源声明，不复制历史/点赞收藏/验证/权限），返回新 WorkCard。 |
| POST | `/api/works/{workId}/likes` | 登录 | 切换点赞；唯一关系去重，返回 `{liked,count}`。 |
| PUT | `/api/works/{workId}/bookmark` | 登录 | `{versionId}` 收藏固定版（可已撤回，保留提示）；`DELETE` 取消。 |
| GET | `/api/works/{workId}/versions/{versionId}/files` | 按可见性 | 文件清单。 |
| GET | `/api/works/{workId}/versions/{versionId}/file?path=...` | 按可见性 | 只读文本内容（≤256KiB，text/* 或已知文本扩展），不执行；二进制 `415`。 |
| POST | `/api/works/{workId}/versions/{versionId}/download-ticket` | 按可见性 | 返回 `{url,sha256,size,expiresAt}`；下载原始包，绑定签发凭证与可见性；退出/转私/撤回后旧票据立即失效。 |
| POST | `/api/works/{workId}/versions/{versionId}/preview-ticket` | 按可见性 | 返回 `{url,expiresAt}`，`url` 指向独立预览站；票据绑定签发会话/访问令牌与可见性。发现流不申请。 |
| POST | `/api/works/{workId}/versions/{versionId}/evidence` | 所有者/发布委托 | 记录真实执行结果：`{harness,harnessVersion?,environment?,task,outcome:"passed"|"failed",method?}`；仅已发布版本；`VersionView.evidence` 可读。 |
| GET | `/api/me/works` | 登录 | 自己维护的作品（含私有）。 |
| GET | `/api/me/bookmarks` | 登录 | 收藏版及当前可读状态。 |
| GET | `/api/me/following` | 登录 | 当前用户正在关注的活跃用户，按关注时间倒序；返回 `{items:[{id,username,displayName,role,followedAt}]}`，最多 200 人，用于关注页横向头像列表。 |
| GET | `/api/users/{userId}` | 公开 | 用户空间公开资料：身份、加入时间、followers、following、publicWorks、followedByMe、isSelf。停用用户按 404 处理。 |
| GET | `/api/users/{userId}/works?cursor=&limit=` | 公开 | 作者全部公开、推荐版本有效的作品；按发布时间倒序，offset cursor 分页。 |
| POST | `/api/users/{userId}/follow` | 登录 | 关注用户；幂等，返回 `{followed:true,followers}`；不能关注自己，停用用户 404。 |
| DELETE | `/api/users/{userId}/follow` | 登录 | 取消关注；幂等，返回 `{followed:false,followers}`。 |


用户空间资料响应：

```json
{
  "id":"usr_...","username":"linjian","displayName":"林见","role":"member","status":"active",
  "createdAt":"...","followers":3,"following":1,"publicWorks":6,"followedByMe":true,"isSelf":false
}
```

关注/取关只改变关注关系和 followers 计数；作品卡仍由同一 WorkCard 构造器返回，私密作品、草稿和撤回推荐版不会进入用户空间或关注流。

文件清单里的 `text` 只对详情页填充，列表和发现流不返回正文。目录中的 HTML/代码只读显示，不执行。

### 3.3 上传与传输

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/transfers/uploads` | Bearer 或 Cookie（发布权限）：`{filename,size,sha256}`。返回 `{uploadId,url,method:"PUT",headers,expiresAt}`，`url` 为同源绝对或相对路径。 |
| PUT | `/api/transfers/uploads/{uploadId}?token=...` | 原始字节直传，最大 10MiB。校验大小与摘要；过期/已用/摘要不符拒绝。完成后状态 `uploaded`。 |
| GET | `/api/transfers/uploads/{uploadId}` | 返回 `{status,sha256,size,expiresAt}`；ID 本身不授权，需同一主体/令牌。 |
| GET | `/api/transfers/downloads/{token}` | 下载原始包；绑定版本、可见性、签发会话/令牌与主体，短时有效；每次重新校验。响应保留原始文件名与内容类型（单 HTML 为 `.html`/`text/html`，生成 ZIP 为 `.zip`/`application/zip`）。 |

**Agent 文件通道**（Web 端点保持兼容）：

- 下载：`yaji_create_download_ticket(workId, versionId)` 返回无凭据的 `{downloadId, versionId, url, sha256, size, expiresAt}`。字节端点 `GET /api/transfers/downloads/by-id/{downloadId}` 要求 OAuth Bearer + `yaji:read`。即使是公开包，也不得对这个端点匿名取件。
- 上传：`yaji_create_upload` 返回无查询票据的 `{uploadId, url, method, expiresAt, transportAuth}`。用 OAuth Bearer + `yaji:publish` 向返回的同源路径 `PUT` 原始字节，校验限量及 SHA-256；然后 `yaji_create_version(uploadId)` → `yaji_publish_version`。在未被消费且仍有效时，同字节重试 PUT 不重复写成功审计。
- 两者都要求传输端与 MCP 签发主体为同一个雅集账号，且两端 OAuth 授权有效。可由受信字节适配器单独获同主体授权，不需要读取客户端凭据库。任务 ID/无凭据 URL 不授权；过期、签发授权撤销、下载目标不再可读均拒绝。上传任务被撤销后也不能用来创建版本。
- 旧下载/预览 URL 与 Web 上传票据仅留在既有 HTTP 路径，不能成为 Agent 的后备通道。文件型版本 MCP 详情仅返回文件清单，Prompt 文本例外；MCP 不签发预览凭据。

## 4. 反馈、修复与治理

Feedback 对象：

```json
{"id":"fb_...","kind":"quality","work":{"id":"wk_...","title":"周报速写"},"versionId":"ver_...",
 "reporter":{"id":"usr_...","displayName":"明镜"},"assignee":{"id":"usr_...","displayName":"林见"},
 "title":"...","expected":"...","actual":"...","environment":"...",
 "status":"open|tracking|resolved|dismissed","resolution":{"explanation":"...","fixedVersionId":"ver_...","fixedVersion":"v1.2.1","at":"..."},
 "createdAt":"...","updatedAt":"...","canReply":false}
```

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/works/{workId}/feedback` | 登录：`{versionId,kind:"quality"|"report",title,expected,actual,environment?}`。quality 的 `expected` 必填；report 可省略（治理语义不同）。quality 归维护者；report 归治理。返回对象；提交者可见自己的状态。 |
| GET | `/api/feedback/{id}` | 提交者、作品维护者（quality）、管理员（report）或管理员对公开作品 quality 可读；其他 `404`。 |
| GET | `/api/me/feedback` | 我提交的反馈/举报，含回复与修复版。 |
| GET | `/api/me/feedback/todo` | 我维护作品的 quality 队列。 |
| POST | `/api/feedback/{id}/track` | 维护者：`open→tracking`。 |
| POST | `/api/feedback/{id}/resolve` | 维护者：`tracking→resolved`，`{explanation(1..400),fixedVersionId?}`。修复版必须是同作品、已发布、未撤回、发布时间晚于被反馈版本；否则 `409 invalid_fixed_version`。仅关联不等于验证通过。 |
| POST | `/api/feedback/{id}/dismiss` | 管理员处理 report：`{internalReason(1..400)}`；内部理由不进入公开回复。标记处置不自动撤回。 |
| GET | `/api/admin/reports` | 管理员：举报队列（不泄露私有全文）。 |

## 5. 审批、管理、审计

高风险动作：作品首次公开（`visibility: public`）、管理员撤回公开作品的推荐版（第一批实现）。没有可信审批结果时返回 `202`，不改变状态。审批绑定对象、修订、操作者、动作和有效期；提交执行时重新检查授权、目标修订和过期；同一审批只能消费一次；发起人不能自批。作者把作品保持/设回私有、作品修订变化或重新申请时，旧 pending 审批置 `cancelled`/`superseded`，绝不复用；已取消审批不能执行。

```json
{"id":"apr_...","action":"work.publish","requester":{"id":"usr_..."},"targetId":"wk_...",
 "payload":{},"status":"pending|approved|denied|expired|consumed|cancelled","expiresAt":"...","createdAt":"..."}
```

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/approvals?status=pending` | 管理员；发起人只看到自己相关？第一批：管理员队列 + 发起人可按 ID 查询自己的。 |
| GET | `/api/approvals/{id}` | 发起人或管理员。 |
| POST | `/api/approvals/{id}/approve` | 管理员且不是发起人；`{reason}`；执行被绑定的动作并置 `consumed`，返回动作结果。 |
| POST | `/api/approvals/{id}/deny` | 管理员且不是发起人；`{reason}`。 |

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/overview` | 管理员：待处理举报、质量、失败作业（第一批真实计数；作业可为 0）、活跃成员。 |
| GET | `/api/admin/works` | 管理员：仅公开作品列表。 |
| POST | `/api/admin/works/{workId}/feature` | `{featured:boolean,reason}`；只能对公开且有已发布推荐版的作品设为精选。 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/withdraw` | `{reason}`；管理员撤回公开版；若为推荐版置空不回退；写审计。 |
| GET | `/api/admin/members` | 管理员：成员摘要（不含秘密）。 |
| POST | `/api/admin/members/{userId}/disable` / `enable` | `{reason}`；禁止停用最后一名应急管理员；禁用撤销会话、OAuth 令牌与委托。 |
| GET | `/api/audit?q=&limit=50` | 管理员：按 op/actor/action/target 查；不含秘密。 |
| GET | `/api/operations/{id}` | 审计参与者可读自己的操作或管理员。 |
| GET | `/api/jobs` | 管理员：第一批 Git 导入为同步，返回最近作业记录；无 worker 时不显示假进度。 |

## 6. 官方 MCP（Streamable HTTP）

- 端点：`POST /mcp`，JSON-RPC 2.0；支持 `initialize`、`notifications/initialized`（202）、`tools/list`、`tools/call`、`ping`。无状态实现，不要求 `Mcp-Session-Id`；未知方法 `-32601`。
- 认证：`Authorization: Bearer <access_token>`；缺失/过期返回 `401` 且 `WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource"`。scope 不足 `403`。
- 发现：`GET /.well-known/oauth-authorization-server`、`GET /.well-known/oauth-protected-resource`。
- OAuth 2.1 授权码 + PKCE（S256）：
  - `POST /oauth/register`（动态注册公开客户端，`token_endpoint_auth_method:"none"`，只接受 https/localhost 回调）。
  - `GET /oauth/authorize` 渲染登录/授权页；`POST /oauth/authorize` 登录并同意/拒绝；必须校验 `client_id`、精确 `redirect_uri`、`state`、`code_challenge`。
  - `POST /oauth/token`（`application/x-www-form-urlencoded`）：code 兑换或 refresh；一次性 code；PKCE 校验；token 有效期 access 1 小时、refresh 30 天；只存哈希。
  - `POST /oauth/revoke`；`POST /oauth/introspect` 可留空。
  - scope：`yaji:read`、`yaji:social`、`yaji:feedback`、`yaji:publish`、`yaji:admin`。默认授予该用户可用且被同意的前四项；`yaji:admin` 仅管理员且明确请求/同意时授予。禁用账号立即失效。
- 工具（`tools/list` 的 `inputSchema` 用对象 schema；工具结果 `content:[{type:"text",text:"<JSON>"}]` 并同时给结构化 `structuredContent`）：
  - 读/接手：`yaji_whoami`、`yaji_search_works`、`yaji_get_work`、`yaji_get_version`、`yaji_list_versions`、`yaji_get_operation`、`yaji_list_my_feedback`、`yaji_get_feedback`、`yaji_list_my_works`、`yaji_get_approval`、`yaji_list_feedback_todo`。
  - 社交/使用：`yaji_like_work`、`yaji_bookmark_version`、`yaji_fork_version`、`yaji_create_download_ticket`。
  - 反馈：`yaji_submit_feedback`、`yaji_track_feedback`、`yaji_resolve_feedback`（维护者）。
  - 发布/修复：`yaji_create_work`、`yaji_set_work_tags`、`yaji_set_work_visibility`、`yaji_create_upload`、`yaji_create_version`、`yaji_publish_version`、`yaji_withdraw_version`、`yaji_import_git_version`、`yaji_record_version_evidence`。
  - 治理：`yaji_list_pending_approvals`、`yaji_approve_action`、`yaji_deny_action`、`yaji_admin_withdraw_version`、`yaji_list_reports`、`yaji_dismiss_report`、`yaji_search_audit`。
  - 每个工具接受可选 `idempotency_key`；返回对象 ID、状态与 `nextSteps`（人可读数组），失败返回 `isError:true` 和结构化 `{code,message,details}`，说明可采取的下一步。工具不返回令牌、Cookie、带授权票据的 URL、私有仓库地址或文件包正文。
- 工具结果从不把「查询到」「已获取」「已发布」「已验证」混为一谈；下载票据返回摘要，客户端自行核对实际字节。

## 7. 独立预览站

- 地址：`YAJI_PREVIEW_BASE_URL`，默认 `http://localhost:8089`（与主站不同 host）。路由前缀 `/pv/{ticket}/{...path}`；票据为随机 32 字节，只存哈希，绑定版本、查看者（私有）、签发时的 session 或 access token、签发时可见性和 10 分钟有效期，可撤销。私有票据每次请求都校验绑定的会话/令牌仍有效、未撤销、未过期且同用户；作品转私时批量撤销该作品全部旧票据，重新公开也不复活。
- 每次请求：票据有效 → 版本 `published` → 作品当前可见性/所有权/账号状态 → 文件在清单内 → 从 RustFS 读取。撤回/转私/禁用后立即失效；旧窗口已加载内容不追回。
- 响应头：`Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src <preview-origin> 'unsafe-inline'; style-src <preview-origin> 'unsafe-inline'; img-src <preview-origin> data:; font-src <preview-origin>; connect-src <preview-origin>; base-uri 'none'; form-action 'none'; object-src 'none'; frame-ancestors <public-origin>`；`X-Content-Type-Options:nosniff`、`Referrer-Policy:no-referrer`、`Cache-Control:no-store`、`Cross-Origin-Resource-Policy:cross-origin`、`Access-Control-Allow-Origin:*`（只用于静态资源，不带凭据）。不含任何 Cookie。
- 主站 iframe：`sandbox="allow-scripts"`（无 `allow-same-origin`）、`referrerpolicy="no-referrer"`。发现流只显示封面，不申请预览票据。
- 目录/文件预览只通过主站只读接口，不执行作品脚本。紧急关闭 `YAJI_PREVIEW_ENABLED=false` 时全部 404。

## 8. Git 导入

- `POST /api/works/{workId}/git-import`（所有者/发布委托）`{url,ref,subdir?,semver,notes,previewEntry?}`。只允许管理员配置的 host[:port]：带端口条目精确匹配，无端口条目只允许 https 443/http 80；必须 https（`GIT_ALLOW_FILE=true` 仅测试允许 `file://`）；拒绝 URL 中用户名/密码、查询串、片段、非 Git 主机。Git 子进程设置 `http.followRedirects=false`，不把入口字符串校验当成重定向后的出站隔离；`AllowInsecure` 只放开 http scheme，不关闭 HTTPS TLS 校验。用服务端 `git` 拉取到临时目录，`GIT_TERMINAL_PROMPT=0`、无 hooks、无 submodule、跳过 LFS；解析实际 commit。只保存 subdir 快照，不保存仓库历史；公开来源只显示 `Git 导入` 与 commit，私有 URL 仅所有者/管理员可见。导入不是发布；生成 `ready` 版本，需显式 publish。上游不可达时只影响该导入。
- 第一批以本地上传 + 可验证的 Git HTTP 服务为本地测试。真实内网 Gitea 未接入时在验收记录中单列，不得标为通过。

## 9. 开发样例与测试约定

- `cmd/yaji-seed` 幂等写入（可用 `YAJI_DEV_PASSWORD`，默认仅开发 `yaji-dev-only`）：
  - `linjian`（维护者，member）、`mingjing`（member）、`admin`（admin，应急管理员）。
  - 16 个作品覆盖 P1 状态：`weekly-notes`（Skill；v1.1.0/v1.2.0 正式 + v1.3.0-rc.1 预发布；MIT LICENSE 自动发现）、`ridge`（单 HTML，v1.2.0/v1.3.0）、`trail-spa`（简单静态站）、`city-index`（doc/collection 多文档无单一主文件）、`title-helper`（prompt）、`knowledge`（MCP 描述）、`palette-lab`（插件）、`mixed-files`（bundle 文件包）、`cheng-shi-man-bu`（中文标题拼音 slug 样例）、`legal-mit`（MIT 自动发现）、`legal-conflict`（清单 MIT 与 LICENSE Apache-2.0 冲突，作者手动选择 Apache-2.0）、`archived-sample`（归档只读）、`takedown-sample`（下架+申诉）、`beta-only`（仅预发布，default 为空）、`no-version`（全部撤回，暂无可用版本）、`private-notes`（私有，拒绝访问测试）。
  - 作品级收藏、点赞、关注与一条 mingjing 对 weekly-notes v1.2.0 的 open quality 反馈。
  - 每个版本都有真实确定性 tarball、manifest、`dist_sha256`/`manifest_sha256` 与 content-addressed blobs；单 HTML 与静态站均只用包内资源。
- `go test ./...` 覆盖摘要、ZIP 安全、格式校验、权限/幂等/撤回/Fork/预览票据单元与集成测试。集成测试需 `YAJI_TEST_DATABASE_URL`/`YAJI_TEST_S3_ENDPOINT`，无环境时单列跳过，不冒充通过。
- `scripts/smoke.sh`（或 Go smoke 命令）对运行中的真实实例走 HTTP + MCP：注册/登录 → 发现 → 固定版摘要 → 反馈 → 本地上传修复 → 发布 → 关联修复 → 查询结果 → 旧版仍可取 → Fork → 撤回 → 预览拒绝 → 幂等/权限拒绝。输出逐项 PASS/FAIL，失败退出非零。

## 10. P1 增量契约（发布治理模型 v1.5，2026-12-01）

> **规范性：** 本节是 P1 落地的契约事实源。与 §3–§6 冲突处，以本节为准；P1 不提供旧客户端兼容，旧字段/旧语义同批删除。设计依据 [publish-model-redesign.md](publish-model-redesign.md) v1.5、[publish-model-p1-plan.md](publish-model-p1-plan.md)、[artifact-registry.md](artifact-registry.md)、[registry-storage-mirror.md](registry-storage-mirror.md)。

### 10.1 通用约定增量

- **首次公开默认 200**：`auto` 模式（默认）下 `PATCH visibility=public` 立即生效并返回更新后的 WorkCard，不创建审批、不返回 `202`。仅实例配置 `YAJI_PUBLISH_REVIEW=manual` 时保留 `202 approval_required`。
- **管理员下架默认直接生效**，不返回 `202`；P1 不实现双人审批（`YAJI_ADMIN_TAKEDOWN_APPROVAL` 留 P2 可选合规配置），默认为直接处置。
- **错误码扩充**（HTTP 状态）：

| code | 状态 | 含义 |
|---|---|---|
| `slug_taken` | 409 | 同 owner 下 slug 占用；`details.suggestions` 给可用候选 |
| `slug_locked` | 409 | 首次发布后改 slug |
| `kind_mismatch` | 409 | 版本类型与作品类型强冲突；`details.detected` 给检测结果 |
| `kind_pending` | 409 | 类型未解析，不能公开 |
| `legal_confirmation_required` | 409 | 协议/版权冲突或低置信度，公开前未确认 |
| `license_conflict` | 409 | 结构化协议与包内文件不一致且未确认 |
| `invalid_license` | 400 | SPDX ID/自定义协议字段非法 |
| `no_stable_version` | 404 | `@latest` 无正式版 |
| `no_prerelease` | 404 | `@next` 无预发布 |
| `version_not_found` | 404 | 固定版本不存在/已撤回/隔离；绝不回退 |
| `work_archived` | 409 | 归档作品上的写操作 |
| `work_taken_down` | 410/404 | 作品已下架（`YAJI_TAKEDOWN_PUBLIC_STATUS` 配置 410 或 404） |
| `work_quarantined` | 409 | 版本被隔离，不能预览/下载/发布 |
| `field_removed` | 400 | 旧客户端发送 `recommendedVersionId`/`visibleVersionId` 等已移除字段 |
| `upload_incomplete` | 409 | 分片未齐或 complete 前状态不对 |
| `upload_part_mismatch` | 400 | 分片大小/摘要不匹配 |
| `upload_expired` | 409 | 上传会话过期 |
| `upload_too_large` | 413 | 单文件 >10MiB 或 multipart 合并 >100MiB（建会话即拒绝） |
| `manual_mode_disabled` | 409 | 实例为 auto 发布模式，遗留 manual 审批不可执行 |

- 错误响应保持 `{"error":{"code","message","details","operationId"}}`；`details` 可含 `suggestions`、`candidates`、`evidenceFiles`、`detected`、`nextSteps`。
补充错误码（P1 实现细节，均沿用同一错误响应形状）：

| code | 状态 | 含义 |
|---|---|---|
| `no_published_version` | 409 | 公开切换缺少至少一个已发布版本 |
| `work_published_immutable` | 409 | 发布后修改版本法务字段 |
| `invalid_version` | 400 | SemVer 非法、已存在或无法规范化 |
| `empty_artifact` | 400 | 包内没有可分发的文件 |
| `dist_failed` | 500 | 确定性 tarball/manifest 生成失败（不创建版本） |
| `invalid_slug` | 400 | slug 格式非法或保留名 |
| `upload_not_found` | 404 | 上传不存在/不属于当前主体/已消费（不泄露存在性） |
| `file_not_found` | 404 | 版本文件不存在或不在该版本清单内 |
| `method_not_allowed` | 405 | 路径存在但不支持该方法（含 `Allow` 头） |
| `invalid_cursor` | 400 | 分页游标非法 |
| `insufficient_scope` | 403 | MCP/OAuth scope 不足 |
| `download_disabled` | 403 | 作品关闭下载（`allowDownload=false`），票据/包 dist/Registry dist 一致拒绝 |
| `secret_detected` | 409 | 公开作品版本命中高置信凭据（私钥/平台 token）；`details.findings[]` 只给路径/行/类型，不含秘密；私有作品仅警告 |

- 写请求沿用 `Idempotency-Key`；发布、撤回、下架、恢复、归档、申诉、收藏、上传 complete 必须可重放；同键不同请求体 `409 idempotency_conflict`。
- **统计标记**：Web 详情请求带 `X-Yaji-Surface: web`（同时校验同源 `Origin/Referer`）才计浏览；MCP/Agent HTTP、`HEAD`、预取不计。该标记只影响统计，不作为鉴权依据。
- 管理员边界：`/api/admin/works` 只含公开 + 已下架作品；从未公开的私有作品不进入管理列表，也不能日常浏览。**P1 不实现 break-glass**（P2 补齐）；管理员治理读仅限公开/已下架作品，作者 `moderation` 只返回摘要。

### 10.2 WorkCard（发现流/列表/详情共用）

```json
{
  "id": "wk_...",
  "packageName": "@linjian/weekly-notes",
  "title": "周报速写",
  "summary": "...",
  "kind": "doc",
  "kindStatus": "resolved",
  "kindSource": "auto",
  "kindConfidence": "high",
  "docSubtype": "collection",
  "owner": {"id": "usr_...", "displayName": "林见"},
  "visibility": "public",
  "state": "active",
  "archived": false,
  "archivedAt": null,
  "moderation": {"state": "clear"},
  "defaultVersionId": "ver_...",
  "latestVersion": {"id": "ver_...", "semver": "v1.13.0-rc.1", "prerelease": true},
  "issues": {"enabled": true, "visibility": "public"},
  "allowFork": true,
  "allowDownload": true,
  "showInstallCount": true,
  "featured": false,
  "license": {"kind": "spdx", "id": "MIT", "name": "MIT License", "file": "LICENSE"},
  "copyright": {"holder": "林见", "years": "2020-2026", "notice": "© 2020-2026 林见"},
  "licenseConflict": false,
  "licenseSource": "user",
  "stats": {"installs": 87, "likes": 32, "bookmarks": 18, "forks": 4, "views": null},
  "tags": ["工作效率"],
  "cover": "notes",
  "environment": "client",
  "network": "本地工作区",
  "publishedAt": "2026-12-01T02:00:00Z",
  "forkedFrom": null,
  "capabilities": {
    "canFork": true, "canEdit": false, "canPublish": false,
    "canArchive": false, "canManageIssues": false, "canAppeal": false
  }
}
```

- `state` 是派生展示枚举：`active | archived | taken_down`；下架优先覆盖归档。三轴事实仍是 `visibility`、`archivedAt`、`moderation.state`。
- `kindStatus=pending` 时 `kind` 为 `null`；首个版本分析后写入 `kind/kindSource/kindConfidence/docSubtype`。
- `license`/`copyright` 取默认版本快照；`legalDetection` 只出现在版本详情且仅 owner/Agent 可见。
- `stats.views` 仅 owner/管理员可见，其他返回 `null`；`stats.installs` 在 `showInstallCount=false` 且非 owner 时返回 `null`。不返回访客标识。
- `defaultVersionId=null` 表示无正式版（仅预发布或暂无可用版本）；作品仍可公开被发现在。固定版本链接/下载/预览始终锁定所选版本。
- 下架作品：非 owner 普通读者 `410/404`；**所有者与管理员在治理上下文可读（200）**，管理员用于内容治理/申诉/证据复核，不得把该读取权扩展到私有未公开作品或匿名公开面。
- 无任何已发布版本的作品仍可出现在发现流（公开且未下架），`latestVersion` 与 `defaultVersionId` 为 `null`，卡片显示「暂无可用版本」。

### 10.3 版本视图

`VersionSummary` 新增字段：

```json
{
  "id": "ver_...", "workId": "wk_...", "semver": "v1.13.0-rc.1", "notes": "...",
  "status": "published", "prerelease": true, "isDefault": false, "isLatest": true,
  "digest": "sha256:...", "dist": {"sha256": "sha256:...", "size": 4567, "format": "tgz-v1"},
  "license": {"kind": "spdx", "id": "MIT", "name": "MIT License", "file": "LICENSE"},
  "copyright": {"holder": "林见", "years": "2020-2026"},
  "licenseSource": "detected", "licenseConflict": false,
  "createdAt": "...", "publishedAt": "...", "withdrawnAt": null
}
```

`VersionView` 在 `VersionSummary` 基础上增加 `source`、`preview{kind:"web|document|collection|file",entryPath,url?}`、`files[]`、`requirements`、`dependencies`、`yajiManifest`、`evidence`、`taskSpec`、`legalDetection`（owner/Agent 可见）。

- `status`: `draft|validating|ready|published|withdrawn|quarantined`。
- `prerelease` 是发布元数据，owner 可改（写审计、重算 default/latest）；`license/copyright/license_source` 在 `published` 后不可改（`409 work_published_immutable`）。
- 隔离/撤回的版本对外不可见、不可预览/下载；固定版本链接返回 `version_not_found`，不回退。
- 旧 `packageSha256`/`packageFilename`/`packageContentType`/`storagePrefix`/`recommendedVersionId`/`visibleVersionId` 同批删除。

### 10.4 作品与版本端点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works` | 公开、未下架的**全部**作品（含仅预发布、无可用版本）。参数：`q,kind,tags,environment,sort=latest\|popular\|featured,cursor,limit,view=public\|saved\|following,state=active\|archived\|taken_down,includeArchived`。默认含归档并降权；`state=taken_down` 仅管理员。返回 `{items:[WorkCard],nextCursor?}`。 |
| GET | `/api/works/{workId}?version=` | 返回 `{work:WorkCard, version:VersionView\|null}`。未传 `version` 用 `defaultVersionId`；无正式版时 `version=null`（不自动选预发布）。显式 `version` 只能是 ID 或 SemVer；不存在/不可读一律 `404 version_not_found`，绝不回退。下架对非 owner `410/404`；归档仍 `200`。 |
| POST | `/api/works` | 登录：`{title,summary?,tags?,kind?,allowFork?}`。默认私有、禁止 Fork、`kind` 可省略（pending）；自动生成 `slug`/`packageName`。 |
| PATCH | `/api/works/{workId}` | owner：`summary,tags,allowFork,allowDownload,showInstallCount,issuesEnabled,issuesVisibility,visibility,slug,kind,docSubtype,legalDefaults`。`visibility` 即时生效；`manual` 模式首次公开返回 `202 approval_required`+`approvalId`。公开要求至少一个 `published` 版本（`409 no_published_version`）。`recommendedVersionId`/`visibleVersionId` → `400 field_removed`。首次发布后改 `slug` → `409 slug_locked`；发布后改 `kind/docSubtype` 需 `confirm:true` 并写审计。转私同事务把 `issuesVisibility=internal`。 |
| GET | `/api/works/{workId}/versions` | 按可见性；SemVer 倒序，返回 `VersionSummary[]`（含 `prerelease/isDefault/isLatest/dist/license/copyright`）。 |
| POST | `/api/works/{workId}/versions` | owner/发布委托：multipart `semver,notes,artifact\|uploadId,prerelease?,license?,copyright?,previewEntry?`。省略 `prerelease` 时按 semver 后缀推导；省略法务时自动发现。返回版本 + `kind/kindStatus/kindSource/kindConfidence/docSubtype/license/licenseSource/copyright/licenseConflict/legalDetection/dist`。 |
| PATCH | `/api/works/{workId}/versions/{versionId}` | owner：`prerelease,license,copyright`。发布前可确认/覆盖检测结果；发布后仅 `prerelease` 可改。 |
| POST | `/api/works/{workId}/versions/{versionId}/publish` | owner：`ready→published`，重算 default/latest；返回 `{version,defaultVersionId,latestVersionId}`。 |
| POST | `/api/works/{workId}/versions/{versionId}/withdraw` | owner：`{reason}` 2–400；重算指针；固定版不回退；重复调用返回原结果。 |
| POST | `/api/works/{workId}/versions/{versionId}/publish`（manual） | 仅首次公开审批，不影响版本发布。 |
| POST | `/api/works/{workId}/archive` | owner：返回 WorkCard；**不撤销票据**；之后作品写操作 `409 work_archived`（解档/删除除外）。 |
| POST | `/api/works/{workId}/unarchive` | owner：返回 WorkCard。 |
| DELETE | `/api/works/{workId}` | owner：级联清理；下架/申诉/审计记录按设计保留。 |
| POST | `/api/works/{workId}/versions/{versionId}/fork` | 登录：公开+`allowFork`+published 未撤回；新作品默认私有，复制该版文件/说明/协议/版权/来源。 |
| POST | `/api/works/{workId}/likes` | 登录：切换，返回 `{liked,count}`。 |
| PUT | `/api/works/{workId}/bookmark` | 登录：请求体可省略；显式 `versionId` 返回 `400 invalid`（不做忽略/兼容映射）；返回 `{bookmarked:true}`。 |
| DELETE | `/api/works/{workId}/bookmark` | 登录：返回 `{bookmarked:false}`。 |
| GET | `/api/me/bookmarks` | `{items:[{work:WorkCard,bookmarkedAt,readable,unavailableReason?}],nextCursor?}`；不含版本撤回语义。 |
| GET | `/api/works/{workId}/versions/{versionId}/files` | 按可见性：文件清单。 |
| GET | `/api/works/{workId}/versions/{versionId}/file?path=` | 按可见性：只读文本（≤256KiB），二进制 `415`。 |
| POST | `/api/works/{workId}/versions/{versionId}/download-ticket` | 按可见性：`{url,sha256,size,expiresAt}`；下载**确定性 tarball**，`sha256` 为 `dist_sha256`；转私/撤回/下架后旧票据立即失效；归档不失效。 |
| POST | `/api/works/{workId}/versions/{versionId}/preview-ticket` | 按可见性：`{url,expiresAt}`；绑定版本与可见性，转私/撤回/下架失效。 |
| GET | `/api/works/{workId}/stats` | 公开聚合：`{likes,bookmarks,forks,installs,views,installCountVisible}`；`views` 非 owner 为 `null`；不返回访客明细。 |

### 10.5 包解析与只读 Registry

**包元数据** `GET /api/packages/{owner}/{slug}`：

```json
{
  "package": "@linjian/weekly-notes",
  "owner": {"id": "usr_...", "username": "linjian", "displayName": "林见"},
  "visibility": "public", "archived": false, "moderation": {"state": "clear"},
  "distTags": {"latest": "1.2.0", "next": "1.3.0-rc.1"},
  "defaultVersionId": "ver_...",
  "latestVersion": {"id": "ver_...", "semver": "v1.13.0-rc.1", "prerelease": true},
  "versions": [VersionSummary],
  "license": {"kind": "spdx", "id": "MIT"},
  "copyright": {"holder": "林见", "years": "2020-2026"},
  "origin": {"instanceId": "yaji-local", "package": "@linjian/weekly-notes"}
}
```

**解析** `GET /api/packages/{owner}/{slug}/{versionOrTag}`：`versionOrTag` 接受 SemVer、`latest`、`next`。返回：

```json
{
  "package": "@linjian/weekly-notes", "version": "1.2.0", "versionId": "ver_...",
  "prerelease": false, "digest": "sha256:...", "integrity": "sha256-...",
  "dist": {"sha256": "sha256:...", "size": 4567, "format": "tgz-v1"},
  "tarballUrl": "/api/packages/linjian/weekly-notes/1.2.0/dist",
  "license": {"kind": "spdx", "id": "MIT"}, "licenseSource": "user",
  "copyright": {"holder": "林见"}, "licenseConflict": false
}
```

- 无作用域/大写修正：owner/slug 大小写不敏感，响应给 canonical `package`。
- `@latest` 无正式版 → `404 no_stable_version`；`@next` 无预发布 → `404 no_prerelease`；精确版不存在/已撤回/隔离 → `404 version_not_found`。
- 旧 slug 命中别名 → `308` 且 `Location` 指向 canonical 包解析；JSON 场景返回 `redirectedTo`。墓碑期名称不可被他人复用。
- `GET /api/packages/availability?slug=`（登录）：`{available:boolean,slug,normalized,suggestions:[],reason?}`；保留名/墓碑/重名给建议。
- **Registry 只读公开**（无 Cookie 依赖，不泄露存在性）：

```text
GET /api/registry/.well-known
GET /api/registry/catalog?cursor=&since=
GET /api/registry/packages/{owner}/{slug}
GET /api/registry/packages/{owner}/{slug}/{versionOrTag}
GET /api/registry/packages/{owner}/{slug}/{version}/dist
GET /api/registry/packages/{owner}/{slug}/{version}/files/{path}
```

- packument 含 `dist-tags`、versions、visibility、archived、takedown、license、origin；manifest 由服务端生成（`yaji/package-manifest/v1`），`dist` 为确定性 tarball。
- 仅公开、未下架、已发布版本可读；private → `404`，takedown → `410`（按实例配置），不暴露存在性；不提供公共 `/blobs/{hash}` 入口。
- **分发授权（P1 整改）**：只有 `visibility=public`、`moderation_state=clear`、版本 `published` 且作品 `allowDownload=true` 时才可返回 tarball/files；`allowDownload=false` 一律 `403 download_disabled`。管理员治理读不得分发下架/隔离/私有字节。**任何 owner/admin/凭证请求、含 `legalDetection`/未发布版本/私有来源的响应（含列表与拒绝响应）一律 `Cache-Control: private, no-store`**；只有完全匿名且无特权字段的表示可公共短缓存（30s，必须重验）。
- **Registry files 安全**：`/files/{path}` 一律 `Content-Disposition: attachment`；HTML/SVG/XML/JS/CSS 等活动类型降级为 `text/plain; charset=utf-8` 或 `application/octet-stream`，并带 `X-Content-Type-Options: nosniff`、`Content-Security-Policy: sandbox; frame-ancestors 'none'`；关闭独立预览不影响该限制。
- 响应头：`ETag`/`If-None-Match`；packument、manifest、dist、files 一律 `Cache-Control: public, max-age=30, must-revalidate`（**不使用 `immutable`**；下架/转私/隔离/关下载后源站 410/404/403，最多 30s 重验停止分发）；每次请求先过可见性/分发守卫。`X-Yaji-Protocol: 1`。

### 10.6 治理、下架与申诉

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/works/{workId}/takedown` | 管理员：`{category,internalReason(≥10),publicNotice?}`；直接生效，写 `audit`+`work_moderation_actions`，撤销票据；返回 `{actionId,state:"taken_down",takenDownAt,operationId}`。 |
| POST | `/api/admin/works/{workId}/restore` | 管理员：`{actionId,internalReason}`；回到下架前 `visibility+archived`；返回 WorkCard+`operationId`。 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/takedown` | 管理员：单版隔离/撤回；`{category,internalReason}`；返回版本与 `actionId`。 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/restore` | 管理员：恢复隔离/下架版本。 |
| POST | `/api/works/{workId}/appeals` | owner：`{message(10..4000)}`；仅下架且 30 天内；返回申诉对象；不自动恢复。 |
| GET | `/api/me/appeals` | owner：`{items:[{id,workId,workTitle,status,message,createdAt,decidedAt?,decisionReason?}],nextCursor?}` |
| POST | `/api/admin/appeals/{appealId}/decide` | 管理员：`{decision:"accepted\|rejected",reason}`；accepted 恢复作品；返回 `{id,status,decidedAt,restored}`。 |
| GET | `/api/admin/appeals?status=open` | 管理员：`{items:[{...申诉,work:{id,title,packageName,owner}}],nextCursor?}` |
| GET | `/api/works/{workId}/moderation` | owner/admin：`{state,takenDownAt?,action?:{id,scope,category,reasonPublic,reasonInternal,createdAt},appeal?:{...},canAppeal}` |
| GET | `/api/admin/moderation` | 管理员：`{counts:{pendingAppeals,quarantinedVersions,takenDownWorks},works:[{id,title,owner,state,archived,takenDownAt,latestAction?}],quarantined:[{workId,workTitle,versionId,semver,scanState,findingsCount,actionId,category,reasonPublic,quarantinedAt}]}`；`actionId` 用于恢复单版，不得为空 |
| GET | `/api/admin/registry` | 管理员：`{available,distCount,missingDist,pendingPurges,checkedAt}`（P1 只读健康） |
| GET | `/api/admin/overview` | 计数 `{reports,appeals,quarantined,failedJobs,activeMembers}`（旧 quality 管理队列已移除）；**默认不含首次公开审批**；manual 模式才多 `pendingApprovals`。 |
| GET | `/api/admin/works` | 范围 = 公开 + 已下架；不含从未公开的私有作品。 |

- 下架分类：`illegal|malware|security|privacy|harassment|hate|spam|copyright|impersonation|other`。
- 下架后公开面：详情 `410/404`、发现/用户空间/关注流/收藏列表移除或标「已下架」、预览/下载/Fork 拒绝。owner 仍可读详情、文件清单、理由摘要与申诉入口，不能发版/编辑/转私/归档。
- 恢复回到下架前状态（不擅自公开/解档）；`takedown_action_id` 置空，`work_moderation_actions` 历史与审计保留；申诉处理期间下架持续。
- 所有治理动作必须带理由、操作者、目标、结果、`operationId`、`auditId`；管理员不能改作者内容/可见性/默认版/类型/协议/所有权。

### 10.7 上传（单文件/分片/MCP 同一套）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/transfers/uploads` | `{filename,size,sha256,mode?:"single\|multipart",partSize?}`。响应：`{uploadId,mode,partSize?,partCount?,url,method:"PUT",headers,expiresAt}`；multipart 另给已收 `parts`。 |
| PUT | `/api/transfers/uploads/{uploadId}?token=` | 单文件原始字节（≤10MiB）；同一主体/令牌；校验大小与摘要；过期/已用/不符拒绝。 |
| PUT | `/api/transfers/uploads/{uploadId}/parts/{partNo}` | 分片原始字节 + `X-Part-Sha256: <64位hex>`；同主体授权；返回 `{partNo,size,sha256,receivedParts}`。 |
| POST | `/api/transfers/uploads/{uploadId}/complete` | `{sha256,size}`；校验分片连续性、总大小、总摘要；成功后 `uploaded`，供创建版本使用。 |
| GET | `/api/transfers/uploads/{uploadId}` | `{status,mode,partSize,partCount,receivedParts,missingParts,sha256,size,expiresAt}`；ID 本身不授权。 |

- 分片 5–10 MiB；断点续传；失败可重试；临时对象过期清理；P1 不提供取消端点（重新创建上传即可）。**单文件 ≤10 MiB；multipart 合并后版本包总大小 ≤100 MiB；建会话/complete/建版/读取/Web 使用同一上限**，超限在创建会话或 complete 即拒绝（不得上传成功后才 400）；>100 MiB 流式能力后续演进。
- 上传完成→服务端生成确定性 tarball+manifest 写 blobs→创建版本；原始上传不长期保留；生成失败不创建版本。
- Web 文件夹上传由前端打包 ZIP 后走单文件/分片；浏览器不直连对象存储。
- MCP：`yaji_create_upload` / `yaji_upload_part` / `yaji_complete_upload`，与 HTTP 同一票据、幂等与授权语义。

### 10.8 原始事件与统计（P1 只采集，不做日聚合）

- 事件类型：`work.view` / `version.preview` / `version.install` / `work.fork`；`analytics_events` 保存 `work_id,version_id,visitor_key,actor_id,source,occurred_at`，**不存原始 IP/UA/Cookie/Bearer**。
- 去重：浏览固定按 **visitor+work** 的 30 分钟窗口（不因默认版本变化；`bucket_key` 取 30 分钟槽）；预览/安装按 visitor+work+version+自然日；`bucket_date` 只用于按天清理；登录用户访客键只用 `userId+UTC 日期`（未登录用 IP+UA+日期哈希）；owner/管理员不计入；`HEAD`/预取/bot 过滤；MCP/Agent 不计浏览；安装事件覆盖票据兑换、包直出与 Registry dist 成功。
- 失败不阻断主流程（浏览/下载/预览/Fork 成功与否不依赖事件写入）；采集失败只记日志。
- P1 不提供日聚合/看板 API；`GET /api/works/{workId}/stats` 只给累计计数，`views` 仅 owner；安装量口径「成功下载完成」。
- 公开面不展示浏览量；安装量按 `showInstallCount` 控制。

### 10.9 MCP 工具清单（P1）

> 所有写工具返回 `{id,state,nextSteps,operationId,auditId?}`；失败 `isError:true` + `{code,message,details,nextSteps}`；不返回令牌/Cookie/带票据 URL/私有来源。每个工具接受可选 `idempotency_key`。Web/MCP/HTTP 共用同一业务动作。

| scope | 工具 |
|---|---|
| `yaji:read` | `yaji_whoami`、`yaji_search_works`、`yaji_get_work`（接受 `packageRef`）、`yaji_get_version`、`yaji_list_versions`、`yaji_get_package`、`yaji_resolve_package`、`yaji_list_licenses`、`yaji_get_work_stats`、`yaji_get_operation`、`yaji_list_my_works`、`yaji_list_my_appeals` |
| `yaji:social` | `yaji_like_work`、`yaji_bookmark_work`（旧名 `yaji_bookmark_version` 删除，不保留别名）、`yaji_fork_version`、`yaji_create_download_ticket` |
| `yaji:publish` | `yaji_create_work`、`yaji_set_work_settings`、`yaji_set_work_tags`、`yaji_set_work_visibility`（不再返回 202）、`yaji_set_work_kind`、`yaji_set_work_legal_defaults`、`yaji_create_upload`、`yaji_upload_part`、`yaji_complete_upload`、`yaji_create_version`、`yaji_set_version_legal`、`yaji_set_version_prerelease`、`yaji_publish_version`（返回 `defaultVersionId/latestVersionId`）、`yaji_withdraw_version`、`yaji_archive_work`、`yaji_unarchive_work`、`yaji_import_git_version`、`yaji_record_version_evidence` |
| `yaji:admin` | `yaji_admin_takedown_work`、`yaji_admin_restore_work`、`yaji_admin_takedown_version`、`yaji_admin_restore_version`、`yaji_list_appeals`、`yaji_decide_appeal`、`yaji_search_audit`、`yaji_get_admin_moderation`、`yaji_get_admin_overview` |
| `manual` 专用 | `yaji_list_pending_approvals`、`yaji_approve_action`、`yaji_deny_action`（默认 `nextSteps` 不引导审批） |

- P1 不新增 Issues/举报/通知/日聚合工具；旧 `yaji_submit_feedback` 等 feedback 工具保持到 P2 替换。
- 读工具返回 `packageName/defaultVersionId/latestVersion/prerelease/kindStatus/kindSource/docSubtype/license/copyright/licenseConflict/licenseSource/dist`；`legalDetection` 仅 owner/Agent。
- 下架工具必须要求 `category`+`reason`，返回 `auditId`；管理员工具需 `yaji:admin` scope 且不能绕过 break-glass 审计。
- 工具参数错误返回 `invalid_params`（JSON-RPC `isError:true` + 结构化 `{code,message,details,nextSteps}`）；未知工具名返回 `unknown_tool`；scope 不足返回 `insufficient_scope`；均不得返回假成功。

### 10.10 Web 契约要点

- `/api/auth/session` 的 `instance` 增加 `publishReview:"auto|manual"`；Web 仅 `manual` 显示首次公开审批队列，默认不显示、不发 202 处理。
- 路由：`/`、`/works/$workId`、`/users/$userId`、`/studio`、`/studio/works/$workId`、`/admin`、`/admin/content`、`/admin/moderation`、`/admin/reports`（P2）、`/admin/members`、`/admin/audit`、`/connect`；P1 不新增 Issues/运营看板路由。
- 详情首屏：默认版本体验/预览；固定版本、`dist_sha256`、协议、格式检查、场景验证、精选、归档、下架/隔离状态分开显示；分享链接始终带固定版本。
- 归档=徽标+只读提示，主操作保留；下架非 owner=410 页面，owner=通知+理由摘要+申诉；仅预发布/无可用版本给明确空状态；创建页无类型下拉；作品级收藏文案。
- 用户可见文案禁用「制品」作主名词；错误文案可执行（如「slug 已被占用，可用：x-2」）。

### 10.11 迁移与兼容（P1 同批删除）

- 删除：`recommendedVersionId`、`visibleVersionId`、`packageSha256`、`packageFilename`、`packageContentType`、`storagePrefix`、`bookmarks.version_id`、默认首次公开审批、旧 `versions/<verId>/...` 对象路径。
- 旧请求：发送已移除字段 `400 field_removed`；收藏旧 `versionId` 请求体 `400 invalid`（不映射）；旧下载票/路由指向确定性 tarball；旧客户端失效属接受范围。
- 迁移 0008 幂等、可 dry-run、空库/开发夹具可执行；开发库可重建；不双写。

### 10.12 新增环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `YAJI_PUBLISH_REVIEW` | `auto` | `auto` 首次公开默认放行；`manual` 保留审批 |
| `YAJI_TAKEDOWN_PUBLIC_STATUS` | `410` | 下架公开面返回 410 或 404 |

## 11. 明确未纳入第一批（不得假成功）

OAuth2/OIDC 身份绑定、公网 GitHub/GitLab 适配、真实组织 LDAP/AD 联调、生产级可信审批通道、Redis、独立 worker、作业重试执行、全文搜索服务、PDF.js、Office 转换。LDAP 已在 Mock LDAP 上通过真实 LDAPS 协议验收，组织目录仍待现场；对应界面必须区分「已配置」「Mock 验收」与「组织目录已联调」，不得用演示身份切换或仅前端状态冒充。
