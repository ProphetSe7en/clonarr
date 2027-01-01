package api

import (
	"bytes"
	"clonarr/internal/core"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		scores := map[string]int{"default": f.score}
		if id == bsCFB {
			scores["sqp"] = 55
		}
		write("cf/"+id+".json", map[string]any{"trash_id": id, "name": f.name, "trash_scores": scores})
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
		"custom_formats": []map[string]any{
			{"name": "Format D", "trash_id": bsCFD, "required": false},
			{"name": "Format A", "trash_id": bsCFA, "required": false},
		},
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

func builderStartFile(t *testing.T, s *Server, app, content string) (int, builderFileStart, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"content": content})
	r := httptest.NewRequest(http.MethodPost, "/api/builder/"+app+"/start-file", bytes.NewReader(body))
	r.SetPathValue("app", app)
	w := httptest.NewRecorder()
	s.handleBuilderStartFile(w, r)
	var res builderFileStart
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, res, w.Body.String()
}

func TestHandleBuilderStartFile(t *testing.T) {
	s, _ := builderStartApp(t)

	// The rule's own export starts the same profile as the rule does.
	rr := httptest.NewRequest(http.MethodGet, "/api/auto-sync/rules/r1/export", nil)
	rr.SetPathValue("id", "r1")
	rw := httptest.NewRecorder()
	s.handleExportRule(rw, rr)
	if rw.Code != 200 {
		t.Fatalf("export: status %d %s", rw.Code, rw.Body.String())
	}
	ruleFile := rw.Body.String()
	_, fromRule := builderStart(t, s, "sonarr", "rule:r1")

	code, res, body := builderStartFile(t, s, "sonarr", ruleFile)
	if code != 200 {
		t.Fatalf("rule file: status %d %s", code, body)
	}
	p := res.Profile
	if len(p.FormatItems) != len(fromRule.FormatItems) {
		t.Errorf("rule file: formats = %v, want %v", p.FormatItems, fromRule.FormatItems)
	}
	for id, sc := range fromRule.FormatItems {
		if p.FormatItems[id] != sc {
			t.Errorf("rule file: %s score %d, want %d", id, p.FormatItems[id], sc)
		}
	}
	if p.Name != "My SQP" || p.ID != "" || p.Source != "custom" || p.Builder.StartedFrom != "file" || p.Builder.Roles[bsCFD].Role != core.BuilderRoleGroup {
		t.Errorf("rule file: name %q id %q source %q builder %+v", p.Name, p.ID, p.Source, p.Builder)
	}
	if err := core.ValidateBuilder(&p); err != nil {
		t.Errorf("rule file: start does not validate: %v", err)
	}

	// A file with the whole profile: it is used as it is, and a custom
	// format this install does not have is left out and named.
	var exp core.SyncRuleExport
	if err := json.Unmarshal([]byte(ruleFile), &exp); err != nil {
		t.Fatal(err)
	}
	exp.BaseProfile = core.ExportBaseProfile{Source: "imported", Name: "Shared"}
	exp.Profile = &core.ExportProfile{
		Name: "Shared", UpgradeAllowed: true, Cutoff: "WEB 1080p", CutoffScore: 10000,
		Qualities:   []core.QualityItem{{Name: "WEB 1080p", Allowed: true, Items: []string{"WEBRip-1080p", "WEBDL-1080p"}}},
		FormatItems: map[string]int{bsCFA: 11, bsCFC: 22, "custom:x1": 5},
		FormatNames: map[string]string{bsCFA: "Format A", bsCFC: "Format C", "custom:x1": "Not Here"},
	}
	exp.CustomFormats = []core.CustomCF{{ID: "custom:x1", Name: "Not Here", AppType: "sonarr"}}
	whole, _ := json.Marshal(exp)
	code, res, body = builderStartFile(t, s, "sonarr", string(whole))
	if code != 200 {
		t.Fatalf("whole profile: status %d %s", code, body)
	}
	p = res.Profile
	if len(p.FormatItems) != 2 || p.FormatItems[bsCFA] != 11 || p.FormatItems[bsCFC] != 22 {
		t.Errorf("whole profile: formats = %v", p.FormatItems)
	}
	if len(res.Dropped) != 1 || res.Dropped[0] != "Not Here" {
		t.Errorf("whole profile: dropped = %v, want [Not Here]", res.Dropped)
	}
	if p.Name != "My SQP" || p.TrashProfileID != "" {
		t.Errorf("whole profile: name %q base %q", p.Name, p.TrashProfileID)
	}

	// A TRaSH-Guides profile file.
	trashFile := `{"trash_id":"` + bsProfile + `","name":"WEB-1080p","upgradeAllowed":true,"cutoff":"WEB 1080p","minFormatScore":0,"cutoffFormatScore":10000,"items":[{"name":"WEB 1080p","allowed":true,"items":["WEBRip-1080p","WEBDL-1080p"]}],"formatItems":{"Format A":"` + bsCFA + `"}}`
	code, res, body = builderStartFile(t, s, "sonarr", trashFile)
	if code != 200 {
		t.Fatalf("trash file: status %d %s", code, body)
	}
	if _, ok := res.Profile.FormatItems[bsCFA]; !ok || res.Profile.Builder.StartedFrom != "file" || res.Profile.ID != "" || res.Profile.Source != "custom" {
		t.Errorf("trash file: profile %+v", res.Profile)
	}

	// A TRaSH file for a profile that is here starts with its groups (B is
	// required in the default-on group), and its formatItems replace the
	// guide's: C instead of A. An id the guide data does not have is left out.
	trashFile2 := `{"trash_id":"` + bsProfile + `","name":"WEB-1080p v2","upgradeAllowed":true,"cutoff":"WEB 1080p","minFormatScore":5,"cutoffFormatScore":10000,"items":[{"name":"WEB 1080p","allowed":true,"items":["WEBRip-1080p","WEBDL-1080p"]}],"formatItems":{"Format C":"` + bsCFC + `","Gone":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}}`
	code, res, body = builderStartFile(t, s, "sonarr", trashFile2)
	if code != 200 {
		t.Fatalf("trash file 2: status %d %s", code, body)
	}
	p = res.Profile
	if _, a := p.FormatItems[bsCFA]; a || p.FormatItems[bsCFB] != 50 || p.FormatItems[bsCFC] != 20 || len(p.FormatItems) != 2 {
		t.Errorf("trash file 2: formats = %v, want B 50 and C 20", p.FormatItems)
	}
	if p.Builder.Roles[bsCFC].Role != core.BuilderRoleFormatItem || p.Builder.Roles[bsCFB].Group != bsGroupOn || p.Name != "WEB-1080p v2" || p.MinFormatScore != 5 {
		t.Errorf("trash file 2: roles %+v name %q min %d", p.Builder.Roles, p.Name, p.MinFormatScore)
	}
	if len(res.Dropped) != 1 || res.Dropped[0] != "Gone" {
		t.Errorf("trash file 2: dropped = %v, want [Gone]", res.Dropped)
	}
	// A is a profile format here and also in the default-off group; the
	// file leaves it out of formatItems, so it goes back to that group, off.
	if r := p.Builder.Roles[bsCFA]; r.Role != core.BuilderRoleGroup || r.Group != bsGroupOf {
		t.Errorf("trash file 2: A role = %+v, want the default-off group", r)
	}
	if err := core.ValidateBuilder(&p); err != nil {
		t.Errorf("trash file 2: does not validate: %v", err)
	}

	// The file's score set scores the group formats too.
	trashFile3 := strings.Replace(trashFile2, `"upgradeAllowed"`, `"trash_score_set":"sqp","upgradeAllowed"`, 1)
	code, res, body = builderStartFile(t, s, "sonarr", trashFile3)
	if code != 200 {
		t.Fatalf("trash file 3: status %d %s", code, body)
	}
	if res.Profile.ScoreSet != "sqp" || res.Profile.FormatItems[bsCFB] != 55 {
		t.Errorf("trash file 3: set %q B %d, want sqp and 55", res.Profile.ScoreSet, res.Profile.FormatItems[bsCFB])
	}

	// A Clonarr profile file: a custom format from elsewhere moves to yours
	// of the same name; one you do not have is left out; an unknown base
	// profile id is not kept.
	if _, err := s.Core.CustomCFs.Add([]core.CustomCF{{ID: "custom:mine1", Name: "Mine", AppType: "sonarr"}}); err != nil {
		t.Fatal(err)
	}
	cl := `{"id":"x1","name":"From elsewhere","appType":"sonarr","trashProfileId":"ffffffffffffffffffffffffffffffff","upgradeAllowed":true,"cutoff":"WEB 1080p","qualities":[{"name":"WEB 1080p","allowed":true}],"formatItems":{"` + bsCFA + `":10,"custom:other":7,"custom:nothere":3},"formatComments":{"` + bsCFA + `":"Format A","custom:other":"Mine","custom:nothere":"Nope"}}`
	code, res, body = builderStartFile(t, s, "sonarr", cl)
	if code != 200 {
		t.Fatalf("clonarr file: status %d %s", code, body)
	}
	p = res.Profile
	if p.FormatItems[bsCFA] != 10 || p.FormatItems["custom:mine1"] != 7 || len(p.FormatItems) != 2 {
		t.Errorf("clonarr file: formats = %v, want A 10 and custom:mine1 7", p.FormatItems)
	}
	if len(res.Dropped) != 1 || res.Dropped[0] != "Nope" || p.TrashProfileID != "" {
		t.Errorf("clonarr file: dropped %v base %q", res.Dropped, p.TrashProfileID)
	}

	for _, c := range []struct{ app, content string }{
		{"radarr", ruleFile},             // the file is for Sonarr
		{"sonarr", "sonarr:\n  main:\n"}, // Recyclarr YAML
		{"sonarr", "{not json"},
		{"sonarr", ""},
		{"sonarr", `{"specifications":[]}`}, // a custom format
		{"lidarr", ruleFile},
	} {
		if code, _, _ := builderStartFile(t, s, c.app, c.content); code == 200 {
			t.Errorf("%s %.20q: status 200, want an error", c.app, c.content)
		}
	}
}
