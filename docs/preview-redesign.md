# 雅集 · 作品预览体验与服务重设计方案

**状态：** 评审稿（2026-12-07），尚未实施。  
**范围：** 作品卡片预览弹窗、预览站托管能力、Markdown/代码/Office 只读预览。  
**原型：** [`docs/ui-prototypes/preview-redesign/index.html`](ui-prototypes/preview-redesign/index.html)；可直接双击打开，也可按 README 用静态服务器打开。  
**关联契约：** [Web 布局](web-layout.md)、[API 契约](api-contract.md)、[产品计划](product-plan.md) §交互预览、[发布模型](publish-model-redesign.md) §4.9、[制品注册](artifact-registry.md)。

> 本文把「作品卡点击 → 详情页」改为「作品卡点击 → 预览弹窗」，并把当前只支持「单入口网页 + 纯文本文件」的预览站升级为按版本生成预览清单的只读静态托管。  
> 两处原有非目标需要正式改口：**Vue/React 构建产物预览**（原 P1 明确不做）与 **Office 只读预览**（原计划只支持作者附 PDF）。改口只在方案获批后写入 `README.md` 与相关契约。
> 另有一项隐私口径变更：**浏览量改为公开聚合计数**（仍不含个体访客/实时数据），需同步修订 `docs/product-plan.md` 与 `docs/api-contract.md`。

---

## 1. 结论摘要

1. **卡片点击先预览。** 未按修饰键的左键点击打开预览弹窗；`⌘/Ctrl/中键` 仍按浏览器语义在新窗口打开详情；无可用预览的作品直接进详情。弹窗关闭后回到原卡片，阅读位置不变。
2. **左侧只有一个无边框预览框。** 网页预览直接填满左栏，不设固定画布比例、外圈留白、边框或阴影；文档/提示词/PDF 阅读器在内部加左右留白（纸张居中）。预览内容来自独立预览原点，主站不执行作品脚本。**预览工具栏以半透明悬浮条形式停在左侧底部**；右侧只承载作品信息与业务操作：身份、指标、主操作、版本/包名、内容、标签与运行条件。**指标只读，点赞/收藏/讨论是按钮区里的三个独立按钮。**
3. **指标按查看者裁剪，不伪造。** 浏览量改为公开聚合计数；安装量按 `showInstallCount` 裁剪；新增「评论」公开聚合计数（需契约新增）。公开访客至少看到浏览/点赞/收藏/评论；安装量公开时多一项；owner/admin 始终看到 5 项。隐藏值不渲染成 0。
4. **预览服务从「按路径直出文件」升级为「按版本预览清单托管」。** 发布时分析入口、站点根、静态/SPA 模式、文档与 Office 文件，写入 `version_preview_plans`；请求时只暴露清单内允许的资产。补上目录索引、SPA fallback、根路径资产、Range、字符集与安全响应头。
5. **两种预览原点模式**：
   - **host 模式（本实例采用）**：每个预览会话一个短时子域 `https://<ticket>.pv.example.com/`。根路径资源、history 路由、刷新、localStorage、Worker 都能原生工作；origin 天然隔离。
   - **path 模式（兼容回退）**：`https://preview.example.com/pv/<ticket>/...`。注入 `<base>`、重写 HTML/CSS 根路径、补存储 shim；支持静态站与大部分 SPA 首屏，但深层刷新与 IndexedDB 有限制，明确标注兼容模式。
6. **文档、代码、PDF、Office 统一在预览原点内的只读 Viewer 中渲染。** 主站只接收尺寸、标题与状态，不解析不可信文档；Markdown 走 sanitize + 本地高亮；Office 在隔离的 LibreOffice 转换服务中转成 PDF 派生件，浏览器只读 PDF.js，不在前端解析 Office。
7. **安全边界不放松：** 预览响应继续 `private, no-store`，每次请求重新校验版本可见性与票据；iframe 继续禁止表单、弹窗、顶层导航与主站 Cookie；预览站不是网络隔离，部署侧仍需出口限制。
8. **落地优先复用现有页面与组件：** 新窗口继续用 `/preview/$workId`，详情用 `/works/$workId`，复制/安装/分享/举报/Fork 复用现有组件；弹窗用现有 `Dialog`、`Button`、`Badge`、`Card` 与 i18n/主题 token。原型中的独立层与简化详情层只是演示，不另建页面。

---

## 2. 现状审计

### 2.1 当前链路

| 位置 | 当前行为 | 问题 |
|---|---|---|
| 发现流卡片 `FeedCard` | 整卡是一个指向 `/works/$workId` 的 `<Link>` | 用户必须先离开发现流才能知道作品能不能用；高意向点击被详情页信息淹没 |
| 详情页 | `WorkPreview` 只显示单块预览；网页用票据 iframe，文档用纯文本块 | 预览不是首屏焦点；文档解析只有 `#`/`##` 两种标题与段落；没有 Markdown 表格、代码高亮、目录、文件切换 |
| 预览票据 | `POST /preview-ticket` 返回 `{url, expiresAt}`；TTL 固定 10 分钟 | 长时交互、SPA 懒加载分包、文档切换容易在 10 分钟后失败；契约里没有预览模式与资产清单 |
| 预览站 | `GET /pv/{ticket}/{path}` 精确匹配文件；路径为空才回退 `previewEntry` | 没有目录索引、无扩展名回退、SPA fallback、HTML/CSS 根路径重写；`dist/index.html` 引用 `/assets/*` 的构建产物直接 404 |
| 预览安全头 | CSP `sandbox allow-scripts`、`base-uri 'none'`、`connect-src` 限预览原点 | 沙箱正确，但 `base-uri 'none'` 阻止了 path 模式必需的 `<base>`；没有 Worker/PDF 所需的来源声明 |
| 文本文件读取 | `GET /versions/{id}/file` 限 256 KiB、只收 UTF-8 文本、二进制 415 | 不能读 Office/PDF；大文档无法进入 Viewer；主站不应承担不可信文档解析 |
| 类型识别 | `typedetect` 把 kind 映射到 `web/document/collection/file` | 只覆盖「有没有 HTML 入口」和「有没有文档」；没有「静态站 / SPA / 多入口」「Office 格式」「预览能力」这些维度 |
| 统计 | `WorkStatsView` 有 views/installs/likes/bookmarks/forks；现状 views 只对 owner/admin；无 comments | 浏览量无法在公开预览中展示；评论计数缺失 |
| 导航 | 预览的独立路由 `/preview/$workId` 仍是整页 iframe | 弹窗需要新的 URL 状态、返回语义和焦点管理；现有路由保留为「在新窗口打开」的目标 |

### 2.2 必须保持的约束

- 版本固定：弹窗里的版本选择器、分享链接、复制 Agent 指令都必须锁定具体 `versionId`，不跟随默认版本漂移。
- 即时失效：作品转私、下架、版本撤回/隔离后，旧票据的后续请求立即失败；现有预览站每次请求重新走 `policy.EvaluatePreview`，不能为了性能改成只验签。
- 目录不执行：发现流、用户空间、收藏列表都不加载作品脚本；只有用户主动打开预览弹窗后才创建 iframe。
- 不绕过下载权限：预览票据不是下载票据；预览站不能变成任意文件打包下载入口。Office/PDF 原件只允许 Viewer 读取，预览站不提供目录浏览。
- 统计隐私：不返回个体访客、IP、UA、原始来源 URL；浏览量只以聚合计数公开，不提供实时/个体口径。

### 2.3 落地复用与风格一致性（2026-12-07 评审补充）

**原则：** 弹窗只新增「入口与容器」，不重做已有页面和动作。现有组件优先上移为共享组件；允许小范围抽取，不允许复制一份平行实现。原型只用于确认比例、层级与状态，生产代码不直接搬原型 CSS。

**必须复用**

| 需求 | 复用对象 | 现状位置 | 落地要求 |
|---|---|---|---|
| 在新窗口打开体验 | `/preview/$workId` 路由 + `ImmersivePreviewAction` | `web/src/features/preview-sample.tsx:25` | 用现有 `<Link target="_blank" rel="noopener noreferrer">`，锁定 `version`；必须是真实浏览器新标签，不用弹窗/浮层模拟；不新建第二个全屏预览页 |
| 进入作品详情 | `/works/$workId` + `work-detail.tsx` | `web/src/main.tsx`、`web/src/features/work-detail.tsx` | `navigate` 固定版本；必须是真实路由导航，弹窗内不复制详情页的操作卡/目录/版本证据 |
| 安装、连接、复制 Agent 指令 | `Acquire`、`ClipboardButton`、`fixedPackageRef` | `work-detail.tsx:615`、`:648` | 把复制按钮与 handoff 文本抽成共享组件/helper；弹窗只传 `work/version`，不复制 JSON 拼接 |
| 复制提示词 | `copyPrompt`、`PromptDialog`、`api.getFile` | `work-detail.tsx:413`、`:603` | 复用读取/回退逻辑；弹窗只负责触发与成功态，不再写一套 clipboard fallback |
| 分享 | `TextDialog` + `fixedLink` | `work-detail.tsx:524`、`:638` | 复用已有分享内容与固定版本链接；不新造「分享预览票据」 |
| 举报、Fork、登录 | `ReportDialog`、Fork 流程、`AuthDialog` | `report-dialog.tsx`、`work-detail.tsx`、`auth-dialog.tsx` | 弹窗的「更多」直接打开现有对话框；未登录统一走 `openLogin` |
| 讨论 | 现有 Issues 路由与入口判断 | `work-detail.tsx` 的 `showsIssuesEntry`、`/works/$workId/issues` | 「讨论」按钮直接跳转现有 Issues；不在弹窗内新造评论系统 |
| 预览票据与 iframe | `usePreviewTicket`、`TicketFrame`、`canOpenImmersivePreview` | `preview-sample.tsx:68-86`、`version-file.ts:74` | 抽出共享的 `PreviewFrame`/ticket hook；沙箱属性只维护一份 |
| Office 转换 | 现有 jobs/worker 与审计 | `backend/internal` jobs/worker 路由 | 新增 `office-converter` sidecar，但复用队列、重试、超时、审计；不另建转换系统 |
| 作品卡 | `FeedCard`、`Card`、`WorkCover`、`WorkTagBadges` | `community.tsx:699`、`work-cover.tsx`、`work-tags.tsx` | 在现有卡上增加弹窗触发与播放角标；不重写作品卡 |
| 类型与标签 | `workTypeLabel`、`workKindIcons` | `labels.ts`、`work-cover.tsx` | 右栏直接使用；不新增图标映射 |
| 统计可见性 | `canViewWorkInstalls`、`workVersionChannel` | `api-mapping.ts:1764` | 浏览量改为公开聚合，不再用 `canViewWorkViews` 裁剪；安装量仍复用 `canViewWorkInstalls`；只为 `comments` 新增服务端字段 |
| 文件列表 | `WorkFiles`/`FileRow` | `work-files.tsx` | 抽出「可选中文件行」共享变体，供弹窗切换 Viewer；不复制文件行与格式图标 |
| 版本选择 | 现有版本查询参数与 `VersionSummary` | `main.tsx`、`work-detail.tsx` | 复用 `?version=` 固定版本语义；不新增版本状态源 |
| 对话框、按钮、徽标、骨架、菜单 | `Dialog`、`Button`、`Badge`、`Skeleton`、`DropdownMenu`、`Avatar`、`Separator` | `web/src/components/ui/` | 不新增第二套基础组件；弹窗宽高用 `className` 扩展 |
| 文案与语言 | `useI18n`、`i18n-messages.ts` | `web/src/lib/` | 新增 key 同时补 zh-CN/en-US；禁止硬编码中文 |
| 主题与颜色 | `web/src/index.css` 的 CSS variables | `index.css` | 不新增品牌色/字体/阴影体系；红色只用于错误态 |

**注意：** 现有 `/preview/$workId` 路由只接受 web 入口；本期在同一路由内扩展 `viewer=markdown|pdf|image`，Office 经转换后同样以 `viewer=pdf` 承载，全屏与弹窗共用同一 Viewer 壳。不要为文档/Office 新开 `/preview-doc` 之类路由。

**禁止新造**

- 不新建 `/works/$workId/preview` 或其他第二套全屏预览页；新窗口继续走 `/preview/$workId`。
- 不在弹窗内复制详情页的操作卡、目录、依赖、版本证据；需要时用「进入详情」跳转。
- 不复制 `ClipboardButton`、`Acquire`、`TicketFrame`、`canViewWorkInstalls` 等逻辑。
- 不新增 Dialog/Button/Card/颜色/字体体系；不把原型 CSS 直接搬进生产。
- 不为弹窗单独维护一套 API 错误文案；复用现有 `localizeApiErrorMessage` 与错误映射。
- 不硬编码中文或英文；所有新增文案走 i18n。

**视觉一致性映射**

| 原型元素 | 生产实现 |
|---|---|
| 遮罩 | `DialogOverlay` 的 `bg-black/50`；不加 backdrop-blur |
| 弹窗容器 | `DialogContent` + `rounded-xl border bg-background shadow-lg`；宽高用 `className`，圆角沿用 14px |
| 关闭按钮 | `DialogContent` 默认关闭按钮；窄屏只调整其定位，不新建关闭组件 |
| 主操作 | `Button` 的 `default`/`lg`；不自定义黑底按钮 |
| 指标块 | 可交互项用 `Button variant="outline"/"secondary"`，静态项用 `border rounded-lg` 容器；激活态只用 `secondary`/`accent` + 实心图标，**不用红心/金收藏** |
| 类型、标签、运行条件 | `Badge variant="secondary"`、`WorkTagBadges`、`workKindIcons` |
| 文件行 | 共享 `FileRow` 变体：图标 + 文件名 + 大小 + 选中态；不另写列表 |
| 骨架、空态、错误 | `Skeleton`、`NoResults`、`ErrorBlock` |
| 菜单、版本切换 | `DropdownMenu` / `Select`；不开辟新菜单体系 |
| 字体、圆角、间距 | 现有 system font、`rounded-lg/xl`、16/20/24 间距；不引入新字体 |
| 颜色 | 仅 `destructive` 用于错误；点赞/收藏激活态为中性 |
| 文案 | i18n key + `title`/`aria-label`；不写解释设计意图的长句 |

**落地验收（P0 必过）**

- 代码走查：新窗口链接指向 `/preview/$workId`；详情指向 `/works/$workId`；安装/复制/分享/举报/Fork 复用现组件。
- 无平行实现：不新增第二个预览全屏页、详情操作卡、复制按钮、文件行、Dialog/Button 变体。
- 视觉走查：1440/390/320、明暗、中英；按钮/徽标/圆角/间距/图标与现有详情页一致；无新增颜色。
- `npm run typecheck`、前端测试、构建通过；新增文案在 zh-CN/en-US 都有 key。
- 原型中的 `standalone` 独立层与简化详情层只用于演示，**不得按原型新建页面**。

---

## 3. 交互与视觉设计

### 3.1 点击语义

| 输入 | 结果 |
|---|---|
| 卡片左键单击（无修饰键） | 打开预览弹窗；URL 写入 `?preview=<workId>&version=<versionId>`（有默认版本时） |
| `⌘` / `Ctrl` + 单击、中键 | 浏览器默认行为：在新窗口打开详情页 `/works/$workId` |
| `Shift` + 单击 | 保持浏览器默认（新窗口），不拦截 |
| 键盘 `Enter` / `Space` | 打开预览弹窗 |
| 作品 `previewAvailable=false` | 不拦截，直接进详情页；卡片不显示预览角标 |
| 弹窗内 `Esc` | 关闭弹窗；焦点回到触发卡片 |
| 浏览器后退 | 关闭弹窗（若来自卡片点击）；若深链直达，则回到上一层列表 |
| 弹窗内点击「进入详情」 | 关闭弹窗并 `navigate` 到 `/works/$workId?version=<fixed>` |
| 弹窗内点击「在新窗口打开」 | 在新窗口打开**现有** `/preview/$workId?version=<fixed>`（复用 `ImmersivePreviewAction` 的链接语义，不是新页面） |

卡片角标只在 hover / focus-visible 时出现（无 hover 的设备常显），用播放图标表达「可以上手」，不增加解释性文案。卡片其余信息保持现状；作者入口仍单独可点。

### 3.2 桌面布局

```text
┌─ 遮罩 ───────────────────────────────────────────────────────────────┐
│ ┌─ 预览弹窗 1320 × min(860, 100dvh-56) ─────────────────────────────┐ │
│ │ ┌─ 左 1fr（预览填满，无外圈留白）────┐ ┌─ 右 400px ────────────┐ │ │
│ │ │                                    │ │ 封面 66 · 类型 · 标题 · 作者 │ │ │
│ │ │                                    │ │ 摘要（最多 2 行）          │ │ │
│ │ │      网页预览 / 文档纸面            │ │ 5 个指标：眼/下载/心/收藏/评论 │ │ │
│ │ │      （文档/PDF 左右留白）          │ │ 上下文主操作               │ │ │
│ │ │                                    │ │ 进入详情 · 分享 · 更多      │ │ │
│ │ │         ┌─ 悬浮工具栏 ─┐           │ │ 版本 · 包名 · 内容文件      │ │ │
│ │ │         │ 自适应/A4/PDF · 控件 │     │ │ 标签 · 运行条件            │ │ │
│ │ │         └──────────────┘           │ │ 许可 · Fork               │ │ │
│ │ └────────────────────────────────────┘ └──────────────────────────┘ │ │
│ │                                        └──────────────────────────┘ │ │
│ └──────────────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────┘
```

**尺寸与层级**

- 弹窗：宽 `min(1320px, calc(100vw - 56px))`，高 `min(860px, calc(100dvh - 56px))`；圆角 14（沿用 `rounded-xl`），遮罩沿用 `DialogOverlay` 的 `bg-black/50`，不做全屏 backdrop-blur（性能与画面稳定优先）。
- 左栏：网页预览填满整个左栏，无 padding、固定比例、边框、阴影或圆角（由弹窗外壳裁切）；文档/提示词/PDF 在 Viewer 内部左右各留 48px，让纸张有呼吸空间。
- 悬浮工具栏：绝对定位在左栏底部 16px、水平居中；高约 34–38px，圆角 12px，背景用 `foreground/76` + `backdrop-blur`，图标/文字反色；包含比例、沙箱、刷新/全屏/外开，Office 的页导航/缩放也在这里。工具栏不占布局高度，覆盖在预览内容之上。
- 右栏：400px；22–24 内边距；内容间距 18–20。**右栏本身不滚动**：身份、摘要、指标、主操作固定；版本选择、内容文件、标签、运行条件、许可放进 `info-scroll`，只有该局部区域溢出时出现细滚动条（6px），头部与主操作始终可见。
- 移动端：`≤960px` 全屏 sheet；`≤620px` 网页预览 4:3 填满宽度，文档/提示词/PDF 左右各留 20px，信息列下移、底部固定主操作条。

**视觉规则**

- 指标只给图标 + 数字，不堆「浏览量」「安装量」小标题；全量数字用千分位与等宽数字，`title`/`aria-label` 提供完整语义。
- 不可见指标不渲染成 `0`；公开访客与 owner/admin 都显示浏览量。安装量关闭公开时，公开访客不显示该指标，owner/admin 仍显示真实值。
- 点赞/收藏本身是指标块，也是按钮：激活态用实心图标 + 轻背景，不额外写「已点赞」。
- 只出现三类文案：动作（复制、下载、进入详情）、状态（已复制、已归档、只读）、必要安全提示（沙箱运行）。不写解释设计意图、操作步骤或「为什么这样设计」的说明。
- 错误态只保留一个图标、一句可执行结论、一个主操作；详细错误码放在可展开的 `details` 或 `title`，不占据首屏。
- 中文/英文、明/暗主题都由现有 token 驱动；画布内作品自带样式，不强制主题；文档/PDF 阅读器框架跟随主题，稿件页面保持原稿底色。

**文案边界（对应本次评审要求）**

- 允许出现：动作（复制提示词、下载原件、进入详情）、状态（已复制、已归档、只读、沙箱运行）、身份与版本事实（作者、`v1.2.0`、许可）、必要的隐私说明。
- 不出现：解释交互意图的句子（如「点击卡片即可预览」）、设计理念、操作教学、指标的长解释、空泛形容、为演示而写的说明文字。
- 指标全称放在 `title`/`aria-label`；首屏只留图标 + 数字。错误说明限一句可执行结论，详细错误码进 `details` 或 `title`。
- 原型不设「设计评审」浮层、不标注交互说明；评审所需信息放在本文件与原型 README 中。

**右栏信息顺序（从「是什么」到「能做什么」）**

1. 封面缩略图 + 类型 + 标题 + 作者/关注 + 最近更新时间。
2. 2 行以内的摘要；没有摘要不留空行。
3. 指标行（见 §3.4）。
4. 主操作 + 独立的「点赞/收藏/讨论」按钮行 +「进入详情」+ 分享/更多。
5. 版本选择器（固定版本）+ 发布日期 + 包大小 + `@owner/slug` / 文件名。
6. 内容：站点的关键文件；文档/Office 的可切换文件列表；提示词的单文件。
7. 标签。
8. 运行条件：离线可用、无外部 API、只读、无宏、响应式等，最多 3 个。
9. 底部：许可、是否允许 Fork。

### 3.3 移动端

- 全屏 sheet，关闭按钮固定在右上角，不随内容滚动。
- 网页预览 4:3 填满宽度；作品页本身在预览内滚动，默认展示首屏。
- 悬浮工具栏停在预览底部；窄屏隐藏沙箱文字和 PDF“适配”，保留比例、页码/缩放与图标操作。
- 信息列在预览下方自然滚动；不重复展示桌面主按钮。
- 底部固定操作条：主操作（新窗口/复制/下载）+ 点赞 + 收藏 + 讨论；安全区留白。
- 320px 宽度必须可用：指标 5 项等分，数字不换行；极窄时允许横向滚动文件列表，但不允许页面整体横滚。

### 3.4 指标与权限矩阵

| 指标 | 公开访客 | owner/admin | 说明 |
|---|---|---|---|
| 浏览 `views` | 显示 | 显示 | **改为公开聚合**；只给累计值，不提供实时/个体口径 |
| 安装 `installs` | `showInstallCount=true` 才显示 | 始终显示真实值 | 关闭公开时访客不显示 0，也不出现该指标块 |
| 点赞 `likes` | 显示（只读） | 显示（只读） | 指标区只展示计数；切换在按钮区 |
| 收藏 `bookmarks` | 显示（只读） | 显示（只读） | 指标区只展示计数；切换在按钮区 |
| 讨论 `comments` | 显示（只读） | 显示（只读） | **新增公开聚合**：当前查看者可见 Issue 下的未删除评论数；不含正文、作者、IP；按钮区「讨论」打开现有 Issues |
| Fork `forks` | 收进「更多」 | 收进「更多」 | 弹窗信息密度优先，不占主指标行 |

**指标与功能分离：** 指标区所有数字都是只读展示，不承载点击态；点赞、收藏、讨论作为三个独立按钮放在主操作下方，按钮不重复显示计数，只更新状态（点赞/已点赞、收藏/已收藏）并驱动指标数字变化。

实现上，弹窗打开时并行请求：
- `GET /api/works/{workId}?version={versionId}`：作品与固定版本、预览清单；
- `GET /api/works/{workId}/stats`：计数（新增 comments）；
- `POST /api/works/{workId}/versions/{versionId}/preview-ticket`：预览会话 URL。

卡片已有的 `WorkCard` 数据用作首屏骨架（封面、标题、作者、点赞/收藏/安装），避免弹窗打开先白屏。

### 3.5 上下文主操作

| 作品类型 | 主操作 | 次操作 |
|---|---|---|
| 静态网页 / SPA（site） | 在新窗口打开 | 进入详情、分享、更多 |
| 提示词（prompt） | 复制 Agent 提示词 | 进入详情、在新窗口打开 |
| Skill / 插件 / MCP | 复制 Agent 指令（默认 Claude Code，可切 Codex） | 进入详情、在新窗口打开、安装说明 |
| 文档（doc） | 下载原件（允许时） | 进入详情、在新窗口打开 |
| 文档集 | 下载整包 / 选择文件阅读 | 进入详情、在新窗口打开 |
| Office | 下载原件（允许时） | 进入详情、文件切换 |
| 文件包（bundle） | 进入详情 | 下载（允许时） |
| 点赞 / 收藏 / 讨论 | 三个独立按钮（见下） | — |

> 「在新窗口打开」复用现有 `ImmersivePreviewAction` 的链接语义与 `/preview/$workId` 路由；「进入详情」复用 `/works/$workId`。弹窗内不复制详情页的操作卡、目录或版本证据。

**作品互动按钮**

- 主操作下方固定一行三个等宽按钮：`点赞`、`收藏`、`讨论`；按钮内不显示计数，计数只在指标区。
- 点赞/收藏按钮用 `aria-pressed` 表达状态；激活时实心图标 + 轻背景，文案切到「已点赞」「已收藏」，再次点击取消；取消后指标数回退。
- 讨论按钮复用现有 Issues 入口与 `showsIssuesEntry` 判断，打开 `/works/$workId/issues`；不在弹窗里新造评论系统或输入框。
- 三个按钮在窄屏改为底部操作条图标（保留主操作），桌面保持带文字的等宽按钮。

**复制 Agent 提示词的具体语义**

- `prompt` 作品：直接复制版本内 `prompt.md`/`prompt.txt` 的完整正文；按钮成功态变为对勾 +「已复制」，1.6 秒后恢复，不弹 toast。
- `skill`/`plugin`/`mcp`：复制当前固定版本的交接指令，内容与现有 Acquire 对话框一致，默认 Claude Code；按钮右侧小箭头打开 harness 选择（Claude Code / Codex CLI），选择只影响下一次复制，不改变作品版本。
- 所有复制动作只读；不创建版本、不触发安装、不写入作品状态。失败时按钮显示「复制失败」并保留文本选择兜底。
- 复制/安装复用现有 `ClipboardButton` 与 `Acquire` 内容；将二者上移为共享组件，不在弹窗里复制 JSON 拼接或 clipboard 回退逻辑。
- 分享复用现有 `TextDialog`；复制的是**详情页固定版本 URL**，永远不包含预览票据。
- 「更多」复用现有举报/Fork/登录对话框；不新增第二套治理入口。

### 3.6 状态与错误

| 状态 | 画面 | 主操作 |
|---|---|---|
| 打开中 | 左栏只保留无边框预览框骨架；右栏用卡片数据先显示标题/封面/计数骨架 | 无 |
| 票据申请中 | 画布中心 3 点加载；不闪白 | 取消/关闭 |
| 预览不可用（415/409） | 画布内居中文件图标 + 一句「此版本没有可预览内容」 | 进入详情 |
| 无权限/需登录 | 锁图标 +「登录后查看」 | 登录 |
| 已下架 | 禁止图标 +「作品已下架」 | 返回发现 |
| 会话过期 | 画布内刷新图标 +「预览会话已过期」 | 重新加载（重新签票） |
| SPA 兼容模式 | 左侧悬浮工具栏里的「兼容」小徽标（icon + tooltip） | 在新窗口打开 / 详情 |
| 作品自身报错 | 画布内显示作品自己的错误页；不覆盖作品 UI | 刷新 / 详情 |

所有错误都不显示假成功、假计数、假版本；`operationId` 只在详情错误抽屉里展示。

### 3.7 可访问性与键盘

- 弹窗使用 `role="dialog" aria-modal="true"`，打开时焦点进入弹窗，关闭后回到触发卡片；背景滚动锁定。
- 画布 iframe 有可读标题；Tab 可以进入 iframe；`Esc` 由注入的 bridge 在 iframe 内捕获并 `postMessage` 给父页关闭（否则焦点在 iframe 内时父页收不到键盘事件）。
- 指标块是纯展示容器，不承担点击；点赞/收藏/讨论是独立 button，提供 `aria-pressed`/`aria-label`/`title`。版本选择器、文件切换、复制/下载仍为原生 button。
- 支持 `prefers-reduced-motion`；入场动画 220ms，只做透明度与 8px 位移，不做大幅缩放。
- 色彩对比度达到 WCAG AA；仅有图标的按钮必须有 tooltip 与 aria-label；被作者关闭的计数用「—」或直接不渲染，并提供「作者未公开」语义，不用颜色作为唯一信息。

### 3.8 视觉稿

桌面网页预览（浏览量公开）：

![作品预览弹窗 · 静态网页](ui-prototypes/preview-redesign/screenshots/site-preview-1440.png)

文档集与 Markdown（含代码高亮、文件切换、目录）：

![作品预览弹窗 · 文档集](ui-prototypes/preview-redesign/screenshots/doc-preview-1440.png)

Office 转换 PDF（XLSX 静态打印页、页导航、缩放）：

![作品预览弹窗 · Office](ui-prototypes/preview-redesign/screenshots/office-preview-1440.png)

提示词与一键复制：

![作品预览弹窗 · 提示词](ui-prototypes/preview-redesign/screenshots/prompt-preview-1440.png)

「讨论」按钮打开现有 Issues（原型模拟）：

![作品预览弹窗 · 讨论](ui-prototypes/preview-redesign/screenshots/discussion-preview-1440.png)

公开访客（浏览量公开；示例作品关闭公开安装量）：

![作品预览弹窗 · 访客](ui-prototypes/preview-redesign/screenshots/site-visitor-1440.png)

窄屏 390（全屏 sheet + 底部操作条）：

![作品预览弹窗 · 窄屏](ui-prototypes/preview-redesign/screenshots/mobile-preview-390.png)

暗色主题：

![作品预览弹窗 · 暗色](ui-prototypes/preview-redesign/screenshots/doc-dark-1440.png)

> 原型是本地静态演示：作品 iframe 用 data URL 提供交互样例，Office 用演示 PDF 页面渲染，不代表 LibreOffice 转换结果或安全隔离；真实实现必须走独立预览原点与票据。原型里的 `standalone` 独立层和简化详情层只是对现有 `/preview/$workId`、`/works/$workId` 的视觉模拟，**不得据此新建页面**。

---

## 4. 预览服务设计

### 4.1 目标与边界

**目标**

- 单 HTML、普通多文件静态站、Vite/React/Vue 构建产物都能得到接近作品原生的首屏与交互。
- Markdown、代码、PDF、DOCX/XLSX/PPTX 在只读 Viewer 中打开，不下载就能读。
- 版本发布时一次性分析，运行时只读、快速、可撤销。
- 任何格式失败都有明确、可执行的降级，不伪造运行成功。

**明确不做**

- 不在服务端执行构建（`npm install`、Vue/React 编译、Next/Nuxt 服务端渲染）。
- 不运行 Node/Python 后端；不代理外部 API；不提供作品所需的密钥注入。
- 不提供在线编辑、宏执行、Office 公式重算。
- 不做完整网站托管/CDN；预览仍然是「版本快照的只读体验」。
- 不用截图替代交互预览；截图只能作为极端兼容性降级，且必须标注。

### 4.2 组件与请求流

```text
作品卡点击
  │
  ├─ GET /api/works/{id}?version={vid}          → 版本、预览清单摘要
  ├─ GET /api/works/{id}/stats                  → 计数（comments 新增）
  └─ POST /api/works/{id}/versions/{vid}/preview-ticket
        → { url, expiresAt, mode, viewer, entryPath, documents, office, capabilities, warnings }
  │
  └─ iframe 指向 preview runtime
        ├─ host 模式：https://<ticket>.pv.example.com/
        └─ path 模式：https://preview.example.com/pv/<ticket>/
              ├─ 作品静态资源（清单白名单）
              └─ /__yaji/viewer/{markdown|code|pdf|image}

Office 发布流水线：
  source blob → office-converter（LibreOffice，隔离/无外网）→ PDF 派生 blob
             → version_preview_derivatives → preview runtime 以 viewer=pdf 提供
```

- **主站服务**：票据、权限、预览清单读取、审计。
- **preview runtime**：独立进程/独立 origin；按 Host 或路径前缀找到票据；只读对象存储；执行 CSP；不访问主站 Cookie/业务 API。
- **Viewer 静态资源**：由 preview runtime 以保留命名空间 `/__yaji/` 提供，来自平台构建产物，不来自作品包，作品不能覆盖。
- **对象存储**：继续使用内容寻址 blobs；preview runtime 只读，不做写入。
- **office-converter**：独立 sidecar/进程，只接收内部 job 上传的源文件，返回 PDF；不直连对象存储、不持有主站凭据、默认无外网出口。

### 4.3 发布时生成预览清单

新增表 `version_preview_plans`（与 `work_versions` 解耦，避免 `select *` 影响既有模型）：

```sql
create table version_preview_plans (
  version_id   text primary key references work_versions(id) on delete cascade,
  schema       integer not null default 1,
  status       text not null default 'ready', -- ready / partial / unsupported
  plan         jsonb not null,
  computed_at  timestamptz not null,
  computed_by  text not null default 'pipeline'
);
```

`plan` 示例：

```json
{
  "schema": 1,
  "kind": "web",
  "mode": "spa",
  "entry": "dist/index.html",
  "siteRoot": "dist",
  "viewer": "web",
  "capabilities": ["web", "code"],
  "documents": [],
  "office": [
    { "sourcePath": "季度复盘.xlsx", "format": "xlsx", "expectedViewer": "pdf" }
  ],
  "files": {
    "total": 19,
    "byType": { "html": 1, "js": 8, "css": 2, "svg": 8 },
    "exposed": 19,
    "hidden": 0
  },
  "warnings": []
}
```

**分析顺序**

1. `yaji-package.json.preview` 显式声明（新增可选字段）：`entry`、`mode`、`root`。作者声明优先于自动识别。
2. 版本作者指定的 `previewEntry`（现有 Studio 能力）。
3. 自动识别：
   - `index.html` → 根站点；
   - 单一 `dist/index.html`/`build/index.html` → 构建产物，`siteRoot=dist`；
   - 最浅层的唯一 `.html` → 单页；
   - 多个 `.html` → MPA，逐页可访问；
   - 无 HTML、有 `README.md`/`index.md` → 文档集；
   - 有 PDF/图片 → 对应 Viewer；
   - 有 DOCX/XLSX/PPTX → 记入 `office[]`，由发布/ready 流水线提交 LibreOffice 转换；成功前 `viewer=pdf` 处于 pending；
   - 只有源码/无构建产物 → `unsupported`，明确「此版本没有可运行预览」。
4. 识别 SPA：显式 `mode=spa` 优先；否则「入口 HTML + 单一挂载点 + 构建产物哈希资源」按保守规则标记；无法确定时 `static`，但允许 HTML 请求的 SPA fallback（见 §4.4）。
5. 生成站点根与文件白名单：
   - `siteRoot` = 入口 HTML 所在目录；preview runtime 把该目录视为 `/`，避免 `dist/` 前缀出现在 URL；
   - 只暴露 `siteRoot` 下、扩展名在白名单内的文件；文档按 `documents` 暴露；Office 原件不进入预览白名单，只暴露转换后的 PDF 派生件；
   - 排除点文件、`.env*`、私钥、`.map`、压缩包、未知二进制、可执行文件；
   - 不提供目录列表；请求不存在的路径返回统一 404，SPA 仅在明确模式下回退入口。
6. `warnings` 记录：外部 CDN 引用、绝对外链、超大文件、缺失资源、未识别入口；只用于详情/预览提示，不阻断发布（除非作者显式声明入口不存在）。
7. 对 `office[]` 的每个源文件入队 LibreOffice 转换 job（复用现有 jobs/worker）；plan 只记录源文件，转换状态写入 `version_preview_derivatives`，不阻塞发布。

> 计划生成失败时版本仍可发布；预览返回 `preview_unavailable`，详情页提供文件清单与下载。不能在请求时现场分析并执行构建。

### 4.4 静态托管行为

**路径解析顺序**（两种 origin 模式一致，除前缀/根的处理）：

1. 规范化路径；拒绝 `..`、反斜杠、NUL、绝对路径、编码穿越。
2. 静态文件精确命中（大小写敏感，按清单）。
3. 以 `/` 结尾 → `<path>/index.html`。
4. 无扩展名 → `<path>.html`、`<path>/index.html` 依次尝试。
5. 若 `mode=spa` 且请求 `Accept` 包含 `text/html` → 返回入口 HTML（200），并带 `X-Yaji-Preview-Fallback: 1`。
6. 否则统一 404 文本，不泄露文件是否存在。

**HTML/CSS 处理**

- host 模式：不重写；根路径 `/assets/*` 天然映射到 `siteRoot/assets/*`。
- path 模式：
  - 在入口 HTML `<head>` 最前注入 `<base href="{ticketBase}/{siteRoot}/">`；
  - 重写 HTML 的 `src`/`href`/`srcset`/`poster`/`data` 中以 `/` 开头且能在 `siteRoot` 找到的 URL，改为 base 相对路径；找不到的根路径保持原样（会被 CSP 拦，不伪造）；
  - 重写 CSS 的 `url(/...)` 与 `@import "/..."`：按 CSS 文件所在目录解析目标，输出相对路径；不重写 JS 字符串（构建产物的动态 import 以模块 URL 为基准，通常无需改写）；
  - 注入 bridge + 存储 shim（见 §4.5）；
  - `base-uri` 从 `'none'` 放宽为 `'self'`，否则注入的 `<base>` 不生效。
- 响应头：文本文件 `Content-Type: text/html; charset=utf-8`、`text/css; charset=utf-8`、`text/javascript; charset=utf-8`；PDF `application/pdf`；SVG `image/svg+xml`；未知类型 `application/octet-stream` + `Content-Disposition: inline` 仅在 Viewer 允许的路径。
- **Range 请求**：PDF、音视频、大图片支持 `Range` 与 `Accept-Ranges: bytes`，Viewer 才能分页加载；其他文件忽略 Range。
- **缓存**：由于票据可撤销，带票据响应继续 `private, no-store`；不做浏览器缓存。性能用服务端内存 LRU（版本元数据、压缩后的文本资源）+ 预压缩 + HTTP/2 解决。若未来要放宽，必须单独过安全评审，不能在本方案里默认开启。
- **压缩**：发布或首次读取时对文本资产生成 gzip/brotli，按 sha 缓存；不改变字节，不做 transform 后的缓存错误。
- **目录遍历/白名单**：只读取 `plan` 中 `exposed` 的文件；不允许用预览票据读作品包的任意路径。文档按 `documents` 读取；Office 原件只供转换 worker 读取，预览站仅提供 PDF 派生件。
- **PDF 派生件**：不进入作品文件白名单，由 `version_preview_derivatives` 与票据单独授权，在预留命名空间 `/__yaji/derived/<versionId>/<sha>.pdf` 提供；只读、支持 Range、不写浏览器缓存。

### 4.5 两种 origin 模式

#### host 模式（本实例采用，原生 SPA）

- URL：`https://<ticket>.pv.example.com/`。Host 的第一段即票据；preview runtime 用 Host 解析票据，路径即站点路径。
- 需要：预览域名的泛解析 DNS（`*.pv.example.com`）+ 泛域名 TLS 证书；反向代理把整段 Host 透传给 preview runtime。TLS 可以用 ACME DNS-01 或企业通配证书。
- iframe：`sandbox="allow-scripts allow-same-origin"`。子域 origin 与主站不同；`allow-same-origin` 只让作品访问**自己这个会话 origin** 的 storage，无法读主站或别的作品。
- 因为 origin 唯一：
  - localStorage/sessionStorage/cookie（shim 后）可用；
  - `history.pushState`、刷新、深层链接可用；
  - Worker 可用（PDF.js）；Office 不在浏览器解析；
  - 每个票据一个 origin，关闭后不复用；不存在跨作品 storage 串读。
- **Cookie 隔离**：作品可以写 `Domain=.pv.example.com` 的 cookie，理论上会被其他预览会话看到。Viewer bridge 对 `document.cookie` 做 per-origin 的 shim（存内存/sessionStorage，不写入真实 Domain cookie），并在响应中不依赖 cookie；预览不使用 cookie 鉴权。这样牺牲「跨刷新保留 cookie」的兼容性，换取跨作品隔离。
- **Service Worker**：不承诺；CSP 限制 worker 来源。若浏览器允许注册，也只在一次性子域内生效，关闭票据后无复用价值。文档 Viewer 不需要 SW。
- 直接在新窗口打开预览：同样受 CSP `sandbox` 约束；主站 origin 不在 frame-ancestors 之外。

#### path 模式（兼容回退，仅在无法提供泛域名时使用）

- URL：`https://preview.example.com/pv/<ticket>/...`；不需要泛域名。
- iframe：`sandbox="allow-scripts"`（无 `allow-same-origin`，opaque origin）。已验证：
  - `history.pushState/replaceState` 可用；
  - localStorage/sessionStorage/cookie 抛 `SecurityError`；通过注入 shim（内存 + 伪 `document.cookie`）让依赖这些 API 的前端不崩；
  - IndexedDB 不可用；Worker/Service Worker 被沙箱禁用；
  - 深层路由刷新会丢票据前缀 → 404，不能宣称「完整 SPA」。
- 通过 `<base>` + HTML/CSS 根路径重写 + SPA fallback 覆盖大部分**首屏可运行**的 Vite/React/Vue 构建产物；在 UI 上以「兼容」小徽标 + tooltip 说明，不写长文。
- 作为没有泛域名证书的实例、内网快速验证、单页/多页静态站的标准模式；不因兼容模式降低安全头。

#### 模式决策

实例配置 `YAJI_PREVIEW_HOST_MODE=host|auto|path`：

- **生产部署显式 `host`**：`YAJI_PREVIEW_WILDCARD_HOST` 必填；泛解析 DNS 与泛域名证书缺失时启动失败并给出明确错误，避免静默降级。仓库/本地默认 `path`，便于没有泛解析的环境；`auto` 只在配置通配域时选 host，否则回退 path。
- `auto`：仅在过渡期用于双栈；配置了 `YAJI_PREVIEW_WILDCARD_HOST` 且 DNS/TLS 就绪时用 host，否则 path。
- `path`：只作为兼容回退/本地排障；SPA 的深层刷新与 IndexedDB 限制需在 UI 标注。

### 4.6 会话与票据

- 当前 `TicketTTL` 固定 10 分钟，不适合交互式弹窗与 Office 大文件加载。
- 建议新增 `YAJI_PREVIEW_SESSION_TTL`（默认 30m，最大 2h）与滑动续期：
  - 入口 HTML/Viewer 请求成功时把 `expires_at` 延长到 `min(now+30m, first_issued+2h)`；
  - 静态子资源请求不续期，避免被轮询保活；
  - 每次请求仍重新校验：票据未撤销/未过期、版本 published、作品可见性、私有票据会话/令牌有效。
- 对公开作品，票据泄露的后果仅限于该版本预览内容；对私有作品，票据绑定会话/访问令牌，退出或撤销立即失效。
- 弹窗重新打开、刷新、重新签票会得到新 URL；旧 URL 不回收票据记录，按 TTL 自然失效。
- **统计**：`version.preview` 只在入口 HTML/Viewer 成功响应时记一次；子资源不记，避免一次预览打几十条事件。现有按访客/作品/版本/日去重继续保留。

### 4.7 响应头与 CSP

host 模式示意（path 模式把 `'self'` 换成预览 origin，且 sandbox 去掉 `allow-same-origin`）：

```http
Content-Security-Policy: sandbox allow-scripts allow-same-origin;
  default-src 'none';
  script-src 'self' 'unsafe-inline';
  style-src 'self' 'unsafe-inline';
  img-src 'self' data: blob:;
  font-src 'self';
  media-src 'self' blob:;
  connect-src 'self';
  worker-src 'self' blob:;
  frame-src 'self';
  base-uri 'self';
  form-action 'none';
  object-src 'none';
  frame-ancestors https://app.example.com
X-Content-Type-Options: nosniff
Referrer-Policy: no-referrer
Cross-Origin-Resource-Policy: cross-origin
Permissions-Policy: camera=(), microphone=(), geolocation=(), usb=()
Cache-Control: private, no-store
Vary: Cookie, Authorization
```

- 继续禁止 `allow-top-navigation`、`allow-popups`、`allow-forms`、`allow-modals`、`allow-downloads`。
- `'unsafe-eval'` 首期不放宽；Vue runtime-only / Vite 构建产物通常不需要。若真实样本证明必须，单列为 `YAJI_PREVIEW_ALLOW_EVAL` 开关并重新做隔离验收。
- `worker-src` 只为 PDF.js；path 模式没有 Worker，Viewer 用主线程 fallback；Office 由服务端转换。
- 预览站不做 `X-Frame-Options`（与 frame-ancestors 二选一，避免冲突）。

---

## 5. 文档、代码、PDF 与 Office Viewer

所有 Viewer 都跑在 preview origin 的 iframe 内；主站不解析文件正文。Viewer 是平台可信代码，作品文件是不可信输入。Viewer 的唯一作用是把字节变成只读 DOM/Canvas。

### 5.1 能力矩阵

| 输入 | 首期能力 | 渲染 | 限制/降级 |
|---|---|---|---|
| Markdown（`.md/.markdown`） | 完整只读 | `markdown-it` + `DOMPurify` + 本地 highlight.js | 原始 HTML 默认转义（或严格 allowlist）；外链不可导航；远程图片不加载 |
| 代码（`.js/.ts/.py/.go/.json/.yaml/.css/.html` 等） | 只读高亮 | 按扩展名选语言，行号、复制 | 不执行；`.map` 不暴露 |
| 纯文本/CSV | 只读 | 等宽文本；CSV 可选表格 | 2 MiB 上限；更大给下载 |
| PDF | 只读分页 | PDF.js | 无打印/下载；加密 PDF 显示锁定态；大文件 Range |
| DOCX | 只读 | **LibreOffice → PDF → PDF.js** | 转换后静态页；不保留可编辑结构；字体替换可能偏移 |
| XLSX | 只读 | **LibreOffice → PDF → PDF.js** | 按打印页分页，不保留 sheet tab/公式编辑；大表按打印区域分页 |
| PPTX | 只读 | **LibreOffice → PDF → PDF.js** | 转场/动画/媒体不保留；复杂图表可能偏移；静态页 |
| 图片 | 只读 | `<img>` + 缩放/平移 | SVG 以 `<img>` 引用，不执行脚本 |
| 文档集 | 文件树 + 主文档 | 同上 | 无主文档时显示文件目录，不伪造内容 |
| 压缩包/未知二进制 | 不预览 | — | 文件清单 + 下载（允许时） |

> Office 的「只读」是 **PDF 只读**，不是 Office 在线编辑器；不提供 sheet 切换、公式编辑、幻灯片动画等应用内交互。PDF 阅读器提供页导航、缩放、适配宽度、全屏阅读。

### 5.2 Markdown

- `markdown-it`（GFM 表格、任务列表、脚注、锚点）+ `DOMPurify`；链接只允许 `http/https` 但一律拦截导航（sandbox），页面内相对链接解析到作品文件并在 Viewer 内切换。
- 代码块按 fence 语言高亮；未识别语言回退纯文本；复制按钮通过 `postMessage` 交给父页执行（沙箱内 Clipboard 权限不稳定）。
- 图片：只允许作品内相对路径 + `data:`；远程图片不请求，显示一个安静的图片占位图标（不写长文）。
- 文件切换：Viewer 顶部保留路径；文档集左侧文件树来自 `plan.documents`，点击只切换内容，不重新签票。
- 主题：跟随主站传递的 `theme` 参数；`postMessage` 处理运行时切换。
- 大小上限：2 MiB 文本；超过时显示「文件过大」+ 下载（若允许），不截断后假装完整。

### 5.3 代码高亮

- `highlight.js` 按需注册 12–16 种语言（js/ts/html/css/json/bash/python/go/java/sql/yaml/markdown）；不引入全量语言包。
- 行号与代码复制；不显示 source map；HTML/JS 只作为文本高亮，不执行。
- Viewer 的代码区用 `pre/code`，行号用 CSS counter，避免 DOM 膨胀；超过 2 万行给降级文本。
- 主题用 CSS 变量；暗色下高亮对比度单独验收。

### 5.4 Office：LibreOffice 统一转 PDF（已定）

#### 5.4.1 转换管线

1. 版本进入 `ready`/`published`（owner 上传或 Git 导入完成）后，为清单中的每个 Office 文件创建转换 job（复用现有 jobs/worker，不新造队列）。
2. worker 读取源 blob（输入上限 25 MiB），通过内部接口提交给 `office-converter` sidecar。worker 负责鉴权与存储；converter 不持有对象存储凭据。
3. converter 在独立临时 profile 中执行：
   `soffice --headless --norestore --nolockcheck --convert-to pdf --outdir <tmp> <input>`
   每次转换使用独立 `-env:UserInstallation=file:///tmp/lo-<job>`；禁用宏、Java、恢复、外部链接更新；输入文件名随机化，不拼接用户可控路径。
4. converter 返回 PDF；worker 校验 PDF 魔法字节、页数上限、文件大小，写入内容寻址 blob，并写 `version_preview_derivatives`：
   `source_path / kind='pdf' / sha256 / size / pages / converter_version / status=ready`。
5. 预览票据命中 derivative 时返回 `viewer=pdf`，PDF URL 由 preview runtime 以票据绑定路径提供；PDF.js 只读加载，支持 Range、页导航、缩放、适配宽度。
6. 失败：`status=failed` + 稳定 `error_code`；版本仍可发布；详情/Studio 显示下载与失败原因；重试有上限并记审计。

#### 5.4.2 隔离与安全

- **独立容器/进程**：非 root、只读 rootfs、`cap_drop: ALL`、`no-new-privileges`、`pids/cpu/mem` 限制、`tmpfs` 临时目录；每次转换独立 UserInstallation，避免 profile 锁竞争。
- **无外网**：converter 只加入内部 job 网络；默认无 DNS/外网出口；关闭外部链接更新、远程图片、字体下载。LibreOffice 不访问主站、对象存储或公网。
- **输入/输出限制**：类型白名单（docx/xlsx/pptx，可选 odt/ods/odp）、输入 25 MiB、输出 100 MiB、200 页、单次 60s、并发上限；超限返回稳定错误，不重试。
- **宏与嵌入对象**：宏安全级别设为禁用；不执行 OLE/脚本/附件；不打开外部链接；不保留 Office 数字签名/受保护视图交互。
- **PDF 输出**：只由 PDF.js 解析；禁用 PDF 内 JavaScript、附件、外部链接与打印/下载按钮；平台下载另走 `allowDownload` 与下载票据。
- **供应链**：LibreOffice 版本与镜像 digest 固定；CJK 字体（Noto Sans CJK）随镜像固定；许可证/NOTICE 随镜像和离线包分发；升级走独立评审。
- **作业边界**：job payload 只含版本/源路径/一次性内部引用；审计记录 job id、源路径、耗时、结果，不记录文件正文或用户凭据。

#### 5.4.3 保真契约

- 只读、静态、高保真：目标是「像打印出来的 PDF」，不是 Excel/Word/PowerPoint 的应用内交互。
- 不承诺像素级版式、字体替换、分页、图表动画与原文件完全一致；PPTX 转场/动画/媒体丢失，XLSX 的 sheet tab、公式编辑、筛选不保留。
- 转换失败、超时、超限、字体缺失时，显示真实原因 + 下载入口；不用空白画布伪装。
- 作者同时提供 PDF 与 Office 原件时：derivative 就绪优先用 derivative；derivative 失败时若有作者 PDF 则用作者 PDF；否则文件卡 + 下载。
- UI 必须显示来源文件与「PDF」标识，避免用户误以为在操作原始 Office 文档。

#### 5.4.4 转换状态与 UI

| 状态 | UI |
|---|---|
| `pending` | 文件行显示转换中；预览画布骨架；「在新窗口打开」可用但同样显示 pending |
| `ready` | PDF 阅读器：页码/总页数、缩放、适配宽度；右侧文件列表可切换 |
| `failed` | 文件图标 + 一句失败结论；下载入口；可展开错误码 |
| `unsupported` | 不提供预览，文件清单 + 下载 |

- 转换在发布/ready 阶段预热，弹窗打开时通常已 ready；未 ready 不阻塞详情与下载。
- 大 PDF 使用 Range 分页加载；首页目标 < 1.5s。
- 转换失败不计入作品浏览/安装；单独记录 `office_convert_total{status}` 指标。

#### 5.4.5 为什么不采用浏览器端 Office 解析

- 统一由 LibreOffice 产出一份 PDF，保真、实现与测试面更小；浏览器只维护 PDF.js。
- 不在主站/预览 iframe 内引入 docx/xlsx/pptx 解析库，减少供应链与解析攻击面。
- XLSX 不再是可交互表格，这是选定方案的明确取舍：优先「打开即读、版式接近原件」，不承诺应用内交互。
- 代价是镜像体积、CPU/字体/隔离/队列；这些在 §7.3 与 §9 P3 验收。

### 5.5 Viewer 与主站通信

- 只允许固定消息类型：`ready`、`escape`、`copy`、`theme`、`error`；不带作品数据、不带主站 token。
- 父页校验 `event.origin === previewOrigin` 且 `event.source === iframe.contentWindow`；忽略其他来源。
- copy 由父页执行 `navigator.clipboard`，父页无权限时回退到可选文本；Viewer 不直接访问主站 API。
- 不在 iframe 内渲染主站 UI；Viewer 的工具栏属于预览画布，避免与主站操作混淆。

---

## 6. API 与数据契约

### 6.1 `POST /api/works/{workId}/versions/{versionId}/preview-ticket`

保留路径与既有字段，响应新增可选字段（旧客户端忽略）：

```json
{
  "url": "https://ptk_xxx.pv.example.com/",
  "expiresAt": "2026-12-07T10:30:00Z",
  "mode": "host",
  "viewer": "web",
  "entryPath": "dist/index.html",
  "documents": [
    { "path": "README.md", "title": "周报速写", "type": "markdown", "size": 4100 }
  ],
  "assets": {
    "total": 19,
    "byType": { "html": 1, "js": 8, "css": 2, "svg": 8 }
  },
  "capabilities": ["web", "markdown", "code", "pdf", "office-docx", "office-xlsx", "office-pptx"],
  "office": [
    {
      "sourcePath": "季度复盘.xlsx",
      "status": "ready",
      "pdf": { "path": "__yaji/derived/ver_x/quarterly.pdf", "size": 482000, "pages": 3 },
      "error": null
    }
  ],
  "warnings": ["external-cdn-reference", "office-fidelity-limited"]
}
```

- `mode`：`host`/`path`；客户端据此选择 iframe `sandbox` 属性与错误提示。
- `url` 始终是可直接放进 iframe 的入口：web 为站点根，Markdown/代码/PDF/Office 为 `/__yaji/viewer/<viewer>?file=<sourcePath>`；客户端不自行拼票据路径。Office 的 `viewer` 为 `pdf`，URL 指向 PDF 阅读器壳，由壳加载 `office[].pdf`。
- `viewer`：`web`/`markdown`/`code`/`pdf`/`image`/`none`；Office 永远返回 `pdf`，`capabilities` 里的 `office-*` 只表示源格式可用。
- `documents`：文档集文件列表；最多 200 条，超过截断并给 `documentsTruncated=true`。
- `capabilities`：该版本实际可用的 Viewer 能力；UI 不需要额外探测。
- `office`：每个源文件的转换状态（`pending`/`ready`/`failed`/`unsupported`）、PDF 路径/大小/页数与稳定错误码；UI 据此显示 PDF 阅读器或失败态。
- 失败码沿用/新增：`preview_unavailable`、`preview_unsupported_type`、`preview_plan_missing`、`preview_session_expired`、`office_conversion_pending`、`office_conversion_failed`、`office_conversion_limit`；HTTP 状态与现有错误映射一致。
- `warnings` 使用稳定的 kebab-case 编码（如 `external-cdn-reference`、`missing-entry`、`source-map-excluded`、`large-file`、`spa-detected`、`office-fidelity-limited`、`office-conversion-failed`），UI 只做图标 + 短文案，不把原始分析日志透出。
- 票据 TTL 通过 `expiresAt` 返回；客户端不要硬编码 10 分钟。

### 6.2 `GET /api/works/{workId}/stats`

新增：

```json
{
  "likes": 328,
  "bookmarks": 96,
  "forks": 4,
  "installs": 1240,
  "views": 12800,
  "comments": 42,
  "previews": 860,
  "installCountVisible": true
}
```

- `comments`（界面叫「讨论」）：当前查看者可见 Issue 下、未删除评论的聚合数；公开访客只计 effective public Issue 的公开评论；owner 可计入自己的内部 Issue。只返回计数，不返回评论内容/作者。
- `previews`：仅 owner/admin 返回；公开面 `null`。若产品不想新增该指标，可先不返回，弹窗也不展示。
- `views` 改为对公开访客返回，仍为聚合值；`WorkCard.stats.views` 不再裁剪，列表可继续不展示该指标。
- `WorkCard.stats` 列表结构保持不变；`views` 不再裁剪；`comments` 只加在 stats 接口，避免列表接口每行多一次评论聚合查询。弹窗单独请求 stats。
- 前端 `canViewWorkViews` 不再用于隐藏浏览；实现时移除该分支或改为兼容空壳，避免两套可见性判断。

### 6.3 `VersionPreview` 类型扩展

```ts
type VersionPreviewCapability =
  | 'web' | 'markdown' | 'code' | 'pdf'
  | 'office-docx' | 'office-xlsx' | 'office-pptx' | 'image'

type VersionPreviewDocument = {
  path: string
  title: string
  type: 'markdown' | 'code' | 'pdf' | 'docx' | 'xlsx' | 'pptx' | 'image' | 'text'
  size: number
}

type VersionPreview = {
  kind: 'web' | 'document' | 'collection' | 'file'  // 枚举不变，避免破坏旧客户端
  entryPath: string | null
  url: string | null
  mode?: 'static' | 'spa'
  siteRoot?: string | null
  documents?: VersionPreviewDocument[]
  capabilities?: VersionPreviewCapability[]
  fileStats?: { total: number; byType: Record<string, number> }
  warnings?: string[]
}
```

`kind` 继续表达「网页/文档/文档集/文件包」；Markdown、代码、PDF、Office 的差异放在 `capabilities`/`documents`/`preview-ticket.viewer`，不再扩 `kind` 枚举。

Office 的派生状态只在 `preview-ticket` 响应返回，不放进可缓存的 `VersionPreview`：

```ts
type OfficeConvertStatus = 'pending' | 'ready' | 'failed' | 'unsupported'

type OfficePreview = {
  sourcePath: string
  format: 'docx' | 'xlsx' | 'pptx' | string
  status: OfficeConvertStatus
  pdf: { path: string; size: number; pages: number } | null
  error: string | null
}
```

### 6.4 `yaji-package.json` 扩展

```json
{
  "preview": {
    "entry": "dist/index.html",
    "mode": "spa",
    "root": "dist"
  }
}
```

- 全部可选；`entry` 必须在版本文件清单内，`root` 必须是 `entry` 的祖先目录；`mode` 仅 `static|spa`。
- 与现有 `kind` 校验一致：冲突时以服务端识别 + 作者显式声明为准，不静默忽略；错误信息给出文件路径。
- 不允许 `preview` 指向版本目录外、隐藏文件或压缩包。

### 6.5 数据库与迁移

- `version_preview_plans` 新表（见 §4.3）。
- 新增 `version_preview_derivatives`（Office 转换必需）：

```sql
create table version_preview_derivatives (
  version_id        text not null references work_versions(id) on delete cascade,
  source_path       text not null,
  kind              text not null default 'pdf',
  sha256            text,
  size              bigint,
  pages             integer,
  converter_version text not null,
  status            text not null check (status in ('pending','ready','failed','unsupported')),
  error_code        text,
  created_at        timestamptz not null,
  updated_at        timestamptz not null,
  primary key (version_id, source_path, kind)
);
```

- `sha256/size/pages` 只在 `ready` 时必填；blob 仍按 sha 内容寻址；删除版本/清理时按引用回收。
- 迁移必须可回滚；新增表不修改 `work_versions` 既有列，避免 `select *` 兼容问题。
- 回填：已发布版本中检测到 Office 文件的，创建 `pending` job 后台分批转换；未转换前预览显示 pending，不阻塞发布/下载。首次预览不现场执行 LibreOffice。

### 6.6 兼容性

- 旧 Web 客户端只读 `url`/`expiresAt`，行为不变；新增字段全部可选。
- 旧预览 URL（`/pv/<ticket>/<path>`）继续工作；host 模式是新入口，不强制迁移。
- 契约冻结流程：先更新 `docs/api-contract.md`，再实现；`views` 公开、`office` 派生状态与 `version_preview_plans` 同批写入契约；同步修订 `docs/product-plan.md` 的统计隐私表述与 `docs/web-layout.md` 的可见性说明。MCP 工具不新增预览字段，避免 Agent 契约扩散。
- 前端 `canViewWorkViews` 迁移：实现 PR 中删除该隐藏分支，避免 UI 与 API 出现两套浏览量可见性。

---

## 7. 安全、隐私与运维

### 7.1 威胁与控制

| 威胁 | 控制 |
|---|---|
| 作品 HTML 读取主站 Cookie/API | 独立 origin；iframe sandbox；主站 API 校验 Origin/CSRF；预览 origin 不带主站 Cookie |
| 作品在发现流执行 | 只有用户打开弹窗后才创建 iframe；卡片不注入作品 HTML |
| 票据泄露 | 短时、绑定版本与查看者；每次请求重新校验；转私/撤回/下架立即失败；不写入 Referer |
| 通过预览读任意版本文件 | `plan` 白名单 + `siteRoot` 限制；无目录列表；路径穿越拒绝；隐藏文件排除 |
| 跨作品 cookie 串读（host） | 每票据唯一子域；`document.cookie` shim 为 origin 本地；不使用 cookie 鉴权 |
| 恶意 Office 触发 LibreOffice 漏洞/资源耗尽 | converter 独立容器、非 root、只读 rootfs、无外网、独立 profile；输入/输出/页数/超时/并发上限；job 审计 |
| PDF 内嵌 JS/附件/外链 | PDF.js 禁用脚本、附件、外部链接；sandbox/CSP；不提供打印/下载 |
| 外部网络/SSRF | CSP `connect-src 'self'`；不代理外部 API；部署侧 egress 限制；remote 图片不加载 |
| 顶层跳转/钓鱼/表单 | sandbox 不授予 top-navigation/popups/forms/modals/downloads；CSP form-action none |
| 资源耗尽 | 文件大小、PDF 页数、解码大小、请求速率限制；转换超时；LRU 上限 |
| 缓存泄漏 | `private, no-store` + `Vary`；不把票据响应放进共享缓存 |
| 预览站被当作下载通道 | 白名单只读；二进制不直接暴露；下载仍走平台票据与 `allowDownload` 策略 |
| SPA 模式误判 | 显式 manifest 优先；保守自动识别；兼容模式明确标识；失败给详情/下载 |

### 7.2 隐私

- 弹窗不新增访客标识；统计仍由服务端按 UTC 日去重。
- `comments` 只是聚合计数；不暴露评论正文、作者、Issue 标题；公开面不泄露内部 Issue 数量。
- 浏览量以聚合形式公开；安装量遵守作者开关；不把 `null` 当 `0`。
- 预览 URL 含票据，不进入分享文案、分析事件或服务端访问日志的明文路径；日志只存票据哈希/前缀。

### 7.3 运维

**新增配置（建议）**

```text
YAJI_PREVIEW_HOST_MODE=host                  # 生产部署显式 host；本地默认 path
YAJI_PREVIEW_WILDCARD_HOST=pv.example.com    # host 模式必填
YAJI_PREVIEW_SESSION_TTL=30m                 # 绝对 TTL，最大 2h
YAJI_PREVIEW_VIEWER_ENABLED=true             # 可单独关闭文档/Office Viewer
YAJI_PREVIEW_OFFICE=libreoffice              # libreoffice | off
YAJI_OFFICE_CONVERTER_URL=http://office-converter:8090
YAJI_OFFICE_CONVERT_TIMEOUT=60s
YAJI_OFFICE_MAX_INPUT=25MiB
YAJI_OFFICE_MAX_PAGES=200
```

**Office 转换部署**

- 新增 `office-converter` 服务（LibreOffice + Noto CJK 字体），只加入内部网络；主站 worker 调用内部 `/convert`。
- converter 不挂载对象存储、不持有数据库凭据；输入通过 multipart/临时文件传递，转换完即删除。
- 容器：只读 rootfs、tmpfs `/tmp`、非 root、cap_drop ALL、no-new-privileges、CPU/内存/PID 限额；不发布到公网端口。
- 每次转换独立 `-env:UserInstallation`；禁用宏/Java/外部链接；输入/输出大小、页数、超时、并发硬限制。
- 离线发行包预拉取镜像与字体；启动自检（`soffice --version` + 样例 docx/xlsx/pptx 转换）纳入健康检查。
- 作为独立 compose service 加入预览栈，容器端口只在内网暴露；worker → converter 使用独立内部令牌/网络策略，不接受公网请求。
- 资源基线：镜像约 600–900 MiB；内存 1 GiB、2 并发起步，按队列与 p95 调整；离线包大小与升级窗口纳入发行说明。

```yaml
# 方向性示例：最终以 deploy/ 与安全评审为准
office-converter:
  image: yaji/office-converter:<pinned>
  read_only: true
  tmpfs: ["/tmp:size=1g,mode=1777"]
  cap_drop: [ALL]
  security_opt: ["no-new-privileges:true"]
  mem_limit: 1g
  cpus: 2
  pids_limit: 256
  networks: [preview-internal]
  # 不发布 ports；仅 worker 通过内部 DNS 访问
```

**部署（host 模式）**

- DNS：`*.pv.example.com` → preview runtime 入口；主站与预览站不同 origin。泛解析记录与证书轮换纳入部署检查。
- TLS：泛域名证书；内网用企业 CA，公网用 ACME DNS-01。证书 SAN 必须覆盖 `*.pv.example.com`，过期告警提前 30 天。
- 反代必须保留 `Host` 原样；不能改写成固定 preview host，否则票据无法解析。
- nginx：保留 Host；`proxy_cache off`；不缓冲大 PDF；HTTP/2；预览域名单独 server 块；`frame-ancestors` 只允许主站。
- 回滚：`YAJI_PREVIEW_HOST_MODE=path` 即回退；path 模式不依赖泛域名，旧票据继续按路径工作。发布前验证两种模式的关键路径。

```nginx
# 预览域名单列 server；证书 SAN 覆盖 *.pv.example.com
server {
  listen 443 ssl;
  http2 on;
  server_name ~^(?<ticket>[a-z0-9]{20,64})\.pv\.example\.com$;
  ssl_certificate     /etc/ssl/pv/fullchain.pem;
  ssl_certificate_key /etc/ssl/pv/privkey.pem;

  location / {
    proxy_pass http://preview-runtime:8089;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_cache off;          # 票据响应禁止共享缓存
    proxy_buffering off;      # 大 PDF/Range 不整段缓冲
  }
}
```

**可观测性**

- 指标：`preview_open_total{kind,mode}`、`preview_first_paint_ms`、`preview_error_total{code}`、`preview_asset_429_total`、`viewer_render_ms{format}`。
- 日志：只记 `ticket_hash` 前缀、versionId、mode、状态码、耗时；不记完整 URL、文件名可保留路径但脱敏票据。
- 告警：预览站 5xx 比例、票据校验失败异常升高、Office 转换超时/失败率、转换队列积压、429 比例。

---

## 8. 性能预算

| 场景 | 目标（p75，内网/近端） | 说明 |
|---|---|---|
| 点击卡片到弹窗壳出现 | < 100 ms | 卡片数据先渲染，骨架不等待网络 |
| 点开到网页首屏可见 | < 1.5 s（热）/< 2.5 s（冷） | 含票据、HTML、首包 JS、CSS |
| 文档首屏 | < 1.0 s（≤ 500 KiB） | Markdown/代码本地渲染 |
| PDF 首页 | < 1.5 s（≤ 10 MB，Range） | PDF.js 懒加载 |
| DOCX/XLSX/PPTX 打开（PDF） | < 1.5 s（≤ 10 MB PDF，Range） | 转换在发布/ready 阶段预热；预览只读 PDF.js |
| 预览站错误率 | < 0.5% | 不含作品自身脚本错误 |
| Viewer 初始 JS | < 80 KiB gzip | Markdown/代码壳；PDF.js 单独按需加载（< 500 KiB gzip） |
| Office 转换 | p95 < 30 s（≤ 10 MiB），队列等待 < 2 min | 发布/ready 异步预热；失败不阻塞发布 |

优化手段：

- hover/focus 时 `preconnect` 预览 origin + Router 预取详情；不在 hover 时签票据（会产生 DB 行）。
- 并发请求详情、统计、票据；票据返回后立刻创建 iframe，不串行等待统计。
- 弹窗关闭即销毁 iframe（释放内存与网络）；重新打开重新签票。
- 文本资源预压缩；对象 blob 读取走 LRU；版本元数据短缓存；票据仍每次校验。
- 长文档/代码虚拟滚动；PDF.js 在 host 模式使用 worker，path 模式主线程 fallback；Office 不在浏览器解析。
- Office 转换在发布/ready 阶段预热，不等用户打开才排队；转换慢时先显示 pending，不阻塞详情/下载。
- 不为预览引入第三方 CDN、字体或统计 SDK。

---

## 9. 分期与验收

### 阶段 P0 · 弹窗与卡片（约 1.5 周）

范围：卡片点击语义、URL 状态、弹窗布局/响应式/主题/键盘、详情/统计/票据并行加载、点赞/收藏/关注、进入详情、分享、复制提示词、错误态、空态。
验收：

- 1440/390/320、明暗、中英走查；无横向滚动；焦点返回卡片；Esc 从 iframe 内可关闭。
- 无预览作品直接进详情；`⌘/Ctrl/中键` 不被拦截。
- 公开访客能看到浏览量；安装量关闭公开时不显示 0，owner/admin 仍看到真实值。
- 复制提示词成功/失败都有明确状态；分享链接不含票据。
- **复用检查：** 新窗口指向现有 `/preview/$workId`；详情指向现有 `/works/$workId`；复制/安装/分享/举报/Fork 复用现有组件；没有新建第二套预览页、详情操作卡或基础组件。
- 新增文案在 zh-CN/en-US 都有 key；没有硬编码中文；没有新增色板/字体/圆角体系；按钮、徽标、间距与现有详情页一致。
- 不新增第三方运行时依赖（Viewer 除外）。

### 阶段 P1 · 预览清单与静态托管（约 1.5 周）

范围：`version_preview_plans`、入口/站点根/文件白名单、目录索引、SPA fallback（host 模式）、Range、MIME/charset、HTML/CSS 根路径重写（path 模式）、bridge/存储 shim、会话 TTL/续期、preview-ticket 响应扩展。
验收：

- 单 HTML、多文件静态站、Vite 构建产物（host 模式）可加载根路径 `/assets/*`、刷新深层路由、使用 localStorage。
- path 模式对同一构建产物首屏可运行；深层刷新明确失败并给详情/下载，不白屏。
- 目录请求、无扩展名、404、路径穿越、隐藏文件、私有文件白名单测试通过。
- 票据过期/撤销/转私/下架后资源请求立即失败；共享缓存未缓存票据响应。
- `version.preview` 每次预览只记一次；不因资源请求膨胀。
- 现有详情页内嵌预览、`/preview/$workId`、分享固定版本链接不回归；弹窗关闭后不残留 iframe/网络请求。

### 阶段 P2 · Markdown / 代码 / PDF Viewer（约 1 周）

范围：`/__yaji/viewer` 资源、Markdown sanitize/高亮、代码高亮与复制、PDF.js、文件切换、主题。
验收：

- GFM 表格/任务列表/脚注/代码块正确；原始 HTML 不执行；外链不可导航；远程图片不请求。
- 代码只读、有行号/复制、无执行；超大文件降级。
- PDF 分页/缩放/首页性能；加密 PDF 有明确状态；不提供打印/下载。
- Viewer 消息只接受白名单类型与来源；无主站 token 泄漏。

### 阶段 P3 · Office 转换与 PDF 预览（约 2 周）

范围：`office-converter` sidecar、转换 job、`version_preview_derivatives`、PDF.js 阅读器、DOCX/XLSX/PPTX、错误/超限状态、CJK 字体、隔离与离线包。
验收：

- DOCX/XLSX/PPTX 均能转成 PDF；中文/表格/图表/分页基本可读；PDF 阅读器支持页码、缩放、适配宽度、Range。
- 宏/OLE/外链/远程图片不执行；converter 无外网、非 root、只读 rootfs、资源限制生效；转换不持有对象存储凭据。
- 转换 p95 < 30s（≤10 MiB）；pending/failed 有明确 UI；失败给下载，不白屏；队列积压有告警。
- `version_preview_derivatives` 写入/读取/GC 正确；删除版本后可回收 PDF 派生件；转换重试有上限并审计。
- 转换状态/失败不影响发布、详情、下载；作者附 PDF 的回退路径有效。
- 无浏览器端 Office 解析依赖；PDF.js 与字体/许可证清单随离线包归档。
- host/path 模式都能读 PDF；path 模式无 Worker 时 PDF.js 主线程 fallback 可用。

### 阶段 P4 · host 模式上线与灰度（约 1 周）

范围：泛域名 DNS/TLS、nginx、`YAJI_PREVIEW_HOST_MODE`、灰度开关、回滚演练、监控。
验收：

- 通配证书、Host 透传、`frame-ancestors`、CSP 在真实域名下通过；控制台无 CSP violation。
- 公开/私有/归档/下架/撤回矩阵；私有票据退出登录后立即失效。
- 灰度 5% → 50% → 100%；path 模式回滚演练通过；证书/DNS 故障告警演练通过。
- 现有预览站与 `/preview/$workId` 路由不回归。

### 总体测试矩阵

| 维度 | 覆盖 |
|---|---|
| 浏览器 | 当前 Chrome/Edge/Safari/Firefox 最近两个大版本；内网旧版按实例声明 |
| 尺寸 | 1440、1024、768、390、320；横屏 |
| 主题/语言 | 明/暗；zh-CN/en-US |
| 角色 | 匿名、成员、owner、admin |
| 作品状态 | public、private（owner）、archived、taken_down、withdrawn、quarantined |
| 版本 | default、固定版本、预发布、无版本 |
| 格式 | 单 HTML、多文件、MPA、Vite SPA、Markdown、代码、PDF、DOCX/XLSX/PPTX（含 pending/failed/超限/宏/CJK）、图片、超大/损坏/加密文件 |
| 安全 | CSP、sandbox、路径穿越、票据泄漏/过期/撤销、跨作品 storage/cookie、外链、表单、弹窗、top nav |
| 性能 | 首屏、冷/热、并发 100 预览、429、慢对象存储 |
| 可访问性 | 键盘、焦点、iframe Esc、屏幕阅读器标签、对比度、减少动效 |

### 回滚

- P0/P1/P2/P3 均可用功能开关回退到现有详情页预览；数据表不删除。
- host 模式失败时切 `path`，不阻塞发布；票据 URL 形态变化由服务端返回，客户端不硬编码。
- Office 转换/PDF 阅读失败时回退到「文件清单 + 下载」，不把错误当空文档。

---

## 10. 风险与备选

| 风险 | 影响 | 缓解 |
|---|---|---|
| 泛域名证书轮换/解析失效 | 全部 host 预览不可用 | 证书到期告警、DNS 巡检；过渡期可临时切 `auto/path`，但不作为常态 |
| SPA 自动识别误判 | 静态站 404 被回退成首页 | 作者 manifest 显式声明；保守识别；错误可回退 |
| HTML/CSS 重写遗漏 | path 模式资源 404 | host 模式优先；重写只处理可解析的根路径；测试 Vite/React/Vue 样本 |
| LibreOffice 转换漏洞/资源耗尽 | 转换容器被攻破或拖垮 | 独立容器、非 root、只读 rootfs、无外网、独立 profile、输入/输出/页数/超时/并发限制、job 审计、镜像 digest 固定 |
| Office 转换保真不足 | 版式/字体与原件有差异 | 明确「PDF 只读、非像素级」契约；CJK 字体固定；失败/超限给下载；不白屏 |
| 转换排队导致预览延迟 | 用户打开时 pending | 发布/ready 阶段预热；队列告警；pending 状态可见；不阻塞详情/下载 |
| Viewer bundle 过大 | 首屏慢 | 按格式懒加载；预算 80 KiB 初始包；离线包体积评估 |
| 票据 TTL 延长 | 链接生命周期变长 | 滑动 + 绝对上限；每次请求重新校验；私有票据绑定会话；不写缓存 |
| 评论文档计数昂贵 | 详情接口变慢 | 只在 stats 接口查一次；索引 `issues(work_id, visibility, deleted_at)`；必要时 30s 进程缓存（只缓存计数） |
| iframe 内 Esc/焦点 | 用户困在作品里 | bridge postMessage；固定关闭按钮；焦点陷阱；键盘走查 |
| 浏览量公开后的误读/刷量 | 用户把累计值当实时使用量 | 只展示 UTC 日聚合口径；不提供实时；详情保留「安装量（下载完成）」等限定；服务端去重不变 |
| 「快速预览」变成「快速离开详情」 | 详情页入口弱化 | 弹窗内始终有「进入详情」；统计详情页浏览不受弹窗影响；分享仍指向详情 |

---

## 11. 待确认问题（需要产品/安全负责人拍板）

1. **评论数的口径**：是 Issue 评论数，还是未来作品级评论？本方案按「当前查看者可见 Issue 的评论聚合」实现。
2. **是否允许 `unsafe-eval`**：首期不放宽；若真实样本必须，需要单列开关与隔离复验。
3. **卡片默认点击是否改变全部入口**：本方案先覆盖发现流/收藏/关注流；Studio、后台列表仍进详情（运营场景）。
4. **移动端是否保留「在新窗口打开」**：本方案保留为底部主操作之一；也可在窄屏降级为「全屏预览」内嵌。

已定：浏览量公开；采用 host 模式（泛域名）；Office 统一走 LibreOffice → PDF。

---

## 12. 附录

### A. 原型操作

- 直接打开 `docs/ui-prototypes/preview-redesign/index.html`。
- 点击任意作品卡打开弹窗；`Esc` 关闭；点击右侧文件切换 Viewer；Office 场景可翻页/缩放；点赞/收藏可切换；「复制提示词」在提示词场景可用。
- 场景直达：`index.html#site`、`#doc`、`#office`、`#prompt`、`#tide`、`#city`。
- 访客视角：`index.html?visitor=1#site`（浏览量公开；示例作品关闭公开安装量）。
- 暗色：`index.html?theme=dark#doc`。
- 窄屏：打开 `mobile-frame.html`（390 × 844 设备框）。
- `?static=1` 关闭动画，仅用于截图；产品运行不使用。

### B. 已做的浏览器能力验证

用 headless Chrome 对同一段子文档做了最小验证（2026-12-07）：

| 能力 | path 模式（sandbox allow-scripts） | host 模式（唯一子域 + allow-same-origin） |
|---|---|---|
| `history.pushState/replaceState` | 可用（但深层刷新会丢票据前缀） | 可用，刷新可用 |
| localStorage / sessionStorage | 被沙箱拒绝（需 shim） | 可用 |
| `document.cookie` | 被沙箱拒绝（需 shim） | 可用（需按 §4.5 做 per-origin shim 防跨会话） |
| IndexedDB | 拒绝 | 预期可用（上线前复验写入） |
| Web Worker | 拒绝 | 可用 |
| Service Worker | 拒绝 | 可能；不承诺 |
| 根路径 `/assets/*` | 需重写/`<base>` | 原生 |
| 跨作品存储 | 不共享（opaque） | 子域隔离；cookie 需 shim |

> 该验证只证明浏览器行为，不代表真实预览站的 CSP、TLS、反向代理与撤销矩阵已通过；实现阶段需要重新跑完整安全验收。

### C. 依赖与许可证（首期候选）

| 用途 | 依赖 | 版本策略 | 许可证 | 备注 |
|---|---|---|---|---|
| Markdown | `markdown-it` | 15.x 锁定 | MIT | 只读渲染 |
| 清洗 | `dompurify` | 3.x 锁定 | MPL-2.0 OR Apache-2.0 | 只对允许的 HTML 子集 |
| 高亮 | `highlight.js` | 11.x 锁定 | BSD-3-Clause | 按需注册语言 |
| PDF | `pdfjs-dist` | 6.x 锁定 | Apache-2.0 | worker + legacy build |
| Office 转换 | LibreOffice | 镜像 digest + 版本固定 | MPL-2.0（发行版组件许可证随镜像清单） | 独立 converter 镜像，离线预拉取 |
| CJK 字体 | Noto Sans CJK | 版本固定 | OFL-1.1 | 随 converter 镜像；字体缺失会改变版式 |
| 文档字体 | DejaVu / Liberation | 随发行版固定 | 各自许可证 | 仅随 converter 镜像，不进入 Web bundle |

所有 Web 依赖进入 `web/viewer` 独立构建产物，随离线发行包分发；不使用 CDN，不在主站 bundle 中加载 Office 解析库。LibreOffice 与字体只存在于 `office-converter` 镜像，随离线包归档许可证/NOTICE；`web/public/licenses` 同步更新 PDF.js/Markdown/高亮依赖清单。

### D. CSP 与预览响应头（path 模式差异）

path 模式把：

- `sandbox allow-scripts allow-same-origin` → `sandbox allow-scripts`；
- 所有 `'self'` 来源 → `https://preview.example.com`（或 `PreviewBaseURL`）；
- `connect-src 'self'` → `connect-src https://preview.example.com`；
- 入口 HTML 注入 `<base>` 与存储 shim；
- 不承诺 Worker/PDF 多线程；PDF.js 使用主线程 fallback。

### E. 相关文件

- 现有预览：`backend/internal/preview/server.go`、`web/src/features/preview-sample.tsx`、`web/src/lib/version-file.ts`
- 现有卡片/详情：`web/src/features/community.tsx`、`web/src/features/work-detail.tsx`
- 类型识别：`backend/internal/typedetect/`
- 统计：`backend/internal/api/stats_handlers.go`
- 契约：`docs/api-contract.md`、`docs/web-layout.md`、`docs/product-plan.md`
- 原型与截图：`docs/ui-prototypes/preview-redesign/`
