package core

// upgrade_run.go: an Upgrade Search run. Searches the next batch through the
// Arr, tags each item once its search has finished, reports what each search
// grabbed (old file against new) and follows earlier grabs until they
// import. A port of run() in riyu963's arr_upgrade_search.py: the same order
// of steps, guards and limits.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"clonarr/internal/arr"
)

// UpgradeWriter is the part of the Arr client a run uses.
type UpgradeWriter interface {
	UpgradeReader
	CreateTag(label string) (*arr.ArrTag, error)
	EditTag(appType string, ids []int, tagID int, add bool) error
	StartSearch(cmd arr.SearchCommand) (*arr.ArrCommand, error)
	GetCommand(id int) (*arr.ArrCommand, error)
	ListHistorySince(since time.Time, eventType string) ([]arr.ArrHistoryRecord, error)
}

// UpgradeTiming sets how a run waits. The defaults are the script's; tests
// shorten them.
type UpgradeTiming struct {
	Poll       time.Duration // between checks on a search
	SearchWait time.Duration // a search still going after this stops the run
	GiveUp     time.Duration // a search left going is waited for this long by later runs
	Follow     time.Duration // a grab is followed this long for its import
	// NoPause skips the pause between searches (tests).
	NoPause bool
}

var defaultUpgradeTiming = UpgradeTiming{
	Poll: 2 * time.Second, SearchWait: 10 * time.Minute, GiveUp: 6 * time.Hour, Follow: 7 * 24 * time.Hour,
}

// UpgradeGiveUpFails is how many runs in a row an item's search can fail
// before it is tagged anyway, so one item cannot keep a turn from ending.
const UpgradeGiveUpFails = 3

// --- State kept between runs ---

// UpgradeFile is a file as it was before a search, to say what a grab
// replaces.
type UpgradeFile struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Release string   `json:"release,omitempty"` // scene name, when the Arr has it
	Quality string   `json:"quality,omitempty"`
	Score   int      `json:"score"`
	CFs     []string `json:"cfs,omitempty"`
	// Scored: the custom formats that gave the score, with their scores.
	Scored []UpgradeCF `json:"scored,omitempty"`
}

// UpgradeCF is a custom format that counts in a release's score: its score
// in the item's quality profile, never 0.
type UpgradeCF struct {
	Name  string `json:"n"`
	Score int    `json:"s"`
}

// UpgradeEpisodeRef ties a Sonarr episode to its file.
type UpgradeEpisodeRef struct {
	ID      int `json:"id"`
	Season  int `json:"s"`
	Episode int `json:"e"`
	FileID  int `json:"f,omitempty"`
}

// UpgradeSnapshot is what an item had before its search.
type UpgradeSnapshot struct {
	// Profile is the item's quality profile id, 0 when not known.
	Profile  int                 `json:"profile,omitempty"`
	Files    []UpgradeFile       `json:"files"`
	Episodes []UpgradeEpisodeRef `json:"episodes,omitempty"`
}

// UpgradeUnfinished is a search a run stopped at while it was still going;
// the next run finishes it.
type UpgradeUnfinished struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Commands []int  `json:"commands"`
	// Sent are the searches of those commands.
	Sent   []UpgradeSearch `json:"sent,omitempty"`
	Since  time.Time       `json:"since"`
	Before UpgradeSnapshot `json:"before"`
	// Left are the item's searches not sent yet (seasons go one at a time).
	Left    []UpgradeSearch `json:"left,omitempty"`
	Seen    []string        `json:"seen,omitempty"`
	Started time.Time       `json:"started"`
}

// Grab statuses.
const (
	UpgradeGrabbed     = "grabbed"
	UpgradeImported    = "imported"
	UpgradeNotImported = "not-imported"
	// UpgradeStuck is shown on a grab still waiting in the queue with a
	// reason; it stays "grabbed" in the state.
	UpgradeStuck = "stuck"
)

// UpgradeGrab is one release a search grabbed, against what it replaces.
type UpgradeGrab struct {
	ItemID     int         `json:"itemId"`
	Title      string      `json:"title"`
	Episodes   string      `json:"episodes,omitempty"` // "S01E01-E03", Sonarr
	Release    string      `json:"release"`
	OldRelease string      `json:"oldRelease,omitempty"`
	OldFiles   []string    `json:"oldFiles,omitempty"`
	OldQuality string      `json:"oldQuality,omitempty"`
	OldScore   *int        `json:"oldScore,omitempty"`
	OldCFs     []string    `json:"oldCfs,omitempty"`
	OldScored  []UpgradeCF `json:"oldScored,omitempty"`
	NewQuality string      `json:"newQuality,omitempty"`
	NewScore   int         `json:"newScore"`
	NewCFs     []string    `json:"newCfs,omitempty"`
	NewScored  []UpgradeCF `json:"newScored,omitempty"`
	Profile    int         `json:"profile,omitempty"`
	Download   string      `json:"download,omitempty"`
	Grabbed    time.Time   `json:"grabbed"`
	// Follow-up.
	Status          string      `json:"status"`
	Why             string      `json:"why,omitempty"`
	ImportedQuality string      `json:"importedQuality,omitempty"`
	ImportedScore   *int        `json:"importedScore,omitempty"`
	ImportedScored  []UpgradeCF `json:"importedScored,omitempty"`
}

// UpgradeDone is what has been searched of an item that is not done yet:
// seasons searched whole, and episodes searched one by one.
type UpgradeDone struct {
	Seasons  []int `json:"seasons,omitempty"`
	Episodes []int `json:"episodes,omitempty"`
}

// add marks searches as done.
func (d UpgradeDone) add(units []UpgradeSearch) UpgradeDone {
	for _, u := range units {
		switch u.Kind {
		case "season":
			d.Seasons = append(d.Seasons, u.Season)
		case "episodes":
			d.Episodes = append(d.Episodes, u.Episodes...)
		}
	}
	return d
}

// has reports whether an episode was searched.
func (d UpgradeDone) has(e UpgradeWantedEpisode) bool {
	return containsInt(d.Seasons, e.Season) || containsInt(d.Episodes, e.ID)
}

// UpgradeState is what a run leaves for the next one.
type UpgradeState struct {
	Searching *UpgradeUnfinished `json:"searching,omitempty"`
	// Begun are the items searched in part: the next batch starts with what
	// is left of them.
	Begun map[int]UpgradeDone `json:"begun,omitempty"`
	// Fails counts, per item id, the runs in a row its search failed.
	Fails   map[int]int   `json:"fails,omitempty"`
	Pending []UpgradeGrab `json:"pending,omitempty"`
	// TurnStarted is when the current turn began: set by the run that
	// starts it, before it searches. Nil until a run has seen it (set at the
	// next run for a turn already going, so that turn counts from then).
	TurnStarted *time.Time `json:"turnStarted,omitempty"`
	// TurnEnded: the last run ended the turn, so the next run starts a new
	// one. Until then the ended turn's start stays, and the imports of its
	// last grabs still count to it.
	TurnEnded bool `json:"turnEnded,omitempty"`
}

// begun is Begun with the search a run stopped at, if some of it is not sent.
func (st UpgradeState) begun() map[int]UpgradeDone {
	out := map[int]UpgradeDone{}
	for id, d := range st.Begun {
		out[id] = d
	}
	if u := st.Searching; u != nil && len(u.Left) > 0 {
		out[u.ID] = out[u.ID].add(u.Sent)
	}
	return out
}

const upgradeStateFile = "upgrade-state.json"

// UpgradeStateFor returns an instance's run state.
func (s *LibraryStore) UpgradeStateFor(instanceID string) (UpgradeState, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return UpgradeState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var st UpgradeState
	if err := libraryReadJSON(filepath.Join(dir, upgradeStateFile), &st); err != nil {
		return UpgradeState{}, err
	}
	if st.Fails == nil {
		st.Fails = map[int]int{}
	}
	return st, nil
}

// SetUpgradeState saves an instance's run state.
func (s *LibraryStore) SetUpgradeState(instanceID string, st UpgradeState) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return libraryWriteJSON(filepath.Join(dir, upgradeStateFile), st)
}

// --- The run ---

// UpgradeRun is one run's progress and outcome.
type UpgradeRun struct {
	ID         string     `json:"id"`
	InstanceID string     `json:"instanceId"`
	AppType    string     `json:"appType"`
	Running    bool       `json:"running"`
	Auto       bool       `json:"auto,omitempty"` // started by the schedule
	Started    time.Time  `json:"started"`
	Finished   *time.Time `json:"finished,omitempty"`
	// Total is how many items the run means to search; Done how many it has.
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Current string `json:"current,omitempty"`
	Step    string `json:"step,omitempty"`
	// Skipped is why the whole run did nothing.
	Skipped string `json:"skipped,omitempty"`
	// Searched are the items searched (names), Grabs what they grabbed.
	Searched []string `json:"searched"`
	// Results is one line per item searched: what it has and what came of
	// the search.
	Results []UpgradeResult `json:"results"`
	Grabs   []UpgradeGrab   `json:"grabs"`
	Failed  []string        `json:"failed"`
	Held    []string        `json:"held"`
	// Follow-up of earlier runs' grabs.
	Imported    []UpgradeGrab `json:"imported"`
	NotImported []UpgradeGrab `json:"notImported"`
	Stuck       []UpgradeGrab `json:"stuck"`
	// FinishedLast names the last run's unfinished search, finished now.
	FinishedLast string `json:"finishedLast,omitempty"`
	// StoppedAt names a search still going after the wait: the run stops
	// there and the next run finishes it.
	StoppedAt string `json:"stoppedAt,omitempty"`
	// Capped is how many of the batch were left because max grabs was hit.
	Capped int `json:"capped,omitempty"`
	// Paused says why an automatic run stopped early: the hours it should
	// not run began.
	Paused string `json:"paused,omitempty"`
	// StartedOver: every item had been searched; the run started a new turn
	// (or ended one: TurnDone).
	StartedOver bool `json:"startedOver,omitempty"`
	TurnDone    bool `json:"turnDone,omitempty"`
	// Pool and Remaining: turn progress after the run.
	Pool      int      `json:"pool"`
	Remaining int      `json:"remaining"`
	Notes     []string `json:"notes,omitempty"`
	// Stopped is set when the run stopped on an error; Cancelled when the
	// user stopped it.
	Stopped   string `json:"stopped,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

func (r *UpgradeRun) copy() *UpgradeRun {
	cp := *r
	cp.Searched = append([]string{}, r.Searched...)
	cp.Results = append([]UpgradeResult{}, r.Results...)
	cp.Grabs = append([]UpgradeGrab{}, r.Grabs...)
	cp.Failed = append([]string{}, r.Failed...)
	cp.Held = append([]string{}, r.Held...)
	cp.Imported = append([]UpgradeGrab{}, r.Imported...)
	cp.NotImported = append([]UpgradeGrab{}, r.NotImported...)
	cp.Stuck = append([]UpgradeGrab{}, r.Stuck...)
	cp.Notes = append([]string{}, r.Notes...)
	return &cp
}

// ErrUpgradeBusy is returned when a run is already going for the instance.
var ErrUpgradeBusy = errors.New("an upgrade search is already running for this instance")

// UpgradeOtherBusyError is returned when a run is going on another
// instance. One search runs at a time on all instances, so the indexers
// behind them are not searched by two at once.
type UpgradeOtherBusyError struct{ InstanceID string }

func (e *UpgradeOtherBusyError) Error() string {
	return "an upgrade search is running on another instance"
}

// UpgradeRunner holds the latest run per instance.
type UpgradeRunner struct {
	mu     sync.Mutex
	runs   map[string]*upgradeRunState
	Timing UpgradeTiming
	now    func() time.Time
	// work is held, per instance, by a run while it goes and by a grab
	// follow-up, so the two never touch the state file at once.
	work map[string]*sync.Mutex
}

type upgradeRunState struct {
	run    *UpgradeRun
	cancel context.CancelFunc
}

// NewUpgradeRunner makes a runner with the script's timings.
func NewUpgradeRunner() *UpgradeRunner {
	return &UpgradeRunner{runs: map[string]*upgradeRunState{}, Timing: defaultUpgradeTiming, now: time.Now, work: map[string]*sync.Mutex{}}
}

// GetRun returns a copy of the instance's latest run, or nil.
func (ur *UpgradeRunner) GetRun(instanceID string) *UpgradeRun {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	if st := ur.runs[instanceID]; st != nil {
		return st.run.copy()
	}
	return nil
}

// StopRun asks a running run to stop. A search the Arr is doing goes on;
// the next run finishes it. Returns false when none runs.
func (ur *UpgradeRunner) StopRun(instanceID string) bool {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	if st := ur.runs[instanceID]; st != nil && st.run.Running {
		st.cancel()
		return true
	}
	return false
}

// UpgradeRunning is a run in progress, in short: what the sidebar shows.
type UpgradeRunning struct {
	InstanceID string `json:"instanceId"`
	AppType    string `json:"appType"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Current    string `json:"current,omitempty"`
}

// Running lists the runs in progress, by instance id.
func (ur *UpgradeRunner) Running() []UpgradeRunning {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	out := []UpgradeRunning{}
	for _, st := range ur.runs {
		if r := st.run; r.Running {
			out = append(out, UpgradeRunning{InstanceID: r.InstanceID, AppType: r.AppType, Done: r.Done, Total: r.Total, Current: r.Current})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InstanceID < out[j].InstanceID })
	return out
}

// RunningElsewhere returns the id of another instance with a run going, or
// "" when there is none.
func (ur *UpgradeRunner) RunningElsewhere(instanceID string) string {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	return ur.runningElsewhere(instanceID)
}

// runningElsewhere is RunningElsewhere; ur.mu must be held.
func (ur *UpgradeRunner) runningElsewhere(instanceID string) string {
	ids := make([]string, 0, len(ur.runs))
	for id, st := range ur.runs {
		if id != instanceID && st.run.Running {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	return ids[0]
}

// Forget drops an instance's run (instance deleted).
func (ur *UpgradeRunner) Forget(instanceID string) {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	if st := ur.runs[instanceID]; st != nil {
		st.cancel()
	}
	delete(ur.runs, instanceID)
	delete(ur.work, instanceID)
}

// FillTurnStart sets, from a plan just read, the start of a turn that
// began before clonarr kept it, so the whole turn counts without waiting
// for the next run. It does nothing while a run or grab follow-up works,
// when the start is known or the turn has ended, when the plan starts a
// new turn, or when the instance has no library folder or is gone.
func (ur *UpgradeRunner) FillTurnStart(instanceID string, plan *UpgradePlan, store *LibraryStore, alive func() bool) error {
	if plan == nil || store == nil || plan.StartsOver || len(plan.Tagged) == 0 {
		return nil
	}
	lk := ur.workLock(instanceID)
	if !lk.TryLock() {
		return nil
	}
	defer lk.Unlock()
	if alive != nil && !alive() {
		return nil
	}
	dir, err := store.instanceDir(instanceID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	st, err := store.UpgradeStateFor(instanceID)
	if err != nil || st.TurnStarted != nil || st.TurnEnded {
		return err
	}
	began, ok, err := store.UpgradeTurnBegan(instanceID, plan.Tagged, plan.NotSearched)
	if err != nil || !ok {
		return err
	}
	began = began.UTC()
	st.TurnStarted = &began
	return store.SetUpgradeState(instanceID, st)
}

// TryExclusive holds the instance against runs and grab follow-ups, for
// work on its library folder such as an identity check. ok is false while
// one of them is working; unlock must be called when ok.
func (ur *UpgradeRunner) TryExclusive(instanceID string) (unlock func(), ok bool) {
	lk := ur.workLock(instanceID)
	if !lk.TryLock() {
		return nil, false
	}
	return lk.Unlock, true
}

func (ur *UpgradeRunner) workLock(instanceID string) *sync.Mutex {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	if ur.work == nil {
		ur.work = map[string]*sync.Mutex{}
	}
	lk := ur.work[instanceID]
	if lk == nil {
		lk = &sync.Mutex{}
		ur.work[instanceID] = lk
	}
	return lk
}

// WaitRuns waits until no run is going, at most d. For shutdown: a run that
// was told to stop still has to save where it got to.
func (ur *UpgradeRunner) WaitRuns(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end) && len(ur.Running()) > 0; {
		time.Sleep(50 * time.Millisecond)
	}
}

func (ur *UpgradeRunner) update(fn func()) {
	ur.mu.Lock()
	defer ur.mu.Unlock()
	fn()
}

// UpgradeRunDeps is what a run needs besides the Arr client.
type UpgradeRunDeps struct {
	Store *LibraryStore
	// Record, if set, receives library log events (searches, grabs, imports).
	Record func([]LibraryEvent)
	// Done, if set, is called when the run ends.
	Done func()
	// Alive, if set, reports whether the instance still exists; once it
	// does not, nothing more is saved (its folder has been removed).
	Alive func() bool
	// Auto marks a run started by the schedule.
	Auto bool
}

// StartRun begins a run in the background. shutdown stops it when clonarr
// shuts down. s must be normalized and valid.
func (ur *UpgradeRunner) StartRun(shutdown context.Context, instanceID, appType string, w UpgradeWriter, s UpgradeSettings, deps UpgradeRunDeps) (*UpgradeRun, error) {
	if appType != "radarr" && appType != "sonarr" {
		return nil, fmt.Errorf("unknown app type %q", appType)
	}
	if deps.Store == nil {
		return nil, errors.New("no library store")
	}
	ur.mu.Lock()
	if st := ur.runs[instanceID]; st != nil && st.run.Running {
		ur.mu.Unlock()
		return nil, ErrUpgradeBusy
	}
	if other := ur.runningElsewhere(instanceID); other != "" {
		ur.mu.Unlock()
		return nil, &UpgradeOtherBusyError{InstanceID: other}
	}
	stopCtx, cancel := context.WithCancel(shutdown)
	run := &UpgradeRun{
		ID: fmt.Sprintf("upgrade-%d", time.Now().UnixNano()), InstanceID: instanceID, AppType: appType,
		Running: true, Started: ur.now().UTC(), Auto: deps.Auto,
		Searched: []string{}, Results: []UpgradeResult{}, Grabs: []UpgradeGrab{}, Failed: []string{}, Held: []string{},
		Imported: []UpgradeGrab{}, NotImported: []UpgradeGrab{}, Stuck: []UpgradeGrab{},
	}
	ur.runs[instanceID] = &upgradeRunState{run: run, cancel: cancel}
	cp := run.copy()
	timing := ur.Timing
	ur.mu.Unlock()

	go func() {
		defer func() {
			if p := recover(); p != nil {
				ur.update(func() { run.Stopped = fmt.Sprintf("the run stopped unexpectedly: %v", p) })
			}
			now := ur.now().UTC()
			ur.update(func() {
				run.Running = false
				run.Finished = &now
				run.Current, run.Step = "", ""
				if stopCtx.Err() != nil && shutdown.Err() == nil && run.Stopped == "" && run.Skipped == "" {
					run.Cancelled = true
				}
			})
			cancel()
			if deps.Alive == nil || deps.Alive() {
				var last UpgradeLast
				ur.update(func() { last = UpgradeLastOf(run) })
				if err := deps.Store.SetUpgradeLast(instanceID, last); err != nil {
					log.Printf("upgrade: could not save the last run of %s: %v", instanceID, err)
				}
			}
			if deps.Done != nil {
				deps.Done()
			}
		}()
		lk := ur.workLock(instanceID)
		lk.Lock()
		defer lk.Unlock()
		r := &upgradeRunner{ur: ur, run: run, appType: appType, w: w, s: s, t: timing, ctx: stopCtx,
			store: deps.Store, record: deps.Record, alive: deps.Alive, instanceID: instanceID, now: ur.now}
		if err := r.do(); err != nil {
			ur.update(func() { run.Stopped = err.Error() })
		}
	}()
	return cp, nil
}

// upgradeRunner does one run.
type upgradeRunner struct {
	ur         *UpgradeRunner
	run        *UpgradeRun
	appType    string
	w          UpgradeWriter
	s          UpgradeSettings
	t          UpgradeTiming
	ctx        context.Context
	store      *LibraryStore
	record     func([]LibraryEvent)
	alive      func() bool
	instanceID string
	now        func() time.Time
	state      UpgradeState
	tagID      int
	// sentAt is when the search being handled was sent; its log entry
	// carries it, so it comes before the grabs made while it ran.
	sentAt time.Time
	// searchWhat is what the search being handled asked for, in words.
	searchWhat string
	// resumed: the search being handled was sent by an earlier run. Its
	// log entry keeps that time; this run's list shows when it finished.
	resumed bool
	// cfScores is profile id -> custom format id -> score, read once.
	cfScores map[int]map[int]int
	cfRead   bool
	// lastEnded is when the last command seen to end ended, by the Arr's clock.
	lastEnded time.Time
	// lastCmd is the highest command id the Arr has shown.
	lastCmd int
	// skipID is an item this run already counted as failed.
	skipID int
}

// scored lists the custom formats that count in a score under a quality
// profile, highest first. Nil when the profile is not known or the
// profiles could not be read: the score itself is still right.
func (r *upgradeRunner) scored(profile int, cfs []arr.ArrCFRef) []UpgradeCF {
	if profile == 0 || len(cfs) == 0 {
		return nil
	}
	if !r.cfRead {
		r.cfRead = true
		if ps, err := r.w.ListProfiles(); err == nil {
			r.cfScores = map[int]map[int]int{}
			for _, p := range ps {
				m := map[int]int{}
				for _, fi := range p.FormatItems {
					m[fi.Format] = fi.Score
				}
				r.cfScores[p.ID] = m
			}
		}
	}
	scores, ok := r.cfScores[profile]
	if !ok {
		return nil
	}
	var out []UpgradeCF
	for _, c := range cfs {
		if s := scores[c.ID]; s != 0 {
			out = append(out, UpgradeCF{Name: c.Name, Score: s})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (r *upgradeRunner) say(step string) { r.ur.update(func() { r.run.Step = step }) }

func (r *upgradeRunner) save() error {
	if r.alive != nil && !r.alive() {
		return nil
	}
	if err := r.store.SetUpgradeState(r.instanceID, r.state); err != nil {
		return fmt.Errorf("could not save the upgrade search state: %w", err)
	}
	return nil
}

func (r *upgradeRunner) log(events ...LibraryEvent) {
	if r.record == nil || len(events) == 0 {
		return
	}
	for i := range events {
		events[i].Source = LibrarySourceClonarr
		events[i].RunID = r.run.ID
		if events[i].Time.IsZero() {
			events[i].Time = r.now().UTC()
		}
	}
	r.record(events)
}

func (r *upgradeRunner) do() error {
	st, err := r.store.UpgradeStateFor(r.instanceID)
	if err != nil {
		return err
	}
	r.state = st

	// 1. What became of earlier runs' grabs.
	r.say("Checking earlier grabs")
	if err := r.follow(); err != nil {
		r.ur.update(func() {
			r.run.Notes = append(r.run.Notes, "Could not check whether earlier grabs imported: "+err.Error())
		})
	}

	// 2. A search the last run stopped at, still going then.
	if r.state.Searching != nil {
		skip, err := r.finishLast()
		if err != nil {
			return err
		}
		if skip {
			return nil
		}
	}

	if r.ctx.Err() != nil {
		return nil
	}

	// 3. The Arr busy with other searches: next time.
	r.say("Reading the instance")
	if busy, err := r.busy(); err != nil || busy {
		return err
	}

	// 4. The batch.
	plan, err := upgradePlanWithin(r.w, r.appType, r.s, r.now().UTC(), r.state, upgradeRunReadBudget, nil)
	if err != nil {
		return err
	}
	if plan.Skipped != "" {
		r.ur.update(func() { r.run.Skipped = plan.Skipped })
		return nil
	}
	if r.ctx.Err() != nil {
		return nil
	}
	// No longer ones to search (unmonitored, tagged, changed settings).
	for id := range r.state.Begun {
		if !containsInt(plan.Begun, id) && !containsInt(plan.BegunDone, id) {
			delete(r.state.Begun, id)
			if err := r.save(); err != nil {
				return err
			}
		}
	}
	if plan.MakesIgnoreTag {
		if _, err := r.w.CreateTag(r.s.IgnoreTag); err != nil {
			return fmt.Errorf("could not make the ignore tag %q: %w", r.s.IgnoreTag, err)
		}
		r.ur.update(func() {
			r.run.Notes = append(r.run.Notes, "Made the ignore tag "+r.s.IgnoreTag+" (nothing has it yet).")
		})
	}
	r.tagID = plan.SearchTagID
	if plan.MakesSearchTag {
		tag, err := r.w.CreateTag(r.s.SearchTag)
		if err != nil {
			return fmt.Errorf("could not make the search tag %q: %w", r.s.SearchTag, err)
		}
		r.tagID = tag.ID
		r.ur.update(func() { r.run.Notes = append(r.run.Notes, "Made the search tag "+r.s.SearchTag+".") })
	}
	// Everything still wanted of these was searched: they only lack the tag.
	if len(plan.BegunDone) > 0 {
		if err := r.w.EditTag(r.appType, plan.BegunDone, r.tagID, true); err != nil {
			return fmt.Errorf("could not tag what was searched: %w", err)
		}
		for _, id := range plan.BegunDone {
			delete(r.state.Begun, id)
			delete(r.state.Fails, id)
		}
		if err := r.save(); err != nil {
			return err
		}
	}
	untagged := plan.Untagged
	// A new turn starts here: saved before the tag comes off, so a failed
	// save leaves the tags and the old start as they were.
	if plan.StartsOver || r.state.TurnEnded || r.state.TurnStarted == nil {
		t := r.now().UTC()
		// A turn going since before its start was kept: from its searches.
		if !plan.StartsOver && !r.state.TurnEnded {
			if began, ok, err := r.store.UpgradeTurnBegan(r.instanceID, plan.Tagged, plan.NotSearched); err == nil && ok {
				t = began.UTC()
			}
		}
		r.state.TurnStarted = &t
		r.state.TurnEnded = false
		if err := r.save(); err != nil {
			return err
		}
	}
	if plan.StartsOver {
		r.say("Starting a new turn")
		if err := r.w.EditTag(r.appType, plan.PoolIDs, r.tagID, false); err != nil {
			return fmt.Errorf("could not take the %s tag off to start a new turn: %w", r.s.SearchTag, err)
		}
		untagged = plan.Pool
		r.ur.update(func() { r.run.StartedOver = true })
	}
	r.ur.update(func() { r.run.Total, r.run.Pool, r.run.Remaining = plan.Searching, plan.Pool, untagged })

	tagged, problems, started := 0, 0, 0
	stopped := false
	for _, b := range plan.Batch {
		name := upgradeName(b.Title, b.Year)
		if b.Held != "" {
			r.ur.update(func() { r.run.Held = append(r.run.Held, name+": "+b.Held) })
			continue
		}
		if b.NoSeason {
			if r.ctx.Err() != nil {
				break
			}
			tag, err := r.searchTag()
			if err == nil {
				err = r.w.EditTag(r.appType, []int{b.ID}, tag, true)
			}
			why := "no season passes the season threshold; tagged without a search"
			if err != nil {
				why = "no season passes the season threshold, and it could not be tagged (" + err.Error() + ")"
			} else {
				delete(r.state.Begun, b.ID)
				delete(r.state.Fails, b.ID)
				if err := r.save(); err != nil {
					return err
				}
				tagged++
			}
			r.ur.update(func() {
				r.run.Notes = append(r.run.Notes, name+": "+why+".")
				r.run.Remaining = max(untagged-tagged, 0)
			})
			continue
		}
		if b.ID == r.skipID {
			plan.Searching--
			r.ur.update(func() { r.run.Total = plan.Searching })
			continue
		}
		if r.s.MaxGrabs > 0 && r.grabbedItems() >= r.s.MaxGrabs {
			left := plan.Searching - started
			r.ur.update(func() { r.run.Capped = left })
			break
		}
		if r.ctx.Err() != nil {
			break
		}
		if started > 0 && !r.t.NoPause && !r.sleep(time.Duration(r.s.DelaySeconds)*time.Second) {
			break
		}
		if r.run.Auto && UpgradeInQuiet(r.s, r.now(), time.Local) {
			left := plan.Searching - started
			r.ur.update(func() {
				r.run.Paused = fmt.Sprintf("Stopped: automatic runs pause from %s to %s. %d left for the next run.", r.s.QuietFrom, r.s.QuietTo, left)
				r.run.Notes = append(r.run.Notes, r.run.Paused)
			})
			break
		}
		started++
		r.ur.update(func() { r.run.Current = name })
		outcome, err := r.searchItem(b, name)
		if errors.Is(err, errUpgradeStopping) {
			break
		}
		if errors.Is(err, errUpgradeUnclear) {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err != nil && outcome == "stopped" {
			return err // sent, and left for the next run
		}
		if err != nil {
			problems++
			why := name + ": " + err.Error()
			// The Arr answers, so it is this item: it counts as failed, so
			// the turn can end without it.
			if _, aerr := r.w.ListCommands(); aerr == nil {
				var gaveUp bool
				if why, gaveUp, err = r.failed(b.ID, why); err != nil {
					return err
				}
				if gaveUp {
					tagged++
				}
			}
			searched := 0
			r.ur.update(func() {
				r.run.Done++
				r.run.Remaining = max(untagged-tagged, 0)
				r.run.Failed = append(r.run.Failed, why)
				searched = len(r.run.Searched)
			})
			if problems >= 3 && searched == 0 {
				return errors.New("stopped after 3 searches that could not be done")
			}
			continue
		}
		switch outcome {
		case "tagged":
			tagged++
		case "stopped":
			stopped = true
		}
		r.ur.update(func() {
			r.run.Done++
			r.run.Remaining = max(untagged-tagged, 0)
		})
		if stopped {
			break
		}
	}

	// 5. The run that searches the last untagged item ends the turn.
	remaining := untagged - tagged
	if remaining < 0 {
		remaining = 0
	}
	r.ur.update(func() { r.run.Remaining = remaining })
	if plan.Pool > 0 && remaining == 0 && !stopped && r.ctx.Err() == nil {
		r.say("Ending the turn")
		if err := r.w.EditTag(r.appType, plan.PoolIDs, r.tagID, false); err != nil {
			r.ur.update(func() {
				r.run.Notes = append(r.run.Notes, "Could not take the "+r.s.SearchTag+" tag off them all ("+err.Error()+"); the next run does.")
			})
		} else {
			r.ur.update(func() { r.run.TurnDone = true })
			// The next run starts the next turn; this run's grabs still
			// count to this one.
			r.state.TurnEnded = true
			if err := r.save(); err != nil {
				return err
			}
		}
	}
	return nil
}

// busy reports, and notes on the run, that the Arr has enough searches going.
func (r *upgradeRunner) busy() (bool, error) {
	cmds, err := r.w.ListCommands()
	if err != nil {
		return false, err
	}
	n := 0
	for _, c := range cmds {
		r.lastCmd = max(r.lastCmd, c.ID)
		if upgradeSearchCommands[c.Name] && (c.Status == "queued" || c.Status == "started") {
			n++
		}
	}
	if n < UpgradeMaxBusy {
		return false, nil
	}
	r.ur.update(func() {
		r.run.Skipped = fmt.Sprintf("the Arr already has %d searches queued or running; the next run searches", n)
	})
	return true, nil
}

// grabbedItems is how many searches this run grabbed something (max grabs
// counts searches, as the script's --max-add does).
func (r *upgradeRunner) grabbedItems() int {
	n := 0
	seen := map[int]bool{}
	r.ur.update(func() {
		for _, g := range r.run.Grabs {
			if !seen[g.ItemID] {
				seen[g.ItemID] = true
				n++
			}
		}
	})
	return n
}

func (r *upgradeRunner) sleep(d time.Duration) bool {
	if d <= 0 {
		return r.ctx.Err() == nil
	}
	select {
	case <-r.ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// searchItem searches one item: "tagged" when its search finished and it
// got the tag, "failed" when the Arr said the search failed, "stopped" when
// it is still going (the run stops there).
func (r *upgradeRunner) searchItem(b UpgradePlanItem, name string) (string, error) {
	r.say("Reading the files")
	before, err := r.snapshot(b.ID, b.Profile)
	if err != nil {
		return "", err
	}
	// Stopped while the files were read: nothing has been sent yet.
	if r.ctx.Err() != nil {
		return "", errUpgradeStopping
	}
	r.say("Searching")
	// Grabs are read from when the search was sent: the Arr's own queued
	// time when it gives one (its history uses its clock), else ours from
	// before sending, less 2 s for rounding, as the script does.
	sent := r.now().UTC()
	r.sentAt, r.resumed = sent, false
	r.searchWhat = strings.Join(b.Searches, ", ")
	u := &UpgradeUnfinished{ID: b.ID, Title: name, Before: before, Since: upgradeSince(sent, nil), Left: b.Units}
	status, err := r.send(u)
	if err != nil && len(u.Commands) == 0 {
		return "", err
	}
	// From here the search has been sent: an error leaves it for the next
	// run to finish, rather than going on to the next search while this
	// one may still be running in the Arr.
	if err != nil {
		return r.leaveUnfinished(u, err)
	}
	r.say("Reading the grabs")
	grabs, err := r.grabs(u)
	if err != nil {
		return r.leaveUnfinished(u, err)
	}
	return r.settle(u, status, grabs)
}

// send sends the searches left, one at a time, each waited for, as Sonarr's
// own series search does, rather than all at once against the indexers. Each
// is saved as soon as it is sent, so a clonarr that is killed still knows of
// it. One that does not complete ends it there: its status is returned, and
// the rest stay in u.Left.
func (r *upgradeRunner) send(u *UpgradeUnfinished) (string, error) {
	for len(u.Left) > 0 {
		if len(u.Commands) > 0 && r.ctx.Err() != nil {
			return "cancelled-wait", nil
		}
		r.say("Searching")
		u.Started = r.now().UTC()
		c, err := r.start(upgradeCommands(u.ID, u.Left[:1])[0])
		if err != nil {
			return "", err
		}
		r.lastCmd = max(r.lastCmd, c.ID)
		if len(u.Commands) == 0 && !c.Queued.IsZero() {
			u.Since = upgradeSince(c.Queued, nil)
		}
		u.Commands = append(u.Commands, c.ID)
		u.Sent = append(u.Sent, u.Left[0])
		u.Left = u.Left[1:]
		r.state.Searching = u
		if err := r.save(); err != nil {
			return "", err
		}
		if st, err := r.wait([]int{c.ID}, r.t.SearchWait); err != nil || st != "completed" {
			return st, err
		}
	}
	return "completed", nil
}

// errUpgradeUnclear: the Arr may or may not have taken a search.
var errUpgradeUnclear = errors.New("no clear answer from the Arr when the search was sent")

// sameSearch reports whether a command the Arr lists is the search sent.
func sameSearch(sent arr.SearchCommand, c arr.ArrCommand) bool {
	if c.Name != sent["name"] {
		return false
	}
	for k, v := range sent {
		if k == "name" {
			continue
		}
		// As JSON, so the numbers read from the Arr compare with ours.
		want, _ := json.Marshal(v)
		got, _ := json.Marshal(c.Body[k])
		if string(got) != string(want) {
			return false
		}
	}
	return true
}

// start sends one search. When the answer says neither yes nor no, the Arr
// is asked for its commands: a search it did take is followed like any other.
func (r *upgradeRunner) start(cmd arr.SearchCommand) (*arr.ArrCommand, error) {
	c, err := r.w.StartSearch(cmd)
	if err == nil || errors.Is(err, arr.ErrRefused) || errors.Is(err, arr.ErrNotFound) {
		return c, err
	}
	cmds, lerr := r.w.ListCommands()
	if lerr != nil {
		return nil, fmt.Errorf("%w: %v", errUpgradeUnclear, err)
	}
	var taken []arr.ArrCommand
	for _, x := range cmds {
		if x.ID > r.lastCmd && sameSearch(cmd, x) {
			taken = append(taken, x)
		}
	}
	switch len(taken) {
	case 0:
		return nil, err
	case 1:
		return &taken[0], nil
	}
	return nil, fmt.Errorf("%w: %v", errUpgradeUnclear, err)
}

// settle ends a sent search by how it went: tagged when all of it finished,
// left for the next run when it is still going, else counted as failed.
func (r *upgradeRunner) settle(u *UpgradeUnfinished, status string, grabs []UpgradeGrab) (string, error) {
	r.took(grabs)
	all := seenGrabs(u.Seen, grabs)
	for _, g := range grabs {
		u.Seen = append(u.Seen, g.Release)
	}
	switch status {
	case "completed":
		tag, err := r.searchTag()
		if err == nil {
			err = r.w.EditTag(r.appType, []int{u.ID}, tag, true)
		}
		if err != nil {
			return r.leaveUnfinished(u, err)
		}
		delete(r.state.Fails, u.ID)
		delete(r.state.Begun, u.ID)
		r.state.Searching = nil
		r.ur.update(func() { r.run.Searched = append(r.run.Searched, u.Title) })
		r.result(u.ID, u.Title, u.Before, all, "")
		return "tagged", r.save()
	case "timeout", "cancelled-wait":
		r.state.Searching = u
		r.ur.update(func() { r.run.StoppedAt = u.Title })
		r.result(u.ID, u.Title, u.Before, all, "still being searched when the run stopped; the next run finishes it")
		return "stopped", r.save()
	}
	tag, err := r.searchTag()
	if err != nil {
		return r.leaveUnfinished(u, err)
	}
	r.tagID = tag
	// They go one at a time, so only the last one sent failed: the next run
	// goes on from there.
	if n := len(u.Sent) - 1; n > 0 {
		if r.state.Begun == nil {
			r.state.Begun = map[int]UpgradeDone{}
		}
		r.state.Begun[u.ID] = r.state.Begun[u.ID].add(u.Sent[:n])
	}
	r.state.Searching = nil
	why, tagged, err := r.failed(u.ID, u.Title+": the search ended "+status)
	r.ur.update(func() { r.run.Failed = append(r.run.Failed, why) })
	r.result(u.ID, u.Title, u.Before, all, "the search ended "+status)
	if err != nil {
		return "stopped", err
	}
	if tagged {
		return "tagged", nil
	}
	return "failed", nil
}

// Result outcomes.
const (
	UpgradeResultNothing = "nothing"  // searched, no upgrade found
	UpgradeResultGrabbed = "grabbed"  // searched, something grabbed
	UpgradeResultNotDone = "not-done" // failed, or left for the next run
)

// UpgradeResult is what one search came to, against what the item had.
type UpgradeResult struct {
	ItemID  int    `json:"itemId"`
	Title   string `json:"title"`
	Outcome string `json:"outcome"`
	Note    string `json:"note,omitempty"`
	// What it had before the search: the lowest-scoring file's quality,
	// score and release, and how many files.
	Quality string `json:"quality,omitempty"`
	Score   *int   `json:"score,omitempty"`
	Release string `json:"release,omitempty"`
	Files   int    `json:"files"`
	Grabs   int    `json:"grabs"`
	// At is when the search finished (or stopped).
	At time.Time `json:"at"`
}

// result records what a search came to, on the run and in the library log.
// note is "" for a search that finished.
func (r *upgradeRunner) result(id int, name string, before UpgradeSnapshot, grabs []UpgradeGrab, note string) {
	var had UpgradeGrab
	describeOld(&had, before.Files)
	at, what, resumed := r.sentAt, r.searchWhat, r.resumed
	r.sentAt, r.searchWhat, r.resumed = time.Time{}, "", false
	if at.IsZero() {
		at = r.now().UTC()
	}
	shown := at
	if resumed {
		shown = r.now().UTC()
	}
	res := UpgradeResult{ItemID: id, Title: name, Quality: had.OldQuality, Score: had.OldScore,
		Release: had.OldRelease, Files: len(before.Files), Grabs: len(grabs), At: shown}
	switch {
	case note != "":
		res.Outcome, res.Note = UpgradeResultNotDone, note
	case len(grabs) > 0:
		res.Outcome = UpgradeResultGrabbed
		if len(grabs) == 1 {
			res.Note = "grabbed " + grabs[0].Release
		} else {
			res.Note = fmt.Sprintf("grabbed %d releases", len(grabs))
		}
	default:
		res.Outcome, res.Note = UpgradeResultNothing, "no upgrade found"
	}
	if res.Files == 0 && res.Outcome == UpgradeResultNothing {
		res.Note = "nothing found"
	}
	r.ur.update(func() { r.run.Results = append(r.run.Results, res) })
	r.log(LibraryEvent{Time: at, Kind: LibraryEventSearch, Item: id, Title: name, From: res.Release,
		OldQuality: res.Quality, OldScore: res.Score, OldCFs: had.OldScored, OldFiles: res.Files, Searched: what, Note: res.Note})
}

// errUpgradeStopping: the run was stopped before the next search was sent.
var errUpgradeStopping = errors.New("stopping")

// upgradeSince is the time grabs are read from: the earliest queued time the
// Arr gave, else the local time from before sending; less 2 s.
func upgradeSince(sent time.Time, queued []time.Time) time.Time {
	since := sent
	if len(queued) > 0 {
		since = queued[0]
		for _, q := range queued[1:] {
			if q.Before(since) {
				since = q
			}
		}
	}
	return since.Truncate(time.Second).Add(-2 * time.Second)
}

// leaveUnfinished stores a sent search that could not be seen through (an
// error reading or tagging) for the next run to finish, and stops the run.
func (r *upgradeRunner) leaveUnfinished(u *UpgradeUnfinished, cause error) (string, error) {
	r.state.Searching = u
	r.ur.update(func() {
		r.run.StoppedAt = u.Title
		r.run.Failed = append(r.run.Failed, u.Title+": "+cause.Error()+" (the next run finishes this search)")
	})
	r.result(u.ID, u.Title, u.Before, seenGrabs(u.Seen, nil), "could not be followed to the end ("+cause.Error()+"); the next run finishes it")
	return "stopped", r.save()
}

// failed counts a search that failed, why being what went wrong; after
// UpgradeGiveUpFails runs in a row the item is tagged anyway, so the turn can
// end. Returns why with the count, and whether it was tagged.
func (r *upgradeRunner) failed(id int, why string) (string, bool, error) {
	r.state.Fails[id]++
	r.skipID = id
	tagged := false
	if r.state.Fails[id] >= UpgradeGiveUpFails {
		if err := r.w.EditTag(r.appType, []int{id}, r.tagID, true); err != nil {
			why += fmt.Sprintf(" (could not tag it after %d failed runs: %v)", UpgradeGiveUpFails, err)
		} else {
			delete(r.state.Fails, id)
			delete(r.state.Begun, id)
			tagged = true
			why += fmt.Sprintf(" (%d runs in a row: tagged anyway so the turn can end; searched again next turn)", UpgradeGiveUpFails)
		}
	} else {
		why += fmt.Sprintf(" (%d of %d runs in a row)", r.state.Fails[id], UpgradeGiveUpFails)
	}
	return why, tagged, r.save()
}

// wait waits for the commands, up to limit: "completed" when all have,
// else how one ended ("failed", ...), "timeout" while one is still going,
// or "cancelled-wait" when the user stopped the run during the wait (the
// search goes on in the Arr). A command the Arr no longer has counts as
// completed.
func (r *upgradeRunner) wait(ids []int, limit time.Duration) (string, error) {
	start := time.Now()
	ended := map[int]string{}
	for {
		for _, id := range ids {
			if _, ok := ended[id]; ok {
				continue
			}
			c, err := r.w.GetCommand(id)
			if err != nil {
				if errors.Is(err, arr.ErrNotFound) || strings.Contains(err.Error(), "HTTP 404") {
					ended[id] = "completed"
					continue
				}
				return "", err
			}
			if c.Finished() {
				ended[id] = c.Status
				if c.Ended != nil && c.Ended.After(r.lastEnded) {
					r.lastEnded = *c.Ended
				}
			} else if c.Message != "" {
				// What the Arr says it is doing, e.g. which season it is on.
				r.say(upgradeArrName(r.appType) + ": " + upgradeShort(c.Message, 160))
			}
		}
		if len(ended) == len(ids) {
			for _, id := range ids {
				if ended[id] != "completed" {
					return ended[id], nil
				}
			}
			return "completed", nil
		}
		if limit <= 0 || time.Since(start) >= limit {
			return "timeout", nil
		}
		select {
		case <-r.ctx.Done():
			return "cancelled-wait", nil
		case <-time.After(r.t.Poll):
		}
	}
}

// finishLast handles the search the last run stopped at. Returns true when
// the run should be skipped (it is still going).
func (r *upgradeRunner) finishLast() (bool, error) {
	u := r.state.Searching
	r.say("Checking the last run's search")
	r.lastEnded = time.Time{}
	status, err := r.wait(u.Commands, 0)
	if err != nil {
		return false, err
	}
	if status == "timeout" && r.now().Sub(u.Started) < r.t.GiveUp {
		r.ur.update(func() {
			r.run.Skipped = "the last run's search of " + u.Title + " is still going; the next run searches once it has finished"
		})
		return true, nil
	}
	items, err := r.itemIDs()
	if err != nil {
		return false, err
	}
	if !items[u.ID] {
		r.state.Searching = nil
		r.ur.update(func() { r.run.Notes = append(r.run.Notes, u.Title+" is no longer in the Arr; its search is let go.") })
		return false, r.save()
	}
	if status == "timeout" {
		status = "completed" // given up on: what it grabbed counts
		r.lastEnded = time.Time{}
	}
	r.sentAt, r.searchWhat, r.resumed = u.Since, "", true
	grabs, err := r.grabs(u)
	if err != nil {
		return false, err
	}
	if status == "completed" && len(u.Left) > 0 {
		// The rest goes first in this run's batch, if it is still one to search.
		r.took(grabs)
		r.state.Begun = r.state.begun()
		r.state.Searching = nil
		r.result(u.ID, u.Title, u.Before, seenGrabs(u.Seen, grabs), "searched in part when the last run stopped; the rest goes first in the next search")
		return false, r.save()
	}
	outcome, err := r.settle(u, status, grabs)
	if outcome == "tagged" && status == "completed" {
		r.ur.update(func() { r.run.FinishedLast = u.Title })
	}
	return outcome == "stopped", err
}

// seenGrabs puts the releases an earlier run already reported for a search
// before the ones read now, so the search's result counts them all.
func seenGrabs(seen []string, now []UpgradeGrab) []UpgradeGrab {
	out := make([]UpgradeGrab, 0, len(seen)+len(now))
	for _, rel := range seen {
		out = append(out, UpgradeGrab{Release: rel})
	}
	return append(out, now...)
}

// searchTag returns the search tag's id, making it when missing.
func (r *upgradeRunner) searchTag() (int, error) {
	if r.tagID != 0 {
		return r.tagID, nil
	}
	tags, err := r.w.ListTags()
	if err != nil {
		return 0, err
	}
	for _, t := range tags {
		if strings.EqualFold(t.Label, r.s.SearchTag) {
			r.tagID = t.ID
			return t.ID, nil
		}
	}
	t, err := r.w.CreateTag(r.s.SearchTag)
	if err != nil {
		return 0, err
	}
	r.tagID = t.ID
	return t.ID, nil
}

func (r *upgradeRunner) itemIDs() (map[int]bool, error) {
	out := map[int]bool{}
	if r.appType == "radarr" {
		ms, err := r.w.ListMovies()
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			out[m.ID] = true
		}
		return out, nil
	}
	ss, err := r.w.ListSeries()
	if err != nil {
		return nil, err
	}
	for _, s := range ss {
		out[s.ID] = true
	}
	return out, nil
}

// snapshot reads what an item has before its search.
func (r *upgradeRunner) snapshot(id, profile int) (UpgradeSnapshot, error) {
	snap := UpgradeSnapshot{Profile: profile}
	if r.appType == "radarr" {
		files, err := r.w.ListMovieFiles([]int{id})
		if err != nil {
			return snap, err
		}
		for _, f := range files {
			snap.Files = append(snap.Files, UpgradeFile{ID: f.ID, Name: path.Base(f.RelativePath), Release: f.SceneName,
				Quality: qualityName(f.Quality), Score: f.CustomFormatScore, CFs: cfNames(f.CustomFormats),
				Scored: r.scored(profile, f.CustomFormats)})
		}
		return snap, nil
	}
	files, err := r.w.ListEpisodeFiles(id)
	if err != nil {
		return snap, err
	}
	for _, f := range files {
		snap.Files = append(snap.Files, UpgradeFile{ID: f.ID, Name: path.Base(f.RelativePath), Release: f.SceneName,
			Quality: qualityName(f.Quality), Score: f.CustomFormatScore, CFs: cfNames(f.CustomFormats),
			Scored: r.scored(profile, f.CustomFormats)})
	}
	eps, err := r.w.ListEpisodes(id)
	if err != nil {
		return snap, err
	}
	for _, e := range eps {
		snap.Episodes = append(snap.Episodes, UpgradeEpisodeRef{ID: e.ID, Season: e.SeasonNumber, Episode: e.EpisodeNumber, FileID: e.EpisodeFileID})
	}
	return snap, nil
}

// upgradeNotSearch are the Arr's names for grabs that no search of ours made.
var upgradeNotSearch = map[string]bool{"rss": true, "releasepush": true, "interactivesearch": true}

// grabs reads what a search grabbed, leaving out releases already reported
// (u.Seen), each against the files it replaces. Grabs from RSS, pushes and
// picks by hand are left out, and what came after the search ended.
// A Sonarr season pack is one grab record per episode: grouped by release.
func (r *upgradeRunner) grabs(u *UpgradeUnfinished) ([]UpgradeGrab, error) {
	id, name, before := u.ID, u.Title, u.Before
	hist, err := r.w.ListHistorySince(u.Since, arr.HistoryGrabbed)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, s := range u.Seen {
		skip[s] = true
	}
	byRelease := map[string][]arr.ArrHistoryRecord{}
	var order []string
	for _, h := range hist {
		if h.EventType != arr.HistoryGrabbed {
			continue
		}
		mine := h.MovieID == id
		if r.appType == "sonarr" {
			mine = h.SeriesID == id
		}
		rel := h.SourceTitle
		if rel == "" {
			rel = "?"
		}
		if !mine || skip[rel] || upgradeNotSearch[strings.ToLower(h.Data["releaseSource"])] {
			continue
		}
		// Only for a search left by an earlier run: hours may have passed.
		if r.resumed && !r.lastEnded.IsZero() && h.Date.After(r.lastEnded.Add(5*time.Second)) {
			continue
		}
		if _, ok := byRelease[rel]; !ok {
			order = append(order, rel)
		}
		byRelease[rel] = append(byRelease[rel], h)
	}
	files := map[int]UpgradeFile{}
	for _, f := range before.Files {
		files[f.ID] = f
	}
	eps := map[int]UpgradeEpisodeRef{}
	for _, e := range before.Episodes {
		eps[e.ID] = e
	}
	var out []UpgradeGrab
	for _, rel := range order {
		hs := byRelease[rel]
		g := hs[0]
		var old []UpgradeFile
		var mine []UpgradeEpisodeRef
		if r.appType == "radarr" {
			old = before.Files
		} else {
			seenFile := map[int]bool{}
			for _, h := range hs {
				e, ok := eps[h.EpisodeID]
				if !ok {
					continue
				}
				mine = append(mine, e)
				if f, ok := files[e.FileID]; ok && e.FileID != 0 && !seenFile[e.FileID] {
					seenFile[e.FileID] = true
					old = append(old, f)
				}
			}
		}
		grab := UpgradeGrab{ItemID: id, Title: name, Release: rel, Episodes: episodesText(mine),
			NewQuality: qualityName(g.Quality), NewScore: g.CustomFormatScore, NewCFs: cfNames(g.CustomFormats),
			NewScored: r.scored(before.Profile, g.CustomFormats), Profile: before.Profile,
			Download: g.DownloadID, Grabbed: g.Date, Status: UpgradeGrabbed}
		describeOld(&grab, old)
		out = append(out, grab)
	}
	return out, nil
}

// describeOld fills what a grab replaces: the lowest-scoring file's quality
// and score (one file for a movie or an episode), all file names, and the
// release they came from when there is one.
func describeOld(g *UpgradeGrab, old []UpgradeFile) {
	if len(old) == 0 {
		return
	}
	worst := old[0]
	cfs := map[string]bool{}
	for _, f := range old {
		g.OldFiles = append(g.OldFiles, f.Name)
		if f.Score < worst.Score {
			worst = f
		}
		for _, c := range f.CFs {
			cfs[c] = true
		}
	}
	sort.Strings(g.OldFiles)
	score := worst.Score
	g.OldScore = &score
	g.OldQuality = worst.Quality
	g.OldScored = worst.Scored
	g.OldRelease = worst.Release
	if g.OldRelease == "" {
		g.OldRelease = worst.Name
	}
	for c := range cfs {
		g.OldCFs = append(g.OldCFs, c)
	}
	sort.Strings(g.OldCFs)
}

// took reports a search's grabs and keeps the ones with a download id to
// follow on later runs.
func (r *upgradeRunner) took(grabs []UpgradeGrab) {
	if len(grabs) == 0 {
		return
	}
	var events []LibraryEvent
	for _, g := range grabs {
		if g.Download != "" && !r.following(g.Download) {
			r.state.Pending = append(r.state.Pending, g)
		}
		ns := g.NewScore
		events = append(events, LibraryEvent{Time: g.Grabbed.UTC(), Kind: LibraryEventGrab, Item: g.ItemID, Title: g.Title,
			From: g.OldRelease, To: g.Release, OldQuality: g.OldQuality, NewQuality: g.NewQuality,
			OldScore: g.OldScore, NewScore: &ns, OldCFs: g.OldScored, NewCFs: g.NewScored, Download: g.Download, OldFiles: len(g.OldFiles),
			Note: g.Episodes, Key: "grab:" + upgradeKeyPart(g.Download, r.run.ID) + ":" + g.Release})
	}
	r.ur.update(func() { r.run.Grabs = append(r.run.Grabs, grabs...) })
	r.log(events...)
}

// following reports whether a download is already being followed.
func (r *upgradeRunner) following(download string) bool {
	for _, p := range r.state.Pending {
		if p.Download == download {
			return true
		}
	}
	return false
}

// follow checks earlier runs' grabs: imported, failed, stuck in the queue,
// or let go after the follow time.
func (r *upgradeRunner) follow() error {
	if len(r.state.Pending) == 0 {
		return nil
	}
	since := r.state.Pending[0].Grabbed
	for _, p := range r.state.Pending {
		if p.Grabbed.Before(since) {
			since = p.Grabbed
		}
	}
	since = since.Add(-time.Minute)
	found := map[string]map[string]arr.ArrHistoryRecord{}
	for _, ev := range []string{arr.HistoryImported, arr.HistoryDownloadFailed} {
		hist, err := r.w.ListHistorySince(since, ev)
		if err != nil {
			return err
		}
		found[ev] = map[string]arr.ArrHistoryRecord{}
		for _, h := range hist {
			if h.EventType == ev && h.DownloadID != "" {
				if _, ok := found[ev][h.DownloadID]; !ok {
					found[ev][h.DownloadID] = h
				}
			}
		}
	}
	var still, imported, notImported, stuck []UpgradeGrab
	var events []LibraryEvent
	now := r.now()
	for _, p := range r.state.Pending {
		if h, ok := found[arr.HistoryImported][p.Download]; ok {
			p.Status = UpgradeImported
			p.ImportedQuality = qualityName(h.Quality)
			sc := h.CustomFormatScore
			p.ImportedScore = &sc
			p.ImportedScored = r.scored(p.Profile, h.CustomFormats)
			imported = append(imported, p)
			events = append(events, LibraryEvent{Time: h.Date, Kind: LibraryEventUpgrade, Item: p.ItemID, Title: p.Title,
				From: p.OldRelease, To: p.Release, OldQuality: p.OldQuality, NewQuality: p.ImportedQuality,
				OldScore: p.OldScore, NewScore: &sc, OldCFs: p.OldScored, NewCFs: p.ImportedScored, Download: p.Download,
				Note: p.Episodes, Key: "import:" + p.Download})
			continue
		}
		if h, ok := found[arr.HistoryDownloadFailed][p.Download]; ok {
			p.Status = UpgradeNotImported
			p.Why = h.Data["message"]
			if p.Why == "" {
				p.Why = "the download failed"
			}
			if len(p.Why) > 200 {
				p.Why = p.Why[:200]
			}
			notImported = append(notImported, p)
			events = append(events, grabFailedEvent(p, h.Date))
			continue
		}
		if now.Sub(p.Grabbed) > r.t.Follow {
			p.Status = UpgradeNotImported
			p.Why = fmt.Sprintf("not imported after %d days", int(r.t.Follow.Hours()/24))
			notImported = append(notImported, p)
			events = append(events, grabFailedEvent(p, now.UTC()))
			continue
		}
		still = append(still, p)
	}
	// Still followed: stuck in the queue, with the Arr's reasons.
	if len(still) > 0 {
		if queue, err := r.w.ListQueue(); err == nil {
			for _, p := range still {
				if why := stuckReason(queue, p.Download); why != "" {
					p.Why = why
					stuck = append(stuck, p)
				}
			}
		}
	}
	r.state.Pending = still
	r.ur.update(func() {
		r.run.Imported = append(r.run.Imported, imported...)
		r.run.NotImported = append(r.run.NotImported, notImported...)
		r.run.Stuck = append(r.run.Stuck, stuck...)
	})
	r.log(events...)
	return r.save()
}

// stuckReason returns the Arr's messages for a download stuck in its queue,
// or "" when it is not stuck.
func grabFailedEvent(p UpgradeGrab, at time.Time) LibraryEvent {
	return LibraryEvent{Time: at, Kind: LibraryEventGrabFailed, Item: p.ItemID, Title: p.Title,
		From: p.OldRelease, To: p.Release, OldQuality: p.OldQuality, NewQuality: p.NewQuality,
		OldScore: p.OldScore, Download: p.Download, Note: p.Why, Key: "failed:" + p.Download}
}

// UpgradeFollowEvery is how often grabs still waiting to import are
// checked between runs.
const UpgradeFollowEvery = 10 * time.Minute

// FollowGrabs checks the grabs earlier runs left waiting, between runs: what
// imported, failed or is stuck. It only reads from the Arr. It does nothing
// when nothing is waiting, or while a run goes on the instance (the run
// checks them itself). The latest run's grabs show the outcome.
//
// ident is the instance as configured now: when it no longer matches what
// the library folder was made for (the URL was pointed at another Arr), the
// folder is reset and nothing is checked.
func (ur *UpgradeRunner) FollowGrabs(instanceID string, ident LibraryIdentity, w UpgradeWriter, deps UpgradeRunDeps) error {
	if deps.Store == nil {
		return errors.New("no library store")
	}
	lk := ur.workLock(instanceID)
	if !lk.TryLock() {
		return nil
	}
	defer lk.Unlock()
	if reset, err := deps.Store.CheckIdentity(instanceID, ident); err != nil || reset {
		return err
	}
	appType := ident.AppType
	st, err := deps.Store.UpgradeStateFor(instanceID)
	if err != nil || len(st.Pending) == 0 {
		return err
	}
	scratch := &UpgradeRun{ID: fmt.Sprintf("upgrade-follow-%d", time.Now().UnixNano()), InstanceID: instanceID, AppType: appType}
	r := &upgradeRunner{ur: ur, run: scratch, appType: appType, w: w, t: ur.Timing, ctx: context.Background(),
		store: deps.Store, record: deps.Record, alive: deps.Alive, instanceID: instanceID, now: ur.now, state: st}
	if err := r.follow(); err != nil {
		return err
	}
	ur.update(func() {
		if last := ur.runs[instanceID]; last != nil && !last.run.Running {
			markGrabs(last.run, scratch, r.state.Pending)
		}
	})
	return nil
}

// markGrabs sets, on a finished run's grabs, what became of them.
func markGrabs(run, found *UpgradeRun, waiting []UpgradeGrab) {
	by := map[string]UpgradeGrab{}
	for _, g := range waiting {
		g.Status, g.Why = UpgradeGrabbed, ""
		by[g.Download] = g
	}
	for _, g := range found.Imported {
		by[g.Download] = g
	}
	for _, g := range found.NotImported {
		by[g.Download] = g
	}
	for _, g := range found.Stuck {
		g.Status = UpgradeStuck
		by[g.Download] = g
	}
	for i, g := range run.Grabs {
		if f, ok := by[g.Download]; ok && g.Download != "" {
			run.Grabs[i].Status, run.Grabs[i].Why = f.Status, f.Why
			run.Grabs[i].ImportedQuality, run.Grabs[i].ImportedScore = f.ImportedQuality, f.ImportedScore
			run.Grabs[i].ImportedScored = f.ImportedScored
		}
	}
}

func stuckReason(queue []arr.ArrQueueRecord, download string) string {
	if download == "" {
		return ""
	}
	var reasons []string
	seen := map[string]bool{}
	for _, q := range queue {
		if q.DownloadID != download {
			continue
		}
		bad := q.TrackedDownloadStatus == "warning" || q.TrackedDownloadStatus == "error" ||
			q.TrackedDownloadState == "importBlocked" || q.TrackedDownloadState == "importFailed" || q.TrackedDownloadState == "failedPending"
		if !bad {
			continue
		}
		var said []string
		for _, sm := range q.StatusMessages {
			for _, m := range sm.Messages {
				if m != "" {
					said = append(said, m)
				}
			}
		}
		if len(said) == 0 {
			switch {
			case q.ErrorMessage != "":
				said = []string{q.ErrorMessage}
			case q.TrackedDownloadState == "importBlocked":
				said = []string{"blocked from importing"}
			case q.TrackedDownloadState == "importFailed":
				said = []string{"import failed"}
			case q.TrackedDownloadState == "failedPending":
				said = []string{"failed, waiting to be removed"}
			default:
				said = []string{"stuck in the queue"}
			}
		}
		for _, m := range said {
			if !seen[m] {
				seen[m] = true
				reasons = append(reasons, m)
			}
		}
	}
	return strings.Join(reasons, "; ")
}

// upgradeCommands turns an item's searches into the Arr's commands.
func upgradeCommands(id int, units []UpgradeSearch) []arr.SearchCommand {
	out := make([]arr.SearchCommand, 0, len(units))
	for _, u := range units {
		switch u.Kind {
		case "movie":
			out = append(out, arr.MovieSearch(id))
		case "series":
			out = append(out, arr.SeriesSearch(id))
		case "season":
			out = append(out, arr.SeasonSearch(id, u.Season))
		case "episodes":
			out = append(out, arr.EpisodeSearch(u.Episodes))
		}
	}
	return out
}

func upgradeArrName(appType string) string {
	if appType == "sonarr" {
		return "Sonarr"
	}
	return "Radarr"
}

// upgradeShort cuts s to at most n bytes on a rune boundary.
func upgradeShort(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func upgradeKeyPart(download, runID string) string {
	if download != "" {
		return download
	}
	return runID
}

func upgradeName(title string, year int) string {
	if year > 0 && !strings.HasSuffix(title, fmt.Sprintf("(%d)", year)) {
		return fmt.Sprintf("%s (%d)", title, year)
	}
	return title
}

func qualityName(q *arr.ArrFileQuality) string {
	if q == nil {
		return ""
	}
	return q.Quality.Name
}

func cfNames(cfs []arr.ArrCFRef) []string {
	out := make([]string, 0, len(cfs))
	for _, c := range cfs {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}

// episodesText is "S01E01", "S01E01-E03" or "S01E01, S02E05" for a grab's
// episodes.
func episodesText(eps []UpgradeEpisodeRef) string {
	if len(eps) == 0 {
		return ""
	}
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		return eps[i].Episode < eps[j].Episode
	})
	var parts []string
	for i := 0; i < len(eps); {
		j := i
		for j+1 < len(eps) && eps[j+1].Season == eps[i].Season && eps[j+1].Episode == eps[j].Episode+1 {
			j++
		}
		if j > i {
			parts = append(parts, fmt.Sprintf("S%02dE%02d-E%02d", eps[i].Season, eps[i].Episode, eps[j].Episode))
		} else {
			parts = append(parts, fmt.Sprintf("S%02dE%02d", eps[i].Season, eps[i].Episode))
		}
		i = j + 1
	}
	return strings.Join(parts, ", ")
}
