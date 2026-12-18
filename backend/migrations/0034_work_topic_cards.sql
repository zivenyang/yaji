-- 0034：话题与回复可附带一个指向公开固定版本的作品卡。
-- 卡片关联的是作品内容，不创建创作关系；每次读取仍需按当前作品/版本状态复核。

alter table work_versions
    add constraint work_versions_id_work_unique unique (id, work_id);

alter table work_topics add column card_work_id text;
alter table work_topics add column card_version_id text;
alter table work_topics add constraint work_topics_card_pair_check
    check ((card_work_id is null) = (card_version_id is null));
alter table work_topics add constraint work_topics_card_version_fk
    foreign key (card_version_id, card_work_id)
    references work_versions(id, work_id) on delete set null;

alter table work_topic_replies add column card_work_id text;
alter table work_topic_replies add column card_version_id text;
alter table work_topic_replies add constraint work_topic_replies_card_pair_check
    check ((card_work_id is null) = (card_version_id is null));
alter table work_topic_replies add constraint work_topic_replies_card_version_fk
    foreign key (card_version_id, card_work_id)
    references work_versions(id, work_id) on delete set null;
