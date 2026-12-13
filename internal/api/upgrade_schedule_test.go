package api

import (
	"testing"
	"time"

	"clonarr/internal/core"
)

// An automatic run that meets a grab follow-up is due again at once, and a
// schedule saved while the clock was wrong is put right.
func TestUpgradeScheduleRetryAndClock(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.UpgradeRuns = core.NewUpgradeRunner()
	s, lib := &Server{Core: app}, app.Library
	inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: "http://10.0.0.5:7878", APIKey: "the-key"})
	if err != nil {
		t.Fatal(err)
	}
	set := core.UpgradeSettings{Count: 1, Auto: true, EveryHours: 6}.Normalize()
	if err := lib.SetUpgradeSettings(inst.ID, set); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute).UTC()
	if err := lib.SetUpgradeSchedule(inst.ID, core.UpgradeSchedule{Next: &past}); err != nil {
		t.Fatal(err)
	}
	if !s.upgradeDue(inst) || s.upgradeDue(inst) {
		t.Fatal("want due once")
	}
	s.upgradeRetry(inst)
	if !s.upgradeDue(inst) {
		t.Error("not due again after the follow-up")
	}
	far := time.Now().Add(400 * 24 * time.Hour).UTC()
	_ = lib.SetUpgradeSchedule(inst.ID, core.UpgradeSchedule{Next: &far})
	if s.upgradeDue(inst) {
		t.Error("due at once after a wrong clock")
	}
	if sc, _ := lib.UpgradeScheduleFor(inst.ID); sc.Next == nil || time.Until(*sc.Next) > 6*time.Hour {
		t.Errorf("next run still far off: %v", sc.Next)
	}
}
