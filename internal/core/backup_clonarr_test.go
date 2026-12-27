package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, dir, rel, data string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// clonarrTestDir is a config folder with a file in every store, the files
// a backup must leave out, and a config.
func clonarrTestDir(t *testing.T) (string, *ConfigStore) {
	t.Helper()
	dir := t.TempDir()
	for rel, data := range map[string]string{
		"custom/json/radarr/cf/my-cf-radarr.json":         `{"id":"c1","name":"My CF","appType":"radarr"}`,
		"custom/json/sonarr/cf-groups/my-group.json":      `{"name":"My group"}`,
		"profiles/my-profile-radarr.json":                 `{"id":"p1","name":"My profile","appType":"radarr"}`,
		"library/overview-cards.json":                     `{"radarr":[]}`,
		"library/inst1/upgrade-settings.json":             `{"settings":{"auto":true}}`,
		"library/inst1/upgrade-schedule.json":             `{"days":[1]}`,
		"library/inst1/rename-auto.json":                  `{"on":true}`,
		"library/inst1/upgrade-state.json":                `{"turn":3}`,
		"library/inst1/events.json":                       `{"events":[]}`,
		"library/inst1/meta.json":                         `{"appType":"radarr"}`,
		"library/inst1/files.json":                        `{"files":[]}`,
		"sandbox/radarr.json":                             `{"scores":[]}`,
		"auth.json":                                       `{"password":"x"}`,
		"sessions.json":                                   `{}`,
		"custom/json/radarr/cf/broken.json":               `{not json`,
		"custom/json/radarr/cf/.hidden.json":              `{}`,
		"profiles/sub/nested.json":                        `{}`,
		"library/inst1/../../escape.json":                 `{}`,
		"backups/clonarr/clonarr-20260101T000000Z.json":   `{"instances":[]}`,
		"data/trash-guides/docs/json/radarr/cf/some.json": `{}`,
	} {
		writeTestFile(t, dir, rel, data)
	}
	cs := NewConfigStore(dir)
	if err := cs.Update(func(c *Config) {
		c.Instances = []Instance{{ID: "inst1", Name: "Radarr", Type: "radarr", URL: "http://radarr:7878", APIKey: "k1"}}
		c.AutoSync.Rules = []AutoSyncRule{{ID: "r1", Enabled: true, InstanceID: "inst1", ProfileSource: "trash", ArrProfileID: 4}}
		c.Authentication = "forms"
		c.URLBase = "/clonarr"
	}); err != nil {
		t.Fatal(err)
	}
	// The plain copy is from before; and a store loaded from disk, so the
	// migrations every load runs have run.
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(filepath.Join(dir, "backups/clonarr/clonarr-20260101T000000Z.json"), old, old)
	cs = NewConfigStore(dir)
	if err := cs.Load(); err != nil {
		t.Fatal(err)
	}
	return dir, cs
}

func TestBuildClonarrBackupHoldsTheStoresOnly(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	b, err := BuildClonarrBackup(dir, cs.Get(), "test", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rel := range b.Sections.Clonarr.Files {
		got = append(got, rel)
	}
	sort.Strings(got)
	want := []string{
		"custom/json/radarr/cf/my-cf-radarr.json",
		"custom/json/sonarr/cf-groups/my-group.json",
		"library/inst1/rename-auto.json",
		"library/inst1/upgrade-settings.json",
		"library/overview-cards.json",
		"profiles/my-profile-radarr.json",
		"sandbox/radarr.json",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files:\n got %v\nwant %v", got, want)
	}
	if b.Summary.Instances != 1 || b.Summary.SyncRules != 1 || b.Summary.Profiles != 1 || b.Summary.CustomFormats != 1 {
		t.Fatalf("summary %+v", b.Summary)
	}
	var cfg Config
	if err := json.Unmarshal(b.Sections.Clonarr.Config, &cfg); err != nil || len(cfg.Instances) != 1 {
		t.Fatalf("config in backup: %v %+v", err, cfg.Instances)
	}
}

func TestClonarrStoreOfRefusesPathsOutside(t *testing.T) {
	for _, rel := range []string{
		"auth.json", "sessions.json", "../x.json", "profiles/../auth.json", "/profiles/a.json",
		"profiles/.a.json", "library/inst1/upgrade-state.json", "library/inst1/events.json", "library/inst1/upgrade-schedule.json",
		"library/../auth.json", "sandbox/other.json", "custom/json/radarr/cf/a.txt", "custom/json/lidarr/cf/a.json",
	} {
		if s := clonarrStoreOf(rel); s != "" {
			t.Errorf("%s: got store %q, want none", rel, s)
		}
	}
}

func TestBackupStoreListsClonarrApart(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	store := NewBackupStore(dir)
	b, err := BuildClonarrBackup(dir, cs.Get(), "test", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Write(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Path, "clonarr/") {
		t.Fatalf("path %s", info.Path)
	}
	list, err := store.List("clonarr")
	if err != nil {
		t.Fatal(err)
	}
	// The new backup and the earlier plain copy of clonarr.json.
	if len(list) != 2 || list[0].Path != info.Path || list[1].Kind != BackupKindAutomatic || list[1].CreatedAt.IsZero() {
		t.Fatalf("list %+v", list)
	}
	if other, _ := store.List("radarr"); len(other) != 0 {
		t.Fatalf("radarr list has clonarr backups: %+v", other)
	}
	_, got, err := store.Read(info.Path)
	if err != nil || got.Sections.Clonarr == nil || len(got.Sections.Clonarr.Files) != 7 {
		t.Fatalf("read back: %v", err)
	}
	if _, old, err := store.Read(list[1].Path); err != nil || old.Sections.Clonarr == nil || old.Sections.Clonarr.Files != nil {
		t.Fatalf("plain copy read back: %v", err)
	}
}

func TestBackupClonarrIfChanged(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	store := NewBackupStore(dir)
	tick := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { tick = tick.Add(time.Minute); return tick }

	if did, err := store.BackupClonarrIfChanged(cs.Get(), "t"); err != nil || !did {
		t.Fatalf("first: %v %v", did, err)
	}
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); did {
		t.Fatal("unchanged clonarr backed up again")
	}
	// What changes on every sync does not count.
	_ = cs.Update(func(c *Config) {
		c.AutoSync.Rules[0].LastSyncTime = "2026-12-26T10:00:00Z"
		c.SyncHistory = append(c.SyncHistory, SyncHistoryEntry{InstanceID: "inst1"})
	})
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); did {
		t.Fatal("a sync alone gave a backup")
	}
	// Nor what runs and checks write into the settings.
	_ = cs.Update(func(c *Config) {
		if c.ProfileSync == nil {
			c.ProfileSync = &ProfileSync{}
		}
		c.ProfileSync.LastRun, c.ProfileSync.NextRun, c.ProfileSync.UpstreamHead = "2026-12-26T10:00:00Z", "2026-12-26T11:00:00Z", "abc"
		c.Instances[0].CFDriftFingerprints = map[string]string{"x": "y"}
		c.NamingAutoSync = map[string]map[string]NamingFieldBinding{"inst1": {"f": {Scheme: "s", LastFingerprint: "1", LastAppliedAt: "t"}}}
	})
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); !did {
		t.Fatal("naming auto-sync turned on not backed up")
	}
	_ = cs.Update(func(c *Config) {
		c.ProfileSync.LastRun, c.ProfileSync.UpstreamHead = "2026-12-26T12:00:00Z", "def"
		c.Instances[0].CFDriftFingerprints = map[string]string{"x": "z"}
		b := c.NamingAutoSync["inst1"]["f"]
		b.LastFingerprint, b.LastAppliedAt, b.PendingSince = "2", "t2", "t3"
		c.NamingAutoSync["inst1"]["f"] = b
	})
	writeTestFile(t, dir, "library/inst1/upgrade-schedule.json", `{"next":"2026-12-27T02:00:00Z"}`)
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); did {
		t.Fatal("a run or check alone gave a backup")
	}
	// A settings change does, and so does a store file.
	_ = cs.Update(func(c *Config) { c.PullInterval = "12h" })
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); !did {
		t.Fatal("changed setting not backed up")
	}
	writeTestFile(t, dir, "profiles/another-radarr.json", `{"id":"p2"}`)
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); !did {
		t.Fatal("changed store not backed up")
	}
	// A backup by hand in between does not hide the automatic ones.
	b, _ := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	if _, err := store.Write(b); err != nil {
		t.Fatal(err)
	}
	if did, _ := store.BackupClonarrIfChanged(cs.Get(), "t"); did {
		t.Fatal("unchanged clonarr backed up after a manual backup")
	}
}

func TestClonarrAutomaticBackupsDoNotPushOutManualOnes(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	store := NewBackupStore(dir)
	store.keep = 2
	tick := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { tick = tick.Add(time.Minute); return tick }
	m, _ := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	manual, err := store.Write(m)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		_ = cs.Update(func(c *Config) { c.PullInterval = time.Duration(i + 1).String() })
		if _, err := store.BackupClonarrIfChanged(cs.Get(), "t"); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := store.List("clonarr")
	autos, kept := 0, false
	for _, i := range list {
		if i.Path == manual.Path {
			kept = true
		}
		if automaticKind(i.Kind) {
			autos++
		}
	}
	if !kept || autos != 2 {
		t.Fatalf("manual kept %v, automatic %d: %+v", kept, autos, list)
	}
}

func TestPlanAndApplyClonarrRestore(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	b, err := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	// Change clonarr after the backup.
	_ = cs.Update(func(c *Config) {
		c.Instances = append(c.Instances, Instance{ID: "inst2", Name: "Sonarr", Type: "sonarr"})
		c.Instances[0].URL = "http://other:7878"
		c.AutoSync.Rules = append(c.AutoSync.Rules, AutoSyncRule{ID: "r2", InstanceID: "inst2", ArrProfileID: 7})
		c.AutoSync.Rules[0].Enabled = false
		c.PullInterval = "1h"
		c.Authentication = "none" // must survive the restore
		c.URLBase = "/new"
	})
	writeTestFile(t, dir, "profiles/my-profile-radarr.json", `{"id":"p1","name":"Renamed","appType":"radarr"}`)
	writeTestFile(t, dir, "profiles/new-radarr.json", `{"id":"p9","name":"New","appType":"radarr"}`)
	os.Remove(filepath.Join(dir, "sandbox/radarr.json"))
	writeTestFile(t, dir, "library/inst1/upgrade-state.json", `{"turn":9}`)

	p, err := PlanClonarrRestore(dir, cs.Get(), b)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ClonarrStorePreview{}
	for _, s := range p.Stores {
		by[s.Store] = s
	}
	cfg := by["config"]
	if !cfg.Changes || len(cfg.Instances.Removed) != 1 || cfg.Instances.Removed[0] != "Sonarr" ||
		len(cfg.Instances.Changed) != 1 || len(cfg.Rules.Removed) != 1 || len(cfg.Rules.Changed) != 1 {
		t.Fatalf("config preview %+v", cfg)
	}
	if strings.Join(cfg.Settings, ",") != "TRaSH Guides pull schedule" {
		t.Fatalf("settings %v", cfg.Settings)
	}
	if pr := by["profiles"]; len(pr.Items.Changed) != 1 || len(pr.Items.Removed) != 1 || len(pr.Items.Added) != 0 {
		t.Fatalf("profiles preview %+v", pr)
	}
	if sb := by["sandbox"]; len(sb.Items.Added) != 1 {
		t.Fatalf("sandbox preview %+v", sb)
	}
	if c := by["custom"]; c.Changes {
		t.Fatalf("custom preview %+v", c)
	}

	out, err := ApplyClonarrRestore(dir, cs, b, []string{"config", "profiles", "sandbox"}, nil)
	if err != nil || len(out.Errors) != 0 {
		t.Fatalf("apply: %v %v", err, out.Errors)
	}
	now := cs.Get()
	if len(now.Instances) != 1 || now.Instances[0].URL != "http://radarr:7878" || len(now.AutoSync.Rules) != 1 || !now.AutoSync.Rules[0].Enabled {
		t.Fatalf("config not restored: %+v %+v", now.Instances, now.AutoSync.Rules)
	}
	if now.PullInterval != "24h" {
		t.Fatalf("pull interval %q", now.PullInterval)
	}
	if now.Authentication != "none" || now.URLBase != "/new" {
		t.Fatalf("security settings not kept: %q %q", now.Authentication, now.URLBase)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "profiles/my-profile-radarr.json")); !strings.Contains(string(data), "My profile") {
		t.Fatalf("profile not restored: %s", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "profiles/new-radarr.json")); !os.IsNotExist(err) {
		t.Fatal("profile the backup lacks was kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "sandbox/radarr.json")); err != nil {
		t.Fatal("sandbox not restored")
	}
	// Left alone: run state, files outside the stores, auth.
	if data, _ := os.ReadFile(filepath.Join(dir, "library/inst1/upgrade-state.json")); string(data) != `{"turn":9}` {
		t.Fatalf("run state changed: %s", data)
	}
	for _, f := range []string{"auth.json", "sessions.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s touched", f)
		}
	}
	// The config on disk is the restored one.
	again := NewConfigStore(dir)
	if err := again.Load(); err != nil || len(again.Get().Instances) != 1 {
		t.Fatalf("reload: %v", err)
	}
	// Nothing left to restore in what was chosen.
	p2, _ := PlanClonarrRestore(dir, cs.Get(), b)
	for _, s := range p2.Stores {
		if s.Store != "library" && s.Changes {
			t.Fatalf("%s still differs: %+v", s.Store, s)
		}
	}
}

func TestClonarrRestoreSkipsLibraryOfGoneInstances(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	writeTestFile(t, dir, "library/gone1/upgrade-settings.json", `{"settings":{}}`)
	b, err := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(dir, "library"))
	// The backup's config has gone1 too; clonarr now does not.
	var then Config
	_ = json.Unmarshal(b.Sections.Clonarr.Config, &then)
	then.Instances = append(then.Instances, Instance{ID: "gone1", Name: "Gone", Type: "radarr"})
	b.Sections.Clonarr.Config, _ = json.Marshal(then)
	p, err := PlanClonarrRestore(dir, cs.Get(), b)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Stores {
		if s.Store == "library" && (s.Skipped != 0 || len(s.Items.Added) != 4) {
			t.Fatalf("library preview with the config %+v", s)
		}
	}
	if a := p.LibraryAlone; a.Skipped != 1 || len(a.Items.Added) != 3 {
		t.Fatalf("library preview without the config %+v", a)
	}
	if _, err := ApplyClonarrRestore(dir, cs, b, []string{"library"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "library/gone1")); !os.IsNotExist(err) {
		t.Fatal("settings of an instance clonarr does not have were written")
	}
	if _, err := os.Stat(filepath.Join(dir, "library/inst1/upgrade-settings.json")); err != nil {
		t.Fatal("library settings not restored")
	}
}

func TestClonarrRestoreRefusesFilesOutsideTheStores(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	b, err := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	b.Sections.Clonarr.Files["auth.json"] = json.RawMessage(`{"evil":true}`)
	b.Sections.Clonarr.Files["profiles/../auth.json"] = json.RawMessage(`{"evil":true}`)
	b.Sections.Clonarr.Files["library/inst1/../../auth.json"] = json.RawMessage(`{"evil":true}`)
	if _, err := ApplyClonarrRestore(dir, cs, b, ClonarrStores, nil); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "auth.json")); strings.Contains(string(data), "evil") {
		t.Fatal("restore wrote auth.json")
	}
}

func TestFileLabels(t *testing.T) {
	now := &Config{Instances: []Instance{{ID: "r1", Name: "Radarr 4K"}}}
	then := &Config{Instances: []Instance{{ID: "r1", Name: "Old name"}, {ID: "s1", Name: "Sonarr"}}}
	label := fileLabels(now, then)
	cases := []struct {
		rel, raw, want string
	}{
		{"custom/json/radarr/cf/my-format-radarr.json", `{"name":"My Format"}`, "Radarr format: My Format"},
		{"custom/json/sonarr/cf-groups/audio-sonarr.json", `{"name":"[Audio] Channels"}`, "Sonarr format group: [Audio] Channels"},
		{"custom/json/radarr/cf/broken-radarr.json", `not json`, "Radarr format: broken-radarr"},
		{"library/r1/upgrade-settings.json", `{}`, "Radarr 4K: Upgrade Search settings"},
		{"library/s1/rename-auto.json", `{}`, "Sonarr: Automatic rename"},
		{"library/gone/upgrade-settings.json", `{}`, "gone: Upgrade Search settings"},
		{"library/overview-cards.json", `{}`, "Overview cards"},
	}
	for _, c := range cases {
		if got := label(c.rel, json.RawMessage(c.raw)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.rel, got, c.want)
		}
	}
}
