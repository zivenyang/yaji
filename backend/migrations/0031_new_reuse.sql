-- Separate subsequent credits from the original first-reuse milestone.
-- Existing publication_milestones prevent retroactive deliveries.
alter table notifications drop constraint notifications_type_check;
alter table notifications add constraint notifications_type_check check (type in
    ('issue_opened','issue_commented','issue_closed','issue_assigned','takedown','restored',
     'appeal_decided','quarantined','first_reuse','new_reuse','followed_release','related_release','creator_featured'));
alter table community_mutes drop constraint community_mutes_type_check;
alter table community_mutes add constraint community_mutes_type_check check (type in
    ('first_reuse','new_reuse','followed_release','related_release','creator_featured'));
