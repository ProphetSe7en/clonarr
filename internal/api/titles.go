package api

// titles.go: the titles of an instance's library, for the Find button of a
// title filter. Read from the Arr each time.

import (
	"net/http"
	"sort"
	"strings"

	"clonarr/internal/core"
)

type libraryTitle struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
}

// GET /api/instances/{id}/titles: every movie or series of the instance, by
// title.
func (s *Server) handleInstanceTitles(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	out := []libraryTitle{}
	switch inst.Type {
	case "radarr":
		list, err := client.ListMovies()
		if err != nil {
			writeError(w, http.StatusBadGateway, "Could not read the movies: "+err.Error())
			return
		}
		for _, m := range list {
			out = append(out, libraryTitle{m.ID, m.Title, m.Year})
		}
	case "sonarr":
		list, err := client.ListSeries()
		if err != nil {
			writeError(w, http.StatusBadGateway, "Could not read the series: "+err.Error())
			return
		}
		for _, m := range list {
			out = append(out, libraryTitle{m.ID, m.Title, m.Year})
		}
	default:
		writeError(w, http.StatusBadRequest, "Only Radarr and Sonarr have titles")
		return
	}
	sortLibraryTitles(out, func(it libraryTitle) (string, int) { return it.Title, it.Year })
	writeJSON(w, out)
}

// sortLibraryTitles sorts by title, capitals aside, then year.
func sortLibraryTitles[T any](list []T, key func(T) (string, int)) {
	sort.SliceStable(list, func(i, j int) bool {
		ta, ya := key(list[i])
		tb, yb := key(list[j])
		if a, b := strings.ToLower(ta), strings.ToLower(tb); a != b {
			return a < b
		}
		return ya < yb
	})
}
