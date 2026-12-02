# P3 运营统计：证据清单与门禁登记（2026-12-02）

> **2026-12-02 独立评审结论：REJECT `704a318`。** 本目录的 PASS/ACCEPT 是旧候选的历史记录，不代表当前整改；A1–A7/S1–S4/V1–V4/T1/C1/O1 的整改与新的自测证据见 [p3-remediation/README.md](../p3-remediation/README.md)。独立复评前不得据此合并。

**状态：** 2026-12-02 lead 已完成门禁执行；P3 严格 e2e 179/179 PASS，make verify / architecture strict / test-integration / smoke / docker-smoke 均以退出码 0 通过。独立评审判定 REJECT 的 4 个阻塞项已修复并复验（见 §4）。

- 指标口径、数据模型与部署事实：见 [publish-model-p3-plan.md](../../publish-model-p3-plan.md) 与 [implementation-readiness.md](../../implementation-readiness.md) §6。
- 浏览器截图目录：`docs/verification/p3-browser/`（14 张 PNG；截图时间 2026-12-02 12:05–12:08 +08:00）。

## 1. 浏览器证据

截图来自 P3 本地实例（账户统计、作品统计、公开安装量隐藏/显示）；页面显示的 `dataThrough` 为 2026-12-02（UTC）。docs teammate 已核对全部文件名/尺寸，并抽查 6 张关键图的内容与文件名一致：账户统计 1440 深色中文、账户空状态 1440 浅色中文、作品统计 320 浅色英文、作品统计下半部分 1440 深色中文、发现流安装量隐藏、详情页匿名安装量隐藏。

### 1.1 账户统计 `/studio/analytics`

| 视口 | 主题 | 语言 | 文件 | 覆盖点 |
|---|---|---|---|---|
| 1440×900 | 深色 | 中文 | [account-1440-dark-zh-top.png](../p3-browser/account-1440-dark-zh-top.png) | 7/30/90 切换、导出 CSV、数据截至 2026-12-02（UTC）、总览卡片、SVG 趋势 |
| 1440×900 | 深色 | 中文 | [account-1440-dark-zh-works.png](../p3-browser/account-1440-dark-zh-works.png) | 按作品排序表（安装量/浏览/转化/收藏/Fork/Issue） |
| 1440×900 | 浅色 | 英文 | [account-1440-light-en-top.png](../p3-browser/account-1440-light-en-top.png) | 英文文案、浅色主题、相同信息结构 |
| 390×844 | 深色 | 中文 | [account-390-dark-zh-top.png](../p3-browser/account-390-dark-zh-top.png) | 窄屏单列、范围切换与导出换行 |
| 390×844 | 深色 | 中文 | [account-390-dark-zh-works.png](../p3-browser/account-390-dark-zh-works.png) | 窄屏作品表/卡片可读性 |
| 320×720 | 浅色 | 英文 | [account-320-light-en-top.png](../p3-browser/account-320-light-en-top.png) | 最窄档、浅色、英文 |
| 1440×900 | 浅色 | 中文 | [account-empty-1440-light-zh.png](../p3-browser/account-empty-1440-light-zh.png) | 无作品空状态「还没有可统计的作品」与创建工作入口 |

### 1.2 作品统计 `/studio/works/$workId/analytics`

| 视口 | 主题 | 语言 | 文件 | 覆盖点 |
|---|---|---|---|---|
| 1440×900 | 深色 | 中文 | [work-1440-dark-zh-top.png](../p3-browser/work-1440-dark-zh-top.png) | 作品头徽标（可见性/安装量公开状态）、范围切换、导出 CSV、总览、数据截止 |
| 1440×900 | 深色 | 中文 | [work-1440-dark-zh-detail.png](../p3-browser/work-1440-dark-zh-detail.png) | 版本分布（条形）、来源 Top 10、最近 30 天明细（固定 30 个 UTC 自然日） |
| 390×844 | 深色 | 中文 | [work-390-dark-zh-top.png](../p3-browser/work-390-dark-zh-top.png) | 窄屏单列与操作区换行 |
| 320×720 | 浅色 | 英文 | [work-320-light-en-top.png](../p3-browser/work-320-light-en-top.png) | 最窄档、浅色、英文 |

### 1.3 公开安装量门控

| 场景 | 文件 | 预期（截图核对点） |
|---|---|---|
| 匿名详情页，`showInstallCount=false` | [detail-1440-dark-zh-anon-hidden-installs.png](../p3-browser/detail-1440-dark-zh-anon-hidden-installs.png) | 公开面不出现安装量；浏览量也不出现 |
| 匿名发现流，`showInstallCount=false` | [feed-1440-dark-zh-anon-hidden-installs.png](../p3-browser/feed-1440-dark-zh-anon-hidden-installs.png) | 作品卡不出现安装量数字 |
| 公开面，`showInstallCount=true` | [detail-1440-dark-zh-public.png](../p3-browser/detail-1440-dark-zh-public.png) | 显示「安装量（下载完成）」及 tooltip 语义；不显示浏览量 |

### 1.5 覆盖边界（如实记录）

- 已覆盖三档视口与明暗、中英，但不是全交叉组合：320 只有浅色英文，390 只有深色中文；没有 320 深色中文、390 浅色英文截图。
- 截图证明**界面呈现**：范围切换、趋势图、版本分布、来源 Top 10、最近 30 天表、空状态、公开安装量隐藏。**不证明** HTTP/MCP 数值正确、CSV 文件内容、权限矩阵或聚合幂等——这些由下方门禁证明。
- 未截取 CSV 实际下载文件、`forbidden`/`not_found`/`invalid_range` 错误态、管理员视角作品统计、键盘/屏幕阅读器路径；这些是后续走查补证项，不得用现有截图代替。
- 未在 Safari/Firefox、真实屏幕阅读器或公网 HTTPS 实例复验。

## 2. 门禁结果（2026-12-02 实际执行）

| # | 门禁 | 命令 | 结果 |
|---|---|---|---|
| 1 | 基础质量 | `make verify` | **exit 0**（2026-12-02；见 `gates-20261202T051500Z/make-verify.log`） |
| 2 | 架构严格路由 | `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | **exit 0**（含 P3 路由/契约双向与负控） |
| 3 | 集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | **exit 0**（隔离 PG/RustFS；完整日志 `docs/verification/p1-remediation/integration-runs/p3-final4-20261202051707/`（gitCommit=5910f23）） |
| 4 | 冒烟 | `make smoke`（seed 实例 28093） | **exit 0，PASS 53/FAIL 0（含 P3 账户/作品/CSV/healthz）**（`gates-20261202T051500Z/make-smoke.log`） |
| 5 | Docker 冒烟 | `bash scripts/docker-smoke.sh`（PROJECT=yaji） | **exit 0，容器检查 40/0（含 P3 端点/CSV/healthz）、完整 smoke 53/0**（`gates-20261202T051500Z/docker-smoke.log`） |
| 6 | P3 严格 e2e | `BASE_URL=http://127.0.0.1:28091 YAJI_DATABASE_URL=... bash scripts/p3-e2e.sh` | **exit 0，PASS 179/FAIL 0/SKIP 0**（`../p3-e2e/final7-20261202T052219Z/summary.txt`） |
| 7 | 浏览器走查签署 | 见 §1 | **lead 已核对 14 张截图**；覆盖缺口见 §1.5（不冒充全交叉） |
| 8 | 隐私审计 | DB/API/日志/CSV/MCP 检索 | **PASS**：P3 聚合表无 IP/UA/Referer/URL 列；API/CSV/MCP/日志无个体访客字段；P1 `analytics_events` 仍按 0008 设计存 HMAC visitor_key 与 actor_id（raw user FK；不新增、不外泄） |

## 3. 结果登记方式

- 最终门禁日志在 `docs/verification/p3/gates-20261202T051500Z/`（`make-verify.log`、`test-integration.log`、`make-smoke.log`、`docker-smoke.log`），e2e 证据在 `docs/verification/p3-e2e/final7-20261202T052219Z/`；均为真实标准输出/退出码，敏感值已脱敏。
- 不得把 token、Cookie、密码、下载/上传票据、`visitor_key`、个体访客字段写入日志或截图；统计接口的响应样本只保留聚合字段。
- 只有命令实际执行且退出码符合预期才可在本文件或 PR 描述中写「通过」；未执行项保持「待跑」，跳过项单独标「跳过」并说明原因。
- 最终门禁跑完后，由 lead 更新本文件与 [implementation-readiness.md](../../implementation-readiness.md) 的进度块；独立评审按 [publish-model-p3-plan.md](../../publish-model-p3-plan.md) §9 复验。

## 4. 评审整改复验（REJECT → 修复）

| 阻塞项 | 修复 | 回归证据 |
|---|---|---|
| range=7d 的 versions/referrers 误用 30 天窗口 | handler 传 rangeStart；版本/来源按 range | `backend/internal/api/p3_analytics_integration_test.go` 植入 10 天前数据断言 7d 排除；e2e S07 同步 |
| 真实 SPA Referer 恒为详情页，来源不可达 | 详情路由发送 `X-Yaji-Referrer-Source` 短分类，服务端白名单复核 | 真实 Chrome：`/?q=P3` → 详情事件 `work.view|search`；`docs/verification/p3-browser/source-tracking.md` |
| Issue/预览复用 getWork 也计浏览 | 只有详情路由传 `trackView`；其它入口不带 `X-Yaji-Surface` | 真实 Chrome Issue 页 0 新增；API 集成回归 |
| smoke/docker-smoke 声称 P3 覆盖但无断言 | 两者新增 P3 账户/作品/CSV/healthz 检查 | smoke PASS 53（含 P3）；docker-smoke PASS 40（含 P3） |

> 注：final7 的 `responses/admin-analytics.json` 在 S13 cleanup 之前抓取，其 cleanup.detail 仍是上一轮 `seenDeleted=0`；S13 之后的 `cleanup.log` 与 e2e 新增断言才是本轮清理结果。

同时修复：401/404/400/500 统计响应私有缓存头、`lastAggregatedAt` 只取成功时间、版本列表先去 200 条再排序、retention≥lookback 约束、24 个月外旧事件清理、对账失败/锁跳过状态、旧 cleanup 命令告警。

## 5. 证据日志提交说明

`*.log` 被仓库 `.gitignore` 忽略，但本目录 `gates-20261202T051500Z/` 与 `p3-e2e/final7-*` 的脱敏日志已用 `git add -f` 纳入提交，fresh clone 可核对；日志不含 Cookie/CSRF/Bearer/密码/个体访客字段。

