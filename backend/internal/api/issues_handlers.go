package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/notifications"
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
	return policy.WorkFactsForIssues(policyWork(work), work.IssuesEnabled, work.IssuesVisibility)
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
	return policy.EvaluateIssue(policyViewer(s.actor(r)), s.issueWorkFacts(work), issuePolicyFacts(issue), action)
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

// viewerUserID 返回当前查看者 ID（匿名返回空串，用于参与者事实统计）。
func (s *Server) viewerUserID(r *http.Request) string {
	if actor := s.actor(r); actor != nil {
		return actor.User.ID
	}
	return ""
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
		Author:           model.UserRef{ID: issue.AuthorID, DisplayName: issue.AuthorDisplayName},
		State:            issue.State,
		StateReason:      issue.StateReason,
		Visibility:       issue.Visibility,
		Locked:           issue.Locked,
		VersionContextID: issue.VersionContextID,
		FixedVersionID:   issue.FixedVersionID,
		Labels:           labels,
		Assignees:        assignees,
		CommentCount:     issue.CommentCount,
		Hidden:           issue.Hidden(),
		CreatedAt:        issue.CreatedAt,
		UpdatedAt:        issue.UpdatedAt,
		EditedAt:         issue.EditedAt,
		ClosedAt:         issue.ClosedAt,
		ClosedBy:         issue.ClosedBy,
		Capabilities:     issueCapabilitiesView{},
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
	viewer := policyViewer(s.actor(r))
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

// encodeIssueCursor / decodeIssueCursor 是 updated_at + id 的稳定游标。
func encodeIssueCursor(issue *issues.Issue) string {
	return httpx.EncodeCursor(httpx.Cursor{
		"u":  issue.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"id": issue.ID,
	})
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

// ---------- 通知触发（Emit 失败只记日志，不阻断主业务） ----------

func (s *Server) emitIssueNotification(ctx context.Context, event notifications.Event) {
	if event.UserID == "" {
		return
	}
	if err := notifications.Emit(ctx, s.Store, event); err != nil {
		s.logger.Error("发送 Issue 通知失败", "type", event.Type, "userId", event.UserID, "error", err)
	}
}

// issueNotifyTargets 返回应收到 Issue 事件通知的用户：owner + 指定角色，排除操作者。
func issueNotifyTargets(ownerID string, issue *issues.Issue, excludeID string) []string {
	candidates := []string{ownerID, issue.AuthorID}
	for _, a := range issue.Assignees {
		candidates = append(candidates, a.ID)
	}
	return dedupeIDs(candidates, excludeID)
}

func dedupeIDs(ids []string, exclude string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || id == exclude || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *Server) notifyIssueOpened(r *http.Request, work *model.Work, issue *issues.Issue) {
	if work.OwnerID == issue.AuthorID {
		return
	}
	workID, issueID := work.ID, issue.ID
	actorID := issue.AuthorID
	actorName := issue.AuthorDisplayName
	s.emitIssueNotification(r.Context(), notifications.Event{
		UserID: work.OwnerID, Type: notifications.TypeIssueOpened,
		WorkID: &workID, IssueID: &issueID, ActorID: &actorID,
		Payload: map[string]any{
			"workId": work.ID, "issueId": issue.ID, "issueNumber": issue.Number,
			"title": issue.Title, "actorDisplayName": actorName,
		},
		DedupeKey: "issue_opened:" + issue.ID,
	})
}

func (s *Server) notifyIssueCommented(r *http.Request, work *model.Work, issue *issues.Issue, comment *issues.Comment, actorName string) {
	commentID := comment.ID
	actorID := comment.AuthorID
	for _, target := range issueNotifyTargets(work.OwnerID, issue, comment.AuthorID) {
		s.emitIssueNotification(r.Context(), notifications.Event{
			UserID: target, Type: notifications.TypeIssueCommented,
			WorkID: issueStrPtr(work.ID), IssueID: issueStrPtr(issue.ID), ActorID: &actorID,
			Payload: map[string]any{
				"workId": work.ID, "issueId": issue.ID, "issueNumber": issue.Number,
				"commentId": commentID, "actorDisplayName": actorName,
			},
			DedupeKey: "issue_commented:" + commentID + ":" + target,
		})
	}
}

func (s *Server) notifyIssueClosed(r *http.Request, work *model.Work, issue *issues.Issue, actorID, actorName string, closedAt time.Time) {
	for _, target := range issueNotifyTargets("", issue, actorID) {
		payload := map[string]any{
			"workId": work.ID, "issueId": issue.ID, "issueNumber": issue.Number,
			"actorDisplayName": actorName,
		}
		if issue.StateReason != nil {
			payload["stateReason"] = *issue.StateReason
		}
		s.emitIssueNotification(r.Context(), notifications.Event{
			UserID: target, Type: notifications.TypeIssueClosed,
			WorkID: issueStrPtr(work.ID), IssueID: issueStrPtr(issue.ID), ActorID: &actorID,
			Payload:   payload,
			DedupeKey: "issue_closed:" + issue.ID + ":" + strconv.FormatInt(closedAt.UnixNano(), 10),
		})
	}
}

func (s *Server) notifyIssueAssigned(r *http.Request, work *model.Work, issue *issues.Issue, newAssigneeIDs []string, actorID, actorName string) {
	for _, target := range dedupeIDs(newAssigneeIDs, actorID) {
		s.emitIssueNotification(r.Context(), notifications.Event{
			UserID: target, Type: notifications.TypeIssueAssigned,
			WorkID: issueStrPtr(work.ID), IssueID: issueStrPtr(issue.ID), ActorID: &actorID,
			Payload: map[string]any{
				"workId": work.ID, "issueId": issue.ID, "issueNumber": issue.Number,
				"title": issue.Title, "actorDisplayName": actorName,
			},
			DedupeKey: "issue_assigned:" + issue.ID + ":" + target,
		})
	}
}

func issueStrPtr(v string) *string { return &v }

// ---------- 列表 / 创建 ----------

// handleListIssues 是 GET /api/works/{workId}/issues。
func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	viewer := policyViewer(s.actor(r))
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
		LabelID:       strings.TrimSpace(r.URL.Query().Get("label")),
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
	for i := range page.Items {
		issue := &page.Items[i]
		d := policy.EvaluateIssue(viewer, s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue)
		if !d.Allowed {
			continue // 逐条 effective 可见性过滤（匿名仅公开、内部仅参与者/owner）
		}
		items = append(items, s.buildIssueView(r, work, issue))
	}
	resp := issueListResponse{Items: items}
	if page.HasMore && len(page.Items) > 0 {
		resp.NextCursor = encodeIssueCursor(&page.Items[len(page.Items)-1])
	}
	httpx.SetCache(w, policy.MetadataCacheControl(listDecision), policy.VaryHeader(listDecision))
	httpx.WriteJSON(w, http.StatusOK, resp)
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
	d := policy.EvaluateIssue(policyViewer(actor), s.issueWorkFacts(work), facts, policy.ActionWriteIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	issue, err := s.issueService().Create(r.Context(), issues.CreateInput{
		WorkID: work.ID, ActorID: actor.User.ID,
		Title: req.Title, Body: req.Body, Visibility: req.Visibility,
		VersionContextID: req.VersionContextID, Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.notifyIssueOpened(r, work, issue)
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

	// 授权：所有者管理动作走 moderate_issue；作者内容/状态动作走 write_issue。
	if ownerFields {
		d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	}
	if authorFields {
		if isOwner {
			if !ownerFields {
				d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
				if !d.Allowed {
					s.writePolicyError(w, r, d)
					return
				}
			}
		} else {
			d := s.issueDecision(r, work, issue, policy.ActionWriteIssue)
			if !d.Allowed {
				s.writePolicyError(w, r, d)
				return
			}
			if !isAuthor {
				httpx.WriteError(w, r, s.forbidden("只有 Issue 提交者或作品所有者可以修改"))
				return
			}
		}
	}
	if !ownerFields && !authorFields {
		httpx.WriteError(w, r, s.invalid("没有可执行的更新"))
		return
	}

	svc := s.issueService()
	ctx := r.Context()
	now := time.Now().UTC()
	current := issue

	if req.Title != nil || req.Body != nil {
		updated, err := svc.EditContent(ctx, issues.EditContentInput{
			IssueID: issue.ID, ActorID: actor.User.ID, IsOwner: isOwner,
			Title: req.Title, Body: req.Body, Now: now,
		})
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		s.audit(r, "issue.edit", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
	}

	if req.State != nil {
		updated, err := svc.ChangeState(ctx, issues.StateChangeInput{
			IssueID: issue.ID, ActorID: actor.User.ID, IsOwner: isOwner,
			Target: *req.State, Reason: req.StateReason, Now: now,
		})
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		if updated.State == issues.StateClosed {
			s.notifyIssueClosed(r, work, updated, actor.User.ID, actor.User.DisplayName, now)
			s.audit(r, "issue.close", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "number": issue.Number, "stateReason": updated.StateReason,
			})
		} else {
			s.audit(r, "issue.reopen", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
		}
	}

	if req.Locked != nil {
		updated, err := svc.SetLocked(ctx, issue.ID, actor.User.ID, *req.Locked, now)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		s.audit(r, "issue.lock", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "locked": *req.Locked})
	}

	if req.Visibility != nil {
		updated, err := svc.SetVisibility(ctx, issue.ID, actor.User.ID, *req.Visibility, now)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		s.audit(r, "issue.visibility", "issue", issue.ID, "success", "", map[string]any{
			"workId": work.ID, "visibility": *req.Visibility,
		})
	}

	if req.FixedVersionID.Set {
		fixedID := ""
		if req.FixedVersionID.Value != nil {
			fixedID = strings.TrimSpace(*req.FixedVersionID.Value)
		}
		updated, err := svc.SetFixedVersion(ctx, issue.ID, actor.User.ID, fixedID, now)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		s.audit(r, "issue.fixed_version", "issue", issue.ID, "success", "", map[string]any{
			"workId": work.ID, "fixedVersionId": fixedID,
		})
	}

	if req.Labels != nil {
		updated, err := svc.SetLabels(ctx, issue.ID, actor.User.ID, *req.Labels, now)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		s.audit(r, "issue.labels", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID})
	}

	if req.Assignees != nil {
		before := assigneeIDs(current.Assignees)
		updated, err := svc.SetAssignees(ctx, issue.ID, actor.User.ID, *req.Assignees, now)
		if err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		current = updated
		after := assigneeIDs(updated.Assignees)
		added := diffIDs(after, before)
		if len(added) > 0 {
			s.notifyIssueAssigned(r, work, updated, added, actor.User.ID, actor.User.DisplayName)
		}
		s.audit(r, "issue.assignees", "issue", issue.ID, "success", "", map[string]any{
			"workId": work.ID, "assignees": after,
		})
	}

	if req.Deleted != nil && *req.Deleted {
		if err := svc.SoftDelete(ctx, issue.ID, actor.User.ID, now); err != nil {
			s.writeIssueError(w, r, err)
			return
		}
		s.audit(r, "issue.delete", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number})
	}

	setOperationResult(r, map[string]any{
		"issueId": issue.ID, "workId": work.ID, "number": current.Number, "state": current.State,
	})
	httpx.WriteJSON(w, http.StatusOK, issueMutationResponse{
		Issue: s.buildIssueView(r, work, current), OperationID: httpx.OperationID(r.Context()),
	})
}

func assigneeIDs(assignees []issues.UserRef) []string {
	out := make([]string, 0, len(assignees))
	for _, a := range assignees {
		out = append(out, a.ID)
	}
	return out
}

func diffIDs(after, before []string) []string {
	seen := make(map[string]bool, len(before))
	for _, id := range before {
		seen[id] = true
	}
	out := make([]string, 0)
	for _, id := range after {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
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
		IssueID: issue.ID, ActorID: actor.User.ID,
		IsOwner: actor.User.ID == work.OwnerID, IsAdmin: actor.IsAdmin(),
		Body: req.Body, Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.notifyIssueCommented(r, work, issue, comment, actor.User.DisplayName)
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
	// 评论作者走 write_comment；所有者走 moderate_issue；其余用户即使能读也被产品规则拒绝。
	if isOwner {
		d := s.issueDecision(r, work, issue, policy.ActionModerateIssue)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
	} else {
		d := s.issueDecision(r, work, issue, policy.ActionWriteComment)
		if !d.Allowed {
			s.writePolicyError(w, r, d)
			return
		}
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
	d := policy.EvaluateIssue(policyViewer(s.actor(r)), s.issueWorkFacts(work),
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
	actor, err := s.requireUser(r)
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
	page, err := s.issueService().MyIssues(r.Context(), issues.MyIssueFilter{
		UserID: actor.User.ID, Role: role, State: state, Limit: limit,
		BeforeUpdated: before, BeforeID: beforeID,
	})
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	viewer := policyViewer(actor)
	items := make([]issueView, 0, len(page.Items))
	for i := range page.Items {
		issue := &page.Items[i]
		work, werr := s.getWork(r.Context(), issue.WorkID)
		if werr != nil {
			continue
		}
		d := policy.EvaluateIssue(viewer, s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue)
		if !d.Allowed {
			continue
		}
		items = append(items, s.buildIssueView(r, work, issue))
	}
	resp := issueListResponse{Items: items}
	if page.HasMore && len(page.Items) > 0 {
		resp.NextCursor = encodeIssueCursor(&page.Items[len(page.Items)-1])
	}
	cacheDecision := policy.CacheForList(viewer)
	httpx.SetCache(w, policy.MetadataCacheControl(cacheDecision), policy.VaryHeader(cacheDecision))
	httpx.WriteJSON(w, http.StatusOK, resp)
}
