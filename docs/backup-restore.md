# 雅集 · 备份与恢复

**状态：** 2026-11-30 首版实现并在隔离恢复实例上演练。首版允许**短暂停写**以取得 PostgreSQL 与 RustFS 的一致备份；不承诺跨存储事务或零停机。

## 1. 备份内容与边界

| 内容 | 方式 | 说明 |
|---|---|---|
| PostgreSQL | `pg_dump -Fc` | 账号哈希、作品、版本、审批、审计、会话等 |
| RustFS 对象 | 停止 rustfs 后对数据卷做 `tar.gz` | 原始包、逐文件预览对象 |
| 元数据 | `metadata.json` | 版本、镜像 ID、两项 SHA-256、停写说明 |
| 配置/密钥 | **不在备份中** | `YAJI_SESSION_SECRET`、数据库/对象密码、LDAP 服务账号、CA 私钥、管理员密码由运维独立保管 |

备份目录含私有数据，脚本拒绝写入 Git 工作区；默认权限 700/600。不要把备份、真实密钥、目录密码放进 Git 或普通发行包。

## 2. 备份

```sh
bash scripts/backup.sh --env yaji.env --out /srv/yaji-backup/2026-11-30
# 或 make backup ENV=yaji.env OUT=/srv/yaji-backup/2026-11-30
```

流程：

1. `docker compose stop app frontend`（停写；等待收尾）；
2. `pg_dump -U yaji -Fc -d yaji` 导出数据库；
3. `docker compose stop rustfs`；对 `${project}_yaji-rustfs` 卷做文件级 tar；
4. 重启 rustfs、app、frontend，等待前端健康；
5. 计算 `postgres.dump` 与 `rustfs-data.tar.gz` 的 SHA-256，写入 `metadata.json` 与 `README.txt`。

脚本失败时也会尝试重启服务。备份窗口内新写入会失败，恢复服务后客户端需重试；首版接受这一短暂停写。

## 3. 恢复

恢复到**空实例**（独立数据库、RustFS 卷与 compose 项目）：

```sh
bash scripts/restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-11-30 --project yaji-restore
# 或 make restore ENV=yaji-restore.env BACKUP=... PROJECT=yaji-restore
```

恢复脚本会：

1. 重新计算并核对 `metadata.json` 中的两项摘要，不匹配即拒绝；
2. 若目标项目已有 `*_yaji-postgres` / `*_yaji-rustfs` 卷则拒绝（只允许空实例），并要求项目名不是 `yaji`；
3. 启动空 PostgreSQL，`pg_restore --clean --if-exists --no-owner --no-acl`；
4. 创建 RustFS 卷并解包对象快照；
5. 启动 rustfs/app/frontend，等待健康。

恢复后必须核对（脚本不代替验收）：

- 原作品与固定版本 ID 仍可查；
- 原件 SHA-256 与备份前一致（下载票据实际取字节计算）；
- 私有作品匿名访问仍 404；
- 在独立预览域用浏览器运行同一固定版本；
- 恢复实例不可达公网与源 Gitea；Gitea 导入失败且不降级 HTTP。

本轮演练结果（独立 DB/对象卷、断公网、源 Gitea 不启动）：见 [内网首版验收记录](intranet-release-acceptance.md)。

## 4. 密钥与配置的独立保管

备份不包含也无法恢复以下内容，必须由运维在恢复时重新注入：

- `YAJI_DB_PASSWORD`、`YAJI_S3_ACCESS_KEY`、`YAJI_S3_SECRET_KEY`；
- `YAJI_SESSION_SECRET`（更换会让旧会话/OAuth state 失效）；
- LDAP 服务账号 DN/密码、Git 服务账号（如导入需要）；
- 内网 CA 私钥与反向代理 TLS 证书私钥；
- 首次管理员密码（仅初始化时使用，不进入备份/发行包）。

建议：配置与密钥放入组织秘密管理/加密介质，备份目录与应用配置分开授权；定期做一次恢复到空实例的演练并记录校验值。

## 5. 限制

- 文件级卷快照与 Docker 卷绑定；迁移到非 Docker 存储需改用对象存储级复制并重新验收。
- 不保证与外部 Gitea 源、LDAP 目录的状态一致性；恢复后它们仍是外部依赖。
- 不包含源 Gitea 仓库历史（首版导入只保存固定子目录快照）。
- 恢复后旧下载/预览票据可能仍有效，直到过期或源数据状态变化；需要时由运维吊销会话（账号禁用/重新登录）并等待票据 TTL。
