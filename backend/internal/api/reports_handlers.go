package api

import (
	"net/http"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/reports"
)

// 本文件实现 P2 举报与管理员治理 HTTP 入口（docs/api-contract.md §6.2/§6.4）。
//
// 隐私纪律：举报永远私密；提交者表示不含 internalReason/reporter/handledBy；
// 只有 admin + yaji:admin 的管理员表示才包含内部理由与举报人。管理员 hide/unhide 与
// 删除违规评论不自动下架/撤回作品，也不替作者做产品决策。

func (s *Server) reportService() *reports.Service { return reports.New(s.Store) }

// writeReportError 把举报领域错误映射为统一 JSON 错误。
func (s *Server) writeReportError(w http.ResponseWriter, r *http.Request, err error) {
	if de := reports.AsError(err); de != nil {
		httpx.WriteError(w, r, httpx.Err(de.Status, de.Code, de.Message))
		return
	}
	if de := issues.AsError(err); de != nil {
		httpx.WriteError(w, r, httpx.Err(de.Status, de.Code, de.Message))
		return
	}
	s.logger.Error("reports 操作失败", "error", err, "pattern", r.Pattern)
	httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "服务器内部错误，请稍后重试"))
}

func reportViewFrom(rp *reports.Report) reportView {
	return reportView{
		ID:            rp.ID,
		TargetType:    rp.TargetType,
		TargetID:      rp.TargetID,
		TargetTopicID: rp.TargetTopicID,
		Work:          reportWorkRef{ID: rp.WorkID, Title: rp.WorkTitle},
		VersionID:     rp.VersionID,
		Category:      rp.Category,
		Detail:        rp.Detail,
		Status:        rp.Status,
		Resolution:    rp.Resolution,
		CreatedAt:     rp.CreatedAt,
		UpdatedAt:     rp.UpdatedAt,
		HandledAt:     rp.HandledAt,
	}
}

func adminReportViewFrom(rp *reports.Report) adminReportView {
	view := adminReportView{
		reportView:     reportViewFrom(rp),
		Reporter:       model.UserRef{ID: rp.ReporterID, DisplayName: rp.ReporterDisplayName},
		InternalReason: rp.InternalReason,
	}
	if rp.HandledBy != nil {
		display := ""
		if rp.HandledByDisplayName != nil {
			display = *rp.HandledByDisplayName
		}
		view.HandledBy = &model.UserRef{ID: *rp.HandledBy, DisplayName: display}
	}
	return view
}

// reportWorkFacts 用举报行投影的作品列构造策略事实（管理员队列作品可读性判定）。
func reportPolicyFacts(rp *reports.Report) policy.ReportFacts {
	return policy.ReportFacts{
		ID: rp.ID, WorkID: rp.WorkID, ReporterID: rp.ReporterID, Status: rp.Status,
		WorkVisibility: rp.WorkVisibility, WorkModerationState: rp.WorkModerationState,
		WorkArchived: rp.WorkArchivedAt != nil,
	}
}

func reportWorkFacts(rp *reports.Report) policy.WorkFacts {
	return access.WorkFacts(rp.WorkID, rp.WorkOwnerID, rp.WorkVisibility, rp.WorkModerationState,
		rp.WorkArchivedAt != nil, false, false)
}

// adminReportGate 是管理员入口门槛：非 admin+yaji:admin 直接 403，不泄露对象存在性。
func (s *Server) adminReportGate(w http.ResponseWriter, r *http.Request) bool {
	d := policy.EvaluateReport(access.FromActor(s.actor(r)), policy.ReportFacts{}, policy.ActionAdminReport)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	return true
}

// adminIssueGate 是管理员 Issue 治理入口门槛（非 admin 403；不泄露 Issue 存在性）。
func (s *Server) adminIssueGate(w http.ResponseWriter, r *http.Request) bool {
	d := policy.EvaluateIssue(access.FromActor(s.actor(r)), access.Work(nil), policy.IssueFacts{},
		policy.ActionAdminModerateIssue)
	if d.ErrorCode == "forbidden" {
		s.writePolicyError(w, r, d)
		return false
	}
	return true
}

func encodeReportCursor(rp *reports.Report) string {
	return httpx.EncodeCursor(httpx.Cursor{
		"c":  rp.CreatedAt.UTC().Format(time.RFC3339Nano),
		"id": rp.ID,
	})
}

// ---------- 提交 / 我的举报 ----------

// handleSubmitReport 是 POST /api/works/{workId}/reports。
func (s *Server) handleSubmitReport(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	var req submitReportRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 作品读守卫 + 写举报策略：private 404（P2 无 break-glass）、下架 410/404、归档允许举报。
	workDecision := policy.Evaluate(access.FromActor(actor), access.Work(work), nil, policy.ActionReadMetadata)
	if !workDecision.Allowed {
		s.writePolicyError(w, r, workDecision)
		return
	}
	targetType := req.TargetType
	if targetType == "" {
		targetType = "work"
	}
	if targetType == "work" {
		writeDecision := policy.EvaluateReport(access.FromActor(actor), policy.ReportFacts{
			WorkID: work.ID, WorkVisibility: work.Visibility,
			WorkModerationState: work.ModerationState, WorkArchived: work.ArchivedAt != nil,
		}, policy.ActionWriteReport)
		if !writeDecision.Allowed {
			s.writePolicyError(w, r, writeDecision)
			return
		}
	} else {
		topic, targetErr := s.loadTopicTarget(r.Context(), work.ID, targetType, req.TargetID)
		if targetErr != nil {
			s.writeTopicError(w, r, targetErr)
			return
		}
		decision := s.topicDecision(r, work, topic, policy.ActionWriteTopicReport)
		if !decision.Allowed {
			s.writePolicyError(w, r, decision)
			return
		}
	}
	rp, err := s.reportService().Submit(r.Context(), reports.SubmitInput{
		WorkID: work.ID, TargetType: targetType, TargetID: req.TargetID, ReporterID: actor.User.ID,
		Category: req.Category, Detail: req.Detail, VersionID: req.VersionID,
		Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeReportError(w, r, err)
		return
	}
	s.audit(r, "report.submit", "report", rp.ID, "success", "", map[string]any{
		"workId": work.ID, "category": rp.Category, "versionId": req.VersionID, "targetType": targetType, "targetId": req.TargetID,
	})
	setOperationResult(r, map[string]any{"reportId": rp.ID, "workId": work.ID, "status": rp.Status})
	httpx.WriteJSON(w, http.StatusCreated, reportSubmitResponse{
		Report: reportViewFrom(rp), OperationID: httpx.OperationID(r.Context()),
	})
}

// handleMyReports 是 GET /api/me/reports（提交者只看自己的举报状态）。
func (s *Server) handleMyReports(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 30, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	before, beforeID, err := decodeCursor(r.URL.Query().Get("cursor"), "c")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page, err := s.reportService().List(r.Context(), reports.ListFilter{
		ReporterID: actor.User.ID, Limit: limit, BeforeCreated: before, BeforeID: beforeID,
	})
	if err != nil {
		s.writeReportError(w, r, err)
		return
	}
	viewer := access.FromActor(actor)
	items := make([]reportView, 0, len(page.Items))
	for i := range page.Items {
		rp := &page.Items[i]
		d := policy.EvaluateReport(viewer, reportPolicyFacts(rp), policy.ActionReadReport)
		if !d.Allowed {
			continue
		}
		items = append(items, reportViewFrom(rp))
	}
	resp := reportListResponse{Items: items}
	var lastVisible *reports.Report
	for i := range page.Items {
		if policy.EvaluateReport(viewer, reportPolicyFacts(&page.Items[i]), policy.ActionReadReport).Allowed {
			lastVisible = &page.Items[i]
		}
	}
	if page.HasMore && lastVisible != nil {
		resp.NextCursor = encodeReportCursor(lastVisible)
	}
	cacheDecision := access.ListCache(viewer)
	httpx.SetCache(w, policy.MetadataCacheControl(cacheDecision), policy.VaryHeader(cacheDecision))
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// ---------- 管理员举报队列与处置 ----------

// handleAdminReports 是 GET /api/admin/reports（仅公开/已下架作品，含内部理由与举报人）。
func (s *Server) handleAdminReports(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireUser(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	gate := policy.EvaluateReport(access.FromActor(s.actor(r)), policy.ReportFacts{}, policy.ActionAdminReport)
	if !gate.Allowed {
		s.writePolicyError(w, r, gate)
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	workID := strings.TrimSpace(r.URL.Query().Get("workId"))
	if status != "" && !reports.ValidStatus(status) {
		httpx.WriteError(w, r, s.invalid("status 只能是 open/reviewing/resolved/dismissed"))
		return
	}
	if category != "" && !reports.ValidCategory(category) {
		httpx.WriteError(w, r, s.invalid("category 不合法"))
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 30, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	before, beforeID, err := decodeCursor(r.URL.Query().Get("cursor"), "c")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page, err := s.reportService().List(r.Context(), reports.ListFilter{
		Status: status, Category: category, WorkID: workID,
		Limit: limit, BeforeCreated: before, BeforeID: beforeID,
	})
	if err != nil {
		s.writeReportError(w, r, err)
		return
	}
	viewer := access.FromActor(s.actor(r))
	items := make([]adminReportView, 0, len(page.Items))
	var lastVisible *reports.Report
	for i := range page.Items {
		rp := &page.Items[i]
		reportDecision := policy.EvaluateReport(viewer, reportPolicyFacts(rp), policy.ActionReadReport)
		if !reportDecision.Allowed {
			continue
		}
		// 管理员队列只覆盖公开/已下架作品：用作品读守卫（policy 唯一授权）判定。
		workDecision := policy.Evaluate(viewer, reportWorkFacts(rp), nil, policy.ActionReadMetadata)
		if !workDecision.Allowed {
			continue
		}
		items = append(items, adminReportViewFrom(rp))
		lastVisible = rp
	}
	resp := adminReportListResponse{Items: items}
	if page.HasMore && lastVisible != nil {
		resp.NextCursor = encodeReportCursor(lastVisible)
	}
	httpx.SetCache(w, policy.MetadataCacheControl(gate), policy.VaryHeader(gate))
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// handleAdminDecideReport 是 POST /api/admin/reports/{reportId}/decide。
func (s *Server) handleAdminDecideReport(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.adminReportGate(w, r) {
		return
	}
	var req decideReportRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rp, err := s.reportService().GetByID(r.Context(), r.PathValue("reportId"))
	if err != nil {
		s.writeReportError(w, r, err)
		return
	}
	// 管理员只能处置公开/已下架（曾公开）作品上的举报：private 作品一律 404，
	// 不能凭 reportId 直接处置从未公开作品的举报（不泄露存在性）。
	workDecision := policy.Evaluate(access.FromActor(actor), reportWorkFacts(rp), nil, policy.ActionReadMetadata)
	if !workDecision.Allowed {
		s.writePolicyError(w, r, workDecision)
		return
	}
	// 终态再次处置由 policy 统一产出 409 report_not_open。
	decideGate := policy.EvaluateReport(access.FromActor(actor), reportPolicyFacts(rp), policy.ActionAdminReport)
	if !decideGate.Allowed {
		s.writePolicyError(w, r, decideGate)
		return
	}
	updated, err := s.reportService().Decide(r.Context(), reports.DecideInput{
		ReportID: rp.ID, ActorID: actor.User.ID, Decision: req.Decision,
		InternalReason: req.InternalReason, Resolution: req.Resolution,
		Now: time.Now().UTC(),
	})
	if err != nil {
		s.writeReportError(w, r, err)
		return
	}
	s.audit(r, "report.decide", "report", rp.ID, "success", strings.TrimSpace(req.InternalReason), map[string]any{
		"workId": rp.WorkID, "decision": updated.Status,
	})
	setOperationResult(r, map[string]any{"reportId": rp.ID, "workId": rp.WorkID, "status": updated.Status})
	httpx.WriteJSON(w, http.StatusOK, reportMutationResponse{
		Report: adminReportViewFrom(updated), OperationID: httpx.OperationID(r.Context()),
	})
}

// ---------- 管理员 Issue 违规处置 ----------

// handleAdminModerateIssue 是 POST /api/admin/issues/{issueId}/moderate（hide/unhide）。
func (s *Server) handleAdminModerateIssue(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.adminIssueGate(w, r) {
		return
	}
	issue, err := s.issueService().GetByID(r.Context(), r.PathValue("issueId"), actor.User.ID)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), issue.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req adminModerateIssueRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	action := strings.TrimSpace(req.Action)
	if action != "hide" && action != "unhide" {
		httpx.WriteError(w, r, s.invalid("action 只能是 hide 或 unhide"))
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if action == "hide" {
		if n := issues.RuneLen(reason); n < 1 || n > 400 {
			httpx.WriteError(w, r, s.invalid("隐藏理由必须为 1–400 个字符"))
			return
		}
	}
	// 管理员只处置公开作品的公开 Issue；内部/私有/已删除一律 404。
	d := s.issueDecision(r, work, issue, policy.ActionAdminModerateIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	updated, err := s.issueService().SetHidden(r.Context(), issue.ID, actor.User.ID, action == "hide", reason, time.Now().UTC())
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.admin.hide", "issue", issue.ID, "success", reason, map[string]any{
		"workId": work.ID, "action": action,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "workId": work.ID, "action": action, "hidden": updated.Hidden()})
	httpx.WriteJSON(w, http.StatusOK, issueMutationResponse{
		Issue: s.buildIssueView(r, work, updated), OperationID: httpx.OperationID(r.Context()),
	})
}

// handleAdminDeleteIssueComment 是 DELETE /api/admin/issues/{issueId}/comments/{commentId}。
// 管理员只软删违规评论，不自动下架/撤回作品，也不替作者关闭 Issue。
func (s *Server) handleAdminDeleteIssueComment(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.adminIssueGate(w, r) {
		return
	}
	issue, err := s.issueService().GetByID(r.Context(), r.PathValue("issueId"), actor.User.ID)
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), issue.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	comment, err := s.issueService().GetComment(r.Context(), issue.ID, r.PathValue("commentId"))
	if err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	var req adminDeleteIssueCommentRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if n := issues.RuneLen(reason); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("删除理由必须为 1–400 个字符"))
		return
	}
	d := s.issueDecision(r, work, issue, policy.ActionAdminModerateIssue)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	if comment.DeletedAt != nil {
		s.writeIssueError(w, r, issues.ErrCommentNotFound())
		return
	}
	if err := s.issueService().DeleteComment(r.Context(), issues.DeleteCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: actor.User.ID,
		IsOwner: actor.User.ID == work.OwnerID, IsAdmin: true, Now: time.Now().UTC(),
	}); err != nil {
		s.writeIssueError(w, r, err)
		return
	}
	s.audit(r, "issue.comment.admin_delete", "issue", issue.ID, "success", reason, map[string]any{
		"workId": work.ID, "commentId": comment.ID,
	})
	setOperationResult(r, map[string]any{"issueId": issue.ID, "commentId": comment.ID, "deleted": true})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.WriteHeader(http.StatusNoContent)
}
