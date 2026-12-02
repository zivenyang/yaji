# 雅集 P4 GA 收口开发交接提示词

**用途：** 新会话在 P1/P2/P3 已合并的基础上完成 P4：兼容性基线冻结、迁移/升级、数据生命周期、安全、可观测性、容量、备份恢复、发布硬化与 GA 文档。**基线：** `main@6ebd651`（P3 已合入）。**设计依据：** `docs/publish-model-redesign.md` v1.5 §1.6/§7/§8.1 P4、`docs/api-contract.md`、`docs/registry-storage-mirror.md`、`docs/architecture/policy-kernel.md`。

> P4 是收口与硬化，不是新功能。不要借 P4 加 SPA 专用预览、完整 Web 镜像、协作者、OCI、HA/多区域或新社区功能。

## 可直接复制的提示词

```text
你是雅集 P4 GA 收口的总负责人（lead）。仓库：/Users/yangziwen/workspace/git/zivenyang/yaji。基线 main：6ebd651（P1/P2/P3 已合并）。从 main 新建 worktree/branch，例如 p4-ga。目标：把当前原型交付收敛为可 GA 的单实例版本：兼容性基线、迁移/升级、数据生命周期、安全、可观测性、容量、备份恢复、发布硬化、GA 文档与最终评审。不做新功能。

先读：
- docs/publish-model-redesign.md §1.6、§7、§8.1 P4、§9
- docs/api-contract.md、docs/registry-storage-mirror.md、docs/web-layout.md
- docs/architecture/policy-kernel.md、policy-exceptions.md
- docs/implementation-readiness.md、docs/publish-model-p2-plan.md、docs/publish-model-p3-plan.md
- Makefile、docker-compose.yml、deploy/、scripts/backup.sh、scripts/restore.sh、scripts/release-build.sh、scripts/intranet-acceptance.sh
- 当前 migrations/0001–0014、backend/cmd 下的运维命令、现有 verification/review 证据

P4 开始前先确认：
- main 已包含 P1/P2/P3；P3 代码为 0014，P4 不重写 0001–0014 历史，除非用户明确批准 squash。
- 当前本地可能有已部署的 yaji 栈和数据卷；任何迁移/恢复/清理前必须先备份，禁止把开发/测试库当生产库。
- GA 前允许破坏性变更；GA 后以冻结契约为准，不需要为 pre-GA 客户端做兼容层。

一、P4 范围
1) 兼容性基线冻结
- 冻结：HTTP API/错误码、MCP 工具名/scope/结果形状、Registry `yaji-registry/v1`、包名 `@owner/slug`、SemVer 规则、dist `tgz-v1`、配置项、DB migration head、审计/事件字段边界。
- 写 docs/compatibility-policy.md 与 GA checklist；建立 golden/contract 测试，禁止旧字段/旧路由回归。
- 不新增旧客户端兼容 shim；记录“GA 后破坏性变更必须升协议版本/迁移”。

2) 迁移/升级/回滚
- 空库 0001→0014；P1→P2→P3 存量升级；P3→P4（如 P4 有新迁移，从 0015 起）。
- 迁移前备份、迁移锁/超时、失败整体回滚、dry-run；写 upgrade/rollback runbook。
- 默认保留 migration 链并冻结 head；是否 squash 必须经用户明确批准，不能静默重写历史。
- 验证 P2/P3 核心表（issues/reports/notifications/analytics daily）与旧对象/引用计数。

3) 数据生命周期与存储对账
- blobs refcount/GC、旧对象清理、孤儿对象扫描（P1 R-03）、上传临时对象、预览/票据过期、analytics 30 天/24 个月、notifications/audit/保留策略。
- 所有清理可 dry-run、限速、可观测、失败不破坏主业务；提供存储清单/容量基线。
- 明确法务/下架/删除保留边界，不清理仍被引用的对象。

4) 安全与合规
- 配置/secret 校验：.env 必填项、弱默认值、Cookie Secure/HttpOnly/SameSite、CSRF、CSP、HSTS（如适用）、S3 bucket 私有、镜像 admin token、LDAP/OIDC 证书。
- OAuth/MCP scope、token 撤销、admin break-glass、rate limit/配额、上传/分片/预览/Registry/MCP/统计滥用边界。
- SSRF、重定向白名单、路径穿越、zip bomb、恶意内容扫描边界；依赖/secret 扫描；日志脱敏。
- 生成安全基线/威胁模型/已知限制文档；修复项必须有回归测试。

5) 可观测性与运维
- /healthz 覆盖 DB/S3/worker/mirror 状态（不泄露敏感信息）；/api/admin/analytics、/api/admin/registry 等运维状态。
- 结构化日志、request/operation id、错误率/延迟/队列/worker 状态；敏感字段脱敏。
- 备份状态、迁移状态、清理状态、失败作业可见；无 Prometheus 时先提供可脚本采集的 JSON/健康端点。
- 写 incident/runbook：下架、恢复、备份恢复、密钥轮换、迁移失败、存储异常、worker 卡住。

6) 容量与性能
- 压测/容量基线：发布/上传、下载/tarball、Registry、Issue、MCP、统计聚合/查询；定义单实例限制与超时。
- 检查索引、全表扫描、N+1、连接池、S3 并发、预览缓存、analytics worker 锁；给出容量表和扩容边界。
- 不做 Redis/OLAP/多区域；明确单实例上限。

7) 备份/恢复/发布
- 备份 PostgreSQL + RustFS + 配置/密钥引用；覆盖 P2/P3 表与对象；恢复演练到全新实例。
- Docker 镜像/离线发行包、版本号、镜像 digest、compose/env 校验、升级顺序、回滚、备份先行。
- 在全新环境部署；升级当前本地栈前先备份；部署后跑 smoke/docker-smoke/P3 e2e/关键浏览器路径。

8) 清理与 GA 文档
- 删除确认无用的旧命令/旧字段/旧路由/旧脚本/死配置/旧证据；不删除仍被引用的迁移/审计/合规数据。
- 更新 README、implementation-readiness、api-contract、web-layout、registry/mirror、publish-model-p4-plan、GA checklist、运维/安全/容量/恢复文档、llms/Agent kit。
- 保留 verification/review 历史，不篡改旧 PASS/REJECT 记录。

P4 不做：新用户功能、SPA 专用预览、完整 Web 镜像、协作者/所有权转让、OCI/Git LFS、HA/多区域、Redis/OLAP、第三方统计 SDK、跨实例遥测、P4 之外的 schema 重写。

二、团队与写入边界（Agent Teams）
先 list_agents、timeline tree、team_task_create 写 write_scopes/blocked_by；claim→实现→自测→review→complete。
建议 6 人：
1) lead：GA 范围/契约冻结/集成/最终评审/发布签字。
2) backend-platform：config/health/速率限制/安全头/MCP/Registry/运维命令；只改约定文件。
3) data-ops：迁移/升级/备份恢复/GC/保留/对账/容量 SQL；只改 migrations、scripts、data docs。
4) release-ops：Docker/离线包/compose/env/部署/回滚/运维文档；只改 deploy、docker-compose、Makefile、release scripts。
5) qa-e2e：fresh/upgrade/backup/load/security/e2e/浏览器证据；不改生产代码。
6) reviewer：只读 GA 评审，重点安全、权限、迁移、备份、假 PASS。
同一文件同一时间只允许一个 owner；跨文件先沟通。

三、GA 门禁
- make verify；架构守卫 + strict routes；所有 Go/Web 测试。
- 隔离集成：P1/P2/P3 全量 + P4 新增；真实 PG/RustFS，禁止共享库/桶。
- make smoke / docker-smoke；P3 严格 e2e；P2 e2e/镜像 e2e（回归）。
- 迁移：空库、P2 存量、P3 存量、失败回滚、dry-run；备份→恢复→全新实例。
- 安全：配置校验、弱默认值、权限矩阵、脱敏、依赖/secret 扫描、上传/下载/Registry/MCP 滥用负控。
- 容量：发布/下载/Registry/Issue/MCP/统计压测；给出通过阈值与实测数据。
- 发布：全新 compose 部署、升级现有栈、回滚、部署后全链路 smoke。
- 浏览器：1440/390/320、明暗、中英；Studio/统计/治理/Issue/预览/详情；关键页无假成功。
- 无 P0/P1；已知风险必须文档化、有人签字接受，不能静默放过。

四、E2E 关键节点
1) 空库安装 → seed → 发布/公开/下载/归档/下架/申诉/Issue/统计/Registry/镜像全链路。
2) P2/P3 存量库升级 → 数据/对象/统计/Issue/通知完整；迁移失败回滚。
3) 备份 → 删除/新实例 → 恢复 → 全链路 smoke；P2/P3 表字段/关系/统计截止完整。
4) 下架/私有/归档/隔离/预览票据/镜像 purge 的安全边界。
5) 发布/下载/Registry/MCP 并发与限流；worker 锁/重跑/迟到事件/清理 dry-run。
6) 当前部署栈升级后再跑 smoke + 浏览器关键页。

五、交付
- 从 main 6ebd651 新建分支/worktree；小步提交；提交前测试；不提交 .env/token/Cookie/私有数据。
- P4 新迁移从 0015 起；不重写 0001–0014（除非用户明确批准）。
- 最终回复：GA 完成项、门禁结果、迁移/升级/回滚、备份恢复、容量/安全结论、部署方式、残余风险/接受人、P5 后续。
- 最终由独立 reviewer 在最终 SHA 复跑并签署；不得用旧 PASS/旧证据替代。

开始前先输出：团队名单、任务树、写入边界、首批 5 个高风险检查点、GA 定义/兼容基线清单、备份恢复计划。
```

## 备注

- P4 的成功标准是“可安全运营、可升级、可恢复、契约冻结”，不是“再加功能”。
- 任何清理/迁移/恢复操作先备份；不要把测试库/测试卷指向已有业务数据。
- 当前部署栈为本地 `yaji`，P4 升级前必须先做一次可验证备份。
