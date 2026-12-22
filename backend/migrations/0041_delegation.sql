-- No OAuth client, code, refresh family or transfer ticket can reference these tokens.
create table delegation_tokens (
    id text primary key,
    token_hash text not null unique,
    user_id text not null references users(id) on delete cascade,
    platform_sid text not null check (btrim(platform_sid) <> ''),
    subject_version bigint not null check (subject_version > 0),
    policy_version bigint not null check (policy_version > 0),
    client_id text not null check (client_id = 'ai-cloud-yaji'),
    resource text not null check (resource <> ''),
    purpose text not null check (purpose = 'read'),
    scope text not null check (scope = 'yaji:read'),
    assertion_jti text not null check (assertion_jti <> ''),
    created_at timestamptz not null default clock_timestamp(),
    expires_at timestamptz not null,
    revoked_at timestamptz,
    check (expires_at <= created_at + interval '300 seconds')
);
create index on delegation_tokens(user_id, platform_sid);
create index on delegation_tokens(expires_at);

-- A separate commit consumes the proofs even if subsequent authorization fails.
create table delegation_proofs (
    purpose text not null check (purpose in ('client', 'user')),
    issuer text not null,
    jti_hash text not null,
    expires_at timestamptz not null,
    primary key (purpose, issuer, jti_hash)
);
create index on delegation_proofs(expires_at);

create function revoke_member_delegations() returns trigger language plpgsql as $$
begin
    update delegation_tokens set revoked_at=now() where user_id=new.id and revoked_at is null;
    return new;
end $$;
create trigger revoke_member_delegations after update of role, status, issuer, subject on users
    for each row when ((old.role='admin' and new.role<>'admin') or new.status<>'active'
                       or old.issuer<>new.issuer or old.subject<>new.subject)
    execute function revoke_member_delegations();
