# 雅集 · Docker 部署与中英/黑白主题验收记录

**日期：** 2026-11-29（Asia/Shanghai）
**范围：** 前后端 Docker 镜像与 Compose 服务、前端 zh-CN / en-US 双语、light / dark 黑白主题。
**结论：** 两条新能力均已在本地真实验收；容器栈使用同一套 Go/Web 代码与 PostgreSQL + RustFS 数据卷，nginx 同源反代、独立预览站、OAuth/MCP 和完整 32 项 smoke 均通过。受本机 Docker Hub/registry 网络限制，镜像构建使用参数化的等价本地镜像完成；默认官方镜像参数仍保留，未在正常公网环境实测。

## 1. 环境与端口

| 项 | 值 |
|---|---|
| Docker | 29.9.3（Docker Desktop，arm64） |
| Compose | v2 |
| Go 构建镜像 | 本地等价 `golang-local:1.27`（Go 1.27.1 + git），默认值 `golang:1.27-alpine` |
| 运行镜像 | 本地等价 `user-env-base:latest`（Ubuntu 24.04 + git/wget），默认值 `alpine:3.22` |
| Node 构建镜像 | `node:20-slim`（本地已有；默认值 `node:24-alpine`） |
| nginx 运行镜像 | `nginx:alpine`（1.31.8；默认值 `nginx:alpine`） |
| Web / API / MCP | <http://localhost:18080> |
| 独立预览站 | <http://127.0.0.1:18081> |
| app 调试直连 | `127.0.0.1:18088` |
| 数据 | 复用 `yaji-postgres`、`yaji-rustfs` 卷 |

默认端口使用 18080/18081，避开本机已有的 8080 服务；需要 8080/8081 时必须同时覆盖 `YAJI_WEB_PORT`、`YAJI_PREVIEW_PORT`、`YAJI_DOCKER_PUBLIC_ORIGIN`、`YAJI_DOCKER_PREVIEW_BASE_URL`。

## 2. Docker 构建与启动

实际执行（受限网络参数）：

```sh
YAJI_GO_IMAGE=golang-local:1.27 \
YAJI_RUNTIME_IMAGE=user-env-base:latest \
YAJI_NODE_IMAGE=node:20-slim \
YAJI_NGINX_IMAGE=nginx:alpine \
YAJI_NPM_REGISTRY=https://registry.npmmirror.com \
docker compose --profile stack build
# → exit 0，产出 yaji-app:local、yaji-frontend:local

docker compose --profile stack up -d
# → app / frontend healthy，seed 以 0 退出
```

等价 Makefile 目标：

```sh
make docker-build      # 默认官方镜像；受限网络可先 export 上述 YAJI_* 变量
make docker-up         # up -d --build + scripts/docker-wait.sh
make docker-smoke      # scripts/docker-smoke.sh
make docker-down       # 停止容器，保留卷
```

后端镜像特性：多阶段构建、`CGO_ENABLED=0`、`-trimpath`、非 root `yaji`、`git`/CA/tzdata、`/healthz` 健康检查；依赖已 `go mod vendor`，构建不依赖 Go module proxy。
前端镜像：`pnpm install --frozen-lockfile` + `pnpm build`，nginx 托管 hash 静态资源并反代 `/api/`、`/oauth/`、`/.well-known/`、`/mcp`、`/healthz`；MCP 关闭代理缓冲、读超时 3600s；`/covers`、`/licenses` 保持前端静态。

## 3. 容器栈验收

```text
scripts/docker-smoke.sh（容器栈 + 完整 yaji-smoke）
PASS 16 / FAIL 0
完整 yaji-smoke：PASS 32 / FAIL 0
```

覆盖：

- 前端 `/` 200 且含 SPA 挂载点；`/works/...` try_files 回退；`/covers/*.svg` 由 nginx 返回；hashed `/assets/*.js` 带 `immutable` 长缓存。
- `/api/auth/session` 经 nginx 200（`instance.mode=intranet`）；`linjian` 登录与 CSRF；`/api/me`；seed 作品与公开发现流。
- `/mcp` 未授权 initialize 经 nginx 返回 401 + `WWW-Authenticate: resource_metadata=...`；完整 smoke 覆盖 OAuth + 认证后 MCP initialize/tools/治理。
- 预览站 `/healthz` 200；真实预览票据 URL 可取回内容，CSP `sandbox allow-scripts` + `Cache-Control: no-store`。
- 完整 32 项：注册/登录、OAuth + PKCE、幂等、上传/发版、审批、反馈修复、举报、票据、Fork、撤回、权限审计、MCP scope、最后管理员保护。

## 4. 双语与主题

### 自动化

```text
pnpm typecheck → 通过
pnpm test      → 45 / 45 PASS（原 35 + i18n 6 + theme 4）
pnpm build     → 通过（仅既有 chunk >500kB 提示）
```

新增纯逻辑测试覆盖：

- `resolveLanguage` 存储 > 浏览器 > 默认；`normalizeLanguage`；`interpolate`；`translate` 与 partial catalog 回退；`missingMessageKeys`；`Intl` 日期时间。
- `resolveTheme` 存储 > 系统；`nextTheme`；`applyTheme` dark class + `colorScheme`；系统偏好读取异常容错。
- 常见后端错误 code 的英文映射；未知 code 回退服务端消息。
- 服务端枚举标签（作品类型、运行条件、版本/反馈/审批状态、格式检查）翻译。

### 浏览器实测

Chrome 158，真实后端 + 真实容器栈：

- 首屏：`zh-CN` + 系统深色；切换 English 后 nav 为 Discover / My Works / Saved / Categories，标题 `Discover works`；`<html lang=en-US>`、标题、meta 同步。
- 主题：暗色 token 生效（`dark` class、`colorScheme=dark`、body 背景近黑/前景近白）；点击 Sun 后切为 light，`dark` class 与 localStorage 同步；刷新后语言与主题保持。
- Docker 容器：`http://localhost:18080` 上同样可切换语言/主题；详情 iframe 的预览票据来自 `http://127.0.0.1:18081`，暗色外层与作品自身浅色内容正确共存。
- Admin 页在 English + light 下完整可读；移动端 390px：header 语言/主题按钮、抽屉、底部操作条不溢出，导航与筛选可用。
- 用户生成内容（作品标题/摘要、版本说明、反馈正文、审计理由、显示名、来源标签）按设计保持原文。

![English + dark](/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/home-dark-en.png)
![English + light](/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/home-light-en.png)
![English + light + mobile](/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/mobile-light-en.png)
![Docker preview + dark + zh](/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/docker-preview-dark-zh.png)

## 4.1 预览加载问题修复

浏览器从 `http://127.0.0.1:18080` 打开时，后端只把 `frame-ancestors` 配成 `http://localhost:18080`，Chrome 会因 CSP 拒绝嵌入，表现为预览框空白/破图；从 `localhost:18080` 打开则正常。已修复：

- 后端新增 `YAJI_PREVIEW_FRAME_ANCESTORS` 可选白名单；未显式配置时回退 `PUBLIC_ORIGIN`。
- 当 `PUBLIC_ORIGIN` 是本机回环地址时，自动同时允许 `localhost` 与 `127.0.0.1` 的同 scheme/端口；Docker 默认因此同时支持两种地址。
- 解析器只接受 `http(s)://host[:port]`，拒绝路径、查询串、凭据和片段，避免 CSP 注入；新增单元测试。
- 已在 Chrome 从 `127.0.0.1:18080` 重新加载，iframe 正常渲染，CSP 响应同时包含两个祖先 origin；Docker stack smoke 仍全部通过。

![127.0.0.1 打开时预览正常](/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/docker-preview-127-fixed.png)

## 5. 已知限制与下一步

1. **默认官方镜像未在本机拉取验证**：Docker Hub/proxy.golang.org/registry.npmjs.org 在本机出现 EOF/ECONNRESET；使用本地等价镜像 + npm 镜像完成构建与运行。Dockerfile/Compose 已参数化，正常网络默认使用官方镜像。
2. 只验证 arm64 单平台；未做 amd64 多平台 buildx。
3. 未在真实 HTTPS/外部反向代理/生产域名下验证 `COOKIE_SECURE=true`、OAuth issuer、预览 CSP `frame-ancestors`；当前本地 origin 是 `http://localhost:18080`。
4. 未做 Firefox/Safari 矩阵；当前仅 Chrome 158。
5. 本机自定义模型参数的 Claude Code → Codex CLI → Claude Code 跨客户端链路已在后续验收中跑通（见[双 Agent 端到端验收](agent-e2e-acceptance.md)）；每客户端独立全角色矩阵及 LDAP/OIDC、生产 Gitea/CA、外部审批、备份恢复仍未完成，不属于本轮新增能力。
6. 请求级限速/配额、账号恢复与登录审计 actor 归属仍是下一批事项。
7. 本机 8080 被其它项目占用；Yaji 容器默认改用 18080/18081，未改动其它项目。
