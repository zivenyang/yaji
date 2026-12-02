# 雅集 P3 实施计划与契约冻结（运营统计）

**状态：** 2026-12-02 契约冻结（v1）。**基线：** `main@aecffa7`（另含 docs-only P3 交接提示词提交 d40b2d7）；工作分支 `p3-analytics`（worktree：`.agents/worktrees/p3-analytics`）。**设计依据：** `publish-model-redesign.md` v1.5 §3.8/§4.7/§5/§6、`api-contract.md`、`web-layout.md`、`architecture/policy-kernel.md`。

> 本文是 P3 并行实施的唯一事实源。实现与本文冲突时先改本文并经 lead 裁决；HTTP/MCP/Web 不得各自解释契约。迁移编号 P1 已用 `0008–0012`、P2 用 `0013`，P3 使用 **`0014`**。**不修改 0008–0013。**

## 0. 范围与不做

**纳入：** 日聚合（作品/版本/来源）、幂等 worker（UTC、近 7 天重算、advisory lock）、留存清理（原始 30 天/日聚合 24 个月/seen 按天，dry-run）、works 累计计数对账、账户/作品统计 API、CSV、公开安装量、MCP 两个工具、Studio 账户/作品看板、健康/管理状态、契约/文档/门禁。

**不做：** P4 GA、SPA 专用预览、实时大屏、第三方统计 SDK、跨实例遥测、用户画像/广告归因、公开浏览量、Redis/OLAP、本地时区、事件级明细导出、个体访客任何形式返回。

## 1. 现状与复用（不重复造采集器）

- `0008` 已有 `analytics_events`（id/work_id/version_id/event_type/visitor_key/actor_id/source/occurred_at）与 `analytics_seen`（bucket_key 为 30 分钟槽或日期，bucket_date 清理）；`works.view_count/install_count` 为累计计数。
- P1 已接入：详情 `work.view`（`X-Yaji-Surface: web` + 同源 + owner/admin/bot/HEAD/prefetch 排除 + 30 分钟 visitor+work 去重）、下载完成 `version.install`（含 Agent/Registry/packages）、预览兑换 `version.preview`、Fork `work.fork`；visitor key 为 HMAC 截断，库中无原始 IP/UA。
- P3 只新增：`analytics_events.recorded_at`、日聚合表、来源分类、聚合 worker、查询 API/CSV/MCP、Web 看板、公开安装量展示。

## 2. 指标口径（冻结）

| 指标 | 定义 | 去重/排除 | 可见性 |
|---|---|---|---|
| `views` | Web 详情成功加载（服务端收到带 workId 的详情请求） | visitor+work 30 分钟窗口；仅 `X-Yaji-Surface: web` 且 Origin/Referer 同源；HEAD/bot/prefetch、MCP/Agent、owner/admin 不计 | owner/admin（聚合） |
| `viewers` | 自然日 visitor 去重 | UTC 日；来源同上 | owner/admin |
| `previews` | 预览票据首次成功兑换 | visitor+work+version+UTC 天 | owner/admin |
| `installs` | 已发布版本确定性 tarball 成功取走（含 Agent） | visitor+work+version+UTC 天；owner/admin 排除 | 公开聚合按 `showInstallCount` + owner 明细 |
| `installers` | 自然日下载者去重 | visitor+UTC 天 | owner/admin |
| `forks` | 由该作品 Fork 出的子作品 | 关系表 `works.forked_from_work_id` 按 `created_at` 日聚合 | owner/admin |
| `likes` | 作品点赞关系 | `likes` 按 `created_at` 日聚合 | 公开计数沿用现有 |
| `bookmarks` | 作品级收藏关系 | `bookmarks` 按 `created_at` 日聚合 | owner/admin 日表；公开卡沿用关系计数 |
| `issues_opened` | 新建 Issue | `issues.created_at` 按日；排除 `deleted_at`、`hidden_at`；不按 visibility 过滤（owner 可见内部 Issue） | owner/admin |
| `comments` | Issue 评论 | `issue_comments.created_at` 按日；排除删除评论与已删除 Issue；hidden Issue 评论也不计 | owner/admin |
| `referrers` | 详情页来源 | 仅 work.view；`feed/search/user/direct/external:<domain>` 按天；不存路径/query/完整 URL | owner/admin，Top 10 |

**安装量诚实命名：** 平台只能证明“客户端成功取走固定版本包”，UI 文案统一「安装量（下载完成）」并加 tooltip；不得表述为真实使用量。

**去重口径（实现事实）：** `viewers` 是各 UTC 自然日对 `visitor_key` 去重后的**日次之和**，`installers` 是各 UTC 自然日对下载者去重后的**日次之和**；同一访客/下载者跨天会重复计入，因此 `totals.viewers/installers` **不是**「区间独立访客/独立下载者」，P3 不提供跨天去重人数。`views/installs/previews/forks/likes/bookmarks/issuesOpened/comments` 均为事件/关系行按日计数，可跨天直接相加。

**自然日与时区：** 全部 UTC；API 返回 `timezone:"UTC"`。P3 不做本地时区换算。
**数据截止：** worker 每个周期更新 `analytics_job_state`；API 返回 `dataThrough`（已聚合到的最新 UTC 日）与 `lastAggregatedAt`（最近一次成功聚合的 UTC 时间）；页面显示「数据截至 …（UTC）」，不伪造实时。

## 3. 迁移 0014 + 0015（冻结）

文件：`backend/migrations/0014_p3_analytics.sql` 与整改迁移 `0015_p3_remediation.sql`，迁移器事务包裹。

- `analytics_events.recorded_at timestamptz not null default now()` + 索引；历史 `work.view.source` 的 `web/''` 归一为 `direct`。
- `work_stats_daily(work_id,day,views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments,updated_at)` PK `(work_id,day)`，全量非负 check；`day` 索引。
- `work_version_stats_daily(work_id,version_id,day,views,installs,installers,updated_at)` PK `(work_id,version_id,day)`。
- `work_stats_daily_referrers(work_id,day,source,views,viewers,updated_at)` PK `(work_id,day,source)`；source check 只允许四个枚举或 `external:<domain>`（小写、≤120）。
- `work_stats_baseline(work_id,views,installs,captured_at,updated_at)`：迁移时 `baseline = max(0, works 计数 − 现存事件数)`；删除 24 个月前的日表前把数值并入 baseline。
- `analytics_job_state(job,status,last_aggregated_day,last_run_at,last_success_at,last_error,detail jsonb,updated_at)`，种子行 `aggregate`/`cleanup`。
- 0015 只增列：`work_stats_daily.raw_retained`（该 work/day raw 是否仍完整）、`covered_through`（上次聚合覆盖到的 run 开始时间），并删除旧候选把只读统计写入的 MCP 幂等快照。
- 空库 `0001→0015`、P2 库 `0013→0015` 均通过；失败整体回滚。

## 4. 聚合 worker（冻结）

包：`backend/internal/stats`；命令：`backend/cmd/yaji-analytics`；`yajid` 启动后台 goroutine。CLI 支持 `-mode aggregate|cleanup|all`、`-dry-run`、`-now <RFC3339>`，用于首轮/演练。

- **窗口（2026-12-02 整改）：** 每轮处理「UTC 今天向前 30 天」∪「`analytics_events` 仍存续的全部离散事件日期」，按**离散 day** 处理，绝不把 min..max 展开成连续区间。raw 完整（`raw_retained=true`）的 work/day 整日重建；raw 已清理（`raw_retained=false`）的 work/day 只并入 `covered_through` 之后的新事件，并刷新关系表计数。因此清理后迟到事件不会被丢，补算一天也不会用残缺 raw 覆盖中间日。
- **幂等：** 单事务内对目标 day 先删后插（日表 upsert 语义，只影响目标窗口）；重复运行结果一致。
- **锁：** `pg_try_advisory_xact_lock`；聚合与清理**共用** `77802132`（整改 A3），保证两个作业绝不交错；拿不到锁跳过本轮并记状态（dry-run 不写状态），不报错。
- **一致性：** 聚合事务 `repeatable read`；事务内用 `clock_timestamp()` 记录 `aggStart` 供状态/日志；日聚合、版本/来源日表与成功水位在**同一事务**提交，状态写失败则整轮回滚（A7）。
- **对账：** 在聚合快照内比较 `works.view_count/install_count` 与 `baseline + sum(work_stats_daily)`；仅当 works 计数仍等于快照旧值时更新（乐观 CAS）。快照后发生的实时自增会让 CAS 失败并跳过，绝不覆盖实时计数；下一次运行自然收敛。
- **失败隔离：** 任何聚合/清理失败只写 `analytics_job_state.last_error` 与日志，不阻断浏览/下载/API 主流程。
- **留存（cleanup，整改 A1/A3/A5/A7）：** 原始事件默认 `occurred_at < now−30d`、`recorded_at` 早于最近一次成功聚合的 run 开始时间、且其 work/UTC 日已有日表行才删除；删除前先把该日 `raw_retained=false`。`analytics_seen.bucket_date < now−30d`；日表 `day < now−24 months`；用 `delete ... returning` 的同一批日表行并入 baseline（不再先读后删）；版本/来源日表直接删。清理与数据/状态同一事务提交。
- **dry-run：** 只读事务，不迁移、不写 job 状态；未迁移 schema 明确报错。`go run ./cmd/yaji-analytics -mode cleanup -dry-run`。
- **旧命令：** `yaji-analytics-cleanup` 不再执行迁移；检测到 P3 schema（`analytics_job_state`）时退出 2，禁止在 P3 库删 raw。P3 生产只能用 `yaji-analytics`。
- **配置：** `YAJI_ANALYTICS_ENABLED`（true）、`YAJI_ANALYTICS_INTERVAL`（5m）、`YAJI_ANALYTICS_LOOKBACK_DAYS`（7）、`YAJI_ANALYTICS_EVENT_RETENTION_DAYS`（30）、`YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS`（24）、`YAJI_ANALYTICS_CLEANUP_INTERVAL`（24h）。**约束：** 事件保留天数不得小于重算窗口；配置加载与 `stats.Options` 都会把 retention clamp 到 ≥ lookback，避免用已清理事件覆盖旧日聚合。
- **首轮回填：** **没有** `YAJI_ANALYTICS_BACKFILL_DAYS`：首轮处理现存 raw 事件日期与最近 30 天以匹配 baseline；旧命令不得在 P3 库运行。
- **状态：** `/healthz` 返回 `analytics{enabled,status,lastAggregatedDay,lastRunAt}`（不含错误详情）；`/api/admin/analytics` 返回完整状态/最近错误/清理摘要；不含个体数据。

## 5. 来源分类（冻结）

`internal/analytics` 增加纯函数 `ClassifyReferrer(referer, publicOrigin) string`，只输出：

- 同源 `/` 无 `q` → `feed`；同源 `/` 带 `q` 或 `/search` → `search`；同源 `/users/` → `user`；同源其他路径/无 Referer → `direct`；
- 外站 → `external:<host>`（小写 host，去掉端口、userinfo、路径、query、fragment；非法/超长 → `direct`）；
- 只用于 `work.view` 的 `analytics_events.source`；安装/预览/Fork 保留现有 `download/preview/fork` 短值，不进来源表。

**SPA 真实来源：** 详情页路由在 fetch 前读取“上一次同 tab 点击/入口 document.referrer”，只向服务端发送 `X-Yaji-Referrer-Source` 短分类（`feed/search/user/direct/external:<domain>`）；服务端白名单复核，非法值回退 Referer。Issue/预览/Studio 的 `getWork` 不带 `X-Yaji-Surface`，因此不计浏览。已验证真实浏览器从 `/?q=...` 点击作品卡 → 事件 source=`search`，打开 Issue 页不增加 views。

## 6. HTTP API（冻结）

公共约定：新入口全部走 `policy.Evaluate` 新增动作 `read_analytics`；响应恒 `Cache-Control: private, no-store` + `Vary: Cookie, Authorization`；`range` 仅接受 `7d|30d|90d`，否则 `400 invalid_range`；范围以请求时 UTC 今日为终点向前 N 个自然日（含今日），缺失日补零；不返回 `visitor_key/actor_id/IP/UA/原始 URL/事件行`。

### 6.1 `GET /api/me/analytics?range=7d|30d|90d`

登录用户；只统计当前用户拥有的作品（含 private/归档/下架）。

```json
{
  "range": "30d",
  "timezone": "UTC",
  "generatedAt": "2026-12-02T11:30:00Z",
  "dataThrough": "2026-12-02",
  "lastAggregatedAt": "2026-12-02T11:25:00Z",
  "totals": {"views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0},
  "conversion": {"installsPerView": 0.12, "installersPerViewer": 0.5},
  "series": [{"day":"2026-11-03","views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0}],
  "works": [{"workId":"wk_x","title":"…","packageName":"@owner/slug","visibility":"public","archived":false,"moderation":"clear","showInstallCount":true,"views":0,"viewers":0,"previews":0,"installs":0,"installers":0,"forks":0,"likes":0,"bookmarks":0,"issuesOpened":0,"comments":0}]
}
```

- `series` 长度 = N（7/30/90），按 day 升序零填充。
- `conversion.installsPerView = installs/views`，`installersPerViewer = installers/viewers`；分母 0 时为 `null`。
- `works` 含 owner 全部作品（含 0 数据），按 `installs` desc、`views` desc、`title` asc。

### 6.2 `GET /api/works/{workId}/analytics?range=7d|30d|90d`

owner 或 admin（admin 仅公开/归档/已下架（曾公开）作品聚合；从未公开 private 仅 owner；非 owner 403/404 按 policy）。

```json
{
  "range":"30d","timezone":"UTC","generatedAt":"…","dataThrough":"2026-12-02","lastAggregatedAt":"…",
  "work":{"id":"wk_x","title":"…","packageName":"@owner/slug","visibility":"public","archived":false,"moderation":"clear","showInstallCount":true},
  "totals": {"…":0},
  "series": [{"day":"…","…":0}],
  "versions": [{"versionId":"ver_x","semver":"1.0.0","prerelease":false,"status":"published","views":0,"installs":0,"installers":0}],
  "referrers": [{"source":"feed","views":0,"viewers":0}],
  "recent": [{"day":"…","…":0}]
}
```

- `versions` 含作品全部版本（含未发布，owner/admin 可见），按 installs desc、views desc、semver desc；最多 100。
- `referrers` Top 10，按 views desc、source asc。
- `recent` 固定 30 行（请求时 UTC 今日向前 30 天），与 `range` 无关，零填充。

### 6.3 CSV

- `GET /api/me/analytics/export.csv?range=` → 该用户全部作品 × 范围内每一天。
- `GET /api/works/{workId}/analytics/export.csv?range=` → 单作品 × 范围内每一天。
- 列固定：`work_id,work_title,day,views,viewers,previews,installs,installers,forks,likes,bookmarks,issues_opened,comments`。
- `Content-Type: text/csv; charset=utf-8`、`Content-Disposition: attachment; filename="yaji-analytics-<range>.csv"`；UTF-8 无 BOM；按 work_id、day 升序；空数据仅表头；权限/缓存同 JSON。

### 6.4 公开安装量

- `GET /api/works/{workId}/stats` 现有响应：`installs` 在 `showInstallCount=false` 且非 owner/admin 时为 `null`；`views` 仅 owner/admin；`installCountVisible` 表示当前查看者可见性。
- WorkCard `stats.installs` 仅当 `showInstallCount` 或 owner/admin 时非零；Web 在 `showInstallCount=false` 且非 owner 时不渲染安装量。
- MCP `yaji_get_work_stats` 同步；新增统计工具同样不返回 views 给非 owner。

### 6.5 管理/健康状态

- `GET /api/admin/analytics`（admin + `yaji:admin`，private,no-store）：`{enabled, intervalSeconds, lookbackDays, eventRetentionDays, aggregateRetentionMonths, aggregate:{status,lastAggregatedDay,lastRunAt,lastSuccessAt,lastError}, cleanup:{status,lastRunAt,lastSuccessAt,lastError,detail}, generatedAt}`。
- `GET /api/admin/overview` 增加 `analytics:{lastAggregatedDay,status,lastError}`（admin only）。
- `GET /healthz` 增加 `analytics{enabled,status,lastAggregatedDay,lastRunAt}`；不返回错误详情。

## 7. MCP（冻结）

- `yaji_get_account_analytics`：输入 `{range?:"7d|30d|90d"}`；scope `yaji:read`；返回与 §6.1 同结构。
- `yaji_get_work_analytics`：输入 `{workId,range?}`；scope `yaji:read`；owner 校验；返回与 §6.2 同结构。
- 失败返回真实 `code` + `nextSteps`（`insufficient_scope` → 重新授权；`forbidden/not_found` → 说明 owner-only；`invalid_range` → 合法范围）；不返回个体访客。

## 8. Web（冻结）

- `/studio/analytics`：账户级看板；7/30/90 切换；总览卡片（浏览/安装/转化率/收藏/Fork/Issue）；SVG 趋势（views/installs 双线或柱）；按作品排序表；空状态「统计自 <dataThrough> 起」；「数据截至 …（UTC）」。
- `/studio/works/$workId/analytics`：作品级趋势、版本分布（条形）、来源 Top 10、最近 30 天明细表、CSV 下载；空状态/截止时间同上。
- 两个页面把 `?range=7d|30d|90d` 写入 URL（默认 30d），切换范围用 replace 导航；`dataThrough/lastAggregatedAt` 为空时显示「尚未完成首次聚合」，不得伪造日期。CSV 仅 Web/HTTP owner 会话提供，MCP 不导出 CSV。
- 详情/作品卡：公开安装量（`showInstallCount` 开）文案「安装量（下载完成）」；浏览量仅 owner；关闭开关后公开面隐藏，owner 仍可见。
- 不新增第三方图表库；使用现有 React/Tailwind/内联 SVG；1440/390/320、明暗、中英；所有新文案进 i18n。
- 归档/下架/private：owner 看历史；公开面不泄露 views/个体数据。

## 9. 门禁与证据

1. `make verify`；`go test ./internal/architecture`；`YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture`。
2. `make test-integration`（真实 PG + RustFS，隔离库/桶）。
3. `make smoke` / `make docker-smoke`（新增 P3 契约，旧 P1/P2 不回归）。
4. `scripts/p3-e2e.sh`（严格，失败非零）：造事件 → worker/CLI 聚合 → HTTP/MCP 校验 → 幂等/迟到/owner 排除/范围零填充/公开开关/CSV/清理 dry-run。
5. 浏览器 1440/390/320、明暗、中英；账户/作品看板、空状态、CSV。
6. 数据/隐私审计：DB/API/日志/CSV/MCP 无 IP/UA/visitor_key/actor_id/原始 URL。
7. 聚合演练：空表、重复运行、迟到事件、owner 排除、30 天清理、24 个月边界、worker 故障。

**证据诚实性：** 以上门禁必须实际执行，并在 `docs/verification/p3/README.md` 登记命令、时间与退出码；未跑、跳过或只部分执行不得写成通过。`scripts/p3-e2e.sh` 由 P3-05 交付，交付前该项按「待跑」处理；浏览器截图只证明界面呈现，不能替代 e2e/集成/隐私审计。

## 10. 交付物

- 迁移 `0014`；`internal/stats`；`internal/analytics` 来源分类；policy `read_analytics`；HTTP/CSV/MCP；Web 两页 + 公开安装量；`cmd/yaji-analytics`；`scripts/p3-e2e.sh`。
- 更新 `api-contract.md`、`web-layout.md`、`implementation-readiness.md`、`llms.txt`/Agent kit；本文保留为 P3 计划与冻结记录。
- 部署：迁移随 `yajid` 启动执行；worker 默认随 `yajid` 启动；回滚只需停 worker/回滚应用，0014 为只增表，不删除历史数据。**不要手工 drop P3 表**：会丢失日聚合与对账基线；若确认永久回退，先备份/导出并评审。停 worker 用 `YAJI_ANALYTICS_ENABLED=false` 重启，或回滚到不含 worker 的版本；已按 30 天清理的原始事件不会自动恢复。
