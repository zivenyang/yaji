# 雅集 P2 独立评审交接提示词

**用途：** 新的评审会话独立复核 `p2-issues-mirror` 分支的 P2 交付。**原则：** 只读评审，不修改生产代码、迁移、测试或配置；既有 P2 评审/证据只作为“待验证声明”。

## 评审基线

| 项 | 值 |
|---|---|
| 代码 worktree | `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-issues-mirror` |
| 分支 / HEAD | `p2-issues-mirror` / `5294b62` |
| 基线 main | `a236227`（含 P1 合并与 P2 提示词） |
| 运行时冻结 SHA | `834ef75`（以 P2 最终评审记录为准） |
| 证据树 SHA | `e7a4527`（scripts/测试证据；backend/web 相对 runtime 无差异） |
| P2 迁移 | `0013_p2_issues_reports_notifications.sql`（P1 已用 0008–0012） |
| 既有材料（待验证） | `docs/review/p2-final-review.md`、`p2-final-review-agent7.md`、`docs/verification/p2/20261201T1535-final/`、`docs/verification/p2/20261201T1535-selfcheck/`、`selfverify/` |
| 范围 | P2 承诺：Issues/举报/通知 + 只读镜像；不把 P3 看板、SPA 专用预览、异步恶意扫描当 P2 缺陷 |

## 可直接复制的评审提示词

```text
你是雅集 P2 的独立评审负责人。只读评审，不修改生产代码、迁移、脚本、测试或配置；只允许在 docs/review/ 写独立评审报告。

主目录：/Users/yangziwen/workspace/git/zivenyang/yaji
P2 worktree：/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-issues-mirror
分支：p2-issues-mirror，HEAD：5294b62；基线 main：a236227；P2 运行时冻结 SHA：834ef75；证据树 SHA：e7a4527。

目标：独立判断 P2 是否可按设计合并，找出真实缺陷、假 PASS、权限/隐私/迁移/镜像回归。把 docs/review/p2-final-review*.md、docs/verification/p2/* 视为“待验证声明”，不能直接当结论。

必读：
- docs/publish-model-redesign.md（v1.5，24 项决策；P2 §3.7、§4.4/4.5/4.10/4.11、§5、§6、§8）
- docs/publish-model-p2-handoff.md、docs/publish-model-p2-plan.md（如存在）
- docs/registry-storage-mirror.md
- docs/architecture/policy-kernel.md、policy-exceptions.md
- docs/api-contract.md、docs/verification/p2/README.md
- 现有代码：internal/policy、issues、reports、notifications、mirror、api、mcp、web、migrations/0013

一、评审方式
使用 Agent Teams 分工，由你统一收敛：
- 安全/policy：Issue/Report/Notification 的读/写/治理权限、scope、私有/下架/归档/隔离、管理员内部 Issue 边界、cursor 隐私、票据/通知泄漏。
- 数据/迁移：0013、旧 feedback report 迁移、feedback 表/旧路由/旧 MCP 工具删除、issue 编号并发、fixedVersion、软删、通知表、备份恢复。
- API/MCP：Issues/评论/标签/指派/锁定/关闭、举报、通知、后台队列、镜像；错误码/幂等/游标/nextSteps；旧工具/旧路由不存在。
- 镜像：proxy/sync、catalog 增量、packument/manifest/dist、ETag、stale、purge、大小上限、304、只读/不转发 Cookie/Bearer、private/takedown。
- Web/后台：Issue 列表/详情、评论/标签/指派/锁定、举报、通知、Studio 待办/我提交的、后台 reports/issue abuse/镜像健康、总览计数；无假成功。
- 测试真实性：单测/集成/e2e/镜像/迁移/负控是否真跑；SKIP 是否合理；断言是否只看 200；测试库/桶是否隔离。

二、独立复跑门禁（串行、隔离环境）
- make verify
- go test ./internal/architecture -count=1
- YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
- make test-integration（真实 PG+RustFS；隔离库/桶；记录 runId/gitCommit/SKIP 原因）
- make smoke / make docker-smoke
- YAJI_E2E_ISOLATED=1 bash scripts/p2-e2e.sh
- bash scripts/p2-mirror-e2e.sh
- bash scripts/p2-migration-drill.sh
- bash scripts/p2-negative-controls.sh
- 如可：四个脚本 --self-check / --self-verify；记录 exit code 与原始日志。
必须核对 metadata.gitCommit 与 runtime/evidence SHA；不能把旧 PASS 或 skip 当通过。

三、P2 必查点
1) Issues：作品级编号；public/internal；公开作品可公开、私有不能公开；open/closed、stateReason、锁定、软删、标签、指派、fixedVersion/versionContext；评论/编辑/删除/时间线。
2) 所有者控制：owner 有 publish scope 才能管理；管理员只处置违规内容，不能替作者做产品决策；hidden/internal Issue 管理员无 admin scope 读 404。
3) 可见性/状态：匿名只读公开 Issue；内部 Issue 匿名/非参与者 404；cursor 不泄漏内部 ID；作品转私/下架/归档后 URL/读取/评论正确。
4) 举报：独立 reports；私密；提交者只看自己；管理员队列有内部理由；处置不自动下架；private 作品举报 decide 404 且不误处置；旧 feedback report 已迁移、feedback 表/旧路由/旧工具已删。
5) 通知：Issue/评论/关闭、takedown/restore、appeal/quarantine；已读/未读；不泄露举报人/私有来源；无通知轰炸/重复。
6) 镜像：proxy 冷/热缓存、ETag/304、origin 不可达 stale、响应体上限、sync 增量/tombstone、private/takedown 404/410、写 405、不转发 Cookie/Bearer、缓存 purge。
7) 后台：总览计数、reports、issue abuse、镜像健康；默认无首次公开审批；列表不含私有；break-glass 边界；审计。
8) 数据：0013 幂等/dry-run；P1 库迁移；旧 report 映射；feedback 删除；empty/backup restore；issue 编号并发；通知回填。
9) 架构：新入口全部走 policy.Evaluate；禁止 handler 自写权限/缓存/字节分发；静态守卫 allowlist 合理；契约路由差集为 0。
10) Web：Issue 页、举报、通知、Studio、后台；1440/390/320、明暗、中英；空状态/错误/无假成功；旧 feedback UI 已移除。
11) Agent-only：MCP 建 Issue→评论→关闭→举报→通知→查询，不打开 Web；失败 nextSteps；旧 feedback 工具不存在。
12) 回归：固定版/预览/Registry/Fork/归档/下架/收藏不被 P2 破坏。

四、可接受的 P2 例外（不要误报）
- P3 日聚合/看板、P4 GA 收口、SPA 专用预览、异步恶意扫描引擎不在 P2。
- 镜像只做包 Registry，不做完整 Web 镜像/社交/用户复制；写操作 405 是设计。
- 3 个 MockLDAP 环境型 SKIP 可豁免，但必须核对脚本判定、记录 runId/gitCommit/原因；不能把其他 SKIP 豁免。
- 既有最终评审记录的 A4 静态守卫残余、A3 游标 fail-closed 分页截断、B4/B5/B6/B8 属于已接受残余/建议 P3；核对是否如实标注、是否影响 P2 结论。
- 双 SHA（runtime 834ef75 / evidence e7a4527）必须同时记录；HEAD 5294b62 之后若只有 docs/evidence，核对 backend/web 无差异。

五、输出
写 docs/review/p2-independent-review-<日期>.md：
1. 结论：APPROVE / APPROVE WITH CONDITIONS / REJECT，是否建议合并。
2. 门禁表：命令、exit code、关键计数、SKIP 及原因、runId/gitCommit、日志路径。
3. 发现表：P0/P1/P2，file:line、证据、影响、修复建议、补测。
4. 与既有 P2 评审的差异：证实/推翻/未验证。
5. 残余风险/已知限制：是否与设计/验收文档一致。
6. 未覆盖面：明确写“未验证”，不要写 PASS。
7. 最终签署与合并条件。

开始前先输出：评审范围、分工、隔离环境、首批 5 个高风险检查点、runtime/evidence SHA 核对结果。不要修改代码；不要把既有 PASS 当结论；不要把 skip 当通过。
```

## 备注

- P2 体量大（Issues/举报/通知 + 镜像），评审可按三个工作流并行：Issues/权限、举报/通知/后台、镜像/迁移。
- 评审只读；修复另开分支/会话。
