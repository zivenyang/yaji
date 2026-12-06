# 雅集兼容性政策（GA 冻结基线）

**状态：** P4 GA 候选冻结稿（2026-12-02）。**生效条件：** P4 最终门禁通过、独立 reviewer 在最终 SHA 签署后生效。**原则：** GA 后契约冻结；破坏性变更必须升协议版本并附迁移/评审，**不为 pre-GA 客户端保留兼容层或双写**（设计 §1.6/§5.3/§7.1）。

**事实源优先级：** 代码（`backend/internal/api/server.go`、`internal/policy`、`internal/registry`、`internal/mcp`、`internal/preview`、`internal/mirror`、`backend/migrations/`）+ 本目录契约文档。冲突时以代码与 `docs/api-contract.md` 为准，P4 修文档/测试对齐，不反向改契约。

## 1. GA 定义

P4 的成功标准是**可安全运营、可升级、可恢复、契约冻结**，不是新增功能。GA 完成必须同时满足：

1. **契约冻结：** 本文件 §2 全部基线有 golden/contract 测试，旧字段/旧路由/旧 MCP 工具零出现（legacy/迁移/历史文档除外）。
2. **可升级：** 空库 0001→head、P1/P2/P3 存量→P4 升级、失败可回滚/可重试、迁移 dry-run 零写；迁移 head 冻结。
3. **可恢复：** PostgreSQL + RustFS + 配置引用的一致备份，恢复到全新实例后 P2/P3 表/对象/统计/权限核对通过。
4. **可运营：** `/healthz` 覆盖 DB/S3/worker/mirror；清理/迁移/备份/失败作业可见；安全基线、容量表、incident/runbook 完成。
5. **安全：** 无 P0/P1 未修复安全缺陷；弱默认值/头/Cookie/CSRF/scope/限流/SSRF/zip bomb/日志脱敏有回归测试；依赖/secret 扫描通过。
6. **门禁：** `make verify`、架构守卫 + strict routes、隔离集成、`make smoke`/`docker-smoke`、P3 严格 e2e、P2 e2e/镜像回归、迁移矩阵、备份恢复、容量压测、全新部署+升级+回滚、浏览器矩阵全部有真实证据；SKIP/未跑不算通过。
7. **签字：** 独立 reviewer 在最终 SHA 复跑/抽样核验并 APPROVE；残余风险文档化且有接受人。

## 2. 冻结基线（GA 后不得静默破坏）

### 2.1 HTTP API 与错误语义

- **协议：** 同源 JSON API `/api`；OAuth 2.1 PKCE；MCP Streamable HTTP `POST /mcp`；独立预览 `/pv/{ticket}/{path...}`；只读 Registry `/api/registry`；独立镜像服务。
- **认证：** Web `yaji_session` Cookie + CSRF `X-CSRF-Token`；Agent Bearer；scope `yaji:read|social|feedback|publish|admin`。MCP `tools/call` 每次校验 scope。
- **严格 JSON：** `POST/PATCH` 未知字段 `400 unknown_field`；不做旧字段识别/转换。
- **分页：** 通用 `limit` 1–100（默认 20）+ `cursor`；`{items,nextCursor?}`；非法游标 `400 invalid_cursor`。端点可声明更严格上限：发现流 `/api/works` 与用户作品列表默认 24、最大 50；Issue/通知/举报等最大 100（`docs/api-contract.md` §1/§3.1）。
- **缓存语义：** 匿名公开元数据 `public, max-age=30, must-revalidate`；固定版 dist 60s；Registry 30s；票据/owner/admin/统计/CSV/拒绝响应 `private, no-store` + `Vary: Cookie, Authorization`。禁止对可撤销授权使用 `immutable`。
- **错误码集合（冻结）：** `invalid` 400、`unknown_field` 400、`invalid_slug` 400、`invalid_version` 400、`invalid_license` 400、`invalid_cursor` 400、`invalid_range` 400、`slug_taken` 409、`slug_locked` 409、`kind_pending` 409、`kind_mismatch` 409、`legal_confirmation_required` 409、`license_conflict` 409、`secret_detected` 409、`work_archived` 409、`work_taken_down` 410/404、`work_quarantined` 409、`issues_disabled` 409、`issue_locked` 409、`issue_not_found` 404、`report_not_open` 409、`report_not_found` 404、`comment_not_found` 404、`version_not_found` 404、`no_stable_version` 404、`no_prerelease` 404、`no_published_version` 409、`work_published_immutable` 409、`download_disabled` 403、`upload_incomplete` 409、`upload_part_mismatch` 400、`upload_expired` 409、`upload_too_large` 413、`upload_not_found` 404、`file_not_found` 404、`manual_mode_disabled` 409、`insufficient_scope` 403、`method_not_allowed` 405、`rate_limited` 429、`invalid_state` 409、`internal` 500；镜像 `origin_unavailable` 502、`mirror_integrity_error` 502、`invalid_mirror_token` 401。
- **Cookie/安全头：** 会话 HttpOnly/Secure(按部署)/SameSite=Lax；CSRF Cookie 可读但写请求必须校验；CSP/nosniff/Referrer-Policy/HSTS(HTTPS public) 为 GA 安全基线的一部分。
- **删除的旧契约（永久）：** 旧 `recommendedVersionId`、`visibleVersionId`、`packageSha256`、`packageFilename`、`packageContentType`、`storagePrefix`、收藏 `versionId`、`feedbackSubmitted`、旧审批 `202` 公开语义；`/api/transfers/downloads/by-id/{id}`、quality 工作流、旧 feedback 举报兜底、`/api/admin/quality`、旧 `versions/<verId>/...` 运行时读取、旧 MCP feedback 工具/别名。

### 2.2 MCP 工具与 scope

- **工具清单以 `tools/list` 为唯一事实源**；P4 golden 测试冻结工具名、描述语义、scope、inputSchema 必填字段、`readOnlyHint` 分类。
- **scope 映射：** `read`（`yaji_get/list/search/resolve/whoami` + P3 统计读）；`social`（点赞/收藏/关注）；`feedback`（Issue/评论/举报）；`publish`（作品/版本/上传/治理所有者动作）；`admin`（管理员治理/报告/镜像状态）。不得把 admin 动作降级为 publish/read。
- **结果形状：** 业务错误 `{isError,code,nextSteps?}`；`tools/call` 的 `arguments` 按 `inputSchema` 校验结构，未知字段 `unknown_field`、类型/必填/嵌套结构不符 `invalid_params`，都用 `isError:true` 表达（MCP 传输层仍 HTTP 200）；枚举/长度/范围等值域仍由业务 handler 返回与 HTTP 一致错误码；未知工具、无效协议版本等传输层错误才走 JSON-RPC error。失败给可执行 `nextSteps`。
- **删除的旧工具（永久）：** `yaji_get_feedback`、`yaji_submit_feedback`、`yaji_list_my_feedback`、`yaji_dismiss_report`、quality 工作流工具、`yaji_bookmark_version`、`yaji_admin_withdraw_version` 等旧名；不保留别名/按 kind 映射。

### 2.3 Registry `yaji-registry/v1` 与制品

- **端点：** `/api/registry/.well-known`、`/catalog?cursor&since`、`/packages/{owner}/{slug}`、`/{versionOrTag}`、`/{version}/dist`、`/{version}/files/{path...}`；`X-Yaji-Protocol: 1`；ETag/条件请求；只读。
- **schema：** `yaji-registry/v1` packument/manifest；`yaji/package-manifest/v1`；确定性 tarball 格式 `tgz-v1`（排序/mtime 归一/权限归一/固定 gzip 头，同文件集合同 `dist_sha256`）。
- **可见性：** private 404、takedown 410/404、quarantined/withdrawn 不可分发；不提供公共 `/blobs/{hash}`；takedown 后按版本作用域停止分发。
- **镜像：** proxy/sync 只复制公开 Registry 数据；不复制 DB/用户/社交/统计/私有内容；不转发 Cookie/Authorization；purge 使用 Bearer `YAJI_MIRROR_ADMIN_TOKEN`（未配置 404）；dist 校验 SHA-256，损坏 502。
- **包标识：** `@owner/slug`；slug 小写/合法字符/唯一/首次发布后锁定；SemVer 2.0 优先级；`latest` 只指正式版，`next` 指预发布；精确版不回落；`defaultVersionId` = 已发布正式版最高 SemVer，`latestVersion` = 已发布最高 SemVer（含预发布）。
- **摘要：** `digest`（规范化文件清单）与 `dist_sha256`（tarball）都稳定；原始上传不长期保留。

### 2.4 配置与部署契约

- **配置键只增不删：** 现有 `YAJI_*` 键名/语义冻结；新增键必须有默认值或明确必填校验；删除/改义需升版本并写迁移/发布说明。GA 冻结清单由 `docs/p4-contract-inventory.md` 与 `yajid` 配置加载测试共同守卫。
- **部署拓扑：** 主站与预览站不同 origin；Registry 只读；镜像独立服务；单实例（无 Redis/OLAP/多区域/HA）。
- **安全默认：** public 模式拒绝弱 secret/占位值；HTTPS origin + Secure Cookie；S3 bucket 私有；镜像 admin token 不默认为空启用；LDAP 默认关闭且 ldaps。
- **数据卷：** PostgreSQL/RustFS 为持久状态；应用镜像可替换；升级必须以备份先行。

### 2.5 DB 迁移

- **head 冻结：** P4 GA 基线为 `0016_p4_retention`；候选远程 MCP 新增只增迁移 `0017_remote_mcp`（OAuth resource、上传模式/完成/消费、upload_slots/upload_grants/upload_orphan_objects、notification_outbox）。所有已应用版本（含 `0016`/`0017`）不可改写，校验和/文件名不可变。
- **规则：** 迁移只增/幂等/事务/有超时/有 dry-run/有失败可重试；不得在迁移中删除仍被引用的审计/合规数据；清理走独立命令，不塞进启动迁移。
- **升级路径：** 空库 0001→head；P1→P2→P3→P4→候选存量。只增不代表旧镜像可读新库；候选 `0017` 已应用后旧二进制（内置 head 16）必须拒绝。失败后按实际 head 决定是否可仅回退镜像，否则前滚或用匹配旧镜像的备份恢复到新实例。见[升级与回滚](upgrade-deploy.md#0-两个层次的回滚不要混淆)。
- **squash：** 仅在用户明确批准后执行；P4 默认保留完整链。

### 2.6 审计、事件与隐私字段

- **审计：** `audit` 记录 who/what/why/result/target/operationId/时间；成功、拒绝、失败分开；不得写入秘密/Cookie/Bearer/原始 IP/UA。
- **操作/幂等：** `operations`、`idempotency_keys` 语义冻结；重试返回原结果，不重复写成功审计。
- **统计：** 对外只返回 UTC 日聚合；不返回 `visitor_key`/`actor_id`/IP/UA/原始来源 URL/事件行；原始事件默认 30 天、日聚合 24 个月；CSV 列固定且公式注入防护。
- **通知：** payload 不含举报人身份、internalReason、私有来源、凭据。
- **日志：** requestId/operationId 可关联；敏感字段脱敏；错误响应不回显秘密。

## 3. 变更规则（GA 后）

| 变更类型 | 允许性 | 要求 |
|---|---|---|
| 新增只读端点/字段/工具（向后兼容） | 允许 | 契约文档 + golden 更新 + 兼容性评审；不改变既有字段语义/缓存/错误码 |
| 新增枚举值（客户端可忽略） | 允许 | 文档说明 unknown 处理；不得改变旧值含义 |
| 修改字段语义/默认值/错误码/scope | **破坏性** | 升协议版本（`X-Yaji-Protocol`/schema 版本）+ 迁移 + 发布说明 + 独立评审；不保留旧 shim |
| 删除字段/路由/工具/配置 | **破坏性** | 至少一个 minor 版本的弃用公告；GA 后首个破坏性变更必须走版本化 |
| 数据清理/保留期变更 | 需评审 | dry-run + 备份 + 法务/审计确认；不得删除仍被引用对象 |
| DB 迁移 | 只增优先 | 顺序编号、不可改写；破坏性迁移必须可备份回滚 |

**兼容性测试：** `backend/internal/contracttest`（路由/错误码/MCP/旧契约零出现）+ 架构守卫 + 各入口矩阵；任何 allowlist 放宽需 reviewer 复核。

## 4. 已知边界（GA 接受）

- 单实例；无 Redis/OLAP/多区域/跨实例同步；OIDC 未完整实现（返回真实错误）；完整 Web 镜像、SPA 专用预览、邮件/Webhook、异步恶意扫描、break-glass 私有调查不在 GA 范围。
- 预览/下载票据在 TTL 内可能仍有效；下架/转私/撤回/隔离立即停止新兑换。
- 统计为服务端聚合去重，bot 过滤尽力而为，不用于唯一排序/广告归因。
- RustFS 文件级卷快照与 Docker 卷绑定；非 Docker 对象存储需另做恢复方案。
- 残余风险与接受人见 `docs/ga-checklist.md` §残余风险；未签字不得标 GA。
