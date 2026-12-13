package core

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"clonarr/internal/arr"
	"clonarr/internal/core/renamecheck"
)

// Renaming through Radarr and Sonarr: the files and folders the user picked
// from a rename check, one item at a time. The method follows riyu963's
// arr_rename.py: a folder is renamed the way the Arr's own web page does it
// (its root folder "changed" to the one it is already in, with move files
// on), files with the Arr's RenameFiles command, and after each step the
// files are compared before and after, on disk and in the Arr's records.
// Any problem stops the whole run, so nothing else moves until someone has
// looked at it.
//
// Only what the user saw is done: a folder or file whose name or new name
// changed since the check is skipped, not renamed to something else.

// RenameWriter is the part of the Arr client a rename run uses.
type RenameWriter interface {
	ExpectedFolder(appType string, id int) (string, error)
	RenamePreview(appType string, id int) ([]arr.ArrRenameItem, error)
	ListFolderNames(dir string) ([]string, error)
	ItemFolder(appType string, id int) (path, root string, err error)
	TrackedFiles(appType string, id int) (map[int]string, error)
	MediaFilesOnDisk(dir string) ([]string, error)
	ListCommands() ([]arr.ArrCommand, error)
	GetCommand(id int) (*arr.ArrCommand, error)
	RefreshItem(appType string, id int) (*arr.ArrCommand, error)
	RenameFiles(appType string, id int, fileIDs []int) (*arr.ArrCommand, error)
	MoveToRoot(appType string, id int, root string) error
	FilesUnder(dir string, depth, limit int) ([]arr.DiskFile, error)
}

// RenameRunMaxItems is the most items one run takes.
const RenameRunMaxItems = 200

// RenamePick is one item the user picked: its folder (From/To as the check
// showed them) and/or some of its files.
type RenamePick struct {
	ID         int              `json:"id"`
	Title      string           `json:"title,omitempty"`
	FolderFrom string           `json:"folderFrom,omitempty"`
	FolderTo   string           `json:"folderTo,omitempty"`
	Files      []RenamePickFile `json:"files,omitempty"`
}

// RenamePickFile is one picked file, with the names the check showed.
type RenamePickFile struct {
	ID  int    `json:"id"`
	Old string `json:"old"`
	New string `json:"new"`
}

// RenamedName is one name change that was made.
type RenamedName struct {
	FileID int    `json:"fileId,omitempty"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// Outcomes of one item in a run.
const (
	RenameRenamed = "renamed" // everything picked was renamed
	RenameSkipped = "skipped" // nothing or not all of it was done, for a reason that does not stop the run
	RenameFailed  = "failed"  // something went wrong; the run stopped here
	RenameGone    = "gone"    // the item was deleted from the Arr
)

// RenameRunItem is what happened to one picked item.
type RenameRunItem struct {
	ID     int           `json:"id"`
	Title  string        `json:"title"`
	Status string        `json:"status"`
	Folder *RenamedName  `json:"folder,omitempty"`
	Files  []RenamedName `json:"files,omitempty"`
	// Extras are other files (subtitles and the like) the Arr renamed along
	// with the picked ones. Sonarr renames those of the whole series.
	Extras []RenamedName `json:"extras,omitempty"`
	// Notes say what was left out and why, or what needed fixing up.
	Notes []string `json:"notes,omitempty"`
	Error string   `json:"error,omitempty"`
}

// RenameRun is the state of one instance's rename run.
type RenameRun struct {
	ID         string     `json:"id"`
	InstanceID string     `json:"instanceId"`
	AppType    string     `json:"appType"`
	Running    bool       `json:"running"`
	Started    time.Time  `json:"started"`
	Finished   *time.Time `json:"finished,omitempty"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Current    string     `json:"current,omitempty"`
	// Step is what the run is doing on the current item, in words.
	Step string `json:"step,omitempty"`
	// Parts and PartsDone count picked folders and files, for a progress
	// bar that moves within a big item.
	Parts     int             `json:"parts"`
	PartsDone int             `json:"partsDone"`
	Items     []RenameRunItem `json:"items"`
	// Stopped says why the run stopped before the end, after a failure.
	Stopped   string `json:"stopped,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// ErrRenameBusy is returned when a check or a run is already going for the
// instance.
var ErrRenameBusy = errors.New("a rename check or rename run is already going for this instance")

// renameRunState is the runner's bookkeeping for one run.
type renameRunState struct {
	run    *RenameRun
	cancel context.CancelFunc // user stop: takes effect between items
}

// RenameRunTiming sets how a run waits. The defaults suit a real Arr; tests
// shorten them.
type RenameRunTiming struct {
	Poll    time.Duration // between checks on whether an Arr command has finished
	Timeout time.Duration // the longest wait for one Arr command; longer stops the run
	Pause   time.Duration // between items
}

var defaultRenameTiming = RenameRunTiming{Poll: time.Second, Timeout: time.Hour, Pause: 2 * time.Second}

// WaitRuns waits until no run is going, at most d. For shutdown: a run that
// was told to stop still has to write what it did to the log.
func (rs *RenameScanner) WaitRuns(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		rs.mu.Lock()
		busy := false
		for _, st := range rs.runs {
			busy = busy || st.run.Running
		}
		rs.mu.Unlock()
		if !busy {
			return
		}
	}
}

// GetRun returns a copy of the instance's latest run, or nil.
func (rs *RenameScanner) GetRun(instanceID string) *RenameRun {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	st := rs.runs[instanceID]
	if st == nil {
		return nil
	}
	cp := *st.run
	cp.Items = make([]RenameRunItem, len(st.run.Items))
	copy(cp.Items, st.run.Items)
	return &cp
}

// StopRun asks a running run to stop after the item it is on. Returns false
// when none runs.
func (rs *RenameScanner) StopRun(instanceID string) bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if st := rs.runs[instanceID]; st != nil && st.run.Running {
		st.cancel()
		return true
	}
	return false
}

// busy reports whether a check or a run is going for the instance. Call
// with rs.mu held.
func (rs *RenameScanner) busy(instanceID string) bool {
	if rs.cancels[instanceID] != nil {
		return true
	}
	st := rs.runs[instanceID]
	return st != nil && st.run.Running
}

// StartRun begins renaming the picked items in the background. shutdown
// stops the waits when clonarr is shutting down; record, if set, receives
// the names for the library log, as for LibraryStore.PutEvents: before they
// are sent to the Arr, marked as not confirmed, and again when the item is
// done. The run stops when it fails, because the log has the only copy of
// the old names. done, if set, is called when the run ends.
func (rs *RenameScanner) StartRun(shutdown context.Context, instanceID, appType string, w RenameWriter, picks []RenamePick, record func([]LibraryEvent) error, done func()) (*RenameRun, error) {
	if appType != "radarr" && appType != "sonarr" {
		return nil, fmt.Errorf("unknown app type %q", appType)
	}
	if len(picks) == 0 {
		return nil, errors.New("nothing picked to rename")
	}
	if len(picks) > RenameRunMaxItems {
		return nil, fmt.Errorf("at most %d items per run", RenameRunMaxItems)
	}
	seen := map[int]bool{}
	for _, p := range picks {
		if seen[p.ID] {
			return nil, fmt.Errorf("item %d is picked twice", p.ID)
		}
		seen[p.ID] = true
		if (p.FolderFrom == "") != (p.FolderTo == "") {
			return nil, fmt.Errorf("item %d: a folder needs both its current and its new name", p.ID)
		}
		if p.FolderFrom == "" && len(p.Files) == 0 {
			return nil, fmt.Errorf("item %d: nothing picked", p.ID)
		}
	}

	rs.mu.Lock()
	if rs.busy(instanceID) {
		rs.mu.Unlock()
		return nil, ErrRenameBusy
	}
	stopCtx, cancel := context.WithCancel(context.Background())
	parts := 0
	for _, p := range picks {
		parts += pickParts(p)
	}
	run := &RenameRun{Parts: parts,
		ID:         fmt.Sprintf("rename-%d", time.Now().UnixNano()),
		InstanceID: instanceID, AppType: appType, Running: true,
		Started: time.Now().UTC(), Total: len(picks), Items: []RenameRunItem{},
	}
	rs.runs[instanceID] = &renameRunState{run: run, cancel: cancel}
	if s := rs.scans[instanceID]; s != nil {
		s.Stale = true
	}
	timing := rs.Timing
	cp := *run
	rs.mu.Unlock()

	go func() {
		defer func() {
			if p := recover(); p != nil {
				rs.update(func() { run.Stopped = fmt.Sprintf("the run stopped unexpectedly: %v", p) })
			}
			now := time.Now().UTC()
			rs.update(func() {
				run.Running = false
				run.Finished = &now
				run.Current = ""
				run.Step = ""
				if stopCtx.Err() != nil && run.Stopped == "" && run.Done < run.Total {
					run.Cancelled = true
				}
			})
			cancel()
			if done != nil {
				done()
			}
		}()
		rr := &renameRunner{appType: appType, w: w, t: timing, ctx: shutdown, runID: run.ID, record: record,
			step:    func(s string) { rs.update(func() { run.Step = s }) },
			advance: func(n int) { rs.update(func() { run.PartsDone += n }) }}
		for i, p := range picks {
			if stopCtx.Err() != nil || shutdown.Err() != nil {
				return
			}
			if i > 0 && timing.Pause > 0 {
				select {
				case <-stopCtx.Done():
					return
				case <-shutdown.Done():
					return
				case <-time.After(timing.Pause):
				}
			}
			rs.update(func() { run.Current, run.Step = p.Title, "" })
			before := 0
			rs.update(func() { before = run.PartsDone })
			item, events := rr.item(p)
			for k := range events {
				events[k].RunID = run.ID
			}
			var logErr error
			if record != nil && len(events) > 0 {
				logErr = record(events)
			}
			rs.update(func() {
				run.Items = append(run.Items, item)
				run.Done++
				// Whatever happened to the item, its parts are behind us.
				run.PartsDone = before + pickParts(p)
				if item.Status == RenameFailed {
					run.Stopped = fmt.Sprintf("%s: %s", item.Title, item.Error)
				}
				if logErr != nil {
					if run.Stopped == "" {
						run.Stopped = item.Title
					}
					run.Stopped += fmt.Sprintf(": clonarr's log could not be finished, so what was renamed is in it as not confirmed (%v)", logErr)
				}
			})
			if item.Status == RenameFailed || logErr != nil {
				return
			}
		}
	}()
	return &cp, nil
}

// renameRunner does one run's items.
type renameRunner struct {
	appType string
	w       RenameWriter
	t       RenameRunTiming
	ctx     context.Context // clonarr shutting down
	runID   string
	record  func([]LibraryEvent) error
	planned map[string]LibraryEvent // in the log for this item, not settled yet
	step    func(string)            // what it is doing now, for the progress display
	advance func(int)               // parts done, for the progress display
}

// plan writes names to the log before they are sent to the Arr, so they are
// there whatever happens to the Arr, the connection or clonarr after that.
func (rr *renameRunner) plan(events ...LibraryEvent) error {
	if rr.ctx.Err() != nil {
		return errors.New("clonarr is shutting down")
	}
	for i := range events {
		events[i].Source, events[i].RunID, events[i].Note = LibrarySourceClonarr, rr.runID, renameUnsureNote
		rr.planned[events[i].Key] = events[i]
	}
	if rr.record == nil {
		return nil
	}
	if err := rr.record(events); err != nil {
		rr.planned = map[string]LibraryEvent{}
		return fmt.Errorf("nothing was sent to the Arr, because the old names could not be written to clonarr's log: %w", err)
	}
	return nil
}

// settle returns what the log should say about the planned names now: done
// ones are confirmed, unsure ones stay as they are, the rest come out.
func (rr *renameRunner) settle(done, unsure map[string]bool) []LibraryEvent {
	var out []LibraryEvent
	for key, e := range rr.planned {
		switch {
		case done[key]:
			e.Note = ""
			out = append(out, e)
		case !unsure[key]:
			out = append(out, LibraryEvent{Key: key})
		}
	}
	rr.planned = map[string]LibraryEvent{}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// logKey names one planned rename in the log; file 0 is the folder.
func (rr *renameRunner) logKey(item, file int) string {
	return fmt.Sprintf("%s:%d:%d", rr.runID, item, file)
}

func (rr *renameRunner) say(s string) {
	if rr.step != nil {
		rr.step(s)
	}
}

func (rr *renameRunner) moved(n int) {
	if rr.advance != nil {
		rr.advance(n)
	}
}

// pickParts is how many parts (folder, files) one pick counts for progress.
func pickParts(p RenamePick) int {
	n := len(p.Files)
	if p.FolderTo != "" {
		n++
	}
	return n
}

// sleep waits d, or returns false when clonarr shuts down.
func (rr *renameRunner) sleep(d time.Duration) bool {
	if d <= 0 {
		return rr.ctx.Err() == nil
	}
	select {
	case <-rr.ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// renamePollMisses is how many reads in a row may fail while waiting for the
// Arr. The Arr goes on with the command whether or not clonarr can see it, so
// one lost answer must not end the wait.
const renamePollMisses = 5

// waitCommand waits for one command to finish and returns how it ended.
func (rr *renameRunner) waitCommand(id int) (string, error) {
	start := time.Now()
	misses := 0
	for {
		cmd, err := rr.w.GetCommand(id)
		if err != nil {
			if misses++; misses >= renamePollMisses {
				return "", err
			}
			if !rr.sleep(rr.t.Poll) {
				return "", errors.New("clonarr is shutting down")
			}
			continue
		}
		misses = 0
		if cmd.Finished() {
			return cmd.Status, nil
		}
		if time.Since(start) > rr.t.Timeout {
			return "", fmt.Errorf("the Arr's %s command still was not done after %s (see System > Tasks in the Arr)", cmd.Name, rr.t.Timeout)
		}
		if !rr.sleep(rr.t.Poll) {
			return "", errors.New("clonarr is shutting down")
		}
	}
}

// waitIdle waits until no command with the name is queued or running. A
// refresh running during a move can save the old path back, and one still
// running would change the Arr's records while they are compared.
func (rr *renameRunner) waitIdle(name string) error {
	start := time.Now()
	misses := 0
	for {
		cmds, err := rr.w.ListCommands()
		if err != nil {
			if misses++; misses >= renamePollMisses {
				return err
			}
			if !rr.sleep(rr.t.Poll) {
				return errors.New("clonarr is shutting down")
			}
			continue
		}
		misses = 0
		busy := false
		for _, c := range cmds {
			if c.Name == name && !c.Finished() {
				busy = true
				break
			}
		}
		if !busy {
			return nil
		}
		if time.Since(start) > rr.t.Timeout {
			return fmt.Errorf("the Arr's %s command still was not done after %s (see System > Tasks in the Arr)", name, rr.t.Timeout)
		}
		if !rr.sleep(rr.t.Poll) {
			return errors.New("clonarr is shutting down")
		}
	}
}

// refresh asks the Arr to refresh the item and waits for it.
func (rr *renameRunner) refresh(id int) error {
	cmd, err := rr.w.RefreshItem(rr.appType, id)
	if err != nil {
		return err
	}
	status, err := rr.waitCommand(cmd.ID)
	if err != nil {
		return err
	}
	if status != "completed" {
		return fmt.Errorf("the Arr's refresh ended as %q, not completed (see the Arr's logs)", status)
	}
	return nil
}

// item renames one picked item and returns what happened and the library
// events for what was renamed.
func (rr *renameRunner) item(p RenamePick) (item RenameRunItem, events []LibraryEvent) {
	item = RenameRunItem{ID: p.ID, Title: p.Title, Status: RenameRenamed}
	rr.planned = map[string]LibraryEvent{}
	fail := func(err error) (RenameRunItem, []LibraryEvent) {
		item.Status = RenameFailed
		item.Error = err.Error()
		return item, events
	}
	defer func() {
		if r := recover(); r != nil {
			item.Status = RenameFailed
			item.Error = fmt.Sprintf("stopped unexpectedly: %v", r)
		}
	}()

	if _, _, err := rr.w.ItemFolder(rr.appType, p.ID); errors.Is(err, arr.ErrNotFound) {
		item.Status = RenameGone
		item.Notes = append(item.Notes, "deleted from the Arr since the check")
		return item, nil
	} else if err != nil {
		return fail(err)
	}
	// A refresh first, so the checks below see the files as they are now.
	rr.say("Refreshing in the Arr")
	if err := rr.waitIdle(arr.RefreshCommand(rr.appType)); err != nil {
		return fail(err)
	}
	if err := rr.refresh(p.ID); err != nil {
		return fail(err)
	}
	// The Arr's own path strings are what is sent back to it and listed;
	// cleaned copies are only for comparing.
	dir, root, err := rr.w.ItemFolder(rr.appType, p.ID)
	if err != nil {
		return fail(err)
	}

	// Every file in the folder before, so files the Arr renames on its own
	// along with the picked ones (Sonarr does every subtitle in the series)
	// can be logged with their old names. Runs on every way out below.
	before, err := rr.w.FilesUnder(dir, extrasDepth, extrasLimit)
	if err != nil {
		item.Notes = append(item.Notes, "could not list the other files in the folder ("+err.Error()+"), so subtitles and other files the Arr renames along with these are not in the log")
		before = nil
	}
	unsure := false // sent to the Arr, but clonarr could not see how it ended
	if before != nil {
		defer func() {
			// The Arr may still be at it: the folder says nothing yet.
			if unsure || rr.ctx.Err() != nil {
				item.Notes = append(item.Notes, "clonarr could not see whether the Arr renamed subtitles and other files along with these, so those are not in the log")
				return
			}
			extras, notes := rr.extras(before, dir, item)
			item.Extras = extras
			item.Notes = append(item.Notes, notes...)
			for _, x := range extras {
				ev := LibraryEvent{Kind: LibraryEventExtraRename, Source: LibrarySourceClonarr, Item: p.ID, Title: p.Title, From: x.From, To: x.To}
				if x.To == "" {
					ev.Note = "renamed by the Arr; could not tell which new name is this one"
				}
				events = append(events, ev)
			}
		}()
	}

	if p.FolderTo != "" {
		rr.say("Renaming the folder")
		moved, sent, note, err := rr.folder(p, dir, root)
		rr.moved(1)
		if note != "" {
			item.Notes = append(item.Notes, note)
		}
		// A move that happened is recorded even when the check after it
		// failed, so the log has the old name.
		if moved != "" {
			item.Folder = &RenamedName{From: path.Base(cleanDir(dir)), To: path.Base(cleanDir(moved))}
			dir = moved
		}
		unsure = sent
		key := rr.logKey(p.ID, 0)
		if e, ok := rr.planned[key]; ok && moved != "" {
			e.To = moved // where the Arr says it put it
			rr.planned[key] = e
		}
		events = append(events, rr.settle(map[string]bool{key: moved != ""}, map[string]bool{key: sent})...)
		if err != nil {
			return fail(err)
		}
	}

	if len(p.Files) > 0 {
		if len(p.Files) == 1 {
			rr.say("Renaming 1 file")
		} else {
			rr.say(fmt.Sprintf("Renaming %d files", len(p.Files)))
		}
		done, sent, notes, err := rr.files(p, dir)
		item.Notes = append(item.Notes, notes...)
		keys := func(list []RenamedName) map[string]bool {
			out := map[string]bool{}
			for _, f := range list {
				out[rr.logKey(p.ID, f.FileID)] = true
			}
			return out
		}
		unsure = len(sent) > 0
		events = append(events, rr.settle(keys(done), keys(sent))...)
		item.Files = done
		if err != nil {
			return fail(err)
		}
	}

	picked := len(p.Files)
	if p.FolderTo != "" {
		picked++
	}
	got := len(item.Files)
	if item.Folder != nil {
		got++
	}
	if got < picked {
		item.Status = RenameSkipped
	}
	return item, events
}

// renameUnsureNote marks a log line for a rename the Arr accepted while
// clonarr lost sight of it. The old name is kept in case it went through.
const renameUnsureNote = "sent to the Arr, but clonarr could not see whether it was done"

// How far down and how many files the extras listing goes.
const (
	extrasDepth = 3
	extrasLimit = 20000
)

// extras compares the files in the item's folder before and after, and
// returns the ones the Arr renamed that are not among the picked files
// (subtitles and the like). A renamed file keeps its size and date, so old
// and new are paired by folder, size and date; when that is not unique the
// old name is returned with no new name.
func (rr *renameRunner) extras(before []arr.DiskFile, dir string, item RenameRunItem) ([]RenamedName, []string) {
	after, err := rr.w.FilesUnder(dir, extrasDepth, extrasLimit)
	if err != nil {
		return nil, []string{"could not list the files in the folder afterwards (" + err.Error() + "), so subtitles and other files the Arr renamed along with these are not in the log"}
	}
	picked := map[string]bool{}
	for _, f := range item.Files {
		picked[f.From], picked[f.To] = true, true
	}
	rel := func(files []arr.DiskFile, base string) map[string]arr.DiskFile {
		base = strings.TrimSuffix(renamecheck.Slashed(base), "/") + "/"
		out := map[string]arr.DiskFile{}
		for _, f := range files {
			p := renamecheck.Slashed(f.Path)
			if r, ok := strings.CutPrefix(p, base); ok && !picked[r] {
				out[r] = f
			}
		}
		return out
	}
	// The folder may have moved: before is relative to the old folder.
	oldDir := dir
	if item.Folder != nil {
		oldDir = path.Join(path.Dir(renamecheck.Slashed(dir)), item.Folder.From)
	}
	b, a := rel(before, oldDir), rel(after, dir)
	key := func(r string, f arr.DiskFile) string {
		return path.Dir(r) + "\x00" + strconv.FormatInt(f.Size, 10) + "\x00" + f.Modified
	}
	gone, came := map[string][]string{}, map[string][]string{}
	for r, f := range b {
		if _, ok := a[r]; !ok {
			gone[key(r, f)] = append(gone[key(r, f)], r)
		}
	}
	for r, f := range a {
		if _, ok := b[r]; !ok {
			came[key(r, f)] = append(came[key(r, f)], r)
		}
	}
	var out []RenamedName
	var lost []string
	for k, olds := range gone {
		news := came[k]
		sort.Strings(olds)
		switch {
		case len(news) == 0:
			lost = append(lost, olds...)
		case len(olds) == 1 && len(news) == 1:
			out = append(out, RenamedName{From: olds[0], To: news[0]})
		default:
			for _, o := range olds {
				out = append(out, RenamedName{From: o})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	var notes []string
	if len(lost) > 0 {
		sort.Strings(lost)
		notes = append(notes, fmt.Sprintf("%d other file(s) are no longer in the folder under any name: %s", len(lost), strings.Join(lost, ", ")))
	}
	return out, notes
}

// folder renames the item's folder. Returns the new folder path as the Arr
// gives it (empty when nothing was moved; set even with an error when the
// Arr did move it), whether it was sent to the Arr without clonarr seeing
// what came of it, and a note when it was left alone. rawDir and
// rawRoot are the Arr's own strings.
func (rr *renameRunner) folder(p RenamePick, rawDir, rawRoot string) (moved string, sent bool, note string, err error) {
	dir, root := cleanDir(rawDir), cleanDir(rawRoot)
	current := path.Base(dir)
	expected, err := rr.w.ExpectedFolder(rr.appType, p.ID)
	if err != nil {
		return "", false, "", err
	}
	if expected == current {
		return "", false, "the folder already has its new name", nil
	}
	if current != p.FolderFrom || expected != p.FolderTo {
		return "", false, "the folder was left alone: its name or new name changed since the check (" + current + " -> " + expected + "); check again", nil
	}
	if root == "" || path.Dir(dir) != root {
		return "", false, "the folder was left alone: it is not directly inside its root folder", nil
	}
	// Any other folder that is the new one, or would be on a disk that
	// ignores capitals: the Arr would move into it.
	names, err := rr.w.ListFolderNames(rawRoot)
	if err != nil {
		return "", false, "", err
	}
	for _, n := range names {
		if n != current && (n == expected || renamecheck.Fold(n) == renamecheck.Fold(expected)) {
			return "", false, "the folder was left alone: a folder called " + n + " already exists", nil
		}
	}

	if err := rr.waitIdle(arr.RefreshCommand(rr.appType)); err != nil {
		return "", false, "", err
	}
	dbBefore, err := rr.w.TrackedFiles(rr.appType, p.ID)
	if err != nil {
		return "", false, "", err
	}
	diskBefore, err := rr.onDisk(rawDir)
	if err != nil {
		return "", false, "", err
	}
	if err := cannotSee(dbBefore, diskBefore, rawDir); err != nil {
		return "", false, "", err
	}

	if err := rr.plan(LibraryEvent{Kind: LibraryEventFolderRename, Item: p.ID, Title: p.Title, From: rawDir, To: root + "/" + expected, Key: rr.logKey(p.ID, 0)}); err != nil {
		return "", false, "", err
	}
	if err := rr.w.MoveToRoot(rr.appType, p.ID, rawRoot); errors.Is(err, arr.ErrRefused) || errors.Is(err, arr.ErrNotFound) {
		return "", false, "", err
	} else if err != nil {
		return "", true, "", fmt.Errorf("the Arr gave no clear answer when the folder was sent to be moved (look at it in the Arr): %w", err)
	}
	if err := rr.waitIdle(arr.MoveCommand(rr.appType)); err != nil {
		return "", true, "", fmt.Errorf("the folder was sent to be moved, but clonarr lost sight of it (look at it in the Arr): %w", err)
	}
	rr.say("Checking the moved folder")

	rawNew, _, err := rr.w.ItemFolder(rr.appType, p.ID)
	if err != nil {
		return "", true, "", fmt.Errorf("the folder was sent to be moved, but reading it back failed (look at it in the Arr): %w", err)
	}
	newDir := cleanDir(rawNew)
	if newDir == dir {
		return "", false, "", fmt.Errorf("the Arr kept the old folder %s, so the move did not happen (see the Arr's logs)", rawDir)
	}
	// From here on the Arr has the new folder, so it is returned with any error.
	if path.Dir(newDir) != root {
		return rawNew, false, "", fmt.Errorf("the Arr moved the folder to %s, outside its root folder %s", rawNew, rawRoot)
	}
	diskAfter, err := rr.onDisk(rawNew)
	if err != nil {
		return rawNew, false, "", err
	}
	left, err := rr.onDisk(rawDir)
	if err != nil {
		return rawNew, false, "", err
	}
	// A capitals-only change on a disk that ignores capitals: the old name
	// finds the new folder, so nothing was left behind.
	if renamecheck.Fold(newDir) == renamecheck.Fold(dir) && sameSet(left, diskAfter) {
		left = nil
	}
	if len(left) > 0 || !sameSet(diskAfter, diskBefore) {
		msg := "files did not all arrive in " + rawNew + ". Not refreshing, because a refresh would drop the missing ones from the Arr. Move them by hand, then refresh the item in the Arr."
		if len(left) > 0 {
			msg += " Left behind in " + rawDir + ": " + strings.Join(sortedKeys(left), ", ") + "."
		}
		if miss := minus(minus(diskBefore, diskAfter), left); len(miss) > 0 {
			msg += " Missing: " + strings.Join(sortedKeys(miss), ", ") + "."
		}
		return rawNew, false, "", errors.New(msg)
	}

	missingBefore := minus(valueSet(dbBefore), diskBefore)
	if err := rr.checkRecords(p.ID, valueSet(dbBefore), missingBefore); err != nil {
		return rawNew, false, "", err
	}
	return rawNew, false, "", nil
}

// checkRecords makes sure the Arr still has every file it had on record
// (minus those it had on record but were not on disk to begin with),
// refreshing the item once if its records do not match.
func (rr *renameRunner) checkRecords(id int, want, missingBefore map[string]bool) error {
	db, err := rr.w.TrackedFiles(rr.appType, id)
	if err != nil {
		return err
	}
	if !sameSet(valueSet(db), want) {
		if err := rr.refresh(id); err != nil {
			return err
		}
		if db, err = rr.w.TrackedFiles(rr.appType, id); err != nil {
			return err
		}
	}
	if lost := minus(minus(want, missingBefore), valueSet(db)); len(lost) > 0 {
		return fmt.Errorf("the Arr lost track of %d file(s): %s", len(lost), strings.Join(sortedKeys(lost), ", "))
	}
	return nil
}

// files renames the picked files that still need it, as the check showed
// them. Returns what was renamed, what was sent to the Arr without clonarr
// seeing whether it was done, and notes on what was left out.
func (rr *renameRunner) files(p RenamePick, dir string) (done, sent []RenamedName, notes []string, err error) {
	preview, err := rr.w.RenamePreview(rr.appType, p.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	byID := map[int]arr.ArrRenameItem{}
	for _, r := range preview {
		id := r.MovieFileID
		if rr.appType == "sonarr" {
			id = r.EpisodeFileID
		}
		byID[id] = r
	}
	var ids []int
	todo := map[int]RenamedName{}
	for _, f := range p.Files {
		r, ok := byID[f.ID]
		switch {
		case !ok:
			notes = append(notes, path.Base(f.Old)+" was left alone: the Arr no longer lists it to rename (renamed, replaced or deleted since the check)")
		case r.ExistingPath != f.Old || r.NewPath != f.New:
			notes = append(notes, path.Base(f.Old)+" was left alone: its name or new name changed since the check; check again")
		default:
			ids = append(ids, f.ID)
			todo[f.ID] = RenamedName{FileID: f.ID, From: renamecheck.Slashed(r.ExistingPath), To: renamecheck.Slashed(r.NewPath)}
		}
	}
	if len(ids) == 0 {
		return nil, nil, notes, nil
	}

	if err := rr.waitIdle(arr.RefreshCommand(rr.appType)); err != nil {
		return nil, nil, notes, err
	}
	dbBefore, err := rr.w.TrackedFiles(rr.appType, p.ID)
	if err != nil {
		return nil, nil, notes, err
	}
	diskBefore, err := rr.onDisk(dir)
	if err != nil {
		return nil, nil, notes, err
	}
	if err := cannotSee(dbBefore, diskBefore, dir); err != nil {
		return nil, nil, notes, err
	}

	// A new name that is taken is never sent: the Arr refuses it but still
	// ends the command as completed.
	taken := map[string]int{}
	for rel := range diskBefore {
		taken[renamecheck.Fold(rel)]++
	}
	for _, id := range ids {
		n := todo[id]
		if renamecheck.Fold(n.To) != renamecheck.Fold(n.From) {
			taken[renamecheck.Fold(n.To)]++
		}
	}
	free := ids[:0]
	for _, id := range ids {
		if n := todo[id]; taken[renamecheck.Fold(n.To)] > 1 {
			notes = append(notes, path.Base(n.From)+" was left alone: another file has or gets the name "+path.Base(n.To))
			delete(todo, id)
			continue
		}
		free = append(free, id)
	}
	if ids = free; len(ids) == 0 {
		return nil, nil, notes, nil
	}

	var plan []LibraryEvent
	for _, id := range ids {
		n := todo[id]
		sent = append(sent, n)
		plan = append(plan, LibraryEvent{Kind: LibraryEventRename, Item: p.ID, Title: p.Title, From: n.From, To: n.To, Key: rr.logKey(p.ID, id)})
	}
	if err := rr.plan(plan...); err != nil {
		return nil, nil, notes, err
	}
	cmd, err := rr.w.RenameFiles(rr.appType, p.ID, ids)
	if errors.Is(err, arr.ErrRefused) || errors.Is(err, arr.ErrNotFound) {
		return nil, nil, notes, err
	}
	if err != nil {
		return nil, sent, notes, fmt.Errorf("the Arr gave no clear answer when the files were sent to be renamed (look at them in the Arr): %w", err)
	}
	status, err := rr.waitCommand(cmd.ID)
	if err != nil {
		return nil, sent, notes, fmt.Errorf("the files were sent to be renamed, but clonarr lost sight of it (look at them in the Arr): %w", err)
	}
	rr.say("Checking the renamed files")

	diskAfter, err := rr.onDisk(dir)
	if err != nil {
		return nil, sent, notes, fmt.Errorf("the files were sent to be renamed, but listing them afterwards failed (look at them in the Arr): %w", err)
	}
	// What is on disk under its new name was renamed, whatever the checks
	// below find: it is returned with any error so the log has it.
	for _, id := range ids {
		if n := todo[id]; diskAfter[n.To] && (n.From == n.To || !diskAfter[n.From]) {
			done = append(done, n)
		}
	}
	olds := map[string]bool{}
	var missing, notRenamed []string
	sent = nil // now seen, except those under neither name
	for _, id := range ids {
		n := todo[id]
		olds[n.From] = true
		switch {
		case !diskAfter[n.From] && !diskAfter[n.To]:
			missing = append(missing, n.From)
			sent = append(sent, n)
		case diskAfter[n.From] && n.From != n.To:
			notRenamed = append(notRenamed, n.From)
		}
	}
	missing = append(missing, sortedKeys(minus(minus(diskBefore, olds), diskAfter))...)
	if len(missing) > 0 {
		return done, sent, notes, fmt.Errorf("%d file(s) are gone from %s. Not refreshing, because a refresh would drop them from the Arr: %s", len(missing), dir, strings.Join(missing, ", "))
	}
	if len(notRenamed) > 0 || status != "completed" {
		return done, nil, notes, fmt.Errorf("the Arr's rename ended as %q and %d file(s) were not renamed (see the Arr's logs): %s", status, len(notRenamed), strings.Join(notRenamed, ", "))
	}

	want := map[string]bool{}
	for id, rel := range dbBefore {
		rel = renamecheck.Slashed(rel)
		if n, ok := todo[id]; ok {
			rel = n.To
		}
		want[rel] = true
	}
	if err := rr.checkRecords(p.ID, want, minus(want, diskAfter)); err != nil {
		return done, nil, notes, err
	}
	return done, nil, notes, nil
}

// cannotSee stops an item when the Arr has files on record but sees none on
// disk: a missing mount or a path the Arr cannot read. Every before/after
// check would then compare nothing and pass.
func cannotSee(db map[int]string, disk map[string]bool, dir string) error {
	if len(db) > 0 && len(disk) == 0 {
		return fmt.Errorf("the Arr has %d file(s) on record in %s but sees none on disk (is the folder reachable from the Arr?). Left alone", len(db), dir)
	}
	return nil
}

// onDisk lists the video files under dir as a set of relative paths.
func (rr *renameRunner) onDisk(dir string) (map[string]bool, error) {
	list, err := rr.w.MediaFilesOnDisk(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, f := range list {
		out[renamecheck.Slashed(f)] = true
	}
	return out, nil
}

func valueSet(m map[int]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for _, v := range m {
		out[renamecheck.Slashed(v)] = true
	}
	return out
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// minus returns the members of a that are not in b.
func minus(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		if !b[k] {
			out[k] = true
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
