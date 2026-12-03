# 雅集 · 数据生命周期与清理

**状态：** P4 GA 初稿（2026-12-02）。所有清理命令默认 **dry-run**，只有显式 `-execute` 才删除；清理失败不得影响主业务。

## 1. 数据分类与保留边界

| 数据 | 位置 | 默认保留 | 清理方式 | 说明 |
|---|---|---|---|---|
| 内容寻址对象（dist/manifest/文件） | RustFS `blobs/sha256/`、`manifests/sha256/` + `blobs` 表 | 跟随版本引用；引用归零后 24h 宽限 | `yaji-gc-blobs -mode gc` | 只删无引用对象；对象删除失败保留 `blobs` 行重试（R-11） |
| 孤儿对象（S3 有对象、`blobs` 缺行） | RustFS | 超过 24h 宽限才可删 | `yaji-gc-blobs -mode orphans -execute` | R-03：**仍被版本/manifest 引用的对象永不自动删除**，只报告，必须人工修复/对账 |
| 上传临时对象（`tmp/uploads/<uploadId>/`） | RustFS + `uploads`/`upload_parts` | 上传会话 `expires_at` + 24h | 应用入口机会式回收；`yaji-admin cleanup -execute` | 未消费的过期上传才回收；已消费（used）由 API 提交后回收 |
| 下载/预览票据 | `download_tickets` / `preview_tickets` | 过期后 +24h | `yaji-admin cleanup -execute` | 未过期票据不删；授权校验仍走 `token_hash` |
| 原始统计事件 | `analytics_events` / `analytics_seen` | **30 天** | `yaji-analytics -mode cleanup` | 只删已聚合且早于成功聚合水位的 raw；先标记 `raw_retained=false` |
| 统计日聚合 | `work_stats_daily` / `work_version_stats_daily` / referrers | **24 个月** | `yaji-analytics -mode cleanup` | 删除前并入 `work_stats_baseline`，Lifetime 计数不缩水 |
| 站内通知 | `notifications` | 180 天（可配） | `yaji-admin cleanup -execute` | 默认只清 **已读** 通知；未读需显式 `-notifications-include-unread` |
| 审计 | `audit` | **默认永久**；显式启用时最短 365 天 | `yaji-admin cleanup -execute -audit-retention-days=365` | 默认不删；`operations` 永不清理；合规/法务保留优先 |
| Issues/评论/举报 | `issues`/`issue_comments`/`reports` | 软删除保留（审计） | 无自动物理清理 | 软删除只改 `deleted_at`；举报内部理由仅管理员可见 |
| 治理/申诉/审计记录 | `work_moderation_actions`/`work_appeals`/`audit` | 长期保留 | 不自动清理 | 下架/恢复/隔离/申诉证据保留 |
| 迁移状态 | `schema_migrations` | 永久 | 不清理 | 只追加，禁止改写已应用迁移 |

## 2. 命令与安全语义

> **复评修正（2026-12-02）：** 统计清理的 `recorded_at` 水位在 `lastAggregateStart` 基础上额外保留 **5 分钟安全窗口**，避免“事务开始早于聚合快照、提交晚于快照”的事件被误删；`yaji-analytics -mode cleanup -dry-run` 失败不写 job 错误状态。清理宁可多留 raw，不能丢未聚合事件。

### 2.1 blobs GC / 对账 / 孤儿扫描（`yaji-gc-blobs`）

```sh
# 全部为 dry-run；确认候选后加 -execute
go run ./cmd/yaji-gc-blobs -mode gc -older-than 24h -limit 200
go run ./cmd/yaji-gc-blobs -mode reconcile                 # ref_count 与版本引用对账
go run ./cmd/yaji-gc-blobs -mode orphans                   # 孤儿/缺失/漂移总览
go run ./cmd/yaji-gc-blobs -mode orphans -execute -limit 200
```

- 三类模式共用 GC advisory lock，同一时间只允许一个任务；`-execute` 且 `-older-than < 1h` 需要 `-force`。
- `-mode gc`：`ref_count<=0` 且超宽限的对象；持摘要锁复核引用后删除；删除失败保留行重试。
- `-mode reconcile`：按 `work_versions` 的 dist/manifest/files 出现次数重算 `ref_count`；被引用但 `blobs` 缺行 → `Missing` 并非零退出。
- `-mode orphans` 的 R-03 边界（**数据安全红线**）：
  1. 对象存在、`blobs` 缺行、**版本引用次数 > 0** → 只报告 `SKIP_REFERENCED`，`Deletable=false`，`-execute` 也不删；
  2. 删除循环前/内两次检查 `blobs.ref_count` 与 `work_versions` 实际引用；任何引用 > 0 立即跳过；
  3. `blobs` 有行但对象缺失 → `MISSING_OBJECT` 只报告（可能恢复不完整，用备份/迁移修复，本命令不删 DB 行、不自动补行）；
  4. 版本 manifest 缺 `blobs` 行/对象 → `MISSING_MANIFEST_ROW`/`MISSING_MANIFEST_OBJECT`；
  5. 对象列举被 `-list-limit` 截断时不做“对象缺失”判定，避免误报；
  6. 不符合内容寻址布局的 key → `UNEXPECTED_KEY`，不删除，人工确认；
  7. 发现完整性缺口时命令非零退出，不把“有孤儿”当静默成功。
- 退出码：0=按策略完成；1=执行/完整性失败；2=用法错误。

### 2.1.1 P1-05 整改：dry-run 零写、真实归零时间、异常暂停

- **dry-run 绝不建桶**：`yaji-gc-blobs` 所有模式都不调用 `EnsureBucket/CreateBucket`；
  `orphans` dry-run 在桶不存在时如实失败（连续两次运行仍失败、桶仍不存在，可作零写负控）。
- **真实归零时间**：`Blobs.Release` 在 `ref_count` 从 1 降到 0 时把 `blobs.created_at`
  更新为释放时刻；GC 宽限期从“最后一次被引用结束”起算，而不是对象创建时刻。
  因此长期存在、刚被删除/撤回的 blob 不会在下一次 GC 立即被删。
- **execute 前置对账**：GC 执行前比较 `blobs.ref_count` 与 `work_versions` 实际引用次数；
  存在漂移/缺行时在删除任何对象前返回 `ErrGCUnsafe` 并暂停（提示先 `-mode reconcile` + 人工核对）。
- **锁内双复核**：一次持有全部候选摘要锁，在同一锁窗口内复核 `ref_count`、真实版本引用
  （dist/manifest/files）与归零时间；全部通过后才开始删除；对象删除失败保留 blobs 行重试。
- **orphans execute 同样暂停**：存在 `RefCountDrift`/`RefCountMissing` 时不做任何对象删除；
  仍被版本引用的孤儿只报告 `SKIP_REFERENCED`，永不自动删。
- 负控证据见 `docs/verification/p4/remediation-data-*/gc/`：
  漂移时 execute 非零退出且对象经授权 GET 仍存在；缺桶 dry-run 连续两次非零且桶未创建；
  API 删除作品后 1h 宽限内 GC 不列为候选、1s 后才列为候选。

### 2.2 保留清理（`yaji-admin cleanup`）

```sh
# dry-run：只统计候选，不写库、不写 job 状态、不删对象
go run ./cmd/yaji-admin cleanup

# 执行：每类最多 limit（默认 200）条，重复执行分批推进
go run ./cmd/yaji-admin cleanup -execute -limit 200 \
  -notifications-retention-days 180 -ticket-grace 24h -upload-grace 24h

# 审计清理必须显式且 >=365 天（默认 0=不清理）
go run ./cmd/yaji-admin cleanup -execute -audit-retention-days 365
```

- 每类使用独立短事务；前一类失败不回滚其他类。失败只写 `retention_job_state.status='error'` 并返回非零，不影响 HTTP/MCP 主业务。
- 通知默认只删“已读 + 超过保留期”；审计默认不删，启用时硬下限 365 天；`operations` 表不清理。
- 过期上传先删对象再删行；对象删除失败的会话保留行待下次重试（不会出现“行删了对象还在”或反向不可恢复）。
- job 状态：`retention_job_state(job=notifications|audit|tickets|uploads)`，字段含 `status/last_run_at/last_success_at/last_error/detail`；只读接口 `stats.LoadRetentionJobStates`（healthz 可由 backend-platform 接入）。

### 2.3 统计保留（`yaji-analytics`）

```sh
go run ./cmd/yaji-analytics -mode cleanup -dry-run
go run ./cmd/yaji-analytics -mode cleanup
```

P1 旧命令 `yaji-analytics-cleanup` 在 P3 schema 上已拒绝运行；生产统一使用 `yaji-analytics -mode cleanup`（先 dry-run）。

## 3. 调度建议（单实例）

| 任务 | 建议频率 | 命令 |
|---|---|---|
| blobs GC dry-run 观察 | 每周 | `yaji-gc-blobs -mode gc` |
| blobs GC 执行 | 引用归零 24h 后（每周/按容量） | `-execute -older-than 24h -limit 200` |
| 引用对账 | 每周 + 备份/恢复后 | `-mode reconcile`（先 dry-run） |
| 孤儿/完整性扫描 | 每月 + 存储异常后 | `-mode orphans`（默认 dry-run；先人工处理 Missing） |
| 通知/票据/上传保留清理 | 每天 | `yaji-admin cleanup -execute` |
| 审计保留清理 | 按合规策略，显式启用 | `-audit-retention-days 365` |
| 统计聚合/24 个月清理 | 应用内 worker（默认 5m/24h） | 无需手工；演练用 `yaji-analytics` |

所有清理执行前先备份（`scripts/backup.sh`）；清理与迁移/恢复不得共用同一窗口。

## 4. 失败处置

1. **对象删除失败**：命令非零退出，`blobs`/`uploads` 行保留；检查 S3 权限/网络后重跑（幂等）。
2. **发现 MISSING_OBJECT/MISSING_MANIFEST**：立即停止 GC/清理执行；从最近备份恢复缺失对象或重新迁移；修复后用 `-mode reconcile` 对账，禁止直接补行掩盖。
3. **job 状态 error**：查看 `retention_job_state.last_error`/`detail`；修复后重跑；状态更新失败本身只影响可观测性，不阻塞下轮。
4. **锁被占用（Skipped）**：说明另一实例在跑同一作业；等待下轮，不要 kill 进程或手工删锁。

## 5. 验证证据

- 迁移/0016/EXPLAIN：`docs/verification/p4/data-ops-live2/migration/`（71/71 PASS）。
- 保留清理与孤儿安全边界集成测试：`docs/verification/p4/data-ops-live2/integration/`。
- P1-05 整改负控：`docs/verification/p4/remediation-data-*/gc/`（dry-run 零写/漂移暂停/真实归零时间/RustFS 隔离）。
- 全量对象清单：`docs/verification/p4/remediation-data-*/verify-storage/`（全量版本/无清单/预算耗尽/缺 manifest）。
- 关键测试：`TestRetentionCleanup`（dry-run 零写/execute 精确删除/未读保护/审计默认关闭/job 状态/幂等）、`TestScanOrphansNeverDeletesReferencedObjects`（引用对象永不删除）。

## 6. 远程 MCP 候选上传生命周期（0017）

- `uploads` 保留会话与消费回执：`transfer_mode` 显式区分 legacy/put_grant；`completion_id` 是一次 complete 赢得的有期限代次；`consumed_version_id/consume_operation_id/consumed_at` 与版本同事务提交；`state_expires_at` 是回执行保留期限。
- `upload_slots` 是新模式已验收字节槽位（part_no=0 表示整包）；同一槽位只接受同摘要重试；complete 冻结后不再接受槽位写入。
- `upload_grants` 只存 PUT 凭据 SHA-256，绑定实例、上传、方法、槽位、精确大小/SHA、签发 access token、客户端/授权族/MCP 资源与短有效期；同一目标最多一个当前授权。
- `upload_orphan_objects` 记录不可复用暂存 key 的删除责任：先登记再写对象，删除成功才销账；失败保留并可复扫。
- 运维清退：`yaji-admin cleanup-uploads`（默认 dry-run；`-execute` 才连对象存储并删除；`-limit`、`-upload-grace`、`-json`）。请求内机会式回收与运维清退共用“先删对象、后收行、失败可重试”的顺序；`yaji-admin cleanup` 的上传类别也会删除新槽位对象。
- 不把上传暂存对象放进 `blobs` 正式分发前缀；不靠 TTL 批删整个目录；不清退仍被完成代次/消费回执引用的对象。
- `notification_outbox`：Issue resolve 等与业务终态同事务登记通知；后台 dispatcher 幂等投递（复用 `notifications` 的 `(user_id,dedupe_key)` 唯一索引），失败按指数退避重试；`yaji-admin cleanup` 的通知类别会清理超过保留期的已投递台账，不删除未投递/失败记录。
