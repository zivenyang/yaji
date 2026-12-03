# MCP 合规与互操作复核

- 对象：`main@d995a51` + 2026-12-03 候选改动和[根因与修复方案](ROOT-CAUSE-AND-FIX-PLAN.md)。此处解释协议边界，不重复定义实施方案；候选行为已落地并有单测/隔离集成覆盖，但**尚未完成真实 TLS 反代与双真实客户端验收**，逐项状态见 [CANDIDATE-VERIFICATION.md](CANDIDATE-VERIFICATION.md)。
- 验收基线：Claude Code 2.1.318 使用 `2025-11-25`，Codex CLI 0.173.0 使用 `2025-06-18`；这两项是[原运行观察](01-environment.md)，不代表服务端支持任意 MCP 版本。

## 1. 协议与产品的边界

| 主题 | 协议依据 | 雅集拟定做法 |
|---|---|---|
| 工具发现和权限 | 两版 Tools 都规定工具发现和可选列表通知机制；列表不替代每次请求的授权 | 同一工具定义驱动发现、调用和重放；重新授权后重新发现。无推送能力，不声明 `listChanged:true`。 |
| 身份认证与 step-up | Authorization 区分无效/过期 token 与 scope 不足；后者可用 `403` + `WWW-Authenticate: Bearer error="insufficient_scope"` 请求补授 | 区分可补授 scope 与角色/注册客户端/对象权限拒绝。只有能补授时发 scope challenge。 |
| OAuth resource | 资源发现、授权码/令牌签发和资源端验票共同保证凭据只用于预期资源 | 拟明确绑定 MCP 和既有实例 API 资源；升级后重新获 MCP 授权。专用 PUT 凭据不是 OAuth access token，也不接受它替代 OAuth 控制面。 |
| 资源链接与文件 | 两版 Tools 都有 `resource_link`；它传递一个链接，不保证宿主自动读取、保存或上传本地文件 | 公开 HTTP 固定版 dist 自身能下载，链接块仅为展示增强。上传用雅集独立签发的限用途 PUT 授权，不宣称是 MCP 标准文件上传。 |
| 工具结果与错误 | `structuredContent` 和可选 `outputSchema` 是标准机制；声明 schema 后，所返回的结构化内容应满足它 | 领域结果优先；保留业务 `isError` 与协议错误分层，既有文本结果保持兼容。签发敏感凭据的工具只返回一份短时指令，不承诺模型不可见。 |
| Streamable HTTP | 初始化协商实际支持的版本；验证 Origin，拒绝不支持的显式版本头 | 使用生产装配和真实反代验证；无 SSE 时保留 GET 405。雅集工具 schema 升级不是 MCP 日期版本或 Registry 版本升级。 |

## 2. 关键判断

### 2.1 Scope、角色与工具发现

在 MCP OAuth 中，缺少/无效/过期 access token 使用 401 challenge；数据库故障不是 token 无效，也不应触发重新授权。两版都以 403 表达 OAuth scope 不足；`2025-11-25` 另规定了运行期 scope challenge 的格式和 step-up 行为。对确实可补授的操作 scope 保留 403 `insufficient_scope` 和授权提示；交互客户端按能力处理，非交互客户端应明确报告需要用户授权，不无休止重试。对普通成员调用管理员工具、客户端注册范围不允许补授、对象所有权/状态拒绝，将其作为已通过认证的工具调用的业务拒绝，不发出无效挑战。对象不可见时维持现有规则。

MCP 不规定雅集必须采用某一种角色过滤策略。只列当前凭据具备角色和 scope 的工具是本项目的选择，不依赖 SEP-1881，也不会代替业务资源校验。`listChanged` 表示服务端会发通知，并不是按请求凭据过滤的前置条件；无状态传输可通过重授权后重新获取列表（必要时重连）来更新客户端缓存。`whoami` 披露实际授予和可申请 scope，仅用于解释能力，不是授权依据。

现场 Claude Code 请求全部 5 个 scope，与规范允许客户端在缺少初始 `scope` 提示时按资源元数据请求的路径相符；这不是“所有版本都固定请求 admin”的证据。服务端以实际授予的 scope、账号角色和客户端注册范围为准。

### 2.2 公开下载与上传是不同授权问题

公开制品已有匿名固定版本地址。返回 `resource_link` 不会让 OAuth Bearer 自动附在 shell 请求上，也不能建立文件落地能力；`download.url`、精确版本和 SHA 才是独立于宿主展示支持的契约。不借这个工作流放宽现有私有作品分发政策或下载/预览票据。

两款验证客户端所用的 MCP 基线没有可依赖的通用本地文件上传接口。`X-Yaji-Transfer-Token` 是雅集同源 HTTP 字节面凭据：不是 OAuth access token，不接受 Bearer 透传，不授权查询/完成/发布，不依赖宿主实现文件扩展。具体授权边界、短时有效期与回放规则见主方案 §2.2。旧 [SEP-2631 提案 PR](https://github.com/modelcontextprotocol/modelcontextprotocol/pull/2631) 已关闭；若将来评估[文件上传工作组](https://modelcontextprotocol.io/community/working-groups/file-uploads)的实现，以正式能力协商和两款宿主实际支持为准，不把它作为本期前置。

OAuth 资源绑定与 PUT 目标绑定是两层。现有[资源元数据](../../../backend/internal/oauth/oauth.go#L128)以实例 origin 为资源标识，共用的 [Bearer 验证](../../../backend/internal/auth/auth.go#L270)不能区分 `/mcp` 与一般 `/api` 的 audience。拟议的 MCP challenge 指向路径级元数据，canonical resource 为 `<origin>/mcp`；一般实例 API 保留 `<origin>`。发现、授权码、access/refresh、资源端验票和旧传输兼容范围只在[主方案 §2.3](ROOT-CAUSE-AND-FIX-PLAN.md#23-工具发现授权与挑战使用同一判定p1-3)定义：旧上传适配器仍提交独立实例凭据，下载票据仍核对**同一签发凭据**，都不把 MCP Bearer 作为通用 API 凭据。发布前必须证明两款客户端都能正常取得并刷新目标资源授权。参见 [RFC 8707](https://www.rfc-editor.org/rfc/rfc8707.html) 与 [RFC 9728](https://www.rfc-editor.org/rfc/rfc9728.html)。

### 2.3 领域结果、错误和工具元数据

`pending_approval`、`approvalId` 和 `idempotentReplayed` 在基线已有；类型化领域结果的目的，是让模型与客户端按明确的 `outcome.kind`、操作引用和审批引用决策，不是把内部 HTTP 200/202 搬到工具 schema。对非敏感、声明 schema 的结果，验证 `structuredContent`（包括仍返回结构化内容的业务错误）和兼容 JSON text 的一致性。不要求全部工具在本期重做输出 schema。

工具执行失败用 `isError:true`，协议层错误保持 JSON-RPC 语义；认证挑战仍使用 HTTP。`readOnlyHint`、`destructiveHint`、`idempotentHint` 和 `openWorldHint` 仅按已实现语义声明，不用于鉴权。例如签发新授权会使旧授权失效，不能标作只读或承诺重放同一结果。`resource_link`、`_meta` 和 `no-store` 均不能保证某款客户端不记录结果，导出验收证据仍须脱敏。

### 2.4 版本与验证范围

当前 [`negotiateProtocol`](../../../backend/internal/mcp/handler.go#L253) 回显提议，不能作为支持 `2026-07-28` 或任意版本的证据。验收需要从真实反代进 [生产装配](../../../backend/cmd/yajid/main.go#L103)，覆盖初始化、工具发现、结构化结果、OAuth 错误分层和后续普通调用；另测未知版本协商、非法 Origin 403、无效版本头 400、无 SSE 的 GET 405、无 ID 通知无业务写入，以及明文/不可信代理不能接受新上传授权。Issue 原子命令、稳定标签、统计口径和幂等键是雅集领域契约，不是 MCP 新标准。

## 3. 上线核对

以[主方案 §4](ROOT-CAUSE-AND-FIX-PLAN.md#4-验证与退出标准)为唯一验收清单。本页为其补充三个协议检查点：

1. 用两个真实客户端分别证明资源绑定和重授权兼容，角色拒绝不触发重授权、可补授 scope 仍有挑战、旧工具列表不能越权。
2. 不依赖客户端渲染资源链接，无操作员字节适配器完成公开下载和单包/分片上传；OAuth 不出客户端，PUT 临时凭据不进持久化快照或共享证据。
3. 用版本矩阵、工具清单 golden 与输出 schema 验证候选版本；已有的基线记录不能替代这些检查。

## 参考

- MCP `2025-06-18`：[Tools](https://modelcontextprotocol.io/specification/2025-06-18/server/tools) · [Authorization](https://modelcontextprotocol.io/specification/2025-06-18/basic/authorization) · [Lifecycle](https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle) · [Transports](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports)
- MCP `2025-11-25`：[Tools](https://modelcontextprotocol.io/specification/2025-11-25/server/tools) · [Authorization](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization) · [Lifecycle](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle) · [Transports](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) · [Security Best Practices](https://modelcontextprotocol.io/specification/2025-11-25/basic/security_best_practices)
