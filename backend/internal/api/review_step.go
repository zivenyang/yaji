package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"yaji/internal/access"
	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/platform"
	"yaji/internal/policy"
	"yaji/internal/storage"
	"yaji/internal/workstate"
)

var keyPattern = regexp.MustCompile("^m4-[a-f0-9]{64}$")

func validBusinessKey(k string) bool { return keyPattern.MatchString(k) }

type reviewedStep struct {
	Route       string    `db:"route"`
	User        string    `db:"user_id"`
	Identity    string    `db:"identity_id"`
	Subject     string    `db:"subject_hash"`
	First       string    `db:"first_hash"`
	Binding     string    `db:"binding_hash"`
	Args        string    `db:"args_hash"`
	State       string    `db:"state"`
	Constraints []byte    `db:"constraints"`
	Receipt     []byte    `db:"receipt"`
	WorkHash    *string   `db:"work_hash"`
	Updated     time.Time `db:"updated_at"`
}

func (s *Server) step(ctx context.Context, route, key string) (*reviewedStep, error) {
	return db.One[reviewedStep](ctx, s.Store, `select route,user_id,identity_id,subject_hash,first_hash,binding_hash,args_hash,state,constraints,receipt,work_hash,updated_at from reviewed_steps where route=$1 and business_key=$2`, route, key)
}
func (s *Server) reviewParent(ctx context.Context, g *auth.WriteGrant, executing bool) (*model.Work, error) {
	c := g.Constraints
	t := obj(c, "target")
	first := platform.First(c)
	decision := str(c, "decision_id")
	row, e := s.step(ctx, g.Writer.Route, platform.BusinessKey(decision, str(first, "operation")))
	if e != nil {
		return nil, e
	}
	parent, e := platform.ParseDoc(row.Constraints)
	receipt, err := platform.ParseDoc(row.Receipt)
	if e != nil || err != nil || row.State != "committed" || row.Route != g.Writer.Route || row.Subject != platform.Hash(g.Claims["sub"]) || row.First != platform.Hash(first) || parent["decision_id"] != decision || platform.Hash(parent["snapshot"]) != platform.Hash(c["snapshot"]) || receipt["operationId"] != t["operation_id"] {
		return nil, platform.Denied
	}
	if executing && (row.Identity != g.Identity || row.Binding != g.BindingHash() || row.User != g.Actor.ID()) {
		return nil, platform.Denied
	}
	var active bool
	if e = s.Store.QueryRow(ctx, `select exists(select from user_identities i join users u on u.id=i.user_id join operations o on o.actor_id=u.id where i.id=$1 and i.enabled and i.retired_at is null and u.status='active' and i.user_id=$2 and o.id=$3 and o.status='succeeded')`, row.Identity, row.User, t["operation_id"]).Scan(&active); e != nil || !active {
		return nil, platform.Denied
	}
	w, e := s.getWork(ctx, str(t, "work_id"))
	if e != nil || w.OwnerID != row.User || workstate.EffectiveState(access.WorkState(w)) != workstate.StatePrivateActive || w.ArchivedAt != nil || w.TakenDownAt != nil {
		return nil, platform.Denied
	}
	if g.Op() == "draft.version" {
		if receipt["work_id"] != w.ID || row.WorkHash == nil || *row.WorkHash != platform.Hash(w) || platform.Hash(draftWork(w)) != t["intent"] {
			return nil, platform.Denied
		}
		e = s.Store.QueryRow(ctx, `select not exists(select from work_versions where work_id=$1) and not exists(select from approvals where target_id=$1)`, w.ID).Scan(&active)
	} else {
		if receipt["task_id"] != t["task_id"] || platform.Int(receipt, "revision") != 1 {
			return nil, platform.Denied
		}
		e = s.Store.QueryRow(ctx, `select exists(select from agent_tasks t join agent_steps s on t.id=s.task_id and s.revision=t.revision where t.id=$1 and t.actor_id=$2 and t.work_id=$3 and t.version_id=$4 and t.revision=1 and t.goal=$5 and s.action='start' and s.operation_id=$6)`, t["task_id"], row.User, w.ID, t["version_id"], platform.Operations[g.Op()].Family, t["operation_id"]).Scan(&active)
	}
	if e != nil {
		return nil, e
	}
	if !active {
		return nil, platform.Denied
	}
	return w, nil
}
func (s *Server) reviewResult(ctx context.Context, g *auth.WriteGrant, key, operationID string) (doc, error) {
	if g.Actor == nil {
		return nil, platform.Denied
	}
	out := doc{"member_id": g.Actor.ID(), "state": "unknown"}
	row, e := s.step(ctx, g.Writer.Route, key)
	if errors.Is(e, db.ErrNotFound) && operationID == "" {
		// Preserve the M4 denial for a key owned solely by another route.
		// Never fetch that route's subject, decision or receipt.
		var other bool
		if err := s.Store.QueryRow(ctx, `select exists(select from reviewed_steps where business_key=$1 and route<>$2)`, key, g.Writer.Route).Scan(&other); err != nil {
			return nil, err
		}
		if other {
			return nil, platform.Denied
		}
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	if row.Route != g.Writer.Route || row.User != g.Actor.ID() || row.Identity != g.Identity || row.First != platform.Hash(platform.First(g.Constraints)) || row.Subject != platform.Hash(g.Claims["sub"]) {
		return nil, platform.Denied
	}
	c, e := platform.ParseDoc(row.Constraints)
	if e != nil || !platform.ValidConstraints(c) || key != c["idempotency_key"] {
		return nil, platform.Denied
	}
	out["state"] = row.State
	if row.State != "committed" {
		if operationID != "" {
			return nil, platform.Denied
		}
		if row.State == "pending" && time.Since(row.Updated) > 10*time.Second {
			out["state"] = "unknown"
		}
		if c["operation"] != "draft.create" {
			probe := *g
			probe.Constraints = c
			if obj(c, "target")["operation_id"] != nil {
				// A fresh result context authenticates the current member. It cannot
				// inherit or execute the old authorization.
				if _, e = s.reviewParent(ctx, &probe, false); e != nil {
					return nil, e
				}
			} else if _, e = s.reviewBasis(ctx, &probe); e != nil {
				return nil, e
			}
		}
		return out, nil
	}
	receipt, e := platform.ParseDoc(row.Receipt)
	if e != nil {
		return nil, e
	}
	if operationID != "" && receipt["operationId"] != operationID {
		return nil, platform.Denied
	}
	t := obj(c, "target")
	wid := str(t, "work_id")
	vid := str(t, "version_id")
	if wid == "" {
		wid = str(receipt, "work_id")
	}
	if vid == "" {
		vid = str(receipt, "version_id")
	}
	w, e := s.getWork(ctx, wid)
	if e != nil || !canReadWork(g.Actor, w) || w.TakenDownAt != nil {
		return nil, platform.Denied
	}
	var v *model.WorkVersion
	if vid != "" {
		v, e = s.getVersionInWork(ctx, wid, vid)
		if e != nil || !canReadVersion(g.Actor, w, v) || (v.Status != "ready" && v.Status != "published") {
			return nil, platform.Denied
		}
	}
	op := str(c, "operation")
	var visible bool
	switch op {
	case "community.issue", "community.comment":
		r := reviewRequest(ctx, g)
		issue, e := s.resolveIssue(r, wid, str(receipt, "issue_id"))
		if e != nil || issue.Visibility != t["visibility"] || issue.Deleted() || issue.Hidden() || ptrValue(issue.VersionContextID) != vid || !s.issueDecision(r, w, issue, policy.ActionReadIssue).Allowed {
			return nil, platform.Denied
		}
		visible = true
		if op == "community.comment" {
			e = s.Store.QueryRow(ctx, `select exists(select from issue_comments where id=$1 and issue_id=$2 and deleted_at is null)`, receipt["comment_id"], issue.ID).Scan(&visible)
			if e != nil {
				return nil, e
			}
		}
	case "community.topic", "community.reply":
		if !access.ExposeVersion(w, v) {
			return nil, platform.Denied
		}
		e = s.Store.QueryRow(ctx, `select exists(select from work_topics t where id=$1 and work_id=$2 and card_version_id=$3 and hidden_at is null and ($4::text is null or exists(select from work_topic_replies where topic_id=t.id and id=$4 and deleted_at is null)))`, receipt["topic_id"], wid, vid, receipt["reply_id"]).Scan(&visible)
	default:
		visible = w.OwnerID == g.Actor.ID() && access.WriteWork(access.FromActor(g.Actor), w, workstate.ActionEditWork).Allowed
		if visible && receipt["task_id"] != nil {
			e = s.Store.QueryRow(ctx, `select exists(select from agent_tasks where id=$1 and actor_id=$2 and work_id=$3 and version_id=$4)`, receipt["task_id"], w.OwnerID, wid, vid).Scan(&visible)
		}
	}
	if e != nil {
		return nil, e
	}
	if !visible {
		return nil, platform.Denied
	}
	out["receipt"] = receipt
	return out, nil
}
func validText(s string, min, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= min && n <= max && strings.TrimSpace(s) == s
}
func validDraftFile(args doc) bool {
	files, _ := args["files"].([]any)
	if len(files) != 1 {
		return false
	}
	f, _ := files[0].(doc)
	path := str(f, "path")
	content, ok := f["content"].(string)
	if !platform.Exact(f, "path content encoding") || !ok || len(content) > 128<<10 || f["encoding"] != "utf8" || !strings.HasSuffix(strings.ToLower(path), ".md") || strings.HasPrefix(path, ".") || strings.ContainsAny(path, "/\\") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return false
	}
	lic := obj(args, "license")
	return args["semver"] == "v1.0.0" && args["publish"] == false && platform.Exact(obj(args, "creation"), "") && (platform.Exact(lic, "kind") && lic["kind"] == "all-rights-reserved" || platform.Exact(lic, "kind id") && lic["kind"] == "spdx" && lic["id"] == "MIT")
}
func (s *Server) ReviewCheck(ctx context.Context, g *auth.WriteGrant) error {
	_, e := s.checkedBasis(ctx, g, nil)
	return e
}
func (s *Server) checkedBasis(ctx context.Context, g *auth.WriteGrant, args doc) (doc, error) {
	b, e := s.reviewBasis(ctx, g)
	if e != nil {
		return nil, e
	}
	c := g.Constraints
	snap := obj(c, "snapshot")
	t := obj(c, "target")
	op := g.Op()
	o := platform.Operations[op]
	if platform.Hash(b) != snap["basis"] || snap["expectedSnapshot"] != b["expectedSnapshot"] || len(mustJSON(doc{"basis": b, "member_id": g.Actor.ID()})) >= 16384 {
		return nil, platform.Denied
	}
	if args == nil {
		return b, nil
	}
	payload := maps.Clone(args)
	delete(payload, "idempotency_key")
	switch o.Family {
	case "draft":
		if op == "draft.create" {
			if !validText(str(args, "title"), 1, 80) || args["kind"] != "doc" || args["allowFork"] != false || platform.Hash(payload) != t["intent"] {
				return nil, platform.Denied
			}
			return b, nil
		}
		if !validDraftFile(args) || args["workId"] != t["work_id"] {
			return nil, platform.Denied
		}
		w, e := s.getWork(ctx, str(t, "work_id"))
		if e != nil {
			return nil, e
		}
		delete(payload, "workId")
		payload = doc{"work": draftWork(w), "version": payload}
	case "community":
		if !validText(str(args, "body"), 1, 4000) {
			return nil, platform.Denied
		}
		switch op {
		case "community.issue":
			if !validText(str(args, "title"), 2, 120) || args["workId"] != t["work_id"] || args["versionContextId"] != t["version_id"] || args["visibility"] != t["visibility"] {
				return nil, platform.Denied
			}
		case "community.comment":
			if args["issueId"] != t["issue_id"] {
				return nil, platform.Denied
			}
		case "community.topic":
			card := obj(args, "workCard")
			if !platform.Exact(card, "workId versionId") || args["workId"] != t["work_id"] || card["workId"] != t["work_id"] || card["versionId"] != t["version_id"] {
				return nil, platform.Denied
			}
		case "community.reply":
			if args["topicId"] != t["topic_id"] {
				return nil, platform.Denied
			}
		}
	default:
		if o.Revision {
			if args["taskId"] != t["task_id"] || platform.Int(args, "revision") != platform.Int(c, "revision") || args["action"] != o.Action || args["expectedSnapshot"] != snap["expectedSnapshot"] {
				return nil, platform.Denied
			}
		} else if args["workId"] != t["work_id"] || args["versionId"] != t["version_id"] || args["goal"] != o.Family {
			return nil, platform.Denied
		}
		if o.Action == o.Family {
			payload = doc{"workId": t["work_id"], "versionId": t["version_id"], "goal": o.Family, "action": o.Action, "expectedSnapshot": snap["expectedSnapshot"]}
			if o.Revision && t["operation_id"] == nil {
				payload["taskId"] = t["task_id"]
				payload["revision"] = c["revision"]
			}
		}
	}
	if platform.Hash(payload) != snap["payload"] {
		return nil, platform.Denied
	}
	return b, nil
}
func (s *Server) projectReceipt(ctx context.Context, g *auth.WriteGrant, args, basis, result doc) (doc, any, any, error) {
	body := obj(result, "object")
	t := obj(g.Constraints, "target")
	op := g.Op()
	o := platform.Operations[op]
	r := doc{"operationId": result["operationId"]}
	var workHash, impact any
	fail := func() (doc, any, any, error) { return nil, nil, nil, platform.Denied }
	var valid bool
	if e := s.Store.QueryRow(ctx, `select exists(select from operations where id=$1 and actor_id=$2 and status='succeeded' and action=$3)`, r["operationId"], g.Actor.ID(), "mcp:"+o.Tool).Scan(&valid); e != nil || !valid {
		return fail()
	}
	switch op {
	case "draft.create":
		w, e := s.getWork(ctx, str(body, "id"))
		if e != nil || w.OwnerID != g.Actor.ID() || workstate.EffectiveState(access.WorkState(w)) != workstate.StatePrivateActive || platform.Hash(draftWork(w)) != t["intent"] || w.Revision != 1 {
			return fail()
		}
		r["work_id"] = w.ID
		workHash = platform.Hash(w)
	case "draft.version":
		v, e := s.getVersionInWork(ctx, str(t, "work_id"), str(obj(body, "version"), "id"))
		if e != nil || len(v.Files) != 1 || v.Status != "ready" || v.PublishedAt != nil || v.Semver != "1.0.0" {
			return fail()
		}
		f := args["files"].([]any)[0].(doc)
		digest, _ := artifacts.Digest(v.Files)
		var license doc
		if json.Unmarshal(v.License, &license) != nil || license["kind"] != obj(args, "license")["kind"] || license["id"] != obj(args, "license")["id"] || v.Files[0].Path != f["path"] || v.Files[0].SHA256 != "sha256:"+storage.SHA256Hex([]byte(str(f, "content"))) || v.Digest != digest {
			return fail()
		}
		if e = s.Store.QueryRow(ctx, `select visibility='private' and not ever_public and (select count(*) from work_versions where work_id=$1)=1 and not exists(select from approvals where target_id=$1) from works where id=$1`, v.WorkID).Scan(&valid); e != nil || !valid {
			return fail()
		}
		r["work_id"] = v.WorkID
		r["version_id"] = v.ID
		r["digest"] = digest
	case "community.issue":
		issue := obj(body, "issue")
		r["issue_id"] = issue["id"]
		r["number"] = issue["number"]
	case "community.comment":
		r["comment_id"] = obj(body, "comment")["id"]
		r["issue_id"] = t["issue_id"]
	case "community.topic":
		r["topic_id"] = obj(body, "topic")["id"]
	case "community.reply":
		r["reply_id"] = obj(body, "reply")["id"]
		r["topic_id"] = t["topic_id"]
	default:
		revision := platform.Int(g.Constraints, "revision") + 1
		action := "start"
		if o.Revision {
			action = o.Action
			if body["taskId"] != t["task_id"] {
				return fail()
			}
		}
		r["task_id"] = body["taskId"]
		r["revision"] = revision
		if e := s.Store.QueryRow(ctx, `select exists(select from agent_steps s join agent_tasks t on s.task_id=t.id where s.task_id=$1 and s.revision=$2 and s.operation_id=$3 and s.action=$4 and t.goal=$5 and t.actor_id=$6 and t.work_id=$7 and t.version_id=$8 and t.revision=s.revision)`, r["task_id"], revision, r["operationId"], action, o.Family, g.Actor.ID(), t["work_id"], t["version_id"]).Scan(&valid); e != nil || !valid {
			return fail()
		}
		if o.Revision {
			status := "active"
			switch action {
			case "cancel":
				status = "cancelled"
			case "finish":
				status = "completed"
			case "share", "publish":
				if basis["approvalRequired"] == true {
					status = "waiting"
					r["approval_id"] = body["approvalId"]
					a, e := db.One[model.Approval](ctx, s.Store, `select * from approvals where id=$1 and status='pending' and target_id=$2 and requester_id=$3`, r["approval_id"], t["work_id"], g.Actor.ID())
					if e != nil || body["visibility"] != "private" {
						return fail()
					}
					impact = platform.Hash([]any{a.RequesterID, a.TargetID, a.Payload, basis["affectedIssues"]})
				} else {
					after := obj(basis, "ifApplied")
					if body["visibility"] != after["visibility"] || body["versionStatus"] != "published" || body["publiclyVisible"] != (o.Family == "share") {
						return fail()
					}
					w, e := s.getWork(ctx, str(t, "work_id"))
					if e != nil || ptrValue(w.DefaultVersionID) != after["defaultVersionId"] || w.IssuesVisibility != after["issuesVisibility"] {
						return fail()
					}
				}
			}
			if body["status"] != status {
				return fail()
			}
			r["status"] = status
		}
	}
	if o.Family == "community" {
		// Confirm the persisted content, parent and actor before projecting a receipt.
		var q string
		var values []any
		switch op {
		case "community.issue":
			q = `select exists(select from issues where id=$1 and work_id=$2 and version_context_id=$3 and author_id=$4 and title=$5 and body=$6 and visibility=$7 and number=$8)`
			values = []any{r["issue_id"], t["work_id"], t["version_id"], g.Actor.ID(), args["title"], args["body"], args["visibility"], r["number"]}
		case "community.comment":
			q = `select exists(select from issue_comments where id=$1 and issue_id=$2 and author_id=$3 and body=$4)`
			values = []any{r["comment_id"], r["issue_id"], g.Actor.ID(), args["body"]}
		case "community.topic":
			q = `select exists(select from work_topics where id=$1 and work_id=$2 and card_work_id=$2 and card_version_id=$3 and author_id=$4 and body=$5)`
			values = []any{r["topic_id"], t["work_id"], t["version_id"], g.Actor.ID(), args["body"]}
		case "community.reply":
			q = `select exists(select from work_topic_replies where id=$1 and topic_id=$2 and author_id=$3 and body=$4)`
			values = []any{r["reply_id"], r["topic_id"], g.Actor.ID(), args["body"]}
		}
		if e := s.Store.QueryRow(ctx, q, values...).Scan(&valid); e != nil || !valid {
			return fail()
		}
	}
	for k := range r {
		if strings.HasSuffix(k, "_id") && !platform.ValidID(k, str(r, k)) {
			return fail()
		}
	}
	return r, workHash, impact, nil
}
