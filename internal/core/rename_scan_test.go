package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"clonarr/internal/arr"
)

type fakeRenameReader struct {
	movies   []arr.ArrMovie
	series   []arr.ArrSeries
	tags     []arr.ArrTag
	folders  map[int]string
	renames  map[int][]arr.ArrRenameItem
	disk     map[string][]string
	episodes map[int][]arr.ArrEpisode
	extras   map[int][]arr.ArrExtraFile
	files    map[int][]arr.ArrMovieFile   // by movie id
	epFiles  map[int][]arr.ArrEpisodeFile // by series id
	parse    map[string]*arr.ArrParseResult
	parseErr error
	block    chan struct{} // when set, RenamePreview waits on it

	mu    sync.Mutex
	calls map[string]int
}

func (f *fakeRenameReader) count(what string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[what]++
}

func (f *fakeRenameReader) ListMovies() ([]arr.ArrMovie, error)  { return f.movies, nil }
func (f *fakeRenameReader) ListSeries() ([]arr.ArrSeries, error) { return f.series, nil }
func (f *fakeRenameReader) ListTags() ([]arr.ArrTag, error)      { return f.tags, nil }
func (f *fakeRenameReader) ExpectedFolder(_ string, id int) (string, error) {
	if v, ok := f.folders[id]; ok {
		return v, nil
	}
	return "", errors.New("boom")
}
func (f *fakeRenameReader) RenamePreview(_ string, id int) ([]arr.ArrRenameItem, error) {
	if f.block != nil {
		<-f.block
	}
	return f.renames[id], nil
}
func (f *fakeRenameReader) ListFolderNames(dir string) ([]string, error) {
	f.count("folders")
	return f.disk[dir], nil
}
func (f *fakeRenameReader) ListEpisodes(id int) ([]arr.ArrEpisode, error) {
	f.count("episodes")
	return f.episodes[id], nil
}
func (f *fakeRenameReader) ListExtraFiles(id int) ([]arr.ArrExtraFile, error) {
	return f.extras[id], nil
}
func (f *fakeRenameReader) ListMovieFiles(ids []int) ([]arr.ArrMovieFile, error) {
	var out []arr.ArrMovieFile
	for _, id := range ids {
		out = append(out, f.files[id]...)
	}
	return out, nil
}
func (f *fakeRenameReader) ListEpisodeFiles(id int) ([]arr.ArrEpisodeFile, error) {
	return f.epFiles[id], nil
}
func (f *fakeRenameReader) Parse(title string) (*arr.ArrParseResult, error) {
	f.count("parse")
	if f.parseErr != nil {
		return nil, f.parseErr
	}
	if p, ok := f.parse[title]; ok {
		return p, nil
	}
	return &arr.ArrParseResult{}, nil
}

func waitScan(t *testing.T, rs *RenameScanner, id string) *RenameScan {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := rs.Get(id); s != nil && !s.Running {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
	return nil
}

func itemByID(s *RenameScan, id int) *RenameItem {
	for i := range s.Items {
		if s.Items[i].ID == id {
			return &s.Items[i]
		}
	}
	return nil
}

func TestRenameScanRadarr(t *testing.T) {
	cf := func(score int, names ...string) *arr.ArrParseResult {
		p := &arr.ArrParseResult{CustomFormatScore: score}
		for _, n := range names {
			p.CustomFormats = append(p.CustomFormats, arr.ArrCFRef{Name: n})
		}
		return p
	}
	f := &fakeRenameReader{
		movies: []arr.ArrMovie{
			{ID: 1, Title: "Clean", Year: 2001, Path: "/movies/Clean (2001)", RootFolderPath: "/movies/", HasFile: true},
			{ID: 2, Title: "Drops Year", Year: 2002, Path: "/movies/Drops Year (2002)", RootFolderPath: "/movies", HasFile: true},
			{ID: 3, Title: "Nested", Year: 2003, Path: "/movies/sub/Nested", RootFolderPath: "/movies", HasFile: true},
			{ID: 4, Title: "Taken", Year: 2004, Path: "/movies/Taken old", RootFolderPath: "/movies", HasFile: true},
			{ID: 5, Title: "On Disk", Year: 2005, Path: "/movies/On Disk", RootFolderPath: "/movies", HasFile: true},
			{ID: 6, Title: "Ignored", Year: 2006, Path: "/movies/x", RootFolderPath: "/movies", Tags: []int{9}},
			{ID: 7, Title: "Files", Year: 2007, Path: "/movies/Files (2007)", RootFolderPath: "/movies", HasFile: true},
			{ID: 8, Title: "Broken", Path: "/movies/Broken", RootFolderPath: "/movies"},
			{ID: 10, Title: "Taken", Year: 2004, Path: "/movies/Taken (2004)", RootFolderPath: "/movies", HasFile: true},
		},
		tags: []arr.ArrTag{{ID: 9, Label: "no-rename"}},
		folders: map[int]string{
			1: "Clean (2001)", 2: "Drops Year", 3: "Nested (2003)", 4: "Taken (2004)", 5: "On Disk (2005)",
			6: "y", 7: "Files (2007)", 10: "Taken (2004)",
		},
		disk: map[string][]string{"/movies": {"on disk (2005)"}},
		renames: map[int][]arr.ArrRenameItem{
			7: {
				{MovieID: 7, MovieFileID: 70, ExistingPath: "Files.2007.1080p.WEB-DL-GRP.mkv", NewPath: "Files (2007) [WEBDL-1080p]-GRP.mkv"},
				{MovieID: 7, MovieFileID: 71, ExistingPath: "Files (2007) - Piñata.mkv", NewPath: "Files (2007) - Pinata.mkv"},
				{MovieID: 7, MovieFileID: 72, ExistingPath: "Files.2007.MAX.WEBDL-2160p-K.mkv", NewPath: "Files.2007.MAX.WiTH.BASL.WEBDL-2160p-K.mkv"},
			},
		},
		extras: map[int][]arr.ArrExtraFile{7: {{ID: 1, MovieFileID: 0}, {ID: 2, MovieFileID: 70, RelativePath: "Files.2007.1080p.WEB-DL-GRP.en.srt"}}},
		files:  map[int][]arr.ArrMovieFile{7: {{ID: 70}, {ID: 71}, {ID: 72, SceneName: "Files.2007.with.BASL.2160p.MAX.WEB-DL-K"}}},
		parse: map[string]*arr.ArrParseResult{
			"Files.2007.1080p.WEB-DL-GRP.mkv":            cf(100, "WEB", "ROKU"),
			"Files (2007) [WEBDL-1080p]-GRP.mkv":         cf(50, "WEB"),
			"Files.2007.MAX.WEBDL-2160p-K.mkv":           cf(10, "MAX"),
			"Files.2007.MAX.WiTH.BASL.WEBDL-2160p-K.mkv": cf(-10000, "WiTH BASL"),
		},
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "r1", "radarr", f, RenameScanOptions{IgnoreTag: "No-Rename", CheckParse: true}, nil); err != nil {
		t.Fatal(err)
	}
	s := waitScan(t, rs, "r1")
	if s.Error != "" || s.Total != 8 || s.Done != 8 || s.Ignored != 1 || s.FileTotal != 7 {
		t.Fatalf("scan state: %+v", s)
	}
	if itemByID(s, 1) != nil || itemByID(s, 10) != nil || itemByID(s, 6) != nil {
		t.Error("clean and ignored items must not be listed")
	}
	if it := itemByID(s, 2); it == nil || len(it.Folder.Irregular) == 0 || len(it.Folder.Blockers) != 0 {
		t.Errorf("drops year: %+v", it)
	}
	if it := itemByID(s, 3); it == nil || !strings.Contains(strings.Join(it.Folder.Blockers, ""), "not directly inside") {
		t.Errorf("nested: %+v", it)
	}
	if it := itemByID(s, 4); it == nil || !strings.Contains(strings.Join(it.Folder.Blockers, ""), "another item") {
		t.Errorf("taken: %+v", it)
	}
	if it := itemByID(s, 5); it == nil || !strings.Contains(strings.Join(it.Folder.Blockers, ""), "already exists") {
		t.Errorf("on disk: %+v", it)
	}
	if it := itemByID(s, 8); it == nil || it.Error == "" {
		t.Errorf("broken should carry its error: %+v", it)
	}
	it := itemByID(s, 7)
	if it == nil || it.Folder != nil || len(it.Files) != 3 {
		t.Fatalf("files: %+v", it)
	}
	if !strings.Contains(strings.Join(it.Files[0].Holds, "|"), "loses ROKU") || it.Files[0].Kind != "other" {
		t.Errorf("custom format hold: %+v", it.Files[0])
	}
	if it.Files[1].Kind != "accents" || len(it.Files[1].Holds) != 0 {
		t.Errorf("accent file: %+v", it.Files[1])
	}
	// A file with a release name is scored from it: the change is a note.
	if sc := it.Files[2]; len(sc.Holds) != 0 || len(sc.Notes) != 1 || !strings.Contains(sc.Notes[0], "loses MAX; gains WiTH BASL") {
		t.Errorf("scene-named file: %+v", sc)
	}
	if strings.Join(it.Files[0].Follow, ",") != "Files.2007.1080p.WEB-DL-GRP.en.srt" || len(it.Files[1].Follow) != 0 {
		t.Errorf("linked extras: %+v / %+v", it.Files[0].Follow, it.Files[1].Follow)
	}
	if len(it.Notes) != 1 || !strings.Contains(it.Notes[0], "1 extra file is not linked to the movie file, so Radarr will not rename it") {
		t.Errorf("extras note: %v", it.Notes)
	}
	if f.calls["folders"] != 1 {
		t.Errorf("root folder should be listed once, got %d", f.calls["folders"])
	}
	// Sorted by title.
	for i := 1; i < len(s.Items); i++ {
		if strings.ToLower(s.Items[i-1].Title) > strings.ToLower(s.Items[i].Title) {
			t.Error("items not sorted by title")
		}
	}
}

func TestRenameScanSonarrTBA(t *testing.T) {
	f := &fakeRenameReader{
		series: []arr.ArrSeries{
			{ID: 1, Title: "Show", Path: "/tv/Show", RootFolderPath: "/tv", SeriesType: "anime", Statistics: &arr.ArrSeriesStats{EpisodeFileCount: 3}},
			{ID: 2, Title: "Other", Path: "/tv/Other", RootFolderPath: "/tv", Statistics: &arr.ArrSeriesStats{EpisodeFileCount: 2}},
		},
		folders: map[int]string{1: "Show", 2: "Other"},
		renames: map[int][]arr.ArrRenameItem{
			1: {
				{SeriesID: 1, EpisodeFileID: 11, SeasonNumber: 1, EpisodeNumbers: []int{1}, ExistingPath: "Season 01/Show - S01E01 - TBA.mkv", NewPath: "Season 01/Show - S01E01 - Pilot.mkv"},
				{SeriesID: 1, EpisodeFileID: 12, SeasonNumber: 1, EpisodeNumbers: []int{2}, ExistingPath: "Season 01/Show - S01E02 - TBA [HDTV-720p].mkv", NewPath: "Season 01/Show - S01E02 - Second [WEBDL-1080p].mkv"},
			},
			2: {{SeriesID: 2, EpisodeFileID: 21, ExistingPath: "Season 1/Other - S01E01.mkv", NewPath: "Season 01/Other - S01E01.mkv"}},
		},
		episodes: map[int][]arr.ArrEpisode{1: {
			{SeasonNumber: 1, EpisodeNumber: 2, Title: "Second", EpisodeFileID: 12},
			{SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot", EpisodeFileID: 11},
		}},
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "s1", "sonarr", f, RenameScanOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	s := waitScan(t, rs, "s1")
	if s.FileTotal != 5 || strings.Join(s.SeriesTypes, ",") != "anime,standard" {
		t.Fatalf("totals: %+v", s)
	}
	show := itemByID(s, 1)
	if show == nil || show.SeriesType != "anime" || show.Files[0].TBA != "tba" || show.Files[1].TBA != "unsure" || len(show.Files[1].Holds) != 1 {
		t.Fatalf("TBA: %+v", show)
	}
	if show.Files[0].FileID != 11 || show.Files[0].Season != 1 {
		t.Errorf("episode file id and season: %+v", show.Files[0])
	}
	if other := itemByID(s, 2); other == nil || !other.Files[0].Moved {
		t.Errorf("season folder move: %+v", other)
	}
	if f.calls["episodes"] != 1 || f.calls["parse"] != 0 {
		t.Errorf("episodes read only for TBA series, no parse when off: %v", f.calls)
	}
}

func TestRenameScanRunningAndCancel(t *testing.T) {
	f := &fakeRenameReader{
		movies:  []arr.ArrMovie{{ID: 1, Path: "/m/a", RootFolderPath: "/m"}, {ID: 2, Path: "/m/b", RootFolderPath: "/m"}},
		folders: map[int]string{1: "a", 2: "b"},
		block:   make(chan struct{}),
	}
	rs := NewRenameScanner()
	rs.Workers = 1
	done := make(chan struct{})
	if _, err := rs.Start(context.Background(), "x", "radarr", f, RenameScanOptions{}, func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Start(context.Background(), "x", "radarr", f, RenameScanOptions{}, nil); !errors.Is(err, ErrScanRunning) {
		t.Fatalf("second start: %v", err)
	}
	if !rs.Cancel("x") {
		t.Fatal("cancel should find the running scan")
	}
	close(f.block)
	<-done
	s := rs.Get("x")
	if s.Running || !s.Cancelled || s.Done >= 2 {
		t.Errorf("after cancel: %+v", s)
	}
	if rs.Cancel("x") {
		t.Error("nothing left to cancel")
	}
	// A new scan can start once the old one ended.
	if _, err := rs.Start(context.Background(), "x", "radarr", f, RenameScanOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	if s := waitScan(t, rs, "x"); s.Done != 2 || s.Cancelled {
		t.Errorf("second scan: %+v", s)
	}
	if _, err := rs.Start(context.Background(), "y", "lidarr", f, RenameScanOptions{}, nil); err == nil {
		t.Error("unknown app type should fail")
	}
}

func TestRenameScanPathsAndTags(t *testing.T) {
	f := &fakeRenameReader{
		movies: []arr.ArrMovie{
			// Windows host: backslashes, root with a trailing one.
			{ID: 1, Title: "Win", Path: `D:\Movies\Win`, RootFolderPath: `D:\Movies\`},
			// Root "/" and a clash with an item whose path ends in "/".
			{ID: 2, Title: "Bar", Path: "/Bar old", RootFolderPath: "/"},
			{ID: 3, Title: "Bar", Path: "/Bar (2000)/", RootFolderPath: "/"},
		},
		folders: map[int]string{1: "Win (2001)", 2: "Bar (2000)", 3: "Bar (2000)"},
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "p", "radarr", f, RenameScanOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	s := waitScan(t, rs, "p")
	win := itemByID(s, 1)
	if win == nil || win.Folder.Current != "Win" || len(win.Folder.Blockers) != 0 || win.Folder.Problems[0] != "no year" {
		t.Errorf("windows path: %+v", win.Folder)
	}
	if bar := itemByID(s, 2); bar == nil || !strings.Contains(strings.Join(bar.Folder.Blockers, ""), "another item") {
		t.Errorf("clash under root /: %+v", bar)
	}
	if itemByID(s, 3) != nil {
		t.Error("trailing slash on a correct path is not a rename")
	}

	if _, err := rs.Start(context.Background(), "q", "radarr", f, RenameScanOptions{IgnoreTag: "nope"}, nil); err != nil {
		t.Fatal(err)
	}
	if s := waitScan(t, rs, "q"); !strings.Contains(s.Error, `no tag called "nope"`) {
		t.Errorf("unknown tag should fail the scan: %+v", s)
	}
}

// A name the Arr could not read for us is held, not taken as safe.
func TestRenameScanHoldsWhatItCouldNotCheck(t *testing.T) {
	f := &fakeRenameReader{
		movies:   []arr.ArrMovie{{ID: 7, Title: "Files", Year: 2007, Path: "/movies/Files (2007)", RootFolderPath: "/movies", HasFile: true}},
		folders:  map[int]string{7: "Files (2007)"},
		renames:  map[int][]arr.ArrRenameItem{7: {{MovieID: 7, MovieFileID: 70, ExistingPath: "a.mkv", NewPath: "b.mkv"}}},
		parseErr: errors.New("timeout"),
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "r", "radarr", f, RenameScanOptions{CheckParse: true}, nil); err != nil {
		t.Fatal(err)
	}
	scan := waitScan(t, rs, "r")
	it := itemByID(scan, 7)
	if it == nil || len(it.Files) != 1 || len(it.Files[0].Holds) != 1 {
		t.Fatalf("item: %+v", it)
	}
	if picks, _, look := RenameAutoPicks(scan, 50, nil); len(picks) != 0 || look != 1 {
		t.Errorf("an automatic run picks it: %+v, look %d", picks, look)
	}
}

// What an automatic rename must leave to the user: a folder of another
// series, a name that gives another episode also when the Arr has a release
// name, and a title that becomes TBA.
func TestRenameScanHoldsForTheUser(t *testing.T) {
	ep := func(season, n int) *arr.ArrParseResult {
		return &arr.ArrParseResult{ParsedEpisodeInfo: &arr.ArrParsedInfo{SeasonNumber: season, EpisodeNumbers: []int{n}}}
	}
	f := &fakeRenameReader{
		series: []arr.ArrSeries{
			{ID: 1, Title: "Show", Year: 2015, TvdbID: 303312, Path: "/tv/Show (2023) {tvdb-442419}", RootFolderPath: "/tv"},
			{ID: 2, Title: "Other", Year: 2010, TvdbID: 5, Path: "/tv/Other (2010) {tvdb-5}", RootFolderPath: "/tv"},
		},
		folders: map[int]string{1: "Show (2015) {tvdb-303312}", 2: "Other (2010) {tvdb-5}"},
		renames: map[int][]arr.ArrRenameItem{
			1: {{SeriesID: 1, EpisodeFileID: 11, ExistingPath: "Season 01/Show.2023.S01E02.mkv", NewPath: "Season 01/Show.2015.S01E02.mkv"}},
			2: {
				{SeriesID: 2, EpisodeFileID: 21, ExistingPath: "Season 01/Other.S01E01.A.mkv", NewPath: "Season 01/Other.S01E03.A.mkv"},
				{SeriesID: 2, EpisodeFileID: 22, ExistingPath: "Season 01/Other.S01E02.Real.Title.mkv", NewPath: "Season 01/Other.S01E02.TBA.mkv"},
				{SeriesID: 2, EpisodeFileID: 23, ExistingPath: "Season 01/Other.S01E04.old.mkv", NewPath: "Season 01/Other.S01E04.New.mkv"},
			},
		},
		epFiles: map[int][]arr.ArrEpisodeFile{2: {{ID: 21, SceneName: "Other.S01E01-GRP"}}},
		parse: map[string]*arr.ArrParseResult{
			"Other.S01E01.A.mkv": ep(1, 1), "Other.S01E03.A.mkv": ep(1, 3),
		},
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "s1", "sonarr", f, RenameScanOptions{CheckParse: true}, nil); err != nil {
		t.Fatal(err)
	}
	s := waitScan(t, rs, "s1")
	show, other := itemByID(s, 1), itemByID(s, 2)
	if show == nil || len(show.Holds) != 2 || other == nil || len(other.Holds) != 0 || len(other.Files) != 3 {
		t.Fatalf("items: %+v / %+v", show, other)
	}
	if h := strings.Join(other.Files[0].Holds, "|"); !strings.Contains(h, "S01E01 -> S01E03") {
		t.Errorf("another episode: %q", h)
	}
	if h := strings.Join(other.Files[1].Holds, "|"); !strings.Contains(h, "TBA") {
		t.Errorf("title becomes TBA: %q", h)
	}
	picks, _, look := RenameAutoPicks(s, 10, nil)
	if len(picks) != 1 || picks[0].ID != 2 || len(picks[0].Files) != 1 || picks[0].Files[0].ID != 23 || look != 2 {
		t.Errorf("automatic picks %+v, look %d", picks, look)
	}
}

// The title filter checks only the items whose title contains it, capitals
// aside, while the other items still count for folder clashes. A filter no
// title matches fails the check instead of reporting nothing to rename.
func TestRenameScanTitleFilter(t *testing.T) {
	f := &fakeRenameReader{
		movies: []arr.ArrMovie{
			{ID: 1, Title: "Alien", Path: "/m/Alien", RootFolderPath: "/m"},
			{ID: 2, Title: "Aliens", Path: "/m/Aliens", RootFolderPath: "/m"},
			{ID: 3, Title: "Heat", Path: "/m/Heat (1995)", RootFolderPath: "/m"},
		},
		// Alien would take the folder Heat has: a clash, though Heat is
		// not checked.
		folders: map[int]string{1: "Heat (1995)", 2: "Aliens (1986)", 3: "Heat (1995)"},
	}
	rs := NewRenameScanner()
	if _, err := rs.Start(context.Background(), "p", "radarr", f, RenameScanOptions{TitleFilter: "  ALIEN "}, nil); err != nil {
		t.Fatal(err)
	}
	s := waitScan(t, rs, "p")
	if s.Error != "" || s.Total != 2 || s.Unmatched != 1 || itemByID(s, 3) != nil {
		t.Fatalf("filtered scan: total %d unmatched %d error %q", s.Total, s.Unmatched, s.Error)
	}
	if a := itemByID(s, 1); a == nil || len(a.Folder.Blockers) == 0 {
		t.Errorf("clash with an unchecked item: %+v", a)
	}
	if _, err := rs.Start(context.Background(), "q", "radarr", f, RenameScanOptions{TitleFilter: "matrix"}, nil); err != nil {
		t.Fatal(err)
	}
	if s := waitScan(t, rs, "q"); !strings.Contains(s.Error, `no title contains "matrix"`) {
		t.Errorf("no match should fail the scan: %+v", s)
	}
	for _, c := range []struct {
		title, filter string
		want          bool
	}{{"Alien", "", true}, {"Alien", " ", true}, {"Alien", "ali", true}, {"Alien", "LIEN", true}, {"Alien", "Aliens", false}} {
		if TitleMatches(c.title, c.filter) != c.want {
			t.Errorf("TitleMatches(%q, %q)", c.title, c.filter)
		}
	}
}
