package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

type feedbackWorkInfo struct {
	ID      string `db:"id"`
	Title   string `db:"title"`
	OwnerID string `db:"owner_id"`
	Vis     string `db:"visibility"`
}

// feedbackView 组装 FeedbackView。includeInternal 仅管理员举报视图使用。
func (s *Server) feedbackView(ctx context.Context, actor *auth.Actor, fb *model.Feedback, includeInternal bool) (model.FeedbackView, error) {
	view := model.FeedbackView{
		ID: fb.ID, Kind: fb.Kind, VersionID: fb.VersionID, Title: fb.Title,
		Expected: fb.Expected, Actual: fb.Actual, Environment: fb.Environment,
		Status: fb.Status, CreatedAt: fb.CreatedAt, UpdatedAt: fb.UpdatedAt,
	}
	work, err := db.One[feedbackWorkInfo](ctx, s.Store, `select id,title,owner_id,visibility from works where id=$1`, fb.WorkID)
	if err == nil {
		view.Work = model.FeedbackWorkRef{ID: work.ID, Title: work.Title}
	}
	reporter, err := db.One[cardOwner](ctx, s.Store, `select id,display_name from users where id=$1`, fb.ReporterID)
	if err == nil {
		view.Reporter = model.UserRef{ID: reporter.ID, DisplayName: reporter.DisplayName}
	}
	if fb.AssigneeID != nil {
		if a, err := db.One[cardOwner](ctx, s.Store, `select id,display_name from users where id=$1`, *fb.AssigneeID); err == nil {
			view.Assignee = &model.UserRef{ID: a.ID, DisplayName: a.DisplayName}
		}
	}
	if fb.ResolutionExpl != nil {
		res := &model.FeedbackResolutionView{Explanation: *fb.ResolutionExpl, FixedVersionID: fb.FixedVersionID, At: fb.ResolvedAt}
		if fb.FixedVersionID != nil {
			var semver string
			if err := s.Store.QueryRow(ctx, `select semver from work_versions where id=$1`, *fb.FixedVersionID).Scan(&semver); err == nil {
				res.FixedVersion = &semver
			}
		}
		view.Resolution = res
	}
	if work != nil && actor != nil {
		switch fb.Kind {
		case "quality":
			view.CanReply = actor.User.ID == work.OwnerID
		case "report":
			view.CanReply = actor.IsAdmin()
		}
		if includeInternal && actor.IsAdmin() {
			view.InternalReason = fb.InternalReason
		}
	}
	return view, nil
}

// canReadFeedback 判断读取权限；无权限统一 404。
func (s *Server) canReadFeedback(actor *auth.Actor, fb *model.Feedback, work *feedbackWorkInfo) bool {
	if actor == nil {
		return false
	}
	if actor.User.ID == fb.ReporterID {
		return true
	}
	if fb.Kind == "quality" {
		if work != nil && actor.User.ID == work.OwnerID {
			return true
		}
		// 管理员读取公开作品 quality 也属于治理路径：角色为 admin 且凭证具备 yaji:admin。
		if actor.IsAdmin() && actor.HasScope(auth.ScopeAdmin) && work != nil && work.Vis == "public" {
			return true
		}
	}
	if fb.Kind == "report" && actor.IsAdmin() && actor.HasScope(auth.ScopeAdmin) {
		return true
	}
	return false
}

type submitFeedbackRequest struct {
	VersionID   string `json:"versionId"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Expected    string `json:"expected"`
	Actual      string `json:"actual"`
	Environment string `json:"environment"`
}

func (s *Server) handleSubmitFeedback(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeFeedback)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req submitFeedbackRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Expected = strings.TrimSpace(req.Expected)
	req.Actual = strings.TrimSpace(req.Actual)
	if req.Kind != "quality" && req.Kind != "report" {
		httpx.WriteError(w, r, s.invalid("kind 只能是 quality 或 report"))
		return
	}
	if n := len([]rune(req.Title)); n < 2 || n > 120 {
		httpx.WriteError(w, r, s.invalid("标题必须为 2–120 个字符"))
		return
	}
	if req.Kind == "quality" {
		if n := len([]rune(req.Expected)); n < 1 || n > 2000 {
			httpx.WriteError(w, r, s.invalid("预期必须为 1–2000 个字符"))
			return
		}
	} else if n := len([]rune(req.Expected)); n > 2000 {
		httpx.WriteError(w, r, s.invalid("预期不能超过 2000 个字符"))
		return
	}
	if n := len([]rune(req.Actual)); n < 1 || n > 2000 {
		httpx.WriteError(w, r, s.invalid("实际必须为 1–2000 个字符"))
		return
	}
	if len([]rune(req.Environment)) > 200 {
		httpx.WriteError(w, r, s.invalid("环境说明不能超过 200 个字符"))
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	// 归档=只读、下架=停止互动：新反馈属于 Issue/评论类写操作（§3.4、§3.5.3、lead 裁决 2）。
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionCreateIssue) {
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, req.VersionID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 反馈统一落到已发布版本；隔离/撤回版本不提供反馈入口（固定链接不回退）。
	if version.Status != workstate.VersionPublished {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return
	}
	var assignee *string
	if req.Kind == "quality" {
		assignee = &work.OwnerID
	}
	now := time.Now().UTC()
	fb := model.Feedback{
		ID: ids.New("fb"), WorkID: work.ID, VersionID: version.ID, Kind: req.Kind,
		ReporterID: actor.User.ID, AssigneeID: assignee, Title: req.Title,
		Expected: req.Expected, Actual: req.Actual, Environment: req.Environment,
		Status: "open", CreatedAt: now, UpdatedAt: now,
	}
	_, err = s.Store.Exec(r.Context(), `insert into feedback(id,work_id,version_id,kind,reporter_id,assignee_id,title,expected,actual,environment,status,created_at,updated_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		fb.ID, fb.WorkID, fb.VersionID, fb.Kind, fb.ReporterID, fb.AssigneeID, fb.Title,
		fb.Expected, fb.Actual, fb.Environment, fb.Status, fb.CreatedAt, fb.UpdatedAt)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "提交反馈失败"))
		return
	}
	view, _ := s.feedbackView(r.Context(), actor, &fb, false)
	s.audit(r, "feedback.submit", "feedback", fb.ID, "success", "", map[string]any{"workId": work.ID, "versionId": version.ID, "kind": fb.Kind})
	setOperationResult(r, map[string]any{"feedbackId": fb.ID, "status": "open", "workId": work.ID})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"feedback": view, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) loadFeedback(ctx context.Context, id string) (*model.Feedback, *feedbackWorkInfo, error) {
	fb, err := db.One[model.Feedback](ctx, s.Store, `select * from feedback where id=$1`, id)
	if err != nil {
		return nil, nil, httpx.Err(http.StatusNotFound, "not_found", "反馈不存在")
	}
	work, err := db.One[feedbackWorkInfo](ctx, s.Store, `select id,title,owner_id,visibility from works where id=$1`, fb.WorkID)
	if err != nil {
		return nil, nil, httpx.Err(http.StatusNotFound, "not_found", "反馈不存在")
	}
	return fb, work, nil
}

func (s *Server) handleGetFeedback(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	fb, work, err := s.loadFeedback(r.Context(), r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.canReadFeedback(actor, fb, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	// 内部理由属于治理数据：必须是管理员角色，且当前凭证明确具备 yaji:admin。
	// 仅角色为 admin 但 Bearer 只持有 yaji:read 的凭证看不到内部理由。
	includeInternal := actor.IsAdmin() && actor.HasScope(auth.ScopeAdmin) && fb.Kind == "report"
	view, _ := s.feedbackView(r.Context(), actor, fb, includeInternal)
	httpx.WriteJSON(w, http.StatusOK, view)
}

func (s *Server) handleMyFeedback(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 50, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Feedback](r.Context(), s.Store,
		`select * from feedback where reporter_id=$1 order by created_at desc limit $2`, actor.User.ID, limit)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取我的反馈失败"))
		return
	}
	items := make([]model.FeedbackView, 0, len(rows))
	for i := range rows {
		v, _ := s.feedbackView(r.Context(), actor, &rows[i], false)
		items = append(items, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleFeedbackTodo(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Feedback](r.Context(), s.Store, `select f.* from feedback f
		join works w on w.id=f.work_id
		where w.owner_id=$1 and f.kind='quality' and f.status in ('open','tracking')
		order by f.created_at asc limit 100`, actor.User.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取待办失败"))
		return
	}
	items := make([]model.FeedbackView, 0, len(rows))
	for i := range rows {
		v, _ := s.feedbackView(r.Context(), actor, &rows[i], false)
		items = append(items, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) loadFeedbackForMaintainer(r *http.Request) (*model.Feedback, *feedbackWorkInfo, *auth.Actor, error) {
	actor, err := s.requireScope(r, auth.ScopeFeedback)
	if err != nil {
		return nil, nil, nil, err
	}
	fb, work, err := s.loadFeedback(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, nil, nil, err
	}
	if fb.Kind != "quality" || work.OwnerID != actor.User.ID {
		s.audit(r, "feedback."+r.URL.Path, "feedback", fb.ID, "denied", "not_maintainer", nil)
		return nil, nil, nil, httpx.Err(http.StatusNotFound, "not_found", "反馈不存在")
	}
	return fb, work, actor, nil
}

func (s *Server) handleTrackFeedback(w http.ResponseWriter, r *http.Request) {
	fb, _, actor, err := s.loadFeedbackForMaintainer(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	switch fb.Status {
	case "tracking":
		view, _ := s.feedbackView(r.Context(), actor, fb, false)
		httpx.WriteJSON(w, http.StatusOK, view)
		return
	case "open":
	default:
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有 open 反馈可以进入处理中"))
		return
	}
	updated, err := db.One[model.Feedback](r.Context(), s.Store,
		`update feedback set status='tracking', updated_at=now() where id=$1 and status='open' returning *`, fb.ID)
	if err != nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "反馈状态已变化"))
		return
	}
	s.audit(r, "feedback.track", "feedback", fb.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"feedbackId": fb.ID, "status": "tracking"})
	view, _ := s.feedbackView(r.Context(), actor, updated, false)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"feedback": view, "operationId": httpx.OperationID(r.Context())})
}

type resolveFeedbackRequest struct {
	Explanation    string  `json:"explanation"`
	FixedVersionID *string `json:"fixedVersionId"`
}

func (s *Server) handleResolveFeedback(w http.ResponseWriter, r *http.Request) {
	fb, work, actor, err := s.loadFeedbackForMaintainer(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req resolveFeedbackRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Explanation = strings.TrimSpace(req.Explanation)
	if n := len([]rune(req.Explanation)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("解决说明必须为 1–400 个字符"))
		return
	}
	if fb.Status != "tracking" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有处理中反馈可以标记解决"))
		return
	}
	var fixedVersion *model.WorkVersion
	if req.FixedVersionID != nil && strings.TrimSpace(*req.FixedVersionID) != "" {
		fv, err := s.getVersionInWork(r.Context(), fb.WorkID, strings.TrimSpace(*req.FixedVersionID))
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "invalid_fixed_version", "修复版必须是同作品已发布且未撤回的版本"))
			return
		}
		target, err := s.getVersionInWork(r.Context(), fb.WorkID, fb.VersionID)
		if err != nil {
			httpx.WriteError(w, r, s.notFound())
			return
		}
		if fv.Status != "published" || fv.PublishedAt == nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "invalid_fixed_version", "修复版必须已发布且未撤回"))
			return
		}
		if target.PublishedAt == nil || !fv.PublishedAt.After(*target.PublishedAt) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "invalid_fixed_version", "修复版发布时间必须晚于被反馈版本"))
			return
		}
		fixedVersion = fv
	}
	var fixedID *string
	if fixedVersion != nil {
		fixedID = &fixedVersion.ID
	}
	updated, err := db.One[model.Feedback](r.Context(), s.Store, `update feedback set
			status='resolved', resolution_explanation=$2, fixed_version_id=$3, resolved_at=now(), updated_at=now()
			where id=$1 and status='tracking' returning *`, fb.ID, req.Explanation, fixedID)
	if err != nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "反馈状态已变化"))
		return
	}
	_ = work
	s.audit(r, "feedback.resolve", "feedback", fb.ID, "success", req.Explanation, map[string]any{"fixedVersionId": fixedID})
	setOperationResult(r, map[string]any{"feedbackId": fb.ID, "status": "resolved", "fixedVersionId": fixedID})
	view, _ := s.feedbackView(r.Context(), actor, updated, false)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"feedback": view, "operationId": httpx.OperationID(r.Context())})
}

type dismissFeedbackRequest struct {
	InternalReason string `json:"internalReason"`
}

func (s *Server) handleDismissFeedback(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeAdmin)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !actor.IsAdmin() {
		s.audit(r, "feedback.dismiss", "feedback", r.PathValue("id"), "denied", "not_admin", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "forbidden", "需要管理员权限"))
		return
	}
	var req dismissFeedbackRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.InternalReason = strings.TrimSpace(req.InternalReason)
	if n := len([]rune(req.InternalReason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("内部理由必须为 1–400 个字符"))
		return
	}
	fb, _, err := s.loadFeedback(r.Context(), r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if fb.Kind != "report" {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "反馈不存在"))
		return
	}
	switch fb.Status {
	case "dismissed":
		view, _ := s.feedbackView(r.Context(), actor, fb, true)
		httpx.WriteJSON(w, http.StatusOK, view)
		return
	case "open", "tracking":
	default:
		httpx.WriteError(w, r, s.conflict("invalid_state", "已解决的举报不能直接驳回"))
		return
	}
	updated, err := db.One[model.Feedback](r.Context(), s.Store, `update feedback set
			status='dismissed', internal_reason=$2, updated_at=now()
			where id=$1 and status in ('open','tracking') returning *`, fb.ID, req.InternalReason)
	if err != nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "举报状态已变化"))
		return
	}
	s.audit(r, "feedback.dismiss", "feedback", fb.ID, "success", req.InternalReason, nil)
	setOperationResult(r, map[string]any{"feedbackId": fb.ID, "status": "dismissed"})
	view, _ := s.feedbackView(r.Context(), actor, updated, true)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"feedback": view, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleAdminReports(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Feedback](r.Context(), s.Store, `select f.* from feedback f
		join works w on w.id=f.work_id
		where f.kind='report' and w.visibility='public'
		order by f.created_at desc limit 100`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取举报队列失败"))
		return
	}
	items := make([]model.FeedbackView, 0, len(rows))
	for i := range rows {
		v, _ := s.feedbackView(r.Context(), actor, &rows[i], true)
		items = append(items, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// P1-14 裁决：quality 管理队列 P1 只保留只读历史查看（P2 由 Issues 替换）；
// 平台管理员不能处置 quality（track/resolve/dismiss 均要求作品所有者或仅 report）。
func (s *Server) handleAdminQuality(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Feedback](r.Context(), s.Store, `select f.* from feedback f
		join works w on w.id=f.work_id
		where f.kind='quality' and w.visibility='public'
		order by f.created_at desc limit 100`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取质量队列失败"))
		return
	}
	items := make([]model.FeedbackView, 0, len(rows))
	counts := map[string]int64{"open": 0, "tracking": 0, "resolved": 0, "dismissed": 0}
	for i := range rows {
		v, _ := s.feedbackView(r.Context(), actor, &rows[i], false)
		items = append(items, v)
		counts[rows[i].Status]++
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "counts": counts})
}

var _ = errors.Is
