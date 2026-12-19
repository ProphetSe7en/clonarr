package core

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// RenameLast is what an instance's last automatic rename run came to, kept
// on disk so the Rename page can show it after a restart.
type RenameLast struct {
	Finished time.Time `json:"finished"`
	// Found: checked items with something to rename. Errors: items the
	// check could not read.
	Found  int `json:"found"`
	Errors int `json:"errors"`
	// Renamed and Failed count the items of the run; Later waits for the
	// next run; Look is held back to look at first.
	Renamed int    `json:"renamed"`
	Failed  int    `json:"failed"`
	Later   int    `json:"later"`
	Look    int    `json:"look"`
	Stopped string `json:"stopped,omitempty"`
	Error   string `json:"error,omitempty"`
}

const renameLastFile = "rename-last.json"

// RenameLastOf sums up an automatic run's result.
func RenameLastOf(res RenameAutoResult, now time.Time) RenameLast {
	l := RenameLast{Finished: now.UTC(), Found: res.Found, Errors: res.Errors, Later: res.Later, Look: res.Look, Error: res.Error}
	if r := res.Run; r != nil {
		l.Stopped = r.Stopped
		for _, it := range r.Items {
			switch it.Status {
			case RenameRenamed:
				l.Renamed++
			case RenameFailed:
				l.Failed++
			}
		}
	}
	return l
}

// RenameLastFor returns an instance's last automatic run, nil when it has none.
func (s *LibraryStore) RenameLastFor(instanceID string) (*RenameLast, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var l RenameLast
	if err := libraryReadJSON(filepath.Join(dir, renameLastFile), &l); err != nil {
		return nil, err
	}
	if l.Finished.IsZero() {
		return nil, nil
	}
	return &l, nil
}

// SetRenameLast saves an instance's last automatic run, only into a library
// folder that is still there.
func (s *LibraryStore) SetRenameLast(instanceID string, l RenameLast) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return libraryWriteJSON(filepath.Join(dir, renameLastFile), l)
}
