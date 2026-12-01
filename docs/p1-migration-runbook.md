# 雅集 P1 迁移与回滚 Runbook

**适用：** 0007 → P1（0008 + 0009 + 0010 + 0011）的本地/内网原型实例。**原则：** 原型阶段允许破坏性迁移，不双写、不兼容旧客户端；生产化前需重新评审。**依据：** [publish-model-redesign.md](publish-model-redesign.md) §7、[publish-model-p1-plan.md](publish-model-p1-plan.md) §5、`backend/internal/migrate` 与 `backend/cmd/yaji-backfill-p1`。

## 0. LEGACY 边界（2026-12-01 架构收敛）

本文档与相关 CLI 只服务 **pre-P1 旧实例的一次性离线升级**，不属于 P1 正常运行链路：

- `cmd/yaji-migrate-storage`、`registry.MigrateLegacyVersion`、`cmd/yaji-backfill-p1`（含 `-cleanup-only`）均标记为 **LEGACY 一次性工具**，只在维护窗口由运维显式执行；**不进入** `yajid` 启动、`make up/seed/run/verify` 或任何自动迁移。
- P1 运行时**不读取**旧布局 `versions/<verId>/...`，也没有回退/双读：分发字节只来自 `blobs/sha256/...` 与 `manifests/sha256/...`。旧布局只允许离线工具读取、迁移、清理。
- 升级完成后，旧布局对象应为 0、所有版本 `p1_legacy_migration_state.status=done` 且 `legacy_keys_remaining=0`；否则不得启动新后端（见 §3 验证）。
- 迁移 0012 会删除旧 `feedback.kind='quality'` 数据与 quality 专用列；`kind='report'` 举报兜底保留。详见 `docs/legacy/schema-removed.md`。

## 0. 变更摘要

| 迁移 | 内容 |
|---|---|
| `0008_p1_publish_model.sql` | `works`/`work_versions` P1 新列（治理/归档/包名/类型/法务/默认与最新指针/扫描/dist 摘要）、删 `recommended_version_id` 与旧包字段、`bookmarks` 去 `version_id`、新表 `blobs`/`upload_parts`/`work_slug_aliases`/`work_moderation_actions`/`work_appeals`/`analytics_events`/`analytics_seen`、uploads 分片列、索引与约束；SQL 内可安全完成的回填（prerelease/issues_visibility/首跑旧审批清理） |
| `0009_p1_schema_tighten.sql` | `works.slug NOT NULL`（无空 slug 时）、slug 格式、治理时间戳一致性、default/latest 指针一致性、dist 四字段同进同退 CHECK；幂等 |
| `0011_p1_legacy_migration_state.sql` | R-03：旧对象迁移状态机 `p1_legacy_migration_state`（pending/verified/cleanup_pending/done/failed、剩余 key、游标）+ `p1_migration_progress` 批次游标；完成判定必须状态 done + 回读字节校验 + 旧 key 实际为 0 |
| `0010_p1_legacy_archived_privatize.sql` | P0-03：0008 前存量归档作品（`kind_source='legacy'` 且 `archived_at` 非空）转 `private` 并撤销下载/预览票据，转换清单写 `p1_legacy_archived_privatized`；P1-09：`work_slug_tombstones`（删除后 90 天不可复用）；P1-02：发布期 manifest 重建触发器（仅 `ready→published` 且 tarball 不变时允许 `manifest_sha256` 变化）；幂等 |
| `cmd/yaji-backfill-p1`（LEGACY 一次性） | slug 拼音回填 + 去重/锁定时间、kind/docSubtype、default/latest 指针、旧对象→确定性 tarball/manifest/blobs 迁移、回读校验、旧前缀实际删除计数；支持 `-dry-run`、`-skip-storage`（不连 S3）、`-limit`、`-allow-partial`、`-cleanup-only`、`-report`；报告 `remaining/migrated/verified/deleted/failed`；`-cleanup-only` 对残留旧对象失败非零并可重试 |
| `cmd/yaji-gc-blobs`（GC/对账，运维显式执行） | P1-08 可执行 GC/对账：默认 dry-run；`-execute` 持 advisory lock + 行锁清理 `ref_count<=0` 超期对象；`-mode reconcile` 按版本引用重算 `ref_count` |

**关键语义：** slug 由标题离线拼音生成，同 owner 冲突追加 `-2/-3…`；已有发布版本的作品 `slug_locked_at=首次发布时间`，之后改 slug 返回 409；`default_version_id`=最高正式版，`latest_version_id`=最高已发布版（可预发布）；旧 `versions/<verId>/...` 对象在成功迁移后删除，不保留双读；P1 运行时不读取旧布局（仅 LEGACY 工具在升级窗口读取）。

## 1. 迁移前

1. **停止写入（只停应用，不停 PostgreSQL/RustFS）**：停止 `yajid` 与预览进程（容器栈执行 `docker compose stop app frontend`，不要 `down`/停 `postgres`/`rustfs`）；确认旧 Web/MCP/上传/Publish 均无写入。数据库与对象存储保持运行，备份脚本会自行短暂停写并在快照 RustFS 时短暂停 rustfs。
2. **备份**（必须，默认路径在仓库外）：
   ```bash
   make backup ENV=.env            # OUT 默认 ~/yaji-backups/<UTC>；脚本拒绝写 Git 工作区
   # 需要指定目录：make backup ENV=.env OUT=/srv/yaji-backup/p1-pre
   ```
   或按 [backup-restore.md](backup-restore.md) 对 PostgreSQL + RustFS 做一致性备份。记录当前镜像/提交号。恢复侧 `restore.sh` 会在首次破坏性操作前渲染 compose 并核对 postgres/rustfs 实际挂载卷，拒绝旧实例卷/external 卷/已存在容器。
3. **确认环境**：`make up` 后 PostgreSQL/RustFS 健康；`.env` 含 `YAJI_DATABASE_URL`/S3/`YAJI_SESSION_SECRET`。
4. **预检数据**（开发/内网样例）：
   ```sql
   select count(*) from works;
   select count(*) from work_versions where status='published';
   select count(*) from bookmarks;
   select count(*) from approvals where status='pending';

   -- P0-03 预检（0008 前执行的旧库，没有 kind_source 列）：
   select count(*) as legacy_archived_public from works where archived_at is not null and visibility='public';
   -- 0008 后/升级前复核：
   select count(*) as legacy_archived_public from works
    where kind_source='legacy' and archived_at is not null and visibility='public';
   ```
   **P0-03 裁决（0010 自动执行，必须人工跟进）**：0008 前存量的「公开归档」在 P1 语义下会被公开只读，导致旧 404 变匿名 200。0010 会把这些作品自动转 `private`（并撤销票据），转换清单写入 `p1_legacy_archived_privatized`。升级后必须导出清单通知 owner 逐个确认；如业务决定保留公开只读，owner 需在升级后手动重新公开（0010 只跑一次，不会再次转私）。

## 2. 迁移（存量实例）

```bash
# 1) 空跑：回填阶段在事务内执行并回滚（不写 slug/指针/dist、不写/删对象）。
#    注意：命令会先执行 db.Migrate（0008/0009/0010 schema 迁移会实际落库），
#    这是迁移而非回填；若只想看回填计划，请先在备份副本上演练。
make p1-backfill

# 2) 确认计划（slug 数、指针、待迁移版本/对象、失败项）后执行
make p1-backfill APPLY=1
# 等价：cd backend && go run ./cmd/yaji-backfill-p1 -dry-run=false
# 版本量大可用分批：make p1-backfill APPLY=1 LIMIT=200（-limit 有剩余时命令非零退出）
# 明确接受分批暂停：make p1-backfill APPLY=1 LIMIT=200 ALLOW_PARTIAL=1
```

命令内部顺序：`db.Migrate`（0008→0012）→ prerelease/kind/docSubtype 回填 → slug（含去重与锁定）→ 旧对象迁移到 blobs（逐个校验 sha256/size → 回读校验 dist/manifest/文件 → 删旧对象并记录实际删除数）→ default/latest 指针 → 收紧 `slug NOT NULL`。
- P1-07 完成判定：报告输出 `remaining`；`-limit` 截断后仍有剩余、或存储失败时命令**非零退出且不收紧 schema**。`-cleanup-only` 不复用 `-allow-partial` 豁免：只要有残留旧 key 或回读/删除失败就非零；重试直到状态 `done`、旧 key=0 才能签发布完成。仅 `-allow-partial` 显式接受暂停（打印 PARTIAL、不收紧 schema，不得签发布完成）；下次重跑从剩余版本继续（幂等）。
- `-skip-storage` 真正不连接对象存储（不 NewS3/EnsureBucket），用于仅元数据阶段；有未迁移版本时报告 `remaining` 且不得签发布完成，存储恢复后必须重跑。
- `0009` 在仍有空 slug 时只发 NOTICE 跳过 `NOT NULL`，由回填命令最后收紧；**不要**手工跳过回填直接启动新后端。回填前不要手工写入 slug（尤其大写/非法格式：`0009` 的 slug 格式 CHECK 会让迁移在回填前失败）；存量行的 slug 列由 `0008` 新增、初始为 NULL，因此正常情况下不会触发该问题。
- dry-run 会先应用 schema 迁移；「零写入」指回填阶段。验证收紧结果：
  ```sql
  select attnotnull from pg_attribute where attrelid='works'::regclass and attname='slug';
  ```
- 存储不可用时先 `-skip-storage`，之后在存储可用时重跑一次回填（幂等），否则 Registry/下载对该版本返回不可用。
- 失败：命令非零退出；数据库迁移在事务内回滚。按输出修复后重跑，不要手工改半状态。

## 3. 迁移后验证

```sql
-- slug 必须齐全且唯一（lower）
select count(*) from works where slug is null or slug='';
select owner_id, lower(slug), count(*) from works group by 1,2 having count(*)>1;

-- 指针必须指向本作品已发布版本；default 不得为预发布
select w.id from works w join work_versions d on d.id=w.default_version_id
 where d.work_id<>w.id or d.status<>'published' or d.prerelease;
select w.id from works w join work_versions l on l.id=w.latest_version_id
 where l.work_id<>w.id or l.status<>'published';

-- dist 四字段同进同退
select count(*) from work_versions
 where (dist_sha256 is null) <> (manifest_sha256 is null)
    or (dist_size is null) <> (dist_sha256 is null);

-- 旧字段：以下查询返回 0 行即通过（存在则列出旧列名；旧列已由 0008 删除）
select table_name, column_name from information_schema.columns
 where (table_name='works' and column_name='recommended_version_id')
    or (table_name='work_versions' and column_name in
        ('package_sha256','package_filename','package_content_type','storage_prefix'))
    or (table_name='bookmarks' and column_name='version_id');

-- P0-03：存量归档转私清单与结果（升级后应全部 private；新归档不受影响）
select count(*) as legacy_archived_privatized from p1_legacy_archived_privatized;
select w.id, w.visibility from works w
  join p1_legacy_archived_privatized p on p.work_id = w.id
 where w.visibility <> 'private';

-- 旧对象：versions/ 前缀应为 0；blobs/manifests 与 DB 引用一致
```

对象存储侧：旧 `versions/<verId>/...` 前缀应为 0；新对象分布 `blobs/sha256/<aa>/<bb>/<sha256>` 与 `manifests/sha256/...`；`blobs.ref_count` 与实际引用一致。

**P1 存储回收（P1-08，已实现）：** 发布/写版本时按「文件出现次数」递增 `ref_count`（同摘要跨版本/同版本重复文件分别计数）；删除作品在同一事务内按出现次数 Release。无引用对象由可执行 GC 清理：
```bash
make p1-gc                      # dry-run：列出 ref_count<=0 且超过 24h 的候选
make p1-gc EXECUTE=1            # 执行：advisory lock + 行锁；对象删除失败保留 blobs 行待重试
make p1-gc-reconcile            # 对账 dry-run：按 work_versions 引用重算 ref_count 差异
make p1-gc-reconcile EXECUTE=1  # 写回对账结果（缺行会非零退出）
```
P1 限制：事务回滚后已写入 S3、但未登记 `blobs` 的孤儿对象不在 GC 视野内（P1 不做桶级扫描，留 P2）；这些对象不影响对外分发。

应用侧：
```bash
make run            # 新后端 + 预览站
curl -s localhost:8088/api/registry/.well-known
curl -s localhost:8088/api/registry/packages/<owner>/<slug>        # packument
curl -s localhost:8088/api/registry/packages/<owner>/<slug>/latest # no_stable_version 或解析
```
再跑 `scripts/p1-e2e.sh`（见 `docs/verification/p1-acceptance.md`）。

## 4. 空库/新环境

```bash
make up
make migrate        # 0001→0010
make seed           # 16 个 P1 样例；seed 自带 slug/dist/协议/治理样例
make build-web && make run
```
`0009` 在空库直接把 `slug` 置 `NOT NULL`，因此任何后续写入必须带 slug（seed 已覆盖）。`0010` 在空库只建表/替换触发器，不转换任何作品。

## 5. 回滚

- 原型阶段**不保留旧代码/旧字段双轨**：回滚 = 恢复迁移前备份（PostgreSQL + RustFS）+ 回到旧镜像/提交。迁移后写入的数据（新版本、治理、收藏关系）在旧 schema 下不可用。
- 失败在迁移/回填事务内：修正后重跑即可，无需恢复。
- 已执行 0008/0009/0010 后**不要**手工把旧列加回；若必须回退到旧客户端，按备份整体恢复。
- 统计：P1 只有原始事件/累计计数，无日聚合；恢复备份即可，不需要额外重建。

## 6. 已知风险

| 风险 | 处理 |
|---|---|
| 拼音多音字取默认读音（重庆→zhong-qing/银行→yin-xing） | 作者首次发布前可改 slug；不静默改名；迁移生成清单留档 |
| 存量 slug 冲突 | 回填自动 `-2/-3/短哈希`；记录清单；首次发布后锁定 |
| 旧 pending 首次公开审批 | 0008 首跑删除；manual 模式重新审批；默认直接公开 |
| 收藏旧版本语义 | `bookmarks.version_id` 删除；收藏变为作品级，不再提示版本撤回 |
| 旧客户端/旧下载 | 不兼容：`recommendedVersionId` 等返回 `400 field_removed`；下载改为确定性 tarball |
| 归档语义变化 | 0010 自动把 0008 前存量公开归档转 `private` 并撤销票据（清单 `p1_legacy_archived_privatized`）；owner 确认后手动重新公开。升级后新归档仍公开只读 |
| 回填耗时长/大对象 | 使用 `-limit` 分批；每批幂等；失败不删除旧对象 |
| 统计口径 | 不回填历史，页面标注统计起点 |
