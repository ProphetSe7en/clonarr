package api

import (
	"clonarr/internal/core"
	"testing"
)

// A rule stored with repeated ids and the same rule without them are the
// same rule, so dropping repeats on save does not light up "unsynced".
func TestAutoSyncRuleEquivalent_IgnoresRepeatedIDs(t *testing.T) {
	a := core.AutoSyncRule{ID: "r", SelectedCFs: []string{"x", "y", "x"}, ExcludedCFs: []string{"z", "z"}}
	b := core.AutoSyncRule{ID: "r", SelectedCFs: []string{"x", "y"}, ExcludedCFs: []string{"z"}}
	if !autoSyncRuleEquivalent(a, b) {
		t.Fatal("repeats alone must not count as a change")
	}
	b.SelectedCFs = []string{"x"}
	if autoSyncRuleEquivalent(a, b) {
		t.Fatal("a real change must still count")
	}
}
