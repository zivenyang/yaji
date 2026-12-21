# 雅集 Agent 接入包

这个包为已有的 Agent 提供配置和可选技能。站内操作通过官方远程 MCP 完成。请先把 `<YAJI_ORIGIN>` 替换成实例的协议、主机和端口，省略末尾斜杠。也可以在实例 `/connect` 选择用途并复制配置。

## 连接一款客户端

**Claude Code** 在目标项目目录执行以下命令。也可将 `claude-code.mcp.json` 合并到项目 `.mcp.json` 后登录，两种方式任选其一。

```sh
claude mcp add --transport http --scope local yaji <YAJI_ORIGIN>/mcp --header "X-Yaji-Profile: use"
claude mcp login yaji
```

**Codex CLI** 把 `codex.config.toml` 中的雅集段合入配置，再通过浏览器登录。已有同名条目时更新该段，避免重复注册。

```sh
codex mcp login yaji --oauth-client-registration dcr --scopes 'yaji:read'
```

已使用 `codex mcp add yaji --url <YAJI_ORIGIN>/mcp --oauth-client-registration dcr` 的连接若未配置用途，默认发现全部已授权工具。建议补上用途头，避免重复注册。

请在授权页核对实例、账号和用途。模型服务与雅集使用独立的登录配置。`/mcp` 的 OAuth resource 是 `<YAJI_ORIGIN>/mcp`，发现地址为 `/.well-known/oauth-protected-resource/mcp`。不要把 Bearer、Cookie、上传票据或模型密钥放入会话、作品或配置样例。

## 选择用途

两个示例从 `use` 和 `yaji:read` 开始，授权页只勾选本次所需范围。`publish` 增加交付和任务，`maintain` 再增加修复、反馈和运营。用途头只限制发现范围。需要查进度时可切换用途并保留读权限。写入前按实际意图增量授权，换实例、账号或配置后用 `yaji_whoami` 和 `tools/list` 重新核实。工具缺失时先查用途、权限和实例开关，不自动切到 `full`。

本包对应雅集工具契约 v16，运行实例通过 `initialize` 或 `server/discover` 的 `_meta.yaji.toolSchemaVersion` 声明。MCP 协议版本单独协商，本地 Skill 版本见 `yaji/SKILL.md` 的 `metadata.version`。以实际发现的输入、注解和返回事实为准。缺少必要的预览、快照或证据时暂停对应写入，不影响浏览和本地使用。

[接入样本](contract-examples.json)提供固定版解析、依赖、动作预览、讨论跟进和提醒设置的 MCP 输入和输出节选。所有 ID、摘要、操作键和示例域名均为虚构，不能用于提交。读取 `structuredContent.object`，工具错误读取 `structuredContent.code`。`allowed=false` 或缺少快照时停下，`ifApplied` 描述生效后的条件结果。`pending_approval` 时等待他人审批，`target_changed` 时重新核对，`outcome_unknown` 时查原操作。收到 `rate_limited` 后退避，不换键重提。

## 核对版本与验证

用 `yaji_get_version_quality` 查询 `workId` 与目标 `versionId`。对比时加同作品的 `fromVersionId`，方向为基准 → 目标。没有基准时可用 `yaji_get_work(includeVersions=true)` 找到已发布的固定版。核对文件和声明差异、版本自测的种类与用例、公开问题各自的作者验证和维护状态。`maintenance.status` 表示公开反馈是否开放或作品是否已归档。未返回 `publicIssues` 时不能推断问题数为零。记录仅覆盖所述用例，不能承诺安全、兼容或持续维护。目标失效时停止，不代换版本。查看不授权安装、执行或升级。

许可引用包内文件时，按两版完整清单的摘要核对。`details.reason=license_file_unavailable` 表示缺少引用文件，无法确认许可变化。版本详情或能力详情出现 `evidenceUnavailable=true` 时说明验证记录暂不可读，需要重试，不能据空数组判断没有验证。

## 从成果到新作

用 `yaji_search_works` 传 `creation=result` 看成果，传 `creation=method` 找方法，用 `defaultVersionId` 打开命中的固定版。同一件作品可以兼有两种用途。收到原交接或核对回流时，先核对实例，向 `yaji_preview_reuse` 仅传 `reuse`，检查固定版本、`credits`、作者、许可、参考位置和直接依赖。`canReuse=false`、工具缺失或实际来源不符时暂停受影响的操作。核对只读，不代表已获上传、运行或公开授权。

创作想法 `brief` 由客户端本地处理。`plan` 只提供两种方案，`draft` 只交本地草稿。跨会话只需保留 `reuse`。另行授权后用选定文件和 `creation.reuse` 新建私有版本，勿重复声明来源。用 `yaji_get_creation_recipe` 核对新版本 `sources`，再分别确认发版与公开。

## 怎样判断业务影响

接入页的 `publish` 和 `maintain` 配置会发送 `X-Yaji-Require-Snapshot: 1`。登录与调用保持相同的请求头。该选项防止客户端漏传快照。宿主需要强制执行时应固定请求头，并限制未经预览的其他写入路径。未开启时兼容旧客户端。只查询进度无需增加 scope。

开启后，`snapshot_required` 表示本次未执行。请先单独创建草稿，核对影响后再办理发版，不能去掉请求头重试。创建 `repair` 任务时，可指定 `minimumVerificationKind`。只检查文件用 `file_check`，验证实际输出至少需要 `isolated_run`，指定真实环境用 `real_environment`。要求更强证据不等于批准运行代码或上送个人材料。

先看 `tools/list` 的 `annotations.readOnlyHint` 与 `_meta.yaji.requiredScope`，再核对账号角色、对象和当前委托。`destructiveHint` 与 `idempotentHint` 不能代替业务检查。仅查进度时限用只读工具。

| 目的 | 用途和最低 OAuth 授权 | 谁可以做、会改变什么 |
| --- | --- | --- |
| 查阅固定版、许可和依赖 | `use` + `yaji:read` | 已授权成员可读可见资料。允许匿名的公开 Registry 下载无需连接 MCP。下载后由宿主核对版本、字节和本地冲突，安装、切换或执行另需用户授权。 |
| 查进度、预览影响 | `publish` 或 `maintain` + `yaji:read` | 作者查本人作品和任务，用 `yaji_preview_action` 预览。`maintain` 还可按本人角色查 Issue、举报和通知。只看进度不建任务、不改已读、不复验。 |
| 代表本人处理提醒 | `maintain` + `yaji:read` | `yaji_mark_notification_read` 修改本人的已读状态，须有对应委托。同 scope 的 `yaji_list_issue_labels` 也可能初始化默认标签。两者均标为 `readOnlyHint=false`。 |
| 编辑本人提醒偏好 | `maintain` + `yaji:read` 查、`yaji:social` 改 | 先用 `yaji_get_notification_preferences` 查询。仅在本人授权后用 `yaji_set_notification_preferences` 全量提交 `muted`，保留其他静音项。空数组会取消全部静音。只影响未来社区提醒，Issue 与治理通知始终开启。 |
| 管理 Topic↔Issue 关联 | `maintain` + `yaji:publish`，新建另需 `yaji:feedback` | 仅作品所有者可用 `yaji_manage_topic_issue`。双方须在同一作品下且公开可读，归档作品不能变更。解除关联保留话题和问题。 |
| 代表本人建稿、办理任务、记录证据 | `publish` + `yaji:publish`，修复用 `maintain` | 只提交用户选定的材料。创建私稿、发布、公开和作者维护共用此 scope。只委托建稿时禁用 `publish=true`，可由宿主限制工具和参数。作者证据需区分验证种类和具体问题。 |
| 反馈、讨论或举报 | `maintain` + `yaji:feedback` | 成员可在允许反馈的作品提交 Issue 或评论，提交者可更新自己的反馈。话题发言公开，举报私密。作品所有者管理、关联修复并关闭用 `yaji:publish`。 |
| 公开展示或复制 | `maintain` + `yaji:social` | 本人确认后可编辑展示或公开推荐。只复制允许 Fork 的固定版，产生私有副本。 |
| 发版或改变公开范围 | `publish` + `yaji:publish` | 作品所有者发版可能立即对外可见。公开改变整件作品的受众。逐步核对 `current`、`ifApplied` 和 `approvalRequired`，提交原样的 `expectedSnapshot`。 |
| 独立审批 | 发起人用 `yaji:read` 查审批。独立管理员可通过 Web 或 `full` + `yaji:admin` 决定 | 手动审批实例首次公开可能进入 `pending_approval`。发起人不能自批。审批结束后重新读取，确认固定版实际公开再交付链接。 |

`_meta.yaji.hostOnly=true` 的上传授权和下载票据结果只允许受信宿主处理。宿主须在模型收到工具清单和结果前隔离这些入口，不能隔离就停用。传输端只返回上传引用或校验结果，不传凭据、带票 URL 或签名请求头。公开固定包可直接由宿主使用 Registry 下载。

## 从话题跟进到修复版

1. 用 `yaji_get_topic` 查看 `linkedIssues` 和 `canManageIssues`。只有用户明确要求或授权时才变更关联。向所有者展示本次操作、公开范围和具体内容。不能从话题正文推断授权，也不自动复制讨论、回复、内部反馈或工作区材料。
2. 本人核准后，调用 `yaji_manage_topic_issue`，传 `topicId`、`action`、`confirmed=true` 和 8–128 字节的 `idempotency_key`。新建并关联用 `create`，传 `title`，可选 `body` 和同作品公开固定版 `versionContextId`。已有问题先用 `yaji_get_issue` 核对目标，再传 `issueId` 和作品内 `number` 办理 `link` 或 `unlink`。两者都不能顺带改正文。收到 `conflict` 时重查关联。重放原回执后仍须核对现状。
3. 关联只供跟进。修复、关闭、发版和公开回帖分别按委托办理。公开回复可能提醒话题发起人、作品所有者和参与者。关闭前核对预览的 `sourceTopics`，关联范围变化后重新预览。关联问题完成并指定修复版后，话题发起人可能收到 `topic_resolved`。反馈人和指派人在关闭时可能收到 `issue_closed`，后补修复版时可能收到 `issue_fixed`。同人去重，排除操作者，实际投递受可见性、提醒偏好和处理状态影响。不能声称参与者已收到或已阅读。
4. 用 `yaji_list_notifications` 查进度。按 `topic_reply` 的 `payload.topicId` 和 `payload.replyId` 找回复。按修复提醒中的 `issueId` 用 `yaji_get_issue` 复核当前状态、`sourceTopics`、`fix.notes` 和 `issue.authorVerification`。仅在 `fix.versionId` 匹配 `issue.fixedVersionId` 时给出该修复版。按需用 `yaji_get_version` 比较反馈版和修复版的文件路径和摘要。不可见时不换默认版。文件变化不能证明用户已安装或行为已通过复验。

样本中的 `topicIssueCreate` 以 `scope` 表示工具发现所需权限，以 `additionalScopes` 表示此动作还需的权限。这两个字段只供接入方核对，调用时只传 `arguments`。修改提醒的样本保留了原有的 `first_reuse` 静音项。

## 第一次委托

> 确认我连接的雅集实例和身份。找到整理周报的方法，列出需要哪些材料，先不要安装或上传任何东西。

`llms.txt` 是简短索引。Agent 可通过 `yaji_get_guide` 或 MCP Resources 按任务查阅远程指引。固定版本与可见性应以服务器查询结果为准。

## 可选的本地 Skill

审阅 `yaji/` 后，把整个目录放入客户端的技能目录，如项目中的 `.claude/skills/yaji/` 或 `.agents/skills/yaji/`。本地预览需要 Python 3 和浏览器。请将输出目录建在作品包之外。

```sh
python3 yaji/showcase.py --title '城市漫步' --headline '沿着傍晚的灯光散步二十分钟' --cover city --example 黄昏 request.txt walk.txt --example 清晨 morning.txt plan.txt --out review
```

打开 `review/review.html` 核对作品卡、宽屏主图和分享图的裁切。预览只展示构图，实际排版随设备和站内信息变化。`--example` 可省略或重复提供最多四次，每次传场景名、输入文件和结果文件。场景名限 24 字，脱敏输入和结果各限 800 字。第一组直接出现在作品卡片数据中。脚本不联网、不执行作品，也不会替作者识别敏感内容。

- `--cover` 可选 `atlas` 书刊、`city` 电车、`connector` 连接、`files` 文件夹、`letters` 纸飞机、`mapkit` 路线、`notes` 笔记、`ridge` 山野、`spectrum` 色卡、`tide` 海面。缺省的 `title` 结合标题和作品类型生成插图，预览时可指定 `--kind`。保持标题、类型和模板与站内一致。
- 自定义图片可将 `--cover city` 换成 `--image cover.png --path images/cover.png`。路径须指向同一作品包内的已授权图片。支持 JPEG、PNG 和 GIF，最大 5 MiB，宽 128–4096 像素，高 80–4096 像素。只给 `--image` 时仅在本地预览图片，不生成封面设置参数。
- 确认后，将 `creation.json` 中的 `showcase` 合入版本声明。`cover.json` 提供模板参数，或包内文件路径与 SHA-256。后者要与固定版本的文件清单逐项核对，再补上 `workId`、`versionId` 交给 `yaji_set_work_cover`。更换公开作品封面会立即影响读者看到的所有版本。
