-- 新的发布契约。未结构化的旧声明无法证明目标版本或创作关系，不能转换为可执行声明。
alter table work_versions
    drop column dependencies,
    drop column task_spec,
    add column profile jsonb not null default '{}' check (jsonb_typeof(profile) = 'object'),
    add column relations jsonb check (jsonb_typeof(relations) = 'array' and jsonb_array_length(relations) <= 30);

-- 源版本删除时关系一起删除。目标删除后保留不可解析的固定引用，不能换一个同名目标。
create index version_relations_incoming on work_versions using gin(relations jsonb_path_ops) where status='published';
create index version_capability_work on work_versions(work_id) where status='published' and profile ? 'capability';

create or replace function yaji_work_versions_immutable() returns trigger
language plpgsql as $$
begin
    -- 内容字节/文件清单/派生摘要始终不可改；草稿元数据在下一段单独放行。
    if new.work_id is distinct from old.work_id
       or new.digest is distinct from old.digest
       or new.format_check is distinct from old.format_check
       or new.files is distinct from old.files
       or new.requirements is distinct from old.requirements
       or new.relations is distinct from old.relations
       or new.profile is distinct from old.profile
       or new.supersedes_version_id is distinct from old.supersedes_version_id
    then
        raise exception 'version content is immutable';
    end if;

    -- 草稿元数据仅允许 ready → ready（同一草稿）修改；发布后不可改。
    if not (old.status = 'ready' and new.status = 'ready') then
        if new.semver is distinct from old.semver
           or new.notes is distinct from old.notes
           or new.preview_entry is distinct from old.preview_entry
           or new.yaji_manifest is distinct from old.yaji_manifest
        then
            raise exception 'version content is immutable';
        end if;
    end if;

    -- 来源字段只在 ready 阶段可编辑；发布/隔离/撤回后不可变。
    if old.status <> 'ready' and (
           new.source_type is distinct from old.source_type
        or new.source_label is distinct from old.source_label
        or new.source_url is distinct from old.source_url
        or new.source_commit is distinct from old.source_commit
        or new.source_private is distinct from old.source_private
        or new.source_provider is distinct from old.source_provider
        or new.source_ref is distinct from old.source_ref
        or new.source_path is distinct from old.source_path
        or new.source_author is distinct from old.source_author
        or new.source_retrieved_at is distinct from old.source_retrieved_at
    ) then
        raise exception 'version source fields are immutable after publish';
    end if;

    if old.license_confirmation is not null
       and new.license_confirmation is distinct from old.license_confirmation
    then
        raise exception 'license confirmation is append-only';
    end if;
    if old.license_confirmation_required <> new.license_confirmation_required then
        raise exception 'license confirmation requirement is immutable';
    end if;

    -- 确定性 tarball 摘要属于内容派生字段：允许既有版本做一次性回填（null -> 非空），
    -- 一旦 dist_sha256 已生成，tarball 尺寸/格式不可再改；manifest_sha256 允许
    -- ready→ready（草稿改版本号后重建）与 ready→published（发布时按最终法务重建）。
    if old.dist_sha256 is not null and (
           new.dist_sha256 is distinct from old.dist_sha256
           or new.dist_size is distinct from old.dist_size
           or new.dist_format is distinct from old.dist_format
           or (new.manifest_sha256 is distinct from old.manifest_sha256
               and not (old.status = 'ready' and new.status in ('ready','published')))
       )
    then
        raise exception 'version dist is immutable after generated';
    end if;

    -- 法务快照在 ready 阶段可写（发布同批确认），发布（含隔离、撤回）后不可变。
    if old.status in ('published','quarantined','withdrawn')
       and (new.license is distinct from old.license
            or new.license_source is distinct from old.license_source
            or new.copyright is distinct from old.copyright
            or new.legal_detection is distinct from old.legal_detection)
    then
        raise exception 'version legal fields are immutable after publish';
    end if;

    -- 状态机：已撤回不可复活；已发布只能隔离或撤回；隔离只能恢复或撤回。
    if old.status = 'withdrawn' and new.status <> 'withdrawn' then
        raise exception 'withdrawn version cannot be revived';
    end if;
    if old.status = 'published' and new.status not in ('published','withdrawn','quarantined') then
        raise exception 'published version cannot return to an earlier state';
    end if;
    if old.status = 'quarantined' and new.status not in ('published','withdrawn') then
        raise exception 'quarantined version can only be restored or withdrawn';
    end if;
    return new;
end $$;
