package api

// rename.go: the rename check (read only: a background scan per instance,
// its progress and results) and rename runs (rename what the user picked
// from a check, through the Arr).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"clonarr/internal/core"
)

// errNote is ": <error>" for the end of a log line, or nothing.
func errNote(e string) string {
	if e == "" {
		return ""
	}
	return ": " + e
}

func (s *Server) handleRenameScanStart(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	opt := core.RenameScanOptions{CheckParse: true}
	if err := json.NewDecoder(r.Body).Decode(&opt); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if len(opt.IgnoreTag) > 100 {
		writeError(w, http.StatusBadRequest, "Tag name is too long")
		return
	}
	opt.TitleFilter = strings.TrimSpace(opt.TitleFilter)
	if utf8.RuneCountInString(opt.TitleFilter) > core.TitleFilterMax {
		writeError(w, http.StatusBadRequest, "The title filter is too long")
		return
	}

	// The scan outlives the request; stop it when clonarr shuts down.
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
	client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
	scan, err := s.Core.RenameScans.Start(ctx, inst.ID, inst.Type, client, opt, func() {
		cancel()
		if sc := s.Core.RenameScans.Get(inst.ID); sc != nil {
			log.Printf("rename: check of %s ended: %d of %d checked, %d listed%s", inst.Name, sc.Done, sc.Total, len(sc.Items), errNote(sc.Error))
		}
	})
	if err != nil {
		cancel()
		if errors.Is(err, core.ErrScanRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The instance may have been deleted while the scan was starting.
	if _, ok := s.Core.Config.GetInstance(inst.ID); !ok {
		s.Core.RenameScans.Forget(inst.ID)
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	// The files are being checked: the offer after a naming change is met.
	if err := s.Core.Library.ClearRenameOffer(inst.ID); err != nil {
		log.Printf("rename: could not clear the rename offer for %s: %v", inst.Name, err)
	}
	writeJSON(w, scan)
}

// handleRenameOffer says whether a naming change on the instance has not
// been followed by a file check yet.
func (s *Server) handleRenameOffer(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	o, err := s.Core.Library.RenameOfferFor(inst.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the rename offer")
		return
	}
	writeJSON(w, map[string]any{"offer": o})
}

// handleRenameOfferDismiss closes the offer without a check.
func (s *Server) handleRenameOfferDismiss(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	if err := s.Core.Library.ClearRenameOffer(inst.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not dismiss")
		return
	}
	writeJSON(w, map[string]any{"offer": nil})
}

func (s *Server) handleRenameScanGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	scan := s.Core.RenameScans.Get(id)
	if scan == nil {
		writeJSON(w, map[string]any{"instanceId": id, "running": false, "items": []any{}, "never": true})
		return
	}
	writeJSON(w, scan)
}

func (s *Server) handleRenameScanCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	writeJSON(w, map[string]bool{"cancelled": s.Core.RenameScans.Cancel(id)})
}

// --- Rename runs: these rename files and folders through the Arr ---

func (s *Server) handleRenameRunStart(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	var req struct {
		Items []core.RenamePick `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
	// Renaming changes the library: only on an instance that answers now.
	if _, err := client.TestConnection(); err != nil {
		writeError(w, http.StatusBadGateway, "The instance does not answer: "+err.Error())
		return
	}

	// What was renamed goes into clonarr's library log, old name and new.
	record, err := s.renameRecord(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not open the library log: "+err.Error())
		return
	}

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
	run, err := s.Core.RenameScans.StartRun(ctx, inst.ID, inst.Type, client, req.Items, record, cancel)
	if err != nil {
		cancel()
		if errors.Is(err, core.ErrRenameBusy) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.stillArr(inst) {
		s.Core.RenameScans.StopRun(inst.ID)
	}
	log.Printf("rename: run %s started on %s with %d item(s)", run.ID, inst.Name, run.Total)
	writeJSON(w, run)
}

// renameRecord opens the instance's library log and returns the writer a
// rename run logs its renames with.
func (s *Server) renameRecord(inst core.Instance) (func([]core.LibraryEvent) error, error) {
	lib := s.Core.Library
	if lib == nil {
		return nil, nil
	}
	if _, err := s.checkIdentity(inst, true); err != nil {
		return nil, err
	}
	if !s.stillArr(inst) {
		return nil, errors.New("the instance was changed or deleted meanwhile")
	}
	id := inst.ID
	return func(events []core.LibraryEvent) error {
		// Not for an instance deleted while the run was going.
		if _, ok := s.Core.Config.GetInstance(id); !ok {
			return errors.New("the instance was deleted meanwhile")
		}
		// Pointed at another Arr meanwhile: these names belong in the log
		// that was set aside.
		if !s.stillArr(inst) {
			return lib.PutSetAside(id, events)
		}
		if err := lib.PutEvents(id, events); err != nil {
			log.Printf("rename: could not write %d event(s) to the library log: %v", len(events), err)
			return err
		}
		return nil
	}, nil
}

func (s *Server) handleRenameRunGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	run := s.Core.RenameScans.GetRun(id)
	if run == nil {
		writeJSON(w, map[string]any{"instanceId": id, "running": false, "items": []any{}, "never": true})
		return
	}
	writeJSON(w, run)
}

func (s *Server) handleRenameRunStop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	// An automatic run in batches stops before its next batch too. The
	// flag goes first: a batch that starts after it sees it.
	_, batches := renameAutoBatch.Load(id)
	if batches {
		renameAutoStop.Store(id, true)
	}
	stopping := s.Core.RenameScans.StopRun(id) || batches
	writeJSON(w, map[string]bool{"stopping": stopping})
}
