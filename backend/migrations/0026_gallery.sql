-- Public profile pin and a private, reversible signal of thanks on a fixed version.
create table gallery_picks (
    author_id text primary key references users(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    updated_at timestamptz not null default now()
);
create table version_thanks (
    version_id text not null references work_versions(id) on delete cascade,
    user_id text not null references users(id) on delete cascade,
    created_at timestamptz not null default now(),
    primary key(version_id,user_id)
);
