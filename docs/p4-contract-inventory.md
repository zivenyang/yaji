# P4 契约清单与冻结基线（backend-platform）

**工具契约 v16 · RC10**　新增 `GET /api/works/{workId}/versions/{versionId}/quality` 与只读 `yaji_get_version_quality`，按固定版查看差异、验证与维护状态。数据库沿用 0039。见[业务规则](rc10-quality-trust.md)。

**工具契约 v15 · RC9**　`yaji_search_works` 和 `GET /api/works` 增加 `creation=result|method`，方法卡含 `methodTask`。新增 `GET /api/works/{workId}/versions/{versionId}/reuse/preview` 和只读 `yaji_preview_reuse`。预览仅传来源定位，回流仍走 `creation.reuse`。迁移维持 0039。见[业务规则](rc9-creation-reuse.md)。

**工具契约 v14 · 0037–0039**　新增 `POST /api/topics/{topicId}/issues` 和 `yaji_manage_topic_issue`，支持新建、关联与解除。话题和问题详情可双向查询。新增 `yaji_get_notification_preferences` 与 `yaji_set_notification_preferences`。`0037_work_topic_issues.sql` 以复合外键限制同作品关联，`0038_topic_notifications.sql` 扩充通知和静音类型。`0039_discussion_events.sql` 给关闭和改挂事件记录修订号，为每次话题关联分配独立标识，按插入顺序复核新回复的参与者。内部引用不进入客户端响应。见[社区协作](rc8-community.md)。

**工具契约 v13 增量 · 0036**　HTTP 和 MCP 可通过 `X-Yaji-Require-Snapshot: 1` 拒绝缺少预览快照的新执行，返回 `snapshot_required`。修复任务可声明 `minimumVerificationKind`，旧任务和旧证据保留原有种类。见[决定与验证规则](agent-decisions.md)。

**工具契约 v13 · 0035**　新增 `yaji_preview_action` 与 `yaji_list_my_issues` 只读查询。支持写入时核对预览快照，按问题和固定版本记录证据，分页找回任务与作品。`maintain` 补齐举报及本人举报查询。工具描述符直接声明只读属性，发现返回所需 scope 和宿主专用标记。`mcp_schemas.golden` 同步冻结 `mcp.ToolSchemaVersion`。具体约束见 [API 契约](api-contract.md)。

**MCP v12 · 2026-12-18**　同步作品话题 Agent 职责：新增 `yaji_list_work_topics` / `yaji_get_topic`（`yaji:read`）和 `yaji_create_topic` / `yaji_reply_to_topic`（`yaji:feedback`），仅 `maintain`/`full` 可发现；`yaji_submit_report` 增加 `topic` / `topic_reply` 定向举报。该版未含话题回复提醒和 Topic↔Issue 结构化关联。当时 `Tools()` 为 101 个全量工具，普通成员 `full` profile 可见 79 个。

**0033 · 作品话题（实现分支 `codex/work-topics`，实现时沿用 MCP v11）** 新增独立 `work_topics` / `work_topic_replies` 与公开作品页对话入口；新增 6 条 HTTP 路由；私密举报增加话题与回复目标；管理员隐藏话题/软删除回复写审计。不改变既有 MCP 工具或 P2 Issue 工作流。实现状态以 [作品话题计划](work-topics-plan.md)及当前 contracttest golden 为准。

**0034 · 话题固定版本作品卡（同一实现分支，实现时沿用 MCP v11）** 话题与回复可各附一个当前公开固定版本卡，所有读取与幂等重放按当前作品/版本暴露状态重新核验；原作者对真实 credit 引用的作品主动推荐到展览时复用现有 `creator_featured` 提醒。附卡不产生 credit、创作回响或通知。接口与验收细节见[作品话题计划](work-topics-plan.md)及[API 契约 §6.2](api-contract.md)。

当前迁移头为 `0045_multi_delegation.sql`。[M5](m5-identity.md)新增 `YAJI_M5_FILE`、独立 M5 登记、密钥用途、消费、短票和事件流，M4 步骤改为按路由和业务键唯一。公开 POST /oauth/token 和 /mcp 增加只读分支。内网 POST /internal/m5/ 下接收 capabilities 和 events，回调 jwks、access-status 和 reconcile。通用工具仍为 v16。

上一迁移头为 0044_reviewed_write.sql。[M4 受控写入](m4-identity.md)新增 YAJI_WRITERS_FILE、写登记与事件表、原键步骤与回执、v3 和双边写内部接口，通用工具 v16 不变。此前迁移头为 `0043_identity_transition.sql`，同一外部主体仅允许一条当前绑定，已退役的绑定保留原凭据归属。[M3.5](m3.5-identity.md) 追加来源绑定、本地凭据、受信客户端与直连撤销记录，新增 `YAJI_LOCAL_LOGIN`、`YAJI_LOCAL_REGISTRATION`、`YAJI_OIAM_ENABLED`、`YAJI_PROVIDERS_FILE`、`YAJI_DIRECT_ENABLED`，新增 `POST /api/auth/local/login`、`POST /api/auth/local/register` 及独立 mTLS 接口 `POST /internal/direct/v1/identity-events`。工具契约仍为 v16。[M3 只读委托](m3-delegation.md)增加 `YAJI_DELEGATION_ENABLED`、`YAJI_GATEWAY_JWKS_FILE` 和独立的令牌、证明去重表。公开入口沿用 `/oauth/token` 与 `/mcp`，内部 mTLS 新增 `POST /internal/v2/delegation-capabilities`。下方 P4 GA 冻结基线的 `23` 版迁移链与后续历史条目保持为当时的冻结快照。

**RC2 · 0032 / 工具契约 v11**　`0032_retire_thanks.sql` 删除旧的版本致谢及两项关联里程碑，不转成作品点赞。HTTP 移除版本致谢路由，`yaji_set_representative_work` 替换 `yaji_set_gallery_action`，`maintain` 可发现 `yaji_fork_version`。创作回响只计公开创作引用。当前契约以 [HTTP 与 MCP 说明](api-contract.md)及 `backend/internal/contracttest/testdata` 为准。

**0031 / 工具契约 v10**　`0031_new_reuse.sql` 增加可单独静音的后续引用提醒 `new_reuse`，复用既有公开里程碑。版本创建与 Git 导入接受 `creation.reuse`，支持 `inspired_by`、固定版样例和文件序号。任务回执提供公开状态，工具数量不变。见[创作成果回流](architecture/creation.md#创作成果回流)。

**0030 / 工具契约 v9**　`0030_creator_exhibitions.sql` 增加[创作者作品展](architecture/creation.md#创作者作品展)、固定版本收录、原作者认可提醒及个人展示偏好。新增五条 HTTP 路由及 `yaji_get_exhibition`、`yaji_edit_exhibition`、`yaji_set_curation`，见[运行契约](api-contract.md)。

**我也做一份**　新增只读 `GET /api/works/{workId}/versions/{versionId}/reuse`，按固定版本核对[创作参考与可用方法](architecture/creation.md#我也做一份)。数据库仍为 0030，工具契约仍为 v9。

**0029 / 工具契约 v8**　`0029_discovery_signals.sql` 为按账号读取版本感谢增加索引。`GET /api/gallery?view=personal` 和 `yaji_get_gallery` 共用[个性化发现](architecture/creation.md#个性化发现)排序。工具描述已更新，数量和输入字段不变。

**0028 / 工具契约 v7**　`0028_community_notifications.sql` 增加[社区提醒](architecture/creation.md#社区提醒)和静音偏好。新增 `GET /api/me/notifications/preferences`、`PUT /api/me/notifications/preferences`，复用现有通知列表和标记工具。`maintain` 也可发现 `yaji_mark_notification_read`。工具输入契约保持 v7。

**0027 / 工具契约 v7**　创作回响增加 `GET /api/me/impact` 与 `yaji_get_creator_impact`，由现有版本关系和感谢记录生成。详见[创作回响](architecture/creation.md#创作回响)。

**0027 / 工具契约 v6**　`0027_showcase_examples.sql` 将固定版的单组样例迁移为有序的 `showcase.examples`。详情支持指定样例，站内与 Agent 可查询相关作品。v5 的封面摘要校验继续生效。参见[展示与交接](architecture/creation.md)。

**0026 / 工具契约 v4**　`0025_agent_tasks.sql` 保存任务与操作记录，`0026_gallery.sql` 保存公开代表作与版本感谢。新增 3 个社区 HTTP 路由和 6 个 MCP 工具，扩展了按需读取、协议发现与工具范围。详见[运行契约](api-contract.md)和[接入指南](agent-connect.md)。

**后续变更 · 0024 / 工具契约 v3**　迁移和运行接口以 [creation.md](architecture/creation.md) 与当前 golden 为准。新增固定版 recipe GET、四项只读 MCP 查询及一项设置封面动作。版本上传和 Git 导入改用 `creation`。返回作品链接使用 `links.work`。以下 P4 记录供追溯。

**状态：** P4 GA 契约冻结清单。**基线：** 分支 `p4-ga`（HEAD `a674d48`，基于 `main@6ebd651`）。
**权威实现：** `backend/internal/api/server.go`、`backend/internal/registry`、`backend/internal/mcp`、`backend/internal/preview`、`backend/internal/mirror`、`backend/internal/config`。
**权威契约：** `docs/api-contract.md`、`docs/registry-storage-mirror.md`、`docs/architecture/policy-kernel.md`。

本文件由 `backend/internal/contracttest` 的 golden 守卫逐项固化：新增/删除/改名任何路由、错误码、MCP 工具/scope、配置项、迁移文件或审计字段都会让 `go test ./internal/contracttest` 失败，必须显式更新 golden 并同步本文件。

**P4 复评补充：** `mcp_schemas.golden` 还冻结每个 MCP 工具的 Description 摘要、InputSchema 摘要与 readOnly 分类；`contracttest` 必须真实失败（负控 self-test），不能只守工具名。

## 0. 修复/更新 golden 的流程

```bash
# 1) 有意变更契约（新增迁移、路由、错误码、工具、配置项）后：
cd backend && YAJI_CONTRACT_UPDATE=1 go test ./internal/contracttest -count=1

# 2) 同步本文件对应章节与 docs/api-contract.md（lead owner）；
# 3) 常规门禁（必须通过，不得以更新 golden 代替修复回归）：
cd backend && go test ./internal/contracttest ./internal/architecture -count=1
cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
```

**负控：** `TestContractGuardSelfTest` 用合成输入证明路由/错误码/旧值扫描器可失败；`TestLegacyContractZeroOccurrences` 断言旧路由/旧字段/旧 MCP 工具在运行时零出现。

## 1. 数据库迁移链（DB migration head）

- **head：** `0023_version_preview_derivatives.sql`（version `23`；Office PDF 派生件）。
- **文件数：** 23（0001–0023，从 0001 连续递增）。
- **禁止重写 0001–0015**：contracttest 对每个迁移文件记录 SHA-256（`testdata/migrations.golden`）；任何字节改动都会失败。
- 迁移执行：`db.Migrate`（advisory lock `77802131`，单文件事务，失败不写 `schema_migrations`）；P4 迁移器增强由 data-ops 负责。

| version | file |
| --- | --- |
| 0001 | `0001_init.sql` |
| 0002 | `0002_review_security_fixes.sql` |
| 0003 | `0003_backfill_package_metadata.sql` |
| 0004 | `0004_agent_upload_binding.sql` |
| 0005 | `0005_ldap_identity.sql` |
| 0006 | `0006_user_follows.sql` |
| 0007 | `0007_work_archive.sql` |
| 0008 | `0008_p1_publish_model.sql` |
| 0009 | `0009_p1_schema_tighten.sql` |
| 0010 | `0010_p1_legacy_archived_privatize.sql` |
| 0011 | `0011_p1_legacy_migration_state.sql` |
| 0012 | `0012_p1_drop_quality_feedback.sql` |
| 0013 | `0013_p2_issues_reports_notifications.sql` |
| 0014 | `0014_p3_analytics.sql` |
| 0015 | `0015_p3_remediation.sql` |
| 0016 | `0016_p4_retention.sql` |
| 0017 | `0017_remote_mcp.sql`（OAuth resource、上传模式/完成/消费、upload_slots、upload_grants、upload_orphan_objects） |
| 0018 | `0018_upload_object_claims.sql` |
| 0019 | `0019_notification_suppression.sql` |
| 0020 | `0020_real_data_metadata.sql`（真实数据元数据/协议确认字段） |
| 0021 | `0021_version_draft_editable.sql`（ready 草稿可改 semver/notes/previewEntry/manifest） |
| 0022 | `0022_version_preview_plans.sql`（发布时生成只读预览计划与白名单） |
| 0023 | `0023_version_preview_derivatives.sql`（Office 源文件 → PDF 派生记录） |

## 2. HTTP 路由（主站 + 预览 + 镜像）

下列分类为 GA 时的主站路由快照。当前主站 API 共 **141** 条（含 `/healthz`），完整列表见[路由基线](../backend/internal/contracttest/testdata/api_routes.golden)。任何新增路由必须同步 `docs/api-contract.md`；`YAJI_ARCH_STRICT_ROUTES=1` 门禁会校验路由↔契约差集为 0。

### 2.1 Issues/举报/通知

```text
DELETE /api/issues/{issueId}/comments/{commentId}
GET /api/issues/{issueId}
PATCH /api/issues/{issueId}/comments/{commentId}
POST /api/issues/{issueId}/comments
```

### 2.2 传输（上传/下载）

```text
GET /api/transfers/downloads/{token}
GET /api/transfers/uploads/{uploadId}
POST /api/transfers/uploads
POST /api/transfers/uploads/{uploadId}/complete
PUT /api/transfers/uploads/{uploadId}
PUT /api/transfers/uploads/{uploadId}/parts/{partNo}
PUT /api/transfers/ingress/{uploadId}
PUT /api/transfers/ingress/{uploadId}/parts/{partNo}
```

### 2.3 作品/版本/发现/用户空间

```text
DELETE /api/users/{userId}/follow
DELETE /api/works/{workId}
DELETE /api/works/{workId}/bookmark
DELETE /api/works/{workId}/issues/{number}
DELETE /api/works/{workId}/labels/{labelId}
GET /api/me
GET /api/me/analytics
GET /api/me/analytics/export.csv
GET /api/me/appeals
GET /api/me/bookmarks
GET /api/me/following
GET /api/me/issues
GET /api/me/notifications
GET /api/me/reports
GET /api/me/works
GET /api/users/{userId}
GET /api/users/{userId}/works
GET /api/works
GET /api/works/{workId}
GET /api/works/{workId}/analytics
GET /api/works/{workId}/analytics/export.csv
GET /api/works/{workId}/issues
GET /api/works/{workId}/issues/{number}
GET /api/works/{workId}/labels
GET /api/works/{workId}/moderation
GET /api/works/{workId}/stats
GET /api/works/{workId}/versions
GET /api/works/{workId}/versions/{versionId}/file
GET /api/works/{workId}/versions/{versionId}/files
PATCH /api/works/{workId}
PATCH /api/works/{workId}/issues/{number}
PATCH /api/works/{workId}/labels/{labelId}
PATCH /api/works/{workId}/versions/{versionId}
POST /api/me/notifications/read
POST /api/users/{userId}/follow
POST /api/works
POST /api/works/{workId}/appeals
POST /api/works/{workId}/archive
POST /api/works/{workId}/git-import
POST /api/works/{workId}/issues
POST /api/works/{workId}/labels
POST /api/works/{workId}/likes
POST /api/works/{workId}/reports
POST /api/works/{workId}/unarchive
POST /api/works/{workId}/versions
POST /api/works/{workId}/versions/{versionId}/download-ticket
POST /api/works/{workId}/versions/{versionId}/evidence
POST /api/works/{workId}/versions/{versionId}/fork
POST /api/works/{workId}/versions/{versionId}/preview-ticket
POST /api/works/{workId}/versions/{versionId}/publish
POST /api/works/{workId}/versions/{versionId}/withdraw
PUT /api/works/{workId}/bookmark
```

### 2.4 其他

```text
GET /healthz
```

### 2.5 包解析/协议

```text
GET /api/licenses
GET /api/packages/availability
GET /api/packages/{owner}/{slug}
GET /api/packages/{owner}/{slug}/{versionOrTag}
GET /api/packages/{owner}/{slug}/{version}/dist
```

### 2.6 只读 Registry

```text
GET /api/registry/.well-known
GET /api/registry/catalog
GET /api/registry/packages/{owner}/{slug}
GET /api/registry/packages/{owner}/{slug}/{versionOrTag}
GET /api/registry/packages/{owner}/{slug}/{version}/dist
GET /api/registry/packages/{owner}/{slug}/{version}/files/{path...}
```

### 2.7 审批

```text
GET /api/approvals
GET /api/approvals/{id}
POST /api/approvals/{id}/approve
POST /api/approvals/{id}/deny
```

### 2.8 管理/治理

```text
DELETE /api/admin/issues/{issueId}/comments/{commentId}
GET /api/admin/analytics
GET /api/admin/appeals
GET /api/admin/members
GET /api/admin/mirror
GET /api/admin/moderation
GET /api/admin/overview
GET /api/admin/registry
GET /api/admin/reports
GET /api/admin/works
POST /api/admin/appeals/{appealId}/decide
POST /api/admin/issues/{issueId}/moderate
POST /api/admin/members/{userId}/disable
POST /api/admin/members/{userId}/enable
POST /api/admin/reports/{reportId}/decide
POST /api/admin/works/{workId}/feature
POST /api/admin/works/{workId}/restore
POST /api/admin/works/{workId}/takedown
POST /api/admin/works/{workId}/versions/{versionId}/restore
POST /api/admin/works/{workId}/versions/{versionId}/takedown
```

### 2.9 身份与会话

```text
GET /api/auth/oidc/start
GET /api/auth/oidc/callback
POST /api/auth/oidc/switch
GET /api/auth/session
POST /api/auth/logout
PATCH /api/me/profile
```

独立 mTLS 监听只接收 `POST /internal/v1/identity-events`。

### 2.10 运维/审计/作业

```text
GET /api/audit
GET /api/jobs
GET /api/operations/{id}
```

### 2.x 独立预览站（`internal/preview`）

```text
GET /healthz
GET /pv/{ticket}/{path...}
OPTIONS /pv/{ticket}/{path...}
```

### 2.y 独立只读镜像（`yaji-mirror`，单独进程）

```text
GET /api/mirror/status
GET /api/registry/.well-known
GET /api/registry/catalog
GET /api/registry/packages/{owner}/{slug}[/{versionOrTag}|/{version}/dist|/{version}/files/{path...}]
GET /healthz
POST /api/mirror/purge
```

## 3. 错误码集合

### 3.1 `docs/api-contract.md` §1.1 冻结的 API 错误码

```text
comment_not_found  download_disabled  file_not_found  insufficient_scope  internal  invalid  invalid_cursor  invalid_license  invalid_mirror_token  invalid_range  invalid_slug  invalid_state  invalid_version  issue_locked  issue_not_found  issues_disabled  kind_mismatch  kind_pending  legal_confirmation_required  license_conflict  manual_mode_disabled  method_not_allowed  mirror_integrity_error  no_prerelease  no_published_version  no_stable_version  office_conversion_failed  office_conversion_pending  origin_unavailable  rate_limited  report_not_found  report_not_open  secret_detected  slug_locked  slug_taken  unknown_field  upload_expired  upload_incomplete  upload_not_found  upload_part_mismatch  upload_too_large  version_not_found  work_archived  work_published_immutable  work_quarantined  work_taken_down
```

### 3.2 运行期其余错误码（MCP 工具错误、内部映射、领域/扫描码；同属冻结词汇表）

**作品/版本草稿（0021）：** `invalid_files`、`files_too_large`、`invalid_preview_entry`、`version_not_draft`。

**候选新增（0017/远程 MCP）：** `invalid_target`、`insecure_transport`、`invalid_transfer_token`、`put_grant_disabled`、`put_grant_requires_mcp`、`put_grant_requires_ingress`、`upload_not_pending`、`upload_completing`、`upload_grant_consumed`、`upload_budget_exceeded`、`upload_size_mismatch`、`upload_not_ready`、`origin_not_allowed`、`unsupported_protocol_version`。

契约测试从运行时源码提取全部错误码字面量并逐字比对；新增错误码必须更新 golden，且 MCP `errorNextSteps` 覆盖（`TestP1MCPToolContract`）。

```text
account_disabled
approval_cancelled
approval_consumed
approval_denied
approval_expired
approval_self
aws_access_key
bearer_token
checksum_mismatch
cookie_required
csrf_invalid
dist_failed
empty_artifact
forbidden
generic_secret_assignment
git_import_failed
github_token
gitlab_token
gone
idempotency_conflict
invalid_artifact
invalid_params
invalid_token
last_admin
not_found
not_implemented
outcome_unknown
preview_unavailable
preview_unsupported_type
private_key
processing
requester_inactive
retry_same_key
slack_token
stale
tool_failed
unauthorized
unsupported
unsupported_action
username_taken
version_conflict
```

**旧错误码禁止回归：** `field_removed` 等 P1 前错误码不得出现（`legacyFields` 负控）。

## 4. MCP 工具与 scope（`tools/list` 唯一清单）

运行时 `Tools()` 共 **106** 个工具，scope 只能取 `yaji:read|social|feedback|publish|admin`。名单、scope、inputSchema 与描述摘要由 `backend/internal/contracttest/testdata/mcp_tools.golden` 和 `mcp_schemas.golden` 冻结。

### `yaji:admin`（22 个）

```text
yaji_admin_decide_report
yaji_admin_moderate_issue
yaji_admin_restore_version
yaji_admin_restore_work
yaji_admin_takedown_version
yaji_admin_takedown_work
yaji_approve_action
yaji_decide_appeal
yaji_deny_action
yaji_disable_member
yaji_enable_member
yaji_feature_work
yaji_get_admin_moderation
yaji_get_admin_overview
yaji_get_mirror_status
yaji_get_registry_health
yaji_list_admin_works
yaji_list_appeals
yaji_list_members
yaji_list_pending_approvals
yaji_list_reports
yaji_search_audit
```

### `yaji:feedback`（6 个）

```text
yaji_comment_issue
yaji_create_issue
yaji_create_topic
yaji_reply_to_topic
yaji_submit_report
yaji_update_issue
```

### `yaji:publish`（34 个）

```text
yaji_advance_task
yaji_archive_work
yaji_complete_upload
yaji_confirm_version_license
yaji_create_upload
yaji_create_version
yaji_create_work
yaji_delete_version
yaji_delete_work
yaji_get_upload_status
yaji_import_git_version
yaji_issue_upload_grant
yaji_manage_issue
yaji_manage_issue_labels
yaji_manage_topic_issue
yaji_publish_version
yaji_record_version_evidence
yaji_reissue_version
yaji_set_version_legal
yaji_set_version_prerelease
yaji_set_work_cover
yaji_set_work_kind
yaji_set_work_legal_defaults
yaji_set_work_settings
yaji_set_work_slug
yaji_set_work_tags
yaji_set_work_visibility
yaji_start_task
yaji_submit_appeal
yaji_unarchive_work
yaji_update_version
yaji_update_work
yaji_upload_part
yaji_withdraw_version
```

### `yaji:read`（36 个）

```text
yaji_get_account_analytics
yaji_get_approval
yaji_get_capability
yaji_get_creation_recipe
yaji_get_creator_impact
yaji_get_exhibition
yaji_get_gallery
yaji_get_guide
yaji_get_issue
yaji_get_notification_preferences
yaji_get_operation
yaji_get_package
yaji_get_task
yaji_get_topic
yaji_get_version
yaji_get_work
yaji_get_work_analytics
yaji_get_work_moderation
yaji_get_work_stats
yaji_list_issue_labels
yaji_list_issues
yaji_list_licenses
yaji_list_my_appeals
yaji_list_my_issues
yaji_list_my_reports
yaji_list_my_works
yaji_list_notifications
yaji_list_versions
yaji_list_work_topics
yaji_mark_notification_read
yaji_preview_action
yaji_resolve_dependencies
yaji_resolve_package
yaji_search_capabilities
yaji_search_works
yaji_whoami
```

### `yaji:social`（8 个）

```text
yaji_bookmark_work
yaji_create_download_ticket
yaji_edit_exhibition
yaji_fork_version
yaji_like_work
yaji_set_curation
yaji_set_notification_preferences
yaji_set_representative_work
```

## 5. Registry / 分发协议

- 协议 schema：`yaji-registry/v1`（`GET /api/registry/.well-known` 的 `schema`）；协议版本 `ProtocolVersion`。
- 分发格式：`tgz-v1`（`internal/dist.Format`；well-known `distFormat`；manifest `format`）。
- 端点：`.well-known`、`catalog`（`since`/`cursor`/`snapshot`）、`packument`、`manifest`、`dist`、`files`。
- 包名：`@owner/slug`（`packageid` 规则 + 同 owner 去重）；版本：SemVer（预发布 `latest`/`next` 语义固定，不回退）。
- 内容寻址：`blobs/sha256/<aa>/<bb>/<sha256>`、`manifests/sha256/<aa>/<bb>/<sha256>.json`；无公共 `/blobs/{hash}`。
- 镜像：proxy/sync 两模式，单一 origin 白名单，不转发访客 Cookie/Authorization，不记录访客身份。

## 6. 配置项（环境变量）

运行时配置键共 **75** 个（P4 新增：安全/限流/日志/可信代理/迁移超时/DB TLS/worker 健康阈值等）。生产秘密必须由部署方注入，不提交仓库。

### Git 导入

```text
YAJI_GIT_ALLOWED_HOSTS
YAJI_GIT_ALLOW_FILE
YAJI_GIT_ALLOW_INSECURE
YAJI_GIT_CA_FILE
YAJI_HEALTH_ANALYTICS_FIRST_RUN_GRACE
YAJI_HEALTH_ANALYTICS_STALE_AFTER
```

### 平台身份

专用 Agent 测试库使用 `YAJI_AGENT_OWNER_SUBJECT` 指定合成作品作者。

```text
YAJI_OIAM_ISSUER
YAJI_OIAM_INTERNAL_ORIGIN
YAJI_OIAM_SECRET_FILE
YAJI_OIAM_PUBLIC_CA_FILE
YAJI_INTERNAL_ADDR
YAJI_INTERNAL_CA_FILE
YAJI_INTERNAL_CERT_FILE
YAJI_INTERNAL_KEY_FILE
```

### 只读镜像

```text
YAJI_MIRROR_ADDR
YAJI_MIRROR_ADMIN_TOKEN
YAJI_MIRROR_CACHE_DIR
YAJI_MIRROR_HTTP_TIMEOUT
YAJI_MIRROR_MAX_BYTES
YAJI_MIRROR_MODE
YAJI_MIRROR_ORIGIN
YAJI_MIRROR_STALE_MAX
YAJI_MIRROR_STATUS_URL
YAJI_MIRROR_SYNC_INTERVAL
```

### 对象存储

```text
YAJI_S3_ACCESS_KEY
YAJI_S3_BUCKET
YAJI_S3_ENDPOINT
YAJI_S3_REGION
YAJI_S3_SECRET_KEY
```

### 核心/身份/日志/迁移

```text
YAJI_ADDR
YAJI_ALLOW_INSECURE_PUBLIC_HTTP
YAJI_COOKIE_SECURE
YAJI_DATABASE_URL
YAJI_DB_SSLROOTCERT
YAJI_DB_SSLMODE
YAJI_DEV_SEED
YAJI_INSTANCE_ID
YAJI_LOG_FORMAT
YAJI_LOG_LEVEL
YAJI_MIGRATION_TIMEOUT
YAJI_MODE
YAJI_PUBLIC_ORIGIN
YAJI_PUBLISH_REVIEW
YAJI_SESSION_SECRET
YAJI_STRICT_SECRETS
YAJI_TAKEDOWN_PUBLIC_STATUS
YAJI_TRUSTED_PROXY_CIDRS
YAJI_WEB_DIST
```

### 运营统计 worker

```text
YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS
YAJI_ANALYTICS_CLEANUP_INTERVAL
YAJI_ANALYTICS_ENABLED
YAJI_ANALYTICS_EVENT_RETENTION_DAYS
YAJI_ANALYTICS_INTERVAL
YAJI_ANALYTICS_LOOKBACK_DAYS
```

### 远程 MCP 候选（schema 2）

```text
YAJI_MCP_ALLOWED_ORIGINS
YAJI_UPLOAD_COMPLETION_LEASE
YAJI_UPLOAD_GRANT_TTL
YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER
YAJI_UPLOAD_PUT_GRANT_ENABLED
YAJI_UPLOAD_STATE_TTL
```

### 限流

```text
YAJI_RATE_LIMIT_ENABLED
YAJI_RATE_LIMIT_LOGIN_PER_MIN
YAJI_RATE_LIMIT_MCP_PER_MIN
YAJI_RATE_LIMIT_OAUTH_PER_MIN
YAJI_RATE_LIMIT_READ_PER_MIN
YAJI_RATE_LIMIT_UPLOAD_PER_MIN
```

### 预览站

```text
YAJI_PREVIEW_ADDR
YAJI_PREVIEW_BASE_URL
YAJI_PREVIEW_ENABLED
YAJI_PREVIEW_FRAME_ANCESTORS
YAJI_PREVIEW_HOST_MODE
YAJI_PREVIEW_WILDCARD_HOST
YAJI_OFFICE_CONVERTER_BIN
YAJI_OFFICE_CONVERTER_MAX_INPUT_BYTES
YAJI_OFFICE_CONVERTER_MAX_OUTPUT_BYTES
YAJI_OFFICE_CONVERTER_MAX_PAGES
YAJI_OFFICE_CONVERTER_TIMEOUT
```

## 7. 审计与事件字段

### 7.1 审计 `audit`（写操作/治理动作；`result` 只能是 success/denied/failed）

```text
action, actor_id, actor_type, created_at, id, meta, operation_id, reason, result, target_id, target_type
```

### 7.2 运营事件 `analytics_events`（保留 30 天，不含原始 IP/UA/Cookie）

```text
id, work_id, version_id, event_type, visitor_key, actor_id, source, occurred_at
```

### 7.3 作业/操作状态字段（可脚本采集）

```text
jobs: id, kind, status(running|succeeded|failed), actor_id, target_id, commit_sha, error, meta, started_at, finished_at
operations: id, action, actor_id, target_type, target_id, status(pending|succeeded|failed), result, error, created_at, updated_at
analytics_job_state: job(aggregate|cleanup), status(idle|running|ok|error), last_aggregated_day, last_run_at, last_success_at, last_error, detail, updated_at
retention_job_state (0016): job(notifications|audit|tickets|uploads), status(idle|running|ok|error|skipped), last_started_at, last_run_at, last_success_at, last_error, detail, updated_at
```

## 8. 已删除 / 禁止回归（旧契约）

旧字段：`recommendedVersionId`、`visibleVersionId`、`packageSha256`、`packageFilename`、`storagePrefix`、收藏 `versionId`、`feedbackSubmitted`、`field_removed`。

旧路由：`/api/transfers/downloads/by-id/{id}`、`/api/admin/quality`、`/api/works/{workId}/feedback`、`/api/feedback/{id}`、`/api/me/feedback`、`/feedback/{id}/track|resolve`。

旧 MCP 工具：`yaji_submit_feedback`、`yaji_list_my_feedback`、`yaji_track_feedback`、`yaji_resolve_feedback`、`yaji_list_feedback_todo`、`yaji_get_feedback`、`yaji_dismiss_report`、`yaji_admin_withdraw_version`。

守卫：`TestLegacyContractZeroOccurrences`（contracttest）+ `TestLegacyRoutesAndFieldsRemoved`（architecture）。负控/迁移/legacy 工具除外，并在 golden 中显式登记。

## 9. P4 安全/可观测新增契约面（不属于旧契约兼容范围）

**候选（远程 MCP schema 2）补充：** `/mcp` 路径级 protected-resource 元数据（resource=PublicOrigin/mcp）；工具发现按凭据过滤、仅可补授 scope 发 challenge；发布/可见性/Issue resolve 的类型化 `outcome`；`idempotency_conflict.details.reason=payload_mismatch` 与受权 `originalOperationId`；操作查询/重放按当前目标事实投影（`redacted`）；`yaji-admin cleanup-uploads` 清退命令与 `upload_orphan_objects` 责任台账。候选退出标准与证据见 `docs/verification/agent-cc-codex-2026-12-03/`。

- `GET /healthz` 扩展：DB ping / S3 探针 / analytics worker / mirror / migration 摘要；200/503 规则见 `docs/observability.md`。
- 限流：429 `rate_limited` + `Retry-After`（`YAJI_RATE_LIMIT_*` 可配置；现有错误码复用，不新增契约码）。
- 安全响应头：CSP/nosniff/Referrer-Policy/Permissions-Policy/HSTS（`docs/security-baseline.md`；nginx 层清单同文档 §4）。
- admin break-glass：**不实现**；未知管理路径 404、未认证管理接口 401（contracttest 固化，`TestNoBreakGlassAdminRoutes`）。

