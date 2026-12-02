-- 0016 P4 GA：数据生命周期清理状态与过期扫描索引（只增、幂等）。
--
-- 背景：P4 不新增产品功能，只补“数据可治理”所需的运维结构：
--   1) retention_job_state 记录通知/审计/票据/过期上传等保留清理作业的状态，
--      供 yaji-admin 与 healthz 只读展示；与 P3 的 analytics_job_state 语义不同：
--      analytics_job_state 只描述统计聚合/24 个月清理，本表描述数据保留/回收作业。
--   2) 为现有清理/过期扫描 SQL 补索引，避免清理在单实例数据量增长后退化为全表扫描。
--
-- 约束：
--   * 只增：不修改 0001–0015 的任何对象；不改写列/数据语义；
--   * 幂等：create table/index if not exists、insert ... on conflict do nothing；
--   * 不新增产品功能、不存 PII；detail 只存计数/时间/错误摘要；
--   * schema_migrations.checksum 由迁移器自身维护（迁移执行记录，不属于产品表），
--     本文件不涉及。
--
-- 回滚策略（docs/upgrade-rollback.md）：本迁移只有新增表/索引，失败时单文件事务整体回滚
-- （schema_migrations 不前进，库可重试）；升级后回滚应用镜像不会删除本表，旧代码忽略即可。
--
-- 索引必要性与使用方（EXPLAIN 证据见 docs/verification/p4/data-ops-*/migration/）：
--   * uploads_expiry_idx：API 上传入口的机会式过期回收
--       select * from uploads where expires_at < now() and status <> 'used'
--        order by expires_at limit 20;
--   * uploads_used_cleanup_idx：API 回收已消费上传
--       select * from uploads where status='used' order by used_at desc nulls last, id desc limit 20;
--   * download_tickets_expiry_idx / preview_tickets_expiry_idx：保留清理命令按过期时间批删
--       ... where expires_at < now() - $grace order by expires_at limit $n;
--   * notifications_created_idx：通知保留清理（默认只删已读、超过保留期的通知）
--       ... where created_at < $cutoff and read_at is not null order by created_at limit $n;
--   * audit 已有 audit_created_idx（created_at desc），审计保留清理复用它，不重复建索引。

-- ============================================================================
-- 1. 保留清理作业状态（只读可观测；与 analytics_job_state 分开命名/语义）
-- ============================================================================

create table if not exists retention_job_state (
    job             text primary key,
    status          text not null default 'idle' check (status in ('idle','running','ok','error','skipped')),
    last_started_at timestamptz,
    last_run_at     timestamptz,
    last_success_at timestamptz,
    last_error      text not null default '',
    detail          jsonb not null default '{}'::jsonb,
    updated_at      timestamptz not null default now()
);
comment on table retention_job_state is
    'P4 数据保留/回收作业状态：job=notifications|audit|tickets|uploads；只含计数/时间/错误摘要，不含个体数据或 secret。';
comment on column retention_job_state.detail is
    '最近一次运行摘要（dryRun、cutoff、candidates、deleted、failed 等），供 healthz/管理脚本采集。';

insert into retention_job_state (job, status) values
    ('notifications', 'idle'),
    ('audit', 'idle'),
    ('tickets', 'idle'),
    ('uploads', 'idle')
on conflict (job) do nothing;

-- ============================================================================
-- 2. 过期扫描索引（全部对应现有代码中的扫描 SQL，不新增扫描逻辑）
-- ============================================================================

create index if not exists uploads_expiry_idx
    on uploads (expires_at)
    where status <> 'used';
comment on index uploads_expiry_idx is
    '上传入口机会式回收过期 pending/uploaded 会话：where expires_at < now() and status <> ''used'' order by expires_at。';

create index if not exists uploads_used_cleanup_idx
    on uploads (used_at)
    where status = 'used';
comment on index uploads_used_cleanup_idx is
    '回收已消费上传的原始对象：where status=''used'' order by used_at desc nulls last。';

create index if not exists download_tickets_expiry_idx
    on download_tickets (expires_at);
comment on index download_tickets_expiry_idx is
    '下载票据过期保留清理/按过期时间批删；票据授权校验仍走 token_hash 唯一索引。';

create index if not exists preview_tickets_expiry_idx
    on preview_tickets (expires_at);
comment on index preview_tickets_expiry_idx is
    '预览票据过期保留清理/按过期时间批删；票据授权校验仍走 token_hash 唯一索引。';

create index if not exists notifications_created_idx
    on notifications (created_at);
comment on index notifications_created_idx is
    '通知保留清理按 created_at 批删；未读通知默认不清理（read_at is not null 条件由命令控制）。';
