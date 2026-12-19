package api

// tagged.go: which movies or series of an instance carry a tag, and putting
// it on or taking it off, for managing an ignore tag from clonarr.

import (
	"encoding/json"
	"net/http"
	"strings"

	"clonarr/internal/arr"
	"clonarr/internal/core"
)

// taggedMax is the most items one change may touch.
const taggedMax = 20000

type taggedItem struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Year   int    `json:"year,omitempty"`
	Tagged bool   `json:"tagged,omitempty"`
}

type taggedList struct {
	Tag string `json:"tag"`
	// Exists: the Arr has the tag already. Saving makes it when not.
	Exists bool         `json:"exists"`
	Items  []taggedItem `json:"items"`
}

// taggedRead reads the instance's items with whether each carries label.
func taggedRead(client *arr.ArrClient, appType, label string) (taggedList, map[int]taggedItem, int, error) {
	out := taggedList{Tag: label, Items: []taggedItem{}}
	tags, err := client.ListTags()
	if err != nil {
		return out, nil, 0, err
	}
	tagID := 0
	for _, t := range tags {
		if strings.EqualFold(t.Label, label) {
			tagID, out.Exists = t.ID, true
		}
	}
	has := func(ids []int) bool {
		for _, id := range ids {
			if out.Exists && id == tagID {
				return true
			}
		}
		return false
	}
	if appType == "radarr" {
		list, err := client.ListMovies()
		if err != nil {
			return out, nil, 0, err
		}
		for _, m := range list {
			out.Items = append(out.Items, taggedItem{m.ID, m.Title, m.Year, has(m.Tags)})
		}
	} else {
		list, err := client.ListSeries()
		if err != nil {
			return out, nil, 0, err
		}
		for _, m := range list {
			out.Items = append(out.Items, taggedItem{m.ID, m.Title, m.Year, has(m.Tags)})
		}
	}
	byID := make(map[int]taggedItem, len(out.Items))
	for _, it := range out.Items {
		byID[it.ID] = it
	}
	sortLibraryTitles(out.Items, func(it taggedItem) (string, int) { return it.Title, it.Year })
	return out, byID, tagID, nil
}

func (s *Server) taggedInstance(w http.ResponseWriter, r *http.Request) (core.Instance, bool) {
	inst, ok := s.Core.Config.GetInstance(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "Instance not found")
		return inst, false
	}
	if inst.Type != "radarr" && inst.Type != "sonarr" {
		writeError(w, http.StatusBadRequest, "Only Radarr and Sonarr have tags on items")
		return inst, false
	}
	return inst, true
}

// GET /api/instances/{id}/tagged?tag=label
func (s *Server) handleTaggedGet(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.taggedInstance(w, r)
	if !ok {
		return
	}
	label := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tag")))
	if !core.ValidTagLabel(label) {
		writeError(w, http.StatusBadRequest, "A tag can only have letters, digits and -")
		return
	}
	out, _, _, err := taggedRead(core.NewArrClientFor(inst, s.Core.HTTPClient), inst.Type, label)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Could not read "+inst.Name+": "+err.Error())
		return
	}
	writeJSON(w, out)
}

// taggedChange is one item to change, with the title it had when the list
// was read, so a change never lands on another item.
type taggedChange struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
}

// PUT /api/instances/{id}/tagged {tag, add: [{id, title}], remove: [...]}
func (s *Server) handleTaggedPut(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.taggedInstance(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	var in struct {
		Tag    string         `json:"tag"`
		Add    []taggedChange `json:"add"`
		Remove []taggedChange `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	label := strings.ToLower(strings.TrimSpace(in.Tag))
	if !core.ValidTagLabel(label) {
		writeError(w, http.StatusBadRequest, "A tag can only have letters, digits and -")
		return
	}
	if len(in.Add)+len(in.Remove) > taggedMax {
		writeError(w, http.StatusBadRequest, "Too many items in one change")
		return
	}
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	cur, byID, tagID, err := taggedRead(client, inst.Type, label)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Could not read "+inst.Name+": "+err.Error())
		return
	}
	check := func(list []taggedChange) ([]int, bool) {
		ids := make([]int, 0, len(list))
		for _, c := range list {
			it, ok := byID[c.ID]
			if !ok || it.Title != c.Title {
				return nil, false
			}
			ids = append(ids, c.ID)
		}
		return ids, true
	}
	add, okA := check(in.Add)
	remove, okR := check(in.Remove)
	if !okA || !okR {
		writeError(w, http.StatusConflict, inst.Name+" changed since the list was read. Open it again.")
		return
	}
	if len(add) > 0 && !cur.Exists {
		t, err := client.CreateTag(label)
		if err != nil {
			writeError(w, http.StatusBadGateway, "Could not make the tag "+label+": "+err.Error())
			return
		}
		tagID = t.ID
	}
	if err := client.EditTag(inst.Type, add, tagID, true); err != nil {
		writeError(w, http.StatusBadGateway, "Could not tag them: "+err.Error())
		return
	}
	if len(remove) > 0 && cur.Exists {
		if err := client.EditTag(inst.Type, remove, tagID, false); err != nil {
			writeError(w, http.StatusBadGateway, "Tagged, but could not take the tag off: "+err.Error())
			return
		}
	}
	out, _, _, err := taggedRead(client, inst.Type, label)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Saved, but could not read it back: "+err.Error())
		return
	}
	writeJSON(w, out)
}
