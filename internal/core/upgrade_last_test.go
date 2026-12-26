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
