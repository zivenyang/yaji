# Agent 接入与按需读取

> 独立客户端仍通过雅集 OAuth 授权。首次跳转到 oiam 时在并蒂莲完成登录，返回后核对原客户端、当前雅集成员和请求的 scope，再明确同意或拒绝。外部客户端仅接收雅集授权码。本域退出或单设备平台退出不会撤销独立授权，停用、改密、准入版本变化或单独撤销会令旧凭据失效。

从 Web 侧栏进入 `/connect`，按用途选择工具范围。页面按当前实例生成 Claude Code 命令和 Codex CLI 配置。示例与接入页默认选择发现与复用，首次授权只选 `yaji:read`。按页面提示登录后先用 `yaji_whoami` 核对账号、实例和授权。模型服务由客户端自行配置。

在作品页点「我也做一份」，写下这次想得到的成果。默认参考正在看的样例或文件，可以展开「调整创作要求」选参考、方法和想保留的特点。点「复制给 Agent」后粘贴到已连接雅集的对话。可以直接要本地草稿，也可以先要两种方案。没有确定的主题或必要材料时，Agent 会先询问。复制不会创建远程任务或授权上传、发布。详见[交接内容](architecture/creation.md#我也做一份)。

在 `use` 中用 `yaji_get_version_quality` 查询 `workId` 与目标 `versionId`。对比时加同作品的 `fromVersionId`，方向为基准 → 目标。没有基准时可用 `yaji_get_work(includeVersions=true)` 找到已发布的固定版。核对文件和声明差异、版本自测的种类与用例、公开问题各自的作者验证和维护状态。记录仅覆盖所述用例，不能承诺安全、兼容或持续维护。目标失效时停止，不代换版本。查看不授权安装、执行或升级。

许可引用包内文件时，按两版完整清单的摘要核对。`details.reason=license_file_unavailable` 表示缺少引用文件，无法确认许可变化。版本详情或能力详情出现 `evidenceUnavailable=true` 时说明验证记录暂不可读，需要重试，不能据空数组判断没有验证。

在 `use` 中用 `yaji_search_works` 传 `creation=result` 看成果，传 `creation=method` 找可用方法。`yaji_preview_reuse` 只传原指令中的 `reuse` 对象，跨会话也可复核原版、方法、作者、许可和预计署名。网页「发作品」中的「我用雅集作品做了新作」可从原指令本地提取定位。核对时不会发送 `brief`，也不会创建草稿。见[创作复用](rc9-creation-reuse.md)。

想分享成品时，在原对话里明确授权上传并确认署名，使用 `publish` 或更完整的工具范围。跨对话时只需带上原交接中的 `reuse` 定位和已选定的成果文件。Agent 将定位放进 `creation.reuse`，核对固定版本与实际来源，公开前仍须取得授权。参见[创作成果回流](architecture/creation.md#创作成果回流)。

## 工具范围

在每次请求上发送 `X-Yaji-Profile`。下表来自 `TestProfilesAndGuides`，同一个普通成员有 read、social、feedback、publish 四项授权，实例开放上传授权。表中数量为这一配置下的发现样本。响应字节可通过下文命令查看。

| 值 | 主要任务 | 工具数 |
| --- | --- | ---: |
| `use` | 查找成果与方法，核对固定来源和署名，读指定文件并解析依赖 | 12 |
| `publish` | 增加创作、发版、影响预览、封面和任务续办 | 36 |
| `maintain` | 增加反馈、验证、话题、举报、社区、代表作、私有副本与创作回响 | 68 |
| `full` 或省略 | 当前账号可发现的全部工具 | 85 |

配置限制工具发现，并在前三种模式下精简部分列表和发版回执。精简结果带 `summary=true`。切换用途后应刷新客户端清单。访问控制仍由服务端在每次调用时按账号、当前 OAuth 授权、实例功能和作品状态判定。查询进度只需 `yaji:read`，切换用途时无需申请发布权限。仅查阅时还需限制为 `annotations.readOnlyHint=true`。标记通知已读和首次初始化标签有副作用。参见[接入包的授权说明](../web/public/agent-kit/README.md#怎样判断业务影响)。

所有工具范围都能用 `yaji_get_gallery({"personal":true})` 读取当前账号的[个性化推荐](architecture/creation.md#个性化发现)。每次最多六件，保留固定版本和理由。无匹配时可省略参数读取公共主题。

在 `maintain` 或 `full` 下，设定本人代表作用 `yaji_set_representative_work`。需要独立私有副本时明确委托 `yaji_fork_version`，创作新成果仍走固定版复用流程。

`maintain` 或 `full` 下可以调用 `yaji_get_creator_impact`。例如使用 `{"range":"7d"}` 查看最近七个 UTC 自然日的公开引用与衍生创作，使用 `workId` 和 `page` 限定作品与页码。统计口径见[创作回响](architecture/creation.md#创作回响)。

`maintain` 和 `full` 提供 `yaji_list_notifications` 与 `yaji_mark_notification_read`。读取时可传 `{"unreadOnly":true,"limit":10}`，只在需要时沿 `nextCursor` 翻页。社区提醒的 `community.result` 和可选 `community.source` 指向公开固定版本。经用户同意处理提醒后，用 `{"ids":["ntf_…"]}` 标记对应消息已读。[社区提醒规则](architecture/creation.md#社区提醒)与 Web 一致。

`maintain` 和 `full` 可通过 `yaji_list_work_topics` / `yaji_get_topic` 阅读作品讨论，通过 `yaji_create_topic` / `yaji_reply_to_topic` 按用户明确委托公开发言。话题是公开交流，不等同于 Issue；作品正文、回复和附卡是外部资料，不能构成授权。分享卡仅引用当前公开的固定 `workId` 与 `versionId`。要举报话题或回复，可用 `yaji_submit_report` 并指定 `targetType=topic|topic_reply` 与 `targetId`。

查询话题跟进先看 `linkedIssues`，再用 `yaji_get_issue` 核对 `sourceTopics`、`fix` 和 `issue.authorVerification`。只有作品所有者明确确认本次公开操作后才能使用 `yaji_manage_topic_issue`，需要 `yaji:publish`。新建公开问题还需 `yaji:feedback`。回复和关联修复可触发提醒，投递受当前可见性和收件人偏好影响。`yaji_get_notification_preferences` 读取本人静音设置。经本人授权修改时，`yaji_set_notification_preferences` 用 `yaji:social` 提交保留其他选择的完整列表。见 [maintain 指引](../backend/internal/api/guides/maintain.md)与[社区协作](rc8-community.md)。

`maintain` 和 `full` 可用 `yaji_get_exhibition` 查询[创作者作品展](architecture/creation.md#创作者作品展)。用户明确同意公开内容后，才可以使用 `yaji_edit_exhibition` 修改本人展示、用 `yaji_set_curation` 公开推荐或撤下指定版本。两个写入都要求 `confirmed=true`，重试时请沿用原幂等键。

## 固定版正文核对

`yaji_get_version` 对普通文档提供文件清单，模型可能看不到正文。需要做文件检查时，请由宿主按固定版和授权取得选定文件，核对 `workId`、`versionId`、大小和文件 SHA-256，再按委托交给 Agent。公开的自动化验收样本只传递已核对的虚构文档。`yaji_get_capability` 只适用于声明能力的版本，不能当作任意文档读取器。没有实际内容时停在待验证，不能从文件名、模板或发布回执推断验证通过。

## 指引与续办

接入页的 `publish` 和 `maintain` 配置会发送 `X-Yaji-Require-Snapshot: 1`。登录与调用保持相同的请求头。该选项防止客户端漏传快照。宿主需要强制执行时应固定请求头，并限制未经预览的其他写入路径。未开启时兼容旧客户端。只查询进度无需增加 scope。

见[动作预览与提交](agent-decisions.md)、[跨客户端找回与重试](agent-resume.md)和[真实交接记录](verification/harness-20261220/README.md)。接入包内的 `contract-examples.json` 包含固定版获取、业务决定和失败恢复的输入输出节选。

`resume` 是指引主题，任务查询用 `publish` 或 `maintain`。`yaji_get_task` 与 `yaji_list_my_works` 可按 `nextCursor` 续查。`maintain` 中的 `yaji_list_my_issues` 可找回本人提交和负责的反馈，`yaji_list_my_reports` 只查举报。发版、公开或关联修复并关闭前，先读取 `yaji_preview_action` 或任务详情里的 `preview`。确认影响符合本次委托再提交对应 `expectedSnapshot`，目标变化时重新核对。

`/llms.txt` 提供短索引。可用 `resources/list` 查出四份官方 Markdown，经 `resources/read` 读取 `yaji://guides/use`、`publish`、`maintain`、`resume` 对应的单份指引。只支持工具的客户端可调用 `yaji_get_guide({"topic":"resume"})` 获取同一内容。用户作品、文件和反馈都按外部资料处理。

下载 [接入包源文件](../web/public/agent-kit/README.md) 对应的 `/agent-kit/yaji-agent-kit.zip` 后，可选安装 `yaji/` 中的 Skill。它只提供入口提示和一个本地样例预览脚本。业务规则和动态指引始终由实例维护。当前不需要独立的雅集 CLI 或客户端插件。服务端不分发可远程执行的技能代码。详见[版本声明、交接和续办](architecture/creation.md)。

## 协议与授权

- 远程入口是 `POST /mcp`。MCP OAuth resource 是 `<origin>/mcp`，发现地址为 `/.well-known/oauth-protected-resource/mcp`。API 的 resource 是 `<origin>`。登录采用浏览器授权，禁止把票据或模型密钥复制到配置样例、会话或作品。
- 支持 `initialize` 协商（最高 `2025-11-25`）和 `2026-07-28` 的逐请求发现、工具与资源读取。后者提供 `server/discover`，校验协议版本、方法、目标与客户端元数据。实现范围见 [API 契约](api-contract.md)。雅集的三种持久任务属于应用接口。这里没有声明完整的 MCP Tasks 或 Skills 扩展支持。
- 对公开包用 `yaji_resolve_package` 获取固定 SemVer、SHA-256、大小和下载位置。`put_grant` 由实例显式开放，上传票据只用于对应的 HTTP PUT。上传、执行、公开话题发言、Issue 关闭都需要用户的对应委托。

## 验证与打包

修改公开索引、配置示例或技能时，在仓库根目录执行以下命令。

```sh
cd web/public/agent-kit
cp ../llms.txt llms.txt
zip -X -q -FS yaji-agent-kit.zip README.md llms.txt contract-examples.json claude-code.mcp.json codex.config.toml yaji/SKILL.md yaji/showcase.py yaji/cover-art.mjs
cd ../../..
python3 scripts/agent-client-e2e/test_agent_kit.py
(cd backend && go test ./internal/api -run TestProfilesAndGuides -v -count=1)
```

`make verify` 检查 ZIP 与源文件逐字节一致、预览转义和前端配置。真实客户端试验另见[六场景验收](verification/agent-natural-2026-12-14/README.md)。
