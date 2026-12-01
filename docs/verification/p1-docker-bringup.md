# P1 Docker 部署栈重建与容器冒烟前置验证

**日期：** 2026-12-01
**执行：** backend-integration（agent-7），task-30
**Worktree：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model`
**性质：** 临时环境验证。最终 `docker-smoke` 由 qa 在代码冻结后执行；本文镜像为收尾期间的中间态构建，冻结后需重建。

> **历史快照声明（2026-12-01 整改后更新）：** §1–§7 记录的是独立评审 REJECT **之前**的收尾期环境（MCP tools=55、临时宿主端口 55444/59120、中间态镜像），仅作历史过程证据，**不得作为最终验收/复评证据**。整改后最终重建与正式验收见 **§8**（HEAD `7c7fd17`、标准端口 55432/59000、无 override、新卷、tools=63、内层 smoke 52/0、reviewer `docker-smoke` PASS 36/0）。

---

## 1. 结论

| 项 | 结果 |
|---|---|
| P1 镜像离线构建（backend app + frontend） | **PASS**（修复 `# syntax` 外部 frontend 依赖后） |
| 独立 compose project `yaji-p1` 全新卷启动 postgres/rustfs/app/frontend | **PASS**（4 容器 healthy） |
| 迁移 0001→0009（空库） | **PASS**（schema_migrations 1..9） |
| seed（16 作品 / 19 版本，slug NOT NULL，dist 全量） | **PASS**；重复执行幂等（新增 0，跳过 19） |
| frontend 首页 / healthz / session.publishReview=auto | **PASS**（23/23 HTTP 检查） |
| `/api/works`、公开详情、packument/resolve/dist、Registry 6 条里的 well-known/catalog/packument/dist | **PASS** |
| `/llms.txt`（含 P1 MCP 工具名） | **PASS** |
| OAuth 发现（authorization-server / protected-resource）+ MCP 未认证 401 | **PASS** |
| OAuth PKCE 实跑 + MCP initialize/tools/list(55)/whoami/get_package/get_work(packageRef) | **PASS**（12/12） |
| 预览票据流（18081，匿名公开作品，CSP sandbox / no-store / 正文） | **PASS**（8/8） |

**未发现阻断 P1 容器部署的问题。** 有 2 个环境/口径注意点，见第 6 节。

---

## 2. 环境与并行约束

- Docker Compose v5.7.1；Docker Desktop。
- 宿主机已有旧 project `yaji`（app/frontend/postgres/rustfs，端口 18080/18081/18088/55432/59000）在跑，且**其他 agent 的集成测试仍在使用旧 PostgreSQL/RustFS（55432/59000）**。
- 因此本次重建采用：
  1. 只停旧 project 的 `app frontend`（释放 18080/18081/18088），**保留旧 postgres/rustfs/gitea 运行**，避免打断并行 agent 测试；
  2. 独立 project `yaji-p1` 使用全新卷 `yaji-p1_yaji-postgres` / `yaji-p1_yaji-rustfs`；
  3. 用临时 override 只把新 project 的 PG/RustFS **宿主端口**错开到 127.0.0.1:55444 / 59120/59121，避免宿主端口冲突；app 容器内仍按 compose 网络访问 `postgres:5432`、`rustfs:9000`。**app/frontend 端口仍为约定的 18088/18081/18080。**
- override 文件在 `/tmp/p1-ports-override.yml`（未提交仓库；最终代码冻结后重建应按标准端口 55432/59000 并停旧 project 全部容器）。

```yaml
# /tmp/p1-ports-override.yml（仅本次并行环境使用）
services:
  postgres:
    ports: !override
      - "127.0.0.1:55444:5432"
  rustfs:
    ports: !override
      - "127.0.0.1:59120:9000"
      - "127.0.0.1:59121:9001"
```

---

## 3. 构建失败与修复（Dockerfile）

首次构建（`COMPOSE_PROJECT_NAME=yaji-p1 docker compose ... --profile stack build app frontend`）失败：

```text
#4 [app] resolve image config for docker-image://docker.io/docker/dockerfile:1
#4 ERROR: failed to do request: Head "https://registry-1.docker.io/v2/docker/dockerfile/manifests/1":
   context deadline exceeded
target frontend: failed to solve: DeadlineExceeded: failed to resolve source metadata
for docker.io/docker/dockerfile:1
```

原因：`backend/Dockerfile` 与 `web/Dockerfile` 首行的 `# syntax=docker/dockerfile:1` 会让 BuildKit 从 Docker Hub 拉取外部 frontend 镜像；本机当前无法访问 docker.io（基础镜像 golang/node/nginx/postgres/rustfs 均已本地缓存）。

修复（已保留在工作区，需 lead 复核）：

- `backend/Dockerfile`、`web/Dockerfile`：移除 `# syntax=docker/dockerfile:1`，改为注释说明「本仓库面向离线/受限网络部署，只用内置 frontend 支持的标准语法」。
- 两个 Dockerfile 只使用多阶段、ARG、COPY、RUN、WORKDIR 等内置 frontend 标准能力，移除后无功能变化。

修复后构建成功：

```text
 Image yaji-app:local Built
 Image yaji-frontend:local Built
# yaji-app:local      7295fb28b595
# yaji-frontend:local 267ba7075e64
```

原始日志：`/tmp/p1-build.log`（失败）、`/tmp/p1-build2.log`（成功）。

---

## 4. 启动与 seed

```sh
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model

# 1) 只停旧 project 的 web 层（保留旧 PG/RustFS 供并行测试）
docker compose --profile stack stop app frontend

# 2) 构建（不占端口，可在旧栈运行时完成；本次已先单独 build）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose -f docker-compose.yml \
  -f /tmp/p1-ports-override.yml --profile stack build app frontend

# 3) 启动
COMPOSE_PROJECT_NAME=yaji-p1 docker compose -f docker-compose.yml \
  -f /tmp/p1-ports-override.yml --profile stack up -d

# 4) 显式 seed（up 时一次性 seed 容器也会执行；重复执行幂等）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose -f docker-compose.yml \
  -f /tmp/p1-ports-override.yml --profile stack run --rm seed
```

容器状态：

```text
yaji-p1-app-1       Up (healthy)  127.0.0.1:18088->8088/tcp, 127.0.0.1:18081->8089/tcp
yaji-p1-frontend-1  Up (healthy)  127.0.0.1:18080->80/tcp
yaji-p1-postgres-1  Up (healthy)  127.0.0.1:55444->5432/tcp
yaji-p1-rustfs-1    Up           127.0.0.1:59120->9000/tcp, 127.0.0.1:59121->9001/tcp
yaji-p1-seed-1      Exited (0)   seed 成功
```

app 启动日志（无迁移报错；迁移结果以 DB 为准）：

```text
msg=预览站已启动 addr=0.0.0.0:8089 baseUrl=http://127.0.0.1:18081 enabled=true
msg=雅集主站已启动 addr=0.0.0.0:8088 instance=yaji-docker mode=intranet previewEnabled=true webDist=""
```

seed 首次输出：

```text
开发样例写入完成：用户新增 3，作品新增 16，版本新增 19，跳过 0
```

seed 幂等复跑：

```text
开发样例写入完成：用户新增 0，作品新增 0，版本新增 0，跳过 19
```

---

> **历史快照说明：** 本文件 §5.3/§6.2 中的 55 tools 与临时端口数字来自整改前（2026-12-01 上午）的候选；整改后最终栈为 **63 tools**、标准端口 18080/18081/18088，最新记录见 §8。

## 5. 数据库与接口验证证据

### 5.1 迁移与数据（容器内 psql）

```text
schema_migrations: 1:0001_init.sql ... 8:0008_p1_publish_model.sql 9:0009_p1_schema_tighten.sql
works=16
versions=19
null_slug=0
works.slug is_nullable=NO
versions_without_dist=0
blobs=61
```

### 5.2 HTTP（经 frontend nginx 18080，23/23 PASS）

```text
PASS frontend / 200
PASS frontend 含 SPA 根节点
PASS GET /healthz 200
PASS session instance (auto intranet True True)
PASS GET /api/works（14 公开卡；14 个 packageName；1 归档；2 无正式版）
PASS GET /api/works/{weekly-notes} 200
PASS 公开详情（@linjian/weekly-notes public、默认版本 v1.2.0、dist.sha256、license MIT）
PASS packument（@linjian/weekly-notes，latest=v1.2.0，next=v1.3.0-rc.1，public，3 versions）
PASS resolve 1.2.0（version=1.2.0，versionId、dist.sha256）
PASS dist 200 + gzip 魔数 1f8b + 字节 sha256==packument dist.sha256
PASS registry .well-known / catalog / packument / dist 均 200
PASS /llms.txt 200 且含 yaji_get_package
PASS OAuth authorization-server/protected-resource 发现 200
PASS MCP 未认证 401（端点存在，非 404）
```

### 5.3 OAuth + MCP 实跑（12/12 PASS）

```text
PASS 容器内本地登录 linjian
PASS OAuth 动态客户端注册（PKCE public client）
PASS OAuth 授权页 / 同意回调 code
PASS OAuth PKCE token 交换
PASS MCP initialize（serverInfo.name=yaji）
PASS MCP tools/list = 55 tools（整改前快照；最终 63，见 §8）
PASS MCP P1 工具齐全（§10.9 新增工具全部在列）
PASS MCP 旧工具名不存在（yaji_bookmark_version / yaji_admin_withdraw_version）
PASS MCP yaji_whoami
PASS MCP yaji_get_package（@linjian/weekly-notes）
PASS MCP yaji_get_work(packageRef)
```

### 5.4 预览票据流（18081，8/8 PASS）

```text
PASS seed site 作品 @mingjing/ridge
PASS ridge 默认版本有预览入口（web/index.html）
PASS 匿名签发预览票据 200
PASS 预览票据 url 指向独立预览站 18081
PASS 预览站兑换 200
PASS 预览 CSP sandbox
PASS 预览 Cache-Control no-store
PASS 预览正文含作品内容（山脊）
```

### 5.5 原始证据

- `/tmp/p1-build.log`、`/tmp/p1-build2.log`（构建失败/成功）
- `/tmp/p1-db-verify.log`（迁移/seed/DB 计数）
- `/tmp/p1-http-verify2.log`、`/tmp/p1-http-verify2.sh`（HTTP 23 项）
- `/tmp/p1-mcp-verify.log`、`/tmp/p1-mcp-verify.py`（OAuth PKCE + MCP 12 项）
- `/tmp/p1-preview.log`、`/tmp/p1-preview-verify.sh`（预览 8 项）
- 全部检查脚本均以非零退出表示失败；本文结果来自实际容器实例，非 mock。

---

## 6. 限制、口径注意与待办

1. **Dockerfile 变更需 lead 复核**：移除 `# syntax=docker/dockerfile:1` 是为了在无外网环境复用本地基础镜像构建。若后续需要固定 frontend 版本，可在有稳定镜像源的构建环境恢复，或改为本地镜像 tag。
2. **（历史快照）本实例 PG/RustFS 宿主端口为 55444/59120（临时 override）**：为不打断并行 agent 的旧库测试；容器内部服务发现仍为标准 `postgres:5432`/`rustfs:9000`。代码冻结后的最终重建应停旧 project 全部容器，使用标准端口 55432/59000 且不带 override。
3. **（历史快照）镜像为收尾期中间态**：agent-2/4/6 仍在修 task-17/22/28 相关 bug；最终 `docker-smoke` 前需按本文第 4 节重新 `up -d --build` 并复跑 5.2–5.4 检查（可复用 `/tmp/p1-*.sh`）。
4. **版本 SemVer 展示口径**：seed 数据 `distTags`/`versions[].semver` 显示 `v1.2.0` 前缀，而 `/api/packages/.../{version}` resolve 返回规范化 `1.2.0`；契约 §10.3 示例带 `v`、§10.5 distTags 示例不带 `v`，两者不一致。容器验证不阻塞，但建议 lead 统一口径（是否在 packument/distTags 去掉前导 `v`）并交对应 owner 处理。
5. `/api/works` 首条为 `@mingjing/beta-only`（仅预发布、无 defaultVersionId），公开详情 `version=null` 属契约预期（不自动选预发布）；验证脚本已改为选择有正式默认版本的作品。
6. 本次未跑 `scripts/docker-smoke.sh` 全量（qa 在代码冻结后负责）；未做 TLS/公网/多实例场景。

---

## 7. 代码冻结后最终重建（2026-12-01，正式验收环境）

**代码基线：** lead 宣布冻结 `e0314ba`（P1 收尾）；实际构建时 HEAD=`7232c80`（`e0314ba..7232c80` 只改 Makefile/README/docs，无 Go/Web 代码差异，构建产物等价于冻结代码）。
**镜像：** `yaji-app:local ae7831d2c63b`、`yaji-frontend:local f207845dcb06`（冻结后重新构建）。

### 7.1 操作

```sh
# 1) 删除收尾期中间态 yaji-p1 栈与其中间卷（旧 yaji 卷保留）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose -f docker-compose.yml \
  -f /tmp/p1-ports-override.yml --profile stack down -v

# 2) 停旧 yaji project 全部 stack 容器（释放 18080/18081/18088/55432/59000，保留旧卷）
docker compose --profile stack down

# 3) 标准端口 + 无 override 重建新卷并启动（seed 一次性容器随 up 执行）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose --profile stack up -d --build
```

容器（`docker compose --profile stack ps`）：

```text
yaji-p1-app-1        Up (healthy)  127.0.0.1:18088->8088/tcp, 127.0.0.1:18081->8089/tcp
yaji-p1-frontend-1   Up (healthy)  127.0.0.1:18080->80/tcp
yaji-p1-postgres-1   Up (healthy)  127.0.0.1:55432->5432/tcp
yaji-p1-rustfs-1     Up           127.0.0.1:59000->9000/tcp, 127.0.0.1:59001->9001/tcp
yaji-p1-seed-1       Exited (0)   seed 成功
```

app 启动日志：

```text
msg=预览站已启动 addr=0.0.0.0:8089 baseUrl=http://127.0.0.1:18081 enabled=true
msg=雅集主站已启动 addr=0.0.0.0:8088 instance=yaji-docker mode=intranet previewEnabled=true webDist=""
```

### 7.2 最终数据（标准端口，新卷）

```text
schema_migrations：1..9 全通过
works=16；versions=19；null_slug=0；works.slug is_nullable=NO；versions_without_dist=0；blobs=61
seed 幂等复跑：0 新增 / 跳过 19
```

为配合 lead 在同一 PG 上重跑 `make test-integration`，已在最终栈 PG 内创建空库 `yaji_test`（连接：`postgres://yaji:yaji-dev-only@127.0.0.1:55432/yaji_test?sslmode=disable`；RustFS `http://127.0.0.1:59000`，bucket `yaji-test` 由集成测试自动创建）。

### 7.3 最终验证（全部 PASS）

- HTTP（18080，23/23）：frontend/healthz/session(auto)/works/公开详情/packument/resolve/dist(gzip+sha)/Registry 4 端点/llms.txt/OAuth 两发现/MCP 未认证 401。
- OAuth+MCP（12/12）：登录→PKCE→initialize→tools/list=55→P1 工具齐全且旧名不存在→whoami/get_package/get_work(packageRef)。
- 预览（8/8）：@mingjing/ridge 匿名票据→18081 200 + CSP sandbox + no-store + 正文。
- 全量后端集成（独立库 `yaji_p1_a7final` + bucket `yaji-p1-a7final`，真实 PG/RustFS）：
  `go test ./internal/api -count=1` → **ok 46.9s，0 FAIL**（含 P1 管线、MCP、上传/分片、下载、治理、Registry、包解析、manual 审批）。
- `go build ./...` / `go vet ./...` / gofmt：冻结代码通过。

原始日志：`/tmp/p1-final-up.log`、`/tmp/p1-final-db.log`、`/tmp/p1-final-http.log`、`/tmp/p1-final-mcp.log`、`/tmp/p1-final-preview.log`、`/tmp/p1-final-api.log`。

### 7.4 最终栈状态

最终栈保持运行（未再 down/重建），供 lead 重跑 `make test-integration` 与 qa 执行 `scripts/docker-smoke.sh` 正式证据：
`YAJI_SMOKE_BASE_URL=http://localhost:18080 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 bash scripts/docker-smoke.sh`。

---

## 8. 独立评审 REJECT 整改后最终重建（2026-12-01，整改复评环境）

> §7 的镜像（`ae7831d2`/`f207845`）与数据早于独立评审 REJECT 后的整改，**不得再作为正式验收证据**；本节为整改后按 lead 授权窗口重建的最终栈。

**代码基线：** lead 冻结 `7ce580d`（整改 + 最终门禁证据）；实际构建 HEAD=`7c7fd17`（`7ce580d..7c7fd17` 仅改 `scripts/docker-smoke.sh` 显式透传内层 smoke 的 allowlist/期望实例，无 Go/Web 业务代码差异）。
**镜像：** `yaji-app:local 453076ee13eb`、`yaji-frontend:local 5a7d767b2b63`（构建于 2026-12-01T05:41–05:42Z）。

### 8.1 操作

```sh
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model
# 删除整改前的临时栈与其中间卷（不碰旧 yaji 卷；旧 project 已在 §7 停止）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose --profile stack down -v
# 标准端口 + 无 override + 全新卷重建并启动（seed 一次性容器随 up 执行）
COMPOSE_PROJECT_NAME=yaji-p1 docker compose --profile stack up -d --build
```

容器（`docker compose --profile stack ps`）：

```text
yaji-p1-app-1        Up (healthy)  127.0.0.1:18088->8088/tcp, 127.0.0.1:18081->8089/tcp
yaji-p1-frontend-1   Up (healthy)  127.0.0.1:18080->80/tcp
yaji-p1-postgres-1   Up (healthy)  127.0.0.1:55432->5432/tcp
yaji-p1-rustfs-1     Up           127.0.0.1:59000->9000/tcp, 127.0.0.1:59001->9001/tcp
yaji-p1-seed-1       Exited (0)
```

### 8.2 最终数据（标准端口、无 override、新卷）

```text
schema_migrations：1..10（含 0010_p1_legacy_archived_privatize.sql）
works=16；versions=19；null_slug=0；works.slug is_nullable=NO；versions_without_dist=0
seed 首次：用户新增 3 / 作品新增 16 / 版本新增 19
session.instance = {id:"yaji-docker", mode:"intranet", publishReview:"auto", previewEnabled:true, registrationEnabled:true}
```

### 8.3 内层 smoke（`cmd/yaji-smoke`，真实 HTTP+OAuth+MCP 全链路）

```sh
cd backend
YAJI_SMOKE_BASE_URL=http://localhost:18080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_DEV_PASSWORD=yaji-dev-only \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 \
YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
go run ./cmd/yaji-smoke
```

结果：**PASS 52 / FAIL 0（exit 0）**；日志 `/tmp/p1-remediation-smoke.log`。

### 8.4 HTTP / OAuth+MCP / 预览复验

| 项 | 结果 | 日志 |
|---|---|---|
| HTTP（frontend/healthz/session/works/公开详情/packument/resolve/dist/Registry/llms/OAuth 发现/MCP 401） | **23/23 PASS** | `/tmp/p1-remediation-http.log` |
| OAuth PKCE + MCP（initialize/tools/list=**63**/P1 工具齐全且旧名不存在/whoami/get_package/get_work(packageRef)） | **12/12 PASS** | `/tmp/p1-remediation-mcp.log` |
| 预览票据（@mingjing/ridge 匿名→18081 200+CSP sandbox+no-store+正文） | **8/8 PASS** | `/tmp/p1-remediation-preview.log` |

### 8.5 正式 docker-smoke 调用（供 lead/qa）

`scripts/docker-smoke.sh` 在 HEAD `7c7fd17` 已显式透传内层 smoke 的 `YAJI_SMOKE_ALLOWED_ORIGINS` / `YAJI_SMOKE_EXPECT_INSTANCE_ID`；正式证据命令：

```sh
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 \
YAJI_SMOKE_BASE_URL=http://localhost:18080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 \
YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
bash scripts/docker-smoke.sh
```

### 8.6 正式 docker-smoke 证据（独立评审 reviewer 执行）

独立评审 agent-1 在保留的最终栈（本节 HEAD/镜像/标准端口）按 8.5 命令独立执行：

```text
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 ... YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker bash scripts/docker-smoke.sh
→ exit 0；容器栈 PASS 36 / FAIL 0；内层 yaji-smoke PASS 52 / FAIL 0
```

日志：`/tmp/p1review/final-docker-smoke-reviewer.log`；覆盖前端静态/SPA/缓存、会话与登录、seed、默认版本/包解析/归档/下架边界、tarball sha256、Registry/private/takedown、MCP 401+resource_metadata、预览 CSP/no-store、事件与治理等。执行期间未 down/重建栈。

### 8.7 状态与限制

- 本栈**保持运行、不再 down/重建**，供 lead 跑 `make docker-smoke` 与 reviewer 复评取证。
- 构建期本机无法访问 docker.io；Dockerfile 已按 §3 移除外部 `# syntax` frontend 依赖，使用本地缓存基础镜像离线构建成功。
- 本节镜像为整改后最终候选镜像；若冻结代码再变更，需重新执行 8.1–8.4 并更新本节。
