package api

import (
	"net/http"
	"strings"

	"clonarr/internal/core"
)

// handleScoringShare turns the Scoring Sandbox's Score Editor changes into a
// sync-rule export, the same file Export sync rule gives, so it can be
// imported as a profile on the Profiles page or loaded back into the sandbox.
// Only profiles built on a TRaSH profile can travel this way; for any other
// the answer is 422 with notTrash set, and the sandbox shares its own format.
//
//	POST /api/scoring/share
func (s *Server) handleScoringShare(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[struct {
		AppType    string            `json:"appType"`
		ProfileKey string            `json:"profileKey"`
		Edits      core.SandboxEdits `json:"edits"`
	}](w, r, 1<<20)
	if !ok {
		return
	}
	if body.AppType != "radarr" && body.AppType != "sonarr" {
		writeError(w, 400, "appType must be radarr or sonarr")
		return
	}
	notTrash := func() {
		writeJSONStatus(w, 422, map[string]any{
			"error":    "This profile is not built on a TRaSH profile, so it can only be shared for the Scoring Sandbox.",
			"notTrash": true,
		})
	}

	cfg := s.Core.Config.Get()
	var rule core.AutoSyncRule
	switch {
	case strings.HasPrefix(body.ProfileKey, "trash:"):
		rule = core.AutoSyncRule{ProfileSource: "trash", TrashProfileID: strings.TrimPrefix(body.ProfileKey, "trash:")}
	case strings.HasPrefix(body.ProfileKey, "rule:"):
		id := strings.TrimPrefix(body.ProfileKey, "rule:")
		found := false
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].ID == id {
				rule, found = cfg.AutoSync.Rules[i], true
				break
			}
		}
		if !found {
			writeError(w, 404, "Sync rule not found")
			return
		}
		if inst, ok := s.Core.Config.GetInstance(rule.InstanceID); !ok || inst.Type != body.AppType {
			writeError(w, 400, "This sync rule is not for "+body.AppType)
			return
		}
		if rule.TrashProfileID == "" {
			notTrash()
			return
		}
	default:
		notTrash()
		return
	}

	profileName := ""
	if ad := s.Core.Trash.GetAppData(body.AppType); ad != nil {
		for _, p := range ad.Profiles {
			if p.TrashID == rule.TrashProfileID {
				profileName = p.Name
				break
			}
		}
	}
	if profileName == "" {
		writeError(w, 404, "The TRaSH profile is not in the guide data. Pull TRaSH-Guides data and try again.")
		return
	}

	edited := core.ApplySandboxEdits(rule, body.Edits)
	customByID := make(map[string]core.CustomCF)
	for _, cf := range s.Core.CustomCFs.List(body.AppType) {
		customByID[cf.ID] = cf
	}
	writeJSON(w, core.BuildSyncRuleExport(&edited, body.AppType, profileName, s.Core.Version, customByID, cfg.QualitySizeSets))
}
