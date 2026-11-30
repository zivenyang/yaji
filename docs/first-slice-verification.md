> 注：本文记录第一批验收时点的 30 项 smoke；复审修复后当前脚本为 32 项，新增 MCP 接手/证据入口与传输日志检查，见[复审修复验收记录](review-fix-verification.md)。

# 雅集第一批 · 验收记录

**日期：** 2026-11-29（Asia/Shanghai） · **范围：** 第一批真实链路（固定版 Agent 业务闭环、不可变版本、Fork/预览/撤回、真实 Web 接通）。
**结论：** 本地可验证部分已接通并复跑通过；后续已用本机自定义模型参数完成两条独立跨客户端业务闭环（Claude 使用者→Codex 维护者→Claude 复核；Codex 使用者→Claude 维护者→Codex 复核），未使用官方账号登录；私有传输/断线/首次公开审批的模型实测仍未完成。真实 LDAP/OIDC、生产 Gitea/CA、外部审批、备份恢复与浏览器矩阵仍未完成。

## 1. 环境

| 组件 | 实际版本/地址 |
|---|---|
| 主机 | macOS arm64 |
| Go | 1.27.1 |
| Node / pnpm | v24.19.0 / 10.12.4 |
| PostgreSQL | 16.15（Docker `postgres:16-alpine`，`127.0.0.1:55432`） |
| RustFS | 1.0.7（Docker `rustfs/rustfs:latest`，`127.0.0.1:59000`） |
| 主站/API | `http://127.0.0.1:8088` |
| 独立预览站 | `http://localhost:8089`（不同 host，Cookie 不共享） |
| 本地 Gitea | 1.24（Docker Compose profile，`127.0.0.1:13000`，仅测试源） |
| Claude Code | 2.1.318 |
| Codex CLI | 0.172.0（临时安装于 `/tmp/yaji-codex`） |
| Chrome | 158.0.8127.38（隔离 user-data-dir 走查） |

## 2. 自动化结果

### 2.1 构建、静态检查、单元/集成测试

```text
gofmt -l backend          → 空
cd backend && go vet ./... → 通过
cd backend && go build ./... → 通过
cd backend && go test ./... → 通过
```

真实 PostgreSQL + RustFS 集成测试（专用 `yaji_test` 库、`yaji-test` bucket，结果实际执行，不是 skip）：

```text
TestCanReadWorkAndVersion            PASS
TestValidateTags                     PASS
TestParseDependenciesRejectsNonString PASS
TestExplicitVersionSelectorNeverFallsBack PASS
TestValidationHelpers                PASS
TestFixedVersionImmutabilityAndWithdraw PASS
TestApprovalOneTimeExpiryAndFeedback PASS
TestPermissionsForkAndTickets        PASS
TestIdempotencyAuditAndAccountDisable PASS
TestOAuthPKCERefreshRevokeAndMCP     PASS
TestGitImportFileRepo                PASS
```

覆盖：digest 规范化、ZIP 路径穿越/绝对路径/符号链接/重复/超限、Skill frontmatter、site 单 HTML/SPA、固定版不回退、数据库触发器不可覆盖、审批一次性/过期/自批拒绝、反馈修复版时间校验、私有权限、Fork、票据、幂等与审计、OAuth PKCE/refresh 重放 family 撤销、MCP initialize/tools/scope、Git 导入。

### 2.2 全链路 smoke

在运行中的真实实例上执行 `go run ./cmd/yaji-smoke`，输出：

```text
结果：PASS 30 / FAIL 0
```

覆盖（逐项 PASS）：

1. 实例会话可读；注册临时用户；`mingjing`、`admin` 登录。
2. OAuth 发现元数据；DCR + PKCE + token；MCP 无令牌 401 + `resource_metadata`。
3. MCP initialize / notifications/initialized / tools/list；whoami 与 HTTP 身份一致。
4. 幂等：同 key 同体重放、不同体 409。
5. MCP `create_upload` + HTTP PUT 原始字节 → MCP `create_version`（ready）→ `publish_version`。
6. 首次公开 202 审批 + 管理员批准 + 一次性消费。
7. 发现流与固定版语义（非法 version 404 不回退）。
8. quality 反馈 → 维护者待办 → multipart 新版本 → 旧版仍可取 → 关联更晚修复版并解决 → 提交者看到回复且看不到内部理由。
9. 举报提交 → 管理员处置 → 提交者看不到内部理由 → 内容不被自动撤回。
10. 预览/下载票据；Fork 独立私有；推荐版撤回不回退、旧票据失效、其他历史版仍可取。
11. 权限拒绝记 denied 审计；MCP scope 不足；管理员 OAuth + 治理工具；审批成功审计不重复；最后管理员保护。

`cmd/yaji-seed` 重跑为 `usersCreated=0 worksCreated=0 versionsCreated=0 skipped=10`，证明幂等；seed 写入真实字节并计算摘要。

### 2.3 Web

```text
pnpm typecheck → 通过
pnpm test      → 35 pass / 0 fail
pnpm build     → 通过（仅既有 >500kB chunk 提示）
```

对运行实例执行 30 项 typed-client live 检查，全部 PASS：会话恢复、发现分页、WorkView（推荐版/显式 semver/缺失版本 404 不回退）、版本摘要、Skill 文件只读、依赖、我的私有作品、质量待办、我提交的、admin overview/works/reports/quality/members/audit/jobs/approvals、预览票据 URL 与 CSP。

## 3. 关键不变量实测

| 检查 | 结果 |
|---|---|
| 实际字节与摘要 | `ridge v1.2.0` 下载文件 SHA-256 = `9bc4aa48f6f45512bf4c6578134e3d577f570a53851bf9735eb76302eca3e4de`，与数据库 `package_sha256` 和下载票据一致。 |
| 历史不可覆盖 | 重复上传同 semver → `409 version_conflict`；数据库直接改已发布版本内容 → 触发器 `version content is immutable`。 |
| 固定版不回落 | `?version=` 非法/空 → 404 `version_not_found`；撤回的 `v1.3.0` 固定链接 → 404；同作品 `v1.2.0` 仍 200。 |
| 撤回不回退 | 撤回推荐版 `v1.3.0` 后 `recommendedVersionId=null`；发现流不再列出该作品；没有自动指向 `v1.2.0`。 |
| 旧票据失效 | 撤回前取得的 `v1.3.0` 预览票据，撤回后 → 404；新 `v1.2.0` 票据 → 200。 |
| 私有拒绝 | 未登录访问私有作品详情/文件/预览票据 → 404，不泄露存在性；所有者登录后可预览私有单 HTML。 |
| Fork 独立 | Fork 结果默认私有；源与副本文件 digest 相同（`660b55...`）；未登录访问副本 404；副本不继承历史/互动/验证。 |
| 来源隐私 | Gitea 导入作品公开后，访客只看到 `Git 导入` + commit；仓库 URL 仅所有者可见。 |
| 审批 | 首次公开返回 202 + approvalId，状态不变；管理员批准后置 consumed 并执行；同一审批再次批准 409；发起人不能自批。 |
| 审计 | 成功的创建/发布/解决/撤回/审批有 success；重复版本上传记 failed；越权成员访问管理接口记 denied，且没有成功审计；举报内部理由只对管理员可见。 |
| 合规治理 | 管理员处置举报不撤回内容；提交者看到 `dismissed`，看不到 internalReason；内容固定版仍 200。 |

## 4. 真实客户端连接检查（部分验收）

### 4.1 Claude Code 2.1.318

使用预注册 OAuth 客户端（`http://localhost:61337/callback`）与隔离的 `CLAUDE_CONFIG_DIR`，**没有**使用用户的 Anthropic 模型账号，只完成了对本机雅集实例的 OAuth 授权：

```text
claude mcp login yaji
→ Authenticated with "yaji". Its tools are now available in Claude Code.

claude mcp list
→ yaji: http://127.0.0.1:8088/mcp (HTTP) - ✔ Connected
```

客户端提示过一条 MCP SDK 的 `SEP-2352 stored OAuth credential has no issuer stamp` 警告；连接仍成功，这是客户端凭据存储/issuer 绑定的已知兼容提示，不应视为本实例通过 SEP-2352 隔离验收。检查后已执行 `claude mcp logout` 清理。

**后续：** 已用本机客户端和自定义模型参数实际调用 `yaji_*` 工具，完成 Claude Code 使用者 → Codex CLI 维护者 → Claude Code 复核的跨客户端业务闭环；未使用官方账号登录，证据见[双 Agent 端到端验收](agent-e2e-acceptance.md)。

### 4.2 Codex CLI 0.172.0

在隔离的 `CODEX_HOME` 中完成动态注册与 OAuth 登录：

```text
codex mcp login yaji
→ Successfully logged in to MCP server 'yaji'.

codex mcp list --json
→ auth_status: "o_auth"
```

**未完成：** 模型实际工具调用与业务闭环。未在用户真实 Codex 配置/账号中执行。

## 5. 真实本地 Gitea 与预览

- `make gitea` 启动 Compose 管理的 Gitea 1.24（`127.0.0.1:13000`），脚本创建 `yaji/ridge-site` 并推送 `deploy/samples/gitea-dist`。
- 通过 `POST /api/works/{id}/git-import` 导入 `dist` 子目录，解析 commit `360d8f80f7dd32bb08fcb9b3b310ae99a4556d1e`，文件为 `assets/app.js`、`assets/site.css`、`index.html`；发布后预览 HTML → 200，`assets/app.js` → 200 `text/javascript`。
- 来源为 `http` 且通过 `YAJI_GIT_ALLOW_INSECURE=true` 仅本地放行；生产要求 HTTPS + 可信 CA，未验收。

**预览隔离实测（Chrome 158）：**

- 首页发现流 `iframe` 数量 0；作品脚本不在发现流执行。
- 详情页 iframe：`sandbox="allow-scripts"`、`referrerPolicy="no-referrer"`，src 为 `http://localhost:8089/pv/<票据>/index.html`。
- 独立预览响应头包含 `Content-Security-Policy: sandbox allow-scripts; ...`、`Cache-Control: no-store`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`、`ACAO:*`、`CORP: cross-origin`，不设置 Cookie。
- 探针 HTML（私有作品）实测：`fetch('http://127.0.0.1:8088/api/auth/session', {credentials:'include'})` → blocked；`document.cookie` → sandbox 抛错；`localStorage` → sandbox 抛错；iframe 内 `top.location=...` → 主站 URL 保持不变。
- 直接打开无票据资源 → 404；撤回后旧票据 → 404。
- `YAJI_PREVIEW_ENABLED=false` 临时实例：预览路径 404，preview-ticket 404「预览服务已关闭」。
- 直接顶层打开预览地址时，页面脚本仍可把自身导航到包外地址（CSP sandbox 已阻止读取主站 Cookie/存储和访问主站 API，但顶层自我导航不等同于主站权限提升）；已在边界记录中标注。

**未完成：** Firefox/Safari 浏览器矩阵、完整应急停止演练脚本、真实独立预览域名与 TLS、缓存/日志脱敏现场验收。

## 6. 浏览器走查

Chrome 158 桌面（1200px）与 390px 窄屏均走查：

![发现流：真实公开作品与筛选](verification/discovery.png)

![固定版详情：Skill 只读文本、摘要、版本状态](verification/work-detail.png)

![维护者待办：真实反馈与修复版关联](verification/maintainer-todo.png)

![管理后台：真实计数与未接入项标注](verification/admin-overview.png)

![390px 窄屏发现流](verification/mobile-discovery.png)

![详情内嵌独立预览票据 iframe](verification/isolated-preview.png)

- 首页发现流、类型/标签/运行条件筛选、登录。
- 周报速写固定版详情、Skill 只读文本、反馈提交。
- 维护者 Studio：待我处理、开始跟进、关联 v1.2.1、解决；提交者看到回复/修复版链接。
- 管理员：overview、公开作品/版本、审批队列批准、举报处置、成员、审计；jobs/settings 明确未接入。
- 私有作品与未登录访问被拒绝；固定版非法查询提示不回退。
- 窄屏抽屉导航、横向筛选、详情底部操作条可用。

## 7. 本轮发现并修复的问题

1. **后端报告类反馈校验过严**：`expected` 对 report 也强制非空，导致 Web 举报表单被 400 拒绝。已改为 quality 必填、report 可空；smoke 新增第 30 项举报处置回归。
2. **Web 修复版下拉包含更早版本**：只按 published 过滤，未按发布时间晚于被反馈版本过滤；已按服务端规则同源过滤。后端仍会二次校验。
3. **SPA 静态路径**：从 `backend/` 启动时 `web/dist` 相对路径找不到，已由后端向上解析并实测 `/` 与深链 200。
4. **Web 开发端口文档不一致**：统一为 4173。
5. **报告/反馈测试**：smoke 从 29 项扩展到 30 项，覆盖内部理由隔离与不自动撤回。

## 8. 明确未验收 / 下一批阻塞

| 项 | 当前状态 | 需要的现场条件/补验 |
|---|---|---|
| 两款客户端业务闭环 | 一条跨客户端链路已通过；全矩阵未完成 | 用本机自定义模型参数完成 Claude Code 使用者 → Codex CLI 维护者 → Claude Code 复核；每客户端独立全角色矩阵、断开续办等仍未完成。 |
| LDAP / OIDC 登录与绑定 | 端点 501 | 内网 LDAP/OIDC 实例、准入规则、TLS/CA、身份绑定责任人与测试账号。 |
| 生产 Gitea / 内网 CA | 本地 HTTP Gitea 已过 | HTTPS Gitea、内网 CA、只读凭据、断公网执行位置。 |
| 可信独立审批通道 | 仅平台内管理员审批 | 组织审批通道/受信客户端、审批签名或回调、过期与不可复用验收。 |
| 发布委托/角色分权 | 第一批发布仅所有者 | delegation 表与授权范围、撤销、敏感动作重查。 |
| 异步 worker/重试/取消 | 同步导入，jobs 只读 | worker 租约、重试上限、去重、过期暂存清理。 |
| 备份恢复 | 未演练 | PostgreSQL + RustFS + 密钥协调备份，独立实例恢复后核对摘要/预览。 |
| 浏览器与安全矩阵 | Chrome 单浏览器 | Firefox/Safari、跨域嵌入/直接地址/缓存、全实例应急停止演练。 |
| 公网 Git / OAuth 提供商 | 未实现 | GitHub/GitLab 允许源与 GitHub OAuth 适配。 |
| 全文搜索/PDF.js/Office | 未实现 | 按首版后续范围；当前 SQL ILIKE + 标签过滤。 |
| 注册/上传限速与额度 | 未实现 | 开放公网前必须加限速、额度与滥用处置；不能把本地试点限流当作已验收。 |
| 登录审计主体 | 部分 | 登录成功事件在会话建立前写入，actor 为空；目标用户 ID 有记录，下一批补 actor 归属。 |

**不代表首版完成：** 两款真实客户端业务闭环与两种部署环境真实验收未通过；本轮结论仅为「第一批本地可验证链路已接通并可复跑」。
