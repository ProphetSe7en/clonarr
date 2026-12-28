package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeBackupArr struct {
	answers map[string]string
	status  map[string]int
}

func (f *fakeBackupArr) DoRequest(method, path string, body any) ([]byte, int, error) {
	if method != http.MethodGet {
		return nil, 0, fmt.Errorf("backup must only read, got %s %s", method, path)
	}
	a, ok := f.answers[path]
	if !ok {
		return nil, 0, fmt.Errorf("no answer for %s", path)
	}
	st := 200
	if s, ok := f.status[path]; ok {
		st = s
	}
	return []byte(a), st, nil
}

func newFakeBackupArr() *fakeBackupArr {
	return &fakeBackupArr{answers: map[string]string{
		"/qualityprofile":    `[{"id":1,"name":"HD","minUpgradeFormatScore":10,"someFieldClonarrDoesNotModel":true},{"id":2,"name":"UHD"}]`,
		"/customformat":      `[{"id":5,"name":"DV"}]`,
		"/config/naming":     `{"renameMovies":true,"standardMovieFormat":"{Movie Title}"}`,
		"/qualitydefinition": `[{"id":1,"title":"Bluray-1080p","minSize":1}]`,
	}, status: map[string]int{}}
}

func TestBuildArrBackup(t *testing.T) {
	inst := Instance{ID: "inst1", Name: "Radarr (Main)", Type: "radarr"}
	cfg := Config{
		AutoSync: AutoSyncConfig{Rules: []AutoSyncRule{
			{ID: "r1", InstanceID: "inst1", ArrProfileID: 1},
			{ID: "r2", InstanceID: "other", ArrProfileID: 1},
		}},
		SyncHistory: []SyncHistoryEntry{
			{InstanceID: "inst1", ArrProfileID: 1, LastSync: "2026-12-01T00:00:00Z", ProfileName: "old"},
			{InstanceID: "inst1", ArrProfileID: 1, LastSync: "2026-12-02T00:00:00Z", ProfileName: "new"},
			{InstanceID: "other", ArrProfileID: 1, LastSync: "2026-12-03T00:00:00Z"},
		},
	}
	b, err := BuildArrBackup(newFakeBackupArr(), inst, cfg, "3.9.0", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	if b.Summary != (BackupSummary{Profiles: 2, CustomFormats: 1, Naming: true, QualitySizes: 1, SyncRules: 1}) {
		t.Errorf("summary: %+v", b.Summary)
	}
	if !strings.Contains(string(b.Sections.QualityProfiles), "someFieldClonarrDoesNotModel") {
		t.Error("profiles should be kept as the Arr returned them")
	}
	if len(b.Sections.SyncRules) != 1 || b.Sections.SyncRules[0].ID != "r1" {
		t.Errorf("rules: %+v", b.Sections.SyncRules)
	}
	if len(b.Sections.SyncHistory) != 1 || b.Sections.SyncHistory[0].ProfileName != "new" {
		t.Errorf("history should be the latest sync of the rule's profile: %+v", b.Sections.SyncHistory)
	}
	if b.Target != (BackupTarget{Type: "radarr", InstanceID: "inst1", InstanceName: "Radarr (Main)"}) || b.ClonarrVersion != "3.9.0" {
		t.Errorf("target: %+v %s", b.Target, b.ClonarrVersion)
	}

	// A failed read fails the backup.
	f := newFakeBackupArr()
	f.status["/config/naming"] = 500
	if _, err := BuildArrBackup(f, inst, cfg, "", BackupKindManual); err == nil || !strings.Contains(err.Error(), "naming") {
		t.Errorf("failed read: %v", err)
	}
	f = newFakeBackupArr()
	f.answers["/customformat"] = `{"message":"nope"}`
	if _, err := BuildArrBackup(f, inst, cfg, "", BackupKindManual); err == nil {
		t.Error("an object where a list belongs should fail")
	}
}

func TestBackupStoreWriteListReadDelete(t *testing.T) {
	dir := t.TempDir()
	s := NewBackupStore(dir)
	clock := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	inst := Instance{ID: "inst1", Name: "Radarr (Main)", Type: "radarr"}
	b, err := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "3.9.0", BackupKindManual)
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.Write(b)
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != "radarr-inst1/radarr-main-20261226-120000.json" || info.Summary.Profiles != 2 {
		t.Fatalf("info: %+v", info)
	}
	fi, err := os.Stat(filepath.Join(dir, "backups", "radarr-inst1", "radarr-main-20261226-120000.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	// Same second: a second file, not an overwrite.
	b2, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "3.9.0", BackupKindManual)
	if info2, err := s.Write(b2); err != nil || info2.Path == info.Path {
		t.Fatalf("second write: %+v %v", info2, err)
	}

	// A version 1 file dropped in another folder is listed; other types,
	// broken files and the clonarr folder are not.
	v1 := `{"_clonarrBackup":true,"version":2,"instanceName":"Old","instanceType":"radarr","exportedAt":"2026-06-01T00:00:00Z","profiles":[{"id":1,"name":"HD"}],"customFormats":[]}`
	os.MkdirAll(filepath.Join(dir, "backups", "imported"), 0o700)
	os.WriteFile(filepath.Join(dir, "backups", "imported", "old.json"), []byte(v1), 0o600)
	os.WriteFile(filepath.Join(dir, "backups", "imported", "broken.json"), []byte("{"), 0o600)
	os.WriteFile(filepath.Join(dir, "backups", "imported", "sonarr.json"), []byte(strings.Replace(v1, `"radarr"`, `"sonarr"`, 1)), 0o600)
	os.MkdirAll(filepath.Join(dir, "backups", "clonarr"), 0o700)
	os.WriteFile(filepath.Join(dir, "backups", "clonarr", "x.json"), []byte(v1), 0o600)
	list, err := s.List("radarr")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[2].Path != "imported/old.json" || list[2].SchemaVersion != 1 || list[2].Summary.Profiles != 1 {
		t.Fatalf("list: %+v", list)
	}
	if l, _ := s.List("sonarr"); len(l) != 1 {
		t.Errorf("sonarr list: %+v", l)
	}

	data, rb, err := s.Read(info.Path)
	if err != nil || rb.Target.InstanceID != "inst1" || !json.Valid(data) {
		t.Fatalf("read: %v %+v", err, rb)
	}
	for _, bad := range []string{"../x.json", "radarr-inst1/../../x.json", "clonarr/missing.json", "radarr-inst1", "radarr-inst1/.backup.json", "/etc/passwd", "a/b/c.json", `radarr-inst1\x.json`} {
		if _, _, err := s.Read(bad); !errors.Is(err, ErrBackupNotFound) {
			t.Errorf("read %q: %v", bad, err)
		}
	}
	if err := s.Delete("imported/broken.json"); !errors.Is(err, ErrBackupNotABackup) {
		t.Errorf("deleting a file that is not a backup: %v", err)
	}
	if err := s.Delete(info.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(info.Path); !errors.Is(err, ErrBackupNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestBackupStorePrunesToKeep(t *testing.T) {
	s := NewBackupStore(t.TempDir())
	s.keep = 3
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	inst := Instance{ID: "inst1", Name: "Sonarr", Type: "sonarr"}
	for i := 0; i < 5; i++ {
		b, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "", BackupKindScheduled)
		if _, err := s.Write(b); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Hour)
	}
	list, _ := s.List("sonarr")
	if len(list) != 3 || !list[0].CreatedAt.Equal(time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)) || !list[2].CreatedAt.Equal(time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("kept: %+v", list)
	}
}

// Backups taken by hand, before a restore and on a schedule are counted
// apart: a run of restores never pushes out a backup taken by hand.
func TestBackupStoreKeepsGroupsApart(t *testing.T) {
	s := NewBackupStore(t.TempDir())
	s.keep = 2
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	inst := Instance{ID: "inst1", Name: "Sonarr", Type: "sonarr"}
	write := func(kind string, n int) {
		for i := 0; i < n; i++ {
			b, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "", kind)
			if _, err := s.Write(b); err != nil {
				t.Fatal(err)
			}
			clock = clock.Add(time.Hour)
		}
	}
	count := func() map[string]int {
		list, _ := s.List("sonarr")
		n := map[string]int{}
		for _, i := range list {
			n[i.Kind]++
		}
		return n
	}
	write(BackupKindManual, 2)
	write(BackupKindBeforeRestore, 4)
	write(BackupKindScheduled, 3)
	if n := count(); n[BackupKindManual] != 2 || n[BackupKindBeforeRestore] != 2 || n[BackupKindScheduled] != 2 {
		t.Fatalf("kept: %v", n)
	}
	s.keep = 1
	s.PruneAll()
	if n := count(); n[BackupKindManual] != 1 || n[BackupKindBeforeRestore] != 1 || n[BackupKindScheduled] != 1 {
		t.Fatalf("after PruneAll: %v", n)
	}
}

func TestBackupContentHash(t *testing.T) {
	inst := Instance{ID: "inst1", Name: "Radarr", Type: "radarr"}
	a, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "1", BackupKindManual)
	b, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "2", BackupKindScheduled)
	b.CreatedAt = time.Now()
	if BackupContentHash(a) != BackupContentHash(b) {
		t.Error("same content, different when and why: same hash")
	}
	f := newFakeBackupArr()
	f.answers["/customformat"] = `[{"id":5,"name":"DV HDR10"}]`
	c, _ := BuildArrBackup(f, inst, Config{}, "1", BackupKindManual)
	if BackupContentHash(a) == BackupContentHash(c) {
		t.Error("a changed format should change the hash")
	}
	f = newFakeBackupArr()
	f.answers["/customformat"] = "[ {\"id\": 5, \"name\": \"DV\"} ]"
	d, _ := BuildArrBackup(f, inst, Config{}, "1", BackupKindManual)
	if BackupContentHash(a) != BackupContentHash(d) {
		t.Error("whitespace should not change the hash")
	}
}

// Pruning leaves backups of anything else and the file just written, even
// when other files in the folder claim a later time.
func TestBackupStorePruneLeavesOthersAndTheNewFile(t *testing.T) {
	dir := t.TempDir()
	s := NewBackupStore(dir)
	s.keep = 2
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	inst := Instance{ID: "inst1", Name: "Radarr", Type: "radarr"}
	folder := filepath.Join(dir, "backups", "radarr-inst1")
	os.MkdirAll(folder, 0o700)
	// Put there by hand: an earlier download and a backup of another instance.
	v1 := `{"_clonarrBackup":true,"version":2,"instanceName":"Old","instanceType":"radarr","exportedAt":"2020-01-01T00:00:00Z","profiles":[],"customFormats":[]}`
	os.WriteFile(filepath.Join(folder, "hand.json"), []byte(v1), 0o600)
	future := clock.Add(48 * time.Hour)
	for i := 0; i < 2; i++ {
		b, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "", BackupKindManual)
		b.CreatedAt = future.Add(time.Duration(i) * time.Hour)
		if _, err := s.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := BuildArrBackup(newFakeBackupArr(), inst, Config{}, "", BackupKindManual)
	info, err := s.Write(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", info.Path)); err != nil {
		t.Errorf("the file just written was pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, "hand.json")); err != nil {
		t.Errorf("a file put there by hand was pruned: %v", err)
	}
}

// A backup from a newer clonarr is refused; the head reader gives the same
// as a full read without the sections.
func TestBackupParseVersionsAndHead(t *testing.T) {
	if _, err := ParseBackup([]byte(`{"_clonarrBackup":true,"schemaVersion":3,"target":{"type":"radarr"}}`)); !errors.Is(err, ErrBackupTooNew) {
		t.Errorf("newer schema: %v", err)
	}
	dir := t.TempDir()
	s := NewBackupStore(dir)
	b, _ := BuildArrBackup(newFakeBackupArr(), Instance{ID: "i", Name: "R", Type: "radarr"}, Config{AutoSync: AutoSyncConfig{Rules: []AutoSyncRule{{ID: "r", InstanceID: "i"}}}}, "3.9.0", BackupKindManual)
	info, err := s.Write(b)
	if err != nil {
		t.Fatal(err)
	}
	h, err := readBackupHead(filepath.Join(dir, "backups", info.Path))
	if err != nil {
		t.Fatal(err)
	}
	if h.Target != b.Target || h.Summary != b.Summary || !h.CreatedAt.Equal(b.CreatedAt) || h.ClonarrVersion != "3.9.0" || len(h.Sections.QualityProfiles) != 0 {
		t.Errorf("head: %+v", h)
	}
}

// The hash leaves out what a sync changes on a rule by itself.
func TestBackupContentHashIgnoresRuleBookkeeping(t *testing.T) {
	inst := Instance{ID: "i", Name: "R", Type: "radarr"}
	cfg := Config{AutoSync: AutoSyncConfig{Rules: []AutoSyncRule{{ID: "r", InstanceID: "i", LastSyncTime: "1"}}}}
	a, _ := BuildArrBackup(newFakeBackupArr(), inst, cfg, "", BackupKindManual)
	cfg.AutoSync.Rules[0].LastSyncTime, cfg.AutoSync.Rules[0].UpdatedAt = "2", "x"
	b, _ := BuildArrBackup(newFakeBackupArr(), inst, cfg, "", BackupKindManual)
	if BackupContentHash(a) != BackupContentHash(b) {
		t.Error("a new sync time alone should not change the hash")
	}
}
