package core

// library_store.go: what clonarr keeps about each instance's library, beyond
// what Radarr and Sonarr keep themselves. Per instance, under
// <configDir>/library/<instance id>/:
//
//   meta.json    which Arr the files below belong to (app type, address and a
//                hash of its API key, as they last answered).
//                When that changes, everything is started over: ids from one
//                Arr mean nothing in another. The event log is set aside as
//                events-old-<time>.json, since it has the only copy of old
//                file names.
//   files.json   the last read of every file: quality, custom formats, score
//                and size. A file that is gone at the next read is kept for a
//                while as "retired", because the Arr's history does not keep
//                the score of a file an upgrade replaced; this is where it
//                comes from.
//   events.json  what happened to the library: renames, searches, grabs and
//                upgrades, whether clonarr did them or read them from the
//                Arr's history, and how far the history has been read.
//
// Kept out of clonarr.json on purpose: a large Sonarr library has tens of
// thousands of files, and clonarr.json is saved often and backed up in ten
// copies.
//
// Not here yet, on purpose: updating part of a snapshot, editing an event
// after the fact, paged event lists. Their shape depends on how the Overview,
// Rename and Upgrade Search read the data; add them with the first reader.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	LibraryEventExtraRename  = "extra-rename"  // a subtitle or other file the Arr renamed along with a rename
	LibraryEventSearch       = "search"        // clonarr asked the Arr to search
	LibraryEventGrab         = "grab"          // a search grabbed a release
	LibraryEventUpgrade      = "upgrade"       // a file was replaced by a better one
	LibraryEventGrabFailed   = "grab-failed"   // a grab clonarr followed never imported
)

// Where an event came from.
const (
	LibrarySourceClonarr = "clonarr" // clonarr did it
	LibrarySourceArr     = "arr"     // read from the Arr's history
)

// LibraryFile is one file as clonarr last read it. Short JSON names: a large
// library has many of these.
type LibraryFile struct {
	Item     int    `json:"i"`           // movie id or series id
	File     int    `json:"f"`           // movie file or episode file id
	Episodes []int  `json:"e,omitempty"` // Sonarr: the episode ids in the file
	Season   int    `json:"s,omitempty"` // Sonarr only
	Size     int64  `json:"z"`
	Quality  string `json:"q,omitempty"`
	// Score is nil when the read did not give one; shown as unknown, never
	// as 0.
	Score     *int       `json:"sc,omitempty"`
	CFs       []int      `json:"cf,omitempty"` // custom format ids
	Group     string     `json:"g,omitempty"`  // release group
	RetiredAt *time.Time `json:"r,omitempty"`  // the first read the file was gone in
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
	// Upgrade Search: the custom formats that gave the old and new score,
	// and the download that ties a grab to its import.
	OldCFs []UpgradeCF `json:"ocf,omitempty"`
	// OldFiles: how many files the old side was (Sonarr); the old quality,
	// score and release are the lowest-scoring one's. 0 or 1: one file.
	OldFiles int `json:"of,omitempty"`
	// Searched says what a search asked the Arr for, e.g. "season 9 search".
	Searched string      `json:"sr,omitempty"`
	NewCFs   []UpgradeCF `json:"ncf,omitempty"`
	Download string      `json:"dl,omitempty"`
	Note     string      `json:"note,omitempty"`
	// Key makes an event unique, e.g. "history:1234" for one read from the
	// Arr's history, so reading the same history twice adds nothing. One
	// file replaced in a multi-episode upgrade gives one delete record per
	// episode: the caller keys those by file, not by record.
	Key string `json:"key,omitempty"`
}

type libraryEventsFile struct {
	// HistoryCursor is the time of the newest Arr history record already
	// read into the log. Several records can share a time, so the next read
	// starts at the cursor (inclusive) and relies on Key to skip repeats.
	HistoryCursor time.Time      `json:"historyCursor,omitempty"`
	Events        []LibraryEvent `json:"events"`
}

// LibraryIdentity says which Arr an instance's library data belongs to.
type LibraryIdentity struct {
	AppType string `json:"appType"`
	URL     string `json:"url"`
	// Key is a hash of the API key. Every Arr has its own key, so one with
	// the same key at another address is the same Arr, moved.
	Key string `json:"key,omitempty"`
}

// IdentityOf returns the identity of an instance as configured.
func IdentityOf(inst Instance) LibraryIdentity {
	id := LibraryIdentity{AppType: inst.Type, URL: inst.URL}
	if inst.APIKey != "" {
		sum := sha256.Sum256([]byte(inst.APIKey))
		id.Key = hex.EncodeToString(sum[:8])
	}
	return id
}

// SameArr says whether two identities are the same Arr: it kept its address
// or its key.
func (a LibraryIdentity) SameArr(b LibraryIdentity) bool {
	return a.AppType == b.AppType && (a.URL == b.URL || (a.Key != "" && a.Key == b.Key))
}

// LibraryStore reads and writes the library files. Safe for concurrent use
// within one process.
type LibraryStore struct {
	mu  sync.Mutex
	dir string
	now func() time.Time
	// RetiredKeep is how long a gone file is kept for score lookups.
	RetiredKeep time.Duration
	// EventKeep is how long events are kept.
	EventKeep time.Duration
	// DropGuard refuses a snapshot with fewer than this share of the
	// previous read's files (0.5: a read that lost half the library), since
	// that is far more likely a failed read than a library that shrank.
	// UpdateSnapshot's force flag overrides it.
	DropGuard float64
}

// Locker is the lock every write of the store's files takes, for a
// restore that puts files in place beside it.
func (s *LibraryStore) Locker() sync.Locker { return &s.mu }

// NewLibraryStore stores under <configDir>/library.
func NewLibraryStore(configDir string) *LibraryStore {
	return &LibraryStore{
		dir:         filepath.Join(configDir, "library"),
		now:         time.Now,
		RetiredKeep: 90 * 24 * time.Hour,
		EventKeep:   400 * 24 * time.Hour,
		DropGuard:   0.5,
	}
}

var libraryIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ErrBadInstanceID is returned for an instance id that cannot be a folder
// name. Instance ids are random hex, so this only happens on a bug or a
// crafted request.
var ErrBadInstanceID = errors.New("invalid instance id")

// ErrSuspiciousDrop is returned when a new read has far fewer files than the
// last one. Pass force to store it anyway.
var ErrSuspiciousDrop = errors.New("the new read has far fewer files than the last one")

func (s *LibraryStore) instanceDir(instanceID string) (string, error) {
	if !libraryIDPattern.MatchString(instanceID) {
		return "", ErrBadInstanceID
	}
	return filepath.Join(s.dir, instanceID), nil
}

// libraryReadJSON decodes path into out. A missing file leaves out untouched
// and is not an error. A damaged file (cut off by a crash, edited by hand)
// is moved aside to <name>.bad-<time> and treated as missing, so the store
// starts over instead of failing on every call from then on.
func libraryReadJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		aside := fmt.Sprintf("%s.bad-%s", path, time.Now().UTC().Format("20060102-150405"))
		if rerr := os.Rename(path, aside); rerr != nil {
			return fmt.Errorf("parse %s: %w (and could not move it aside: %v)", filepath.Base(path), err, rerr)
		}
		log.Printf("library: %s was damaged (%v), moved to %s and starting over", path, err, filepath.Base(aside))
		return nil
	}
	return nil
}

// libraryWriteJSON writes atomically and durably: a reader, or the next
// start after a power cut, sees the old file or the new one, never half.
func libraryWriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- Identity ---

// CheckIdentity records which Arr an instance's data belongs to, and starts
// over when it changed: an instance edited to point at the other app type or
// at another Radarr or Sonarr has different ids, so old snapshots, events
// and the history cursor would match the wrong titles. Automatic rename and
// automatic Upgrade Search are turned off with it: they were turned on for
// the other Arr. Call it before every read or write for the instance, and
// leave the work undone when it returns true: it started over.
//
// An Arr that kept its address or its key is the same one. What is stored
// stays as it last answered (see ConfirmIdentity), so changing the address
// and the key in two steps still counts as another Arr.
func (s *LibraryStore) CheckIdentity(instanceID string, id LibraryIdentity) (bool, error) {
	return s.checkIdentity(instanceID, id, false)
}

// ConfirmIdentity is CheckIdentity for an Arr that just answered with this
// address and key: from now on those are what later changes are held against.
func (s *LibraryStore) ConfirmIdentity(instanceID string, id LibraryIdentity) (bool, error) {
	return s.checkIdentity(instanceID, id, true)
}

func (s *LibraryStore) checkIdentity(instanceID string, id LibraryIdentity, answered bool) (bool, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(dir, "meta.json")
	var old LibraryIdentity
	if err := libraryReadJSON(path, &old); err != nil {
		return false, err
	}
	if old == id {
		return false, nil
	}
	reset := old != (LibraryIdentity{}) && !old.SameArr(id)
	if old.SameArr(id) && !answered && old.Key != "" {
		return false, nil
	}
	if reset {
		aside := fmt.Sprintf("events-old-%s.json", s.now().UTC().Format("20060102-150405"))
		if err := os.Rename(filepath.Join(dir, "events.json"), filepath.Join(dir, aside)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		for _, name := range []string{"files.json", upgradeStateFile, upgradeScheduleFile, upgradeLastFile, renameOfferFile, renameAutoFile, renameLastFile} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
		}
		if err := resetUpgradeSettings(filepath.Join(dir, upgradeSettingsFile)); err != nil {
			return false, err
		}
		log.Printf("library: %s now points at another Arr (%s): its library data was started over, and automatic runs there are off", instanceID, id.AppType)
	}
	return reset, libraryWriteJSON(path, id)
}

// resetUpgradeSettings turns automatic runs off in a saved settings file and
// drops the quality profile ids, which mean other profiles in another Arr.
func resetUpgradeSettings(path string) error {
	var saved struct {
		Settings *UpgradeSettings `json:"settings"`
	}
	if err := libraryReadJSON(path, &saved); err != nil || saved.Settings == nil {
		return err
	}
	saved.Settings.Auto = false
	saved.Settings.QualityProfiles = nil
	return libraryWriteJSON(path, saved)
}

// InstanceEdited is called when an instance's app type, address or key was
// edited. Returns true when it is another Arr now and its data was started
// over. An instance with nothing stored is left alone.
func (s *LibraryStore) InstanceEdited(instanceID string, old, now LibraryIdentity) (bool, error) {
	if !s.HasData(instanceID) {
		return false, nil
	}
	// Data saved before the folder said whose it is belongs to the old Arr.
	again, err := s.CheckIdentity(instanceID, old)
	if err != nil {
		return false, err
	}
	reset, err := s.CheckIdentity(instanceID, now)
	return reset || again, err
}

// HasData says whether anything is stored for the instance.
func (s *LibraryStore) HasData(instanceID string) bool {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return false
	}
	_, err = os.Stat(dir)
	return err == nil
}

// PutSetAside is PutEvents on the newest log that was set aside, for work
// on the old Arr that ended after the instance was pointed at another one.
func (s *LibraryStore) PutSetAside(instanceID string, events []LibraryEvent) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(dir, fmt.Sprintf("events-old-%s.json", s.now().UTC().Format("20060102-150405")))
	if logs, _ := filepath.Glob(filepath.Join(dir, "events-old-*.json")); len(logs) > 0 {
		sort.Strings(logs)
		path = logs[len(logs)-1]
	}
	var ef libraryEventsFile
	if err := libraryReadJSON(path, &ef); err != nil {
		return err
	}
	ef.Events = putEvents(ef.Events, events, s.now())
	return libraryWriteJSON(path, ef)
}

// --- Snapshot ---

// UpdateSnapshot stores a new read of an instance's files. It must be a full
// read: files in the old read that are not in the new one become retired
// (kept RetiredKeep for score lookups). A retired file that shows up again
// is current again. A read with far fewer files than the last one is refused
// with ErrSuspiciousDrop unless force is set; a failed read must never be
// passed in as an empty one.
func (s *LibraryStore) UpdateSnapshot(instanceID, appType string, files []LibraryFile, force bool) error {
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
	if old.AppType != appType {
		old = LibrarySnapshot{}
	}
	if !force && len(old.Files) >= 20 && float64(len(files)) < float64(len(old.Files))*s.DropGuard {
		return fmt.Errorf("%w (%d before, %d now)", ErrSuspiciousDrop, len(old.Files), len(files))
	}
	now := s.now().UTC()

	current := make(map[int]bool, len(files))
	next := LibrarySnapshot{AppType: appType, TakenAt: now, Files: make([]LibraryFile, len(files))}
	for i, f := range files {
		f.RetiredAt = nil
		next.Files[i] = f
		current[f.File] = true
	}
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

// ReplacedQuery describes a file the Arr's history says was deleted: a
// delete record carries the movie or series, the episode (Sonarr), the
// file's size and when it happened, but not the file id or its score.
type ReplacedQuery struct {
	Item    int       // movie id or series id
	Episode int       // Sonarr: the record's episode id; 0 on Radarr
	Size    int64     // the deleted file's size
	At      time.Time // when the delete happened
}

// ReplacedFinder answers many ReplacedQuery lookups against one read of the
// snapshot, so reading a long history does not parse files.json per record.
type ReplacedFinder struct {
	snap   *LibrarySnapshot
	byItem map[int][]*LibraryFile
}

// ReplacedFinder loads the snapshot once for a batch of lookups. A nil
// finder (no snapshot yet) finds nothing.
func (s *LibraryStore) ReplacedFinder(instanceID string) (*ReplacedFinder, error) {
	snap, err := s.Snapshot(instanceID)
	if err != nil || snap == nil {
		return nil, err
	}
	rf := &ReplacedFinder{snap: snap, byItem: map[int][]*LibraryFile{}}
	for i := range snap.Retired {
		rf.byItem[snap.Retired[i].Item] = append(rf.byItem[snap.Retired[i].Item], &snap.Retired[i])
	}
	for i := range snap.Files {
		rf.byItem[snap.Files[i].Item] = append(rf.byItem[snap.Files[i].Item], &snap.Files[i])
	}
	return rf, nil
}

func (f *LibraryFile) matches(q ReplacedQuery) bool {
	if f.Item != q.Item || f.Size != q.Size {
		return false
	}
	if q.Episode == 0 || len(f.Episodes) == 0 {
		return true
	}
	for _, e := range f.Episodes {
		if e == q.Episode {
			return true
		}
	}
	return false
}

// Find returns the file a delete removed, or nil when it cannot be told,
// which means the old score is not known. The timing decides:
//
//   - a retired file was gone at the first read after the delete, so it
//     must have been retired at or after the delete; among those, the
//     earliest retired is the one this delete removed (a later one with the
//     same size belongs to a later delete);
//   - a file still current can only be it if the last read is older than
//     the delete.
func (rf *ReplacedFinder) Find(q ReplacedQuery) *LibraryFile {
	if rf == nil {
		return nil
	}
	var best *LibraryFile
	for _, f := range rf.byItem[q.Item] {
		if f.RetiredAt == nil || !f.matches(q) || f.RetiredAt.Before(q.At) {
			continue
		}
		if best == nil || f.RetiredAt.Before(*best.RetiredAt) {
			best = f
		}
	}
	if best != nil {
		return best
	}
	if rf.snap.TakenAt.Before(q.At) {
		for _, f := range rf.byItem[q.Item] {
			if f.RetiredAt == nil && f.matches(q) {
				return f
			}
		}
	}
	return nil
}

// --- Events ---

func (s *LibraryStore) loadEvents(dir string) (libraryEventsFile, error) {
	var ef libraryEventsFile
	err := libraryReadJSON(filepath.Join(dir, "events.json"), &ef)
	return ef, err
}

// AppendEvents adds events, skipping any whose Key is already in the log,
// drops events older than EventKeep, and keeps the log in time order. A
// non-zero cursor is stored in the same write (it never moves backwards), so
// events read from the history and the point they were read up to cannot
// get out of step. The whole log is rewritten per call: append in batches,
// not one event per call. Returns how many were added.
func (s *LibraryStore) AppendEvents(instanceID string, events []LibraryEvent, cursor time.Time) (int, error) {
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
	if cursor.After(ef.HistoryCursor) {
		ef.HistoryCursor = cursor.UTC()
	}
	return added, libraryWriteJSON(filepath.Join(dir, "events.json"), ef)
}

// putEvents writes events over the ones with the same Key and adds the rest.
// An event without a Kind takes the one with its Key out.
func putEvents(list, events []LibraryEvent, now time.Time) []LibraryEvent {
	at := make(map[string]int, len(list))
	for i, e := range list {
		if e.Key != "" {
			at[e.Key] = i
		}
	}
	gone := map[int]bool{}
	for _, e := range events {
		i, found := at[e.Key]
		found = found && e.Key != ""
		if e.Kind == "" {
			if found {
				gone[i] = true
			}
			continue
		}
		if e.Time.IsZero() {
			e.Time = now
		}
		e.Time = e.Time.UTC()
		if found {
			e.Time = list[i].Time // keeps its place in the log
			list[i] = e
			continue
		}
		if e.Key != "" {
			at[e.Key] = len(list)
		}
		list = append(list, e)
	}
	if len(gone) == 0 {
		return list
	}
	out := make([]LibraryEvent, 0, len(list))
	for i, e := range list {
		if !gone[i] {
			out = append(out, e)
		}
	}
	return out
}

// PutEvents writes events to the log, replacing those with the same Key, for
// work that is logged before it is done and settled afterwards. An event
// without a Kind takes the one with its Key out again.
func (s *LibraryStore) PutEvents(instanceID string, events []LibraryEvent) error {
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
	ef.Events = putEvents(ef.Events, events, s.now())
	return libraryWriteJSON(filepath.Join(dir, "events.json"), ef)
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
// (zero if it has never been read). Read from the cursor inclusive.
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

// --- Cleanup ---

// RemoveInstance deletes everything stored for an instance, for when the
// instance is removed from clonarr. A read still running for it can write
// the folder again afterwards; PruneInstances catches that.
func (s *LibraryStore) RemoveInstance(instanceID string) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(dir)
}

// PruneInstances deletes the folders of instances that no longer exist.
// Run it at startup with the configured instance ids.
func (s *LibraryStore) PruneInstances(keep []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(keep))
	for _, id := range keep {
		live[id] = true
	}
	for _, e := range entries {
		if !e.IsDir() || live[e.Name()] || !libraryIDPattern.MatchString(e.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
