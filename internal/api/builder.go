package api

import (
	"clonarr/internal/core"
	"net/http"
	"strings"
)

// handleBuilderStart returns the profile the Profile Builder opens: a new
// profile made from a starting point, or a copy of a stored profile to edit.
// Nothing is saved; the builder saves through /api/custom-profiles.
//
//	GET /api/builder/{app}/start?from=blank | trash:<id> | imported:<id> | rule:<id>
func (s *Server) handleBuilderStart(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if app != "radarr" && app != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}
	from := r.URL.Query().Get("from")
	ad := s.Core.Trash.GetAppData(app)
	kind, id, _ := strings.Cut(from, ":")
	switch kind {
	case "", "blank":
		writeJSON(w, core.BuilderStartBlank(app))
	case "trash":
		p, err := core.BuilderStartFromTrash(ad, app, id)
		if err != nil {
			writeError(w, 404, err.Error())
			return
		}
		writeJSON(w, p)
	case "imported":
		stored, ok := s.Core.Profiles.Get(id)
		if !ok || stored.AppType != app {
			writeError(w, 404, "Profile not found")
			return
		}
		writeJSON(w, core.BuilderStartFromProfile(ad, stored))
	case "rule":
		p, status, msg := s.builderStartFromRule(app, id, ad)
		if status != 0 {
			writeError(w, status, msg)
			return
		}
		writeJSON(w, p)
	default:
		writeError(w, 400, "from must be blank, trash:<id>, imported:<id> or rule:<id>")
	}
}

// builderStartFromRule makes a builder profile from a sync rule's result:
// the same formats and scores the Scoring Sandbox shows for the rule, with
// the guide roles of the profile it is built on. It is named after the
// rule's profile in Radarr or Sonarr when that is known.
func (s *Server) builderStartFromRule(app, id string, ad *core.AppData) (core.ImportedProfile, int, string) {
	cfg := s.Core.Config.Get()
	var rule *core.AutoSyncRule
	for i := range cfg.AutoSync.Rules {
		if cfg.AutoSync.Rules[i].ID == id {
			rule = &cfg.AutoSync.Rules[i]
			break
		}
	}
	if rule == nil {
		return core.ImportedProfile{}, 404, "Sync rule not found"
	}
	if inst, ok := s.Core.Config.GetInstance(rule.InstanceID); !ok || inst.Type != app {
		return core.ImportedProfile{}, 400, "This sync rule is not for " + app
	}

	var base core.ProfileBase
	var roles *core.BuilderData
	scoreSet, baseTrashID := "", ""
	if rule.ImportedProfileID != "" {
		stored, ok := s.Core.Profiles.Get(rule.ImportedProfileID)
		if !ok {
			return core.ImportedProfile{}, 404, "The profile this sync rule uses is gone"
		}
		base = core.ProfileBaseFromImported(&stored)
		start := core.BuilderStartFromProfile(ad, stored)
		roles = start.Builder
		scoreSet, baseTrashID = stored.ScoreSet, stored.TrashProfileID
	} else {
		start, err := core.BuilderStartFromTrash(ad, app, rule.TrashProfileID)
		if err != nil {
			return core.ImportedProfile{}, 404, "The TRaSH profile this sync rule is built on is not in the guide data. Pull TRaSH-Guides data and try again."
		}
		for _, tp := range ad.Profiles {
			if tp.TrashID == rule.TrashProfileID {
				base = core.ProfileBaseFromTrash(tp)
				break
			}
		}
		roles = start.Builder
		scoreSet, baseTrashID = start.ScoreSet, rule.TrashProfileID
	}

	customByID := make(map[string]core.CustomCF)
	for _, cf := range s.Core.CustomCFs.List(app) {
		customByID[cf.ID] = cf
	}
	formats := s.profileScoredFormats(app, "rule:"+rule.ID, false)
	if len(formats) == 0 {
		return core.ImportedProfile{}, 422, "Could not work out the formats this sync rule syncs."
	}
	ep := core.BuildExportProfile(base, rule, nil, formats, formatNamer(ad, customByID))
	if name := s.ruleArrProfileName(rule); name != "" {
		ep.Name = name
	}
	return core.BuilderStartFromResult(ep, app, scoreSet, baseTrashID, "rule:"+rule.ID, roles), 0, ""
}
