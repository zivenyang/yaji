# 雅集 P4 GA 发行说明

> 当前作品/版本 P0 候选：**0.2.0-rc3.20261206**，见 [`release-notes-work-version-p0.md`](release-notes-work-version-p0.md)。

**状态：** 2026-12-02 P4 GA 候选（release-ops 初稿）。基线 `main@6ebd651` + P4 收口改动。
本文随发行包模板更新；正式发版时按最终 SHA/版本号补全。

## 1. 版本与兼容基线

| 项目 | GA 值 |
|---|---|
| 镜像/发行版本 | `YAJI_RELEASE_VERSION`（包内 `VERSION.version`，构建脚本默认取 git 短 SHA） |
| 架构 | `linux/arm64` 已实测；`linux/amd64` 入口保留（发布构建机需 `--arch amd64` 复核） |
| DB migration head | 以 `backend/migrations/` 最大编号为准（P3 为 `0015_p3_remediation.sql`；P4 新增迁移从 `0016` 起，只增） |
| Registry 协议 | `yaji-registry/v1` + dist `tgz-v1`（契约冻结，见 `docs/api-contract.md`） |
| HTTP/MCP 契约 | GA 冻结；P4 不新增旧客户端兼容 shim |
| Go / Node / 基础镜像 | 发行包 `images.manifest.md` 记录固定 digest |

## 2. P4 发布硬化内容

- **compose 最小权限**：`no-new-privileges`；app/frontend 只读根 + tmpfs + `cap_drop ALL`；
  frontend 仅保留 `CHOWN/NET_BIND_SERVICE/SETGID/SETUID`，postgres 仅保留启动必需能力；
  RustFS 增加 `/health` 健康检查，app 依赖 `service_healthy`；全部服务日志有大小上限。
- **镜像可追溯**：`images.manifest.tsv` 记录 tag、**docker image ID**、RepoDigest、架构、角色；
  `install.sh` 启动前核对 image ID/架构，不一致拒绝启动。
- **发行包可信**：`SHA256SUMS` 覆盖全部包内文件；`VERSION.compose_sha256` 二次校验 compose；
  包内文件白名单 + 私钥/AWS/GitHub/Slack 令牌特征扫描；禁止 `.env`/`*.key`/符号链接。
- **安装/初始化加固**：`install.sh` 预检 SHA256SUMS/架构/镜像 ID/CHANGE_ME/弱默认秘密/compose config，
  `--check` 可只校验；健康失败打印 ps/logs 且不删卷；同版本幂等、跨版本拒绝并指向 upgrade/rollback。
  `admin-init.sh` 强制密码文件（普通文件、600/400、10–200 字符、只读挂载、不回显），执行后只读复核。
- **升级/回滚**：`upgrade.sh` 备份先行、只读 migration plan、原子版本切换、失败自动镜像回滚；
  `rollback.sh` 旧包镜像回滚 + 健康/smoke；数据回滚走 `restore.sh` 到全新项目（见 `docs/upgrade-deploy.md`）。
- **主站安全头**（nginx）：CSP、nosniff、Referrer-Policy、Permissions-Policy、
  TLS 终止时的 HSTS（`X-Forwarded-Proto=https` 才下发）；静态/SPA 完整下发，反向代理不覆盖 app 的 CSP。
  `nginx.conf` 改为官方 nginx 镜像的 envsubst 模板（`/etc/nginx/templates/default.conf.template`），
  启动时用 `YAJI_PREVIEW_ORIGIN`（dev=YAJI_DOCKER_PREVIEW_BASE_URL，release=YAJI_PREVIEW_BASE_URL）
  生成精确的 `frame-src 'self' <preview origin>`；**frontend 镜像必须用新 Dockerfile 重建**，旧镜像与新 compose 不兼容。
- **配置**：release 模板只含 `CHANGE_ME` 占位；新增 `YAJI_TRUSTED_PROXY_CIDRS`、
  `YAJI_LOG_FORMAT=json`、`YAJI_LOG_LEVEL=info`；public 模式弱默认值由后端 config 拒绝。
- **Makefile GA 目标**：`make p4-release-verify`（compose 渲染/脚本语法/发行入口）、
  `make p4-gates`（`verify` + 发布静态门禁）、`make release-verify PACKAGE=<dir>`（复核发行包）。

## 3. 升级/回滚摘要

```sh
# 升级（备份先行；任一失败自动镜像回滚）
bash upgrade.sh --env yaji.env --from-release-dir <旧包> --backup-dir <备份目录>
# 镜像回滚
bash rollback.sh --env yaji.env --from-release-dir <旧包> --backup <备份目录>
# 安装后 smoke（全项 PASS 才算部署成功）
bash verify-install.sh --env yaji.env
```

## 4. 已知限制与残余风险

- 本轮隔离演练使用同一镜像不同 tag 验证布局/流程；跨真实旧版本 schema 升级由 data-ops/qa-e2e fixture 覆盖。
- 完整 `images.tar.gz` 打包未在本轮构建机磁盘条件下实跑；需在发布构建机执行并归档 SHA256SUMS。
- nginx CSP 已实测响应头与 envsubst 精确替换；浏览器 console 无 CSP violation 的实测仍待 QA 浏览器矩阵补做。
- CSP `frame-src` 已从“允许任意 https”收紧为启动时 envsubst 注入的真实预览 origin；残余要求是
  发行/部署必须重建 frontend 镜像并正确设置 `YAJI_PREVIEW_BASE_URL`（预览站与主站不同 host）。
- 镜像签名/GPG 签名、多架构同包、Kubernetes/Helm 不在首版范围。
- 备份不含密钥/CA/会话密钥；恢复实例由运维重新注入。RPO/RTO 见 `docs/backup-restore.md`。

## 5. 验证证据（本轮 release-ops）

| 检查 | 命令 | 结果 |
|---|---|---|
| compose 渲染（dev 全 profile） | `docker compose --profile stack --profile gitea --profile ldap-test --profile mirror config --quiet` | exit 0 |
| compose 渲染（release） | `docker compose --env-file <临时env> -p ... -f deploy/release/docker-compose.yml config --quiet` | exit 0 |
| 静态门禁 | `make p4-release-verify` | exit 0 |
| 发行包布局生成/自校验（layout-only） | `bash scripts/release-build.sh --version 0.1.0-p4test-a --skip-build --layout-only` | exit 0，`--verify-package` PASS |
| 隔离全新部署 | `install.sh --env yaji.env --allow-preloaded-images`（project `yaji-p4-release-<rand>`，随机端口） | exit 0，4 容器 healthy |
| 安装后 smoke | `verify-install.sh --env yaji.env` | PASS 10 / FAIL 0 |
| 管理员初始化幂等 | 隔离 project `yaji-p4-admin-<rand>`：`admin-init.sh` 连续两次 + SQL `select count(*) from users where role='admin'` | RUN1 exit 0（创建 admin）；RUN2 exit 0（“已存在管理员账号，未创建任何新账号”）；admin count = 1；证据 `/tmp/yaji-p4-admin-idempotency.log` |
| nginx 安全头 | `nginx -t` + 临时 nginx 容器 curl（静态/CSP/HSTS/proxy 502）+ envsubst 模板实测 | `nginx -t` 成功；CSP `frame-src 'self' https://preview.example.test` 精确替换；静态含完整 CSP/5 头；HSTS 仅 `X-Forwarded-Proto=https`；代理错误页有 nosniff |
| 升级/回滚演练 | `upgrade.sh` / `rollback.sh` | **未执行**（时间盒；脚本/文档初稿已交付，需在隔离项目补演） |

> 不得把上表未执行的项写成 PASS。完整 GA 门禁以 QA `docs/verification/p4/<UTC>/` 为准。

## P1 复评整改补充（2026-12-02，未提交）

- **P1-01**：upgrade/rollback 支持基线 4 列清单与无 verify-install 的旧包；备份/回滚锚点使用实际运行镜像与实际卷；迁移预检 fail-closed；镜像绑定在启动后复核。实测旧格式包升级→严格 smoke→回滚闭环（证据 `docs/verification/p4/remediation-release-20261202T133130Z/`）。
- **P1-02（verify-install）**：按 `/healthz?mode=ready` 顶层 status + dependencies 判定，200+degraded 一律 FAIL；容器 liveness/健康与 readiness 分离；`--legacy` 仅回滚旧镜像；`--self-test` 12 项负控。
- **P1-06**：`release-build.sh` 增加 build labels、`images.sbom.json`（镜像/layer/labels + OS 包 inventory，非 SPDX 全量 SBOM）、`dist/*.summary.json`（包 SHA/镜像 ID/构建标签）；layout-only 明确标注非正式包。默认 Alpine `images.tar.gz` 本轮 **BLOCKED**。
- **P1-07**：发行 compose/env 透传 `YAJI_RATE_LIMIT_*`、`YAJI_MIRROR_STATUS_URL`、`YAJI_PUBLISH_REVIEW`、`YAJI_TAKEDOWN_PUBLIC_STATUS`；支持 `YAJI_DATABASE_URL`/`YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT` 覆盖并把 CA 只读挂载进 app；public 模板给出 require/verify-full 示例，intranet 默认 disable。
- **P1-09（nginx 部分）**：access log 字段白名单（去掉 IP/Referer/UA/query；transfers、`/pv/`、`/oauth/` redact；只保留 method/path/协议/status/bytes/request_time/request_id），error_log 降到 crit；QA `ga-log-redaction` 复跑 + 浏览器矩阵仍待最终 SHA。
