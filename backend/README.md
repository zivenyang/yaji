# 雅集后端（第一批真实链路）

Go 1.27 + `net/http` + PostgreSQL（pgx v5）+ RustFS（S3 兼容，aws-sdk-go-v2）。不引入 Redis。
本目录是 `docs/api-contract.md` 第一批范围的服务端实现：Web、HTTP Agent 与 MCP 共享同一套业务动作、校验、权限与审计。

> 这是本地/内网试点实现，不是经真实 Claude Code / Codex CLI 业务闭环、LDAP/OIDC 或生产 Gitea/CA 验收的成品。
> 两款真实客户端已完成 OAuth 登录与连接检查（详见第 6 节），但没有用用户模型账号执行工具调用；
> 未纳入第一批的能力会显式 501 或在本文档列为未完成，不做演示假成功。

## 1. 运行拓扑

| 组件 | 默认 | 说明 |
|---|---|---|
| 主站/API | `127.0.0.1:8088` | SPA、HTTP API、OAuth、MCP、传输 |
| 独立预览站 | `127.0.0.1:8089` | 不同 host，只用 `/pv/{ticket}/{path}` 票据；无 Cookie |
| PostgreSQL | `127.0.0.1:55432/yaji` | 启动自动迁移 |
| RustFS | `http://127.0.0.1:59000` | bucket `yaji`，私有桶，启动自动创建 |

## 2. 快速开始（本地开发）

前置：仓库根目录的 `docker compose up -d postgres rustfs` 已启动；`web/dist` 已由 Web 构建。
不要在 `YAJI_MODE=public` 的实例执行 seed。

```bash
cd backend
cp .env.example .env          # 本地开发占位值，禁止提交
go run ./cmd/yaji-seed        # 幂等写入开发样例（含真实字节上传 RustFS）
go run ./cmd/yajid            # 主站 :8088 + 预览站 :8089
```

另一个终端：

```bash
cd backend
go run ./cmd/yaji-smoke       # 对运行实例走 HTTP + MCP 全链路，逐项 PASS/FAIL，失败非零
```

`YAJI_WEB_DIST` 解析规则：绝对路径原样使用；相对路径会从当前目录向上最多 6 层查找，
因此从 `backend/` 启动时 `web/dist` 会稳定解析到仓库根的 `web/dist`。也可显式设置
`YAJI_WEB_DIST=/abs/path/to/web/dist`。`/api`、`/oauth`、`/mcp`、`/.well-known` 不参与 SPA 回退。

### 开发样例账号

`linjian`（member）、`mingjing`（member）、`admin`（admin，应急管理员）。密码来自
`YAJI_DEV_PASSWORD`，未设置时为仅开发用 `yaji-dev-only`（不会打印到日志）。

## 3. 环境变量

所有配置均为 `YAJI_` 前缀。秘密只从环境或本地 `.env` 读取；本仓库不提交 `.env`。

| 变量 | 默认 | 说明 |
|---|---|---|
| `ADDR` | `127.0.0.1:8088` | 主站监听 |
| `PREVIEW_ADDR` | `127.0.0.1:8089` | 预览站监听 |
| `PREVIEW_BASE_URL` | `http://localhost:8089` | 票据 URL 的预览站 origin |
| `PUBLIC_ORIGIN` | `http://127.0.0.1:8088` | 主站 origin；OAuth issuer/资源标识 |
| `DATABASE_URL` | 无 | 必填，PostgreSQL DSN |
| `S3_ENDPOINT` | `http://127.0.0.1:59000` | RustFS endpoint |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | 无 | 必填 |
| `S3_BUCKET` | `yaji` | 启动自动创建 |
| `S3_REGION` | `us-east-1` | S3 region |
| `SESSION_SECRET` | 无 | 必填，≥32 字符；OAuth state HMAC |
| `COOKIE_SECURE` | `false` | 生产应 true（HTTPS） |
| `INSTANCE_ID` | `yaji-local` | 实例 ID |
| `MODE` | `intranet` | `intranet|public`；public 时 seed 拒绝写入 |
| `REGISTRATION_ENABLED` | `true` | 本地注册开关 |
| `GIT_ALLOWED_HOSTS` | 空 | 逗号分隔 `host[:port]` 白名单 |
| `GIT_ALLOW_FILE` | `false` | 仅测试允许 `file://` |
| `GIT_ALLOW_INSECURE` | `false` | 仅本地测试允许 http Git；默认保持 https |
| `GIT_CA_FILE` | 空 | 可选内网 CA 文件路径 |
| `PREVIEW_ENABLED` | `true` | 紧急关闭时预览站所有路径 404 |
| `PREVIEW_FRAME_ANCESTORS` | 空（回退 `PUBLIC_ORIGIN`） | 可选的 CSP `frame-ancestors` 白名单，空格/逗号分隔；本机回环 origin 会自动同时允许 localhost 与 127.0.0.1 同端口 |
| `WEB_DIST` | 空 | SPA 构建目录 |
| `DEV_SEED` | `false` | 启动时写开发样例（仅本地） |
| `DEV_PASSWORD` | `yaji-dev-only`（仅 seed） | 开发样例密码 |

## 4. 命令与测试

```bash
cd backend
gofmt -l .                     # 应为空
go vet ./...
go build ./...
go test ./...                  # 无外部依赖的单元测试；集成测试缺环境时 skip 并说明
```

集成测试要求**专用**测试数据库与 S3 bucket，会执行 `TRUNCATE`，不要指向开发/生产库：

```bash
YAJI_TEST_DATABASE_URL='postgres://yaji:yaji-dev-only@127.0.0.1:55432/yaji_test?sslmode=disable' \
YAJI_TEST_S3_ENDPOINT='http://127.0.0.1:59000' \
YAJI_TEST_S3_ACCESS_KEY='yajiadmin' YAJI_TEST_S3_SECRET_KEY='yaji-dev-secret-change-me' \
YAJI_TEST_S3_BUCKET='yaji-test' \
go test ./... -v
```

已覆盖：规范化 digest、ZIP 路径穿越/绝对路径/符号链接/重复/大小与数量、Skill frontmatter、site 单 HTML 与 SPA、doc/prompt/mcp/plugin 格式、固定版不回退、版本不可覆盖（数据库触发器 + API 409）、私有权限、幂等重放/冲突且不重复记成功审计、撤回不回退、预览/下载票据失效、Fork 独立私有、首次公开审批一次性/自批拒绝/过期、反馈修复版时间校验、OAuth PKCE/refresh 重放撤销 family/revoke、MCP initialize/tools/scope、Git `file://` 导入与 host 拒绝。集成测试未设置环境时输出 skip，不冒充通过。

## 5. 实现范围

### 身份与会话
- 本地注册/登录/退出/会话；Argon2id（64MiB,t=3,p=2）；会话与 OAuth token 只存 SHA-256。
- Cookie 写请求校验 `X-CSRF-Token` 与 CSRF Cookie 及数据库会话一致；Bearer 不需要 CSRF。
- 禁用账号立即撤销会话、OAuth access/refresh、未消费 authorization code；保护最后一名应急管理员。
- LDAP/OIDC 端点显式 `501 not_implemented`；`GET /api/auth/session` 与 `/api/me/identities` 暴露可用性状态。
- 未实现 LDAP/OIDC 身份绑定与登录，不提供演示身份切换。

### 作品、版本与制品
- 作品类型：`skill|site|doc|prompt|mcp|plugin`。`site` 按包结构内部区分单 HTML 与打包 SPA。
- 环境枚举：`offline|intranet|client`；标签最多 5 个。
- 上传：multipart 或 `create_upload → PUT → create_version(uploadId)`，最大 10 MiB。
- ZIP 安全：拒绝路径穿越、绝对路径、反斜杠、符号链接/特殊文件、加密 ZIP、大小写不敏感重复路径、超大小/数量/总大小与压缩炸弹。
- 逐文件 SHA-256；公开 `digest = sha256(canonical JSON {"files":[{path,sha256,size}...]})`，文件 sha 值使用 `sha256:<hex>`；`packageSha256` 为原始上传字节摘要。
- RustFS：原始包 + 逐文件预览对象；bucket 启动自动创建。
- 同作品 semver 唯一；内容写好即不可更新（数据库触发器），重复 semver API `409 version_conflict`。
- 发布只改状态并设置推荐指针（仅当为空）；撤回只影响指定版本，推荐版撤回后置空、不回退；固定版显式请求不存在/非法一律 `404 version_not_found`。
- Fork 仅公开 + allowFork + 已发布；新作品私有、独立复制包与文件、保留来源声明，不复制历史/点赞/权限。
- 来源 URL 只对所有者/管理员出现在版本详情；公开视图只显示来源标签与 commit。
- 私有作品/版本对非所有者统一 404；管理员不能借管理身份浏览私有内容。

### 反馈与治理
- quality 归维护者，report 归治理；反馈/举报均绑定版本。
- 维护者 `open→tracking`；`tracking→resolved` 必须有解决说明；修复版必须同作品、已发布、未撤回且发布时间晚于被反馈版本，否则 `409 invalid_fixed_version`。
- 举报内部理由只对管理员可见，不进入提交者可见回复；处置不自动撤回。
- 管理：总览、公开作品列表、精选、单版撤回、成员停用/启用、审计查询、举报/质量队列。

### 审批
- 首次公开（以及管理员撤回公开作品推荐版）创建 `apr_` 审批；`PATCH visibility=public` 返回 202 + approvalId，不改变状态。
- 审批绑定对象、修订、操作者、动作、有效期；批准时在事务内重查授权/修订/过期/一次性消费；发起人不能自批。
- 过期惰性置为 `expired`；拒绝/过期/已消费均返回 409；审批成功审计记录审批来源。

### 传输与预览
- 下载票据与预览票据均为随机 32 字节、只存哈希、10 分钟有效、绑定版本与查看者。
- 下载每次复核版本 published、作品当前可见性、账号状态；撤回/转私后旧票据立即 404。
- 独立预览站 `/pv/{ticket}/{path}` 每次请求复核票据/版本/可见性/账号/文件清单，并从 RustFS 读取。
- 响应头包含 CSP（sandbox allow-scripts/default-src none 等）、`nosniff`、`no-referrer`、`no-store`、`CORP: cross-origin`、`ACAO:*`，不设置 Cookie。
- 紧急关闭 `YAJI_PREVIEW_ENABLED=false`：预览站全部 404（含 healthz）。
- 主站只提供文本只读文件接口（≤256KiB，二进制 415）；预览执行只发生在独立域。

### OAuth 2.1 + PKCE
- `/.well-known/oauth-authorization-server`、`/.well-known/oauth-protected-resource`。
- 动态注册公共客户端（`none`，仅 https/localhost 回调）；授权码 + PKCE S256；access 1h，refresh 30d，rotate；refresh 重放撤销整个 family。
- `POST /oauth/token`、`POST /oauth/revoke`；`/oauth/introspect` 显式 501。
- scope：`yaji:read|social|feedback|publish|admin`；`admin` 仅管理员明确请求/同意时授予。
- 浏览器授权页支持未登录时登录 + 同意/拒绝；HMAC 签名 state + SameSite 同意 Cookie。
- 禁用账号后即时失效。

### MCP（Streamable HTTP）
- `POST /mcp`，无状态 JSON-RPC：`initialize`、`notifications/initialized`（202）、`tools/list`、`tools/call`、`ping`、未知方法 -32601。
- 401 携带 `WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource"`；scope 不足 403 + `insufficient_scope`。
- 已实现契约第 6 节全部工具（35 个）：

```text
读/接手: yaji_whoami yaji_search_works yaji_get_work yaji_get_version yaji_list_versions
    yaji_get_operation yaji_list_my_feedback yaji_get_feedback yaji_list_my_works
    yaji_get_approval yaji_list_feedback_todo
社交: yaji_like_work yaji_bookmark_version yaji_fork_version
      yaji_create_download_ticket yaji_create_preview_ticket
反馈: yaji_submit_feedback yaji_track_feedback yaji_resolve_feedback
发布/修复: yaji_create_work yaji_set_work_tags yaji_set_work_visibility yaji_create_upload
      yaji_create_version yaji_publish_version yaji_withdraw_version yaji_import_git_version
      yaji_record_version_evidence
治理: yaji_list_pending_approvals yaji_approve_action yaji_deny_action
      yaji_admin_withdraw_version yaji_list_reports yaji_dismiss_report yaji_search_audit
```

- 工具结果 `structuredContent` 含 `object/objectId/status/nextSteps/operationId`；错误 `isError:true` + `{code,message,details,nextSteps}`。
- 工具支持 `_meta.idempotency_key` 或参数 `idempotency_key`；同 key 同参数重放，不同参数冲突，不重复执行。
- 服务端不执行作品代码，不返回令牌/Cookie/私有仓库地址或完整正文（文本只读接口按契约单独提供）。

### Git 导入
- 仅 `https`（`GIT_ALLOW_INSECURE=true` 时允许 http，仅本地测试）；host 白名单；拒绝 URL 凭据/查询串/片段；测试可显式允许 `file://`。
- 服务端 `git` 拉取，`GIT_TERMINAL_PROMPT=0`、无 hooks、无 submodule、跳过 LFS；解析实际 commit；只保存 subdir 快照 ZIP，不保存仓库历史。
- 导入生成 `ready` 版本，需显式发布；失败写 job failed + 结构化错误；不会影响已有版本。

## 6. 明确未完成 / 偏差

| 项 | 状态 | 说明 |
|---|---|---|
| 真实 Claude Code / Codex CLI 验收 | **部分完成** | Claude Code 2.1.318：OAuth 登录成功，`claude mcp list` 显示 `✔ Connected`；Codex CLI 0.172.0：OAuth 登录成功，`codex mcp list --json` 显示 `auth_status: o_auth`。未以用户模型账号执行业务工具调用，因此「模型实际用固定版做完反馈/修复」仍待验收。 |
| LDAP / OIDC 登录与身份绑定 | **未实现** | 端点 501，配置状态只读 |
| 真实 Gitea 实例验收 | **部分完成** | 用 Docker Compose 启动的 Gitea 1.24 实例（`make gitea`，仅本地测试 http + `GIT_ALLOW_INSECURE=true`）导入 `dist` 快照、解析 commit、发布并加载预览资源；生产 HTTPS/内网 CA 未验收。 |
| 内网 CA | 未验证 | 支持 `YAJI_GIT_CA_FILE` 传给 git，但未做现场证书验收 |
| 审批的可信独立通道 | 未实现 | 仅平台内管理员同意/API；未接外部审批通道 |
| 发布委托 / 角色分权细化 | 未实现 | 第一批发布仅作品所有者；无 delegation 表 |
| 独立 worker / 重试执行 / 作业进度 | 未实现 | Git 导入同步执行，jobs 只记录真实状态，无假进度 |
| 全文搜索 / PDF.js / Office 转换 / Redis | 未实现 | 搜索为 SQL ILIKE/标签过滤 |
| 注册/上传限速、额度与账号恢复 | 未实现 | 首批未做 Redis 计数器或管理员恢复流程；开放公网前必须补齐 |
| 登录审计主体 | 部分 | 登录/注册审计记录目标用户 ID，但登录成功事件在建立会话前写入，actor 显示为 system；需在下一批补 actor 归属 |
| 真实浏览器隔离与应急停止演练 | **部分完成** | Chrome 158 已验证发现流 0 iframe、独立预览 200、CSP/sandbox、fetch/Cookie/localStorage 被阻断、iframe 顶层导航被阻断、撤回后旧票据 404；`PREVIEW_ENABLED=false` 时预览站与票据接口 404。未做 Firefox/Safari 矩阵与完整应急演练脚本。 |
| 对象存储备份恢复 | 未完成 | 未做 RustFS 备份/恢复演练 |
| 管理员私有内容调查 | 未实现 | 按边界不提供；管理员读私有作品返回 404 |

其他偏差：
- 契约中的 `web/spa` 类型在实现中统一为对外 `site`（与 Web `workKinds` 对齐），内部按文件结构识别单 HTML/SPA。
- `environment` 使用与 Web 现状对齐的 `offline|intranet|client`，非任意字符串。
- `digest` 中文件 sha 使用公开展示的 `sha256:<hex>` 形式，并在 README 固定；如需换为裸 hex 必须同时迁移所有已发布版本并加版本化。
- 私有作品转公开目前**每次**都要求审批（不仅是首次），因为转私后再公开属于扩大可见范围；这是安全侧收紧。
- 管理员撤回公开作品的推荐版需要另一名管理员审批；非推荐版可直接撤回。
- 下载/预览票据 URL 使用 `PUBLIC_ORIGIN`/`PREVIEW_BASE_URL`；反向代理部署时必须正确设置这两个 origin。

## 6.1 复审安全修复（0002/0003）

- 预览/下载票据绑定签发时的 `session_id` 或 `access_token_id` 以及 `issued_visibility`；退出、令牌撤销、禁用、会话过期、转私或重新公开后，旧票据不会被重新激活。作品转私会批量撤销该作品全部票据并取消待公开审批。
- 审批状态增加 `cancelled`；作品修订变化、过期、重新申请或作者保持私有时，旧 pending 审批置 `cancelled`/`superseded`，执行时再次锁定并拒绝 stale。
- 内部举报理由和管理员读取公开 quality 都要求账号角色为 admin 且当前委托具备 `yaji:admin`；仅靠账号角色不满足。
- MCP 新增 `yaji_list_feedback_todo`、`yaji_get_approval`、`yaji_admin_withdraw_version`、`yaji_record_version_evidence`；版本验证证据落库并通过 `VersionView.evidence` 返回。
- HTTP 与 MCP 幂等占位记录 `processing_at`；超过 5 分钟无结果可原子回收续办，近期仍返回 processing。
- Git 严格 host:port 白名单、禁止重定向、`AllowInsecure` 不再关闭 HTTPS 校验；MCP `remotes` 结构离线校验；下载使用原始文件名/内容类型。0003 回填旧单文件包的下载元数据。

## 7. 安全与演示限制

- 不记录密码、Cookie、Bearer、上传 token、完整文件内容；审计只写动作、对象、理由、结果与必要元数据。
- 上传/校验/导入均在服务端只读写字节与结构，不执行用户代码；预览只在独立 host 的 sandbox 中由浏览器执行。
- 摘要不是安全背书；客户端使用前应自行核对实际字节。
- 开发 seed 只在 `MODE=intranet` 且显式执行时写入；生产实例不自动创建样例账号。
- `yaji-smoke` 默认在结束时尽力清理：撤回已发布版本、把测试作品转 `private`、停用临时 `smoke-*` 账号；审计记录保留（API 不提供删除作品/账号）。`-keep` 可保留现场。seed 不写任何 smoke 数据。
- 本地测试会写入 RustFS 对象；集成测试使用独立 bucket 时请按需清理。

## 8. 目录

```text
cmd/yajid        主站 + 预览站入口（迁移、bucket、可选 seed）
cmd/yaji-seed    幂等开发样例（真实字节/摘要）
cmd/yaji-smoke   HTTP + MCP 全链路冒烟（确定性 OAuth PKCE 客户端）
internal/access  运行时访问边界：身份/行→policy/workstate 输入，唯一适配点
internal/api     HTTP 传输与业务编排、审计、幂等、审批、MCP 工具后端
internal/auth    Argon2id、会话、Bearer/OAuth 校验、PKCE
internal/artifacts  ZIP 安全、格式识别、摘要、Skill 校验
internal/db      pgx 连接池、迁移、通用扫描/事务
internal/gitimport Git host 白名单与受限导入
internal/mcp     MCP JSON-RPC 传输层
internal/oauth   OAuth 2.1 + PKCE + 动态注册 + 元数据
internal/policy  横切策略内核（授权/缓存/暴露结论唯一来源）
internal/preview 独立预览站
internal/seed    开发样例
migrations       内嵌 SQL 迁移
```
