package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
)

// Metrik operasional: antrean log request (panjang, kapasitas, jumlah dibuang) dan putaran housekeeping.
func TestMetricsRequestLogQueueAndHousekeeping(t *testing.T) {
	r := newReqLogEnv(t)
	small := &api.RequestLogger{Pool: r.pool, QueueSize: 3}
	hk := &housekeeping.Stats{}
	r.api.RequestLog, r.api.Housekeeping, r.api.MetricsToken = small, hk, metricsToken
	r.srv = httptest.NewServer(r.api.Handler())
	t.Cleanup(r.srv.Close)
	r.rl = small

	// Sebelum ada putaran: nol semua, tetapi seri tetap ada.
	_, _, body := r.scrape("Bearer " + metricsToken)
	for _, want := range []string{
		`kancil_housekeeping_runs_total{result="ok"} 0`,
		`kancil_housekeeping_rows_total{step="sessions"} 0`,
		`kancil_housekeeping_last_run_timestamp_seconds 0`,
		`kancil_request_log_queue_length 0`,
		`kancil_request_log_queue_capacity 3`,
		`kancil_request_log_dropped_total 0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("awal: tidak ada %q", want)
		}
	}

	// Antrean penuh: 8 tulis, kapasitas 3 → 3 menunggu, 5 dibuang.
	for range 8 {
		if code, _ := r.send("POST", "/api/collections/catatan/records", map[string]any{"judul": "x"}, nil); code != 200 {
			t.Fatalf("create: %d", code)
		}
	}
	_, _, body = r.scrape("Bearer " + metricsToken)
	for _, want := range []string{`kancil_request_log_queue_length 3`, `kancil_request_log_queue_capacity 3`, `kancil_request_log_dropped_total 5`} {
		if !strings.Contains(body, want) {
			t.Errorf("antrean penuh: tidak ada %q\n%s", want, body)
		}
	}
	// Setelah ditulis, antrean kosong, dan total dibuang tidak turun walau hitungan laporan direset.
	r.flush()
	small.Dropped() // pembaca lama; hitungan total tidak boleh ikut berubah
	_, _, body = r.scrape("Bearer " + metricsToken)
	for _, want := range []string{`kancil_request_log_queue_length 0`, `kancil_request_log_dropped_total 5`} {
		if !strings.Contains(body, want) {
			t.Errorf("setelah flush: tidak ada %q", want)
		}
	}

	// Satu putaran housekeeping yang menghapus sesuatu: token kedaluwarsa lama.
	if _, err := r.pool.Exec(context.Background(), `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at)
		SELECT 'users', gen_random_uuid(), 'password_reset', 'h' || g, now() - interval '400 days' FROM generate_series(1, 4) g`); err != nil {
		t.Fatalf("seed token kedaluwarsa: %v", err)
	}
	h := &housekeeping.Housekeeper{Pool: r.pool, Stats: hk}
	if _, err := h.Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	_, _, body = r.scrape("Bearer " + metricsToken)
	for _, want := range []string{
		`kancil_housekeeping_runs_total{result="ok"} 1`,
		`kancil_housekeeping_runs_total{result="error"} 0`,
		`kancil_housekeeping_last_run_failed 0`,
		`kancil_housekeeping_rows_total{step="auth_tokens"} 4`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("setelah sweep: tidak ada %q", want)
		}
	}
	if strings.Contains(body, "kancil_housekeeping_last_run_timestamp_seconds 0\n") {
		t.Errorf("last_run_timestamp harus terisi setelah sweep")
	}
	if !strings.Contains(body, `kancil_housekeeping_last_run_duration_seconds `) {
		t.Errorf("durasi putaran terakhir tidak ada")
	}
}
