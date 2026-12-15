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
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// A task records an intent, not a grant. Every step needs the current author,
// scope, expected revision, and a new decision from the underlying action.
type agentTask struct {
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
	TaskID    string `json:"taskId"`
	WorkID    string `json:"workId"`
	VersionID string `json:"versionId"`
	Goal      string `json:"goal"`
	Number    *int   `json:"number"`
	Revision  int64  `json:"revision"`
	Action    string `json:"action"`
}

func taskTools() []mcp.Tool {
	fixed := strSchema("固定版本 ID")
	return []mcp.Tool{
		{Name: "yaji_start_task", Scope: auth.ScopePublish, Description: "为自己的固定版登记任务，不执行写入作品的动作。publish 仅发版，share 发版并公开，repair 发版后凭验证证据关联并解决问题。", InputSchema: objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": fixed, "goal": map[string]any{"type": "string", "enum": []string{"publish", "share", "repair"}}, "number": map[string]any{"type": "integer", "minimum": 1, "description": "仅 repair 必填，作品内 Issue 编号"}, "idempotency_key": idemProp(),
		}, "workId", "versionId", "goal", "idempotency_key")},
		{Name: "yaji_get_task", Scope: auth.ScopeRead, ReadOnly: true, Description: "查询本人任务的当前事实、下一步和操作记录，无 taskId 列出最近的未完成任务。", InputSchema: objSchema(map[string]any{"taskId": strSchema("可选任务 ID")})},
		{Name: "yaji_advance_task", Scope: auth.ScopePublish, Description: "按最新 revision 执行一个已委托步骤。公开、发版、关闭 Issue 需明确授权。cancel 只停止任务，不撤销已执行操作或审批。", InputSchema: objSchema(map[string]any{
			"taskId": strSchema("任务 ID"), "revision": map[string]any{"type": "integer", "minimum": 1}, "action": map[string]any{"type": "string", "enum": []string{"publish", "share", "resolve", "finish", "cancel"}}, "idempotency_key": idemProp(),
		}, "taskId", "revision", "action", "idempotency_key")},
	}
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
	}
	return w, v, nil
}

// A draft can change metadata without changing its file digest. Check both
// the reviewed version and the public pointers before the next side effect.
func taskFingerprint(w *model.Work, v *model.WorkVersion) string {
	data := mustJSON([]any{w.DefaultVersionID, w.LatestVersionID, v.Semver, v.Notes, v.Status, v.Prerelease, v.ManifestSHA256, v.PreviewEntry, v.License, v.Copyright, v.SourceURL, v.SourcePath, v.SourceProvider, v.SourceAuthor, v.SourceCommit, v.SourcePrivate, v.SourceRef, v.SourceRetrievedAt})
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
	if t.Fingerprint != taskFingerprint(w, v) {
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
		if status != "pending" || w.Revision != t.WorkRevision {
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
		issue, err := s.resolveIssue(r, w.ID, strconv.Itoa(*t.Number))
		if err != nil {
			return "", err
		}
		if issue.State == "closed" {
			if ptrValue(issue.FixedVersionID) == v.ID {
				return "finish", nil
			}
			return "blocked", nil
		}
		var passed bool
		err = s.Store.QueryRow(r.Context(), `select coalesce((select outcome='passed' from version_evidence where version_id=$1 and recorded_by=$2 order by recorded_at desc,id desc limit 1),false)`, v.ID, t.ActorID).Scan(&passed)
		if err != nil {
			return "", err
		}
		if !passed {
			return "verify", nil
		}
		return "resolve", nil
	}
	return "finish", nil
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
	if history {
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

func (s *Server) runTask(r *http.Request, a *auth.Actor, name string, raw json.RawMessage) (map[string]any, error) {
	var in taskInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, s.invalid("任务参数无效")
	}
	ctx := r.Context()
	if name == "yaji_get_task" && in.TaskID == "" {
		rows, err := db.All[agentTask](ctx, s.Store, `select * from agent_tasks where actor_id=$1 and status in ('active','waiting') order by updated_at desc,id limit 20`, a.ID())
		if err != nil {
			return nil, err
		}
		items := []map[string]any{}
		for i := range rows {
			o, err := s.projectTask(r, a, &rows[i], false)
			if err != nil {
				var ae *httpx.APIError
				if errors.As(err, &ae) && ae.HTTPStatus == 404 {
					continue
				}
				return nil, err
			}
			items = append(items, o)
		}
		return map[string]any{"items": items}, nil
	}
	if name == "yaji_get_task" {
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
			task = &agentTask{ID: ids.New("task"), ActorID: a.ID(), WorkID: in.WorkID, VersionID: in.VersionID, Goal: in.Goal, Number: in.Number, Status: "active"}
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
		if err := lockWorkTx(ctx, s.Store, task.WorkID); err != nil {
			return err
		}
		var locked string
		if err := s.Store.QueryRow(ctx, `select w.id from works w join work_versions v on v.work_id=w.id where w.id=$1 and w.owner_id=$2 and v.id=$3 for update of w,v`, task.WorkID, a.ID(), task.VersionID).Scan(&locked); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return s.notFound()
			}
			return err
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
			_, err = s.Store.Exec(ctx, `insert into agent_tasks(id,actor_id,work_id,version_id,goal,issue_number,revision,work_revision,version_digest,target_fingerprint,status) values($1,$2,$3,$4,$5,$6,1,$7,$8,$9,'active')`, task.ID, a.ID(), w.ID, v.ID, task.Goal, task.Number, w.Revision, v.Digest, taskFingerprint(w, v))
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
			_, err = s.Store.Exec(ctx, `update agent_tasks set status=$2,revision=$3,approval_id=$4,work_revision=$5,target_fingerprint=$6,updated_at=now() where id=$1`, task.ID, task.Status, task.Revision, task.ApprovalID, current.Revision, taskFingerprint(current, version))
		}
		if err != nil {
			return err
		}
		_, err = s.Store.Exec(ctx, `insert into agent_steps(task_id,revision,operation_id,action) values($1,$2,$3,$4)`, task.ID, task.Revision, httpx.OperationID(ctx), action)
		if err != nil {
			return err
		}
		s.audit(r, "task."+action, "work", w.ID, "success", "", map[string]any{"taskId": task.ID, "revision": task.Revision})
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
		return ae.HTTPStatus, nil, toolErr(ae.Code, ae.Message, []string{"重新查询任务与目标版本，核对用户授权"})
	}
	if errors.As(err, &te) {
		return 400, nil, te
	}
	s.logger.Error("任务状态读写失败", "error", err)
	return 500, nil, toolErr("internal", "无法确认任务状态", []string{"按原键重试或查询任务"})
}
