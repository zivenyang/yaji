-- ============================================================================
-- 0018_upload_object_claims
--
-- 上传暂存对象责任台账的持久认领协议（AR-3）。
--
-- 背景：0017 的 upload_orphan_objects 只有到期时间与重试次数。回收器先 select
-- 到期行、再删对象、最后销账，选中与真正删除之间没有持久认领；并发写入方在
-- 同一窗口提交槽位登记并删除台账行时，会出现「登记成功但对象已被删除」。
--
-- 本迁移只新增列/索引，不改 0017：
--   - claimed_at：回收器持久认领时间；认领后对象 I/O 在事务外进行。
--   - claim_token：认领令牌；删除成功/失败都以 (key, claim_token) CAS 销账，
--     迟到写入方可以清除认领把删除责任交还复扫，旧认领者不能误删责任行。
--   - 认领有租约：claimed_at 早于租约的认领视为崩溃遗留，可被下一次复扫接管。
-- ============================================================================

alter table upload_orphan_objects add column if not exists claimed_at timestamptz;
alter table upload_orphan_objects add column if not exists claim_token text;

comment on column upload_orphan_objects.claimed_at is
    '回收器持久认领时间；删除对象期间保持非空，租约过期后可被下一次复扫接管';
comment on column upload_orphan_objects.claim_token is
    '认领令牌；对象删除成功/失败都按 (key,claim_token) CAS 销账，迟到写入方可清除认领';

-- 复扫按 next_attempt_at 选择未认领行；部分索引避免把已认领/已删除行带进扫描。
create index if not exists upload_orphan_objects_claimable_idx
    on upload_orphan_objects (next_attempt_at)
    where claimed_at is null;

-- 迟到写入方按 key 清除认领、旧认领者按 token CAS 销账，key 已由主键覆盖；
-- 额外的 claimed_at 索引用于接管崩溃遗留的过期认领。
create index if not exists upload_orphan_objects_claimed_at_idx
    on upload_orphan_objects (claimed_at)
    where claimed_at is not null;
