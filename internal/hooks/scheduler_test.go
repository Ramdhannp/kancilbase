package hooks_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func cronEnv(t *testing.T, src string) (*pgxpool.Pool, *hooks.Store) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE jobs_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "jobs.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := hooks.NewStore(hooks.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return pool, store
}

func countRows(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const jobsSrc = `
cronAdd("tiap-menit", "* * * * *", (e) => {
  $app.db().exec("INSERT INTO jobs_log (msg) VALUES ($1)", e.name + "@" + e.scheduledAt);
});
cronAdd("gagal", "*/5 * * * *", (e) => {
  $app.db().exec("INSERT INTO jobs_log (msg) VALUES ('gagal-tertulis')");
  throw new Error("rusak");
});
cronAdd("lambat", "0 0 1 1 *", (e) => {
  $app.db().query("SELECT pg_sleep(0.4)");
});
cronAdd("salah", "0 25 * * *", (e) => {});
`

// Dua instance berdetak di menit yang sama → job hanya berjalan sekali.
func TestSchedulerRunsOncePerTickAcrossInstances(t *testing.T) {
	pool, store := cronEnv(t, jobsSrc)
	at := time.Date(2026, 12, 7, 10, 1, 0, 0, time.UTC) // bukan kelipatan 5: hanya tiap-menit
	a := &hooks.Scheduler{Store: store, Pool: pool, Instance: "a"}
	b := &hooks.Scheduler{Store: store, Pool: pool, Instance: "b"}
	var wg sync.WaitGroup
	results := make([][]hooks.CronResult, 2)
	for i, s := range []*hooks.Scheduler{a, b} {
		wg.Add(1)
		go func(i int, s *hooks.Scheduler) {
			defer wg.Done()
			results[i] = s.Tick(context.Background(), at)
		}(i, s)
	}
	wg.Wait()
	statuses := map[string]int{}
	for _, rs := range results {
		for _, r := range rs {
			if r.Job != "tiap-menit" {
				t.Fatalf("job tak terduga: %+v", r)
			}
			statuses[r.Status]++
		}
	}
	if statuses[hooks.CronOK] != 1 || statuses[hooks.CronClaimed] != 1 {
		t.Fatalf("statuses: %v", statuses)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM jobs_log WHERE msg = 'tiap-menit@2026-12-07T10:01:00Z'`); n != 1 {
		t.Fatalf("job jalan %d kali", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM _cron_runs WHERE job = 'tiap-menit' AND status = 'ok' AND finished_at IS NOT NULL`); n != 1 {
		t.Fatalf("riwayat: %d", n)
	}
}

// Error di job → status error tercatat, tulisan $app.db() di-ROLLBACK; jadwal salah tidak pernah jalan.
func TestSchedulerErrorAndInvalid(t *testing.T) {
	pool, store := cronEnv(t, jobsSrc)
	s := &hooks.Scheduler{Store: store, Pool: pool, Instance: "a"}
	rs := s.Tick(context.Background(), time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC))
	if len(rs) != 2 {
		t.Fatalf("results: %+v", rs)
	}
	var errText string
	if err := pool.QueryRow(context.Background(), `SELECT error FROM _cron_runs WHERE job = 'gagal' AND status = 'error'`).Scan(&errText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errText, "jobs.js:7") || !strings.Contains(errText, "rusak") {
		t.Fatalf("error: %q", errText)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM jobs_log WHERE msg = 'gagal-tertulis'`); n != 0 {
		t.Fatal("tulisan job gagal harus di-rollback")
	}

	var salah hooks.Registration
	for _, j := range store.Current().CronJobs() {
		if j.Name == "salah" {
			salah = j
		}
	}
	if !strings.Contains(salah.ScheduleError, "jam harus 0–23") {
		t.Fatalf("schedule error: %+v", salah)
	}
	if r := s.RunJob(context.Background(), salah, time.Now().UTC().Truncate(time.Minute)); r.Status != hooks.CronInvalid {
		t.Fatalf("invalid: %+v", r)
	}
}

// Jadwal berikutnya datang saat job masih berjalan → "skipped", tidak tumpang tindih.
//
// Tanpa jeda tetap: job "lambat" di sini berhenti di gerbang (advisory lock milik tes) sampai tes
// melepasnya, dan tes baru memicu jadwal kedua setelah Postgres melaporkan job pertama benar-benar
// sedang menunggu gerbang (artinya kunci job sudah dipegang dan handler sedang berjalan).
func TestSchedulerSkipsOverlap(t *testing.T) {
	const gateKey = 7001
	pool, store := cronEnv(t, `cronAdd("lambat", "0 0 1 1 *", (e) => {
  $app.db().query("SELECT pg_advisory_xact_lock(7001)");
});`)
	ctx := context.Background()
	var lambat hooks.Registration
	for _, j := range store.Current().CronJobs() {
		if j.Name == "lambat" {
			lambat = j
		}
	}
	gate, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Release()
	if _, err := gate.Exec(ctx, `SELECT pg_advisory_lock($1)`, gateKey); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			if _, err := gate.Exec(ctx, `SELECT pg_advisory_unlock($1)`, gateKey); err != nil {
				t.Error(err)
			}
		}
	}
	defer release()

	s := &hooks.Scheduler{Store: store, Pool: pool, Instance: "a"}
	t1 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	first := make(chan hooks.CronResult, 1)
	go func() { first <- s.RunJob(ctx, lambat, t1) }()
	// Handler job pertama sedang berjalan = ada sesi yang menunggu gerbang.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if countRows(t, pool, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND classid = 0 AND objid = $1 AND objsubid = 1`, gateKey) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job pertama tidak pernah mulai berjalan")
		}
	}
	running := time.Now()
	second := (&hooks.Scheduler{Store: store, Pool: pool, Instance: "b"}).RunJob(ctx, lambat, t1.Add(time.Minute))
	if second.Status != hooks.CronSkipped {
		t.Fatalf("second: %+v", second)
	}
	// Tahan job pertama sampai durasinya pasti di atas ambang yang diperiksa di bawah, lalu lepaskan.
	time.Sleep(time.Until(running.Add(400 * time.Millisecond)))
	release()
	if r := <-first; r.Status != hooks.CronOK {
		t.Fatalf("first: %+v", r)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM _cron_runs WHERE job = 'lambat' AND status = 'skipped' AND instance = 'b'`); n != 1 {
		t.Fatalf("skipped tidak tercatat: %d", n)
	}
	if l := store.Executions().List(hooks.ExecSkipped, "", 0); len(l) != 1 || l[0].Target != "cron lambat" {
		t.Fatalf("log eksekusi skipped: %+v", l)
	}
	ok := store.Executions().List(hooks.ExecOK, "", 1)
	if len(ok) != 1 || ok[0].DurationMs < 350 || ok[0].Actor != "cron" {
		t.Fatalf("durasi job harus tercatat: %+v", ok)
	}
	var ms int
	_ = pool.QueryRow(context.Background(), `SELECT duration_ms FROM _cron_runs WHERE job = 'lambat' AND status = 'ok'`).Scan(&ms)
	if ms < 350 {
		t.Fatalf("duration_ms: %d", ms)
	}
}

// Run berhenti bersih saat context dibatalkan.
func TestSchedulerRunStops(t *testing.T) {
	pool, store := cronEnv(t, jobsSrc)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { (&hooks.Scheduler{Store: store, Pool: pool}).Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run tidak berhenti")
	}
}

// "Jalankan sekarang": tercatat sebagai trigger manual, job tak dikenal → ErrJobNotFound.
func TestSchedulerRunNow(t *testing.T) {
	pool, store := cronEnv(t, jobsSrc)
	s := &hooks.Scheduler{Store: store, Pool: pool, Instance: "a"}
	r, err := s.RunNow(context.Background(), "tiap-menit")
	if err != nil || r.Status != hooks.CronOK || r.Trigger != "manual" {
		t.Fatalf("%+v %v", r, err)
	}
	r2, _ := s.RunNow(context.Background(), "tiap-menit")
	if r2.Status != hooks.CronOK {
		t.Fatalf("klik kedua harus jalan juga: %+v", r2)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM _cron_runs WHERE job = 'tiap-menit' AND trigger = 'manual' AND duration_ms IS NOT NULL`); n != 2 {
		t.Fatalf("riwayat manual: %d", n)
	}
	if _, err := s.RunNow(context.Background(), "tidak-ada"); err != hooks.ErrJobNotFound {
		t.Fatalf("err: %v", err)
	}
}
