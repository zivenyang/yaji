# 雅集安全基线（P4 GA）

**状态：** P4 GA 安全基线初稿（backend-platform）。**代码事实源：** `backend/internal/config`、`backend/internal/api`（安全头/限流/healthz）、`backend/internal/auth`、`backend/internal/httpx`、`backend/internal/policy`、`backend/internal/mirror`、`backend/internal/preview`、`backend/internal/gitimport`、`backend/internal/artifacts`。

本文件是部署/评审的检查清单：每条都对应代码或测试；实现变更时必须同步更新并保持测试通过。

## 1. 启动配置校验（`YAJI_MODE`）

| 规则 | intranet / 本地 | public（生产） | 测试 |
|---|---|---|---|
| 数据库 TLS | `postgres://`/`postgresql://`；`sslmode=disable` 允许（本地 compose） | 必须显式 `sslmode=require/verify-ca/verify-full`（URL 或 `YAJI_DB_SSLMODE`）；verify 模式需 CA（`YAJI_DB_SSLROOTCERT` 或 URL `sslrootcert`）；空/prefer/allow/disable 拒绝 | `TestPublicDatabaseTLS` |
| Session secret | ≥32 字符；dev 占位只告警 | ≥32、高熵、拒绝已知弱默认/占位 | 同上 + `TestIntranetDevSecretsWarnOnly` |
| S3 凭据 | 允许 dev 占位（警告） | 拒绝 `yajiadmin`/`yaji-dev-secret-change-me` 等 | 同上 |
| Cookie Secure | 可 false（http 本地栈） | 必须 true | 同上 |
| PublicOrigin | 任意有效 http(s) origin | 必须 https；PreviewBaseURL 也须 https | 同上 |
| Dev seed | 允许（显式开启时） | 拒绝 `YAJI_DEV_SEED=true` | 同上 |

- **弱点告警**：intranet 使用 dev 占位秘密时启动日志出现 `WARN 启动安全警告 ... 生产必须替换`（`Config.Warnings`）。
- **CI/验收收紧**：`YAJI_STRICT_SECRETS=true` 时 intranet 也拒绝 dev 占位。
- **唯一危险开关**：`YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true` **默认 false，仅限隔离验收**，不得用于生产。它只放宽 http Origin / CookieSecure=false / DB sslmode=disable，**不放宽秘密强度**。隔离验收脚本公开模式必须显式设置并在结束后关闭。
- **占位拒绝**：`CHANGE_ME*`、`change_me`、`changeme`、`replace_me`、`placeholder` 等未填写值在任何模式都拒绝启动。
- 启动失败只输出字段名/原因，不打印秘密值。
- **DB TLS（P0-02 整改）**：`YAJI_DATABASE_URL` 优先；`YAJI_DB_SSLMODE` 覆盖 URL 的 sslmode；`YAJI_DB_SSLROOTCERT` 追加 `sslrootcert` 并校验 CA 文件存在（普通可读文件）。public 不接受驱动可回退模式（未写 sslmode 默认 `prefer` 也拒绝），推荐 `verify-full` + 实例 CA。发行 compose 默认 intranet `?sslmode=${YAJI_DB_SSLMODE:-disable}`；public 必须显式设置 `YAJI_DB_SSLMODE=require|verify-full` 并提供 CA（`YAJI_DB_SSLROOTCERT` 容器路径 + `YAJI_DB_SSLROOTCERT_HOST_FILE` 宿主文件挂载），release compose/template 已透传（release-ops）。

## 2. 会话、Cookie 与 CSRF

- 会话 Cookie `yaji_session`：`HttpOnly`、`SameSite=Lax`、`Path=/`、`Secure=YAJI_COOKIE_SECURE`、正 `MaxAge`（`SessionTTL`）。
- CSRF Cookie `yaji_csrf`：非 HttpOnly（前端需读取），写入 `X-CSRF-Token`，其余属性同上。
- **CSRF 覆盖所有 Cookie 认证的非安全方法**（POST/PUT/PATCH/DELETE）：Header、Cookie、DB `sessions.csrf_token` 三方常量时间一致，否则 `403 csrf_invalid`。豁免仅：登录/注册/LDAP 登录（无会话）与 `/oauth/*` 授权页（独立流程）；**logout 不豁免**。
- Bearer/OAuth 请求不校验 CSRF（不使用 Cookie）。
- 会话撤销：登出撤销当前会话；禁用账号撤销该用户全部会话 + OAuth access/refresh token + 未消费授权码（`RevokeAllUserCredentials`）；撤销后的 token 在 `lookupBearer` 与 MCP 认证处立即 401。
- 测试：`internal/auth/auth_cookie_test.go`、`internal/api/integration_test.go`（撤销后 MCP 401，集成环境）。

## 3. 安全响应头（后端）

`cmd/yajid` 用 `api.SecurityHeaders` 包裹根 mux，覆盖 `/api`、`/healthz`、SPA、`/mcp`、`/oauth`、`/.well-known`：

| Header | 值 | 说明 |
|---|---|---|
| `Content-Security-Policy` | `default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-src 'self' <PreviewBaseURL>; form-action 'self'; manifest-src 'self'` | SPA 可用最小策略；`frame-src` 只允许预览站；主站禁止被嵌入 |
| `X-Content-Type-Options` | `nosniff` | |
| `Referrer-Policy` | `strict-origin-when-cross-origin` | |
| `Permissions-Policy` | `camera=(), microphone=(), geolocation=(), payment=(), usb=()` | |
| `Strict-Transport-Security` | `max-age=31536000` | 仅 `YAJI_MODE=public` 且 PublicOrigin=https |
| Cache-Control（/api 默认） | `private, no-store` | handler 的 policy 公共缓存结论可覆盖；错误/私有响应不得公共缓存 |

预览站（独立 origin）由 `internal/preview` 单独设置 CSP `sandbox allow-scripts`、nosniff、`Referrer-Policy:no-referrer`、CORP、frame-ancestors 白名单。

## 4. nginx 层安全头（已由 release-ops 落地）

`web/nginx.conf` 现在是官方 nginx 镜像的 envsubst 模板（Dockerfile 复制到 `/etc/nginx/templates/default.conf.template`；frontend 容器只读根 + `tmpfs /etc/nginx/conf.d`，启动时由 entrypoint 用 `YAJI_PREVIEW_ORIGIN` 渲染）。该层直接提供 SPA 静态 HTML，不经过 Go 中间件，因此头必须在这里下发：

- **CSP**（集中 map `$yaji_csp`，静态 location 显式重复 `add_header`；反向代理 location 继承 server 级、不覆盖 app 自己下发的 CSP，避免 OAuth 授权页二次交集）：
  `default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-src 'self' ${YAJI_PREVIEW_ORIGIN}; form-action 'self'; manifest-src 'self'`
  - `YAJI_PREVIEW_ORIGIN` 由部署注入（**dev compose 取 `YAJI_DOCKER_PREVIEW_BASE_URL`，release compose 取 `YAJI_PREVIEW_BASE_URL`**）；实测 `https://preview.example.test` 时 `frame-src 'self' https://preview.example.test`，不放行任意 `https:`。
- **HSTS**：仅当 TLS 终止方传入 `X-Forwarded-Proto=https` 时下发（`$yaji_hsts`，空值不发送）；本容器不终止 TLS，不在上层强制 HTTPS 的部署不得启用。共享父域实例不要加 `includeSubDomains`。
- **nosniff / Referrer-Policy / Permissions-Policy(camera,microphone,geolocation,payment,usb)**：server 级 + 静态 location 重复下发。
- 预览站 CSP/frame-ancestors 由 Go 预览服务下发，nginx 不覆盖。
- `/api/` 代理保持 `X-Forwarded-For $proxy_add_x_forwarded_for` / `X-Forwarded-Proto`；后端仅在 `YAJI_TRUSTED_PROXY_CIDRS` 命中时采信 XFF（见 §6）。
- 验收（QA 待跑浏览器 console 无 CSP violation）：`curl -sI https://<host>/ | grep -Ei 'content-security-policy|x-content-type|referrer-policy|permissions-policy|strict-transport'`，对 `/api/auth/session`、`/index.html`、`/assets/*` 抽样；`/healthz` 用 docker-wait/docker-smoke。

## 5. 限流 / 滥用边界（单实例内存令牌桶）

| 桶 | 路径 | 默认 | env |
|---|---|---|---|
| 登录/LDAP | `POST /api/auth/login`、`POST /api/auth/ldap` | 60/min/IP | `YAJI_RATE_LIMIT_LOGIN_PER_MIN` |
| 注册 | `POST /api/auth/register` | 20/min/IP | `YAJI_RATE_LIMIT_REGISTER_PER_MIN` |
| 上传创建 | `POST /api/transfers/uploads` | 240/min/IP | `YAJI_RATE_LIMIT_UPLOAD_PER_MIN` |
| MCP 传输层 | `POST /mcp`（认证前） | 600/min/IP | `YAJI_RATE_LIMIT_MCP_PER_MIN` |
| MCP tools/call | 认证后按账号 | 600/min/账号 | 同上（yajid 注入） |
| OAuth 入口 | `POST /oauth/register`、`POST /oauth/authorize`、`POST /oauth/token` | 60/min/IP | `YAJI_RATE_LIMIT_OAUTH_PER_MIN` |
| Registry/统计查询 | `/api/registry/*`、`/api/packages/*`、`/api/licenses`、`* /stats`、`* /analytics*` | 6000/min/IP | `YAJI_RATE_LIMIT_READ_PER_MIN` |
| 总开关 | — | 开启 | `YAJI_RATE_LIMIT_ENABLED` |

- 超限统一 `429` + `error.code=rate_limited` + `Retry-After`（MCP 的 JSON-RPC error `data.code=rate_limited`），复用既有契约错误码，不新增错误码。
- **单实例进程内**：重启清零、不跨实例共享；GA 口径为单实例，不做分布式限流。实例上限见 `docs/capacity.md`（data-ops）。
- 压测如单 IP 超过读阈值，可在压测环境显式设置 `YAJI_RATE_LIMIT_READ_PER_MIN=0` 关闭该桶（生产禁止为 0 作为默认）。
- 领域配额仍在领域包：上传有效会话上限、Issue/评论 24h 计数（`issues.CheckIssueRateLimit`）等。

## 6. 可信反向代理与真实客户端 IP

- `YAJI_TRUSTED_PROXY_CIDRS`：逗号分隔 CIDR；**仅当 `RemoteAddr` 命中该列表时才解析 `X-Forwarded-For`**（右→左跳过可信代理，取第一个不可信跳；全链可信取最左跳）。不命中则完全忽略 XFF，防伪造来源绕过限流/幂等/统计去重。
- 默认值：`127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16`（本机 + docker/RFC1918 反代开箱可用）。显式 `YAJI_TRUSTED_PROXY_CIDRS=none` 关闭信任；生产按实际反代网段收紧（如仅 nginx 的 `/32` 或 docker 网段）。
- 该 IP 只用于内存限流 key、幂等匿名 principal 与 analytics visitor HMAC 输入；**不写日志、不落库**。
- 测试：`internal/config/config_test.go TestTrustedProxyClientIP`、`internal/api/security_headers_test.go TestRateLimitTrustedProxyBuckets`。

## 7. OAuth / MCP / admin 边界

- OAuth 2.1 PKCE；token 只存 SHA-256；`/oauth/revoke` 撤销 access/refresh；refresh 复用检测会撤销整个 family；撤销/过期/账号禁用后 Bearer 与 MCP 立即 401。
- **MCP 只接受 Bearer**：MCP 传输层用 `auth.ResolveBearer`（`api.MCPAuthenticator`），Web Cookie 会话/角色不得用于 MCP；工具 scope 只来自 `oauth_tokens.scope`。admin 工具要求「token 含 `yaji:admin`」且「账号 role=admin」双条件。
- **OAuth grant 交集**：授权页/同意只接受浏览器 Cookie 会话（Bearer 不能代表用户批准）；grant = 请求 scope ∩ 客户端注册 scope ∩ 会话可授予 scope（admin 还需管理员角色）；`/oauth/token` 与 refresh 再次与客户端注册 scope 取交集，防止历史授权/事后收窄越权。
- **授权页同意/拒绝与 CSP**：授权页脚本以同源 `fetch` 提交（显式 `X-Yaji-Consent-Mode: navigate`），服务端返回 `200 {"redirect_url": ...}`，页面再用 `window.location.assign` 做顶层导航；未启用脚本时仍提交普通表单并得到 302（CLI/验收脚本语义不变）。原因：Chrome 对 `form-action 'self'` 的检查覆盖表单提交的 302 重定向目标，跨端口 loopback callback（`localhost:8000` 对 `localhost:18080`）会被整单拦截；本方案不放宽 CSP。测试：`internal/oauth/consent_test.go`、`internal/api/integration_oauth_consent_test.go`；真实浏览器回归 `scripts/oauth-consent-browser.mjs`（Chrome CDP，断言无 CSP violation 且 `form-action` 未放宽）。
- **OAuth 入口限流**：动态注册、授权登录/同意、token 兑换按客户端 IP 限流（`YAJI_RATE_LIMIT_OAUTH_PER_MIN`，默认 60/min），超限 429 `rate_limited` + `Retry-After`；授权页 GET 不计入。
- MCP `tools/call` 每次校验工具 scope（`yaji:read|social|feedback|publish|admin`）；scope 不足 `403 insufficient_scope`（JSON-RPC `-32003`）；admin 角色不满足 `403 forbidden`；工具错误不回显秘密。
- **admin break-glass：不实现**。契约明确不提供 break-glass/impersonate/提权后门；未知管理路径 404、未认证管理接口 401、普通用户 403。测试：`internal/api/admin_boundary_test.go TestNoBreakGlassAdminRoutes`。
- 管理员不能编辑作者内容/可见性/默认版/协议/所有权；治理动作全部写审计（who/what/why/result）。

## 8. SSRF / 上传 / 路径 / 日志

- Git 导入：单一 host 白名单（`YAJI_GIT_ALLOWED_HOSTS`，带端口精确匹配；无端口仅 http/https 默认端口）、`AllowInsecure=false` 默认、`file://` 默认拒绝；重定向与子模块受同一白名单约束；**subdir 用 EvalSymlinks 校验真实路径必须在仓库根内**，拒绝“仓库内符号链接指向仓库外/中间分量越界”的根逃逸（`symlink_unsupported`/`invalid_subdir`），不读取仓库外文件；测试 `TestImportSubdirSymlinkEscape`（合成文件）+ `internal/gitimport/gitimport_test.go`。
- 只读镜像：单一 origin 白名单；不跟随非白名单重定向（`TestProxyRedirectWhitelist`）；不转发访客 Cookie/Authorization；响应大小上限。
- 上传/zip：单包 ≤100 MiB、单文件 ≤10 MiB、解压总大小/文件数/路径穿越/重复路径/符号链接均有上限（`internal/artifacts/limits_s01_test.go`、`artifacts_test.go`）。
- 路径穿越：制品路径规范化 + 内容寻址 key；Registry/files、SPA 静态回退均有越界检查与回归测试。
- 日志：结构化字段只含 method/pattern/status/ms/requestId/operationId；访问日志不记 query、完整票据、Cookie、Authorization（nginx 亦有票据脱敏 map）；`TestAccessLogRedaction`。
- 镜像 admin token：`YAJI_MIRROR_ADMIN_TOKEN` 常量时间比较；未配置时 purge 端点 404。
- S3：私桶、不生成公开 URL；对象 key 不含 owner/slug/version；bucket 需保持私有并只授予本实例读写下最小权限（无 list-all/删除桶）。

## 9. 已知限制与残余风险（需 lead/评审接受）

1. 单实例、无 HA/多区域；限流/缓存/本地状态不跨实例。
2. CSP 使用 `'unsafe-inline'`（script/style）：SPA 首帧内联主题脚本与运行时样式需要；残余 XSS 风险由 React 转义 + 无第三方脚本 + `frame-ancestors 'none'` 缓解，后续可用 hash/nonce 收紧。
3. 无 WAF/DDoS 防护、无恶意内容扫描/杀毒；上传内容按不可信处理（sandbox 预览）。
4. 无 break-glass 运维后门；管理员账号丢失只能走数据库/部署侧恢复流程。
5. 内网默认信任 RFC1918 反代网段；若宿主暴露 app 端口给不可信内网，可伪造 XFF 绕过限流（不涉及权限），生产应显式收紧 `YAJI_TRUSTED_PROXY_CIDRS`。
6. intranet 默认 dev 占位秘密仅告警不阻断；生产（public）强制拒绝。发行安装必须替换全部秘密。
7. 无跨实例审计日志外送；日志轮转/保留由部署负责。
8. LDAP TLS 由部署方提供可信 CA；`YAJI_LDAP_ALLOW_INSECURE` 仅测试。
9. **CSP 依赖 frontend 镜像重建 + `YAJI_PREVIEW_BASE_URL` 配置**：nginx 模板与镜像绑定，旧 frontend 镜像不能配新 compose（`/etc/nginx/conf.d` 为 tmpfs 且无模板时站点起不来）；`YAJI_PREVIEW_ORIGIN` 未设置/为空时预览 iframe 会被 CSP 拦截。浏览器 console 无 violation 的实测由 QA 在最终 SHA 完成。

## 10. 依赖与工具链扫描（P4 GA）

**Go 工具链：** 构建/测试使用 Go **1.27.4**（修复 GO-2026-6859/6809/6617/6613/6612/6611/6610/6609/6608/6607/6605/6603/6600/6599 等标准库漏洞）。`make verify` 的本地环境要求 1.27.4+；Docker 构建镜像 `golang:1.27-alpine@sha256:70bd7dde…` 实测为 Go 1.27.4（`docker run --rm --entrypoint go golang:1.27-alpine version`）。

**Go 模块升级（2026-12-02）：**

| 模块 | 旧 | 新 | 修复 |
|---|---|---|---|
| `github.com/jackc/pgx/v5` | 5.7.6 | 5.9.2 | GO-2026-5004（dollar-quoted placeholder SQL 注入） |
| `golang.org/x/text` | 0.30.0 | 0.41.0 | GO-2026-6629/5970 |
| `github.com/aws/aws-sdk-go-v2/service/s3` | 1.88.4 | 1.97.3 | GO-2026-5764（eventstream） |
| `github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream` | 1.7.1 | 1.7.8 | GO-2026-5764 |

- `go mod tidy && go mod vendor` 使用 Go 1.27.4 重新生成；`backend/vendor` 与 `go.sum` 必须一起提交。
- **govulncheck：** `PATH=/tmp/go1.27.4/bin:$PATH govulncheck ./...` → exit 0，`No vulnerabilities found.`（扫描结果中仍有 1 个被导入包/19 个间接模块的 advisory，但调用图不可达；若升级依赖需重跑）。
- **Node 生产依赖：** `pnpm audit --prod` → 0 vulnerabilities（96 个生产依赖）；开发依赖不进入运行镜像。
- **Secret 扫描：** `scripts/ga-security.sh` 的 secret/证据审计 + 仓库私钥/云凭据模式扫描；发布包 `release-build.sh` 拒绝私钥/`.env`/符号链接。无 gitleaks 时以脚本模式扫描并在 GA 证据中如实标记工具缺口；不得把“无工具”写成“已扫描通过”。
- **残余风险：** 依赖 advisory 的调用图判断依赖 govulncheck 版本与模块图；升级模块/工具链后必须重跑并归档输出。Node 审计只覆盖 lockfile 中的生产依赖，不覆盖操作系统包/基础镜像 CVE（基础镜像 digest 固定，发布时另行扫描）。

