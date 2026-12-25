-- M4 decision IDs belong to a writer and a resource, not to the whole site.
alter table reviewed_steps drop constraint reviewed_steps_pkey,
    add primary key(route,business_key);
create index on reviewed_steps(business_key);

-- One frozen Q per stream. An endpoint change requires a new instance.
create table m5_streams (
    stream text primary key, mode text not null check(mode in ('central','direct')),
    issuer text not null, instance_id text not null, resource text not null,
    endpoints_hash text not null, issuer_kids text[] not null default '{}', received bigint not null default 0,
    head bigint not null default 0, blocked boolean not null default false,
    checked_at timestamptz, attempted_at timestamptz,
    check (received>=0 and head>=received),
    unique(issuer,instance_id), unique(issuer,resource)
);
create table m5_registrations (
    route text primary key, stream text not null references m5_streams,
    client_id text not null, label text not null, profile text not null check(profile='yaji-read-1'),
    scope text not null check(scope='yaji:read'), fingerprint text not null,
    key_ids text[] not null, enabled boolean not null default false,
    suspended boolean not null default false, epoch bigint not null default 1,
    valid_after timestamptz not null default '-infinity',
    unique(stream,client_id), unique(stream,route)
);
create table m5_key_uses (
    digest text primary key, purpose text not null
);
create table m5_events (
    stream text references m5_streams, seq bigint not null check(seq>0),
    event_id text not null, jti_hash text not null,
    primary key(stream,seq), unique(stream,event_id)
);
create index on m5_events(stream,jti_hash);
create table m5_proofs (
    stream text references m5_streams, purpose text check(purpose in ('client','user')),
    issuer text not null, jti_hash text not null, consumed_at timestamptz not null default clock_timestamp(),
    primary key(stream,purpose,issuer,jti_hash)
);
create table m5_tokens (
    token_hash text primary key, stream text not null, route text not null, epoch bigint not null,
    user_id text not null, identity_id text not null, jti_hash text not null,
    claims jsonb not null check(claims->>'version'='m5-read-1' and claims->>'scope'='yaji:read'),
    created_at timestamptz not null default clock_timestamp(), expires_at timestamptz not null, revoked_at timestamptz,
    check(expires_at<=created_at+interval '60 seconds'), unique(stream,jti_hash),
    foreign key(stream,route) references m5_registrations(stream,route),
    foreign key(identity_id,user_id) references user_identities(id,user_id) on delete cascade
);
create index on m5_tokens(identity_id);
create index on m5_tokens(user_id);
create index on m5_tokens(route) where revoked_at is null;
create index on m5_tokens(expires_at);

-- Keep the fence even after unbinding/rebinding or reactivating a member.
alter table user_identities add column m5_after timestamptz not null default '-infinity';
create function revoke_m5_tokens() returns trigger language plpgsql as $$
begin
    if tg_table_name='users' then
        update user_identities set m5_after=clock_timestamp()+interval '2 seconds' where user_id=new.id;
        update m5_tokens set revoked_at=now() where user_id=new.id and revoked_at is null;
    else
        new.m5_after=clock_timestamp()+interval '2 seconds';
        update m5_tokens set revoked_at=now() where identity_id=new.id and revoked_at is null;
    end if;
    return new;
end $$;
create trigger revoke_m5_member after update of role,status,issuer,subject on users
    for each row when ((old.role,old.status,old.issuer,old.subject) is distinct from (new.role,new.status,new.issuer,new.subject))
    execute function revoke_m5_tokens();
create trigger revoke_m5_binding before update of enabled,retired_at on user_identities
    for each row when ((old.enabled,old.retired_at) is distinct from (new.enabled,new.retired_at))
    execute function revoke_m5_tokens();
