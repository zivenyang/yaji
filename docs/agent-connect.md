# Agent 接入页与 llms.txt

**作品委托**　先用 `yaji_search_capabilities` 查任务，收到固定版交接时用 `yaji_get_creation_recipe` 复核，再取声明和依赖。发布与维护通过官方 MCP 办理。细节见[作品声明](architecture/creation.md)。

Web 侧边栏的 **Agent 接入**（`/connect`）是给操作员和 Agent 的统一下载/配置入口，不是新的雅集 CLI。

## 页面提供

- 当前实例的 MCP 端点与 OAuth 发现地址，可直接复制。
- Claude Code / Codex CLI 的连接命令和项目配置样例；命令使用 `window.location.origin`，本地、内网、公网同一构建。
- 下载：
  - `/agent-kit/yaji-agent-kit.zip`：Claude Code / Codex 配置样例、README、`llms.txt`；不含令牌或二进制。
  - `/llms.txt`：Agent 指南。`llm.txt` 不是 llmstxt.org 约定文件，已删除；nginx 对该路径明确返回 404，避免 SPA 回退把 `index.html` 当成指南返回。
- 明确说明模型配置与雅集 OAuth 分离，自定义模型参数无需官方账号登录。

## 静态文件

| 路径 | 内容 |
|---|---|
| `/connect` | SPA 页面，侧边栏“Agent 接入” |
| `/llms.txt` | Agent 读取的站点指南：端点、OAuth、客户端命令、工具范围、边界；UTF-8 `text/plain; charset=utf-8`（nginx 与 Vite dev/preview 均设置） |
| `/agent-kit/yaji-agent-kit.zip` | 接入包；`web/public/agent-kit/` 为可审查源文件 |
| `/agent-kit/README.md` | 包内说明的在线副本 |

修改 `web/public/llms.txt` 或 `web/public/agent-kit/*` 后，重新生成接入包：

```sh
cd web/public/agent-kit
rm -f yaji-agent-kit.zip
zip -X -q -r yaji-agent-kit.zip README.md llms.txt claude-code.mcp.json codex.config.toml
```

`web/tests/agent-connect.test.ts` 会校验 helper、`llms.txt` 关键词和 ZIP 存在；`make verify` 与 Docker smoke 会覆盖静态文件可访问性。

## P2 更新（2026-12-01）

- `llms.txt` 的工具范围改为 P2：Issues 读（`yaji_list_issues`/`yaji_get_issue`/`yaji_list_issue_labels`）、Issues 写（`yaji_create_issue`/`yaji_comment_issue`/`yaji_update_issue`/`yaji_manage_issue`/`yaji_manage_issue_labels`）、举报（`yaji_submit_report`/`yaji_list_my_reports`/`yaji_list_reports`/`yaji_admin_decide_report`）、管理员 Issue 违规处置（`yaji_admin_moderate_issue`）、通知（`yaji_list_notifications`/`yaji_mark_notification_read`）、只读镜像健康（`yaji_get_mirror_status`）。
- 旧 feedback 工具（`yaji_submit_feedback`、`yaji_track_feedback`、`yaji_resolve_feedback`、`yaji_list_feedback_todo`、`yaji_get_feedback`、`yaji_dismiss_report`）已删除，不得再出现在 Agent 指引、接入包或示例中。
- 报告/Issue 规则：举报永远私密、提交者只看自己的状态；Issue 公开/内部按作品与参与者边界；镜像只读、写操作 405、不转发 Cookie/Bearer。
- 修改 `web/public/llms.txt` 或 `web/public/agent-kit/llms.txt` 后同样需要重新生成接入包；两份 llms.txt 内容保持一致。

## 远程 MCP 候选（2026-12-03）

- `/mcp` 使用路径级 OAuth resource：`<origin>/mcp`，发现地址 `/.well-known/oauth-protected-resource/mcp`；实例 API 仍使用 `<origin>`。两款客户端通过正常登录/同意绑定 `/mcp` 资源，不手工复制 token。 其中 `<origin>` 是实例 canonical origin（`YAJI_PUBLIC_ORIGIN`/`YAJI_DOCKER_PUBLIC_ORIGIN`），不是请求 Host；本地同端口的 `localhost` 与 `127.0.0.1` 视为同一实例：授权页会 308 到 canonical origin，`resource` 的 loopback 别名会归一，换用其它端口/scheme 才会得到 `invalid_target`。
- 工具发现按当前凭据过滤；角色/功能拒绝是工具级 `isError`，只有可补授 scope 才返回 403 challenge。`initialize` 报告 `_meta.yaji.toolSchemaVersion=3`。
- 公开下载默认 `yaji_resolve_package.object.download`（固定 SemVer + SHA/size），票据仅保留给需要登录能力的旧路径。
- 上传新模式（`transferMode="put_grant"`）用 OAuth 做控制面、`X-Yaji-Transfer-Token` 限用途 PUT 做字节；默认关闭，启用前以 `tools/list` 与服务端 `put_grant_disabled` 为准，不静默切换外部适配器。
- Issue 修复用 `yaji_manage_issue(action="resolve", fixedVersionId=...)` 一次关闭并关联。
- 两份 `llms.txt`（`web/public/llms.txt` 与 `web/public/agent-kit/llms.txt`）保持同步；修改后重新生成接入包 ZIP。

## 标准说明

`llms.txt` 是 [llmstxt.org](https://llmstxt.org/) 的社区约定，不是 IETF/W3C 正式标准；本仓库保留它，因为它是 Agent 站点指南的既定文件名。`llm.txt` 不是该约定的一部分，已删除。

## 边界

- 雅集不发布独立 CLI；页面下载的是配置/指南包。
- 模型推理是否离线取决于客户端的自定义模型配置；雅集只要求客户端能访问雅集实例。
- 不要把 OAuth Bearer、Cookie、模型密钥或传输票据放入样例配置；样例只有 `<YAJI_ORIGIN>` 占位符。
