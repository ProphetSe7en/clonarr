package core

// library_store.go: what clonarr keeps about each instance's library, beyond
// what Radarr and Sonarr keep themselves. Two files per instance under
// <configDir>/library/<instance id>/:
//
//   files.json   the last read of every file: quality, custom formats, score
//                and size. A file that is gone at the next read is kept for a
//                while as "retired", because the Arr's history does not keep
//                the score of a file an upgrade replaced; this is where it
//                comes from.
//   events.json  what happened to the library: renames, searches, grabs and
//                upgrades, whether clonarr did them or read them from the
//                Arr's history.
//
// Kept out of clonarr.json on purpose: a large Sonarr library has tens of
// thousands of files, and clonarr.json is saved often and backed up in ten
// copies.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Library event kinds.
const (
	LibraryEventRename       = "rename"        // a file got a new name
	LibraryEventFolderRename = "folder-rename" // a movie or series folder got a new name
	LibraryEventSearch       = "search"        // clonarr asked the Arr to search
	LibraryEventGrab         = "grab"          // a search grabbed a release
	LibraryEventUpgrade      = "upgrade"       // a file was replaced by a better one
)

// Where an event came from.
const (
	LibrarySourceClonarr = "clonarr" // clonarr did it
	LibrarySourceArr     = "arr"     // read from the Arr's history
)

// LibraryFile is one file as clonarr last read it. Short JSON names: a large
// library has many of these.
type LibraryFile struct {
	Item      int        `json:"i"`           // movie id or series id
	File      int        `json:"f"`           // movie file or episode file id
	Season    int        `json:"s,omitempty"` // Sonarr only
	Size      int64      `json:"z"`
	Quality   string     `json:"q,omitempty"`
	Score     int        `json:"sc"`
	CFs       []int      `json:"cf,omitempty"` // custom format ids
	Group     string     `json:"g,omitempty"`  // release group
	RetiredAt *time.Time `json:"r,omitempty"`  // set once the file is gone
}

// LibrarySnapshot is the last read of an instance's files.
type LibrarySnapshot struct {
	AppType string        `json:"appType"`
	TakenAt time.Time     `json:"takenAt"`
	Files   []LibraryFile `json:"files"`
	Retired []LibraryFile `json:"retired,omitempty"`
}

// LibraryEvent is one thing that happened to the library. Scores are
// pointers: nil means not known, which is shown as unknown, never guessed.
type LibraryEvent struct {
	Time       time.Time `json:"t"`
	Kind       string    `json:"k"`
	Source     string    `json:"src"`
	Item       int       `json:"i"`
	Title      string    `json:"title,omitempty"`
	From       string    `json:"from,omitempty"` // old name, or the release replaced
	To         string    `json:"to,omitempty"`   // new name, or the release grabbed
	OldQuality string    `json:"oq,omitempty"`
	NewQuality string    `json:"nq,omitempty"`
	OldScore   *int      `json:"os,omitempty"`
	NewScore   *int      `json:"ns,omitempty"`
	RunID      string    `json:"run,omitempty"` // the clonarr run that did it
	Note       string    `json:"note,omitempty"`
	// Key makes an event unique, e.g. "history:1234" for one read from the
	// Arr's history, so reading the same history twice adds nothing.
	Key string `json:"key,omitempty"`
}

type libraryEventsFile struct {
	// HistoryCursor is the time of the newest Arr history record already
	// read into the log. The next read starts there.
	HistoryCursor time.Time      `json:"historyCursor,omitempty"`
	Events        []LibraryEvent `json:"events"`
}

// LibraryStore reads and writes the library files. Safe for concurrent use.
type LibraryStore struct {
	mu  sync.Mutex
	dir string
	now func() time.Time
	// RetiredKeep is how long a gone file is kept for score lookups.
	RetiredKeep time.Duration
	// EventKeep is how long events are kept.
	EventKeep time.Duration
}

// NewLibraryStore stores under <configDir>/library.
func NewLibraryStore(configDir string) *LibraryStore {
	return &LibraryStore{
		dir:         filepath.Join(configDir, "library"),
		now:         time.Now,
		RetiredKeep: 90 * 24 * time.Hour,
		EventKeep:   400 * 24 * time.Hour,
	}
}

var libraryIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ErrBadInstanceID is returned for an instance id that cannot be a folder
// name. Instance ids are random hex, so this only happens on a bug or a
// crafted request.
var ErrBadInstanceID = errors.New("invalid instance id")

func (s *LibraryStore) instanceDir(instanceID string) (string, error) {
	if !libraryIDPattern.MatchString(instanceID) {
		return "", ErrBadInstanceID
	}
	return filepath.Join(s.dir, instanceID), nil
}

// libraryReadJSON decodes path into out. A missing file leaves out untouched and is
// not an error.
func libraryReadJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return nil
}

// libraryWriteJSON writes atomically: a reader sees the old file or the new one,
// never half of one.
func libraryWriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- Snapshot ---

// UpdateSnapshot stores a new read of an instance's files. Files in the old
// read that are not in the new one become retired (kept RetiredKeep for
// score lookups); a retired file that shows up again is current again.
func (s *LibraryStore) UpdateSnapshot(instanceID, appType string, files []LibraryFile) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	path := filepath.Join(dir, "files.json")
	var old LibrarySnapshot
	if err := libraryReadJSON(path, &old); err != nil {
		return err
	}
	now := s.now().UTC()

	current := make(map[int]bool, len(files))
	next := LibrarySnapshot{AppType: appType, TakenAt: now, Files: make([]LibraryFile, len(files))}
	for i, f := range files {
		f.RetiredAt = nil
		next.Files[i] = f
		current[f.File] = true
	}
	// The app type changing means the instance now points at another app;
	// nothing from the old read applies to it.
	if old.AppType == appType {
		cutoff := now.Add(-s.RetiredKeep)
		for _, f := range old.Retired {
			if !current[f.File] && f.RetiredAt != nil && f.RetiredAt.After(cutoff) {
				next.Retired = append(next.Retired, f)
			}
		}
		for _, f := range old.Files {
			if !current[f.File] {
				t := now
				f.RetiredAt = &t
				next.Retired = append(next.Retired, f)
			}
		}
	}
	return libraryWriteJSON(path, next)
}

// Snapshot returns the last read of an instance's files, or nil if there is
// none yet.
func (s *LibraryStore) Snapshot(instanceID string) (*LibrarySnapshot, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var snap LibrarySnapshot
	if err := libraryReadJSON(filepath.Join(dir, "files.json"), &snap); err != nil {
		return nil, err
	}
	if snap.TakenAt.IsZero() {
		return nil, nil
	}
	return &snap, nil
}

// FindReplaced looks up the file an upgrade replaced: the Arr's delete event
// names the movie or series and the file's size, but not the file id or its
// score. Searches retired files first, then current ones (the snapshot may
// predate the upgrade), and among several matches takes the most recently
// retired. Returns nil when there is no match, which means the old score is
// not known.
func (s *LibraryStore) FindReplaced(instanceID string, item int, size int64) (*LibraryFile, error) {
	snap, err := s.Snapshot(instanceID)
	if err != nil || snap == nil {
		return nil, err
	}
	var best *LibraryFile
	for i := range snap.Retired {
		f := &snap.Retired[i]
		if f.Item == item && f.Size == size && (best == nil || f.RetiredAt.After(*best.RetiredAt)) {
			best = f
		}
	}
	if best != nil {
		return best, nil
	}
	for i := range snap.Files {
		if f := &snap.Files[i]; f.Item == item && f.Size == size {
			return f, nil
		}
	}
	return nil, nil
}

// --- Events ---

func (s *LibraryStore) loadEvents(dir string) (libraryEventsFile, error) {
	var ef libraryEventsFile
	err := libraryReadJSON(filepath.Join(dir, "events.json"), &ef)
	return ef, err
}

// AppendEvents adds events, skipping any whose Key is already in the log,
// drops events older than EventKeep, and keeps the log in time order.
// Returns how many were added.
func (s *LibraryStore) AppendEvents(instanceID string, events []LibraryEvent) (int, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	ef, err := s.loadEvents(dir)
	if err != nil {
		return 0, err
	}
	keys := make(map[string]bool, len(ef.Events))
	for _, e := range ef.Events {
		if e.Key != "" {
			keys[e.Key] = true
		}
	}
	added := 0
	for _, e := range events {
		if e.Key != "" {
			if keys[e.Key] {
				continue
			}
			keys[e.Key] = true
		}
		if e.Time.IsZero() {
			e.Time = s.now()
		}
		e.Time = e.Time.UTC()
		ef.Events = append(ef.Events, e)
		added++
	}
	cutoff := s.now().Add(-s.EventKeep)
	kept := ef.Events[:0]
	for _, e := range ef.Events {
		if e.Time.After(cutoff) {
			kept = append(kept, e)
		}
	}
	ef.Events = kept
	sort.SliceStable(ef.Events, func(i, j int) bool { return ef.Events[i].Time.Before(ef.Events[j].Time) })
	return added, libraryWriteJSON(filepath.Join(dir, "events.json"), ef)
}

// ListEvents returns the events since a time, oldest first, optionally only
// of the given kinds.
func (s *LibraryStore) ListEvents(instanceID string, since time.Time, kinds ...string) ([]LibraryEvent, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ef, err := s.loadEvents(dir)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	var out []LibraryEvent
	for _, e := range ef.Events {
		if e.Time.Before(since) || (len(want) > 0 && !want[e.Kind]) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// HistoryCursor returns where the next read of the Arr's history starts
// (zero if it has never been read).
func (s *LibraryStore) HistoryCursor(instanceID string) (time.Time, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ef, err := s.loadEvents(dir)
	return ef.HistoryCursor, err
}

// SetHistoryCursor records that the Arr's history has been read up to t. It
// never moves backwards.
func (s *LibraryStore) SetHistoryCursor(instanceID string, t time.Time) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ef, err := s.loadEvents(dir)
	if err != nil {
		return err
	}
	if !t.After(ef.HistoryCursor) {
		return nil
	}
	ef.HistoryCursor = t.UTC()
	return libraryWriteJSON(filepath.Join(dir, "events.json"), ef)
}

// RemoveInstance deletes everything stored for an instance, for when the
// instance is removed from clonarr.
func (s *LibraryStore) RemoveInstance(instanceID string) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(dir)
}
