-- 0015 P3 评审整改：日聚合记录 raw 覆盖状态与安全水位。
--
-- 背景：0014 的日表只存聚合值；清理删除原始事件后，无法判断该日是否还能
-- 从完整 raw 重建。加 raw_retained/covered_through 后：
--   * raw_retained=false：该 work/day 的 raw 已被清理，不能再整日 rebuild；
--     只对 covered_through 之后的新事件做增量并入，并刷新关系表计数；
--   * covered_through：该 work/day 上次被聚合覆盖到的 run 开始时间；
--   * 清理删除 raw 前先把对应日标记为 raw_retained=false。
--
-- 迁移只增列，可重复执行；不修改 0008–0014。

alter table work_stats_daily add column if not exists raw_retained boolean not null default true;
alter table work_stats_daily add column if not exists covered_through timestamptz not null default 'epoch';

comment on column work_stats_daily.raw_retained is
    'true=该 work/day 的 raw 仍完整，可整日重建；false=raw 已清理，只能增量/关系刷新。';
comment on column work_stats_daily.covered_through is
    '该 work/day 上次聚合覆盖到的聚合 run 开始时间（UTC）；用于增量并入新 raw 事件。';

create index if not exists work_stats_daily_partial_idx
    on work_stats_daily (day) where raw_retained = false;

-- 升级安全：0014 旧候选可能已删除 raw；不能把现存的日表行当作“可整日重建”。
-- 将升级前已存在的行标记为 partial，并把覆盖水位设为迁移时刻，后续只增量并入新事件。
update work_stats_daily
   set raw_retained = false, covered_through = now(), updated_at = now();

-- S4：清掉旧候选把只读统计写入的幂等快照；新代码不再为这两个工具持久化结果。
delete from idempotency_keys
 where route in ('mcp:yaji_get_account_analytics', 'mcp:yaji_get_work_analytics');

-- S3：把旧候选可能写入日表的 IPv4 来源归并到 direct；先加后删，避免主键冲突。
with bad as (
    select work_id, day, sum(views) as views, sum(viewers) as viewers
      from work_stats_daily_referrers
     where source ~ '^external:[0-9.]+$'
     group by work_id, day
)
insert into work_stats_daily_referrers (work_id, day, source, views, viewers, updated_at)
select work_id, day, 'direct', views, viewers, now() from bad
on conflict (work_id, day, source) do update set
    views = work_stats_daily_referrers.views + excluded.views,
    viewers = work_stats_daily_referrers.viewers + excluded.viewers,
    updated_at = now();

delete from work_stats_daily_referrers where source ~ '^external:[0-9.]+$';
