package api

import (
	"testing"
	"time"

	"yaji/internal/creation"
	"yaji/internal/model"
)

func TestImpactFirstPublicCredit(t *testing.T) {
	early := time.Date(2026, 12, 2, 23, 0, 0, 0, time.UTC)
	late := early.AddDate(0, 0, 10)
	a := catalogRow{WorkVersion: model.WorkVersion{ID: "ver_a", WorkID: "wk_a"}, Owner: "author"}
	b := catalogRow{WorkVersion: model.WorkVersion{ID: "ver_b", WorkID: "wk_b"}, Owner: "author"}
	sources := map[string]catalogRow{a.ID: a, b.ID: b}
	first := catalogRow{Owner: "reader", WorkVersion: model.WorkVersion{ID: "ver_1", WorkID: "story", PublishedAt: &early, Relations: []creation.Relation{{Kind: creation.CreatedWith, VersionID: a.ID}}}}
	later := catalogRow{Owner: "reader", WorkVersion: model.WorkVersion{ID: "ver_2", WorkID: "story", PublishedAt: &late, Relations: []creation.Relation{{Kind: creation.CreatedWith, VersionID: a.ID}, {Kind: creation.DerivedFrom, VersionID: b.ID}}}}
	events, people, works := impactCredits(sources, []catalogRow{first, later}, time.Time{})
	if len(events) != 2 || people != 1 || works != 1 {
		t.Fatal(events, people, works)
	}
	events, _, _ = impactCredits(sources, []catalogRow{first, later}, late)
	if len(events) != 1 || events[0].Source.WorkID != b.WorkID {
		t.Fatal(events)
	}
}

func TestImpactPageAndPreviewAreIndependent(t *testing.T) {
	// Several credits on page one can belong to the same new work.
	events := make([]impactEvent, 0, impactPageSize+2)
	for i := 0; i < impactPageSize; i++ {
		events = append(events, impactEvent{Kind: creation.InspiredBy, Day: "2026-12-06", Result: impactVersion{galleryEntry: galleryEntry{WorkID: "wk_recent"}}})
	}
	result := impactVersion{galleryEntry: galleryEntry{WorkID: "wk_story", VersionID: "ver_story"}}
	for _, source := range []string{"ver_2", "ver_1"} {
		events = append(events, impactEvent{Kind: creation.CreatedWith, Day: "2026-12-02", Source: impactVersion{galleryEntry: galleryEntry{VersionID: source}}, Result: result})
	}
	report := impactReport{Page: 2}
	report.setEvents(events)
	if report.Pages != 2 || len(report.Items) != 2 || report.Items[0].Source.VersionID != "ver_1" || len(report.credits) != 2 || report.credits[1].Result.WorkID != "wk_story" {
		t.Fatal(report)
	}
}
