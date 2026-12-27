package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Backups of clonarr itself: clonarr.json and the stores kept as files
// beside it. Never auth.json or sessions.json, and not the run state under
// library/ (restoring old progress would repeat searches).

// ClonarrSection is clonarr's own state in a backup.
type ClonarrSection struct {
	// Config is clonarr.json.
	Config json.RawMessage `json:"config"`
	// Files are the stores kept as files, by path under /config.
	Files map[string]json.RawMessage `json:"files,omitempty"`
}

// ClonarrStores are the parts of clonarr's state a restore can choose.
var ClonarrStores = []string{"config", "custom", "profiles", "library", "sandbox"}

var clonarrStorePatterns = map[string]*regexp.Regexp{
	"custom":   regexp.MustCompile(`^custom/json/(radarr|sonarr)/(cf|cf-groups)/[^/\\:]+\.json$`),
	"profiles": regexp.MustCompile(`^profiles/[^/\\:]+\.json$`),
	// Not upgrade-schedule.json: it holds when the next run is due, and an
	// old one would start every automatic search at once.
	"library": regexp.MustCompile(`^library/(overview-cards|[A-Za-z0-9_-]{1,64}/(upgrade-settings|rename-auto))\.json$`),
	"sandbox": regexp.MustCompile(`^sandbox/(radarr|sonarr)\.json$`),
}

// clonarrStoreOf gives the store a file under /config belongs to, or ""
// for anything a clonarr backup must not hold or write.
func clonarrStoreOf(rel string) string {
	if rel != path.Clean(rel) || strings.HasPrefix(rel, "/") {
		return ""
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return ""
		}
	}
	for store, re := range clonarrStorePatterns {
		if re.MatchString(rel) {
			return store
		}
	}
	return ""
}

// clonarrSecurityKeys are settings a restore keeps as they are now: how
// clonarr is reached and who may log in. An old backup must never turn
// authentication off or move clonarr to another URL base.
var clonarrSecurityKeys = []string{"authentication", "authenticationRequired", "trustedProxies", "trustedNetworks", "sessionTtlDays", "urlBase"}

// clonarrVolatileKeys change with every sync or check and say nothing
// about the settings: an automatic backup is not taken for them alone.
var clonarrVolatileKeys = map[string]bool{"syncHistory": true, "namingApplied": true, "namingChanges": true, "driftWatch": true}

// Bookkeeping inside settings, rewritten by runs and checks.
var (
	profileSyncRunKeys   = []string{"lastRun", "nextRun", "upstreamHead", "localHead", "lastResult"}
	instanceCheckKeys    = []string{"cfDriftFingerprints", "namingDriftFingerprints", "namingUpdateFingerprints"}
	namingBindingRunKeys = []string{"lastFingerprint", "lastAppliedAt", "lastError", "pendingSince", "pendingReason"}
)

// settingsOnly gives clonarr.json without what runs, syncs and checks
// write, keyed by top-level key: what is left changes only when someone
// changes a setting.
func settingsOnly(raw json.RawMessage) map[string]json.RawMessage {
	m := configMap(raw)
	for k := range clonarrVolatileKeys {
		delete(m, k)
	}
	edit := func(key string, fn func(any) any) {
		v, ok := m[key]
		if !ok {
			return
		}
		var x any
		if json.Unmarshal(v, &x) != nil {
			return
		}
		m[key], _ = json.Marshal(fn(x))
	}
	drop := func(o any, keys []string) {
		if mm, ok := o.(map[string]any); ok {
			for _, k := range keys {
				delete(mm, k)
			}
		}
	}
	edit("profileSync", func(x any) any { drop(x, profileSyncRunKeys); return x })
	edit("instances", func(x any) any {
		if list, ok := x.([]any); ok {
			for _, i := range list {
				drop(i, instanceCheckKeys)
			}
		}
		return x
	})
	edit("namingAutoSync", func(x any) any {
		if byInst, ok := x.(map[string]any); ok {
			for _, fields := range byInst {
				if byField, ok := fields.(map[string]any); ok {
					for _, b := range byField {
						drop(b, namingBindingRunKeys)
					}
				}
			}
		}
		return x
	})
	if raw, ok := m["autoSync"]; ok {
		as := configMap(raw)
		var rules []AutoSyncRule
		if json.Unmarshal(as["rules"], &rules) == nil {
			as["rules"], _ = json.Marshal(rulesWithoutBookkeeping(rules))
		}
		m["autoSync"], _ = json.Marshal(as)
	}
	return m
}

// collectClonarrFiles reads the stores kept as files under configDir.
func collectClonarrFiles(configDir string) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for _, top := range []string{"custom", "profiles", "library", "sandbox"} {
		root := filepath.Join(configDir, top)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(configDir, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if clonarrStoreOf(rel) == "" {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if !json.Valid(data) {
				return nil // a broken file is not carried into backups
			}
			out[rel] = json.RawMessage(data)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("could not read %s: %w", top, err)
		}
	}
	return out, nil
}

func clonarrSummary(cfg Config, files map[string]json.RawMessage) BackupSummary {
	s := BackupSummary{Instances: len(cfg.Instances), SyncRules: len(cfg.AutoSync.Rules)}
	for rel := range files {
		switch {
		case strings.HasPrefix(rel, "profiles/"):
			s.Profiles++
		case strings.Contains(rel, "/cf/"):
			s.CustomFormats++
		}
	}
	return s
}

// BuildClonarrBackup reads a backup of clonarr's own state: cfg is the
// config as it is in memory now.
func BuildClonarrBackup(configDir string, cfg Config, version, kind string) (*BackupFile, error) {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	files, err := collectClonarrFiles(configDir)
	if err != nil {
		return nil, err
	}
	return &BackupFile{Kind: kind, ClonarrVersion: version,
		Target:   BackupTarget{Type: "clonarr", InstanceName: "clonarr"},
		Summary:  clonarrSummary(cfg, files),
		Sections: BackupSections{Clonarr: &ClonarrSection{Config: data, Files: files}}}, nil
}

// parseConfigCopy reads a plain copy of clonarr.json as a backup of
// clonarr holding only its config.
func parseConfigCopy(data []byte) (*BackupFile, error) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) != nil || !isJSONArray(probe["instances"]) {
		return nil, ErrBackupNotABackup
	}
	var cfg Config
	if json.Unmarshal(data, &cfg) != nil {
		return nil, ErrBackupNotABackup
	}
	b := &BackupFile{ClonarrBackup: true, SchemaVersion: 1, Kind: BackupKindAutomatic,
		Target:   BackupTarget{Type: "clonarr", InstanceName: "clonarr"},
		Summary:  clonarrSummary(cfg, nil),
		Sections: BackupSections{Clonarr: &ClonarrSection{Config: json.RawMessage(data)}}}
	b.ContentHash = BackupContentHash(b)
	return b, nil
}

// clonarrContentHash hashes clonarr's state without what changes on every
// sync or check, so an unchanged clonarr gives the same hash.
func clonarrContentHash(h hash.Hash, c *ClonarrSection) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(c.Config, &probe) == nil {
		norm, _ := json.Marshal(settingsOnly(c.Config)) // map keys are sorted
		h.Write(norm)
	} else {
		h.Write(c.Config)
	}
	h.Write([]byte{0})
	names := make([]string, 0, len(c.Files))
	for n := range c.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		var buf bytes.Buffer
		if json.Compact(&buf, c.Files[n]) == nil {
			h.Write(buf.Bytes())
		} else {
			h.Write(c.Files[n])
		}
		h.Write([]byte{0})
	}
}

// ---- Restore of clonarr ----

// ClonarrChanges lists what restoring one part changes, by name.
type ClonarrChanges struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

func (c ClonarrChanges) any() bool { return len(c.Added)+len(c.Removed)+len(c.Changed) > 0 }

// ClonarrStorePreview is one part of clonarr's state in a restore.
type ClonarrStorePreview struct {
	Store string `json:"store"`
	// InBackup: the backup holds this part. An earlier copy of
	// clonarr.json holds only the config.
	InBackup bool `json:"inBackup"`
	Changes  bool `json:"changes"`
	// Config only.
	Instances ClonarrChanges `json:"instances"`
	Rules     ClonarrChanges `json:"rules"`
	Settings  []string       `json:"settings,omitempty"`
	// OrphanedRules are rules in the backup whose Arr profile was gone
	// when it was taken; they come back still marked so.
	OrphanedRules []string `json:"orphanedRules,omitempty"`
	// The file stores.
	Items ClonarrChanges `json:"items"`
	// Skipped: library settings of instances the restored config does
	// not have; they are not written.
	Skipped int `json:"skipped,omitempty"`
}

// ClonarrPreview is what restoring a backup of clonarr would change.
type ClonarrPreview struct {
	Stores []ClonarrStorePreview `json:"stores"`
	// Kept are the settings the restore keeps as they are now.
	Kept []string `json:"kept"`
	// LibraryAlone is the library part when the config part is not
	// restored with it: its settings are then kept for the instances
	// clonarr has now.
	LibraryAlone ClonarrStorePreview `json:"libraryAlone"`
}

func configMap(raw json.RawMessage) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &m)
	return m
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}

// ruleLabel names a rule for people: its instance and profile.
func ruleLabel(r AutoSyncRule, cfg *Config) string {
	inst := r.InstanceID
	for _, i := range cfg.Instances {
		if i.ID == r.InstanceID {
			inst = i.Name
		}
	}
	name := ""
	for _, h := range cfg.SyncHistory {
		if h.InstanceID == r.InstanceID && h.ArrProfileID == r.ArrProfileID && h.ArrProfileName != "" {
			name = h.ArrProfileName
		}
	}
	if name == "" {
		name = fmt.Sprintf("profile %d", r.ArrProfileID)
	}
	return inst + ": " + name
}

// clonarrSettingLabels name the settings of clonarr.json for people.
var clonarrSettingLabels = map[string]string{
	"trashRepo":            "TRaSH Guides repository",
	"localSource":          "Local source",
	"pullInterval":         "TRaSH Guides pull schedule",
	"pullSchedule":         "TRaSH Guides pull schedule",
	"devMode":              "Advanced mode",
	"trashSchemaFields":    "TRaSH schema fields",
	"debugLogging":         "Debug logging",
	"qualitySizeOverrides": "Quality size changes",
	"qualitySizeAutoSync":  "Quality size auto-sync",
	"qualitySizeSets":      "Quality size sets",
	"namingAutoSync":       "Naming auto-sync",
	"cleanupKeep":          "Formats kept by Delete all",
	"autoSync":             "Auto-sync and notifications",
	"profileSync":          "Auto-sync schedule and sources",
	"prowlarr":             "Prowlarr",
}

// settingLabel names a clonarr.json key: from the list, or spelled out
// ("someKey" is "Some key").
func settingLabel(key string) string {
	if l, ok := clonarrSettingLabels[key]; ok {
		return l
	}
	l := namingLabel(key)
	if len(l) > 1 {
		l = l[:1] + strings.ToLower(l[1:])
	}
	return l
}

// fileLabels gives a function naming a file of a clonarr backup the way
// the UI shows it: an own format or group by its name, library settings by
// the name of their instance. raw is the file's content, used for the name;
// the instances are looked up in the configs given, the first one first.
func fileLabels(cfgs ...*Config) func(rel string, raw json.RawMessage) string {
	names := map[string]string{}
	for i := len(cfgs) - 1; i >= 0; i-- {
		if cfgs[i] == nil {
			continue
		}
		for _, inst := range cfgs[i].Instances {
			if inst.Name != "" {
				names[inst.ID] = inst.Name
			}
		}
	}
	return func(rel string, raw json.RawMessage) string {
		base := strings.TrimSuffix(path.Base(rel), ".json")
		switch {
		case strings.HasPrefix(rel, "library/overview-cards"):
			return "Overview cards"
		case strings.HasPrefix(rel, "library/"):
			inst := path.Base(path.Dir(rel))
			if n := names[inst]; n != "" {
				inst = n
			}
			what := map[string]string{"upgrade-settings": "Upgrade Search settings", "rename-auto": "Automatic rename"}[base]
			if what == "" {
				what = namingLabel(strings.ReplaceAll(base, "-", " "))
			}
			return inst + ": " + what
		case strings.HasPrefix(rel, "custom/"):
			parts := strings.Split(rel, "/")
			kind := "format"
			if parts[3] == "cf-groups" {
				kind = "format group"
			}
			var f struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &f) == nil && strings.TrimSpace(f.Name) != "" {
				base = f.Name
			}
			return map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"}[parts[2]] + " " + kind + ": " + base
		}
		return base
	}
}

// restoredInstanceIDs are the instances clonarr has after the restore.
func restoredInstanceIDs(now, then *Config, withConfig bool) map[string]bool {
	src := now
	if withConfig {
		src = then
	}
	ids := map[string]bool{}
	for _, i := range src.Instances {
		ids[i.ID] = true
	}
	return ids
}

func libraryInstanceOf(rel string) string {
	parts := strings.Split(rel, "/")
	if len(parts) == 3 {
		return parts[1]
	}
	return ""
}

// PlanClonarrRestore compares a backup of clonarr with clonarr now.
// withConfig says whether the config is to be restored too, which decides
// which instances library settings are kept for.
func PlanClonarrRestore(configDir string, now Config, b *BackupFile) (*ClonarrPreview, error) {
	c := b.Sections.Clonarr
	if b.Target.Type != "clonarr" || c == nil || len(c.Config) == 0 {
		return nil, ErrBackupNotABackup
	}
	var then Config
	if err := json.Unmarshal(c.Config, &then); err != nil {
		return nil, fmt.Errorf("could not read the backup's config: %w", err)
	}
	nowRaw, _ := json.Marshal(now)
	p := &ClonarrPreview{Kept: []string{}}
	p.Kept = []string{"Authentication and login", "Trusted proxies and networks", "URL base"}

	cp := ClonarrStorePreview{Store: "config", InBackup: true}
	nowInst := map[string]Instance{}
	for _, i := range now.Instances {
		nowInst[i.ID] = i
	}
	thenInst := map[string]bool{}
	for _, i := range then.Instances {
		thenInst[i.ID] = true
		n, ok := nowInst[i.ID]
		switch {
		case !ok:
			cp.Instances.Added = append(cp.Instances.Added, i.Name)
		case n.Name != i.Name || n.URL != i.URL || n.Type != i.Type || n.APIKey != i.APIKey:
			cp.Instances.Changed = append(cp.Instances.Changed, i.Name)
		}
	}
	for _, i := range now.Instances {
		if !thenInst[i.ID] {
			cp.Instances.Removed = append(cp.Instances.Removed, i.Name)
		}
	}
	nowRules := map[string]AutoSyncRule{}
	for _, r := range rulesWithoutBookkeeping(now.AutoSync.Rules) {
		nowRules[r.ID] = r
	}
	thenRules := map[string]bool{}
	for i, r := range rulesWithoutBookkeeping(then.AutoSync.Rules) {
		thenRules[r.ID] = true
		n, ok := nowRules[r.ID]
		label := ruleLabel(then.AutoSync.Rules[i], &then)
		if then.AutoSync.Rules[i].OrphanedAt != "" {
			cp.OrphanedRules = append(cp.OrphanedRules, label)
		}
		if !ok {
			cp.Rules.Added = append(cp.Rules.Added, label)
			continue
		}
		a, _ := json.Marshal(n)
		bb, _ := json.Marshal(r)
		if !bytes.Equal(a, bb) {
			cp.Rules.Changed = append(cp.Rules.Changed, label)
		}
	}
	for _, r := range now.AutoSync.Rules {
		if !thenRules[r.ID] {
			cp.Rules.Removed = append(cp.Rules.Removed, ruleLabel(r, &now))
		}
	}
	nm, tm := settingsOnly(nowRaw), settingsOnly(c.Config)
	skip := map[string]bool{"instances": true}
	for k := range clonarrVolatileKeys {
		skip[k] = true
	}
	for _, k := range clonarrSecurityKeys {
		skip[k] = true
	}
	keys := map[string]bool{}
	for k := range nm {
		keys[k] = true
	}
	for k := range tm {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		if skip[k] {
			continue
		}
		a, b := nm[k], tm[k]
		if k == "autoSync" {
			am, bm := configMap(a), configMap(b)
			delete(am, "rules")
			delete(bm, "rules")
			a, _ = json.Marshal(am)
			b, _ = json.Marshal(bm)
		}
		if !sameJSON(a, b) {
			cp.Settings = append(cp.Settings, settingLabel(k))
		}
	}
	cp.Settings = uniqueStrings(cp.Settings)
	cp.Changes = cp.Instances.any() || cp.Rules.any() || len(cp.Settings) > 0
	p.Stores = append(p.Stores, cp)

	current, err := collectClonarrFiles(configDir)
	if err != nil {
		return nil, err
	}
	label := fileLabels(&now, &then)
	for _, store := range ClonarrStores[1:] {
		p.Stores = append(p.Stores, planClonarrFiles(store, c, current, restoredInstanceIDs(&now, &then, true), label))
	}
	p.LibraryAlone = planClonarrFiles("library", c, current, restoredInstanceIDs(&now, &then, false), label)
	return p, nil
}

// planClonarrFiles compares one file store of a backup with the files now.
// Library settings are compared only for the instances in keepIDs.
func planClonarrFiles(store string, c *ClonarrSection, current map[string]json.RawMessage, keepIDs map[string]bool, label func(string, json.RawMessage) string) ClonarrStorePreview {
	sp := ClonarrStorePreview{Store: store, InBackup: c.Files != nil}
	if sp.InBackup {
		for rel, raw := range c.Files {
			if clonarrStoreOf(rel) != store {
				continue
			}
			if id := libraryInstanceOf(rel); store == "library" && id != "" && !keepIDs[id] {
				sp.Skipped++
				continue
			}
			if cur, ok := current[rel]; !ok {
				sp.Items.Added = append(sp.Items.Added, label(rel, raw))
			} else if !sameJSON(cur, raw) {
				sp.Items.Changed = append(sp.Items.Changed, label(rel, raw))
			}
		}
		for rel := range current {
			if clonarrStoreOf(rel) != store {
				continue
			}
			if _, ok := c.Files[rel]; !ok {
				sp.Items.Removed = append(sp.Items.Removed, label(rel, current[rel]))
			}
		}
		sort.Strings(sp.Items.Added)
		sort.Strings(sp.Items.Removed)
		sort.Strings(sp.Items.Changed)
	}
	sp.Changes = sp.Items.any()
	return sp
}

// writeConfigFile writes a file under configDir atomically, mode 0600.
func writeConfigFile(configDir, rel string, data []byte) error {
	p := filepath.Join(configDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".restore-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, p)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}

// ApplyClonarrRestore restores the chosen parts of a backup of clonarr.
// The config is put in place through the config store, keeping the
// security settings it has now; the file stores are made equal to the
// backup's (files it does not have are removed).
// locks are taken while a store's files are written (by store name).
func ApplyClonarrRestore(configDir string, cs *ConfigStore, b *BackupFile, stores []string, locks map[string]sync.Locker) (*RestoreOutcome, error) {
	c := b.Sections.Clonarr
	if b.Target.Type != "clonarr" || c == nil || len(c.Config) == 0 {
		return nil, ErrBackupNotABackup
	}
	var then Config
	if err := json.Unmarshal(c.Config, &then); err != nil {
		return nil, fmt.Errorf("could not read the backup's config: %w", err)
	}
	want := map[string]bool{}
	for _, s := range stores {
		want[s] = true
	}
	out := &RestoreOutcome{Done: []string{}, Errors: []string{}}
	now := cs.Get()

	if want["config"] {
		m := configMap(c.Config)
		nowRaw, _ := json.Marshal(now)
		nm := configMap(nowRaw)
		for _, k := range clonarrSecurityKeys {
			if v, ok := nm[k]; ok {
				m[k] = v
			} else {
				delete(m, k)
			}
		}
		// A backup from before scheduled backups has no schedule: keep the
		// one clonarr has, rather than the defaults (whose smaller Keep
		// would prune backups away).
		if _, ok := m["backups"]; !ok {
			if v, ok := nm["backups"]; ok {
				m["backups"] = v
			}
		}
		data, err := json.Marshal(m)
		if err == nil {
			err = cs.Replace(data)
		}
		if err != nil {
			out.Errors = append(out.Errors, "Settings, instances and sync rules: "+err.Error())
			want = map[string]bool{} // the stores belong with the config; leave them
		} else {
			out.Done = append(out.Done, "Settings, instances and sync rules restored")
		}
	}

	if len(want) > 0 {
		current, err := collectClonarrFiles(configDir)
		if err != nil {
			out.Errors = append(out.Errors, err.Error())
			return out, nil
		}
		keepIDs := restoredInstanceIDs(&now, &then, want["config"])
		label := fileLabels(&now, &then)
		for _, store := range ClonarrStores[1:] {
			if !want[store] || c.Files == nil {
				continue
			}
			if l := locks[store]; l != nil {
				l.Lock()
			}
			n, failed := 0, 0
			for rel, raw := range c.Files {
				if clonarrStoreOf(rel) != store || !json.Valid(raw) {
					continue
				}
				if id := libraryInstanceOf(rel); store == "library" && id != "" && !keepIDs[id] {
					continue
				}
				if cur, ok := current[rel]; ok && sameJSON(cur, raw) {
					continue
				}
				if err := writeConfigFile(configDir, rel, raw); err != nil {
					failed++
					out.Errors = append(out.Errors, label(rel, raw)+": "+err.Error())
					continue
				}
				n++
			}
			for rel := range current {
				if clonarrStoreOf(rel) != store {
					continue
				}
				if _, ok := c.Files[rel]; ok {
					continue
				}
				if err := os.Remove(filepath.Join(configDir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, fs.ErrNotExist) {
					failed++
					out.Errors = append(out.Errors, label(rel, current[rel])+": "+err.Error())
					continue
				}
				n++
			}
			if l := locks[store]; l != nil {
				l.Unlock()
			}
			if failed == 0 {
				out.Done = append(out.Done, fmt.Sprintf("%s restored (%d change%s)", clonarrStoreName(store), n, plural(n)))
			}
		}
	}
	return out, nil
}

func clonarrStoreName(store string) string {
	return map[string]string{
		"config":   "Settings, instances and sync rules",
		"custom":   "Own custom formats and groups",
		"profiles": "Imported profiles",
		"library":  "Upgrade Search and rename settings",
		"sandbox":  "Scoring Sandbox",
	}[store]
}

// BackupClonarrIfChanged takes an automatic backup of clonarr when its
// state differs from the newest automatic backup, and gives whether it
// did. The newest is found by the time in each file.
func (s *BackupStore) BackupClonarrIfChanged(cfg Config, version string) (bool, error) {
	b, err := BuildClonarrBackup(s.configDir, cfg, version, BackupKindAutomatic)
	if err != nil {
		return false, err
	}
	hash := BackupContentHash(b)
	list, err := s.List("clonarr")
	if err != nil {
		return false, err
	}
	for _, info := range list { // newest first
		if !automaticKind(info.Kind) {
			continue
		}
		if info.ContentHash == hash {
			return false, nil
		}
		break
	}
	if _, err := s.Write(b); err != nil {
		return false, err
	}
	return true, nil
}

// ClonarrAutoBackupEvery is how often clonarr looks for changes to back up.
const ClonarrAutoBackupEvery = 5 * time.Minute

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
