package seed

import (
	"strings"
	"testing"
	"time"

	"yaji/internal/model"
)

func TestSampleWorksUsePastTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	users := map[string]model.User{
		"linjian":  {ID: "usr_linjian"},
		"mingjing": {ID: "usr_mingjing"},
	}
	for _, work := range sampleWorks(users, now) {
		for _, v := range work.Versions {
			if v.PublishedAt.After(now) {
				t.Fatalf("样例 %s %s 的 publishedAt=%s 在未来（now=%s）", work.Title, v.Semver, v.PublishedAt, now)
			}
		}
	}
}

func TestWeeklyExampleMatchesActualSkill(t *testing.T) {
	for _, work := range sampleWorks(map[string]model.User{}, time.Now()) {
		if work.Slug != "weekly-notes" {
			continue
		}
		for _, v := range work.Versions {
			if v.Semver != "v1.2.0" {
				continue
			}
			files := map[string]string{}
			for _, f := range v.Files {
				files[f.Path] = string(f.Data)
			}
			for _, key := range []string{"进展", "负责人", "下周计划", "风险"} {
				for _, text := range []string{v.Creation.Capability.Output, v.Creation.Showcase.Examples[0].After, files["references/format.md"]} {
					if !strings.Contains(text, key) {
						t.Fatalf("%s 缺少 %s", text, key)
					}
				}
			}
			if !strings.Contains(files["SKILL.md"], "references/checklist.md") || !strings.Contains(files["references/checklist.md"], "待确认") {
				t.Fatal("缺少缺项处理")
			}
			return
		}
	}
	t.Fatal("未找到周报验收固定版本")
}
