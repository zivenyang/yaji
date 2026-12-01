package migrate

import (
	"testing"
	"time"

	"yaji/internal/workstate"
)

func TestPlanPrerelease(t *testing.T) {
	rows := []prereleaseRow{
		{ID: "v1", Semver: "1.0.0"},
		{ID: "v2", Semver: "v1.1.0-rc.1"},
		{ID: "v3", Semver: "v2.0.0-beta.2+build.1"},
		{ID: "v4", Semver: "not-semver"},
		{ID: "v5", Semver: "1.2.0-rc.1", Prerelease: true},
	}
	got := planPrerelease(rows)
	if len(got) != 2 || got[0] != "v2" || got[1] != "v3" {
		t.Fatalf("planPrerelease=%v，期望 [v2 v3]", got)
	}
}

func TestPlanDocSubtype(t *testing.T) {
	preview := "README.md"
	if subtype, ok := planDocSubtype(2, nil); !ok || subtype != "collection" {
		t.Fatalf("多文件无预览入口应回填 collection: %q %v", subtype, ok)
	}
	if _, ok := planDocSubtype(2, &preview); ok {
		t.Fatal("有预览入口不应回填 collection")
	}
	if _, ok := planDocSubtype(1, nil); ok {
		t.Fatal("单文件不应回填 collection")
	}
}

func strPtr(s string) *string { return &s }

func TestPlanSlugsGenerateDedupeAndLock(t *testing.T) {
	published := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	rows := []slugWorkRow{
		{ID: "wk_1", OwnerID: "usr_1", Title: "周报速写", FirstPublishedAt: &published},
		{ID: "wk_2", OwnerID: "usr_1", Title: "周报速写"},                             // 同 owner 重名 → -2
		{ID: "wk_3", OwnerID: "usr_2", Title: "周报速写"},                             // 不同 owner 不受影响
		{ID: "wk_4", OwnerID: "usr_1", Title: "AI 周报", Slug: strPtr("AI-Weekly")}, // 已有 slug 归一化
		{ID: "wk_5", OwnerID: "usr_1", Title: "!!!", Slug: nil},                   // 无法转写 → 兜底
	}
	taken := map[string]map[string]bool{"usr_1": {"ai-weekly": true}}
	assignments, warnings := planSlugs(rows, taken)
	if len(warnings) != 1 {
		t.Fatalf("期望 1 条兜底 warning，实际 %v", warnings)
	}
	byWork := map[string]slugAssignment{}
	for _, a := range assignments {
		byWork[a.WorkID] = a
	}
	a1, ok := byWork["wk_1"]
	if !ok || a1.Slug != "zhou-bao-su-xie" || !a1.Generated {
		t.Fatalf("wk_1 中文拼音 slug 不正确: %+v", a1)
	}
	if a1.LockedAt == nil || !a1.LockedAt.Equal(published) {
		t.Fatalf("wk_1 应写入首次发布时间为 slug_locked_at: %+v", a1.LockedAt)
	}
	a2, ok := byWork["wk_2"]
	if !ok || a2.Slug != "zhou-bao-su-xie-2" {
		t.Fatalf("同 owner 重名应加 -2 后缀: %+v", a2)
	}
	a3, ok := byWork["wk_3"]
	if !ok || a3.Slug != "zhou-bao-su-xie" {
		t.Fatalf("不同 owner 应得到相同 slug: %+v", a3)
	}
	a4, ok := byWork["wk_4"]
	if !ok || a4.Slug != "ai-weekly" || a4.Generated {
		t.Fatalf("已有 slug 应仅小写归一: %+v", a4)
	}
	a5, ok := byWork["wk_5"]
	if !ok || a5.Slug == "" || a5.Generated != true {
		t.Fatalf("无法转写标题应使用兜底 slug: %+v", a5)
	}
}

func TestPlanSlugsInvalidExistingWarns(t *testing.T) {
	rows := []slugWorkRow{{ID: "wk_bad", OwnerID: "usr_1", Title: "标题", Slug: strPtr("中文 slug")}}
	assignments, warnings := planSlugs(rows, map[string]map[string]bool{})
	if len(assignments) != 0 {
		t.Fatalf("非法已有 slug 不应静默改写: %+v", assignments)
	}
	if len(warnings) != 1 {
		t.Fatalf("应给出 1 条 warning，实际 %v", warnings)
	}
}

func TestPlanPointers(t *testing.T) {
	now := time.Now().UTC()
	mk := func(id, semver, status string, pre bool, at time.Time) workstate.VersionRef {
		return workstate.VersionRef{ID: id, WorkID: "wk_1", Semver: semver, Status: status, Prerelease: pre, PublishedAt: &at}
	}
	versions := map[string][]workstate.VersionRef{
		"wk_1": {
			mk("v100", "1.0.0", "published", false, now.Add(-3*time.Hour)),
			mk("v110rc", "1.1.0-rc.1", "published", true, now.Add(-2*time.Hour)),
			mk("v120", "1.2.0", "withdrawn", false, now.Add(-time.Hour)),
		},
		"wk_2": {mk("v200rc", "2.0.0-rc.1", "published", true, now)},
		"wk_3": {mk("v300", "3.0.0", "ready", false, now)},
		"wk_4": {},
	}
	works := []workPointerRow{
		{ID: "wk_1", DefaultVersionID: strPtr("v110rc"), LatestVersionID: nil}, // 错误指针需重算
		{ID: "wk_2"}, // 仅预发布：default 为空
		{ID: "wk_3", DefaultVersionID: strPtr("v300"), LatestVersionID: strPtr("v300")}, // 无 published：清空
		{ID: "wk_4", DefaultVersionID: strPtr("gone")},                                  // 指针失效：清空
	}
	changes := planPointers(works, versions)
	byWork := map[string]PointerChange{}
	for _, c := range changes {
		byWork[c.WorkID] = c
	}
	if c := byWork["wk_1"]; c.Default == nil || *c.Default != "v100" || c.Latest == nil || *c.Latest != "v110rc" {
		t.Fatalf("wk_1 指针不正确: %+v", c)
	}
	if c := byWork["wk_2"]; c.Default != nil || c.Latest == nil || *c.Latest != "v200rc" {
		t.Fatalf("仅预发布作品 default 应为空、latest 为预发布: %+v", c)
	}
	for _, id := range []string{"wk_3", "wk_4"} {
		c, ok := byWork[id]
		if !ok || c.Default != nil || c.Latest != nil {
			t.Fatalf("%s 应清空指针: %+v", id, c)
		}
	}
	// 已正确的作品不产生无意义写入。
	if changes := planPointers([]workPointerRow{{ID: "wk_x", DefaultVersionID: strPtr("v100"), LatestVersionID: strPtr("v110rc")}},
		map[string][]workstate.VersionRef{"wk_x": versions["wk_1"]}); len(changes) != 0 {
		t.Fatalf("已一致的指针不应重复写入: %+v", changes)
	}
}
