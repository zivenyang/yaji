# 雅集 P4 GA 独立评审交接提示词

**用途：** 新的评审会话独立复核 `p4-ga` 分支的 GA 收口，确认是否具备 GA 条件。**原则：** 只读评审，不修改生产代码、迁移、脚本、部署或配置；既有 P4 评审签署只作为“待验证声明”。

## 评审基线

| 项 | 值 |
|---|---|
| P4 worktree | `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p4-ga` |
| 分支 / HEAD | `p4-ga` / `e04a594` |
| 产品运行时代码 SHA | `da865c6`；`6d7bebf` 相对其仅 docs/evidence/QA 脚本/.gitignore |
| P4 主签字 SHA | `6d7bebf`；`e9fcbd9`/`e04a594` 为 docs-only |
| 基线 main | `a674d48`（P3 已合入 + P4 提示词） |
| 迁移 head | `0016_p4_retention.sql`；0001–0015 不得重写 |
| 权威证据 | `docs/verification/p4/20261202T090800Z-final/`、`docs/verification/p4/lead-integration-20261202T085019Z/`、`docs/ga-evidence.md`、`docs/ga-checklist.md` |
| 既有评审（待验证） | `docs/review/p4-final-review-6d7bebf.md`、`p4-final-review-addendum-e9fcbd9.md`、`p4-independent-review-da865c6.md` |

## 可直接复制的评审提示词

```text
你是雅集 P4 GA 的独立评审负责人。只读评审，不修改生产代码、迁移、脚本、部署或配置；只允许在 docs/review/ 写独立评审报告。

主目录：/Users/yangziwen/workspace/git/zivenyang/yaji
P4 worktree：/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p4-ga
分支：p4-ga，HEAD：e04a594；产品运行时代码：da865c6；P4 主签字 SHA：6d7bebf；基线 main：a674d48；迁移 head：0016。

目标：独立判断 P4 是否达到 GA 条件，找出真实 P0/P1、假 PASS、证据错配、迁移/恢复/安全/发布缺陷。既有 APPROVE、P4 验收文档、ga-evidence、review 文件只作为“待验证声明”，不能直接当结论。

必读：
- docs/publish-model-redesign.md §1.6/§7/§8.1 P4/§9
- docs/publish-model-p4-plan.md、docs/ga-checklist.md、docs/ga-evidence.md、docs/p4-baseline.md
- docs/compatibility-policy.md、docs/contract inventory、docs/capacity.md、docs/backup-restore.md、docs/upgrade-rollback.md
- docs/api-contract.md、registry-storage-mirror.md、web-layout.md、implementation-readiness.md
- docs/architecture/policy-kernel.md、policy-exceptions.md
- scripts/ga-*.sh、scripts/migration-drill.sh、restore/verify-restore、release-build、docker-smoke
- migrations/0001–0016、backend/cmd、deploy/

一、评审方式
使用 Agent Teams，由你统一收敛：
- 安全：配置/弱 secret、public 模式、Cookie/CSRF/CSP/HSTS、S3 私有、OAuth/MCP scope、admin/break-glass、限流/SSRF/上传/zip/镜像 token/日志脱敏、依赖与 secret。
- 数据/恢复：0016、空库/P2/P3 存量升级、失败回滚、dry-run、备份→全新实例恢复、对象 SHA、P2/P3 表、私有权限、GC/retention/孤儿对象。
- 发布/运维：compose/env/镜像 digest/离线包/升级当前栈/回滚/再升级/健康/降级/容量/告警/runbook。
- 契约：API/MCP/Registry/配置/迁移 head 冻结；旧字段/旧路由/golden；P1/P2/P3 回归。
- 测试真实性：证据 SHA/runId/退出码/计数/非空 checks/日志；skip/NOT RUN 不得算 PASS；docker-smoke/verify-install 等措辞与实际证据。
- GA 流程：残余风险接受人、G22、用户签字；reviewer 不代替用户签风险。

二、必须复跑/核验
- make verify（gofmt/vet/build/Go 单测/架构 strict/Web typecheck/test/build）
- 隔离集成（真实 PG+RustFS，独立库/桶）
- GA fresh e2e、security、load、browser、docker-smoke；migration-drill
- 空库 0001→0016；P2/P3 存量→0016；失败回滚；dry-run 零写
- 备份→全新 compose 项目恢复→verify-restore→smoke；对象 SHA/表计数/私有 404/bucket 私有
- 当前栈升级→smoke→回滚旧镜像+旧 compose→healthz/smoke→再升级
- 安全负控：弱默认启动失败、CSRF/scope/限流/SSRF/上传/zip/CSP/S3 私有/日志脱敏/依赖扫描
- 容量压测：至少复跑/核验指标与阈值，不当成生产承诺
- 浏览器：1440/390/320、明暗、中英；关键页真实 API/无 console/CSP 错误

三、P4 必查点
1) 迁移 0016 只增不改 0001–0015；head/golden SHA 一致；空库/存量/失败回滚/dry-run。
2) 备份覆盖 PostgreSQL+RustFS+配置；恢复新 project 后 P2/P3 表/对象/统计/权限/私有 404 完整；失败历史透明。
3) 升级当前栈与回滚闭环；旧镜像/旧 compose 行为；回滚后 DB head 与数据安全；再升级。
4) 弱 secret/public 模式强制失败；Cookie/CSRF/CSP/HSTS/S3/票据/预览/镜像 token；无敏感日志/证据。
5) OAuth/MCP scopes、admin 工具双条件、限流/配额、SSRF/重定向、上传/zip bomb/预览沙箱。
6) 数据生命周期：blobs refcount/GC/孤儿、上传临时、票据、analytics 30d/24m、seen、audit；清理只在已聚合后删事件；dry-run。
7) 健康/降级语义：DB/S3/worker/mirror 故障时 status 不误报 ok；admin 状态不泄露。
8) 容量/索引：压测数据与阈值、单实例容量表、失败尝试保留；不把本机小压测当生产承诺。
9) 发布：镜像 digest/离线包/无公网依赖/全新部署/升级/回滚；G16 的 verify-install 证据不得凭空。
10) 契约冻结：API/MCP/Registry/配置/迁移 head；旧字段/路由/golden；P1/P2/P3 回归。
11) 证据：每个 gate 有 command/metadata/run.log/result/checks；PASS 与 exit=0/fail=0 一致；NO SKIP 冒充 PASS；gitCommit 与候选一致。
12) 残余风险：6 项 OPEN、3 项 OPEN-ACCEPTED（历史缺 blobs、images.tar.gz 未本机构建、验证镜像 user-env 替代）是否有明确接受人/用户签字；G22 是否真的闭环。
13) 清理：旧代码/字段/路由/脚本/配置删除是否有依据；迁移/审计/合规数据未被误删。
14) 文档：README/readiness/api-contract/web-layout/registry/GA/运维/安全/容量/恢复/llms/Agent kit 与实现一致。

四、可接受边界（不要误报）
- 单实例、无 HA/Redis/OLAP/多区域；OIDC/真实 LDAP/完整 Web 镜像/SPA 专用预览/邮件/异步恶意扫描不在 GA。
- 预览/下载票据 TTL 内有效；bot 过滤尽力而为；RustFS 快照绑定 Docker；CSP unsafe-inline；intranet dev secret 仅告警；healthz 故障可 200+degraded 但必须明示。
- 本机小规模压测不是生产容量承诺；浏览器认证可用 Cookie 注入但登录协议另由集成/e2e 覆盖。
- 已有 P1/P2/P3 接受残余不在 P4 重新升级，除非 P4 改动使其恶化。

五、输出
写 docs/review/p4-independent-review-<日期>.md：
1. 结论：APPROVE / APPROVE WITH CONDITIONS / REJECT；是否建议 GA/合并。
2. 门禁表：命令、exit code、计数/checks、SKIP/NOT RUN、runId/gitCommit、日志路径。
3. 发现表：P0/P1/P2，file:line、证据、影响、修复建议、补测。
4. 与既有 P4 APPROVE/证据的差异：证实/推翻/未验证。
5. 安全/迁移/恢复/发布/容量的独立结论。
6. 残余风险与接受人：哪些必须用户/运维签字，reviewer 不代签。
7. 未覆盖面写“未验证”，不要写 PASS。
8. GA 条件与最终签署；若只对 docs delta 复审，明确范围。

开始前先输出：评审范围、分工、隔离环境、运行时/证据 SHA、首批 5 个高风险检查点、备份/恢复与回滚计划。不要修改代码；不要把既有 APPROVE 当结论；不要把 skip/NOT RUN 当 PASS；不要在未备份时操作 yaji 栈。
```

## 备注

- P4 的核心是“可安全运营、可升级、可恢复、契约冻结”，不是功能数量。
- 任何迁移/恢复/清理/升级操作前先备份；禁止把测试库/测试卷指向已有业务数据。
- P4 代码已冻结在 `da865c6`；`6d7bebf`/`e9fcbd9`/`e04a594` 为证据/文档。若发现产品代码差异，核对 `git diff da865c6..HEAD -- backend web deploy docker-compose.yml Makefile`。
