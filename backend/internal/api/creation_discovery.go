package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

type discoveryCard struct {
	model.WorkCard
	MethodTask string `json:"methodTask,omitempty"`
}

const discoveryBatch = 64

func (s *Server) discoverySnapshot(ctx context.Context, read func(context.Context) error) error {
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.Store.Exec(ctx, `set transaction isolation level repeatable read, read only`); err != nil {
			return err
		}
		return read(ctx)
	})
}

// All candidates have an active public default version. Fold the extra sort
// keys into a single descending rank before publication and ID.
func discoveryRank(sortMode string) string {
	switch sortMode {
	case "popular":
		return `(select count(*) from likes l where l.work_id=w.id)`
	case "featured":
		return `(2*w.featured::int + (dv.preview_entry is not null)::int)`
	default:
		return "0"
	}
}

type discoveryCandidate struct {
	model.Work
	Rank int64 `db:"discovery_rank"`
}

func (c discoveryCandidate) cursor(mode, sort string) string {
	return httpx.EncodeCursor(httpx.Cursor{"creation": mode, "sort": sort, "id": c.ID, "rank": c.Rank, "published": c.PublishedAt})
}

func discoveryAfter(cursor httpx.Cursor, mode, sort string) (discoveryCandidate, error) {
	var after discoveryCandidate
	if cursor == nil {
		return after, nil
	}
	invalid := httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标与创作筛选不匹配")
	after.ID, _ = cursor["id"].(string)
	rank, ok := cursor["rank"].(float64)
	if cursor["creation"] != mode || cursor["sort"] != sort || !ok || rank < 0 || rank != float64(int64(rank)) || after.ID == "" {
		return after, invalid
	}
	after.Rank = int64(rank)
	if cursor["published"] != nil {
		value, _ := cursor["published"].(string)
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return after, invalid
		}
		after.PublishedAt = &at
	}
	return after, nil
}

// Keep default versions, target visibility and cards on one snapshot. Only
// the last returned work may identify a cursor, never a rejected candidate.
func (s *Server) handleCreationDiscovery(w http.ResponseWriter, r *http.Request, actor *auth.Actor, mode, sort, query string, args []any, limit int, cursor httpx.Cursor) {
	after, err := discoveryAfter(cursor, mode, sort)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	n := len(args)
	query = fmt.Sprintf(`select * from (%s) c where $%d::text='' or
		(c.discovery_rank,coalesce(c.published_at,'-infinity'),c.id) <
		($%d::bigint,coalesce($%d::timestamptz,'-infinity'),$%d)
		order by c.discovery_rank desc,c.published_at desc nulls last,c.id desc limit %d`, query, n+1, n+2, n+3, n+1, discoveryBatch)
	items := make([]discoveryCard, 0, limit)
	var next string
	err = s.discoverySnapshot(r.Context(), func(ctx context.Context) error {
		var last discoveryCandidate
		for {
			rows, err := db.All[discoveryCandidate](ctx, s.Store, query, append(args, after.ID, after.Rank, after.PublishedAt)...)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return nil
			}
			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = *row.DefaultVersionID
			}
			eligible, err := s.discoveryVersions(ctx, mode, ids)
			if err != nil {
				return err
			}
			works := make([]model.Work, 0, len(eligible))
			byID := make(map[string]discoveryCandidate, len(eligible))
			for _, row := range rows {
				if _, ok := eligible[*row.DefaultVersionID]; ok {
					works = append(works, row.Work)
					byID[row.ID] = row
				}
			}
			// Rendering reselects each card's effective default. If it disagrees
			// with a stale pointer, refill from this batch before advancing.
			for len(works) > 0 {
				count := min(len(works), limit+1-len(items))
				cards, err := s.buildCards(ctx, actor, works[:count])
				if err != nil {
					return err
				}
				works = works[count:]
				for _, card := range cards {
					row := byID[card.ID]
					if card.DefaultVersionID == nil || *card.DefaultVersionID != *row.DefaultVersionID {
						continue
					}
					if len(items) == limit {
						next = last.cursor(mode, sort)
						return nil
					}
					item := discoveryCard{WorkCard: card}
					if mode == "method" {
						item.MethodTask = eligible[*card.DefaultVersionID].Profile.Capability.Task
					}
					items = append(items, item)
					last = row
				}
			}
			if len(rows) < discoveryBatch {
				return nil
			}
			after = rows[len(rows)-1]
		}
	})
	if err != nil {
		s.logger.Error("查询创作发现失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "查询创作发现失败"))
		return
	}
	resp := map[string]any{"items": items}
	if next != "" {
		resp["nextCursor"] = next
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// Fetch default versions and relevant pinned links in batches. The same public
// catalog and projection as /recipe decide which links still count.
func (s *Server) discoveryVersions(ctx context.Context, mode string, ids []string) (map[string]catalogRow, error) {
	rows, err := s.catalog(ctx, `and v.id=any($1) and v.id=w.default_version_id and w.archived_at is null and u.status='active' and v.withdrawn_at is null and not v.prerelease`, ids)
	if err != nil {
		return nil, err
	}
	var needed []creation.Relation
	for _, row := range rows {
		for _, rel := range row.Relations {
			if (mode == "method" && rel.Kind == creation.DependsOn && !rel.Optional) || (mode == "result" && row.Profile.Showcase == nil && creation.IsCredit(rel.Kind)) {
				needed = append(needed, rel)
			}
		}
	}
	targets, err := s.targets(ctx, needed)
	if err != nil {
		return nil, err
	}
	allowed := map[string]catalogRow{}
	for _, row := range rows {
		sources, deps := projectRelations(row.Relations, targets)
		if mode == "method" {
			if row.usableMethod() && deps.MissingRequired == 0 {
				allowed[row.ID] = row
			}
		} else if row.Profile.Showcase != nil || len(sources) > 0 {
			allowed[row.ID] = row
		}
	}
	return allowed, nil
}
