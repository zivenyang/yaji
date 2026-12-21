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
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// evidenceRow 是 version_evidence 与记录者的联表行。
type evidenceRow struct {
	ID               string    `db:"id"`
	Client           string    `db:"client"`
	ClientVersion    string    `db:"client_version"`
	Environment      string    `db:"environment"`
	Task             string    `db:"task"`
	Outcome          string    `db:"outcome"`
	Method           string    `db:"method"`
	VerificationKind string    `db:"verification_kind"`
	RecordedBy       string    `db:"recorded_by"`
	RecordedAt       time.Time `db:"recorded_at"`
	DisplayName      string    `db:"display_name"`
}

// Keep the array shape for older clients. Callers must signal an unavailable
// history separately from a successful read with zero checks.
func (s *Server) loadEvidence(ctx context.Context, versionID string) ([]model.EvidenceView, error) {
	rows, err := db.All[evidenceRow](ctx, s.Store, `select e.id,e.client,e.client_version,e.environment,e.task,
			e.outcome,e.method,coalesce(e.verification_kind,'') as verification_kind,e.recorded_by,e.recorded_at,coalesce(u.display_name,'') as display_name
		from version_evidence e left join users u on u.id=e.recorded_by
		where e.version_id=$1 and e.issue_id is null order by e.recorded_at asc, e.id asc`, versionID)
	if err != nil {
		return []model.EvidenceView{}, err
	}
	out := make([]model.EvidenceView, 0, len(rows))
	for _, row := range rows {
		out = append(out, evidenceView(row))
	}
	return out, nil
}

func evidenceView(row evidenceRow) model.EvidenceView {
	return model.EvidenceView{
		ID:               row.ID,
		Harness:          row.Client,
		HarnessVer:       row.ClientVersion,
		Environment:      row.Environment,
		Task:             row.Task,
		Outcome:          row.Outcome,
		Method:           row.Method,
		VerificationKind: row.VerificationKind,
		RecordedBy:       &model.UserRef{ID: row.RecordedBy, DisplayName: row.DisplayName},
		Date:             row.RecordedAt,
	}
}

type recordEvidenceRequest struct {
	Harness          string  `json:"harness"`
	HarnessVer       string  `json:"harnessVersion"`
	Environment      string  `json:"environment"`
	Task             string  `json:"task"`
	Outcome          string  `json:"outcome"`
	Method           string  `json:"method"`
	VerificationKind string  `json:"verificationKind"`
	Number           *int    `json:"number"`
	TaskID           *string `json:"taskId"`
	// Client/ClientVer 是 harness/harnessVersion 的兼容别名，便于按表字段语义提交。
	Client    string `json:"client"`
	ClientVer string `json:"clientVersion"`
}

// handleRecordEvidence 记录一次真实执行结果（passed/failed）。仅作品所有者、
// 且版本已发布时可写。记录成功不代表平台已验证安全或客户端兼容。
func (s *Server) handleRecordEvidence(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req recordEvidenceRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Harness = strings.TrimSpace(req.Harness)
	req.HarnessVer = strings.TrimSpace(req.HarnessVer)
	if req.Harness == "" {
		req.Harness = strings.TrimSpace(req.Client)
	}
	if req.HarnessVer == "" {
		req.HarnessVer = strings.TrimSpace(req.ClientVer)
	}
	req.Environment = strings.TrimSpace(req.Environment)
	req.Task = strings.TrimSpace(req.Task)
	req.Outcome = strings.TrimSpace(req.Outcome)
	req.Method = strings.TrimSpace(req.Method)
	if n := len([]rune(req.Harness)); n < 1 || n > 100 {
		httpx.WriteError(w, r, s.invalid("harness 必须为 1–100 个字符"))
		return
	}
	if n := len([]rune(req.HarnessVer)); n > 100 {
		httpx.WriteError(w, r, s.invalid("harnessVersion 不能超过 100 个字符"))
		return
	}
	if n := len([]rune(req.Environment)); n > 200 {
		httpx.WriteError(w, r, s.invalid("environment 不能超过 200 个字符"))
		return
	}
	if n := len([]rune(req.Task)); n < 1 || n > 500 {
		httpx.WriteError(w, r, s.invalid("task 必须为 1–500 个字符"))
		return
	}
	if req.Outcome != "passed" && req.Outcome != "failed" {
		httpx.WriteError(w, r, s.invalid("outcome 只能是 passed 或 failed"))
		return
	}
	if n := len([]rune(req.Method)); n > 100 {
		httpx.WriteError(w, r, s.invalid("method 不能超过 100 个字符"))
		return
	}
	req.VerificationKind = strings.TrimSpace(req.VerificationKind)
	if (req.VerificationKind != "" || req.Number != nil || req.TaskID != nil) && !issues.ValidVerificationKind(req.VerificationKind) {
		httpx.WriteError(w, r, s.invalid("关联验证请声明 verificationKind，取值为 file_check、isolated_run 或 real_environment"))
		return
	}
	if (req.Number != nil && *req.Number < 1) || (req.TaskID != nil && strings.TrimSpace(*req.TaskID) == "") {
		httpx.WriteError(w, r, s.invalid("请提供有效的 Issue 编号或修复任务 ID"))
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "version.record_evidence", "version", r.PathValue("versionId"), "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以记录验证证据"))
		return
	}
	// P1 生命周期守卫：归档只读（work_archived 409）、下架停止（work_taken_down 410/404），
	// 统一走 workstate 状态矩阵，避免本文件与作品主流程各写一套判断。
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		s.audit(r, "version.record_evidence", "version", r.PathValue("versionId"), "denied", "work_state", nil)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if version.Status == workstate.VersionQuarantined {
		httpx.WriteError(w, r, s.conflict(workstate.CodeWorkQuarantined, "被隔离的版本不能记录验证证据"))
		return
	}
	if version.Status != workstate.VersionPublished || version.WithdrawnAt != nil {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有已发布版本可以记录验证证据"))
		return
	}
	row := evidenceRow{
		ID: ids.New("evi"), Client: req.Harness, ClientVersion: req.HarnessVer,
		Environment: req.Environment, Task: req.Task, Outcome: req.Outcome, Method: req.Method,
		RecordedBy: actor.User.ID, DisplayName: actor.User.DisplayName, VerificationKind: req.VerificationKind,
	}
	var issueID *string
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		// Same lock order as advancing a repair. A concurrent check cannot
		// change the latest outcome during resolve.
		var task *agentTask
		if req.TaskID != nil {
			var err error
			task, err = db.One[agentTask](ctx, s.Store, `select * from agent_tasks where id=$1 and actor_id=$2
				and work_id=$3 and version_id=$4 and goal='repair' and status='active' for update`,
				*req.TaskID, actor.ID(), work.ID, version.ID)
			if errors.Is(err, db.ErrNotFound) {
				return s.notFound()
			}
			if err != nil {
				return err
			}
			if req.Number != nil && *req.Number != *task.Number {
				return s.invalid("任务与 Issue 编号不一致")
			}
			req.Number = task.Number
		}
		if err := lockWorkTx(ctx, s.Store, work.ID); err != nil {
			return err
		}
		guard, err := s.Store.Exec(ctx, `select w.id from works w join work_versions v on v.work_id=w.id
			where w.id=$1 and w.owner_id=$2 and w.revision=$3 and v.id=$4 and v.status=$5 and v.withdrawn_at is null
			for update of w,v`, work.ID, actor.ID(), work.Revision, version.ID, version.Status)
		if err != nil {
			return err
		}
		if guard.RowsAffected() != 1 {
			return s.conflict("conflict", "作品或版本已变化，请重新核对")
		}
		var issueRevision *int64
		if req.Number != nil {
			issue, err := db.One[issues.Issue](ctx, s.Store, `select * from issues where work_id=$1 and number=$2 for update`, work.ID, *req.Number)
			if errors.Is(err, db.ErrNotFound) {
				return s.notFound()
			}
			if err != nil {
				return err
			}
			if !s.issueDecision(r, work, issue, policy.ActionReadIssue).Allowed {
				return s.notFound()
			}
			issueID, issueRevision = &issue.ID, &issue.VerificationRevision
			if task != nil {
				task.issue = issue
			}
		}
		if task != nil {
			next, err := s.nextTaskStep(r.WithContext(ctx), task, work, version)
			if err != nil {
				return err
			}
			if next != "verify" && next != "resolve" && next != "finish" {
				return s.conflict("target_changed", "修复任务目标已变化，请重新核对")
			}
		}
		return s.Store.QueryRow(ctx, `insert into version_evidence(id,work_id,version_id,client,client_version,environment,
			task,outcome,method,recorded_by,verification_kind,issue_id,issue_revision,agent_task_id,recorded_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,''),$12,$13,$14,clock_timestamp()) returning recorded_at`,
			row.ID, work.ID, version.ID, row.Client, row.ClientVersion, row.Environment, row.Task, row.Outcome,
			row.Method, row.RecordedBy, row.VerificationKind, issueID, issueRevision, req.TaskID).Scan(&row.RecordedAt)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	view := evidenceView(row)
	view.Number, view.TaskID = req.Number, ptrValue(req.TaskID)
	s.audit(r, "version.record_evidence", "version", version.ID, "success", req.Outcome, map[string]any{
		"workId": work.ID, "outcome": req.Outcome, "harness": req.Harness, "evidenceId": row.ID,
	})
	setOperationResult(r, map[string]any{
		"workId": work.ID, "versionId": version.ID, "evidenceId": view.ID, "outcome": view.Outcome,
	})
	out := map[string]any{
		"evidence": view, "versionId": version.ID, "workId": work.ID,
		"operationId": httpx.OperationID(r.Context()),
	}
	if issueID != nil {
		out["issueId"] = *issueID
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}
