package api

import (
	"context"
	"net/http"
	"sort"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

// Lock the whole work set before inspecting the pinned source rows.
func (s *Server) lockReuseTarget(ctx context.Context, actor *auth.Actor, ref *creation.Reuse, target string) error {
	// Work-level advisory locks are acquired before row locks by version state
	// transitions. Lock the complete reuse set in the same stable order so a
	// withdrawal cannot hold a source work while waiting on a version that this
	// upload already locked.
	workIDs, err := db.All[reuseWorkID](ctx, s.Store, `select distinct work_id as id from (
		select work_id from work_versions where id=$1 or id=$2
		union
		select dep.work_id from work_versions method
		join lateral jsonb_array_elements(method.relations) link on true
		join work_versions dep on dep.id=link->>'versionId'
		where method.id=$2 and link->>'kind'='depends_on' and (link->>'optional') is distinct from 'true'
		union select $3::text
	) pinned order by id`, ref.VersionID, ref.MethodVersionID, target)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(workIDs))
	for _, row := range workIDs {
		ids = append(ids, row.ID)
	}
	sort.Strings(ids)
	for _, workID := range ids {
		if err := lockWorkTx(ctx, s.Store, workID); err != nil {
			return err
		}
	}

	current, err := db.One[model.Work](ctx, s.Store, `select * from works where id=$1 for update`, target)
	if err == db.ErrNotFound {
		return s.notFound()
	}
	if err != nil {
		return err
	}
	decision := access.WriteWork(access.FromActor(actor), current, workstate.ActionCreateVersion)
	if !decision.Allowed {
		status := decision.HTTPStatus
		if decision.ErrorCode == workstate.CodeWorkTakenDown && s.Cfg.TakedownPublicStatus == "404" {
			status = http.StatusNotFound
		}
		return httpx.Err(status, decision.ErrorCode, decision.Message)
	}
	_, err = s.Store.Exec(ctx, `with pins(id) as (
            values ($1::text), ($2::text)
            union
            select link->>'versionId' from work_versions method,
                lateral jsonb_array_elements(method.relations) link
            where method.id=$2 and link->>'kind'='depends_on' and (link->>'optional') is distinct from 'true'
        )
        select v.id from pins p join work_versions v on v.id=p.id
        join works w on w.id=v.work_id join users u on u.id=w.owner_id
        order by w.id,v.id for share of w,v,u`, ref.VersionID, ref.MethodVersionID)
	return err
}

type reuseWorkID struct {
	ID string `db:"id"`
}

// Uploaded and Git versions use the same transaction-bound checks. Immutable
// relations fix the set of required dependencies while we acquire the locks.
func (s *Server) applyCreationTx(ctx context.Context, actor *auth.Actor, d creation.Declaration, version *model.WorkVersion) error {
	if ref := d.Reuse; ref != nil {
		if err := s.lockReuseTarget(ctx, actor, ref, version.WorkID); err != nil {
			return err
		}
		// Use the same rules as preview, after any concurrent changes that
		// acquired a lock before us. Never persist the raw reference itself.
		credits, err := s.reuseCredits(ctx, ref)
		if err != nil {
			return err
		}
		d.Relations = append(credits, d.Relations...)
	}
	version.Relations = d.Relations
	version.Profile = d.Profile
	return nil
}
