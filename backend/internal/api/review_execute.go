package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/platform"
	"yaji/internal/registry"

	"yaji/internal/versionpipe"
)

type stagedDraftKey struct{}

func (s *Server) stageDraft(ctx context.Context, g *auth.WriteGrant, args doc) ([]string, error) {
	w, e := s.getWork(ctx, str(obj(g.Constraints, "target"), "work_id"))
	if e != nil {
		return nil, e
	}
	file := args["files"].([]any)[0].(doc)
	var license legaldoc.License
	if json.Unmarshal(mustJSON(args["license"]), &license) != nil {
		return nil, platform.Denied
	}
	prep, e := versionpipe.Prepare(versionpipe.Input{Files: []versionpipe.File{{Path: str(file, "path"), Data: []byte(str(file, "content"))}}, Work: versionpipe.WorkContext{OwnerUsername: g.Actor.User.Username, Slug: ptrValue(w.Slug), Kind: w.Kind, DocSubtype: w.DocSubtype, KindSource: w.KindSource, KindConfidence: w.KindConfidence}, Semver: "1.0.0", License: &license})
	if e != nil || len(prep.Files) != 1 {
		return nil, platform.Denied
	}
	blobs := registry.NewBlobs(s.Blob, s.Store)
	keys := []string{}
	for _, entry := range []struct {
		data     []byte
		ct       string
		manifest bool
	}{{prep.Tarball, dist.ContentType, false}, {prep.ManifestJSON, "application/json", true}, {prep.Files[0].Data, prep.Files[0].ContentType, false}} {
		key, e := blobs.Stage(ctx, entry.data, entry.ct, entry.manifest)
		if e != nil {
			return nil, e
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func (s *Server) lockReview(ctx context.Context, g *auth.WriteGrant) error {
	if _, e := s.Store.Exec(ctx, `set local lock_timeout='150ms'`); e != nil {
		return e
	}
	if e := s.Auth.WriteMember(ctx, g, true, false); e != nil {
		return e
	}
	t := obj(g.Constraints, "target")
	wid := str(t, "work_id")
	if wid == "" {
		return nil
	}
	if t["task_id"] != nil {
		if _, e := s.Store.Exec(ctx, `select id from agent_tasks where id=$1 for update`, t["task_id"]); e != nil {
			return e
		}
	}
	if e := lockWorkTx(ctx, s.Store, wid); e != nil {
		return e
	}
	for _, query := range []string{
		`select id from works where id=$1 for update`,
		`select id from work_versions where work_id=$1 order by id for update`,
		`select id from approvals where target_id=$1 order by id for update`,
	} {
		if _, e := s.Store.Exec(ctx, query, wid); e != nil {
			return e
		}
	}
	if t["issue_id"] != nil {
		if _, e := s.Store.Exec(ctx, `select id from issues where id=$1 for update`, t["issue_id"]); e != nil {
			return e
		}
	}
	if t["topic_id"] != nil {
		if _, e := s.Store.Exec(ctx, `select id from work_topics where id=$1 for update`, t["topic_id"]); e != nil {
			return e
		}
	}
	return nil
}

var errReviewPending = errors.New("processing")
var errReviewConflict = errors.New("idempotency_conflict")
var errReviewUnknown = errors.New("outcome_unknown")

// Reserve once, never take over a lease after an ambiguous commit. The separate
// pending row is visible to result probes even during object preparation.
func (s *Server) runReview(ctx context.Context, g *auth.WriteGrant, args doc) (doc, error) {
	key := str(g.Constraints, "idempotency_key")
	argHash := platform.Hash(args)
	if key != args["idempotency_key"] {
		return nil, platform.Denied
	}
	row, e := s.step(ctx, g.Writer.Route, key)
	if e == nil {
		if row.Route != g.Writer.Route || row.Identity != g.Identity || row.Binding != g.BindingHash() || row.Args != argHash || platform.Hash(json.RawMessage(row.Constraints)) != platform.Hash(g.Constraints) {
			return nil, errReviewConflict
		}
		switch row.State {
		case "committed":
			var out doc
			e = s.Store.WithReadOnlySnapshot(ctx, func(ctx context.Context) error {
				if e := s.Auth.WriteMember(ctx, g, false, false); e != nil {
					return e
				}
				var err error
				out, err = s.reviewResult(ctx, g, key, "")
				return err
			})
			return out, e
		case "pending":
			if time.Since(row.Updated) > 10*time.Second {
				return nil, errReviewUnknown
			}
			return nil, errReviewPending
		}
	} else if !errors.Is(e, db.ErrNotFound) {
		return nil, e
	}
	if _, e = s.checkedBasis(ctx, g, args); e != nil {
		return nil, e
	}
	tag, e := s.Store.Exec(ctx, `insert into reviewed_steps(business_key,route,user_id,identity_id,subject_hash,first_hash,binding_hash,constraints,args_hash,state)
 values($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending') on conflict(route,business_key) do update set state='pending',updated_at=clock_timestamp()
 where reviewed_steps.state='failed' and reviewed_steps.binding_hash=$7 and reviewed_steps.args_hash=$9 and reviewed_steps.constraints=$8 and reviewed_steps.identity_id=$4 and reviewed_steps.route=$2`, key, g.Writer.Route, g.Actor.ID(), g.Identity, platform.Hash(g.Claims["sub"]), platform.Hash(platform.First(g.Constraints)), g.BindingHash(), g.Constraints, argHash)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() == 0 {
		return nil, errReviewPending
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		// A conditional update serializes with a late COMMIT. It can never change
		// a committed receipt, even if the commit acknowledgement was lost.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_, _ = s.Store.Exec(cleanup, `update reviewed_steps set state='failed',updated_at=clock_timestamp() where business_key=$1 and route=$2 and state='pending'`, key, g.Writer.Route)
	}()
	if g.Op() == "draft.version" {
		keys, e := s.stageDraft(ctx, g, args)
		if e != nil {
			return nil, e
		}
		ctx = context.WithValue(ctx, stagedDraftKey{}, keys)
	}
	if e = s.Auth.RecheckWrite(ctx, g); e != nil {
		return nil, e
	}
	final, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var out doc
	e = s.Store.InTransaction(final, func(ctx context.Context) error {
		if e := s.lockReview(ctx, g); e != nil {
			return e
		}
		var pending bool
		if e := s.Store.QueryRow(ctx, `select state='pending' from reviewed_steps where business_key=$1 and route=$2 for update`, key, g.Writer.Route).Scan(&pending); e != nil || !pending {
			return errReviewUnknown
		}
		basis, err := s.checkedBasis(ctx, g, args)
		if err != nil {
			return err
		}
		op := platform.Operations[g.Op()]
		actual := maps.Clone(args)
		delete(actual, "idempotency_key")
		r := reviewRequest(context.WithValue(ctx, agentToolContextKey{}, true), g)
		status, result, te := s.executeTool(r, g.Actor, op.Tool, mustJSON(actual))
		if te != nil || status < 200 || status >= 300 {
			if status >= 500 {
				return platform.Unavailable
			}
			return platform.Denied
		}
		receipt, workHash, impact, err := s.projectReceipt(ctx, g, args, basis, result)
		if err != nil {
			return err
		}
		out = doc{"member_id": g.Actor.ID(), "state": "committed", "receipt": receipt}
		if _, err = s.Store.Exec(ctx, `insert into idempotency_keys(principal,route,key,request_hash,status_code,content_type,response_body,operation_id,created_at)
 values($1,$2,$3,$4,200,'application/json',$5,$6,now())`, "user:"+g.Actor.ID(), "reviewed:"+g.Writer.Route+":"+g.Op(), key, argHash, string(mustJSON(out)), receipt["operationId"]); err != nil {
			return err
		}
		if _, err = s.Store.Exec(ctx, `update reviewed_steps set state='committed',operation_id=$2,receipt=$3,work_hash=$4,approval_id=$5,impact_hash=$6,updated_at=clock_timestamp() where business_key=$1 and route=$7`, key, receipt["operationId"], receipt, workHash, receipt["approval_id"], impact, g.Writer.Route); err != nil {
			return err
		}
		return s.Auth.WriteMember(ctx, g, true, false)
	})
	if e != nil {
		return nil, e
	}
	committed = true
	return out, nil
}
