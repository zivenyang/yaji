# 雅集 yaji

雅集是面向 Agent 与人的作品库：官方远程 MCP 是 Agent 的主入口，Web 负责发现、预览、交互和查看结果。同一套 Go 业务动作同时服务 Web、MCP 和经授权的 HTTP 传输，权限、版本、审批和审计只在服务端实现。

当前仓库处于**内网首版交付**阶段（P1 发布治理模型已落地，见 [P1 验收记录](docs/verification/p1-acceptance.md)）：本地账号、不可变版本、RustFS 制品、反馈修复闭环、Fork、撤回、独立预览、OAuth/MCP、LDAP 登录与显式绑定已接通；两款客户端已用本机自定义模型参数完成双向业务闭环。本批另完成 HTTPS Gitea + 内网 CA、离线发行包断网冷启动、官方 MCP 边界（确定性客户端）与 PostgreSQL+RustFS 备份恢复，证据见[内网首版验收记录](docs/intranet-release-acceptance.md)。真实组织 LDAP/AD、OIDC、可信外部审批、真实模型现场与 `linux/amd64` 仍未完成。P1 设计/契约见 [发布治理模型](docs/publish-model-redesign.md)、[P1 实施计划](docs/publish-model-p1-plan.md)；完整边界见 [落地检查表](docs/implementation-readiness.md)、[实施契约](docs/api-contract.md) 和 [第一批验收记录](docs/first-slice-verification.md)。

**设计基线：** [「聚八仙」品牌定版 v1.0.0](docs/brand/README.md) · [UI 设计基础](docs/brand/ui-foundation.md)（含正式资产、使用规则与可离线打包的样张）。

## 快速开始

前置：Go 1.27+、Node 24 + pnpm 10、Docker Compose v2。

```sh
cp .env.example .env
make dev
```

打开 <http://127.0.0.1:8088/>；Agent 接入入口在 <http://127.0.0.1:8088/connect>，Agent 指南在 `/llms.txt`。开发账号 `linjian` / `mingjing` / `admin`，密码取 `.env` 的 `YAJI_DEV_PASSWORD`（默认 `yaji-dev-only`，仅本地开发）。

也可以完全用容器运行前后端：

```sh
make docker-build      # 构建 yaji-app 与 yaji-frontend
make docker-up         # Web http://localhost:18080，预览 http://127.0.0.1:18081
make docker-smoke      # 前端 + API + MCP + 预览 + 32 项 smoke
make docker-down
```

默认端口为 18080/18081（避开本机常见 8080 占用）；需要 8080/8081 时同时覆盖端口与 origin，详见 [Docker 部署](docs/docker-deployment.md)。受限网络可用 `YAJI_GO_IMAGE` / `YAJI_RUNTIME_IMAGE` / `YAJI_NODE_IMAGE` / `YAJI_NGINX_IMAGE` / `YAJI_NPM_REGISTRY` 切换到本地等价镜像。

验证：

```sh
make verify             # 格式/静态检查/构建 + Go 单测 + Web 测试与构建
make smoke              # 对运行中的实例走 HTTP + MCP 全链路（32 项 PASS）
make test-integration   # 真实 PostgreSQL + RustFS 集成测试
```

更详细步骤（可选本地 Gitea、Claude Code/Codex CLI 自定义模型与 OAuth、浏览器走查、隔离探针）见 [本地复验手册](docs/local-verification.md)。真实跨客户端业务链路证据见 [双 Agent 端到端验收](docs/agent-e2e-acceptance.md)；容器与双语/主题见 [Docker 与主题验收记录](docs/docker-i18n-verification.md)；复审阻塞修复见 [复审修复验收记录](docs/review-fix-verification.md)。

## 已接通的第一批

- **真实身份**：本地注册/登录/退出、Argon2id、服务端会话、CSRF、禁用账号撤销会话与令牌；无演示身份切换。
- **不可变版本**：PostgreSQL 迁移与触发器、同作品 semver 唯一、逐文件 SHA-256、规范化 digest、原始字节摘要、RustFS 保存原件与预览对象、重复 semver 409。
- **Agent 入口**：OAuth 2.1 + PKCE + 动态客户端注册/预注册、Streamable HTTP MCP（35 个工具）、维护者待办/审批查询/治理撤回/版本验证证据、上传下载票据、operationId 与可续办幂等租约。
- **Agent 接入面板**：Web `/connect` 提供当前实例 MCP/OAuth、Claude Code/Codex 连接命令、`llms.txt` 和 Agent 接入包下载（不含凭据或二进制）。
- **业务闭环**：发现、固定版详情、反馈提交、维护者跟进、关联更晚修复版、提交者查询、举报处置、首次公开审批（可取消/重提）、单版撤回、Fork 独立私有、点赞/收藏（固定版）、审计查询。
- **独立预览**：不同 host/port、票据路径前缀、CSP sandbox、无 Cookie；票据绑定签发会话/访问令牌与可见性，退出/转私/禁用后立即拒绝。
- **Web**：React 19 + TanStack Router + shadcn/ui，登录、发现、详情、Studio、Admin 接入真实 API；未接通项在界面明确标注。
- **双语与主题**：zh-CN / en-US 切换（localStorage + 浏览器语言，首屏无闪烁），light / dark 中性黑白主题（跟随系统或手动切换）；服务端内容保持原文。
- **Docker**：后端多阶段镜像（非 root、`CGO=0`、vendor 依赖、含 git/CA），前端 Node 构建 + nginx 静态/同源反代；Compose `stack` profile 含 app/frontend/seed；独立预览站与 MCP 走 nginx 代理。
- **Git**：受限 host 的 Git 导入（本地测试含真实 Gitea 1.24 HTTP 实例、生产要求 HTTPS + 可信 CA）。

## 目录

```text
backend/        Go 服务、迁移、seed、smoke、集成测试
web/            React SPA
backend/vendor/ Go 依赖快照，支持离线/受限网络构建
web/            React SPA（含 i18n 词典与主题 context）
docs/           产品文档、实施契约、复验手册、验收记录
scripts/        本地启动、集成测试、Gitea 测试源、Docker 验收
docker-compose.yml  PostgreSQL 16 + RustFS 1.0.7；stack profile 的 app/frontend/seed；可选 Gitea 1.24
```

## 安全提醒

- `.env`、token、Cookie 与上传票据不得提交或写入日志；仓库内的密码均为本地开发占位值。
- 预览站执行作者 HTML，但只能通过短时票据读取该版本包内资源；不要把它当作网络隔离或安全背书。
- 本仓库不是生产交付包；生产部署需要 TLS、独立身份/审批通道、密钥管理与备份恢复演练。
