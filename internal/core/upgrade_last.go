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

// UpgradeTurnBegan finds when a turn that began before clonarr kept its
// start began. Each item with the search tag was searched this turn, so its
// latest Upgrade Search search is in it; each item without the tag, not
// begun and with no failed search was not, so its latest search came
// before the turn. The start is
// the earliest search of the first kind that is later than every search of
// the second, less a minute for the Arr's clock. The second bound leaves
// out most tags older than the turn (an item tagged without a search,
// tagged by hand, or kept from a turn it left the pool in), though not when
// no untagged item was searched after them. ok is false when no search
// fits.
func (s *LibraryStore) UpgradeTurnBegan(instanceID string, tagged, notSearched []int) (time.Time, bool, error) {
	if len(tagged) == 0 {
		return time.Time{}, false, nil
	}
	events, err := s.ListEvents(instanceID, time.Time{}, LibraryEventSearch)
	if err != nil {
		return time.Time{}, false, err
	}
	kind := map[int]int{}
	for _, id := range tagged {
		kind[id] = 1
	}
	for _, id := range notSearched {
		kind[id] = 2
	}
	latest := map[int]time.Time{}
	for _, e := range events {
		if kind[e.Item] != 0 && e.Source == LibrarySourceClonarr && strings.HasPrefix(e.RunID, "upgrade-") && e.Time.After(latest[e.Item]) {
			latest[e.Item] = e.Time
		}
	}
	var before time.Time
	for id, t := range latest {
		if kind[id] == 2 && t.After(before) {
			before = t
		}
	}
	var began time.Time
	for id, t := range latest {
		if kind[id] == 1 && t.After(before) && (began.IsZero() || t.Before(began)) {
			began = t
		}
	}
	if began.IsZero() {
		return time.Time{}, false, nil
	}
	return began.Add(-time.Minute), true, nil
}
