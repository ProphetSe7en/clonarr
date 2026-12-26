package api

// upgrade_all.go: Upgrade Search across every instance of an app. A summary
// per instance for the page, read from clonarr's own files only, and a queue
// of searches started by hand: one search runs at a time on all instances,
// so Search all, or Search now while another instance searches, waits its
// turn here and starts when the search before it ends.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"clonarr/internal/core"
)

// upgradeQueue is the searches started by hand that wait for their turn,
// first in line first. In memory: a restart forgets them.
type upgradeQueue struct {
	mu  sync.Mutex
	ids []string
	// errs is why a queued search could not start, per instance, until the
	// instance is queued again.
	errs map[string]string
	// kick serializes upgradeKick, so two ends of runs cannot start two.
	kick sync.Mutex
}

func (q *upgradeQueue) position(id string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Index(q.ids, id) + 1
}

func (q *upgradeQueue) err(id string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.errs[id]
}

// add puts id at the back of the line; false when it is in line already.
func (q *upgradeQueue) add(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.errs, id)
	if slices.Contains(q.ids, id) {
		return false
	}
	q.ids = append(q.ids, id)
	return true
}

func (q *upgradeQueue) remove(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.ids, id)
	if i < 0 {
		return false
	}
	q.ids = slices.Delete(q.ids, i, i+1)
	return true
}

// list is the line as it stands, first in line first.
func (q *upgradeQueue) list() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.ids)
}

func (q *upgradeQueue) fail(id, why string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.errs == nil {
		q.errs = map[string]string{}
	}
	q.errs[id] = why
}

// upgradeKick starts the first queued search that can start, when nothing
// is searching. One held for a moment by a grab follow-up keeps its place
// and the next in line gets the turn; one that cannot start at all leaves
// the line with the reason kept. A started search leaves the line in
// startUpgradeRun. Reports whether it started one.
func (s *Server) upgradeKick() bool {
	q := &s.upgradeQ
	q.kick.Lock()
	defer q.kick.Unlock()
	for _, id := range q.list() {
		if len(s.Core.UpgradeRuns.Running()) > 0 {
			return false
		}
		inst, ok := s.Core.Config.GetInstance(id)
		if !ok {
			q.remove(id)
			continue
		}
		_, _, err := s.startUpgradeRun(inst, false)
		var other errUpgradeOtherBusy
		switch {
		case err == nil:
			return true
		case errors.As(err, &other):
			return false
		case errors.Is(err, errUpgradeFollowing), errors.Is(err, core.ErrUpgradeBusy):
			continue
		default:
			q.remove(id)
			q.fail(id, err.Error())
			log.Printf("upgrade: queued search on %s did not start: %v", inst.Name, err)
		}
	}
	return false
}

// upgradeQueueProblem says why an instance cannot be queued, or "".
func (s *Server) upgradeQueueProblem(inst core.Instance) string {
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		return "not a Radarr or Sonarr instance"
	}
	set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
	if err != nil {
		return "could not read the settings"
	}
	if !configured {
		return "not set up"
	}
	if err := set.Validate(); err != nil {
		return "the saved settings are not valid: " + err.Error()
	}
	if run := s.Core.UpgradeRuns.GetRun(inst.ID); run != nil && run.Running {
		return "searching now"
	}
	return ""
}

type upgradeQueueSkip struct {
	InstanceID string `json:"instanceId"`
	Name       string `json:"name"`
	Why        string `json:"why"`
}

// handleUpgradeQueue puts searches in line, in the order given, and starts
// the first when nothing is searching. Body: {"ids": [...]}.
func (s *Server) handleUpgradeQueue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || len(in.IDs) == 0 || len(in.IDs) > 100 {
		writeError(w, http.StatusBadRequest, "Give the instances to search")
		return
	}
	out := struct {
		Queued  []string           `json:"queued"`
		Skipped []upgradeQueueSkip `json:"skipped"`
		Started bool               `json:"started"`
	}{Queued: []string{}, Skipped: []upgradeQueueSkip{}}
	for _, id := range in.IDs {
		inst, ok := s.Core.Config.GetInstance(id)
		if !ok {
			out.Skipped = append(out.Skipped, upgradeQueueSkip{InstanceID: id, Why: "no such instance"})
			continue
		}
		if why := s.upgradeQueueProblem(inst); why != "" {
			out.Skipped = append(out.Skipped, upgradeQueueSkip{InstanceID: id, Name: inst.Name, Why: why})
			continue
		}
		s.upgradeQ.add(id)
		out.Queued = append(out.Queued, id)
	}
	if len(out.Queued) > 0 {
		log.Printf("upgrade: %d search(es) put in line by hand", len(out.Queued))
		out.Started = s.upgradeKick()
	}
	writeJSON(w, out)
}

// handleUpgradeUnqueue takes an instance out of the line.
func (s *Server) handleUpgradeUnqueue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Core.Config.GetInstance(id); !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	writeJSON(w, map[string]bool{"removed": s.upgradeQ.remove(id)})
}

// upgradeLive is a run going on now, as the summary shows it.
type upgradeLive struct {
	Auto      bool      `json:"auto,omitempty"`
	Started   time.Time `json:"started"`
	Done      int       `json:"done"`
	Total     int       `json:"total"`
	Current   string    `json:"current,omitempty"`
	Grabbed   int       `json:"grabbed"`
	Pool      int       `json:"pool"`
	Remaining int       `json:"remaining"`
}

type upgradeSummary struct {
	InstanceID string `json:"instanceId"`
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Count      int    `json:"count,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Auto       bool   `json:"auto,omitempty"`
	EveryHours int    `json:"everyHours,omitempty"`
	StartAt    string `json:"startAt,omitempty"`
	QuietFrom  string `json:"quietFrom,omitempty"`
	QuietTo    string `json:"quietTo,omitempty"`
	// TitleFilter: only titles containing it are searched.
	TitleFilter string `json:"titleFilter,omitempty"`
	// NextAuto is when the next automatic run is due; nil when off.
	NextAuto *time.Time `json:"nextAuto,omitempty"`
	// Queued is the place in line of a search started by hand, 0 when none;
	// QueueError why the last one queued could not start.
	Queued     int               `json:"queued,omitempty"`
	QueueError string            `json:"queueError,omitempty"`
	Running    *upgradeLive      `json:"running,omitempty"`
	Last       *core.UpgradeLast `json:"last,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// handleUpgradeSummary lists every instance of an app with its Upgrade
// Search state. Reads clonarr's own files and memory only, never an Arr, so
// it answers at once and also for an instance that is down.
func (s *Server) handleUpgradeSummary(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("type")
	if app != "radarr" && app != "sonarr" {
		writeError(w, http.StatusBadRequest, "type must be radarr or sonarr")
		return
	}
	out := []upgradeSummary{}
	now := time.Now()
	for _, inst := range s.Core.Config.Get().Instances {
		if inst.Type != app {
			continue
		}
		e := upgradeSummary{InstanceID: inst.ID, Name: inst.Name, Queued: s.upgradeQ.position(inst.ID), QueueError: s.upgradeQ.err(inst.ID)}
		set, configured, err := s.Core.Library.UpgradeSettingsFor(inst.ID)
		if err != nil {
			e.Error = "could not read the settings"
			out = append(out, e)
			continue
		}
		e.Configured = configured
		if configured {
			e.Count, e.Mode, e.Auto, e.EveryHours, e.StartAt, e.TitleFilter = set.Count, set.Mode, set.Auto, set.EveryHours, set.StartAt, set.TitleFilter
			e.QuietFrom, e.QuietTo = set.QuietFrom, set.QuietTo
			if sc, err := s.Core.Library.UpgradeScheduleFor(inst.ID); err == nil {
				e.NextAuto = core.UpgradeNextAuto(set, sc, now)
			}
		}
		if run := s.Core.UpgradeRuns.GetRun(inst.ID); run != nil && run.Running {
			live := &upgradeLive{Auto: run.Auto, Started: run.Started, Done: run.Done, Total: run.Total,
				Current: run.Current, Pool: run.Pool, Remaining: run.Remaining}
			seen := map[int]bool{}
			for _, g := range run.Grabs {
				if !seen[g.ItemID] {
					seen[g.ItemID] = true
					live.Grabbed++
				}
			}
			e.Running = live
		}
		if last, err := s.Core.Library.UpgradeLastFor(inst.ID); err == nil {
			e.Last = last
		}
		out = append(out, e)
	}
	writeJSON(w, out)
}
