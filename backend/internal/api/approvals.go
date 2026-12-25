package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

func (s *Server) approvalView(ctx context.Context, a *model.Approval) (model.ApprovalView, error) {
	v := model.ApprovalView{
		ID: a.ID, Action: a.Action, TargetID: a.TargetID, TargetType: a.TargetType,
		Payload: a.Payload, Status: a.Status, Reason: a.Reason, ExpiresAt: a.ExpiresAt,
		CreatedAt: a.CreatedAt, DecidedAt: a.DecidedAt, ConsumedAt: a.ConsumedAt,
	}
	if r, err := db.One[cardOwner](ctx, s.Store, `select id,display_name from users where id=$1`, a.RequesterID); err == nil {
		v.Requester = model.UserRef{ID: r.ID, DisplayName: r.DisplayName}
	}
	return v, nil
}

// 查询只投影到期事实，筛选条件与单条读取使用同一个数据库时钟。
const approvalReadQuery = `select * from (
    select id, action, requester_id, target_type, target_id, payload,
           case when status='pending' and expires_at<=now() then 'expired' else status end as status,
           reason, decision_reason, expires_at, created_at, decided_at, consumed_at, decided_by
    from approvals
) current_approvals`

// 只有审批决定才会将过期状态持久化到这一条记录。
func (s *Server) expireStaleApprovals(ctx context.Context, id string) {
	_, _ = s.Store.Exec(ctx, `update approvals set status='expired' where id=$1 and status='pending' and expires_at <= now()`, id)
}

// manualApprovalsEnabled 报告首次公开审批是否启用；A-06 要求 auto 下遗留审批
// 不可执行、审批列表不可用，服务端/MCP/Web 共用同一开关。
func (s *Server) manualApprovalsEnabled() bool { return s.Cfg.PublishReview == "manual" }

// errManualModeDisabled 是 auto 模式下遗留 pending 审批的统一错误（409）。
func errManualModeDisabled() *httpx.APIError {
	return httpx.Err(http.StatusConflict, "manual_mode_disabled", "当前为自动发布模式，遗留审批不可用")
}

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// A-06：auto 模式审批列表不可用，避免遗留 pending 被前端当作可操作。
	if !s.manualApprovalsEnabled() {
		httpx.WriteError(w, r, errManualModeDisabled())
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	args := []any{}
	sql := approvalReadQuery
	where := []string{}
	if actor.IsAdmin() {
		// 管理员队列可见全部。
	} else {
		args = append(args, actor.User.ID)
		where = append(where, `requester_id=$1`)
	}
	if status != "" {
		if status != "pending" && status != "approved" && status != "denied" && status != "expired" &&
			status != "consumed" && status != "cancelled" {
			httpx.WriteError(w, r, s.invalid("status 参数无效"))
			return
		}
		args = append(args, status)
		where = append(where, `status=$`+itoa(len(args)))
	}
	if len(where) > 0 {
		sql += ` where ` + strings.Join(where, " and ")
	}
	sql += ` order by created_at desc limit 100`
	rows, err := db.All[model.Approval](r.Context(), s.Store, sql, args...)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取审批列表失败"))
		return
	}
	items := make([]model.ApprovalView, 0, len(rows))
	for i := range rows {
		v, _ := s.approvalView(r.Context(), &rows[i])
		items = append(items, v)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetApproval(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	id := r.PathValue("id")
	a, err := db.One[model.Approval](r.Context(), s.Store, approvalReadQuery+` where id=$1`, id)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if !actor.IsAdmin() && actor.User.ID != a.RequesterID {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	view, _ := s.approvalView(r.Context(), a)
	httpx.WriteJSON(w, http.StatusOK, view)
}

type approvalDecisionRequest struct {
	Reason string `json:"reason"`
}

func (s *Server) loadApprovalForDecision(r *http.Request) (*model.Approval, *authActor, error) {
	actor, err := s.requireAdmin(r)
	if err != nil {
		if a := s.actor(r); a != nil {
			s.audit(r, "approval."+approvalMode(r), "approval", r.PathValue("id"), "denied", "not_admin", nil)
		}
		return nil, nil, err
	}
	id := r.PathValue("id")
	s.expireStaleApprovals(r.Context(), id)
	a, err := db.One[model.Approval](r.Context(), s.Store, `select * from approvals where id=$1`, id)
	if err != nil {
		return nil, nil, httpx.Err(http.StatusNotFound, "not_found", "审批不存在")
	}
	if a.RequesterID == actor.User.ID {
		s.audit(r, "approval."+approvalMode(r), "approval", a.ID, "denied", "self_approval", nil)
		return nil, nil, httpx.Err(http.StatusForbidden, "approval_self", "发起人不能审批自己的请求")
	}
	return a, actor, nil
}

// authActor 别名减少跨文件导入噪音。
type authActor = auth.Actor

func approvalMode(r *http.Request) string {
	if strings.HasSuffix(r.URL.Path, "/approve") {
		return "approve"
	}
	return "deny"
}

func approvalStateConflict(a *model.Approval) *httpx.APIError {
	switch a.Status {
	case "consumed":
		return httpx.Err(http.StatusConflict, "approval_consumed", "该审批已被消费，不能重复执行")
	case "denied":
		return httpx.Err(http.StatusConflict, "approval_denied", "该审批已被拒绝")
	case "expired":
		return httpx.Err(http.StatusConflict, "approval_expired", "审批已过期，请重新发起")
	case "cancelled":
		return httpx.Err(http.StatusConflict, "approval_cancelled", "审批已被取消（作品转私或重新发起），不能执行")
	case "approved":
		return httpx.Err(http.StatusConflict, "invalid_state", "审批状态异常")
	case "pending":
		return nil
	default:
		return httpx.Err(http.StatusConflict, "invalid_state", "审批状态异常")
	}
}

// approvalStaleError 表示审批绑定状态已失效。执行事务会提交取消状态，
// 然后向调用方返回 409，绝不把 stale 审批留在 pending 状态供复用。
type approvalStaleError struct {
	Code           string
	Message        string
	DecisionReason string
}

func (e *approvalStaleError) Error() string { return e.Message }

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	a, actor, err := s.loadApprovalForDecision(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// A-06：manual 切换到 auto 后，遗留 pending 审批 approve/deny 一律 409。
	if !s.manualApprovalsEnabled() {
		httpx.WriteError(w, r, errManualModeDisabled())
		return
	}
	var req approvalDecisionRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("审批说明必须为 1–400 个字符"))
		return
	}
	if a.Status != "pending" {
		if a.Status == "expired" {
			s.audit(r, "approval.approve", "approval", a.ID, "failed", "approval_expired", nil)
		}
		httpx.WriteError(w, r, approvalStateConflict(a))
		return
	}
	requester, err := db.One[model.User](r.Context(), s.Store, `select * from users where id=$1`, a.RequesterID)
	if err != nil || requester.Status != "active" {
		s.audit(r, "approval.approve", "approval", a.ID, "denied", "requester_inactive", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "requester_inactive", "发起人已被禁用，不能执行该审批"))
		return
	}
	if time.Now().UTC().After(a.ExpiresAt) {
		s.expireStaleApprovals(r.Context(), a.ID)
		s.audit(r, "approval.approve", "approval", a.ID, "failed", "approval_expired", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "approval_expired", "审批已过期，请重新发起"))
		return
	}
	now := time.Now().UTC()
	var result map[string]any
	var staleErr *approvalStaleError
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if a.TargetType == "work" {
			if err := lockWorkTx(r.Context(), tx, a.TargetID); err != nil {
				return err
			}
		}
		locked, err := db.One[model.Approval](r.Context(), tx, `select * from approvals where id=$1 for update`, a.ID)
		if err != nil {
			return err
		}
		if locked.Status != "pending" {
			return approvalStateConflict(locked)
		}
		if time.Now().UTC().After(locked.ExpiresAt) {
			return httpx.Err(http.StatusConflict, "approval_expired", "审批已过期，请重新发起")
		}
		res, err := s.executeApprovalAction(r.Context(), tx, locked, actor.User.ID, req.Reason)
		if err != nil {
			var se *approvalStaleError
			if errors.As(err, &se) {
				// 绑定状态已失效：在同一事务内把审批置 cancelled 并提交，
				// 避免错误回滚后又留下可复用的 pending。
				if _, uerr := tx.Exec(r.Context(), `update approvals set status='cancelled', decided_by=$2,
					decision_reason=$3, decided_at=now(), consumed_at=null where id=$1 and status='pending'`,
					locked.ID, actor.User.ID, se.DecisionReason); uerr != nil {
					return uerr
				}
				staleErr = se
				return nil
			}
			return err
		}
		result = res
		tag, err := tx.Exec(r.Context(), `update approvals set status='consumed', decided_by=$2, decision_reason=$3,
			decided_at=$4, consumed_at=$4 where id=$1 and status='pending'`, locked.ID, actor.User.ID, req.Reason, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "approval_consumed", "该审批已被消费")
		}
		return nil
	})
	if err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			result := "failed"
			if ae.HTTPStatus == http.StatusForbidden {
				result = "denied"
			}
			s.audit(r, "approval.approve", "approval", a.ID, result, ae.Code, nil)
			httpx.WriteError(w, r, ae)
			return
		}
		if isSerializationFailure(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "审批目标正在被并发修改，请重试"))
			return
		}
		s.logger.Error("执行审批失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "执行审批失败"))
		return
	}
	if staleErr != nil {
		s.audit(r, "approval.approve", "approval", a.ID, "failed", staleErr.Code, map[string]any{"action": a.Action, "targetId": a.TargetID})
		setOperationResult(r, map[string]any{"approvalId": a.ID, "status": "cancelled", "action": a.Action})
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, staleErr.Code, staleErr.Message))
		return
	}
	s.audit(r, "approval.approve", "approval", a.ID, "success", req.Reason, map[string]any{
		"action": a.Action, "targetId": a.TargetID, "requesterId": a.RequesterID, "result": result,
	})
	setOperationResult(r, map[string]any{"approvalId": a.ID, "status": "consumed", "action": a.Action})
	updated, _ := db.One[model.Approval](r.Context(), s.Store, `select * from approvals where id=$1`, a.ID)
	view, _ := s.approvalView(r.Context(), updated)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"approvalId": a.ID, "approval": view, "result": result,
		"operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) handleDeny(w http.ResponseWriter, r *http.Request) {
	a, actor, err := s.loadApprovalForDecision(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// A-06：manual 切换到 auto 后，遗留 pending 审批 approve/deny 一律 409。
	if !s.manualApprovalsEnabled() {
		httpx.WriteError(w, r, errManualModeDisabled())
		return
	}
	var req approvalDecisionRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 1 || n > 400 {
		httpx.WriteError(w, r, s.invalid("拒绝说明必须为 1–400 个字符"))
		return
	}
	if a.Status != "pending" {
		httpx.WriteError(w, r, approvalStateConflict(a))
		return
	}
	tag, err := s.Store.Exec(r.Context(), `update approvals set status='denied', decided_by=$2, decision_reason=$3, decided_at=now()
		where id=$1 and status='pending'`, a.ID, actor.User.ID, req.Reason)
	if err != nil || tag.RowsAffected() != 1 {
		httpx.WriteError(w, r, s.conflict("approval_consumed", "审批状态已变化"))
		return
	}
	s.audit(r, "approval.deny", "approval", a.ID, "success", req.Reason, map[string]any{"action": a.Action, "targetId": a.TargetID})
	setOperationResult(r, map[string]any{"approvalId": a.ID, "status": "denied"})
	updated, _ := db.One[model.Approval](r.Context(), s.Store, `select * from approvals where id=$1`, a.ID)
	view, _ := s.approvalView(r.Context(), updated)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"approvalId": a.ID, "approval": view, "operationId": httpx.OperationID(r.Context()),
	})
}

// executeApprovalAction 在审批事务内重新检查授权、目标修订与状态，并执行被绑定的动作。
func (s *Server) executeApprovalAction(ctx context.Context, tx pgx.Tx, a *model.Approval, approverID, reason string) (map[string]any, error) {
	switch a.Action {
	case "work.publish":
		var payload struct {
			Visibility       string `json:"visibility"`
			Revision         int64  `json:"revision"`
			IssuesVisibility string `json:"issuesVisibility"`
			ReleaseSnapshot  string `json:"releaseSnapshot"`
		}
		if err := json.Unmarshal(a.Payload, &payload); err != nil || payload.Visibility != "public" {
			return nil, httpx.Err(http.StatusConflict, "invalid_state", "审批载荷无效")
		}
		work, err := db.One[model.Work](ctx, tx, `select * from works where id=$1 for update`, a.TargetID)
		if err != nil {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "作品不存在")
		}
		if work.OwnerID != a.RequesterID {
			return nil, httpx.Err(http.StatusForbidden, "forbidden", "发起人已不再是作品所有者")
		}
		if work.Visibility == "public" {
			// 作品已被其他路径公开：该审批不再是有效待执行动作，取消而不是复用。
			return nil, &approvalStaleError{Code: "stale", Message: "作品已公开，该审批已失效", DecisionReason: "superseded"}
		}
		if work.Revision != payload.Revision {
			return nil, &approvalStaleError{Code: "stale", Message: "作品修订在审批期间已变化，请重新发起首次公开", DecisionReason: "superseded"}
		}
		// manual 模式也不降低公开完整性要求：类型未解析或没有已发布版本时审批失效（§3.3.1）。
		if work.Kind == nil {
			return nil, &approvalStaleError{Code: "kind_pending", Message: "作品类型尚未解析，公开审批已失效", DecisionReason: "cancelled"}
		}
		versions, err := db.All[model.WorkVersion](ctx, tx, `select * from work_versions where work_id=$1 and status='published' order by id for update`, work.ID)
		if err != nil {
			return nil, err
		}
		if len(versions) == 0 {
			return nil, &approvalStaleError{Code: "no_published_version", Message: "作品没有已发布版本，公开审批已失效", DecisionReason: "cancelled"}
		}
		if payload.ReleaseSnapshot != "" {
			current, err := releaseSnapshot(work, versions)
			if err != nil {
				return nil, err
			}
			if current != payload.ReleaseSnapshot {
				return nil, &approvalStaleError{Code: "stale", Message: "将公开的版本或作品信息已变化，请重新核对", DecisionReason: "superseded"}
			}
		}
		if problem := publicReleaseError(versions, nil); problem != nil {
			return nil, &approvalStaleError{Code: problem.Code, Message: problem.Message, DecisionReason: "cancelled"}
		}
		if err := checkReviewedApproval(ctx, tx, a, work); err != nil {
			return nil, err
		}
		explicitIssues := payload.IssuesVisibility
		if explicitIssues != "public" && explicitIssues != "internal" {
			explicitIssues = ""
		}
		updated, err := makeWorkPublicTx(ctx, tx, work.ID, explicitIssues)
		if err != nil {
			return nil, err
		}
		return map[string]any{"workId": updated.ID, "visibility": "public"}, nil
	default:
		return nil, httpx.Err(http.StatusConflict, "unsupported_action", "不支持的审批动作")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
