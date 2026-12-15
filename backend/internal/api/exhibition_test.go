package api

import (
	"slices"
	"testing"
)

func TestMilestoneThresholds(t *testing.T) {
	if got := earnedMilestones(false, 0, 0, false); len(got) != 0 {
		t.Fatal(got)
	}
	if got := earnedMilestones(true, 99, 9, false); !slices.Equal(got, []string{"published", "thanked", "inspired"}) {
		t.Fatal(got)
	}
	if got := earnedMilestones(true, 100, 10, true); !slices.Equal(got, []string{"published", "thanked", "inspired", "featured", "creators_10", "thanks_100"}) {
		t.Fatal(got)
	}
}
