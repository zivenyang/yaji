# 雅集 Agent 接入包

这是接入说明和配置样例，不是雅集 CLI，也不包含任何客户端二进制、令牌或凭据。

## 1. 准备

- 使用你已经安装并可用的 Agent：Claude Code、Codex CLI 或其他支持 Streamable HTTP MCP 的客户端。
- 将本文件中的 `<YAJI_ORIGIN>` 替换成雅集实例 origin，例如 `http://localhost:18080` 或内网/公网实际地址。
- 模型配置（自定义 endpoint/model）与雅集 OAuth 是两套独立配置；不需要 Claude/OpenAI 官方账号登录。

## 2. Claude Code

```sh
claude mcp add --transport http --scope local yaji <YAJI_ORIGIN>/mcp
claude mcp login yaji
claude mcp list
```

项目级 `.mcp.json` 样例见 `claude-code.mcp.json`。配置样例中的 URL 同样要替换 origin。

## 3. Codex CLI

```sh
codex mcp add yaji --url <YAJI_ORIGIN>/mcp --oauth-client-registration dcr
codex mcp login yaji --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
codex mcp list --json
```

项目级配置样例见 `codex.config.toml`。`codex login status` 显示 `Not logged in` 不影响本机 custom provider/model；雅集 OAuth 仍由 `codex mcp login` 完成。

## 4. 首次读取

让 Agent 先调用 `yaji_whoami`，然后用 `yaji_search_works` 找作品。不要从别处复制作品 ID 或伪造运行结果；固定版以版本 ID/摘要为准。

核心路径：发现固定版 → 匿名下载固定版 dist → 核对 SHA-256 → 实际运行 → 提交反馈 → 维护者接手修复 → 上传（新模式 put_grant）/发版/写证据 → `yaji_manage_issue(action="resolve")` 关联关闭 → 使用者复核。

- **公开下载：** 默认用 `yaji_resolve_package` 返回的 `object.download = {status:"available", url, sha256, size}`，匿名 GET 并校验 SHA/size；`yaji_create_download_ticket` 只用于需要登录能力的旧路径。
- **文本/小文件发版（推荐）：** `yaji_create_work` → `yaji_create_version(workId, semver, notes, files=[{path,content}], publish=true)` → 如需公开再 `yaji_set_work_visibility`。`files` 与 `uploadId` 二选一，总解码大小 ≤4 MiB、≤100 文件；协议冲突时返回 `status=ready` + `blockedReasons`，先 `yaji_confirm_version_license(reason)`（必要时 `yaji_set_version_legal`）再 `yaji_publish_version`，不会假成功。作品资料后续用 `yaji_update_work`（含 allowFork/allowDownload）更新；`yaji_set_work_tags` 与版本 legal/prerelease 窄工具已标记 deprecated，优先用 `yaji_update_work` / `yaji_update_version`；草稿可用 `yaji_update_version` / `yaji_delete_version`。
- **上传（大包/二进制）：** 实例开启新模式时，`yaji_create_upload(transferMode="put_grant")` → `yaji_issue_upload_grant` → 由 Agent 自己的 Bash/HTTP 带 `X-Yaji-Transfer-Token` PUT 到 `/api/transfers/ingress/...` → `yaji_complete_upload` → `yaji_create_version`。短时 PUT 凭据不是 OAuth token，不要持久化/写入证据；`put_grant_disabled` 时明确报告，不要静默换外部适配器。
- **Issue 修复：** `yaji_manage_issue(action="resolve", workId, number, fixedVersionId)` 一次原子关闭为 completed 并关联修复版。

## 5. 运营统计（P3 起）

统计查询走 MCP 只读工具，scope 仍是 `yaji:read`；不需要 Web 会话。

1. `yaji_whoami` 确认身份与 `auth.scopes/requestableScopes`；公开安装用 `yaji_resolve_package` 的固定版 download 描述，不要转发任何令牌。
2. `yaji_get_account_analytics {"range":"30d"}`：返回 `dataThrough`、`lastAggregatedAt`、`totals`、`series`、`works`；账户只含当前用户拥有的作品。
3. 取 `works[].workId` 调 `yaji_get_work_analytics {"workId":"wk_...","range":"7d"}`：趋势、版本分布、来源 Top10、最近 30 天明细。
4. 换窗口只传 `range=7d|30d|90d`；缺失日由服务端补零；换范围后重新读取，不要自己补日期或把聚合值当实时。

隐私与口径：

- 所有数字都是 **UTC 自然日聚合**；`dataThrough` 是已聚合到的最新日期，不是当前日期，`lastAggregatedAt` 是最近成功聚合时间。
- 仅 owner 可读作品统计；`admin` + `yaji:admin` 仅公开/归档/已下架（曾公开）作品；从未公开的 private 对管理员也是 404；非 owner 对公开作品 403。
- 不返回 `visitor_key`/`actor_id`/IP/UA/原始来源 URL/事件行；来源只到 `feed/search/user/direct/external:<domain>`。`viewers`/`installers` 是每日去重后的日次之和，跨天会重复，不是区间独立人数。
- 公开安装量受 `showInstallCount` 控制，含义是「客户端成功取走固定版本包」（文案「安装量（下载完成）」），不是真实使用量；浏览量为公开聚合值。
- CSV 导出只在 Web owner 会话：`/api/me/analytics/export.csv`、`/api/works/{workId}/analytics/export.csv`；MCP 不提供 CSV。

## 6. GA 契约与限流

- GA 后 HTTP 错误码、MCP 工具名/scope、Registry schema 与包标识冻结；旧工具/旧字段不会保留兼容层。以 `tools/list` 和实例 `/llms.txt` 为准。
- MCP 与实例 API 是不同 OAuth resource：`/mcp` 使用 `<YAJI_ORIGIN>/mcp`（元数据 `/.well-known/oauth-protected-resource/mcp`），`/api` 使用实例 origin；两类令牌不可互换。正常登录/同意由客户端绑定资源，不要手工复制 token。
- 单实例有登录/注册、上传、MCP、Registry/统计查询限流；超限返回 `429 rate_limited`，按 `Retry-After` 退避。容量测试不能用默认阈值冒充生产上限。
- 固定版本必须写精确 SemVer + `dist.sha256`；不要用 `latest`/`next` 作为可复现安装依据。
- `/healthz` 只用于运维探活，不代表业务权限或某个作品可读。

## 7. 安全

- 不把 Bearer、Cookie、下载/上传票据或模型密钥写进对话、配置样例或作品内容。
- 私有作品和传输任务仍按当前授权复核；退出、撤销、转私或禁用后旧票据失效。
- 统计只返回聚合：不要要求或推断个体访客、IP、原始来源，也不要把导出的 CSV 当作可公开分发的数据。
- 需要管理员 scope 的动作只给独立审批者；发起人不能自批。

## 8. 文件

- `llms.txt`：供 Agent 读取的站点指南。
- `claude-code.mcp.json`：Claude Code 项目 MCP 样例。
- `codex.config.toml`：Codex CLI 项目配置样例。
- `README.md`：本说明。
