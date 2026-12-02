# 雅集 · 作品发布与治理模型重构方案（GitHub 仓库模式）

**状态：** 设计稿 v1.5，24 项决策已确认，设计冻结，尚未实施。**日期：** 2026-12-01。**范围：** 作品发布、可见性、归档、下架、收藏、Issues、运营统计、制品传输、包标识、作品类型、版权协议、用词约定、产品边界、存储镜像与原型阶段策略，以及对应的数据/API/MCP/Web 变更；不改动现有业务代码。

> 本文把「作品」当作 GitHub 的仓库（repository），把「版本」当作发行版（release），把「反馈」当作 Issues，把「举报」当作独立的治理通道。目标不是复制 GitHub 的全部能力，而是借用它已经被验证的默认规则：**公开/私有由所有者选择、发布默认放行、平台只做必要检测、事后治理、归档只读、管理员可强制干预但必须可审计。**

## 文档导航

| 章节 | 内容 | 建议读者 |
|---|---|---|
| §0–§2 | 结论、目标、现状与差距 | 产品、评审 |
| §3 | 作品/版本/发布/归档/下架/Issues/统计/权限模型 | 产品、研发 |
| §4 | 数据模型、枚举、JSON 形状、迁移顺序 | 后端、DBA |
| §5 | HTTP/MCP 契约、错误码、上传、权限 | 后端、Agent 接入 |
| §6 | Web 路由、页面状态、文案 | 前端、设计 |
| §7 | 迁移、回填、清理 | 后端、运维 |
| §8 | 分期、验收、实施检查表 | 项目经理、研发 |
| §9 | 风险、限制与取舍 | 全员 |
| §10–§11 | 决策记录、受影响文件、测试变更 | 全员 |

> **落地入口：** 先读 §0，再读 §3 与 §10；拆任务时读 §4、§5、§8.5。本文是设计冻结稿，不包含实现代码。

---

## 0. 一页结论

1. **首次公开不再需要管理员审批。** 可见性切换即时生效；平台只做结构完整性与安全硬检测，默认放行，事后治理。保留实例级 `manual` 审核模式作为可选配置，默认关闭。
2. **作品状态拆成三条正交的轴：** `visibility`（私有/公开）、`lifecycle`（活跃/归档）、`moderation`（正常/下架）。三者互不覆盖，避免一个 `status` 字段把「作者选择」「作者冻结」「平台处置」混在一起。
3. **作品级下架是一等能力。** 管理员可直接下架整个作品，无需第二人审批；下架立即停止公开访问、预览、下载、Fork 和新互动，保留数据与审计，通知所有者并允许申诉；恢复后回到下架前的可见性/归档状态。
4. **归档改为 GitHub 式只读。** 归档作品保留原有可见性，对外显示「已归档」标记，仍可浏览、预览、下载、点赞、收藏、Fork（若允许）、阅读既有 Issues；但所有作品写操作（发版、改资料、改设置、建 Issue/评论、归档/转私）都停止，所有者可解档或删除。
5. **不设人工推荐版本，默认版本自动取最新正式版。** 发布正式版后自动成为默认版本；预发布不参与默认。最新版本是预发布时，详情默认给最新正式版，预发布必须手动选择并二次确认；只有预发布时默认留空，但作品**仍进入发现流**并带「仅预发布」徽标。
6. **收藏只收藏作品。** 去掉 `bookmarks.version_id`；收藏跟随作品，不因默认版本自动切换、单版撤回或新版本发布而失效。固定版本链接/下载仍锁定版本，二者语义分开。
7. **Feedback 拆成 Issues 与举报两条通道。** Issues 对齐 GitHub：作品级、编号、可公开或仅参与者可见、可关闭/重开/锁定/标签/指派；举报始终私密，只进管理员治理队列。所有者对自己的作品 Issues 有完整管理权。
8. **统计以创作者运营为目标。** 记录浏览、预览、安装（成功获取固定版本包）、Fork、Issue 等事件；同一访客按天去重，服务端采集，不信任前端计数；浏览量默认仅所有者可见，安装量可公开展示；不存原始 IP。
9. **权限原则：** 所有者对自己的作品有完整控制权；管理员拥有强制处置权，但正常不干预所有权、不浏览私有内容；管理员的高风险动作必须留理由、留审计、可申诉。
10. **类型自动识别，不强制用户选择。** 创建只需标题/上传；类型由清单和文件特征判定；多文档包归 `doc/collection`，无明确语义的混合包归 `bundle`；歧义只问一个最小问题。
11. **版权与协议是版本快照。** 作品只存默认值；默认「未声明（保留所有权利）」；自动发现 `LICENSE`/`NOTICE`/清单/SPDX 头，冲突时由作者手动选择并以选择为准；原始协议文件保留。
12. **用词分层。** 对用户叫「作品」，对 Agent 叫「包」，对存储/下载叫「版本制品」；「制品」不作为产品主名词。
13. **包管理内核，双入口。** MCP 是 Agent 的默认入口，Agent 原生完成全部功能；Web 是人类入口，重点是发现、体验、社交、分享、运营；Web 不是流程必经。
14. **内容寻址存储 + 只读 Registry + 确定性 tarball。** 物理对象按 SHA-256 去重；镜像只读代理/同步，不复制数据库或私有内容。
15. **原型阶段准确性优先。** 无兼容层、无长期双写；允许破坏性迁移与清理，旧能力由新模型同批替换。

**影响面：** 约 10 个后端文件、3–4 个迁移、10+ 个 Web 页面、35 个 MCP 工具中的 10 余个，以及 `api-contract.md`、`artifact-registry.md`、`registry-storage-mirror.md`、`web-layout.md`、`implementation-readiness.md` 的规则同步。建议分四期落地，先做发布/治理/收藏，再做 Issues 与统计看板。

---

## 1. 设计目标与边界

### 1.1 目标

- **发布摩擦最小化。** 新用户创建作品、上传、发布、公开，全程不需要等待人工审批；失败只因为机器可判定的硬错误。
- **创作者主权。** 作品的可见性、Fork、下载、Issues、归档、版本、Issue 管理都由所有者决定；平台不替作者做内容质量判断。
- **平台可治理。** 违法、恶意、侵权、滥用内容可以被管理员立即停止分发，且过程可追溯、可申诉、可恢复。
- **语义可解释。** 用户能清楚区分「私有」「归档」「下架」「撤回版本」「删除作品」，不会把其中任何一个误认为另一个。
- **包管理内核，双入口。** 雅集本质是包管理系统；MCP 是 Agent 的默认入口，Agent 可原生完成全部功能；Web 是人类入口，重点是发现、体验、社交、分享与运营，不是流程必经步骤。

### 1.2 非目标（本方案不做）

- 不做 GitHub 的协作者、组织、团队权限、Pull Request、Actions、Projects、Discussions、Milestones。
- 不做作品所有权转让、多人共管、跨实例 Fork/同步。
- 不恢复「人工内容审核」作为默认前置步骤；保留可选实例策略，但默认不用。
- 不做第三方统计 SDK、跨实例遥测、用户画像或广告归因。
- 不改变现有「版本内容不可变、固定版本链接不回退」的硬约束。

### 1.3 设计原则

| 原则 | 含义 | 落到实现 |
|---|---|---|
| 默认放行 | 只有机器可判定的结构/安全硬失败才阻断；内容质量、价值观、主观判断不阻断 | 发布接口同步返回 200；异步扫描命中再隔离 |
| 状态正交 | 可见性、生命周期、治理状态分开存储和判断 | 三个字段 + 统一的 `effectiveState` 计算 |
| 作者主权 | 作者能控制的都交给作者；平台只保留强制处置权 | 作品设置、Issue 管理、归档/解档由 owner 执行 |
| 最小干预 | 管理员日常不看私有内容、不改作者作品 | 管理列表只列公开与已下架作品；私有内容需 break-glass |
| 事后治理 | 先发布，后举报/扫描/下架 | 举报队列、异步扫描、快速下架、申诉 |
| 可审计 | 所有治理动作有理由、有操作者、有目标、有结果 | `audit` + `work_moderation_actions` + 通知 |
| 隐私最小化 | 统计不存原始 IP、不暴露个体 | HMAC 访客键、日聚合、只给所有者看浏览明细 |

### 1.4 术语

| 术语 | 定义 | 与 GitHub 的对应 |
|---|---|---|
| 作品 | 稳定条目：所有者、类型、标题、简介、标签、可见性、设置 | repository |
| 包 | 作品的技术/Agent 身份 `@owner/slug`；一个作品对应一个包 | package |
| 版本 | 不可变的成果包：semver、摘要、文件清单、预览入口 | release / tag |
| 版本制品 | 某个版本不可变的文件包、清单与摘要；存储/下载层术语 | tarball / artifact |
| 默认版本 | 服务端自动选出的最新正式版；作品页、发现卡片、安装与分享默认使用；不可手动设置 | latest stable release |
| 最新版本 | 已发布版本中 SemVer 优先级最高者，可能是预发布；仅用于展示和手动选择 | latest release |
| 预发布版本 | 标记为 `prerelease` 的版本；可预览/下载/固定链接，但不参与默认安装 | pre-release |
| 公开 | 访客无需登录即可发现、浏览、预览、下载、阅读公开 Issues | public repository |
| 私有 | 仅所有者及其授权 Agent 可读；管理员不能日常浏览 | private repository |
| 归档 | 所有者冻结作品，作品仍可读/预览，但所有写操作停止 | archived repository |
| 撤回版本 | 所有者停止某个版本的分发；不影响其他版本 | delete/yank a release |
| 下架 | 管理员因治理原因停止整个作品的对外服务 | repository disabled / DMCA takedown |
| 隔离 | 自动扫描命中后暂停某个版本的分发，等待管理员复核 | quarantine |
| Issue | 作品级、可公开或内部的产品反馈/讨论 | issue |
| 举报 | 私密的治理投诉，只进管理员队列 | report abuse |

**用词约定：**

- **对用户统一叫「作品」**：发布作品、作品详情、我的作品、归档/下架作品；不把「制品」用作导航或主按钮。
- **对 Agent/API 用「包」**：`package`、`@owner/slug`、`version`；中文需要精确时写「作品包」。
- **对存储/下载用「版本制品」**：不可变文件包、清单、摘要；`artifact`/`tarball` 仅限技术层。
- 用户可见错误文案用「作品包/文件包」，例如「作品包校验失败」「作品包超过 10 MiB」；代码标识 `work`/`artifact` 不改。

### 1.5 产品边界：包管理内核，双入口

雅集本质是**包管理系统**：作品 = 包，版本 = 不可变发布，版本制品 = 文件包 + 清单 + 摘要。社交、分享、运营是上层能力，不改变包管理的语义。

| 入口 | 角色 | 职责 |
|---|---|---|
| **MCP** | Agent 的默认入口 | 搜索、解析、固定版取包、上传、发布、Issue、Fork、归档、下架（授权）、统计、管理；不打开 Web 也能完成全流程 |
| **Web** | 人类的默认入口 | 发现、预览体验、分享、关注/收藏、Issue 互动、创作者运营、后台治理；不以网页作为 Agent 流程的必经步骤 |
| **HTTP API** | 共享底座 | Web 与 MCP 调用同一套 Go 业务动作；不维护两套业务逻辑 |

**边界规则：**

1. **单一业务事实。** 每个状态变更只有一个服务端实现；Web、MCP、HTTP 是适配器，不是三套规则。
2. **Agent 原生接管。** 每个功能都有 MCP 工具；不返回「请到网页继续」；文件传输、幂等、续办、错误 `nextSteps` 内置；管理员操作需 `yaji:admin` scope。
3. **Web 人类优先。** 公开作品无需登录即可浏览/预览；详情首屏就是体验与展示；分享、关注、收藏、Issue、运营看板是主路径，不是后台表单堆叠。
4. **Web 让人无疑虑。** 固定版本、摘要、协议、格式检查、场景验证、归档/下架/隔离状态都可见且分开；不假成功、不隐藏限制；预览沙箱提示清楚。
5. **社交不改变包语义。** 点赞、收藏、关注、Issue 不决定版本、默认版本或安装结果；分享链接锁定固定版本，不随默认版本漂移。
6. **不做单入口能力。** 不允许「只有 Web 能发布/管理」或「只有 MCP 能完成」的功能；验收必须覆盖两端。

### 1.6 原型阶段原则：准确性优先

当前产品处于原型研发阶段，没有正式上线，**不承担兼容性包袱**：

- 以最新设计的正确性和架构整洁为准；允许破坏性 API/数据/存储变更。
- 不做旧字段/旧路由/旧客户端的兼容层，不做长期双写或 feature flag 双轨。
- 旧能力被新模型替代时，同一批删除旧表/旧字段/旧页面/旧测试；不把清理拖到“以后”。
- 开发数据库可直接重建/重新 seed；迁移仍要幂等、可 dry-run、可在空库执行。
- Web、MCP、HTTP、测试、文档同批更新；旧客户端不保证可用。
- 迁移历史可以在 GA 前 squash/重整；生产化前再做一次基线冻结。

---

## 2. 现状与差距

### 2.1 现状事实（以当前代码为准）

| 主题 | 现状 | 证据 |
|---|---|---|
| 首次公开 | `PATCH visibility=public` 创建 `work.publish` 审批，返回 `202 approval_required`；管理员批准后才真正公开 | `backend/internal/api/works_handlers.go:312-355`、`:472-522` |
| 管理员撤回推荐版（现状） | 需要另一名管理员审批；`version.withdraw` 审批走完才执行 | `backend/internal/api/admin.go:158-196` |
| 归档 | 归档后从发现、用户空间、关注流隐藏；撤销预览/下载票据；仅所有者可读 | `backend/internal/api/work_lifecycle.go:16-53`、`works_service.go:62-88`、`works_handlers.go:90-95` |
| 收藏 | `bookmarks(user_id, work_id, version_id)`，收藏固定版本；列表返回版本状态与「版本已撤回」提示 | `backend/internal/api/works_access.go:65-128`、`:420-478`、`backend/migrations/0001_init.sql` |
| 反馈 | 一个 `feedback` 表，`kind=quality/report`；quality 绑定版本、归维护者，report 归管理员；没有公开列表、评论、标签、指派 | `backend/internal/api/feedback.go:100-180`、`:429-475`、`0001_init.sql` |
| 举报 | 与 quality 同表；管理员队列只查公开作品；内部理由不公开 | `feedback.go:376-475` |
| 统计 | 只有点赞、收藏、作品数、已发布版本数、收到点赞、提交反馈数；没有浏览/安装 | `backend/internal/api/auth_handlers.go:186-218`、`model.StatsView` |
| Fork | 仅公开 + `allowFork` + 已发布；复制单版为新的私有作品 | `backend/internal/api/works_handlers.go:899-1007` |
| 管理员私有内容 | `canReadWork` 对私有作品只允许 owner；管理员列表只列公开作品 | `works_service.go:61-73`、`admin.go:37-57` |
| 作品卡 | `archived: boolean`，没有治理状态、归档时间、统计字段 | `backend/internal/model/model.go:350+` |

### 2.2 与目标的冲突

| 冲突 | 用户可见后果 | 处置方向 |
|---|---|---|
| 首次公开要审批 | 新作者发布被卡住，与「默认全部放行」冲突 | 移除默认审批；保留可选 manual 模式 |
| 归档即隐藏 | 作者想「停止维护但保留展示」做不到；外部看不到归档标记 | 归档改为只读可见，保留徽标 |
| 没有作品级下架 | 管理员只能单版撤回，恶意/违法作品仍可被访问其他版本 | 新增作品级 takedown，直接生效 |
| 收藏绑版本 | 作者发新版、撤回旧版会让收藏「失效」；收藏语义更像「书签固定版」 | 去掉 version_id，收藏作品 |
| 默认展示版本靠手动推荐 | 作者忘记更新推荐，用户长期装到旧版；预发布也没有正式/测试区分 | 默认=最新正式版，预发布必须手动选择 |
| 反馈不能公开 | 社区无法形成 GitHub Issues 式的公开讨论；作者也缺少完整管理工具 | 新 Issues 模型 + 举报分流 |
| 没有浏览/安装统计 | 创作者无法判断作品是否被使用、哪个版本受欢迎 | 新增服务端事件与日聚合 |
| 管理与作者边界含糊 | 「管理员能做什么」缺少一张明确矩阵 | 权限矩阵 + break-glass + 审计 |

### 2.3 与现有文档的冲突声明

本方案有意改变以下现有约定，需产品确认后再实施：

- `docs/implementation-readiness.md` 第 2 节要求「首次公开、扩大可见范围、允许 Fork、封禁」有明确授权；本方案在默认 `auto` 模式下改为**发布默认放行、事后治理**。`manual` 模式保留原有审批语义。
- `docs/api-contract.md` 中的首次公开 `202 approval_required`、归档即隐藏、收藏固定版本、手动设置推荐版本、管理员撤回推荐版需另一名管理员审批（现状）等约定，均被本方案替代。
- **默认版本回退语义也改变：** 撤回/隔离默认版本后自动回退到下一个最新正式版；固定版本链接仍不回退。这与现有「推荐版撤回后置空、不回退」不同。
- 在决策确认前不应按本方案改业务代码；确认后应同批更新契约、验收和 smoke 断言，避免文档与实现各说各话。

---

## 3. 目标模型

### 3.1 GitHub 映射

| 雅集 | GitHub | 采用 | 不采用 |
|---|---|---|---|
| 作品 | repository | 公开/私有、归档只读、Fork、Issues、管理员下架 | 协作者、组织、PR、Actions |
| 版本 | release | 不可变、固定链接、默认最新正式版、预发布需手动选择、单版撤回 | 自动构建、包管理器依赖求解 |
| 收藏 | star | 作品级、跨版本 | star 列表的社交时间线 |
| Issues | issues | 编号、公开/内部、关闭/重开、锁定、标签、指派 | Projects、Milestones、跨仓库引用 |
| 举报 | report abuse | 私密、治理队列、内部理由 | 公开的 abuse 工单 |
| 浏览量/安装量 | traffic insights | 所有者看趋势、去重、来源 | 第三方追踪、用户级画像 |
| 下架 | repository disabled / DMCA | 立即停止分发、保留数据、通知、申诉 | 直接物理删除 |

### 3.2 作品的三条正交状态

**字段设计：**

- `visibility`: `private | public`（已有）
- `lifecycle`: 由 `archived_at` 表达，`null` = 活跃，非空 = 归档（已有）
- `moderation_state`: `clear | taken_down`（新增）
- 版本默认指针：`default_version_id`（最新正式版）与 `latest_version_id`（最新版本，可能是预发布）由服务端自动维护，见 §3.3.5
- 版本另有 `status`: `ready | published | withdrawn | quarantined`（在现有基础上新增 `quarantined`），以及 `prerelease` 标记

**有效状态：**

| visibility | archived | moderation | 对外表现 | 公开预览/下载 | 作品写操作 |
|---|---|---|---|---|---|
| public | 否 | clear | 正常公开 | 是 | 所有者可写 |
| public | 是 | clear | 公开 + 「已归档」徽标 + 只读提示 | 是 | 全部停止，仅解档/删除 |
| public | 任意 | taken_down | 公开页 410/下架通知；不出现在发现/用户空间 | 否 | 停止；所有者可看通知、申诉、删除 |
| private | 否 | clear | 仅所有者可见 | 仅所有者 | 所有者可写 |
| private | 是 | clear | 仅所有者可见 + 已归档 | 仅所有者 | 仅解档/删除 |
| private | 任意 | taken_down | 仅所有者可见下架通知 | 仅所有者（治理证据） | 停止；可申诉/删除 |

> 说明：下架是平台强制状态，覆盖归档和可见性；恢复时回到下架前的 `visibility + archived_at`，不擅自把作品改成公开或活跃。

**状态图：**

```text
                    ┌──────────────┐
        archive     │   archived   │   unarchive
   ┌───────────────►│ (read-only)  │───────────────┐
   │                └──────────────┘               │
┌──┴───────┐                                      ▼
│  active  │◄─────────────────────────────────────┘
└──┬───────┘
   │ visibility: private ⇄ public（所有者，随时）
   │
   │ admin takedown                         admin restore
   └──────────────► ┌──────────────┐ ───────────────► 回到原 visibility + archived
                    │  taken_down  │
                    └──────────────┘
```

### 3.3 发布：默认放行

#### 3.3.1 发布流程

```text
创建作品（默认私有）
   ↓
上传作品包 / Git 导入
   ↓
同步结构与格式校验 ──硬失败──► 拒绝，返回具体文件/原因
   ↓ 通过
创建 ready 版本 + 扫描记录
   ↓
所有者点「发布」 ──► 立即 published（无人工审批）
   ↓
（异步）深度安全扫描 ──命中──► 版本 quarantined + 管理员队列 + 作者通知
   ↓
自动重算 latest / default（正式版才参与默认）
   ↓
公开可见性切换（即时生效，要求至少一个已发布版本）
```

**关键规则：**

- 发布接口不返回 `202`，不创建审批；成功即 `200`。
- 公开切换不是发布的前置条件：作者可以先私有发布、验证、再公开。
- 公开切换要求至少一个 `published` 版本（否则 `409 no_published_version`），这是完整性检查，不是审批。
- 不设人工「推荐版本」：发布后由服务端自动重算 `latest_version_id` 与 `default_version_id`；新发布的正式版自动成为默认版本，预发布不参与默认。
- 版本内容仍不可变；改内容必须发新版本。预发布标记属于发布元数据，可由所有者修改。

#### 3.3.2 检测分级

| 检测 | 时机 | 默认结果 | 说明 |
|---|---|---|---|
| 包结构、格式、必需入口、文件清单一致性 | 同步 | **阻断** | 现有 `artifacts.Analyze` 已覆盖大部分，扩展为检测记录 |
| 路径穿越、符号链接、ZIP 炸弹、文件数/解包体积/单文件上限 | 同步 | **阻断** | 现有 ZIP 安全校验，补齐错误码 |
| 高置信度密钥/令牌/私钥 | 同步 | 公开作品**阻断**；私有作品**警告** | 公开前必须移除；私有可先发布但提示泄露风险 |
| 可执行文件、脚本、未知二进制 | 同步 | **警告** + 公开展示「含可执行内容」 | 不因「有脚本」阻断；由预览沙箱与下载提示承担风险 |
| 外部网络依赖、远程 API、CDN | 同步 | **警告** | 不阻断，详情页标记「需联网/可能不可用」 |
| 恶意软件、已知恶意哈希、深度内容扫描 | 异步 | 命中**隔离** + 管理员复核 | 秒级/分钟级；不阻塞首次发布 |
| 权利/许可声明 | 发布时 | **记录，不阻断** | 作者确认有权分发；未知许可显示「未声明」，不作为拒绝理由 |
| 内容质量、价值观、主观判断 | 不检测 | 放行 | 只通过举报/下架事后处理 |
| 人工预审 | 默认关闭 | 放行 | 实例可配 `YAJI_PUBLISH_REVIEW=manual` |
| 上传限速、存储配额、账号状态 | 同步 | **阻断** | 运营性限制，不是内容审核 |

**扫描记录**（每个版本一条或多条历史）：

```json
{
  "versionId": "ver_...",
  "state": "passed|warned|blocked|quarantined",
  "findings": [
    {"code": "executable_script", "severity": "warn", "path": "scripts/build.sh", "message": "包含可执行脚本"},
    {"code": "secret_token", "severity": "block", "path": "config.json", "message": "疑似包含访问令牌"}
  ],
  "scanner": "yaji-static/1",
  "startedAt": "2026-11-30T10:00:00Z",
  "finishedAt": "2026-11-30T10:00:02Z"
}
```

**「默认全部放行」的准确含义：**

> 平台不做发布前的人工内容审核，也不因作品类型、主题、质量、是否使用 AI、是否包含脚本而拒绝发布；只有机器可判定的完整性/安全硬失败会阻断。发布后由扫描、举报和管理员下架承担治理职责。

#### 3.3.3 可选的人工审核模式

- 配置：`YAJI_PUBLISH_REVIEW=auto|manual`，默认 `auto`。
- `manual` 只影响「首次公开」：仍可创建/发布私有版本，公开时创建 `work.publish` 审批。
- 管理员下架永远不需要审批，不受该配置影响。
- 该模式是给有合规要求的部署留的口子，不是默认产品路径。

#### 3.3.4 默认放行的前提条件

默认放行不是「无治理」，而是把治理从事前移到事后。公开实例开启默认放行前，下列能力必须同批可用：

- **举报与下架通道可用：** 举报入口、管理员直接下架/恢复、申诉、通知。
- **审计可追溯：** 每次下架/恢复/隔离都有理由、操作者、目标、结果。
- **安全扫描可运行：** 至少同步硬检测；异步恶意扫描可以后补，但必须有队列和隔离状态。
- **限速与配额：** 注册、上传、发版、建 Issue、评论都有上限；存储有配额与清理策略。
- **公开作品密钥阻断：** 避免把凭据直接发布到公开面；私有作品至少警告。
- **应急关闭能力：** 可临时关闭公开预览或整个实例的发布入口，而不删数据。
- **值守与时限：** 明确谁处理举报/下架，目标响应时间（如 24 小时内处置高风险举报）；没有值守时不应开放公开注册。
- **备份与恢复：** 下架/删除/申诉记录可随数据库恢复，不依赖公网。

#### 3.3.5 默认版本与预发布版本

**不设人工「推荐版本」。** 作品不再保存可手动编辑的推荐指针，而是由服务端自动维护两个只读指针：

- `latest_version_id`：已发布版本中 **SemVer 优先级最高** 的版本，可能是预发布版本。
- `default_version_id`：已发布且 `prerelease=false` 的版本中 **SemVer 优先级最高** 的版本；作品详情、发现卡片、安装与分享默认使用它。

两个指针在发布、撤回、隔离、切换预发布标记时自动重算，作者不能手动指定；这样「最新正式版自动成为默认版本」。

| 对外名称 | 内部字段/标签 | 含义 |
|---|---|---|
| 默认版本 | `default_version_id` / `@latest` | 最高正式版；安装、分享、发现默认使用 |
| 最新版本（展示） | `latest_version_id` / `latestVersion` | 最高已发布版本，可能是预发布；仅用于展示/选择 |
| 预发布通道 | `@next` | 最高预发布版本；没有则为 `no_prerelease` |

> 注意：包管理器的 `@latest` 标签等于「默认版本」，**不是** UI 的 `latestVersion`；后者可能指向预发布。API 同时返回两者，客户端不得混用。

**版本顺序规则：**

- 按 [SemVer 2.0](https://semver.org/lang/zh-CN/) 优先级比较，而不是按上传/发布时间：后发布的 `v1.0.1` 不会覆盖 `v2.0.0`。
- 同优先级按 `published_at` 降序、`id` 降序兜底。
- 正式版本的优先级高于对应的预发布版本（SemVer 自带规则，例如 `v1.2.0` > `v1.2.0-rc.1`）。
- `v1.2.0` 与 `1.2.0` 视为同一优先级；建议在发布时规范化，避免并存。

**预发布规则：**

- 版本新增 `prerelease` 标记；semver 带预发布后缀（如 `-rc.1`）时发布表单默认勾选，作者可改，但界面提示「带预发布后缀的版本通常应标记为预发布」。
- 预发布版本可以发布、预览、下载、Fork、被固定版本链接引用，但**不参与 `default_version_id` 选择**。
- 最新版本是预发布时：详情页默认打开最新正式版，并显示提示「最新版本 vX 为预发布，默认提供 vY 正式版」；版本选择器列出预发布版本并带徽标；用户必须手动选中并确认后，安装按钮才变为「安装预发布版本」。
- 只有预发布、没有正式版时：`default_version_id = null`；详情页不自动选择版本，显示「尚无正式版本」与最新预发布摘要，用户必须手动选择并确认；该作品**仍进入发现流**，卡片带「仅预发布」徽标，但主操作不直接安装。
- 没有任何已发布版本（全部撤回/隔离）时：作品只要仍是公开且未下架，仍可被发现；卡片显示「暂无可用版本」，详情不自动选择版本。
- 固定版本链接、下载、预览、Fork 一旦选定版本，永远不因默认版本变化而切换。
- 撤回或隔离默认版本时，`default_version_id` 自动切到下一个最新正式版；没有正式版则回到「暂无正式版本」。固定版本链接仍返回 `version_not_found`，**不回退**。

#### 3.3.6 作品包传输与包标识

**结论：作品包优先、传输可插拔。** 二进制/作品包上传为主入口（Web 拖拽、Agent MCP 分片），Git 导入作为可选来源，内部借鉴 OCI 的 content-addressed blob + manifest；**Git 与 Docker 不作为用户模型**。雅集更接近 npm 包管理器：作品 = 包，版本 = 不可变发布。

- 包名采用 npm 式作用域：`@owner/slug`；版本为 SemVer 2.0。
- 中文标题经**离线拼音词典**生成 slug（如 `周报速写` → `zhou-bao-su-xie`），同 owner 内做重名检测，冲突自动加数字后缀；作者可在首次发布前修改。
- 引用：`@owner/slug@1.2.0`、`@owner/slug@latest`（最新正式版）、`@owner/slug@next`（最新预发布）。
- `slug` 首次发布后不可改；展示标题可改，不参与身份。
- 简单上传不要求手写清单；复杂包可用 `yaji-package.json`，服务端校验或自动生成。
- 安装指引只写精确版本 + 摘要，不写 `latest`/`next`。

完整语法、解析规则、清单字段与改名/墓碑规则见[制品注册与依赖声明](artifact-registry.md) §0。

#### 3.3.7 作品类型：自动识别，不强制选择

**类型保留，前置选择去掉。** 类型是行为标签，决定预览方式、主操作和校验规则，不是用户必答的分类题。普通用户只填标题、上传文件、选可见性；类型由服务端根据清单与文件特征判定。

**识别顺序：**

| 优先级 | 来源 | 说明 |
|---|---|---|
| 1 | 用户/Agent 显式指定 | 高级选项；服务端仍按类型校验文件，不匹配返回错误或警告 |
| 2 | `yaji-package.json` 的 `kind` | 作者声明优先；与文件冲突时不静默改写 |
| 3 | 原生标识文件 | `SKILL.md` → Skill；MCP 描述 → MCP；插件 manifest → 插件；根 `index.html` → 网页 |
| 4 | 文件构成 | 单个可读文档 → `doc/single`；多个可读文档 → `doc/collection`；提示词文件 → `prompt` |
| 5 | 兜底 | 无可读文档、无明确标识的混合包 → `bundle`（文件包，下载为主） |
| 6 | 仍歧义 | 只问一个最小问题，例如“这是可复制的提示词，还是一篇文档？” |

**多文档包：**

- 包含多个文档的 ZIP/二进制包仍归 `doc`，子形态 `collection`；容器格式不决定类型。
- 有 `README.md` / `index.md` / `index.html` 时作为主文档预览；没有主文档时**不报错**，展示生成的文档目录（文件名、类型、大小），逐项预览/下载，整包可下载。
- 包内图片、CSV、数据文件作为附件，不改变类型。
- 根目录 `index.html` 优先判为网页；作者可在首次发布前改为文档集。
- 多个 `SKILL.md`、多个 MCP/插件清单等冲突标识不自动选一个，返回具体歧义让用户确认。

**类型状态：**

- `works.kind` 在首次创建版本前可以为空（`pending`）；分析第一个版本后写入。`kindStatus` 取 `pending|resolved`。
- 同时记录 `kindSource`（`auto|manifest|user|legacy`）与 `kindConfidence`（`high|medium|low`）；UI 用置信度决定是否展示“请确认”。
- 同一作品后续版本的 `kind` 必须与作品一致；检测到强冲突时保留作品类型并返回 `kind_mismatch`，作者可显式改类型（发布后需确认并审计），不静默切换。
- 首次发布前可自由修改类型和 `docSubtype`；首次发布后改类型需二次确认并写审计，不改变已发布文件。
- `bundle` 为自动兜底类型，不进入创建页选项；发现流提供“文件”筛选。
- 类型不能绕过安全边界：网页仍在沙箱运行，文档脚本不执行，MCP 端点不探测，包脚本不运行。
- 版本视图：`preview.kind` 取 `web|document|collection|file`；`doc/collection` 用 `collection`，`bundle` 用 `file`，文档集可以没有 `entry`。

**P1 预览范围（后置说明）：**

P1 只验证单 HTML、普通相对路径静态站、文档/图片预览。Vue/React 等构建产物的专用 SPA 预览（根路径资源、history 路由、localStorage、每会话独立 origin）**不在 P1**，待底座文档与预览基础设施稳定后单独立项。P1 遇到此类包时按 `site` 接收，明确标注“SPA 预览后续支持”，提供下载/文件查看/截图，不伪造可运行预览。

**用户界面：**

- 创建页不再出现六选一下拉；上传后显示「已识别为：文档集 · 12 个文件」，提供「修改」。
- 文档集详情显示目录，主操作是下载整包；有主文档时先展示主文档。
- 文件包（`bundle`）显示文件清单和下载，不提供网页/文档预览。
- 发现流保留类型筛选，但只过滤自动结果；文件包作为“文件”筛选。

#### 3.3.8 版权与协议声明（含自动发现）

**原则：** 版权与协议是**版本快照**，不是作品的可变标签。作品只保存“默认值”用于预填新版本；已发布版本保存自己当时的声明，后续修改不影响旧版本。

| 字段 | 内容 | 示例 |
|---|---|---|
| 版权声明 | 持有人、年份、展示文本 | `© 2020–2026 林见` |
| 协议声明 | SPDX / 自定义 / 保留所有权利 / 未声明 | `MIT`、`CC BY 4.0`、`保留所有权利` |

```json
{
  "license": {
    "kind": "spdx",
    "id": "MIT",
    "name": "MIT License",
    "url": "https://spdx.org/licenses/MIT.html",
    "file": "LICENSE"
  },
  "copyright": {
    "holder": "林见",
    "years": "2020-2026",
    "notice": "© 2020-2026 林见",
    "files": ["LICENSE", "NOTICE"]
  }
}
```

- `license.kind`: `spdx | custom | all-rights-reserved | unspecified`；首版不做复杂 SPDX 表达式。
- 默认协议为 `unspecified`，展示为「未声明 · 默认保留所有权利」；不强制选择，公开时给一次非阻断提示。
- 版权默认按显示名 + 当前年份预填，可改为个人或组织；协议与版权均可在首次发布前修改，发布后不可改。
- 原始 `LICENSE` / `NOTICE` / `COPYRIGHT` 文件保留在包内，不重写、不删除；下载包随附。

**自动发现顺序：**

| 优先级 | 来源 | 提取 | 置信度 |
|---|---|---|---|
| 1 | `yaji-package.json` 的 `license` / `copyright` | 结构化声明 | 高 |
| 2 | 原生清单（`package.json`、插件 manifest、MCP 描述等） | `license`、`author`、`copyright` 字段 | 高/中 |
| 3 | 根目录 `LICENSE*`、`COPYING*`、`UNLICENSE` | 归一化文本指纹匹配 SPDX；不匹配则自定义协议 + 原文引用 | 高/中 |
| 4 | `NOTICE`、`COPYRIGHT`、`AUTHORS` | `Copyright`/`©` 行、年份、持有人 | 高/中 |
| 5 | 文本文件 `SPDX-License-Identifier` / `SPDX-FileCopyrightText` | 头信息汇总；不一致时不自动选 | 中 |
| 6 | 无发现 | 使用默认值（未声明 / 当前年份 + 显示名） | — |

**冲突与确认：**

- 清单声明与 `LICENSE` 文件不一致时，不自动选择；并列展示候选和证据文件。
- **作者手动选择为最终结果**：即使选择与包内 `LICENSE` 文件不同，也按作者选择保存，记录 `licenseSource=user`、`legalDetection.conflict=true` 和证据文件；平台保留原始文件，不做自动覆盖。
- 未手动选择时，私有作品可先保存，**公开作品发布前必须确认**（选择候选、自定义或“未声明”），未确认返回 `409 legal_confirmation_required`；一旦确认，不再阻塞。
- `LICENSE` 文件无法高置信匹配 SPDX 时，归为 `custom`，显示文件与首段标题；不得冒充 MIT/Apache 等标准协议；作者可改为标准协议，但需确认并记录冲突。
- 多个版权行/持有人时全部展示，作者选择或合并；不从 Git 提交作者推断版权。
- 高置信度结果可直接预填；低置信度或冲突时，公开作品发布前必须确认（选择检测结果、自定义或“未声明”）。
- 自动发现是建议，不是法律意见；平台不联网下载协议文本，标准协议文本随离线包内置。

**与 Fork、下载、Agent：**

- Fork 复制所选版本的协议与版权声明；若源协议为限制性协议，Fork 对话框提示，不擅自改写。
- 下载包与 `yaji-package.json` 带 `license` / `copyright`；包内原始协议文件仍在。
- Agent 读取版本时返回最终声明；`legalDetection` 仅所有者/Agent 可见，公开面只展示最终结果。
- 平台不裁决协议真伪；版权投诉走举报/下架通道。

#### 3.3.9 存储与镜像（摘要）

- **元数据在 PostgreSQL，内容在 content-addressed 对象存储**：`blobs/sha256/<aa>/<bb>/<sha256>`，不按 owner/slug/version 组织物理 key。
- **每个版本生成确定性 tarball**（排序、固定 mtime/权限/gzip 头）；`dist_sha256` 是分发摘要，`digest` 是文件清单摘要；原始上传仅作临时输入，不长期保留。
- **只读 Registry API**：`/api/registry/catalog`、`/packages/{owner}/{slug}`、`/{versionOrTag}`、`/{version}/dist`；只公开、未下架内容。
- **镜像**是只读代理/同步缓存，不复制数据库、用户或私有内容；packument 短 TTL，manifest/dist 受 takedown 约束；详细见 [存储布局与镜像代理](registry-storage-mirror.md)。
- P1 落存储/Registry；镜像服务在 P1 Registry 稳定后单独排期。

### 3.4 归档：只读

**定义：** 归档是所有者主动冻结作品，表示「不再维护，但保留可读快照」。它不是下架，也不是转私。

**对外表现：**

- 作品卡、详情页、用户空间、收藏页显示「已归档」徽标。
- 详情页顶部显示只读提示：「此作品已归档，内容仅供浏览；不再接受新版本、编辑或新讨论。」
- 发现流默认仍展示归档作品（带徽标），排序权重低于活跃作品；提供「隐藏已归档」筛选。
- 归档不撤销已签发的预览/下载票据（与现状相反）；票据仍按可见性校验。
- 归档不改变默认版本；没有可用正式版时显示「暂无正式版本」。

**操作矩阵：**

| 操作 | 所有者 | 其他登录用户 | 访客 | 管理员 |
|---|---|---|---|---|
| 浏览、预览、下载已发布版本 | 是 | 按可见性 | 按可见性 | 按可见性 |
| 点赞、收藏 | 是 | 是 | 否（需登录） | 是 |
| Fork（若 `allowFork`） | 是 | 是 | 否（需登录） | 是 |
| 阅读既有 Issues | 是 | 按 Issues 可见性 | 按 Issues 可见性 | 公开 Issues 可读 |
| 新建 Issue / 评论 | **否** | **否** | **否** | **否** |
| 修改标题/简介/标签/设置 | **否** | 否 | 否 | 否 |
| 发布/撤回版本、改预发布标记 | **否** | 否 | 否 | 否 |
| 转公开/转私有 | **否** | 否 | 否 | 否 |
| 解档 | **是** | 否 | 否 | 否 |
| 删除作品 | **是** | 否 | 否 | 否（治理删除另计） |
| 下架/恢复 | 否 | 否 | 否 | **是** |

> 结论：归档后「作品操作」全部停止，但「读者操作」保留。要修改，先解档。这与 GitHub 归档仓库的行为一致（归档后 issues/comments/permissions 只读，贡献者只能 fork 或 star）。

**与下架的关系：** 下架覆盖归档。已归档作品被下架后，恢复时回到归档态，而不是自动解档。

### 3.5 下架：管理员强制控制

#### 3.5.1 原则

- 管理员对作品有**强制控制权**：可以直接下架，不需要作者同意，不需要第二人审批（默认）。
- 管理员**不拥有**作品：不能替作者改标题、改内容、改可见性、改默认版本，不能把作品转给自己。
- 正常情况不干预：管理列表只列公开作品与已下架作品；私有作品不出现在后台列表，也不能日常浏览全文。
- 强制干预必须留痕：理由分类、内部说明、操作者、时间、目标、结果、是否申诉。
- 可恢复、可申诉：下架不是删除；管理员可以恢复；作者可以申诉。

#### 3.5.2 动作

| 动作 | 接口 | 说明 |
|---|---|---|
| 下架作品 | `POST /api/admin/works/{workId}/takedown` | `{scope:"work", category, internalReason, publicNotice?}`；立即生效 |
| 下架单版 | `POST /api/admin/works/{workId}/versions/{versionId}/takedown` | 单版隔离/撤回；作品其他版本不受影响 |
| 恢复作品 | `POST /api/admin/works/{workId}/restore` | `{actionId, internalReason}`；回到下架前状态 |
| 恢复单版 | `POST /api/admin/works/{workId}/versions/{versionId}/restore` | 仅对隔离/下架版本 |
| 申诉 | `POST /api/works/{workId}/appeals` | 所有者提交；不自动恢复 |
| 处理申诉 | `POST /api/admin/appeals/{appealId}/decide` | `{decision:"accepted/rejected", reason}` |

**下架分类（`category`）：** `illegal`、`malware`、`security`、`privacy`、`harassment`、`hate`、`spam`、`copyright`、`impersonation`、`other`。

**必填：** 内部理由（管理员可见，≥ 10 字）；分类；公开通知可选（为空时使用通用文案，避免泄露举报人）。
**审计：** 写 `audit` + `work_moderation_actions`，记录 `actor_id`、`category`、`reason_internal`、`reason_public`、`scope`、`version_id`、`created_at`。

#### 3.5.3 下架效果

- 公开访问：详情页返回 `410 work_taken_down`（或 404，按实例配置），带通用说明；不出现在发现、搜索、用户空间、关注流。
- 预览/下载/Fork：票据立即撤销；新票据拒绝。
- Issues：公开 Issues 从公开面移除；既有讨论冻结（只读）；作者可在下架通知中查看，不能继续互动。
- 收藏/点赞：保留关系；收藏列表显示「作品已下架」状态，不静默删除。
- 所有者：仍可登录查看作品详情、文件清单、下架分类与内部理由摘要、申诉入口；不能发布/编辑/转私/归档。
- 数据：下架本身不删除版本、对象或审计；恢复后原内容、默认版本指针、可见性、归档状态原样回来。所有者仍可按正常删除流程删除作品，但下架动作、申诉与审计记录保留（内容清理与治理记录分离）；申诉处理中建议暂缓删除，必要时由管理员设置保留标记。
- 通知：站内通知所有者（内网可不依赖邮件）；通知内容不包含举报人身份。

#### 3.5.4 私有作品的调查边界

- 管理员日常**不能**列出或浏览私有作品。
- 只有两种例外：
  1. 该私有作品被举报/申诉，且管理员被指派处理；
  2. 法务/安全事件，需要 break-glass。
- Break-glass 必须：填写理由、限定目标（作品/版本）、限时（如 24 小时）、写审计、通知所有者（除非法务禁止）。只读，不可下载全部私有包。
- 管理界面不提供「搜索所有私有作品」入口。
- 治理列表的范围是「公开作品 + 已下架作品（含下架前公开的）」，以便恢复/申诉处理；从未公开过的私有作品不进入列表。下架后的作品虽然不在公开面，仍需让管理员看到其元数据和处置记录。

#### 3.5.5 申诉

- 所有者在下架后 30 天内可提交申诉；申诉包含说明与证据链接（不要求上传敏感材料）。
- 申诉状态：`open → accepted | rejected`；处理期间下架持续。
- 管理员处理申诉需写理由；接受则恢复，拒绝则维持并通知。
- 申诉不阻断管理员对明显违法内容继续处置；多次滥用申诉可被限制。

#### 3.5.6 是否要双人审批

- **默认不要。** 用户明确要求「管理员有权直接下架作品」；双人审批会拖慢紧急处置。
- 保留实例级配置 `YAJI_ADMIN_TAKEDOWN_APPROVAL=off|on`，默认 `off`；对法务敏感部署可开。
- 无论是否双人审批，都必须有审计与申诉。

### 3.6 收藏：作品级

**新语义：** 收藏 = 关注这个作品，不是「保存这个版本的下载链接」。

- `bookmarks(user_id, work_id, created_at)`，去掉 `version_id`。
- 收藏后：作者发新版、撤回旧版、默认版本自动切换，收藏仍在。
- 收藏列表显示作品当前状态：正常 / 已归档 / 已下架 / 已转私（对当前用户不可读时显示不可用原因）/ 已删除（关系级联删除）。
- 作品重新公开后，收藏恢复可读；不自动恢复「已撤回版本」的旧提示。
- 固定版本链接、下载票据、预览票据仍锁定版本；收藏与它们无关。
- 点赞保持作品级不变；点赞与收藏仍分离（赞是态度，收藏是稍后再看）。

**迁移：**

```sql
-- 1) 保留现有 (user_id, work_id) 唯一关系，丢弃 version_id
alter table bookmarks drop column version_id;
-- 2) 旧数据无需回填；每个用户对每个作品本来就只有一行
```

**不兼容：** 收藏只接受作品级；旧 `versionId` 请求返回 `400 invalid`，不做兼容映射。Web 与 MCP 同批改为作品级。

### 3.7 Issues：与 GitHub 对齐

#### 3.7.1 模型

Issue 属于**作品**，不属于版本。版本只作为可选上下文：

```json
{
  "id": "iss_...",
  "workId": "wk_...",
  "number": 12,
  "title": "在 Claude Code 中安装后找不到技能",
  "body": "……",
  "author": {"id": "usr_...", "displayName": "明镜"},
  "state": "open",
  "stateReason": null,
  "visibility": "public",
  "locked": false,
  "versionContextId": "ver_...",
  "fixedVersionId": null,
  "labels": [{"name": "bug", "color": "d73a4a"}],
  "assignees": [{"id": "usr_...", "displayName": "林见"}],
  "commentCount": 3,
  "createdAt": "...",
  "updatedAt": "...",
  "closedAt": null,
  "closedBy": null
}
```

**字段规则：**

- `number` 在作品内递增（`#1`、`#2`…），对外用 `workId + number` 定位；API 也接受 `iss_` ID。
- `versionContextId` 可选：提交者当时使用的版本；不绑定，不阻塞作者发新版。
- `fixedVersionId` 可选：关闭为 `completed` 时可关联「同作品、已发布、未撤回、发布时间晚于上下文版本」的修复版，复用现有校验。
- `state`: `open | closed`；`stateReason`: `completed | not_planned | duplicate | invalid`。
- `locked`: 锁定后只有所有者和管理员可以评论；锁定/解锁由作品所有者或管理员操作。
- `body` 上限 8,000 字；评论 4,000 字；标题 2–120 字。

**评论与时间线：**

- `issue_comments`：作者、正文、创建/编辑时间、软删除。
- `issue_events`：状态变更、标签、指派、锁定、版本关联、下架冻结等，用于时间线展示。
- 首条 Issue 正文即 body，不单独存「第一条评论」。

**标签与指派：**

- 标签由作品所有者定义（名称、颜色、描述），作品内唯一；默认提供 `bug`、`enhancement`、`question`，可删。
- 指派：所有者可指派任意活跃用户；被指派者可自行取消；支持多人（P1 可先单人）。

#### 3.7.2 可见性

| 作品可见性 | 作品 Issues 设置 | 谁可读 | 谁可写 |
|---|---|---|---|
| public | `public` | 任何人（含访客） | 登录用户可新建/评论；所有者可管理 |
| public | `internal` | 所有者、提交者、参与者、被指派者 | 同上（仅参与者） |
| public | `off` | 既有 Issue 仅所有者/参与者可读；导航隐藏 | 停止新建/评论 |
| private | `internal` | 所有者、提交者、参与者、被指派者 | 同上 |
| private | `public` | **不允许**（创建/切换返回 400） | — |
| 任意 | 作品被下架 | 冻结；公开面移除；所有者可读 | 停止 |

- `issues_visibility` 默认：公开作品 `public`，私有作品 `internal`；所有者可把公开作品改为 `internal`，不能把私有作品改为 `public`。
- **首次公开规则：** 作品第一次转为公开时，Issues 默认置为 `public`（公开确认对话框可取消）；私有期间强制 `internal`。作品此后转私再公开，**不自动**把 Issues 恢复为公开，需所有者显式改回，避免意外暴露历史讨论。
- 公开 Issues 的 URL 可被匿名读取；一旦作品转私/下架，旧 URL 立即 404/410。
- 单条 Issue 默认继承作品设置；所有者可把单条 Issue 设为 `internal`（“隐藏此讨论”），但不能把私有作品的单条 Issue 设为公开。此为 P1 可选能力，v1 至少支持作品级。

#### 3.7.3 生命周期与所有者控制

```text
open ──close(completed|not_planned|duplicate|invalid)──► closed
  ▲                                                        │
  └──────────────── reopen ────────────────────────────────┘
  │
  └── lock（独立开关，可随时开/关；锁定后仅所有者/管理员可评论）
```

- **提交者：** 可编辑/删除自己的 Issue 正文与评论（软删除，保留审计）；可关闭自己的 Issue；可重新打开（若未被所有者锁定）。
- **作品所有者：** 可关闭/重开任意 Issue、编辑标题/正文（保留编辑记录）、删除（软删除）、锁定/解锁、加/删标签、指派/取消指派、把单条 Issue 设为内部。所有管理动作写审计。
- **管理员：** 只对公开 Issue 有治理可见性；可因违法/滥用隐藏或删除内容，但正常的产品讨论由所有者管理。管理员不能替所有者改产品决策。
- **删除：** 软删除，公开面不可见；所有者/管理员可在审计中看到操作；举报/法务需要时保留。

#### 3.7.4 Issues 与举报分流

| | Issue | 举报 |
|---|---|---|
| 目的 | 产品问题、使用反馈、功能建议 | 违法、恶意、侵权、隐私、滥用 |
| 可见性 | 可公开 / 内部 | 始终私密 |
| 处理者 | 作品所有者 | 管理员 |
| 关联版本 | 可选上下文 | 可选，但举报必须能定位目标 |
| 关闭 | 所有者/提交者 | 管理员处置 |
| 是否公开 | 可公开 | 从不公开 |
| 数据表 | `issues` / `issue_comments` | `reports` |

**迁移映射：**

- 旧 `feedback.kind='quality'` → `issues`，`version_context_id=旧 version_id`，状态：`open/tracking → open`，`resolved → closed/completed`，`dismissed → closed/not_planned`；旧的 `resolution_explanation` 迁移为首条系统评论或关闭说明。
- 旧 `feedback.kind='report'` → `reports`，保留 `internal_reason`、状态、提交者。
- 旧 `feedback` 表在 P2 被 Issues/Reports 同批替换并删除；不保留兼容端点。

#### 3.7.5 通知与反滥用

- 站内通知：所有者收到新 Issue/评论；提交者收到状态变更/回复；被指派者收到指派。首版不做邮件/短信。
- 频率限制：每用户每作品每天新建 Issue 上限（如 10）、评论上限（如 50）；新账号降低额度；管理员可调。
- 内容限制：纯链接/重复内容/超长内容拒绝；不自动做语义审核。
- 举报入口仍在 Issue 页与作品页；举报不进 Issue 列表。

### 3.8 运营统计

#### 3.8.1 口径

| 指标 | 定义 | 去重 | 可见性 |
|---|---|---|---|
| 浏览量 `views` | 作品详情页成功加载（服务端收到带 `workId` 的详情请求） | 同一访客 + 同一作品 + 30 分钟窗口；排除所有者与管理员；过滤明显 bot/预取 | 仅所有者、管理员 |
| 独立访客 `viewers` | 同一天内按访客键去重 | 按自然日 | 仅所有者、管理员 |
| 预览量 `previews` | 预览票据首次成功兑换（preview 站点实际请求资源） | 同一访客 + 作品 + 版本 + 天 | 仅所有者、管理员 |
| 安装量 `installs` | 已发布版本确定性 tarball 成功下载完成（含 Agent 下载） | 同一访客 + 作品 + 版本 + 天；同一访客对同一作品同一天算一次「安装用户」 | 公开聚合数 + 所有者明细 |
| 安装用户 `installers` | 同一天内按访客键去重的下载者 | 按自然日 | 仅所有者、管理员 |
| Fork / 点赞 / 收藏 / 新 Issue / 评论 | 现有动作计数 | 关系表天然去重 | 公开或按现有规则 |
| 来源 `referrers` | 详情页来源：`feed`、`search`、`user`、`direct`、`external:<domain>` | 按天、来源聚合 | 仅所有者 |
| 版本分布 | 每个版本的浏览/安装 | 按天、版本 | 仅所有者 |

**「安装量」的诚实命名：** 平台只能证明「客户端成功取走了固定版本包」，不能证明「已安装并启用」。UI 文案用「安装量（下载完成）」并加 tooltip；不要用它冒充真实使用量。

#### 3.8.2 采集与去重

- **服务端采集：** 详情 `GET`、下载完成、预览票据兑换、Fork、Issue 创建等都在服务端记录；不接受前端上报的计数。
- **只计 Web 浏览：** Web 详情请求带 `X-Yaji-Surface: web`，服务端同时校验 `Origin/Referer` 同源；MCP、Agent HTTP、预览站资源和 `HEAD` 请求不计入浏览。该标记只影响统计，不作为权限依据（可伪造，但只能刷自己的浏览数，且仍受去重限制）。
- **访客键：** `HMAC-SHA256(instanceSecret, userId || ip + userAgent + date)`，截断存储；不保存原始 IP/UA。未登录访客用 IP+UA+日期的哈希；登录用户用 userId（仍哈希后存储，避免分析库直接暴露用户 ID）。
- **去重表：** `analytics_seen(visitor_key, work_id, event_type, version_id, bucket_date, primary key(...))`；`INSERT ... ON CONFLICT DO NOTHING`，以 `RowsAffected` 判断是否首次。
- **Bot 过滤：** UA 黑名单、`HEAD`、`Sec-Purpose: prefetch`、明显爬虫；不追求 100% 准确，宁少勿多。
- **排除：** 所有者自己的浏览/下载不计入对外统计（单独显示「含本人」可选，P1）；管理员预览不计入。
- **保留：** 原始事件 30 天；日聚合保留 24 个月；去重表按天清理。所有数据留在本实例。

#### 3.8.3 数据模型

```sql
-- 日聚合（作品级）
create table work_stats_daily (
  work_id text not null references works(id) on delete cascade,
  day date not null,
  views bigint not null default 0,
  viewers bigint not null default 0,
  previews bigint not null default 0,
  installs bigint not null default 0,
  installers bigint not null default 0,
  forks bigint not null default 0,
  likes bigint not null default 0,
  bookmarks bigint not null default 0,
  issues_opened bigint not null default 0,
  comments bigint not null default 0,
  primary key (work_id, day)
);

-- 日聚合（版本级）
create table work_version_stats_daily (
  work_id text not null references works(id) on delete cascade,
  version_id text not null references work_versions(id) on delete cascade,
  day date not null,
  views bigint not null default 0,
  installs bigint not null default 0,
  installers bigint not null default 0,
  primary key (work_id, version_id, day)
);

-- 原始事件（30 天）
create table analytics_events (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  version_id text references work_versions(id) on delete cascade,
  event_type text not null,       -- work.view / version.preview / version.install / work.fork / issue.open
  visitor_key text not null,
  actor_id text references users(id) on delete set null,
  source text not null default '',
  occurred_at timestamptz not null
);

-- 去重
create table analytics_seen (
  visitor_key text not null,
  work_id text not null references works(id) on delete cascade,
  event_type text not null,
  version_id text not null default '',
  bucket_date date not null,
  primary key (visitor_key, work_id, event_type, version_id, bucket_date)
);

-- 作品上的累计计数：view_count / install_count 定义见 §4.1，由聚合任务维护。
```

#### 3.8.4 创作者看板

- **账户级：** 近 7/30/90 天浏览、安装、安装/浏览转化率、新增收藏/Fork、Issue 数；按作品排序。
- **作品级：** 趋势图、版本分布、来源 Top 10、公开安装数、最近 30 天明细。
- **导出：** CSV（作品 × 日期 × 指标），P1。
- **空状态：** 新作品显示「统计自 2026-12-XX 起」，不伪造历史。
- **刷新：** 日聚合由 worker 每分钟/每小时滚动；页面显示「数据截至 …」；不做实时大屏。

#### 3.8.5 公开展示

- 作品详情显示：点赞、收藏、Fork、安装量（聚合）、Issue 数。
- **浏览量不公开**（GitHub traffic 也是所有者可见）；避免把浏览量变成攀比指标。
- 作者可在设置里选择「公开安装量」开关；默认公开，关闭后只显示给所有者。

### 3.9 权限矩阵

| 能力 | 访客 | 登录用户 | 作品所有者 | 管理员 | Agent 委托 |
|---|---|---|---|---|---|
| 浏览公开作品 | ✓ | ✓ | ✓ | ✓ | 按 scope |
| 预览/下载公开已发布版本 | ✓ | ✓ | ✓ | ✓ | ✓（需 Bearer） |
| 浏览私有作品 | — | — | ✓ | 仅 break-glass | 仅 owner 委托 |
| 点赞/收藏 | — | ✓ | ✓ | ✓ | ✓（social） |
| Fork（公开 + allowFork） | — | ✓ | ✓ | ✓ | ✓（social） |
| 读公开 Issues | ✓ | ✓ | ✓ | ✓ | ✓ |
| 读内部 Issues | — | 参与者 | ✓ | 仅治理需要 | 参与者/owner |
| 新建 Issue / 评论 | — | ✓（受可见性/限流） | ✓ | 仅治理 | ✓（feedback） |
| 管理自己作品的 Issue | — | 仅自己提交的 | ✓ | 治理内容 | 按 owner 委托 |
| 编辑作品资料/设置 | — | — | ✓ | —（不替作者改） | 按 owner 委托 |
| 发版/撤回/改预发布标记 | — | — | ✓ | 仅撤回/隔离（治理） | 按 owner 委托 |
| 归档/解档 | — | — | ✓ | — | 按 owner 委托 |
| 删除作品 | — | — | ✓ | 仅法律/治理删除，另计 | 按 owner 委托 |
| 下架/恢复/隔离 | — | — | — | ✓ | 需 `yaji:admin` |
| 查看浏览/安装明细 | — | — | ✓（自己的作品） | ✓（聚合） | 按 owner 委托 |
| 读取私有内容 | — | — | ✓ | 仅 break-glass + 审计 | 仅 owner 委托 |

> Agent 委托永远不能超过委托人的权限；管理员 Agent 也需要显式 `yaji:admin` scope，且不能绕过 break-glass 审计。

**所有者完整控制清单（v1）：** 作品资料（标题/简介/标签）、可见性、允许 Fork、允许下载、公开安装量、Issues 开关与可见性、Issue 关闭/重开/锁定/标签/指派/隐藏、版本发布/撤回/预发布标记、归档/解档、删除作品、查看统计。平台只保留：结构/安全硬检测、作品级下架与恢复、版本隔离、Issue 违规内容处置、账号封禁、法务删除。两者边界不重叠。

**管理员强制控制清单（v1）：** 下架/恢复作品、隔离/恢复版本、隐藏违规 Issue 内容、封禁账号、治理所需的元数据查看与 break-glass。管理员不能编辑作者内容、不能更改作者可见性选择、不能转移所有权。

---

## 4. 数据模型变更

> 以下为设计草案，最终以迁移文件和代码评审为准；现有迁移只增不改。

### 4.1 `works`

```sql
alter table works
  alter column kind drop not null,
  add column kind_source text not null default 'legacy'
    check (kind_source in ('auto','manifest','user','legacy')),
  add column kind_confidence text not null default 'high'
    check (kind_confidence in ('high','medium','low')),
  add column doc_subtype text
    check (doc_subtype in ('single','collection')),
  add column legal_defaults jsonb not null default '{}'::jsonb,
  add column moderation_state text not null default 'clear'
    check (moderation_state in ('clear','taken_down')),
  add column taken_down_at timestamptz,
  add column takedown_action_id text,
  add column issues_enabled boolean not null default true,
  add column issues_visibility text not null default 'internal'
    check (issues_visibility in ('public','internal')),
  add column allow_download boolean not null default true,
  add column show_install_count boolean not null default true,
  add column slug text,
  add column slug_locked_at timestamptz,
  add column default_version_id text,
  add column latest_version_id text,
  add column view_count bigint not null default 0,
  add column install_count bigint not null default 0;

-- 迁移顺序：先加列（默认 internal）→ 公开作品回填为 public → 再加跨列约束。
-- 新作品创建时由应用决定默认值；私有作品不允许公开 Issues。
update works set issues_visibility = 'public'
  where visibility = 'public';
alter table works add constraint works_issues_visibility_check
  check (visibility = 'public' or issues_visibility = 'internal');

-- 新增两个只读指针；应用保证它们指向本作品的版本。
alter table works add constraint works_default_version_fk
  foreign key (default_version_id) references work_versions(id) on delete set null;
alter table works add constraint works_latest_version_fk
  foreign key (latest_version_id) references work_versions(id) on delete set null;

-- 包名：owner 作用域 + slug；slug 由拼音/ASCII 生成并做同 owner 重名检测；大小写不敏感唯一。
-- 迁移时先加 nullable 列、回填，再置 not null 并加唯一索引。
create unique index works_owner_slug_key on works (owner_id, lower(slug));

-- 改名/迁移期的旧包名重定向；正常发布不允许改名。
create table work_slug_aliases (
  owner_id text not null references users(id) on delete cascade,
  old_slug text not null,
  work_id text not null references works(id) on delete cascade,
  created_at timestamptz not null,
  expires_at timestamptz not null,
  primary key (owner_id, lower(old_slug))
);
```

- `works.kind`：首次创建版本前可为 `null`（pending）；分析第一个版本后写入；已有作品回填 `kind_source='legacy'`。
- `kind_source` 记录 `auto|manifest|user|legacy`，`kind_confidence` 记录 `high|medium|low`；新作品由应用写 `auto/low`，识别后更新；已有作品回填 `legacy/high`；`doc_subtype` 只对 `doc` 生效（`single|collection`）。
- `bundle` 是自动兜底的内部类型，不进入创建页的六类选择；用于无明确文档/网页/Skill 语义的混合文件包，下载为主。
- `legal_defaults`：作品级版权/协议默认值，只用于预填新版本；不改变历史版本。
- `works.slug`：作品在 owner 作用域内的包名；`@owner/slug` 由 username + slug 组合，不单独存储 scope。
- `slug_locked_at`：首次发布版本时写入；之后 slug 不可改。
- `work_slug_aliases` 只用于迁移/安全改名重定向，正常发布不产生。
- 包标识完整语法与解析规则见 [artifact-registry.md](artifact-registry.md) §0。
- `default_version_id`：已发布正式版中 SemVer 最高的版本；作品页/发现/安装默认使用。没有正式版时为 `null`。
- `latest_version_id`：已发布版本中 SemVer 最高的版本（可能是预发布）；仅用于展示「最新版本」和选择器。
- 两者都由服务端在发布/撤回/隔离/切换预发布标记时自动重算，**没有手动设置接口**；作者不能指定默认版本。
- 保留 `archived_at`、`allow_fork`、`featured`、`published_at`。
- 旧 `recommended_version_id` 同批删除；不保留兼容读/双写（见 §7）。
- `takedown_action_id` 指向 `work_moderation_actions` 的最新有效记录（恢复后置空或保留历史，以 action 状态为准）。
- 转私事务内同时把 `issues_visibility` 置为 `internal`。
- 公开作品恢复公开时，Issues 不自动恢复公开。

### 4.2 `work_versions`

```sql
alter table work_versions
  add column prerelease boolean not null default false,
  add column license jsonb not null default '{"kind":"unspecified"}'::jsonb,
  add column license_source text not null default 'legacy'
    check (license_source in ('user','detected','manifest','default','legacy')),
  add column copyright jsonb not null default '{}'::jsonb,
  add column legal_detection jsonb not null default '{}'::jsonb,
  add column dist_sha256 text,
  add column dist_size bigint,
  add column manifest_sha256 text,
  add column dist_format text not null default 'tgz-v1',
  add column scan_state text not null default 'passed'
    check (scan_state in ('pending','passed','warned','blocked','quarantined')),
  add column scan_findings jsonb not null default '[]'::jsonb,
  add column scanned_at timestamptz;

-- 既有带 SemVer 预发布后缀的版本回填为预发布；其余按正式版处理。
update work_versions set prerelease = true
  where semver ~ '^[vV]?[0-9]+\.[0-9]+\.[0-9]+-';

create index if not exists work_versions_default_idx
  on work_versions (work_id, status, prerelease, published_at desc);

-- 版本状态新增 quarantined
alter table work_versions drop constraint work_versions_status_check;
alter table work_versions add constraint work_versions_status_check
  check (status in ('draft','validating','ready','published','withdrawn','quarantined'));
```

- `prerelease` 是发布元数据，不是内容：所有者可在创建或发布后修改；不参与内容不可变校验，但修改要写审计。
- `dist_sha256` / `dist_size` / `dist_format`：确定性 tarball；`manifest_sha256` 是版本清单摘要；`digest` 仍是文件清单摘要。
- 原型阶段允许破坏性迁移：旧 `package_sha256` / `package_filename` / `package_content_type` / `storage_prefix` 同批删除，不保留双写。
- `license` / `copyright` 是版本快照，发布后不可改；`legal_detection` 保存自动发现来源、证据文件与置信度，仅所有者/Agent 可见。
- 自动发现结果先写入 `ready` 版本，作者确认后发布；公开作品在低置信度或冲突未选择时必须确认，未确认不能公开；一旦手动选择，以 `licenseSource=user` 的声明为准。
- 原始 `LICENSE`/`NOTICE` 文件保留在文件清单中，平台不改写。
- 默认/最新指针由应用按 SemVer 优先级计算；不在数据库里做字符串排序，避免 `v1.10.0` 被排在 `v1.9.0` 前面。
- `quarantined` 版本：对外不可见、不可预览/下载；若被隔离的是 `default_version_id`，默认自动切到下一个最新正式版；没有正式版则作品公开面显示「暂无正式版本」。固定版本链接仍返回 `version_not_found`，不回退。
- 不可变触发器需允许状态 `published → quarantined → published/withdrawn`，且不阻止 `prerelease` 变化；`license`、`license_source`、`copyright`、`legal_detection` 在 `ready` 阶段可写，发布后加入不可变字段列表。
- 扫描历史建议独立表 `version_scans`，保留每次扫描的 scanner 版本与 findings；`work_versions` 只存最新汇总，便于列表查询。

### 4.3 `bookmarks`

```sql
alter table bookmarks drop column version_id;
-- 主键仍为 (user_id, work_id)
```

### 4.4 Issues

```sql
create table issues (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  number integer not null,
  author_id text not null references users(id) on delete cascade,
  title text not null,
  body text not null default '',
  state text not null default 'open' check (state in ('open','closed')),
  state_reason text check (state_reason in ('completed','not_planned','duplicate','invalid')),
  visibility text not null default 'public' check (visibility in ('public','internal')),
  locked boolean not null default false,
  version_context_id text references work_versions(id) on delete set null,
  fixed_version_id text references work_versions(id) on delete set null,
  closed_by text references users(id) on delete set null,
  closed_at timestamptz,
  edited_at timestamptz,
  deleted_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null,
  unique (work_id, number)
);

create table issue_comments (
  id text primary key,
  issue_id text not null references issues(id) on delete cascade,
  author_id text not null references users(id) on delete cascade,
  body text not null,
  created_at timestamptz not null,
  edited_at timestamptz,
  deleted_at timestamptz
);

create table issue_labels (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  name text not null,
  color text not null default 'ededed',
  description text not null default '',
  created_at timestamptz not null,
  unique (work_id, lower(name))
);

create table issue_label_links (
  issue_id text not null references issues(id) on delete cascade,
  label_id text not null references issue_labels(id) on delete cascade,
  primary key (issue_id, label_id)
);

create table issue_assignees (
  issue_id text not null references issues(id) on delete cascade,
  user_id text not null references users(id) on delete cascade,
  assigned_at timestamptz not null,
  primary key (issue_id, user_id)
);

create table issue_events (
  id text primary key,
  issue_id text not null references issues(id) on delete cascade,
  actor_id text references users(id) on delete set null,
  type text not null,             -- opened/closed/reopened/labeled/assigned/locked/...
  payload jsonb not null default '{}'::jsonb,
  created_at timestamptz not null
);
```

**索引：** `issues(work_id, state, number)`、`issues(work_id, visibility, updated_at desc)`、`issues(author_id, created_at desc)`、`issue_comments(issue_id, created_at)`、`issue_events(issue_id, created_at)`。

**编号并发：** `number` 必须按作品递增且不重复。实现时在插入事务内对 `works` 行加锁（`select ... for update`）后取 `max(number)+1`，或用「作品 + 编号」原子序列；不能只靠 `unique` 冲突重试，否则高并发下会频繁失败。

### 4.5 `reports`

```sql
create table reports (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  version_id text references work_versions(id) on delete set null,
  reporter_id text not null references users(id) on delete cascade,
  category text not null,          -- illegal/malware/privacy/copyright/...
  detail text not null,
  status text not null default 'open'
    check (status in ('open','reviewing','resolved','dismissed')),
  internal_reason text,
  resolution text,
  handled_by text references users(id) on delete set null,
  handled_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null
);
```

- 举报始终私密；提交者可看自己的状态；管理员队列读公开作品；私有作品举报需 break-glass。
- 举报处置不自动撤回/下架；下架也不自动关闭举报。

### 4.6 治理与申诉

```sql
create table work_moderation_actions (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  version_id text references work_versions(id) on delete set null,
  scope text not null check (scope in ('work','version')),
  action text not null check (action in ('takedown','restore','quarantine','restore_version')),
  category text not null default '',
  reason_internal text not null default '',
  reason_public text not null default '',
  actor_id text not null references users(id) on delete cascade,
  created_at timestamptz not null,
  revoked_at timestamptz,
  revoked_by text references users(id) on delete set null
);

create table work_appeals (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  action_id text not null references work_moderation_actions(id) on delete cascade,
  owner_id text not null references users(id) on delete cascade,
  message text not null,
  status text not null default 'open' check (status in ('open','accepted','rejected')),
  decision_reason text,
  decided_by text references users(id) on delete set null,
  decided_at timestamptz,
  created_at timestamptz not null
);
```

### 4.7 统计

见 §3.8.3。补充：

- `works.view_count` / `install_count` 由 worker 从日聚合累加或事务内递增；两者最终一致即可，页面显示「数据截至」。
- `analytics_events` 只保留 30 天；`analytics_seen` 按 `bucket_date` 清理。
- 统计表不含原始 IP、UA、Cookie、Bearer、私有来源 URL。

### 4.8 约束与索引

- `works(moderation_state, visibility, archived_at, published_at desc)`：发现流查询。
- `works(default_version_id)`：按默认版本关联/校验。
- `works(owner_id, lower(slug))`：包名唯一。
- `work_versions(work_id, status, prerelease, published_at desc)`：默认/最新版本计算。
- `works(owner_id, updated_at desc)`：我的作品。
- `bookmarks(user_id, created_at desc)`：收藏列表。
- `issues(work_id, state, updated_at desc)`：Issue 列表。
- `reports(status, created_at desc)`：举报队列。
- `notifications(user_id, created_at desc)`：站内通知。
- `upload_parts(upload_id, part_no)`：分片上传。
- `work_stats_daily(work_id, day)`：看板。

### 4.9 JSON 形状与枚举

| 字段 | 允许值/形状 | 说明 |
|---|---|---|
| `kind` | `skill / site / doc / prompt / mcp / plugin / bundle` | 自动识别或显式指定；`bundle` 不进入创建页 |
| `kindStatus` | `pending / resolved` | 首个版本分析前为 pending |
| `docSubtype` | `single / collection / null` | 仅 `kind=doc` |
| `preview.kind` | `web / document / collection / file` | 文档集用 collection，文件包用 file |
| `dist` | `{sha256,size,format}` | 确定性 tarball；`format=tgz-v1` |
| `moderation.state` | `clear / taken_down` | 作品级治理状态 |
| `license.kind` | `spdx / custom / all-rights-reserved / unspecified` | 默认 unspecified |
| `licenseSource` | `user / detected / manifest / default / legacy` | 最终声明来源；`user` 表示作者手动确认（冲突时优先） |

**`license`：**

```json
{
  "kind": "spdx",
  "id": "MIT",
  "name": "MIT License",
  "url": "https://spdx.org/licenses/MIT.html",
  "file": "LICENSE",
  "text": null
}
```

- `kind=spdx` 时 `id` 必须在内置 SPDX 列表中；`kind=custom` 时 `name` 必填，`text` 或 `file` 至少一个；`text` 上限 16 KiB。
- `all-rights-reserved` / `unspecified` 不带 SPDX ID；展示为「保留所有权利」/「未声明」。
- `licenseConflict: true` 表示结构化协议与包内协议文件不一致（以作者手动选择为准）。

**`copyright`：**

```json
{"holder": "林见", "years": "2020-2026", "notice": "© 2020-2026 林见", "files": ["LICENSE", "NOTICE"]}
```

- `holder` 1–200 字，`years` 1–40 字，`notice` 1–400 字；可由检测预填，作者可改。
- 多个持有人/多行通知全部存入 `legalDetection`，最终展示取作者确认的 `copyright`。

**`legalDetection`（所有者/Agent 可见）：**

```json
{
  "license": {
    "source": "license_file",
    "confidence": "high",
    "spdxId": "MIT",
    "evidence": ["LICENSE", "package.json"],
    "conflict": false
  },
  "copyright": {
    "source": "notice_file",
    "confidence": "high",
    "notices": ["© 2020-2026 林见"],
    "files": ["NOTICE"]
  }
}
```

**`legalDefaults`：** `{license, copyright}`，只用于预填新版本；不参与历史版本渲染。

### 4.10 对象与上传

```sql
create table blobs (
  sha256       text primary key,
  size         bigint not null,
  content_type text not null default 'application/octet-stream',
  ref_count    integer not null default 0,
  created_at   timestamptz not null
);

alter table uploads
  add column mode text not null default 'single'
    check (mode in ('single','multipart')),
  add column part_size bigint,
  add column part_count integer;

create table upload_parts (
  upload_id   text not null references uploads(id) on delete cascade,
  part_no     integer not null,
  size        bigint not null,
  sha256      text not null,
  storage_key text not null,
  uploaded_at timestamptz not null,
  primary key (upload_id, part_no)
);
```

- 所有内容写入 `blobs/sha256/<aa>/<bb>/<sha256>`；`blobs` 只做去重/引用计数/清理，不存业务可见性。
- 上传只产生临时分片；完成/校验后生成确定性 tarball 与 manifest，写 blobs，再创建版本。
- 单文件模式沿用现有 `uploads`；分片模式写 `upload_parts`；原始上传不长期保留。
- 过期、取消、失败的上传与分片由清理任务删除；分片摘要不符拒绝 `complete`。

### 4.11 通知

> P2 迁移 `0013` 创建（P1 已用 `0008–0012`；设计稿早期编号 0009 已废弃），与 `issues` 同批；P1 不建此表，避免跨迁移外键依赖。

```sql
create table notifications (
  id         text primary key,
  user_id    text not null references users(id) on delete cascade,
  type       text not null, -- issue_opened/issue_commented/issue_closed/takedown/restored/appeal_decided/quarantined
  work_id    text references works(id) on delete cascade,
  issue_id   text references issues(id) on delete cascade,
  actor_id   text references users(id) on delete set null,
  payload    jsonb not null default '{}'::jsonb,
  read_at    timestamptz,
  created_at timestamptz not null
);
create index notifications_user_idx on notifications (user_id, created_at desc);
```

首版只做站内通知，不发邮件/短信；通知内容不含举报人身份、私有来源或凭据。

### 4.12 迁移执行顺序

1. **P1 / 0008：** 新增 `works.*`、`work_versions.*`（含 `dist_*`）、`blobs`、`uploads` 扩展、`upload_parts`、`work_slug_aliases`、治理/申诉表、`analytics_events` / `analytics_seen`。
2. 回填 `prerelease`、`kind_source`、`doc_subtype`、`license/copyright`、`slug`（拼音 + 去重）；把现有版本文件生成确定性 tarball + manifest，写入 `blobs`。
3. 计算并写入 `default_version_id` / `latest_version_id`；**同批删除** `recommended_version_id`、旧审批路径与旧包字段。
4. 将 `works.slug` 置 `not null`，加唯一索引与外键。
5. **P2 / 0013：** 创建 `issues`、`reports`、`notifications`；旧 `feedback` 在同一批迁移 report 后删除，不保留兼容端点。
6. **P3 / 0010：** 创建日聚合表（`work_stats_daily` / `work_version_stats_daily`）；原始事件已在 0008 采集，统计从上线日开始，不回填历史。
7. 迁移旧 `versions/<verId>/...` 对象到 blobs 后删除旧前缀；不做双写/双读。

---

## 5. API 与 MCP

### 5.1 HTTP 变更概览

| 方法 | 路径 | 变化 |
|---|---|---|
| POST | `/api/works` | 创建私有作品；标题+上传即可，`kind` 可选；不传则为 pending，上传后自动识别；自动生成 `slug`/`packageName` |
| PATCH | `/api/works/{workId}` | `visibility` 改为立即生效，返回 200；新增 `issuesEnabled`、`issuesVisibility`、`allowDownload`、`showInstallCount`、`slug`（仅首次发布前可改，之后 409）、`kind`/`docSubtype`（发布后修改需二次确认并审计）、`legalDefaults`；**移除 `recommendedVersionId`**，发送该字段返回 `400 field_removed` |
| GET | `/api/works` | 返回所有公开、未下架作品（含仅预发布、无可用版本的作品）；支持 `includeArchived` / `state` 过滤；不再要求存在默认版本；归档作品带 `archived`；下架作品不返回 |
| GET | `/api/works/{workId}` | 新增 `state` / `archivedAt` / `moderation` / `stats` / `defaultVersionId` / `latestVersion` / `kindStatus` / `kindSource` / `docSubtype` / `license` / `copyright` / `licenseConflict` / `licenseSource`；未传 `version` 时返回默认正式版；只有预发布或没有可用版本时 `version:null` 且需要手动选择；下架对非 owner 返回 410；归档仍 200 |
| GET | `/api/packages/{owner}/{slug}` | 包元数据、latest/next、版本列表，新增 |
| GET | `/api/packages/availability?slug=` | 首次发布前检查 slug 可用性，返回建议，新增 |
| GET | `/api/packages/{owner}/{slug}/{versionOrTag}` | 解析精确版本或 `latest`/`next`，新增 |
| GET | `/api/packages/{owner}/{slug}/{version}/dist` | 获取固定版本的**确定性 tarball**（票据），新增 |
| GET | `/api/registry/.well-known` | Registry 协议/实例发现，新增 |
| GET | `/api/registry/catalog?cursor=&since=` | 公开包增量目录，供镜像同步，新增 |
| GET | `/api/registry/packages/{owner}/{slug}` | 只读 packument（含 dist-tags），新增 |
| GET | `/api/registry/packages/{owner}/{slug}/{versionOrTag}` | 只读 manifest，新增 |
| GET | `/api/registry/packages/{owner}/{slug}/{version}/dist` | 只读 tarball，新增 |
| GET | `/api/registry/packages/{owner}/{slug}/{version}/files/{path}` | 只读预览文件，新增 |
| GET | `/api/works/{workId}/versions` | 版本摘要新增 `prerelease`、`isDefault`、`isLatest`、`license`、`copyright`、`dist`；按 SemVer 倒序，预发布带徽标 |
| POST | `/api/works/{workId}/versions` | multipart 新增 `prerelease?`、`license?`、`copyright?`；省略时按 semver 后缀推导并自动发现协议/版权；返回 `kind`、`kindStatus`、`kindSource`、`kindConfidence`、`docSubtype`、`license`、`copyright`、`licenseConflict`、`licenseSource`、`legalDetection`、`dist` |
| PATCH | `/api/works/{workId}/versions/{versionId}` | 新增 `{prerelease, license, copyright}`；发布前可确认/覆盖自动发现结果，发布后仅允许 `prerelease` 等发布元数据，法务字段不可改 |
| POST | `/api/works/{workId}/versions/{versionId}/publish` | 发布成功即自动重算 default/latest；响应返回 `defaultVersionId`、`latestVersionId` |
| POST | `/api/works/{workId}/versions/{versionId}/withdraw` | 撤回后自动重算 default/latest；固定版本链接仍 `version_not_found`，不回退 |
| POST | `/api/works/{workId}/archive` | 不再撤销票据；返回更新后的 WorkCard；归档后写操作 409 |
| POST | `/api/works/{workId}/unarchive` | 返回 WorkCard |
| PUT | `/api/works/{workId}/bookmark` | 请求体可省略；忽略 versionId；返回 `{bookmarked:true}` |
| DELETE | `/api/works/{workId}/bookmark` | 不变 |
| GET | `/api/me/bookmarks` | 返回作品级收藏 + 状态；去掉 versionStatus/readable 的版本语义 |
| GET | `/api/users/{userId}/works` | 返回作者全部公开作品（含仅预发布/无可用版本），与发现流同口径；仅预发布带「仅预发布」徽标、无默认安装 |
| GET | `/api/admin/overview` | 计数改为待处理举报/申诉/隔离/失败作业/活跃成员；默认不再统计首次公开审批 |
| GET | `/api/admin/works` | 范围扩为「公开 + 已下架」；不含从未公开的私有作品 |
| POST | `/api/admin/works/{workId}/takedown` | 直接下架，新增 |
| POST | `/api/admin/works/{workId}/restore` | 恢复，新增 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/takedown` | 单版隔离/撤回，新增 |
| POST | `/api/admin/works/{workId}/versions/{versionId}/restore` | 恢复单版，新增 |
| POST | `/api/works/{workId}/appeals` | 所有者申诉，新增 |
| GET | `/api/me/appeals` | 我的申诉列表，新增 |
| GET | `/api/works/{workId}/moderation` | 所有者查看下架/隔离状态与理由摘要，新增 |
| GET | `/api/admin/appeals` | 申诉队列，新增 |
| POST | `/api/admin/appeals/{id}/decide` | 管理员处理申诉，新增 |
| GET/POST | `/api/works/{workId}/issues` | 列表/新建 Issue，新增 |
| GET/PATCH | `/api/works/{workId}/issues/{number}` | 详情/编辑/关闭/重开/锁定，新增 |
| POST | `/api/issues/{id}/comments` | 评论，新增 |
| PATCH/DELETE | `/api/issues/{id}/comments/{commentId}` | 编辑/软删除，新增 |
| GET/POST | `/api/works/{workId}/labels` | 标签列表/新建，新增 |
| PATCH/DELETE | `/api/works/{workId}/labels/{labelId}` | 标签编辑/删除，新增 |
| POST | `/api/works/{workId}/reports` | 举报，新增；替代 `feedback.kind=report` |
| GET | `/api/me/reports` | 我提交的举报状态，新增 |
| GET | `/api/admin/reports` | 举报队列（不含私有全文），新增 |
| POST | `/api/admin/reports/{id}/dismiss` | 管理员处置举报，新增 |
| GET | `/api/admin/moderation` | 下架/隔离/申诉总览，新增 |
| GET | `/api/admin/registry` | 公开包 dist/Registry 健康与 purge 状态；P2 加镜像同步，新增 |
| GET | `/api/me/notifications` | 站内通知列表，新增 |
| POST | `/api/me/notifications/read` | 标记通知已读，新增 |
| GET | `/api/me/analytics?range=7d/30d/90d` | 创作者看板，新增 |
| GET | `/api/works/{workId}/analytics?range=` | 单作品看板，新增 |
| GET | `/api/works/{workId}/stats` | 公开聚合（安装、点赞、收藏、Fork、Issue 数），新增 |
| GET | `/api/licenses` | 内置 SPDX/CC 常用协议列表与离线文本链接，新增 |
| POST | `/api/approvals/*` | 保留供 `manual` 模式使用；默认路径不再产生审批 |

**作品卡新增字段：**

```json
{
  "id": "wk_...",
  "packageName": "@linjian/weekly-notes",
  "kind": "doc",
  "kindStatus": "resolved",
  "kindSource": "auto",
  "docSubtype": "collection",
  "visibility": "public",
  "state": "archived",
  "archived": true,
  "archivedAt": "2026-11-30T10:00:00Z",
  "moderation": {"state": "clear"},
  "defaultVersionId": "ver_...",
  "latestVersion": {"id": "ver_...", "semver": "v1.10.0-rc.1", "prerelease": true},
  "issues": {"enabled": true, "visibility": "public", "openCount": 3},
  "license": {"kind": "spdx", "id": "MIT", "name": "MIT License", "file": "LICENSE"},
  "copyright": {"holder": "林见", "years": "2020-2026", "notice": "© 2020-2026 林见"},
  "licenseConflict": false,
  "licenseSource": "user",
  "stats": {"views": 1200, "installs": 87, "likes": 32, "bookmarks": 18, "forks": 4},
  "capabilities": {"canFork": true, "canEdit": false, "canPublish": false, "canArchive": false, "canManageIssues": false}
}
```

> `stats.views` 只对 owner/管理员返回；公开接口返回 `views: null` 或省略。
> `defaultVersionId` 为 `null` 表示没有正式版；此时 `latestVersion` 可能仍是预发布，详情页不自动选择版本。
> `VersionSummary` / `VersionView` 新增 `prerelease`、`license`、`copyright`、`licenseConflict`、`licenseSource`、`dist {sha256,size,format}`；版本列表额外返回 `isDefault` / `isLatest`（服务端按 SemVer 计算）。旧 `packageSha256`/原始包下载字段同批删除。
> 包引用 `@owner/slug@version` 与内部 `wk_`/`ver_` ID 等价；公开视图同时返回 `packageName`。
> `license` / `copyright` 取默认版本的快照；每个版本详情返回自己的声明，历史版本不被后续修改覆盖。

**Issue 列表响应：**

```json
{
  "items": [
    {
      "id": "iss_...", "number": 12, "title": "...", "state": "open",
      "author": {"id": "usr_...", "displayName": "明镜"},
      "labels": [{"name": "bug", "color": "d73a4a"}],
      "assignees": [],
      "commentCount": 3, "visibility": "public",
      "versionContextId": "ver_...",
      "createdAt": "...", "updatedAt": "..."
    }
  ],
  "nextCursor": "..."
}
```

### 5.2 MCP 工具变更

**新增：**

- `yaji_archive_work` / `yaji_unarchive_work`（owner）
- `yaji_set_work_settings`（issues/visibility/download/fork 等，owner）
- `yaji_set_work_kind`（owner；修正自动识别的类型/文档集子形态）
- `yaji_set_work_legal_defaults` / `yaji_set_version_legal`（owner；确认版权与协议，发布后只读）
- `yaji_list_licenses`（内置 SPDX/CC 协议列表）
- `yaji_list_notifications` / `yaji_mark_notification_read`（站内通知）
- `yaji_list_my_reports` / `yaji_list_my_appeals`（提交者/所有者查询）
- `yaji_set_version_prerelease`（owner；切换正式/预发布并重算默认版本）
- `yaji_list_issues` / `yaji_get_issue` / `yaji_create_issue` / `yaji_comment_issue` / `yaji_update_issue`（feedback scope）
- `yaji_submit_report`（feedback scope）
- `yaji_get_work_analytics` / `yaji_get_work_stats`
- `yaji_get_package` / `yaji_resolve_package`（按 `@owner/slug@versionOrTag` 解析）
- `yaji_admin_takedown_work` / `yaji_admin_restore_work`
- `yaji_list_appeals` / `yaji_decide_appeal`（admin）
- `yaji_list_reports` 保留（治理举报队列）；不再新增同名工具

**修改：**

- `yaji_bookmark_version` → `yaji_bookmark_work`；原型阶段不保留旧名别名。
- `yaji_set_work_visibility`：不再返回 `202`，直接返回公开后的 WorkCard。
- `yaji_create_version`：接受 `prerelease`、`license`、`copyright`；自动识别/校验 `kind` 并返回 `kindStatus`/`kindSource`/`kindConfidence`/`docSubtype`、`license`/`licenseSource`/`copyright`/`licenseConflict`/`legalDetection`；`yaji_publish_version` 返回 `defaultVersionId` / `latestVersionId`，不再需要「设置推荐版本」。
- `yaji_submit_feedback`：拆成 `yaji_create_issue` 与 `yaji_submit_report`；P2 已删除旧工具（不保留按 `kind` 映射的兼容版本）。
- `yaji_withdraw_version` 不变；撤回/隔离后自动重算默认版本；新增 `yaji_admin_takedown_version`（可选）。
- 审批类工具（`yaji_list_pending_approvals`、`yaji_approve_action`、`yaji_deny_action`）只在 `manual` 模式使用，默认工具的 `nextSteps` 不再引导首次公开审批。

**工具语义：**

- 任何写工具返回 `{id, state, nextSteps}`；下架/恢复返回 `moderationActionId`。
- 读工具（`yaji_get_work`、`yaji_list_versions`、`yaji_get_package`、`yaji_resolve_package`）返回 `packageName`、`defaultVersionId`、`latestVersion`、版本的 `prerelease`、`kindStatus`、`kindSource`、`docSubtype`、`license`、`copyright`、`licenseConflict`、`licenseSource`；`yaji_get_work` 接受 `packageRef`。
- 统计数据只返回聚合，不返回访客标识。
- 下架工具必须要求 `reason` 与 `category`，并在结果中返回 `auditId`。

### 5.3 不提供兼容层（原型阶段）

按 §1.6，本阶段不维护旧客户端兼容：

- `recommendedVersionId`、`visibleVersionId` 直接删除；旧请求返回 `400 field_removed`，不双写。
- 收藏只接受作品级；旧 `versionId` 请求体视为无效/忽略，不保留版本收藏语义。
- 旧 `feedback` 端点在 P2 被 Issues/Reports 替换并删除，不做兼容映射。
- 首次公开不再返回 `202`；旧客户端不保证理解 200 响应。
- 下载从“原始上传包”切换为“确定性 tarball”，字段与路由同批替换。
- 旧 `versions/<verId>/...` 对象迁移后删除，不保留双读路径。
- Web、MCP、HTTP、测试、文档同批发布；旧客户端失效属于接受范围。

### 5.4 错误码与通用约定

新增错误码（HTTP 状态以括号标注）：

| 错误码 | 含义 |
|---|---|
| `slug_taken` (409) | 同 owner 下 slug 已被占用，返回可用建议 |
| `slug_locked` (409) | 首次发布后尝试改 slug |
| `kind_mismatch` (409) | 版本检测类型与作品类型强冲突 |
| `kind_pending` (409) | 作品类型尚未解析，不能公开 |
| `legal_confirmation_required` (409) | 协议/版权冲突或低置信度，公开发布前未确认 |
| `license_conflict` (409) | 结构化协议与包内协议文件不一致且未确认 |
| `invalid_license` (400) | SPDX ID / 自定义协议字段不合法 |
| `no_stable_version` (404) | `@latest` 无正式版 |
| `no_prerelease` (404) | `@next` 无预发布 |
| `version_not_found` (404) | 固定版本不存在/已撤回/隔离；绝不回退 |
| `work_archived` (409) | 归档作品上的写操作 |
| `work_taken_down` (410/404) | 作品已下架；公开面按实例配置返回 410 或 404 |
| `work_quarantined` (409) | 版本被隔离，不能预览/下载/发布 |
| `field_removed` (400) | 旧客户端发送 `recommendedVersionId` 等已移除字段 |
| `issue_locked` (409) | Issue 已锁定，不能评论 |
| `report_not_open` (409) | 举报已关闭，不能重复处置 |
| `upload_incomplete` (409) | 分片未齐或 `complete` 前状态不对 |
| `upload_part_mismatch` (400) | 分片大小/摘要不匹配 |
| `upload_expired` (409) | 上传会话已过期 |

- 错误响应保持现有 `{"error":{"code","message","details","operationId"}}`；`details` 可含候选协议、可用 slug、冲突证据文件。
- 写请求沿用 `Idempotency-Key`；发布、下架、归档、Fork、Issue 写操作必须支持重放；同一键不同请求体返回 `409 idempotency_conflict`。
- 列表分页沿用不透明游标；Issue、版本、审核队列默认 20–50 条。
- Web 详情请求带 `X-Yaji-Surface: web` 用于浏览统计；MCP/Agent 请求不带，不计浏览。
- 包解析接受 `@owner/slug@versionOrTag` 与内部 `wk_`/`ver_` ID；`@` 在 API 路径中用 `{owner}/{slug}` 表示。

### 5.5 上传与分片传输

作品包上传是主入口，但不再只有单次 PUT：

| 模式 | 端点 | 说明 |
|---|---|---|
| 单文件小包 | `POST /api/transfers/uploads` → `PUT /api/transfers/uploads/{uploadId}?token=` | 现有路径；适合 ≤ 10 MiB |
| 分片/续传 | `POST /api/transfers/uploads` `{mode:"multipart",partSize}` → `PUT .../parts/{n}` → `POST .../complete` | 适合网页包、文档集、较大 Skill；支持断点 |
| 状态查询 | `GET /api/transfers/uploads/{uploadId}` | 返回已收分片、摘要、过期时间 |
| Agent | `yaji_create_upload` / `yaji_upload_part` / `yaji_complete_upload` | 与 HTTP 同一票据和幂等语义 |

- `POST` 请求：`{filename,size,sha256,mode?,partSize?}`；响应返回 `uploadId`、模式、分片列表或单一 PUT 地址、过期时间。
- 每片带 SHA-256 校验；`complete` 校验总大小、总摘要、分片连续性；成功后生成 `uploaded` 状态，供 `create_version` 使用。
- Web 文件夹上传由前端打包 ZIP，再走单文件/分片；不能把浏览器直连对象存储作为权限边界。
- 临时对象过期清理；失败/取消可重试；同一 `Idempotency-Key` 不重复写成功审计。
- Git 导入保持现有适配器；OCI 兼容端点不在 P1，内部可先采用 content-addressed blob + manifest。

### 5.6 MCP scope 与动作映射

| Scope | 允许动作 |
|---|---|
| `yaji:read` | 搜索/读取作品、版本、包、Issue 公开内容、统计聚合 |
| `yaji:social` | 点赞、收藏、Fork |
| `yaji:feedback` | 创建/评论/关闭 Issue、提交举报、读取自己相关队列 |
| `yaji:publish` | 创建作品、上传、创建/发布/撤回版本、归档、设置版权协议与类型、Issue 管理 |
| `yaji:admin` | 下架/恢复、隔离、举报处置、申诉处理、审计、成员管理 |

- Agent 委托不能超过委托人权限；`yaji:admin` 只授予管理员且需显式同意。
- 每个写工具返回 `{id, state, nextSteps, auditId?}`；读工具返回稳定 ID、包引用、版本、摘要与协议，不返回私有来源或凭据。
- Web 与 MCP 共用同一 Go 业务动作；不允许只在 Web 成功的状态变更。
- **MCP 是 Agent 的默认入口，不是 Web 的附属 API。** 所有所有者/管理员功能都必须有工具；失败时返回可执行 `nextSteps`，不得要求「请到网页继续」。

---

## 6. Web 交互

**Web 是人类的默认入口，不是 Agent 流程的必经步骤。** 优先级依次是：立即体验/预览 → 发现与分享 → 社交互动 → 创作者运营 → 后台治理。页面不应先把用户挡在表单、类型选择或审批状态前。

### 6.1 发现流

- 归档作品：显示「已归档」徽标；默认包含，排序低于活跃作品；筛选栏加「隐藏已归档」。
- 下架作品：完全不出现。
- 所有公开作品都可被发现：只有预发布的作品显示「仅预发布」徽标，卡片不直接提供安装；没有任何可用版本的作品显示「暂无可用版本」。两者点击进入详情后再选择或查看空状态。
- 有正式版的作品：卡片使用 `defaultVersionId`；若同时存在更新的预发布，显示「有预发布版本」小徽标，但主操作仍指向正式版。
- 卡片统计：点赞、收藏、安装量（聚合）；浏览量不显示。
- 公开作品首次公开后立即出现，无需刷新审批状态。

### 6.2 作品详情

- **默认版本：** 未指定 `version` 时打开 `defaultVersionId`；若最新版本是预发布，顶部显示「最新版本 vX 为预发布，默认提供 vY 正式版」。
- **类型：** 页头显示自动识别的类型徽标（如「文档集 · 12 个文件」）；文档集先展示主文档或生成目录，文件包只展示文件清单/下载。
- **包引用：** 页头/操作卡可复制 `@owner/slug@version`；安装/分享指引使用精确版本，不使用 `latest`/`next`。
- **版权与协议：** 版本信息区显示「© 2020–2026 林见 · MIT」；点击查看协议全文/链接或自定义协议；下载包保留原始 `LICENSE`/`NOTICE`；未声明时显示「未声明 · 默认保留所有权利」；包内文件与作者声明不一致时显示「包内 LICENSE 与声明不同」提示，以作者选择为准。Fork 对话框展示源协议，限制性协议给出提示。
- **只有预发布：** 不自动选择版本；显示「尚无正式版本」与最新预发布摘要，用户必须在版本选择器中手动选择并确认后才能安装/获取。
- **没有任何可用版本：** 全部版本已撤回或隔离时，显示「暂无可用版本」，不提供安装/获取；作品仍可按公开状态被发现。
- **预发布选择：** 版本选择器按 SemVer 从高到低排列，预发布带「预发布」徽标；选中后展示警示条，主按钮改为「安装预发布版本 vX」，点击后二次确认；分享链接始终带固定版本。
- **归档：** 顶部徽标 + 只读提示；主操作（安装/复制/预览）保留；点赞、收藏、Fork、分享、Issues 阅读保留；「反馈」按钮改为「查看 Issues」；不显示编辑/发版入口。
- **下架：** 非 owner 显示 410 页面（通用文案 + 返回发现）；owner 显示下架通知、分类、内部理由摘要、申诉入口；内容只读。
- **Issues：** 新增独立区块/标签页，显示 open/closed 计数、列表、筛选（状态/标签/作者）、新建入口（登录）；详情页支持评论、关闭/重开、锁定、标签、指派。
- **收藏：** 点击只传 workId；提示「已收藏作品」而不是「已收藏版本」。
- **统计：** 安装量显示在操作卡或信息区；浏览量只在 owner 查看时显示。

### 6.3 Studio

- 移除「首次公开审批」卡片与 `202` 处理；公开按钮一次生效，成功后提示「已公开」。
- 发布版本表单新增「预发布版本」复选框：semver 带预发布后缀时默认勾选；提交后服务端按 `prerelease` 决定是否参与默认版本。
- 创建页不出现类型下拉；上传后显示「已识别为：文档集/网页/Skill/…」，提供「修改」；歧义时只问一个二选一问题。
- 上传后自动展示「版权与协议」卡片：检测到的 SPDX/自定义协议、证据文件、版权行；作者可「使用检测结果 / 修改 / 未声明」。
- 清单与 `LICENSE` 冲突时并列展示候选，不自动选择；**作者手动选择为最终结果**，即使与包内文件不同；未选择时公开作品发布前必须确认。
- 作品设置可保存「版权与协议默认值」，只预填后续版本，不改变历史版本。
- 展示自动生成的包名 `@owner/slug`；中文标题按拼音生成（如 `zhou-bao-su-xie`），同 owner 冲突自动加 `-2` 等后缀；作者可在**首次发布前**修改，首次发布后只读。
- 文档集维护页可指定主文档（README/index），不指定也允许发布；文件包只提供下载，不提供网页/文档预览。
- 版本列表显示「正式/预发布」「默认版本」「最新版本」徽标；不提供「设为推荐版本」下拉或按钮。
- 发布成功提示区分：「已发布为默认版本 vX」与「已发布为预发布 vX，默认版本仍为 vY」；同时显示可复制的 `@owner/slug@vX`。
- 新增「作品设置」：Issues 开关/可见性、允许 Fork、允许下载、公开安装量、归档/解档。
- 归档作品进入维护页时整体只读：表单禁用，顶部提示「先解档」；仅保留解档/删除。
- 新增「Issues」待办页签，替代「质量反馈」；「我提交的」改为 Issues + 举报两个列表。
- 新增「运营」页签：浏览/安装趋势、版本分布、来源 Top、导出（P1）。

### 6.4 管理后台

**默认没有“首次公开审批”队列。** 只有实例开启 `manual` 时才显示审批队列；其余审核工作转为事后的举报/扫描/申诉/下架。

- 「内容治理」页：公开作品 + 已下架作品列表；下架/恢复、单版隔离/恢复、申诉入口；不显示从未公开的私有作品。
- 「举报」页（P2）：私密举报队列；可查看被举报的公开版本、内部理由、处置结果；不展示私有全文。
- 「申诉」页：待处理申诉、证据、接受/拒绝；接受恢复作品，拒绝维持并通知。
- 「隔离」页：扫描/人工隔离的版本；恢复、撤回或升级为作品下架。
- 「精选」：仅公开且有可用正式版的作品；与下架/隔离互斥。
- 「成员/审计」：停用/恢复成员、按管理员/动作/作品筛选；高风险动作必须带理由。
- 「存储/Registry」（P1 只读健康）：blob/dist 摘要、Registry 可用性、takedown purge 状态；镜像同步状态在 P2。
- 总览计数：待处理举报、待处理申诉、隔离版本、失败作业、活跃成员、镜像同步失败（P2）；不再默认统计待审批。

**后台业务流程：**

| 场景 | 入口 | 管理员动作 | 结果 |
|---|---|---|---|
| 公开作品被举报 | 举报队列 | 查看公开版本 → 下架 / 驳回 | 下架立即生效；审计 + 通知 + 可申诉；驳回需内部理由 |
| 扫描命中恶意内容 | 隔离队列 | 恢复 / 撤回版本 / 下架作品 | 版本或作品停止分发；作者收到状态 |
| 版权/隐私投诉 | 举报/法务通道 | 下架作品或版本；保留证据 | 不做法务裁决；记录分类与公开通知 |
| 作者申诉 | 申诉队列 | 接受（恢复）/ 拒绝（维持） | 恢复回下架前状态；拒绝写明理由 |
| 日常巡检 | 公开+已下架列表 | 精选 / 下架 | 只动治理状态，不改作者内容 |
| 实例开启 manual | 审批队列 | 批准/拒绝首次公开 | 默认不存在；不影响管理员下架 |
| 成员违规 | 成员页 | 停用/恢复 | 撤销会话/令牌；作品不自动删除 |
| Issue 违规内容（P2） | Issue 举报/后台 | 隐藏/删除内容、锁定讨论 | 审计；不替作者做产品决策 |
| 存储/镜像异常 | 健康页 | purge/重试同步（P2） | 不暴露私有内容；记录审计 |

**边界：**

- 管理员不能编辑标题/简介/标签/可见性/默认版本/类型/版权协议，不能转移所有权。
- 私有作品只在举报/申诉/法务 break-glass 下可见，限目标、限时、审计、通知。
- 下架默认直接生效，不需要第二人审批；可选双人审批配置只影响下架，不影响作者日常操作。
- 举报/申诉处置不自动删除作品；删除仍由所有者发起（法务保留另计）。
- 所有后台动作必须有理由、操作者、目标、结果；审计页可追溯。

### 6.5 收藏 / Issues / 统计页面

- 收藏页：作品卡 + 状态徽标（归档/下架/不可读），不再显示「收藏版本已撤回」。
- Issues 详情独立路由：`/works/$workId/issues/$number`，支持匿名只读公开 Issue。
- 统计：`/studio/analytics` 账户级；`/studio/works/$workId/analytics` 作品级。

### 6.6 文案状态表

| 状态 | 文案 | 颜色/组件 |
|---|---|---|
| 公开 | 公开 | 默认 |
| 私有 | 私有 | outline |
| 已归档 | 已归档 · 只读 | secondary + 说明 |
| 已下架 | 已下架 | destructive（仅 owner 可见详情） |
| 隔离 | 该版本已暂停分发 | warning |
| 已撤回 | 已撤回 | outline |
| 正式版本 | 正式版 | secondary |
| 预发布 | 预发布 · 需手动选择 | warning |
| 默认版本 | 默认安装 | 强调 |
| 尚无正式版 | 尚无正式版，请选择预发布 | warning |
| 统计为空 | 统计自 … 起 | muted |

### 6.7 用词与文案

| 场景 | 用词 |
|---|---|
| 导航、按钮、空状态 | 作品、发布作品、作品详情、我的作品、归档/下架作品 |
| 需要强调可安装/可解析身份 | 作品包、`@owner/slug` |
| 下载、摘要、存储、对象 | 版本制品、文件包 |
| Agent/API/MCP | `package`、`version`、`artifact`（英文技术标识） |
| 错误提示 | 「作品包校验失败」「作品包超过 10 MiB」「保存作品包失败」 |

- 不在用户界面使用「制品校验失败」「发布制品」「制品详情」；技术日志和内部字段可以保留 `artifact`。
- 代码标识 `work`/`artifact` 不随文案改名；API 路径和 MCP 工具保持稳定。
- 「作品」不用于指代 tarball 字节；「制品」不用于指代作品实体。

### 6.8 路由清单

| 路由 | 页面/职责 |
|---|---|
| `/` | 发现流；`?view=following` 关注流 |
| `/works/$workId` | 作品详情；`?version=` 固定版本 |
| `/works/$workId/issues` | Issue 列表（公开/内部按权限） |
| `/works/$workId/issues/$number` | Issue 详情与评论 |
| `/users/$userId` | 用户空间 |
| `/studio` | 创作者工作台 |
| `/studio/works/$workId` | 作品维护、版本、设置、版权协议 |
| `/studio/works/$workId/analytics` | 单作品运营看板 |
| `/studio/analytics` | 账户级运营看板 |
| `/admin` | 管理总览 |
| `/admin/content` | 内容治理（公开+已下架） |
| `/admin/moderation` | 下架/隔离/申诉 |
| `/admin/reports` | 举报队列 |
| `/admin/members` | 成员 |
| `/admin/audit` | 审计 |
| `/connect` | Agent 接入 |

- 下架对非 owner 显示 410 页面；归档显示只读徽标；仅预发布/无可用版本在详情页给空状态。
- 路由与查询参数保持可分享；固定版本链接不随默认版本变化。

---

## 7. 迁移与清理

### 7.1 原型阶段迁移策略：破坏性、单轨

当前没有正式上线，采用**破坏性迁移**，不做 expand-migrate-contract：

1. 直接新增新表/新列，替换旧字段，删除旧路由/旧表；不保留双写和兼容读。
2. Web/MCP/HTTP/测试/文档同批更新；旧客户端不保证可用。
3. 开发数据库可直接重建、重新 seed；存量迁移脚本只需保证空库 + 开发夹具可执行。
4. 迁移仍要幂等、可 dry-run、在事务中执行；GA 前再做一次迁移基线冻结。
5. 旧对象（`versions/<verId>/...`）迁移到 blobs 后删除，不保留双读。

单实例、无生产数据是这一策略成立的前提；正式上线前必须重新评估。

### 7.2 数据回填

| 数据 | 处理 |
|---|---|
| `works` 新列 | 默认 `moderation_state='clear'`、`issues_enabled=true`、`issues_visibility` 按可见性回填（public→public，private→internal）、`allow_download=true`、计数 0；`default_version_id` / `latest_version_id` 由回填任务计算 |
| `work_versions.prerelease` | 旧版本按是否带 SemVer 预发布后缀回填；之后由发布表单/所有者显式控制 |
| `works.slug` | 回填：ASCII 标题直接 slugify；中文标题经离线拼音词典转写；同 owner 内做重名检测（冲突加 `-2` 等后缀）；`slug_locked_at` 对已有发布版本置为首次发布时间；回填后置 `not null` 并加唯一索引；如需改 slug，走别名表并通知 |
| `works.kind` / `kindSource` / `docSubtype` | 已有作品 `kind_source='legacy'`；已有 `doc` 且多文件且无预览入口的回填为 `doc_subtype='collection'`；新作品 `kind` 可为空，首个版本分析后写入 |
| `works.legal_defaults` | 初始为空；作者在设置页保存后用于预填新版本 |
| `work_versions.license` / `licenseSource` / `copyright` / `legal_detection` | 旧版本回填 `license={kind:"unspecified"}`、`license_source='legacy'`、`copyright={}`、`legal_detection={}`；不追溯自动发现，新上传时自动检测；原始 `LICENSE`/`NOTICE` 文件保留 |
| 默认/最新版本 | 按 SemVer 重算：`latest` = 已发布中最高；`default` = 已发布正式版中最高；指针迁移后直接替换旧推荐字段 |
| 旧 `recommended_version_id` | 同批删除外键与列；不做双写/兼容读；旧客户端直接失效 |
| 只有预发布的公开作品 | 重算后 `default_version_id` 为 `null`；**保留在发现流**并带「仅预发布」徽标；详情需手动选择预发布；列出清单提示所有者可补发正式版 |
| 无可用版本的公开作品 | 全部版本撤回/隔离后仍保留公开与实际发现资格；卡片显示「暂无可用版本」，详情不自动选择版本 |
| 归档作品 | 本批归档功能（`0007`、`work_lifecycle.go`）尚未提交发布，预计无存量；若已有部署，迁移时把既有归档作品先转为私有，避免静默暴露，并在 Studio 提示所有者可重新公开；新归档语义从本次发布起生效 |
| 待审批首次公开 | 删除旧 pending；不自动公开；manual 模式重新审批；默认流程直接公开 |
| 管理员撤回审批 | 删除旧 pending；新流程直接下架/隔离，不再走审批 |
| `bookmarks` | 同批删除 `version_id`；无需回填 |
| `feedback quality` | 迁移为 `issues`：按作品生成 `number`（按 `created_at` 排序）、`version_context_id`、状态映射、`resolution_explanation` 转关闭评论 |
| `feedback report` | 迁移为 `reports`：保留分类（默认 `other`）、内部理由、状态 |
| 旧 `feedback` 表 | P2 同批替换并删除；不保留兼容端点 |
| 存储/tarball | 旧版本文件生成确定性 tarball + manifest，写 `blobs`；校验后删除 `versions/<verId>/...`；旧 `package_sha256`/`package_filename`/`package_content_type`/`storage_prefix` 同批删除 |
| 统计 | 不回填历史，页面标注起始日期 |

**回填 SQL 草案（Issue）：**

```sql
-- 迁移时按作品可见性决定 Issues 可见性；私有作品的 Issue 不能公开。
with ranked as (
  select f.*, w.visibility,
         row_number() over (partition by f.work_id order by f.created_at) as rn
  from feedback f join works w on w.id = f.work_id
  where f.kind = 'quality'
)
insert into issues(id, work_id, number, author_id, title, body, state, state_reason,
                   visibility, version_context_id, fixed_version_id, closed_at, created_at, updated_at)
select 'iss_' || substr(md5(id), 1, 20), work_id, rn, reporter_id, title,
       '**预期**\n' || expected || '\n\n**实际**\n' || actual || '\n\n**环境**\n' || environment,
       case when status = 'open' or status = 'tracking' then 'open' else 'closed' end,
       case when status = 'resolved' then 'completed'
            when status = 'dismissed' then 'not_planned' else null end,
       case when visibility = 'public' then 'public' else 'internal' end,
       version_id, fixed_version_id, resolved_at, created_at, updated_at
from ranked;
```

> 真实迁移需处理 ID 冲突、空标题、超长正文、作品私有/公开的 Issues 可见性；迁移脚本应幂等并有 dry-run。

**版本指针回填顺序：** 先加 `prerelease` 并按 semver 后缀回填；再按 SemVer 计算每个作品的 `latest_version_id` 与 `default_version_id`；计算失败即迁移失败，不保留旧推荐字段兜底。

### 7.3 行为迁移

- **公开：** 旧 `202` 客户端改为 200；Web 的审批卡片删除。
- **默认版本：** 删除「设置推荐版本」入口；发布正式版后自动成为默认版本；发布预发布不改变默认版本；撤回/隔离默认版本自动切到下一个正式版。
- **预发布：** 新增发布表单复选框、版本徽标、详情警示与二次确认；旧版本按 semver 后缀回填；固定版本链接仍锁定版本。
- **归档：** 从「隐藏」改为「只读可见」；发现流、用户空间、关注流的 `archived_at is null` 条件改为可选过滤；`canReadWork` 去掉归档即 owner-only 的分支；`canReadVersion` 允许归档作品的 published 版本。
- **归档票据：** 不再调用 `revokeWorkTickets`；转私/下架/撤版仍撤销。
- **收藏：** Web `api.bookmark(workId)` 改签名；MCP 工具直接改名，不保留旧别名。
- **反馈：** Studio 的「待我处理」「我提交的」切到 Issues；举报进管理后台。
- **统计：** 详情 GET、下载完成、预览兑换处接入事件；先记录，后做看板。

### 7.4 回滚

- 原型阶段以备份/重建为主：迁移失败回滚事务；开发库可直接重建并重新 seed。
- 不保留旧代码/旧字段双轨；发布回滚只能回退应用镜像与备份，不能依赖旧兼容路径。
- 统计事件失败不影响主业务：采集失败只记日志，不阻断浏览/下载。

---

## 8. 分期实施与验收

### 8.1 分期

| 阶段 | 范围 | 关键交付 | 退出条件 |
|---|---|---|---|
| **P0 决策冻结（已完成）** | 24 项决策已全部确认 | 设计定稿、API/MCP 契约、迁移方案 | 2026-12-01 已确认，无需再次签字 |
| **P1 发布与治理** | 移除首次公开审批、默认版本自动/预发布、包名与解析、类型/版权协议、内容寻址存储与确定性 tarball、只读 Registry、作品级下架/恢复、归档只读、作品级收藏、统计事件采集 | 迁移 0008、blobs/manifest、后端状态机、Web/MCP、审计 | 公开即时生效；默认版本/预发布正确；tarball 可复现；Registry 只读可用；类型/协议可识别；下架/归档/收藏/事件入库 |
| **P2 Issues 与镜像** | Issues/举报/通知替换旧 feedback；只读镜像 proxy/sync、catalog 增量、takedown purge | 迁移 0013、镜像服务、通知 | 公开/内部边界；举报不公开；镜像只读公开包；下架能失效 |
| **P3 运营看板** | 日聚合、浏览量/安装量、来源、版本分布、账户/作品看板 | 聚合 worker、API/Web、导出（可选） | 去重正确；owner 可见；无 PII；公开安装量正确 |
| **P4 GA 收口** | 兼容性基线冻结、文档/容量/备份/恢复、旧代码清理、发布硬化 | 迁移基线、验收、运维文档 | 全量测试通过；无旧字段/旧路由；可恢复 |

**依赖：** P2 依赖 P1 的作品状态与权限；P3 依赖 P1 的事件采集；P4 必须在 P1-P3 稳定后。

**后置事项：** Vue/React 构建产物的专用 SPA 预览（独立 origin、SPA fallback、存储隔离）不纳入 P1-P4，待底座文档与预览基础设施稳定后单独立项。P1 只保证单 HTML 与简单相对路径静态站；复杂 SPA 先按 `site` 接收并标注限制。

**建议先做 P1 的一个小切片：** 公开即时生效 + 默认版本自动/预发布基础 + 下架 + 归档只读 + 收藏作品级。这五项直接解决用户最痛的点，且不依赖 Issues/统计。

> P1 的详细任务、依赖、迁移清单与验收见 [P1 实施计划](publish-model-p1-plan.md)。

### 8.2 验收矩阵

| 场景 | 验收标准 |
|---|---|
| 发布默认放行 | 创建私有作品 → 上传 → 发布 → 公开，全程无 202、无审批；公开后访客可见 |
| 默认版本自动 | 先发 v1.2.0 正式、再发 v1.3.0-beta.1：`defaultVersionId` 仍为 v1.2.0，`latestVersion` 为 v1.3.0-beta.1；再发 v1.3.0 正式：默认自动变为 v1.3.0 |
| 预发布手动 | 详情默认打开 v1.2.0；选择 v1.3.0-beta.1 后出现警示并二次确认；未确认不能安装；分享链接锁定 beta 版本 |
| 仅预发布 | 没有正式版：`defaultVersionId=null`、**发现流出现并带「仅预发布」徽标**、直达详情显示「尚无正式版」；选择预发布并确认后才能安装 |
| 默认版本撤回/隔离 | 撤回默认 v1.2.0 后自动切到 v1.1.0；固定版 v1.2.0 链接返回 `version_not_found`，不回退 |
| 无推荐字段 | `PATCH recommendedVersionId` 返回 `400 field_removed`；响应只有 `defaultVersionId` / `latestVersion` |
| 包名解析 | 新作品可直接用 `@owner/slug@1.0.0` 解析到版本；`@latest` 只返回正式版；`@next` 返回预发布；首次发布后改 slug 返回 409；中文标题转拼音并处理重名（如 `zhou-bao-su-xie-2`） |
| 包名别名 | 迁移/安全改名后旧 slug 返回 308 或 `redirectedTo`；Agent 使用 canonical 包名；墓碑名不可被他人复用 |
| 确定性 tarball | 同一组文件生成两次 tarball 的 SHA-256 相同；mtime/权限/gzip 头归一；原始上传不长期保留 |
| Registry 只读 | 公开包 packument/manifest/dist 可读；private/takedown 返回 404/410；不暴露通用 blob 入口 |
| 存储迁移 | 旧 `versions/<verId>/...` 生成 tarball/manifest 写入 blobs 后删除；无旧字段、无双写/双读 |
| 类型自动识别 | 上传多文档 ZIP 自动识别为 `doc/collection`，无主文档也发布成功并展示目录；根 `index.html` 的包识别为网页；无文档语义的混合包识别为 `bundle`；创建页无类型下拉 |
| 类型修正 | 首次发布前可改 `kind`/`docSubtype`；发布后修改需二次确认并写审计；类型不匹配时校验返回具体错误，不静默降级 |
| 协议自动发现 | 上传含 `LICENSE`（MIT）与 `package.json license=MIT` 的 ZIP：自动填充 MIT，证据指向两个文件；原始 `LICENSE` 保留；发布后版本快照不变 |
| 自定义协议 | 无法匹配 SPDX 的 `LICENSE` → `kind=custom`，展示文件与首段标题，不冒充 MIT/Apache；作者可改协议但需确认 |
| 协议冲突 | 清单声明 MIT、`LICENSE` 为 Apache-2.0：并列展示候选；作者手动选择后以选择为准（即使与 `LICENSE` 不同），记录 `source=user` 与冲突证据；未选择时公开发布返回 `409 legal_confirmation_required` |
| 版权自动发现 | `LICENSE`/`NOTICE` 中的 `Copyright` 行与 `SPDX-FileCopyrightText` 自动提取持有人/年份；多行全部展示，作者确认 |
| 未声明协议 | 无任何协议文件/字段：默认 `unspecified`，公开详情显示「未声明 · 默认保留所有权利」，发布不被阻断但给出提示 |
| 协议与 Fork | Fork 复制源版本协议/版权；限制性协议在 Fork 对话框提示；新作品不自动改写协议 |
| 硬失败阻断 | 路径穿越/超限/缺入口/公开作品含高置信密钥 → 400，返回具体位置；私有作品密钥仅警告 |
| 异步隔离 | 模拟恶意扫描命中 → 版本 `quarantined`，公开面不可见，管理员队列出现，作者收到通知 |
| 归档只读 | 归档后公开详情 200 + 徽标；预览/下载成功；发版/编辑/转私/建 Issue/评论均 409；点赞/收藏/Fork 成功；解档后恢复 |
| 作品级下架 | 管理员直接下架 → 访客 410、发现流消失、预览/下载/Fork 拒绝、Issues 冻结；owner 看到通知；恢复后原状态回来 |
| 后台治理流程 | 默认无首次公开审批队列；manual 才显示；举报（P2）/申诉/隔离队列可处理；下架/恢复/隔离有理由与审计；总览计数正确 |
| 管理员边界 | 管理员不能改作者内容/可见性/默认版/类型/协议；私有作品仅 break-glass，限目标/时间/审计 |
| 存储/Registry 健康 | 后台可看公开包 dist/Registry 健康与 purge 状态（P2 镜像同步）；不展示私有内容或对象 key |
| 私有边界 | 管理员列表无私有作品；直接访问私有作品 404；break-glass 有理由/限时/审计 |
| 收藏作品级 | 收藏后作者发新版、撤回旧版、转私再公开，收藏仍在；收藏页状态正确 |
| Issues 公开 | 公开作品 + public Issues：访客可读列表/详情；登录可评论；未登录写 401 |
| Issues 内部 | 公开作品 + internal：匿名 404；提交者/参与者可见；私有作品不能设 public |
| 举报 | 举报不进 Issue 列表；提交者只看到自己状态；管理员看到内部理由；处置不自动下架 |
| 统计 | 同一访客 30 分钟内多次浏览只算 1 次浏览；同一天多次下载只算 1 个安装用户；owner 不计入；无原始 IP |
| 权限 | 非 owner 不能改作品/发版/归档；非 admin 不能下架；Agent 委托不能越权 |
| Agent 全流程 | 不打开 Web，Agent 经 MCP 完成：创建作品 → 分片上传 → 发布 → 公开 → 提交/处理 Issue → 归档/解档 → 查看统计；管理员 Agent 完成下架/恢复/举报处置；失败给 `nextSteps` |
| Web 人类入口 | 公开作品无需登录进入详情即见预览；固定版本、摘要、协议、格式/验证/精选、归档/下架/隔离状态可见且分开；无假成功、无隐藏限制 |
| Web 社交/运营 | 关注、点赞、收藏、分享、Issue 互动、Studio 运营看板可用；分享链接锁固定版；社交操作不改变版本/默认版本 |
| MCP 对齐 | 每个 Web 动作有 MCP 工具；结果状态、错误码、`nextSteps` 与 HTTP 一致；不存在「请到网页继续」 |
| 回归 | 固定版本链接、下载摘要、预览票据、Fork、转私/撤回后的票据撤销不被破坏 |

### 8.3 测试与文档

- **Go 单测：** 状态机、权限矩阵、Issue 可见性、统计去重、SemVer/默认版本、类型自动识别、版权协议发现、确定性 tarball/Registry。
- **集成测试：** 真实 PostgreSQL + RustFS；覆盖发布/默认版本/预发布/多文档/协议/下架/归档/收藏/Issues/统计/tarball/Registry；另跑一条**不打开 Web 的 Agent 全流程**。
- **Web：** 组件测试 + 浏览器走查（1440/390/320、明暗、中英）；覆盖首屏预览、固定版/摘要/协议/状态可信、社交/分享/运营、预发布警示、二次确认、仅预发布空状态、无类型下拉、文档集目录、版权协议确认卡。
- **MCP：** 工具清单、scope、错误语义；覆盖全部 owner/admin 动作；`yaji_publish_version` 返回默认/最新版本、识别出的 `kind` 与 `license`/`copyright`。
- **文档：** 更新 `api-contract.md`、`artifact-registry.md`、`registry-storage-mirror.md`、`publish-model-p1-plan.md`、`web-layout.md`、`implementation-readiness.md`、`product-plan.md` 第 5 节、`llms.txt`、Agent 接入页。

### 8.4 影响面估算

| 层 | 文件/模块 | 规模 |
|---|---|---|
| 后端 | `works_handlers.go`、`works_service.go`、`works_access.go`、`work_lifecycle.go`、`feedback.go`、`admin.go`、`approvals.go`、`mcp_backend.go`、`model.go` | 大 |
| 数据库 | 新增迁移 0008+、新增表/列；不改 `0001` 旧文件 | 中 |
| Web | 详情、Studio、后台、发现、收藏、Issues、统计 | 大 |
| 文档/测试 | 契约、布局、验收、smoke、集成 | 中 |

> 不建议把 Issues 与统计塞进 P1；它们会显著延长发布治理切片的交付时间。先让「发布自由 + 可治理」跑通，再做社区功能。

### 8.5 实施拆解与完成定义

| # | 工作流 | 主要交付 | 依赖 | 验收 |
|---|---|---|---|---|
| 1 | 迁移 0008 | works/versions 新列、slug、kind、license、default/latest、takedown、archive、uploads/upload_parts、blobs、dist 字段 | 无 | 空库+开发夹具迁移、回填幂等、约束正确 |
| 1b | 存储与 Registry | 确定性 tarball、blobs/manifest、只读 Registry、旧对象迁移删除 | 1 | tarball 可复现；private/takedown 不可读；mirror 可拉取 |
| 2 | 发布与治理 | 默认放行、默认版本/预发布、归档只读、下架/恢复/申诉、审计 | 1 | 无 202 路径；归档只读；下架 410/通知/申诉 |
| 3 | 包标识 | 拼音 slug + 重名、`@owner/slug` 解析、别名、`yaji-package.json` | 1 | `@latest`/`@next`/精确版解析；改名冲突 409 |
| 4 | 上传传输 | 单文件/分片/续传、MCP 上传、确定性 tarball 生成、清理 | 1/1b | 断点续传；摘要/大小校验；过期清理 |
| 5 | 类型与法务 | 自动识别、doc/collection、bundle、LICENSE 发现、冲突手动优先 | 1 | 多文档、无主文档、自定义协议、冲突选择 |
| 6 | Issues/举报/通知 | 表、API、所有者管理、举报队列、站内通知 | 1 | 公开/内部可见性；锁定；举报不公开 |
| 7 | 统计 | 事件采集、日聚合、看板、公开聚合 | 2 | 去重、排除 owner、无 PII |
| 8 | Web | 发现/详情/Studio/管理/Issues/统计/分享/运营/文案 | 2–7 | 首屏可体验；社交/分享可用；状态可信；1440/390/320、明暗、中英 |
| 9 | MCP | 全部 owner/admin 工具、scope、错误码、文件传输 | 2–6 | 不打开 Web 可完成 P1 全流程；与 HTTP 同语义；`nextSteps`；审计 |
| 10 | 文档与 smoke | 契约、验收、llms.txt、smoke 脚本 | 全部 | 新契约全链路 PASS；无旧字段/旧路由 |

**完成定义：**

- 迁移在空库和开发夹具上一次通过；回填可重复执行；不保留双写/旧对象。
- 所有新增写操作有权限、幂等、审计；错误码与 §5.4 一致。
- 固定版本链接、tarball 摘要、预览票据、Fork、转私/撤回不被新逻辑破坏。
- Web/MCP/HTTP 同一业务动作结果一致；不存在只有 Web 能做的状态变更。
- 用户可见文案遵守 §6.7，不再出现「制品」作为主名词。
- 失败路径有可操作提示；没有假成功、假进度。

---

## 9. 风险与取舍

| 风险 | 影响 | 缓解 |
|---|---|---|
| 默认放行导致恶意/侵权内容先上线 | 用户暴露、平台声誉 | 同步硬检测 + 异步扫描 + 举报 + 快速下架 + 限速；公开作品密钥阻断 |
| 管理员直接下架被滥用 | 创作者不信任 | 理由分类、审计、通知、申诉、break-glass 边界、可选双人审批 |
| 公开 Issues 带来垃圾/骚扰 | 作者负担 | 限流、锁定、软删除、举报、所有者管理；不默认全站推荐 |
| 浏览量/安装量被刷 | 运营判断失真 | 服务端采集、访客去重、bot 过滤、不用于唯一排序；公开安装量加说明 |
| 归档作品仍可见带来「过时内容」 | 发现流质量 | 徽标、排序降权、隐藏筛选、只读提示 |
| 收藏不再锁版本 | 用户以为收藏了固定版 | 文案明确「收藏作品」；固定版本链接/下载仍锁版本；分享锁版本 |
| 管理员看私有内容 | 隐私争议 | 默认禁止；举报/break-glass 限目标、限时、审计、通知 |
| 默认版本随发布自动变化 | 用户/作者感觉版本「被升级」 | 只影响默认入口；固定链接、分享、下载仍锁版本；发布成功明确提示默认版本变化 |
| 预发布被误标为正式版 | 用户把 beta 当稳定版 | 带预发布后缀时默认勾选并警示；允许事后改标记并重算；测试覆盖 |
| 仅预发布作品可被发现但无默认安装 | 用户点进去发现不能直接安装 | 「仅预发布」徽标 + 详情明确提示「尚无正式版，请选择预发布」；仍允许直达和手动选择 |
| SemVer 排序与直觉不一致 | 后发布的 backport 不抢默认 | 文档说明按版本号而非发布时间；固定链接可指定版本 |
| 协议自动识别误判 | 作者/用户误用协议 | 高置信才预填；冲突/自定义需确认；原始文件保留；可发新版本更正 |
| 版权归属争议 | 平台卷入纠纷 | 声明由作者负责；举报/下架通道；平台不做法律裁决 |
| GitHub 类比过度 | 用户期待 PR/协作者 | 文档明确非目标；产品文案用「作品/版本/Issues」，不承诺 GitHub 全功能 |
| 统计存储增长 | 数据库压力 | 原始事件 30 天、聚合 24 个月、按天分区/清理；单实例先不做 Redis |

**关键取舍：**

- **不做发布前人工审核**，用检测 + 事后治理换发布速度；这是用户明确要求，也需要配套下架/申诉能力。
- **不做手动推荐版本**，默认版本随最新正式版自动变化；预发布隔离在默认入口之外，固定链接始终锁版本。
- **不做协作者/组织**，保持「一个作品一个所有者」，避免权限模型膨胀；未来需要时再加。
- **浏览量不公开**，避免攀比与刷量；安装量公开但标注口径。
- **Issues 不绑定版本**，用可选上下文保留「哪个版本出的问题」，同时允许作者发新版后继续讨论。

### 9.1 已知限制与不做的事

- 单实例部署；不做跨实例包同步、跨实例 Fork 或统一目录。
- 不做协作者、团队、所有权转让、PR/合并；一个作品一个所有者。
- P1 不暴露 OCI Registry 端点，不实现 Git LFS、SSH Git、webhook 自动发布；Git 导入仍是只读来源适配器。
- 协议自动发现是启发式建议，不是法律意见；自定义协议只做原文/文件引用，不判断 OSI 合规。
- 拼音多音字取词典默认读音；作者可在首次发布前修正，平台不静默改名。
- 浏览/安装统计是服务端聚合与去重，不追求广告级归因；bot 过滤为尽力而为。
- 通知首版只有站内通知，不做邮件、短信、Webhook。
- 上传单文件/分片有实例配额；不把浏览器直连对象存储作为权限边界。
- `bundle` 只提供文件清单与下载，不做在线预览或执行。
- 首版不支持复杂 SPDX 表达式、自定义 dist-tag、自动依赖求解、全文搜索或 Redis。
- Vue/React 等构建产物的专用 SPA 预览（独立 origin/SPA fallback/存储隔离）后置，不纳入 P1；P1 只保证单 HTML 与简单相对路径静态站。
- 原型阶段不提供旧客户端兼容；允许破坏性字段/路由/存储迁移，旧数据可直接重建。
- P1 只落内容寻址存储 + Registry API；镜像 proxy/sync 服务在 P2，P1 不提供完整 Web 镜像。
- 对外分发是确定性 tarball；原始上传不长期保留，下载摘要从原包切换为 `dist_sha256`。

---

## 10. 决策记录（24 项已确认）

| # | 问题 | 决定（按推荐） | 备选 | 影响 |
|---|---|---|---|---|
| 1 | 新作品默认可见性 | **私有** | 公开 | 影响新用户曝光与安全；GitHub 新仓库也默认私有 |
| 2 | 公开作品的 Issues 默认可见性 | **公开** | 内部 | 公开更社区化，内部更保守；作者可改 |
| 3 | 归档作品是否默认出现在发现流 | **出现 + 徽标** | 隐藏、仅用户空间可见 | 影响「对外归档标记」的含义 |
| 4 | 归档作品是否允许 Fork/下载 | **允许（按 allowFork/可见性）** | 禁止 Fork、保留下载 | GitHub 归档后仍可 fork/star；禁止更保守 |
| 5 | 管理员下架是否要双人审批 | **不要，直接下架** | 双人审批 | 用户明确要求直接；可选配置保留 |
| 6 | 浏览量是否公开 | **仅所有者/管理员** | 公开展示 | GitHub traffic 仅 owner；公开会带来攀比 |
| 7 | 安装量口径 | **成功下载完成，按访客/天去重** | 票据签发即计数、前端复制安装指引计数 | 下载完成更可信；无法证明真正安装 |
| 8 | 私有作品能否有公开 Issues | **不能** | 允许（类似公开讨论区） | 与私有语义冲突，默认不允许 |
| 9 | 管理员调查私有作品 | **仅举报/break-glass，限时审计** | 完全禁止 | 安全/法务需要；必须留痕 |
| 10 | 是否保留 manual 审核模式 | **保留配置，默认关闭** | 完全删除审批 | 给合规部署留口子，不增加默认摩擦 |
| 11 | 作品删除与下架数据保留 | **下架保留；删除由所有者发起；法务可强制保留** | 下架即删 | 影响申诉与审计 |
| 12 | 是否引入协作者/所有权转让 | **本期不做** | 做 | 会显著扩大权限模型 |
| 13 | 默认版本按什么排序 | **SemVer 优先级（已确认）** | 发布时间最新 | 后发布的 backport 不会抢默认；按时间更符合「最新发布」直觉 |
| 14 | 只有预发布/无可用版本的公开作品是否进入发现流 | **进入；带「仅预发布」/「暂无可用版本」徽标（已确认）** | 仅正式版进入 | 所有公开作品都可被发现；无默认安装时需手动选择 |
| 15 | 预发布标记如何确定 | **带预发布后缀时自动勾选，作者可改（已确认）** | 强制绑定后缀、完全手动 | 自动减少误标；作者可覆盖特殊情况 |
| 16 | 预发布能否事后改为正式版 | **允许，写审计并重算默认** | 仅发布时决定 | 允许修正误标；频繁切换需限制 |
| 17 | 制品传输模型 | **二进制/制品上传为主，Git 导入可选，OCI 内部借鉴（已确认）** | Git 为唯一仓库 / Docker Registry 为用户模型 | 影响 Web 上传、Agent 接入、大文件与存储 |
| 18 | 包标识规范 | **npm 式 `@owner/slug` + SemVer + 自动 `latest`/`next` + 拼音 slug/重名检测（已确认）** | 全局无作用域包名 / Git 仓库名 | 影响 Agent 解析、安装、改名与迁移 |
| 19 | 作品类型判定 | **自动识别，不强制用户选择；多文档 `doc/collection`；无明确语义用 `bundle` 自动兜底（已确认）** | 用户先选六类 / 取消类型 | 影响创建体验、校验、预览、筛选与 Agent 解析 |
| 20 | 版权与协议声明 | **版本级快照 + 作品默认值；可选；自动发现 LICENSE/manifest/SPDX；冲突由作者手动选择，选中即最终（已确认）** | 作品级单一协议 / 必填 | 影响发布表单、详情、下载、Fork 与 Agent 取包 |
| 21 | 产品主术语 | **用户叫「作品」，技术叫「包/版本制品」；「制品」不作主名词（已确认）** | 统一叫制品 / 统一叫包 | 影响 UI 文案、文档、错误提示与后续重命名成本 |
| 22 | 产品边界与双入口 | **包管理内核；MCP 为 Agent 全功能入口；Web 为人类发现/体验/社交/运营入口（已确认）** | Web 为中心 / Git 仓库模型 | 影响全部验收、MCP 覆盖与 Web 优先级 |
| 23 | 存储与镜像 | **content-addressed blobs + 确定性 tarball + 只读 Registry；镜像 proxy/sync（已确认）** | 目录式存储 / 直接镜像对象桶 | 影响存储、下载、镜像与迁移 |
| 24 | 原型阶段策略 | **准确性优先；无兼容层、无双写；允许破坏性迁移和清理（已确认）** | 保持旧兼容 / 逐步迁移 | 影响所有 API/数据/测试与交付方式 |

> **已全部确认（2026-12-01）：** 第 1–24 项按确认结果执行（13/14/15/17/18/19/20/21/22/23/24 为单独确认；18 拼音 + 重名，19 自动识别 + 文档集/文件包，20 版本快照 + 自动发现且手动优先，21 作品/包/版本制品分层，22 包管理内核 + 双入口，23 content-addressed + 确定性 tarball + 只读 Registry，24 原型阶段准确性优先）。包标识见 [artifact-registry.md](artifact-registry.md) §0，类型见 §3.3.7，协议见 §3.3.8，用词见 §6.7，边界见 §1.5，存储镜像见 [registry-storage-mirror.md](registry-storage-mirror.md)。

---

## 11. 附录

### 11.1 受影响文件

**后端：**

- `backend/internal/api/works_handlers.go`：公开审批、发布、撤回、Fork、归档入口
- `backend/internal/api/works_service.go`：`canReadWork` / `canReadVersion` / `buildCards`
- `backend/internal/api/works_access.go`：收藏、点赞、票据、我的收藏
- `backend/internal/api/work_lifecycle.go`：归档/删除
- `backend/internal/api/feedback.go`：反馈/举报（拆分）
- `backend/internal/api/admin.go`：管理员撤回/精选/列表
- `backend/internal/api/approvals.go`：审批执行（默认路径移除）
- `backend/internal/api/auth_handlers.go`：个人统计
- `backend/internal/api/server.go`：路由
- `backend/internal/api/mcp_backend.go`：MCP 工具
- `backend/internal/model/model.go`：实体与视图
- `backend/migrations/0001_init.sql`、`0007_work_archive.sql`、新增 `0008+`

**前端：**

- `web/src/features/work-detail.tsx`：归档/下架/收藏/Issues
- `web/src/features/studio.tsx`：发布、设置、归档、看板
- `web/src/features/admin.tsx`：治理队列
- `web/src/features/community.tsx`：发现流归档徽标/筛选
- `web/src/features/user-space.tsx`：归档作品
- `web/src/lib/api.ts`、`api-types.ts`、`api-mapping.ts`、`i18n-messages.ts`

**文档/测试：**

- `docs/api-contract.md`、`docs/artifact-registry.md`、`docs/registry-storage-mirror.md`、`docs/publish-model-p1-plan.md`、`docs/web-layout.md`、`docs/implementation-readiness.md`、`docs/product-plan.md`
- `backend/internal/api/*_test.go`、`scripts/smoke.sh`、`web/tests/*`

### 11.2 现有测试中会被改变的行为

- 首次公开返回 `202` 的断言 → 改为 200。
- 归档后 404/隐藏的断言 → 改为 200 + 只读 + 徽标；写操作 409。
- 收藏必须带 `versionId` 的断言 → 改为作品级。
- `recommendedVersionId` 相关断言 → 删除；改为 `defaultVersionId` / `latestVersionId`，并断言手动设置返回 400。
- 发布版本相关断言 → 增加正式版自动成为默认、预发布不改变默认、SemVer 排序、撤回/隔离后自动回退。
- 包标识相关断言 → 新增 slug 唯一、首次发布后不可改、`latest`/`next` 解析、中文标题拼音转换与重名后缀、别名重定向。
- 类型相关断言 → 创建不再强制 `kind`；多文档 ZIP 识别为 `doc/collection`；根 `index.html` 识别为网页；混合文件包识别为 `bundle`；类型修正与校验失败路径。
- 版权协议相关断言 → 新增 `LICENSE`/`package.json` 自动发现、自定义协议、清单与文件冲突、手动选择优先、版权行提取、未声明默认、发布后不可改、Fork 复制。
- 上传/通知相关断言 → 分片/续传、摘要不符、过期清理、通知未读/已读。
- 管理员撤回公开作品版本需审批的断言（现状）→ 改为直接撤回（或保留 manual 模式分支）。
- `feedback` 相关断言 → 迁移到 Issues/Reports。

### 11.3 参考

- [GitHub: Archiving repositories](https://docs.github.com/en/repositories/archiving-a-github-repository/archiving-repositories)：归档后只读，贡献者只能 fork 或 star，issues/comments 只读。
- [GitHub: Viewing traffic to a repository](https://docs.github.com/en/repositories/viewing-activity-and-data-for-your-repository/viewing-traffic-to-a-repository)：浏览量/独立访客、克隆量、来源与热门内容。
- [GitHub Issues](https://docs.github.com/en/issues)：作品级问题跟踪、标签、指派、关闭/锁定。
- [SemVer 2.0](https://semver.org/lang/zh-CN/)：版本优先级；默认版本与「最新版本」按它计算。

---

**下一步：** 24 项决策已全部确认，设计冻结。P1 按 [P1 实施计划](publish-model-p1-plan.md) 落地：公开即时生效、默认版本/预发布、包名解析、类型/版权协议、content-addressed 存储 + 确定性 tarball + 只读 Registry、下架/归档/收藏/事件采集；镜像服务在 P2。本文仍只做设计，不改业务代码。
