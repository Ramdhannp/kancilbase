package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// CORS adalah kebijakan lintas-origin (KANCIL_CORS_ORIGINS). Nilai nil atau kosong = nonaktif: tidak ada
// header CORS sama sekali, dan preflight diperlakukan seperti request biasa.
type CORS struct {
	all     bool
	origins []string        // sesuai urutan konfigurasi, huruf kecil
	set     map[string]bool // origin persis → diizinkan
}

// Metode, header, dan lama cache preflight. Header request yang diizinkan sengaja tetap: Authorization (token
// Bearer), Content-Type (JSON/multipart), dan Last-Event-ID (melanjutkan SSE).
const (
	corsMethods = "GET, HEAD, POST, PUT, PATCH, DELETE"
	corsHeaders = "Authorization, Content-Type, Last-Event-ID"
	corsMaxAge  = 600 // detik
	// Header respons yang boleh dibaca skrip lintas-origin (selain yang aman secara bawaan): id request untuk
	// laporan masalah, Retry-After pada 429, ETag dan Content-Disposition pada berkas.
	corsExpose = "X-Request-Id, Retry-After, ETag, Content-Disposition"
)

// ParseCORS membaca daftar origin dipisah koma: "*" atau origin persis (skema://host[:port], tanpa path),
// mis. "https://app.contoh.id,http://localhost:5173". String kosong menghasilkan nil (nonaktif).
// "*" tidak boleh dicampur dengan origin lain.
func ParseCORS(list string) (*CORS, error) {
	c := &CORS{set: map[string]bool{}}
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if item == "*" {
			c.all = true
			continue
		}
		o, err := normalizeOrigin(item)
		if err != nil {
			return nil, err
		}
		if !c.set[o] {
			c.set[o] = true
			c.origins = append(c.origins, o)
		}
	}
	switch {
	case c.all && len(c.origins) > 0:
		return nil, fmt.Errorf("“*” tidak boleh dicampur dengan origin lain; pakai “*” saja atau daftar origin persis")
	case !c.all && len(c.origins) == 0:
		return nil, nil
	}
	return c, nil
}

// normalizeOrigin: origin persis berskema http/https, tanpa path, query, atau fragment; garis miring di akhir
// dibuang dan hasilnya huruf kecil (browser mengirim Origin dalam bentuk itu).
func normalizeOrigin(s string) (string, error) {
	bad := fmt.Errorf("origin %q tidak valid: pakai skema://host[:port] tanpa path, mis. https://app.contoh.id", s)
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Host, "*") {
		return "", bad
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", bad
		}
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// Enabled melaporkan apakah ada origin yang diizinkan.
func (c *CORS) Enabled() bool { return c != nil && (c.all || len(c.origins) > 0) }

// String isi konfigurasi untuk pesan startup: "*", daftar origin, atau "" bila nonaktif.
func (c *CORS) String() string {
	switch {
	case !c.Enabled():
		return ""
	case c.all:
		return "*"
	}
	return strings.Join(c.origins, ", ")
}

// covers: path yang boleh diberi header CORS. /api/admin/* (termasuk setup) dan admin UI /_/ tidak pernah:
// keduanya hanya untuk origin server sendiri. Selebihnya (REST, realtime, berkas, plugin, dan endpoint
// routerAdd) ikut kebijakan yang sama.
func (c *CORS) covers(path string) bool {
	switch {
	case path == "/api/admin" || strings.HasPrefix(path, "/api/admin/"):
		return false
	case path == "/_" || strings.HasPrefix(path, "/_/"):
		return false
	}
	return true
}

// allowed menentukan nilai Access-Control-Allow-Origin untuk origin permintaan ("" = tidak diizinkan).
func (c *CORS) allowed(origin string) string {
	if c.all {
		return "*"
	}
	if c.set[strings.ToLower(origin)] {
		return origin
	}
	return ""
}

// Middleware memasang header CORS pada respons dan menjawab preflight. "*" tidak pernah dipasangkan dengan
// Access-Control-Allow-Credentials; origin persis dipantulkan bersama "Vary: Origin" dan boleh membawa kredensial.
func (c *CORS) Middleware(next http.Handler) http.Handler {
	if !c.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !c.covers(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		if !c.all {
			// Jawaban bergantung pada Origin: cache bersama tidak boleh memakai jawaban satu origin untuk origin lain.
			h.Add("Vary", "Origin")
		}
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		allow := c.allowed(origin)
		preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
		if allow == "" {
			if preflight {
				writeError(w, http.StatusForbidden, "Origin tidak diizinkan.", map[string]any{"code": "cors_origin_denied"})
				return
			}
			next.ServeHTTP(w, r) // permintaan tetap diproses; peramban yang menolak membaca hasilnya tanpa header
			return
		}
		h.Set("Access-Control-Allow-Origin", allow)
		if !c.all {
			h.Set("Access-Control-Allow-Credentials", "true")
		}
		if preflight {
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			h.Set("Access-Control-Allow-Methods", corsMethods)
			h.Set("Access-Control-Allow-Headers", corsHeaders)
			h.Set("Access-Control-Max-Age", strconv.Itoa(corsMaxAge))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.Set("Access-Control-Expose-Headers", corsExpose)
		next.ServeHTTP(w, r)
	})
}
