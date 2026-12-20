# 跨客户端核对发布与修复

这份说明覆盖自雅集工具契约 v13 起的决定与验证规则。v14 的话题跟进见[社区协作](rc8-community.md)。连接实例后先核对 `yaji_whoami`、`tools/list` 和用途，按需读取[官方指南](agent-connect.md)。工具协议版本由 `initialize` 或 `server/discover` 的 `_meta.yaji.toolSchemaVersion` 给出。[接入包样本](../web/public/agent-kit/contract-examples.json)包含虚构的输入和输出节选，第三方客户端无需解析中文提示。

## 预览一次，只提交一次决定

作者用 `yaji_preview_action`，或者 `GET /api/works/{workId}/versions/{versionId}/action-preview?action=publish`。两者返回同一份事实。指定 `taskId` 的 `yaji_get_task` 也在下一步为发版、公开或关联修复时提供 `preview`。列表只定位目标。预览只读，保留 MCP 操作审计，不建稿、不建任务、不标已读。

| 动作 | 固定目标与影响 | MCP 写入 | HTTP 写入 |
| --- | --- | --- | --- |
| `publish` | `workId` 和 `versionId` 对应的 ready 版锁定，按 SemVer 重算默认版和最新版 | `yaji_publish_version` | POST 目标版本的 `/publish` |
| `share` | 以指定已发版为交付目标，公开整件作品及符合条件的全部已发布版本。首次公开还可能改变作品级问题可见范围 | `yaji_set_work_visibility` 传 `visibility=public` 和两个 ID | PATCH 作品，传 `visibility=public` 和 `versionId` |
| `resolve` | 还须传作品内 `number`。将打开的问题关闭为 `completed`，关联已发布、未撤回且晚于反馈版的修复版 | `yaji_manage_issue` 传 `action=resolve`，将预览用的 `versionId` 作为 `fixedVersionId` | PATCH 指定问题，传 `state=closed`、`stateReason=completed`、`fixedVersionId` |

1. 核对 `actorId`、`workId`、`workTitle`、`versionId`、`semver` 和 `digest`。关闭问题时再核对 `issueId`、`number`、`issueUpdatedAt` 与当前详情。同号不同作品不能合并。`extent` 为 `version`、`work` 或 `issue`。
2. 比较 `current` 与 `ifApplied` 的 `visibility`、`issuesVisibility`、`publicVersionIds`、`defaultVersionId`、`latestVersionId` 和目标版 `publiclyVisible`。`ifApplied` 仅描述生效后的状态。`effect=unchanged` 时无需重复操作。`allowed=false`、缺少 `snapshot`、无法核实目标或超出委托时停止，查看 `blockers` 与 `missingScopes`。例如用户只要私有发版，但 `ifApplied.publiclyVisible=true`，保留草稿并说明原因。
3. 提交时把本次 `snapshot` 原样放进 JSON 的 `expectedSnapshot`。使用任务时，在 `yaji_advance_task` 一并提交对应的 `taskId`、`revision`、`action` 和 `idempotency_key`。直接工具与任务二选一。HTTP 用 `Idempotency-Key`。在同一事务锁定目标后，服务端复核身份、权限、版本内容和元数据、作品修订、版本集合及相关问题和作者验证。`resolve` 时还要核对 `sourceTopics`。这些公开话题会显示修复版，发起人可能收到提醒。关联或可见性变化使公开话题集合改变时，旧快照失效。`target_changed` 或任务 `changed`、`conflict` 时重新读取事实，按变化重新取得决定。失权或删除时可能只返回不可见。快照不授予权限，切换客户端或账号不能继承同意。
4. 旧客户端仍可省略快照，继续执行已有的对象权限和状态校验。**只有传回快照的写入才能核对这次预览。** 新客户端不得在失败后去掉快照重提。旧修复任务若缺少问题修订绑定，`nextAction=changed`，请重新核对并登记新目标。旧证据继续作为版本级记录。

## 受控客户端可要求快照

在相应 HTTP 写入或 MCP `tools/call` 请求上发送 `X-Yaji-Require-Snapshot: 1`。发版、公开整件作品、关联修复并关闭以及任务的这三种步骤必须带 `expectedSnapshot`。遗漏快照时返回 `snapshot_required`，HTTP 直接请求的状态码为 409，MCP 则读取 `isError=true` 与 `structuredContent.code`。

- `details.nextAction=preview` 时，先核对固定目标的最新预览和用户委托。已登记任务优先读 `yaji_get_task(taskId)`，带本次预览和修订推进一步。
- `details.nextAction=create_draft` 时，组合请求未创建版本。`yaji_create_version(publish=true)`、`yaji_reissue_version` 默认行为或 `publish=true`、HTTP 的修正版自动发布都会在建稿前被拒绝。委托允许时以 `publish=false` 创建草稿，随后单独预览。修正版草稿保留旧版，撤回旧版需独立决定。
- 该头只保护携带它的请求。省略或设为 `0` 沿用兼容模式，已经提供的快照仍然校验。宿主应在受控路径统一附加，避免 Agent 改写或代理丢弃。它不改变 OAuth 授权、独立审批、普通关闭、转私或读取权限。

## 权限与回执

| 入口 | 最低 OAuth scope 与角色 | 判断依据 |
| --- | --- | --- |
| 公开固定版、查看依赖 | 公开包 HTTP 可匿名，MCP 使用 `yaji:read` | 核对 `kind`、`license` 与 `workId`、`versionId`，用 `yaji_resolve_dependencies(versionId)` 逐层查询。`missingRequired` 非零时停下 |
| 预览、查询任务与回执 | `yaji:read`，本人及当前可读对象 | `publish` 用途可查发版和任务，`maintain` 可查本人反馈。查询进度无需发布权限 |
| 建私稿、发版、公开、维护作者证据、推进任务 | `yaji:publish`，作品所有者且目标允许写入 | 这些操作共用授权。仅建稿时由宿主限制工具和参数，尤其不得连带 `publish=true` |
| 提交反馈或举报 | `yaji:feedback`，可访问目标的账号 | 按作品和问题的授权核对可见范围，内部材料不写入公开证据 |
| 审批首次公开 | `yaji:admin`，独立管理员，manual 模式 | `approvalRequired` 指示审批要求，`replacesApprovalId` 表示将替换仍有效的待批申请。审批时再次核对版本集合、作品和公开条件 |

- **未执行**。参数错误、`allowed=false`、`insufficient_scope` 或 `forbidden` 时先修正条件。`rate_limited` 时退避，保留原键。`target_changed` 表示旧决定不能提交。
- **结果未知**。超时、`retry_same_key` 或 `outcome_unknown` 时查 `operationId`、任务与最终对象。已授权但无编号时见[找回和同键恢复](agent-resume.md)。不能靠新键重提证明旧操作未执行。
- **等待审批**。`effect=pending_approval` 是预计影响，提交后的 `outcome.kind=pending_approval` 和 `approvalId` 才是等待回执。`nextAction=wait_approval` 时只回查。过期、拒绝或失效均不能交付公开链接。审批通过后重新核对 `publiclyVisible` 及固定版，避免使用旧回执的链接。
- **已完成**。`outcome.kind=applied` 表示对应单步生效，任务 `status=completed` 表示记录已结束。发版本身不保证作品公开。问题 `state=closed` 与 `fixedVersionId` 独立表达关闭和关联，`authorVerification` 只说明作者针对该问题与该版本做过哪一类检查。普通关闭可无证据，`repair` 需要本问题的有效通过记录。详见[问题证据](architecture/creation.md#作者验证与问题关闭)。

## 固定版获取

`yaji_resolve_package` 解析精确版本，或先解析标签再固定 `resolvedVersion` 和 `versionId`。版本失效时停止，不能自动改取默认版。`digest` 是版本文件清单摘要，`dist.sha256` 与 `download.sha256` 是确定性分发包字节摘要，本地目录摘要由宿主另算。仅在 `download.status=available` 时由宿主按固定 URL 获取并核对字节大小和 SHA-256。下载完成不能证明已经安装、加载或复验。模型只接收必要摘要，OAuth 凭据及 `hostOnly=true` 的传输票据由宿主隔离。

## 验收入口

`TestActionPreviewHandoff` 对比 Web HTTP 与两个独立 OAuth 客户端，检查草稿、受众、问题和验证漂移，以及待批、同键重放和转私后的链接。`TestActionPreviewApprovalDrift` 覆盖审批期间扫描结论变化。`TestRequireActionSnapshot` 覆盖缺少快照和组合自动发布，`TestRepairMinimumVerificationKind` 覆盖行为证据门槛。`TestIssueEvidenceScope`、`TestAgentTaskResume` 和 `TestAgentResume*` 覆盖证据与跨端找回。`TestAgentKitContractExamples` 用实际工具声明校验接入样本参数。真实客户端交接见[隔离验收脚本](../scripts/agent-client-e2e/README.md)。
