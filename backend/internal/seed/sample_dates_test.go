package seed

import (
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
