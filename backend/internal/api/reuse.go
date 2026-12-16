package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// The browser composes the request locally. This projection only contains
// public reference material and the choices needed to prepare a handoff.
type reuseOptions struct {
	galleryEntry
	Origin    string             `json:"origin"`
	Semver    string             `json:"semver"`
	FileCount int                `json:"fileCount"`
	Examples  []creation.Example `json:"examples"`
	Methods   []reuseMethod      `json:"methods"`
}

type reuseMethod struct {
	VersionID string  `json:"versionId"`
	Kind      *string `json:"kind"`
	Title     string  `json:"title"`
	Semver    string  `json:"semver"`
	Task      string  `json:"task"`
	Input     string  `json:"input"`
	Output    string  `json:"output"`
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
	const active = ` and w.archived_at is null and u.status='active' `
	const methodFields = `,v.dist_sha256,v.profile,v.relations,w.allow_download`
	rows, err := s.publicRows(ctx, methodFields+`,jsonb_array_length(v.files) as file_count`, active+`and w.id=$1 and v.id=$2`, workID, versionID)
	if err != nil {
		return out, err
	}
	if len(rows) == 0 {
		return out, s.notFound()
	}
	target := &rows[0]
	out = reuseOptions{galleryEntry: target.entry(""), Origin: s.Cfg.PublicOrigin, Semver: target.Semver, FileCount: target.FileCount, Examples: []creation.Example{}, Methods: []reuseMethod{}}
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
	return reuseMethod{VersionID: row.ID, Kind: row.Kind, Title: row.Title, Semver: row.Semver, Task: c.Task, Input: c.Input, Output: c.Output}
}

// Both the work page and the brief honor declaration order and require the
// same direct dependencies. A public credit alone is never permission to reuse.
func (s *Server) linkedMethods(ctx context.Context, links []creation.Relation, targets map[string]catalogRow) ([]reuseMethod, error) {
	var candidates []catalogRow
	var required []creation.Relation
	seen := map[string]bool{}
	for _, link := range links {
		if (link.Kind != creation.CreatedWith && link.Kind != creation.ShowcaseOf) || seen[link.VersionID] {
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
	if r.Origin != s.Cfg.PublicOrigin {
		return nil, s.invalid("创作参考来自其他实例，请核对原作")
	}
	choices, err := s.reuseOptions(ctx, r.WorkID, r.VersionID)
	var apiErr *httpx.APIError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusNotFound {
		return nil, s.invalid("创作参考已不可用，请核对原作和固定版本")
	}
	if err != nil {
		return nil, err
	}
	if r.ExampleNumber != nil && *r.ExampleNumber > len(choices.Examples) || r.Part != nil && *r.Part > choices.FileCount {
		return nil, s.invalid("所选样例或文件不属于这个参考版本")
	}
	if !slices.ContainsFunc(choices.Methods, func(m reuseMethod) bool { return m.VersionID == r.MethodVersionID }) {
		return nil, s.invalid("所选方法不属于这个参考版本或已不可用，请重新核对，不能自动换版")
	}
	return r.Credits(), nil
}
