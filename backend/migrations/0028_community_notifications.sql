-- Publication milestones outlive the inbox retention period. A publication
-- can introduce a new source later, even after its initial public release.
create table publication_milestones (
    work_id text not null references works(id) on delete cascade,
    milestone text not null,
    primary key (work_id, milestone)
);

create index notifications_unread_page_idx on notifications (user_id,created_at desc,id desc) where read_at is null;
create index bookmarks_work_user_idx on bookmarks (work_id,user_id);

alter table notifications drop constraint notifications_type_check;
alter table notifications add constraint notifications_type_check check (type in
    ('issue_opened','issue_commented','issue_closed','issue_assigned','takedown','restored',
     'appeal_decided','quarantined','first_reuse','followed_release','related_release'));

-- Existing work is history. Upgrading or making it public again should never
-- enqueue a retrospective campaign, including when a new version retains a credit.
insert into publication_milestones(work_id,milestone)
select id,'debut' from works where ever_public;
with credits as (
    select distinct result.id as result_id, original.id as original_id
    from works result join work_versions v on v.work_id=result.id
    cross join lateral jsonb_array_elements(v.relations) edge
    join work_versions source on source.id=edge->>'versionId'
    join works original on original.id=source.work_id
    where result.ever_public and v.published_at is not null and original.owner_id<>result.owner_id
      and edge->>'kind' in ('created_with','derived_from','showcase_of')
)
insert into publication_milestones(work_id,milestone)
select result_id,'credit:'||original_id from credits
union select original_id,'first_reuse' from credits;

-- Preferences apply to future deliveries only. Issue and moderation notices
-- remain independent of these optional community signals.
create table community_mutes (
    user_id text not null references users(id) on delete cascade,
    type text not null check (type in ('first_reuse','followed_release','related_release')),
    primary key (user_id,type)
);
