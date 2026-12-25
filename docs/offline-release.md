# 雅集 · 内网离线发行包

[M5 升级与恢复](m5-identity.md)使用 0045。发行白名单包含 `m5.example.json`。本地独立部署保持 `YAJI_M5_FILE` 为空。密钥、真实主体和签发端点在包外管理。恢复先关闭所有委托，使用 `--schema head45` 核对快照和撤销。

[M4 升级与恢复](m4-identity.md)使用 0044。发行包内 `writers.example.json` 仅为模板。独立安装清空 `YAJI_WRITERS_FILE`，写入专属证书和公钥由管理员在包外注入。先验证旧读路径，再逐类开启。正式离线分发必须含镜像归档。

**状态：** 2026-11-30 首版实现。构建端可联网；目标端只预载镜像，不构建、不拉取、不安装依赖即可启动。**实测架构：`linux/arm64`**（macOS arm64 Docker Desktop，Docker Engine 29.9.3）。amd64 入口保留但本轮未实测。

新装默认示例启用本地登录，见 [M3.5 独立安装与配置](m3.5-identity.md)。

## 1. 生成发行包

```sh
bash scripts/release-build.sh --version 0.1.0-intranet-<commit>
# 或 make release-build
```

产物：

| 路径 | 内容 |
|---|---|
| `dist/yaji-release-<version>-arm64.tar.gz` | 发行包（含预载镜像、compose、模板、安装/管理员/备份恢复脚本、校验和） |
| `dist/...tar.gz.sha256` | 外层归档 SHA-256 |
| `dist/yaji-release-<version>-arm64/` | 解包后的目录（可人工检查） |

构建端固定镜像（2026-11-30 digest，详见包内 `images.manifest.md`）：

| 角色 | 镜像 | 说明 |
|---|---|---|
| 后端构建 | `golang:1.27-alpine@sha256:70bd7dde…` | 仅构建阶段 |
| 后端运行 | `alpine:3.22@sha256:49340b34…` | 运行镜像基础 |
| 前端构建 | `node:24-alpine@sha256:116b800c…` | 仅构建阶段 |
| 前端运行 | `nginx:alpine@sha256:785835ea…` | 静态 SPA + 反代 |
| PostgreSQL | `postgres:16-alpine` | 包内记录实际 digest |
| RustFS | `rustfs/rustfs:1.0.7` | 包内记录实际 digest |

`docker save` 保存的是运行时实际镜像；`images.manifest.tsv` 与 `images.manifest.md` 记录 tag、image ID/RepoDigest、架构和角色。包内 `SHA256SUMS` 覆盖所有文件，`install.sh` 启动前强制校验。

## 2. 目标端安装（无公网）

```sh
tar xzf yaji-release-<version>-arm64.tar.gz
cd yaji-release-<version>-arm64
docker load -i images.tar.gz        # 唯一需要外部介质的步骤
cp yaji.env.example yaji.env
chmod 600 yaji.env
vi yaji.env                          # 替换全部 CHANGE_ME；填主站和预览地址，按需配置外部来源和 Git
bash install.sh --env yaji.env
```

`install.sh` 行为：

1. 校验 `SHA256SUMS`；
2. 检查 `images.manifest.tsv` 中所有镜像已预载，缺一即失败并提示 `docker load`；
3. 拒绝仍包含 `CHANGE_ME` 的配置；
4. `docker compose ... up -d --pull never --no-build`；仅等待容器健康，不访问公网；
5. 不执行 seed、不创建默认管理员、不写开发样例。

首次管理员由受控命令显式初始化：

```sh
bash admin-init.sh --env yaji.env --local curator < /受控目录/首次密码
# 选用 oiam 时改用 --issuer 和 --subject
```

- 仅按配置的发行者与明确指定的平台 UUID 建档或提升。此命令不签发会话、不解除本地封禁。实际登录仍需通过平台核验。
- 写 `operations` 与 `audit`（`admin.bootstrap`）。

## 3. 正式配置边界

- 不自动 seed；compose 中没有 seed 服务。
- 不带默认管理员密码、测试 CA、测试私钥、目录密码或备份数据。
- 秘密只从运维持有的 `yaji.env`（或编排平台 secret）注入；模板只含占位符。
- TLS 由前端之前的反向代理/负载均衡终止；`YAJI_PUBLIC_ORIGIN`、`YAJI_PREVIEW_BASE_URL` 必须是浏览器实际地址且不同 host。
- 仅集中模式按 [M2 配置](m2-identity.md)提供客户端密钥、专用 CA 和双向 TLS 证书。
- Git 导入默认只允许明确 host 的 HTTPS；`YAJI_GIT_ALLOW_INSECURE=false`；内网 CA 从包内 `ca/` 挂载。
- 主站/预览站端口默认只绑定 `127.0.0.1`，由反向代理暴露；app 调试端口也只绑定回环。

## 4. 离线/断网验收

包本身不提供“断网证明”。本批验收在独立的 Docker `internal` 网络中启动：

- 服务端（app、postgres、rustfs、gitea）与验收端（client、browser）都没有公网路由；
- 逐容器记录 `ip route`、DNS、外部 HTTPS/HTTP 探测失败；记录内网 DNS、测试 CA、Gitea HTTPS 与 Mock LDAPS 可达；
- 冷启动期间捕获 Docker image 事件，确认没有 `pull`/`build`（但仍以网络探测作为主要证据，不把 `--pull never` 当证明）；
- 完整结果与复跑命令见 [内网首版验收记录](intranet-release-acceptance.md)。

## 5. 备份与恢复

包内 `backup.sh` / `restore.sh` 与仓库 `scripts/` 同源。备份时短暂停止 app/frontend（以及快照时的 rustfs），保证 PostgreSQL 与对象卷同一停写窗口；恢复到新的 compose 项目/空卷。详见 [备份与恢复](backup-restore.md)。

## 6. 未覆盖

- `linux/amd64` 镜像未实测（脚本支持 `--arch amd64`，需在 amd64 构建端重建并复验）。
- 真实组织 GPG/镜像签名、镜像仓库私服、Kubernetes/Helm 未纳入首版。
- 真实反向代理/TLS 证书轮换、容量与并发压测未做。
- 真实组织 LDAP/AD 与可信审批渠道仍待现场验收。

## 7. P4 GA 发行硬化（2026-12-02）

本节覆盖首版之后的加固；与上文冲突时以本节为准。

### 7.1 镜像清单与完整性

- `images.manifest.tsv` 列变为：`image`、`image_id`（`docker save`/`load` 后不变的 image ID）、
  `repo_digest`、`arch`（`linux/<arch>`）、`role`。`install.sh` 逐个核对 image ID 与架构，
  不一致拒绝启动（防介质被替换/混入错误架构镜像）。
- `VERSION` 新增：`build_mode`、`git_commit`、`git_dirty`、`built_at`、`compose_sha256`。
  `install.sh` 校验 `compose_sha256` 与 `YAJI_RELEASE_VERSION == VERSION.version`。
- `SHA256SUMS` 覆盖除自身外全部文件（字典序）；启动前强制校验。
- `release-build.sh` 使用**文件白名单 + 秘密扫描**（私钥、AWS/GitHub/Slack token 特征、
  `.env`、`*.key`、符号链接）拒绝发布。

### 7.2 构建与复核命令

```sh
# 正式包（构建机需有足够磁盘；镜像先 docker load/构建）
bash scripts/release-build.sh --version <version> --arch arm64

# 不重新构建镜像、复用已有 tag（CI/发布构建机）
bash scripts/release-build.sh --version <version> --skip-build

# 只生成脚本/compose/清单/SHA256SUMS（不含 images.tar.gz；仅布局/校验/安装演练）
bash scripts/release-build.sh --version <version> --skip-build --layout-only

# 独立复核一个已生成/解包的包（SHA256SUMS/白名单/秘密/镜像清单/compose 渲染）
bash scripts/release-build.sh --verify-package dist/yaji-release-<version>-<arch>
# 或 make release-verify PACKAGE=dist/yaji-release-<version>-<arch>
```

- 基础镜像固定 tag+digest（Go/alpine/node/nginx/postgres/rustfs），见包内 `images.manifest.md`；
  PostgreSQL/RustFS 也固定 digest，避免 `latest` 漂移。
- `SOURCE_DATE_EPOCH` 可固定 gzip 时间戳与 `built_at`；外层 tar 在 GNU tar 下另加
  `--sort=name --owner=0 --group=0`。macOS bsdtar 不支持这些选项，包字节不保证完全可复现；
  “可复现校验”以固定基础镜像 digest + 内容 SHA256SUMS + git commit 记录为准（残余风险见下）。
- `--layout-only` 仅用于验证/安装演练：`install.sh` 默认拒绝，需显式 `--allow-preloaded-images`；
  **不得作为正式交付物**。

### 7.3 安装前预检

```sh
bash install.sh --env yaji.env --check   # 不启动，校验全部前置条件
bash install.sh --env yaji.env           # 启动并等待 4 容器健康
bash verify-install.sh --env yaji.env    # 安装后只读 smoke（全项 PASS 才成功）
```

`install.sh` 拒绝：CHANGE_ME、已知 dev 弱默认秘密、session secret <32、镜像缺失/ID 不符/架构不符、
compose 渲染失败；同版本重复执行幂等；检测到不同版本运行时拒绝，要求走 `upgrade.sh`/`rollback.sh`。

### 7.4 升级与回滚

见 [升级与回滚 Runbook](upgrade-deploy.md)：`upgrade.sh`（备份先行 → 只读 migration 记录 →
切版本 → 健康/smoke，失败自动回滚镜像）、`rollback.sh`（旧镜像回滚 + 复核）。
数据回滚用 `restore.sh` 恢复到全新项目，不在旧实例覆盖卷。

### 7.5 残余风险

- 完整 `images.tar.gz` 打包路径需在发布构建机实跑并归档 SHA256SUMS（本轮受构建机磁盘/时间限制未跑）。
- 包内 SHA256SUMS 防误传/损坏，不防恶意替换；镜像/GPG 签名不在首版范围。
- 跨架构只验证 arm64；amd64 需在 amd64 构建机重新构建并复验。

## P1-06 复评整改记录（2026-12-02，未 commit）

- `release-build.sh` 现在为 app/frontend 记录 build labels（revision/version/builtAt/mode），生成
  `images.sbom.json`（镜像 ID/layer/labels + 容器内 OS 包 inventory；**不是** SPDX/CycloneDX 全量 SBOM，
  应用依赖仍以 vendor/go.sum/pnpm-lock 为准）与 `dist/<archive>.summary.json`（包 SHA/镜像 ID/构建标签）。
- `--layout-only` 包在 VERSION 中 build_mode=layout-only，install 默认拒绝；**不得当作完整发行包 PASS**。
- **本轮默认 Alpine `images.tar.gz` 完整包：BLOCKED（未构建）**：时间盒内只验证 layout-only 布局/脚本与
  预载镜像安装路径；默认 runtime 构建、空镜像库断网 load/save、目标 Linux 权限未验证。候选 app/frontend
  镜像复用 review 构建（revision e04a594）与基线镜像（a674d48）；最终候选必须从 clean SHA 重建并归档
  Image ID/digest/SBOM/包摘要。
- 隔离 TLS PostgreSQL public 启动 smoke 未执行（BLOCKED）；复现步骤见
  `docs/verification/p4/remediation-release-20261202T133130Z/README.md`。
