package api

import (
	"clonarr/internal/core"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const (
	bsProfile = "72dae194fc92bf828f32cde7744e51a1"
	bsCFA     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // in the profile's formatItems
	bsCFB     = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" // required, default-on group
	bsCFC     = "cccccccccccccccccccccccccccccccc" // optional, off, default-on group
	bsCFD     = "dddddddddddddddddddddddddddddddd" // default-off group
	bsGroupOn = "11111111111111111111111111111111"
	bsGroupOf = "22222222222222222222222222222222"
)

// builderStartApp is a Sonarr setup read from a local TRaSH source: one
// profile, four formats, a default-on and a default-off group, and a sync
// rule on the profile that turns on D, raises A's score and was synced as
// "My SQP".
func builderStartApp(t *testing.T) (*Server, string) {
	t.Helper()
	src := t.TempDir()
	write := func(rel string, v any) {
		t.Helper()
		p := filepath.Join(src, "docs", "json", "sonarr", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(v)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for id, f := range map[string]struct {
		name  string
		score int
	}{bsCFA: {"Format A", 100}, bsCFB: {"Format B", 50}, bsCFC: {"Format C", 20}, bsCFD: {"Format D", 30}} {
		write("cf/"+id+".json", map[string]any{"trash_id": id, "name": f.name, "trash_scores": map[string]int{"default": f.score}})
	}
	write("quality-profiles/web-1080p.json", map[string]any{
		"trash_id": bsProfile, "name": "WEB-1080p", "upgradeAllowed": true, "cutoff": "WEB 1080p",
		"minFormatScore": 0, "cutoffFormatScore": 10000, "minUpgradeFormatScore": 1,
		"items":       []map[string]any{{"name": "WEB 1080p", "allowed": true, "items": []string{"WEBRip-1080p", "WEBDL-1080p"}}},
		"formatItems": map[string]string{"Format A": bsCFA},
	})
	write("cf-groups/on.json", map[string]any{
		"name": "[Optional] On", "trash_id": bsGroupOn, "default": "true",
		"custom_formats": []map[string]any{
			{"name": "Format B", "trash_id": bsCFB, "required": true},
			{"name": "Format C", "trash_id": bsCFC, "required": false, "default": false},
		},
		"quality_profiles": map[string]any{"include": map[string]string{"WEB-1080p": bsProfile}},
	})
	write("cf-groups/off.json", map[string]any{
		"name": "[Optional] Off", "trash_id": bsGroupOf,
		"custom_formats":   []map[string]any{{"name": "Format D", "trash_id": bsCFD, "required": false}},
		"quality_profiles": map[string]any{"include": map[string]string{"WEB-1080p": bsProfile}},
	})

	inst := core.Instance{ID: "i1", Name: "Sonarr", Type: "sonarr"}
	rules := []core.AutoSyncRule{{
		ID: "r1", InstanceID: "i1", ProfileSource: "trash", TrashProfileID: bsProfile, ArrProfileID: 7,
		SelectedCFs: []string{bsCFD}, ScoreOverrides: map[string]int{bsCFA: 500},
	}}
	history := []core.SyncHistoryEntry{{InstanceID: "i1", ProfileTrashID: bsProfile, ArrProfileID: 7, ArrProfileName: "My SQP"}}
	app := setupTestAppWithRules(t, []core.Instance{inst}, rules, history)
	app.Trash = core.NewTrashStore(t.TempDir())
	app.Trash.SetLocalSource(true, src)
	if err := app.Trash.LoadFromDisk(); err != nil {
		t.Fatal(err)
	}
	app.CustomCFs = core.NewCustomCFStore(t.TempDir())
	app.Profiles = core.NewProfileStore(t.TempDir())
	if _, _, err := app.Profiles.Add([]core.ImportedProfile{{ID: "imp1", Name: "Imported", AppType: "sonarr", Source: "import",
		FormatItems: map[string]int{bsCFA: 7}}}); err != nil {
		t.Fatal(err)
	}
	return &Server{Core: app}, src
}

func builderStart(t *testing.T, s *Server, app, from string) (int, core.ImportedProfile) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/builder/"+app+"/start?from="+from, nil)
	r.SetPathValue("app", app)
	w := httptest.NewRecorder()
	s.handleBuilderStart(w, r)
	var p core.ImportedProfile
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, p
}

func TestHandleBuilderStart(t *testing.T) {
	s, _ := builderStartApp(t)

	code, p := builderStart(t, s, "sonarr", "trash:"+bsProfile)
	if code != 200 {
		t.Fatalf("trash: status %d", code)
	}
	if len(p.FormatItems) != 2 || p.FormatItems[bsCFA] != 100 || p.FormatItems[bsCFB] != 50 {
		t.Errorf("trash: formats = %v, want A 100 and B 50", p.FormatItems)
	}
	if p.Name != "WEB-1080p" || p.Builder == nil || p.Builder.Roles[bsCFD].Group != bsGroupOf || p.ID != "" {
		t.Errorf("trash: name %q id %q builder %+v", p.Name, p.ID, p.Builder)
	}

	// The rule: the base's defaults, D turned on, A's score from the rule,
	// and the name it has in Sonarr. It validates as a builder profile.
	code, p = builderStart(t, s, "sonarr", "rule:r1")
	if code != 200 {
		t.Fatalf("rule: status %d", code)
	}
	want := map[string]int{bsCFA: 500, bsCFB: 50, bsCFD: 30}
	if len(p.FormatItems) != len(want) {
		t.Errorf("rule: formats = %v, want %v", p.FormatItems, want)
	}
	for id, sc := range want {
		if p.FormatItems[id] != sc {
			t.Errorf("rule: %s score %d, want %d", id, p.FormatItems[id], sc)
		}
	}
	if p.Name != "My SQP" || p.Builder.StartedFrom != "rule:r1" || p.Builder.Roles[bsCFD].Role != core.BuilderRoleGroup {
		t.Errorf("rule: name %q from %q roles %+v", p.Name, p.Builder.StartedFrom, p.Builder.Roles)
	}
	if err := core.ValidateBuilder(&p); err != nil {
		t.Errorf("rule: start does not validate: %v", err)
	}

	code, p = builderStart(t, s, "sonarr", "imported:imp1")
	if code != 200 || p.ID != "imp1" || p.Builder.StartedFrom != "imported:imp1" || p.FormatItems[bsCFA] != 7 {
		t.Errorf("imported: status %d profile %+v", code, p)
	}
	if stored, _ := s.Core.Profiles.Get("imp1"); stored.Builder != nil {
		t.Error("imported: opening it saved a builder block")
	}

	if code, p = builderStart(t, s, "sonarr", "blank"); code != 200 || p.AppType != "sonarr" || len(p.FormatItems) != 0 {
		t.Errorf("blank: status %d profile %+v", code, p)
	}

	for _, c := range []struct{ app, from string }{
		{"radarr", "rule:r1"},        // the rule is for Sonarr
		{"radarr", "imported:imp1"},  // the profile is for Sonarr
		{"sonarr", "rule:missing"},   // no such rule
		{"sonarr", "trash:" + bsCFA}, // not a profile
		{"sonarr", "nonsense:1"},
		{"lidarr", "blank"},
	} {
		if code, _ := builderStart(t, s, c.app, c.from); code == 200 {
			t.Errorf("%s %s: status 200, want an error", c.app, c.from)
		}
	}
}
