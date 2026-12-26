package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"clonarr/internal/arr"
)

// fakeUpgradeArr is an in-memory Radarr or Sonarr for runs: it keeps tags,
// answers searches with commands whose outcome the test sets, and adds
// history records a search "grabs".
type fakeUpgradeArr struct {
	mu       sync.Mutex
	health   []arr.ArrHealth
	appType  string
	movies   []arr.ArrMovie
	series   []arr.ArrSeries
	tags     []arr.ArrTag
	nextTag  int
	profiles []arr.ArrQualityProfile
	queue    []arr.ArrQueueRecord
	busy     []arr.ArrCommand
	wanted   []arr.ArrWantedRecord
	episodes map[int][]arr.ArrEpisode

	// outcome per item id: "completed" (default), "failed", "running".
	outcome map[int]string
	// grab per item id: the release a search of it grabs.
	grab    map[int]string
	history []arr.ArrHistoryRecord

	cmds     map[int]*arr.ArrCommand
	cmdItem  map[int]int
	nextCmd  int
	searched []arr.SearchCommand
	calls    []string // start:<cmd id> and get:<cmd id>, in order
	edits    []string
	getErr   error
	// historyErr, if set, is what a history read answers.
	historyErr error
	onStart    func()        // called by StartSearch, locked
	startErr   error         // StartSearch answers this
	startTakes bool          // but takes the search all the same
	filesErr   map[int]error // ListMovieFiles, per movie id
	onGet      func()        // called by GetCommand
}

func newFakeUpgradeArr(appType string, titles ...string) *fakeUpgradeArr {
	f := &fakeUpgradeArr{appType: appType, nextTag: 100, nextCmd: 1, outcome: map[int]string{}, grab: map[int]string{},
		cmds: map[int]*arr.ArrCommand{}, cmdItem: map[int]int{}, episodes: map[int][]arr.ArrEpisode{},
		profiles: []arr.ArrQualityProfile{{ID: 1, UpgradeAllowed: true}}}
	for i, t := range titles {
		id := i + 1
		if appType == "radarr" {
			f.movies = append(f.movies, arr.ArrMovie{ID: id, Title: t, Monitored: true, HasFile: true, QualityProfileID: 1, Tags: []int{}})
		} else {
			f.series = append(f.series, arr.ArrSeries{ID: id, Title: t, Monitored: true, QualityProfileID: 1, Tags: []int{},
				Statistics: &arr.ArrSeriesStats{EpisodeFileCount: 1}})
		}
	}
	return f
}

func (f *fakeUpgradeArr) ListMovies() ([]arr.ArrMovie, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]arr.ArrMovie, len(f.movies))
	for i, m := range f.movies {
		m.Tags = append([]int{}, m.Tags...)
		out[i] = m
	}
	return out, nil
}
func (f *fakeUpgradeArr) ListSeries() ([]arr.ArrSeries, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]arr.ArrSeries, len(f.series))
	for i, s := range f.series {
		s.Tags = append([]int{}, s.Tags...)
		out[i] = s
	}
	return out, nil
}
func (f *fakeUpgradeArr) ListTags() ([]arr.ArrTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]arr.ArrTag{}, f.tags...), nil
}
func (f *fakeUpgradeArr) ListProfiles() ([]arr.ArrQualityProfile, error) { return f.profiles, nil }
func (f *fakeUpgradeArr) ListWanted(list string, mon bool) ([]arr.ArrWantedRecord, error) {
	if !mon {
		return nil, nil
	}
	return f.wanted, nil
}
func (f *fakeUpgradeArr) ListQueue() ([]arr.ArrQueueRecord, error) { return f.queue, nil }
func (f *fakeUpgradeArr) ListCommands() ([]arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]arr.ArrCommand(nil), f.busy...)
	for _, c := range f.cmds {
		if c.Finished() {
			out = append(out, *c)
		}
	}
	return out, nil
}
func (f *fakeUpgradeArr) ListHealth() ([]arr.ArrHealth, error) { return f.health, nil }
func (f *fakeUpgradeArr) ListMovieFiles(ids []int) ([]arr.ArrMovieFile, error) {
	var out []arr.ArrMovieFile
	for _, id := range ids {
		if err := f.filesErr[id]; err != nil {
			return nil, err
		}
		out = append(out, arr.ArrMovieFile{ID: id * 10, MovieID: id, RelativePath: fmt.Sprintf("Old.%d.mkv", id),
			SceneName: fmt.Sprintf("Old.Release.%d-GRP", id), CustomFormatScore: -8200,
			Quality:       &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}},
			CustomFormats: []arr.ArrCFRef{{Name: "WiTH AD"}}})
	}
	return out, nil
}
func (f *fakeUpgradeArr) ListEpisodeFiles(id int) ([]arr.ArrEpisodeFile, error) {
	return []arr.ArrEpisodeFile{{ID: id * 10, SeriesID: id, RelativePath: "Season 01/Old.S01E01.mkv", CustomFormatScore: -8200,
		Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}}}}, nil
}
func (f *fakeUpgradeArr) ListEpisodes(id int) ([]arr.ArrEpisode, error) {
	if eps, ok := f.episodes[id]; ok {
		return eps, nil
	}
	return []arr.ArrEpisode{{ID: id * 100, SeriesID: id, SeasonNumber: 1, EpisodeNumber: 1, EpisodeFileID: id * 10}}, nil
}
func (f *fakeUpgradeArr) CreateTag(label string) (*arr.ArrTag, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextTag++
	t := arr.ArrTag{ID: f.nextTag, Label: label}
	f.tags = append(f.tags, t)
	return &t, nil
}
func (f *fakeUpgradeArr) EditTag(appType string, ids []int, tagID int, add bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits = append(f.edits, fmt.Sprintf("%v %v %d", add, ids, tagID))
	set := map[int]bool{}
	for _, id := range ids {
		set[id] = true
	}
	edit := func(tags []int) []int {
		out := []int{}
		for _, t := range tags {
			if t != tagID {
				out = append(out, t)
			}
		}
		if add {
			out = append(out, tagID)
		}
		return out
	}
	for i := range f.movies {
		if set[f.movies[i].ID] {
			f.movies[i].Tags = edit(f.movies[i].Tags)
		}
	}
	for i := range f.series {
		if set[f.series[i].ID] {
			f.series[i].Tags = edit(f.series[i].Tags)
		}
	}
	return nil
}
func (f *fakeUpgradeArr) StartSearch(cmd arr.SearchCommand) (*arr.ArrCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onStart != nil {
		f.onStart()
	}
	if f.startErr != nil && !f.startTakes {
		return nil, f.startErr
	}
	f.searched = append(f.searched, cmd)
	id := 0
	switch v := cmd["movieIds"].(type) {
	case []int:
		id = v[0]
	}
	if v, ok := cmd["seriesId"].(int); ok {
		id = v
	}
	if v, ok := cmd["episodeIds"].([]int); ok && id == 0 {
		id = v[0] / 100
	}
	c := &arr.ArrCommand{ID: f.nextCmd, Name: cmd["name"].(string), Status: "started", Queued: time.Now().UTC(), Body: cmd}
	f.calls = append(f.calls, fmt.Sprintf("start:%d", c.ID))
	f.cmds[c.ID] = c
	f.cmdItem[c.ID] = id
	f.nextCmd++
	switch f.outcome[id] {
	case "failed":
		c.Status = "failed"
	case "running":
	default:
		c.Status = "completed"
	}
	if rel, ok := f.grab[id]; ok {
		h := arr.ArrHistoryRecord{ID: len(f.history) + 1, EventType: arr.HistoryGrabbed, Date: time.Now().UTC(), SourceTitle: rel,
			DownloadID: "DL" + rel, CustomFormatScore: 1500, Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}},
			CustomFormats: []arr.ArrCFRef{{Name: "WEB Tier 01"}}}
		if f.appType == "radarr" {
			h.MovieID = id
		} else {
			h.SeriesID = id
			h.EpisodeID = id * 100
		}
		f.history = append(f.history, h)
	}
	if f.startErr != nil {
		return nil, f.startErr
	}
	cp := *c
	return &cp, nil
}
func (f *fakeUpgradeArr) GetCommand(id int) (*arr.ArrCommand, error) {
	if f.onGet != nil {
		f.onGet()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	f.calls = append(f.calls, fmt.Sprintf("get:%d", id))
	c, ok := f.cmds[id]
	if !ok {
		return nil, arr.ErrNotFound
	}
	cp := *c
	return &cp, nil
}
func (f *fakeUpgradeArr) ListHistorySince(since time.Time, ev string) ([]arr.ArrHistoryRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.historyErr != nil {
		return nil, f.historyErr
	}
	var out []arr.ArrHistoryRecord
	for _, h := range f.history {
		if h.EventType == ev && !h.Date.Before(since) {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeUpgradeArr) finish(itemID int, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, c := range f.cmds {
		if f.cmdItem[id] == itemID {
			c.Status = status
		}
	}
}

func (f *fakeUpgradeArr) tagged(label string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := 0
	for _, t := range f.tags {
		if t.Label == label {
			id = t.ID
		}
	}
	var out []string
	has := func(tags []int) bool {
		for _, t := range tags {
			if t == id {
				return true
			}
		}
		return false
	}
	for _, m := range f.movies {
		if has(m.Tags) {
			out = append(out, m.Title)
		}
	}
	for _, s := range f.series {
		if has(s.Tags) {
			out = append(out, s.Title)
		}
	}
	return out
}

type upgradeHarness struct {
	t      *testing.T
	ur     *UpgradeRunner
	store  *LibraryStore
	events []LibraryEvent
	mu     sync.Mutex
}

func newUpgradeHarness(t *testing.T) *upgradeHarness {
	ur := NewUpgradeRunner()
	ur.Timing = UpgradeTiming{Poll: time.Millisecond, SearchWait: 30 * time.Millisecond, GiveUp: time.Hour, Follow: 7 * 24 * time.Hour, NoPause: true}
	return &upgradeHarness{t: t, ur: ur, store: NewLibraryStore(t.TempDir())}
}

// run does one run to the end and returns it.
func (h *upgradeHarness) run(f *fakeUpgradeArr, s UpgradeSettings) *UpgradeRun {
	h.t.Helper()
	return h.runAs(f, s, false)
}

// runAs is run, as an automatic run when auto is set.
func (h *upgradeHarness) runAs(f *fakeUpgradeArr, s UpgradeSettings, auto bool) *UpgradeRun {
	h.t.Helper()
	done := make(chan struct{})
	_, err := h.ur.StartRun(context.Background(), "inst", f.appType, f, s.Normalize(), UpgradeRunDeps{
		Store: h.store, Auto: auto,
		Record: func(ev []LibraryEvent) {
			h.mu.Lock()
			h.events = append(h.events, ev...)
			h.mu.Unlock()
		},
		Done: func() { close(done) },
	})
	if err != nil {
		h.t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		h.t.Fatal("run did not finish")
	}
	return h.ur.GetRun("inst")
}

// Each run searches the next ones and tags them; the run that searches the
// last one takes the tag off them all; the next starts from the top.
func TestUpgradeRunRotation(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo", "Charlie")
	s := UpgradeSettings{Count: 2}

	r1 := h.run(f, s)
	if strings.Join(r1.Searched, ",") != "Alpha,Bravo" || r1.Remaining != 1 || r1.TurnDone || r1.Stopped != "" {
		t.Fatalf("run 1: %+v", r1)
	}
	if got := strings.Join(f.tagged(UpgradeDefaultSearchTag), ","); got != "Alpha,Bravo" {
		t.Errorf("tagged after run 1: %s", got)
	}
	r2 := h.run(f, s)
	if strings.Join(r2.Searched, ",") != "Charlie" || !r2.TurnDone || r2.Remaining != 0 {
		t.Fatalf("run 2: %+v", r2)
	}
	if got := f.tagged(UpgradeDefaultSearchTag); len(got) != 0 {
		t.Errorf("the turn's end should take the tag off all, still: %v", got)
	}
	r3 := h.run(f, s)
	if strings.Join(r3.Searched, ",") != "Alpha,Bravo" {
		t.Errorf("run 3 should start over: %+v", r3.Searched)
	}
	// The tag was made once.
	n := 0
	for _, tg := range f.tags {
		if tg.Label == UpgradeDefaultSearchTag {
			n++
		}
	}
	if n != 1 {
		t.Errorf("search tag made %d times", n)
	}
}

// A grab is reported old against new, kept, and the next run reports its
// import and logs it as an upgrade.
func TestUpgradeRunGrabAndImport(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.grab[1] = "Alpha.2020.1080p.WEB-DL-GOOD"
	r := h.run(f, UpgradeSettings{Count: 1})
	if len(r.Grabs) != 1 {
		t.Fatalf("grabs: %+v", r.Grabs)
	}
	g := r.Grabs[0]
	if g.OldRelease != "Old.Release.1-GRP" || g.OldScore == nil || *g.OldScore != -8200 || g.NewScore != 1500 ||
		g.Release != "Alpha.2020.1080p.WEB-DL-GOOD" || strings.Join(g.OldCFs, ",") != "WiTH AD" {
		t.Errorf("grab report: %+v", g)
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if len(st.Pending) != 1 {
		t.Fatalf("grab should be followed: %+v", st)
	}
	f.mu.Lock()
	delete(f.grab, 1)          // the next run's search (a new turn) finds nothing
	for i := range f.history { // runs are far apart in practice
		f.history[i].Date = f.history[i].Date.Add(-time.Hour)
	}
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryImported, Date: time.Now().UTC(), MovieID: 1,
		DownloadID: g.Download, CustomFormatScore: 1500, Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}}})
	f.mu.Unlock()
	r2 := h.run(f, UpgradeSettings{Count: 1})
	if len(r2.Imported) != 1 || r2.Imported[0].ImportedScore == nil || *r2.Imported[0].ImportedScore != 1500 {
		t.Fatalf("import not followed: %+v", r2.Imported)
	}
	st, _ = h.store.UpgradeStateFor("inst")
	if len(st.Pending) != 0 {
		t.Errorf("an imported grab is no longer followed: %+v", st.Pending)
	}
	var kinds []string
	for _, e := range h.events {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, ","); !strings.Contains(got, "grab,search") || !strings.Contains(got, "upgrade") {
		t.Errorf("library log: %s", got)
	}
}

// A grab whose download failed, or that never imports, is let go.
func TestUpgradeRunFollowFailedAndTooOld(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	old := time.Now().Add(-8 * 24 * time.Hour).UTC()
	_ = h.store.SetUpgradeState("inst", UpgradeState{Pending: []UpgradeGrab{
		{ItemID: 1, Title: "Alpha", Release: "A", Download: "DLA", Grabbed: time.Now().Add(-time.Hour).UTC()},
		{ItemID: 2, Title: "Bravo", Release: "B", Download: "DLB", Grabbed: old},
	}})
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryDownloadFailed, Date: time.Now().UTC(),
		DownloadID: "DLA", Data: map[string]string{"message": "tracker said no"}})
	r := h.run(f, UpgradeSettings{Count: 1})
	if len(r.NotImported) != 2 {
		t.Fatalf("want both let go: %+v", r.NotImported)
	}
	whys := r.NotImported[0].Why + "|" + r.NotImported[1].Why
	if !strings.Contains(whys, "tracker said no") || !strings.Contains(whys, "not imported after 7 days") {
		t.Errorf("reasons: %s", whys)
	}
}

// A search that fails three runs in a row is tagged anyway, so the turn can
// end; until then it stays untagged.
func TestUpgradeRunGivesUpAfterThreeFails(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.outcome[1] = "failed"
	for i := 1; i <= 2; i++ {
		r := h.run(f, UpgradeSettings{Count: 1})
		if len(f.tagged(UpgradeDefaultSearchTag)) != 0 || len(r.Failed) != 1 || !strings.Contains(r.Failed[0], fmt.Sprintf("%d of 3", i)) {
			t.Fatalf("run %d: %+v", i, r.Failed)
		}
	}
	r := h.run(f, UpgradeSettings{Count: 1})
	if !strings.Contains(r.Failed[0], "tagged anyway") {
		t.Fatalf("run 3: %+v", r.Failed)
	}
	// Tagged and, as the only one, the turn ends at once.
	if !r.TurnDone {
		t.Errorf("the give-up tag should let the turn end: %+v", r)
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if len(st.Fails) != 0 {
		t.Errorf("fail count should be cleared: %v", st.Fails)
	}
}

// A search still going after the wait stops the run; the next run is
// skipped while it goes on, then tags it once it has finished.
func TestUpgradeRunUnfinishedSearch(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.outcome[1] = "running"
	r1 := h.run(f, UpgradeSettings{Count: 2})
	if r1.StoppedAt != "Alpha" || len(r1.Searched) != 0 || len(f.searched) != 1 {
		t.Fatalf("run 1 should stop at Alpha: %+v", r1)
	}
	r2 := h.run(f, UpgradeSettings{Count: 2})
	if !strings.Contains(r2.Skipped, "still going") || len(f.searched) != 1 {
		t.Fatalf("run 2 should be skipped: %+v", r2)
	}
	f.finish(1, "completed")
	r3 := h.run(f, UpgradeSettings{Count: 2})
	if r3.FinishedLast != "Alpha" || strings.Join(r3.Searched, ",") != "Alpha,Bravo" {
		t.Fatalf("run 3: %+v", r3)
	}
	if !r3.TurnDone {
		t.Errorf("both searched: the turn should end: %+v", r3)
	}
}

// Max grabs stops the run once that many searches grabbed something.
func TestUpgradeRunMaxGrabs(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo", "Charlie")
	f.grab[1] = "A.GOOD"
	r := h.run(f, UpgradeSettings{Count: 3, MaxGrabs: 1})
	if strings.Join(r.Searched, ",") != "Alpha" || r.Capped != 2 || r.Remaining != 2 {
		t.Fatalf("want a stop after Alpha's grab: %+v", r)
	}
}

// Three searches already queued: the run does nothing.
func TestUpgradeRunSkipsWhenBusy(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	for i := 0; i < 3; i++ {
		f.busy = append(f.busy, arr.ArrCommand{Name: "MoviesSearch", Status: "queued"})
	}
	r := h.run(f, UpgradeSettings{Count: 1})
	if r.Skipped == "" || len(f.searched) != 0 {
		t.Fatalf("want skipped: %+v", r)
	}
	if r.Cancelled {
		t.Error("a skipped run is not cancelled")
	}
}

// A held item is listed and not searched; the next one takes its place.
func TestUpgradeRunHeld(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	now := time.Now().UTC()
	f.queue = []arr.ArrQueueRecord{{MovieID: 1, Added: &now, TrackedDownloadState: "downloading"}}
	r := h.run(f, UpgradeSettings{Count: 1})
	if strings.Join(r.Searched, ",") != "Bravo" || len(r.Held) != 1 || !strings.HasPrefix(r.Held[0], "Alpha: downloading") {
		t.Fatalf("held: %+v", r)
	}
}

// Sonarr cutoff by episodes: a season search for a season with several
// listed episodes, one episode search for the rest.
func TestUpgradeRunSonarrCommands(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	f.wanted = []arr.ArrWantedRecord{{ID: 101, SeriesID: 1, SeasonNumber: 1}, {ID: 102, SeriesID: 1, SeasonNumber: 1},
		{ID: 201, SeriesID: 1, SeasonNumber: 2}}
	r := h.run(f, UpgradeSettings{Count: 1, Mode: UpgradeModeCutoff, SearchBy: UpgradeSearchByEpisodes})
	if len(r.Searched) != 1 || len(f.searched) != 2 {
		t.Fatalf("searches: %+v / %v", r, f.searched)
	}
	if f.searched[0]["name"] != "SeasonSearch" || f.searched[0]["seasonNumber"] != 1 ||
		f.searched[1]["name"] != "EpisodeSearch" || fmt.Sprint(f.searched[1]["episodeIds"]) != "[201]" {
		t.Errorf("commands: %v", f.searched)
	}
}

// A Sonarr season pack is one grab, against the files of its episodes.
func TestUpgradeRunSonarrSeasonPackIsOneGrab(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	f.episodes[1] = []arr.ArrEpisode{
		{ID: 100, SeriesID: 1, SeasonNumber: 1, EpisodeNumber: 1, EpisodeFileID: 10},
		{ID: 101, SeriesID: 1, SeasonNumber: 1, EpisodeNumber: 2, EpisodeFileID: 10},
	}
	f.grab[1] = "Show.S01.1080p-GOOD"
	// The fake adds one record (episode 100); add the second episode's.
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryGrabbed, Date: time.Now().Add(time.Second).UTC(),
		SeriesID: 1, EpisodeID: 101, SourceTitle: "Show.S01.1080p-GOOD", DownloadID: "DLShow.S01.1080p-GOOD"})
	r := h.run(f, UpgradeSettings{Count: 1})
	if len(r.Grabs) != 1 || r.Grabs[0].Episodes != "S01E01-E02" || len(r.Grabs[0].OldFiles) != 1 {
		t.Fatalf("season pack: %+v", r.Grabs)
	}
}

// Stopping during a search's wait leaves the search for the next run to
// finish, rather than tagging an item whose search may not be done.
func TestUpgradeRunStopDuringWait(t *testing.T) {
	h := newUpgradeHarness(t)
	h.ur.Timing.SearchWait = time.Minute
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.outcome[1] = "running"
	done := make(chan struct{})
	_, err := h.ur.StartRun(context.Background(), "inst", "radarr", f, UpgradeSettings{Count: 2}.Normalize(),
		UpgradeRunDeps{Store: h.store, Done: func() { close(done) }})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && len(f.searchedCopy()) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := h.ur.StartRun(context.Background(), "inst", "radarr", f, UpgradeSettings{Count: 2}.Normalize(),
		UpgradeRunDeps{Store: h.store}); err != ErrUpgradeBusy {
		t.Errorf("a second run should be refused: %v", err)
	}
	// One search at a time on all instances.
	var other *UpgradeOtherBusyError
	if _, err := h.ur.StartRun(context.Background(), "other", "sonarr", f, UpgradeSettings{Count: 2}.Normalize(),
		UpgradeRunDeps{Store: h.store}); !errors.As(err, &other) || other.InstanceID != "inst" {
		t.Errorf("a run on another instance should be refused: %v", err)
	}
	if got := h.ur.RunningElsewhere("other"); got != "inst" {
		t.Errorf("running elsewhere: %q", got)
	}
	if got := h.ur.RunningElsewhere("inst"); got != "" {
		t.Errorf("its own run is not elsewhere: %q", got)
	}
	if got := h.ur.Running(); len(got) != 1 || got[0].InstanceID != "inst" || got[0].AppType != "radarr" || got[0].Total != 2 {
		t.Errorf("running while searching: %+v", got)
	}
	h.ur.StopRun("inst")
	<-done
	if got := h.ur.Running(); len(got) != 0 {
		t.Errorf("nothing should be running once stopped: %+v", got)
	}
	if got := h.ur.RunningElsewhere("other"); got != "" {
		t.Errorf("nothing runs elsewhere once stopped: %q", got)
	}
	r := h.ur.GetRun("inst")
	if !r.Cancelled || r.StoppedAt != "Alpha" {
		t.Fatalf("stopped run: %+v", r)
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if st.Searching == nil || st.Searching.ID != 1 {
		t.Errorf("the search should be left for the next run: %+v", st)
	}
	if len(f.tagged(UpgradeDefaultSearchTag)) != 0 {
		t.Error("nothing should be tagged")
	}
}

func (f *fakeUpgradeArr) searchedCopy() []arr.SearchCommand {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]arr.SearchCommand{}, f.searched...)
}

func TestEpisodesText(t *testing.T) {
	got := episodesText([]UpgradeEpisodeRef{{Season: 2, Episode: 5}, {Season: 1, Episode: 2}, {Season: 1, Episode: 1}, {Season: 1, Episode: 3}})
	if got != "S01E01-E03, S02E05" {
		t.Errorf("got %s", got)
	}
}

// An error once a search has been sent leaves that search for the next run
// to finish and stops the run, so no second search runs beside it.
func TestUpgradeRunErrorAfterSendLeavesItUnfinished(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.getErr = fmt.Errorf("HTTP 500")
	r := h.run(f, UpgradeSettings{Count: 2})
	if r.StoppedAt != "Alpha" || len(f.searchedCopy()) != 1 || len(r.Failed) != 1 {
		t.Fatalf("want a stop at Alpha with one search sent: %+v", r)
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if st.Searching == nil || st.Searching.ID != 1 {
		t.Fatalf("Alpha's search should be left for the next run: %+v", st)
	}
	f.mu.Lock()
	f.getErr = nil
	f.mu.Unlock()
	r2 := h.run(f, UpgradeSettings{Count: 2})
	if r2.FinishedLast != "Alpha" || strings.Join(r2.Searched, ",") != "Alpha,Bravo" {
		t.Fatalf("run 2: %+v", r2)
	}
}

// Once the instance is gone nothing more is saved.
func TestUpgradeRunSavesNothingOnceTheInstanceIsGone(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.outcome[1] = "failed"
	done := make(chan struct{})
	_, err := h.ur.StartRun(context.Background(), "inst", "radarr", f, UpgradeSettings{Count: 1}.Normalize(),
		UpgradeRunDeps{Store: h.store, Alive: func() bool { return false }, Done: func() { close(done) }})
	if err != nil {
		t.Fatal(err)
	}
	<-done
	st, _ := h.store.UpgradeStateFor("inst")
	if len(st.Fails) != 0 {
		t.Errorf("nothing should be saved: %+v", st)
	}
}

// Each search gets a result line against what the item had, and a search
// event with that result in the library log.
func TestUpgradeRunResults(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.grab[2] = "B.GOOD"
	r := h.run(f, UpgradeSettings{Count: 2})
	if len(r.Results) != 2 {
		t.Fatalf("results: %+v", r.Results)
	}
	a, b := r.Results[0], r.Results[1]
	if a.Outcome != UpgradeResultNothing || a.Note != "no upgrade found" || a.Score == nil || *a.Score != -8200 ||
		a.Release != "Old.Release.1-GRP" || a.Quality != "WEBDL-1080p" || a.Files != 1 {
		t.Errorf("Alpha: %+v", a)
	}
	if b.Outcome != UpgradeResultGrabbed || b.Note != "grabbed B.GOOD" || b.Grabs != 1 {
		t.Errorf("Bravo: %+v", b)
	}
	var notes []string
	for _, e := range h.events {
		if e.Kind == LibraryEventSearch {
			notes = append(notes, e.Title+": "+e.Note)
		}
	}
	if strings.Join(notes, "|") != "Alpha: no upgrade found|Bravo: grabbed B.GOOD" {
		t.Errorf("search events: %v", notes)
	}
}

// Between runs, FollowGrabs finds what the last run's grabs came to and
// marks them on that run; a failed one is logged too.
func TestUpgradeFollowGrabsBetweenRuns(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.grab[1] = "Alpha.2020.1080p.WEB-DL-GOOD"
	f.grab[2] = "Bravo.2020.1080p.WEB-DL-GOOD"
	r := h.run(f, UpgradeSettings{Count: 2})
	if len(r.Grabs) != 2 || r.Results[0].At.IsZero() {
		t.Fatalf("grabs: %+v results: %+v", r.Grabs, r.Results)
	}
	deps := UpgradeRunDeps{Store: h.store, Record: func(ev []LibraryEvent) {
		h.mu.Lock()
		h.events = append(h.events, ev...)
		h.mu.Unlock()
	}}
	// Nothing yet: both still waiting.
	if err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://radarr"}, f, deps); err != nil {
		t.Fatal(err)
	}
	if g := h.ur.GetRun("inst").Grabs; g[0].Status != UpgradeGrabbed || g[1].Status != UpgradeGrabbed {
		t.Fatalf("still waiting: %+v", g)
	}
	f.mu.Lock()
	f.history = append(f.history,
		arr.ArrHistoryRecord{EventType: arr.HistoryImported, Date: time.Now().UTC(), MovieID: 1, DownloadID: r.Grabs[0].Download,
			CustomFormatScore: 1500, Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}}},
		arr.ArrHistoryRecord{EventType: arr.HistoryDownloadFailed, Date: time.Now().UTC(), MovieID: 2, DownloadID: r.Grabs[1].Download,
			Data: map[string]string{"message": "tracker said no"}})
	f.mu.Unlock()
	if err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://radarr"}, f, deps); err != nil {
		t.Fatal(err)
	}
	g := h.ur.GetRun("inst").Grabs
	if g[0].Status != UpgradeImported || g[0].ImportedScore == nil || *g[0].ImportedScore != 1500 {
		t.Errorf("import not marked: %+v", g[0])
	}
	if g[1].Status != UpgradeNotImported || g[1].Why != "tracker said no" {
		t.Errorf("failure not marked: %+v", g[1])
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if len(st.Pending) != 0 {
		t.Errorf("nothing should wait now: %+v", st.Pending)
	}
	kinds := map[string]bool{}
	for _, e := range h.events {
		kinds[e.Kind] = true
		if e.Kind == LibraryEventGrabFailed && !strings.HasPrefix(e.RunID, "upgrade-") {
			t.Errorf("follow-up events must carry an upgrade run id: %q", e.RunID)
		}
	}
	if !kinds[LibraryEventUpgrade] || !kinds[LibraryEventGrabFailed] {
		t.Errorf("library log kinds: %v", kinds)
	}
	// The instance now points at another Arr: the folder is reset and
	// nothing is asked.
	_ = h.store.SetUpgradeState("inst", UpgradeState{Pending: []UpgradeGrab{{ItemID: 1, Download: "DLX", Grabbed: time.Now().UTC()}}})
	f.mu.Lock()
	f.historyErr = fmt.Errorf("should not be asked")
	f.mu.Unlock()
	if err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://other"}, f, deps); err != nil {
		t.Errorf("a changed identity should reset quietly: %v", err)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); len(st.Pending) != 0 {
		t.Errorf("state should be reset with the identity: %+v", st)
	}
	f.mu.Lock()
	f.historyErr = nil
	f.mu.Unlock()
	// Nothing waiting: no reads at all.
	f.mu.Lock()
	f.historyErr = fmt.Errorf("should not be asked")
	f.mu.Unlock()
	if err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://radarr"}, f, deps); err != nil {
		t.Errorf("nothing waiting should not ask the Arr: %v", err)
	}
}

// A follow-up skips while a run holds the instance.
func TestUpgradeFollowGrabsSkipsDuringRun(t *testing.T) {
	h := newUpgradeHarness(t)
	_ = h.store.SetUpgradeState("inst", UpgradeState{Pending: []UpgradeGrab{{ItemID: 1, Title: "Alpha", Download: "DLA", Grabbed: time.Now().UTC()}}})
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.historyErr = fmt.Errorf("should not be asked")
	lk := h.ur.workLock("inst")
	lk.Lock()
	err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://radarr"}, f, UpgradeRunDeps{Store: h.store})
	lk.Unlock()
	if err != nil {
		t.Errorf("should skip quietly while a run goes: %v", err)
	}
}

func TestUpgradeScoredCFs(t *testing.T) {
	f := &fakeUpgradeArr{profiles: []arr.ArrQualityProfile{{ID: 4, FormatItems: []arr.ArrProfileFormatItem{
		{Format: 1, Name: "Nordic", Score: 1000}, {Format: 2, Name: "Scene", Score: -5000},
		{Format: 3, Name: "x265", Score: 0}, {Format: 5, Name: "WEBDL Boost", Score: 30},
	}}}}
	r := &upgradeRunner{w: f}
	cfs := []arr.ArrCFRef{{ID: 3, Name: "x265"}, {ID: 2, Name: "Scene"}, {ID: 1, Name: "Nordic"}, {ID: 5, Name: "WEBDL Boost"}, {ID: 9, Name: "Not in profile"}}
	got := r.scored(4, cfs)
	want := []UpgradeCF{{"Nordic", 1000}, {"WEBDL Boost", 30}, {"Scene", -5000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scored = %+v, want %+v", got, want)
	}
	if got := r.scored(0, cfs); got != nil {
		t.Errorf("unknown profile should give nothing: %+v", got)
	}
	if got := r.scored(7, cfs); got != nil {
		t.Errorf("missing profile should give nothing: %+v", got)
	}
}

// Sonarr, whole series with a season still airing: a season search per
// other monitored season, sent one at a time, each waited for. One that
// fails ends the item there.
func TestUpgradeRunSonarrSeasonsOneAtATime(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	next := time.Now().Add(48 * time.Hour)
	f.series[0].Seasons = []arr.ArrSeason{{SeasonNumber: 1, Monitored: true}, {SeasonNumber: 2, Monitored: true},
		{SeasonNumber: 3, Monitored: true, Statistics: &arr.ArrSeasonStats{NextAiring: &next}}}
	r := h.run(f, UpgradeSettings{Count: 1})
	if len(r.Searched) != 1 || len(f.searched) != 2 || f.searched[0]["seasonNumber"] != 1 || f.searched[1]["seasonNumber"] != 2 {
		t.Fatalf("searches: %+v / %v", r, f.searched)
	}
	if strings.Join(f.calls[:3], ",") != "start:1,get:1,start:2" {
		t.Errorf("season 2 was sent before season 1 finished: %v", f.calls)
	}

	h2 := newUpgradeHarness(t)
	f2 := newFakeUpgradeArr("sonarr", "Show")
	f2.series[0].Seasons = f.series[0].Seasons
	f2.outcome[1] = "failed"
	h2.run(f2, UpgradeSettings{Count: 1})
	if len(f2.searched) != 1 {
		t.Errorf("a failed season search should end the item: %v", f2.searched)
	}
}

func TestUpgradeShort(t *testing.T) {
	if got := upgradeShort("  Searching indexers for [Show : S14]. 13 active indexers ", 160); got != "Searching indexers for [Show : S14]. 13 active indexers" {
		t.Errorf("short = %q", got)
	}
	if got := upgradeShort("71° nord", 3); got != "71…" {
		t.Errorf("cut inside a rune: %q", got)
	}
}

// A series whose seasons were not all sent when the run stopped gets the rest
// in the next run, and only then its tag.
func TestUpgradeRunSendsTheSeasonsLeft(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	f.wanted = []arr.ArrWantedRecord{{ID: 101, SeriesID: 1, SeasonNumber: 1}, {ID: 201, SeriesID: 1, SeasonNumber: 2}, {ID: 301, SeriesID: 1, SeasonNumber: 3}}
	f.outcome[1] = "running"
	set := UpgradeSettings{Count: 1, Mode: UpgradeModeCutoff}
	if r := h.run(f, set); r.StoppedAt != "Show" || len(f.searched) != 1 || r.Remaining != 1 {
		t.Fatalf("run 1: %+v / %v", r, f.searched)
	}
	st, _ := h.store.UpgradeStateFor("inst")
	if st.Searching == nil || len(st.Searching.Left) != 2 {
		t.Fatalf("seasons left: %+v", st.Searching)
	}
	f.finish(1, "completed")
	r2 := h.run(f, set) // season 2 is sent and keeps running
	if r2.StoppedAt != "Show" || len(f.searched) != 2 || f.searched[1]["seasonNumber"] != 2 || len(f.tagged(UpgradeDefaultSearchTag)) != 0 {
		t.Fatalf("run 2: %+v / %v", r2, f.searched)
	}
	f.finish(1, "completed")
	f.outcome[1] = ""
	r3 := h.run(f, set)
	if len(f.searched) != 3 || f.searched[2]["seasonNumber"] != 3 || strings.Join(r3.Searched, ",") != "Show" || !r3.TurnDone {
		t.Fatalf("run 3: %+v / %v", r3, f.searched)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); st.Searching != nil || len(st.Begun) != 0 {
		t.Errorf("still unfinished: %+v", st)
	}
}

// The search is saved as soon as it is sent, for a clonarr that is killed.
func TestUpgradeRunSavesTheSearchWhenSent(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	saved := false
	f.onGet = func() {
		st, _ := h.store.UpgradeStateFor("inst")
		saved = st.Searching != nil && len(st.Searching.Commands) == 1 && st.Searching.ID == 1
	}
	if r := h.run(f, UpgradeSettings{Count: 1}); len(r.Searched) != 1 || !saved {
		t.Fatalf("saved while searching: %v, %+v", saved, r)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); st.Searching != nil {
		t.Errorf("not cleared: %+v", st.Searching)
	}
}

// Grabs no search of ours made are not counted: RSS, pushes, picks by hand,
// and for a search an earlier run left, what came after it ended.
func TestUpgradeRunCountsOnlyItsOwnGrabs(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.outcome[1] = "running"
	h.run(f, UpgradeSettings{Count: 1})
	f.finish(1, "completed")
	now := time.Now().UTC()
	f.mu.Lock()
	for _, c := range f.cmds {
		c.Ended = &now
	}
	for i, src := range []string{"Rss", "ReleasePush", "InteractiveSearch", "UserInvokedSearch", ""} {
		f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryGrabbed, Date: now, MovieID: 1, SourceTitle: fmt.Sprintf("R%d", i), Data: map[string]string{"releaseSource": src}})
	}
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryGrabbed, Date: now.Add(time.Hour), MovieID: 1, SourceTitle: "LATER", Data: map[string]string{"releaseSource": "UserInvokedSearch"}})
	f.mu.Unlock()
	r := h.run(f, UpgradeSettings{Count: 1})
	var got []string
	for _, g := range r.Grabs {
		got = append(got, g.Release)
	}
	if r.FinishedLast != "Alpha" || strings.Join(got, ",") != "R3,R4" {
		t.Fatalf("grabs %v: %+v", got, r)
	}
}

// An item that cannot be read counts as failed, so the turn can end.
func TestUpgradeRunUnreadableItemIsGivenUp(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	f.filesErr = map[int]error{1: fmt.Errorf("HTTP 500")}
	var r *UpgradeRun
	for i := 0; i < UpgradeGiveUpFails; i++ {
		r = h.run(f, UpgradeSettings{Count: 2})
	}
	if !r.TurnDone || len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "tagged anyway") {
		t.Fatalf("want the turn to end: %+v", r)
	}
}

// partRun leaves a three season series with season 1 searched.
func partRun(t *testing.T) (*upgradeHarness, *fakeUpgradeArr, UpgradeSettings) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show", "Zulu")
	f.wanted = []arr.ArrWantedRecord{{ID: 101, SeriesID: 1, SeasonNumber: 1}, {ID: 201, SeriesID: 1, SeasonNumber: 2}, {ID: 301, SeriesID: 1, SeasonNumber: 3}, {ID: 401, SeriesID: 2, SeasonNumber: 1}}
	f.outcome[1] = "running"
	set := UpgradeSettings{Count: 2, Mode: UpgradeModeCutoff}
	h.run(f, set)
	f.finish(1, "completed")
	f.outcome[1] = ""
	return h, f, set
}

// What is left of a search follows the same rules as any other: nothing is
// sent while nothing could be grabbed, or once the item is not to be searched.
func TestUpgradeRunRestFollowsTheRules(t *testing.T) {
	h, f, set := partRun(t)
	f.health = []arr.ArrHealth{{Source: "DownloadClientCheck", Type: "warning"}}
	if r := h.run(f, set); r.Skipped == "" || len(f.searched) != 1 || len(f.tagged(UpgradeDefaultSearchTag)) != 0 {
		t.Fatalf("no download client: %+v / %v", r, f.searched)
	}
	f.health = nil
	f.wanted = f.wanted[3:] // the series has nothing left under the cutoff
	if r := h.run(f, set); len(f.searched) != 2 || f.searched[1]["seriesId"] != 2 || strings.Join(r.Searched, ",") != "Zulu" {
		t.Fatalf("not one to search: %+v / %v", r, f.searched)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); len(st.Begun) != 0 {
		t.Errorf("rest kept: %+v", st.Begun)
	}
}

// A search the Arr keeps refusing is given up on like any other.
func TestUpgradeRunRestThatIsRefused(t *testing.T) {
	h, f, set := partRun(t)
	f.startErr = arr.ErrRefused
	var r *UpgradeRun
	for i := 0; i < UpgradeGiveUpFails; i++ {
		r = h.run(f, set)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); len(st.Begun) != 0 || st.Searching != nil || !r.TurnDone || r.Remaining != 0 {
		t.Fatalf("not given up: %+v, %+v", st, r)
	}
}

// No clear answer, but the Arr took the search: it is followed, not sent again.
func TestUpgradeRunUnclearAnswerToASearch(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.startErr, f.startTakes = fmt.Errorf("timeout"), true
	f.grab[1] = "A.GOOD"
	if r := h.run(f, UpgradeSettings{Count: 1}); strings.Join(r.Searched, ",") != "Alpha" || len(r.Grabs) != 1 || len(f.searched) != 1 {
		t.Fatalf("%+v / %v", r, f.searched)
	}
}

// Another search of the same kind is not taken for the one that was sent.
func TestUpgradeRunUnclearAnswerIgnoresOthers(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.startErr = fmt.Errorf("HTTP 503")
	f.onStart = func() {
		f.cmds[900] = &arr.ArrCommand{ID: 900, Name: "MoviesSearch", Status: "completed", Body: map[string]any{"movieIds": []any{float64(77)}}}
	}
	if r := h.run(f, UpgradeSettings{Count: 1}); len(r.Searched) != 0 || len(r.Failed) != 1 || len(f.tagged(UpgradeDefaultSearchTag)) != 0 {
		t.Fatalf("%+v", r)
	}
	if !sameSearch(arr.MovieSearch(77), *f.cmds[900]) || !sameSearch(arr.SeasonSearch(1234567, 0), arr.ArrCommand{Name: "SeasonSearch", Body: map[string]any{"seriesId": float64(1234567), "seasonNumber": float64(0)}}) {
		t.Error("the Arr's own form of the same search is not recognised")
	}
}

// A season that fails is tried again from there, not from the first one.
func TestUpgradeRunGoesOnFromTheFailedSeason(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	f.wanted = []arr.ArrWantedRecord{{ID: 101, SeriesID: 1, SeasonNumber: 1}, {ID: 201, SeriesID: 1, SeasonNumber: 2}, {ID: 301, SeriesID: 1, SeasonNumber: 3}}
	f.onStart = func() {
		if len(f.searched) == 1 {
			f.outcome[1] = "failed"
		}
	}
	set := UpgradeSettings{Count: 1, Mode: UpgradeModeCutoff}
	h.run(f, set)
	f.onStart, f.outcome[1] = nil, ""
	r := h.run(f, set)
	var got []string
	for _, c := range f.searched {
		got = append(got, fmt.Sprint(c["seasonNumber"]))
	}
	if strings.Join(got, ",") != "1,2,2,3" || strings.Join(r.Searched, ",") != "Show" {
		t.Fatalf("seasons %v: %+v", got, r)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); len(st.Begun) != 0 || len(st.Fails) != 0 {
		t.Errorf("left behind: %+v", st)
	}
}

// A search the last run left that failed counts once, not twice in one run.
func TestUpgradeRunCountsAFailureOnce(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	f.outcome[1] = "running"
	h.run(f, UpgradeSettings{Count: 1})
	f.finish(1, "failed")
	f.outcome[1] = "failed"
	h.run(f, UpgradeSettings{Count: 1})
	if st, _ := h.store.UpgradeStateFor("inst"); st.Fails[1] != 1 || len(f.searched) != 1 {
		t.Fatalf("fails %v, searched %v", st.Fails, f.searched)
	}
}

// A search given up on still counts what it grabbed.
func TestUpgradeRunGivenUpSearchKeepsItsGrabs(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	old := time.Now().Add(-8 * time.Hour).UTC()
	ended := old.Add(time.Minute)
	f.cmds[501] = &arr.ArrCommand{ID: 501, Name: "MoviesSearch", Status: "completed", Ended: &ended}
	f.cmds[502] = &arr.ArrCommand{ID: 502, Name: "MoviesSearch", Status: "started"}
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryGrabbed, Date: ended.Add(time.Hour), MovieID: 1, SourceTitle: "A.GOOD", DownloadID: "D"})
	if err := h.store.SetUpgradeState("inst", UpgradeState{Searching: &UpgradeUnfinished{ID: 1, Title: "Alpha", Commands: []int{501, 502}, Since: old, Started: old}}); err != nil {
		t.Fatal(err)
	}
	if r := h.run(f, UpgradeSettings{Count: 1}); r.FinishedLast != "Alpha" || len(r.Grabs) != 1 {
		t.Fatalf("%+v", r)
	}
}

// The season left is no longer wanted: the series gets its tag without
// another search, and the turn ends.
func TestUpgradeRunNothingLeftOfASeries(t *testing.T) {
	h, f, set := partRun(t)
	f.wanted = []arr.ArrWantedRecord{f.wanted[0], f.wanted[3]}
	r := h.run(f, set)
	if len(f.searched) != 2 || f.searched[1]["seriesId"] != 2 || !r.TurnDone || r.Remaining != 0 {
		t.Fatalf("%+v / %v", r, f.searched)
	}
	if st, _ := h.store.UpgradeStateFor("inst"); len(st.Begun) != 0 {
		t.Errorf("begun kept: %+v", st.Begun)
	}
}

// A series the season threshold leaves no season of is tagged without a
// search, so the turn can end.
func TestUpgradeRunTagsWhatTheThresholdLeavesOut(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("sonarr", "Show")
	f.series[0].Seasons = []arr.ArrSeason{{SeasonNumber: 1, Monitored: true}}
	aired := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	f.episodes[1] = []arr.ArrEpisode{{SeasonNumber: 1, Monitored: false, AirDateUtc: &aired}, {SeasonNumber: 1, Monitored: true, AirDateUtc: &aired}}
	r := h.run(f, UpgradeSettings{Count: 1, SeasonThreshold: 90})
	if len(f.searched) != 0 || len(r.Searched) != 0 {
		t.Fatalf("searched: %v", f.searched)
	}
	if !r.TurnDone || len(r.Notes) == 0 || !strings.Contains(strings.Join(r.Notes, " "), "tagged without a search") {
		t.Fatalf("run: turn done %v, notes %v, edits %v", r.TurnDone, r.Notes, f.edits)
	}
}

// An automatic run in the hours it should not run stops before searching;
// Search now still searches.
func TestUpgradeRunStopsInQuietHours(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	now := time.Now()
	s := UpgradeSettings{Count: 2, QuietFrom: now.Add(-time.Hour).Format("15:04"), QuietTo: now.Add(time.Hour).Format("15:04")}
	run := h.runAs(f, s, true)
	if len(run.Searched) != 0 || len(run.Notes) == 0 || !strings.Contains(run.Paused, "2 left") || !strings.Contains(UpgradeNotice(run, "A").Message, "pause from") {
		t.Fatalf("auto: searched %v, notes %v", run.Searched, run.Notes)
	}
	if run = h.run(f, s); len(run.Searched) != 2 {
		t.Fatalf("search now: %v", run.Searched)
	}
}

// The turn's start is set by the first run that sees none, stays while a
// turn goes on and through the run that ends it, and moves when the next
// run starts the next turn.
func TestUpgradeRunTurnStarted(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo", "Charlie")
	s := UpgradeSettings{Count: 2}
	state := func() UpgradeState {
		st, _ := h.store.UpgradeStateFor("inst")
		if st.TurnStarted == nil {
			t.Fatal("no turn start")
		}
		return st
	}
	r1 := h.run(f, s)
	t1 := *state().TurnStarted
	if t1.Before(r1.Started) {
		t.Errorf("run 1 set %v, before it started %v", t1, r1.Started)
	}
	r2 := h.run(f, s)
	if !r2.TurnDone {
		t.Fatalf("run 2 should end the turn: %+v", r2)
	}
	if st := state(); !st.TurnStarted.Equal(t1) || !st.TurnEnded {
		t.Errorf("ending the turn keeps its start and marks it ended: %v %v", st.TurnStarted, st.TurnEnded)
	}
	r3 := h.run(f, s)
	st := state()
	if st.TurnEnded || !st.TurnStarted.After(t1) || st.TurnStarted.Before(r3.Started) {
		t.Errorf("run 3 should start the next turn: %v %v", st.TurnStarted, st.TurnEnded)
	}
}

// When every run searches the whole pool, each run is a turn of its own,
// and its grabs count to it once they import.
func TestUpgradeRunOneRunTurnsCountTheirUpgrades(t *testing.T) {
	h := newUpgradeHarness(t)
	f := newFakeUpgradeArr("radarr", "Alpha")
	if _, err := h.store.ConfirmIdentity("inst", LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	f.grab[1] = "Alpha.2020.1080p.WEB-DL-GOOD"
	r := h.run(f, UpgradeSettings{Count: 5})
	if !r.TurnDone || len(r.Grabs) != 1 {
		t.Fatalf("run 1: done %v, grabs %+v", r.TurnDone, r.Grabs)
	}
	f.mu.Lock()
	delete(f.grab, 1)
	f.history = append(f.history, arr.ArrHistoryRecord{EventType: arr.HistoryImported, Date: time.Now().UTC(), MovieID: 1,
		DownloadID: r.Grabs[0].Download, CustomFormatScore: 1500, Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: "WEBDL-1080p"}}})
	f.mu.Unlock()
	st, _ := h.store.UpgradeStateFor("inst")
	if err := h.ur.FollowGrabs("inst", LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "k"}, f, UpgradeRunDeps{Store: h.store,
		Record: func(ev []LibraryEvent) { h.mu.Lock(); h.events = append(h.events, ev...); h.mu.Unlock() }}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	_, err := h.store.AppendEvents("inst", h.events, time.Time{})
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := h.store.UpgradeTurnUpgraded("inst", *st.TurnStarted); err != nil || n != 1 {
		t.Errorf("the ended turn's upgrade should count: %d %v", n, err)
	}
}

// A turn going since before its start was kept gets it from the searches
// of what is tagged: from a plan read, or else from the next run.
func TestUpgradeTurnStartFilledForATurnGoing(t *testing.T) {
	h := newUpgradeHarness(t)
	ident := LibraryIdentity{AppType: "radarr", URL: "http://a", Key: "k"}
	if _, err := h.store.ConfirmIdentity("inst", ident); err != nil {
		t.Fatal(err)
	}
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo", "Charlie", "Delta")
	s := UpgradeSettings{Count: 1}
	r1 := h.run(f, s)
	h.run(f, s)
	h.mu.Lock()
	_, err := h.store.AppendEvents("inst", h.events, time.Time{})
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	forget := func() {
		st, _ := h.store.UpgradeStateFor("inst")
		st.TurnStarted, st.TurnEnded = nil, false
		if err := h.store.SetUpgradeState("inst", st); err != nil {
			t.Fatal(err)
		}
	}
	want := func(what string) {
		st, _ := h.store.UpgradeStateFor("inst")
		if st.TurnStarted == nil || st.TurnStarted.After(r1.Started) || st.TurnStarted.Before(r1.Started.Add(-2*time.Minute)) {
			t.Errorf("%s: turn start %v, want about a minute before run 1 (%v)", what, st.TurnStarted, r1.Started)
		}
	}

	// From a plan read.
	forget()
	st, _ := h.store.UpgradeStateFor("inst")
	plan, err := UpgradePlanFor(f, "radarr", s.Normalize(), time.Now().UTC(), st)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tagged) != 2 {
		t.Fatalf("tagged: %v", plan.Tagged)
	}
	if err := h.ur.FillTurnStart("inst", plan, h.store, nil); err != nil {
		t.Fatal(err)
	}
	want("plan")

	// A known start is left alone.
	known := time.Now().UTC()
	st, _ = h.store.UpgradeStateFor("inst")
	st.TurnStarted = &known
	_ = h.store.SetUpgradeState("inst", st)
	_ = h.ur.FillTurnStart("inst", plan, h.store, nil)
	if st, _ := h.store.UpgradeStateFor("inst"); !st.TurnStarted.Equal(known) {
		t.Errorf("a known start was changed: %v", st.TurnStarted)
	}

	// From the next run.
	forget()
	h.run(f, s)
	want("run")
}

// An item whose search failed this turn is not counted as unsearched, so
// it cannot raise the bound on the turn's start.
func TestUpgradePlanNotSearchedLeavesOutFailed(t *testing.T) {
	f := newFakeUpgradeArr("radarr", "Alpha", "Bravo")
	plan, err := UpgradePlanFor(f, "radarr", UpgradeSettings{Count: 1}.Normalize(), time.Now().UTC(), UpgradeState{Fails: map[int]int{1: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.NotSearched) != 1 || plan.NotSearched[0] != 2 {
		t.Errorf("not searched: %v, want [2]", plan.NotSearched)
	}
}
