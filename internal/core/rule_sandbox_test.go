package core

import (
	"encoding/json"
	"reflect"
	"strings"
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

func TestBuildExportProfile(t *testing.T) {
	base := ProfileBase{Name: "Base", UpgradeAllowed: true, Cutoff: "WEB 1080p", CutoffScore: 10000, MinFormatScore: 0, Language: "Original",
		Qualities: []QualityItem{{Name: "WEB 1080p", Allowed: true, Items: []string{"WEBDL-1080p", "WEBRip-1080p"}}, {Name: "HDTV-1080p", Allowed: true}}}
	off, min := false, 50
	rule := &AutoSyncRule{QualityOverrides: map[string]bool{"HDTV-1080p": false}, Overrides: &SyncOverrides{UpgradeAllowed: &off}}
	known := map[string]string{"t1": "One", "custom:c1": "Mine"}
	name := func(id string) (string, bool) { n, ok := known[id]; return n, ok }
	p := BuildExportProfile(base, rule, &min, []ScoredFormat{{ID: "t1", Score: 100}, {ID: "custom:c1", Score: -5}, {ID: "gone", Score: 1}, {ID: "", Score: 2}}, name)
	if p.Name != "Base" || p.UpgradeAllowed || p.MinFormatScore != 50 || p.Cutoff != "WEB 1080p" || p.CutoffScore != 10000 {
		t.Fatalf("settings: %+v", p)
	}
	if len(p.Qualities) != 2 || p.Qualities[1].Allowed || !p.Qualities[0].Allowed {
		t.Errorf("qualities: %+v", p.Qualities)
	}
	if len(p.FormatItems) != 2 || p.FormatItems["t1"] != 100 || p.FormatItems["custom:c1"] != -5 || p.FormatNames["custom:c1"] != "Mine" {
		t.Errorf("formats: %v %v", p.FormatItems, p.FormatNames)
	}
	base.Qualities[0].Items[0] = "changed"
	if p.Qualities[0].Items[0] == "changed" {
		t.Error("the profile shares qualities with its base")
	}
	if err := ValidateExportProfile(p); err != nil {
		t.Errorf("valid profile refused: %v", err)
	}
}

func TestImportedProfileFromExport(t *testing.T) {
	p := &ExportProfile{Name: "Shared", MinFormatScore: 7, Qualities: []QualityItem{{Name: "WEB 1080p", Allowed: true}},
		FormatItems: map[string]int{"t1": 100, "custom:theirs": -5, "custom:skipped": 3, "unknown": 9},
		FormatNames: map[string]string{"t1": "One", "custom:theirs": "Mine", "unknown": "Not here"}}
	known := func(id string) bool { return id == "t1" || id == "custom:local" }
	prof, dropped := ImportedProfileFromExport(p, "sonarr", map[string]string{"custom:theirs": "custom:local"}, known)
	if prof.AppType != "sonarr" || prof.MinFormatScore != 7 || len(prof.Qualities) != 1 {
		t.Fatalf("profile: %+v", prof)
	}
	if len(prof.FormatItems) != 2 || prof.FormatItems["t1"] != 100 || prof.FormatItems["custom:local"] != -5 || prof.FormatComments["custom:local"] != "Mine" {
		t.Errorf("formats: %v %v", prof.FormatItems, prof.FormatComments)
	}
	if len(dropped) != 2 || dropped[0] != "custom:skipped" || dropped[1] != "Not here" {
		t.Errorf("dropped: %v", dropped)
	}
}

func TestValidateExportProfile(t *testing.T) {
	ok := ExportProfile{Name: "x", Qualities: []QualityItem{{Name: "q"}}, FormatItems: map[string]int{"t": 1}}
	cases := map[string]func(p *ExportProfile){
		"no name":      func(p *ExportProfile) { p.Name = " " },
		"no formats":   func(p *ExportProfile) { p.FormatItems = nil },
		"no qualities": func(p *ExportProfile) { p.Qualities = nil },
		"long name":    func(p *ExportProfile) { p.Name = strings.Repeat("a", 201) },
	}
	for name, change := range cases {
		p := ok
		change(&p)
		if ValidateExportProfile(&p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if ValidateExportProfile(nil) == nil {
		t.Error("nil accepted")
	}
}

func TestSyncRuleExportCarriesProfile(t *testing.T) {
	exp := BuildSyncRuleExport(&AutoSyncRule{ProfileSource: "imported"}, "radarr", "Mine", "test", nil, nil)
	exp.Profile = &ExportProfile{Name: "Mine", Qualities: []QualityItem{{Name: "q", Allowed: true}}, FormatItems: map[string]int{"custom:a": 5}}
	AddProfileCustomFormats(&exp, map[string]CustomCF{"custom:a": {ID: "custom:a", Name: "A", ArrID: 9, SourceInstance: "x"}})
	if len(exp.CustomFormats) != 1 || exp.CustomFormats[0].ArrID != 0 || exp.CustomFormats[0].SourceInstance != "" {
		t.Fatalf("bundled: %+v", exp.CustomFormats)
	}
	AddProfileCustomFormats(&exp, map[string]CustomCF{"custom:a": {ID: "custom:a", Name: "A"}})
	if len(exp.CustomFormats) != 1 {
		t.Error("bundled twice")
	}
	data, err := json.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ValidateSyncRuleImport(data, "radarr")
	if err != nil || got.Profile == nil || got.Profile.FormatItems["custom:a"] != 5 || got.BaseProfile.TrashID != "" {
		t.Fatalf("read back: %v %+v", err, got)
	}
}
