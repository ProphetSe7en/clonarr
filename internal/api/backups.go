package api

import (
	"errors"
	"log"
	"mime"
	"net/http"
	"path"

	"clonarr/internal/core"
)

// handleBackupList lists the backups of one app type, newest first.
// GET /api/backups?type=radarr|sonarr|clonarr
func (s *Server) handleBackupList(w http.ResponseWriter, r *http.Request) {
	appType := r.URL.Query().Get("type")
	if appType != "radarr" && appType != "sonarr" && appType != "clonarr" {
		writeError(w, http.StatusBadRequest, "type must be radarr, sonarr or clonarr")
		return
	}
	list, err := s.Core.Backups.List(appType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the backups folder")
		return
	}
	writeJSON(w, list)
}

// handleBackupCreate takes a backup of an instance now and writes it to
// disk. Read only towards the Arr.
// POST /api/instances/{id}/backups
func (s *Server) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.requireInstance(w, r)
	if !ok {
		return
	}
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		writeError(w, http.StatusBadRequest, "Only Radarr and Sonarr instances have backups")
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	b, err := core.BuildArrBackup(client, inst, s.Core.Config.Get(), s.Core.Version, core.BackupKindManual)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Backup of "+inst.Name+" failed: "+err.Error())
		return
	}
	info, err := s.Core.Backups.Write(b)
	if err != nil {
		log.Printf("backup: could not write the backup of %s: %v", inst.Name, err)
		writeError(w, http.StatusInternalServerError, "Could not write the backup file")
		return
	}
	writeJSON(w, info)
}

// handleBackupDownload sends a backup file as a download.
// GET /api/backups/file?path=<folder>/<file>.json
func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	data, _, err := s.Core.Backups.Read(rel)
	if err != nil {
		backupFileError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// handleBackupDelete removes a backup file.
// DELETE /api/backups/file?path=<folder>/<file>.json
func (s *Server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.Core.Backups.Delete(r.URL.Query().Get("path")); err != nil {
		backupFileError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func backupFileError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, core.ErrBackupNotFound):
		writeError(w, http.StatusNotFound, "Backup not found")
	case errors.Is(err, core.ErrBackupNotABackup):
		writeError(w, http.StatusUnprocessableEntity, "That file is not a clonarr backup")
	case errors.Is(err, core.ErrBackupTooNew):
		writeError(w, http.StatusUnprocessableEntity, "That backup was made by a newer version of clonarr")
	default:
		writeError(w, http.StatusInternalServerError, "Could not read the backup file")
	}
}
