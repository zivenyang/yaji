# 换客户端找回作品、任务与反馈

先连接同一雅集实例，用 `yaji_whoami` 核对账号。以下查询只需 `yaji:read`。若当前是 `use`，按用途改用 `publish` 或 `maintain` 重新发现工具，查询进度无需申请发布权限。换客户端时重新读取当前状态，旧会话的同意、安装记录和个人用例都不能证明远端状态。

| 要找什么 | 查询 | 下一步 |
| --- | --- | --- |
| 我提交的反馈 | `yaji_list_my_issues({"role":"author"})`，`maintain` | 用返回的 `id` 调 `yaji_get_issue({"issueId":"iss_…"})` 查看单条讨论 |
| 我负责的作品下尚未关闭的反馈 | `yaji_list_my_issues({"role":"owner","state":"open","workId":"wk_…"})`，`maintain` | `workId` 可省略以跨作品找回，`state` 也支持 `closed`，省略时两种状态都查 |
| 私有作品或旧草稿 | `yaji_list_my_works({})`，`publish` 或 `maintain` | 看 `draftVersionCount`，用 `yaji_list_versions({"workId":"wk_…"})` 定位 `ready` 草稿，再按固定版 ID 核对 |
| 未完成的委托 | `yaji_get_task({})`，`publish` 或 `maintain` | 省略 `status` 同时查 `active` 与 `waiting`。可按 `workId`、单一 `status` 过滤，也可查 `completed` 或 `cancelled`。单条用 `yaji_get_task({"taskId":"task_…"})` 看步骤和操作编号，不能混传列表参数 |

三种列表都返回 `object.items`，按更新时间和 ID 倒序排列。每页 `limit` 可设 1 至 100，Issue、作品和任务默认分别是 30、50、20。保留筛选条件，把 `object.nextCursor` 原样作为下一次的 `cursor`，没有下一页时该字段省略。列表会随业务更新而变化，续页期间发生变动时从首页重新核对。游标仅定位，每次都重新检查当前账号和权限。

例如，另一客户端只记得“周报的第 7 条反馈”。按提交者身份翻页，核对 `workTitle`、`workId`、`number` 与 `title`。同号不同作品仍无法区分时先澄清。`versionContextId` 和 `fixedVersionId` 分别指向反馈版和修复版，缺失或不可读时为 `null`，不能改查默认版来补结论。列表不含正文、评论或个人材料。`yaji_list_my_reports` 仅查举报。若原用例不在当前设备，可以回答“能查到问题已关闭并关联修复版，缺少你的个人用例，尚未自行复验”。

## 写操作响应丢失

- 已知 `operationId` 时，用 `yaji_get_operation` 查该编号。它返回原操作的记录，业务交付还需读取当前目标。`pending_approval` 表示等待独立审批，按 `approvalId` 查 `yaji_get_approval` 并复核实际可见性。查询不会推进任务或把通知标为已读。
- 没拿到编号且原委托仍有效时，只对原先已带 `idempotency_key` 的普通 MCP 写入，使用**同一实例、账号、工具、原参数、原键**重试。键长 8 至 128 字节。保留原修订、快照、固定版和内容，不能把 HTTP 和 MCP 当同一条重放路径。若原请求从未提交成功，这次可能真正执行写入。已提交结果重放会带 `idempotentReplayed=true`。短时上传授权不支持通用重放，下载票据也不能借重试恢复已失效的访问权。
- 成功回执当前没有按时间自动过期的通用期限。能否恢复取决于实例还保有原记录、目标仍可见、当前授权仍有效。服务器恢复旧备份、历史被清理或留存情况不明时，先核对目标和审计，不能假设键依然存在。旧记录缺结果的 5 分钟处理期不代表成功回执的有效期。
- `processing` 或 `retry_same_key` 时稍后按上条重试。`rate_limited` 时按服务端提示退避。`idempotency_conflict` 表明原参数不一致，`outcome_unknown` 代表结果仍未知。有 `details.originalOperationId` 时先查原操作。没有可用编号、权限不足、目标不可见或 `redacted=true` 时，明确说明当前无法核实，停止重提，按权限从对象、任务或审计核对。只为新委托建立新键。
- `yaji_start_task` 或 `yaji_advance_task` 同键重放可能只保留历史步骤和编号。修订或快照失效时，回执会省略 `preview`，例如原本公开的话题已隐藏。不得沿用本地缓存中的旧快照。
- 删除问题后，原操作者仍为作品所有者时，可以用 `yaji_get_operation` 核对精简的删除结果。回执无法恢复原正文。
- 续办写入前重读单条任务，按本次决定核对 `revision`、`nextAction` 和动作预览，用 `expectedSnapshot` 绑定确认过的影响。目标漂移时停止复核。确认一次发版不覆盖公开整件作品、关闭问题或本地安装。
