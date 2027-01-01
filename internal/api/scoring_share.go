package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"clonarr/internal/core"
)

// handleScoringShare turns the Scoring Sandbox's Score Editor changes into a
// sync-rule export, the same file Export sync rule gives, so it can be
// imported as a profile on the Profiles page or loaded back into the sandbox.
// When the browser sends the formats it scores with (final), the file also
// carries the whole profile, so it can be imported where its TRaSH base is
// missing, or when it is not built on a TRaSH profile at all (an imported
// profile, or a sync rule on one). Only a raw Arr profile cannot travel this
// way: the answer is 422 with notTrash set, and the sandbox shares its own
// format.
//
//	POST /api/scoring/share
func (s *Server) handleScoringShare(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[struct {
		AppType    string              `json:"appType"`
		ProfileKey string              `json:"profileKey"`
		Edits      core.SandboxEdits   `json:"edits"`
		Final      []core.ScoredFormat `json:"final"`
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
			"error":    "This profile cannot be shared as a sync rule, so it can only be shared for the Scoring Sandbox.",
			"notTrash": true,
		})
	}

	cfg := s.Core.Config.Get()
	ad := s.Core.Trash.GetAppData(body.AppType)
	var (
		rule     core.AutoSyncRule
		fromRule bool
		imported *core.ImportedProfile
	)
	importedProfile := func(id string) bool {
		p, ok := s.Core.Profiles.Get(id)
		if !ok || p.AppType != body.AppType {
			return false
		}
		imported = &p
		return true
	}
	switch {
	case strings.HasPrefix(body.ProfileKey, "trash:"):
		rule = core.AutoSyncRule{ProfileSource: "trash", TrashProfileID: strings.TrimPrefix(body.ProfileKey, "trash:")}
	case strings.HasPrefix(body.ProfileKey, "imported:"):
		if !importedProfile(strings.TrimPrefix(body.ProfileKey, "imported:")) {
			writeError(w, 404, "Imported profile not found")
			return
		}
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
		fromRule = true
		// Sync uses the imported profile when the rule has one, even one
		// that is backed by a TRaSH profile, so the share does too.
		if rule.ImportedProfileID != "" {
			if !importedProfile(rule.ImportedProfileID) {
				notTrash()
				return
			}
		} else if rule.TrashProfileID == "" {
			notTrash()
			return
		}
	default:
		notTrash()
		return
	}

	customByID := make(map[string]core.CustomCF)
	for _, cf := range s.Core.CustomCFs.List(body.AppType) {
		customByID[cf.ID] = cf
	}
	formatName := formatNamer(ad, customByID)
	var ruleOn *core.AutoSyncRule
	if fromRule {
		ruleOn = &rule
	}
	// The sandbox leaves the profile's language formats out of its list, so
	// final lacks them; a whole profile needs them. They go first, so one
	// the user added in the Score Editor keeps the score given there.
	// A language format the edits switch off stays out.
	off := map[string]bool{}
	for _, id := range body.Edits.Excluded {
		off[id] = true
	}
	var final []core.ScoredFormat
	for _, f := range s.profileLanguageFormats(body.AppType, body.ProfileKey) {
		if !off[f.ID] {
			final = append(final, f)
		}
	}
	final = append(final, body.Final...)

	if imported != nil {
		// Not built on a TRaSH profile: the whole profile is what travels.
		if len(body.Final) == 0 {
			notTrash()
			return
		}
		base := core.ProfileBaseFromImported(imported)
		exp := core.BuildSyncRuleExport(&core.AutoSyncRule{ProfileSource: "imported", Description: rule.Description},
			body.AppType, imported.Name, s.Core.Version, customByID, nil)
		exp.Profile = core.BuildExportProfile(base, ruleOn, body.Edits.MinScore, final, formatName)
		if core.ValidateExportProfile(exp.Profile) != nil {
			notTrash()
			return
		}
		core.AddProfileCustomFormats(&exp, customByID)
		if fromRule {
			exp.ProfileName = s.ruleArrProfileName(&rule)
		}
		writeJSON(w, exp)
		return
	}

	var trashProfile *core.TrashQualityProfile
	if ad != nil {
		for _, p := range ad.Profiles {
			if p.TrashID == rule.TrashProfileID {
				trashProfile = p
				break
			}
		}
	}
	if trashProfile == nil {
		writeError(w, 404, "The TRaSH profile is not in the guide data. Pull TRaSH-Guides data and try again.")
		return
	}

	edited := core.ApplySandboxEdits(rule, body.Edits)
	exp := core.BuildSyncRuleExport(&edited, body.AppType, trashProfile.Name, s.Core.Version, customByID, cfg.QualitySizeSets)
	core.AddRuleFormatNames(&exp, formatName)
	// The whole profile goes along, for a receiver who does not have this
	// TRaSH profile (a guide branch, a profile not published yet).
	if len(body.Final) > 0 {
		exp.Profile = core.BuildExportProfile(core.ProfileBaseFromTrash(trashProfile), ruleOn, body.Edits.MinScore, final, formatName)
		if core.ValidateExportProfile(exp.Profile) != nil {
			exp.Profile = nil
		} else {
			core.AddProfileCustomFormats(&exp, customByID)
		}
	}
	if fromRule {
		exp.ProfileName = s.ruleArrProfileName(&rule)
	}
	writeJSON(w, exp)
}

// formatNamer gives a format's name and whether it is known here: a custom
// format from customByID, otherwise a TRaSH format from ad.
func formatNamer(ad *core.AppData, customByID map[string]core.CustomCF) func(id string) (string, bool) {
	return func(id string) (string, bool) {
		if strings.HasPrefix(id, "custom:") {
			cf, ok := customByID[id]
			return cf.Name, ok
		}
		if ad == nil {
			return "", false
		}
		cf, ok := ad.CustomFormats[id]
		if !ok {
			return "", false
		}
		return cf.Name, true
	}
}

// profileLanguageFormats returns the language formats ("Language: ...",
// "Wrong Language") of a sandbox profile with their scores, read from the
// same profile-scores answer the sandbox gets, with them kept in.
func (s *Server) profileLanguageFormats(appType, profileKey string) []core.ScoredFormat {
	return s.profileScoredFormats(appType, profileKey, true)
}

// profileScoredFormats returns the formats a sandbox profile scores with,
// language formats included, read from the profile-scores answer. With
// onlyLanguage set, only the language formats.
func (s *Server) profileScoredFormats(appType, profileKey string, onlyLanguage bool) []core.ScoredFormat {
	return s.scoredFormats(appType, profileKey, onlyLanguage, nil)
}

// ruleScoredFormats returns the formats a rule that is not stored (one read
// from a file) syncs, scored the same way as a stored rule.
func (s *Server) ruleScoredFormats(appType string, rule *core.AutoSyncRule) []core.ScoredFormat {
	return s.scoredFormats(appType, "rule:file", false, rule)
}

func (s *Server) scoredFormats(appType, profileKey string, onlyLanguage bool, fileRule *core.AutoSyncRule) []core.ScoredFormat {
	q := url.Values{"appType": {appType}, "profileKey": {profileKey}, "languages": {"1"}}
	rec := httptest.NewRecorder()
	s.scoringProfileScores(rec, httptest.NewRequest(http.MethodGet, "/api/scoring/profile-scores?"+q.Encode(), nil), fileRule)
	if rec.Code != http.StatusOK {
		return nil
	}
	var res struct {
		Scores []struct {
			TrashID string `json:"trashId"`
			Name    string `json:"name"`
			Score   int    `json:"score"`
		} `json:"scores"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		return nil
	}
	var out []core.ScoredFormat
	for _, sc := range res.Scores {
		if sc.TrashID != "" && (!onlyLanguage || isLanguageCF(sc.Name)) {
			out = append(out, core.ScoredFormat{ID: sc.TrashID, Score: sc.Score})
		}
	}
	return out
}
