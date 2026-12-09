package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const metricsToken = "metrics-token-1234567890"

// newMetricsEnv seperti newEnv, tetapi MetricsToken diisi SEBELUM Handler() dibuat (metrik opt-in).
func newMetricsEnv(t *testing.T, token string) *testEnv {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	s := &api.Server{Pool: pool, Collections: svc, Records: &records.Service{Pool: pool}, IsSuperuser: isSuperuser, AuthRecord: authRecord, MetricsToken: token}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &testEnv{t: t, pool: pool, srv: srv, svc: svc, api: s}
}

func (e *testEnv) scrape(auth string) (int, http.Header, string) {
	e.t.Helper()
	h := map[string]string{}
	if auth != "" {
		h["Authorization"] = auth
	}
	return e.pluginReq("GET", "/api/metrics", nil, h)
}

func TestMetricsDisabledWithoutToken(t *testing.T) {
	e := newEnv(t)
	for _, auth := range []string{"", "Bearer " + metricsToken, "Bearer "} {
		st, _, body := e.scrape(auth)
		if st != 404 || strings.Contains(body, "kancil_") {
			t.Fatalf("auth=%q: %d %s", auth, st, body)
		}
	}
}

func TestMetricsRequireBearerToken(t *testing.T) {
	e := newMetricsEnv(t, metricsToken)
	for name, auth := range map[string]string{
		"tanpa header": "", "salah": "Bearer salah-salah-salah", "skema lain": "Basic " + metricsToken,
		"tanpa skema": metricsToken, "bearer kecil": "bearer " + metricsToken, "kosong": "Bearer ",
		"awalan sama": "Bearer " + metricsToken + "x", "terpotong": "Bearer " + metricsToken[:10],
	} {
		st, h, body := e.scrape(auth)
		if st != 401 || h.Get("WWW-Authenticate") == "" || strings.Contains(body, "kancil_") || strings.Contains(body, metricsToken) {
			t.Fatalf("%s: %d %v %s", name, st, h, body)
		}
	}
	// Sesi superuser bukan pengganti token metrik.
	if st, _, _ := e.pluginReq("GET", "/api/metrics", nil, map[string]string{superuserHeader: "1"}); st != 401 {
		t.Fatalf("superuser tanpa token = %d", st)
	}
	st, h, body := e.scrape("Bearer " + metricsToken)
	if st != 200 || h.Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("sah: %d %v", st, h)
	}
	if !strings.Contains(body, "# TYPE kancil_http_requests_total counter") || strings.Contains(body, metricsToken) {
		t.Fatalf("isi:\n%s", body)
	}
}

func TestMetricsBruteForceIsRateLimited(t *testing.T) {
	e := newMetricsEnv(t, metricsToken)
	for i := 0; i < 10; i++ {
		if st, _, _ := e.scrape("Bearer tebakan-" + string(rune('a'+i))); st != 401 {
			t.Fatalf("tebakan %d = %d", i, st)
		}
	}
	st, h, _ := e.scrape("Bearer " + metricsToken)
	if st != 429 || h.Get("Retry-After") == "" {
		t.Fatalf("setelah 10 salah, token benar pun ditahan: %d %v", st, h)
	}
}

var (
	helpLine   = regexp.MustCompile(`^# HELP [a-zA-Z_:][a-zA-Z0-9_:]* .+$`)
	typeLine   = regexp.MustCompile(`^# TYPE ([a-zA-Z_:][a-zA-Z0-9_:]*) (counter|gauge|histogram)$`)
	labelPair  = `[a-zA-Z_][a-zA-Z0-9_]*="([^"\\\n]|\\["\\n])*"`
	sampleLine = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{` + labelPair + `(,` + labelPair + `)*\})? ([0-9eE+.\-]+|NaN|\+Inf|-Inf)$`)
)

// assertPrometheusText memeriksa seluruh keluaran sesuai exposition format: tiap sampel didahului
// HELP dan TYPE metriknya, nama sampel cocok dengan metrik (histogram: _bucket/_sum/_count).
func assertPrometheusText(t *testing.T, body string) map[string]string {
	t.Helper()
	if !strings.HasSuffix(body, "\n") {
		t.Fatal("keluaran harus berakhir newline")
	}
	types := map[string]string{}
	helped := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "# HELP "):
			if !helpLine.MatchString(line) {
				t.Fatalf("baris %d HELP salah: %q", i+1, line)
			}
			helped[strings.Fields(line)[2]] = true
		case strings.HasPrefix(line, "# TYPE "):
			m := typeLine.FindStringSubmatch(line)
			if m == nil || !helped[m[1]] {
				t.Fatalf("baris %d TYPE salah atau tanpa HELP: %q", i+1, line)
			}
			types[m[1]] = m[2]
		default:
			m := sampleLine.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("baris %d bukan sampel sah: %q", i+1, line)
			}
			name := m[1]
			base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(name, "_bucket"), "_sum"), "_count")
			if types[name] == "" && types[base] != "histogram" {
				t.Fatalf("baris %d: sampel %s tanpa TYPE", i+1, name)
			}
		}
	}
	return types
}

func TestMetricsContentAndFormat(t *testing.T) {
	e := newMetricsEnv(t, metricsToken)
	startRealtime(e)
	// Lalu lintas: sukses, 404, pola berparameter, dan metode asing.
	e.pluginReq("GET", "/api/health", nil, nil)
	e.pluginReq("GET", "/api/health", nil, nil)
	e.pluginReq("GET", "/api/health?ready=1", nil, nil)
	e.pluginReq("GET", "/api/tidak-ada-"+strings.Repeat("x", 5), nil, nil)
	e.pluginReq("GET", "/api/collections/users/records/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", nil, map[string]string{superuserHeader: "1"})
	e.pluginReq("GET", "/api/collections/users/records/bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", nil, map[string]string{superuserHeader: "1"})
	e.pluginReq("BREW", "/api/health", nil, nil)

	st, _, body := e.scrape("Bearer " + metricsToken)
	if st != 200 {
		t.Fatalf("scrape = %d", st)
	}
	types := assertPrometheusText(t, body)
	for name, typ := range map[string]string{
		"kancil_http_requests_total": "counter", "kancil_http_request_duration_seconds": "histogram",
		"kancil_http_requests_in_flight": "gauge", "kancil_db_pool_connections": "gauge",
		"kancil_db_pool_acquire_total": "counter", "kancil_db_pool_max_connections": "gauge",
		"kancil_realtime_clients": "gauge", "kancil_realtime_listener_up": "gauge",
		"kancil_realtime_events_total": "counter", "kancil_file_uploads_total": "counter",
		"kancil_build_info": "gauge", "go_goroutines": "gauge", "kancil_metrics_dropped_series_total": "counter",
	} {
		if types[name] != typ {
			t.Errorf("metrik %s bertipe %q, mau %q", name, types[name], typ)
		}
	}
	for _, want := range []string{
		`kancil_http_requests_total{method="GET",route="/api/health",status="200"} 3`,
		`kancil_http_requests_total{method="GET",route="other",status="404"} 1`,
		`kancil_http_requests_total{method="OTHER",route="other",status="405"} 1`,
		`kancil_http_requests_total{method="GET",route="/api/collections/{collection}/records/{id}",status="404"} 2`,
		`kancil_http_request_duration_seconds_count{method="GET",route="/api/health"} 3`,
		`kancil_realtime_listener_up 1`,
		`kancil_db_pool_connections{state="idle"}`,
		`kancil_build_info{version="dev"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("tidak ada %q", want)
		}
	}
	// Kardinalitas: id mentah dan path acak tidak boleh jadi label.
	for _, banned := range []string{"aaaaaaaa-aaaa", "bbbbbbbb-bbbb", "tidak-ada-xxxxx", "ready=1"} {
		if strings.Contains(body, banned) {
			t.Errorf("label memuat nilai mentah %q", banned)
		}
	}
	// Scrape sendiri juga tercatat pada scrape berikutnya.
	_, _, again := e.scrape("Bearer " + metricsToken)
	if !strings.Contains(again, `kancil_http_requests_total{method="GET",route="/api/metrics",status="200"} 1`) {
		t.Errorf("scrape tidak tercatat:\n%s", again)
	}
	// Request yang dibuang tidak mengurangi apa pun; sampel terakhir adalah newline.
	if !strings.HasSuffix(again, "\n") {
		t.Fatal("harus berakhir newline")
	}
}

func TestMetricsCountSSEClientsAndKeepStreaming(t *testing.T) {
	e := newMetricsEnv(t, metricsToken)
	startRealtime(e)
	c := e.sse("users", map[string]string{superuserHeader: "1"}) // memastikan wrapper status tetap mendukung Flush/SSE
	_ = c
	_, _, body := e.scrape("Bearer " + metricsToken)
	if !strings.Contains(body, "kancil_realtime_clients 1\n") {
		t.Fatalf("klien SSE tidak terhitung:\n%s", grep(body, "realtime"))
	}
}

func grep(body, sub string) string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func TestMetricsCountUploads(t *testing.T) {
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "mimeTypes": []string{"image/*"}}, "@request.auth.id != \"\"")
	// Metrik diaktifkan sebelum handler dibuat ulang; env memakai server baru itu.
	e.api.MetricsToken = metricsToken
	srv := httptest.NewServer(e.api.Handler())
	t.Cleanup(srv.Close)
	e.srv = srv

	if code, _, out := e.post(upload{query: "collection=products&field=foto", filename: "a.png", content: pngBytes}, asUser(userA)); code != 200 {
		t.Fatalf("upload ok: %d %v", code, out)
	}
	if code, _, _ := e.post(upload{query: "collection=products&field=foto", filename: "a.txt", content: []byte("bukan gambar")}, asUser(userA)); code != 415 {
		t.Fatalf("upload mime salah: %d", code)
	}
	_, _, body := e.scrape("Bearer " + metricsToken)
	for _, want := range []string{
		`kancil_file_uploads_total{result="ok"} 1`,
		`kancil_file_uploads_total{result="failed"} 1`,
		"kancil_file_upload_bytes_total " + strconv.Itoa(len(pngBytes)) + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("tidak ada %q:\n%s", want, grep(body, "upload"))
		}
	}
}

func TestHealthLivenessUnchangedAndReadiness(t *testing.T) {
	e := newEnv(t)
	st, _, body := e.pluginReq("GET", "/api/health", nil, nil)
	if st != 200 || strings.Contains(body, "checks") {
		t.Fatalf("liveness: %d %s", st, body)
	}
	for _, path := range []string{"/api/health?ready=1", "/api/health/ready", "/api/health?ready=true"} {
		st, _, body := e.pluginReq("GET", path, nil, nil)
		if st != 200 || !strings.Contains(body, `"database":"ok"`) || !strings.Contains(body, `"migrations":"ok"`) || !strings.Contains(body, `"realtime":"disabled"`) {
			t.Fatalf("%s: %d %s", path, st, body)
		}
	}
	// ready=0 dan ready kosong tetap liveness.
	for _, path := range []string{"/api/health?ready=0", "/api/health?ready="} {
		if _, _, body := e.pluginReq("GET", path, nil, nil); strings.Contains(body, "checks") {
			t.Fatalf("%s harus liveness: %s", path, body)
		}
	}

	// Migrasi sistem yang belum diterapkan = belum siap, tetapi liveness tetap 200.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM _migrations WHERE file = (SELECT file FROM _migrations ORDER BY file DESC LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	st, _, body = e.pluginReq("GET", "/api/health/ready", nil, nil)
	if st != 503 || !strings.Contains(body, `"migrations":"fail"`) || !strings.Contains(body, `"database":"ok"`) {
		t.Fatalf("migrasi tertunda: %d %s", st, body)
	}
	if st, _, _ := e.pluginReq("GET", "/api/health", nil, nil); st != 200 {
		t.Fatalf("liveness harus tetap 200: %d", st)
	}
}

func TestReadinessChecksRealtimeListener(t *testing.T) {
	e := newEnv(t)
	// Broker dipasang tetapi belum jalan: belum siap.
	e.api.Realtime = e.api.NewRealtimeBroker()
	st, _, body := e.pluginReq("GET", "/api/health?ready=1", nil, nil)
	if st != 503 || !strings.Contains(body, `"realtime":"starting"`) {
		t.Fatalf("broker belum jalan: %d %s", st, body)
	}
	startRealtime(e)
	st, _, body = e.pluginReq("GET", "/api/health?ready=1", nil, nil)
	if st != 200 || !strings.Contains(body, `"realtime":"ok"`) {
		t.Fatalf("broker jalan: %d %s", st, body)
	}
}

func TestReadinessDatabaseDown(t *testing.T) {
	e := newEnv(t)
	e.api.Pool.Close()
	st, _, body := e.pluginReq("GET", "/api/health/ready", nil, nil)
	if st != 503 || !strings.Contains(body, `"database":"fail"`) {
		t.Fatalf("db mati: %d %s", st, body)
	}
}
