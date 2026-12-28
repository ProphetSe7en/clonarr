package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Sandbox edits on a TRaSH profile: off becomes an opt-out, added an opt-in,
// changed scores overrides, the minimum score an override.
func TestApplySandboxEditsOnATrashProfile(t *testing.T) {
	min := 50
	got := ApplySandboxEdits(AutoSyncRule{ProfileSource: "trash", TrashProfileID: "p1"}, SandboxEdits{
		Excluded: []string{"cf-a"},
		Added:    []string{"cf-b", "custom:1"},
		Scores:   map[string]int{"cf-b": 300, "cf-c": -10, "cf-a": 5},
		MinScore: &min,
	})
	if !reflect.DeepEqual(got.ExcludedCFs, []string{"cf-a"}) {
		t.Errorf("excluded: %v", got.ExcludedCFs)
	}
	if !reflect.DeepEqual(got.SelectedCFs, []string{"cf-b", "custom:1"}) {
		t.Errorf("selected: %v", got.SelectedCFs)
	}
	if !reflect.DeepEqual(got.ScoreOverrides, map[string]int{"cf-b": 300, "cf-c": -10}) {
		t.Errorf("scores (an excluded format keeps none): %v", got.ScoreOverrides)
	}
	if got.Overrides == nil || got.Overrides.MinFormatScore == nil || *got.Overrides.MinFormatScore != 50 {
		t.Errorf("min score: %+v", got.Overrides)
	}
}

// On a sync rule: switching off one of its opt-ins drops the opt-in and opts
// out (it may also be a guide default), adding one of its opt-outs lifts it,
// and the rule itself is left as it was.
func TestApplySandboxEditsOnASyncRule(t *testing.T) {
	cutoff := 1000
	rule := AutoSyncRule{
		TrashProfileID: "p1",
		SelectedCFs:    []string{"cf-x", "cf-y"},
		ExcludedCFs:    []string{"cf-z"},
		ScoreOverrides: map[string]int{"cf-x": 10, "cf-y": 20},
		Overrides:      &SyncOverrides{CutoffFormatScore: &cutoff},
	}
	got := ApplySandboxEdits(rule, SandboxEdits{
		Excluded: []string{"cf-x"},
		Added:    []string{"cf-z"},
		Scores:   map[string]int{"cf-y": 25},
	})
	if !reflect.DeepEqual(got.SelectedCFs, []string{"cf-y", "cf-z"}) {
		t.Errorf("selected: %v", got.SelectedCFs)
	}
	if !reflect.DeepEqual(got.ExcludedCFs, []string{"cf-x"}) {
		t.Errorf("excluded: %v", got.ExcludedCFs)
	}
	if !reflect.DeepEqual(got.ScoreOverrides, map[string]int{"cf-y": 25}) {
		t.Errorf("scores: %v", got.ScoreOverrides)
	}
	if got.Overrides == rule.Overrides || got.Overrides.CutoffFormatScore == nil || got.Overrides.MinFormatScore != nil {
		t.Errorf("overrides: %+v", got.Overrides)
	}
	if !reflect.DeepEqual(rule.SelectedCFs, []string{"cf-x", "cf-y"}) || !reflect.DeepEqual(rule.ExcludedCFs, []string{"cf-z"}) ||
		!reflect.DeepEqual(rule.ScoreOverrides, map[string]int{"cf-x": 10, "cf-y": 20}) {
		t.Errorf("the rule was changed: %+v", rule)
	}
}

// The edited rule exports as a sync-rule file that bundles the custom format
// it uses and passes the import check.
func TestSandboxEditsExportAndImport(t *testing.T) {
	edited := ApplySandboxEdits(AutoSyncRule{ProfileSource: "trash", TrashProfileID: "p1"}, SandboxEdits{
		Added:  []string{"custom:1"},
		Scores: map[string]int{"custom:1": 500},
	})
	custom := map[string]CustomCF{"custom:1": {ID: "custom:1", Name: "My Edition", AppType: "radarr", ArrID: 7}}
	exp := BuildSyncRuleExport(&edited, "radarr", "HD Bluray + WEB", "t", custom, nil)
	if len(exp.CustomFormats) != 1 || exp.CustomFormats[0].ArrID != 0 {
		t.Fatalf("bundled: %+v", exp.CustomFormats)
	}
	data, err := json.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ValidateSyncRuleImport(data, "radarr")
	if err != nil {
		t.Fatal(err)
	}
	if back.BaseProfile.TrashID != "p1" || back.Rule.ScoreOverrides["custom:1"] != 500 {
		t.Errorf("read back: %+v", back)
	}
}
