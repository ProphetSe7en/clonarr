package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// UpgradeLast is what an instance's last Upgrade Search run came to, kept
// on disk so the page can show it after a restart without reading the Arr.
type UpgradeLast struct {
	ID       string    `json:"id"`
	Auto     bool      `json:"auto,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Searched int       `json:"searched"`
	// Grabbed counts the items that grabbed something, not the releases.
	Grabbed int `json:"grabbed"`
	Failed  int `json:"failed"`
	// Skipped, Stopped and Cancelled say why a run did less than planned.
	Skipped   string `json:"skipped,omitempty"`
	Stopped   string `json:"stopped,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
	// Pool and Remaining: the turn after the run. TurnDone: it ended one.
	Pool      int  `json:"pool"`
	Remaining int  `json:"remaining"`
	TurnDone  bool `json:"turnDone,omitempty"`
}

const upgradeLastFile = "upgrade-last.json"

// UpgradeLastOf sums up a finished run.
func UpgradeLastOf(run *UpgradeRun) UpgradeLast {
	l := UpgradeLast{ID: run.ID, Auto: run.Auto, Started: run.Started, Searched: len(run.Searched),
		Failed: len(run.Failed), Skipped: run.Skipped, Stopped: run.Stopped, Cancelled: run.Cancelled,
		Pool: run.Pool, Remaining: run.Remaining, TurnDone: run.TurnDone}
	if run.Finished != nil {
		l.Finished = *run.Finished
	}
	seen := map[int]bool{}
	for _, g := range run.Grabs {
		if !seen[g.ItemID] {
			seen[g.ItemID] = true
			l.Grabbed++
		}
	}
	return l
}

// UpgradeLastFor returns an instance's last run, nil when it has none.
func (s *LibraryStore) UpgradeLastFor(instanceID string) (*UpgradeLast, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var l UpgradeLast
	if err := libraryReadJSON(filepath.Join(dir, upgradeLastFile), &l); err != nil {
		return nil, err
	}
	if l.ID == "" {
		return nil, nil
	}
	return &l, nil
}

// SetUpgradeLast saves an instance's last run. Only into a library folder
// that is still there: an instance deleted while its run ended does not
// get its folder back for this one file.
func (s *LibraryStore) SetUpgradeLast(instanceID string, l UpgradeLast) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return libraryWriteJSON(filepath.Join(dir, upgradeLastFile), l)
}

// UpgradeTurnUpgraded counts the items that got a better file from a grab
// Upgrade Search made since the turn began: a grab of one of its runs
// at or after since, and the import of that same download.
func (s *LibraryStore) UpgradeTurnUpgraded(instanceID string, since time.Time) (int, error) {
	events, err := s.ListEvents(instanceID, since, LibraryEventGrab, LibraryEventUpgrade)
	if err != nil {
		return 0, err
	}
	grabbed := map[string]bool{}
	for _, e := range events {
		if e.Kind == LibraryEventGrab && e.Source == LibrarySourceClonarr && strings.HasPrefix(e.RunID, "upgrade-") && e.Download != "" {
			grabbed[e.Download] = true
		}
	}
	items := map[int]bool{}
	for _, e := range events {
		if e.Kind == LibraryEventUpgrade && e.Source == LibrarySourceClonarr && grabbed[e.Download] {
			items[e.Item] = true
		}
	}
	return len(items), nil
}
