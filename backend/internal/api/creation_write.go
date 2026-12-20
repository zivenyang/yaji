package api

import (
	"context"
	"net/http"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

// Lock works in ID order even for cross-reuse (A uses B while B uses A).
// The destination needs the stronger lock first when it is also a source:
// Git pointer updates and pending-kind resolution will write that row again.
func (s *Server) lockReuseTarget(ctx context.Context, actor *auth.Actor, ref *creation.Reuse, target string) error {
	lockSources := func(before bool) error {
		_, err := s.Store.Exec(ctx, `with pins(id) as (
            values ($1::text), ($2::text)
            union
            select link->>'versionId' from work_versions method,
                lateral jsonb_array_elements(method.relations) link
            where method.id=$2 and link->>'kind'='depends_on' and (link->>'optional') is distinct from 'true'
        )
        select v.id from pins p join work_versions v on v.id=p.id
        join works w on w.id=v.work_id join users u on u.id=w.owner_id
        where (w.id < $3) = $4
        order by w.id,v.id for share of w,v,u`, ref.VersionID, ref.MethodVersionID, target, before)
		return err
	}
	if err := lockSources(true); err != nil {
		return err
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
	return lockSources(false)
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
