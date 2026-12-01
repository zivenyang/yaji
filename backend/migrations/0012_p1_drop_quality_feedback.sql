-- 0012 架构收敛：删除 pre-P1 quality feedback 工作流残留数据与专用列。
--
-- 依据：docs/architecture/policy-kernel.md §3（旧架构/旧契约清理）。
-- 原则：
--   * `feedback.kind='report'` 举报兜底保留到 P2（D-04），因此 report 仍在使用的
--     expected/actual/environment/internal_reason/status 列保留；
--   * 只删除确认与 report 无关的 quality 专用列：
--     assignee_id（quality 归维护者）、resolution_explanation/fixed_version_id/resolved_at
--     （quality 的 resolve 工作流）；代码中这些字段只被即将删除的 quality 路由/视图使用。
--   * 数据先删 quality 行，再删列；整个迁移由迁移器事务包裹，失败整体回滚。
--   * 幂等：delete 条件天然幂等，drop column if exists 可重复执行。
--   * 不删除：report 数据、internal_reason、status、version_evidence、approvals、
--     LDAP/sessions、work_* 等当前能力。
-- P2 由 reports/issues 替换旧 feedback 表时，再统一删除剩余列/表。

-- 1) 删除旧 quality 工作流数据（幂等）。
delete from feedback where kind = 'quality';

-- 2) 删除 quality 专用列（report 不读取；P2 reports 不需要）。
alter table feedback drop column if exists assignee_id;
alter table feedback drop column if exists resolution_explanation;
alter table feedback drop column if exists fixed_version_id;
alter table feedback drop column if exists resolved_at;

comment on table feedback is
    'P1 举报兜底（kind=report）；旧 quality 数据/列已由 0012 删除。expected/actual/environment 供 report 提交/展示保留，P2 由 reports 替换。';
