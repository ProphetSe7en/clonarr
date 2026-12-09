package api

// upgrade.go: Upgrade Search settings and the plan (what the next run would
// search). Read only towards the Arr: nothing here searches or tags.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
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
	if len(set.Tags) > 100 || len(set.QualityProfiles) > 200 || len(set.SearchTag) > 100 || len(set.IgnoreTag) > 100 {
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
