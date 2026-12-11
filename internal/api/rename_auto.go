package api

// rename_auto.go: automatic rename runs, on a daily, weekly or monthly
// schedule per instance. A run checks the files, renames only what is safe
// (at most the set number of items) and reports to the notification agents.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"clonarr/internal/core"
)

type renameAutoResponse struct {
	core.RenameAuto
	MaxLimit int `json:"maxLimit"`
}

func (s *Server) handleRenameAutoGet(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	a, err := s.Core.Library.RenameAutoFor(inst.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the setting")
		return
	}
	writeJSON(w, renameAutoResponse{a, core.RenameRunMaxItems})
}

func (s *Server) handleRenameAutoPut(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in core.RenameAuto
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.IgnoreTag) > 100 {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	in = in.Normalize()
	if err := in.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	renameSchedMu.Lock()
	defer renameSchedMu.Unlock()
	prev, _ := s.Core.Library.RenameAutoFor(inst.ID)
	// Turned on or a new interval: the first run is one interval from now.
	switch {
	case in.Every == core.RenameEveryOff:
		in.Next = nil
	case prev.Every != in.Every || prev.Next == nil:
		t := time.Now().Add(in.Interval()).UTC()
		in.Next = &t
	default:
		in.Next = prev.Next
	}
	if err := s.Core.Library.SetRenameAuto(inst.ID, in); err != nil {
		log.Printf("rename: save the automatic setting for %s: %v", inst.Name, err)
		writeError(w, http.StatusInternalServerError, "Could not save")
		return
	}
	writeJSON(w, renameAutoResponse{in, core.RenameRunMaxItems})
}

var (
	// renameSchedMu keeps a settings save and the scheduler from
	// interleaving on an instance's setting file.
	renameSchedMu sync.Mutex
	// renameAutoBusy: instance ids with an automatic run going.
	renameAutoBusy sync.Map
)

// RunRenameSchedule starts the automatic rename runs that are due. Called
// every minute; each run goes on in the background.
func (s *Server) RunRenameSchedule() {
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != "radarr" && inst.Type != "sonarr" {
			continue
		}
		a, due := s.renameDue(inst)
		if !due {
			continue
		}
		if _, going := renameAutoBusy.LoadOrStore(inst.ID, true); going {
			continue
		}
		inst := inst
		go func() {
			defer renameAutoBusy.Delete(inst.ID)
			defer func() {
				if p := recover(); p != nil {
					log.Printf("rename: automatic run on %s stopped unexpectedly: %v", inst.Name, p)
				}
			}()
			s.runRenameAuto(inst, a)
		}()
	}
}

// renameDue says whether the instance's automatic run is due and, if so,
// moves it to the next slot first (missed slots are not caught up).
func (s *Server) renameDue(inst core.Instance) (core.RenameAuto, bool) {
	renameSchedMu.Lock()
	defer renameSchedMu.Unlock()
	a, err := s.Core.Library.RenameAutoFor(inst.ID)
	if err != nil || a.Interval() == 0 || a.Validate() != nil {
		return a, false
	}
	now := time.Now()
	if a.Next == nil {
		t := now.Add(a.Interval()).UTC()
		a.Next = &t
		_ = s.Core.Library.SetRenameAuto(inst.ID, a)
		return a, false
	}
	if now.Before(*a.Next) {
		return a, false
	}
	next := a.Next.Add(a.Interval())
	if !next.After(now) {
		next = now.Add(a.Interval())
	}
	next = next.UTC()
	a.Next = &next
	if err := s.Core.Library.SetRenameAuto(inst.ID, a); err != nil {
		log.Printf("rename: could not save the schedule for %s: %v", inst.Name, err)
		return a, false
	}
	return a, true
}

// runRenameAuto does one automatic run: check, pick the safe ones, rename,
// report. A check or run already going (by hand) means this one is left
// for the next slot.
func (s *Server) runRenameAuto(inst core.Instance, a core.RenameAuto) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ch := s.Core.ShutdownCh; ch != nil {
		go func() {
			select {
			case <-ch:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	res := core.RenameAutoResult{AppType: inst.Type}
	report := func() {
		if ctx.Err() == nil {
			s.Core.NotifyRenameAuto(res, inst.Name)
		}
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	if _, err := client.TestConnection(); err != nil {
		res.Error = "the instance does not answer: " + err.Error()
		log.Printf("rename: automatic run on %s: %s", inst.Name, res.Error)
		report()
		return
	}
	log.Printf("rename: automatic run on %s: checking the files", inst.Name)
	scanCtx, scanCancel := context.WithCancel(ctx)
	scan, err := s.Core.RenameScans.Start(scanCtx, inst.ID, inst.Type, client,
		core.RenameScanOptions{CheckParse: true, IgnoreTag: a.IgnoreTag}, scanCancel)
	if err != nil {
		scanCancel()
		if errors.Is(err, core.ErrScanRunning) || errors.Is(err, core.ErrRenameBusy) {
			log.Printf("rename: automatic run on %s skipped: a check or rename is going on", inst.Name)
			return
		}
		res.Error = "the check could not start: " + err.Error()
		report()
		return
	}
	for scan != nil && scan.Running {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		scan = s.Core.RenameScans.Get(inst.ID)
	}
	if scan == nil || scan.Cancelled {
		log.Printf("rename: automatic run on %s: the check was stopped", inst.Name)
		return
	}
	_ = s.Core.Library.ClearRenameOffer(inst.ID)
	if scan.Error != "" {
		res.Error = "the check failed: " + scan.Error
		report()
		return
	}
	for _, it := range scan.Items {
		if it.Error == "" {
			res.Found++
		}
	}
	picks, later, look := core.RenameAutoPicks(scan, a.Max)
	res.Later, res.Look = later, look
	if len(picks) == 0 {
		log.Printf("rename: automatic run on %s: nothing safe to rename (%d to look at)", inst.Name, look)
		report()
		return
	}
	record, err := s.renameRecord(inst)
	if err != nil {
		res.Error = "could not open the library log: " + err.Error()
		report()
		return
	}
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	run, err := s.Core.RenameScans.StartRun(runCtx, inst.ID, inst.Type, client, picks, record, runCancel)
	if err != nil {
		if errors.Is(err, core.ErrRenameBusy) {
			log.Printf("rename: automatic run on %s skipped: a rename is going on", inst.Name)
			return
		}
		res.Error = "the rename could not start: " + err.Error()
		report()
		return
	}
	log.Printf("rename: automatic run %s on %s: renaming %d item(s)", run.ID, inst.Name, len(picks))
	for run != nil && run.Running {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		run = s.Core.RenameScans.GetRun(inst.ID)
	}
	res.Run = run
	if run != nil {
		log.Printf("rename: automatic run %s on %s ended: %d item(s) done%s", run.ID, inst.Name, run.Done, renameStopNote(run))
	}
	report()
}

func renameStopNote(run *core.RenameRun) string {
	if run.Stopped != "" {
		return "; stopped: " + run.Stopped
	}
	return ""
}
