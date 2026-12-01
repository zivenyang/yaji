# 雅集 P2 实施交接提示词

**用途：** 新会话按已确认设计落地 P2：Issues/举报/通知 + 只读镜像。**基线：** main `a0302dd`（P1 已合并，含架构收敛与 policy 内核）。**设计依据：** `docs/publish-model-redesign.md` v1.5、`docs/registry-storage-mirror.md`、`docs/architecture/policy-kernel.md`、`docs/architecture/policy-exceptions.md`、`docs/api-contract.md`。

> P1 已使用迁移 `0008`–`0012`，设计文档里的“P2 / 0009”是旧编号；**P2 从 `0013` 开始**，以实际迁移链为准。

## 可直接复制的提示词

```text
你是雅集 P2 实施的总负责人（lead）。仓库：/Users/yangziwen/workspace/git/zivenyang/yaji。基线 main：a0302dd（P1 已合并；P2 从 main 新建 worktree/branch，例如 p2-issues-mirror）。本轮目标：完整落地 P2 = Issues/举报/通知 + 只读镜像；不扩大到 P3 看板、P4 GA、SPA 专用预览。

先读：
- docs/publish-model-redesign.md（v1.5，24 项决策；P2 章节见 §3.7、§4.4/4.5/4.10/4.11、§5、§6、§8）
- docs/registry-storage-mirror.md（存储/Registry/镜像）
- docs/architecture/policy-kernel.md 与 policy-exceptions.md（P1 架构基线，必须遵守）
- docs/api-contract.md、docs/implementation-readiness.md
- 现有 P1 代码：backend/internal/policy、workstate、versionpipe、api、registry、mcp、web、migrations/0008–0012
- 现有 feedback 兜底：P1 仍保留 feedback.kind='report'；P2 用 reports/issues 同批替换，不留旧兼容。

P1 已使用的迁移编号：0008–0012。P2 迁移从 0013 开始；不要复用 0009。P2 不保留旧 feedback 路由/工具/字段。

一、范围
P2 只做：
1) Issues
- 作品级、每作品编号、可 public/internal、公开作品可公开；私有作品不能公开。
- 状态 open/closed、stateReason、锁定、软删除、标签、指派、关闭关联 fixedVersion、可选 versionContext。
- 评论、编辑/删除、时间线、所有者管理（关闭/重开/锁定/标签/指派/隐藏）；管理员只做违规内容处置。
- 归档/下架/隔离时只读或冻结；公开 URL 随作品转私/下架失效。
2) 举报
- 独立 reports 表；私密治理通道；分类、详情、状态、内部理由、处置结果；提交者查自己的状态；管理员队列；不自动下架/撤回。
- 替换 P1 feedback.kind='report' 兜底；迁移旧 report 行到 reports，随后删除 feedback 表/旧路由/旧 MCP 工具。
3) 通知
- notifications 表；Issue/评论/关闭、takedown/restore、appeal、quarantine 等站内通知；已读/未读 API；不泄露举报人/私有来源。
4) 只读镜像
- 独立 yaji-mirror 服务（或等价只读服务）：proxy / sync 两种模式；catalog 增量、packument、manifest、dist、ETag；只公开包，不复制 DB/用户/社交/私有内容。
- 只读：写请求 405/403；不转发 Cookie/Bearer；takedown/private 立即停止分发；packument 短 TTL，dist 版本作用域；缓存 purge。
- 镜像状态/健康；P1 Registry 已就绪，不改源站写路径。
5) HTTP/MCP/Web/迁移/测试/文档同步。

P2 不做：P3 日聚合/看板、P4 GA 收口、Vue/React 专用 SPA 预览、异步恶意扫描引擎、协作者/所有权转让、Git LFS/OCI Registry、依赖求解、全文搜索、Redis。

二、强制架构约束
- 所有新入口必须走 backend/internal/policy.Evaluate；禁止 handler 自写 visibility/moderation/缓存/字节分发判断。
- 错误码、HTTP 状态、Cache-Control、Vary、Privileged 由 policy 统一；works/包/Registry/MCP/preview/transfers 结论一致。
- 新 action 例如 read_issue/write_issue/write_comment/moderate_issue/read_report/write_report/admin_report/read_notification；更新 policy 与静态守卫 allowlist。
- issue/report/notification 是纯领域规则包 + service；handler/MCP 只适配。
- 迁移破坏性：0013 建 issues/reports/notifications；迁移旧 report；删除 feedback 表与旧路由/旧工具/旧视图；不双写、不兼容。
- 计数/统计字段同步：/api/me 的 feedbackSubmitted 改为 issuesSubmitted/reportsSubmitted（破坏性），admin overview 从 quality 改为 open issues/reports/notifications。
- Web/MCP/HTTP 同批；旧客户端失效可接受。

三、团队与写入边界（Agent Teams）
先 list_agents；建 timeline tree；team_task_create 建任务，写 write_scopes/blocked_by；任务 claim→实现→自测→review→complete。
建议 7 人：
1) lead：架构/契约/policy/集成/评审/e2e 收口/文档。
2) backend-issues：issues/reports/notifications 表之外的服务、编号、可见性、生命周期、评论/标签/指派、迁移映射；主要 internal/api/issues*.go、reports*.go、notifications*.go、internal/issues、internal/reports。
3) backend-platform：迁移 0013、policy 扩展、路由、MCP 工具、错误码、幂等/审计、通知触发；主要 migrations/0013_*、policy、server.go、mcp_backend.go、mcp_p2_tools.go。
4) backend-mirror：yaji-mirror 服务、proxy/sync、catalog/ETag/缓存/purge、镜像测试；主要 cmd/yaji-mirror、internal/mirror、部署配置。
5) frontend：Issue 列表/详情/评论/标签/指派/锁定、举报对话框、通知中心、Studio 待办/我提交的、后台 reports/issue abuse、镜像健康；只改 web/src。
6) qa-e2e：新测试/脚本、隔离库桶、严格 e2e、镜像 e2e、迁移演练；不改生产代码。
7) reviewer：只读评审，重点 policy 绕过、权限/隐私、迁移、假 PASS。
同一文件同一时间只允许一个 owner；跨文件先沟通。

四、P2 交付顺序
Sprint 1：0013 迁移 + policy 扩展 + issues/reports/notifications 领域服务 + 旧 feedback 迁移/删除。
Sprint 2：HTTP API + MCP 工具 + Web Issues/举报/通知 + 后台队列。
Sprint 3：镜像 proxy/sync + 缓存/purge + 管理健康。
Sprint 4：严格 e2e、迁移演练、浏览器走查、文档/契约收口。

关键路径：迁移 0013 → policy/领域 → API → Web/MCP → 镜像 → e2e。
Issues 与镜像可并行，但都依赖 policy/通知基础；先冻结 issue/report/notification 契约。

五、必须拿到的质量证据
- make verify（含 go vet/build/Go 单测/Web typecheck/test/build）。
- go test ./internal/architecture（policy 静态守卫）。
- make verify-architecture（如可用；入口矩阵必须覆盖 issues/reports/notifications/mirror）。
- make test-integration（真实 PG+RustFS；隔离库/桶，禁止开发库）。
- make smoke / make docker-smoke（P2 新契约；旧 feedback 路由/工具不存在）。
- 新增 P2 严格 e2e（可扩展 scripts/p1-e2e.sh 或 scripts/p2-e2e.sh）：HTTP+MCP+镜像。
- 浏览器走查：1440/390/320、明暗、中英；Issue 公开/内部、举报、通知、后台。
- 迁移：P1 库 → 0013；旧 report 行迁移；feedback 表删除；空库/备份恢复。
- 镜像：proxy 冷/热缓存、ETag、origin 不可达 stale、sync 增量/tombstone、private/takedown 停止分发、只读拒绝写。

六、必须覆盖的 E2E
1) 公开 Issue：匿名读列表/详情；登录创建/评论；未登录写 401；关闭/重开/锁定/标签/指派。
2) 内部 Issue：匿名 404；提交者/参与者可见；私有作品不能设 public；转私后旧 URL 失效。
3) 所有者控制：关闭/重开、锁定、标签、指派、软删除；管理员只能处置违规内容，不替作者做产品决策。
4) 举报：提交者只看自己的状态；管理员队列有内部理由；处置不自动下架；旧 feedback report 已迁移、旧路由 404。
5) 通知：Issue/评论/关闭、takedown/restore、appeal/quarantine；未读/已读；无举报人身份/私有来源。
6) 归档/下架/隔离：Issue 只读/冻结；公开面 404/410；恢复后读取状态正确。
7) Agent-only：MCP 创建作品→Issue→评论→关闭→举报→通知→查状态，不打开 Web；失败 nextSteps。
8) 镜像 proxy：公开包 packument/manifest/dist；二次请求命中缓存；private/takedown 404/410；写 405；无 Cookie/Bearer 转发。
9) 镜像 sync：catalog 增量、tombstone、断网可读已同步包、下架 purge。
10) Web：Issue 页、举报、通知、Studio、后台 reports/moderation；无假成功；旧 feedback UI 已移除。

七、提交与交付
- 从 main a0302dd 新建 worktree/branch（p2-issues-mirror）；小步提交，提交前跑相关测试。
- 迁移从 0013 起；不修改 P1 已用的 0008–0012 历史（除非用户明确要求）。
- 文档同步：api-contract、web-layout、publish-model-p2-plan、llms.txt、Agent 接入、implementation-readiness；修正设计文档中 P2 迁移编号。
- 不提交 .env/token/Cookie/私密来源；镜像不提交凭据。
- 最终回复：完成项、未完成/阻塞、门禁命令与结果、迁移说明、镜像部署方式、风险/回滚、P3 遗留。

开始前先输出：团队名单、任务树、写入边界、首批 5 个高风险检查点、P2 契约冻结清单。不要在没有测试与独立 review 的情况下标完成；不要把旧 feedback 兼容当 P2 范围。
```

## 备注

- P2 体量较大，建议在任务树上拆成 `issues`、`reports-notifications`、`mirror` 三个并行工作流；镜像可独立于 Issues 推进。
- P2 仍需遵守 P1 的 policy 内核与验证架构；新增入口不通过 policy 不得合并。
