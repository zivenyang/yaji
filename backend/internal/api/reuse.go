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

	// Only the work's own method and explicitly credited methods are eligible.
	// Preserve declaration order, including when a method appears twice.
	ids := []string{target.ID}
	seen := map[string]bool{target.ID: true}
	for _, link := range target.Relations {
		if (link.Kind == creation.CreatedWith || link.Kind == creation.ShowcaseOf) && !seen[link.VersionID] {
			ids = append(ids, link.VersionID)
			seen[link.VersionID] = true
		}
	}
	methods := map[string]*catalogRow{target.ID: target}
	if len(ids) > 1 {
		linked, err := s.publicRows(ctx, methodFields, active+`and v.id=any($1) and v.profile ? 'capability'`, ids[1:])
		if err != nil {
			return out, err
		}
		for i := range linked {
			methods[linked[i].ID] = &linked[i]
		}
	}
	// A linked method may have its own missing requirements. Batch this
	// first level across methods. The Agent checks the full tree at use time.
	var required []creation.Relation
	for _, row := range methods {
		if !row.usableMethod() {
			continue
		}
		for _, link := range row.Relations {
			if link.Kind == creation.DependsOn && !link.Optional {
				required = append(required, link)
			}
		}
	}
	deps, err := s.targets(ctx, required)
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		row := methods[id]
		if row == nil || !row.usableMethod() {
			continue
		}
		_, missing := projectRelations(row.Relations, deps)
		if missing.MissingRequired != 0 {
			continue
		}
		c := row.Profile.Capability
		out.Methods = append(out.Methods, reuseMethod{VersionID: id, Kind: row.Kind, Title: row.Title, Semver: row.Semver, Task: c.Task, Input: c.Input, Output: c.Output})
	}
	return out, nil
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
