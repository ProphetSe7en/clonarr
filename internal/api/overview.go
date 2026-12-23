package api

// overview.go: the Overview page. GET /api/overview/{id} reads one
// instance's library (kept for overviewTTL; ?refresh=1 reads again), and
// the cards per app are kept under /api/overview/cards/{app}.
// Read only towards the Arr.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"clonarr/internal/core"
)

const (
	overviewTTL = 30 * time.Minute
	// overviewBudget is how long Sonarr's episode files may take, after the
	// series list. Sonarr reads every series' episode files, so a big library
	// takes a while.
	overviewBudget = 4 * time.Minute
)

// overviewJob is a read in progress or just ended. The read runs on its
// own, so a big Sonarr library is not cut off by the server's write
// timeout: the page asks again until it is done.
type overviewJob struct {
	arr  core.LibraryIdentity // the Arr it was read from
	done chan struct{}
	data *core.OverviewData
	err  error
	at   time.Time
}

var overviewJobs = struct {
	sync.Mutex
	m map[string]*overviewJob
}{m: map[string]*overviewJob{}}

// overviewFresh says whether an ended job may still be served: a full read
// for overviewTTL, a partial one (series not read) or an error briefly.
func overviewFresh(j *overviewJob, refresh bool) bool {
	select {
	case <-j.done:
	default:
		return true // still reading: wait for it
	}
	age := time.Since(j.at)
	if age < 10*time.Second {
		return true
	}
	if refresh {
		return false
	}
	if j.err != nil || j.data.Failed > 0 {
		return age < 2*time.Minute
	}
	return age < overviewTTL
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		writeError(w, http.StatusBadRequest, "Only Radarr and Sonarr have an overview")
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	overviewJobs.Lock()
	// Drop what is kept for instances that are gone.
	for id := range overviewJobs.m {
		if _, ok := s.Core.Config.GetInstance(id); !ok {
			delete(overviewJobs.m, id)
		}
	}
	j := overviewJobs.m[inst.ID]
	if j == nil || j.arr != core.IdentityOf(inst) || !overviewFresh(j, refresh) {
		j = &overviewJob{arr: core.IdentityOf(inst), done: make(chan struct{})}
		overviewJobs.m[inst.ID] = j
		synced := map[int]bool{}
		for _, rule := range s.Core.Config.Get().AutoSync.Rules {
			if rule.InstanceID == inst.ID && rule.Enabled {
				synced[rule.ArrProfileID] = true
			}
		}
		go func(j *overviewJob) {
			defer close(j.done)
			defer func() {
				if p := recover(); p != nil {
					j.err = fmt.Errorf("the read stopped unexpectedly")
					log.Printf("overview: read %s panicked: %v", inst.Name, p)
				}
				j.at = time.Now()
			}()
			client := core.NewArrClientFor(inst, s.Core.HTTPClient).WithLongReads()
			j.data, j.err = core.ReadOverview(client, inst, synced, overviewBudget)
			if j.err != nil {
				log.Printf("overview: read %s: %v", inst.Name, j.err)
			}
		}(j)
	}
	overviewJobs.Unlock()
	select {
	case <-j.done:
	case <-time.After(20 * time.Second):
		writeJSON(w, map[string]bool{"reading": true})
		return
	case <-r.Context().Done():
		return
	}
	if j.err != nil {
		writeError(w, http.StatusBadGateway, "Could not read "+inst.Name+": "+j.err.Error())
		return
	}
	writeJSON(w, j.data)
}

func (s *Server) handleOverviewCardsGet(w http.ResponseWriter, r *http.Request) {
	oc, err := s.Core.Library.OverviewCardsGet()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the Overview cards")
		return
	}
	writeJSON(w, oc)
}

func (s *Server) handleOverviewCardsPut(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if app != "radarr" && app != "sonarr" {
		writeError(w, http.StatusBadRequest, "The app must be radarr or sonarr")
		return
	}
	var cards []core.OverviewCard
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&cards); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if cards == nil {
		cards = []core.OverviewCard{}
	}
	for i := range cards {
		for _, l := range []*[]string{&cards[i].Props, &cards[i].Tags, &cards[i].NotProps, &cards[i].NotTags} {
			if *l == nil {
				*l = []string{}
			}
		}
	}
	if err := core.ValidateOverviewCards(cards); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Core.Library.OverviewCardsSet(app, cards); err != nil {
		log.Printf("overview: save the cards: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not save the Overview cards")
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}
