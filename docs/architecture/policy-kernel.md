# 雅集 P1 横切策略内核与验证架构（架构收敛）

**状态：** 2026-12-01 用户指令：系统性修复“横切策略架构 + 验证架构”欠账，并对旧架构/旧契约/旧协议不再兼容。本文件是执行契约；实现分支 `p1-arch`（从二轮整改 `aa15857` 起），不复用旧 PASS。

> 后续设计评审：[远程 MCP 修复方案](../verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md#0-整体架构复评)沿用本文的策略内核与验证约束。按同一资源、主体和用途比较授权结论，不强求公开与治理字段相同；命令的执行、历史结果披露和边缘缓存各有明确边界。它**不是已上线的契约变更**，也不恢复本契约已删除的路由或字段。

## 0. 问题定义

两轮外审暴露的问题不是领域模型错误，而是四类系统性欠账：

1. **策略无单一事实源**：读权限、法务暴露、分发字节、缓存、幂等、写状态守卫分散在 `api/*`、`registry/*`、`preview/*`、`mcp/*`，新增入口必漏。
2. **缓存不是安全边界**：按身份/字段裁剪的响应与匿名表示共用 public TTL；内容不可变与授权可撤销混同。
3. **对象存储与 PG 生命周期无统一状态机**：引用计数、回填清理、GC/对账、上传会话各自为政。
4. **验收门禁可假绿**：计数、SKIP、退出码而非失败能力；缺少入口矩阵、零写负控、真实缓存/故障注入。

## 1. 目标架构：一个策略内核

新增 `backend/internal/policy`（纯包，不依赖 HTTP/DB；输入领域事实，输出决策）：

```go
type Viewer struct { UserID, Role string; Scopes []string; Anonymous bool }
type WorkFacts struct { Visibility, Moderation, Archived bool; OwnerID, AllowDownload, AllowFork bool }
type VersionFacts struct { Status string; LicenseSource string; LegalConflict, LegalNeeds bool; LicenseConfidence string; ScanBlocked bool; HasDist bool }
type Action string // read_metadata / read_bytes / preview / read_analytics / write_publish / write_governance / write_social ...

type Decision struct {
    Allowed bool
    ErrorCode string        // 稳定错误码（policy_* 或现有契约码）
    Cache CachePolicy       // Public30s / PrivateNoStore / ...
    Vary string             // "Cookie, Authorization" 或空
    Privileged bool         // 响应含 legalDetection/未发布版本/私有来源
    ExposeVersion bool
    DistributeBytes bool
}
```

**硬约束：**

- 所有入口（works、packages、registry、preview、transfers、MCP、admin、stats）只允许通过 `policy.Evaluate(...)` 获取下列结论，不得在 handler 内自写 `if visibility==...`、`Cache-Control`、`CanDistribute`、`Exposable`：
  - 元数据可读 / 字节可取 / 预览可取；
  - 写动作是否允许（角色+scope+状态+归档+下架+隔离）；
  - 缓存策略/Vary/是否含特权字段；
  - 版本是否可公开暴露（法务+扫描+状态）。
- `workstate`/`versionpipe` 保留为**纯领域规则库**：`versionpipe.DecidePublicExposure` 是暴露规则的唯一实现；`policy` 负责组合工作级可见性、viewer、动作与缓存，不复制规则。
- 错误码与 HTTP 状态由 policy 返回，API 层只做映射；registry/MCP/preview 不得各自翻译。
- 运行时输入适配统一在 `internal/access`（2026-12-08 架构优化）：actor→viewer、model→facts、
  `workstate` 守卫与公开版本选择不得在各入口复制；详见 [access-boundary.md](access-boundary.md)。
- 唯一允许的例外：纯内部函数（DB 查询/序列化）；例外需在 `docs/architecture/policy-exceptions.md` 列明并由静态测试 allowlist。

## 2. 验证架构：入口一致性矩阵

新增 `make verify-architecture`（并入 `make verify`），至少包含：

1. **入口矩阵集成测试**（真实 PG+RustFS）：
   入口 × 作品状态（public active/archived/taken_down/private/private archived/private taken_down）× viewer（匿名/登录非 owner/owner/admin/agent scope）× 版本状态（published/withdrawn/quarantined/ready/未确认法务/scan blocked/未声明正例/已确认）：
   - 元数据/字节/预览/缓存头/错误码逐项断言；
   - 同一版本在 works、包 API、Registry、MCP、预览、下载票据按**同一动作、有效身份和资源视角**比较（matrix diff）；治理元数据可读不代表匿名字节或预览可取，不同用途的视图不要求同字段。
2. **静态守卫测试**（`go test ./internal/architecture`）：
   - `Cache-Control` 只允许出现在 `internal/policy` 与 `api/httpx`；
   - `workstate.CanReadWork/CanDistribute/CanPreview` 与 `versionpipe.PubliclyExposable` 只允许被 `internal/policy` 调用（allowlist 内部函数）；
   - 禁止 handler 直接比较 `visibility`/`moderation_state` 做授权；列出 allowlist 并解释。
3. **失败注入/负控**：
   - 错误目标/错误实例/错误 project/遗留 DSN：零认证、零写；
   - 产品错误不得 SKIP；关键测试缺失即失败；
   - 回填/GC/上传事务的提交后故障、缓存代理顺序请求、撤票/隐私时序。
4. **契约一致性检查**：OpenAPI/文档路由清单与 `server.go` 注册路由差集为 0；旧路由/旧字段若出现即失败。
5. 每次合并前由独立 reviewer 用新 SHA 复跑矩阵与负控，不接受旧 PASS。

### 2.1 验证实现清单（task-47）

| 门禁 | 实现/命令 | 通过判据 |
|---|---|---|
| 静态守卫 | `cd backend && go test ./internal/architecture -count=1` | 5 组规则全绿；`TestGuardSelfTest` 证明可失败 |
| 入口矩阵 | `YAJI_TEST_ISOLATION=1 bash scripts/p1-arch-matrix.sh`（`backend/internal/api/conformance_matrix_test.go`） | works/包/Registry/MCP/票/预览交叉 diff=0；缓存/Vary/错误码符合契约 |
| 矩阵负控 | `TestMatrixDiffDetectorSelfTest`（含在矩阵文件）+ `scripts/p1-arch-negative-controls.sh` | 故意错配/特权缓存违规必须被判失败 |
| 门禁接线 | `make verify-architecture`（`YAJI_ARCH_MATRIX=1` 时含矩阵）；`make verify` 已并入静态守卫 | 新 SHA 上 verify/verify-architecture 绿 |
| 证据 | `docs/verification/p1-arch/README.md`、`docs/verification/p1-remediation/integration-runs/<runId>/` | 原始日志可复核，不接受旧 PASS |

矩阵维度（实现事实来源）：作品 public active/archived/taken_down/private；版本 published/withdrawn/quarantined/
ready/法务未确认冲突/scan blocked；viewer 匿名/登录非 owner/owner/admin/agent read/agent admin；
入口 works 详情-固定版-文件 / 包 API / Registry manifest-dist / MCP get_work / 下载票据 / 预览票据。
拒绝响应不得公共缓存；匿名无特权表示 `public, max-age=30, must-revalidate`；其余 `private, no-store` +
`Vary: Cookie, Authorization`。

## 3. 旧架构/旧契约/旧协议清理（不再兼容）

原则：**运行时不保留 pre-P1 兼容分支**；历史数据只允许一次性离线迁移工具，不进入正常运行时。P1 设计明确保留的 report 兜底（D-04）保留；其余 pre-P1 协议删除。

| 对象 | 处理 |
|---|---|
| `/api/transfers/downloads/by-id/{downloadId}`（旧 Agent 无票据协议） | **删除** 路由/handler/测试/文档；MCP 下载票据统一返回 `/api/transfers/downloads/{token}` |
| 旧 quality feedback 工作流（`POST /api/works/{id}/feedback kind=quality`、`/api/me/feedback/todo`、track/resolve/dismiss、Studio quality tab、MCP quality 工具） | **删除** 路由/handler/UI/api 类型/MCP 工具/测试；`feedback.kind=report` 举报兜底保留到 P2 |
| `field_removed` 旧字段兼容（显式识别 `recommendedVersionId` 等返回 400） | **删除**特殊处理；PATCH 改为严格 JSON：未知字段一律 `400 unknown_field`（旧字段自然不再被识别/兼容） |
| 旧契约 §2–§9（第一批 API/协议） | 从 `docs/api-contract.md` 移除/归档到 `docs/legacy/`；文档只保留当前 P1 契约（§1/§10）与迁移/错误码；旧路径/字段引用清零 |
| 旧 `quality` 数据与新 quality 列 | 迁移 `0012` 删除 quality feedback 行；代码不再引用 quality 专用列/枚举；表保留给 report，P2 再统一替换 |
| 旧 `versions/<verId>/...` 运行时回退 / 旧 package 列 | 运行时已无回退；`-cleanup-only` 只做一次性迁移；删除任何运行时旧布局读取；旧迁移 CLI 标注为 **legacy 一次性工具**，不进入正常启动/默认命令 |
| 旧 Web 兼容映射/文案/页面 | 删除 quality UI、旧 feedback 入口、旧字段 fallback/旧文案；api 类型只保留当前契约 |
| 旧 MCP 工具名/别名/nextSteps 引导 | 只保留当前工具；旧名出现即测试失败 |
| 旧 `X-Yaji-Protocol: 1` | 保留（当前协议版本），不再支持其它版本/协商回退 |

**明确不清理（P1 设计/用户已接受）：** `feedback.kind=report` 管理兜底、manual 审批、break-glass P2、Issues/通知 P2、旧数据离线迁移能力（但标注 legacy、不在运行时兼容）。

## 4. 完成定义（DoD）

- 所有入口只走 policy；矩阵测试覆盖上述组合；静态守卫 allowlist 为空或每条例外有说明。
- 旧路由/字段/quality 工作流/by-id/旧契约引用 grep=0（除 `docs/legacy/` 与迁移工具说明）。
- `make verify`、`make verify-architecture`、`make test-integration`、`make smoke`、`make docker-smoke`、strict e2e、负控全部在新 SHA 上通过；reviewer 独立复评签署。
- 迁移：新库 0001→0012 通过；0007 存量经离线 legacy CLI 升级（一次性，非兼容运行时）；备份/恢复/回滚文档更新。

## 作品话题策略（0033）

`EvaluateTopic` 是话题列表、详情、发布、回复、定向举报与管理员治理的唯一授权入口。作品的公开状态、`issues_enabled`、`issues_visibility`、归档/下架状态与话题隐藏事实一并判定。匿名公开读取可短缓存，任何身份裁剪、写操作、治理或拒绝响应均为 `private,no-store`。HTTP handler 不自行判定作品状态或缓存范围。隐藏话题仅作者/管理员可治理读取；公开读者得到 404。
