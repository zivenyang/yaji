-- Keep the provenance of historical grants. A mode change retires the old
-- identity and issues a new id for the same user, issuer and opaque subject.
alter table user_identities
    add column retired_at timestamptz,
    add constraint retired_external_identity check (
        retired_at is null or (not enabled and source in ('oidc','direct'))
    ),
    drop constraint user_identities_issuer_subject_key;
create unique index user_identities_current_subject on user_identities(issuer,subject)
    where retired_at is null;

-- 0042 guard_identity still checks immutable fields and revokes all grants
-- when disabled. Never allow the historical row to become current again.
create function guard_retired_identity() returns trigger language plpgsql as $$
begin
    raise exception 'retired identity is immutable';
end $$;
create trigger guard_retired_identity before update of retired_at on user_identities
    for each row when (old.retired_at is not null) execute function guard_retired_identity();
