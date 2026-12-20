package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
)

// A catalog row carries just the facts needed to apply policy. Never serialize
// it: in particular, a target's own links have not been checked for this reader.
type catalogRow struct {
	model.WorkVersion
	AuthorActive  bool       `db:"author_active"`
	FileCount     int        `db:"file_count"`
	Tags          []string   `db:"tags"`
	Cover         string     `db:"cover"`
	Owner         string     `db:"owner_id"`
	Title         string     `db:"title"`
	Username      string     `db:"username"`
	Author        string     `db:"display_name"`
	Slug          *string    `db:"slug"`
	Kind          *string    `db:"kind"`
	Visibility    string     `db:"visibility"`
	Moderation    string     `db:"moderation_state"`
	ArchivedAt    *time.Time `db:"archived_at"`
	AllowDownload bool       `db:"allow_download"`
	Environment   string     `db:"environment"`
}

const catalogFacts = `select v.id,v.work_id,v.semver,v.status,v.published_at,v.license_source,v.legal_detection,
 v.scan_findings,v.scan_state,w.owner_id,w.title,w.kind,w.cover,w.visibility,w.moderation_state,w.archived_at,u.display_name`

const publicVersions = ` from work_versions v join works w on w.id=v.work_id join users u on u.id=w.owner_id
 where w.visibility='public' and w.moderation_state='clear' and v.status='published' `

func (c *catalogRow) work() *model.Work {
	return &model.Work{ID: c.WorkID, OwnerID: c.Owner, Visibility: c.Visibility, ModerationState: c.Moderation, ArchivedAt: c.ArchivedAt, AllowDownload: c.AllowDownload}
}

func usableMethod(w *model.Work, v *model.WorkVersion) bool {
	// Match resolve_package: permission alone does not make a legacy pin
	// without a distribution digest and size downloadable.
	return v.Profile.Capability != nil && v.DistSHA256 != nil && v.DistSize != nil &&
		access.BytesPackage(access.Anonymous(), w, v).Allowed
}

func (c *catalogRow) usableMethod() bool {
	return usableMethod(c.work(), &c.WorkVersion)
}

// One batch per direction. Links are public references, so even an admin or
// the owner cannot use a published recipe to disclose a now-private target.
func (s *Server) catalog(ctx context.Context, suffix string, args ...any) ([]catalogRow, error) {
	const details = `,v.dist_sha256,v.dist_size,v.profile,v.relations,w.slug,w.tags,w.allow_download,w.environment,u.username,u.status='active' as author_active` + reuseLicenseFields
	return s.publicRows(ctx, details, suffix, args...)
}

// Callers supply only static projections. All projections share visibility checks.
func (s *Server) publicRows(ctx context.Context, fields, suffix string, args ...any) ([]catalogRow, error) {
	rows, err := db.All[catalogRow](ctx, s.Store, catalogFacts+fields+publicVersions+suffix, args...)
	if err != nil {
		return nil, err
	}
	visible := rows[:0]
	for i := range rows {
		r := &rows[i]
		if access.ExposeVersion(r.work(), &r.WorkVersion) {
			visible = append(visible, *r)
		}
	}
	return visible, nil
}

func (s *Server) targets(ctx context.Context, links []creation.Relation) (map[string]catalogRow, error) {
	if len(links) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(links))
	for _, l := range links {
		ids = append(ids, l.VersionID)
	}
	rows, err := s.catalog(ctx, `and v.id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	index := make(map[string]catalogRow, len(rows))
	for _, r := range rows {
		index[r.ID] = r
	}
	return index, nil
}

func (s *Server) parseCreation(ctx context.Context, raw []byte) (creation.Declaration, error) {
	d, err := creation.Parse(raw)
	if err != nil {
		return d, s.invalid(err.Error())
	}
	targets, err := s.targets(ctx, d.Relations)
	if err != nil {
		return d, err
	}
	for _, l := range d.Relations {
		r, ok := targets[l.VersionID]
		if !ok || (creation.IsCredit(l.Kind) && (!r.AuthorActive || r.ArchivedAt != nil)) {
			return d, s.invalid("关联目标必须是本实例公开可见的已发布固定版本")
		}
		if l.Kind == creation.DependsOn && !r.usableMethod() {
			return d, s.invalid("运行依赖必须指向可获取且声明了能力的固定版本")
		}
	}
	if d.Reuse != nil {
		// Fail before Git fetch or artifact processing, but keep the input pin
		// until we can check it under the write transaction's row locks.
		if _, err := s.reuseCredits(ctx, d.Reuse); err != nil {
			return d, err
		}
	}
	return d, nil
}

type relatedVersion struct {
	creation.Position
	Cover        string  `json:"cover,omitempty"`
	WorkKind     *string `json:"workKind,omitempty"`
	AuthorID     string  `json:"authorId,omitempty"`
	ExampleLabel string  `json:"exampleLabel,omitempty"`
	Kind         string  `json:"kind"`
	WorkID       string  `json:"workId"`
	VersionID    string  `json:"versionId"`
	Semver       string  `json:"semver"`
	Title        string  `json:"title"`
	Author       string  `json:"author"`
	PackageName  string  `json:"packageName"`
	Task         string  `json:"task,omitempty"`
	CanUse       bool    `json:"canUse"`
	Optional     bool    `json:"optional,omitempty"`
	SHA256       *string `json:"sha256,omitempty"`
}

func (c *catalogRow) reference(l creation.Relation) relatedVersion {
	out := relatedVersion{Kind: l.Kind, WorkID: c.WorkID, VersionID: c.ID, Semver: c.Semver, Title: c.Title, Author: c.Author, PackageName: packageName(c.Username, c.Slug), Optional: l.Optional}
	if creation.IsCredit(l.Kind) {
		out.Cover, out.WorkKind, out.AuthorID = c.Cover, c.Kind, c.Owner
		// A reverse reference opens the result itself, not its source position.
		if c.ID == l.VersionID {
			out.Position = l.Position
			if n, sample := l.ExampleNumber, c.Profile.Showcase; n != nil && *n > 0 && sample != nil && *n <= len(sample.Examples) {
				out.ExampleLabel = sample.Examples[*n-1].Label
			}
		}
	}
	if cap := c.Profile.Capability; cap != nil {
		out.Task = cap.Task
		out.CanUse = c.usableMethod()
		if out.CanUse {
			out.SHA256 = c.DistSHA256
		}
	}
	return out
}

type dependencySet struct {
	Items           []relatedVersion `json:"items"`
	MissingRequired int              `json:"missingRequired"`
	MissingOptional int              `json:"missingOptional"`
}

type recipe struct {
	CanReuse     bool             `json:"canReuse"`
	Picked       bool             `json:"picked"`
	WorkID       string           `json:"workId"`
	VersionID    string           `json:"versionId"`
	CanUse       bool             `json:"canUse"`
	Sources      []relatedVersion `json:"sources"`
	Examples     []relatedVersion `json:"examples"`
	Dependencies dependencySet    `json:"dependencies"`
}

func (s *Server) readCreation(ctx context.Context, a *auth.Actor, workID, versionID string) (*model.Work, *model.WorkVersion, error) {
	v, err := s.getVersion(ctx, versionID)
	if err != nil {
		return nil, nil, err
	}
	if workID != "" && workID != v.WorkID {
		return nil, nil, s.notFound()
	}
	w, err := s.getWork(ctx, v.WorkID)
	if err != nil {
		return nil, nil, err
	}
	if !canReadWork(a, w) || !canReadVersion(a, w, v) {
		return nil, nil, s.notFound()
	}
	return w, v, nil
}

// Missing sources disappear. A missing runtime requirement still blocks use,
// but conveys no identifiers. Nothing resolves through the current default.
func (s *Server) resolveRelations(ctx context.Context, v *model.WorkVersion) ([]relatedVersion, dependencySet, error) {
	targets, err := s.targets(ctx, v.Relations)
	if err != nil {
		return nil, dependencySet{}, err
	}
	sources, deps := projectRelations(v.Relations, targets)
	return sources, deps, nil
}

func projectRelations(links []creation.Relation, targets map[string]catalogRow) ([]relatedVersion, dependencySet) {
	sources := []relatedVersion{}
	deps := dependencySet{Items: []relatedVersion{}}
	for _, l := range links {
		dest, ok := targets[l.VersionID]
		if l.Kind != creation.DependsOn {
			if ok && dest.AuthorActive && dest.ArchivedAt == nil {
				sources = append(sources, dest.reference(l))
			}
			continue
		}
		if ok && dest.usableMethod() {
			deps.Items = append(deps.Items, dest.reference(l))
		} else if l.Optional {
			deps.MissingOptional++
		} else {
			deps.MissingRequired++
		}
	}
	return sources, deps
}

func (s *Server) creationRecipe(ctx context.Context, w *model.Work, v *model.WorkVersion) (recipe, error) {
	result := recipe{WorkID: w.ID, VersionID: v.ID, Examples: []relatedVersion{}}
	targets, err := s.targets(ctx, v.Relations)
	if err != nil {
		return result, err
	}
	result.Sources, result.Dependencies = projectRelations(v.Relations, targets)
	if !access.ExposeVersion(w, v) {
		return result, nil
	}
	var authorActive bool
	if err := s.Store.QueryRow(ctx, `select exists(select from gallery_picks where version_id=$1 and author_id=$2),
		exists(select from users where id=$2 and status='active')`, v.ID, w.OwnerID).Scan(&result.Picked, &authorActive); err != nil {
		return result, err
	}
	result.CanUse = usableMethod(w, v) && result.Dependencies.MissingRequired == 0
	if authorActive && w.ArchivedAt == nil {
		result.CanReuse = result.CanUse
		if !result.CanReuse {
			linked, err := s.linkedMethods(ctx, v.Relations, targets)
			if err != nil {
				return result, err
			}
			result.CanReuse = len(linked) > 0
		}
	}
	// Show at most one public example per work. Runtime dependencies do not earn
	// attribution as finished results. The ordering is stable for equal dates.
	rows, err := s.catalog(ctx, `and v.relations @> jsonb_build_array(jsonb_build_object('versionId',$1::text))
 and w.id<>$2 and w.archived_at is null and u.status='active'
 and exists (select 1 from jsonb_array_elements(v.relations) rel where rel->>'versionId'=$1 and rel->>'kind'<>'depends_on')
 order by v.published_at desc,v.id desc limit 64`, v.ID, w.ID)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.WorkID] {
			continue
		}
		for _, l := range r.Relations {
			if l.VersionID == v.ID && creation.IsCredit(l.Kind) {
				result.Examples = append(result.Examples, r.reference(l))
				seen[r.WorkID] = true
				break
			}
		}
		if len(result.Examples) >= 8 {
			break
		}
	}
	return result, nil
}

func (s *Server) handleRecipe(w http.ResponseWriter, r *http.Request) {
	work, v, err := s.readCreation(r.Context(), s.actor(r), r.PathValue("workId"), r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	out, err := s.creationRecipe(r.Context(), work, v)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) searchCapabilities(ctx context.Context, query, env string, limit int) ([]map[string]any, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) > 160 || limit < 1 || limit > 25 {
		return nil, s.invalid("q 最多 160 字，limit 必须为 1–25")
	}
	// Rank candidate IDs first, then apply the same batched checks as
	// creation=method. Ineligible pins must never consume the caller's limit.
	const candidates = `select v.id` + publicVersions + `and v.id=w.default_version_id and w.archived_at is null
 and u.status='active' and w.allow_download and v.profile ? 'capability'
 and ($2='' or w.environment=$2)
 and strpos(lower(concat_ws(' ',w.title,w.summary,array_to_string(w.tags,' '),v.profile->'capability'->>'task',v.profile->'capability'->>'input',v.profile->'capability'->>'output')),lower($1))>0
 order by (strpos(lower(v.profile->'capability'->>'task'),lower($1))>0) desc,
 case (select e.outcome from version_evidence e where e.version_id=v.id and e.recorded_by=w.owner_id and e.issue_id is null
       order by e.recorded_at desc,e.id desc limit 1) when 'passed' then 0 when 'failed' then 2 else 1 end,
 w.featured desc,v.published_at desc,v.id limit $3 offset $4`
	out := make([]map[string]any, 0, limit)
	err := s.discoverySnapshot(ctx, func(ctx context.Context) error {
		for offset := 0; ; offset += discoveryBatch {
			pins, err := db.All[struct {
				ID string `db:"id"`
			}](ctx, s.Store, candidates, query, env, discoveryBatch, offset)
			if err != nil {
				return err
			}
			if len(pins) == 0 {
				return nil
			}
			ids := make([]string, len(pins))
			for i, pin := range pins {
				ids[i] = pin.ID
			}
			eligible, err := s.discoveryVersions(ctx, "method", ids)
			if err != nil {
				return err
			}
			for _, id := range ids {
				row, ok := eligible[id]
				if !ok {
					continue
				}
				out = append(out, map[string]any{"workId": row.WorkID, "versionId": row.ID, "title": row.Title, "packageName": packageName(row.Username, row.Slug), "semver": row.Semver, "kind": row.Kind, "environment": row.Environment, "task": row.Profile.Capability.Task, "downloadable": true})
				if len(out) == limit {
					return nil
				}
			}
			if len(pins) < discoveryBatch {
				return nil
			}
		}
	})
	return out, err
}

func capabilityDetail(v *model.WorkVersion) map[string]any {
	return map[string]any{"workId": v.WorkID, "versionId": v.ID, "semver": v.Semver, "capability": v.Profile.Capability, "requirements": json.RawMessage(v.Requirements), "sha256": v.DistSHA256}
}

// The discovery strip needs only the selected version's examples. It must not
// load file manifests, issue preview tickets or register a detail-page view.
func (s *Server) handleShowcase(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	work, version, err := s.readCreation(r.Context(), s.actor(r), r.PathValue("workId"), r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !access.ExposeVersion(work, version) || version.Profile.Showcase == nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	httpx.WriteJSON(w, 200, version.Profile.Showcase)
}
