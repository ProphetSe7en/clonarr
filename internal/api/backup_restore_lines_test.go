package api

import (
	"reflect"
	"testing"

	"clonarr/internal/core"
)

// The preview of a restore with its sync rule lists the same lines in the
// same order however the plan happens to be ordered.
func TestPlanLinesSortedByName(t *testing.T) {
	plan := core.SyncPlan{
		CFActions: []core.CFAction{
			{Name: "Tier 02", Action: "update"},
			{Name: "HDR", Action: "create"},
			{Name: "DV", Action: "unchanged"},
		},
		ScoreActions: []core.ScoreAction{
			{CFName: "Tier 02", Action: "update", OldScore: 0, NewScore: 10},
			{CFName: "HDR", Action: "update", OldScore: 0, NewScore: -10000},
			{CFName: "DV", Action: "unchanged", OldScore: 5, NewScore: 5},
		},
	}
	want := []string{
		"Adds custom format HDR",
		"Updates custom format Tier 02",
		"HDR: 0 → -10000",
		"Tier 02: 0 → 10",
	}
	if got := planLines(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("planLines = %q, want %q", got, want)
	}
}
