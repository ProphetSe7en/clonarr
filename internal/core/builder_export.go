package core

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Export for TRaSH-Guides: the files a maintainer drops into a fork of the
// guide to add a Profile Builder profile, or to change the guide profile it
// is an update of. A guide profile is spread over several files: the
// profile file, the scores in each format's file, the include lists of the
// cf-groups it is in, and groups.json. Existing files are edited in place
// so a pull request shows only what changed.

// TrashExportFile is one file of the export.
type TrashExportFile struct {
	Path    string `json:"path"`   // from the guide repo root
	Status  string `json:"status"` // "new" or "changed"
	What    string `json:"what"`   // what changes, in a few words
	Content string `json:"content"`
	Diff    string `json:"diff,omitempty"`
}

// TrashExportIssue is one line of the check report.
type TrashExportIssue struct {
	// Level is "error" (the export cannot be used as it is), "confirm"
	// (the export changes guide data other profiles use), "warning" or
	// "info".
	Level string `json:"level"`
	Text  string `json:"text"`
}

// TrashExport is the result of BuildTrashExport.
type TrashExport struct {
	Files    []TrashExportFile  `json:"files"`
	Issues   []TrashExportIssue `json:"issues"`
	Commit   string             `json:"commit,omitempty"`
	ScoreSet string             `json:"scoreSet"`
	Update   bool               `json:"update"` // an update of an existing guide profile
}

var (
	scoreSetPattern  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	guideSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	htmlTagPattern   = regexp.MustCompile(`<\s*/?\s*([a-zA-Z][a-zA-Z0-9]*)`)
)

// guideProfileKeys is the key order of a new profile file, the order most
// guide profiles use.
var guideProfileKeys = []string{
	"visible", "trash_id", "name", "trash_description", "trash_url",
	"trash_quality_definition", "group", "trash_score_set", "upgradeAllowed",
	"cutoff", "minFormatScore", "cutoffFormatScore", "minUpgradeFormatScore",
	"language", "items", "formatItems",
}

// GuideSlug makes a file name (without .json) from a profile name the way
// the guide names its files: "HD Bluray + WEB" -> "hd-bluray-web".
func GuideSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

type trashExporter struct {
	p      *ImportedProfile
	b      *BuilderData
	g      *GuideMeta
	ad     *AppData
	guide  fs.FS // docs/json/<app> of the guide
	root   string
	out    *TrashExport
	pid    string // trash_id written to the files
	set    string // score set, "default" for the default set
	onIDs  []string
	groups map[string]*TrashCFGroup
}

func (x *trashExporter) issue(level, format string, args ...any) {
	x.out.Issues = append(x.out.Issues, TrashExportIssue{Level: level, Text: fmt.Sprintf(format, args...)})
}

func (x *trashExporter) addFile(rel string, before, after []byte, what string) {
	if before != nil && string(before) == string(after) {
		return
	}
	f := TrashExportFile{Path: path.Join(x.root, rel), Status: "changed", What: what, Content: string(after)}
	if before == nil {
		f.Status = "new"
	} else {
		f.Diff = lineDiff(string(before), string(after))
	}
	x.out.Files = append(x.out.Files, f)
}

// indexByTrashID maps the trash_id of each JSON file in dir to its path.
func (x *trashExporter) indexByTrashID(dir string) map[string]string {
	out := map[string]string{}
	entries, err := fs.ReadDir(x.guide, dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		rel := path.Join(dir, e.Name())
		data, err := fs.ReadFile(x.guide, rel)
		if err != nil {
			continue
		}
		var head struct {
			TrashID string `json:"trash_id"`
		}
		if json.Unmarshal(data, &head) == nil && head.TrashID != "" {
			out[head.TrashID] = rel
		}
	}
	return out
}

// BuildTrashExport makes the TRaSH-Guides files for a Profile Builder
// profile. guide is the guide's docs/json/<app> folder; commit names the
// guide data it was made from.
func BuildTrashExport(p *ImportedProfile, ad *AppData, guide fs.FS, commit string) (*TrashExport, error) {
	if p == nil || p.Builder == nil || p.Builder.Guide == nil {
		return nil, fmt.Errorf("this profile has no TRaSH-Guides fields: open it in the Profile Builder with TRaSH-Guides fields on and save it")
	}
	if ad == nil || guide == nil {
		return nil, fmt.Errorf("no TRaSH-Guides data for %s", p.AppType)
	}
	x := &trashExporter{
		p: p, b: p.Builder, g: p.Builder.Guide, ad: ad, guide: guide,
		root:   path.Join("docs/json", p.AppType),
		out:    &TrashExport{Commit: commit, Files: []TrashExportFile{}, Issues: []TrashExportIssue{}},
		groups: map[string]*TrashCFGroup{},
	}
	for _, grp := range ad.CFGroups {
		x.groups[grp.TrashID] = grp
	}
	x.set = x.g.ScoreSet
	if x.set == "" {
		x.set = p.ScoreSet
	}
	if x.set == "" {
		x.set = "default"
	}
	x.out.ScoreSet = x.set
	x.pid = x.g.TrashID
	x.out.Update = x.b.UpdateOf != ""

	x.checkProfile()
	profileFile := x.profileFile()
	x.scores()
	x.groupIncludes(profileFile)
	x.displayGroup(profileFile)
	x.checkGroupsAndConflicts()
	if commit != "" {
		short := commit
		if len(short) > 12 {
			short = short[:12]
		}
		x.issue("info", "Made from TRaSH-Guides data at commit %s. Update your fork to the same commit or newer before you copy the files in.", short)
	}
	return x.out, nil
}

// checkProfile checks the profile's own fields and splits its formats.
func (x *trashExporter) checkProfile() {
	p, g, b := x.p, x.g, x.b
	if strings.TrimSpace(p.Name) == "" {
		x.issue("error", "The profile has no name.")
	}
	switch {
	case x.pid == "":
		x.issue("error", "The profile has no trash_id. Turn on the TRaSH-Guides fields in the builder and save.")
	case !trashIDPattern.MatchString(x.pid):
		x.issue("error", "trash_id %q is not 32 lowercase hex characters.", x.pid)
	}
	if b.UpdateOf != "" {
		if x.pid != b.UpdateOf {
			x.issue("error", "The profile is an update of guide profile %s but its trash_id is %s. An update keeps the guide profile's trash_id.", b.UpdateOf, x.pid)
		}
		if x.guideProfile(b.UpdateOf) == nil {
			x.issue("error", "The guide profile this updates (%s) is not in the TRaSH-Guides data here.", b.UpdateOf)
		}
	} else if tp := x.guideProfile(x.pid); tp != nil && x.pid != "" {
		x.issue("error", "trash_id %s is already used by guide profile %q. Give the profile another name (the trash_id follows it) or mark it as an update of that profile.", x.pid, tp.Name)
	}
	for _, tp := range x.ad.Profiles {
		if tp.TrashID != x.pid && tp.TrashID != b.UpdateOf && strings.EqualFold(tp.Name, p.Name) {
			x.issue("error", "Guide profile %q already has this name.", tp.Name)
		}
	}
	switch {
	case g.Group == 0:
		x.issue("error", "The profile has no group number.")
	case g.Group < 1 || g.Group > 99:
		x.issue("error", "Group number %d is outside 1 to 99.", g.Group)
	case !(g.Group <= 9 || (g.Group >= 11 && g.Group <= 19) || (g.Group >= 21 && g.Group <= 29) || (g.Group >= 81 && g.Group <= 89) || g.Group >= 91):
		x.issue("warning", "Group number %d is not in a range the guide uses (1-9 English, 11-19 German, 21-29 French, 81-89 Anime, 91-99 SQP and restricted).", g.Group)
	}
	if len(p.Qualities) == 0 {
		x.issue("error", "The profile has no qualities.")
	} else if !cutoffAllowed(p.Cutoff, p.Qualities) {
		x.issue("error", "Upgrade until %q is not an allowed quality.", p.Cutoff)
	}
	if x.set != "default" && !scoreSetPattern.MatchString(x.set) {
		x.issue("error", "Score set name %q can only hold lowercase letters, digits and single hyphens.", x.set)
	}
	if p.AppType == "sonarr" && len(g.QualityDefinition) == 0 {
		x.issue("warning", "Every Sonarr guide profile names a quality definition (quality sizes). This one names none.")
	}
	for _, id := range g.QualityDefinition {
		found := false
		for _, qs := range x.ad.QualitySizes {
			if qs.TrashID == id {
				found = true
			}
		}
		if !found {
			x.issue("error", "The quality definition %s is not in the TRaSH-Guides data.", id)
		}
	}
	for _, m := range htmlTagPattern.FindAllStringSubmatch(g.Description, -1) {
		if t := strings.ToLower(m[1]); t != "b" && t != "br" && t != "a" {
			x.issue("warning", "The description uses <%s>. Guide descriptions use <b>, <br> and <a href> only.", m[1])
			break
		}
	}

	var customs []string
	ids := make([]string, 0, len(p.FormatItems))
	for id := range p.FormatItems {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if x.ad.CustomFormats[id] == nil {
			name := p.FormatComments[id]
			if name == "" {
				name = id
			}
			customs = append(customs, name)
			continue
		}
		if r := x.roleOf(id); r.Role == BuilderRoleGroup && !x.b.Groups[r.Group].Included {
			x.issue("error", "%s is on, but its group is not in the profile, so the guide profile would not have it. Move it to the profile's formats or include its group.", x.ad.CustomFormats[id].Name)
			continue
		}
		x.onIDs = append(x.onIDs, id)
	}
	if len(customs) > 0 {
		x.issue("error", "Formats that are not TRaSH-Guides formats cannot go in a guide profile: %s. Turn them off, or make them guide formats first.", strings.Join(customs, ", "))
	}
}

func (x *trashExporter) guideProfile(id string) *TrashQualityProfile {
	if id == "" {
		return nil
	}
	for _, tp := range x.ad.Profiles {
		if tp.TrashID == id {
			return tp
		}
	}
	return nil
}

func (x *trashExporter) roleOf(id string) CFRole {
	if r, ok := x.b.Roles[id]; ok {
		return r
	}
	return CFRole{Role: BuilderRoleFormatItem}
}

// formatItems lists the formats the profile file names itself, in the
// builder's order, the rest by name.
func (x *trashExporter) formatItems() (names, ids []string) {
	in := map[string]bool{}
	for _, id := range x.onIDs {
		r := x.roleOf(id)
		if r.Role == BuilderRoleGroup {
			continue
		}
		in[id] = true
	}
	for _, id := range x.b.FormatItemsOrder {
		if in[id] {
			ids = append(ids, id)
			delete(in, id)
		}
	}
	rest := make([]string, 0, len(in))
	for id := range in {
		rest = append(rest, id)
	}
	sort.Slice(rest, func(i, j int) bool {
		return strings.ToLower(x.ad.CustomFormats[rest[i]].Name) < strings.ToLower(x.ad.CustomFormats[rest[j]].Name)
	})
	ids = append(ids, rest...)
	for _, id := range ids {
		names = append(names, x.ad.CustomFormats[id].Name)
	}
	return names, ids
}

// profileValues returns the profile file's values by key, each written for
// a top-level member.
func (x *trashExporter) profileValues() map[string][]byte {
	p, g := x.p, x.g
	v := map[string][]byte{}
	if g.Visible != "" {
		v["visible"] = guideString(g.Visible)
	}
	v["trash_id"] = guideString(x.pid)
	v["name"] = guideString(p.Name)
	if g.Description != "" {
		v["trash_description"] = guideString(g.Description)
	}
	if g.URL != "" {
		v["trash_url"] = guideString(g.URL)
	}
	if len(g.QualityDefinition) > 0 {
		keys := make([]string, 0, len(g.QualityDefinition))
		for k := range g.QualityDefinition {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		vals := make([]string, len(keys))
		for i, k := range keys {
			vals[i] = g.QualityDefinition[k]
		}
		v["trash_quality_definition"] = guideInlinePairs(keys, vals)
	}
	v["group"] = guideValue(g.Group)
	if x.set != "default" {
		v["trash_score_set"] = guideString(x.set)
	}
	v["upgradeAllowed"] = guideValue(p.UpgradeAllowed)
	v["cutoff"] = guideString(p.Cutoff)
	v["minFormatScore"] = guideValue(p.MinFormatScore)
	v["cutoffFormatScore"] = guideValue(p.CutoffScore)
	v["minUpgradeFormatScore"] = guideValue(p.MinUpgradeFormatScore)
	if p.AppType == "radarr" {
		lang := p.Language
		if lang == "" {
			lang = "Original"
		}
		v["language"] = guideString(lang)
	}
	v["items"] = guideQualityItems(p.Qualities, "  ")
	names, ids := x.formatItems()
	v["formatItems"] = guideStringPairs(names, ids, "  ")
	return v
}

// profileFile writes the profile file and returns its path in the guide
// folder (quality-profiles/<slug>.json).
func (x *trashExporter) profileFile() string {
	values := x.profileValues()
	index := x.indexByTrashID("quality-profiles")
	var rel string
	var before []byte
	if x.b.UpdateOf != "" {
		rel = index[x.b.UpdateOf]
		if rel != "" {
			before, _ = fs.ReadFile(x.guide, rel)
		}
		if slug := x.g.Slug; slug != "" && rel != "" && slug != strings.TrimSuffix(path.Base(rel), ".json") {
			x.issue("info", "The guide file keeps its name %s. Renaming a guide file is left to the maintainers.", path.Base(rel))
		}
	}
	if rel == "" {
		slug := x.g.Slug
		if slug == "" {
			slug = GuideSlug(x.p.Name)
		}
		if !guideSlugPattern.MatchString(slug) {
			x.issue("error", "File name %q can only hold lowercase letters, digits and single hyphens.", slug)
			slug = GuideSlug(slug)
			if slug == "" {
				slug = "profile"
			}
		}
		rel = path.Join("quality-profiles", slug+".json")
		if owner, ok := ownerOf(index, rel); ok && owner != x.pid {
			x.issue("error", "The file %s already holds guide profile %s. Pick another file name.", path.Base(rel), owner)
		}
	}
	var after []byte
	if before == nil {
		keys := []string{}
		vals := [][]byte{}
		for _, k := range guideProfileKeys {
			if val, ok := values[k]; ok {
				keys = append(keys, k)
				vals = append(vals, val)
			}
		}
		after = append(writeObjectMembers(keys, vals, ""), '\n')
	} else {
		var err error
		after, err = editTopLevel(before, values, guideProfileKeys)
		if err != nil {
			x.issue("error", "Could not read %s: %v", rel, err)
			return rel
		}
	}
	what := "the new profile"
	if before != nil {
		what = "the profile"
	}
	x.addFile(rel, before, after, what)
	return rel
}

func ownerOf(index map[string]string, rel string) (string, bool) {
	for id, r := range index {
		if r == rel {
			return id, true
		}
	}
	return "", false
}

// editTopLevel sets a file's top-level members to values, keeping the
// text of every member whose value does not change and the file's own key
// order. Keys not in values are removed; new keys go after the key that
// comes before them in order.
func editTopLevel(data []byte, values map[string][]byte, order []string) ([]byte, error) {
	out := data
	// Change and remove, one at a time from the end so offsets hold.
	members, end, err := objectMembers(out, 0)
	if err != nil {
		return nil, err
	}
	for i := len(members) - 1; i >= 0; i-- {
		m := members[i]
		val, ok := values[m.Key]
		switch {
		case !ok:
			out = removeMember(out, members, i, 0, end)
		case !sameGuideJSON(out[m.ValStart:m.ValEnd], val):
			out = setMemberValue(out, m, val)
		default:
			continue
		}
		if members, end, err = objectMembers(out, 0); err != nil {
			return nil, err
		}
		if i > len(members) {
			i = len(members)
		}
	}
	// Add keys the file does not have.
	for k, key := range order {
		val, ok := values[key]
		if !ok {
			continue
		}
		members, _, err = objectMembers(out, 0)
		if err != nil {
			return nil, err
		}
		if findMember(members, key) >= 0 {
			continue
		}
		after := -1
		for j := k - 1; j >= 0 && after < 0; j-- {
			after = findMember(members, order[j])
		}
		if len(members) == 0 {
			out = append(writeObjectMembers([]string{key}, [][]byte{val}, ""), '\n')
			continue
		}
		out = insertMember(out, members, after, key, val)
	}
	return out, nil
}

// scores writes trash_scores.<set> into each format file whose score in
// the set differs from the profile's score.
func (x *trashExporter) scores() {
	type change struct {
		name     string
		old, new int
	}
	var changes []change
	newSet := true
	for _, cf := range x.ad.CustomFormats {
		if _, ok := cf.TrashScores[x.set]; ok {
			newSet = false
			break
		}
	}
	// Formats that are on get the profile's score. Formats that are off in a
	// group the profile is in keep the score the builder shows for them (from
	// the profile's own score set), so a guide user who turns one on gets
	// what the maintainer saw.
	baseSet := x.p.ScoreSet
	if baseSet == "" {
		baseSet = "default"
	}
	wants := map[string]int{}
	for _, id := range x.onIDs {
		wants[id] = x.p.FormatItems[id]
	}
	if baseSet != x.set {
		for id, r := range x.b.Roles {
			cf := x.ad.CustomFormats[id]
			if _, on := x.p.FormatItems[id]; on || cf == nil || r.Role != BuilderRoleGroup || !x.b.Groups[r.Group].Included {
				continue
			}
			wants[id] = builderTrashScore(cf, baseSet)
		}
	}
	ids := make([]string, 0, len(wants))
	for id := range wants {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	affected := map[string]bool{}
	for _, id := range ids {
		cf := x.ad.CustomFormats[id]
		want := wants[id]
		cur, explicit := cf.TrashScores[x.set]
		if !explicit {
			cur = cf.TrashScores["default"]
		}
		if cur == want {
			continue
		}
		if x.set == "default" && want == 0 {
			x.issue("error", "%s would get default score 0, which the guide does not allow. Use a score set for this profile.", cf.Name)
			continue
		}
		rel := path.Join("cf", cf.JSONSlug+".json")
		before, err := fs.ReadFile(x.guide, rel)
		if err != nil {
			x.issue("error", "Could not read the file for %s (%s).", cf.Name, rel)
			continue
		}
		def, hasDef := cf.TrashScores["default"]
		remove := x.set != "default" && explicit && hasDef && def == want
		after, err := editTrashScore(before, x.set, want, remove)
		if err != nil {
			x.issue("error", "Could not change %s: %v", rel, err)
			continue
		}
		what := fmt.Sprintf("%s: score %d in %s (was %d)", cf.Name, want, x.set, cur)
		if remove {
			what = fmt.Sprintf("%s: %s follows default %d (was %d)", cf.Name, x.set, want, cur)
		}
		x.addFile(rel, before, after, what)
		changes = append(changes, change{cf.Name, cur, want})
		for _, tp := range x.scoreUsers(id) {
			affected[tp] = true
		}
	}
	if len(changes) == 0 {
		return
	}
	users := make([]string, 0, len(affected))
	for name := range affected {
		users = append(users, name)
	}
	sort.Strings(users)
	parts := make([]string, 0, len(changes))
	for _, c := range changes {
		parts = append(parts, fmt.Sprintf("%s %d -> %d", c.name, c.old, c.new))
	}
	switch {
	case len(users) > 0:
		x.issue("confirm", "These score changes in set %s also reach other guide profiles that use these formats: %s. Changes: %s. Pick a new score set name in the builder if they should not.", x.set, strings.Join(users, ", "), strings.Join(parts, "; "))
	case newSet:
		x.issue("info", "New score set %s: %d formats get a score in it.", x.set, len(changes))
	default:
		x.issue("info", "Scores in set %s: %s.", x.set, strings.Join(parts, "; "))
	}
}

// scoreUsers names the other guide profiles whose score for format id
// changes when the export writes it into x.set: profiles on that set, and
// when x.set is default, profiles on a set with no score of its own for the
// format. Only profiles that use the format count.
func (x *trashExporter) scoreUsers(id string) []string {
	cf := x.ad.CustomFormats[id]
	var out []string
	for _, tp := range x.ad.Profiles {
		if tp.TrashID == x.b.UpdateOf || tp.TrashID == x.pid {
			continue
		}
		set := tp.TrashScoreSet
		if set == "" {
			set = "default"
		}
		if set != x.set {
			if x.set != "default" {
				continue
			}
			if _, own := cf.TrashScores[set]; own {
				continue
			}
		}
		if profileUsesFormat(x.ad, tp, id) {
			out = append(out, tp.Name)
		}
	}
	return out
}

// profileUsesFormat reports whether a guide profile lists a format itself
// or through a cf-group that includes it.
func profileUsesFormat(ad *AppData, tp *TrashQualityProfile, id string) bool {
	for _, fid := range tp.FormatItems {
		if fid == id {
			return true
		}
	}
	for _, g := range ad.CFGroups {
		if !groupIncludes(g, tp.TrashID) {
			continue
		}
		for _, e := range g.CustomFormats {
			if e.TrashID == id {
				return true
			}
		}
	}
	return false
}

// editTrashScore sets (or removes) trash_scores.<set> in a format file.
func editTrashScore(data []byte, set string, score int, remove bool) ([]byte, error) {
	members, end, err := objectMembers(data, 0)
	if err != nil {
		return nil, err
	}
	ti := findMember(members, "trash_scores")
	if ti < 0 {
		if remove {
			return data, nil
		}
		after := findMember(members, "trash_id")
		ind := lineIndent(data, members[0].KeyStart)
		val := writeObjectMembers([]string{set}, [][]byte{guideValue(score)}, ind)
		return insertMember(data, members, after, "trash_scores", val), nil
	}
	ts := members[ti]
	scores, tsEnd, err := objectMembers(data, ts.ValStart)
	if err != nil {
		return nil, err
	}
	si := findMember(scores, set)
	switch {
	case remove && si < 0:
		return data, nil
	case remove && len(scores) == 1:
		return removeMember(data, members, ti, 0, end), nil
	case remove:
		return removeMember(data, scores, si, ts.ValStart, tsEnd), nil
	case si >= 0:
		return setMemberValue(data, scores[si], guideValue(score)), nil
	case len(scores) == 0:
		ind := lineIndent(data, ts.KeyStart)
		return setMemberValue(data, ts, writeObjectMembers([]string{set}, [][]byte{guideValue(score)}, ind)), nil
	default:
		return insertMember(data, scores, len(scores)-1, set, guideValue(score)), nil
	}
}

// groupIncludes adds the profile to the include list of each group it is
// in, and takes it out of groups it left.
func (x *trashExporter) groupIncludes(profileFile string) {
	index := x.indexByTrashID("cf-groups")
	missing := []string{}
	for id, gr := range x.b.Groups {
		if gr.Included && x.groups[id] == nil {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	for _, id := range missing {
		x.issue("warning", "Group %s is not in the TRaSH-Guides data. Make it in the CF Group Builder and add it to the guide first.", id)
	}
	for _, grp := range x.ad.CFGroups {
		want := x.b.Groups[grp.TrashID].Included
		has := groupIncludes(grp, x.pid)
		if !want && !has {
			continue
		}
		rel := index[grp.TrashID]
		if rel == "" {
			x.issue("error", "Could not find the file for group %s.", grp.Name)
			continue
		}
		before, err := fs.ReadFile(x.guide, rel)
		if err != nil {
			x.issue("error", "Could not read %s.", rel)
			continue
		}
		if want {
			if other, ok := grp.QualityProfiles.Include[x.p.Name]; ok && other != x.pid {
				x.issue("error", "Group %s already includes another profile named %q.", grp.Name, x.p.Name)
				continue
			}
		}
		after, err := editInclude(before, x.p.Name, x.pid, want)
		if err != nil {
			x.issue("error", "Could not change %s: %v", rel, err)
			continue
		}
		what := "the profile added to " + grp.Name
		if !want {
			what = "the profile taken out of " + grp.Name
		} else if has {
			what = "the profile's name in " + grp.Name
		}
		x.addFile(rel, before, after, what)
	}
}

// editInclude puts name: id in a group file's quality_profiles.include, or
// takes id out when want is false. An entry for id under another name is
// renamed.
func editInclude(data []byte, name, id string, want bool) ([]byte, error) {
	members, _, err := objectMembers(data, 0)
	if err != nil {
		return nil, err
	}
	qi := findMember(members, "quality_profiles")
	if qi < 0 {
		if !want {
			return data, nil
		}
		ind := lineIndent(data, members[0].KeyStart)
		inc := guideStringPairs([]string{name}, []string{id}, ind+"  ")
		qp := writeObjectMembers([]string{"include"}, [][]byte{inc}, ind)
		return insertMember(data, members, len(members)-1, "quality_profiles", qp), nil
	}
	qp := members[qi]
	qm, _, err := objectMembers(data, qp.ValStart)
	if err != nil {
		return nil, err
	}
	ii := findMember(qm, "include")
	if ii < 0 {
		if !want {
			return data, nil
		}
		ind := lineIndent(data, members[qi].KeyStart) + "  "
		inc := guideStringPairs([]string{name}, []string{id}, ind)
		if len(qm) == 0 {
			return setMemberValue(data, qp, writeObjectMembers([]string{"include"}, [][]byte{inc}, lineIndent(data, qp.KeyStart))), nil
		}
		return insertMember(data, qm, len(qm)-1, "include", inc), nil
	}
	out := data
	for {
		qm, _, err = objectMembers(out, qp.ValStart)
		if err != nil {
			return nil, err
		}
		inc := qm[findMember(qm, "include")]
		entries, incEnd, err := objectMembers(out, inc.ValStart)
		if err != nil {
			return nil, err
		}
		at := -1
		for i, e := range entries {
			var v string
			if json.Unmarshal(out[e.ValStart:e.ValEnd], &v) == nil && v == id {
				at = i
				break
			}
		}
		switch {
		case want && at >= 0 && entries[at].Key == name:
			return out, nil
		case want && at >= 0:
			// Same profile under its old name: rename in place.
			e := entries[at]
			out = splice(out, e.KeyStart, e.ValStart, append(guideString(name), ": "...))
			return out, nil
		case want && len(entries) == 0:
			ind := lineIndent(out, inc.KeyStart)
			return setMemberValue(out, inc, guideStringPairs([]string{name}, []string{id}, ind)), nil
		case want:
			return insertMember(out, entries, len(entries)-1, name, guideString(id)), nil
		case at >= 0:
			out = removeMember(out, entries, at, inc.ValStart, incEnd)
			// Loop: the profile could be listed twice.
		default:
			return out, nil
		}
	}
}

// displayGroup lists the profile in groups.json under its display group.
func (x *trashExporter) displayGroup(profileFile string) {
	dg := strings.TrimSpace(x.g.DisplayGroup)
	if dg == "" {
		x.issue("warning", "Pick where the profile is listed in the guide (Listed under). Without it, groups.json is left as it is.")
		return
	}
	slug := strings.TrimSuffix(path.Base(profileFile), ".json")
	rel := "quality-profile-groups/groups.json"
	before, err := fs.ReadFile(x.guide, rel)
	if err != nil {
		x.issue("error", "Could not read %s.", rel)
		return
	}
	after, err := editDisplayGroup(before, dg, slug, x.pid)
	if err != nil {
		x.issue("error", "%v", err)
		return
	}
	x.addFile(rel, before, after, "the profile listed under "+dg)
}

// editDisplayGroup puts slug: id in the profiles of the groups.json entry
// named dg, takes id out of the other entries, and adds the entry when it
// is missing.
func editDisplayGroup(data []byte, dg, slug, id string) ([]byte, error) {
	out := data
	for pass := 0; pass < 1000; pass++ {
		elems, _, err := arrayElems(out, 0)
		if err != nil {
			return nil, err
		}
		target := -1
		changed := false
		for ei := len(elems) - 1; ei >= 0 && !changed; ei-- {
			members, _, err := objectMembers(out, elems[ei].Start)
			if err != nil {
				return nil, err
			}
			var name string
			if ni := findMember(members, "name"); ni >= 0 {
				_ = json.Unmarshal(out[members[ni].ValStart:members[ni].ValEnd], &name)
			}
			pi := findMember(members, "profiles")
			if pi < 0 {
				continue
			}
			pm := members[pi]
			entries, pEnd, err := objectMembers(out, pm.ValStart)
			if err != nil {
				return nil, err
			}
			if name == dg {
				target = ei
			}
			for i, e := range entries {
				var v string
				if json.Unmarshal(out[e.ValStart:e.ValEnd], &v) != nil {
					continue
				}
				switch {
				case name == dg && v == id && e.Key != slug:
					out = splice(out, e.KeyStart, e.ValStart, append(guideString(slug), ": "...))
					changed = true
				case name == dg && e.Key == slug && v != id:
					return nil, fmt.Errorf("groups.json already lists %s under %s for another profile (%s)", slug, dg, v)
				case name != dg && v == id && len(entries) == 1:
					// The group would be left empty: take it out.
					out = removeElem(out, elems, ei)
					changed = true
				case name != dg && v == id:
					out = removeMember(out, entries, i, pm.ValStart, pEnd)
					changed = true
				}
				if changed {
					break
				}
			}
		}
		if changed {
			continue
		}
		if target < 0 {
			last := elems[len(elems)-1]
			ind := lineIndent(out, last.Start)
			profiles := guideStringPairs([]string{slug}, []string{id}, ind+"  ")
			entry := writeObjectMembers([]string{"name", "profiles"}, [][]byte{guideString(dg), profiles}, ind)
			return splice(out, last.End, last.End, append([]byte(",\n"+ind), entry...)), nil
		}
		members, _, _ := objectMembers(out, elems[target].Start)
		pm := members[findMember(members, "profiles")]
		entries, _, err := objectMembers(out, pm.ValStart)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			var v string
			if json.Unmarshal(out[e.ValStart:e.ValEnd], &v) == nil && v == id && e.Key == slug {
				return out, nil
			}
		}
		if len(entries) == 0 {
			return setMemberValue(out, pm, guideStringPairs([]string{slug}, []string{id}, lineIndent(out, pm.KeyStart))), nil
		}
		return insertMember(out, entries, len(entries)-1, slug, guideString(id)), nil
	}
	return nil, fmt.Errorf("groups.json: too many changes")
}

// checkGroupsAndConflicts compares the builder's view of each group with
// the group file, and checks pick-one groups and conflicts.json.
func (x *trashExporter) checkGroupsAndConflicts() {
	on := map[string]bool{}
	for _, id := range x.onIDs {
		on[id] = true
	}
	ids := make([]string, 0, len(x.b.Roles))
	for id := range x.b.Roles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r := x.b.Roles[id]
		if r.Role != BuilderRoleGroup || !x.b.Groups[r.Group].Included {
			continue
		}
		grp := x.groups[r.Group]
		cf := x.ad.CustomFormats[id]
		if grp == nil || cf == nil {
			continue
		}
		var entry *CFGroupEntry
		for i := range grp.CustomFormats {
			if grp.CustomFormats[i].TrashID == id {
				entry = &grp.CustomFormats[i]
			}
		}
		switch {
		case entry == nil:
			x.issue("warning", "%s is in group %s in the builder, but the group file does not list it. Add it in the CF Group Builder.", cf.Name, grp.Name)
		case entry.Required != r.Required:
			x.issue("warning", "%s is %s in the builder but %s in group %s. Group content is changed in the CF Group Builder.", cf.Name, requiredWord(r.Required), requiredWord(entry.Required), grp.Name)
		case !r.Required && r.Default != (entry.Default != nil && *entry.Default):
			x.issue("warning", "%s is %s by default in the builder but not in group %s. Group content is changed in the CF Group Builder.", cf.Name, onWord(r.Default), grp.Name)
		}
	}
	gids := make([]string, 0, len(x.b.Groups))
	for id := range x.b.Groups {
		gids = append(gids, id)
	}
	sort.Strings(gids)
	for _, gid := range gids {
		gr := x.b.Groups[gid]
		grp := x.groups[gid]
		if !gr.Included || grp == nil {
			continue
		}
		if gr.Default != (grp.Default == "true") {
			x.issue("warning", "Group %s is %s by default in the builder but not in the group file. Change it in the CF Group Builder.", grp.Name, onWord(gr.Default))
		}
		desc := strings.ToLower(grp.TrashDescription)
		if strings.Contains(desc, "only score or enable one") || strings.Contains(desc, "only enable one") {
			var names []string
			for _, e := range grp.CustomFormats {
				if on[e.TrashID] {
					names = append(names, e.Name)
				}
			}
			if len(names) > 1 {
				x.issue("warning", "Group %s asks for only one of its formats, but %s are on.", grp.Name, strings.Join(names, " and "))
			}
		}
	}
	if x.ad.Conflicts != nil {
		for _, set := range x.ad.Conflicts.CustomFormats {
			var names []string
			for _, e := range set {
				if on[e.TrashID] {
					name := e.Name
					if cf := x.ad.CustomFormats[e.TrashID]; cf != nil {
						name = cf.Name
					}
					names = append(names, name)
				}
			}
			if len(names) > 1 {
				x.issue("warning", "%s should not be used together (conflicts.json).", strings.Join(names, " and "))
			}
		}
	}
}

func requiredWord(b bool) string {
	if b {
		return "required"
	}
	return "optional"
}

func onWord(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
