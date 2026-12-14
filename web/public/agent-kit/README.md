# 雅集 Agent 接入包

这个包为已有的 Agent 提供配置和可选技能。站内操作通过官方远程 MCP 完成。请先把 `<YAJI_ORIGIN>` 替换成实例的协议、主机和端口，省略末尾斜杠。也可以在实例 `/connect` 选择用途并复制配置。

## 连接一款客户端

**Claude Code** 在目标项目目录执行以下命令。也可将 `claude-code.mcp.json` 合并到项目 `.mcp.json` 后登录，两种方式任选其一。

```sh
claude mcp add --transport http --scope local yaji <YAJI_ORIGIN>/mcp --header "X-Yaji-Profile: maintain"
claude mcp login yaji
```

**Codex CLI** 把 `codex.config.toml` 中的雅集段合入配置，再通过浏览器登录。已有同名条目时更新该段，避免重复注册。

```sh
codex mcp login yaji --oauth-client-registration dcr --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
```

也可以省略用途配置，直接使用 `codex mcp add yaji --url <YAJI_ORIGIN>/mcp --oauth-client-registration dcr`。此时发现全部已授权工具。

请在授权页核对实例、账号和用途。模型服务与雅集使用独立的登录配置。`/mcp` 的 OAuth resource 是 `<YAJI_ORIGIN>/mcp`，发现地址为 `/.well-known/oauth-protected-resource/mcp`。不要把 Bearer、Cookie、上传票据或模型密钥放入会话、作品或配置样例。

## 选择用途

两个示例默认 `maintain`。仅查找和复用时将 `X-Yaji-Profile` 设为 `use`，Codex 登录只请求 `yaji:read`。`publish` 增加创作与发版，`maintain` 再增加修复、反馈与运营，`full` 展示全部已获授权的工具。修改配置后重新连接。实际访问权限取决于当前账号、授权范围和作品状态。

## 第一次委托

> 确认我连接的雅集实例和身份。找到整理周报的方法，列出需要哪些材料，先不要安装或上传任何东西。

`llms.txt` 是简短索引。Agent 可通过 `yaji_get_guide` 或 MCP Resources 按任务查阅远程指引。固定版本与可见性应以服务器查询结果为准。

## 可选的本地 Skill

审阅 `yaji/` 后，将整个目录放入客户端的技能目录，如项目中的 `.claude/skills/yaji/` 或 `.agents/skills/yaji/`。保留 `SKILL.md` 和 `showcase.py` 的相对位置。跳过这一步仍可使用全部远程功能。

在作品包以外生成本地预览需要 Python 3。输入与结果应事先脱敏，图片由作者提供。

```sh
python3 yaji/showcase.py --headline '从三条记录到一页周报' --before notes.txt --after weekly.txt --image cover.png --out review
```

`--image` 可省略，`--before` 和 `--after` 可一起省略。输出目录需尚未存在。先检查 `review/review.html`。确认后将 `review/creation.json` 的 `showcase` 合入版本的 `creation`，保留既有来源和能力。图片只用于本地核对，正式封面需从包内另行选取。脚本不会上传、运行作品或自动识别敏感信息。
