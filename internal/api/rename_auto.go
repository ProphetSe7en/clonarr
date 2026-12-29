package api

// rename_auto.go: automatic rename runs, on a daily, weekly or monthly
// schedule per instance. A run checks the files, renames only what is safe
// (at most the set number of items, or with Whole all of it in batches of
// that size) and reports to the notification agents.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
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
	if !core.ValidRenameWhat(in.What, inst.Type) {
		writeError(w, http.StatusBadRequest, "TBA titles only is for Sonarr")
		return
	}
	renameSchedMu.Lock()
	defer renameSchedMu.Unlock()
	// From here the saved setting belongs to the Arr configured now.
	if changed, err := s.checkIdentity(inst, false); err != nil {
		log.Printf("rename: check the library folder of %s: %v", inst.Name, err)
		writeError(w, http.StatusInternalServerError, "Could not save")
		return
	} else if changed {
		writeError(w, http.StatusConflict, "The instance was changed meanwhile. Open the page again and save once more.")
		return
	}
	prev, _ := s.Core.Library.RenameAutoFor(inst.ID)
	in.Failed = prev.Failed
	// Turned on or a new time: the first run is the next time it comes round.
	switch {
	case in.Every == core.RenameEveryOff:
		in.Next = nil
	case prev.Every != in.Every || prev.At != in.At || prev.Weekday != in.Weekday || prev.Day != in.Day || prev.Next == nil:
		t := in.NextAfter(time.Now(), time.Local).UTC()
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
	// renameAutoBatch: instance id to renameBatchSum, while an automatic
	// run with Whole goes through more than one batch.
	renameAutoBatch sync.Map
	// renameAutoStop: instance ids whose automatic run in batches the user
	// stopped. A Stop on a batch's last item, or between two batches, has
	// no run left to stop; this keeps the next batch from starting.
	renameAutoStop sync.Map
)

// renameBatchSum is where an automatic run in batches is: batch Batch of
// Of, Done of Total items done before this batch.
type renameBatchSum struct {
	Batch int `json:"batch"`
	Of    int `json:"of"`
	Done  int `json:"done"`
	Total int `json:"total"`
}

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
		t := a.NextAfter(now, time.Local).UTC()
		a.Next = &t
		_ = s.Core.Library.SetRenameAuto(inst.ID, a)
		return a, false
	}
	if now.Before(*a.Next) {
		return a, false
	}
	// Due (or missed while clonarr was down): run once, then the next time
	// it comes round.
	next := a.NextAfter(now, time.Local).UTC()
	a.Next = &next
	if err := s.Core.Library.SetRenameAuto(inst.ID, a); err != nil {
		log.Printf("rename: could not save the schedule for %s: %v", inst.Name, err)
		return a, false
	}
	return a, true
}

// runRenameAuto does one automatic run: check, pick the safe ones, rename,
// report. A check or run already going (by hand) puts this one off an hour.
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
		if s.stillArr(inst) && ctx.Err() == nil {
			if err := s.Core.Library.SetRenameLast(inst.ID, core.RenameLastOf(res, time.Now())); err != nil {
				log.Printf("rename: could not save the last automatic run of %s: %v", inst.Name, err)
			}
			s.Core.NotifyRenameAuto(res, inst.Name)
		}
	}
	// changeAuto saves a change to the setting, unless it was turned off or
	// the instance now points at another Arr.
	changeAuto := func(fn func(*core.RenameAuto)) {
		renameSchedMu.Lock()
		defer renameSchedMu.Unlock()
		if cur, err := s.Core.Library.RenameAutoFor(inst.ID); err == nil && cur.Interval() > 0 && s.stillArr(inst) {
			fn(&cur)
			_ = s.Core.Library.SetRenameAuto(inst.ID, cur)
		}
	}
	putOff := func() {
		changeAuto(func(cur *core.RenameAuto) {
			t := time.Now().Add(time.Hour).UTC()
			cur.Next = &t
		})
	}
	// Turned on for the Arr this instance was, not for another one it was
	// pointed at since.
	if reset, err := s.checkIdentity(inst, false); err != nil || reset {
		if err != nil {
			res.Error = "could not open the library log: " + err.Error()
			report()
		}
		log.Printf("rename: automatic run on %s left out: its library data does not belong to this Arr", inst.Name)
		return
	}
	// A check the user ran a moment ago may still be open in their window:
	// the automatic one would replace it. Try again in an hour.
	if last := s.Core.RenameScans.Get(inst.ID); last != nil && !last.Running && last.Finished != nil &&
		time.Since(*last.Finished) < 15*time.Minute {
		putOff()
		log.Printf("rename: automatic run on %s put off an hour: a check was run there a moment ago", inst.Name)
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
	if _, err := client.TestConnection(); err != nil {
		res.Error = "the instance does not answer: " + err.Error()
		log.Printf("rename: automatic run on %s: %s", inst.Name, res.Error)
		report()
		return
	}
	log.Printf("rename: automatic run on %s: checking the files", inst.Name)
	scanCtx, scanCancel := context.WithCancel(ctx)
	scan, err := s.Core.RenameScans.Start(scanCtx, inst.ID, inst.Type, client,
		core.RenameScanOptions{CheckParse: true, IgnoreTag: a.IgnoreTag, TitleFilter: a.TitleFilter,
			IgnoreCase: a.IgnoreCase, IgnorePunctuation: a.IgnorePunctuation}, scanCancel)
	if err != nil {
		scanCancel()
		if errors.Is(err, core.ErrScanRunning) || errors.Is(err, core.ErrRenameBusy) {
			putOff()
			log.Printf("rename: automatic run on %s put off an hour: a check or rename is going on", inst.Name)
			return
		}
		res.Error = "the check could not start: " + err.Error()
		report()
		return
	}
	// Get returns the instance's latest check: stop following if it is no
	// longer ours (the user started one), never pick from someone else's.
	started := scan.Started
	for scan != nil && scan.Running {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		scan = s.Core.RenameScans.Get(inst.ID)
	}
	if scan != nil && !scan.Started.Equal(started) {
		putOff()
		log.Printf("rename: automatic run on %s put off an hour: another check was started", inst.Name)
		return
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
		} else {
			res.Errors++
		}
	}
	max := a.Max
	if a.Whole {
		max = math.MaxInt
	}
	picks, later, look := core.RenameAutoPicksWhat(scan, max, a.Failed, a.What)
	res.Later, res.Look = later, look
	if len(picks) == 0 {
		log.Printf("rename: automatic run on %s: nothing safe to rename (%d to look at)", inst.Name, look)
		report()
		return
	}
	// The check can take a while: the setting may have been turned off, or the
	// instance edited, since it started. With Whole this is asked again
	// before each batch.
	sameSetting := func(whole bool) bool {
		cur, err := s.Core.Library.RenameAutoFor(inst.ID)
		return err == nil && cur.Interval() > 0 && cur.IgnoreTag == a.IgnoreTag && cur.What == a.What && cur.TitleFilter == a.TitleFilter &&
			cur.IgnoreCase == a.IgnoreCase && cur.IgnorePunctuation == a.IgnorePunctuation && (!whole || cur.Whole == a.Whole) && s.stillArr(inst)
	}
	if !sameSetting(false) {
		log.Printf("rename: automatic run on %s left out: the setting changed during the check", inst.Name)
		return
	}
	record, err := s.renameRecord(inst)
	if err != nil {
		res.Error = "could not open the library log: " + err.Error()
		report()
		return
	}
	// Without Whole there is one batch: Max picks at most.
	batches := core.RenameBatches(picks, a.Max)
	renameAutoStop.Delete(inst.ID)
	defer renameAutoStop.Delete(inst.ID)
	defer renameAutoBatch.Delete(inst.ID)
	var all *core.RenameRun
	// unknown: picks of a batch whose end another run hid; they may well be
	// renamed, so they are not counted as waiting.
	unknown := 0
	for i, part := range batches {
		if i > 0 {
			if ctx.Err() != nil {
				return
			}
			if _, stop := renameAutoStop.Load(inst.ID); stop {
				log.Printf("rename: automatic run on %s stopped after batch %d of %d by the user", inst.Name, i, len(batches))
				if all != nil {
					all.Cancelled = true
				}
				break
			}
			if !sameSetting(true) {
				log.Printf("rename: automatic run on %s stopped after batch %d of %d: the setting changed", inst.Name, i, len(batches))
				break
			}
		}
		done := 0
		if all != nil {
			done = len(all.Items)
		}
		if len(batches) > 1 {
			renameAutoBatch.Store(inst.ID, renameBatchSum{Batch: i + 1, Of: len(batches), Done: done, Total: len(picks)})
		}
		run, err := s.renameAutoRun(ctx, inst, client, part, record)
		if err != nil {
			if errors.Is(err, core.ErrRenameBusy) {
				if i == 0 {
					putOff()
					log.Printf("rename: automatic run on %s put off an hour: a rename is going on", inst.Name)
					return
				}
				log.Printf("rename: automatic run on %s stopped after batch %d of %d: a check or rename was started", inst.Name, i, len(batches))
				break
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			res.Error = "the rename could not start: " + err.Error()
			if i == 0 {
				report()
				return
			}
			break
		}
		if run == nil {
			// Another run took its place: what that one did is not ours.
			unknown = len(part)
			break
		}
		all = core.AddRun(all, run)
		log.Printf("rename: automatic run %s on %s ended: %d item(s) done%s", run.ID, inst.Name, run.Done, renameStopNote(run))
		if run.Stopped != "" || run.Cancelled || len(run.Items) < len(part) {
			break
		}
	}
	res.Run = all
	done := 0
	if all != nil {
		changeAuto(func(cur *core.RenameAuto) { cur.Failed = cur.FailedAfter(all) })
		done = len(all.Items)
	}
	// Picks no batch reached (stopped early) wait for the next run.
	if n := len(picks) - done - unknown; n > 0 {
		res.Later += n
	}
	report()
}

// renameAutoRun renames one batch of an automatic run and waits for it to
// end. It returns nil, nil when another run took its place.
func (s *Server) renameAutoRun(ctx context.Context, inst core.Instance, client core.RenameWriter, picks []core.RenamePick, record func([]core.LibraryEvent) error) (*core.RenameRun, error) {
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	run, err := s.Core.RenameScans.StartRun(runCtx, inst.ID, inst.Type, client, picks, record, runCancel)
	if err != nil {
		return nil, err
	}
	// A Stop that came while this batch was starting found no run to stop.
	if _, stop := renameAutoStop.Load(inst.ID); stop || !s.stillArr(inst) {
		s.Core.RenameScans.StopRun(inst.ID)
	}
	log.Printf("rename: automatic run %s on %s: renaming %d item(s)", run.ID, inst.Name, len(picks))
	runID := run.ID
	for run != nil && run.Running && run.ID == runID {
		select {
		case <-runCtx.Done():
			// Ended (done is called after the run stops) or clonarr is
			// shutting down: one last look, before another run can take
			// its place.
			run = s.Core.RenameScans.GetRun(inst.ID)
			if run != nil && run.ID == runID && run.Running {
				return nil, context.Canceled
			}
			continue
		case <-time.After(2 * time.Second):
		}
		run = s.Core.RenameScans.GetRun(inst.ID)
	}
	if run != nil && run.ID != runID {
		return nil, nil
	}
	return run, nil
}

func renameStopNote(run *core.RenameRun) string {
	if run.Stopped != "" {
		return "; stopped: " + run.Stopped
	}
	return ""
}
