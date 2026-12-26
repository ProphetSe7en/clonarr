package core

// upgrade_plan.go: which movies or series the next Upgrade Search run would
// search, and why the rest are left out. Pure: it works on what the Arr
// answered (items, tags, Wanted lists, queue, commands) and changes nothing.
// The rotation works as in riyu963's arr_upgrade_search.py: each searched
// item gets the search tag, and the run that searches the last untagged one
// takes the tag off them all, so the whole library is searched in turn.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"clonarr/internal/arr"
)

// Upgrade Search modes.
const (
	UpgradeModeAll     = "all"     // every item that is out
	UpgradeModeCutoff  = "cutoff"  // only items on Wanted > Cutoff Unmet
	UpgradeModeMissing = "missing" // only items on Wanted > Missing
)

// Orders the untagged items are searched in within a turn.
const (
	UpgradeOrderTitle       = "title"        // by sort title, as the script
	UpgradeOrderAddedOldest = "added-oldest" // added to the Arr longest ago first
	UpgradeOrderAddedNewest = "added-newest" // added most recently first
	UpgradeOrderScoreLowest = "score-lowest" // lowest custom format score first
)

// Monitored filter values.
const (
	UpgradeMonitoredYes = "yes"
	UpgradeMonitoredAny = "any"
	UpgradeMonitoredNo  = "no"
)

const (
	// UpgradeMaxCount is the most items one run may search.
	UpgradeMaxCount = 500
	// UpgradeDefaultSearchTag marks an item searched in the current turn.
	UpgradeDefaultSearchTag = "clonarr-upgrade-searched"
	// UpgradeHeldHours: an item with a download in the queue added less
	// than this long ago is left alone, so a search cannot grab a second copy.
	UpgradeHeldHours = 72
	// UpgradeMaxBusy: a run is skipped while the Arr already has this many
	// searches queued or running.
	UpgradeMaxBusy = 3
	// UpgradeDefaultDelay is the pause between two searches, in seconds,
	// after the first has finished. UpgradeMinDelay is the least allowed.
	UpgradeMinDelay     = 1
	UpgradeDefaultDelay = 5
)

// upgradeSearchCommands are the Arr commands that count as a search when
// deciding whether the Arr is busy.
var upgradeSearchCommands = map[string]bool{
	"SeriesSearch": true, "SeasonSearch": true, "EpisodeSearch": true,
	"MissingEpisodeSearch": true, "CutoffUnmetEpisodeSearch": true,
	"MoviesSearch": true, "MissingMoviesSearch": true, "CutoffUnmetMoviesSearch": true,
}

// tagLabelRe is what the Arr accepts as a tag label.
var tagLabelRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// ValidTagLabel reports whether label is a lower-case tag label the Arr
// accepts, at most 100 characters.
func ValidTagLabel(label string) bool {
	return len(label) <= 100 && tagLabelRe.MatchString(label)
}

// UpgradeSettings are one instance's Upgrade Search settings.
type UpgradeSettings struct {
	// Count is how many items one run searches, 1 to UpgradeMaxCount.
	Count int `json:"count"`
	// Mode is all, cutoff or missing.
	Mode string `json:"mode"`
	// Monitored is yes, any or no.
	Monitored string `json:"monitored"`
	// Tags: only items with any of these Arr tags (labels). Empty: all.
	Tags []string `json:"tags,omitempty"`
	// ExcludeTags: never items with any of these Arr tags (labels).
	ExcludeTags []string `json:"excludeTags,omitempty"`
	// QualityProfiles: only items with one of these profile ids. Empty: all.
	QualityProfiles []int `json:"qualityProfiles,omitempty"`
	// IgnoreTag: items with this Arr tag are never searched.
	IgnoreTag string `json:"ignoreTag,omitempty"`
	// TitleFilter: only items whose title contains it, capitals aside.
	// Empty: all.
	TitleFilter string `json:"titleFilter,omitempty"`
	// SearchTag marks an item searched in the current turn.
	SearchTag string `json:"searchTag,omitempty"`
	// AgeDays: only items released at least this many days ago. 0: off.
	AgeDays int `json:"ageDays,omitempty"`
	// MaxGrabs: a run stops once this many searches grabbed something.
	// 0: no limit.
	MaxGrabs int `json:"maxGrabs,omitempty"`
	// Order is the order untagged items are searched in. The rotation still
	// covers every item each turn; the order only decides which go first.
	Order string `json:"order,omitempty"`
	// NotAllowedFirst puts the items whose file their quality profile does
	// not allow first, the chosen Order still sorting within each part: a
	// quality the profile does not allow, or a custom format scored
	// UpgradeUnwantedScore or lower.
	NotAllowedFirst bool `json:"notAllowedFirst,omitempty"`
	// DelaySeconds is the pause between searches, at least UpgradeMinDelay.
	DelaySeconds int `json:"delaySeconds,omitempty"`
	// SearchBy (Sonarr, listed episodes): seasons gives each season with a
	// listed episode a season search; episodes searches as Sonarr's Wanted
	// search does (a season with one listed episode gets an episode search).
	// Empty: seasons.
	SearchBy string `json:"searchBy,omitempty"`
	// Airing (Sonarr, modes all and cutoff): skip leaves out seasons with an
	// episode still to air; search searches them too. Empty: skip.
	Airing string `json:"airing,omitempty"`
	// SeasonThreshold (Sonarr, mode all), 1 to 100: search season by season,
	// only the seasons with at least this percent of their episodes
	// monitored. Specials and seasons with nothing aired are left out, and a
	// series with no season left is tagged without a search. 0: off, one
	// series search as before.
	SeasonThreshold int `json:"seasonThreshold,omitempty"`
	// Auto runs the search on its own every EveryHours hours.
	Auto       bool `json:"auto,omitempty"`
	EveryHours int  `json:"everyHours,omitempty"`
	// StartAt (HH:MM, local time) puts the automatic runs on fixed times of
	// day: StartAt, then every EveryHours hours round the clock. Empty: the
	// first run is one interval after saving. Needs an interval that fits a
	// day (1, 2, 3, 4, 6, 8, 12 or 24 hours).
	StartAt string `json:"startAt,omitempty"`
	// QuietFrom and QuietTo (HH:MM, local time) are quiet hours: no
	// automatic run starts between them, and one still going stops before
	// its next search. The span may pass midnight. Both empty: off. Search
	// now is not held back.
	QuietFrom string `json:"quietFrom,omitempty"`
	QuietTo   string `json:"quietTo,omitempty"`
}

// UpgradeUnwantedScore: a custom format scored this or lower marks a file
// its profile does not allow (TRaSH's unwanted level).
const UpgradeUnwantedScore = -10000

// Automatic runs: every 1 to 168 hours, 6 by default.
const (
	UpgradeDefaultEveryHours = 6
	UpgradeMaxEveryHours     = 168
)

// Sonarr search choices.
const (
	UpgradeSearchBySeasons  = "seasons"
	UpgradeSearchByEpisodes = "episodes"
	UpgradeAiringSkip       = "skip"
	UpgradeAiringSearch     = "search"
)

// Normalize fills the defaults for fields left empty.
func (s UpgradeSettings) Normalize() UpgradeSettings {
	if s.Mode == "" {
		s.Mode = UpgradeModeAll
	}
	if s.Monitored == "" {
		s.Monitored = UpgradeMonitoredYes
	}
	s.SearchTag = strings.ToLower(strings.TrimSpace(s.SearchTag))
	if s.SearchTag == "" {
		s.SearchTag = UpgradeDefaultSearchTag
	}
	s.IgnoreTag = strings.ToLower(strings.TrimSpace(s.IgnoreTag))
	s.TitleFilter = strings.TrimSpace(s.TitleFilter)
	s.Tags = normalizeTagLabels(s.Tags)
	s.ExcludeTags = normalizeTagLabels(s.ExcludeTags)
	if s.DelaySeconds == 0 {
		s.DelaySeconds = UpgradeDefaultDelay
	}
	if s.Order == "" {
		s.Order = UpgradeOrderTitle
	}
	if s.SearchBy == "" {
		s.SearchBy = UpgradeSearchBySeasons
	}
	if s.Airing == "" {
		s.Airing = UpgradeAiringSkip
	}
	if s.EveryHours == 0 {
		s.EveryHours = UpgradeDefaultEveryHours
	}
	s.StartAt = strings.TrimSpace(s.StartAt)
	s.QuietFrom = strings.TrimSpace(s.QuietFrom)
	s.QuietTo = strings.TrimSpace(s.QuietTo)
	return s
}

// quietSpan returns the quiet hours as minutes of the day; ok false when
// they are off or not valid.
func (s UpgradeSettings) quietSpan() (from, to int, ok bool) {
	if s.QuietFrom == "" || s.QuietTo == "" {
		return 0, 0, false
	}
	f, err1 := time.Parse("15:04", s.QuietFrom)
	t, err2 := time.Parse("15:04", s.QuietTo)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	from, to = f.Hour()*60+f.Minute(), t.Hour()*60+t.Minute()
	return from, to, from != to
}

// UpgradeInQuiet says whether t falls in the quiet hours, by the wall
// clock in loc.
func UpgradeInQuiet(s UpgradeSettings, t time.Time, loc *time.Location) bool {
	from, to, ok := s.quietSpan()
	if !ok {
		return false
	}
	lt := t.In(loc)
	m := lt.Hour()*60 + lt.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// upgradeQuietEnd is when the quiet hours around t end.
func upgradeQuietEnd(s UpgradeSettings, t time.Time, loc *time.Location) time.Time {
	_, to, _ := s.quietSpan()
	lt := t.In(loc)
	end := time.Date(lt.Year(), lt.Month(), lt.Day(), to/60, to%60, 0, 0, loc)
	if !end.After(lt) {
		end = time.Date(lt.Year(), lt.Month(), lt.Day()+1, to/60, to%60, 0, 0, loc)
	}
	return end
}

// startClock parses StartAt; ok false when it is empty or not HH:MM.
func (s UpgradeSettings) startClock() (h, m int, ok bool) {
	if s.StartAt == "" {
		return 0, 0, false
	}
	t, err := time.Parse("15:04", s.StartAt)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// UpgradeNextFrom is when the next automatic run comes after now: the next
// fixed time of day when StartAt is set, otherwise one interval from now.
// A time in the quiet hours moves on: to the first start time after them,
// or to when they end.
func UpgradeNextFrom(s UpgradeSettings, now time.Time, loc *time.Location) time.Time {
	next := upgradeNextSlot(s, now, loc)
	for i := 0; i < 48 && UpgradeInQuiet(s, next, loc); i++ {
		if _, _, ok := s.startClock(); !ok || 24%max(s.EveryHours, 1) != 0 {
			return upgradeQuietEnd(s, next, loc).UTC()
		}
		next = upgradeNextSlot(s, next, loc)
	}
	if UpgradeInQuiet(s, next, loc) {
		return upgradeQuietEnd(s, next, loc).UTC()
	}
	return next
}

func upgradeNextSlot(s UpgradeSettings, now time.Time, loc *time.Location) time.Time {
	every := s.EveryHours
	if every < 1 {
		every = UpgradeDefaultEveryHours
	}
	h, m, ok := s.startClock()
	if !ok || 24%every != 0 {
		return now.Add(time.Duration(every) * time.Hour).UTC()
	}
	t := now.In(loc)
	var best time.Time
	// The slots of yesterday, today and tomorrow, by the clock on the wall,
	// so a daylight saving change does not move them.
	for day := -1; day <= 1; day++ {
		for k := 0; k < 24/every; k++ {
			c := time.Date(t.Year(), t.Month(), t.Day()+day, h+k*every, m, 0, 0, loc)
			if c.After(t) && (best.IsZero() || c.Before(best)) {
				best = c
			}
		}
	}
	return best.UTC()
}

func normalizeTagLabels(in []string) []string {
	out := make([]string, 0, len(in))
	for _, t := range in {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Validate checks normalized settings.
func (s UpgradeSettings) Validate() error {
	if s.Count < 1 || s.Count > UpgradeMaxCount {
		return fmt.Errorf("searches per run must be 1 to %d", UpgradeMaxCount)
	}
	switch s.Mode {
	case UpgradeModeAll, UpgradeModeCutoff, UpgradeModeMissing:
	default:
		return fmt.Errorf("unknown mode %q", s.Mode)
	}
	switch s.Order {
	case UpgradeOrderTitle, UpgradeOrderAddedOldest, UpgradeOrderAddedNewest, UpgradeOrderScoreLowest:
	default:
		return fmt.Errorf("unknown order %q", s.Order)
	}
	switch s.Monitored {
	case UpgradeMonitoredYes, UpgradeMonitoredAny, UpgradeMonitoredNo:
	default:
		return fmt.Errorf("unknown monitored value %q", s.Monitored)
	}
	switch s.SearchBy {
	case "", UpgradeSearchBySeasons, UpgradeSearchByEpisodes:
	default:
		return fmt.Errorf("unknown search-by value %q", s.SearchBy)
	}
	switch s.Airing {
	case "", UpgradeAiringSkip, UpgradeAiringSearch:
	default:
		return fmt.Errorf("unknown airing value %q", s.Airing)
	}
	if !tagLabelRe.MatchString(s.SearchTag) {
		return fmt.Errorf("the search tag can only have letters, digits and -")
	}
	if s.IgnoreTag != "" && !tagLabelRe.MatchString(s.IgnoreTag) {
		return fmt.Errorf("the ignore tag can only have letters, digits and -")
	}
	if s.IgnoreTag == s.SearchTag {
		return fmt.Errorf("the search tag cannot also be the ignore tag: every item searched would be ignored from then on")
	}
	for _, t := range s.Tags {
		if t == s.SearchTag {
			return fmt.Errorf("the search tag cannot also be one of the tags to search: each turn would only search what the last one did")
		}
	}
	for _, t := range s.ExcludeTags {
		if t == s.SearchTag {
			return fmt.Errorf("the search tag cannot also be a tag to leave out: everything searched would drop out and the turn would never end")
		}
		for _, w := range s.Tags {
			if t == w {
				return fmt.Errorf("the tag %q cannot be both searched and left out", t)
			}
		}
	}
	if utf8.RuneCountInString(s.TitleFilter) > TitleFilterMax {
		return fmt.Errorf("the title filter can be at most %d characters", TitleFilterMax)
	}
	if s.SeasonThreshold < 0 || s.SeasonThreshold > 100 {
		return fmt.Errorf("the season threshold must be 0 to 100 percent")
	}
	if s.AgeDays < 0 || s.MaxGrabs < 0 {
		return fmt.Errorf("age and max grabs cannot be negative")
	}
	if s.Auto && (s.EveryHours < 1 || s.EveryHours > UpgradeMaxEveryHours) {
		return fmt.Errorf("automatic runs must be every 1 to %d hours", UpgradeMaxEveryHours)
	}
	if s.StartAt != "" {
		if _, _, ok := s.startClock(); !ok {
			return fmt.Errorf("the start time must be HH:MM, e.g. 12:00")
		}
		if s.Auto && 24%s.EveryHours != 0 {
			return fmt.Errorf("a start time needs an interval that fits a day: 1, 2, 3, 4, 6, 8, 12 or 24 hours")
		}
	}
	if s.Auto && (s.QuietFrom != "" || s.QuietTo != "") {
		_, errF := time.Parse("15:04", s.QuietFrom)
		_, errT := time.Parse("15:04", s.QuietTo)
		if errF != nil || errT != nil {
			return fmt.Errorf("\"Don't run between\" needs both times, HH:MM, e.g. 17:00 and 23:00")
		}
		if s.QuietFrom == s.QuietTo {
			return fmt.Errorf("\"Don't run between\" needs two different times")
		}
		if h, m, ok := s.startClock(); ok && s.Auto {
			all := true
			for k := 0; k < 24/s.EveryHours; k++ {
				c := time.Date(2000, 1, 1, h+k*s.EveryHours, m, 0, 0, time.UTC)
				if !UpgradeInQuiet(s, c, time.UTC) {
					all = false
					break
				}
			}
			if all {
				return fmt.Errorf("every start time falls in the hours it should not run, so no automatic run would start")
			}
		}
	}
	if s.DelaySeconds < UpgradeMinDelay {
		return fmt.Errorf("the pause between searches must be at least %d seconds", UpgradeMinDelay)
	}
	return nil
}

// UpgradeItem is one movie or series as the plan sees it.
type UpgradeItem struct {
	ID               int
	Title            string
	SortTitle        string
	Year             int
	Monitored        bool
	Tags             []int
	QualityProfileID int
	// Out: a search can find something. It has files, or Radarr counts the
	// movie as available, or the series' first episode has aired.
	Out bool
	// Released is when the movie came out (earliest of cinema, digital and
	// disc) or the series first aired; else 1 January of its year; nil if
	// neither is known.
	Released *time.Time
	// Added is when the item was added to the Arr.
	Added time.Time
	// Score is the custom format score of its file (Radarr) or the lowest of
	// its episode files (Sonarr); nil when it has no file or it was not read.
	Score *int
	// NotAllowed says why its profile does not allow its file (or one of
	// its episode files); empty when it does or it was not read.
	NotAllowed string
	// Seasons (Sonarr): each season, monitored and whether an episode of it
	// is still to air.
	Seasons []UpgradeSeason
}

// UpgradeSeason is one Sonarr season as the plan needs it.
type UpgradeSeason struct {
	Number    int
	Monitored bool
	Airing    bool
}

// UpgradeItemsFromMovies turns Radarr's movies into plan items.
func UpgradeItemsFromMovies(movies []arr.ArrMovie, now time.Time) []UpgradeItem {
	out := make([]UpgradeItem, 0, len(movies))
	for _, m := range movies {
		var released *time.Time
		for _, d := range []*time.Time{m.InCinemas, m.DigitalRelease, m.PhysicalRelease} {
			if d != nil && !d.IsZero() && (released == nil || d.Before(*released)) {
				t := *d
				released = &t
			}
		}
		out = append(out, UpgradeItem{
			ID: m.ID, Title: m.Title, SortTitle: m.SortTitle, Year: m.Year, Monitored: m.Monitored,
			Tags: m.Tags, QualityProfileID: m.QualityProfileID,
			// isAvailable is Radarr's own judgement (minimum availability
			// reached); it is always in the answer.
			Out:      m.HasFile || m.IsAvailable,
			Released: yearFallback(released, m.Year),
			Added:    m.Added,
		})
	}
	return out
}

// UpgradeItemsFromSeries turns Sonarr's series into plan items.
func UpgradeItemsFromSeries(series []arr.ArrSeries, now time.Time) []UpgradeItem {
	out := make([]UpgradeItem, 0, len(series))
	for _, s := range series {
		hasFiles := s.Statistics != nil && s.Statistics.EpisodeFileCount > 0
		aired := s.FirstAired != nil && !s.FirstAired.IsZero() && !utcDay(*s.FirstAired).After(utcDay(now))
		var released *time.Time
		if s.FirstAired != nil && !s.FirstAired.IsZero() {
			t := *s.FirstAired
			released = &t
		}
		var seasons []UpgradeSeason
		for _, se := range s.Seasons {
			seasons = append(seasons, UpgradeSeason{Number: se.SeasonNumber, Monitored: se.Monitored,
				Airing: se.Statistics != nil && se.Statistics.NextAiring != nil && !se.Statistics.NextAiring.IsZero()})
		}
		out = append(out, UpgradeItem{
			ID: s.ID, Title: s.Title, SortTitle: s.SortTitle, Year: s.Year, Monitored: s.Monitored,
			Tags: s.Tags, QualityProfileID: s.QualityProfileID,
			Out:      hasFiles || aired,
			Released: yearFallback(released, s.Year),
			Added:    s.Added,
			Seasons:  seasons,
		})
	}
	return out
}

func yearFallback(t *time.Time, year int) *time.Time {
	if t != nil || year <= 0 {
		return t
	}
	d := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	return &d
}

// UpgradeWantedEpisode is one episode on a Sonarr Wanted list.
type UpgradeWantedEpisode struct {
	ID     int `json:"id"`
	Season int `json:"season"`
}

// UpgradeWanted maps an item id to its episodes on the Wanted list (Sonarr)
// or to nothing (Radarr). nil means mode all: no Wanted filter.
type UpgradeWanted map[int][]UpgradeWantedEpisode

// UpgradeWantedFrom builds the Wanted map from the Arr's records.
func UpgradeWantedFrom(appType string, records []arr.ArrWantedRecord) UpgradeWanted {
	out := UpgradeWanted{}
	for _, r := range records {
		if appType == "sonarr" {
			if r.SeriesID == 0 {
				continue
			}
			out[r.SeriesID] = append(out[r.SeriesID], UpgradeWantedEpisode{ID: r.ID, Season: r.SeasonNumber})
		} else if _, ok := out[r.ID]; !ok {
			out[r.ID] = nil
		}
	}
	return out
}

// UpgradeInput is everything the plan needs, read from the Arr.
type UpgradeInput struct {
	// Begun are the items an earlier run searched in part: they go first,
	// with what is left of them.
	Begun map[int]UpgradeDone
	// Finishing is an item whose search is sent and only has to be finished
	// (0 for none): it counts as searched.
	Finishing int
	// Failed are the items whose search failed in a run since they were
	// last searched or tagged: searched this turn, though not tagged.
	Failed   map[int]int
	AppType  string
	Items    []UpgradeItem
	Tags     []arr.ArrTag
	Profiles []arr.ArrQualityProfile
	// Wanted is nil for mode all.
	Wanted   UpgradeWanted
	Queue    []arr.ArrQueueRecord
	Commands []arr.ArrCommand
	Now      time.Time
	// Files, for the score-lowest order and NotAllowedFirst, returns the
	// files of the given item ids. Called once, with only the items that
	// pass every filter.
	Files func(ids []int) ([]UpgradePlanFile, error)
	// Episodes reads one series' episodes, for SeasonThreshold. Called only
	// for the series the run would search, until ReadBudget has passed
	// (0: no time limit); the rest wait for the next run.
	Episodes   func(seriesID int) ([]arr.ArrEpisode, error)
	ReadBudget time.Duration
	// Health is the Arr's health check messages; nil when not read.
	Health []arr.ArrHealth
}

// upgradeHealthBlock is why searching is no use on an instance, from its
// health checks: nothing to search with, or nothing to grab with. "" when
// none of them says so.
func upgradeHealthBlock(health []arr.ArrHealth) string {
	// Searching comes before grabbing: say the first that applies. A check
	// can say several things; the wiki link tells which (a missing
	// interactive search, or one of several download clients not
	// answering, does not stop a search).
	checks := []struct{ source, typ, wiki, why string }{
		{"IndexerSearchCheck", "", "automatic-search", "the instance has no indexer with automatic search on, so a search cannot find anything"},
		{"IndexerSearchCheck", "", "unavailable-due-to-failures", "the instance's search indexers are all unavailable after errors right now"},
		{"IndexerStatusCheck", "error", "", "the instance's indexers are all unavailable after errors right now"},
		{"DownloadClientCheck", "warning", "", "the instance has no download client, so nothing found could be grabbed"},
		{"DownloadClientStatusCheck", "error", "", "the instance's download clients are all unavailable after errors right now"},
	}
	for _, c := range checks {
		for _, h := range health {
			if h.Source == c.source && (c.typ == "" || strings.EqualFold(h.Type, c.typ)) && (c.wiki == "" || strings.Contains(h.WikiURL, c.wiki)) {
				return c.why
			}
		}
	}
	return ""
}

// UpgradeLeftOut counts the items each filter left out, in the order the
// filters run: an item is counted once, by the first filter it fails.
type UpgradeLeftOut struct {
	Title       int `json:"title"`
	Monitored   int `json:"monitored"`
	NotWanted   int `json:"notWanted"`
	NotOut      int `json:"notOut"`
	Tags        int `json:"tags"`
	ExcludeTags int `json:"excludeTags"`
	IgnoreTag   int `json:"ignoreTag"`
	Profile     int `json:"profile"`
	TooNew      int `json:"tooNew"`
	NoDate      int `json:"noDate"`
	// Airing: every season the run would search is still airing.
	Airing int `json:"airing"`
}

// UpgradePlanItem is one item in the next batch.
type UpgradePlanItem struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
	// Held is why the item is left for a later run (a download in the
	// queue); empty when it would be searched.
	Held string `json:"held,omitempty"`
	// Episodes is how many listed episodes a cutoff or missing search on
	// Sonarr covers; 0 for a whole-series or movie search.
	Episodes int `json:"episodes,omitempty"`
	// Searches says what the Arr is asked to do, e.g. "series search",
	// "season 2 search", "1 episode search".
	Searches []string `json:"searches"`
	// NoUpgrades is set when the item's quality profile does not allow
	// upgrades: the Arr will only grab something if a file is missing.
	NoUpgrades bool `json:"noUpgrades,omitempty"`
	// Profile is the item's quality profile id: the run reads which custom
	// formats gave a release its score from it.
	Profile int `json:"profile,omitempty"`
	// NotAllowed says why its profile does not allow its file, when
	// NotAllowedFirst put it first.
	NotAllowed string `json:"notAllowed,omitempty"`
	// Wanted are the listed episodes a cutoff or missing search covers
	// (Sonarr); empty for a whole-series or movie search.
	Units []UpgradeSearch `json:"-"`
	// Below: seasons the season threshold left out, each with why.
	Below []string `json:"below,omitempty"`
	// NoSeason: the season threshold left no season to search. The run tags
	// it without a search, so the turn moves on.
	NoSeason bool `json:"noSeason,omitempty"`
	// AiringSkipped: seasons left out because they are still airing.
	AiringSkipped []int `json:"airingSkipped,omitempty"`
}

// UpgradePlan is what the next run would do.
type UpgradePlan struct {
	// Skipped is why the whole run would be skipped; empty when it runs.
	Skipped string `json:"skipped,omitempty"`
	// Busy is how many searches the Arr has queued or running.
	Busy int `json:"busy"`
	// Pool is how many items pass every filter.
	Pool int `json:"pool"`
	// Untagged is how many of them are not yet searched in this turn
	// (before a rotation).
	Untagged int `json:"untagged"`
	// StartsOver is true when every item in the pool is already searched:
	// the run takes the search tag off them all and starts a new turn.
	StartsOver bool `json:"startsOver"`
	// Tagged are the pool items that carry the search tag, NotSearched
	// those without it, not begun and with no failed search: used to find
	// when a turn began; not sent.
	Tagged      []int `json:"-"`
	NotSearched []int `json:"-"`
	// Tagging is how many series in the batch the season threshold left no
	// season of: the run tags them without a search.
	Tagging int `json:"tagging,omitempty"`
	// NotAllowed is how many of those not yet searched this turn have a file
	// their profile does not allow, when NotAllowedFirst is on.
	NotAllowed int `json:"notAllowed,omitempty"`
	// Batch is the next items in title order: those that would be searched,
	// with held items among them (a held item does not take a slot).
	Batch []UpgradePlanItem `json:"batch"`
	// Searching is how many of Batch would be searched.
	Searching int `json:"searching"`
	// LeftAfter is how many untagged items are left after this run, and
	// RunsLeft how many more runs that takes at Count a run.
	LeftAfter int            `json:"leftAfter"`
	RunsLeft  int            `json:"runsLeft"`
	LeftOut   UpgradeLeftOut `json:"leftOut"`
	// MakesSearchTag / MakesIgnoreTag: the tag does not exist yet; a real
	// run makes it (a dry run does not).
	MakesSearchTag bool `json:"makesSearchTag,omitempty"`
	MakesIgnoreTag bool `json:"makesIgnoreTag,omitempty"`
	// PoolIDs are the ids of every item that passes the filters, for the
	// run that ends a turn and takes the search tag off them all.
	PoolIDs []int `json:"-"`
	// Begun are the ids of UpgradeInput.Begun that are still to search.
	Begun []int `json:"-"`
	// BegunDone are those with nothing left: they only need the search tag.
	BegunDone []int `json:"-"`
	// SearchTagID is the search tag's id; 0 when it does not exist yet.
	SearchTagID int `json:"-"`
}

// UpgradeSettingsError is a plan error caused by the saved settings (a tag
// or quality profile the Arr no longer has), as opposed to a failed read.
type UpgradeSettingsError struct{ Msg string }

func (e *UpgradeSettingsError) Error() string { return e.Msg }

// PlanUpgrade works out the next run. s must be normalized and valid. It
// fails for a tag or quality profile in the settings the Arr does not have.
func PlanUpgrade(s UpgradeSettings, in UpgradeInput) (*UpgradePlan, error) {
	plan := &UpgradePlan{Batch: []UpgradePlanItem{}}

	for _, c := range in.Commands {
		if upgradeSearchCommands[c.Name] && (c.Status == "queued" || c.Status == "started") {
			plan.Busy++
		}
	}
	if why := upgradeHealthBlock(in.Health); why != "" {
		plan.Skipped = why
	} else if plan.Busy >= UpgradeMaxBusy {
		plan.Skipped = fmt.Sprintf("the Arr already has %d searches queued or running", plan.Busy)
	}

	tagIDs := map[string]int{}
	for _, t := range in.Tags {
		tagIDs[strings.ToLower(t.Label)] = t.ID
	}
	want := map[int]bool{}
	for _, label := range s.Tags {
		id, ok := tagIDs[label]
		if !ok {
			return nil, &UpgradeSettingsError{fmt.Sprintf("the Arr has no tag %q", label)}
		}
		want[id] = true
	}
	exclude := map[int]bool{}
	for _, label := range s.ExcludeTags {
		// The Arr removes tags nothing uses, so a missing one leaves out
		// nothing.
		if id, ok := tagIDs[label]; ok {
			exclude[id] = true
		}
	}
	ignoreID, hasIgnore := 0, false
	if s.IgnoreTag != "" {
		ignoreID, hasIgnore = tagIDs[s.IgnoreTag]
		plan.MakesIgnoreTag = !hasIgnore
	}
	searchID, hasSearch := tagIDs[s.SearchTag]
	plan.MakesSearchTag = !hasSearch
	plan.SearchTagID = searchID

	noUpgrades := map[int]bool{}
	known := map[int]bool{}
	for _, p := range in.Profiles {
		known[p.ID] = true
		noUpgrades[p.ID] = !p.UpgradeAllowed
	}
	profiles := map[int]bool{}
	for _, id := range s.QualityProfiles {
		if !known[id] {
			return nil, &UpgradeSettingsError{fmt.Sprintf("the Arr has no quality profile with id %d; was it removed after the settings were saved?", id)}
		}
		profiles[id] = true
	}

	// Calendar days, as the script compares them: with 5 days on the 20th,
	// released on the 15th or before.
	latest := utcDay(in.Now).AddDate(0, 0, -s.AgeDays)
	var pool []UpgradeItem
	searches := map[int][]UpgradeSearch{}
	skipped := map[int][]int{}
	for _, it := range in.Items {
		tags := map[int]bool{}
		for _, t := range it.Tags {
			tags[t] = true
		}
		switch {
		case s.TitleFilter != "" && !TitleMatches(it.Title, s.TitleFilter):
			plan.LeftOut.Title++
		case s.Monitored != UpgradeMonitoredAny && it.Monitored != (s.Monitored == UpgradeMonitoredYes):
			plan.LeftOut.Monitored++
		case in.Wanted != nil && !hasKey(in.Wanted, it.ID):
			plan.LeftOut.NotWanted++
		case !it.Out && s.Mode != UpgradeModeMissing:
			plan.LeftOut.NotOut++
		case len(want) > 0 && !anyOf(tags, want):
			plan.LeftOut.Tags++
		case len(exclude) > 0 && anyOf(tags, exclude):
			plan.LeftOut.ExcludeTags++
		case hasIgnore && tags[ignoreID]:
			plan.LeftOut.IgnoreTag++
		case len(profiles) > 0 && !profiles[it.QualityProfileID]:
			plan.LeftOut.Profile++
		case s.AgeDays > 0 && it.Released == nil:
			plan.LeftOut.NoDate++
		case s.AgeDays > 0 && utcDay(*it.Released).After(latest):
			plan.LeftOut.TooNew++
		default:
			var eps []UpgradeWantedEpisode
			if in.Wanted != nil {
				eps = in.Wanted[it.ID]
			}
			units, airing := upgradeSearchesFor(s, in.AppType, it, eps)
			if len(units) == 0 {
				plan.LeftOut.Airing++
				continue
			}
			if d, ok := in.Begun[it.ID]; ok && !(hasSearch && tags[searchID]) {
				if left := upgradeSearchesLeft(s, in.AppType, it, eps, d); len(left) > 0 {
					plan.Begun = append(plan.Begun, it.ID)
					units = left
				} else {
					plan.BegunDone = append(plan.BegunDone, it.ID)
				}
			}
			searches[it.ID] = units
			skipped[it.ID] = airing
			pool = append(pool, it)
		}
	}
	if (s.Order == UpgradeOrderScoreLowest || s.NotAllowedFirst) && in.Files != nil && len(pool) > 0 {
		ids := make([]int, len(pool))
		for i, it := range pool {
			ids[i] = it.ID
		}
		files, err := in.Files(ids)
		if err != nil {
			return nil, err
		}
		if s.Order == UpgradeOrderScoreLowest {
			UpgradeSetScores(pool, upgradeLowest(files))
		}
		if s.NotAllowedFirst {
			upgradeSetNotAllowed(pool, files, in.Profiles)
		}
	}
	sortUpgradePool(pool, s.Order)
	if s.NotAllowedFirst {
		sort.SliceStable(pool, func(i, j int) bool { return pool[i].NotAllowed != "" && pool[j].NotAllowed == "" })
	}
	plan.Pool = len(pool)
	plan.PoolIDs = make([]int, len(pool))
	for i, it := range pool {
		plan.PoolIDs[i] = it.ID
	}

	var untagged []UpgradeItem
	for _, it := range pool {
		if hasSearch && containsInt(it.Tags, searchID) {
			plan.Tagged = append(plan.Tagged, it.ID)
		}
		if (!hasSearch || !containsInt(it.Tags, searchID)) && !containsInt(plan.BegunDone, it.ID) && it.ID != in.Finishing {
			untagged = append(untagged, it)
			if _, begun := in.Begun[it.ID]; !begun && in.Failed[it.ID] == 0 {
				plan.NotSearched = append(plan.NotSearched, it.ID)
			}
		}
	}
	plan.Untagged = len(untagged)
	if len(pool) > 0 && len(untagged) == 0 {
		plan.StartsOver = true
		untagged = pool
	}
	for _, it := range untagged {
		if it.NotAllowed != "" {
			plan.NotAllowed++
		}
	}

	if len(plan.Begun) > 0 {
		untagged = append([]UpgradeItem(nil), untagged...)
		sort.SliceStable(untagged, func(i, j int) bool {
			return containsInt(plan.Begun, untagged[i].ID) && !containsInt(plan.Begun, untagged[j].ID)
		})
	}
	held := upgradeHeld(in.AppType, in.Queue, in.Now)
	threshold := in.AppType == "sonarr" && s.Mode == UpgradeModeAll && s.SeasonThreshold > 0 && in.Episodes != nil
	reads := 0
	readUntil := time.Now().Add(in.ReadBudget)
	for _, it := range untagged {
		if plan.Searching == s.Count {
			break
		}
		pi := UpgradePlanItem{ID: it.ID, Title: it.Title, Year: it.Year, NoUpgrades: noUpgrades[it.QualityProfileID], Profile: it.QualityProfileID,
			NotAllowed: it.NotAllowed}
		if why, ok := held[it.ID]; ok {
			pi.Held = why
			pi.Searches = []string{}
		} else {
			var eps []UpgradeWantedEpisode
			if in.Wanted != nil {
				eps = in.Wanted[it.ID]
			}
			pi.Units = searches[it.ID]
			if threshold {
				// Series a run cannot use are tagged without a search;
				// past this many reads the rest wait for the next run.
				if reads >= s.Count*2+10 || (in.ReadBudget > 0 && reads > 0 && time.Now().After(readUntil)) {
					break
				}
				reads++
				eps, err := in.Episodes(it.ID)
				if err != nil {
					// Left for a later run, as a held item is; it takes no slot.
					pi.Held = "could not read its episodes (" + err.Error() + ")"
					pi.Searches = []string{}
					pi.Units = nil
					plan.Batch = append(plan.Batch, pi)
					continue
				}
				pi.Units, pi.Below = upgradeThresholdUnits(pi.Units, it, eps, s.SeasonThreshold, in.Now)
				if len(pi.Units) == 0 {
					pi.NoSeason = true
					pi.Searches = []string{}
					pi.AiringSkipped = skipped[it.ID]
					plan.Tagging++
					plan.Batch = append(plan.Batch, pi)
					continue
				}
			}
			pi.Searches = upgradeSearchLabels(pi.Units)
			pi.AiringSkipped = skipped[it.ID]
			for _, e := range eps {
				if !containsInt(pi.AiringSkipped, e.Season) && !(containsInt(plan.Begun, it.ID) && in.Begun[it.ID].has(e)) {
					pi.Episodes++
				}
			}
			plan.Searching++
		}
		plan.Batch = append(plan.Batch, pi)
	}
	plan.LeftAfter = len(untagged) - plan.Searching - plan.Tagging
	if plan.LeftAfter < 0 {
		plan.LeftAfter = 0
	}
	if s.Count > 0 {
		plan.RunsLeft = (plan.LeftAfter + s.Count - 1) / s.Count
	}
	return plan, nil
}

// upgradeHeld returns the items with a download in the queue added less than
// UpgradeHeldHours ago, each with why ("downloading, 5h").
func upgradeHeld(appType string, queue []arr.ArrQueueRecord, now time.Time) map[int]string {
	out := map[int]string{}
	for _, q := range queue {
		id := q.MovieID
		if appType == "sonarr" {
			id = q.SeriesID
		}
		if id == 0 {
			continue
		}
		// Without a date there is no telling when to stop holding it, and
		// the Arr itself compares new releases with what is in the queue.
		if q.Added == nil {
			continue
		}
		age := now.Sub(*q.Added).Hours()
		if age > UpgradeHeldHours {
			continue
		}
		if _, ok := out[id]; ok {
			continue
		}
		state := q.TrackedDownloadState
		if state == "" {
			state = q.Status
		}
		what := "downloading"
		switch state {
		case "importPending":
			what = "waiting to import"
		case "importing":
			what = "importing"
		case "importBlocked", "importFailed", "failedPending":
			what = "stuck importing"
		}
		out[id] = fmt.Sprintf("%s, %.0fh", what, age)
	}
	return out
}

// UpgradeSearch is one search command a run sends for an item.
type UpgradeSearch struct {
	Kind     string `json:"kind"` // movie, series, season, episodes
	Season   int    `json:"season,omitempty"`
	Episodes []int  `json:"episodes,omitempty"`
}

// upgradeSearchesFor works out an item's searches, and the seasons left out
// because they are still airing. No searches: everything it would search is
// still airing.
//
// Radarr: a movie search. Sonarr, whole series (mode all): a series search,
// which Sonarr runs as a season search per monitored season; with seasons
// still airing left out, a season search per other monitored season.
// Sonarr, listed episodes: by seasons, a season search per season with a
// listed episode; by episodes, as Sonarr's Wanted search does: a season
// search for a season with two or more, one episode search for the rest.
func upgradeSearchesFor(s UpgradeSettings, appType string, it UpgradeItem, eps []UpgradeWantedEpisode) ([]UpgradeSearch, []int) {
	if appType == "radarr" {
		return []UpgradeSearch{{Kind: "movie"}}, nil
	}
	skip := s.Airing != UpgradeAiringSearch && s.Mode != UpgradeModeMissing
	airing := map[int]bool{}
	if skip {
		for _, se := range it.Seasons {
			if se.Airing {
				airing[se.Number] = true
			}
		}
	}
	var left []int
	if s.Mode == UpgradeModeAll {
		var monitored []UpgradeSeason
		anyAiring := false
		for _, se := range it.Seasons {
			if se.Monitored {
				monitored = append(monitored, se)
				anyAiring = anyAiring || airing[se.Number]
			}
		}
		if !anyAiring {
			return []UpgradeSearch{{Kind: "series"}}, nil
		}
		sort.Slice(monitored, func(i, j int) bool { return monitored[i].Number < monitored[j].Number })
		var out []UpgradeSearch
		for _, se := range monitored {
			if airing[se.Number] {
				left = append(left, se.Number)
				continue
			}
			out = append(out, UpgradeSearch{Kind: "season", Season: se.Number})
		}
		return out, left
	}
	seasons := map[int][]int{}
	for _, e := range eps {
		if airing[e.Season] {
			if !containsInt(left, e.Season) {
				left = append(left, e.Season)
			}
			continue
		}
		seasons[e.Season] = append(seasons[e.Season], e.ID)
	}
	sort.Ints(left)
	nums := make([]int, 0, len(seasons))
	for n := range seasons {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	var out []UpgradeSearch
	var singles []int
	for _, n := range nums {
		if s.SearchBy != UpgradeSearchByEpisodes || len(seasons[n]) > 1 {
			out = append(out, UpgradeSearch{Kind: "season", Season: n})
		} else {
			singles = append(singles, seasons[n][0])
		}
	}
	if len(singles) > 0 {
		out = append(out, UpgradeSearch{Kind: "episodes", Episodes: singles})
	}
	return out, left
}

// upgradeThresholdUnits turns a Sonarr series' searches into season
// searches for the seasons that pass the threshold: at least threshold
// percent of the season's episodes monitored, and something of it aired or
// on disk. Specials are not searched by season. below says why each other
// monitored season was left out.
func upgradeThresholdUnits(units []UpgradeSearch, it UpgradeItem, eps []arr.ArrEpisode, threshold int, now time.Time) ([]UpgradeSearch, []string) {
	want := map[int]bool{}
	for _, u := range units {
		switch u.Kind {
		case "series":
			for _, se := range it.Seasons {
				if se.Monitored {
					want[se.Number] = true
				}
			}
		case "season":
			want[u.Season] = true
		}
	}
	bySeason := map[int][]arr.ArrEpisode{}
	for _, e := range eps {
		bySeason[e.SeasonNumber] = append(bySeason[e.SeasonNumber], e)
	}
	nums := make([]int, 0, len(want))
	for n := range want {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	var out []UpgradeSearch
	var below []string
	for _, n := range nums {
		list := bySeason[n]
		if n == 0 || len(list) == 0 {
			continue
		}
		watched, out1 := 0, false
		for _, e := range list {
			if e.Monitored {
				watched++
			}
			if e.HasFile || (e.AirDateUtc != nil && !e.AirDateUtc.After(now)) {
				out1 = true
			}
		}
		share := watched * 100 / len(list)
		switch {
		case watched == 0 || watched*100 < threshold*len(list):
			below = append(below, fmt.Sprintf("season %d: %d of %d episodes monitored (%d%%)", n, watched, len(list), share))
		case !out1:
			below = append(below, fmt.Sprintf("season %d: nothing aired yet", n))
		default:
			out = append(out, UpgradeSearch{Kind: "season", Season: n})
		}
	}
	return out, below
}

// upgradeSearchesLeft is upgradeSearchesFor without what is done already.
func upgradeSearchesLeft(s UpgradeSettings, appType string, it UpgradeItem, eps []UpgradeWantedEpisode, done UpgradeDone) []UpgradeSearch {
	var left []UpgradeWantedEpisode
	for _, e := range eps {
		if !done.has(e) {
			left = append(left, e)
		}
	}
	units, _ := upgradeSearchesFor(s, appType, it, left)
	if len(units) == 1 && units[0].Kind == "series" && len(done.Seasons) > 0 {
		// Begun season by season: go on that way.
		units = nil
		for _, se := range it.Seasons {
			if se.Monitored {
				units = append(units, UpgradeSearch{Kind: "season", Season: se.Number})
			}
		}
		sort.Slice(units, func(i, j int) bool { return units[i].Season < units[j].Season })
	}
	var out []UpgradeSearch
	for _, u := range units {
		if u.Kind != "season" || !containsInt(done.Seasons, u.Season) {
			out = append(out, u)
		}
	}
	return out
}

// upgradeSearchLabels says in words what searches an item gets.
func upgradeSearchLabels(units []UpgradeSearch) []string {
	out := make([]string, 0, len(units))
	for _, u := range units {
		switch u.Kind {
		case "movie":
			out = append(out, "movie search")
		case "series":
			out = append(out, "series search")
		case "season":
			out = append(out, fmt.Sprintf("season %d search", u.Season))
		case "episodes":
			out = append(out, fmt.Sprintf("%d episode search", len(u.Episodes)))
		}
	}
	return out
}

// sortUpgradePool puts the pool in the order untagged items are searched in.
// Ties, and items without the value (no score, no added date), fall back to
// title order; items without a score go after those with one.
func sortUpgradePool(pool []UpgradeItem, order string) {
	sort.SliceStable(pool, func(i, j int) bool {
		a, b := pool[i], pool[j]
		switch order {
		case UpgradeOrderAddedOldest, UpgradeOrderAddedNewest:
			if !a.Added.Equal(b.Added) {
				if a.Added.IsZero() || b.Added.IsZero() {
					return !a.Added.IsZero()
				}
				if order == UpgradeOrderAddedOldest {
					return a.Added.Before(b.Added)
				}
				return a.Added.After(b.Added)
			}
		case UpgradeOrderScoreLowest:
			switch {
			case a.Score != nil && b.Score != nil && *a.Score != *b.Score:
				return *a.Score < *b.Score
			case (a.Score == nil) != (b.Score == nil):
				return a.Score != nil
			}
		}
		return sortKey(a) < sortKey(b)
	})
}

// UpgradeLowestScores returns the lowest custom format score per series
// from its episode files, for the score-lowest order.
func UpgradeLowestScores(files []arr.ArrEpisodeFile) map[int]int {
	return upgradeLowest(UpgradeFilesFromEpisodes(files))
}

// UpgradePlanFile is what the plan reads of one movie or episode file.
type UpgradePlanFile struct {
	ItemID  int
	Score   int
	Quality *arr.ArrQualityRef // nil when the Arr gave none
	Formats []arr.ArrCFRef
}

// UpgradeFilesFromMovies and UpgradeFilesFromEpisodes turn the Arr's files
// into plan files.
func UpgradeFilesFromMovies(files []arr.ArrMovieFile) []UpgradePlanFile {
	out := make([]UpgradePlanFile, 0, len(files))
	for _, f := range files {
		u := UpgradePlanFile{ItemID: f.MovieID, Score: f.CustomFormatScore, Formats: f.CustomFormats}
		if f.Quality != nil {
			q := f.Quality.Quality
			u.Quality = &q
		}
		out = append(out, u)
	}
	return out
}

func UpgradeFilesFromEpisodes(files []arr.ArrEpisodeFile) []UpgradePlanFile {
	out := make([]UpgradePlanFile, 0, len(files))
	for _, f := range files {
		u := UpgradePlanFile{ItemID: f.SeriesID, Score: f.CustomFormatScore, Formats: f.CustomFormats}
		if f.Quality != nil {
			q := f.Quality.Quality
			u.Quality = &q
		}
		out = append(out, u)
	}
	return out
}

// upgradeLowest is the lowest score per item.
func upgradeLowest(files []UpgradePlanFile) map[int]int {
	out := map[int]int{}
	for _, f := range files {
		if cur, ok := out[f.ItemID]; !ok || f.Score < cur {
			out[f.ItemID] = f.Score
		}
	}
	return out
}

// upgradeSetNotAllowed fills NotAllowed on the items with a file their
// profile would not take today: its quality is not allowed, or it has a
// custom format scored UpgradeUnwantedScore or lower. A file only a little
// under the minimum score does not count.
func upgradeSetNotAllowed(items []UpgradeItem, files []UpgradePlanFile, profiles []arr.ArrQualityProfile) {
	type rules struct {
		allowed  map[int]bool
		unwanted map[int]int
	}
	byProfile := map[int]rules{}
	for _, p := range profiles {
		r := rules{allowed: map[int]bool{}, unwanted: map[int]int{}}
		for _, q := range p.Items {
			// A group's allowed decides for every quality in it.
			if len(q.Items) > 0 {
				for _, sub := range q.Items {
					if sub.Quality != nil {
						r.allowed[sub.Quality.ID] = q.Allowed
					}
				}
			} else if q.Quality != nil {
				r.allowed[q.Quality.ID] = q.Allowed
			}
		}
		for _, fi := range p.FormatItems {
			if fi.Score <= UpgradeUnwantedScore {
				r.unwanted[fi.Format] = fi.Score
			}
		}
		byProfile[p.ID] = r
	}
	byItem := map[int][]UpgradePlanFile{}
	for _, f := range files {
		byItem[f.ItemID] = append(byItem[f.ItemID], f)
	}
	why := map[int]string{}
	for _, it := range items {
		r, ok := byProfile[it.QualityProfileID]
		if !ok {
			continue
		}
		for _, f := range byItem[it.ID] {
			if why[it.ID] != "" {
				break
			}
			if f.Quality != nil && !r.allowed[f.Quality.ID] {
				why[it.ID] = "quality " + f.Quality.Name
				continue
			}
			for _, c := range f.Formats {
				if sc, bad := r.unwanted[c.ID]; bad {
					why[it.ID] = fmt.Sprintf("%s scored %d", c.Name, sc)
					break
				}
			}
		}
	}
	for i := range items {
		items[i].NotAllowed = why[items[i].ID]
	}
}

// UpgradeSetScores fills Score on the items from a map of item id to score.
func UpgradeSetScores(items []UpgradeItem, scores map[int]int) {
	for i := range items {
		if v, ok := scores[items[i].ID]; ok {
			v := v
			items[i].Score = &v
		}
	}
}

// utcDay is the calendar day of t in UTC, at midnight.
func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func sortKey(it UpgradeItem) string {
	if it.SortTitle != "" {
		return strings.ToLower(it.SortTitle)
	}
	return strings.ToLower(it.Title)
}

func hasKey(m UpgradeWanted, id int) bool {
	_, ok := m[id]
	return ok
}

func anyOf(have, want map[int]bool) bool {
	for id := range want {
		if have[id] {
			return true
		}
	}
	return false
}
