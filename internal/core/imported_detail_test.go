package core

import "testing"

// An imported profile syncs exactly its own formats. The editor view built for
// it must therefore show a format as on only when the profile has it, never as
// required, and a group as on only when it holds one of the profile's
// formats, whatever the guide's group and format flags say.
func TestImportedProfileDetailData_FollowsProfileNotGuideFlags(t *testing.T) {
	yes := true
	ad := &AppData{
		CustomFormats: map[string]*TrashCF{
			"req":   {TrashID: "req", Name: "Required in guide", TrashScores: map[string]int{"default": 100}},
			"def":   {TrashID: "def", Name: "Default in guide", TrashScores: map[string]int{"default": 50}},
			"opt":   {TrashID: "opt", Name: "Optional in guide", TrashScores: map[string]int{"default": 10}},
			"other": {TrashID: "other", Name: "Other group", TrashScores: map[string]int{"default": 75}},
			"lone":  {TrashID: "lone", Name: "In no group", TrashScores: map[string]int{"default": 5}},
		},
		CFGroups: []*TrashCFGroup{
			{Name: "[Test] Mixed", TrashID: "g1", Default: "true", CustomFormats: []CFGroupEntry{
				{Name: "Required in guide", TrashID: "req", Required: true},
				{Name: "Default in guide", TrashID: "def", Default: &yes},
				{Name: "Optional in guide", TrashID: "opt"},
			}},
			{Name: "[Test] Untouched", TrashID: "g2", Default: "true", CustomFormats: []CFGroupEntry{
				{Name: "Other group", TrashID: "other", Required: true},
			}},
		},
	}
	// The profile has the guide-optional format and a format in no group, but
	// not the guide's required or default-on ones.
	imp := &ImportedProfile{
		Name:        "Imported",
		AppType:     "sonarr",
		FormatItems: map[string]int{"opt": 42, "lone": 7},
	}

	got := ImportedProfileDetailData(ad, imp)
	if got == nil {
		t.Fatal("no detail")
	}
	byName := map[string]CategoryCFGroup{}
	for _, g := range got.Groups {
		byName[g.Name] = g
	}
	if _, ok := byName["[Test] Untouched"]; ok {
		t.Errorf("group with none of the profile's formats is offered; without a trashProfileId only groups holding a profile format are")
	}
	g1, ok := byName["[Test] Mixed"]
	if !ok {
		t.Fatalf("group holding a profile format missing: %+v", got.Groups)
	}
	if !g1.DefaultEnabled {
		t.Errorf("group holding a profile format should be on")
	}
	want := map[string]bool{"req": false, "def": false, "opt": true}
	for _, cf := range g1.CFs {
		if cf.Required {
			t.Errorf("%s shown as required; an imported profile has no required formats", cf.TrashID)
		}
		if cf.Default != want[cf.TrashID] {
			t.Errorf("%s on=%v, want %v (on only when the profile has it)", cf.TrashID, cf.Default, want[cf.TrashID])
		}
		if cf.TrashID == "opt" && cf.Score != 42 {
			t.Errorf("opt score %d, want the profile's 42", cf.Score)
		}
	}
	if len(got.FormatItemNames) != 1 || got.FormatItemNames[0].TrashID != "lone" {
		t.Errorf("format in no group should be listed on its own: %+v", got.FormatItemNames)
	}
}

// With a trashProfileId the guide groups that include that TRaSH profile are
// offered, but one that holds none of the imported profile's formats starts
// off, so the editor does not send its formats along.
func TestImportedProfileDetailData_TrashBackedGroupsStartOffWithoutProfileFormats(t *testing.T) {
	ad := &AppData{
		CustomFormats: map[string]*TrashCF{
			"a": {TrashID: "a", Name: "A", TrashScores: map[string]int{"default": 1}},
			"b": {TrashID: "b", Name: "B", TrashScores: map[string]int{"default": 2}},
		},
		CFGroups: []*TrashCFGroup{
			{Name: "[Test] Has A", TrashID: "g1", Default: "true", CustomFormats: []CFGroupEntry{{Name: "A", TrashID: "a", Required: true}}},
			{Name: "[Test] Has B", TrashID: "g2", Default: "true", CustomFormats: []CFGroupEntry{{Name: "B", TrashID: "b", Required: true}}},
		},
	}
	for _, g := range ad.CFGroups {
		g.QualityProfiles.Include = map[string]string{"Guide profile": "tp"}
	}
	imp := &ImportedProfile{Name: "Imported", AppType: "sonarr", TrashProfileID: "tp", FormatItems: map[string]int{"a": 9}}

	got := ImportedProfileDetailData(ad, imp)
	on := map[string]bool{}
	for _, g := range got.Groups {
		on[g.Name] = g.DefaultEnabled
	}
	if len(on) != 2 {
		t.Fatalf("both included groups should be offered: %+v", on)
	}
	if !on["[Test] Has A"] || on["[Test] Has B"] {
		t.Errorf("group on state = %+v, want only the group holding a profile format on", on)
	}
}
