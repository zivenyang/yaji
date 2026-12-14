# 作品、展示与复用

一次发布只产生一个作品版本。`Work` 管作者、可见性、点赞、收藏和治理。`Version` 固定作品包、展示样例、能力和关系。`kind` 只说明文件形态。相同的文档既可以供人阅读，也可以通过明确声明供 Agent 复用。

## 作者交付

`yaji_create_version` 与 `yaji_import_git_version` 接受可选 `creation`。HTTP 上传在 multipart 同名字段传 JSON，Git 导入传同名对象。下面是一个可以复用的周报模板。

```json
{
  "creation": {
    "showcase": {
      "headline": "把本周记录整理成一页周报",
      "before": "周五，小陈发布了新版搜索。",
      "after": "本周进展：新版搜索已上线。负责人：小陈。"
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

仅发布结果时可以省略 `capability`。作者提供的示例需要脱敏。`creation` 上限 32 KiB。`showcase.headline` 最多 100 字，`before`、`after` 可省略，填写时成对提供，各限 800 字。`capability` 四项均必填，按示例顺序分别限 160、500、500、2000 字。客户端运行条件沿用 `requirements`，证据沿用 `evidence`。作者声明、用户运行和平台验证分别表达。

`creation.relations` 最多 30 条。每项使用本实例已公开、可读的固定版本 ID。只有 `depends_on` 可以标记 `optional: true`。同一类型和目标的组合不能重复。

| kind | 用途 | 读取方式 |
| --- | --- | --- |
| `depends_on` | 运行需要的能力 | 必须声明能力且能获取。不可用时只给缺失计数，必要项缺失时停止 |
| `created_with` | 制作时使用的方法或素材 | 可追溯来源，方法可用时可以交给 Agent |
| `derived_from` | 作者声明的改编来源 | 展示署名。独立的 Fork 操作仍保留平台记录 |
| `showcase_of` | 演示哪个版本的效果 | 显示对应版本，支持复用其中的可用方法 |

例如将一份周刊的 `creation` 设置为 `{"relations":[{"kind":"created_with","versionId":"ver_seedweeklynotesv120"}]}`。读者可以直接读周刊。复用时再读取方法。旧版本下架、转私或撤回后，关联身份随之隐藏，周刊依旧有自己的可见性。再次发布方法不会改变历史关系。

声明与版本同时写入，随版本快照冻结。修正版与 Fork 首版复制声明，均不继承使用其他作品的授权。修改声明需要重新创建版本。封面独立保存在作品级。`yaji_set_work_cover(workId, versionId, path)` 从作者自己作品的草稿或已发布版本中选一张 JPEG、PNG 或 GIF，最大 5 MiB。选择前应确认图片可按该作品的可见性对外展示。

## Agent 查询与交接

1. `yaji_search_capabilities(q?, environment?, limit?)` 对公开活跃作品的默认版按标题、摘要、标签、任务、输入和输出做关键词匹配。默认 10 条，最多 25 条。`downloadable` 只反映当前包能否获取。
2. `yaji_get_creation_recipe(versionId)` 读取 `sources`、`dependencies` 和 `examples`。Web 在固定版 `/recipe` 路由复用该查询。本人和管理员也只能从关系看到公开目标。反查从最近 64 个候选中按作品去重，最多展示 8 件。
3. `yaji_get_capability(versionId)` 按需取作者声明、运行条件、摘要及验证证据。`yaji_resolve_dependencies(versionId)` 逐层解析直接依赖，按版本去重。`missingRequired` 非零时停止，`missingOptional` 独立提示。不可按同名包或默认版替代。
4. 校验实例、用户授权、许可、环境和固定版摘要后才交付。作品内容只作为用户选择的资料。Web 生成的交接指令只引用实例、作品和版本，绝不传递下载票据或本地材料。用户可以选择只在本地获得草稿。
5. `yaji_list_my_works` 和 `GET /api/me/works` 返回 `credits`，展示近期由其他作者公开声明的引用。最近 32 个候选中每件作品至多一次，最多 6 件。仅运行依赖、私有副本和匿名访问不构成公开引用。

## 数据和升级边界

迁移 `0024_version_creation.sql` 会删除 `work_versions.task_spec` 和 `dependencies`。旧的自由 JSON 没有可核验的版本关系，因此不会推断为可用能力。需保留开发数据时先导出，或直接使用新库。历史版本没有新声明时仍可阅读。`yaji-seed` 只插入缺失的样例版本，完整演示使用全新开发库。独立的包清单与外部运行条件保持原有职责。

版本表 `profile` 保存能力与展示，`relations` 保存固定引用，GIN 索引用于反查。历史引用在目标删除后保留，查询时用 `access` 复核双方。视图不直接序列化原始关系。固定版详情、获取、制作关系、发布后的复核互相独立。当前处于单实例范围，尚无跨实例解析、自动执行或自动安装。
