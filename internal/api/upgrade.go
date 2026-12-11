package api

// upgrade.go: Upgrade Search settings and the plan (what the next run would
// search). Read only towards the Arr: nothing here searches or tags.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"clonarr/internal/core"
)

type upgradeProfile struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	UpgradeAllowed bool   `json:"upgradeAllowed"`
}

type upgradeSettingsResponse struct {
	Settings   core.UpgradeSettings `json:"settings"`
	Configured bool                 `json:"configured"`
	// Tags and Profiles are what the Arr has, for the pickers. Empty with
	// ArrError set when the Arr could not be read.
	Tags     []string         `json:"tags"`
	Profiles []upgradeProfile `json:"profiles"`
	ArrError string           `json:"arrError,omitempty"`
	Limits   map[string]int   `json:"limits"`
}

func (s *Server) handleUpgradeSettingsGet(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		log.Printf("upgrade: read settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not read the settings")
		return
	}
	out := upgradeSettingsResponse{
		Settings: set, Configured: configured, Tags: []string{}, Profiles: []upgradeProfile{},
		Limits: map[string]int{"maxCount": core.UpgradeMaxCount, "minDelay": core.UpgradeMinDelay},
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	tags, err := client.ListTags()
	if err == nil {
		for _, t := range tags {
			out.Tags = append(out.Tags, t.Label)
		}
		sort.Strings(out.Tags)
		var profiles []upgradeProfile
		ps, perr := client.ListProfiles()
		err = perr
		for _, p := range ps {
			profiles = append(profiles, upgradeProfile{ID: p.ID, Name: p.Name, UpgradeAllowed: p.UpgradeAllowed})
		}
		sort.Slice(profiles, func(i, j int) bool { return profiles[i].Name < profiles[j].Name })
		if profiles != nil {
			out.Profiles = profiles
		}
	}
	if err != nil {
		out.ArrError = err.Error()
	}
	writeJSON(w, out)
}

func (s *Server) handleUpgradeSettingsPut(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var set core.UpgradeSettings
	if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if len(set.Tags) > 100 || len(set.ExcludeTags) > 100 || len(set.QualityProfiles) > 200 || len(set.SearchTag) > 100 || len(set.IgnoreTag) > 100 {
		writeError(w, http.StatusBadRequest, "Too many tags or profiles, or a tag name too long")
		return
	}
	set = set.Normalize()
	if err := set.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Core.Library.SetUpgradeSettings(inst.ID, set); err != nil {
		log.Printf("upgrade: save settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not save the settings")
		return
	}
	// The instance may have been deleted while saving.
	if _, ok := s.Core.Config.GetInstance(inst.ID); !ok {
		_ = s.Core.Library.RemoveInstance(inst.ID)
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	writeJSON(w, set)
}

func (s *Server) handleUpgradePlan(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		log.Printf("upgrade: read settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not read the settings")
		return
	}
	if !configured {
		writeError(w, http.StatusConflict, "Set how many to search each run first")
		return
	}
	if err := set.Validate(); err != nil {
		writeError(w, http.StatusConflict, "The saved settings are not valid: "+err.Error())
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	plan, err := core.BuildUpgradePlan(client, inst.Type, set, time.Now().UTC())
	if err != nil {
		var se *core.UpgradeSettingsError
		if errors.As(err, &se) {
			writeError(w, http.StatusConflict, "Check the settings: "+se.Error())
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, plan)
}

// --- Runs: these search through the Arr and tag what was searched ---

func (s *Server) handleUpgradeRunStart(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the settings")
		return
	}
	if !configured {
		writeError(w, http.StatusConflict, "Set how many to search each run first")
		return
	}
	if err := set.Validate(); err != nil {
		writeError(w, http.StatusConflict, "The saved settings are not valid: "+err.Error())
		return
	}
	// A run going already: refuse before touching its library folder.
	if run := s.Core.UpgradeRuns.GetRun(inst.ID); run != nil && run.Running {
		writeError(w, http.StatusConflict, core.ErrUpgradeBusy.Error())
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	// Searching changes the library: only on an instance that answers now.
	if _, err := client.TestConnection(); err != nil {
		writeError(w, http.StatusBadGateway, "The instance does not answer: "+err.Error())
		return
	}
	lib := s.Core.Library
	// Not while a grab follow-up works on the folder.
	unlock, free := s.Core.UpgradeRuns.TryExclusive(inst.ID)
	if !free {
		writeError(w, http.StatusConflict, "Upgrade search is checking earlier grabs on this instance; try again in a moment")
		return
	}
	_, err = lib.CheckIdentity(inst.ID, core.LibraryIdentity{AppType: inst.Type, URL: inst.URL})
	unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the library log: "+err.Error())
		return
	}
	id := inst.ID
	record := s.upgradeRecord(id)
	ctx, cancel := context.WithCancel(context.Background())
	if ch := s.Core.ShutdownCh; ch != nil {
		go func() {
			select {
			case <-ch:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	name := inst.Name
	run, err := s.Core.UpgradeRuns.StartRun(ctx, inst.ID, inst.Type, client, set, core.UpgradeRunDeps{
		Store:  lib,
		Record: record,
		Alive:  s.upgradeAlive(id),
		Done: func() {
			cancel()
			if run := s.Core.UpgradeRuns.GetRun(id); run != nil {
				log.Printf("upgrade: run %s on %s ended: %d searched, %d grabbed, %d failed%s",
					run.ID, name, len(run.Searched), len(run.Grabs), len(run.Failed), upgradeEndNote(run))
			}
		},
	})
	if err != nil {
		cancel()
		if errors.Is(err, core.ErrUpgradeBusy) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The instance may have been deleted while the run was starting.
	if _, ok := s.Core.Config.GetInstance(inst.ID); !ok {
		s.Core.UpgradeRuns.Forget(inst.ID)
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	log.Printf("upgrade: run %s started on %s (%d per run)", run.ID, inst.Name, set.Count)
	writeJSON(w, run)
}

func upgradeEndNote(run *core.UpgradeRun) string {
	switch {
	case run.Stopped != "":
		return "; stopped: " + run.Stopped
	case run.Skipped != "":
		return "; skipped: " + run.Skipped
	case run.Cancelled:
		return "; stopped by the user"
	}
	return ""
}

func (s *Server) handleUpgradeRunGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	run := s.Core.UpgradeRuns.GetRun(id)
	if run == nil {
		writeJSON(w, map[string]any{"instanceId": id, "running": false, "never": true})
		return
	}
	writeJSON(w, run)
}

// handleUpgradeRunning lists the upgrade search runs in progress on any
// instance, for the sidebar. Read from memory only; it never asks an Arr.
// upgradeRecord writes a run's events to the instance's library log, while
// the instance exists.
func (s *Server) upgradeRecord(id string) func([]core.LibraryEvent) {
	return func(events []core.LibraryEvent) {
		if _, ok := s.Core.Config.GetInstance(id); !ok {
			return
		}
		if _, err := s.Core.Library.AppendEvents(id, events, time.Time{}); err != nil {
			log.Printf("upgrade: could not write %d event(s) to the library log: %v", len(events), err)
		}
	}
}

func (s *Server) upgradeAlive(id string) func() bool {
	return func() bool {
		_, ok := s.Core.Config.GetInstance(id)
		return ok
	}
}

// upgradeFollowErrs keeps the last follow-up error per instance id.
var upgradeFollowErrs sync.Map

// RunUpgradeFollow checks, on every instance with grabs waiting from an
// upgrade search, whether they imported. Read only towards the Arr; called
// every core.UpgradeFollowEvery.
func (s *Server) RunUpgradeFollow() {
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != "radarr" && inst.Type != "sonarr" {
			continue
		}
		st, err := s.Core.Library.UpgradeStateFor(inst.ID)
		if err != nil || len(st.Pending) == 0 {
			continue
		}
		client := core.NewArrClientFor(inst, s.Core.HTTPClient)
		err = s.Core.UpgradeRuns.FollowGrabs(inst.ID, core.LibraryIdentity{AppType: inst.Type, URL: inst.URL}, client, core.UpgradeRunDeps{
			Store: s.Core.Library, Record: s.upgradeRecord(inst.ID), Alive: s.upgradeAlive(inst.ID),
		})
		// One line per new problem, not one every 10 minutes while an
		// instance stays down.
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if prev, _ := upgradeFollowErrs.Load(inst.ID); prev != msg {
			upgradeFollowErrs.Store(inst.ID, msg)
			if msg != "" {
				log.Printf("upgrade: could not check the waiting grabs on %s: %v", inst.Name, err)
			} else if prev != nil && prev != "" {
				log.Printf("upgrade: waiting grabs on %s checked again", inst.Name)
			}
		}
	}
}

func (s *Server) handleUpgradeRunning(w http.ResponseWriter, r *http.Request) {
	out := []core.UpgradeRunning{}
	for _, run := range s.Core.UpgradeRuns.Running() {
		if _, ok := s.Core.Config.GetInstance(run.InstanceID); ok {
			out = append(out, run)
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleUpgradeRunStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	writeJSON(w, map[string]bool{"stopping": s.Core.UpgradeRuns.StopRun(id)})
}

// handleUpgradeState returns what is left from earlier runs: a search still
// going, grabs being followed. Read only.
func (s *Server) handleUpgradeState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	st, err := s.Core.Library.UpgradeStateFor(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the upgrade search state")
		return
	}
	if st.Pending == nil {
		st.Pending = []core.UpgradeGrab{}
	}
	writeJSON(w, st)
}

// handleUpgradeHistory returns the Upgrade Search entries of the library
// log, newest first: what was searched, grabbed and imported.
func (s *Server) handleUpgradeHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	events, err := s.Core.Library.ListEvents(id, time.Time{}, core.LibraryEventSearch, core.LibraryEventGrab, core.LibraryEventUpgrade, core.LibraryEventGrabFailed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the library log")
		return
	}
	// Only clonarr's own runs: grabs and upgrades the Arr did on its own
	// are in the log too, from its history.
	out := make([]core.LibraryEvent, 0, len(events))
	for i := len(events) - 1; i >= 0 && len(out) < upgradeHistoryMax; i-- {
		if e := events[i]; e.Source == core.LibrarySourceClonarr && strings.HasPrefix(e.RunID, "upgrade-") {
			out = append(out, e)
		}
	}
	writeJSON(w, out)
}

const upgradeHistoryMax = 500
