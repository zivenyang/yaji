# 雅集 · 备份与恢复

**状态：** P4 GA（2026-12-02）。备份允许**短暂停写**以取得 PostgreSQL 与 RustFS 的一致快照；不承诺跨存储事务或零停机。恢复目标必须是**全新 compose 项目/空卷**；恢复后默认自动核对。

## 1. 备份内容与边界

| 内容 | 方式 | 说明 |
|---|---|---|
| PostgreSQL | `pg_dump -Fc` | 账号哈希、作品、版本、P2 Issues/举报/通知、P3 统计、审计等 |
| RustFS 对象 | 停止 rustfs 后对数据卷做 `tar.gz` | dist tarball、manifest、逐文件对象 |
| metadata.json | 脚本生成（formatVersion=2，兼容 v1） | migration head、P2/P3 表计数、对象统计、镜像/digest、两项 SHA-256、停写时间窗 |
| 配置/密钥 | **不在备份中** | `YAJI_DB_PASSWORD`、S3 密钥、`YAJI_SESSION_SECRET`、LDAP 账号、CA 私钥、管理员密码由运维独立保管 |

备份目录含私有数据：脚本拒绝写入 Git 工作区，目录 700、文件 600。不要把备份、密钥、`.env` 放进 Git 或普通发行包。

## 2. 备份

```sh
# app 镜像解析顺序：--app-image > env YAJI_RELEASE_VERSION > 运行中容器镜像 > YAJI_APP_IMAGE > yaji-app:local
bash scripts/backup.sh --env yaji.env --out /srv/yaji-backup/2026-12-02 --project yaji
# 或 make backup ENV=yaji.env OUT=/srv/yaji-backup/2026-12-02
```

流程：

1. `docker compose stop app frontend`（停写），记录 `writePauseStartedAt`；
2. `pg_dump -U yaji -Fc -d yaji` 导出数据库；
3. 在 postgres 仍运行、应用已停写时采集：migration head/name/appliedCount、表计数（works/versions/issues/reports/notifications/audit/analytics/日表/基线/blobs/uploads）、对象统计（blobs 行/字节、dist 字节、manifest 版本数）；
4. `docker compose stop rustfs`；对 `${project}_yaji-rustfs` 卷做文件级 tar；
5. 重启 rustfs/app/frontend，等待健康，记录 `writePauseEndedAt`；
6. 计算两项 SHA-256，记录 app/frontend/postgres/rustfs 镜像与 digest，写 `metadata.json` 与 `README.txt`。

**写窗口：** 备份期间 app/frontend 停止，新写入失败，客户端需重试；RPO=备份点，RTO 取决于数据量（见 §6）。失败时脚本也会尝试重启服务。

## 3. 恢复（P0-01 整改后）

> 下文是现行恢复脚本的核对口径，不是生产流量切换许可。远程 MCP 候选的[恢复门槛](verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md#31-迁移停用回滚与恢复)另要求隔离阶段恢复数据、切流前撤销陈旧凭据并核对备份后的治理决定；随候选脚本交付后再更新调用方式。换 `YAJI_SESSION_SECRET` 不会注销已存库、按 token 哈希查询的 Web 会话和 OAuth token。

```sh
bash scripts/restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-12-02 \
  --project yaji-restore-<ts> --owner-cookie-file /run/secrets/yaji-owner-cookie
# 选项：--preflight-only（只做隔离预检，零写入）、--skip-verify（不建议）、
#       --keep-on-failure（保留失败现场）、--app-image、--overlay、--verify-object-limit
```

恢复脚本的隔离与安全顺序（**首次破坏性写入前全部完成**）：

1. 校验备份三项摘要（postgres.dump / rustfs-data.tar.gz / metadata.json），并记录快照；
2. 拒绝 `--project yaji`、与备份来源同名、已有容器/带本项目标签卷、已有同名数据卷；
3. 渲染 compose 并只接受：`postgres`/`rustfs` 各恰好一个 **volume** 挂载、target 分别为
   `/var/lib/postgresql/data` 与 `/data`、卷为**本项目新建 local 命名卷**、无 external、
   无 bind、无 driver/driver_opts、无 name 覆盖、postgres `PGDATA`/`POSTGRES_DB` 为预期值；
   任一不满足立即退出，不创建任何容器/卷（`--preflight-only` 可离线跑完整预检）；
4. 启动空 postgres 后**对实际 docker 对象**复核：`docker volume inspect` 的
   Driver=local / Options={} / 本项目 label / Mountpoint 在 DockerRootDir 下；
   `docker inspect` 容器实际挂载 Destination 与卷名；只允许 1 个数据卷；
5. 校验实际 `show data_directory=/var/lib/postgresql/data`、`current_database()=yaji`、
   `pg_database` 仅 yaji、`public` 业务表=0、`schema_migrations` 不存在；
6. `pg_restore --single-transaction --no-owner --no-acl`（**不使用 `--clean/--if-exists`**）；
   失败时单事务整体回滚，目标库仍为空，源备份 SHA 不变；
7. 启动空 RustFS → 实际卷/挂载复核 → **停止 rustfs 再解包**对象快照 → 重启并等待健康
   （避免运行中改写数据目录导致 RustFS 503）；启动 app/frontend 并等待健康；
8. formatVersion>=2 备份自动运行 `verify-restore.sh`（见下表）；失败保留现场并非零退出。

### 恢复后核对矩阵（verify-restore.sh，fail-closed）

| 检查 | 方式 | 失败/不确定处理 |
|---|---|---|
| 目标 project | 每个容器 `Project` label == `--project` | FAIL |
| 目标卷/挂载 | 实际卷 driver/options/label/mountpoint + 容器 Destination | FAIL |
| 实例健康 | `GET /healthz` = 200 且**顶层 `status=ok`**；`instance` 与渲染配置一致；database/objectStorage/migrations 依赖 ok | degraded/unhealthy 一律 FAIL（200+degraded 不得 PASS） |
| migration head | 容器内 `yaji-admin migrate-status -json`：`appliedHead==metadata.migrationHead`、`pending=0`、无 checksum 异常 | FAIL；升级恢复可显式 `YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT=1` |
| 全量版本对象 | 容器内 `yaji-admin verify-storage -json`：全部 work_versions（含无 dist/manifest 的遗留版本），分列 missingDist/Manifest/Files、无清单、预算耗尽、SHA/大小、引用漂移；`totalVersions==metadata.workVersions` | FAIL（完整性）/INCOMPLETE（预算/无清单）；均非零 |
| P2 表计数 | works/versions/issues/reports/notifications/audit/blobs/uploads 精确等于 metadata | FAIL |
| P3 数据 | baseline 精确；原始事件/日聚合 >= 备份；analytics_job_state aggregate/cleanup 存在 | FAIL |
| 私有双路径 | owner cookie 访问私有作品=200 **且**匿名=404；缺少 owner cookie 判 INCOMPLETE（退出码 3） | FAIL/INCOMPLETE |
| 对象私有权限 | 授权读取由 verify-storage 验 SHA；RustFS 匿名对象 GET 与匿名 LIST 均必须 403/401 | FAIL |

`verify-restore.sh` 可独立重跑（只读）：

```sh
bash scripts/verify-restore.sh --env yaji-restore.env --backup <dir> --project <new-project> \
  --compose <pkg>/docker-compose.yml --owner-cookie-file <file> [--json] [--report /tmp/verify.json]
```

退出码：`0=PASS`、`1=FAIL`、`3=INCOMPLETE`（SKIP/不确定，不得视为通过）、`2=用法/前置错误`。
**GA 验收必须提供 owner cookie 完成私有授权路径；缺 cookie 时 verify 不会 exit 0。**

### 恢复隔离负控（remediation-data-* 证据）

| 场景 | 期望 | 实测 |
|---|---|---|
| 正常渲染（基线） | preflight exit 0，零资源 | PASS |
| postgres bind mount | 首次写入前拒绝，无容器/卷 | PASS |
| external 卷 / `name` 覆盖 / driver_opts | 拒绝 | PASS |
| 挂载 target 错误 | 拒绝 | PASS |
| 目标已有同名数据卷 | 拒绝 | PASS |
| 损坏 dump（截断） | restore 非零；单事务回滚后 public 表=0、无 schema_migrations；源备份 SHA 不变 | PASS |
| 停 S3 / healthz degraded | verify 非零（不得 200+degraded PASS） | PASS |
| 缺 owner cookie | verify exit 3 INCOMPLETE | PASS |
| 无清单遗留版本 / 预算耗尽 | verify-storage INCOMPLETE、非零 | PASS |

可复跑离线负控：`bash scripts/migration-drill.sh --restore-guards`（正常预检 0；bind/external/name/target/已有卷均写入前拒绝且零容器/零卷）。

## 3.1 已知历史数据缺口（不得当 PASS）

历史 0016 之前的备份可能存在 `blobs` 行缺失/引用漂移或“无 dist/manifest 的遗留版本”。
`verify-storage` 现按**全量版本**清单报告（不再只筛选 10/102 个有 dist+manifest 的版本），
遇到以下情况返回 FAIL/INCOMPLETE 并列出受影响版本/公开作品：

- `missingBlobRows` / `refCountDrift`（含低计数共享对象）；
- `missingDist` / `missingManifest` / `missingFiles`（对象缺失或 SHA/大小不符）；
- `noArtifactsVersions`（无清单的遗留版本）；
- `budgetExhausted` / `unverifiedVersions`（覆盖不完整）。

实测（只读恢复到隔离项目重跑本工具，`~/yaji-backups/p4-preupgrade-v2-20261202T085831Z`，
migration head 15→16，隔离 project 已清理，核心表计数 73/102/2/22/2/274 与备份一致）：

| 指标 | 实测 |
|---|---|
| totalVersions | **102**（全量，非仅 10 个有 dist+manifest 的版本） |
| versionsWithArtifacts / WithoutArtifacts | 10 / **92**（无 dist/manifest 的历史遗留版本） |
| objectsChecked | 37（有制品版本的 dist+manifest+files） |
| missingBlobRows / refCountDrift | **22 / 6** |
| publicImpact（公开且已发布且缺清单，按本工具口径） | 11 个版本 / 8 个公开作品 |
| 退出码 | **1（FAIL）**，不得当 PASS |

独立评审记录的“22 个缺行摘要 / 6 个公开作品”与本工具全量清单一致；`noArtifacts` 92 包含无
dist/manifest 的 draft/历史版本，`publicImpact` 按“公开且已发布且缺清单”统计（含多版本作品）。
处理顺序：先离机比对备份与原始 SHA，确认缺失范围；按受控重传/迁移修复对象与 blobs 行，
**不得靠删除对象或伪造计数变绿**。历史公开版本缺口须单独评估公开可访问性并记录接受人。

## 4. 密钥与配置的独立保管（恢复时重新注入）

- `YAJI_DB_PASSWORD`、`YAJI_S3_ACCESS_KEY`、`YAJI_S3_SECRET_KEY`；
- `YAJI_SESSION_SECRET`（轮换使签名的 OAuth state 失效，不撤销数据库中的会话、授权码或 OAuth token）；
- LDAP 服务账号 DN/密码、Git 服务账号（如导入需要）；
- 内网 CA 私钥与反向代理 TLS 证书私钥；
- 首次管理员密码（仅初始化使用）。

建议放入组织秘密管理/加密介质，备份目录与应用配置分开授权。

## 5. 失败处置

1. **摘要不匹配/备份损坏**：不要恢复；从离机副本重取，核对 `metadata.json` 两项 SHA-256。
2. **恢复中途失败**：目标项目保留现场；不得对已有卷重复 `restore`（脚本会拒绝）。用新项目名重试，或清理该**新项目**专用卷后重来（不得清理现有 yaji）。
3. **verify-restore 失败**：保留实例与日志；按 FAIL 项处理（最常见：对象快照不完整、head 不一致、私有权限配置错误）。
4. **恢复实例启动不健康**：检查 postgres/rustfs health、镜像版本与 env；确认公网/源 Gitea 不可达是验收要求。
5. 恢复与升级不得同时进行；恢复前确认没有进行中的迁移/清理任务。

## 6. RPO/RTO 与演练

- **RPO**：0（相对备份时刻；备份后到故障前的数据不在备份中）。
- **RTO**（参考，不含人工决策）：`pg_dump` + RustFS tar 时间 + `pg_restore` + 对象解包 + 启动/核对。实际以隔离演练实测为准。
- 每次 GA/升级前必须做一次“真实备份 → 全新项目恢复 → verify-restore → smoke”；证据放 `docs/verification/p4/`。
- 定期（至少每季度）演练恢复到全新项目，确认密钥可从独立保管注入。

## 7. 限制

- 文件级卷快照绑定 Docker 卷；非 Docker 存储需改用对象存储级复制并重新验收。
- 不保证与外部 Gitea/LDAP 状态一致；不包含源 Gitea 仓库历史。
- 票据行随备份恢复，部分旧下载/预览票据在过期前可能仍有效。`yaji-admin cleanup` 只处理过期项，不能作为即时撤销证明；切流单独核对恢复前的票据已失效或已明确撤销。
- `verify-storage` 默认不限制版本数（全量清单）；`--object-limit` 仅限制对象读取预算并显式报告预算耗尽；GA 验收建议 0（不限）或记录覆盖范围。

## 8. 远程 MCP 候选恢复补充（0017）

- 备份包含 `oauth_tokens.resource`、`oauth_codes.resource`、`uploads`（mode/completion/consumption/state 期限）、`upload_slots`、`upload_grants`、`upload_orphan_objects`。恢复后这些状态与快照一致，但**授权资格不得随快照倒退**。
- 切流前在恢复实例执行（或由恢复脚本受控完成）：撤销全部 OAuth access/refresh、未消费授权码、Web 会话、下载/预览票据、未完成上传和未消费 PUT 授权；保留操作/审计/已提交版本历史。`yaji-admin cleanup` 只处理过期项，不能替代即时撤销。
- 撤销清单建议以“按数据库状态批量置 revoked/consumed”实现，并在新实例用新登录凭据做正、负控：旧 Bearer/Cookie/票据/PUT 授权均失败，新凭据可正常读、上传、发布。
- 从独立保留的变更/审计记录复核快照之后的停用、角色/注册权限收窄、下架/转私/关下载/隔离/撤回及审批撤销；无法核实的对象或范围保持关闭，不开放匿名分发或镜像同步。
- 恢复核对完成前不得把 `verify-storage`/`verify-restore` 的 PASS 当成切流许可；证据必须绑定恢复实例的 head=17 与候选镜像。
- **恢复后切流门禁：** 必须用同版 `restore-cutover.sh`（默认 dry-run）提供 `--changes` 备份后变更单，强制撤销旧会话/OAuth/授权码/下载与预览票据/未完成上传/当前 PUT 授权，并重放下架/转私/关下载/版本隔离/撤回/停用/审批撤销；任一项不命中或复核失败即整体回滚并保持隔离。缺少变更单视为不可对账，不得切流；成功后仍需独立评审与同版 verify-install。
