package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

var jobNameFormat = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

const maxJobName = 60

// DefaultJobTimeout batas waktu satu job plugin (sama dengan job JS).
const DefaultJobTimeout = time.Minute

// JobContext data yang diterima handler job.
type JobContext struct {
	Plugin string
	Name   string
	// ScheduledAt menit terjadwal (UTC) untuk jadwal, atau waktu klik untuk "Jalankan sekarang".
	ScheduledAt time.Time
	// Manual true bila dipicu "Jalankan sekarang" dan bukan jadwal.
	Manual bool
	// DB adalah transaksi job: COMMIT bila handler sukses, ROLLBACK bila error atau panic.
	DB records.DB

	mu  sync.Mutex
	out []string
}

// Key kunci idempotensi satu eksekusi job: sama untuk semua instance dan percobaan ulang pada menit
// terjadwal yang sama, unik untuk tiap "Jalankan sekarang". Pakai sebagai Idempotency-Key saat
// memanggil layanan luar (mis. penyedia pembayaran) supaya eksekusi yang di-ROLLBACK lalu diulang
// tidak menggandakan efek di luar database.
func (j *JobContext) Key() string {
	return JobName(j.Plugin, j.Name) + "@" + j.ScheduledAt.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// Log mencatat satu baris keluaran job (tersamarkan, tampil di riwayat job di admin).
func (j *JobContext) Log(args ...any) {
	line := hooks.RedactText(strings.TrimSpace(fmt.Sprintln(args...)))
	j.mu.Lock()
	j.out = append(j.out, line)
	j.mu.Unlock()
}

// JobHandler isi sebuah job. Error membatalkan transaksi job dan dicatat di riwayat.
type JobHandler func(ctx context.Context, job *JobContext) error

// Job satu job terjadwal milik plugin.
type Job struct {
	// Name unik per plugin, huruf kecil/angka/hubung (nama lengkap: plugin:<plugin>/<name>).
	Name string
	// Schedule cron 5 kolom (UTC) atau makro @hourly/@daily/…; divalidasi saat didaftarkan.
	Schedule string
	Run      JobHandler
}

type jobEntry struct {
	Job
	plugin string
	sched  *hooks.Schedule
}

// FullName nama job di riwayat _cron_runs dan admin UI.
func (e jobEntry) fullName() string { return JobName(e.plugin, e.Name) }

// JobName nama lengkap job plugin: plugin:<plugin>/<job>.
func JobName(plugin, job string) string { return hooks.PluginJobPrefix + plugin + "/" + job }

// RegisterJobs mendaftarkan job terjadwal sebuah plugin. Semua-atau-tidak: nama tidak valid atau
// kembar (juga antar pemanggilan), jadwal yang tidak bisa dibaca, atau handler kosong membatalkan
// semuanya. Plugin baru nonaktif; job plugin nonaktif tidak pernah dijadwalkan.
func (r *Registry) RegisterJobs(name string, jobs ...Job) error {
	if !nameFormat.MatchString(name) || len(name) > 40 {
		return fmt.Errorf("nama plugin %q tidak valid", name)
	}
	entries := make([]jobEntry, 0, len(jobs))
	seen := map[string]bool{}
	for i, j := range jobs {
		if !jobNameFormat.MatchString(j.Name) || len(j.Name) > maxJobName {
			return fmt.Errorf("plugin %s job #%d: nama %q tidak valid (huruf kecil, angka, tanda hubung; maks. %d)", name, i, j.Name, maxJobName)
		}
		if j.Run == nil {
			return fmt.Errorf("plugin %s job %s: handler kosong", name, j.Name)
		}
		sched, err := hooks.ParseCron(j.Schedule)
		if err != nil {
			return fmt.Errorf("plugin %s job %s: jadwal tidak valid: %w", name, j.Name, err)
		}
		if seen[j.Name] {
			return fmt.Errorf("plugin %s: job %s didaftarkan dua kali", name, j.Name)
		}
		seen[j.Name] = true
		entries = append(entries, jobEntry{Job: j, plugin: name, sched: sched})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range entries {
		for _, old := range r.jobs {
			if old.plugin == name && old.Name == e.Name {
				return fmt.Errorf("plugin %s: job %s sudah terdaftar", name, e.Name)
			}
		}
	}
	if r.plugins == nil {
		r.plugins = map[string]*plugin{}
	}
	if r.plugins[name] == nil {
		r.plugins[name] = &plugin{}
	}
	r.jobs = append(r.jobs, entries...)
	return nil
}

// JobInfo ringkasan satu job untuk admin UI.
type JobInfo struct {
	Plugin   string `json:"plugin"`
	Name     string `json:"name"`
	FullName string `json:"fullName"` // kunci di riwayat _cron_runs
	Schedule string `json:"schedule"`
	Enabled  bool   `json:"enabled"`
}

// Jobs semua job terdaftar (termasuk milik plugin nonaktif), terurut plugin lalu nama.
func (r *Registry) Jobs() []JobInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]JobInfo, 0, len(r.jobs))
	for _, e := range r.jobs {
		out = append(out, JobInfo{Plugin: e.plugin, Name: e.Name, FullName: e.fullName(), Schedule: e.Schedule, Enabled: r.plugins[e.plugin].enabled})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out
}

// dueJobs job plugin aktif yang jatuh tempo pada menit at, terurut nama lengkap.
func (r *Registry) dueJobs(at time.Time) []jobEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []jobEntry
	for _, e := range r.jobs {
		if r.plugins[e.plugin].enabled && e.sched.Matches(at) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].fullName() < out[j].fullName() })
	return out
}

func (r *Registry) job(plugin, name string) (jobEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, e := range r.jobs {
		if e.plugin == plugin && e.Name == name {
			return e, r.plugins[plugin].enabled
		}
	}
	return jobEntry{}, false
}

// Kesalahan RunNow.
var (
	ErrJobNotFound    = errors.New("job plugin tidak ditemukan")
	ErrPluginDisabled = errors.New("plugin nonaktif")
)

// Scheduler menjalankan job plugin setiap menit dengan mesin yang sama dengan job JS (hooks.Scheduler):
// satu jadwal hanya dijalankan satu instance (klaim di _cron_runs), job yang sama tidak tumpang
// tindih (kunci advisory), handler berjalan di transaksi, dan riwayatnya muncul di admin bersama job JS.
type Scheduler struct {
	Registry *Registry
	Pool     *pgxpool.Pool
	// Instance nama instance di riwayat (default hostname:pid).
	Instance string
	// Timeout batas waktu satu job (default DefaultJobTimeout).
	Timeout time.Duration
	// Retention umur riwayat _cron_runs (default 7 hari).
	Retention time.Duration
	// StaleAfter umur baris "running" yatim sebelum ditandai error (default 5 menit).
	StaleAfter time.Duration
	Logger     *slog.Logger
	Now        func() time.Time
}

func (s *Scheduler) engine() *hooks.Scheduler {
	return &hooks.Scheduler{Pool: s.Pool, Instance: s.Instance, Retention: s.Retention, StaleAfter: s.StaleAfter, Logger: s.Logger, Now: s.Now}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultJobTimeout
}

func (s *Scheduler) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// Run berdetak di awal setiap menit sampai ctx dibatalkan, lalu menunggu job yang sedang jalan.
func (s *Scheduler) Run(ctx context.Context) {
	hooks.EveryMinute(ctx, s.now, func(ctx context.Context, at time.Time) { s.Tick(ctx, at) })
}

// Tick menjalankan semua job plugin aktif yang jatuh tempo pada menit at, paralel, dan menunggu hasilnya.
func (s *Scheduler) Tick(ctx context.Context, at time.Time) []hooks.CronResult {
	at = at.UTC().Truncate(time.Minute)
	if at.Minute() == 0 {
		s.engine().Prune(ctx)
	}
	if at.Minute()%hooks.ReapEvery == 0 {
		if n, err := s.engine().ReapStale(ctx); err != nil {
			s.logger().Warn("job plugin: gagal memeriksa job yatim", "err", err)
		} else if n > 0 {
			s.logger().Warn("job plugin: job yatim ditandai error", "jumlah", n)
		}
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []hooks.CronResult
	)
	for _, e := range s.Registry.dueJobs(at) {
		wg.Add(1)
		go func(e jobEntry) {
			defer wg.Done()
			r := s.run(ctx, e, at, hooks.TriggerSchedule, "cron")
			mu.Lock()
			out = append(out, r)
			mu.Unlock()
		}(e)
	}
	wg.Wait()
	return out
}

// RunNow menjalankan job di luar jadwal ("Jalankan sekarang"): ErrJobNotFound bila tidak ada,
// ErrPluginDisabled bila plugin-nya nonaktif. Tetap memakai kunci advisory: bila job yang sama
// sedang berjalan hasilnya hooks.CronSkipped.
func (s *Scheduler) RunNow(ctx context.Context, plugin, name string) (hooks.CronResult, error) {
	e, enabled := s.Registry.job(plugin, name)
	if e.Run == nil {
		return hooks.CronResult{}, ErrJobNotFound
	}
	if !enabled {
		return hooks.CronResult{}, ErrPluginDisabled
	}
	// Presisi mikrodetik: unik terhadap jadwal menit dan klik berulang.
	return s.run(ctx, e, s.now().UTC().Truncate(time.Microsecond), hooks.TriggerRunNow, "superuser"), nil
}

func (s *Scheduler) run(ctx context.Context, e jobEntry, at time.Time, trigger, actor string) hooks.CronResult {
	return s.engine().RunExternal(ctx, e.fullName(), e.Schedule, at, trigger, func(ctx context.Context, tx pgx.Tx) (out []string, err error) {
		ctx = hooks.WithMeta(ctx, hooks.RequestMeta{Actor: actor})
		ctx, cancel := context.WithTimeout(ctx, s.timeout())
		defer cancel()
		jc := &JobContext{Plugin: e.plugin, Name: e.Name, ScheduledAt: at, Manual: trigger == hooks.TriggerRunNow, DB: tx}
		defer func() {
			if p := recover(); p != nil {
				s.logger().Error("job plugin panik", "job", e.fullName(), "err", hooks.RedactText(fmt.Sprintf("panic: %v\n%s", p, debug.Stack())))
				err = fmt.Errorf("plugin %s: job %s panik", e.plugin, e.Name)
			}
			jc.mu.Lock()
			out = append([]string(nil), jc.out...)
			jc.mu.Unlock()
		}()
		if err := e.Run(ctx, jc); err != nil {
			return nil, errors.New(hooks.RedactText(err.Error()))
		}
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("melebihi batas waktu %s", s.timeout())
		}
		return nil, nil
	})
}
