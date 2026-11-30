# 雅集第一批 · 本地复验手册

**状态：** 2026-11-29 第一版实施记录。本手册的命令均在本仓库根目录执行，默认只用于本地开发或受控内网试点。
生产部署需要独立的 TLS、身份、审批、备份恢复与容量配置，不能直接沿用这里的开发默认值。

## 1. 前置

- Go 1.27+、Node 24 + pnpm 10、Docker（Compose v2）。
- 不引入 Redis；需要 PostgreSQL 与 RustFS。
- 产物格式：单 HTML、打包 SPA、Skill ZIP，上限 10 MiB。
- 首次安装 Go/npm 依赖和拉取镜像仍可能访问公网；业务运行不依赖公网 CDN。

检查：

```sh
go version && node --version && pnpm --version && docker version
```

## 2. 一键本地启动

```sh
cp .env.example .env          # 开发默认值；生产必须替换全部秘密
make dev                      # up + seed + 构建 Web + 前台启动服务
```

`make dev` 依次执行：

1. `docker compose up -d` 启动 PostgreSQL（`127.0.0.1:55432`）与 RustFS（`127.0.0.1:59000`）。
2. `go run ./cmd/yaji-seed` 自动迁移并幂等写入样例（真实字节上传 RustFS、真实摘要）。
3. `pnpm build` 构建 `web/dist`。
4. `go run ./cmd/yajid` 启动主站（`http://127.0.0.1:8088`）与独立预览站（`http://localhost:8089`）。

浏览器打开 `http://127.0.0.1:8088/`。停止服务用 `Ctrl-C`，基础设施用 `make down`（不会删除卷）。

常用变体：

```sh
make up            # 只启动 PostgreSQL + RustFS
make seed          # 只迁移 + seed（需先 make up）
make run           # 只启动服务（需已构建 web/dist）
make dev-web       # Vite 开发服务器 http://127.0.0.1:4173，/api 代理到 8088
make gitea         # 可选：启动本地 Gitea 测试源（127.0.0.1:13000）
make smoke         # 对运行中的实例跑 HTTP + MCP 全链路（32 项）
make test-integration  # 专用 yaji_test 库 + yaji-test bucket 的 Go 集成测试
make verify        # gofmt/vet/build + Go 单测 + Web typecheck/test/build
```

开发样例账号（仅本地开发，密码由 `.env` 的 `YAJI_DEV_PASSWORD` 决定，默认 `yaji-dev-only`）：

| 账号 | 角色 | 用途 |
|---|---|---|
| `linjian` | 成员 | `weekly-notes` / `trail-spa` 等维护者 |
| `mingjing` | 成员 | 反馈/举报提交者，`ridge` 维护者 |
| `admin` | 管理员（应急） | 审批、精选、单版撤回、审计 |

`YAJI_MODE=public` 时 seed 拒绝执行，避免误写演示账号。

## 3. 可复跑验收

### 3.1 全链路 smoke

```sh
# 终端 1：保持 make dev 运行
# 终端 2：
make smoke
```

预期最后一行：`结果：PASS 32 / FAIL 0`。覆盖：

- 实例会话、注册、登录、OAuth 发现、DCR + PKCE + token；
- MCP 无令牌 401 + `resource_metadata`、initialize、tools/list、whoami；
- 幂等同 key 同体重放、不同体 409；
- MCP `create_upload` + HTTP PUT 原始字节 → MCP `create_version`（ready）→ `publish_version`；
- 首次公开 202 审批、管理员批准、一次性消费；
- 发现流与固定版语义（非法 version 404 不回退）；
- quality 反馈、维护者待办、multipart 新版本、旧版仍可取、修复版关联与解决；
- 举报提交/处置（内部理由不公开、不自动撤回内容）；
- 预览/下载票据、Fork 独立私有、推荐版撤回不回退、旧票据失效；
- 权限拒绝记 denied 审计、MCP scope 不足、管理员治理工具、最后管理员保护。

smoke 默认会把测试作品转私有、撤回测试版本、停用临时账号；审计保留。`-keep` 保留现场。

### 3.2 Go 测试与 Web 构建

```sh
make verify                 # 格式、vet、构建、单测、Web typecheck/test/build
make test-integration       # 真实 PostgreSQL + RustFS 集成测试
```

集成测试会 `TRUNCATE` 专用测试库；脚本拒绝数据库名不含 `test` 的 DSN。没有 Docker 时可用已有的测试库与 S3 环境变量覆盖：

```sh
YAJI_TEST_DATABASE_URL=... YAJI_TEST_S3_ENDPOINT=... make test-integration
```

### 3.3 真实本地 Gitea 导入

本地 Gitea 是测试源，不是生产实例；示例用 HTTP 仅用于本地验证，上传的仓库内容只是静态样例。

```sh
# 在 .env 中临时允许本地 http 测试源（生产保持 false）
# YAJI_GIT_ALLOW_INSECURE=true
make gitea                  # compose 启动 Gitea 1.24 + 创建 yaji/ridge-site + 推送样例 dist
```

重启服务使配置生效后，用 API 导入（示例）：

```sh
# 登录维护者，取 CSRF
curl -s -c /tmp/linjian.cookies -H 'Content-Type: application/json' \
  -X POST http://127.0.0.1:8088/api/auth/login \
  -d '{"username":"linjian","password":"yaji-dev-only"}' | jq .
CSRF=$(awk '$6=="yaji_csrf"{print $7}' /tmp/linjian.cookies)

# 创建私有 site 作品
WORK=$(curl -s -b /tmp/linjian.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' -X POST http://127.0.0.1:8088/api/works \
  -d '{"title":"Gitea 本地快照","kind":"site","summary":"从本地 Gitea 导入的 dist 快照。","tags":["Gitea","地图"]}' \
  | jq -r .id)

# 导入 dist 子目录，解析 commit；结果 status=ready，需显式发布
curl -s -b /tmp/linjian.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' -X POST \
  "http://127.0.0.1:8088/api/works/$WORK/git-import" \
  -d '{"url":"http://127.0.0.1:13000/yaji/ridge-site.git","ref":"main","subdir":"dist","semver":"v1.0.0","notes":"本地 Gitea 快照。"}' | jq .
```

预期返回 `commit`（40 位 SHA）、`version.files`（`assets/app.js`、`assets/site.css`、`index.html`）与 `job.status=succeeded`；公开视图只显示来源标签和 commit，不显示仓库 URL。

生产/内网正式验收应使用 HTTPS Gitea + 受信任 CA（`YAJI_GIT_CA_FILE`），并在断公网的执行位置重跑。

### 3.4 真实客户端连接与自定义模型验收

先验证客户端 OAuth 建联与 MCP 连接，再使用本机已配置的自定义模型参数执行真实工具调用。模型配置是操作员本机私有配置，不要把 `ANTHROPIC_AUTH_TOKEN`、Codex provider token 写进命令、聊天或证据。

**本轮实测（2026-11-30）：** Claude Code 2.1.318 使用本机 `~/.claude/settings.json` 自定义 endpoint，Codex CLI 0.171.0-alpha.13.2 使用 `~/.codex/config.toml` 的 `custom` provider / `gpt-6.2-sol`，均未执行官方登录；`codex login status` 实测为 `Not logged in`。已跑通两条独立跨客户端链路（Claude 使用者→Codex 维护者→Claude 复核；Codex 使用者→Claude 维护者→Codex 复核），详见[双 Agent 端到端验收](agent-e2e-acceptance.md)。

**Claude Code（2.1.318 实测）**

```sh
# 1. 预注册一个本地回调客户端（生产建议预注册；输出 client_id）
curl -s -X POST http://127.0.0.1:8088/oauth/register \
  -H 'Content-Type: application/json' \
  -d '{"client_name":"Claude Code local","redirect_uris":["http://localhost:61337/callback"]}' | jq .
# 2. 使用隔离配置目录，避免改动 ~/.claude.json
export CLAUDE_CONFIG_DIR=/tmp/yaji-claude-config
mkdir -p "$CLAUDE_CONFIG_DIR"
claude mcp add --transport http --scope user --client-id <client_id> --callback-port 61337 \
  yaji http://127.0.0.1:8088/mcp
# 3. 交互式登录；用本地账号同意授权。完成后终端显示 Authenticated。
claude mcp login yaji
# 4. 新进程健康检查
claude mcp list
# 预期：yaji: http://127.0.0.1:8088/mcp (HTTP) - ✔ Connected
# 5. 清理本机凭据与配置
claude mcp logout yaji
claude mcp remove yaji --scope user
rm -rf "$CLAUDE_CONFIG_DIR"
```

**Codex CLI（0.171.0-alpha.13.2 实测）**

```sh
# 使用本机已安装、已配置 custom provider/model 的 codex；不执行 codex login
codex mcp add yaji --url http://127.0.0.1:8088/mcp --oauth-client-registration dcr
# 交互式登录雅集；本地测试账号同意授权后显示 Successfully logged in
codex mcp login yaji --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
# 预期 auth_status 为 o_auth
codex mcp list --json
```

实际运行命令示例（非交互模型调用；只在隔离测试实例使用）：

```sh
# Claude Code：本机自定义模型配置 + 已登录 yaji MCP
claude -p '<任务提示>' --allowedTools 'mcp__yaji__* Bash' --dangerously-skip-permissions --output-format stream-json --verbose
# Codex CLI：本机 custom provider/model + 已登录 yaji MCP
codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox --json -C <工作目录> '<任务提示>'
```

私有传输/断线/首次公开审批的模型实测仍未完成。

### 3.5 浏览器走查

1. 未登录打开首页：只见公开作品封面和摘要，页面 DOM 中 `iframe` 数为 0；无演示身份切换。
2. 登录 `mingjing`，打开「周报速写」固定版 `v1.2.0`：Skill 以只读文本显示；提交版级反馈。
3. 登录 `linjian` →「我的」→「待我处理」：开始跟进、关联 v1.2.1、填写可见处理说明并解决。
4. 回 `mingjing` →「我的」→「我提交的」：查看回复、修复版链接，旧版 v1.2.0 仍可打开核对。
5. 打开「山脊线」详情：预览来自 `http://localhost:8089` 的票据 iframe，`sandbox="allow-scripts"`；新窗口锁定同一版本。
6. `admin` →「管理」：公开内容/版本、审批、举报处置、成员、审计、实例设置（后两者为明确未接入/只读）。
7. 私有作品、未登录的私有固定版、已撤回版的新请求均应 404；固定版非法参数不应回退推荐版。
8. 窄屏 390px：抽屉导航、筛选横向滚动、详情底部操作条可用。

浏览器隔离探针（可重复）：

- 预览 HTML 尝试 `fetch('http://127.0.0.1:8088/api/auth/session',{credentials:'include'})` → 被 CSP/CORS 阻断；
- `document.cookie`/`localStorage` → 因缺少 `allow-same-origin` 抛错；
- iframe 内执行 `top.location=...` → 主站地址不变（iframe sandbox 阻断顶层导航）；
- 直接打开无票据资源地址 → 404；
- 撤回/转私后，之前获得的预览票据 → 404；
- `YAJI_PREVIEW_ENABLED=false` 启动临时实例 → 预览路径与 preview-ticket 均 404。

### 3.6 前后端 Docker 部署

```sh
make docker-build       # 后端 yaji-app:local + 前端 yaji-frontend:local
make docker-up          # 默认 http://localhost:18080，预览 http://127.0.0.1:18081
make docker-smoke       # 容器内 HTTP/MCP/预览 + 完整 32 项
make docker-down        # 停止容器，保留数据卷
```

容器栈在 Compose `stack` profile 中，默认不启动，不改变前面 `make up` / `make dev` 的流程。默认端口 18080/18081，避开本机常见的 8080；需要 8080/8081 时同时覆盖 `YAJI_WEB_PORT`、`YAJI_PREVIEW_PORT`、`YAJI_DOCKER_PUBLIC_ORIGIN`、`YAJI_DOCKER_PREVIEW_BASE_URL`。

受限网络/Docker Hub 不可达时，使用本地等价镜像和 npm 镜像完成验收（默认仍为官方镜像）：

```sh
YAJI_GO_IMAGE=golang-local:1.27 YAJI_RUNTIME_IMAGE=user-env-base:latest YAJI_NODE_IMAGE=node:20-slim YAJI_NGINX_IMAGE=nginx:alpine YAJI_NPM_REGISTRY=https://registry.npmmirror.com docker compose --profile stack build
```

预期：`docker compose --profile stack ps` 中 app/frontend healthy、seed 已退出 0；`make docker-smoke` 输出容器栈检查 PASS 20 / FAIL 0 与完整 smoke PASS 32 / FAIL 0。容器与本地 `make dev` 共用 PostgreSQL/RustFS 数据卷，两种模式不宜同时做写操作验收。

### 3.7 中英双语与黑白主题

- header 右侧 `Languages` 按钮切换 中文/EN；`Sun/Moon` 按钮切换 light/dark；移动端 header、抽屉和账户菜单也可用。
- 切换后 `document.documentElement.lang`、`dark` class、`color-scheme`、`localStorage['yaji.lang']`、`localStorage['yaji.theme']` 同步；刷新保持；首屏无闪烁。
- 在 zh/en × light/dark 下检查首页、登录弹窗、作品详情、预览页、Studio、Admin 和 390px 窄屏；用户生成内容保持原文是预期行为。
- `make verify` 中的 Web 测试包含 i18n/theme 纯逻辑用例（当前 45 项）。

### 3.8 复审安全回归（本轮新增）

- **私有预览随授权失效**：所有者申请私有预览并打开 200 → 退出登录 → 同一 URL 匿名请求必须 404；访问令牌撤销同理；作品转私后旧公开票据 404，重新公开也不复活。
- **审批不可复用**：私有作品申请公开后修改作品，再申请应得到新的 `approvalId`，旧审批为 `cancelled`；作者保持/设回私有时 pending 审批取消，旧审批 approve 返回 409。
- **治理 scope**：管理员角色但 OAuth token 只有 `yaji:read` 时，举报 `internalReason` 不可见、管理读取被拒；需要 `yaji:admin`。
- **Agent 续办**：官方 MCP 可调用 `yaji_list_feedback_todo`、`yaji_get_approval`、`yaji_admin_withdraw_version`、`yaji_record_version_evidence`；版本详情 `evidence` 有记录。
- **幂等恢复**：写事务和幂等结果一起提交；响应丢失用原键取回原操作。活跃事务返回 processing；未提交可补做；旧无结果租约到期返回 outcome_unknown，不自动创建第二个对象。见[本批 Agent 验收](agent-e2e-acceptance.md)。
- **部署开关**：`YAJI_MODE=public YAJI_PREVIEW_ENABLED=false YAJI_REGISTRATION_ENABLED=false` 重建后，session 状态、注册 403、预览 404、seed 跳过；恢复后正常。
- **传输日志**：docker-smoke 会创建下载票据并检查 nginx 日志；完整 token 不应出现，只应有 `/api/transfers/downloads/[redacted]`（uploads 同理）。
- **收藏固定版**：`/api/me/bookmarks` 返回固定 versionId；Web 收藏链接带 `?version=`；撤回收藏显示不可用，不自动打开推荐版。
- **下载原件名**：新上传单 HTML 下载头应是原 `.html` + `text/html`；生成 ZIP 才是 `.zip` + `application/zip`。旧单文件包由迁移 0003 回填。

完整失败用例与容器证据见 [复审修复验收记录](review-fix-verification.md)。

### 3.9 Agent 接入页与 llms.txt

```sh
BASE=http://127.0.0.1:8088
curl -fsS "$BASE/connect" | grep -q 'id="root"'
test "$(curl -s -o /dev/null -w "%{http_code}" "$BASE/llm.txt")" = 404
curl -fsSI "$BASE/llms.txt" | grep -qi 'content-type: text/plain; charset=utf-8'
curl -fsS "$BASE/llms.txt" | grep -E '/mcp|claude mcp add|codex mcp add|yaji_whoami'
curl -fsS -o /tmp/yaji-agent-kit.zip "$BASE/agent-kit/yaji-agent-kit.zip"
unzip -l /tmp/yaji-agent-kit.zip
```

页面应显示当前 origin 的 MCP/OAuth 地址、Claude Code / Codex CLI 命令和两个下载入口；`llms.txt` 必须返回 `text/plain; charset=utf-8`（Vite dev/preview 与 nginx 都已设置）；接入包只含配置样例、README 与 Agent 指南，不含凭据或二进制。浏览器实测 `/connect`、`/llms.txt` 和 ZIP 下载均可用。

## 4. 数据与故障排查

- 数据重置（会删除本地开发库与对象，仅限本地）：`docker compose --profile stack down -v && make up && make seed`；容器与宿主机共用卷。
- `YAJI_WEB_DIST`：从 `backend/` 启动时自动向上查找仓库根的 `web/dist`；也可设置绝对路径。
- 主站启动但 `/` 404：确认已 `pnpm build`，且 `YAJI_WEB_DIST` 指向存在的 `index.html`。
- 预览 iframe 空白/破图：先看浏览器控制台是否 CSP `frame-ancestors` 拒绝；主站 origin 必须与后端 `YAJI_PUBLIC_ORIGIN` 或 `YAJI_PREVIEW_FRAME_ANCESTORS` 匹配。本地回环地址会自动同时允许 `localhost` 与 `127.0.0.1` 同端口；自定义域名/反代时显式设置白名单并保持主站 origin 一致。确认票据未过期、版本仍 `published` 且作品可见。
- Gitea 导入报 `insecure_git_url`：本地测试需显式 `YAJI_GIT_ALLOW_INSECURE=true`；生产应配置 HTTPS 与 CA。
- `make gitea` 端口冲突：本地 Gitea 固定 `127.0.0.1:13000`，不要与其他容器共用。
- smoke 失败：先确认服务已启动、seed 已执行、端口与 `.env` 一致；smoke 的错误会输出 HTTP 状态与服务端错误码。

## 5. 明确边界

- 这是第一批真实切片，不是完整首版。LDAP/OIDC 登录与绑定、公网 GitHub/GitLab 适配、真实外部审批通道、独立 worker/重试、PDF.js/Office、全文搜索、备份恢复演练、多浏览器矩阵仍待实现或补验。
- 真实双客户端业务闭环、真实内网 Gitea/CA、生产 TLS 与审批环境必须在现场验收；本手册的测试替身通过不计为真实集成通过。
- 已下载/已加载的内容无法追回；撤回与转私只保证后续请求被拒绝。
- 摘要用于核对字节，不是安全背书。
