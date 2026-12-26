package core

import (
	"encoding/json"
	"fmt"
	"net/http"

	"clonarr/internal/arr"
)

// BackupArrReader is what reading an Arr backup needs.
type BackupArrReader interface {
	DoRequest(method, path string, body any) ([]byte, int, error)
}

// backupArrSections are the Arr reads a backup makes, in order.
var backupArrSections = []struct {
	path, what string
	array      bool
	set        func(*BackupSections, json.RawMessage)
}{
	{"/qualityprofile", "quality profiles", true, func(s *BackupSections, r json.RawMessage) { s.QualityProfiles = r }},
	{"/customformat", "custom formats", true, func(s *BackupSections, r json.RawMessage) { s.CustomFormats = r }},
	{"/config/naming", "naming", false, func(s *BackupSections, r json.RawMessage) { s.Naming = r }},
	{"/qualitydefinition", "quality sizes", true, func(s *BackupSections, r json.RawMessage) { s.QualityDefinitions = r }},
}

// BuildArrBackup reads a backup of an instance: its quality profiles,
// custom formats, naming and quality sizes as the Arr returns them, and
// clonarr's sync rules for it with the latest sync of each of their
// profiles. Read only towards the Arr. Any failed read fails the backup:
// a backup with a part missing would restore as if that part were empty.
func BuildArrBackup(c BackupArrReader, inst Instance, cfg Config, version, kind string) (*BackupFile, error) {
	b := &BackupFile{Kind: kind, ClonarrVersion: version,
		Target: BackupTarget{Type: inst.Type, InstanceID: inst.ID, InstanceName: inst.Name}}
	for _, sec := range backupArrSections {
		data, status, err := c.DoRequest(http.MethodGet, sec.path, nil)
		if err != nil {
			return nil, fmt.Errorf("could not read the %s: %w", sec.what, err)
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("could not read the %s: HTTP %d", sec.what, status)
		}
		raw := json.RawMessage(data)
		if sec.array != isJSONArray(raw) || !json.Valid(raw) {
			return nil, fmt.Errorf("could not read the %s: unexpected answer", sec.what)
		}
		sec.set(&b.Sections, raw)
	}
	latest := map[int]SyncHistoryEntry{}
	for _, h := range cfg.SyncHistory {
		if h.InstanceID != inst.ID {
			continue
		}
		if cur, ok := latest[h.ArrProfileID]; !ok || h.LastSync > cur.LastSync {
			latest[h.ArrProfileID] = h
		}
	}
	for _, r := range cfg.AutoSync.Rules {
		if r.InstanceID != inst.ID {
			continue
		}
		b.Sections.SyncRules = append(b.Sections.SyncRules, r)
		if h, ok := latest[r.ArrProfileID]; ok {
			b.Sections.SyncHistory = append(b.Sections.SyncHistory, h)
		}
	}
	b.Summary = BackupSummary{
		Profiles:      jsonArrayLen(b.Sections.QualityProfiles),
		CustomFormats: jsonArrayLen(b.Sections.CustomFormats),
		Naming:        len(b.Sections.Naming) > 0,
		QualitySizes:  sizesCount(b.Sections.QualityDefinitions),
		SyncRules:     len(b.Sections.SyncRules),
	}
	return b, nil
}

// sizesCount counts the quality sizes in a definition list. Sonarr v5
// keeps sizes on the profiles instead; its list carries none.
func sizesCount(raw json.RawMessage) int {
	var defs []arr.ArrQualityDefinition
	if json.Unmarshal(raw, &defs) != nil || !arr.QualityDefinitionsCarrySizes(defs) {
		return 0
	}
	return len(defs)
}
