package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func scheduleTestApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	cs := NewConfigStore(dir)
	if err := cs.Update(func(c *Config) {
		c.Instances = []Instance{
			{ID: "r1", Name: "Radarr", Type: "radarr"},
			{ID: "s1", Name: "Sonarr", Type: "sonarr"},
			{ID: "p1", Name: "Prowlarr", Type: "prowlarr"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	return &App{Config: cs, Backups: NewBackupStore(dir)}, dir
}

func fakeBuild(profiles map[string]string, fail map[string]bool) func(Instance) (*BackupFile, error) {
	return func(inst Instance) (*BackupFile, error) {
		if fail[inst.ID] {
			return nil, errors.New("connection refused")
		}
		return &BackupFile{Target: BackupTarget{Type: inst.Type, InstanceID: inst.ID, InstanceName: inst.Name},
			Summary:  BackupSummary{Profiles: 1},
			Sections: BackupSections{QualityProfiles: []byte(`[{"name":"` + profiles[inst.ID] + `"}]`)}}, nil
	}
}

func TestEffectiveBackupSettingsAndValidate(t *testing.T) {
	d := EffectiveBackupSettings(Config{})
	if !d.Auto || d.EveryHours != 24 || d.StartAt != "03:00" || d.Keep != 10 {
		t.Fatalf("defaults %+v", d)
	}
	for _, bad := range []BackupSettings{
		{EveryHours: 0, Keep: 10}, {EveryHours: 200, Keep: 10}, {EveryHours: 24, Keep: 0}, {EveryHours: 24, Keep: 101},
		{EveryHours: 5, Keep: 10, StartAt: "03:00"}, {EveryHours: 24, Keep: 10, StartAt: "3am"},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if (BackupSettings{EveryHours: 5, Keep: 10}).Validate() != nil || (BackupSettings{EveryHours: 6, Keep: 3, StartAt: "01:30"}).Validate() != nil {
		t.Fatal("good settings refused")
	}
}

func TestRunBackupSchedule(t *testing.T) {
	app, _ := scheduleTestApp(t)
	set := BackupSettings{Auto: true, EveryHours: 6, Keep: 10, Off: map[string]bool{}}
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	profiles := map[string]string{"r1": "HD", "s1": "WEB"}

	// The first call only sets when the first backup is due.
	if r := app.RunBackupSchedule(now, fakeBuild(profiles, nil)); r != nil {
		t.Fatalf("ran at once: %+v", r)
	}
	st, _ := app.Backups.ScheduleState()
	if st.Next == nil || !st.Next.Equal(now.Add(6*time.Hour)) {
		t.Fatalf("next %v", st.Next)
	}
	if r := app.RunBackupSchedule(now.Add(time.Hour), fakeBuild(profiles, nil)); r != nil {
		t.Fatal("ran before it was due")
	}
	// Due: both Arrs, not Prowlarr.
	at := now.Add(6 * time.Hour)
	res := app.RunBackupSchedule(at, fakeBuild(profiles, nil))
	if len(res) != 2 || res[0].Info == nil || res[1].Info == nil || res[0].Info.Kind != BackupKindScheduled {
		t.Fatalf("first run %+v", res)
	}
	// Nothing changed: nothing written, the check still counts.
	at = at.Add(6 * time.Hour)
	res = app.RunBackupSchedule(at, fakeBuild(profiles, nil))
	if !res[0].Unchanged || !res[1].Unchanged || res[0].Info != nil {
		t.Fatalf("unchanged run %+v", res)
	}
	st, _ = app.Backups.ScheduleState()
	if row := st.Rows["r1"]; row.LastCheck == nil || !row.LastCheck.Equal(at) || !row.LastUnchanged || row.LastWritten == nil || row.LastWritten.Equal(at) {
		t.Fatalf("row %+v", row)
	}
	// One changed, one off, one failing.
	profiles["r1"] = "HD changed"
	set.Off = map[string]bool{"s1": true}
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	at = at.Add(6 * time.Hour)
	res = app.RunBackupSchedule(at, fakeBuild(profiles, nil))
	if len(res) != 1 || res[0].Instance.ID != "r1" || res[0].Info == nil {
		t.Fatalf("changed run %+v", res)
	}
	set.Off = nil
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	at = at.Add(6 * time.Hour)
	res = app.RunBackupSchedule(at, fakeBuild(profiles, map[string]bool{"s1": true}))
	if len(res) != 2 || res[1].Err == nil {
		t.Fatalf("failing run %+v", res)
	}
	st, _ = app.Backups.ScheduleState()
	if st.Rows["s1"].LastError == "" || st.Rows["r1"].LastError != "" {
		t.Fatalf("rows %+v", st.Rows)
	}
	list, _ := app.Backups.List("radarr")
	if len(list) != 2 {
		t.Fatalf("radarr backups %d", len(list))
	}
	// Turned off: nothing runs.
	set.Auto = false
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	_ = app.RescheduleBackups(set, at)
	if r := app.RunBackupSchedule(at.Add(48*time.Hour), fakeBuild(profiles, nil)); r != nil {
		t.Fatal("ran while off")
	}
}

func TestRunBackupScheduleKeep(t *testing.T) {
	app, _ := scheduleTestApp(t)
	set := BackupSettings{Auto: true, EveryHours: 1, Keep: 2, Off: map[string]bool{"s1": true}}
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	_ = app.RescheduleBackups(set, at)
	for i := 0; i < 5; i++ {
		at = at.Add(time.Hour)
		app.RunBackupSchedule(at, fakeBuild(map[string]string{"r1": strings.Repeat("x", i+1)}, nil))
	}
	if list, _ := app.Backups.List("radarr"); len(list) != 2 {
		t.Fatalf("kept %d, want 2", len(list))
	}
}

func TestBackupNotice(t *testing.T) {
	r := []BackupRunResult{
		{Instance: Instance{Name: "Radarr"}, Info: &BackupInfo{Summary: BackupSummary{Profiles: 3, CustomFormats: 40}}},
		{Instance: Instance{Name: "Sonarr"}, Unchanged: true},
	}
	title, msg, _, failed := BackupNotice(r)
	if failed || title != "Backup saved" || !strings.Contains(msg, "Radarr: 3 profiles, 40 custom formats") || !strings.Contains(msg, "Sonarr: no changes") {
		t.Fatalf("%s / %s", title, msg)
	}
	r = append(r, BackupRunResult{Instance: Instance{Name: "4K"}, Err: errors.New("timeout")})
	title, msg, _, failed = BackupNotice(r)
	if !failed || title != "Backup failed" || !strings.HasPrefix(msg, "**Failed**\n- **4K**: timeout") {
		t.Fatalf("%s / %s", title, msg)
	}
}

func TestBackupsMigrationTurnsOnFailureNotices(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "clonarr.json", `{"instances":[],"autoSync":{"notificationAgents":[
		{"id":"a","name":"A","type":"discord","enabled":true,"events":{"onSyncFailure":true}},
		{"id":"b","name":"B","type":"discord","enabled":true,"events":{}}]}}`)
	cs := NewConfigStore(dir)
	if err := cs.Load(); err != nil {
		t.Fatal(err)
	}
	c := cs.Get()
	if c.Backups == nil || !c.Backups.Auto || !c.AutoSync.NotificationAgents[0].Events.OnBackupFailure || c.AutoSync.NotificationAgents[1].Events.OnBackupFailure {
		t.Fatalf("%+v %+v", c.Backups, c.AutoSync.NotificationAgents)
	}
	// Once only: turned off by the user, it stays off.
	_ = cs.Update(func(c *Config) { c.AutoSync.NotificationAgents[0].Events.OnBackupFailure = false })
	cs2 := NewConfigStore(dir)
	_ = cs2.Load()
	if cs2.Get().AutoSync.NotificationAgents[0].Events.OnBackupFailure {
		t.Fatal("migration ran again")
	}
}

func TestRunBackupScheduleKeepsASaveMadeDuringTheRun(t *testing.T) {
	app, _ := scheduleTestApp(t)
	set := BackupSettings{Auto: true, EveryHours: 24, StartAt: "03:00", Keep: 10}
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	_ = app.Backups.UpdateScheduleState(func(s *BackupScheduleState) { p := at.Add(-time.Minute); s.Next = &p })
	saved := BackupSettings{Auto: true, EveryHours: 1, Keep: 10}
	build := func(inst Instance) (*BackupFile, error) {
		if inst.ID == "r1" { // the user saves new settings while the run goes
			_ = app.Config.Update(func(c *Config) { c.Backups = &saved })
			_ = app.RescheduleBackups(saved, at)
		}
		return fakeBuild(map[string]string{}, nil)(inst)
	}
	app.RunBackupSchedule(at, build)
	st, _ := app.Backups.ScheduleState()
	if st.Next == nil || !st.Next.Equal(at.Add(time.Hour)) {
		t.Fatalf("next %v, want the slot of the saved settings", st.Next)
	}
}

func TestRescheduleBackupsPrunesToANewKeep(t *testing.T) {
	app, _ := scheduleTestApp(t)
	set := BackupSettings{Auto: true, EveryHours: 1, Keep: 10, Off: map[string]bool{"s1": true}}
	_ = app.Config.Update(func(c *Config) { c.Backups = &set })
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	_ = app.RescheduleBackups(set, at)
	for i := 0; i < 5; i++ {
		at = at.Add(time.Hour)
		app.RunBackupSchedule(at, fakeBuild(map[string]string{"r1": strings.Repeat("x", i+1)}, nil))
	}
	m := &BackupFile{Kind: BackupKindManual, Target: BackupTarget{Type: "radarr", InstanceID: "r1", InstanceName: "Radarr"}}
	if _, err := app.Backups.Write(m); err != nil {
		t.Fatal(err)
	}
	set.Keep = 2
	_ = app.RescheduleBackups(set, at)
	list, _ := app.Backups.List("radarr")
	manual := 0
	for _, b := range list {
		if b.Kind == BackupKindManual {
			manual++
		}
	}
	if len(list) != 3 || manual != 1 {
		t.Fatalf("after Keep 2: %d files, %d manual", len(list), manual)
	}
}

func TestClonarrRestoreKeepsTheScheduleWhenTheBackupHasNone(t *testing.T) {
	dir, cs := clonarrTestDir(t)
	b, err := BuildClonarrBackup(dir, cs.Get(), "t", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	// A backup from before scheduled backups.
	m := configMap(b.Sections.Clonarr.Config)
	delete(m, "backups")
	b.Sections.Clonarr.Config, _ = json.Marshal(m)
	set := BackupSettings{Auto: false, EveryHours: 6, Keep: 50}
	_ = cs.Update(func(c *Config) { c.Backups = &set })
	if _, err := ApplyClonarrRestore(dir, cs, b, []string{"config"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := cs.Get().Backups; got == nil || got.Auto || got.Keep != 50 {
		t.Fatalf("schedule after restore %+v", got)
	}
}
