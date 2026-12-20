package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
	"yaji/internal/creation"
	"yaji/internal/model"
)

func TestSameHTTPOriginCanonicalizesBrowserOrigin(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://YAJI.example:443", "https://yaji.example"},
		{"http://YAJI.example:80/", "http://yaji.example"},
		{"https://[2001:DB8::1]:443", "https://[2001:db8::1]"},
		{"https://yaji.example:0", "https://yaji.example:0"},
	} {
		if !sameHTTPOrigin(pair[0], pair[1]) {
			t.Errorf("sameHTTPOrigin(%q, %q) = false", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"https://yaji.example.evil", "https://yaji.example"},
		{"https://yaji.example/path", "https://yaji.example"},
		{"https://user@yaji.example", "https://yaji.example"},
		{"https://yaji.example/?q=1", "https://yaji.example"},
		{"https://yaji.example:65536", "https://yaji.example:65536"},
	} {
		if sameHTTPOrigin(pair[0], pair[1]) {
			t.Errorf("sameHTTPOrigin(%q, %q) = true", pair[0], pair[1])
		}
	}
}

func TestReusePreviewProjection(t *testing.T) {
	source := catalogRow{
		WorkVersion: model.WorkVersion{
			ID: "ver_ref", WorkID: "wk_ref", Semver: "1.1.0",
			License: json.RawMessage(`{"kind":"custom","name":"仅供参考","text":"private license text","file":"private.md"}`),
			Profile: creation.Profile{Showcase: &creation.Showcase{Examples: []creation.Example{{Label: "研发", Before: "private", After: "private"}}}},
		},
		Title: "一份周报", Author: "作者甲", Owner: "usr_author",
	}
	method := catalogRow{
		WorkVersion: model.WorkVersion{
			ID: "ver_method", WorkID: "wk_method", Semver: "1.2.0",
			License: json.RawMessage(`{"kind":"spdx","id":"MIT","name":"MIT License","url":"https://private.example"}`),
			Profile: creation.Profile{Capability: &creation.Capability{Task: "整理周报", Input: "日志", Output: "摘要", Usage: "private instructions"}},
		},
		Title: "制作方法", Author: "作者乙", Owner: "usr_maker", Environment: "offline",
	}
	n := 1
	ref := creation.Reuse{Origin: "https://example.org", WorkID: source.WorkID, VersionID: source.ID, MethodVersionID: method.ID, Position: creation.Position{ExampleNumber: &n}}
	selection := resolvedReuse{Source: source, Method: method, Dependencies: dependencySet{MissingOptional: 1}}
	p := selection.preview(ref)
	if !p.CanReuse || p.MissingOptional != 1 || len(p.Credits) != 2 || p.Credits[0].AuthorID != source.Owner || p.Credits[0].ExampleLabel != "研发" ||
		p.Credits[0].License.Name != "仅供参考" || p.Credits[1].AuthorID != method.Owner || p.Credits[1].ExampleNumber != nil || p.Credits[1].License.ID != "MIT" ||
		p.Method.License != p.Credits[1].License || p.Method.Environment != "offline" {
		t.Fatalf("bad projection: %+v", p)
	}
	data, err := json.Marshal(p)
	if err != nil || strings.Contains(string(data), "private") || !strings.Contains(string(data), `"task":"整理周报"`) {
		t.Fatalf("unexpected data: %s, %v", data, err)
	}
	selection.Dependencies.MissingRequired = 1
	if blocked := selection.preview(ref); blocked.CanReuse || blocked.MissingRequired != 1 {
		t.Fatal(blocked)
	}
}

func TestReusePreviewRejectsInvalidPinsBeforeRead(t *testing.T) {
	s := Server{Cfg: &config.Config{PublicOrigin: "https://example.org"}}
	const base = "https://example.org/preview?origin=https%3A%2F%2Fexample.org&methodVersionId=ver_method"
	withBody := httptest.NewRequest(http.MethodGet, base, strings.NewReader(`{"brief":"confidential"}`))
	w := httptest.NewRecorder()
	s.handleReusePreview(w, withBody)
	if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "confidential") {
		t.Fatalf("unexpected response to body: %d %s", w.Code, w.Body.String())
	}
	for _, query := range []string{base + "&part=0", base + "&part=1&exampleNumber=1", base + "&part=bad", base + "&brief=confidential", base + "&origin=https%3A%2F%2Fother.example", base + "&exampleNumber=%zz", strings.Replace(base, "example.org&", "other.example&", 1)} {
		r := httptest.NewRequest(http.MethodGet, query, nil)
		r.SetPathValue("workId", "wk_ref")
		r.SetPathValue("versionId", "ver_ref")
		w := httptest.NewRecorder()
		s.handleReusePreview(w, r)
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "confidential") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("rejected pin %s: %d %s", query, w.Code, w.Body.String())
		}
	}
}
