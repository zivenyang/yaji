-- 雅集复审阻塞修复迁移。兼容已有数据：只新增列/表、重建 check 约束、撤销旧票据。
-- 不得修改 0001；本文件是第一批安全修复的唯一结构变更来源。

-- 1) 预览/下载票据绑定：记录签发时的会话或访问令牌，以及作品当时可见性。
--    旧票据无法证明绑定关系，统一撤销，避免其绕过新校验。
alter table download_tickets add column if not exists session_id text references sessions(id) on delete set null;
alter table download_tickets add column if not exists access_token_id text references oauth_tokens(id) on delete set null;
alter table download_tickets add column if not exists issued_visibility text;
update download_tickets set issued_visibility = 'public' where issued_visibility is null and user_id is null;
update download_tickets set issued_visibility = 'private' where issued_visibility is null;
alter table download_tickets alter column issued_visibility set not null;
alter table download_tickets drop constraint if exists download_tickets_issued_visibility_check;
alter table download_tickets add constraint download_tickets_issued_visibility_check
    check (issued_visibility in ('private','public'));
update download_tickets set revoked_at = now() where revoked_at is null;
create index if not exists download_tickets_work_idx on download_tickets (work_id);

alter table preview_tickets add column if not exists session_id text references sessions(id) on delete set null;
alter table preview_tickets add column if not exists access_token_id text references oauth_tokens(id) on delete set null;
alter table preview_tickets add column if not exists issued_visibility text;
update preview_tickets set issued_visibility = 'public' where issued_visibility is null and user_id is null;
update preview_tickets set issued_visibility = 'private' where issued_visibility is null;
alter table preview_tickets alter column issued_visibility set not null;
alter table preview_tickets drop constraint if exists preview_tickets_issued_visibility_check;
alter table preview_tickets add constraint preview_tickets_issued_visibility_check
    check (issued_visibility in ('private','public'));
update preview_tickets set revoked_at = now() where revoked_at is null;
create index if not exists preview_tickets_work_idx on preview_tickets (work_id);

-- 2) 审批生命周期：增加 cancelled，用于转私撤销、修订变化/过期后重提的旧审批。
alter table approvals drop constraint if exists approvals_status_check;
alter table approvals add constraint approvals_status_check
    check (status in ('pending','approved','denied','expired','consumed','cancelled'));

-- 3) 幂等租约：processing_at 标记占位开始处理的时间；超时后可安全续办。
alter table idempotency_keys add column if not exists processing_at timestamptz;

-- 4) 版本原始包文件名与内容类型：用于下载响应头；旧数据为空时继续回退既有命名。
alter table work_versions add column if not exists package_filename text;
alter table work_versions add column if not exists package_content_type text;

-- 版本内容不可覆盖的语义保持不变；新增的包元数据同样不可更新。
create or replace function yaji_work_versions_immutable() returns trigger
language plpgsql as $$
begin
    if new.work_id is distinct from old.work_id
       or new.semver is distinct from old.semver
       or new.notes is distinct from old.notes
       or new.digest is distinct from old.digest
       or new.package_sha256 is distinct from old.package_sha256
       or new.format_check is distinct from old.format_check
       or new.source_type is distinct from old.source_type
       or new.source_label is distinct from old.source_label
       or new.source_url is distinct from old.source_url
       or new.source_commit is distinct from old.source_commit
       or new.source_private is distinct from old.source_private
       or new.preview_entry is distinct from old.preview_entry
       or new.files is distinct from old.files
       or new.requirements is distinct from old.requirements
       or new.dependencies is distinct from old.dependencies
       or new.yaji_manifest is distinct from old.yaji_manifest
       or new.task_spec is distinct from old.task_spec
       or new.storage_prefix is distinct from old.storage_prefix
       or new.package_filename is distinct from old.package_filename
       or new.package_content_type is distinct from old.package_content_type
    then
        raise exception 'version content is immutable';
    end if;
    if old.status = 'withdrawn' and new.status <> 'withdrawn' then
        raise exception 'withdrawn version cannot be revived';
    end if;
    if old.status = 'published' and new.status not in ('published','withdrawn') then
        raise exception 'published version cannot return to an earlier state';
    end if;
    return new;
end $$;

-- 5) 版本验证证据：记录真实执行结果，供 VersionView.evidence 读取。
--    记录成功只代表“做过/记录过”，不代表平台已验证安全或客户端兼容。
create table if not exists version_evidence (
    id               text primary key,
    work_id          text not null references works(id) on delete cascade,
    version_id       text not null references work_versions(id) on delete cascade,
    client           text not null,
    client_version   text not null default '',
    environment      text not null default '',
    task             text not null default '',
    outcome          text not null check (outcome in ('passed','failed')),
    method           text not null default '',
    recorded_by      text not null references users(id) on delete cascade,
    recorded_at      timestamptz not null
);
create index if not exists version_evidence_version_idx on version_evidence (version_id, recorded_at desc);
