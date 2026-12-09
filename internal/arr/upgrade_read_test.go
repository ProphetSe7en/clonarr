package arr

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Every page is read until a short one, with the list's own filter on each.
func TestListWantedReadsEveryPage(t *testing.T) {
	f, c := newFakeArr(t, nil)
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v3/wanted/cutoff" {
			return false
		}
		if r.URL.Query().Get("monitored") != "true" || r.URL.Query().Get("pageSize") != strconv.Itoa(pageSize) {
			t.Errorf("filter or page size missing: %s", r.URL.RawQuery)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		n := pageSize
		if page == 2 {
			n = 3
		}
		recs := make([]string, n)
		for i := range recs {
			recs[i] = fmt.Sprintf(`{"id": %d, "seriesId": 7, "seasonNumber": %d, "title": "x"}`, page*1000+i, page)
		}
		fmt.Fprintf(w, `{"page": %d, "pageSize": %d, "totalRecords": %d, "records": [%s]}`,
			page, pageSize, pageSize+3, strings.Join(recs, ","))
		return true
	}
	got, err := c.ListWanted(WantedCutoff, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != pageSize+3 {
		t.Fatalf("want %d records, got %d", pageSize+3, len(got))
	}
	if got[0].SeriesID != 7 || got[0].SeasonNumber != 1 || got[pageSize].SeasonNumber != 2 {
		t.Errorf("records not decoded: %+v / %+v", got[0], got[pageSize])
	}
	if len(f.requests) != 2 {
		t.Errorf("want 2 calls, got %d", len(f.requests))
	}
}

func TestListWantedRefusesAnUnknownList(t *testing.T) {
	f, c := newFakeArr(t, nil)
	if _, err := c.ListWanted("all", true); err == nil {
		t.Fatal("want an error for an unknown list")
	}
	if len(f.requests) != 0 {
		t.Errorf("no call should be made, got %d", len(f.requests))
	}
}

// A paging answer that never ends is cut off at the cap, not read for ever.
func TestListPagesStopsAtTheCap(t *testing.T) {
	f, c := newFakeArr(t, nil)
	full := make([]string, pageSize)
	for i := range full {
		full[i] = `{"id": 1}`
	}
	body := `{"records": [` + strings.Join(full, ",") + `]}`
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte(body))
		return true
	}
	got, err := c.ListQueue()
	if err != nil {
		t.Fatalf("past the cap the records read are used, as the script does: %v", err)
	}
	if len(got) != maxPages*pageSize {
		t.Errorf("want %d records, got %d", maxPages*pageSize, len(got))
	}
	if len(f.requests) != maxPages {
		t.Errorf("want %d calls, got %d", maxPages, len(f.requests))
	}
}

// Shape as Sonarr sends it (checked on a live instance).
func TestListQueueDecodes(t *testing.T) {
	_, c := newFakeArr(t, map[string]string{"/api/v3/queue": `{"page": 1, "pageSize": 500, "totalRecords": 1, "records": [
	 {"id": 9, "seriesId": 4, "episodeId": 40, "title": "Show.S01.1080p-GRP", "downloadId": "ABC",
	  "added": "2026-12-01T10:00:00Z", "status": "completed", "trackedDownloadState": "importBlocked",
	  "trackedDownloadStatus": "warning",
	  "statusMessages": [{"title": "Show.S01E01", "messages": ["Not an upgrade for existing episode file(s)"]}]}]}`})
	got, err := c.ListQueue()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 record, got %d", len(got))
	}
	q := got[0]
	if q.SeriesID != 4 || q.DownloadID != "ABC" || q.Added == nil || q.TrackedDownloadState != "importBlocked" ||
		len(q.StatusMessages) != 1 || q.StatusMessages[0].Messages[0] != "Not an upgrade for existing episode file(s)" {
		t.Errorf("record not decoded: %+v", q)
	}
}
