-- LDAP 身份绑定：身份按“目录实例标识 + 稳定条目 ID”识别。
-- 旧表只有 unique(provider, subject)，无法区分两个目录实例中相同的条目 ID；
-- 本迁移改为 unique(provider, directory, subject)。本地身份 directory 为空串。
alter table identities add column if not exists directory text not null default '';
alter table identities add column if not exists username_hint text not null default '';
alter table identities add column if not exists last_login_at timestamptz;

alter table identities drop constraint if exists identities_provider_subject_key;
create unique index if not exists identities_provider_directory_subject_key
    on identities (provider, directory, subject);
create index if not exists identities_provider_directory_idx
    on identities (provider, directory);
