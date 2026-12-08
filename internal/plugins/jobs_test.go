package plugins_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func noop(context.Context, *plugins.JobContext) error { return nil }

func TestRegisterJobsValidatesEverythingOrNothing(t *testing.T) {
	r := plugins.NewRegistry()
	good := plugins.Job{Name: "cek-pembayaran", Schedule: "*/5 * * * *", Run: noop}
	cases := []struct {
		name   string
		plugin string
		jobs   []plugins.Job
		want   string
	}{
		{"nama plugin salah", "Midtrans", []plugins.Job{good}, "nama plugin"},
		{"nama job kosong", "midtrans", []plugins.Job{{Schedule: "* * * * *", Run: noop}}, "nama"},
		{"nama job huruf besar", "midtrans", []plugins.Job{{Name: "Cek", Schedule: "* * * * *", Run: noop}}, "nama"},
		{"nama job spasi", "midtrans", []plugins.Job{{Name: "cek bayar", Schedule: "* * * * *", Run: noop}}, "nama"},
		{"nama job garis miring", "midtrans", []plugins.Job{{Name: "a/b", Schedule: "* * * * *", Run: noop}}, "nama"},
		{"nama job titik dua", "midtrans", []plugins.Job{{Name: "plugin:x", Schedule: "* * * * *", Run: noop}}, "nama"},
		{"nama job terlalu panjang", "midtrans", []plugins.Job{{Name: strings.Repeat("a", 61), Schedule: "* * * * *", Run: noop}}, "nama"},
		{"handler nil", "midtrans", []plugins.Job{{Name: "a", Schedule: "* * * * *"}}, "handler kosong"},
		{"jadwal kosong", "midtrans", []plugins.Job{{Name: "a", Run: noop}}, "jadwal"},
		{"jadwal 6 kolom", "midtrans", []plugins.Job{{Name: "a", Schedule: "0 0 * * * *", Run: noop}}, "jadwal"},
		{"jadwal di luar rentang", "midtrans", []plugins.Job{good, {Name: "b", Schedule: "0 25 * * *", Run: noop}}, "jadwal"},
		{"duplikat satu batch", "midtrans", []plugins.Job{good, good}, "dua kali"},
	}
	for _, c := range cases {
		err := r.RegisterJobs(c.plugin, c.jobs...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, harus memuat %q", c.name, err, c.want)
		}
	}
	if len(r.Jobs()) != 0 || len(r.Names()) != 0 {
		t.Fatalf("tidak boleh ada yang terdaftar: %v %v", r.Jobs(), r.Names())
	}

	if err := r.RegisterJobs("midtrans", good, plugins.Job{Name: "rekonsiliasi", Schedule: "@daily", Run: noop}); err != nil {
		t.Fatal(err)
	}
	n := len(r.Jobs())
	if err := r.RegisterJobs("midtrans", plugins.Job{Name: "baru", Schedule: "@hourly", Run: noop}, good); err == nil || !strings.Contains(err.Error(), "sudah terdaftar") || len(r.Jobs()) != n {
		t.Fatalf("duplikat lintas pemanggilan: %v (%d -> %d)", err, n, len(r.Jobs()))
	}
	if err := r.RegisterJobs("xendit", good); err != nil {
		t.Fatalf("plugin lain boleh memakai nama yang sama: %v", err)
	}
	if r.Enabled("midtrans") || r.Enabled("xendit") {
		t.Error("plugin baru nonaktif")
	}
	jobs := r.Jobs()
	if len(jobs) != 3 || jobs[0].FullName != "plugin:midtrans/cek-pembayaran" || jobs[1].FullName != "plugin:midtrans/rekonsiliasi" || jobs[2].FullName != "plugin:xendit/cek-pembayaran" || jobs[0].Enabled {
		t.Errorf("Jobs = %+v", jobs)
	}
	r.SetEnabled("midtrans", true)
	if !r.Jobs()[0].Enabled || r.Jobs()[2].Enabled {
		t.Errorf("Jobs mencerminkan status aktif: %+v", r.Jobs())
	}
	r.Unregister("midtrans")
	if got := r.Jobs(); len(got) != 1 || got[0].Plugin != "xendit" {
		t.Errorf("Unregister mencopot job: %+v", got)
	}
	if plugins.JobName("a", "b") != "plugin:a/b" {
		t.Error("JobName")
	}
}

func jobsEnv(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE job_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var minute0 = time.Date(2026, 3, 2, 10, 5, 0, 0, time.UTC) // Senin 10:05 UTC

func TestSchedulerTickRunsOnlyDueJobsOfEnabledPlugins(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	write := func(msg string) plugins.JobHandler {
		return func(ctx context.Context, j *plugins.JobContext) error {
			_, err := j.DB.Exec(ctx, `INSERT INTO job_log VALUES ($1)`, msg+"@"+j.ScheduledAt.Format("15:04")+j.Plugin+"/"+j.Name)
			return err
		}
	}
	_ = reg.RegisterJobs("midtrans",
		plugins.Job{Name: "tiap-menit", Schedule: "* * * * *", Run: write("a")},
		plugins.Job{Name: "tiap-lima", Schedule: "*/5 * * * *", Run: write("b")},
		plugins.Job{Name: "jam-tiga", Schedule: "0 3 * * *", Run: write("c")},
	)
	_ = reg.RegisterJobs("xendit", plugins.Job{Name: "tiap-menit", Schedule: "* * * * *", Run: write("x")})
	reg.SetEnabled("midtrans", true) // xendit tetap nonaktif

	s := &plugins.Scheduler{Registry: reg, Pool: pool, Instance: "i1"}
	res := s.Tick(context.Background(), minute0.Add(37*time.Second)) // dibulatkan ke menit
	if len(res) != 2 {
		t.Fatalf("hanya 2 job jatuh tempo dan aktif: %+v", res)
	}
	got := map[string]string{}
	for _, r := range res {
		got[r.Job] = r.Status
		if !r.ScheduledAt.Equal(minute0) || r.Trigger != hooks.TriggerSchedule {
			t.Errorf("hasil: %+v", r)
		}
	}
	if got["plugin:midtrans/tiap-menit"] != hooks.CronOK || got["plugin:midtrans/tiap-lima"] != hooks.CronOK {
		t.Errorf("status: %v", got)
	}
	if n := count(t, pool, `SELECT count(*) FROM job_log`); n != 2 {
		t.Errorf("job_log = %d (COMMIT bila sukses)", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE job LIKE 'plugin:%' AND status = 'ok' AND instance = 'i1' AND trigger = 'schedule'`); n != 2 {
		t.Errorf("riwayat _cron_runs: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE job LIKE 'plugin:xendit/%' OR job LIKE '%jam-tiga'`); n != 0 {
		t.Errorf("plugin nonaktif/tidak jatuh tempo tidak boleh meninggalkan jejak: %d", n)
	}

	// Menit yang sama dijalankan lagi (mis. instance lain): diklaim, tidak dijalankan ulang.
	s2 := &plugins.Scheduler{Registry: reg, Pool: pool, Instance: "i2"}
	res = s2.Tick(context.Background(), minute0)
	for _, r := range res {
		if r.Status != hooks.CronClaimed {
			t.Errorf("klaim ganda: %+v", r)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM job_log`); n != 2 {
		t.Errorf("tidak boleh berjalan dua kali: %d", n)
	}

	// Diaktifkan lalu menit berikutnya: job xendit ikut jalan.
	reg.SetEnabled("xendit", true)
	res = s.Tick(context.Background(), minute0.Add(time.Minute))
	if len(res) != 2 { // midtrans/tiap-menit + xendit/tiap-menit (tiap-lima tidak jatuh tempo 10:06)
		t.Fatalf("menit berikutnya: %+v", res)
	}
}

func TestSchedulerFailureRollsBackAndRedacts(t *testing.T) {
	pool := jobsEnv(t)
	var buf bytes.Buffer
	reg := plugins.NewRegistry()
	_ = reg.RegisterJobs("midtrans",
		plugins.Job{Name: "gagal", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			_, _ = j.DB.Exec(ctx, `INSERT INTO job_log VALUES ('gagal-tertulis')`)
			j.Log("mulai", "token=TOK-123")
			return errors.New("provider menolak: api_key=KUNCI-RAHASIA")
		}},
		plugins.Job{Name: "panik", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			_, _ = j.DB.Exec(ctx, `INSERT INTO job_log VALUES ('panik-tertulis')`)
			var m map[string]int
			m["x"] = 1
			return nil
		}},
		plugins.Job{Name: "sukses", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			j.Log("selesai", 3, "item")
			return nil
		}},
	)
	reg.SetEnabled("midtrans", true)
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	by := map[string]hooks.CronResult{}
	for _, r := range s.Tick(context.Background(), minute0) {
		by[r.Job] = r
	}
	if g := by["plugin:midtrans/gagal"]; g.Status != hooks.CronError || !strings.Contains(g.Error, "provider menolak") || strings.Contains(g.Error, "KUNCI-RAHASIA") {
		t.Errorf("gagal: %+v", g)
	} else if len(g.Output) != 1 || strings.Contains(g.Output[0], "TOK-123") || !strings.Contains(g.Output[0], "mulai") {
		t.Errorf("keluaran job gagal tetap tercatat dan tersamarkan: %v", g.Output)
	}
	if p := by["plugin:midtrans/panik"]; p.Status != hooks.CronError || strings.Contains(p.Error, "m[") {
		t.Errorf("panik: %+v", p)
	}
	if su := by["plugin:midtrans/sukses"]; su.Status != hooks.CronOK || len(su.Output) != 1 || su.Output[0] != "selesai 3 item" {
		t.Errorf("sukses: %+v", su)
	}
	if n := count(t, pool, `SELECT count(*) FROM job_log`); n != 0 {
		t.Errorf("job gagal/panik harus ROLLBACK: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE status = 'error' AND job LIKE 'plugin:%' AND error IS NOT NULL`); n != 2 {
		t.Errorf("riwayat error: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE error LIKE '%KUNCI-RAHASIA%'`); n != 0 {
		t.Errorf("kunci tidak boleh masuk riwayat")
	}
	if strings.Contains(buf.String(), "KUNCI-RAHASIA") || strings.Contains(buf.String(), "TOK-123") {
		t.Errorf("log harus tersamarkan: %s", buf.String())
	}
}

func TestSchedulerOverlapTimeoutAndRunNow(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	started, release := make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	_ = reg.RegisterJobs("midtrans",
		plugins.Job{Name: "lambat", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			if runs.Add(1) == 1 {
				close(started)
				<-release
			}
			return nil
		}},
		plugins.Job{Name: "menggantung", Schedule: "0 0 1 1 *", Run: func(ctx context.Context, j *plugins.JobContext) error {
			<-ctx.Done()
			return ctx.Err()
		}},
		plugins.Job{Name: "abaikan-ctx", Schedule: "0 0 1 1 *", Run: func(context.Context, *plugins.JobContext) error {
			time.Sleep(120 * time.Millisecond)
			return nil
		}},
	)
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Timeout: 60 * time.Millisecond}

	// RunNow: tidak ada → ErrJobNotFound; plugin nonaktif → ErrPluginDisabled.
	if _, err := s.RunNow(context.Background(), "midtrans", "tidak-ada"); !errors.Is(err, plugins.ErrJobNotFound) {
		t.Errorf("err = %v", err)
	}
	if _, err := s.RunNow(context.Background(), "tidak-ada", "lambat"); !errors.Is(err, plugins.ErrJobNotFound) {
		t.Errorf("err = %v", err)
	}
	if _, err := s.RunNow(context.Background(), "midtrans", "lambat"); !errors.Is(err, plugins.ErrPluginDisabled) {
		t.Errorf("err = %v", err)
	}
	reg.SetEnabled("midtrans", true)

	// Jadwal pertama berjalan lama; jadwal kedua job yang sama dilewati (kunci advisory), begitu
	// pula "Jalankan sekarang" selama job itu masih berjalan.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.Timeout = time.Minute
		_ = s.Tick(context.Background(), minute0)
	}()
	<-started
	res := s.Tick(context.Background(), minute0.Add(time.Minute))
	var skipped bool
	for _, r := range res {
		if r.Job == "plugin:midtrans/lambat" {
			skipped = r.Status == hooks.CronSkipped
		}
	}
	if !skipped {
		t.Errorf("tumpang tindih harus dilewati: %+v", res)
	}
	if r, err := s.RunNow(context.Background(), "midtrans", "lambat"); err != nil || r.Status != hooks.CronSkipped || r.Trigger != hooks.TriggerRunNow {
		t.Errorf("RunNow saat berjalan: %+v %v", r, err)
	}
	close(release)
	wg.Wait()
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE job = 'plugin:midtrans/lambat' AND status = 'skipped'`); n != 2 {
		t.Errorf("dua baris skipped: %d", n)
	}

	// RunNow normal: dicatat sebagai manual; batas waktu membuat job gagal.
	s.Timeout = 60 * time.Millisecond
	r, err := s.RunNow(context.Background(), "midtrans", "lambat")
	if err != nil || r.Status != hooks.CronOK || r.Trigger != hooks.TriggerRunNow {
		t.Fatalf("RunNow: %+v %v", r, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs WHERE job = 'plugin:midtrans/lambat' AND trigger = 'manual' AND status = 'ok'`); n != 1 {
		t.Errorf("riwayat manual: %d", n)
	}
	for _, name := range []string{"menggantung", "abaikan-ctx"} {
		start := time.Now()
		r, err := s.RunNow(context.Background(), "midtrans", name)
		if err != nil || r.Status != hooks.CronError || time.Since(start) > 3*time.Second {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		if name == "abaikan-ctx" && !strings.Contains(r.Error, "batas waktu") {
			t.Errorf("job yang mengabaikan ctx tetap gagal: %q", r.Error)
		}
	}
}

func TestSchedulerTickPrunesHistoryOnTheHour(t *testing.T) {
	pool := jobsEnv(t)
	ctx := context.Background()
	for _, ago := range []string{"1 day", "10 days"} {
		if _, err := pool.Exec(ctx, `INSERT INTO _cron_runs (job, scheduled_at, instance, started_at) VALUES ('plugin:x/y', now() - $1::interval, 'i', now() - $1::interval)`, ago); err != nil {
			t.Fatal(err)
		}
	}
	reg := plugins.NewRegistry()
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Now: func() time.Time { return time.Now() }}
	s.Tick(ctx, minute0) // menit 05: tidak membersihkan
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs`); n != 2 {
		t.Fatalf("bukan awal jam: %d", n)
	}
	s.Tick(ctx, minute0.Add(55*time.Minute)) // 11:00
	if n := count(t, pool, `SELECT count(*) FROM _cron_runs`); n != 1 {
		t.Fatalf("awal jam: riwayat 10 hari harus dibersihkan, 1 hari tetap: %d", n)
	}
}

func TestSchedulerRunLoopTicksUntilCancelled(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	var ticks atomic.Int32
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "hitung", Schedule: "* * * * *", Run: func(context.Context, *plugins.JobContext) error {
		ticks.Add(1)
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	// Waktu palsu: selalu 40 ms sebelum batas menit berikutnya, dengan menit yang maju tiap panggilan.
	var step atomic.Int64
	now := func() time.Time {
		n := step.Add(1)
		return minute0.Add(time.Duration(n) * time.Minute).Add(-40 * time.Millisecond)
	}
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Now: now}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for ticks.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run harus berhenti setelah ctx dibatalkan")
	}
	if ticks.Load() < 3 {
		t.Errorf("ticks = %d", ticks.Load())
	}
}

func TestJobContextDistinguishesScheduleFromManual(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	var mu sync.Mutex
	var seen []string
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "catat", Schedule: "* * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, strings.Join([]string{j.Plugin, j.Name, map[bool]string{true: "manual", false: "jadwal"}[j.Manual], j.ScheduledAt.Format("15:04")}, "|"))
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	fixed := time.Date(2026, 3, 2, 12, 34, 56, 0, time.UTC)
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Now: func() time.Time { return fixed }}
	s.Tick(context.Background(), minute0)
	if _, err := s.RunNow(context.Background(), "midtrans", "catat"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen, ","); got != "midtrans|catat|jadwal|10:05,midtrans|catat|manual|12:34" {
		t.Errorf("seen = %s", got)
	}
}

// Run menunggu tick yang sedang berjalan sebelum kembali (shutdown tidak memotong job di tengah jalan).
func TestSchedulerRunWaitsForRunningTick(t *testing.T) {
	pool := jobsEnv(t)
	reg := plugins.NewRegistry()
	started := make(chan struct{})
	var finished atomic.Bool
	var once sync.Once
	_ = reg.RegisterJobs("midtrans", plugins.Job{Name: "panjang", Schedule: "* * * * *", Run: func(context.Context, *plugins.JobContext) error {
		once.Do(func() { close(started) })
		time.Sleep(250 * time.Millisecond)
		finished.Store(true)
		return nil
	}})
	reg.SetEnabled("midtrans", true)
	var step atomic.Int64
	now := func() time.Time {
		return minute0.Add(time.Duration(step.Add(1)) * time.Minute).Add(-30 * time.Millisecond)
	}
	s := &plugins.Scheduler{Registry: reg, Pool: pool, Now: now}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("job tidak mulai")
	}
	cancel()
	<-done
	if !finished.Load() {
		t.Error("Run harus menunggu job yang sedang berjalan")
	}
}
