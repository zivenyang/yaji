-- Fresh deployment recommended. Existing authors remain unclaimable.
drop table identities;
alter table users drop column password_hash, add column issuer text, add column subject uuid;
update users set issuer='urn:yaji:retired', subject=gen_random_uuid();
alter table users alter column issuer set not null, alter column subject set not null,
    add unique(issuer,subject), add check(subject <> '00000000-0000-0000-0000-000000000000');

update sessions set revoked_at=now() where revoked_at is null;
update oauth_codes set consumed_at=now() where consumed_at is null;
update oauth_tokens set revoked_at=now() where revoked_at is null;
update upload_grants set revoked_at=now() where revoked_at is null;
update download_tickets set revoked_at=now() where revoked_at is null;
update preview_tickets set revoked_at=now() where revoked_at is null;
alter table sessions add column platform_sid text, add column subject_version bigint, add column policy_version bigint,
    add check(revoked_at is not null or (platform_sid is not null and platform_sid<>'' and subject_version is not null and subject_version>0 and policy_version is not null and policy_version>0));
create index on sessions(user_id,platform_sid);
alter table oauth_tokens add column subject_version bigint, add column policy_version bigint, add column platform_sid text,
    add check(revoked_at is not null or (subject_version is not null and subject_version>0 and policy_version is not null and policy_version>0));
alter table oauth_codes add column subject_version bigint, add column policy_version bigint,
    add check(consumed_at is not null or (subject_version is not null and subject_version>0 and policy_version is not null and policy_version>0));

create table oidc_transactions (
    state_hash text primary key, browser_hash text not null, nonce text not null, verifier text not null,
    target text not null, pending jsonb, expires_at timestamptz not null
);
create index on oidc_transactions(expires_at);
create table oauth_decisions (digest text primary key, expires_at timestamptz not null);
create table identity_events (
    event_id text primary key, digest text not null, received_at timestamptz not null default now()
);
create table revoked_platform_sessions (
    issuer text not null, subject uuid not null, platform_sid text not null, primary key(issuer,subject,platform_sid)
);
create table platform_subjects (
    issuer text not null, subject uuid not null, version bigint not null, status text not null,
    reconcile boolean not null default false, primary key(issuer,subject)
);

-- Cascade even when a role change or local logout initiated the revocation.
create function revoke_bound_tickets() returns trigger language plpgsql as $$
begin
    if tg_table_name='sessions' then
        update download_tickets set revoked_at=now() where session_id=new.id and issued_visibility='private' and revoked_at is null;
        update preview_tickets set revoked_at=now() where session_id=new.id and issued_visibility='private' and revoked_at is null;
    else
        update download_tickets set revoked_at=now() where access_token_id=new.id and issued_visibility='private' and revoked_at is null;
        update preview_tickets set revoked_at=now() where access_token_id=new.id and issued_visibility='private' and revoked_at is null;
        update upload_grants set revoked_at=now() where access_token_id=new.id and revoked_at is null;
    end if;
    return new;
end $$;
create trigger revoke_session_tickets after update of revoked_at on sessions
    for each row when (new.revoked_at is not null) execute function revoke_bound_tickets();
create trigger revoke_oauth_tickets after update of revoked_at on oauth_tokens
    for each row when (new.revoked_at is not null) execute function revoke_bound_tickets();
