-- 0013 P2：Issues / 举报 / 通知持久化，旧 report 迁移到 reports 后删除 feedback 表。
--
-- 依据：docs/publish-model-p2-plan.md §1（冻结契约）与 docs/api-contract.md §6。
-- 执行顺序（不可调换，契约 §1.1）：
--   1) 建 issues 系列表（issues/issue_comments/issue_labels/issue_label_links/
--      issue_assignees/issue_events）；
--   2) 建 reports、notifications；
--   3) 约束/索引/触发器：works.issues_visibility 私有不公开校验、issues 公开可见性
--      触发器、notifications 去重唯一索引；
--   4) 旧 feedback.kind='report' → reports（先迁移数据）；
--   5) drop table feedback（后删除；P1 的 0012 已删除 quality 行，P2 只有 report 数据）。
--
-- 幂等：迁移器把本文件包在一个事务里执行（backend/internal/db.Migrate 简单协议），
-- 失败整体回滚。文件内全部使用 create ... if not exists / drop ... if exists /
-- on conflict do nothing；旧 report 迁移包在“feedback 表仍存在”的 DO 块中，
-- 因此手动复跑本文件也不会因 feedback 已删除而失败。
--
-- 回滚（契约 §1.4）：原型阶段以事务回滚 + 备份恢复为主，不写 down migration。
-- 发布回滚 = 回退应用镜像 + make restore 备份；不得依赖旧 feedback 兼容路径。
-- 迁移后校验（契约 §1.3）：reports 行数 = 迁移前 feedback where kind='report' 行数；
-- feedback 表不存在。该校验由一次性 PG 迁移演练（psql 断言）与迁移日志断言执行。

-- ============================================================================
-- 1. Issues 系列
-- ============================================================================

create table if not exists issues (
    id                 text primary key,
    work_id            text not null references works(id) on delete cascade,
    number             integer not null,
    author_id          text not null references users(id) on delete cascade,
    title              text not null,
    body               text not null default '',
    state              text not null default 'open' check (state in ('open','closed')),
    state_reason       text check (state_reason in ('completed','not_planned','duplicate','invalid')),
    visibility         text not null default 'internal' check (visibility in ('public','internal')),
    locked             boolean not null default false,
    version_context_id text references work_versions(id) on delete set null,
    fixed_version_id   text references work_versions(id) on delete set null,
    hidden_at          timestamptz,
    hidden_by          text references users(id) on delete set null,
    hidden_reason      text,
    closed_by          text references users(id) on delete set null,
    closed_at          timestamptz,
    edited_at          timestamptz,
    deleted_at         timestamptz,
    created_at         timestamptz not null,
    updated_at         timestamptz not null,
    unique (work_id, number)
);
create index if not exists issues_work_state_number_idx on issues (work_id, state, number);
create index if not exists issues_work_visibility_updated_idx on issues (work_id, visibility, updated_at desc);
create index if not exists issues_author_created_idx on issues (author_id, created_at desc);
comment on table issues is 'P2 作品内 Issue：number 作品内递增；软删除保留审计；公开面由 works.visibility + works.issues_visibility + issues.visibility 三重决定。';

create table if not exists issue_comments (
    id         text primary key,
    issue_id   text not null references issues(id) on delete cascade,
    author_id  text not null references users(id) on delete cascade,
    body       text not null,
    created_at timestamptz not null,
    edited_at  timestamptz,
    deleted_at timestamptz
);
create index if not exists issue_comments_issue_created_idx on issue_comments (issue_id, created_at);
comment on table issue_comments is 'P2 Issue 评论：软删除保留审计，公开面按 Issue 可见性裁剪。';

create table if not exists issue_labels (
    id          text primary key,
    work_id     text not null references works(id) on delete cascade,
    name        text not null,
    color       text not null default 'ededed',
    description text not null default '',
    created_at  timestamptz not null,
    unique (work_id, name)
);
create unique index if not exists issue_labels_work_lower_name_idx on issue_labels (work_id, lower(name));
comment on table issue_labels is 'P2 作品级 Issue 标签（名称大小写不敏感唯一），首次读取/创建时懒初始化默认标签。';

create table if not exists issue_label_links (
    issue_id text not null references issues(id) on delete cascade,
    label_id text not null references issue_labels(id) on delete cascade,
    primary key (issue_id, label_id)
);

create table if not exists issue_assignees (
    issue_id    text not null references issues(id) on delete cascade,
    user_id     text not null references users(id) on delete cascade,
    assigned_at timestamptz not null,
    primary key (issue_id, user_id)
);
create index if not exists issue_assignees_user_idx on issue_assignees (user_id);

create table if not exists issue_events (
    id         text primary key,
    issue_id   text not null references issues(id) on delete cascade,
    actor_id   text references users(id) on delete set null,
    type       text not null,
    payload    jsonb not null default '{}'::jsonb,
    created_at timestamptz not null
);
create index if not exists issue_events_issue_created_idx on issue_events (issue_id, created_at);
comment on table issue_events is 'P2 Issue 时间线：opened/edited/closed/reopened/locked/unlocked/labeled/unlabeled/assigned/unassigned/hidden/unhidden/deleted，payload 记录前后值。';

-- ============================================================================
-- 2. 举报与通知
-- ============================================================================

create table if not exists reports (
    id              text primary key,
    work_id         text not null references works(id) on delete cascade,
    version_id      text references work_versions(id) on delete set null,
    reporter_id     text not null references users(id) on delete cascade,
    category        text not null check (category in ('illegal','malware','privacy','copyright','harassment','hate','spam','impersonation','other')),
    detail          text not null,
    status          text not null default 'open' check (status in ('open','reviewing','resolved','dismissed')),
    internal_reason text,
    resolution      text,
    handled_by      text references users(id) on delete set null,
    handled_at      timestamptz,
    created_at      timestamptz not null,
    updated_at      timestamptz not null
);
create index if not exists reports_status_created_idx on reports (status, created_at desc);
create index if not exists reports_work_created_idx on reports (work_id, created_at desc);
create index if not exists reports_reporter_created_idx on reports (reporter_id, created_at desc);
comment on table reports is 'P2 私密举报：internal_reason/handled_by 仅管理员可见，绝不进入提交者/公开/通知响应；举报不自动下架内容。';

create table if not exists notifications (
    id         text primary key,
    user_id    text not null references users(id) on delete cascade,
    type       text not null check (type in ('issue_opened','issue_commented','issue_closed','issue_assigned','takedown','restored','appeal_decided','quarantined')),
    work_id    text references works(id) on delete cascade,
    issue_id   text references issues(id) on delete cascade,
    actor_id   text references users(id) on delete set null,
    payload    jsonb not null default '{}'::jsonb,
    dedupe_key text,
    read_at    timestamptz,
    created_at timestamptz not null
);
create index if not exists notifications_user_created_idx on notifications (user_id, created_at desc);
create unique index if not exists notifications_user_dedupe_idx on notifications (user_id, dedupe_key) where dedupe_key is not null;
comment on table notifications is 'P2 站内通知：payload 白名单只含定位与公开信息；dedupe_key 冲突忽略，保证幂等重试不重复。';

-- ============================================================================
-- 3. 可见性约束与触发器
-- ============================================================================

-- 私有作品不允许公开 Issues：DB 级兜底（应用层同样校验）。
-- 与 0008 的既有约束同名，先 drop 再以 not valid + validate 组合重建；validate 在
-- 存量数据上失败会整体回滚，保证“已有私有不公开”不变量不被静默破坏。
alter table works drop constraint if exists works_issues_visibility_check;
alter table works add constraint works_issues_visibility_check
  check (visibility = 'public' or issues_visibility = 'internal') not valid;
alter table works validate constraint works_issues_visibility_check;

-- 转私时强制 issues_visibility=internal（应用层同时设置；触发器兜底直接写库）。
create or replace function yaji_works_issues_visibility_guard() returns trigger as $$
begin
  if new.visibility = 'private' then new.issues_visibility := 'internal'; end if;
  return new;
end $$ language plpgsql;
drop trigger if exists works_issues_visibility_trg on works;
create trigger works_issues_visibility_trg
  before insert or update of visibility, issues_visibility on works
  for each row execute function yaji_works_issues_visibility_guard();

-- 公开 Issue 只允许存在于公开作品（防止绕过应用直接插入公开 Issue）。
create or replace function yaji_issues_visibility_guard() returns trigger as $$
declare v text;
begin
  if new.visibility = 'public' then
    select visibility into v from works where id = new.work_id;
    if v is null or v <> 'public' then
      raise exception 'private work cannot have public issues' using errcode = '23514';
    end if;
  end if;
  return new;
end $$ language plpgsql;
drop trigger if exists issues_visibility_trg on issues;
create trigger issues_visibility_trg
  before insert or update of visibility on issues
  for each row execute function yaji_issues_visibility_guard();

-- ============================================================================
-- 4. 旧 feedback.kind='report' → reports（先迁移数据）
-- ============================================================================
--
-- 0012 已删除 quality 行（P2 没有 quality→issues 数据，Issues 编号从 1 开始），
-- 因此这里只迁移 report 行：
--   * category 统一 other（旧表无分类）；
--   * detail 由 title/expected/actual/environment 拼接并按契约截断 4000；
--   * status 映射 tracking→reviewing、resolved→resolved、dismissed→dismissed、其余 open；
--   * 保留 internal_reason；resolution/handled_by/handled_at 置空（旧表无对应数据）；
--   * id 用 'rpt_' + md5('feedback:'||旧id) 前 20 位，稳定且幂等；
--   * on conflict (id) do nothing 保证复跑不重复。
-- 整个 DO 块只在 feedback 表仍存在时执行，保证本文件可重复执行（迁移器只跑一次，
-- 但迁移演练/手工复验会直接复跑 SQL）。

do $$
declare
    expected int := 0;
    moved    int := 0;
begin
    if to_regclass('feedback') is not null then
        select count(*) into expected from feedback where kind = 'report';

        insert into reports(id,work_id,version_id,reporter_id,category,detail,status,internal_reason,resolution,handled_by,handled_at,created_at,updated_at)
        select 'rpt_' || substr(md5('feedback:' || f.id), 1, 20),
               f.work_id, f.version_id, f.reporter_id, 'other',
               left(trim(both from concat_ws(E'\n\n', f.title,
                    nullif(f.expected,''), nullif(f.actual,''), nullif(f.environment,''))), 4000),
               case f.status when 'tracking' then 'reviewing' when 'resolved' then 'resolved'
                             when 'dismissed' then 'dismissed' else 'open' end,
               f.internal_reason, null, null, null, f.created_at, f.updated_at
        from feedback f
        where f.kind = 'report'
        on conflict (id) do nothing;

        get diagnostics moved = row_count;
        raise notice 'P2 0013 旧 report 迁移：feedback report 行=%，reports 新插入=%，跳过=%', expected, moved, expected - moved;
    else
        raise notice 'P2 0013 feedback 表不存在，跳过旧 report 迁移（幂等复跑）';
    end if;
end $$;

-- ============================================================================
-- 5. 删除旧 feedback 表（后删除；P2 不再有 report 兼容路径）
-- ============================================================================

drop table if exists feedback;
