package housekeeping_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func setup(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	return pool
}

func exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func count(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func newUser(t testing.TB, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id::text`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func newSuperuser(t testing.TB, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO _superusers (email, password_hash) VALUES ($1, 'x') RETURNING id::text`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

var seq int

// session menyisipkan sesi; expires dan revoked adalah selisih dari sekarang ("" = tidak dicabut).
func session(t testing.TB, pool *pgxpool.Pool, coll, rec, expires, revoked string) {
	t.Helper()
	seq++
	if revoked == "" {
		exec(t, pool, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at)
			VALUES ($1, $2::uuid, 'h' || $3::int::text, now() + $4::interval)`, coll, rec, seq, expires)
		return
	}
	exec(t, pool, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at, revoked, revoked_at, revoked_reason)
		VALUES ($1, $2::uuid, 'h' || $3::int::text, now() + $4::interval, true, now() + $5::interval, 'revoked')`, coll, rec, seq, expires, revoked)
}

func token(t testing.TB, pool *pgxpool.Pool, coll, rec, expires string) {
	t.Helper()
	seq++
	exec(t, pool, `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at)
		VALUES ($1, $2::uuid, 'verification', 't' || $3::int::text, now() + $4::interval)`, coll, rec, seq, expires)
}

func TestSweepDeletesEachKindAndKeepsLive(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	u := newUser(t, pool, "a@example.com")
	su := newSuperuser(t, pool, "root@example.com")

	// Sesi: yang dihapus hanya yang kedaluwarsa/dicabut lebih dari masa simpan (7 hari).
	session(t, pool, "users", u, "-8 days", "")         // kedaluwarsa lama → hapus
	session(t, pool, "users", u, "+1 day", "-8 days")   // dicabut lama → hapus
	session(t, pool, "_superusers", su, "-9 days", "")  // superuser, kedaluwarsa lama → hapus
	session(t, pool, "users", u, "-1 hour", "")         // baru kedaluwarsa → simpan
	session(t, pool, "users", u, "+1 day", "-1 hour")   // baru dicabut → simpan
	session(t, pool, "users", u, "+30 days", "")        // aktif → simpan
	session(t, pool, "_superusers", su, "+30 days", "") // aktif → simpan
	// Token: kedaluwarsa lebih dari 24 jam dihapus.
	token(t, pool, "users", u, "-2 days") // hapus
	token(t, pool, "users", u, "-1 hour") // simpan (masih bisa menampilkan "kedaluwarsa")
	token(t, pool, "users", u, "+1 hour") // aktif
	// OAuth state: kedaluwarsa dihapus.
	exec(t, pool, `INSERT INTO _oauth_states (provider, state, code_verifier, expires_at) VALUES ('google', 's1', 'v', now() - interval '1 minute')`)
	exec(t, pool, `INSERT INTO _oauth_states (provider, state, code_verifier, expires_at) VALUES ('google', 's2', 'v', now() + interval '10 minutes')`)

	h := &housekeeping.Housekeeper{Pool: pool}
	rep, err := h.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{housekeeping.StepSessions: 3, housekeeping.StepTokens: 1, housekeeping.StepOAuthStates: 1}
	for k, v := range want {
		if rep.Counts[k] != v {
			t.Errorf("counts[%s] = %d, want %d (semua: %v)", k, rep.Counts[k], v, rep.Counts)
		}
	}
	if rep.Counts[housekeeping.StepOrphanSessions] != 0 || rep.Counts[housekeeping.StepOrphanTokens] != 0 {
		t.Errorf("tidak ada yatim, dapat %v", rep.Counts)
	}
	if n := count(t, pool, `SELECT count(*) FROM _sessions`); n != 4 {
		t.Errorf("sesi tersisa %d, want 4", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _auth_tokens`); n != 2 {
		t.Errorf("token tersisa %d, want 2", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _oauth_states`); n != 1 {
		t.Errorf("oauth state tersisa %d, want 1", n)
	}

	// Ringkasan dicatat di _logs, tanpa rahasia.
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'housekeeping.sweep' AND data->>'kind' = 'housekeeping'
		AND (data->'counts'->>'sessions')::int = 3`); n != 1 {
		t.Errorf("ringkasan di _logs = %d baris, want 1", n)
	}

	// Putaran kedua tidak mengubah apa pun dan tidak menulis log baru.
	rep, err = h.Sweep(ctx)
	if err != nil || rep.Total() != 0 {
		t.Fatalf("putaran kedua: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'housekeeping.sweep'`); n != 1 {
		t.Errorf("putaran kosong menulis log: %d", n)
	}
}

func TestSweepDeletesOrphanSessionsAndTokens(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	alive := newUser(t, pool, "alive@example.com")
	gone := newUser(t, pool, "gone@example.com")
	su := newSuperuser(t, pool, "root@example.com")
	exec(t, pool, `DELETE FROM users WHERE id = $1::uuid`, gone)
	exec(t, pool, `DELETE FROM _superusers`) // superuser yang sudah dihapus
	su2 := newSuperuser(t, pool, "root2@example.com")
	const ghost = "00000000-0000-0000-0000-0000000000aa"

	session(t, pool, "users", alive, "+1 day", "")     // pemilik ada → simpan
	session(t, pool, "users", gone, "+1 day", "")      // record dihapus → hapus
	session(t, pool, "_superusers", su, "+1 day", "")  // superuser dihapus → hapus
	session(t, pool, "_superusers", su2, "+1 day", "") // superuser ada → simpan
	session(t, pool, "dihapus", ghost, "+1 day", "")   // collection tidak ada → hapus
	token(t, pool, "users", alive, "+1 hour")          // simpan
	token(t, pool, "users", gone, "+1 hour")           // hapus
	token(t, pool, "_superusers", su, "+1 hour")       // hapus
	token(t, pool, "dihapus", ghost, "+1 hour")        // hapus

	rep, err := (&housekeeping.Housekeeper{Pool: pool}).Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts[housekeeping.StepOrphanSessions] != 3 || rep.Counts[housekeeping.StepOrphanTokens] != 3 {
		t.Fatalf("counts = %v, want 3 sesi dan 3 token yatim", rep.Counts)
	}
	if n := count(t, pool, `SELECT count(*) FROM _sessions WHERE (collection = 'users' AND record_id = $1::uuid) OR (collection = '_superusers' AND record_id = $2::uuid)`, alive, su2); n != 2 {
		t.Errorf("sesi sah tersisa %d, want 2", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _sessions`); n != 2 {
		t.Errorf("sesi tersisa %d, want 2", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _auth_tokens`); n != 1 {
		t.Errorf("token tersisa %d, want 1", n)
	}
}

func TestSweepSingleInstance(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	u := newUser(t, pool, "a@example.com")
	for i := 0; i < 50; i++ {
		session(t, pool, "users", u, "-30 days", "")
	}

	// Kunci dipegang instance lain: putaran dilewati dan tidak ada yang dihapus.
	holder, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	var got bool
	if err := holder.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('kancil_housekeeping', 0))`).Scan(&got); err != nil || !got {
		t.Fatalf("kunci: %v %v", got, err)
	}
	rep, err := (&housekeeping.Housekeeper{Pool: pool}).Sweep(ctx)
	if err != nil || !rep.Skipped || rep.Total() != 0 {
		t.Fatalf("seharusnya dilewati: %+v %v", rep, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _sessions`); n != 50 {
		t.Fatalf("sesi berkurang saat dikunci: %d", n)
	}
	_ = holder.Close(ctx)

	// Beberapa instance bersamaan: setiap baris dihitung tepat sekali, tidak ada yang dobel.
	var wg sync.WaitGroup
	reps := make([]housekeeping.Report, 4)
	errs := make([]error, 4)
	for i := range reps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reps[i], errs[i] = (&housekeeping.Housekeeper{Pool: pool, Batch: 10}).Sweep(ctx)
		}()
	}
	wg.Wait()
	total := 0
	for i := range reps {
		if errs[i] != nil {
			t.Fatalf("instance %d: %v", i, errs[i])
		}
		total += reps[i].Counts[housekeeping.StepSessions]
	}
	if total != 50 {
		t.Errorf("total terhitung %d, want 50 (tidak boleh dobel)", total)
	}
	if n := count(t, pool, `SELECT count(*) FROM _sessions`); n != 0 {
		t.Errorf("sesi tersisa %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'housekeeping.sweep'`); n != 1 {
		t.Errorf("ringkasan _logs %d baris, want 1 (hanya putaran yang bekerja)", n)
	}
}

func TestSweepLargeBatchTakesSeveralRounds(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	u := newUser(t, pool, "a@example.com")
	const n = 5500
	exec(t, pool, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at)
		SELECT 'users', $1::uuid, 'bulk' || g, now() - interval '30 days' FROM generate_series(1, $2) g`, u, n)
	exec(t, pool, `INSERT INTO _auth_tokens (collection, record_id, type, token_hash, expires_at)
		SELECT 'users', $1::uuid, 'otp', 'bulk' || g, now() - interval '3 days' FROM generate_series(1, $2) g`, u, n)

	h := &housekeeping.Housekeeper{Pool: pool} // batch bawaan 1.000
	rep, err := h.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts[housekeeping.StepSessions] != n || rep.Counts[housekeeping.StepTokens] != n {
		t.Fatalf("counts = %v, want %d per jenis", rep.Counts, n)
	}
	// 5.500 baris per jenis = 6 batch penuh/sebagian per jenis → minimal 12 DELETE.
	if rep.Batches < 12 {
		t.Errorf("batches = %d, want ≥ 12 (beberapa putaran)", rep.Batches)
	}
	if c := count(t, pool, `SELECT count(*) FROM _sessions`) + count(t, pool, `SELECT count(*) FROM _auth_tokens`); c != 0 {
		t.Errorf("tersisa %d baris", c)
	}
}

func TestSweepMaxBatchesLeavesRemainderForNextSweep(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	u := newUser(t, pool, "a@example.com")
	exec(t, pool, `INSERT INTO _sessions (collection, record_id, refresh_token_hash, expires_at)
		SELECT 'users', $1::uuid, 'bulk' || g, now() - interval '30 days' FROM generate_series(1, 25) g`, u)
	h := &housekeeping.Housekeeper{Pool: pool, Batch: 10, MaxBatches: 2}
	rep, err := h.Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepSessions] != 20 {
		t.Fatalf("putaran 1: %v %v", rep.Counts, err)
	}
	rep, err = h.Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepSessions] != 5 {
		t.Fatalf("putaran 2: %v %v", rep.Counts, err)
	}
}

func TestRunStopsOnShutdown(t *testing.T) {
	pool := setup(t)
	u := newUser(t, pool, "a@example.com")
	session(t, pool, "users", u, "-30 days", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	h := &housekeeping.Housekeeper{Pool: pool, StartDelay: 10 * time.Millisecond, Interval: 20 * time.Millisecond}
	go func() { h.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for count(t, pool, `SELECT count(*) FROM _sessions`) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run tidak membersihkan")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run tidak berhenti setelah ctx dibatalkan")
	}
}

func TestSweepOutboxTTLAndWatermark(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	const tail = `INSERT INTO _realtime_outbox (collection, record_id, action, data, created_at)
		VALUES ('posts', gen_random_uuid(), 'create', '{}'::jsonb, now() - $1::interval) RETURNING id`
	ins := func(age string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, tail, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old1, old2 := ins("1 hour"), ins("10 minutes")
	fresh := ins("1 minute")

	h := &housekeeping.Housekeeper{Pool: pool}
	rep, err := h.Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepOutbox] != 2 {
		t.Fatalf("sweep: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _realtime_outbox WHERE id = $1`, fresh); n != 1 {
		t.Error("baris baru ikut terhapus")
	}
	if n := count(t, pool, `SELECT count(*) FROM _realtime_outbox WHERE id IN ($1, $2)`, old1, old2); n != 0 {
		t.Error("baris lama tidak terhapus")
	}
	wm := func() int {
		return count(t, pool, `SELECT coalesce((SELECT (value #>> '{}')::int FROM _settings WHERE key = 'realtime.outbox_purged_through'), 0)`)
	}
	if got := wm(); got != int(old2) {
		t.Errorf("watermark = %d, want %d", got, old2)
	}

	// TTL bisa diatur; watermark naik, tidak pernah turun.
	rep, err = (&housekeeping.Housekeeper{Pool: pool, OutboxTTL: 30 * time.Second}).Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepOutbox] != 1 {
		t.Fatalf("sweep TTL pendek: %v %v", rep.Counts, err)
	}
	if got := wm(); got != int(fresh) {
		t.Errorf("watermark = %d, want %d", got, fresh)
	}
	if _, err := h.Sweep(ctx); err != nil || wm() != int(fresh) {
		t.Errorf("watermark berubah tanpa penghapusan: %d %v", wm(), err)
	}

	// Banyak baris: dihapus per batch, watermark = id tertinggi yang dihapus.
	exec(t, pool, `INSERT INTO _realtime_outbox (collection, record_id, action, data, created_at)
		SELECT 'posts', gen_random_uuid(), 'update', '{}'::jsonb, now() - interval '1 hour' FROM generate_series(1, 2500)`)
	var max int
	if err := pool.QueryRow(ctx, `SELECT max(id) FROM _realtime_outbox`).Scan(&max); err != nil {
		t.Fatal(err)
	}
	rep, err = (&housekeeping.Housekeeper{Pool: pool, OutboxTTL: time.Hour / 2}).Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepOutbox] != 2500 || rep.Batches < 3 {
		t.Fatalf("batch besar: %+v %v", rep, err)
	}
	if got := wm(); got != max {
		t.Errorf("watermark = %d, want %d", got, max)
	}
}

func TestSweepMarksAbandonedCronRuns(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	insert := func(job, status, age string) {
		t.Helper()
		exec(t, pool, `INSERT INTO _cron_runs (job, scheduled_at, instance, status, started_at)
			VALUES ($1, now() - $3::interval, 'i', $2, now() - $3::interval)`, job, status, age)
	}
	insert("yatim", "running", "10 minutes")
	insert("baru", "running", "30 seconds")     // belum lewat batas + tenggang
	insert("berjalan", "running", "10 minutes") // masih berjalan: kunci advisory dipegang
	insert("selesai", "ok", "10 minutes")

	// "berjalan" dipegang transaksi lain, seperti job yang sungguh sedang berjalan.
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	const cronLockClass = 0x6b63
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext('berjalan'))`, cronLockClass); err != nil {
		t.Fatal(err)
	}

	rep, err := (&housekeeping.Housekeeper{Pool: pool}).Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepCronRuns] != 1 {
		t.Fatalf("sweep: %v %v", rep.Counts, err)
	}
	state := func(job string) (status string, reason *string, finished bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT status, error, finished_at IS NOT NULL FROM _cron_runs WHERE job = $1`, job).Scan(&status, &reason, &finished); err != nil {
			t.Fatal(err)
		}
		return
	}
	if st, reason, fin := state("yatim"); st != "error" || reason == nil || !strings.HasPrefix(*reason, "abandoned") || !fin {
		t.Errorf("yatim: %s %v %v", st, reason, fin)
	}
	for _, job := range []string{"baru", "berjalan"} {
		if st, reason, _ := state(job); st != "running" || reason != nil {
			t.Errorf("%s tersentuh: %s %v", job, st, reason)
		}
	}
	if st, _, _ := state("selesai"); st != "ok" {
		t.Errorf("selesai: %s", st)
	}
}

func TestSweepLogRetention(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	log := func(msg, age string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO _logs (level, message, created_at) VALUES ('info', $1, now() - $2::interval) RETURNING id`, msg, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldLog := log("lama", "45 days")
	log("lama2", "31 days")
	log("baru", "29 days")
	log("hariini", "1 minute")
	// Riwayat rule permanen menunjuk baris _logs lama; harus tetap ada walau log-nya dihapus.
	exec(t, pool, `INSERT INTO _rule_changes (collection_id, collection, op, before, after, log_id)
		VALUES (gen_random_uuid(), 'posts', 'list', NULL, 'true', $1)`, oldLog)

	h := &housekeeping.Housekeeper{Pool: pool, Batch: 1}
	rep, err := h.Sweep(ctx)
	if err != nil || rep.Counts[housekeeping.StepLogs] != 2 {
		t.Fatalf("bawaan 30 hari: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message IN ('lama', 'lama2')`); n != 0 {
		t.Error("log lama tidak terhapus")
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message IN ('baru', 'hariini')`); n != 2 {
		t.Error("log yang masih berlaku ikut terhapus")
	}
	if n := count(t, pool, `SELECT count(*) FROM _rule_changes WHERE collection = 'posts' AND log_id IS NULL`); n != 1 {
		t.Errorf("_rule_changes harus tetap ada (log_id menjadi NULL): %d", n)
	}

	// Setelan 1 hari: log 29 hari ikut dihapus; ringkasan housekeeping barusan (baru) tetap.
	exec(t, pool, `INSERT INTO _settings (key, value) VALUES ('logs.retention_days', '1')`)
	if rep, err = h.Sweep(ctx); err != nil || rep.Counts[housekeeping.StepLogs] != 1 {
		t.Fatalf("1 hari: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'baru'`); n != 0 {
		t.Error("log 29 hari harus terhapus pada retensi 1 hari")
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'hariini'`); n != 1 {
		t.Error("log hari ini harus tetap ada")
	}

	// 0 = simpan selamanya.
	log("kuno", "400 days")
	exec(t, pool, `UPDATE _settings SET value = '0' WHERE key = 'logs.retention_days'`)
	if rep, err = h.Sweep(ctx); err != nil || rep.Counts[housekeeping.StepLogs] != 0 {
		t.Fatalf("retensi 0: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'kuno'`); n != 1 {
		t.Error("retensi 0 tidak boleh menghapus apa pun")
	}

	// Nilai rusak jatuh ke bawaan 30 hari (bukan menghapus semuanya).
	for _, bad := range []string{`"abc"`, `-5`, `99999`, `1.5`, `null`} {
		exec(t, pool, `UPDATE _settings SET value = $1::jsonb WHERE key = 'logs.retention_days'`, bad)
		days, err := housekeeping.LogRetentionDays(ctx, pool)
		if err != nil || days != housekeeping.DefaultLogRetentionDays {
			t.Errorf("nilai rusak %s → %d (%v), want %d", bad, days, err, housekeeping.DefaultLogRetentionDays)
		}
	}
	if rep, err = h.Sweep(ctx); err != nil || rep.Counts[housekeeping.StepLogs] != 1 {
		t.Fatalf("nilai rusak memakai bawaan: %v %v", rep.Counts, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _logs WHERE message = 'hariini'`); n != 1 {
		t.Error("log hari ini hilang")
	}
}
