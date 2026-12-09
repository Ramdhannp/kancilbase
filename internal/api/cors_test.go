package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/api"
)

// withCORS memasang kebijakan CORS pada server uji (server baru di atas Server yang sama).
func (e *testEnv) withCORS(origins string) {
	e.t.Helper()
	c, err := api.ParseCORS(origins)
	if err != nil {
		e.t.Fatal(err)
	}
	e.api.CORS = c
	e.srv = httptest.NewServer(e.api.Handler())
	e.t.Cleanup(e.srv.Close)
}

func (e *testEnv) corsReq(method, path string, hdr map[string]string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func preflight(origin string) map[string]string {
	return map[string]string{
		"Origin":                         origin,
		"Access-Control-Request-Method":  "PATCH",
		"Access-Control-Request-Headers": "authorization, content-type",
	}
}

func TestParseCORS(t *testing.T) {
	for _, ok := range []string{"", " , ", "*", "https://app.contoh.id", "https://app.contoh.id/", "http://localhost:5173, https://a.id", "HTTPS://App.Contoh.ID"} {
		if _, err := api.ParseCORS(ok); err != nil {
			t.Errorf("ParseCORS(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"app.contoh.id", "https://app.contoh.id/path", "https://*.contoh.id", "ftp://x.id", "https://", "https://a.id:99999",
		"https://a.id?x=1", "*,https://a.id", "https://u:p@a.id", "null"} {
		if _, err := api.ParseCORS(bad); err == nil {
			t.Errorf("ParseCORS(%q) diterima", bad)
		}
	}
	if c, _ := api.ParseCORS(""); c.Enabled() || c.String() != "" {
		t.Error("kosong harus nonaktif")
	}
	if c, _ := api.ParseCORS("https://a.id/, https://b.id,https://a.id"); c.String() != "https://a.id, https://b.id" {
		t.Errorf("String = %q", c.String())
	}
}

// Bawaan (kosong): tidak ada header CORS sama sekali, dan preflight tidak dijawab khusus.
func TestCORSDisabledByDefault(t *testing.T) {
	e := newEnv(t)
	resp := e.corsReq("GET", "/api/health", map[string]string{"Origin": "https://app.contoh.id"})
	for k := range resp.Header {
		if strings.HasPrefix(k, "Access-Control-") {
			t.Errorf("header CORS %s muncul tanpa setelan", k)
		}
	}
	if resp.Header.Get("Vary") != "" {
		t.Errorf("Vary = %q", resp.Header.Get("Vary"))
	}
	if resp = e.corsReq("OPTIONS", "/api/health", preflight("https://app.contoh.id")); resp.StatusCode == 204 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("preflight dijawab walau CORS nonaktif: %d", resp.StatusCode)
	}
}

func TestCORSExactOrigins(t *testing.T) {
	e := newEnv(t)
	e.withCORS("https://app.contoh.id, http://localhost:5173")

	// Origin diizinkan: dipantulkan, Vary: Origin, kredensial boleh.
	resp := e.corsReq("GET", "/api/health", map[string]string{"Origin": "https://app.contoh.id"})
	h := resp.Header
	if h.Get("Access-Control-Allow-Origin") != "https://app.contoh.id" || h.Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(h.Get("Vary"), "Origin") || !strings.Contains(h.Get("Access-Control-Expose-Headers"), "X-Request-Id") {
		t.Fatalf("origin diizinkan: %v", h)
	}
	if resp = e.corsReq("GET", "/api/health", map[string]string{"Origin": "http://localhost:5173"}); resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("origin kedua: %v", resp.Header)
	}

	// Origin ditolak: permintaan tetap berjalan, tanpa header CORS (Vary tetap ada agar cache tidak tertukar).
	for _, bad := range []string{"https://jahat.id", "https://app.contoh.id.jahat.id", "http://app.contoh.id", "https://app.contoh.id:8443", "null"} {
		resp = e.corsReq("GET", "/api/health", map[string]string{"Origin": bad})
		if resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("origin %q: %d %v", bad, resp.StatusCode, resp.Header)
		}
		if !strings.Contains(resp.Header.Get("Vary"), "Origin") {
			t.Errorf("origin %q: Vary = %q", bad, resp.Header.Get("Vary"))
		}
	}
	// Tanpa Origin (bukan permintaan lintas-origin): tidak ada header CORS, tetap Vary.
	resp = e.corsReq("GET", "/api/health", nil)
	if resp.Header.Get("Access-Control-Allow-Origin") != "" || !strings.Contains(resp.Header.Get("Vary"), "Origin") {
		t.Errorf("tanpa Origin: %v", resp.Header)
	}

	// Preflight diizinkan.
	resp = e.corsReq("OPTIONS", "/api/collections/posts/records/abc", preflight("https://app.contoh.id"))
	h = resp.Header
	if resp.StatusCode != 204 || h.Get("Access-Control-Allow-Origin") != "https://app.contoh.id" ||
		h.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type, Last-Event-ID" ||
		h.Get("Access-Control-Max-Age") != "600" || h.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight: %d %v", resp.StatusCode, h)
	}
	for _, m := range []string{"GET", "POST", "PATCH", "DELETE"} {
		if !strings.Contains(h.Get("Access-Control-Allow-Methods"), m) {
			t.Errorf("metode %s tidak diizinkan: %q", m, h.Get("Access-Control-Allow-Methods"))
		}
	}
	vary := strings.Join(h.Values("Vary"), ", ")
	for _, v := range []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"} {
		if !strings.Contains(vary, v) {
			t.Errorf("Vary tanpa %s: %q", v, vary)
		}
	}
	// Preflight dari origin yang ditolak: 403 tanpa header CORS.
	resp = e.corsReq("OPTIONS", "/api/health", preflight("https://jahat.id"))
	if resp.StatusCode != 403 || resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Methods") != "" {
		t.Fatalf("preflight ditolak: %d %v", resp.StatusCode, resp.Header)
	}
	// OPTIONS biasa (tanpa Access-Control-Request-Method) bukan preflight.
	resp = e.corsReq("OPTIONS", "/api/health", map[string]string{"Origin": "https://app.contoh.id"})
	if resp.Header.Get("Access-Control-Allow-Methods") != "" {
		t.Errorf("OPTIONS biasa dijawab sebagai preflight: %v", resp.Header)
	}
}

// "*": semua origin, tidak pernah bersama kredensial dan tanpa pantulan.
func TestCORSWildcardNeverWithCredentials(t *testing.T) {
	e := newEnv(t)
	e.withCORS("*")
	resp := e.corsReq("GET", "/api/health", map[string]string{"Origin": "https://siapa-saja.id"})
	h := resp.Header
	if h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("wildcard: %v", h)
	}
	resp = e.corsReq("OPTIONS", "/api/health", preflight("https://siapa-saja.id"))
	h = resp.Header
	if resp.StatusCode != 204 || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" || h.Get("Access-Control-Max-Age") == "" {
		t.Fatalf("preflight wildcard: %d %v", resp.StatusCode, h)
	}
}

// /api/admin/* (termasuk setup dan preflight-nya) dan /_/ tidak pernah diberi header CORS.
func TestCORSNeverOnAdminOrUI(t *testing.T) {
	for _, origins := range []string{"https://app.contoh.id", "*"} {
		e := newEnv(t)
		e.withCORS(origins)
		for _, path := range []string{"/api/admin/collections", "/api/admin/setup", "/api/admin/settings/logs", "/_/", "/_/index.html", "/_"} {
			for _, method := range []string{"GET", "OPTIONS"} {
				hdr := map[string]string{"Origin": "https://app.contoh.id"}
				if method == "OPTIONS" {
					hdr = preflight("https://app.contoh.id")
				}
				resp := e.corsReq(method, path, hdr)
				for k := range resp.Header {
					if strings.HasPrefix(k, "Access-Control-") {
						t.Errorf("[%s] %s %s: header %s", origins, method, path, k)
					}
				}
				if method == "OPTIONS" && resp.StatusCode == 204 && path != "/_/" && path != "/_/index.html" {
					t.Errorf("[%s] preflight %s dijawab 204", origins, path)
				}
			}
		}
	}
}

// Endpoint di luar /api/ (routerAdd mengisi path bebas) ikut kebijakan yang sama dengan /api/*.
func TestCORSAppliesToCustomAndUnknownPaths(t *testing.T) {
	e := newEnv(t)
	e.withCORS("https://app.contoh.id")
	resp := e.corsReq("GET", "/halo-kustom", map[string]string{"Origin": "https://app.contoh.id"})
	if resp.Header.Get("Access-Control-Allow-Origin") != "https://app.contoh.id" {
		t.Fatalf("path kustom: %d %v", resp.StatusCode, resp.Header)
	}
	resp = e.corsReq("OPTIONS", "/api/plugins/midtrans/webhook", preflight("https://app.contoh.id"))
	if resp.StatusCode != 204 {
		t.Fatalf("preflight plugin: %d", resp.StatusCode)
	}
}

func TestCORSOnSSE(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.setRule("posts", "view", "@public")
	e.withCORS("https://app.contoh.id")
	startRealtime(e)
	c := e.sse("posts", map[string]string{"Origin": "https://app.contoh.id", "Last-Event-ID": "0"})
	h := c.resp.Header
	if h.Get("Access-Control-Allow-Origin") != "https://app.contoh.id" || !strings.Contains(h.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE: %v", h)
	}
	resp := e.corsReq("OPTIONS", "/api/realtime?topics=posts", map[string]string{
		"Origin": "https://app.contoh.id", "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "last-event-id, authorization"})
	if resp.StatusCode != 204 || !strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Last-Event-ID") {
		t.Fatalf("preflight SSE: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestCORSOnFileDownload(t *testing.T) {
	e := newPublicEnv(t)
	c, err := api.ParseCORS("https://app.contoh.id")
	if err != nil {
		t.Fatal(err)
	}
	e.api.CORS = c
	e.testEnv.srv = httptest.NewServer(e.api.Handler())
	t.Cleanup(e.testEnv.srv.Close)

	id := e.uploadGaleri(userA, pngBytes, "a.png")
	e.attachGaleri(userA, id)
	r := e.get("GET", "/api/files/"+id, map[string]string{"Origin": "https://app.contoh.id"})
	if r.code != 200 || r.hdr.Get("Access-Control-Allow-Origin") != "https://app.contoh.id" || !strings.Contains(r.hdr.Get("Vary"), "Origin") {
		t.Fatalf("unduh publik: %d %v", r.code, r.hdr)
	}
	if !strings.Contains(r.hdr.Get("Access-Control-Expose-Headers"), "ETag") {
		t.Errorf("ETag tidak diekspos: %v", r.hdr)
	}
	// Tanpa origin yang diizinkan: berkas tetap terkirim (bukan urusan server), tanpa header CORS.
	r = e.get("GET", "/api/files/"+id, map[string]string{"Origin": "https://jahat.id"})
	if r.code != 200 || r.hdr.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("origin lain: %d %v", r.code, r.hdr)
	}
}
