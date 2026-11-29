package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
)

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ov := model.OverviewView{}
	err := s.Store.Pool.QueryRow(r.Context(), `
		select
		 (select count(*) from feedback f join works w on w.id=f.work_id
		    where f.kind='report' and f.status in ('open','tracking') and w.visibility='public'),
		 (select count(*) from feedback f join works w on w.id=f.work_id
		    where f.kind='quality' and f.status in ('open','tracking') and w.visibility='public'),
		 (select count(*) from jobs where status='failed'),
		 (select count(*) from users where status='active')`).
		Scan(&ov.PendingReports, &ov.OpenQuality, &ov.FailedJobs, &ov.ActiveMembers)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取总览失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAdminWorks(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 100, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Work](r.Context(), s.Store.Pool, `select w.* from works w
		join work_versions rv on rv.id=w.recommended_version_id and rv.status='published'
		where w.visibility='public' order by w.published_at desc nulls last, w.id desc limit $1`, limit)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取公开作品失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, rows)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": cards})
}

type featureRequest struct {
	Featured bool   `json:"featured"`
	Reason   string `json:"reason"`
}

func (s *Server) handleFeatureWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		if a := s.actor(r); a != nil {
			s.audit(r, "work.feature", "work", r.PathValue("workId"), "denied", "not_admin", nil)
		}
		httpx.WriteError(w, r, err)
		return
	}
	var req featureRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("理由必须为 1–400 个字符"))
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.Visibility != "public" {
		s.audit(r, "work.feature", "work", work.ID, "denied", "not_public", nil)
		httpx.WriteError(w, r, s.notFound())
		return
	}
	ver, err := s.visibleVersion(r.Context(), work)
	if err != nil || ver == nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有公开且有已发布推荐版本的作品可以设为精选"))
		return
	}
	if work.Featured == req.Featured {
		cards, _ := s.buildCards(r.Context(), actor, []model.Work{*work})
		httpx.WriteJSON(w, http.StatusOK, cards[0])
		return
	}
	updated, err := db.One[model.Work](r.Context(), s.Store.Pool, `update works set featured=$2, revision=revision+1, updated_at=now()
		where id=$1 returning *`, work.ID, req.Featured)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新精选状态失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, []model.Work{*updated})
	s.audit(r, "work.feature", "work", work.ID, "success", req.Reason, map[string]any{"featured": req.Featured})
	setOperationResult(r, map[string]any{"workId": work.ID, "featured": req.Featured})
	httpx.WriteJSON(w, http.StatusOK, cards[0])
}

// handleAdminWithdraw 管理员撤回公开版本；撤回公开作品的推荐版需要另一名管理员审批。
func (s *Server) handleAdminWithdraw(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		if a := s.actor(r); a != nil {
			s.audit(r, "version.withdraw", "version", r.PathValue("versionId"), "denied", "not_admin", nil)
		}
		httpx.WriteError(w, r, err)
		return
	}
	var req reasonRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if err := validateReason(req.Reason, 2); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.Visibility != "public" {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if version.Status == "withdrawn" {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
		return
	}
	if version.Status != "published" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有已发布版本可以撤回"))
		return
	}
	if work.RecommendedVersionID != nil && *work.RecommendedVersionID == version.ID {
		// 高风险动作：管理员撤回公开作品的推荐版，需要另一名管理员审批。
		existing, err := db.One[model.Approval](r.Context(), s.Store.Pool, `select * from approvals
			where action='version.withdraw' and target_id=$1 and requester_id=$2 and status='pending' order by created_at desc limit 1`,
			version.ID, actor.User.ID)
		if err == nil {
			view, _ := s.approvalView(r.Context(), existing)
			httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
				"approvalId": existing.ID, "approval": view, "message": "撤回公开作品推荐版需要另一名管理员审批",
				"operationId": httpx.OperationID(r.Context()),
			})
			return
		}
		now := time.Now().UTC()
		payload, _ := json.Marshal(map[string]any{
			"reason": req.Reason, "workId": work.ID, "versionId": version.ID, "workRevision": work.Revision,
		})
		approval := model.Approval{
			ID: ids.New("apr"), Action: "version.withdraw", RequesterID: actor.User.ID,
			TargetType: "version", TargetID: version.ID, Payload: payload, Status: "pending",
			Reason: &req.Reason, ExpiresAt: now.Add(s.Cfg.ApprovalTTL), CreatedAt: now,
		}
		_, err = s.Store.Pool.Exec(r.Context(), `insert into approvals(id,action,requester_id,target_type,target_id,payload,status,reason,expires_at,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			approval.ID, approval.Action, approval.RequesterID, approval.TargetType, approval.TargetID,
			approval.Payload, approval.Status, approval.Reason, approval.ExpiresAt, approval.CreatedAt)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建审批失败"))
			return
		}
		view, _ := s.approvalView(r.Context(), &approval)
		s.audit(r, "version.withdraw_request", "version", version.ID, "success", req.Reason, map[string]any{"workId": work.ID, "requiresApproval": true})
		setOperationResult(r, map[string]any{"approvalId": approval.ID, "versionId": version.ID, "status": "pending_approval"})
		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
			"approvalId": approval.ID, "approval": view, "message": "撤回公开作品推荐版需要另一名管理员审批",
			"operationId": httpx.OperationID(r.Context()),
		})
		return
	}
	now := time.Now().UTC()
	updated, err := db.One[model.Version](r.Context(), s.Store.Pool, `update work_versions set status='withdrawn', withdrawn_at=$2
		where id=$1 and status='published' returning *`, version.ID, now)
	if err != nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "版本状态已变化"))
		return
	}
	updated.Decode()
	s.audit(r, "version.withdraw", "version", version.ID, "success", req.Reason, map[string]any{"workId": work.ID, "admin": true})
	vv, _ := s.buildVersionView(r.Context(), actor, work, updated, false)
	setOperationResult(r, map[string]any{"versionId": version.ID, "status": "withdrawn"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleAdminMembers(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[struct {
		ID          string    `db:"id"`
		Username    string    `db:"username"`
		DisplayName string    `db:"display_name"`
		Role        string    `db:"role"`
		Status      string    `db:"status"`
		CreatedAt   time.Time `db:"created_at"`
		Sessions    int64     `db:"sessions"`
	}](r.Context(), s.Store.Pool, `select u.id,u.username,u.display_name,u.role,u.status,u.created_at,
			(select count(*) from sessions s where s.user_id=u.id and s.revoked_at is null and s.expires_at>now()) as sessions
		from users u order by u.created_at asc`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取成员失败"))
		return
	}
	items := make([]model.MemberView, 0, len(rows))
	for _, row := range rows {
		items = append(items, model.MemberView{
			ID: row.ID, Username: row.Username, DisplayName: row.DisplayName, Role: row.Role,
			Status: row.Status, CreatedAt: row.CreatedAt, Sessions: row.Sessions,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleDisableMember(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		if a := s.actor(r); a != nil {
			s.audit(r, "member.disable", "user", r.PathValue("userId"), "denied", "not_admin", nil)
		}
		httpx.WriteError(w, r, err)
		return
	}
	var req reasonRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("理由必须为 1–400 个字符"))
		return
	}
	target, err := db.One[model.User](r.Context(), s.Store.Pool, `select * from users where id=$1`, r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if target.Status == "disabled" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": target.View(), "operationId": httpx.OperationID(r.Context())})
		return
	}
	if target.Role == "admin" {
		var activeAdmins int64
		_ = s.Store.Pool.QueryRow(r.Context(), `select count(*) from users where role='admin' and status='active'`).Scan(&activeAdmins)
		if activeAdmins <= 1 {
			s.audit(r, "member.disable", "user", target.ID, "denied", "last_admin", nil)
			httpx.WriteError(w, r, s.conflict("last_admin", "不能停用最后一名应急管理员"))
			return
		}
	}
	updated, err := db.One[model.User](r.Context(), s.Store.Pool, `update users set status='disabled', updated_at=now()
		where id=$1 returning *`, target.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "停用账号失败"))
		return
	}
	if err := s.Auth.RevokeAllUserCredentials(r.Context(), target.ID); err != nil {
		s.logger.Error("撤销账号凭证失败", "error", err, "userId", target.ID)
	}
	s.audit(r, "member.disable", "user", target.ID, "success", req.Reason, map[string]any{"operatorId": actor.User.ID})
	setOperationResult(r, map[string]any{"userId": target.ID, "status": "disabled"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": updated.View(), "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleEnableMember(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		if a := s.actor(r); a != nil {
			s.audit(r, "member.enable", "user", r.PathValue("userId"), "denied", "not_admin", nil)
		}
		httpx.WriteError(w, r, err)
		return
	}
	var req reasonRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("理由必须为 1–400 个字符"))
		return
	}
	target, err := db.One[model.User](r.Context(), s.Store.Pool, `select * from users where id=$1`, r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if target.Status == "active" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": target.View(), "operationId": httpx.OperationID(r.Context())})
		return
	}
	updated, err := db.One[model.User](r.Context(), s.Store.Pool, `update users set status='active', updated_at=now()
		where id=$1 returning *`, target.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "启用账号失败"))
		return
	}
	s.audit(r, "member.enable", "user", target.ID, "success", req.Reason, nil)
	setOperationResult(r, map[string]any{"userId": target.ID, "status": "active"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": updated.View(), "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 50, 1, 200)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	args := []any{}
	sql := `select a.*, u.display_name as actor_name from audit a left join users u on u.id=a.actor_id`
	where := []string{}
	if q != "" {
		args = append(args, "%"+q+"%")
		where = append(where, `(a.action ilike $1 or a.target_type ilike $1 or a.target_id ilike $1 or a.operation_id ilike $1
			or u.display_name ilike $1 or u.username ilike $1)`)
	}
	if len(where) > 0 {
		sql += ` where ` + strings.Join(where, " and ")
	}
	sql += ` order by a.created_at desc limit $` + itoa(len(args)+1)
	args = append(args, limit)
	rows, err := db.All[model.Audit](r.Context(), s.Store.Pool, sql, args...)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取审计失败"))
		return
	}
	items := make([]model.AuditView, 0, len(rows))
	for i := range rows {
		a := rows[i]
		v := model.AuditView{
			ID: a.ID, OperationID: a.OperationID, Action: a.Action, TargetType: a.TargetType,
			TargetID: a.TargetID, Result: a.Result, Reason: a.Reason, Meta: a.Meta, CreatedAt: a.CreatedAt,
		}
		if a.ActorID != nil {
			name := ""
			if a.ActorName != nil {
				name = *a.ActorName
			}
			v.Actor = &model.UserRef{ID: *a.ActorID, DisplayName: name}
		}
		items = append(items, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleOperation(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	op, err := db.One[model.Operation](r.Context(), s.Store.Pool, `select * from operations where id=$1`, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if !s.canViewOperation(r, actor, op.ActorID) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.OperationView{
		ID: op.ID, Action: op.Action, ActorID: op.ActorID, TargetType: op.TargetType, TargetID: op.TargetID,
		Status: op.Status, Result: op.Result, Error: op.Error, CreatedAt: op.CreatedAt, UpdatedAt: op.UpdatedAt,
	})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Job](r.Context(), s.Store.Pool, `select * from jobs order by started_at desc limit 50`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作业失败"))
		return
	}
	items := make([]model.JobView, 0, len(rows))
	for _, j := range rows {
		items = append(items, model.JobView{
			ID: j.ID, Kind: j.Kind, Status: j.Status, TargetID: j.TargetID, Commit: j.CommitSHA,
			Error: j.Error, Meta: j.Meta, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
