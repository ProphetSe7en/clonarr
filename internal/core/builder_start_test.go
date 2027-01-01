package core

import (
	"reflect"
	"testing"
)

func builderStartAppData() *AppData {
	ad := builderTestAppData()
	ad.CustomFormats["cf1"].TrashScores = map[string]int{"default": 100, "sqp": 150}
	ad.CustomFormats["cf2"].TrashScores = map[string]int{"default": 50}
	ad.CustomFormats["cf3"].TrashScores = map[string]int{"default": 10}
	ad.CustomFormats["cf4"].TrashScores = map[string]int{"default": -5}
	// cf2 also sits in a group while being a formatItem, as a few guide
	// profiles have it.
	ad.Profiles = []*TrashQualityProfile{{
		TrashID: "tp1", Name: "Guide One", TrashScoreSet: "sqp",
		UpgradeAllowed: true, Cutoff: "Bluray-1080p", CutoffFormatScore: 1000, MinUpgradeFormatScore: 1,
		Items:            []QualityItem{{Name: "Bluray-1080p", Allowed: true}},
		FormatItems:      map[string]string{"One": "cf1", "Two": "cf2"},
		FormatItemsOrder: []string{"Two", "One"},
		TrashDescription: "desc", TrashURL: "u", Group: 4,
	}}
	ad.CFGroups[0].QualityProfiles.Include = map[string]string{"Guide One": "tp1"} // Group A, default on
	ad.CFGroups[1].QualityProfiles.Include = map[string]string{"Guide One": "tp1"} // Group B, default off
	return ad
}

func TestBuilderStartFromTrash(t *testing.T) {
	ad := builderStartAppData()
	p, err := BuilderStartFromTrash(ad, "radarr", "tp1")
	if err != nil {
		t.Fatal(err)
	}
	// On: formatItems + the default-on group's required/default formats,
	// the same set sync uses. cf4 is in a default-off group: not on.
	wantItems := map[string]int{"cf1": 150, "cf2": 50, "cf3": 10}
	if !reflect.DeepEqual(p.FormatItems, wantItems) {
		t.Errorf("FormatItems = %v, want %v", p.FormatItems, wantItems)
	}
	if got := ComputeTrashDefaults(ad.Profiles[0], ad); len(got) != len(p.FormatItems) {
		t.Errorf("on set differs from sync defaults: %v", got)
	}
	wantRoles := map[string]CFRole{
		"cf1": {Role: BuilderRoleFormatItem},
		"cf2": {Role: BuilderRoleFormatItem}, // formatItem and in a group: formatItem wins
		"cf3": {Role: BuilderRoleGroup, Group: bpGroupA, Default: true},
		"cf4": {Role: BuilderRoleGroup, Group: bpGroupB},
	}
	if !reflect.DeepEqual(p.Builder.Roles, wantRoles) {
		t.Errorf("Roles = %+v\nwant %+v", p.Builder.Roles, wantRoles)
	}
	wantGroups := map[string]GroupRole{bpGroupA: {Included: true, Default: true}, bpGroupB: {Included: true}}
	if !reflect.DeepEqual(p.Builder.Groups, wantGroups) {
		t.Errorf("Groups = %+v", p.Builder.Groups)
	}
	if !reflect.DeepEqual(p.Builder.FormatItemsOrder, []string{"cf2", "cf1"}) {
		t.Errorf("order = %v", p.Builder.FormatItemsOrder)
	}
	if p.ID != "" || p.Builder.StartedFrom != "trash:tp1" || p.TrashProfileID != "tp1" || p.Builder.Guide.TrashID != "" {
		t.Errorf("identity: id %q from %q trashProfileId %q guide id %q", p.ID, p.Builder.StartedFrom, p.TrashProfileID, p.Builder.Guide.TrashID)
	}
	if p.ScoreSet != "sqp" || p.Cutoff != "Bluray-1080p" || p.CutoffScore != 1000 || p.Builder.Guide.Group != 4 {
		t.Errorf("settings not copied: %+v", p)
	}
	if err := ValidateBuilder(&p); err != nil {
		t.Errorf("start profile does not validate: %v", err)
	}
	if _, err := BuilderStartFromTrash(ad, "radarr", "nope"); err == nil {
		t.Error("unknown profile must fail")
	}
}

func TestBuilderStartFromProfile_CopiesAndDoesNotShare(t *testing.T) {
	ad := builderStartAppData()
	stored := ImportedProfile{ID: "p1", Source: "custom", FormatItems: map[string]int{"cf1": 1},
		Builder: &BuilderData{Roles: map[string]CFRole{"cf1": {Role: BuilderRoleFormatItem}}}}
	got := BuilderStartFromProfile(ad, stored)
	got.FormatItems["cf9"] = 9
	got.Builder.Roles["cf9"] = CFRole{Role: BuilderRoleFormatItem}
	if len(stored.FormatItems) != 1 || len(stored.Builder.Roles) != 1 {
		t.Fatal("editing the start copy changed the stored profile")
	}

	imported := ImportedProfile{ID: "p2", Source: "import", FormatItems: map[string]int{"cf1": 1, "cf4": 2}}
	b := BuilderStartFromProfile(ad, imported).Builder
	if b.StartedFrom != "imported:p2" || b.Roles["cf4"].Role != BuilderRoleFormatItem {
		t.Fatalf("imported profile block = %+v", b)
	}
}
