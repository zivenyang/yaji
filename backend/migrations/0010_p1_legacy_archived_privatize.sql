-- 雅集 P1 独立评审整改迁移（0010）。
--
-- 依据：docs/review/p1-independent-review-remediation.md（P0-03、P1-02、P1-09）。
-- 约定：
--   * 只新增本文件，不改 0001-0009；
--   * 迁移器把本文件包在事务内执行；本文件也可直接 psql -1 重复执行（幂等）。
--
-- 包含三部分：
--   1) P0-03：0008 之前的存量归档作品（kind_source='legacy' 且 archived_at 非空）从
--      「旧语义：归档后仅 owner 可见」升级为 P1「归档公开只读」时会静默重新公开。
--      本迁移保守地把这些作品转为 private（并撤销该作品未撤销的下载/预览票据），
--      由 owner 在 Studio 中手动重新公开；转换清单写入 p1_legacy_archived_privatized。
--   2) P1-09：包名墓碑表 work_slug_tombstones（删除作品后 90 天内不可复用 slug）。
--   3) P1-02：work_versions 不可变触发器允许 ready→published 同一事务内重建 manifest
--      （manifest_sha256 变化、tarball dist_sha256/dist_size/dist_format 不变）；
--      发布后 manifest 与法务字段仍不可变。

-- ============================================================================
-- 1) P0-03：存量归档作品转私有 + 撤销票据 + 转换清单
-- ============================================================================

create table if not exists p1_legacy_archived_privatized (
    work_id             text primary key,
    owner_id            text not null,
    slug                text,
    previous_visibility text not null,
    prior_archived_at   timestamptz not null,
    privatized_at       timestamptz not null
);
comment on table p1_legacy_archived_privatized is
    'P0-03 转换清单：0008 前存量归档作品升级时被转为 private 的作品（含原可见性/归档时间），供回填命令与运维复核。';

do $$
declare
    ids text[];
    converted bigint;
begin
    select array_agg(id), count(*) into ids, converted
      from works
     where kind_source = 'legacy'
       and archived_at is not null
       and visibility <> 'private';

    if ids is not null and array_length(ids, 1) > 0 then
        insert into p1_legacy_archived_privatized(work_id, owner_id, slug, previous_visibility, prior_archived_at, privatized_at)
        select id, owner_id, slug, visibility, archived_at, now()
          from works
         where id = any(ids)
        on conflict (work_id) do nothing;

        -- 撤销该作品所有未撤销的下载/预览票据：归档转私后旧票据不应继续可兑换。
        update download_tickets set revoked_at = now()
         where revoked_at is null and work_id = any(ids);
        update preview_tickets set revoked_at = now()
         where revoked_at is null and work_id = any(ids);

        update works
           set visibility = 'private',
               issues_visibility = 'internal',
               revision = revision + 1,
               updated_at = now()
         where id = any(ids);
        raise notice 'P0-03: % 个 0008 前存量归档作品已转 private 并撤销票据（清单见 p1_legacy_archived_privatized）', converted;
    else
        raise notice 'P0-03: 无需要转私的存量归档作品（幂等）';
    end if;
end $$;

-- ============================================================================
-- 2) P1-09：包名墓碑（删除作品后 90 天内 slug 不可复用；与别名 TTL 统一 90 天）
-- ============================================================================

create table if not exists work_slug_tombstones (
    owner_id   text not null references users(id) on delete cascade,
    slug       text not null,
    work_id    text,
    created_at timestamptz not null,
    expires_at timestamptz not null,
    primary key (owner_id, slug)
);
create index if not exists work_slug_tombstones_expiry_idx on work_slug_tombstones (expires_at);
comment on table work_slug_tombstones is
    'P1-09 包名墓碑：作品删除后 90 天内同 owner 不得复用该 slug；expires_at 到期后 availability 视为可用。slug 存储小写 canonical。';

-- ============================================================================
-- 3) P1-02：允许 ready→published 同事务重建 manifest（tarball 不变）
-- ============================================================================

-- 与 0008 版触发器相比只放宽一处：当版本处于 ready→published 且 dist_sha256/
-- dist_size/dist_format 均不变时，允许 manifest_sha256 变化（按最终法务重建清单）。
-- 发布后（published/quarantined/withdrawn）manifest 仍不可变；内容/状态机规则保持原样。
-- 发布 handler 必须在同一条 UPDATE 中同时设置 status='published' 与新 manifest_sha256；
-- 发布后再单独 UPDATE manifest 会被 `version dist is immutable after generated` 拒绝。
create or replace function yaji_work_versions_immutable() returns trigger
language plpgsql as $$
begin
    -- 内容字段永远不可变：改内容必须发新版本。
    if new.work_id is distinct from old.work_id
       or new.semver is distinct from old.semver
       or new.notes is distinct from old.notes
       or new.digest is distinct from old.digest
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
    then
        raise exception 'version content is immutable';
    end if;

    -- 确定性 tarball 摘要属于内容派生字段：允许既有版本做一次性回填（null -> 非空），
    -- 一旦 dist_sha256 已生成，tarball 尺寸/格式不可再改；manifest_sha256 仅允许在
    -- ready→published 的同一事务内按最终法务重建一次（P1-02），发布后仍不可变。
    if old.dist_sha256 is not null and (
           new.dist_sha256 is distinct from old.dist_sha256
           or new.dist_size is distinct from old.dist_size
           or new.dist_format is distinct from old.dist_format
           or (new.manifest_sha256 is distinct from old.manifest_sha256
               and not (old.status = 'ready' and new.status = 'published'))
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

drop trigger if exists work_versions_immutable_trg on work_versions;
create trigger work_versions_immutable_trg
    before update on work_versions
    for each row execute function yaji_work_versions_immutable();
