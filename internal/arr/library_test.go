package arr

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeArr answers fixed JSON per path and records every request it gets.
type fakeArr struct {
	mu       sync.Mutex
	requests []*url.URL
	routes   map[string]string // path -> JSON body
	handler  func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeArr(t *testing.T, routes map[string]string) (*fakeArr, *ArrClient) {
	t.Helper()
	f := &fakeArr{routes: routes}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		u := *r.URL
		f.requests = append(f.requests, &u)
		f.mu.Unlock()
		if r.Header.Get("X-Api-Key") != "k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.handler != nil && f.handler(w, r) {
			return
		}
		body, ok := f.routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return f, NewArrClient(srv.URL, "k", "", "", NewHTTPClient(10*time.Second))
}

// Shapes as Radarr 7.0 sends them. /movie embeds the file without custom
// formats; that is why ListMovieFiles exists.
const movieListJSON = `[
 {"id": 1, "title": "Example Movie", "sortTitle": "example movie", "year": 2003, "tmdbId": 101, "imdbId": "tt0000101",
  "path": "/data/movies/Example Movie (2003)", "rootFolderPath": "/data/movies", "qualityProfileId": 4,
  "monitored": true, "hasFile": true, "isAvailable": true, "tags": [2], "sizeOnDisk": 800000000,
  "movieFile": {"id": 11, "movieId": 1, "relativePath": "Example.Movie.2003.DVD.x264-GRP.mkv",
   "releaseGroup": "GRP", "size": 800000000, "qualityCutoffNotMet": true,
   "quality": {"quality": {"id": 2, "name": "DVD", "source": "dvd", "resolution": 0, "modifier": "none"},
               "revision": {"version": 1, "real": 0, "isRepack": false}},
   "mediaInfo": {"audioCodec": "AC3", "audioChannels": 5.1, "videoCodec": "x264", "videoBitDepth": 8,
                 "videoDynamicRange": "", "videoDynamicRangeType": "", "resolution": "712x480"}}},
 {"id": 2, "title": "Missing Movie", "year": 2020, "tmdbId": 102, "path": "/data/movies/Missing Movie (2020)",
  "rootFolderPath": "/data/movies", "qualityProfileId": 4, "monitored": true, "hasFile": false, "tags": []}
]`

func TestListMoviesDecodesTheEmbeddedFile(t *testing.T) {
	_, c := newFakeArr(t, map[string]string{"/api/v3/movie": movieListJSON})
	movies, err := c.ListMovies()
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 2 {
		t.Fatalf("want 2 movies, got %d", len(movies))
	}
	m := movies[0]
	if m.RootFolderPath != "/data/movies" || m.QualityProfileID != 4 || m.TmdbID != 101 || len(m.Tags) != 1 {
		t.Errorf("movie fields not decoded: %+v", m)
	}
	f := m.MovieFile
	if f == nil || f.Quality == nil || f.MediaInfo == nil {
		t.Fatalf("movie file, quality or mediaInfo missing: %+v", f)
	}
	if f.Quality.Quality.Name != "DVD" || f.MediaInfo.AudioCodec != "AC3" || f.MediaInfo.AudioChannels != 5.1 || !f.QualityCutoffNotMet {
		t.Errorf("file fields not decoded: %+v / %+v", f.Quality, f.MediaInfo)
	}
	if movies[1].MovieFile != nil || movies[1].HasFile {
		t.Errorf("movie without a file should have none: %+v", movies[1])
	}
}

// Every id is asked for exactly once, in batches small enough for a URL, and
// an empty list makes no call (Radarr answers 400 to /moviefile without ids).
func TestListMovieFilesBatchesTheIds(t *testing.T) {
	f, c := newFakeArr(t, nil)
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v3/moviefile" {
			return false
		}
		ids := r.URL.Query()["movieId"]
		if len(ids) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return true
		}
		var parts []string
		for _, id := range ids {
			parts = append(parts, `{"id": `+id+`0, "movieId": `+id+`, "relativePath": "f.mkv", "size": 1,
			  "customFormats": [{"id": 5, "name": "DV"}], "customFormatScore": 1500}`)
		}
		_, _ = w.Write([]byte("[" + strings.Join(parts, ",") + "]"))
		return true
	}

	files, err := c.ListMovieFiles(nil)
	if err != nil || len(files) != 0 || len(f.requests) != 0 {
		t.Fatalf("empty id list: want no call and no files, got %d calls, %d files, err %v", len(f.requests), len(files), err)
	}

	ids := make([]int, 250)
	for i := range ids {
		ids[i] = i + 1
	}
	files, err = c.ListMovieFiles(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 3 {
		t.Errorf("250 ids should take 3 calls, took %d", len(f.requests))
	}
	seen := map[string]int{}
	for _, u := range f.requests {
		got := u.Query()["movieId"]
		if len(got) > movieFileBatch {
			t.Errorf("a call carried %d ids, max is %d", len(got), movieFileBatch)
		}
		for _, id := range got {
			seen[id]++
		}
	}
	for _, id := range ids {
		if seen[strconv.Itoa(id)] != 1 {
			t.Errorf("movie %d asked for %d times, want once", id, seen[strconv.Itoa(id)])
		}
	}
	if len(files) != 250 || files[0].CustomFormatScore != 1500 || files[0].CustomFormats[0].Name != "DV" {
		t.Errorf("files not decoded: %d files, first %+v", len(files), files[0])
	}
}

func TestListEpisodeFilesHasCustomFormats(t *testing.T) {
	f, c := newFakeArr(t, map[string]string{"/api/v3/episodefile": `[
	 {"id": 26, "seriesId": 2, "seasonNumber": 1, "relativePath": "Season 01/Example.S01E01.mkv", "size": 600000000,
	  "releaseGroup": "GRP", "releaseType": "singleEpisode", "qualityCutoffNotMet": false,
	  "quality": {"quality": {"id": 6, "name": "Bluray-720p", "source": "bluray", "resolution": 720}, "revision": {"version": 1}},
	  "mediaInfo": {"audioCodec": "AC3", "audioChannels": 5.1, "videoDynamicRangeType": "", "resolution": "1280x720"},
	  "customFormats": [{"id": 3, "name": "Language: Not English"}], "customFormatScore": -10000}]`})
	files, err := c.ListEpisodeFiles(2)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.requests[0].Query().Get("seriesId"); got != "2" {
		t.Errorf("seriesId = %q, want 2", got)
	}
	if len(files) != 1 || files[0].CustomFormatScore != -10000 || files[0].Quality.Quality.Resolution != 720 || files[0].ReleaseType != "singleEpisode" {
		t.Errorf("episode file not decoded: %+v", files)
	}
}

// An upgrade is an import (with the new score) plus a delete with reason
// Upgrade (without a score). The data map keeps both readable.
func TestListHistorySinceSendsTheFilterAndDecodesData(t *testing.T) {
	f, c := newFakeArr(t, map[string]string{"/api/v3/history/since": `[
	 {"id": 7, "eventType": "downloadFolderImported", "date": "2026-12-01T10:00:00Z", "movieId": 1,
	  "sourceTitle": "Example.Movie.2003.1080p.BluRay.x264-NEW",
	  "quality": {"quality": {"id": 7, "name": "Bluray-1080p", "resolution": 1080}, "revision": {"version": 1}},
	  "customFormats": [{"id": 9, "name": "HD Bluray Tier 01"}], "customFormatScore": 1800,
	  "data": {"customFormatScore": "1800", "releaseGroup": "NEW", "importedPath": "/data/movies/x.mkv"}},
	 {"id": 8, "eventType": "movieFileDeleted", "date": "2026-12-01T10:00:01Z", "movieId": 1,
	  "sourceTitle": "/data/movies/old.mkv", "customFormatScore": 0,
	  "quality": {"quality": {"id": 2, "name": "DVD"}, "revision": {"version": 1}},
	  "data": {"reason": "Upgrade", "releaseGroup": "GRP", "size": "800000000"}}]`})

	since := time.Date(2026, 12, 1, 11, 0, 0, 0, time.FixedZone("CET", 3600))
	recs, err := c.ListHistorySince(since, HistoryImported)
	if err != nil {
		t.Fatal(err)
	}
	q := f.requests[0].Query()
	if q.Get("date") != "2026-12-01T10:00:00Z" {
		t.Errorf("date should be sent in UTC, got %q", q.Get("date"))
	}
	if q.Get("eventType") != "downloadFolderImported" {
		t.Errorf("eventType = %q", q.Get("eventType"))
	}
	if len(recs) != 2 || recs[0].CustomFormatScore != 1800 || recs[1].Data["reason"] != "Upgrade" {
		t.Errorf("history not decoded: %+v", recs)
	}

	if _, err := c.ListHistorySince(since, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.requests[1].Query()["eventType"]; ok {
		t.Error("an empty event type must not be sent as a filter")
	}
}

func TestListHistoryPage(t *testing.T) {
	f, c := newFakeArr(t, map[string]string{"/api/v3/history": `{"page": 2, "pageSize": 50, "totalRecords": 120,
	  "records": [{"id": 1, "eventType": "movieFileRenamed", "date": "2026-12-07T19:20:00Z", "movieId": 1,
	  "sourceTitle": "x", "data": {"sourcePath": "/a/old.mkv", "path": "/a/new.mkv"}}]}`})
	p, err := c.ListHistoryPage(2, 50)
	if err != nil {
		t.Fatal(err)
	}
	q := f.requests[0].Query()
	if q.Get("page") != "2" || q.Get("pageSize") != "50" || q.Get("sortDirection") != "descending" {
		t.Errorf("paging not sent: %v", q)
	}
	if p.TotalRecords != 120 || p.Records[0].Data["path"] != "/a/new.mkv" {
		t.Errorf("page not decoded: %+v", p)
	}
}

// Radarr and Sonarr use different parameters and paths for the same thing;
// mixing them up would ask about the wrong item.
func TestRenameAndFolderUseTheAppsOwnParameters(t *testing.T) {
	f, c := newFakeArr(t, map[string]string{
		"/api/v3/rename":          `[{"movieId": 1, "movieFileId": 11, "existingPath": "old.mkv", "newPath": "New (2003).mkv"}]`,
		"/api/v3/movie/1/folder":  `{"folder": "Example Movie (2003) {imdb-tt0000101}"}`,
		"/api/v3/series/2/folder": `{"folder": "Example Show (2011) {tvdb-201}"}`,
	})

	items, err := c.RenamePreview("radarr", 1)
	if err != nil {
		t.Fatal(err)
	}
	if f.requests[0].Query().Get("movieId") != "1" || items[0].MovieFileID != 11 || items[0].NewPath != "New (2003).mkv" {
		t.Errorf("radarr preview: query %v, items %+v", f.requests[0].Query(), items)
	}
	if _, err := c.RenamePreview("sonarr", 2); err != nil {
		t.Fatal(err)
	}
	if f.requests[1].Query().Get("seriesId") != "2" {
		t.Errorf("sonarr preview should send seriesId, sent %v", f.requests[1].Query())
	}

	if got, err := c.ExpectedFolder("radarr", 1); err != nil || got != "Example Movie (2003) {imdb-tt0000101}" {
		t.Errorf("radarr folder = %q, %v", got, err)
	}
	if got, err := c.ExpectedFolder("sonarr", 2); err != nil || got != "Example Show (2011) {tvdb-201}" {
		t.Errorf("sonarr folder = %q, %v", got, err)
	}

	before := len(f.requests)
	if _, err := c.RenamePreview("lidarr", 1); err == nil {
		t.Error("an unknown app type must be refused")
	}
	if _, err := c.ExpectedFolder("", 1); err == nil {
		t.Error("an empty app type must be refused")
	}
	if len(f.requests) != before {
		t.Error("a refused app type must not reach the instance")
	}
}

// Names with spaces, brackets, ! and non-ASCII letters reach the parser as
// they are, and both apps' answers come back through Info.
func TestParseEscapesTheNameAndReadsBothApps(t *testing.T) {
	name := "Example Show (2011) - S01E20 - Spåkvinnen [Bluray-720p][AC3 5.1]-GRP & Co!.mkv"
	f, c := newFakeArr(t, nil)
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v3/parse" {
			return false
		}
		if r.URL.Query().Get("title") == name {
			_, _ = w.Write([]byte(`{"title": "x", "parsedEpisodeInfo": {"releaseGroup": "GRP", "seasonNumber": 1,
			  "episodeNumbers": [20], "quality": {"quality": {"name": "Bluray-720p", "resolution": 720}},
			  "languages": [{"id": 0, "name": "Unknown"}]},
			  "customFormats": [{"id": 1, "name": "x264"}], "customFormatScore": 25}`))
			return true
		}
		_, _ = w.Write([]byte(`{"title": "x", "parsedMovieInfo": {"releaseGroup": "HANDJOB", "edition": ""},
		  "customFormats": [], "customFormatScore": 0}`))
		return true
	}

	p, err := c.Parse(name)
	if err != nil {
		t.Fatal(err)
	}
	info := p.Info()
	if info == nil || info.ReleaseGroup != "GRP" || len(info.EpisodeNumbers) != 1 || info.EpisodeNumbers[0] != 20 {
		t.Fatalf("the name did not arrive intact or was not decoded: %+v", info)
	}
	if p.CustomFormatScore != 25 || p.CustomFormats[0].Name != "x264" {
		t.Errorf("custom formats not decoded: %+v", p)
	}

	p, err = c.Parse("Example.Movie.2003.DVD-HANDJOB")
	if err != nil || p.Info() == nil || p.Info().ReleaseGroup != "HANDJOB" {
		t.Errorf("movie parse: %+v, %v", p, err)
	}

	empty := &ArrParseResult{}
	if empty.Info() != nil {
		t.Error("an unparsed name should give no info")
	}
}

func TestExtraFilesTagsAndCommand(t *testing.T) {
	_, c := newFakeArr(t, map[string]string{
		"/api/v3/extrafile": `[{"id": 1, "movieId": 1, "movieFileId": 0, "relativePath": "Example.en.srt", "extension": ".srt", "type": "subtitle"}]`,
		"/api/v3/tag":       `[{"id": 2, "label": "keep-name"}]`,
		"/api/v3/command/5": `{"id": 5, "name": "RenameFiles", "status": "completed", "result": "successful",
		  "message": "1 selected movie files renamed for Example Movie", "queued": "2026-12-07T19:20:00Z"}`,
	})
	extras, err := c.ListExtraFiles(1)
	if err != nil || len(extras) != 1 || extras[0].MovieFileID != 0 || extras[0].Type != "subtitle" {
		t.Errorf("extra files: %+v, %v", extras, err)
	}
	tags, err := c.ListTags()
	if err != nil || len(tags) != 1 || tags[0].Label != "keep-name" {
		t.Errorf("tags: %+v, %v", tags, err)
	}
	cmd, err := c.GetCommand(5)
	if err != nil || !cmd.Finished() || cmd.Message == "" {
		t.Errorf("command: %+v, %v", cmd, err)
	}
	for status, want := range map[string]bool{"queued": false, "started": false, "completed": true, "failed": true, "aborted": true, "cancelled": true, "orphaned": true} {
		if got := (&ArrCommand{Status: status}).Finished(); got != want {
			t.Errorf("Finished(%s) = %v, want %v", status, got, want)
		}
	}
}

// A refusal from the instance comes back as an error naming the status and
// what was asked for, never as an empty library.
func TestErrorsAreNotAnEmptyLibrary(t *testing.T) {
	f, c := newFakeArr(t, nil)
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message": "database is locked"}`))
		return true
	}
	movies, err := c.ListMovies()
	if err == nil || movies != nil {
		t.Fatalf("want an error and no movies, got %v, %v", movies, err)
	}
	if !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "movies") {
		t.Errorf("error should name the status and the resource: %v", err)
	}
	if _, err := c.ListMovieFiles([]int{1}); err == nil {
		t.Error("movie files: want an error")
	}
}

// An answer over the limit is reported as too large, not cut off and then
// reported as broken JSON. The full-library lists get a higher limit than
// other calls.
func TestTooLargeAnswerIsNamed(t *testing.T) {
	f, c := newFakeArr(t, nil)
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte("[" + strings.Repeat(`{"id": 1, "title": "x"},`, 100) + `{"id": 2}]`))
		return true
	}
	small := int64(1 << 10)
	if _, _, err := c.doRequest("GET", "/movie", nil, small); !errors.Is(err, ErrResponseTooLarge) {
		t.Errorf("want ErrResponseTooLarge, got %v", err)
	}
	var out []ArrMovie
	if err := c.getJSONLimit("/movie", "movies", &out, small); !errors.Is(err, ErrResponseTooLarge) {
		t.Errorf("getJSONLimit: want ErrResponseTooLarge, got %v", err)
	}
	if err := c.getJSONLimit("/movie", "movies", &out, 1<<20); err != nil || len(out) != 101 {
		t.Errorf("under the limit: %d movies, %v", len(out), err)
	}
	if maxListResponse <= maxResponse {
		t.Error("the list limit must be higher than the default")
	}
}

// A big Sonarr can take longer than the shared client's timeout to start
// answering /series. On a WithLongReads client, full-library reads get the
// longer listTimeout; a single item still gives up at the shared timeout, and
// so does every read on a plain client.
func TestFullLibraryReadOutlastsTheSharedTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v3/series" {
			_, _ = w.Write([]byte(`[{"id":1,"title":"A"}]`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	shared := NewHTTPClient(100 * time.Millisecond)
	short := NewArrClient(srv.URL, "k", "", "", shared)
	if _, err := short.ListSeries(); err == nil {
		t.Fatal("without WithLongReads a list read should keep the shared timeout")
	}
	c := short.WithLongReads()

	series, err := c.ListSeries()
	if err != nil || len(series) != 1 {
		t.Fatalf("ListSeries: got %d series, err %v", len(series), err)
	}
	if _, _, err := c.DoRequest("GET", "/system/status", nil); err == nil {
		t.Fatal("a single request should still give up at the shared timeout")
	}
	if shared.Timeout != 100*time.Millisecond {
		t.Fatalf("the shared client was changed: %v", shared.Timeout)
	}
}
