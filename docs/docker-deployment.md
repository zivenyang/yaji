# 雅集 · Docker 容器化部署

[M5 多方只读](m5-identity.md)默认关闭。将[登记模板](../deploy/release/m5.example.json)按需裁剪后与各自证书放到包外 `YAJI_IDENTITY_DIR`，设 `YAJI_M5_FILE=/run/yaji-identity/m5.json`。示例集中和双边分别使用容器 8447、8448。设置 `YAJI_M5_CENTRAL_PORT`、`YAJI_M5_DIRECT_PORT` 为对应的固定回环端口，默认 0 表示 Docker 随机分配。新增来源需另配独立监听、CA 和端口映射。内网 Host 必须与 internal 一致，保留端到端 mTLS。公网只发布主站，禁止转发 /internal/。

[M4 接收端](m4-identity.md)默认停写。受控登记通过 `YAJI_IDENTITY_DIR` 只读挂载，`YAJI_WRITERS_FILE` 指向容器路径。集中沿用平台内网端口。双边写使用独立 `YAJI_WRITE_PORT` 到 8446 的回环映射，外部访问需经受控网络保留 TLS、证书身份和 Host。不要在公开反代上转发内部接口。

**状态：** 2026-11-29 第一版容器化验收记录。本文命令均在仓库根目录执行，默认只用于本地开发或受控内网试点；生产部署另有硬性替换项，见第 7 节。

容器化栈与本地 `make dev` 是**同一套 Go/Web 代码和同一组 PostgreSQL + RustFS 数据卷**，区别只在进程边界与端口（见第 9 节）。它不能替代生产所需的 TLS、身份、审批、备份恢复与容量配置。

## 1. 拓扑

```text
浏览器
  │  http://localhost:18080
  ▼
frontend（nginx 容器，127.0.0.1:18080 -> 80）
  │  静态 SPA /assets /covers /licenses
  │  /api/ /oauth/ /.well-known/ /healthz /mcp
  ▼
app（Go 容器，127.0.0.1:18088 -> 8088；预览 127.0.0.1:18081 -> 8089）
  │  PostgreSQL（postgres:5432，宿主机 127.0.0.1:55432）
  └  RustFS（rustfs:9000，宿主机 127.0.0.1:59000）
```

- `app`：`yajid` 主站/API/OAuth/MCP（8088）+ 独立预览站（8089），非 root 运行。
- `frontend`：nginx 提供 `web/dist` 静态 SPA，并把同源接口反代到 `app:8088`。
- `seed`：复用 `yaji-app:local` 镜像运行 `/app/yaji-seed`，一次性、幂等、`restart: no`。
- `postgres` / `rustfs`：复用仓库原有的 compose 服务与数据卷，`make up` 和容器栈共享数据。

三个新服务都在 compose `stack` profile 中，**默认不启动**，不改变 `make up` / `make dev` 的既有行为。

## 2. 前置

- Docker Engine / Docker Desktop，Docker Compose v2（本文用 Compose v2 语法验证）。
- 仓库根目录可写；首次构建需要能访问 Docker 镜像源与 npm registry。Go 依赖已 vendor 到 `backend/vendor`，构建不再需要 Go module proxy。
- 宿主机端口 `18080`、`18081`、`18088` 可用。若被其它项目占用（例如别的 compose 服务的 `0.0.0.0:8080`），请为本项目另选空闲端口，否则 `frontend` 无法启动。
- 验收脚本需要 `curl`、`python3`；完整链路 smoke 需要 Go 1.27+（或预置 `backend/yaji-smoke`）。
- [M3.5 独立部署](m3.5-identity.md)使用本地登录，无需平台密钥。选择 [M2 平台身份](m2-identity.md)时要求外部 HTTPS、独立的 oiam issuer、内部 mTLS 和应用准入。先准备包外证书目录与测试 UUID。注册回调使用浏览器可达的主站 origin，18080 是 TLS 代理的上游端口。
- seed 只生成展示数据。测试成员经平台登录建档，管理员由受审计命令按 issuer 和 UUID 显式授予。

## 3. 构建镜像

默认使用官方镜像（Dockerfile 内的 ARG 默认值）：

| 参数 | 默认值 | 说明 |
|---|---|---|
| `YAJI_GO_IMAGE` | `golang:1.27-alpine` | 后端构建阶段（Go 1.27、CGO 关闭、`-trimpath`） |
| `YAJI_RUNTIME_IMAGE` | `alpine:3.22` | 后端运行阶段（镜像内检测 apk/apt 补齐 git/ca-certificates/tzdata） |
| `YAJI_NODE_IMAGE` | `node:24-alpine` | 前端构建阶段（安装 pnpm 10.12.4，frozen lockfile） |
| `YAJI_NGINX_IMAGE` | `nginx:alpine` | 前端运行阶段 |

```sh
make docker-build
# 等价于
docker compose --profile stack build
```

受限网络/离线环境可用等价本地镜像覆盖参数（官方镜像拉取失败时也可以这样完成验收）：

```sh
YAJI_GO_IMAGE=golang-local:1.27 \
YAJI_RUNTIME_IMAGE=user-env-base:latest \
YAJI_NODE_IMAGE=node:20-slim \
YAJI_NGINX_IMAGE=nginx:alpine \
YAJI_NPM_REGISTRY=https://registry.npmmirror.com \
docker compose --profile stack build
```

- 后端：`go build -mod=vendor -trimpath` 产出 `yajid`、`yaji-seed`；运行镜像内为非 root `yaji` 用户，`ENTRYPOINT /app/yajid`，`HEALTHCHECK` 调用 `/healthz`。依赖 vendor 化后可在无 Go module proxy 的受限网络构建。
- 前端：`pnpm install --frozen-lockfile` + `pnpm build`；运行镜像复制 `web/nginx.conf` 到 `/etc/nginx/conf.d/default.conf`，静态目录 `/usr/share/nginx/html`。
- 构建上下文由 `backend/.dockerignore`、`web/.dockerignore` 裁剪，本地 `.env`、二进制、`node_modules`、`dist` 不进入镜像。

## 4. 启动 / 停止 / 日志 / seed

```sh
make docker-up        # docker compose --profile stack up -d --build + 等待健康 + seed 完成
make docker-down      # 停止容器，保留数据卷
make docker-logs      # 跟踪 app/frontend/seed 日志
make docker-seed      # 在容器内重新执行幂等 seed（make docker-up 已自动执行一次）
make docker-smoke     # 容器栈验收：HTTP/MCP/预览，失败非零
```

`make docker-up` 完成后：

- Web（含 `/api`、`/oauth`、`/mcp`）：<http://localhost:18080>
- 独立预览站：<http://127.0.0.1:18081>
- app 调试直连（仅本机）：<http://127.0.0.1:18088>
- 健康检查：`curl -fsS http://localhost:18080/healthz`、`curl -fsS http://127.0.0.1:18081/healthz`

注意：默认 `YAJI_DOCKER_PUBLIC_ORIGIN=http://localhost:18080`。预览 CSP 对回环地址会自动同时允许 `localhost` 与 `127.0.0.1` 的同端口，因此本地用两者打开都能嵌入预览；OAuth issuer / Cookie 始终以 `YAJI_DOCKER_PUBLIC_ORIGIN` 为 canonical origin，建议固定使用 `localhost:18080`。用 `http://127.0.0.1:18080` 打开授权页会自动 308 到 canonical origin；携带的 `resource` 若是同 scheme/端口的 loopback 别名也会归一为 canonical resource，不再返回不直观的 `400 invalid_target`。端口/scheme 与 canonical origin 不一致（例如 `127.0.0.1:18081`、`https://127.0.0.1:18080`）仍会被拒绝，错误信息会给出应使用的 canonical origin。预览站默认 origin 是 `http://127.0.0.1:18081`。默认预览 origin 模式是 path（`/pv/{ticket}/...`）；需要完整 SPA/history/storage 时用 host 模式：`YAJI_PREVIEW_HOST_MODE=host` + `YAJI_PREVIEW_WILDCARD_HOST=pv.example.com`，并准备 `*.pv.example.com` 泛解析 DNS 与泛域名 TLS 证书。主站 nginx 的 CSP 需同时设置 `YAJI_DOCKER_PREVIEW_CSP_ORIGIN=https://*.pv.example.com`（只允许该独立预览域的 scheme/host，不要写成任意 `https:`）；只用 `YAJI_DOCKER_PREVIEW_BASE_URL` 会保留 path 单 origin，host 模式 iframe/PDF fetch 会被 CSP 拦截。生产域名需要额外 origin 时设置 `YAJI_PREVIEW_FRAME_ANCESTORS`（空格/逗号分隔），并使用与真实访问地址一致的主站 origin。需要 8080/8081 时同时覆盖四个变量（见第 5 节），不要让端口与 origin 不一致。

只启动不重建：

```sh
docker compose --profile stack up -d
```

显式重新 seed：

```sh
docker compose --profile stack run --rm seed
```

seed 使用真实字节上传 RustFS 并计算摘要；重复执行幂等，不覆盖已存在版本；`YAJI_MODE=public` 时拒绝执行。

## 5. 端口

默认使用 `18080`（Web）与 `18081`（预览），避开常见被占用的 `8080`。如确需 `8080/8081`，必须同时覆盖端口与 origin，不要在浏览器里混用 host/port：

```sh
YAJI_WEB_PORT=8080 YAJI_PREVIEW_PORT=8081 \
YAJI_DOCKER_PUBLIC_ORIGIN=http://localhost:8080 \
YAJI_DOCKER_PREVIEW_BASE_URL=http://localhost:8081 \
docker compose --profile stack up -d --build
```

| 宿主机 | 容器 | 服务 | 说明 |
|---|---|---|---|
| `127.0.0.1:18080` | `frontend:80` | Web | 唯一推荐入口，SPA + 同源接口 |
| `127.0.0.1:18088` | `app:8088` | app 调试 | 绕过 nginx 直连，仅本地排查 |
| `127.0.0.1:18081` | `app:8089` | 独立预览站 | 票据路径 `/pv/{ticket}/...` |
| `127.0.0.1:55432` | `postgres:5432` | PostgreSQL | 与 `make up` 共用 |
| `127.0.0.1:59000` | `rustfs:9000` | RustFS S3 | 与 `make up` 共用 |
| `127.0.0.1:59001` | `rustfs:9001` | RustFS 控制台 | 仅本地 |

`app` 与 `frontend` 的健康检查分别调用 `/healthz` 与静态 `/`，compose 依赖为
`frontend -> app -> postgres/rustfs`，`seed -> app`。

## 6. 验收

```sh
make docker-smoke
```

脚本 `scripts/docker-smoke.sh` 对运行中的 compose 栈做真实检查：

- 前端 `/` 200 且包含 SPA 挂载点；未知页面路径 try_files 回退 200；`/covers/*.svg` 由 nginx 静态返回（未代理到后端）；hashed `/assets/*` 带 `immutable` 长缓存。
- `GET /api/auth/session` 经 nginx 返回 200（`instance.mode=intranet`）。
- 平台成员登录、`yaji_csrf` Cookie、`GET /api/me`、`/api/me/works` 与公开发现流的 seed 数据。
- `POST /mcp` `initialize` 经 nginx 返回 200；未授权 `tools/list` 返回 401 + `WWW-Authenticate: resource_metadata=...`。
- 预览站 `/healthz`；创建真实预览票据并访问票据 URL（path 模式 CSP `sandbox allow-scripts`；host 模式 `allow-scripts allow-same-origin`；均 `Cache-Control: no-store`）。
- 本机有 Go 时额外运行 `backend/cmd/yaji-smoke` 完整 32 项（`YAJI_SMOKE_FULL=0` 可跳过）。

任一项失败脚本返回非零；`yaji-smoke` 默认清理临时账号/作品，审计记录保留，`-keep` 可保留现场（`make docker-smoke` 暂不透传参数，可直连运行）：

```sh
cd backend && YAJI_SMOKE_BASE_URL=http://localhost:18080 \
  YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 go run ./cmd/yaji-smoke -keep
```

另可按第 7 节的浏览器路径人工走查：登录 → 发现流 → 固定版详情 → 预览 iframe → 工作台/管理。

## 6.1 安全开关与 origin/Git CA

Compose 直接转发这些环境变量（shell 环境优先于 `.env`），用于本地演练和部署边界验证：

```sh
# 关闭预览、切换实例模式；seed 会因 public 自动跳过
YAJI_MODE=public \
YAJI_PREVIEW_ENABLED=false \
docker compose --profile stack config

# 自定义预览来源/旧票据/审批不可回退；主站 origin 必须与浏览器实际地址一致
YAJI_DOCKER_PUBLIC_ORIGIN=https://yaji.example.com \
YAJI_DOCKER_PREVIEW_BASE_URL=https://preview.example.com \
YAJI_PREVIEW_FRAME_ANCESTORS='https://yaji.example.com https://www.yaji.example.com' \
docker compose --profile stack up -d

# 内网 Git CA：宿主机文件只读挂载到容器固定路径
YAJI_GIT_CA_HOST_FILE=/srv/private/internal-ca.pem \
YAJI_GIT_CA_FILE=/etc/yaji/git-ca.pem \
YAJI_GIT_ALLOW_INSECURE=false \
docker compose --profile stack up -d
```

- 默认预览 origin 使用 `http://127.0.0.1:18081`，主站使用 `http://localhost:18080`，两者 host 不同，避免只靠端口区分 Cookie 域。
- `YAJI_GIT_ALLOW_INSECURE` 默认 false；只有本地 HTTP Gitea 测试才显式设 true。
- `deploy/empty-ca.pem` 是未配置 CA 时的空占位挂载；设置 `YAJI_GIT_CA_FILE` 时必须同时提供 `YAJI_GIT_CA_HOST_FILE`。
- 公开模式不会再由 seed 写开发账号：`public` 时 seed 容器以 0 跳过。

## 7. 生产部署必须替换/确认

本仓库**不是生产交付包**。把容器栈放到生产/公网前，至少要完成：

1. **秘密全部替换**（不要沿用默认值）：
   - `YAJI_SESSION_SECRET`：≥32 字符的随机值，轮换会使现有 OAuth state 失效；
   - `YAJI_DB_PASSWORD`、`YAJI_S3_ACCESS_KEY`、`YAJI_S3_SECRET_KEY`；
   - `YAJI_IDENTITY_DIR` 使用独立只读目录，禁止在生产写入 seed。
   - 建议用编排平台的 secret 注入，不写入镜像或仓库。
2. **HTTPS**：在 frontend 之前增加 TLS 终止（外部 nginx/Traefik/云 LB），不要把 18080/18088/18081 直接暴露公网；nginx 已保留上游的 `Host`、`X-Forwarded-Proto`、`X-Forwarded-For`。
3. **Cookie 安全**：设置 `YAJI_COOKIE_SECURE=true`（本 compose 默认 `false`，仅本地 http）。
4. **origin 正确**：
   - `YAJI_DOCKER_PUBLIC_ORIGIN` = 浏览器实际访问的 HTTPS origin（如 `https://yaji.example.com`）；
   - `YAJI_DOCKER_PREVIEW_BASE_URL` = 预览站实际 origin（如 `https://preview.yaji.example.com`），**必须与主站不同 host**，否则预览隔离失效；
   - 两者都要与外部反向代理最终暴露的地址一致，否则 OAuth issuer、Cookie、预览 CSP 全部错位。
5. **实例模式**：公网/生产使用 `YAJI_MODE=public`（此时 seed 拒绝写入）；按已启用的来源核对准入清单。
6. **Git 导入**：`YAJI_GIT_ALLOW_INSECURE=false`，`YAJI_GIT_ALLOWED_HOSTS` 收紧到明确的 `host[:port]`；内网 CA 需把 PEM 挂载进 app 并设置 `YAJI_GIT_CA_FILE`。
7. **反向代理语义**：`/api/`、`/oauth/`、`/.well-known/`、`/mcp`、`/healthz` 必须指向 frontend；`/covers` 保持前端静态；MCP 链路必须关闭代理缓冲并放宽读超时（`web/nginx.conf` 已配置）。
8. 审批可信通道、组织 LDAP/AD 联调、OIDC、限速/配额、真实双客户端现场与生产容量仍未验收；对象存储备份恢复、离线发行包与内网验收见 [内网首版验收记录](intranet-release-acceptance.md)。这些边界不满足生产上线门槛。

## 8. 数据卷与重置（危险）

| 卷 | 内容 |
|---|---|
| `yaji-postgres` | 账号、作品、版本、审批、审计等全部关系数据 |
| `yaji-rustfs` | 原始包与逐文件预览对象 |
| `yaji-gitea` | 可选本地 Gitea 测试源数据 |

- `make docker-down` 只停止容器，**不删除存储**；再次 `make docker-up` 数据仍在。
- 数据与 `make dev` 共用：先在本地 `make dev` 写入的作品，容器栈启动后同样可见；反之亦然。
- **重置会不可恢复地删除全部本地账号、作品、版本与对象**：

```sh
docker compose --profile stack down -v   # 删除 yaji-postgres / yaji-rustfs 等卷
```

- 生产备份必须同时覆盖 PostgreSQL 与 RustFS 对象，并做恢复演练；当前仓库未提供备份/恢复脚本。

## 9. 与本地 `make dev` 的区别

| 项目 | `make dev`（宿主机） | `make docker-up`（容器栈） |
|---|---|---|
| 进程 | `go run ./cmd/yajid` + Vite 构建产物 | `app` 容器 + `frontend`(nginx) 容器 |
| Web 入口 | `http://127.0.0.1:8088`（Go 托管 `web/dist`） | `http://localhost:18080`（nginx 托管静态 SPA，Go 的 `YAJI_WEB_DIST` 留空） |
| 预览站 | `http://localhost:8089` | `http://127.0.0.1:18081` |
| 接口代理 | 同源 Go 服务；Vite 开发时 `/api` 代理到 8088 | nginx 把 `/api /oauth /.well-known /mcp /healthz` 反代到 `app:8088` |
| 数据库/对象 | 宿主机 `127.0.0.1:55432` / `:59000` | 容器网络 `postgres:5432` / `rustfs:9000`；**同一组数据卷** |
| seed | 宿主机 `go run ./cmd/yaji-seed` | 容器内 `seed` 服务执行 `/app/yaji-seed`（`make docker-up` 自动一次） |
| 秘密来源 | `.env` 直接注入 Go 进程 | `.env` 只做 compose 插值，再注入容器环境 |
| 适用 | 日常开发、调试、`make verify` | 可复跑部署演练、验收镜像/nginx 行为 |

两种模式可以同时运行（端口不冲突、数据共享），但会互相看到对方的写入；验收时建议只保留一种。

## 10. 故障排查

- **`frontend` 起不来 / 18080 被占用**：`127.0.0.1:18080` 已被其它进程或容器占用（`lsof -nP -iTCP:18080 -sTCP:LISTEN`）；可停止冲突服务，或同时设置 `YAJI_WEB_PORT`、`YAJI_DOCKER_PUBLIC_ORIGIN`（以及预览的 `YAJI_PREVIEW_PORT`、`YAJI_DOCKER_PREVIEW_BASE_URL`）改用其它端口。
- **`curl http://localhost:18080/` 返回 502/504**：看 `docker compose --profile stack logs app frontend`；常见原因是 app 未健康（数据库/RustFS 未就绪）或 `app` 容器内监听地址不是 `0.0.0.0`。
- **`app` 反复重启且日志报 `127.0.0.1:55432 connection refused`**：`.env` 的 `YAJI_DATABASE_URL` 是给宿主机 `make dev` 用的；容器内 `127.0.0.1` 指向容器自身。运行容器栈时清空该变量（`YAJI_DATABASE_URL= make docker-up`）或改为 `postgres:5432` 的 compose 内网地址。
- **登录异常**　核对 HTTPS 回调、issuer、客户端密钥、证书、时钟和准入。状态回查失败时不能进行私有访问。
- **`/covers/*.svg` 404**：`web/dist` 未包含 `public/covers`（构建失败或用了旧产物），重新 `make docker-build`。
- **预览票据 404/空白**：确认 `YAJI_DOCKER_PREVIEW_BASE_URL` 与浏览器可达地址一致、版本仍 `published`、`YAJI_PREVIEW_ENABLED=true`。若浏览器报 CSP `frame-ancestors` 拒绝，检查主站访问 origin 是否在 `YAJI_PREVIEW_FRAME_ANCESTORS`（默认回退 `YAJI_DOCKER_PUBLIC_ORIGIN`，本地回环自动含 localhost/127.0.0.1 别名）；自定义域名需显式设置。
- **MCP 401 的 `resource_metadata` 指向错误 origin**：检查 `YAJI_DOCKER_PUBLIC_ORIGIN` 与外部反向代理地址是否一致（不要用 `127.0.0.1` 打开却配置 `localhost`）。
- **镜像拉取失败**：用第 3 节的四个 `YAJI_*_IMAGE` 参数切换到本地等价镜像；默认值仍是官方镜像，正常网络无需改动。
- **`docker compose --profile stack config` 报 YAML/插值错误**：确认仓库根 `.env` 没有语法错误；compose 会自动读取 `.env` 做变量插值。

## 11. 本次验证结论与未验证项

**已验证：** 在 arm64 Docker Desktop 上用本地等价镜像完成 `docker compose --profile stack build`、`up`、seed、健康检查、nginx 代理、MCP 代理、预览票据，以及 `scripts/docker-smoke.sh` 的容器检查（PASS 20/20，含 `/connect`、`/llms.txt`（UTF-8 charset）、`/llm.txt` 明确 404、接入包 ZIP）和完整 32 项 `yaji-smoke`（PASS 32/32）。Web 构建 + 53 项前端测试通过；Chrome 实测 zh/en × light/dark。：

- `YAJI_MODE=public YAJI_PREVIEW_ENABLED=false` 重建后，`/api/auth/session` 实际返回 `public/false/false`，注册 403，预览站与 preview-ticket 404，seed 输出「跳过开发 seed」并退出 0。
- 默认主站 `localhost:18080`、预览 `127.0.0.1:18081` 为不同 host；Chrome 实测跨 host iframe 正常。
- nginx 访问日志只记录 `/api/transfers/downloads/[redacted]` 与 uploads 脱敏路径，完整票据不再入日志。
- 已验证预览票据在所有者退出后 200→404（容器实测）；更多失败用例在 Go 集成测试中。

详细证据见 [复审修复验收记录](review-fix-verification.md)。


- 官方默认镜像（`golang:1.27-alpine`、`alpine:3.22`、`node:24-alpine`、`nginx:1.27-alpine`）在受限网络中未能实际拉取；本次用等价本地镜像完成构建/启动/验收，参数化入口已在 compose 中保留。
- 仅验证当前宿主机架构（arm64）；未做 amd64 多平台构建。
- 未在真实 HTTPS / 外部反向代理 / 生产域名下验证 Cookie Secure、OAuth issuer 与预览 origin。
- 未做 RustFS 对象级备份恢复演练、容量与并发压测、多浏览器矩阵。
- 生产审批通道、组织 LDAP/AD 联调、OIDC、限速与账号恢复仍未验收，容器化不改变这些边界；Mock LDAP 与内网离线验收见 [LDAP 文档](ldap.md) 与 [内网首版验收记录](intranet-release-acceptance.md)。

## P1 发布治理配置（2026-12-01）

容器栈默认值即可跑通 P1：

| 变量 | 默认 | 说明 |
|---|---|---|
| `YAJI_PUBLISH_REVIEW` | `auto` | 首次公开默认放行，无审批/无 202；`manual` 才创建 `work.publish` 审批（合规实例） |
| `YAJI_TAKEDOWN_PUBLIC_STATUS` | `410` | 下架作品公开面返回 410（明确）或 404（不泄露存在性） |

- P1 不提供 `YAJI_ADMIN_TAKEDOWN_APPROVAL` 双人审批（留 P2）；管理员下架直接生效并写审计。
- 新库：容器启动会执行 0001→0013；`make docker-seed` 写入 16 个 P1 样例（含确定性 tarball/归档/下架/仅预发布）。存量库升级必须按 [P1 迁移 Runbook](p1-migration-runbook.md) 先回填，再启动新镜像。
- Registry 只读公开包：`GET /api/registry/.well-known`；镜像 proxy/sync 在 P2。

## P4 发布硬化（2026-12-02）

### 容器最小权限

- 全部服务 `security_opt: no-new-privileges`，json-file 日志 `max-size=10m,max-file=3`。
- `app`/`seed`/`mirror`：只读根文件系统 + `cap_drop ALL` + tmpfs `/tmp`；`frontend`：
  只读根 + tmpfs `/tmp,/var/run,/var/cache/nginx`，仅保留 `CHOWN/NET_BIND_SERVICE/SETGID/SETUID`
  （nginx master 以 root 启动后 chown 缓存目录并切到 nginx worker）。
- `postgres`：`cap_drop ALL`，仅补 `CHOWN/DAC_OVERRIDE/FOWNER/SETGID/SETUID` 供官方入口
  chown 数据卷并切到 postgres 用户；`rustfs`：`cap_drop ALL`（镜像本身以非 root uid 运行）。
- `rustfs` 新增 `GET /health` 健康检查；`app` 依赖 `postgres/rustfs` 均 `service_healthy`。

### 镜像固定与可追溯

- 开发栈与发行包均固定 PostgreSQL/`rustfs` tag+digest；构建基础镜像默认也带 digest
  （`YAJI_GO_IMAGE/RUNTIME_IMAGE/NODE_IMAGE/NGINX_IMAGE` 可覆盖）。
- 发行包含 `images.manifest.tsv`（image ID/RepoDigest/架构/角色），`install.sh` 启动前核对。

### 隔离验收栈（不改动现有 `yaji` 项目）

P4 起以下变量可覆盖，用于随机 project/端口/卷的隔离栈（配合 `COMPOSE_PROJECT_NAME` 或 `-p`）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `YAJI_INSTANCE_ID` | `yaji-docker` | 隔离栈必须独立；`docker-smoke` 校验 |
| `YAJI_WEB_PORT` / `YAJI_PREVIEW_PORT` / `YAJI_APP_DEBUG_PORT` | 18080/18081/18088 | 只绑定 127.0.0.1 |
| `YAJI_POSTGRES_PORT` / `YAJI_RUSTFS_PORT` / `YAJI_RUSTFS_CONSOLE_PORT` | 55432/59000/59001 | 避免与现有栈端口冲突 |
| `YAJI_GITEA_PORT` | 13000 | 可选 gitea profile |

示例（项目名/端口随机；结束必须 `down -v` 清理卷）：

```sh
export COMPOSE_PROJECT_NAME=yaji-p4-dev-$(openssl rand -hex 3)
export YAJI_INSTANCE_ID=$COMPOSE_PROJECT_NAME
export YAJI_WEB_PORT=28080 YAJI_PREVIEW_PORT=28081 YAJI_APP_DEBUG_PORT=28088
export YAJI_POSTGRES_PORT=25532 YAJI_RUSTFS_PORT=29000 YAJI_RUSTFS_CONSOLE_PORT=29001
export YAJI_DOCKER_PUBLIC_ORIGIN=http://localhost:28080
export YAJI_DOCKER_PREVIEW_BASE_URL=http://127.0.0.1:28081
docker compose --profile stack up -d --build
# 冒烟
YAJI_SMOKE_BASE_URL=http://localhost:28080 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:28081 \
YAJI_DOCKER_SMOKE_PROJECT=$COMPOSE_PROJECT_NAME \
YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=$YAJI_INSTANCE_ID bash scripts/docker-smoke.sh
docker compose --profile stack down -v
```

### 主站安全头（nginx）

`web/nginx.conf` 现在下发：CSP、`X-Content-Type-Options: nosniff`、
`Referrer-Policy: strict-origin-when-cross-origin`、`Permissions-Policy`（camera/mic/geo/payment/usb）、
以及仅在 TLS 终止（`X-Forwarded-Proto=https`）时的 HSTS。SPA/静态 location 完整下发；
反向代理 location 不覆盖 app 自己下发的 CSP（避免 OAuth 授权页等二次 CSP 交集）。
`web/nginx.conf` 同时是官方 nginx 镜像的 **envsubst 模板**：镜像内放在
`/etc/nginx/templates/default.conf.template`，容器启动时由 entrypoint 生成
`/etc/nginx/conf.d/default.conf`（只读根 + `tmpfs /etc/nginx/conf.d`）。CSP 的
`frame-src` 由 `YAJI_PREVIEW_ORIGIN` 精确注入：dev compose 取
`YAJI_DOCKER_PREVIEW_BASE_URL`，发行包 compose 取 `YAJI_PREVIEW_BASE_URL`（必填）。
因此 **升级/部署必须重建 frontend 镜像**（旧镜像没有模板目录，配新 compose 会因
`/etc/nginx/conf.d` 为空而无法提供站点）；预览站自身的 CSP/frame-ancestors 仍由 Go 下发，nginx 不覆盖。
实测：`YAJI_PREVIEW_ORIGIN=https://preview.example.test` 时响应头为
`frame-src 'self' https://preview.example.test`（不再放行任意 https）。

### 静态门禁

```sh
make p4-release-verify   # 两个 compose 渲染 + 脚本语法 + release-build 帮助
make p4-gates            # make verify + p4-release-verify（隔离部署/e2e/浏览器另由 QA 执行）
```

### 残余风险（P4 GA）

- 未在本机验证 `make docker-smoke`（会重建镜像；时间盒内只做了发行包隔离部署+只读 smoke）。
- nginx CSP 只做了 `nginx -t` 与响应头实测；浏览器 console 无 CSP violation 待 QA 矩阵补做。
- 升级/回滚脚本本轮未在隔离项目演练（脚本+文档已交付，见 `docs/upgrade-deploy.md`）。

### P1 复评整改（2026-12-02）

- nginx access log 改为字段白名单：`$request_method $yaji_logged_uri $server_protocol $status $body_bytes_sent request_time=$request_time request_id=$request_id`；不记录对端 IP/Referer/UA/查询串，transfers/`/pv/`/`/oauth/` 固定 redact；`error_log stderr crit`。日志合成标记负控由 QA `ga-log-redaction.sh` 在最终 SHA 复跑。
- verify-install 使用 `/healthz?mode=ready`（最终后端 degraded→503）+ 顶层 status/dependencies 严格判定；容器 liveness 单独判定；`--self-test` 覆盖 degraded/malformed/503/缺依赖负控。
- 发行 compose 新增 DB TLS 覆盖（`YAJI_DATABASE_URL`/`YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT` + CA 只读挂载）、`YAJI_RATE_LIMIT_*`、`YAJI_MIRROR_STATUS_URL`、`YAJI_PUBLISH_REVIEW`、`YAJI_TAKEDOWN_PUBLIC_STATUS` 透传。

### Office 转换 worker（P3 起始能力）

Office 转换不跑在 `yajid` 主进程里。compose `office` profile 拆成两个容器：

- `office-broker`：使用 app 镜像，持有 DB/S3 凭据；只读取 pending 派生行、写共享任务卷、上传 PDF 并更新派生状态，不执行 LibreOffice。
- `office-converter`：使用 `yaji-office` 镜像，`network_mode: none`、无 DB/S3 环境变量，只读写共享任务卷并在 `-mode=job` 下调用 `soffice`。

broker 与 converter 使用共享卷 `yaji-office-jobs`，以 `-mode=queue` / `-mode=job` 通信；converter 不继承 broker 的 `/proc` 环境或网络。仓库提供 `deploy/office-sidecar/Dockerfile`；默认 `node:20-slim` + Debian LibreOffice 构建需要网络/发行包源，离线部署应把 `YAJI_OFFICE_BASE_IMAGE` 指向内部已安装 LibreOffice 的镜像。

```bash
# 受限网络用 APT_MIRROR 指向可达的 Debian 镜像
YAJI_APT_MIRROR=mirrors.aliyun.com \
  docker compose --profile stack --profile office build office-converter

docker compose --profile stack --profile office up -d --no-build office-broker office-converter
```

broker 使用独立的 `office-internal` 网络和最小环境变量（仅 DB/S3/转换参数），不继承主站 session/oiam/Git 凭据。生产应设置 `YAJI_OFFICE_DATABASE_URL`、`YAJI_OFFICE_S3_ACCESS_KEY`、`YAJI_OFFICE_S3_SECRET_KEY` 使用独立身份；可用 `deploy/office-sidecar/provision-db.sql` 创建仅能读取 work_versions、读写派生状态和登记 PDF blob 的 `yaji_office` 角色。converter 无网络、无凭据，`mem_limit`/`pids_limit` 应结合实例容量调整。未配置/安装 `soffice` 时 converter 明确写失败标记，broker 记录 `office_converter_failed`，不伪造转换成功。
