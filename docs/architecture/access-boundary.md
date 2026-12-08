# 运行时访问边界（access）

**状态：** 2026-12-08 架构优化落地。核心功能与 HTTP/MCP 契约不变；本文件约束运行时
“谁把身份/数据库行翻译成策略输入”以及“谁可以调用领域状态机”。

## 0. 问题

`internal/policy` 已经是授权结论的唯一来源，但**输入适配**仍分散：

- `api` 内同时存在 `policyViewer` 与 `policyViewerForActor` 两套 actor→viewer 映射；
  Cookie 管理员的 `yaji:admin` scope 在一套里有、另一套里没有，导致 MCP 重放/票据入口
  与管理入口可能得出不同结论。
- `api / registry / preview / packages / notifications` 各自复制 `WorkFactsFrom` /
  `VersionFactsFrom`，新增事实字段时容易漏改。
- `api` 仍保留 `workstateViewer`、`writeWorkstateError` 等旧兼容适配，与 policy 路径并存。
- 上述重复没有静态守卫，属于“改一处、漏三处”的横切风险。

## 1. 决策

新增 `backend/internal/access` 作为**唯一运行时访问适配层**，只做三件事：

1. 认证身份 → `policy.Viewer`（与 `auth.Actor.HasScope` 语义逐项一致）；
2. 数据库行/join 行 → `policy.WorkFacts` / `policy.VersionFacts` / `workstate` 输入；
3. 集中常用读取、票据、包分发、写守卫与公开版本选择，供所有入口复用。

它**不**产生新规则：授权结论仍由 `internal/policy` 给出，状态机仍由
`internal/workstate` 给出。`access` 不直接依赖 HTTP、SQL 或存储，也不感知具体传输。

## 2. 依赖方向

```text
HTTP / MCP / Registry / Preview / Notifications
                    │
                    ▼
                internal/access
                 │          │
                 ▼          ▼
          internal/policy  internal/workstate（纯状态/选择算法）
                 │
                 ▼
        versionpipe / workstate（纯领域规则）
```

边界规则（由 `backend/internal/architecture` 守卫）：

| 规则 | 允许位置 |
|---|---|
| `policy.WorkFactsFrom` / `VersionFactsFrom` / `GuestViewer` / `UserViewer` / `AdminViewer` | `internal/access`、`internal/policy` |
| `workstate.GuardWorkAction` / `GuardVersionAction` | `internal/access`、`internal/policy`、`internal/workstate` |
| `workstate.CanReadWork` / `CanDistribute` / `CanPreview` / `versionpipe.PubliclyExposable` | 既有 policy 守卫（不变） |
| `Cache-Control` | `internal/policy`、`internal/httpx` 或既有显式 allowlist |

新增例外必须在 `docs/architecture/policy-exceptions.md` 登记，并同步 allowlist 与自测夹具。

守卫基于 Go AST 解析 import path 与 selector，因此 import 别名（`import p ".../policy"`）
和 dot-import 不会被漏过；签名中的类型引用（如参数 `policy.WorkFacts`）不视为构造。

## 3. 使用方式

```go
viewer := access.FromActor(actor)          // nil actor → anonymous
work := access.Work(row)                   // model.Work → Policy facts
decision := access.ReadWork(viewer, row)   // 常用读取结论
decision = access.WriteWork(viewer, row, workstate.ActionEditWork)
selection := access.Selection(row, versions) // 公开版本过滤 + default/latest
```

入口只负责：解析请求 → 调用 access/policy → 映射 HTTP 状态/缓存/JSON。
禁止在 handler 内重新拼 `policy.WorkFacts{...}` 或直接调用 `workstate.Guard*`。

## 4. 迁移映射

| 旧实现 | 新实现 |
|---|---|
| `policyViewer` / `policyViewerForActor` | `access.FromActor` |
| `policyWork` / `policyWorkFactsFor` | `access.Work` |
| `policyVersion` / `policyVersionFactsFor` | `access.Version` |
| `workProjection` / `versionProjection` | `access.WorkState` / `access.VersionRef` |
| `registryWorkFacts` / `registryVersionFacts` / `registryViewer` | `access.Work` / `access.Version` / `access.Anonymous` |
| `packages.PubliclyExposableVersions` | `access.PublicExposableVersions` |
| `guardWorkWrite` 内联 policy 分支 | `access.WriteWork` |
| `workstateViewer` / `writeWorkstateError` | 删除；拒绝统一走 `policy.Decision` + `writePolicyError` |

## 5. 明确不做

- **不**把 `internal/api` 整体拆成 handler/service/repository 多层；核心功能已定型，
  全量重写收益低于回归风险。
- **不**为每个实体引入 Repository 接口；当前 SQL 仍由各领域包/服务持有。
- **不**重写 MCP → 内部 mux 的桥；它保证 MCP 与 HTTP 共用同一业务实现，已有契约测试。
- **不**引入事件总线、CQRS、独立 domain 模块；本项目单进程、单库，这些属于过度设计。

## 6. 验证

```sh
cd backend
go test ./internal/access ./internal/architecture -count=1
YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
go test ./... -count=1 -short
```

`internal/architecture` 的 `TestPolicyInputsOnlyBuiltInAccess`、
`TestDomainGuardsOnlyInAccessOrPolicy` 与 `TestGuardSelfTest` 证明守卫可失败。
