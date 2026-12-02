# 策略内核例外清单（docs/architecture/policy-kernel.md §1）

本文件列出不通过 `internal/policy` 组合的显式例外；`backend/internal/architecture/guard_test.go`
中的 allowlist 必须与本表一一对应。新增例外需 reviewer 复核。

| 文件/目录 | 规则 | 理由 | 影响面 |
|---|---|---|---|
| `backend/internal/oauth/oauth.go` | Cache-Control | OAuth 2.1 token/register 响应按 RFC 固定 `no-store`，不承载作品元数据/字节/分发策略 | 仅登录协议端点 |
| `backend/internal/mcp/handler.go` | Cache-Control | MCP HTTP 传输固定 `no-store`；SSE 响应不可缓存，不承载作品字节 | 仅 MCP 传输层 |
| `backend/internal/workstate/exposure.go` | 调用 `versionpipe.PubliclyExposable` | workstate 是纯领域规则库，把版本暴露规则组合为 WorkVersion 判定；不面向 HTTP、无 viewer/缓存决策 | policy 复用该纯函数 |
| `backend/migrations/**` | 旧字段字符串 | 历史迁移 SQL 必须保留旧列名以支持离线迁移/回滚，不在运行时兼容路径 | 迁移工具 |
| `backend/internal/legacy/**`、`docs/legacy/**` | 旧字段/旧路由 | 标注 legacy 的一次性迁移工具/历史契约归档，不进入正常启动/默认命令 | 离线工具 |
| `backend/internal/api/works_handlers.go` | visibility 比较 | 仅用于幂等重放/审计分支（判断动作前后可见性变化）；授权已由 guardWorkWrite 前置 policy 判定，不据此放行/拒绝 | 幂等/审计 |
| `backend/internal/api/approvals.go` | visibility 比较 | 审批执行/过期状态分支；审批发起与执行授权已由 policy/审批服务判定，不据此绕过守卫 | 审批状态 |
| `backend/internal/api/admin.go` | visibility 比较 | feature 作品要求公开且未下架，是管理员动作的前置拒绝条件（deny-only）；实际写授权由 policy/管理员校验，不据此授予权限 | 精选动作 |
| `backend/internal/mirror/server.go` | —（P2 后不再例外） | 镜像缓存值已收口到 `policy.CachePublic*` 常量；TTL 由镜像契约固定、只分发公开包字节 | 只读镜像 |

明确**不**在例外内（必须迁 policy/清理）：
- `internal/api/**`、`internal/registry/**`、`internal/preview/**`、`internal/packages/**` 的
  Cache-Control、`workstate.Can*`/`versionpipe.PubliclyExposable` 调用与 visibility/moderation 授权比较；
- 运行时旧路由（by-id/quality/track/resolve；report dismiss 保留）与旧字段（recommendedVersionId/visibleVersionId/
  packageSha256/field_removed）；迁移/离线工具之外的 Go/Web 源码出现即静态测试失败。
