# 雅集 P3 实施交接提示词

**用途：** 新会话按已确认设计落地 P3：日聚合、浏览/安装/版本/来源分析、创作者看板、公开安装量。**基线：** `main@aecffa7`（P1、P2 已完成并合并）。**设计依据：** `docs/publish-model-redesign.md` v1.5 §3.8/§4.7/§5/§6，现有 `backend/internal/analytics`、`0008` 统计表、`0013` P2 迁移。

## 可直接复制的提示词

```text
你是雅集 P3 实施的总负责人（lead）。仓库：/Users/yangziwen/workspace/git/zivenyang/yaji。基线 main：aecffa7（P1/P2 已合并）。从 main 新建 worktree/branch，例如 p3-analytics。本轮目标：完整落地 P3 运营统计；不做 P4 GA、SPA 专用预览、实时大屏、第三方统计 SDK、跨实例遥测。

先读：
- docs/publish-model-redesign.md（§3.8 口径、§4.7 数据、§5 API/MCP、§6 Web）
- docs/api-contract.md、docs/web-layout.md、docs/implementation-readiness.md
- docs/architecture/policy-kernel.md、policy-exceptions.md
- backend/internal/analytics（现有采集/去重/HMAC）、backend/internal/api/stats_handlers.go、works_service.go
- backend/migrations/0008_p1_publish_model.sql（analytics_events/analytics_seen/works.view_count/install_count）与 0013 P2 迁移
- 现有 Studio/详情页统计展示、WorkCard stats、admin overview

先核对现状，不要重复造采集器：
- 0008 已有 analytics_events/analytics_seen 与 works.view_count/install_count；P1 已接入 work.view/version.preview/version.install/work.fork 等（以实际代码为准）。
- 现有 analytics_seen 使用 bucket_key（30 分钟槽/日期），不是设计稿旧文的 bucket_date 单一形态；以实际 schema 为准，新增 0014 只做 P3 日聚合/来源/导出需要的表。
- P1/P2 已合并，迁移编号 0014 起；不修改 0008–0013 历史。

一、P3 范围
1) 日聚合
- work_stats_daily：views、viewers、previews、installs、installers、forks、likes、bookmarks、issues_opened、comments。
- work_version_stats_daily：版本级 views、installs、installers。
- 来源：feed/search/user/direct/external:<domain>，按作品/天/来源聚合（新增 P3 表或 JSON，先冻结契约）。
- 自然日统一 UTC（与事件 occurred_at 一致），API 标明时区；P3 不做本地时区。
- worker 幂等：可重算最近 N 天（建议 7 天，吸收迟到事件）；日表 upsert；不要每次全表重算。
- works.view_count/install_count 与日表对账；页面显示“数据截至 …”，不伪造实时。
- 原始事件保留 30 天，日聚合保留 24 个月；analytics_seen 按天清理；清理任务可 dry-run。
2) API
- GET /api/me/analytics?range=7d|30d|90d：账户级总览 + 按作品排序。
- GET /api/works/{workId}/analytics?range=：作品趋势、版本分布、来源 Top 10、最近 30 天明细。
- 可选 CSV 导出（设计 §3.8.4）：/api/me/analytics/export.csv、/api/works/{workId}/analytics/export.csv；先冻结列与权限。
- 公开安装量：WorkCard/详情按 works.show_install_count 返回聚合 installs；浏览量绝不公开。
- 所有新入口走 backend/internal/policy.Evaluate；新增 read_analytics 动作；owner/admin 边界；响应 private,no-store + Vary。
- 不返回 visitor_key/actor_id/IP/UA/原始来源 URL；只返回聚合。
3) MCP
- yaji_get_account_analytics、yaji_get_work_analytics（scope yaji:read；owner 校验；数字/日期范围与 HTTP 一致）。
- 不返回个体访客；失败给 nextSteps；MCP-only 也必须能看统计。
4) Web
- /studio/analytics：账户级看板，7/30/90 切换，趋势、安装/浏览转化率、按作品排序、空状态/数据截止。
- /studio/works/$workId/analytics：作品级趋势、版本分布、来源 Top、最近 30 天明细、CSV 导出（如契约冻结）。
- 详情/作品卡：公开安装量（showInstallCount 开）；浏览量仅 owner 看；文案“安装量（下载完成）”。
- 不新增第三方图表库；优先 SVG/CSS/现有组件；响应式 1440/390/320、明暗、中英。
- 归档/下架/私有作品：owner 看历史；公开面不泄露 views/个体数据。
5) 运维/健康
- worker 启动、周期、advisory lock（单实例）；失败只记日志/健康状态，不阻断主业务。
- 提供最后聚合日/最近错误/清理状态给 admin/健康检查；不要泄露个体数据。

P3 不做：第三方统计 SDK、跨实例遥测、用户画像、广告归因、实时大屏、公开浏览量、Redis/OLAP 新基础设施、P4。

二、采集口径（必须按设计核对）
- views：Web 详情成功加载，X-Yaji-Surface: web + 同源；30 分钟窗口按 visitor+work 去重；owner/admin 排除；HEAD/bot/prefetch 过滤；MCP/Agent 不计浏览。
- viewers：自然日 visitor 去重。
- previews：预览票据首次成功兑换；visitor+work+version+天。
- installs：确定性 tarball 成功下载完成（含 Agent）；visitor+work+version+天；owner/admin 排除。
- installers：自然日 visitor 去重。
- 来源：只保留分类/域名，不保留完整 URL。
- Issue/评论/Fork/点赞/收藏：优先从关系表按天聚合，避免重复事件源；Issue 计数要排除 hidden/deleted/private 规则。

三、团队与写入边界（Agent Teams）
先 list_agents、建 timeline tree、team_task_create 写 write_scopes/blocked_by；claim→实现→自测→review→complete。
建议 6 人：
1) lead：架构/策略/契约/集成/评审/e2e/文档。
2) backend-analytics：聚合 worker、日表、来源、范围查询、清理、对账；internal/analytics、internal/stats。
3) backend-platform：迁移 0014、policy read_analytics、API/MCP、错误码/幂等、健康状态；migrations/0014、server.go、mcp。
4) frontend：Studio 账户/作品看板、趋势/版本/来源/CSV、公开安装量、空状态/i18n/响应式；只改 web/src。
5) qa-e2e：统计单测/集成/严格 e2e/浏览器证据；不改生产代码。
6) reviewer：只读评审聚合正确性、PII、权限、假 PASS。
同一文件同一时间只允许一个 owner。

四、验收门禁
- make verify；go test ./internal/architecture；YAJI_ARCH_STRICT_ROUTES=1。
- make test-integration（真实 PG+RustFS，隔离库/桶）。
- make smoke / make docker-smoke（新契约；旧 P1/P2 不回归）。
- 新增 scripts/p3-e2e.sh（严格）：造事件→worker→API/Web/MCP；失败非零。
- 浏览器 1440/390/320、明暗、中英；Studio 账户/作品看板、空状态、CSV。
- 聚合演练：空表、重复运行、迟到事件、owner 排除、30 天清理、24 个月边界、worker 故障。
- 数据/隐私审计：DB/API/日志无 IP/UA/visitor_key/actor_id/原始 URL。

五、E2E 关键节点
1) 匿名 Web 详情 → view/viewer；30 分钟内重复只计 1；owner 打开不计；MCP 不计。
2) 下载固定版本 → installs/installers；同日重复只计 1；不同版本按 work install 口径正确。
3) 预览票据兑换、Fork、Issue/评论/点赞/收藏 → 日表对应指标。
4) worker 重跑幂等；迟到事件回算近 7 天；works 累计对账。
5) 7/30/90 范围、无数据日期补零、数据截止、UTC 标注。
6) 版本分布/来源 Top/公开安装量开关：关闭后公开面不显示安装量，owner 仍可见。
7) private/归档/下架：owner 可见历史，公开面不泄露 views/个体；MCP owner-only。
8) Studio 账户/作品看板、MCP-only 统计、CSV 列/权限。
9) 清理：30 天原始事件、seen、24 个月聚合；失败不破坏主业务。

六、交付
- 迁移 0014；更新 api-contract、web-layout、implementation-readiness、publish-model-p3-plan（新建）、llms/Agent kit。
- 从 main aecffa7 新建分支/worktree；小步提交；不提交 .env/token/Cookie/私有数据。
- 最终回复：完成项、门禁结果、迁移/worker 部署方式、数据截止/时区、残余风险、P4 遗留。

开始前先输出：团队名单、任务树、写入边界、首批 5 个高风险检查点、P3 指标/契约冻结清单。不要把 P3 做成实时大屏，不要暴露个体访客，不要重复造采集器。
```

## 备注

- P3 是“可信的运营统计”，不是广告归因；口径与隐私优先于数据量。
- 建议先做 worker + 日表 + API，再上 Web；公开安装量与 owner 明细分开验收。
