package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"clonarr/internal/core/titlegen"
)

// ErrTrashBusy indicates a TRaSH pull, load, or reset operation already holds
// the store operation lock.
var ErrTrashBusy = errors.New("TRaSH pull/reset already in progress")

// --- TRaSH Data Types ---

// TrashCF represents a Custom Format definition from TRaSH-Guides.
type TrashCF struct {
	TrashID         string            `json:"trash_id"`
	TrashScores     map[string]int    `json:"trash_scores"`
	TrashRegex      string            `json:"trash_regex,omitempty"`
	Name            string            `json:"name"`
	IncludeInRename bool              `json:"includeCustomFormatWhenRenaming"`
	Specifications  []CFSpecification `json:"specifications"`
	Description     string            `json:"description,omitempty"` // from includes/cf-descriptions/*.md
	// JSONSlug is the disk filename stem (e.g. "french-vfq" for
	// french-vfq.json). Populated during CF load. Frontend uses this
	// when building the TRaSH-Guides JSON link and docs anchor so
	// language-prefixed CFs (where Name="VFQ" but file="french-vfq")
	// resolve to the correct URL instead of the slug-from-name guess.
	// Not present in disk JSON; populated post-parse from filepath.
	JSONSlug string `json:"jsonSlug,omitempty"`
}

// CFSpecification is a single matching rule within a Custom Format.
type CFSpecification struct {
	Name           string          `json:"name"`
	Implementation string          `json:"implementation"`
	Negate         bool            `json:"negate"`
	Required       bool            `json:"required"`
	Fields         json.RawMessage `json:"fields"`
}

// TrashCFGroup bundles related CFs for profiles.
type TrashCFGroup struct {
	Name             string `json:"name"`
	TrashID          string `json:"trash_id"`
	TrashDescription string `json:"trash_description"`
	Default          string `json:"default"`
	// Group drives sort order across cf-group display sites. Lower value sorts
	// earlier; ties break alphabetically. Pointer + omitempty so absent JSON
	// stays absent on round-trip and zero is distinguishable from unset.
	// Mirrors the convention TRaSH uses on profile JSONs (see TrashQualityProfile.Group).
	Group           *int           `json:"group,omitempty"`
	CustomFormats   []CFGroupEntry `json:"custom_formats"`
	QualityProfiles struct {
		Include map[string]string `json:"include"`
	} `json:"quality_profiles"`
}

// CFGroupEntry is a CF reference within a group.
type CFGroupEntry struct {
	Name     string `json:"name"`
	TrashID  string `json:"trash_id"`
	Required bool   `json:"required"`
	Default  *bool  `json:"default,omitempty"` // TRaSH recommendation for optional CFs
}

// TrashQualityProfile is a complete quality profile definition.
type TrashQualityProfile struct {
	TrashID               string            `json:"trash_id"`
	Name                  string            `json:"name"`
	TrashScoreSet         string            `json:"trash_score_set,omitempty"`
	TrashDescription      string            `json:"trash_description,omitempty"`
	TrashURL              string            `json:"trash_url,omitempty"`
	Visible               string            `json:"visible,omitempty"` // "private" hides it in the guide
	Group                 int               `json:"group"`
	UpgradeAllowed        bool              `json:"upgradeAllowed"`
	Cutoff                string            `json:"cutoff"`
	MinFormatScore        int               `json:"minFormatScore"`
	CutoffFormatScore     int               `json:"cutoffFormatScore"`
	MinUpgradeFormatScore int               `json:"minUpgradeFormatScore"`
	Language              string            `json:"language"`
	Items                 []QualityItem     `json:"items"`
	FormatItems           map[string]string `json:"formatItems"`
	FormatItemsOrder      []string          `json:"-"` // original insertion order of FormatItems keys (CF names)

	// TrashQualityDefinition names the guide size set this profile is meant
	// to use, keyed by set type ("series", "anime") with the set's trash_id
	// as the value. Sonarr profiles carry it; Radarr profiles do not yet.
	TrashQualityDefinition map[string]string `json:"trash_quality_definition,omitempty"`
}

// QualitySizeRef returns the trash_id of the size set the profile names, or
// "" when it names none. The value is what counts, not the key: the key only
// repeats the set's type. Should a profile ever name more than one, the
// lowest key wins so the answer does not change between reads of a Go map.
func (p *TrashQualityProfile) QualitySizeRef() string {
	if p == nil || len(p.TrashQualityDefinition) == 0 {
		return ""
	}
	best := ""
	ref := ""
	for k, v := range p.TrashQualityDefinition {
		if v == "" {
			continue
		}
		if ref == "" || k < best {
			best, ref = k, v
		}
	}
	return ref
}

// QualityItem is a quality level or group within a profile.
type QualityItem struct {
	Name    string   `json:"name"`
	Allowed bool     `json:"allowed"`
	Items   []string `json:"items,omitempty"`

	// Per-profile quality sizes, for the versions that keep them on the
	// profile rather than in one shared list (Sonarr v5 and later). Nil means
	// "say nothing", which leaves whatever the instance already has in place.
	// Nothing populates these yet: the guide points a profile at a whole size
	// set by trash_id rather than carrying numbers itself, and no profile
	// carries that reference so far. resolveQualityItems carries these to the
	// Arr body for individual qualities, group members included, and
	// UpdateProfile leaves an explicit value alone. Group rows get no size:
	// the app keeps sizes on individual qualities only, so a size on a
	// grouped entry belongs to its members. The editor deliberately does not
	// round-trip these: the user's choice of size set is what gets stored,
	// and the numbers are resolved at sync time, the same way scores are.
	MinSize       *float64 `json:"minSize,omitempty"`
	MaxSize       *float64 `json:"maxSize,omitempty"`
	PreferredSize *float64 `json:"preferredSize,omitempty"`
}

// copyFloatPtr returns an independent copy of an optional float, so a deep
// copy does not share the pointed-at value with the original.
func copyFloatPtr(src *float64) *float64 {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

// cloneQualityItems returns a deep copy of a slice of QualityItems.
// Used for snapshot/deep-copy in config snapshots so the live config can be
// safely shared across goroutines.
func cloneQualityItems(src []QualityItem) []QualityItem {
	if len(src) == 0 {
		return nil
	}
	out := make([]QualityItem, len(src))
	for i, it := range src {
		out[i] = QualityItem{
			Name:          it.Name,
			Allowed:       it.Allowed,
			MinSize:       copyFloatPtr(it.MinSize),
			MaxSize:       copyFloatPtr(it.MaxSize),
			PreferredSize: copyFloatPtr(it.PreferredSize),
		}
		if len(it.Items) > 0 {
			out[i].Items = make([]string, len(it.Items))
			copy(out[i].Items, it.Items)
		}
	}
	return out
}

// ProfileGroup organizes profiles into display categories.
type ProfileGroup struct {
	Name     string            `json:"name"`
	Profiles map[string]string `json:"profiles"` // filename -> trash_id
}

// TrashQualitySize defines bitrate limits per quality level.
type TrashQualitySize struct {
	TrashID   string             `json:"trash_id"`
	Type      string             `json:"type"`
	Qualities []QualitySizeEntry `json:"qualities"`
}

// QualitySizeEntry is a single quality definition's size limits.
type QualitySizeEntry struct {
	Quality   string  `json:"quality"`
	Min       float64 `json:"min"`
	Preferred float64 `json:"preferred"`
	Max       float64 `json:"max"`
}

// TrashNaming holds file/folder naming schemes from TRaSH.
type TrashNaming struct {
	// Radarr fields
	Folder map[string]string `json:"folder,omitempty"`
	File   map[string]string `json:"file,omitempty"`
	// Sonarr fields
	Season   map[string]string            `json:"season,omitempty"`
	Series   map[string]string            `json:"series,omitempty"`
	Episodes map[string]map[string]string `json:"episodes,omitempty"`
}

// --- Aggregated Data ---

// ConflictEntry is a CF reference in a conflict group.
type ConflictEntry struct {
	TrashID string `json:"trash_id"`
	Name    string `json:"name,omitempty"`
}

// conflictsRaw matches the TRaSH conflicts.json schema where trash_ids are object keys:
//
//	{"custom_formats": [{"trash_id": {"name": "...", "desc": "..."}, ...}]}
type conflictsRaw struct {
	CustomFormats []map[string]struct {
		Name string `json:"name"`
		Desc string `json:"desc"`
	} `json:"custom_formats"`
}

// ConflictsData holds mutually exclusive CF groups from conflicts.json.
// Internally converted from the raw format to flat ConflictEntry slices for API/UI use.
type ConflictsData struct {
	CustomFormats [][]ConflictEntry `json:"custom_formats"`
}

// parseConflicts reads TRaSH conflicts.json (map-keyed by trash_id) into ConflictsData.
func parseConflicts(data []byte) (*ConflictsData, error) {
	var raw conflictsRaw
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	result := &ConflictsData{}
	for _, group := range raw.CustomFormats {
		var entries []ConflictEntry
		for trashID, info := range group {
			entries = append(entries, ConflictEntry{TrashID: trashID, Name: info.Name})
		}
		if len(entries) >= 2 {
			result.CustomFormats = append(result.CustomFormats, entries)
		}
	}
	return result, nil
}

// AppData holds all parsed TRaSH data for one app (radarr or sonarr).
type AppData struct {
	CustomFormats map[string]*TrashCF // keyed by trash_id
	CFGroups      []*TrashCFGroup
	Profiles      []*TrashQualityProfile
	ProfileGroups []*ProfileGroup
	QualitySizes  []*TrashQualitySize
	Naming        *TrashNaming
	Conflicts     *ConflictsData // mutually exclusive CFs from conflicts.json (nil if not present)
}

// PullDiff summarizes what changed in the last pull (for GUI display).
type PullDiff struct {
	PrevCommit string `json:"prevCommit"`
	NewCommit  string `json:"newCommit"`
	Summary    string `json:"summary"` // human-readable diff (same format as Discord)
	Time       string `json:"time"`    // ISO 8601 timestamp of when the change was pulled
}

// TrashData holds all parsed TRaSH data + repo metadata.
type TrashData struct {
	LastPull   time.Time
	CommitHash string
	CommitDate string // git commit date (e.g. "2025-06-12 17:04:00 +0200")
	Changelog  []ChangelogSection
	LastDiff   *PullDiff // diff from last pull (nil if no changes)
	Radarr     AppData
	Sonarr     AppData
}

// --- Trash Store ---

// TrashStore manages the TRaSH repo and parsed data.
type TrashStore struct {
	mu                sync.RWMutex // protects data
	pullMu            sync.Mutex   // serializes clone/pull operations (C4)
	repoMu            sync.RWMutex // protects dataDir git/filesystem access against reset/delete
	data              *TrashData
	dataDir           string                         // path to TRaSH repo clone
	pullError         string                         // last pull error (empty = OK)
	lastChangelogDate string                         // tracks last seen changelog date for new-section detection
	onNewChangelog    func(section ChangelogSection) // called when updates.txt has a new date section
	cfPathMu          sync.Mutex                     // protects cfPathIndex
	cfPathIndex       map[string]map[string]string   // appType -> CF display name -> repo-relative JSON path; lazy-built, nil-out on pull
	repoURLMu         sync.Mutex                     // protects repoURL
	repoURL           string                         // cached origin URL for PR/commit link construction; "" until first resolve / cleared on pull
	localMu           sync.RWMutex                   // protects localEnabled/localPath
	localEnabled      bool                           // Local Source mode: read from localPath, skip all git
	localPath         string                         // local source dir (mirrors guide docs/json + includes); "" falls back to dataDir
}

// SetLocalSource configures Local Source mode. When enabled, sourceDir() returns
// path so filesystem reads come from the local folder; callers of git operations
// check LocalSourceEnabled() and skip. The App sets this from config on startup
// and whenever the setting changes. A no-op (disabled) leaves guide mode intact.
func (ts *TrashStore) SetLocalSource(enabled bool, path string) {
	ts.localMu.Lock()
	ts.localEnabled = enabled
	ts.localPath = path
	ts.localMu.Unlock()
}

// LocalSourceEnabled reports whether Local Source mode is on. Git-operation
// callers (pull, reset, upstream detection) use this to skip in Local mode.
func (ts *TrashStore) LocalSourceEnabled() bool {
	ts.localMu.RLock()
	defer ts.localMu.RUnlock()
	return ts.localEnabled
}

// sourceDir is the directory clonarr reads guide JSON from: the local source
// path in Local mode, else the git clone dir. Filesystem-read sites use this;
// git operations always use dataDir directly (and are skipped in Local mode).
func (ts *TrashStore) sourceDir() string {
	ts.localMu.RLock()
	defer ts.localMu.RUnlock()
	if ts.localEnabled && ts.localPath != "" {
		return ts.localPath
	}
	return ts.dataDir
}

// SetOnNewChangelog sets the callback for when updates.txt has a new date section.
func (ts *TrashStore) SetOnNewChangelog(cb func(section ChangelogSection)) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.onNewChangelog = cb
}

func NewTrashStore(dir string) *TrashStore {
	ts := &TrashStore{
		data:    &TrashData{},
		dataDir: filepath.Join(dir, "trash-guides"),
	}
	// Restore last diff from disk (also sets CommitHash so startup pull can detect changes)
	if data, err := os.ReadFile(filepath.Join(dir, "last-pull-diff.json")); err == nil {
		var diff PullDiff
		if json.Unmarshal(data, &diff) == nil {
			ts.data.LastDiff = &diff
			ts.data.CommitHash = diff.NewCommit
		}
	}
	return ts
}

// Snapshot returns an immutable snapshot of current TRaSH data (C1: safe for long-running operations).
func (ts *TrashStore) Snapshot() *TrashData {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.data // immutable: CloneOrPull builds a new *TrashData and swaps the pointer
}

// SetPullError records a pull failure message for the status API.
func (ts *TrashStore) SetPullError(err string) {
	ts.mu.Lock()
	ts.pullError = err
	ts.mu.Unlock()
}

// CurrentCommit returns the current HEAD commit hash (safe for concurrent reads).
func (ts *TrashStore) CurrentCommit() string {
	snap := ts.Snapshot()
	return snap.CommitHash
}

// WithGuideFiles runs fn with the guide's docs/json/<app> folder (the
// Local Source folder when that is on), holding the repo lock so a pull
// cannot change the files while fn reads them.
func (ts *TrashStore) WithGuideFiles(app string, fn func(fsys fs.FS) error) error {
	if app != "radarr" && app != "sonarr" {
		return fmt.Errorf("unknown app %q", app)
	}
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	src := ts.sourceDir()
	if src == "" {
		return fmt.Errorf("no TRaSH-Guides data yet")
	}
	return fn(os.DirFS(filepath.Join(src, "docs", "json", app)))
}

// DataDir returns the path to the TRaSH repo clone directory.
func (ts *TrashStore) DataDir() string {
	return ts.dataDir
}

// Reset clears the local TRaSH-Guides clone and pull metadata, then replaces
// the in-memory snapshot with an empty dataset. User configuration and locally
// saved profiles/CFs live outside this store and are intentionally untouched.
func (ts *TrashStore) Reset() error {
	// In Local Source mode "Reset" (clear the git clone) does not apply; the local
	// source is cleared by the dedicated Clean action instead. No-op so the guide
	// clone is left untouched while Local mode is on.
	if ts.LocalSourceEnabled() {
		return nil
	}
	if !ts.pullMu.TryLock() {
		return ErrTrashBusy
	}
	defer ts.pullMu.Unlock()

	ts.repoMu.Lock()
	defer ts.repoMu.Unlock()

	dataRoot := filepath.Dir(ts.dataDir)
	paths := []string{
		ts.dataDir,
		filepath.Join(dataRoot, "last-pull.txt"),
		filepath.Join(dataRoot, "last-pull-diff.json"),
	}
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}

	ts.mu.Lock()
	ts.data = &TrashData{}
	ts.pullError = ""
	ts.lastChangelogDate = ""
	ts.mu.Unlock()

	// Reset drops every file under dataDir, so the lazy CF-name-to-path
	// index now points at paths that no longer exist and the cached
	// origin URL belongs to a now-deleted clone. Invalidate so the
	// next attribution lookup rebuilds against the post-reset state.
	ts.invalidateLazyCaches()
	return nil
}

// DiffChangedFiles returns a human-readable summary of files changed between two commits.
// Groups changes by app type (Radarr/Sonarr) and category (CFs, Profiles, Groups, etc).
// Uses git diff --name-status to show Added/Modified/Deleted per file.
func (ts *TrashStore) DiffChangedFiles(prevCommit, newCommit string) string {
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	return ts.diffChangedFilesLocked(prevCommit, newCommit)
}

// diffChangedFilesLocked is DiffChangedFiles without locking. Caller must hold
// repoMu for read or write.
func (ts *TrashStore) diffChangedFilesLocked(prevCommit, newCommit string) string {
	cmd := exec.Command("git", "-C", ts.dataDir, "diff", "--name-status", prevCommit, newCommit)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		log.Printf("DiffChangedFiles: git diff %s..%s failed: %v (stderr: %s)", prevCommit, newCommit, err, stderr.String())
		return ""
	}

	type change struct {
		name   string
		status string // "Added", "Updated", "Removed"
	}
	type appChanges struct {
		cfs      []change
		profiles []change
		groups   []change
		naming   []change
		other    int
	}
	apps := map[string]*appChanges{}
	descChanges := 0

	statusLabel := func(s string) string {
		switch s {
		case "A":
			return "Added"
		case "D":
			return "Removed"
		default:
			return "Updated"
		}
	}

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		// Format: "M\tdocs/json/radarr/cf/obfuscated.json"
		fields := strings.SplitN(line, "\t", 2)
		if len(fields) != 2 {
			continue
		}
		status := statusLabel(fields[0])
		filePath := fields[1]

		// docs/json/{radarr,sonarr}/{cf,quality-profiles,cf-groups,naming,quality-size}/*.json
		parts := strings.Split(filePath, "/")
		if len(parts) >= 5 && parts[0] == "docs" && parts[1] == "json" {
			appType := parts[2]
			category := parts[3]
			filename := parts[len(parts)-1]

			if apps[appType] == nil {
				apps[appType] = &appChanges{}
			}
			ac := apps[appType]

			// Try to read the "name" field from the JSON file for a readable name
			// (won't work for deleted files, falls back to filename)
			readableName := ts.readJSONName(filepath.Join(ts.dataDir, filePath))
			if readableName == "" {
				readableName = strings.TrimSuffix(filename, ".json")
			}

			c := change{name: readableName, status: status}
			switch category {
			case "cf":
				ac.cfs = append(ac.cfs, c)
			case "quality-profiles":
				ac.profiles = append(ac.profiles, c)
			case "cf-groups":
				ac.groups = append(ac.groups, c)
			case "naming":
				ac.naming = append(ac.naming, c)
			default:
				ac.other++
			}
		} else if len(parts) >= 2 && parts[0] == "includes" && parts[1] == "cf-descriptions" {
			descChanges++
		}
	}

	if len(apps) == 0 && descChanges == 0 {
		return ""
	}

	var sb strings.Builder
	writeChanges := func(label string, changes []change) {
		if len(changes) == 0 {
			return
		}
		sb.WriteString("\n**" + label + ":**")
		for _, c := range changes {
			sb.WriteString(fmt.Sprintf("\n- %s (%s)", c.name, c.status))
		}
	}

	for _, appType := range []string{"radarr", "sonarr"} {
		ac := apps[appType]
		if ac == nil {
			continue
		}
		title := strings.ToUpper(appType[:1]) + appType[1:]
		sb.WriteString("\n**" + title + "**")
		writeChanges("Custom Formats", ac.cfs)
		writeChanges("Profiles", ac.profiles)
		writeChanges("Groups", ac.groups)
		writeChanges("Naming", ac.naming)
		if ac.other > 0 {
			sb.WriteString(fmt.Sprintf("\n**Other:** %d files", ac.other))
		}
	}
	if descChanges > 0 {
		sb.WriteString(fmt.Sprintf("\n**Descriptions:** %d updated", descChanges))
	}

	return sb.String()
}

// readJSONName reads the "name" field from a JSON file, returns empty string on failure.
func (ts *TrashStore) readJSONName(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var obj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	return obj.Name
}

// ChangelogEntry represents one change from updates.txt.
type ChangelogEntry struct {
	Type  string `json:"type"`         // "feat", "fix", "refactor", etc.
	Scope string `json:"scope"`        // e.g. "starr-german", "radarr"
	Msg   string `json:"msg"`          // description
	PR    string `json:"pr,omitempty"` // PR number (e.g. "2646")
}

// ChangelogSection groups entries by date.
type ChangelogSection struct {
	Date    string           `json:"date"` // e.g. "2026-03-15"
	Entries []ChangelogEntry `json:"entries"`
}

// Status returns repo status for the API.
type TrashStatus struct {
	LastPull      string             `json:"lastPull"`
	NextPull      string             `json:"nextPull,omitempty"` // server-authoritative next automatic pull time
	NextPullClock string             `json:"nextPullClock,omitempty"`
	ServerNow     string             `json:"serverNow"`
	CommitHash    string             `json:"commitHash"`
	CommitDate    string             `json:"commitDate,omitempty"`
	LastDiff      *PullDiff          `json:"lastDiff,omitempty"`  // what changed in last pull
	Changelog     []ChangelogSection `json:"changelog,omitempty"` // recent updates from updates.txt
	RadarrCFs     int                `json:"radarrCFs"`
	SonarrCFs     int                `json:"sonarrCFs"`
	RadarrGroups  int                `json:"radarrGroups"`
	SonarrGroups  int                `json:"sonarrGroups"`
	RadarrProfs   int                `json:"radarrProfiles"`
	SonarrProfs   int                `json:"sonarrProfiles"`
	Cloned        bool               `json:"cloned"`
	PullError     string             `json:"pullError,omitempty"`
	Pulling       bool               `json:"pulling"`
}

func (ts *TrashStore) Status() TrashStatus {
	// Check pulling status outside the RLock to avoid lock-ordering issues
	pulling := true
	if ts.pullMu.TryLock() {
		pulling = false
		ts.pullMu.Unlock()
	}

	ts.mu.RLock()
	defer ts.mu.RUnlock()

	st := TrashStatus{
		CommitHash:   ts.data.CommitHash,
		CommitDate:   ts.data.CommitDate,
		LastDiff:     ts.data.LastDiff,
		Changelog:    ts.data.Changelog,
		Cloned:       ts.data.CommitHash != "",
		RadarrCFs:    len(ts.data.Radarr.CustomFormats),
		SonarrCFs:    len(ts.data.Sonarr.CustomFormats),
		RadarrGroups: len(ts.data.Radarr.CFGroups),
		SonarrGroups: len(ts.data.Sonarr.CFGroups),
		RadarrProfs:  len(ts.data.Radarr.Profiles),
		SonarrProfs:  len(ts.data.Sonarr.Profiles),
		PullError:    ts.pullError,
		Pulling:      pulling,
	}
	if !ts.data.LastPull.IsZero() {
		st.LastPull = ts.data.LastPull.Format(time.RFC3339)
	}
	return st
}

// changelogEntryRe matches lines like: - [feat(scope): message](url)
var changelogEntryRe = regexp.MustCompile(`^- \[(\w+)\(([^)]+)\):\s*(.+?)\]\(https://github\.com/[^/]+/[^/]+/pull/(\d+)\)`)

// parseChangelog reads updates.txt and returns the most recent maxSections changelog sections.
// Format: "# YYYY-MM-DD HH:MM" headers followed by "- [type(scope): msg](pr-url)" entries.
// Skips chore entries (not useful for end users).
func parseChangelog(path string, maxSections int) []ChangelogSection {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var sections []ChangelogSection
	var current *ChangelogSection

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if strings.HasPrefix(line, "# ") {
			// Date header: "# 2026-03-15 02:38"
			dateStr := strings.TrimPrefix(line, "# ")
			if sp := strings.IndexByte(dateStr, ' '); sp > 0 {
				dateStr = dateStr[:sp] // keep only the date part
			}
			if current != nil && len(current.Entries) > 0 {
				sections = append(sections, *current)
				if len(sections) >= maxSections {
					break
				}
			}
			current = &ChangelogSection{Date: dateStr}
			continue
		}

		if current == nil || !strings.HasPrefix(line, "- [") {
			continue
		}

		m := changelogEntryRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		entryType := strings.ToLower(m[1])
		// Skip chore/style/docs — not useful for end users
		if entryType == "chore" || entryType == "style" || entryType == "docs" || entryType == "ci" {
			continue
		}
		current.Entries = append(current.Entries, ChangelogEntry{
			Type:  entryType,
			Scope: m[2],
			Msg:   m[3],
			PR:    m[4],
		})
	}

	// Don't forget the last section
	if current != nil && len(current.Entries) > 0 && len(sections) < maxSections {
		sections = append(sections, *current)
	}

	return sections
}

// PullChange describes one file change observed during a TRaSH pull.
// Status is one of "added", "removed", "modified", "renamed".
type PullChange struct {
	App      string // "radarr" or "sonarr"
	Category string // "CF" / "CF group" / "Profile" / "Naming" / etc.
	Name     string // basename without .json extension; empty for category-level files (conflicts)
	Status   string
}

// PullChangeSet aggregates structured changes between two TRaSH commits,
// used to build a human-readable summary of what a pull actually changed.
// Empty slice = no JSON changes (the commit may have moved for non-JSON
// updates like includes/cf-descriptions/, which we don't surface per-file).
// Distinct from the existing PullDiff type, which is the GUI/persistence
// summary for the changelog banner.
type PullChangeSet struct {
	Changes []PullChange
}

// trashCategoryNames maps the on-disk subdirectory name to a friendly label
// used in pull-summary log lines. Files that don't fall under one of these
// keys are skipped (we only summarise the data Clonarr actually parses).
var trashCategoryNames = map[string]string{
	"cf":                     "CF",
	"cf-groups":              "CF group",
	"quality-profiles":       "Profile",
	"quality-profile-groups": "Profile group",
	"quality-size":           "Quality size",
	"naming":                 "Naming",
	"conflicts":              "Conflicts",
}

// classifyTrashPath maps a path inside docs/json/<app>/... to (app, category, name).
// Returns nil for paths we don't track. Handles both directory-style
// (docs/json/radarr/cf/foo.json) and file-style (docs/json/radarr/conflicts.json).
func classifyTrashPath(p string) *PullChange {
	parts := strings.Split(p, "/")
	if len(parts) < 4 || parts[0] != "docs" || parts[1] != "json" {
		return nil
	}
	app := parts[2]
	if app != "radarr" && app != "sonarr" {
		return nil
	}
	var subdir, name string
	if len(parts) == 4 {
		// docs/json/<app>/<file>.json — single-file category like conflicts.json
		subdir = strings.TrimSuffix(parts[3], ".json")
	} else {
		// docs/json/<app>/<subdir>/<file>.json
		subdir = parts[3]
		name = strings.TrimSuffix(parts[len(parts)-1], ".json")
	}
	cat, ok := trashCategoryNames[subdir]
	if !ok {
		return nil
	}
	return &PullChange{App: app, Category: cat, Name: name}
}

// CommitGroupInfo describes a cf-group's state at a specific git commit.
// Returned by GroupsAtCommit and used by the rule-migration path so
// pre-fix rules can populate PriorAvailableGroups retroactively.
type CommitGroupInfo struct {
	DefaultEnabled bool     // group.Default == "true" at this commit
	Includes       []string // profile trash_ids in quality_profiles.include
	// DefaultCFs lists the CF trash_ids inside this group that were either
	// required (cf.required == true) or default-on (cf.default == true) at
	// the commit — i.e. the CFs that would auto-include for profiles in
	// Includes if the group itself is DefaultEnabled. Used by the v2.5.8
	// MigrateExcludedCFs path to reconstruct trash_defaults at LastSyncCommit.
	DefaultCFs []string
}

// GroupsAtCommit returns cf-group trash_ids and their state at the given git
// commit, plus whether the commit lookup succeeded. Walks both
// radarr/cf-groups/ and sonarr/cf-groups/ and reads each .json via
// `git show <commit>:<path>`.
//
// ok=false means the repo/commit could not be read, so callers should not
// persist an empty snapshot. ok=true with an empty map is a valid lookup that
// found no groups.
func (ts *TrashStore) GroupsAtCommit(commit string) (map[string]CommitGroupInfo, bool) {
	if commit == "" || ts.dataDir == "" {
		return nil, false
	}
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	commitCmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "cat-file", "-e", commit+"^{commit}")
	if err := commitCmd.Run(); err != nil {
		return nil, false
	}

	result := make(map[string]CommitGroupInfo)
	for _, app := range []string{"radarr", "sonarr"} {
		dir := "docs/json/" + app + "/cf-groups/"
		listCmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "ls-tree", "--name-only", commit, dir)
		listOut, err := listCmd.Output()
		if err != nil {
			return nil, false
		}
		for _, path := range strings.Split(strings.TrimSpace(string(listOut)), "\n") {
			if !strings.HasSuffix(path, ".json") {
				continue
			}
			showCmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "show", commit+":"+path)
			content, err := showCmd.Output()
			if err != nil {
				continue
			}
			var g struct {
				TrashID         string `json:"trash_id"`
				Default         string `json:"default"`
				QualityProfiles struct {
					Include map[string]string `json:"include"`
				} `json:"quality_profiles"`
				CustomFormats []struct {
					TrashID  string `json:"trash_id"`
					Required bool   `json:"required"`
					Default  *bool  `json:"default"`
				} `json:"custom_formats"`
			}
			if err := json.Unmarshal(content, &g); err != nil {
				continue
			}
			if g.TrashID == "" {
				continue
			}
			includes := make([]string, 0, len(g.QualityProfiles.Include))
			for _, profTID := range g.QualityProfiles.Include {
				includes = append(includes, profTID)
			}
			defaultCFs := make([]string, 0)
			for _, cf := range g.CustomFormats {
				if cf.TrashID == "" {
					continue
				}
				isDefault := cf.Default != nil && *cf.Default
				if !cf.Required && !isDefault {
					continue
				}
				defaultCFs = append(defaultCFs, cf.TrashID)
			}
			result[g.TrashID] = CommitGroupInfo{
				DefaultEnabled: g.Default == "true",
				Includes:       includes,
				DefaultCFs:     defaultCFs,
			}
		}
	}
	return result, true
}

// CommitProfileFormatItems returns the set of CF trash_ids referenced by the
// profile's formatItems map at the given git commit. ok=false means the repo /
// commit could not be read or the profile was not found at that commit.
//
// Used by v2.5.8 MigrateExcludedCFs to reconstruct trash_defaults at each
// rule's LastSyncCommit so implicit opt-outs (pre-fix data) can be migrated
// into the explicit ExcludedCFs field.
func (ts *TrashStore) CommitProfileFormatItems(profileTrashID, commit string) (map[string]bool, bool) {
	if commit == "" || profileTrashID == "" || ts.dataDir == "" {
		return nil, false
	}
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Verify the commit exists first to avoid noisy errors on missing refs.
	if err := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "cat-file", "-e", commit+"^{commit}").Run(); err != nil {
		return nil, false
	}

	for _, app := range []string{"radarr", "sonarr"} {
		dir := "docs/json/" + app + "/quality-profiles/"
		listCmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "ls-tree", "--name-only", commit, dir)
		listOut, err := listCmd.Output()
		if err != nil {
			continue
		}
		for _, path := range strings.Split(strings.TrimSpace(string(listOut)), "\n") {
			if !strings.HasSuffix(path, ".json") {
				continue
			}
			showCmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "show", commit+":"+path)
			content, err := showCmd.Output()
			if err != nil {
				continue
			}
			var p struct {
				TrashID     string            `json:"trash_id"`
				FormatItems map[string]string `json:"formatItems"`
			}
			if err := json.Unmarshal(content, &p); err != nil {
				continue
			}
			if p.TrashID != profileTrashID {
				continue
			}
			out := make(map[string]bool, len(p.FormatItems))
			for _, tid := range p.FormatItems {
				out[tid] = true
			}
			return out, true
		}
	}
	return nil, false
}

// DiffPull runs `git diff --name-status <prev>..<new> -- docs/json/` and
// classifies each changed file. Returns an empty PullChangeSet if either commit
// hash is missing or unchanged (no diff to report). Errors are surfaced so
// the caller can fall back to a generic "commit changed" log line if the
// diff command fails for any reason.
func (ts *TrashStore) DiffPull(prevCommit, newCommit string) (*PullChangeSet, error) {
	if prevCommit == "" || newCommit == "" || prevCommit == newCommit {
		return &PullChangeSet{}, nil
	}
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()

	// 10s timeout — `git diff --name-status` on the sparse-checkout repo is
	// normally a milliseconds operation, but a wedged filesystem (NFS drop,
	// disk failure) could otherwise hang the goroutine forever. Failing the
	// diff just means the user gets the basic "commit X → Y" log line without
	// the per-file breakdown; the pull itself is unaffected.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "diff", "--name-status",
		prevCommit+".."+newCommit, "--", "docs/json/")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	diff := &PullChangeSet{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		// Format: "<status>\t<path>" or "<status>\t<old>\t<new>" for renames.
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		statusCode := fields[0]
		path := fields[len(fields)-1]
		change := classifyTrashPath(path)
		if change == nil {
			continue
		}
		switch {
		case strings.HasPrefix(statusCode, "A"):
			change.Status = "added"
		case strings.HasPrefix(statusCode, "D"):
			change.Status = "removed"
		case strings.HasPrefix(statusCode, "R"):
			change.Status = "renamed"
		default:
			// M, C, T (mode change), and any other status → treat as modified
			change.Status = "modified"
		}
		diff.Changes = append(diff.Changes, *change)
	}
	return diff, nil
}

// SummaryByApp returns a compact one-line breakdown of changes for one app.
// Format: "CFs: +2/-1/~3 · CF groups: +1 · Profiles: ~1". Counts of zero are
// omitted within each category. Returns "" when the app has no changes.
func (d *PullChangeSet) SummaryByApp(app string) string {
	if d == nil || len(d.Changes) == 0 {
		return ""
	}
	type counts struct{ added, removed, modified int }
	bucket := map[string]*counts{}
	for _, c := range d.Changes {
		if c.App != app {
			continue
		}
		b := bucket[c.Category]
		if b == nil {
			b = &counts{}
			bucket[c.Category] = b
		}
		switch c.Status {
		case "added":
			b.added++
		case "removed":
			b.removed++
		default: // modified, renamed
			b.modified++
		}
	}
	if len(bucket) == 0 {
		return ""
	}
	cats := make([]string, 0, len(bucket))
	for k := range bucket {
		cats = append(cats, k)
	}
	sort.Strings(cats)
	parts := make([]string, 0, len(cats))
	for _, cat := range cats {
		c := bucket[cat]
		seg := []string{}
		if c.added > 0 {
			seg = append(seg, fmt.Sprintf("+%d", c.added))
		}
		if c.removed > 0 {
			seg = append(seg, fmt.Sprintf("-%d", c.removed))
		}
		if c.modified > 0 {
			seg = append(seg, fmt.Sprintf("~%d", c.modified))
		}
		parts = append(parts, fmt.Sprintf("%ss: %s", cat, strings.Join(seg, "/")))
	}
	return strings.Join(parts, " · ")
}

// DetailLines returns up to maxLines per-change descriptions, with a final
// "...and N more" line when truncated. Each line is formatted as
// "+ Radarr CF: HDR10+ Boost". Used to surface the actual file-level changes
// after the SummaryByApp aggregate counts.
func (d *PullChangeSet) DetailLines(maxLines int) []string {
	if d == nil || len(d.Changes) == 0 {
		return nil
	}
	symbol := map[string]string{"added": "+", "removed": "-", "modified": "~", "renamed": "→"}
	out := make([]string, 0, maxLines+1)
	for i, c := range d.Changes {
		if i >= maxLines {
			out = append(out, fmt.Sprintf("...and %d more", len(d.Changes)-i))
			break
		}
		sym := symbol[c.Status]
		// Capitalize first letter of app name for log readability ("Radarr" / "Sonarr").
		appLabel := c.App
		if len(appLabel) > 0 {
			appLabel = strings.ToUpper(appLabel[:1]) + appLabel[1:]
		}
		if c.Name == "" {
			out = append(out, fmt.Sprintf("%s %s %s", sym, appLabel, c.Category))
		} else {
			out = append(out, fmt.Sprintf("%s %s %s: %s", sym, appLabel, c.Category, c.Name))
		}
	}
	return out
}

// CloneOrPull clones or pulls the TRaSH repo, then re-parses all data.
// cleanStaleGitLocks removes any *.lock files git left behind from an
// interrupted operation (container killed mid-fetch, mid-reset, mid-
// config). These locks block subsequent git invocations:
//
//   - shallow.lock     blocks `git fetch --deepen=1`
//   - index.lock       blocks `git reset`, `git sparse-checkout set`
//   - HEAD.lock        blocks `git reset`
//   - config.lock      blocks `git config`, `git remote set-url`
//   - packed-refs.lock blocks anything that rewrites refs
//   - FETCH_HEAD.lock  blocks `git fetch`
//   - refs/**/*.lock   blocks atomic ref updates
//
// Safe to call pre-emptively: Clonarr is the only writer to this repo
// (pullMu serializes all our git calls, no external process touches
// /data/trash-guides). If a lock exists when we start, it is by
// definition stale from our own interrupted previous run.
//
// Flat scan over refs/{heads,remotes/origin,tags} is sufficient —
// Clonarr only tracks `origin/master` or `origin/main`, so nested ref
// hierarchies don't apply.
//
// Reported via GitHub issue #23 + PR #24 (fiservedpi, 2026-04-22).
func cleanStaleGitLocks(gitDir string) {
	// Top-level standard locks.
	for _, name := range []string{
		"HEAD.lock",
		"index.lock",
		"config.lock",
		"packed-refs.lock",
		"shallow.lock",
		"FETCH_HEAD.lock",
	} {
		p := filepath.Join(gitDir, name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if err := os.Remove(p); err != nil {
			log.Printf("Warning: failed to remove stale git lock %s: %v", name, err)
		} else {
			log.Printf("Removed stale git lock: %s", name)
		}
	}
	// Flat ref-lock scan — only the three dirs Clonarr's refs actually live in.
	// Branch-name assumption: Clonarr tracks origin/master or origin/main (flat,
	// no slashes). If TrashRepo.Branch ever becomes a slashed name like
	// "feature/foo", the corresponding lock lands in refs/remotes/origin/feature/
	// which this flat scan would miss — swap to filepath.WalkDir then.
	for _, refDir := range []struct{ absPath, label string }{
		{filepath.Join(gitDir, "refs", "heads"), "refs/heads"},
		{filepath.Join(gitDir, "refs", "remotes", "origin"), "refs/remotes/origin"},
		{filepath.Join(gitDir, "refs", "tags"), "refs/tags"},
	} {
		entries, err := os.ReadDir(refDir.absPath)
		if err != nil {
			continue // dir doesn't exist — fine, nothing to clean
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".lock") {
				continue
			}
			p := filepath.Join(refDir.absPath, e.Name())
			if err := os.Remove(p); err != nil {
				log.Printf("Warning: failed to remove stale ref lock %s: %v", p, err)
			} else {
				log.Printf("Removed stale git ref lock: %s/%s", refDir.label, e.Name())
			}
		}
	}
}

// Serialized via pullMu (C4: prevents concurrent git operations).
func (ts *TrashStore) CloneOrPull(repoURL, branch string) error {
	// Local Source mode never pulls — the local folder is the source of truth and
	// git-reset would wipe the user's edits. No-op (the pull wrappers re-read the
	// local folder via runLocalReload instead). Defensive: callers branch first.
	if ts.LocalSourceEnabled() {
		return nil
	}
	// C3: Validate inputs to prevent git flag injection
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name: %q", branch)
	}
	if !strings.HasPrefix(repoURL, "https://") && !strings.HasPrefix(repoURL, "http://") {
		return fmt.Errorf("invalid repo URL: must start with https:// or http://")
	}

	// C4: Only one pull at a time
	if !ts.pullMu.TryLock() {
		return fmt.Errorf("pull already in progress")
	}
	defer ts.pullMu.Unlock()

	ts.repoMu.Lock()
	defer ts.repoMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(ts.dataDir), 0755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	if _, err := os.Stat(filepath.Join(ts.dataDir, ".git")); err == nil {
		// Clean any stale *.lock files from an interrupted previous run
		// before issuing any git command. Container restarts mid-pull
		// (or a killed `git` subprocess for any reason) leaves locks
		// behind that cascade into "fatal: Unable to create lock"
		// errors on the next run. See cleanStaleGitLocks for the full
		// lock-file catalogue and rationale.
		cleanStaleGitLocks(filepath.Join(ts.dataDir, ".git"))

		// Disable git auto-gc — it detaches into the background and the orphan
		// gets reparented to PID 1 (clonarr), which doesn't reap unknown children,
		// causing zombie process buildup over time. (v1.8.5 zombie leak fix)
		disableGC := exec.Command("git", "-C", ts.dataDir, "config", "gc.auto", "0")
		if err := disableGC.Run(); err != nil {
			log.Printf("Warning: failed to disable git gc.auto: %v", err)
		}

		// Ensure sparse-checkout config matches the current clonarr version's
		// expected pattern. Runs unconditionally — git's sparse-checkout set
		// is idempotent (no-op if already matches), and the cost of always
		// running it is negligible (~10ms). Upgrades that change the file
		// set (add/remove paths) pick them up automatically on the next
		// pull, not just on fresh clones.
		for _, cmd := range []*exec.Cmd{
			exec.Command("git", "-C", ts.dataDir, "config", "core.sparseCheckout", "true"),
			exec.Command("git", "-C", ts.dataDir, "sparse-checkout", "set", "--no-cone",
				"docs/json/", "docs/updates.txt", "includes/cf-descriptions/"),
		} {
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				log.Printf("Warning: sparse-checkout sync: %v", err)
			}
		}

		// Ensure remote URL matches config (user may have changed repo in UI)
		setURL := exec.Command("git", "-C", ts.dataDir, "remote", "set-url", "origin", repoURL)
		setURL.Stdout = os.Stdout
		setURL.Stderr = os.Stderr
		if err := setURL.Run(); err != nil {
			log.Printf("Warning: failed to update remote URL: %v", err)
		}

		// M13: Pull with explicit branch (deepen=1 so previous commit is available for diff)
		log.Printf("Pulling TRaSH repo in %s (branch: %s)", ts.dataDir, branch)
		cmd := exec.Command("git", "-C", ts.dataDir, "fetch", "--deepen=1", "origin", branch)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git fetch: %w", err)
		}
		// Reset to FETCH_HEAD, not origin/<branch>. The initial clone uses
		// --depth=1 --branch <X> (implicitly --single-branch), so the remote
		// refspec only tracks the originally-cloned branch. When the user
		// later points clonarr at a different branch (e.g. a TRaSH PR/feature
		// branch, often with a "/" in the name), `fetch origin <branch>`
		// updates FETCH_HEAD but NOT refs/remotes/origin/<branch>, so
		// `reset --hard origin/<branch>` fails with exit 128 (Issue #51).
		// FETCH_HEAD is always written by the preceding fetch and points at
		// the same commit. (No-slash branch names are unaffected either way.)
		cmd = exec.Command("git", "-C", ts.dataDir, "reset", "--hard", "FETCH_HEAD")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git reset: %w", err)
		}
	} else {
		// Clone with sparse-checkout — only fetch the files Clonarr needs
		log.Printf("Cloning TRaSH repo %s → %s (sparse-checkout)", repoURL, ts.dataDir)
		cmd := exec.Command("git", "clone", "--depth=1", "--branch", branch,
			"--filter=blob:none", "--sparse", repoURL, ts.dataDir)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git clone: %w", err)
		}
		cmd = exec.Command("git", "-C", ts.dataDir, "sparse-checkout", "set", "--no-cone",
			"docs/json/", "docs/updates.txt", "includes/cf-descriptions/")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("sparse-checkout set: %w", err)
		}

		// Disable git auto-gc on fresh clone — see migration block above (v1.8.5).
		disableGC := exec.Command("git", "-C", ts.dataDir, "config", "gc.auto", "0")
		if err := disableGC.Run(); err != nil {
			log.Printf("Warning: failed to disable git gc.auto: %v", err)
		}
	}

	// Persist the actual-pull timestamp so loadAndSwap (which is shared
	// with LoadFromDisk) can show "TRaSH synced X ago" without the
	// disk-load mistakenly resetting it to "now". Written before the swap
	// so the in-memory snapshot picks it up via the read in loadAndSwap.
	pullStamp := time.Now().UTC().Format(time.RFC3339)
	if werr := os.WriteFile(filepath.Join(filepath.Dir(ts.dataDir), "last-pull.txt"), []byte(pullStamp), 0644); werr != nil {
		log.Printf("Warning: failed to persist last-pull timestamp: %v", werr)
	}
	return ts.loadAndSwap()
}

// LoadFromDisk parses the already-cloned TRaSH repo on disk and atomically
// swaps the result into the store's snapshot, without any git operations.
//
// Used at startup when PullInterval is disabled: we must still populate the
// in-memory snapshot (otherwise the app boots with no CF/profile data), but
// we respect the user's choice not to pull on every container restart.
//
// Errors if the repo is not cloned yet — callers should fall back to
// CloneOrPull for the first-run case.
func (ts *TrashStore) LoadFromDisk() error {
	if !ts.pullMu.TryLock() {
		return fmt.Errorf("pull already in progress")
	}
	defer ts.pullMu.Unlock()

	ts.repoMu.Lock()
	defer ts.repoMu.Unlock()

	if ts.LocalSourceEnabled() {
		// Local source is not a git repo; verify it has data to parse instead of
		// checking for .git. loadAndSwap reads from sourceDir() with no git.
		src := ts.sourceDir()
		if _, err := os.Stat(filepath.Join(src, "docs", "json")); err != nil {
			return fmt.Errorf("local source has no docs/json at %s (seed it first)", src)
		}
	} else if _, err := os.Stat(filepath.Join(ts.dataDir, ".git")); err != nil {
		return fmt.Errorf("TRaSH repo not cloned at %s", ts.dataDir)
	}

	return ts.loadAndSwap()
}

// loadAndSwap reads commit metadata + parses CF/profile JSON from the on-disk
// repo and atomically swaps a new snapshot into the store. Caller must hold
// pullMu and repoMu.
//
// On failure, records the error in ts.pullError so TrashStatus / the UI can
// surface a "pull failing" state instead of silently showing a stale snapshot.
// Success clears pullError. (Pre-existing behavior: the error path only
// returned the error to the caller and never updated pullError — so a
// corrupted on-disk repo after a failed parse looked "clean" in the UI.)
func (ts *TrashStore) loadAndSwap() error {
	// In Local Source mode there is no git: the commit hash + date stay empty and
	// the diff step below is skipped. parseAll / parseChangelog already read from
	// sourceDir(), so the data itself comes from the local folder.
	local := ts.LocalSourceEnabled()

	// Get commit hash (guide mode only). Pin to 7 chars: bare "--short" uses git's
	// auto length, which grows as the repo gains objects (7 -> 9 -> 10...), so the
	// same commit gets stored at different lengths across pulls. That tripped the
	// raw-string "did it change?" checks into a phantom "TRaSH-Guides Updated".
	// 7 chars matches the UI; git only extends past 7 on genuine ambiguity.
	var commitHash string
	if !local {
		hash, err := exec.Command("git", "-C", ts.dataDir, "rev-parse", "--short=7", "HEAD").Output()
		if err != nil {
			ts.SetPullError(err.Error())
			return fmt.Errorf("get commit hash: %w", err)
		}
		commitHash = strings.TrimSpace(string(hash))
	}

	// Parse all data — builds a new *TrashData (C1: old snapshot remains valid)
	data, err := ts.parseAll()
	if err != nil {
		ts.SetPullError(err.Error())
		return fmt.Errorf("parse TRaSH data: %w", err)
	}
	data.CommitHash = commitHash // "" in Local mode
	// Get commit date (guide mode only)
	if !local {
		commitDate, err := exec.Command("git", "-C", ts.dataDir, "log", "-1", "--format=%ci").Output()
		if err == nil {
			data.CommitDate = strings.TrimSpace(string(commitDate))
		}
	}
	// Parse changelog from updates.txt
	data.Changelog = parseChangelog(filepath.Join(ts.sourceDir(), "docs", "updates.txt"), 5)
	// LastPull is the timestamp of the last actual git pull, NOT this load.
	// Persisted alongside the data dir so a load-from-disk (test workflow,
	// scheduled pull mode that skips startup pull) preserves the prior
	// pull's timestamp instead of resetting to "now" on every restart.
	// Written by CloneOrPull on success; read here so both paths agree.
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(ts.dataDir), "last-pull.txt")); err == nil {
		if t, perr := time.Parse(time.RFC3339, strings.TrimSpace(string(raw))); perr == nil {
			data.LastPull = t
		}
	}

	// Generate diff from previous commit (if available)
	ts.mu.RLock()
	prevCommit := ts.data.CommitHash
	prevChangelogDate := ts.lastChangelogDate
	ts.mu.RUnlock()

	if local {
		// Local mode has no commits to diff; preserve any previous diff for the GUI.
		data.LastDiff = ts.data.LastDiff
	} else if prevCommit != "" && !commitMatches(prevCommit, data.CommitHash) {
		if diff := ts.diffChangedFilesLocked(prevCommit, data.CommitHash); diff != "" {
			data.LastDiff = &PullDiff{
				PrevCommit: prevCommit,
				NewCommit:  data.CommitHash,
				Summary:    diff,
				Time:       time.Now().Format(time.RFC3339),
			}
			// Persist to disk so it survives restarts
			if raw, err := json.Marshal(data.LastDiff); err == nil {
				_ = os.WriteFile(filepath.Join(filepath.Dir(ts.dataDir), "last-pull-diff.json"), raw, 0644)
			}
		}
	} else {
		// No changes — preserve previous diff so GUI keeps showing it
		data.LastDiff = ts.data.LastDiff
	}

	// Track changelog date for new-section detection
	newChangelogDate := ""
	if len(data.Changelog) > 0 {
		newChangelogDate = data.Changelog[0].Date
	}

	// Atomic swap
	ts.mu.Lock()
	ts.data = data
	ts.pullError = ""
	ts.lastChangelogDate = newChangelogDate
	ts.mu.Unlock()

	// Drop the lazy caches (CF-name-to-path index and origin URL) so any
	// rename/addition or branch-switch in this pull is picked up by the
	// next Sync History attribution lookup.
	ts.invalidateLazyCaches()

	// Notify if changelog has a new section (for separate Discord notification)
	if newChangelogDate != "" && newChangelogDate != prevChangelogDate && prevChangelogDate != "" && ts.onNewChangelog != nil {
		ts.onNewChangelog(data.Changelog[0])
	}

	log.Printf("TRaSH data loaded: Radarr %d CFs / %d profiles, Sonarr %d CFs / %d profiles",
		len(data.Radarr.CustomFormats), len(data.Radarr.Profiles),
		len(data.Sonarr.CustomFormats), len(data.Sonarr.Profiles))

	return nil
}

// parseAll parses all TRaSH JSON data for both radarr and sonarr.
func (ts *TrashStore) parseAll() (*TrashData, error) {
	data := &TrashData{}

	radarr, err := ts.parseAppData("radarr")
	if err != nil {
		return nil, fmt.Errorf("radarr: %w", err)
	}
	data.Radarr = radarr

	sonarr, err := ts.parseAppData("sonarr")
	if err != nil {
		return nil, fmt.Errorf("sonarr: %w", err)
	}
	data.Sonarr = sonarr

	return data, nil
}

// parseAppData parses all JSON for a single app (radarr or sonarr).
func (ts *TrashStore) parseAppData(app string) (AppData, error) {
	src := ts.sourceDir()
	base := filepath.Join(src, "docs", "json", app)
	ad := AppData{
		CustomFormats: make(map[string]*TrashCF),
	}

	// Load CF descriptions from includes/cf-descriptions/*.md
	descMap := loadCFDescriptions(src)

	// Parse CFs
	cfDir := filepath.Join(base, "cf")
	if entries, err := os.ReadDir(cfDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			cf, err := parseJSON[TrashCF](filepath.Join(cfDir, e.Name()))
			if err != nil {
				log.Printf("Warning: skip CF %s/%s: %v", app, e.Name(), err)
				continue
			}
			if cf.TrashID != "" {
				// Attach description: try app-specific first (x265-hd-radarr.md), then generic (truehd-atmos.md)
				key := strings.TrimSuffix(e.Name(), ".json")
				if desc, ok := descMap[key+"-"+app]; ok {
					cf.Description = desc
				} else if desc, ok := descMap[key]; ok {
					cf.Description = desc
				}
				// Preserve filename stem so the frontend can build
				// accurate TRaSH-Guides URLs (json link + docs anchor)
				// without guessing from cf.Name.
				cf.JSONSlug = key
				ad.CustomFormats[cf.TrashID] = cf
			}
		}
	}

	// Parse CF groups
	groupDir := filepath.Join(base, "cf-groups")
	if entries, err := os.ReadDir(groupDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			g, err := parseJSON[TrashCFGroup](filepath.Join(groupDir, e.Name()))
			if err != nil {
				log.Printf("Warning: skip CF group %s/%s: %v", app, e.Name(), err)
				continue
			}
			ad.CFGroups = append(ad.CFGroups, g)
		}
	}

	// Parse quality profiles
	profDir := filepath.Join(base, "quality-profiles")
	if entries, err := os.ReadDir(profDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			profPath := filepath.Join(profDir, e.Name())
			p, err := parseJSON[TrashQualityProfile](profPath)
			if err != nil {
				log.Printf("Warning: skip profile %s/%s: %v", app, e.Name(), err)
				continue
			}
			// Extract formatItems key order from raw JSON (Go maps lose insertion order)
			if order, err := extractFormatItemsOrder(profPath); err == nil {
				p.FormatItemsOrder = order
			}
			ad.Profiles = append(ad.Profiles, p)
		}
	}

	// Parse profile groups
	groupsFile := filepath.Join(base, "quality-profile-groups", "groups.json")
	if data, err := os.ReadFile(groupsFile); err == nil {
		var groups []*ProfileGroup
		if err := json.Unmarshal(data, &groups); err != nil {
			log.Printf("Warning: skip profile groups %s: %v", app, err)
		} else {
			ad.ProfileGroups = groups
		}
	}

	// Parse quality sizes
	qsDir := filepath.Join(base, "quality-size")
	if entries, err := os.ReadDir(qsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			qs, err := parseJSON[TrashQualitySize](filepath.Join(qsDir, e.Name()))
			if err != nil {
				log.Printf("Warning: skip quality-size %s/%s: %v", app, e.Name(), err)
				continue
			}
			ad.QualitySizes = append(ad.QualitySizes, qs)
		}
	}

	// Parse naming schemes
	namingDir := filepath.Join(base, "naming")
	if entries, err := os.ReadDir(namingDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			n, err := parseJSON[TrashNaming](filepath.Join(namingDir, e.Name()))
			if err != nil {
				log.Printf("Warning: skip naming %s/%s: %v", app, e.Name(), err)
				continue
			}
			ad.Naming = n
			break // one naming file per app
		}
	}

	// Parse conflicts.json (mutually exclusive CFs) — nil if file doesn't exist yet
	conflictsFile := filepath.Join(base, "conflicts.json")
	if data, err := os.ReadFile(conflictsFile); err == nil {
		if conflicts, err := parseConflicts(data); err != nil {
			log.Printf("Warning: skip conflicts %s: %v", app, err)
		} else if len(conflicts.CustomFormats) > 0 {
			ad.Conflicts = conflicts
			log.Printf("Loaded %d conflict groups for %s", len(conflicts.CustomFormats), app)
		}
	}

	return ad, nil
}

// Regex patterns for stripping markdown/HTML from CF descriptions.
//
// reMarkdownLn captures two groups: link text ($1) and URL ($2). The URL
// portion uses `(?:[^()]|\([^()]*\))*` so links whose destination itself
// contains a paren pair survive matching — common with Wikipedia
// disambiguators like `(streaming_service)` in
// `https://en.wikipedia.org/wiki/VRV_(streaming_service)`. The original
// `[^)]*` form stopped at the first `)`, leaving the outer close-paren
// plus any trailing Jekyll attribute syntax (`{:target="_blank" rel="..."}`)
// orphaned in the rendered description.
//
// The optional third group consumes the Jekyll attribute block so it
// doesn't leak into the rendered output, but the value is discarded —
// every emitted anchor gets a fixed `target=_blank rel="noopener
// noreferrer"` regardless of what TRaSH's attribute block said.
var (
	reHTML        = regexp.MustCompile(`<[^>]+>`)
	reMarkdownLn  = regexp.MustCompile(`\[([^\]]+)\]\(((?:[^()]|\([^()]*\))*)\)(\{[^}]*\})?`)
	// reImage matches markdown image syntax !\[alt](url){attrs} — runs
	// BEFORE reMarkdownLn so the link regex doesn't strip the alt-text
	// part and leave a dangling "!" prefix in output.
	reImage       = regexp.MustCompile(`!\[[^\]]*\]\(((?:[^()]|\([^()]*\))*)\)(\{[^}]*\})?`)
	reComment     = regexp.MustCompile(`<!--[\s\S]*?-->`)
	reTemplate    = regexp.MustCompile(`\{\{[^}]+\}\}`)
	reIncludeMd   = regexp.MustCompile(`\{!\s*include-markdown\s+"[^"]+"\s*!\}`)
	reSnippetIncl = regexp.MustCompile(`--8<--\s+"[^"]+"`)
	reAdmonition  = regexp.MustCompile(`\?\?\?\s+\w+\s+"[^"]*"`)
	// reAdmonExclaim matches MkDocs always-shown admonition headers
	// (!!! type) with optional title. Body content of the admonition
	// (the indented lines) stays in output as a regular paragraph —
	// only the decorative !!! header is dropped, matching how
	// reAdmonition treats ??? collapsible headers.
	reAdmonExclaim = regexp.MustCompile(`(?m)^!!!\s+\w+(\s+"[^"]*")?\s*$`)
	// reItalic matches single-asterisk markdown italics (*text*). Runs
	// AFTER the ** bold strip so the ** of any **bold** wrappers cannot
	// be misread as two solo asterisks. Solo asterisks not part of a
	// matched pair (e.g. paths like *.json, arithmetic) stay. Output is
	// <em> since sanitizeHTML allows it - same convert-vs-strip choice
	// we already made for markdown links + lists + tables.
	reItalic       = regexp.MustCompile(`\*([^*\n]+)\*`)
	reTitleLine    = regexp.MustCompile(`(?m)^\*\*[^*]+\*\*\s*$`)
)

// loadCFDescriptions reads includes/cf-descriptions/*.md and returns a map of
// base filename (without .md) to cleaned description text.
func loadCFDescriptions(repoDir string) map[string]string {
	descDir := filepath.Join(repoDir, "includes", "cf-descriptions")
	entries, err := os.ReadDir(descDir)
	if err != nil {
		return nil
	}

	descs := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(descDir, e.Name()))
		if err != nil {
			continue
		}
		text := cleanDescription(string(data))
		if text != "" {
			key := strings.TrimSuffix(e.Name(), ".md")
			descs[key] = text
		}
	}
	return descs
}

// escapeHTML escapes HTML special characters to prevent XSS.
func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "'", "&#39;")
	return s
}

// cleanDescription strips HTML, markdown links, template variables, includes, and comments.
func cleanDescription(raw string) string {
	s := reComment.ReplaceAllString(raw, "")
	s = reHTML.ReplaceAllString(s, "")
	s = reTitleLine.ReplaceAllString(s, "")
	// Strip markdown image refs ![alt](url) BEFORE running the link
	// regex. The link regex doesn't account for the leading "!", so
	// without this step images get half-eaten into anchors with a
	// dangling "!" left in the output (e.g. "!Imax Enhanced Example"
	// appearing 5x for the imax-enhanced description).
	s = reImage.ReplaceAllString(s, "")
	// Convert markdown links to clickable anchors. Frontend's sanitizeHTML
	// already gates href to http/https only and force-sets rel="noopener
	// noreferrer" on any anchor with target, so the strict markdown-link
	// shape we emit here passes through cleanly. Jekyll attribute block
	// ($3) is intentionally discarded — uniform attribute output prevents
	// TRaSH's per-link attr overrides from breaking the sanitize allowlist.
	s = reMarkdownLn.ReplaceAllString(s, `<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>`)
	s = reTemplate.ReplaceAllString(s, "")
	s = reIncludeMd.ReplaceAllString(s, "")
	s = reSnippetIncl.ReplaceAllString(s, "")
	s = reAdmonition.ReplaceAllString(s, "")
	s = reAdmonExclaim.ReplaceAllString(s, "")
	// Strip markdown bold + inline-code markers. Backticks (`code`)
	// appear literally otherwise. Italic single-asterisks get the
	// reItalic convert-to-<em> treatment next so the emphasis the
	// author intended stays visible.
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	s = reItalic.ReplaceAllString(s, `<em>$1</em>`)
	// Convert markdown pipe tables + bullet lists to HTML.
	lines := strings.Split(s, "\n")
	var cleaned []string
	var tableRows [][]string
	var listItems []string
	flushTable := func() {
		if len(tableRows) == 0 {
			return
		}
		var buf strings.Builder
		buf.WriteString("<table class='desc-table'>")
		for i, row := range tableRows {
			tag := "td"
			if i == 0 {
				tag = "th"
			}
			buf.WriteString("<tr>")
			for _, cell := range row {
				buf.WriteString("<" + tag + ">" + escapeHTML(strings.TrimSpace(cell)) + "</" + tag + ">")
			}
			buf.WriteString("</tr>")
		}
		buf.WriteString("</table>")
		cleaned = append(cleaned, buf.String())
		tableRows = nil
	}
	// flushList wraps consecutive `- item` lines into a single <ul>.
	// Without this step bullets collapse into a single paragraph and
	// list-formatted descriptions like special-edition.md read as one
	// long blob. Frontend's sanitizeHTML allowlist already accepts
	// UL/LI so the markup passes through cleanly.
	flushList := func() {
		if len(listItems) == 0 {
			return
		}
		var buf strings.Builder
		buf.WriteString("<ul>")
		for _, it := range listItems {
			buf.WriteString("<li>" + it + "</li>")
		}
		buf.WriteString("</ul>")
		cleaned = append(cleaned, buf.String())
		listItems = nil
	}
	isListItem := func(line string) (string, bool) {
		if strings.HasPrefix(line, "- ") {
			return strings.TrimSpace(line[2:]), true
		}
		if strings.HasPrefix(line, "* ") {
			return strings.TrimSpace(line[2:]), true
		}
		if strings.HasPrefix(line, "+ ") {
			return strings.TrimSpace(line[2:]), true
		}
		return "", false
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			flushTable()
			flushList()
			continue
		}
		if strings.HasPrefix(line, "|") && strings.HasSuffix(line, "|") {
			flushList()
			// Skip separator rows (|---|---|)
			inner := strings.Trim(line, "|")
			if strings.Trim(strings.ReplaceAll(strings.ReplaceAll(inner, "-", ""), "|", ""), " :") == "" {
				continue
			}
			cells := strings.Split(inner, "|")
			tableRows = append(tableRows, cells)
			continue
		}
		if item, ok := isListItem(line); ok {
			flushTable()
			listItems = append(listItems, item)
			continue
		}
		flushTable()
		flushList()
		cleaned = append(cleaned, line)
	}
	flushTable()
	flushList()
	return strings.Join(cleaned, "\n")
}

// --- CF Picker (Profile Builder) ---

// CategorizedCF is a CF with all score contexts for the CF picker.
type CategorizedCF struct {
	TrashID         string         `json:"trashId"`
	Name            string         `json:"name"`
	TrashScores     map[string]int `json:"trashScores"`
	Description     string         `json:"description,omitempty"`
	IsCustom        bool           `json:"isCustom,omitempty"`
	Required        bool           `json:"required,omitempty"`  // from CF group: required=true means must-include
	CFDefault       *bool          `json:"cfDefault,omitempty"` // from CF group: per-CF default override
	IncludeInRename bool           `json:"includeInRename,omitempty"`
}

// CFPickerGroup is a CF group within a picker category, carrying group metadata + all score contexts.
type CFPickerGroup struct {
	Name             string   `json:"name"`
	ShortName        string   `json:"shortName"`
	GroupTrashID     string   `json:"groupTrashId"`
	TrashDescription string   `json:"trashDescription,omitempty"`
	DefaultEnabled   bool     `json:"defaultEnabled"`
	Exclusive        bool     `json:"exclusive"`
	IncludeProfiles  []string `json:"includeProfiles,omitempty"`
	// Group drives sort order across cf-group display sites — see CompareCFGroups.
	// Populated from the TRaSH cf-group JSON's `group` field (or user-authored CFGroup
	// for custom groups). Pointer + omitempty so absent stays absent over JSON.
	Group    *int            `json:"group,omitempty"`
	IsCustom bool            `json:"isCustom,omitempty"`
	// Dim is the release-title axis (unwanted, hdr, edition, ...) this group's
	// CFs belong to, or "" if not generatable. Lets the Scoring generator route
	// an added CF into the right axis picker. Derived from the group name.
	Dim string          `json:"dim,omitempty"`
	CFs []CategorizedCF `json:"cfs"`
}

// CFPickerCategory groups CF groups by category for the profile builder.
type CFPickerCategory struct {
	Category string          `json:"category"`
	Groups   []CFPickerGroup `json:"groups"`
}

// CFPickerData is the full response for the CF picker endpoint.
type CFPickerData struct {
	Categories []CFPickerCategory `json:"categories"`
	ScoreSets  []string           `json:"scoreSets"`
}

// AllCFsCategorized returns all TRaSH CFs organized by Category > Group > CF hierarchy.
// Uses the same grouping logic as ProfileCFCategories but includes ALL groups (not profile-filtered)
// and carries all score contexts per CF (for score set switching in the builder).
// Custom CFs (user-imported) are injected into their assigned categories.
func AllCFsCategorized(ad *AppData, customCFs []CustomCF) *CFPickerData {
	scoreSets := make(map[string]bool)
	groupedCFs := make(map[string]bool) // track CFs that are in at least one group

	// Collect score sets from all CFs
	for _, cf := range ad.CustomFormats {
		for ctx := range cf.TrashScores {
			scoreSets[ctx] = true
		}
	}

	// Build Category > Group structure from CF groups
	type catKey struct{ cat, groupID string }
	catGroupMap := make(map[string][]CFPickerGroup) // category → groups

	for _, group := range ad.CFGroups {
		category, shortName := ParseCategoryPrefix(group.Name)

		// Trust TRaSH's `default` flag. quality_profiles.include already
		// scopes which groups appear per profile, so the flag is authoritative
		// within that scope.
		defaultEnabled := group.Default == "true"

		// Detect exclusive groups
		exclusive := strings.Contains(strings.ToLower(group.TrashDescription), "only score or enable one") ||
			strings.Contains(strings.ToLower(group.TrashDescription), "only enable one")

		// Extract profile names from include list
		var includeProfiles []string
		for profName := range group.QualityProfiles.Include {
			includeProfiles = append(includeProfiles, profName)
		}
		sort.Strings(includeProfiles)

		pg := CFPickerGroup{
			Name:             group.Name,
			ShortName:        shortName,
			GroupTrashID:     group.TrashID,
			TrashDescription: group.TrashDescription,
			DefaultEnabled:   defaultEnabled,
			Exclusive:        exclusive,
			IncludeProfiles:  includeProfiles,
			Group:            group.Group,
			Dim:              string(titlegen.DimensionForGroup(group.Name)),
		}

		for _, cfEntry := range group.CustomFormats {
			cf, ok := ad.CustomFormats[cfEntry.TrashID]
			if !ok {
				continue
			}
			ccf := CategorizedCF{
				TrashID:     cfEntry.TrashID,
				Name:        cfEntry.Name,
				TrashScores: cf.TrashScores,
				Description: cf.Description,
				Required:    cfEntry.Required,
			}
			if cfEntry.Default != nil {
				ccf.CFDefault = cfEntry.Default
			}
			pg.CFs = append(pg.CFs, ccf)
			groupedCFs[cfEntry.TrashID] = true
		}

		if len(pg.CFs) == 0 {
			continue
		}

		catGroupMap[category] = append(catGroupMap[category], pg)
	}

	// Collect ungrouped CFs into synthetic "Other" groups per category
	ungrouped := make(map[string][]CategorizedCF) // category → CFs
	for trashID, cf := range ad.CustomFormats {
		if groupedCFs[trashID] {
			continue
		}
		cat := categorizeCFByName(cf.Name)
		ungrouped[cat] = append(ungrouped[cat], CategorizedCF{
			TrashID:     trashID,
			Name:        cf.Name,
			TrashScores: cf.TrashScores,
			Description: cf.Description,
		})
	}
	for cat, cfs := range ungrouped {
		sort.Slice(cfs, func(i, j int) bool { return cfs[i].Name < cfs[j].Name })
		catGroupMap[cat] = append(catGroupMap[cat], CFPickerGroup{
			Name:      "Other",
			ShortName: "Other",
			CFs:       cfs,
		})
	}

	// Inject custom CFs into a single top-level "Custom" category, with
	// user-chosen `ccf.Category` values surfaced as groups inside it.
	// Matches the Custom Formats browse-view's sidebar nesting (Custom
	// parent → user-cat children), so a custom CF the user named
	// "Audio" doesn't end up mixed into TRaSH's Audio-Channels group.
	// All user-managed CFs stay clearly separated from TRaSH-managed
	// ones regardless of the chosen category label.
	//
	// Sentinel-keyed (`__custom__`) so a hypothetical TRaSH category
	// literally named "Custom" can't collide with our user-customs
	// bucket. The display Category swaps back to the friendly "Custom"
	// label below after the per-cat resort decision is made.
	const customsKey = "__custom__"
	customByCat := make(map[string][]CategorizedCF)
	for _, ccf := range customCFs {
		cat := strings.TrimSpace(ccf.Category)
		if cat == "" {
			cat = "Custom"
		}
		customByCat[cat] = append(customByCat[cat], CategorizedCF{
			TrashID:         ccf.ID,
			Name:            ccf.Name,
			TrashScores:     ccf.TrashScores,
			Description:     ccf.Description,
			IncludeInRename: ccf.IncludeInRename,
			IsCustom:        true,
		})
	}
	// Stable per-group ordering: "Custom" group first (the implicit
	// default bucket new users see), then alphabetical for the rest.
	customCatNames := make([]string, 0, len(customByCat))
	for cat := range customByCat {
		customCatNames = append(customCatNames, cat)
	}
	sort.Slice(customCatNames, func(i, j int) bool {
		if customCatNames[i] == "Custom" {
			return true
		}
		if customCatNames[j] == "Custom" {
			return false
		}
		return customCatNames[i] < customCatNames[j]
	})
	var customGroups []CFPickerGroup
	for _, cat := range customCatNames {
		cfs := customByCat[cat]
		sort.Slice(cfs, func(i, j int) bool { return cfs[i].Name < cfs[j].Name })
		customGroups = append(customGroups, CFPickerGroup{
			Name:      cat,
			ShortName: cat,
			IsCustom:  true,
			CFs:       cfs,
		})
	}
	if len(customGroups) > 0 {
		catGroupMap[customsKey] = customGroups
	}

	// Build sorted categories
	var categories []CFPickerCategory
	// Per-category aggregate state for sort: min Group across the cat's groups,
	// and whether any group in the cat is custom (used to pin "Custom" last).
	catMinGroup := make(map[string]*int)
	catIsCustom := make(map[string]bool)
	for cat, groups := range catGroupMap {
		// Sort groups: defaultEnabled first, then by Group/IsCustom (TRaSH-style sort).
		// Skip the resort for our customs bucket — its groups were pre-
		// sorted above with "Custom" pinned first, then user-cats alpha.
		// The generic CompareCFGroups would re-sort alphabetically and
		// lose that pinning since every group here shares IsCustom=true.
		if cat != customsKey {
			sort.Slice(groups, func(i, j int) bool {
				if groups[i].DefaultEnabled != groups[j].DefaultEnabled {
					return groups[i].DefaultEnabled
				}
				return CompareCFGroups(groups[i].ShortName, groups[i].Group, groups[i].IsCustom,
					groups[j].ShortName, groups[j].Group, groups[j].IsCustom) < 0
			})
		}
		// Aggregate min Group + custom for the parent category sort
		for i := range groups {
			if groups[i].IsCustom {
				catIsCustom[cat] = true
			}
			if groups[i].Group != nil {
				if cur, ok := catMinGroup[cat]; !ok || *groups[i].Group < *cur {
					g := *groups[i].Group
					catMinGroup[cat] = &g
				}
			}
		}
		// Display label: swap the sentinel key back to the friendly
		// "Custom" label users see in the picker. The sentinel kept
		// our customs bucket from colliding with a TRaSH-published
		// category literally named "Custom". Mirror the swap into
		// catIsCustom / catMinGroup so the final per-category sort
		// still pins customs last via CompareCFGroups' IsCustom check.
		displayCat := cat
		if cat == customsKey {
			displayCat = "Custom"
			catIsCustom[displayCat] = catIsCustom[cat]
			if mg, ok := catMinGroup[cat]; ok {
				catMinGroup[displayCat] = mg
			}
		}
		categories = append(categories, CFPickerCategory{
			Category: displayCat,
			Groups:   groups,
		})
	}
	sort.Slice(categories, func(i, j int) bool {
		ai, bi := categories[i].Category, categories[j].Category
		return CompareCFGroups(ai, catMinGroup[ai], catIsCustom[ai], bi, catMinGroup[bi], catIsCustom[bi]) < 0
	})

	var sets []string
	for s := range scoreSets {
		sets = append(sets, s)
	}
	sort.Strings(sets)

	return &CFPickerData{Categories: categories, ScoreSets: sets}
}

// QualityPreset is a unique quality configuration extracted from TRaSH profiles.
type QualityPreset struct {
	ID      string        `json:"id"`      // trash_id of representative profile
	Name    string        `json:"name"`    // e.g. "Remux + WEB 2160p"
	Cutoff  string        `json:"cutoff"`  // e.g. "Remux-2160p"
	Items   []QualityItem `json:"items"`   // full quality item list
	Allowed []string      `json:"allowed"` // names of allowed qualities/groups (for display)
}

// QualityPresets extracts unique quality configurations from all TRaSH profiles.
// Profiles with identical quality items are deduplicated; the first match is used as representative.
func QualityPresets(ad *AppData) []QualityPreset {
	seen := make(map[string]bool)
	var presets []QualityPreset

	for _, p := range ad.Profiles {
		if len(p.Items) == 0 {
			continue
		}
		// Build signature from allowed items + cutoff
		var allowedNames []string
		for _, item := range p.Items {
			if item.Allowed {
				allowedNames = append(allowedNames, item.Name)
			}
		}
		key := p.Cutoff + "|" + strings.Join(allowedNames, ",")
		if seen[key] {
			continue
		}
		seen[key] = true

		presets = append(presets, QualityPreset{
			ID:      p.TrashID,
			Name:    p.Name,
			Cutoff:  p.Cutoff,
			Items:   p.Items,
			Allowed: allowedNames,
		})
	}

	sort.Slice(presets, func(i, j int) bool {
		return presets[i].Name < presets[j].Name
	})
	return presets
}

// extractFormatItemsOrder reads a TRaSH profile JSON and returns formatItems keys in original order.
// Uses json.Decoder token-by-token parsing to preserve insertion order.
func extractFormatItemsOrder(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	// Find "formatItems" key
	depth := 0
	found := false
	for {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch v := t.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if depth == 1 && v == "formatItems" {
				found = true
			}
		}
		if found {
			break
		}
	}
	if !found {
		return nil, nil
	}
	// Read the opening { of formatItems object
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return nil, nil
	}
	// Read keys in order
	var order []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			break
		}
		if key, ok := t.(string); ok {
			order = append(order, key)
			// Skip the value — assumes scalar (string). TRaSH formatItems are always {"name": "trash_id"}.
			dec.Token() //nolint: errcheck
		}
	}
	return order, nil
}

// parseJSON reads a JSON file and unmarshals into T.
func parseJSON[T any](path string) (*T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// GetAppData returns AppData from a stable snapshot (safe for use after call returns).
func (ts *TrashStore) GetAppData(app string) *AppData {
	snap := ts.Snapshot()
	return SnapshotAppData(snap, app)
}

// SnapshotAppData extracts a deep copy of AppData from an existing snapshot (no lock needed).
// Deep-copies maps and slices so callers cannot mutate the snapshot.
func SnapshotAppData(snap *TrashData, app string) *AppData {
	var src *AppData
	switch app {
	case "radarr":
		src = &snap.Radarr
	case "sonarr":
		src = &snap.Sonarr
	default:
		return nil
	}
	cp := *src
	if src.CustomFormats != nil {
		cp.CustomFormats = make(map[string]*TrashCF, len(src.CustomFormats))
		for k, v := range src.CustomFormats {
			cp.CustomFormats[k] = v
		}
	}
	if src.CFGroups != nil {
		cp.CFGroups = make([]*TrashCFGroup, len(src.CFGroups))
		copy(cp.CFGroups, src.CFGroups)
	}
	if src.Profiles != nil {
		cp.Profiles = make([]*TrashQualityProfile, len(src.Profiles))
		copy(cp.Profiles, src.Profiles)
	}
	if src.ProfileGroups != nil {
		cp.ProfileGroups = make([]*ProfileGroup, len(src.ProfileGroups))
		copy(cp.ProfileGroups, src.ProfileGroups)
	}
	if src.QualitySizes != nil {
		cp.QualitySizes = make([]*TrashQualitySize, len(src.QualitySizes))
		copy(cp.QualitySizes, src.QualitySizes)
	}
	if src.Naming != nil {
		n := *src.Naming
		cp.Naming = &n
	}
	return &cp
}

// ResolvedCF is a single CF with resolved score.
type ResolvedCF struct {
	TrashID         string `json:"trashId"`
	Name            string `json:"name"`
	Score           int    `json:"score"`
	HasScore        bool   `json:"hasScore"`
	Description     string `json:"description,omitempty"`
	IncludeInRename bool   `json:"includeInRename,omitempty"` // Arr's includeCustomFormatWhenRenaming — surfaced as the "rename" indicator in the profile editor
	JSONSlug        string `json:"jsonSlug,omitempty"`         // disk filename stem, so the profile editor builds the correct TRaSH-Guides JSON link (handles / and language prefixes that name-derivation can't)
}

// ResolvedCFCategory groups resolved CFs by category.
type ResolvedCFCategory struct {
	Category string       `json:"category"`
	CFs      []ResolvedCF `json:"cfs"`
}

// ProfileCFGroupEntry is a CF within a group, with resolved score and default flag.
type ProfileCFGroupEntry struct {
	TrashID         string `json:"trashId"`
	Name            string `json:"name"`
	Score           int    `json:"score"`
	HasScore        bool   `json:"hasScore"`
	Required        bool   `json:"required"`
	Default         bool   `json:"default"`
	Description     string `json:"description,omitempty"`
	IncludeInRename bool   `json:"includeInRename,omitempty"` // Arr's includeCustomFormatWhenRenaming — surfaced as the "rename" indicator in the profile editor
	JSONSlug        string `json:"jsonSlug,omitempty"`         // disk filename stem, so the profile editor's group CFs build the correct TRaSH-Guides JSON link
}

// ProfileCFGroup is a CF group linked to a profile via quality_profiles.include.
type ProfileCFGroup struct {
	Name             string `json:"name"`
	TrashDescription string `json:"trashDescription"`
	Required         bool   `json:"required"` // true if all CFs in group have required=true
	// Group drives sort order — see CompareCFGroups. Populated from the
	// source cf-group JSON's `group` field (or absent if the source has none).
	Group *int                  `json:"group,omitempty"`
	CFs   []ProfileCFGroupEntry `json:"cfs"`
}

// ProfileCFGroups returns CF groups that are linked to a profile via quality_profiles.include,
// split into required and optional groups, with resolved scores.
func ProfileCFGroups(ad *AppData, profileTrashID string) (required []ProfileCFGroup, optional []ProfileCFGroup) {
	if ad == nil {
		return nil, nil
	}

	var profile *TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == profileTrashID {
			profile = p
			break
		}
	}
	if profile == nil {
		return nil, nil
	}

	scoreCtx := profile.TrashScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Build set of CFs already in profile's formatItems (core CFs)
	coreCFs := make(map[string]bool)
	for _, cfTrashID := range profile.FormatItems {
		coreCFs[cfTrashID] = true
	}

	for _, group := range ad.CFGroups {
		// Check if this group's quality_profiles.include references our profile
		found := false
		for _, profTrashID := range group.QualityProfiles.Include {
			if profTrashID == profileTrashID {
				found = true
				break
			}
		}
		if !found {
			continue
		}

		pg := ProfileCFGroup{
			Name:             group.Name,
			TrashDescription: group.TrashDescription,
			Group:            group.Group,
		}

		// Determine required/optional from ALL CFs in the group (not just filtered)
		allRequired := true
		for _, cfEntry := range group.CustomFormats {
			if !cfEntry.Required {
				allRequired = false
				break
			}
		}

		for _, cfEntry := range group.CustomFormats {
			// Skip CFs that are already in core formatItems
			if coreCFs[cfEntry.TrashID] {
				continue
			}

			entry := ProfileCFGroupEntry{
				TrashID:  cfEntry.TrashID,
				Name:     cfEntry.Name,
				Required: cfEntry.Required,
			}
			if cfEntry.Default != nil && *cfEntry.Default {
				entry.Default = true
			}

			// Resolve score + description
			if cf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
				if s, ok := cf.TrashScores[scoreCtx]; ok {
					entry.Score = s
					entry.HasScore = true
				} else if s, ok := cf.TrashScores["default"]; ok {
					entry.Score = s
					entry.HasScore = true
				}
				entry.Description = cf.Description
				entry.JSONSlug = cf.JSONSlug
			}

			pg.CFs = append(pg.CFs, entry)
		}

		if len(pg.CFs) == 0 {
			continue
		}

		pg.Required = allRequired
		if allRequired {
			required = append(required, pg)
		} else {
			optional = append(optional, pg)
		}
	}

	return required, optional
}

// --- Category-based CF Group Classification ---

// CategoryCFGroup is a CF group with its category parsed from the name prefix.
type CategoryCFGroup struct {
	Name             string `json:"name"`      // "[Audio] Audio Formats"
	ShortName        string `json:"shortName"` // "Audio Formats"
	Category         string `json:"category"`  // "Audio"
	TrashID          string `json:"trashId"`   // matches CFGroup.TrashID — used by frontend to look up rule.priorAvailableGroups for new-vs-existing classification
	TrashDescription string `json:"trashDescription"`
	DefaultEnabled   bool   `json:"defaultEnabled"` // group.Default == "true"
	Exclusive        bool   `json:"exclusive"`      // only one CF can be active (Golden Rule)
	// Group drives sort order — see CompareCFGroups. Populated from the source
	// cf-group JSON's `group` field. Absent (nil) on cf-groups that don't carry
	// the field (TRaSH groups pre-rollout, user-authored groups left empty).
	Group    *int                  `json:"group,omitempty"`
	IsCustom bool                  `json:"isCustom,omitempty"`
	CFs      []ProfileCFGroupEntry `json:"cfs"`
}

// CFCategory groups CategoryCFGroups under a shared category name.
type CFCategory struct {
	Category string            `json:"category"`
	Groups   []CategoryCFGroup `json:"groups"`
}

// parseCategoryPrefix extracts "[Category] Short Name" from a group name.
// Returns (category, shortName). If no prefix found, returns ("Other", fullName).
func ParseCategoryPrefix(name string) (string, string) {
	if !strings.HasPrefix(name, "[") {
		return "Other", name
	}
	idx := strings.Index(name, "]")
	if idx < 0 {
		return "Other", name
	}
	category := strings.TrimSpace(name[1:idx])
	shortName := strings.TrimSpace(name[idx+1:])
	if category == "" {
		return "Other", name
	}
	if shortName == "" {
		shortName = category
	}

	// Category = bracket prefix verbatim. TRaSH's cf-group JSON files own
	// the naming and categorization; clonarr should NOT second-guess via
	// hardcoded remapping. Earlier remaps (`Required → Golden Rule`,
	// `SQP → Miscellaneous`, `Optional → Golden Rule when shortName starts
	// with "Golden Rule"`) were removed: they pre-empted TRaSH's own
	// classification choices and broke when TRaSH started using prefixes
	// for new purposes (`[Required] Repack/Proper`, `[Required] Anime
	// Versions` are not Golden Rule groups). Sort order is driven by the
	// cf-group's `group` integer field with alpha fallback (see
	// CompareCFGroups). Visual styling per category comes from
	// CFCategories — categories not in the list fall to "Other" gray.
	// Exclusive ("pick one") behavior is detected from trash_description,
	// not category name (see ProfileDetailData line ~2113).

	return category, shortName
}

// getCategoryOrder returns the display order for a CF category.
// CategoryTier returns the sort tier for a CF category. Mirrors the
// frontend _categoryTier helper. Used by CompareCFCategories.
//
//	0 — regular TRaSH categories (alphabetical within tier)
//	1 — SQP-prefix categories ([SQP], [SQP-1], [SQP-4 (MA Hybrid) Optional]...)
//	2 — "Other" / unrecognised
//	3 — Custom (user-authored CFs/groups, pinned at the bottom so user-data
//	    stays visually separated from TRaSH-derived data)
func CategoryTier(cat string) int {
	if cat == "" {
		return 2
	}
	if cat == "Custom" {
		return 3
	}
	if cat == "Other" {
		return 2
	}
	upper := strings.ToUpper(cat)
	if strings.HasPrefix(upper, "SQP") {
		return 1
	}
	return 0
}

// CompareCFCategories returns -1/0/+1 for sort.Slice and similar uses.
// Tier-first, then alphabetical on category name.
func CompareCFCategories(a, b string) int {
	ta, tb := CategoryTier(a), CategoryTier(b)
	if ta != tb {
		if ta < tb {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// CompareCFGroups returns -1/0/+1 for sorting cf-groups by their TRaSH-style
// `group` integer field. Tier ordering, applied in this order:
//
//  1. Tier 3 (Custom): user-authored cf-groups always sort last so user data
//     stays visually separated from TRaSH-derived data.
//  2. Tier 1 (has explicit Group): sorts by the integer (lower = earlier),
//     alphabetical tiebreak on name when integers match.
//  3. Tier 2 (no Group): falls into the "Other" middle band, alphabetical.
//
// Mirrors the convention TRaSH uses on profile JSONs (1-9 English public,
// 11-19 German, 21-29 French, 81-89 Anime, 91-99 SQP). Pointer args make
// "absent" distinguishable from "explicitly 0".
func CompareCFGroups(aName string, aGroup *int, aCustom bool, bName string, bGroup *int, bCustom bool) int {
	// Tier 3: Custom always last.
	if aCustom != bCustom {
		if aCustom {
			return 1
		}
		return -1
	}

	// Tier 1 (intermediate): SQP-prefix groups sort after regular Tier 0
	// but before Custom. Detection accepts both full names with brackets
	// (`[SQP] X`, used by ProfileDetailData line 2330) and bare strings
	// starting with SQP. Within-category sort sites pass ShortName which
	// never starts with SQP, so the tier check is a no-op there and the
	// sort falls through to alpha — same outcome since all groups in that
	// case share the same category.
	aUpper := strings.ToUpper(aName)
	bUpper := strings.ToUpper(bName)
	aSQP := strings.HasPrefix(aUpper, "[SQP") || strings.HasPrefix(aUpper, "SQP")
	bSQP := strings.HasPrefix(bUpper, "[SQP") || strings.HasPrefix(bUpper, "SQP")
	if aSQP != bSQP {
		if aSQP {
			return 1
		}
		return -1
	}

	// Tier 1 vs Tier 2: explicit Group pins above no-Group.
	aHas, bHas := aGroup != nil, bGroup != nil
	if aHas && bHas {
		if *aGroup != *bGroup {
			if *aGroup < *bGroup {
				return -1
			}
			return 1
		}
		// Same Group integer → alphabetical tiebreak.
	}
	if aHas && !bHas {
		return -1
	}
	if !aHas && bHas {
		return 1
	}

	// Both Tier 1 with same Group, OR both Tier 2 → alphabetical.
	if aName < bName {
		return -1
	}
	if aName > bName {
		return 1
	}
	return 0
}

// Deprecated: GetCategoryOrder is kept as a thin shim during the v2.2.4
// sort-consolidation cleanup. New call sites should use CompareCFCategories
// directly. Removed once all internal callers migrate.
func GetCategoryOrder(cat string) int {
	switch cat {
	case "Golden Rule":
		return 0
	case "Audio":
		return 1
	case "HDR Formats":
		return 2
	case "HQ Release Groups":
		return 3
	case "Resolution":
		return 4
	case "Streaming Services":
		return 5
	case "Miscellaneous":
		return 6
	case "Optional":
		return 7
	case "Release Groups":
		return 8
	case "Unwanted":
		return 9
	case "Movie Versions":
		return 10
	case "Anime":
		return 11
	case "French Audio Version":
		return 12
	case "French HQ Source Groups":
		return 13
	case "German Source Groups":
		return 14
	case "German Miscellaneous":
		return 15
	case "Language Profiles":
		return 16
	case "SQP":
		return 17
	case "Custom":
		return 18
	default:
		return 99
	}
}

// ProfileCFCategories returns CF groups linked to a profile, organized by category.
// Uses the [Prefix] in group names to classify. Does not modify ProfileCFGroups().
func ProfileCFCategories(ad *AppData, profileTrashID string) []CFCategory {
	if ad == nil {
		return nil
	}

	var profile *TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == profileTrashID {
			profile = p
			break
		}
	}
	if profile == nil {
		return nil
	}

	scoreCtx := profile.TrashScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Build set of CFs already in profile's formatItems (core CFs)
	coreCFs := make(map[string]bool)
	for _, cfTrashID := range profile.FormatItems {
		coreCFs[cfTrashID] = true
	}

	// Build category → groups map
	catMap := make(map[string][]CategoryCFGroup)

	for _, group := range ad.CFGroups {
		// Check if this group's quality_profiles.include references our profile
		found := false
		for _, profTrashID := range group.QualityProfiles.Include {
			if profTrashID == profileTrashID {
				found = true
				break
			}
		}
		if !found {
			continue
		}

		category, shortName := ParseCategoryPrefix(group.Name)

		// Trust TRaSH's `default` flag. quality_profiles.include already
		// scopes which groups appear per profile.
		defaultEnabled := group.Default == "true"

		// Detect exclusive groups (Golden Rule: "only score or enable one")
		exclusive := strings.Contains(strings.ToLower(group.TrashDescription), "only score or enable one") ||
			strings.Contains(strings.ToLower(group.TrashDescription), "only enable one")

		cg := CategoryCFGroup{
			TrashID:          group.TrashID,
			Name:             group.Name,
			ShortName:        shortName,
			Category:         category,
			TrashDescription: group.TrashDescription,
			DefaultEnabled:   defaultEnabled,
			Exclusive:        exclusive,
			Group:            group.Group,
		}

		for _, cfEntry := range group.CustomFormats {
			// Skip CFs that are already in core formatItems
			if coreCFs[cfEntry.TrashID] {
				continue
			}

			entry := ProfileCFGroupEntry{
				TrashID:  cfEntry.TrashID,
				Name:     cfEntry.Name,
				Required: cfEntry.Required,
			}
			if cfEntry.Default != nil && *cfEntry.Default {
				entry.Default = true
			}

			// Resolve score + description
			if cf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
				if s, ok := cf.TrashScores[scoreCtx]; ok {
					entry.Score = s
					entry.HasScore = true
				} else if s, ok := cf.TrashScores["default"]; ok {
					entry.Score = s
					entry.HasScore = true
				}
				entry.Description = cf.Description
				entry.IncludeInRename = cf.IncludeInRename
				entry.JSONSlug = cf.JSONSlug
			}

			cg.CFs = append(cg.CFs, entry)
		}

		if len(cg.CFs) == 0 {
			continue
		}

		catMap[category] = append(catMap[category], cg)
	}

	// Build sorted result. Aggregate per-category min Group + IsCustom for the
	// parent sort (categories sort by their lowest Group integer, falling
	// through to alphabetical when no group in the category carries a Group).
	var categories []CFCategory
	catMinGroup := make(map[string]*int)
	catIsCustom := make(map[string]bool)
	for cat, groups := range catMap {
		sort.Slice(groups, func(i, j int) bool {
			if groups[i].DefaultEnabled != groups[j].DefaultEnabled {
				return groups[i].DefaultEnabled
			}
			return CompareCFGroups(groups[i].ShortName, groups[i].Group, groups[i].IsCustom,
				groups[j].ShortName, groups[j].Group, groups[j].IsCustom) < 0
		})
		for i := range groups {
			if groups[i].IsCustom {
				catIsCustom[cat] = true
			}
			if groups[i].Group != nil {
				if cur, ok := catMinGroup[cat]; !ok || *groups[i].Group < *cur {
					g := *groups[i].Group
					catMinGroup[cat] = &g
				}
			}
		}
		categories = append(categories, CFCategory{
			Category: cat,
			Groups:   groups,
		})
	}

	sort.Slice(categories, func(i, j int) bool {
		ai, bi := categories[i].Category, categories[j].Category
		return CompareCFGroups(ai, catMinGroup[ai], catIsCustom[ai], bi, catMinGroup[bi], catIsCustom[bi]) < 0
	})

	return categories
}

// ProfileDetailResult holds all data needed for the sync/detail view.
type ProfileDetailResult struct {
	// FormatItemNames are CFs in formatItems that do NOT belong to any TRaSH CF group.
	// Displayed as compact multi-column "Profile" section (just names, no toggles).
	FormatItemNames []ResolvedCF `json:"formatItemNames"`
	// Groups are all TRaSH CF groups linked to this profile, as a flat list.
	// Includes both required and optional groups — NOT filtered by formatItems.
	Groups []CategoryCFGroup `json:"groups"`
}

// ProfileDetailData builds the sync/detail view data using TRaSH CF groups.
// formatItems CFs that also appear in a group are shown in the group (not in Profile section).
// formatItems CFs that don't belong to any group are returned in FormatItemNames.
func ProfileDetailData(ad *AppData, profileTrashID string) *ProfileDetailResult {
	if ad == nil {
		return nil
	}

	var profile *TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == profileTrashID {
			profile = p
			break
		}
	}
	if profile == nil {
		return nil
	}

	scoreCtx := profile.TrashScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Build set of formatItems CFs
	formatItemSet := make(map[string]bool)
	for _, cfTrashID := range profile.FormatItems {
		formatItemSet[cfTrashID] = true
	}

	// Track which formatItems CFs appear in at least one group
	formatItemInGroup := make(map[string]bool)

	// Build flat list of TRaSH groups (do NOT skip formatItems CFs)
	groups := make([]CategoryCFGroup, 0)
	for _, group := range ad.CFGroups {
		// Check if this group's quality_profiles.include references our profile
		found := false
		for _, profTrashID := range group.QualityProfiles.Include {
			if profTrashID == profileTrashID {
				found = true
				break
			}
		}
		if !found {
			continue
		}

		category, shortName := ParseCategoryPrefix(group.Name)

		// Trust TRaSH's `default` flag. quality_profiles.include already
		// scopes which groups appear per profile.
		defaultEnabled := group.Default == "true"

		exclusive := strings.Contains(strings.ToLower(group.TrashDescription), "only score or enable one") ||
			strings.Contains(strings.ToLower(group.TrashDescription), "only enable one")

		cg := CategoryCFGroup{
			TrashID:          group.TrashID,
			Name:             group.Name,
			ShortName:        shortName,
			Category:         category,
			TrashDescription: group.TrashDescription,
			DefaultEnabled:   defaultEnabled,
			Exclusive:        exclusive,
			Group:            group.Group,
		}

		for _, cfEntry := range group.CustomFormats {
			// A formatItems CF is always part of the profile. In a group that
			// is off by default it would show as off while sync still writes
			// it, so leave it out of such a group and let it fall through to
			// the "Profile" section below.
			if formatItemSet[cfEntry.TrashID] && !defaultEnabled {
				continue
			}
			entry := ProfileCFGroupEntry{
				TrashID:  cfEntry.TrashID,
				Name:     cfEntry.Name,
				Required: cfEntry.Required,
			}
			if cfEntry.Default != nil && *cfEntry.Default {
				entry.Default = true
			}

			if cf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
				if s, ok := cf.TrashScores[scoreCtx]; ok {
					entry.Score = s
					entry.HasScore = true
				} else if s, ok := cf.TrashScores["default"]; ok {
					entry.Score = s
					entry.HasScore = true
				}
				entry.Description = cf.Description
				entry.IncludeInRename = cf.IncludeInRename
				entry.JSONSlug = cf.JSONSlug
			}

			cg.CFs = append(cg.CFs, entry)

			// Track that this formatItem CF is covered by a group
			if formatItemSet[cfEntry.TrashID] {
				formatItemInGroup[cfEntry.TrashID] = true
			}
		}

		if len(cg.CFs) == 0 {
			continue
		}

		groups = append(groups, cg)
	}

	// Sort groups using the cf-group `group` integer (TRaSH-Guides convention).
	// defaultEnabled-first sub-sort dropped as part of the v2.2.4 unification —
	// alphabetical-only matches the rest of the UI and defaultEnabled groups
	// stay visually distinct via the green pill.
	sort.Slice(groups, func(i, j int) bool {
		return CompareCFGroups(groups[i].Name, groups[i].Group, groups[i].IsCustom,
			groups[j].Name, groups[j].Group, groups[j].IsCustom) < 0
	})

	// formatItems CFs NOT in any group → "Profile" section
	formatItemNames := make([]ResolvedCF, 0)
	for cfName, cfTrashID := range profile.FormatItems {
		if formatItemInGroup[cfTrashID] {
			continue
		}
		rc := ResolvedCF{
			TrashID: cfTrashID,
			Name:    cfName,
		}
		if cf, ok := ad.CustomFormats[cfTrashID]; ok {
			rc.Name = cf.Name
			// Description from includes/cf-descriptions/*.md so the
			// profile editor's Required-CFs hover-tooltip has the same
			// info as Group CFs (which populate Description on line
			// 2059). Without this, Required CFs had blank tooltips.
			rc.Description = cf.Description
			rc.IncludeInRename = cf.IncludeInRename
			rc.JSONSlug = cf.JSONSlug
			if s, ok := cf.TrashScores[scoreCtx]; ok {
				rc.Score = s
				rc.HasScore = true
			} else if s, ok := cf.TrashScores["default"]; ok {
				rc.Score = s
				rc.HasScore = true
			}
		}
		formatItemNames = append(formatItemNames, rc)
	}
	// Sort by score descending, then name
	sort.Slice(formatItemNames, func(i, j int) bool {
		if formatItemNames[i].Score != formatItemNames[j].Score {
			return formatItemNames[i].Score > formatItemNames[j].Score
		}
		return formatItemNames[i].Name < formatItemNames[j].Name
	})

	return &ProfileDetailResult{
		FormatItemNames: formatItemNames,
		Groups:          groups,
	}
}

// ImportedProfileDetailData builds the same ProfileDetailResult as ProfileDetailData,
// but for imported profiles that don't have a trashProfileId. Instead of using
// QualityProfiles.Include to filter groups, it includes any group that has at least
// one CF present in the imported profile's FormatItems.
func ImportedProfileDetailData(ad *AppData, imported *ImportedProfile) *ProfileDetailResult {
	if ad == nil || imported == nil {
		return nil
	}

	formatItems := imported.FormatItems
	if formatItems == nil {
		formatItems = make(map[string]int)
	}

	scoreCtx := imported.ScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Build set of imported CF trash_ids for fast lookup
	importedSet := make(map[string]bool, len(formatItems))
	for tid := range formatItems {
		importedSet[tid] = true
	}

	// If profile has a goldenRuleVariant, find the matching TRaSH profile
	// and use QualityProfiles.Include to filter groups (same as TRaSH Sync).
	var includeProfileID string
	if imported.TrashProfileID != "" {
		includeProfileID = imported.TrashProfileID
	} else if imported.VariantGoldenRule != "" {
		// Match based on golden rule variant + qualities
		for _, tp := range ad.Profiles {
			nameL := strings.ToLower(tp.Name)
			variant := strings.ToLower(imported.VariantGoldenRule)
			if variant == "uhd" && (strings.Contains(nameL, "uhd") || strings.Contains(nameL, "2160p")) &&
				!strings.Contains(nameL, "anime") && !strings.Contains(nameL, "french") && !strings.Contains(nameL, "german") {
				includeProfileID = tp.TrashID
				break
			}
			if variant == "hd" && !strings.Contains(nameL, "uhd") && !strings.Contains(nameL, "2160p") &&
				!strings.Contains(nameL, "anime") && !strings.Contains(nameL, "french") && !strings.Contains(nameL, "german") {
				includeProfileID = tp.TrashID
				break
			}
		}
	}

	// Track which CFs appear in at least one group
	cfInGroup := make(map[string]bool)

	groups := make([]CategoryCFGroup, 0)
	for _, group := range ad.CFGroups {
		// Filter groups: if we have a profile match, use QualityProfiles.Include
		if includeProfileID != "" {
			found := false
			for _, profTrashID := range group.QualityProfiles.Include {
				if profTrashID == includeProfileID {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		} else {
			// No profile match — include group if ANY of its CFs exist in the imported profile
			hasMatch := false
			for _, cfEntry := range group.CustomFormats {
				if importedSet[cfEntry.TrashID] {
					hasMatch = true
					break
				}
			}
			if !hasMatch {
				continue
			}
		}

		category, shortName := ParseCategoryPrefix(group.Name)

		exclusive := strings.Contains(strings.ToLower(group.TrashDescription), "only score or enable one") ||
			strings.Contains(strings.ToLower(group.TrashDescription), "only enable one")

		cg := CategoryCFGroup{
			TrashID:          group.TrashID,
			Name:             group.Name,
			ShortName:        shortName,
			Category:         category,
			TrashDescription: group.TrashDescription,
			Exclusive:        exclusive,
			Group:            group.Group,
		}

		// An imported profile syncs exactly its own formats (FormatItems),
		// plus what the user adds, minus what the user switches off; the
		// guide's group flags play no part. So a format is "on" here when the
		// profile has it, never required, and a group is on when it holds at
		// least one of the profile's formats. Taking the guide's required and
		// default flags instead showed formats of the profile as off and made
		// the editor send the guide's group formats along.
		for _, cfEntry := range group.CustomFormats {
			inProfile := importedSet[cfEntry.TrashID]
			entry := ProfileCFGroupEntry{
				TrashID: cfEntry.TrashID,
				Name:    cfEntry.Name,
				Default: inProfile,
			}
			if inProfile {
				cg.DefaultEnabled = true
			}

			// Score: use imported profile's score if CF is in profile, else TRaSH default
			if score, ok := formatItems[cfEntry.TrashID]; ok {
				entry.Score = score
				entry.HasScore = true
			} else if cf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
				if s, ok := cf.TrashScores[scoreCtx]; ok {
					entry.Score = s
					entry.HasScore = true
				} else if s, ok := cf.TrashScores["default"]; ok {
					entry.Score = s
					entry.HasScore = true
				}
			}

			if cf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
				entry.Description = cf.Description
				entry.JSONSlug = cf.JSONSlug
			}

			cg.CFs = append(cg.CFs, entry)
			cfInGroup[cfEntry.TrashID] = true
		}

		if len(cg.CFs) == 0 {
			continue
		}

		groups = append(groups, cg)
	}

	// Sort groups using the cf-group `group` integer (TRaSH-Guides convention).
	// Same logic as ProfileDetailData above.
	sort.Slice(groups, func(i, j int) bool {
		return CompareCFGroups(groups[i].Name, groups[i].Group, groups[i].IsCustom,
			groups[j].Name, groups[j].Group, groups[j].IsCustom) < 0
	})

	// CFs in imported profile but NOT in any group → formatItemNames
	formatItemNames := make([]ResolvedCF, 0)
	for tid, score := range formatItems {
		if cfInGroup[tid] {
			continue
		}
		name := tid
		if len(tid) > 8 {
			name = tid[:8] + "..."
		}
		if imported.FormatComments != nil {
			if n, ok := imported.FormatComments[tid]; ok && n != "" {
				name = n
			}
		}
		description := ""
		jsonSlug := ""
		if cf, ok := ad.CustomFormats[tid]; ok {
			name = cf.Name
			description = cf.Description
			jsonSlug = cf.JSONSlug
		}
		formatItemNames = append(formatItemNames, ResolvedCF{
			TrashID:     tid,
			Name:        name,
			Description: description,
			Score:       score,
			HasScore:    true,
			JSONSlug:    jsonSlug,
		})
	}
	sort.Slice(formatItemNames, func(i, j int) bool {
		if formatItemNames[i].Score != formatItemNames[j].Score {
			return formatItemNames[i].Score > formatItemNames[j].Score
		}
		return formatItemNames[i].Name < formatItemNames[j].Name
	})

	return &ProfileDetailResult{
		FormatItemNames: formatItemNames,
		Groups:          groups,
	}
}

func ResolveProfileCFs(ad *AppData, profileTrashID string) ([]ResolvedCF, string) {
	if ad == nil {
		return nil, ""
	}

	// Find the profile
	var profile *TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == profileTrashID {
			profile = p
			break
		}
	}
	if profile == nil {
		return nil, ""
	}

	scoreCtx := profile.TrashScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	var resolved []ResolvedCF
	for cfName, cfTrashID := range profile.FormatItems {
		cf, ok := ad.CustomFormats[cfTrashID]
		if !ok {
			resolved = append(resolved, ResolvedCF{
				TrashID: cfTrashID,
				Name:    cfName,
			})
			continue
		}

		rc := ResolvedCF{
			TrashID:     cfTrashID,
			Name:        cf.Name,
			Description: cf.Description,
			JSONSlug:    cf.JSONSlug,
		}
		if score, ok := cf.TrashScores[scoreCtx]; ok {
			rc.Score = score
			rc.HasScore = true
		} else if score, ok := cf.TrashScores["default"]; ok {
			rc.Score = score
			rc.HasScore = true
		}
		resolved = append(resolved, rc)
	}

	return resolved, scoreCtx
}

// categorizeCFByName returns a category for a CF based on its name,
// matching TRaSH's collection-of-custom-formats page structure.
func categorizeCFByName(name string) string {
	n := strings.ToLower(name)

	// French HQ Source Groups (before generic HQ Release Groups — "fr remux tier" starts with "fr")
	if strings.HasPrefix(n, "fr ") {
		return "French HQ Source Groups"
	}

	// German Source Groups & German Miscellaneous (before generic checks)
	if n == "german" || strings.HasPrefix(n, "german ") || strings.HasPrefix(n, "not german") {
		for _, m := range []string{"german lq", "german lq (release title)", "german microsized",
			"german 1080p booster", "german 2160p booster"} {
			if n == m {
				return "German Miscellaneous"
			}
		}
		return "German Source Groups"
	}

	// HQ Release Groups
	for _, prefix := range []string{"remux tier", "uhd bluray tier", "hd bluray tier", "web tier"} {
		if strings.HasPrefix(n, prefix) {
			return "HQ Release Groups"
		}
	}

	// Anime (includes v0-v4, 10bit, uncensored, dubs only — per TRaSH structure)
	if strings.HasPrefix(n, "anime ") {
		return "Anime"
	}
	for _, a := range []string{"v0", "v1", "v2", "v3", "v4", "10bit", "uncensored", "dubs only", "anime dual audio"} {
		if n == a {
			return "Anime"
		}
	}

	// French Audio Version
	for _, f := range []string{"vff", "vof", "vfi", "vf2", "vfq", "voq", "vq", "vfb", "vostfr", "fansub", "fastsub"} {
		if n == f {
			return "French Audio Version"
		}
	}

	// Language Profiles
	if strings.HasPrefix(n, "language:") || n == "wrong language" {
		return "Language Profiles"
	}

	// Streaming Services — individual services not in CF groups
	for _, s := range []string{"vrv", "abema", "adn", "b-global", "bilibili", "cr", "funi", "hidive", "wkn"} {
		if n == s {
			return "Streaming Services"
		}
	}

	// Series/Movie Versions
	for _, v := range []string{"hybrid", "remaster"} {
		if n == v {
			return "Movie Versions"
		}
	}

	// Unwanted
	for _, u := range []string{"br-disk", "br-disk (btn)", "lq", "lq (release title)", "3d", "upscaled", "extras",
		"generated dynamic hdr", "sing-along versions", "av1", "x265 (hd)"} {
		if n == u {
			return "Unwanted"
		}
	}

	// Audio (formats + channels)
	for _, a := range []string{"1.0 mono", "2.0 stereo", "3.0 sound", "4.0 sound",
		"5.1 surround", "6.1 surround", "7.1 surround", "mp3", "opus"} {
		if n == a {
			return "Audio"
		}
	}

	// Miscellaneous
	for _, m := range []string{"repack/proper", "repack2", "repack3", "x264", "x265", "x266",
		"x265 (no hdr/dv)", "no-rlsgroup", "obfuscated", "retags", "scene", "bad dual groups",
		"black and white editions", "freeleech", "internal", "hfr", "multi",
		"vc-1", "vp9", "mpeg2", "line/mic dubbed", "with ad", "with.ad", "dutch groups", "webdl boost",
		"uhd streaming boost", "hd streaming boost",
		"single episode", "multi-episode", "web scene", "season pack"} {
		if n == m {
			return "Miscellaneous"
		}
	}

	// Resolution
	for _, r := range []string{"720p", "1080p", "2160p"} {
		if n == r {
			return "Resolution"
		}
	}

	return "Other"
}

// --- TRaSH commit attribution for Sync History ---
//
// TrashCommitRef points back at the TRaSH-Guides commit (or PR, when the
// commit subject ends with "(#NNN)") that touched a CF's JSON file between
// two sync points. Persisted on SyncChanges so the History UI can render
// a clickable link next to each "Updated: <name>" entry, answering the
// tester's question "where did this change come from?" without sending
// them to git themselves.

// TrashCommitRef is a single TRaSH-Guides upstream commit attributable to
// a CF change. URL points at the PR when known, otherwise at the commit.
type TrashCommitRef struct {
	Hash    string `json:"hash"`              // short SHA (typically 7 chars)
	PR      int    `json:"pr,omitempty"`      // PR number extracted from "(#NNN)" subject suffix, 0 if absent
	Subject string `json:"subject"`           // first line of the commit message
	URL     string `json:"url"`               // GitHub PR or commit URL
}

// trashPRSuffixRe captures the PR number from a commit subject ending in
// "(#NNN)" (with optional trailing whitespace). TRaSH-Guides uses the
// GitHub PR-merge default style, so this hits the common case.
var trashPRSuffixRe = regexp.MustCompile(`\(#(\d+)\)\s*$`)

// defaultTrashRepoURL is the fallback link base when the configured TRaSH
// repo has no origin remote (or the origin lookup fails). Matches the
// upstream that ships in the default Unraid template, so attribution
// links still resolve for the vast majority of users.
const defaultTrashRepoURL = "https://github.com/TRaSH-Guides/Guides"

// commitURLBase returns the GitHub base URL of the configured TRaSH repo,
// derived from `git remote get-url origin` in the local clone. Cached
// between pulls so testers running a fork (e.g. clonarr-trash-test) get
// pills that link to THEIR repo, not the upstream. Falls back to the
// canonical TRaSH-Guides URL when no origin is set.
func (ts *TrashStore) commitURLBase() string {
	ts.repoURLMu.Lock()
	defer ts.repoURLMu.Unlock()
	if ts.repoURL != "" {
		return ts.repoURL
	}
	ts.repoURL = ts.fetchRepoOriginURL()
	return ts.repoURL
}

// TrashCommit is one commit from a pull range, parsed from its conventional-
// commit subject ("type(scope): description (#PR)").
type TrashCommit struct {
	Scope string // conventional-commit scope: "radarr", "guide-sync", "downloaders", ...
	Desc  string // subject with the type(scope): prefix and (#PR) suffix stripped
	PR    string // PR number without '#', "" when the subject carries none
}

var (
	reConventional = regexp.MustCompile(`^[a-z]+\(([a-z0-9._-]+)\):\s*(.+)$`)
	rePRSuffix     = regexp.MustCompile(`\s*\(#(\d+)\)\s*$`)
)

func parseConventionalCommit(subject string) TrashCommit {
	c := TrashCommit{Desc: strings.TrimSpace(subject)}
	if m := reConventional.FindStringSubmatch(c.Desc); m != nil {
		c.Scope = m[1]
		c.Desc = m[2]
	}
	if m := rePRSuffix.FindStringSubmatch(c.Desc); m != nil {
		c.PR = m[1]
		c.Desc = strings.TrimSpace(rePRSuffix.ReplaceAllString(c.Desc, ""))
	}
	return c
}

// CommitsBetween returns the commits in (prev, new], newest first, parsed from
// their conventional-commit subjects. Merge commits are dropped (no scope, just
// noise). Works on a blobless clone (only commit metadata is read, not file
// blobs), so it stays cheap. Returns nil on any git error.
func (ts *TrashStore) CommitsBetween(prev, newCommit string) []TrashCommit {
	if prev == "" || newCommit == "" || prev == newCommit {
		return nil
	}
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", ts.dataDir, "log", "--no-merges",
		"--format=%s", prev+".."+newCommit).Output()
	if err != nil {
		return nil
	}
	var commits []TrashCommit
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		commits = append(commits, parseConventionalCommit(line))
	}
	return commits
}

func (ts *TrashStore) fetchRepoOriginURL() string {
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	if ts.dataDir == "" {
		return defaultTrashRepoURL
	}
	cmd := exec.Command("git", "-C", ts.dataDir, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return defaultTrashRepoURL
	}
	return normalizeRepoOriginURL(strings.TrimSpace(string(out)))
}

// normalizeRepoOriginURL turns whatever `git remote get-url origin`
// returned (SSH or HTTPS, with or without .git suffix) into a plain
// https://host/owner/repo string suitable for appending /pull/<n> or
// /commit/<sha>.
func normalizeRepoOriginURL(raw string) string {
	if raw == "" {
		return defaultTrashRepoURL
	}
	// SSH form: git@github.com:user/repo.git -> https://github.com/user/repo
	if strings.HasPrefix(raw, "git@") {
		rest := strings.TrimPrefix(raw, "git@")
		rest = strings.Replace(rest, ":", "/", 1)
		raw = "https://" + rest
	}
	raw = strings.TrimSuffix(raw, ".git")
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" {
		return defaultTrashRepoURL
	}
	return raw
}

// GetCFCommitsBetween returns the TRaSH-Guides commits that touched the
// JSON file backing cfName between priorSHA (exclusive) and currentSHA
// (inclusive). Returns nil on any failure (missing bounds, unknown CF,
// git error) - callers treat that as "no attribution available" and
// render the entry without a link.
func (ts *TrashStore) GetCFCommitsBetween(appType, cfName, priorSHA, currentSHA string) []TrashCommitRef {
	if priorSHA == "" || currentSHA == "" || priorSHA == currentSHA {
		return nil
	}
	if cfName == "" {
		return nil
	}
	path := ts.cfNameToPath(appType, cfName)
	if path == "" {
		return nil
	}

	// Resolve the URL base BEFORE we acquire the outer repoMu read lock:
	// commitURLBase()'s cache-miss path takes its own repoMu.RLock, and
	// Go's sync.RWMutex is not recursive - holding RLock here while
	// re-RLocking would deadlock if a CloneOrPull writer is queued in
	// between. By resolving up front we hit the cache on the inner call
	// (or take the lock cleanly once) before holding repoMu ourselves.
	base := ts.commitURLBase()

	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	if ts.dataDir == "" {
		return nil
	}

	cmd := exec.Command("git", "-C", ts.dataDir, "log",
		"--no-merges",
		"--format=%h%x00%s",
		priorSHA+".."+currentSHA,
		"--", path,
	)
	out, err := cmd.Output()
	if err != nil {
		// Most common cause: priorSHA no longer reachable after a force-
		// push on the TRaSH side, or path renamed between bounds. Both
		// are recoverable next sync; just skip attribution this round.
		return nil
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	refs := make([]TrashCommitRef, 0, len(lines))
	for _, line := range lines {
		parts := strings.SplitN(line, "\x00", 2)
		if len(parts) != 2 {
			continue
		}
		hash := parts[0]
		subject := parts[1]
		pr := 0
		if m := trashPRSuffixRe.FindStringSubmatch(subject); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				pr = n
			}
		}
		url := ""
		if pr > 0 {
			url = fmt.Sprintf("%s/pull/%d", base, pr)
		} else {
			url = fmt.Sprintf("%s/commit/%s", base, hash)
		}
		refs = append(refs, TrashCommitRef{Hash: hash, PR: pr, Subject: subject, URL: url})
	}
	return refs
}

// cfNameToPath resolves a CF display name to its repo-relative JSON path
// using a lazy index built from docs/json/<app>/cf/*.json. The index is
// invalidated after each TRaSH pull so renames and additions show up
// without a restart. Returns "" when no match exists (custom CF, typo,
// or upstream-not-pulled-yet).
func (ts *TrashStore) cfNameToPath(appType, cfName string) string {
	ts.cfPathMu.Lock()
	if ts.cfPathIndex == nil {
		ts.cfPathIndex = ts.buildCFPathIndex()
	}
	idx := ts.cfPathIndex
	ts.cfPathMu.Unlock()
	if idx == nil {
		return ""
	}
	appMap, ok := idx[appType]
	if !ok {
		return ""
	}
	return appMap[cfName]
}

// buildCFPathIndex scans docs/json/{radarr,sonarr}/cf for *.json and maps
// each file's "name" field to its repo-relative path. Caller holds
// cfPathMu. Failure to read any single file is silently skipped - the
// missing CF just won't get attribution in the History UI.
func (ts *TrashStore) buildCFPathIndex() map[string]map[string]string {
	ts.repoMu.RLock()
	defer ts.repoMu.RUnlock()
	if ts.dataDir == "" {
		return nil
	}
	idx := map[string]map[string]string{
		"radarr": {},
		"sonarr": {},
	}
	src := ts.sourceDir()
	for _, app := range []string{"radarr", "sonarr"} {
		dir := filepath.Join(src, "docs/json", app, "cf")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			// #nosec G304 - path is composed of trusted ts.dataDir +
			// known fixed segments + filename returned by os.ReadDir
			// of that directory. No external input enters this path.
			data, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			var meta struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(data, &meta); err != nil {
				continue
			}
			if meta.Name == "" {
				continue
			}
			idx[app][meta.Name] = filepath.Join("docs/json", app, "cf", e.Name())
		}
	}
	return idx
}

// invalidateLazyCaches drops the lazy CF-name-to-path map AND the cached
// origin URL so the next commit-attribution lookup picks up any renames,
// new CFs, or remote-URL changes. Called after each successful TRaSH
// pull, so testers who switch the TRaSH branch (or repo) don't need a
// restart for the History links to follow.
func (ts *TrashStore) invalidateLazyCaches() {
	ts.cfPathMu.Lock()
	ts.cfPathIndex = nil
	ts.cfPathMu.Unlock()
	ts.repoURLMu.Lock()
	ts.repoURL = ""
	ts.repoURLMu.Unlock()
}

// BuildCFCommitsFromDetails resolves TRaSH-Guides commit attribution for
// CF and score detail entries between priorSHA and currentSHA. Same
// underlying lookup either way - the CF's JSON file is what changed in
// both "Updated:" CFDetails and "X: N -> M" ScoreDetails (the latter
// because trash_scores live inside each CF JSON). Other prefixes
// ("Now in profile:", set-diff lines) are not from TRaSH-side changes
// and get skipped. Returns nil when no attribution is available.
func BuildCFCommitsFromDetails(ts *TrashStore, appType string, cfDetails, scoreDetails []string, priorSHA, currentSHA string) map[string][]TrashCommitRef {
	if ts == nil || priorSHA == "" || currentSHA == "" || priorSHA == currentSHA {
		return nil
	}
	if len(cfDetails) == 0 && len(scoreDetails) == 0 {
		return nil
	}
	// Collect unique names first so one CF that appears in both lists
	// (e.g. its spec changed AND its score moved in the same window)
	// only triggers a single git log invocation.
	names := map[string]struct{}{}
	for _, d := range cfDetails {
		if name := extractNameFromCFDetail(d); name != "" {
			names[name] = struct{}{}
		}
	}
	for _, d := range scoreDetails {
		if name := extractNameFromScoreDetail(d); name != "" {
			names[name] = struct{}{}
		}
	}
	if len(names) == 0 {
		return nil
	}
	out := map[string][]TrashCommitRef{}
	for name := range names {
		refs := ts.GetCFCommitsBetween(appType, name, priorSHA, currentSHA)
		if len(refs) > 0 {
			out[name] = refs
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// extractNameFromCFDetail strips the "Updated: " / "Created: " prefix
// from a CFDetails entry and returns the CF name. Empty string for
// other prefixes (set-diff lines) that don't represent TRaSH-side
// changes.
func extractNameFromCFDetail(d string) string {
	if rest, ok := strings.CutPrefix(d, "Updated: "); ok {
		return rest
	}
	if rest, ok := strings.CutPrefix(d, "Created: "); ok {
		return rest
	}
	return ""
}

// extractNameFromScoreDetail handles the four ScoreDetails formats:
//   - "Repack2: +36 → +6"                              (Name: ...)
//   - "1.0 Mono: 9000 → 0 (reset - no longer in...)"   (Name: ...)
//   - "Score set: x264 (-10000)"                       (Score set: Name (...))
//   - "Score cleared: x264 (was -10000)"               (Score cleared: Name (...))
//
// CF names containing ": " (e.g. "Language: Not French", which sync.go
// emits as "Language: Not French: +1500 → +0") force the generic path
// to anchor on the arrow rather than the first colon-space - taking
// the first ": " would strand the name at "Language" and lose
// attribution. Returns "" when the line doesn't match a known format.
func extractNameFromScoreDetail(d string) string {
	if rest, ok := strings.CutPrefix(d, "Score set: "); ok {
		if idx := strings.Index(rest, " ("); idx > 0 {
			return rest[:idx]
		}
		return rest
	}
	if rest, ok := strings.CutPrefix(d, "Score cleared: "); ok {
		if idx := strings.Index(rest, " ("); idx > 0 {
			return rest[:idx]
		}
		return rest
	}
	// Generic "Name: value → value" case. Anchor on the arrow first to
	// split name from value, then take the rightmost ": " in the prefix
	// as the separator. Handles CF names with embedded ": ".
	arrowIdx := strings.Index(d, " → ")
	if arrowIdx < 0 {
		arrowIdx = strings.Index(d, " -> ")
	}
	if arrowIdx < 0 {
		return ""
	}
	prefix := d[:arrowIdx]
	if idx := strings.LastIndex(prefix, ": "); idx > 0 {
		return prefix[:idx]
	}
	return ""
}
