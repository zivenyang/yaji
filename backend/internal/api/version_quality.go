package api

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// A release review is a read of fixed versions, independent of default tags,
// download tickets, and the viewer's participation in private issues.
type qualityReport struct {
	WorkID       string             `json:"workId"`
	VersionID    string             `json:"versionId"`
	Semver       string             `json:"semver"`
	FormatCheck  string             `json:"formatCheck"`
	Verification []versionCheck     `json:"verification"`
	Maintenance  maintenanceView    `json:"maintenance"`
	Comparison   *releaseComparison `json:"comparison,omitempty"`
}

type versionCheck struct {
	Kind           string    `json:"verificationKind" db:"kind"`
	Passed         int       `json:"passed" db:"passed"`
	Failed         int       `json:"failed" db:"failed"`
	Outcome        string    `json:"outcome" db:"outcome"`
	Harness        string    `json:"harness" db:"client"`
	HarnessVersion string    `json:"harnessVersion,omitempty" db:"client_version"`
	Environment    string    `json:"environment,omitempty" db:"environment"`
	Method         string    `json:"method,omitempty" db:"method"`
	Task           string    `json:"task" db:"task"`
	RecordedAt     time.Time `json:"recordedAt" db:"recorded_at"`
}

type qualityRelease struct {
	VersionID   string     `json:"versionId"`
	Semver      string     `json:"semver"`
	PublishedAt *time.Time `json:"publishedAt"`
	Prerelease  bool       `json:"prerelease"`
}

type maintenanceView struct {
	Status        string               `json:"status"`
	ArchivedAt    *time.Time           `json:"archivedAt,omitempty"`
	LatestRelease *qualityRelease      `json:"latestRelease,omitempty"`
	PublicIssues  *publicIssueActivity `json:"publicIssues,omitempty"`
}
type publicIssueActivity struct {
	OpenCount  int         `json:"openCount"`
	FixedCount int         `json:"fixedCount"`
	Fixes      []publicFix `json:"fixes"`
}
type publicFix struct {
	Number             int                        `json:"number"`
	Title              string                     `json:"title"`
	AuthorVerification *issues.AuthorVerification `json:"authorVerification,omitempty"`
}

var qualityVersionID = regexp.MustCompile(`^ver_[a-zA-Z0-9_-]{1,100}$`)

func (s *Server) handleVersionQuality(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	q, err := url.ParseQuery(r.URL.RawQuery)
	id, from := r.PathValue("versionId"), q.Get("fromVersionId")
	if err != nil || r.ContentLength != 0 || !qualityVersionID.MatchString(id) ||
		(len(q) > 0 && (len(q) != 1 || len(q["fromVersionId"]) != 1 || !qualityVersionID.MatchString(from) || id == from)) {
		httpx.WriteError(w, r, s.invalid("请指定固定版本，对比时另选同一作品的一个固定版"))
		return
	}
	var out qualityReport
	actor := s.actor(r)
	err = s.Store.WithReadOnlySnapshot(r.Context(), func(ctx context.Context) error {
		work, err := s.getWork(ctx, r.PathValue("workId"))
		if err != nil {
			return err
		}
		if !canReadWork(actor, work) || workState(work) == "taken_down" {
			return s.notFound()
		}
		pinned := func(pin string) (*model.WorkVersion, error) {
			v, err := s.getVersionInWork(ctx, work.ID, pin)
			if err != nil {
				return nil, err
			}
			if !qualityReadable(actor, work, v) {
				return nil, httpx.Err(404, "version_not_found", "版本不存在")
			}
			return v, nil
		}
		v, err := pinned(id)
		if err != nil {
			return err
		}
		out = qualityReport{WorkID: work.ID, VersionID: v.ID, Semver: v.Semver, FormatCheck: v.FormatCheck}
		if from != "" {
			base, err := pinned(from)
			if err != nil {
				return err
			}
			out.Comparison, err = compareReleases(base, v)
			if err != nil {
				return err
			}
		}
		out.Verification, err = db.All[versionCheck](ctx, s.Store, `select distinct on (kind) coalesce(verification_kind,'unspecified') as kind,
        count(*) filter(where outcome='passed') over grp as passed,
        count(*) filter(where outcome='failed') over grp as failed,
        outcome,client,client_version,environment,method,task,recorded_at
        from version_evidence where work_id=$1 and version_id=$2 and issue_id is null and recorded_by=$3
        window grp as (partition by verification_kind)
        order by kind, recorded_at desc, id desc`, work.ID, v.ID, work.OwnerID)
		if err != nil {
			return err
		}
		if out.Verification == nil {
			out.Verification = []versionCheck{}
		}
		return s.maintenanceFacts(ctx, actor, work, v, &out.Maintenance)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func qualityReadable(actor *auth.Actor, w *model.Work, v *model.WorkVersion) bool {
	return v.Status == workstate.VersionPublished && v.WithdrawnAt == nil && canReadVersion(actor, w, v) &&
		(w.Visibility != "public" || access.ExposeVersion(w, v))
}

// Release chronology is independent of SemVer priority. Bound each read and
// continue past any number of ineligible legacy versions in this snapshot.
func (s *Server) recentRelease(ctx context.Context, actor *auth.Actor, w *model.Work) (*qualityRelease, error) {
	const batch = 32
	var until *time.Time
	var cursor string
	for {
		rows, err := db.All[model.WorkVersion](ctx, s.Store, `select id,work_id,semver,prerelease,status,published_at,
    license_source,legal_detection,scan_findings,scan_state,dist_sha256
    from work_versions where work_id=$1 and status='published' and withdrawn_at is null and published_at is not null
    and ($2::timestamptz is null or (published_at,id)<($2,$3))
    order by published_at desc,id desc limit $4`, w.ID, until, cursor, batch)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			row := &rows[i]
			if qualityReadable(actor, w, row) {
				return &qualityRelease{VersionID: row.ID, Semver: row.Semver, PublishedAt: row.PublishedAt, Prerelease: row.Prerelease}, nil
			}
		}
		if len(rows) < batch {
			return nil, nil
		}
		last := rows[len(rows)-1]
		until, cursor = last.PublishedAt, last.ID
	}
}

func (s *Server) maintenanceFacts(ctx context.Context, actor *auth.Actor, w *model.Work, v *model.WorkVersion, out *maintenanceView) error {
	out.ArchivedAt = w.ArchivedAt
	visible := policy.IssuesPublicSurface(w.Visibility, w.IssuesEnabled, w.IssuesVisibility) && access.ExposeVersion(w, v)
	switch {
	case w.ArchivedAt != nil:
		out.Status = "archived"
	case visible:
		out.Status = "feedback_open"
	default:
		out.Status = "feedback_not_public"
	}
	var err error
	out.LatestRelease, err = s.recentRelease(ctx, actor, w)
	if err != nil || !visible {
		return err
	}
	activity := &publicIssueActivity{Fixes: []publicFix{}}
	err = s.Store.QueryRow(ctx, `select count(*) filter(where state='open'),
     count(*) filter(where state='closed' and state_reason='completed' and fixed_version_id=$2)
     from issues where work_id=$1 and visibility='public' and hidden_at is null and deleted_at is null`, w.ID, v.ID).Scan(&activity.OpenCount, &activity.FixedCount)
	if err != nil {
		return err
	}
	if activity.FixedCount > 0 {
		fixes, err := s.issueService().RecentPublicFixes(ctx, w.ID, v.ID)
		if err != nil {
			return err
		}
		for i := range fixes {
			fix := &fixes[i]
			if publicIssue(w, fix) {
				activity.Fixes = append(activity.Fixes, publicFix{Number: fix.Number, Title: fix.Title, AuthorVerification: fix.AuthorVerification})
			}
		}
	}
	out.PublicIssues = activity
	return nil
}
