// Package webui menyajikan admin UI (hasil build Vite) yang di-embed ke binary di bawah /_/.
//
// Isi dist/ disalin dari ui/dist oleh "npm run build:embed" (folder ui) atau Dockerfile, dan
// disimpan dalam bentuk gzip (<nama>.gz) supaya binary lebih kecil (±0,7 MB). Klien yang
// menerima gzip dilayani byte terkompresi apa adanya dengan Content-Encoding: gzip; klien lain
// dilayani hasil dekompresi. Berkas tanpa akhiran .gz tetap bisa disajikan. Di repo hanya ada
// dist/.gitkeep. Binary yang dibangun tanpa UI tetap jalan dan /_/ menampilkan petunjuk cara
// membangunnya.
package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Prefix path admin UI; sama dengan "base" di ui/vite.config.ts.
const Prefix = "/_/"

//go:embed all:dist
var embedded embed.FS

// Available true bila binary membawa hasil build admin UI.
func Available() bool { return available(dist()) }

func dist() fs.FS {
	sub, _ := fs.Sub(embedded, "dist")
	return sub
}

func available(fsys fs.FS) bool { return exists(fsys, "index.html") }

// exists true bila name ada sebagai berkas biasa, baik tersimpan terkompresi (name.gz) maupun tidak.
func exists(fsys fs.FS, name string) bool {
	for _, n := range []string{name + ".gz", name} {
		if st, err := fs.Stat(fsys, n); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// asset satu berkas UI. gz berisi byte terkompresi bila berkas disimpan sebagai .gz.
type asset struct {
	gz    []byte
	plain []byte // untuk berkas tak terkompresi langsung terisi; untuk .gz diisi saat dibutuhkan
	once  sync.Once
	err   error
	etag  string // ETag varian tanpa encoding
	gzTag string // ETag varian gzip
}

// plainBytes mengembalikan isi tanpa kompresi (dekompresi sekali, lalu di-cache).
func (a *asset) plainBytes() ([]byte, error) {
	if a.gz == nil {
		return a.plain, nil
	}
	a.once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(a.gz))
		if err != nil {
			a.err = err
			return
		}
		defer func() { _ = zr.Close() }() // galat checksum sudah dilaporkan io.ReadAll
		a.plain, a.err = io.ReadAll(zr)
	})
	return a.plain, a.err
}

type store struct {
	fsys   fs.FS
	assets sync.Map // nama → *asset
}

func (s *store) load(name string) (*asset, error) {
	if v, ok := s.assets.Load(name); ok {
		return v.(*asset), nil
	}
	a := &asset{}
	if b, err := fs.ReadFile(s.fsys, name+".gz"); err == nil {
		a.gz = b
		sum := sha256.Sum256(b)
		h := hex.EncodeToString(sum[:8])
		a.etag, a.gzTag = `"`+h+`"`, `"`+h+`-gzip"`
	} else {
		b, err := fs.ReadFile(s.fsys, name)
		if err != nil {
			return nil, err
		}
		a.plain = b
		sum := sha256.Sum256(b)
		a.etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	v, _ := s.assets.LoadOrStore(name, a)
	return v.(*asset), nil
}

// acceptsGzip true bila klien menerima gzip (Accept-Encoding memuat gzip atau *, dengan q > 0).
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		tok, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok != "gzip" && tok != "*" {
			continue
		}
		if q, ok := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(params), " ", ""), "q="); ok {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v == 0 {
				continue
			}
		}
		return true
	}
	return false
}

func contentType(name string) string {
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// serve menulis berkas name dengan negosiasi gzip, ETag, dan dukungan HEAD/If-None-Match/Range.
func (s *store) serve(w http.ResponseWriter, r *http.Request, name, cacheControl string) {
	a, err := s.load(name)
	if err != nil {
		http.Error(w, name+" tidak terbaca", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentType(name))
	h.Set("Cache-Control", cacheControl)
	h.Set("Vary", "Accept-Encoding")
	var body []byte
	if a.gz != nil && acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		h.Set("ETag", a.gzTag)
		body = a.gz
	} else {
		plain, err := a.plainBytes()
		if err != nil {
			http.Error(w, name+" tidak terbaca", http.StatusInternalServerError)
			return
		}
		h.Set("ETag", a.etag)
		body = plain
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
}

// Handler menyajikan admin UI. Path tanpa file (navigasi SPA) dijawab index.html.
func Handler() http.Handler { return handler(dist()) }

func handler(fsys fs.FS) http.Handler {
	st := &store{fsys: fsys}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Admin UI tidak boleh dibingkai situs lain (clickjacking pada aksi superuser). Hanya
		// frame-ancestors: CSP penuh bergantung pada bundel dan dipasang di proxy (lihat
		// site/production/security.md).
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method tidak diizinkan.", http.StatusMethodNotAllowed)
			return
		}
		if !available(fsys) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(missingPage))
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, Prefix)), "/")
		if name == "" || name == "index.html" {
			st.serve(w, r, "index.html", "no-cache")
			return
		}
		if !exists(fsys, name) {
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			st.serve(w, r, "index.html", "no-cache") // navigasi SPA
			return
		}
		cache := "no-cache"
		if strings.HasPrefix(name, "assets/") {
			// Nama file Vite memuat hash isi: aman di-cache selamanya.
			cache = "public, max-age=31536000, immutable"
		}
		st.serve(w, r, name, cache)
	})
}

const missingPage = `<!doctype html><html lang="id"><meta charset="utf-8"><title>KancilBase</title>
<body style="font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem;line-height:1.5">
<h1>Admin UI belum ikut di binary ini</h1>
<p>Server dan API tetap berjalan. Binary ini dibangun tanpa hasil build admin UI.
Bangun UI lalu binary-nya:</p>
<pre style="background:#f3f4f6;padding:1rem;border-radius:.5rem">cd ui &amp;&amp; npm ci &amp;&amp; npm run build:embed
cd .. &amp;&amp; go build ./cmd/kancil</pre>
<p>Image Docker dan binary rilis sudah menyertakan admin UI.</p>
</body></html>`
