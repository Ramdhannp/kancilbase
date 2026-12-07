// Package webui menyajikan admin UI (hasil build Vite) yang di-embed ke binary di bawah /_/.
//
// Isi dist/ disalin dari ui/dist oleh "npm run build:embed" (folder ui) atau Dockerfile; di
// repo hanya ada dist/.gitkeep. Binary yang dibangun tanpa UI tetap jalan dan /_/ menampilkan
// petunjuk cara membangunnya.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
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

func available(fsys fs.FS) bool {
	_, err := fs.Stat(fsys, "index.html")
	return err == nil
}

// Handler menyajikan admin UI. Path tanpa file (navigasi SPA) dijawab index.html.
func Handler() http.Handler { return handler(dist()) }

func handler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			serveIndex(w, r, fsys)
			return
		}
		if st, err := fs.Stat(fsys, name); err != nil || st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			serveIndex(w, r, fsys)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// Nama file Vite memuat hash isi: aman di-cache selamanya.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + name
		files.ServeHTTP(w, r2)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	b, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		http.Error(w, "index.html tidak terbaca", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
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
