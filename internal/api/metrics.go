package api

import (
	"context"
	"crypto/subtle"
	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/metrics"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// MetricsPath endpoint scrape Prometheus; hanya ada bila Server.MetricsToken diisi.
const MetricsPath = "/api/metrics"

// serverMetrics metrik aplikasi. nil bila metrik tidak aktif (semua metodenya nil-safe).
type serverMetrics struct {
	reg      *metrics.Registry
	requests *metrics.CounterVec
	duration *metrics.HistogramVec
	uploads  *metrics.CounterVec
	upBytes  *metrics.CounterVec
	inFlight int64Gauge
}

type int64Gauge struct {
	mu sync.Mutex
	n  int64
}

func (g *int64Gauge) add(d int64) {
	g.mu.Lock()
	g.n += d
	g.mu.Unlock()
}

func (g *int64Gauge) get() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return float64(g.n)
}

// metricsOn metrik aktif hanya bila token diisi (opt-in).
func (s *Server) metricsOn() bool { return s.MetricsToken != "" }

// appMetrics membuat metrik sekali (malas) dan mendaftarkan semua sumbernya. nil bila tidak aktif.
func (s *Server) appMetrics() *serverMetrics {
	if !s.metricsOn() {
		return nil
	}
	s.metricsOnce.Do(func() {
		r := metrics.New()
		m := &serverMetrics{reg: r}
		m.requests = r.NewCounterVec("kancil_http_requests_total", "Jumlah request HTTP per metode, route (pola mux), dan status.", "method", "route", "status")
		m.duration = r.NewHistogramVec("kancil_http_request_duration_seconds", "Durasi request HTTP (stream SSE masuk bucket terbesar saat putus).", nil, "method", "route")
		m.uploads = r.NewCounterVec("kancil_file_uploads_total", "Unggahan berkas lewat /api/files/upload, per hasil.", "result")
		m.upBytes = r.NewCounterVec("kancil_file_upload_bytes_total", "Total byte berkas yang berhasil diunggah.")
		r.Gauge("kancil_http_requests_in_flight", "Request HTTP yang sedang diproses.", m.inFlight.get)

		r.Func("kancil_build_info", "Informasi build; nilainya selalu 1.", "gauge", []string{"version"}, func() []metrics.Sample {
			return []metrics.Sample{{Labels: []string{s.version()}, Value: 1}}
		})
		start := s.startTime()
		r.Gauge("kancil_process_start_time_seconds", "Waktu proses mulai (unix).", func() float64 { return float64(start.Unix()) })

		r.Func("kancil_db_pool_connections", "Koneksi pool pgx per keadaan.", "gauge", []string{"state"}, func() []metrics.Sample {
			if s.Pool == nil {
				return nil
			}
			st := s.Pool.Stat()
			return []metrics.Sample{
				{Labels: []string{"acquired"}, Value: float64(st.AcquiredConns())},
				{Labels: []string{"idle"}, Value: float64(st.IdleConns())},
				{Labels: []string{"constructing"}, Value: float64(st.ConstructingConns())},
			}
		})
		poolStat := func(name, help, typ string, f func(st *pgxpool.Stat) float64) {
			r.Func(name, help, typ, nil, func() []metrics.Sample {
				if s.Pool == nil {
					return nil
				}
				return []metrics.Sample{{Value: f(s.Pool.Stat())}}
			})
		}
		poolStat("kancil_db_pool_max_connections", "Batas koneksi pool.", "gauge", func(st *pgxpool.Stat) float64 { return float64(st.MaxConns()) })
		poolStat("kancil_db_pool_acquire_total", "Jumlah pengambilan koneksi dari pool.", "counter", func(st *pgxpool.Stat) float64 { return float64(st.AcquireCount()) })
		poolStat("kancil_db_pool_acquire_wait_total", "Pengambilan koneksi yang harus menunggu (pool penuh).", "counter", func(st *pgxpool.Stat) float64 { return float64(st.EmptyAcquireCount()) })
		poolStat("kancil_db_pool_acquire_canceled_total", "Pengambilan koneksi yang dibatalkan sebelum dapat.", "counter", func(st *pgxpool.Stat) float64 { return float64(st.CanceledAcquireCount()) })
		poolStat("kancil_db_pool_acquire_seconds_total", "Total waktu menunggu koneksi dari pool.", "counter", func(st *pgxpool.Stat) float64 { return st.AcquireDuration().Seconds() })

		r.Gauge("kancil_realtime_clients", "Koneksi SSE realtime aktif di instance ini.", func() float64 {
			if s.Realtime == nil {
				return 0
			}
			return float64(len(s.Realtime.Clients()))
		})
		r.Gauge("kancil_realtime_listener_up", "1 bila koneksi LISTEN realtime tersambung (0 bila putus atau realtime nonaktif).", func() float64 {
			if s.Realtime != nil && s.Realtime.ListenPID() != 0 {
				return 1
			}
			return 0
		})
		rtStat := func(name, help string, pick func(ev, del, fil int64) int64) {
			r.CounterFunc(name, help, func() float64 {
				if s.Realtime == nil {
					return 0
				}
				ev, del, fil := s.Realtime.Stats()
				return float64(pick(ev, del, fil))
			})
		}
		rtStat("kancil_realtime_events_total", "Event realtime yang diproses broker.", func(ev, _, _ int64) int64 { return ev })
		rtStat("kancil_realtime_delivered_total", "Pengiriman event ke klien SSE.", func(_, del, _ int64) int64 { return del })
		rtStat("kancil_realtime_filtered_total", "Event yang disaring (tidak lolos rule/topik) sebelum dikirim.", func(_, _, fil int64) int64 { return fil })

		r.Func("kancil_request_log_queue_length", "Entri log request yang menunggu ditulis ke _logs.", "gauge", nil, func() []metrics.Sample {
			if s.RequestLog == nil {
				return nil
			}
			return []metrics.Sample{{Value: float64(s.RequestLog.QueueLen())}}
		})
		r.Func("kancil_request_log_queue_capacity", "Kapasitas antrean log request.", "gauge", nil, func() []metrics.Sample {
			if s.RequestLog == nil {
				return nil
			}
			return []metrics.Sample{{Value: float64(s.RequestLog.QueueCap())}}
		})
		r.Func("kancil_request_log_dropped_total", "Entri log request yang dibuang karena antrean penuh.", "counter", nil, func() []metrics.Sample {
			if s.RequestLog == nil {
				return nil
			}
			return []metrics.Sample{{Value: float64(s.RequestLog.DroppedTotal())}}
		})

		r.Func("kancil_housekeeping_runs_total", "Putaran housekeeping di instance ini per hasil (ok, error, skipped).", "counter", []string{"result"}, func() []metrics.Sample {
			snap := s.Housekeeping.Snapshot()
			return []metrics.Sample{
				{Labels: []string{housekeeping.ResultOK}, Value: float64(snap.Runs[housekeeping.ResultOK])},
				{Labels: []string{housekeeping.ResultError}, Value: float64(snap.Runs[housekeeping.ResultError])},
				{Labels: []string{housekeeping.ResultSkipped}, Value: float64(snap.Runs[housekeeping.ResultSkipped])},
			}
		})
		r.Func("kancil_housekeeping_rows_total", "Baris yang dihapus atau diubah housekeeping per langkah.", "counter", []string{"step"}, func() []metrics.Sample {
			snap := s.Housekeeping.Snapshot()
			steps := housekeeping.Steps()
			out := make([]metrics.Sample, 0, len(steps))
			for _, st := range steps {
				out = append(out, metrics.Sample{Labels: []string{st}, Value: float64(snap.Rows[st])})
			}
			return out
		})
		r.Func("kancil_housekeeping_last_run_timestamp_seconds", "Waktu (unix) putaran housekeeping terakhir yang bekerja selesai; 0 = belum ada.", "gauge", nil, func() []metrics.Sample {
			t := s.Housekeeping.Snapshot().LastRun
			if t.IsZero() {
				return []metrics.Sample{{Value: 0}}
			}
			return []metrics.Sample{{Value: float64(t.Unix())}}
		})
		r.Func("kancil_housekeeping_last_run_duration_seconds", "Lama putaran housekeeping terakhir yang bekerja.", "gauge", nil, func() []metrics.Sample {
			return []metrics.Sample{{Value: s.Housekeeping.Snapshot().LastDuration.Seconds()}}
		})
		r.Func("kancil_housekeeping_last_run_failed", "1 bila putaran housekeeping terakhir punya langkah yang gagal.", "gauge", nil, func() []metrics.Sample {
			if s.Housekeeping.Snapshot().LastFailed {
				return []metrics.Sample{{Value: 1}}
			}
			return []metrics.Sample{{Value: 0}}
		})

		r.Gauge("go_goroutines", "Jumlah goroutine.", func() float64 { return float64(runtime.NumGoroutine()) })
		r.Func("go_memstats_bytes", "Memori Go per jenis.", "gauge", []string{"kind"}, func() []metrics.Sample {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			return []metrics.Sample{{Labels: []string{"alloc"}, Value: float64(ms.Alloc)}, {Labels: []string{"heap_inuse"}, Value: float64(ms.HeapInuse)}, {Labels: []string{"sys"}, Value: float64(ms.Sys)}}
		})
		r.CounterFunc("go_gc_cycles_total", "Siklus GC selesai.", func() float64 {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			return float64(ms.NumGC)
		})
		s.mtr = m
	})
	return s.mtr
}

// observeUpload mencatat hasil satu unggahan (nil-safe).
func (m *serverMetrics) observeUpload(result string, bytes int64) {
	if m == nil {
		return
	}
	m.uploads.Inc(result)
	if bytes > 0 {
		m.upBytes.Add(uint64(bytes))
	}
}

// ---- middleware ----

type routeHolder struct{ pattern string }

type routeKey struct{}

// withMetrics mencatat jumlah dan durasi request. Label route memakai pola mux yang cocok (bukan URL
// mentah), jadi kardinalitasnya dibatasi oleh route yang terdaftar; yang tidak cocok = "unmatched".
func (s *Server) withMetrics(m *serverMetrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		holder := &routeHolder{}
		r = r.WithContext(context.WithValue(r.Context(), routeKey{}, holder))
		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()
		m.inFlight.add(1)
		defer func() {
			m.inFlight.add(-1)
			status := sw.code()
			method, route := metricMethod(r.Method), metricRoute(holder.pattern)
			m.requests.Inc(method, route, strconv.Itoa(status))
			m.duration.Observe(time.Since(start).Seconds(), method, route)
		}()
		next.ServeHTTP(sw, r)
	})
}

// recordRoute dipasang di sekitar mux: setelah mux selesai, r.Pattern (diisi mux pada request yang
// ia terima) disalin ke holder yang dibuat withMetrics.
func recordRoute(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r)
		if h, ok := r.Context().Value(routeKey{}).(*routeHolder); ok {
			h.pattern = r.Pattern
		}
	})
}

var knownMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}

func metricMethod(m string) string {
	if knownMethods[m] {
		return m
	}
	return "OTHER"
}

// metricRoute "GET /api/x/{id}" → "/api/x/{id}". Pola catch-all "/" (endpoint kustom JS dan path yang
// tidak dikenal) dan request yang tidak cocok sama sekali digabung jadi "other", supaya path
// sembarang dari luar tidak menambah seri.
func metricRoute(pattern string) string {
	if pattern == "" {
		return "other"
	}
	if _, rest, ok := strings.Cut(pattern, " "); ok {
		pattern = rest
	}
	if pattern == "/" {
		return "other"
	}
	return pattern
}

// ---- GET /api/metrics ----

func (s *Server) metricsLimiter() *auth.LoginLimiter {
	s.metricsLimOnce.Do(func() { s.metricsLim = &auth.LoginLimiter{Max: 10, Window: time.Minute} })
	return s.metricsLim
}

// GET /api/metrics: format teks Prometheus. Wajib "Authorization: Bearer <KANCIL_METRICS_TOKEN>"
// (dibandingkan konstan-waktu). Tanpa token di server route ini tidak terdaftar sama sekali (404).
// Percobaan dengan token salah dibatasi per IP (10 per menit → 429) dan tidak pernah mencatat token.
func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	ip, now := clientIP(r), time.Now()
	lim := s.metricsLimiter()
	if ok, retry := lim.Allow(ip, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi dalam "+strconv.Itoa(retry)+" detik.", map[string]any{"retryAfter": retry})
		return
	}
	got, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !hasBearer || subtle.ConstantTimeCompare([]byte(got), []byte(s.MetricsToken)) != 1 {
		lim.Fail(ip, now)
		w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
		writeError(w, http.StatusUnauthorized, "Token metrik tidak ada atau salah.", nil)
		return
	}
	lim.Reset(ip)
	w.Header().Set("Content-Type", metrics.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	s.appMetrics().reg.Write(w)
}

// ---- readiness ----

// GET /api/health?ready=1 dan GET /api/health/ready: siap melayani trafik. Memeriksa database
// (ping), migrasi sistem (semuanya sudah diterapkan), dan listener realtime (LISTEN tersambung;
// "disabled" bila realtime tidak dipasang). Gagal → 503 dengan status tiap pemeriksaan di data.checks.
// Liveness (GET /api/health tanpa ready) tetap hanya ping database.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{"database": "ok", "migrations": "ok", "realtime": "disabled"}
	allOK := true
	if err := s.Pool.Ping(ctx); err != nil {
		checks["database"], checks["migrations"] = "fail", "unknown"
		allOK = false
	} else if pending, err := pendingSystemMigrations(ctx, s); err != nil || pending > 0 {
		checks["migrations"] = "fail"
		allOK = false
	}
	if s.Realtime != nil {
		select {
		case <-s.Realtime.Ready():
		default:
			checks["realtime"] = "starting"
			allOK = false
		}
		if checks["realtime"] != "starting" {
			if s.Realtime.ListenPID() != 0 {
				checks["realtime"] = "ok"
			} else {
				checks["realtime"] = "fail"
				allOK = false
			}
		}
	}
	if !allOK {
		writeError(w, http.StatusServiceUnavailable, "Belum siap melayani trafik.", map[string]any{"checks": checks})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": "OK", "checks": checks})
}

func pendingSystemMigrations(ctx context.Context, s *Server) (int, error) {
	applied, err := migrate.Applied(ctx, s.Pool)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range migrate.System() {
		if _, ok := applied[m.Name]; !ok {
			n++
		}
	}
	return n, nil
}
