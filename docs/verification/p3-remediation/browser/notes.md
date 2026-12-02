# 真实 Chrome（CDP）整改抽查

环境：候选 `5c1884a`；Google Chrome 158 headless（`--headless=new`，CDP 9223），`http://localhost:18080`（Docker Compose `yaji` 栈，实例 `yaji-docker`）。非 owner 使用 seed 用户 `linjian`；owner 使用 `mingjing`。UA 覆盖为普通 Chrome（HeadlessChrome 会被 P1 bot 过滤）。

## V1 Issue → 详情不吞首个浏览

1. 非 owner 打开 `/works/wk_seedridge/issues`，等待 Issue 列表加载；此时 `analytics_events` 中 `wk_seedridge` 的 `work.view` 计数为 **0**。
2. 点击“返回 山脊线”到 `/works/wk_seedridge`；CDP Network 捕获详情请求：
   ```
   GET /api/works/wk_seedridge
   x-yaji-surface: web
   x-yaji-referrer-source: direct
   ```
3. 详情正常呈现后，raw `work.view` 计数 **0 → 1**。
4. 对照：只打开 Issue 页、不返回详情时计数保持 0；owner 访问不计。

结论：Issue 元数据读取不再把 `X-Yaji-Surface` 带入详情请求；详情读取以 `cache:no-store` 到服务端并成功入账。

## V2 Studio 公开安装量开关

1. owner `mingjing` 打开 `/studio/works/wk_seedridge`，作品设置中可见“公开安装量”选择器（默认“公开显示”）。
2. 选择“仅自己/管理员可见” → 点击“保存作品设置”。
3. `GET /api/works/wk_seedridge` 返回 `showInstallCount=false`；UI 仍显示“仅自己/管理员可见”，并出现关闭说明。
4. 抽查后通过 PATCH 恢复 `showInstallCount=true`（seed 环境复原）。
5. 截图 `studio-show-install-count-1440.png`（1440×1100，深色，中文）显示该控件与说明。

CDP 动作脚本：`v2-toggle.mjs`；V1 脚本：`v1-issue-detail.mjs`。这是实现抽查，不是全浏览器/全主题矩阵。
