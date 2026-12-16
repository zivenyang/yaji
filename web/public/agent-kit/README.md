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

审阅 `yaji/` 后，把整个目录放入客户端的技能目录，如项目中的 `.claude/skills/yaji/` 或 `.agents/skills/yaji/`。本地预览需要 Python 3 和浏览器。请将输出目录建在作品包之外。

```sh
python3 yaji/showcase.py --title '城市漫步' --headline '沿着傍晚的灯光散步二十分钟' --cover city --example 黄昏 request.txt walk.txt --example 清晨 morning.txt plan.txt --out review
```

打开 `review/review.html` 核对作品卡、宽屏主图和分享图的裁切。预览只展示构图，实际排版随设备和站内信息变化。`--example` 可省略或重复提供最多四次，每次传场景名、输入文件和结果文件。场景名限 24 字，脱敏输入和结果各限 800 字。第一组直接出现在作品卡片数据中。脚本不联网、不执行作品，也不会替作者识别敏感内容。

- `--cover` 可选 `atlas` 书刊、`city` 电车、`connector` 连接、`files` 文件夹、`letters` 纸飞机、`mapkit` 路线、`notes` 笔记、`ridge` 山野、`spectrum` 色卡、`tide` 海面。缺省的 `title` 结合标题和作品类型生成插图，预览时可指定 `--kind`。保持标题、类型和模板与站内一致。
- 自定义图片可将 `--cover city` 换成 `--image cover.png --path images/cover.png`。路径须指向同一作品包内的已授权图片。支持 JPEG、PNG 和 GIF，最大 5 MiB，宽 128–4096 像素，高 80–4096 像素。只给 `--image` 时仅在本地预览图片，不生成封面设置参数。
- 确认后，将 `creation.json` 中的 `showcase` 合入版本声明。`cover.json` 提供模板参数，或包内文件路径与 SHA-256。后者要与固定版本的文件清单逐项核对，再补上 `workId`、`versionId` 交给 `yaji_set_work_cover`。更换公开作品封面会立即影响读者看到的所有版本。
