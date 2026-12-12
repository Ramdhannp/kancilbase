package webui

import (
	"bytes"
	"compress/gzip"
	"io"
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

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("bukan gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func getEnc(t *testing.T, h http.Handler, method, path, acceptEncoding string, extra map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// UI tersimpan sebagai .gz di binary: klien yang menerima gzip dilayani byte terkompresi apa
// adanya; klien lain dilayani hasil dekompresi. Perilaku lain (cache, SPA, 404) tidak berubah.
func TestHandlerGzipStorage(t *testing.T) {
	const index, js, css = "<div id=root></div>", "console.log('halo dunia')", "body{margin:0}"
	h := handler(fstest.MapFS{
		"index.html.gz":           {Data: gz(t, index)},
		"assets/index-abc.js.gz":  {Data: gz(t, js)},
		"assets/index-abc.css.gz": {Data: gz(t, css)},
	})

	t.Run("klien gzip dapat byte terkompresi", func(t *testing.T) {
		for _, ae := range []string{"gzip", "gzip, deflate, br", "br, gzip;q=0.8", "*", "GZIP"} {
			rec := getEnc(t, h, "GET", "/_/assets/index-abc.js", ae, nil)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("ae=%q: %d enc=%q", ae, rec.Code, rec.Header().Get("Content-Encoding"))
			}
			if got := gunzip(t, rec.Body.Bytes()); got != js {
				t.Fatalf("ae=%q isi: %q", ae, got)
			}
			if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") || rec.Header().Get("Vary") != "Accept-Encoding" {
				t.Errorf("ae=%q header: cache=%q vary=%q", ae, rec.Header().Get("Cache-Control"), rec.Header().Get("Vary"))
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
				t.Errorf("content-type: %q", ct)
			}
		}
	})

	t.Run("klien tanpa gzip dapat isi asli", func(t *testing.T) {
		for _, ae := range []string{"", "identity", "br", "gzip;q=0", "gzip; q=0.0, br"} {
			rec := getEnc(t, h, "GET", "/_/assets/index-abc.js", ae, nil)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" {
				t.Fatalf("ae=%q: %d enc=%q", ae, rec.Code, rec.Header().Get("Content-Encoding"))
			}
			if rec.Body.String() != js {
				t.Fatalf("ae=%q isi: %q", ae, rec.Body.String())
			}
			if rec.Header().Get("Vary") != "Accept-Encoding" {
				t.Errorf("ae=%q: Vary harus ada juga pada respons tanpa encoding", ae)
			}
		}
	})

	t.Run("index dan fallback SPA", func(t *testing.T) {
		for _, p := range []string{"/_/", "/_/index.html", "/_/collections/posts"} {
			rec := getEnc(t, h, "GET", p, "gzip", nil)
			if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("Content-Encoding") != "gzip" || gunzip(t, rec.Body.Bytes()) != index {
				t.Errorf("gzip %s: %d cache=%q", p, rec.Code, rec.Header().Get("Cache-Control"))
			}
			rec = getEnc(t, h, "GET", p, "", nil)
			if rec.Code != 200 || rec.Body.String() != index || rec.Header().Get("Content-Encoding") != "" {
				t.Errorf("plain %s: %d %q", p, rec.Code, rec.Body.String())
			}
		}
		if rec := getEnc(t, h, "GET", "/_/assets/hilang.js", "gzip", nil); rec.Code != 404 {
			t.Errorf("asset hilang: %d", rec.Code)
		}
		if rec := getEnc(t, h, "GET", "/_/assets/index-abc.css", "", nil); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") || rec.Body.String() != css {
			t.Errorf("css: %q %q", rec.Header().Get("Content-Type"), rec.Body.String())
		}
	})

	t.Run("ETag berbeda per varian dan If-None-Match menghasilkan 304", func(t *testing.T) {
		z := getEnc(t, h, "GET", "/_/assets/index-abc.js", "gzip", nil)
		p := getEnc(t, h, "GET", "/_/assets/index-abc.js", "", nil)
		zt, pt := z.Header().Get("ETag"), p.Header().Get("ETag")
		if zt == "" || pt == "" || zt == pt {
			t.Fatalf("ETag harus ada dan berbeda: gzip=%q plain=%q", zt, pt)
		}
		if rec := getEnc(t, h, "GET", "/_/assets/index-abc.js", "gzip", map[string]string{"If-None-Match": zt}); rec.Code != 304 || rec.Body.Len() != 0 {
			t.Errorf("gzip If-None-Match: %d len=%d", rec.Code, rec.Body.Len())
		}
		if rec := getEnc(t, h, "GET", "/_/assets/index-abc.js", "", map[string]string{"If-None-Match": pt}); rec.Code != 304 {
			t.Errorf("plain If-None-Match: %d", rec.Code)
		}
		// ETag varian gzip tidak boleh mencocokkan permintaan tanpa gzip.
		if rec := getEnc(t, h, "GET", "/_/assets/index-abc.js", "", map[string]string{"If-None-Match": zt}); rec.Code != 200 {
			t.Errorf("ETag gzip dipakai untuk varian plain: %d", rec.Code)
		}
	})

	t.Run("HEAD tanpa body", func(t *testing.T) {
		rec := getEnc(t, h, "HEAD", "/_/assets/index-abc.js", "gzip", nil)
		if rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("HEAD: %d len=%d enc=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Encoding"))
		}
	})
}

// Berkas tak terkompresi (mis. build lama atau tes) tetap disajikan apa adanya, juga untuk klien gzip.
func TestHandlerPlainFilesIgnoreGzip(t *testing.T) {
	h := handler(fstest.MapFS{"index.html": {Data: []byte("halo")}})
	rec := getEnc(t, h, "GET", "/_/", "gzip", nil)
	if rec.Code != 200 || rec.Body.String() != "halo" || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("%d %q enc=%q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Encoding"))
	}
}

func TestHandlerCorruptGzip(t *testing.T) {
	h := handler(fstest.MapFS{"index.html.gz": {Data: []byte("bukan gzip")}})
	if rec := getEnc(t, h, "GET", "/_/", "", nil); rec.Code != 500 {
		t.Fatalf("klien plain dengan gzip rusak: %d", rec.Code)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for ae, want := range map[string]bool{
		"": false, "gzip": true, "deflate, gzip": true, "br": false, "*": true,
		"gzip;q=0": false, "gzip; q=0": false, "gzip;q=0.5": true, "identity;q=1, gzip;q=0": false,
	} {
		req := httptest.NewRequest("GET", "/", nil)
		if ae != "" {
			req.Header.Set("Accept-Encoding", ae)
		}
		if got := acceptsGzip(req); got != want {
			t.Errorf("Accept-Encoding %q: %v, harap %v", ae, got, want)
		}
	}
}

// Audit #192: admin UI tidak boleh dibingkai situs lain, termasuk pada respons 404/405/503.
func TestHandlerForbidsFraming(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"ada build":   {"index.html": {Data: []byte("halo")}, "assets/a.js": {Data: []byte("x")}},
		"tanpa build": {".gitkeep": {}},
	} {
		h := handler(fsys)
		for _, tc := range []struct{ method, path string }{{"GET", "/_/"}, {"GET", "/_/assets/a.js"}, {"GET", "/_/assets/hilang.js"}, {"POST", "/_/"}} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
				t.Errorf("%s %s %s: X-Frame-Options = %q", name, tc.method, tc.path, got)
			}
			if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'none'") {
				t.Errorf("%s %s %s: CSP = %q", name, tc.method, tc.path, got)
			}
		}
	}
}
