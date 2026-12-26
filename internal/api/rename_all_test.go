package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"clonarr/internal/core"
)

// Check all and Rename all go through the instances of one app one at a
// time, note the ones left out and why, run one job per app at a time, and
// stop when asked.
func TestRenameAllJob(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.RenameScans = core.NewRenameScanner()
	s := &Server{Core: app}
	var ids []string
	for _, n := range []string{"A", "B", "C"} {
		inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr " + n, Type: "radarr", URL: "http://127.0.0.1:1", APIKey: "key-" + n})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, inst.ID)
	}
	if _, err := app.Config.AddInstance(core.Instance{Name: "Sonarr", Type: "sonarr", URL: "http://127.0.0.1:2", APIKey: "key-s"}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var order []string
	gate := make(chan struct{})
	renameAll.mu.Lock()
	renameAll.step = func(ctx context.Context, kind, app string, tg renameAllTarget) string {
		inst := tg.inst
		mu.Lock()
		order = append(order, kind+":"+inst.Name)
		mu.Unlock()
		if inst.Name == "Radarr B" {
			return "not reachable"
		}
		if inst.Name == "Radarr C" {
			select {
			case <-gate:
			case <-ctx.Done():
			}
		}
		return ""
	}
	renameAll.mu.Unlock()
	t.Cleanup(func() {
		renameAll.mu.Lock()
		defer renameAll.mu.Unlock()
		renameAll.step = nil
		renameAll.jobs = map[string]*renameAllJob{}
		renameAll.cancels = map[string]context.CancelFunc{}
		renameAll.runs = map[string][2]string{}
	})

	post := func(path, body string) (int, renameAllJob) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		switch path {
		case "/api/rename/all/check":
			s.handleRenameAllStart("check")(rec, req)
		case "/api/rename/all/rename":
			s.handleRenameAllStart("rename")(rec, req)
		case "/api/rename/all/stop":
			s.handleRenameAllStop(rec, req)
		}
		var job renameAllJob
		_ = json.Unmarshal(rec.Body.Bytes(), &job)
		return rec.Code, job
	}
	wait := func(cond func(*renameAllJob) bool) *renameAllJob {
		t.Helper()
		for i := 0; i < 200; i++ {
			if j := renameAll.get("radarr"); j != nil && cond(j) {
				return j
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out: %+v", renameAll.get("radarr"))
		return nil
	}

	if code, _ := post("/api/rename/all/check", `{"type":"lidarr"}`); code != http.StatusBadRequest {
		t.Fatalf("bad type: %d", code)
	}
	code, job := post("/api/rename/all/check", `{"type":"radarr"}`)
	if code != http.StatusOK || job.Kind != "check" || !job.Running || len(job.IDs) != 3 {
		t.Fatalf("check all: %d %+v", code, job)
	}
	// C waits on the gate: a second job of the app is refused meanwhile.
	wait(func(j *renameAllJob) bool { return j.Current == ids[2] })
	if code, _ := post("/api/rename/all/rename", `{"type":"radarr","ids":["`+ids[0]+`"],"checks":{"`+ids[0]+`":"2026-12-19T10:00:00Z"}}`); code != http.StatusConflict {
		t.Fatalf("second job: %d, want 409", code)
	}
	close(gate)
	done := wait(func(j *renameAllJob) bool { return !j.Running })
	if len(done.Done) != 2 || done.Done[0] != ids[0] || done.Done[1] != ids[2] || len(done.Skipped) != 1 ||
		done.Skipped[0].InstanceID != ids[1] || done.Skipped[0].Why != "not reachable" || done.Stopped || done.Finished == nil {
		t.Fatalf("after check all: %+v", done)
	}
	if strings.Join(order, ",") != "check:Radarr A,check:Radarr B,check:Radarr C" {
		t.Fatalf("order: %v", order)
	}

	// Rename all takes only the ids asked for, of this app.
	if code, _ := post("/api/rename/all/rename", `{"type":"radarr","ids":["nope"],"checks":{"nope":"2026-12-19T10:00:00Z"}}`); code != http.StatusBadRequest {
		t.Fatalf("unknown id: %d", code)
	}
	order = nil
	gate = make(chan struct{})
	// Which check each rename is from is needed.
	if code, _ := post("/api/rename/all/rename", `{"type":"radarr","ids":["`+ids[0]+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("no check given: %d", code)
	}
	code, job = post("/api/rename/all/rename", `{"type":"radarr","ids":["`+ids[2]+`","`+ids[0]+`"],"checks":{"`+ids[0]+`":"2026-12-19T10:00:00Z","`+ids[2]+`":"2026-12-19T10:01:00Z"}}`)
	if code != http.StatusOK || job.Kind != "rename" || len(job.IDs) != 2 {
		t.Fatalf("rename all: %d %+v", code, job)
	}
	// Stop while C waits: the job ends stopped, C is not counted done.
	wait(func(j *renameAllJob) bool { return j.Current == ids[2] })
	if code, _ := post("/api/rename/all/stop", `{"type":"radarr"}`); code != http.StatusOK {
		t.Fatalf("stop: %d", code)
	}
	stopped := wait(func(j *renameAllJob) bool { return !j.Running })
	if !stopped.Stopped || len(stopped.Done) != 1 || stopped.Done[0] != ids[0] {
		t.Fatalf("after stop: %+v (order %v)", stopped, order)
	}
	if code, _ := post("/api/rename/all/stop", `{"type":"radarr"}`); code != http.StatusConflict {
		t.Fatalf("stop with nothing going: %d", code)
	}
	// The other app has no job.
	rec := httptest.NewRecorder()
	s.handleRenameAllGet(rec, httptest.NewRequest(http.MethodGet, "/api/rename/all?type=sonarr", nil))
	if strings.TrimSpace(rec.Body.String()) != "null" {
		t.Fatalf("sonarr job: %s", rec.Body.String())
	}
}

// Rename all renames the safe parts, as an automatic run picks them: a held
// folder keeps its name while the safe file in it is renamed; an item held
// as a whole is left out.
func TestRenameAllPicks(t *testing.T) {
	scan := &core.RenameScan{Items: []core.RenameItem{
		{ID: 1, Title: "Held folder", Folder: &core.RenameFolder{Current: "x", Expected: "y", Blockers: []string{"another year"}},
			Files: []core.RenameFile{{FileID: 1, Old: "a", New: "b"}}},
		{ID: 2, Title: "Safe", Files: []core.RenameFile{{FileID: 2, Old: "c", New: "d"}}},
		{ID: 3, Title: "Held", Holds: []string{"quality would change"}, Files: []core.RenameFile{{FileID: 3, Old: "e", New: "f"}}},
		{ID: 4, Title: "Failed", Error: "not found"},
	}}
	picks := renameAllPicks(scan, core.RenameWhatAll)
	if len(picks) != 2 || picks[0].ID != 1 || picks[0].FolderFrom != "" || len(picks[0].Files) != 1 || picks[1].ID != 2 {
		t.Fatalf("picks: %+v", picks)
	}
}

// More safe items than one run takes go in further runs.
func TestRenameAllParts(t *testing.T) {
	picks := make([]core.RenamePick, 2*core.RenameRunMaxItems+50)
	parts := renameAllParts(picks)
	if len(parts) != 3 || len(parts[0]) != core.RenameRunMaxItems || len(parts[1]) != core.RenameRunMaxItems || len(parts[2]) != 50 {
		t.Fatalf("parts: %d", len(parts))
	}
	if len(renameAllParts(picks[:core.RenameRunMaxItems])) != 1 || renameAllParts(nil) != nil {
		t.Fatal("edges")
	}
}
