package api

import (
	"context"
	"net/http"
	"slices"

	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

type curationView struct {
	Work     galleryEntry  `json:"work"`
	AuthorID string        `json:"authorId"`
	Source   *galleryEntry `json:"source,omitempty"`
	Note     string        `json:"note"`
}

type creatorConnection struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Reason string       `json:"reason"`
	Work   galleryEntry `json:"work"`
}

type creatorExhibition struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	presentation
	Curations   []curationView      `json:"curations"`
	Inspired    int                 `json:"inspired"`
	Connections []creatorConnection `json:"connections"`
	Milestones  []string            `json:"milestones,omitempty"`
	Unavailable []string            `json:"unavailable,omitempty"`
}

func (s *Server) handleGetExhibition(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	user, err := s.getActiveUser(r.Context(), r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	result, err := s.exhibition(r.Context(), user.ID, actor != nil && actor.ID() == user.ID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	result.UserID, result.Name = user.ID, user.DisplayName
	httpx.WriteJSON(w, http.StatusOK, result)
}

// Compute the public graph from the currently visible fixed versions only. No
// private social edges, historical snapshots or visitor identities are used.
func (s *Server) exhibition(ctx context.Context, user string, self bool) (creatorExhibition, error) {
	data := creatorExhibition{Curations: []curationView{}, Connections: []creatorConnection{}}
	profile, err := s.presentation(ctx, user)
	if err != nil {
		return data, err
	}
	data.presentation = profile
	published, err := s.publicRows(ctx, `,v.relations`, `and u.status='active' and w.archived_at is null and w.owner_id=$1 order by v.published_at desc,v.id`, user)
	if err != nil {
		return data, err
	}
	ownIDs := make([]string, 0, len(published))
	refs := map[string]*catalogRow{}
	var targets []string
	for i := range published {
		row := &published[i]
		ownIDs = append(ownIDs, row.ID)
		refs[row.ID] = row
		for _, link := range row.Relations {
			if creation.IsCredit(link.Kind) {
				targets = append(targets, link.VersionID)
			}
		}
	}
	// Load both the curator's endorsements and those received from original
	// authors. Received endorsements only contribute to the private milestone.
	selections, err := db.All[curationRow](ctx, s.Store, `select curator_id,work_id,version_id,source_version_id,note
        from creator_curations where curator_id=$1 or (source_version_id is not null and version_id=any($2))
        order by created_at desc,version_id`, user, ownIDs)
	if err != nil {
		return data, err
	}
	for _, c := range selections {
		targets = append(targets, c.VersionID)
		if c.Source != nil {
			targets = append(targets, *c.Source)
		}
	}
	others, err := s.publicRows(ctx, `,v.relations`, `and u.status='active' and w.archived_at is null and w.owner_id<>$1 and
        (v.id=any($2::text[]) or v.id in (select linked.id from unnest($3::text[]) as original(id)
        join work_versions linked on linked.status='published' and linked.relations @> jsonb_build_array(jsonb_build_object('versionId',original.id))))
        order by v.published_at desc,v.id`, user, targets, ownIDs)
	if err != nil {
		return data, err
	}
	connected := map[string]bool{}
	connect := func(row *catalogRow, reason string) {
		if row == nil || row.Owner == user || connected[row.Owner] || len(data.Connections) >= 4 {
			return
		}
		data.Connections = append(data.Connections, creatorConnection{row.Owner, row.Author, reason, row.entry("")})
		connected[row.Owner] = true
	}
	works, creators := map[string]bool{}, map[string]bool{}
	for i := range others {
		row := &others[i]
		refs[row.ID] = row
		for _, link := range row.Relations {
			if source := refs[link.VersionID]; source != nil && source.Owner == user && creation.IsCredit(link.Kind) {
				works[row.WorkID] = true
				creators[row.Owner] = true
				connect(row, "result")
				break
			}
		}
	}
	data.Inspired = len(works)
	for _, row := range published {
		for _, link := range row.Relations {
			if creation.IsCredit(link.Kind) {
				connect(refs[link.VersionID], "source")
			}
		}
	}
	featured := false
	for _, c := range selections {
		view, ok := c.resolve(refs)
		if c.CuratorID != user {
			if ok && view.AuthorID == user && view.Source != nil {
				featured = true
			}
			continue
		}
		if !ok {
			if self {
				data.Unavailable = append(data.Unavailable, c.VersionID)
			}
			continue
		}
		data.Curations = append(data.Curations, view)
		connect(refs[c.VersionID], "selection")
	}
	var thanks int
	if self || slices.Contains(profile.Displayed, "thanked") || slices.Contains(profile.Displayed, "thanks_100") {
		if err := s.Store.QueryRow(ctx, `select count(*) from version_thanks where version_id=any($1) and user_id<>$2`, ownIDs, user).Scan(&thanks); err != nil {
			return data, err
		}
	}
	earned := earnedMilestones(len(published) > 0, thanks, len(creators), featured)
	data.Displayed = []string{}
	for _, id := range earned {
		if slices.Contains(profile.Displayed, id) {
			data.Displayed = append(data.Displayed, id)
		}
	}
	if self {
		data.Milestones = earned
	}
	return data, nil
}

func earnedMilestones(published bool, thanks, creators int, featured bool) []string {
	var ids []string
	for _, m := range []struct {
		id     string
		earned bool
	}{
		{"published", published}, {"thanked", thanks > 0}, {"inspired", creators > 0}, {"featured", featured}, {"creators_10", creators >= 10}, {"thanks_100", thanks >= 100},
	} {
		if m.earned {
			ids = append(ids, m.id)
		}
	}
	return ids
}
