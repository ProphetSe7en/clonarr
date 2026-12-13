package api

import (
	"clonarr/internal/core"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Editing an instance's address must never carry automatic runs over to
// another Arr, and must not lose anything when it is the same Arr.
func TestEditingAnInstanceAddress(t *testing.T) {
	cases := []struct {
		name      string
		url, key  string
		noMeta    bool // saved before the folder said whose it is
		keepsAuto bool
	}{
		{name: "same Arr, new address", url: "http://radarr:7878", key: "", keepsAuto: true},
		{name: "another Arr", url: "http://radarr-prod:7878", key: "other-key"},
		{name: "another Arr, no identity stored", url: "http://radarr-prod:7878", key: "other-key", noMeta: true},
		{name: "same address, new key", url: "http://10.0.0.5:7878", key: "new-key", keepsAuto: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := setupTestApp(t)
			dir := t.TempDir()
			app.Library = core.NewLibraryStore(dir)
			app.RenameScans = core.NewRenameScanner()
			app.UpgradeRuns = core.NewUpgradeRunner()
			server := &Server{Core: app}
			inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: "http://10.0.0.5:7878", APIKey: "the-key"})
			if err != nil {
				t.Fatal(err)
			}
			lib := app.Library
			if !tc.noMeta {
				if _, err := server.checkIdentity(inst, true); err != nil {
					t.Fatal(err)
				}
			}
			past := time.Now().Add(-time.Minute).UTC()
			if err := lib.SetRenameAuto(inst.ID, core.RenameAuto{Every: "daily", At: "04:00", Max: 50, Day: 1, Next: &past}); err != nil {
				t.Fatal(err)
			}
			if err := lib.SetUpgradeSettings(inst.ID, core.UpgradeSettings{Count: 5, Auto: true, EveryHours: 6, QualityProfiles: []int{4}}.Normalize()); err != nil {
				t.Fatal(err)
			}
			if _, err := lib.AppendEvents(inst.ID, []core.LibraryEvent{{Time: time.Now(), Kind: core.LibraryEventRename, From: "old", To: "new"}}, time.Time{}); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest(http.MethodPut, "/api/instances/"+inst.ID, instanceJSON(t, map[string]string{
				"name": "Radarr", "type": "radarr", "url": tc.url, "apiKey": tc.key,
			}))
			req.SetPathValue("id", inst.ID)
			w := httptest.NewRecorder()
			server.handleUpdateInstance(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body)
			}

			cur, _ := app.Config.GetInstance(inst.ID)
			// The next run must not start over again.
			if reset, err := server.checkIdentity(cur, false); err != nil || reset {
				t.Errorf("checkIdentity after the edit: reset=%v, %v", reset, err)
			}
			_, due := server.renameDue(cur)
			set, _, _ := lib.UpgradeSettingsFor(inst.ID)
			events, _ := lib.ListEvents(inst.ID, time.Time{})
			aside, _ := filepath.Glob(filepath.Join(dir, "library", inst.ID, "events-old-*.json"))
			if due != tc.keepsAuto || set.Auto != tc.keepsAuto {
				t.Errorf("automatic rename due=%v, Upgrade Search auto=%v, want both %v", due, set.Auto, tc.keepsAuto)
			}
			if tc.keepsAuto {
				if len(events) != 1 || len(aside) != 0 || len(set.QualityProfiles) != 1 {
					t.Errorf("data of the same Arr lost: %d events, %d set aside, profiles %v", len(events), len(aside), set.QualityProfiles)
				}
				return
			}
			if len(events) != 0 || len(set.QualityProfiles) != 0 || set.Count != 5 {
				t.Errorf("data of the old Arr kept: %d events, profiles %v, count %d", len(events), set.QualityProfiles, set.Count)
			}
			if len(aside) != 1 {
				t.Fatalf("the old event log must be set aside, found %v", aside)
			}
			if b, _ := os.ReadFile(aside[0]); len(b) == 0 {
				t.Error("the log set aside is empty")
			}
		})
	}
}

// A run started with the instance as it was must stop when the instance
// points somewhere else by now.
func TestCheckIdentityWithAnOldCopy(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	server := &Server{Core: app}
	old, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: "http://a:7878", APIKey: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.checkIdentity(old, true); err != nil {
		t.Fatal(err)
	}
	moved := old
	moved.URL, moved.APIKey = "http://b:7878", "b"
	if _, err := app.Config.UpdateInstance(old.ID, moved); err != nil {
		t.Fatal(err)
	}
	if stop, err := server.checkIdentity(old, true); err != nil || !stop {
		t.Errorf("old copy: stop=%v, %v; want true", stop, err)
	}
	if server.stillArr(old) || !server.stillArr(moved) {
		t.Error("stillArr does not follow the edit")
	}
}

// Changing the address and the key one save at a time is still another Arr,
// whichever comes first. The key on its own, once it answered, is not.
func TestEditingAddressAndKeyInTwoSaves(t *testing.T) {
	type step struct{ url, key string }
	a, b := "http://a:7878", "http://b:7878"
	for _, tc := range []struct {
		name     string
		steps    []step
		answered bool // the Arr answered after the first step
		keeps    bool
	}{
		{"address then key", []step{{b, "ka"}, {b, "kb"}}, false, false},
		{"key then address", []step{{a, "kb"}, {b, "kb"}}, false, false},
		{"new key that works, then moved", []step{{a, "kb"}, {b, "kb"}}, true, true},
		{"address tried and put back", []step{{b, "ka"}, {a, "ka"}}, false, true},
	} {
		for _, meta := range []bool{true, false} {
			app := setupTestApp(t)
			app.Library = core.NewLibraryStore(t.TempDir())
			server := &Server{Core: app}
			inst, err := app.Config.AddInstance(core.Instance{Name: "R", Type: "radarr", URL: a, APIKey: "ka"})
			if err != nil {
				t.Fatal(err)
			}
			if meta {
				if _, err := server.checkIdentity(inst, true); err != nil {
					t.Fatal(err)
				}
			}
			if err := app.Library.SetUpgradeSettings(inst.ID, core.UpgradeSettings{Count: 5, Auto: true, EveryHours: 6}.Normalize()); err != nil {
				t.Fatal(err)
			}
			for i, st := range tc.steps {
				old, _ := app.Config.GetInstance(inst.ID)
				edited := old
				edited.URL, edited.APIKey = st.url, st.key
				if _, err := app.Config.UpdateInstance(inst.ID, edited); err != nil {
					t.Fatal(err)
				}
				server.instanceMoved(old, edited)
				if i == 0 && tc.answered {
					if _, err := server.checkIdentity(edited, true); err != nil {
						t.Fatal(err)
					}
				}
			}
			if set, _, _ := app.Library.UpgradeSettingsFor(inst.ID); set.Auto != tc.keeps {
				t.Errorf("%s (identity stored: %v): automatic runs on = %v, want %v", tc.name, meta, set.Auto, tc.keeps)
			}
		}
	}
}
