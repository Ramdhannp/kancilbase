package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":           {Data: []byte("<div id=root></div>")},
		"assets/index-abc.js":  {Data: []byte("console.log(1)")},
		"assets/index-abc.css": {Data: []byte("body{}")},
	})
	cases := []struct {
		path, want, cache string
		code              int
	}{
		{"/_/", "id=root", "no-cache", 200},
		{"/_/index.html", "id=root", "no-cache", 200},
		{"/_/collections/posts", "id=root", "no-cache", 200}, // navigasi SPA
		{"/_/assets/index-abc.js", "console.log", "immutable", 200},
		{"/_/assets/hilang.js", "", "", 404},
		{"/_/../../etc/passwd", "id=root", "no-cache", 200}, // tidak keluar dari dist
	}
	for _, c := range cases {
		rec := get(t, h, "GET", c.path)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) || !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: %d %q cache=%q", c.path, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	if rec := get(t, h, "POST", "/_/"); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}
	if rec := get(t, h, "GET", "/_/assets/index-abc.css"); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("content-type css: %q", rec.Header().Get("Content-Type"))
	}
}

func TestHandlerWithoutBuild(t *testing.T) {
	h := handler(fstest.MapFS{".gitkeep": {}})
	rec := get(t, h, "GET", "/_/")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "npm run build:embed") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
