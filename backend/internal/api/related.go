package api

import (
	"context"
	"slices"

	"yaji/internal/creation"
)

// Related works are public links. Both ends must still be visible even when
// the caller owns the work. Declared links retain their exact version IDs.
func (s *Server) relatedGallery(ctx context.Context, versionID string) (map[string]any, error) {
	anchors, err := s.catalog(ctx, `and v.id=$1 and w.archived_at is null and u.status='active'`, versionID)
	if err != nil {
		return nil, err
	}
	if len(anchors) == 0 {
		return nil, s.notFound()
	}
	current := anchors[0]
	const limit = 4
	items := make([]galleryEntry, 0, limit)
	seen := map[string]bool{current.WorkID: true}
	appendWork := func(row *catalogRow, reason string) {
		if seen[row.WorkID] || len(items) == limit {
			return
		}
		items = append(items, row.entry(reason))
		seen[row.WorkID] = true
	}
	// Include published outcomes and actual sources, never a plain runtime
	// dependency. Select these before filling from the current catalogue.
	sources := []string{}
	for _, link := range current.Relations {
		if creation.IsCredit(link.Kind) {
			sources = append(sources, link.VersionID)
		}
	}
	linked, err := s.catalog(ctx, `and w.id<>$1 and w.archived_at is null and u.status='active' and (
        v.id=any($2::text[]) or (v.relations @> jsonb_build_array(jsonb_build_object('versionId',$3::text))
        and exists (select 1 from jsonb_array_elements(v.relations) rel where rel->>'versionId'=$3
                   and rel->>'kind' in ('created_with','showcase_of','derived_from','inspired_by'))))
        order by (v.id=any($2::text[])) desc,v.published_at desc,v.id limit 48`, current.WorkID, sources, versionID)
	if err != nil {
		return nil, err
	}
	for i := range linked {
		reason := "result"
		if slices.Contains(sources, linked[i].ID) {
			reason = "source"
		}
		appendWork(&linked[i], reason)
	}
	if len(items) < limit {
		others, err := s.catalog(ctx, `and w.id<>$1 and v.id=w.default_version_id and w.archived_at is null and u.status='active'
            and (w.tags && $2::text[] or w.owner_id=$3)
            order by (w.tags && $2::text[]) desc,(v.profile ? 'showcase') desc,w.featured desc,v.published_at desc,v.id limit 32`, current.WorkID, current.Tags, current.Owner)
		if err != nil {
			return nil, err
		}
		for i := range others {
			reason := "author"
			for _, tag := range current.Tags {
				if slices.Contains(others[i].Tags, tag) {
					reason = "tag:" + tag
					break
				}
			}
			appendWork(&others[i], reason)
		}
	}
	return map[string]any{"items": items}, nil
}
