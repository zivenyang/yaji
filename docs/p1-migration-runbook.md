# 雅集 P1 迁移与回滚 Runbook

**适用：** 0007 → P1（0008 + 0009）的本地/内网原型实例。**原则：** 原型阶段允许破坏性迁移，不双写、不兼容旧客户端；生产化前需重新评审。**依据：** [publish-model-redesign.md](publish-model-redesign.md) §7、[publish-model-p1-plan.md](publish-model-p1-plan.md) §5、`backend/internal/migrate` 与 `backend/cmd/yaji-backfill-p1`。

## 0. 变更摘要

| 迁移 | 内容 |
|---|---|
| `0008_p1_publish_model.sql` | `works`/`work_versions` P1 新列（治理/归档/包名/类型/法务/默认与最新指针/扫描/dist 摘要）、删 `recommended_version_id` 与旧包字段、`bookmarks` 去 `version_id`、新表 `blobs`/`upload_parts`/`work_slug_aliases`/`work_moderation_actions`/`work_appeals`/`analytics_events`/`analytics_seen`、uploads 分片列、索引与约束；SQL 内可安全完成的回填（prerelease/issues_visibility/首跑旧审批清理） |
| `0009_p1_schema_tighten.sql` | `works.slug NOT NULL`（无空 slug 时）、slug 格式、治理时间戳一致性、default/latest 指针一致性、dist 四字段同进同退 CHECK；幂等 |
| `cmd/yaji-backfill-p1` | slug 拼音回填 + 去重/锁定时间、kind/docSubtype、default/latest 指针、旧对象→确定性 tarball/manifest/blobs 迁移与旧前缀删除；支持 `-dry-run`、`-skip-storage`、`-limit`、`-report` |

**关键语义：** slug 由标题离线拼音生成，同 owner 冲突追加 `-2/-3…`；已有发布版本的作品 `slug_locked_at=首次发布时间`，之后改 slug 返回 409；`default_version_id`=最高正式版，`latest_version_id`=最高已发布版（可预发布）；旧 `versions/<verId>/...` 对象在成功迁移后删除，不保留双读。

## 1. 迁移前

1. **停止写入**：停止 `yajid`（或容器栈 `make docker-down` 保留卷）；不要再让旧 Web/旧 MCP 客户端写入。
2. **备份**（必须）：
   ```bash
   make backup ENV=.env OUT=./backups/p1-pre
   ```
   或按 [backup-restore.md](backup-restore.md) 对 PostgreSQL + RustFS 做一致性备份。记录当前镜像/提交号。
3. **确认环境**：`make up` 后 PostgreSQL/RustFS 健康；`.env` 含 `YAJI_DATABASE_URL`/S3/`YAJI_SESSION_SECRET`。
4. **预检数据**（开发/内网样例）：
   ```sql
   select count(*) from works;
   select count(*) from work_versions where status='published';
   select count(*) from bookmarks;
   select count(*) from approvals where status='pending';
   ```

## 2. 迁移（存量实例）

```bash
# 1) 空跑：回填阶段在事务内执行并回滚（不写 slug/指针/dist、不写/删对象）。
#    注意：命令会先执行 db.Migrate（0008/0009 schema 迁移会实际落库），
#    这是迁移而非回填；若只想看回填计划，请先在备份副本上演练。
make p1-backfill

# 2) 确认计划（slug 数、指针、待迁移版本/对象、失败项）后执行
make p1-backfill APPLY=1
# 等价：cd backend && go run ./cmd/yaji-backfill-p1 -dry-run=false
```

命令内部顺序：`db.Migrate`（0008→0009）→ prerelease/kind/docSubtype 回填 → slug（含去重与锁定）→ 旧对象迁移到 blobs（校验 sha256/size）→ default/latest 指针 → 收紧 `slug NOT NULL`。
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

-- 旧字段/旧对象
select column_name from information_schema.columns where table_name='works' and column_name='recommended_version_id';
select count(*) from work_versions where package_sha256 is not null; -- 列应不存在
```

对象存储侧：旧 `versions/<verId>/...` 前缀应为 0；新对象分布 `blobs/sha256/<aa>/<bb>/<sha256>` 与 `manifests/sha256/...`；`blobs.ref_count` 与实际引用一致。

**P1 存储回收限制（已知）：** `blobs.ref_count` 在 P1 只在发布/写版本时递增；删除作品时的引用释放与 GC 按 P1 收口任务实现后，无引用对象可由 `cmd/yaji-migrate-storage` 的 GC 清理。事务回滚后已写入 S3、但未登记 `blobs` 的孤儿对象不在 GC 视野内（P1 不做桶级扫描，留 P2）；这些对象不影响对外分发。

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
make migrate        # 0001→0009
make seed           # 16 个 P1 样例；seed 自带 slug/dist/协议/治理样例
make build-web && make run
```
`0009` 在空库直接把 `slug` 置 `NOT NULL`，因此任何后续写入必须带 slug（seed 已覆盖）。

## 5. 回滚

- 原型阶段**不保留旧代码/旧字段双轨**：回滚 = 恢复迁移前备份（PostgreSQL + RustFS）+ 回到旧镜像/提交。迁移后写入的数据（新版本、治理、收藏关系）在旧 schema 下不可用。
- 失败在迁移/回填事务内：修正后重跑即可，无需恢复。
- 已执行 0008/0009 后**不要**手工把旧列加回；若必须回退到旧客户端，按备份整体恢复。
- 统计：P1 只有原始事件/累计计数，无日聚合；恢复备份即可，不需要额外重建。

## 6. 已知风险

| 风险 | 处理 |
|---|---|
| 拼音多音字取默认读音（重庆→zhong-qing/银行→yin-xing） | 作者首次发布前可改 slug；不静默改名；迁移生成清单留档 |
| 存量 slug 冲突 | 回填自动 `-2/-3/短哈希`；记录清单；首次发布后锁定 |
| 旧 pending 首次公开审批 | 0008 首跑删除；manual 模式重新审批；默认直接公开 |
| 收藏旧版本语义 | `bookmarks.version_id` 删除；收藏变为作品级，不再提示版本撤回 |
| 旧客户端/旧下载 | 不兼容：`recommendedVersionId` 等返回 `400 field_removed`；下载改为确定性 tarball |
| 归档语义变化 | 新语义从本批生效；若存量有归档数据，先转私有或通知 owner（P1 开发库可重建） |
| 回填耗时长/大对象 | 使用 `-limit` 分批；每批幂等；失败不删除旧对象 |
| 统计口径 | 不回填历史，页面标注统计起点 |
