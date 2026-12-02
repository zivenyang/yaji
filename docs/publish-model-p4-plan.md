# 雅集 P4 GA 收口实施计划

**状态：** 2026-12-02 执行中。**基线：** `main@6ebd651`（代码；HEAD `a674d48` 仅多交接文档）。**工作树：** `.agents/worktrees/p4-ga`，分支 `p4-ga`。**原则：** 只做收口硬化，不做新功能；迁移只增不重写（0001–0015 不重写，P4 从 0016 起；head 事实为 0015）。

**事实修正：** 任务提示中的「P3 为 0014、P4 从 0015 起」已过时；仓库实际为 `0014_p3_analytics.sql` + `0015_p3_remediation.sql`。P4 空库验收跑 0001→head，P4 新迁移从 **0016** 起。

## 1. 团队与写入边界

| 角色 | 运行时 | 职责 | 写入边界（同一文件单 owner） | 任务板 |
|---|---|---|---|---|
| lead | root | GA 范围/契约冻结/集成/发布签字；兼容性政策、GA checklist、P4 plan、api-contract/web-layout/registry 文档、最终提交 | `docs/compatibility-policy.md`、`docs/ga-checklist.md`、`docs/publish-model-p4-plan.md`、`docs/p4-baseline.md`、`docs/api-contract.md`、`docs/web-layout.md`、`docs/registry-storage-mirror.md`、`docs/architecture/`、`README.md`、`docs/implementation-readiness.md`、`web/public/llms.txt`、`web/public/agent-kit/` | lead-owned |
| backend-platform | agent-2 | config/健康/限流/安全头/MCP/Registry 运维状态/契约 golden | `backend/internal/config/`、`internal/api/`、`internal/httpx/`、`internal/auth/`、`internal/policy/`、`internal/mcp/`、`internal/registry/handlers.go`、`internal/mirror/`、`internal/oauth/`、`internal/preview/`、`internal/architecture/`、`internal/contracttest/`、`backend/cmd/yaji-smoke/`；对应安全/观测文档 | task-1、task-2 |
| data-ops | agent-3 | 迁移 0016+/升级/回滚/备份恢复/GC/保留/对账/容量 SQL | `backend/migrations/`、`internal/db/`、`internal/migrate/`、`internal/registry/blobs.go`、`internal/stats/`、`backend/cmd/yaji-{gc-blobs,analytics,analytics-cleanup,backfill-p1,migrate-storage,admin}/`、`scripts/{backup,restore,migration-drill,verify-restore}.sh`、备份/生命周期/升级/容量文档 | task-3、task-4 |
| release-ops | agent-4 | Docker/离线包/compose/env/部署/回滚/发布文档 | `docker-compose.yml`、`Makefile`、`deploy/`、`scripts/{release-build,intranet-acceptance,docker-smoke,docker-wait}.sh`、部署/离线/发布/升级文档 | task-5 |
| qa-e2e | agent-5 | fresh/upgrade/backup/load/security/e2e/浏览器证据 | `scripts/{p2-e2e,p3-e2e,smoke}.sh`、新 `scripts/ga-*.sh`、`docs/verification/p4/`、`docs/ga-evidence.md` | task-6、task-7（依赖实现） |
| reviewer | 后续 spawn | 只读最终 SHA 评审（安全/权限/迁移/备份/假 PASS） | `docs/review/` | task-8（依赖 task-7） |

> 运行时 agent 名由 Agent Teams 分配（agent-N）；角色映射以任务板标题与本文为准。跨边界文件由 lead 协调，不允许两个 owner 同时写同一文件。

## 2. 任务树（Timeline `tree-fba185af156bb341`）

```text
P4 GA 收口
├─ 准备与基线
│  ├─ 工作树/团队/任务树/写入边界（done）
│  └─ 冻结基线事实并完成预升级备份（active）
├─ 兼容性基线冻结（3）
│  ├─ 现行契约与配置清单
│  ├─ compatibility-policy 与 GA checklist
│  └─ contract/golden 测试与旧契约回归守卫
├─ 迁移、升级与数据生命周期（4）
│  ├─ 迁移 0016+ 与空库/存量升级/失败回滚
│  ├─ 数据生命周期与清理可观测
│  └─ 备份/恢复/升级/回滚 runbook
├─ 安全、可观测与运维（3）
│  ├─ 安全基线与威胁模型落地
│  └─ 健康/状态/结构化日志与 incident runbook
├─ 容量、备份恢复与发布硬化（4）
│  ├─ 压测、索引与单实例容量表
│  ├─ 备份恢复覆盖 P2/P3 并演练到全新实例
│  └─ 镜像/离线包/compose/部署升级回滚
├─ GA 验收门禁（4）
│  ├─ 搭建 GA 验收脚本与证据目录
│  └─ 全门禁实跑并登记
├─ 清理与 GA 文档（3）
│  ├─ 清理旧命令/字段/路由/脚本/死配置
│  └─ 更新 README/readiness/api-contract/web-layout/registry/P4 plan/llms/Agent kit
└─ 最终评审与发布签字（2）
   ├─ 独立 reviewer 在最终 SHA 只读复评
   └─ GA 发布签字与残余风险接受
```

## 3. 首批 5 个高风险检查点

| # | 检查点 | 为什么高风险 | 必做证据 | 失败处置 |
|---|---|---|---|---|
| 1 | **预升级备份与可恢复性** | 当前 `yaji` 栈有 73 works/102 versions/274 blobs/847M 对象；备份脚本镜像推导已踩坑；错误备份会让后续所有升级/恢复失去退路 | `~/yaji-backups/p4-preupgrade-20261202T082603Z` 两文件 SHA-256 核对；恢复到全新 project 后表/对象/权限核对 | 立即停止升级；重做备份；修复脚本后再演练 |
| 2 | **迁移 head 与历史不可重写** | 提示写 0014/0015 起，实际 head 是 0015；若按错误编号新建会与历史冲突或重写 | 0001–0015 文件哈希冻结；0016+ 只增；空库/存量/失败回滚/dry-run 证据 | 回退 0016 文件；用备份恢复；重新评审 |
| 3 | **备份→全新实例恢复** | 只备份不恢复等于没备份；P2/P3 表、对象 SHA、私有权限、统计截止任一缺失即 GA 阻断 | 新 project、空卷、随机端口；migration head/P2/P3 表/对象 SHA/私有 404/smoke | 修复 restore/verify；重新演练 |
| 4 | **安全默认值与认证边界** | 当前 `healthz` 只覆盖 app+analytics；compose 存在 dev 占位密码；CSP/HSTS/限流/弱 secret 校验缺失会成为 P0/P1 | 弱默认启动失败；DB/S3/worker/mirror 故障注入；CSRF/scope/越权/限流负控；依赖/secret 扫描 | 阻断 GA；修复+回归；不接受「文档说明」代替实现 |
| 5 | **发布升级/回滚闭环** | 升级当前栈不可逆；全新部署与旧栈升级路径不同；回滚不能依赖旧兼容代码 | 备份→旧栈升级→smoke→回滚旧镜像+备份；隔离全新部署；离线包 SHA/断网启动 | 回滚到备份；修复升级顺序/脚本；重新演练 |

## 4. 实施阶段

| 阶段 | 内容 | 退出条件 |
|---|---|---|
| P4-0 基线 | 工作树、团队、任务树、边界、预升级备份、事实修正 | 备份 SHA 核对；任务板/时间树可追踪 |
| P4-1 契约/安全/健康 | compatibility policy、golden、config/头/CSRF/scope/限流、healthz、运维状态 | 契约清单+负控；`go test`/架构守卫绿 |
| P4-2 数据/恢复 | 0016+、迁移 dry-run/失败回滚、GC/孤儿/保留、backup/restore 核对 | 空库/存量/失败矩阵；恢复新实例核对 |
| P4-3 发布/容量 | compose/离线包/部署/升级/回滚；压测/索引/容量表 | 隔离部署+升级+回滚；压测有阈值与实测 |
| P4-4 验收/评审 | 全门禁、浏览器、文档清理、独立 review、签字 | G01–G22 全 PASS/APPROVE；残余风险接受 |

## 5. 门禁与证据

- 完整门禁表见 `docs/ga-checklist.md`；证据根 `docs/verification/p4/<UTC run>/`，汇总 `docs/ga-evidence.md`。
- 每项证据必须含：命令、退出码、起止 UTC、SHA/镜像 digest、脱敏日志；SKIP/未跑不得写 PASS。
- 最终独立 reviewer 必须在**最终 SHA** 复跑或抽样核验，不得引用旧 PASS。
- 历史 `docs/verification/**`、`docs/review/**` 不篡改；P4 只新增证据。

## 6. 残余风险与不做

- 单实例、无 Redis/OLAP/多区域/HA；OIDC 未完整实现；完整 Web 镜像/SPA 专用预览/邮件 Webhook/异步恶意扫描/break-glass 私有调查不在 GA 范围。
- 预览/下载票据 TTL 内仍可能有效；RustFS 卷快照绑定 Docker；统计 bot 过滤尽力而为。
- 所有残余风险必须在 `docs/ga-checklist.md` §4 登记接受人；未签字不得标 GA。
