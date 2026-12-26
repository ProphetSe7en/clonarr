package core

import (
	"fmt"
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

// A turn's start is found from the latest Upgrade Search search of each
// item searched this turn; older searches, other items and other sources
// do not count.
func TestUpgradeTurnBegan(t *testing.T) {
	s := NewLibraryStore(t.TempDir())
	id := "abc123"
	if _, err := s.ConfirmIdentity(id, LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return base.Add(time.Duration(h) * time.Hour) }
	search := func(t0 time.Time, item int, src, run string) LibraryEvent {
		return LibraryEvent{Time: t0, Kind: LibraryEventSearch, Source: src, RunID: run, Item: item, Key: fmt.Sprintf("s:%d:%s", item, t0)}
	}
	events := []LibraryEvent{
		search(at(0), 1, LibrarySourceClonarr, "upgrade-1"), // last turn
		search(at(5), 1, LibrarySourceClonarr, "upgrade-5"),
		search(at(3), 2, LibrarySourceClonarr, "upgrade-3"),
		search(at(1), 3, LibrarySourceClonarr, "upgrade-1"), // not tagged now
		search(at(2), 2, LibrarySourceArr, ""),
	}
	if _, err := s.AppendEvents(id, events, time.Time{}); err != nil {
		t.Fatal(err)
	}
	began, ok, err := s.UpgradeTurnBegan(id, []int{1, 2}, nil)
	if err != nil || !ok || !began.Equal(at(3).Add(-time.Minute)) {
		t.Fatalf("began %v %v %v, want %v", began, ok, err, at(3).Add(-time.Minute))
	}
	if _, ok, _ := s.UpgradeTurnBegan(id, nil, nil); ok {
		t.Error("nothing tagged: no start")
	}
	if _, ok, _ := s.UpgradeTurnBegan(id, []int{9}, nil); ok {
		t.Error("no search of the tagged item: no start")
	}
	// Item 3 is not searched this turn, at hour 1: a tag on an item last
	// searched before that (item 4, at hour 0, from an older turn) does
	// not pull the start back.
	if _, err := s.AppendEvents(id, []LibraryEvent{search(at(0), 4, LibrarySourceClonarr, "upgrade-1")}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if began, ok, _ := s.UpgradeTurnBegan(id, []int{1, 2, 4}, []int{3}); !ok || !began.Equal(at(3).Add(-time.Minute)) {
		t.Errorf("a stale tag moved the start: %v %v", began, ok)
	}
	if b, _, _ := s.UpgradeTurnBegan(id, []int{1, 2, 4}, nil); !b.Equal(at(0).Add(-time.Minute)) {
		t.Errorf("without the bound the stale tag counts (test check): %v", b)
	}
	// Every tagged search older than a search of something not searched
	// this turn: no start.
	if _, ok, _ := s.UpgradeTurnBegan(id, []int{4}, []int{3}); ok {
		t.Error("only a stale tag: no start")
	}
}
