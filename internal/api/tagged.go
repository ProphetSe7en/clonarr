package api

// tagged.go: which movies or series of an instance carry a tag, and putting
// it on or taking it off, for managing an ignore tag from clonarr.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"clonarr/internal/arr"
	"clonarr/internal/core"
)

// taggedMax is the most items one change may touch; taggedChunk how many
// go to the Arr's editor in one call, so a large change does not time out.
const (
	taggedMax   = 100000
	taggedChunk = 500
)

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
	// Warning: saved, but something did not come out as asked.
	Warning string `json:"warning,omitempty"`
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

// taggedSearchTag refuses the Upgrade Search tag of the instance: changing
// it by hand would lose track of what this turn already searched.
func (s *Server) taggedSearchTag(w http.ResponseWriter, inst core.Instance, label string) bool {
	search := core.UpgradeDefaultSearchTag
	if s.Core.Library != nil {
		if set, _, err := s.Core.Library.UpgradeSettingsFor(inst.ID); err == nil {
			search = set.SearchTag
		}
	}
	if label == search || label == core.UpgradeDefaultSearchTag {
		writeError(w, http.StatusBadRequest, label+" is the Upgrade Search tag of "+inst.Name+": it marks what was searched this turn and is kept by Upgrade Search itself")
		return false
	}
	return true
}

// taggedEdit adds or takes off the tag in parts.
func taggedEdit(client *arr.ArrClient, appType string, ids []int, tagID int, add bool) error {
	for start := 0; start < len(ids); start += taggedChunk {
		end := min(start+taggedChunk, len(ids))
		if err := client.EditTag(appType, ids[start:end], tagID, add); err != nil {
			return err
		}
	}
	return nil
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
	if !s.taggedSearchTag(w, inst, label) {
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
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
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
	if !s.taggedSearchTag(w, inst, label) {
		return
	}
	if len(in.Add)+len(in.Remove) > taggedMax {
		writeError(w, http.StatusBadRequest, "Too many items in one change; save it in parts")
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
	if err := taggedEdit(client, inst.Type, add, tagID, true); err != nil {
		writeError(w, http.StatusBadGateway, "Could not tag them: "+err.Error()+". Some may be tagged; open the list again to see.")
		return
	}
	if len(remove) > 0 && cur.Exists {
		if err := taggedEdit(client, inst.Type, remove, tagID, false); err != nil {
			writeError(w, http.StatusBadGateway, "Tagged, but could not take the tag off: "+err.Error()+". Open the list again to see where it stands.")
			return
		}
	}
	out, _, _, err := taggedRead(client, inst.Type, label)
	if err != nil {
		writeJSON(w, taggedList{Tag: label, Exists: true, Items: []taggedItem{}, Warning: "Saved, but could not read it back to check: " + err.Error()})
		return
	}
	// Something else editing the same items at the same moment can undo a
	// change: say so rather than claim it all went in.
	want := map[int]bool{}
	for _, id := range add {
		want[id] = true
	}
	missed := 0
	for _, it := range out.Items {
		if v, ok := want[it.ID]; ok && v != it.Tagged {
			missed++
		}
	}
	for _, id := range remove {
		for _, it := range out.Items {
			if it.ID == id && it.Tagged {
				missed++
			}
		}
	}
	if missed > 0 {
		out.Warning = fmt.Sprintf("%d did not change as asked, perhaps because something else edited them at the same time; open the list again and save once more", missed)
	}
	writeJSON(w, out)
}
