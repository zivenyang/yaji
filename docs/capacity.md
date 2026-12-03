# 雅集 · 容量与 SQL/索引基线

**状态：** P4 GA 初稿（2026-12-02）。本文只给**单实例容量模型、SQL/索引基线与扩容边界**；最终压测数字由 QA/发布门禁在隔离环境实测后补入（不得用本文估算冒充实测）。

## 1. 单实例模型与上限（设计值）

| 维度 | 当前设计 | 说明 |
|---|---|---|
| 数据库 | 单 PostgreSQL 16 | 无读写分离/分区表；连接池 `MaxConns=12`、`MinConns=1` |
| 对象存储 | 单 RustFS 卷（S3 兼容、私桶） | content-addressed；同字节去重；单对象读取上限 128 MiB |
| 应用 | 单 `yajid` 实例 | 迁移/GC/统计清理用 advisory lock 互斥，多实例同时运行是安全但非 HA |
| 统计 | 原始事件 30 天 + 日聚合 24 个月 | 无 Redis/OLAP/第三方 SDK |
| 后台任务 | analytics worker 默认 5m 聚合 / 24h 清理 | 失败只记日志/状态，不阻塞主业务 |
| 迁移 | 启动时前滚；默认总超时 5m | 大库升级需调 `-timeout` |

**容量边界（需压测确认，不以估算签 GA）：** 单实例建议先以“数千作品 / 数万版本 / 百万级日请求、对象总量按磁盘可用空间”为验收区间；超过后再评估分区、对象存储扩容或读写分离。

## 2. 关键表与增长模型

| 表 | 增长源 | 保留 | 估算口径（示例，非实测） |
|---|---|---|---|
| `works` / `work_versions` | 每次发布 | 永久（版本随作品删除） | 作品数 × 版本数；每版本 files JSON 行内 |
| `blobs` | 唯一内容对象（dist+manifest+文件去重） | 引用归零 + GC | 对象数 ≈ 版本数 × (2 + 去重后文件数) |
| `analytics_events` | 浏览/预览/安装/Fork | 30 天 | 日事件量 × 30；有 (work_id,occurred_at)/(occurred_at)/(recorded_at) 索引 |
| `analytics_seen` | 去重窗口 | 30 天 | 访客×作品×事件类型×窗口；按 bucket_date 清理 |
| `work_stats_daily` | 每作品每天一行 | 24 个月 | 活跃作品数 × 活跃天数；清理前并入 baseline |
| `work_stats_baseline` | 每作品一行 | 永久 | 作品数；清理日聚合时累加 |
| `notifications` | 站内通知 | 180 天（可配，默认只清已读） | 用户数 × 事件；有 (user_id,created_at) + created_at 索引 |
| `audit` | 所有治理/管理/安全动作 | 默认永久 | 操作量；已有 (created_at desc)/(actor)/(action)/(target) 索引 |
| `uploads` / `upload_parts` | 上传会话/分片 | 过期 + 24h 回收 | 并发上传数 × 分片数；行随对象回收删除 |
| `download_tickets` / `preview_tickets` | 每次下载/预览授权 | 过期 + 24h 清理 | 签发速率 × TTL；已加 expires_at 索引 |

## 3. 索引基线（P4 新增，均有实际使用方）

0016 只增索引/状态表，不新增扫描逻辑；索引与现有 SQL 一一对应（EXPLAIN 证据：`docs/verification/p4/data-ops-live2/migration/explain/`）。

| 索引 | 使用方 SQL（生产代码） | 说明 |
|---|---|---|
| `uploads_expiry_idx (expires_at) where status <> 'used'` | `select * from uploads where expires_at < now() and status <> 'used' order by expires_at limit 20` | 上传入口机会式过期回收 |
| `uploads_used_cleanup_idx (used_at) where status='used'` | `select * from uploads where status='used' order by used_at desc nulls last, id desc limit 20` | 已消费上传对象回收 |
| `download_tickets_expiry_idx (expires_at)` | `delete ... where id in (select id ... where expires_at < $1 order by expires_at limit $2)` | 票据保留清理 |
| `preview_tickets_expiry_idx (expires_at)` | 同上 | 票据保留清理 |
| `notifications_created_idx (created_at)` | `delete ... where created_at < $cutoff and read_at is not null order by created_at limit $n` | 通知保留清理；未读默认不清理 |
| `audit_created_idx`（既有 0001） | `delete ... where created_at < $cutoff order by created_at limit $n` | 审计显式保留清理复用，不重复建索引 |

其他关键既有索引：`blobs_unreferenced_idx (created_at) where ref_count=0`（GC 候选）、`analytics_events_recorded_idx/type_occurred_idx`（迟到事件/聚合）、`work_stats_daily_day_idx`、`work_stats_daily_partial_idx (day) where raw_retained=false`、`notifications_user_dedupe_idx`、`work_versions_work_semver_key`、`works_owner_slug_key`。

## 4. 清理批处理与限速

| 命令 | 单批上限 | 复杂度/锁 | 建议 |
|---|---|---|---|
| `yaji-gc-blobs -mode gc` | `-limit 200`（1–1000） | advisory lock + 候选行摘要锁；短事务 | 引用归零 24h 后执行；对象删除失败保留行重试 |
| `yaji-gc-blobs -mode reconcile` | 全量引用统计 | GC advisory lock；只改差异行 | 备份/恢复后或怀疑漂移时 dry-run |
| `yaji-gc-blobs -mode orphans` | 列举 `-list-limit`（默认 5 万/前缀）；删除 `-limit` | GC advisory lock；只删无引用+超宽限对象 | 默认 dry-run；出现 MISSING_* 先人工修复 |
| `yaji-admin cleanup` | 每类 `-limit 200`（1–1000） | 每类短事务 + retention advisory lock | 每天跑；大批量重复执行分批推进 |
| `yaji-analytics -mode cleanup` | 无单批参数（按保留期整批） | 与聚合共用事务级 advisory lock | 只在 worker 聚合成功后运行；dry-run 先看数量 |

**禁止：** 一次 `DELETE` 无 limit 清空大表；在业务高峰执行审计/大规模日聚合清理；手工改 `schema_migrations`/`ref_count` 掩盖异常。

## 5. 查询与索引注意事项

- 清理 SQL 一律 `order by <时间列> limit N`，依赖上述索引；批量删除避免长事务与锁膨胀。
- `blobs` GC 使用 `ref_count<=0 and created_at < cutoff`；`check (ref_count>=0)` 使 `<=0` 等价于 `=0`，部分索引仍可命中。
- 统计看板按 `work_stats_daily(work_id, day)` 主键与 `(day)` 索引；24 个月清理先 `delete ... returning` 并入 baseline。
- `work_versions.files` 为 JSONB；对账时 `jsonb_array_elements` 展开统计引用次数，版本数大时按备份/低峰执行。
- 迁移计划/状态为只读查询，不建表/不写库；`schema_migrations` 很小，任何时刻可查。

## 6. 扩容/优化触发条件（建议）

1. `analytics_events` 清理耗时 > 数分钟或表 > 数千万行：评估按日分区/归档（P5，不在 P4）。
2. `work_stats_daily` 24 个月行数 > 千万：评估按年归档或缩小保留（需产品确认）。
3. 单卷对象 > 容量阈值：RustFS 扩容/迁移（需停机快照 + 恢复演练）。
4. 数据库连接等待/慢查询增多：先查索引与 N+1，再评估连接池/只读副本；P4 不做读写分离。
5. 迁移超时：按实测库大小调大 `-timeout`，并选择停写窗口执行。

## 7. 待补实测（GA 门禁）

- [ ] QA 在隔离栈跑发布/上传/下载/tarball/Registry/Issue/MCP/统计查询压测，记录 p50/p95/错误率与阈值。
- [ ] 清理任务在接近生产体量（百万级事件/十万级版本）下的耗时与锁等待。
- [ ] 备份/恢复 RTO 实测（停写窗口 + pg_dump + RustFS tar + 恢复 + 核对）。
- 本文数字若与实测冲突，以实测证据目录 `docs/verification/p4/` 为准。
## 8. 实测压测基线（2026-12-02，最终 SHA）

**环境：** macOS arm64 10 CPU / 16GiB，单实例本地 compose；并发 8、每场景 60 请求（issue-create 8、MCP 24）。**不是生产容量承诺**；生产需按同等脚本在目标硬件复测。

| 场景 | p50 | p95 | 错误率 | 吞吐 |
|---|---:|---:|---:|---:|
| health | 3.9ms | 14.0ms | 0 | 1360 rps |
| discovery | 7.7ms | 21.0ms | 0 | 755 rps |
| detail | 9.2ms | 10.8ms | 0 | 869 rps |
| registry | 2.7ms | 6.5ms | 0 | 2261 rps |
| tarball | 6.0ms | 10.3ms | 0 | 1215 rps |
| analytics | 5.2ms | 9.0ms | 0 | 1377 rps |
| issues | 4.1ms | 6.3ms | 0 | 1839 rps |
| MCP tools/call | 8.0ms | 11.3ms | 0 | 828 rps |
| publish | 15.3ms | 27.8ms | 0 | 464 rps |
| upload（会话+PUT） | 19.3ms | 37.1ms | 0 | 369 rps |
| issue-create | 38.4ms | 56.5ms | 0 | 139 rps |

**结论：** 在单实例、小规模合成数据下错误率 0、p95 ≤ 57ms；默认限流 READ 桶 6000/min 对正常 e2e/浏览器无影响。**未测**长稳、峰值、连接池耗尽、S3 慢盘/多客户端并发、百万级日事件；超过本节基线需按容量模型扩容/分区，不作为 GA 承诺。

## 远程 MCP 候选容量边界

- 上传声明预算：同一账号有效会话最多 50 个；声明字节合计默认 256 MiB（`YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER`，下限 100 MiB/上限 1 GiB）；创建会话在账号级 advisory lock 事务内原子核对并插入。
- 字节布局沿用：整包 ≤10 MiB、分片 5–10 MiB、分片合计 ≤100 MiB；complete 仍按当前实现合并到内存（峰值≈整包），并发/内存预算按实例评估，不能假设流式。
- complete 冻结代次使用短租约（`YAJI_UPLOAD_COMPLETION_LEASE`，默认 2m，范围 1m–15m）；进程重启会同步清退上一进程遗留代次，后台每 30s 清退过期代次，避免崩溃后同参重试长期 `processing`。该清理依赖单实例部署假设；多实例前必须改为租约心跳/所有者令牌。
- PUT 授权默认 5 分钟（`YAJI_UPLOAD_GRANT_TTL`，1–60 分钟），且不超过会话与签发 token 剩余有效期。
- 入口限额：外层 TLS/内层 nginx 对 ingress 关闭请求缓冲；分片 10m、整包 100m；应用来源粗限流先于验票；未授权请求不读完整 body。
- 新表索引：`upload_grants_current_target_idx`（唯一当前授权）、`upload_grants_expiry_idx`、`uploads_state_expiry_idx`、`upload_orphan_objects_due_idx`。
