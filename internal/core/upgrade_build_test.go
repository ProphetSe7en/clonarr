package core

import (
	"sync"
	"testing"
	"time"

	"clonarr/internal/arr"
)

type fakeUpgradeReader struct {
	mu           sync.Mutex
	movies       []arr.ArrMovie
	series       []arr.ArrSeries
	tags         []arr.ArrTag
	profiles     []arr.ArrQualityProfile
	wanted       map[bool][]arr.ArrWantedRecord
	wantedAsked  []bool
	episodeFiles map[int][]arr.ArrEpisodeFile
	movieFiles   []arr.ArrMovieFile
	episodeCalls int
}

func (f *fakeUpgradeReader) ListMovies() ([]arr.ArrMovie, error)            { return f.movies, nil }
func (f *fakeUpgradeReader) ListSeries() ([]arr.ArrSeries, error)           { return f.series, nil }
func (f *fakeUpgradeReader) ListTags() ([]arr.ArrTag, error)                { return f.tags, nil }
func (f *fakeUpgradeReader) ListProfiles() ([]arr.ArrQualityProfile, error) { return f.profiles, nil }
func (f *fakeUpgradeReader) ListQueue() ([]arr.ArrQueueRecord, error)       { return nil, nil }
func (f *fakeUpgradeReader) ListCommands() ([]arr.ArrCommand, error)        { return nil, nil }
func (f *fakeUpgradeReader) ListHealth() ([]arr.ArrHealth, error)           { return nil, nil }
func (f *fakeUpgradeReader) ListMovieFiles(ids []int) ([]arr.ArrMovieFile, error) {
	return f.movieFiles, nil
}
func (f *fakeUpgradeReader) ListEpisodes(id int) ([]arr.ArrEpisode, error) { return nil, nil }
func (f *fakeUpgradeReader) ListEpisodeFiles(id int) ([]arr.ArrEpisodeFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.episodeCalls++
	return f.episodeFiles[id], nil
}
func (f *fakeUpgradeReader) ListWanted(list string, mon bool) ([]arr.ArrWantedRecord, error) {
	f.wantedAsked = append(f.wantedAsked, mon)
	return f.wanted[mon], nil
}

// Sonarr, cutoff mode, monitored any, lowest score: both Wanted lists are
// read, episode files only for series with files, and the order follows the
// lowest episode score.
func TestBuildUpgradePlanSonarr(t *testing.T) {
	stats := &arr.ArrSeriesStats{EpisodeFileCount: 2}
	f := &fakeUpgradeReader{
		series: []arr.ArrSeries{
			{ID: 1, Title: "Alpha", Monitored: true, QualityProfileID: 1, Statistics: stats, FirstAired: day(2010, 1, 1)},
			{ID: 2, Title: "Bravo", Monitored: false, QualityProfileID: 1, Statistics: stats, FirstAired: day(2010, 1, 1)},
			{ID: 3, Title: "Charlie", Monitored: true, QualityProfileID: 1, FirstAired: day(2010, 1, 1)},
		},
		profiles: []arr.ArrQualityProfile{{ID: 1, UpgradeAllowed: true}},
		wanted: map[bool][]arr.ArrWantedRecord{
			true:  {{ID: 10, SeriesID: 1, SeasonNumber: 1}},
			false: {{ID: 20, SeriesID: 2, SeasonNumber: 1}},
		},
		episodeFiles: map[int][]arr.ArrEpisodeFile{
			1: {{SeriesID: 1, CustomFormatScore: 500}},
			2: {{SeriesID: 2, CustomFormatScore: -8200}, {SeriesID: 2, CustomFormatScore: 100}},
		},
	}
	s := UpgradeSettings{Count: 5, Mode: UpgradeModeCutoff, Monitored: UpgradeMonitoredAny, Order: UpgradeOrderScoreLowest}.Normalize()
	p, err := BuildUpgradePlan(f, "sonarr", s, planNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.wantedAsked) != 2 {
		t.Errorf("want both wanted lists read, got %v", f.wantedAsked)
	}
	if f.episodeCalls != 2 {
		t.Errorf("episode files read for %d series, want 2", f.episodeCalls)
	}
	if got := batchTitles(p); got != "Bravo,Alpha" {
		t.Errorf("batch = %s", got)
	}
	if p.LeftOut.NotWanted != 1 {
		t.Errorf("left out = %+v", p.LeftOut)
	}
}

// Mode all reads no Wanted list and, without the score order, no files.
func TestBuildUpgradePlanRadarrAllReadsLittle(t *testing.T) {
	f := &fakeUpgradeReader{
		movies:   []arr.ArrMovie{{ID: 1, Title: "A", Monitored: true, HasFile: true, QualityProfileID: 1}},
		profiles: []arr.ArrQualityProfile{{ID: 1, UpgradeAllowed: true}},
	}
	p, err := BuildUpgradePlan(f, "radarr", UpgradeSettings{Count: 1}.Normalize(), planNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.wantedAsked) != 0 || p.Searching != 1 {
		t.Errorf("unexpected: wanted %v, plan %+v", f.wantedAsked, p)
	}
}

func TestUpgradeSettingsStore(t *testing.T) {
	st := NewLibraryStore(t.TempDir())
	got, ok, err := st.UpgradeSettingsFor("abc")
	if err != nil || ok || got.SearchTag != UpgradeDefaultSearchTag {
		t.Fatalf("empty store: %+v %v %v", got, ok, err)
	}
	want := UpgradeSettings{Count: 7, Mode: UpgradeModeCutoff, Order: UpgradeOrderAddedOldest}.Normalize()
	if err := st.SetUpgradeSettings("abc", want); err != nil {
		t.Fatal(err)
	}
	got, ok, err = st.UpgradeSettingsFor("abc")
	if err != nil || !ok || got.Count != 7 || got.Mode != UpgradeModeCutoff || got.Order != UpgradeOrderAddedOldest {
		t.Errorf("round trip: %+v %v %v", got, ok, err)
	}
	if _, _, err := st.UpgradeSettingsFor("../x"); err == nil {
		t.Error("a bad instance id should fail")
	}
}

// Scores are read only for series that pass the filters.
func TestBuildUpgradePlanScoresOnlyThePool(t *testing.T) {
	stats := &arr.ArrSeriesStats{EpisodeFileCount: 1}
	f := &fakeUpgradeReader{
		series: []arr.ArrSeries{
			{ID: 1, Title: "In", Monitored: true, QualityProfileID: 1, Statistics: stats},
			{ID: 2, Title: "Out", Monitored: false, QualityProfileID: 1, Statistics: stats},
		},
		profiles:     []arr.ArrQualityProfile{{ID: 1, UpgradeAllowed: true}},
		episodeFiles: map[int][]arr.ArrEpisodeFile{1: {{SeriesID: 1}}, 2: {{SeriesID: 2}}},
	}
	s := UpgradeSettings{Count: 5, Order: UpgradeOrderScoreLowest}.Normalize()
	if _, err := BuildUpgradePlan(f, "sonarr", s, planNow); err != nil {
		t.Fatal(err)
	}
	if f.episodeCalls != 1 {
		t.Errorf("episode files read for %d series, want 1 (the unmonitored one is filtered out)", f.episodeCalls)
	}
}

// Past the deadline the score read gives up with an error instead of
// outliving the request.
func TestUpgradeEpisodeFilesDeadline(t *testing.T) {
	f := &fakeUpgradeReader{}
	_, err := upgradeEpisodeFiles(f, []int{1, 2, 3}, time.Now().Add(-time.Second), nil)
	if err == nil || f.episodeCalls != 0 {
		t.Errorf("want an error and no reads past the deadline: %v, %d calls", err, f.episodeCalls)
	}
}
