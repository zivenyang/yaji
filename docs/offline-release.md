# 雅集 · 内网离线发行包

**状态：** 2026-11-30 首版实现。构建端可联网；目标端只预载镜像，不构建、不拉取、不安装依赖即可启动。**实测架构：`linux/arm64`**（macOS arm64 Docker Desktop，Docker Engine 29.9.3）。amd64 入口保留但本轮未实测。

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
vi yaji.env                          # 替换全部 CHANGE_ME；填真实 origin/CA/LDAP/Git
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
printf '%s' '<受控密码>' > /tmp/yaji-admin-password && chmod 600 /tmp/yaji-admin-password
bash admin-init.sh --env yaji.env --password-file /tmp/yaji-admin-password
rm -f /tmp/yaji-admin-password
```

- 密码只能由文件或 stdin 提供，没有默认密码，不写入镜像/环境/日志；
- 已有管理员时幂等跳过，不会创建第二个管理员；
- 若用户名已被普通账号占用则失败，不提升既有账号；
- 写 `operations` 与 `audit`（`admin.bootstrap`）。

## 3. 正式配置边界

- 不自动 seed；compose 中没有 seed 服务。
- 不带默认管理员密码、测试 CA、测试私钥、目录密码或备份数据。
- 秘密只从运维持有的 `yaji.env`（或编排平台 secret）注入；模板只含占位符。
- TLS 由前端之前的反向代理/负载均衡终止；`YAJI_PUBLIC_ORIGIN`、`YAJI_PREVIEW_BASE_URL` 必须是浏览器实际地址且不同 host。
- LDAP 默认关闭；`YAJI_LDAP_*` 见 [LDAP 文档](ldap.md)。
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
