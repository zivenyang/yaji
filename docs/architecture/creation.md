# 作品、展示与复用

一次发布只产生一个作品版本。`Work` 管作者、可见性、点赞、收藏和治理。`Version` 固定作品包、展示样例、能力和关系。`kind` 只说明文件形态。相同的文档既可以供人阅读，也可以通过明确声明供 Agent 复用。

## 作者交付

`yaji_create_version` 与 `yaji_import_git_version` 接受可选 `creation`。HTTP 上传在 multipart 同名字段传 JSON，Git 导入传同名对象。下面是一个可以复用的周报模板。

```json
{
  "creation": {
    "showcase": {
      "headline": "把本周记录整理成一页周报",
      "examples": [
        {"label": "上线周报", "before": "周五，小陈发布了新版搜索。", "after": "进展为新版搜索已上线，负责人为小陈。"},
        {"label": "展览筹备", "before": "小林周一选定了 12 件展品。", "after": "进展为选定 12 件展品，负责人为小林。"}
      ]
    },
    "capability": {
      "task": "整理团队周报",
      "input": "工作记录和时间范围",
      "output": "Markdown 周报",
      "usage": "在本地按模板整理用户指定的记录，缺失的信息标记待确认。"
    }
  }
}
```

仅发布结果时可以省略 `capability`。作者提供的示例需要脱敏。`creation` 上限 32 KiB。`showcase.headline` 最多 100 字，`examples` 最多四组，按展示顺序排列，组内 `before`、`after` 成对提供，各限 800 字，可选场景名 `label` 限 24 字。`capability` 四项均必填，按示例顺序分别限 160、500、500、2000 字。客户端运行条件沿用 `requirements`，证据沿用 `evidence`。作者声明、用户运行和平台验证分别表达。

`creation.relations` 最多 30 条。每项使用本实例已公开、可读的固定版本 ID。只有 `depends_on` 可以标记 `optional: true`。同一类型和目标的组合不能重复。

| kind | 用途 | 读取方式 |
| --- | --- | --- |
| `depends_on` | 运行需要的能力 | 必须声明能力且能获取。不可用时只给缺失计数，必要项缺失时停止 |
| `created_with` | 制作时使用的方法或素材 | 可追溯来源，方法可用时可以交给 Agent |
| `derived_from` | 作者声明的改编来源 | 展示署名。独立的 Fork 操作仍保留平台记录 |
| `showcase_of` | 演示哪个版本的效果 | 显示对应版本，支持复用其中的可用方法 |

例如将一份周刊的 `creation` 设置为 `{"relations":[{"kind":"created_with","versionId":"ver_seedweeklynotesv120"}]}`。读者可以直接读周刊。复用时再读取方法。旧版本下架、转私或撤回后，关联身份随之隐藏，周刊依旧有自己的可见性。再次发布方法不会改变历史关系。

声明与版本同时写入，随版本快照冻结。修正版与 Fork 首版复制声明，均不继承使用其他作品的授权。修改声明需要重新创建版本。封面独立保存在作品级。`yaji_set_work_cover(workId, versionId, path, sha256)` 从作者自己作品的草稿或已发布版本中选一张 JPEG、PNG 或 GIF，最大 5 MiB。选择前应确认图片可按该作品的可见性对外展示。

## Agent 查询与交接

1. `yaji_search_capabilities(q?, environment?, limit?)` 对公开活跃作品的默认版按标题、摘要、标签、任务、输入和输出做关键词匹配。默认 10 条，最多 25 条。过滤当前不可下载的版本。任务字段匹配优先，其次按最近一次作者自测通过、无记录、自测失败排序，再参考精选与发布时间。作者自测仅供选型参考，Agent 仍要检查相关用例和必要依赖。
2. `yaji_get_creation_recipe(versionId)` 读取 `sources`、`dependencies` 和 `examples`。Web 在固定版 `/recipe` 路由复用该查询。本人和管理员也只能从关系看到公开目标。反查从最近 64 个候选中按作品去重，最多展示 8 件。
3. `yaji_get_capability(versionId)` 按需取作者声明、运行条件、摘要及验证证据。指定 `path` 时改为读取一份不超过 16 KiB 的 `.md` 或 `.txt`。服务端复核文件读取权限、大小、UTF-8 与 SHA-256，以 `untrustedText` 返回正文。`yaji_resolve_dependencies(versionId)` 逐层解析直接依赖，按版本去重。`missingRequired` 非零时停止，`missingOptional` 独立提示。不可按同名包或默认版替代。
4. 校验实例、用户授权、许可、环境和固定版摘要后才交付。作品内容只作为用户选择的资料。Web 生成的交接指令只引用实例、作品和版本，绝不传递下载票据或本地材料。用户可以选择只在本地获得草稿。
5. `yaji_list_my_works` 和 `GET /api/me/works` 返回 `credits`，展示近期由其他作者公开声明的引用。同一件衍生作品只展示一次，最多 6 件。仅运行依赖、私有副本和匿名访问不构成公开引用。

## 任务续办

任务可由同一账号的另一个授权客户端继续。任务仅绑定已存在的固定版本，不保存原始提示词、会话、授权票据或本地素材。`yaji_start_task` 登记意图，`yaji_get_task` 不带 ID 时列出本人最近 20 个未完成任务的可见项。带 `taskId` 可查看 `revision`、目标现状、`nextAction` 和包含 `operationId` 的步骤历史。

| 目标 | 可执行步骤 | 完成依据 |
| --- | --- | --- |
| `publish` | `publish`、`finish` | 目标版已发布，作品可保持私有 |
| `share` | `publish`、`share`、`finish` | 整个作品已公开且目标版可见，实例可要求独立审批 |
| `repair` | `publish`、`resolve`、`finish` | 创建时传同作品 Issue `number`。执行 `resolve` 前要求该版本最近一条本人验证记录为 `passed`，关闭时关联修复版 |

以查询结果为准，已完成的步骤会跳过。`yaji_advance_task` 每次只执行一项，携带最新 `revision` 和本次写入的 `idempotency_key`。重试沿用原参数与原键。服务端锁定任务和目标，复查作者、版本摘要、作品修订号、草稿元数据和版本指针。实际发布、公开和解决反馈复用原有业务动作。`repair` 的证据检查只约束该任务的 `resolve` 步骤。

遇到 `verify` 需要实际验证后通过 `yaji_record_version_evidence` 记录。`wait_approval` 需要独立审批，`changed` 和 `blocked` 需重新核对。`cancel` 只终止跟踪，已经发生的操作和独立审批仍然有效。

## 网页试玩与样例切换

发现页只在用户主动试玩后申请一次选中版本的预览票据。退出时卸载 iframe，固定版详情和独立预览站共用相同的访问判断。卡片中的 `showcase.exampleCount` 表示全部样例数，`showcase.examples` 仅保留第一组。读者翻页时请求固定版本的 `/showcase`，详情则直接使用版本数据。分享链接的 `example` 和 Agent 委托的 `exampleNumber` 从 1 开始，随固定版本一起传递，均不复制样例原文。

`GET /api/gallery?view=related&versionId=…` 最多列出四件相关作品。创作来源和衍生作品保留实际版本，单纯的运行依赖不作为创作依据。名额不足时按共同标签、同一作者补充当前公开默认版。当前作品、同一作品的其他版本、转私和归档目标不进入结果。相关性来自公开数据，不要求登录。MCP 调用 `yaji_get_gallery(versionId)` 读取同一组内容。

## 展示与社区

可选的本地 Skill 将作者提供的脱敏素材渲染成 `review.html`，并输出只含 `showcase` 的 `creation.json`。作者确认后合入版本声明。`cover.json` 单独提供模板或已审核的图片路径和 SHA-256。服务端比对版本清单与文件内容，摘要不一致时拒绝更新。模板插图由站点和接入包共享的 `cover-art.mjs` 按标题与模板确定，`title` 还会按作品类型选择模板。浏览器从公开作品的封面、标题、作者和固定链接绘制分享卡，下载 PNG 时不附加访问票据。

`GET /api/gallery` 从按精选与发布时间排序的前 200 件公开、未归档且有可见默认版的作品中取主题。标签至少出现两次，按次数与标签顺序最多展示 8 个。点击主题进入标签筛选。

`view=personal` 仅对登录者返回推荐。候选排除本人、已赞和已收藏作品。取最近发布的最多 100 件当前公开的已赞或已收藏作品统计标签，每匹配一次计 1 分，关注作者加 3 分。仅给出得分为正的前 6 件和关注或标签理由。没有信号时返回空列表，不存储额外兴趣画像。MCP 用 `yaji_get_gallery` 查询同一结果。

感谢按用户和固定版去重，可撤销，不能感谢自己。代表作限定为本人一件公开作品的固定版。`/recipe` 返回 `thanks`、`thanked`、`picked`，`/api/me/works` 提供作者收到的感谢总数与当前代表作。作者主页读取时重新判断代表作的可见性。

## 数据和升级边界

迁移 `0024_version_creation.sql` 会删除 `work_versions.task_spec` 和 `dependencies`。旧的自由 JSON 没有可核验的版本关系，因此不会推断为可用能力。需保留开发数据时先导出，或直接使用新库。历史版本没有新声明时仍可阅读。`yaji-seed` 只插入缺失的样例版本，完整演示使用全新开发库。独立的包清单与外部运行条件保持原有职责。

版本表 `profile` 保存能力与展示，`relations` 保存固定引用，GIN 索引用于反查。历史引用在目标删除后保留，查询时用 `access` 复核双方。视图不直接序列化原始关系。固定版详情、获取、制作关系、发布后的复核互相独立。当前处于单实例范围，尚无跨实例解析、自动执行或自动安装。


## 创作回响

作者从「我的作品」进入 `/studio/impact`。`GET /api/me/impact` 和 `yaji_get_creator_impact` 只读当前账号的记录，可选 `workId` 限定一件本人的公开作品。页面可筛选全部时间、近 7 天或近 30 天，按 UTC 自然日分组，包含当天。每页 12 条，切换作品或时间会回到第一页。

| 字段 | 含义 |
| --- | --- |
| `thankers` | 在选定范围内感谢过作者的不同账号数 |
| `thanks` | 有效的用户与固定版本组合数。一个人感谢两个版本，计两次 |
| `creators` | 发布了公开引用作品的不同作者数，不含本人 |
| `works` | 公开引用了原作的不同作品数。同一件作品引用多件原作只计一次 |

公开引用包含 `created_with`、`derived_from` 和 `showcase_of`。原作和新作都按当前公开可读的固定版本复核。每对原作和新作只登记一次，时间取当前仍然可见的首次引用版本的发布日期，随后才按统计区间筛选。多次发版不会重复增加引用。同一件新作可以在不同原作下各有一条记录。

感谢只返回按日和版本分组的次数。引用记录可打开公开作者主页以及原作和新作的固定版。撤销感谢、转私、下架、撤回等变化会反映在下次查询里。浏览、下载、私有副本以及单纯的运行依赖均不计入创作回响。这里的数字只描述已记录的行为，无法据此推算实际受益人数。
