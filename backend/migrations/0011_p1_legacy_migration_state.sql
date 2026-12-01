-- 0011 P1 二轮整改：旧对象回填的持久化状态与游标（R-03）。
--
-- 背景：旧对象迁移在“分发包已写入、回读校验/旧对象清理失败”时无法从
-- work_versions.dist_sha256 是否为空判断完成；-limit/中断/删除失败需要可重试。
-- 本迁移新增：
--   * p1_legacy_migration_state：每个被回填版本的状态机
--       pending -> verified -> cleanup_pending -> done
--     失败置 failed（保留 last_error），重试从 pending/cleanup_pending/failed 继续；
--     legacy_keys_total/remaining 记录旧 key 数量与残留数。
--   * p1_migration_progress：批次游标（本批最后处理的 version id），供大库分批续跑与审计。
-- 幂等：create if not exists / insert on conflict do nothing。

create table if not exists p1_legacy_migration_state (
    version_id             text primary key references work_versions(id) on delete cascade,
    status                 text not null default 'pending'
                           check (status in ('pending','verified','cleanup_pending','done','failed')),
    attempts               integer not null default 0,
    last_error             text,
    dist_sha256            text,
    manifest_sha256        text,
    legacy_keys_total      integer not null default 0,
    legacy_keys_remaining  integer not null default 0,
    cursor                 text,
    verified_at            timestamptz,
    cleaned_at             timestamptz,
    created_at             timestamptz not null default now(),
    updated_at             timestamptz not null default now()
);
create index if not exists p1_legacy_migration_state_status_idx
    on p1_legacy_migration_state (status, updated_at);
comment on table p1_legacy_migration_state is
    'R-03 旧对象回填状态：pending/verified/cleanup_pending/done/failed；完成条件为回读字节校验通过且旧 key 残留为 0。';

create table if not exists p1_migration_progress (
    name       text primary key,
    cursor     text not null default '',
    run_id     text,
    updated_at timestamptz not null default now()
);
insert into p1_migration_progress(name, cursor) values ('legacy_storage', '')
on conflict (name) do nothing;
comment on table p1_migration_progress is
    'R-03 回填批次游标：记录上一批最后处理的版本文本 ID，支持断点续跑与审计（不代替状态机判定）。';
