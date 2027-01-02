package core

import (
	"fmt"
	"regexp"
	"sort"
)

// BuilderData is what the Profile Builder keeps about a profile on top of
// what sync reads. Sync never looks at it: FormatItems on the profile stays
// the one list of formats that are on, with their scores. The builder block
// only says how those formats are meant to sit in the guide (formatItems or
// a cf-group, required or optional, on by default) and carries the guide
// fields a TRaSH-Guides export needs.
type BuilderData struct {
	// StartedFrom records what the profile was built from: "trash:<id>",
	// "imported:<id>", "rule:<id>", "arr:<instance>:<id>", "file" or "".
	StartedFrom string `json:"startedFrom,omitempty"`
	// UpdateOf is the guide trash_id when the profile was saved as a change
	// to an existing TRaSH-Guides profile rather than as a new one.
	UpdateOf string `json:"updateOf,omitempty"`
	// QualityPresetID is the quality preset the qualities came from, if any.
	QualityPresetID string `json:"qualityPresetId,omitempty"`
	// Roles holds each format's place in the guide, keyed by format id.
	// A format can have a role without being on (an optional format that
	// is off by default still belongs to its group).
	Roles map[string]CFRole `json:"roles,omitempty"`
	// Groups holds the cf-groups this profile takes part in, keyed by the
	// group's trash_id.
	Groups map[string]GroupRole `json:"groups,omitempty"`
	// FormatItemsOrder is the order formatItems are written in on export,
	// as format ids. Formats missing from it go last.
	FormatItemsOrder []string `json:"formatItemsOrder,omitempty"`
	// Guide holds the TRaSH-Guides fields of the profile itself.
	Guide *GuideMeta `json:"guide,omitempty"`
}

// Role values for CFRole.Role.
const (
	BuilderRoleFormatItem = "formatItem"
	BuilderRoleGroup      = "group"
)

// CFRole is one format's place in the guide.
type CFRole struct {
	Role     string `json:"role"`            // BuilderRoleFormatItem or BuilderRoleGroup
	Group    string `json:"group,omitempty"` // cf-group trash_id when Role is BuilderRoleGroup
	Required bool   `json:"required,omitempty"`
	Default  bool   `json:"default,omitempty"` // on by default (optional formats)
	// Edited marks Required and Default as set by hand in the builder. Only
	// then does the export write them into the group file; otherwise the
	// group file is left as it is, so a guide change made after the profile
	// was saved is not undone.
	Edited bool `json:"edited,omitempty"`
}

// GroupRole is one cf-group's place in the profile.
type GroupRole struct {
	Included bool `json:"included"`
	Default  bool `json:"default,omitempty"` // group on by default
	// Edited marks Default as set by hand; see CFRole.Edited.
	Edited bool `json:"edited,omitempty"`
}

// GuideMeta holds the fields of the TRaSH-Guides profile file that are not
// settings clonarr syncs.
type GuideMeta struct {
	TrashID           string            `json:"trashId,omitempty"`
	IDLocked          bool              `json:"idLocked,omitempty"` // keep TrashID when the name changes
	Description       string            `json:"description,omitempty"`
	URL               string            `json:"url,omitempty"`
	Group             int               `json:"group,omitempty"`
	ScoreSet          string            `json:"scoreSet,omitempty"` // trash_score_set written to the file
	QualityDefinition map[string]string `json:"qualityDefinition,omitempty"`
	Slug              string            `json:"slug,omitempty"`         // file name without .json
	DisplayGroup      string            `json:"displayGroup,omitempty"` // groups.json group name
	Visible           string            `json:"visible,omitempty"`      // "private" hides the profile in the guide
}

var trashIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Caps on what a builder block may hold, so a bad request cannot store
// something huge. The guide has a few hundred formats per app.
const (
	builderMaxRoles  = 2000
	builderMaxGroups = 500
)

// ValidateBuilder checks a profile's builder block. A profile without one
// passes. Format and group ids are not checked against the guide here: a
// role may name a format the guide has since dropped, and the export is
// where that gets reported.
func ValidateBuilder(p *ImportedProfile) error {
	b := p.Builder
	if b == nil {
		return nil
	}
	if len(b.Roles) > builderMaxRoles {
		return fmt.Errorf("too many format roles (%d, at most %d)", len(b.Roles), builderMaxRoles)
	}
	if len(b.Groups) > builderMaxGroups {
		return fmt.Errorf("too many groups (%d, at most %d)", len(b.Groups), builderMaxGroups)
	}
	if len(b.FormatItemsOrder) > builderMaxRoles {
		return fmt.Errorf("formatItems order is too long")
	}
	for id, r := range b.Roles {
		if id == "" {
			return fmt.Errorf("a format role has no format id")
		}
		switch r.Role {
		case BuilderRoleFormatItem:
			if r.Group != "" || r.Required || r.Default || r.Edited {
				return fmt.Errorf("format %s is in formatItems and cannot also have group settings", id)
			}
		case BuilderRoleGroup:
			if r.Group == "" {
				return fmt.Errorf("format %s is in a group but names no group", id)
			}
		default:
			return fmt.Errorf("format %s has an unknown role %q", id, r.Role)
		}
	}
	for id := range b.Groups {
		if id == "" {
			return fmt.Errorf("a group has no trash_id")
		}
	}
	if g := b.Guide; g != nil {
		if g.TrashID != "" && !trashIDPattern.MatchString(g.TrashID) {
			return fmt.Errorf("trash_id must be 32 lowercase hex characters")
		}
		if g.Slug != "" && !guideSlugPattern.MatchString(g.Slug) {
			return fmt.Errorf("the guide file name can only hold lowercase letters, digits and single hyphens")
		}
		if g.ScoreSet != "" && !scoreSetPattern.MatchString(g.ScoreSet) {
			return fmt.Errorf("the score set name can only hold lowercase letters, digits and single hyphens")
		}
		if b.UpdateOf != "" && !trashIDPattern.MatchString(b.UpdateOf) {
			return fmt.Errorf("the profile it updates must be a 32 character trash_id")
		}
	}
	if p.Cutoff != "" && len(p.Qualities) > 0 && !cutoffAllowed(p.Cutoff, p.Qualities) {
		return fmt.Errorf("cutoff %q is not an allowed quality in this profile", p.Cutoff)
	}
	return nil
}

// cutoffAllowed reports whether name is an allowed quality or an allowed
// quality group in items, the only kinds Radarr and Sonarr accept as cutoff.
func cutoffAllowed(name string, items []QualityItem) bool {
	for _, q := range items {
		if q.Name == name && q.Allowed {
			return true
		}
	}
	return false
}

// MergeProfileUpdate returns the profile to store when a builder save
// replaces existing. Fields the builder never edits keep their stored
// values: its id and app, when it was imported, and the Recyclarr import
// settings. A save without a builder block keeps the stored block, so an
// older page that does not know the block cannot wipe it.
func MergeProfileUpdate(existing, incoming ImportedProfile) ImportedProfile {
	out := incoming
	out.ID = existing.ID
	out.AppType = existing.AppType
	// Source comes from the save when it says one: the builder marks a
	// profile it has saved as "custom", and an imported profile it edits
	// becomes one of its own. A save that says nothing keeps the stored one.
	if out.Source == "" {
		out.Source = existing.Source
	}
	out.ImportedAt = existing.ImportedAt
	out.QualityType = existing.QualityType
	out.ResetUnmatchedScores = existing.ResetUnmatchedScores
	out.ResetExcept = existing.ResetExcept
	if out.Builder == nil {
		out.Builder = existing.Builder
	}
	return out
}

// BuilderFromLegacy builds a builder block from the fields the old Profile
// Builder saved (formatItemCFs, enabledGroups, cfStateOverrides, ...). It is
// used when a profile saved by the old builder is opened and has no block
// yet; the stored file is not changed until the profile is saved again.
// ad may be nil; then group membership of formats cannot be worked out and
// only formatItems roles and group choices carry over.
func BuilderFromLegacy(p *ImportedProfile, ad *AppData) *BuilderData {
	b := &BuilderData{
		Roles:  map[string]CFRole{},
		Groups: map[string]GroupRole{},
	}
	if p.TrashProfileID != "" {
		b.StartedFrom = "trash:" + p.TrashProfileID
	}

	groupByID := map[string]*TrashCFGroup{}
	if ad != nil {
		for _, g := range ad.CFGroups {
			groupByID[g.TrashID] = g
		}
	}

	enabled := make([]string, 0, len(p.EnabledGroups))
	for gid, on := range p.EnabledGroups {
		if on {
			enabled = append(enabled, gid)
		}
	}
	sort.Strings(enabled)
	for _, gid := range enabled {
		gr := GroupRole{Included: true}
		if g := groupByID[gid]; g != nil {
			gr.Default = g.Default == "true"
		}
		b.Groups[gid] = gr
	}

	required := map[string]bool{}
	for _, id := range p.RequiredCFs {
		required[id] = true
	}
	defaultOn := map[string]bool{}
	for _, id := range p.DefaultOnCFs {
		defaultOn[id] = true
	}

	for id, on := range p.FormatItemCFs {
		if on {
			b.Roles[id] = CFRole{Role: BuilderRoleFormatItem}
		}
	}

	// Every other format of an included group gets the group role, with
	// required/optional from the old override, else the profile's own list,
	// else the guide's setting.
	for _, gid := range enabled {
		g := groupByID[gid]
		if g == nil {
			continue
		}
		for _, e := range g.CustomFormats {
			if _, done := b.Roles[e.TrashID]; done {
				continue
			}
			r := CFRole{Role: BuilderRoleGroup, Group: gid, Required: e.Required}
			switch p.CfStateOverrides[e.TrashID] {
			case "required":
				r.Required = true
			case "optional":
				r.Required = false
			default:
				if required[e.TrashID] {
					r.Required = true
				}
			}
			if !r.Required {
				r.Default = defaultOn[e.TrashID] || (e.Default != nil && *e.Default)
			}
			b.Roles[e.TrashID] = r
		}
	}

	// A profile format the old builder kept outside any included group can
	// only have been a formatItem.
	for id := range p.FormatItems {
		if _, done := b.Roles[id]; !done {
			b.Roles[id] = CFRole{Role: BuilderRoleFormatItem}
		}
	}

	if p.TrashDescription != "" || p.GroupNum != 0 {
		b.Guide = &GuideMeta{Description: p.TrashDescription, Group: p.GroupNum}
	}
	if len(b.Roles) == 0 {
		b.Roles = nil
	}
	if len(b.Groups) == 0 {
		b.Groups = nil
	}
	return b
}

// BuilderStartFromTrash returns a builder profile that starts from a
// TRaSH-Guides profile: its settings and qualities, the formats it syncs
// by default with the scores of its score set, and the guide roles of
// every format in its formatItems and in the cf-groups that include it.
// The result is a new profile: it has no id, and the TRaSH profile is only
// recorded as where it started (its guide trash_id is not copied, a copy
// saved to the guide needs its own).
func BuilderStartFromTrash(ad *AppData, appType, trashID string) (ImportedProfile, error) {
	if ad == nil {
		return ImportedProfile{}, fmt.Errorf("no TRaSH-Guides data for %s", appType)
	}
	var tp *TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == trashID {
			tp = p
			break
		}
	}
	if tp == nil {
		return ImportedProfile{}, fmt.Errorf("TRaSH profile %s not found", trashID)
	}
	scoreSet := tp.TrashScoreSet

	b := &BuilderData{
		StartedFrom: "trash:" + trashID,
		Roles:       map[string]CFRole{},
		Groups:      map[string]GroupRole{},
	}
	// Formats the profile lists itself are formatItems, also the few that
	// TRaSH lists in a group as well: they always sync.
	for _, id := range tp.FormatItems {
		b.Roles[id] = CFRole{Role: BuilderRoleFormatItem}
	}
	for _, g := range ad.CFGroups {
		if !groupIncludes(g, trashID) {
			continue
		}
		b.Groups[g.TrashID] = GroupRole{Included: true, Default: g.Default == "true"}
		for _, e := range g.CustomFormats {
			if _, done := b.Roles[e.TrashID]; done {
				continue
			}
			r := CFRole{Role: BuilderRoleGroup, Group: g.TrashID, Required: e.Required}
			if !e.Required {
				r.Default = e.Default != nil && *e.Default
			}
			b.Roles[e.TrashID] = r
		}
	}
	order := make([]string, 0, len(tp.FormatItemsOrder))
	for _, name := range tp.FormatItemsOrder {
		if id, ok := tp.FormatItems[name]; ok {
			order = append(order, id)
		}
	}
	b.FormatItemsOrder = order
	// The guide fields a copy keeps: not the trash_id or the file name,
	// which belong to the guide's own profile.
	var qd map[string]string
	if len(tp.TrashQualityDefinition) > 0 {
		qd = make(map[string]string, len(tp.TrashQualityDefinition))
		for k, v := range tp.TrashQualityDefinition {
			qd[k] = v
		}
	}
	b.Guide = &GuideMeta{
		Description:       tp.TrashDescription,
		URL:               tp.TrashURL,
		Group:             tp.Group,
		Visible:           tp.Visible,
		ScoreSet:          scoreSet,
		QualityDefinition: qd,
		DisplayGroup:      profileDisplayGroup(ad, tp.TrashID),
	}

	on := ComputeTrashDefaults(tp, ad)
	items := make(map[string]int, len(on))
	names := make(map[string]string, len(on))
	for id := range on {
		cf := ad.CustomFormats[id]
		if cf == nil {
			continue // the guide names a format it does not have; sync skips it too
		}
		items[id] = builderTrashScore(cf, scoreSet)
		names[id] = cf.Name
	}

	return ImportedProfile{
		Name:                  tp.Name,
		AppType:               appType,
		Source:                "custom",
		TrashProfileID:        trashID,
		ScoreSet:              scoreSet,
		UpgradeAllowed:        tp.UpgradeAllowed,
		Cutoff:                tp.Cutoff,
		CutoffScore:           tp.CutoffFormatScore,
		MinFormatScore:        tp.MinFormatScore,
		MinUpgradeFormatScore: tp.MinUpgradeFormatScore,
		Language:              tp.Language,
		Qualities:             append([]QualityItem(nil), tp.Items...),
		FormatItems:           items,
		FormatComments:        names,
		Builder:               b,
	}, nil
}

// BuilderStartFromProfile returns a stored imported or builder profile as a
// builder profile. A profile without a builder block gets one: from the old
// builder's fields when it has them, otherwise every format it syncs is a
// formatItem. The copy is what is edited; the stored profile is untouched
// until it is saved.
func BuilderStartFromProfile(ad *AppData, p ImportedProfile) ImportedProfile {
	out := p
	out.Qualities = append([]QualityItem(nil), p.Qualities...)
	out.FormatItems = make(map[string]int, len(p.FormatItems))
	for k, v := range p.FormatItems {
		out.FormatItems[k] = v
	}
	if p.Builder != nil {
		out.Builder = cloneBuilder(p.Builder)
		return out
	}
	out.Builder = BuilderFromLegacy(&p, ad)
	if p.Source != "custom" {
		// An imported profile: what it came from is the profile itself.
		out.Builder.StartedFrom = "imported:" + p.ID
	}
	return out
}

// BuilderStartBlank returns an empty builder profile for appType.
func BuilderStartBlank(appType string) ImportedProfile {
	return ImportedProfile{
		AppType:               appType,
		Source:                "custom",
		UpgradeAllowed:        true,
		MinUpgradeFormatScore: 1,
		FormatItems:           map[string]int{},
		Builder:               &BuilderData{},
	}
}

// BuilderOverlayTrashFile puts a TRaSH-Guides profile file's own values on
// start, a start made from the same profile in the local guide data (ad):
// settings, qualities (when the file has them), score set, and its
// formatItems in place of the guide's. Group formats stay as the local guide
// has them, scored with the file's score set. A format the guide lists as a
// profile format but the file does not goes back to its group, if a group
// that includes the profile has it, and stays on when the group would turn
// it on.
func BuilderOverlayTrashFile(ad *AppData, start ImportedProfile, f *ImportedProfile) ImportedProfile {
	start.Name = f.Name
	start.UpgradeAllowed = f.UpgradeAllowed
	start.CutoffScore = f.CutoffScore
	start.MinFormatScore = f.MinFormatScore
	start.MinUpgradeFormatScore = f.MinUpgradeFormatScore
	start.Language = f.Language
	if len(f.Qualities) > 0 {
		start.Qualities = cloneQualityItems(f.Qualities)
		start.Cutoff = f.Cutoff
	}
	start.ScoreSet = f.ScoreSet
	b := start.Builder
	if b == nil {
		b = &BuilderData{}
		start.Builder = b
	}
	if b.Roles == nil {
		b.Roles = map[string]CFRole{}
	}
	if start.FormatItems == nil {
		start.FormatItems = map[string]int{}
	}
	if start.FormatComments == nil {
		start.FormatComments = map[string]string{}
	}
	if b.Guide != nil {
		b.Guide.ScoreSet = f.ScoreSet
	}

	// The group, among those that include the profile, a format is in.
	profileID := start.TrashProfileID
	groupOf := func(id string) (*TrashCFGroup, *CFGroupEntry) {
		if ad == nil {
			return nil, nil
		}
		for _, g := range ad.CFGroups {
			if !groupIncludes(g, profileID) {
				continue
			}
			for i := range g.CustomFormats {
				if g.CustomFormats[i].TrashID == id {
					return g, &g.CustomFormats[i]
				}
			}
		}
		return nil, nil
	}
	score := func(id string) int {
		if ad != nil {
			if cf, ok := ad.CustomFormats[id]; ok {
				return builderTrashScore(cf, f.ScoreSet)
			}
		}
		return 0
	}

	for id, r := range b.Roles {
		if r.Role != BuilderRoleFormatItem {
			continue
		}
		if _, inFile := f.FormatItems[id]; inFile {
			continue
		}
		g, e := groupOf(id)
		if g == nil {
			delete(start.FormatItems, id)
			delete(start.FormatComments, id)
			delete(b.Roles, id)
			continue
		}
		nr := CFRole{Role: BuilderRoleGroup, Group: g.TrashID, Required: e.Required}
		if !e.Required {
			nr.Default = e.Default != nil && *e.Default
		}
		b.Roles[id] = nr
		if g.Default == "true" && (nr.Required || nr.Default) {
			start.FormatItems[id] = score(id)
		} else {
			delete(start.FormatItems, id)
		}
	}
	// Group formats: scores from the file's score set.
	for id := range start.FormatItems {
		if _, inFile := f.FormatItems[id]; !inFile {
			start.FormatItems[id] = score(id)
		}
	}
	for id, sc := range f.FormatItems {
		start.FormatItems[id] = sc
		if n := f.FormatComments[id]; n != "" {
			start.FormatComments[id] = n
		}
		b.Roles[id] = CFRole{Role: BuilderRoleFormatItem}
	}
	return start
}

// profileDisplayGroup is the groups.json group a guide profile is listed
// under, or "".
func profileDisplayGroup(ad *AppData, trashID string) string {
	for _, pg := range ad.ProfileGroups {
		for _, id := range pg.Profiles {
			if id == trashID {
				return pg.Name
			}
		}
	}
	return ""
}

func groupIncludes(g *TrashCFGroup, profileTrashID string) bool {
	for _, tid := range g.QualityProfiles.Include {
		if tid == profileTrashID {
			return true
		}
	}
	return false
}

// builderTrashScore is a format's score in scoreSet, falling back to the
// default set and then 0, the same order sync uses.
func builderTrashScore(cf *TrashCF, scoreSet string) int {
	if scoreSet != "" {
		if s, ok := cf.TrashScores[scoreSet]; ok {
			return s
		}
	}
	if s, ok := cf.TrashScores["default"]; ok {
		return s
	}
	return 0
}

func cloneBuilder(b *BuilderData) *BuilderData {
	if b == nil {
		return nil
	}
	out := *b
	if b.Roles != nil {
		out.Roles = make(map[string]CFRole, len(b.Roles))
		for k, v := range b.Roles {
			out.Roles[k] = v
		}
	}
	if b.Groups != nil {
		out.Groups = make(map[string]GroupRole, len(b.Groups))
		for k, v := range b.Groups {
			out.Groups[k] = v
		}
	}
	out.FormatItemsOrder = append([]string(nil), b.FormatItemsOrder...)
	if b.Guide != nil {
		g := *b.Guide
		if b.Guide.QualityDefinition != nil {
			g.QualityDefinition = make(map[string]string, len(b.Guide.QualityDefinition))
			for k, v := range b.Guide.QualityDefinition {
				g.QualityDefinition[k] = v
			}
		}
		out.Guide = &g
	}
	return &out
}

// BuilderStartFromResult returns a builder profile made from what a sync
// rule gives: ep is the rule's whole profile (base settings with the rule's
// changes, every format it syncs with its score). roles is the builder block
// of the profile the rule is built on, or nil; formats the rule adds that
// the base has no role for become formatItems. The rule itself is not
// changed and keeps following its base.
func BuilderStartFromResult(ep *ExportProfile, appType, scoreSet, baseTrashID, startedFrom string, roles *BuilderData) ImportedProfile {
	b := cloneBuilder(roles)
	if b == nil {
		b = &BuilderData{}
	}
	b.StartedFrom = startedFrom
	b.UpdateOf = ""
	if b.Guide != nil {
		b.Guide.TrashID = ""
	}
	if b.Roles == nil {
		b.Roles = map[string]CFRole{}
	}
	p := ImportedProfile{
		Name:                  ep.Name,
		AppType:               appType,
		Source:                "custom",
		TrashProfileID:        baseTrashID,
		ScoreSet:              scoreSet,
		UpgradeAllowed:        ep.UpgradeAllowed,
		Cutoff:                ep.Cutoff,
		CutoffScore:           ep.CutoffScore,
		MinFormatScore:        ep.MinFormatScore,
		MinUpgradeFormatScore: ep.MinUpgradeFormatScore,
		Language:              ep.Language,
		Qualities:             cloneQualityItems(ep.Qualities),
		FormatItems:           make(map[string]int, len(ep.FormatItems)),
		FormatComments:        make(map[string]string, len(ep.FormatItems)),
		Builder:               b,
	}
	for id, score := range ep.FormatItems {
		p.FormatItems[id] = score
		if n := ep.FormatNames[id]; n != "" {
			p.FormatComments[id] = n
		}
		if _, ok := b.Roles[id]; !ok {
			b.Roles[id] = CFRole{Role: BuilderRoleFormatItem}
		}
	}
	return p
}
