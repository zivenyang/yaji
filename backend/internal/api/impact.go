package api

import (
	"context"
	"net/http"
	"sort"
	"time"

	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

const impactPageSize = 12

type impactCounts struct {
	Thanks   int `json:"thanks"`
	Thankers int `json:"thankers"`
	Creators int `json:"creators"`
	Works    int `json:"works"`
}

type impactVersion struct {
	galleryEntry
	Semver string `json:"semver"`
}

func (row *catalogRow) impactVersion() impactVersion {
	return impactVersion{galleryEntry: row.entry(""), Semver: row.Semver}
}

type impactEvent struct {
	Day       string         `json:"day"`
	Kind      string         `json:"kind"`
	Source    impactVersion  `json:"source"`
	Result    *impactVersion `json:"result,omitempty"`
	CreatorID string         `json:"creatorId,omitempty"`
	Thanks    int            `json:"thanks,omitempty"`
}

type impactSource struct {
	WorkID string `json:"workId"`
	Title  string `json:"title"`
}

type impactReport struct {
	Sources   []impactSource `json:"sources,omitempty"`
	credits   []impactEvent
	Summary   impactCounts  `json:"summary"`
	Items     []impactEvent `json:"items"`
	Range     string        `json:"range"`
	Page      int           `json:"page"`
	Pages     int           `json:"pages"`
	WorkTitle string        `json:"workTitle,omitempty"`
}

// One result can credit several works. Count it once across the account and
// once under each source. An update carrying the same credit isn't a new use.
func impactCredits(sources map[string]catalogRow, results []catalogRow, start time.Time) ([]impactEvent, int, int) {
	first := map[[2]string]bool{}
	authors := map[string]bool{}
	works := map[string]bool{}
	items := []impactEvent{}
	// Results arrive in ascending publication order. Apply the time window
	// after deduplication, so a new release cannot renew an older credit.
	for i := range results {
		row := &results[i]
		if row.PublishedAt == nil {
			continue
		}
		for _, link := range row.Relations {
			source, ok := sources[link.VersionID]
			if !ok || source.Owner == row.Owner || !creation.IsCredit(link.Kind) {
				continue
			}
			pair := [2]string{source.WorkID, row.WorkID}
			if first[pair] {
				continue
			}
			first[pair] = true
			if row.PublishedAt.Before(start) {
				continue
			}
			authors[row.Owner] = true
			works[row.WorkID] = true
			result := row.impactVersion()
			items = append(items, impactEvent{Day: analyticsDayString(*row.PublishedAt), Kind: link.Kind, Source: source.impactVersion(), Result: &result, CreatorID: row.Owner})
		}
	}
	return items, len(authors), len(works)
}

// Both ends of an attribution must pass the same public version checks as
// the gallery. Aggregate appreciation inside PostgreSQL. Only creators of published
// results have a public profile link. Never return the IDs of people thanking.
func (s *Server) creatorImpact(ctx context.Context, owner, workID, period string, page int) (impactReport, error) {
	report := impactReport{Range: period, Page: page, Items: []impactEvent{}, credits: []impactEvent{}}
	var start time.Time
	switch period {
	case "all":
	case "7d":
		start, _ = analyticsRangeWindow(7, time.Now())
	case "30d":
		start, _ = analyticsRangeWindow(30, time.Now())
	default:
		return report, s.invalid("range 仅支持 all、7d 或 30d")
	}
	originals, err := s.publicRows(ctx, "", `and w.owner_id=$1 and w.archived_at is null and u.status='active' order by w.title,w.id,v.id`, owner)
	if err != nil {
		return report, err
	}
	sources := make(map[string]catalogRow, len(originals))
	ids := make([]string, 0, len(originals))
	for _, source := range originals {
		n := len(report.Sources)
		if n == 0 || report.Sources[n-1].WorkID != source.WorkID {
			report.Sources = append(report.Sources, impactSource{WorkID: source.WorkID, Title: source.Title})
		}
		if workID != "" && source.WorkID != workID {
			continue
		}
		if workID != "" {
			report.WorkTitle = source.Title
		}
		sources[source.ID] = source
		ids = append(ids, source.ID)
	}
	if len(ids) == 0 {
		if workID != "" {
			return report, s.notFound()
		}
		return report, nil
	}
	results, err := s.publicRows(ctx, ",v.relations", `and w.owner_id<>$1 and w.archived_at is null and u.status='active' and v.id in (
        select linked.id from unnest($2::text[]) as original(id)
        join work_versions linked on linked.status='published' and linked.relations @> jsonb_build_array(jsonb_build_object('versionId',original.id))
    ) order by v.published_at,v.id`, owner, ids)
	if err != nil {
		return report, err
	}
	events, creators, works := impactCredits(sources, results, start)
	report.Summary.Creators, report.Summary.Works = creators, works
	rows, err := db.All[struct {
		VersionID string `db:"version_id"`
		Day       string `db:"day"`
		Thanks    int    `db:"thanks"`
		Thankers  int    `db:"thankers"`
	}](ctx, s.Store, `select coalesce(version_id,'') as version_id,coalesce(to_char(created_at at time zone 'UTC','YYYY-MM-DD'),'') as day,
        count(*) as thanks, count(distinct user_id) as thankers
        from version_thanks where version_id=any($1::text[]) and user_id<>$2 and created_at >= $3
        group by grouping sets ((),(version_id,to_char(created_at at time zone 'UTC','YYYY-MM-DD')))`, ids, owner, start)
	if err != nil {
		return report, err
	}
	for _, r := range rows {
		if r.VersionID == "" {
			report.Summary.Thankers, report.Summary.Thanks = r.Thankers, r.Thanks
			continue
		}
		source := sources[r.VersionID]
		events = append(events, impactEvent{Day: r.Day, Kind: "thanks", Source: source.impactVersion(), Thanks: r.Thanks})
	}
	report.setEvents(events)
	return report, nil
}

func (report *impactReport) setEvents(events []impactEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if a.Day != b.Day {
			return a.Day > b.Day
		}
		if (a.Result != nil) != (b.Result != nil) {
			return a.Result != nil
		}
		if a.Source.VersionID != b.Source.VersionID {
			return a.Source.VersionID < b.Source.VersionID
		}
		return false
	})
	// Keep the short studio preview independent of timeline pagination.
	shown := map[string]bool{}
	for _, event := range events {
		if event.Result == nil || shown[event.Result.WorkID] {
			continue
		}
		report.credits = append(report.credits, event)
		shown[event.Result.WorkID] = true
		if len(report.credits) == 6 {
			break
		}
	}
	report.Pages = (len(events) + impactPageSize - 1) / impactPageSize
	if report.Page > 0 && report.Page <= report.Pages {
		offset := (report.Page - 1) * impactPageSize
		report.Items = events[offset:min(offset+impactPageSize, len(events))]
	}
}

func (s *Server) handleCreatorImpact(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor, err := s.requireScope(r, auth.ScopeRead)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page, err := httpx.QueryInt(r, "page", 1, 1, 1000000)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	period := r.URL.Query().Get("range")
	if period == "" {
		period = "all"
	}
	report, err := s.creatorImpact(r.Context(), actor.ID(), r.URL.Query().Get("workId"), period, page)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, 200, report)
}
