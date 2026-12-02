# 雅集 · 升级与回滚

**状态：** P4 GA 初稿（2026-12-02）。迁移 head = **0016_p4_retention**；0001–0015 已冻结，只能新增更大版本号迁移。

## 1. 兼容性与迁移基线

- 迁移只追加：`backend/migrations/0001–0015` 不得改写/重命名；P4 新增从 **0016** 起。
- `schema_migrations` 记录 `version/name/checksum`；已应用文件被改动时迁移器拒绝继续（防止静默重写历史）。
- 迁移器使用固定 key 的 PostgreSQL advisory lock，多实例不会并发迁移；总超时默认 5 分钟，可用 `-timeout` 或 `YAJI_MIGRATION_TIMEOUT`（`time.ParseDuration`）覆盖。
- **前滚与旧镜像边界：** P4 迁移器会拒绝“数据库已应用版本高于二进制、且二进制没有对应文件”的降级场景（防止用新库跑旧代码写 schema）。**pre-P4 legacy 二进制没有这个守卫**：由于 0016 只有新增表/索引，P3 旧二进制可启动并忽略 0016（本批实测回滚 smoke PASS），但它不会应用新迁移、不能执行 P4 清理/校验命令；回滚后必须跑 smoke 验证，不得让旧二进制承担新 schema 写入。

## 2. 升级前检查（全部只读）

```sh
# 1) 迁移状态（读取 app 容器内二进制）
docker compose -p <project> --env-file <env> -f <compose> \
  run --rm --no-deps --entrypoint /app/yaji-admin app migrate-status -json

# 2) 只读迁移计划：已应用/待应用/文件 SHA-256/预计语句数；不会迁移、不会建表
docker compose -p <project> --env-file <env> -f <compose> \
  run --rm --no-deps --entrypoint /app/yaji-admin app migrate-plan -json

# 3) 升级预检（有待应用/历史异常时退出码 3）
docker compose ... run --rm --no-deps --entrypoint /app/yaji-admin app migrate-status -require-current

# 4) 备份（短停写；写窗口见 docs/backup-restore.md）
bash scripts/backup.sh --env <env> --out <backup-dir> --project <project>
```

退出码：`migrate-status`/`migrate-plan` 0=查询成功、1=查询失败；`migrate-status -require-current` 额外返回 3=不是最新/历史异常。

记录：当前 head、待应用清单、`postgres.dump`/`rustfs-data.tar.gz` SHA-256、app/frontend 镜像 digest、对象/表计数（metadata v2）。

## 3. 升级步骤（单实例）

1. 完成第 2 节检查与备份；确认备份目录不在 Git 工作区、权限 600/700。
2. 停止写入：`docker compose stop app frontend`（或维护窗口内停止整个栈）。
3. 部署新版本镜像（发行包 `install.sh`/`upgrade.sh` 或 `docker compose up -d --pull never --no-build`）；保持数据库/RustFS 卷不变。
4. 启动 `app`：`yajid` 启动时由迁移器在 advisory lock + 超时下按版本顺序执行待应用迁移；每个文件一个事务。
5. 等待健康：`/healthz` 200、frontend healthy；执行 `migrate-status -require-current` 确认 `pending=0/upToDate=true/checksum 无异常`。
6. 跑 smoke 与关键链路：`make smoke` / `scripts/docker-smoke.sh` / `scripts/p3-e2e.sh`（按发布门禁）。
7. 记录迁移日志、head、耗时与验证证据路径。

### 失败语义（重要）

- **按文件事务**：第 N 个文件失败时，该文件所有 DDL/DML 整体回滚，`schema_migrations` 不写第 N 版；0001–N-1 保持已应用。
- 数据库可重试：修复失败原因（冲突对象/约束/权限/磁盘）后重跑迁移，会从失败文件继续，**不需要重建数据库**。
- 迁移器在失败时非零退出并打印文件名与“修复后重试”；advisory lock 在退出/超时后释放（使用独立短超时解锁）。
- 迁移超时/锁等待超时按失败处理；先确认没有其他实例在迁移，再重试。
- 没有 down migration；回滚依赖“备份恢复 + 回退镜像”（见第 4 节）。

## 4. 回滚

### 4.1 应用回滚（未迁移成功/仅应用层问题）

1. `docker compose stop app frontend`；保留数据卷现场，先做一次失败现场备份（`backup.sh`）。
2. 部署上一发行包镜像（P4 已带 head/unknown 守卫，会拒绝不兼容降级；pre-P4 镜像没有该守卫，只能用于“只增迁移”紧急回滚，且必须 smoke 验证）。
3. 若数据库已成功前滚且旧镜像无法安全启动，不要手工 drop schema；转 4.2 恢复到新实例，或前滚到修复版本。

### 4.2 备份恢复回滚（数据库/schema 问题）

```sh
# 恢复到全新 compose 项目（不得复用 yaji 项目或已有卷）
bash scripts/restore.sh --env <restore.env> --backup <backup-dir> --project yaji-restore-<ts> \
  --owner-cookie-file <file>
# restore.sh 会先做隔离预检（实际卷/PGDATA/空库），再 --single-transaction 导入（无 --clean），
# 最后自动调用 verify-restore.sh（fail-closed：FAIL=1、INCOMPLETE=3，均不算通过）
```

恢复后：
- 确认 `migrate-status` 的 `appliedHead` == 备份 metadata `migrationHead.version`；
- 确认 verify 的全量对象清单无 `missing*/refCountDrift/noArtifacts/budgetExhausted`；
  历史缺口必须按 §3.1 离线比对后受控修复，不得当 PASS；
- 跑 smoke/关键链路；
- 切换反向代理/入口到恢复实例，旧实例保留只读现场，确认无问题后再清理（清理前再次备份）。
- 密钥不在备份中：恢复时由运维重新注入（session secret 更换会使旧会话失效）；
  私有作品授权路径需要 owner cookie（恢复实例可用备份内会话，前提是 session secret 未更换）。

### 4.3 迁移失败但需要回滚到旧版本

1. 停止应用写入，保留失败现场（不要手工改 `schema_migrations`）。
2. 用升级前备份恢复到新项目（4.2）。
3. 旧镜像 + 恢复库启动；核对 head 与旧版本一致。
4. 如失败文件已部分执行但事务已回滚，原库仍可重试前滚；由发布负责人决定“重试前滚”或“恢复回滚”。

## 5. 迁移演练（可复跑证据）

```sh
bash scripts/migration-drill.sh --dry-run   # 自检（不连库）
bash scripts/migration-drill.sh             # 一次性隔离 PG：空库/P2P3 存量/dry-run 零写/失败回滚/幂等/EXPLAIN
bash scripts/migration-drill.sh --restore-guards  # 离线恢复隔离预检负控：bind/external/name/target/已有卷全部写入前拒绝
```

覆盖场景：空库 0001→head；0001→0015 + P2/P3 fixture → head；`migrate-plan` 零写；预置冲突对象使 0016 失败→`schema_migrations` 不前进→修复后重试成功；迁移器重跑/0016 SQL 复跑幂等；0016 索引 EXPLAIN。

最近证据：
- 迁移：`docs/verification/p4/data-ops-live2/migration/result.txt`（PASS=71 FAIL=0 SKIP=0 BLOCKED=0，exit 0）。
- 恢复隔离/恢复范围：`docs/verification/p4/remediation-data-*/restore/` 与 `verify-storage/`
  （正常恢复自动核对 exit 0；bind/external/name/target/已有卷/损坏 dump/degraded/缺 cookie 负控均非零；
  损坏 dump 单事务回滚后目标库仍为空、源备份 SHA 不变）。

## 6. 已知限制

- 单实例、短暂停写；不做零停机双写/expand-contract。
- 迁移超时是“总超时”，大库需按实际评估调大 `-timeout`；超时后按失败重试。
- 不提供自动 down migration；不可用旧镜像直接跑新 schema。
- 备份恢复为目标空实例；不支持就地覆盖恢复（脚本会拒绝已有卷/同名项目）。
