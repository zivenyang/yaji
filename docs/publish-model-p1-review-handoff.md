# 雅集 P1 独立评审交接提示词

**用途：** 交给新的评审会话，独立复核 `p1-publish-model` 分支的 P1 交付。**原则：** 只读评审，不修改生产代码、迁移或测试；已有评审/验收文档只作为“待验证声明”，不作为结论依据。

## 评审基线

| 项 | 值 |
|---|---|
| 代码 worktree | `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model` |
| 分支 / HEAD | `p1-publish-model` / `45af72d` |
| 基线 main | `a67673c`（设计文档与 P1 计划） |
| 设计依据 | `docs/publish-model-redesign.md` v1.5（24 项决策）、`docs/publish-model-p1-plan.md` §6、`docs/artifact-registry.md`、`docs/registry-storage-mirror.md` |
| 既有验收/评审（待验证） | `docs/verification/p1-acceptance.md`、`docs/review/*.md`、`docs/contract-audit-p1.md`、`docs/p1-migration-runbook.md` |
| 范围 | P1 已承诺内容；不把 P2/P3 的 Issues/举报/通知、镜像 proxy/sync、SPA 专用预览、异步恶意扫描当作 P1 缺陷 |

## 可直接复制的评审提示词

```text
你是雅集 P1 的独立评审负责人。只读评审，不修改生产代码、迁移、脚本或测试；只允许在 docs/review/ 写独立评审报告，并在任务板/时间线记录结论。

仓库主目录：/Users/yangziwen/workspace/git/zivenyang/yaji
P1 代码 worktree：/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model
分支：p1-publish-model，HEAD：45af72d，基线 main：a67673c。

目标：独立判断 P1 是否可按设计交付，找出真实缺陷、假 PASS、遗漏边界与回归风险。不要复述既有评审结论；把 docs/verification/p1-acceptance.md、docs/review/*.md、docs/contract-audit-p1.md 视为“待验证声明”，逐项抽查或复跑。

必读：
- docs/publish-model-redesign.md（v1.5，24 项决策）
- docs/publish-model-p1-plan.md（P1 范围/任务/验收）
- docs/artifact-registry.md、docs/registry-storage-mirror.md
- docs/api-contract.md、docs/implementation-readiness.md
- P1 分支的 docs/verification/p1-acceptance.md、docs/review/*.md、docs/contract-audit-p1.md、docs/p1-migration-runbook.md

一、评审方式
1. 使用 Agent Teams 分工，但评审输出由你统一收敛：
   - 安全/权限评审：六种有效状态、owner/admin/stranger/agent、私有/下架/归档/隔离、票据、break-glass、后台边界。
   - 存储/迁移评审：0008/0009、确定性 tarball、blobs/manifest、Registry、回填、旧对象清理、GC、备份恢复。
   - API/MCP/契约评审：路由/字段/错误码/scope/幂等/nextSteps/旧字段旧路由是否真的删除。
   - Web/UX评审：首屏体验、固定版/dist/协议/状态、归档/下架/预发布/文档集、后台流程、社交/运营、i18n/响应式。
   - 测试真实性评审：单测/集成/e2e/smoke 是否真跑、是否 skip 冒充 PASS、断言是否够强、测试库/桶是否隔离。
2. 每个子评审先读设计，再读实现；用 `git diff main...HEAD` 聚焦变更，不做全仓逐行。
3. 任何“PASS”必须有可复现命令/原始输出/文件:行号；不能只引用既有报告。
4. 不修改代码。发现问题写清：严重级别、位置、触发条件、影响、建议修复、需要补的测试。

二、必查门禁（从干净环境/隔离库桶复跑）
- `make verify`（gofmt/vet/build/Go 单测/Web typecheck/test/build）。
- `make test-integration`（真实 PostgreSQL + RustFS；确认测试库/桶隔离，禁止指向开发库）。
- `make smoke` 和 `make docker-smoke`（新契约；旧字段/旧路由不应残留）。
- `YAJI_E2E_STRICT=1 scripts/p1-e2e.sh`（严格模式；检查 SKIP 是否合理）。
- 迁移：0007→0009、dry-run、幂等、失败回滚、旧对象清理、backup→restore。
- 浏览器/真实 API：1440/390/320、明暗、中英；至少抽查发布、归档、下架/申诉、文档集、协议冲突、收藏。

三、P1 必查点
1. 发布默认放行：公开无 202/审批；manual 模式才审批；下架不受 manual 影响。
2. 默认版本：SemVer 最高正式版；@latest 不指预发布；@next 预发布；撤回/隔离回退；固定版不漂移。
3. 包标识：@owner/slug、拼音、重名、首次发布后锁定、别名 308/redirectedTo、availability、墓碑。
4. 类型：doc/single、doc/collection、site、bundle、kindStatus、无类型下拉、源码包不伪装可运行。
5. 版权协议：版本快照、作品默认值、LICENSE/manifest/SPDX 头发现、冲突由作者手动选择优先、原始文件保留、发布后不可改。
6. 存储/Registry：确定性 tarball（同输入同 SHA-256）、dist_sha256/manifest、content-addressed blobs、无公共 blob 枚举、Registry 只读、private/takedown 404/410、ETag。
7. 上传：单文件/分片/续传/摘要/过期/清理/幂等；完成才生成 dist；不要信任前端。
8. 治理：作品级下架/恢复、版本隔离、申诉、举报（P2 范围不要冒充）、审计、通知边界；管理员不能改作者内容/可见性/默认/类型/协议。
9. 后台流程：默认无首次公开审批队列；manual 才显示；总览计数、内容治理列表（公开+已下架）、私有 break-glass、Registry 健康；不能有旧审批/质量队列残留。
10. MCP：55 工具/全量 owner+admin 动作、scope、错误语义、nextSteps、幂等、无“请到 Web 继续”、旧工具名/旧字段不存在。
11. 事件：浏览/预览/安装/Fork、30 分钟浏览去重、按天安装去重、owner 排除、MCP 不计浏览、无原始 IP、失败不阻断。
12. Web：首屏可体验；固定版/dist_sha256/协议/格式/验证/精选/归档/下架/隔离状态分开；分享锁固定版；社交/运营可用；无假成功。
13. 回归：固定链接、下载摘要、预览票据、Fork、转私/撤回后的票据撤销；旧 `versions/<id>/...` 迁移后删除；旧字段/旧路由/旧审批不存在。
14. 测试真实性：P1 测试不能大量 Skip；断言不能只看 HTTP 200；e2e 要核对字节/摘要/状态；测试名称与场景一致；不要用 mock 代替真实 PG/RustFS/E2E。

四、可接受的 P1 例外（不要误报为缺陷）
- Issues/举报/通知 P2 替换旧 feedback；P1 沿用旧 report 队列作为治理兜底。
- 镜像 proxy/sync P2；P1 只有只读 Registry。
- Vue/React 专用 SPA 预览后置；P1 只保证单 HTML/简单相对路径静态站。
- 异步恶意扫描器 P1 只交付 quarantined 状态/隔离 API/队列，不交付扫描引擎。
- 双人下架审批、R-03 孤儿对象桶级扫描等已记录的 P2/已知限制；必须核对文档是否如实标注，而不是直接放过。

五、输出
写 docs/review/p1-independent-review-<日期>.md，包含：
1. 结论：APPROVE / APPROVE WITH CONDITIONS / REJECT；是否建议合并。
2. 门禁复跑表：命令、exit code、关键计数、原始日志路径。
3. 发现表：P0（阻断）/P1（必须修）/P2（建议），列 file:line、证据、影响、修复建议、补测。
4. 与既有评审的差异：哪些声明被证实、哪些被推翻、哪些未验证。
5. 残余风险/已知限制：是否与设计一致，是否有未文档化行为。
6. 未覆盖面：明确写“未验证”，不要写 PASS。
7. 最终签署：是否允许合并、附条件、需要的复审项。

开始前先输出：评审范围、分工、隔离环境、首批 5 个高风险检查点。不要把既有 docs/review 的 PASS 当结论；不要把 skip 当通过；不要修改代码。
```

## 备注

- 评审报告建议独立落盘，不与实现者的 `docs/review/` 混写。
- 如需修复，另开会话/分支；评审会话保持只读。
