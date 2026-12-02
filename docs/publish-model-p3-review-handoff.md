# 雅集 P3 独立评审交接提示词

**用途：** 新的评审会话独立复核 `p3-analytics` 分支的 P3 运营统计交付。**原则：** 只读评审，不修改生产代码、迁移、测试或配置；既有验收/证据只作为“待验证声明”。

## 评审基线

| 项 | 值 |
|---|---|
| P3 worktree | `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p3-analytics` |
| 分支 / HEAD | `p3-analytics` / `704a318` |
| 运行时冻结 SHA | `5910f23`（`5910f23..704a318` 仅 docs/evidence） |
| 基线 main | `d40b2d7`（P1/P2 已合并 + P3 提示词） |
| P3 迁移 | `0014_p3_analytics.sql`（P1 0008–0012、P2 0013 已用） |
| 既有材料（待验证） | `docs/publish-model-p3-plan.md`、`docs/verification/p3/README.md`、`docs/verification/p3/gates-20261202T051500Z/`、`docs/verification/p3-e2e/final7-20261202T052219Z/`、`docs/verification/p3-browser/` |

## 可直接复制的评审提示词

```text
你是雅集 P3 的独立评审负责人。只读评审，不修改生产代码、迁移、脚本、测试或配置；只允许在 docs/review/ 写独立评审报告。

主目录：/Users/yangziwen/workspace/git/zivenyang/yaji
P3 worktree：/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p3-analytics
分支：p3-analytics，HEAD：704a318；运行时冻结 SHA：5910f23；基线 main：d40b2d7。

目标：独立判断 P3 运营统计是否可按设计合并，找出真实指标错误、隐私泄漏、聚合/留存缺陷、权限错误、假 PASS 与回归。docs/verification/p3/*、docs/publish-model-p3-plan.md 只作为“待验证声明”，不能直接当结论。

必读：
- docs/publish-model-redesign.md §3.8/§4.7/§5/§6（v1.5）
- docs/publish-model-p3-plan.md（指标口径/契约/迁移/门禁）
- docs/api-contract.md、docs/web-layout.md、docs/implementation-readiness.md
- docs/architecture/policy-kernel.md、policy-exceptions.md
- 现有 P3 代码：backend/internal/analytics、stats、api、migrations/0014、web/src/features/analytics.tsx、scripts/p3-e2e.sh

一、评审方式
使用 Agent Teams，由你统一收敛：
- 安全/隐私：visitor_key/actor_id/IP/UA/原始 Referer/URL 是否泄漏；owner/admin/匿名/Agent 边界；公开安装量开关；浏览量绝不公开。
- 指标正确性：views 30 分钟去重、owner/admin/MCP/HEAD/bot 排除；installs/installers 的版本/天口径；preview/fork/like/bookmark/Issue/comment 来源；来源分类。
- 聚合/留存：UTC 日界、近 7 天重算、迟到事件、锁、幂等、baseline 对账、24 个月留存、30 天事件清理、cleanup 只在已聚合后删除。
- API/MCP/CSV：range 7/30/90、补零、dataThrough/lastAggregatedAt、conversion null、版本 Top/100、来源 Top 10、recent 固定 30 天；CSV 列/顺序/权限/空数据。
- Web/UX：Studio 账户/作品看板、范围 URL、空状态/截止、公开安装量、响应式/明暗/中英、无假成功。
- 测试真实性：verify/集成/smoke/docker-smoke/e2e 是否真跑；证据 SHA/runId/计数；skip 是否合理；断言是否只看 200。

二、必须复跑的门禁（隔离环境）
- make verify
- go test ./internal/architecture -count=1
- YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
- YAJI_TEST_ISOLATION=1 make test-integration（真实 PG+RustFS；隔离库/桶）
- make smoke / make docker-smoke（按 P3 文档使用一次性项目；记录实例/端口/密码来源，不连共享栈）
- bash scripts/p3-e2e.sh（严格模式；按脚本头注释提供 BASE_URL/DB；记录 runId/gitCommit/计数）
- 浏览器 1440/390/320、明暗、中英；Studio 账户/作品看板、公开安装量开关、CSV
- 迁移/清理演练：空库 0001→0014、P2 库 0013→0014、重复聚合、迟到事件、24 个月 baseline、30 天清理 dry-run
所有证据写入独立 scratch 目录；不修改生产树。

三、P3 必查点
1) views：仅 Web 详情；X-Yaji-Surface: web + 同源；HEAD/bot/prefetch/MCP/Agent 不计；owner/admin 不计；30 分钟 visitor+work 去重；重复不增加。
2) viewers/installers：按 UTC 天去重；跨天重复是接受的日次之和，API/文案不得宣称区间独立访客。
3) installs：确定性 tarball 成功下载完成；visitor+work+version+天；owner/admin 排除；Agent/Registry 下载口径；同一访客同日同作品只算一个安装用户。
4) previews：票据首次成功兑换；版本/天去重。
5) forks/likes/bookmarks/Issue/comments：从关系表按天聚合；Issue/评论排除 deleted/hidden；与列表计数不矛盾。
6) referrers：feed/search/user/direct/external:<domain>；不保存路径/query/完整 URL；真实 SPA 来源只在详情页产生；Issue/预览/Studio 的 getWork 不计浏览。
7) 公开安装量：showInstallCount=false 时匿名/非 owner 的 API/WorkCard/详情/MCP 不显示；owner 仍可见；浏览量从不公开。
8) API：range 仅 7d/30d/90d；series 长度 N 零填充；7d 的版本/来源不能用 30 天；recent 固定 30 行；dataThrough 只到成功聚合日；错误 400/401/403/404/500 均 private,no-store。
9) CSV：固定列/UTF-8 无 BOM/排序/空数据仅表头/权限。
10) worker：UTC、7 天回算、新事件日期、advisory lock、repeatable read、失败隔离、健康/admin 状态；不阻断主业务。
11) 对账：baseline + 日表 = works.view_count/install_count；并发实时自增 CAS 不覆盖；失败/锁跳过可见。
12) 清理：原始事件仅删除已有日聚合的日期；30 天/24 个月/seen；24 个月日表删前并入 baseline；dry-run 不写库。
13) 隐私：聚合表/API/CSV/MCP/日志无 visitor_key、actor_id、IP、UA、Referer、原始 URL；raw analytics_events 仅按 0008 存 HMAC。
14) 迁移：0014 空库/P2 库/失败回滚；不改 0008–0013；索引/约束/触发器正确。
15) 回归：P1 发布/治理/归档/收藏/Registry、P2 Issues/举报/通知/镜像不被统计改动破坏。
16) 测试真实性：P3 严格 e2e 不得把 skip/空检查当 PASS；证据 metadata.gitCommit 与候选一致；浏览器截图不替代 API 数值证明；CSV 需实际下载核对。

四、可接受边界（不要误报）
- P4/SPA 专用预览/实时大屏/第三方 SDK/跨实例/用户画像/公开浏览量不在 P3。
- UTC 是冻结口径；不做本地时区。
- 日次 viewers/installers 不是跨天独立人数；文案/契约已明确则不作为缺陷。
- 浏览器未覆盖全部 320/390/主题/语言交叉组合、Safari/Firefox/读屏、CSV 实际下载/错误态，若文档如实标注为未验证，不冒充 PASS。
- MockLDAP 3 个环境型 SKIP 仍可豁免并记录原因；shellcheck 未安装等静态 SKIP 不折算 PASS。
- P1/P2 既有已接受残余不在 P3 重新升级，除非 P3 改动使其恶化。

五、输出
写 docs/review/p3-independent-review-<日期>.md：
1. 结论：APPROVE / APPROVE WITH CONDITIONS / REJECT，是否建议合并。
2. 门禁表：命令、exit code、关键计数、SKIP 原因、runId/gitCommit、日志路径。
3. 发现表：P0/P1/P2，file:line、证据、影响、修复建议、补测。
4. 与既有 P3 验收的差异：证实/推翻/未验证。
5. 指标矩阵：views/installs/installers/previews/referrers 的边界与隐私核对。
6. 残余风险/已知限制。
7. 未覆盖面明确写“未验证”，不要写 PASS。
8. 最终签署与合并条件。

开始前先输出：评审范围、分工、隔离环境、运行时/证据 SHA、首批 5 个高风险检查点。不要修改代码；不要把既有 179/0 当结论；不要把 skip 当通过。
```

## 备注

- P3 的核心不是“有图表”，而是**指标口径、去重、隐私、聚合可重算**；评审应优先攻击这些点。
- P3 代码冻结在 `5910f23`；`704a318` 仅证据/文档。若发现代码差异，核对 `git diff 5910f23..704a318 -- backend web scripts migrations`。
- 评审只读；修复另开分支/会话。
