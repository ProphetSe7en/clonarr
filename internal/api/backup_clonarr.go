package api

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"

	"clonarr/internal/core"
)

// clonarrRestoreBody names the backup of clonarr to restore (a file in the
// backups folder, or one uploaded) and the parts to restore.
type clonarrRestoreBody struct {
	Path   string          `json:"path"`
	Backup json.RawMessage `json:"backup"`
	Stores []string        `json:"stores"`
}

// handleClonarrBackupCreate takes a backup of clonarr now.
// POST /api/clonarr/backups
func (s *Server) handleClonarrBackupCreate(w http.ResponseWriter, r *http.Request) {
	b, err := core.BuildClonarrBackup(s.Core.Backups.ConfigDir(), s.Core.Config.Get(), s.Core.Version, core.BackupKindManual)
	if err != nil {
		log.Printf("backup: could not read clonarr's state: %v", err)
		writeError(w, http.StatusInternalServerError, "Backup of clonarr failed: "+err.Error())
		return
	}
	info, err := s.Core.Backups.Write(b)
	if err != nil {
		log.Printf("backup: could not write the backup of clonarr: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not write the backup file")
		return
	}
	writeJSON(w, info)
}

// clonarrRestoreBackup reads the backup a restore of clonarr names.
func (s *Server) clonarrRestoreBackup(w http.ResponseWriter, body clonarrRestoreBody) (*core.BackupFile, core.BackupInfo, bool) {
	var b *core.BackupFile
	var info core.BackupInfo
	var err error
	switch {
	case body.Path != "":
		var data []byte
		data, b, err = s.Core.Backups.Read(body.Path)
		if err == nil {
			info = b.Info(body.Path, int64(len(data)))
		}
	case len(body.Backup) > 0:
		b, err = core.ParseBackup(body.Backup)
		if err == nil {
			info = b.Info("", int64(len(body.Backup)))
		}
	default:
		writeError(w, http.StatusBadRequest, "No backup given")
		return nil, info, false
	}
	if err != nil {
		backupFileError(w, err)
		return nil, info, false
	}
	if b.Target.Type != "clonarr" || b.Sections.Clonarr == nil {
		writeError(w, http.StatusBadRequest, "That is a backup of "+appName(b.Target.Type)+", not of clonarr")
		return nil, info, false
	}
	return b, info, true
}

// handleClonarrRestorePreview says what restoring a backup of clonarr
// would change. Changes nothing.
// POST /api/clonarr/restore/preview
func (s *Server) handleClonarrRestorePreview(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[clonarrRestoreBody](w, r, 64<<20)
	if !ok {
		return
	}
	b, info, ok := s.clonarrRestoreBackup(w, body)
	if !ok {
		return
	}
	p, err := core.PlanClonarrRestore(s.Core.Backups.ConfigDir(), s.Core.Config.Get(), b)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, map[string]any{"backup": info, "preview": p})
}

// handleClonarrRestoreApply restores the chosen parts of a backup of
// clonarr. It first takes a backup of clonarr as it is, so the restore can
// be undone, and holds every instance's sync while it writes.
// POST /api/clonarr/restore/apply
func (s *Server) handleClonarrRestoreApply(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[clonarrRestoreBody](w, r, 64<<20)
	if !ok {
		return
	}
	b, _, ok := s.clonarrRestoreBackup(w, body)
	if !ok {
		return
	}
	known := map[string]bool{}
	for _, st := range core.ClonarrStores {
		known[st] = true
	}
	stores := []string{}
	for _, st := range body.Stores {
		if !known[st] {
			writeError(w, http.StatusBadRequest, "Unknown part to restore: "+st)
			return
		}
		stores = append(stores, st)
	}
	if len(stores) == 0 {
		writeError(w, http.StatusBadRequest, "Nothing chosen to restore")
		return
	}

	// No sync may run while clonarr's state is swapped under it.
	var held []*sync.Mutex
	defer func() {
		for _, mu := range held {
			mu.Unlock()
		}
	}()
	// Those clonarr has now and those the backup brings back, which can
	// sync as soon as the config is in place.
	var then core.Config
	_ = json.Unmarshal(b.Sections.Clonarr.Config, &then)
	seen := map[string]bool{}
	for _, inst := range append(s.Core.Config.Get().Instances, then.Instances...) {
		if inst.ID == "" || seen[inst.ID] {
			continue
		}
		seen[inst.ID] = true
		mu := s.Core.GetSyncMutex(inst.ID)
		if !mu.TryLock() {
			writeError(w, http.StatusConflict, "A sync of "+inst.Name+" is running. Try again when it is done.")
			return
		}
		held = append(held, mu)
	}

	sb, err := core.BuildClonarrBackup(s.Core.Backups.ConfigDir(), s.Core.Config.Get(), s.Core.Version, core.BackupKindBeforeRestore)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Nothing was restored: the backup taken first failed: "+err.Error())
		return
	}
	safety, err := s.Core.Backups.Write(sb)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Nothing was restored: the backup taken first could not be written: "+err.Error())
		return
	}
	out, err := core.ApplyClonarrRestore(s.Core.Backups.ConfigDir(), s.Core.Config, b, stores, map[string]sync.Locker{
		"library": s.Core.Library.Locker(),
		"sandbox": s.Core.Sandbox.Locker(),
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	log.Printf("backup: clonarr restored from a backup of %s (%v); backup taken first: %s", b.CreatedAt.Format("2006-01-02 15:04"), stores, safety.Path)
	// The pull schedule may have changed with the config.
	select {
	case s.Core.PullUpdateCh <- "restore":
	default:
	}
	writeJSON(w, map[string]any{"safety": safety, "done": out.Done, "errors": out.Errors})
}
