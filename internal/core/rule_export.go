package core

import "strings"

// Portable sync-rule export. A self-contained, clonarr-native representation of
// one sync rule that re-imports as a 1:1 identical rule on another machine.
//
// The envelope (ClonarrExport + SchemaVersion + App) identifies the file so
// import can reject Recyclarr / TRaSH / other JSON cleanly instead of
// half-importing something incompatible.

const (
	// SyncRuleExportMarker is the required value of the top-level
	// "clonarrExport" field. Import refuses any file without it.
	SyncRuleExportMarker = "sync-rule"
	// SyncRuleExportSchema is the current export schema version. Bump on any
	// breaking shape change; readers must check it for forward-compat.
	SyncRuleExportSchema = 1
)

// SyncRuleExport is the top-level export envelope.
type SyncRuleExport struct {
	ClonarrExport string            `json:"clonarrExport"` // always SyncRuleExportMarker
	SchemaVersion int               `json:"schemaVersion"` // SyncRuleExportSchema
	ExportedBy    string            `json:"exportedBy,omitempty"`
	App           string            `json:"app"` // "radarr" | "sonarr"
	BaseProfile   ExportBaseProfile `json:"baseProfile"`
	Rule          ExportedRule      `json:"rule"`
	// CustomFormats bundles the FULL definition of every non-TRaSH custom CF
	// the rule references, read from clonarr's own registry (no Arr needed).
	// TRaSH CFs are NOT bundled, they are referenced by trash_id in the rule
	// and resolved from the target's TRaSH data.
	CustomFormats []CustomCF `json:"customFormats,omitempty"`
	// QualitySizeSets bundles the user's own size set when the rule points at
	// one, for the same reason the custom CFs are bundled: it is defined on
	// this machine and nowhere else, so a reference alone would resolve to
	// nothing on the target and the rule would quietly write no sizes. Guide
	// sets are referenced by trash_id instead and resolved on the target.
	QualitySizeSets []QualitySizeSet `json:"qualitySizeSets,omitempty"`
}

// ExportBaseProfile identifies the profile the rule is built on.
type ExportBaseProfile struct {
	Source  string `json:"source"`            // "trash" | "imported"
	TrashID string `json:"trashId,omitempty"` // for trash-based rules
	Name    string `json:"name,omitempty"`    // display + validation
}

// ExportedRule is the portable subset of AutoSyncRule: everything that defines
// the profile customization, none of the instance/runtime fields (InstanceID,
// ArrProfileID, ID, Enabled, KeepArrCFIDs, LastSync*, timestamps).
type ExportedRule struct {
	SelectedCFs      []string        `json:"selectedCFs,omitempty"`
	ExcludedCFs      []string        `json:"excludedCFs,omitempty"`
	ScoreOverrides   map[string]int  `json:"scoreOverrides,omitempty"`
	QualityOverrides map[string]bool `json:"qualityOverrides,omitempty"`
	QualityStructure []QualityItem   `json:"qualityStructure,omitempty"`
	Behavior         *SyncBehavior   `json:"behavior,omitempty"`
	Overrides        *SyncOverrides  `json:"overrides,omitempty"`
	Description      string          `json:"description,omitempty"`
	// Per-profile quality sizes. A guide: source travels fine, since a
	// trash_id means the same thing everywhere. A custom: source names a set
	// that lives on the machine it was saved on and is not bundled here, so on
	// another install it resolves to nothing and no sizes are written, which
	// is the same as off. The overrides travel either way: they are plain
	// numbers.
	QualitySizeSource    string                `json:"qualitySizeSource,omitempty"`
	QualitySizeOverrides map[string]QSOverride `json:"qualitySizeOverrides,omitempty"`
}

// BuildSyncRuleExport assembles the portable export for a rule. customCFByID is
// the source machine's custom CF registry keyed by ID; profileName is resolved
// by the caller from the TRaSH snapshot; version is the running clonarr version.
// Only custom CFs the rule actually references are bundled.
func BuildSyncRuleExport(rule *AutoSyncRule, app, profileName, version string, customCFByID map[string]CustomCF, qualitySizeSets []QualitySizeSet) SyncRuleExport {
	out := SyncRuleExport{
		ClonarrExport: SyncRuleExportMarker,
		SchemaVersion: SyncRuleExportSchema,
		ExportedBy:    version,
		App:           app,
		BaseProfile: ExportBaseProfile{
			Source:  rule.ProfileSource,
			TrashID: rule.TrashProfileID,
			Name:    profileName,
		},
		Rule: ExportedRule{
			SelectedCFs:      rule.SelectedCFs,
			ExcludedCFs:      rule.ExcludedCFs,
			ScoreOverrides:   rule.ScoreOverrides,
			QualityOverrides: rule.QualityOverrides,
			QualityStructure: rule.QualityStructure,
			Behavior:         rule.Behavior,
			Overrides:        rule.Overrides,
			Description:      rule.Description,

			QualitySizeSource:    rule.QualitySizeSource,
			QualitySizeOverrides: rule.QualitySizeOverrides,
		},
	}

	// Bundle definitions for every custom CF the rule references. Custom CF IDs
	// carry the "custom:" prefix in SelectedCFs and as ScoreOverrides keys.
	seen := map[string]bool{}
	bundle := func(id string) {
		if !strings.HasPrefix(id, "custom:") || seen[id] {
			return
		}
		seen[id] = true
		cf, ok := customCFByID[id]
		if !ok {
			return
		}
		// Strip source-instance-specific fields; the definition itself is
		// what travels.
		cf.ArrID = 0
		cf.SourceInstance = ""
		cf.ImportedAt = ""
		out.CustomFormats = append(out.CustomFormats, cf)
	}
	for _, id := range rule.SelectedCFs {
		bundle(id)
	}
	for id := range rule.ScoreOverrides {
		bundle(id)
	}

	// The user's own size set, when the rule points at one. The id is local to
	// this install, so the target matches it by name or creates it and rewrites
	// the reference, exactly as it does for a bundled custom format.
	if strings.HasPrefix(rule.QualitySizeSource, QSSourceCustomPfx) {
		wantID := strings.TrimPrefix(rule.QualitySizeSource, QSSourceCustomPfx)
		for _, set := range qualitySizeSets {
			if set.ID != wantID {
				continue
			}
			cp := set
			cp.Qualities = append([]QualitySizeEntry(nil), set.Qualities...)
			out.QualitySizeSets = append(out.QualitySizeSets, cp)
			break
		}
	}
	return out
}

// SandboxEdits are the Scoring Sandbox's Score Editor changes on top of the
// profile it scores against: formats switched off, formats added, scores
// changed, and the minimum score when it was changed.
type SandboxEdits struct {
	Excluded []string       `json:"excluded"`
	Added    []string       `json:"added"`
	Scores   map[string]int `json:"scores"`
	MinScore *int           `json:"minScore"`
}

// ApplySandboxEdits returns a copy of rule with the sandbox edits on top, so
// the edits travel as a sync rule: a format switched off leaves the rule's
// opt-ins and becomes an opt-out from the guide's defaults; an added
// format becomes an opt-in; a changed score becomes a score override. rule is
// not changed.
func ApplySandboxEdits(rule AutoSyncRule, ed SandboxEdits) AutoSyncRule {
	out := rule
	out.SelectedCFs = append([]string(nil), rule.SelectedCFs...)
	out.ExcludedCFs = append([]string(nil), rule.ExcludedCFs...)
	out.ScoreOverrides = make(map[string]int, len(rule.ScoreOverrides)+len(ed.Scores))
	for k, v := range rule.ScoreOverrides {
		out.ScoreOverrides[k] = v
	}
	if rule.Overrides != nil {
		ov := *rule.Overrides
		out.Overrides = &ov
	}
	without := func(list []string, id string) []string {
		kept := list[:0]
		for _, x := range list {
			if x != id {
				kept = append(kept, x)
			}
		}
		return kept
	}
	has := func(list []string, id string) bool {
		for _, x := range list {
			if x == id {
				return true
			}
		}
		return false
	}
	for _, id := range ed.Excluded {
		// An opt-in can also be a guide default (older rules kept the whole
		// set, and the guide can make an opt-in a default later), so it is
		// both dropped and opted out: the opt-out wins at sync.
		delete(out.ScoreOverrides, id)
		out.SelectedCFs = without(out.SelectedCFs, id)
		if !has(out.ExcludedCFs, id) {
			out.ExcludedCFs = append(out.ExcludedCFs, id)
		}
	}
	for _, id := range ed.Added {
		out.ExcludedCFs = without(out.ExcludedCFs, id)
		if !has(out.SelectedCFs, id) {
			out.SelectedCFs = append(out.SelectedCFs, id)
		}
	}
	for id, v := range ed.Scores {
		if !has(ed.Excluded, id) {
			out.ScoreOverrides[id] = v
		}
	}
	if ed.MinScore != nil {
		if out.Overrides == nil {
			out.Overrides = &SyncOverrides{}
		}
		v := *ed.MinScore
		out.Overrides.MinFormatScore = &v
	}
	if len(out.ScoreOverrides) == 0 {
		out.ScoreOverrides = nil
	}
	return out
}
