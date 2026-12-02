# 真实浏览器来源链路验证（2026-12-02）

**目的：** 评审指出合成 Referer 不能证明真实 SPA 入口可达 `feed/search/user/external`，且非详情页复用 `getWork` 会污染浏览。本记录用真实 Chrome（headless CDP，普通 Chrome UA、禁用缓存、匿名）验证修复后的客户端链路。

## 步骤

1. 在独立库 `yaji_p3_e2e` 注册匿名测试用户并创建 public 作品 `wk_p3browser_1796186978` + published 版本；浏览器清除全部 Cookie。
2. 浏览器打开 `http://127.0.0.1:28091/?q=P3`（搜索页），点击作品卡进入 `/works/wk_p3browser_1796186978`。
3. 抓取详情 API 请求头：`x-yaji-surface: web`、`x-yaji-referrer-source: search`、`Referer: .../works/wk_p3browser_1796186978`（SPA 自身）；响应 200。
4. 查询 `analytics_events`：`work.view|search` 1 条。
5. 浏览器打开 `/works/wk_p3browser_1796186978/issues`（Issue 列表，复用 `getWork`）：`analytics_events` 浏览数不增加。

## 结果

- 修复前：详情请求 Referer 为详情页自身 → 服务端只能归 `direct`；Issue/预览页也会发 `X-Yaji-Surface: web` 计浏览。
- 修复后：详情页只在该路由带统计头，并发送只含短分类的 `X-Yaji-Referrer-Source`；服务端白名单复核。真实浏览器验证 source=`search`（不是人工构造 Referer），Issue 页 0 新增。
- 截图：`detail-1440-dark-zh-public.png`、`detail-1440-dark-zh-anon-hidden-installs.png`、`feed-1440-dark-zh-anon-hidden-installs.png`。
- 说明：headless Chrome 默认 UA 含 `HeadlessChrome` 会被 bot 过滤，验证时显式覆盖为普通 Chrome UA；真实用户浏览器无此问题。该记录不改变「bot/HEAD/prefetch 不计」的采集口径。
