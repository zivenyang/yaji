-- Independent of trusted_clients and read-only delegation_tokens.
create table write_registrations (
    route text primary key, profile text not null check(profile in ('yaji-reviewed-write-v3','yaji-direct-reviewed-write-v1')),
    issuer text not null, client_id text not null, resource text not null,
    epoch bigint not null default 1, enabled boolean not null default true,
    valid_after timestamptz not null default '-infinity',
    received bigint not null default 0, head bigint not null default 0, checked_at timestamptz,
    blocked boolean not null default false, unique(profile,issuer,client_id,resource)
);
create table write_events (
    route text references write_registrations, seq bigint not null check(seq>0),
    event_id text not null, digest text not null, primary key(route,seq), unique(route,event_id)
);
create table write_floors (
    route text references write_registrations, subject text collate "C" not null,
    dimension text not null, reference text not null, value bigint not null,
    primary key(route,subject,dimension,reference)
);
create table write_tokens (
    token_hash text primary key, route text not null references write_registrations,
    epoch bigint not null, user_id text not null, identity_id text not null,
    foreign key(identity_id,user_id) references user_identities(id,user_id) on delete cascade,
    claims jsonb not null check(claims->>'purpose'='reviewed_write'),
    client_expires bigint not null, expires_at timestamptz not null, revoked_at timestamptz,
    created_at timestamptz not null default clock_timestamp(),
    check(expires_at <= created_at + interval '60 seconds')
);
create index on write_tokens(identity_id);
create index on write_tokens(user_id);
create index on write_tokens(expires_at);
-- Both successful and uncertain steps outlive their bearer and the normal replay cache.
create table reviewed_steps (
    business_key text primary key, route text not null references write_registrations,
    user_id text not null, identity_id text not null, subject_hash text not null,
    first_hash text not null, binding_hash text not null, constraints jsonb not null,
    args_hash text not null, state text not null check(state in ('pending','failed','committed')),
    operation_id text unique, receipt jsonb, work_hash text, approval_id text unique, impact_hash text,
    updated_at timestamptz not null default clock_timestamp(),
    check((state='committed')=(operation_id is not null and receipt is not null)),
    check(receipt->>'operationId'=operation_id)
);
create function protect_reviewed_step() returns trigger language plpgsql as $$
begin
    if old.state='committed' then raise exception 'immutable reviewed receipt'; end if;
    return new;
end $$;
create trigger protect_reviewed_step before update or delete on reviewed_steps
    for each row execute function protect_reviewed_step();
create function revoke_write_tokens() returns trigger language plpgsql as $$
begin
    if tg_table_name='users' then
        update write_tokens set revoked_at=now() where user_id=new.id and revoked_at is null;
    else
        update write_tokens set revoked_at=now() where identity_id=new.id and revoked_at is null;
    end if;
    return new;
end $$;
create trigger revoke_write_member after update of role,status,issuer,subject on users
    for each row when ((old.role,old.status,old.issuer,old.subject) is distinct from (new.role,new.status,new.issuer,new.subject))
    execute function revoke_write_tokens();
create trigger revoke_write_binding after update of enabled,retired_at on user_identities
    for each row when (not new.enabled or new.retired_at is not null) execute function revoke_write_tokens();
