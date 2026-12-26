package api

import (
	"clonarr/internal/arr"
	"clonarr/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- Instances ---

func (s *Server) handleListInstances(w http.ResponseWriter, r *http.Request) {
	cfg := s.Core.Config.Get()
	instances := cfg.Instances
	if instances == nil {
		instances = []core.Instance{}
	}
	// Mask secrets (safe: Get() returns deep copy)
	for i := range instances {
		if instances[i].APIKey != "" {
			instances[i].APIKey = maskKey(instances[i].APIKey)
		}
		if instances[i].Password != "" {
			instances[i].Password = maskKey(instances[i].Password)
		}
	}
	writeJSON(w, instances)
}

func (s *Server) handleCreateInstance(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var inst core.Instance
	if err := json.NewDecoder(r.Body).Decode(&inst); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	inst.Name = strings.TrimSpace(inst.Name)
	inst.Type = strings.TrimSpace(inst.Type)
	inst.URL = strings.TrimSpace(inst.URL)
	inst.APIKey = strings.TrimSpace(inst.APIKey)
	inst.Username = strings.TrimSpace(inst.Username)
	inst.Password = strings.TrimSpace(inst.Password)

	if inst.Name == "" || inst.URL == "" || inst.APIKey == "" {
		writeError(w, 400, "name, url, and apiKey are required")
		return
	}
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		writeError(w, 400, "type must be 'radarr' or 'sonarr'")
		return
	}
	if inst.ExternalAuth && (inst.Username == "" || inst.Password == "") {
		writeError(w, 400, "username and password are required when external authentication is enabled")
		return
	}
	if blocked, reason := isBlockedHost(inst.URL); blocked {
		writeError(w, 400, reason)
		return
	}

	created, err := s.Core.Config.AddInstance(inst)
	if err != nil {
		writeError(w, 500, "Failed to save instance")
		return
	}

	// Mask secrets in response
	created.APIKey = maskKey(created.APIKey)
	if created.Password != "" {
		created.Password = maskKey(created.Password)
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, created)
}

func (s *Server) handleUpdateInstance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, 400, "Missing instance ID")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var inst core.Instance
	if err := json.NewDecoder(r.Body).Decode(&inst); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	inst.Name = strings.TrimSpace(inst.Name)
	inst.Type = strings.TrimSpace(inst.Type)
	inst.URL = strings.TrimSpace(inst.URL)
	inst.APIKey = strings.TrimSpace(inst.APIKey)
	inst.Username = strings.TrimSpace(inst.Username)
	inst.Password = strings.TrimSpace(inst.Password)

	if inst.Name == "" || inst.URL == "" {
		writeError(w, 400, "name and url are required")
		return
	}
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		writeError(w, 400, "type must be 'radarr' or 'sonarr'")
		return
	}
	if inst.ExternalAuth && inst.Username == "" {
		writeError(w, 400, "username is required when external authentication is enabled")
		return
	}

	existing, hasExisting := s.Core.Config.GetInstance(id)

	// Only check the address when it changed, so saving other fields never
	// waits on a DNS lookup.
	if !hasExisting || inst.URL != existing.URL {
		if blocked, reason := isBlockedHost(inst.URL); blocked {
			writeError(w, 400, reason)
			return
		}
	}

	// If API key is empty or masked, keep the existing one
	if inst.APIKey == "" || isMasked(inst.APIKey) {
		if hasExisting {
			inst.APIKey = existing.APIKey
		}
	}
	// If password is empty or masked, keep the existing one
	if inst.Password == "" || isMasked(inst.Password) {
		if hasExisting {
			inst.Password = existing.Password
		}
	}
	if inst.ExternalAuth && inst.Password == "" {
		writeError(w, 400, "password is required when external authentication is enabled")
		return
	}

	moved := hasExisting && core.IdentityOf(inst) != core.IdentityOf(existing)
	if moved {
		// The schedulers must not see the new Arr with the old settings.
		upgradeSchedMu.Lock()
		defer upgradeSchedMu.Unlock()
		renameSchedMu.Lock()
		defer renameSchedMu.Unlock()
	}
	updated, err := s.Core.Config.UpdateInstance(id, inst)
	if err != nil {
		writeError(w, 404, err.Error())
		return
	}
	autoOff := false
	if moved && s.Core.Library != nil {
		autoOff = s.instanceMoved(existing, updated)
	}

	// Mask secrets in response
	updated.APIKey = maskKey(updated.APIKey)
	if updated.Password != "" {
		updated.Password = maskKey(updated.Password)
	}
	writeJSON(w, struct {
		core.Instance
		// LibraryAutoOff: automatic rename or Upgrade Search was on and is
		// now off, because the instance points at another Arr.
		LibraryAutoOff bool `json:"libraryAutoOff,omitempty"`
	}{updated, autoOff})
}

// instanceMoved brings the library data along after an instance's type,
// address or key was edited, or starts it over when it is another Arr now.
// Returns whether that turned off automatic rename or Upgrade Search. The
// caller holds both scheduler locks.
func (s *Server) instanceMoved(old, now core.Instance) bool {
	lib := s.Core.Library
	// What an earlier check found may be about another Arr.
	if s.Core.RenameScans != nil {
		s.Core.RenameScans.ForgetScan(now.ID)
	}
	wasOn := false
	if a, err := lib.RenameAutoFor(now.ID); err == nil && a.Interval() > 0 {
		wasOn = true
	}
	if set, ok, err := lib.UpgradeSettingsFor(now.ID); err == nil && ok && set.Auto {
		wasOn = true
	}
	reset, err := lib.InstanceEdited(now.ID, core.IdentityOf(old), core.IdentityOf(now))
	if err != nil {
		log.Printf("library: could not update the data of %s after it was edited: %v", now.Name, err)
	}
	if reset || !core.IdentityOf(old).SameArr(core.IdentityOf(now)) {
		// Checks and runs still going belong to the old Arr.
		if s.Core.RenameScans != nil {
			s.Core.RenameScans.Forget(now.ID)
		}
		if s.Core.UpgradeRuns != nil {
			s.Core.UpgradeRuns.Forget(now.ID)
			s.upgradeQ.remove(now.ID)
		}
	}
	return reset && wasOn
}

// stillArr says whether the instance is still configured and still the Arr
// it was when a run started.
func (s *Server) stillArr(inst core.Instance) bool {
	cur, ok := s.Core.Config.GetInstance(inst.ID)
	return ok && core.IdentityOf(inst).SameArr(core.IdentityOf(cur))
}

// checkIdentity checks that the library data of an instance belongs to the
// Arr configured now. inst may be a copy from before an edit; answered says
// that the Arr just answered with inst's address and key. Returns true when
// the data was started over, or inst is no longer the same Arr: leave the
// work undone.
func (s *Server) checkIdentity(inst core.Instance, answered bool) (bool, error) {
	if !s.stillArr(inst) {
		return true, nil
	}
	cur, _ := s.Core.Config.GetInstance(inst.ID)
	now := core.IdentityOf(cur)
	if answered && now == core.IdentityOf(inst) {
		return s.Core.Library.ConfirmIdentity(cur.ID, now)
	}
	return s.Core.Library.CheckIdentity(cur.ID, now)
}

// handleSetInstanceAutoSyncPaused toggles the per-instance auto-sync
// pause flag. Replaces the global AutoSync.Paused setting for v3 —
// each instance can be paused independently while manual sync actions
// remain available regardless of pause state.
func (s *Server) handleSetInstanceAutoSyncPaused(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, 400, "Missing instance ID")
		return
	}
	req, ok := decodeJSON[struct {
		Paused bool `json:"paused"`
	}](w, r, 256)
	if !ok {
		return
	}
	// Validate before touching disk — a bogus ID used to slip past
	// Config.Update (no-op closure) and trigger an unnecessary disk
	// flush before the 404 was returned.
	if _, found := s.Core.Config.GetInstance(id); !found {
		writeError(w, 404, "Instance not found")
		return
	}
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.Instances {
			if cfg.Instances[i].ID == id {
				cfg.Instances[i].AutoSyncPaused = req.Paused
				return
			}
		}
	}); err != nil {
		writeError(w, 500, "Failed to update instance")
		return
	}
	writeJSON(w, map[string]any{"id": id, "autoSyncPaused": req.Paused})
}

func (s *Server) handleDeleteInstance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, 400, "Missing instance ID")
		return
	}

	if err := s.Core.Config.DeleteInstance(id); err != nil {
		writeError(w, 404, err.Error())
		return
	}
	if s.Core.RenameScans != nil {
		s.Core.RenameScans.Forget(id)
		if s.Core.UpgradeRuns != nil {
			s.Core.UpgradeRuns.Forget(id)
			s.upgradeQ.remove(id)
		}
		if s.Core.Library != nil {
			if err := s.Core.Library.RemoveInstance(id); err != nil {
				log.Printf("library: could not remove the data of a deleted instance: %v", err)
			}
		}
	}
	writeJSON(w, map[string]string{"status": "deleted"})
}

// --- core.Instance Test ---

func (s *Server) handleTestInstance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, 400, "Missing instance ID")
		return
	}

	inst, ok := s.Core.Config.GetInstance(id)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	status, err := client.TestConnection()
	if err != nil {
		errMsg := err.Error()
		if core.IsConnectionError(err) {
			errMsg = inst.Name + " is not reachable. Check that the instance is running and the URL is correct"
		}
		writeJSON(w, map[string]any{
			"connected": false,
			"error":     errMsg,
		})
		return
	}

	// It answered: its address and key are what later edits are held against.
	if lib := s.Core.Library; lib != nil && lib.HasData(inst.ID) {
		if _, err := s.checkIdentity(inst, true); err != nil {
			log.Printf("library: check the folder of %s: %v", inst.Name, err)
		}
	}

	writeJSON(w, map[string]any{
		"connected": true,
		"appName":   status.AppName,
		"version":   status.Version,
	})
}

// isBlockedHost reports whether an Arr instance URL should be rejected when it
// is tested or saved. Radarr and Sonarr normally live on the local network, on
// the same host (localhost, host networking) or behind a shared network
// container, so loopback and private addresses are allowed. Only cloud
// metadata endpoints are refused. This is a guardrail against pointing the
// stored API key at a metadata service, not a security boundary: the name is
// resolved separately from the later connection, and redirects are not
// checked. DNS failures and slow lookups pass through so the connection error
// explains the real problem.
func isBlockedHost(rawURL string) (bool, string) {
	if lower := strings.ToLower(rawURL); !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return true, "Invalid URL"
	}
	host := u.Hostname()
	if host == "" {
		return true, "URL has no host"
	}
	const reason = "This address points at a cloud metadata service, not a Radarr or Sonarr instance"
	if ip := net.ParseIP(host); ip != nil {
		if isMetadataIP(ip) {
			return true, reason
		}
		return false, ""
	}
	// Bounded so a slow or unreachable DNS server cannot stall Save.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return false, ""
	}
	for _, ipStr := range ips {
		if ip := net.ParseIP(ipStr); ip != nil && isMetadataIP(ip) {
			return true, reason
		}
	}
	return false, ""
}

// metadataIPs are the well-known cloud instance metadata endpoints: AWS, GCP,
// Azure and most others on 169.254.169.254, AWS ECS task metadata on
// 169.254.170.2, and the AWS IPv6 endpoint.
var metadataIPs = []net.IP{
	net.ParseIP("169.254.169.254"),
	net.ParseIP("169.254.170.2"),
	net.ParseIP("fd00:ec2::254"),
}

func isMetadataIP(ip net.IP) bool {
	for _, m := range metadataIPs {
		if ip.Equal(m) { // Equal also matches the IPv4-mapped IPv6 form
			return true
		}
	}
	return false
}

// handleTestConnection tests the connection details typed into the instance
// form, before they are saved. When editing an existing instance the form
// leaves the API key and password blank to keep the stored ones, so the
// request carries instanceId and blank or masked secrets are filled in from
// the saved instance, the same way handleUpdateInstance does on save. Every
// other field (URL, external auth, username) comes from the form.
func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		InstanceID   string `json:"instanceId"`
		URL          string `json:"url"`
		APIKey       string `json:"apiKey"`
		ExternalAuth bool   `json:"externalAuth"`
		Username     string `json:"username"`
		Password     string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	req.APIKey = strings.TrimSpace(req.APIKey)
	req.Username = strings.TrimSpace(req.Username)
	req.Password = strings.TrimSpace(req.Password)
	if existing, ok := s.Core.Config.GetInstance(strings.TrimSpace(req.InstanceID)); ok {
		if req.APIKey == "" || isMasked(req.APIKey) {
			req.APIKey = existing.APIKey
		}
		if req.Password == "" || isMasked(req.Password) {
			req.Password = existing.Password
		}
	}
	if req.URL == "" || req.APIKey == "" {
		writeError(w, 400, "url and apiKey are required")
		return
	}
	if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		req.URL = "http://" + req.URL
	}
	if blocked, reason := isBlockedHost(req.URL); blocked {
		writeError(w, 400, reason)
		return
	}

	u, p := "", ""
	if req.ExternalAuth {
		u, p = req.Username, req.Password
	}
	client := arr.NewArrClient(req.URL, req.APIKey, u, p, s.Core.HTTPClient)
	status, err := client.TestConnection()
	if err != nil {
		errMsg := err.Error()
		if core.IsConnectionError(err) {
			errMsg = "Instance is not reachable. Check that the URL is correct and the instance is running"
		}
		writeJSON(w, map[string]any{
			"connected": false,
			"error":     errMsg,
		})
		return
	}

	writeJSON(w, map[string]any{
		"connected": true,
		"appName":   status.AppName,
		"version":   status.Version,
	})
}

// --- core.Instance Data (profiles, CFs from Arr) ---

func (s *Server) handleInstanceProfiles(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	profiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to connect to instance")
		return
	}
	writeJSON(w, profiles)
}

// handleQualityDefinitions returns quality names from an Arr instance for the quality builder.
func (s *Server) handleQualityDefinitions(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	defs, err := client.ListQualityDefinitions()
	if err != nil {
		writeError(w, 502, "Failed to fetch quality definitions: "+err.Error())
		return
	}
	// Return just quality names in order
	type QDef struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	result := make([]QDef, 0, len(defs))
	for _, d := range defs {
		result = append(result, QDef{ID: d.Quality.ID, Name: d.Quality.Name})
	}
	writeJSON(w, result)
}

// handleRenameProfile renames a quality profile in an Arr instance and updates local sync history.
func (s *Server) handleRenameProfile(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}
	profileID, err := strconv.Atoi(r.PathValue("profileId"))
	if err != nil || profileID <= 0 {
		writeError(w, 400, "Invalid profile ID")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, 400, "Name is required")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, 400, "Name is required")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	profiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to list profiles: "+err.Error())
		return
	}
	var target *arr.ArrQualityProfile
	for i := range profiles {
		if profiles[i].ID == profileID {
			target = &profiles[i]
			break
		}
	}
	if target == nil {
		writeError(w, 404, "Profile not found in Arr")
		return
	}

	// Check for duplicate name
	for _, p := range profiles {
		if p.ID != profileID && strings.EqualFold(p.Name, req.Name) {
			writeError(w, 409, fmt.Sprintf("Profile %q already exists (ID %d)", p.Name, p.ID))
			return
		}
	}

	oldName := target.Name
	target.Name = req.Name
	if err := client.UpdateProfile(target); err != nil {
		writeError(w, 502, "Failed to rename profile: "+err.Error())
		return
	}

	// Update local sync history and auto-sync rules
	s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.SyncHistory {
			if cfg.SyncHistory[i].InstanceID == inst.ID && cfg.SyncHistory[i].ArrProfileID == profileID {
				cfg.SyncHistory[i].ArrProfileName = req.Name
			}
		}
		for i := range cfg.AutoSync.Rules {
			if cfg.AutoSync.Rules[i].InstanceID == inst.ID && cfg.AutoSync.Rules[i].ArrProfileID == profileID {
				// Rule doesn't store arrProfileName, but keep for future
			}
		}
	})

	log.Printf("Renamed profile %d on %s: %q → %q", profileID, inst.Name, oldName, req.Name)
	writeJSON(w, map[string]any{"ok": true, "oldName": oldName, "newName": req.Name})
}

// handleInstanceProfileExport fetches a profile from an Arr instance,
// converts it to an core.ImportedProfile (same as the import system), and saves it.
func (s *Server) handleInstanceProfileExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	profileIdStr := r.PathValue("profileId")
	profileId, err := strconv.Atoi(profileIdStr)
	if err != nil {
		writeError(w, 400, "Invalid profile ID")
		return
	}

	inst, ok := s.Core.Config.GetInstance(id)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)

	profiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to fetch profiles: "+err.Error())
		return
	}

	var profile *arr.ArrQualityProfile
	for i := range profiles {
		if profiles[i].ID == profileId {
			profile = &profiles[i]
			break
		}
	}
	if profile == nil {
		writeError(w, 404, "Profile not found in instance")
		return
	}

	arrCFs, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to fetch custom formats: "+err.Error())
		return
	}

	// Build Arr CF ID → name map
	arrCFNames := make(map[int]string, len(arrCFs))
	for _, cf := range arrCFs {
		arrCFNames[cf.ID] = cf.Name
	}

	// Build CF name → id map from TRaSH data + the user's custom CFs. Custom CFs created
	// in Clonarr (ccf.ID is a "custom:<hex>" UUID, not a TRaSH hex) still need to resolve
	// here so imports surface them in the Builder's Custom group. TRaSH wins on name
	// collision — matches how the sync engine prefers TRaSH for known names.
	ad := s.Core.Trash.GetAppData(inst.Type)
	customCFs := s.Core.CustomCFs.List(inst.Type)
	customCFByID := make(map[string]core.CustomCF, len(customCFs))
	nameToTrashID := make(map[string]string)
	if ad != nil {
		for trashID, cf := range ad.CustomFormats {
			nameToTrashID[cf.Name] = trashID
		}
	}
	for _, ccf := range customCFs {
		customCFByID[ccf.ID] = ccf
		if _, exists := nameToTrashID[ccf.Name]; !exists {
			nameToTrashID[ccf.Name] = ccf.ID
		}
	}

	// Consult Clonarr's sync history for this instance + profile. Arr lists ALL CFs on
	// every profile (score=0 by default), so a naive import can't distinguish "unused
	// Arr default" from "user's intentional score-0 extra". When this profile was previously
	// synced via Clonarr, SyncedCFs + ScoreOverrides tell us exactly which CFs are tracked
	// — we allow score=0 through for those. Mirrors the same enrichment handleCompareProfile
	// added in the Compare flow (commit 082963c). Arr CF IDs (not trash_ids) are used so
	// the skip check stays a cheap map lookup in the FormatItems loop.
	knownArrIDs := make(map[int]bool)
	if ad != nil || len(customCFByID) > 0 {
		// Case-sensitive lookup mirrors sync.go's matching policy. Two
		// case-different CFs in Arr (e.g. "720p" + "720P") are distinct
		// entries; the rule's CF must match exactly so we don't claim
		// drift-free when one of them is actually orphan.
		arrByName := make(map[string]int, len(arrCFs))
		for i := range arrCFs {
			arrByName[arrCFs[i].Name] = arrCFs[i].ID
		}
		resolveArrID := func(id string) {
			var name string
			if ad != nil {
				if tcf, ok := ad.CustomFormats[id]; ok {
					name = tcf.Name
				}
			}
			if name == "" {
				if ccf, ok := customCFByID[id]; ok {
					name = ccf.Name
				}
			}
			if name == "" {
				return
			}
			if arrID, ok := arrByName[name]; ok {
				knownArrIDs[arrID] = true
			}
		}
		for _, sh := range s.Core.Config.GetSyncHistory(inst.ID) {
			if sh.ArrProfileID != profileId {
				continue
			}
			for _, id := range sh.SyncedCFs {
				resolveArrID(id)
			}
			for id := range sh.ScoreOverrides {
				resolveArrID(id)
			}
			break
		}
	}

	// Map profile formatItems: Arr CF ID → trash_id + score.
	// Non-zero scores always flow through. Zero scores flow through only when sync history
	// marks the CF as intentionally tracked for this profile — otherwise we'd flood the
	// Builder with every Arr default.
	formatItems := make(map[string]int)
	formatComments := make(map[string]string)
	unmapped := []string{}
	for _, fi := range profile.FormatItems {
		if fi.Score == 0 && !knownArrIDs[fi.Format] {
			continue
		}
		cfName := fi.Name
		if cfName == "" {
			cfName = arrCFNames[fi.Format]
		}
		if cfName == "" {
			continue
		}
		if trashID, ok := nameToTrashID[cfName]; ok {
			formatItems[trashID] = fi.Score
			formatComments[trashID] = cfName
		} else {
			unmapped = append(unmapped, cfName)
		}
	}

	// Resolve formatGroups from TRaSH CF group data (same logic as import)
	var formatGroups map[string]string
	if ad != nil {
		formatGroups = make(map[string]string)
		for _, g := range ad.CFGroups {
			for _, cf := range g.CustomFormats {
				if _, ok := formatItems[cf.TrashID]; ok {
					formatGroups[cf.TrashID] = g.Name
				}
			}
		}
	}

	// Map quality items (Radarr API returns lowest priority first, reverse for TRaSH format)
	var qualities []core.QualityItem
	for _, qi := range profile.Items {
		// MinSize/MaxSize/PreferredSize are only populated by the versions
		// that keep quality sizes on the profile (Sonarr v5 and later). They
		// have to come along or exporting a profile from such an instance
		// stores no sizes, and importing it elsewhere silently loses them.
		// profile is local to this handler, so sharing the pointers is safe.
		q := core.QualityItem{
			Allowed:       qi.Allowed,
			MinSize:       qi.MinSize,
			MaxSize:       qi.MaxSize,
			PreferredSize: qi.PreferredSize,
		}
		if qi.Quality != nil {
			q.Name = qi.Quality.Name
		} else if qi.Name != "" {
			q.Name = qi.Name
			for _, sub := range qi.Items {
				if sub.Quality != nil {
					q.Items = append(q.Items, sub.Quality.Name)
				}
			}
			// Reverse nested items to match TRaSH/clonarr UI order (top of group = first).
			// Arr API stores items[0] = bottom, items[last] = top; clonarr renders array
			// top-down. Without this reverse, imported groups display reversed in clonarr
			// vs Arr UI.
			for i, j := 0, len(q.Items)-1; i < j; i, j = i+1, j-1 {
				q.Items[i], q.Items[j] = q.Items[j], q.Items[i]
			}
		}
		qualities = append(qualities, q)
	}
	// Reverse top-level to match TRaSH format (highest priority / allowed first)
	for i, j := 0, len(qualities)-1; i < j; i, j = i+1, j-1 {
		qualities[i], qualities[j] = qualities[j], qualities[i]
	}

	// Resolve cutoff name — check both quality groups (by group ID) and individual qualities
	cutoffName := ""
	for _, qi := range profile.Items {
		if qi.Quality != nil && qi.Quality.ID == profile.Cutoff {
			cutoffName = qi.Quality.Name
			break
		}
		// Quality group: ID is the group ID, Name is the group name (e.g. "Bluray|WEB-2160p")
		if qi.Quality == nil && qi.ID == profile.Cutoff && qi.Name != "" {
			cutoffName = qi.Name
			break
		}
		for _, sub := range qi.Items {
			if sub.Quality != nil && sub.Quality.ID == profile.Cutoff {
				cutoffName = qi.Name // Use group name as cutoff
				break
			}
		}
		if cutoffName != "" {
			break
		}
	}

	// Language
	lang := "Original"
	if profile.Language != nil && profile.Language.Name != "" {
		lang = profile.Language.Name
	}

	// Create core.ImportedProfile — same struct as the import system
	imported := core.ImportedProfile{
		ID:                    core.GenerateID(),
		Name:                  profile.Name,
		AppType:               inst.Type,
		Source:                "instance",
		UpgradeAllowed:        profile.UpgradeAllowed,
		Cutoff:                cutoffName,
		CutoffScore:           profile.CutoffFormatScore,
		MinFormatScore:        profile.MinFormatScore,
		MinUpgradeFormatScore: profile.MinUpgradeFormatScore,
		Language:              lang,
		FormatItems:           formatItems,
		FormatComments:        formatComments,
		FormatGroups:          formatGroups,
		Qualities:             qualities,
		ImportedAt:            time.Now().UTC().Format(time.RFC3339),
	}

	// Return data without saving — user decides to save via Create Profile button
	writeJSON(w, map[string]any{
		"profile":  imported,
		"unmapped": unmapped,
	})
}

func (s *Server) handleInstanceLanguages(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	languages, err := client.ListLanguages()
	if err != nil {
		writeError(w, 502, "Failed to fetch languages")
		return
	}
	writeJSON(w, languages)
}

// handleInstanceBackup creates a backup of selected profiles + CFs, or CFs only.
// POST body: { "profileIds": [1,2], "extraCfIds": [5,10], "cfIds": [3,4] }
// Mode 1 (profiles): profileIds selects profiles; CFs with score≠0 auto-included; extraCfIds adds score=0 CFs.
// Mode 2 (CFs only): cfIds selects specific CFs without profiles.
func (s *Server) handleInstanceBackup(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	req, ok := decodeJSON[struct {
		ProfileIDs []int `json:"profileIds"`
		ExtraCFIDs []int `json:"extraCfIds"`
		CFIDs      []int `json:"cfIds"`
	}](w, r, 1<<20)
	if !ok {
		return
	}
	if len(req.ProfileIDs) == 0 && len(req.CFIDs) == 0 {
		writeError(w, 400, "No profiles or custom formats selected")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)

	allCFs, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to fetch custom formats: "+err.Error())
		return
	}

	var selectedProfiles []arr.ArrQualityProfile
	var selectedCFs []arr.ArrCF

	if len(req.CFIDs) > 0 && len(req.ProfileIDs) == 0 {
		// CF-only backup mode
		cfIDSet := make(map[int]bool, len(req.CFIDs))
		for _, id := range req.CFIDs {
			cfIDSet[id] = true
		}
		for _, cf := range allCFs {
			if cfIDSet[cf.ID] {
				selectedCFs = append(selectedCFs, cf)
			}
		}
	} else {
		// Profile backup mode
		profiles, err := client.ListProfiles()
		if err != nil {
			writeError(w, 502, "Failed to fetch profiles: "+err.Error())
			return
		}

		selectedIDs := make(map[int]bool, len(req.ProfileIDs))
		for _, pid := range req.ProfileIDs {
			selectedIDs[pid] = true
		}
		for _, p := range profiles {
			if selectedIDs[p.ID] {
				selectedProfiles = append(selectedProfiles, p)
			}
		}

		// Collect CF IDs: auto-include any CF with score ≠ 0 in selected profiles
		includeCFIDs := make(map[int]bool)
		for _, p := range selectedProfiles {
			for _, fi := range p.FormatItems {
				if fi.Score != 0 {
					includeCFIDs[fi.Format] = true
				}
			}
		}
		for _, cfid := range req.ExtraCFIDs {
			includeCFIDs[cfid] = true
		}
		for _, cf := range allCFs {
			if includeCFIDs[cf.ID] {
				selectedCFs = append(selectedCFs, cf)
			}
		}
	}

	backup := map[string]any{
		"_clonarrBackup": true,
		"version":        2,
		"instanceName":   inst.Name,
		"instanceType":   inst.Type,
		"exportedAt":     time.Now().UTC().Format(time.RFC3339),
		"profiles":       selectedProfiles,
		"customFormats":  selectedCFs,
	}
	writeJSON(w, backup)
}

// handleInstanceRestore applies a backup to an instance.
// POST body: the backup JSON with profiles + customFormats arrays.
// dryRun query param: if "true", returns a preview without applying.
func (s *Server) handleInstanceRestore(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	dryRun := r.URL.Query().Get("dryRun") == "true"

	backup, ok := decodeJSON[struct {
		Profiles      []arr.ArrQualityProfile `json:"profiles"`
		CustomFormats []arr.ArrCF             `json:"customFormats"`
	}](w, r, 10<<20)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)

	// Fetch current state from instance
	existingCFs, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to fetch custom formats: "+err.Error())
		return
	}
	existingProfiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to fetch profiles: "+err.Error())
		return
	}

	// Build name→ID maps for matching. Case-sensitive — mirrors sync.go's
	// CF-matching policy. Restoring a backup that contains "PCOK" against
	// an Arr that has only "pcok" creates a new CF rather than collapsing
	// onto the case-different one (which would surprise the user, since
	// the backup explicitly recorded "PCOK").
	existingCFByName := make(map[string]*arr.ArrCF, len(existingCFs))
	for i := range existingCFs {
		existingCFByName[existingCFs[i].Name] = &existingCFs[i]
	}
	existingProfileByName := make(map[string]*arr.ArrQualityProfile, len(existingProfiles))
	for i := range existingProfiles {
		existingProfileByName[existingProfiles[i].Name] = &existingProfiles[i]
	}

	type RestoreAction struct {
		Type   string `json:"type"`   // "cf" or "profile"
		Action string `json:"action"` // "create" or "update"
		Name   string `json:"name"`
		Error  string `json:"error,omitempty"`
	}
	var actions []RestoreAction

	// Old CF ID → new CF ID mapping (for remapping profile formatItems)
	cfIDMap := make(map[int]int)

	// Step 1: Restore Custom Formats
	for _, cf := range backup.CustomFormats {
		oldID := cf.ID
		existing := existingCFByName[cf.Name]
		action := "create"
		if existing != nil {
			action = "update"
		}

		if dryRun {
			actions = append(actions, RestoreAction{Type: "cf", Action: action, Name: cf.Name})
			if existing != nil {
				cfIDMap[oldID] = existing.ID
			} else {
				cfIDMap[oldID] = -1 // placeholder for new CFs
			}
			continue
		}

		cf.ID = 0 // Clear for create
		if existing != nil {
			// Update existing CF
			result, err := client.UpdateCustomFormat(existing.ID, &cf)
			if err != nil {
				actions = append(actions, RestoreAction{Type: "cf", Action: action, Name: cf.Name, Error: err.Error()})
				continue
			}
			cfIDMap[oldID] = result.ID
		} else {
			// Create new CF
			result, err := client.CreateCustomFormat(&cf)
			if err != nil {
				actions = append(actions, RestoreAction{Type: "cf", Action: action, Name: cf.Name, Error: err.Error()})
				continue
			}
			cfIDMap[oldID] = result.ID
		}
		actions = append(actions, RestoreAction{Type: "cf", Action: action, Name: cf.Name})
	}

	// Step 2: Restore Profiles (remap CF IDs in formatItems)
	for _, profile := range backup.Profiles {
		existing := existingProfileByName[profile.Name]
		action := "create"
		if existing != nil {
			action = "update"
		}

		// Remap formatItems CF IDs from backup IDs to current instance IDs
		if !dryRun {
			// Build name→backupCF map for fallback matching
			backupCFByID := make(map[int]string)
			for _, cf := range backup.CustomFormats {
				backupCFByID[cf.ID] = cf.Name
			}
			// Remap using cfIDMap, or match by name against current instance
			for i := range profile.FormatItems {
				fi := &profile.FormatItems[i]
				if newID, ok := cfIDMap[fi.Format]; ok {
					fi.Format = newID
				} else if cfName := backupCFByID[fi.Format]; cfName != "" {
					if ecf := existingCFByName[cfName]; ecf != nil {
						fi.Format = ecf.ID
					}
				}
			}
		}

		if dryRun {
			actions = append(actions, RestoreAction{Type: "profile", Action: action, Name: profile.Name})
			continue
		}

		if existing != nil {
			// Update: merge formatItems scores into existing profile
			profile.ID = existing.ID
			// Keep existing quality items structure (don't overwrite allowed qualities)
			profile.Items = existing.Items
			if err := client.UpdateProfile(&profile); err != nil {
				actions = append(actions, RestoreAction{Type: "profile", Action: action, Name: profile.Name, Error: err.Error()})
				continue
			}
		} else {
			// Create new profile
			profile.ID = 0
			if _, err := client.CreateProfile(&profile); err != nil {
				actions = append(actions, RestoreAction{Type: "profile", Action: action, Name: profile.Name, Error: err.Error()})
				continue
			}
		}
		actions = append(actions, RestoreAction{Type: "profile", Action: action, Name: profile.Name})
	}

	writeJSON(w, map[string]any{"actions": actions, "dryRun": dryRun})
}

func (s *Server) handleInstanceCFs(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	cfs, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to connect to instance")
		return
	}
	writeJSON(w, cfs)
}

// handleAddCFsToInstance pushes one or more TRaSH or user-custom CFs into
// an Arr instance's CustomFormats list. Profiles are NOT touched — the
// CFs become available for matching (so the Scoring Sandbox /parse path
// can pick them up, and so the next sync has them ready) without
// automatically appearing in any quality profile.
//
// Collisions (a CF with the same name already exists in Arr) are
// reported back as "skipped"; existing CFs are NEVER overwritten so a
// stray click can't clobber user edits. Failures (network, validation)
// continue to the next CF instead of aborting the whole batch.
func (s *Server) handleAddCFsToInstance(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	var body struct {
		TrashIDs    []string `json:"trashIds"`
		CustomCFIDs []string `json:"customCFIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "Invalid request body")
		return
	}
	if len(body.TrashIDs) == 0 && len(body.CustomCFIDs) == 0 {
		writeError(w, 400, "No CFs specified")
		return
	}

	// Resolve each id to a TRaSH or custom CF, then to an Arr API payload.
	// trashID and customCFID are mutually exclusive on a single item; we
	// keep both fields so the post-push PushedCFs persistence loop can tell
	// which catalog the CF came from without re-resolving by name.
	type pushItem struct {
		name       string
		arrCF      *arr.ArrCF
		trashID    string
		customCFID string
	}
	var items []pushItem

	ad := s.Core.Trash.GetAppData(inst.Type)
	for _, tid := range body.TrashIDs {
		if ad == nil {
			break
		}
		cf, ok := ad.CustomFormats[tid]
		if !ok {
			continue
		}
		items = append(items, pushItem{name: cf.Name, arrCF: core.TrashCFToArr(cf), trashID: tid})
	}
	for _, cid := range body.CustomCFIDs {
		ccf, ok := s.Core.CustomCFs.Get(cid)
		if !ok {
			continue
		}
		if ccf.AppType != inst.Type {
			continue // wrong app type, skip silently
		}
		items = append(items, pushItem{name: ccf.Name, arrCF: core.CustomCFToArr(&ccf), customCFID: cid})
	}

	if len(items) == 0 {
		writeError(w, 404, "None of the requested CFs were found")
		return
	}

	// One ListCustomFormats call up front for collision detection — cheaper
	// than checking per CF and gives the same answer for the batch.
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	existing, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to list existing CFs: "+err.Error())
		return
	}
	existingByName := make(map[string]bool, len(existing))
	for _, cf := range existing {
		existingByName[strings.ToLower(cf.Name)] = true
	}

	added := []string{}
	skipped := []string{}
	type failedItem struct {
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	failed := []failedItem{}
	// addedRecords mirrors added but carries the source IDs needed to
	// persist into Instance.PushedCFs so the Custom Formats > In use
	// sub-tab can later classify this CF as Managed (added directly).
	addedRecords := []core.PushedCFRecord{}

	for _, it := range items {
		if existingByName[strings.ToLower(it.name)] {
			skipped = append(skipped, it.name)
			continue
		}
		if _, err := client.CreateCustomFormat(it.arrCF); err != nil {
			failed = append(failed, failedItem{Name: it.name, Error: err.Error()})
			continue
		}
		added = append(added, it.name)
		addedRecords = append(addedRecords, core.PushedCFRecord{
			TrashID:    it.trashID,
			CustomCFID: it.customCFID,
			Name:       it.name,
			AddedAt:    time.Now().UTC().Format(time.RFC3339),
		})
		// Throttle between writes to be gentle on slow Arr instances;
		// matches the per-create delay used by the main sync engine.
		time.Sleep(100 * time.Millisecond)
	}

	// Persist the new PushedCFs entries on this instance. De-dup by Name
	// against existing entries so a re-push (e.g. after the user deleted
	// the CF on Arr and added it back via "+") refreshes AddedAt rather
	// than producing a duplicate row. Best-effort: a save failure is
	// logged but does not fail the request - the CFs are already on Arr
	// and the user expects success. Worst case is they show up as
	// Unmanaged on the In use tab until the next push refreshes the list.
	if len(addedRecords) > 0 {
		if err := s.Core.Config.Update(func(cfg *core.Config) {
			for i := range cfg.Instances {
				if cfg.Instances[i].ID != inst.ID {
					continue
				}
				existing := cfg.Instances[i].PushedCFs
				for _, rec := range addedRecords {
					replaced := false
					for j := range existing {
						if strings.EqualFold(existing[j].Name, rec.Name) {
							existing[j] = rec
							replaced = true
							break
						}
					}
					if !replaced {
						existing = append(existing, rec)
					}
				}
				cfg.Instances[i].PushedCFs = existing
				return
			}
		}); err != nil {
			log.Printf("handleAddCFsToInstance: PushedCFs persist failed for instance %s: %v", inst.ID, err)
		}
	}

	writeJSON(w, map[string]any{
		"added":   added,
		"skipped": skipped,
		"failed":  failed,
	})
}

// handleManageExistingCF "adopts" an unmanaged CF that already exists on
// the Arr instance, recording it in Instance.PushedCFs so future In use
// loads classify it as Managed (added-directly) instead of Unmanaged.
// No Arr writes happen here - the CF must already be on Arr; this is
// purely a clonarr-side ownership claim.
//
// Body: { trashId?: string, customCFId?: string }  (exactly one set)
//
// Use case: user has a CF on Arr that matches a TRaSH or custom CF by
// name, sees "External" in the In use tab, and decides to let clonarr
// manage it from now on. Click Manage -> appended to PushedCFs -> the
// CF moves to the Managed bucket without any data destruction.
func (s *Server) handleManageExistingCF(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	var body struct {
		TrashID    string `json:"trashId"`
		CustomCFID string `json:"customCFId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "Invalid request body")
		return
	}
	if (body.TrashID == "" && body.CustomCFID == "") || (body.TrashID != "" && body.CustomCFID != "") {
		writeError(w, 400, "Specify exactly one of trashId or customCFId")
		return
	}

	// Resolve the expected CF name from the source ID.
	var expectedName string
	if body.TrashID != "" {
		ad := s.Core.Trash.GetAppData(inst.Type)
		if ad == nil {
			writeError(w, 404, "TRaSH data not loaded for this app type")
			return
		}
		cf, ok := ad.CustomFormats[body.TrashID]
		if !ok || cf == nil {
			writeError(w, 404, "TRaSH CF not found by id")
			return
		}
		expectedName = cf.Name
	} else {
		ccf, ok := s.Core.CustomCFs.Get(body.CustomCFID)
		if !ok {
			writeError(w, 404, "Custom CF not found by id")
			return
		}
		if ccf.AppType != inst.Type {
			writeError(w, 400, "Custom CF app type does not match this instance")
			return
		}
		expectedName = ccf.Name
	}

	// Verify the CF actually exists on Arr by name. We do not modify
	// it; we just claim ownership in clonarr's records. If it is not
	// there, the adopt is meaningless - either the user clicked from a
	// stale list or something deleted the CF on Arr in the meantime.
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	existing, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to verify CF on Arr: "+err.Error())
		return
	}
	matchedName := ""
	for _, cf := range existing {
		if strings.EqualFold(cf.Name, expectedName) {
			matchedName = cf.Name
			break
		}
	}
	if matchedName == "" {
		writeError(w, 404, "CF "+expectedName+" is not on this Arr instance")
		return
	}

	// Append to PushedCFs (de-dup by Name with the same logic used by
	// the regular Add path).
	record := core.PushedCFRecord{
		TrashID:    body.TrashID,
		CustomCFID: body.CustomCFID,
		Name:       matchedName,
		AddedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.Core.Config.Update(func(cfg *core.Config) {
		for i := range cfg.Instances {
			if cfg.Instances[i].ID != inst.ID {
				continue
			}
			existingList := cfg.Instances[i].PushedCFs
			replaced := false
			for j := range existingList {
				if strings.EqualFold(existingList[j].Name, record.Name) {
					existingList[j] = record
					replaced = true
					break
				}
			}
			if !replaced {
				existingList = append(existingList, record)
			}
			cfg.Instances[i].PushedCFs = existingList
			return
		}
	}); err != nil {
		writeError(w, 500, "Failed to record managed CF: "+err.Error())
		return
	}

	writeJSON(w, map[string]any{
		"managed": true,
		"name":    matchedName,
	})
}

func (s *Server) handleInstanceQualitySizes(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	defs, err := client.ListQualityDefinitions()
	if err != nil {
		writeError(w, 502, "Failed to fetch quality sizes: "+err.Error())
		return
	}
	// perProfileSizes tells the UI the shared list is not what this instance
	// reads, so it can say so instead of comparing against values that mean
	// nothing there. Derived from the list itself: on those versions the three
	// size fields are simply absent.
	writeJSON(w, map[string]any{
		"definitions":     defs,
		"perProfileSizes": !arr.QualityDefinitionsCarrySizes(defs),
	})
}

func (s *Server) handleGetInstanceNaming(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	naming, err := client.GetNaming()
	if err != nil {
		writeError(w, 502, "Failed to fetch naming config: "+err.Error())
		return
	}
	writeJSON(w, naming)
}

func (s *Server) handleApplyNaming(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}

	req, ok := decodeJSON[struct {
		Preset    string `json:"preset"`              // convenience: e.g. "plex-tmdb" — resolves from TRaSH data
		SchemeKey string `json:"schemeKey,omitempty"` // recorded as the applied field's intended scheme (NOT used to resolve; that's Preset)
		Folder    string `json:"folder"`
		File      string `json:"file"`
		Season    string `json:"season,omitempty"`
		Series    string `json:"series,omitempty"`
		Daily     string `json:"daily,omitempty"`
		Anime     string `json:"anime,omitempty"`
		Special   string `json:"special,omitempty"`
	}](w, r, 1<<20)
	if !ok {
		return
	}

	// If preset is given, resolve naming formats from TRaSH data
	if req.Preset != "" {
		ad := s.Core.Trash.GetAppData(inst.Type)
		if ad == nil {
			writeError(w, 400, "No TRaSH data available for "+inst.Type)
			return
		}
		if inst.Type == "radarr" {
			if v, ok := ad.Naming.Folder[req.Preset]; ok {
				req.Folder = v
			} else if req.Folder == "" {
				req.Folder = ad.Naming.Folder["default"]
			}
			if v, ok := ad.Naming.File[req.Preset]; ok {
				req.File = v
			}
		} else {
			// Sonarr
			if v, ok := ad.Naming.Series[req.Preset]; ok {
				req.Series = v
			} else if req.Series == "" {
				req.Series = ad.Naming.Series["default"]
			}
			if v, ok := ad.Naming.Season["default"]; ok && req.Season == "" {
				req.Season = v
			}
			if ep := ad.Naming.Episodes["standard"]; ep != nil {
				if v, ok := ep[req.Preset]; ok {
					req.File = v
				} else if req.File == "" {
					req.File = ep["default"]
				}
			}
			if ep := ad.Naming.Episodes["daily"]; ep != nil {
				if v, ok := ep[req.Preset]; ok {
					req.Daily = v
				} else if req.Daily == "" {
					req.Daily = ep["default"]
				}
			}
			if ep := ad.Naming.Episodes["anime"]; ep != nil {
				if v, ok := ep[req.Preset]; ok {
					req.Anime = v
				} else if req.Anime == "" {
					req.Anime = ep["default"]
				}
			}
		}
	}

	// Build the canonical field map from the (preset-resolved) request, then apply
	// via the shared path — which records the applied scheme + a per-field history
	// event. applyFieldsToArrNaming skips empty patterns, so unset fields are untouched
	// (same as the old per-field `if != ""` guards).
	var fields map[string]string
	if inst.Type == "radarr" {
		fields = map[string]string{"movieFile": req.File, "movieFolder": req.Folder}
	} else {
		fields = map[string]string{
			"standardEpisode": req.File,
			"seasonFolder":    req.Season,
			"seriesFolder":    req.Series,
			"dailyEpisode":    req.Daily,
			"animeEpisode":    req.Anime,
			"specialsFolder":  req.Special,
		}
	}

	// Record the chosen scheme on each field actually applied (non-empty pattern),
	// so this manual sync is drift/update-tracked like an auto-synced field.
	schemes := map[string]string{}
	if req.SchemeKey != "" {
		for field, pattern := range fields {
			if pattern != "" {
				schemes[field] = req.SchemeKey
			}
		}
	}

	result, _, err := s.applyNamingFields(inst, fields, schemes, "manual")
	if err != nil {
		writeError(w, 502, "Failed to apply naming: "+err.Error())
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleSyncQualitySizes(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, ok := s.Core.Config.GetInstance(id)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	req, ok2 := decodeJSON[struct {
		Definitions []arr.ArrQualityDefinition `json:"definitions"`
		Type        string                     `json:"type"` // convenience: "movie", "anime", etc — builds definitions from TRaSH data
	}](w, r, 1<<20)
	if !ok2 {
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)

	// Where do this instance's sizes live? Asked before any comparison: on the
	// versions that keep them per profile the shared list has no sizes to
	// compare against, so "all values match" would be a meaningless answer.
	perProfile, err := client.KeepsQualitySizesPerProfile()
	if err != nil {
		writeError(w, 502, "Failed to read quality sizes: "+err.Error())
		return
	}
	if perProfile {
		writeJSON(w, map[string]any{
			"status":         "skipped",
			"count":          0,
			"perProfileOnly": true,
			"message":        "This version of Sonarr stores quality sizes on each quality profile instead of in one shared list, so nothing was written here. Set them per profile instead: open the profile under Profiles and use its Quality size tab.",
		})
		return
	}

	// If type is provided, build definitions by comparing TRaSH data with instance
	if req.Type != "" && len(req.Definitions) == 0 {
		defs, err := s.buildQualitySizeDefs(inst, req.Type)
		if err != nil {
			writeError(w, 502, err.Error())
			return
		}
		if len(defs) == 0 {
			writeJSON(w, map[string]any{"status": "synced", "count": 0, "message": "all values match"})
			return
		}
		req.Definitions = defs
	}

	if len(req.Definitions) == 0 {
		writeError(w, 400, "No definitions to sync — provide 'definitions' array or 'type' string")
		return
	}

	// The UI sends the numeric TRaSH targets (preferred 1999 / max 2000 for
	// Radarr). Collapse anything at or above the limit to null, which is what
	// the Radarr/Sonarr UI stores for "Unlimited", so Clonarr writes the same
	// value the Arr UI would.
	lim := arr.QualitySizeLimitsFor(inst.Type)
	for i := range req.Definitions {
		req.Definitions[i].PreferredSize = arr.NormalizeSize(req.Definitions[i].PreferredSize, lim.Preferred)
		req.Definitions[i].MaxSize = arr.NormalizeSize(req.Definitions[i].MaxSize, lim.Max)
	}

	if err := client.UpdateQualityDefinitions(req.Definitions); err != nil {
		writeError(w, 502, "Sync failed: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"status": "synced", "count": len(req.Definitions)})
}

// buildQualitySizeDefs compares TRaSH quality sizes with instance and returns
// definitions that need updating (same logic as autoSyncQualitySizes).
func (s *Server) buildQualitySizeDefs(inst core.Instance, qsType string) ([]arr.ArrQualityDefinition, error) {
	ad := s.Core.Trash.GetAppData(inst.Type)
	if ad == nil {
		return nil, fmt.Errorf("no TRaSH data for %s", inst.Type)
	}
	var trashQS *core.TrashQualitySize
	for _, qs := range ad.QualitySizes {
		if qs.Type == qsType {
			trashQS = qs
			break
		}
	}
	if trashQS == nil {
		return nil, fmt.Errorf("no TRaSH quality sizes for type %q", qsType)
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	defs, err := client.ListQualityDefinitions()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch definitions: %w", err)
	}

	defByName := make(map[string]*arr.ArrQualityDefinition)
	for i := range defs {
		defByName[defs[i].Quality.Name] = &defs[i]
		defByName[defs[i].Title] = &defs[i]
	}

	cfg := s.Core.Config.Get()
	overrides := cfg.QualitySizeOverrides[inst.ID]
	lim := arr.QualitySizeLimitsFor(inst.Type)

	var updated []arr.ArrQualityDefinition
	for _, qs := range trashQS.Qualities {
		if overrides != nil {
			if _, isCustom := overrides[qs.Quality]; isCustom {
				continue
			}
		}
		def := defByName[qs.Quality]
		if def == nil {
			continue
		}
		// nil max/preferred means the instance slider sits at "Unlimited",
		// which equals the limit. Comparing it as 0 would report every
		// Unlimited quality as drifted from TRaSH forever.
		if math.Abs(arr.FloatVal(def.MinSize)-qs.Min) >= 0.05 ||
			math.Abs(arr.SizeOrLimit(def.PreferredSize, lim.Preferred)-qs.Preferred) >= 0.05 ||
			math.Abs(arr.SizeOrLimit(def.MaxSize, lim.Max)-qs.Max) >= 0.05 {
			updated = append(updated, arr.ArrQualityDefinition{
				ID:            def.ID,
				Quality:       def.Quality,
				Title:         def.Title,
				MinSize:       arr.FloatPtr(qs.Min),
				PreferredSize: arr.SizePtr(qs.Preferred, lim.Preferred),
				MaxSize:       arr.SizePtr(qs.Max, lim.Max),
			})
		}
	}
	return updated, nil
}

func (s *Server) handleGetQSOverrides(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg := s.Core.Config.Get()
	overrides := map[string]core.QSOverride{}
	if cfg.QualitySizeOverrides != nil {
		if inst, ok := cfg.QualitySizeOverrides[id]; ok {
			overrides = inst
		}
	}
	writeJSON(w, overrides)
}

func (s *Server) handleSaveQSOverrides(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, ok := s.Core.Config.GetInstance(id)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	var overrides map[string]core.QSOverride
	if err := json.NewDecoder(r.Body).Decode(&overrides); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}

	err := s.Core.Config.Update(func(cfg *core.Config) {
		if cfg.QualitySizeOverrides == nil {
			cfg.QualitySizeOverrides = make(map[string]map[string]core.QSOverride)
		}
		if len(overrides) == 0 {
			delete(cfg.QualitySizeOverrides, id)
		} else {
			cfg.QualitySizeOverrides[id] = overrides
		}
	})
	if err != nil {
		writeError(w, 500, "Failed to save overrides")
		return
	}
	writeJSON(w, map[string]string{"status": "saved"})
}

func (s *Server) handleGetQSAutoSync(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg := s.Core.Config.Get()
	as := core.QSAutoSync{}
	if cfg.QualitySizeAutoSync != nil {
		if v, ok := cfg.QualitySizeAutoSync[id]; ok {
			as = v
		}
	}
	writeJSON(w, as)
}

func (s *Server) handleSaveQSAutoSync(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, ok := s.Core.Config.GetInstance(id)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var as core.QSAutoSync
	if err := json.NewDecoder(r.Body).Decode(&as); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}

	// Turning it on where it can never do anything leaves the user with a
	// switch that looks active and a skip line on every pull. Turning it off
	// is always allowed.
	if as.Enabled {
		client := core.NewArrClientFor(inst, s.Core.HTTPClient)
		perProfile, err := client.KeepsQualitySizesPerProfile()
		if err != nil {
			writeError(w, 502, "Failed to read quality sizes: "+err.Error())
			return
		}
		if perProfile {
			writeJSON(w, map[string]any{
				"status":         "skipped",
				"perProfileOnly": true,
				"message":        "This version of Sonarr stores quality sizes on each quality profile instead of in one shared list, so nothing was written here. Set them per profile instead: open the profile under Profiles and use its Quality size tab.",
			})
			return
		}
	}

	err := s.Core.Config.Update(func(cfg *core.Config) {
		if cfg.QualitySizeAutoSync == nil {
			cfg.QualitySizeAutoSync = make(map[string]core.QSAutoSync)
		}
		if !as.Enabled {
			delete(cfg.QualitySizeAutoSync, id)
		} else {
			cfg.QualitySizeAutoSync[id] = as
		}
	})
	if err != nil {
		writeError(w, 500, "Failed to save auto-sync settings")
		return
	}
	writeJSON(w, map[string]string{"status": "saved"})
}

// autoSyncQualitySizes runs after a TRaSH pull. For each instance with auto-sync
// enabled, it syncs quality sizes in Sync mode (skipping Custom overrides).
func (s *Server) AutoSyncQualitySizes() {
	cfg := s.Core.Config.Get()
	if len(cfg.QualitySizeAutoSync) == 0 {
		return
	}

	for instID, as := range cfg.QualitySizeAutoSync {
		if !as.Enabled || as.Type == "" {
			continue
		}
		inst, ok := s.Core.Config.GetInstance(instID)
		if !ok {
			continue
		}
		// Get TRaSH quality sizes for this type
		ad := s.Core.Trash.GetAppData(inst.Type)
		if ad == nil {
			continue
		}
		var trashQS *core.TrashQualitySize
		for _, qs := range ad.QualitySizes {
			if qs.Type == as.Type {
				trashQS = qs
				break
			}
		}
		if trashQS == nil {
			continue
		}

		// Get current instance quality definitions
		client := core.NewArrClientFor(inst, s.Core.HTTPClient)
		defs, err := client.ListQualityDefinitions()
		if err != nil {
			log.Printf("Auto-sync QS [%s]: failed to fetch definitions: %v", inst.Name, err)
			s.Core.DebugLog.Logf(core.LogAutoSync, "QS [%s]: failed to fetch definitions: %v", inst.Name, err)
			continue
		}

		// Build lookup
		// This version keeps sizes on the quality profiles, so the shared list
		// it would write to is not read. Skip rather than log a success that
		// did not happen. Free check: the list is already in hand.
		if !arr.QualityDefinitionsCarrySizes(defs) {
			s.Core.DebugLog.Logf(core.LogAutoSync, "QS [%s]: skipped, this version keeps quality sizes on the quality profiles", inst.Name)
			continue
		}

		defByName := make(map[string]*arr.ArrQualityDefinition)
		for i := range defs {
			defByName[defs[i].Quality.Name] = &defs[i]
			defByName[defs[i].Title] = &defs[i]
		}

		// Get overrides (Custom qualities to skip)
		overrides := cfg.QualitySizeOverrides[instID]
		lim := arr.QualitySizeLimitsFor(inst.Type)

		var updated []arr.ArrQualityDefinition
		for _, qs := range trashQS.Qualities {
			// Skip Custom-mode qualities
			if overrides != nil {
				if _, isCustom := overrides[qs.Quality]; isCustom {
					continue
				}
			}

			def := defByName[qs.Quality]
			if def == nil {
				continue
			}

			// See buildQualitySizeDefs: nil == "Unlimited" == limit, not 0.
			if math.Abs(arr.FloatVal(def.MinSize)-qs.Min) >= 0.05 ||
				math.Abs(arr.SizeOrLimit(def.PreferredSize, lim.Preferred)-qs.Preferred) >= 0.05 ||
				math.Abs(arr.SizeOrLimit(def.MaxSize, lim.Max)-qs.Max) >= 0.05 {
				updated = append(updated, arr.ArrQualityDefinition{
					ID:            def.ID,
					Quality:       def.Quality,
					Title:         def.Title,
					MinSize:       arr.FloatPtr(qs.Min),
					PreferredSize: arr.SizePtr(qs.Preferred, lim.Preferred),
					MaxSize:       arr.SizePtr(qs.Max, lim.Max),
				})
			}
		}

		if len(updated) == 0 {
			log.Printf("Auto-sync QS [%s/%s]: all values match", inst.Name, as.Type)
			continue
		}

		if err := client.UpdateQualityDefinitions(updated); err != nil {
			log.Printf("Auto-sync QS [%s/%s]: sync failed: %v", inst.Name, as.Type, err)
			s.Core.DebugLog.Logf(core.LogError, "QS [%s/%s]: sync failed: %v", inst.Name, as.Type, err)
		} else {
			log.Printf("Auto-sync QS [%s/%s]: synced %d qualities", inst.Name, as.Type, len(updated))
			s.Core.DebugLog.Logf(core.LogAutoSync, "QS [%s/%s]: synced %d qualities", inst.Name, as.Type, len(updated))
		}
	}
}

// --- Arr Comparison Types ---

// ArrCFState describes the state of a single CF in an Arr instance.
type ArrCFState struct {
	Exists       bool   `json:"exists"`
	ArrID        int    `json:"arrId,omitempty"`
	ArrName      string `json:"arrName,omitempty"`
	TrashName    string `json:"trashName"`
	Description  string `json:"description,omitempty"`
	CurrentScore int    `json:"currentScore"`
	DesiredScore int    `json:"desiredScore"`
	ScoreMatch   bool   `json:"scoreMatch"`
}

// ProfileComparison compares a specific Arr profile against a TRaSH profile.
type ProfileComparison struct {
	ArrProfileID     int                        `json:"arrProfileId"`
	ArrProfileName   string                     `json:"arrProfileName"`
	TrashProfileID   string                     `json:"trashProfileId"`
	TrashProfileName string                     `json:"trashProfileName"`
	CFStates         map[string]ArrCFState      `json:"cfStates"` // keyed by trash_id
	ExtraCFs         []arr.ArrProfileFormatItem `json:"extraCFs"` // CFs in Arr profile not in TRaSH profile
	// NEW: TRaSH group-based comparison
	FormatItems []CompareFormatItem `json:"formatItems"`
	Groups      []CompareGroup      `json:"groups"`
	// Profile settings and quality comparison
	SettingsDiffs []SettingDiff     `json:"settingsDiffs,omitempty"`
	QualityDiffs  []QualityItemDiff `json:"qualityDiffs,omitempty"`
	// Only on the versions that keep sizes on the quality profile. Sizes are
	// part of the profile there, so "does this profile match the guide" cannot
	// be answered without them.
	QualitySizeDiffs []core.QualitySizeDiffRow `json:"qualitySizeDiffs,omitempty"`
	// Which set the Guide column came from, and whether this rule applies it.
	// Named rather than implied: the numbers are meaningless without knowing
	// whether they are the rule's own choice or the guide's default.
	QualitySizeSource string                   `json:"qualitySizeSource,omitempty"`
	QualityStructure  *CompareQualityStructure `json:"qualityStructure,omitempty"`
	// LEGACY (keep for now)
	OptionalCategories []CompareCategory `json:"optionalCategories"` // optional CF groups categorized
	Summary            ComparisonSummary `json:"summary"`
	Error              string            `json:"error,omitempty"`
}

// ComparisonSummary holds counts for the comparison.
type ComparisonSummary struct {
	Missing       int `json:"missing"`       // CFs in TRaSH but not in Arr instance
	WrongScore    int `json:"wrongScore"`    // CFs exist but score differs
	Matching      int `json:"matching"`      // CFs exist with correct score
	Extra         int `json:"extra"`         // CFs in Arr profile not in TRaSH profile
	SettingsDiffs int `json:"settingsDiffs"` // profile settings that differ
	QualityDiffs  int `json:"qualityDiffs"`  // quality items that differ
	// QualitySizeDiffs counts qualities whose min, preferred or max differs
	// from what would be written.
	QualitySizeDiffs int `json:"qualitySizeDiffs"`
}

type CompareQualityStructureMember struct {
	Name  string `json:"name"`
	Match bool   `json:"match"`
}

type CompareQualityStructureRow struct {
	Current        string                          `json:"current"`
	Guide          string                          `json:"guide"`
	Match          bool                            `json:"match"`
	CurrentMembers []CompareQualityStructureMember `json:"currentMembers"`
	GuideMembers   []CompareQualityStructureMember `json:"guideMembers"`
}

type CompareQualityStructure struct {
	HasDrift      bool                         `json:"hasDrift"`
	CurrentCutoff string                       `json:"currentCutoff"`
	GuideCutoff   string                       `json:"guideCutoff"`
	Rows          []CompareQualityStructureRow `json:"rows"`
	DisabledRows  []CompareQualityStructureRow `json:"disabledRows"`
}

// SettingDiff describes a profile setting that differs between Arr and TRaSH.
type SettingDiff struct {
	Name    string `json:"name"`
	Current string `json:"current"`
	Desired string `json:"desired"`
	Match   bool   `json:"match"`
}

// QualityItemDiff describes a quality item that differs between Arr and TRaSH.
type QualityItemDiff struct {
	Name           string `json:"name"`
	CurrentAllowed bool   `json:"currentAllowed"`
	DesiredAllowed bool   `json:"desiredAllowed"`
	CurrentGroup   string `json:"currentGroup,omitempty"`
	DesiredGroup   string `json:"desiredGroup,omitempty"`
	AllowedMatch   bool   `json:"allowedMatch"`
	GroupMatch     bool   `json:"groupMatch"`
	Match          bool   `json:"match"`
}

// CompareFormatItem is a formatItem CF with comparison status.
// ScoreOverride is set when the sync rule has a per-CF score override; UI colors the Current
// cell differently and shows a tooltip so users know the diff is intentional.
type CompareFormatItem struct {
	TrashID       string `json:"trashId"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"` // TRaSH description for hover tooltip
	Exists        bool   `json:"exists"`
	ArrID         int    `json:"arrId,omitempty"`
	CurrentScore  int    `json:"currentScore"`
	DesiredScore  int    `json:"desiredScore"`
	ScoreMatch    bool   `json:"scoreMatch"`
	ScoreOverride *int   `json:"scoreOverride,omitempty"` // nil if no override from sync rule
}

// CompareGroup is a TRaSH CF group with comparison status per CF.
type CompareGroup struct {
	Name             string      `json:"name"`
	ShortName        string      `json:"shortName"`
	Category         string      `json:"category"`
	TrashDescription string      `json:"trashDescription"`
	DefaultEnabled   bool        `json:"defaultEnabled"`
	Exclusive        bool        `json:"exclusive"`
	CFs              []CompareCF `json:"cfs"`
	// Summary counts
	Total      int `json:"total"`
	Present    int `json:"present"`
	Matching   int `json:"matching"`
	WrongScore int `json:"wrongScore"`
	Missing    int `json:"missing"`
}

// CompareCF is a single CF within a group with comparison status.
type CompareCF struct {
	TrashID       string `json:"trashId"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Required      bool   `json:"required"`
	Default       bool   `json:"default"`
	Exists        bool   `json:"exists"`
	InUse         bool   `json:"inUse"` // non-zero score in Arr (user actively chose this)
	ArrID         int    `json:"arrId,omitempty"`
	CurrentScore  int    `json:"currentScore"`
	DesiredScore  int    `json:"desiredScore"`
	ScoreMatch    bool   `json:"scoreMatch"`
	ScoreOverride *int   `json:"scoreOverride,omitempty"` // nil if no override from sync rule
}

// CompareCategory groups optional CF groups under a category (Streaming Services, Optional, etc.)
type CompareCategory struct {
	Category string               `json:"category"`
	Groups   []OptionalGroupState `json:"groups"`
}

// OptionalGroupState describes the state of an optional CF group in the Arr instance.
type OptionalGroupState struct {
	Name        string            `json:"name"`
	ShortName   string            `json:"shortName"`
	Description string            `json:"description,omitempty"`
	Exclusive   bool              `json:"exclusive,omitempty"` // pick one (Golden Rule)
	CFs         []OptionalCFState `json:"cfs"`
	Present     int               `json:"present"`    // how many CFs exist in Arr
	Total       int               `json:"total"`      // total CFs in group
	WrongScore  int               `json:"wrongScore"` // present but wrong score
}

// OptionalCFState describes one CF within an optional/required group.
type OptionalCFState struct {
	TrashID      string `json:"trashId"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	Exists       bool   `json:"exists"`
	ArrID        int    `json:"arrId,omitempty"`
	Default      bool   `json:"default"` // TRaSH recommended
	CurrentScore int    `json:"currentScore"`
	DesiredScore int    `json:"desiredScore"`
	ScoreMatch   bool   `json:"scoreMatch"`
}

// buildProfileComparison compares a specific Arr profile against a TRaSH profile.
// Uses TRaSH CF groups consistently: ungrouped formatItems in FormatItems, grouped CFs in Groups.
// scoreOverrides (trash_id → score) carry the user's desired-score-per-CF from a prior Clonarr
// sync. When a CF has an override, the Compare uses that value as the desired score instead of
// TRaSH's default — so CFs deliberately set to 0 (or any custom score) don't show as "wrong".
// compareSizeIntent carries what the Guide column should say about sizes.
// Resolved by the caller, which is the only place that can see the rules.
type compareSizeIntent struct {
	Want  map[string]core.QualitySizeTriple
	Label string
}

func buildProfileComparison(inst core.Instance, ad *core.AppData, trashProfileID string, arrProfileID int, syncedCFs []string, scoreOverrides map[string]int, httpClient *http.Client, sizes compareSizeIntent) *ProfileComparison {
	comp := &ProfileComparison{
		ArrProfileID:   arrProfileID,
		TrashProfileID: trashProfileID,
		CFStates:       make(map[string]ArrCFState),
		FormatItems:    []CompareFormatItem{},
		Groups:         []CompareGroup{},
	}

	// Find TRaSH profile
	var trashProfile *core.TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == trashProfileID {
			trashProfile = p
			break
		}
	}
	if trashProfile == nil {
		comp.Error = "TRaSH profile not found"
		return comp
	}
	comp.TrashProfileName = trashProfile.Name

	client := core.NewArrClientFor(inst, httpClient)

	// Fetch existing CFs from instance
	arrCFs, err := client.ListCustomFormats()
	if err != nil {
		comp.Error = "Failed to fetch CFs: " + err.Error()
		return comp
	}

	// Build name → arr.ArrCF map. Case-sensitive — same matching policy
	// as the sync engine, so Compare reflects exactly what sync would do.
	arrByName := make(map[string]*arr.ArrCF)
	for i := range arrCFs {
		arrByName[arrCFs[i].Name] = &arrCFs[i]
	}

	// Fetch the specific Arr profile to get scores
	arrProfiles, err := client.ListProfiles()
	if err != nil {
		comp.Error = "Failed to fetch profiles: " + err.Error()
		return comp
	}

	var arrProfile *arr.ArrQualityProfile
	for i := range arrProfiles {
		if arrProfiles[i].ID == arrProfileID {
			arrProfile = &arrProfiles[i]
			break
		}
	}
	if arrProfile == nil {
		comp.Error = "Arr profile not found"
		return comp
	}
	comp.ArrProfileName = arrProfile.Name

	// Build score map from this specific profile
	arrScores := make(map[int]int)
	for _, fi := range arrProfile.FormatItems {
		arrScores[fi.Format] = fi.Score
	}

	// Build set of CFs that were synced via Clonarr (from sync history)
	// This tells us which score-0 CFs were deliberately synced vs just existing in Arr
	syncedCFSet := make(map[string]bool)
	for _, tid := range syncedCFs {
		syncedCFSet[tid] = true
	}

	// Get TRaSH group data via core.ProfileDetailData
	detailData := core.ProfileDetailData(ad, trashProfileID)

	// Track all Arr CF IDs matched by TRaSH CFs (for extra CF detection)
	trackedArrIDs := make(map[int]bool)

	// Compare formatItems (ungrouped CFs not in any TRaSH group)
	if detailData != nil {
		for _, fi := range detailData.FormatItemNames {
			desiredScore := fi.Score
			var description string
			if tcf, ok := ad.CustomFormats[fi.TrashID]; ok {
				description = tcf.Description
			}
			cfi := CompareFormatItem{
				TrashID:      fi.TrashID,
				Name:         fi.Name,
				Description:  description,
				DesiredScore: desiredScore,
			}
			if arrCF, ok := arrByName[fi.Name]; ok {
				cfi.Exists = true
				cfi.ArrID = arrCF.ID
				cfi.CurrentScore = arrScores[arrCF.ID]
				cfi.ScoreMatch = cfi.CurrentScore == cfi.DesiredScore
				if ov, hasOv := scoreOverrides[fi.TrashID]; hasOv {
					ovCopy := ov
					cfi.ScoreOverride = &ovCopy
				}
				trackedArrIDs[arrCF.ID] = true
				if cfi.ScoreMatch {
					comp.Summary.Matching++
				} else {
					comp.Summary.WrongScore++
				}
			} else {
				comp.Summary.Missing++
			}
			comp.FormatItems = append(comp.FormatItems, cfi)
			// Populate cfStates for backward compat with single-CF sync
			comp.CFStates[fi.TrashID] = ArrCFState{
				Exists:       cfi.Exists,
				ArrID:        cfi.ArrID,
				TrashName:    fi.Name,
				CurrentScore: cfi.CurrentScore,
				DesiredScore: desiredScore,
				ScoreMatch:   cfi.ScoreMatch,
			}
			if cfi.Exists {
				comp.CFStates[fi.TrashID] = ArrCFState{
					Exists:       true,
					ArrID:        cfi.ArrID,
					ArrName:      fi.Name,
					TrashName:    fi.Name,
					CurrentScore: cfi.CurrentScore,
					DesiredScore: desiredScore,
					ScoreMatch:   cfi.ScoreMatch,
				}
			}
		}

		// Compare groups — simple verification model:
		// 1. Required CFs in default groups: must exist with correct score
		// 2. Optional/non-default CFs: only verify if user has them (non-zero score in Arr)
		// 3. Exclusive groups: verify one is chosen with correct score, don't try to add both
		for _, group := range detailData.Groups {
			cg := CompareGroup{
				Name:             group.Name,
				ShortName:        group.ShortName,
				Category:         group.Category,
				TrashDescription: group.TrashDescription,
				DefaultEnabled:   group.DefaultEnabled,
				Exclusive:        group.Exclusive,
				Total:            len(group.CFs),
				CFs:              []CompareCF{},
			}
			for _, cf := range group.CFs {
				var desiredScore int
				if cf.HasScore {
					desiredScore = cf.Score
				}
				ccf := CompareCF{
					TrashID:      cf.TrashID,
					Name:         cf.Name,
					Description:  cf.Description,
					Required:     cf.Required,
					Default:      cf.Default,
					DesiredScore: desiredScore,
				}
				if arrCF, ok := arrByName[cf.Name]; ok {
					ccf.Exists = true
					ccf.ArrID = arrCF.ID
					ccf.CurrentScore = arrScores[arrCF.ID]
					if ov, hasOv := scoreOverrides[cf.TrashID]; hasOv {
						ovCopy := ov
						ccf.ScoreOverride = &ovCopy
					}
					trackedArrIDs[arrCF.ID] = true
					// CF is "in use" if:
					// - it has non-zero score (user actively scored it), OR
					// - it's expected by TRaSH defaults — required OR default-on
					//   in a default-enabled group. A fresh sync via Profiles →
					//   Save & Sync would activate both required AND default-on
					//   members of default-enabled groups (the Unwanted Formats
					//   group is the canonical example: most members have
					//   required=false but default=true, so a clean install
					//   blocks them at -10000). Compare must show those as
					//   diffs when the user hasn't activated them yet.
					// - OR it was synced via Clonarr (in sync history, even with score 0)
					expectedByTrash := group.DefaultEnabled && (cf.Required || cf.Default)
					ccf.InUse = ccf.CurrentScore != 0 || expectedByTrash || syncedCFSet[cf.TrashID]

					if ccf.InUse {
						// CF is actively scored by user — verify score matches TRaSH
						ccf.ScoreMatch = ccf.CurrentScore == desiredScore
						cg.Present++
						if ccf.ScoreMatch {
							cg.Matching++
						} else {
							cg.WrongScore++
						}
					} else {
						// CF exists with score 0 — user hasn't actively chosen it
						ccf.ScoreMatch = true // not an error
					}
				} else {
					// CF doesn't exist in Arr at all
					if group.DefaultEnabled && (cf.Required || cf.Default) && !group.Exclusive {
						// CF is expected by TRaSH defaults (required OR
						// default-on in a default-enabled group) but missing
						// from the Arr catalogue. A fresh sync would create
						// it. Exclusive groups counted separately — only need
						// ONE pick, not all members.
						cg.Missing++
					}
					// Truly optional CFs (default-off in a default-on group, or
					// any CF in a default-off group) not in Arr = fine, user
					// didn't want them.
				}
				cg.CFs = append(cg.CFs, ccf)
				// Populate cfStates for syncSingleCF backward compat
				comp.CFStates[cf.TrashID] = ArrCFState{
					Exists:       ccf.Exists,
					ArrID:        ccf.ArrID,
					TrashName:    cf.Name,
					Description:  cf.Description,
					CurrentScore: ccf.CurrentScore,
					DesiredScore: desiredScore,
					ScoreMatch:   ccf.ScoreMatch,
				}
			}
			// Exclusive groups: if required AND default-enabled AND no CF is in use,
			// count as 1 missing (need to pick one, not all)
			if cg.Exclusive && cg.DefaultEnabled && cg.Present == 0 {
				hasRequired := false
				for _, c := range cg.CFs {
					if c.Required {
						hasRequired = true
						break
					}
				}
				if hasRequired {
					cg.Missing = 1
				}
			}
			comp.Groups = append(comp.Groups, cg)
			// Global summary: always count present/matching/wrong from groups
			// Missing only from default+required
			comp.Summary.Matching += cg.Matching
			comp.Summary.WrongScore += cg.WrongScore
			comp.Summary.Missing += cg.Missing
		}
	}

	// LEGACY: keep OptionalCategories populated for old frontend code
	optionalArrIDs := make(map[int]bool)
	requiredGroups, optionalGroups := core.ProfileCFGroups(ad, trashProfileID)
	catMap := make(map[string][]OptionalGroupState)
	// Track the min `group` value across cf-groups within each category for
	// the parent sort below, plus a flag for any custom group present.
	catMinGroup := make(map[string]*int)
	catIsCustom := make(map[string]bool)
	for _, groups := range [][]core.ProfileCFGroup{requiredGroups, optionalGroups} {
		for _, pg := range groups {
			category, shortName := core.ParseCategoryPrefix(pg.Name)
			if category == "Custom" {
				catIsCustom[category] = true
			}
			if pg.Group != nil {
				if cur, ok := catMinGroup[category]; !ok || *pg.Group < *cur {
					g := *pg.Group
					catMinGroup[category] = &g
				}
			}
			descLower := strings.ToLower(pg.TrashDescription)
			exclusive := strings.Contains(descLower, "only score or enable one") ||
				strings.Contains(descLower, "only enable one")
			gs := OptionalGroupState{
				Name:        pg.Name,
				ShortName:   shortName,
				Description: pg.TrashDescription,
				Exclusive:   exclusive,
				Total:       len(pg.CFs),
			}
			for _, cfEntry := range pg.CFs {
				var desiredScore int
				if cfEntry.HasScore {
					desiredScore = cfEntry.Score
				}
				var cfDesc string
				if tcf, ok := ad.CustomFormats[cfEntry.TrashID]; ok {
					cfDesc = tcf.Description
				}
				ocs := OptionalCFState{
					TrashID:      cfEntry.TrashID,
					Name:         cfEntry.Name,
					Description:  cfDesc,
					Default:      cfEntry.Default,
					DesiredScore: desiredScore,
				}
				if arrCF, ok := arrByName[cfEntry.Name]; ok {
					ocs.Exists = true
					ocs.ArrID = arrCF.ID
					ocs.CurrentScore = arrScores[arrCF.ID]
					ocs.ScoreMatch = ocs.CurrentScore == desiredScore
					gs.Present++
					if !ocs.ScoreMatch {
						gs.WrongScore++
					}
					optionalArrIDs[arrCF.ID] = true
				}
				gs.CFs = append(gs.CFs, ocs)
			}
			catMap[category] = append(catMap[category], gs)
		}
	}
	var catNames []string
	for cat := range catMap {
		catNames = append(catNames, cat)
	}
	sort.Slice(catNames, func(i, j int) bool {
		ai, bi := catNames[i], catNames[j]
		return core.CompareCFGroups(ai, catMinGroup[ai], catIsCustom[ai],
			bi, catMinGroup[bi], catIsCustom[bi]) < 0
	})
	for _, cat := range catNames {
		comp.OptionalCategories = append(comp.OptionalCategories, CompareCategory{
			Category: cat,
			Groups:   catMap[cat],
		})
	}

	// Build set of Arr CF IDs known to Clonarr via prior sync (as intentional extras or score
	// overrides). Sync history stores trashIDs that Clonarr pushed — including any Extra CFs
	// added via the profile-detail "Add Extra CFs" override. Without this, a score=0 extra
	// would be hidden from the Compare (since score=0 usually means "unused in Arr profile").
	// By matching these trashIDs back to Arr CF IDs, we recognize them as deliberate extras
	// and show them in the diff — user can see exactly what's non-standard on the profile.
	currentTrashIDs := make(map[string]bool)
	if detailData != nil {
		for _, fi := range detailData.FormatItemNames {
			currentTrashIDs[fi.TrashID] = true
		}
		for _, group := range detailData.Groups {
			for _, cf := range group.CFs {
				currentTrashIDs[cf.TrashID] = true
			}
		}
	}
	knownExtraArrIDs := make(map[int]bool)
	collectExtraID := func(tid string) {
		if currentTrashIDs[tid] {
			return
		}
		tcf, ok := ad.CustomFormats[tid]
		if !ok {
			return
		}
		if arrCF, ok := arrByName[tcf.Name]; ok {
			knownExtraArrIDs[arrCF.ID] = true
		}
	}
	for tid := range syncedCFSet {
		collectExtraID(tid)
	}
	for tid := range scoreOverrides {
		collectExtraID(tid)
	}

	// Extra CFs: in Arr profile, not tracked by any TRaSH CF. Non-zero score → always included.
	// Zero score → only included if Clonarr's sync history knows about it (intentional extra).
	for _, fi := range arrProfile.FormatItems {
		if fi.Score == 0 && !knownExtraArrIDs[fi.Format] {
			continue
		}
		if trackedArrIDs[fi.Format] {
			continue
		}
		if optionalArrIDs[fi.Format] {
			continue // accounted for by legacy optional group
		}
		comp.ExtraCFs = append(comp.ExtraCFs, fi)
		comp.Summary.Extra++
	}

	// Compare profile settings
	addSetting := func(name, current, desired string) {
		match := current == desired
		comp.SettingsDiffs = append(comp.SettingsDiffs, SettingDiff{
			Name: name, Current: current, Desired: desired, Match: match,
		})
		if !match {
			comp.Summary.SettingsDiffs++
		}
	}
	addSetting("Upgrade Allowed", fmt.Sprintf("%v", arrProfile.UpgradeAllowed), fmt.Sprintf("%v", trashProfile.UpgradeAllowed))
	addSetting("Min Format Score", fmt.Sprintf("%d", arrProfile.MinFormatScore), fmt.Sprintf("%d", trashProfile.MinFormatScore))
	addSetting("Cutoff Format Score", fmt.Sprintf("%d", arrProfile.CutoffFormatScore), fmt.Sprintf("%d", trashProfile.CutoffFormatScore))
	addSetting("Min Upgrade Format Score", fmt.Sprintf("%d", arrProfile.MinUpgradeFormatScore), fmt.Sprintf("%d", trashProfile.MinUpgradeFormatScore))
	// Language (Radarr only — Sonarr profiles don't have a language field)
	if inst.Type == "radarr" {
		arrLang := "Unknown"
		if arrProfile.Language != nil {
			arrLang = arrProfile.Language.Name
		}
		addSetting("Language", arrLang, trashProfile.Language)
	}
	// Cutoff: TRaSH stores as quality name, Arr stores as ID — resolve for display
	arrCutoffName := "Unknown"
	for _, item := range arrProfile.Items {
		id := 0
		name := item.Name
		if item.Quality != nil {
			id = item.Quality.ID
			if name == "" {
				name = item.Quality.Name
			}
		} else {
			id = item.ID
		}
		if id == arrProfile.Cutoff {
			arrCutoffName = name
			break
		}
	}
	addSetting("Cutoff", arrCutoffName, trashProfile.Cutoff)

	// Compare quality items: TRaSH items vs Arr items
	// Build Arr quality state: name → allowed, name → group
	arrQuality := make(map[string]bool)
	arrGroup := make(map[string]string)
	var collectArrQualities func(items []arr.ArrQualityItem, groupName string)
	collectArrQualities = func(items []arr.ArrQualityItem, groupName string) {
		for _, item := range items {
			if len(item.Items) > 0 {
				collectArrQualities(item.Items, item.Name)
				name := item.Name
				if name != "" {
					arrQuality[strings.ToLower(name)] = item.Allowed
					arrGroup[strings.ToLower(name)] = ""
				}
				continue
			}
			name := item.Name
			if name == "" && item.Quality != nil {
				name = item.Quality.Name
			}
			if name != "" {
				arrQuality[strings.ToLower(name)] = item.Allowed
				arrGroup[strings.ToLower(name)] = groupName
			}
		}
	}
	collectArrQualities(arrProfile.Items, "")

	// Similar for TRaSH Profile to get desired groups
	trashGroup := make(map[string]string)
	for _, item := range trashProfile.Items {
		if len(item.Items) > 0 {
			for _, childStr := range item.Items {
				if childStr != "" {
					trashGroup[strings.ToLower(childStr)] = item.Name
				}
			}
		}
	}

	var allTrashItems []core.QualityItem
	for _, it := range trashProfile.Items {
		allTrashItems = append(allTrashItems, it)
		// For nested string items, they inherit the group's allowed state implicitly in TRaSH
		for _, childStr := range it.Items {
			if childStr != "" {
				allTrashItems = append(allTrashItems, core.QualityItem{
					Name:    childStr,
					Allowed: it.Allowed,
				})
			}
		}
	}

	// Compare against all flattened TRaSH quality items
	for _, tItem := range allTrashItems {
		name := tItem.Name
		if name == "" {
			continue
		}
		desiredAllowed := tItem.Allowed
		currentAllowed, exists := arrQuality[strings.ToLower(name)]
		if !exists {
			// Quality item not found in Arr — skip
			continue
		}

		cGroup := arrGroup[strings.ToLower(name)]
		dGroup := trashGroup[strings.ToLower(name)]

		allowedMatch := currentAllowed == desiredAllowed
		groupMatch := cGroup == dGroup
		match := allowedMatch && groupMatch

		comp.QualityDiffs = append(comp.QualityDiffs, QualityItemDiff{
			Name:           name,
			CurrentAllowed: currentAllowed,
			DesiredAllowed: desiredAllowed,
			CurrentGroup:   cGroup,
			DesiredGroup:   dGroup,
			AllowedMatch:   allowedMatch,
			GroupMatch:     groupMatch,
			Match:          match,
		})
		if !match {
			comp.Summary.QualityDiffs++
		}
	}

	// Quality sizes, only where they live on the profile. Asked of the data
	// rather than of a version string, same as everywhere else: the versions
	// that keep sizes here put all three fields on every quality, and the
	// versions that do not have no such fields at all.
	if arr.ProfileItemsCarrySizes(arrProfile.Items) {
		comp.QualitySizeDiffs = core.DiffProfileQualitySizes(arrProfile.Items, sizes.Want)
		comp.QualitySizeSource = sizes.Label
		for _, row := range comp.QualitySizeDiffs {
			if !row.Match {
				comp.Summary.QualitySizeDiffs++
			}
		}
	}

	// Compare ordering structure by using the fingerprint method
	filtered := core.FilterArrItemsToDesired(arrProfile.Items, trashProfile.Items)
	faCur := core.FingerprintArrItems(filtered, false)
	faCurRev := core.FingerprintArrItems(filtered, true)
	ftTgt := core.FingerprintTrashItems(trashProfile.Items)

	hasDrift := faCur != ftTgt && faCurRev != ftTgt

	cItemMap := make(map[string]arr.ArrQualityItem)
	var currentKeys []string
	var disabledKeys []string
	for _, it := range filtered {
		name := it.Name
		if name == "" && it.Quality != nil {
			name = it.Quality.Name
		}
		if name != "" {
			cItemMap[name] = it
			if it.Allowed {
				currentKeys = append(currentKeys, name)
			} else {
				disabledKeys = append(disabledKeys, name)
			}
		}
	}
	// Both Sonarr and Radarr APIs return quality items worst-to-best (lowest priority first).
	// We reverse them here so the Compare tool presents them best-to-worst, visually aligning
	// them with the TRaSH guide's best-to-worst format.
	for i, j := 0, len(currentKeys)-1; i < j; i, j = i+1, j-1 {
		currentKeys[i], currentKeys[j] = currentKeys[j], currentKeys[i]
	}
	for i, j := 0, len(disabledKeys)-1; i < j; i, j = i+1, j-1 {
		disabledKeys[i], disabledKeys[j] = disabledKeys[j], disabledKeys[i]
	}

	gItemMap := make(map[string]core.QualityItem)
	var guideKeys []string
	var guideDisabledKeys []string
	for _, it := range trashProfile.Items {
		if it.Name != "" {
			gItemMap[it.Name] = it
			if it.Allowed {
				guideKeys = append(guideKeys, it.Name)
			} else {
				guideDisabledKeys = append(guideDisabledKeys, it.Name)
			}
		}
	}

	guideExpectedEnabled := make(map[string]bool)
	for _, it := range trashProfile.Items {
		if it.Allowed && it.Name != "" {
			guideExpectedEnabled[it.Name] = true
			for _, sub := range it.Items {
				guideExpectedEnabled[sub] = true
			}
		}
	}

	buildAlignment := func(cKeys, gKeys []string, isEnabledSection bool) []CompareQualityStructureRow {
		return BuildAlignment(cKeys, gKeys, isEnabledSection, guideExpectedEnabled, cItemMap, gItemMap)
	}

	rows := buildAlignment(currentKeys, guideKeys, true)
	disabledRows := buildAlignment(disabledKeys, guideDisabledKeys, false)

	comp.QualityStructure = &CompareQualityStructure{
		HasDrift:      hasDrift,
		CurrentCutoff: arrCutoffName,
		GuideCutoff:   trashProfile.Cutoff,
		Rows:          rows,
		DisabledRows:  disabledRows,
	}

	return comp
}

// handleCompareProfile handles GET /api/instances/{id}/compare?arrProfileId=X&trashProfileId=Y
func (s *Server) handleCompareProfile(w http.ResponseWriter, r *http.Request) {
	instID := r.PathValue("id")
	inst, ok := s.Core.Config.GetInstance(instID)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	arrProfileIDStr := r.URL.Query().Get("arrProfileId")
	trashProfileID := r.URL.Query().Get("trashProfileId")
	if arrProfileIDStr == "" || trashProfileID == "" {
		writeError(w, 400, "arrProfileId and trashProfileId are required")
		return
	}

	arrProfileID, err := strconv.Atoi(arrProfileIDStr)
	if err != nil {
		writeError(w, 400, "arrProfileId must be a number")
		return
	}

	ad := s.Core.Trash.GetAppData(inst.Type)
	if ad == nil {
		writeError(w, 404, "No TRaSH data available")
		return
	}

	// Get synced CFs + score overrides from sync history. SyncedCFs distinguishes deliberately
	// synced score-0 CFs from Arr defaults; ScoreOverrides lets the Compare see user-chosen
	// desired scores (e.g. intentional 0 to disable a CF) so they don't show as "wrong score".
	var lastSyncedCFs []string
	var lastScoreOverrides map[string]int
	history := s.Core.Config.GetSyncHistory(inst.ID)
	for _, sh := range history {
		if sh.ArrProfileID == arrProfileID {
			lastSyncedCFs = sh.SyncedCFs
			lastScoreOverrides = sh.ScoreOverrides
			break
		}
	}
	comp := buildProfileComparison(inst, ad, trashProfileID, arrProfileID, lastSyncedCFs, lastScoreOverrides, s.Core.HTTPClient, s.compareSizeIntentFor(inst, arrProfileID, trashProfileID))

	if comp.Error == "" {
		s.Core.DebugLog.Logf(core.LogCompare, "%q vs %q on %s | %d matching, %d wrong, %d missing, %d extra",
			comp.ArrProfileName, comp.TrashProfileName, inst.Name,
			comp.Summary.Matching, comp.Summary.WrongScore, comp.Summary.Missing, comp.Summary.Extra)
	} else {
		s.Core.DebugLog.Logf(core.LogError, "Compare failed on %s: %s", inst.Name, comp.Error)
	}

	writeJSON(w, comp)
}

// compareSizeIntentFor works out what the Compare view's Guide column should
// say about sizes, and what to call it.
//
// A rule's own source wins, because that is what the next sync will write. A
// rule set to Off still shows the app default, labelled as not applied: the
// useful question there is what turning it on would change, and hiding the
// numbers would answer nothing. With no rule at all the default is simply
// what the guide suggests, which is also what adopting this profile as a rule
// would start from.
//
// trashProfileID is the guide profile being compared against. Its own size set
// reference names what following the guide means when the rule's choice does
// not apply: with no rule, or a rule set to Off.
func (s *Server) compareSizeIntentFor(inst core.Instance, arrProfileID int, trashProfileID string) compareSizeIntent {
	ad := s.Core.Trash.GetAppData(inst.Type)
	var guideSets []*core.TrashQualitySize
	if ad != nil {
		guideSets = ad.QualitySizes
	}
	cfg := s.Core.Config.Get()

	rule := s.findRuleFor(inst.ID, arrProfileID)
	source := ""
	if rule != nil {
		source = rule.QualitySizeSource
	}
	label := ""
	applied := source != "" && source != core.QSSourceOff
	profileRef := core.ProfileQualitySizeRef(ad, core.SyncRequest{ProfileTrashID: trashProfileID})
	if applied {
		// What the next sync writes, which follows the rule's own profile.
		profileRef = s.qsRuleProfileRef(ad, rule)
	}
	if !applied {
		// Fall back to what following the guide would write: the set the
		// rule's profile names, or the app's default set.
		if set, fromProfile := core.GuideQualitySizeSet(guideSets, inst.Type, profileRef); set != nil {
			source = core.QSSourceSetPfx + set.TrashID
			if fromProfile {
				label = qsSetTitle(set.Type) + ", the set this guide profile names"
			} else {
				label = qsSetTitle(set.Type) + ", the guide's default"
			}
			if rule != nil {
				label += " (this rule is set to Off, so it is not applied)"
			} else {
				label += " (no sync rule yet)"
			}
		}
	} else {
		label = s.qsSourceLabel(inst.Type, source, profileRef)
	}
	if source == "" {
		return compareSizeIntent{}
	}

	var overrides map[string]core.QSOverride
	if applied && rule != nil {
		overrides = rule.QualitySizeOverrides
	}
	return compareSizeIntent{
		Want: core.ResolveQualitySizes(core.QualitySizeResolveInput{
			Source:     source,
			Overrides:  overrides,
			AppType:    inst.Type,
			GuideSets:  guideSets,
			UserSets:   cfg.QualitySizeSets,
			ProfileRef: profileRef,
		}),
		Label: label,
	}
}

// qsSourceLabel names a stored source string for display.
func (s *Server) qsSourceLabel(appType, source, profileRef string) string {
	if source == core.QSSourceGuide {
		var guide []*core.TrashQualitySize
		if ad := s.Core.Trash.GetAppData(appType); ad != nil {
			guide = ad.QualitySizes
		}
		return core.QualitySizeSourceLabel(source, appType, profileRef, guide, nil)
	}
	for _, set := range s.qsAvailableSets(appType) {
		if set.Value == source {
			if set.Origin == "user" {
				return set.Name
			}
			return qsSetTitle(set.Name)
		}
	}
	return "a set that no longer exists, so nothing is written"
}

// handleRemoveProfileCFs handles POST /api/instances/{id}/profile-cfs/remove
// Removes specified CF scores from an Arr quality profile (sets score to 0).
func (s *Server) handleRemoveProfileCFs(w http.ResponseWriter, r *http.Request) {
	instID := r.PathValue("id")
	inst, ok := s.Core.Config.GetInstance(instID)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	var req struct {
		ArrProfileID int   `json:"arrProfileId"`
		CFIDs        []int `json:"cfIds"` // Arr CF IDs to remove (set score to 0)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid request body")
		return
	}
	if req.ArrProfileID == 0 || len(req.CFIDs) == 0 {
		writeError(w, 400, "arrProfileId and cfIds are required")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	profiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to fetch profiles: "+err.Error())
		return
	}

	var profile *arr.ArrQualityProfile
	for i := range profiles {
		if profiles[i].ID == req.ArrProfileID {
			profile = &profiles[i]
			break
		}
	}
	if profile == nil {
		writeError(w, 404, "Profile not found")
		return
	}

	removeSet := make(map[int]bool, len(req.CFIDs))
	for _, id := range req.CFIDs {
		removeSet[id] = true
	}

	// Set score to 0 for removed CFs (Arr requires all CFs in FormatItems)
	removed := 0
	for i := range profile.FormatItems {
		if removeSet[profile.FormatItems[i].Format] {
			profile.FormatItems[i].Score = 0
			removed++
		}
	}

	if err := client.UpdateProfile(profile); err != nil {
		writeError(w, 502, "Failed to update profile: "+err.Error())
		return
	}

	writeJSON(w, map[string]any{"removed": removed})
}

// handleSyncSingleCF handles POST /api/instances/{id}/profile-cfs/sync-one
// Syncs a single CF: creates it if missing, then sets the correct score in the profile.
func (s *Server) handleSyncSingleCF(w http.ResponseWriter, r *http.Request) {
	instID := r.PathValue("id")
	inst, ok := s.Core.Config.GetInstance(instID)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	var req struct {
		ArrProfileID int    `json:"arrProfileId"`
		TrashID      string `json:"trashId"`
		Score        int    `json:"score"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid request body")
		return
	}
	if req.ArrProfileID == 0 || req.TrashID == "" {
		writeError(w, 400, "arrProfileId and trashId are required")
		return
	}

	ad := s.Core.Trash.GetAppData(inst.Type)
	if ad == nil {
		writeError(w, 404, "No TRaSH data available")
		return
	}
	trashCF := ad.CustomFormats[req.TrashID]
	if trashCF == nil {
		writeError(w, 404, "CF not found in TRaSH data")
		return
	}

	client := core.NewArrClientFor(inst, s.Core.HTTPClient)

	// Check if CF already exists in instance
	arrCFs, err := client.ListCustomFormats()
	if err != nil {
		writeError(w, 502, "Failed to fetch CFs: "+err.Error())
		return
	}
	var arrCFID int
	for _, cf := range arrCFs {
		if strings.EqualFold(cf.Name, trashCF.Name) {
			arrCFID = cf.ID
			break
		}
	}

	action := "updated"
	if arrCFID == 0 {
		// Create the CF
		newCF := core.TrashCFToArr(trashCF)
		created, err := client.CreateCustomFormat(newCF)
		if err != nil {
			writeError(w, 502, "Failed to create CF: "+err.Error())
			return
		}
		arrCFID = created.ID
		action = "created"
	} else {
		// Update existing CF specs to match TRaSH (handles name case differences and spec changes)
		updatedCF := core.TrashCFToArr(trashCF)
		if _, err := client.UpdateCustomFormat(arrCFID, updatedCF); err != nil {
			writeError(w, 502, "Failed to update CF: "+err.Error())
			return
		}
	}

	// Set score in profile
	profiles, err := client.ListProfiles()
	if err != nil {
		writeError(w, 502, "Failed to fetch profiles: "+err.Error())
		return
	}
	var profile *arr.ArrQualityProfile
	for i := range profiles {
		if profiles[i].ID == req.ArrProfileID {
			profile = &profiles[i]
			break
		}
	}
	if profile == nil {
		writeError(w, 404, "Profile not found")
		return
	}

	// Update or add score in FormatItems
	found := false
	for i := range profile.FormatItems {
		if profile.FormatItems[i].Format == arrCFID {
			profile.FormatItems[i].Score = req.Score
			found = true
			break
		}
	}
	if !found {
		profile.FormatItems = append(profile.FormatItems, arr.ArrProfileFormatItem{
			Format: arrCFID,
			Name:   trashCF.Name,
			Score:  req.Score,
		})
	}

	if err := client.UpdateProfile(profile); err != nil {
		writeError(w, 502, "Failed to update profile: "+err.Error())
		return
	}

	writeJSON(w, map[string]any{"action": action, "name": trashCF.Name, "score": req.Score})

	tidShort := req.TrashID
	if len(tidShort) > 8 {
		tidShort = tidShort[:8]
	}
	s.Core.DebugLog.Logf(core.LogSync, "Single CF sync: %q (%s) score=%d on %s | action=%s",
		trashCF.Name, tidShort, req.Score, inst.Name, action)
}

func (s *Server) handleTrashProfileDetail(w http.ResponseWriter, r *http.Request) {
	appType := r.PathValue("app")
	trashID := r.PathValue("id")

	if appType != "radarr" && appType != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}

	// Single snapshot for entire request (C1: safe after lock release)
	snap := s.Core.Trash.Snapshot()
	ad := core.SnapshotAppData(snap, appType)
	if ad == nil {
		writeError(w, 404, "TRaSH data is empty. Click Pull (Reload in Local Source mode) to refresh, then reopen this profile.")
		return
	}

	var profile *core.TrashQualityProfile
	for _, p := range ad.Profiles {
		if p.TrashID == trashID {
			profile = p
			break
		}
	}
	if profile == nil {
		writeError(w, 404, "Profile not currently in TRaSH data. Try Pull (Reload in Local Source mode). If that doesn't bring it back, the profile may have been renamed or removed upstream.")
		return
	}

	// Resolve formatItems CFs for sync engine (still needed for sync)
	resolvedCFs, scoreCtx := core.ResolveProfileCFs(ad, trashID)

	// New: TRaSH group-based detail data for sync view
	detailData := core.ProfileDetailData(ad, trashID)

	// Legacy: category-based groups (kept for backward compat until frontend fully migrated)
	cfCategories := core.ProfileCFCategories(ad, trashID)

	// Build response
	resp := map[string]any{
		"profile":          profile,
		"scoreCtx":         scoreCtx,
		"coreCFs":          resolvedCFs,
		"totalCoreCFs":     len(resolvedCFs),
		"cfCategories":     cfCategories,
		"formatItemNames":  detailData.FormatItemNames,
		"trashGroups":      detailData.Groups,
		"formatItemsOrder": profile.FormatItemsOrder,
	}

	writeJSON(w, resp)
}

func (s *Server) handleTrashQualitySizes(w http.ResponseWriter, r *http.Request) {
	appType := r.PathValue("app")
	if appType != "radarr" && appType != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}

	ad := s.Core.Trash.GetAppData(appType)
	if ad == nil {
		writeJSON(w, []any{})
		return
	}

	sizes := ad.QualitySizes
	if sizes == nil {
		sizes = []*core.TrashQualitySize{}
	}
	writeJSON(w, sizes)
}

func (s *Server) handleTrashNaming(w http.ResponseWriter, r *http.Request) {
	appType := r.PathValue("app")
	if appType != "radarr" && appType != "sonarr" {
		writeError(w, 400, "app must be 'radarr' or 'sonarr'")
		return
	}

	// Prefer the upstream side-ref naming (current TRaSH patterns, kept fresh by
	// detection/sync without a working-tree pull) so the page shows the correct
	// "update available" pattern + diff in Notify/Delayed mode where the clone
	// hasn't been pulled. No fetch here (avoids page-load latency); the side-ref
	// is refreshed by naming checks/syncs. Falls back to the loaded guide.
	cfg := s.Core.Config.Get()
	branch := cfg.TrashRepo.Branch
	if branch == "" {
		branch = "master"
	}
	if up := s.Core.Trash.ReadNamingFromRef(context.Background(), core.UpstreamWatchRef(branch), appType); up != nil {
		writeJSON(w, up)
		return
	}
	ad := s.Core.Trash.GetAppData(appType)
	if ad == nil || ad.Naming == nil {
		writeJSON(w, map[string]any{})
		return
	}
	writeJSON(w, ad.Naming)
}

func BuildAlignment(cKeys, gKeys []string, isEnabledSection bool, guideExpectedEnabled map[string]bool, cItemMap map[string]arr.ArrQualityItem, gItemMap map[string]core.QualityItem) []CompareQualityStructureRow {
	m := len(cKeys)
	n := len(gKeys)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}

	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if cKeys[i-1] == gKeys[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				if dp[i-1][j] > dp[i][j-1] {
					dp[i][j] = dp[i-1][j]
				} else {
					dp[i][j] = dp[i][j-1]
				}
			}
		}
	}

	var matches [][2]int
	i, j := m, n
	for i > 0 && j > 0 {
		if cKeys[i-1] == gKeys[j-1] {
			matches = append(matches, [2]int{i - 1, j - 1})
			i--
			j--
		} else if dp[i-1][j] > dp[i][j-1] {
			i--
		} else {
			j--
		}
	}
	for left, right := 0, len(matches)-1; left < right; left, right = left+1, right-1 {
		matches[left], matches[right] = matches[right], matches[left]
	}

	maxInt := func(a, b int) int {
		if a > b {
			return a
		}
		return b
	}

	var filteredMatches [][2]int
	for k, mt := range matches {
		prev := [2]int{-1, -1}
		if len(filteredMatches) > 0 {
			prev = filteredMatches[len(filteredMatches)-1]
		}
		next := [2]int{len(cKeys), len(gKeys)}
		if k < len(matches)-1 {
			next = matches[k+1]
		}

		isContiguousPrev := mt[0]-prev[0] == 1 && mt[1]-prev[1] == 1
		isContiguousNext := next[0]-mt[0] == 1 && next[1]-mt[1] == 1

		if isContiguousPrev || isContiguousNext {
			filteredMatches = append(filteredMatches, mt)
			continue
		}

		rowsWith := maxInt(mt[0]-prev[0]-1, mt[1]-prev[1]-1) + 1 + maxInt(next[0]-mt[0]-1, next[1]-mt[1]-1)
		rowsWithout := maxInt(next[0]-prev[0]-1, next[1]-prev[1]-1)

		if rowsWith < rowsWithout {
			filteredMatches = append(filteredMatches, mt)
		}
	}

	globalCSet := make(map[string]bool)
	globalGSet := make(map[string]bool)
	for _, k := range cKeys {
		globalCSet[k] = true
	}
	for _, k := range gKeys {
		globalGSet[k] = true
	}

	localRows := make([]CompareQualityStructureRow, 0)

	makeRow := func(c, g string, match bool) CompareQualityStructureRow {
		cMembers := make([]CompareQualityStructureMember, 0)
		gMembers := make([]CompareQualityStructureMember, 0)

		if !isEnabledSection {
			// In disabled section, neutral (match=true) unless Guide expected it to be enabled (match=false -> red)
			if c != "" && guideExpectedEnabled[c] {
				match = false
			} else if c != "" && !guideExpectedEnabled[c] {
				match = true
			}
		}

		if c != "" {
			if cIt, ok := cItemMap[c]; ok {
				gSet := make(map[string]bool)
				if gIt, ok := gItemMap[c]; ok {
					for _, sub := range gIt.Items {
						gSet[sub] = true
					}
				}
				for _, sub := range cIt.Items {
					subName := sub.Name
					if subName == "" && sub.Quality != nil {
						subName = sub.Quality.Name
					}
					if subName != "" {
						memMatch := gSet[subName]
						if !isEnabledSection {
							if guideExpectedEnabled[subName] {
								memMatch = false
							} else {
								memMatch = true
							}
						} else {
							if !guideExpectedEnabled[subName] {
								memMatch = false
							}
						}
						cMembers = append(cMembers, CompareQualityStructureMember{
							Name:  subName,
							Match: memMatch,
						})
					}
				}
				// Group members come back worst-to-best too, for both apps.
				for i, j := 0, len(cMembers)-1; i < j; i, j = i+1, j-1 {
					cMembers[i], cMembers[j] = cMembers[j], cMembers[i]
				}
			}
		}
		if g != "" {
			if gIt, ok := gItemMap[g]; ok {
				for _, sub := range gIt.Items {
					gMembers = append(gMembers, CompareQualityStructureMember{
						Name:  sub,
						Match: true,
					})
				}
			}
		}
		return CompareQualityStructureRow{
			Current: c, Guide: g, Match: match,
			CurrentMembers: cMembers, GuideMembers: gMembers,
		}
	}

	processGap := func(cGap, gGap []string) {
		var cPresent, gPresent []string
		for _, k := range cGap {
			if globalGSet[k] {
				cPresent = append(cPresent, k)
			}
		}
		for _, k := range gGap {
			if globalCSet[k] {
				gPresent = append(gPresent, k)
			}
		}

		cIdx, gIdx := 0, 0
		cPresIdx, gPresIdx := 0, 0

		for cIdx < len(cGap) || gIdx < len(gGap) {
			if gIdx < len(gGap) && !globalCSet[gGap[gIdx]] {
				localRows = append(localRows, makeRow("", gGap[gIdx], false))
				gIdx++
				continue
			}
			if cIdx < len(cGap) && !globalGSet[cGap[cIdx]] {
				localRows = append(localRows, makeRow(cGap[cIdx], "", false))
				cIdx++
				continue
			}

			if cPresIdx < len(cPresent) || gPresIdx < len(gPresent) {
				c := ""
				g := ""
				if cPresIdx < len(cPresent) {
					c = cPresent[cPresIdx]
					cPresIdx++
				}
				if gPresIdx < len(gPresent) {
					g = gPresent[gPresIdx]
					gPresIdx++
				}
				localRows = append(localRows, makeRow(c, g, c != "" && c == g))
			}

			if cIdx < len(cGap) && globalGSet[cGap[cIdx]] {
				cIdx++
			}
			if gIdx < len(gGap) && globalCSet[gGap[gIdx]] {
				gIdx++
			}
		}
	}

	lastCur, lastGuide := 0, 0
	for _, mt := range filteredMatches {
		processGap(cKeys[lastCur:mt[0]], gKeys[lastGuide:mt[1]])
		localRows = append(localRows, makeRow(cKeys[mt[0]], gKeys[mt[1]], true))
		lastCur = mt[0] + 1
		lastGuide = mt[1] + 1
	}
	processGap(cKeys[lastCur:], gKeys[lastGuide:])

	return localRows
}
