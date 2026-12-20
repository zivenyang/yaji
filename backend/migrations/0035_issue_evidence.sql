-- A change to the reported problem or a reopen starts a new verification cycle.
-- Closing or commenting does not invalidate the evidence just recorded.
alter table issues add column verification_revision bigint not null default 1;

-- Legacy evidence has no issue association. Never infer one from free text or
-- make private evidence public by nulling its issue_id when an issue is removed.
alter table version_evidence
    add column verification_kind text check (verification_kind in ('file_check','isolated_run','real_environment')),
    add column issue_id text references issues(id) on delete cascade,
    add column issue_revision bigint,
    add column agent_task_id text references agent_tasks(id) on delete set null,
    add constraint evidence_target check (
        (issue_id is null and issue_revision is null and agent_task_id is null)
        or (issue_id is not null and issue_revision is not null and verification_kind is not null)
    );
create index version_evidence_issue_idx
    on version_evidence (issue_id, issue_revision, version_id, recorded_by, recorded_at desc, id desc)
    where issue_id is not null;
