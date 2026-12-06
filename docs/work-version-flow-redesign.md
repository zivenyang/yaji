# 雅集 · 作品与版本解耦的发版流程重设计

**状态：** 设计稿 v1；P0 已按 §10 落地（Web/HTTP/MCP）；P1 已落地 Git 导入、创建封面上传、草稿徽标、版本搜索、续传 UI、MCP links/设置字段；P2 已落地旧 MCP 工具 deprecation、发版漏斗聚合与版本证据/预览增强。**日期：** 2026-12-06。**范围：** Studio 作品维护、创建版本、版本详情、公开作品页发版入口、MCP 发布工具面、对应 HTTP API；**不改数据库表**。P0 已修改业务代码；落地拆分与验证见 §10。

**关联材料**

- 交互原型：[`docs/ui-prototypes/work-version-flow/index.html`](ui-prototypes/work-version-flow/index.html)（本地直接打开；`#studio` / `#work` / `#new` / `#version` 可直达）
- 现有发布模型：[`publish-model-redesign.md`](publish-model-redesign.md)
- 现有 Web 骨架：[`web-layout.md`](web-layout.md)
- 现有 API 契约：[`api-contract.md`](api-contract.md)
- 现有 Agent 指南：[`web/public/llms.txt`](../web/public/llms.txt)、[`web/public/agent-kit/README.md`](../web/public/agent-kit/README.md)
- 落地后的界面截图：[`docs/verification/ui-polish/`](verification/ui-polish/README.md)

---

## 0. 一页结论

1. **领域模型不需要重做，交互需要重做。** 代码里作品（`works`）与版本（`work_versions`）已经是两张表、两套生命周期；问题在于 Web 把「作品资料、上传文件、版本元数据、协议确认、发布、设置」全部塞进同一个维护页，MCP 又把「上传」暴露成 Agent 必须自己编排的底层步骤。
2. **作品是稳定容器，版本是不可变快照。** 创建作品只填作品资料；进入作品先看到作品资料与版本列表；点「创建版本」才进入版本资料的填写。作品资料编辑不产生版本，版本发布后不覆盖。
3. **Web 目标结构：** 工作台列表 → 作品页（作品信息 + 版本列表 + 设置侧栏）→ 创建版本向导（来源 → 版本信息 → 检查）→ 版本详情（草稿检查、协议确认、发布；已发布只读 + 撤回/修正）。上传表单从作品页移走。
4. **MCP 目标结构：** 新增 `yaji_update_work`；`yaji_create_version` 支持 `files` 内联文件与 `publish=true`；`yaji_get_work` 支持 `includeVersions`。文本作品从「6 次调用 + 外部 PUT」降为 **3 次调用**（建作品 → 建版本并发布 → 按需公开），二进制大包仍走 `uploadId`。
5. **API 只做加法：** `POST /api/works` 接受 `cover`；`PATCH /api/works/{id}` 接受 `title`/`cover`；版本列表返回 `nextSemver`；草稿版本允许改 `semver`/`notes`/`previewEntry`；新增删除草稿接口。**无业务表变更**；草稿编辑需要一条触发器迁移 `0021` 放宽 ready 元数据（见 §7）。
6. **P0 闭环（已落地）：** 作品页拆分、创建作品对话框、创建版本向导、版本详情、`nextSemver`、`yaji_update_work`、`create_version(files, publish)`、`confirm_version_license`、草稿删除。P1 再补 Git 导入、封面创建时上传、工具收敛。

**一句话验收：** 新用户创建作品时只填作品资料；进入作品能看到资料与版本列表；点「创建版本」才填版本资料；发布前能看到「草稿 / 待确认协议 / 已发布」的真实状态；Agent 不打开 Web 也能用三次调用完成一个文本作品的发布。

---

## 1. 现状与问题

### 1.1 Web：一个页面同时承担三种任务

当前 `/studio/works/$workId` 是一个长页面，按代码顺序大致是：

| 区块 | 现状 | 证据 |
|---|---|---|
| 创建作品 | 只有标题、简介、标签；没有封面、可见性、设置 | [`studio.tsx:249`](../web/src/features/studio.tsx#L249) |
| 发布流程条 | 上传 → 协议 → 发布 → 公开 四步 | [`studio.tsx:840`](../web/src/features/studio.tsx#L840) |
| 封面 | 独立卡片，位于发布流程下方 | [`studio.tsx:290`](../web/src/features/studio.tsx#L290) |
| 上传表单 | 文件/文件夹、版本号、预览入口、来源、预发布、发版说明；主按钮「上传并校验」 | [`studio.tsx:658`](../web/src/features/studio.tsx#L658) |
| 识别/协议 | 上传后才出现；协议卡在页面中部，发布按钮在版本列表里 | [`studio.tsx:870`](../web/src/features/studio.tsx#L870)、[`studio.tsx:939`](../web/src/features/studio.tsx#L939) |
| 版本列表 | 与上传表单同页，行内按钮「选择协议 / 发布 / 修正版 / 撤回 / 查看」 | [`studio.tsx:569`](../web/src/features/studio.tsx#L569) |
| 设置 | 包名、发布设置、可见性、生命周期、默认版本分散在右侧 | [`studio.tsx:1060`](../web/src/features/studio.tsx#L1060) 起 |

这带来四个直接后果：

1. **用户的心智模型是「发版」，页面却先要求「上传」。** 进入作品页第一眼是上传表单，而不是「这件作品是什么、已经有哪些版本」。
2. **作品资料没有统一入口。** 标题不能改（`PATCH /api/works` 的 allowlist 不含 `title`，见 [`works_handlers.go:443`](../backend/internal/api/works_handlers.go#L443)）；封面走单独接口（[`server.go:153`](../backend/internal/api/server.go#L153)）；包名、可见性、设置各走各的卡片。用户要改「作品资料」得在四五个卡片之间找。
3. **版本创建把四件事压成一次提交。** 选文件、填版本号/说明/来源、等待识别、确认协议，然后还要去版本列表再点一次「发布」。主按钮叫「上传并校验」，但用户以为已经发布；发布 409 时又要回到页面中部找协议卡。
4. **草稿不可编辑。** 版本创建后 `PATCH` 只允许 `prerelease`/`license`/`copyright`/来源字段（[`works_handlers.go:1653`](../backend/internal/api/works_handlers.go#L1653)），版本号写错或说明漏写只能撤回/重建；而 `ready` 版本又没有删除接口。

### 1.2 MCP：文本作品也要走完整上传编排

当前 Agent 发布一个纯文本 Skill 的典型路径：

```text
yaji_create_work
  → yaji_create_upload(filename, size, sha256)
  → yaji_issue_upload_grant / 旧传输端 PUT 原始字节
  → yaji_complete_upload
  → yaji_create_version(workId, semver, uploadId)
  → yaji_publish_version
  → yaji_set_work_visibility(public)   # 如需公开
```

问题不在底层能力，而在**默认路径太重**：

| 问题 | 证据 |
|---|---|
| `yaji_create_version` 强制 `uploadId`，不能直接给文件内容 | [`mcp_backend.go:1083`](../backend/internal/api/mcp_backend.go#L1083) |
| Agent 必须自己算 SHA-256、选分片、发外部 HTTP PUT | [`llms.txt` 核心工作流](../web/public/llms.txt) |
| 没有 `yaji_update_work`；连 `PATCH` 已支持的 `summary` 也没有工具 | 工具表见 [`mcp_p1_tools.go:64`](../backend/internal/api/mcp_p1_tools.go#L64) 起 |
| `nextSteps` 是静态字符串，不区分「还没版本 / 有草稿 / 已发布」 | [`mcp_backend.go:1302`](../backend/internal/api/mcp_backend.go#L1302) |
| 作品资料更新被拆成 `set_work_tags` / `set_work_settings` / `set_work_visibility` / `set_work_kind` / `set_work_legal_defaults` 五个工具 | [`mcp_p1_tools.go:64`](../backend/internal/api/mcp_p1_tools.go#L64) 起 |

对 Agent 来说，这不是「灵活」，而是**每一步都可能失败、都要重试和幂等键**。绝大多数作品是提示词、文档、Skill 或小网页，完全可以在一次工具调用里完成「建版本 + 发布」。

### 1.3 根因

| 根因 | 表现 |
|---|---|
| 用「上传」组织页面，而不是用「作品 → 版本」组织 | 作品页主视觉是表单；版本列表被压在表单下面 |
| 作品资料没有统一写入契约 | 标题、封面、标签、包名、设置各自为政 |
| 版本创建把「草稿」和「发布」混为一次动作 | 主按钮语义不清；协议确认位置远离发布按钮 |
| MCP 只暴露底层上传原语 | Agent 需要自己编排传输，文本作品也要走二进制流程 |
| 缺少「版本详情」这个对象页 | 草稿的检查、编辑、协议、发布只能挤在列表行里 |

### 1.4 本稿明确不做

- 不改数据库表结构、版本不可变、默认版本/预发布规则、可见性/治理状态机。
- 不做在线编辑器、在线预览构建器、Git 历史浏览。
- 不做「跳过协议确认直接发布」或「自动公开」。
- 不在本批删除现有 MCP 工具名（GA 冻结）；新工具优先，旧工具保留并标注。
- 不把公开作品页改成 Studio；公开页只做人类消费与固定版本分发。

### 1.5 现状与目标对照

| 维度 | 现状 | 目标 |
|---|---|---|
| 创建作品 | 标题、简介、标签；封面/设置后置 | 作品资料（+封面/高级设置）；不要求文件 |
| 作品页 | 上传表单 + 版本列表 + 设置同页 | 作品信息头部 + 版本列表主栏 + 设置侧栏 |
| 创建版本 | 作品页内嵌表单，主按钮「上传并校验」 | 独立三步向导：来源 → 版本信息 → 检查 |
| 草稿 | 不可编辑、不可删除，协议卡远离发布按钮 | 版本详情页：编辑/删除/确认协议/发布 |
| 作品资料编辑 | 标题不可改，封面/设置/可见性分散 | 一个「编辑作品信息」入口 + 设置侧栏 |
| MCP 文本发版 | 6+ 次调用，必须外部 PUT | 3 次调用：建作品 → 建版本并发布 → 公开 |
| MCP 作品资料 | 无 update_work，summary 无工具 | `yaji_update_work` 一次更新 |
| 协议确认 | Web 有独立接口，MCP 无对应工具 | Web/MCP 都有 `confirm`，理由 2–500 字 |

---

## 2. 目标模型：作品与版本的边界

### 2.1 字段归属

| 归属 | 字段 | 说明 |
|---|---|---|
| **作品** | `title`、`summary`、`tags`、`cover` | 稳定资料；编辑不产生版本 |
| **作品** | `visibility`、`allowFork`、`allowDownload`、`showInstallCount`、`issues*` | 作品设置；与版本无关 |
| **作品** | `kind`、`docSubtype` | 首个版本自动识别；作者可修正 |
| **作品** | `packageName`（`@owner/slug`） | 首次发布前可改 slug；发布后锁定 |
| **作品** | `defaultVersionId`、`latestVersionId` | 服务端按 SemVer 自动维护 |
| **作品** | `archivedAt`、`moderationState` | 生命周期/治理 |
| **版本** | `semver`、`notes`、`prerelease` | 版本身份与发布说明 |
| **版本** | 文件清单、`dist_sha256`、`dist_size`、manifest | 不可变内容 |
| **版本** | `previewEntry` | 预览入口（服务端分析/作者覆盖） |
| **版本** | `license`、`copyright`、`licenseSource` | 发布时快照 |
| **版本** | `source*` | 上游来源快照 |
| **版本** | `status`、`publishedAt`、`withdrawnAt` | `ready`（草稿）/`published`/`withdrawn`/`quarantined` |
| **版本** | evidence | 真实执行结果；记录不等于平台验证 |

### 2.2 四条硬规则

1. **作品可以先于版本存在。** 创建作品不要求文件；作品页显示空版本状态和「创建第一个版本」。
2. **作品资料编辑不产生版本。** 改标题/简介/标签/封面只更新 `works`，不改历史版本、不改包内容。
3. **版本创建是草稿，发布是独立动作。** `ready` 是草稿，可编辑、可删除；`published` 后不可覆盖。`publish=true` 只是把两步合并成一个请求，服务端仍按「先建草稿、再发布」执行。
4. **公开是作品级，发布是版本级。** 作品可以私有且有已发布版本；公开至少需要一个已发布版本，公开动作不改变版本。

### 2.3 状态机

**作品：**

```text
私有 · 无版本 ──创建版本──▶ 私有 · 有草稿 ──发布──▶ 私有 · 有正式版 ──公开──▶ 公开
       │                         │                         │
       └──────────── 归档/下架（任一状态，治理） ◀──────────┘
```

**版本：**

```text
ready（草稿） ──publish──▶ published ──withdraw──▶ withdrawn
     │                          │
     └──delete（仅草稿）          └──admin──▶ quarantined
```

**动作矩阵：**

| 版本状态 | 可编辑资料 | 可确认协议 | 可发布 | 可撤回 | 可删除 | 可修正 |
|---|---|---|---|---|---|---|
| `ready` | ✓（semver/notes/previewEntry） | ✓ | ✓ | — | ✓ | — |
| `published` | 仅 `prerelease` | — | — | ✓ | — | ✓（reissue） |
| `withdrawn` | — | — | — | — | — | — |
| `quarantined` | — | — | — | — | — | — |

> 作品归档/下架后，上表所有写操作停止；仅保留解档/申诉/删除等作品级动作。

---

## 3. 目标信息架构

### 3.1 路由

| 路由 | 页面 | 说明 |
|---|---|---|
| `/studio` | 工作台 | 作品列表 + 新建作品对话框 |
| `/studio/works/$workId` | 作品页 | 作品信息 + 版本列表 + 设置侧栏 |
| `/studio/works/$workId/versions/new` | 创建版本 | 三步向导；可刷新、可回退、可分片续传 |
| `/studio/works/$workId/versions/$versionId` | 版本详情 | 草稿检查/编辑/协议/发布；已发布只读 |
| `/studio/works/$workId/analytics` | 作品统计 | 保持现有 |
| `/works/$workId` | 公开作品页 | 不发版；只展示固定版本与下载/预览 |

**为什么创建版本用独立路由而不是对话框：**

- 上传可能持续数十秒，刷新/断网/分片续传需要稳定 URL；
- 版本创建包含来源、元数据、协议三个关注点，对话框会变成第二个长页面；
- 版本详情也需要稳定 URL 来承接「草稿 → 发布」的后续动作；列表行不该是状态机。

### 3.2 页面地图

```text
我的工作台
 ├─ 作品卡 ──▶ 作品页
 │              ├─ [编辑作品信息] 对话框
 │              ├─ [创建版本] ──▶ 创建版本向导（3 步）
 │              │                    └─ 创建为草稿 ──▶ 版本详情
 │              └─ 版本列表 ──▶ 版本详情（草稿/已发布）
 └─ [新建作品] 对话框 ──▶ 作品页（空版本）
```

### 3.3 端到端时序

**Web：**

```text
用户 → 工作台：新建作品（标题/简介/标签/封面）
工作台 → API：POST /works
API → 工作台：WorkCard（私有、无版本、kind=pending）
用户 → 作品页：看到作品信息 + 空版本列表
用户 → 创建版本向导：选来源、填版本信息
向导 → API：POST /versions（files/uploadId）
API → 向导：版本 ready + kind/legalDetection
用户 → 版本详情：检查、填写确认理由、发布
版本详情 → API：POST license-confirmation（如需）→ POST publish
API → 版本详情：published + defaultVersionId/latestVersionId
用户 → 作品设置：设为公开（如需要）
```

**MCP（文本作品）：**

```text
Agent → MCP：yaji_create_work(title, summary, tags, cover)
Agent → MCP：yaji_create_version(workId, semver, files, publish=true)
MCP → 业务层：创建 ready 版本 → 发布
MCP → Agent：status=published，defaultVersionId/latestVersionId
Agent → MCP：yaji_set_work_visibility(public)   # 如需公开
```

**MCP（协议冲突）：**

```text
Agent → MCP：yaji_create_version(..., publish=true)
MCP → Agent：status=ready，published=false，blockedReasons=[license_confirmation]
Agent → MCP：yaji_set_version_legal（如需改协议）
Agent → MCP：yaji_confirm_version_license(reason)
Agent → MCP：yaji_publish_version
```

---

## 4. Web 流程

> 以下截图来自交互原型；不是最终视觉稿，用于确认信息架构和状态。

### 4.1 工作台：创建作品只填作品资料

**入口：** `/studio` 右上角「新建作品」。使用对话框，移动端自动全屏。

**字段：**

| 字段 | 必填 | 规则 | 说明 |
|---|---|---|---|
| 作品标题 | ✓ | 1–80 字 | 创建后仍可在作品页修改；不改 slug |
| 作品简介 | — | ≤1000 字 | 属于作品，不产生版本 |
| 标签 | — | ≤5 个，逗号/顿号分隔，自动去重 | 可在作品页继续改 |
| 封面 | — | 内置模板或「标题生成」 | 自定义图片创建后上传；P1 可支持创建时上传 |
| 允许 Fork | — | 默认关闭 | 高级设置；也可之后在作品页改 |

**提交后：**

- 创建私有作品；类型为 `pending`；自动生成 `@owner/slug`；
- 跳转到作品页，显示成功提示与空版本状态；
- **不自动打开创建版本向导**。用户先看到作品资料，再决定何时创建版本。

**文案要点：**

- 标题上方不出现「类型」下拉；说明写「类型会在首个版本上传后自动识别」。
- 对话框底部提示「创建后是私有作品；发布至少一个已发布版本后才可以公开」。
- 主按钮「创建作品」，不是「创建并上传」。

![新建作品对话框](ui-prototypes/work-version-flow/screenshots/create-work-1440.png)

### 4.2 作品页：作品信息在前，版本列表是主内容

**布局（桌面 ≥1024px）：**

```text
┌ 面包屑：我的工作台 / 作品 ─────────────────────────────────────┐
│ ┌ 封面 ┐  标题 + 公开/私有 + 类型        [查看作品] [编辑作品信息] │
│ │      │  @owner/slug · 默认版本 · 最新版本 · 更新时间           │
│ │      │  简介                                                 │
│ │      │  标签 · 创建时间 · 可见性                               │
│ └──────┘                                                       │
├ 下一步提示（按状态出现，见下）───────────────────────────────────┤
│ ┌ 版本 (N)                                      [+ 创建版本] ┐ │
│ │ 全部 / 已发布 / 草稿 / 已撤回                              │ │
│ │ v1.3.0-rc.1  预发布  最新  已发布 ...       [查看] [⋯]      │ │
│ │ v1.2.0       默认安装       已发布 ...       [查看] [⋯]      │ │
│ │ v1.2.2       草稿  需确认协议 ...            [继续发布] [删除]│ │
│ │ v1.1.0       已撤回 ...                       [查看]        │ │
│ └────────────────────────────────────────────────────────────┘ │
└───────────────────────────────────────────────────────────────┘
                                      ┌ 右侧栏 ─────────────────┐
                                      │ 包标识（@owner/slug）      │
                                      │ 发布设置（Fork/下载/安装量）│
                                      │ 协议默认值                 │
                                      │ 生命周期（归档/删除）       │
                                      └──────────────────────────┘
```

**为什么版本列表放主栏、设置放侧栏：**

- 版本是作品页最高频的操作对象；列表需要横向空间展示状态、说明、时间和操作。
- 作品资料是上下文，放在头部；低频设置收进侧栏，避免和版本操作抢视觉。主栏不再重复「关于作品」摘要。
- 移动端按「作品信息 → 下一步提示 → 版本列表 → 设置」单列排列。

**「下一步」提示按状态生成，不做常驻四步条：**

| 状态 | 提示 | 主按钮 |
|---|---|---|
| 无版本 | 「先创建第一个版本」 | 创建版本 |
| 有草稿 | 「有 N 个草稿版本等待发布」 | 继续发布 |
| 有正式版但私有 | 「作品还没有公开」 | 去公开 |
| 公开且无待办 | 不显示 | — |
| 已归档/下架 | 顶部只读/治理提示；隐藏创建/发布入口 | 解档/申诉 |

**版本列表行：**

- 第一行：`semver` + 状态徽标（草稿/已发布/已撤回/已隔离）+ `预发布` / `默认安装` / `最新`。
- 第二行：发版说明，最多两行。
- 第三行：状态时间、文件数/大小、是否公开。
- 操作：草稿 →「继续发布」+「删除」；已发布 →「查看」+「⋯（撤回/修正版/查看公开页）」；已撤回/隔离 →「查看」。
- 筛选：全部 / 已发布 / 草稿 / 已撤回；数量来自服务端列表，不在前端伪造。
- 空状态：插画 + 「还没有版本」+ 说明「上传或 Git 导入后自动识别类型与协议」+「创建第一个版本」。
- 作品卡若显示「N 个草稿待发布」，需要 `WorkCard` 增加 owner-only 的 `draftVersionCount`（P1）；P0 先在作品页 callout 中展示草稿数，卡片不猜测。

![作品页](ui-prototypes/work-version-flow/screenshots/work-1440.png)

**作品资料编辑对话框：**

- 字段：标题、简介、标签、封面。
- 一个 `PATCH` 保存（封面模板）或 `PATCH + 上传封面`（自定义图片）；不产生版本。
- 保存后刷新作品卡与公开页；不改变 `@owner/slug`，不改变历史版本。
- 包名放在「作品设置」的独立卡片；首次发布前可改，发布后只读。

### 4.3 创建版本向导：来源 → 版本信息 → 检查

**入口：** 作品页「创建版本」或空状态「创建第一个版本」。独立路由，刷新不丢失当前步骤（文件已上传到临时会话的，可续传）。

#### 第 1 步：来源与文件

- 两个来源页签：**上传文件** / **从 Git 导入**。
- 上传：
  - 支持单文件、多文件、文件夹、ZIP；拖拽或选择。
  - 选择文件夹时保留相对路径；多文件由服务端确定性打包。
  - 显示文件列表、单个大小、总大小；可移除。
  - 提示「单个版本包 ≤100 MiB；文本作品通常 <1 MiB」。
  - 断网/刷新后显示未完成的分片上传，可续传。
- Git 导入（现有 `POST /api/works/{workId}/git-import` 已有，Web 尚未接通）：
  - Git 地址、ref（分支/tag/commit）、子目录（可选）。
  - 只允许实例配置的受信任主机；提示「只保存子目录快照，不保存 Git 历史」。
- 「下一步」前校验：至少一个文件 / 有效 Git 地址。

#### 第 2 步：版本信息

| 字段 | 必填 | 规则 | 说明 |
|---|---|---|---|
| 版本号 | ✓ | 规范 SemVer；自动建议下一个可用版本 | 默认取 `nextSemver`；可改；不得与现有版本重复 |
| 预发布 | — | 布尔；版本号带后缀时默认勾选 | 预发布不影响默认安装 |
| 发版说明 | — | ≤4000 字 | 推荐填写；草稿可后补；发布后不可改 |
| 预览入口 | — | 可选；服务端分析后回填 | 仅 site/doc 有意义；高级项 |
| 来源 | — | 可选；提供方/URL/ref/commit/path/作者/可见性 | 公开来源默认可见；私有来源仅维护者可见 |
| 协议/版权 | — | 可选；默认自动识别 | 冲突时在创建后进入确认步骤 |

**版本号建议规则（服务端计算，Web 与 MCP 共用）：**

1. 取已发布正式版中最高的 SemVer 为基准；
2. 没有正式版时取已发布版本中最高的；仍没有则取所有版本中最高的；
3. 候选 = 基准 `patch + 1`，清空 `pre`/`build`；
4. 若候选已被占用（草稿也算），继续 `patch + 1`；
5. 完全没有版本时返回 `1.0.0`；
6. 只有预发布且没有正式版时，优先建议同核心版本的正式版（如 `1.3.0-rc.1` → `1.3.0`），被占用再 `patch + 1`。

> API 返回规范 SemVer（不带前导 `v`）；Web 展示时加 `v`。

#### 第 3 步：检查与创建

- 展示：作品、来源、版本号、发版说明、预发布标记。
- 说明服务端将在创建时执行：包结构校验、类型识别、协议检测、确定性 tarball/manifest 生成。
- 两个动作：
  - **保存为草稿**：创建 `ready` 版本，进入版本详情。适合先检查文件/协议，稍后发布。
  - **创建并发布**：创建后立即尝试发布；协议无冲突则直接发布，有冲突则保存草稿并跳到版本详情，提示「确认协议后发布」。
- 失败：停留在当前步骤，保留已选文件和输入；显示服务端错误原因与重试按钮。上传进度区显示阶段（哈希/上传/完成/识别）。
- 成功：跳转版本详情，不跳回作品页；版本详情用状态条明确「草稿」或「已发布」。

![创建版本检查](ui-prototypes/work-version-flow/screenshots/new-version-1440.png)

### 4.4 版本详情：草稿的检查与发布

**路由：** `/studio/works/$workId/versions/$versionId`。

**草稿（`ready`）页面：**

- 顶部：`vX.Y.Z` + 「草稿」+ 阻断原因（如「需确认协议」）；操作「返回作品」「删除草稿」。
- 提示条：「这是草稿，不会出现在公开页面。完成发布检查并发布后，才会进入已发布。」
- **发布检查**卡：
  - 类型已识别（`kindStatus=resolved`）；
  - 包结构与文件校验通过（`formatCheck`）；
  - 协议与版权已确认（`licenseConfirmation` 已有确认记录，或服务端判定无需确认）；
  - 预览入口（若有）。
  - 未通过项显示原因和跳转；全部通过才启用「发布」。
- **协议与版权**卡：
  - 列出自动发现候选/证据/冲突；
  - 作者三选一：使用包内 LICENSE / 使用 NOTICE 声明 / 未声明（保留所有权利）/ 手动选择；
  - 若作者改选了协议/版权，先 `PATCH` 该草稿的 `license`/`copyright`（草稿可改），再调用 [`POST /api/works/{workId}/versions/{versionId}/license-confirmation`](../backend/internal/api/license_confirmation.go) 记录确认；若沿用自动检测结果，可直接确认；
  - 确认时填写「确认理由」（2–500 字）；理由写入审计，不修改包内协议文件；
  - 确认写入本版本快照；发布后不可改；
  - 发布 409 `license_conflict` 或 `legal_confirmation_required` 时滚动到本卡，不静默成功。
- **版本信息**卡：
  - 草稿可编辑：`semver`、`notes`、`previewEntry`、`prerelease`；
  - 保存只更新草稿，不发布；版本号冲突返回 `version_conflict`。
- **文件与摘要**：文件表、`dist_sha256`、`dist_size`、`format`。
- **来源**：提供方、URL（按可见性）、ref/commit/path/作者。
- **验证证据**：记录 harness/任务/结果；记录成功不等于平台验证。
- **主操作**：发布；发布成功后同一页切换为已发布状态，显示固定版本引用与公开页链接。

**已发布（`published`）页面：**

- 只读；显示发布时间、默认/最新标记、`@owner/slug@vX`、`dist_sha256`。
- 操作：撤回（理由）、创建修正版、查看公开页。
- 法务字段不可改；修正走 `reissue`。

**已撤回/隔离：**

- 只读；显示原因/时间；不提供发布；隔离由管理员处置。

![版本草稿详情](ui-prototypes/work-version-flow/screenshots/version-draft-1440.png)

![协议确认需要填写理由](ui-prototypes/work-version-flow/screenshots/version-legal-1440.png)

### 4.5 状态、徽标与文案

| 状态 | 徽标 | 颜色 | 文案 |
|---|---|---|---|
| 作品私有 | 私有 | outline | 「仅自己与获授权 Agent 可见」 |
| 作品公开 | 公开 | solid | 「所有人可见」 |
| 版本草稿 | 草稿 | draft（浅紫） | 「草稿 · 待发布」 |
| 协议待确认 | 需确认协议 | warn | 「确认协议后才能发布」 |
| 已发布正式版 | 已发布 | ok | 「默认安装」如适用 |
| 预发布 | 预发布 | pre（浅橙） | 「不影响默认安装」 |
| 默认安装 | 默认安装 | ok | 「新安装默认使用此版本」 |
| 最新 | 最新 | outline | 「SemVer 最高，可能是预发布」 |
| 已撤回 | 已撤回 | outline | 「固定链接不再可用」 |
| 已隔离 | 已隔离 | danger | 「暂停分发，等待管理员复核」 |
| 无版本 | 尚无版本 | outline | 「创建第一个版本」 |
| 仅预发布 | 仅预发布 | warn | 「没有正式版；需手动选择」 |

### 4.6 响应式、可访问性、国际化

- 1440 / 1024 / 390 / 320 四档；桌面作品页两栏，窄屏单栏；创建版本向导窄屏单列步骤。
- 版本列表行在窄屏改为卡片；操作按钮换行，不用横向滚动。
- 创建作品/编辑资料/删除草稿使用原生 `<dialog>` 或现有 Dialog，焦点陷阱、Esc 关闭、`aria-labelledby`。
- 所有状态不只靠颜色：徽标 + 文本 + `aria`；上传进度 `role=status`。
- 文案全部走 i18n；英文需覆盖新键（作品信息、版本草稿、协议确认、下一步提示、错误）。
- 服务端错误必须显示可执行下一步；不把 409 显示成「成功」。

---

## 5. MCP 交互重设计

> 原则不变：MCP 是 Agent 默认入口，不要求打开 Web；Web 与 MCP 调用同一套 Go 业务动作。

![Web 页面与 MCP 调用对照](ui-prototypes/work-version-flow/screenshots/mcp-drawer-1440.png)

### 5.1 工具面

**作品级（新增/调整）：**

| 工具 | 状态 | 作用 |
|---|---|---|
| `yaji_create_work` | 扩展 | 增加 `cover`；明确「只建作品，不传文件」 |
| `yaji_update_work` | **新增** | 一次更新 `title`/`summary`/`tags`/`cover` |
| `yaji_get_work` | 扩展 | 增加 `includeVersions`；返回 `nextSemver`、`releaseState`；非 owner 只返回已发布版本 |
| `yaji_list_versions` | 扩展 | 返回 `nextSemver` |
| `yaji_set_work_visibility` / `set_work_settings` / `set_work_kind` / `set_work_legal_defaults` / `set_work_tags` | 保留 | 现有细粒度工具；`set_work_tags` 标注为 `update_work` 的窄别名 |
| `yaji_set_work_slug` / `archive` / `unarchive` / `delete` | 保留 | 不变 |

**版本级（新增/调整）：**

| 工具 | 状态 | 作用 |
|---|---|---|
| `yaji_create_version` | 扩展 | 支持 `files` 内联或 `uploadId`；支持 `publish=true` |
| `yaji_update_version` | **新增** | 草稿更新 `semver`/`notes`/`previewEntry`/`prerelease`/协议/来源 |
| `yaji_delete_version` | **新增** | 仅删除 `ready` 草稿；已发布返回 409 |
| `yaji_publish_version` | 保留 | 发布草稿；返回 default/latest |
| `yaji_set_version_legal` / `set_version_prerelease` | 保留 | 现有细粒度工具；`update_version` 可覆盖同类字段 |
| `yaji_confirm_version_license` | **新增** | 记录作者对协议冲突/低置信度检测的确认与理由（2–500 字）；与 `set_version_legal` 分工：后者改协议/版权，前者记录确认 |
| `yaji_withdraw_version` / `reissue` / `record_version_evidence` / `import_git_version` | 保留 | 不变 |
| `yaji_create_upload` / `upload_part` / `issue_upload_grant` / `complete_upload` / `get_upload_status` | 保留 | 大包/二进制仍走此路径 |

### 5.2 三条目标路径

#### 路径 A：文本作品，一次调用创建并发布（推荐）

```text
1. yaji_create_work(title, summary, tags, cover?)
2. yaji_create_version(workId, semver, notes, files=[...], publish=true)
3. yaji_set_work_visibility(workId, "public")        # 需要公开时
```

`files` 元素：

```json
{
  "path": "SKILL.md",
  "content": "# 周报速写\n…",
  "encoding": "utf8"
}
```

二进制：

```json
{"path": "assets/cover.png", "content": "iVBORw0KGgo…", "encoding": "base64"}
```

约束建议：

- `files` 与 `uploadId` 二选一；同时给/都不给返回 `invalid_params`。
- 总解码大小 ≤ **4 MiB**，文件数 ≤ 100，单文件 ≤ 4 MiB；路径必须相对、`/` 分隔、不含 `..`、不以 `/` 开头、不重复。
- 超过上限：返回 `files_too_large`，`nextSteps` 指向 `yaji_create_upload` + `uploadId`；不得静默截断。
- `utf8` 默认；`base64` 用于二进制。服务端按路径扩展名/魔数识别内容类型。
- 服务端用同一套 `artifacts.Analyze`/`versionpipe` 流程，保证与 Web 上传结果一致。

`publish=true` 语义：

- 先创建 `ready` 版本，再尝试发布；两步都在同一次工具调用里完成，但仍遵守「草稿 → 发布」的业务规则。
- 协议无冲突：返回 `status="published"`，包含 `defaultVersionId`/`latestVersionId`。
- 协议冲突/需确认：**不报工具错误**；返回 `status="ready"`、`published=false`、`blockedReasons=["license_confirmation"]`、`legal`、`versionId`，`nextSteps` 指向 `yaji_confirm_version_license`（必要时先 `yaji_set_version_legal`）+ `yaji_publish_version`。这样 Agent 能区分「失败」与「差一步确认」。
- 上传/格式/类型错误：返回 `isError=true`，不创建版本；`nextSteps` 给修正建议。

#### 路径 B：二进制/大包

```text
yaji_create_work
→ yaji_create_upload(transferMode="put_grant" 或旧传输)
→ yaji_issue_upload_grant / PUT / yaji_complete_upload
→ yaji_create_version(workId, semver, uploadId, publish=true)
→ yaji_publish_version（若 publish=true 因协议冲突未发布）
```

与现状相同，但 `create_version` 支持 `publish=true`，减少一次调用；`nextSteps` 根据 `uploadId` 模式给出精确顺序。

#### 路径 C：先草稿、后发布（审阅/协作）

```text
yaji_create_version(workId, semver, files, publish=false)
→ yaji_get_work(workId, includeVersions=true)   # 查看草稿与阻断项
→ yaji_update_version(workId, versionId, notes=..., semver=...)
→ yaji_set_version_legal(...)                                # 仅当改选协议/版权
→ yaji_confirm_version_license(workId, versionId, reason)   # 有冲突/低置信度时
→ yaji_publish_version(workId, versionId)
```

### 5.3 `yaji_update_work`

```json
{
  "name": "yaji_update_work",
  "description": "更新作品资料（标题/简介/标签/封面），不产生新版本。作品设置、可见性、类型修正仍用各自工具。",
  "inputSchema": {
    "type": "object",
    "properties": {
      "workId": {"type": "string"},
      "title": {"type": "string", "minLength": 1, "maxLength": 80},
      "summary": {"type": "string", "maxLength": 1000},
      "tags": {"type": "array", "items": {"type": "string"}, "maxItems": 5},
      "cover": {"type": "string", "description": "内置模板 key、title；自定义图片走 Web"},
      "idempotency_key": {"type": "string"}
    },
    "required": ["workId"]
  }
}
```

- 服务端映射到同一个 `PATCH /api/works/{workId}`；只提交显式给出的字段。
- 返回 WorkCard + `nextSteps: ["用 yaji_get_work 复核"]`。
- 不接受 `visibility`/`settings`/`kind`：这些有审批、确认、审计语义，继续走各自工具，避免一个大工具语义混杂。

### 5.4 `yaji_create_version` 扩展

```json
{
  "name": "yaji_create_version",
  "description": "创建版本草稿。files 与 uploadId 二选一：文本/小文件用 files 内联（≤4 MiB），大包先走 create_upload 再传 uploadId。publish=true 时创建后尝试发布；协议冲突会返回 ready + blockedReasons，不会假成功。",
  "inputSchema": {
    "type": "object",
    "properties": {
      "workId": {"type": "string"},
      "semver": {"type": "string"},
      "notes": {"type": "string"},
      "uploadId": {"type": "string"},
      "files": {
        "type": "array",
        "maxItems": 100,
        "items": {
          "type": "object",
          "properties": {
            "path": {"type": "string"},
            "content": {"type": "string"},
            "encoding": {"type": "string", "enum": ["utf8", "base64"]}
          },
          "required": ["path", "content"]
        }
      },
      "publish": {"type": "boolean", "default": false},
      "prerelease": {"type": "boolean"},
      "previewEntry": {"type": "string"},
      "license": {"type": "object"},
      "copyright": {"type": "object"},
      "sourceProvider": {"type": "string"},
      "sourceUrl": {"type": "string"},
      "sourceRef": {"type": "string"},
      "sourceCommit": {"type": "string"},
      "sourcePath": {"type": "string"},
      "sourceAuthor": {"type": "string"},
      "sourceVisibility": {"type": "string", "enum": ["public", "private"]},
      "sourceRetrievedAt": {"type": "string"},
      "requirements": {"type": "array"},
      "dependencies": {"type": "array"},
      "taskSpec": {"type": "object"},
      "idempotency_key": {"type": "string"}
    },
    "required": ["workId", "semver"]
  }
}
```

> `files` 与 `uploadId` 的互斥在服务端校验；schema 无法表达 `oneOf` 的复杂约束时，用描述 + 400 `invalid_params` 兜底。

### 5.5 响应约定

所有写工具继续返回：

```json
{
  "object": { "...": "..." },
  "objectId": "ver_…",
  "status": "ready|published|private|ok|deleted",
  "nextSteps": ["..."],
  "operationId": "op_…",
  "links": {
    "studio": "https://…/studio/works/wk_…/versions/ver_…",
    "public": "https://…/works/wk_…?version=ver_…"
  }
}
```

新增建议：

- `links` 为可选；只返回当前实例 origin 的 Web 链接，方便 Agent 向人类交接。MCP 结果不得包含票据/令牌。
- `releaseState`（`yaji_get_work`）：

```json
{
  "hasVersions": true,
  "hasPublished": true,
  "hasDraft": true,
  "isPublic": false,
  "suggestedSemver": "1.2.3",
  "missingWorkInfo": [],
  "nextActions": [
    {"action": "publish_version", "versionId": "ver_…", "blockedBy": ["license_confirmation"]}
  ]
}
```

- `nextSteps` 从「静态字符串」改为按 `status` 和作品状态选择；至少覆盖：
  - `create_work` 无版本 → `create_version(files, publish=true)` 或上传路径；
  - `create_version` 草稿 → `publish_version` / `set_version_legal`；
  - `publish_version` 成功 → `set_work_visibility`（如需公开）；
  - `update_work` → `get_work` 复核；
  - 归档/下架 → 明确不能发版，给解档/申诉路径。

### 5.6 错误与幂等

| 场景 | 错误码/状态 | `nextSteps` |
|---|---|---|
| `files` + `uploadId` 同时给 | `invalid_params` | 二选一；文本用 files，大包用 uploadId |
| 内联文件超限 | `files_too_large` | 用 `yaji_create_upload`；不要截断 |
| 路径穿越/重复路径 | `invalid_files` | 修正 path；见 details |
| SemVer 已存在 | `version_conflict` | 用 `nextSemver` 或新版本号 |
| 协议需确认 | 成功但 `status=ready`、`blockedReasons` | `confirm_version_license`（必要时先 `set_version_legal`）→ `publish_version` |
| 协议冲突/低置信度发布 | `license_conflict` / `legal_confirmation_required` | `confirm_version_license` 带 2–500 字理由后重试发布 |
| 作品归档/下架 | `work_archived`/`work_taken_down` | 解档/申诉；不能发布 |
| 上传未完成 | `upload_incomplete` | 查状态补齐分片 |
| 幂等重试 | `idempotency_conflict` | 保持参数/key 重放，或换 key |

`create_version(files, publish=true)` 的幂等键覆盖「创建 + 尝试发布」；如果返回 `ready` 因协议冲突，重试同一个 key 应重放同一个草稿结果，而不是再建一个版本。

### 5.7 Web 与 MCP 的交接

- 写工具结果可选返回 `links.studio` / `links.public`（当前实例 origin，不含票据），Agent 完成任务后可直接把「到这里检查」交给人类；Web 不需要因此新增 Agent 专用入口。
- Web 版本详情与作品页显示可复制的 `@owner/slug@vX`、`dist_sha256` 和固定版本链接；Agent 用 `yaji_resolve_package`/`yaji_get_work` 复核，不以 Web 页面作为流程前置。
- Agent 指南（`llms.txt`、agent-kit README）把「文本作品 3 步」放在最前；把 `create_upload → grant → PUT → complete` 明确标为「大包/二进制」路径，避免模型默认走重流程。
- 不在 Web 里生成 Agent 专用令牌；不要求 Agent 打开 Web；MCP 结果不返回上传/下载凭据以外的敏感信息。

### 5.8 兼容策略

- **新增** `yaji_update_work`、`yaji_update_version`、`yaji_delete_version`；旧工具名全部保留，描述标注「新代码优先用 …」。
- `yaji_create_version` 的 `files`/`publish` 是**可选字段**，旧客户端只传 `uploadId` 仍可用；`versionOutput` 只增不减。
- `yaji_get_work` 的 `includeVersions` 默认 `false`，避免旧客户端响应变大；Agent 指南默认建议 `true`。
- 工具名/scope 已 GA 冻结；本批不删除旧工具，下一大版本再收敛。文档在 `llms.txt` 与 agent-kit README 中给出新默认路径，旧路径标注「大包/兼容」。

---

## 6. HTTP API 变更

### 6.1 变更表（全部为加法）

| 方法 | 路径 | 变更 | 兼容性 |
|---|---|---|---|
| `POST` | `/api/works` | 接受 `cover`（内置模板/title）；其余不变 | 旧请求不传即默认封面 |
| `PATCH` | `/api/works/{workId}` | 接受 `title`（1–80）、`cover`（内置模板/title）；`summary`/`tags` 已有 | 旧请求不受影响；`visibility` 仍单独提交 |
| `GET` | `/api/works/{workId}/versions` | 响应增加 `nextSemver`（规范 SemVer；仅 owner） | 加法；旧客户端忽略 |
| `PATCH` | `/api/works/{workId}/versions/{versionId}` | 草稿（`ready`）允许 `semver`/`notes`/`previewEntry`；发布后仍只允许 `prerelease` | 旧请求不受影响；新增字段严格校验 |
| `DELETE` | `/api/works/{workId}/versions/{versionId}` | **新增**：删除 `ready` 草稿；已发布 409 | 新端点；不影响旧客户端 |
| `POST` | `/api/works/{workId}/versions/{versionId}/license-confirmation` | **当前工作区已加入**：`{reason}` 2–500 字；记录作者确认；幂等重放；无冲突返回 `no_license_conflict` | 新端点；旧客户端可忽略 |
| `POST` | `/api/works/{workId}/versions` | 无变化（`artifact`/`uploadId` 二选一） | 不变 |
| `POST` | `/api/works/{workId}/versions/{versionId}/publish` | 无变化 | 不变 |

### 6.2 `PATCH /api/works/{workId}` 的字段边界

当前 allowlist：

```go
// works_handlers.go:443
"visibility", "issuesVisibility", "confirm", "summary", "tags",
"allowFork", "allowDownload", "showInstallCount", "issuesEnabled",
"kind", "docSubtype", "slug", "legalDefaults"
```

新增：`title`、`cover`。

- `title`：1–80 字；不修改 `slug`；`revision++`、`updated_at`；审计 `work.update` 记录字段。
- `cover`：复用 `validCoverKey`（[`cover.go:28`](../backend/internal/api/cover.go#L28)）；不接受 `upload:`，自定义图仍走 `POST /cover`。
- 两者可与 `summary`/`tags` 同批提交；`visibility` 仍不能与其它字段同批（现有语义：公开可能触发审批，保持独立）。
- 返回 WorkCard；不得返回 202 之外的假成功。

### 6.3 草稿版本编辑

`PATCH /api/works/{workId}/versions/{versionId}` 新增字段仅在 `status=ready` 时允许：

| 字段 | 校验 | 副作用 |
|---|---|---|
| `semver` | `semver.Normalize`；同作品唯一（排除自身） | 重生成 manifest（不重建 tarball）；审计 |
| `notes` | ≤4000 字 | 更新 `notes`；审计 |
| `previewEntry` | 相对路径；服务端分析/路径校验 | 更新 `preview_entry`；审计 |

- 已发布/撤回/隔离：返回 `409 work_published_immutable`（现有规则）。
- `prerelease`/`license`/`copyright`/来源字段继续按现有规则；`semver` 变更后需同步重算 `prerelease`？不自动改，作者显式控制；若 semver 带后缀而 `prerelease=false`，提示但不强制（与现有 `parsePrereleaseFlag` 语义一致）。
- 建议在事务内锁作品行，避免同作品并发改同一 semver 触发唯一冲突。

### 6.4 删除草稿

`DELETE /api/works/{workId}/versions/{versionId}`：

- 仅 `status=ready`；已发布/撤回/隔离 → 409 `version_not_draft`。
- 删除版本行 + 文件/manifest 引用（按现有 blob 引用清理）；写审计 `version.delete_draft`。
- 幂等：重复删除返回 404/已删除状态；MCP 用幂等键时按首次结果重放。
- 不删作品、不改默认/最新指针（草稿本来不参与）。

### 6.5 `nextSemver`

在 `GET /api/works/{workId}/versions` 响应中增加：

```json
{
  "items": [ ... ],
  "nextSemver": "1.2.3"
}
```

- 算法见 §4.3；服务端实现于 `internal/semver` 或 API helper，Web 与 MCP 只读，不各自算。
- 返回规范 SemVer（无 `v`）；空作品返回 `1.0.0`。
- **仅作品 owner 返回**；非 owner 省略该字段或返回 `null`，避免通过「被草稿占用的版本号」推断未公开版本。MCP `yaji_get_work(includeVersions=true)` 同样遵守可见性：owner 含草稿，非 owner 只含已发布版本。
- 不改变 `items` 排序（SemVer 倒序）。

### 6.6 响应示例：创建作品

```json
{
  "id": "wk_…",
  "title": "潮汐时钟",
  "summary": "把潮汐数据做成可分享的静态页面。",
  "tags": ["可视化", "时间"],
  "cover": "tide",
  "visibility": "private",
  "kind": null,
  "kindStatus": "pending",
  "packageName": "@linjian/tide-clock",
  "defaultVersionId": null,
  "latestVersion": null,
  "capabilities": {"canEdit": true, "canPublish": true}
}
```

---

## 7. 数据、迁移与兼容

### 7.1 数据

- **无新表、无新列**（本稿范围）；`0021_version_draft_editable.sql` 只替换 `work_versions` 不可变触发器，允许 ready→ready 修改 `semver/notes/preview_entry/yaji_manifest`，不改变发布后不可变规则。`works` 已有 `title`/`summary`/`tags`/`cover`；`work_versions` 已有 `semver`/`notes`/`preview_entry`/`status`。
- `nextSemver` 是派生值，不落库。
- 草稿删除使用现有 blob 引用/清理；不引入软删除。
- `licenseConfirmationRequired` 若已在同批迁移中落地，直接使用；否则以 `legalDetection` + `licenseSource` 计算，不改表。

### 7.2 迁移

- 新增 `0021_version_draft_editable.sql`：只替换 `yaji_work_versions_immutable()` 触发器；无表/列变更。`migration_head`/`migrations.golden` 更新到 21。
- 旧作品打开新作品页：有版本直接显示列表；无版本显示空状态；无数据回填。
- 旧链接 `/studio/works/$workId` 保留；新路由只增不减。
- 旧 `/api` 客户端不传新字段不受影响；新字段严格校验只影响显式发送者。

### 7.3 兼容与回滚

- API 加法；MCP 新工具/可选字段；Web 路由新增。
- 若需要灰度，可用客户端构建开关 `studio_flow_v2` 控制工作台页面，但**不保留两套业务逻辑**；服务端仍只有一套动作。灰度只影响 UI 入口，不影响 API/MCP。
- 回滚 UI 不影响已创建的草稿/版本数据；旧页面仍能读取同一模型。

---

## 8. 权限、安全与治理

| 主题 | 规则 |
|---|---|
| 作品资料编辑 | 仅 owner + `yaji:publish`；归档/下架后 409；管理员不能改作者资料 |
| 版本创建 | 仅 owner；归档/下架 409；非 owner 403 |
| 草稿删除 | 仅 owner；仅 `ready`；审计 |
| 公开 | 作品级；至少一个已发布版本；manual 实例首次公开仍走审批 |
| 协议确认 | 作者选择为最终；冲突不静默发布；`license-confirmation` 记录 2–500 字理由并写审计 |
| 内联文件 | 路径穿越/绝对路径/重复路径拒绝；大小/数量上限；不执行内容；不渲染 HTML |
| 封面 | 现有 5 MiB、JPEG/PNG/GIF、单边 128–4096 限制；不复用为版本内容 |
| 密钥 | 文档/工具描述提示不要把 Bearer、Cookie、票据、模型密钥写入文件；服务端不扫描作者私密内容 |
| 归档/下架 | 作品页隐藏发版入口；MCP 返回明确 409；不通过「换工具」绕过 |
| 审计 | `work.update`（含 title/cover）、`version.update_draft`、`version.delete_draft`、`version.create`、`version.publish`、`version.confirm_license` 均记录 actor/目标/字段/理由/结果 |

---

## 9. 验收标准

### 9.1 Web

| # | 场景 | 期望 |
|---|---|---|
| W1 | 新建作品只填标题/简介/标签/封面 | 创建私有作品；跳作品页；无版本；类型 pending；`@owner/slug` 已生成 |
| W2 | 作品页空状态 | 显示作品信息 + 「还没有版本」+ 创建版本；不显示上传表单 |
| W3 | 创建第一个版本（3 文件） | 向导三步可回退；创建后进入版本详情；草稿状态；文件/摘要正确 |
| W4 | 草稿有协议冲突 | 发布检查显示阻断；发布按钮禁用；填写确认理由后调用 `license-confirmation`，启用发布；发布后状态变已发布 |
| W5 | 版本号写错 | 草稿详情可改 semver/notes；保存后列表/详情更新；重复 semver 报 `version_conflict` |
| W6 | 删除草稿 | 二次确认；删除后列表消失；不影响已发布版本/默认指针 |
| W7 | 编辑作品资料 | 标题/简介/标签/封面保存；不产生版本；公开页同步；slug 不变 |
| W8 | 公开作品 | 私有 + 已发布 → 设为公开成功；public 页显示默认版本；预发布不改变默认 |
| W9 | 归档/下架 | 作品页只读；创建/发布入口隐藏；API 409 与文案一致 |
| W10 | 响应式/主题/i18n | 1440/1024/390/320；明暗；中英；无横向滚动；键盘可达 |

### 9.2 MCP

| # | 场景 | 期望 |
|---|---|---|
| M1 | 文本作品 3 次调用 | `create_work` → `create_version(files, publish=true)` → `set_work_visibility`；返回 published/default/latest；`get_work` 可见 |
| M2 | 二进制作品 | `create_upload` → 授权/PUT → `complete_upload` → `create_version(uploadId, publish=true)`；字节/摘要一致 |
| M3 | 协议冲突 | `create_version(publish=true)` 返回 `status=ready`、`published=false`、`blockedReasons`；`confirm_version_license`（必要时先 `set_version_legal`）+ `publish` 成功 |
| M4 | 更新作品资料 | `update_work(title/summary/tags/cover)`；`get_work` 反映；无新版本 |
| M5 | 草稿编辑/删除 | `update_version` 改 semver/notes；`delete_version` 删除草稿；已发布拒绝 |
| M6 | 幂等/续办 | 同一个 key 重试返回同一版本；断线用 `get_operation` 或原 key |
| M7 | 错误 | 路径穿越/超限/重复 semver/归档分别返回约定错误 + nextSteps；不假成功 |
| M8 | 旧客户端 | 只传 `uploadId` 的旧调用不变；`includeVersions` 缺省不改变响应 |

### 9.3 契约与门禁

- 更新 `contracttest/testdata/api_routes.golden`、`mcp_tools.golden`、`mcp_schemas.golden`（新增工具/字段；无迁移时不改 migration goldens）。
- `make verify` 通过：gofmt/vet/build/Go 测试/架构守卫/Web typecheck/test/build。
- 新增 Web 测试：创建作品字段、版本列表筛选/状态、向导步骤、版本详情发布阻断、编辑草稿、删除草稿。
- 新增 Go 测试：title/cover PATCH、nextSemver 算法、草稿 PATCH 唯一性/manifest 重生成、删除草稿、MCP files/publish 组合、协议冲突不假成功。
- 文档：`api-contract.md`、`web-layout.md`、`llms.txt`、agent-kit README、MCP 工具描述同步。
- 不使用旧截图/旧 PASS 冒充新验证。

---

## 10. 实施拆分

### P0：作品/版本分层闭环（建议本批）

**后端**

1. `0021` 触发器迁移：允许 ready 草稿修改 `semver/notes/previewEntry/manifest`。
2. `POST /api/works` 接受 `cover`；`PATCH /api/works` 接受 `title`/`cover`。
3. `GET /versions` 返回 `nextSemver`；实现算法与单测。
4. `PATCH /versions` 草稿支持 `semver`/`notes`/`previewEntry`；重生成 manifest；唯一性测试。
5. `DELETE /versions` 删除草稿；审计/清理。
6. MCP：`yaji_update_work`；`yaji_create_version` 的 `files`/`publish`；`yaji_get_work` 的 `includeVersions`；`yaji_update_version`；`yaji_confirm_version_license`；`yaji_delete_version`；`nextSteps` 状态化。
7. 契约 goldens/测试/文档。

**Web**

1. 拆分路由：`/studio/works/$workId`（作品页）、`/versions/new`、`/versions/$versionId`。
2. 新建作品对话框：标题/简介/标签/封面/高级设置。
3. 作品页：作品信息头部 + 下一步提示 + 版本列表 + 设置侧栏；移除上传表单。
4. 创建版本向导：来源（上传；Git 导入可先隐藏/占位）→ 版本信息（nextSemver）→ 检查（草稿/发布）。
5. 版本详情：发布检查、协议确认（含 2–500 字理由）、发布、草稿编辑/删除、已发布只读。
6. i18n、响应式、可访问性、测试。

**验收：** §9.1 W1–W8、§9.2 M1–M5。

### P1：体验补齐（已落地）

- [x] Git 导入 Web 表单（创建版本向导上传/Git 双来源，导入后可保存或发布）。
- [x] 创建作品时自定义封面上传（创建成功后上传，失败可在作品信息中重试）。
- [x] 版本列表搜索、草稿数徽标、作品卡「有草稿」（`draftVersionCount` owner-only）。
- [x] 上传会话续传 UI（`listStoredUploads` 展示未完成会话；同文件重新选择自动续传）。
- [x] MCP `links.studio`/`links.public`；`yaji_update_work` 支持 `allowFork`/`allowDownload`。
- [ ] 发版漏斗统计前置埋点（按需再做，不阻塞本批）。

### P2：收敛与运营（已落地）

- [x] 旧 MCP 窄工具（`yaji_set_work_tags` / `yaji_set_version_legal` / `yaji_set_version_prerelease`）在发现结果标注 `deprecated` 与 `replacedBy`，仍兼容可用；下一大版本再移除。
- [x] 发版漏斗聚合：后台总览展示近 30 天「创建作品 → 有版本 → 已发布 → 公开」，只返回聚合计数。
- [x] Studio 版本详情增加执行证据列表与已发布版本的运行预览。

**粗略工作量（1 人）：** P0 后端 2–3 天、Web 4–5 天、测试/文档 1–2 天；P1 2–3 天。实际以现有未提交改动（license confirmation）合并后的基线为准。

---

## 11. 风险与取舍

| 风险 | 影响 | 缓解 |
|---|---|---|
| 页面重排导致旧路径/测试失效 | 中 | 保留 `/studio/works/$workId`；路由级测试；灰度 UI 开关 |
| 创建版本向导状态丢失 | 中 | 独立路由 + localStorage 上传会话 + 续传；提交前校验 |
| 草稿 semver 编辑与 manifest/唯一性冲突 | 中 | 事务 + 唯一约束 + 重生成 manifest（不重建 tarball）+ 单测 |
| MCP `files` 让模型上下文膨胀 | 中 | 4 MiB 上限；文档默认文本用 files、大包用 upload；超限明确报错 |
| 协议冲突被误判为成功 | 高 | `status=ready` + `published=false` + `blockedReasons`；Web 禁用发布；契约测试 |
| 旧 MCP 客户端不兼容 | 低 | 新字段可选、旧工具保留；goldens 只增 |
| 作品资料与 slug 混淆 | 低 | 编辑标题不改 slug；包名卡片单独说明「首次发布后锁定」 |
| 版本列表信息密度过高 | 低 | 状态徽标 + 两行说明 + 筛选；窄屏卡片 |

**关键取舍：**

- 选择「独立版本详情页」而不是「列表行内展开」：多一个路由，但换来清晰的状态机、可刷新、可分享、可测试。
- 选择「创建版本向导 + 草稿」而不是「一次上传即发布」：多一步，但避免假成功，符合版本不可变/协议确认的现有约束。
- 选择「作品资料 = 标题/简介/标签/封面」而不是把所有设置塞进创建对话框：创建轻，设置后置；避免新用户被十几个开关挡住。
- 选择「MCP 新增高层工具但保留旧工具」：短期工具表更大，但 GA 兼容；下一版再收敛。

---

## 12. 待确认决策

| # | 决策 | 建议 | 备选 |
|---|---|---|---|
| D1 | 创建作品用对话框还是独立页 | 对话框（字段少、移动端全屏） | `/studio/new` 独立页 |
| D2 | 创建版本用独立路由还是对话框 | 独立路由（上传/刷新/续传/深链） | 大对话框 |
| D3 | 发版说明是否必填 | 草稿可空；发布时软提示，不硬阻断 | 发布必填 |
| D4 | 草稿是否允许删除 | 允许（仅 `ready`，审计） | 只允许撤回/重建 |
| D5 | MCP 内联文件上限 | 4 MiB / 100 文件 | 1 MiB 更保守 / 8 MiB 更宽松 |
| D6 | 旧 MCP 工具是否本批删除 | 不删；标注 deprecated，下一大版本收敛 | 本批直接删（破坏 GA 契约） |
| D7 | 创建时自定义封面 | P1 支持；P0 只模板 | P0 就支持（需先建作品再上传） |
| D8 | Web Git 导入 | P1 接通；P0 可先隐藏 | P0 就接通 |

> 建议先按 D1/D2/D3/D4 的推荐值冻结，再进入实现；D5/D6 可在实现前由平台负责人确认。

---

## 13. 附录

### A. 原型与截图

- 原型入口：[`index.html`](ui-prototypes/work-version-flow/index.html)
- 直达路由：`#studio`、`#work`、`#new`、`#new-2`、`#new-3`、`#version`、`#version-published`、`#create`、`#mcp`
- `?clean=1` 隐藏左下角原型说明，便于截图。
- 截图：[`screenshots/`](ui-prototypes/work-version-flow/screenshots)

### B. MCP 调用示例（文本作品）

```json
{
  "tool": "yaji_create_work",
  "arguments": {
    "title": "周报速写",
    "summary": "把散落的日报整理成结构化周报。",
    "tags": ["效率工具", "周报"],
    "cover": "notes",
    "idempotency_key": "create-weekly-20261206"
  }
}
```

```json
{
  "tool": "yaji_create_version",
  "arguments": {
    "workId": "wk_weekly_notes",
    "semver": "1.2.2",
    "notes": "支持自定义周报模板，修复合并顺序。",
    "files": [
      {"path": "SKILL.md", "content": "# 周报速写\n…"},
      {"path": "weekly.py", "content": "def build_week(entries): …"},
      {"path": "templates/default.md", "content": "## 本周完成\n…"}
    ],
    "publish": true,
    "idempotency_key": "weekly-1.2.2-20261206"
  }
}
```

```json
{
  "tool": "yaji_set_work_visibility",
  "arguments": {
    "workId": "wk_weekly_notes",
    "visibility": "public",
    "idempotency_key": "public-weekly-20261206"
  }
}
```

### C. 文案清单（新增/修改）

| key 语义 | 中文 | 备注 |
|---|---|---|
| 新建作品说明 | 先建立作品与它的资料，再进入作品创建版本。类型会在首个版本上传后自动识别。 | 创建对话框 |
| 作品页空版本 | 还没有版本 | 空状态标题 |
| 空版本说明 | 作品信息可以先建好。上传文件或从 Git 导入后，服务端会识别类型与协议，并保存为第一个版本。 | 空状态 |
| 下一步（草稿） | 有 {count} 个草稿版本等待发布 | callout |
| 版本号建议 | 建议 v{semver}（基于最新正式版补丁号，跳过已占用版本） | 向导 |
| 草稿提示 | 这是草稿，不会出现在公开页面。完成发布检查并发布后，才会进入已发布。 | 版本详情 |
| 协议冲突 | 包内 LICENSE 与声明不一致；以你的选择为准。 | 协议卡 |
| 发布成功 | 已发布 {semver}；默认版本已更新。 | 成功提示 |
| 删除草稿确认 | 删除后不可恢复；不会影响已发布版本。 | 二次确认 |
| MCP 说明 | 文本/小文件可直接内联；大包走 uploadId；协议冲突返回草稿，不假成功。 | llms.txt/工具描述 |

### D. 受影响文件（预估）

| 层 | 文件 |
|---|---|
| Web 路由 | `web/src/main.tsx` |
| Web 页面 | `web/src/features/studio.tsx`（拆分）、新增 `studio-work.tsx`/`studio-version-new.tsx`/`studio-version-detail.tsx` |
| Web API/类型 | `web/src/lib/api.ts`、`web/src/lib/api-types.ts`、`web/src/lib/api-mapping.ts`、`web/src/lib/i18n-messages.ts` |
| 后端 | `backend/internal/api/works_handlers.go`、`works_service.go`、`mcp_backend.go`、`mcp_p1_tools.go`、`server.go`、`contracttest` goldens |
| MCP 文档 | `web/public/llms.txt`、`web/public/agent-kit/README.md` |
| 契约文档 | `docs/api-contract.md`、`docs/web-layout.md`、本文件 |

---

**结论：** 这次重设计不改变「作品/版本」的领域模型，而是把交互和工具面重新对齐到模型：作品先建立、资料可编辑；版本后创建、草稿可检查；发布是一个显式动作；MCP 为常见文本作品提供一次调用的高层路径，同时保留大包上传的底层能力。建议按 §10 的 P0 先落地闭环，再用真实发版数据决定 P1/P2 的收敛范围。
