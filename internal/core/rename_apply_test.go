package core

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"clonarr/internal/arr"
)

// fakeArr keeps a tiny library on a pretend disk and behaves like Radarr or
// Sonarr for the calls a rename run makes.
type fakeArr struct {
	mu       sync.Mutex
	app      string
	paths    map[int]string             // item -> folder
	roots    map[int]string             // item -> root folder
	expected map[int]string             // item -> folder name the naming gives
	db       map[int]map[int]string     // item -> file id -> relative path (the Arr's records)
	newName  map[int]map[int]string     // item -> file id -> relative path the naming gives
	disk     map[string]map[string]bool // folder -> relative paths on disk
	cmds     map[int]*arr.ArrCommand
	nextCmd  int

	// Faults.
	moveDrops  string // a file the folder move loses
	renameNoop bool   // RenameFiles does nothing on disk
	hideDisk   bool   // the Arr sees no files on disk (mount down)
	sendErr    error  // RenameFiles and MoveToRoot do the work, then answer with this
	refuse     bool   // RenameFiles and MoveToRoot do nothing and are refused
	pollFails  int    // how many GetCommand calls fail once files were renamed
	// Other files on disk (subtitles): folder -> relative path -> size.
	extras map[string]map[string]int64
	// Extras the Arr renames on any RenameFiles, like Sonarr does for the
	// whole series: old relative path -> new.
	alsoRenames map[string]string
	refreshes   int
	moves       []int
	renamed     map[int][]int
}

func newFakeArr(app string) *fakeArr {
	return &fakeArr{app: app, paths: map[int]string{}, roots: map[int]string{}, expected: map[int]string{},
		db: map[int]map[int]string{}, newName: map[int]map[int]string{}, disk: map[string]map[string]bool{},
		cmds: map[int]*arr.ArrCommand{}, renamed: map[int][]int{}, extras: map[string]map[string]int64{}}
}

// add puts an item with its files on disk; files maps file id to [now, new].
func (f *fakeArr) add(id int, root, folder, expected string, files map[int][2]string) {
	dir := root + "/" + folder
	f.paths[id], f.roots[id], f.expected[id] = dir, root, expected
	f.db[id], f.newName[id] = map[int]string{}, map[int]string{}
	f.disk[dir] = map[string]bool{}
	for fid, n := range files {
		f.db[id][fid] = n[0]
		f.newName[id][fid] = n[1]
		f.disk[dir][n[0]] = true
	}
}

func (f *fakeArr) cmd(name string) *arr.ArrCommand {
	f.nextCmd++
	c := &arr.ArrCommand{ID: f.nextCmd, Name: name, Status: "completed"}
	f.cmds[c.ID] = c
	return c
}

func (f *fakeArr) ExpectedFolder(_ string, id int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.expected[id], nil
}

func (f *fakeArr) RenamePreview(_ string, id int) ([]arr.ArrRenameItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []arr.ArrRenameItem
	for fid, rel := range f.db[id] {
		if n := f.newName[id][fid]; n != rel {
			r := arr.ArrRenameItem{ExistingPath: rel, NewPath: n}
			if f.app == "sonarr" {
				r.EpisodeFileID = fid
			} else {
				r.MovieFileID = fid
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeArr) ListFolderNames(dir string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for d := range f.disk {
		if path.Dir(d) == dir {
			out = append(out, path.Base(d))
		}
	}
	return out, nil
}

func (f *fakeArr) ItemFolder(_ string, id int) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.paths[id]
	if !ok {
		return "", "", arr.ErrNotFound
	}
	return p, f.roots[id], nil
}

func (f *fakeArr) TrackedFiles(_ string, id int) (map[int]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int]string{}
	for k, v := range f.db[id] {
		out[k] = v
	}
	return out, nil
}

func (f *fakeArr) MediaFilesOnDisk(dir string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	if f.hideDisk {
		return out, nil
	}
	for rel := range f.disk[dir] {
		out = append(out, rel)
	}
	return out, nil
}

func (f *fakeArr) ListCommands() ([]arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []arr.ArrCommand
	for _, c := range f.cmds {
		out = append(out, *c)
	}
	return out, nil
}

func (f *fakeArr) GetCommand(id int) (*arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *f.cmds[id]
	if c.Name == "RenameFiles" && f.pollFails > 0 {
		f.pollFails--
		return nil, errors.New("timeout")
	}
	return &c, nil
}

func (f *fakeArr) RefreshItem(_ string, id int) (*arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshes++
	return f.cmd("RefreshMovie"), nil
}

func (f *fakeArr) RenameFiles(_ string, id int, ids []int) (*arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renamed[id] = append(f.renamed[id], ids...)
	if f.refuse {
		return nil, arr.ErrRefused
	}
	if !f.renameNoop {
		dir := f.paths[id]
		for _, fid := range ids {
			old, n := f.db[id][fid], f.newName[id][fid]
			delete(f.disk[dir], old)
			f.disk[dir][n] = true
			f.db[id][fid] = n
			// A subtitle named after the video follows it.
			ob, nb := strings.TrimSuffix(old, path.Ext(old)), strings.TrimSuffix(n, path.Ext(n))
			for x, sz := range f.extras[dir] {
				if rest, ok := strings.CutPrefix(x, ob+"."); ok {
					delete(f.extras[dir], x)
					f.extras[dir][nb+"."+rest] = sz
				}
			}
		}
		for o, n := range f.alsoRenames {
			if sz, ok := f.extras[dir][o]; ok {
				delete(f.extras[dir], o)
				f.extras[dir][n] = sz
			}
		}
	}
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	return f.cmd("RenameFiles"), nil
}

func (f *fakeArr) MoveToRoot(_ string, id int, root string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, id)
	if f.refuse {
		return arr.ErrRefused
	}
	old := f.paths[id]
	dir := root + "/" + f.expected[id]
	files := f.disk[old]
	delete(f.disk, old)
	if f.moveDrops != "" {
		delete(files, f.moveDrops)
	}
	f.disk[dir] = files
	if x, ok := f.extras[old]; ok {
		delete(f.extras, old)
		f.extras[dir] = x
	}
	f.paths[id] = dir
	f.cmd("BulkMoveMovie")
	return f.sendErr
}

func (f *fakeArr) FilesUnder(dir string, _, _ int) ([]arr.DiskFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []arr.DiskFile
	for rel := range f.disk[dir] {
		out = append(out, arr.DiskFile{Path: dir + "/" + rel, Size: 1000, Modified: "m"})
	}
	for rel, sz := range f.extras[dir] {
		out = append(out, arr.DiskFile{Path: dir + "/" + rel, Size: sz, Modified: "e"})
	}
	return out, nil
}

func fastScanner() *RenameScanner {
	rs := NewRenameScanner()
	rs.Timing = RenameRunTiming{Poll: time.Millisecond, Timeout: time.Second, Pause: 0}
	return rs
}

func waitRun(t *testing.T, rs *RenameScanner, id string) *RenameRun {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r := rs.GetRun(id); r != nil && !r.Running {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return nil
}

func TestRenameRunFolderAndFiles(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/movies", "Film (2001) {imdb-tt1}", "Film (2001) {tmdb-1}", map[int][2]string{
		10: {"Film.2001.mkv", "Film (2001) {tmdb-1}.mkv"},
		11: {"Film.2001.part2.mkv", "Film (2001) {tmdb-1} - pt2.mkv"},
	})
	var mu sync.Mutex
	var events []LibraryEvent
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "Film", FolderFrom: "Film (2001) {imdb-tt1}", FolderTo: "Film (2001) {tmdb-1}",
		Files: []RenamePickFile{{ID: 10, Old: "Film.2001.mkv", New: "Film (2001) {tmdb-1}.mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, func(e []LibraryEvent) error {
		mu.Lock()
		events = putEvents(events, e, time.Now())
		mu.Unlock()
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if run.Stopped != "" || len(run.Items) != 1 {
		t.Fatalf("run: %+v", run)
	}
	it := run.Items[0]
	if it.Status != RenameRenamed || it.Folder == nil || it.Folder.To != "Film (2001) {tmdb-1}" || len(it.Files) != 1 {
		t.Fatalf("item: %+v", it)
	}
	// Only the picked file was renamed; the other keeps its name.
	if got := f.renamed[1]; len(got) != 1 || got[0] != 10 {
		t.Errorf("RenameFiles got %v, want only 10", got)
	}
	if !f.disk["/movies/Film (2001) {tmdb-1}"]["Film.2001.part2.mkv"] {
		t.Error("the file that was not picked must keep its name")
	}
	if len(events) != 2 || events[0].Kind != LibraryEventFolderRename || events[1].Kind != LibraryEventRename || events[0].RunID != run.ID {
		t.Errorf("events: %+v", events)
	}
}

func TestRenameRunChangedSinceCheck(t *testing.T) {
	f := newFakeArr("sonarr")
	f.add(1, "/tv", "Show", "Show (2020)", map[int][2]string{
		10: {"Season 01/Show.S01E01.mkv", "Season 01/Show - S01E01 - Pilot.mkv"},
		11: {"Season 01/Show.S01E02.mkv", "Season 01/Show - S01E02 - Second.mkv"},
	})
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "Show", FolderFrom: "Show", FolderTo: "Show (2019)", // the naming now says 2020
		Files: []RenamePickFile{
			{ID: 10, Old: "Season 01/Show.S01E01.mkv", New: "Season 01/Show - S01E01 - TBA.mkv"}, // new name changed
			{ID: 11, Old: "Season 01/Show.S01E02.mkv", New: "Season 01/Show - S01E02 - Second.mkv"},
		}}}
	if _, err := rs.StartRun(context.Background(), "s", "sonarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	it := waitRun(t, rs, "s").Items[0]
	if it.Status != RenameSkipped || it.Folder != nil || len(it.Files) != 1 || it.Files[0].FileID != 11 {
		t.Fatalf("item: %+v", it)
	}
	if len(f.moves) != 0 {
		t.Error("a folder whose new name changed must not be moved")
	}
	if !strings.Contains(strings.Join(it.Notes, "|"), "changed since the check") {
		t.Errorf("notes: %v", it.Notes)
	}
}

func TestRenameRunStopsOnLostFile(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	f.add(2, "/m", "B", "B (2002)", map[int][2]string{20: {"b.mkv", "B (2002).mkv"}})
	f.moveDrops = "a.mkv"
	rs := fastScanner()
	picks := []RenamePick{
		{ID: 1, Title: "A", FolderFrom: "A", FolderTo: "A (2001)"},
		{ID: 2, Title: "B", FolderFrom: "B", FolderTo: "B (2002)"},
	}
	var mu sync.Mutex
	var logged []LibraryEvent
	record := func(ev []LibraryEvent) error {
		mu.Lock()
		logged = putEvents(logged, ev, time.Now())
		mu.Unlock()
		return nil
	}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, record, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if len(run.Items) != 1 || run.Items[0].Status != RenameFailed || !strings.Contains(run.Stopped, "Missing: a.mkv") {
		t.Fatalf("run: %+v", run)
	}
	if len(f.moves) != 1 {
		t.Error("the run must stop before the next item")
	}
	// The folder did move, so it is in the result and the log with its old name.
	mu.Lock()
	defer mu.Unlock()
	if run.Items[0].Folder == nil || len(logged) != 1 || logged[0].From != "/m/A" || logged[0].To != "/m/A (2001)" {
		t.Fatalf("a move that happened must be logged: item %+v, log %+v", run.Items[0], logged)
	}
}

func TestRenameRunArrCannotSeeDisk(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	f.hideDisk = true
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "A", FolderFrom: "A", FolderTo: "A (2001)", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if run.Items[0].Status != RenameFailed || !strings.Contains(run.Items[0].Error, "sees none on disk") || len(f.moves) != 0 || len(f.renamed) != 0 {
		t.Fatalf("nothing may be moved when the Arr cannot see the files: %+v moves %v", run, f.moves)
	}
}

func TestRenameRunFolderTakenIgnoringCapitals(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "Amelie", "Amélie (2001)", map[int][2]string{10: {"a.mkv", "a.mkv"}})
	f.disk["/m/AMÉLIE (2001)"] = map[string]bool{} // the same name on a disk that ignores capitals
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "A", FolderFrom: "Amelie", FolderTo: "Amélie (2001)"}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if len(f.moves) != 0 || run.Items[0].Status != RenameSkipped || !strings.Contains(strings.Join(run.Items[0].Notes, " "), "already exists") {
		t.Fatalf("run: %+v", run)
	}
}

func TestRenameRunFileNotRenamed(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A (2001)", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	f.renameNoop = true
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "A", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if run.Items[0].Status != RenameFailed || !strings.Contains(run.Items[0].Error, "not renamed") {
		t.Fatalf("run: %+v", run)
	}
}

func TestRenameRunGoneAndBlocked(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(2, "/m", "B", "B (2002)", map[int][2]string{20: {"b.mkv", "b.mkv"}})
	f.disk["/m/B (2002)"] = map[string]bool{} // the new folder name is taken on disk
	f.add(3, "/m/sub", "C", "C (2003)", map[int][2]string{30: {"c.mkv", "c.mkv"}})
	f.roots[3] = "/m" // not directly inside its root folder
	rs := fastScanner()
	picks := []RenamePick{
		{ID: 1, Title: "Gone", FolderFrom: "X", FolderTo: "Y"},
		{ID: 2, Title: "B", FolderFrom: "B", FolderTo: "B (2002)"},
		{ID: 3, Title: "C", FolderFrom: "C", FolderTo: "C (2003)"},
	}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if len(run.Items) != 3 || run.Items[0].Status != RenameGone || run.Items[1].Status != RenameSkipped || run.Items[2].Status != RenameSkipped {
		t.Fatalf("run: %+v", run)
	}
	if !strings.Contains(run.Items[1].Notes[0], "already exists") || !strings.Contains(run.Items[2].Notes[0], "not directly inside") {
		t.Errorf("notes: %v / %v", run.Items[1].Notes, run.Items[2].Notes)
	}
	if len(f.moves) != 0 {
		t.Error("nothing may be moved")
	}
}

func TestRenameRunValidationAndBusy(t *testing.T) {
	rs := fastScanner()
	f := newFakeArr("radarr")
	for _, picks := range [][]RenamePick{
		nil,
		{{ID: 1}},
		{{ID: 1, FolderFrom: "a"}},
		{{ID: 1, FolderFrom: "a", FolderTo: "b"}, {ID: 1, FolderFrom: "a", FolderTo: "b"}},
		make([]RenamePick, RenameRunMaxItems+1),
	} {
		if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err == nil {
			t.Errorf("picks %v should be refused", picks)
		}
	}

	// A scan in progress blocks a run, and a run blocks a scan.
	block := make(chan struct{})
	reader := &fakeRenameReader{movies: []arr.ArrMovie{{ID: 1, Path: "/m/a", RootFolderPath: "/m"}}, folders: map[int]string{1: "a"}, block: block}
	if _, err := rs.Start(context.Background(), "r", "radarr", reader, RenameScanOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	f.add(1, "/m", "a", "b", nil)
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, []RenamePick{{ID: 1, FolderFrom: "a", FolderTo: "b"}}, nil, nil); !errors.Is(err, ErrRenameBusy) {
		t.Errorf("run during a scan: %v", err)
	}
	close(block)
	waitScan(t, rs, "r")

	slow := fastScanner()
	slow.Timing.Pause = time.Hour
	g := newFakeArr("radarr")
	g.add(1, "/m", "a", "b", nil)
	g.add(2, "/m", "c", "d", nil)
	if _, err := slow.StartRun(context.Background(), "x", "radarr", g, []RenamePick{{ID: 1, FolderFrom: "a", FolderTo: "b"}, {ID: 2, FolderFrom: "c", FolderTo: "d"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := slow.Start(context.Background(), "x", "radarr", reader, RenameScanOptions{}, nil); !errors.Is(err, ErrRenameBusy) {
		t.Errorf("scan during a run: %v", err)
	}
	// Stop takes effect between items: the first is done, the second not.
	deadline := time.Now().Add(2 * time.Second)
	for slow.GetRun("x").Done < 1 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !slow.StopRun("x") {
		t.Fatal("stop")
	}
	_ = waitRun(t, slow, "x")
	run := slow.GetRun("x")
	if run.Done != 1 || !run.Cancelled || len(g.moves) != 1 {
		t.Errorf("stopped run: %+v moves %v", run, g.moves)
	}
}

func TestRenameRunCountsParts(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}, 11: {"b.mkv", "B.mkv"}})
	f.add(2, "/m", "C (2002)", "C (2002)", map[int][2]string{20: {"c.mkv", "C (2002).mkv"}})
	rs := fastScanner()
	picks := []RenamePick{
		{ID: 1, Title: "A", FolderFrom: "A", FolderTo: "A (2001)", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}, {ID: 11, Old: "b.mkv", New: "B.mkv"}}},
		{ID: 2, Title: "C", Files: []RenamePickFile{{ID: 20, Old: "c.mkv", New: "C (2002).mkv"}}},
	}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, nil, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if run.Parts != 4 || run.PartsDone != 4 || run.Step != "" {
		t.Fatalf("parts %d done %d step %q", run.Parts, run.PartsDone, run.Step)
	}
}

func TestRenameRunLogsExtras(t *testing.T) {
	f := newFakeArr("sonarr")
	f.add(1, "/tv", "Show", "Show (2020)", map[int][2]string{
		10: {"Season 01/s01e01.mkv", "Season 01/Show - S01E01.mkv"},
		11: {"Season 01/s01e02.mkv", "Season 01/Show - S01E02.mkv"},
	})
	f.extras["/tv/Show"] = map[string]int64{
		"Season 01/s01e01.no.srt":    11, // follows the picked file
		"Season 01/old-e02.en.srt":   12, // renamed by the Arr although e02 was not picked
		"Season 01/a.en.srt":         13, // two with the same size and date: cannot pair
		"Season 01/b.en.srt":         13,
		"Season 01/untouched.en.srt": 14,
	}
	f.alsoRenames = map[string]string{
		"Season 01/old-e02.en.srt": "Season 01/s01e02.en.srt",
		"Season 01/a.en.srt":       "Season 01/x.en.srt",
		"Season 01/b.en.srt":       "Season 01/y.en.srt",
	}
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "Show", FolderFrom: "Show", FolderTo: "Show (2020)",
		Files: []RenamePickFile{{ID: 10, Old: "Season 01/s01e01.mkv", New: "Season 01/Show - S01E01.mkv"}}}}
	var mu sync.Mutex
	var logged []LibraryEvent
	record := func(ev []LibraryEvent) error {
		mu.Lock()
		logged = putEvents(logged, ev, time.Now())
		mu.Unlock()
		return nil
	}
	if _, err := rs.StartRun(context.Background(), "s", "sonarr", f, picks, record, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "s")
	it := run.Items[0]
	if it.Status != RenameRenamed {
		t.Fatalf("item: %+v", it)
	}
	want := map[string]string{
		"Season 01/s01e01.no.srt":  "Season 01/Show - S01E01.no.srt",
		"Season 01/old-e02.en.srt": "Season 01/s01e02.en.srt",
		"Season 01/a.en.srt":       "",
		"Season 01/b.en.srt":       "",
	}
	if len(it.Extras) != len(want) {
		t.Fatalf("extras: %+v", it.Extras)
	}
	for _, x := range it.Extras {
		if to, ok := want[x.From]; !ok || to != x.To {
			t.Errorf("extra %s -> %q, want %q", x.From, x.To, to)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, e := range logged {
		if e.Kind == LibraryEventExtraRename {
			n++
		}
	}
	if n != 4 {
		t.Errorf("logged %d extra renames, want 4: %+v", n, logged)
	}
}

// A new name another file has, or that two picked files would share, is
// never sent and never logged as done.
func TestRenameRunNameTaken(t *testing.T) {
	f := newFakeArr("sonarr")
	f.add(1, "/tv", "Show", "Show", map[int][2]string{
		2: {"b.mkv", "X.mkv"}, 3: {"x.mkv", "x.mkv"},
		4: {"c.mkv", "Y.mkv"}, 5: {"d.mkv", "Y.mkv"},
		6: {"e.mkv", "E.mkv"},
	})
	var events []LibraryEvent
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "Show", Files: []RenamePickFile{
		{ID: 2, Old: "b.mkv", New: "X.mkv"}, {ID: 4, Old: "c.mkv", New: "Y.mkv"}, {ID: 5, Old: "d.mkv", New: "Y.mkv"}, {ID: 6, Old: "e.mkv", New: "E.mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "s", "sonarr", f, picks, func(e []LibraryEvent) error { events = putEvents(events, e, time.Now()); return nil }, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "s")
	if it := run.Items[0]; it.Status != RenameSkipped || len(it.Files) != 1 || len(it.Notes) != 3 {
		t.Errorf("item: %+v", it)
	}
	if got := f.renamed[1]; len(got) != 1 || got[0] != 6 {
		t.Errorf("sent to the Arr: %v, want only file 6", got)
	}
	if len(events) != 1 || events[0].To != "E.mkv" {
		t.Errorf("events: %+v", events)
	}
}

// One lost answer while the Arr renames does not end the wait; when the Arr
// stays away, the old names are in the log, marked as not confirmed.
func TestRenameRunLosesSightOfTheArr(t *testing.T) {
	for _, tc := range []struct {
		fails  int
		status string
		note   string
	}{{2, RenameRenamed, ""}, {100, RenameFailed, renameUnsureNote}} {
		f := newFakeArr("radarr")
		f.add(1, "/m", "A (2001)", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
		f.pollFails = tc.fails
		var events []LibraryEvent
		rs := fastScanner()
		picks := []RenamePick{{ID: 1, Title: "A", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}}}
		if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, func(e []LibraryEvent) error { events = putEvents(events, e, time.Now()); return nil }, nil); err != nil {
			t.Fatal(err)
		}
		run := waitRun(t, rs, "r")
		if run.Items[0].Status != tc.status {
			t.Errorf("%d failed polls: %+v", tc.fails, run.Items[0])
		}
		if len(events) != 1 || events[0].From != "a.mkv" || events[0].Note != tc.note {
			t.Errorf("%d failed polls: events %+v", tc.fails, events)
		}
	}
}

// The log has the only copy of the old names: when it cannot be written,
// nothing more is renamed.
func TestRenameRunStopsWhenTheLogFails(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A (2001)", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	f.add(2, "/m", "B (2001)", "B (2001)", map[int][2]string{20: {"b.mkv", "B (2001).mkv"}})
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "A", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}},
		{ID: 2, Title: "B", Files: []RenamePickFile{{ID: 20, Old: "b.mkv", New: "B (2001).mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, func([]LibraryEvent) error { return errors.New("disk full") }, nil); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, rs, "r")
	if !strings.Contains(run.Stopped, "disk full") || len(f.renamed) != 0 {
		t.Errorf("stopped=%q, sent to the Arr: %v", run.Stopped, f.renamed)
	}
}

// No clear answer to the request itself: the Arr may have done it, so the
// old names stay in the log as not confirmed. A clear no takes them out.
func TestRenameRunUnclearAnswer(t *testing.T) {
	file := []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}
	for _, tc := range []struct {
		name    string
		pick    RenamePick
		refuse  bool
		sendErr error
		events  int
	}{
		{"files, timeout", RenamePick{ID: 1, Title: "A", Files: file}, false, errors.New("timeout"), 1},
		{"folder, timeout", RenamePick{ID: 1, Title: "A", FolderFrom: "old", FolderTo: "A (2001)"}, false, errors.New("timeout"), 1},
		{"files, refused", RenamePick{ID: 1, Title: "A", Files: file}, true, nil, 0},
		{"folder, refused", RenamePick{ID: 1, Title: "A", FolderFrom: "old", FolderTo: "A (2001)"}, true, nil, 0},
	} {
		f := newFakeArr("radarr")
		folder := "A (2001)"
		if tc.pick.FolderFrom != "" {
			folder = "old"
		}
		f.add(1, "/m", folder, "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
		f.refuse, f.sendErr = tc.refuse, tc.sendErr
		var events []LibraryEvent
		rs := fastScanner()
		if _, err := rs.StartRun(context.Background(), "r", "radarr", f, []RenamePick{tc.pick}, func(e []LibraryEvent) error { events = putEvents(events, e, time.Now()); return nil }, nil); err != nil {
			t.Fatal(err)
		}
		run := waitRun(t, rs, "r")
		if run.Items[0].Status != RenameFailed {
			t.Errorf("%s: %+v", tc.name, run.Items[0])
		}
		if len(events) != tc.events || (tc.events == 1 && (events[0].Note != renameUnsureNote || events[0].From == "" || events[0].RunID == "")) {
			t.Errorf("%s: events %+v", tc.name, events)
		}
	}
}

// The old names are in the log before the Arr is asked, so a clonarr that is
// killed in the middle still has them.
func TestRenameRunLogsBeforeSending(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "old", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	var events []LibraryEvent
	early := true
	rs := fastScanner()
	picks := []RenamePick{{ID: 1, Title: "A", FolderFrom: "old", FolderTo: "A (2001)", Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}}}
	if _, err := rs.StartRun(context.Background(), "r", "radarr", f, picks, func(e []LibraryEvent) error {
		f.mu.Lock()
		for _, x := range e {
			if x.Note == renameUnsureNote && ((x.Kind == LibraryEventRename && len(f.renamed) > 0) || (x.Kind == LibraryEventFolderRename && len(f.moves) > 0)) {
				early = false
			}
		}
		f.mu.Unlock()
		events = putEvents(events, e, time.Now())
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, rs, "r"); run.Items[0].Status != RenameRenamed || !early {
		t.Errorf("item %+v, logged first: %v", run.Items[0], early)
	}
	if len(events) != 2 || events[0].Note != "" || events[1].Note != "" {
		t.Errorf("events not settled: %+v", events)
	}
}

// Nothing is sent to the Arr once clonarr is shutting down.
func TestRenameNothingSentWhenShuttingDown(t *testing.T) {
	f := newFakeArr("radarr")
	f.add(1, "/m", "A (2001)", "A (2001)", map[int][2]string{10: {"a.mkv", "A (2001).mkv"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rr := &renameRunner{appType: "radarr", w: f, t: fastScanner().Timing, ctx: ctx, planned: map[string]LibraryEvent{}}
	if _, _, _, err := rr.files(RenamePick{ID: 1, Files: []RenamePickFile{{ID: 10, Old: "a.mkv", New: "A (2001).mkv"}}}, "/m/A (2001)"); err == nil || len(f.renamed) != 0 {
		t.Errorf("err=%v, sent %v", err, f.renamed)
	}
}
