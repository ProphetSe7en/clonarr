package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// fakeRestoreArr answers reads from a fixed state and records writes.
type fakeRestoreArr struct {
	get    map[string]string
	writes []string // "METHOD path body"
	fail   map[string]bool
}

func (f *fakeRestoreArr) DoRequest(method, path string, body any) ([]byte, int, error) {
	if method == http.MethodGet {
		a, ok := f.get[path]
		if !ok {
			return nil, 0, fmt.Errorf("no answer for %s", path)
		}
		return []byte(a), 200, nil
	}
	b, _ := json.Marshal(body)
	f.writes = append(f.writes, method+" "+path+" "+string(b))
	if f.fail[method+" "+path] {
		return []byte(`[{"errorMessage":"Rejected by the Arr"}]`), 400, nil
	}
	return []byte(`{}`), 200, nil
}

const (
	nowCFs      = `[{"id":10,"name":"DV","includeCustomFormatWhenRenaming":false,"specifications":[{"name":"dv","implementation":"ReleaseTitleSpecification","negate":false,"required":false,"fields":[{"name":"value","value":"DV"}]}]},{"id":11,"name":"HDR","includeCustomFormatWhenRenaming":false,"specifications":[]},{"id":12,"name":"Extra","includeCustomFormatWhenRenaming":false,"specifications":[]}]`
	nowProfiles = `[{"id":1,"name":"HD","upgradeAllowed":true,"cutoff":7,"minFormatScore":0,"cutoffFormatScore":100,"minUpgradeFormatScore":1,"items":[{"quality":{"id":7,"name":"Bluray-1080p"},"items":[],"allowed":true}],"formatItems":[{"format":10,"name":"DV","score":50},{"format":11,"name":"HDR","score":0},{"format":12,"name":"Extra","score":5}]}]`
	nowNaming   = `{"id":1,"renameMovies":true,"standardMovieFormat":"{Movie Title} ({Release Year})"}`
	nowDefs     = `[{"id":1,"quality":{"id":7,"name":"Bluray-1080p"},"title":"Bluray-1080p","minSize":5,"maxSize":100,"preferredSize":95},{"id":2,"quality":{"id":3,"name":"WEBDL-1080p"},"title":"WEBDL-1080p","minSize":2,"maxSize":100,"preferredSize":95}]`

	// The backup: DV the same, HDR with a condition, New not in the Arr,
	// Extra missing. HD with other scores and min score, and a second
	// profile UHD that is gone from the Arr.
	bakCFs      = `[{"id":20,"name":"DV","includeCustomFormatWhenRenaming":false,"specifications":[{"name":"dv","implementation":"ReleaseTitleSpecification","negate":false,"required":false,"fields":[{"name":"value","value":"DV"}]}]},{"id":21,"name":"HDR","includeCustomFormatWhenRenaming":false,"specifications":[{"name":"hdr","implementation":"ReleaseTitleSpecification","negate":false,"required":false,"fields":[{"name":"value","value":"HDR"}]}]},{"id":22,"name":"New","includeCustomFormatWhenRenaming":true,"specifications":[],"fieldClonarrDoesNotModel":7}]`
	bakProfiles = `[{"id":1,"name":"HD","upgradeAllowed":true,"cutoff":7,"minFormatScore":10,"cutoffFormatScore":100,"minUpgradeFormatScore":1,"items":[{"quality":{"id":7,"name":"Bluray-1080p"},"items":[],"allowed":true}],"formatItems":[{"format":20,"name":"DV","score":40},{"format":21,"name":"HDR","score":30},{"format":22,"name":"New","score":7}]},{"id":2,"name":"UHD","upgradeAllowed":false,"cutoff":7,"items":[],"formatItems":[]}]`
	bakNaming   = `{"id":9,"renameMovies":false,"standardMovieFormat":"{Movie Title}"}`
	bakDefs     = `[{"id":31,"quality":{"id":7,"name":"Bluray-1080p"},"title":"Bluray-1080p","minSize":5,"maxSize":100,"preferredSize":95},{"id":32,"quality":{"id":3,"name":"WEBDL-1080p"},"title":"WEBDL-1080p","minSize":3,"maxSize":100,"preferredSize":95}]`
)

func restoreFixture() (*fakeRestoreArr, Instance, *BackupFile, Config) {
	f := &fakeRestoreArr{get: map[string]string{
		"/qualityprofile": nowProfiles, "/customformat": nowCFs, "/config/naming": nowNaming, "/qualitydefinition": nowDefs,
	}, fail: map[string]bool{}}
	inst := Instance{ID: "inst1", Name: "Radarr", Type: "radarr"}
	b := &BackupFile{SchemaVersion: 2, Target: BackupTarget{Type: "radarr", InstanceID: "inst1", InstanceName: "Radarr"},
		Sections: BackupSections{QualityProfiles: json.RawMessage(bakProfiles), CustomFormats: json.RawMessage(bakCFs),
			Naming: json.RawMessage(bakNaming), QualityDefinitions: json.RawMessage(bakDefs),
			SyncRules: []AutoSyncRule{{ID: "rule-hd", InstanceID: "inst1", ArrProfileID: 1, TrashProfileID: "trash-hd",
				SelectedCFs: []string{"a"}, ScoreOverrides: map[string]int{"a": 5}, KeepArrCFIDs: []int{21}}}}}
	cfg := Config{AutoSync: AutoSyncConfig{Rules: []AutoSyncRule{
		{ID: "rule-hd", InstanceID: "inst1", ArrProfileID: 1, Enabled: true, TrashProfileID: "trash-hd"},
	}}}
	return f, inst, b, cfg
}

func TestPlanArrRestore(t *testing.T) {
	f, inst, b, cfg := restoreFixture()
	p, err := PlanArrRestore(f, inst, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 0 {
		t.Fatalf("the preview wrote: %v", f.writes)
	}
	status := map[string]string{}
	for _, it := range p.Formats {
		status[it.Name] = it.Status
	}
	if status["DV"] != "same" || status["HDR"] != "changed" || status["New"] != "added" {
		t.Errorf("formats: %v", status)
	}
	if len(p.Removable) != 1 || p.Removable[0].Name != "Extra" || strings.Join(p.Removable[0].UsedBy, ",") != "HD" {
		t.Errorf("removable: %+v", p.Removable)
	}
	if !p.SameInstance || len(p.Profiles) != 2 {
		t.Fatalf("profiles: %+v", p.Profiles)
	}
	hd, uhd := p.Profiles[0], p.Profiles[1]
	diff := strings.Join(hd.Diff, " | ")
	for _, want := range []string{"Minimum custom format score: 0 → 10", "DV: 50 → 40", "HDR: 0 → 30", "New: 0 → 7", "Extra: 5 → 0"} {
		if !strings.Contains(diff, want) {
			t.Errorf("HD diff misses %q: %s", want, diff)
		}
	}
	if hd.Status != "changed" || !hd.RuleHere || hd.Managed == nil || !hd.Managed.RuleNow || !hd.Managed.ProfileNow {
		t.Errorf("HD: %+v %+v", hd, hd.Managed)
	}
	// The rule here has auto-sync on, the backup's off.
	if strings.Join(hd.Managed.Rule, "|") != "Auto-sync: on → off" {
		t.Errorf("HD rule lines: %v", hd.Managed.Rule)
	}
	req := hd.Managed.request
	if req.ArrProfileID != 1 || req.ProfileTrashID != "trash-hd" || req.ScoreOverrides["a"] != 5 || len(req.KeepArrCFIDs) != 1 || req.KeepArrCFIDs[0] != 11 {
		t.Errorf("HD rule sync: %+v", req)
	}
	if uhd.Status != "added" || uhd.Managed != nil || uhd.RuleHere {
		t.Errorf("UHD: %+v", uhd)
	}
	if p.Naming == nil || p.Naming.Status != "changed" || strings.Join(p.Naming.Diff, "|") != "Rename Movies: on → off|Standard Movie Format: {Movie Title} ({Release Year}) → {Movie Title}" {
		t.Errorf("naming: %+v", p.Naming)
	}
	if p.Sizes == nil || len(p.Sizes.Diff) != 1 || p.Sizes.Diff[0] != "WEBDL-1080p: 2/95/100 → 3/95/100" {
		t.Errorf("sizes: %+v", p.Sizes)
	}
	// From another instance: no rule sync is offered.
	b.Target.InstanceID = "other"
	p, _ = PlanArrRestore(f, inst, cfg, b)
	if p.SameInstance || p.Profiles[0].Managed != nil || !p.Profiles[0].RuleHere {
		t.Errorf("other instance: %+v", p.Profiles[0])
	}
	// The other app is refused.
	b.Target.Type = "sonarr"
	if _, err := PlanArrRestore(f, inst, cfg, b); err != ErrRestoreWrongApp {
		t.Errorf("other app: %v", err)
	}
}

func TestApplyArrRestore(t *testing.T) {
	f, inst, b, _ := restoreFixture()
	sel := RestoreSelection{Formats: []string{"HDR", "New"}, RemoveFormats: []string{"Extra", "DV"},
		Profiles: []RestoreChoice{{Name: "HD", Mode: "exact"}, {Name: "UHD", Mode: "exact"}, {Name: "Ignored", Mode: "rule"}},
		Naming:   true, Sizes: true}
	out, err := ApplyArrRestore(f, inst, b, sel)
	if err != nil {
		t.Fatal(err)
	}
	// "Ignored" is in rule mode: the caller syncs it, nothing is written here.
	w := strings.Join(f.writes, "\n")
	for _, want := range []string{
		`PUT /customformat/11 {"id":11,`,
		`POST /customformat {"fieldClonarrDoesNotModel":7,`,
		"DELETE /customformat/12 null",
		`PUT /qualityprofile/1 `,
		`POST /qualityprofile {"cutoff":7,`,
		`PUT /config/naming {"id":1,"renameMovies":false,"standardMovieFormat":"{Movie Title}"}`,
		`PUT /qualitydefinition/2 {"id":2,"maxSize":100,"minSize":3,`,
	} {
		if !strings.Contains(w, want) {
			t.Errorf("missing write %q in:\n%s", want, w)
		}
	}
	// DV is in the backup, so it is never removed; Bluray-1080p is the same
	// size, so it is not written.
	if strings.Contains(w, "DELETE /customformat/10") || strings.Contains(w, "/qualitydefinition/1 ") {
		t.Errorf("wrote what it should not:\n%s", w)
	}
	// The profile lists every format in the Arr once, with the backup's
	// score by name and 0 for a format the backup did not have.
	for _, line := range f.writes {
		if strings.HasPrefix(line, "PUT /qualityprofile/1 ") {
			var body struct {
				ID             int              `json:"id"`
				MinFormatScore int              `json:"minFormatScore"`
				FormatItems    []map[string]any `json:"formatItems"`
			}
			json.Unmarshal([]byte(strings.TrimPrefix(line, "PUT /qualityprofile/1 ")), &body)
			got := map[string]float64{}
			for _, fi := range body.FormatItems {
				got[fi["name"].(string)] = fi["score"].(float64)
			}
			if body.ID != 1 || body.MinFormatScore != 10 || len(got) != 3 || got["DV"] != 40 || got["HDR"] != 30 || got["Extra"] != 0 {
				t.Errorf("HD written as %+v %v", body, got)
			}
		}
	}
	if strings.Join(out.Profiles, ",") != "HD,UHD" || len(out.Errors) != 0 {
		t.Errorf("outcome: %+v", out)
	}
}

// One failed write is reported and the rest still go through.
func TestApplyArrRestoreReportsFailures(t *testing.T) {
	f, inst, b, _ := restoreFixture()
	f.fail["PUT /customformat/11"] = true
	out, err := ApplyArrRestore(f, inst, b, RestoreSelection{Formats: []string{"HDR", "New"}, Naming: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Errors) != 1 || !strings.Contains(out.Errors[0], "HDR") || !strings.Contains(out.Errors[0], "Rejected by the Arr") {
		t.Errorf("errors: %v", out.Errors)
	}
	if len(out.Done) != 2 {
		t.Errorf("done: %v", out.Done)
	}
}

// Onto an Arr that keeps sizes on each profile (Sonarr v5), a profile from
// a backup without sizes keeps the sizes it has now, and naming settings
// the backup lacks are kept. Names match regardless of case.
func TestApplyArrRestoreKeepsWhatTheBackupLacks(t *testing.T) {
	f, inst, b, _ := restoreFixture()
	f.get["/qualityprofile"] = `[{"id":1,"name":"hd","cutoff":7,"items":[{"quality":{"id":7,"name":"Bluray-1080p"},"items":[],"allowed":true,"minSize":5,"maxSize":100,"preferredSize":95}],"formatItems":[]}]`
	f.get["/config/naming"] = `{"id":1,"renameMovies":true,"standardMovieFormat":"x","newerSetting":"keep me"}`
	p, err := PlanArrRestore(f, inst, Config{}, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range p.Profiles[0].Diff {
		if strings.Contains(l, "size") {
			t.Errorf("a backup without sizes should not show size changes: %s", l)
		}
	}
	if p.Profiles[0].Status == "added" {
		t.Error("HD should match hd")
	}
	if _, err := ApplyArrRestore(f, inst, b, RestoreSelection{Profiles: []RestoreChoice{{Name: "HD", Mode: "exact"}}, Naming: true}); err != nil {
		t.Fatal(err)
	}
	w := strings.Join(f.writes, "\n")
	if !strings.Contains(w, `PUT /qualityprofile/1 `) || !strings.Contains(w, `"maxSize":100,"minSize":5,"preferredSize":95`) {
		t.Errorf("sizes not kept:\n%s", w)
	}
	if !strings.Contains(w, `"newerSetting":"keep me"`) || !strings.Contains(w, `"standardMovieFormat":"{Movie Title}"`) {
		t.Errorf("naming:\n%s", w)
	}
}

// A backup rule that now manages another profile still in the Arr (the
// profile was renamed) is not taken over; a format named in other case
// keeps its score.
func TestPlanArrRestoreRenamedProfileAndCase(t *testing.T) {
	f, inst, b, cfg := restoreFixture()
	f.get["/qualityprofile"] = `[{"id":1,"name":"Renamed","cutoff":7,"items":[],"formatItems":[{"format":10,"name":"dv","score":40}]}]`
	f.get["/customformat"] = `[{"id":10,"name":"dv","specifications":[]}]`
	p, err := PlanArrRestore(f, inst, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	hd := p.Profiles[0]
	if hd.Managed == nil || hd.Managed.ruleHere || hd.Managed.RuleNow || hd.Managed.request.QualitySizeSource != "off" {
		t.Errorf("HD managed: %+v", hd.Managed)
	}
	if _, err := ApplyArrRestore(f, inst, b, RestoreSelection{Profiles: []RestoreChoice{{Name: "HD", Mode: "exact"}}}); err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(f.writes, "\n"); !strings.Contains(w, `{"format":10,"name":"dv","score":40}`) {
		t.Errorf("score by name regardless of case:\n%s", w)
	}
}

// A backup taken before a restore puts each profile's rule back as it
// was when a profile is restored exactly from it.
func TestPlanArrRestoreUndoRule(t *testing.T) {
	f, inst, b, cfg := restoreFixture()
	b.Kind = BackupKindBeforeRestore
	b.Sections.SyncRules[0].Enabled = true
	// The restore turned auto-sync off and changed a setting.
	cfg.AutoSync.Rules[0].Enabled = false
	cfg.AutoSync.Rules[0].ScoreOverrides = map[string]int{"a": 9}
	p, err := PlanArrRestore(f, inst, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	hd := p.Profiles[0]
	if !p.Undo || hd.Managed == nil || !hd.Managed.Enabled {
		t.Fatalf("undo: %v %+v", p.Undo, hd.Managed)
	}
	if got := strings.Join(hd.Managed.Back, "|"); got != "Auto-sync: off → on|Sync rule settings: back as they were" {
		t.Errorf("back: %s", got)
	}
	sel := RestoreSelection{Profiles: []RestoreChoice{{Name: "HD", Mode: "exact"}}}
	if back := p.RulesBack(sel); back["HD"].ID != "rule-hd" {
		t.Errorf("rules back: %+v", back)
	}
	if back := p.RulesBack(RestoreSelection{Profiles: []RestoreChoice{{Name: "HD", Mode: "rule"}}}); len(back) != 0 {
		t.Errorf("rule mode puts a rule back: %+v", back)
	}
	// Only bookkeeping differs: nothing to say.
	cfg.AutoSync.Rules[0] = b.Sections.SyncRules[0]
	cfg.AutoSync.Rules[0].LastSyncTime = "later"
	cfg.AutoSync.Rules[0].QualitySizeSource = "off" // the backup's rule has none
	if p, _ = PlanArrRestore(f, inst, cfg, b); len(p.Profiles[0].Managed.Back) != 0 {
		t.Errorf("back with the same rule: %v", p.Profiles[0].Managed.Back)
	}
	// A manual backup is not an undo.
	b.Kind = BackupKindManual
	if p, _ = PlanArrRestore(f, inst, cfg, b); p.Undo || p.Profiles[0].Managed.Back != nil || len(p.RulesBack(sel)) != 0 {
		t.Errorf("manual backup treated as undo: %+v", p.Profiles[0].Managed)
	}
}

func TestPutRuleBack(t *testing.T) {
	then := AutoSyncRule{ID: "r1", InstanceID: "inst1", ArrProfileID: 1, Enabled: true, TrashProfileID: "t", ScoreOverrides: map[string]int{"a": 5}}
	ws := &WatchState{LastUpstreamFingerprint: "now"}
	c := &Config{AutoSync: AutoSyncConfig{Rules: []AutoSyncRule{
		{ID: "r1", InstanceID: "inst1", ArrProfileID: 1, Enabled: false, TrashProfileID: "t", ScoreOverrides: map[string]int{"a": 9}, WatchState: ws},
		{ID: "r2", InstanceID: "inst1", ArrProfileID: 7, Enabled: true},
		{ID: "r3", InstanceID: "other", ArrProfileID: 7, Enabled: true},
	}}}
	// The profile came back with id 7, where r2 syncs now.
	if n := PutRuleBack(c, "inst1", then, 7); n != 1 {
		t.Errorf("others: %d", n)
	}
	r := c.AutoSync.Rules
	if !r[0].Enabled || r[0].ArrProfileID != 7 || r[0].ScoreOverrides["a"] != 5 || r[0].WatchState != ws {
		t.Errorf("r1: %+v", r[0])
	}
	if r[1].Enabled || !r[2].Enabled {
		t.Errorf("others: %+v %+v", r[1], r[2])
	}
	// A rule deleted since is added again.
	c.AutoSync.Rules = nil
	PutRuleBack(c, "inst1", then, 1)
	if len(c.AutoSync.Rules) != 1 || c.AutoSync.Rules[0].ID != "r1" || !c.AutoSync.Rules[0].Enabled {
		t.Errorf("added again: %+v", c.AutoSync.Rules)
	}
}

// Kept format ids from a backup are found again by name in the Arr now.
func TestKeepIDsNow(t *testing.T) {
	f, _, b, _ := restoreFixture()
	// 20 DV and 21 HDR are 10 and 11 now; 22 New is not in the Arr.
	got, err := KeepIDsNow(f, b, []int{21, 22, 20})
	if err != nil || fmt.Sprint(got) != "[11 10]" {
		t.Errorf("got %v %v", got, err)
	}
	if got, err := KeepIDsNow(f, b, nil); got != nil || err != nil || len(f.writes) != 0 {
		t.Errorf("none: %v %v", got, err)
	}
}

func TestRuleModeLines(t *testing.T) {
	then := AutoSyncRule{ID: "r1", Enabled: true}
	rules := []AutoSyncRule{{ID: "r1", InstanceID: "i", Enabled: true}, {ID: "r2", InstanceID: "i", Enabled: false}}
	for _, c := range []struct {
		onTarget string
		here     bool
		want     string
	}{
		{"", true, ""},
		{"r2", false, "Auto-sync: off → on"},
		{"", false, "Sync rule: created again, auto-sync on"},
	} {
		if got := strings.Join(ruleModeLines(rules, "i", then, c.onTarget, c.here), "|"); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
