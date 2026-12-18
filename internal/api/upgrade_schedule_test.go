package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"clonarr/internal/arr"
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
	s.upgradeRetry(inst, time.Time{})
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

// blockingArr answers every call once release is closed, with nothing.
type blockingArr struct{ release chan struct{} }

func (b blockingArr) wait()                                { <-b.release }
func (b blockingArr) ListMovies() ([]arr.ArrMovie, error)  { b.wait(); return nil, nil }
func (b blockingArr) ListSeries() ([]arr.ArrSeries, error) { b.wait(); return nil, nil }
func (b blockingArr) ListTags() ([]arr.ArrTag, error)      { b.wait(); return nil, nil }
func (b blockingArr) ListProfiles() ([]arr.ArrQualityProfile, error) {
	b.wait()
	return nil, nil
}
func (b blockingArr) ListWanted(string, bool) ([]arr.ArrWantedRecord, error) {
	b.wait()
	return nil, nil
}
func (b blockingArr) ListQueue() ([]arr.ArrQueueRecord, error) { b.wait(); return nil, nil }
func (b blockingArr) ListCommands() ([]arr.ArrCommand, error)  { b.wait(); return nil, nil }
func (b blockingArr) ListHealth() ([]arr.ArrHealth, error)     { b.wait(); return nil, nil }
func (b blockingArr) ListMovieFiles([]int) ([]arr.ArrMovieFile, error) {
	b.wait()
	return nil, nil
}
func (b blockingArr) ListEpisodeFiles(int) ([]arr.ArrEpisodeFile, error) {
	b.wait()
	return nil, nil
}
func (b blockingArr) CreateTag(string) (*arr.ArrTag, error)  { b.wait(); return &arr.ArrTag{}, nil }
func (b blockingArr) EditTag(string, []int, int, bool) error { b.wait(); return nil }
func (b blockingArr) StartSearch(arr.SearchCommand) (*arr.ArrCommand, error) {
	b.wait()
	return &arr.ArrCommand{}, nil
}
func (b blockingArr) GetCommand(int) (*arr.ArrCommand, error) {
	b.wait()
	return &arr.ArrCommand{}, nil
}
func (b blockingArr) ListHistorySince(time.Time, string) ([]arr.ArrHistoryRecord, error) {
	b.wait()
	return nil, nil
}
func (b blockingArr) ListEpisodes(int) ([]arr.ArrEpisode, error) { b.wait(); return nil, nil }

// One search runs at a time on all instances: while one runs, runs due on
// other instances wait and keep their turn, a manual start is refused with
// the name of the instance searching, and the waiting runs start after.
func TestUpgradeOneSearchAtATime(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.UpgradeRuns = core.NewUpgradeRunner()
	app.HTTPClient = &http.Client{Timeout: 2 * time.Second}
	s, lib := &Server{Core: app}, app.Library
	add := func(name, typ string) core.Instance {
		// Nothing listens here: a start that gets as far as the Arr fails at once.
		inst, err := app.Config.AddInstance(core.Instance{Name: name, Type: typ, URL: "http://127.0.0.1:1", APIKey: "the-key-" + name})
		if err != nil {
			t.Fatal(err)
		}
		return inst
	}
	busy, radarr, sonarr := add("Radarr 4K", "radarr"), add("Radarr", "radarr"), add("Sonarr", "sonarr")
	set := core.UpgradeSettings{Count: 1, Auto: true, EveryHours: 6}.Normalize()
	older, newer := time.Now().Add(-2*time.Hour).UTC(), time.Now().Add(-time.Hour).UTC()
	for inst, next := range map[string]time.Time{radarr.ID: newer, sonarr.ID: older} {
		next := next
		if err := lib.SetUpgradeSettings(inst, set); err != nil {
			t.Fatal(err)
		}
		if err := lib.SetUpgradeSchedule(inst, core.UpgradeSchedule{Next: &next}); err != nil {
			t.Fatal(err)
		}
	}

	release := make(chan struct{})
	done := make(chan struct{})
	if _, err := app.UpgradeRuns.StartRun(context.Background(), busy.ID, "radarr", blockingArr{release}, set,
		core.UpgradeRunDeps{Store: lib, Done: func() { close(done) }}); err != nil {
		t.Fatal(err)
	}
	s.RunUpgradeSchedule()
	for id, want := range map[string]time.Time{radarr.ID: newer, sonarr.ID: older} {
		if sc, _ := lib.UpgradeScheduleFor(id); sc.Next == nil || !sc.Next.Equal(want) {
			t.Errorf("a run due while another searches should keep its turn: %v, want %v", sc.Next, want)
		}
	}
	_, status, err := s.startUpgradeRun(radarr, false)
	if status != http.StatusConflict || err == nil || !strings.Contains(err.Error(), "running on Radarr 4K") {
		t.Errorf("a manual start should be refused: %d %v", status, err)
	}
	// The one due longest goes first.
	if order := s.upgradeDueOrder(); len(order) != 2 || order[0].inst.ID != sonarr.ID || order[1].inst.ID != radarr.ID {
		t.Errorf("order: %+v", order)
	}
	// A run put back keeps its place in the line.
	s.upgradeRetry(radarr, older.Add(-time.Minute))
	if order := s.upgradeDueOrder(); len(order) != 2 || order[0].inst.ID != radarr.ID {
		t.Errorf("a run put back should keep the time it was due from: %+v", order)
	}
	s.upgradeRetry(radarr, newer)

	close(release)
	<-done
	// Free again: both are tried (neither answers here), so both move on.
	s.RunUpgradeSchedule()
	for _, id := range []string{radarr.ID, sonarr.ID} {
		if sc, _ := lib.UpgradeScheduleFor(id); sc.Next == nil || !sc.Next.After(time.Now()) {
			t.Errorf("the waiting run should have had its turn: %v", sc.Next)
		}
	}
}

// With a start time, a due run moves the schedule to the next fixed time of
// day, also after a run missed while clonarr was down, and a schedule saved
// under the old settings is moved onto the fixed times.
func TestUpgradeScheduleStartAt(t *testing.T) {
	app := setupTestApp(t)
	app.Library = core.NewLibraryStore(t.TempDir())
	app.UpgradeRuns = core.NewUpgradeRunner()
	s, lib := &Server{Core: app}, app.Library
	inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: "http://10.0.0.5:7878", APIKey: "the-key"})
	if err != nil {
		t.Fatal(err)
	}
	set := core.UpgradeSettings{Count: 1, Auto: true, EveryHours: 4, StartAt: "00:00"}.Normalize()
	if err := lib.SetUpgradeSettings(inst.ID, set); err != nil {
		t.Fatal(err)
	}
	onSlot := func(at time.Time) bool {
		l := at.In(time.Local)
		return l.Minute() == 0 && l.Second() == 0 && l.Hour()%4 == 0
	}
	// Missed a whole day: one run now, then the next fixed time.
	missed := time.Now().Add(-26 * time.Hour).UTC()
	_ = lib.SetUpgradeSchedule(inst.ID, core.UpgradeSchedule{Next: &missed})
	if !s.upgradeDue(inst) {
		t.Fatal("a missed run is not due")
	}
	sc, _ := lib.UpgradeScheduleFor(inst.ID)
	if sc.Next == nil || !sc.Next.After(time.Now()) || time.Until(*sc.Next) > 4*time.Hour || !onSlot(*sc.Next) {
		t.Fatalf("next after a missed run: %v", sc.Next)
	}
	// A time from before the start time was set (one interval from some
	// moment, not on the fixed times) is moved onto them when it is further
	// off than the next fixed time.
	off := time.Now().Add(4*time.Hour - time.Second).UTC()
	if want := core.UpgradeNextFrom(set, time.Now(), time.Local); off.After(want.Add(time.Minute)) {
		_ = lib.SetUpgradeSchedule(inst.ID, core.UpgradeSchedule{Next: &off})
		if s.upgradeDue(inst) {
			t.Error("due at once")
		}
		if sc, _ := lib.UpgradeScheduleFor(inst.ID); sc.Next == nil || !onSlot(*sc.Next) {
			t.Errorf("not moved onto the fixed times: %v", sc.Next)
		}
	}
}
