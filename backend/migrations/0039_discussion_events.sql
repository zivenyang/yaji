-- Every real closure or change of fixed version advances this issue-local
-- revision. A recreated topic link gets a fresh identity, even if its
-- transaction began before the old notification was queued.
alter table issues add column resolution_revision bigint not null default 0;
alter table work_topic_issues add column link_id bigint generated always as identity;
alter table notification_outbox add column resolution_revision bigint, add column topic_link_id bigint;
alter table notifications add column resolution_revision bigint, add column topic_link_id bigint;

-- Replies are serialized by the topic lock. Use insertion order to distinguish
-- previous participants from members who only joined after the event. Older
-- rows retain their original application timestamps as a tie-breaker.
create sequence topic_reply_order;
alter table work_topic_replies add column reply_order bigint;
alter sequence topic_reply_order owned by work_topic_replies.reply_order;
alter table work_topic_replies alter column reply_order set default nextval('topic_reply_order');

-- 0038 has no explicit event references. Its fixed/closed dedupe keys encode
-- the original closure (epoch seconds / nanoseconds, respectively). Only bind
-- the still-current closure and version. Both legacy link and enqueue times
-- came from PostgreSQL. Never attach an older notice to a later link.
create temporary table legacy_resolution_refs on commit drop as
with legacy as (
    select id, true as pending, type, issue_id, payload, dedupe_key, created_at
    from notification_outbox where type in ('issue_closed','issue_fixed','topic_resolved') and payload ? 'versionId'
    union all
    select id, false, type, issue_id, payload, dedupe_key, created_at
    from notifications where type in ('issue_closed','issue_fixed','topic_resolved') and payload ? 'versionId'
)
select n.id, n.pending, l.link_id from legacy n
join issues i on i.id=n.issue_id and i.state='closed' and i.state_reason='completed'
    and i.fixed_version_id=n.payload->>'versionId'
left join work_topic_issues l on l.issue_id=i.id and l.topic_id=n.payload->>'topicId'
    and l.created_at<=n.created_at and n.type='topic_resolved'
where (n.type='issue_closed' and left(n.dedupe_key,-3)='issue_closed:'||i.id||':'||(floor(extract(epoch from i.closed_at)*1000000))::bigint::text)
   or (n.type in ('issue_fixed','topic_resolved') and n.dedupe_key='fixed:'||i.id||':'||extract(epoch from i.closed_at)::text||':'||i.fixed_version_id);

update notification_outbox n set resolution_revision=0,topic_link_id=r.link_id
from legacy_resolution_refs r where r.pending and r.id=n.id;
update notifications n set resolution_revision=0,topic_link_id=r.link_id
from legacy_resolution_refs r where not r.pending and r.id=n.id;
