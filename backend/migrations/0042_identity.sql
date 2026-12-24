-- users.issuer/subject remain immutable compatibility data for 0040 and
-- sample imports. Only a bound identity can authorize a request.
create table user_identities (
    id text primary key default gen_random_uuid()::text,
    user_id text not null references users on delete cascade,
    source text not null check(source in ('local','oiam','oidc','direct')),
    issuer text collate "C" not null,
    subject text collate "C" not null check(length(subject) between 1 and 255),
    enabled boolean not null default true,
    unique(issuer,subject), unique(id,user_id),
    check(case when source='local' then issuer='urn:yaji:local' and subject=user_id else issuer like 'https://%' end)
);
create index on user_identities(user_id);
insert into user_identities(id,user_id,source,issuer,subject)
select id,id,'oiam',issuer,subject::text from users where issuer not in ('urn:yaji:retired','urn:yaji:sample');

create table user_credentials (
    user_id text primary key references users on delete cascade,
    password_hash text not null, version bigint not null default 1 check(version>0),
    enabled boolean not null default true
);
create table trusted_clients (
    client_id text primary key, profile text not null, issuer text not null,
    resource text not null, fingerprint text not null, enabled boolean not null,
    epoch bigint not null default 1, valid_after timestamptz not null default '-infinity',
    check((client_id='ai-cloud-yaji' and profile='yaji-read-v2') or
          (client_id<>'ai-cloud-yaji' and profile='yaji-direct-read-v1'))
);
insert into trusted_clients(client_id,profile,issuer,resource,fingerprint,enabled)
values('ai-cloud-yaji','yaji-read-v2','','','',true);

alter table sessions drop constraint sessions_check;
alter table sessions add column login_sid text;
alter table delegation_tokens drop constraint delegation_tokens_client_id_check,
    alter column platform_sid drop not null,
    add column login_sid text, add column generation bigint, add column epoch bigint not null default 1,
    add foreign key(client_id) references trusted_clients,
    add check(case when client_id='ai-cloud-yaji' then platform_sid is not null and login_sid is null and generation is null
        else platform_sid is null and login_sid is not null and generation is not null and generation>0 end);
do $$
declare t text;
begin
    foreach t in array array['sessions','oauth_codes','oauth_tokens','delegation_tokens'] loop
        execute format('alter table %I add column identity_id text, add foreign key(identity_id,user_id) references user_identities(id,user_id) on delete cascade',t);
        execute format('update %I a set identity_id=i.id from user_identities i where i.user_id=a.user_id',t);
        execute format('alter table %I add check(%I is not null or identity_id is not null)',t,
            case when t='oauth_codes' then 'consumed_at' else 'revoked_at' end);
        execute format('create index on %I(identity_id)',t);
    end loop;
end $$;
alter table sessions add check(revoked_at is not null or
    (subject_version is not null and subject_version>0 and policy_version is not null and policy_version>0
     and num_nonnulls(platform_sid,login_sid)<=1 and coalesce(platform_sid,login_sid,'ok')<>''));
-- Old browser transactions cannot safely resume after a provider change.
delete from oidc_transactions;
alter table oidc_transactions add column provider text not null, add column issuer text not null;
-- 0040 retained only the event digest. Preserve that namespace separately.
alter table identity_events add column issuer text not null default '';
alter table identity_events drop constraint identity_events_pkey,
    add primary key(issuer,event_id);
alter table identity_events alter column issuer drop default;
create table identity_sources (issuer text primary key, fingerprint text not null);
create table direct_streams (
    issuer text primary key, received bigint not null default 0, head bigint not null default 0,
    blocked boolean not null default false, checked_at timestamptz
);
create table direct_events (
    issuer text not null references direct_streams, seq bigint not null, event_id text not null,
    digest text not null, primary key(issuer,seq), unique(issuer,event_id)
);
create table direct_floors (
    issuer text not null, subject text collate "C" not null, dimension text not null, reference text not null,
    value bigint not null, primary key(issuer,subject,dimension,reference)
);

create function revoke_identity(binding text) returns void language plpgsql as $$
begin
    update sessions set revoked_at=now() where identity_id=binding and revoked_at is null;
    update oauth_codes set consumed_at=now() where identity_id=binding and consumed_at is null;
    update oauth_tokens set revoked_at=now() where identity_id=binding and revoked_at is null;
    update delegation_tokens set revoked_at=now() where identity_id=binding and revoked_at is null;
end $$;
create function guard_identity() returns trigger language plpgsql as $$
begin
    if (new.id,new.user_id,new.source,new.issuer,new.subject) is distinct from
        (old.id,old.user_id,old.source,old.issuer,old.subject) then
        raise exception 'identity is immutable';
    end if;
    if not new.enabled then perform revoke_identity(new.id); end if;
    return new;
end $$;
create trigger guard_identity before update on user_identities for each row execute function guard_identity();

-- The old columns are never used to infer a local login. Keep the M2 import
-- path for UUID identities, including users provisioned by the admin binary.
create function bind_platform_user() returns trigger language plpgsql as $$
begin
    if new.issuer like 'https://%' then
        insert into user_identities(id,user_id,source,issuer,subject)
            values(new.id,new.id,'oiam',new.issuer,new.subject::text);
    end if;
    return new;
end $$;
create trigger bind_platform_user after insert on users for each row execute function bind_platform_user();
