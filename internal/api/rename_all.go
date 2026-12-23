package api

// rename_all.go: Rename all on the Rename page. Two jobs per app, started
// by hand, each going through the instances one at a time: Check all runs
// the file check on every instance of the app, and Rename all renames what
// the latest check of each picked instance found safe (the same picks an
// automatic run makes, without its per-run limit, in runs of at most
// core.RenameRunMaxItems). It only uses the check the user confirmed: one
// started since is left alone. Items with something to look at first are
// left for the check window. The rename run checks every file with the Arr
// again before it renames it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"clonarr/internal/core"
)

// renameAllJob is one Check all or Rename all, as the page shows it.
type renameAllJob struct {
	Kind     string          `json:"kind"`           // "check" or "rename"
	What     string          `json:"what,omitempty"` // Rename all: core.RenameWhat*
	AppType  string          `json:"appType"`
	Running  bool            `json:"running"`
	Started  time.Time       `json:"started"`
	Finished *time.Time      `json:"finished,omitempty"`
	IDs      []string        `json:"ids"`
	Current  string          `json:"current,omitempty"`
	Done     []string        `json:"done"`
	Skipped  []renameAllSkip `json:"skipped"`
	Stopped  bool            `json:"stopped,omitempty"`
}

type renameAllSkip struct {
	InstanceID string `json:"instanceId"`
	Name       string `json:"name"`
	Why        string `json:"why"`
}

// renameAllTarget is one instance of a job and, for Rename all, when the
// check the user confirmed was started.
type renameAllTarget struct {
	inst  core.Instance
	check time.Time
	what  string
}

// renameAllJobs holds the latest job per app and how to stop a running one.
type renameAllJobs struct {
	mu      sync.Mutex
	jobs    map[string]*renameAllJob
	cancels map[string]context.CancelFunc
	// runs is the rename run a job has going, per app: instance and run id.
	// Stop stops that run and nothing else.
	runs map[string][2]string
	// step does the work on one instance and returns why it was left out,
	// or "" when it was done. Tests replace it.
	step func(ctx context.Context, kind, app string, t renameAllTarget) string
}

var renameAll = &renameAllJobs{jobs: map[string]*renameAllJob{}, cancels: map[string]context.CancelFunc{}, runs: map[string][2]string{}}

// renameAllPoll is how often a step looks whether its check or run ended.
var renameAllPoll = 2 * time.Second

func (j *renameAllJobs) get(app string) *renameAllJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	job := j.jobs[app]
	if job == nil {
		return nil
	}
	cp := *job
	cp.IDs, cp.Done, cp.Skipped = slices.Clone(job.IDs), slices.Clone(job.Done), slices.Clone(job.Skipped)
	return &cp
}

func (j *renameAllJobs) update(app string, fn func(*renameAllJob)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if job := j.jobs[app]; job != nil {
		fn(job)
	}
}

// errRenameAllBusy: a Check all or Rename all of the app is going on.
var errRenameAllBusy = errors.New("a Check all or Rename all is already going on for this app")

// renameAllStart begins a job over targets, one at a time, in the background.
func (s *Server) renameAllStart(kind, app string, targets []renameAllTarget) (*renameAllJob, error) {
	j := renameAll
	j.mu.Lock()
	if cur := j.jobs[app]; cur != nil && cur.Running {
		j.mu.Unlock()
		return nil, errRenameAllBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &renameAllJob{Kind: kind, AppType: app, Running: true, Started: time.Now().UTC(), Done: []string{}, Skipped: []renameAllSkip{}}
	for _, t := range targets {
		job.IDs = append(job.IDs, t.inst.ID)
		job.What = t.what
	}
	j.jobs[app] = job
	j.cancels[app] = cancel
	step := j.step
	j.mu.Unlock()
	if step == nil {
		step = s.renameAllStep
	}
	if ch := s.Core.ShutdownCh; ch != nil {
		go func() {
			select {
			case <-ch:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	go func() {
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				log.Printf("rename: %s all on %s stopped unexpectedly: %v", kind, app, p)
			}
			now := time.Now().UTC()
			j.update(app, func(job *renameAllJob) { job.Running, job.Current, job.Finished = false, "", &now })
			j.mu.Lock()
			delete(j.cancels, app)
			j.mu.Unlock()
		}()
		for _, t := range targets {
			inst := t.inst
			if ctx.Err() != nil {
				j.update(app, func(job *renameAllJob) { job.Stopped = true })
				return
			}
			j.update(app, func(job *renameAllJob) { job.Current = inst.ID })
			why := step(ctx, kind, app, t)
			if ctx.Err() != nil {
				j.update(app, func(job *renameAllJob) { job.Stopped = true })
				return
			}
			j.update(app, func(job *renameAllJob) {
				if why == "" {
					job.Done = append(job.Done, inst.ID)
				} else {
					job.Skipped = append(job.Skipped, renameAllSkip{InstanceID: inst.ID, Name: inst.Name, Why: why})
				}
			})
		}
		log.Printf("rename: %s all on %s ended", kind, app)
	}()
	return j.get(app), nil
}

// stop stops the job of the app: a check it started stops at once (its
// context ends), a rename run it started after the item it is on.
func (s *Server) renameAllStop(app string) bool {
	j := renameAll
	j.mu.Lock()
	cancel := j.cancels[app]
	j.mu.Unlock()
	if cancel == nil {
		return false
	}
	// Cancel first, then look for the run: a step records its run before
	// it looks at the context, so either it sees the cancel or this sees
	// the run.
	cancel()
	j.mu.Lock()
	own, hasRun := j.runs[app]
	j.mu.Unlock()
	if hasRun && s.Core.RenameScans != nil {
		if r := s.Core.RenameScans.GetRun(own[0]); r != nil && r.ID == own[1] {
			s.Core.RenameScans.StopRun(own[0])
		}
	}
	return true
}

func (j *renameAllJobs) ownRun(app, instID, runID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if runID == "" {
		delete(j.runs, app)
		return
	}
	j.runs[app] = [2]string{instID, runID}
}

// shutdownCtx ends when clonarr shuts down, or when cancel is called.
func (s *Server) shutdownCtx() (context.Context, context.CancelFunc) {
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
	return ctx, cancel
}

// renameAllPicks is what Rename all renames from a check: the safe parts
// of what, as an automatic run picks them, with no limit.
func renameAllPicks(scan *core.RenameScan, what string) []core.RenamePick {
	picks, _, _ := core.RenameAutoPicksWhat(scan, math.MaxInt, nil, what)
	return picks
}

// renameAllParts splits picks into runs of at most core.RenameRunMaxItems.
func renameAllParts(picks []core.RenamePick) [][]core.RenamePick {
	var parts [][]core.RenamePick
	for from := 0; from < len(picks); from += core.RenameRunMaxItems {
		parts = append(parts, picks[from:min(from+core.RenameRunMaxItems, len(picks))])
	}
	return parts
}

// renameAllStep checks or renames one instance and waits until it is done.
func (s *Server) renameAllStep(ctx context.Context, kind, app string, t renameAllTarget) string {
	inst := t.inst
	if !s.stillArr(inst) {
		return "the instance was changed or deleted"
	}
	if _, going := renameAutoBusy.Load(inst.ID); going {
		return "its automatic rename is going on"
	}
	if reset, err := s.checkIdentity(inst, false); err != nil || reset {
		return "its library data does not belong to this Arr"
	}
	var picks []core.RenamePick
	if kind == "rename" {
		sc := s.Core.RenameScans.Get(inst.ID)
		switch {
		case sc == nil || (!sc.Running && sc.Finished == nil):
			return "not checked yet"
		case !sc.Started.Equal(t.check):
			return "checked again since you confirmed; look at it again"
		case sc.Running:
			return "a check is going on"
		case sc.Cancelled || sc.Error != "":
			return "its last check did not finish"
		case sc.Stale:
			return "renamed since its last check; check again"
		}
		if picks = renameAllPicks(sc, t.what); len(picks) == 0 {
			return "nothing safe to rename"
		}
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
	if _, err := client.TestConnection(); err != nil {
		return "not reachable"
	}
	if kind == "check" {
		opt := core.RenameScanOptions{CheckParse: true}
		if a, err := s.Core.Library.RenameAutoFor(inst.ID); err == nil {
			opt.IgnoreTag = a.IgnoreTag
			// The title filter and the ignore choices are part of the
			// schedule: shown and used only while automatic rename is on.
			if a.Interval() > 0 {
				opt.TitleFilter = a.TitleFilter
				opt.IgnoreCase, opt.IgnorePunctuation = a.IgnoreCase, a.IgnorePunctuation
			}
		}
		if ctx.Err() != nil {
			return ""
		}
		scanCtx, scanCancel := context.WithCancel(ctx)
		scan, err := s.Core.RenameScans.Start(scanCtx, inst.ID, inst.Type, client, opt, scanCancel)
		if err != nil {
			scanCancel()
			if errors.Is(err, core.ErrScanRunning) || errors.Is(err, core.ErrRenameBusy) {
				return "a check or rename is going on"
			}
			return "the check could not start: " + err.Error()
		}
		log.Printf("rename: Check all: checking %s", inst.Name)
		started := scan.Started
		for scan != nil && scan.Running && scan.Started.Equal(started) {
			select {
			case <-ctx.Done():
				return ""
			case <-time.After(renameAllPoll):
			}
			scan = s.Core.RenameScans.Get(inst.ID)
		}
		switch {
		case scan == nil || !scan.Started.Equal(started):
			return "another check was started"
		case scan.Cancelled:
			return "the check was stopped"
		case scan.Error != "":
			return "the check failed: " + scan.Error
		}
		_ = s.Core.Library.ClearRenameOffer(inst.ID)
		return ""
	}
	record, err := s.renameRecord(inst)
	if err != nil {
		return "could not open the library log: " + err.Error()
	}
	// One run takes at most core.RenameRunMaxItems; the rest follow in
	// further runs. Each run checks its files with the Arr again, so the
	// later ones need no new check.
	renamed := 0
	for _, part := range renameAllParts(picks) {
		if ctx.Err() != nil {
			return ""
		}
		if !s.stillArr(inst) {
			return "the instance was changed or deleted"
		}
		// The run is stopped by Stop through StopRun, after the item it is
		// on; its context only ends when clonarr shuts down.
		runCtx, runCancel := s.shutdownCtx()
		run, err := s.Core.RenameScans.StartRun(runCtx, inst.ID, inst.Type, client, part, record, runCancel)
		if err != nil {
			runCancel()
			if errors.Is(err, core.ErrRenameBusy) {
				return "a check or rename is going on"
			}
			return "the rename could not start: " + err.Error()
		}
		renameAll.ownRun(app, inst.ID, run.ID)
		if ctx.Err() != nil {
			s.Core.RenameScans.StopRun(inst.ID)
		}
		log.Printf("rename: Rename all: run %s on %s with %d item(s)", run.ID, inst.Name, len(part))
		runID := run.ID
		for run != nil && run.Running && run.ID == runID {
			select {
			case <-runCtx.Done():
				// Ended (done is called after the run stops) or clonarr is
				// shutting down: one last look, no more waiting.
				run = s.Core.RenameScans.GetRun(inst.ID)
				if run != nil && run.Running {
					renameAll.ownRun(app, "", "")
					return "clonarr is shutting down"
				}
				continue
			case <-time.After(renameAllPoll):
			}
			run = s.Core.RenameScans.GetRun(inst.ID)
		}
		renameAll.ownRun(app, "", "")
		if run == nil || run.ID != runID {
			return "the rename run was replaced"
		}
		renamed += run.Done
		log.Printf("rename: Rename all: run %s on %s ended: %d item(s) done%s", runID, inst.Name, run.Done, renameStopNote(run))
		if run.Stopped != "" {
			return fmt.Sprintf("stopped after %d item(s): %s", renamed, run.Stopped)
		}
		if run.Cancelled {
			if ctx.Err() != nil {
				return ""
			}
			// Stopped from the instance's own Check files window.
			return fmt.Sprintf("stopped from Check files after %d item(s)", renamed)
		}
	}
	return ""
}

// GET /api/rename/all?type=radarr: the latest Check all or Rename all of
// the app, or null.
func (s *Server) handleRenameAllGet(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("type")
	if app != "radarr" && app != "sonarr" {
		writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
		return
	}
	writeJSON(w, renameAll.get(app))
}

// POST /api/rename/all/check {type}: checks every instance of the app.
// POST /api/rename/all/rename {type, ids}: renames the safe parts of the
// latest check on each of ids.
func (s *Server) handleRenameAllStart(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var req struct {
			Type string   `json:"type"`
			IDs  []string `json:"ids"`
			// Checks is, for Rename all, when the check shown in the
			// confirm was started, per instance id.
			Checks map[string]time.Time `json:"checks"`
			// What is, for Rename all, what to rename: core.RenameWhat*.
			What string `json:"what"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if req.Type != "radarr" && req.Type != "sonarr" {
			writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
			return
		}
		if kind == "rename" && !core.ValidRenameWhat(req.What, req.Type) {
			writeError(w, http.StatusBadRequest, "Unknown choice of what to rename")
			return
		}
		var targets []renameAllTarget
		for _, inst := range s.Core.Config.Get().Instances {
			if inst.Type != req.Type {
				continue
			}
			t := renameAllTarget{inst: inst, what: req.What}
			if kind == "rename" {
				if !slices.Contains(req.IDs, inst.ID) {
					continue
				}
				c, ok := req.Checks[inst.ID]
				if !ok || c.IsZero() {
					writeError(w, http.StatusBadRequest, "Which check to rename from is missing for "+inst.Name)
					return
				}
				t.check = c
			}
			targets = append(targets, t)
		}
		if kind == "rename" && len(targets) != len(req.IDs) {
			writeError(w, http.StatusBadRequest, "Unknown instance, or not a "+req.Type+" instance")
			return
		}
		if len(targets) == 0 {
			writeError(w, http.StatusBadRequest, "No "+req.Type+" instances")
			return
		}
		job, err := s.renameAllStart(kind, req.Type, targets)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, job)
	}
}

// POST /api/rename/all/stop {type}
func (s *Server) handleRenameAllStop(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var req struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Type != "radarr" && req.Type != "sonarr") {
		writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
		return
	}
	if !s.renameAllStop(req.Type) {
		writeError(w, http.StatusConflict, "Nothing to stop")
		return
	}
	writeJSON(w, renameAll.get(req.Type))
}
