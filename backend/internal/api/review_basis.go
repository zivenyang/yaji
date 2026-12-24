package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/platform"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

func reviewRequest(ctx context.Context, g *auth.WriteGrant) *http.Request {
	r, _ := http.NewRequestWithContext(context.WithValue(ctx, actorCtxKey{}, g.Actor), "POST", "/mcp", nil)
	return r
}
func draftWork(w *model.Work) doc {
	return doc{"title": w.Title, "kind": ptrValue(w.Kind), "allowFork": w.AllowFork}
}
func (s *Server) reviewBasis(ctx context.Context, g *auth.WriteGrant) (doc, error) {
	c := g.Constraints
	t := obj(c, "target")
	op := g.Op()
	o := platform.Operations[op]
	if o.Family == "draft" {
		if op == "draft.version" {
			if _, e := s.reviewParent(ctx, g, true); e != nil {
				return nil, e
			}
		}
		return doc{"visibility": "private", "intent": t["intent"]}, nil
	}
	if g.Actor == nil {
		return nil, platform.Denied
	}
	w, e := s.getWork(ctx, str(t, "work_id"))
	if e != nil || !canReadWork(g.Actor, w) || w.ArchivedAt != nil || w.TakenDownAt != nil {
		return nil, platform.Denied
	}
	v, e := s.getVersionInWork(ctx, w.ID, str(t, "version_id"))
	if e != nil || !canReadVersion(g.Actor, w, v) {
		return nil, platform.Denied
	}
	r := reviewRequest(ctx, g)
	if o.Family == "community" {
		if v.Status != "ready" && v.Status != "published" {
			return nil, platform.Denied
		}
		return s.communityBasis(r, g, w, v)
	}
	if w.OwnerID != g.Actor.ID() || !access.WriteWork(access.FromActor(g.Actor), w, workstate.ActionEditWork).Allowed {
		return nil, platform.Denied
	}
	if id := str(t, "task_id"); id != "" {
		task, e := db.One[agentTask](ctx, s.Store, `select * from agent_tasks where id=$1 and actor_id=$2`, id, g.Actor.ID())
		if e != nil || task.Goal != o.Family || task.WorkID != w.ID || task.VersionID != v.ID || task.Digest != v.Digest || task.Revision != platform.Int(c, "revision") || task.Status == "completed" || task.Status == "cancelled" {
			return nil, platform.Denied
		}
		next, e := s.nextTaskStep(r, task, w, v)
		if e != nil {
			return nil, e
		}
		if o.Action == "finish" || o.Action == "cancel" {
			if o.Action == "finish" && (next != "finish" || v.Status != "published" || o.Family == "publish" && workstate.EffectiveState(access.WorkState(w)) != workstate.StatePrivateActive || o.Family == "share" && !access.ExposeVersion(w, v)) {
				return nil, platform.Denied
			}
			basis := doc{"task_id": task.ID, "work_id": w.ID, "version_id": v.ID, "work_revision": w.Revision, "version_digest": v.Digest, "goal": task.Goal, "status": task.Status, "nextAction": next, "revision": task.Revision}
			if task.ApprovalID != nil {
				var status string
				if e = s.Store.QueryRow(ctx, `select case when status='pending' and expires_at<=clock_timestamp() then 'expired' else status end from approvals where id=$1 and requester_id=$2 and target_id=$3 and action='work.publish'`, *task.ApprovalID, g.Actor.ID(), w.ID).Scan(&status); e != nil || o.Action == "finish" && status != "consumed" {
					return nil, platform.Denied
				}
				basis["approval_id"] = *task.ApprovalID
				basis["approval_status"] = status
			}
			return basis, nil
		}
		if next != o.Action || task.Status != "active" {
			return nil, platform.Denied
		}
		if t["operation_id"] != nil {
			if _, e = s.reviewParent(ctx, g, true); e != nil {
				return nil, e
			}
		}
	}
	p, e := s.previewAction(r, actionTarget{Action: o.Family, WorkID: w.ID, VersionID: v.ID})
	if e != nil || !p.Allowed || p.IfApplied == nil || workstate.EffectiveState(access.WorkState(w)) != workstate.StatePrivateActive || len(p.Current.PublicVersionIDs) != 0 || len(p.Blockers)+len(p.MissingScopes) != 0 {
		return nil, platform.Denied
	}
	state := func(x actionState) doc {
		return doc{"visibility": x.Visibility, "versionStatus": x.VersionStatus, "issuesVisibility": x.IssuesVisibility, "publicVersionIds": x.PublicVersionIDs, "defaultVersionId": ptrValue(x.DefaultVersionID)}
	}
	basis := doc{"work_id": w.ID, "version_id": v.ID, "work_revision": w.Revision, "version_digest": v.Digest, "action": o.Family, "extent": p.Extent, "approvalRequired": p.ApprovalRequired, "effect": p.Effect, "replacesApprovalId": p.ReplacesApprovalID, "current": state(p.Current), "ifApplied": state(*p.IfApplied), "expectedSnapshot": p.Snapshot}
	if t["task_id"] != nil && t["operation_id"] == nil {
		basis["taskId"] = t["task_id"]
		basis["revision"] = c["revision"]
	}
	if o.Family == "publish" {
		if v.Status != "ready" || p.Effect != "immediate" || p.ApprovalRequired || p.IfApplied.PubliclyVisible || len(p.IfApplied.PublicVersionIDs) != 0 {
			return nil, platform.Denied
		}
	} else {
		if !w.IssuesEnabled && p.IfApplied.IssuesVisibility == "public" {
			return nil, platform.Denied
		}
		if ptrValue(p.IfApplied.DefaultVersionID) != v.ID || v.Status != "published" || len(p.IfApplied.PublicVersionIDs) != 1 || p.IfApplied.PublicVersionIDs[0] != v.ID || p.ApprovalRequired != (p.Effect == "pending_approval") {
			return nil, platform.Denied
		}
		var unexpected bool
		if e = s.Store.QueryRow(ctx, `select exists(select from approvals where target_id=$1 and action='work.publish' and status='pending' and id<>$2)`, w.ID, p.ReplacesApprovalID).Scan(&unexpected); e != nil || unexpected {
			return nil, platform.Denied
		}
		list, e := affectedIssues(ctx, s.Store, w, p.IfApplied.IssuesVisibility)
		if e != nil {
			return nil, e
		}
		basis["affectedIssues"] = list
	}
	return basis, nil
}

// Include all replies, even moderation changes which don't touch the parent.
// Hash in PostgreSQL so the preview never needs to load a whole thread.
const issueRevisionSQL = `encode(sha256(convert_to((to_jsonb(i)||jsonb_build_object('comments',
 (select jsonb_agg(to_jsonb(c) order by c.id) from issue_comments c where c.issue_id=i.id)))::text,'UTF8')),'hex')`

func discussionRevision(w *model.Work, revision string) string {
	return platform.Hash([]any{w.ID, w.Revision, w.Visibility, w.IssuesEnabled, w.IssuesVisibility, revision})
}
func affectedIssues(ctx context.Context, q db.Queryer, w *model.Work, after string) ([]doc, error) {
	rows, e := q.Query(ctx, `select i.id,i.number,i.title,i.visibility,`+issueRevisionSQL+` from issues i where work_id=$1 and hidden_at is null and deleted_at is null order by number limit 130`, w.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := []doc{}
	last := 0
	for rows.Next() {
		var id, title, vis, revision string
		var n int
		if e = rows.Scan(&id, &n, &title, &vis, &revision); e != nil {
			return nil, e
		}
		if n <= last || len(list) >= 128 {
			return nil, platform.Denied
		}
		last = n
		list = append(list, doc{"issue_id": id, "number": n, "title": title, "visibility": vis, "publicAfter": after == "public" && vis == "public" && w.IssuesEnabled, "thread_revision": discussionRevision(w, revision)})
	}
	return list, rows.Err()
}
func (s *Server) communityBasis(r *http.Request, g *auth.WriteGrant, w *model.Work, v *model.WorkVersion) (doc, error) {
	t := obj(g.Constraints, "target")
	vis := str(t, "visibility")
	ctx := r.Context()
	var revision string
	switch g.Op() {
	case "community.issue", "community.comment":
		if vis == "public" && (!access.PubliclyVisible(w) || w.IssuesVisibility != "public") {
			return nil, platform.Denied
		}
		issue := &issues.Issue{WorkID: w.ID, Visibility: vis}
		action := policy.ActionWriteIssue
		if id := str(t, "issue_id"); id != "" {
			var e error
			issue, e = s.resolveIssue(r, w.ID, id)
			if e != nil || issue.Hidden() || issue.Deleted() || issue.Locked || issue.Visibility != vis || ptrValue(issue.VersionContextID) != v.ID {
				return nil, platform.Denied
			}
			action = policy.ActionWriteComment
			if e = s.Store.QueryRow(ctx, `select `+issueRevisionSQL+` from issues i where i.id=$1`, id).Scan(&revision); e != nil {
				return nil, e
			}
		}
		if !s.issueDecision(r, w, issue, action).Allowed {
			return nil, platform.Denied
		}
	case "community.topic", "community.reply":
		if !access.ExposeVersion(w, v) || !s.topicDecision(r, w, nil, policy.ActionWriteTopic).Allowed {
			return nil, platform.Denied
		}
		if id := str(t, "topic_id"); id != "" {
			if e := s.Store.QueryRow(ctx, `select encode(sha256(convert_to((to_jsonb(t)||jsonb_build_object('replies',(select jsonb_agg(to_jsonb(c) order by c.id) from work_topic_replies c where c.topic_id=t.id)))::text,'UTF8')),'hex') from work_topics t where id=$1 and work_id=$2 and card_work_id=$2 and card_version_id=$3 and hidden_at is null`, id, w.ID, v.ID).Scan(&revision); e != nil {
				return nil, e
			}
		}
	default:
		return nil, platform.Denied
	}
	basis := platform.Only(t, "work_id version_id issue_id topic_id visibility")
	basis["version_digest"] = v.Digest
	basis["thread_revision"] = discussionRevision(w, revision)
	return basis, nil
}

// Approval consumption already holds the work and approval locks. The signed
// impact lives next to the immutable receipt, outside the editable payload.
func checkReviewedApproval(ctx context.Context, tx pgx.Tx, a *model.Approval, w *model.Work) error {
	var expected string
	e := tx.QueryRow(ctx, `select coalesce((select impact_hash from reviewed_steps where approval_id=$1),'')`, a.ID).Scan(&expected)
	if e != nil || expected == "" {
		return e
	}
	var requester bool
	if err := tx.QueryRow(ctx, `select status='active' from users where id=$1 for share`, a.RequesterID).Scan(&requester); err != nil || !requester {
		return platform.Denied
	}
	list, e := affectedIssues(ctx, tx, w, "public")
	if e != nil || platform.Hash([]any{a.RequesterID, a.TargetID, a.Payload, list}) != expected {
		return &approvalStaleError{Code: "stale", Message: "公开范围或相关问题已改变，请重新确认", DecisionReason: "superseded"}
	}
	return nil
}
