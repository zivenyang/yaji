-- ============================================================================
-- 0017_remote_mcp
--
-- 远程 MCP 候选：OAuth resource（RFC 8707）绑定、上传新模式（put_grant）的
-- 完成/消费协调与限用途 PUT 授权。
--
-- 约束：
--   - 只增迁移；已应用文件不改。
--   - 新列对升级前存量行保持 NULL；NULL 的语义由应用显式解释，不用默认值冒充。
--   - 不扩展旧 uploads.status 枚举；模式与完成代次用独立列表达。
-- ============================================================================

-- ---------------------------------------------------------------------------
-- 1. OAuth resource 绑定
--
-- NULL = 升级前签发的凭据，只按实例 API 资源（PublicOrigin）解释；新签发的
-- 授权码与 access/refresh token 都写入显式 canonical resource。
-- ---------------------------------------------------------------------------
alter table oauth_codes add column if not exists resource text;
alter table oauth_tokens add column if not exists resource text;

comment on column oauth_codes.resource is
    'RFC 8707 canonical resource；NULL 表示升级前的实例 API 资源';
comment on column oauth_tokens.resource is
    'RFC 8707 canonical resource；NULL 表示升级前的实例 API 资源；refresh 继承';

create index if not exists oauth_tokens_resource_idx
    on oauth_tokens (resource)
    where resource is not null;

-- ---------------------------------------------------------------------------
-- 2. 上传：模式、完成/消费协调与状态保留期限
-- ---------------------------------------------------------------------------
alter table uploads add column if not exists transfer_mode text;
alter table uploads add column if not exists completion_id text;
alter table uploads add column if not exists completion_expires_at timestamptz;
alter table uploads add column if not exists completed_sha256 text;
alter table uploads add column if not exists completed_size bigint;
alter table uploads add column if not exists consumed_version_id text references work_versions(id) on delete set null;
alter table uploads add column if not exists consumed_at timestamptz;
alter table uploads add column if not exists consume_operation_id text;
alter table uploads add column if not exists state_expires_at timestamptz;
alter table uploads add column if not exists client_id text;
alter table uploads add column if not exists family_id text;
alter table uploads add column if not exists resource text;

alter table uploads drop constraint if exists uploads_transfer_mode_check;
alter table uploads add constraint uploads_transfer_mode_check
    check (transfer_mode is null or transfer_mode in ('legacy', 'put_grant'));

comment on column uploads.transfer_mode is
    '新建会话显式写入 legacy|put_grant；NULL 仅表示升级前存量行（按旧规则归类）';
comment on column uploads.completion_id is
    '一次 complete 赢得的有期限完成代次；迟到代次不能覆盖、登记或删除赢家对象';
comment on column uploads.consumed_version_id is
    'uploadId 被一次性消费后创建的版本；用于原键重放的终态回执';
comment on column uploads.consume_operation_id is
    '消费/建版操作 ID；与版本、used 状态同事务提交';
comment on column uploads.state_expires_at is
    '终态回执索引的明确保留期限；到期后运维清理，不缩短既有操作/幂等语义';
comment on column uploads.client_id is
    'put_grant 会话绑定的 OAuth 客户端；控制面操作必须来自同一客户端';
comment on column uploads.family_id is
    'put_grant 会话绑定的 OAuth 授权族；正常 refresh 可续同族，不绑单次 access token';
comment on column uploads.resource is
    'put_grant 会话绑定的 canonical OAuth resource（/mcp）';

create index if not exists uploads_mode_idx on uploads (transfer_mode);
create index if not exists uploads_state_expiry_idx on uploads (state_expires_at)
    where state_expires_at is not null;

-- ---------------------------------------------------------------------------
-- 3. 新模式暂存槽位（与旧 upload_parts 分开，旧模式行为不变）
--
-- 每个槽位同一时刻只保留一个可读引用；写入方使用不可复用对象 key，替换引用
-- 而不是覆写正在被读的对象。complete 冻结清单后不再接受槽位写入。
-- ---------------------------------------------------------------------------
create table if not exists upload_slots (
    upload_id   text not null references uploads(id) on delete cascade,
    part_no     bigint not null check (part_no >= 0),
    size        bigint not null check (size > 0),
    sha256      text not null,
    storage_key text not null,
    grant_id    text,
    created_at  timestamptz not null,
    primary key (upload_id, part_no)
);

comment on table upload_slots is
    'put_grant 模式已验收字节槽位；part_no=0 表示整包单槽，part_no>=1 表示分片';

-- ---------------------------------------------------------------------------
-- 4. 限用途 PUT 授权
--
-- 凭据只存 SHA-256；绑定签发 access token、OAuth 客户端/授权族、雅集资源、
-- 上传会话、方法、目标槽位、精确大小与摘要。同一目标最多一个当前授权。
-- ---------------------------------------------------------------------------
create table if not exists upload_grants (
    id              text primary key,
    token_hash      text not null unique,
    upload_id       text not null references uploads(id) on delete cascade,
    owner_id        text not null references users(id) on delete cascade,
    user_id         text not null references users(id) on delete cascade,
    client_id       text not null,
    access_token_id text not null references oauth_tokens(id) on delete cascade,
    resource        text not null,
    target          text not null check (target in ('single', 'part')),
    part_no         bigint not null default 0 check (part_no >= 0),
    method          text not null default 'PUT' check (method = 'PUT'),
    expected_size   bigint not null check (expected_size > 0),
    expected_sha256 text not null,
    expires_at      timestamptz not null,
    created_at      timestamptz not null,
    revoked_at      timestamptz,
    consumed_at     timestamptz
);

comment on table upload_grants is
    '同源限用途字节授权；不是 OAuth access token，不给任何控制面权限';

create unique index if not exists upload_grants_current_target_idx
    on upload_grants (upload_id, target, part_no)
    where revoked_at is null and consumed_at is null;
create index if not exists upload_grants_expiry_idx
    on upload_grants (expires_at)
    where revoked_at is null and consumed_at is null;
create index if not exists upload_grants_upload_idx on upload_grants (upload_id);

-- ---------------------------------------------------------------------------
-- 5. 暂存对象责任台账：写入前登记 key，删除成功才销账；进程退出/删除失败
--    留下的对象可被有界复扫清除，key 永不复用。
-- ---------------------------------------------------------------------------
create table if not exists upload_orphan_objects (
    key             text primary key,
    upload_id       text not null,
    created_at      timestamptz not null,
    attempts        int not null default 0,
    next_attempt_at timestamptz not null,
    last_error      text
);

comment on table upload_orphan_objects is
    '上传暂存对象责任台账；不挂外键，upload 行清理后仍可复扫删除对象';

create index if not exists upload_orphan_objects_due_idx
    on upload_orphan_objects (next_attempt_at);

-- ---------------------------------------------------------------------------
-- 6. 通知事务性待投递（Issue resolve 与业务终态同事务登记；失败可重试）
-- ---------------------------------------------------------------------------
create table if not exists notification_outbox (
    id              text primary key,
    user_id         text not null references users(id) on delete cascade,
    type            text not null,
    work_id         text,
    issue_id        text,
    actor_id        text,
    payload         jsonb not null default '{}'::jsonb,
    dedupe_key      text not null,
    status          text not null default 'pending' check (status in ('pending', 'sent', 'failed')),
    attempts        int not null default 0,
    next_attempt_at timestamptz not null default now(),
    last_error      text,
    created_at      timestamptz not null,
    sent_at         timestamptz
);

comment on table notification_outbox is
    '站内通知事务性待投递：与领域终态同事务登记，投递幂等（复用 notifications.dedupe_key），失败可重试';

create unique index if not exists notification_outbox_user_dedupe_idx
    on notification_outbox (user_id, dedupe_key);

create index if not exists notification_outbox_due_idx
    on notification_outbox (next_attempt_at)
    where status in ('pending', 'failed');

-- ---------------------------------------------------------------------------
-- 7. 角色/状态变更时持久撤销既有凭据
--
-- 授权撤销必须在权限变更时落库，而不是等下一次请求再发现。触发器覆盖
-- 应用内停用与运维直接 SQL 改角色/状态：降级、停用或管理员角色撤去都撤销
-- 该用户全部会话、OAuth access/refresh 与未消费授权码；重新升权/启用不会
-- 复活旧 access/refresh/授权码，必须重新完成 OAuth 同意。
-- ---------------------------------------------------------------------------
create or replace function yaji_revoke_credentials_on_role_change() returns trigger language plpgsql as $$
begin
    -- 只在权限实际撤去/账号停用时撤销；保留普通升权/启用会话。
    if (old.role = 'admin' and new.role <> 'admin')
       or (old.status = 'active' and new.status <> 'active') then
        update sessions set revoked_at = now()
            where user_id = new.id and revoked_at is null;
        update oauth_tokens set revoked_at = now()
            where user_id = new.id and revoked_at is null;
        update oauth_codes set consumed_at = now()
            where user_id = new.id and consumed_at is null;
    end if;
    return new;
end $$;

comment on function yaji_revoke_credentials_on_role_change() is
    '角色/状态变更时持久撤销会话/OAuth token/未消费授权码，防止重新升权复活旧权限';

drop trigger if exists yaji_users_role_or_status_revoke on users;
create trigger yaji_users_role_or_status_revoke
    after update of role, status on users
    for each row execute function yaji_revoke_credentials_on_role_change();
