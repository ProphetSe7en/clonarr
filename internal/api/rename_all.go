package api

// rename_all.go: Rename all on the Rename page. Two jobs per app, started
// by hand, each going through the instances one at a time: Check all runs
// the file check on every instance of the app, and Rename all renames what
// the latest check of each picked instance found safe (the same picks an
// automatic run makes, without its per-run limit). Items with something to
// look at first are left for the check window. The rename run checks every
// file with the Arr again before it renames it.

import (
	"context"
	"encoding/json"
	"errors"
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
	Kind     string          `json:"kind"` // "check" or "rename"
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

// renameAllJobs holds the latest job per app and how to stop a running one.
type renameAllJobs struct {
	mu      sync.Mutex
	jobs    map[string]*renameAllJob
	cancels map[string]context.CancelFunc
	// step does the work on one instance and returns why it was left out,
	// or "" when it was done. Tests replace it.
	step func(ctx context.Context, kind string, inst core.Instance) string
}

var renameAll = &renameAllJobs{jobs: map[string]*renameAllJob{}, cancels: map[string]context.CancelFunc{}}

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

// start begins a job over insts, one at a time, in the background.
func (s *Server) renameAllStart(kind, app string, insts []core.Instance) (*renameAllJob, error) {
	j := renameAll
	j.mu.Lock()
	if cur := j.jobs[app]; cur != nil && cur.Running {
		j.mu.Unlock()
		return nil, errRenameAllBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &renameAllJob{Kind: kind, AppType: app, Running: true, Started: time.Now().UTC(), Done: []string{}, Skipped: []renameAllSkip{}}
	for _, inst := range insts {
		job.IDs = append(job.IDs, inst.ID)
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
		for _, inst := range insts {
			if ctx.Err() != nil {
				j.update(app, func(job *renameAllJob) { job.Stopped = true })
				return
			}
			j.update(app, func(job *renameAllJob) { job.Current = inst.ID })
			why := step(ctx, kind, inst)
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

// stop stops the job of the app; a check stops at once, a rename run
// between items.
func (s *Server) renameAllStop(app string) bool {
	j := renameAll
	j.mu.Lock()
	cancel := j.cancels[app]
	job := j.jobs[app]
	cur := ""
	if job != nil {
		cur = job.Current
	}
	j.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	if cur != "" && s.Core.RenameScans != nil {
		s.Core.RenameScans.Cancel(cur)
		s.Core.RenameScans.StopRun(cur)
	}
	return true
}

// renameAllPicks is what Rename all renames from a check: the safe parts,
// as an automatic run picks them, with no limit.
func renameAllPicks(scan *core.RenameScan) []core.RenamePick {
	picks, _, _ := core.RenameAutoPicks(scan, math.MaxInt, nil)
	return picks
}

// renameAllStep checks or renames one instance and waits until it is done.
func (s *Server) renameAllStep(ctx context.Context, kind string, inst core.Instance) string {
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
		case sc == nil || sc.Finished == nil:
			return "not checked yet"
		case sc.Running:
			return "a check is going on"
		case sc.Cancelled || sc.Error != "":
			return "its last check did not finish"
		case sc.Stale:
			return "renamed since its last check; check again"
		}
		if picks = renameAllPicks(sc); len(picks) == 0 {
			return "nothing safe to rename"
		}
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	if _, err := client.TestConnection(); err != nil {
		return "not reachable"
	}
	if kind == "check" {
		opt := core.RenameScanOptions{CheckParse: true}
		if a, err := s.Core.Library.RenameAutoFor(inst.ID); err == nil {
			opt.IgnoreTag = a.IgnoreTag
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
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	run, err := s.Core.RenameScans.StartRun(runCtx, inst.ID, inst.Type, client, picks, record, runCancel)
	if err != nil {
		if errors.Is(err, core.ErrRenameBusy) {
			return "a check or rename is going on"
		}
		return "the rename could not start: " + err.Error()
	}
	if !s.stillArr(inst) {
		s.Core.RenameScans.StopRun(inst.ID)
	}
	log.Printf("rename: Rename all: run %s on %s with %d item(s)", run.ID, inst.Name, len(picks))
	runID := run.ID
	for run != nil && run.Running && run.ID == runID {
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(renameAllPoll):
		}
		run = s.Core.RenameScans.GetRun(inst.ID)
	}
	if run != nil && run.ID == runID {
		log.Printf("rename: Rename all: run %s on %s ended: %d item(s) done%s", runID, inst.Name, run.Done, renameStopNote(run))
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
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid request")
			return
		}
		if req.Type != "radarr" && req.Type != "sonarr" {
			writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
			return
		}
		var insts []core.Instance
		for _, inst := range s.Core.Config.Get().Instances {
			if inst.Type != req.Type {
				continue
			}
			if kind == "rename" && !slices.Contains(req.IDs, inst.ID) {
				continue
			}
			insts = append(insts, inst)
		}
		if kind == "rename" && len(insts) != len(req.IDs) {
			writeError(w, http.StatusBadRequest, "Unknown instance, or not a "+req.Type+" instance")
			return
		}
		if len(insts) == 0 {
			writeError(w, http.StatusBadRequest, "No "+req.Type+" instances")
			return
		}
		job, err := s.renameAllStart(kind, req.Type, insts)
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
