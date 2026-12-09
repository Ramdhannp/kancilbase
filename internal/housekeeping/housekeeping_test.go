package housekeeping_test

import (
	"context"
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
