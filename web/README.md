# 雅集 · Web 前端

React 19 + TypeScript + Vite、TanStack Router、shadcn/ui（Radix / neutral）。发现页和详情页以作品展示为主，数据由 Go 服务提供：登录、会话、作品、版本、预览票据、反馈、审批与审计都调用 [服务端契约](../docs/api-contract.md) 中的 HTTP API。没有演示身份切换，也不在前端伪造成功结果。

界面支持 **zh-CN / en-US 双语** 与 **light / dark 明暗主题**，夜间以黑灰为主，品牌色用于标题、Logo 与小面积焦点状态；不引入运行时依赖。两者都在首屏绘制前读取浏览器偏好。首次使用英文时按需加载词典。

**设计接入：** 从[品牌定版](../docs/brand/README.md)取正式资产，从 [UI 设计基础](../docs/brand/ui-foundation.md)取使用规则。`public/brand/tokens.css` 是品牌色和字体栈，`src/index.css` 是产品语义色与现有主题；后续开发不从历史原型取色值或重画 Logo。

作品页使用 `src/features/preview-stage.tsx`。`experience.tsx` 提供样例、读本和表格，网页与 PDF 仍走独立预览票据。`src/lib/experience.ts` 负责选择入口、解析表格、提取色值和定位分享内容。展示规则和演示路径见[七类作品的浏览体验](../docs/architecture/creation.md#七类作品的浏览体验)。

首页和作品页共用 `src/lib/discovery.ts` 的顺序。展位只从第一页的公开作品中挑选，每 6 秒自动切换并与网格交换位置；悬停、键盘操作、试玩、离开视口、切换到后台或启用减少动态效果时暂停，也可手动暂停或继续。筛选面板按需加载。只有打开筛选或解析标签时才额外读取公开标签候选。浏览快照按账号和筛选条件隔离，退出登录或会话过期时清空。`work-sequence.tsx` 在同一条历史记录内切换前后作品，返回时恢复原列表位置与卡片焦点。直接打开分享链接时不重建他人的浏览顺序。

作品页按 `src/lib/work-actions.ts` 统一决策。`/recipe` 返回当前固定版本的 `canReuse`，决定是否展示「我也做一份」。桌面端把体验区和作品介绍并列，窄屏先显示作品标题和用途。`work-about.tsx` 显示当前固定版，打开选择器后才获取版本清单。「文件与使用条件」按需加载 `work-info.tsx`。反馈、举报和无可用版本等流程也会按需读取版本。复制原文、色值和代码的入口紧邻对应内容。分享固定版本链接和公开推荐共用一个对话框。

收到「首次被复用」或「被原作者推荐」后，用户可在通知里选择「分享这一刻」。`src/lib/creation-moment.ts` 只向导出组件传递两件公开作品的必要字段。打开、保存和复制前都会复核本人可见的通知，图片由浏览器本地生成。

## 开发与验证

```sh
pnpm install --frozen-lockfile
pnpm dev --host 127.0.0.1 --port 4173   # /api 代理到 http://127.0.0.1:8088
pnpm typecheck
pnpm test
pnpm build
```

- `pnpm build` 在写出产物后用 `build/entry-budget.ts` 统计入口及其静态导入，按文件名去重。超过 760,000 个 UTF-8 字节或 6 个 JS 文件会使构建失败。动态导入和 CSS 单独加载，实际首载请求见[封版记录](../docs/product-freeze-rc2.md)。
- `YAJI_API_ORIGIN` 可覆盖开发代理目标（默认 `http://127.0.0.1:8088`）。生产环境由 Go 服务同源托管 `web/dist`，不需要代理。
- 浏览器标题、样式与字体不依赖 CDN；界面使用系统字体，封面优先使用作品上传的图片。`src/lib/cover.ts` 为作品卡、详情和分享选择同一张图，模板来自 `public/agent-kit/yaji/cover-art.mjs`。离线预览也复用该模块。
- 测试命令使用 Node 的类型剥离运行 `tests/*.test.ts`，不引入测试框架或额外运行时依赖。`tests/i18n.test.ts`、`tests/theme.test.ts` 与 `tests/agent-connect.test.ts` 覆盖双语、回退、插值、语言/主题解析、API 错误映射和 Agent 接入命令/`llms.txt`/接入包；`tsc` 会强制英文词典补齐中文词典的每一个键。

## 语言与主题

### 双语（zh-CN / en-US）

- **纯逻辑**：`src/lib/i18n.ts` 提供 `normalizeLanguage` / `resolveLanguage` / `interpolate` / `createTranslator` / `translateWith` / `missingMessageKeys` 与 `Intl` 日期时间格式化；不依赖 React 或浏览器 API。
- **typed 词典**：`src/lib/i18n-messages.ts` 以中文词典 `zhCN` 为键的事实来源，`src/lib/i18n-en.ts` 中的英文 `enUS` 必须满足 `Record<MessageKey, string>`，漏一个键 `pnpm typecheck` 直接失败。`translateWith` 对部分词典仍回退中文，缺失键回退键名，测试可枚举缺失键。
- **React**：`src/lib/i18n-context.tsx` 的 `I18nProvider` / `useI18n()` 暴露 `language`、`setLanguage`、`toggleLanguage`、`t(key, params?)` 和当前 locale 的 `formatDateTime` / `formatDate`。
- **初始值**：`localStorage['yaji.lang']`（`en`/`en-*` 记为 `en-US`，`zh`/`zh-*` 记为 `zh-CN`）优先；否则 `navigator.language`，`en` 前缀为 `en-US`，其余为 `zh-CN`。
- 英文词典请求失败或超过 5 秒时，界面回退中文，提供重新加载和继续使用中文两个选项。切换语言期间保留已经打开的作品。
- **切换行为**：写入 `localStorage`，更新 `<html lang>`、`document.title` 与 `meta[name=description]`；语言按钮位于 header（`Languages` 图标 + 当前语言 `中文`/`EN`），移动端 header 与抽屉、账户菜单也提供入口。
- `index.html` 在挂载前设置主题，避免首屏闪烁。
- **标签**：`src/lib/labels.ts` 集中翻译服务端稳定枚举（作品类型、运行条件、可见性、版本/反馈/审批状态、格式检查、审批动作）以及 `Intl` 时间展示。
- **日期时间**：可展示的时间统一经 `Intl.DateTimeFormat` 按当前 locale 格式化（审批创建/到期、反馈时间、版本发布/创建时间、审计与作业时间、预览票据到期等）；缺失或非法时间显示明确的「未知/Time not provided」。
- `src/lib/saved-feed.ts` 保留作品级收藏和失效原因。指定版本的展示、分享和 Agent 委托使用独立的固定版本链接。
- **后端错误**：`src/lib/api-errors.ts` 为 `unauthorized`、`invalid_credentials`、`forbidden`、`not_found`、`version_not_found`、`invalid_artifact`、`csrf_invalid`、`insufficient_scope`、`approval_required`、`rate_limited`、`conflict`、`unsupported`、`internal`、网络/客户端错误等常见 code 提供英文映射；未收录的 code 原样显示服务端消息，不吞掉新错误。
- **不翻译**：作品标题/摘要、版本说明、文件正文、依赖与要求文本、反馈正文与处理说明、审计理由、成员显示名等用户/服务端内容保持原文；`source.label` 等由服务端生成的中文数据标签也保持服务端原文。
- **范围**：第一批只有 `zh-CN` 与 `en-US`；不提供按 URL 固定语言的链接，偏好存于本机。

### 明暗主题

- `src/lib/theme.ts` 提供 `resolveTheme(stored)`、`nextTheme` 和 `applyTheme`。首次浏览默认深色，用户选择的 `light` 或 `dark` 主题保存在 `localStorage['yaji.theme']`。
- **React**：`src/lib/theme-context.tsx` 的 `ThemeProvider` / `useTheme()` 在 `<html>` 上切换 `dark` class、`style.colorScheme` 并持久化选择。
- **样式**：`src/index.css` 使用 Tailwind v4 `@custom-variant dark (&:where(.dark, .dark *))` 与中性色 `--background/--card/--popover/--input/--border/--muted/...` 深色 token；shadcn 组件现成的 `dark:` 变体继续生效。卡片、输入、下拉/弹层、表格、Tabs、代码块与预览卡片都走 token，不依赖硬编码白色背景。
- `index.html` 在挂载前设置主题，避免首屏闪烁。
- 桌面端在侧栏底部切换主题。手机端可通过账户菜单或访客偏好菜单切换。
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
| `/` | 单件主展位、作品样例、主题入口和去重作品网格。搜索和筛选复用 `GET /api/works`，收藏使用 `GET /api/me/bookmarks`。列表快照仅在当前标签页的内存中保存。 |
| `/users/$userId` | 作者资料、关注、代表作与公开作品。读者通过作品卡的作者名或详情页头像进入。 |
| `/?view=following` | `GET /api/works?view=following` 只返回已关注作者的公开作品；顶部 `GET /api/me/following` 横向头像列表展示当前关注用户（头像在上、用户名在下），头像/昵称进入用户空间，未登录时显示登录门。 |
| `/works/$workId` | 作品主视图，支持网页、文档、代码、样例和文件集合。作者和互动紧邻体验区。作品介绍、创作委托、来源和讨论直接可见，「文件与使用条件」收纳文件、获取方式与版本证据。`?version=` 固定版本。经列表进入时可在当前已加载且有可用默认版的作品间切换。 |
| `/preview/$workId` | 沉浸预览页；只读取固定版并申请票据；成功时全屏 iframe 直接显示预览站，不渲染雅集标题、说明或票据栏。不再读取前端样例数据，旧 `createPortal` 私有预览逻辑已删除。 |
| `/studio` | 我的作品、代表作、近期公开引用、待办和已提交的反馈。卡片进入作品详情，更多操作可委托 Agent 维护或确认转私。 |
| `/admin` | 真实 `GET /api/admin/overview`；公开作品列表；精选；单版撤回（理由）；审批队列批准/拒绝；举报处置；成员停用/启用（应急管理员受保护，服务端错误如实显示）；审计查询。`/admin/jobs` 与 `/admin/settings` 明确标注第一批未接入并给出原因。 |

## 操作边界与待接入功能

「作品信息」内可下载整包或单个文件，均固定到精确版本。预发布下载需要二次确认。复制独立私有副本由 Agent 通过 `yaji_fork_version` 办理。

- Git 导入、创建和版本维护由已获授权的 Agent 办理。连接方式见 [Agent 接入](../docs/agent-connect.md)。
- **异步作业与重试**：第一批 Git 导入为同步流程，没有独立 worker、重试或取消端点。`/admin/jobs` 只读展示 `GET /api/jobs`，不提供会显示成功的重试按钮。
- **实例策略 / LDAP / OIDC**：LDAP 登录与显式绑定已接入（见 `docs/ldap.md`），OIDC 与实例策略写接口仍未接入；`/admin/settings` 只读展示 session 中的实例状态，没有假保存开关。账号菜单的“账号与绑定”只在已登录时开放。
- **场景验证登记**：第一批契约只有读取版本的 `evidence`，没有登记写接口。详情页只展示服务端返回的证据，不提供模拟登记。
- **推荐版调整（后台）**：第一批后台动作只有精选与单版撤回，没有管理员改推荐指针的接口；因此后台不提供该按钮。
- **审批通知**：首次公开 202 后，工作台显示 `approvalId` 与等待状态；工作台还会通过 `GET /api/approvals?status=pending` 读取当前用户自己的待审批事项，刷新后仍能看到。管理员在 `/admin/approvals` 批准/拒绝。

## 契约偏差与实现假设

1. **响应包封**：列表统一按 `{items,nextCursor}` 读取，同时兼容裸数组和 `works/versions/feedback/...` 键；WorkView 按 `{work,version}` 读取，也兼容扁平 `WorkCard + version`。这些是防御性解析，不改变契约语义。
2. **202 首次公开**：按后端确认的平铺结构 `{code:"approval_required",approvalId,approval}` 解析；只有服务端返回 2xx 并真正执行后才显示成功。
3. **标签查询**：URL 保存规范化后的标签键用于选择状态；请求服务端时尽量换成展示标签（大小写与原始写法更接近服务端数据）。第一批没有独立标签分类接口。
4. **预览地址**：忽略 `VersionView.preview.url` 作为票据来源，始终按需 `POST .../preview-ticket`；这符合「详情页按需申请」。
5. **上传上限**：前端提示 10 MiB，最终以服务端限制与校验为准；客户端 semver 校验只是早期提示，服务端是唯一发布事实来源。
6. **旧演示模块**：`src/lib/demo-store.tsx`、`sample-data.ts`、`preview-fixtures.ts` 与 `admin-actions.ts` 的纯逻辑仍保留给既有单元测试，但没有任何真实页面导入它们，UI 不再暴露演示身份或演示数据。

布局取舍见 [Web 页面骨架](../docs/web-layout.md)；接口字段以 [服务端契约](../docs/api-contract.md) 为准，验收门槛见 [落地检查表](../docs/implementation-readiness.md)。
