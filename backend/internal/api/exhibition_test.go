package api

import (
	"slices"
	"testing"
)

func TestMilestoneThresholds(t *testing.T) {
	if got := earnedMilestones(false, 0, false); len(got) != 0 {
		t.Fatal(got)
	}
	if got := earnedMilestones(true, 9, false); !slices.Equal(got, []string{"published", "inspired"}) {
		t.Fatal(got)
	}
	if got := earnedMilestones(true, 10, true); !slices.Equal(got, []string{"published", "inspired", "featured", "creators_10"}) {
		t.Fatal(got)
	}
}
