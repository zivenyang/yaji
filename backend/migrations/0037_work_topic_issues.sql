-- A conversation can surface several independent issues. One fix may answer
-- several conversations. Both ends of every link must belong to the same work.
alter table work_topics add constraint work_topics_id_work_unique unique (id,work_id);
alter table issues add constraint issues_id_work_unique unique (id,work_id);
create table work_topic_issues (
    topic_id text not null,
    issue_id text not null,
    work_id text not null,
    linked_by text references users(id) on delete set null,
    created_at timestamptz not null default now(),
    primary key (topic_id,issue_id),
    foreign key (topic_id,work_id) references work_topics(id,work_id) on delete cascade,
    foreign key (issue_id,work_id) references issues(id,work_id) on delete cascade
);
create index work_topic_issues_by_issue on work_topic_issues (issue_id,topic_id);
