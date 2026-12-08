package plugins_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestTryLockAndLock(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	begin := func() records.DB {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	type tx interface {
		records.DB
		Commit(context.Context) error
		Rollback(context.Context) error
	}
	a, b := begin().(tx), begin().(tx)

	if ok, err := plugins.TryLock(ctx, a, "midtrans:order:1"); err != nil || !ok {
		t.Fatalf("a: %v %v", ok, err)
	}
	// Transaksi yang sama boleh mengambil lagi (re-entrant); transaksi lain ditolak tanpa menunggu.
	if ok, _ := plugins.TryLock(ctx, a, "midtrans:order:1"); !ok {
		t.Error("re-entrant dalam transaksi yang sama")
	}
	start := time.Now()
	if ok, err := plugins.TryLock(ctx, b, "midtrans:order:1"); err != nil || ok || time.Since(start) > time.Second {
		t.Fatalf("b harus ditolak segera: %v %v", ok, err)
	}
	// Nama lain independen.
	if ok, _ := plugins.TryLock(ctx, b, "midtrans:order:2"); !ok {
		t.Error("nama berbeda tidak boleh saling memblokir")
	}
	// Lepas bersama transaksi: COMMIT maupun ROLLBACK.
	if err := a.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := plugins.TryLock(ctx, b, "midtrans:order:1"); !ok {
		t.Error("setelah COMMIT kunci harus lepas")
	}
	c := begin().(tx)
	if ok, _ := plugins.TryLock(ctx, c, "midtrans:order:2"); ok {
		t.Error("order:2 masih dipegang b")
	}
	_ = b.Rollback(ctx)
	if ok, _ := plugins.TryLock(ctx, c, "midtrans:order:2"); !ok {
		t.Error("setelah ROLLBACK kunci harus lepas")
	}

	// Lock menunggu sampai dilepas; ctx habis → error, tidak menggantung.
	d := begin().(tx)
	got := make(chan error, 1)
	go func() { got <- plugins.Lock(ctx, d, "midtrans:order:2") }()
	select {
	case err := <-got:
		t.Fatalf("Lock harus menunggu selama c memegang kunci: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	_ = c.Commit(ctx)
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("Lock setelah dilepas: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Lock tidak terbangun setelah kunci dilepas")
	}
	e := begin().(tx)
	tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := plugins.Lock(tctx, e, "midtrans:order:2"); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("Lock harus berhenti saat ctx habis: %v", err)
	}
	_ = d.Rollback(ctx)
	_ = e.Rollback(ctx)
}

// Di pool kunci "xact" langsung lepas di akhir perintah; ditolak supaya tidak terasa aman padahal tidak.
func TestLockRejectsPoolAndNil(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if ok, err := plugins.TryLock(ctx, pool, "x"); !errors.Is(err, plugins.ErrLockNeedsTransaction) || ok {
		t.Errorf("TryLock pool: %v %v", ok, err)
	}
	if err := plugins.Lock(ctx, pool, "x"); !errors.Is(err, plugins.ErrLockNeedsTransaction) {
		t.Errorf("Lock pool: %v", err)
	}
	if _, err := plugins.TryLock(ctx, nil, "x"); !errors.Is(err, plugins.ErrLockNeedsTransaction) {
		t.Errorf("TryLock nil: %v", err)
	}
	// Dalam Scope (savepoint) kunci tetap sah dan ikut transaksi luar.
	tx, _ := pool.Begin(ctx)
	defer tx.Rollback(ctx)
	if err := plugins.Scope(ctx, tx, func(d records.DB) error {
		ok, err := plugins.TryLock(ctx, d, "dalam-scope")
		if err != nil || !ok {
			return fmt.Errorf("TryLock di Scope: %v %v", ok, err)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	other, _ := pool.Begin(ctx)
	defer other.Rollback(ctx)
	if ok, _ := plugins.TryLock(ctx, other, "dalam-scope"); ok {
		t.Error("kunci dari Scope yang sukses harus tetap dipegang transaksi luar")
	}
}

// Kelas kunci plugin tidak bentrok dengan kunci job cron: kunci plugin bernama sama persis dengan
// nama job yang dipegang pihak lain tidak membuat job dilewati.
func TestLockClassDoesNotCollideWithCronLock(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	name := "plugin:midtrans/sama"
	type probe struct{ same, other bool }
	inJob := make(chan probe, 1)
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "sama", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
		same, err1 := plugins.TryLock(ctx, j.DB, name)
		other, err2 := plugins.TryLock(ctx, j.DB, "nama-lain")
		inJob <- probe{same, other}
		return errors.Join(err1, err2)
	}})
	reg.SetEnabled("midtrans", true)
	holder, _ := pool.Begin(ctx)
	defer holder.Rollback(ctx)
	if ok, _ := plugins.TryLock(ctx, holder, name); !ok {
		t.Fatal("holder")
	}
	s := &plugins.Scheduler{Registry: reg, Pool: pool}
	res := s.Tick(ctx, minute0)
	if len(res) != 1 || res[0].Status != hooks.CronOK {
		t.Fatalf("kunci plugin tidak boleh membuat job cron dilewati: %+v", res)
	}
	if p := <-inJob; p.same || !p.other {
		t.Errorf("di dalam job: kunci bernama sama dipegang holder (%v), nama lain bebas (%v)", p.same, p.other)
	}
}

func TestJobKeyIsStablePerRunAndUniquePerManualRun(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	var mu sync.Mutex
	var keys []string
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "kunci", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
		mu.Lock()
		keys = append(keys, j.Key())
		mu.Unlock()
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	clock := time.Date(2026, 3, 2, 12, 0, 0, 1000, time.UTC)
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Now: func() time.Time { clock = clock.Add(time.Microsecond); return clock }}
	s.Tick(context.Background(), minute0.Add(20*time.Second))
	if len(keys) != 1 || keys[0] != "plugin:midtrans/kunci@2026-03-02T10:05:00.000000Z" {
		t.Fatalf("kunci jadwal: %v", keys)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.RunNow(context.Background(), "midtrans", "kunci"); err != nil {
			t.Fatal(err)
		}
	}
	if len(keys) != 3 || keys[1] == keys[2] || keys[1] == keys[0] {
		t.Errorf("kunci manual harus unik: %v", keys)
	}
}

// Banyak instance (pool sendiri-sendiri) berdetak pada menit yang sama: tiap job tepat sekali.
func TestManyInstancesRunEachScheduledJobExactlyOnce(t *testing.T) {
	adminPool, dbURL := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, adminPool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, `CREATE TABLE job_effect (job text NOT NULL, minute text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	const jobs, instances, minutes = 6, 6, 4
	reg := plugins.NewRegistry()
	var ran atomic.Int64
	for i := 0; i < jobs; i++ {
		_ = reg.RegisterJobs("midtrans", plugins.Job{Name: fmt.Sprintf("job-%d", i), Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			ran.Add(1)
			time.Sleep(20 * time.Millisecond) // beri peluang instance lain berlomba
			_, err := j.DB.Exec(ctx, `INSERT INTO job_effect VALUES ($1, $2)`, j.Name, j.ScheduledAt.Format("15:04"))
			return err
		}})
	}
	reg.SetEnabled("midtrans", true)
	var scheds []*plugins.Scheduler
	for i := 0; i < instances; i++ {
		p, err := pgxpool.New(ctx, dbURL)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		scheds = append(scheds, &plugins.Scheduler{Registry: reg, Pool: p, Instance: fmt.Sprintf("node-%d", i)})
	}
	var statuses sync.Map // status -> *atomic.Int64
	count := func(st string) *atomic.Int64 {
		v, _ := statuses.LoadOrStore(st, new(atomic.Int64))
		return v.(*atomic.Int64)
	}
	for m := 0; m < minutes; m++ {
		at := minute0.Add(time.Duration(m) * time.Minute)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, s := range scheds {
			wg.Add(1)
			go func(s *plugins.Scheduler) {
				defer wg.Done()
				<-start
				for _, r := range s.Tick(ctx, at) {
					count(r.Status).Add(1)
				}
			}(s)
		}
		close(start)
		wg.Wait()
	}
	if got := ran.Load(); got != jobs*minutes {
		t.Fatalf("handler dijalankan %d kali, harus %d (tepat sekali per job per menit)", got, jobs*minutes)
	}
	var n int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM job_effect`).Scan(&n); err != nil || n != jobs*minutes {
		t.Fatalf("efek tercatat %d, harus %d (%v)", n, jobs*minutes, err)
	}
	var distinct int
	_ = adminPool.QueryRow(ctx, `SELECT count(*) FROM (SELECT DISTINCT job, minute FROM job_effect) x`).Scan(&distinct)
	if distinct != jobs*minutes {
		t.Fatalf("ada efek ganda: %d unik dari %d", distinct, n)
	}
	if ok := count("ok").Load(); ok != jobs*minutes {
		t.Errorf("ok = %d", ok)
	}
	if cl := count("claimed").Load(); cl != jobs*minutes*(instances-1) {
		t.Errorf("claimed = %d, harus %d", cl, jobs*minutes*(instances-1))
	}
	if sk := count("skipped").Load(); sk != 0 {
		t.Errorf("tidak ada yang dilewati pada menit berbeda yang berurutan: %d", sk)
	}
	var rows, okRows int
	_ = adminPool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'ok') FROM _cron_runs`).Scan(&rows, &okRows)
	if rows != jobs*minutes || okRows != rows {
		t.Errorf("riwayat: %d baris (%d ok), harus %d", rows, okRows, jobs*minutes)
	}
}

// Setelah restart pada menit yang sama, jadwal yang sudah diklaim tidak dijalankan ulang.
func TestRestartInSameMinuteDoesNotRerun(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	var ran atomic.Int32
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "sekali", Schedule: "* * * * *", Run: func(context.Context, *plugins.JobContext) error {
		ran.Add(1)
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	ctx := context.Background()
	(&plugins.Scheduler{Registry: reg, Pool: pool, Instance: "sebelum-restart"}).Tick(ctx, minute0)
	res := (&plugins.Scheduler{Registry: reg, Pool: pool, Instance: "sesudah-restart"}).Tick(ctx, minute0.Add(30*time.Second))
	if ran.Load() != 1 || len(res) != 1 || res[0].Status != hooks.CronClaimed {
		t.Fatalf("ran=%d res=%+v", ran.Load(), res)
	}
}

// Job yang gagal tetap menahan jadwalnya: tidak dicoba ulang otomatis di menit yang sama.
func TestFailedJobIsNotRetriedInSameMinute(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	var ran atomic.Int32
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "gagal", Schedule: "* * * * *", Run: func(context.Context, *plugins.JobContext) error {
		ran.Add(1)
		return errors.New("gagal")
	}})
	reg.SetEnabled("midtrans", true)
	ctx := context.Background()
	s := &plugins.Scheduler{Registry: reg, Pool: pool}
	s.Tick(ctx, minute0)
	s.Tick(ctx, minute0)
	if ran.Load() != 1 {
		t.Errorf("dijalankan %d kali", ran.Load())
	}
}

// Baris running yatim (instance mati) dibersihkan oleh Tick pada menit kelipatan 5 dan tidak
// menghalangi jadwal berikutnya.
func TestSchedulerReapsOrphanedRunningRows(t *testing.T) {
	pool := jobsEnv(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO _cron_runs (job, scheduled_at, instance, status, started_at)
		VALUES ('plugin:midtrans/yatim', $1, 'mati', 'running', now() - interval '20 minutes')`, minute0.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	reg := plugins.NewRegistry()
	var ran atomic.Int32
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "yatim", Schedule: "* * * * *", Run: func(context.Context, *plugins.JobContext) error {
		ran.Add(1)
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	s := &plugins.Scheduler{Registry: reg, Pool: pool}
	s.Tick(ctx, minute0.Add(time.Minute)) // 10:06: job berjalan, belum ada pemeriksaan yatim
	if ran.Load() != 1 || count(t, pool, `SELECT count(*) FROM _cron_runs WHERE status = 'running'`) != 1 {
		t.Fatalf("yatim tidak menghalangi jadwal baru; belum dibersihkan di 10:06: ran=%d", ran.Load())
	}
	s.Tick(ctx, minute0.Add(5*time.Minute)) // 10:10: pemeriksaan
	if count(t, pool, `SELECT count(*) FROM _cron_runs WHERE status = 'running'`) != 0 {
		t.Errorf("yatim harus ditandai error")
	}
	var msg string
	if err := pool.QueryRow(ctx, `SELECT error FROM _cron_runs WHERE instance = 'mati'`).Scan(&msg); err != nil || !strings.Contains(msg, "instance berhenti saat job berjalan") {
		t.Errorf("pesan: %q %v", msg, err)
	}

	// StaleAfter diteruskan ke mesin: ambang 1 jam tidak menyentuh baris berumur 20 menit.
	if _, err := pool.Exec(ctx, `INSERT INTO _cron_runs (job, scheduled_at, instance, status, started_at)
		VALUES ('plugin:midtrans/yatim2', $1, 'mati2', 'running', now() - interval '20 minutes')`, minute0.Add(-40*time.Minute)); err != nil {
		t.Fatal(err)
	}
	(&plugins.Scheduler{Registry: reg, Pool: pool, StaleAfter: time.Hour}).Tick(ctx, minute0.Add(10*time.Minute))
	if count(t, pool, `SELECT count(*) FROM _cron_runs WHERE instance = 'mati2' AND status = 'running'`) != 1 {
		t.Error("StaleAfter 1 jam: baris 20 menit tidak boleh dibersihkan")
	}
	(&plugins.Scheduler{Registry: reg, Pool: pool}).Tick(ctx, minute0.Add(15*time.Minute))
	if count(t, pool, `SELECT count(*) FROM _cron_runs WHERE instance = 'mati2' AND status = 'error'`) != 1 {
		t.Error("default 5 menit: baris 20 menit harus dibersihkan")
	}
}
