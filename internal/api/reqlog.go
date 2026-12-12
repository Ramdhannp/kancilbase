package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// Log request umum ke _logs (data.kind = "http"). Yang dicatat: semua request tulis (POST/PATCH/DELETE) ke
// /api/collections/*, /api/files, dan /api/admin/*; login (berhasil maupun gagal); callback OAuth2; dan respons 5xx
// di path mana pun. Yang tidak pernah dicatat: body, header (termasuk Authorization), query string, dan nilai
// password/token apa pun, karena middleware tidak membaca satu pun dari itu.
//
// Penulisan asinkron lewat antrean terbatas: request tidak menunggu database. Antrean penuh = entri dibuang
// dan jumlahnya dilaporkan di log slog oleh worker.
const (
	// KindHTTP nilai data.kind untuk entri log request.
	KindHTTP = "http"
	// Nilai data.action entri log request.
	ActionHTTPWrite     = "http.write"
	ActionHTTPError     = "http.error"
	ActionAuthLogin     = "auth.login"
	ActionOAuthCallback = "auth.oauth_callback"

	defaultLogQueue = 2048
	maxLogBatch     = 200
	maxLogPath      = 500
)

// reqEntry satu baris _logs dari sebuah request.
type reqEntry struct {
	at                       time.Time
	level, message           string
	collection, recordID     string
	actorCollection, actorID string
	method, path, ip         string
	status, latencyMs        int
	data                     []byte
}

// RequestLogger menulis log request ke _logs lewat antrean terbatas. Nilai nol siap dipakai setelah Pool diisi;
// jalankan Run di goroutine dan tunggu sampai selesai saat shutdown (sisa antrean ditulis dulu).
type RequestLogger struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
	// QueueSize kapasitas antrean (0 = 2048).
	QueueSize int
	// Sink menggantikan penulisan ke _logs (uji dan benchmark).
	Sink func(context.Context, []reqEntry) error

	once    sync.Once
	ch      chan reqEntry
	dropped atomic.Int64
	// droppedTotal jumlah entri yang dibuang sejak proses mulai; berbeda dengan dropped, tidak pernah
	// direset (sumber metrik counter).
	droppedTotal atomic.Int64
}

func (l *RequestLogger) init() {
	l.once.Do(func() {
		n := l.QueueSize
		if n <= 0 {
			n = defaultLogQueue
		}
		l.ch = make(chan reqEntry, n)
	})
}

func (l *RequestLogger) logger() *slog.Logger {
	if l.Logger != nil {
		return l.Logger
	}
	return slog.Default()
}

// enqueue memasukkan entri tanpa pernah menunggu; antrean penuh = dibuang dan dihitung.
func (l *RequestLogger) enqueue(e reqEntry) {
	l.init()
	select {
	case l.ch <- e:
	default:
		l.dropped.Add(1)
		l.droppedTotal.Add(1)
	}
}

// Dropped jumlah entri yang dibuang sejak laporan terakhir (tidak mereset).
func (l *RequestLogger) Dropped() int64 { return l.dropped.Load() }

// DroppedTotal jumlah entri yang dibuang sejak proses mulai (monoton; tidak direset oleh laporan berkala).
func (l *RequestLogger) DroppedTotal() int64 { return l.droppedTotal.Load() }

// QueueLen jumlah entri yang menunggu ditulis; QueueCap kapasitas antrean.
func (l *RequestLogger) QueueLen() int { l.init(); return len(l.ch) }
func (l *RequestLogger) QueueCap() int { l.init(); return cap(l.ch) }

// reportDropped menulis hitungan entri yang dibuang ke log slog lalu meresetnya.
func (l *RequestLogger) reportDropped() {
	if n := l.dropped.Swap(0); n > 0 {
		l.init()
		l.logger().Warn("log request dibuang karena antrean penuh", "dibuang", n, "kapasitas", cap(l.ch))
	}
}

// Run menulis entri sampai ctx dibatalkan, lalu menulis sisa antrean sebelum kembali.
func (l *RequestLogger) Run(ctx context.Context) {
	l.init()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			l.Flush(dctx)
			cancel()
			return
		case e := <-l.ch:
			// Ambil juga yang sudah menunggu: saat beban tinggi, tulisan digabung otomatis.
			batch := append(make([]reqEntry, 0, 16), e)
			batch = l.gather(batch)
			l.write(ctx, batch)
		case <-tick.C:
			l.reportDropped()
		}
	}
}

func (l *RequestLogger) gather(batch []reqEntry) []reqEntry {
	for len(batch) < maxLogBatch {
		select {
		case e := <-l.ch:
			batch = append(batch, e)
		default:
			return batch
		}
	}
	return batch
}

// Flush menulis semua yang sedang menunggu di antrean, secara sinkron.
func (l *RequestLogger) Flush(ctx context.Context) {
	l.init()
	for {
		batch := l.gather(nil)
		if len(batch) == 0 {
			break
		}
		l.write(ctx, batch)
	}
	l.reportDropped()
}

func (l *RequestLogger) write(ctx context.Context, batch []reqEntry) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	sink := l.Sink
	if sink == nil {
		sink = l.insert
	}
	if err := sink(wctx, batch); err != nil {
		l.logger().Warn("gagal menulis log request", "jumlah", len(batch), "err", err)
	}
}

// insert menulis satu batch dalam satu statement (unnest), urutan array = urutan id.
func (l *RequestLogger) insert(ctx context.Context, batch []reqEntry) error {
	n := len(batch)
	at := make([]time.Time, n)
	level, message, collection, recordID := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	actorColl, actorID, method, path, ip := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	status, latency := make([]int32, n), make([]int32, n)
	data := make([]string, n)
	for i, e := range batch {
		at[i], level[i], message[i], collection[i], recordID[i] = e.at, e.level, e.message, e.collection, e.recordID
		actorColl[i], actorID[i], method[i], path[i], ip[i] = e.actorCollection, e.actorID, e.method, e.path, e.ip
		status[i], latency[i], data[i] = int32(e.status), int32(e.latencyMs), string(e.data)
	}
	_, err := l.Pool.Exec(ctx, `INSERT INTO _logs (created_at, level, message, collection, record_id, actor_collection, actor_id, method, path, status, latency_ms, ip, data)
		SELECT t.at, t.level, t.message, NULLIF(t.collection, ''), NULLIF(t.record_id, '')::uuid, NULLIF(t.actor_collection, ''), NULLIF(t.actor_id, '')::uuid,
		       t.method, t.path, t.status, t.latency_ms, NULLIF(t.ip, ''), t.data::jsonb
		FROM unnest($1::timestamptz[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[], $10::int[], $11::int[], $12::text[], $13::text[])
		  AS t(at, level, message, collection, record_id, actor_collection, actor_id, method, path, status, latency_ms, ip, data)`,
		at, level, message, collection, recordID, actorColl, actorID, method, path, status, latency, ip, data)
	return err
}

// ---- middleware ----

type logStateKey struct{}

// logState dipakai handler untuk memberi tahu middleware siapa pelakunya bila itu baru diketahui setelah request
// berjalan (login berhasil: pelaku adalah akun yang baru masuk, bukan pemilik token di header).
type logState struct {
	mu                       sync.Mutex
	actorCollection, actorID string
}

// setLogActor menandai pelaku request untuk log request. Aman dipanggil tanpa middleware (diabaikan).
func setLogActor(r *http.Request, collection, id string) {
	if st, _ := r.Context().Value(logStateKey{}).(*logState); st != nil {
		st.mu.Lock()
		st.actorCollection, st.actorID = collection, id
		st.mu.Unlock()
	}
}

// statusWriter mencatat status respons tanpa menyembunyikan Flusher (SSE), ReaderFrom (berkas), dan Unwrap.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 && code >= 200 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{w.ResponseWriter}, r)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// requestLog mencatat request penting ke _logs. Letakkan di dalam withIdentityCache (identitas yang sudah dibaca
// handler dipakai ulang tanpa query tambahan) dan di luar mux.
func (s *Server) requestLog(next http.Handler) http.Handler {
	l := s.RequestLog
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Hanya request yang pasti dicatat (tulis, login, callback) butuh logState; yang lain baru dicatat bila 5xx.
		var st *logState
		if _, certain := classifyRequest(r.Method, r.URL.Path, 0); certain {
			st = &logState{}
			r = r.WithContext(context.WithValue(r.Context(), logStateKey{}, st))
		}
		sw := &statusWriter{ResponseWriter: w}
		done := false
		defer func() {
			if !done { // panic di handler: withRecover menjawab 500
				s.recordRequest(l, r, st, http.StatusInternalServerError, start)
			}
		}()
		next.ServeHTTP(sw, r)
		done = true
		s.recordRequest(l, r, st, sw.code(), start)
	})
}

// classifyRequest menentukan apakah request dicatat dan sebagai aksi apa.
func classifyRequest(method, path string, status int) (action string, ok bool) {
	if path == oauthCallbackPath {
		return ActionOAuthCallback, true
	}
	write := method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete
	covered := strings.HasPrefix(path, "/api/collections/") || path == "/api/files" || strings.HasPrefix(path, "/api/files/") ||
		strings.HasPrefix(path, "/api/admin/")
	switch {
	case write && covered:
		if method == http.MethodPost && (strings.HasSuffix(path, "/auth-with-password") || strings.HasSuffix(path, "/auth-with-oauth2-code")) {
			return ActionAuthLogin, true
		}
		return ActionHTTPWrite, true
	case status >= 500:
		return ActionHTTPError, true
	}
	return "", false
}

func (s *Server) recordRequest(l *RequestLogger, r *http.Request, st *logState, status int, start time.Time) {
	action, ok := classifyRequest(r.Method, r.URL.Path, status)
	if !ok {
		return
	}
	var actorColl, actorID string
	if st != nil {
		st.mu.Lock()
		actorColl, actorID = st.actorCollection, st.actorID
		st.mu.Unlock()
	}
	if actorID == "" && actorColl == "" {
		// Biasanya cache identitas sudah terisi oleh handler (tanpa query tambahan); hanya request bertoken yang
		// tidak pernah dibaca handler (mis. gagal lebih awal) yang butuh satu pembacaan sesi di sini.
		actorColl, actorID = s.logActor(r)
	}
	l.enqueue(buildEntry(r, action, status, start, actorColl, actorID))
}

// logActor pelaku request dari token yang dikirim ("" = anonim). Memakai cache identitas request, jadi tanpa query
// tambahan bila handler sudah membacanya.
func (s *Server) logActor(r *http.Request) (collection, id string) {
	if s.jwtMode() {
		idn := s.identity(r)
		switch {
		case idn.superuser != nil:
			return auth.SuperusersCollection, idn.superuser.RecordID
		case idn.record != nil && idn.session != nil:
			return idn.session.Collection, idn.session.RecordID
		}
		return "", ""
	}
	// Mode callback (embedding/uji): identitas dari callback yang dipasang pemanggil.
	if s.IsSuperuser != nil && s.IsSuperuser(r) {
		a := s.actor(r)
		return a.Collection, a.ID
	}
	if s.AuthRecord != nil {
		if rec, err := s.AuthRecord(r); err == nil && rec != nil {
			id, _ := rec["id"].(string)
			coll, _ := rec["collectionName"].(string)
			if coll == "" {
				coll = "users"
			}
			return coll, id
		}
	}
	return "", ""
}

// buildEntry menyusun baris _logs. Hanya metode, path (tanpa query), status, durasi, IP, id request, dan pelaku yang
// dicatat; collection/record_id diambil dari path.
func buildEntry(r *http.Request, action string, status int, start time.Time, actorColl, actorID string) reqEntry {
	path := truncate(r.URL.Path, maxLogPath)
	level := "info"
	switch {
	case status >= 500:
		level = "error"
	case status >= 400:
		level = "warn"
	}
	meta := map[string]any{"kind": KindHTTP, "action": action}
	if id := requestID(r); id != "" {
		meta["requestId"] = id
	}
	if action == ActionAuthLogin {
		if status >= 200 && status < 300 {
			meta["outcome"] = "success"
		} else {
			meta["outcome"] = "failure"
		}
	}
	data, _ := json.Marshal(meta)
	e := reqEntry{
		at: start, level: level, method: r.Method, path: path, ip: clientIP(r),
		status: status, latencyMs: int(time.Since(start).Milliseconds()), data: data,
		actorCollection: actorColl, actorID: actorID,
		message: r.Method + " " + path + " " + strconv.Itoa(status),
	}
	// /api/collections/{collection}/records/{id}: collection dan record_id memudahkan penyaringan.
	if rest, ok := strings.CutPrefix(r.URL.Path, "/api/collections/"); ok {
		parts := strings.Split(rest, "/")
		e.collection = parts[0]
		if len(parts) >= 3 && parts[1] == "records" && records.IsUUID(parts[2]) {
			e.recordID = strings.ToLower(parts[2])
		}
	}
	return e
}
