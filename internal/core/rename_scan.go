package core

// rename_scan.go: the read-only rename check. One background scan per
// instance walks every movie or series, asks the Arr which files and which
// folder it would name differently, and marks what should not be renamed
// without the user looking first. Nothing here changes the library.

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"clonarr/internal/arr"
	"clonarr/internal/core/renamecheck"
)

// RenameReader is the part of the Arr client the scan reads with.
type RenameReader interface {
	ListMovies() ([]arr.ArrMovie, error)
	ListSeries() ([]arr.ArrSeries, error)
	ListTags() ([]arr.ArrTag, error)
	RenamePreview(appType string, id int) ([]arr.ArrRenameItem, error)
	ExpectedFolder(appType string, id int) (string, error)
	ListFolderNames(dir string) ([]string, error)
	ListEpisodes(seriesID int) ([]arr.ArrEpisode, error)
	ListExtraFiles(movieID int) ([]arr.ArrExtraFile, error)
	ListMovieFiles(movieIDs []int) ([]arr.ArrMovieFile, error)
	ListEpisodeFiles(seriesID int) ([]arr.ArrEpisodeFile, error)
	Parse(title string) (*arr.ArrParseResult, error)
}

// RenameScanOptions are what the user can set for a scan.
type RenameScanOptions struct {
	// IgnoreCase and IgnorePunctuation let a folder name through when it
	// only differs in capitals or special characters.
	IgnoreCase        bool `json:"ignoreCase"`
	IgnorePunctuation bool `json:"ignorePunctuation"`
	// IgnoreTag is the label of an Arr tag whose items are skipped.
	IgnoreTag string `json:"ignoreTag,omitempty"`
	// TitleFilter: only items whose title contains it, capitals aside, are
	// checked. Empty checks them all.
	TitleFilter string `json:"titleFilter,omitempty"`
	// CheckParse reads each old and new file name with the Arr's parser to
	// find renames that would change quality, group, language, episode,
	// edition, custom formats or score. Two parser calls per file.
	CheckParse bool `json:"checkParse"`
}

// RenameFile is one file the Arr would give a new name.
type RenameFile struct {
	FileID   int    `json:"fileId"`
	Season   int    `json:"season,omitempty"`
	Episodes []int  `json:"episodes,omitempty"`
	Old      string `json:"old"`
	New      string `json:"new"`
	// Kind is what changes: capitals, punctuation, accents or other.
	Kind string `json:"kind"`
	// Moved is true when the file also changes folder (a season folder).
	Moved bool `json:"moved,omitempty"`
	// TBA is "tba" when the rename only fills in an episode title that was
	// TBA, "unsure" when it looks TBA-related but is not clear-cut.
	TBA string `json:"tba,omitempty"`
	// Holds are reasons to look before renaming this file.
	Holds []string `json:"holds,omitempty"`
	// Notes are things to know about this file that do not hold it back.
	Notes []string `json:"notes,omitempty"`
	// Follow are the extra files (subtitles and the like) linked to this
	// file, which the Arr renames along with it. Radarr only; Sonarr does
	// not list its extra files.
	Follow []string `json:"follow,omitempty"`
}

// RenameFolder is the folder check for one item.
type RenameFolder struct {
	Current  string `json:"current"`
	Expected string `json:"expected"`
	renamecheck.FolderResult
	// Blockers are reasons the folder cannot be renamed at all.
	Blockers []string `json:"blockers,omitempty"`
}

// RenameItem is one movie or series with something to rename, or an error.
type RenameItem struct {
	ID         int           `json:"id"`
	Title      string        `json:"title"`
	Year       int           `json:"year,omitempty"`
	SeriesType string        `json:"seriesType,omitempty"`
	Path       string        `json:"path"`
	Folder     *RenameFolder `json:"folder,omitempty"`
	Files      []RenameFile  `json:"files,omitempty"`
	// Holds are reasons to look before renaming anything of this item: the
	// folder may be another item's.
	Holds []string `json:"holds,omitempty"`
	// Notes are things to know that do not hold the rename back.
	Notes []string `json:"notes,omitempty"`
	Error string   `json:"error,omitempty"`
}

// RenameScan is the state of one instance's scan.
type RenameScan struct {
	InstanceID string            `json:"instanceId"`
	AppType    string            `json:"appType"`
	Options    RenameScanOptions `json:"options"`
	Running    bool              `json:"running"`
	Started    time.Time         `json:"started"`
	Finished   *time.Time        `json:"finished,omitempty"`
	Done       int               `json:"done"`
	Total      int               `json:"total"`
	// FileTotal is every file in the library, for "named correctly".
	FileTotal int `json:"fileTotal"`
	// SeriesTypes lists the series types the instance has (Sonarr), for
	// the filter.
	SeriesTypes []string `json:"seriesTypes,omitempty"`
	Ignored     int      `json:"ignored"`
	// Unmatched counts the items left out by the title filter.
	Unmatched int          `json:"unmatched,omitempty"`
	Items     []RenameItem `json:"items"`
	Error     string       `json:"error,omitempty"`
	Cancelled bool         `json:"cancelled,omitempty"`
	// Stale is set when a rename run started after this check, so what it
	// lists may already be renamed.
	Stale bool `json:"stale,omitempty"`
}

// RenameScanner keeps the latest scan per instance, in memory.
type RenameScanner struct {
	mu      sync.Mutex
	scans   map[string]*RenameScan
	cancels map[string]context.CancelFunc
	// Workers is how many items are checked at once.
	Workers int

	// runs holds the latest rename run per instance (rename_apply.go).
	runs map[string]*renameRunState
	// Timing is how rename runs wait on the Arr.
	Timing RenameRunTiming
}

// NewRenameScanner returns an empty scanner.
func NewRenameScanner() *RenameScanner {
	return &RenameScanner{scans: map[string]*RenameScan{}, cancels: map[string]context.CancelFunc{}, Workers: 4,
		runs: map[string]*renameRunState{}, Timing: defaultRenameTiming}
}

// ErrScanRunning is returned when a scan is started while one runs.
var ErrScanRunning = errors.New("a rename check is already running for this instance")

// Get returns a copy of the instance's latest scan, or nil.
func (rs *RenameScanner) Get(instanceID string) *RenameScan {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	s := rs.scans[instanceID]
	if s == nil {
		return nil
	}
	cp := *s
	cp.Items = make([]RenameItem, len(s.Items))
	copy(cp.Items, s.Items)
	return &cp
}

// Cancel stops a running scan. Returns false when none runs.
func (rs *RenameScanner) Cancel(instanceID string) bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if c := rs.cancels[instanceID]; c != nil {
		c()
		return true
	}
	return false
}

// ForgetScan drops an instance's check, stopping it if it runs. A rename
// run is left alone.
func (rs *RenameScanner) ForgetScan(instanceID string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if c := rs.cancels[instanceID]; c != nil {
		c()
	}
	delete(rs.scans, instanceID)
	delete(rs.cancels, instanceID)
}

// Forget drops an instance's scan, for a removed instance.
func (rs *RenameScanner) Forget(instanceID string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if c := rs.cancels[instanceID]; c != nil {
		c()
	}
	delete(rs.scans, instanceID)
	delete(rs.cancels, instanceID)
	if st := rs.runs[instanceID]; st != nil {
		st.cancel()
		delete(rs.runs, instanceID)
	}
}

// Start begins a scan in the background. done, if set, is called when it ends.
func (rs *RenameScanner) Start(parent context.Context, instanceID, appType string, r RenameReader, opt RenameScanOptions, done func()) (*RenameScan, error) {
	if appType != "radarr" && appType != "sonarr" {
		return nil, fmt.Errorf("unknown app type %q", appType)
	}
	rs.mu.Lock()
	if rs.cancels[instanceID] != nil {
		rs.mu.Unlock()
		return nil, ErrScanRunning
	}
	if st := rs.runs[instanceID]; st != nil && st.run.Running {
		rs.mu.Unlock()
		return nil, ErrRenameBusy
	}
	ctx, cancel := context.WithCancel(parent)
	s := &RenameScan{InstanceID: instanceID, AppType: appType, Options: opt, Running: true, Started: time.Now().UTC(), Items: []RenameItem{}}
	rs.scans[instanceID] = s
	rs.cancels[instanceID] = cancel
	cp := *s
	rs.mu.Unlock()

	go func() {
		defer func() {
			if p := recover(); p != nil {
				rs.update(func() { s.Error = fmt.Sprintf("the check stopped unexpectedly: %v", p) })
			}
			now := time.Now().UTC()
			rs.mu.Lock()
			s.Running = false
			s.Finished = &now
			if ctx.Err() != nil && s.Error == "" && s.Done < s.Total {
				s.Cancelled = true
			}
			if rs.cancels[instanceID] != nil && rs.scans[instanceID] == s {
				delete(rs.cancels, instanceID)
			}
			rs.mu.Unlock()
			cancel()
			if done != nil {
				done()
			}
		}()
		if err := rs.run(ctx, s, r); err != nil {
			rs.update(func() { s.Error = err.Error() })
		}
	}()
	return &cp, nil
}

func (rs *RenameScanner) update(f func()) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	f()
}

// TitleFilterMax is the longest title filter.
const TitleFilterMax = 200

// TitleMatches reports whether title contains filter, capitals aside. An
// empty filter matches every title.
func TitleMatches(title, filter string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	return f == "" || strings.Contains(strings.ToLower(title), f)
}

// scanTarget is one movie or series to check, in the form the checks need.
type scanTarget struct {
	id         int
	title      string
	year       int
	seriesType string
	path, root string
	ids        map[string]string
	tags       []int
}

func (rs *RenameScanner) run(ctx context.Context, s *RenameScan, r RenameReader) error {
	targets, fileTotal, types, err := listTargets(s.AppType, r)
	if err != nil {
		return err
	}
	ignoreID := -1
	if label := strings.TrimSpace(s.Options.IgnoreTag); label != "" {
		tags, err := r.ListTags()
		if err != nil {
			return err
		}
		for _, t := range tags {
			if strings.EqualFold(t.Label, label) {
				ignoreID = t.ID
			}
		}
		if ignoreID < 0 {
			return fmt.Errorf("there is no tag called %q", label)
		}
	}
	var keep []scanTarget
	ignored, unmatched := 0, 0
	for _, t := range targets {
		if !TitleMatches(t.title, s.Options.TitleFilter) {
			unmatched++
			continue
		}
		if ignoreID >= 0 && containsInt(t.tags, ignoreID) {
			ignored++
			continue
		}
		keep = append(keep, t)
	}
	if f := strings.TrimSpace(s.Options.TitleFilter); f != "" && unmatched == len(targets) && len(targets) > 0 {
		return fmt.Errorf("no title contains %q", f)
	}

	// Two items whose folders would get the same name, or a folder name
	// already on disk, block a folder rename. Paths are compared folded,
	// since Windows and macOS shares do not tell capitals apart.
	claimed := map[string]int{}
	for _, t := range targets {
		claimed[renamecheck.Fold(t.path)] = t.id
	}

	rs.update(func() {
		s.Total, s.FileTotal, s.SeriesTypes, s.Ignored, s.Unmatched = len(keep), fileTotal, types, ignored, unmatched
	})

	sc := &scanCtx{appType: s.AppType, r: r, opt: s.Options, claimed: claimed, disk: map[string]map[string]bool{}}
	jobs := make(chan scanTarget)
	var wg sync.WaitGroup
	workers := max(rs.Workers, 1)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				item := sc.safeCheck(ctx, t)
				if ctx.Err() != nil {
					continue // stopped mid-item: not counted as checked
				}
				rs.update(func() {
					s.Done++
					if item != nil {
						s.Items = append(s.Items, *item)
					}
				})
			}
		}()
	}
feed:
	for _, t := range keep {
		select {
		case <-ctx.Done():
			break feed
		case jobs <- t:
		}
	}
	close(jobs)
	wg.Wait()

	rs.update(func() {
		sort.SliceStable(s.Items, func(i, j int) bool {
			a, b := strings.ToLower(s.Items[i].Title), strings.ToLower(s.Items[j].Title)
			if a != b {
				return a < b
			}
			return s.Items[i].ID < s.Items[j].ID
		})
	})
	return nil
}

func listTargets(appType string, r RenameReader) ([]scanTarget, int, []string, error) {
	var out []scanTarget
	files := 0
	if appType == "radarr" {
		movies, err := r.ListMovies()
		if err != nil {
			return nil, 0, nil, err
		}
		for _, m := range movies {
			if m.HasFile {
				files++
			}
			out = append(out, scanTarget{id: m.ID, title: m.Title, year: m.Year, path: cleanDir(m.Path), root: cleanDir(m.RootFolderPath), tags: m.Tags,
				ids: map[string]string{"tmdb": itoaNZ(m.TmdbID), "imdb": m.ImdbID}})
		}
		return out, files, nil, nil
	}
	series, err := r.ListSeries()
	if err != nil {
		return nil, 0, nil, err
	}
	types := map[string]bool{}
	for _, s := range series {
		if s.Statistics != nil {
			files += s.Statistics.EpisodeFileCount
		}
		st := s.SeriesType
		if st == "" {
			st = "standard"
		}
		types[st] = true
		out = append(out, scanTarget{id: s.ID, title: s.Title, year: s.Year, seriesType: st, path: cleanDir(s.Path), root: cleanDir(s.RootFolderPath), tags: s.Tags,
			ids: map[string]string{"tvdb": itoaNZ(s.TvdbID), "tmdb": itoaNZ(s.TmdbID), "imdb": s.ImdbID, "tvmaze": itoaNZ(s.TvMazeID)}})
	}
	list := make([]string, 0, len(types))
	for t := range types {
		list = append(list, t)
	}
	sort.Strings(list)
	return out, files, list, nil
}

func itoaNZ(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// scanCtx is shared by the workers of one scan.
type scanCtx struct {
	appType string
	r       RenameReader
	opt     RenameScanOptions
	claimed map[string]int // folded item path -> item id; read only during the scan

	mu   sync.Mutex
	disk map[string]map[string]bool // root -> folded folder names on disk
}

// cleanDir makes an Arr folder path comparable: "/" separators (a Windows
// host sends "\\"), no trailing slash, no doubled ones. Empty stays empty.
func cleanDir(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(renamecheck.Slashed(p))
}

// onDisk reports whether root holds a folder called name (folded).
func (sc *scanCtx) onDisk(root, name string) (bool, error) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	names, ok := sc.disk[root]
	if !ok {
		list, err := sc.r.ListFolderNames(root)
		if err != nil {
			return false, err
		}
		names = map[string]bool{}
		for _, n := range list {
			names[renamecheck.Fold(n)] = true
		}
		sc.disk[root] = names
	}
	return names[renamecheck.Fold(name)], nil
}

// safeCheck is check with a panic turned into an error on the item, so one
// odd item cannot take clonarr down.
func (sc *scanCtx) safeCheck(ctx context.Context, t scanTarget) (item *RenameItem) {
	defer func() {
		if p := recover(); p != nil {
			item = &RenameItem{ID: t.id, Title: t.title, Year: t.year, SeriesType: t.seriesType, Path: t.path,
				Error: fmt.Sprintf("the check stopped unexpectedly: %v", p)}
		}
	}()
	return sc.check(ctx, t)
}

// check returns the item when something would be renamed or the check
// failed, nil when everything is named as the Arr wants it. A cancelled
// scan stops between files and drops the half-checked item.
func (sc *scanCtx) check(ctx context.Context, t scanTarget) *RenameItem {
	item := &RenameItem{ID: t.id, Title: t.title, Year: t.year, SeriesType: t.seriesType, Path: t.path}
	fail := func(what string, err error) *RenameItem {
		item.Error = what + ": " + err.Error()
		item.Holds = nil
		return item
	}

	if t.path != "" {
		expected, err := sc.r.ExpectedFolder(sc.appType, t.id)
		if err != nil {
			return fail("could not read the expected folder name", err)
		}
		current := path.Base(t.path)
		res := renamecheck.CheckFolder(current, expected, t.ids, renamecheck.FolderOptions{IgnoreCase: sc.opt.IgnoreCase, IgnorePunctuation: sc.opt.IgnorePunctuation})
		if len(res.Problems) > 0 {
			f := &RenameFolder{Current: current, Expected: expected, FolderResult: res}
			root := t.root
			parent := path.Dir(t.path)
			switch {
			case expected == "":
				f.Blockers = append(f.Blockers, "the Arr gives no folder name")
			case root == "" || parent != root:
				f.Blockers = append(f.Blockers, "the folder is not directly inside its root folder")
			default:
				target := path.Join(root, expected)
				if other, ok := sc.claimed[renamecheck.Fold(target)]; ok && other != t.id {
					f.Blockers = append(f.Blockers, "another item already uses "+target)
				} else if renamecheck.Fold(expected) != renamecheck.Fold(current) {
					exists, err := sc.onDisk(root, expected)
					if err != nil {
						return fail("could not list the root folder", err)
					}
					if exists {
						f.Blockers = append(f.Blockers, "a folder called "+expected+" already exists")
					}
				}
			}
			item.Folder = f
			item.Holds = renamecheck.OtherItem(current, expected, t.ids, t.year)
		}
	}

	renames, err := sc.r.RenamePreview(sc.appType, t.id)
	if err != nil {
		return fail("could not read the rename preview", err)
	}
	var titles map[int][]string

	// The release name the Arr keeps per file. When there is one, the Arr
	// scores the file from it and not from the file name, so what a new
	// name would parse to only matters if the file is imported again.
	var scene map[int]string
	if sc.opt.CheckParse && len(renames) > 0 {
		scene = sc.sceneNames(t.id)
	}

	// Extra files linked to a movie file are renamed with it; the rest
	// (often subtitles added by hand) keep their old names.
	linked := map[int][]string{}
	unlinked := 0
	if sc.appType == "radarr" && len(renames) > 0 {
		if extras, err := sc.r.ListExtraFiles(t.id); err == nil {
			for _, e := range extras {
				if e.MovieFileID == 0 {
					unlinked++
				} else {
					linked[e.MovieFileID] = append(linked[e.MovieFileID], path.Base(renamecheck.Slashed(e.RelativePath)))
				}
			}
		}
	}

	for _, rn := range renames {
		if ctx.Err() != nil {
			return nil
		}
		f := RenameFile{Old: rn.ExistingPath, New: rn.NewPath, Season: rn.SeasonNumber, Episodes: rn.EpisodeNumbers}
		f.FileID = rn.MovieFileID
		if sc.appType == "sonarr" {
			f.FileID = rn.EpisodeFileID
		}
		f.Kind, f.Moved = renamecheck.ChangeKind(f.Old, f.New)
		if sc.appType == "radarr" {
			f.Follow = linked[f.FileID]
		}

		if sc.appType == "sonarr" && strings.Contains(path.Base(f.Old), "TBA") {
			if titles == nil {
				titles, err = sc.episodeTitles(t.id)
				if err != nil {
					return fail("could not read the episode titles", err)
				}
			}
			kind, why := renamecheck.CheckTBA(f.Old, f.New, titles[f.FileID])
			f.TBA = kind
			if kind == renamecheck.TBAUnsure {
				f.Holds = append(f.Holds, "TBA title: "+why)
			}
		}

		if sc.appType == "sonarr" && renamecheck.BecomesTBA(f.Old, f.New, len(f.Episodes)) {
			f.Holds = append(f.Holds, "the new name says TBA: Sonarr has no title for the episode")
		}

		if sc.opt.CheckParse {
			oldName, newName := path.Base(f.Old), path.Base(f.New)
			a, errA := sc.r.Parse(oldName)
			b, errB := sc.r.Parse(newName)
			if errA != nil || errB != nil {
				// Not checked is not the same as safe.
				f.Holds = append(f.Holds, "could not check how "+arrName(sc.appType)+" reads the new name; check again")
			} else {
				var found []string
				was, now := renamecheck.Facts(oldName, a), renamecheck.Facts(newName, b)
				found = append(found, renamecheck.FileChanges(was, now)...)
				if cf := renamecheck.CustomFormatChange(a, b); cf != "" {
					found = append(found, "custom formats: "+cf)
				}
				if len(found) > 0 {
					if scene[f.FileID] != "" {
						// Which episode it is comes from the Arr's record, not
						// from the release name: one of the two is wrong.
						if ch := renamecheck.EpisodeChange(was, now); ch != "" {
							f.Holds = append(f.Holds, "the new name is another episode: "+ch)
						}
						f.Notes = append(f.Notes, arrName(sc.appType)+" reads this file from its release name, so the rename changes nothing it sees now. Only if the file is ever imported again by its name alone: "+strings.Join(found, "; "))
					} else {
						f.Holds = append(f.Holds, "read by its name, the new name gives "+strings.Join(found, "; "))
					}
				}
			}
		}
		item.Files = append(item.Files, f)
	}

	if n := unlinked; n > 0 && len(item.Files) > 0 {
		item.Notes = append(item.Notes, fmt.Sprintf("%d extra file%s not linked to the movie file, so Radarr will not rename %s", n, pick(n, " is", "s are"), pick(n, "it", "them")))
	}

	// A held file while the folder is also renamed holds the whole item.
	if item.Folder != nil {
		held := 0
		for _, f := range item.Files {
			if len(f.Holds) > 0 {
				held++
			}
		}
		if held > 0 {
			item.Folder.Irregular = append(item.Folder.Irregular, fmt.Sprintf("%d of its files change%s more than the name", held, pick(held, "s", "")))
		}
	}

	if item.Folder == nil && len(item.Files) == 0 {
		return nil
	}
	return item
}

// sceneNames maps each file id of the item to the release name the Arr
// keeps for it. On a read error it returns nil, so every file counts as
// read by its name and its changes stay held.
func (sc *scanCtx) sceneNames(id int) map[int]string {
	out := map[int]string{}
	if sc.appType == "sonarr" {
		files, err := sc.r.ListEpisodeFiles(id)
		if err != nil {
			return nil
		}
		for _, f := range files {
			out[f.ID] = f.SceneName
		}
		return out
	}
	files, err := sc.r.ListMovieFiles([]int{id})
	if err != nil {
		return nil
	}
	for _, f := range files {
		out[f.ID] = f.SceneName
	}
	return out
}

// ArrName is the app's name as shown to the user.
func ArrName(appType string) string { return arrName(appType) }

func arrName(appType string) string {
	if appType == "sonarr" {
		return "Sonarr"
	}
	return "Radarr"
}

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// episodeTitles maps each episode file id to its episode titles, in season
// and episode order (the order Sonarr writes them in a file name).
func (sc *scanCtx) episodeTitles(seriesID int) (map[int][]string, error) {
	eps, err := sc.r.ListEpisodes(seriesID)
	if err != nil {
		return nil, err
	}
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].SeasonNumber != eps[j].SeasonNumber {
			return eps[i].SeasonNumber < eps[j].SeasonNumber
		}
		return eps[i].EpisodeNumber < eps[j].EpisodeNumber
	})
	out := map[int][]string{}
	for _, e := range eps {
		if e.EpisodeFileID != 0 {
			out[e.EpisodeFileID] = append(out[e.EpisodeFileID], e.Title)
		}
	}
	return out, nil
}
