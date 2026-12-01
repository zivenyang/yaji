# 雅集 P2 实施计划与契约冻结（Issues / 举报 / 通知 / 只读镜像）

**状态：** 2026-12-01 契约冻结（v1）。**基线：** `main@a0302dd` + docs-only `a236227`（P2 交接提示词）；工作分支 `p2-issues-mirror`（worktree：`.agents/worktrees/p2-issues-mirror`）。**设计依据：** `publish-model-redesign.md` v1.5 §3.7/§4.4/§4.5/§4.10/§4.11/§5/§6/§8、`registry-storage-mirror.md`、`architecture/policy-kernel.md`、`architecture/policy-exceptions.md`。

> 本文是 P2 并行实施的**唯一事实源**。实现与本文冲突时，先改本文并经 lead 裁决；handler/MCP/Web 不得各自解释契约。迁移编号：P1 已用 `0008–0012`，P2 使用 **`0013`**（设计文档里的 P2/0009 是旧编号，收口时修正）。

## 0. 范围与交付顺序

| 阶段 | 交付 |
|---|---|
| Sprint 1 | 0013 迁移（issues/reports/notifications、旧 report 迁移、feedback 删除）、policy 扩展、issues/reports/notifications 领域服务、旧 feedback 路由/工具删除 |
| Sprint 2 | HTTP API、MCP 工具、Web Issues/举报/通知/Studio/后台队列、破坏性计数 |
| Sprint 3 | `yaji-mirror` proxy/sync、ETag/缓存/purge、健康与部署 |
| Sprint 4 | 严格 e2e、迁移演练、浏览器走查、文档/契约收口、独立复评 |

**不做：** P3 日聚合/看板、P4 GA 收口、专用 SPA 预览、异步恶意扫描、协作者/所有权转让、Git LFS/OCI、依赖求解、全文搜索、Redis。**不保留**旧 feedback 兼容端点/工具/字段。

## 1. 迁移 0013（冻结）

文件：`backend/migrations/0013_p2_issues_reports_notifications.sql`，由迁移器事务包裹，可重复执行（幂等）。

### 1.1 执行顺序（不可调换）

1. `create table` issues 系列（issues/issue_comments/issue_labels/issue_label_links/issue_assignees/issue_events）。
2. `create table` reports、notifications。
3. 约束/索引/触发器：`works.issues_visibility` 私有不公开约束、`issues` 公开可见性触发器、notifications 去重唯一索引。
4. 旧 `feedback.kind='report'` → `reports`（先迁移数据）。
5. `drop table feedback`（后删除；P1 的 0012 已删除 quality 行，P2 只有 report 数据）。
6. 必须校验：空库 `0001→0013` 与 P1 库 `0012→0013` 都通过；失败整体回滚。

### 1.2 DDL（实现按此逐字落地，可加注释）

```sql
create table if not exists issues (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  number integer not null,
  author_id text not null references users(id) on delete cascade,
  title text not null,
  body text not null default '',
  state text not null default 'open' check (state in ('open','closed')),
  state_reason text check (state_reason in ('completed','not_planned','duplicate','invalid')),
  visibility text not null default 'internal' check (visibility in ('public','internal')),
  locked boolean not null default false,
  version_context_id text references work_versions(id) on delete set null,
  fixed_version_id text references work_versions(id) on delete set null,
  hidden_at timestamptz,
  hidden_by text references users(id) on delete set null,
  hidden_reason text,
  closed_by text references users(id) on delete set null,
  closed_at timestamptz,
  edited_at timestamptz,
  deleted_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null,
  unique (work_id, number)
);
create index if not exists issues_work_state_number_idx on issues (work_id, state, number);
create index if not exists issues_work_visibility_updated_idx on issues (work_id, visibility, updated_at desc);
create index if not exists issues_author_created_idx on issues (author_id, created_at desc);

create table if not exists issue_comments (
  id text primary key,
  issue_id text not null references issues(id) on delete cascade,
  author_id text not null references users(id) on delete cascade,
  body text not null,
  created_at timestamptz not null,
  edited_at timestamptz,
  deleted_at timestamptz
);
create index if not exists issue_comments_issue_created_idx on issue_comments (issue_id, created_at);

create table if not exists issue_labels (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  name text not null,
  color text not null default 'ededed',
  description text not null default '',
  created_at timestamptz not null,
  unique (work_id, name)
);
create unique index if not exists issue_labels_work_lower_name_idx on issue_labels (work_id, lower(name));

create table if not exists issue_label_links (
  issue_id text not null references issues(id) on delete cascade,
  label_id text not null references issue_labels(id) on delete cascade,
  primary key (issue_id, label_id)
);

create table if not exists issue_assignees (
  issue_id text not null references issues(id) on delete cascade,
  user_id text not null references users(id) on delete cascade,
  assigned_at timestamptz not null,
  primary key (issue_id, user_id)
);
create index if not exists issue_assignees_user_idx on issue_assignees (user_id);

create table if not exists issue_events (
  id text primary key,
  issue_id text not null references issues(id) on delete cascade,
  actor_id text references users(id) on delete set null,
  type text not null,
  payload jsonb not null default '{}'::jsonb,
  created_at timestamptz not null
);
create index if not exists issue_events_issue_created_idx on issue_events (issue_id, created_at);

create table if not exists reports (
  id text primary key,
  work_id text not null references works(id) on delete cascade,
  version_id text references work_versions(id) on delete set null,
  reporter_id text not null references users(id) on delete cascade,
  category text not null check (category in ('illegal','malware','privacy','copyright','harassment','hate','spam','impersonation','other')),
  detail text not null,
  status text not null default 'open' check (status in ('open','reviewing','resolved','dismissed')),
  internal_reason text,
  resolution text,
  handled_by text references users(id) on delete set null,
  handled_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null
);
create index if not exists reports_status_created_idx on reports (status, created_at desc);
create index if not exists reports_work_created_idx on reports (work_id, created_at desc);
create index if not exists reports_reporter_created_idx on reports (reporter_id, created_at desc);

create table if not exists notifications (
  id text primary key,
  user_id text not null references users(id) on delete cascade,
  type text not null check (type in ('issue_opened','issue_commented','issue_closed','issue_assigned','takedown','restored','appeal_decided','quarantined')),
  work_id text references works(id) on delete cascade,
  issue_id text references issues(id) on delete cascade,
  actor_id text references users(id) on delete set null,
  payload jsonb not null default '{}'::jsonb,
  dedupe_key text,
  read_at timestamptz,
  created_at timestamptz not null
);
create index if not exists notifications_user_created_idx on notifications (user_id, created_at desc);
create unique index if not exists notifications_user_dedupe_idx on notifications (user_id, dedupe_key) where dedupe_key is not null;

-- 私有作品不允许公开 Issues：DB 级兜底（应用层同样校验）。
alter table works drop constraint if exists works_issues_visibility_check;
alter table works add constraint works_issues_visibility_check
  check (visibility = 'public' or issues_visibility = 'internal') not valid;
alter table works validate constraint works_issues_visibility_check;

create or replace function yaji_works_issues_visibility_guard() returns trigger as $$
begin
  if new.visibility = 'private' then new.issues_visibility := 'internal'; end if;
  return new;
end $$ language plpgsql;
drop trigger if exists works_issues_visibility_trg on works;
create trigger works_issues_visibility_trg
  before insert or update of visibility, issues_visibility on works
  for each row execute function yaji_works_issues_visibility_guard();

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
```

### 1.3 旧 report 迁移（先迁移后 DROP）

- `feedback.kind='quality'` 已由 `0012` 删除；P2 **没有** quality→issues 数据，Issues 编号从 1 开始。
- `feedback.kind='report'` → `reports`：

```sql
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
drop table if exists feedback;
```

- 迁移后校验：`reports` 行数 = 迁移前 `feedback where kind='report'` 行数（写入迁移日志/测试断言），`feedback` 表不存在，旧路由/工具 grep=0。

### 1.4 回滚

原型阶段以事务回滚 + 备份恢复为主；不写 down migration。发布回滚 = 回退应用镜像 + `make restore` 备份；不得依赖旧 feedback 兼容路径。

## 2. 领域契约（冻结）

### 2.1 Issue

**JSON（列表项 / 详情共用 `issue`）：**

```json
{
  "id": "iss_...", "workId": "wk_...", "number": 12,
  "title": "...", "body": "...",
  "author": {"id": "usr_...", "displayName": "明镜"},
  "state": "open", "stateReason": null,
  "visibility": "public", "locked": false,
  "versionContextId": null, "fixedVersionId": null,
  "labels": [{"id": "lbl_...", "name": "bug", "color": "d73a4a", "description": ""}],
  "assignees": [{"id": "usr_...", "displayName": "林见"}],
  "commentCount": 3, "hidden": false,
  "createdAt": "...", "updatedAt": "...", "editedAt": null,
  "closedAt": null, "closedBy": null,
  "capabilities": {"canEdit": false, "canComment": true, "canClose": false, "canReopen": false,
                   "canLock": false, "canManage": false, "canDelete": false, "canSetVisibility": false}
}
```

**规则（实现事实源）：**

- `number` 作品内递增：事务内 `select id from works where id=$1 for update` 后取 `max(number)+1`；**禁止**仅靠 unique 冲突重试。
- 标题 2–120 字；正文 ≤8000 字；评论 ≤4000 字；均按 rune 计。
- 编辑保留 `edited_at` + `issue_events(type=edited)`；软删除 `deleted_at`（公开面 404，列表不出现，审计保留）。
- 状态机：`open --close(completed|not_planned|duplicate|invalid)--> closed --reopen--> open`；close 必须给 stateReason；reopen 清空 reason/closed_*。
- 锁定：锁定后仅作品所有者/管理员可评论（管理员只在其可读的公开 Issue 上）；锁定/解锁由所有者或管理员操作。
- 标签：作品级；首次读取/创建时懒初始化 `bug/enhancement/question`（`insert ... on conflict do nothing`），所有者可增删改；名称 1–30 字、颜色 `^[0-9a-fA-F]{6}$`。
- 指派：所有者可指派任意 active 用户；被指派者可自行取消；多人；重复指派幂等。
- 时间线：`issue_events` 记录 opened/edited/closed/reopened/locked/unlocked/labeled/unlabeled/assigned/unassigned/hidden/unhidden/deleted；payload 记录前后值。
- `fixedVersionId`：关闭为 `completed` 时可关联同作品、`status='published'`、`published_at` 晚于上下文版本（有上下文时）、未撤回/隔离的版本。版本不存在/不属于本作品 → `404 version_not_found`（与 P1 固定版语义一致）；版本存在但不合格 → `409 invalid_state`。
- `versionContextId`：可选，必须属于同作品；不阻塞发版，不自动切换。
- 归档：Issue 列表/详情仍可读；新建/评论/编辑/关闭/锁定/标签/指派/举报讨论全部 `409 work_archived`（举报仍允许，见 2.2）。
- 下架：仅所有者可读；公开面按配置 `410 work_taken_down`/`404`；写全部拒绝；恢复后按原状态读取。
- 管理员：**只对公开作品中的公开 Issue 有治理可见性**；可 hide/unhide 整条 Issue、删除违规评论；不能关闭/重开/加标签/改可见性/替作者做产品决策。隐藏 Issue 仅所有者与管理员可读（管理员见 hiddenReason），公开面/参与者 404。
- 限流（DB 计数，无 Redis）：同一用户同一作品 24h 新建 Issue ≤10、评论 ≤50；超限 `429 rate_limited`。

### 2.2 Report

```json
{
  "id": "rpt_...",
  "work": {"id": "wk_...", "title": "..."},
  "versionId": "ver_...", "category": "copyright", "detail": "...",
  "status": "open", "resolution": null,
  "createdAt": "...", "updatedAt": "...", "handledAt": null
}
```

管理员表示额外含 `reporter{id,displayName}`、`internalReason`、`handledBy`；**绝不**出现在提交者/公开/通知响应里。

- 分类：`illegal/malware/privacy/copyright/harassment/hate/spam/impersonation/other`；detail 10–4000 字；version 可选但必须属于目标作品。
- 提交：登录 + `yaji:feedback`；目标作品必须公开可读（private 404，P2 不做 break-glass）；归档作品允许举报，下架作品 410/404。
- 状态：`open → reviewing|resolved|dismissed`，`reviewing → resolved|dismissed`；终态再次处置 `409 report_not_open`。
- 处置：仅管理员 + `yaji:admin`；resolve/dismiss 必须给 internalReason（1–400）与 resolution（1–400，对提交者可见）；reviewing 只要求 internalReason。
- **不自动下架/撤回/关闭 Issue**；举报不进 Issue 列表。

### 2.3 Notification

- 类型与触发：`issue_opened`（作品所有者）、`issue_commented`（所有者 + Issue 作者 + 指派人，排除操作者）、`issue_closed`（Issue 作者 + 指派人，排除操作者）、`issue_assigned`（被指派人）、`takedown`/`restored`（作品所有者）、`appeal_decided`（申诉所有者）、`quarantined`（作品所有者）。
- payload 只含必要定位与公开信息：`{workId,issueId?,issueNumber?,commentId?,actionId?,versionId?,stateReason?,title?,actorDisplayName?}`；**禁止** reporter/reporterId、internalReason、私有来源、Cookie/Bearer。
- 去重：`dedupe_key` 例：`issue_opened:<issueId>`、`issue_commented:<commentId>:<userId>`、`issue_closed:<issueId>:<closedAtUnixNano>`、`takedown:<actionId>:<userId>`、`quarantined:<versionId>:<userId>`；唯一索引冲突时忽略。
- 自操作不通知自己。
- 已读：`read_at`；写已读只允许自己的通知。

## 3. HTTP 契约（冻结；Cache/Vary 由 policy 产生）

### 3.1 路由

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/works/{workId}/issues` | 列表；`state,label,author,limit,cursor`；匿名仅 effective public |
| POST | `/api/works/{workId}/issues` | 新建；`{title,body,visibility?,versionContextId?}`；201 |
| GET | `/api/works/{workId}/issues/{number}` | 详情；返回 `{issue,comments,timeline}`；number 也接受 `iss_` ID 的 `number` 定位由 work 作用域保证 |
| GET | `/api/issues/{issueId}` | 按 ID 读详情（同一权限） |
| PATCH | `/api/works/{workId}/issues/{number}` | 作者编辑 `{title?,body?}` / 作者或所有者关闭 `{state:"closed",stateReason}` / 重开 `{state:"open"}` / 所有者管理 `{locked?,labels?:[labelId],assignees?:[userId],visibility?,fixedVersionId?,deleted?:true}` |
| DELETE | `/api/works/{workId}/issues/{number}` | 所有者软删除；204 |
| POST | `/api/issues/{issueId}/comments` | `{body}`；201 |
| PATCH | `/api/issues/{issueId}/comments/{commentId}` | 作者编辑 `{body}` |
| DELETE | `/api/issues/{issueId}/comments/{commentId}` | 作者/所有者软删除 |
| GET | `/api/works/{workId}/labels` | 标签列表（懒初始化默认标签） |
| POST | `/api/works/{workId}/labels` | 所有者新建 `{name,color,description}` |
| PATCH | `/api/works/{workId}/labels/{labelId}` | 所有者编辑 |
| DELETE | `/api/works/{workId}/labels/{labelId}` | 所有者删除 |
| GET | `/api/me/issues` | `role=author|owner`（默认 author）；Studio 待办/我提交的 |
| POST | `/api/works/{workId}/reports` | `{category,detail,versionId?}`；201；替代 feedback report |
| GET | `/api/me/reports` | 我提交的举报状态；不含 internalReason |
| GET | `/api/admin/reports` | `status,category,workId,limit,cursor`；仅公开/已下架作品 |
| POST | `/api/admin/reports/{reportId}/decide` | `{decision:"reviewing"|"resolved"|"dismissed",internalReason,resolution?}` |
| POST | `/api/admin/issues/{issueId}/moderate` | `{action:"hide"|"unhide",reason}`；仅公开 Issue |
| DELETE | `/api/admin/issues/{issueId}/comments/{commentId}` | 管理员删除违规评论（body `{reason}`） |
| GET | `/api/me/notifications` | `unreadOnly=1,limit,cursor`；`{items,nextCursor,unreadCount}` |
| POST | `/api/me/notifications/read` | `{ids?:[],all?:true}` → `{updated,unreadCount}` |
| GET | `/api/admin/mirror` | 镜像健康摘要（`YAJI_MIRROR_STATUS_URL` 配置时探测；未配置 `{configured:false}`） |

**策略：** 所有新入口必须先 `policy.Evaluate*`；handler 只映射状态/写头。Issue 公开匿名读：`public, max-age=30, must-revalidate`；登录/参与者/内部：`private, no-store` + `Vary: Cookie, Authorization`；Report/Notification/Admin：恒 `private, no-store` + Vary；写响应恒 no-store。

### 3.2 错误码（新增/复用）

`issue_not_found` 404、`issue_locked` 409、`issues_disabled` 409、`report_not_open` 409、`report_not_found` 404、`comment_not_found` 404、`invalid_state` 409、`work_archived` 409、`work_taken_down` 410/404、`rate_limited` 429、`insufficient_scope` 403、`unauthorized` 401、`invalid` 400、`unknown_field` 400。镜像侧：`origin_unavailable` 502、`mirror_integrity_error` 502、`method_not_allowed` 405、`invalid_mirror_token` 401。

## 4. policy 扩展（冻结 Go 接口）

```go
// WorkFacts 增加 Issues 字段；既有 WorkFactsFrom 保持签名，IssuesEnabled 默认 true、
// IssuesVisibility 默认 internal（安全默认），由 issue 入口用 WorkFactsForIssues 覆盖。
type WorkFacts struct { /* 既有字段 */ IssuesEnabled bool; IssuesVisibility string }
func WorkFactsForIssues(base WorkFacts, enabled bool, visibility string) WorkFacts

type IssueFacts struct {
    ID, WorkID, AuthorID, Visibility, State string // Visibility = issues.visibility
    Locked, Deleted, Hidden, Participant bool      // Participant = 作者/指派人/评论者
}
type ReportFacts struct { ID, WorkID, ReporterID, Status string }

const (
    ActionReadIssue           Action = "read_issue"
    ActionWriteIssue          Action = "write_issue"
    ActionWriteComment        Action = "write_comment"
    ActionModerateIssue       Action = "moderate_issue"        // 所有者产品管理
    ActionAdminModerateIssue  Action = "admin_moderate_issue"  // 管理员违规处置
    ActionReadReport          Action = "read_report"
    ActionWriteReport         Action = "write_report"
    ActionAdminReport         Action = "admin_report"
    ActionReadNotification    Action = "read_notification"
)
func EvaluateIssue(v Viewer, w WorkFacts, f IssueFacts, action Action) Decision
func EvaluateReport(v Viewer, f ReportFacts, action Action) Decision // work 事实由调用方在 f 之外先按现有 ReadError 校验
func EvaluateNotification(v Viewer, ownerUserID string, action Action) Decision
// P2 补充（lead 裁决 2026-12-01）：
//   - 镜像管理入口无作品上下文，用独立 action；
//   - Issue 列表无单条 IssueFacts，用列表封装（等价 read_issue + 空 facts）。
const ActionAdminMirrorRead Action = "admin_read_mirror"
func EvaluateAdminMirror(v Viewer) Decision                 // admin+yaji:admin；恒 private,no-store
func EvaluateIssueList(v Viewer, w WorkFacts) Decision      // 列表级读：作品可读 + issuesEnabled；匿名仅 effective public
```

**决策表（必须逐条实现/测试）：**

| 动作 | 允许条件 | 拒绝 |
|---|---|---|
| read_issue | 作品可读（workstate.ReadError）；effective public = work.public + work.issues_visibility=public + issue.visibility=public + !hidden + !deleted；owner 可读本作品全部（含 internal/hidden，不含 deleted）；participant 可读 internal；admin 仅 effective public | deleted/hidden 对非 owner/admin 404；private 作品 404；下架 410/404（owner 除外）；内部非参与者 404 |
| write_issue | 登录；作品 public（private 仅 owner）；issues_enabled；!archived；!taken_down；visibility=public 要求作品 public | 401/403/409/410 |
| write_comment | 登录；Issue 可读；!archived；!taken_down；locked 时仅 owner/admin | 401/404/409/410 |
| moderate_issue | 登录 owner；!archived；!taken_down | 403/409/410；admin 不得用此动作 |
| admin_moderate_issue | admin 角色 + `yaji:admin`；作品 public；Issue effective public | 403/404 |
| read_report | 提交者本人；或 admin+yaji:admin（队列仅 public/taken_down ever_public） | 404 |
| write_report | 登录 + feedback scope；作品公开可读（private 404）；下架 410/404 | 401/403/404/410 |
| admin_report | admin+yaji:admin | 403 |
| read_notification | `v.UserID == ownerUserID` | 404（不泄露存在性） |

- 新 action 加入 `architecture` 静态守卫：`policy` 是唯一产生 Cache/Vary/HTTP 状态的地方；issue/report/notification handler 对比 `visibility==` 授权 → 守卫失败。
- 缓存：匿名 effective public Issue 列表/详情 `CachePublic30s`；其余 `CachePrivateNoStore` + `VaryIdentity`。Report/Notification 永远 private no-store。

## 5. MCP 工具（冻结；全部经 `internalCall`，与 HTTP 同语义）

| 工具 | scope | 映射 |
|---|---|---|
| `yaji_list_issues` | read | GET `/api/works/{workId}/issues` |
| `yaji_get_issue` | read | GET `/api/works/{workId}/issues/{number}`（或 issueId） |
| `yaji_list_issue_labels` | read | GET `/api/works/{workId}/labels` |
| `yaji_list_notifications` | read | GET `/api/me/notifications` |
| `yaji_mark_notification_read` | read | POST `/api/me/notifications/read` |
| `yaji_list_my_reports` | read | GET `/api/me/reports`（保留工具名，换新契约） |
| `yaji_create_issue` | feedback | POST `/api/works/{workId}/issues` |
| `yaji_comment_issue` | feedback | POST `/api/issues/{issueId}/comments` |
| `yaji_update_issue` | feedback | PATCH 自身 Issue（标题/正文/关闭/重开） |
| `yaji_submit_report` | feedback | POST `/api/works/{workId}/reports`（保留工具名，参数换新） |
| `yaji_manage_issue` | publish | PATCH 所有者管理（locked/labels/assignees/visibility/fixedVersionId/delete） |
| `yaji_manage_issue_labels` | publish | POST/PATCH/DELETE labels |
| `yaji_list_reports` | admin | GET `/api/admin/reports` |
| `yaji_admin_decide_report` | admin | POST `/api/admin/reports/{id}/decide` |
| `yaji_admin_moderate_issue` | admin | POST `/api/admin/issues/{id}/moderate` / DELETE 违规评论 |
| `yaji_get_mirror_status` | admin | GET `/api/admin/mirror` |

**删除：** `yaji_get_feedback`、`yaji_dismiss_report`、任何 quality 工具与旧 feedback 路由。**nextSteps：** 401→`yaji_whoami`/OAuth；403→所需 scope；404→`yaji_list_issues`/`yaji_get_work`；409 issue_locked→`yaji_manage_issue`；report_not_open→`yaji_list_reports`；work_archived→`yaji_unarchive_work`；work_taken_down→`yaji_get_work_moderation`；镜像 origin 不可用→`yaji_get_mirror_status`。

## 6. 破坏性变更（同批）

- `GET /api/me` stats：`feedbackSubmitted` **删除**，新增 `issuesSubmitted`、`reportsSubmitted`。
- `GET /api/admin/overview`：`{openReports,openIssues,unreadNotifications,openAppeals,quarantinedVersions,failedJobs,activeMembers}`（manual 模式另含 `pendingApprovals`）。不再出现 quality 计数。
- 旧路由删除：`POST /api/works/{workId}/feedback`、`GET /api/feedback/{id}`、`GET /api/me/feedback`、`POST /api/feedback/{id}/dismiss`；`backend/internal/api/feedback.go` 删除。
- 旧 MCP 工具/别名删除；Web 旧 feedback UI/类型/api 方法删除。
- 现有 P1 测试/文档/契约同步更新，不保留兼容分支。

## 7. 只读镜像契约（冻结）

### 7.1 服务与配置

- 独立二进制 `cmd/yaji-mirror` + `internal/mirror`；仅复制公开包 Registry 数据（packument/manifest/dist/files），**不复制** DB、用户、社交、统计、审计、私有内容。
- 配置：`YAJI_MIRROR_MODE=proxy|sync`、`YAJI_MIRROR_ORIGIN`（必填，单实例白名单）、`YAJI_MIRROR_CACHE_DIR`、`YAJI_MIRROR_ADDR`（默认 `:8089`）、`YAJI_MIRROR_ADMIN_TOKEN`（可选，purge）、`YAJI_MIRROR_SYNC_INTERVAL`（默认 5m）、`YAJI_MIRROR_HTTP_TIMEOUT`（默认 30s）、`YAJI_MIRROR_MAX_BYTES`（默认 100MiB）、`YAJI_MIRROR_STALE_MAX`（默认 24h）。
- 不用新增 Go 依赖（stdlib + 现有 `httpx`），缓存 = 文件系统 + JSON 索引（原子写）。

### 7.2 端点（mirror 自身）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/healthz` | `{status,mode,origin,protocol:1}`；不查询 origin |
| GET | `/api/mirror/status` | `{mode,origin,cacheDir,packuments,manifests,dists,staleItems,lastSyncAt,lastError,healthy}`；不含凭据 |
| GET | `/api/registry/.well-known` | 透传/缓存 origin |
| GET | `/api/registry/catalog` | `cursor,since`；sync 增量 |
| GET | `/api/registry/packages/{owner}/{slug}` | packument；短 TTL |
| GET | `/api/registry/packages/{owner}/{slug}/{versionOrTag}` | manifest |
| GET | `/api/registry/packages/{owner}/{slug}/{version}/dist` | tarball；版本作用域 |
| GET | `/api/registry/packages/{owner}/{slug}/{version}/files/{path...}` | 文件预览 |
| POST | `/api/mirror/purge` | Bearer `YAJI_MIRROR_ADMIN_TOKEN`；`{owner,slug,version?}`；未配置 token → 404 |

- 其他方法/路径：`405 method_not_allowed` + `Allow: GET, HEAD`（写请求 405/403，不得转发）。
- 响应头：`X-Yaji-Origin: <origin>`、`X-Yaji-Mirror: proxy|sync`、`X-Yaji-Protocol: 1`；转发/生成 `ETag`，支持 `If-None-Match → 304`；**不转发 Cookie/Authorization**，回源请求不带访客凭据；不记录访客身份。
- 缓存 TTL：packument 30s revalidate；manifest 60s；dist/files 60s；**禁止 immutable**。`sync` 模式本地可离线读；proxy 模式 origin 不可达时，已缓存公开对象可在 `STALE_MAX` 内继续提供并加 `X-Yaji-Stale: 1` + `Warning: 110`；未知包 → 502 `origin_unavailable`，不回源到其他实例。
- 下架/转私/撤回：origin packument 变 404/410 或 catalog 消失 → 立即停止分发；sync 每轮重验已缓存包的 packument（不依赖 catalog tombstone），404/410 → purge 该包全部缓存；proxy 每次请求先校验 packument/版本 allowlist，失败即 purge 并返回 origin 状态。
- 完整性：校验 dist sha256 与 manifest `dist.sha256`；损坏 → 删除缓存并 502 `mirror_integrity_error`，不得返回坏字节。
- 安全：仅回源白名单 origin；TLS 校验；不跟随非白名单重定向；限制大小/超时；缓存目录不可包含来源凭据。

### 7.3 部署

- `docker-compose.yml` 新增 `mirror` profile 服务（不默认启动，不改源站写路径）；`deploy/mirror/` 放 Dockerfile/示例 env（无秘密）。
- 源站后台 `GET /api/admin/mirror`：当 `YAJI_MIRROR_STATUS_URL` 配置时探测镜像 `/api/mirror/status` 并返回 `{configured,url,healthy,mode,staleItems,lastSyncAt,lastError,checkedAt}`；未配置返回 `{configured:false}`；2s 超时；响应 admin only + no-store。

## 8. 文件写入边界（同一文件同一时间只有 owner）

| owner | 写入范围 |
|---|---|
| lead | `docs/**`（除 verification/review 由 QA/reviewer 写）、`Makefile`、`backend/internal/architecture/**`、最终集成修复（先协调） |
| backend-platform | `backend/migrations/0013_*.sql`、`backend/internal/policy/**`、`backend/internal/notifications/**`、`backend/internal/api/server.go`、`mcp_p2_tools.go`、`mcp_backend.go`、`notifications_handlers.go`、`admin.go`、`admin_mirror.go`、`auth_handlers.go`、`feedback.go`（删除） |
| backend-issues | `backend/internal/issues/**`、`backend/internal/reports/**`、`backend/internal/api/issues_handlers.go`、`reports_handlers.go`、`issues_p2_types.go`、`reports_p2_types.go` |
| backend-mirror | `backend/cmd/yaji-mirror/**`、`backend/internal/mirror/**`、`deploy/mirror/**`、`docker-compose.yml` |
| frontend | `web/src/**`、`web/tests/**` |
| qa-e2e | `scripts/p2-*.sh`、`docs/verification/p2/**` |
| reviewer | `docs/review/p2-*.md`（只读代码） |

跨 owner 修改必须先发消息协调并在任务板记录。`model.go` 默认不动；需要共享类型时新增 `issues_p2_types.go`/`reports_p2_types.go`。

## 9. 验收与门禁

- `make verify`（go vet/build/Go 单测 + Web typecheck/test/build）。
- `cd backend && go test ./internal/architecture -count=1`；`make verify-architecture`（`YAJI_ARCH_STRICT_ROUTES=1`，入口矩阵覆盖 issues/reports/notifications/mirror）。
- `make test-integration`（隔离 PG+RustFS；禁止开发库）。
- `make smoke` / `make docker-smoke`（P2 契约；旧 feedback 路由/工具不存在）。
- `scripts/p2-e2e.sh` 严格模式：HTTP+MCP 10 类场景（公开/内部 Issue、所有者控制、举报、通知、归档/下架/隔离、Agent-only、镜像 proxy/sync、Web 语义）。
- `scripts/p2-mirror-e2e.sh`：冷/热缓存、ETag、origin 不可达 stale、sync 增量/tombstone、private/takedown purge、写 405、无 Cookie/Bearer 转发。
- `scripts/p2-migration-drill.sh`：P1 库→0013、旧 report 迁移、feedback 删除、空库、备份恢复。
- 浏览器走查：1440/390/320、明暗、中英；Issue 公开/内部、举报、通知、Studio、后台。
- 独立 reviewer 在新 SHA 复跑并签署；旧 PASS 不复用。

## 10. 风险 / 回滚 / P3 遗留

| 风险 | 缓解 |
|---|---|
| 迁移破坏性误删 report | 先迁移后 DROP + 行数校验 + 备份演练；失败事务回滚 |
| policy 绕过 | 唯一 Evaluate + 静态守卫 + reviewer 逐入口检查 |
| 举报人/私有来源泄漏 | 响应裁剪 + 通知 payload 白名单 + e2e 负控 |
| 镜像继续分发下架内容 | packument 每次校验 + sync 重验 + purge + 短 TTL；stale 上限 |
| Issue 垃圾/骚扰 | 限流、锁定、软删、举报、所有者管理；不做自动语义审核 |
| 旧 feedback 残留 | 路由/工具/UI/字段 grep=0 + 架构守卫 |

**回滚：** 应用镜像回退 + 备份恢复；不保留旧 feedback 双轨。**P3 遗留：** 日聚合/看板、来源与版本分布、Issue 全文搜索、break-glass 私有调查、邮件/Webhook 通知、镜像完整 Web/SPA 预览。

---

## 11. 实施结果与证据（2026-12-01）

**状态：** P2 已实施并通过最终门禁与独立复评 **PASS**（2026-12-01）。迁移编号 **0013**（取代设计稿早期 0009）；runtime 冻结提交 `834ef75`，最终 QA 证据提交 `e7a4527`/`abec3bb`，runId `20261201T1535-final`；独立评审报告 `docs/review/p2-final-review.md`（agent-6 主评）与 `docs/review/p2-final-review-agent7.md`（agent-7 交叉核验），预评审见 `docs/review/p2-review-pre-*.md`。

### 11.1 交付

| 层 | 交付 |
|---|---|
| 迁移 | `backend/migrations/0013_p2_issues_reports_notifications.sql`：issues/issue_comments/issue_labels/issue_label_links/issue_assignees/issue_events/reports/notifications；旧 `feedback.kind='report'` → reports（状态映射/category=other/internal_reason/时间戳/detail 拼接）；随后 `drop table feedback`；works/issues 可见性触发器；notifications dedupe 唯一索引；幂等复跑 |
| 领域 | `backend/internal/issues`（编号/可见性/状态机/锁定/软删/hidden/标签/指派/评论/时间线/限流/fixedVersion 原子关闭/通知）、`backend/internal/reports`（私密治理/状态机/不自动下架）、`backend/internal/notifications`（emit/list/mark-read/去重） |
| policy | `p2_issues.go`：IssueFacts/ReportFacts、read_issue/write_issue/write_comment/moderate_issue/admin_moderate_issue/read_report/write_report/admin_report/read_notification、IssueList/AdminMirror；缓存/Vary/错误码统一 |
| HTTP | §3.1 全部 P2 路由；旧 feedback 路由删除；`/api/me` 破坏性计数；admin overview 新计数；严格 JSON `unknown_field`；WorkCard `issues{enabled,visibility,openCount}` 真实计数 |
| MCP | 16 个 P2 工具（Issues/举报/通知/镜像健康）经 internalCall 与 HTTP 同语义；旧 feedback 工具删除 |
| Web | Issue 列表/详情/评论/标签/指派/锁定/关闭/软删；举报对话框；通知中心；Studio 待办/我提交的；后台举报队列/Issue 违规处置/镜像健康；旧 feedback UI/类型删除 |
| 镜像 | `cmd/yaji-mirror` + `internal/mirror`：proxy/sync、catalog 增量、packument/manifest/dist/files、ETag/304、stale、takedown/private purge、只读 405、不转发 Cookie/Bearer、完整性校验、健康/状态、purge token；`docker-compose.yml` mirror profile + `deploy/mirror/` |

### 11.2 门禁证据（最终 SHA 以实际运行记录为准）

| 门禁 | 命令 | 结果 |
|---|---|---|
| 全量静态/单测/Web 构建 | `make verify` | PASS（gofmt/vet/build/Go 单测/Web typecheck+test+build） |
| 架构静态守卫 | `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | PASS（P2 入口 policy 检查、旧 feedback needle、路由差集、P2 policy 矩阵） |
| 隔离集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | PASS：1106 PASS / 3 SKIP / 0 FAIL（required 31 全过）；runId `20261201125526-93678`，metadata `gitCommit=428cb77`；3 SKIP 均为 MockLDAP 环境型（需外部 LDAP，P2 范围外）；证据 `docs/verification/p1-remediation/integration-runs/20261201125526-93678/` |
| 本地 smoke | `go run ./cmd/yaji-smoke`（隔离 allowlist） | PASS 52 / FAIL 0 |
| 容器栈 smoke | `docker-smoke`（一次性 project + rebuild） | PASS 容器断言 36 / FAIL 0，含完整 smoke 52/0 |
| 严格 e2e | `scripts/p2-e2e.sh`（隔离栈） | PASS 101 / FAIL 0 / SKIP 0（10 类场景 + owner scope/cursor/effective-internal/private decide/openCount 回归）；证据 `docs/verification/p2/20261201T1535-final/e2e` |
| 镜像 e2e | `scripts/p2-mirror-e2e.sh` | PASS 40 / FAIL 0 / SKIP 0；证据 `.../1535-final/mirror` |
| 迁移演练 | `scripts/p2-migration-drill.sh` | PASS 57 / FAIL 0 / SKIP 0（P1 库→0013/空库/备份恢复/失败回滚）；证据 `.../1535-final/migration` |
| 负控/自检 | `scripts/p2-negative-controls.sh` + 四脚本 `--self-verify`/`--dry-run` | 负控 13/13 按预期；e2e self-verify 11/11、mirror 10/10、migration 9/9；`.../1535-final/negative`、`.../1535-selfcheck`、`.../1535-selfverify` |
| 浏览器走查 | headless Chrome CDP（1440/390/320、明暗、中英） | `docs/verification/p2-web/` 20 张截图 + walkthrough JSON；Runtime.exceptionThrown=0 |
| 独立复评 | agent-6 主评 + agent-7 交叉核验（新 SHA 串行复跑四门禁/架构/vet/migrate） | **PASS**；`docs/review/p2-final-review.md`、`docs/review/p2-final-review-agent7.md`；接受残余：A3 游标 fail-closed 分页截断、A4 文件级守卫粒度 → P3 加固 |

**迁移说明：** 只在 P1 `0008–0012` 之后追加 `0013`，未修改历史迁移；`feedback` 在 report 行迁移后删除。回滚：事务回滚 + 备份恢复（`make restore`），不做 down migration、不保留旧 feedback 兼容路径。

**镜像部署：** `docker compose --profile mirror up -d --build mirror`（默认 origin `http://app:8088`，宿主端口 `YAJI_MIRROR_PORT` 默认 18090）；独立二进制配置见 `deploy/mirror/README.md` 与 `env.example`；生产秘密（`YAJI_MIRROR_ADMIN_TOKEN`）由受控渠道注入，不入库。

### 11.3 已知限制与 P3 遗留

- 镜像 proxy 的 packument/manifest/dist TTL 为 30/60s，下架传播在该窗口内完成；需要零窗口时使用 `POST /api/mirror/purge`（运维 token）。sync 模式传播受同步间隔（默认 5m）限制。
- 未做（P3/P4 或明确非目标）：日聚合/看板、Issue 全文搜索、break-glass 私有内容调查、邮件/Webhook 通知、完整 Web 镜像、SPA 专用预览、异步恶意扫描、协作者/所有权转让、Redis。
- 镜像 P2 仍为只读包 Registry；完整 Web/Issue 只读镜像不在本阶段。
