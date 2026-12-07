package hooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// cronLockClass kunci advisory kelas "kc" (kancil cron); kunci kedua = hashtext(nama job).
// Bentuk dua-int ini tidak bisa bertabrakan dengan kunci bigint migrasi.
const cronLockClass = 0x6b63

// Status hasil satu jadwal job.
const (
	CronOK      = "ok"
	CronError   = "error"
	CronSkipped = "skipped" // job yang sama masih berjalan dari jadwal sebelumnya
	CronClaimed = "claimed" // jadwal ini sudah diambil instance lain; tidak dicatat ulang
	CronInvalid = "invalid" // jadwal tidak valid; job tidak pernah jalan
)

// CronResult hasil menjalankan satu job untuk satu menit terjadwal.
type CronResult struct {
	Job         string
	ScheduledAt time.Time
	Status      string
	Error       string
	Output      []string
	Duration    time.Duration
	Trigger     string
	Warning     string
}

// Scheduler menjalankan job cronAdd setiap menit. Aman dijalankan di banyak instance:
//   - baris _cron_runs (job, scheduled_at) diklaim lewat INSERT ... ON CONFLICT DO NOTHING,
//     sehingga satu jadwal hanya dijalankan satu instance;
//   - selama job berjalan, transaksinya memegang pg_try_advisory_xact_lock per job, sehingga
//     job yang lambat tidak pernah tumpang tindih dengan jadwal berikutnya (dicatat "skipped").
//
// Handler berjalan di dalam transaksi itu: $app.db() di-COMMIT bila sukses, ROLLBACK bila error.
type Scheduler struct {
	Store *Store
	Pool  *pgxpool.Pool
	// Instance nama instance di riwayat (default hostname:pid).
	Instance string
	// Timeout batas waktu satu job (default 60 detik).
	Timeout time.Duration
	// Retention umur riwayat _cron_runs (default 7 hari); dibersihkan tiap jam.
	Retention time.Duration
	Logger    *slog.Logger
	Now       func() time.Time
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Scheduler) instance() string {
	if s.Instance != "" {
		return s.Instance
	}
	host, _ := os.Hostname()
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

func (s *Scheduler) runtime() *Runtime {
	t := s.Timeout
	if t <= 0 {
		t = time.Minute
	}
	return &Runtime{Store: s.Store, Timeout: t, Logger: s.logger()}
}

// Run berdetak di awal setiap menit sampai ctx dibatalkan, lalu menunggu job yang sedang jalan.
func (s *Scheduler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		now := s.now()
		next := now.Truncate(time.Minute).Add(time.Minute)
		timer := time.NewTimer(next.Sub(now))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		wg.Add(1)
		go func(at time.Time) {
			defer wg.Done()
			s.Tick(ctx, at)
		}(next)
	}
}

// Tick menjalankan semua job yang jatuh tempo pada menit `at` secara paralel dan menunggu hasilnya.
func (s *Scheduler) Tick(ctx context.Context, at time.Time) []CronResult {
	at = at.UTC().Truncate(time.Minute)
	reg := s.Store.Current()
	if reg == nil {
		return nil
	}
	if at.Minute() == 0 {
		s.prune(ctx)
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []CronResult
	)
	for _, job := range reg.CronJobs() {
		if job.ScheduleError != "" {
			continue
		}
		sched, err := ParseCron(job.Schedule)
		if err != nil || !sched.Matches(at) {
			continue
		}
		wg.Add(1)
		go func(job Registration) {
			defer wg.Done()
			r := s.RunJob(ctx, job, at)
			mu.Lock()
			out = append(out, r)
			mu.Unlock()
		}(job)
	}
	wg.Wait()
	return out
}

// RunJob mengklaim lalu menjalankan satu job untuk menit `at`.
func (s *Scheduler) RunJob(ctx context.Context, job Registration, at time.Time) CronResult {
	return s.runJob(ctx, job, at, TriggerSchedule)
}

// Pemicu job cron.
const (
	TriggerSchedule = "schedule"
	// TriggerRunNow tombol "Jalankan sekarang" di admin; disimpan sebagai "manual".
	TriggerRunNow = "manual"
)

// ErrJobNotFound job dengan nama itu tidak terdaftar di registry aktif.
var ErrJobNotFound = errors.New("job cron tidak ditemukan")

// RunNow menjalankan job di luar jadwal. Tetap memakai kunci advisory: bila job yang sama
// sedang berjalan, hasilnya CronSkipped. Job dengan jadwal tidak valid tetap boleh dicoba.
func (s *Scheduler) RunNow(ctx context.Context, name string) (CronResult, error) {
	for _, job := range s.Store.Current().CronJobs() {
		if job.Name == name {
			job.ScheduleError = ""
			// Presisi mikrodetik: unik terhadap jadwal menit dan klik berulang.
			return s.runJob(ctx, job, s.now().UTC().Truncate(time.Microsecond), TriggerRunNow), nil
		}
	}
	return CronResult{}, ErrJobNotFound
}

// SlowRatio durasi job di atas bagian ini dari jarak antar jadwal memicu peringatan.
const SlowRatio = 0.8

// slowWarning peringatan bila durasi mendekati jarak ke jadwal berikutnya (jadwal bisa terlewat
// karena kunci advisory masih dipegang).
func slowWarning(schedule string, at time.Time, d time.Duration) string {
	sched, err := ParseCron(schedule)
	if err != nil {
		return ""
	}
	first := sched.Next(at.Add(-time.Minute))
	second := sched.Next(first)
	if first.IsZero() || second.IsZero() {
		return ""
	}
	gap := second.Sub(first)
	if float64(d) < SlowRatio*float64(gap) {
		return ""
	}
	return fmt.Sprintf("Durasi %s mendekati jarak antar jadwal (%s); jadwal berikutnya bisa dilewati.", d.Round(time.Millisecond), gap)
}

func (s *Scheduler) runJob(ctx context.Context, job Registration, at time.Time, trigger string) CronResult {
	res := CronResult{Job: job.Name, ScheduledAt: at, Trigger: trigger}
	if job.ScheduleError != "" {
		res.Status, res.Error = CronInvalid, job.ScheduleError
		return res
	}
	tag, err := s.Pool.Exec(ctx,
		`INSERT INTO _cron_runs (job, scheduled_at, instance, trigger) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		job.Name, at, s.instance(), trigger)
	if err != nil {
		res.Status, res.Error = CronError, err.Error()
		s.logger().Error("cron: gagal mengklaim jadwal", "job", job.Name, "err", err)
		return res
	}
	if tag.RowsAffected() == 0 {
		res.Status = CronClaimed
		return res
	}

	start := time.Now()
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1, hashtext($2))`, cronLockClass, job.Name).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return errStillRunning
		}
		out, err := s.runtime().RunCron(ctx, job, at, tx)
		res.Output = out
		return err
	})
	res.Duration = time.Since(start)
	switch {
	case errors.Is(err, errStillRunning):
		res.Status, res.Error = CronSkipped, "jadwal sebelumnya masih berjalan"
		// Handler tidak dijalankan, jadi track() tidak mencatatnya: catat di sini.
		s.Store.Executions().Add(ctx, Execution{
			At: start.UTC(), File: job.File, Line: job.Line, Target: "cron " + job.Name, Kind: KindCron,
			Status: ExecSkipped, Message: "Dilewati: " + res.Error + ".", Actor: "cron",
		})
	case err != nil:
		res.Status, res.Error = CronError, err.Error() // HookError: "hook file:baris: pesan"
		s.logger().Error("cron: job gagal", "job", job.Name, "file", job.File, "err", res.Error, "duration_ms", res.Duration.Milliseconds())
	default:
		res.Status = CronOK
		s.logger().Info("cron: job selesai", "job", job.Name, "trigger", trigger, "duration_ms", res.Duration.Milliseconds())
	}
	if res.Status != CronSkipped {
		if res.Warning = slowWarning(job.Schedule, at, res.Duration); res.Warning != "" {
			s.logger().Warn("cron: job lambat", "job", job.Name, "duration_ms", res.Duration.Milliseconds(), "warning", res.Warning)
		}
	}

	// Catat hasil walau ctx sudah dibatalkan (mis. server berhenti).
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.Pool.Exec(done,
		`UPDATE _cron_runs SET status = $3, finished_at = now(), duration_ms = $4, error = NULLIF($5, ''), warning = NULLIF($6, '')
		 WHERE job = $1 AND scheduled_at = $2`,
		job.Name, at, res.Status, res.Duration.Milliseconds(), res.Error, res.Warning); err != nil {
		s.logger().Error("cron: gagal mencatat hasil", "job", job.Name, "err", err)
	}
	return res
}

var errStillRunning = errors.New("cron: masih berjalan")

func (s *Scheduler) prune(ctx context.Context) {
	keep := s.Retention
	if keep <= 0 {
		keep = 7 * 24 * time.Hour
	}
	if _, err := s.Pool.Exec(ctx, `DELETE FROM _cron_runs WHERE started_at < $1`, s.now().Add(-keep)); err != nil {
		s.logger().Warn("cron: gagal membersihkan riwayat", "err", err)
	}
}
