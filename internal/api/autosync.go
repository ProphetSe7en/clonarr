package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"clonarr/internal/core"
)

// autoSyncRuleEquivalent reports whether two AutoSyncRule values carry
// identical user-facing state. Server-managed fields (LastSyncCommit,
// LastSyncTime, LastSyncError, UpdatedAt, PriorAvailableGroups, OrphanedAt)
// are ignored — they live outside the editor's reach and would otherwise
// produce spurious "changed" verdicts on every PUT. Used by
// handleUpdateAutoSyncRule on the ?save_only=1 path to avoid bumping
// UpdatedAt (and triggering the "● unsynced" indicator) when the user
// clicked Save without making any edits.
func autoSyncRuleEquivalent(a, b core.AutoSyncRule) bool {
	clear := func(r core.AutoSyncRule) core.AutoSyncRule {
		r.LastSyncCommit = ""
		r.LastSyncTime = ""
		r.LastSyncError = ""
		r.UpdatedAt = ""
		r.PriorAvailableGroups = nil
		r.OrphanedAt = ""
		// Editor state, not sync input: flipping "Customize this profile"
		// on its own changes nothing in Arr, so it must not light up the
		// rule's "unsynced changes" indicator.
		r.CustomizeEnabled = nil
		// A repeated format id changes nothing in Arr; a rule stored with
		// repeats must not read as changed once a save drops them.
		r.SelectedCFs = core.UniqueIDs(r.SelectedCFs)
		r.ExcludedCFs = core.UniqueIDs(r.ExcludedCFs)
		return r
	}
	return reflect.DeepEqual(clear(a), clear(b))
}

// handleGetAutoSyncSettings returns the minimal auto-sync config (notification
// agents are served by handleListNotificationAgents). The legacy
// `paused` field has moved to per-instance (Instance.AutoSyncPaused);
// see PUT /api/instances/{id}/auto-sync-paused.
func (s *Server) handleGetAutoSyncSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.Core.Config.Get()
	writeJSON(w, map[string]any{
		"enabled": cfg.AutoSync.Enabled,
	})
}

// handleSaveAutoSyncSettings updates the top-level enabled flag.
// Notification agents are managed via /api/auto-sync/notification-agents.
// Pause is per-instance now — see handleSetInstanceAutoSyncPaused.
func (s *Server) handleSaveAutoSyncSettings(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[struct {
		Enabled *bool `json:"enabled,omitempty"`
	}](w, r, 4096)
	if !ok {
		return
	}
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		if req.Enabled != nil {
			cfg.AutoSync.Enabled = *req.Enabled
		}
	}); err != nil {
		log.Printf("Error saving auto-sync settings: %v", err)
		writeError(w, 500, "Failed to save settings")
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) handleListAutoSyncRules(w http.ResponseWriter, r *http.Request) {
	cfg := s.Core.Config.Get()

	type ruleResponse struct {
		core.AutoSyncRule
		InstanceName   string `json:"instanceName"`
		InstanceType   string `json:"instanceType"`
		ArrProfileName string `json:"arrProfileName,omitempty"`
		OptionalCount  int    `json:"optionalCount"`
		OverridesCount int    `json:"overridesCount"`
	}

	// Arr-side profile name (user-chosen, inside Radarr/Sonarr) lives in sync
	// history, not on the rule. Index it once by (instance, arrProfileID) so
	// the rules list can show it without a separate sync-history fetch.
	arrNames := make(map[string]string)
	for _, h := range cfg.SyncHistory {
		if h.ArrProfileName != "" {
			arrNames[h.InstanceID+"\x00"+strconv.Itoa(h.ArrProfileID)] = h.ArrProfileName
		}
	}

	// Cache per (instanceType, trashProfileID) to avoid duplicate
	// ProfileDetailData calls when many rules target the same profile.
	type detailKey struct{ appType, trashID string }
	detailCache := make(map[detailKey]*core.ProfileDetailResult)

	rules := make([]ruleResponse, 0, len(cfg.AutoSync.Rules))
	for _, rule := range cfg.AutoSync.Rules {
		rr := ruleResponse{AutoSyncRule: rule}
		rr.ArrProfileName = arrNames[rule.InstanceID+"\x00"+strconv.Itoa(rule.ArrProfileID)]
		if inst, ok := s.Core.Config.GetInstance(rule.InstanceID); ok {
			rr.InstanceName = inst.Name
			rr.InstanceType = inst.Type
			// Lazy-compute counts — mirrors what the Profile Detail editor
			// shows in its status bar so the sync-rules-list badge always
			// agrees with the editor for the same rule. Skipped for
			// imported-profile rules (no TRaSH profile to derive groups
			// from) and orphaned rules (would clutter the listing).
			if rule.TrashProfileID != "" && rule.OrphanedAt == "" {
				key := detailKey{inst.Type, rule.TrashProfileID}
				detail, ok := detailCache[key]
				if !ok {
					ad := s.Core.Trash.GetAppData(inst.Type)
					detail = core.ProfileDetailData(ad, rule.TrashProfileID)
					detailCache[key] = detail
				}
				rr.OverridesCount, rr.OptionalCount = core.ComputeRuleCounts(rule, detail)
			}
		}
		rules = append(rules, rr)
	}
	writeJSON(w, rules)
}

// handleCreateAutoSyncRule creates a new auto-sync rule.
func (s *Server) handleCreateAutoSyncRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var rule core.AutoSyncRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}

	// Validate required fields
	if rule.InstanceID == "" {
		writeError(w, 400, "instanceId is required")
		return
	}
	if _, ok := s.Core.Config.GetInstance(rule.InstanceID); !ok {
		writeError(w, 400, "Instance not found")
		return
	}
	if rule.ProfileSource != "trash" && rule.ProfileSource != "imported" {
		writeError(w, 400, "profileSource must be 'trash' or 'imported'")
		return
	}
	if rule.ProfileSource == "trash" && rule.TrashProfileID == "" {
		writeError(w, 400, "trashProfileId is required for trash profiles")
		return
	}
	if rule.ProfileSource == "imported" && rule.ImportedProfileID == "" {
		writeError(w, 400, "importedProfileId is required for imported profiles")
		return
	}

	rule.ID = core.GenerateID()
	rule.SelectedCFs = core.UniqueIDs(rule.SelectedCFs)
	rule.ExcludedCFs = core.UniqueIDs(rule.ExcludedCFs)

	// Check for duplicate inside Update callback to avoid TOCTOU race
	var duplicate bool
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for _, existing := range cfg.AutoSync.Rules {
			if existing.InstanceID == rule.InstanceID && existing.ArrProfileID == rule.ArrProfileID {
				duplicate = true
				return
			}
		}
		cfg.AutoSync.Rules = append(cfg.AutoSync.Rules, rule)
	}); err != nil {
		log.Printf("Failed to save auto-sync rule: %v", err)
		writeError(w, 500, "Failed to save rule")
		return
	}
	if duplicate {
		writeError(w, 409, "Auto-sync rule already exists for this profile and instance")
		return
	}

	writeJSON(w, rule)
}

// handleUpdateAutoSyncRule updates an existing auto-sync rule.
//
// Takes the per-instance sync mutex before mutating so a concurrent
// /api/sync/apply on the same instance can't race the rule update. Without
// this, the Edit-&-Sync flow's post-apply PUT could land between two Sync
// All operations and leave rule.SelectedCFs out of step with the body the
// just-completed Sync All persisted — next Sync All would then re-apply a
// stale set and zero customs the user just preserved.
func (s *Server) handleUpdateAutoSyncRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var rule core.AutoSyncRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	rule.ID = id

	// Gate on the same per-instance sync mutex /api/sync/apply uses. The
	// rule's InstanceID comes from the request body (frontend echoes the
	// existing rule's instanceId verbatim — there is no UI to move a rule
	// between instances). If a sync is in flight, return 409 so the client
	// can retry; this matches the contract of /api/sync/apply.
	if rule.InstanceID != "" {
		mu := s.Core.GetSyncMutex(rule.InstanceID)
		if !mu.TryLock() {
			writeError(w, 409, "Sync in progress for this instance — try again in a moment")
			return
		}
		defer mu.Unlock()
	}

	// save_only=1 marks this PUT as a "save without sync" action from the
	// Profile Detail editor. It bumps UpdatedAt so the Profiles tab can show
	// "● unsynced" on the rule card — but only if the body actually carries
	// a change (autoSyncRuleEquivalent guards against open-and-Save no-ops
	// and toggle-on-then-off net-zero edits). Other PUT callers (post-sync
	// echo from startApply, Compare-flow keepArrCFIDs update, enabled-toggle)
	// omit the param and the server preserves UpdatedAt from disk — the apply
	// path already equalized UpdatedAt with LastSyncTime, so the indicator
	// stays off.
	saveOnly := r.URL.Query().Get("save_only") == "1"

	found := false
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].ID == id {
				existing := cfg.AutoSync.Rules[i]
				rule.LastSyncCommit = existing.LastSyncCommit
				rule.LastSyncTime = existing.LastSyncTime
				// This handler replaces the rule wholesale, so a caller
				// that doesn't own the profile editor's Customize toggle
				// would wipe it. Same nil-means-leave-it-alone contract
				// the apply handler follows.
				if rule.CustomizeEnabled == nil {
					rule.CustomizeEnabled = existing.CustomizeEnabled
				}
				// Same contract for the quality size choice. Only the
				// profile editor's Quality size tab owns these, so a caller
				// that does not send them (the enabled toggle, the post-sync
				// echo, Compare's keepArrCFIDs update) must leave them alone
				// rather than reset the rule to off. Turning it off is an
				// explicit "off", which is a value and survives this.
				if rule.QualitySizeSource == "" {
					rule.QualitySizeSource = existing.QualitySizeSource
				}
				if rule.QualitySizeOverrides == nil {
					rule.QualitySizeOverrides = existing.QualitySizeOverrides
				}
				switch {
				case saveOnly && !autoSyncRuleEquivalent(rule, existing):
					rule.UpdatedAt = time.Now().Format(time.RFC3339)
				default:
					// No real change OR non-save-only caller — preserve
					// the disk's UpdatedAt so the indicator state survives.
					rule.UpdatedAt = existing.UpdatedAt
				}
				rule.SelectedCFs = core.UniqueIDs(rule.SelectedCFs)
				rule.ExcludedCFs = core.UniqueIDs(rule.ExcludedCFs)
				// Frontend controls lastSyncError — passes current value or empty to clear
				cfg.AutoSync.Rules[i] = rule
				found = true
				return
			}
		}
	}); err != nil {
		log.Printf("Failed to update auto-sync rule: %v", err)
		writeError(w, 500, "Failed to save rule")
		return
	}

	if !found {
		writeError(w, 404, "Rule not found")
		return
	}

	writeJSON(w, rule)
}

// handleAddCFToRule appends a Custom Format to an existing sync rule's
// SelectedCFs opt-in list and sets the per-CF score override. Used by
// the Custom Formats > Browse "+ Add to Arr → To profile" flow so the
// user can push a CF into a managed profile without opening the full
// editor.
//
// Body: { cfId: string, score: int }
//
//   cfId  - either a TRaSH hash (raw, no prefix) or a custom CF ID
//           with the "custom:<hex>" prefix the rest of the codebase
//           uses. The backend treats the field as opaque; appropriate
//           catalog lookups validate that the CF exists for the rule's
//           app type before mutation.
//   score - per-CF score override saved to rule.ScoreOverrides. The
//           frontend resolves the TRaSH-context default before
//           opening the modal; this endpoint just persists whatever
//           the user confirmed.
//
// Refuses with 409 if the CF is already in the profile (SelectedCFs
// or TRaSH defaults). Editing an existing CF's score is the Profile
// Editor's job; from Custom Formats we only offer adding to profiles
// that do not yet have it. The frontend filters such profiles out of
// the picker so this 409 should only fire on a stale-data race.
// Apply & Sync orchestration lives on the frontend - this endpoint
// never triggers sync.
func (s *Server) handleAddCFToRule(w http.ResponseWriter, r *http.Request) {
	ruleID := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<14)
	var req struct {
		CFID  string `json:"cfId"`
		Score int    `json:"score"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	if req.CFID == "" {
		writeError(w, 400, "cfId is required")
		return
	}

	// Look up the rule + its instance + appData so we can validate the
	// CF exists for this app type and resolve "already in profile"
	// before mutating anything.
	cfg := s.Core.Config.Get()
	var rule *core.AutoSyncRule
	for i := range cfg.AutoSync.Rules {
		if cfg.AutoSync.Rules[i].ID == ruleID {
			rule = &cfg.AutoSync.Rules[i]
			break
		}
	}
	if rule == nil {
		writeError(w, 404, "Rule not found")
		return
	}
	if rule.OrphanedAt != "" {
		writeError(w, 400, "Rule is orphaned. Restore it first.")
		return
	}
	inst, ok := s.Core.Config.GetInstance(rule.InstanceID)
	if !ok {
		writeError(w, 404, "Rule's instance no longer exists")
		return
	}
	ad := s.Core.Trash.GetAppData(inst.Type)
	if ad == nil {
		writeError(w, 500, "TRaSH data not loaded for "+inst.Type)
		return
	}

	// Validate the CF exists for this app type. Trash hashes look up
	// in the catalog; "custom:" prefix looks up in the user-custom
	// catalog filtered to the matching app type.
	if strings.HasPrefix(req.CFID, "custom:") {
		ccf, ok := s.Core.CustomCFs.Get(req.CFID)
		if !ok {
			writeError(w, 404, "Custom CF not found")
			return
		}
		if ccf.AppType != inst.Type {
			writeError(w, 400, "Custom CF app type does not match rule's instance")
			return
		}
	} else {
		if _, ok := ad.CustomFormats[req.CFID]; !ok {
			writeError(w, 404, "TRaSH CF not found in current catalog")
			return
		}
	}

	// Refuse if CF is already managed by the profile (explicit prior
	// opt-in OR resolved via TRaSH defaults). Editing scores on an
	// already-managed CF is the Profile Editor's job; this endpoint
	// only adds CFs to profiles that do not yet have them.
	for _, tid := range rule.SelectedCFs {
		if tid == req.CFID {
			writeError(w, 409, "CF is already in this profile. Edit the score from the Profile Editor.")
			return
		}
	}
	if rule.ProfileSource != "imported" {
		for _, p := range ad.Profiles {
			if p.TrashID == rule.TrashProfileID {
				defaults := core.ComputeTrashDefaults(p, ad)
				if defaults[req.CFID] {
					writeError(w, 409, "CF is part of the profile's TRaSH defaults. Edit the score from the Profile Editor.")
					return
				}
				break
			}
		}
	}

	// Persist via Config.Update so the save mutex is held the same way
	// other rule mutations grab it. Same per-instance sync mutex as
	// handleUpdateAutoSyncRule so a concurrent /api/sync/apply cannot
	// race the append.
	mu := s.Core.GetSyncMutex(inst.ID)
	if !mu.TryLock() {
		writeError(w, 409, "Sync in progress for this instance. Try again in a moment.")
		return
	}
	defer mu.Unlock()

	var updated core.AutoSyncRule
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].ID != ruleID {
				continue
			}
			r := &cfg.AutoSync.Rules[i]
			// Drop a matching ExcludedCFs entry so re-adding a CF that
			// was previously opted-out flips it back on cleanly. Without
			// this the next sync would honour the opt-out and skip the
			// CF we just added.
			r.ExcludedCFs = removeFromList(r.ExcludedCFs, req.CFID)
			if !stringSliceContains(r.SelectedCFs, req.CFID) {
				r.SelectedCFs = append(r.SelectedCFs, req.CFID)
			}
			if r.ScoreOverrides == nil {
				r.ScoreOverrides = map[string]int{}
			}
			r.ScoreOverrides[req.CFID] = req.Score
			r.UpdatedAt = time.Now().Format(time.RFC3339)
			updated = *r
			return
		}
	}); err != nil {
		log.Printf("handleAddCFToRule: persist failed for rule %s: %v", ruleID, err)
		writeError(w, 500, "Failed to save rule")
		return
	}

	writeJSON(w, map[string]any{"rule": updated})
}

// removeFromList returns a copy of list with the first occurrence of v
// dropped. Returns the input unchanged when v is not present.
func removeFromList(list []string, v string) []string {
	for i, s := range list {
		if s == v {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}

// stringSliceContains reports whether v appears in list. Named
// distinctly from autosync_test.go's `contains` (substring search) to
// avoid the package-level redeclaration that broke `go vet`.
func stringSliceContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// handleDeleteAutoSyncRule deletes an auto-sync rule.
func (s *Server) handleDeleteAutoSyncRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	found := false
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].ID == id {
				cfg.AutoSync.Rules = append(cfg.AutoSync.Rules[:i], cfg.AutoSync.Rules[i+1:]...)
				found = true
				return
			}
		}
	}); err != nil {
		log.Printf("Failed to delete auto-sync rule: %v", err)
		writeError(w, 500, "Failed to delete rule")
		return
	}

	if !found {
		writeError(w, 404, "Rule not found")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// handleRestoreAutoSyncRule re-creates a profile in Arr from the saved sync
// intent on an orphaned rule. The rule gets a fresh ArrProfileID and its
// OrphanedAt is cleared. A name collision against existing Arr profiles or
// other active clonarr rules returns 409 with the conflicting names so the
// frontend can prompt for an override.
//
// Body (optional):
//
//	{ "newName": "Custom Replacement Name" }
//
// When newName is omitted, the rule's last synced ProfileName is used.
//
// Status codes:
//
//	200 — restored, returns { arrProfileId, arrProfileName }
//	404 — rule not found
//	409 — name collision (returns { error, conflictWith: "arr"|"clonarr" })
//	412 — rule is not orphaned (only orphaned rules support restore)
//	502 — Arr unreachable or profile-create failed
func (s *Server) handleRestoreAutoSyncRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	req := struct {
		NewName string `json:"newName,omitempty"`
	}{}
	// Body is optional — accept empty body silently.
	if r.ContentLength > 0 {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	}
	req.NewName = strings.TrimSpace(req.NewName)

	cfg := s.Core.Config.Get()
	var rule *core.AutoSyncRule
	for i := range cfg.AutoSync.Rules {
		if cfg.AutoSync.Rules[i].ID == id {
			rule = &cfg.AutoSync.Rules[i]
			break
		}
	}
	if rule == nil {
		writeError(w, 404, "Rule not found")
		return
	}
	// Capture the now-orphaned ArrProfileID before any mutation so the
	// orphaned history entries can be cleaned up after the restore lands.
	oldArrProfileID := rule.ArrProfileID
	if rule.OrphanedAt == "" {
		writeError(w, 412, "Rule is not orphaned — restore only applies to rules whose target profile was deleted in Arr")
		return
	}

	inst, ok := s.Core.Config.GetInstance(rule.InstanceID)
	if !ok {
		writeError(w, 404, "Instance not found for this rule")
		return
	}

	// Pull the latest history entry for this orphaned rule. That snapshot
	// has the full intent (CFs, scores, qualities, overrides, original
	// name) we'll re-push to Arr.
	hist := s.Core.Config.GetLatestSyncEntry(inst.ID, rule.ArrProfileID)
	if hist == nil {
		writeError(w, 412, "No sync history found for this rule — nothing to restore from")
		return
	}

	targetName := hist.ProfileName
	if rule.ProfileSource == "trash" && hist.ArrProfileName != "" {
		// Prefer the user's actual Arr-side name from the last sync (covers
		// the case where they renamed it in Arr after the initial sync).
		targetName = hist.ArrProfileName
	}
	if req.NewName != "" {
		targetName = req.NewName
	}

	// Collision check 1: Arr profile with this name already exists.
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	existing, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to query Arr profiles: "+err.Error())
		return
	}
	for _, p := range existing {
		if strings.EqualFold(p.Name, targetName) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":        fmt.Sprintf("A profile named %q already exists in %s", p.Name, inst.Name),
				"conflictWith": "arr",
				"existingName": p.Name,
				"suggested":    targetName + " (Restored)",
			})
			return
		}
	}

	// Collision check 2: another active (non-orphaned) clonarr rule on the
	// same instance points to a profile with this name. Catches the rare
	// case where a user has two rules synced to differently-named Arr
	// profiles, both got orphaned, and the user is restoring the second
	// one with a name that overlaps the first's restored output.
	for _, other := range cfg.AutoSync.Rules {
		if other.ID == rule.ID || other.OrphanedAt != "" || other.InstanceID != inst.ID {
			continue
		}
		otherHist := s.Core.Config.GetLatestSyncEntry(inst.ID, other.ArrProfileID)
		if otherHist == nil {
			continue
		}
		otherName := otherHist.ArrProfileName
		if otherName == "" {
			otherName = otherHist.ProfileName
		}
		if strings.EqualFold(otherName, targetName) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":        fmt.Sprintf("Another active sync rule already manages a profile named %q on %s", otherName, inst.Name),
				"conflictWith": "clonarr",
				"existingName": otherName,
				"suggested":    targetName + " (Restored)",
			})
			return
		}
	}

	// Acquire the per-instance sync mutex so we don't race a scheduled or
	// manual sync running concurrently for the same Arr instance.
	mu := s.Core.GetSyncMutex(inst.ID)
	if !mu.TryLock() {
		writeError(w, 409, "Sync already in progress for this instance — try again in a moment")
		return
	}
	defer mu.Unlock()

	// Build a SyncRequest that mirrors the rule's saved intent. Setting
	// ArrProfileID=0 forces ExecuteSyncPlan into create-profile mode.
	syncReq := core.SyncRequest{
		InstanceID:        inst.ID,
		ProfileTrashID:    rule.TrashProfileID,
		ImportedProfileID: rule.ImportedProfileID,
		ArrProfileID:      0,
		ProfileName:       targetName,
		SelectedCFs:       append([]string(nil), rule.SelectedCFs...),
		ExcludedCFs:       append([]string(nil), rule.ExcludedCFs...),
		ScoreOverrides:    rule.ScoreOverrides,
		QualityOverrides:  rule.QualityOverrides,
		QualityStructure:  rule.QualityStructure,
		Overrides:         rule.Overrides,
		Behavior:          rule.Behavior,
	}

	ad := s.Core.Trash.GetAppData(inst.Type)
	var imported *core.ImportedProfile
	if syncReq.ImportedProfileID != "" {
		p, ok := s.Core.Profiles.Get(syncReq.ImportedProfileID)
		if !ok {
			writeError(w, 404, "Imported profile referenced by rule no longer exists")
			return
		}
		imported = &p
	}
	customCFs := s.Core.CustomCFs.List(inst.Type)

	op := s.Core.DebugLog.BeginOp(core.OpSync, core.SourceManualResume, fmt.Sprintf("rule=%s instance=%s restore", rule.ID, inst.Name))
	endResult := "error: unknown"
	defer func() { op.End(endResult) }()

	// Carries the rule's size intent too. Filling only the saved sets, which
	// is what this did at first, is useless without a source: the restored
	// profile came out with the app's schema defaults and nothing said so.
	core.FillQualitySizeIntent(&syncReq, rule, s.Core.Config.Get().QualitySizeSets)
	plan, err := core.BuildSyncPlan(ad, inst, syncReq, imported, customCFs, nil, s.Core.HTTPClient, op)
	if err != nil {
		endResult = fmt.Sprintf("error: plan failed: %v", err)
		writeError(w, 500, "Failed to build restore plan: "+err.Error())
		return
	}
	behavior := core.ResolveSyncBehavior(syncReq.Behavior)
	result, err := core.ExecuteSyncPlan(ad, inst, syncReq, plan, imported, customCFs, behavior, s.Core.HTTPClient, op)
	if err != nil {
		endResult = fmt.Sprintf("error: execute failed: %v", err)
		writeError(w, 502, "Failed to recreate profile in Arr: "+err.Error())
		return
	}

	// Restore re-creates the Arr profile from the rule's stored intent —
	// dangling "custom:" refs detected during plan-build are cleaned here
	// on the same success boundary so the restored rule starts clean. No-op
	// when nothing was dangling.
	if removed := s.Core.CleanupDanglingCustomCFsOnRule(id, plan.DanglingCustomCFs); len(removed) > 0 {
		log.Printf("Restore: rule %s — cleaned %d dangling custom-CF reference(s)", id, len(removed))
		s.Core.DebugLog.Logf(core.LogAutoSync, "Restore: rule %s removed %d dangling custom CFs", id, len(removed))
	}
	if !result.ProfileCreated || result.ArrProfileID == 0 {
		endResult = "error: profile creation did not succeed"
		writeError(w, 502, "Profile creation in Arr did not succeed")
		return
	}
	if result.ArrProfileName != "" {
		endResult = fmt.Sprintf("ok | restored %q (#%d)", result.ArrProfileName, result.ArrProfileID)
	} else {
		endResult = fmt.Sprintf("ok | restored Arr profile #%d", result.ArrProfileID)
	}

	// Persist: clear OrphanedAt, update ArrProfileID; mirror onto history.
	s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].ID == id {
				now := time.Now().Format(time.RFC3339)
				cfg.AutoSync.Rules[i].ArrProfileID = result.ArrProfileID
				cfg.AutoSync.Rules[i].OrphanedAt = ""
				cfg.AutoSync.Rules[i].LastSyncTime = now
				cfg.AutoSync.Rules[i].UpdatedAt = now
				cfg.AutoSync.Rules[i].LastSyncError = ""
				// Restoration includes the same sync work as a fresh
				// Save & Sync, so any Profile Sync detection entries
				// that survived the orphan period are now stale, and
				// any drift fingerprint is reconciled by the push.
				cfg.AutoSync.Rules[i].PendingChanges = nil
				if cfg.AutoSync.Rules[i].WatchState != nil {
					cfg.AutoSync.Rules[i].WatchState.LastDriftFingerprint = ""
					cfg.AutoSync.Rules[i].WatchState.LastDriftNotifiedAt = now
				}
				break
			}
		}
		// Existing history entries for the old ArrProfileID stay attached
		// to that ID (they describe past state). Append a fresh entry
		// reflecting the restored profile's new ID.
	})

	// Append a sync history entry for the restoration so the user sees
	// it in the History tab as the most recent action.
	allCFIDs := make([]string, 0, len(plan.CFActions))
	for _, a := range plan.CFActions {
		allCFIDs = append(allCFIDs, a.TrashID)
	}
	selectedCFMap := make(map[string]bool, len(syncReq.SelectedCFs))
	for _, cfID := range syncReq.SelectedCFs {
		selectedCFMap[cfID] = true
	}
	now := time.Now().Format(time.RFC3339)
	entry := core.SyncHistoryEntry{
		InstanceID:        inst.ID,
		InstanceType:      inst.Type,
		ProfileTrashID:    rule.TrashProfileID,
		ImportedProfileID: rule.ImportedProfileID,
		ProfileName:       targetName,
		ArrProfileID:      result.ArrProfileID,
		ArrProfileName:    result.ArrProfileName,
		SyncedCFs:         allCFIDs,
		SelectedCFs:       selectedCFMap,
		ExcludedCFs:       append([]string(nil), syncReq.ExcludedCFs...),
		ScoreOverrides:    syncReq.ScoreOverrides,
		QualityOverrides:  syncReq.QualityOverrides,
		QualityStructure:  syncReq.QualityStructure,
		Overrides:         syncReq.Overrides,
		Behavior:          syncReq.Behavior,
		// Mirrors the rest of this literal: syncReq is the intent that was
		// written, filled from the rule by FillQualitySizeIntent above.
		QualitySizeSource:    syncReq.QualitySizeSource,
		QualitySizesWritten:  result.QualitySizesWritten,
		QualitySizeSetName:   s.qsHistoryLabel(inst.Type, syncReq),
		QualitySizeOverrides: syncReq.QualitySizeOverrides,
		CFsCreated:           result.CFsCreated,
		CFsUpdated:           result.CFsUpdated,
		ScoresUpdated:        result.ScoresUpdated,
		LastSync:             now,
		AppliedAt:            now,
		TriggerType:          core.TriggerRestore,
		Changes: &core.SyncChanges{
			SettingsDetails: []string{fmt.Sprintf("Restored profile (created new ArrProfileID %d)", result.ArrProfileID)},
		},
		Categories: core.DeriveSyncCategories(result),
	}
	if err := s.Core.Config.UpsertSyncHistory(entry); err != nil {
		log.Printf("Restore: failed to persist sync history: %v", err)
	}

	// Clean up the orphaned history entries that pointed at the deleted
	// Arr profile. They contributed their saved intent to this very
	// restore and are no longer informational — the new entry above is
	// the live record going forward. Non-fatal: a failure here just
	// leaves the old rows in place, the restore itself already succeeded.
	if err := s.Core.Config.DeleteSyncHistory(inst.ID, oldArrProfileID); err != nil {
		log.Printf("Restore: cleanup of pre-restore history (arrProfileId=%d) failed (non-fatal): %v", oldArrProfileID, err)
	}

	s.Core.DebugLog.Logf(core.LogSync, "Restore: rule %s → %s | old arrProfileId=%d → new arrProfileId=%d (%s) | %d CFs created, %d updated, %d scores",
		id, inst.Name, oldArrProfileID, result.ArrProfileID, result.ArrProfileName,
		result.CFsCreated, result.CFsUpdated, result.ScoresUpdated)

	writeJSON(w, map[string]any{
		"arrProfileId":   result.ArrProfileID,
		"arrProfileName": result.ArrProfileName,
		"cfsCreated":     result.CFsCreated,
		"cfsUpdated":     result.CFsUpdated,
		"scoresUpdated":  result.ScoresUpdated,
	})
}

// handleRuleCustomizations returns a per-rule breakdown of how much each
// sync rule deviates from its TRaSH profile defaults. Read-only — does
// not touch sync state, never calls Arr, makes no writes. Used by the
// v3 Sync Rules list to render a per-row customization-count pill that
// matches what the detail view's "Override mode · N changes" header
// shows when the user opens the rule.
//
// Response shape: { ruleId: RuleCustomizations }. Rules whose target
// profile is missing from the current TRaSH snapshot return an empty
// breakdown (all zeros) — the caller can still render "—" for those.
func (s *Server) handleRuleCustomizations(w http.ResponseWriter, r *http.Request) {
	cfg := s.Core.Config.Get()

	// Per-appType caches so we don't re-lock TRaSH or re-list custom CFs
	// for every rule. customCFIDs is the registry of `custom:<id>` trash
	// IDs that ComputeRuleCustomizations uses to filter out dangling
	// references (custom CFs deleted from the registry but still in a
	// rule's scoreOverrides until CleanupDanglingCustomCFs runs).
	snapByApp := map[string]*core.AppData{}
	customByApp := map[string]map[string]bool{}
	getAppData := func(appType string) *core.AppData {
		if ad, ok := snapByApp[appType]; ok {
			return ad
		}
		ad := s.Core.Trash.GetAppData(appType)
		snapByApp[appType] = ad
		return ad
	}
	getCustomCFIDs := func(appType string) map[string]bool {
		if m, ok := customByApp[appType]; ok {
			return m
		}
		m := make(map[string]bool)
		// CustomCF.ID already carries the "custom:" prefix per its
		// json schema, so we use it as-is to match ScoreOverrides keys.
		for _, cf := range s.Core.CustomCFs.List(appType) {
			m[cf.ID] = true
		}
		customByApp[appType] = m
		return m
	}

	out := make(map[string]core.RuleCustomizations, len(cfg.AutoSync.Rules))
	for i := range cfg.AutoSync.Rules {
		rule := &cfg.AutoSync.Rules[i]
		inst, ok := s.Core.Config.GetInstance(rule.InstanceID)
		if !ok {
			out[rule.ID] = core.RuleCustomizations{}
			continue
		}
		ad := getAppData(inst.Type)
		if ad == nil {
			out[rule.ID] = core.RuleCustomizations{}
			continue
		}
		// Look up the TRaSH profile by trash ID. Rules can also target
		// imported profiles (ImportedProfileID set); those don't have
		// TRaSH defaults to diff against, so we return zeros.
		var profile *core.TrashQualityProfile
		if rule.TrashProfileID != "" {
			for _, p := range ad.Profiles {
				if p.TrashID == rule.TrashProfileID {
					profile = p
					break
				}
			}
		}
		out[rule.ID] = core.ComputeRuleCustomizations(rule, profile, ad, getCustomCFIDs(inst.Type), inst.Type)
	}

	writeJSON(w, out)
}
