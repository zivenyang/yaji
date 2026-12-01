# 雅集 · 内网首版交付与验收记录

**验收日期：** 2026-11-30（Asia/Shanghai）  
**结论：** 本地签收所需的三份证据均已取得：① Mock LDAP 通过真实 LDAPS 协议接通并通过 45/45 场景；② 干净环境断公网、仅用预打包发行物冷启动并通过核心链路；③ 独立空实例恢复后旧版可核验、可在浏览器执行包内 JS。  
**未完成（不得统称首版完成）：** 组织 LDAP/AD 现场联调、真实模型/客户端在现场断网环境的业务闭环、可信首次公开审批渠道、`linux/amd64` 实测、生产 TLS/反向代理现场与容量。以上逐项列在第 8 节。

## 1. 交付物与校验

| 项目 | 值 |
|---|---|
| 发行包 | `dist/yaji-release-0.1.0-intranet-batch2-arm64.tar.gz` |
| 发行包 SHA-256 | `c0812599d158738f17232f4897b6823fb50fef1a18d182e4d20601809c5654bb` |
| 版本 | `0.1.0-intranet-batch2` |
| 实测架构 | `linux/arm64`（macOS arm64 Docker Desktop，Docker Engine 29.9.3） |
| 发行包内文件校验 | `SHA256SUMS`（安装前由 `install.sh` 强制校验） |
| 证据目录 | [`docs/verification/intranet-acceptance-20261130/`](verification/intranet-acceptance-20261130/) |
| `make verify` | PASS（格式/静态/构建 + Go 单测 + Web 类型检查/53 项测试/构建；`make-verify.log`） |
| 真实 PostgreSQL/RustFS 集成测试 | PASS（专用 DB `yaji_it_test` + 桶 `yaji-it-test`，97 PASS / 0 FAIL；3 个 Mock LDAP 用例因未注入 LDAP 测试环境跳过，已在 LDAP 专项单独执行；`integration-tests.log`） |
| 交付代码提交 | 本文档所在提交（含迁移、LDAP、发行/备份恢复脚本、测试 fixture、文档；发行包由同一工作树构建） |

镜像清单（包内 `images.manifest.tsv` / `images.manifest.md`）：

| 角色 | 镜像 | 记录 digest | 架构 |
|---|---|---|---|
| 雅集后端 | `yaji-app:0.1.0-intranet-batch2` | `sha256:4111dfb22205962346d3cb53e8f0a72e7af772555814b8075bce1f747f018f39` | linux/arm64 |
| 雅集前端 | `yaji-frontend:0.1.0-intranet-batch2` | `sha256:9ab397698795cfc4c4a5cc297f5b2d6a2668d94dd332dd98ae9a1fc0155249ff` | linux/arm64 |
| PostgreSQL | `postgres:16-alpine` | `postgres@sha256:f4610795587492cd4fb887c2dc3de301b813278bb6f616992061141b5f15ac36` | linux/arm64 |
| RustFS | `rustfs/rustfs:1.0.7` | `rustfs/rustfs@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c` | linux/arm64 |

构建基础镜像（仅构建端）：`golang:1.27-alpine@sha256:70bd7dde…`、`alpine:3.22@sha256:49340b34…`、`node:24-alpine@sha256:116b800c…`、`nginx:alpine@sha256:785835ea…`。发行包不含真实秘密、测试 CA/私钥或备份数据。

## 2. 断公网冷启动拓扑与证据

```text
宿主机（仅 docker load / docker compose 编排，不向应用注入公网）
  │
  └─ Docker internal network 172.25.0.0/16（无公网网关）
       ├─ frontend (alias yaji.intranet.test:80)
       ├─ app      (alias preview.intranet.test:8089)
       ├─ postgres / rustfs
       ├─ gitea     HTTPS :3000，内网测试 CA（测试服务）
       ├─ mock-ldap LDAPS :1636，合成账号（测试服务）
       ├─ acceptance-client（验收端，无公网路由）
       └─ acceptance-browser（Chromium，无公网路由）
```

- 有效 compose 网络为 `internal: true`；所有应用服务 `pull_policy: never`（证据：`network-config-proof.txt`）。
- 冷启动期间捕获 Docker image 事件为空（`docker-image-events.log` 0 字节），安装日志记录“无 pull/build 镜像事件”；**不以此单独作为断网证明**。
- 三个容器（client / app / browser）实测：
  - `ip route` 只有 `172.25.0.0/16 dev eth0`，没有默认路由；
  - `https://example.com`、`http://1.1.1.1` 均 BLOCKED；外部 DNS 查询 BLOCKED；
  - 内网 `http://yaji.intranet.test/healthz`、HTTPS Gitea、LDAPS Mock LDAP 均 OK。
  - 证据：`network-client.txt`、`network-app.txt`、`network-browser.txt`。
- 恢复环境：源 Gitea 不启动，恢复验收端 `SOURCE_GITEA=BLOCKED`、`EXTERNAL_HTTPS=BLOCKED`、`RESTORE_WEB=OK`（`network-restore.txt`）。

冷启动使用发行包内 `install.sh --overlay <验收 overlay>`：先 `docker load` 预载镜像，随后只 `up -d --pull never --no-build`；无 seed，管理员由 `admin-init.sh` 显式初始化（`admin-init.log`）。

## 3. LDAP 登录与绑定（Mock LDAP，真实协议）

实现见 [LDAP 文档](ldap.md)；本批实测为**合成账号 + 自建 OpenLDAP Mock + LDAPS + 测试 CA**，不是组织 LDAP/AD。

| 场景 | 结果 | 证据 |
|---|---|---|
| 首次目录登录创建普通成员账号、无需本地密码 | PASS | `ldap-acceptance.log` |
| 重复目录登录沿用同一雅集账号 ID | PASS | 同上 |
| 已有本地账号显式绑定，沿用原 ID/作品/权限 | PASS | 同上 |
| 同名目录用户不合并（派生独立账号） | PASS | 同上 |
| 同邮箱目录用户不合并 | PASS | 同上 |
| 错误密码、空密码、不存在用户 | PASS（401/400） | 同上 |
| 非准入组拒绝 | PASS（403） | 同上 |
| 同一目录身份绑定第二个账号拒绝、不合并 | PASS（409） | 同上 |
| LDAP-only 账号 OAuth 授权、刷新、撤销 | PASS（可调用官方 MCP） | 同上 |
| 账号禁用后会话、LDAP 登录、MCP 授权失效 | PASS | 同上 |
| 目录不可达时 LDAP 503、本地登录不受影响 | PASS | 同上 |
| 错误 CA / 主机名不匹配必须失败 | PASS（真实 LDAPS 客户端，`KindTLS`） | `ldap-tls-negative.log` |
| 真实组织 LDAP/AD | **待现场验收** | 未联调；不把 Mock 结果写成已联调 |

汇总：`Mock LDAP 验收：PASS 45 / FAIL 0`；`go test ./internal/ldap` 三个协议/TLS 测试 PASS。

## 4. HTTPS Gitea 与固定版

- 测试 Gitea 1.24 以内网测试 CA 提供 HTTPS（`gitea-cert.txt`）；不信任该 CA 的验收端访问失败（`gitea-setup.log`）。
- 静态站 fixture 推送到 Gitea 仓库 `dist/`，导入 `https://gitea.intranet.test:3000/yaji/ridge-site.git` ref `main` subdir `dist`。
- 导入返回的 commit 与测试源 `git rev-parse HEAD` 一致（`gitea-commit.txt`，本次 `eb1c7b0d82a9bec8eb9a0b6d19d81bf95847f2b9`）。
- 文件清单含 `index.html`、`assets/app.js`、`assets/site.css`；`digest` 由验收端按契约独立复算一致；实际下载字节 SHA-256 与 `packageSha256` 一致（`core.log`）。
- 独立预览票据返回 `CSP: sandbox allow-scripts`、`Cache-Control: no-store`；入口包含包内 `assets/app.js`。
- 撤回指定版本后，旧下载/旧预览票据均不能再取资源；Gitea 固定版本身保持可用。
- 证书不受信的第二个 app 实例（空 CA）导入失败且不生成版本；`http://` 降级被 `insecure_git_url` 拒绝（`badca.log`、`badca` PASS 3/3）。
- 停止测试 Gitea 后：本地上传新版本可用、旧固定版下载 SHA 不变、旧固定版预览可用、Gitea 导入失败且不回落（`offline.log`，PASS 4/4）。

## 5. 独立预览与浏览器

- 浏览器验收端位于隔离网络，容器内 Chromium 直接打开预览票据 URL。
- 页面包内 `<script type="module" src="./assets/app.js">` 实际执行，DOM 出现 `preview-js-ok:42` 标记（`browser-preview.html`）。
- 撤回后的旧预览 URL 在浏览器中显示“预览不可用”，不再执行包内 JS（`browser-withdrawn.html`）。
- 恢复实例的同一固定版预览在浏览器中同样执行 `preview-js-ok:42`（`browser-restore.html`）。
- 主站 iframe 的沙箱/CSP 行为沿用既有实现，未在本批重做 UI。

## 6. 官方 MCP 边界（确定性客户端）

真实模型/客户端现场未在本批断网环境重跑；以下由确定性 HTTP/MCP 客户端完成，**不计为真实模型/客户端现场证据**（上一批双客户端验收见 [双 Agent 端到端验收](agent-e2e-acceptance.md)）。

| 场景 | 结果 | 说明 |
|---|---|---|
| OAuth 授权 + PKCE + 官方 MCP 调用 | PASS | 本地账号与 LDAP-only 账号均完成授权后 `yaji_whoami` |
| refresh 续期、revoke 后拒绝 | PASS | 撤销访问令牌后 MCP 401 |
| 私有上传（MCP 签发）→ PUT → 建版 → 发布 | PASS | 上传任务不打印凭据；Bearer 传输 |
| MCP 下载任务实际取字节并核对 SHA | PASS | `sha256` 一致 |
| 匿名/不同主体使用他人下载任务 | PASS（拒绝） | 401/403 |
| 同键同参重放 | PASS | 返回原对象且 `idempotentReplayed=true` |
| 同键不同参 | PASS（`idempotency_conflict`） | 拒绝 |
| 首次公开审批服务端规则 | PASS（保持 pending） | 申请后作品仍私有；审批 `apr_co06ad3h0de7odb33vv0` 保持待批 |
| 可信、可审计的独立审批渠道 | **待现场验收** | 缺少获准渠道；未用聊天“同意”、改库或后台点击冒充批准 |
| 真实模型/客户端在断网内网现场 | **未验收** | 本批明确单列，不回落公网、不向模型交凭据 |

## 7. 备份与恢复

- 备份：短暂停止 app/frontend，`pg_dump -Fc`；停止 rustfs，对专用数据卷做文件级 tar；重启服务。两份文件均记录 SHA-256（`backup-metadata.json`）。
   - `postgresDumpSha256`：`1cc2f0e6c77116752560c4c026e1ea467a62bb5ee95fde6385157e3c19ae111e`
   - `rustfsDataSha256`：`ba974f8441eb5db6ce1d46474ab51cce82c5c30e16b92caa50ffd70c7079e46f`
- 恢复：独立项目 `yaji-intranet-restore`、独立 PostgreSQL/RustFS 卷、源 Gitea 不启动；恢复前核对摘要。
- 恢复后逐项 PASS（9/9，`restore-verify.log` / `restore-results.json`）：
  - 原作品与固定版本 ID 可按 ID 查询；
  - 版本 digest 不变且文件清单可独立复算；
  - 下载原件 SHA-256 与备份前一致；
  - 私有作品匿名访问仍 404；
  - 预览票据可用且带沙箱/no-store；
  - 浏览器执行同一固定版包内 JS；
  - 源 Gitea TCP 不可达；恢复实例导入失败且不降级 HTTP。
- 密钥（DB/S3/SESSION/LDAP/CA）、管理员密码不在备份中，恢复时由运维重新注入（见 [备份与恢复](backup-restore.md)）。备份目录未进入 Git/发行包。

## 8. 逐项结论

| # | 项目 | 结论 |
|---|---|---|
| 1 | 本地开放注册与密码登录保留；LDAP 不可用不影响本地 | PASS |
| 2 | LDAP 首次开户/重复/显式绑定/不合并/错误密码/准入/禁用 | PASS（Mock LDAP） |
| 3 | LDAP-only 账号完成官方 MCP OAuth，无需本地密码 | PASS（确定性客户端） |
| 4 | 组织 LDAP/AD 真实联调 | **待现场** |
| 5 | HTTPS Gitea 导入、commit/文件清单/摘要核对 | PASS |
| 6 | Gitea 证书不受信失败、不降级 HTTP | PASS |
| 7 | 停止 Gitea 后本地上传、旧版下载、旧版预览 | PASS |
| 8 | 可重复生成的离线发行包（镜像/compose/模板/清单/校验/安装/管理员初始化） | PASS（arm64 实测） |
| 9 | 目标端预载后不构建、不拉取、不安装依赖启动 | PASS（网络探测 + 事件记录） |
| 10 | 断公网冷启动与核心链路 | PASS |
| 11 | 浏览器在独立预览域执行包内 JS；撤回后旧票据失效 | PASS |
| 12 | MCP 授权/续期/撤销/私有传输/同键续办 | PASS（确定性客户端） |
| 13 | 可信首次公开审批 | **待现场**（保持 pending；服务端规则 PASS） |
| 14 | 真实模型/客户端断网现场 | **未验收**（单列） |
| 15 | 备份一致快照、空实例恢复、旧版核验/预览 | PASS |
| 16 | 恢复时公网与源 Gitea 不可达 | PASS |
| 17 | `linux/amd64` 发行包 | **未实测** |
| 18 | 生产 TLS/反向代理、容量/并发、真实组织 CA | **待现场** |

### 8.1 失败/未通过项与原因

本批**没有**把未完成项记为 PASS。以下原因不是代码回归，而是现场输入或本轮范围缺失：

| 未通过/未覆盖项 | 原因 | 当前处置 |
|---|---|---|
| 组织 LDAP/AD 联调 | 没有组织目录地址、准入组、服务账号与责任人的现场输入 | 只交付 Mock LDAP；配置与代码已就绪，按 [LDAP 文档](ldap.md) 第 2 节接入后需现场复跑 |
| 可信首次公开审批 | 没有获准的独立审批人及其可验证、可审计渠道 | 审批保持 `pending`（`apr_co06ad3h0de7odb33vv0`）；不接聊天“同意”、不改库、不点后台冒充批准 |
| 真实模型/客户端断网现场 | 本批断网环境没有获准的内网模型端点 | 用确定性客户端验收雅集服务链路；真实客户端现场单列，不回落公网、不交凭据给模型 |
| `linux/amd64` 发行包 | 本轮只在本机 arm64 构建与验收 | 发布脚本保留 `--arch amd64`；需在 amd64 构建端重建并复跑同一验收 |
| 生产 TLS/反向代理、容量/并发 | 首版内网交付以内部 HTTP + 隔离网络验收；生产 TLS 由现场反向代理负责 | 记录为待现场；正式上线前需按 [Docker 部署](docker-deployment.md) 第 7 节完成 |
| 组织 CA 下的真实 Gitea | 本轮使用真实 Gitea 1.24 + 测试 CA（内网 CA 等效场景） | 证书不受信、主机名不匹配、CA 正确性已验证；组织 CA 与生产域名需现场复验 |

## 9. 复跑命令

```sh
# 1) Mock LDAP（独立项目 yaji-ldaptest，端口 18180）
bash scripts/ldap-test-up.sh
python3 scripts/ldap-acceptance.py --reset
bash scripts/ldap-test-down.sh

# 2) 重新生成发行包（构建端可联网；arm64）
bash scripts/release-build.sh --version 0.1.0-intranet-batch2

# 3) 内网断网冷启动 + 核心 + MCP + 备份恢复（隔离 internal 网络）
bash scripts/intranet-acceptance.sh dist/yaji-release-0.1.0-intranet-batch2-arm64.tar.gz

# 4) 单元/静态/Web 验证与专用 DB/桶集成测试
make verify
# 集成测试需专用 PostgreSQL/RustFS（本批使用 yaji-ldaptest 实例上的独立库/桶）：
#   YAJI_TEST_DATABASE_URL / YAJI_TEST_S3_* + go test ./... -count=1 -v
```

本批实际结果：`make verify` 退出 0；集成测试 97 PASS / 0 FAIL（3 个 `TestMockLDAP*` 因该轮未注入 LDAP 环境变量跳过，已在 LDAP 专项中执行并通过）。

## 11. P1 整改注记（2026-12-01，覆盖本文件旧字段/202 假设）

> 本文件第 1–10 节记录 2026-11-30 首版验收；P1 发布治理模型（`publish-model-redesign.md` v1.5）落地后，旧字段与首次公开语义已变化，复跑内网验收前必须按本节更新脚本/断言。

- **旧字段已删除**：`packageSha256`、`recommendedVersionId`、`bookmarks.versionId` 等旧字段/请求参数不再存在；P1 使用 `dist.sha256`/`manifest`、`defaultVersionId`、作品级收藏。旧字段请求按契约返回 `400 field_removed`（见 `api-contract.md` §10）。
- **首次公开/下架 202 语义按配置**：默认 `YAJI_PUBLISH_REVIEW=auto` 时首次公开直接 200 生效；仅 manual 模式返回 `202 approval_required` + approvalId，批准后执行才生效。管理员下架默认直接生效、不返回 202（P1 不做双人审批）。验收脚本不得无条件断言 202。
- **迁移步骤**：内网实例升级必须按 [p1-migration-runbook.md](p1-migration-runbook.md) 执行 0008→0010 + `make p1-backfill APPLY=1`，核对 `remaining=0` 且 `works.slug` 收紧后再启动新后端；P0-03 存量归档转私清单需通知 owner。空库直接 `make seed`（0001→0010）。
- **运维工具进镜像**：`yaji-backfill-p1`/`yaji-migrate-storage`/`yaji-gc-blobs` 已随 backend 镜像打包（`/app/`），离线备份→迁移→校验→恢复不再依赖宿主机 Go 工具链；GC/对账命令见 runbook §3。
- **备份恢复**：`make backup`/`make restore` 默认路径已可用（`ENV=.env`、`OUT=backups/<UTC 时间>`、`BACKUP=backups/ 最新`），P1 的 dist/manifest 字节与 ref_count 一致性纳入恢复校验。

## 10. 数据边界与清理

- 所有有写入的验收使用专用 compose 项目、专用数据库/桶/卷与合成账号；未操作现有开发库/桶/真实账号。
- 验收结束后清理 `yaji-intranet-acceptance`、`yaji-intranet-restore`、`yaji-ldaptest` 项目容器与卷；证据目录不含密码、Cookie、Bearer、备份数据或 `state.json`。
- 发行包与备份数据留在运维控制目录，不进 Git；测试 CA 由 `scripts/test-ca.sh` 生成，已在 `.gitignore` 中排除。
