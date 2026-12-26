package core

// overview.go: the data behind the Overview page. For one instance it lists
// every movie, or every series split into groups of alike episode files,
// with the quality profile, resolution, source and where the custom format
// score stands against the profile. The page counts in the browser.
// Read only: nothing is written to the Arr.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"clonarr/internal/arr"
)

// OverviewRow is one movie, or one group of alike episode files of a
// series. N is the number of files in it (0 for an item with no file).
// Short json names: a large Sonarr library sends many rows.
type OverviewRow struct {
	Item   int      `json:"item"`
	Key    string   `json:"key,omitempty"` // "tmdb:603" / "tvdb:81189": the same title in another instance
	Title  string   `json:"title"`
	Year   int      `json:"year,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	Prof   int      `json:"prof"` // quality profile id
	N      int      `json:"n"`
	Size   int64    `json:"size,omitempty"`
	Res    int      `json:"res,omitempty"`    // 2160 / 1080 / 720 / 480, 0 unknown
	Source string   `json:"source,omitempty"` // remux / bluray / web / tv / dvd / other
	// From the Arr's own probe of the file (mediaInfo). Hdr: dv (Dolby
	// Vision with no fallback layer), dv-hdr10 / dv-hdr10p / dv-hlg / dv-sdr
	// (Dolby Vision over that layer), hdr10p / hdr10 / hdr (other HDR) /
	// sdr, empty when unknown. Audio: the codec
	// as the Arr names it, without "Atmos" ("TrueHD", "DTS-HD MA", "EAC3").
	Hdr   string `json:"hdr,omitempty"`
	Audio string `json:"audio,omitempty"`
	Atmos bool   `json:"atmos,omitempty"`
	// Band is where the score stands: 0 under the profile's minimum, 1
	// between, 2 at or over the upgrade cutoff score.
	Band int `json:"band"`
	// Cut counts the files the Arr would still upgrade: the quality or the
	// score is under the profile's cutoff, and upgrades are allowed.
	Cut   int  `json:"cut,omitempty"`
	Mon   bool `json:"mon,omitempty"`
	Avail bool `json:"avail,omitempty"` // Radarr: out by its minimum availability
	Miss  int  `json:"miss,omitempty"`  // Sonarr: monitored, aired episodes with no file, on the series' first row
}

// OverviewProfile is a quality profile as the page shows it.
type OverviewProfile struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	MinScore int    `json:"min"`
	CutScore int    `json:"cut"`
	Upgrade  bool   `json:"upgrade"`
	// Synced: a clonarr sync rule keeps this profile.
	Synced bool `json:"synced,omitempty"`
}

// OverviewData is one instance's overview.
type OverviewData struct {
	InstanceID string            `json:"instanceId"`
	AppType    string            `json:"appType"`
	FetchedAt  time.Time         `json:"fetchedAt"`
	Rows       []OverviewRow     `json:"rows"`
	Profiles   []OverviewProfile `json:"profiles"`
	// Failed counts series whose files could not be read (Sonarr).
	Failed int `json:"failed,omitempty"`
}

// OverviewReader is the part of the Arr client the overview reads with.
type OverviewReader interface {
	ListMovies() ([]arr.ArrMovie, error)
	ListSeries() ([]arr.ArrSeries, error)
	ListTags() ([]arr.ArrTag, error)
	ListProfiles() ([]arr.ArrQualityProfile, error)
	ListMovieFiles(movieIDs []int) ([]arr.ArrMovieFile, error)
	ListEpisodeFiles(seriesID int) ([]arr.ArrEpisodeFile, error)
}

// overviewWorkers is how many series' episode files are read at once.
const overviewWorkers = 6

// ReadOverview reads one instance. synced holds the Arr profile ids a
// clonarr sync rule keeps. budget is how long Sonarr's episode files may
// take, counted from when the series list has been read: that list alone can
// take minutes on a big library. Past it the series not read yet are counted
// as failed.
func ReadOverview(c OverviewReader, inst Instance, synced map[int]bool, budget time.Duration) (*OverviewData, error) {
	tags, err := c.ListTags()
	if err != nil {
		return nil, fmt.Errorf("tags: %w", err)
	}
	labels := make(map[int]string, len(tags))
	for _, t := range tags {
		labels[t.ID] = t.Label
	}
	profiles, err := c.ListProfiles()
	if err != nil {
		return nil, fmt.Errorf("quality profiles: %w", err)
	}
	out := &OverviewData{InstanceID: inst.ID, AppType: inst.Type, Profiles: []OverviewProfile{}}
	byID := map[int]arr.ArrQualityProfile{}
	for _, p := range profiles {
		byID[p.ID] = p
		out.Profiles = append(out.Profiles, OverviewProfile{ID: p.ID, Name: p.Name, MinScore: p.MinFormatScore,
			CutScore: p.CutoffFormatScore, Upgrade: p.UpgradeAllowed, Synced: synced[p.ID]})
	}
	sort.Slice(out.Profiles, func(i, j int) bool {
		return strings.ToLower(out.Profiles[i].Name) < strings.ToLower(out.Profiles[j].Name)
	})
	switch inst.Type {
	case "radarr":
		out.Rows, err = overviewMovies(c, labels, byID)
	case "sonarr":
		out.Rows, out.Failed, err = overviewSeries(c, labels, byID, budget)
	default:
		err = fmt.Errorf("unknown app type %q", inst.Type)
	}
	if err != nil {
		return nil, err
	}
	out.FetchedAt = time.Now().UTC()
	return out, nil
}

func overviewTags(ids []int, labels map[int]string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if l, ok := labels[id]; ok {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// overviewFile is what one file adds to a row: resolution, source, score
// band and whether the Arr would still upgrade it.
type overviewFile struct {
	res    int
	source string
	band   int
	cut    bool
	hdr    string
	audio  string
	atmos  bool
}

func overviewFileOf(q *arr.ArrFileQuality, mi *arr.ArrMediaInfo, score int, cutoffNotMet bool, p arr.ArrQualityProfile, known bool) overviewFile {
	f := overviewFile{}
	if mi != nil {
		f.hdr = OverviewHdr(mi.VideoDynamicRangeType)
		f.audio, f.atmos = OverviewAudio(mi.AudioCodec)
	}
	if q != nil {
		f.res = overviewRes(q.Quality.Resolution)
		f.source = OverviewSource(q.Quality)
	}
	switch {
	case !known:
		f.band = 1
	case score < p.MinFormatScore:
		f.band = 0
	case score >= p.CutoffFormatScore:
		f.band = 2
	default:
		f.band = 1
	}
	f.cut = known && p.UpgradeAllowed && (cutoffNotMet || score < p.CutoffFormatScore)
	return f
}

func overviewRes(r int) int {
	switch {
	case r >= 2160:
		return 2160
	case r >= 1080:
		return 1080
	case r >= 720:
		return 720
	case r > 0:
		return 480
	}
	return 0
}

// OverviewHdr reads the HDR type the Arr gives a file ("DV HDR10",
// "HDR10Plus", "HDR10", "PQ", "HLG", or empty for SDR). For Dolby Vision
// it keeps the layer under it; the Arr does not tell the DV profile.
func OverviewHdr(t string) string {
	u := strings.ToUpper(strings.TrimSpace(t))
	switch {
	case u == "":
		return "sdr"
	case strings.HasPrefix(u, "DV") || strings.Contains(u, "DOVI"):
		switch {
		case strings.Contains(u, "HDR10PLUS") || strings.Contains(u, "HDR10+"):
			return "dv-hdr10p"
		case strings.Contains(u, "HDR10"):
			return "dv-hdr10"
		case strings.Contains(u, "HLG"):
			return "dv-hlg"
		case strings.Contains(u, "SDR"):
			return "dv-sdr"
		}
		return "dv"
	case strings.Contains(u, "HDR10PLUS") || strings.Contains(u, "HDR10+"):
		return "hdr10p"
	case strings.Contains(u, "HDR10"):
		return "hdr10"
	}
	return "hdr"
}

// OverviewAudio splits the audio codec the Arr gives a file into the
// codec and whether it carries Atmos ("TrueHD Atmos", "EAC3 Atmos").
func OverviewAudio(c string) (string, bool) {
	c = strings.TrimSpace(c)
	atmos := strings.Contains(strings.ToLower(c), "atmos")
	if atmos {
		c = strings.TrimSpace(atmosRe.ReplaceAllString(c, ""))
	}
	return c, atmos
}

var (
	remuxRe = regexp.MustCompile(`(?i)remux`)
	atmosRe = regexp.MustCompile(`(?i)\s*atmos`)
)

// OverviewSource reads the source of a file's quality: Radarr and Sonarr
// give it as source and modifier, and in the name ("Remux-2160p",
// "WEBDL-1080p", "Bluray-720p").
func OverviewSource(q arr.ArrQualityRef) string {
	n := strings.ToLower(q.Name + " " + q.Source + " " + q.Modifier)
	switch {
	case strings.TrimSpace(n) == "":
		return ""
	case remuxRe.MatchString(n), strings.Contains(n, "blurayraw"):
		return "remux"
	case strings.Contains(n, "bluray"), strings.Contains(n, "brdisk"), strings.Contains(n, "raw-hd"):
		return "bluray"
	case strings.Contains(n, "web"):
		return "web"
	case strings.Contains(n, "hdtv"), strings.Contains(n, "sdtv"), strings.Contains(n, "television"):
		return "tv"
	case strings.Contains(n, "dvd"):
		return "dvd"
	}
	return "other"
}

func overviewMovies(c OverviewReader, labels map[int]string, profiles map[int]arr.ArrQualityProfile) ([]OverviewRow, error) {
	movies, err := c.ListMovies()
	if err != nil {
		return nil, fmt.Errorf("movies: %w", err)
	}
	var withFile []int
	for _, m := range movies {
		if m.HasFile {
			withFile = append(withFile, m.ID)
		}
	}
	// The files embedded in /movie carry no score: read them from /moviefile.
	files, err := c.ListMovieFiles(withFile)
	if err != nil {
		return nil, fmt.Errorf("movie files: %w", err)
	}
	byMovie := make(map[int]arr.ArrMovieFile, len(files))
	for _, f := range files {
		byMovie[f.MovieID] = f
	}
	rows := make([]OverviewRow, 0, len(movies))
	for _, m := range movies {
		row := OverviewRow{Item: m.ID, Title: m.Title, Year: m.Year, Tags: overviewTags(m.Tags, labels),
			Prof: m.QualityProfileID, Mon: m.Monitored, Avail: m.IsAvailable}
		if m.TmdbID > 0 {
			row.Key = "tmdb:" + strconv.Itoa(m.TmdbID)
		}
		if f, ok := byMovie[m.ID]; ok && m.HasFile {
			p, known := profiles[m.QualityProfileID]
			of := overviewFileOf(f.Quality, f.MediaInfo, f.CustomFormatScore, f.QualityCutoffNotMet, p, known)
			row.N, row.Size, row.Res, row.Source, row.Band = 1, f.Size, of.res, of.source, of.band
			row.Hdr, row.Audio, row.Atmos = of.hdr, of.audio, of.atmos
			if of.cut {
				row.Cut = 1
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// overviewMissing is what Sonarr shows as missing for a series: its
// statistics count monitored, aired episodes plus every episode with a
// file, so the difference is the monitored, aired ones with no file.
func overviewMissing(se arr.ArrSeries) int {
	if !se.Monitored || se.Statistics == nil {
		return 0
	}
	return max(se.Statistics.EpisodeCount-se.Statistics.EpisodeFileCount, 0)
}

func overviewSeries(c OverviewReader, labels map[int]string, profiles map[int]arr.ArrQualityProfile, budget time.Duration) ([]OverviewRow, int, error) {
	series, err := c.ListSeries()
	if err != nil {
		return nil, 0, fmt.Errorf("series: %w", err)
	}
	deadline := time.Now().Add(budget)
	files := make([][]arr.ArrEpisodeFile, len(series))
	errs := make([]error, len(series))
	sem := make(chan struct{}, overviewWorkers)
	var wg sync.WaitGroup
	for i, se := range series {
		if se.Statistics != nil && se.Statistics.EpisodeFileCount == 0 {
			continue
		}
		if time.Now().After(deadline) {
			errs[i] = fmt.Errorf("took too long")
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(i, id int) {
			defer wg.Done()
			defer func() { <-sem }()
			if time.Now().After(deadline) {
				errs[i] = fmt.Errorf("took too long")
				return
			}
			files[i], errs[i] = c.ListEpisodeFiles(id)
		}(i, se.ID)
	}
	wg.Wait()

	var rows []OverviewRow
	failed := 0
	for i, se := range series {
		if errs[i] != nil {
			failed++
			continue
		}
		base := OverviewRow{Item: se.ID, Title: se.Title, Year: se.Year, Tags: overviewTags(se.Tags, labels),
			Prof: se.QualityProfileID, Mon: se.Monitored, Miss: overviewMissing(se)}
		if se.TvdbID > 0 {
			base.Key = "tvdb:" + strconv.Itoa(se.TvdbID)
		}
		if len(files[i]) == 0 {
			rows = append(rows, base)
			continue
		}
		p, known := profiles[se.QualityProfileID]
		groups := map[string]*OverviewRow{}
		var order []string
		for _, ef := range files[i] {
			of := overviewFileOf(ef.Quality, ef.MediaInfo, ef.CustomFormatScore, ef.QualityCutoffNotMet, p, known)
			k := fmt.Sprintf("%d|%s|%d|%t|%s|%s|%t", of.res, of.source, of.band, of.cut, of.hdr, of.audio, of.atmos)
			g := groups[k]
			if g == nil {
				row := base
				row.Res, row.Source, row.Band = of.res, of.source, of.band
				row.Hdr, row.Audio, row.Atmos = of.hdr, of.audio, of.atmos
				g = &row
				groups[k] = g
				order = append(order, k)
			}
			g.N++
			g.Size += ef.Size
			if of.cut {
				g.Cut++
			}
		}
		for n, k := range order {
			if n > 0 {
				groups[k].Miss = 0 // counted once per series
			}
			rows = append(rows, *groups[k])
		}
	}
	return rows, failed, nil
}
