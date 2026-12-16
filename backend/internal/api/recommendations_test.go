package api

import (
	"reflect"
	"testing"

	"yaji/internal/creation"
	"yaji/internal/model"
)

func TestDiscoveryRanking(t *testing.T) {
	row := func(id, owner string, tags ...string) catalogRow {
		return catalogRow{WorkVersion: model.WorkVersion{ID: "ver_" + id, WorkID: id}, Owner: owner, Title: id, Tags: tags}
	}
	source := row("seed", "original", "城市")
	earlier := source
	earlier.ID = "ver_old"
	result := row("remix", "fourth")
	result.Relations = []creation.Relation{{Kind: creation.DerivedFrom, VersionID: earlier.ID}}
	dep := row("uses", "original")
	dep.Relations = []creation.Relation{{Kind: creation.DependsOn, VersionID: source.ID}}
	candidates := []catalogRow{source, row("a", "first", "城市"), row("b", "first"), row("c", "first"), row("d", "second", "城市"), row("e", "third", "城市"), result, dep, row("new", "stranger"), row("other", "stranger"), row("side", "first")}
	signals := []catalogRow{source, earlier}
	following := map[string]bool{"first": true}
	got := rankGallery(candidates, signals, following, "day")
	if len(got) != 6 || got[0].WorkID != "remix" || got[0].SourceTitle != "seed" || got[1].WorkID != "a" || got[2].Reason != "explore" || (got[2].WorkID != "new" && got[2].WorkID != "other") || got[3].WorkID != "d" || got[4].WorkID != "e" || got[5].WorkID != "b" {
		t.Fatal(got)
	}
	if !reflect.DeepEqual(got, rankGallery(candidates, signals, following, "day")) {
		t.Fatal("unstable ordering")
	}
	for _, test := range []struct{ rows, signals []catalogRow }{{candidates, nil}, {[]catalogRow{dep, result}, []catalogRow{source}}, {[]catalogRow{source}, signals}} {
		if got := rankGallery(test.rows, test.signals, nil, "day"); len(got) != 0 {
			t.Fatal(got)
		}
	}
	if got := rankGallery(candidates[1:4], nil, following, "day"); len(got) != 2 || got[0].Reason != "following" {
		t.Fatal(got)
	}
}

func TestAuthorDiscoveryNeedsTwoDistinctWorks(t *testing.T) {
	first := catalogRow{WorkVersion: model.WorkVersion{ID: "one", WorkID: "w1"}, Owner: "writer"}
	second := first
	second.ID = "two"
	other := first
	other.ID = "three"
	other.WorkID = "w3"
	rows := []catalogRow{other}
	if picks := rankGallery(rows, []catalogRow{first, second}, nil, "seed"); len(picks) != 0 {
		t.Fatal(picks)
	}
	second.WorkID = "w2"
	for _, follow := range []bool{false, true} {
		want := "creator"
		if follow {
			want = "following"
		}
		if picks := rankGallery(rows, []catalogRow{first, second}, map[string]bool{"writer": follow}, "seed"); len(picks) != 1 || picks[0].Reason != want {
			t.Fatal(picks)
		}
	}
}
