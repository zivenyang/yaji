-- Optional presentation data belongs to a user. An empty profile needs no row.
create table creator_exhibitions (
    user_id text primary key references users(id) on delete cascade,
    bio text not null default '' check (char_length(bio)<=120),
    avatar text not null default 'jade' check (avatar in ('jade','apricot','indigo','rose','custom')),
    banner text not null default 'pine' check (banner in ('pine','dusk','tide','night','custom')),
    avatar_image bytea, banner_image bytea,
    displayed text[] not null default '{}',
    revision bigint not null default 1,
    check ((avatar='custom')=(avatar_image is not null)),
    check ((banner='custom')=(banner_image is not null))
);

-- Every endorsement is deliberate and version-pinned. A source identifies
-- the curator's original. Unlinked selections are public recommendations.
create table creator_curations (
    curator_id text not null references users(id) on delete cascade,
    work_id text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    source_version_id text references work_versions(id) on delete cascade,
    note text not null default '' check (char_length(note)<=120),
    created_at timestamptz not null default statement_timestamp(),
    primary key(curator_id,work_id)
);
create index creator_curations_version_idx on creator_curations(version_id);

alter table notifications drop constraint notifications_type_check;
alter table notifications add constraint notifications_type_check check (type in
    ('issue_opened','issue_commented','issue_closed','issue_assigned','takedown','restored',
     'appeal_decided','quarantined','first_reuse','followed_release','related_release','creator_featured'));
alter table community_mutes drop constraint community_mutes_type_check;
alter table community_mutes add constraint community_mutes_type_check check (type in
    ('first_reuse','followed_release','related_release','creator_featured'));
