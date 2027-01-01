package api

import (
	"clonarr/internal/core"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The export carries the name the rule's profile has in Sonarr or Radarr,
// taken from its last sync, so the receiver gets the maker's name and not
// only the base profile's.
func TestHandleExportRule_CarriesArrProfileName(t *testing.T) {
	inst := core.Instance{ID: "i1", Name: "Sonarr", Type: "sonarr"}
	rules := []core.AutoSyncRule{
		{ID: "r1", InstanceID: "i1", ProfileSource: "trash", TrashProfileID: "tp", ArrProfileID: 7},
		{ID: "r2", InstanceID: "i1", ProfileSource: "trash", TrashProfileID: "tp", ArrProfileID: 0},
	}
	history := []core.SyncHistoryEntry{
		{InstanceID: "i1", ProfileTrashID: "tp", ArrProfileID: 7, ArrProfileName: "SQP-TV (WEB-1080p)"},
	}
	app := setupTestAppWithRules(t, []core.Instance{inst}, rules, history)
	dir := t.TempDir()
	app.Trash = core.NewTrashStore(dir)
	app.CustomCFs = core.NewCustomCFStore(dir)
	app.Profiles = core.NewProfileStore(t.TempDir())
	server := &Server{Core: app}

	export := func(id string) core.SyncRuleExport {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/auto-sync/rules/"+id+"/export", nil)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		server.handleExportRule(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		var exp core.SyncRuleExport
		if err := json.Unmarshal(w.Body.Bytes(), &exp); err != nil {
			t.Fatal(err)
		}
		return exp
	}

	if got := export("r1").ProfileName; got != "SQP-TV (WEB-1080p)" {
		t.Errorf("synced rule: profileName = %q", got)
	}
	if got := export("r2").ProfileName; got != "" {
		t.Errorf("never-synced rule: profileName = %q, want empty", got)
	}
}
