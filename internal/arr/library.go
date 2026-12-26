package arr

// library.go: read calls for the movies, series and files in a Radarr or
// Sonarr library. Used by the library features (Overview, Rename, Upgrade
// Search). Everything here is a GET; the calls that change the library live
// with the features that need them.
//
// Response shapes were checked against Radarr 7.0 and Sonarr 4.0. Only the
// fields the features read are decoded.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// getJSON runs a GET and decodes a 200 answer into out. what names the
// resource in error messages.
func (c *ArrClient) getJSON(path, what string, out any) error {
	return c.getJSONLimit(path, what, out, maxResponse)
}

// getListJSON is getJSON for the full-library lists, which can be large.
// On a WithLongReads client they also get the longer listTimeout.
func (c *ArrClient) getListJSON(path, what string, out any) error {
	return c.getJSONOn(c.listClient(), path, what, out, maxListResponse)
}

func (c *ArrClient) getJSONLimit(path, what string, out any, limit int64) error {
	return c.getJSONOn(c.client, path, what, out, limit)
}

func (c *ArrClient) getJSONOn(client *http.Client, path, what string, out any, limit int64) error {
	data, status, err := c.doRequestOn(client, "GET", path, nil, limit)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("%s: HTTP %d: %s", what, status, truncate(string(data), 200))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse %s: %w", what, err)
	}
	return nil
}

// --- Items ---

// ArrMovie is one movie from /movie. MovieFile is set when the movie has a
// file on disk; it carries mediaInfo but not the custom formats or score
// (those come from /moviefile, see ListMovieFiles).
type ArrMovie struct {
	ID                  int           `json:"id"`
	Title               string        `json:"title"`
	SortTitle           string        `json:"sortTitle,omitempty"`
	Year                int           `json:"year,omitempty"`
	TmdbID              int           `json:"tmdbId,omitempty"`
	ImdbID              string        `json:"imdbId,omitempty"`
	Path                string        `json:"path,omitempty"`
	RootFolderPath      string        `json:"rootFolderPath,omitempty"`
	QualityProfileID    int           `json:"qualityProfileId,omitempty"`
	Monitored           bool          `json:"monitored"`
	HasFile             bool          `json:"hasFile"`
	IsAvailable         bool          `json:"isAvailable"`
	Tags                []int         `json:"tags"`
	SizeOnDisk          int64         `json:"sizeOnDisk,omitempty"`
	MovieFile           *ArrMovieFile `json:"movieFile,omitempty"`
	Added               time.Time     `json:"added,omitempty"`
	InCinemas           *time.Time    `json:"inCinemas,omitempty"`
	DigitalRelease      *time.Time    `json:"digitalRelease,omitempty"`
	PhysicalRelease     *time.Time    `json:"physicalRelease,omitempty"`
	MinimumAvailability string        `json:"minimumAvailability,omitempty"`
}

// ArrSeries is one series from /series.
type ArrSeries struct {
	ID               int             `json:"id"`
	Title            string          `json:"title"`
	SortTitle        string          `json:"sortTitle,omitempty"`
	Year             int             `json:"year,omitempty"`
	TvdbID           int             `json:"tvdbId,omitempty"`
	TvMazeID         int             `json:"tvMazeId,omitempty"`
	TmdbID           int             `json:"tmdbId,omitempty"`
	ImdbID           string          `json:"imdbId,omitempty"`
	Path             string          `json:"path,omitempty"`
	RootFolderPath   string          `json:"rootFolderPath,omitempty"`
	QualityProfileID int             `json:"qualityProfileId,omitempty"`
	SeriesType       string          `json:"seriesType,omitempty"` // standard / daily / anime
	Monitored        bool            `json:"monitored"`
	Tags             []int           `json:"tags"`
	Statistics       *ArrSeriesStats `json:"statistics,omitempty"`
	Added            time.Time       `json:"added,omitempty"`
	FirstAired       *time.Time      `json:"firstAired,omitempty"`
	Seasons          []ArrSeason     `json:"seasons,omitempty"`
}

// ArrSeason is the part of a series' season the features read.
type ArrSeason struct {
	SeasonNumber int             `json:"seasonNumber"`
	Monitored    bool            `json:"monitored"`
	Statistics   *ArrSeasonStats `json:"statistics,omitempty"`
}

// ArrSeasonStats: NextAiring is set while an episode of the season is still
// to air.
type ArrSeasonStats struct {
	NextAiring *time.Time `json:"nextAiring,omitempty"`
}

// ArrSeriesStats is the part of a series' statistics the features read.
type ArrSeriesStats struct {
	EpisodeFileCount int   `json:"episodeFileCount"`
	EpisodeCount     int   `json:"episodeCount"`
	SizeOnDisk       int64 `json:"sizeOnDisk"`
}

// ListMovies returns every movie on a Radarr instance.
func (c *ArrClient) ListMovies() ([]ArrMovie, error) {
	var out []ArrMovie
	if err := c.getListJSON("/movie", "movies", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListSeries returns every series on a Sonarr instance.
func (c *ArrClient) ListSeries() ([]ArrSeries, error) {
	var out []ArrSeries
	if err := c.getListJSON("/series", "series", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Files ---

// ArrFileQuality is the quality envelope on a file or history record:
// {"quality": {...}, "revision": {...}}.
type ArrFileQuality struct {
	Quality  ArrQualityRef `json:"quality"`
	Revision struct {
		Version  int  `json:"version"`
		Real     int  `json:"real"`
		IsRepack bool `json:"isRepack"`
	} `json:"revision"`
}

// ArrCFRef is a custom format as it appears on a file or history record.
type ArrCFRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ArrMediaInfo is the part of a file's mediaInfo the features read. The
// values are what the Arr's own probe found at import.
type ArrMediaInfo struct {
	AudioCodec            string  `json:"audioCodec,omitempty"` // formatted by the Arr, e.g. "TrueHD", "EAC3"
	AudioChannels         float64 `json:"audioChannels,omitempty"`
	AudioLanguages        string  `json:"audioLanguages,omitempty"`
	VideoCodec            string  `json:"videoCodec,omitempty"`
	VideoBitDepth         int     `json:"videoBitDepth,omitempty"`
	VideoDynamicRange     string  `json:"videoDynamicRange,omitempty"`
	VideoDynamicRangeType string  `json:"videoDynamicRangeType,omitempty"` // "", "HDR10", "HDR10Plus", "DV", "DV HDR10", ...
	Resolution            string  `json:"resolution,omitempty"`            // "3840x2160"
	RunTime               string  `json:"runTime,omitempty"`
	Subtitles             string  `json:"subtitles,omitempty"`
}

// ArrMovieFile is a movie's file. CustomFormats and CustomFormatScore are
// only filled when it comes from /moviefile, never when embedded in /movie.
type ArrMovieFile struct {
	ID                  int             `json:"id"`
	MovieID             int             `json:"movieId"`
	RelativePath        string          `json:"relativePath"`
	Path                string          `json:"path,omitempty"`
	SceneName           string          `json:"sceneName,omitempty"`
	ReleaseGroup        string          `json:"releaseGroup,omitempty"`
	Edition             string          `json:"edition,omitempty"`
	Size                int64           `json:"size"`
	DateAdded           time.Time       `json:"dateAdded,omitempty"`
	Quality             *ArrFileQuality `json:"quality,omitempty"`
	MediaInfo           *ArrMediaInfo   `json:"mediaInfo,omitempty"`
	QualityCutoffNotMet bool            `json:"qualityCutoffNotMet"`
	CustomFormats       []ArrCFRef      `json:"customFormats,omitempty"`
	CustomFormatScore   int             `json:"customFormatScore"`
}

// ArrEpisodeFile is one episode file from /episodefile. It always carries
// the custom formats and score.
type ArrEpisodeFile struct {
	ID                  int             `json:"id"`
	SeriesID            int             `json:"seriesId"`
	SeasonNumber        int             `json:"seasonNumber"`
	RelativePath        string          `json:"relativePath"`
	Path                string          `json:"path,omitempty"`
	SceneName           string          `json:"sceneName,omitempty"`
	ReleaseGroup        string          `json:"releaseGroup,omitempty"`
	ReleaseType         string          `json:"releaseType,omitempty"`
	Size                int64           `json:"size"`
	DateAdded           time.Time       `json:"dateAdded,omitempty"`
	Quality             *ArrFileQuality `json:"quality,omitempty"`
	MediaInfo           *ArrMediaInfo   `json:"mediaInfo,omitempty"`
	QualityCutoffNotMet bool            `json:"qualityCutoffNotMet"`
	CustomFormats       []ArrCFRef      `json:"customFormats,omitempty"`
	CustomFormatScore   int             `json:"customFormatScore"`
}

// movieFileBatch is how many movie ids go into one /moviefile call. Each id
// adds about 12 bytes to the URL, so 100 stays well under any proxy's limit.
const movieFileBatch = 100

// ListMovieFiles returns the files of the given movies, with custom formats
// and score. Radarr answers 400 without an id, so an empty list returns
// nothing without a call. Ids are sent in batches of movieFileBatch.
func (c *ArrClient) ListMovieFiles(movieIDs []int) ([]ArrMovieFile, error) {
	var out []ArrMovieFile
	for start := 0; start < len(movieIDs); start += movieFileBatch {
		end := min(start+movieFileBatch, len(movieIDs))
		q := url.Values{}
		for _, id := range movieIDs[start:end] {
			q.Add("movieId", strconv.Itoa(id))
		}
		var batch []ArrMovieFile
		if err := c.getJSON("/moviefile?"+q.Encode(), "movie files", &batch); err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

// ListEpisodeFiles returns the episode files of one series.
func (c *ArrClient) ListEpisodeFiles(seriesID int) ([]ArrEpisodeFile, error) {
	var out []ArrEpisodeFile
	if err := c.getJSON("/episodefile?seriesId="+strconv.Itoa(seriesID), "episode files", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ArrExtraFile is a file Radarr keeps next to a movie (subtitles, nfo, ...).
// MovieFileID 0 means it is not linked to the movie file, and a rename of the
// movie file leaves it with its old name.
type ArrExtraFile struct {
	ID           int    `json:"id"`
	MovieID      int    `json:"movieId"`
	MovieFileID  int    `json:"movieFileId"`
	RelativePath string `json:"relativePath"`
	Extension    string `json:"extension"`
	Type         string `json:"type"` // subtitle / metadata / other
}

// ListExtraFiles returns the extra files of one movie. Radarr only: Sonarr
// has no such endpoint.
func (c *ArrClient) ListExtraFiles(movieID int) ([]ArrExtraFile, error) {
	var out []ArrExtraFile
	if err := c.getJSON("/extrafile?movieId="+strconv.Itoa(movieID), "extra files", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Tags ---

// ArrTag is a tag id and its label.
type ArrTag struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

// ListTags returns every tag on the instance.
func (c *ArrClient) ListTags() ([]ArrTag, error) {
	var out []ArrTag
	if err := c.getJSON("/tag", "tags", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- History ---

// History event type names, as the Arr's API writes them and as the
// eventType filter takes them. Names rather than numbers: the numbers differ
// between Radarr and Sonarr.
const (
	HistoryGrabbed         = "grabbed"
	HistoryImported        = "downloadFolderImported"
	HistoryDownloadFailed  = "downloadFailed"
	HistoryMovieDeleted    = "movieFileDeleted"
	HistoryMovieRenamed    = "movieFileRenamed"
	HistoryEpisodeDeleted  = "episodeFileDeleted"
	HistoryEpisodeRenamed  = "episodeFileRenamed"
	HistoryDownloadIgnored = "downloadIgnored"
)

// ArrHistoryRecord is one history event. Data holds the event's details as
// strings, for example "customFormatScore" on an import, "reason" on a
// delete ("Upgrade", "Manual", "MissingFromDisk", "ManualOverride") and
// "sourcePath" / "path" on a rename. The key casing is as the API sends it.
type ArrHistoryRecord struct {
	ID                int               `json:"id"`
	EventType         string            `json:"eventType"`
	Date              time.Time         `json:"date"`
	MovieID           int               `json:"movieId,omitempty"`
	SeriesID          int               `json:"seriesId,omitempty"`
	EpisodeID         int               `json:"episodeId,omitempty"`
	SourceTitle       string            `json:"sourceTitle"`
	DownloadID        string            `json:"downloadId,omitempty"`
	Quality           *ArrFileQuality   `json:"quality,omitempty"`
	CustomFormats     []ArrCFRef        `json:"customFormats,omitempty"`
	CustomFormatScore int               `json:"customFormatScore"`
	Data              map[string]string `json:"data,omitempty"`
}

// ListHistorySince returns every history event since the given time, oldest
// first, optionally only of one event type (empty for all). The endpoint is
// not paged, so keep the window short on a large library.
func (c *ArrClient) ListHistorySince(since time.Time, eventType string) ([]ArrHistoryRecord, error) {
	q := url.Values{}
	q.Set("date", since.UTC().Format(time.RFC3339))
	if eventType != "" {
		q.Set("eventType", eventType)
	}
	var out []ArrHistoryRecord
	if err := c.getListJSON("/history/since?"+q.Encode(), "history", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ArrHistoryPage is one page of /history, newest first.
type ArrHistoryPage struct {
	Page         int                `json:"page"`
	PageSize     int                `json:"pageSize"`
	TotalRecords int                `json:"totalRecords"`
	Records      []ArrHistoryRecord `json:"records"`
}

// ListHistoryPage returns one page of history, newest first. page starts at 1.
func (c *ArrClient) ListHistoryPage(page, pageSize int) (*ArrHistoryPage, error) {
	q := url.Values{}
	q.Set("page", strconv.Itoa(page))
	q.Set("pageSize", strconv.Itoa(pageSize))
	q.Set("sortKey", "date")
	q.Set("sortDirection", "descending")
	var out ArrHistoryPage
	if err := c.getJSON("/history?"+q.Encode(), "history", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Commands ---

// ArrCommand is the state of a command the Arr queued (a rename, a search).
// Status is "queued", "started", "completed", "failed", "aborted",
// "cancelled" or "orphaned" (it was running when the Arr stopped; the Arr
// marks it so at its next start). A command that was accepted has not
// necessarily run.
type ArrCommand struct {
	ID      int        `json:"id"`
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Result  string     `json:"result,omitempty"`
	Message string     `json:"message,omitempty"`
	Queued  time.Time  `json:"queued,omitempty"`
	Started *time.Time `json:"started,omitempty"`
	Ended   *time.Time `json:"ended,omitempty"`
	// Body is the command as it was sent.
	Body map[string]any `json:"body,omitempty"`
}

// Finished reports whether the command has stopped, either way.
func (cmd *ArrCommand) Finished() bool {
	switch cmd.Status {
	case "completed", "failed", "aborted", "cancelled", "orphaned":
		return true
	}
	return false
}

// GetCommand returns the state of one command.
func (c *ArrClient) GetCommand(id int) (*ArrCommand, error) {
	var out ArrCommand
	if err := c.getJSON("/command/"+strconv.Itoa(id), "command", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Rename ---

// ArrRenameItem is one file the Arr would rename, from /rename. Paths are
// relative to the movie or series folder. Sonarr fills the episode fields,
// Radarr the movie ones.
type ArrRenameItem struct {
	MovieID        int    `json:"movieId,omitempty"`
	MovieFileID    int    `json:"movieFileId,omitempty"`
	SeriesID       int    `json:"seriesId,omitempty"`
	SeasonNumber   int    `json:"seasonNumber,omitempty"`
	EpisodeNumbers []int  `json:"episodeNumbers,omitempty"`
	EpisodeFileID  int    `json:"episodeFileId,omitempty"`
	ExistingPath   string `json:"existingPath"`
	NewPath        string `json:"newPath"`
}

// itemParam is the query parameter and path segment for an app type.
func itemParam(appType string) (param, segment string, err error) {
	switch appType {
	case "radarr":
		return "movieId", "movie", nil
	case "sonarr":
		return "seriesId", "series", nil
	}
	return "", "", fmt.Errorf("unknown app type %q", appType)
}

// RenamePreview returns the files of one movie or series whose name does not
// match the naming format. It covers file names (and season folders, as part
// of the path), not the movie or series folder itself: see ExpectedFolder.
func (c *ArrClient) RenamePreview(appType string, id int) ([]ArrRenameItem, error) {
	param, _, err := itemParam(appType)
	if err != nil {
		return nil, err
	}
	var out []ArrRenameItem
	if err := c.getJSON("/rename?"+param+"="+strconv.Itoa(id), "rename preview", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ExpectedFolder returns the folder name the Arr's folder format gives a
// movie or series: just the name, not the root folder in front of it.
func (c *ArrClient) ExpectedFolder(appType string, id int) (string, error) {
	_, segment, err := itemParam(appType)
	if err != nil {
		return "", err
	}
	var out struct {
		Folder string `json:"folder"`
	}
	if err := c.getJSON("/"+segment+"/"+strconv.Itoa(id)+"/folder", "folder name", &out); err != nil {
		return "", err
	}
	return out.Folder, nil
}

// --- Parse ---

// ArrParsedInfo is what the Arr's parser reads from a release or file name.
// Sonarr fills EpisodeNumbers and SeasonNumber, Radarr Edition.
type ArrParsedInfo struct {
	ReleaseGroup   string          `json:"releaseGroup,omitempty"`
	Quality        *ArrFileQuality `json:"quality,omitempty"`
	Languages      []ArrCFRef      `json:"languages,omitempty"` // {id, name}, same shape
	Edition        string          `json:"edition,omitempty"`
	SeasonNumber   int             `json:"seasonNumber,omitempty"`
	EpisodeNumbers []int           `json:"episodeNumbers,omitempty"`
	// How anime and daily shows are numbered.
	AbsoluteEpisodeNumbers []int  `json:"absoluteEpisodeNumbers,omitempty"`
	AirDate                string `json:"airDate,omitempty"`
}

// ArrParseResult is the answer from /parse: what the name says, and the
// custom formats and score the name would get.
type ArrParseResult struct {
	Title             string         `json:"title"`
	ParsedMovieInfo   *ArrParsedInfo `json:"parsedMovieInfo,omitempty"`
	ParsedEpisodeInfo *ArrParsedInfo `json:"parsedEpisodeInfo,omitempty"`
	CustomFormats     []ArrCFRef     `json:"customFormats,omitempty"`
	CustomFormatScore int            `json:"customFormatScore"`
}

// Info returns the parsed info for either app, or nil when the name could
// not be parsed.
func (p *ArrParseResult) Info() *ArrParsedInfo {
	if p.ParsedMovieInfo != nil {
		return p.ParsedMovieInfo
	}
	return p.ParsedEpisodeInfo
}

// Parse asks the Arr's parser what a name means.
func (c *ArrClient) Parse(title string) (*ArrParseResult, error) {
	var out ArrParseResult
	if err := c.getJSON("/parse?title="+url.QueryEscape(title), "parse", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Episodes and folders ---

// ArrEpisode is one episode from /episode. EpisodeFileID 0 means no file.
type ArrEpisode struct {
	ID            int    `json:"id"`
	SeriesID      int    `json:"seriesId"`
	SeasonNumber  int    `json:"seasonNumber"`
	EpisodeNumber int    `json:"episodeNumber"`
	Title         string `json:"title"`
	EpisodeFileID int    `json:"episodeFileId"`
	HasFile       bool   `json:"hasFile"`
	Monitored     bool   `json:"monitored"`
	// AirDateUtc is nil when the Arr has no air date for it.
	AirDateUtc *time.Time `json:"airDateUtc,omitempty"`
}

// ListEpisodes returns every episode of one series (Sonarr).
func (c *ArrClient) ListEpisodes(seriesID int) ([]ArrEpisode, error) {
	var out []ArrEpisode
	if err := c.getJSON("/episode?seriesId="+strconv.Itoa(seriesID), "episodes", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListFolderNames returns the names of the folders inside dir, as the Arr
// sees its disk (none if dir does not exist).
func (c *ArrClient) ListFolderNames(dir string) ([]string, error) {
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	var out struct {
		Directories []struct {
			Name string `json:"name"`
		} `json:"directories"`
	}
	q := url.Values{}
	q.Set("path", dir)
	q.Set("includeFiles", "false")
	if err := c.getJSON("/filesystem?"+q.Encode(), "folders", &out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Directories))
	for _, d := range out.Directories {
		names = append(names, d.Name)
	}
	return names, nil
}
