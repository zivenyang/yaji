# task-45/46 复评：策略内核 + 旧协议删除（p1-arch）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01
**基线：** p1-arch（HEAD `432f9eb` + task-45/46 未提交改动）
**范围：** task-45（策略内核/入口收敛/严格 JSON/quality HTTP 删除）与 task-46（架构收敛/旧协议删除）；不构成架构整体终签。

## 结论

**task-45 PASS；task-46 PASS（代码/门禁 + 最终镜像终验）。**

### 独立复跑

```bash
cd backend
go build ./... && go vet ./...      # 绿
go test ./internal/api ./internal/architecture ./internal/policy -count=1
# ok api 77.142s / architecture 0.303s / policy 0.765s
go test ./internal/... -count=1     # exit 0，全部 internal 包 ok
YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -run TestServerRoutesMatchContract -count=1 -v
# PASS（server.go 与 docs/api-contract.md 完整路由差集=0）
```

独立真实 PG/RustFS 库 `yaji_review_t46` / bucket `yaji-review-t46`；日志 `/tmp/t46-targeted.log`、`/tmp/t46-internal-all.log`、`/tmp/t46-routes.log`。

### task-45 DoD

| 检查 | 结论 | 证据 |
|---|---|---|
| `internal/policy` 纯包/唯一 Evaluate | **PASS** | `policy.go` 定义 Viewer/WorkFacts/VersionFacts/Action/Decision/CachePolicy；`Evaluate*` 覆盖 read/bytes/preview/package/ticket/admin/domain write；policy tests PASS。 |
| handler 不再直调 `workstate.Can*`/`versionpipe` | **PASS** | `TestHandlersMustNotCallDomainCanFunctions` PASS；grep 仅注释/allowlist。 |
| Cache-Control 只在 policy/httpx | **PASS** | `TestCacheControlOnlyInPolicyOrHTTPX` PASS。 |
| visibility/moderation 授权比较清理 | **PASS** | `TestHandlersMustNotAuthorizeByVisibilityOrModeration` PASS；allowlist 仅幂等/审计分支（policy-exceptions.md）。 |
| 严格 JSON unknown_field | **PASS** | works/version PATCH 旧字段返回 400 `unknown_field`；`field_removed` 代码/错误码/测试清零；`TestArchUnknownFieldStrictJSON` PASS。 |
| quality HTTP 删除、report 保留 | **PASS** | todo/track/resolve/admin quality 路由/handler 删除；report 提交/dismiss/admin reports 保留；`TestArchQualityRoutesRemoved` PASS。 |
| 全量 API/静态/单测 | **PASS** | 上述命令全绿。 |

### task-46 DoD

| 检查 | 结论 | 证据 |
|---|---|---|
| Registry/preview/transfers/MCP replay/idempotency 统一 policy | **PASS** | `TestHandlersMustNotCallDomainCanFunctions` / policy tests / full API PASS；本地 CanDistribute/CanPreview/CanRead 直调清零。 |
| 缓存分层 | **PASS** | policy 常量：Registry 30s、package dist 60s、preview/ticket/私有一律 private,no-store；policy tests + conformance matrix PASS。 |
| 旧 by-id 下载删除 | **PASS** | `TestArchMCPDownloadTicketTokenURLOnly` PASS：MCP 票只返回 `/api/transfers/downloads/{token}`，无 `downloadId/by-id`。 |
| quality MCP/HTTP 删除、report 工具保留 | **PASS** | `TestArchMCPToolNamesCurrentOnly` PASS：旧 quality feedback 工具/旧反馈工具删除；`yaji_submit_report`/`yaji_list_my_reports`/`yaji_get_feedback`/`yaji_list_reports`/`yaji_dismiss_report` 保留；tools count 62（task note）。 |
| 旧字段/旧错误码清理 | **PASS** | `TestArchServerRoutesCurrentOnly`、`TestArchUnknownFieldStrictJSON`、`TestLegacyRoutesAndFieldsRemoved` PASS；严格路由差集=0。 |
| 矩阵/一致性 | **PASS** | `TestConformanceMatrix` PASS（真实 PG/RustFS）。 |

## 非阻断观察

1. **`/feedback/{id}/dismiss` 例外可接受**：contract §10.10 明确 report 兜底保留 `POST /api/feedback/{id}/dismiss`；`TestArchQualityRoutesRemoved` 保留 dismiss（非管理员 403）而 quality todo/track/resolve 均 404。**建议修正注释/审计文档**：测试注释仍写“不再提供 .../dismiss”，`docs/architecture/policy-exceptions.md` 的“明确不在例外内”旧路由列表仍把 `dismiss` 列为旧路由；实际 guard 未禁止且 contract 保留，需把 dismiss 明确标为 report 例外，避免下一轮误删。
2. **路由差集测试默认 skip**：`TestServerRoutesMatchContract` 仅在 `YAJI_ARCH_STRICT_ROUTES=1` 时运行（默认跳过）；本次 strict 独立 PASS，但标准 `make verify` 是否始终设置该 env 需确认/接入 task-47 门禁，避免默认门禁漏检。
3. **task-46 最终 Docker 镜像终验已通过**：从冻结内容 `88eaa2d`（HEAD `052ee3b` 仅注释/文档）重建新栈，镜像 `yaji-app:local c0479316a570`、`yaji-frontend:local e14ea3fb9fcc`，project `yaji-p1`、标准端口/无 override/新卷、迁移 1..12、seed 3 用户/16 作品/19 版本、`feedback quality=0/report=1`、实例 `yaji-docker`。我独立复跑：N2 错实例 `wrong-instance` → **exit 2 / ISOLATION_INSTANCE_MISMATCH**（零登录/写）；正确 `YAJI_SMOKE_FULL=1` → **exit 0，外层 36/0，内层 yaji-smoke 52/0**；`GET /api/transfers/downloads/by-id/dtk_missing`=404。证据 `/tmp/arch-docker-evidence/`、`docs/verification/p1-arch/docker-final-evidence.md`；reviewer 独立 `/tmp/t46-review-n2.log`、`/tmp/t46-review-full.log`。**最终镜像 caveat 关闭。**
4. 注释/文档 nit 已由 `052ee3b` 修正：`TestArchQualityRoutesRemoved` 注释与 `policy-exceptions.md` 明确 report dismiss 为 contract §10.10 保留例外；quality todo/track/resolve/by-id 仍删除。
4. `internal/architecture` 的 allowlist 与 policy-exceptions 需保持一一对应；当前 cache/domain/visibility 例外有文档，但 dismiss 口径需按 #1 修正。

## 签署

- **task-45：PASS**（策略内核实装/入口收敛/严格 JSON/quality HTTP 删除/全量 API 与静态守卫通过）。
- **task-46：PASS（代码/门禁 + 最终镜像）**。旧协议/旧字段/quality 工具删除与 policy 统一已通过；最终镜像 N2 零写 + FULL docker-smoke 36/0+52/0 通过；dismiss 属 report 合法例外，注释/文档已在 `052ee3b` 修正。
- 本文件不构成架构整体终签；需最终镜像终验、task-47 门禁接线和 task-48/49 等联合复评。
