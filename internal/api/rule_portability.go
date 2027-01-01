package api

import (
	"clonarr/internal/core"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// errImportCFNotStored is returned when a bundled custom format could not be
// persisted (e.g. an unexpected same-name duplicate), so the caller aborts
// rather than building a rule that references a non-existent CF.
var errImportCFNotStored = errors.New("a bundled custom format could not be saved (possible duplicate name)")

// Portable sync-rule import/export endpoints. Kept in their own file rather
// than in autosync.go so the feature stays self-contained and easy to extend.

// handleExportRule returns a self-contained, clonarr-native export of one sync
// rule: the portable rule fields, the base profile reference, and the full
// definitions of any non-TRaSH custom CFs the rule uses. Re-imports 1:1.
//
//	GET /api/auto-sync/rules/{id}/export
func (s *Server) handleExportRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, 400, "Missing rule ID")
		return
	}

	cfg := s.Core.Config.Get()
	var rule *core.AutoSyncRule
	for i := range cfg.AutoSync.Rules {
		if cfg.AutoSync.Rules[i].ID == id {
			rule = &cfg.AutoSync.Rules[i]
			break
		}
	}
	if rule == nil {
		writeError(w, 404, "Sync rule not found")
		return
	}

	inst, ok := s.Core.Config.GetInstance(rule.InstanceID)
	if !ok {
		writeError(w, 404, "Instance for this rule not found")
		return
	}

	// Resolve the base profile's display name from the TRaSH snapshot (for
	// display + import-time validation). Empty for imported-profile rules.
	profileName := ""
	if rule.TrashProfileID != "" {
		if ad := s.Core.Trash.GetAppData(inst.Type); ad != nil {
			for _, p := range ad.Profiles {
				if p.TrashID == rule.TrashProfileID {
					profileName = p.Name
					break
				}
			}
		}
	}

	// Custom CF registry keyed by ID, so the builder can bundle definitions
	// for the custom CFs this rule references. No Arr instance needed.
	customByID := make(map[string]core.CustomCF)
	for _, cf := range s.Core.CustomCFs.List(inst.Type) {
		customByID[cf.ID] = cf
	}

	// A rule that syncs from an imported profile has no TRaSH base another
	// install could look up, so the file carries the whole profile, the same
	// file a Scoring Sandbox share of the rule gives.
	if rule.ImportedProfileID != "" {
		if exp, ok := s.importedRuleExport(rule, inst.Type, customByID); ok {
			writeJSON(w, exp)
			return
		}
	}

	export := core.BuildSyncRuleExport(rule, inst.Type, profileName, s.Core.Version, customByID, s.Core.Config.Get().QualitySizeSets)
	core.AddRuleFormatNames(&export, formatNamer(s.Core.Trash.GetAppData(inst.Type), customByID))
	export.ProfileName = s.ruleArrProfileName(rule)
	writeJSON(w, export)
}

// ruleArrProfileName returns the name of the rule's profile in Radarr or
// Sonarr as of its last sync, or "" when it has not been synced.
func (s *Server) ruleArrProfileName(rule *core.AutoSyncRule) string {
	if rule == nil || rule.InstanceID == "" || rule.ArrProfileID == 0 {
		return ""
	}
	if e := s.Core.Config.GetLatestSyncEntry(rule.InstanceID, rule.ArrProfileID); e != nil {
		return strings.TrimSpace(e.ArrProfileName)
	}
	return ""
}

// importedRuleExport builds the export of a rule that syncs from an imported
// profile: the profile's settings with the rule's quality and settings
// changes on top, and every format with the score the rule syncs. Import
// saves it as an imported profile. ok is false when the profile is gone or
// is not a usable whole profile; the caller then exports the rule alone.
func (s *Server) importedRuleExport(rule *core.AutoSyncRule, app string, customByID map[string]core.CustomCF) (core.SyncRuleExport, bool) {
	prof, ok := s.Core.Profiles.Get(rule.ImportedProfileID)
	if !ok || prof.AppType != app {
		return core.SyncRuleExport{}, false
	}
	formats := s.profileScoredFormats(app, "rule:"+rule.ID, false)
	exp := core.BuildSyncRuleExport(&core.AutoSyncRule{ProfileSource: "imported", Description: rule.Description},
		app, prof.Name, s.Core.Version, customByID, nil)
	exp.Profile = core.BuildExportProfile(core.ProfileBaseFromImported(&prof), rule, nil, formats,
		formatNamer(s.Core.Trash.GetAppData(app), customByID))
	if core.ValidateExportProfile(exp.Profile) != nil {
		return core.SyncRuleExport{}, false
	}
	core.AddProfileCustomFormats(&exp, customByID)
	exp.ProfileName = s.ruleArrProfileName(rule)
	return exp, true
}

// handleImportRule validates a portable sync-rule export, recreates its bundled
// custom CFs (resolving name collisions per the user's choices), remaps the
// rule's custom CF references to the new local ids, and returns the resolved
// export for the frontend to load into the profile editor. The user then names
// it and runs Apply & Sync to create the rule. Custom CF creation happens here;
// the rule itself is created via the normal editor -> Apply & Sync flow.
//
//	POST /api/auto-sync/rules/import
//	body: { content: "<export json>", app: "radarr"|"sonarr", resolutions: {"<cf name lower>": "skip"|"rename"|"replace"} }
func (s *Server) handleImportRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB cap on an import payload
	var req struct {
		Content     string            `json:"content"`
		App         string            `json:"app"`
		Resolutions map[string]string `json:"resolutions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid request")
		return
	}

	exp, err := core.ValidateSyncRuleImport([]byte(req.Content), req.App)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}

	cfg := s.Core.Config.Get()

	// Pre-flight everything that must be true for the import to fully succeed
	// BEFORE mutating the custom CF registry. Creating/replacing CFs first and
	// only then discovering the base profile or instance is missing leaves a
	// half-import behind (orphaned or clobbered CFs, no rule). Re-importing then
	// trips fresh collisions on the just-created CFs.
	baseFound := false
	ad := s.Core.Trash.GetAppData(exp.App)
	if exp.BaseProfile.TrashID != "" && ad != nil {
		for _, p := range ad.Profiles {
			if p.TrashID == exp.BaseProfile.TrashID {
				baseFound = true
				break
			}
		}
	}
	// Without its TRaSH base, a file shared from the Scoring Sandbox still
	// carries the whole profile, which is saved as an imported profile. With
	// no TRaSH data here at all, a Pull comes first: the profile's TRaSH
	// formats could not be told apart from unknown ones.
	asProfile := !baseFound && exp.Profile != nil && ad != nil
	switch {
	case asProfile:
		if err := core.ValidateExportProfile(exp.Profile); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		// Something of it must be usable here before anything is written:
		// a TRaSH format this install has, or a custom format the file
		// brings along.
		bundled := map[string]bool{}
		for _, cf := range exp.CustomFormats {
			bundled[cf.ID] = true
		}
		usable := false
		for id := range exp.Profile.FormatItems {
			if _, ok := ad.CustomFormats[id]; ok || bundled[id] {
				usable = true
				break
			}
		}
		if !usable {
			writeError(w, 422, "None of the shared profile's custom formats are in your TRaSH-Guides data. Pull TRaSH-Guides data for "+exp.App+", then import again.")
			return
		}
	case ad == nil:
		writeError(w, 422, "There is no TRaSH-Guides data for "+exp.App+" yet. Pull TRaSH-Guides data, then import again.")
		return
	case exp.BaseProfile.TrashID == "":
		writeError(w, 422, "This export has no base TRaSH-Guides profile and cannot be imported.")
		return
	case !baseFound:
		name := exp.BaseProfile.Name
		if name == "" {
			name = exp.BaseProfile.TrashID
		}
		writeError(w, 422, "The base profile this rule is built on ("+name+") is not available here. Pull TRaSH-Guides data for "+exp.App+", then import again.")
		return
	}
	hasInstance := false
	for _, inst := range cfg.Instances {
		if inst.Type == exp.App {
			hasInstance = true
			break
		}
	}
	if !hasInstance {
		writeError(w, 422, "Add a "+exp.App+" instance before importing this rule.")
		return
	}

	// Validate every bundled custom CF the same way the manual create path does
	// (these definitions come from an untrusted file): non-empty name, at least
	// one named condition. Reject up front so we never persist a malformed CF.
	for _, cf := range exp.CustomFormats {
		c := cf
		c.AppType = exp.App
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" {
			writeError(w, 400, "An imported custom format has no name.")
			return
		}
		if specErr := validateCFSpecifications(c); specErr != "" {
			writeError(w, 400, specErr)
			return
		}
	}

	existing := s.Core.CustomCFs.List(exp.App)

	// For the Replace warning: which existing rules reference a given local CF.
	usedBy := func(localID string) []string {
		var out []string
		for i := range cfg.AutoSync.Rules {
			ru := &cfg.AutoSync.Rules[i]
			used := false
			for _, id := range ru.SelectedCFs {
				if id == localID {
					used = true
					break
				}
			}
			if !used {
				if _, ok := ru.ScoreOverrides[localID]; ok {
					used = true
				}
			}
			if used {
				label := ru.TrashProfileID
				if inst, ok := s.Core.Config.GetInstance(ru.InstanceID); ok {
					label = inst.Name + " #" + strconv.Itoa(ru.ArrProfileID)
				}
				out = append(out, label)
			}
		}
		return out
	}

	collisions := core.FindImportCollisions(exp, existing, usedBy)
	var unresolved []core.ImportCollision
	for _, c := range collisions {
		if req.Resolutions[strings.ToLower(c.Name)] == "" {
			unresolved = append(unresolved, c)
		}
	}
	if len(unresolved) > 0 {
		writeJSONStatus(w, 409, map[string]any{"collisions": unresolved})
		return
	}

	// normalize fills the app type and a default category on a bundled CF before
	// it is persisted (mirrors the manual create path).
	normalize := func(cf core.CustomCF) core.CustomCF {
		cf.AppType = exp.App
		cf.Name = strings.TrimSpace(cf.Name)
		if strings.TrimSpace(cf.Category) == "" {
			cf.Category = "Custom"
		}
		return cf
	}
	addCF := func(cf core.CustomCF) (string, error) {
		cfs := []core.CustomCF{normalize(cf)}
		n, e := s.Core.CustomCFs.Add(cfs)
		if e != nil {
			return "", e
		}
		if n != 1 {
			// Add silently skips same-name duplicates; a 0 here would otherwise
			// leave a remap pointing at a CF that was never persisted.
			return "", errImportCFNotStored
		}
		return cfs[0].ID, nil
	}
	updateCF := func(cf core.CustomCF) error { return s.Core.CustomCFs.Update(normalize(cf)) }

	remap, err := core.ApplyImport(exp, existing, req.Resolutions, addCF, updateCF)
	if err != nil {
		writeError(w, 500, "Failed to import custom formats: "+err.Error())
		return
	}
	core.RemapRuleCustomRefs(&exp.Rule, remap)

	// The bundled size set, same treatment as a bundled custom format: match
	// an existing one by name so importing twice does not pile up copies,
	// otherwise store it, then point the rule at the local id. Without this
	// the rule arrives pointing at an id from the other install, which
	// resolves to nothing and writes no sizes while looking like a choice the
	// importer made.
	if newSource, err := s.importQualitySizeSets(exp); err != nil {
		writeError(w, 500, "Failed to import the quality size set: "+err.Error())
		return
	} else if newSource != "" {
		exp.Rule.QualitySizeSource = newSource
	}

	if asProfile {
		prof, dropped, err := s.saveSharedProfile(exp, remap, ad)
		if err != nil {
			writeError(w, 500, "Failed to save the profile: "+err.Error())
			return
		}
		writeJSON(w, map[string]any{"export": exp, "baseProfileFound": false, "importedProfile": prof, "dropped": dropped})
		return
	}

	writeJSON(w, map[string]any{"export": exp, "baseProfileFound": true})
}

// saveSharedProfile saves the whole profile a shared file carries as an
// imported profile, with its custom formats moved to their local ids (remap,
// from the import of the bundled ones). Formats this install does not know
// are left out and returned by name. The name is made unique among the app's
// imported profiles.
func (s *Server) saveSharedProfile(exp *core.SyncRuleExport, remap map[string]string, ad *core.AppData) (core.ImportedProfile, []string, error) {
	known := func(id string) bool {
		if strings.HasPrefix(id, "custom:") {
			_, ok := s.Core.CustomCFs.Get(id)
			return ok
		}
		if ad == nil {
			return false
		}
		_, ok := ad.CustomFormats[id]
		return ok
	}
	// A bundled custom format that was skipped keeps its own id in the file;
	// one with the same name here stands in for it.
	local := make(map[string]string, len(remap))
	for k, v := range remap {
		local[k] = v
	}
	byName := map[string]string{}
	for _, cf := range s.Core.CustomCFs.List(exp.App) {
		byName[strings.ToLower(cf.Name)] = cf.ID
	}
	for _, cf := range exp.CustomFormats {
		if local[cf.ID] == "" {
			local[cf.ID] = byName[strings.ToLower(strings.TrimSpace(cf.Name))]
		}
	}
	prof, dropped := core.ImportedProfileFromExport(exp.Profile, exp.App, local, known)
	if len(prof.FormatItems) == 0 {
		return prof, dropped, errors.New("none of its custom formats are known here")
	}
	taken := map[string]bool{}
	for _, p := range s.Core.Profiles.List(exp.App) {
		taken[strings.ToLower(p.Name)] = true
	}
	// The name it had in Radarr or Sonarr where it was shared is the one
	// its maker chose; the profile's own name is only the base it came from.
	base := strings.TrimSpace(exp.ProfileName)
	if base == "" || utf8.RuneCountInString(base) > 200 {
		base = strings.TrimSpace(exp.Profile.Name)
	}
	name := base
	for i := 2; taken[strings.ToLower(name)]; i++ {
		name = base + " (" + strconv.Itoa(i) + ")"
	}
	prof.ID = core.GenerateID()
	prof.Name = name
	prof.ImportedAt = time.Now().UTC().Format(time.RFC3339)
	added, _, err := s.Core.Profiles.Add([]core.ImportedProfile{prof})
	if err != nil {
		return prof, dropped, err
	}
	if added != 1 {
		return prof, dropped, errors.New("a profile with that name already exists")
	}
	return prof, dropped, nil
}

// importQualitySizeSets stores the export's bundled size set, reusing a local
// set with the same name, and returns the source string the rule should carry.
// Returns "" when there is nothing to do.
func (s *Server) importQualitySizeSets(exp *core.SyncRuleExport) (string, error) {
	if len(exp.QualitySizeSets) == 0 || !strings.HasPrefix(exp.Rule.QualitySizeSource, core.QSSourceCustomPfx) {
		return "", nil
	}
	wantID := strings.TrimPrefix(exp.Rule.QualitySizeSource, core.QSSourceCustomPfx)
	var bundled *core.QualitySizeSet
	for i := range exp.QualitySizeSets {
		if exp.QualitySizeSets[i].ID == wantID {
			bundled = &exp.QualitySizeSets[i]
			break
		}
	}
	if bundled == nil {
		return "", nil
	}
	name := strings.TrimSpace(bundled.Name)
	if name == "" || len(bundled.Qualities) == 0 {
		return "", nil
	}

	// Reuse by name. Two installs that both have "My sizes" mean the same
	// thing to the person moving the rule, and silently creating a second one
	// would leave them picking between identical entries.
	for _, local := range s.Core.Config.Get().QualitySizeSets {
		if local.AppType == exp.App && strings.EqualFold(local.Name, name) {
			return core.QSSourceCustomPfx + local.ID, nil
		}
	}

	stored := core.QualitySizeSet{
		ID:        core.GenerateID(),
		Name:      name,
		AppType:   exp.App,
		Qualities: append([]core.QualitySizeEntry(nil), bundled.Qualities...),
	}
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		cfg.QualitySizeSets = append(cfg.QualitySizeSets, stored)
	}); err != nil {
		return "", err
	}
	return core.QSSourceCustomPfx + stored.ID, nil
}
