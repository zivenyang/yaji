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

const catalogSQL = `select v.id,v.work_id,v.semver,v.status,v.dist_sha256,v.license_source,v.legal_detection,
 v.scan_findings,v.scan_state,v.profile,v.relations,w.owner_id,w.title,w.kind,w.slug,w.tags,w.cover,w.visibility,
 w.moderation_state,w.archived_at,w.allow_download,w.environment,u.username,u.display_name
 from work_versions v join works w on w.id=v.work_id join users u on u.id=w.owner_id
 where w.visibility='public' and w.moderation_state='clear' and v.status='published' `

func (c *catalogRow) work() *model.Work {
	return &model.Work{ID: c.WorkID, OwnerID: c.Owner, Visibility: c.Visibility, ModerationState: c.Moderation, ArchivedAt: c.ArchivedAt, AllowDownload: c.AllowDownload}
}

func (c *catalogRow) downloadable() bool {
	return access.BytesPackage(access.Anonymous(), c.work(), &c.WorkVersion).Allowed
}

// One batch per direction. Links are public references, so even an admin or
// the owner cannot use a published recipe to disclose a now-private target.
func (s *Server) catalog(ctx context.Context, suffix string, args ...any) ([]catalogRow, error) {
	rows, err := db.All[catalogRow](ctx, s.Store, catalogSQL+suffix, args...)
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
		if !ok {
			return d, s.invalid("关联目标必须是本实例公开可见的已发布固定版本")
		}
		if l.Kind == creation.DependsOn && (!r.downloadable() || r.Profile.Capability == nil) {
			return d, s.invalid("运行依赖必须指向可获取且声明了能力的固定版本")
		}
	}
	return d, nil
}

type relatedVersion struct {
	Kind        string  `json:"kind"`
	WorkID      string  `json:"workId"`
	VersionID   string  `json:"versionId"`
	Semver      string  `json:"semver"`
	Title       string  `json:"title"`
	Author      string  `json:"author"`
	PackageName string  `json:"packageName"`
	Task        string  `json:"task,omitempty"`
	CanUse      bool    `json:"canUse"`
	Optional    bool    `json:"optional,omitempty"`
	SHA256      *string `json:"sha256,omitempty"`
}

func (c *catalogRow) reference(l creation.Relation) relatedVersion {
	out := relatedVersion{Kind: l.Kind, WorkID: c.WorkID, VersionID: c.ID, Semver: c.Semver, Title: c.Title, Author: c.Author, PackageName: packageName(c.Username, c.Slug), Optional: l.Optional}
	if cap := c.Profile.Capability; cap != nil {
		out.Task = cap.Task
		out.CanUse = c.downloadable()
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
	Thanked      bool             `json:"thanked"`
	Thanks       int              `json:"thanks"`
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
	sources := []relatedVersion{}
	deps := dependencySet{Items: []relatedVersion{}}
	targets, err := s.targets(ctx, v.Relations)
	if err != nil {
		return nil, deps, err
	}
	for _, l := range v.Relations {
		dest, ok := targets[l.VersionID]
		if l.Kind != creation.DependsOn {
			if ok {
				sources = append(sources, dest.reference(l))
			}
			continue
		}
		if ok && dest.downloadable() && dest.Profile.Capability != nil {
			deps.Items = append(deps.Items, dest.reference(l))
		} else if l.Optional {
			deps.MissingOptional++
		} else {
			deps.MissingRequired++
		}
	}
	return sources, deps, nil
}

func (s *Server) creationRecipe(ctx context.Context, a *auth.Actor, w *model.Work, v *model.WorkVersion) (recipe, error) {
	result := recipe{WorkID: w.ID, VersionID: v.ID, Examples: []relatedVersion{}}
	sources, deps, err := s.resolveRelations(ctx, v)
	if err != nil {
		return result, err
	}
	result.Sources = sources
	result.Dependencies = deps
	if !access.ExposeVersion(w, v) {
		return result, nil
	}
	var viewer string
	if a != nil {
		viewer = a.ID()
	}
	if err := s.Store.QueryRow(ctx, `select count(*),count(*) filter(where user_id=$2)>0,exists(select 1 from gallery_picks where version_id=$1 and author_id=$3) from version_thanks where version_id=$1`, v.ID, viewer, w.OwnerID).Scan(&result.Thanks, &result.Thanked, &result.Picked); err != nil {
		return result, err
	}
	result.CanUse = v.Profile.Capability != nil && deps.MissingRequired == 0 && access.BytesPackage(access.Anonymous(), w, v).Allowed
	// Show at most one public example per work. Runtime dependencies do not earn
	// attribution as finished results. The ordering is stable for equal dates.
	rows, err := s.catalog(ctx, `and v.relations @> jsonb_build_array(jsonb_build_object('versionId',$1::text))
 and w.id<>$2 order by v.published_at desc,v.id desc limit 64`, v.ID, w.ID)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.WorkID] {
			continue
		}
		for _, l := range r.Relations {
			if l.VersionID == v.ID && l.Kind != creation.DependsOn {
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
	out, err := s.creationRecipe(r.Context(), s.actor(r), work, v)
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
	rows, err := s.catalog(ctx, `and v.id=w.default_version_id and w.archived_at is null and w.allow_download and v.profile ? 'capability'
 and ($2='' or w.environment=$2)
 and strpos(lower(concat_ws(' ',w.title,w.summary,array_to_string(w.tags,' '),v.profile->'capability'->>'task',v.profile->'capability'->>'input',v.profile->'capability'->>'output')),lower($1))>0
 order by (strpos(lower(v.profile->'capability'->>'task'),lower($1))>0) desc,
 case (select e.outcome from version_evidence e where e.version_id=v.id and e.recorded_by=w.owner_id
       order by e.recorded_at desc,e.id desc limit 1) when 'passed' then 0 when 'failed' then 2 else 1 end,
 w.featured desc,v.published_at desc,v.id limit $3`, query, env, limit)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		c := row.Profile.Capability
		if c == nil || !row.downloadable() {
			continue
		}
		out = append(out, map[string]any{"workId": row.WorkID, "versionId": row.ID, "title": row.Title, "packageName": packageName(row.Username, row.Slug), "semver": row.Semver, "kind": row.Kind, "environment": row.Environment, "task": c.Task, "downloadable": true})
	}
	return out, nil
}

func capabilityDetail(v *model.WorkVersion) map[string]any {
	return map[string]any{"workId": v.WorkID, "versionId": v.ID, "semver": v.Semver, "capability": v.Profile.Capability, "requirements": json.RawMessage(v.Requirements), "sha256": v.DistSHA256}
}

// Attribute only declared public work-to-work links. Never use analytics or a
// private fork as evidence that a person reused something.
type creationCredit struct {
	Source relatedVersion `json:"source"`
	Result relatedVersion `json:"result"`
}

func (s *Server) recentCredits(ctx context.Context, owner string) ([]creationCredit, error) {
	rows, err := s.catalog(ctx, `and w.owner_id<>$1 and exists (
  select 1 from work_versions source join works original on original.id=source.work_id
  where original.owner_id=$1 and source.status='published' and original.visibility='public'
  and original.moderation_state='clear'
  and v.relations @> jsonb_build_array(jsonb_build_object('versionId',source.id)))
  order by v.published_at desc,v.id desc limit 32`, owner)
	if err != nil {
		return nil, err
	}
	links := []creation.Relation{}
	for _, row := range rows {
		for _, l := range row.Relations {
			if l.Kind != creation.DependsOn {
				links = append(links, l)
			}
		}
	}
	refs, err := s.targets(ctx, links)
	if err != nil {
		return nil, err
	}
	result := []creationCredit{}
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.WorkID] {
			continue
		}
		for _, l := range row.Relations {
			source, ok := refs[l.VersionID]
			if !ok || source.Owner != owner || l.Kind == creation.DependsOn {
				continue
			}
			result = append(result, creationCredit{Source: source.reference(l), Result: row.reference(l)})
			seen[row.WorkID] = true
			break
		}
		if len(result) == 6 {
			break
		}
	}
	return result, nil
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
