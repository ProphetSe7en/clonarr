package core

import (
	"strings"
	"testing"
	"time"
)

func TestUpgradeSettingsEveryHours(t *testing.T) {
	s := UpgradeSettings{Count: 5}.Normalize()
	if s.EveryHours != UpgradeDefaultEveryHours {
		t.Fatalf("default every = %d", s.EveryHours)
	}
	s.Auto, s.EveryHours = true, UpgradeMaxEveryHours+1
	if s.Validate() == nil {
		t.Error("an interval over the max passed")
	}
	s.EveryHours = 1
	if err := s.Validate(); err != nil {
		t.Errorf("1 hour refused: %v", err)
	}
}

func TestUpgradeNextAuto(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	set := UpgradeSettings{Count: 5, Auto: true, EveryHours: 6}
	if got := UpgradeNextAuto(set, UpgradeSchedule{}, now); got == nil || !got.Equal(now.Add(6*time.Hour)) {
		t.Errorf("no saved time: %v", got)
	}
	saved := now.Add(time.Hour)
	if got := UpgradeNextAuto(set, UpgradeSchedule{Next: &saved}, now); got == nil || !got.Equal(saved) {
		t.Errorf("saved time not used: %v", got)
	}
	set.Auto = false
	if got := UpgradeNextAuto(set, UpgradeSchedule{Next: &saved}, now); got != nil {
		t.Errorf("off but due at %v", got)
	}
}

func TestUpgradeNotice(t *testing.T) {
	old, oldPack := -10000, 20
	run := &UpgradeRun{AppType: "sonarr", Auto: true, Searched: []string{"A", "B", "C"}, Pool: 521, Remaining: 515,
		Results: []UpgradeResult{{Grabs: 1}, {}, {Grabs: 1}},
		Grabs: []UpgradeGrab{
			{Title: "Show (2006)", Episodes: "S09E01-E20", Release: "Show.S09.1080p-GRP", OldQuality: "WEBDL-1080p", OldScore: &old,
				OldFiles: []string{"a", "b"}, OldScored: []UpgradeCF{{Name: "Scene", Score: -10000}},
				NewQuality: "WEBDL-1080p", NewScore: 10, NewScored: []UpgradeCF{{Name: "Season Pack", Score: 10}}},
			{Title: "Other (2010)", Release: "Other.```.x", OldQuality: "HDTV-720p", OldScore: &oldPack, NewQuality: "WEBDL-1080p", NewScore: 85},
		}}
	n := UpgradeNotice(run, "Sonarr prod")
	if n.Title != "Upgrade Search (automatic) · Sonarr prod" || n.Color != upgradeColorGreen || n.Quiet {
		t.Errorf("title/colour/quiet: %+v", n)
	}
	for _, want := range []string{"3 series searched, 2 with an upgrade grabbed.", "515 of 521 left", "**Show (2006) · S09E01-E20**",
		"- WEBDL-1080p (lowest of 2 files)", "- CF: Scene (-10000)", "- Score: -10000", "+ CF: Season Pack (+10)", "+ Score: 85"} {
		if !strings.Contains(n.Message, want) {
			t.Errorf("message lacks %q:\n%s", want, n.Message)
		}
	}
	if strings.Count(n.Message, "```") != 4 {
		t.Errorf("a release name broke a code block:\n%s", n.Message)
	}

	quiet := UpgradeNotice(&UpgradeRun{AppType: "radarr", Searched: []string{"A"}, Results: []UpgradeResult{{}}}, "Radarr")
	if !quiet.Quiet || quiet.Color != upgradeColorBlue || !strings.Contains(quiet.Message, "1 movie searched, 0 with") {
		t.Errorf("quiet run: %+v", quiet)
	}
	bad := UpgradeNotice(&UpgradeRun{AppType: "radarr", Stopped: "the instance did not answer"}, "Radarr")
	if bad.Quiet || bad.Color != upgradeColorRed || !strings.Contains(bad.Message, "**Stopped:** the instance did not answer") {
		t.Errorf("stopped run: %+v", bad)
	}
}

func TestUpgradeNoticeLongRunStaysShort(t *testing.T) {
	run := &UpgradeRun{AppType: "radarr"}
	for i := 0; i < 80; i++ {
		run.Searched = append(run.Searched, "x")
		run.Grabs = append(run.Grabs, UpgradeGrab{Title: strings.Repeat("T", 40), Release: strings.Repeat("R", 80), NewQuality: "Bluray-1080p", NewScore: 100})
	}
	n := UpgradeNotice(run, "Radarr")
	if len(n.Message) > 4096 || !strings.Contains(n.Message, "more grabs") {
		t.Errorf("len %d, no overflow line", len(n.Message))
	}
}

func TestUpgradeNoticePlainAndFailedCap(t *testing.T) {
	run := &UpgradeRun{AppType: "radarr", Searched: []string{"a"}}
	for i := 0; i < 50; i++ {
		run.Failed = append(run.Failed, strings.Repeat("f", 300))
		run.Grabs = append(run.Grabs, UpgradeGrab{Title: strings.Repeat("T", 40), Release: "R", NewScore: 1})
	}
	n := UpgradeNotice(run, "Radarr")
	if len(n.Message) > 4096 || !strings.Contains(n.Message, "… and 40 more") {
		t.Errorf("failed list not capped: len %d", len(n.Message))
	}
	if len(n.Plain) > 1024 || strings.Contains(n.Plain, "**") || strings.Contains(n.Plain, "```") {
		t.Errorf("plain text: len %d\n%s", len(n.Plain), n.Plain)
	}
	s := UpgradeSettings{Count: 1, EveryHours: 500}.Normalize()
	if err := s.Validate(); err != nil {
		t.Errorf("interval checked while off: %v", err)
	}
}
