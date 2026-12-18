-- 0033：作品话题与回复。话题独立于维护 Issue，按作品归属且不随版本切换。
-- 举报可指向作品、话题或单条回复；旧举报保持 work 目标。

create table if not exists work_topics (
    id          text primary key,
    work_id     text not null references works(id) on delete cascade,
    author_id   text not null references users(id) on delete cascade,
    body        text not null,
    hidden_at   timestamptz,
    hidden_by   text references users(id) on delete set null,
    hidden_reason text,
    created_at  timestamptz not null,
    updated_at  timestamptz not null
);
create index if not exists work_topics_work_activity_idx on work_topics (work_id, updated_at desc, id desc)
    where hidden_at is null;
create index if not exists work_topics_author_created_idx on work_topics (author_id, created_at desc);
comment on table work_topics is 'Public work-level conversation topics, separate from maintenance issues; hidden topics stay for moderation audit.';

create table if not exists work_topic_replies (
    id          text primary key,
    topic_id    text not null references work_topics(id) on delete cascade,
    author_id   text not null references users(id) on delete cascade,
    body        text not null,
    created_at  timestamptz not null,
    deleted_at  timestamptz,
    deleted_by  text references users(id) on delete set null,
    deleted_reason text
);
create index if not exists work_topic_replies_topic_created_idx on work_topic_replies (topic_id, created_at, id)
    where deleted_at is null;
create index if not exists work_topic_replies_author_created_idx on work_topic_replies (author_id, created_at desc);
comment on table work_topic_replies is 'Replies to work topics; admin deletion is soft and retains an internal reason.';

alter table reports add column if not exists target_type text not null default 'work';
alter table reports add column if not exists target_id text;
alter table reports drop constraint if exists reports_target_type_check;
alter table reports add constraint reports_target_type_check
    check (target_type in ('work','topic','topic_reply'));
alter table reports drop constraint if exists reports_target_id_check;
alter table reports add constraint reports_target_id_check
    check ((target_type = 'work' and target_id is null) or (target_type <> 'work' and target_id is not null));
create index if not exists reports_target_idx on reports (target_type, target_id) where target_id is not null;
