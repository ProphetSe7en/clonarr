package api

import (
	"archive/zip"
	"bytes"
	"clonarr/internal/core"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"sort"
	"strconv"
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
	case "arr":
		res, status, msg := s.builderStartFromArr(app, id, ad)
		if status != 0 {
			writeError(w, status, msg)
			return
		}
		writeJSON(w, res)
	default:
		writeError(w, 400, "from must be blank, trash:<id>, imported:<id>, rule:<id> or arr:<instance>:<profile>")
	}
}

// builderStartFromArr makes a builder profile from a quality profile in
// Radarr or Sonarr (id is "<instance>:<profile id>"), read the same way as
// the instance profile export: formats matched by name to TRaSH-Guides
// formats and your own, scores, qualities, cutoff and language. Formats it
// cannot match are left out and listed in Dropped.
func (s *Server) builderStartFromArr(app, id string, ad *core.AppData) (builderFileStart, int, string) {
	instID, pidStr, _ := strings.Cut(id, ":")
	pid, err := strconv.Atoi(pidStr)
	if instID == "" || err != nil {
		return builderFileStart{}, 400, "from must be arr:<instance>:<profile id>"
	}
	inst, ok := s.Core.Config.GetInstance(instID)
	if !ok {
		return builderFileStart{}, 404, "Instance not found"
	}
	if inst.Type != app {
		return builderFileStart{}, 400, "This instance is not " + appLabel(app)
	}
	imported, unmapped, status, msg := s.instanceProfileAsImported(inst, pid)
	if status != 0 {
		return builderFileStart{}, status, msg
	}
	p := core.BuilderStartFromProfile(ad, imported)
	p.ID = ""
	p.Source = "custom"
	p.ImportedAt = ""
	p.Builder.StartedFrom = "arr:" + id
	sort.Strings(unmapped)
	return builderFileStart{Profile: p, Dropped: unmapped}, 0, ""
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

// builderFileStart is the answer to a start from a file: the profile to
// open, and the formats in the file that are not known here and were left
// out, by name.
type builderFileStart struct {
	Profile core.ImportedProfile `json:"profile"`
	Dropped []string             `json:"dropped,omitempty"`
}

// handleBuilderStartFile makes a builder profile from a file: a sync-rule
// export or Scoring Sandbox share, a TRaSH-Guides quality profile, or a
// Clonarr profile export. Nothing is saved.
//
//	POST /api/builder/{app}/start-file
//	body: { content: "<file text>" }
func (s *Server) handleBuilderStartFile(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if app != "radarr" && app != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid request body")
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		writeError(w, 400, "Paste or upload a file first.")
		return
	}
	if !strings.HasPrefix(content, "{") {
		writeError(w, 400, "The Profile Builder starts from JSON files: a sync rule export, a Scoring Sandbox share or a profile file. Import a Recyclarr config with Import on this page first, then start from it under Your profiles.")
		return
	}
	var probe struct {
		ClonarrExport string `json:"clonarrExport"`
	}
	if err := json.Unmarshal([]byte(content), &probe); err != nil {
		writeError(w, 400, "This is not valid JSON.")
		return
	}
	ad := s.Core.Trash.GetAppData(app)
	if probe.ClonarrExport == core.SyncRuleExportMarker {
		res, status, msg := s.builderStartFromRuleFile(app, []byte(content), ad)
		if status != 0 {
			writeError(w, status, msg)
			return
		}
		writeJSON(w, res)
		return
	}

	snap := s.Core.Trash.Snapshot()
	trashData := map[string]*core.AppData{
		"radarr": core.SnapshotAppData(snap, "radarr"),
		"sonarr": core.SnapshotAppData(snap, "sonarr"),
	}
	p, err := core.ParseProfileJSON([]byte(content), app, ad, trashData)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if p.AppType != "" && p.AppType != app {
		writeError(w, 400, "This file is for "+appLabel(p.AppType)+". Open the Profile Builder on "+appLabel(p.AppType)+" to start from it.")
		return
	}
	p.AppType = app
	if p.FormatComments == nil {
		p.FormatComments = map[string]string{}
	}
	if ad != nil {
		for id := range p.FormatItems {
			if cf, ok := ad.CustomFormats[id]; ok {
				p.FormatComments[id] = cf.Name
			}
		}
	}

	// A TRaSH-Guides profile file whose profile is in the guide data here
	// starts like "A TRaSH-Guides profile" (its groups and their formats),
	// with the file's settings, qualities and formatItems.
	var trashBase *core.TrashQualityProfile
	if p.TrashProfileID != "" && ad != nil {
		for _, tp := range ad.Profiles {
			if tp.TrashID == p.TrashProfileID {
				trashBase = tp
				break
			}
		}
	}
	var out core.ImportedProfile
	if _, isTrashFile := rawKeys(content)["trash_id"]; isTrashFile && trashBase != nil {
		start, err := core.BuilderStartFromTrash(ad, app, trashBase.TrashID)
		if err != nil {
			writeError(w, 404, err.Error())
			return
		}
		out = core.BuilderOverlayTrashFile(ad, start, p)
	} else {
		if trashBase == nil {
			// Groups are shown for the guide profile this id names; one
			// that is not here would show none.
			p.TrashProfileID = ""
		}
		out = core.BuilderStartFromProfile(ad, *p)
	}
	out.ID = ""
	out.Source = "custom"
	out.ImportedAt = ""
	out.Builder.StartedFrom = "file"
	dropped := s.builderKeepKnown(app, ad, &out)
	writeJSON(w, builderFileStart{Profile: out, Dropped: dropped})
}

// rawKeys returns the top-level keys of a JSON object, or nil.
func rawKeys(content string) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(content), &m) != nil {
		return nil
	}
	return m
}

// builderKeepKnown leaves out of p the formats this install does not have,
// and returns their names. A custom format id from another install is moved
// to your custom format of the same name when there is one.
func (s *Server) builderKeepKnown(app string, ad *core.AppData, p *core.ImportedProfile) []string {
	localByName := map[string]string{}
	local := map[string]bool{}
	for _, cf := range s.Core.CustomCFs.List(app) {
		local[cf.ID] = true
		localByName[strings.ToLower(strings.TrimSpace(cf.Name))] = cf.ID
	}
	if p.FormatComments == nil {
		p.FormatComments = map[string]string{}
	}
	var dropped []string
	ids := make([]string, 0, len(p.FormatItems))
	for id := range p.FormatItems {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		name := p.FormatComments[id]
		if name == "" {
			name = id
		}
		if strings.HasPrefix(id, "custom:") {
			if local[id] {
				continue
			}
			if to, ok := localByName[strings.ToLower(strings.TrimSpace(name))]; ok {
				if _, taken := p.FormatItems[to]; !taken {
					p.FormatItems[to] = p.FormatItems[id]
					p.FormatComments[to] = name
					if r, ok := p.Builder.Roles[id]; ok {
						p.Builder.Roles[to] = r
					}
				} else {
					// Two formats in the file are the same one here.
					dropped = append(dropped, name)
				}
			} else {
				dropped = append(dropped, name)
			}
		} else if ad != nil {
			if _, ok := ad.CustomFormats[id]; ok {
				continue
			}
			dropped = append(dropped, name)
		} else {
			dropped = append(dropped, name)
		}
		delete(p.FormatItems, id)
		delete(p.FormatComments, id)
		delete(p.Builder.Roles, id)
	}
	return dropped
}

// builderStartFromRuleFile makes a builder profile from a sync-rule export
// or a Scoring Sandbox share. A file that carries the whole profile starts
// from it; one that only holds the rule is applied to the TRaSH profile it
// is built on, the same way a saved rule is. Custom formats in the file are
// matched to yours by name; ones you do not have are left out and listed.
func (s *Server) builderStartFromRuleFile(app string, content []byte, ad *core.AppData) (builderFileStart, int, string) {
	var exp core.SyncRuleExport
	if err := json.Unmarshal(content, &exp); err != nil {
		return builderFileStart{}, 400, "This sync rule file could not be read: " + err.Error()
	}
	if exp.App != app {
		return builderFileStart{}, 400, "This file is for " + appLabel(exp.App) + ". Open the Profile Builder on " + appLabel(exp.App) + " to start from it."
	}

	// Custom formats: the file's ids are local to where it was made.
	localByName := map[string]string{}
	customByID := make(map[string]core.CustomCF)
	for _, cf := range s.Core.CustomCFs.List(app) {
		customByID[cf.ID] = cf
		localByName[strings.ToLower(strings.TrimSpace(cf.Name))] = cf.ID
	}
	remap := map[string]string{}
	var dropped []string
	for _, cf := range exp.CustomFormats {
		if id, ok := localByName[strings.ToLower(strings.TrimSpace(cf.Name))]; ok {
			remap[cf.ID] = id
		}
	}
	known := func(id string) bool {
		if strings.HasPrefix(id, "custom:") {
			_, ok := customByID[id]
			return ok
		}
		if ad == nil {
			return false
		}
		_, ok := ad.CustomFormats[id]
		return ok
	}
	namer := formatNamer(ad, customByID)

	// Roles and score set come from the TRaSH profile it is built on, when
	// that profile is here.
	var roles *core.BuilderData
	var trashBase *core.TrashQualityProfile
	scoreSet, baseTrashID := "", exp.BaseProfile.TrashID
	if baseTrashID != "" && ad != nil {
		for _, tp := range ad.Profiles {
			if tp.TrashID == baseTrashID {
				trashBase = tp
				break
			}
		}
		if trashBase != nil {
			if start, err := core.BuilderStartFromTrash(ad, app, baseTrashID); err == nil {
				roles, scoreSet = start.Builder, start.ScoreSet
			}
		}
	}

	name := strings.TrimSpace(exp.ProfileName)
	if exp.Profile != nil {
		if err := core.ValidateExportProfile(exp.Profile); err != nil {
			return builderFileStart{}, 400, err.Error()
		}
		prof, drop := core.ImportedProfileFromExport(exp.Profile, app, remap, known)
		dropped = append(dropped, drop...)
		ep := &core.ExportProfile{
			Name: exp.Profile.Name, UpgradeAllowed: prof.UpgradeAllowed, Cutoff: prof.Cutoff,
			CutoffScore: prof.CutoffScore, MinFormatScore: prof.MinFormatScore,
			MinUpgradeFormatScore: prof.MinUpgradeFormatScore, Language: prof.Language,
			Qualities: prof.Qualities, FormatItems: prof.FormatItems, FormatNames: prof.FormatComments,
		}
		if name != "" {
			ep.Name = name
		}
		if trashBase == nil {
			baseTrashID = ""
		}
		return builderFileStart{Profile: core.BuilderStartFromResult(ep, app, scoreSet, baseTrashID, "file", roles), Dropped: dropped}, 0, ""
	}

	// Only the rule: apply it to its TRaSH profile.
	if trashBase == nil {
		return builderFileStart{}, 404, "The TRaSH profile this file is built on is not in your TRaSH-Guides data. Pull TRaSH-Guides data and try again."
	}
	mapIDs := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			local := id
			if strings.HasPrefix(id, "custom:") {
				local = remap[id]
			}
			if local == "" || !known(local) {
				n := exp.Rule.FormatNames[id]
				if n == "" {
					n = id
				}
				dropped = append(dropped, n)
				continue
			}
			out = append(out, local)
		}
		return out
	}
	rule := core.AutoSyncRule{
		ProfileSource:    "trash",
		TrashProfileID:   baseTrashID,
		SelectedCFs:      mapIDs(core.UniqueIDs(exp.Rule.SelectedCFs)),
		ExcludedCFs:      core.UniqueIDs(exp.Rule.ExcludedCFs),
		QualityOverrides: exp.Rule.QualityOverrides,
		QualityStructure: exp.Rule.QualityStructure,
		Overrides:        exp.Rule.Overrides,
	}
	if len(exp.Rule.ScoreOverrides) > 0 {
		rule.ScoreOverrides = map[string]int{}
		for id, sc := range exp.Rule.ScoreOverrides {
			local := id
			if strings.HasPrefix(id, "custom:") {
				local = remap[id]
			}
			if local != "" {
				rule.ScoreOverrides[local] = sc
			}
		}
	}
	formats := s.ruleScoredFormats(app, &rule)
	if len(formats) == 0 {
		return builderFileStart{}, 422, "Could not work out the formats this file syncs."
	}
	ep := core.BuildExportProfile(core.ProfileBaseFromTrash(trashBase), &rule, nil, formats, namer)
	if name != "" {
		ep.Name = name
	}
	return builderFileStart{Profile: core.BuilderStartFromResult(ep, app, scoreSet, baseTrashID, "file", roles), Dropped: dropped}, 0, ""
}

func appLabel(app string) string {
	switch app {
	case "radarr":
		return "Radarr"
	case "sonarr":
		return "Sonarr"
	}
	return "another app"
}

// handleBuilderTrashExport makes the TRaSH-Guides files for a saved
// Profile Builder profile. With ?zip=1 it answers a zip to unpack at the
// root of a guide checkout; otherwise the files and the check report as
// JSON. Only with the TRaSH-Guides fields on (CLONARR_DEV_FEATURES and
// Show TRaSH schema fields).
func (s *Server) handleBuilderTrashExport(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if app != "radarr" && app != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}
	if !s.Core.DevFeatures || !s.Core.Config.Get().TrashSchemaFields {
		writeError(w, 403, "Export for TRaSH-Guides needs the TRaSH-Guides fields turned on")
		return
	}
	var req struct {
		ID         string            `json:"id"`
		Placements map[string]string `json:"placements"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.ID == "" {
		writeError(w, 400, "Send the id of a saved profile")
		return
	}
	if len(req.Placements) > 500 {
		writeError(w, 400, "Too many placements")
		return
	}
	p, ok := s.Core.Profiles.Get(req.ID)
	if !ok || p.AppType != app {
		writeError(w, 404, "Profile not found")
		return
	}
	ad := s.Core.Trash.GetAppData(app)
	var exp *core.TrashExport
	err := s.Core.Trash.WithGuideFiles(app, func(fsys fs.FS) error {
		var err error
		exp, err = core.BuildTrashExportPlaced(&p, ad, fsys, s.Core.Trash.CurrentCommit(), req.Placements)
		return err
	})
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if r.URL.Query().Get("zip") != "1" {
		writeJSON(w, exp)
		return
	}
	for _, is := range exp.Issues {
		if is.Level == "error" {
			writeError(w, 400, "Fix the errors in the check report first: "+is.Text)
			return
		}
	}
	root := "docs/json/" + app + "/"
	for _, f := range exp.Files {
		if !strings.HasPrefix(f.Path, root) || strings.Contains(f.Path, "..") {
			writeError(w, 500, "Unexpected file path "+f.Path)
			return
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range exp.Files {
		fw, err := zw.Create(f.Path)
		if err != nil {
			writeError(w, 500, "Could not make the zip")
			return
		}
		if _, err := fw.Write([]byte(f.Content)); err != nil {
			writeError(w, 500, "Could not make the zip")
			return
		}
	}
	if err := zw.Close(); err != nil {
		writeError(w, 500, "Could not make the zip")
		return
	}
	name := core.GuideSlug(p.Name)
	if name == "" {
		name = "profile"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="trash-guides-`+name+`.zip"`)
	_, _ = w.Write(buf.Bytes())
}
