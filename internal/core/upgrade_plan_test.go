package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"clonarr/internal/arr"
)

var planNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func day(y, m, d int) *time.Time {
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return &t
}

func planSettings(count int) UpgradeSettings {
	return UpgradeSettings{Count: count}.Normalize()
}

// item makes a monitored, out item with a release date long ago.
func item(id int, title string, tags ...int) UpgradeItem {
	return UpgradeItem{ID: id, Title: title, Monitored: true, Out: true, Tags: tags,
		QualityProfileID: 1, Released: day(2000, 1, 1)}
}

func planInput(items ...UpgradeItem) UpgradeInput {
	return UpgradeInput{
		AppType:  "radarr",
		Items:    items,
		Profiles: []arr.ArrQualityProfile{{ID: 1, Name: "HD", UpgradeAllowed: true}, {ID: 2, Name: "Frozen"}},
		Now:      planNow,
	}
}

func batchTitles(p *UpgradePlan) string {
	var out []string
	for _, b := range p.Batch {
		t := b.Title
		if b.Held != "" {
			t += "(held)"
		}
		out = append(out, t)
	}
	return strings.Join(out, ",")
}

func mustPlan(t *testing.T, s UpgradeSettings, in UpgradeInput) *UpgradePlan {
	t.Helper()
	p, err := PlanUpgrade(s, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The batch is the next untagged items in title order; already searched
// ones (search tag) are skipped, and the progress counts what is left.
func TestPlanUpgradeTakesTheNextUntaggedInTitleOrder(t *testing.T) {
	in := planInput(item(1, "Delta"), item(2, "Alpha", 9), item(3, "Charlie"), item(4, "Bravo"), item(5, "Echo"))
	in.Tags = []arr.ArrTag{{ID: 9, Label: UpgradeDefaultSearchTag}}
	p := mustPlan(t, planSettings(2), in)
	if got := batchTitles(p); got != "Bravo,Charlie" {
		t.Errorf("batch = %s", got)
	}
	if p.Pool != 5 || p.Untagged != 4 || p.Searching != 2 || p.LeftAfter != 2 || p.RunsLeft != 1 || p.StartsOver {
		t.Errorf("counts wrong: %+v", p)
	}
	if p.MakesSearchTag {
		t.Error("the search tag exists")
	}
}

// When every item has been searched, the run starts a new turn from the top.
func TestPlanUpgradeStartsOverWhenAllAreSearched(t *testing.T) {
	in := planInput(item(1, "Bravo", 9), item(2, "Alpha", 9))
	in.Tags = []arr.ArrTag{{ID: 9, Label: UpgradeDefaultSearchTag}}
	p := mustPlan(t, planSettings(1), in)
	if !p.StartsOver || batchTitles(p) != "Alpha" || p.Untagged != 0 || p.LeftAfter != 1 {
		t.Errorf("want a new turn starting at Alpha: %+v", p)
	}
}

// A missing search tag means nothing has been searched yet; the plan says the
// run will make it.
func TestPlanUpgradeWithoutTheSearchTag(t *testing.T) {
	p := mustPlan(t, planSettings(10), planInput(item(1, "A"), item(2, "B")))
	if !p.MakesSearchTag || p.Untagged != 2 || p.Searching != 2 || p.LeftAfter != 0 || p.RunsLeft != 0 {
		t.Errorf("unexpected: %+v", p)
	}
}

// A held item is listed but does not take a slot: the next one takes it.
func TestPlanUpgradeHeldItemsDoNotTakeASlot(t *testing.T) {
	in := planInput(item(1, "A"), item(2, "B"), item(3, "C"))
	in.Queue = []arr.ArrQueueRecord{
		{MovieID: 1, Added: ptrTime(planNow.Add(-5 * time.Hour)), TrackedDownloadState: "importPending"},
		{MovieID: 3, Added: ptrTime(planNow.Add(-100 * time.Hour)), TrackedDownloadState: "downloading"}, // too old to hold
		{MovieID: 2, TrackedDownloadState: "downloading"},                                                // no date: not held
	}
	p := mustPlan(t, planSettings(2), in)
	if got := batchTitles(p); got != "A(held),B,C" {
		t.Errorf("batch = %s", got)
	}
	if p.Batch[0].Held != "waiting to import, 5h" {
		t.Errorf("held reason = %q", p.Batch[0].Held)
	}
	if p.Searching != 2 {
		t.Errorf("searching = %d", p.Searching)
	}
}

// The Arr removes tags nothing uses: a missing exclude tag leaves out nothing.
func TestPlanUpgradeMissingExcludeTag(t *testing.T) {
	s := planSettings(1)
	s.ExcludeTags = []string{"gone"}
	if got := batchTitles(mustPlan(t, s, planInput(item(1, "A")))); got != "A" {
		t.Errorf("batch = %s", got)
	}
}

// Each filter counts what it left out, once, by the first filter failed.
func TestPlanUpgradeFiltersAndCounts(t *testing.T) {
	unmonitored := item(1, "Unmonitored")
	unmonitored.Monitored = false
	notOut := item(2, "Not out")
	notOut.Out = false
	ignored := item(3, "Ignored", 5, 6)
	untagged := item(4, "No wanted tag")
	otherProfile := item(5, "Other profile", 6)
	otherProfile.QualityProfileID = 2
	tooNew := item(6, "Too new", 6)
	tooNew.Released = day(2026, 12, 1)
	noDate := item(7, "No date", 6)
	noDate.Released = nil
	ok := item(8, "Fine", 6)
	excluded := item(9, "Excluded", 6, 7)

	in := planInput(unmonitored, notOut, ignored, untagged, otherProfile, tooNew, noDate, ok, excluded)
	in.Tags = []arr.ArrTag{{ID: 5, Label: "keep"}, {ID: 6, Label: "upgrade-me"}, {ID: 7, Label: "Remux"}}
	s := UpgradeSettings{Count: 10, IgnoreTag: "Keep", Tags: []string{"upgrade-me"}, ExcludeTags: []string{" remux "},
		QualityProfiles: []int{1}, AgeDays: 30}.Normalize()
	p := mustPlan(t, s, in)
	want := UpgradeLeftOut{Monitored: 1, NotOut: 1, IgnoreTag: 1, Tags: 1, ExcludeTags: 1, Profile: 1, TooNew: 1, NoDate: 1}
	if p.LeftOut != want {
		t.Errorf("left out = %+v, want %+v", p.LeftOut, want)
	}
	if batchTitles(p) != "Fine" {
		t.Errorf("batch = %s", batchTitles(p))
	}
}

// Mode missing does not need the item to be out yet, but it must be on the
// Wanted list.
func TestPlanUpgradeMissingMode(t *testing.T) {
	notOut := item(1, "Upcoming")
	notOut.Out = false
	in := planInput(notOut, item(2, "Not listed"))
	in.Wanted = UpgradeWanted{1: nil}
	s := UpgradeSettings{Count: 5, Mode: UpgradeModeMissing}.Normalize()
	p := mustPlan(t, s, in)
	if batchTitles(p) != "Upcoming" || p.LeftOut.NotWanted != 1 {
		t.Errorf("unexpected: %s %+v", batchTitles(p), p.LeftOut)
	}
}

// Sonarr cutoff: a season search per season with several listed episodes,
// one episode search for the rest.
func TestPlanUpgradeSonarrSearchesListedEpisodes(t *testing.T) {
	in := planInput(item(7, "Show"))
	in.AppType = "sonarr"
	in.Wanted = UpgradeWantedFrom("sonarr", []arr.ArrWantedRecord{
		{ID: 1, SeriesID: 7, SeasonNumber: 1}, {ID: 2, SeriesID: 7, SeasonNumber: 1},
		{ID: 3, SeriesID: 7, SeasonNumber: 2}, {ID: 4, SeriesID: 7, SeasonNumber: 3},
		{ID: 5, SeriesID: 0, SeasonNumber: 1}, // no series: ignored
	})
	s := UpgradeSettings{Count: 5, Mode: UpgradeModeCutoff, SearchBy: UpgradeSearchByEpisodes}.Normalize()
	p := mustPlan(t, s, in)
	if len(p.Batch) != 1 {
		t.Fatalf("batch = %s", batchTitles(p))
	}
	b := p.Batch[0]
	if b.Episodes != 4 || strings.Join(b.Searches, "|") != "season 1 search|2 episode search" {
		t.Errorf("searches = %v, episodes %d", b.Searches, b.Episodes)
	}
	// By seasons (the default): every season with a listed episode.
	s.SearchBy = ""
	p = mustPlan(t, s.Normalize(), in)
	if got := strings.Join(p.Batch[0].Searches, "|"); got != "season 1 search|season 2 search|season 3 search" {
		t.Errorf("by seasons = %s", got)
	}
}

// Seasons still airing are left out by default (modes all and cutoff), and
// searched when asked to; missing mode always searches them.
func TestPlanUpgradeSonarrAiringSeasons(t *testing.T) {
	show := item(7, "Show")
	show.Seasons = []UpgradeSeason{{Number: 0}, {Number: 1, Monitored: true}, {Number: 2, Monitored: true, Airing: true}}
	ended := item(8, "Ended")
	ended.Seasons = []UpgradeSeason{{Number: 1, Monitored: true}}
	fresh := item(9, "Fresh")
	fresh.Seasons = []UpgradeSeason{{Number: 1, Monitored: true, Airing: true}}
	in := planInput(show, ended, fresh)
	in.AppType = "sonarr"

	p := mustPlan(t, planSettings(5), in)
	got := map[string]string{}
	for _, b := range p.Batch {
		got[b.Title] = strings.Join(b.Searches, "|") + fmt.Sprint(b.AiringSkipped)
	}
	if got["Show"] != "season 1 search[2]" || got["Ended"] != "series search[]" || got["Fresh"] != "" || p.LeftOut.Airing != 1 {
		t.Errorf("mode all, skip airing: %v, left out %+v", got, p.LeftOut)
	}

	s := planSettings(5)
	s.Airing = UpgradeAiringSearch
	if p := mustPlan(t, s, in); len(p.Batch) != 3 || p.Batch[2].Searches[0] != "series search" {
		t.Errorf("search airing: %+v", p.Batch)
	}

	in.Wanted = UpgradeWantedFrom("sonarr", []arr.ArrWantedRecord{
		{ID: 1, SeriesID: 7, SeasonNumber: 1}, {ID: 2, SeriesID: 7, SeasonNumber: 2}, {ID: 3, SeriesID: 9, SeasonNumber: 1},
	})
	s = planSettings(5)
	s.Mode = UpgradeModeCutoff
	p = mustPlan(t, s, in)
	if len(p.Batch) != 1 || strings.Join(p.Batch[0].Searches, "|") != "season 1 search" || fmt.Sprint(p.Batch[0].AiringSkipped) != "[2]" || p.LeftOut.Airing != 1 || p.Batch[0].Episodes != 1 {
		t.Errorf("cutoff, skip airing: %+v left out %+v", p.Batch, p.LeftOut)
	}
	s.Mode = UpgradeModeMissing
	if p := mustPlan(t, s, in); len(p.Batch) != 2 {
		t.Errorf("missing searches airing seasons too: %+v", p.Batch)
	}

	// No monitored season, or no season data: a series search, as Sonarr's
	// own series search falls back to monitored episodes.
	bare := item(10, "Bare")
	none := item(11, "None")
	none.Seasons = []UpgradeSeason{{Number: 1, Airing: true}}
	in = planInput(bare, none)
	in.AppType = "sonarr"
	for _, b := range mustPlan(t, planSettings(5), in).Batch {
		if strings.Join(b.Searches, "|") != "series search" {
			t.Errorf("%s: %v", b.Title, b.Searches)
		}
	}
}

func TestUpgradeCommandsPerKind(t *testing.T) {
	got := upgradeCommands(7, []UpgradeSearch{{Kind: "series"}, {Kind: "season", Season: 2}, {Kind: "episodes", Episodes: []int{5, 6}}, {Kind: "movie"}})
	want := []arr.SearchCommand{arr.SeriesSearch(7), arr.SeasonSearch(7, 2), arr.EpisodeSearch([]int{5, 6}), arr.MovieSearch(7)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("commands = %v, want %v", got, want)
	}
}

func TestPlanUpgradeWholeSeriesAndMovieSearches(t *testing.T) {
	in := planInput(item(1, "Show"))
	in.AppType = "sonarr"
	p := mustPlan(t, planSettings(1), in)
	if strings.Join(p.Batch[0].Searches, "|") != "series search" {
		t.Errorf("sonarr all = %v", p.Batch[0].Searches)
	}
	in.AppType = "radarr"
	p = mustPlan(t, planSettings(1), in)
	if strings.Join(p.Batch[0].Searches, "|") != "movie search" {
		t.Errorf("radarr = %v", p.Batch[0].Searches)
	}
}

// Three or more searches already queued or running skip the run; finished
// ones and other commands do not count.
func TestPlanUpgradeSkipsWhenTheArrIsBusy(t *testing.T) {
	in := planInput(item(1, "A"))
	in.Commands = []arr.ArrCommand{
		{Name: "MoviesSearch", Status: "queued"}, {Name: "MoviesSearch", Status: "started"},
		{Name: "RefreshMovie", Status: "started"}, {Name: "MoviesSearch", Status: "completed"},
	}
	if p := mustPlan(t, planSettings(1), in); p.Skipped != "" || p.Busy != 2 {
		t.Errorf("two searches should not skip: %+v", p)
	}
	in.Commands = append(in.Commands, arr.ArrCommand{Name: "CutoffUnmetMoviesSearch", Status: "queued"})
	if p := mustPlan(t, planSettings(1), in); p.Skipped == "" || p.Busy != 3 {
		t.Errorf("three searches should skip: %+v", p)
	}
}

// A profile that does not allow upgrades is flagged on the item.
func TestPlanUpgradeFlagsProfilesWithoutUpgrades(t *testing.T) {
	frozen := item(1, "Frozen")
	frozen.QualityProfileID = 2
	p := mustPlan(t, planSettings(1), planInput(frozen))
	if !p.Batch[0].NoUpgrades {
		t.Error("want NoUpgrades on a profile that does not allow upgrades")
	}
}

func TestPlanUpgradeUnknownTagOrProfile(t *testing.T) {
	s := UpgradeSettings{Count: 1, Tags: []string{"nope"}}.Normalize()
	if _, err := PlanUpgrade(s, planInput(item(1, "A"))); err == nil {
		t.Error("want an error for a tag the Arr does not have")
	}
	s = UpgradeSettings{Count: 1, QualityProfiles: []int{42}}.Normalize()
	if _, err := PlanUpgrade(s, planInput(item(1, "A"))); err == nil {
		t.Error("want an error for a profile the Arr does not have")
	}
	// A missing ignore tag is not an error: nothing has it yet.
	s = UpgradeSettings{Count: 1, IgnoreTag: "skip-me"}.Normalize()
	p, err := PlanUpgrade(s, planInput(item(1, "A")))
	if err != nil || !p.MakesIgnoreTag || p.Searching != 1 {
		t.Errorf("missing ignore tag: %v %+v", err, p)
	}
}

func TestUpgradeSettingsValidate(t *testing.T) {
	good := UpgradeSettings{Count: 10}.Normalize()
	if err := good.Validate(); err != nil {
		t.Fatalf("defaults should be valid: %v", err)
	}
	if good.DelaySeconds != UpgradeDefaultDelay || good.Mode != UpgradeModeAll || good.Monitored != UpgradeMonitoredYes {
		t.Errorf("defaults not filled: %+v", good)
	}
	bad := []UpgradeSettings{
		{Count: 0},
		{Count: UpgradeMaxCount + 1},
		{Count: 1, Mode: "everything"},
		{Count: 1, Monitored: "maybe"},
		{Count: 1, SearchTag: "has space"},
		{Count: 1, IgnoreTag: "Same", SearchTag: "same"},
		{Count: 1, Tags: []string{UpgradeDefaultSearchTag}},
		{Count: 1, ExcludeTags: []string{UpgradeDefaultSearchTag}},
		{Count: 1, Tags: []string{"a"}, ExcludeTags: []string{"A"}},
		{Count: 1, AgeDays: -1},
		{Count: 1, DelaySeconds: -1},
	}
	for i, s := range bad {
		if err := s.Normalize().Validate(); err == nil {
			t.Errorf("case %d should fail: %+v", i, s)
		}
	}
}

func TestUpgradeItemsReleaseDates(t *testing.T) {
	movies := []arr.ArrMovie{
		{ID: 1, InCinemas: day(2020, 5, 1), DigitalRelease: day(2020, 3, 1), HasFile: true},
		{ID: 2, Year: 1999},
		{ID: 3},
	}
	items := UpgradeItemsFromMovies(movies, planNow)
	if !items[0].Released.Equal(*day(2020, 3, 1)) || !items[0].Out {
		t.Errorf("earliest date not used: %+v", items[0])
	}
	if !items[1].Released.Equal(*day(1999, 1, 1)) || items[1].Out {
		t.Errorf("year fallback: %+v", items[1])
	}
	if items[2].Released != nil {
		t.Errorf("no date: %+v", items[2])
	}
	series := []arr.ArrSeries{
		{ID: 1, FirstAired: day(2027, 1, 1)},
		{ID: 2, FirstAired: day(2020, 1, 1)},
		{ID: 3, FirstAired: day(2027, 1, 1), Statistics: &arr.ArrSeriesStats{EpisodeFileCount: 1}},
	}
	si := UpgradeItemsFromSeries(series, planNow)
	if si[0].Out || !si[1].Out || !si[2].Out {
		t.Errorf("out wrong: %v %v %v", si[0].Out, si[1].Out, si[2].Out)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func scored(it UpgradeItem, score int) UpgradeItem {
	it.Score = &score
	return it
}

func added(it UpgradeItem, t *time.Time) UpgradeItem {
	it.Added = *t
	return it
}

// The order decides which untagged items go first; ties and missing values
// fall back to title order, and items without a score or date go last.
func TestPlanUpgradeOrders(t *testing.T) {
	in := planInput(
		added(scored(item(1, "Alpha"), 50), day(2022, 1, 1)),
		added(scored(item(2, "Bravo"), -200), day(2020, 1, 1)),
		item(3, "Charlie"), // no score, no added date
		added(scored(item(4, "Delta"), -200), day(2024, 1, 1)),
	)
	cases := map[string]string{
		UpgradeOrderTitle:       "Alpha,Bravo,Charlie,Delta",
		UpgradeOrderAddedOldest: "Bravo,Alpha,Delta,Charlie",
		UpgradeOrderAddedNewest: "Delta,Alpha,Bravo,Charlie",
		UpgradeOrderScoreLowest: "Bravo,Delta,Alpha,Charlie",
	}
	for order, want := range cases {
		s := UpgradeSettings{Count: 10, Order: order}.Normalize()
		if got := batchTitles(mustPlan(t, s, in)); got != want {
			t.Errorf("%s: got %s, want %s", order, got, want)
		}
	}
	if err := (UpgradeSettings{Count: 1, Order: "random"}).Normalize().Validate(); err == nil {
		t.Error("an unknown order should fail")
	}
}

func TestUpgradeLowestScoresPerSeries(t *testing.T) {
	scores := UpgradeLowestScores([]arr.ArrEpisodeFile{
		{SeriesID: 1, CustomFormatScore: 100}, {SeriesID: 1, CustomFormatScore: -8200},
		{SeriesID: 2, CustomFormatScore: 0},
	})
	if scores[1] != -8200 || scores[2] != 0 || len(scores) != 2 {
		t.Errorf("scores = %v", scores)
	}
	items := []UpgradeItem{{ID: 1}, {ID: 3}}
	UpgradeSetScores(items, scores)
	if items[0].Score == nil || *items[0].Score != -8200 || items[1].Score != nil {
		t.Errorf("set scores wrong: %+v", items)
	}
}

// The age limit and "has aired" compare calendar days, as the script does:
// released exactly AgeDays ago counts, whatever the time of day.
func TestPlanUpgradeAgeUsesCalendarDays(t *testing.T) {
	edge := item(1, "Edge")
	late := time.Date(2026, 12, 4, 23, 30, 0, 0, time.UTC) // planNow is the 9th, 12:00
	edge.Released = &late
	s := UpgradeSettings{Count: 5, AgeDays: 5}.Normalize()
	if p := mustPlan(t, s, planInput(edge)); p.Searching != 1 {
		t.Errorf("released 5 calendar days ago should pass: %+v", p.LeftOut)
	}
	later := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	si := UpgradeItemsFromSeries([]arr.ArrSeries{{ID: 1, FirstAired: &later}}, planNow)
	if !si[0].Out {
		t.Error("a series airing later today counts as out, as in the script")
	}
}

// A tag or profile missing from the Arr is a settings error, so the API can
// tell it from a failed read.
func TestPlanUpgradeSettingsErrorType(t *testing.T) {
	s := UpgradeSettings{Count: 1, Tags: []string{"gone"}}.Normalize()
	_, err := PlanUpgrade(s, planInput(item(1, "A")))
	var se *UpgradeSettingsError
	if !errors.As(err, &se) {
		t.Fatalf("want an UpgradeSettingsError, got %v", err)
	}
}

func TestPlanUpgradeSkipsWhenTheInstanceCannotSearch(t *testing.T) {
	in := planInput(item(1, "Alpha"))
	const auto = "#no-indexers-available-with-automatic-search-enabled-sonarr-will-not-provide-any-automatic-search-results"
	for _, h := range []arr.ArrHealth{
		{Source: "IndexerRssCheck", Type: "warning"},
		{Source: "IndexerSearchCheck", Type: "warning", WikiURL: "#no-indexers-available-with-interactive-search-enabled"},
		{Source: "IndexerStatusCheck", Type: "warning"},
		{Source: "DownloadClientCheck", Type: "error", WikiURL: "#unable-to-communicate-with-download-client"},
		{Source: "DownloadClientStatusCheck", Type: "warning"},
	} {
		in.Health = []arr.ArrHealth{h}
		if p := mustPlan(t, planSettings(5), in); p.Skipped != "" {
			t.Errorf("%s %s %s should not stop it: %q", h.Source, h.Type, h.WikiURL, p.Skipped)
		}
	}
	for _, h := range []arr.ArrHealth{
		{Source: "IndexerSearchCheck", Type: "warning", WikiURL: auto},
		{Source: "IndexerSearchCheck", Type: "warning", WikiURL: "#indexers-are-unavailable-due-to-failures"},
		{Source: "IndexerStatusCheck", Type: "error"},
		{Source: "DownloadClientCheck", Type: "warning", WikiURL: "#no-download-client-is-available"},
		{Source: "DownloadClientStatusCheck", Type: "error"},
	} {
		in.Health = []arr.ArrHealth{h}
		if p := mustPlan(t, planSettings(5), in); p.Skipped == "" {
			t.Errorf("%s %s should skip the run", h.Source, h.WikiURL)
		}
	}
	in.Health = []arr.ArrHealth{{Source: "DownloadClientCheck", Type: "warning"}, {Source: "IndexerSearchCheck", Type: "warning", WikiURL: auto}}
	if p := mustPlan(t, planSettings(5), in); !strings.Contains(p.Skipped, "indexer") {
		t.Errorf("no indexers should be named first: %q", p.Skipped)
	}
}

// What is left of items searched in part goes first, also when a season now
// asks for another kind of search.
func TestPlanUpgradeBegunItems(t *testing.T) {
	s := UpgradeSettings{Count: 3, Mode: UpgradeModeCutoff, SearchBy: UpgradeSearchByEpisodes}.Normalize()
	in := planInput(item(1, "A"), item(2, "B"), item(3, "C"))
	in.AppType = "sonarr"
	in.Wanted = UpgradeWanted{
		1: {{ID: 11, Season: 1}, {ID: 12, Season: 1}},
		2: {{ID: 21, Season: 1}, {ID: 22, Season: 1}, {ID: 31, Season: 2}, {ID: 41, Season: 3}, {ID: 42, Season: 3}},
		3: {{ID: 51, Season: 1}},
	}
	in.Begun = map[int]UpgradeDone{2: {Seasons: []int{1}, Episodes: []int{41}}, 9: {Seasons: []int{1}}}
	p := mustPlan(t, s, in)
	if got := batchTitles(p); got != "B,A,C" {
		t.Fatalf("batch = %s", got)
	}
	// Season 1 and episode 41 are done: episodes 31 and 42 are left.
	if u := p.Batch[0].Units; len(u) != 1 || u[0].Kind != "episodes" || len(u[0].Episodes) != 2 || u[0].Episodes[0] != 31 || u[0].Episodes[1] != 42 {
		t.Errorf("left of B: %+v", u)
	}
	if len(p.Begun) != 1 || p.Begun[0] != 2 || p.Batch[0].Episodes != 2 || p.Batch[1].Episodes != 2 {
		t.Errorf("begun = %v, episodes %d and %d", p.Begun, p.Batch[0].Episodes, p.Batch[1].Episodes)
	}
	// Nothing left of B: it only needs its tag, and A's search is out already.
	in.Wanted[2] = in.Wanted[2][:2]
	in.Finishing = 1
	if p = mustPlan(t, s, in); batchTitles(p) != "C" || p.Untagged != 1 || len(p.BegunDone) != 1 || len(p.Begun) != 0 {
		t.Errorf("nothing left: %s, %+v", batchTitles(p), p)
	}
}

// Begun season by season because one was airing, it goes on that way when
// none is any more.
func TestPlanUpgradeBegunSeriesGoesOnBySeason(t *testing.T) {
	s := UpgradeSettings{Count: 1, Mode: UpgradeModeAll}.Normalize()
	it := item(1, "A")
	it.Seasons = []UpgradeSeason{{Number: 3, Monitored: true}, {Number: 1, Monitored: true}, {Number: 2, Monitored: true}, {Number: 4}}
	in := planInput(it)
	in.AppType = "sonarr"
	in.Begun = map[int]UpgradeDone{1: {Seasons: []int{1}}}
	if got := strings.Join(mustPlan(t, s, in).Batch[0].Searches, ","); got != "season 2 search,season 3 search" {
		t.Errorf("searches = %s", got)
	}
}

// The title filter keeps only titles containing it, capitals aside, and
// counts the rest as left out.
func TestPlanUpgradeTitleFilter(t *testing.T) {
	s := planSettings(5)
	s.TitleFilter = "  alien "
	s = s.Normalize()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	p := mustPlan(t, s, planInput(item(1, "Alien"), item(2, "Aliens"), item(3, "Heat"), item(4, "Predator vs ALIEN")))
	if got := batchTitles(p); got != "Alien,Aliens,Predator vs ALIEN" {
		t.Fatalf("batch %q", got)
	}
	if p.LeftOut.Title != 1 || p.Pool != 3 {
		t.Fatalf("left out %d, pool %d", p.LeftOut.Title, p.Pool)
	}
	s.TitleFilter = strings.Repeat("é", TitleFilterMax)
	if err := s.Validate(); err != nil {
		t.Fatalf("%d characters should do: %v", TitleFilterMax, err)
	}
	s.TitleFilter += "x"
	if s.Validate() == nil {
		t.Fatal("too long a filter was let through")
	}
}

// Not allowed first: a quality the profile does not allow, or a format
// scored -10000 or lower, puts the item first; the order sorts the rest
// and within the first part. A format only a little negative does not.
func TestPlanUpgradeNotAllowedFirst(t *testing.T) {
	s := planSettings(5)
	s.NotAllowedFirst = true
	in := planInput(item(1, "Alpha"), item(2, "Bravo"), item(3, "Charlie"), item(4, "Delta"), item(5, "Echo"), item(6, "Foxtrot"))
	q := func(id int, name string) *arr.ArrQualityRef { return &arr.ArrQualityRef{ID: id, Name: name} }
	in.Profiles = []arr.ArrQualityProfile{{ID: 1, UpgradeAllowed: true,
		Items: []arr.ArrQualityItem{
			{Quality: q(7, "Bluray-1080p"), Allowed: true},
			{Quality: q(19, "WEBDL-2160p"), Allowed: false},
			{Quality: q(0, "Unknown"), Allowed: false},
			{Name: "WEB 1080p", Allowed: true, Items: []arr.ArrQualityItem{{Quality: q(3, "WEBDL-1080p")}, {Quality: q(15, "WEBRip-1080p")}}},
		},
		FormatItems: []arr.ArrProfileFormatItem{{Format: 40, Name: "SDR", Score: -10000}, {Format: 41, Name: "x265", Score: -50}},
	}}
	in.Files = func(ids []int) ([]UpgradePlanFile, error) {
		return []UpgradePlanFile{
			{ItemID: 1, Quality: q(7, "Bluray-1080p"), Formats: []arr.ArrCFRef{{ID: 41, Name: "x265"}}},
			{ItemID: 2, Quality: q(15, "WEBRip-1080p")},
			{ItemID: 3, Quality: q(7, "Bluray-1080p"), Formats: []arr.ArrCFRef{{ID: 40, Name: "SDR"}}},
			{ItemID: 5, Quality: q(19, "WEBDL-2160p")},
			{ItemID: 6, Quality: q(0, "Unknown")},
			{ItemID: 4},
		}, nil
	}
	s.Count = 6
	p := mustPlan(t, s, in)
	if got := batchTitles(p); got != "Charlie,Echo,Foxtrot,Alpha,Bravo,Delta" {
		t.Fatalf("batch %q", got)
	}
	if p.NotAllowed != 3 || p.Batch[0].NotAllowed != "SDR scored -10000" || p.Batch[1].NotAllowed != "quality WEBDL-2160p" {
		t.Fatalf("not allowed %d: %+v", p.NotAllowed, p.Batch[:2])
	}
	s.NotAllowedFirst = false
	if got := batchTitles(mustPlan(t, s, in)); got != "Alpha,Bravo,Charlie,Delta,Echo,Foxtrot" {
		t.Fatalf("off: batch %q", got)
	}
}

// Season threshold: a season search per season with enough episodes
// monitored and something aired; specials left out; a series with no
// season left is in the batch without searches and takes no slot.
func TestPlanUpgradeSeasonThreshold(t *testing.T) {
	aired := day(2020, 1, 1)
	future := day(2030, 1, 1)
	ep := func(season int, mon bool, air *time.Time) arr.ArrEpisode {
		return arr.ArrEpisode{SeasonNumber: season, Monitored: mon, AirDateUtc: air}
	}
	show := item(1, "Show")
	show.Seasons = []UpgradeSeason{{Number: 0, Monitored: true}, {Number: 1, Monitored: true}, {Number: 2, Monitored: true}, {Number: 3, Monitored: true}, {Number: 4}}
	sparse := item(2, "Sparse")
	sparse.Seasons = []UpgradeSeason{{Number: 1, Monitored: true}}
	other := item(3, "Zed")
	other.Seasons = []UpgradeSeason{{Number: 1, Monitored: true}}
	eps := map[int][]arr.ArrEpisode{
		1: {ep(0, true, aired), ep(1, true, aired), ep(1, true, aired), ep(1, false, aired), ep(2, true, aired), ep(2, false, aired), ep(2, false, aired),
			ep(3, true, future), ep(4, true, aired)},
		2: {ep(1, false, aired), ep(1, true, aired), ep(1, false, aired), ep(1, false, aired)},
		3: {ep(1, true, aired)},
	}
	in := planInput(show, sparse, other)
	in.AppType = "sonarr"
	calls := 0
	in.Episodes = func(id int) ([]arr.ArrEpisode, error) { calls++; return eps[id], nil }
	s := planSettings(2)
	s.SeasonThreshold = 50
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	p := mustPlan(t, s, in)
	got := map[string]string{}
	for _, b := range p.Batch {
		got[b.Title] = strings.Join(b.Searches, "|") + fmt.Sprint(b.Below, b.NoSeason)
	}
	if got["Show"] != "season 1 search[season 2: 1 of 3 episodes monitored (33%) season 3: nothing aired yet] false" ||
		got["Sparse"] != "[season 1: 1 of 4 episodes monitored (25%)] true" || got["Zed"] != "season 1 search[] false" {
		t.Fatalf("batch: %v", got)
	}
	if p.Searching != 2 || p.Tagging != 1 || calls != 3 || p.LeftAfter != 0 {
		t.Fatalf("searching %d, tagging %d, episode reads %d, left after %d", p.Searching, p.Tagging, calls, p.LeftAfter)
	}
	// A series whose episodes cannot be read waits, as a held one does.
	in.Episodes = func(id int) ([]arr.ArrEpisode, error) {
		if id == 1 {
			return nil, errors.New("404")
		}
		return eps[id], nil
	}
	p = mustPlan(t, s, in)
	if p.Batch[0].Held == "" || p.Searching != 1 || p.Tagging != 1 {
		t.Fatalf("read error: %+v, searching %d", p.Batch, p.Searching)
	}
	in.Episodes = func(id int) ([]arr.ArrEpisode, error) { calls++; return eps[id], nil }
	// Off, or another mode: no episode reads, the series search as before.
	calls = 0
	if p := mustPlan(t, planSettings(2), in); calls != 0 || p.Batch[0].Searches[0] != "series search" {
		t.Fatalf("off: %d reads, %+v", calls, p.Batch)
	}
	s.SeasonThreshold = 101
	if s.Validate() == nil {
		t.Fatal("101% was let through")
	}
}
