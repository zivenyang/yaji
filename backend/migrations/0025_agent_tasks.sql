-- Keep task state local to a work, never persist prompts, credentials, or generated files.
create table agent_tasks (
    id text primary key,
    actor_id text not null references users(id) on delete cascade,
    work_id text not null references works(id) on delete cascade,
    version_id text not null references work_versions(id) on delete cascade,
    goal text not null check(goal in ('publish','share','repair')),
    issue_number integer,
    check ((goal = 'repair') = (issue_number is not null)),
    revision bigint not null,
    work_revision bigint not null,
    version_digest text not null,
    target_fingerprint text not null,
    approval_id text,
    status text not null check(status in ('active','waiting','completed','cancelled')),
    updated_at timestamptz not null default now()
);
create index agent_tasks_owner on agent_tasks(actor_id,updated_at desc);
create table agent_steps (
    task_id text not null references agent_tasks(id) on delete cascade,
    revision bigint not null,
    operation_id text not null,
    action text not null,
    created_at timestamptz not null default now(),
    primary key(task_id, revision)
);
