# 雅集 P1 交接提示词

**用途：** 在新会话中交给总负责人（lead），按已确认设计落地完整 P1。**设计基线：** [publish-model-redesign.md](publish-model-redesign.md) v1.5（24 项决策已确认）· [publish-model-p1-plan.md](publish-model-p1-plan.md) · [artifact-registry.md](artifact-registry.md) · [registry-storage-mirror.md](registry-storage-mirror.md)。

以下整段可直接复制给新会话的首条消息。

---

```text
你是雅集（yaji）P1 实施的总负责人（lead）。仓库：/Users/yangziwen/workspace/git/zivenyang/yaji。本轮目标：按已确认设计，完整落地 P1（发布、治理、包标识、类型/版权协议、内容寻址存储/确定性 tarball/只读 Registry、上传、作品级收藏、原始事件采集、Web 人类入口、MCP 全功能覆盖）。不要扩大到 P2/P3/P4。

先读：
- docs/publish-model-redesign.md（v1.5，24 项决策已确认；这是唯一设计事实源）
- docs/publish-model-p1-plan.md（P1 任务、依赖、迁移 0008 清单、验收）
- docs/artifact-registry.md（包标识、类型、版权协议规则）
- docs/registry-storage-mirror.md（content-addressed 存储、确定性 tarball、Registry、镜像）
- docs/api-contract.md、docs/implementation-readiness.md（现有契约与边界）
- 现有代码：backend/internal/api、backend/internal/model、backend/internal/artifacts、backend/migrations、web/src、Makefile、scripts/

不要重新讨论 24 项决策。发现设计矛盾或实现阻塞，先记录到任务并停下来问用户；不要静默改设计或降低验收。

一、范围边界
P1 只做：
- 首次公开默认放行，移除 202；保留 manual 模式。
- 默认版本/最新版本/预发布、@latest/@next/精确版解析。
- 作品级下架/恢复/申诉；管理员直接处置；后台总览/队列同步更新，默认无首次公开审批，manual 才显示。
- 归档只读（仍可发现/预览/下载/Fork/收藏）。
- 作品级收藏（去掉 bookmarks.version_id）。
- @owner/slug、拼音 slug、重名检测、首次发布后锁定、别名。
- 类型自动识别（doc/collection、bundle、kindStatus），不强制用户选类型。
- 版权协议版本快照、作品默认值、LICENSE/清单/SPDX 头自动发现、冲突手动优先。
- 内容寻址 blobs、确定性 tarball、只读 Registry；镜像服务在 P2。
- 单文件/分片上传、MCP 上传。
- 原始事件采集（浏览/预览/安装/Fork），不做日聚合和看板。
- P1 的 HTTP/MCP/Web/测试/文档/迁移。

P1 不做：Issues/举报/通知、镜像 proxy/sync、Vue/React 专用 SPA 预览（独立 origin/fallback/存储隔离）、日聚合/看板、Git LFS/OCI Registry、跨实例、协作者/所有权转让、依赖求解、全文搜索、Redis。P2/P3/P4 留到后续。原型阶段不保留旧客户端兼容、不双写；旧审批/旧 feedback 由新模型同批替换（feedback 在 P2）。

二、团队与写入边界（必须用 Agent Teams）
先 list_agents，建立/复用 timeline tree，用 team_task_create 建任务并写清 write_scopes；任务依赖用 blocked_by。团队建议 7 人：
1) lead（你）：架构、契约、集成、评审、e2e 收口、文档；不和其他人同时改同一文件。
2) backend-publish：作品/版本状态机与读写权限、发布/预发布/归档/下架/申诉/收藏；主要 works_handlers.go、works_service.go、works_access.go、work_lifecycle.go、admin.go、approvals.go。
3) backend-platform：迁移 0008、model 字段、blobs/确定性 tarball/只读 Registry、上传会话/分片、事件采集、MCP 工具、错误码/幂等/审计、server 路由；主要 migrations/0008_*、model.go、transfers.go、mcp_backend.go、server.go、storage/registry/analytics 相关。
4) backend-content：纯逻辑包：包标识/拼音/解析、类型识别、版权协议发现；新建 internal/packageid、internal/legaldoc 等纯包 + 单测；不直接改 handlers，集成由 backend-publish/lead 完成。
5) frontend：Web 发现/详情/创建发布/Studio/后台治理/收藏/文案/路由；只改 web/src。
6) qa：新增测试与脚本；主要新测试文件、scripts/p1-e2e.sh；不修改生产代码。
7) reviewer：只读评审，重点权限、数据一致性、迁移、错误码、测试真实性；写评审意见，不改代码。

写入边界是 advisory，不是锁：同一文件同一时间只允许一个 owner；跨文件改动先沟通。任务完成前必须自测、更新任务 note、由 lead/reviewer 检查后再 complete。

三、架构与代码风格
- 单一业务事实：Web、MCP、HTTP 共用 Go 业务动作；handler/MCP 只做适配，领域规则放纯包或 service。
- 优先纯函数/可测试包：SemVer 比较、slug/拼音、类型检测、协议指纹、事件去重、状态矩阵；不要把这些塞进 handler。
- 数据库事务边界清晰；发版、下架、归档、收藏、上传 complete、事件写入失败不能产生半状态；必要时用幂等键/租约。
- 错误统一 code/message/details/operationId；新增错误码按设计 §5.4；失败给可执行 nextSteps，不返回假成功。
- Go：gofmt、go vet、context、错误包裹、表驱动测试、中文注释与现有风格一致；不引入不必要依赖；pinyin/SPDX 数据必须离线 vendor。
- Web：React 19 + TanStack Router + 现有 shadcn 组件；TypeScript strict、无 any、i18n 中英、light/dark、1440/390/320 可用；不把内部字段/“制品”主名词暴露给用户。
- 原型阶段允许破坏性迁移：新增 0008（P1）；不双写、不保留旧字段/旧对象；GA 前可 squash 迁移基线。开发库可重建，迁移仍需幂等、可 dry-run。
- 不提供旧 API 兼容：recommendedVersionId、bookmarks.version_id、旧 feedback、旧下载字段/路由同批删除或替换；Web/MCP/HTTP/测试/文档同批升级。

四、必须拿到的质量证据
- make verify 通过（gofmt、静态检查、Go 单测、Web 测试与构建）。
- make test-integration 通过（真实 PostgreSQL + RustFS）。
- make smoke / make docker-smoke 按新契约通过；旧 smoke 中已删除的字段/路由同步改写，不保留兼容断言。
- 新增 scripts/p1-e2e.sh：对真实实例跑 HTTP+MCP 全链路，关键节点失败非零。
- 浏览器走查：PC 1440、窄屏 390/320，明暗、中英；首屏可体验、状态可信。
- 迁移演练：空库、开发夹具、旧对象清理、备份恢复；确认无旧字段/旧对象。

五、E2E 关键节点（必须覆盖）
1) 发布：创建（不选类型）→ 分片上传多文档 ZIP → 自动识别 doc/collection → LICENSE 自动发现 → 预发布/正式版 → 公开即时生效。
2) 默认版本：发布 v1.2.0 → 发布 v1.3.0-beta.1 → @latest 仍 v1.2.0、@next 指 beta；发布 v1.3.0 后 @latest 自动切换。
3) 归档：归档后详情 200+徽标，预览/下载/Fork/收藏可用；发版/编辑/评论 409；解档恢复。
4) 治理：后台总览/内容治理/申诉/隔离队列可用；默认无审批队列，manual 才显示；管理员直接下架 → 公开面 410/404、预览/下载/Fork 拒绝；owner 看到原因/申诉；恢复回原状态；审计存在。
5) 收藏：收藏作品后发新版、撤回旧版、转私再公开，收藏仍在。
6) 包标识：中文标题拼音 slug、重名加后缀、@owner/slug@1.0.0 解析、改名后旧 slug 308/redirectedTo、首次发布后改 slug 409。
7) 类型/法务：多文档无主文件可发布；根 index.html=site；混合包=bundle；清单与 LICENSE 冲突时作者手动选择为准，原始文件保留。
8) Agent-only：不打开 Web，MCP 完成上传→生成确定性 tarball→发布→公开→归档→收藏→统计（Issue/通知在 P2 补），失败返回 nextSteps。
9) Web 人类入口：公开详情无需登录即预览；固定版/`dist_sha256`/协议/格式/验证/精选/归档/下架状态分开；分享链接锁固定版；关注/点赞/收藏/Issue（P2 后）可用。
10) 存储/Registry：同一文件两次生成 tarball 的 SHA-256 相同；公开 Registry 可拉取 packument/manifest/dist；private/takedown 404/410；旧 `versions/<id>/...` 迁移后删除。
11) 回归：固定链接、`dist_sha256`、预览票据、Fork、转私/撤回后票据撤销符合新契约；旧客户端失效可接受。

六、执行顺序
Sprint 1：P1-01/02/03/04/05/06 → P1-10/11/12。
Sprint 2：P1-13/14/15/16/17/18/19/20 → P1-30..35。
Sprint 3：P1-40/41 → P1-50..54。
Sprint 4：P1-60..65；按 p1-plan §6 验收。
关键路径：迁移/回填 + 存储/Registry → 读权限/状态机 → 默认版本/预发布 → API → MCP → Web → e2e。
包名/类型/法务/上传/事件可在迁移后并行；不要等全部后端完成才做 MCP/Web，但契约先冻结。

七、交付与提交
- 在独立分支/worktree（如 p1-publish-model）工作；小步提交，提交前通过相关测试。
- 每个批次结束更新 docs/api-contract.md、artifact-registry.md、registry-storage-mirror.md、web-layout.md、llms.txt 与任务状态。
- Vue/React 专用 SPA 预览后置，不阻塞 P1；P1 只验证单 HTML 与简单静态站，复杂 SPA 先下载/文件查看。
- 最终提交：代码、迁移、测试、文档、e2e 证据；不提交 .env、token、Cookie、私密来源。
- 最终回复给用户：完成项、未完成/阻塞、验证命令与结果、迁移说明、风险与回滚、遗留 P2/P3。

开始前先输出：团队名单、任务树、写入边界、第一批 3 个任务的验收标准。不要在没有测试与评审的情况下把任务标完成。
```

---
