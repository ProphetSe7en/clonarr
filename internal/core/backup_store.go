// backup_store.go: backups of Radarr and Sonarr instances written to disk.
//
// Each instance has its own folder under <configDir>/backups, named
// <type>-<instance id>, with one JSON file per backup. The file says what it
// is (type, instance id and name, when, clonarr version, counts), so it can
// be moved between folders or installs and still be recognised; the folder
// and file names are only for people browsing the folder.
//
// Arr sections are kept as the Arr returned them (raw JSON), so a restore
// writes back every field, including ones clonarr does not model.
package core

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// BackupSchemaVersion is the version of the backup file this build writes.
// Version 1 is the browser download of earlier versions (profiles and
// custom formats at the top level).
const BackupSchemaVersion = 2

// BackupKeepDefault is how many backups a folder keeps.
const BackupKeepDefault = 10

// Backup kinds: why a backup was taken.
const (
	BackupKindManual        = "manual"
	BackupKindScheduled     = "scheduled"
	BackupKindBeforeRestore = "before-restore"
	// BackupKindAutomatic is clonarr's own backup, taken when its
	// settings changed.
	BackupKindAutomatic = "automatic"
)

// BackupTarget names what a backup is of.
type BackupTarget struct {
	Type         string `json:"type"` // radarr, sonarr, clonarr
	InstanceID   string `json:"instanceId,omitempty"`
	InstanceName string `json:"instanceName,omitempty"`
}

// BackupSummary is what a backup holds, for lists.
type BackupSummary struct {
	Profiles      int  `json:"profiles"`
	CustomFormats int  `json:"customFormats"`
	Naming        bool `json:"naming,omitempty"`
	QualitySizes  int  `json:"qualitySizes,omitempty"`
	SyncRules     int  `json:"syncRules,omitempty"`
	// Instances is set on clonarr's own backups, where Profiles counts
	// the imported profiles and CustomFormats the own custom formats.
	Instances int `json:"instances,omitempty"`
}

// BackupSections are the parts of an Arr backup. The Arr parts are raw.
type BackupSections struct {
	QualityProfiles    json.RawMessage `json:"qualityProfiles,omitempty"`
	CustomFormats      json.RawMessage `json:"customFormats,omitempty"`
	Naming             json.RawMessage `json:"naming,omitempty"`
	QualityDefinitions json.RawMessage `json:"qualityDefinitions,omitempty"`
	// SyncRules are clonarr's rules for this instance's profiles when the
	// backup was taken, and SyncHistory the latest sync of each profile:
	// what a restore needs to put a rule back in step with its profile.
	SyncRules   []AutoSyncRule     `json:"syncRules,omitempty"`
	SyncHistory []SyncHistoryEntry `json:"syncHistory,omitempty"`
	// Clonarr holds clonarr's own state, in a backup of clonarr.
	Clonarr *ClonarrSection `json:"clonarr,omitempty"`
}

// BackupFile is one backup.
type BackupFile struct {
	ClonarrBackup  bool          `json:"_clonarrBackup"`
	SchemaVersion  int           `json:"schemaVersion"`
	Kind           string        `json:"kind,omitempty"`
	Target         BackupTarget  `json:"target"`
	CreatedAt      time.Time     `json:"createdAt"`
	ClonarrVersion string        `json:"clonarrVersion,omitempty"`
	Summary        BackupSummary `json:"summary"`
	// ContentHash is BackupContentHash, kept in the head so a list can
	// tell an unchanged backup without reading the sections.
	ContentHash string         `json:"contentHash,omitempty"`
	Sections    BackupSections `json:"sections"`
}

// BackupInfo describes a backup file on disk, for lists.
type BackupInfo struct {
	// Path is the file's path under the backups folder, with forward
	// slashes: how the API names a file.
	Path           string        `json:"path"`
	Size           int64         `json:"size"`
	SchemaVersion  int           `json:"schemaVersion"`
	Kind           string        `json:"kind,omitempty"`
	Target         BackupTarget  `json:"target"`
	CreatedAt      time.Time     `json:"createdAt"`
	ClonarrVersion string        `json:"clonarrVersion,omitempty"`
	Summary        BackupSummary `json:"summary"`
	ContentHash    string        `json:"contentHash,omitempty"`
}

// ErrBackupNotFound is returned for a path that names no backup file.
var ErrBackupNotFound = errors.New("backup not found")

// ErrBackupNotABackup is returned for a file that is not a clonarr backup.
var ErrBackupNotABackup = errors.New("not a clonarr backup")

// ErrBackupTooNew is returned for a backup made by a newer clonarr, in a
// format this one does not know.
var ErrBackupTooNew = errors.New("made by a newer version of clonarr")

// BackupStore keeps backups under one folder.
type BackupStore struct {
	dir string
	// configDir is where clonarr's own state is, for backups of clonarr.
	configDir string
	keep      int
	// nextFallback is when the schedule is next due, held here when its
	// state file could not be written, so a full disk does not make every
	// minute a due run.
	nextFallback *time.Time
	mu           sync.Mutex
	now          func() time.Time
}

// NewBackupStore returns the store for <configDir>/backups.
func NewBackupStore(configDir string) *BackupStore {
	return &BackupStore{dir: filepath.Join(configDir, "backups"), configDir: configDir, keep: BackupKeepDefault, now: time.Now}
}

// ConfigDir is the folder clonarr keeps its own state in.
func (s *BackupStore) ConfigDir() string { return s.configDir }

// Dir is the backups folder.
func (s *BackupStore) Dir() string { return s.dir }

var backupIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// instanceFolder is the folder of an instance's backups, relative to dir.
func instanceFolder(appType, instanceID string) (string, error) {
	if appType == "clonarr" {
		return "clonarr", nil
	}
	if appType != "radarr" && appType != "sonarr" {
		return "", fmt.Errorf("no backups for %q instances", appType)
	}
	if !backupIDPattern.MatchString(instanceID) {
		return "", errors.New("invalid instance id")
	}
	return appType + "-" + instanceID, nil
}

var backupSlugStrip = regexp.MustCompile(`[^a-z0-9]+`)

// backupSlug is a file-name-safe form of an instance name.
func backupSlug(name string) string {
	s := strings.Trim(backupSlugStrip.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "instance"
	}
	return s
}

// BackupContentHash is a hash of what a backup holds, without when or why
// it was taken: two backups with the same hash hold the same.
func BackupContentHash(b *BackupFile) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(b.Target.Type)
	if b.Sections.Clonarr != nil {
		clonarrContentHash(h, b.Sections.Clonarr)
		return hex.EncodeToString(h.Sum(nil))
	}
	for _, raw := range []json.RawMessage{b.Sections.QualityProfiles, b.Sections.CustomFormats, b.Sections.Naming, b.Sections.QualityDefinitions} {
		var buf bytes.Buffer
		if len(raw) > 0 && json.Compact(&buf, raw) == nil {
			h.Write(buf.Bytes())
		} else {
			h.Write(raw)
		}
		h.Write([]byte{0})
	}
	_ = enc.Encode(rulesWithoutBookkeeping(b.Sections.SyncRules))
	return hex.EncodeToString(h.Sum(nil))
}

// rulesWithoutBookkeeping gives the rules without what changes on every
// sync.
func rulesWithoutBookkeeping(in []AutoSyncRule) []AutoSyncRule {
	rules := make([]AutoSyncRule, len(in))
	for i, r := range in {
		r.LastSyncCommit, r.LastSyncTime, r.LastSyncError, r.UpdatedAt, r.OrphanedAt = "", "", "", "", ""
		r.PriorAvailableGroups, r.PriorSyncedCFs = nil, nil
		r.WatchState, r.PendingChanges = nil, nil
		rules[i] = r
	}
	return rules
}

// Write saves a backup of an instance and prunes its folder to the newest
// keep files. It returns the new file's info.
func (s *BackupStore) Write(b *BackupFile) (BackupInfo, error) {
	folder, err := instanceFolder(b.Target.Type, b.Target.InstanceID)
	if err != nil {
		return BackupInfo{}, err
	}
	b.ClonarrBackup = true
	b.SchemaVersion = BackupSchemaVersion
	b.ContentHash = BackupContentHash(b)
	if b.CreatedAt.IsZero() {
		b.CreatedAt = s.now().UTC()
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return BackupInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.dir, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return BackupInfo{}, err
	}
	base := backupSlug(b.Target.InstanceName) + "-" + b.CreatedAt.UTC().Format("20060102-150405")
	name := base + ".json"
	for i := 2; ; i++ {
		_, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return BackupInfo{}, err
		}
		if i > 1000 {
			return BackupInfo{}, errors.New("too many backups with the same time")
		}
		name = fmt.Sprintf("%s-%d.json", base, i)
	}
	tmp, err := os.CreateTemp(dir, ".backup-*.tmp")
	if err != nil {
		return BackupInfo{}, err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmpName, filepath.Join(dir, name))
	}
	if werr != nil {
		os.Remove(tmpName)
		return BackupInfo{}, werr
	}
	s.pruneLocked(dir, b.Target.InstanceID, b.Kind, name)
	return infoOf(b, folder+"/"+name, int64(len(data))), nil
}

// automaticKind: backups taken without anyone asking (on a schedule, or
// when clonarr's settings changed).
func automaticKind(kind string) bool {
	return kind == BackupKindScheduled || kind == BackupKindAutomatic
}

// keepGroup is the group a backup is counted in for Keep. Automatic
// backups, those taken by hand and those taken before a restore are kept
// apart, so frequent backups of one kind never push out another.
func keepGroup(kind string) string {
	switch {
	case automaticKind(kind):
		return BackupKindScheduled
	case kind == BackupKindBeforeRestore:
		return BackupKindBeforeRestore
	}
	return BackupKindManual
}

// PruneAll prunes every row's folder to the keep in force: after Keep was
// lowered, rows that see no new backup would otherwise keep them all.
func (s *BackupStore) PruneAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	folders, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, f := range folders {
		if !f.IsDir() || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		dir := filepath.Join(s.dir, f.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		type group struct {
			id, kind string
		}
		seen := map[group]bool{}
		for _, e := range files {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			b, err := readBackupHead(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			g := group{b.Target.InstanceID, keepGroup(b.Kind)}
			if seen[g] {
				continue
			}
			seen[g] = true
			s.pruneLocked(dir, g.id, g.kind, "")
		}
	}
}

// pruneLocked removes all but the newest keep backups of the instance in
// dir of the same group (see keepGroup), by the time
// in each file. Files that are not backups, backups of anything else (put
// there by hand) and the file just written are left.
func (s *BackupStore) pruneLocked(dir, instanceID, kind, written string) {
	if s.keep <= 0 {
		return
	}
	type one struct {
		name string
		at   time.Time
	}
	var all []one
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := readBackupHead(filepath.Join(dir, e.Name()))
		if err != nil || b.Target.InstanceID != instanceID || keepGroup(b.Kind) != keepGroup(kind) {
			continue
		}
		all = append(all, one{e.Name(), b.CreatedAt})
	}
	if len(all) <= s.keep {
		return
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].at.Equal(all[j].at) {
			return all[i].at.After(all[j].at)
		}
		return all[i].name > all[j].name
	})
	for _, o := range all[s.keep:] {
		if o.name != written {
			os.Remove(filepath.Join(dir, o.name))
		}
	}
}

// readBackup reads and checks one backup file. A version 1 file (the
// browser download) is read into the version 2 shape.
func readBackup(path string) (*BackupFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b, err := ParseBackup(data)
	return withFileTime(b, err, path)
}

// withFileTime dates a backup that does not say when it was taken (an
// earlier copy of clonarr.json) by its file.
func withFileTime(b *BackupFile, err error, path string) (*BackupFile, error) {
	if err == nil && b.CreatedAt.IsZero() {
		if fi, serr := os.Stat(path); serr == nil {
			b.CreatedAt = fi.ModTime().UTC()
		}
	}
	return b, err
}

// readBackupHead reads what a backup file is without its sections, which
// clonarr writes last: lists and pruning need only the head, and the
// sections can be megabytes. A file in the older shape (profiles and custom
// formats at the top level) is read whole.
func readBackupHead(path string) (*BackupFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReader(f))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, ErrBackupNotABackup
	}
	head := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return nil, ErrBackupNotABackup
		}
		if key == "sections" {
			break
		}
		if key == "profiles" || key == "customFormats" || key == "instances" {
			return readBackup(path)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, ErrBackupNotABackup
		}
		head[key] = v
	}
	data, err := json.Marshal(head)
	if err != nil {
		return nil, ErrBackupNotABackup
	}
	b, err := ParseBackup(data)
	return withFileTime(b, err, path)
}

// ParseBackup reads a backup from its JSON. Files from the earlier browser
// download (profiles and custom formats at the top level, no
// schemaVersion) are read into the current shape as schema 1.
func ParseBackup(data []byte) (*BackupFile, error) {
	var head struct {
		ClonarrBackup bool            `json:"_clonarrBackup"`
		SchemaVersion int             `json:"schemaVersion"`
		InstanceName  string          `json:"instanceName"`
		InstanceType  string          `json:"instanceType"`
		ExportedAt    string          `json:"exportedAt"`
		Profiles      json.RawMessage `json:"profiles"`
		CustomFormats json.RawMessage `json:"customFormats"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, ErrBackupNotABackup
	}
	if !head.ClonarrBackup {
		// An earlier copy of clonarr.json, from clonarr's own automatic
		// backup before it covered every store.
		return parseConfigCopy(data)
	}
	if head.SchemaVersion > BackupSchemaVersion {
		return nil, ErrBackupTooNew
	}
	if head.SchemaVersion >= 2 {
		var b BackupFile
		if err := json.Unmarshal(data, &b); err != nil {
			return nil, ErrBackupNotABackup
		}
		switch b.Target.Type {
		case "radarr", "sonarr":
		case "clonarr":
		default:
			return nil, ErrBackupNotABackup
		}
		return &b, nil
	}
	// The earlier browser download.
	if head.InstanceType != "radarr" && head.InstanceType != "sonarr" {
		return nil, ErrBackupNotABackup
	}
	b := &BackupFile{ClonarrBackup: true, SchemaVersion: 1, Kind: BackupKindManual,
		Target: BackupTarget{Type: head.InstanceType, InstanceName: head.InstanceName}}
	if t, err := time.Parse(time.RFC3339, head.ExportedAt); err == nil {
		b.CreatedAt = t
	}
	if isJSONArray(head.Profiles) {
		b.Sections.QualityProfiles = head.Profiles
	}
	if isJSONArray(head.CustomFormats) {
		b.Sections.CustomFormats = head.CustomFormats
	}
	b.Summary.Profiles = jsonArrayLen(b.Sections.QualityProfiles)
	b.Summary.CustomFormats = jsonArrayLen(b.Sections.CustomFormats)
	return b, nil
}

func isJSONArray(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '['
}

func jsonArrayLen(raw json.RawMessage) int {
	if !isJSONArray(raw) {
		return 0
	}
	var a []json.RawMessage
	if json.Unmarshal(raw, &a) != nil {
		return 0
	}
	return len(a)
}

// Info describes a backup for lists, with where it is kept ("" for an
// upload) and its size.
func (b *BackupFile) Info(rel string, size int64) BackupInfo { return infoOf(b, rel, size) }

func infoOf(b *BackupFile, rel string, size int64) BackupInfo {
	return BackupInfo{Path: rel, Size: size, SchemaVersion: b.SchemaVersion, Kind: b.Kind, Target: b.Target,
		CreatedAt: b.CreatedAt, ClonarrVersion: b.ClonarrVersion, Summary: b.Summary, ContentHash: b.ContentHash}
}

// List returns every backup of appType in the backups folder, newest
// first: those clonarr wrote and any file put in one of its folders.
// Backups of clonarr itself ("clonarr") are kept in, and read from, the
// clonarr folder only.
func (s *BackupStore) List(appType string) ([]BackupInfo, error) {
	out := []BackupInfo{}
	folders, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if !f.IsDir() || strings.HasPrefix(f.Name(), ".") || (f.Name() == "clonarr") != (appType == "clonarr") {
			continue
		}
		// Clonarr's own folders of the other app.
		if (strings.HasPrefix(f.Name(), "radarr-") && appType != "radarr") || (strings.HasPrefix(f.Name(), "sonarr-") && appType != "sonarr") {
			continue
		}
		files, err := os.ReadDir(filepath.Join(s.dir, f.Name()))
		if err != nil {
			continue
		}
		for _, e := range files {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(s.dir, f.Name(), e.Name())
			b, err := readBackupHead(p)
			if err != nil || b.Target.Type != appType {
				continue
			}
			size := int64(0)
			if fi, err := e.Info(); err == nil {
				size = fi.Size()
			}
			out = append(out, infoOf(b, f.Name()+"/"+e.Name(), size))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].Path > out[j].Path
	})
	return out, nil
}

// resolve turns an API path ("folder/file.json") into a file path under
// the backups folder, refusing anything else.
func (s *BackupStore) resolve(rel string) (string, error) {
	parts := strings.Split(rel, "/")
	if len(parts) != 2 {
		return "", ErrBackupNotFound
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, ".") || strings.ContainsAny(p, `\:`) {
			return "", ErrBackupNotFound
		}
	}
	if !strings.HasSuffix(parts[1], ".json") {
		return "", ErrBackupNotFound
	}
	p := filepath.Join(s.dir, parts[0], parts[1])
	if filepath.Dir(filepath.Dir(p)) != filepath.Clean(s.dir) {
		return "", ErrBackupNotFound
	}
	return p, nil
}

// Read returns a backup file's bytes and what it is.
func (s *BackupStore) Read(rel string) ([]byte, *BackupFile, error) {
	p, err := s.resolve(rel)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, ErrBackupNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	b, err := ParseBackup(data)
	if err != nil {
		return nil, nil, err
	}
	return data, b, nil
}

// Delete removes a backup file.
func (s *BackupStore) Delete(rel string) error {
	p, err := s.resolve(rel)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := readBackupHead(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrBackupNotFound
		}
		return err
	}
	return os.Remove(p)
}
