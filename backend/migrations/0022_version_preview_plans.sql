-- 0022：版本发布时生成的只读预览计划。
--
-- 计划与 work_versions 解耦，存 entry/siteRoot/viewer/documents/office/exposed 白名单；
-- 预览运行时只读计划，不在请求时分析包或执行构建。plan 是派生数据，可重建，
-- 但版本文件不可变，所以同一版本的计划应稳定。

create table if not exists version_preview_plans (
    version_id  text primary key references work_versions(id) on delete cascade,
    schema      integer not null default 1,
    status      text not null default 'ready',
    plan        jsonb not null,
    computed_at timestamptz not null default now(),
    computed_by text not null default 'pipeline',
    constraint version_preview_plans_status_check check (status in ('ready', 'partial', 'unsupported'))
);
