package core

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newTestLibraryStore(t *testing.T) (*LibraryStore, *time.Time) {
	t.Helper()
	s := NewLibraryStore(t.TempDir())
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

const inst = "a1b2c3d4e5f60718293a4b5c6d7e8f90"

func intp(v int) *int { return &v }

// A file that is gone at the next read is kept, so an upgrade read from the
// history later can still find the score of the file it replaced.
func TestSnapshotRetiresFilesThatAreGone(t *testing.T) {
	s, now := newTestLibraryStore(t)
	if err := s.UpdateSnapshot(inst, "radarr", []LibraryFile{
		{Item: 1, File: 10, Size: 800, Quality: "DVD", Score: 860, CFs: []int{3}},
		{Item: 2, File: 20, Size: 900, Quality: "WEBDL-1080p", Score: 4830},
	}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	// Movie 1 was upgraded: file 10 is gone, file 11 is new.
	if err := s.UpdateSnapshot(inst, "radarr", []LibraryFile{
		{Item: 1, File: 11, Size: 5000, Quality: "Bluray-1080p", Score: 1800},
		{Item: 2, File: 20, Size: 900, Quality: "WEBDL-1080p", Score: 4830},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(inst)
	if err != nil || snap == nil {
		t.Fatalf("snapshot: %v, %v", snap, err)
	}
	if len(snap.Files) != 2 || len(snap.Retired) != 1 || snap.Retired[0].File != 10 {
		t.Fatalf("want 2 current and file 10 retired, got %+v / %+v", snap.Files, snap.Retired)
	}
	if !snap.Retired[0].RetiredAt.Equal(*now) || !snap.TakenAt.Equal(*now) {
		t.Errorf("retired at %v, taken at %v, want %v", snap.Retired[0].RetiredAt, snap.TakenAt, *now)
	}

	old, err := s.FindReplaced(inst, 1, 800)
	if err != nil || old == nil || old.Score != 860 || old.Quality != "DVD" {
		t.Errorf("replaced file: %+v, %v", old, err)
	}
	if got, _ := s.FindReplaced(inst, 1, 801); got != nil {
		t.Errorf("a different size is a different file, got %+v", got)
	}
	if got, _ := s.FindReplaced(inst, 3, 800); got != nil {
		t.Errorf("a different item must not match, got %+v", got)
	}
}

// If the history is read before the next library read, the replaced file is
// still among the current ones.
func TestFindReplacedFallsBackToCurrentFiles(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	_ = s.UpdateSnapshot(inst, "sonarr", []LibraryFile{{Item: 5, File: 50, Season: 1, Size: 600, Score: 0}})
	f, err := s.FindReplaced(inst, 5, 600)
	if err != nil || f == nil || f.File != 50 {
		t.Errorf("want file 50 from the current read, got %+v, %v", f, err)
	}
}

// Two retired files of the same series with the same size: the one retired
// last is the one an upgrade just replaced.
func TestFindReplacedPrefersTheLatestRetired(t *testing.T) {
	s, now := newTestLibraryStore(t)
	_ = s.UpdateSnapshot(inst, "sonarr", []LibraryFile{{Item: 5, File: 50, Size: 600, Score: 10}})
	*now = now.Add(time.Hour)
	_ = s.UpdateSnapshot(inst, "sonarr", []LibraryFile{{Item: 5, File: 51, Size: 600, Score: 20}})
	*now = now.Add(time.Hour)
	_ = s.UpdateSnapshot(inst, "sonarr", []LibraryFile{{Item: 5, File: 52, Size: 700, Score: 30}})
	f, _ := s.FindReplaced(inst, 5, 600)
	if f == nil || f.File != 51 {
		t.Errorf("want file 51 (retired last), got %+v", f)
	}
}

func TestRetiredFilesExpireAndComeBack(t *testing.T) {
	s, now := newTestLibraryStore(t)
	s.RetiredKeep = 48 * time.Hour
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 1, File: 10, Size: 1}, {Item: 2, File: 20, Size: 2}})
	*now = now.Add(time.Hour)
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{})
	// File 20 comes back (a rescan found it again): it is current, not retired.
	*now = now.Add(time.Hour)
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 2, File: 20, Size: 2}})
	snap, _ := s.Snapshot(inst)
	if len(snap.Retired) != 1 || snap.Retired[0].File != 10 || snap.Files[0].RetiredAt != nil {
		t.Fatalf("want only file 10 retired, got %+v / %+v", snap.Retired, snap.Files)
	}
	// Past RetiredKeep it is dropped.
	*now = now.Add(72 * time.Hour)
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 2, File: 20, Size: 2}})
	snap, _ = s.Snapshot(inst)
	if len(snap.Retired) != 0 {
		t.Errorf("retired files past the keep time should be gone, got %+v", snap.Retired)
	}
}

// An instance edited to point at the other app type starts over.
func TestSnapshotStartsOverWhenTheAppTypeChanges(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 1, File: 10, Size: 1}})
	_ = s.UpdateSnapshot(inst, "sonarr", []LibraryFile{{Item: 7, File: 70, Size: 2}})
	snap, _ := s.Snapshot(inst)
	if snap.AppType != "sonarr" || len(snap.Retired) != 0 {
		t.Errorf("want a fresh sonarr read, got %+v", snap)
	}
}

func TestNoSnapshotYet(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	snap, err := s.Snapshot(inst)
	if err != nil || snap != nil {
		t.Errorf("want nil and no error, got %+v, %v", snap, err)
	}
	f, err := s.FindReplaced(inst, 1, 1)
	if err != nil || f != nil {
		t.Errorf("want nil and no error, got %+v, %v", f, err)
	}
}

// Reading the same Arr history twice must not add the upgrades twice.
func TestEventsAreDedupedByKey(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	ev := []LibraryEvent{
		{Time: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC), Kind: LibraryEventUpgrade, Source: LibrarySourceArr,
			Item: 1, OldQuality: "DVD", NewQuality: "Bluray-1080p", OldScore: intp(860), NewScore: intp(1800), Key: "history:7"},
		{Kind: LibraryEventRename, Source: LibrarySourceClonarr, Item: 2, From: "a.mkv", To: "b.mkv", RunID: "r1"},
	}
	n, err := s.AppendEvents(inst, ev)
	if err != nil || n != 2 {
		t.Fatalf("first append: %d, %v", n, err)
	}
	n, err = s.AppendEvents(inst, ev[:1])
	if err != nil || n != 0 {
		t.Errorf("same key again: want 0 added, got %d, %v", n, err)
	}
	// Two keyless events with the same content are both kept: a rename done
	// twice is two renames.
	n, _ = s.AppendEvents(inst, ev[1:])
	if n != 1 {
		t.Errorf("keyless event: want 1 added, got %d", n)
	}
	all, _ := s.ListEvents(inst, time.Time{})
	if len(all) != 3 {
		t.Fatalf("want 3 events, got %d", len(all))
	}
	if all[0].Key != "history:7" || *all[0].OldScore != 860 {
		t.Errorf("events not in time order or not stored intact: %+v", all[0])
	}
	if all[1].Time.IsZero() {
		t.Error("an event without a time gets the current time")
	}
}

func TestListEventsFiltersAndOldEventsExpire(t *testing.T) {
	s, now := newTestLibraryStore(t)
	s.EventKeep = 30 * 24 * time.Hour
	day := func(d int) time.Time { return now.AddDate(0, 0, -d) }
	_, _ = s.AppendEvents(inst, []LibraryEvent{
		{Time: day(40), Kind: LibraryEventUpgrade, Item: 1},
		{Time: day(10), Kind: LibraryEventUpgrade, Item: 2},
		{Time: day(5), Kind: LibraryEventRename, Item: 3},
		{Time: day(1), Kind: LibraryEventSearch, Item: 4},
	})
	all, _ := s.ListEvents(inst, time.Time{})
	if len(all) != 3 {
		t.Errorf("the 40-day-old event is past EventKeep, want 3 kept, got %d", len(all))
	}
	recent, _ := s.ListEvents(inst, day(7))
	if len(recent) != 2 {
		t.Errorf("since 7 days: want 2, got %d", len(recent))
	}
	ups, _ := s.ListEvents(inst, time.Time{}, LibraryEventUpgrade, LibraryEventRename)
	if len(ups) != 2 || ups[0].Item != 2 || ups[1].Item != 3 {
		t.Errorf("kind filter: %+v", ups)
	}
}

func TestHistoryCursorOnlyMovesForward(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	if c, err := s.HistoryCursor(inst); err != nil || !c.IsZero() {
		t.Fatalf("new instance: %v, %v", c, err)
	}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	_ = s.SetHistoryCursor(inst, t1)
	_ = s.SetHistoryCursor(inst, t1.Add(-time.Hour))
	if c, _ := s.HistoryCursor(inst); !c.Equal(t1) {
		t.Errorf("cursor moved back: %v", c)
	}
	// Events and cursor share a file: appending must not lose the cursor.
	_, _ = s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventGrab, Item: 1}})
	if c, _ := s.HistoryCursor(inst); !c.Equal(t1) {
		t.Errorf("cursor lost after append: %v", c)
	}
}

// An instance id is used as a folder name, so anything that could leave the
// library folder is refused before touching the disk.
func TestBadInstanceIDsAreRefused(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	for _, id := range []string{"", "..", "../x", "a/b", `a\b`, "a b", "x.json"} {
		if err := s.UpdateSnapshot(id, "radarr", nil); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("UpdateSnapshot(%q): want ErrBadInstanceID, got %v", id, err)
		}
		if _, err := s.AppendEvents(id, nil); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("AppendEvents(%q): want ErrBadInstanceID, got %v", id, err)
		}
		if err := s.RemoveInstance(id); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("RemoveInstance(%q): want ErrBadInstanceID, got %v", id, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(s.dir))
	for _, e := range entries {
		if e.Name() != "library" {
			t.Errorf("something was written outside the library folder: %s", e.Name())
		}
	}
}

func TestRemoveInstance(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	_ = s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 1, File: 1}})
	_, _ = s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventRename}})
	if err := s.RemoveInstance(inst); err != nil {
		t.Fatal(err)
	}
	if snap, _ := s.Snapshot(inst); snap != nil {
		t.Error("snapshot left behind")
	}
	if ev, _ := s.ListEvents(inst, time.Time{}); len(ev) != 0 {
		t.Error("events left behind")
	}
}

// A damaged file is reported, not silently treated as an empty library (which
// would retire every file and lose the history).
func TestDamagedFileIsAnError(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	dir := filepath.Join(s.dir, inst)
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "files.json"), []byte("{not json"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "events.json"), []byte("[1,2"), 0600)
	if err := s.UpdateSnapshot(inst, "radarr", nil); err == nil {
		t.Error("UpdateSnapshot over a damaged file: want an error")
	}
	if _, err := s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventRename}}); err == nil {
		t.Error("AppendEvents over a damaged file: want an error")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "files.json")); string(data) != "{not json" {
		t.Error("the damaged file was overwritten")
	}
}

func TestConcurrentAppends(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventSearch, Item: i}})
		}(i)
	}
	wg.Wait()
	all, err := s.ListEvents(inst, time.Time{})
	if err != nil || len(all) != 20 {
		t.Errorf("want 20 events after concurrent appends, got %d, %v", len(all), err)
	}
}
