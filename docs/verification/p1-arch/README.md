# P1 架构收敛验证证据（task-47）

代码：分支 `p1-arch`（基于二轮 PASS `aa15857`）；目标契约 `docs/architecture/policy-kernel.md`。旧 PASS 不复用。
实现范围：只新增测试/脚本/Makefile/文档；不改生产业务包/policy。

## 1. 静态守卫（`backend/internal/architecture`）

命令：`cd backend && go test ./internal/architecture -count=1`

覆盖：
- `Cache-Control` 仅允许 `internal/policy`、`internal/httpx`；例外（协议层固定 no-store）显式 allowlist：
  `internal/oauth/oauth.go`、`internal/mcp/handler.go`（文件内注明理由）。
- handler 禁止直接调用 `workstate.CanReadWork/CanDistribute/CanPreview`、`versionpipe.PubliclyExposable`；仅 policy
  与纯领域规则库内部组合允许（`workstate/exposure.go` 显式 allowlist）。
- handler 禁止直接比较 `visibility/moderation` 做授权（AST 检查 if 条件中的状态枚举比较）。
- `server.go` 的 `/api` 路由集合与 `docs/api-contract.md` 路由表差集必须为 0。
- 旧路由（`/api/transfers/downloads/by-id/`、`/api/me/feedback/todo`、`feedback/{id}/track|resolve|dismiss`、
  `/api/admin/quality`）与旧字段（`recommendedVersionId`/`visibleVersionId`/`packageSha256`/`field_removed`）
  在运行时 Go/Web 源码出现即失败；迁移/legacy 目录显式 allowlist。
- 自测 `TestGuardSelfTest` 在临时目录注入违规并断言守卫能失败（负控）。

### RED 基线（2026-12-01，policy 尚未落地/迁移中）

`go test ./internal/architecture` 当前失败（预期红，等待 agent-2 policy 迁移）：

- （初版 RED，policy 迁移前）Cache-Control 8 文件、直接领域调用 9 文件、visibility 授权 4 文件、路由差集 10+1、旧路由/字段多处。
- **当前收敛中 RED（policy 已落地，剩 agent-7/2/契约收尾）**：
  - Cache-Control：`registry/handlers.go`（agent-7 切换中）；
  - 直接领域调用：`packages/exposure.go`（应改用 policy/versionpipe 纯函数）；
  - visibility 授权：`api/works_access.go`、`preview/server.go`（agent-7 切换中）；
  - 路由差集：server 未文档化 licenses/packages/git-import/oidc/enable（契约需补）；文档仍有旧 feedback 路由
    （`/api/me/feedback/todo`、`/api/feedback/{id}/track|resolve|dismiss`）与 admin withdraw 未注册 -> 待代码/契约同步；
  - 旧字段/旧路由：`works_handlers.go` 注释含 `field_removed`；`server.go` 仍注册 `/feedback/{id}/dismiss`（agent-2 清理中）。
- 已收敛：works/packages/feedback/admin 等 Cache-Control/领域调用/visibility 授权已通过；QA 工具（smoke/e2e）
  已改为严格 JSON `unknown_field` 断言；`cmd/yaji-smoke` 旧字段负向断言已显式 allowlist。
- 矩阵 RED 首跑：`red-matrix2-105414`，首个 diff 为 stranger 读取 Registry manifest 返回 public 缓存（应为 private,no-store），
  属 agent-7 待切换的 registry 入口；矩阵继续保留为最终 GREEN 门禁。
- 自测/负控：`TestGuardSelfTest` PASS；`scripts/p1-arch-negative-controls.sh` PASS（守卫可失败）。

## 2. 入口一致性矩阵（`backend/internal/api/conformance_matrix_test.go`）

命令（一次性隔离 PG+RustFS）：
```
YAJI_TEST_ISOLATION=1 bash scripts/p1-arch-matrix.sh
```
矩阵维度：
- 作品状态：公开 active / 公开 archived / 公开 taken_down / 私有；
- 版本状态：published / withdrawn / quarantined / ready / 法务未确认冲突 / scan blocked；
- viewer：匿名 / 登录非 owner / owner / admin / agent read / agent admin（真实 OAuth scope）；
- 入口：works 详情/固定版/文件、包 API 元数据+dist、Registry manifest+dist、MCP `yaji_get_work`、
  下载票据（签发+兑换）、预览票据；
- 断言：元数据/字节/预览布尔结论交叉 diff=0；错误码类别；`Cache-Control`/`Vary`（匿名 public max-age=30；
  owner/admin/agent/含特权字段 private,no-store + Vary Cookie,Authorization；拒绝响应不得公共缓存）。
- 自测 `TestMatrixDiffDetectorSelfTest` 证明矩阵断言可失败。

### RED 基线

首次隔离矩阵运行（`red-matrix-104957`）在 fixture 阶段发现治理 API 中间态问题（admin 单版隔离 403），
已改为直接注入 DB 状态以聚焦策略一致性；待 agent-2 policy API + handler 迁移完成后重跑转绿。
当前工作区正由 agent-2 迁移 handler（并发 WIP 曾使 `go vet ./internal/api` 短暂失败），不在 WIP 上定论。

## 3. 门禁接线

- `make verify-architecture`：静态守卫 + （`YAJI_ARCH_MATRIX=1` 时）隔离矩阵；
- `make verify`：已并入静态守卫（`go test ./internal/architecture`）；
- `scripts/p1-arch-negative-controls.sh`：静态/矩阵断言负控；
- `scripts/p1-arch-matrix.sh`：一次性 PG/RustFS 上跑矩阵，日志在
  `docs/verification/p1-remediation/integration-runs/<runId>/`。

## 4. 最终 GREEN（2026-12-01 11:08Z，task-45/46 收口后）

命令与原始结果（/tmp 日志同步保留）：

| 门禁 | 命令 | 结果 |
|---|---|---|
| 静态守卫（严格路由） | `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | **PASS**；路由差集=0（含 Registry/正文路由/通配/多备选解析）；旧路由/旧字段=0；自测 PASS |
| verify-architecture（含矩阵） | `YAJI_ARCH_MATRIX=1 YAJI_TEST_ISOLATION=1 make verify-architecture` | **PASS / exit 0**；矩阵 `TestConformanceMatrix` PASS 3.53s；日志 `docs/verification/p1-arch/verify-architecture.log`；隔离栈日志 `docs/verification/p1-remediation/integration-runs/make-arch-matrix-110750/` |
| 架构负控 | `bash scripts/p1-arch-negative-controls.sh` | **PASS**：静态守卫可失败（临时目录注入 Cache-Control/Can*/visibility/旧路由）、矩阵 diff 断言可失败（特权 public 缓存/权限错误） |
| make verify | `make verify` | **PASS / exit 0**：Go vet/build/test + 架构静态守卫（strict routes）+ Web 133/133 + typecheck + build；日志 `/tmp/p1qa/arch-verify2.log` |
| 契约路由 | 新 P1-only `docs/api-contract.md` vs server.go+registry | 差集 0（likes 按 lead 裁决 POST-only；report dismiss 保留；旧 feedback/quality/by-id 路由已删） |

矩阵覆盖（真实一次性 PG+RustFS）：作品 public active/archived/taken_down/private × 版本 published/withdrawn/
quarantined/ready/法务冲突/scan-blocked × viewer 匿名/登录非 owner/owner/admin/agent read/agent admin ×
works 详情-固定版-文件/包 API/Registry/MCP get_work/下载票（签发+兑换）/预览票；结果 **diff=0**。

工具名同步：smoke/e2e 已按 62 工具契约断言 `yaji_submit_report`/`yaji_list_my_reports`/`yaji_get_feedback`/
`yaji_list_reports`/`yaji_dismiss_report`，并断言旧 feedback 工具名不存在；`cmd/yaji-smoke` 旧字段负向断言显式
allowlist（QA 工具，不兼容旧协议）。

## 5. 待办（不阻塞架构门禁）

- Docker 镜像需从本 SHA 重建后重跑 smoke/docker-smoke/strict e2e（lead/agent-7 安排）；
- reviewer 用新 SHA 独立复跑静态+矩阵+负控并签署；
- 旧契约历史材料仅保留 `docs/legacy/`。


## 6. 最终门禁（2026-12-01 11:13Z，冻结生产 88eaa2d；HEAD 811dfa9 仅文档）

栈：`yaji-p1` 从冻结代码重建；镜像 `yaji-app:local c0479316a570`、`yaji-frontend:local e14ea3fb9fcc`；
标准端口/新卷、迁移 **1..12**、seed 16 作品/19 版本、实例 `yaji-docker`。

| 门禁 | 原始结果 | 证据 |
|---|---|---|
| make verify | PASS / exit 0；Go 全过；Web 133/133 + typecheck + build；含架构静态守卫（strict routes） | `final-verify.log` |
| strict e2e（新栈） | **PASS 65 / FAIL 0 / PEND 0 / SKIP 2（67 项）**；67 条动作证据；62 工具/old quality/by-id 断言 | `e2e.log` + `e2e/` |
| e2e 负控 | 5/5 按预期非零 | `e2e-negative.log` + `e2e-negative/` |
| 隔离负控 | 6/6 拒绝共享/未授权目标 | `isolation-negative.log` |
| smoke（新栈） | PASS 52 / FAIL 0 | `smoke.log` |
| docker-smoke（FULL=1，新镜像） | PASS 36 / FAIL 0（内含 yaji-smoke 52/0） | `docker-smoke.log` |
| isolated full integration | **PASS / exit 0**；Q-01 必跑 31/31，PASS=955，SKIP=3（LDAP 环境型白名单），FAIL=0 | `final-integration.log` + `docs/verification/p1-remediation/integration-runs/final-arch-full3-111325/run.log` |
| 架构静态+矩阵 | PASS（strict routes 差集 0；矩阵 diff=0 3.53s） | `verify-architecture.log` |
| 架构负控 | PASS（守卫/矩阵断言可失败） | `/tmp/p1qa/arch-neg2.log` |

修复闭环：首次 isolated 集成因 `TestNameClaimTx` 夹具 FK/并发 TRUNCATE 失败（agent-3 改为事务+回滚+唯一后缀后复跑绿）；
`scripts/agent-e2e-transfer.py` 的 get 已从 by-id 旧协议改为 capability token URL。
