package api

// rename_summary.go: one line per instance for the Rename page, read from
// clonarr's own files and memory only, never from an Arr.

import (
	"math"
	"net/http"
	"time"

	"clonarr/internal/core"
)

type renameCheckSum struct {
	Running  bool       `json:"running"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
	Done     int        `json:"done"`
	Total    int        `json:"total"`
	Found    int        `json:"found"`
	Safe     int        `json:"safe"`
	Look     int        `json:"look"`
	// Rename is how many items Rename all would rename (in whole or in
	// part): the safe parts, as an automatic run picks them.
	Rename int `json:"rename"`
	// Files and Folders: the files and folders in Rename.
	Files   int `json:"files"`
	Folders int `json:"folders"`
	// By is Rename and Look per choice of what to rename (core.RenameWhat*),
	// for Rename all.
	By        map[string]renameCount `json:"by,omitempty"`
	Errors    int                    `json:"errors"`
	Stale     bool                   `json:"stale,omitempty"`
	Cancelled bool                   `json:"cancelled,omitempty"`
	Error     string                 `json:"error,omitempty"`
	// TitleFilter and the folder name choices the check ran with.
	TitleFilter       string `json:"titleFilter,omitempty"`
	IgnoreCase        bool   `json:"ignoreCase,omitempty"`
	IgnorePunctuation bool   `json:"ignorePunctuation,omitempty"`
}

type renameCount struct {
	Rename  int `json:"rename"`
	Files   int `json:"files"`
	Folders int `json:"folders"`
	Look    int `json:"look"`
}

type renameRunSum struct {
	Running   bool       `json:"running"`
	Started   time.Time  `json:"started"`
	Finished  *time.Time `json:"finished,omitempty"`
	Done      int        `json:"done"`
	Total     int        `json:"total"`
	Current   string     `json:"current,omitempty"`
	Renamed   int        `json:"renamed"`
	Failed    int        `json:"failed"`
	Stopped   string     `json:"stopped,omitempty"`
	Cancelled bool       `json:"cancelled,omitempty"`
}

type renameSummary struct {
	InstanceID  string     `json:"instanceId"`
	Name        string     `json:"name"`
	Every       string     `json:"every,omitempty"`
	At          string     `json:"at,omitempty"`
	Weekday     int        `json:"weekday"`
	Day         int        `json:"day,omitempty"`
	Max         int        `json:"max,omitempty"`
	Whole       bool       `json:"whole,omitempty"`
	IgnoreTag   string     `json:"ignoreTag,omitempty"`
	What        string     `json:"what,omitempty"`
	TitleFilter string     `json:"titleFilter,omitempty"`
	Next        *time.Time `json:"next,omitempty"`
	// The folder name choices of automatic rename.
	IgnoreCase        bool `json:"ignoreCase,omitempty"`
	IgnorePunctuation bool `json:"ignorePunctuation,omitempty"`
	// AutoGoing: an automatic run is checking or renaming now.
	AutoGoing bool `json:"autoGoing,omitempty"`
	// AutoBatch: where an automatic run in batches is.
	AutoBatch *renameBatchSum   `json:"autoBatch,omitempty"`
	Offer     *core.RenameOffer `json:"offer,omitempty"`
	Check     *renameCheckSum   `json:"check,omitempty"`
	Run       *renameRunSum     `json:"run,omitempty"`
	Last      *core.RenameLast  `json:"last,omitempty"`
	Error     string            `json:"error,omitempty"`
}

func (s *Server) handleRenameSummary(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("type")
	if app != "radarr" && app != "sonarr" {
		writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
		return
	}
	out := []renameSummary{}
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != app {
			continue
		}
		e := renameSummary{InstanceID: inst.ID, Name: inst.Name}
		if a, err := s.Core.Library.RenameAutoFor(inst.ID); err != nil {
			e.Error = "could not read the setting"
		} else {
			e.Every, e.At, e.Weekday, e.Day, e.Max, e.IgnoreTag, e.What, e.TitleFilter, e.Next = a.Every, a.At, a.Weekday, a.Day, a.Max, a.IgnoreTag, a.What, a.TitleFilter, a.Next
			e.IgnoreCase, e.IgnorePunctuation, e.Whole = a.IgnoreCase, a.IgnorePunctuation, a.Whole
		}
		_, e.AutoGoing = renameAutoBusy.Load(inst.ID)
		if b, ok := renameAutoBatch.Load(inst.ID); ok {
			sum := b.(renameBatchSum)
			e.AutoBatch = &sum
		}
		if o, err := s.Core.Library.RenameOfferFor(inst.ID); err == nil {
			e.Offer = o
		}
		if sc := s.Core.RenameScans.Get(inst.ID); sc != nil {
			c := &renameCheckSum{Running: sc.Running, Started: sc.Started, Finished: sc.Finished, Done: sc.Done, Total: sc.Total,
				Stale: sc.Stale, Cancelled: sc.Cancelled, Error: sc.Error, TitleFilter: sc.Options.TitleFilter,
				IgnoreCase: sc.Options.IgnoreCase, IgnorePunctuation: sc.Options.IgnorePunctuation}
			if !sc.Running {
				// Each item counts once: held back if any of it is held,
				// as the check window counts it, else safe to rename.
				for _, it := range sc.Items {
					switch {
					case it.Error != "":
						c.Errors++
					case renameItemHeld(it):
						c.Found++
						c.Look++
					default:
						c.Found++
						c.Safe++
					}
				}
				c.By = map[string]renameCount{}
				for _, what := range []string{core.RenameWhatAll, core.RenameWhatFiles, core.RenameWhatFolders, core.RenameWhatTBA} {
					if !core.ValidRenameWhat(what, inst.Type) {
						continue
					}
					picks, _, look := core.RenameAutoPicksWhat(sc, math.MaxInt, nil, what)
					c.By[what] = renameCountOf(picks, look)
				}
				all := c.By[core.RenameWhatAll]
				c.Rename, c.Files, c.Folders = all.Rename, all.Files, all.Folders
			}
			e.Check = c
		}
		if run := s.Core.RenameScans.GetRun(inst.ID); run != nil {
			rs := &renameRunSum{Running: run.Running, Started: run.Started, Finished: run.Finished, Done: run.Done, Total: run.Total,
				Current: run.Current, Stopped: run.Stopped, Cancelled: run.Cancelled}
			for _, it := range run.Items {
				switch it.Status {
				case core.RenameRenamed:
					rs.Renamed++
				case core.RenameFailed:
					rs.Failed++
				}
			}
			e.Run = rs
		}
		if last, err := s.Core.Library.RenameLastFor(inst.ID); err == nil {
			e.Last = last
		}
		out = append(out, e)
	}
	writeJSON(w, out)
}

// renameCountOf counts the items, files and folders that would be renamed.
func renameCountOf(picks []core.RenamePick, look int) renameCount {
	n := renameCount{Rename: len(picks), Look: look}
	for _, p := range picks {
		n.Files += len(p.Files)
		if p.FolderTo != "" {
			n.Folders++
		}
	}
	return n
}

// renameItemHeld: something of the item is to be looked at before renaming.
func renameItemHeld(it core.RenameItem) bool {
	if len(it.Holds) > 0 {
		return true
	}
	if f := it.Folder; f != nil && (len(f.Blockers) > 0 || len(f.Irregular) > 0) {
		return true
	}
	for _, f := range it.Files {
		if len(f.Holds) > 0 {
			return true
		}
	}
	return false
}
