package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

const (
	bpGroupA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bpGroupB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func builderTestAppData() *AppData {
	return &AppData{
		CustomFormats: map[string]*TrashCF{
			"cf1": {TrashID: "cf1", Name: "One"},
			"cf2": {TrashID: "cf2", Name: "Two"},
			"cf3": {TrashID: "cf3", Name: "Three"},
			"cf4": {TrashID: "cf4", Name: "Four"},
		},
		CFGroups: []*TrashCFGroup{
			{
				Name: "Group A", TrashID: bpGroupA, Default: "true",
				CustomFormats: []CFGroupEntry{
					{Name: "Two", TrashID: "cf2", Required: true},
					{Name: "Three", TrashID: "cf3", Default: boolPtr(true)},
				},
			},
			{
				Name: "Group B", TrashID: bpGroupB,
				CustomFormats: []CFGroupEntry{
					{Name: "Four", TrashID: "cf4"},
				},
			},
		},
	}
}

func TestValidateBuilder(t *testing.T) {
	quals := []QualityItem{{Name: "Bluray-1080p", Allowed: true}, {Name: "HDTV-720p", Allowed: false}}
	cases := []struct {
		name    string
		p       ImportedProfile
		wantErr string
	}{
		{"no block", ImportedProfile{Cutoff: "HDTV-720p", Qualities: quals}, ""},
		{"valid", ImportedProfile{Cutoff: "Bluray-1080p", Qualities: quals, Builder: &BuilderData{
			Roles: map[string]CFRole{
				"cf1": {Role: BuilderRoleFormatItem},
				"cf2": {Role: BuilderRoleGroup, Group: bpGroupA, Required: true},
			},
			Groups: map[string]GroupRole{bpGroupA: {Included: true}},
			Guide:  &GuideMeta{TrashID: strings.Repeat("0", 32)},
		}}, ""},
		{"unknown role", ImportedProfile{Builder: &BuilderData{Roles: map[string]CFRole{"cf1": {Role: "x"}}}}, "unknown role"},
		{"group role without group", ImportedProfile{Builder: &BuilderData{Roles: map[string]CFRole{"cf1": {Role: BuilderRoleGroup}}}}, "names no group"},
		{"formatItem with group fields", ImportedProfile{Builder: &BuilderData{Roles: map[string]CFRole{"cf1": {Role: BuilderRoleFormatItem, Required: true}}}}, "cannot also"},
		{"bad trash_id", ImportedProfile{Builder: &BuilderData{Guide: &GuideMeta{TrashID: "ABC"}}}, "32 lowercase hex"},
		{"cutoff not allowed", ImportedProfile{Cutoff: "HDTV-720p", Qualities: quals, Builder: &BuilderData{}}, "not an allowed quality"},
		{"cutoff missing", ImportedProfile{Cutoff: "Remux-2160p", Qualities: quals, Builder: &BuilderData{}}, "not an allowed quality"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateBuilder(&c.p)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}

func TestMergeProfileUpdate_KeepsWhatTheBuilderDoesNotEdit(t *testing.T) {
	block := &BuilderData{StartedFrom: "trash:x"}
	existing := ImportedProfile{
		ID: "p1", AppType: "radarr", Source: "import", ImportedAt: "2026-01-01T00:00:00Z",
		QualityType: "movie", ResetUnmatchedScores: true, ResetExcept: []string{"Keep"},
		Builder: block,
	}
	incoming := ImportedProfile{
		ID: "other", AppType: "sonarr", Source: "custom", Name: "New name",
		FormatItems: map[string]int{"cf1": 10},
	}
	got := MergeProfileUpdate(existing, incoming)
	if got.ID != "p1" || got.AppType != "radarr" || got.Source != "import" || got.ImportedAt != existing.ImportedAt {
		t.Fatalf("identity fields not kept: %+v", got)
	}
	if got.QualityType != "movie" || !got.ResetUnmatchedScores || !reflect.DeepEqual(got.ResetExcept, []string{"Keep"}) {
		t.Fatalf("import settings not kept: %+v", got)
	}
	if got.Builder != block {
		t.Fatalf("builder block dropped by a save without one")
	}
	if got.Name != "New name" || got.FormatItems["cf1"] != 10 {
		t.Fatalf("edited fields not taken: %+v", got)
	}

	newBlock := &BuilderData{StartedFrom: "file"}
	incoming.Builder = newBlock
	if got := MergeProfileUpdate(existing, incoming); got.Builder != newBlock {
		t.Fatalf("a save with a builder block must replace the stored one")
	}

	// A profile saved before Source existed keeps what the save says.
	existing.Source = ""
	if got := MergeProfileUpdate(existing, incoming); got.Source != "custom" {
		t.Fatalf("Source = %q, want custom", got.Source)
	}
}

func TestBuilderFromLegacy(t *testing.T) {
	p := &ImportedProfile{
		TrashProfileID:   "tp1",
		FormatItems:      map[string]int{"cf1": 100, "cf2": 50, "cf3": 10, "cf9": 5},
		FormatItemCFs:    map[string]bool{"cf1": true},
		EnabledGroups:    map[string]bool{bpGroupA: true, bpGroupB: false},
		CfStateOverrides: map[string]string{"cf2": "optional"},
		DefaultOnCFs:     []string{"cf2"},
		TrashDescription: "Desc",
		GroupNum:         3,
	}
	b := BuilderFromLegacy(p, builderTestAppData())

	if b.StartedFrom != "trash:tp1" {
		t.Errorf("StartedFrom = %q", b.StartedFrom)
	}
	wantGroups := map[string]GroupRole{bpGroupA: {Included: true, Default: true}}
	if !reflect.DeepEqual(b.Groups, wantGroups) {
		t.Errorf("Groups = %+v, want %+v", b.Groups, wantGroups)
	}
	wantRoles := map[string]CFRole{
		"cf1": {Role: BuilderRoleFormatItem},
		// required in the guide, made optional by the old override, on by default from defaultOnCFs
		"cf2": {Role: BuilderRoleGroup, Group: bpGroupA, Default: true},
		// optional, default from the guide
		"cf3": {Role: BuilderRoleGroup, Group: bpGroupA, Default: true},
		// in the profile but in no included group
		"cf9": {Role: BuilderRoleFormatItem},
	}
	if !reflect.DeepEqual(b.Roles, wantRoles) {
		t.Errorf("Roles = %+v\nwant %+v", b.Roles, wantRoles)
	}
	if b.Guide == nil || b.Guide.Description != "Desc" || b.Guide.Group != 3 || b.Guide.TrashID != "" {
		t.Errorf("Guide = %+v (the old template id must not become the profile's own id)", b.Guide)
	}
	if err := ValidateBuilder(&ImportedProfile{Builder: b}); err != nil {
		t.Errorf("migrated block does not validate: %v", err)
	}
}

func TestBuilderFromLegacy_NoGuideData(t *testing.T) {
	p := &ImportedProfile{
		FormatItems:   map[string]int{"cf1": 1, "cf2": 2},
		FormatItemCFs: map[string]bool{"cf1": true},
		EnabledGroups: map[string]bool{bpGroupA: true},
	}
	b := BuilderFromLegacy(p, nil)
	if !b.Groups[bpGroupA].Included {
		t.Errorf("group choice lost without guide data")
	}
	if b.Roles["cf1"].Role != BuilderRoleFormatItem || b.Roles["cf2"].Role != BuilderRoleFormatItem {
		t.Errorf("Roles = %+v", b.Roles)
	}
	if b.Guide != nil || b.StartedFrom != "" {
		t.Errorf("unexpected fields: %+v", b)
	}
}

// The builder block must survive the file store, and a profile without
// one must be written exactly as before (no "builder" key).
func TestBuilderBlock_StoreRoundTrip(t *testing.T) {
	store := NewProfileStore(t.TempDir())
	plain := ImportedProfile{ID: "p1", Name: "Plain", AppType: "radarr", FormatItems: map[string]int{"cf1": 1}}
	built := ImportedProfile{ID: "p2", Name: "Built", AppType: "radarr", FormatItems: map[string]int{"cf1": 1},
		Builder: &BuilderData{
			StartedFrom: "trash:tp1",
			Roles:       map[string]CFRole{"cf1": {Role: BuilderRoleFormatItem}},
			Groups:      map[string]GroupRole{bpGroupA: {Included: true}},
			Guide:       &GuideMeta{TrashID: strings.Repeat("a", 32), QualityDefinition: map[string]string{"series": "x"}},
		}}
	if _, _, err := store.Add([]ImportedProfile{plain, built}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get("p2")
	if !ok || !reflect.DeepEqual(got.Builder, built.Builder) {
		t.Fatalf("builder block not kept: %+v", got.Builder)
	}
	gotPlain, _ := store.Get("p1")
	raw, _ := json.Marshal(gotPlain)
	if strings.Contains(string(raw), `"builder"`) {
		t.Fatalf("profile without a block gained one: %s", raw)
	}
}

// What the Profile Editor shows for an imported profile (and what sync
// writes, which reads the same fields) must not depend on the builder block.
func TestBuilderBlock_IgnoredByImportedDetail(t *testing.T) {
	ad := builderTestAppData()
	p := ImportedProfile{ID: "p1", Name: "P", AppType: "radarr",
		FormatItems: map[string]int{"cf1": 100, "cf2": 50}}
	without := ImportedProfileDetailData(ad, &p)
	p.Builder = &BuilderData{
		Roles:  map[string]CFRole{"cf1": {Role: BuilderRoleGroup, Group: bpGroupB}, "cf4": {Role: BuilderRoleFormatItem}},
		Groups: map[string]GroupRole{bpGroupB: {Included: true, Default: true}},
	}
	with := ImportedProfileDetailData(ad, &p)
	a, _ := json.Marshal(without)
	b, _ := json.Marshal(with)
	if string(a) != string(b) {
		t.Fatalf("detail changed with a builder block:\n%s\n%s", a, b)
	}
}
