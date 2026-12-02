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

## 3. 恢复

> **P4 实测注意：** `verify-restore.sh` 首次在迁移 head 处因 `${applied}` 变量后接中文括号触发 unbound variable（脚本 bug，非数据问题）；已在 `a8cf1db` 修复。恢复后自动核对失败时先保留现场，修复脚本后可对同一恢复实例重跑只读核对，不需要重新恢复。

```sh
bash scripts/restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-12-02 --project yaji-restore-<ts>
# 选项：--skip-verify（不建议）、--verify-limit N（默认 50 个版本）
```

恢复脚本会：

1. 核对 `metadata.json` 两项摘要（v1/v2 兼容），不匹配即拒绝；
2. 拒绝 `--project yaji`、与备份来源同名、已有容器/卷、bind mount/external 卷的目标（只允许空实例）；
3. 启动空 postgres → `pg_restore --clean --if-exists --no-owner --no-acl`；
4. 创建 RustFS 卷并解包对象快照；
5. 启动 rustfs/app/frontend，等待健康；
6. formatVersion>=2 的备份自动运行 `scripts/verify-restore.sh`：健康、migration head、表计数、P2/P3 数据、固定版本对象 SHA-256、私有权限；失败则 restore 非零退出并保留现场。

### 恢复后核对矩阵（verify-restore.sh）

| 检查 | 方式 | 失败处理 |
|---|---|---|
| 实例健康 | `GET <base>/healthz` = 200 | 查容器日志/依赖 |
| migration head | 容器内 `yaji-admin migrate-status -json`：`appliedHead==metadata.migrationHead`、`pending=0`、无 checksum 异常 | 默认失败；升级恢复可显式 `YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT=1` |
| 固定版本对象 SHA-256 | 容器内 `yaji-admin verify-storage -json`：回读 dist/manifest/files，校验 SHA-256/大小/blobs 引用行 | 从备份重恢复/修复对象，不得改库掩盖 |
| P2 表计数 | works/versions/issues/reports/notifications/audit/blobs/uploads 精确等于 metadata | 数据不完整，重恢复 |
| P3 数据 | baseline 行数精确；原始事件/日聚合 >= 备份；analytics_job_state aggregate/cleanup 存在 | 检查 worker/迁移 |
| 私有权限 | 私有作品匿名 `GET /api/works/<id>` = 404；RustFS 对象匿名 GET 非 200 | 立即检查 bucket/权限配置 |

`verify-restore.sh` 可独立重跑（只读）：

```sh
bash scripts/verify-restore.sh --env yaji-restore.env --backup <dir> --project <new-project> \
  --compose <pkg>/docker-compose.yml [--json] [--report /tmp/verify.json]
```

## 4. 密钥与配置的独立保管（恢复时重新注入）

- `YAJI_DB_PASSWORD`、`YAJI_S3_ACCESS_KEY`、`YAJI_S3_SECRET_KEY`；
- `YAJI_SESSION_SECRET`（更换会使旧会话/OAuth state 失效）；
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
- 恢复后旧下载/预览票据在过期前可能仍有效（票据行随备份恢复）；需要时吊销会话并等待 TTL，或用 `yaji-admin cleanup` 清理过期票据。
- `verify-storage` 抽样受 `--limit/--object-limit` 限制；GA 验收可调大并记录覆盖范围。
