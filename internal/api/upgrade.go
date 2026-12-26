package api

// upgrade.go: Upgrade Search settings and the plan (what the next run would
// search). Read only towards the Arr: nothing here searches or tags.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"clonarr/internal/core"
)

type upgradeProfile struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	UpgradeAllowed bool   `json:"upgradeAllowed"`
}

type upgradeSettingsResponse struct {
	Settings   core.UpgradeSettings `json:"settings"`
	Configured bool                 `json:"configured"`
	// Tags and Profiles are what the Arr has, for the pickers. Empty with
	// ArrError set when the Arr could not be read.
	Tags     []string         `json:"tags"`
	Profiles []upgradeProfile `json:"profiles"`
	ArrError string           `json:"arrError,omitempty"`
	Limits   map[string]int   `json:"limits"`
	// NextAuto is when the next automatic run is due; nil when off.
	NextAuto *time.Time `json:"nextAuto,omitempty"`
}

func (s *Server) handleUpgradeSettingsGet(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		log.Printf("upgrade: read settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not read the settings")
		return
	}
	out := upgradeSettingsResponse{
		Settings: set, Configured: configured, Tags: []string{}, Profiles: []upgradeProfile{},
		Limits: map[string]int{"maxCount": core.UpgradeMaxCount, "minDelay": core.UpgradeMinDelay, "maxEveryHours": core.UpgradeMaxEveryHours},
	}
	if configured {
		if sc, err := s.Core.Library.UpgradeScheduleFor(inst.ID); err == nil {
			out.NextAuto = core.UpgradeNextAuto(set, sc, time.Now())
		}
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	tags, err := client.ListTags()
	if err == nil {
		for _, t := range tags {
			out.Tags = append(out.Tags, t.Label)
		}
		sort.Strings(out.Tags)
		var profiles []upgradeProfile
		ps, perr := client.ListProfiles()
		err = perr
		for _, p := range ps {
			profiles = append(profiles, upgradeProfile{ID: p.ID, Name: p.Name, UpgradeAllowed: p.UpgradeAllowed})
		}
		sort.Slice(profiles, func(i, j int) bool { return profiles[i].Name < profiles[j].Name })
		if profiles != nil {
			out.Profiles = profiles
		}
	}
	if err != nil {
		out.ArrError = err.Error()
	}
	writeJSON(w, out)
}

func (s *Server) handleUpgradeSettingsPut(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var set core.UpgradeSettings
	if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if len(set.Tags) > 100 || len(set.ExcludeTags) > 100 || len(set.QualityProfiles) > 200 || len(set.SearchTag) > 100 || len(set.IgnoreTag) > 100 {
		writeError(w, http.StatusBadRequest, "Too many tags or profiles, or a tag name too long")
		return
	}
	set = set.Normalize()
	if err := set.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The scheduler reads and moves the same schedule.
	upgradeSchedMu.Lock()
	defer upgradeSchedMu.Unlock()
	// From here the saved settings belong to the Arr configured now.
	changed := !s.stillArr(inst)
	if unlock, free := s.Core.UpgradeRuns.TryExclusive(inst.ID); free {
		var err error
		changed, err = s.checkIdentity(inst, false)
		unlock()
		if err != nil {
			log.Printf("upgrade: check the library folder of %s: %v", inst.ID, err)
			writeError(w, http.StatusInternalServerError, "Could not save the settings")
			return
		}
	}
	if changed {
		writeError(w, http.StatusConflict, "The instance was changed meanwhile. Open the page again and save once more.")
		return
	}
	prev, prevOK, _ := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err := s.Core.Library.SetUpgradeSettings(inst.ID, set); err != nil {
		log.Printf("upgrade: save settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not save the settings")
		return
	}
	// The instance may have been deleted while saving.
	if _, ok := s.Core.Config.GetInstance(inst.ID); !ok {
		_ = s.Core.Library.RemoveInstance(inst.ID)
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	// Turned on, or a new interval or start time: the first automatic run is
	// the next start time, or one interval from now. Turned off: nothing due.
	var sc core.UpgradeSchedule
	if old, err := s.Core.Library.UpgradeScheduleFor(inst.ID); err == nil {
		sc = old
	}
	switch {
	case !set.Auto:
		sc.Next = nil
	case !prevOK || !prev.Auto || prev.EveryHours != set.EveryHours || prev.StartAt != set.StartAt ||
		prev.QuietFrom != set.QuietFrom || prev.QuietTo != set.QuietTo || sc.Next == nil:
		t := core.UpgradeNextFrom(set, time.Now(), time.Local)
		sc.Next = &t
	}
	if err := s.Core.Library.SetUpgradeSchedule(inst.ID, sc); err != nil {
		log.Printf("upgrade: save the schedule for %s: %v", inst.ID, err)
	}
	writeJSON(w, struct {
		core.UpgradeSettings
		NextAuto *time.Time `json:"nextAuto,omitempty"`
	}{set, core.UpgradeNextAuto(set, sc, time.Now())})
}

func (s *Server) handleUpgradePlan(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		log.Printf("upgrade: read settings for %s: %v", inst.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not read the settings")
		return
	}
	if !configured {
		writeError(w, http.StatusConflict, "Set how many to search each run first")
		return
	}
	if err := set.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "The saved settings are not valid: "+err.Error())
		return
	}
	// As the run will see it: what was searched in part goes first.
	st, err := s.Core.Library.UpgradeStateFor(inst.ID)
	if err != nil {
		log.Printf("upgrade: read the state for %s: %v", inst.ID, err)
	}
	j := s.upgradePlanJobFor(inst, set, st, r.URL.Query().Get("poll") == "1")
	select {
	case <-j.done:
	case <-time.After(upgradePlanWait):
		writeJSON(w, upgradePlanReading{Reading: true, Progress: j.progress.View(), Seconds: int(time.Since(j.started).Seconds())})
		return
	case <-r.Context().Done():
		return
	}
	if j.err != nil {
		var se *core.UpgradeSettingsError
		if errors.As(j.err, &se) {
			writeError(w, http.StatusUnprocessableEntity, "Check the settings: "+se.Error())
			return
		}
		writeError(w, http.StatusBadGateway, j.err.Error())
		return
	}
	writeJSON(w, j.plan)
}

// upgradePlanJob is a plan being read, or just read. The read runs on its
// own, as the Overview's does, so a big library is not cut off by the
// server's write timeout: the page asks again until it is done.
type upgradePlanJob struct {
	set      string // the Arr and settings it was read for
	started  time.Time
	progress *core.UpgradeProgress
	done     chan struct{}
	plan     *core.UpgradePlan
	err      error
	at       time.Time
}

var upgradePlanJobs = struct {
	sync.Mutex
	m map[string]*upgradePlanJob
}{m: map[string]*upgradePlanJob{}}

// upgradePlanReading is the answer while the plan is still being read: how
// far it has come, and for how long it has been reading.
type upgradePlanReading struct {
	Reading  bool                     `json:"reading"`
	Progress core.UpgradeProgressView `json:"progress"`
	Seconds  int                      `json:"seconds"`
}

// upgradePlanWait is how long a request waits for the read before it
// answers {reading: true} with how far it has come. The page asks again at
// once, so it sees the read move every few seconds; a small library is done
// within the first wait.
var upgradePlanWait = 3 * time.Second

// upgradePlanKept is how long a finished plan is kept for the page that
// asked for it, which asks again every few seconds (?poll=1).
const upgradePlanKept = 30 * time.Second

// upgradePlanJobFor returns the read in progress for these settings, or
// starts a new one. A read in progress is not started over for a new state:
// a run changes the state often, and a plan of a big library would then
// never finish. A poll (the page asking again for a read it started) also
// gets a read that has ended; a new request never does, so Refresh and the
// read after a run see the library as it is now.
func (s *Server) upgradePlanJobFor(inst core.Instance, set core.UpgradeSettings, st core.UpgradeState, poll bool) *upgradePlanJob {
	sk, _ := json.Marshal(struct {
		Arr core.LibraryIdentity
		Set core.UpgradeSettings
	}{core.IdentityOf(inst), set})
	setKey := string(sk)
	upgradePlanJobs.Lock()
	defer upgradePlanJobs.Unlock()
	for id, j := range upgradePlanJobs.m {
		if _, ok := s.Core.Config.GetInstance(id); !ok {
			delete(upgradePlanJobs.m, id)
			continue
		}
		select {
		case <-j.done:
			if time.Since(j.at) > upgradePlanKept {
				delete(upgradePlanJobs.m, id)
			}
		default:
		}
	}
	if j := upgradePlanJobs.m[inst.ID]; j != nil && j.set == setKey {
		select {
		case <-j.done:
			if poll {
				return j
			}
		default:
			return j
		}
	}
	j := &upgradePlanJob{set: setKey, started: time.Now(), progress: &core.UpgradeProgress{}, done: make(chan struct{})}
	upgradePlanJobs.m[inst.ID] = j
	go func() {
		defer close(j.done)
		defer func() {
			if p := recover(); p != nil {
				j.err = errors.New("the read stopped unexpectedly")
				log.Printf("upgrade: plan for %s panicked: %v", inst.Name, p)
			}
			j.at = time.Now()
		}()
		client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
		j.plan, j.err = core.UpgradePlanShowing(client, inst.Type, set, time.Now().UTC(), st, j.progress)
		if j.err == nil {
			if err := s.Core.UpgradeRuns.FillTurnStart(inst.ID, j.plan, s.Core.Library, s.upgradeAlive(inst)); err != nil {
				log.Printf("upgrade: could not set when the turn of %s began: %v", inst.Name, err)
			}
		}
	}()
	return j
}

// --- Runs: these search through the Arr and tag what was searched ---

func (s *Server) handleUpgradeRunStart(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	run, status, err := s.startUpgradeRun(inst, false)
	if err != nil {
		msg := err.Error()
		if msg != "" {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
		}
		writeError(w, status, msg)
		return
	}
	writeJSON(w, run)
}

// startUpgradeRun starts a run on an instance, by hand or from the schedule
// (auto). On failure it returns the HTTP status that fits.
func (s *Server) startUpgradeRun(inst core.Instance, auto bool) (*core.UpgradeRun, int, error) {
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("could not read the settings")
	}
	if !configured {
		return nil, http.StatusConflict, errors.New("set how many to search each run first")
	}
	if auto && !set.Auto {
		return nil, http.StatusConflict, errors.New("automatic runs were turned off")
	}
	if err := set.Validate(); err != nil {
		return nil, http.StatusConflict, errors.New("the saved settings are not valid: " + err.Error())
	}
	// A run going already: refuse before touching its library folder.
	if run := s.Core.UpgradeRuns.GetRun(inst.ID); run != nil && run.Running {
		return nil, http.StatusConflict, core.ErrUpgradeBusy
	}
	if other := s.Core.UpgradeRuns.RunningElsewhere(inst.ID); other != "" {
		return nil, http.StatusConflict, s.upgradeOtherBusy(other)
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
	// Searching changes the library: only on an instance that answers now.
	if _, err := client.TestConnection(); err != nil {
		return nil, http.StatusBadGateway, errors.New("the instance does not answer: " + err.Error())
	}
	lib := s.Core.Library
	// Not while a grab follow-up works on the folder.
	unlock, free := s.Core.UpgradeRuns.TryExclusive(inst.ID)
	if !free {
		return nil, http.StatusConflict, errUpgradeFollowing
	}
	reset, err := s.checkIdentity(inst, true)
	unlock()
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("could not open the library log: " + err.Error())
	}
	// The settings were made for another Arr.
	if reset {
		return nil, http.StatusConflict, errors.New("this instance now points at another " + core.ArrName(inst.Type) + "; check the settings and save them first")
	}
	id := inst.ID
	record := s.upgradeRecord(inst)
	ctx, cancel := context.WithCancel(context.Background())
	if ch := s.Core.ShutdownCh; ch != nil {
		go func() {
			select {
			case <-ch:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	name := inst.Name
	// The run's id, for Done: by then a new run may have started.
	runID := make(chan string, 1)
	run, err := s.Core.UpgradeRuns.StartRun(ctx, inst.ID, inst.Type, client, set, core.UpgradeRunDeps{
		Store:  lib,
		Record: record,
		Alive:  s.upgradeAlive(inst),
		Auto:   auto,
		Done: func() {
			cancel()
			want := <-runID
			if run := s.Core.UpgradeRuns.GetRun(id); run != nil && run.ID == want {
				log.Printf("upgrade: run %s on %s ended: %d searched, %d grabbed, %d failed%s",
					run.ID, name, len(run.Searched), len(run.Grabs), len(run.Failed), upgradeEndNote(run))
				// Not when clonarr is shutting down: the run did not end on its own.
				if !s.Core.IsShuttingDown() {
					s.Core.NotifyUpgradeRun(run, name)
				}
			}
			// The next search waiting in line starts now that this one ended.
			if !s.Core.IsShuttingDown() {
				go s.upgradeKick()
			}
		},
	})
	if err != nil {
		cancel()
		if errors.Is(err, core.ErrUpgradeBusy) {
			return nil, http.StatusConflict, err
		}
		var other *core.UpgradeOtherBusyError
		if errors.As(err, &other) {
			return nil, http.StatusConflict, s.upgradeOtherBusy(other.InstanceID)
		}
		return nil, http.StatusBadRequest, err
	}
	runID <- run.ID
	// The instance may have been deleted, or pointed at another Arr, while
	// the run was starting.
	if !s.stillArr(inst) {
		s.Core.UpgradeRuns.Forget(inst.ID)
		return nil, http.StatusNotFound, errors.New("the instance was changed or deleted meanwhile")
	}
	// Started, by hand or by the schedule: a search of it waiting in line
	// is this one.
	s.upgradeQ.remove(inst.ID)
	how := "started"
	if auto {
		how = "started by the schedule"
	}
	log.Printf("upgrade: run %s %s on %s (%d per run)", run.ID, how, inst.Name, set.Count)
	return run, http.StatusOK, nil
}

// errUpgradeOtherBusy: a run is going on another instance.
type errUpgradeOtherBusy struct{ name string }

func (e errUpgradeOtherBusy) Error() string {
	return "upgrade search is running on " + e.name + ". One search runs at a time, so the indexers are not searched twice at once; start this one when that one is done"
}

// upgradeOtherBusy names the instance whose run is going.
func (s *Server) upgradeOtherBusy(instanceID string) error {
	name := "another instance"
	if other, ok := s.Core.Config.GetInstance(instanceID); ok {
		name = other.Name
	}
	return errUpgradeOtherBusy{name: name}
}

// errUpgradeFollowing: a run cannot start in the moments a grab follow-up takes.
var errUpgradeFollowing = errors.New("upgrade search is checking earlier grabs on this instance; try again in a moment")

// upgradeRetry makes an automatic run due again from at (at once when zero),
// so a run that could not start for a moment starts a minute later instead of
// an interval later, and keeps its place in the line of runs waiting.
func (s *Server) upgradeRetry(inst core.Instance, at time.Time) {
	upgradeSchedMu.Lock()
	defer upgradeSchedMu.Unlock()
	set, ok, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil || !ok || !set.Auto || !s.stillArr(inst) {
		return
	}
	now := time.Now().UTC()
	if at.IsZero() || at.After(now) {
		at = now
	}
	at = at.UTC()
	if err := s.Core.Library.SetUpgradeSchedule(inst.ID, core.UpgradeSchedule{Next: &at}); err != nil {
		log.Printf("upgrade: could not save the schedule for %s: %v", inst.Name, err)
	}
}

// upgradeSchedMu keeps a settings save and the scheduler from interleaving
// their read and write of an instance's settings and schedule.
var upgradeSchedMu sync.Mutex

// RunUpgradeSchedule starts an automatic run that is due. Called every
// minute. One search runs at a time on all instances, so the indexers behind
// them are not searched by two at once: while one runs, the others that are
// due wait and keep their turn, and the one due longest goes first. A run
// that cannot start for another reason (the instance does not answer) waits
// for the next interval, as a missed cron run would.
func (s *Server) RunUpgradeSchedule() {
	if len(s.Core.UpgradeRuns.Running()) > 0 {
		return
	}
	// Searches started by hand and waiting in line go first.
	if s.upgradeKick() {
		return
	}
	for _, c := range s.upgradeDueOrder() {
		if !s.upgradeDue(c.inst) {
			continue
		}
		_, _, err := s.startUpgradeRun(c.inst, true)
		var other errUpgradeOtherBusy
		switch {
		case err == nil:
			return
		case errors.As(err, &other):
			// A search started by hand in the meantime: keep the turn.
			s.upgradeRetry(c.inst, c.at)
			return
		case errors.Is(err, errUpgradeFollowing):
			s.upgradeRetry(c.inst, c.at)
		default:
			log.Printf("upgrade: automatic run on %s did not start: %v", c.inst.Name, err)
		}
	}
}

// upgradeCandidate is an instance that may be due, and since when.
type upgradeCandidate struct {
	inst core.Instance
	at   time.Time
}

// upgradeDueOrder lists the instances that may be due, the one due longest
// first. Changes nothing.
func (s *Server) upgradeDueOrder() []upgradeCandidate {
	var due []upgradeCandidate
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != "radarr" && inst.Type != "sonarr" {
			continue
		}
		if at, ok := s.upgradeDueAt(inst); ok {
			due = append(due, upgradeCandidate{inst, at})
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	return due
}

// upgradeDueAt says, without changing anything, whether an instance may be
// due and since when. A schedule upgradeDue has to put right counts too,
// with a zero time; upgradeDue decides.
func (s *Server) upgradeDueAt(inst core.Instance) (time.Time, bool) {
	upgradeSchedMu.Lock()
	defer upgradeSchedMu.Unlock()
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil || !configured || !set.Auto {
		return time.Time{}, false
	}
	sc, err := s.Core.Library.UpgradeScheduleFor(inst.ID)
	if err != nil {
		return time.Time{}, false
	}
	now := time.Now()
	if sc.Next == nil || sc.Next.After(core.UpgradeNextFrom(set, now, time.Local).Add(time.Minute)) ||
		core.UpgradeInQuiet(set, *sc.Next, time.Local) || core.UpgradeInQuiet(set, now, time.Local) {
		return time.Time{}, true
	}
	return *sc.Next, !now.Before(*sc.Next)
}

// upgradeDue says whether an instance's automatic run is due, and if so
// moves its schedule to the next slot first, so a run that fails to start
// is not retried every minute.
func (s *Server) upgradeDue(inst core.Instance) bool {
	upgradeSchedMu.Lock()
	defer upgradeSchedMu.Unlock()
	now := time.Now()
	{
		set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
		if err != nil || !configured || !set.Auto {
			return false
		}
		sc, err := s.Core.Library.UpgradeScheduleFor(inst.ID)
		if err != nil {
			return false
		}
		if sc.Next == nil {
			// Turned on before schedules were saved: the next start time, or
			// one interval from now.
			t := core.UpgradeNextFrom(set, now, time.Local)
			sc.Next = &t
			_ = s.Core.Library.SetUpgradeSchedule(inst.ID, sc)
			return false
		}
		if first := core.UpgradeNextFrom(set, now, time.Local); sc.Next.After(first.Add(time.Minute)) {
			// Further off than the next run can be: saved while the clock was
			// wrong, or under settings since changed.
			sc.Next = &first
			_ = s.Core.Library.SetUpgradeSchedule(inst.ID, sc)
			return false
		}
		if core.UpgradeInQuiet(set, *sc.Next, time.Local) || (!now.Before(*sc.Next) && core.UpgradeInQuiet(set, now, time.Local)) {
			// Quiet hours set or moved since the time was saved: after them.
			if t := core.UpgradeNextFrom(set, now, time.Local); !t.Equal(*sc.Next) {
				sc.Next = &t
				_ = s.Core.Library.SetUpgradeSchedule(inst.ID, sc)
			}
			return false
		}
		if now.Before(*sc.Next) {
			return false
		}
		// Slots missed while clonarr was down are not caught up one by one:
		// the next is the next start time, or one interval from now.
		next := sc.Next.Add(time.Duration(set.EveryHours) * time.Hour)
		if set.StartAt != "" || !next.After(now) || core.UpgradeInQuiet(set, next, time.Local) {
			next = core.UpgradeNextFrom(set, now, time.Local)
		}
		next = next.UTC()
		sc.Next = &next
		if err := s.Core.Library.SetUpgradeSchedule(inst.ID, sc); err != nil {
			log.Printf("upgrade: could not save the schedule for %s: %v", inst.Name, err)
			return false
		}
		return true
	}
}

func upgradeEndNote(run *core.UpgradeRun) string {
	switch {
	case run.Stopped != "":
		return "; stopped: " + run.Stopped
	case run.Skipped != "":
		return "; skipped: " + run.Skipped
	case run.Cancelled:
		return "; stopped by the user"
	}
	return ""
}

func (s *Server) handleUpgradeRunGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	run := s.Core.UpgradeRuns.GetRun(id)
	if run == nil {
		writeJSON(w, map[string]any{"instanceId": id, "running": false, "never": true})
		return
	}
	writeJSON(w, run)
}

// handleUpgradeRunning lists the upgrade search runs in progress on any
// instance, for the sidebar. Read from memory only; it never asks an Arr.
// upgradeRecord writes a run's events to the instance's library log, while
// the instance exists.
func (s *Server) upgradeRecord(inst core.Instance) func([]core.LibraryEvent) {
	return func(events []core.LibraryEvent) {
		if !s.stillArr(inst) {
			return
		}
		if _, err := s.Core.Library.AppendEvents(inst.ID, events, time.Time{}); err != nil {
			log.Printf("upgrade: could not write %d event(s) to the library log: %v", len(events), err)
		}
	}
}

func (s *Server) upgradeAlive(inst core.Instance) func() bool {
	return func() bool { return s.stillArr(inst) }
}

// upgradeFollowErrs keeps the last follow-up error per instance id.
var upgradeFollowErrs sync.Map

// RunUpgradeFollow checks, on every instance with grabs waiting from an
// upgrade search, whether they imported. Read only towards the Arr; called
// every core.UpgradeFollowEvery.
func (s *Server) RunUpgradeFollow() {
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != "radarr" && inst.Type != "sonarr" {
			continue
		}
		st, err := s.Core.Library.UpgradeStateFor(inst.ID)
		if err != nil || len(st.Pending) == 0 {
			continue
		}
		// The address may have been edited while earlier instances were read.
		inst, ok := s.Core.Config.GetInstance(inst.ID)
		if !ok {
			continue
		}
		client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
		err = s.Core.UpgradeRuns.FollowGrabs(inst.ID, core.IdentityOf(inst), client, core.UpgradeRunDeps{
			Store: s.Core.Library, Record: s.upgradeRecord(inst), Alive: s.upgradeAlive(inst),
		})
		// One line per new problem, not one every 10 minutes while an
		// instance stays down.
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if prev, _ := upgradeFollowErrs.Load(inst.ID); prev != msg {
			upgradeFollowErrs.Store(inst.ID, msg)
			if msg != "" {
				log.Printf("upgrade: could not check the waiting grabs on %s: %v", inst.Name, err)
			} else if prev != nil && prev != "" {
				log.Printf("upgrade: waiting grabs on %s checked again", inst.Name)
			}
		}
	}
}

func (s *Server) handleUpgradeRunning(w http.ResponseWriter, r *http.Request) {
	out := []core.UpgradeRunning{}
	for _, run := range s.Core.UpgradeRuns.Running() {
		if _, ok := s.Core.Config.GetInstance(run.InstanceID); ok {
			out = append(out, run)
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleUpgradeRunStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	writeJSON(w, map[string]bool{"stopping": s.Core.UpgradeRuns.StopRun(id)})
}

// handleUpgradeState returns what is left from earlier runs: a search still
// going, grabs being followed. Read only.
func (s *Server) handleUpgradeState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	st, err := s.Core.Library.UpgradeStateFor(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the upgrade search state")
		return
	}
	if st.Pending == nil {
		st.Pending = []core.UpgradeGrab{}
	}
	// When the next automatic run is due: it moves once a run has started.
	var next *time.Time
	if set, ok, err := s.Core.Library.UpgradeSettingsFor(id); err == nil && ok {
		if sc, err := s.Core.Library.UpgradeScheduleFor(id); err == nil {
			next = core.UpgradeNextAuto(set, sc, time.Now())
		}
	}
	// How many got a better file this turn, from clonarr's own log.
	var upgraded *int
	if st.TurnStarted != nil {
		if n, err := s.Core.Library.UpgradeTurnUpgraded(id, *st.TurnStarted); err == nil {
			upgraded = &n
		}
	}
	writeJSON(w, struct {
		core.UpgradeState
		NextAuto     *time.Time `json:"nextAuto,omitempty"`
		TurnUpgraded *int       `json:"turnUpgraded,omitempty"`
	}{st, next, upgraded})
}

// handleUpgradeHistory returns the Upgrade Search entries of the library
// log, newest first: what was searched, grabbed and imported.
func (s *Server) handleUpgradeHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	events, err := s.Core.Library.ListEvents(id, time.Time{}, core.LibraryEventSearch, core.LibraryEventGrab, core.LibraryEventUpgrade, core.LibraryEventGrabFailed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the library log")
		return
	}
	// Only clonarr's own runs: grabs and upgrades the Arr did on its own
	// are in the log too, from its history.
	out := make([]core.LibraryEvent, 0, len(events))
	for i := len(events) - 1; i >= 0 && len(out) < upgradeHistoryMax; i-- {
		if e := events[i]; e.Source == core.LibrarySourceClonarr && strings.HasPrefix(e.RunID, "upgrade-") {
			out = append(out, e)
		}
	}
	writeJSON(w, out)
}

const upgradeHistoryMax = 500
