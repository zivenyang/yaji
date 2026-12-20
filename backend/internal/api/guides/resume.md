resume 是指南主题。查询任务选择 publish 或 maintain 并保留 yaji:read，修复选 maintain。用 yaji_get_task() 查本人未完成任务，也可按 workId 或 status 筛选。用 yaji_list_my_works 找旧草稿。两个列表都用 limit 和 cursor 沿 nextCursor 续查，找不到时先核对实例和账号。指定 taskId 读取详情、操作记录、revision 和 nextAction。换客户端要重新核对目标和委托。仅查进度时到此停止。

持有 yaji:publish 的作者经授权才用 yaji_start_task(workId,versionId,goal,idempotency_key) 登记目标。按最新 nextAction 用 yaji_advance_task(taskId,revision,action,idempotency_key) 一次推进一个步骤。publish 发版，share 公开整件作品，resolve 关闭并关联修复版。三类动作都要先核对详情里的 preview 或用 yaji_preview_action 重读。只在 allowed=true、决定覆盖本次影响时回传 snapshot 为 expectedSnapshot。缺少事实、blocked 或 changed 则停下核对，不自行扩大委托。

续办 repair 时查看任务的 minimumVerificationKind 与作者最新 authorVerification。verify 需按 maintain 指引取得执行授权并提供针对本问题和固定版的实测证据。要求 isolated_run 或 real_environment 时，文件检查不够，不能从 method 推断行为已通过。记录后重读同一任务，仅在 nextAction=resolve 时核对 preview，按本次委托提交该步骤，不得降级验证要求。

宿主可在 HTTP 或 MCP 请求上发送 X-Yaji-Require-Snapshot: 1 防止漏传快照。遇到 snapshot_required，先查清目标和影响。若是创建版本或修正版时请求自动发布，改为按原委托范围只建稿，再核对预览。不能移除保护后重提。

wait_approval 等待独立审批，用 yaji_get_approval 查状态并核实最终可见性。finish 结束记录，none 已结束，cancel 只停止跟踪，不撤回公开或审批。

写入响应丢失时，有 operationId 就用 yaji_get_operation 回查。无 ID 时，仅对已带幂等键且支持重放的写操作，在原实例、同一账号与工具下保留完全相同的参数和原键重试。processing 等待后再查，outcome_unknown、redacted 或失权时核实操作、审计和目标，不盲目换键重提。任务回执中的 preview 会在修订变化或快照失效时省略。用 yaji_get_task 重读步骤和影响，不能沿用缓存的旧快照。原操作者可按当前权限查询精简删除回执，不能取回已删除的问题正文。已确认的新步骤用新键。
