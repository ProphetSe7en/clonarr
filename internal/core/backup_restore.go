package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"clonarr/internal/arr"
)

// Restore of a Radarr or Sonarr backup. Items are matched by name (a
// backup can be restored onto another instance of the same app, and ids
// differ between instances). Restore writes only what the user ticked and
// deletes nothing unless asked to.

// RestoreItem is one thing a restore can write, with how it differs from
// the Arr now. Diff lines read "now → backup".
type RestoreItem struct {
	Name   string   `json:"name"`
	Status string   `json:"status"` // "added", "changed" or "same"
	Diff   []string `json:"diff,omitempty"`
}

// RestoreManaged is a profile a sync rule of this instance managed when
// the backup was taken. Restoring it with the rule ("rule" mode) sets the
// rule back to its settings then and syncs, so rule and Arr stay equal.
type RestoreManaged struct {
	RuleID string `json:"ruleId"`
	// RuleNow: a rule here takes the settings: the rule that manages the
	// profile now, or else the backup's rule if it is still here. Without
	// one, rule mode creates the rule again.
	RuleNow bool `json:"ruleNow"`
	// ProfileNow: the profile is still in the Arr. Without it, a sync
	// creates it again and the rule points at the new one.
	ProfileNow bool `json:"profileNow"`
	// Will lists what a sync with the rule from then would change in the
	// Arr now: the settings then, on today's guide.
	Will      []string `json:"will,omitempty"`
	WillError string   `json:"willError,omitempty"`
	// Enabled is the rule's auto-sync setting in the backup.
	Enabled bool `json:"enabled"`
	// Rule lists what restoring with the rule changes in the rule itself:
	// its auto-sync setting, or the rule created again.
	Rule []string `json:"rule,omitempty"`
	// Back lists, when the restore undoes an earlier one, how the rule
	// now differs from the rule in the backup, which an exact restore
	// puts back.
	Back []string `json:"back,omitempty"`

	snapshot AutoSyncRule
	request  SyncRequest
	onTarget string // id of the rule that manages the profile now, if any
	ruleHere bool   // the backup's rule is still here (by id)
}

// RestoreProfile is a quality profile in the backup.
type RestoreProfile struct {
	RestoreItem
	Managed *RestoreManaged `json:"managed,omitempty"`
	// RuleHere: a sync rule here syncs this profile with auto-sync on, so
	// writing the profile as in the file would be undone by its next sync.
	// Restoring it exactly turns auto-sync off for that rule.
	RuleHere bool `json:"ruleHere,omitempty"`

	targetID int // the profile of that name in the Arr now, 0 if none
}

// RestoreRemovable is a custom format in the Arr that is not in the backup.
type RestoreRemovable struct {
	Name string `json:"name"`
	// UsedBy lists the profiles in the Arr that give it a score.
	UsedBy []string `json:"usedBy,omitempty"`
}

// RestorePreview is what a restore of a backup onto an instance would do.
type RestorePreview struct {
	SameInstance bool `json:"sameInstance"`
	// Undo: the backup was taken by a restore of this instance, just
	// before it wrote. A profile restored exactly from it gets its sync
	// rule back as it was then, auto-sync setting included.
	Undo      bool               `json:"undo,omitempty"`
	Formats   []RestoreItem      `json:"formats"`
	Profiles  []RestoreProfile   `json:"profiles"`
	Naming    *RestoreItem       `json:"naming,omitempty"`
	Sizes     *RestoreItem       `json:"sizes,omitempty"`
	Removable []RestoreRemovable `json:"removable"`
	// NamingAutoSync: naming auto-sync is on for this instance, so the
	// guide's naming comes back at its next run.
	NamingAutoSync bool `json:"namingAutoSync,omitempty"`
	// SizeRules names the profiles whose rule follows a quality size set,
	// which their next sync writes again.
	SizeRules []string `json:"sizeRules,omitempty"`
	// SizeAutoSync: quality size auto-sync is on for this instance.
	SizeAutoSync bool `json:"sizeAutoSync,omitempty"`
}

// RestoreChoice is one profile to restore, and how.
type RestoreChoice struct {
	Name string `json:"name"`
	Mode string `json:"mode"` // "exact" (as in the file) or "rule"
}

// RestoreSelection is what the user ticked.
type RestoreSelection struct {
	Formats       []string        `json:"formats"`
	Profiles      []RestoreChoice `json:"profiles"`
	Naming        bool            `json:"naming"`
	Sizes         bool            `json:"sizes"`
	RemoveFormats []string        `json:"removeFormats"`
}

// RestoreOutcome is what a restore did.
type RestoreOutcome struct {
	Done   []string `json:"done"`
	Errors []string `json:"errors"`
	// Profiles are the profiles written exactly, by name, and
	// ProfileIDs their ids in the Arr (0 when the Arr did not say).
	Profiles   []string       `json:"-"`
	ProfileIDs map[string]int `json:"-"`
}

// ErrRestoreWrongApp is returned for a backup of the other app.
var ErrRestoreWrongApp = errors.New("backup is of another app")

// restoreArr holds the Arr (or the backup) parsed both ways: typed for
// comparing, raw for writing back every field as it was.
type restoreArr struct {
	cfs      []arr.ArrCF
	cfRaw    []map[string]any
	profiles []arr.ArrQualityProfile
	profRaw  []map[string]any
	naming   map[string]any
	defs     []arr.ArrQualityDefinition
	defRaw   []map[string]any
}

func decodeBoth[T any](data []byte, typed *[]T, raw *[]map[string]any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, typed); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(raw)
}

func parseRestoreArr(profiles, cfs, naming, defs []byte) (*restoreArr, error) {
	a := &restoreArr{}
	if err := decodeBoth(cfs, &a.cfs, &a.cfRaw); err != nil {
		return nil, fmt.Errorf("custom formats: %w", err)
	}
	if err := decodeBoth(profiles, &a.profiles, &a.profRaw); err != nil {
		return nil, fmt.Errorf("quality profiles: %w", err)
	}
	if err := decodeBoth(defs, &a.defs, &a.defRaw); err != nil {
		return nil, fmt.Errorf("quality sizes: %w", err)
	}
	if len(bytes.TrimSpace(naming)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(naming))
		dec.UseNumber()
		if err := dec.Decode(&a.naming); err != nil {
			return nil, fmt.Errorf("naming: %w", err)
		}
	}
	return a, nil
}

func readRestoreArr(c BackupArrReader) (*restoreArr, error) {
	read := func(path string) ([]byte, error) {
		data, status, err := c.DoRequest(http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("%s: HTTP %d", path, status)
		}
		return data, nil
	}
	var parts [4][]byte
	for i, p := range []string{"/qualityprofile", "/customformat", "/config/naming", "/qualitydefinition"} {
		d, err := read(p)
		if err != nil {
			return nil, err
		}
		parts[i] = d
	}
	return parseRestoreArr(parts[0], parts[1], parts[2], parts[3])
}

func (a *restoreArr) cfByName(name string) int {
	for i := range a.cfs {
		if strings.EqualFold(a.cfs[i].Name, name) {
			return i
		}
	}
	return -1
}

func (a *restoreArr) profileByName(name string) int {
	for i := range a.profiles {
		if strings.EqualFold(a.profiles[i].Name, name) {
			return i
		}
	}
	return -1
}

func (a *restoreArr) hasProfileID(id int) bool {
	for _, p := range a.profiles {
		if p.ID == id {
			return true
		}
	}
	return false
}

// scores gives a profile's format scores by format name in lower case
// (the Arr treats names that differ only in case as the same).
func (a *restoreArr) scores(p *arr.ArrQualityProfile) map[string]int {
	names := make(map[int]string, len(a.cfs))
	for _, cf := range a.cfs {
		names[cf.ID] = cf.Name
	}
	out := map[string]int{}
	for _, fi := range p.FormatItems {
		n := names[fi.Format]
		if n == "" {
			n = fi.Name
		}
		if n != "" {
			out[strings.ToLower(n)] = fi.Score
		}
	}
	return out
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func sizeText(t QualitySizeTriple) string {
	f := func(p *float64) string {
		if p == nil {
			return "-"
		}
		return fmt.Sprintf("%g", *p)
	}
	return f(t.Min) + "/" + f(t.Preferred) + "/" + f(t.Max)
}

// profileDiff lists how the backup's profile differs from the Arr's now.
func profileDiff(now, then *restoreArr, cur, bak *arr.ArrQualityProfile) []string {
	var d []string
	if cur.UpgradeAllowed != bak.UpgradeAllowed {
		d = append(d, "Upgrades allowed: "+onOff(cur.UpgradeAllowed)+" → "+onOff(bak.UpgradeAllowed))
	}
	if c, b := cutoffIDToName(cur.Cutoff, cur.Items), cutoffIDToName(bak.Cutoff, bak.Items); c != b {
		d = append(d, "Upgrade until: "+c+" → "+b)
	}
	if cur.MinFormatScore != bak.MinFormatScore {
		d = append(d, fmt.Sprintf("Minimum custom format score: %d → %d", cur.MinFormatScore, bak.MinFormatScore))
	}
	if cur.CutoffFormatScore != bak.CutoffFormatScore {
		d = append(d, fmt.Sprintf("Upgrade until custom format score: %d → %d", cur.CutoffFormatScore, bak.CutoffFormatScore))
	}
	if cur.MinUpgradeFormatScore != bak.MinUpgradeFormatScore {
		d = append(d, fmt.Sprintf("Minimum custom format score increment: %d → %d", cur.MinUpgradeFormatScore, bak.MinUpgradeFormatScore))
	}
	if cl, bl := cur.Language, bak.Language; (cl == nil) != (bl == nil) || (cl != nil && bl != nil && cl.ID != bl.ID) {
		name := func(l *arr.ArrLanguage) string {
			if l == nil {
				return "none"
			}
			return l.Name
		}
		d = append(d, "Language: "+name(cl)+" → "+name(bl))
	}
	if FingerprintArrItems(cur.Items, false) != FingerprintArrItems(bak.Items, false) {
		d = append(d, "Qualities: allowed qualities or their order differ")
	}
	cs, bs := collectQualitySizes(cur.Items), collectQualitySizes(bak.Items)
	if !arr.ProfileItemsCarrySizes(bak.Items) {
		// Sizes are not on the profile in the backup (Radarr, Sonarr up to
		// v4): the restore keeps the ones on the profile now.
		bs = nil
	}
	var sizeNames []string
	for n, b := range bs {
		if c, ok := cs[n]; ok && sizeText(c) != sizeText(b) {
			sizeNames = append(sizeNames, n)
		}
	}
	sort.Strings(sizeNames)
	for _, n := range sizeNames {
		d = append(d, n+" size: "+sizeText(cs[n])+" → "+sizeText(bs[n]))
	}
	curScores, bakScores := now.scores(cur), then.scores(bak)
	display := map[string]string{}
	for _, cf := range then.cfs {
		display[strings.ToLower(cf.Name)] = cf.Name
	}
	for _, cf := range now.cfs {
		display[strings.ToLower(cf.Name)] = cf.Name
	}
	names := map[string]bool{}
	for n := range curScores {
		names[n] = true
	}
	for n := range bakScores {
		names[n] = true
	}
	var scoreNames []string
	for n := range names {
		if curScores[n] != bakScores[n] {
			scoreNames = append(scoreNames, n)
		}
	}
	sort.Strings(scoreNames)
	for _, n := range scoreNames {
		name := display[n]
		if name == "" {
			name = n
		}
		d = append(d, fmt.Sprintf("%s: %d → %d", name, curScores[n], bakScores[n]))
	}
	return d
}

// namingLabel turns an Arr naming key into words: standardMovieFormat
// becomes "Standard Movie Format".
func namingLabel(key string) string {
	var b strings.Builder
	for i, r := range key {
		if i == 0 {
			b.WriteRune(unicode.ToUpper(r))
			continue
		}
		if unicode.IsUpper(r) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func namingDiff(cur, bak map[string]any) []string {
	var keys []string
	for k := range bak {
		if k != "id" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var d []string
	for _, k := range keys {
		cv, ok := cur[k]
		if !ok {
			continue // a setting this version of the Arr does not have
		}
		if fmt.Sprint(cv) == fmt.Sprint(bak[k]) {
			continue
		}
		switch bv := bak[k].(type) {
		case string:
			d = append(d, namingLabel(k)+": "+fmt.Sprint(cv)+" → "+bv)
		case bool:
			cb, _ := cv.(bool)
			d = append(d, namingLabel(k)+": "+onOff(cb)+" → "+onOff(bv))
		default:
			d = append(d, namingLabel(k)+" differs")
		}
	}
	return d
}

func defTriple(d arr.ArrQualityDefinition) QualitySizeTriple {
	return QualitySizeTriple{Min: d.MinSize, Preferred: d.PreferredSize, Max: d.MaxSize}
}

// sizeChanges pairs the backup's quality sizes with the Arr's by quality
// and gives the index pairs (now, backup) that differ.
func sizeChanges(now, then *restoreArr) [][2]int {
	var out [][2]int
	for bi, bd := range then.defs {
		for ci, cd := range now.defs {
			if cd.Quality.ID == bd.Quality.ID {
				if sizeText(defTriple(cd)) != sizeText(defTriple(bd)) {
					out = append(out, [2]int{ci, bi})
				}
				break
			}
		}
	}
	return out
}

// PlanArrRestore compares a backup with the Arr now. Read only.
func PlanArrRestore(c BackupArrReader, inst Instance, cfg Config, b *BackupFile) (*RestorePreview, error) {
	if b.Target.Type != inst.Type {
		return nil, ErrRestoreWrongApp
	}
	now, err := readRestoreArr(c)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", inst.Name, err)
	}
	then, err := parseRestoreArr(b.Sections.QualityProfiles, b.Sections.CustomFormats, b.Sections.Naming, b.Sections.QualityDefinitions)
	if err != nil {
		return nil, fmt.Errorf("could not read the backup's %w", err)
	}
	p := &RestorePreview{SameInstance: b.Target.InstanceID != "" && b.Target.InstanceID == inst.ID,
		Formats: []RestoreItem{}, Profiles: []RestoreProfile{}, Removable: []RestoreRemovable{}}
	p.Undo = p.SameInstance && b.Kind == BackupKindBeforeRestore

	for i := range then.cfs {
		bcf := &then.cfs[i]
		it := RestoreItem{Name: bcf.Name, Status: "added"}
		if ci := now.cfByName(bcf.Name); ci >= 0 {
			it.Status = "same"
			if !arrCFSpecsMatch(&now.cfs[ci], bcf) {
				it.Status = "changed"
				it.Diff = []string{"Conditions or settings differ"}
			}
		}
		p.Formats = append(p.Formats, it)
	}
	for _, cf := range now.cfs {
		if then.cfByName(cf.Name) >= 0 {
			continue
		}
		r := RestoreRemovable{Name: cf.Name}
		for i := range now.profiles {
			if s := now.scores(&now.profiles[i]); s[strings.ToLower(cf.Name)] != 0 {
				r.UsedBy = append(r.UsedBy, now.profiles[i].Name)
			}
		}
		p.Removable = append(p.Removable, r)
	}

	enabledRuleOn := func(arrID int) bool {
		for _, r := range cfg.AutoSync.Rules {
			if r.InstanceID == inst.ID && r.ArrProfileID == arrID && r.Enabled && r.OrphanedAt == "" {
				return true
			}
		}
		return false
	}
	for i := range then.profiles {
		bp := &then.profiles[i]
		rp := RestoreProfile{RestoreItem: RestoreItem{Name: bp.Name, Status: "added"}}
		if ci := now.profileByName(bp.Name); ci >= 0 {
			cp := &now.profiles[ci]
			rp.targetID = cp.ID
			rp.Diff = profileDiff(now, then, cp, bp)
			rp.Status = "same"
			if len(rp.Diff) > 0 {
				rp.Status = "changed"
			}
			rp.RuleHere = enabledRuleOn(cp.ID)
		}
		if p.SameInstance {
			for _, r := range b.Sections.SyncRules {
				if r.ArrProfileID != bp.ID || r.OrphanedAt != "" {
					continue
				}
				m := &RestoreManaged{RuleID: r.ID, ProfileNow: rp.targetID != 0, Enabled: r.Enabled, snapshot: r}
				for _, cr := range cfg.AutoSync.Rules {
					if cr.InstanceID != inst.ID {
						continue
					}
					if rp.targetID != 0 && cr.ArrProfileID == rp.targetID && cr.OrphanedAt == "" && m.onTarget == "" {
						m.onTarget = cr.ID
					}
					// The backup's rule counts only if it manages no other
					// profile that is still in the Arr (renamed, say).
					if cr.ID == r.ID && (cr.ArrProfileID == rp.targetID || cr.OrphanedAt != "" || !now.hasProfileID(cr.ArrProfileID)) {
						m.ruleHere = true
					}
				}
				m.RuleNow = m.onTarget != "" || m.ruleHere
				m.Rule = ruleModeLines(cfg.AutoSync.Rules, inst.ID, r, m.onTarget, m.ruleHere)
				m.request = restoreRuleRequest(r, inst, rp.targetID, bp.Name, then, now)
				if p.Undo {
					m.Back = ruleBackLines(cfg.AutoSync.Rules, inst.ID, r, rp.targetID)
				}
				rp.Managed = m
				break
			}
		}
		p.Profiles = append(p.Profiles, rp)
	}

	if len(then.naming) > 0 && len(now.naming) > 0 {
		it := RestoreItem{Name: "Naming", Status: "same", Diff: namingDiff(now.naming, then.naming)}
		if len(it.Diff) > 0 {
			it.Status = "changed"
		}
		p.Naming = &it
	}
	if arr.QualityDefinitionsCarrySizes(then.defs) && arr.QualityDefinitionsCarrySizes(now.defs) {
		it := RestoreItem{Name: "Quality sizes", Status: "same"}
		for _, pr := range sizeChanges(now, then) {
			cd, bd := now.defs[pr[0]], then.defs[pr[1]]
			it.Diff = append(it.Diff, cd.Quality.Name+": "+sizeText(defTriple(cd))+" → "+sizeText(defTriple(bd)))
		}
		if len(it.Diff) > 0 {
			it.Status = "changed"
		}
		p.Sizes = &it
	}

	p.NamingAutoSync = len(cfg.NamingAutoSync[inst.ID]) > 0
	p.SizeAutoSync = cfg.QualitySizeAutoSync[inst.ID].Enabled
	for _, r := range cfg.AutoSync.Rules {
		if r.InstanceID != inst.ID || !r.Enabled || r.OrphanedAt != "" || r.QualitySizeSource == "" || r.QualitySizeSource == "off" {
			continue
		}
		for _, cp := range now.profiles {
			if cp.ID == r.ArrProfileID {
				p.SizeRules = append(p.SizeRules, cp.Name)
			}
		}
	}
	return p, nil
}

// restoreRuleRequest is the sync a rule from a backup makes: its settings
// then, onto the profile of the same name now (0: create it again, with
// its name then). Formats the rule kept by Arr id are found again by name.
func restoreRuleRequest(r AutoSyncRule, inst Instance, targetID int, name string, then, now *restoreArr) SyncRequest {
	req := SyncRequest{
		InstanceID:           inst.ID,
		ProfileTrashID:       r.TrashProfileID,
		ArrProfileID:         targetID,
		SelectedCFs:          append([]string{}, r.SelectedCFs...),
		ExcludedCFs:          r.ExcludedCFs,
		ScoreOverrides:       r.ScoreOverrides,
		QualityOverrides:     r.QualityOverrides,
		QualityStructure:     r.QualityStructure,
		Behavior:             r.Behavior,
		Overrides:            r.Overrides,
		CustomizeEnabled:     r.CustomizeEnabled,
		QualitySizeSource:    r.QualitySizeSource,
		QualitySizeOverrides: r.QualitySizeOverrides,
	}
	if req.QualitySizeSource == "" {
		// Said outright, so the sync never takes the size source of
		// whichever rule is on the profile now.
		req.QualitySizeSource = "off"
	}
	if r.ProfileSource == "imported" {
		req.ImportedProfileID = r.ImportedProfileID
	}
	if targetID == 0 {
		req.ProfileName = name
	}
	for _, id := range r.KeepArrCFIDs {
		for _, cf := range then.cfs {
			if cf.ID == id {
				if ci := now.cfByName(cf.Name); ci >= 0 {
					req.KeepArrCFIDs = append(req.KeepArrCFIDs, now.cfs[ci].ID)
				}
			}
		}
	}
	return req
}

// RuleSync is a sync the restore runs for a profile restored with its
// rule.
type RuleSync struct {
	Profile  string
	Snapshot AutoSyncRule
	// OnTarget is the rule that manages the profile now; the sync updates
	// it. Else, if RuleHere, the backup's rule (by id) is pointed at the
	// profile; else the sync creates a rule.
	OnTarget string
	RuleHere bool
	Request  SyncRequest
}

// RuleSyncs gives the syncs for the profiles chosen in rule mode.
func (p *RestorePreview) RuleSyncs(sel RestoreSelection) []RuleSync {
	var out []RuleSync
	for _, ch := range sel.Profiles {
		if ch.Mode != "rule" {
			continue
		}
		for _, rp := range p.Profiles {
			if rp.Name == ch.Name && rp.Managed != nil {
				out = append(out, RuleSync{Profile: rp.Name, Snapshot: rp.Managed.snapshot,
					OnTarget: rp.Managed.onTarget, RuleHere: rp.Managed.ruleHere, Request: rp.Managed.request})
			}
		}
	}
	return out
}

// ManagedSyncs gives the sync of every profile restorable with its rule,
// for the preview's dry runs.
func (p *RestorePreview) ManagedSyncs() []RuleSync {
	sel := RestoreSelection{}
	for _, rp := range p.Profiles {
		sel.Profiles = append(sel.Profiles, RestoreChoice{Name: rp.Name, Mode: "rule"})
	}
	return p.RuleSyncs(sel)
}

// SetWill records what a dry run of a profile's rule sync found.
func (p *RestorePreview) SetWill(profile string, will []string, errText string) {
	for i := range p.Profiles {
		if p.Profiles[i].Name == profile && p.Profiles[i].Managed != nil {
			p.Profiles[i].Managed.Will = will
			p.Profiles[i].Managed.WillError = errText
		}
	}
}

// ExactTargets gives the profiles chosen in exact mode, with the id of
// the profile of that name in the Arr before the restore (0 if none).
func (p *RestorePreview) ExactTargets(sel RestoreSelection) map[string]int {
	out := map[string]int{}
	for _, ch := range sel.Profiles {
		if ch.Mode == "rule" {
			continue
		}
		for _, rp := range p.Profiles {
			if rp.Name == ch.Name {
				out[rp.Name] = rp.targetID
			}
		}
	}
	return out
}

// RulesBack gives, when the restore undoes an earlier one, the rule from
// the backup of each profile chosen in exact mode that had one, by name.
func (p *RestorePreview) RulesBack(sel RestoreSelection) map[string]AutoSyncRule {
	out := map[string]AutoSyncRule{}
	if !p.Undo {
		return out
	}
	for _, ch := range sel.Profiles {
		if ch.Mode == "rule" {
			continue
		}
		for _, rp := range p.Profiles {
			if rp.Name == ch.Name && rp.Managed != nil {
				out[rp.Name] = rp.Managed.snapshot
			}
		}
	}
	return out
}

// ruleModeLines says what a restore with the rule from the backup changes
// in the rule here: the rule that manages the profile now, else the
// backup's rule if still here, else a rule created again.
func ruleModeLines(rules []AutoSyncRule, instID string, then AutoSyncRule, onTarget string, ruleHere bool) []string {
	id := onTarget
	if id == "" && ruleHere {
		id = then.ID
	}
	if id == "" {
		return []string{"Sync rule: created again, auto-sync " + onOff(then.Enabled)}
	}
	for _, r := range rules {
		if r.ID == id && r.InstanceID == instID && r.Enabled != then.Enabled {
			return []string{"Auto-sync: " + onOff(r.Enabled) + " → " + onOff(then.Enabled)}
		}
	}
	return nil
}

// ruleSettings is a rule without what changes on its own (sync times,
// what the last sync found, where it points), to compare settings. Kept
// formats are left out too: they are Arr ids, which change when a format
// is added again, and the editor's Customize switch does not change a sync.
func ruleSettings(r AutoSyncRule) string {
	r.ID, r.Enabled, r.InstanceID, r.ArrProfileID, r.OrphanedAt = "", false, "", 0, ""
	r.KeepArrCFIDs, r.CustomizeEnabled = nil, nil
	if r.QualitySizeSource == "" {
		r.QualitySizeSource = "off" // what a restore's sync saves for none
	}
	r.LastSyncCommit, r.LastSyncTime, r.LastSyncError, r.UpdatedAt = "", "", "", ""
	r.PriorAvailableGroups, r.PriorSyncedCFs, r.WatchState, r.PendingChanges = nil, nil, nil, nil
	data, _ := json.Marshal(r)
	return string(data)
}

// ruleBackLines says how putting a rule back as in the backup changes
// the rules here, for a profile with id targetID now (0: not in the Arr).
func ruleBackLines(rules []AutoSyncRule, instID string, then AutoSyncRule, targetID int) []string {
	var out []string
	var cur *AutoSyncRule
	for i := range rules {
		if rules[i].ID == then.ID && rules[i].InstanceID == instID {
			cur = &rules[i]
		}
	}
	if cur == nil {
		out = append(out, "Sync rule: added again, auto-sync "+onOff(then.Enabled))
	} else {
		if targetID != 0 && (cur.ArrProfileID != targetID || cur.OrphanedAt != "") {
			out = append(out, "Sync rule: syncs this profile again")
		}
		if cur.Enabled != then.Enabled {
			out = append(out, "Auto-sync: "+onOff(cur.Enabled)+" → "+onOff(then.Enabled))
		}
		if ruleSettings(*cur) != ruleSettings(then) {
			out = append(out, "Sync rule settings: back as they were")
		}
	}
	if targetID != 0 {
		for _, r := range rules {
			if r.InstanceID == instID && r.ID != then.ID && r.ArrProfileID == targetID && r.OrphanedAt == "" && r.Enabled {
				out = append(out, "Auto-sync: turned off for the other sync rule of this profile")
				break
			}
		}
	}
	return out
}

// PutRuleBack sets a sync rule back as it was in a backup, syncing the
// profile with id arrID, and adds it again if it is gone. Its watch state
// and pending changes stay as they are now; the next check renews them.
// Other rules of this instance on that profile, which did not sync it
// then, get auto-sync turned off: how many is returned.
func PutRuleBack(c *Config, instID string, then AutoSyncRule, arrID int) int {
	then.InstanceID, then.ArrProfileID, then.OrphanedAt = instID, arrID, ""
	found, others := false, 0
	for i := range c.AutoSync.Rules {
		r := &c.AutoSync.Rules[i]
		if r.InstanceID != instID {
			continue
		}
		if r.ID == then.ID {
			ws, pc := r.WatchState, r.PendingChanges
			*r = then
			r.WatchState, r.PendingChanges = ws, pc
			found = true
			continue
		}
		if r.ArrProfileID == arrID && r.OrphanedAt == "" && r.Enabled {
			r.Enabled = false
			others++
		}
	}
	if !found {
		then.WatchState, then.PendingChanges = nil, nil
		c.AutoSync.Rules = append(c.AutoSync.Rules, then)
	}
	return others
}

// KeepIDsNow maps the format ids a rule in a backup keeps onto the
// formats in the Arr now, by name. Formats no longer in the Arr are left
// out, as a sync with the rule from the backup does.
func KeepIDsNow(c BackupArrReader, b *BackupFile, ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	then, err := parseRestoreArr(nil, b.Sections.CustomFormats, nil, nil)
	if err != nil {
		return nil, err
	}
	data, err := arrWrite(c, http.MethodGet, "/customformat", nil)
	if err != nil {
		return nil, err
	}
	now, err := parseRestoreArr(nil, data, nil, nil)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, id := range ids {
		for _, cf := range then.cfs {
			if cf.ID == id {
				if ci := now.cfByName(cf.Name); ci >= 0 {
					out = append(out, now.cfs[ci].ID)
				}
			}
		}
	}
	return out, nil
}

// Missing gives the profiles chosen in rule mode that cannot be restored
// that way (the rule state changed since the preview).
func (p *RestorePreview) Missing(sel RestoreSelection) []string {
	var out []string
	for _, ch := range sel.Profiles {
		if ch.Mode != "rule" {
			continue
		}
		ok := false
		for _, rp := range p.Profiles {
			if rp.Name == ch.Name && rp.Managed != nil {
				ok = true
			}
		}
		if !ok {
			out = append(out, ch.Name)
		}
	}
	return out
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func arrWrite(c BackupArrReader, method, path string, body any) ([]byte, error) {
	data, status, err := c.DoRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		msg := extractArrErrorMessages(string(data))
		if msg == "" {
			msg = strings.TrimSpace(string(data))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return nil, fmt.Errorf("HTTP %d: %s", status, msg)
	}
	return data, nil
}

// ApplyArrRestore writes the parts of a backup the user chose that are
// restored as they are in the file: custom formats, profiles in exact
// mode, naming and quality sizes, and removes the formats chosen for
// removal. Profiles in rule mode are synced by the caller. One item
// failing does not stop the others; each is reported.
func ApplyArrRestore(c BackupArrReader, inst Instance, b *BackupFile, sel RestoreSelection) (*RestoreOutcome, error) {
	if b.Target.Type != inst.Type {
		return nil, ErrRestoreWrongApp
	}
	now, err := readRestoreArr(c)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", inst.Name, err)
	}
	then, err := parseRestoreArr(b.Sections.QualityProfiles, b.Sections.CustomFormats, b.Sections.Naming, b.Sections.QualityDefinitions)
	if err != nil {
		return nil, fmt.Errorf("could not read the backup's %w", err)
	}
	out := &RestoreOutcome{Done: []string{}, Errors: []string{}, ProfileIDs: map[string]int{}}
	fail := func(what string, err error) { out.Errors = append(out.Errors, what+": "+err.Error()) }

	for _, name := range sel.Formats {
		bi := then.cfByName(name)
		if bi < 0 {
			fail("Custom format "+name, errors.New("not in the backup"))
			continue
		}
		body := copyMap(then.cfRaw[bi])
		delete(body, "id")
		if ci := now.cfByName(name); ci >= 0 {
			body["id"] = now.cfs[ci].ID
			if _, err := arrWrite(c, http.MethodPut, fmt.Sprintf("/customformat/%d", now.cfs[ci].ID), body); err != nil {
				fail("Custom format "+name, err)
				continue
			}
			out.Done = append(out.Done, "Custom format "+name+" restored")
		} else {
			if _, err := arrWrite(c, http.MethodPost, "/customformat", body); err != nil {
				fail("Custom format "+name, err)
				continue
			}
			out.Done = append(out.Done, "Custom format "+name+" added")
		}
	}
	for _, name := range sel.RemoveFormats {
		ci := now.cfByName(name)
		if ci < 0 || then.cfByName(name) >= 0 {
			continue
		}
		if _, err := arrWrite(c, http.MethodDelete, fmt.Sprintf("/customformat/%d", now.cfs[ci].ID), nil); err != nil {
			fail("Removing custom format "+name, err)
			continue
		}
		out.Done = append(out.Done, "Custom format "+name+" removed")
	}

	exact := []string{}
	for _, ch := range sel.Profiles {
		if ch.Mode != "rule" {
			exact = append(exact, ch.Name)
		}
	}
	if len(exact) > 0 {
		// The formats as they are now, after the writes above: a profile
		// must list every format in the Arr, each once.
		data, err := arrWrite(c, http.MethodGet, "/customformat", nil)
		var cfsNow []arr.ArrCF
		if err == nil {
			err = json.Unmarshal(data, &cfsNow)
		}
		if err != nil {
			fail("Profiles", fmt.Errorf("could not read the custom formats: %w", err))
			exact = nil
		}
		for _, name := range exact {
			bi := then.profileByName(name)
			if bi < 0 {
				fail("Profile "+name, errors.New("not in the backup"))
				continue
			}
			bakScores := then.scores(&then.profiles[bi])
			items := make([]map[string]any, 0, len(cfsNow))
			for _, cf := range cfsNow {
				items = append(items, map[string]any{"format": cf.ID, "name": cf.Name, "score": bakScores[strings.ToLower(cf.Name)]})
			}
			body := copyMap(then.profRaw[bi])
			body["formatItems"] = items
			if !arr.ProfileItemsCarrySizes(then.profiles[bi].Items) {
				if sizes := restoreSizesFor(c, now, name); len(sizes) > 0 {
					fillItemSizes(body["items"], sizes)
				}
			}
			if ci := now.profileByName(name); ci >= 0 {
				body["id"] = now.profiles[ci].ID
				if _, err := arrWrite(c, http.MethodPut, fmt.Sprintf("/qualityprofile/%d", now.profiles[ci].ID), body); err != nil {
					fail("Profile "+name, err)
					continue
				}
				out.Done = append(out.Done, "Profile "+name+" restored")
				out.Profiles = append(out.Profiles, name)
				out.ProfileIDs[name] = now.profiles[ci].ID
			} else {
				delete(body, "id")
				data, err := arrWrite(c, http.MethodPost, "/qualityprofile", body)
				if err != nil {
					fail("Profile "+name, err)
					continue
				}
				out.Done = append(out.Done, "Profile "+name+" added")
				out.Profiles = append(out.Profiles, name)
				var made struct {
					ID int `json:"id"`
				}
				if json.Unmarshal(data, &made) == nil {
					out.ProfileIDs[name] = made.ID
				}
			}
		}
	}

	if sel.Naming && len(then.naming) > 0 {
		// Settings the backup does not have (a newer Arr) stay as they are.
		body := copyMap(now.naming)
		for k, v := range then.naming {
			if k != "id" {
				body[k] = v
			}
		}
		if _, err := arrWrite(c, http.MethodPut, "/config/naming", body); err != nil {
			fail("Naming", err)
		} else {
			out.Done = append(out.Done, "Naming restored")
		}
	}
	if sel.Sizes && arr.QualityDefinitionsCarrySizes(then.defs) && arr.QualityDefinitionsCarrySizes(now.defs) {
		n := 0
		for _, pr := range sizeChanges(now, then) {
			body := copyMap(now.defRaw[pr[0]])
			for _, k := range []string{"minSize", "maxSize", "preferredSize"} {
				body[k] = then.defRaw[pr[1]][k]
			}
			if _, err := arrWrite(c, http.MethodPut, fmt.Sprintf("/qualitydefinition/%d", now.defs[pr[0]].ID), body); err != nil {
				fail("Quality size "+now.defs[pr[0]].Quality.Name, err)
				continue
			}
			n++
		}
		if n > 0 {
			out.Done = append(out.Done, fmt.Sprintf("%d quality sizes restored", n))
		}
	}
	return out, nil
}

// restoreSizesFor gives the quality sizes, by quality id, that a profile
// written from a backup without sizes keeps where the Arr keeps sizes on
// each profile (Sonarr v5): the profile's own now, or for a new profile
// the Arr's defaults. Nil where sizes are not on profiles.
func restoreSizesFor(c BackupArrReader, now *restoreArr, name string) map[int][3]*float64 {
	carry := false
	for i := range now.profiles {
		if arr.ProfileItemsCarrySizes(now.profiles[i].Items) {
			carry = true
		}
	}
	if !carry {
		return nil
	}
	var items []arr.ArrQualityItem
	if ci := now.profileByName(name); ci >= 0 {
		items = now.profiles[ci].Items
	} else if data, err := arrWrite(c, http.MethodGet, "/qualityprofile/schema", nil); err == nil {
		var schema arr.ArrQualityProfile
		if json.Unmarshal(data, &schema) == nil {
			items = schema.Items
		}
	}
	out := map[int][3]*float64{}
	var walk func([]arr.ArrQualityItem)
	walk = func(its []arr.ArrQualityItem) {
		for _, it := range its {
			if it.Quality != nil {
				out[it.Quality.ID] = [3]*float64{it.MinSize, it.MaxSize, it.PreferredSize}
			}
			walk(it.Items)
		}
	}
	walk(items)
	return out
}

// fillItemSizes sets the sizes on the qualities of a raw profile's items.
func fillItemSizes(items any, sizes map[int][3]*float64) {
	list, _ := items.([]any)
	for _, x := range list {
		it, ok := x.(map[string]any)
		if !ok {
			continue
		}
		if q, ok := it["quality"].(map[string]any); ok {
			var id int
			switch v := q["id"].(type) {
			case json.Number:
				n, _ := v.Int64()
				id = int(n)
			case float64:
				id = int(v)
			}
			if sz, ok := sizes[id]; ok {
				for i, k := range []string{"minSize", "maxSize", "preferredSize"} {
					if sz[i] != nil {
						it[k] = *sz[i]
					}
				}
			}
		}
		fillItemSizes(it["items"], sizes)
	}
}
