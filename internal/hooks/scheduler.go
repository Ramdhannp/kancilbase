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
	// StaleAfter umur baris "running" tanpa pemegang kunci sebelum dianggap yatim dan ditandai
	// error (default 5 menit); diperiksa tiap 5 menit.
	StaleAfter time.Duration
	Logger     *slog.Logger
	Now        func() time.Time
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
	EveryMinute(ctx, s.now, func(ctx context.Context, at time.Time) { s.Tick(ctx, at) })
}

// EveryMinute memanggil tick di awal setiap menit (dengan menit itu sebagai argumen) di goroutine
// sendiri sampai ctx dibatalkan, lalu menunggu tick yang sedang jalan. Dipakai penjadwal JS dan
// penjadwal plugin.
func EveryMinute(ctx context.Context, now func() time.Time, tick func(ctx context.Context, at time.Time)) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		n := now()
		next := n.Truncate(time.Minute).Add(time.Minute)
		timer := time.NewTimer(next.Sub(n))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		wg.Add(1)
		go func(at time.Time) {
			defer wg.Done()
			tick(ctx, at)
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
		s.Prune(ctx)
	}
	if at.Minute()%ReapEvery == 0 {
		s.reapLogged(ctx)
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
	if job.ScheduleError != "" {
		return CronResult{Job: job.Name, ScheduledAt: at, Trigger: trigger, Status: CronInvalid, Error: job.ScheduleError}
	}
	return s.runClaimed(ctx, claimedJob{
		name: job.Name, schedule: job.Schedule, file: job.File,
		run: func(ctx context.Context, tx pgx.Tx) ([]string, error) { return s.runtime().RunCron(ctx, job, at, tx) },
		onSkip: func(start time.Time, msg string) {
			// Handler tidak dijalankan, jadi track() tidak mencatatnya: catat di sini.
			s.Store.Executions().Add(ctx, Execution{
				At: start.UTC(), File: job.File, Line: job.Line, Target: "cron " + job.Name, Kind: KindCron,
				Status: ExecSkipped, Message: "Dilewati: " + msg + ".", Actor: "cron",
			})
		},
	}, at, trigger)
}

// RunExternal menjalankan job milik pihak lain (mis. plugin) dengan klaim jadwal di _cron_runs,
// kunci advisory per nama, transaksi (COMMIT bila run sukses, ROLLBACK bila error), peringatan job
// lambat, dan riwayat yang sama dengan job JS. name harus unik di antara semua job; schedule
// dipakai untuk peringatan "mendekati jarak antar jadwal".
func (s *Scheduler) RunExternal(ctx context.Context, name, schedule string, at time.Time, trigger string, run func(ctx context.Context, tx pgx.Tx) ([]string, error)) CronResult {
	return s.runClaimed(ctx, claimedJob{name: name, schedule: schedule, run: run}, at, trigger)
}

// claimedJob satu job yang siap diklaim dan dijalankan.
type claimedJob struct {
	name, schedule string
	// file lokasi untuk log (kosong untuk job di luar kb_hooks).
	file   string
	run    func(ctx context.Context, tx pgx.Tx) ([]string, error)
	onSkip func(start time.Time, msg string)
}

func (s *Scheduler) runClaimed(ctx context.Context, job claimedJob, at time.Time, trigger string) CronResult {
	res := CronResult{Job: job.name, ScheduledAt: at, Trigger: trigger}
	tag, err := s.Pool.Exec(ctx,
		`INSERT INTO _cron_runs (job, scheduled_at, instance, trigger) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		job.name, at, s.instance(), trigger)
	if err != nil {
		res.Status, res.Error = CronError, err.Error()
		s.logger().Error("cron: gagal mengklaim jadwal", "job", job.name, "err", err)
		return res
	}
	if tag.RowsAffected() == 0 {
		res.Status = CronClaimed
		return res
	}

	start := time.Now()
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1, hashtext($2))`, cronLockClass, job.name).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return errStillRunning
		}
		out, err := job.run(ctx, tx)
		res.Output = out
		return err
	})
	res.Duration = time.Since(start)
	switch {
	case errors.Is(err, errStillRunning):
		res.Status, res.Error = CronSkipped, "jadwal sebelumnya masih berjalan"
		if job.onSkip != nil {
			job.onSkip(start, res.Error)
		}
	case err != nil:
		res.Status, res.Error = CronError, err.Error() // HookError: "hook file:baris: pesan"
		s.logger().Error("cron: job gagal", "job", job.name, "file", job.file, "err", res.Error, "duration_ms", res.Duration.Milliseconds())
	default:
		res.Status = CronOK
		s.logger().Info("cron: job selesai", "job", job.name, "trigger", trigger, "duration_ms", res.Duration.Milliseconds())
	}
	if res.Status != CronSkipped {
		if res.Warning = slowWarning(job.schedule, at, res.Duration); res.Warning != "" {
			s.logger().Warn("cron: job lambat", "job", job.name, "duration_ms", res.Duration.Milliseconds(), "warning", res.Warning)
		}
	}

	// Catat hasil walau ctx sudah dibatalkan (mis. server berhenti).
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.Pool.Exec(done,
		`UPDATE _cron_runs SET status = $3, finished_at = now(), duration_ms = $4, error = NULLIF($5, ''), warning = NULLIF($6, '')
		 WHERE job = $1 AND scheduled_at = $2`,
		job.name, at, res.Status, res.Duration.Milliseconds(), res.Error, res.Warning); err != nil {
		s.logger().Error("cron: gagal mencatat hasil", "job", job.name, "err", err)
	}
	return res
}

var errStillRunning = errors.New("cron: masih berjalan")

// ReapEvery jarak (menit) pemeriksaan baris running yatim oleh penjadwal.
const ReapEvery = 5

// DefaultStaleAfter umur minimum baris running yatim sebelum ditandai error.
const DefaultStaleAfter = 5 * time.Minute

// staleReason isi kolom error untuk job yang pemrosesnya mati di tengah jalan.
const staleReason = "abandoned: instance berhenti saat job berjalan (tidak ada kunci aktif)"

func (s *Scheduler) reapLogged(ctx context.Context) {
	n, err := s.ReapStale(ctx)
	if err != nil {
		s.logger().Warn("cron: gagal memeriksa job yatim", "err", err)
		return
	}
	if n > 0 {
		s.logger().Warn("cron: job yatim ditandai error", "jumlah", n)
	}
}

// ReapStale menandai error baris _cron_runs berstatus running yang lebih tua dari StaleAfter dan
// tidak lagi dipegang siapa pun: proses yang menjalankannya mati (crash, OOM, dimatikan) sehingga
// transaksi dan kunci advisory-nya sudah lepas. Job yang masih benar-benar berjalan memegang kunci,
// jadi barisnya tidak disentuh. Mengembalikan jumlah baris yang ditandai. Baris yatim tidak pernah
// menghalangi jadwal berikutnya (kunci ikut lepas bersama transaksi), tetapi riwayatnya akan terus
// terlihat "berjalan" tanpa ini.
func (s *Scheduler) ReapStale(ctx context.Context) (int, error) {
	after := s.StaleAfter
	if after <= 0 {
		after = DefaultStaleAfter
	}
	return ReapStaleRuns(ctx, s.Pool, s.now().Add(-after))
}

// ReapStaleRuns isi ReapStale tanpa Scheduler: baris running yang mulai sebelum olderThan dan kunci
// advisory job-nya tidak dipegang siapa pun ditandai error dengan alasan "abandoned". Dipakai juga
// oleh housekeeping, yang berjalan walau folder kb_hooks tidak ada.
func ReapStaleRuns(ctx context.Context, pool *pgxpool.Pool, olderThan time.Time) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Kunci per job dicoba di dalam transaksi ini dan ditahan sampai COMMIT, jadi job yang baru
		// saja diklaim tidak bisa mengambilnya di tengah pemeriksaan.
		rows, err := tx.Query(ctx, `
			UPDATE _cron_runs r SET status = 'error', finished_at = now(), error = $3
			WHERE r.status = 'running' AND r.started_at < $1
			  AND pg_try_advisory_xact_lock($2, hashtext(r.job))
			RETURNING r.job`,
			olderThan, cronLockClass, staleReason)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			n++
		}
		return rows.Err()
	})
	return n, err
}

// Prune menghapus riwayat _cron_runs yang lebih tua dari Retention (default 7 hari).
func (s *Scheduler) Prune(ctx context.Context) {
	keep := s.Retention
	if keep <= 0 {
		keep = 7 * 24 * time.Hour
	}
	if _, err := s.Pool.Exec(ctx, `DELETE FROM _cron_runs WHERE started_at < $1`, s.now().Add(-keep)); err != nil {
		s.logger().Warn("cron: gagal membersihkan riwayat", "err", err)
	}
}
