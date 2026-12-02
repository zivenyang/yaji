-- 0014 P3 运营统计：日聚合、版本聚合、来源聚合、计数基线、作业状态。
--
-- 设计依据：docs/publish-model-redesign.md §3.8 / §4.7；docs/publish-model-p3-plan.md。
-- 约束：
--   * 不修改 0008-0013 历史迁移；
--   * 原始事件仍由 P1 analytics 采集，本迁移只补 P3 聚合所需结构；
--   * 自然日统一 UTC（与 analytics_events.occurred_at 的 timestamptz 对齐）；
--   * 不存原始 IP/UA/Cookie/完整来源 URL；来源只允许短枚举或 external:<domain>。
--
-- 本文件由迁移器包在事务中执行；DDL 采用 if not exists / drop+add 形式，重复执行安全。

-- ============================================================================
-- 0. 原始事件补充 recorded_at：用于迟到事件与 works 累计计数对账。
-- ============================================================================

alter table analytics_events add column if not exists recorded_at timestamptz not null default now();
create index if not exists analytics_events_recorded_idx on analytics_events (recorded_at);
create index if not exists analytics_events_type_occurred_idx on analytics_events (event_type, occurred_at);
comment on column analytics_events.recorded_at is
    '事件入库时间（UTC）；occurred_at 是事件发生时间。P3 用它计算“聚合开始后才到达”的迟到事件，避免对账把计数改小。';

-- P1 只把浏览来源写成 web，P3 起按 Referer 分类为 feed/search/user/direct/external:<domain>。
-- 历史 web 归一为 direct（不保留完整 URL）。
update analytics_events set source = 'direct'
 where event_type = 'work.view' and (source = '' or source = 'web');

-- ============================================================================
-- 1. 作品级日聚合（UTC 自然日）
-- ============================================================================

create table if not exists work_stats_daily (
    work_id       text not null references works(id) on delete cascade,
    day           date not null,
    views         bigint not null default 0 check (views >= 0),
    viewers       bigint not null default 0 check (viewers >= 0),
    previews      bigint not null default 0 check (previews >= 0),
    installs      bigint not null default 0 check (installs >= 0),
    installers    bigint not null default 0 check (installers >= 0),
    forks         bigint not null default 0 check (forks >= 0),
    likes         bigint not null default 0 check (likes >= 0),
    bookmarks     bigint not null default 0 check (bookmarks >= 0),
    issues_opened bigint not null default 0 check (issues_opened >= 0),
    comments      bigint not null default 0 check (comments >= 0),
    updated_at    timestamptz not null default now(),
    primary key (work_id, day)
);
create index if not exists work_stats_daily_day_idx on work_stats_daily (day);
comment on table work_stats_daily is
    'P3 作品级 UTC 日聚合：views/viewers 来自 analytics_events；previews/installs/installers 来自去重后的原始事件；forks/likes/bookmarks/issues/comments 从关系表按天聚合。只保留 24 个月，删除前并入 work_stats_baseline。';

-- ============================================================================
-- 2. 版本级日聚合
-- ============================================================================

create table if not exists work_version_stats_daily (
    work_id    text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    day        date not null,
    views      bigint not null default 0 check (views >= 0),
    installs   bigint not null default 0 check (installs >= 0),
    installers bigint not null default 0 check (installers >= 0),
    updated_at timestamptz not null default now(),
    primary key (work_id, version_id, day)
);
create index if not exists work_version_stats_daily_day_idx on work_version_stats_daily (day);
create index if not exists work_version_stats_daily_version_idx on work_version_stats_daily (version_id, day);
comment on table work_version_stats_daily is
    'P3 版本级 UTC 日聚合：views/installs/installers；版本删除时随版本级联删除（历史随制品消失）。';

-- ============================================================================
-- 3. 来源日聚合（仅作品浏览，owner 可见）
-- ============================================================================

create table if not exists work_stats_daily_referrers (
    work_id    text not null references works(id) on delete cascade,
    day        date not null,
    source     text not null,
    views      bigint not null default 0 check (views >= 0),
    viewers    bigint not null default 0 check (viewers >= 0),
    updated_at timestamptz not null default now(),
    primary key (work_id, day, source),
    constraint work_stats_daily_referrers_source_check check (
        source in ('feed', 'search', 'user', 'direct')
        or source ~ '^external:[a-z0-9.-]{1,120}$'
    )
);
create index if not exists work_stats_daily_referrers_day_idx on work_stats_daily_referrers (day);
create index if not exists work_stats_daily_referrers_work_source_idx on work_stats_daily_referrers (work_id, source);
comment on table work_stats_daily_referrers is
    'P3 来源日聚合：feed/search/user/direct/external:<domain>；只存分类/域名，不存路径/query/完整 URL。';

-- ============================================================================
-- 4. 累计计数基线：works.view_count/install_count = baseline + 日聚合历史
-- ============================================================================

create table if not exists work_stats_baseline (
    work_id     text primary key references works(id) on delete cascade,
    views       bigint not null default 0 check (views >= 0),
    installs    bigint not null default 0 check (installs >= 0),
    captured_at timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);
comment on table work_stats_baseline is
    'works 累计计数在 P3 上线时的基线：baseline = 当前计数 - 现存原始事件数（clamp 0）。日聚合保留 24 个月；清理前把过期日聚合并入 baseline，保证 lifetime 计数不缩水。';

-- 初始化基线：只在首次迁移插入，重复执行不覆盖。
-- 现存 analytics_events（最多 30 天）会被首轮聚合全部回填，因此先从当前计数中扣除，
-- 避免 baseline + 日聚合重复计算同一批事件。
insert into work_stats_baseline (work_id, views, installs, captured_at)
select w.id,
       greatest(0, w.view_count - coalesce(v.cnt, 0)),
       greatest(0, w.install_count - coalesce(i.cnt, 0)),
       now()
  from works w
  left join (
      select work_id, count(*) as cnt
        from analytics_events
       where event_type = 'work.view'
       group by work_id
  ) v on v.work_id = w.id
  left join (
      select work_id, count(*) as cnt
        from analytics_events
       where event_type = 'version.install'
       group by work_id
  ) i on i.work_id = w.id
on conflict (work_id) do nothing;

-- ============================================================================
-- 5. 聚合/清理作业状态（admin/健康检查只读）
-- ============================================================================

create table if not exists analytics_job_state (
    job                 text primary key,
    status              text not null default 'idle' check (status in ('idle', 'running', 'ok', 'error')),
    last_aggregated_day date,
    last_run_at         timestamptz,
    last_success_at     timestamptz,
    last_error          text not null default '',
    detail              jsonb not null default '{}'::jsonb,
    updated_at          timestamptz not null default now()
);
comment on table analytics_job_state is
    'P3 统计作业状态：job=aggregate|cleanup；只含聚合日、最近错误与清理摘要，不含个体访客数据。';

insert into analytics_job_state (job, status) values ('aggregate', 'idle'), ('cleanup', 'idle')
on conflict (job) do nothing;
