-- D3 恢复后授权撤销（远程 MCP 候选 head=0017）
--
-- 目的：备份恢复会把备份点的 OAuth access/refresh、未消费授权码、Web 会话、
-- 下载/预览票据、未完成上传与限用途 PUT 授权一并带回。恢复实例在切流前必须
-- 按数据库状态即时撤销这些“陈旧凭据”，同时保留历史/审计/已提交版本。
--
-- 约束：
--   - 只更新撤销/过期时间戳，不删除历史行、审计、操作、已提交版本；
--   - 不手改 schema_migrations；不改 head；不依赖 YAJI_SESSION_SECRET 轮换；
--   - 只用于隔离恢复实例（restore.sh 已保证全新 project/卷）。
--
-- 用法（隔离恢复实例）：
--   docker compose --env-file <restore.env> -p <restore-project> -f <compose> \
--     exec -T postgres psql -U yaji -d yaji -v ON_ERROR_STOP=1 < d3-revoke-restored-auth.sql

begin;

-- 1) OAuth access/refresh：整族即时撤销（含升级前未绑定 resource 的存量行）。
update oauth_tokens
   set revoked_at = now()
 where revoked_at is null;

-- 2) 未消费授权码：以 consumed_at 标记作废（不删除，保留历史）。
update oauth_codes
   set consumed_at = now()
 where consumed_at is null;

-- 3) Web 会话：全部吊销；新登录必须重新建立会话。
update public.sessions
   set revoked_at = now()
 where revoked_at is null;

-- 4) 下载/预览票据：即时撤销（不依赖过期时间）。
update download_tickets
   set revoked_at = now()
 where revoked_at is null;
update preview_tickets
   set revoked_at = now()
 where revoked_at is null;

-- 5) 未完成上传：立即过期（pending/uploaded 均未消费）；已消费（used）保留。
update uploads
   set expires_at = now()
 where status <> 'used'
   and expires_at > now();

-- 6) 限用途 PUT 授权：即时撤销（同一目标最多一个当前授权）。
update upload_grants
   set revoked_at = now()
 where revoked_at is null
   and consumed_at is null;

commit;
