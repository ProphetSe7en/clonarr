package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clonarr/internal/core"
)

// Searches started by hand wait in line while another instance searches,
// the summary shows each instance's place, last run and live run without
// asking an Arr, and a queued search that cannot start leaves the line with
// its reason.
func TestUpgradeQueueAndSummary(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.UpgradeRuns = core.NewUpgradeRunner()
	app.HTTPClient = &http.Client{Timeout: 2 * time.Second}
	s, lib := &Server{Core: app}, app.Library
	add := func(name, typ string) core.Instance {
		// Nothing listens here: a start that gets as far as the Arr fails at once.
		inst, err := app.Config.AddInstance(core.Instance{Name: name, Type: typ, URL: "http://127.0.0.1:1", APIKey: "the-key-" + name})
		if err != nil {
			t.Fatal(err)
		}
		return inst
	}
	busy, a, b, unset, son := add("Radarr 4K", "radarr"), add("Radarr", "radarr"), add("Radarr Anime", "radarr"), add("Radarr New", "radarr"), add("Sonarr", "sonarr")
	set := core.UpgradeSettings{Count: 3, Auto: true, EveryHours: 6, StartAt: "21:00"}.Normalize()
	for _, id := range []string{busy.ID, a.ID, b.ID, son.ID} {
		if err := lib.SetUpgradeSettings(id, set); err != nil {
			t.Fatal(err)
		}
	}

	release := make(chan struct{})
	done := make(chan struct{})
	if _, err := app.UpgradeRuns.StartRun(context.Background(), busy.ID, "radarr", blockingArr{release}, set,
		core.UpgradeRunDeps{Store: lib, Done: func() { close(done) }}); err != nil {
		t.Fatal(err)
	}

	queue := func(ids ...string) (out struct {
		Queued  []string           `json:"queued"`
		Skipped []upgradeQueueSkip `json:"skipped"`
		Started bool               `json:"started"`
	}) {
		body, _ := json.Marshal(map[string][]string{"ids": ids})
		rec := httptest.NewRecorder()
		s.handleUpgradeQueue(rec, httptest.NewRequest(http.MethodPost, "/api/upgrade/queue", strings.NewReader(string(body))))
		if rec.Code != http.StatusOK {
			t.Fatalf("queue: %d %s", rec.Code, rec.Body.String())
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	summary := func() map[string]upgradeSummary {
		rec := httptest.NewRecorder()
		s.handleUpgradeSummary(rec, httptest.NewRequest(http.MethodGet, "/api/upgrade/summary?type=radarr", nil))
		var list []upgradeSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("summary: %v %s", err, rec.Body.String())
		}
		out := map[string]upgradeSummary{}
		for _, e := range list {
			out[e.InstanceID] = e
		}
		return out
	}

	q := queue(a.ID, b.ID, unset.ID, busy.ID, "nope")
	if len(q.Queued) != 2 || q.Queued[0] != a.ID || q.Queued[1] != b.ID || q.Started {
		t.Fatalf("queued: %+v", q)
	}
	why := map[string]string{}
	for _, sk := range q.Skipped {
		why[sk.InstanceID] = sk.Why
	}
	if why[unset.ID] != "not set up" || why[busy.ID] != "searching now" || why["nope"] == "" {
		t.Errorf("skipped: %+v", q.Skipped)
	}

	sum := summary()
	if len(sum) != 4 {
		t.Fatalf("want the 4 Radarr instances, got %d", len(sum))
	}
	if _, ok := sum[son.ID]; ok {
		t.Error("Sonarr in the Radarr summary")
	}
	if sum[a.ID].Queued != 1 || sum[b.ID].Queued != 2 || sum[busy.ID].Queued != 0 {
		t.Errorf("places in line: %d %d %d", sum[a.ID].Queued, sum[b.ID].Queued, sum[busy.ID].Queued)
	}
	if sum[busy.ID].Running == nil || sum[a.ID].Running != nil {
		t.Errorf("running: %+v %+v", sum[busy.ID].Running, sum[a.ID].Running)
	}
	if e := sum[a.ID]; !e.Configured || e.Count != 3 || !e.Auto || e.EveryHours != 6 || e.StartAt != "21:00" || e.NextAuto == nil {
		t.Errorf("settings in the summary: %+v", e)
	}
	if e := sum[unset.ID]; e.Configured || e.NextAuto != nil {
		t.Errorf("not set up: %+v", e)
	}

	// Out of line again.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/instances/"+b.ID+"/upgrade/queue", nil)
	req.SetPathValue("id", b.ID)
	s.handleUpgradeUnqueue(rec, req)
	if !strings.Contains(rec.Body.String(), `"removed":true`) || summary()[b.ID].Queued != 0 {
		t.Errorf("unqueue: %s", rec.Body.String())
	}

	// While one searches, nothing in line starts.
	if s.upgradeKick() || summary()[a.ID].Queued != 1 {
		t.Error("a queued search started while another searched")
	}

	close(release)
	<-done
	if l := summary()[busy.ID].Last; l == nil || l.Finished.IsZero() || summary()[busy.ID].Running != nil {
		t.Errorf("the ended run should be the last one: %+v", l)
	}
	// Free: the first in line is tried. Nothing answers here, so it leaves
	// the line with the reason.
	if s.upgradeKick() {
		t.Error("started on an Arr that does not answer")
	}
	if e := summary()[a.ID]; e.Queued != 0 || !strings.Contains(e.QueueError, "does not answer") {
		t.Errorf("after a failed start: queued %d, error %q", e.Queued, e.QueueError)
	}
	// Put in line again, the old reason goes until it is tried.
	s.upgradeQ.add(a.ID)
	if e := summary()[a.ID]; e.QueueError != "" || e.Queued != 1 {
		t.Errorf("in line again: queued %d, error %q", e.Queued, e.QueueError)
	}
}

func TestUpgradeSummaryNeedsType(t *testing.T) {
	s := &Server{Core: setupTestApp(t)}
	rec := httptest.NewRecorder()
	s.handleUpgradeSummary(rec, httptest.NewRequest(http.MethodGet, "/api/upgrade/summary", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d", rec.Code)
	}
}
