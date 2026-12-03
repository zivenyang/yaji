-- ============================================================================
-- 0019_notification_suppression
--
-- 通知投递前的接收者可见性复核（AR-5）。
--
-- 背景：Issue 通知在领域事务内登记到 notification_outbox，提交后才投递。
-- 登记与投递之间接收者可能失权（Issue 隐藏/软删除、作品转私/下架、账号停用）。
-- Dispatch 在 Emit 前用读取侧同一策略复核；确定不可读时必须抑制投递，且不能
-- 产生 notifications 行（否则正文/对象引用/未读计数会侧漏）。抑制需要可审计
-- 终态，因此：
--   - 新增 suppressed_at：抑制时间（终态，不参与到期扫描）；
--   - status 允许 'suppressed'；pending/failed 仍走原重试路径。
--
-- 本迁移只新增列/约束，不改 0017（notification_outbox 建表）与 0018（AR-3）。
-- ============================================================================

alter table notification_outbox add column if not exists suppressed_at timestamptz;

comment on column notification_outbox.suppressed_at is
    '投递前可见性复核判定接收者确定不可读的抑制时间；suppressed 为终态，不产生 notifications 行';

-- 原 CHECK 由 0017 内联约束自动命名；重建为包含 suppressed 的同一约束。
alter table notification_outbox drop constraint if exists notification_outbox_status_check;
alter table notification_outbox add constraint notification_outbox_status_check
    check (status in ('pending', 'sent', 'failed', 'suppressed'));

comment on column notification_outbox.status is
    'pending/failed 可重试；sent 已投递；suppressed 投递前复核确定不可读（终态，无通知行）';
