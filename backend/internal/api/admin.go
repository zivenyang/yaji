package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/notifications"
	"yaji/internal/policy"
	"yaji/internal/stats"
	"yaji/internal/workstate"
)

// 下架分类（设计 §3.5.2），用于作品级下架与单版隔离。
var takedownCategories = map[string]bool{
	"illegal": true, "malware": true, "security": true, "privacy": true,
	"harassment": true, "hate": true, "spam": true, "copyright": true,
	"impersonation": true, "other": true,
}

func validTakedownCategory(category string) bool { return takedownCategories[category] }

// auditTx 在业务事务内写审计并返回真实 aud_ ID（P1-11）。
// 写审计失败返回 error，调用方必须回滚业务写入，不得返回假成功。
func (s *Server) auditTx(ctx context.Context, q db.Queryer, r *http.Request, action, targetType, targetID, result, reason string, meta map[string]any) (string, error) {
	opID := httpx.OperationID(r.Context())
	if opID == "" {
		return "", httpx.Err(http.StatusInternalServerError, "internal", "缺少 operationId，不能写审计")
	}
	if meta == nil {
		meta = map[string]any{}
	}
	var actorID *string
	actorType := "system"
	if a := s.actor(r); a != nil {
		actorID = &a.User.ID
		actorType = a.AuthType
	}
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	auditID := ids.New("aud")
	_, err := q.Exec(ctx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,reason,meta,created_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now())`,
		auditID, opID, actorID, actorType, action, targetType, targetID, result, reasonPtr, mustJSON(meta))
	if err != nil {
		return "", err
	}
	return auditID, nil
}

// setAuditHeader 在响应头暴露真实审计 ID，供 MCP/客户端续办；业务响应体保持契约形状。
func setAuditHeader(w http.ResponseWriter, auditID string) {
	if auditID != "" {
		w.Header().Set("X-Yaji-Audit-Id", auditID)
	}
}

// handleAdminOverview 管理总览（docs/api-contract.md §6.4）：
// {openReports,openIssues,unreadNotifications,openAppeals,quarantinedVersions,failedJobs,activeMembers}；
// 默认不含首次公开审批，manual 模式才返回 pendingApprovals。旧 quality 计数已删除。
func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var openReports, openIssues, unreadNotifications, openAppeals, quarantinedVersions, failedJobs, activeMembers, pendingApprovals int64
	var funnelWorksCreated, funnelWithVersion, funnelPublished, funnelPublic int64
	err := s.Store.QueryRow(r.Context(), `select
		 (select count(*) from reports r join works w on w.id=r.work_id
		    where r.status in ('open','reviewing')
		      and (w.visibility='public' or (w.moderation_state='taken_down' and w.ever_public))),
		 (select count(*) from issues i join works w on w.id=i.work_id
		    where i.state='open' and i.deleted_at is null and i.hidden_at is null
		      and i.visibility='public' and w.visibility='public'
		      and w.issues_enabled and w.issues_visibility='public'
		      and w.moderation_state <> 'taken_down'),
		 (select count(*) from notifications where read_at is null),
		 (select count(*) from work_appeals where status='open'),
		 (select count(*) from work_versions where status='quarantined'),
		 (select count(*) from jobs where status='failed'),
		 (select count(*) from users where status='active'),
		 (select count(*) from approvals where action='work.publish' and status='pending' and expires_at>now()),
		 (select count(*) from works w where w.created_at >= current_date - interval '29 days'),
		 (select count(*) from works w where w.created_at >= current_date - interval '29 days'
		    and exists (select 1 from work_versions v where v.work_id = w.id)),
		 (select count(*) from works w where w.created_at >= current_date - interval '29 days'
		    and exists (select 1 from work_versions v where v.work_id = w.id and v.status = 'published')),
		 (select count(*) from works w where w.created_at >= current_date - interval '29 days' and w.visibility = 'public')`).
		Scan(&openReports, &openIssues, &unreadNotifications, &openAppeals, &quarantinedVersions, &failedJobs, &activeMembers, &pendingApprovals,
			&funnelWorksCreated, &funnelWithVersion, &funnelPublished, &funnelPublic)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取总览失败"))
		return
	}
	resp := map[string]any{
		"openReports": openReports, "openIssues": openIssues, "unreadNotifications": unreadNotifications,
		"openAppeals": openAppeals, "quarantinedVersions": quarantinedVersions,
		"failedJobs": failedJobs, "activeMembers": activeMembers,
		"funnel": map[string]any{
			"days": 30, "worksCreated": funnelWorksCreated, "withVersion": funnelWithVersion,
			"published": funnelPublished, "public": funnelPublic,
		},
	}
	// 默认 auto 模式不暴露审批计数；manual 实例才需要审批队列。
	if s.Cfg.PublishReview == "manual" {
		resp["pendingApprovals"] = pendingApprovals
	}
	// P3 统计作业摘要：只暴露最后聚合日/状态/最近错误，不含个体数据。
	analytics := map[string]any{"status": "disabled"}
	if s.Cfg.AnalyticsEnabled {
		if st, err := stats.LoadStatus(r.Context(), s.Store); err == nil {
			analytics["status"] = st.Aggregate.Status
			analytics["lastAggregatedDay"] = st.Aggregate.LastAggregatedDay
			analytics["lastError"] = st.Aggregate.LastError
		} else {
			analytics["status"] = "unknown"
		}
	}
	resp["analytics"] = analytics
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// handleAdminWorks 后台内容列表范围：公开作品 + 已下架作品；从未公开的私有作品不进入（§10.6）。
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
	rows, err := db.All[model.Work](r.Context(), s.Store, `select * from works w
		where (w.visibility='public' or (w.moderation_state='taken_down' and w.ever_public))
		order by (w.moderation_state='taken_down') desc, w.published_at desc nulls last, w.id desc limit $1`, limit)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品列表失败"))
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
	state := access.EffectiveState(work)
	if work.Visibility != workstate.VisibilityPublic || state.IsTakenDown() {
		s.audit(r, "work.feature", "work", work.ID, "denied", "not_public", nil)
		httpx.WriteError(w, r, s.notFound())
		return
	}
	ver, err := s.visibleVersion(r.Context(), work, nil)
	if err != nil || ver == nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有公开且有默认正式版的作品可以设为精选"))
		return
	}
	if work.Featured == req.Featured {
		cards, _ := s.buildCards(r.Context(), actor, []model.Work{*work})
		httpx.WriteJSON(w, http.StatusOK, cards[0])
		return
	}
	updated, err := db.One[model.Work](r.Context(), s.Store, `update works set featured=$2, revision=revision+1, updated_at=now()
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

// ---------- 作品级下架/恢复 ----------

type takedownRequest struct {
	Category       string `json:"category"`
	InternalReason string `json:"internalReason"`
	PublicNotice   string `json:"publicNotice"`
}

type restoreRequest struct {
	ActionID       string `json:"actionId"`
	InternalReason string `json:"internalReason"`
}

// requireAdminAudited 管理员鉴权失败时写 denied 审计，满足治理动作三类审计要求。
func (s *Server) requireAdminAudited(w http.ResponseWriter, r *http.Request, action, targetType, targetID string) (*auth.Actor, bool) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		s.audit(r, action, targetType, targetID, "denied", "not_admin", nil)
		httpx.WriteError(w, r, err)
		return nil, false
	}
	return actor, true
}

// handleAdminTakedownWork 管理员下架作品：直接生效、不审批；下架覆盖归档并撤销票据（§3.5、§10.6）。
func (s *Server) handleAdminTakedownWork(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.requireAdminAudited(w, r, "work.takedown", "work", r.PathValue("workId"))
	if !ok {
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionAdminTakedownWork) {
		return
	}
	var req takedownRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Category = strings.TrimSpace(req.Category)
	req.InternalReason = strings.TrimSpace(req.InternalReason)
	req.PublicNotice = strings.TrimSpace(req.PublicNotice)
	if !validTakedownCategory(req.Category) {
		s.audit(r, "work.takedown", "work", work.ID, "failed", "invalid_category", nil)
		httpx.WriteError(w, r, s.invalid("category 不在允许的下架分类中"))
		return
	}
	if n := len([]rune(req.InternalReason)); n < 10 || n > 4000 {
		s.audit(r, "work.takedown", "work", work.ID, "failed", "invalid_reason", nil)
		httpx.WriteError(w, r, s.invalid("内部理由必须为 10–4000 个字符"))
		return
	}
	if len([]rune(req.PublicNotice)) > 400 {
		s.audit(r, "work.takedown", "work", work.ID, "failed", "invalid_notice", nil)
		httpx.WriteError(w, r, s.invalid("公开通知不能超过 400 个字符"))
		return
	}
	// 重复下架幂等：返回当前生效动作。
	if work.ModerationState == workstate.ModerationTakenDown && work.TakedownActionID != nil {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"workId": work.ID, "actionId": *work.TakedownActionID, "state": "taken_down",
			"takenDownAt": work.TakenDownAt, "operationId": httpx.OperationID(r.Context()),
		})
		return
	}
	now := time.Now().UTC()
	actionID := ids.New("wma")
	takedownAuditID := ""
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockWorkTx(r.Context(), tx, work.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `insert into work_moderation_actions(id,work_id,version_id,scope,action,category,
				reason_internal,reason_public,actor_id,created_at)
			values($1,$2,null,'work','takedown',$3,$4,$5,$6,$7)`,
			actionID, work.ID, req.Category, req.InternalReason, req.PublicNotice, actor.User.ID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `update works set moderation_state='taken_down', taken_down_at=$2,
				takedown_action_id=$3, revision=revision+1, updated_at=$2 where id=$1`,
			work.ID, now, actionID); err != nil {
			return err
		}
		// 下架立即撤销该作品全部预览/下载票据（§3.5.3）。
		if err := revokeWorkTickets(r.Context(), tx, work.ID); err != nil {
			return err
		}
		// 未完成的首次公开审批随下架取消。
		if _, err := tx.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='作品已下架', decided_at=$2
			where target_type='work' and target_id=$1 and status='pending'`, work.ID, now); err != nil {
			return err
		}
		auditID, aerr := s.auditTx(r.Context(), tx, r, "work.takedown", "work", work.ID, "success", req.InternalReason, map[string]any{
			"actionId": actionID, "category": req.Category, "publicNotice": req.PublicNotice,
		})
		if aerr != nil {
			return aerr
		}
		takedownAuditID = auditID
		return nil
	})
	if err != nil {
		s.logger.Error("下架作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "下架作品失败"))
		return
	}
	// 通知作品所有者（旁路；去重键 takedown:<actionId>:<userId>，自操作不通知自己）。
	if work.OwnerID != actor.User.ID {
		s.emitNotification(r.Context(), notifications.Event{
			UserID: work.OwnerID, Type: notifications.TypeTakedown,
			WorkID: &work.ID, ActorID: &actor.User.ID,
			Payload:   map[string]any{"workId": work.ID, "title": work.Title, "actionId": actionID, "status": "taken_down", "actorDisplayName": actor.User.DisplayName},
			DedupeKey: "takedown:" + actionID + ":" + work.OwnerID,
		})
	}
	setAuditHeader(w, takedownAuditID)
	setOperationResult(r, map[string]any{"workId": work.ID, "actionId": actionID, "state": "taken_down"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"workId": work.ID, "actionId": actionID, "auditId": takedownAuditID, "state": "taken_down",
		"takenDownAt": now, "operationId": httpx.OperationID(r.Context()),
	})
}

// handleAdminRestoreWork 恢复作品：同一事务内写 moderation_state='clear'、taken_down_at=null、
// takedown_action_id=null（D-07），可见性与归档状态原样保留，不擅自公开/解档。
func (s *Server) handleAdminRestoreWork(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.requireAdminAudited(w, r, "work.restore", "work", r.PathValue("workId"))
	if !ok {
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionAdminRestoreWork) {
		return
	}
	var req restoreRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.InternalReason = strings.TrimSpace(req.InternalReason)
	if n := len([]rune(req.InternalReason)); n < 2 || n > 400 {
		httpx.WriteError(w, r, s.invalid("内部理由必须为 2–400 个字符"))
		return
	}
	actionID := strings.TrimSpace(req.ActionID)
	if actionID == "" && work.TakedownActionID != nil {
		actionID = *work.TakedownActionID
	}
	var restoreActionID, restoreAuditID string
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		var err error
		restoreActionID, err = s.restoreWorkTx(r.Context(), tx, actor.User.ID, work.ID, actionID, req.InternalReason)
		if err != nil {
			return err
		}
		restoreAuditID, err = s.auditTx(r.Context(), tx, r, "work.restore", "work", work.ID, "success", req.InternalReason,
			map[string]any{"actionId": restoreActionID, "restoredFrom": actionID})
		return err
	})
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok {
			httpx.WriteError(w, r, ae)
			return
		}
		s.logger.Error("恢复作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "恢复作品失败"))
		return
	}
	updated, err := s.getWork(r.Context(), work.ID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 通知作品所有者（旁路；去重键 restored:<actionId>:<userId>，自操作不通知自己）。
	if updated.OwnerID != actor.User.ID {
		s.emitNotification(r.Context(), notifications.Event{
			UserID: updated.OwnerID, Type: notifications.TypeRestored,
			WorkID: &updated.ID, ActorID: &actor.User.ID,
			Payload:   map[string]any{"workId": updated.ID, "title": updated.Title, "actionId": restoreActionID, "status": "clear", "actorDisplayName": actor.User.DisplayName},
			DedupeKey: "restored:" + restoreActionID + ":" + updated.OwnerID,
		})
	}
	setAuditHeader(w, restoreAuditID)
	setOperationResult(r, map[string]any{"workId": work.ID, "actionId": restoreActionID, "auditId": restoreAuditID, "state": workState(updated)})
	s.writeWorkCard(w, r, actor, updated)
}

// restoreWorkTx 在事务内执行作品恢复：插入 restore 治理动作、清理 works 下架字段、撤销原下架动作。
func (s *Server) restoreWorkTx(ctx context.Context, tx pgx.Tx, actorID, workID, takedownActionID, reason string) (string, error) {
	now := time.Now().UTC()
	restoreActionID := ids.New("wma")
	if takedownActionID == "" {
		var id string
		err := tx.QueryRow(ctx, `select id from work_moderation_actions
			where work_id=$1 and scope='work' and action='takedown' and revoked_at is null
			order by created_at desc limit 1`, workID).Scan(&id)
		if err != nil {
			if err == db.ErrNotFound {
				return "", httpx.Err(http.StatusConflict, "invalid_state", "作品没有可恢复的下架动作")
			}
			return "", err
		}
		takedownActionID = id
	} else {
		// 客户端回传的 actionId 必须指向本作品当前生效的下架动作，禁止撤销其他作品的治理历史。
		var valid bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from work_moderation_actions
			where id=$1 and work_id=$2 and scope='work' and action='takedown' and revoked_at is null)`,
			takedownActionID, workID).Scan(&valid); err != nil {
			return "", err
		}
		if !valid {
			return "", httpx.Err(http.StatusConflict, "invalid_state", "下架动作不存在或已恢复")
		}
	}
	if _, err := tx.Exec(ctx, `insert into work_moderation_actions(id,work_id,version_id,scope,action,category,
			reason_internal,reason_public,actor_id,created_at)
		values($1,$2,null,'work','restore','',$3,'',$4,$5)`,
		restoreActionID, workID, reason, actorID, now); err != nil {
		return "", err
	}
	// D-07：恢复必须显式清空下架三字段，不能只依赖 FK on delete set null。
	if _, err := tx.Exec(ctx, `update works set moderation_state='clear', taken_down_at=null,
			takedown_action_id=null, revision=revision+1, updated_at=$2 where id=$1`, workID, now); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `update work_moderation_actions set revoked_at=$2, revoked_by=$3
		where id=$1 and work_id=$4 and revoked_at is null`, takedownActionID, now, actorID, workID); err != nil {
		return "", err
	}
	return restoreActionID, nil
}

// ---------- 单版隔离/恢复（= quarantined，可恢复） ----------

// handleAdminTakedownVersion 单版处置：发布中/ready 版本置为 quarantined，作品其他版本不受影响。
func (s *Server) handleAdminTakedownVersion(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.requireAdminAudited(w, r, "version.quarantine", "version", r.PathValue("versionId"))
	if !ok {
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardVersionWrite(w, r, actor, work, version, workstate.ActionAdminQuarantineVersion) {
		return
	}
	var req takedownRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Category = strings.TrimSpace(req.Category)
	req.InternalReason = strings.TrimSpace(req.InternalReason)
	if !validTakedownCategory(req.Category) {
		httpx.WriteError(w, r, s.invalid("category 不在允许的下架分类中"))
		return
	}
	if n := len([]rune(req.InternalReason)); n < 10 || n > 4000 {
		httpx.WriteError(w, r, s.invalid("内部理由必须为 10–4000 个字符"))
		return
	}
	actionID, auditID, defaultID, latestID, err := s.quarantineVersionTx(r.Context(), r, actor.User.ID, work.ID, version.ID, req.Category, req.InternalReason)
	if err != nil {
		if ae := httpx.AsAPIError(err); ae.HTTPStatus < http.StatusInternalServerError {
			httpx.WriteError(w, r, ae)
			return
		}
		if isSerializationFailure(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "版本正在被并发修改，请重试"))
			return
		}
		s.logger.Error("隔离版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "隔离版本失败"))
		return
	}
	updated, _ := s.getVersionInWork(r.Context(), work.ID, version.ID)
	vv, _ := s.buildVersionView(r.Context(), actor, work, updated, false)
	// 通知作品所有者（旁路；去重键 quarantined:<versionId>:<userId>，自操作不通知自己）。
	if work.OwnerID != actor.User.ID {
		s.emitNotification(r.Context(), notifications.Event{
			UserID: work.OwnerID, Type: notifications.TypeQuarantined,
			WorkID: &work.ID, ActorID: &actor.User.ID,
			Payload:   map[string]any{"workId": work.ID, "versionId": version.ID, "title": work.Title, "actionId": actionID, "status": "quarantined", "actorDisplayName": actor.User.DisplayName},
			DedupeKey: "quarantined:" + version.ID + ":" + work.OwnerID,
		})
	}
	setAuditHeader(w, auditID)
	setOperationResult(r, map[string]any{"versionId": version.ID, "actionId": actionID, "auditId": auditID, "status": "quarantined"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "actionId": actionID, "auditId": auditID, "status": "quarantined",
		"defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// quarantineVersionTx 在事务内隔离版本并重算指针（published/ready → quarantined）。
func (s *Server) quarantineVersionTx(ctx context.Context, r *http.Request, actorID, workID, versionID, category, reason string) (actionID, auditID string, defaultID, latestID *string, err error) {
	now := time.Now().UTC()
	actionID = ids.New("wma")
	err = s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorkTx(ctx, tx, workID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into work_moderation_actions(id,work_id,version_id,scope,action,category,
				reason_internal,reason_public,actor_id,created_at)
			values($1,$2,$3,'version','quarantine',$4,$5,'',$6,$7)`,
			actionID, workID, versionID, category, reason, actorID, now); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `update work_versions set status='quarantined'
			where id=$1 and status='published'`, versionID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "版本状态已变化，无法隔离")
		}
		// 隔离版本立即撤销其预览/下载票据。
		if err := revokeVersionTickets(ctx, tx, versionID); err != nil {
			return err
		}
		var rerr error
		defaultID, latestID, rerr = recomputeVersionPointers(ctx, tx, workID)
		if rerr != nil {
			return rerr
		}
		auditID, rerr = s.auditTx(ctx, tx, r, "version.quarantine", "version", versionID, "success", reason,
			map[string]any{"workId": workID, "actionId": actionID, "category": category})
		return rerr
	})
	return actionID, auditID, defaultID, latestID, err
}

// handleAdminRestoreVersion 恢复隔离/撤回版本为 published，并重算指针。
func (s *Server) handleAdminRestoreVersion(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.requireAdminAudited(w, r, "version.restore", "version", r.PathValue("versionId"))
	if !ok {
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardVersionWrite(w, r, actor, work, version, workstate.ActionAdminRestoreVersion) {
		return
	}
	var req restoreRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.InternalReason = strings.TrimSpace(req.InternalReason)
	if n := len([]rune(req.InternalReason)); n < 2 || n > 400 {
		httpx.WriteError(w, r, s.invalid("内部理由必须为 2–400 个字符"))
		return
	}
	actionID, auditID, defaultID, latestID, err := s.restoreVersionTx(r.Context(), r, actor.User.ID, work.ID, version.ID, strings.TrimSpace(req.ActionID), req.InternalReason)
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok {
			httpx.WriteError(w, r, ae)
			return
		}
		s.logger.Error("恢复版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "恢复版本失败"))
		return
	}
	updated, _ := s.getVersionInWork(r.Context(), work.ID, version.ID)
	vv, _ := s.buildVersionView(r.Context(), actor, work, updated, false)
	// 通知作品所有者（旁路；去重键 restored:<actionId>:<userId>，自操作不通知自己）。
	if work.OwnerID != actor.User.ID {
		s.emitNotification(r.Context(), notifications.Event{
			UserID: work.OwnerID, Type: notifications.TypeRestored,
			WorkID: &work.ID, ActorID: &actor.User.ID,
			Payload:   map[string]any{"workId": work.ID, "versionId": version.ID, "title": work.Title, "actionId": actionID, "status": "published", "actorDisplayName": actor.User.DisplayName},
			DedupeKey: "restored:" + actionID + ":" + work.OwnerID,
		})
	}
	setAuditHeader(w, auditID)
	setOperationResult(r, map[string]any{"versionId": version.ID, "actionId": actionID, "auditId": auditID, "status": "published"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "actionId": actionID, "auditId": auditID, "status": "published",
		"defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// restoreVersionTx 恢复 quarantine/withdrawn 版本为 published 并重算指针。
func (s *Server) restoreVersionTx(ctx context.Context, r *http.Request, actorID, workID, versionID, takedownActionID, reason string) (actionID, auditID string, defaultID, latestID *string, err error) {
	now := time.Now().UTC()
	actionID = ids.New("wma")
	var activeActionID string
	qerr := s.Store.QueryRow(ctx, `select id from work_moderation_actions
		where work_id=$1 and version_id=$2 and action='quarantine' and revoked_at is null
		order by created_at desc limit 1`, workID, versionID).Scan(&activeActionID)
	if takedownActionID != "" {
		// 显式回传 actionId 时必须仍指向本版本且未撤销，避免前端用错动作。
		var valid bool
		if err := s.Store.QueryRow(ctx, `select exists(select 1 from work_moderation_actions
			where id=$1 and work_id=$2 and version_id=$3 and scope='version' and action='quarantine' and revoked_at is null)`,
			takedownActionID, workID, versionID).Scan(&valid); err != nil {
			return "", "", nil, nil, err
		}
		if !valid {
			return "", "", nil, nil, httpx.Err(http.StatusConflict, "invalid_state", "隔离动作不存在或已恢复")
		}
	} else if qerr == nil {
		takedownActionID = activeActionID
	}
	err = s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorkTx(ctx, tx, workID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into work_moderation_actions(id,work_id,version_id,scope,action,category,
				reason_internal,reason_public,actor_id,created_at)
			values($1,$2,$3,'version','restore_version','',$4,'',$5,$6)`,
			actionID, workID, versionID, reason, actorID, now); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `update work_versions set status='published', withdrawn_at=null
			where id=$1 and status='quarantined'`, versionID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "版本状态已变化，无法恢复")
		}
		if takedownActionID != "" {
			if _, err := tx.Exec(ctx, `update work_moderation_actions set revoked_at=$2, revoked_by=$3
				where id=$1 and work_id=$4 and version_id=$5 and revoked_at is null`,
				takedownActionID, now, actorID, workID, versionID); err != nil {
				return err
			}
		}
		var rerr error
		defaultID, latestID, rerr = recomputeVersionPointers(ctx, tx, workID)
		if rerr != nil {
			return rerr
		}
		auditID, rerr = s.auditTx(ctx, tx, r, "version.restore", "version", versionID, "success", reason,
			map[string]any{"workId": workID, "actionId": actionID})
		return rerr
	})
	return actionID, auditID, defaultID, latestID, err
}

// ---------- 申诉 ----------

type appealCreateRequest struct {
	Message string `json:"message"`
}

type appealDecisionRequest struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// handleCreateAppeal 所有者提交下架申诉：仅下架且 30 天内；不自动恢复（§3.5.5）。
func (s *Server) handleCreateAppeal(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		s.audit(r, "work.appeal", "work", r.PathValue("workId"), "denied", "not_owner", nil)
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionAppealWork) {
		return
	}
	var req appealCreateRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if n := len([]rune(req.Message)); n < 10 || n > 4000 {
		httpx.WriteError(w, r, s.invalid("申诉说明必须为 10–4000 个字符"))
		return
	}
	action, err := db.One[model.WorkModerationAction](r.Context(), s.Store, `select * from work_moderation_actions
		where work_id=$1 and scope='work' and action='takedown' and revoked_at is null
		order by created_at desc limit 1`, work.ID)
	if err != nil {
		if err == db.ErrNotFound {
			httpx.WriteError(w, r, s.conflict("invalid_state", "作品没有可申诉的下架动作"))
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取治理动作失败"))
		return
	}
	if time.Since(action.CreatedAt) > 30*24*time.Hour {
		httpx.WriteError(w, r, s.conflict("invalid_state", "下架已超过 30 天，不能提交申诉"))
		return
	}
	var openCount int64
	_ = s.Store.QueryRow(r.Context(), `select count(*) from work_appeals where work_id=$1 and status='open'`, work.ID).Scan(&openCount)
	if openCount > 0 {
		httpx.WriteError(w, r, s.conflict("invalid_state", "已有待处理的申诉"))
		return
	}
	now := time.Now().UTC()
	appeal := model.WorkAppeal{
		ID: ids.New("apl"), WorkID: work.ID, ActionID: action.ID, OwnerID: actor.User.ID,
		Message: req.Message, Status: "open", CreatedAt: now,
	}
	var appealAuditID string
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if _, ierr := tx.Exec(r.Context(), `insert into work_appeals(id,work_id,action_id,owner_id,message,status,created_at)
			values($1,$2,$3,$4,$5,$6,$7)`, appeal.ID, appeal.WorkID, appeal.ActionID, appeal.OwnerID, appeal.Message, appeal.Status, appeal.CreatedAt); ierr != nil {
			return ierr
		}
		auditID, aerr := s.auditTx(r.Context(), tx, r, "work.appeal", "work", work.ID, "success", req.Message,
			map[string]any{"appealId": appeal.ID, "actionId": action.ID})
		if aerr != nil {
			return aerr
		}
		appealAuditID = auditID
		return nil
	})
	if err != nil {
		s.logger.Error("提交申诉失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "提交申诉失败"))
		return
	}
	setAuditHeader(w, appealAuditID)
	setOperationResult(r, map[string]any{"appealId": appeal.ID, "auditId": appealAuditID, "status": "open"})
	resp := appealResponse(work, &appeal, "")
	resp["auditId"] = appealAuditID
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

// handleMyAppeals 所有者查看自己的申诉列表。
func (s *Server) handleMyAppeals(w http.ResponseWriter, r *http.Request) {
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
	rows, err := db.All[model.WorkAppeal](r.Context(), s.Store, `select * from work_appeals
		where owner_id=$1 order by created_at desc limit $2`, actor.User.ID, limit)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取申诉失败"))
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for i := range rows {
		title := ""
		if work, werr := s.getWork(r.Context(), rows[i].WorkID); werr == nil {
			title = work.Title
		}
		items = append(items, appealResponse(&model.Work{ID: rows[i].WorkID, Title: title}, &rows[i], ""))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleWorkModeration 所有者/管理员查看作品治理摘要与申诉入口。
func (s *Server) handleWorkModeration(w http.ResponseWriter, r *http.Request) {
	// 治理摘要含内部治理字段：策略结论恒 private,no-store。
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	isOwner := actor != nil && actor.User.ID == work.OwnerID
	isAdmin := actor != nil && actor.IsAdmin()
	// A-02：作者摘要与管理员治理分流。
	//   - 作者仅能读自己的作品摘要；
	//   - 管理员必须同时具备 yaji:admin scope 与可治理目标（公开/下架作品），
	//     不能借 yaji:read 或管理员角色读取从未公开的私有作品（break-glass 另计）。
	if isAdmin && !isOwner {
		if _, aerr := s.requireScope(r, auth.ScopeAdmin); aerr != nil {
			httpx.WriteError(w, r, aerr)
			return
		}
		state := access.EffectiveState(work)
		if !state.IsPublic() {
			httpx.WriteError(w, r, s.notFound())
			return
		}
	} else if !isOwner {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	resp := map[string]any{"state": workState(work), "takenDownAt": work.TakenDownAt, "canAppeal": false}
	if action, aerr := db.One[model.WorkModerationAction](r.Context(), s.Store, `select * from work_moderation_actions
		where work_id=$1 and scope='work' and action='takedown' and revoked_at is null
		order by created_at desc limit 1`, work.ID); aerr == nil {
		actionView := map[string]any{
			"id": action.ID, "scope": action.Scope, "category": action.Category,
			"reasonPublic": action.ReasonPublic, "createdAt": action.CreatedAt,
		}
		// P1-03：内部理由只给管理员治理读；作者/公众只拿公开理由摘要。
		if actor.IsAdmin() {
			actionView["reasonInternal"] = action.ReasonInternal
		}
		resp["action"] = actionView
	}
	openAppeal := false
	if appeal, aerr := db.One[model.WorkAppeal](r.Context(), s.Store, `select * from work_appeals
		where work_id=$1 order by created_at desc limit 1`, work.ID); aerr == nil {
		resp["appeal"] = map[string]any{
			"id": appeal.ID, "status": appeal.Status, "message": appeal.Message,
			"createdAt": appeal.CreatedAt, "decidedAt": appeal.DecidedAt, "decisionReason": appeal.DecisionReason,
		}
		openAppeal = appeal.Status == "open"
	}
	resp["canAppeal"] = workState(work) == "taken_down" && actor.User.ID == work.OwnerID && !openAppeal
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// handleAdminAppeals 管理端申诉列表。
func (s *Server) handleAdminAppeals(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	args := []any{}
	sql := `select * from work_appeals`
	if status != "" {
		if status != "open" && status != "accepted" && status != "rejected" {
			httpx.WriteError(w, r, s.invalid("status 只能是 open、accepted 或 rejected"))
			return
		}
		args = append(args, status)
		sql += ` where status=$1`
	}
	sql += ` order by created_at desc limit 100`
	rows, err := db.All[model.WorkAppeal](r.Context(), s.Store, sql, args...)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取申诉失败"))
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for i := range rows {
		work, _ := s.getWork(r.Context(), rows[i].WorkID)
		title := ""
		if work != nil {
			title = work.Title
		}
		view := appealResponse(&model.Work{ID: rows[i].WorkID, Title: title}, &rows[i], "")
		if work != nil {
			ownerObj := map[string]any{"id": work.OwnerID}
			username := ""
			if owner, oerr := db.One[model.User](r.Context(), s.Store, `select * from users where id=$1`, work.OwnerID); oerr == nil {
				username = owner.Username
				ownerObj["username"] = owner.Username
				ownerObj["displayName"] = owner.DisplayName
			}
			view["work"] = map[string]any{
				"id": work.ID, "title": work.Title,
				"packageName": packageName(username, work.Slug),
				"owner":       ownerObj,
			}
		}
		items = append(items, view)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleAdminDecideAppeal 处理申诉：accepted 时恢复作品；rejected 维持下架。
func (s *Server) handleAdminDecideAppeal(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.requireAdminAudited(w, r, "appeal.decide", "appeal", r.PathValue("appealId"))
	if !ok {
		return
	}
	var err error
	var req appealDecisionRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.Decision != "accepted" && req.Decision != "rejected" {
		httpx.WriteError(w, r, s.invalid("decision 只能是 accepted 或 rejected"))
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 2 || n > 400 {
		httpx.WriteError(w, r, s.invalid("理由必须为 2–400 个字符"))
		return
	}
	appeal, err := db.One[model.WorkAppeal](r.Context(), s.Store, `select * from work_appeals where id=$1`, r.PathValue("appealId"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if appeal.Status != "open" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "申诉已处理"))
		return
	}
	now := time.Now().UTC()
	restored := false
	decideAuditID := ""
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tag, uerr := tx.Exec(r.Context(), `update work_appeals set status=$2, decision_reason=$3,
			decided_by=$4, decided_at=$5 where id=$1 and status='open'`,
			appeal.ID, req.Decision, req.Reason, actor.User.ID, now)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "申诉状态已变化")
		}
		// A-04：accepted/rejected 都必须在业务事务内写真实 aud_，驳回不得 auditId 为空。
		if req.Decision != "accepted" {
			auditID, aerr := s.auditTx(r.Context(), tx, r, "appeal.decide", "appeal", appeal.ID, "success", req.Reason,
				map[string]any{"decision": req.Decision, "workId": appeal.WorkID, "restored": false})
			if aerr != nil {
				return aerr
			}
			decideAuditID = auditID
			return nil
		}
		work, werr := db.One[model.Work](r.Context(), tx, `select * from works where id=$1 for update`, appeal.WorkID)
		if werr != nil {
			return werr
		}
		if access.EffectiveState(work).IsTakenDown() {
			if _, rerr := s.restoreWorkTx(r.Context(), tx, actor.User.ID, work.ID, appeal.ActionID, req.Reason); rerr != nil {
				return rerr
			}
			restored = true
		}
		auditID, aerr := s.auditTx(r.Context(), tx, r, "appeal.decide", "appeal", appeal.ID, "success", req.Reason,
			map[string]any{"decision": req.Decision, "workId": appeal.WorkID, "restored": restored})
		if aerr != nil {
			return aerr
		}
		decideAuditID = auditID
		return nil
	})
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok {
			httpx.WriteError(w, r, ae)
			return
		}
		s.logger.Error("处理申诉失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "处理申诉失败"))
		return
	}
	// 通知申诉人（旁路；去重键 appeal_decided:<appealId>:<userId>，自操作不通知自己）。
	if appeal.OwnerID != "" && appeal.OwnerID != actor.User.ID {
		s.emitNotification(r.Context(), notifications.Event{
			UserID: appeal.OwnerID, Type: notifications.TypeAppealDecided,
			WorkID: &appeal.WorkID, ActorID: &actor.User.ID,
			Payload:   map[string]any{"workId": appeal.WorkID, "actionId": appeal.ActionID, "appealId": appeal.ID, "status": req.Decision, "actorDisplayName": actor.User.DisplayName},
			DedupeKey: "appeal_decided:" + appeal.ID + ":" + appeal.OwnerID,
		})
	}
	setAuditHeader(w, decideAuditID)
	setOperationResult(r, map[string]any{"appealId": appeal.ID, "auditId": decideAuditID, "status": req.Decision, "restored": restored})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"id": appeal.ID, "auditId": decideAuditID, "status": req.Decision, "decidedAt": now, "restored": restored,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// ---------- 治理健康 ----------

// handleAdminModeration 管理端治理列表：下架作品、隔离版本与待处理申诉计数。
// quarantined 条目必须带非空 actionId（前端恢复单版用它），works 条目给出治理摘要。
func (s *Server) handleAdminModeration(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var pendingAppeals, quarantinedVersions, takenDownWorks int64
	if err := s.Store.QueryRow(r.Context(), `select
		 (select count(*) from work_appeals where status='open'),
		 (select count(*) from work_versions where status='quarantined'),
		 (select count(*) from works where moderation_state='taken_down' and ever_public)`).
		Scan(&pendingAppeals, &quarantinedVersions, &takenDownWorks); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取治理计数失败"))
		return
	}

	// 下架作品条目：id/title/owner/state/archived/takenDownAt/latestAction。
	workRows, err := db.All[model.Work](r.Context(), s.Store, `select * from works
		where moderation_state='taken_down' and ever_public
		order by taken_down_at desc nulls last, id desc limit 50`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取下架作品失败"))
		return
	}
	ownerIDs := make([]string, 0, len(workRows))
	for i := range workRows {
		ownerIDs = append(ownerIDs, workRows[i].OwnerID)
	}
	ownerMap := map[string]cardOwner{}
	if len(ownerIDs) > 0 {
		if rows, oerr := db.All[cardOwner](r.Context(), s.Store,
			`select id,username,display_name from users where id = any($1)`, uniq(ownerIDs)); oerr == nil {
			for _, owner := range rows {
				ownerMap[owner.ID] = owner
			}
		}
	}
	workIDs := make([]string, 0, len(workRows))
	for i := range workRows {
		workIDs = append(workIDs, workRows[i].ID)
	}
	latestActions := map[string]model.WorkModerationAction{}
	actorMap := map[string]cardOwner{}
	if len(workIDs) > 0 {
		if rows, aerr := db.All[model.WorkModerationAction](r.Context(), s.Store, `select distinct on (work_id) *
			from work_moderation_actions where work_id = any($1) and scope='work' and action='takedown'
			order by work_id, created_at desc`, workIDs); aerr == nil {
			actorIDs := make([]string, 0, len(rows))
			for _, action := range rows {
				latestActions[action.WorkID] = action
				actorIDs = append(actorIDs, action.ActorID)
			}
			// 治理操作者通常是管理员，不一定在作品 owner 集合里，需单独批量补 displayName。
			if len(actorIDs) > 0 {
				if actors, uerr := db.All[cardOwner](r.Context(), s.Store,
					`select id,username,display_name from users where id = any($1)`, uniq(actorIDs)); uerr == nil {
					for _, actor := range actors {
						actorMap[actor.ID] = actor
					}
				}
			}
		}
	}
	works := make([]map[string]any, 0, len(workRows))
	for i := range workRows {
		w := workRows[i]
		ownerInfo := ownerMap[w.OwnerID]
		item := map[string]any{
			"id": w.ID, "title": w.Title,
			"owner": map[string]any{
				"id": w.OwnerID, "username": ownerInfo.Username, "displayName": ownerInfo.DisplayName,
			},
			"state":       workState(&w),
			"archived":    w.ArchivedAt != nil,
			"takenDownAt": w.TakenDownAt,
		}
		if action, ok := latestActions[w.ID]; ok {
			// 治理动作完整形状：前端恢复/申诉要用 actionId；内部理由只给管理员。
			item["latestAction"] = map[string]any{
				"id": action.ID, "scope": action.Scope, "action": action.Action,
				"category": action.Category, "reasonInternal": action.ReasonInternal,
				"reasonPublic": action.ReasonPublic, "createdAt": action.CreatedAt,
				"actor": map[string]any{
					"id": action.ActorID, "username": actorMap[action.ActorID].Username,
					"displayName": actorMap[action.ActorID].DisplayName,
				},
			}
		}
		works = append(works, item)
	}

	// 隔离版本条目：必须包含非空 actionId，供前端恢复单版时回传校验目标。
	type quarantinedRow struct {
		VersionID     string     `db:"version_id"`
		WorkID        string     `db:"work_id"`
		WorkTitle     string     `db:"work_title"`
		Semver        string     `db:"semver"`
		ScanState     string     `db:"scan_state"`
		ScanFindings  []byte     `db:"scan_findings"`
		ActionID      *string    `db:"action_id"`
		Category      *string    `db:"category"`
		ReasonPublic  *string    `db:"reason_public"`
		QuarantinedAt *time.Time `db:"quarantined_at"`
	}
	versionRows, err := db.All[quarantinedRow](r.Context(), s.Store, `select v.id as version_id, v.work_id, w.title as work_title,
			v.semver, v.scan_state, v.scan_findings,
			a.id as action_id, a.category, a.reason_public,
			coalesce(a.created_at, v.created_at) as quarantined_at
		from work_versions v join works w on w.id=v.work_id
		left join lateral (select * from work_moderation_actions ma
			where ma.version_id=v.id and ma.action='quarantine' and ma.revoked_at is null
			order by ma.created_at desc limit 1) a on true
		where v.status='quarantined' order by v.created_at desc limit 50`)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取隔离版本失败"))
		return
	}
	quarantined := make([]map[string]any, 0, len(versionRows))
	for _, row := range versionRows {
		findingsCount := 0
		if len(row.ScanFindings) > 0 {
			var findings []json.RawMessage
			if err := json.Unmarshal(row.ScanFindings, &findings); err == nil {
				findingsCount = len(findings)
			}
		}
		item := map[string]any{
			"workId": row.WorkID, "workTitle": row.WorkTitle, "versionId": row.VersionID,
			"semver": row.Semver, "scanState": row.ScanState, "findingsCount": findingsCount,
			"quarantinedAt": row.QuarantinedAt, // 无 active action 的脏数据为 null，不 panic
		}
		// actionId 必须非空：隔离动作写入与状态更新在同一事务完成，异常脏数据显式暴露。
		if row.ActionID != nil {
			item["actionId"] = *row.ActionID
		} else {
			item["actionId"] = ""
		}
		if row.Category != nil {
			item["category"] = *row.Category
		}
		if row.ReasonPublic != nil {
			item["reasonPublic"] = *row.ReasonPublic
		}
		quarantined = append(quarantined, item)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"counts": map[string]any{
			"pendingAppeals": pendingAppeals, "quarantinedVersions": quarantinedVersions,
			"takenDownWorks": takenDownWorks,
		},
		"works": works, "quarantined": quarantined,
	})
}

// appealResponse 组装申诉对象；workTitle 为空时仍返回 workId。
func appealResponse(work *model.Work, appeal *model.WorkAppeal, workTitle string) map[string]any {
	if workTitle == "" && work != nil {
		workTitle = work.Title
	}
	resp := map[string]any{
		"id": appeal.ID, "workId": appeal.WorkID, "workTitle": workTitle,
		"status": appeal.Status, "message": appeal.Message, "createdAt": appeal.CreatedAt,
		"decidedAt": appeal.DecidedAt, "decisionReason": appeal.DecisionReason,
	}
	return resp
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
	}](r.Context(), s.Store, `select u.id,u.username,u.display_name,u.role,u.status,u.created_at,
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
	target, err := db.One[model.User](r.Context(), s.Store, `select * from users where id=$1`, r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if target.Status == "disabled" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": target.View(), "operationId": httpx.OperationID(r.Context())})
		return
	}
	var updated *model.User
	lastAdmin := false
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		if _, lockErr := s.Store.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('yaji-local-admin',0))`); lockErr != nil {
			return lockErr
		}
		var role string
		if e := s.Store.QueryRow(ctx, `select role from users where id=$1 for update`, target.ID).Scan(&role); e != nil {
			return e
		}
		if role == "admin" && !s.Auth.HasLogin(ctx, "", target.ID) {
			lastAdmin = true
			return nil
		}
		var updateErr error
		updated, updateErr = db.One[model.User](ctx, s.Store, `update users set status='disabled', updated_at=now() where id=$1 returning *`, target.ID)
		return updateErr
	})
	if lastAdmin {
		s.audit(r, "member.disable", "user", target.ID, "denied", "last_admin", nil)
		httpx.WriteError(w, r, s.conflict("last_admin", "不能停用最后一名可登录的管理员"))
		return
	}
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
	target, err := db.One[model.User](r.Context(), s.Store, `select * from users where id=$1`, r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if target.Status == "active" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": target.View(), "operationId": httpx.OperationID(r.Context())})
		return
	}
	updated, err := db.One[model.User](r.Context(), s.Store, `update users set status='active', updated_at=now()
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
	rows, err := db.All[model.Audit](r.Context(), s.Store, sql, args...)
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
	op, err := db.One[model.Operation](r.Context(), s.Store, `select * from operations where id=$1`, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if !s.canViewOperation(r, actor, op.ActorID) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	result, errJSON, redacted := s.projectOperationForViewer(r.Context(), actor, op)
	view := model.OperationView{
		ID: op.ID, Action: op.Action, Status: op.Status,
		Result: result, Error: errJSON, CreatedAt: op.CreatedAt, UpdatedAt: op.UpdatedAt, Redacted: redacted,
	}
	if !redacted {
		// 不能披露时连目标引用也不返回；操作 ID 仍保留给有权查询者。
		view.ActorID = op.ActorID
		view.TargetType = op.TargetType
		view.TargetID = op.TargetID
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Job](r.Context(), s.Store, `select * from jobs order by started_at desc limit 50`)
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
