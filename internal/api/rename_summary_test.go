package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"clonarr/internal/core"
)

// The Rename page's summary shows each instance of the app with its
// schedule, the naming change waiting for a check and the last automatic
// run, from clonarr's own files only.
func TestRenameSummary(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.RenameScans = core.NewRenameScanner()
	s, lib := &Server{Core: app}, app.Library
	add := func(name, typ string) core.Instance {
		inst, err := app.Config.AddInstance(core.Instance{Name: name, Type: typ, URL: "http://127.0.0.1:1", APIKey: "the-key-" + name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := lib.ConfirmIdentity(inst.ID, core.LibraryIdentity{AppType: typ, URL: inst.URL, Key: inst.APIKey}); err != nil {
			t.Fatal(err)
		}
		return inst
	}
	a, b, _ := add("Radarr", "radarr"), add("Radarr 4K", "radarr"), add("Sonarr", "sonarr")
	next := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	if err := lib.SetRenameAuto(a.ID, core.RenameAuto{Every: core.RenameEveryDaily, At: "04:00", Max: 50, Next: &next}); err != nil {
		t.Fatal(err)
	}
	if err := lib.AddRenameOffer(a.ID, []string{"Standard Movie Format"}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	res := core.RenameAutoResult{Found: 4, Look: 1, Later: 1, Run: &core.RenameRun{Items: []core.RenameRunItem{
		{Status: core.RenameRenamed}, {Status: core.RenameRenamed}, {Status: core.RenameFailed}, {Status: core.RenameSkipped}}}}
	if err := lib.SetRenameLast(a.ID, core.RenameLastOf(res, time.Now())); err != nil {
		t.Fatal(err)
	}

	get := func(q string) (int, []renameSummary) {
		rec := httptest.NewRecorder()
		s.handleRenameSummary(rec, httptest.NewRequest(http.MethodGet, "/api/rename/summary"+q, nil))
		var out []renameSummary
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, _ := get(""); code != http.StatusBadRequest {
		t.Fatalf("no type: %d, want 400", code)
	}
	code, out := get("?type=radarr")
	if code != http.StatusOK || len(out) != 2 {
		t.Fatalf("radarr: %d %+v", code, out)
	}
	byID := map[string]renameSummary{}
	for _, e := range out {
		byID[e.InstanceID] = e
	}
	ea, eb := byID[a.ID], byID[b.ID]
	if ea.Every != core.RenameEveryDaily || ea.At != "04:00" || ea.Next == nil || !ea.Next.Equal(next) {
		t.Errorf("schedule: %+v", ea)
	}
	if ea.Offer == nil || len(ea.Offer.Formats) != 1 {
		t.Errorf("offer: %+v", ea.Offer)
	}
	if l := ea.Last; l == nil || l.Renamed != 2 || l.Failed != 1 || l.Found != 4 || l.Look != 1 || l.Later != 1 {
		t.Errorf("last: %+v", ea.Last)
	}
	if eb.Every != "" || eb.Offer != nil || eb.Last != nil || eb.Check != nil || eb.Run != nil || eb.Error != "" {
		t.Errorf("bare instance: %+v", eb)
	}
	if _, out := get("?type=sonarr"); len(out) != 1 || out[0].Name != "Sonarr" {
		t.Errorf("sonarr: %+v", out)
	}
	// An item counts once: a held folder with a safe file is to look at.
	held, safe := core.RenameItem{ID: 1, Title: "Held", Folder: &core.RenameFolder{Blockers: []string{"another year"}},
		Files: []core.RenameFile{{FileID: 1, Old: "a", New: "b"}}}, core.RenameItem{ID: 2, Title: "Safe", Files: []core.RenameFile{{FileID: 2, Old: "c", New: "d"}}}
	if renameItemHeld(safe) || !renameItemHeld(held) {
		t.Errorf("held: %v %v", renameItemHeld(held), renameItemHeld(safe))
	}
}

// A row counts series or movies, with the files and folders in them.
func TestRenameCountOf(t *testing.T) {
	picks := []core.RenamePick{
		{ID: 1, Files: []core.RenamePickFile{{ID: 1}, {ID: 2}}},
		{ID: 2, FolderTo: "New (2020)", Files: []core.RenamePickFile{{ID: 3}}},
		{ID: 3, FolderTo: "Other (2021)"},
	}
	if got := renameCountOf(picks, 2); got != (renameCount{Rename: 3, Files: 3, Folders: 2, Look: 2}) {
		t.Fatalf("got %+v", got)
	}
	if got := renameCountOf(nil, 0); got != (renameCount{}) {
		t.Fatalf("empty: got %+v", got)
	}
}
