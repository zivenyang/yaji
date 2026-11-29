-- 雅集首版数据库结构。仅 PostgreSQL 16+。
-- 本文件是唯一业务事实来源的持久化形态；变更必须新增迁移文件。

create table if not exists users (
    id            text primary key,
    username      text not null,
    display_name  text not null,
    password_hash text not null,
    role          text not null check (role in ('member','admin')),
    status        text not null default 'active' check (status in ('active','disabled')),
    created_at    timestamptz not null,
    updated_at    timestamptz not null
);
create unique index if not exists users_username_lower_key on users (lower(username));
create index if not exists users_status_idx on users (status);

create table if not exists sessions (
    id         text primary key,
    user_id    text not null references users(id) on delete cascade,
    token_hash text not null unique,
    csrf_token text not null,
    created_at timestamptz not null,
    expires_at timestamptz not null,
    revoked_at timestamptz,
    last_used_at timestamptz
);
create index if not exists sessions_user_idx on sessions (user_id);

create table if not exists identities (
    id         text primary key,
    user_id    text not null references users(id) on delete cascade,
    provider   text not null,
    subject    text not null,
    email      text,
    created_at timestamptz not null,
    unique (provider, subject)
);
create index if not exists identities_user_idx on identities (user_id);

create table if not exists oauth_clients (
    id                         text primary key,
    client_name                text not null,
    redirect_uris              text[] not null,
    grant_types                text[] not null,
    response_types             text[] not null,
    token_endpoint_auth_method text not null,
    scope                      text not null,
    created_at                 timestamptz not null
);

create table if not exists oauth_codes (
    id                    text primary key,
    code_hash             text not null unique,
    client_id             text not null references oauth_clients(id) on delete cascade,
    user_id               text not null references users(id) on delete cascade,
    redirect_uri          text not null,
    scope                 text not null,
    code_challenge        text not null,
    code_challenge_method text not null,
    expires_at            timestamptz not null,
    consumed_at           timestamptz,
    created_at            timestamptz not null
);

create table if not exists oauth_tokens (
    id          text primary key,
    token_hash  text not null unique,
    kind        text not null check (kind in ('access','refresh')),
    client_id   text not null references oauth_clients(id) on delete cascade,
    user_id     text not null references users(id) on delete cascade,
    scope       text not null,
    family_id   text not null,
    expires_at  timestamptz not null,
    revoked_at  timestamptz,
    created_at  timestamptz not null,
    replaced_by text
);
create index if not exists oauth_tokens_user_idx on oauth_tokens (user_id);
create index if not exists oauth_tokens_family_idx on oauth_tokens (family_id);

create table if not exists works (
    id                     text primary key,
    owner_id               text not null references users(id) on delete cascade,
    title                  text not null,
    kind                   text not null,
    summary                text not null default '',
    visibility             text not null default 'private' check (visibility in ('private','public')),
    allow_fork             boolean not null default false,
    featured               boolean not null default false,
    recommended_version_id text,
    tags                   text[] not null default '{}',
    cover                  text not null default '',
    environment            text not null default '',
    network                text not null default '',
    forked_from_work_id    text references works(id) on delete set null,
    forked_from_version_id text,
    revision               bigint not null default 1,
    ever_public            boolean not null default false,
    published_at           timestamptz,
    created_at             timestamptz not null,
    updated_at             timestamptz not null
);
create index if not exists works_owner_idx on works (owner_id);
create index if not exists works_public_idx on works (visibility, published_at desc);
create index if not exists works_kind_idx on works (kind);

create table if not exists work_versions (
    id             text primary key,
    work_id        text not null references works(id) on delete cascade,
    semver         text not null,
    notes          text not null default '',
    status         text not null check (status in ('draft','validating','ready','published','withdrawn')),
    digest         text not null,
    package_sha256 text not null,
    format_check   text not null default 'passed',
    source_type    text not null default 'upload',
    source_label   text not null default '',
    source_url     text,
    source_commit  text,
    source_private boolean not null default false,
    preview_entry  text,
    files          jsonb not null default '[]'::jsonb,
    requirements   jsonb,
    dependencies   jsonb,
    yaji_manifest  jsonb,
    task_spec      jsonb,
    storage_prefix text not null,
    created_at     timestamptz not null,
    published_at   timestamptz,
    withdrawn_at   timestamptz
);
create unique index if not exists work_versions_work_semver_key on work_versions (work_id, lower(semver));
create index if not exists work_versions_work_idx on work_versions (work_id, created_at desc);
create index if not exists work_versions_status_idx on work_versions (status);

alter table works drop constraint if exists works_recommended_version_fk;
alter table works add constraint works_recommended_version_fk
    foreign key (recommended_version_id) references work_versions(id) on delete set null;

-- 版本内容不可覆盖：所有标识与内容字段不可更新；已撤回不可复活；已发布不可回退。
create or replace function yaji_work_versions_immutable() returns trigger
language plpgsql as $$
begin
    if new.work_id is distinct from old.work_id
       or new.semver is distinct from old.semver
       or new.notes is distinct from old.notes
       or new.digest is distinct from old.digest
       or new.package_sha256 is distinct from old.package_sha256
       or new.format_check is distinct from old.format_check
       or new.source_type is distinct from old.source_type
       or new.source_label is distinct from old.source_label
       or new.source_url is distinct from old.source_url
       or new.source_commit is distinct from old.source_commit
       or new.source_private is distinct from old.source_private
       or new.preview_entry is distinct from old.preview_entry
       or new.files is distinct from old.files
       or new.requirements is distinct from old.requirements
       or new.dependencies is distinct from old.dependencies
       or new.yaji_manifest is distinct from old.yaji_manifest
       or new.task_spec is distinct from old.task_spec
       or new.storage_prefix is distinct from old.storage_prefix
    then
        raise exception 'version content is immutable';
    end if;
    if old.status = 'withdrawn' and new.status <> 'withdrawn' then
        raise exception 'withdrawn version cannot be revived';
    end if;
    if old.status = 'published' and new.status not in ('published','withdrawn') then
        raise exception 'published version cannot return to an earlier state';
    end if;
    return new;
end $$;

drop trigger if exists work_versions_immutable_trg on work_versions;
create trigger work_versions_immutable_trg
    before update on work_versions
    for each row execute function yaji_work_versions_immutable();

create table if not exists feedback (
    id                     text primary key,
    work_id                text not null references works(id) on delete cascade,
    version_id             text not null references work_versions(id) on delete cascade,
    kind                   text not null check (kind in ('quality','report')),
    reporter_id            text not null references users(id) on delete cascade,
    assignee_id            text references users(id) on delete set null,
    title                  text not null,
    expected               text not null default '',
    actual                 text not null default '',
    environment            text not null default '',
    status                 text not null default 'open' check (status in ('open','tracking','resolved','dismissed')),
    internal_reason        text,
    resolution_explanation text,
    fixed_version_id       text references work_versions(id) on delete set null,
    resolved_at            timestamptz,
    created_at             timestamptz not null,
    updated_at             timestamptz not null
);
create index if not exists feedback_work_idx on feedback (work_id, created_at desc);
create index if not exists feedback_reporter_idx on feedback (reporter_id, created_at desc);
create index if not exists feedback_kind_status_idx on feedback (kind, status);

create table if not exists likes (
    user_id    text not null references users(id) on delete cascade,
    work_id    text not null references works(id) on delete cascade,
    created_at timestamptz not null,
    primary key (user_id, work_id)
);
create index if not exists likes_work_idx on likes (work_id);

create table if not exists bookmarks (
    user_id    text not null references users(id) on delete cascade,
    work_id    text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    created_at timestamptz not null,
    primary key (user_id, work_id)
);

create table if not exists approvals (
    id              text primary key,
    action          text not null,
    requester_id    text not null references users(id) on delete cascade,
    target_type     text not null,
    target_id       text not null,
    payload         jsonb not null default '{}'::jsonb,
    status          text not null default 'pending' check (status in ('pending','approved','denied','expired','consumed')),
    reason          text,
    decision_reason text,
    expires_at      timestamptz not null,
    created_at      timestamptz not null,
    decided_at      timestamptz,
    consumed_at     timestamptz,
    decided_by      text references users(id) on delete set null
);
create index if not exists approvals_status_idx on approvals (status, created_at);
create index if not exists approvals_requester_idx on approvals (requester_id, created_at desc);

create table if not exists operations (
    id          text primary key,
    action      text not null,
    actor_id    text references users(id) on delete set null,
    target_type text,
    target_id   text,
    status      text not null default 'pending' check (status in ('pending','succeeded','failed')),
    result      jsonb,
    error       jsonb,
    created_at  timestamptz not null,
    updated_at  timestamptz not null
);
create index if not exists operations_actor_idx on operations (actor_id, created_at desc);

create table if not exists audit (
    id           text primary key,
    operation_id text not null,
    actor_id     text references users(id) on delete set null,
    actor_type   text not null default 'user',
    action       text not null,
    target_type  text not null default '',
    target_id    text not null default '',
    result       text not null check (result in ('success','denied','failed')),
    reason       text,
    meta         jsonb not null default '{}'::jsonb,
    created_at   timestamptz not null
);
create index if not exists audit_created_idx on audit (created_at desc);
create index if not exists audit_actor_idx on audit (actor_id, created_at desc);
create index if not exists audit_action_idx on audit (action);
create index if not exists audit_target_idx on audit (target_id);

create table if not exists idempotency_keys (
    principal     text not null,
    route         text not null,
    key           text not null,
    request_hash  text not null,
    status_code   integer,
    content_type  text,
    response_body text,
    operation_id  text,
    created_at    timestamptz not null,
    primary key (principal, route, key)
);

create table if not exists uploads (
    id              text primary key,
    owner_id        text not null references users(id) on delete cascade,
    filename        text not null,
    expected_size   bigint not null,
    expected_sha256 text not null,
    status          text not null default 'pending' check (status in ('pending','uploaded','used')),
    token_hash      text not null unique,
    storage_key     text not null,
    actual_sha256   text,
    actual_size     bigint,
    expires_at      timestamptz not null,
    uploaded_at     timestamptz,
    used_at         timestamptz,
    created_at      timestamptz not null
);
create index if not exists uploads_owner_idx on uploads (owner_id);

create table if not exists download_tickets (
    id         text primary key,
    token_hash text not null unique,
    work_id    text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    user_id    text references users(id) on delete cascade,
    expires_at timestamptz not null,
    created_at timestamptz not null,
    revoked_at timestamptz
);

create table if not exists preview_tickets (
    id         text primary key,
    token_hash text not null unique,
    work_id    text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    user_id    text references users(id) on delete cascade,
    expires_at timestamptz not null,
    created_at timestamptz not null,
    revoked_at timestamptz
);

create table if not exists jobs (
    id          text primary key,
    kind        text not null,
    status      text not null default 'succeeded' check (status in ('running','succeeded','failed')),
    actor_id    text references users(id) on delete set null,
    target_id   text,
    commit_sha  text,
    error       text,
    meta        jsonb not null default '{}'::jsonb,
    started_at  timestamptz not null,
    finished_at timestamptz
);
create index if not exists jobs_created_idx on jobs (started_at desc);
