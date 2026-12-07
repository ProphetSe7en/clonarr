package api

// rename.go: the read-only rename check. Starts a background scan per
// instance and serves its progress and results. Nothing here renames.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"clonarr/internal/core"
)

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
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	scan, err := s.Core.RenameScans.Start(ctx, inst.ID, inst.Type, client, opt, cancel)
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
	writeJSON(w, scan)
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
