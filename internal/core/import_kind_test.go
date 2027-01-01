package core

import (
	"strings"
	"testing"
)

// Advanced > Import takes quality profiles only. Other Clonarr and TRaSH-Guides
// files must be refused with the place they are imported, not saved as an
// empty profile.
func TestParseProfileJSON_RefusesOtherFileKinds(t *testing.T) {
	cases := map[string]struct {
		json string
		want string
	}{
		"sync rule":     {`{"clonarrExport":"sync-rule","schemaVersion":1,"app":"sonarr","baseProfile":{"trashId":"x","name":"WEB-1080p"},"rule":{}}`, "Profiles > Import rule"},
		"score config":  {`{"clonarrScoreConfig":1,"appType":"radarr","cfs":[]}`, "Scoring Sandbox"},
		"backup":        {`{"_clonarrBackup":true,"schemaVersion":1,"target":{"type":"radarr"}}`, "Backup & Restore"},
		"custom format": {`{"trash_id":"abc","name":"CR","specifications":[]}`, "Custom Formats > Import"},
		"cf-group":      {`{"trash_id":"abc","name":"[Optional] Misc","custom_formats":[],"quality_profiles":{"include":{}}}`, "cf-group"},
		"other trash":   {`{"trash_id":"abc","name":"Something"}`, "not a TRaSH-Guides quality profile"},
	}
	for name, c := range cases {
		p, err := ParseProfileJSON([]byte(c.json), "radarr", nil, nil)
		if err == nil {
			t.Errorf("%s: accepted as profile %+v", name, p)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not mention %q", name, err, c.want)
		}
	}
}

// A real TRaSH-Guides profile shape still parses.
func TestParseProfileJSON_StillTakesTrashProfile(t *testing.T) {
	js := `{"trash_id":"p1","name":"Test","upgradeAllowed":true,"cutoff":"Bluray-1080p","minFormatScore":0,"cutoffFormatScore":100,"items":[{"name":"Bluray-1080p","allowed":true}],"formatItems":{"CR":"cf1"}}`
	p, err := ParseProfileJSON([]byte(js), "sonarr", nil, nil)
	if err != nil {
		t.Fatalf("TRaSH profile refused: %v", err)
	}
	if p.Name != "Test" {
		t.Errorf("name %q", p.Name)
	}
}
