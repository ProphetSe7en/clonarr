package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The last run is kept, is not written into a folder that is gone, and goes
// with the rest when the instance is pointed at another Arr.
func TestUpgradeLastStore(t *testing.T) {
	dir := t.TempDir()
	s := NewLibraryStore(dir)
	id := "abc123"
	if l, err := s.UpgradeLastFor(id); err != nil || l != nil {
		t.Fatalf("none yet: %v %v", l, err)
	}
	// No library folder: nothing is written and no folder is made.
	if err := s.SetUpgradeLast(id, UpgradeLast{ID: "upgrade-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "library", id)); !os.IsNotExist(err) {
		t.Fatalf("the folder was made: %v", err)
	}
	old := LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "k1"}
	if _, err := s.ConfirmIdentity(id, old); err != nil {
		t.Fatal(err)
	}
	fin := time.Now().UTC()
	if err := s.SetUpgradeLast(id, UpgradeLast{ID: "upgrade-2", Searched: 5, Finished: fin}); err != nil {
		t.Fatal(err)
	}
	if l, err := s.UpgradeLastFor(id); err != nil || l == nil || l.ID != "upgrade-2" || l.Searched != 5 {
		t.Fatalf("kept: %+v %v", l, err)
	}
	if _, err := s.ConfirmIdentity(id, LibraryIdentity{AppType: "radarr", URL: "http://b", Key: "k2"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.UpgradeLastFor(id); l != nil {
		t.Errorf("another Arr kept the old last run: %+v", l)
	}
}

// Only the items whose grab came from an Upgrade Search run since the turn
// began and then imported count, each item once.
func TestUpgradeTurnUpgraded(t *testing.T) {
	s := NewLibraryStore(t.TempDir())
	id := "abc123"
	if _, err := s.ConfirmIdentity(id, LibraryIdentity{AppType: "sonarr", URL: "http://a", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return since.Add(time.Duration(h) * time.Hour) }
	ev := func(t0 time.Time, kind, src, run, dl string, item int) LibraryEvent {
		return LibraryEvent{Time: t0, Kind: kind, Source: src, RunID: run, Download: dl, Item: item, Key: kind + ":" + dl + ":" + run}
	}
	events := []LibraryEvent{
		ev(at(-2), LibraryEventGrab, LibrarySourceClonarr, "upgrade-1", "old", 1), // last turn
		ev(at(1), LibraryEventUpgrade, LibrarySourceClonarr, "upgrade-2", "old", 1),
		ev(at(2), LibraryEventGrab, LibrarySourceClonarr, "upgrade-2", "a", 2),
		ev(at(3), LibraryEventUpgrade, LibrarySourceClonarr, "upgrade-follow-3", "a", 2),
		ev(at(2), LibraryEventGrab, LibrarySourceClonarr, "upgrade-2", "b", 2), // same series, other episodes
		ev(at(4), LibraryEventUpgrade, LibrarySourceClonarr, "upgrade-3", "b", 2),
		ev(at(2), LibraryEventGrab, LibrarySourceClonarr, "upgrade-2", "c", 3), // not imported yet
		ev(at(5), LibraryEventUpgrade, LibrarySourceArr, "", "d", 4),           // the Arr on its own
		ev(at(5), LibraryEventGrab, LibrarySourceClonarr, "upgrade-4", "e", 5),
		ev(at(6), LibraryEventUpgrade, LibrarySourceClonarr, "upgrade-4", "e", 5),
	}
	if _, err := s.AppendEvents(id, events, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.UpgradeTurnUpgraded(id, since); err != nil || n != 2 {
		t.Fatalf("upgraded this turn: %d %v, want 2", n, err)
	}
	if n, _ := s.UpgradeTurnUpgraded(id, at(5)); n != 1 {
		t.Errorf("from a later start: %d, want 1", n)
	}
}
