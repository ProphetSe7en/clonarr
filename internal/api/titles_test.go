package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"clonarr/internal/core"
)

// Find lists the instance's titles from the Arr, by title.
func TestInstanceTitles(t *testing.T) {
	arrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/movie"):
			_, _ = w.Write([]byte(`[{"id":2,"title":"heat","year":1995},{"id":1,"title":"Alien","year":1979},{"id":3,"title":"Heat","year":1986}]`))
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
	get := func(id string) (int, []libraryTitle) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/instances/"+id+"/titles", nil)
		req.SetPathValue("id", id)
		s.handleInstanceTitles(rec, req)
		var out []libraryTitle
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := get(inst.ID)
	if code != http.StatusOK || len(out) != 3 || out[0].Title != "Alien" || out[1].Year != 1986 || out[2].Year != 1995 {
		t.Fatalf("titles: %d %+v", code, out)
	}
	if code, _ := get("nope"); code != http.StatusNotFound {
		t.Fatalf("unknown instance: %d", code)
	}
}
