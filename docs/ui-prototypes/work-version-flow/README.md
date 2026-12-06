# 雅集 · 作品与版本解耦发版流程（交互原型）

本目录是 [作品与版本解耦的发版流程重设计](../../work-version-flow-redesign.md) 的可点击原型，用于确认信息架构、页面状态与 MCP 对照，不是最终视觉稿，也不连接真实 API。

## 打开

直接双击 `index.html`，或：

```sh
open index.html
```

无需安装依赖、无需启动服务；封面来自同目录上层的 `../assets/*.svg`，分享时保留整个 `docs/ui-prototypes` 目录。

## 可体验路径

1. **工作台 → 新建作品**：只填标题、简介、标签、封面；创建后进入空版本的作品页。
2. **周报速写 → 创建版本**：三步向导（来源与文件 → 版本信息 → 检查并创建），可保存草稿或创建并发布。
3. **版本详情**：草稿的发布检查、协议冲突确认、发布；发布成功后可看到已发布状态。
4. **编辑作品信息**：改标题/简介/标签，不产生版本。
5. **MCP 对照**：右上角按钮打开抽屉，查看当前步骤等价的 MCP 工具调用。

## 直达链接

| Hash | 页面 |
|---|---|
| `#studio` | 工作台 |
| `#work` | 作品页（周报速写） |
| `#new` / `#new-2` / `#new-3` | 创建版本向导第 1/2/3 步 |
| `#version` | 版本详情（草稿，协议待确认） |
| `#version-published` | 版本详情（已发布） |
| `#create` | 新建作品对话框 |
| `#mcp` | 打开 MCP 对照抽屉 |

附加参数：`?clean=1` 隐藏左下角原型说明，便于截图。

## 设计边界

- 所有数据是本地样例；文件选择只读取文件名/大小，不上传、不执行。
- 「发布」不写任何后端状态；协议冲突、默认版本、固定版本引用均为演示。
- 原型覆盖 P0 关键路径；Git 导入、真实续传、暗色主题等以设计文档 §10 为准。
## 截图

| 文件 | 内容 |
|---|---|
| `screenshots/studio-1440.png` / `studio-390.png` | 工作台与作品卡 |
| `screenshots/create-work-1440.png` | 新建作品对话框 |
| `screenshots/work-1440.png` / `work-390.png` | 作品页：作品信息 + 版本列表 + 设置 |
| `screenshots/new-version-1440.png` | 创建版本第 3 步「检查并创建」 |
| `screenshots/version-draft-1440.png` / `version-legal-1440.png` | 版本详情：发布检查与协议确认 |
| `screenshots/version-published-1440.png` | 发布成功后的只读版本 |
| `screenshots/mcp-drawer-1440.png` | Web 页面与 MCP 调用对照 |

设计文档见 [`docs/work-version-flow-redesign.md`](../../work-version-flow-redesign.md)。
