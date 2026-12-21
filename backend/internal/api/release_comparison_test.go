package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

func TestReleaseComparison(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	base := &model.WorkVersion{ID: "ver_a", FilesJSON: mustJSON([]model.FileMeta{{Path: "same", SHA256: a}, {Path: "changed", SHA256: b}, {Path: "old", SHA256: b}}), Requirements: []byte(`["one"]`), License: []byte(`{"kind":"custom","text":"ORIGINAL"}`), Relations: []creation.Relation{{Kind: creation.DependsOn, VersionID: "ver_secret"}}}
	next := &model.WorkVersion{ID: "ver_b", FilesJSON: mustJSON([]model.FileMeta{{Path: "same", SHA256: "sha256:" + strings.ToUpper(a)}, {Path: "changed", SHA256: a}, {Path: "new", SHA256: b}}), Requirements: []byte(`["two"]`), License: []byte(`{"kind":"custom","text":"REPLACEMENT"}`), Relations: []creation.Relation{{Kind: creation.DependsOn, VersionID: "ver_else"}}}
	diff, err := compareReleases(base, next)
	if err != nil || diff.Added.Count != 1 || diff.Added.Paths[0] != "new" || diff.Modified.Count != 1 || diff.Modified.Paths[0] != "changed" || diff.Removed.Count != 1 || diff.Removed.Paths[0] != "old" || !slices.Equal(diff.Changed, []string{"license", "requirements", "dependencies"}) {
		t.Fatal(diff, err)
	}
	data, _ := json.Marshal(diff)
	for _, term := range []string{"ORIGINAL", "REPLACEMENT", "ver_secret", "ver_else", a, b} {
		if strings.Contains(string(data), term) {
			t.Fatal(term)
		}
	}
	reverse, err := compareReleases(next, base)
	if err != nil || reverse.Added.Paths[0] != "old" || reverse.Removed.Paths[0] != "new" {
		t.Fatal(reverse, err)
	}
	next.FilesJSON = base.FilesJSON
	diff, err = compareReleases(base, next)
	if err != nil || len(diff.Changed) != 3 || diff.Added.Count+diff.Modified.Count+diff.Removed.Count != 0 {
		t.Fatal(diff, err)
	}
	for _, invalid := range [][]byte{nil, []byte("[]"), []byte("null"), []byte(`[{"path":"x"}]`), mustJSON([]model.FileMeta{{Path: "p", SHA256: a}, {Path: "p", SHA256: b}})} {
		next.FilesJSON = invalid
		if _, err := compareReleases(base, next); err == nil {
			t.Fatalf("accepted incomplete manifest %q", invalid)
		}
	}
	files := []model.FileMeta{}
	for i := 40; i > 0; i-- {
		files = append(files, model.FileMeta{Path: fmt.Sprintf("%02d.txt", i), SHA256: a})
	}
	next.FilesJSON = mustJSON(files)
	diff, err = compareReleases(base, next)
	if err != nil || diff.Added.Count != 40 || len(diff.Added.Paths) != 30 || diff.Added.Paths[0] != "01.txt" {
		t.Fatal(diff, err)
	}
}

func TestCompareReferencedLicense(t *testing.T) {
	const terms = "z/terms.md"
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	release := func(digest string) *model.WorkVersion {
		var files []model.FileMeta
		for i := 0; i < 32; i++ {
			files = append(files, model.FileMeta{Path: fmt.Sprintf("%02d.txt", i), SHA256: a})
		}
		if digest != "" {
			files = append(files, model.FileMeta{Path: terms, SHA256: digest})
		}
		return &model.WorkVersion{License: []byte(`{"kind":"custom","name":"使用约定","file":"z/terms.md"}`), FilesJSON: mustJSON(files)}
	}
	from := release(a)
	same, err := compareReleases(from, release("sha256:"+strings.ToUpper(a)))
	if err != nil || len(same.Changed) != 0 {
		t.Fatal(same, err)
	}
	to := release(b)
	var files []model.FileMeta
	if err := json.Unmarshal(to.FilesJSON, &files); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		files[i].SHA256 = b
	}
	to.FilesJSON = mustJSON(files)
	diff, err := compareReleases(from, to)
	if err != nil || !slices.Equal(diff.Changed, []string{"license"}) || diff.Modified.Count != 33 || slices.Contains(diff.Modified.Paths, terms) {
		t.Fatal(diff, err)
	}
	for _, pair := range [][2]*model.WorkVersion{{from, release("")}, {release(""), from}, {release(""), release("")}} {
		result, err := compareReleases(pair[0], pair[1])
		apiErr := httpx.AsAPIError(err)
		if result != nil || apiErr == nil || apiErr.Code != "invalid_artifact" || apiErr.Details["reason"] != "license_file_unavailable" {
			t.Fatal(result, err)
		}
	}
}
