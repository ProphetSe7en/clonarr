package arr

// upgrade_read.go: read calls Upgrade Search needs on top of library.go: the
// Wanted lists and the download queue. Both are paged in the Arr's API.

import (
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// pageSize is how many records one call to a paged list asks for.
const pageSize = 500

// maxPages caps how many pages of one list are read, so a broken paging
// answer cannot loop for ever. 100 pages of 500 is 50,000 records; past
// that the records read so far are used, as the script does.
const maxPages = 100

// pagedList is the envelope of the Arr's paged lists.
type pagedList[T any] struct {
	Page         int `json:"page"`
	PageSize     int `json:"pageSize"`
	TotalRecords int `json:"totalRecords"`
	Records      []T `json:"records"`
}

// listPages reads every page of a paged list. q holds the list's own
// filters; page and pageSize are added here.
func listPages[T any](c *ArrClient, path, what string, q url.Values) ([]T, error) {
	var out []T
	for page := 1; page <= maxPages; page++ {
		pq := url.Values{}
		for k, v := range q {
			pq[k] = v
		}
		pq.Set("page", strconv.Itoa(page))
		pq.Set("pageSize", strconv.Itoa(pageSize))
		var got pagedList[T]
		if err := c.getListJSON(path+"?"+pq.Encode(), what, &got); err != nil {
			return nil, err
		}
		out = append(out, got.Records...)
		if len(got.Records) < pageSize {
			return out, nil
		}
	}
	// As the script does: past the cap, go on with what was read.
	return out, nil
}

// --- Wanted ---

// Wanted list names.
const (
	WantedCutoff  = "cutoff"
	WantedMissing = "missing"
)

// ArrWantedRecord is one entry on a Wanted list: an episode on Sonarr (ID is
// the episode id, SeriesID its series), a movie on Radarr (ID is the movie
// id). Only the fields Upgrade Search reads are decoded.
type ArrWantedRecord struct {
	ID           int `json:"id"`
	SeriesID     int `json:"seriesId,omitempty"`
	SeasonNumber int `json:"seasonNumber,omitempty"`
}

// ListWanted returns the whole Wanted > Cutoff Unmet or Wanted > Missing
// list. monitored picks monitored (true) or unmonitored (false) entries; the
// Arr has no "both", so a caller wanting both asks twice.
func (c *ArrClient) ListWanted(list string, monitored bool) ([]ArrWantedRecord, error) {
	if list != WantedCutoff && list != WantedMissing {
		return nil, fmt.Errorf("unknown wanted list %q", list)
	}
	q := url.Values{}
	q.Set("monitored", strconv.FormatBool(monitored))
	return listPages[ArrWantedRecord](c, "/wanted/"+list, "wanted "+list, q)
}

// --- Queue ---

// ArrQueueStatusMessage is one of the messages the Arr attaches to a queue
// entry (why an import is blocked, for example).
type ArrQueueStatusMessage struct {
	Title    string   `json:"title"`
	Messages []string `json:"messages"`
}

// ArrQueueRecord is one download in the Arr's queue. A season pack is one
// record per episode, all with the same DownloadID.
type ArrQueueRecord struct {
	ID                    int                     `json:"id"`
	MovieID               int                     `json:"movieId,omitempty"`
	SeriesID              int                     `json:"seriesId,omitempty"`
	EpisodeID             int                     `json:"episodeId,omitempty"`
	Title                 string                  `json:"title"`
	DownloadID            string                  `json:"downloadId,omitempty"`
	Added                 *time.Time              `json:"added,omitempty"`
	Status                string                  `json:"status,omitempty"`
	TrackedDownloadState  string                  `json:"trackedDownloadState,omitempty"`
	TrackedDownloadStatus string                  `json:"trackedDownloadStatus,omitempty"`
	StatusMessages        []ArrQueueStatusMessage `json:"statusMessages,omitempty"`
	ErrorMessage          string                  `json:"errorMessage,omitempty"`
}

// ListQueue returns every download in the queue.
func (c *ArrClient) ListQueue() ([]ArrQueueRecord, error) {
	return listPages[ArrQueueRecord](c, "/queue", "queue", url.Values{})
}

// ArrHealth is one of the Arr's health check messages (System > Status).
type ArrHealth struct {
	Source  string `json:"source"`
	Type    string `json:"type"` // ok, notice, warning, error
	Message string `json:"message"`
	WikiURL string `json:"wikiUrl,omitempty"` // tells variants of one check apart
}

// ListHealth returns the Arr's current health check messages.
func (c *ArrClient) ListHealth() ([]ArrHealth, error) {
	var out []ArrHealth
	if err := c.getJSON("/health", "health", &out); err != nil {
		return nil, err
	}
	return out, nil
}
