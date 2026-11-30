-- 作品归档：软隐藏，不删除版本、点赞、收藏或审计；只有所有者/管理员可读已归档作品。
alter table works add column if not exists archived_at timestamptz;
create index if not exists works_archived_idx on works (archived_at) where archived_at is not null;
create index if not exists works_public_active_idx on works (visibility, published_at desc) where archived_at is null;
