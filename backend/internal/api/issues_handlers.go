package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/policy"
)

// 本文件实现 P2 Issues HTTP 入口（docs/api-contract.md §6.1）。
//
// 授权纪律：
//   - 每个入口先经 policy.EvaluateIssue*；handler 只把 Decision 映射为状态/缓存头；
//   - handler 不比较 visibility/moderation，不自行写缓存头（一律用 policy helper）；
//   - 作者/所有者身份是产品规则（非可见性授权），由 internal/issues 纯规则函数判定。

// ---------- 通用 helper ----------

func (s *Server) issueService() *issues.Service { return issues.New(s.Store) }

// issueWorkFacts 用作品真实 Issues 设置构造策略事实（否则缺省 internal 会漏掉公开 Issue）。
func (s *Server) issueWorkFacts(work *model.Work) policy.WorkFacts {
	return access.IssueWork(work)
}

// issuePolicyFacts 把领域行投影成策略事实。
func issuePolicyFacts(issue *issues.Issue) policy.IssueFacts {
	return policy.IssueFacts{
		ID: issue.ID, WorkID: issue.WorkID, AuthorID: issue.AuthorID,
		Visibility: issue.Visibility, State: issue.State,
		Locked: issue.Locked, Deleted: issue.Deleted(), Hidden: issue.Hidden(),
		Participant: issue.Participant,
	}
}

// issueDecision 是 Issue 动作的唯一策略调用点。
func (s *Server) issueDecision(r *http.Request, work *model.Work, issue *issues.Issue, action policy.Action) policy.Decision {
	return policy.EvaluateIssue(access.FromActor(s.actor(r)), s.issueWorkFacts(work), issuePolicyFacts(issue), action)
}

// writeIssueError 把 Issues 领域错误映射为统一 JSON 错误；未知错误不泄露内部细节。
func (s *Server) writeIssueError(w http.ResponseWriter, r *http.Request, err error) {
	if de := issues.AsError(err); de != nil {
		httpx.WriteError(w, r, httpx.Err(de.Status, de.Code, de.Message))
		return
	}
	s.logger.Error("issues 操作失败", "error", err, "pattern", r.Pattern)
	httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "服务器内部错误，请稍后重试"))
}

// issueToolError 把 Issue 领域错误投影为 MCP 工具错误（不经过内部 HTTP）。
func issueToolError(err error) *mcp.ToolError {
	if de := issues.AsError(err); de != nil {
		return toolErr(de.Code, de.Message, errorNextSteps(de.Code))
	}
	return toolErr("internal", "Issue 操作失败", errorNextSteps("internal"))
}

// viewerUserID 返回当前查看者 ID（匿名返回空串，用于参与者事实统计）。
func (s *Server) viewerUserID(r *http.Request) string {
	if actor := s.actor(r); actor != nil {
		return actor.User.ID
	}
	return ""
}

// requireIssueManageScope 强制所有者 Issue 管理动作的 yaji:publish scope。
//
// 与 MCP yaji_manage_issue / yaji_manage_issue_labels 声明的 scope 一致；只读或
// yaji:feedback Bearer 的作品所有者不得通过 HTTP 执行产品管理（锁定/标签/指派/
// 可见性/删除/关闭他人 Issue 等）。作者本人编辑/关闭自己的 Issue 仍走 feedback。
func (s *Server) requireIssueManageScope(w http.ResponseWriter, r *http.Request) bool {
	actor := s.actor(r)
	if actor == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作"))
		return false
	}
	if !actor.HasScope(auth.ScopePublish) {
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "insufficient_scope",
			"当前授权缺少作用域 yaji:publish"))
		return false
	}
	return true
}

// requireIssueReadable 执行 read_issue 策略判定并写入策略缓存头。
func (s *Server) requireIssueReadable(w http.ResponseWriter, r *http.Request, work *model.Work, issue *issues.Issue) bool {
	d := s.issueDecision(r, work, issue, policy.ActionReadIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, policy.MetadataCacheControl(d), policy.VaryHeader(d))
	return true
}

// resolveIssue 按作品内 number 或 iss_ ID 定位 Issue（work 作用域保证不跨作品）。
func (s *Server) resolveIssue(r *http.Request, workID, numberOrID string) (*issues.Issue, error) {
	viewerID := s.viewerUserID(r)
	svc := s.issueService()
	if strings.HasPrefix(numberOrID, "iss_") {
		issue, err := svc.GetByID(r.Context(), numberOrID, viewerID)
		if err != nil {
			return nil, err
		}
		if issue.WorkID != workID {
			return nil, issues.ErrIssueNotFound()
		}
		return issue, nil
	}
	number, err := strconv.Atoi(numberOrID)
	if err != nil || number < 1 {
		return nil, issues.ErrIssueNotFound()
	}
	return svc.GetByNumber(r.Context(), workID, number, viewerID)
}

// buildIssueView 组装契约 IssueView；capabilities 全部来自 policy 决策。
func (s *Server) buildIssueView(r *http.Request, work *model.Work, issue *issues.Issue) issueView {
	labels := make([]issueLabelView, 0, len(issue.Labels))
	for _, l := range issue.Labels {
		labels = append(labels, issueLabelView{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description})
	}
	assignees := make([]model.UserRef, 0, len(issue.Assignees))
	for _, a := range issue.Assignees {
		assignees = append(assignees, model.UserRef{ID: a.ID, DisplayName: a.DisplayName})
	}
	view := issueView{
		ID: issue.ID, WorkID: issue.WorkID, Number: issue.Number,
		Title: issue.Title, Body: issue.Body,
		Author:             model.UserRef{ID: issue.AuthorID, DisplayName: issue.AuthorDisplayName},
		State:              issue.State,
		StateReason:        issue.StateReason,
		Visibility:         issue.Visibility,
		Locked:             issue.Locked,
		VersionContextID:   issue.VersionContextID,
		FixedVersionID:     issue.FixedVersionID,
		AuthorVerification: issue.AuthorVerification,
		Labels:             labels,
		Assignees:          assignees,
		CommentCount:       issue.CommentCount,
		Hidden:             issue.Hidden(),
		CreatedAt:          issue.CreatedAt,
		UpdatedAt:          issue.UpdatedAt,
		EditedAt:           issue.EditedAt,
		ClosedAt:           issue.ClosedAt,
		ClosedBy:           issue.ClosedBy,
		Capabilities:       issueCapabilitiesView{},
	}
	if actor := s.actor(r); actor != nil && actor.IsAdmin() {
		// 管理员治理表示可见 hiddenReason；提交者/公开面不返回。
		view.HiddenReason = issue.HiddenReason
	}
	view.Capabilities = s.buildIssueCapabilities(r, work, issue)
	return view
}

// buildIssueCapabilities 由 policy 决策推导能力位（作者/所有者身份只用于产品规则收窄）。
func (s *Server) buildIssueCapabilities(r *http.Request, work *model.Work, issue *issues.Issue) issueCapabilitiesView {
	viewer := access.FromActor(s.actor(r))
	facts := issuePolicyFacts(issue)
	workFacts := s.issueWorkFacts(work)
	writeOK := policy.EvaluateIssue(viewer, workFacts, facts, policy.ActionWriteIssue).Allowed
	commentOK := policy.EvaluateIssue(viewer, workFacts, facts, policy.ActionWriteComment).Allowed
	moderateOK := policy.EvaluateIssue(viewer, workFacts, facts, policy.ActionModerateIssue).Allowed
	actor := s.actor(r)
	actorID := ""
	if actor != nil {
		actorID = actor.User.ID
	}
	isOwner := actorID != "" && actorID == work.OwnerID
	isAuthor := actorID != "" && actorID == issue.AuthorID
	canEditContent := (writeOK && isAuthor) || (moderateOK && isOwner)
	canChangeState := issues.CanChangeState(issue.AuthorID, actorID, isOwner) && (writeOK || moderateOK)
	return issueCapabilitiesView{
		CanEdit:          canEditContent && issue.DeletedAt == nil,
		CanComment:       commentOK && issue.DeletedAt == nil,
		CanClose:         canChangeState && issue.State == issues.StateOpen,
		CanReopen:        canChangeState && issue.State == issues.StateClosed,
		CanLock:          moderateOK,
		CanManage:        moderateOK,
		CanDelete:        moderateOK,
		CanSetVisibility: moderateOK,
	}
}

func issueCommentViewFrom(c *issues.Comment) issueCommentView {
	return issueCommentView{
		ID: c.ID, IssueID: c.IssueID,
		Author: model.UserRef{ID: c.AuthorID, DisplayName: c.AuthorDisplayName},
		Body:   c.Body, CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
	}
}

func issueEventViewFrom(e *issues.Event) issueEventView {
	view := issueEventView{ID: e.ID, Type: e.Type, Payload: e.Payload, CreatedAt: e.CreatedAt}
	if e.ActorID != nil {
		display := ""
		if e.ActorDisplayName != nil {
			display = *e.ActorDisplayName
		}
		view.Actor = &model.UserRef{ID: *e.ActorID, DisplayName: display}
	}
	return view
}

// Updated lists use the same stable descending (updated_at, id) order.
func updatedCursor(at time.Time, id string) string {
	return httpx.EncodeCursor(httpx.Cursor{"u": at.UTC().Format(time.RFC3339Nano), "id": id})
}

func encodeIssueCursor(issue *issues.Issue) string {
	return updatedCursor(issue.UpdatedAt, issue.ID)
}

func decodeCursor(raw string, timeKey string) (*time.Time, string, error) {
	cursor, err := httpx.DecodeCursor(raw)
	if err != nil {
		return nil, "", err
	}
	if cursor == nil {
		return nil, "", nil
	}
	timeRaw, _ := cursor[timeKey].(string)
	id, _ := cursor["id"].(string)
	if timeRaw == "" || id == "" {
		return nil, "", httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确")
	}
	t, err := time.Parse(time.RFC3339Nano, timeRaw)
	if err != nil {
		return nil, "", httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确")
	}
	t = t.UTC()
	return &t, id, nil
}

// ---------- 列表 / 创建 ----------

// handleListIssues 是 GET /api/works/{workId}/issues。
func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	viewer := access.FromActor(s.actor(r))
	participant, err := s.issueService().WorkParticipant(r.Context(), work.ID, s.viewerUserID(r))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	listDecision := policy.EvaluateIssueList(viewer, s.issueWorkFacts(work), participant)
	if !listDecision.Allowed {
		s.writePolicyError(w, r, listDecision)
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state != "" && !issues.ValidState(state) {
		httpx.WriteError(w, r, s.invalid("state 只能是 open 或 closed"))
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 30, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	before, beforeID, err := decodeCursor(r.URL.Query().Get("cursor"), "u")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page, err := s.issueService().List(r.Context(), issues.ListFilter{
		WorkID:        work.ID,
		State:         state,
		Label:         strings.TrimSpace(r.URL.Query().Get("label")),
		AuthorID:      strings.TrimSpace(r.URL.Query().Get("author")),
		ViewerID:      s.viewerUserID(r),
		Limit:         limit,
		BeforeUpdated: before,
		BeforeID:      beforeID,
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	items := make([]issueView, 0, len(page.Items))
	var lastVisible *issues.Issue
	for i := range page.Items {
		issue := &page.Items[i]
		d := policy.EvaluateIssue(viewer, s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue)
		if !d.Allowed {
			continue // 逐条 effective 可见性过滤（匿名仅公开、内部仅参与者/owner）
		}
		items = append(items, s.buildIssueView(r, work, issue))
		lastVisible = issue
	}
	openCount, closedCount, cerr := s.issueCountsForList(r, work)
	if cerr != nil {
		s.writeIssueError(w, r, cerr)
		return
	}
	resp := issueListResponse{Items: items, OpenCount: openCount, ClosedCount: closedCount}
	// 游标只从“实际返回的可见 Issue”编码：被过滤掉的 internal/hidden Issue
	// 不得通过 nextCursor 泄露 id/updatedAt；整页被过滤时 fail closed 不返回游标。
	if page.HasMore && lastVisible != nil {
		resp.NextCursor = encodeIssueCursor(lastVisible)
	}
	httpx.SetCache(w, policy.MetadataCacheControl(listDecision), policy.VaryHeader(listDecision))
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// issueCountsForList 返回当前查看者可见的 Issue 总数（不分页/不按筛选），
// 与 WorkCard/策略口径一致：owner 含内部/hidden；其他仅 effective public。
func (s *Server) issueCountsForList(r *http.Request, work *model.Work) (int64, int64, error) {
	actor := s.actor(r)
	owner := actor != nil && actor.User.ID == work.OwnerID
	viewerID := ""
	if actor != nil {
		viewerID = actor.User.ID
	}
	var open, closed int64
	err := s.Store.QueryRow(r.Context(), `select
			count(*) filter (where state='open'),
			count(*) filter (where state='closed')
		from issues i
		where i.work_id=$1 and i.deleted_at is null
		  and ($2::boolean or (i.hidden_at is null and (
			i.visibility='public'
			or (i.visibility='internal' and (
				i.author_id=$3
				or exists (select 1 from issue_assignees a where a.issue_id=i.id and a.user_id=$3)
				or exists (select 1 from issue_comments c where c.issue_id=i.id and c.author_id=$3)
			))
		  )))`, work.ID, owner, viewerID).Scan(&open, &closed)
	return open, closed, err
}

// handleCreateIssue 是 POST /api/works/{workId}/issues。
func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	var req createIssueRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	facts := policy.IssueFacts{WorkID: work.ID, Visibility: req.Visibility}
	d := policy.EvaluateIssue(access.FromActor(actor), s.issueWorkFacts(work), facts, policy.ActionWriteIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	issue, err := s.issueService().Create(r.Context(), issues.CreateInput{
		WorkID: work.ID, ActorID: actor.User.ID, ActorDisplayName: actor.User.DisplayName,
		Title: req.Title, Body: req.Body, Visibility: req.Visibility,
		VersionContextID: req.VersionContextID, Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.create", "issue", issue.ID, "success", "", map[string]any{
		"workId": work.ID, "number": issue.Number, "visibility": issue.Visibility,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "workId": work.ID, "number": issue.Number})
	httpx.WriteJSON(w, http.StatusCreated, issueMutationResponse{
		Issue: s.buildIssueView(r, work, issue), OperationID: httpx.OperationID(r.Context()),
	})
}

// ---------- 详情 ----------

// handleGetIssue 是 GET /api/works/{workId}/issues/{number}（number 也接受 iss_ ID）。
func (s *Server) handleGetIssue(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	issue, err := s.resolveIssue(r, work.ID, r.PathValue("number"))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.serveIssueDetail(w, r, work, issue)
}

// handleGetIssueByID 是 GET /api/issues/{issueId}（同一权限）。
func (s *Server) handleGetIssueByID(w http.ResponseWriter, r *http.Request) {
	issue, err := s.issueService().GetByID(r.Context(), r.PathValue("issueId"), s.viewerUserID(r))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), issue.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	s.serveIssueDetail(w, r, work, issue)
}

func (s *Server) serveIssueDetail(w http.ResponseWriter, r *http.Request, work *model.Work, issue *issues.Issue) {
	if !s.requireIssueReadable(w, r, work, issue) {
		return
	}
	comments, err := s.issueService().ListComments(r.Context(), issue.ID)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	events, err := s.issueService().ListEvents(r.Context(), issue.ID)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	resp := issueDetailResponse{
		Issue:    s.buildIssueView(r, work, issue),
		Comments: make([]issueCommentView, 0, len(comments)),
		Timeline: make([]issueEventView, 0, len(events)),
	}
	if err := s.issueFollowUp(r, work, issue, &resp); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	for i := range comments {
		resp.Comments = append(resp.Comments, issueCommentViewFrom(&comments[i]))
	}
	for i := range events {
		resp.Timeline = append(resp.Timeline, issueEventViewFrom(&events[i]))
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// ---------- 编辑 / 状态 / 所有者管理 ----------

// handlePatchIssue 是 PATCH /api/works/{workId}/issues/{number}。
func (s *Server) handlePatchIssue(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	issue, err := s.resolveIssue(r, work.ID, r.PathValue("number"))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	// 已删除/隐藏/不可读的 Issue 一律先按 read_issue 判定。
	if !s.requireIssueReadable(w, r, work, issue) {
		return
	}
	var req patchIssueRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.State != nil && *req.State == issues.StateClosed && req.FixedVersionID.Value != nil && strings.TrimSpace(*req.FixedVersionID.Value) != "" {
		if err := checkSnapshotRequirement(r, req.ExpectedSnapshot, false); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	if req.ExpectedSnapshot != nil {
		if req.State == nil || *req.State != issues.StateClosed || req.StateReason == nil || *req.StateReason != issues.ReasonCompleted || req.FixedVersionID.Value == nil || req.Deleted != nil || req.Title != nil || req.Body != nil || req.Labels != nil || req.Assignees != nil || req.Visibility != nil || req.Locked != nil {
			httpx.WriteError(w, r, s.invalid("问题预览仅适用于关联修复版并关闭"))
			return
		}
		t := actionTarget{WorkID: work.ID, VersionID: *req.FixedVersionID.Value, Action: "resolve", Number: &issue.Number}
		s.reviewedAction(w, r, t, req.ExpectedSnapshot, func(w http.ResponseWriter, r *http.Request) {
			live, err := s.getWork(r.Context(), work.ID)
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}
			current, err := s.resolveIssue(r, work.ID, issue.ID)
			if err != nil {
				s.writeIssueError(w, r, err)
				return
			}
			s.patchIssue(w, r, live, current, req)
		})
		return
	}
	s.patchIssue(w, r, work, issue, req)
}

func (s *Server) patchIssue(w http.ResponseWriter, r *http.Request, work *model.Work, issue *issues.Issue, req patchIssueRequest) {
	if !req.hasAnyField() {
		httpx.WriteError(w, r, s.invalid("至少需要提供一个可更新字段"))
		return
	}
	if req.Deleted != nil && !*req.Deleted {
		httpx.WriteError(w, r, s.invalid("deleted 只支持 true（软删除）"))
		return
	}
	actor := s.actor(r)
	isOwner := actor != nil && actor.User.ID == work.OwnerID
	isAuthor := actor != nil && actor.User.ID == issue.AuthorID

	ownerFields := req.Locked != nil || req.Labels != nil || req.Assignees != nil ||
		req.Visibility != nil || req.FixedVersionID.Set || req.Deleted != nil
	authorFields := req.Title != nil || req.Body != nil || req.State != nil

	// 授权：
	//   - 所有者管理字段（locked/labels/assignees/visibility/fixedVersionId/deleted）
	//     必须 owner + yaji:publish（MCP yaji_manage_issue 同 scope）；
	//   - 作者编辑/关闭自己的 Issue 走 write_issue（yaji:feedback，MCP yaji_update_issue 同口径）；
	//   - 所有者关闭/重开他人的 Issue 属产品管理：owner + yaji:publish（moderate_issue）。
	if ownerFields {
		if !s.requireIssueManageScope(w, r) {
			return
		}
		d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	}
	if authorFields && isAuthor && req.ExpectedSnapshot == nil {
		d := s.issueDecision(r, work, issue, policy.ActionWriteIssue)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	} else if authorFields {
		if isOwner {
			if !s.requireIssueManageScope(w, r) {
				return
			}
			d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
			if !d.Allowed {
				s.writePolicyError(w, r, d)
				return
			}
		} else {
			d := s.issueDecision(r, work, issue, policy.ActionWriteIssue)
			if !d.Allowed {
				s.writePolicyError(w, r, d)
				return
			}
			httpx.WriteError(w, r, s.forbidden("只有 Issue 提交者或作品所有者可以修改"))
			return
		}
	}
	if !ownerFields && !authorFields {
		httpx.WriteError(w, r, s.invalid("没有可执行的更新"))
		return
	}

	svc := s.issueService()
	now := time.Now().UTC()
	var current *issues.Issue

	// fixedVersion 是产品校验：必须在任何写入前完成，失败时整个请求不落任何变更。
	fixedID := ""
	if req.FixedVersionID.Set && req.FixedVersionID.Value != nil {
		fixedID = strings.TrimSpace(*req.FixedVersionID.Value)
	}
	targetClose := req.State != nil && *req.State == issues.StateClosed
	closeCompleted := targetClose && req.StateReason != nil && *req.StateReason == issues.ReasonCompleted
	if fixedID != "" {
		if req.State != nil && *req.State == issues.StateOpen {
			s.writeIssueError(w, r, issues.ErrInvalidState("重开 Issue 不能同时关联修复版本"))
			return
		}
		if targetClose && !closeCompleted {
			s.writeIssueError(w, r, issues.ErrInvalidState("只有关闭原因为 completed 的 Issue 才能关联修复版本"))
			return
		}
		if err := svc.CheckFixedVersion(r.Context(), issue.ID, fixedID, closeCompleted); err != nil {
			s.writeIssueError(w, r, err)
			return
		}
	}
	combinedClose := closeCompleted && fixedID != ""
	// 所有字段变更在同一事务内编排：任一步失败整体回滚，不出现“先提交 resolve
	// 再返回整次 PATCH 失败”。resolve 分支在事务内重新读取作品归属。
	applyErr := svc.ApplyPatch(r.Context(), func(txCtx context.Context, svc *issues.Service) error {
		txr := r.WithContext(txCtx)
		liveWork, werr := s.getWork(txCtx, work.ID)
		if werr != nil {
			return werr
		}
		txIsOwner := actor != nil && actor.User.ID == liveWork.OwnerID
		if ownerFields && !txIsOwner {
			return httpx.Err(http.StatusForbidden, "forbidden", "作品归属已变化，不能继续所有者管理动作")
		}
		stateApplied := false
		fixedApplied := false
		if combinedClose {
			updated, err := svc.ResolveIssue(txCtx, issues.ResolveIssueInput{
				WorkID: liveWork.ID, IssueID: issue.ID, ActorID: actor.User.ID,
				ActorDisplayName: actor.User.DisplayName, FixedVersionID: fixedID,
				Reason: *req.StateReason, Now: now,
			})
			if err != nil {
				return err
			}
			current = updated
			stateApplied = true
			fixedApplied = true
			s.audit(txr, "issue.close", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "number": issue.Number, "stateReason": issues.ReasonCompleted,
				"fixedVersionId": fixedID, "command": "patch_resolve",
			})
		}
		if req.Title != nil || req.Body != nil {
			updated, err := svc.EditContent(txCtx, issues.EditContentInput{
				IssueID: issue.ID, ActorID: actor.User.ID, IsOwner: txIsOwner,
				Title: req.Title, Body: req.Body, Now: now,
			})
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.edit", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
		}
		if !stateApplied && req.State != nil {
			updated, err := svc.ChangeState(txCtx, issues.StateChangeInput{
				IssueID: issue.ID, ActorID: actor.User.ID, ActorDisplayName: actor.User.DisplayName,
				IsOwner: txIsOwner, Target: *req.State, Reason: req.StateReason, Now: now,
			})
			if err != nil {
				return err
			}
			current = updated
			if updated.State == issues.StateClosed {
				s.audit(txr, "issue.close", "issue", issue.ID, "success", "", map[string]any{
					"workId": work.ID, "number": issue.Number, "stateReason": updated.StateReason,
				})
			} else {
				s.audit(txr, "issue.reopen", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
			}
		}
		if req.Locked != nil {
			updated, err := svc.SetLocked(txCtx, issue.ID, actor.User.ID, *req.Locked, now)
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.lock", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "locked": *req.Locked})
		}
		if req.Visibility != nil {
			updated, err := svc.SetVisibility(txCtx, issue.ID, actor.User.ID, *req.Visibility, now)
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.visibility", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "visibility": *req.Visibility,
			})
		}
		if !fixedApplied && req.FixedVersionID.Set {
			fixedValue := ""
			if req.FixedVersionID.Value != nil {
				fixedValue = strings.TrimSpace(*req.FixedVersionID.Value)
			}
			updated, err := svc.SetFixedVersion(txCtx, issue.ID, actor.User.ID, fixedValue, now)
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.fixed_version", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "fixedVersionId": fixedValue,
			})
		}
		if req.Labels != nil {
			updated, err := svc.SetLabels(txCtx, issue.ID, actor.User.ID, *req.Labels, now)
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.labels", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID})
		}
		if req.Assignees != nil {
			updated, err := svc.SetAssignees(txCtx, issue.ID, actor.User.ID, actor.User.DisplayName, *req.Assignees, now)
			if err != nil {
				return err
			}
			current = updated
			s.audit(txr, "issue.assignees", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "assignees": *req.Assignees,
			})
		}
		if req.Deleted != nil && *req.Deleted {
			if err := svc.SoftDelete(txCtx, issue.ID, actor.User.ID, now); err != nil {
				return err
			}
			s.audit(txr, "issue.delete", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
		}
		return nil
	})
	if applyErr != nil {
		s.writeIssueError(w, r, applyErr)
		return
	}
	// Deletion has no readable Issue to project, including when combined with edits.
	if req.Deleted != nil && *req.Deleted {
		receipt := map[string]any{"issueId": issue.ID, "workId": work.ID, "number": issue.Number, "deleted": true}
		setOperationResult(r, receipt)
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"issueId": issue.ID, "workId": work.ID, "number": issue.Number, "deleted": true,
			"operationId": httpx.OperationID(r.Context()),
		})
		return
	}
	setOperationResult(r, map[string]any{
		"issueId": issue.ID, "workId": work.ID, "number": current.Number, "state": current.State,
	})
	outcome := map[string]any(nil)
	if current != nil && current.State == issues.StateClosed {
		fields := map[string]any{"issueId": issue.ID, "workId": work.ID, "state": current.State}
		if current.StateReason != nil {
			fields["stateReason"] = *current.StateReason
		}
		if current.FixedVersionID != nil {
			fields["fixedVersionId"] = *current.FixedVersionID
		}
		outcome = domainOutcome("applied", fields)
	}
	httpx.WriteJSON(w, http.StatusOK, issueMutationResponse{
		Issue: s.buildIssueView(r, work, current), OperationID: httpx.OperationID(r.Context()), Outcome: outcome,
	})
}

// handleDeleteIssue 是 DELETE /api/works/{workId}/issues/{number}（所有者软删除）。
func (s *Server) handleDeleteIssue(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	issue, err := s.resolveIssue(r, work.ID, r.PathValue("number"))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	if !s.requireIssueReadable(w, r, work, issue) {
		return
	}
	if !s.requireIssueManageScope(w, r) {
		return
	}
	d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	actor := s.actor(r)
	if err := s.issueService().SoftDelete(r.Context(), issue.ID, actor.User.ID, time.Now().UTC()); err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.delete", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "workId": work.ID, "number": issue.Number, "deleted": true})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 评论 ----------

// handleCreateIssueComment 是 POST /api/issues/{issueId}/comments。
func (s *Server) handleCreateIssueComment(w http.ResponseWriter, r *http.Request) {
	issue, err := s.issueService().GetByID(r.Context(), r.PathValue("issueId"), s.viewerUserID(r))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), issue.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// write_comment 覆盖登录、Issue 可读、归档/下架、隐藏、锁定。
	d := s.issueDecision(r, work, issue, policy.ActionWriteComment)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	var req createIssueCommentRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	comment, err := s.issueService().AddComment(r.Context(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: actor.User.ID, ActorDisplayName: actor.User.DisplayName,
		IsOwner: actor.User.ID == work.OwnerID, IsAdmin: actor.IsAdmin(),
		Body: req.Body, Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.comment", "issue", issue.ID, "success", "", map[string]any{
		"workId": work.ID, "commentId": comment.ID,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "commentId": comment.ID, "workId": work.ID})
	httpx.WriteJSON(w, http.StatusCreated, issueCommentMutationResponse{
		Comment: issueCommentViewFrom(comment), OperationID: httpx.OperationID(r.Context()),
	})
}

// loadIssueComment 读取 Issue + 评论（评论软删除由领域错误区分）。
func (s *Server) loadIssueComment(r *http.Request) (*model.Work, *issues.Issue, *issues.Comment, error) {
	issue, err := s.issueService().GetByID(r.Context(), r.PathValue("issueId"), s.viewerUserID(r))
	if err != nil {
		return nil, nil, nil, err
	}
	work, err := s.getWork(r.Context(), issue.WorkID)
	if err != nil {
		return nil, nil, nil, err
	}
	comment, err := s.issueService().GetComment(r.Context(), issue.ID, r.PathValue("commentId"))
	if err != nil {
		return nil, nil, nil, err
	}
	return work, issue, comment, nil
}

// handlePatchIssueComment 是 PATCH /api/issues/{issueId}/comments/{commentId}（作者编辑）。
func (s *Server) handlePatchIssueComment(w http.ResponseWriter, r *http.Request) {
	work, issue, comment, err := s.loadIssueComment(r)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	d := s.issueDecision(r, work, issue, policy.ActionWriteComment)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	actor := s.actor(r)
	if comment.DeletedAt != nil {
		s.writeIssueError(w, r, issues.ErrCommentNotFound())
		return
	}
	if comment.AuthorID != actor.User.ID {
		httpx.WriteError(w, r, s.forbidden("只有评论作者可以编辑评论"))
		return
	}
	var req patchIssueCommentRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	updated, err := s.issueService().EditComment(r.Context(), issues.EditCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: actor.User.ID,
		Body: req.Body, Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.comment.edit", "issue", issue.ID, "success", "", map[string]any{
		"workId": work.ID, "commentId": comment.ID,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "commentId": comment.ID, "workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, issueCommentMutationResponse{
		Comment: issueCommentViewFrom(updated), OperationID: httpx.OperationID(r.Context()),
	})
}

// handleDeleteIssueComment 是 DELETE /api/issues/{issueId}/comments/{commentId}（作者/所有者软删除）。
func (s *Server) handleDeleteIssueComment(w http.ResponseWriter, r *http.Request) {
	work, issue, comment, err := s.loadIssueComment(r)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	actor := s.actor(r)
	if actor == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作"))
		return
	}
	isOwner := actor.User.ID == work.OwnerID
	isCommentAuthor := comment.AuthorID == actor.User.ID
	// 评论作者删除自己的评论走 write_comment（feedback）；作品所有者删除他人评论属
	// 产品管理，必须 owner + yaji:publish（moderate_issue）；其余用户拒绝。
	switch {
	case isCommentAuthor:
		d := s.issueDecision(r, work, issue, policy.ActionWriteComment)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	case isOwner:
		if !s.requireIssueManageScope(w, r) {
			return
		}
		d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	default:
		d := s.issueDecision(r, work, issue, policy.ActionWriteComment)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
		httpx.WriteError(w, r, s.forbidden("只有评论作者或作品所有者可以删除评论"))
		return
	}
	if !issues.CanDeleteComment(comment.AuthorID, actor.User.ID, isOwner) {
		httpx.WriteError(w, r, s.forbidden("只有评论作者或作品所有者可以删除评论"))
		return
	}
	if err := s.issueService().DeleteComment(r.Context(), issues.DeleteCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: actor.User.ID,
		IsOwner: isOwner, IsAdmin: actor.IsAdmin(), Now: time.Now().UTC(),
	}); err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.comment.delete", "issue", issue.ID, "success", "", map[string]any{
		"workId": work.ID, "commentId": comment.ID,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "commentId": comment.ID, "deleted": true})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 标签 ----------

// handleListIssueLabels 是 GET /api/works/{workId}/labels（懒初始化默认标签）。
func (s *Server) handleListIssueLabels(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, s.actor(r), work) {
		return
	}
	labels, err := s.issueService().ListLabels(r.Context(), work.ID)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	items := make([]issueLabelView, 0, len(labels))
	for _, l := range labels {
		items = append(items, issueLabelView{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description})
	}
	httpx.WriteJSON(w, http.StatusOK, issueLabelListResponse{Items: items})
}

// requireWorkIssueManage 是所有者产品管理授权（moderate_issue；标签等作品级操作用）。
func (s *Server) requireWorkIssueManage(w http.ResponseWriter, r *http.Request, work *model.Work) bool {
	// 标签 CRUD 是所有者产品管理：要求 yaji:publish（MCP yaji_manage_issue_labels 同 scope）。
	if !s.requireIssueManageScope(w, r) {
		return false
	}
	d := policy.EvaluateIssue(access.FromActor(s.actor(r)), s.issueWorkFacts(work),
		policy.IssueFacts{WorkID: work.ID}, policy.ActionModerateIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	return true
}

// handleCreateIssueLabel 是 POST /api/works/{workId}/labels。
func (s *Server) handleCreateIssueLabel(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireWorkIssueManage(w, r, work) {
		return
	}
	var req createIssueLabelRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	color := strings.TrimSpace(req.Color)
	if color == "" {
		color = "ededed"
	}
	label, err := s.issueService().CreateLabel(r.Context(), work.ID, req.Name, color, req.Description)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.label.create", "issue_label", label.ID, "success", "", map[string]any{"workId": work.ID, "name": label.Name})
	setOperationResult(r, map[string]any{"labelId": label.ID, "workId": work.ID})
	httpx.WriteJSON(w, http.StatusCreated, issueLabelMutationResponse{
		Label:       issueLabelView{ID: label.ID, Name: label.Name, Color: label.Color, Description: label.Description},
		OperationID: httpx.OperationID(r.Context()),
	})
}

// handlePatchIssueLabel 是 PATCH /api/works/{workId}/labels/{labelId}。
func (s *Server) handlePatchIssueLabel(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireWorkIssueManage(w, r, work) {
		return
	}
	var req patchIssueLabelRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.Name == nil && req.Color == nil && req.Description == nil {
		httpx.WriteError(w, r, s.invalid("至少需要提供一个可更新字段"))
		return
	}
	label, err := s.issueService().UpdateLabel(r.Context(), issues.UpdateLabelInput{
		WorkID: work.ID, LabelID: r.PathValue("labelId"),
		Name: req.Name, Color: req.Color, Description: req.Description,
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.label.update", "issue_label", label.ID, "success", "", map[string]any{"workId": work.ID, "name": label.Name})
	setOperationResult(r, map[string]any{"labelId": label.ID, "workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, issueLabelMutationResponse{
		Label:       issueLabelView{ID: label.ID, Name: label.Name, Color: label.Color, Description: label.Description},
		OperationID: httpx.OperationID(r.Context()),
	})
}

// handleDeleteIssueLabel 是 DELETE /api/works/{workId}/labels/{labelId}。
func (s *Server) handleDeleteIssueLabel(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireWorkIssueManage(w, r, work) {
		return
	}
	labelID := r.PathValue("labelId")
	if err := s.issueService().DeleteLabel(r.Context(), work.ID, labelID); err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.label.delete", "issue_label", labelID, "success", "", map[string]any{"workId": work.ID})
	setOperationResult(r, map[string]any{"labelId": labelID, "workId": work.ID, "deleted": true})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 我的 Issues（Studio 待办/我提交的） ----------

// handleMyIssues 是 GET /api/me/issues?role=author|owner。
func (s *Server) handleMyIssues(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeRead)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	if role == "" {
		role = "author"
	}
	if role != "author" && role != "owner" {
		httpx.WriteError(w, r, s.invalid("role 只能是 author 或 owner"))
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state != "" && !issues.ValidState(state) {
		httpx.WriteError(w, r, s.invalid("state 只能是 open 或 closed"))
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 30, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	before, beforeID, err := decodeCursor(r.URL.Query().Get("cursor"), "u")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	filter := issues.MyIssueFilter{
		UserID: actor.ID(), Role: role, WorkID: strings.TrimSpace(r.URL.Query().Get("workId")), State: state,
		Limit: min(100, limit+1), BeforeUpdated: before, BeforeID: beforeID,
	}
	viewer := access.FromActor(actor)
	works := make(map[string]*model.Work)
	visible := make([]issues.Issue, 0, limit+1)
	// Scan past private or hidden items internally. Only a visible item can
	// supply the outgoing cursor, even when a whole database page is hidden.
	for {
		page, err := s.issueService().MyIssues(r.Context(), filter)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		for i := range page.Items {
			issue := &page.Items[i]
			work := works[issue.WorkID]
			if work == nil {
				work, err = s.getWork(r.Context(), issue.WorkID)
				if err != nil {
					httpx.WriteError(w, r, err)
					return
				}
				works[work.ID] = work
			}
			if policy.EvaluateIssue(viewer, s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue).Allowed {
				visible = append(visible, *issue)
				if len(visible) > limit {
					break
				}
			}
		}
		if len(visible) > limit || !page.HasMore {
			break
		}
		last := &page.Items[len(page.Items)-1]
		filter.BeforeUpdated, filter.BeforeID = &last.UpdatedAt, last.ID
	}
	var next string
	if len(visible) > limit {
		visible = visible[:limit]
		next = encodeIssueCursor(&visible[limit-1])
	}
	cacheDecision := access.ListCache(viewer)
	httpx.SetCache(w, policy.MetadataCacheControl(cacheDecision), policy.VaryHeader(cacheDecision))
	if r.URL.Query().Get("summary") == "true" {
		items, err := s.myIssueSummaries(r.Context(), actor, works, visible)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		resp := map[string]any{"items": items}
		if next != "" {
			resp["nextCursor"] = next
		}
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	items := make([]issueView, 0, len(visible))
	for i := range visible {
		items = append(items, s.buildIssueView(r, works[visible[i].WorkID], &visible[i]))
	}
	httpx.WriteJSON(w, http.StatusOK, issueListResponse{Items: items, NextCursor: next})
}

// Use an explicit allowlist even in the full profile. A visible Issue does
// not imply that its feedback and fix versions are still readable.
func (s *Server) myIssueSummaries(ctx context.Context, actor *auth.Actor, works map[string]*model.Work, rows []issues.Issue) ([]map[string]any, error) {
	var ids []string
	for _, issue := range rows {
		for _, id := range []*string{issue.VersionContextID, issue.FixedVersionID} {
			if id != nil {
				ids = append(ids, *id)
			}
		}
	}
	readable := map[string]string{}
	if len(ids) > 0 {
		versions, err := db.All[model.WorkVersion](ctx, s.Store, `select id,work_id,status,license_source,legal_detection,scan_findings,scan_state,dist_sha256
			from work_versions where id=any($1)`, ids)
		if err != nil {
			return nil, err
		}
		for i := range versions {
			v := &versions[i]
			if work := works[v.WorkID]; work != nil && canReadVersion(actor, work, v) {
				readable[v.ID] = work.ID
			}
		}
	}
	items := make([]map[string]any, 0, len(rows))
	for _, issue := range rows {
		ref := func(id *string) *string {
			if id != nil && readable[*id] == issue.WorkID {
				return id
			}
			return nil
		}
		items = append(items, map[string]any{
			"id": issue.ID, "workId": issue.WorkID, "workTitle": works[issue.WorkID].Title,
			"number": issue.Number, "title": issue.Title, "state": issue.State, "visibility": issue.Visibility,
			"versionContextId": ref(issue.VersionContextID), "fixedVersionId": ref(issue.FixedVersionID), "updatedAt": issue.UpdatedAt,
		})
	}
	return items, nil
}
