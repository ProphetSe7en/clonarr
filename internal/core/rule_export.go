package core

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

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
	// ProfileName is the name the profile has in Radarr or Sonarr on the
	// install it was exported from. Import offers it as the name for the
	// new profile and the download is named after it. Empty when the rule
	// has not been synced yet.
	ProfileName string `json:"profileName,omitempty"`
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
	// Profile is the whole profile, as the Scoring Sandbox scored it, when the
	// file was shared from the sandbox. Import uses it when the base TRaSH
	// profile is not available (a profile not built on one, or one the
	// receiver does not have) and saves it as an imported profile. Older
	// Clonarr ignores it.
	Profile *ExportProfile `json:"profile,omitempty"`
}

// ExportProfile is a whole profile: its settings and every format with its
// score. Format ids are trash ids or custom format ids ("custom:..."); the
// custom ones are bundled in CustomFormats.
type ExportProfile struct {
	Name                  string            `json:"name"`
	UpgradeAllowed        bool              `json:"upgradeAllowed"`
	Cutoff                string            `json:"cutoff,omitempty"`
	CutoffScore           int               `json:"cutoffScore"`
	MinFormatScore        int               `json:"minFormatScore"`
	MinUpgradeFormatScore int               `json:"minUpgradeFormatScore,omitempty"`
	Language              string            `json:"language,omitempty"`
	Qualities             []QualityItem     `json:"qualities,omitempty"`
	FormatItems           map[string]int    `json:"formatItems"`
	FormatNames           map[string]string `json:"formatNames,omitempty"`
}

// Limits on a shared profile read from a file.
const (
	exportProfileMaxFormats   = 3000
	exportProfileMaxQualities = 200
	exportProfileMaxName      = 200
)

// ValidateExportProfile checks a profile read from a file before it is saved.
func ValidateExportProfile(p *ExportProfile) error {
	if p == nil {
		return fmt.Errorf("the file holds no profile")
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return fmt.Errorf("the shared profile has no name")
	}
	if utf8.RuneCountInString(name) > exportProfileMaxName {
		return fmt.Errorf("the shared profile's name is longer than %d characters", exportProfileMaxName)
	}
	if len(p.FormatItems) == 0 {
		return fmt.Errorf("the shared profile has no custom formats")
	}
	if len(p.FormatItems) > exportProfileMaxFormats {
		return fmt.Errorf("the shared profile has more than %d custom formats", exportProfileMaxFormats)
	}
	if len(p.Qualities) == 0 {
		return fmt.Errorf("the shared profile has no qualities")
	}
	if len(p.Qualities) > exportProfileMaxQualities {
		return fmt.Errorf("the shared profile has more than %d qualities", exportProfileMaxQualities)
	}
	return nil
}

// ProfileBase is what a shared profile's settings start from: a TRaSH
// profile's or an imported profile's.
type ProfileBase struct {
	Name                  string
	UpgradeAllowed        bool
	Cutoff                string
	CutoffScore           int
	MinFormatScore        int
	MinUpgradeFormatScore int
	Language              string
	Qualities             []QualityItem
}

// ProfileBaseFromTrash takes the settings of a TRaSH profile.
func ProfileBaseFromTrash(p *TrashQualityProfile) ProfileBase {
	return ProfileBase{Name: p.Name, UpgradeAllowed: p.UpgradeAllowed, Cutoff: p.Cutoff, CutoffScore: p.CutoffFormatScore,
		MinFormatScore: p.MinFormatScore, MinUpgradeFormatScore: p.MinUpgradeFormatScore, Language: p.Language, Qualities: p.Items}
}

// ProfileBaseFromImported takes the settings of an imported profile.
func ProfileBaseFromImported(p *ImportedProfile) ProfileBase {
	return ProfileBase{Name: p.Name, UpgradeAllowed: p.UpgradeAllowed, Cutoff: p.Cutoff, CutoffScore: p.CutoffScore,
		MinFormatScore: p.MinFormatScore, MinUpgradeFormatScore: p.MinUpgradeFormatScore, Language: p.Language, Qualities: p.Qualities}
}

// ScoredFormat is one format the sandbox scores with.
type ScoredFormat struct {
	ID    string `json:"id"`
	Score int    `json:"score"`
}

// BuildExportProfile makes the whole profile a sandbox share carries: the base
// settings with a sync rule's quality and settings overrides on top (rule may
// be nil), the sandbox's minimum score when it was changed, and the formats
// it scores with. name gives a format's name and whether it is known here;
// unknown formats are left out.
func BuildExportProfile(base ProfileBase, rule *AutoSyncRule, minScore *int, formats []ScoredFormat, name func(id string) (string, bool)) *ExportProfile {
	p := &ExportProfile{
		Name: base.Name, UpgradeAllowed: base.UpgradeAllowed, Cutoff: base.Cutoff, CutoffScore: base.CutoffScore,
		MinFormatScore: base.MinFormatScore, MinUpgradeFormatScore: base.MinUpgradeFormatScore, Language: base.Language,
		Qualities:   cloneQualityItems(base.Qualities),
		FormatItems: map[string]int{}, FormatNames: map[string]string{},
	}
	if rule != nil {
		if len(rule.QualityStructure) > 0 {
			p.Qualities = cloneQualityItems(rule.QualityStructure)
		} else if len(rule.QualityOverrides) > 0 {
			for i := range p.Qualities {
				if v, ok := rule.QualityOverrides[p.Qualities[i].Name]; ok {
					p.Qualities[i].Allowed = v
				}
			}
		}
		if o := rule.Overrides; o != nil {
			if o.Language != nil {
				p.Language = *o.Language
			}
			if o.UpgradeAllowed != nil {
				p.UpgradeAllowed = *o.UpgradeAllowed
			}
			if o.MinFormatScore != nil {
				p.MinFormatScore = *o.MinFormatScore
			}
			if o.MinUpgradeFormatScore != nil {
				p.MinUpgradeFormatScore = *o.MinUpgradeFormatScore
			}
			if o.CutoffFormatScore != nil {
				p.CutoffScore = *o.CutoffFormatScore
			}
			// "Don't sync cutoff" only means something as a sync request;
			// as a profile's cutoff it would match no quality.
			if o.CutoffQuality != nil && *o.CutoffQuality != "__skip__" {
				p.Cutoff = *o.CutoffQuality
			}
		}
	}
	if minScore != nil {
		p.MinFormatScore = *minScore
	}
	for _, f := range formats {
		if f.ID == "" {
			continue
		}
		n, ok := name(f.ID)
		if !ok {
			continue
		}
		p.FormatItems[f.ID] = f.Score
		p.FormatNames[f.ID] = n
	}
	return p
}

// AddProfileCustomFormats bundles the custom formats a shared profile uses
// that the export does not hold yet.
func AddProfileCustomFormats(exp *SyncRuleExport, customCFByID map[string]CustomCF) {
	if exp.Profile == nil {
		return
	}
	have := map[string]bool{}
	for _, cf := range exp.CustomFormats {
		have[cf.ID] = true
	}
	ids := make([]string, 0, len(exp.Profile.FormatItems))
	for id := range exp.Profile.FormatItems {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !strings.HasPrefix(id, "custom:") || have[id] {
			continue
		}
		cf, ok := customCFByID[id]
		if !ok {
			continue
		}
		cf.ArrID = 0
		cf.SourceInstance = ""
		cf.ImportedAt = ""
		exp.CustomFormats = append(exp.CustomFormats, cf)
		have[id] = true
	}
}

// ImportedProfileFromExport turns a shared profile into an imported profile
// for app: custom format ids are moved to their local ids with remap, and
// formats that are neither a TRaSH format here (known) nor a remapped custom
// format are left out and counted in dropped. ID, Name and ImportedAt are
// left for the caller.
func ImportedProfileFromExport(p *ExportProfile, app string, remap map[string]string, known func(id string) bool) (prof ImportedProfile, dropped []string) {
	prof = ImportedProfile{
		AppType: app, Source: "import", UpgradeAllowed: p.UpgradeAllowed, Cutoff: p.Cutoff, CutoffScore: p.CutoffScore,
		MinFormatScore: p.MinFormatScore, MinUpgradeFormatScore: p.MinUpgradeFormatScore, Language: p.Language,
		Qualities:   cloneQualityItems(p.Qualities),
		FormatItems: map[string]int{}, FormatComments: map[string]string{},
	}
	ids := make([]string, 0, len(p.FormatItems))
	for id := range p.FormatItems {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		local := id
		if strings.HasPrefix(id, "custom:") {
			local = remap[id]
		}
		if local == "" || !known(local) {
			n := p.FormatNames[id]
			if n == "" {
				n = id
			}
			dropped = append(dropped, n)
			continue
		}
		prof.FormatItems[local] = p.FormatItems[id]
		if n := p.FormatNames[id]; n != "" {
			prof.FormatComments[local] = n
		}
	}
	return prof, dropped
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
	SelectedCFs    []string       `json:"selectedCFs,omitempty"`
	ExcludedCFs    []string       `json:"excludedCFs,omitempty"`
	ScoreOverrides map[string]int `json:"scoreOverrides,omitempty"`
	// FormatNames gives the name of every format id above, so a person
	// reading the file can tell which format each id is. Import does not
	// read it: formats are matched by id.
	FormatNames      map[string]string `json:"formatNames,omitempty"`
	QualityOverrides map[string]bool   `json:"qualityOverrides,omitempty"`
	QualityStructure []QualityItem     `json:"qualityStructure,omitempty"`
	Behavior         *SyncBehavior     `json:"behavior,omitempty"`
	Overrides        *SyncOverrides    `json:"overrides,omitempty"`
	Description      string            `json:"description,omitempty"`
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
			SelectedCFs:      UniqueIDs(rule.SelectedCFs),
			ExcludedCFs:      UniqueIDs(rule.ExcludedCFs),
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

// AddRuleFormatNames fills Rule.FormatNames with the name of every format id
// the rule lists (turned on, turned off, or given a score). Ids with no known
// name are left out.
func AddRuleFormatNames(exp *SyncRuleExport, name func(id string) (string, bool)) {
	if exp == nil || name == nil {
		return
	}
	names := map[string]string{}
	add := func(id string) {
		if _, done := names[id]; done {
			return
		}
		if n, ok := name(id); ok && strings.TrimSpace(n) != "" {
			names[id] = n
		}
	}
	for _, id := range exp.Rule.SelectedCFs {
		add(id)
	}
	for _, id := range exp.Rule.ExcludedCFs {
		add(id)
	}
	for id := range exp.Rule.ScoreOverrides {
		add(id)
	}
	if len(names) > 0 {
		exp.Rule.FormatNames = names
	}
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

// UniqueIDs returns ids with repeats removed, keeping the first of each
// in order. A rule's format lists are sets (sync takes their union), so a
// repeat changes nothing; this only keeps stored rules and shared files
// tidy. It returns a new slice and never changes ids; nil stays nil.
func UniqueIDs(ids []string) []string {
	if ids == nil {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
