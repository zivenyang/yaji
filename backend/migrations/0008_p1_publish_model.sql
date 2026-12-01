-- 雅集 P1 发布治理模型迁移（0008）。
--
-- 依据：docs/publish-model-redesign.md v1.5 §4 / §7.2、docs/publish-model-p1-plan.md §5。
-- 约定：
--   * 只新增本文件，不改 0001-0007 历史迁移；
--   * 必须可在空库执行，也必须可重复执行；约束/索引使用 if not exists 与
--     drop constraint if exists + add constraint 组合保证幂等；
--   * 迁移器会把本文件包在一个事务里执行；直接用 psql 复验时请加 -1（单事务）。
-- 本文件只做可以在 SQL 内安全完成的回填：prerelease、issues_visibility、旧审批清理。
-- slug 拼音回填、default/latest 指针、kind/doc_subtype 修正、license/copyright 快照、
-- 旧版本 tarball/manifest 生成与旧对象清理属于 P1-02 存量回填任务（§4.12 步骤 2-4），
-- 本迁移只把列与默认值准备好，不写死半成品数据。

-- ============================================================================
-- 0. 旧审批清理：默认放行后首次公开不再走审批，旧 pending 审批直接删除
--    （manual 模式下新的 work.publish 审批会重新创建；version.withdraw 审批路径移除）。
--    只在首次执行时清理，用旧 recommended_version_id 列是否存在作为“首次”标记，
--    避免重复执行本文件时误删迁移后新产生的 manual 审批。
-- ============================================================================

do $$
begin
    if exists (
        select 1 from information_schema.columns
        where table_schema = current_schema()
          and table_name = 'works'
          and column_name = 'recommended_version_id'
    ) then
        delete from approvals
         where status = 'pending'
           and action in ('work.publish','version.withdraw');
    end if;
end $$;

-- ============================================================================
-- 1. works：治理状态、Issues 设置、下载开关、包名、默认/最新指针、累计计数
-- ============================================================================

-- 首个版本被识别前 kind 允许为空（pending）；已有作品保持原值。
alter table works alter column kind drop not null;

alter table works add column if not exists kind_source text not null default 'legacy';
alter table works add column if not exists kind_confidence text not null default 'high';
alter table works add column if not exists doc_subtype text;
alter table works add column if not exists legal_defaults jsonb not null default '{}'::jsonb;
alter table works add column if not exists moderation_state text not null default 'clear';
alter table works add column if not exists taken_down_at timestamptz;
alter table works add column if not exists takedown_action_id text;
alter table works add column if not exists issues_enabled boolean not null default true;
alter table works add column if not exists allow_download boolean not null default true;
alter table works add column if not exists show_install_count boolean not null default true;
alter table works add column if not exists slug text;
alter table works add column if not exists slug_locked_at timestamptz;
alter table works add column if not exists default_version_id text;
alter table works add column if not exists latest_version_id text;
alter table works add column if not exists view_count bigint not null default 0;
alter table works add column if not exists install_count bigint not null default 0;

comment on column works.kind_source is '类型来源：auto/manifest/user/legacy；已有作品回填 legacy。';
comment on column works.kind_confidence is '类型识别置信度：high/medium/low。';
comment on column works.doc_subtype is '仅 kind=doc 使用：single/collection。';
comment on column works.legal_defaults is '作品级版权/协议默认值，只用于预填新版本，不改变历史版本。';
comment on column works.moderation_state is '作品级治理状态：clear/taken_down；下架覆盖可见性与归档。';
comment on column works.slug is 'owner 作用域内的包名 slug；P1-02 回填拼音与去重后再置 not null。';
comment on column works.default_version_id is '已发布正式版中 SemVer 最高的版本；无正式版为 null，由服务端维护。';
comment on column works.latest_version_id is '已发布版本中 SemVer 最高的版本（可能是预发布），由服务端维护。';

-- 回填：先按可见性推导 Issues 可见性（公开作品 public、私有作品 internal），再补跨列约束。
-- 只在首次执行（列还不存在）时加列并回填，避免重复执行覆盖迁移后作者改过的设置。
do $$
begin
    if not exists (
        select 1 from information_schema.columns
        where table_schema = current_schema()
          and table_name = 'works'
          and column_name = 'issues_visibility'
    ) then
        alter table works add column issues_visibility text not null default 'internal';
        update works set issues_visibility = 'public' where visibility = 'public';
    end if;
end $$;
comment on column works.issues_visibility is 'Issues 可见性：public/internal；私有作品不允许公开 Issues。';

-- 状态值与跨列约束。drop + add 保证重复执行不报错。
alter table works drop constraint if exists works_kind_source_check;
alter table works add constraint works_kind_source_check
    check (kind_source in ('auto','manifest','user','legacy'));
alter table works drop constraint if exists works_kind_confidence_check;
alter table works add constraint works_kind_confidence_check
    check (kind_confidence in ('high','medium','low'));
alter table works drop constraint if exists works_doc_subtype_check;
alter table works add constraint works_doc_subtype_check
    check (doc_subtype is null or doc_subtype in ('single','collection'));
alter table works drop constraint if exists works_moderation_state_check;
alter table works add constraint works_moderation_state_check
    check (moderation_state in ('clear','taken_down'));
alter table works drop constraint if exists works_issues_visibility_check;
alter table works add constraint works_issues_visibility_check
    check (visibility = 'public' or issues_visibility = 'internal');
alter table works drop constraint if exists works_legal_defaults_check;
alter table works add constraint works_legal_defaults_check
    check (jsonb_typeof(legal_defaults) = 'object');
alter table works drop constraint if exists works_counter_nonnegative_check;
alter table works add constraint works_counter_nonnegative_check
    check (view_count >= 0 and install_count >= 0);

-- 删除旧推荐版本指针（不保留兼容读/双写），改由 default/latest 两个只读指针表达。
alter table works drop constraint if exists works_recommended_version_fk;
alter table works drop column if exists recommended_version_id;

-- 两个指针的外键：指向本作品的版本由应用保证；版本删除时置空。
alter table works drop constraint if exists works_default_version_fk;
alter table works add constraint works_default_version_fk
    foreign key (default_version_id) references work_versions(id) on delete set null;
alter table works drop constraint if exists works_latest_version_fk;
alter table works add constraint works_latest_version_fk
    foreign key (latest_version_id) references work_versions(id) on delete set null;

-- 包名：owner 作用域 + 大小写不敏感唯一。slug 允许为 null（P1-02 回填前），
-- 唯一索引允许多个 null，不会阻塞迁移中间态。
create unique index if not exists works_owner_slug_key on works (owner_id, lower(slug));

-- 占位函数：只对 ASCII 标题安全（中文标题必须由 P1-02 离线拼音回填处理，
-- 直接调用本函数会得到空 slug，禁止用于中文）。本迁移不调用它，仅供回填脚本复用。
create or replace function yaji_p1_ascii_slug(input text) returns text
language sql immutable as $$
    select nullif(
        trim(both '-' from left(regexp_replace(lower(coalesce(input, '')), '[^a-z0-9]+', '-', 'g'), 64)),
        ''
    )
$$;

-- 发现流 / 我的作品 / 指针关联索引。
create index if not exists works_discovery_idx
    on works (moderation_state, visibility, archived_at, published_at desc);
create index if not exists works_default_version_idx on works (default_version_id);
create index if not exists works_owner_updated_idx on works (owner_id, updated_at desc);

-- ============================================================================
-- 2. work_versions：预发布、法务快照、扫描结果、确定性 tarball 摘要
-- ============================================================================

-- 预发布标记：既有版本按 SemVer 预发布后缀（-rc.1 等）回填；其余保持正式版。
-- 只在首次执行（列不存在）时加列并回填，避免重复执行覆盖作者迁移后改过的标记。
do $$
begin
    if not exists (
        select 1 from information_schema.columns
        where table_schema = current_schema()
          and table_name = 'work_versions'
          and column_name = 'prerelease'
    ) then
        alter table work_versions add column prerelease boolean not null default false;
        update work_versions set prerelease = true
         where semver ~ '^[vV]?[0-9]+\.[0-9]+\.[0-9]+-';
    end if;
end $$;
comment on column work_versions.prerelease is '预发布标记：属于发布元数据，可在创建/发布后修改，不参与内容不可变校验。';

alter table work_versions add column if not exists license jsonb not null default '{"kind":"unspecified"}'::jsonb;
alter table work_versions add column if not exists license_source text not null default 'legacy';
alter table work_versions add column if not exists copyright jsonb not null default '{}'::jsonb;
alter table work_versions add column if not exists legal_detection jsonb not null default '{}'::jsonb;
alter table work_versions add column if not exists dist_sha256 text;
alter table work_versions add column if not exists dist_size bigint;
alter table work_versions add column if not exists manifest_sha256 text;
alter table work_versions add column if not exists dist_format text not null default 'tgz-v1';
alter table work_versions add column if not exists scan_state text not null default 'passed';
alter table work_versions add column if not exists scan_findings jsonb not null default '[]'::jsonb;
alter table work_versions add column if not exists scanned_at timestamptz;

comment on column work_versions.license is '版本级协议快照：{kind:spdx|custom|all-rights-reserved|unspecified,...}；发布后不可变。';
comment on column work_versions.license_source is '协议声明来源：user/detected/manifest/default/legacy；user 表示作者手动确认。';
comment on column work_versions.copyright is '版本级版权快照：{holder,years,notice,files}；发布后不可变。';
comment on column work_versions.legal_detection is '自动发现证据与置信度，仅所有者/Agent 可见；发布后不可变。';
comment on column work_versions.dist_sha256 is '确定性 tarball 的 SHA-256（与 digest 文件清单摘要不同）。';
comment on column work_versions.dist_size is '确定性 tarball 字节数。';
comment on column work_versions.manifest_sha256 is '版本清单 yaji/package-manifest/v1 的 SHA-256。';
comment on column work_versions.dist_format is 'tarball 生成工具格式版本，工具变更时递增，避免静默改变 dist_sha256。';
comment on column work_versions.scan_state is '最新扫描汇总：pending/passed/warned/blocked/quarantined。';
comment on column work_versions.scan_findings is '最新扫描明细 JSON 数组；历史扫描记录后续独立表维护。';

-- 版本不可变触发器：删除旧列引用；发布后法务字段不可变；
-- 允许 published -> quarantined -> published/withdrawn 的状态流转，且不阻止 prerelease 变化。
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

    -- 确定性 tarball 摘要属于内容派生字段：允许 P1-02 对既有版本做一次性回填
    -- （null -> 非空），但一旦 dist_sha256 已生成，四个字段都不可再改，
    -- 避免同一版本对外分发包静默漂移。
    if old.dist_sha256 is not null and (
           new.dist_sha256 is distinct from old.dist_sha256
           or new.dist_size is distinct from old.dist_size
           or new.manifest_sha256 is distinct from old.manifest_sha256
           or new.dist_format is distinct from old.dist_format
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

-- 回填见本节开头的 prerelease DO 块。

-- 版本状态新增 quarantined（隔离）。
alter table work_versions drop constraint if exists work_versions_status_check;
alter table work_versions add constraint work_versions_status_check
    check (status in ('draft','validating','ready','published','withdrawn','quarantined'));

-- 新列的状态值 / JSONB 形状约束。
alter table work_versions drop constraint if exists work_versions_license_source_check;
alter table work_versions add constraint work_versions_license_source_check
    check (license_source in ('user','detected','manifest','default','legacy'));
alter table work_versions drop constraint if exists work_versions_scan_state_check;
alter table work_versions add constraint work_versions_scan_state_check
    check (scan_state in ('pending','passed','warned','blocked','quarantined'));
alter table work_versions drop constraint if exists work_versions_license_check;
alter table work_versions add constraint work_versions_license_check
    check (jsonb_typeof(license) = 'object'
           and license ? 'kind'
           and license->>'kind' in ('spdx','custom','all-rights-reserved','unspecified'));
alter table work_versions drop constraint if exists work_versions_copyright_check;
alter table work_versions add constraint work_versions_copyright_check
    check (jsonb_typeof(copyright) = 'object');
alter table work_versions drop constraint if exists work_versions_legal_detection_check;
alter table work_versions add constraint work_versions_legal_detection_check
    check (jsonb_typeof(legal_detection) = 'object');
alter table work_versions drop constraint if exists work_versions_scan_findings_check;
alter table work_versions add constraint work_versions_scan_findings_check
    check (jsonb_typeof(scan_findings) = 'array');
alter table work_versions drop constraint if exists work_versions_dist_size_check;
alter table work_versions add constraint work_versions_dist_size_check
    check (dist_size is null or dist_size >= 0);

-- 默认/最新版本计算：按 work + status + prerelease 过滤后按发布时间取候选。
create index if not exists work_versions_default_idx
    on work_versions (work_id, status, prerelease, published_at desc);

-- 删除旧包字段：原始上传只作临时输入，对外分发统一走确定性 tarball（§4.2/§7）。
alter table work_versions drop column if exists package_sha256;
alter table work_versions drop column if exists package_filename;
alter table work_versions drop column if exists package_content_type;
alter table work_versions drop column if exists storage_prefix;

-- ============================================================================
-- 3. bookmarks：作品级收藏，删除版本绑定
-- ============================================================================

alter table bookmarks drop column if exists version_id;
create index if not exists bookmarks_user_created_idx on bookmarks (user_id, created_at desc);

-- ============================================================================
-- 5. blobs：内容寻址对象元数据
-- ============================================================================

create table if not exists blobs (
    sha256       text primary key,
    size         bigint not null check (size >= 0),
    content_type text not null default 'application/octet-stream',
    ref_count    integer not null default 0 check (ref_count >= 0),
    created_at   timestamptz not null
);
comment on table blobs is '内容寻址对象：物理 key=blobs/sha256/<aa>/<bb>/<sha256>；只做去重/引用计数/清理，不存业务可见性。';
create index if not exists blobs_unreferenced_idx on blobs (created_at) where ref_count = 0;

-- ============================================================================
-- 6. uploads 扩展 + upload_parts（单文件/分片上传）
-- ============================================================================

alter table uploads add column if not exists mode text not null default 'single';
alter table uploads add column if not exists part_size bigint;
alter table uploads add column if not exists part_count integer;

comment on column uploads.mode is '上传模式：single（单文件 PUT）或 multipart（分片/续传）。';
comment on column uploads.part_size is '分片大小（字节），仅 multipart 使用。';
comment on column uploads.part_count is '分片数量，仅 multipart 使用。';

alter table uploads drop constraint if exists uploads_mode_check;
alter table uploads add constraint uploads_mode_check
    check (mode in ('single','multipart'));
alter table uploads drop constraint if exists uploads_multipart_check;
alter table uploads add constraint uploads_multipart_check
    check (mode <> 'multipart'
           or (part_size is not null and part_size > 0
               and part_count is not null and part_count > 0));

create table if not exists upload_parts (
    upload_id   text not null references uploads(id) on delete cascade,
    part_no     integer not null check (part_no > 0),
    size        bigint not null check (size >= 0),
    sha256      text not null,
    storage_key text not null,
    uploaded_at timestamptz not null,
    primary key (upload_id, part_no)
);
comment on table upload_parts is '分片上传的已收分片；完整性与连续性在 complete 时校验，原始分片不长期保留。';

-- ============================================================================
-- 7. work_slug_aliases：迁移/安全改名的旧包名重定向
-- ============================================================================

-- 设计稿写作 primary key (owner_id, lower(old_slug))；PostgreSQL 主键不能使用表达式，
-- 这里用唯一表达式索引实现同一语义。
create table if not exists work_slug_aliases (
    owner_id   text not null references users(id) on delete cascade,
    old_slug   text not null,
    work_id    text not null references works(id) on delete cascade,
    created_at timestamptz not null,
    expires_at timestamptz not null
);
create unique index if not exists work_slug_aliases_key
    on work_slug_aliases (owner_id, lower(old_slug));
create index if not exists work_slug_aliases_work_idx on work_slug_aliases (work_id);
comment on table work_slug_aliases is '旧包名到作品的临时重定向；正常发布不允许改名，只用于迁移/安全改名。';

-- ============================================================================
-- 8. 治理动作与申诉
-- ============================================================================

create table if not exists work_moderation_actions (
    id              text primary key,
    work_id         text not null references works(id) on delete cascade,
    version_id      text references work_versions(id) on delete set null,
    scope           text not null check (scope in ('work','version')),
    action          text not null check (action in ('takedown','restore','quarantine','restore_version')),
    category        text not null default '',
    reason_internal text not null default '',
    reason_public   text not null default '',
    actor_id        text not null references users(id) on delete cascade,
    created_at      timestamptz not null,
    revoked_at      timestamptz,
    revoked_by      text references users(id) on delete set null
);
-- 组合约束：作品级动作不绑定版本，版本级动作必须绑定版本；只约束明显非法的组合。
alter table work_moderation_actions drop constraint if exists work_moderation_actions_scope_action_check;
alter table work_moderation_actions add constraint work_moderation_actions_scope_action_check
    check (
        (scope = 'work' and version_id is null and action in ('takedown','restore'))
        or (scope = 'version' and version_id is not null and action in ('quarantine','restore_version'))
    );
-- 审计完整性：所有处置都必须有内部理由；下架/隔离还必须带违规分类。
alter table work_moderation_actions drop constraint if exists work_moderation_actions_reason_check;
alter table work_moderation_actions add constraint work_moderation_actions_reason_check
    check (
        btrim(reason_internal) <> ''
        and (action in ('restore','restore_version') or btrim(category) <> '')
    );
create index if not exists work_moderation_actions_work_idx
    on work_moderation_actions (work_id, created_at desc);
create index if not exists work_moderation_actions_active_idx
    on work_moderation_actions (work_id) where revoked_at is null;
comment on table work_moderation_actions is '下架/恢复/隔离审计事实；works.takedown_action_id 指向当前生效的作品级下架动作。';

create table if not exists work_appeals (
    id              text primary key,
    work_id         text not null references works(id) on delete cascade,
    action_id       text not null references work_moderation_actions(id) on delete cascade,
    owner_id        text not null references users(id) on delete cascade,
    message         text not null,
    status          text not null default 'open' check (status in ('open','accepted','rejected')),
    decision_reason text,
    decided_by      text references users(id) on delete set null,
    decided_at      timestamptz,
    created_at      timestamptz not null
);
create index if not exists work_appeals_work_idx on work_appeals (work_id, created_at desc);
create index if not exists work_appeals_status_idx on work_appeals (status, created_at);
comment on table work_appeals is '所有者对下架/隔离的申诉；管理员受理不自动恢复作品，恢复走治理动作并留审计。';

-- 作品级下架动作指针；动作删除时置空，以 action 状态与审计为准。
alter table works drop constraint if exists works_takedown_action_fk;
alter table works add constraint works_takedown_action_fk
    foreign key (takedown_action_id) references work_moderation_actions(id) on delete set null;

-- ============================================================================
-- 9. 原始统计事件与去重（P1 只采集，不做日聚合/看板）
-- ============================================================================

create table if not exists analytics_events (
    id          text primary key,
    work_id     text not null references works(id) on delete cascade,
    version_id  text references work_versions(id) on delete cascade,
    event_type  text not null,
    visitor_key text not null,
    actor_id    text references users(id) on delete set null,
    source      text not null default '',
    occurred_at timestamptz not null
);
create index if not exists analytics_events_work_idx
    on analytics_events (work_id, occurred_at desc);
create index if not exists analytics_events_occurred_idx on analytics_events (occurred_at);
comment on table analytics_events is '原始事件（保留 30 天）：work.view/version.preview/version.install/work.fork 等；不含原始 IP/UA/Cookie。';

-- 去重键：bucket_key 表达去重窗口，浏览用 30 分钟槽（YYYY-MM-DDTHH:MM 向下取整），
-- 预览/安装/Fork 用日期；bucket_date 保留用于按天清理。
create table if not exists analytics_seen (
    visitor_key text not null,
    work_id     text not null references works(id) on delete cascade,
    event_type  text not null,
    version_id  text not null default '',
    bucket_key  text not null default '',
    bucket_date date not null,
    primary key (visitor_key, work_id, event_type, version_id, bucket_key)
);
create index if not exists analytics_seen_bucket_idx on analytics_seen (bucket_date);
comment on table analytics_seen is '事件去重表：insert ... on conflict do nothing，rows affected 判断是否首次；bucket_key 为 30 分钟槽或日期，按 bucket_date 清理。';
