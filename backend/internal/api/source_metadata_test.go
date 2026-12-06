package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/model"
)

func mapGetter(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestParseSourceDefaultsPublicAndValidates(t *testing.T) {
	in, err := parseSource(mapGetter(map[string]string{
		"sourceProvider": "github",
		"sourceUrl":      "https://github.com/anthropics/skills",
		"sourceRef":      "main",
		"sourceCommit":   "6e83444ffacecd38b93d1be8381967de84a427f6",
		"sourcePath":     "skills/pdf",
		"sourceAuthor":   "Anthropic, PBC.",
	}), true)
	if err != nil || in == nil {
		t.Fatalf("parseSource: %v %+v", err, in)
	}
	if in.Visibility != "public" {
		t.Fatalf("公开 URL 默认应 public，got %q", in.Visibility)
	}
	if in.Path != "skills/pdf" {
		t.Fatalf("path normalized: %q", in.Path)
	}

	bad := []map[string]string{
		{"sourceProvider": "github", "sourceUrl": "http://example.com/x"},
		{"sourceProvider": "github", "sourceUrl": "https://user:pass@example.com/x"},
		{"sourceProvider": "github", "sourceUrl": "https://example.com/x", "sourceCommit": "abc"},
		{"sourceProvider": "github", "sourceUrl": "https://example.com/x", "sourcePath": "../etc/passwd"},
		{"sourceProvider": "unknown", "sourceUrl": "https://example.com/x"},
	}
	for _, values := range bad {
		if _, err := parseSource(mapGetter(values), true); err == nil {
			t.Fatalf("应拒绝非法来源: %+v", values)
		}
	}
}

func TestSourceVisibilityProjection(t *testing.T) {
	now := time.Now().UTC()
	w := &model.Work{ID: "wk", OwnerID: "owner"}
	url := "https://github.com/anthropics/skills"
	v := &model.WorkVersion{
		SourceType: "upload", SourceProvider: "github", SourceURL: &url, SourceRef: "main",
		SourceCommit: stringPtr("6e83444"), SourcePath: "skills/pdf", SourceAuthor: "Anthropic, PBC.",
		SourceRetrievedAt: &now,
	}
	owner := &auth.Actor{User: model.User{ID: "owner"}}
	anonymous := sourceView(nil, w, v, true)
	if anonymous.URL == nil || *anonymous.URL != url || anonymous.Private {
		t.Fatalf("公开来源应返回 URL: %+v", anonymous)
	}
	v.SourcePrivate = true
	anonymous = sourceView(nil, w, v, true)
	if anonymous.URL != nil || anonymous.Ref != nil || anonymous.Path != "" {
		t.Fatalf("私有来源不应暴露 URL/ref/path: %+v", anonymous)
	}
	if anonymous.Commit == nil || anonymous.Author == "" {
		t.Fatalf("私有来源仍应保留 commit/author: %+v", anonymous)
	}
	ownerView := sourceView(owner, w, v, true)
	if ownerView.URLVisibleToOwner == nil {
		t.Fatalf("owner 应看到私有 URL: %+v", ownerView)
	}
	meta := v.PublicSourceMeta()
	if _, ok := meta["url"]; ok {
		t.Fatalf("私有来源 manifest 不应包含 url: %+v", meta)
	}
	if meta["commit"] != "6e83444" {
		t.Fatalf("私有来源 manifest 应保留 commit: %+v", meta)
	}
}

func TestSourceManifestPublic(t *testing.T) {
	url := "https://example.com/repo"
	v := &model.WorkVersion{SourceType: "upload", SourceProvider: "github", SourceURL: &url,
		SourceCommit: stringPtr("abcdef1"), SourceAuthor: "Example"}
	meta := v.PublicSourceMeta()
	if meta["url"] != url || meta["provider"] != "github" || meta["commit"] != "abcdef1" {
		t.Fatalf("manifest source: %+v", meta)
	}
	if !strings.Contains(string(testJSON(meta)), "example.com") {
		t.Fatalf("manifest JSON 缺少 URL")
	}
}

func stringPtr(s string) *string { return &s }

func testJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
