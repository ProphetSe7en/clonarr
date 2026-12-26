package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clonarr/internal/core"
)

// A plan that takes longer than a request may is read in the background:
// the request answers {reading: true}, a later one gets the plan from the
// same read, and the Arr is read once.
func TestUpgradePlanReadsInBackground(t *testing.T) {
	old := upgradePlanWait
	upgradePlanWait = 50 * time.Millisecond
	defer func() { upgradePlanWait = old }()

	release := make(chan struct{})
	var movieReads atomic.Int32
	arrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/movie"):
			movieReads.Add(1)
			_, _ = w.Write([]byte(`[{"id":1,"title":"Alien","year":1979,"monitored":true,"hasFile":true,"qualityProfileId":1,"status":"released"}]`))
		case strings.HasSuffix(r.URL.Path, "/moviefile"):
			<-release // a big library: the file read outlasts the request
			_, _ = w.Write([]byte(`[{"id":10,"movieId":1,"customFormatScore":5}]`))
		case strings.HasSuffix(r.URL.Path, "/qualityprofile"):
			_, _ = w.Write([]byte(`[{"id":1,"name":"HD","upgradeAllowed":true}]`))
		case strings.HasSuffix(r.URL.Path, "/queue"):
			_, _ = w.Write([]byte(`{"page":1,"pageSize":1000,"totalRecords":0,"records":[]}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer arrSrv.Close()
	defer close(release)

	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	s := &Server{Core: app}
	inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: arrSrv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	set := core.UpgradeSettings{Count: 5, Mode: core.UpgradeModeAll, Order: core.UpgradeOrderScoreLowest,
		Monitored: core.UpgradeMonitoredYes, SearchTag: "searched"}
	if err := app.Library.SetUpgradeSettings(inst.ID, set); err != nil {
		t.Fatal(err)
	}
	get := func(query string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/instances/"+inst.ID+"/upgrade/plan"+query, nil)
		req.SetPathValue("id", inst.ID)
		s.handleUpgradePlan(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, out := get(""); code != 200 || out["reading"] != true {
		t.Fatalf("first request = %d %v, want 200 reading", code, out)
	}
	// A new request while the read is in progress joins it, and says how
	// far it has come: at the files, none of the one movie read yet.
	code, out := get("")
	if code != 200 || out["reading"] != true {
		t.Fatalf("second request = %d %v, want 200 reading", code, out)
	}
	if pr, _ := out["progress"].(map[string]any); pr["step"] != "Reading the files" || pr["total"] != 1.0 || pr["unit"] != "movies" || pr["done"] != nil {
		t.Fatalf("progress = %v, want the files step with 0 of 1 movies", out["progress"])
	}
	release <- struct{}{}
	// The read ends between two polls: the next poll gets it.
	deadline := time.Now().Add(5 * time.Second)
	for {
		upgradePlanJobs.Lock()
		j := upgradePlanJobs.m[inst.ID]
		upgradePlanJobs.Unlock()
		select {
		case <-j.done:
		default:
			if time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			t.Fatal("the read did not end")
		}
		break
	}
	code, out = get("?poll=1")
	if code != 200 || out["reading"] == true || out["pool"] == nil {
		t.Fatalf("poll after the read = %d %v, want the plan", code, out)
	}
	if n := movieReads.Load(); n != 1 {
		t.Fatalf("the Arr was read %d times, want 1", n)
	}
	// A new request (Refresh) reads the library again.
	upgradePlanWait = 5 * time.Second
	go func() { release <- struct{}{} }()
	if code, out := get(""); code != 200 || out["pool"] == nil {
		t.Fatalf("refresh = %d %v, want the plan", code, out)
	}
	if n := movieReads.Load(); n != 2 {
		t.Fatalf("after refresh the Arr was read %d times, want 2", n)
	}
}
