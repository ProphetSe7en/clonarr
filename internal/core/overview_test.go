package core

import (
	"errors"
	"testing"
	"time"

	"clonarr/internal/arr"
)

type fakeOverview struct {
	movies   []arr.ArrMovie
	series   []arr.ArrSeries
	mfiles   []arr.ArrMovieFile
	efiles   map[int][]arr.ArrEpisodeFile
	failEp   int
	profiles []arr.ArrQualityProfile
}

func (f *fakeOverview) ListMovies() ([]arr.ArrMovie, error)  { return f.movies, nil }
func (f *fakeOverview) ListSeries() ([]arr.ArrSeries, error) { return f.series, nil }
func (f *fakeOverview) ListTags() ([]arr.ArrTag, error) {
	return []arr.ArrTag{{ID: 1, Label: "kids"}}, nil
}
func (f *fakeOverview) ListProfiles() ([]arr.ArrQualityProfile, error)       { return f.profiles, nil }
func (f *fakeOverview) ListMovieFiles(ids []int) ([]arr.ArrMovieFile, error) { return f.mfiles, nil }
func (f *fakeOverview) ListEpisodeFiles(id int) ([]arr.ArrEpisodeFile, error) {
	if id == f.failEp {
		return nil, errors.New("boom")
	}
	return f.efiles[id], nil
}

func q(name, source, mod string, res int) *arr.ArrFileQuality {
	return &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: name, Source: source, Modifier: mod, Resolution: res}}
}

var ovProfiles = []arr.ArrQualityProfile{
	{ID: 1, Name: "UHD", MinFormatScore: 0, CutoffFormatScore: 10000, UpgradeAllowed: true},
	{ID: 2, Name: "anime", MinFormatScore: 100, CutoffFormatScore: 500, UpgradeAllowed: false},
}

func TestReadOverviewRadarr(t *testing.T) {
	f := &fakeOverview{profiles: ovProfiles,
		movies: []arr.ArrMovie{
			{ID: 1, Title: "A", Year: 2020, TmdbID: 5, QualityProfileID: 1, HasFile: true, Monitored: true, Tags: []int{1}},
			{ID: 2, Title: "B", QualityProfileID: 2, HasFile: true},
			{ID: 3, Title: "C", QualityProfileID: 1, Monitored: true},
		},
		mfiles: []arr.ArrMovieFile{
			{MovieID: 1, Size: 50, CustomFormatScore: 2000, Quality: q("Remux-2160p", "bluray", "remux", 2160)},
			{MovieID: 2, Size: 5, CustomFormatScore: 50, Quality: q("WEBDL-1080p", "webdl", "none", 1080)},
		}}
	d, err := ReadOverview(f, Instance{ID: "x", Type: "radarr"}, map[int]bool{1: true}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := d.Rows[0], d.Rows[1], d.Rows[2]
	if a.Res != 2160 || a.Source != "remux" || a.Band != 1 || a.Cut != 1 || a.Key != "tmdb:5" || len(a.Tags) != 1 {
		t.Errorf("A: %+v", a)
	}
	if b.Source != "web" || b.Band != 0 || b.Cut != 0 {
		t.Errorf("B (no upgrades in its profile): %+v", b)
	}
	if c.N != 0 || c.Res != 0 || !c.Mon {
		t.Errorf("C: %+v", c)
	}
	if d.Profiles[0].Name != "anime" || !d.Profiles[1].Synced || d.Profiles[0].Synced {
		t.Errorf("profiles: %+v", d.Profiles)
	}
}

func TestReadOverviewSonarr(t *testing.T) {
	f := &fakeOverview{profiles: ovProfiles, failEp: 3,
		series: []arr.ArrSeries{
			{ID: 1, Title: "S", QualityProfileID: 1, Monitored: true, Statistics: &arr.ArrSeriesStats{EpisodeCount: 5, EpisodeFileCount: 3}},
			{ID: 2, Title: "Empty", QualityProfileID: 1, Statistics: &arr.ArrSeriesStats{}},
			{ID: 3, Title: "Broken", QualityProfileID: 1, Statistics: &arr.ArrSeriesStats{EpisodeFileCount: 1}},
		},
		efiles: map[int][]arr.ArrEpisodeFile{1: {
			{Size: 1, CustomFormatScore: 10, Quality: q("WEBDL-1080p", "web", "", 1080)},
			{Size: 2, CustomFormatScore: 20, Quality: q("WEBDL-1080p", "web", "", 1080)},
			{Size: 3, CustomFormatScore: 20000, QualityCutoffNotMet: true, Quality: q("Bluray-2160p Remux", "blurayRaw", "", 2160)},
		}}}
	d, err := ReadOverview(f, Instance{ID: "x", Type: "sonarr"}, nil, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d.Failed != 1 || len(d.Rows) != 3 {
		t.Fatalf("failed %d rows %+v", d.Failed, d.Rows)
	}
	web, remux, empty := d.Rows[0], d.Rows[1], d.Rows[2]
	if web.N != 2 || web.Size != 3 || web.Cut != 2 || web.Miss != 2 {
		t.Errorf("web group: %+v", web)
	}
	if remux.Source != "remux" || remux.Band != 2 || remux.Cut != 1 || remux.Miss != 0 {
		t.Errorf("remux group: %+v", remux)
	}
	if empty.N != 0 || empty.Title != "Empty" {
		t.Errorf("empty: %+v", empty)
	}
}

func TestValidateOverviewCards(t *testing.T) {
	ok := []OverviewCard{{ID: "n-all", Kind: "num", Set: "all"}, {ID: "p", Kind: "profiles", Metric: "cutoff"}, {ID: "b", Kind: "bars", Bars: []string{"score"}}}
	if err := ValidateOverviewCards(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]OverviewCard{
		{{ID: "a"}, {ID: "a"}},
		{{ID: "a", Kind: "pie"}},
		{{ID: "a", Bars: []string{"bitrate"}}},
		{{ID: "a", Props: []string{"Bad Key"}}},
		{{ID: "a", Metric: "x"}},
	} {
		if ValidateOverviewCards(bad) == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

func TestOverviewHdrAndAudio(t *testing.T) {
	hdr := map[string]string{
		"": "sdr", "DV HDR10": "dv-hdr10", "DV HDR10Plus": "dv-hdr10p", "DV": "dv", "DV HLG": "dv-hlg", "DV SDR": "dv-sdr",
		"HDR10Plus": "hdr10p", "HDR10": "hdr10", "PQ": "hdr", "HLG": "hdr",
	}
	for in, want := range hdr {
		if got := OverviewHdr(in); got != want {
			t.Errorf("OverviewHdr(%q) = %q, want %q", in, got, want)
		}
	}
	audio := []struct {
		in, codec string
		atmos     bool
	}{
		{"TrueHD Atmos", "TrueHD", true}, {"EAC3 Atmos", "EAC3", true},
		{"DTS-HD MA", "DTS-HD MA", false}, {"DTS-X", "DTS-X", false}, {"", "", false},
	}
	for _, a := range audio {
		c, at := OverviewAudio(a.in)
		if c != a.codec || at != a.atmos {
			t.Errorf("OverviewAudio(%q) = %q %v, want %q %v", a.in, c, at, a.codec, a.atmos)
		}
	}
}
