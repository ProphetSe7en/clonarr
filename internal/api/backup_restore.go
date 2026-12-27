package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"sort"
	"time"

	"clonarr/internal/core"
)

// restoreBody names the backup to restore: a file in the backups folder
// (path) or one uploaded from the browser (backup), and what to restore.
type restoreBody struct {
	Path   string          `json:"path"`
	Backup json.RawMessage `json:"backup"`
	core.RestoreSelection
}

// restoreBackup reads the backup a restore request names.
func (s *Server) restoreBackup(w http.ResponseWriter, inst core.Instance, body restoreBody) (*core.BackupFile, core.BackupInfo, bool) {
	var b *core.BackupFile
	var info core.BackupInfo
	var err error
	if body.Path != "" {
		var data []byte
		data, b, err = s.Core.Backups.Read(body.Path)
		if err == nil {
			info = b.Info(body.Path, int64(len(data)))
		}
	} else if len(body.Backup) > 0 {
		b, err = core.ParseBackup(body.Backup)
		if err == nil {
			info = b.Info("", int64(len(body.Backup)))
		}
	} else {
		writeError(w, http.StatusBadRequest, "No backup given")
		return nil, info, false
	}
	if err != nil {
		backupFileError(w, err)
		return nil, info, false
	}
	if b.Target.Type != inst.Type {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("That is a %s backup; %s is %s", appName(b.Target.Type), inst.Name, appName(inst.Type)))
		return nil, info, false
	}
	return b, info, true
}

func appName(t string) string {
	switch t {
	case "radarr":
		return "Radarr"
	case "sonarr":
		return "Sonarr"
	}
	return "an unknown app"
}

// runSyncHandler runs the sync dry-run or apply handler for one request,
// so a profile restored with its rule goes through the same sync, history
// and rule bookkeeping as Undo in History.
func (s *Server) runSyncHandler(h http.HandlerFunc, path string, req core.SyncRequest) (int, []byte) {
	data, err := json.Marshal(req)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data)))
	return rec.Code, rec.Body.Bytes()
}

func handlerError(code int, body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return fmt.Sprintf("HTTP %d", code)
}

// planLines says in short lines what a dry run would change.
func planLines(p core.SyncPlan) []string {
	out := []string{}
	if p.CreateProfile {
		out = append(out, "Creates the profile again")
	}
	// The plan's order is not stable between runs, so each group is sorted
	// by name and the preview reads the same every time it is opened.
	cfs := []string{}
	for _, a := range p.CFActions {
		switch a.Action {
		case "create":
			cfs = append(cfs, "Adds custom format "+a.Name)
		case "update":
			cfs = append(cfs, "Updates custom format "+a.Name)
		}
	}
	sort.Strings(cfs)
	out = append(out, cfs...)
	scores := []core.ScoreAction{}
	for _, a := range p.ScoreActions {
		if a.Action != "unchanged" && a.OldScore != a.NewScore {
			scores = append(scores, a)
		}
	}
	sort.SliceStable(scores, func(i, j int) bool { return scores[i].CFName < scores[j].CFName })
	for _, a := range scores {
		out = append(out, fmt.Sprintf("%s: %d → %d", a.CFName, a.OldScore, a.NewScore))
	}
	out = append(out, p.QualityPreview...)
	out = append(out, p.SettingsPreview...)
	if n := len(p.QualitySizePreview); n > 0 {
		out = append(out, fmt.Sprintf("%d quality sizes", n))
	}
	return out
}

// handleRestorePreview compares a backup with the instance now. Read only.
// POST /api/instances/{id}/restore/preview
func (s *Server) handleRestorePreview(w http.ResponseWriter, r *http.Request) {
	// A restore can write hundreds of items and run several syncs, past
	// the server's 30s write timeout; the Arr calls keep their own.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[restoreBody](w, r, 64<<20)
	if !ok {
		return
	}
	b, info, ok := s.restoreBackup(w, inst, body)
	if !ok {
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	p, err := core.PlanArrRestore(client, inst, s.Core.Config.Get(), b)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for _, rs := range p.ManagedSyncs() {
		code, out := s.runSyncHandler(s.handleDryRun, "/api/sync/dry-run", rs.Request)
		if code != http.StatusOK {
			p.SetWill(rs.Profile, nil, handlerError(code, out))
			continue
		}
		var plan core.SyncPlan
		if err := json.Unmarshal(out, &plan); err != nil {
			p.SetWill(rs.Profile, nil, "could not read the dry run")
			continue
		}
		p.SetWill(rs.Profile, planLines(plan), "")
	}
	writeJSON(w, map[string]any{"backup": info, "preview": p})
}

// handleRestoreApply restores what the user chose from a backup. It first
// takes a backup of the instance as it is, so the restore can be undone.
// POST /api/instances/{id}/restore/apply
func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request) {
	// A restore can write hundreds of items and run several syncs, past
	// the server's 30s write timeout; the Arr calls keep their own.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[restoreBody](w, r, 64<<20)
	if !ok {
		return
	}
	b, _, ok := s.restoreBackup(w, inst, body)
	if !ok {
		return
	}
	sel := body.RestoreSelection

	mu := s.Core.GetSyncMutex(inst.ID)
	if !mu.TryLock() {
		writeError(w, http.StatusConflict, "A sync of "+inst.Name+" is running. Try again when it is done.")
		return
	}
	locked := true
	defer func() {
		if locked {
			mu.Unlock()
		}
	}()

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	cfg := s.Core.Config.Get()
	plan, err := core.PlanArrRestore(client, inst, cfg, b)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Nothing was restored: "+err.Error())
		return
	}
	sb, err := core.BuildArrBackup(client, inst, cfg, s.Core.Version, core.BackupKindBeforeRestore)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Nothing was restored: the backup taken first failed: "+err.Error())
		return
	}
	safety, err := s.Core.Backups.Write(sb)
	if err != nil {
		log.Printf("restore: could not write the backup of %s taken first: %v", inst.Name, err)
		writeError(w, http.StatusInternalServerError, "Nothing was restored: could not write the backup taken first")
		return
	}

	out, err := core.ApplyArrRestore(client, inst, b, sel)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Nothing was restored: "+err.Error())
		return
	}

	// Undoing a restore puts each profile's sync rule back as it was.
	// Otherwise a profile written as in the file would be undone by the
	// next sync of a rule that manages it: turn auto-sync off for that rule.
	back := plan.RulesBack(sel)
	targets := plan.ExactTargets(sel)
	var paused []string
	for _, name := range out.Profiles {
		if then, ok := back[name]; ok {
			id := out.ProfileIDs[name]
			keep, err := core.KeepIDsNow(client, b, then.KeepArrCFIDs)
			if id == 0 || err != nil {
				// Not put back: turn auto-sync off below instead, so no
				// rule's next sync undoes the profile just written.
				out.Errors = append(out.Errors, "Profile "+name+": its sync rule could not be put back as it was")
			} else {
				then.KeepArrCFIDs = keep
				s.putRuleBack(inst, name, then, id, out)
				continue
			}
		}
		id := targets[name]
		if id == 0 {
			id = out.ProfileIDs[name]
		}
		if id == 0 {
			continue
		}
		s.Core.Config.Update(func(c *core.Config) {
			for i := range c.AutoSync.Rules {
				rule := &c.AutoSync.Rules[i]
				if rule.InstanceID == inst.ID && rule.Enabled && rule.OrphanedAt == "" && rule.ArrProfileID == id {
					rule.Enabled = false
					paused = append(paused, name)
				}
			}
		})
	}
	for _, n := range paused {
		out.Done = append(out.Done, "Auto-sync turned off for the rule of "+n+", so its next sync does not undo the restore")
	}
	for _, n := range plan.Missing(sel) {
		out.Errors = append(out.Errors, "Profile "+n+": its sync rule changed since the preview; open the restore again")
	}

	// The rule syncs read the Arr after the writes above, so formats this
	// restore added again are found for the rules' keep lists.
	syncs := []core.RuleSync{}
	if len(plan.RuleSyncs(sel)) > 0 {
		replan, err := core.PlanArrRestore(client, inst, s.Core.Config.Get(), b)
		if err != nil {
			out.Errors = append(out.Errors, "Profiles with their sync rule: "+err.Error())
		} else {
			syncs = replan.RuleSyncs(sel)
		}
	}
	mu.Unlock()
	locked = false

	for _, rs := range syncs {
		s.restoreRuleSync(inst, rs, out)
	}

	log.Printf("restore: %s from a backup taken %s: %d done, %d failed", inst.Name, b.CreatedAt.Format(time.RFC3339), len(out.Done), len(out.Errors))
	writeJSON(w, map[string]any{"safety": safety, "done": out.Done, "errors": out.Errors})
}

// putRuleBack sets a profile's sync rule back as it was in the backup.
func (s *Server) putRuleBack(inst core.Instance, name string, then core.AutoSyncRule, id int, out *core.RestoreOutcome) {
	others := 0
	if err := s.Core.Config.Update(func(c *core.Config) { others = core.PutRuleBack(c, inst.ID, then, id) }); err != nil {
		log.Printf("restore: could not save the sync rule of %s on %s: %v", name, inst.Name, err)
	}
	state := "off"
	if then.Enabled {
		state = "on"
	}
	out.Done = append(out.Done, "Sync rule of "+name+" back as it was, auto-sync "+state)
	if others > 0 {
		out.Done = append(out.Done, "Auto-sync turned off for the other sync rule of "+name)
	}
}

// restoreRuleSync restores one profile with its rule from the backup: the
// rule gets the backup's settings, auto-sync included, and a normal sync
// runs.
//   - A rule manages the profile now: the sync updates that rule.
//   - Else the backup's rule is still here: it is pointed at the profile
//     (or, with the profile gone, at the one the sync creates).
//   - Else the sync creates a rule, with auto-sync as in the backup.
func (s *Server) restoreRuleSync(inst core.Instance, rs core.RuleSync, out *core.RestoreOutcome) {
	fail := func(msg string) { out.Errors = append(out.Errors, "Profile "+rs.Profile+": "+msg) }
	byID := func(id string, f func(rule *core.AutoSyncRule)) {
		s.Core.Config.Update(func(c *core.Config) {
			for i := range c.AutoSync.Rules {
				if c.AutoSync.Rules[i].ID == id && c.AutoSync.Rules[i].InstanceID == inst.ID {
					f(&c.AutoSync.Rules[i])
				}
			}
		})
	}
	target := rs.Request.ArrProfileID
	var before *core.AutoSyncRule
	if rs.OnTarget == "" && rs.RuleHere && target != 0 {
		// Nothing manages the profile now: point the backup's rule at it,
		// and put it back as it was if the sync fails.
		byID(rs.Snapshot.ID, func(rule *core.AutoSyncRule) {
			saved := *rule
			before = &saved
			rule.ArrProfileID = target
			rule.OrphanedAt = ""
		})
	}
	undo := func() {
		if before != nil {
			b := *before
			byID(b.ID, func(rule *core.AutoSyncRule) {
				rule.ArrProfileID, rule.OrphanedAt, rule.Enabled, rule.LastSyncError = b.ArrProfileID, b.OrphanedAt, b.Enabled, b.LastSyncError
			})
		}
	}
	code, res := s.runSyncHandler(s.handleApply, "/api/sync/apply", rs.Request)
	if code != http.StatusOK {
		undo()
		fail(handlerError(code, res))
		return
	}
	var result core.SyncResult
	if err := json.Unmarshal(res, &result); err != nil {
		undo()
		fail("could not read the sync result")
		return
	}
	if len(result.Errors) > 0 {
		undo()
		fail(result.Errors[0])
		return
	}
	arrID := target
	if result.ProfileCreated {
		arrID = result.ArrProfileID
	}
	auto := "auto-sync off"
	if rs.Snapshot.Enabled {
		auto = "auto-sync on"
	}
	setEnabled := func(id string) {
		byID(id, func(rule *core.AutoSyncRule) { rule.Enabled = rs.Snapshot.Enabled })
	}
	switch {
	case rs.OnTarget != "":
		setEnabled(rs.OnTarget)
		out.Done = append(out.Done, "Profile "+rs.Profile+" synced; its sync rule has the settings from the backup, "+auto)
	case target != 0:
		if rs.RuleHere {
			setEnabled(rs.Snapshot.ID)
			out.Done = append(out.Done, "Profile "+rs.Profile+" synced; its sync rule has the settings from the backup, "+auto)
		} else {
			s.setNewRuleEnabled(inst, arrID, rs.Snapshot)
			out.Done = append(out.Done, "Profile "+rs.Profile+" synced, and its sync rule created again")
		}
	default:
		// The profile was gone and the sync created it. Without the
		// backup's rule here, the rule the sync created is the one.
		// With it, that rule is folded into the backup's rule, which
		// keeps its id and gets the backup's auto-sync setting.
		if !rs.RuleHere {
			s.setNewRuleEnabled(inst, arrID, rs.Snapshot)
			out.Done = append(out.Done, "Profile "+rs.Profile+" created again with its sync rule")
			return
		}
		s.Core.Config.Update(func(c *core.Config) {
			newIdx, oldIdx := -1, -1
			for i, rule := range c.AutoSync.Rules {
				if rule.InstanceID != inst.ID {
					continue
				}
				if rule.ID == rs.Snapshot.ID {
					oldIdx = i
				} else if rule.ArrProfileID == arrID && newIdx < 0 {
					newIdx = i
				}
			}
			if oldIdx < 0 || newIdx < 0 {
				return
			}
			merged := c.AutoSync.Rules[newIdx]
			merged.ID = c.AutoSync.Rules[oldIdx].ID
			merged.Enabled = rs.Snapshot.Enabled
			merged.OrphanedAt = ""
			merged.Description = c.AutoSync.Rules[oldIdx].Description
			c.AutoSync.Rules[oldIdx] = merged
			c.AutoSync.Rules = append(c.AutoSync.Rules[:newIdx], c.AutoSync.Rules[newIdx+1:]...)
		})
		out.Done = append(out.Done, "Profile "+rs.Profile+" created again; its sync rule points at it")
	}
}

// setNewRuleEnabled gives the rule a sync just created for a profile the
// backup rule's auto-sync setting (it is created off) and notes.
func (s *Server) setNewRuleEnabled(inst core.Instance, arrID int, snap core.AutoSyncRule) {
	s.Core.Config.Update(func(c *core.Config) {
		for i := range c.AutoSync.Rules {
			rule := &c.AutoSync.Rules[i]
			if rule.InstanceID == inst.ID && rule.ArrProfileID == arrID && rule.OrphanedAt == "" {
				rule.Enabled = snap.Enabled
				if rule.Description == "" {
					rule.Description = snap.Description
				}
				return
			}
		}
	})
}
