# 雅集 · Web 前端

React 19 + TypeScript + Vite、TanStack Router、shadcn/ui（Radix / neutral）。页面结构与视觉沿用评审骨架，数据源已从浏览器内存演示切换到真实 Go 服务：登录、会话、作品、版本、预览票据、反馈、审批与审计都调用 [服务端契约](../docs/api-contract.md) 中的 HTTP API。没有演示身份切换，也不在前端伪造成功结果。

界面支持 **zh-CN / en-US 双语** 与 **light / dark 明暗主题**（中性黑白色板），不引入运行时依赖；两者都在首屏绘制前读取浏览器偏好，切换后立即生效并持久化。

**设计接入：** 从[品牌定版](../docs/brand/README.md)取正式资产，从 [UI 设计基础](../docs/brand/ui-foundation.md)取使用规则。`public/brand/tokens.css` 是品牌色和字体栈，`src/index.css` 是产品语义色与现有主题；后续开发不从历史原型取色值或重画 Logo。

## 开发与验证

```sh
pnpm install --frozen-lockfile
pnpm dev --host 127.0.0.1 --port 4173   # /api 代理到 http://127.0.0.1:8088
pnpm typecheck
pnpm test
pnpm build
```

- `YAJI_API_ORIGIN` 可覆盖开发代理目标（默认 `http://127.0.0.1:8088`）。生产环境由 Go 服务同源托管 `web/dist`，不需要代理。
- 浏览器标题、样式与字体不依赖 CDN；界面使用系统字体，封面只读取实例内置的 `/covers/*.svg`。
- 测试命令使用 Node 的类型剥离运行 `tests/*.test.ts`，不引入测试框架或额外运行时依赖。`tests/i18n.test.ts`、`tests/theme.test.ts` 与 `tests/agent-connect.test.ts` 覆盖双语、回退、插值、语言/主题解析、API 错误映射和 Agent 接入命令/`llms.txt`/接入包；`tsc` 会强制英文词典补齐中文词典的每一个键。

## 语言与主题

### 双语（zh-CN / en-US）

- **纯逻辑**：`src/lib/i18n.ts` 提供 `normalizeLanguage` / `resolveLanguage` / `interpolate` / `translate` / `translateWith` / `missingMessageKeys` 与 `Intl` 日期时间格式化；不依赖 React 或浏览器 API。
- **typed 词典**：`src/lib/i18n-messages.ts` 以中文词典 `zhCN` 为键的事实来源，英文 `enUS` 必须满足 `Record<MessageKey, string>`，漏一个键 `pnpm typecheck` 直接失败。`translateWith` 对部分词典仍回退中文，缺失键回退键名，测试可枚举缺失键。
- **React**：`src/lib/i18n-context.tsx` 的 `I18nProvider` / `useI18n()` 暴露 `language`、`setLanguage`、`toggleLanguage`、`t(key, params?)` 和当前 locale 的 `formatDateTime` / `formatDate`。
- **初始值**：`localStorage['yaji.lang']`（`en`/`en-*` 记为 `en-US`，`zh`/`zh-*` 记为 `zh-CN`）优先；否则 `navigator.language`，`en` 前缀为 `en-US`，其余为 `zh-CN`。
- **切换行为**：写入 `localStorage`，更新 `<html lang>`、`document.title` 与 `meta[name=description]`；语言按钮位于 header（`Languages` 图标 + 当前语言 `中文`/`EN`），移动端 header 与抽屉、账户菜单也提供入口。
- **首屏**：`index.html` 在加载模块脚本前内联执行语言解析并设置 `<html lang>`，避免英文用户先看到中文闪烁。
- **标签**：`src/lib/labels.ts` 集中翻译服务端稳定枚举（作品类型、运行条件、可见性、版本/反馈/审批状态、格式检查、审批动作）以及 `Intl` 时间展示。
- **日期时间**：可展示的时间统一经 `Intl.DateTimeFormat` 按当前 locale 格式化（审批创建/到期、反馈时间、版本发布/创建时间、审计与作业时间、预览票据到期等）；缺失或非法时间显示明确的「未知/Time not provided」。
- **收藏固定版**：`src/lib/saved-feed.ts` 负责可读/撤回收藏的固定版链接、失效分类和客户端筛选；收藏流不静默丢弃失效条目。
- **后端错误**：`src/lib/api-errors.ts` 为 `unauthorized`、`invalid_credentials`、`forbidden`、`not_found`、`version_not_found`、`invalid_artifact`、`csrf_invalid`、`insufficient_scope`、`approval_required`、`rate_limited`、`conflict`、`unsupported`、`internal`、网络/客户端错误等常见 code 提供英文映射；未收录的 code 原样显示服务端消息，不吞掉新错误。
- **不翻译**：作品标题/摘要、版本说明、文件正文、依赖与要求文本、反馈正文与处理说明、审计理由、成员显示名等用户/服务端内容保持原文；`source.label` 等由服务端生成的中文数据标签也保持服务端原文。
- **范围**：第一批只有 `zh-CN` 与 `en-US`；不提供按 URL 固定语言的链接，偏好存于本机。

### 明暗主题

- **纯逻辑**：`src/lib/theme.ts` 提供 `resolveTheme(stored, prefersDark)`、`nextTheme`、`applyTheme` 与系统偏好读取；默认 `localStorage['yaji.theme']`（`light`/`dark`）优先，否则跟随 `prefers-color-scheme`，并监听系统变化直到用户显式选择。
- **React**：`src/lib/theme-context.tsx` 的 `ThemeProvider` / `useTheme()` 在 `<html>` 上切换 `dark` class、`style.colorScheme` 并持久化选择。
- **样式**：`src/index.css` 使用 Tailwind v4 `@custom-variant dark (&:where(.dark, .dark *))` 与中性色 `--background/--card/--popover/--input/--border/--muted/...` 深色 token；shadcn 组件现成的 `dark:` 变体继续生效。卡片、输入、下拉/弹层、表格、Tabs、代码块与预览卡片都走 token，不依赖硬编码白色背景。
- **首屏**：`index.html` 在内联脚本中依据存储值与系统偏好预先设置 `dark` class 与 `color-scheme`，加载 JS 前不会闪白。
- **入口**：header 的 Sun/Moon 按钮（`aria-label` 随语言变化）；抽屉底部与账户菜单也提供主题切换。
- **预览 iframe**：作品 HTML 的**内容**不参与本站主题，仍由作品自身样式决定；外层容器使用主题 token。独立预览站票据与 sandbox 规则不变。

## 数据与安全边界

- **会话**：`GET /api/auth/session` 恢复真实登录态；登录/注册调用 `/api/auth/login`、`/api/auth/register`。会话 Cookie 为 HttpOnly，前端只读取可读的 `yaji_csrf`，所有写请求带 `X-CSRF-Token` 与 `credentials: "include"`。
- **401**：除登录/注册外，任何 401 都会通知 `AuthProvider` 清空内存中的用户与 CSRF，并提示重新登录；不会继续显示过期身份。
- **错误**：统一解析 `{"error":{code,message,details,operationId}}`，保留错误代码、详情和操作编号；上传校验失败会展示服务端返回的具体位置。
- **公开数据**：发现流只展示服务端返回的公开可读作品；私有作品、草稿与撤回版不会出现在发现流。所有权限以服务端 `capabilities` 与逐请求鉴权为准，前端只控制入口展示。
- **预览**：作品 HTML 不进入 `srcDoc`，也不在主站执行。详情页与 `/preview/$workId` 都向后端申请 `preview-ticket`，把票据 URL 放进 `sandbox="allow-scripts"`、`referrerPolicy="no-referrer"` 的 iframe。详情内联预览按作品类型给出不同画布；`/preview/$workId` 成功时直接全屏 iframe，不渲染雅集外壳，加载/失败才显示最小状态。票据申请失败会区分 401、403、404、409/415、503 与网络错误。
- **固定版**：`?version=` 显式指定时只显示服务端返回的该版本；不存在、格式错误或已撤回都明确提示，绝不自动回退到推荐版。撤回推荐版不会自动改推荐指针。

## 页面

| 路径 | 真实能力 |
|---|---|
| `/connect` | 静态 Agent 接入页：当前 origin 的 MCP/OAuth、Claude Code/Codex 命令、`llms.txt` 和接入包下载；不依赖登录。 |
| `/` | `GET /api/works` 服务端查询与游标分页：关键词、类型、多选标签、运行条件、排序/精选；滚动与「加载更多」；返回列表保留筛选与滚动位置。`view=saved` 需登录，改用 `GET /api/me/bookmarks`：每条收藏使用服务端返回的固定 `versionId` 和 `readable` 状态；可读卡片链接带 `?version=`，撤回/不可用仍保留并显示失效原因，绝不自动打开推荐版。`view=following` 需登录，复用同一套筛选与卡片，只列已关注作者的公开作品。标签选项来自公开发现流前 50 件作品。 |
| `/users/$userId` | `GET /api/users/{id}` 公开资料与社交计数；`GET /api/users/{id}/works` 作者全部公开作品；关注/取关走真实写接口，不能自关注。作品卡作者头像与详情作者头像进入这里。 |
| `/?view=following` | `GET /api/works?view=following` 只返回已关注作者的公开作品；顶部 `GET /api/me/following` 横向头像列表展示当前关注用户（头像在上、用户名在下），头像/昵称进入用户空间，未登录时显示登录门。 |
| `/works/$workId` | `GET /api/works/{id}?version=` 固定版 WorkView；版本下拉仍走显式参数；预览票据 iframe；目录文件经只读文件 API 打开；展示真实依赖、来源、证据、摘要与版本状态。作者姓名/头像进入用户空间。点赞、收藏固定版、Fork、反馈/举报、维护者标签编辑都调用真实 API；Skill/MCP/插件只生成带固定版的交接请求，明确不自动安装。 |
| `/preview/$workId` | 沉浸预览页；只读取固定版并申请票据；成功时全屏 iframe 直接显示预览站，不渲染雅集标题、说明或票据栏。不再读取前端样例数据，旧 `createPortal` 私有预览逻辑已删除。 |
| `/studio` | 登录后读取 `GET /api/me/works`；总览用作品状态统计与封面作品卡展示作品，卡片进入维护页；新建私有作品；`GET /api/me/feedback/todo` 维护者质量队列（open→tracking→resolved，可关联真实修复版）；`GET /api/me/feedback` 查看自己提交的反馈/举报、回复与修复版链接。首次公开的 202 会显示 `approvalId` 与等待状态，未批准前不显示公开成功。 |
| `/studio/works/$workId` | 作品维护页：封面与版本状态头、上传→发布→推荐→公开四步流程，主栏上传单文件或 ZIP（≤10 MiB）+ semver/说明并显式 publish，版本以时间线展示；侧栏维护摘要、允许 Fork、推荐版本和可见性/审批（均不创建新版本）。顶部「更多」菜单和侧栏提供归档、恢复与永久删除；归档从公开/社交读路径隐藏，可恢复；删除需输入作品标题确认。Git 导入只保留未接通一行，不伪造导入或发布。 |
| `/admin` | 真实 `GET /api/admin/overview`；公开作品列表；精选；单版撤回（理由）；审批队列批准/拒绝；举报处置；成员停用/启用（应急管理员受保护，服务端错误如实显示）；审计查询。`/admin/jobs` 与 `/admin/settings` 明确标注第一批未接入并给出原因。 |

## 第一批未接通 / 明确占位

- **Git 导入（Web）**：契约已有 `POST /api/works/{id}/git-import`，但 Web 第一批不提供导入表单，避免把「记录来源」误当成真实导入。页面显示未接通提示；可使用本地上传，或等待后续接入并单独验收内网 Gitea。
- **异步作业与重试**：第一批 Git 导入为同步流程，没有独立 worker、重试或取消端点。`/admin/jobs` 只读展示 `GET /api/jobs`，不提供会显示成功的重试按钮。
- **实例策略 / LDAP / OIDC**：LDAP 登录与显式绑定已接入（见 `docs/ldap.md`），OIDC 与实例策略写接口仍未接入；`/admin/settings` 只读展示 session 中的实例状态，没有假保存开关。账号菜单的“账号与绑定”只在已登录时开放。
- **场景验证登记**：第一批契约只有读取版本的 `evidence`，没有登记写接口。详情页只展示服务端返回的证据，不提供模拟登记。
- **推荐版调整（后台）**：第一批后台动作只有精选与单版撤回，没有管理员改推荐指针的接口；因此后台不提供该按钮。
- **下载按钮**：typed client 已封装 `download-ticket`，但详情页第一批未放「获取原始包」按钮；作品交接入口仍可把固定版引用交给 Agent。后续在确认下载票据的验收路径后再补 UI。
- **审批通知**：首次公开 202 后，工作台显示 `approvalId` 与等待状态；工作台还会通过 `GET /api/approvals?status=pending` 读取当前用户自己的待审批事项，刷新后仍能看到。管理员在 `/admin/approvals` 批准/拒绝。

## 契约偏差与实现假设

1. **响应包封**：列表统一按 `{items,nextCursor}` 读取，同时兼容裸数组和 `works/versions/feedback/...` 键；WorkView 按 `{work,version}` 读取，也兼容扁平 `WorkCard + version`。这些是防御性解析，不改变契约语义。
2. **202 首次公开**：按后端确认的平铺结构 `{code:"approval_required",approvalId,approval}` 解析；只有服务端返回 2xx 并真正执行后才显示成功。
3. **标签查询**：URL 保存规范化后的标签键用于选择状态；请求服务端时尽量换成展示标签（大小写与原始写法更接近服务端数据）。第一批没有独立标签分类接口。
4. **预览地址**：忽略 `VersionView.preview.url` 作为票据来源，始终按需 `POST .../preview-ticket`；这符合「详情页按需申请」。
5. **上传上限**：前端提示 10 MiB，最终以服务端限制与校验为准；客户端 semver 校验只是早期提示，服务端是唯一发布事实来源。
6. **旧演示模块**：`src/lib/demo-store.tsx`、`sample-data.ts`、`preview-fixtures.ts` 与 `admin-actions.ts` 的纯逻辑仍保留给既有单元测试，但没有任何真实页面导入它们，UI 不再暴露演示身份或演示数据。

布局取舍见 [Web 页面骨架](../docs/web-layout.md)；接口字段以 [服务端契约](../docs/api-contract.md) 为准，验收门槛见 [落地检查表](../docs/implementation-readiness.md)。
