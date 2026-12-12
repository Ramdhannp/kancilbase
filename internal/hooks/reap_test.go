package hooks

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestReapStale(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	insert := func(job, status, age string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO _cron_runs (job, scheduled_at, instance, status, started_at)
			VALUES ($1, now() - $3::interval, 'i', $2, now() - $3::interval)`, job, status, age); err != nil {
			t.Fatal(err)
		}
	}
	insert("yatim", "running", "10 minutes")
	insert("yatim-lagi", "running", "1 hour")
	insert("baru", "running", "30 seconds")     // belum cukup tua: mungkin baru diklaim
	insert("dipegang", "running", "10 minutes") // masih berjalan: kunci dipegang
	insert("selesai", "ok", "10 minutes")       // bukan running
	insert("dilewati", "skipped", "10 minutes") // bukan running
	insert("gagal", "error", "10 minutes")      // bukan running
	status := func(job string) (st string, errMsg *string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT status, error FROM _cron_runs WHERE job = $1`, job).Scan(&st, &errMsg); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Job "dipegang" masih berjalan di transaksi lain: kuncinya dipegang.
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext('dipegang'))`, cronLockClass); err != nil {
		t.Fatal(err)
	}

	s := &Scheduler{Pool: pool}
	n, err := s.ReapStale(ctx)
	if err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v (hanya 2 baris yatim)", n, err)
	}
	for _, job := range []string{"yatim", "yatim-lagi"} {
		if st, msg := status(job); st != "error" || msg == nil || *msg != staleReason || !strings.Contains(*msg, "instance berhenti saat job berjalan") {
			t.Errorf("%s: %s %v", job, st, msg)
		}
	}
	var finished int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _cron_runs WHERE status = 'error' AND finished_at IS NOT NULL AND job LIKE 'yatim%'`).Scan(&finished)
	if finished != 2 {
		t.Errorf("finished_at harus terisi: %d", finished)
	}
	for job, want := range map[string]string{"baru": "running", "dipegang": "running", "selesai": "ok", "dilewati": "skipped", "gagal": "error"} {
		if st, _ := status(job); st != want {
			t.Errorf("%s: %s, harus tetap %s", job, st, want)
		}
	}
	if _, msg := status("gagal"); msg != nil && *msg == staleReason {
		t.Errorf("baris error lama tidak boleh ditimpa: %v", msg)
	}

	// Setelah pemegang kunci selesai (mis. prosesnya mati), baris itu ikut dibersihkan.
	_ = holder.Rollback(ctx)
	if n, err := s.ReapStale(ctx); err != nil || n != 1 {
		t.Fatalf("setelah kunci lepas: %d %v", n, err)
	}
	if st, _ := status("dipegang"); st != "error" {
		t.Errorf("dipegang: %s", st)
	}
	// Idempoten.
	if n, _ := s.ReapStale(ctx); n != 0 {
		t.Errorf("ulang: %d", n)
	}

	// Batas umur bisa diatur.
	insert("sedang", "running", "2 minutes")
	if n, _ := (&Scheduler{Pool: pool, StaleAfter: time.Minute}).ReapStale(ctx); n != 1 {
		t.Errorf("StaleAfter 1 menit: %d", n)
	}
	insert("sedang2", "running", "2 minutes")
	if n, _ := (&Scheduler{Pool: pool}).ReapStale(ctx); n != 0 {
		t.Errorf("default 5 menit: %d", n)
	}
}

// Tick membersihkan baris yatim tiap ReapEvery menit, bukan tiap menit.
func TestTickReapsOnlyEveryFiveMinutes(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _cron_runs (job, scheduled_at, instance, status, started_at)
		VALUES ('yatim', now() - interval '1 hour', 'i', 'running', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{Store: store, Pool: pool}
	base := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	s.Tick(ctx, base.Add(3*time.Minute)) // 10:03 → tidak memeriksa
	var st string
	_ = pool.QueryRow(ctx, `SELECT status FROM _cron_runs WHERE job = 'yatim'`).Scan(&st)
	if st != "running" {
		t.Fatalf("10:03 tidak boleh memeriksa: %s", st)
	}
	s.Tick(ctx, base.Add(5*time.Minute)) // 10:05 → memeriksa
	_ = pool.QueryRow(ctx, `SELECT status FROM _cron_runs WHERE job = 'yatim'`).Scan(&st)
	if st != "error" {
		t.Fatalf("10:05 harus memeriksa: %s", st)
	}
	if ReapEvery != 5 || DefaultStaleAfter != 5*time.Minute {
		t.Errorf("konstanta: %d %v", ReapEvery, DefaultStaleAfter)
	}
}
