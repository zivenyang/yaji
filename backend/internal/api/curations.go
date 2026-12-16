package api

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/notifications"
	"yaji/internal/policy"
)

type curationRow struct {
	CuratorID string  `db:"curator_id"`
	WorkID    string  `db:"work_id"`
	VersionID string  `db:"version_id"`
	Source    *string `db:"source_version_id"`
	Note      string  `db:"note"`
}

func (c curationRow) resolve(refs map[string]*catalogRow) (curationView, bool) {
	work := refs[c.VersionID]
	if work == nil || work.WorkID != c.WorkID || work.Owner == c.CuratorID {
		return curationView{}, false
	}
	result := curationView{Work: work.entry(""), AuthorID: work.Owner, Note: c.Note}
	if c.Source == nil {
		return result, true
	}
	source := refs[*c.Source]
	if source != nil && source.Owner == c.CuratorID {
		for _, link := range work.Relations {
			if link.VersionID == source.ID && creation.IsCredit(link.Kind) {
				ref := source.entry("")
				result.Source = &ref
				return result, true
			}
		}
	}
	return curationView{}, false
}

type curationRequest struct {
	Enabled *bool   `json:"enabled"`
	Source  *string `json:"sourceVersionId"`
	Note    string  `json:"note"`
}

func (s *Server) handleCuration(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	write := r.Method == http.MethodPut
	scope := auth.ScopeRead
	if write {
		scope = auth.ScopeSocial
	}
	actor, err := s.requireScope(r, scope)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var in curationRequest
	version := r.PathValue("versionId")
	if write {
		if err = httpx.DecodeJSON(r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		in.Note = strings.TrimSpace(in.Note)
		if in.Enabled == nil || utf8.RuneCountInString(in.Note) > 120 || strings.ContainsRune(in.Note, 0) {
			httpx.WriteError(w, r, s.invalid("请提供 enabled，推荐语最多 120 字"))
			return
		}
	}
	var result map[string]any
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		if write {
			if _, err := s.Store.Exec(ctx, `select id from users where id=$1 for no key update`, actor.ID()); err != nil {
				return err
			}
			// Removal must still work after the source or the selected work disappears.
			if !*in.Enabled {
				_, err := s.Store.Exec(ctx, `delete from creator_curations where curator_id=$1 and version_id=$2`, actor.ID(), version)
				result = map[string]any{"versionId": version, "enabled": false}
				return err
			}
		}
		var err error
		result, err = s.curation(ctx, actor.ID(), version, in)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if write {
		s.audit(r, "exhibition.curate", "version", version, "success", "", map[string]any{"enabled": *in.Enabled})
	}
	httpx.WriteJSON(w, 200, result)
}

func (s *Server) curation(ctx context.Context, user, version string, in curationRequest) (map[string]any, error) {
	rows, err := s.publicRows(ctx, `,v.relations`, `and v.id=$1 and u.status='active' and w.archived_at is null`, version)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, s.notFound()
	}
	work := rows[0]
	if work.Owner == user {
		return nil, s.invalid("自己的作品请设为代表作")
	}
	var ids []string
	for _, link := range work.Relations {
		if creation.IsCredit(link.Kind) {
			ids = append(ids, link.VersionID)
		}
	}
	sources, err := s.publicRows(ctx, "", `and v.id=any($1) and w.owner_id=$2 and u.status='active' and w.archived_at is null order by w.title,v.id`, ids, user)
	if err != nil {
		return nil, err
	}
	refs := map[string]*catalogRow{version: &work}
	options := []galleryEntry{}
	for i := range sources {
		refs[sources[i].ID] = &sources[i]
		options = append(options, sources[i].entry(""))
	}
	if in.Enabled == nil {
		entries, err := db.All[curationRow](ctx, s.Store, `select curator_id,work_id,version_id,source_version_id,note from creator_curations where curator_id=$1 and work_id=$2`, user, work.WorkID)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"sources": options}
		if len(entries) > 0 {
			if value, ok := entries[0].resolve(refs); ok {
				out["item"] = value
			} else {
				out["replaces"] = true
			}
		}
		return out, nil
	}
	entry := curationRow{user, work.WorkID, version, in.Source, in.Note}
	if _, valid := entry.resolve(refs); !valid {
		return nil, s.invalid("请选择当前作品实际引用的本人公开版本")
	}
	tag, err := s.Store.Exec(ctx, `insert into creator_curations(curator_id,work_id,version_id,source_version_id,note)
        select $1,$2,$3,$4,$5 where (select count(*) from creator_curations where curator_id=$1 and work_id<>$2)<24
        on conflict(curator_id,work_id) do update set version_id=excluded.version_id,source_version_id=excluded.source_version_id,note=excluded.note`, user, work.WorkID, version, in.Source, in.Note)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, s.invalid("作品展最多推荐 24 件作品，请先撤下一件")
	}
	if in.Source != nil {
		// One notification per original author and work, even if the note is
		// edited or the selection is removed and published again.
		err = notifications.Enqueue(ctx, s.Store, notifications.Event{UserID: work.Owner, WorkID: &work.WorkID, ActorID: &user, Type: notifications.TypeCreatorFeatured,
			Payload: map[string]any{"versionId": version, "sourceVersionId": *in.Source}, DedupeKey: "featured:" + user + ":" + work.WorkID})
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"workId": work.WorkID, "versionId": version, "enabled": true}, nil
}
