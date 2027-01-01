package core

import "testing"

// A format listed in the profile's own formatItems is always synced. When it
// also sits in a group that is off by default, the editor must show it with
// the profile's formats (on), not inside the off group (off). In a group that
// is on by default it stays in the group, as before.
func TestProfileDetailData_FormatItemInOffGroupShowsWithProfile(t *testing.T) {
	ad := &AppData{
		CustomFormats: map[string]*TrashCF{
			"fi-off":  {TrashID: "fi-off", Name: "Profile format in off group", TrashScores: map[string]int{"default": 6}},
			"fi-on":   {TrashID: "fi-on", Name: "Profile format in on group", TrashScores: map[string]int{"default": 20}},
			"opt-off": {TrashID: "opt-off", Name: "Optional in off group", TrashScores: map[string]int{"default": 3}},
			"opt-on":  {TrashID: "opt-on", Name: "Optional in on group", TrashScores: map[string]int{"default": 4}},
			"only-fi": {TrashID: "only-fi", Name: "Profile format in no group", TrashScores: map[string]int{"default": 9}},
			"fi-all":  {TrashID: "fi-all", Name: "Profile format, all off", TrashScores: map[string]int{"default": 1}},
		},
		Profiles: []*TrashQualityProfile{{
			TrashID: "p1",
			Name:    "Test profile",
			FormatItems: map[string]string{
				"Profile format in off group": "fi-off",
				"Profile format in on group":  "fi-on",
				"Profile format in no group":  "only-fi",
				"Profile format, all off":     "fi-all",
			},
		}},
	}
	group := func(id, name, def string, cfs ...CFGroupEntry) *TrashCFGroup {
		g := &TrashCFGroup{Name: name, TrashID: id, Default: def, CustomFormats: cfs}
		g.QualityProfiles.Include = map[string]string{"Test profile": "p1"}
		return g
	}
	ad.CFGroups = []*TrashCFGroup{
		group("g-off", "[Test] Off", "",
			CFGroupEntry{Name: "Profile format in off group", TrashID: "fi-off", Required: true},
			CFGroupEntry{Name: "Optional in off group", TrashID: "opt-off"}),
		group("g-on", "[Test] On", "true",
			CFGroupEntry{Name: "Profile format in on group", TrashID: "fi-on", Required: true},
			CFGroupEntry{Name: "Optional in on group", TrashID: "opt-on"}),
		// Every format in this off group is a profile format, so the group
		// has nothing left to offer and is not shown.
		group("g-all", "[Test] All profile", "",
			CFGroupEntry{Name: "Profile format, all off", TrashID: "fi-all", Required: true}),
	}

	got := ProfileDetailData(ad, "p1")
	if got == nil {
		t.Fatal("no detail")
	}

	inProfile := map[string]int{}
	for _, rc := range got.FormatItemNames {
		inProfile[rc.TrashID] = rc.Score
	}
	for id, score := range map[string]int{"fi-off": 6, "only-fi": 9, "fi-all": 1} {
		s, ok := inProfile[id]
		if !ok {
			t.Errorf("%s missing from the profile's formats", id)
		} else if s != score {
			t.Errorf("%s score %d, want %d", id, s, score)
		}
	}
	if _, ok := inProfile["fi-on"]; ok {
		t.Errorf("fi-on is in an on group and should stay there, not in the profile's formats")
	}

	byName := map[string]CategoryCFGroup{}
	for _, g := range got.Groups {
		byName[g.Name] = g
	}
	if _, ok := byName["[Test] All profile"]; ok {
		t.Errorf("off group holding only profile formats should not be shown")
	}
	off, ok := byName["[Test] Off"]
	if !ok {
		t.Fatalf("off group missing: %+v", got.Groups)
	}
	if off.DefaultEnabled {
		t.Errorf("off group shown as on")
	}
	if len(off.CFs) != 1 || off.CFs[0].TrashID != "opt-off" {
		t.Errorf("off group should hold only opt-off, got %+v", off.CFs)
	}
	on, ok := byName["[Test] On"]
	if !ok {
		t.Fatalf("on group missing: %+v", got.Groups)
	}
	if len(on.CFs) != 2 {
		t.Errorf("on group should keep both formats, got %+v", on.CFs)
	}
}
