package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStaticHandlerETag(t *testing.T) {
	fsys := fstest.MapFS{
		"js/a.js":        {Data: []byte("one")},
		"css/styles.css": {Data: []byte("body{}")},
	}
	h, err := StaticHandler(fsys)
	if err != nil {
		t.Fatal(err)
	}
	get := func(p, inm string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := get("/js/a.js?v=1", "")
	tag := w.Header().Get("ETag")
	if w.Code != 200 || tag == "" || w.Header().Get("Cache-Control") != "no-cache" || w.Body.String() != "one" {
		t.Fatalf("first: %d %q %q %q", w.Code, tag, w.Header().Get("Cache-Control"), w.Body.String())
	}
	if w := get("/js/a.js", tag); w.Code != http.StatusNotModified {
		t.Fatalf("same tag: %d", w.Code)
	}
	if w := get("/js/a.js", `"old"`); w.Code != 200 {
		t.Fatalf("old tag: %d", w.Code)
	}
	if other := get("/css/styles.css", "").Header().Get("ETag"); other == "" || other == tag {
		t.Fatalf("css tag %q", other)
	}
	if w := get("/nope.js", ""); w.Code != 404 || w.Header().Get("ETag") != "" {
		t.Fatalf("missing: %d %q", w.Code, w.Header().Get("ETag"))
	}
}
