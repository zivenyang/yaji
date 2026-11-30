# 复审阻塞修复 · 验收记录

**日期：** 2026-11-29 · **基线：** `b657f0a` 之后的本轮修复（后端提交以最终 commit 为准）
**范围：** 审核结论中的 P1 授权/审批/部署/Git/Agent 入口与 P2 制品/下载/收藏回归。
**结论：** P1/P2 均已在代码和可跑环境中修复，并新增失败用例回归；容器栈与 HTTP/MCP smoke 通过。后续已用本机自定义模型参数完成两条独立跨客户端业务链路（Claude 使用者→Codex 维护者→Claude 复核；Codex 使用者→Claude 维护者→Codex 复核），未使用官方账号登录；详见[双 Agent 端到端验收](agent-e2e-acceptance.md)。

## 1. 根本原因与修复

| 审核项 | 根因 | 修复 | 回归证据 |
|---|---|---|---|
| 私有预览随授权失效 | 预览票据只存 `user_id`，服务端不校验签发时的 session/access token；公开票据不区分签发可见性 | `preview_tickets`/`download_tickets` 增加 `session_id`、`access_token_id`、`issued_visibility`；每次请求校验绑定凭证仍有效、同用户；作品转私事务内撤销该作品全部票据；旧票据迁移统一撤销 | `TestTicketBindingAndRevocation`；容器实测私有票据 logout 前后 200→404 |
| 传输凭据进 nginx 日志 | 默认 `$request` 记录完整票据路径/查询串 | 自定义 `log_format` + `map`，uploads/downloads 只记录 `[redacted]`；保留 `[redacted]` 证据 | `scripts/docker-smoke.sh` 新增日志检查，PASS；手工日志确认 upload/download 完整 token 出现 0 次 |
| 治理内部理由越 scope | 只检查账号角色 `IsAdmin`，Bearer 只有 `yaji:read` 也能读取举报内部理由/管理读取 | `internalReason` 与 report/公开 quality 管理员读取都要求 `IsAdmin && HasScope(yaji:admin)`；HTTP/MCP 共用 | `TestGovernanceScopeInternalReason` |
| 审批不能取消/重发 | 无条件复用 pending；已 private 时不取消旧审批；stale 只返回 409 但保留 pending | approvals 增加 `cancelled`；按过期/修订/重提取消旧 pending；private 事务内取消；执行锁定重新校验，stale 同事务置 cancelled；已 public 直接 200 | `TestApprovalLifecycle`；live 重提得到新 ID、旧审批 cancelled |
| Agent 缺少接手/续办 | 无维护者待办、按 ID 查审批、治理撤回、验证证据写入口；内部理由 scope 规则错误 | MCP 新增 `yaji_list_feedback_todo`、`yaji_get_approval`、`yaji_admin_withdraw_version`、`yaji_record_version_evidence`；新增 `version_evidence` 表与 `POST .../evidence`，`VersionView.evidence` 读取；工具 schema/nextSteps 补齐 | `TestAgentEntryPointsAndEvidence`；`yaji-smoke` 新增 MCP 待办和证据检查，32/32 PASS |
| 幂等永久 processing | 占位无租约，进程中断后空结果永久 409 | `idempotency_keys.processing_at`；HTTP/MCP 占位写租约；无结果超 5 分钟原子回收续办，近期仍 409；完成清空 | `TestIdempotencyLease`（HTTP+MCP、旧租约续办、近期 409、operation_id 落库） |
| 容器安全配置不生效 | Compose 写死 `intranet/true/true`，不传预览来源/Git CA，默认主站/预览共用 localhost | 转发 `YAJI_MODE`、`YAJI_PREVIEW_ENABLED`、`YAJI_REGISTRATION_ENABLED`、`YAJI_PREVIEW_FRAME_ANCESTORS`、`YAJI_GIT_CA_FILE`；seed 在 public 跳过；默认预览改为 `127.0.0.1:18081`（主站 localhost，host 隔离）；Git CA 只读挂载 | 下方「部署开关实测」；compose config 与 HTTP 行为 |
| Git 只校验入口 URL | 未限制端口/重定向，AllowInsecure 会关闭 HTTPS 校验 | 严格 host:port（无端口只允许 https 443/http 80）；`http.followRedirects=false`；AllowInsecure 只放行 http；`protocol.file.allow` 仅显式；CA 保留 | `TestValidateURLStrictHostPort`、`TestGitBaseArgsSecurity` |
| MCP remotes 结构被当作通过 | 只检查字段存在 | remotes 必须数组、每项对象含 string type + 合法 http(s) 无凭据 url；packages 数组对象；description/version 类型校验 | `TestMCPRemoteStructureValidation`、`TestMCPRemoteValidStructurePasses`、`TestMCPArtifactSchemaRejectedByAPI` |
| 单 HTML 下载命名为 .zip | 下载统一拼 `Title-Semver.zip`；旧版本无原始文件名 | `work_versions.package_filename/package_content_type` 保存原始名/类型；下载使用它；0003 回填旧单文件上传/Fork；ZIP 仍是 .zip | `TestDownloadOriginalFilenameAndContentType`；live 新单 HTML 返回 `我的页面.html` + `text/html`；回填后 seed ridge 返回 `index.html` |
| 收藏打开推荐版 | 收藏流复用发现流 URL，不带 version | 新增 `saved-feed.ts`：收藏走 `/api/me/bookmarks`，使用固定 versionId/readable；卡链带 `?version=`；撤回/不可用保留并显示原因，不回退 | `web/tests/saved-feed.test.ts`；Chrome 实测链接 `?version=ver_seedweeklynotesv110`、撤回收藏显示「版本不可用」且固定版详情 404/已撤回，不打开推荐版 |

## 2. 自动化结果

```text
make verify
  gofmt/vet/build 通过
  Go 单测通过
  pnpm typecheck 通过
  pnpm test      53 / 53 PASS（含 Agent 接入页新增用例）
  pnpm build     通过（仅既有 chunk 警告）
```

真实 PostgreSQL + RustFS 集成测试（当前 `/Users/.../yaji_test` + `yaji-test` bucket）：

```text
api 包 19 个用例全 PASS，包括：
TestTicketBindingMatchesActor
TestTicketBindingAndRevocation
TestApprovalLifecycle
TestGovernanceScopeInternalReason
TestAgentEntryPointsAndEvidence
TestIdempotencyLease
TestDownloadOriginalFilenameAndContentType
TestMCPArtifactSchemaRejectedByAPI
TestFixedVersionImmutabilityAndWithdraw
TestApprovalOneTimeExpiryAndFeedback
TestPermissionsForkAndTickets
TestIdempotencyAuditAndAccountDisable
TestOAuthPKCERefreshRevokeAndMCP
TestGitImportFileRepo
artifacts: MCP schema + package content type PASS
gitimport: strict host/port + base args PASS
```

容器栈（arm64 Docker Desktop，受限网络使用本地等价镜像 + npm 镜像）：

```text
make docker-smoke
  容器检查 PASS 20 / FAIL 0（含 Agent 接入/llms/接入包静态检查）
  完整 HTTP/MCP smoke PASS 32 / FAIL 0
```

新增容器检查覆盖：传输日志脱敏、预览票据、完整 MCP 待办/审批查询/证据记录。

## 3. 部署开关实测

```sh
YAJI_MODE=public \
YAJI_PREVIEW_ENABLED=false \
YAJI_REGISTRATION_ENABLED=false \
docker compose --profile stack up -d --no-build --force-recreate app frontend seed
```

实际 HTTP 响应：

```json
{"instance":{"id":"yaji-docker","mode":"public","registrationEnabled":false,"previewEnabled":false}}
```

- `POST /api/auth/register` → 403 `registration_disabled`。
- 预览站 `/healthz` → 404；`preview-ticket` → 404「预览服务已关闭」。
- seed 日志 → `YAJI_MODE=public：跳过开发 seed`，退出 0。
- 恢复默认后 session → `intranet/true/true`。

默认 host 隔离：主站 `localhost:18080`、预览 `127.0.0.1:18081`；Chrome 跨 host iframe 正常。Git CA 挂载与 `YAJI_PREVIEW_FRAME_ANCESTORS` 已在 Compose 渲染中确认传入；真实自定义域名/内网 CA 仍需现场验收。

## 4. 手工复验摘要

```text
私有预览：所有者请求 200 → logout → 旧 URL 匿名 404
私有下载：logout 后旧 URL 404
审批：revision 变化后重提得到新 approvalId；旧审批 cancelled；private 后新 pending 也 cancelled
nginx 日志：/api/transfers/downloads/[redacted]、/api/transfers/uploads/[redacted]；完整 token 0 次
下载头：新单 HTML → .html/text/html；旧 seed 单 HTML 回填后 index.html/text/html；ZIP → .zip
收藏：可读收藏 → /works/wk_seedweeklynotes?version=ver_seedweeklynotesv110
      撤回收藏 → 显示「版本不可用」，链接仍带固定 version，不自动开推荐版
```

## 5. 仍未验收（不冒充通过）

- 私有传输/断线/首次公开审批的模型实测；本轮两条跨客户端闭环见[双 Agent 端到端验收](agent-e2e-acceptance.md)。
- 生产 HTTPS/外部反向代理、`COOKIE_SECURE=true`、现场内网 CA、自定义预览域名。
- 真实外部审批通道、LDAP/OIDC、公网 GitHub/GitLab、worker/重试、备份恢复、多浏览器矩阵。
- 容器官方默认镜像：本机 Docker Hub 拉取不稳定，使用参数化等价本地镜像验收；默认官方镜像保留，正常网络需复验。
