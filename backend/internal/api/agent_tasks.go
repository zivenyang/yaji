package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/issues"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// A task records an intent, not a grant. Every step needs the current author,
// scope, expected revision, and a new decision from the underlying action.
type agentTask struct {
	issue                   *issues.Issue
	proof                   *issues.AuthorVerification
	MinimumVerificationKind *string `db:"minimum_verification_kind" json:"-"`

	ID           string    `db:"id" json:"taskId"`
	ActorID      string    `db:"actor_id" json:"-"`
	WorkID       string    `db:"work_id" json:"workId"`
	VersionID    string    `db:"version_id" json:"versionId"`
	Goal         string    `db:"goal" json:"goal"`
	Number       *int      `db:"issue_number" json:"number,omitempty"`
	Revision     int64     `db:"revision" json:"revision"`
	WorkRevision int64     `db:"work_revision" json:"workRevision"`
	Fingerprint  string    `db:"target_fingerprint" json:"-"`
	Digest       string    `db:"version_digest" json:"digest"`
	ApprovalID   *string   `db:"approval_id" json:"approvalId,omitempty"`
	Status       string    `db:"status" json:"status"`
	UpdatedAt    time.Time `db:"updated_at" json:"updatedAt"`
}
type taskInput struct {
	MinimumVerificationKind *string `json:"minimumVerificationKind"`

	ExpectedSnapshot json.RawMessage `json:"expectedSnapshot"`
	Limit            *int            `json:"limit"`
	Cursor           string          `json:"cursor"`
	Status           string          `json:"status"`
	TaskID           string          `json:"taskId"`
	WorkID           string          `json:"workId"`
	VersionID        string          `json:"versionId"`
	Goal             string          `json:"goal"`
	Number           *int            `json:"number"`
	Revision         int64           `json:"revision"`
	Action           string          `json:"action"`
}

func taskTools() []mcp.Tool {
	fixed := strSchema("固定版本 ID")
	return []mcp.Tool{
		{Name: "yaji_start_task", Scope: auth.ScopePublish, Description: "为自己的固定版登记任务，不执行写入作品的动作。publish 仅发版，share 发版并公开，repair 发版后凭验证证据关联并解决问题。", InputSchema: objSchema(map[string]any{
			"minimumVerificationKind": map[string]any{"type": "string", "enum": []string{"file_check", "isolated_run", "real_environment"}, "description": "仅 repair 可选的最低验证种类。默认 file_check，须检查实际行为时选择 isolated_run 或 real_environment。"},
			"workId":                  strSchema("作品 ID"), "versionId": fixed, "goal": map[string]any{"type": "string", "enum": []string{"publish", "share", "repair"}}, "number": map[string]any{"type": "integer", "minimum": 1, "description": "仅 repair 必填，作品内 Issue 编号"}, "idempotency_key": idemProp(),
		}, "workId", "versionId", "goal", "idempotency_key")},
		{Name: "yaji_get_task", Scope: auth.ScopeRead, ReadOnly: true, Description: "按 taskId 查本人任务当前事实、下一步和记录。省略 taskId 分页查本人任务摘要，默认返回未完成任务。", InputSchema: objSchema(map[string]any{
			"taskId": strSchema("指定任务 ID 时不能同时传列表参数"),
			"workId": strSchema("列表可按作品 ID 筛选"),
			"status": map[string]any{"type": "string", "enum": []string{"active", "waiting", "completed", "cancelled"}},
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 20},
			"cursor": strSchema("同一筛选条件下上一页的 nextCursor"),
		})},
		{Name: "yaji_advance_task", Scope: auth.ScopePublish, Description: "按最新 revision 执行一个已委托步骤。公开、发版、关闭 Issue 需明确授权。cancel 只停止任务，不撤销已执行操作或审批。", InputSchema: objSchema(map[string]any{
			"expectedSnapshot": snapshotSchema(), "taskId": strSchema("任务 ID"), "revision": map[string]any{"type": "integer", "minimum": 1}, "action": map[string]any{"type": "string", "enum": []string{"publish", "share", "resolve", "finish", "cancel"}}, "idempotency_key": idemProp(),
		}, "taskId", "revision", "action", "idempotency_key")},
	}
}

func (t *agentTask) minimumKind() string {
	if t.MinimumVerificationKind == nil {
		return "file_check"
	}
	return *t.MinimumVerificationKind
}

func (s *Server) taskTarget(r *http.Request, a *auth.Actor, t *agentTask) (*model.Work, *model.WorkVersion, error) {
	w, v, err := s.readCreation(r.Context(), a, t.WorkID, t.VersionID)
	if err != nil {
		return nil, nil, err
	}
	if w.OwnerID != a.ID() || w.ID != t.WorkID {
		return nil, nil, s.notFound()
	}
	if t.Number != nil {
		issue, err := s.resolveIssue(r, w.ID, strconv.Itoa(*t.Number))
		if err != nil || !s.issueDecision(r, w, issue, policy.ActionReadIssue).Allowed {
			return nil, nil, s.notFound()
		}
		t.issue = issue
	}
	return w, v, nil
}

// A draft can change metadata without changing its file digest. Check both
// the reviewed version and the public pointers before the next side effect.
func (t *agentTask) fingerprint(w *model.Work, v *model.WorkVersion) string {
	data := mustJSON([]any{w.DefaultVersionID, w.LatestVersionID, v.Semver, v.Notes, v.Status, v.Prerelease, v.ManifestSHA256, v.PreviewEntry, v.License, v.Copyright, v.SourceURL, v.SourcePath, v.SourceProvider, v.SourceAuthor, v.SourceCommit, v.SourcePrivate, v.SourceRef, v.SourceRetrievedAt})
	// Editing, reopening or relinking the reported problem invalidates this repair.
	if i := t.issue; i != nil {
		data = mustJSON([]any{data, i.ID, i.VerificationRevision, i.State, i.FixedVersionID, i.VersionContextID, i.Visibility, i.HiddenAt})
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Derive steps from authoritative records. An independent approval may have
// changed the work while no client was attached.
func (s *Server) nextTaskStep(r *http.Request, t *agentTask, w *model.Work, v *model.WorkVersion) (string, error) {
	if t.Status == "completed" || t.Status == "cancelled" {
		return "none", nil
	}
	if !access.WriteWork(access.FromActor(s.actor(r)), w, workstate.ActionEditWork).Allowed || t.Digest != v.Digest {
		return "blocked", nil
	}
	if t.Number != nil && t.issue == nil {
		issue, err := s.resolveIssue(r, w.ID, strconv.Itoa(*t.Number))
		if err != nil {
			return "", err
		}
		t.issue = issue
	}
	if t.Fingerprint != t.fingerprint(w, v) {
		return "changed", nil
	}
	if t.ApprovalID != nil {
		var status string
		err := s.Store.QueryRow(r.Context(), `select case when status='pending' and expires_at<=now() then 'expired' else status end from approvals where id=$1 and requester_id=$2 and target_id=$3 and action='work.publish'`, *t.ApprovalID, t.ActorID, t.WorkID).Scan(&status)
		if err != nil {
			return "", err
		}
		if status == "consumed" && access.ExposeVersion(w, v) {
			return "finish", nil
		}
		if status != "pending" || !s.manualApprovalsEnabled() || w.Revision != t.WorkRevision {
			return "blocked", nil
		}
		return "wait_approval", nil
	}
	if w.Revision != t.WorkRevision {
		return "changed", nil
	}
	if v.Status == workstate.VersionReady {
		return "publish", nil
	}
	if v.Status != workstate.VersionPublished {
		return "blocked", nil
	}
	if t.Goal == "share" && !access.ExposeVersion(w, v) {
		if access.PubliclyVisible(w) {
			return "blocked", nil
		}
		return "share", nil
	}
	if t.Goal == "repair" {
		issue := t.issue
		if issue.State == "closed" && ptrValue(issue.FixedVersionID) != v.ID {
			return "blocked", nil
		}
		if err := s.issueService().CheckFixedVersion(r.Context(), issue.ID, v.ID, true); err != nil {
			if issues.AsError(err) != nil {
				return "blocked", nil
			}
			return "", err
		}
		proof, err := s.issueService().LatestVerification(r.Context(), issue.ID, v.ID, t.ActorID)
		if err != nil {
			return "", err
		}
		t.proof = proof
		if !proof.MeetsMinimum(t.minimumKind()) {
			return "verify", nil
		}
		if issue.State == "closed" {
			return "finish", nil
		}
		return "resolve", nil
	}
	return "finish", nil
}

func (t *agentTask) target(action string) actionTarget {
	target := actionTarget{WorkID: t.WorkID, VersionID: t.VersionID, Action: action}
	if action == "resolve" {
		target.Number = t.Number
	}
	return target
}

func (s *Server) projectTask(r *http.Request, a *auth.Actor, t *agentTask, history bool) (map[string]any, error) {
	w, v, err := s.taskTarget(r, a, t)
	if err != nil {
		return nil, err
	}
	next, err := s.nextTaskStep(r, t, w, v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err = json.Unmarshal(mustJSON(t), &out); err != nil {
		return nil, err
	}
	out["nextAction"] = next
	out["title"] = w.Title
	out["versionStatus"] = v.Status
	out["semver"] = v.Semver
	out["visibility"] = w.Visibility
	out["publiclyVisible"] = access.ExposeVersion(w, v)
	out["defaultVersionId"] = w.DefaultVersionID
	if t.Goal == "repair" {
		out["minimumVerificationKind"] = t.minimumKind()
		if history && t.proof != nil {
			out["authorVerification"] = t.proof
		}
	}
	if history {
		switch next {
		case "publish", "share", "resolve":
			preview, err := s.previewAction(r, t.target(next))
			if err != nil {
				return nil, err
			}
			out["preview"] = preview
		case "wait_approval":
			out["outcome"] = domainOutcome("pending_approval", map[string]any{"workId": t.WorkID, "approvalId": t.ApprovalID})
		}
		steps, err := db.All[struct {
			Action      string `db:"action" json:"action"`
			OperationID string `db:"operation_id" json:"operationId"`
			Revision    int64  `db:"revision" json:"revision"`
		}](r.Context(), s.Store, `select action,operation_id,revision from agent_steps where task_id=$1 order by revision`, t.ID)
		if err != nil {
			return nil, err
		}
		out["steps"] = steps
	}
	return out, nil
}

// listTasks keeps the cursor on the last visible item. A task whose target
// is no longer readable must neither leak its ID nor hide older tasks.
func (s *Server) listTasks(r *http.Request, a *auth.Actor, in taskInput) (map[string]any, error) {
	limit := 20
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 1 || limit > 100 {
		return nil, s.invalid("limit 必须为 1–100 的整数")
	}
	statuses := []string{"active", "waiting"}
	switch in.Status {
	case "":
	case "active", "waiting", "completed", "cancelled":
		statuses = []string{in.Status}
	default:
		return nil, s.invalid("status 只能为 active、waiting、completed 或 cancelled")
	}
	before, beforeID, err := decodeCursor(in.Cursor, "u")
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, limit)
	var last *agentTask
	for {
		rows, err := db.All[agentTask](r.Context(), s.Store, `select * from agent_tasks
			where actor_id=$1 and status=any($2) and ($3::text='' or work_id=$3)
			and ($4::timestamptz is null or (updated_at,id)<($4,$5))
			order by updated_at desc,id desc limit $6`, a.ID(), statuses, in.WorkID, before, beforeID, limit+1)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			o, err := s.projectTask(r, a, &rows[i], false)
			if err != nil {
				var ae *httpx.APIError
				if errors.As(err, &ae) && ae.HTTPStatus == 404 {
					continue
				}
				return nil, err
			}
			if len(items) == limit {
				return map[string]any{"items": items, "nextCursor": updatedCursor(last.UpdatedAt, last.ID)}, nil
			}
			items = append(items, o)
			last = &rows[i]
		}
		if len(rows) <= limit {
			return map[string]any{"items": items}, nil
		}
		before, beforeID = &rows[limit].UpdatedAt, rows[limit].ID
	}
}

func (s *Server) runTask(r *http.Request, a *auth.Actor, name string, raw json.RawMessage) (map[string]any, error) {
	var in taskInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, s.invalid("任务参数无效")
	}
	ctx := r.Context()
	if name == "yaji_get_task" {
		if in.TaskID == "" {
			return s.listTasks(r, a, in)
		}
		if in.Limit != nil || in.Cursor != "" || in.Status != "" || in.WorkID != "" {
			return nil, s.invalid("taskId 不能与列表参数一起使用")
		}
		task, err := db.One[agentTask](ctx, s.Store, `select * from agent_tasks where actor_id=$1 and id=$2`, a.ID(), in.TaskID)
		if errors.Is(err, db.ErrNotFound) {
			return nil, s.notFound()
		}
		if err != nil {
			return nil, err
		}
		return s.projectTask(r, a, task, true)
	}
	var out map[string]any
	err := s.Store.InTransaction(ctx, func(ctx context.Context) error {
		r := r.WithContext(ctx)
		start := name == "yaji_start_task"
		var task *agentTask
		if start {
			if (in.Goal != "publish" && in.Goal != "share" && in.Goal != "repair") || (in.Goal == "repair") != (in.Number != nil) || (in.Number != nil && *in.Number < 1) {
				return s.invalid("任务目标或 Issue 编号无效")
			}
			if in.MinimumVerificationKind != nil && (in.Goal != "repair" || !issues.ValidVerificationKind(*in.MinimumVerificationKind)) {
				return s.invalid("minimumVerificationKind 仅适用于 repair，可选 file_check、isolated_run 或 real_environment")
			}
			task = &agentTask{MinimumVerificationKind: in.MinimumVerificationKind, ID: ids.New("task"), ActorID: a.ID(), WorkID: in.WorkID, VersionID: in.VersionID, Goal: in.Goal, Number: in.Number, Status: "active"}
		} else {
			var err error
			task, err = db.One[agentTask](ctx, s.Store, `select * from agent_tasks where actor_id=$1 and id=$2 for update`, a.ID(), in.TaskID)
			if errors.Is(err, db.ErrNotFound) {
				return s.notFound()
			}
			if err != nil {
				return err
			}
			if task.Revision != in.Revision || task.Status == "completed" || task.Status == "cancelled" {
				return s.conflict("conflict", "任务已变化，请重新查询")
			}
		}
		if err := s.lockActionTarget(ctx, a.ID(), actionTarget{WorkID: task.WorkID, VersionID: task.VersionID, Number: task.Number}); err != nil {
			return err
		}
		if in.ExpectedSnapshot != nil {
			if start || (in.Action != "publish" && in.Action != "share" && in.Action != "resolve") {
				return s.invalid("仅发版、公开或关联修复并关闭可提交预览快照")
			}
			if err := s.checkActionSnapshot(r, task.target(in.Action), in.ExpectedSnapshot); err != nil {
				return err
			}
		}
		w, v, err := s.taskTarget(r, a, task)
		if err != nil {
			return err
		}
		action := in.Action
		if start {
			if !access.WriteWork(access.FromActor(a), w, workstate.ActionEditWork).Allowed || (v.Status != workstate.VersionReady && v.Status != workstate.VersionPublished) {
				return s.invalid("目标版本不可办理")
			}
			action = "start"
			task.Revision = 1
			task.WorkRevision = w.Revision
			task.Digest = v.Digest
			_, err = s.Store.Exec(ctx, `insert into agent_tasks(id,actor_id,work_id,version_id,goal,issue_number,revision,work_revision,version_digest,target_fingerprint,status,minimum_verification_kind)
                values($1,$2,$3,$4,$5,$6,1,$7,$8,$9,'active',$10)`, task.ID, a.ID(), w.ID, v.ID, task.Goal, task.Number, w.Revision, v.Digest, task.fingerprint(w, v), task.MinimumVerificationKind)
		} else {
			next, e := s.nextTaskStep(r, task, w, v)
			if e != nil {
				return e
			}
			if action != "cancel" && action != next {
				return s.conflict("conflict", "请核对最新 nextAction 和用户委托")
			}
			switch action {
			case "cancel":
				task.Status = "cancelled"
			case "finish":
				task.Status = "completed"
			case "publish", "share", "resolve":
				tool := "yaji_publish_version"
				args := map[string]any{"workId": w.ID, "versionId": v.ID}
				if action == "share" {
					tool = "yaji_set_work_visibility"
					args = map[string]any{"workId": w.ID, "visibility": "public"}
				}
				if action == "resolve" {
					tool = "yaji_manage_issue"
					args = map[string]any{"workId": w.ID, "number": *task.Number, "action": "resolve", "fixedVersionId": v.ID}
				}
				status, body, terr := s.dispatchTool(r, a, tool, mustJSON(args))
				if terr != nil {
					return terr
				}
				if status >= 400 {
					return toolErrorFromResponse(status, body)
				}
				if id := mapString(body, "approvalId"); id != "" {
					task.ApprovalID = &id
					task.Status = "waiting"
				}
			default:
				return s.invalid("当前步骤需要外部确认、验证或重新委托")
			}
			task.Revision++
			current, version, errRead := s.taskTarget(r, a, task)
			if errRead != nil {
				return errRead
			}
			_, err = s.Store.Exec(ctx, `update agent_tasks set status=$2,revision=$3,approval_id=$4,work_revision=$5,target_fingerprint=$6,updated_at=now() where id=$1`, task.ID, task.Status, task.Revision, task.ApprovalID, current.Revision, task.fingerprint(current, version))
		}
		if err != nil {
			return err
		}
		_, err = s.Store.Exec(ctx, `insert into agent_steps(task_id,revision,operation_id,action) values($1,$2,$3,$4)`, task.ID, task.Revision, httpx.OperationID(ctx), action)
		if err != nil {
			return err
		}
		s.audit(r, "task."+action, "work", w.ID, "success", "", map[string]any{"taskId": task.ID, "revision": task.Revision, "snapshotChecked": in.ExpectedSnapshot != nil})
		fresh, err := db.One[agentTask](ctx, s.Store, `select * from agent_tasks where id=$1`, task.ID)
		if err != nil {
			return err
		}
		out, err = s.projectTask(r, a, fresh, true)
		return err
	})
	return out, err
}

func (s *Server) dispatchTask(r *http.Request, a *auth.Actor, name string, raw json.RawMessage) (int, map[string]any, *mcp.ToolError) {
	out, err := s.runTask(r, a, name, raw)
	if err == nil {
		return 200, out, nil
	}
	var ae *httpx.APIError
	var te *mcp.ToolError
	if errors.As(err, &ae) {
		te := toolErr(ae.Code, ae.Message, []string{"重新查询任务与目标版本，核对用户授权"})
		for k, v := range ae.Details {
			te.Details[k] = v
		}
		return ae.HTTPStatus, nil, te
	}
	if errors.As(err, &te) {
		return 400, nil, te
	}
	s.logger.Error("任务状态读写失败", "error", err)
	return 500, nil, toolErr("internal", "无法确认任务状态", []string{"按原键重试或查询任务"})
}
