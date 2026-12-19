package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"clonarr/internal/core"
)

// Managing a tag: the list says who has it; saving makes the tag when it is
// missing, adds and removes it, and refuses ids whose title changed.
func TestTaggedManage(t *testing.T) {
	var mu sync.Mutex
	var edits []string
	tags := `[{"id":5,"label":"other"}]`
	movies := map[int]string{1: "Alien", 2: "Heat", 3: "Aliens"}
	movieTags := map[int][]int{1: {5}, 2: {}, 3: {}}
	arrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/tag") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(tags))
		case strings.HasSuffix(r.URL.Path, "/tag") && r.Method == http.MethodPost:
			tags = `[{"id":5,"label":"other"},{"id":9,"label":"keep-off"}]`
			_, _ = w.Write([]byte(`{"id":9,"label":"keep-off"}`))
		case strings.HasSuffix(r.URL.Path, "/movie/editor"):
			b, _ := io.ReadAll(r.Body)
			edits = append(edits, string(b))
			var in struct {
				MovieIDs  []int  `json:"movieIds"`
				Tags      []int  `json:"tags"`
				ApplyTags string `json:"applyTags"`
			}
			_ = json.Unmarshal(b, &in)
			for _, id := range in.MovieIDs {
				if in.ApplyTags == "add" {
					movieTags[id] = append(movieTags[id], in.Tags...)
				} else {
					movieTags[id] = nil
				}
			}
			_, _ = w.Write([]byte(`[]`))
		case strings.HasSuffix(r.URL.Path, "/movie"):
			var out []map[string]any
			for id, title := range movies {
				out = append(out, map[string]any{"id": id, "title": title, "tags": movieTags[id]})
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer arrSrv.Close()
	app := setupTestApp(t)
	app.HTTPClient = &http.Client{Timeout: 2 * time.Second}
	s := &Server{Core: app}
	inst, err := app.Config.AddInstance(core.Instance{Name: "Radarr", Type: "radarr", URL: arrSrv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(tag string) (int, taggedList) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/instances/"+inst.ID+"/tagged?tag="+tag, nil)
		req.SetPathValue("id", inst.ID)
		s.handleTaggedGet(rec, req)
		var out taggedList
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	put := func(body string) (int, taggedList) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/instances/"+inst.ID+"/tagged", strings.NewReader(body))
		req.SetPathValue("id", inst.ID)
		s.handleTaggedPut(rec, req)
		var out taggedList
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, out := get("Keep-Off"); code != 200 || out.Exists || len(out.Items) != 3 || out.Items[0].Title != "Alien" || out.Items[0].Tagged {
		t.Fatalf("list: %d %+v", code, out)
	}
	if code, _ := get("bad%20tag"); code != http.StatusBadRequest {
		t.Fatalf("bad label: %d", code)
	}
	// A title that does not match what is there now: nothing changes.
	if code, _ := put(`{"tag":"keep-off","add":[{"id":2,"title":"Heat 2"}]}`); code != http.StatusConflict || len(edits) != 0 {
		t.Fatalf("changed title: %d %v", code, edits)
	}
	code, out := put(`{"tag":"keep-off","add":[{"id":2,"title":"Heat"},{"id":3,"title":"Aliens"}]}`)
	if code != 200 || !out.Exists || len(edits) != 1 {
		t.Fatalf("add: %d %+v %v", code, out, edits)
	}
	tagged := map[string]bool{}
	for _, it := range out.Items {
		tagged[it.Title] = it.Tagged
	}
	if !tagged["Heat"] || !tagged["Aliens"] || tagged["Alien"] {
		t.Fatalf("after add: %v", tagged)
	}
	if code, _ := put(`{"tag":"keep-off","remove":[{"id":3,"title":"Aliens"}]}`); code != 200 || len(edits) != 2 || !strings.Contains(edits[1], `"remove"`) {
		t.Fatalf("remove: %d %v", code, edits)
	}
	// The Upgrade Search tag is not for managing by hand.
	if code, _ := get(core.UpgradeDefaultSearchTag); code != http.StatusBadRequest {
		t.Fatalf("search tag list: %d", code)
	}
	if code, _ := put(`{"tag":"` + core.UpgradeDefaultSearchTag + `","add":[{"id":2,"title":"Heat"}]}`); code != http.StatusBadRequest || len(edits) != 2 {
		t.Fatalf("search tag save: %d %v", code, edits)
	}
}
