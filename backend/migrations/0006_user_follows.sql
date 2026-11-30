-- 用户关注关系。关注是单向、可重复建立/取消的社交关系；
-- 表上的唯一键保证幂等，check 约束阻止自关注。
create table if not exists user_follows (
    follower_id text not null references users(id) on delete cascade,
    followee_id text not null references users(id) on delete cascade,
    created_at  timestamptz not null default now(),
    primary key (follower_id, followee_id),
    check (follower_id <> followee_id)
);
create index if not exists user_follows_followee_idx on user_follows (followee_id, created_at desc);
create index if not exists user_follows_follower_idx on user_follows (follower_id, created_at desc);
