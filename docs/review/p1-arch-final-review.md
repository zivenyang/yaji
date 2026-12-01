# P1 架构收敛与旧契约清理终评（task-50）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01
**代码冻结：** 生产内容 `88eaa2d`；证据提交 HEAD `e920dcc`（`88eaa2d..e920dcc` 仅测试/证据/注释/文档）
**最终镜像栈：** `yaji-app:local c0479316a570`、`yaji-frontend:local e14ea3fb9fcc`；project `yaji-p1`、标准端口/无 override/新卷、迁移 1..12、seed 16 作品/19 版本、实例 `yaji-docker`
**依据：** `docs/architecture/policy-kernel.md`、`docs/review/p1-arch-policy-review.md`、`docs/review/p1-arch-task48-review.md`、`docs/review/p1-arch-web-review.md`、`docs/verification/p1-arch/`
**边界：** 未改生产代码，只写 `docs/review/`；不引用 6093923/aa15857 旧 PASS。

---

## 0. 最终结论：**P1 架构收敛 PASS**

- **task-45/46：PASS**：policy 单内核、入口/缓存/暴露/写守卫统一；旧 by-id、quality HTTP/MCP、旧字段/`field_removed` 删除；最终镜像 N2 零写 + FULL 36/0+52/0 已通过。
- **task-47：PASS**：静态守卫 strict（路由差集 0/Cache-Control/无 Can* 直调/无 visibility 授权/旧路由旧字段 0）、真实 PG/RustFS 入口矩阵 diff=0、架构负控 PASS、全量门禁 PASS。
- **task-48：PASS**：0012 删除 quality 行/4 专用列，report 保留；空库/存量/幂等/备份恢复/运行时只读 blobs/manifests 通过。OBS-1（历史 CHECK 枚举保留）、OBS-2（运行时 legacy cleanup dead code）已由 owner 接受并审计注明。
- **task-49：PASS**：Web quality 旧架构/旧字段/旧文案删除，report 入口保留，严格 `unknown_field` 零请求/中英文案/浏览器验证通过。
- **最终门禁：** make verify 0（Web 133/133）、strict e2e **65/0/0/2**、smoke **52/0**、docker-smoke **36/0 + inner 52/0**、隔离集成 **955 PASS/0 FAIL**（Q-01 必跑 31/31、3 LDAP 环境 SKIP）、e2e 负控 5/5、隔离负控 6/6、架构矩阵 diff=0、架构负控 PASS。
- **可交付：** P1 架构收敛 **PASS**；是否需要合并/替换 `main` 由 lead 决定，旧 6093923/aa15857 不可作 PASS 依据。

---

## 1. 策略内核（task-45/46）

| 检查 | 结论 | 证据 |
|---|---|---|
| `internal/policy` 纯包/唯一 Evaluate | **PASS** | Viewer/WorkFacts/VersionFacts/Action/Decision/CachePolicy；EvaluateWork/Version/Bytes/BytesPackage/BytesTicket/Preview/AdminRead/DomainWrite；policy tests PASS。 |
| handler 禁止直调 `workstate.Can*`/`versionpipe` | **PASS** | `TestHandlersMustNotCallDomainCanFunctions` PASS；allowlist 仅纯领域/例外文档。 |
| Cache-Control 只由 policy/httpx 产生 | **PASS** | `TestCacheControlOnlyInPolicyOrHTTPX` PASS；policy 常量：Registry 30s、package dist 60s、preview/ticket/凭证/私有一律 `private,no-store`。 |
| handler 禁止 visibility/moderation 授权比较 | **PASS** | `TestHandlersMustNotAuthorizeByVisibilityOrModeration` PASS；allowlist 仅幂等/审计/审批分支（policy-exceptions.md）。 |
| 入口矩阵一致性 | **PASS** | `TestConformanceMatrix` 独立真实 PG/RustFS PASS；works/包/Registry/MCP/票/预览 diff=0；viewer/版本/状态维度覆盖。 |
| 严格 JSON `unknown_field` | **PASS** | works/version PATCH 旧字段 400 `unknown_field`；`field_removed` 代码/错误码/测试 0；`TestArchUnknownFieldStrictJSON` PASS。 |

## 2. 旧协议/旧契约清理（task-46/48/49）

| 对象 | 结论 | 证据 |
|---|---|---|
| by-id 下载协议 | **PASS 已删除** | MCP 下载票只返回 token URL；`GET /api/transfers/downloads/by-id/dtk_missing` = **404**；`TestArchMCPDownloadTicketTokenURLOnly` PASS。 |
| quality HTTP/MCP/UI/数据列 | **PASS 已删除** | quality todo/track/resolve/admin quality 路由/handler 删除；MCP 旧 quality 工具删除；Web quality tab/API/旧文案删除；DB `quality` 行=0/4 列=0；report 保留。 |
| report dismiss 合法例外 | **PASS 保留** | contract §10.10：`POST /api/feedback/{id}/dismiss` 管理员 report 兜底保留；guard 未禁；注释/`policy-exceptions.md` 已在 `052ee3b` 修正；非管理员 403。 |
| `field_removed`/旧字段 | **PASS 0** | `recommendedVersionId/visibleVersionId/packageSha256/field_removed` 运行时 Go/Web 0；严格路由/静态守卫 PASS。 |
| 旧契约 §2-§9/旧布局运行时 fallback | **PASS** | current-only `docs/api-contract.md` 路由差集=0；旧契约归档 `docs/legacy`；运行时只读 blobs/manifests，旧 `versions/` fallback=0；legacy 工具仅离线。 |

## 3. 迁移/legacy/备份恢复（task-48）

- `TestMigration0012DropsQualityFeedback`/`EmptyDatabase` 独立 PASS（`yaji_review_t48`）：quality 行/4 列删除、report 行/字段保留、空库 0001→0012、二次幂等。
- 0007 存量 → LEGACY CLI 升级 schema=12、旧 versions 对象=0、quality=0/report 保留；`make backup` → `make restore` 新 project 校验 schema12/report1/quality0/列0/旧 versions0/blobs/manifests 一致；恢复实例 works/Registry 200、dist SHA 一致。
- legacy 工具（backfill/migrate-storage/MigrateLegacyVersion）标注一次性、不进入启动/seed/verify；OBS-2 运行时 only-delete dead code 已审计注明。

## 4. Web 旧架构（task-49）

- Studio quality tab/QualityTodoCard/待我处理统计/quality API（meFeedbackTodo/meFeedback/track/resolve/dismiss）删除；report-only Submitted（`myReports`）、work detail “Report this version”、adminReports/dismissReport 保留。
- 旧字段/旧文案 grep=0；`work-patch.ts` 白名单，旧/未知字段在 fetch 前抛 `ApiError(400,'unknown_field')`，zero-fetch test + 浏览器 390 en dark 文案/截图 PASS。
- `pnpm test` 133/133、typecheck/build 0；浏览器 1440/390/320、明暗、中英 Studio 无 quality 入口/旧文案；证据 `/tmp/p1-arch-web-20261201-1854/`（汇总副本 `docs/review/evidence/p1-arch-task49-final-summary.json`）。

## 5. 最终门禁（独立复跑/核对）

| 门禁 | 结果 | 证据 |
|---|---|---|
| 静态守卫 strict | **PASS**；`TestServerRoutesMatchContract`、`TestLegacyRoutesAndFieldsRemoved`、`TestGuardSelfTest` PASS；路由差集=0 | `/tmp/t50-arch-static.log`；`docs/verification/p1-arch/final-verify.log` |
| 入口矩阵 | **PASS**；`TestConformanceMatrix` 独立真实 PG/RustFS diff=0 | `/tmp/t50-matrix.log`；`verify-architecture.log` |
| 架构负控 | **PASS**；静态守卫/矩阵断言可失败 | `/tmp/t50-arch-negctl.log` |
| 全量 API | **PASS**；独立 `go test ./internal/api -count=1` exit0（ok 45.286s） | `/tmp/t50-full-api.log` |
| make verify | **PASS/exit0**；Go 全过；Web 133/133 + typecheck/build | `final-verify.log`；reviewer 独立 Web `/tmp/t50-web-test.log`/typecheck |
| strict e2e | **PASS 65/0/0/2（67 项），exit0**；仅白名单 N09.5/N10.5；62 工具/旧 quality/by-id 断言 | `/tmp/t50-e2e.log`；`docs/verification/p1-arch/e2e.log` |
| smoke | **PASS 52/0** | `docs/verification/p1-arch/smoke.log` |
| docker-smoke FULL=1 | **PASS 36/0，inner 52/0** | `/tmp/t46-review-full.log`；`docs/verification/p1-arch/docker-smoke.log` |
| N2 错实例 | **exit 2 / ISOLATION_INSTANCE_MISMATCH，零登录/写** | `/tmp/t50-n2.log`；`docker-final-evidence.md` |
| isolated full integration | **exit 0；955 PASS/3 LDAP SKIP/0 FAIL；Q-01 必跑 31/31** | `final-integration.log`；`integration-runs/final-arch-full3-111325/` |
| e2e 负控/隔离负控 | **5/5、6/6** | `e2e-negative.log`、`isolation-negative.log` |

最终栈核对：schema_migrations=12；`feedback quality=0/report=1`；quality 四列=0；旧 by-id 404；model/seed 无旧字段；镜像 ID 与冻结代码对应。

## 6. 已知限制/显式裁决（不阻塞架构 PASS）

1. **OBS-1**：`feedback.kind/status` 历史 CHECK 保留 quality/tracking/resolved 枚举（不可达兼容值）；0012 不收紧，P2 reports 替换时删除，已审计记录。
2. **OBS-2**：运行时 `cleanupVersionObjects` 仍用旧 `PackageKey/FileKey` 做清理 Delete（不读取/不 fallback）；属 legacy cleanup dead code，归 api owner 后续删除/标注，已在 `schema-removed.md` 明确。
3. **report dismiss**：`POST /api/feedback/{id}/dismiss` 是 contract §10.10 的 report 兜底，**不是**旧 quality 路由；注释/文档已修正，保留合法。
4. P2/P3：Issues/举报/通知、break-glass、镜像 proxy/sync 等按架构计划后续；不在本架构终评冒充完成。
5. 本终评仅覆盖 `p1-arch` 架构收敛；`main` 合并/替换由 lead 决定，旧 6093923/aa15857 PASS 不复用。

## 7. 签署

**P1 架构收敛 PASS。** task-45/46 策略内核与旧协议清理、task-47 验证架构、task-48 旧数据/legacy 收口、task-49 Web 旧架构清理均通过；最终镜像/矩阵/门禁/负控全部通过（OBS-1/OBS-2 为已接受非阻断项）。未改生产代码，只写 `docs/review/`。

**签署：** agent-1，2026-12-01，task-50。
