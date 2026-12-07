# 雅集 · 作品预览弹窗原型

这是 [作品预览体验与服务重设计方案](../../preview-redesign.md) 的配套可交互原型，用于评审「点击作品卡先预览」的信息层级、桌面/窄屏布局与文档/Office 预览承载方式。不是最终视觉稿，也不连接真实 API。

## 打开

直接双击 `index.html`，或在本目录启动任意静态服务器：

```sh
python3 -m http.server 4173
# http://127.0.0.1:4173/index.html
```

不需要安装依赖、不需要联网。封面取自 `../assets/*.svg`；没有外部字体、脚本或图表库。

## 可体验

- 点击任意作品卡打开预览弹窗；`Esc`、右上角关闭按钮或点击遮罩关闭。
- 左侧只保留一个无边框预览框，没有任何浏览器条、底栏或外圈画布留白：网页直接填满左栏；文档/提示词/PDF 在阅读器内左右留白。比例、沙箱、刷新、全屏、在新窗口打开都以半透明悬浮条停在左侧预览底部，不占右侧详情栏。右侧只有版本/内容/标签区域局部滚动，身份、指标和主操作固定，不出现整栏滚动条。网页场景可切换山脊线/溪谷线，文档场景可切换文件，Office 场景按 LibreOffice → PDF 方案展示静态页，可切换源文件、翻页与缩放。
- 右侧：五项指标只读；点赞/收藏/讨论是主操作下方三个独立按钮，点赞/收藏切换后只更新指标数字；关注作者；复制提示词（提示词场景）；进入详情；分享链接；更多菜单。
- 版本下拉可切换 `v1.2.0` / `v1.1.0`（演示状态，不重新加载真实内容）。
- 「在新窗口打开」在浏览器新标签打开全屏预览层（模拟现有 `/preview/$workId`）；「进入详情」打开简化详情层，用于验证动作语义。

## 与真实页面复用（落地约束）

- 原型里的「在新窗口打开」会在新标签打开同一个静态页的 `?standalone=<id>` 全屏层，只是模拟现有 `/preview/$workId`；生产必须复用 `ImmersivePreviewAction` 与既有路由，**不要再建全屏预览页**。
- 「进入详情」模拟现有 `/works/$workId`；生产直接导航，不在弹窗内复制详情页。
- 复制提示词 / Agent 指令、分享、举报、Fork 必须复用现有 `ClipboardButton`、`Acquire`、`TextDialog`、`ReportDialog` 与 Fork 流程，不复制文本拼接或 clipboard fallback。
- 弹窗复用现有 `Dialog`、`Button`、`Badge`、`Skeleton`、`DropdownMenu`、`Avatar`、`Separator` 以及 i18n/主题 token；原型 CSS 只用于评审比例与层级，不直接搬进生产。
- 原型把点赞/收藏的激活态做成中性样式；生产不要引入红心/金色收藏等新颜色。
- 明暗主题：右上角主题按钮。

## 直达

| 地址 | 场景 |
|---|---|
| `index.html#site` | 静态网页 · 山行手记 |
| `index.html#doc` | 文档集 · 周报速写（Markdown + 代码高亮） |
| `index.html#office` | Office · 季度复盘（XLSX / DOCX / PPTX） |
| `index.html#prompt` | 提示词 · 品牌语气提示词 |
| `index.html#tide` | 静态网页 · 潮汐时钟 |
| `index.html#city` | 文档集 · 城市索引 |
| `index.html?static=1&standalone=site` | 模拟「在新窗口打开」的全屏预览 |
| `index.html?static=1&discussion=site` | 模拟「讨论」按钮打开现有 Issues 页面 |

附加参数：

- `?visitor=1`：公开访客视角，浏览量公开；示例作品关闭公开安装量（少一项安装量）。
- `?theme=dark`：暗色主题。
- `?static=1`：关闭过渡/动画，便于截图。
- `mobile-frame.html`：390 × 844 设备框内的窄屏布局。

## 设计边界

- 所有作品、计数、作者、文件均为本地演示数据；点赞/收藏/关注只存在内存中，刷新即恢复。原型的 Office 区域是转换后 PDF 页面的视觉模拟，不是实际 PDF.js 渲染。
- 网页场景用 `iframe` + data URL 提供交互样例，不是真实预览站；Office 用演示 PDF 页面 DOM 渲染，不解析真实文件，也不代表 LibreOffice 转换结果或安全隔离。
- 复制/下载/分享使用浏览器能力；`file://` 下剪贴板可能被拒绝，已做文本选择兜底。
- 原型没有引入任何 Office/Markdown/高亮依赖；真实实现中的 Viewer、CSP、票据与静态托管设计见方案文档。

## 截图

| 文件 | 内容 |
|---|---|
| `screenshots/site-preview-1440.png` | 桌面 · 网页预览（owner 视角） |
| `screenshots/doc-preview-1440.png` | 桌面 · 文档集与 Markdown |
| `screenshots/office-preview-1440.png` | 桌面 · Office 转换 PDF |
| `screenshots/prompt-preview-1440.png` | 桌面 · 提示词与复制 |
| `screenshots/site-visitor-1440.png` | 桌面 · 公开访客（浏览量公开，安装量关闭示例） |
| `screenshots/mobile-preview-390.png` | 窄屏 · 全屏 sheet |
| `screenshots/doc-dark-1440.png` | 暗色主题 |
| `screenshots/discussion-preview-1440.png` | 讨论按钮打开的 Issues 模拟页 |

截图由 headless Chrome 以 `?static=1` 生成，尺寸 1440 × 900；窄屏为 390 × 844 设备框。
