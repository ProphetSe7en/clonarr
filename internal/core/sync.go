package core

import (
	"clonarr/internal/arr"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// C5: Per-instance sync mutex prevents parallel applies creating duplicates
var syncMutexes sync.Map // instance ID → *sync.Mutex

func (app *App) GetSyncMutex(instanceID string) *sync.Mutex {
	v, _ := syncMutexes.LoadOrStore(instanceID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// TryLockConfiguredSyncs attempts to lock every currently configured instance
// sync mutex. The returned unlock function releases all locks acquired by this
// call. If any instance is already syncing, previously acquired locks are
// released and busy is true.
func (app *App) TryLockConfiguredSyncs() (unlock func(), busy bool) {
	cfg := app.Config.Get()
	seen := make(map[string]bool, len(cfg.Instances))
	instanceIDs := make([]string, 0, len(cfg.Instances))
	for _, inst := range cfg.Instances {
		if inst.ID == "" || seen[inst.ID] {
			continue
		}
		seen[inst.ID] = true
		instanceIDs = append(instanceIDs, inst.ID)
	}
	sort.Strings(instanceIDs)

	locked := make([]*sync.Mutex, 0, len(instanceIDs))
	for _, id := range instanceIDs {
		mu := app.GetSyncMutex(id)
		if !mu.TryLock() {
			for i := len(locked) - 1; i >= 0; i-- {
				locked[i].Unlock()
			}
			return func() {}, true
		}
		locked = append(locked, mu)
	}
	return func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].Unlock()
		}
	}, false
}

// GetLastSyncedCFs returns the CF snapshot from the previous sync for "add_new" mode.
// Returns nil if not needed (behavior is not "add_new") or no history exists.
func (app *App) GetLastSyncedCFs(instanceID string, arrProfileID int, behavior *SyncBehavior) []string {
	b := ResolveSyncBehavior(behavior)
	if b.AddMode != "add_new" {
		return nil
	}
	history := app.Config.GetSyncHistory(instanceID)
	for _, h := range history {
		if h.ArrProfileID == arrProfileID {
			return h.SyncedCFs
		}
	}
	return nil // no history = first sync, all CFs are "new"
}

// --- Sync Plan Types ---

// SyncPlan describes what changes would be made to an Arr instance.
type SyncPlan struct {
	InstanceID      string        `json:"instanceId"`
	InstanceName    string        `json:"instanceName"`
	ProfileName     string        `json:"profileName"`
	ArrProfileName  string        `json:"arrProfileName,omitempty"`
	CreateProfile   bool          `json:"createProfile,omitempty"`
	NewProfileName  string        `json:"newProfileName,omitempty"`
	CFActions       []CFAction    `json:"cfActions"`
	ScoreActions    []ScoreAction `json:"scoreActions"`
	Summary         SyncSummary   `json:"summary"`
	QualityPreview  []string      `json:"qualityPreview,omitempty"`  // e.g. "Bluray-2160p: Enabled → Disabled"
	SettingsPreview []string      `json:"settingsPreview,omitempty"` // e.g. "Upgrade Until: WEB 1080p → WEB 2160p"
	// QualitySizePreview is kept apart from QualityPreview so the sync
	// modal can show a count while the dry run's expandable details still
	// list every line. Choosing a set changes 14 to 20 sizes at once, and
	// the Quality size tab already shows each number, so repeating them
	// inline in the modal would bury the quality and settings lines that
	// are not visible anywhere else.
	QualitySizePreview []string `json:"qualitySizePreview,omitempty"` // e.g. "HDTV-1080p size: 4/95/125 → 15/995/1000"
	// DanglingCustomCFs lists "custom:<id>" references on the rule whose
	// underlying custom CF no longer exists in CustomCFs (the user deleted
	// it). Apply paths feed this into CleanupDanglingCustomCFsOnRule after
	// a successful sync to strip the orphans from rule.SelectedCFs and
	// rule.ScoreOverrides. TRaSH-id orphans are NOT tracked here — they can
	// transiently disappear during Reset/Pull cycles and must not be
	// auto-cleaned.
	DanglingCustomCFs []string `json:"danglingCustomCFs,omitempty"`
}

// CFAction describes a CF create/update/unchanged action.
type CFAction struct {
	TrashID string `json:"trashId"`
	Name    string `json:"name"`
	Action  string `json:"action"` // "create", "update", "unchanged"
	ArrID   int    `json:"arrId,omitempty"`
}

// ScoreAction describes a score change in a profile.
type ScoreAction struct {
	CFName   string `json:"cfName"`
	ArrCFID  int    `json:"arrCfId"`
	OldScore int    `json:"oldScore"`
	NewScore int    `json:"newScore"`
	Action   string `json:"action"` // "set", "update", "unchanged"
}

// HasChanges returns true if the plan contains any create/update actions.
// Note: profile-level settings (min score, cutoff score, etc.) can only be detected
// during ExecuteSyncPlan, so this always returns true for update mode to ensure
// settings changes are not skipped.
func (p *SyncPlan) HasChanges() bool {
	if !p.CreateProfile {
		return true // update mode: always execute to catch settings changes
	}
	return p.Summary.CFsToCreate > 0 || p.Summary.CFsToUpdate > 0 ||
		p.Summary.ScoresToSet > 0 || p.Summary.ScoresToZero > 0 ||
		p.Summary.QualitySizesToSet > 0 ||
		p.Summary.QualityChanged || p.CreateProfile
}

// SyncSummary holds counts of planned changes.
type SyncSummary struct {
	CFsToCreate     int  `json:"cfsToCreate"`
	CFsToUpdate     int  `json:"cfsToUpdate"`
	QualityChanged  bool `json:"qualityChanged,omitempty"` // quality items differ from TRaSH
	CFsUnchanged    int  `json:"cfsUnchanged"`
	ScoresToSet     int  `json:"scoresToSet"`
	ScoresUnchanged int  `json:"scoresUnchanged"`
	ScoresToZero    int  `json:"scoresToZero"` // extra CFs that will be zeroed out
	// QualitySizesToSet counts the qualities whose min, preferred or max
	// this sync will change. Only ever non-zero where the instance keeps
	// sizes on the profile.
	QualitySizesToSet int `json:"qualitySizesToSet,omitempty"`
	// MaxPossibleScore is the sum of every positive CF score that will be
	// in the profile after this sync runs. This is exactly what
	// Sonarr/Radarr enforce as the upper limit for Min Format Score
	// — values above this produce "Minimum Custom Format Score can never
	// be satisfied". Computed by walking the same CF set that
	// ExecuteSyncPlan would push (selected CFs + extras + score
	// overrides), so it stays authoritative even when frontend can't
	// see all the data shapes (grouped CFs, score-set lookups, etc.).
	MaxPossibleScore int `json:"maxPossibleScore"`
}

// --- Sync Request ---

// SyncRequest is the input for a dry-run or apply operation.
type SyncRequest struct {
	InstanceID        string   `json:"instanceId"`
	ProfileTrashID    string   `json:"profileTrashId"`
	ImportedProfileID string   `json:"importedProfileId,omitempty"` // alternative: sync from imported/custom profile
	ArrProfileID      int      `json:"arrProfileId"`                // target Arr profile to set scores on (0 = create new)
	ProfileName       string   `json:"profileName"`                 // custom name for new profile (optional)
	SelectedCFs       []string `json:"selectedCFs"`                 // optional: additional CF trash_ids from groups
	// ExcludedCFs: trash_ids of CFs that ARE in TRaSH defaults for this
	// profile but the user has explicitly opted out of via the rule editor.
	// Subtracted from the effective set after merging trash_defaults +
	// selectedCFs at sync time. Persists across syncs and TRaSH structural
	// changes — an opt-out survives even if TRaSH moves the CF to a
	// different group.
	ExcludedCFs []string `json:"excludedCFs,omitempty"`
	// ExpandRule, when true, tells handleApply to look up the auto-sync rule
	// for (instanceId, arrProfileId), run ExpandSelectedCFsForBrandNewGroups
	// to auto-include CFs from brand-new default-on TRaSH cf-groups, and
	// persist the expanded set back to the rule before building the plan.
	// This brings manual Sync All into parity with scheduled auto-sync — the
	// scheduled cron already runs this expansion via runAutoSyncRule, but
	// the manual Sync All path (frontend quickSync → /api/sync/apply) didn't.
	// Default false: every other caller of /api/sync/apply (Profile Sync's
	// Save & Sync, Compare apply, sync-history rerun, etc.) is unaffected.
	ExpandRule bool `json:"expandRule,omitempty"`
	// KeepArrCFIDs lists Arr CF IDs that must NOT be zeroed by ResetMode='reset_to_zero'.
	// Used by Compare flow when the user unchecks an "Extra in Arr" row (= keep at current score).
	// Backend treats these as if they were part of the synced set during the reset loop.
	// Save & Sync flow leaves this empty — it relies on scoreOverrides + extraCFs (trash-id keyed).
	KeepArrCFIDs     []int           `json:"keepArrCFIDs,omitempty"`
	ScoreOverrides   map[string]int  `json:"scoreOverrides,omitempty"`   // per-CF score overrides (trash_id → score)
	QualityOverrides map[string]bool `json:"qualityOverrides,omitempty"` // legacy flat quality override (name → allowed). Used when QualityStructure is empty.
	QualityStructure []QualityItem   `json:"qualityStructure,omitempty"` // full structure override (replaces TRaSH items). Trumps QualityOverrides when set.
	// Profile setting overrides (nil = use TRaSH default)
	Overrides *SyncOverrides `json:"overrides,omitempty"`
	// Sync behavior rules (nil = defaults: add_missing, remove_custom, reset_to_zero)
	Behavior *SyncBehavior `json:"behavior,omitempty"`
	// CustomizeEnabled mirrors the profile editor's "Customize this profile"
	// toggle. Pure editor state - the sync engine ignores it. Carried on the
	// request so the rule remembers whether the user had turned it on, and
	// reopening the rule restores exactly that instead of guessing from the
	// rule's contents. Pointer because a caller that doesn't send the field
	// (Compare apply, rollback, Sync All) must leave the stored value alone
	// rather than reset it to off.
	CustomizeEnabled *bool `json:"customizeEnabled,omitempty"`
	// Description is the rule's notes from the profile editor. Pointer for
	// the same reason as CustomizeEnabled: a caller that doesn't send it
	// leaves the stored notes alone.
	Description *string `json:"description,omitempty"`
	// QualitySizeSource and QualitySizeOverrides mirror the rule's per-profile
	// quality size choice. Only acted on when the target instance keeps sizes
	// on its profiles rather than in one shared list. Empty source means off.
	QualitySizeSource    string                `json:"qualitySizeSource,omitempty"`
	QualitySizeOverrides map[string]QSOverride `json:"qualitySizeOverrides,omitempty"`
	// UserQualitySizeSets is filled in by the caller from config, never from
	// the request body, which is why it carries json:"-". A caller that
	// forgets it leaves a custom: source resolving to nothing, so no sizes are
	// written: wrong, but in the direction that touches nobody's profile.
	UserQualitySizeSets []QualitySizeSet `json:"-"`
	// QualitySizeFallback is sent by a rerun from history: the sizes that sync
	// recorded writing. Used only when QualitySizeSource no longer names a set
	// that exists, so a rerun reproduces the numbers instead of quietly
	// writing none.
	QualitySizeFallback map[string]QSOverride `json:"qualitySizeFallback,omitempty"`
	// QualitySizeFallbackName is what to call the set those numbers get stored
	// as, composed by the caller so the date in it reads in the viewer's own
	// format rather than the server's.
	QualitySizeFallbackName string `json:"qualitySizeFallbackName,omitempty"`
}

// SyncOverrides allows users to override specific profile settings from TRaSH defaults.
type SyncOverrides struct {
	Language              *string `json:"language,omitempty"`
	UpgradeAllowed        *bool   `json:"upgradeAllowed,omitempty"`
	MinFormatScore        *int    `json:"minFormatScore,omitempty"`
	MinUpgradeFormatScore *int    `json:"minUpgradeFormatScore,omitempty"`
	CutoffFormatScore     *int    `json:"cutoffFormatScore,omitempty"`
	CutoffQuality         *string `json:"cutoffQuality,omitempty"` // override cutoff quality group name
}

// resolveScore returns the desired score for a CF. For imported profiles, scores
// come from cfScoreOverrides. For TRaSH profiles, from TrashScores with scoreCtx.
func resolveScore(trashID string, trashCF *TrashCF, scoreCtx string, cfScoreOverrides map[string]int) int {
	if cfScoreOverrides != nil {
		if s, ok := cfScoreOverrides[trashID]; ok {
			return s
		}
	}
	if s, ok := trashCF.TrashScores[scoreCtx]; ok {
		return s
	}
	if s, ok := trashCF.TrashScores["default"]; ok {
		return s
	}
	return 0
}

// --- Build Sync Plan ---

// BuildSyncPlan compares TRaSH profile CFs against an Arr instance and produces a plan.
// Supports both TRaSH profiles (via ProfileTrashID) and imported/custom profiles (via ImportedProfile).
// customCFs allows syncing user-created CFs (IDs starting with "custom:").
// lastSyncedCFs is the CF snapshot from the previous sync (used by "add_new" mode).
// op is the diagnostic operation scope from the calling handler — internal
// logging emits via op.Logf so lines are tagged with the operation ID for
// post-mortem extraction. Nil op disables structured logging (fall-back path
// used by the test suite + any caller that doesn't open an operation).
// ComputeTrashDefaults returns the trash_id set of CFs that TRaSH considers
// defaults for the given profile. The set is the union of:
//   - profile.FormatItems (CFs explicitly listed in the profile JSON)
//   - CFs in default-on cf-groups (group.Default == "true") whose
//     quality_profiles.include lists this profile's trash_id, where the
//     CF itself is either required (cf.Required == true) or default-on
//     within the group (cf.Default == true)
//
// This is the "what TRaSH says belongs in this profile right now" snapshot.
// Sync plan resolution layers the user's overrides on top:
//
//	effective_synced_cfs = ComputeTrashDefaults(profile, ad)
//	                       ∪ rule.SelectedCFs   (explicit opt-ins)
//	                       - rule.ExcludedCFs   (explicit opt-outs)
//
// For imported profiles (profile.TrashID == ""), only FormatItems
// contribute — cf-group default-on expansion doesn't apply.
func ComputeTrashDefaults(profile *TrashQualityProfile, ad *AppData) map[string]bool {
	out := make(map[string]bool)
	if profile == nil {
		return out
	}
	// FormatItems — TRaSH's direct CF listing for this profile
	for _, tid := range profile.FormatItems {
		out[tid] = true
	}
	if ad == nil || profile.TrashID == "" {
		return out
	}
	// Default-on cf-groups that include this profile in their
	// quality_profiles.include map — TRaSH's structured CF inclusion path
	for _, group := range ad.CFGroups {
		if group.Default != "true" {
			continue
		}
		applies := false
		for _, profTID := range group.QualityProfiles.Include {
			if profTID == profile.TrashID {
				applies = true
				break
			}
		}
		if !applies {
			continue
		}
		for _, cf := range group.CustomFormats {
			isDefault := cf.Default != nil && *cf.Default
			if !cf.Required && !isDefault {
				continue
			}
			out[cf.TrashID] = true
		}
	}
	return out
}

func BuildSyncPlan(ad *AppData, instance Instance, req SyncRequest, imported *ImportedProfile, customCFs []CustomCF, lastSyncedCFs []string, httpClient *http.Client, op *Operation) (*SyncPlan, error) {
	if ad == nil {
		return nil, fmt.Errorf("no TRaSH data for %s", instance.Type)
	}

	var profile *TrashQualityProfile
	var scoreCtx string

	// cfScoreOverrides: for imported profiles, scores come from the profile itself (not TRaSH)
	var cfScoreOverrides map[string]int

	customCFMap := buildCustomCFMap(customCFs)

	if imported != nil {
		// Imported/custom profile: build a minimal TRaSH profile wrapper
		// FormatItems maps CF name → trash_id for compatibility with the sync engine
		fi := make(map[string]string, len(imported.FormatItems))
		for tid := range imported.FormatItems {
			if cf, ok := ad.CustomFormats[tid]; ok {
				fi[cf.Name] = tid
			} else if ccf, ok := customCFMap[tid]; ok {
				fi[ccf.Name] = tid
			}
		}
		profile = &TrashQualityProfile{
			Name:                  imported.Name,
			UpgradeAllowed:        imported.UpgradeAllowed,
			Cutoff:                imported.Cutoff,
			MinFormatScore:        imported.MinFormatScore,
			CutoffFormatScore:     imported.CutoffScore,
			MinUpgradeFormatScore: imported.MinUpgradeFormatScore,
			Language:              imported.Language,
			Items:                 imported.Qualities,
			FormatItems:           fi,
		}
		scoreCtx = imported.ScoreSet
		cfScoreOverrides = imported.FormatItems
	} else {
		// TRaSH profile: look up by trash_id
		for _, p := range ad.Profiles {
			if p.TrashID == req.ProfileTrashID {
				profile = p
				break
			}
		}
		if profile == nil {
			return nil, fmt.Errorf("TRaSH profile %s not found", req.ProfileTrashID)
		}
		scoreCtx = profile.TrashScoreSet
	}

	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Merge per-CF score overrides from request
	if len(req.ScoreOverrides) > 0 {
		if cfScoreOverrides == nil {
			cfScoreOverrides = make(map[string]int)
		}
		for k, v := range req.ScoreOverrides {
			cfScoreOverrides[k] = v
		}
	}

	// Resolve sync behavior rules
	behavior := ResolveSyncBehavior(req.Behavior)

	// Build last-synced CF set for "add_new" mode
	lastSyncedSet := make(map[string]bool, len(lastSyncedCFs))
	for _, id := range lastSyncedCFs {
		lastSyncedSet[id] = true
	}

	// Connect to Arr instance
	client := NewArrClientFor(instance, httpClient)

	// Fetch existing CFs
	existingCFs, err := client.ListCustomFormats()
	if err != nil {
		return nil, fmt.Errorf("list CFs: %w", err)
	}

	// Build name → existing CF map (case-insensitive keys for matching)
	existingByName := make(map[string]*arr.ArrCF)
	for i := range existingCFs {
		// Case-sensitive key: Radarr/Sonarr stores CFs as separate entries when
		// names differ only by case (e.g. "720p" vs "720P"), so we must too —
		// otherwise we collide them in the map and apply rule changes to the
		// wrong CF. Earlier case-insensitive lookup was a workaround for
		// upstream rename "HULU"→"Hulu"; that path is now via reset+create
		// (RemoveMode handles legacy CFs, AddMode creates the new name).
		existingByName[existingCFs[i].Name] = &existingCFs[i]
	}

	plan := &SyncPlan{
		InstanceID:   instance.ID,
		InstanceName: instance.Name,
		ProfileName:  profile.Name,
		CFActions:    []CFAction{},
		ScoreActions: []ScoreAction{},
	}

	// Resolve the effective CF set: trash_defaults ∪ selectedCFs - excludedCFs.
	//
	// trash_defaults captures everything TRaSH currently considers part of
	// this profile (profile.FormatItems + default-on group CFs where the
	// group's quality_profiles.include lists this profile). Layering the
	// rule's SelectedCFs (explicit opt-ins) and ExcludedCFs (explicit
	// opt-outs) on top gives the final synced set.
	//
	// This is what makes the sync engine survive TRaSH structural changes:
	// if TRaSH moves a CF from profile.formatItems into a default-on group,
	// trash_defaults still contains it via the group path → no drop. If
	// TRaSH demotes a CF (default → opt-in), trash_defaults no longer
	// contains it → drop, following TRaSH's new recommendation. The user's
	// explicit choices override either way.
	allCFTrashIDs := ComputeTrashDefaults(profile, ad)
	for _, trashID := range req.SelectedCFs {
		allCFTrashIDs[trashID] = true
	}
	for _, trashID := range req.ExcludedCFs {
		delete(allCFTrashIDs, trashID)
	}
	log.Printf("Sync plan: %d trash defaults + %d selected - %d excluded = %d total CFs",
		len(profile.FormatItems), len(req.SelectedCFs), len(req.ExcludedCFs), len(allCFTrashIDs))

	// Map: CF name → Arr CF ID (for score assignment)
	cfNameToArrID := make(map[string]int)

	// Compare each CF in the merged set
	for cfTrashID := range allCFTrashIDs {
		var cfName string
		var specsMatch func(existing *arr.ArrCF) bool

		if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
			cfName = trashCF.Name
			specsMatch = func(existing *arr.ArrCF) bool { return cfSpecsMatch(trashCF, existing) }
		} else if ccf, ok := customCFMap[cfTrashID]; ok {
			cfName = ccf.Name
			arrCF := CustomCFToArr(ccf)
			specsMatch = func(existing *arr.ArrCF) bool { return arrCFSpecsMatch(arrCF, existing) }
		} else {
			log.Printf("Warning: CF %s referenced by profile but not found", cfTrashID)
			// Only track "custom:" prefixed orphans for auto-cleanup. TRaSH
			// IDs missing here usually mean TRaSH data is empty (Reset
			// state) or a structural restructure — both transient. Customs
			// are local-only; if they're missing, the user deleted them.
			if strings.HasPrefix(cfTrashID, "custom:") {
				plan.DanglingCustomCFs = append(plan.DanglingCustomCFs, cfTrashID)
			}
			continue
		}

		existing, found := existingByName[cfName]
		if !found {
			// Add mode: controls whether missing CFs get created
			switch behavior.AddMode {
			case "do_not_add":
				continue // skip entirely
			case "add_new":
				if lastSyncedSet[cfTrashID] {
					continue // was in last sync — user removed it, respect that
				}
				// genuinely new CF from guide, fall through to create
			}
			plan.CFActions = append(plan.CFActions, CFAction{
				TrashID: cfTrashID,
				Name:    cfName,
				Action:  "create",
			})
			plan.Summary.CFsToCreate++
		} else {
			cfNameToArrID[cfName] = existing.ID
			nameMatches := existing.Name == cfName
			if specsMatch(existing) && nameMatches {
				plan.CFActions = append(plan.CFActions, CFAction{
					TrashID: cfTrashID,
					Name:    cfName,
					Action:  "unchanged",
					ArrID:   existing.ID,
				})
				plan.Summary.CFsUnchanged++
			} else {
				plan.CFActions = append(plan.CFActions, CFAction{
					TrashID: cfTrashID,
					Name:    cfName,
					Action:  "update",
					ArrID:   existing.ID,
				})
				plan.Summary.CFsToUpdate++
			}
		}
	}

	// Also scan cfScoreOverrides for orphan custom-CF refs. Normal flows
	// add custom CFs to req.SelectedCFs as well, so the loop above catches
	// most orphans — but a rule could carry a score-override on a custom
	// CF that's not in SelectedCFs (data drift, sync-history rerun, etc.).
	// De-dupe against what we already collected above.
	if len(cfScoreOverrides) > 0 {
		alreadyDangling := make(map[string]bool, len(plan.DanglingCustomCFs))
		for _, id := range plan.DanglingCustomCFs {
			alreadyDangling[id] = true
		}
		for cfID := range cfScoreOverrides {
			if !strings.HasPrefix(cfID, "custom:") {
				continue
			}
			if _, ok := customCFMap[cfID]; ok {
				continue
			}
			if alreadyDangling[cfID] {
				continue
			}
			plan.DanglingCustomCFs = append(plan.DanglingCustomCFs, cfID)
			alreadyDangling[cfID] = true
		}
	}

	// Plan score assignments
	if req.ArrProfileID > 0 {
		// Update mode: compare against existing profile
		arrProfiles, err := client.ListProfiles()
		if err != nil {
			return nil, fmt.Errorf("list profiles: %w", err)
		}

		var targetProfile *arr.ArrQualityProfile
		for i := range arrProfiles {
			if arrProfiles[i].ID == req.ArrProfileID {
				targetProfile = &arrProfiles[i]
				break
			}
		}
		if targetProfile == nil {
			return nil, fmt.Errorf("target profile no longer exists in Arr (internal ID %d) — it may have been deleted or recreated", req.ArrProfileID)
		}

		plan.ArrProfileName = targetProfile.Name

		// Build current score map
		currentScores := make(map[int]int) // Arr CF ID → score
		for _, fi := range targetProfile.FormatItems {
			currentScores[fi.Format] = fi.Score
		}

		// Plan score changes (using merged set)
		for cfTrashID := range allCFTrashIDs {
			var cfName string
			var desiredScore int

			if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
				cfName = trashCF.Name
				desiredScore = resolveScore(cfTrashID, trashCF, scoreCtx, cfScoreOverrides)
			} else if ccf, ok := customCFMap[cfTrashID]; ok {
				cfName = ccf.Name
				desiredScore = resolveScoreCustom(cfTrashID, ccf, scoreCtx, cfScoreOverrides)
			} else {
				continue
			}

			arrID, hasArrID := cfNameToArrID[cfName]
			if !hasArrID {
				plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
					CFName:   cfName,
					ArrCFID:  0,
					OldScore: 0,
					NewScore: desiredScore,
					Action:   "set",
				})
				plan.Summary.ScoresToSet++
				continue
			}

			currentScore := currentScores[arrID]
			if currentScore == desiredScore {
				plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
					CFName:   cfName,
					ArrCFID:  arrID,
					OldScore: currentScore,
					NewScore: desiredScore,
					Action:   "unchanged",
				})
				plan.Summary.ScoresUnchanged++
			} else if behavior.RemoveMode == "allow_custom" && currentScore != 0 {
				// User has a custom score and we're told to allow it — don't overwrite
				plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
					CFName:   cfName,
					ArrCFID:  arrID,
					OldScore: currentScore,
					NewScore: currentScore, // keep user's score
					Action:   "unchanged",
				})
				plan.Summary.ScoresUnchanged++
			} else {
				action := "update"
				if currentScore == 0 {
					action = "set"
				}
				plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
					CFName:   cfName,
					ArrCFID:  arrID,
					OldScore: currentScore,
					NewScore: desiredScore,
					Action:   action,
				})
				plan.Summary.ScoresToSet++
			}
		}

		// Reset mode: controls what happens to scores for CFs not in the sync set
		if behavior.ResetMode == "reset_to_zero" {
			syncedArrIDs := make(map[int]bool)
			for cfTrashID := range allCFTrashIDs {
				var cfName string
				if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
					cfName = trashCF.Name
				} else if ccf, ok := customCFMap[cfTrashID]; ok {
					cfName = ccf.Name
				}
				if cfName != "" {
					if arrID, ok := cfNameToArrID[cfName]; ok {
						syncedArrIDs[arrID] = true
					}
				}
			}
			// User-pinned Arr CFs (Compare flow's "leave this extra alone") count
			// as synced for the reset pass — same effect as if they were in the
			// trash set, but addressed by Arr CF ID since extras may have no trashId.
			for _, id := range req.KeepArrCFIDs {
				syncedArrIDs[id] = true
			}
			for _, fi := range targetProfile.FormatItems {
				if fi.Score != 0 && !syncedArrIDs[fi.Format] {
					plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
						CFName:   fi.Name,
						ArrCFID:  fi.Format,
						OldScore: fi.Score,
						NewScore: 0,
						Action:   "zero",
					})
					plan.Summary.ScoresToZero++
				}
			}
		}
		// else "do_not_adjust": leave unsynced CF scores as-is

		// Fingerprint-based diff: catches reorder, regroup, and extract drift
		// that a set-based diff misses. Structure override trumps TRaSH items.
		desiredItems := profile.Items
		if len(req.QualityStructure) > 0 {
			desiredItems = req.QualityStructure
		}
		if len(desiredItems) > 0 {
			filtered := FilterArrItemsToDesired(targetProfile.Items, desiredItems)
			ft := FingerprintTrashItems(desiredItems)
			fa := FingerprintArrItems(filtered, false)
			faRev := FingerprintArrItems(filtered, true)
			if ft != fa && ft != faRev {
				plan.Summary.QualityChanged = true
			}
		}
		// Cutoff drift — honors the "__skip__" override.
		if !(req.Overrides != nil && req.Overrides.CutoffQuality != nil && *req.Overrides.CutoffQuality == "__skip__") {
			desiredCutoff := profile.Cutoff
			if req.Overrides != nil && req.Overrides.CutoffQuality != nil {
				desiredCutoff = *req.Overrides.CutoffQuality
			}
			if desiredCutoff != "" && cutoffIDToName(targetProfile.Cutoff, targetProfile.Items) != desiredCutoff {
				plan.Summary.QualityChanged = true
			}
		}

		// Log the current Arr profile snapshot so the trace shows what
		// state we were sync'ing against. Helpful when the user reports
		// "X didn't change" — we can verify what X was at plan-build time.
		curLangName := "Unknown"
		if targetProfile.Language != nil {
			curLangName = targetProfile.Language.Name
		}
		op.Logf("plan: current Arr profile %q — Language=%s MinScore=%d UpgradeAllowed=%v Cutoff=%s",
			targetProfile.Name, curLangName, targetProfile.MinFormatScore, targetProfile.UpgradeAllowed,
			cutoffIDToName(targetProfile.Cutoff, targetProfile.Items))

		// --- Preview: settings changes ---
		// Compute desired settings (same logic as ExecuteSyncPlan)
		desiredMinFormatScore := profile.MinFormatScore
		desiredMinUpgradeFormatScore := profile.MinUpgradeFormatScore
		if desiredMinUpgradeFormatScore < 1 {
			desiredMinUpgradeFormatScore = max(targetProfile.MinUpgradeFormatScore, 1)
		}
		desiredCutoffFormatScore := profile.CutoffFormatScore
		desiredUpgradeAllowed := profile.UpgradeAllowed
		if req.Overrides != nil {
			if req.Overrides.MinFormatScore != nil {
				desiredMinFormatScore = *req.Overrides.MinFormatScore
			}
			if req.Overrides.MinUpgradeFormatScore != nil {
				v := *req.Overrides.MinUpgradeFormatScore
				if v < 1 {
					v = 1
				}
				desiredMinUpgradeFormatScore = v
			}
			if req.Overrides.CutoffFormatScore != nil {
				desiredCutoffFormatScore = *req.Overrides.CutoffFormatScore
			}
			if req.Overrides.UpgradeAllowed != nil {
				desiredUpgradeAllowed = *req.Overrides.UpgradeAllowed
			}
		}
		if targetProfile.MinFormatScore != desiredMinFormatScore {
			plan.SettingsPreview = append(plan.SettingsPreview, fmt.Sprintf("Min Score: %d → %d", targetProfile.MinFormatScore, desiredMinFormatScore))
		}
		if targetProfile.MinUpgradeFormatScore != desiredMinUpgradeFormatScore {
			plan.SettingsPreview = append(plan.SettingsPreview, fmt.Sprintf("Min Upgrade: %d → %d", targetProfile.MinUpgradeFormatScore, desiredMinUpgradeFormatScore))
		}
		if targetProfile.CutoffFormatScore != desiredCutoffFormatScore {
			plan.SettingsPreview = append(plan.SettingsPreview, fmt.Sprintf("Cutoff Score: %d → %d", targetProfile.CutoffFormatScore, desiredCutoffFormatScore))
		}
		if targetProfile.UpgradeAllowed != desiredUpgradeAllowed {
			plan.SettingsPreview = append(plan.SettingsPreview, fmt.Sprintf("Upgrades: %v → %v", targetProfile.UpgradeAllowed, desiredUpgradeAllowed))
		}
		// Language change. Match the pattern used for the other settings:
		// desired = TRaSH default by default, override replaces it. Earlier
		// versions only previewed (and applied) language when an override
		// was sent, so reverting from a previously-overridden value back to
		// the TRaSH default silently no-op'd in Arr.
		desiredLanguage := profile.Language
		if req.Overrides != nil && req.Overrides.Language != nil {
			desiredLanguage = *req.Overrides.Language
		}
		if desiredLanguage != "" {
			prevLang := ""
			if targetProfile.Language != nil {
				prevLang = targetProfile.Language.Name
			}
			if !strings.EqualFold(prevLang, desiredLanguage) {
				if prevLang == "" {
					prevLang = "Unknown"
				}
				plan.SettingsPreview = append(plan.SettingsPreview, fmt.Sprintf("Language: %s → %s", prevLang, desiredLanguage))
			}
			// Log the language decision regardless of whether it's a change.
			// The earlier bug (v2.5.2) was that the engine silently kept the
			// old Arr value when the user reverted to TRaSH default; emitting
			// the desired Language and its source on every plan-build makes
			// that class of bug visible in the trace immediately.
			langSource := "TRaSH default"
			if req.Overrides != nil && req.Overrides.Language != nil {
				langSource = "override"
			}
			op.Logf("plan: language desired=%q (%s) current=%q", desiredLanguage, langSource, prevLang)
		}
		// Cutoff quality name change
		prevCutoffName := cutoffIDToName(targetProfile.Cutoff, targetProfile.Items)
		desiredCutoffName := profile.Cutoff
		if req.Overrides != nil && req.Overrides.CutoffQuality != nil && *req.Overrides.CutoffQuality != "__skip__" {
			desiredCutoffName = *req.Overrides.CutoffQuality
		}
		if desiredCutoffName != "" && prevCutoffName != desiredCutoffName {
			// Cutoff (Upgrade Until) is categorized as Quality in the UI's diff
			// table, so the dry-run banner must use QualityPreview to match —
			// otherwise the same field shows up under "Settings:" in the
			// banner but under "Quality" in the table, which is confusing.
			plan.QualityPreview = append(plan.QualityPreview, fmt.Sprintf("Upgrade Until: %s → %s", prevCutoffName, desiredCutoffName))
		}

		// --- Preview: quality item changes ---
		if len(desiredItems) > 0 {
			// Build old allowed map. Sonarr profiles nest quality items inside
			// quality groups (e.g. HDTV-2160p / SDTV may live inside a parent
			// "WEB 1080p" group), so a flat iteration would miss them and the
			// preview would silently drop legitimate Enabled→Disabled changes
			// for nested items even though the comparison table shows them
			// (handleCompareProfile recurses, this loop must too).
			oldAllowed := make(map[string]bool)
			oldGroups := make(map[string]string)
			var collectOldAllowed func(items []arr.ArrQualityItem, groupName string)
			collectOldAllowed = func(items []arr.ArrQualityItem, groupName string) {
				for _, item := range items {
					name := item.Name
					if name == "" && item.Quality != nil {
						name = item.Quality.Name
					}
					if name != "" {
						oldAllowed[name] = item.Allowed
						if len(item.Items) == 0 {
							oldGroups[name] = groupName
						}
					}
					if len(item.Items) > 0 {
						collectOldAllowed(item.Items, name)
					}
				}
			}
			collectOldAllowed(targetProfile.Items, "")
			// Resolve desired quality items to get Allowed state
			qualityDefs, err := client.ListQualityDefinitions()
			if err == nil {
				qualityByName := make(map[string]*arr.ArrQualityDefinition)
				for i := range qualityDefs {
					qualityByName[qualityDefs[i].Quality.Name] = &qualityDefs[i]
				}
				// Same size map the apply will use, so a preview cannot
				// disagree with what gets written.
				newItems, err := resolveQualityItems(desiredItems, qualityByName, profileQualitySizes(req, ad, instance, qualityDefs))
				if err == nil {
					// Apply legacy flat overrides when no structure override
					if len(req.QualityStructure) == 0 && len(req.QualityOverrides) > 0 {
						for i := range newItems {
							name := newItems[i].Name
							if name == "" && newItems[i].Quality != nil {
								name = newItems[i].Quality.Name
							}
							if override, ok := req.QualityOverrides[name]; ok {
								newItems[i].Allowed = override
							}
						}
					}
					var collectNewState func(items []arr.ArrQualityItem, groupName string)
					collectNewState = func(items []arr.ArrQualityItem, groupName string) {
						for _, item := range items {
							name := item.Name
							if name == "" && item.Quality != nil {
								name = item.Quality.Name
							}
							if name == "" {
								continue
							}

							oldState, exists := oldAllowed[name]
							if exists && oldState != item.Allowed {
								suffix := ""
								if _, isOverride := req.QualityOverrides[name]; isOverride {
									suffix = " (override)"
								}
								if item.Allowed {
									plan.QualityPreview = append(plan.QualityPreview, name+": Disabled → Enabled"+suffix)
								} else {
									plan.QualityPreview = append(plan.QualityPreview, name+": Enabled → Disabled"+suffix)
								}
							}

							if len(item.Items) == 0 {
								oldGrp, grpExists := oldGroups[name]
								if grpExists || oldGrp != "" || groupName != "" {
									if oldGrp != groupName {
										from := oldGrp
										if from == "" {
											from = "ungrouped"
										}
										to := groupName
										if to == "" {
											to = "ungrouped"
										}
										plan.QualityPreview = append(plan.QualityPreview, name+": Group changed from "+from+" to "+to)
									}
								}
							}

							if len(item.Items) > 0 {
								collectNewState(item.Items, name)
							}
						}
					}
					collectNewState(newItems, "")
					if plan.Summary.QualityChanged {
						filtered := FilterArrItemsToDesired(targetProfile.Items, desiredItems)
						drifted := getGroupDriftQualities(filtered, newItems)
						orderCur := getEnabledOrder(filtered, false, drifted)
						orderCurRev := getEnabledOrder(filtered, true, drifted)
						orderTgt := getEnabledOrder(newItems, false, drifted)
						if orderCur != orderTgt && orderCurRev != orderTgt {
							plan.QualityPreview = append(plan.QualityPreview, "Ordering changed (will be restored to profile configuration)")
						}
					}
					// On the versions that keep sizes on the profile, a size is
					// a change to the profile like any other, so the preview
					// has to name it. Same two helpers the apply path uses, on
					// the same resolved items, so a dry run cannot promise
					// something different from what gets written.
					//
					// Placed after the ordering check on purpose: that one
					// reads Summary.QualityChanged, and a size-only change
					// must not make it claim the order moved.
					if changes := diffQualitySizes(collectQualitySizes(targetProfile.Items), collectQualitySizes(newItems)); len(changes) > 0 {
						plan.QualitySizePreview = append(plan.QualitySizePreview, changes...)
						plan.Summary.QualitySizesToSet = len(changes)
						plan.Summary.QualityChanged = true
					}
				}
			}
			// Also handle legacy flat overrides when quality rebuild was skipped
			if len(req.QualityOverrides) > 0 && len(req.QualityStructure) == 0 && len(plan.QualityPreview) == 0 {
				for name, override := range req.QualityOverrides {
					if oldState, exists := oldAllowed[name]; exists && oldState != override {
						if override {
							plan.QualityPreview = append(plan.QualityPreview, name+": Disabled → Enabled (override)")
						} else {
							plan.QualityPreview = append(plan.QualityPreview, name+": Enabled → Disabled (override)")
						}
					}
				}
			}
		}
	} else {
		// Create mode: all scores are "set" actions
		plan.CreateProfile = true
		plan.NewProfileName = req.ProfileName
		if plan.NewProfileName == "" {
			plan.NewProfileName = profile.Name
		}

		// Check that profile name doesn't already exist
		existingProfiles, err := client.ListProfiles()
		if err != nil {
			return nil, fmt.Errorf("list profiles: %w", err)
		}
		for _, ep := range existingProfiles {
			if strings.EqualFold(ep.Name, plan.NewProfileName) {
				return nil, fmt.Errorf("profile %q already exists (ID %d), choose a different name", ep.Name, ep.ID)
			}
		}

		for cfTrashID := range allCFTrashIDs {
			var cfName string
			var desiredScore int

			if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
				cfName = trashCF.Name
				desiredScore = resolveScore(cfTrashID, trashCF, scoreCtx, cfScoreOverrides)
			} else if ccf, ok := customCFMap[cfTrashID]; ok {
				cfName = ccf.Name
				desiredScore = resolveScoreCustom(cfTrashID, ccf, scoreCtx, cfScoreOverrides)
			} else {
				continue
			}
			plan.ScoreActions = append(plan.ScoreActions, ScoreAction{
				CFName:   cfName,
				OldScore: 0,
				NewScore: desiredScore,
				Action:   "set",
			})
			plan.Summary.ScoresToSet++
		}
	}

	// Compute MaxPossibleScore: the post-sync sum of every positive
	// CF score in the profile's formatItems. ScoreActions is the source
	// of truth — it records exactly what each CF's score will be after
	// this plan executes ("set"/"update"/"unchanged" carry NewScore =
	// post-sync value; "zero" carries 0 and naturally drops out of a
	// >0 filter).
	//
	// Caveat for do_not_adjust behavior: CFs that aren't in the managed
	// set keep their current Arr score and aren't recorded in
	// ScoreActions. Those are skipped here, so the value can under-
	// report for users on do_not_adjust. The default behavior
	// (reset_to_zero) covers them — Arr-only CFs become 0 and don't
	// contribute. If do_not_adjust users hit a Min-Score validation
	// surprise we can revisit, but the data plumbing to surface
	// targetProfile.FormatItems at this point is cleaner deferred.
	for _, sa := range plan.ScoreActions {
		if sa.NewScore > 0 {
			plan.Summary.MaxPossibleScore += sa.NewScore
		}
	}

	// Emit a single plan-summary line so the trace shows the engine's
	// final intent. Settings preview lines are joined for grep-friendly
	// retrieval (e.g. searching for "Language: " across logs).
	settings := "(none)"
	if len(plan.SettingsPreview) > 0 {
		settings = strings.Join(plan.SettingsPreview, " | ")
	}
	op.Logf("plan: %d CFs to create, %d update, %d unchanged | %d scores to set, %d to zero | maxPossibleScore=%d | settings: %s",
		plan.Summary.CFsToCreate, plan.Summary.CFsToUpdate, plan.Summary.CFsUnchanged,
		plan.Summary.ScoresToSet, plan.Summary.ScoresToZero, plan.Summary.MaxPossibleScore, settings)

	return plan, nil
}

// --- Execute Sync ---

// SyncResult reports what was actually applied.
type SyncResult struct {
	CFsCreated      int      `json:"cfsCreated"`
	CFsUpdated      int      `json:"cfsUpdated"`
	ScoresUpdated   int      `json:"scoresUpdated"`
	ScoresZeroed    int      `json:"scoresZeroed"`
	QualityUpdated  bool     `json:"qualityUpdated,omitempty"`
	QualityDetails  []string `json:"qualityDetails,omitempty"`  // e.g. "Remux-1080p: Enabled → Disabled"
	CFDetails       []string `json:"cfDetails,omitempty"`       // e.g. "Created: HDR", "Updated: Hulu"
	ScoreDetails    []string `json:"scoreDetails,omitempty"`    // e.g. "BHDStudio: 1000 → 2240"
	SettingsDetails []string `json:"settingsDetails,omitempty"` // e.g. "Cutoff Score: 10000 → 8000"
	// CFSpecDiffs is the Phase 2 structured field-level diff per
	// updated/created CF. Keyed by CF display name (same key as
	// CFCommits) so the History UI can join attribution + diff
	// per row. nil when no diff was computed (e.g. pre-update GET
	// failed) - downstream treats nil as "no spec diff to show".
	CFSpecDiffs    map[string]*CFSpecDiff `json:"cfSpecDiffs,omitempty"`
	// QualitySizesWritten is the size the sync put on each quality, on the
	// versions that keep sizes on the profile. Recorded because the rule only
	// stores a pointer to a set: a set the user deletes later resolves to
	// nothing, so a rerun from history would write no sizes at all, and the
	// history view would have only an id to show. Empty on the versions that
	// keep sizes in the shared list, since nothing is written there.
	QualitySizesWritten map[string]QSOverride `json:"qualitySizesWritten,omitempty"`
	ProfileCreated      bool                  `json:"profileCreated,omitempty"`
	ArrProfileID   int                    `json:"arrProfileId,omitempty"`
	ArrProfileName string                 `json:"arrProfileName,omitempty"`
	Errors         []string               `json:"errors"`
}

// ExecuteSyncPlan applies a previously built sync plan.
// op is the diagnostic operation scope; internal logging (HTTP calls,
// post-apply verify) emits via op.Logf when non-nil.
func ExecuteSyncPlan(ad *AppData, instance Instance, req SyncRequest, plan *SyncPlan, imported *ImportedProfile, customCFs []CustomCF, behavior SyncBehavior, httpClient *http.Client, op *Operation) (*SyncResult, error) {
	if ad == nil {
		return nil, fmt.Errorf("no TRaSH data for %s", instance.Type)
	}

	var profile *TrashQualityProfile
	var scoreCtx string
	var cfScoreOverrides map[string]int

	customCFMap := buildCustomCFMap(customCFs)

	if imported != nil {
		fi := make(map[string]string, len(imported.FormatItems))
		for tid := range imported.FormatItems {
			if cf, ok := ad.CustomFormats[tid]; ok {
				fi[cf.Name] = tid
			} else if ccf, ok := customCFMap[tid]; ok {
				fi[ccf.Name] = tid
			}
		}
		profile = &TrashQualityProfile{
			Name:                  imported.Name,
			UpgradeAllowed:        imported.UpgradeAllowed,
			Cutoff:                imported.Cutoff,
			MinFormatScore:        imported.MinFormatScore,
			CutoffFormatScore:     imported.CutoffScore,
			MinUpgradeFormatScore: imported.MinUpgradeFormatScore,
			Language:              imported.Language,
			Items:                 imported.Qualities,
			FormatItems:           fi,
		}
		scoreCtx = imported.ScoreSet
		cfScoreOverrides = imported.FormatItems
	} else {
		profile = findProfile(ad, req.ProfileTrashID)
		if profile == nil {
			return nil, fmt.Errorf("TRaSH profile not found")
		}
		scoreCtx = profile.TrashScoreSet
	}

	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// Merge per-CF score overrides from request
	if len(req.ScoreOverrides) > 0 {
		if cfScoreOverrides == nil {
			cfScoreOverrides = make(map[string]int)
		}
		for k, v := range req.ScoreOverrides {
			cfScoreOverrides[k] = v
		}
	}

	client := NewArrClientFor(instance, httpClient)
	result := &SyncResult{Errors: []string{}}

	// Track created CF name → Arr ID for score assignment
	createdCFIDs := make(map[string]int)

	// Phase 2.2: capture pre-update Arr CF snapshot for spec-diff
	// attribution. ExecuteSyncPlan re-lists below at line 1028 for
	// the nameToID map, but THAT call sees post-update state. Diff
	// requires the BEFORE snapshot, so we list once more up front.
	// Failure here is non-fatal: missing snapshot = "Updated: X"
	// rows just don't get a spec diff (CFCommits attribution still
	// works on its own).
	existingArrByID := map[int]*arr.ArrCF{}
	existingArrByName := map[string]*arr.ArrCF{}
	if preList, perr := client.ListCustomFormats(); perr == nil {
		for i := range preList {
			existingArrByID[preList[i].ID] = &preList[i]
			existingArrByName[preList[i].Name] = &preList[i]
		}
	}

	// Apply CF creates/updates
	for _, action := range plan.CFActions {
		var arrCF *arr.ArrCF
		if trashCF, ok := ad.CustomFormats[action.TrashID]; ok {
			arrCF = TrashCFToArr(trashCF)
		} else if ccf, ok := customCFMap[action.TrashID]; ok {
			arrCF = CustomCFToArr(ccf)
		} else {
			continue
		}

		switch action.Action {
		case "create":
			created, err := client.CreateCustomFormat(arrCF)
			if err != nil {
				result.Errors = append(result.Errors, friendlyArrErr("create", action.Name, err))
				continue
			}
			createdCFIDs[action.Name] = created.ID
			result.CFsCreated++
			result.CFDetails = append(result.CFDetails, "Created: "+action.Name)
			// Created CFs have no "before" - DiffCFSpecs(nil, after)
			// emits the full spec list as AddedConditions, which the
			// History UI can render as "what TRaSH added in this CF".
			afterCF := arrCFToTrashCF(arrCF)
			if diff := DiffCFSpecs(nil, afterCF); diff.HasAny() {
				if result.CFSpecDiffs == nil {
					result.CFSpecDiffs = map[string]*CFSpecDiff{}
				}
				result.CFSpecDiffs[action.Name] = diff
			}
			time.Sleep(100 * time.Millisecond)

		case "update":
			// Capture the live Arr state before we send the update so
			// the post-sync history row can show what actually shifted.
			// Look up by ID first (stable), name as fallback for the
			// rare case where ID drift happened mid-sync.
			var beforeCF *TrashCF
			if before := existingArrByID[action.ArrID]; before != nil {
				beforeCF = arrCFToTrashCF(before)
			} else if before := existingArrByName[action.Name]; before != nil {
				beforeCF = arrCFToTrashCF(before)
			}
			_, err := client.UpdateCustomFormat(action.ArrID, arrCF)
			if err != nil {
				result.Errors = append(result.Errors, friendlyArrErr("update", action.Name, err))
				continue
			}
			result.CFsUpdated++
			result.CFDetails = append(result.CFDetails, "Updated: "+action.Name)
			if beforeCF != nil {
				afterCF := arrCFToTrashCF(arrCF)
				if diff := DiffCFSpecs(beforeCF, afterCF); diff.HasAny() {
					if result.CFSpecDiffs == nil {
						result.CFSpecDiffs = map[string]*CFSpecDiff{}
					}
					result.CFSpecDiffs[action.Name] = diff
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// Rebuild CF name → Arr ID with newly created CFs
	existingCFs, err := client.ListCustomFormats()
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("re-fetch CFs: %v", err))
		return result, nil
	}
	nameToID := make(map[string]int)
	for _, cf := range existingCFs {
		nameToID[cf.Name] = cf.ID
	}

	if req.ArrProfileID == 0 {
		// Create mode: verify profile name is still unique
		existingProfiles, err := client.ListProfiles()
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("verify profile name: %v", err))
			return result, nil
		}
		profileName := req.ProfileName
		if profileName == "" {
			profileName = profile.Name
		}
		for _, ep := range existingProfiles {
			if strings.EqualFold(ep.Name, profileName) {
				result.Errors = append(result.Errors, fmt.Sprintf("profile %q already exists (ID %d) — created since dry-run", ep.Name, ep.ID))
				return result, nil
			}
		}

		// Build and create new quality profile
		qualityDefs, err := client.ListQualityDefinitions()
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("fetch quality defs: %v", err))
			return result, nil
		}

		var languages []arr.ArrLanguage
		if instance.Type == "radarr" {
			languages, err = client.ListLanguages()
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("fetch languages: %v", err))
				return result, nil
			}
		}

		// Effective CF set for profile creation mirrors BuildSyncPlan:
		// trash_defaults ∪ selectedCFs - excludedCFs. Without this, a
		// fresh-created Arr profile would only carry user opt-ins and miss
		// CFs reached via default-on cf-groups, AND would re-include any
		// CFs the user opted out of via the editor.
		selectedCFsMap := ComputeTrashDefaults(profile, ad)
		for _, id := range req.SelectedCFs {
			selectedCFsMap[id] = true
		}
		for _, id := range req.ExcludedCFs {
			delete(selectedCFsMap, id)
		}

		arrProfile, err := BuildArrProfile(profile, ad, qualityDefs, languages, nameToID, selectedCFsMap, req.ProfileName, cfScoreOverrides, customCFs, req.QualityStructure,
			recordSizesWritten(result, profileQualitySizes(req, ad, instance, qualityDefs)))
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("build profile: %v", err))
			return result, nil
		}

		// Apply user overrides to created profile
		if req.Overrides != nil {
			log.Printf("Sync: applying overrides to new profile — %s", OverrideSummary(req.Overrides))
			if req.Overrides.UpgradeAllowed != nil {
				arrProfile.UpgradeAllowed = *req.Overrides.UpgradeAllowed
			}
			if req.Overrides.MinFormatScore != nil {
				arrProfile.MinFormatScore = *req.Overrides.MinFormatScore
			}
			if req.Overrides.MinUpgradeFormatScore != nil {
				v := *req.Overrides.MinUpgradeFormatScore
				if v < 1 {
					v = 1
				}
				arrProfile.MinUpgradeFormatScore = v
			}
			if req.Overrides.CutoffFormatScore != nil {
				arrProfile.CutoffFormatScore = *req.Overrides.CutoffFormatScore
			}
			if req.Overrides.Language != nil {
				if langs, err := client.ListLanguages(); err == nil {
					for i := range langs {
						if strings.EqualFold(langs[i].Name, *req.Overrides.Language) {
							arrProfile.Language = &langs[i]
							break
						}
					}
				}
			}
			if req.Overrides.CutoffQuality != nil && *req.Overrides.CutoffQuality != "__skip__" {
				if cid, err := resolveCutoff(*req.Overrides.CutoffQuality, arrProfile.Items); err == nil {
					arrProfile.Cutoff = cid
				}
			}
		}

		// Apply legacy flat quality overrides (only if no structure override is in play —
		// structure override is applied earlier inside BuildArrProfile)
		if len(req.QualityOverrides) > 0 && len(req.QualityStructure) == 0 {
			for i := range arrProfile.Items {
				name := arrProfile.Items[i].Name
				if name == "" && arrProfile.Items[i].Quality != nil {
					name = arrProfile.Items[i].Quality.Name
				}
				if override, ok := req.QualityOverrides[name]; ok {
					arrProfile.Items[i].Allowed = override
				}
			}
			// Re-resolve cutoff only if current cutoff quality is now disabled
			currentCutoffAllowed := false
			for _, item := range arrProfile.Items {
				id := 0
				if item.Quality != nil {
					id = item.Quality.ID
				} else {
					id = item.ID
				}
				if id == arrProfile.Cutoff && item.Allowed {
					currentCutoffAllowed = true
					break
				}
			}
			if !currentCutoffAllowed {
				for _, item := range arrProfile.Items {
					if item.Allowed {
						name := item.Name
						if name == "" && item.Quality != nil {
							name = item.Quality.Name
						}
						if cid, err := resolveCutoff(name, arrProfile.Items); err == nil {
							arrProfile.Cutoff = cid
						}
						break
					}
				}
			}
		}

		startCreate := time.Now()
		created, err := client.CreateProfile(arrProfile)
		if err != nil {
			result.Errors = append(result.Errors, friendlyProfileErr("create profile", err))
			op.Logf("HTTP: POST qualityprofile → ERROR in %dms: %s", time.Since(startCreate).Milliseconds(), flattenForLog(redactSecrets(err.Error())))
			return result, nil
		}
		op.Logf("HTTP: POST qualityprofile → 201 Created (id=%d) in %dms", created.ID, time.Since(startCreate).Milliseconds())

		result.ProfileCreated = true
		result.ArrProfileID = created.ID
		result.ArrProfileName = created.Name
		// Count only non-zero scores as actual updates
		for _, fi := range arrProfile.FormatItems {
			if fi.Score != 0 {
				result.ScoresUpdated++
			}
		}
	} else {
		// Update mode: apply score changes to existing profile
		arrProfiles, err := client.ListProfiles()
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("fetch profiles: %v", err))
			return result, nil
		}

		var targetProfile *arr.ArrQualityProfile
		for i := range arrProfiles {
			if arrProfiles[i].ID == req.ArrProfileID {
				targetProfile = &arrProfiles[i]
				break
			}
		}
		if targetProfile == nil {
			result.Errors = append(result.Errors, fmt.Sprintf("target profile no longer exists in Arr (internal ID %d) — it may have been deleted or recreated", req.ArrProfileID))
			return result, nil
		}

		// Snapshot current profile-level settings for change detection
		prevMinFormatScore := targetProfile.MinFormatScore
		prevMinUpgradeFormatScore := targetProfile.MinUpgradeFormatScore
		prevCutoffFormatScore := targetProfile.CutoffFormatScore
		prevUpgradeAllowed := targetProfile.UpgradeAllowed
		var prevLanguageID int
		var prevLanguageName string
		if targetProfile.Language != nil {
			prevLanguageID = targetProfile.Language.ID
			prevLanguageName = targetProfile.Language.Name
		}
		// Snapshot the current quality structure — filtered to items TRaSH manages
		// so the comparison is insensitive to Radarr's unused-tail ordering, which
		// isn't guaranteed across API calls.
		desiredItemsSnapshot := profile.Items
		if len(req.QualityStructure) > 0 {
			desiredItemsSnapshot = req.QualityStructure
		}
		prevCutoffName := cutoffIDToName(targetProfile.Cutoff, targetProfile.Items)

		// Update profile-level settings (cutoff, min scores, upgrade)
		targetProfile.UpgradeAllowed = profile.UpgradeAllowed
		targetProfile.MinFormatScore = profile.MinFormatScore
		targetProfile.CutoffFormatScore = profile.CutoffFormatScore
		if profile.MinUpgradeFormatScore >= 1 {
			targetProfile.MinUpgradeFormatScore = profile.MinUpgradeFormatScore
		} else if targetProfile.MinUpgradeFormatScore < 1 {
			targetProfile.MinUpgradeFormatScore = 1 // Arr requires minimum 1
		}
		// Resolve desired language (override > TRaSH default) and apply
		// unconditionally. Earlier versions only updated the language when
		// an override was sent, which meant reverting a previously-set
		// override back to the TRaSH default silently kept the old Arr
		// value because the frontend skips sending overrides that match
		// the default. Apply the same default-then-override pattern used
		// for the score/upgrade settings above so Language behaves
		// consistently — and only call ListLanguages once per sync.
		desiredLanguageName := profile.Language
		if req.Overrides != nil && req.Overrides.Language != nil {
			desiredLanguageName = *req.Overrides.Language
		}
		if desiredLanguageName != "" {
			if langs, err := client.ListLanguages(); err == nil {
				for i := range langs {
					if strings.EqualFold(langs[i].Name, desiredLanguageName) {
						targetProfile.Language = &langs[i]
						break
					}
				}
			}
		}
		// Apply remaining user overrides (if any). Language is handled
		// above so it is intentionally absent from this block.
		if req.Overrides != nil {
			log.Printf("Sync: applying overrides — %s", OverrideSummary(req.Overrides))
			if req.Overrides.UpgradeAllowed != nil {
				targetProfile.UpgradeAllowed = *req.Overrides.UpgradeAllowed
			}
			if req.Overrides.MinFormatScore != nil {
				targetProfile.MinFormatScore = *req.Overrides.MinFormatScore
			}
			if req.Overrides.MinUpgradeFormatScore != nil {
				v := *req.Overrides.MinUpgradeFormatScore
				if v < 1 {
					v = 1
				}
				targetProfile.MinUpgradeFormatScore = v
			}
			if req.Overrides.CutoffFormatScore != nil {
				targetProfile.CutoffFormatScore = *req.Overrides.CutoffFormatScore
			}
		}
		// Detect profile-level setting changes
		var curLanguageID int
		var curLanguageName string
		if targetProfile.Language != nil {
			curLanguageID = targetProfile.Language.ID
			curLanguageName = targetProfile.Language.Name
		}
		profileSettingsChanged := targetProfile.MinFormatScore != prevMinFormatScore ||
			targetProfile.MinUpgradeFormatScore != prevMinUpgradeFormatScore ||
			targetProfile.CutoffFormatScore != prevCutoffFormatScore ||
			targetProfile.UpgradeAllowed != prevUpgradeAllowed ||
			curLanguageID != prevLanguageID

		// Determine cutoff name (resolved to ID later, after quality items rebuild)
		// CutoffQuality "__skip__" means don't touch cutoff at all
		cutoffName := profile.Cutoff
		skipCutoff := false
		if req.Overrides != nil && req.Overrides.CutoffQuality != nil {
			if *req.Overrides.CutoffQuality == "__skip__" {
				skipCutoff = true
			} else {
				cutoffName = *req.Overrides.CutoffQuality
			}
		}

		// Resolve effective set the same way BuildSyncPlan does, so score
		// assignment + reset-mode operate on the same CFs the plan touched.
		// trash_defaults includes default-on group CFs naturally — no need
		// for ad-hoc expansion. ExcludedCFs are subtracted to honor opt-outs.
		allTrashIDs := ComputeTrashDefaults(profile, ad)
		for _, cfTrashID := range req.SelectedCFs {
			allTrashIDs[cfTrashID] = true
		}
		for _, cfTrashID := range req.ExcludedCFs {
			delete(allTrashIDs, cfTrashID)
		}

		// Build current score map for allow_custom check
		currentScores := make(map[int]int)
		for _, fi := range targetProfile.FormatItems {
			currentScores[fi.Format] = fi.Score
		}

		// Update scores in the profile
		scoreMap := make(map[int]int) // Arr CF ID → desired score
		for cfTrashID := range allTrashIDs {
			var cfName string
			var score int
			if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
				cfName = trashCF.Name
				score = resolveScore(cfTrashID, trashCF, scoreCtx, cfScoreOverrides)
			} else if ccf, ok := customCFMap[cfTrashID]; ok {
				cfName = ccf.Name
				score = resolveScoreCustom(cfTrashID, ccf, scoreCtx, cfScoreOverrides)
			} else {
				continue
			}
			arrID, ok := nameToID[cfName]
			if !ok {
				continue
			}
			// allow_custom: preserve non-zero user scores
			if behavior.RemoveMode == "allow_custom" {
				if cur, exists := currentScores[arrID]; exists && cur != 0 && cur != score {
					continue // user has custom score, skip
				}
			}
			scoreMap[arrID] = score
		}

		// Merge into existing formatItems
		updated := false
		for i := range targetProfile.FormatItems {
			fi := &targetProfile.FormatItems[i]
			if newScore, ok := scoreMap[fi.Format]; ok {
				if fi.Score != newScore {
					// Neutral wording for the two zero-boundary cases —
					// 0 → X doesn't imply the CF was "deactivated" before
					// (it simply wasn't in the profile's effective set
					// yet, e.g. TRaSH made it default for this profile in
					// a cf-group restructure), and X → 0 doesn't imply
					// removal from TRaSH (it may still live in the group
					// as opt-in, just not scored here anymore). Genuine
					// score changes between two non-zero values keep the
					// explicit "before → after" form.
					var detail string
					switch {
					case fi.Score == 0 && newScore != 0:
						detail = fmt.Sprintf("Score set: %s (%+d)", fi.Name, newScore)
					case fi.Score != 0 && newScore == 0:
						detail = fmt.Sprintf("Score cleared: %s (was %+d)", fi.Name, fi.Score)
					default:
						detail = fmt.Sprintf("%s: %+d → %+d", fi.Name, fi.Score, newScore)
					}
					result.ScoreDetails = append(result.ScoreDetails, detail)
					fi.Score = newScore
					updated = true
					result.ScoresUpdated++
				}
				delete(scoreMap, fi.Format)
			}
		}
		// Add new format items for CFs not yet in the profile
		for cfID, score := range scoreMap {
			name := ""
			for _, cf := range existingCFs {
				if cf.ID == cfID {
					name = cf.Name
					break
				}
			}
			targetProfile.FormatItems = append(targetProfile.FormatItems, arr.ArrProfileFormatItem{
				Format: cfID,
				Name:   name,
				Score:  score,
			})
			updated = true
			result.ScoresUpdated++
			// The CF had no FormatItem in the Arr profile yet, so this is a
			// 0 → score transition. Record the same "Score set" detail the
			// existing-item path emits for the zero-boundary case above —
			// without it this branch pushes a real score change to Arr while
			// reporting an empty detail list, which surfaces to the user as a
			// "No changes" toast even though the profile was updated.
			if score != 0 {
				result.ScoreDetails = append(result.ScoreDetails, fmt.Sprintf("Score set: %s (%+d)", name, score))
			}
		}

		// Reset mode: zero out extra CFs not in the sync set
		if behavior.ResetMode == "reset_to_zero" {
			syncedArrIDs := make(map[int]bool)
			for cfTrashID := range allTrashIDs {
				var cfName string
				if trashCF, ok := ad.CustomFormats[cfTrashID]; ok {
					cfName = trashCF.Name
				} else if ccf, ok := customCFMap[cfTrashID]; ok {
					cfName = ccf.Name
				}
				if cfName != "" {
					if arrID, ok := nameToID[cfName]; ok {
						syncedArrIDs[arrID] = true
					}
				}
			}
			// User-pinned Arr CFs (Compare flow's "leave this extra alone") count
			// as synced for the reset pass — same effect as if they were in the
			// trash set, but addressed by Arr CF ID since extras may have no trashId.
			for _, id := range req.KeepArrCFIDs {
				syncedArrIDs[id] = true
			}
			for i := range targetProfile.FormatItems {
				fi := &targetProfile.FormatItems[i]
				if fi.Score != 0 && !syncedArrIDs[fi.Format] {
					result.ScoreDetails = append(result.ScoreDetails, fmt.Sprintf("%s: %d → 0 (reset - no longer in profile)", fi.Name, fi.Score))
					fi.Score = 0
					updated = true
					result.ScoresZeroed++
				}
			}
		}

		// Update quality items from TRaSH profile (or from structure override if set)
		if len(profile.Items) > 0 || len(req.QualityStructure) > 0 {
			qualityDefs, err := client.ListQualityDefinitions()
			if err != nil {
				log.Printf("Sync: failed to fetch quality defs: %v", err)
				result.Errors = append(result.Errors, fmt.Sprintf("fetch quality defs: %v", err))
			} else {
				qualityByName := make(map[string]*arr.ArrQualityDefinition)
				for i := range qualityDefs {
					qualityByName[qualityDefs[i].Quality.Name] = &qualityDefs[i]
				}
				// Build old allowed map for comparison. Recurses into nested
				// quality groups (Sonarr profiles often nest items inside
				// parent groups, e.g. HDTV-2160p / SDTV inside a "WEB 1080p"
				// parent). Symmetric with BuildSyncPlan's collectOldAllowed —
				// if dry-run preview reports a per-item change, the apply
				// must record the same change in QualityDetails or the
				// sync-history rendering diverges from what the user saw.
				oldAllowed := make(map[string]bool)
				oldGroups := make(map[string]string)
				var collectOldAllowed func(items []arr.ArrQualityItem, groupName string)
				collectOldAllowed = func(items []arr.ArrQualityItem, groupName string) {
					for _, item := range items {
						name := item.Name
						if name == "" && item.Quality != nil {
							name = item.Quality.Name
						}
						if name != "" {
							oldAllowed[name] = item.Allowed
							if len(item.Items) == 0 {
								oldGroups[name] = groupName
							}
						}
						if len(item.Items) > 0 {
							collectOldAllowed(item.Items, name)
						}
					}
				}
				collectOldAllowed(targetProfile.Items, "")

				// Source: structure override trumps TRaSH items.
				itemsSource := profile.Items
				usingStructureOverride := len(req.QualityStructure) > 0
				if usingStructureOverride {
					itemsSource = req.QualityStructure
				}

				// What the instance has now, taken before the rebuild
				// replaces targetProfile.Items. Needed because a size change
				// produces no QualityDetails entry and no other delta, so
				// without comparing it the updated flag stayed false and a
				// size-only change was never sent: the branch below logged
				// "no profile changes to send" and the user saw "No changes".
				// It only appeared to work when the sync happened to change
				// something else as well.
				oldSizes := collectQualitySizes(targetProfile.Items)

				newItems, err := resolveQualityItems(itemsSource, qualityByName,
					recordSizesWritten(result, profileQualitySizes(req, ad, instance, qualityDefs)))
				if err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("resolve quality items: %v", err))
				} else {
					// Apply legacy flat overrides only when no structure override is present.
					// Structure override is already the user's final desired state — no further mutation needed.
					if !usingStructureOverride && len(req.QualityOverrides) > 0 {
						for i := range newItems {
							name := newItems[i].Name
							if name == "" && newItems[i].Quality != nil {
								name = newItems[i].Quality.Name
							}
							if override, ok := req.QualityOverrides[name]; ok {
								newItems[i].Allowed = override
							}
						}
					}

					// Track quality changes (comparing Arr state vs desired final state)
					var collectNewState func(items []arr.ArrQualityItem, groupName string)
					collectNewState = func(items []arr.ArrQualityItem, groupName string) {
						for _, item := range items {
							name := item.Name
							if name == "" && item.Quality != nil {
								name = item.Quality.Name
							}
							if name == "" {
								continue
							}

							oldState, exists := oldAllowed[name]
							if exists && oldState != item.Allowed {
								suffix := ""
								if _, isOverride := req.QualityOverrides[name]; isOverride {
									suffix = " (override)"
								}
								if item.Allowed {
									result.QualityDetails = append(result.QualityDetails, name+": Disabled → Enabled"+suffix)
								} else {
									result.QualityDetails = append(result.QualityDetails, name+": Enabled → Disabled"+suffix)
								}
							}

							if len(item.Items) == 0 {
								oldGrp, grpExists := oldGroups[name]
								if grpExists || oldGrp != "" || groupName != "" {
									if oldGrp != groupName {
										from := oldGrp
										if from == "" {
											from = "ungrouped"
										}
										to := groupName
										if to == "" {
											to = "ungrouped"
										}
										result.QualityDetails = append(result.QualityDetails, name+": Group changed from "+from+" to "+to)
									}
								}
							}

							if len(item.Items) > 0 {
								collectNewState(item.Items, name)
							}
						}
					}
					collectNewState(newItems, "")

					filteredSnapshot := FilterArrItemsToDesired(targetProfile.Items, desiredItemsSnapshot)
					driftedSnapshot := getGroupDriftQualities(filteredSnapshot, newItems)
					orderCur := getEnabledOrder(filteredSnapshot, false, driftedSnapshot)
					orderCurRev := getEnabledOrder(filteredSnapshot, true, driftedSnapshot)
					orderTgt := getEnabledOrder(newItems, false, driftedSnapshot)
					if orderCur != orderTgt && orderCurRev != orderTgt {
						result.QualityDetails = append(result.QualityDetails, "Ordering changed (will be restored to profile configuration)")
						result.QualityUpdated = true
						updated = true
					}

					usedQualities := make(map[int]bool)
					collectUsedQualities(newItems, usedQualities)
					unused := make([]arr.ArrQualityItem, 0)
					for _, def := range qualityDefs {
						if !usedQualities[def.Quality.ID] {
							unused = append(unused, arr.ArrQualityItem{
								Quality: &arr.ArrQualityRef{ID: def.Quality.ID, Name: def.Quality.Name},
								Items:   []arr.ArrQualityItem{},
								Allowed: false,
							})
						}
					}
					// Sort unused by quality ID for deterministic ordering. Radarr's
					// definition list order isn't guaranteed across API calls, so
					// without this the structure fingerprint could produce false
					// positives and trigger no-op PUTs on every sync.
					sort.SliceStable(unused, func(i, j int) bool {
						return unused[i].Quality.ID < unused[j].Quality.ID
					})
					for i, j := 0, len(newItems)-1; i < j; i, j = i+1, j-1 {
						newItems[i], newItems[j] = newItems[j], newItems[i]
					}
					targetProfile.Items = append(unused, newItems...)
					if len(result.QualityDetails) > 0 {
						result.QualityUpdated = true
						updated = true
					}
					// Sizes, compared by quality name against the snapshot.
					// One line per quality so the toast and the sync history
					// say what moved rather than just that something did.
					if changes := diffQualitySizes(oldSizes, collectQualitySizes(targetProfile.Items)); len(changes) > 0 {
						result.QualityDetails = append(result.QualityDetails, changes...)
						result.QualityUpdated = true
						updated = true
					}
					source := "TRaSH"
					if usingStructureOverride {
						source = "override"
					}
					log.Printf("Sync: updated quality items: %d items (%d from %s, %d unused)",
						len(targetProfile.Items), len(newItems), source, len(unused))
				}
			}
		}

		// Apply legacy flat quality overrides for cases where quality rebuild was skipped
		// (overrides are already baked into newItems when rebuild runs).
		// Structure override always rebuilds, so this fallback is legacy-only.
		if len(req.QualityOverrides) > 0 && len(req.QualityStructure) == 0 {
			for i := range targetProfile.Items {
				name := targetProfile.Items[i].Name
				if name == "" && targetProfile.Items[i].Quality != nil {
					name = targetProfile.Items[i].Quality.Name
				}
				if override, ok := req.QualityOverrides[name]; ok {
					if targetProfile.Items[i].Allowed != override {
						targetProfile.Items[i].Allowed = override
						if override {
							result.QualityDetails = append(result.QualityDetails, name+": Disabled → Enabled (override)")
						} else {
							result.QualityDetails = append(result.QualityDetails, name+": Enabled → Disabled (override)")
						}
						result.QualityUpdated = true
						updated = true
					}
				}
			}
		}

		// Resolve cutoff after quality items rebuild so the ID matches the final item set
		if !skipCutoff {
			// Check if the desired cutoff quality is still allowed
			cutoffAllowed := false
			if cutoffName != "" {
				for _, item := range targetProfile.Items {
					name := item.Name
					if name == "" && item.Quality != nil {
						name = item.Quality.Name
					}
					if name == cutoffName && item.Allowed {
						cutoffAllowed = true
						break
					}
				}
			}
			// If cutoff quality was disabled (or empty), pick first allowed
			if cutoffName == "" || !cutoffAllowed {
				if cutoffName != "" {
					log.Printf("Sync: cutoff %q is disabled, selecting first allowed quality", cutoffName)
				}
				cutoffName = ""
				for _, item := range targetProfile.Items {
					if item.Allowed {
						if item.Name != "" {
							cutoffName = item.Name
						} else if item.Quality != nil {
							cutoffName = item.Quality.Name
						}
						break
					}
				}
			}
			if cutoffName != "" {
				if cid, err := resolveCutoff(cutoffName, targetProfile.Items); err == nil {
					if cid != targetProfile.Cutoff {
						log.Printf("Sync: cutoff resolved %q → %d (was %d)", cutoffName, cid, targetProfile.Cutoff)
						targetProfile.Cutoff = cid
						updated = true
						if prevCutoffName != cutoffName {
							// Cutoff is a Quality concept (categorized under
							// Quality in the diff table + dry-run banner).
							// BuildSyncPlan emits this same delta to
							// QualityPreview; mirror that here so sync history
							// rendering matches what the dry-run banner showed.
							result.QualityDetails = append(result.QualityDetails,
								fmt.Sprintf("Upgrade Until: %s → %s", prevCutoffName, cutoffName))
						}
					}
				} else {
					log.Printf("Warning: could not resolve cutoff %q: %v", cutoffName, err)
				}
			}
		}

		// Extract-from-group drift is already captured above.

		if profileSettingsChanged {
			updated = true
			// Resolve language for log/details — prevLanguageName/curLanguageName
			// fall back to the ID when the API didn't surface a name (rare).
			fmtLang := func(name string, id int) string {
				if name != "" {
					return name
				}
				if id == 0 {
					return "<none>"
				}
				return fmt.Sprintf("ID %d", id)
			}
			log.Printf("Sync: profile settings changed (minScore=%d→%d, minUpgrade=%d→%d, cutoffScore=%d→%d, upgrade=%v→%v, language=%s→%s)",
				prevMinFormatScore, targetProfile.MinFormatScore,
				prevMinUpgradeFormatScore, targetProfile.MinUpgradeFormatScore,
				prevCutoffFormatScore, targetProfile.CutoffFormatScore,
				prevUpgradeAllowed, targetProfile.UpgradeAllowed,
				fmtLang(prevLanguageName, prevLanguageID), fmtLang(curLanguageName, curLanguageID))
			if targetProfile.MinFormatScore != prevMinFormatScore {
				result.SettingsDetails = append(result.SettingsDetails, fmt.Sprintf("Min Score: %d → %d", prevMinFormatScore, targetProfile.MinFormatScore))
			}
			if targetProfile.MinUpgradeFormatScore != prevMinUpgradeFormatScore {
				result.SettingsDetails = append(result.SettingsDetails, fmt.Sprintf("Min Upgrade: %d → %d", prevMinUpgradeFormatScore, targetProfile.MinUpgradeFormatScore))
			}
			if targetProfile.CutoffFormatScore != prevCutoffFormatScore {
				result.SettingsDetails = append(result.SettingsDetails, fmt.Sprintf("Cutoff Score: %d → %d", prevCutoffFormatScore, targetProfile.CutoffFormatScore))
			}
			if targetProfile.UpgradeAllowed != prevUpgradeAllowed {
				result.SettingsDetails = append(result.SettingsDetails, fmt.Sprintf("Upgrades: %v → %v", prevUpgradeAllowed, targetProfile.UpgradeAllowed))
			}
			if curLanguageID != prevLanguageID {
				result.SettingsDetails = append(result.SettingsDetails, fmt.Sprintf("Language: %s → %s", fmtLang(prevLanguageName, prevLanguageID), fmtLang(curLanguageName, curLanguageID)))
			}
		}

		if updated {
			log.Printf("Sync: sending profile update to %s (quality=%v, items=%d, formatItems=%d)",
				instance.Name, result.QualityUpdated, len(targetProfile.Items), len(targetProfile.FormatItems))
			start := time.Now()
			if err := client.UpdateProfile(targetProfile); err != nil {
				log.Printf("Sync: profile update failed: %v", err)
				result.Errors = append(result.Errors, friendlyProfileErr("update profile", err))
				op.Logf("HTTP: PUT qualityprofile id=%d → ERROR in %dms: %s", targetProfile.ID, time.Since(start).Milliseconds(), flattenForLog(redactSecrets(err.Error())))
			} else {
				log.Printf("Sync: profile update successful")
				op.Logf("HTTP: PUT qualityprofile id=%d → 200 OK in %dms", targetProfile.ID, time.Since(start).Milliseconds())
				// Post-apply verify: re-fetch the profile and log the
				// resulting Language/MinScore/etc so the trace can prove
				// Arr accepted the change. Re-fetch is best-effort —
				// failure here doesn't undo the apply.
				if verified, err := client.ListProfiles(); err == nil {
					for i := range verified {
						if verified[i].ID == targetProfile.ID {
							vp := verified[i]
							lang := "Unknown"
							if vp.Language != nil {
								lang = vp.Language.Name
							}
							op.Logf("verify: post-apply Arr state — Language=%s MinScore=%d UpgradeAllowed=%v",
								lang, vp.MinFormatScore, vp.UpgradeAllowed)
							break
						}
					}
				}
			}
		} else {
			log.Printf("Sync: no profile changes to send")
			op.Logf("apply: no profile changes to send")
		}
	}

	return result, nil
}

// --- Profile Builder ---

// BuildArrProfile converts a TRaSH quality profile into a full Arr quality profile
// ready for creation via the API.
func BuildArrProfile(
	profile *TrashQualityProfile,
	ad *AppData,
	qualityDefs []arr.ArrQualityDefinition,
	languages []arr.ArrLanguage,
	cfNameToID map[string]int,
	selectedCFs map[string]bool,
	profileName string,
	cfScoreOverrides map[string]int,
	customCFs []CustomCF,
	qualityStructureOverride []QualityItem,
	qualitySizes map[string]QualitySizeTriple,
) (*arr.ArrQualityProfile, error) {
	// Build quality name → definition map
	qualityByName := make(map[string]*arr.ArrQualityDefinition)
	for i := range qualityDefs {
		qualityByName[qualityDefs[i].Quality.Name] = &qualityDefs[i]
	}

	// Resolve quality items: structure override trumps TRaSH items.
	// When set, the override is the user's frozen snapshot of the quality structure
	// (rebuilt by the Edit Groups editor) and replaces TRaSH's items entirely.
	itemsSource := profile.Items
	if len(qualityStructureOverride) > 0 {
		itemsSource = qualityStructureOverride
	}
	items, err := resolveQualityItems(itemsSource, qualityByName, qualitySizes)
	if err != nil {
		return nil, fmt.Errorf("resolve quality items: %w", err)
	}

	// Add unused qualities as allowed: false (Arr requires complete list)
	// Arr API: items[0] = lowest priority (bottom of UI), items[last] = highest (top of UI)
	// So: unused qualities first, then profile items in reverse order (highest priority last)
	usedQualities := make(map[int]bool)
	collectUsedQualities(items, usedQualities)
	unused := make([]arr.ArrQualityItem, 0)
	for _, def := range qualityDefs {
		if !usedQualities[def.Quality.ID] {
			unused = append(unused, arr.ArrQualityItem{
				Quality: &arr.ArrQualityRef{
					ID:         def.Quality.ID,
					Name:       def.Quality.Name,
					Source:     def.Quality.Source,
					Resolution: def.Quality.Resolution,
					Modifier:   def.Quality.Modifier,
				},
				Items:   []arr.ArrQualityItem{},
				Allowed: false,
			})
		}
	}
	// Deterministic unused order — see rebuild path for rationale.
	sort.SliceStable(unused, func(i, j int) bool {
		return unused[i].Quality.ID < unused[j].Quality.ID
	})
	// Reverse profile items so first-in-YAML (highest priority) ends up last in array (top of UI)
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	items = append(unused, items...)

	// Resolve cutoff name → numeric ID.
	// If cutoff is empty, default to the first allowed quality group/item.
	// When a quality structure override is active, the original TRaSH cutoff may
	// no longer exist in the overridden items (user merged/renamed/deleted the
	// group it pointed to). In that case fall back to first-allowed here — the
	// caller's post-build override logic (req.Overrides.CutoffQuality) will set
	// the real cutoff afterwards.
	cutoffName := profile.Cutoff
	pickFirstAllowed := func() string {
		for _, item := range items {
			if item.Allowed {
				if item.Name != "" {
					return item.Name
				} else if item.Quality != nil {
					return item.Quality.Name
				}
			}
		}
		return ""
	}
	if cutoffName == "" {
		cutoffName = pickFirstAllowed()
	}
	cutoffID, err := resolveCutoff(cutoffName, items)
	if err != nil {
		if len(qualityStructureOverride) > 0 {
			// Original TRaSH cutoff isn't in the overridden structure — try first allowed.
			fallback := pickFirstAllowed()
			if fallback != "" {
				if cid, ferr := resolveCutoff(fallback, items); ferr == nil {
					cutoffID = cid
					err = nil
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("resolve cutoff: %w", err)
		}
	}

	// Build FormatItems from CFs + scores
	scoreCtx := profile.TrashScoreSet
	if scoreCtx == "" {
		scoreCtx = "default"
	}

	// selectedCFs is the resolved effective set (trash_defaults ∪ opt-ins − opt-outs)
	// computed by the caller via ComputeTrashDefaults. profile.FormatItems is already
	// folded into selectedCFs there, so unioning it again would re-include CFs the
	// caller explicitly subtracted via ExcludedCFs. Trust the caller's set; if a CF
	// is missing from selectedCFs it's intentional (opt-out or demoted by TRaSH).
	allTrashIDs := make(map[string]bool, len(selectedCFs))
	for trashID := range selectedCFs {
		allTrashIDs[trashID] = true
	}

	customCFMap := buildCustomCFMap(customCFs)

	formatItems := make([]arr.ArrProfileFormatItem, 0)
	for trashID := range allTrashIDs {
		var cfName string
		var score int

		if cf, ok := ad.CustomFormats[trashID]; ok {
			cfName = cf.Name
			score = resolveScore(trashID, cf, scoreCtx, cfScoreOverrides)
		} else if ccf, ok := customCFMap[trashID]; ok {
			cfName = ccf.Name
			score = resolveScoreCustom(trashID, ccf, scoreCtx, cfScoreOverrides)
		} else {
			continue
		}

		arrID, ok := cfNameToID[cfName]
		if !ok {
			continue
		}
		formatItems = append(formatItems, arr.ArrProfileFormatItem{
			Format: arrID,
			Name:   cfName,
			Score:  score,
		})
	}

	// Radarr requires ALL CFs present in FormatItems — add missing ones with score 0
	includedCFs := make(map[int]bool)
	for _, fi := range formatItems {
		includedCFs[fi.Format] = true
	}
	for cfName, cfID := range cfNameToID {
		if !includedCFs[cfID] {
			formatItems = append(formatItems, arr.ArrProfileFormatItem{
				Format: cfID,
				Name:   cfName,
				Score:  0,
			})
		}
	}

	// Resolve language (Radarr only)
	var lang *arr.ArrLanguage
	if languages != nil {
		langByName := make(map[string]*arr.ArrLanguage)
		for i := range languages {
			langByName[strings.ToLower(languages[i].Name)] = &languages[i]
		}
		langName := profile.Language
		if langName == "" {
			langName = "Original"
		}
		if l, ok := langByName[strings.ToLower(langName)]; ok {
			lang = l
		} else {
			log.Printf("Warning: language %q not found, falling back to Original", langName)
			if l, ok := langByName["original"]; ok {
				lang = l
			} else if l, ok := langByName["any"]; ok {
				lang = l
			}
		}
	}

	name := profileName
	if name == "" {
		name = profile.Name
	}

	minUpgrade := profile.MinUpgradeFormatScore
	if minUpgrade < 1 {
		minUpgrade = 1 // Arr requires minimum 1
	}

	return &arr.ArrQualityProfile{
		Name:                  name,
		UpgradeAllowed:        profile.UpgradeAllowed,
		Cutoff:                cutoffID,
		MinFormatScore:        profile.MinFormatScore,
		CutoffFormatScore:     profile.CutoffFormatScore,
		MinUpgradeFormatScore: minUpgrade,
		FormatItems:           formatItems,
		Items:                 items,
		Language:              lang,
	}, nil
}

// friendlyArrErr translates known Arr API errors into actionable messages.
// Catches the name-uniqueness constraint that fires when clonarr tries to
// rename one CF to a name already taken by a different CF in the same Arr
// instance (typical when the user has both "720p" and "720P" CFs and the
// rule's matching tries to converge them). The match is case-insensitive
// + lowercase-substring so it survives Arr-version wording variants like
// "Must be unique", "must be unique", "Name must be unique.", and nested
// FluentValidation messages.
//
// For other Arr errors that come back as a structured FluentValidation
// JSON body — `[{"propertyName":"","errorMessage":"...","severity":"error"}]`
// — we extract the `errorMessage` field(s) so the user-facing toast
// shows plain text instead of raw JSON. Non-JSON errors fall through to
// the original "%v" formatting.
func friendlyArrErr(verb, cfName string, err error) string {
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "must be unique") {
		return fmt.Sprintf("%s %s failed: another CF with the same name (case-insensitive) already exists in Arr. Resolve in Arr — delete one of the duplicate CFs, or rename them so they differ by more than just case — then re-sync.", verb, cfName)
	}
	if extracted := extractArrErrorMessages(msg); extracted != "" {
		return fmt.Sprintf("%s %s failed: %s", verb, cfName, extracted)
	}
	return fmt.Sprintf("%s %s: %v", verb, cfName, err)
}

// friendlyProfileErr formats an Arr error from CreateProfile or
// UpdateProfile so the user-facing message is the FluentValidation
// errorMessage(s) rather than the raw JSON body. Falls back to the
// usual `<verb>: %v` shape for non-JSON errors. Used at the two
// profile-level Arr call sites where there's no per-CF "name" to
// include in the prefix — that case is what friendlyArrErr handles.
func friendlyProfileErr(verb string, err error) string {
	msg := err.Error()
	if extracted := extractArrErrorMessages(msg); extracted != "" {
		if arrServerFault(msg) {
			return fmt.Sprintf("%s failed: Arr hit an internal error: %s. This is a fault in Arr rather than something in the rule, so the sync stays enabled and will retry.", verb, extracted)
		}
		return fmt.Sprintf("%s failed: %s", verb, extracted)
	}
	return fmt.Sprintf("%s: %v", verb, err)
}

// IsUserConfigError classifies an Arr-returned error as something the
// user can fix by editing their rule (auto-disable is appropriate) vs
// a transient or external problem (auto-disable would be wrong). Only
// 400/409 — FluentValidation rejections and uniqueness conflicts —
// count as user-config. 5xx server blips, 401/403 auth issues, ListX
// fetch failures, and unwrapped network/IO errors are all transient
// and should NOT trigger auto-disable.
//
// Used by the auto-disable paths in handleApply and runAutoSyncRule.
// If ALL errors in result.Errors are user-config, disabling is safe.
// If ANY error is transient, we keep the rule enabled so it retries
// next tick (and surface the error via LastSyncError for visibility).
//
// Detection works on the error-string convention `HTTP %d: ...` that
// arr.NewArrClient produces. Errors without that prefix are treated as
// transient (network/IO/unwrapped) since they didn't make it to a
// well-formed Arr response.
func IsUserConfigError(s string) bool {
	idx := strings.Index(s, "HTTP ")
	if idx < 0 {
		return false // no HTTP prefix → likely transient
	}
	rest := s[idx+5:]
	if len(rest) < 3 {
		return false
	}
	code := rest[:3]
	switch code {
	case "400", "409", "422":
		// Status alone is not enough. Sonarr v5 answers at least one
		// unhandled exception with 400 rather than 500: writing a quality
		// profile whose minFormatScore exceeds the achievable score makes its
		// validator take Max over an empty sequence when the instance has no
		// custom formats, and it throws. Disabling the rule for that would be
		// wrong twice over, since there is nothing in the rule to correct and
		// the next sync would succeed as soon as a custom format exists.
		if arrServerFault(s) {
			return false
		}
		return true // bad request / conflict / unprocessable — user config
	}
	return false
}

// arrServerFault reports whether an Arr error body is an unhandled exception
// rather than a validation rejection.
//
// The two shapes are distinct. A validation failure comes back as
// FluentValidation entries carrying `errorMessage`. An unhandled exception
// comes back as `{"message": "...", "description": "<.NET stack trace>"}`, and
// a validation body never carries `description`. Requiring the exception
// marker as well keeps this narrow: a body with a description but no stack
// trace is still treated as the user's to fix.
//
// Erring toward "not user config" is the safe direction here. A rule left
// enabled retries and surfaces the error; a rule disabled by mistake needs the
// user to notice and turn it back on.
func arrServerFault(body string) bool {
	if !strings.Contains(body, `"description"`) {
		return false
	}
	return strings.Contains(body, "Exception:") || strings.Contains(body, "System.")
}

// AllUserConfigErrors returns true when every entry in errs is a
// user-config error per IsUserConfigError. An empty slice returns
// false — no errors means no disable decision needed in the first
// place.
func AllUserConfigErrors(errs []string) bool {
	if len(errs) == 0 {
		return false
	}
	for _, e := range errs {
		if !IsUserConfigError(e) {
			return false
		}
	}
	return true
}

// extractArrErrorMessages tries to pull the human-readable errorMessage
// fields out of an Arr FluentValidation JSON response embedded in an
// error string. Returns "" when the input isn't JSON or doesn't match
// the expected shape, signalling the caller to use a fallback format.
//
// The Arr error-string convention is `HTTP 4xx: <body>` so we strip the
// HTTP-status prefix before parsing. Multiple errorMessage fields are
// joined with "; " so a single toast surfaces every issue at once.
func extractArrErrorMessages(s string) string {
	body := s
	// Strip "HTTP NNN: " prefix added by the Arr client wrapper.
	if idx := strings.Index(body, "HTTP "); idx >= 0 {
		if colon := strings.Index(body[idx:], ": "); colon > 0 {
			body = body[idx+colon+2:]
		}
	}
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "[") && !strings.HasPrefix(body, "{") {
		return ""
	}
	type arrFluent struct {
		PropertyName string `json:"propertyName"`
		ErrorMessage string `json:"errorMessage"`
		Severity     string `json:"severity"`
	}
	var multi []arrFluent
	if err := json.Unmarshal([]byte(body), &multi); err == nil && len(multi) > 0 {
		messages := make([]string, 0, len(multi))
		for _, e := range multi {
			if e.ErrorMessage != "" {
				messages = append(messages, e.ErrorMessage)
			}
		}
		if len(messages) > 0 {
			return strings.Join(messages, "; ")
		}
	}
	var single arrFluent
	if err := json.Unmarshal([]byte(body), &single); err == nil && single.ErrorMessage != "" {
		return single.ErrorMessage
	}
	// Not a validation body. Arr answers an unhandled exception with
	// `{"message": "...", "description": "<stack trace>"}`, and without this
	// the user was shown the raw body: a truncated fragment of a .NET stack
	// trace in a toast.
	return arrGenericMessage(body)
}

// arrGenericMessage pulls the `message` field out of Arr's generic error body,
// which is what Arr answers with when a request hits an unhandled exception
// instead of a validation rule.
//
// Deliberately a string scan rather than a JSON parse. The callers receive a
// body already truncated to 200 runes by the Arr client (see UpdateProfile),
// and Arr pretty-prints this shape, so by the time it arrives it is cut
// mid-value and will not unmarshal. `message` sits first and survives the cut;
// `description` holds the stack trace, is what gets cut, and is not wanted.
//
// A quote inside the message would end the scan early, which shortens the text
// rather than garbling it. Arr's messages are plain prose, so that has not come
// up, and a short message beats a stack trace either way.
func arrGenericMessage(body string) string {
	const key = `"message"`
	i := strings.Index(body, key)
	if i < 0 {
		return ""
	}
	rest := body[i+len(key):]
	// open and close would shadow Go's builtins, hence the names.
	openQuote := strings.IndexByte(rest, '"')
	if openQuote < 0 {
		return ""
	}
	// Only a colon and whitespace may sit between the key and its value,
	// otherwise this matched something that merely contains the word.
	for _, r := range rest[:openQuote] {
		if r != ':' && r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			return ""
		}
	}
	rest = rest[openQuote+1:]
	closeQuote := strings.IndexByte(rest, '"')
	if closeQuote < 0 {
		return "" // truncated mid-message, nothing usable
	}
	return strings.TrimSpace(rest[:closeQuote])
}

// profileQualitySizes decides the per-profile quality sizes for one sync, or
// returns nil when none should be written.
//
// The gate is the shape of the instance's quality definition list, never a
// version string: a list that still carries the three size fields means this
// instance keeps sizes in one shared list, where the per-profile path has no
// business. An empty list means the read failed or the instance is in a state
// we do not understand, and writing sizes into profiles on a guess is the
// worse of the two mistakes, so that answers nil too.
func profileQualitySizes(req SyncRequest, ad *AppData, instance Instance, qualityDefs []arr.ArrQualityDefinition) map[string]QualitySizeTriple {
	if len(qualityDefs) == 0 || arr.QualityDefinitionsCarrySizes(qualityDefs) {
		return nil
	}
	in := QualitySizeResolveInput{
		Source:    req.QualitySizeSource,
		Overrides: req.QualitySizeOverrides,
		AppType:   instance.Type,
		UserSets:  req.UserQualitySizeSets,
	}
	if ad != nil {
		in.GuideSets = ad.QualitySizes
	}
	// The guide source resolves the profile's own trash_quality_definition
	// first and the app default second, which is what the guide author
	// stated a profile without one means.
	in.ProfileRef = ProfileQualitySizeRef(ad, req)
	return ResolveQualitySizes(in)
}

// resolveQualityItems converts TRaSH quality items to Arr format using quality definitions.
//
// sizes carries per-profile quality sizes for the versions that keep them on
// the profile, keyed by quality name. Nil means write no sizes at all, which
// is what Radarr and Sonarr 4 have always received and what a rule with its
// size source off receives on any version. Sizes are applied at the leaves
// only: a single quality, or a member of a group. A group row never gets one,
// measured against Sonarr 5.0.0 where not one of 24 group rows carried a size
// while 41 of 48 members did, and the app's own /qualityprofile/schema puts
// sizes on every quality and member but on none of its 4 group rows.
//
// This is the only path from stored intent to the three size fields in the
// request body. Reading them off the incoming QualityItem instead, which is
// what this did before, meant an imported profile's captured snapshot was
// written back on every sync without the user choosing it. That snapshot is
// no longer written at all: see the note by the QSSource constants for why it
// could not be offered as a choice either.
// Unknown quality names are skipped with a log warning instead of failing the entire sync —
// this handles cases like group names ("WEB 2160p") appearing without sub-items, or
// cross-type quality names (Radarr quality in a Sonarr profile). Fixes GitHub issue #10.
func resolveQualityItems(trashItems []QualityItem, qualityByName map[string]*arr.ArrQualityDefinition, sizes map[string]QualitySizeTriple) ([]arr.ArrQualityItem, error) {
	items := make([]arr.ArrQualityItem, 0, len(trashItems))
	groupID := 1000

	for _, ti := range trashItems {
		if len(ti.Items) == 0 {
			// Single quality
			def, ok := qualityByName[ti.Name]
			if !ok {
				log.Printf("Quality %q not found in definitions — skipping (may be a group name without sub-items or wrong app type)", ti.Name)
				continue
			}
			qi := arr.ArrQualityItem{
				Quality: &arr.ArrQualityRef{
					ID:         def.Quality.ID,
					Name:       def.Quality.Name,
					Source:     def.Quality.Source,
					Resolution: def.Quality.Resolution,
					Modifier:   def.Quality.Modifier,
				},
				Items:   []arr.ArrQualityItem{},
				Allowed: ti.Allowed,
			}
			applyQualitySize(&qi, sizes, def.Quality.Name)
			items = append(items, qi)
		} else {
			// Quality group — resolve each sub-item, skip unknowns.
			// Children inherit the group's Allowed state. Hardcoding true
			// here (the previous behavior) left every member of an off-by-
			// default group (e.g. SQP-5 "WEB 720p" / "WEB 480p") with
			// allowed=true on the Arr side while the group itself sat at
			// allowed=false. Radarr's UI evaluates the group level so it
			// "looked" right, but ungrouping any member (drag it out via
			// the UI editor) would suddenly turn it on, and downstream
			// readers comparing per-item allowed against the spec would
			// flag drift forever. Inheriting from ti.Allowed makes the
			// stored state match what the user sees in the editor.
			nested := make([]arr.ArrQualityItem, 0, len(ti.Items))
			for _, subName := range ti.Items {
				def, ok := qualityByName[subName]
				if !ok {
					log.Printf("Quality %q not found in definitions (group %q) — skipping member", subName, ti.Name)
					continue
				}
				member := arr.ArrQualityItem{
					Quality: &arr.ArrQualityRef{
						ID:         def.Quality.ID,
						Name:       def.Quality.Name,
						Source:     def.Quality.Source,
						Resolution: def.Quality.Resolution,
						Modifier:   def.Quality.Modifier,
					},
					Items:   []arr.ArrQualityItem{},
					Allowed: ti.Allowed,
				}
				// By the member's own name, not the group's. The guide's sets
				// disagree inside groups (one holds 50.4 next to 15, another
				// 94.6 next to 25), so taking the row's value for everything
				// under it would quietly flatten them.
				applyQualitySize(&member, sizes, def.Quality.Name)
				nested = append(nested, member)
			}
			// Reverse so first-in-clonarr-UI (top of group) ends up last in Arr API.
			// Same convention as the top-level reversal below: Arr renders nested top-down
			// from items[last]→items[0]. Without this, group members display reversed
			// between clonarr UI and Arr UI (semantically harmless per Arr's "items in
			// group are equal", but confusing when user reorders).
			for i, j := 0, len(nested)-1; i < j; i, j = i+1, j-1 {
				nested[i], nested[j] = nested[j], nested[i]
			}
			if len(nested) > 0 {
				// No sizes on the group row. Measured against Sonarr 5.0.0:
				// across six profiles not one of 24 group rows carried a
				// size, while 41 of 48 group members did, and the app's own
				// /qualityprofile/schema puts sizes on all 14 qualities and
				// all 8 members but on none of its 4 group rows. Sizes
				// belong to individual qualities; a group row only holds the
				// members together. They are set on the members above.
				items = append(items, arr.ArrQualityItem{
					ID:      groupID,
					Name:    ti.Name,
					Items:   nested,
					Allowed: ti.Allowed,
				})
				groupID++
			} else {
				log.Printf("Quality group %q has no resolvable members — skipping entire group", ti.Name)
			}
		}
	}

	return items, nil
}

// collectUsedQualities recursively collects all quality IDs from resolved items.
func collectUsedQualities(items []arr.ArrQualityItem, used map[int]bool) {
	for _, item := range items {
		if item.Quality != nil {
			used[item.Quality.ID] = true
		}
		collectUsedQualities(item.Items, used)
	}
}

// resolveCutoff finds the numeric ID for a cutoff name within resolved quality items.
// For groups: returns the group ID. For singles: returns the quality ID.
func resolveCutoff(cutoffName string, items []arr.ArrQualityItem) (int, error) {
	for _, item := range items {
		if item.Name == cutoffName && item.ID > 0 {
			return item.ID, nil
		}
		if item.Quality != nil && item.Quality.Name == cutoffName {
			return item.Quality.ID, nil
		}
	}
	return 0, fmt.Errorf("cutoff %q not found in resolved items", cutoffName)
}

// cutoffIDToName reverse-resolves a cutoff ID to its display name.
// Returns "#<id>" if no match is found.
func cutoffIDToName(id int, items []arr.ArrQualityItem) string {
	if id == 0 {
		return "(none)"
	}
	for _, item := range items {
		if item.ID > 0 && item.ID == id && item.Name != "" {
			return item.Name
		}
		if item.Quality != nil && item.Quality.ID == id {
			return item.Quality.Name
		}
	}
	return fmt.Sprintf("#%d", id)
}

// arrItemName returns the display name for an Arr quality item — group name if
// it's a group, quality name if it's a flat item. Encapsulates the
// "fall through to Quality.Name when Name is empty" pattern.
func arrItemName(it arr.ArrQualityItem) string {
	if it.Name != "" {
		return it.Name
	}
	if it.Quality != nil {
		return it.Quality.Name
	}
	return ""
}

// fpQuality formats a single flat quality. Names are quoted via strconv.Quote so
// they can safely contain any of the reserved delimiters (|, ,, =, [, ]).
func fpQuality(name string, allowed bool) string {
	return "Q:" + strconv.Quote(name) + "=" + strconv.FormatBool(allowed)
}

// fpGroup formats a quality group with its ordered member names.
func fpGroup(name string, allowed bool, members []string) string {
	quoted := make([]string, len(members))
	for i, m := range members {
		quoted[i] = strconv.Quote(m)
	}
	sort.Strings(quoted)
	return "G:" + strconv.Quote(name) + "=" + strconv.FormatBool(allowed) + "[" + strings.Join(quoted, ",") + "]"
}

// fingerprintArrItems produces a deterministic, delimiter-safe string from an
// Arr quality-item tree capturing ordering, group structure, and allowed state.
// This is what lets the sync detect drift the set-based diff misses: reorders,
// regroups, and moving a quality in/out of a group with the same allowed state.
func FingerprintArrItems(items []arr.ArrQualityItem, reverseEnabled bool) string {
	var enabledParts []string
	var disabledParts []string
	for _, it := range items {
		part := ""
		if len(it.Items) > 0 || (it.Name != "" && it.Quality == nil) {
			members := make([]string, 0, len(it.Items))
			for _, sub := range it.Items {
				members = append(members, arrItemName(sub))
			}
			part = fpGroup(it.Name, it.Allowed, members)
		} else {
			part = fpQuality(arrItemName(it), it.Allowed)
		}
		if it.Allowed {
			enabledParts = append(enabledParts, part)
		} else {
			disabledParts = append(disabledParts, part)
		}
	}
	if reverseEnabled {
		for i, j := 0, len(enabledParts)-1; i < j; i, j = i+1, j-1 {
			enabledParts[i], enabledParts[j] = enabledParts[j], enabledParts[i]
		}
	}
	sort.Strings(disabledParts)
	return strings.Join(append(enabledParts, disabledParts...), "|")
}

// fingerprintTrashItems produces the same canonical format as fingerprintArrItems
// but from a TRaSH-shaped []QualityItem. This lets the plan phase compare desired
func FingerprintTrashItems(items []QualityItem) string {
	var enabledParts []string
	var disabledParts []string
	for _, it := range items {
		part := ""
		if len(it.Items) > 0 {
			part = fpGroup(it.Name, it.Allowed, it.Items)
		} else {
			part = fpQuality(it.Name, it.Allowed)
		}
		if it.Allowed {
			enabledParts = append(enabledParts, part)
		} else {
			disabledParts = append(disabledParts, part)
		}
	}
	sort.Strings(disabledParts)
	return strings.Join(append(enabledParts, disabledParts...), "|")
}

// filterArrItemsToDesired returns the subset of Arr items that TRaSH manages:
// groups (always kept — a stale group surfaces as drift), plus flat qualities
// whose name appears in the desired set. Drops the "unused" tail so fingerprint
// comparisons are insensitive to Radarr's API response ordering of unused items.
func FilterArrItemsToDesired(arrItems []arr.ArrQualityItem, desired []QualityItem) []arr.ArrQualityItem {
	desiredNames := make(map[string]bool, len(desired)*2)
	for _, it := range desired {
		if it.Name != "" {
			desiredNames[it.Name] = true
		}
		for _, sub := range it.Items {
			desiredNames[sub] = true
		}
	}
	out := make([]arr.ArrQualityItem, 0, len(arrItems))
	for _, it := range arrItems {
		if len(it.Items) > 0 {
			out = append(out, it)
			continue
		}
		if desiredNames[arrItemName(it)] {
			out = append(out, it)
		}
	}
	return out
}

// --- Helpers ---

// cfSpecsMatch compares a TRaSH CF against an existing Arr CF.
// Returns true if they're functionally equivalent.
func cfSpecsMatch(trash *TrashCF, arrCF *arr.ArrCF) bool {
	if trash.Name != arrCF.Name {
		return false
	}
	if trash.IncludeInRename != arrCF.IncludeCustomFormatWhenRenaming {
		return false
	}
	if len(trash.Specifications) != len(arrCF.Specifications) {
		return false
	}

	// Build map of arr specs by name for matching
	arrSpecs := make(map[string]*arr.ArrSpecification)
	for i := range arrCF.Specifications {
		arrSpecs[arrCF.Specifications[i].Name] = &arrCF.Specifications[i]
	}

	for _, trashSpec := range trash.Specifications {
		arrSpec, ok := arrSpecs[trashSpec.Name]
		if !ok {
			return false
		}
		if trashSpec.Implementation != arrSpec.Implementation {
			return false
		}
		if trashSpec.Negate != arrSpec.Negate {
			return false
		}
		if trashSpec.Required != arrSpec.Required {
			return false
		}

		// Compare field values
		trashVal := ExtractFieldValue(trashSpec.Fields)
		arrVal := ExtractFieldValue(arrSpec.Fields)
		if !valuesEqual(trashVal, arrVal) {
			return false
		}
	}

	return true
}

// valuesEqual compares two values extracted from JSON (handles type differences).
func valuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	// Normalize numeric types: JSON numbers from different sources may decode as
	// float64 vs string (e.g. custom CF stores "2160" but Arr returns 2160).
	an := toFloat64(a)
	bn := toFloat64(b)
	if an != nil && bn != nil {
		return *an == *bn
	}
	// Normalize to JSON and compare bytes
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) == string(bj)
}

// toFloat64 attempts to convert a value to float64. Returns nil if not numeric.
func toFloat64(v any) *float64 {
	switch n := v.(type) {
	case float64:
		return &n
	case int:
		f := float64(n)
		return &f
	case string:
		f, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return nil
		}
		return &f
	default:
		return nil
	}
}

func findProfile(ad *AppData, trashID string) *TrashQualityProfile {
	for _, p := range ad.Profiles {
		if p.TrashID == trashID {
			return p
		}
	}
	return nil
}

// --- Custom CF helpers for sync ---

// CustomCFToArr converts a CustomCF (specs already in Arr format) to an arr.ArrCF for create/update.
func CustomCFToArr(cf *CustomCF) *arr.ArrCF {
	// Convert specification fields to Arr format (TRaSH {"value":X} → Arr [{"name":"value","value":X}])
	specs := make([]arr.ArrSpecification, len(cf.Specifications))
	for i, spec := range cf.Specifications {
		specs[i] = arr.ArrSpecification{
			Name:           spec.Name,
			Implementation: spec.Implementation,
			Negate:         spec.Negate,
			Required:       spec.Required,
			Fields:         ConvertFieldsToArr(spec.Fields),
		}
	}
	return &arr.ArrCF{
		Name:                            cf.Name,
		IncludeCustomFormatWhenRenaming: cf.IncludeInRename,
		Specifications:                  specs,
	}
}

// arrCFSpecsMatch compares two ArrCFs for functional equivalence (for custom CF comparison).
func arrCFSpecsMatch(a, b *arr.ArrCF) bool {
	if a.Name != b.Name {
		return false
	}
	if a.IncludeCustomFormatWhenRenaming != b.IncludeCustomFormatWhenRenaming {
		return false
	}
	if len(a.Specifications) != len(b.Specifications) {
		return false
	}

	bSpecs := make(map[string]*arr.ArrSpecification)
	for i := range b.Specifications {
		bSpecs[b.Specifications[i].Name] = &b.Specifications[i]
	}

	for _, aSpec := range a.Specifications {
		bSpec, ok := bSpecs[aSpec.Name]
		if !ok {
			return false
		}
		if aSpec.Implementation != bSpec.Implementation {
			return false
		}
		if aSpec.Negate != bSpec.Negate {
			return false
		}
		if aSpec.Required != bSpec.Required {
			return false
		}
		aVal := ExtractFieldValue(aSpec.Fields)
		bVal := ExtractFieldValue(bSpec.Fields)
		if !valuesEqual(aVal, bVal) {
			return false
		}
	}
	return true
}

// buildCustomCFMap builds a lookup map from custom CF ID to CustomCF.
func buildCustomCFMap(customCFs []CustomCF) map[string]*CustomCF {
	m := make(map[string]*CustomCF, len(customCFs))
	for i := range customCFs {
		m[customCFs[i].ID] = &customCFs[i]
	}
	return m
}

// resolveScoreCustom returns the desired score for a custom CF.
// Checks cfScoreOverrides first, then the CF's own TRaSH schema scores.
func resolveScoreCustom(cfID string, cf *CustomCF, scoreCtx string, cfScoreOverrides map[string]int) int {
	if cfScoreOverrides != nil {
		if s, ok := cfScoreOverrides[cfID]; ok {
			return s
		}
	}
	if cf.TrashScores != nil {
		if s, ok := cf.TrashScores[scoreCtx]; ok {
			return s
		}
		if s, ok := cf.TrashScores["default"]; ok {
			return s
		}
	}
	return 0
}

// applyQualitySize stamps one quality's sizes onto an Arr item. A nil map, a
// missing name or a nil field all leave the item alone, which keeps the field
// out of the JSON body and leaves whatever the instance has in place.
//
// The pointers are copied rather than shared: the same resolved triple is
// applied to every profile in a Sync All run, and handing out the same pointer
// would let one profile's later edit reach another's body.
func applyQualitySize(item *arr.ArrQualityItem, sizes map[string]QualitySizeTriple, name string) {
	if len(sizes) == 0 {
		return
	}
	t, ok := sizes[name]
	if !ok {
		return
	}
	item.MinSize = copyFloatPtr(t.Min)
	item.PreferredSize = copyFloatPtr(t.Preferred)
	item.MaxSize = copyFloatPtr(t.Max)
}

// collectQualitySizes flattens a profile's items into quality name → sizes.
// Leaves only: a group row carries no size, so including it would compare a
// nil against a nil forever.
// recordSizesWritten snapshots a resolved size map onto the result. Takes the
// same map the write is about to use, so what history reports and what the
// instance receives cannot drift apart.
func recordSizesWritten(result *SyncResult, sizes map[string]QualitySizeTriple) map[string]QualitySizeTriple {
	if len(sizes) == 0 {
		return sizes
	}
	out := make(map[string]QSOverride, len(sizes))
	for name, t := range sizes {
		if t.Min == nil || t.Preferred == nil || t.Max == nil {
			// A partial triple is never produced by a set or an override, and
			// recording half a value would be worse than recording none.
			continue
		}
		out[name] = QSOverride{Min: *t.Min, Preferred: *t.Preferred, Max: *t.Max}
	}
	result.QualitySizesWritten = out
	return sizes
}

func collectQualitySizes(items []arr.ArrQualityItem) map[string]QualitySizeTriple {
	out := map[string]QualitySizeTriple{}
	var walk func(its []arr.ArrQualityItem)
	walk = func(its []arr.ArrQualityItem) {
		for _, it := range its {
			if len(it.Items) > 0 {
				walk(it.Items)
				continue
			}
			name := it.Name
			if name == "" && it.Quality != nil {
				name = it.Quality.Name
			}
			if name == "" {
				continue
			}
			out[name] = QualitySizeTriple{Min: it.MinSize, Preferred: it.PreferredSize, Max: it.MaxSize}
		}
	}
	walk(items)
	return out
}

// diffQualitySizes reports the per-quality size changes between two snapshots,
// one readable line each, sorted so the same change always reads the same way.
//
// Only qualities present in both are compared. A quality that appears or
// disappears between the two is a structural change, which the allowed and
// group comparisons already report, and saying it twice would double-count.
//
// A nil field in the new snapshot is "say nothing", not "set to unlimited":
// UpdateProfile's preserveQualitySizes fills every nil from what the instance
// already has, so the field never reaches the request body and the instance's
// value stands. The comparison therefore has to be against the effective
// value, new-or-else-old, and not against the raw new one.
//
// Getting that wrong is not cosmetic. The chosen set covers part of the
// profile by design, 14 of 22 qualities for the guide's series set, so the
// uncovered eight would each report a change to unlimited that never happens,
// and each of those phantoms would mark the profile as needing a write. Every
// sync would then push an identical body and never read as clean.
func diffQualitySizes(before, after map[string]QualitySizeTriple) []string {
	names := make([]string, 0, len(after))
	for name := range after {
		if _, ok := before[name]; ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	out := make([]string, 0, 4)
	for _, name := range names {
		b := before[name]
		a := effectiveSizeTriple(before[name], after[name])
		if sizeTripleEqual(b, a) {
			continue
		}
		out = append(out, fmt.Sprintf("%s size: %s → %s", name, formatSizeTriple(b), formatSizeTriple(a)))
	}
	return out
}

// effectiveSizeTriple is what the instance will hold after a write: each field
// the new snapshot names, and the current value wherever it says nothing.
// Mirrors arr.preserveQualitySizes, which is what makes it true.
func effectiveSizeTriple(current, next QualitySizeTriple) QualitySizeTriple {
	pick := func(n, c *float64) *float64 {
		if n == nil {
			return c
		}
		return n
	}
	return QualitySizeTriple{
		Min:       pick(next.Min, current.Min),
		Preferred: pick(next.Preferred, current.Preferred),
		Max:       pick(next.Max, current.Max),
	}
}

func sizeTripleEqual(a, b QualitySizeTriple) bool {
	return floatPtrEqual(a.Min, b.Min) &&
		floatPtrEqual(a.Preferred, b.Preferred) &&
		floatPtrEqual(a.Max, b.Max)
}

// floatPtrEqual treats nil as its own value rather than as zero. nil means the
// instance has no number there, which its own UI shows as Unlimited, so nil and
// 0.0 are different states and must not compare equal.
func floatPtrEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	// The API round-trips these as JSON floats, so compare with the same
	// tolerance the instance-wide quality-size comparison uses.
	return math.Abs(*a-*b) < 0.05
}

// QualitySizeDiffRow is one quality's current and wanted sizes, already
// formatted. Exported for the Compare view, which lives outside this package
// and must not reimplement the comparison: a second copy of "a nil wanted
// field means leave it alone" would let Compare and the sync disagree about
// what is in sync.
type QualitySizeDiffRow struct {
	Quality string `json:"quality"`
	Current string `json:"current"`
	Desired string `json:"desired"`
	Match   bool   `json:"match"`
}

// DiffProfileQualitySizes compares a profile's own sizes against what would be
// written, and reports every quality the profile has, matching or not, so the
// caller can show the whole picture rather than only the differences.
func DiffProfileQualitySizes(items []arr.ArrQualityItem, want map[string]QualitySizeTriple) []QualitySizeDiffRow {
	current := collectQualitySizes(items)
	names := make([]string, 0, len(current))
	for name := range current {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]QualitySizeDiffRow, 0, len(names))
	for _, name := range names {
		cur := current[name]
		desired := effectiveSizeTriple(cur, want[name])
		out = append(out, QualitySizeDiffRow{
			Quality: name,
			Current: formatSizeTriple(cur),
			Desired: formatSizeTriple(desired),
			Match:   sizeTripleEqual(cur, desired),
		})
	}
	return out
}

func formatSizeTriple(t QualitySizeTriple) string {
	f := func(v *float64) string {
		if v == nil {
			return "unlimited"
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	return f(t.Min) + "/" + f(t.Preferred) + "/" + f(t.Max)
}
