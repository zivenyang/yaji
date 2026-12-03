# 环境与版本（脱敏）

- 验证日期：2026-12-03（Asia/Shanghai）；隔离实例本地时间为 UTC。
- 主机：macOS arm64；Go 1.27.1；Node 24.19.0；Docker 29.9.3。
- 仓库：`/Users/yangziwen/workspace/git/zivenyang/yaji`；HEAD `d995a51`（`efd73e9` + 仅文档提交 `docs/agent-cc-codex-validation-handoff.md`）；产品代码与 GA 基线一致，未修改产品代码。

## 隔离实例

| 项 | 值 |
|---|---|
| compose project | `yaji-p4-mcpverify-e7184d15` |
| 主站 / MCP / OAuth issuer | `http://127.0.0.1:55492` |
| 预览站 | `http://127.0.0.1:55493` |
| PostgreSQL | 独立容器，宿主端口 55484；库 `yaji_p4_mcpverify_e7184d15` |
| RustFS | 独立容器，独立 bucket `yaji-p4-mcpverify-e7184d15` |
| 实例 ID | `yaji-p4-mcpverify-e7184d15` |
| 迁移 | head=16，applied=16，pending=0 |
| seed | 3 用户 / 16 作品 / 19 个版本（另由本轮 Agent 新建作品与版本） |
| 启动方式 | `scripts/ga-isolated-stack.sh up --role mcpverify`（随机端口、独立命名卷；未写 yaji-ga 的库/桶） |

## GA 只读对照

- `yaji-ga`：`http://localhost:18080/mcp`。
- `POST /mcp` 未带凭据返回 `401` + `WWW-Authenticate: Bearer resource_metadata=...`；仅做连通性/协议发现，未写入。
- 未迁移 GA 数据，未写 GA 的库/桶。

## 客户端

| 客户端 | 版本 | MCP 协议 | 配置 | 备注 |
|---|---|---|---|---|
| Claude Code | `2.1.318` | `2025-11-25`（服务端日志） | 每个角色项目目录 `claude mcp add --transport http --scope local <name> <origin>/mcp`；`claude mcp login <name>` | 本轮请求全部 5 个 scope（含 `yaji:admin`），服务端对非管理员裁剪 admin；无 TTY 登录的尝试报 “stdin isn't a terminal”。 |
| Codex CLI | `0.173.0`（本轮由 npm 安装） | `2025-06-18`（服务端日志） | `codex mcp add yaji --url <origin>/mcp`；`codex mcp login yaji --oauth-client-registration dcr --scopes ...` | 本轮 `mcp add` 进入自动 OAuth 等待，随后改用显式登录。启动时有 2 个旧配置键告警（不影响模型）。 |

事后复核：本机 `codex-cli 0.173.0` 的 `mcp add --help` 和 [0.173.0 源码](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/cli/src/mcp_cmd.rs) 均确认 `add` 支持 `--oauth-client-registration`，只用于当次自动登录；`mcp login --help` 同样列出该参数，`--scopes` 为逗号分隔。原“只有 login 支持”的判断已更正。Claude Code 2.1.318 帮助列出交互式 `--no-browser`，本次只复核帮助，未重跑登录。推荐接入和验收流程以[主方案 §2.8](ROOT-CAUSE-AND-FIX-PLAN.md#28-客户端接入配置与登录分开p2-4)为准。

模型：两款客户端沿用本机既有自定义模型配置；未记录、未打印模型密钥。`claude auth status` 显示 `loggedIn:true`；`codex login status` 显示 `Not logged in`，模型仍可用。

## OAuth 说明

- 凭据只存在于客户端密钥链/安全存储与上传适配器进程内；未读取、未打印 access/refresh token、Cookie 或密码。
- 隔离实例的 OAuth 同意页为真实服务端表单（DCR + PKCE S256 + 登录/同意）；本轮按操作者指示由 Agent 自动提交同意表单并回送 loopback 回调。浏览器截图用于 UI 观察，但浏览器窗口自动化在当前环境不稳定，最终以服务端授权码+回调完成认证。详见 REPORT 的“限制”。
- 上传适配器（`scripts/agent-e2e-transfer.py serve`）以独立 OAuth 客户端、owner 身份运行，仅承载字节；Agent 只拿 socket 路径。
- 角色 token 通过不同 MCP 服务器名共存：`yaji`（owner）、`yaji-user`（user）、`yaji-admin`（admin）；未在证据中暴露 token。

## 账号（仅角色）

| 账号 | 角色 | 用途 |
|---|---|---|
| `linjian` | member（owner） | 创建/上传/发布/Issue 处理/修复/统计/申诉 |
| `mingjing` | member（user） | 发现/下载/Issue/评论/举报/收藏/Fork/边界 |
| `admin` | admin | 举报队列/下架恢复/版本隔离/申诉/审计/overview |

密码由隔离栈随机生成，仅用于本次 OAuth 表单，未写入报告/证据。
