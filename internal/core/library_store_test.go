package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func mustSnap(t *testing.T, s *LibraryStore, appType string, files ...LibraryFile) {
	t.Helper()
	if err := s.UpdateSnapshot(inst, appType, files, false); err != nil {
		t.Fatal(err)
	}
}

func finder(t *testing.T, s *LibraryStore) *ReplacedFinder {
	t.Helper()
	rf, err := s.ReplacedFinder(inst)
	if err != nil {
		t.Fatal(err)
	}
	return rf
}

// A file that is gone at the next read is kept, so an upgrade read from the
// history later can still find the score of the file it replaced.
func TestSnapshotRetiresFilesThatAreGone(t *testing.T) {
	s, now := newTestLibraryStore(t)
	mustSnap(t, s, "radarr",
		LibraryFile{Item: 1, File: 10, Size: 800, Quality: "DVD", Score: intp(860), CFs: []int{3}},
		LibraryFile{Item: 2, File: 20, Size: 900, Quality: "WEBDL-1080p", Score: intp(4830)})
	upgradeAt := now.Add(2 * time.Hour)
	*now = now.Add(24 * time.Hour)
	// Movie 1 was upgraded: file 10 is gone, file 11 is new.
	mustSnap(t, s, "radarr",
		LibraryFile{Item: 1, File: 11, Size: 5000, Quality: "Bluray-1080p", Score: intp(1800)},
		LibraryFile{Item: 2, File: 20, Size: 900, Quality: "WEBDL-1080p", Score: intp(4830)})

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

	rf := finder(t, s)
	old := rf.Find(ReplacedQuery{Item: 1, Size: 800, At: upgradeAt})
	if old == nil || *old.Score != 860 || old.Quality != "DVD" {
		t.Errorf("replaced file: %+v", old)
	}
	if got := rf.Find(ReplacedQuery{Item: 1, Size: 801, At: upgradeAt}); got != nil {
		t.Errorf("a different size is a different file, got %+v", got)
	}
	if got := rf.Find(ReplacedQuery{Item: 3, Size: 800, At: upgradeAt}); got != nil {
		t.Errorf("a different item must not match, got %+v", got)
	}
}

// Two upgrades of the same episode, both replacing a file of the same size.
// Each delete must find the file it removed, not the one retired last.
func TestFindUsesTheTimeOfTheDelete(t *testing.T) {
	s, now := newTestLibraryStore(t)
	t0 := *now
	mustSnap(t, s, "sonarr", LibraryFile{Item: 5, File: 50, Episodes: []int{500}, Size: 600, Score: intp(10)})
	first := t0.Add(30 * time.Minute) // 50 replaced by 51
	*now = t0.Add(time.Hour)
	mustSnap(t, s, "sonarr", LibraryFile{Item: 5, File: 51, Episodes: []int{500}, Size: 600, Score: intp(20)})
	second := t0.Add(90 * time.Minute) // 51 replaced by 52
	*now = t0.Add(2 * time.Hour)
	mustSnap(t, s, "sonarr", LibraryFile{Item: 5, File: 52, Episodes: []int{500}, Size: 700, Score: intp(30)})

	rf := finder(t, s)
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: first}); f == nil || f.File != 50 {
		t.Errorf("first upgrade: want file 50, got %+v", f)
	}
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: second}); f == nil || f.File != 51 {
		t.Errorf("second upgrade: want file 51, got %+v", f)
	}
	// A delete after the last read whose file is not current any more: the
	// read after it has not happened, so nothing can be told.
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: t0.Add(3 * time.Hour)}); f != nil {
		t.Errorf("no file of that size was current at the delete, got %+v", f)
	}
}

// If the history is read before the next library read, the replaced file is
// still current; it only counts if the read is older than the delete.
func TestFindFallsBackToCurrentFilesOnlyBeforeTheRead(t *testing.T) {
	s, now := newTestLibraryStore(t)
	mustSnap(t, s, "sonarr", LibraryFile{Item: 5, File: 50, Episodes: []int{500}, Size: 600, Score: intp(0)})
	rf := finder(t, s)
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: now.Add(time.Hour)}); f == nil || f.File != 50 {
		t.Errorf("delete after the read: want current file 50, got %+v", f)
	}
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: now.Add(-time.Hour)}); f != nil {
		t.Errorf("file 50 was still there after that delete, so it is not the deleted one: got %+v", f)
	}
}

// Sonarr: same series, same size, different episodes are different files.
func TestFindMatchesTheEpisode(t *testing.T) {
	s, now := newTestLibraryStore(t)
	mustSnap(t, s, "sonarr",
		LibraryFile{Item: 5, File: 50, Episodes: []int{500}, Size: 600, Score: intp(1)},
		LibraryFile{Item: 5, File: 51, Episodes: []int{501, 502}, Size: 600, Score: intp(2)})
	rf := finder(t, s)
	at := now.Add(time.Hour)
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 502, Size: 600, At: at}); f == nil || f.File != 51 {
		t.Errorf("episode 502 is in file 51 (a two-episode file), got %+v", f)
	}
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 500, Size: 600, At: at}); f == nil || f.File != 50 {
		t.Errorf("episode 500 is in file 50, got %+v", f)
	}
	if f := rf.Find(ReplacedQuery{Item: 5, Episode: 599, Size: 600, At: at}); f != nil {
		t.Errorf("an episode in no file must not match, got %+v", f)
	}
}

// A file read without a score keeps "unknown", not 0.
func TestUnknownScoreStaysUnknown(t *testing.T) {
	s, now := newTestLibraryStore(t)
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 10, Size: 800})
	*now = now.Add(time.Hour)
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 11, Size: 900, Score: intp(0)})
	f := finder(t, s).Find(ReplacedQuery{Item: 1, Size: 800, At: now.Add(-time.Minute)})
	if f == nil || f.Score != nil {
		t.Errorf("want the file with an unknown score, got %+v", f)
	}
	snap, _ := s.Snapshot(inst)
	if snap.Files[0].Score == nil || *snap.Files[0].Score != 0 {
		t.Errorf("a real score of 0 must be kept as 0: %+v", snap.Files[0])
	}
}

func TestRetiredFilesExpireAndComeBack(t *testing.T) {
	s, now := newTestLibraryStore(t)
	s.RetiredKeep = 48 * time.Hour
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 10, Size: 1}, LibraryFile{Item: 2, File: 20, Size: 2})
	*now = now.Add(time.Hour)
	mustSnap(t, s, "radarr", LibraryFile{Item: 2, File: 20, Size: 2})
	// A file found again (a rescan) is current, not retired.
	*now = now.Add(time.Hour)
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 10, Size: 1}, LibraryFile{Item: 2, File: 20, Size: 2})
	snap, _ := s.Snapshot(inst)
	if len(snap.Retired) != 0 {
		t.Fatalf("file 10 came back, nothing should be retired: %+v", snap.Retired)
	}
	*now = now.Add(time.Hour)
	mustSnap(t, s, "radarr", LibraryFile{Item: 2, File: 20, Size: 2})
	// Past RetiredKeep it is dropped.
	*now = now.Add(72 * time.Hour)
	mustSnap(t, s, "radarr", LibraryFile{Item: 2, File: 20, Size: 2})
	snap, _ = s.Snapshot(inst)
	if len(snap.Retired) != 0 {
		t.Errorf("retired files past the keep time should be gone, got %+v", snap.Retired)
	}
}

// A failed or half read must not retire the library. It is refused unless
// forced; a small library is not guarded (removing a few files is normal).
func TestSuspiciousDropIsRefused(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	var full []LibraryFile
	for i := 0; i < 40; i++ {
		full = append(full, LibraryFile{Item: i, File: i, Size: 1})
	}
	mustSnap(t, s, "radarr", full...)
	if err := s.UpdateSnapshot(inst, "radarr", nil, false); !errors.Is(err, ErrSuspiciousDrop) {
		t.Errorf("empty read: want ErrSuspiciousDrop, got %v", err)
	}
	if err := s.UpdateSnapshot(inst, "radarr", full[:15], false); !errors.Is(err, ErrSuspiciousDrop) {
		t.Errorf("read with 15 of 40: want ErrSuspiciousDrop, got %v", err)
	}
	snap, _ := s.Snapshot(inst)
	if len(snap.Files) != 40 || len(snap.Retired) != 0 {
		t.Fatalf("a refused read must change nothing: %d files, %d retired", len(snap.Files), len(snap.Retired))
	}
	if err := s.UpdateSnapshot(inst, "radarr", full[:30], false); err != nil {
		t.Errorf("30 of 40 is a normal change: %v", err)
	}
	if err := s.UpdateSnapshot(inst, "radarr", nil, true); err != nil {
		t.Errorf("forced: %v", err)
	}

	s2, _ := newTestLibraryStore(t)
	_ = s2.UpdateSnapshot(inst, "radarr", full[:5], false)
	if err := s2.UpdateSnapshot(inst, "radarr", nil, false); err != nil {
		t.Errorf("a library of 5 emptied is not guarded: %v", err)
	}
}

// An instance pointed at another Arr starts over: its ids mean other titles,
// and its history ids would collide with the old keys.
func TestIdentityChangeStartsOver(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	a := LibraryIdentity{AppType: "radarr", URL: "http://radarr:7878"}
	if reset, err := s.CheckIdentity(inst, a); err != nil || reset {
		t.Fatalf("first identity: reset=%v, %v", reset, err)
	}
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 10, Size: 1})
	cursor := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	_, _ = s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventUpgrade, Key: "history:1"}}, cursor)

	if reset, _ := s.CheckIdentity(inst, a); reset {
		t.Error("the same identity must not start over")
	}
	if reset, err := s.CheckIdentity(inst, LibraryIdentity{AppType: "radarr", URL: "http://radarr4k:7878"}); err != nil || !reset {
		t.Fatalf("another address: want a reset, got %v, %v", reset, err)
	}
	if snap, _ := s.Snapshot(inst); snap != nil {
		t.Error("snapshot of the old Arr left behind")
	}
	if c, _ := s.HistoryCursor(inst); !c.IsZero() {
		t.Errorf("cursor of the old Arr left behind: %v", c)
	}
	// The new Arr's history id 1 is a different record and must be added.
	if n, _ := s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventUpgrade, Key: "history:1"}}, time.Time{}); n != 1 {
		t.Errorf("history:1 of the new Arr: want added, got %d", n)
	}
}

// Reading the same Arr history twice must not add the upgrades twice, and
// the cursor is written with the events.
func TestEventsAreDedupedAndTheCursorGoesWithThem(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	t1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	ev := []LibraryEvent{
		{Time: t1, Kind: LibraryEventUpgrade, Source: LibrarySourceArr,
			Item: 1, OldQuality: "DVD", NewQuality: "Bluray-1080p", OldScore: intp(860), NewScore: intp(1800), Key: "history:7"},
		{Kind: LibraryEventRename, Source: LibrarySourceClonarr, Item: 2, From: "a.mkv", To: "b.mkv", RunID: "r1"},
	}
	n, err := s.AppendEvents(inst, ev, t1)
	if err != nil || n != 2 {
		t.Fatalf("first append: %d, %v", n, err)
	}
	if c, _ := s.HistoryCursor(inst); !c.Equal(t1) {
		t.Errorf("cursor = %v, want %v", c, t1)
	}
	n, _ = s.AppendEvents(inst, ev[:1], t1.Add(-time.Hour))
	if n != 0 {
		t.Errorf("same key again: want 0 added, got %d", n)
	}
	if c, _ := s.HistoryCursor(inst); !c.Equal(t1) {
		t.Errorf("cursor moved back: %v", c)
	}
	// Keyless events are all kept: a rename done twice is two renames.
	if n, _ = s.AppendEvents(inst, ev[1:], time.Time{}); n != 1 {
		t.Errorf("keyless event: want 1 added, got %d", n)
	}
	all, _ := s.ListEvents(inst, time.Time{})
	if len(all) != 3 || all[0].Key != "history:7" || *all[0].OldScore != 860 || all[1].Time.IsZero() {
		t.Errorf("events not stored intact or not in time order: %+v", all)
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
	}, time.Time{})
	all, _ := s.ListEvents(inst, time.Time{})
	if len(all) != 3 {
		t.Errorf("the 40-day-old event is past EventKeep, want 3 kept, got %d", len(all))
	}
	recent, _ := s.ListEvents(inst, day(7))
	if len(recent) != 2 {
		t.Errorf("since 7 days: want 2, got %d", len(recent))
	}
	picked, _ := s.ListEvents(inst, time.Time{}, LibraryEventUpgrade, LibraryEventRename)
	if len(picked) != 2 || picked[0].Item != 2 || picked[1].Item != 3 {
		t.Errorf("kind filter: %+v", picked)
	}
}

// An instance id is used as a folder name, so anything that could leave the
// library folder is refused before touching the disk.
func TestBadInstanceIDsAreRefused(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	for _, id := range []string{"", "..", "../x", "a/b", `a\b`, "a b", "x.json"} {
		if err := s.UpdateSnapshot(id, "radarr", nil, false); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("UpdateSnapshot(%q): want ErrBadInstanceID, got %v", id, err)
		}
		if _, err := s.AppendEvents(id, nil, time.Time{}); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("AppendEvents(%q): want ErrBadInstanceID, got %v", id, err)
		}
		if _, err := s.CheckIdentity(id, LibraryIdentity{}); !errors.Is(err, ErrBadInstanceID) {
			t.Errorf("CheckIdentity(%q): want ErrBadInstanceID, got %v", id, err)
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

func TestRemoveAndPruneInstances(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	other := "ffffffffffffffffffffffffffffffff"
	mustSnap(t, s, "radarr", LibraryFile{Item: 1, File: 1})
	_ = s.UpdateSnapshot(other, "sonarr", []LibraryFile{{Item: 1, File: 1}}, false)
	_ = os.WriteFile(filepath.Join(s.dir, "notes.txt"), []byte("x"), 0600)

	if err := s.PruneInstances([]string{inst}); err != nil {
		t.Fatal(err)
	}
	if snap, _ := s.Snapshot(other); snap != nil {
		t.Error("a deleted instance's folder should be pruned")
	}
	if snap, _ := s.Snapshot(inst); snap == nil {
		t.Error("a live instance's folder must be kept")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "notes.txt")); err != nil {
		t.Error("prune must only touch instance folders")
	}
	if err := s.RemoveInstance(inst); err != nil {
		t.Fatal(err)
	}
	if snap, _ := s.Snapshot(inst); snap != nil {
		t.Error("snapshot left behind")
	}
	if err := NewLibraryStore(t.TempDir()).PruneInstances(nil); err != nil {
		t.Errorf("no library folder yet: %v", err)
	}
}

// A damaged file (cut off by a power cut) is moved aside and the store
// starts over, instead of failing on every call from then on.
func TestDamagedFilesAreMovedAside(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	dir := filepath.Join(s.dir, inst)
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "files.json"), []byte("{not json"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "events.json"), []byte("[1,2"), 0600)

	if err := s.UpdateSnapshot(inst, "radarr", []LibraryFile{{Item: 1, File: 1}}, false); err != nil {
		t.Errorf("UpdateSnapshot over a damaged file: %v", err)
	}
	if n, err := s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventRename}}, time.Time{}); err != nil || n != 1 {
		t.Errorf("AppendEvents over a damaged file: %d, %v", n, err)
	}
	entries, _ := os.ReadDir(dir)
	var aside []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bad-") {
			aside = append(aside, e.Name())
		}
	}
	if len(aside) != 2 {
		t.Errorf("want both damaged files kept aside, got %v", aside)
	}
	if snap, _ := s.Snapshot(inst); snap == nil || len(snap.Files) != 1 {
		t.Errorf("want a fresh snapshot, got %+v", snap)
	}
}

func TestConcurrentAppends(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = s.AppendEvents(inst, []LibraryEvent{{Kind: LibraryEventSearch, Item: i}}, time.Time{})
		}(i)
	}
	wg.Wait()
	all, err := s.ListEvents(inst, time.Time{})
	if err != nil || len(all) != 20 {
		t.Errorf("want 20 events after concurrent appends, got %d, %v", len(all), err)
	}
}

// Work is logged before it is done and settled afterwards, by Key; a log
// set aside takes what still comes from the old Arr.
func TestPutEvents(t *testing.T) {
	s, _ := newTestLibraryStore(t)
	a := LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "ka"}
	_, _ = s.CheckIdentity(inst, a)
	put := func(e ...LibraryEvent) {
		t.Helper()
		if err := s.PutEvents(inst, e); err != nil {
			t.Fatal(err)
		}
	}
	put(LibraryEvent{Kind: LibraryEventRename, Key: "1", From: "a", Note: "?"}, LibraryEvent{Kind: LibraryEventRename, Key: "2", From: "b", Note: "?"}, LibraryEvent{Kind: LibraryEventRename, Key: "3", From: "c", Note: "?"})
	put(LibraryEvent{Kind: LibraryEventRename, Key: "1", From: "a"}, LibraryEvent{Key: "2"}, LibraryEvent{Key: "unknown"}, LibraryEvent{Kind: LibraryEventExtraRename, From: "x"})
	ev, _ := s.ListEvents(inst, time.Time{})
	if len(ev) != 3 || ev[0].From != "a" || ev[0].Note != "" || ev[1].From != "c" || ev[1].Note != "?" || ev[2].From != "x" {
		t.Fatalf("log: %+v", ev)
	}
	if reset, _ := s.CheckIdentity(inst, LibraryIdentity{AppType: "radarr", URL: "http://b", Key: "kb"}); !reset {
		t.Fatal("want a reset")
	}
	if err := s.PutSetAside(inst, []LibraryEvent{{Kind: LibraryEventRename, Key: "3", From: "c"}}); err != nil {
		t.Fatal(err)
	}
	logs, _ := filepath.Glob(filepath.Join(s.dir, inst, "events-old-*.json"))
	var ef libraryEventsFile
	if len(logs) != 1 || libraryReadJSON(logs[0], &ef) != nil || len(ef.Events) != 3 || ef.Events[1].Note != "" {
		t.Errorf("set aside: %v %+v", logs, ef.Events)
	}
	if ev, _ := s.ListEvents(inst, time.Time{}); len(ev) != 0 {
		t.Errorf("the old Arr's renames are in the new log: %+v", ev)
	}
}
