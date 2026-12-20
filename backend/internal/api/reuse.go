package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// The browser composes the request locally. This projection only contains
// public reference material and the choices needed to prepare a handoff.
type reuseOptions struct {
	galleryEntry
	Origin    string              `json:"origin"`
	Semver    string              `json:"semver"`
	License   reuseLicensePreview `json:"license"`
	FileCount int                 `json:"fileCount"`
	Examples  []creation.Example  `json:"examples"`
	Methods   []reuseMethod       `json:"methods"`
}

type reuseMethod struct {
	VersionID string              `json:"versionId"`
	Kind      *string             `json:"kind"`
	Title     string              `json:"title"`
	Semver    string              `json:"semver"`
	Task      string              `json:"task"`
	Input     string              `json:"input"`
	Output    string              `json:"output"`
	License   reuseLicensePreview `json:"license"`
}

func (s *Server) handleReuseOptions(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	options, err := s.reuseOptions(r.Context(), r.PathValue("workId"), r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, options)
}

func (s *Server) reuseOptions(ctx context.Context, workID, versionID string) (reuseOptions, error) {
	var out reuseOptions
	rows, err := s.reuseRows(ctx, workID, versionID, "")
	if err != nil {
		return out, err
	}
	if len(rows) == 0 {
		return out, s.notFound()
	}
	target := rows[0]
	out = reuseOptions{
		galleryEntry: target.entry(""), Origin: s.Cfg.PublicOrigin, Semver: target.Semver,
		License: previewLicense(target.License), FileCount: target.FileCount,
		Examples: []creation.Example{}, Methods: []reuseMethod{},
	}
	if sample := target.Profile.Showcase; sample != nil {
		out.Examples = append(out.Examples, sample.Examples...)
	}

	targets, err := s.targets(ctx, target.Relations)
	if err != nil {
		return out, err
	}
	_, deps := projectRelations(target.Relations, targets)
	if target.usableMethod() && deps.MissingRequired == 0 {
		out.Methods = append(out.Methods, target.method())
	}
	linked, err := s.linkedMethods(ctx, target.Relations, targets)
	if err != nil {
		return out, err
	}
	out.Methods = append(out.Methods, linked...)
	return out, nil
}

func (row catalogRow) method() reuseMethod {
	c := row.Profile.Capability
	return reuseMethod{VersionID: row.ID, Kind: row.Kind, Title: row.Title, Semver: row.Semver,
		Task: c.Task, Input: c.Input, Output: c.Output, License: previewLicense(row.License)}
}

func methodLink(link creation.Relation) bool {
	return link.Kind == creation.CreatedWith || link.Kind == creation.ShowcaseOf
}

// Both the work page and the brief honor declaration order and require the
// same direct dependencies. A public credit alone is never permission to reuse.
func (s *Server) linkedMethods(ctx context.Context, links []creation.Relation, targets map[string]catalogRow) ([]reuseMethod, error) {
	var candidates []catalogRow
	var required []creation.Relation
	seen := map[string]bool{}
	for _, link := range links {
		if !methodLink(link) || seen[link.VersionID] {
			continue
		}
		seen[link.VersionID] = true
		row, ok := targets[link.VersionID]
		if !ok || !row.AuthorActive || row.ArchivedAt != nil || !row.usableMethod() {
			continue
		}
		candidates = append(candidates, row)
		for _, dep := range row.Relations {
			if dep.Kind == creation.DependsOn && !dep.Optional {
				required = append(required, dep)
			}
		}
	}
	deps, err := s.targets(ctx, required)
	if err != nil {
		return nil, err
	}
	var methods []reuseMethod
	for _, row := range candidates {
		_, missing := projectRelations(row.Relations, deps)
		if missing.MissingRequired == 0 {
			methods = append(methods, row.method())
		}
	}
	return methods, nil
}

// Use the same eligibility checks as the composer. Never resolve through a
// new default or blindly accept the method ID from an older conversation.
func (s *Server) reuseCredits(ctx context.Context, r *creation.Reuse) ([]creation.Relation, error) {
	selection, err := s.resolveReuseSelection(ctx, r)
	if err != nil {
		var apiErr *httpx.APIError
		if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusNotFound {
			return nil, s.invalid("创作参考已不可用，请核对原作和固定版本")
		}
		return nil, err
	}
	if selection.Dependencies.MissingRequired > 0 {
		return nil, s.invalid("所选方法缺少必要依赖，请重新核对后再创作")
	}
	return r.Credits(), nil
}

type resolvedReuse struct {
	Source       catalogRow
	Method       catalogRow
	Dependencies dependencySet
}

// Limit the public projection to the license summary. Neither custom terms nor
// package paths are part of handoffs or of the proposed public credit.
const reuseLicenseFields = `,jsonb_build_object('kind',v.license->'kind','id',v.license->'id','name',v.license->'name') as license`

// Fetch both pins from the same statement. Method visibility is always that
// of an anonymous reader, including for the owner or an administrator.
func (s *Server) reuseRows(ctx context.Context, workID, versionID, methodID string) ([]catalogRow, error) {
	const details = `,v.dist_sha256,v.dist_size,v.profile,v.relations,w.allow_download,w.environment,
		u.status='active' as author_active,jsonb_array_length(v.files) as file_count` + reuseLicenseFields
	const pins = `and w.archived_at is null and u.status='active'
		and ((w.id=$1 and v.id=$2) or (v.id=$3 and v.id<>$2))`
	return s.publicRows(ctx, details, pins, workID, versionID, methodID)
}

// The preview can explain a missing requirement. A write must still re-read
// the pins and reject that condition before materializing any attribution.
func (s *Server) resolveReuseSelection(ctx context.Context, r *creation.Reuse) (resolvedReuse, error) {
	var empty resolvedReuse
	if err := r.Validate(); err != nil {
		return empty, s.invalid(err.Error())
	}
	if !sameHTTPOrigin(r.Origin, s.Cfg.PublicOrigin) {
		return empty, s.invalid("创作参考来自其他实例，请核对原作")
	}
	rows, err := s.reuseRows(ctx, r.WorkID, r.VersionID, r.MethodVersionID)
	if err != nil {
		return empty, err
	}
	var source, method catalogRow
	for _, row := range rows {
		if row.ID == r.VersionID && row.WorkID == r.WorkID {
			source = row
		}
		if row.ID == r.MethodVersionID {
			method = row
		}
	}
	if source.ID == "" || !method.usableMethod() {
		return empty, s.notFound()
	}
	if method.ID != source.ID && !slices.ContainsFunc(source.Relations, func(link creation.Relation) bool {
		return link.VersionID == method.ID && methodLink(link)
	}) {
		return empty, s.notFound()
	}
	sample := source.Profile.Showcase
	if r.ExampleNumber != nil && (sample == nil || *r.ExampleNumber > len(sample.Examples)) || r.Part != nil && *r.Part > source.FileCount {
		return empty, s.invalid("所选样例或文件不属于这个参考版本")
	}
	targets, err := s.targets(ctx, method.Relations)
	if err != nil {
		return empty, err
	}
	_, dependencies := projectRelations(method.Relations, targets)
	return resolvedReuse{Source: source, Method: method, Dependencies: dependencies}, nil
}

// Browser-generated handoffs use URL.origin, which lowercases hosts and drops
// default ports. Compare canonical HTTP origins so a valid local PublicOrigin
// spelling still accepts the handoff it generated. Paths and credentials are
// never part of an origin pin.
func sameHTTPOrigin(left, right string) bool {
	a, okA := canonicalHTTPOrigin(left)
	b, okB := canonicalHTTPOrigin(right)
	return okA && okB && a == b
}

func canonicalHTTPOrigin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	hostname := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n > 65535 {
			return "", false
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		} else {
			port = strconv.Itoa(n)
		}
	}
	if strings.Contains(hostname, ":") {
		if port != "" {
			hostname = net.JoinHostPort(hostname, port)
		} else {
			hostname = "[" + hostname + "]"
		}
	} else if port != "" {
		hostname += ":" + port
	}
	return scheme + "://" + hostname, true
}
