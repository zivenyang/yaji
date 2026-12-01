package api

import (
	"context"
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

// evidenceRow 是 version_evidence 与记录者的联表行。
type evidenceRow struct {
	ID            string    `db:"id"`
	Client        string    `db:"client"`
	ClientVersion string    `db:"client_version"`
	Environment   string    `db:"environment"`
	Task          string    `db:"task"`
	Outcome       string    `db:"outcome"`
	Method        string    `db:"method"`
	RecordedBy    string    `db:"recorded_by"`
	RecordedAt    time.Time `db:"recorded_at"`
	DisplayName   string    `db:"display_name"`
}

// loadEvidence 读取版本验证证据并按时间升序返回。查询失败时返回空列表，
// 不因证据读取失败而阻断版本详情。
func (s *Server) loadEvidence(ctx context.Context, versionID string) []model.EvidenceView {
	rows, err := db.All[evidenceRow](ctx, s.Store, `select e.id,e.client,e.client_version,e.environment,e.task,
			e.outcome,e.method,e.recorded_by,e.recorded_at,coalesce(u.display_name,'') as display_name
		from version_evidence e left join users u on u.id=e.recorded_by
		where e.version_id=$1 order by e.recorded_at asc, e.id asc`, versionID)
	if err != nil {
		return []model.EvidenceView{}
	}
	out := make([]model.EvidenceView, 0, len(rows))
	for _, row := range rows {
		out = append(out, evidenceView(row))
	}
	return out
}

func evidenceView(row evidenceRow) model.EvidenceView {
	return model.EvidenceView{
		ID:          row.ID,
		Harness:     row.Client,
		HarnessVer:  row.ClientVersion,
		Environment: row.Environment,
		Task:        row.Task,
		Outcome:     row.Outcome,
		Method:      row.Method,
		RecordedBy:  &model.UserRef{ID: row.RecordedBy, DisplayName: row.DisplayName},
		Date:        row.RecordedAt,
	}
}

type recordEvidenceRequest struct {
	Harness     string `json:"harness"`
	HarnessVer  string `json:"harnessVersion"`
	Environment string `json:"environment"`
	Task        string `json:"task"`
	Outcome     string `json:"outcome"`
	Method      string `json:"method"`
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
	if version.Status != workstate.VersionPublished {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有已发布版本可以记录验证证据"))
		return
	}
	now := time.Now().UTC()
	row := evidenceRow{
		ID: ids.New("evi"), Client: req.Harness, ClientVersion: req.HarnessVer,
		Environment: req.Environment, Task: req.Task, Outcome: req.Outcome, Method: req.Method,
		RecordedBy: actor.User.ID, RecordedAt: now, DisplayName: actor.User.DisplayName,
	}
	_, err = s.Store.Exec(r.Context(), `insert into version_evidence(id,work_id,version_id,client,client_version,environment,task,outcome,method,recorded_by,recorded_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		row.ID, work.ID, version.ID, row.Client, row.ClientVersion, row.Environment,
		row.Task, row.Outcome, row.Method, row.RecordedBy, row.RecordedAt)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存验证证据失败"))
		return
	}
	view := evidenceView(row)
	s.audit(r, "version.record_evidence", "version", version.ID, "success", req.Outcome, map[string]any{
		"workId": work.ID, "outcome": req.Outcome, "harness": req.Harness,
	})
	setOperationResult(r, map[string]any{
		"workId": work.ID, "versionId": version.ID, "evidenceId": view.ID, "outcome": view.Outcome,
	})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"evidence": view, "versionId": version.ID, "workId": work.ID,
		"operationId": httpx.OperationID(r.Context()),
	})
}
