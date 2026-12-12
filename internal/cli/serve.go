package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/api"
	"github.com/Ramdhannp/kancilbase/internal/clientip"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/db"
	"github.com/Ramdhannp/kancilbase/internal/devpg"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// DefaultStorageDir folder isi berkas bawaan (driver lokal); dibuat saat berkas pertama diunggah.
const DefaultStorageDir = "kb_storage"

// DefaultHTTPAddr alamat bawaan (port 8090, seperti contoh di dokumentasi).
const DefaultHTTPAddr = ":8090"

// envInt nilai bilangan bulat dari environment; kosong atau tidak valid = 0 (bawaan).
func envInt(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0
	}
	return n
}

// serverFlags flag bersama serve dan dev.
type serverFlags struct {
	cfg       config.Flags
	http      string
	hooksDir  string
	publicURL string
	// trustedProxies daftar CIDR proxy yang boleh menentukan alamat dan skema klien (X-Forwarded-For/-Proto).
	trustedProxies string
	// corsOrigins daftar origin yang boleh memanggil API lintas-origin ("*" atau origin persis; kosong = nonaktif).
	corsOrigins string
	// storageDir folder isi berkas untuk driver lokal.
	storageDir string
	// Batas koneksi realtime anonim bersamaan: 0 = bawaan broker (1000 per instance, 20 per alamat), negatif = tanpa batas.
	rtAnonMax, rtAnonPerIP, rtMaxTopics int
	// housekeepingInterval jarak putaran pembersihan tabel sistem (0 = bawaan 10 menit).
	housekeepingInterval time.Duration
	// realtimeOutboxTTL umur baris _realtime_outbox sebelum dibersihkan; juga jendela replay Last-Event-ID
	// (0 = bawaan 5 menit).
	realtimeOutboxTTL time.Duration
	// envErrs kesalahan nilai environment yang baru bisa dilaporkan setelah flag di-parse.
	envErrs []error
}

// envDuration durasi Go ("10m", "90s") dari environment; kosong = 0 (bawaan). Nilai yang tidak valid
// dicatat di f.envErrs dan dilaporkan oleh validateServerFlags.
func (f *serverFlags) envDuration(name, v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		f.envErrs = append(f.envErrs, usagef("%s %q tidak valid: pakai durasi seperti 10m atau 90s", name, v))
		return 0
	}
	return d
}

func (a *App) registerServerFlags(fs *flag.FlagSet, f *serverFlags) {
	f.cfg.Register(fs)
	fs.StringVar(&f.http, "http", firstNonEmpty(a.env("KANCIL_HTTP"), DefaultHTTPAddr), "alamat HTTP (bawaan: KANCIL_HTTP, lalu :8090)")
	fs.StringVar(&f.hooksDir, "hooks-dir", firstNonEmpty(a.env("KANCIL_HOOKS_DIR"), hooks.DefaultDir), "folder JS hooks (bawaan: KANCIL_HOOKS_DIR, lalu ./kb_hooks)")
	fs.StringVar(&f.storageDir, "storage-dir", firstNonEmpty(a.env("KANCIL_STORAGE_DIR"), DefaultStorageDir), "folder penyimpanan berkas driver lokal (bawaan: KANCIL_STORAGE_DIR, lalu ./kb_storage)")
	fs.IntVar(&f.rtAnonMax, "realtime-anon-max", envInt(a.env("KANCIL_REALTIME_ANON_MAX")), "batas koneksi realtime tanpa login per instance (bawaan: KANCIL_REALTIME_ANON_MAX, lalu 1000; negatif = tanpa batas)")
	fs.IntVar(&f.rtMaxTopics, "realtime-max-topics", envInt(a.env("KANCIL_REALTIME_MAX_TOPICS")), "batas topik langganan realtime per koneksi (bawaan: KANCIL_REALTIME_MAX_TOPICS, lalu 25; negatif = tanpa batas)")
	fs.IntVar(&f.rtAnonPerIP, "realtime-anon-per-ip", envInt(a.env("KANCIL_REALTIME_ANON_PER_IP")), "batas koneksi realtime tanpa login per alamat (bawaan: KANCIL_REALTIME_ANON_PER_IP, lalu 20; naikkan di belakang proxy yang tidak meneruskan alamat klien; negatif = tanpa batas)")
	fs.DurationVar(&f.housekeepingInterval, "housekeeping-interval", f.envDuration("KANCIL_HOUSEKEEPING_INTERVAL", a.env("KANCIL_HOUSEKEEPING_INTERVAL")), "jarak pembersihan berkala sesi, token, dan tabel sistem lain (bawaan: KANCIL_HOUSEKEEPING_INTERVAL, lalu 10m)")
	fs.DurationVar(&f.realtimeOutboxTTL, "realtime-outbox-ttl", f.envDuration("KANCIL_REALTIME_OUTBOX_TTL", a.env("KANCIL_REALTIME_OUTBOX_TTL")), "umur event realtime di outbox sebelum dibersihkan, sekaligus jendela replay Last-Event-ID (bawaan: KANCIL_REALTIME_OUTBOX_TTL, lalu 5m)")
	fs.StringVar(&f.trustedProxies, "trusted-proxies", a.env("KANCIL_TRUSTED_PROXIES"), "daftar CIDR proxy tepercaya dipisah koma, mis. 10.0.0.0/8,127.0.0.1/32; dari sana X-Forwarded-For dan X-Forwarded-Proto dipercaya (bawaan: KANCIL_TRUSTED_PROXIES, lalu kosong)")
	fs.StringVar(&f.corsOrigins, "cors-origins", a.env("KANCIL_CORS_ORIGINS"), "origin yang boleh memanggil API dari peramban, dipisah koma, mis. https://app.contoh.id,http://localhost:5173, atau * (bawaan: KANCIL_CORS_ORIGINS, lalu kosong = tanpa header CORS; /api/admin dan /_/ tidak pernah)")
	fs.StringVar(&f.publicURL, "public-url", a.env("KANCIL_PUBLIC_URL"), "URL publik server, untuk callback OAuth2 dan contoh API (bawaan: KANCIL_PUBLIC_URL)")
}

const serveUsage = `Pemakaian: kancil serve [flag]

Menjalankan server KancilBase. Koneksi database dibaca dari DATABASE_URL (tidak lewat flag,
supaya password tidak tersimpan di riwayat shell). Migrasi sistem dijalankan otomatis; migrasi
proyek di --migrations-dir dijalankan dengan "kancil migrate up" saat deploy.

Contoh:
  DATABASE_URL=postgres://… KANCIL_ENV=production kancil serve --http :8090
  kancil serve --public-url https://api.contoh.id --hooks-dir ./kb_hooks`

func (a *App) serve(ctx context.Context, args []string) error {
	var f serverFlags
	fs := a.flags("serve", serveUsage)
	a.registerServerFlags(fs, &f)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if err := a.validateServerFlags(fs, f); err != nil {
		return err
	}
	dsn := a.env("DATABASE_URL")
	if err := validateDatabaseURL(dsn); err != nil {
		return err
	}
	return a.runServer(ctx, f, dsn)
}

// validateServerFlags memeriksa flag serve/dev sebelum apa pun dijalankan.
func (a *App) validateServerFlags(fs *flag.FlagSet, f serverFlags) error {
	if len(f.envErrs) > 0 {
		return f.envErrs[0]
	}
	if f.housekeepingInterval < 0 {
		return usagef("--housekeeping-interval %s tidak boleh negatif", f.housekeepingInterval)
	}
	if f.realtimeOutboxTTL < 0 {
		return usagef("--realtime-outbox-ttl %s tidak boleh negatif", f.realtimeOutboxTTL)
	}
	if err := validateHTTPAddr(f.http); err != nil {
		return err
	}
	if err := validatePublicURL(f.publicURL); err != nil {
		return err
	}
	if _, err := clientip.Parse(f.trustedProxies); err != nil {
		return usagef("--trusted-proxies: %v", err)
	}
	if _, err := api.ParseCORS(f.corsOrigins); err != nil {
		return usagef("--cors-origins: %v", err)
	}
	// Folder hooks bawaan boleh belum ada (hooks tidak aktif); yang diisi eksplisit wajib ada.
	if flagSet(fs, "hooks-dir") || a.env("KANCIL_HOOKS_DIR") != "" {
		dir := f.hooksDir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.WorkDir, dir)
		}
		if err := validateDir("--hooks-dir", dir); err != nil {
			return err
		}
	}
	return nil
}

// proxyWarning peringatan startup: di production dengan URL publik https, server hampir pasti ada di
// belakang proxy/load balancer yang mengakhiri TLS. Tanpa KANCIL_TRUSTED_PROXIES semua klien tampak satu
// alamat (rate limit login/upload dan batas realtime anonim menyatukan semua orang) dan skema URL yang
// dibangun salah. "" = tidak ada peringatan.
func proxyWarning(env, publicURL string, hasTrusted bool) string {
	if env != config.EnvProduction || hasTrusted {
		return ""
	}
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	return "KANCIL_PUBLIC_URL berskema https tetapi KANCIL_TRUSTED_PROXIES kosong: bila server ada di belakang proxy/load balancer, " +
		"semua klien tampak satu alamat (rate limit login, upload, dan realtime anonim menyatukan semua klien). " +
		"Isi KANCIL_TRUSTED_PROXIES dengan CIDR proxy, mis. 10.0.0.0/8"
}

func (a *App) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(a.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// loadConfig membaca konfigurasi (flag → env → kancil.json → bawaan).
func (a *App) loadConfig(f config.Flags) (config.Config, error) {
	return config.Load(f, a.Getenv, a.WorkDir)
}

// openDB membuka pool dan menjalankan migrasi sistem (tabel _*, idempoten).
func openDB(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrasi sistem gagal: %w", err)
	}
	return pool, nil
}

// EnvSetupToken nama variabel lingkungan token setup superuser pertama; MinSetupTokenLen panjang
// minimumnya (token pendek mudah ditebak).
const (
	EnvSetupToken    = "KANCIL_SETUP_TOKEN"
	MinSetupTokenLen = 16
)

// EnvMetricsToken mengaktifkan GET /api/metrics (Prometheus) dan menjadi bearer token-nya; panjang
// minimumnya sama dengan token setup.
const EnvMetricsToken = "KANCIL_METRICS_TOKEN"

// setupToken membaca KANCIL_SETUP_TOKEN ("" = tidak diatur) dan menolak token yang terlalu pendek.
func (a *App) setupToken() (string, error) { return a.secretToken(EnvSetupToken) }

// metricsToken membaca KANCIL_METRICS_TOKEN ("" = metrik mati) dan menolak token yang terlalu pendek.
func (a *App) metricsToken() (string, error) { return a.secretToken(EnvMetricsToken) }

func (a *App) secretToken(name string) (string, error) {
	tok := a.env(name)
	if tok != "" && len(tok) < MinSetupTokenLen {
		return "", fmt.Errorf("%s terlalu pendek: minimal %d karakter (contoh: openssl rand -hex 24)", name, MinSetupTokenLen)
	}
	return tok, nil
}

// runServer merangkai semua komponen dan melayani HTTP sampai ctx dibatalkan.
func (a *App) runServer(ctx context.Context, f serverFlags, dsn string) error {
	return a.runServerWith(ctx, f, dsn, "")
}

// runServerWith seperti runServer; localPG keterangan Postgres lokal kancil dev untuk pesan
// startup ("" = DATABASE_URL).
func (a *App) runServerWith(ctx context.Context, f serverFlags, dsn, localPG string) error {
	log := a.logger()
	cfg, err := a.loadConfig(f.cfg)
	if err != nil {
		return err
	}
	setupToken, err := a.setupToken()
	if err != nil {
		return err
	}
	metricsToken, err := a.metricsToken()
	if err != nil {
		return err
	}
	pool, err := openDB(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	svc := &collections.Service{Pool: pool, Env: cfg.Env, Migrations: cfg.Generator(), Logger: log}
	rec := &records.Service{Pool: pool}
	srv := &api.Server{Pool: pool, Collections: svc, Records: rec, Logger: log, Config: &cfg, PublicURL: f.publicURL, Version: Version, StartedAt: time.Now()}
	// Sudah divalidasi oleh validateServerFlags; error di sini tidak mungkin terjadi.
	srv.TrustedProxies, _ = clientip.Parse(f.trustedProxies)
	srv.CORS, _ = api.ParseCORS(f.corsOrigins)
	if msg := proxyWarning(cfg.Env, f.publicURL, srv.TrustedProxies.Enabled()); msg != "" {
		log.Warn(msg)
	}
	// Token setup opsional: bila diisi, halaman/endpoint setup superuser pertama wajib membawanya.
	srv.SetupToken = setupToken
	// Metrik Prometheus opt-in: hanya aktif bila KANCIL_METRICS_TOKEN diisi.
	srv.MetricsToken = metricsToken
	// Setelan SMTP non-rahasia ada di _settings (admin UI); kredensial hanya dari environment.
	srv.SMTPCredentials = mailer.Credentials{Username: a.env(mailer.EnvUsername), Password: a.env(mailer.EnvPassword)}

	storageDir := f.storageDir
	if !filepath.IsAbs(storageDir) {
		storageDir = filepath.Join(a.WorkDir, storageDir)
	}
	local, err := storage.NewLocal(storageDir)
	if err != nil {
		return err
	}
	// Driver lokal dan Postgres selalu tersedia. Driver bawaan, batas ukuran, dan konfigurasi S3 non-rahasia
	// dibaca dari _settings (diubah lewat /api/admin/settings/storage tanpa restart); kredensial S3 hanya
	// dari environment (KANCIL_S3_ACCESS_KEY, KANCIL_S3_SECRET_KEY).
	runtime := &files.Runtime{
		Pool: pool, Local: local,
		S3AccessKey: a.env(storage.EnvS3AccessKey), S3SecretKey: a.env(storage.EnvS3SecretKey),
	}
	srv.Files = &files.Service{Pool: pool, Runtime: runtime}
	// Kunci URL berkas bertanda tangan hanya dari environment (PRD NFR): bila kosong, diturunkan dari
	// secret JWT bersama sehingga semua instance tetap memakai kunci yang sama.
	if key := a.env("KANCIL_FILE_SECRET"); key != "" {
		signer, err := files.NewSigner([]byte(key))
		if err != nil {
			return fmt.Errorf("KANCIL_FILE_SECRET: %w", err)
		}
		srv.Files.Signer = signer
	}
	rec.Files = srv.Files

	// Hook milik plugin (kode Go di dalam binary) berjalan sebelum JS hooks. Registri kosong dan
	// plugin baru nonaktif, jadi tanpa plugin aktif tidak ada hook yang berjalan.
	pluginHooks := plugins.NewRegistry()
	pluginHooks.Logger = log
	rec.Hooks = pluginHooks
	srv.Plugins = pluginHooks

	hooksDir := f.hooksDir
	if !filepath.IsAbs(hooksDir) {
		hooksDir = filepath.Join(a.WorkDir, hooksDir)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Pembersihan berkas berkala (isi pending_delete, upload yatim, purge). Aman di banyak instance: kunci advisory.
	go (&files.Cleaner{Service: srv.Files, Logger: log}).Run(runCtx)
	// Housekeeping tabel sistem (sesi, token, oauth state, dst.). Saat shutdown ditunggu sampai putaran yang
	// berjalan berhenti, sebelum pool ditutup.
	hkDone := make(chan struct{})
	srv.Housekeeping = &housekeeping.Stats{} // dibaca /api/metrics bila diaktifkan
	go func() {
		defer close(hkDone)
		(&housekeeping.Housekeeper{Pool: pool, Interval: f.housekeepingInterval, OutboxTTL: f.realtimeOutboxTTL, Logger: log, Stats: srv.Housekeeping}).Run(runCtx)
	}()
	defer func() { cancel(); <-hkDone }()
	// Log request penting ke _logs lewat antrean asinkron; sisa antrean ditulis sebelum pool ditutup.
	reqLog := &api.RequestLogger{Pool: pool, Logger: log}
	srv.RequestLog = reqLog
	rlDone := make(chan struct{})
	go func() { defer close(rlDone); reqLog.Run(runCtx) }()
	defer func() { cancel(); <-rlDone }()
	// Job terjadwal milik plugin berjalan walau folder kb_hooks tidak ada; tanpa plugin aktif yang
	// punya job, tiap menit hanya memeriksa registri.
	startPlugins(runCtx, pluginHooks, pool, builtinPlugins(), log)
	go (&plugins.Scheduler{Registry: pluginHooks, Pool: pool, Logger: log}).Run(runCtx)
	var store *hooks.Store
	hooksActive := false
	if st, err := os.Stat(hooksDir); err == nil && st.IsDir() {
		hooksActive = true
		if store, err = hooks.NewStore(hooks.Options{Dir: hooksDir}); err != nil {
			return fmt.Errorf("gagal memuat hooks: %w", err)
		}
		store.Executions().SetSink(hooks.LogsSink(pool, log))
		srv.Hooks = store
		rec.Hooks = plugins.Chain(pluginHooks, &hooks.Runtime{Store: store, Logger: log})
		if cfg.Env == config.EnvDev {
			go store.Watch(runCtx, hooks.WatchOptions{})
		}
		go (&hooks.Scheduler{Store: store, Pool: pool, Logger: log}).Run(runCtx)
	}

	broker := srv.NewRealtimeBroker()
	broker.AnonMax, broker.AnonMaxPerIP = f.rtAnonMax, f.rtAnonPerIP
	broker.MaxTopics = f.rtMaxTopics
	srv.Realtime = broker
	go func() {
		if err := broker.Run(runCtx); err != nil && runCtx.Err() == nil {
			log.Error("realtime berhenti", "err", err)
		}
	}()
	srv.RunStartupCheck(ctx)

	ln, err := net.Listen("tcp", f.http)
	if err != nil {
		return fmt.Errorf("tidak bisa membuka %s: %w", f.http, err)
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	base := baseURL(f.publicURL, ln.Addr())
	info := startupInfo{Version: Version, Env: cfg.Env, BaseURL: base, Postgres: localPG, CORS: srv.CORS.String(), TrustedProxies: f.trustedProxies, SetupToken: srv.SetupToken != "", Metrics: srv.MetricsToken != "",
		MigrationsDir: relPath(a.WorkDir, cfg.MigrationsDir), Watching: cfg.Env == config.EnvDev}
	if hooksActive {
		info.HooksDir = hooksDir
	}
	migs, migsErr := cfg.Migrations()
	// Keadaan startup (migrasi tertunda, superuser, hooks) dihitung SEBELUM server menerima request: klien
	// (atau tes) yang mulai membatalkan ctx begitu /api/health menjawab tidak boleh membuat query ini gagal
	// dan banner kehilangan informasinya. Koneksi yang masuk lebih dulu menunggu di backlog listener.
	startupState(ctx, pool, migs, migsErr, &info)
	go func() { errc <- hs.Serve(ln) }()
	log.Info("KancilBase berjalan", "versi", Version, "alamat", base, "admin", base+"/_/", "env", cfg.Env, "migrasi", cfg.MigrationsDir)
	if info.HooksDir != "" {
		info.HooksDir = relPath(a.WorkDir, hooksDir)
	}
	printStartup(a.Stdout, info)
	if info.setupUnprotected() {
		log.Warn("instance production tanpa superuser dan tanpa KANCIL_SETUP_TOKEN: siapa pun yang membuka admin UI lebih dulu bisa membuat superuser. Buat lewat CLI: kancil superuser create --email <email>, atau setel KANCIL_SETUP_TOKEN")
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("berhenti…")
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	if err := hs.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// Email yang sudah diterima (reset/verifikasi) diberi kesempatan terkirim sebelum pool ditutup.
	mailDone := make(chan struct{})
	go func() { srv.WaitMail(); close(mailDone) }()
	select {
	case <-mailDone:
	case <-shutdown.Done():
	}
	return nil
}

func displayAddr(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

const devUsage = `Pemakaian: kancil dev [flag]

Server untuk development (KANCIL_ENV=dev): perubahan skema dari admin UI ditulis sebagai file
migrasi dan JS hooks dimuat ulang otomatis saat file berubah.

Bila DATABASE_URL kosong, Postgres 16 lokal dijalankan otomatis: binary-nya diunduh sekali ke
~/.kancilbase/postgres/ (butuh internet pada pemakaian pertama), data proyek disimpan di
--data-dir dan dipakai ulang di run berikutnya. Folder data ditambahkan ke .gitignore bila file
itu ada. Postgres berhenti bersama kancil dev. Platform yang didukung: linux, macOS (amd64 dan
arm64), dan windows/amd64. Tidak bisa (platform lain, tanpa internet, atau root)? Pakai
"docker compose up" atau isi DATABASE_URL.

Contoh:
  kancil dev
  kancil dev --data-dir ./kb_data --http :8091
  DATABASE_URL=postgres://localhost/app kancil dev`

func (a *App) dev(ctx context.Context, args []string) error {
	var f serverFlags
	fs := a.flags("dev", devUsage)
	a.registerServerFlags(fs, &f)
	dataDir := fs.String("data-dir", "kb_data", "folder data Postgres lokal proyek ini")
	pgPort := fs.Uint("pg-port", 0, "port Postgres lokal (bawaan: 54329, atau port bebas bila terpakai)")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if f.cfg.Env == "" {
		f.cfg.Env = config.EnvDev
	}
	if err := a.validateServerFlags(fs, f); err != nil {
		return err
	}
	if strings.TrimSpace(*dataDir) == "" {
		return usagef("--data-dir tidak boleh kosong")
	}
	dsn := a.env("DATABASE_URL")
	if dsn != "" {
		if err := validateDatabaseURL(dsn); err != nil {
			return err
		}
	}
	if dsn != "" {
		a.devMigrate(ctx, f, dsn)
		return a.runServer(ctx, f, dsn)
	}
	if *pgPort > 65535 {
		return usagef("--pg-port %d: port harus 1–65535", *pgPort)
	}
	dir := *dataDir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(a.WorkDir, dir)
	}
	start := a.DevPostgres
	if start == nil {
		start = func(o devpg.Options) (DevDB, error) { return devpg.Start(o) }
	}
	db, err := start(devpg.Options{DataDir: dir, Port: uint32(*pgPort), Out: a.Stderr})
	if err != nil {
		return devPostgresError(err)
	}
	defer func() {
		if err := db.Stop(); err != nil {
			fmt.Fprintf(a.Stderr, "kancil dev: gagal menghentikan Postgres lokal: %v\n", err)
		}
	}()
	if rel, err := filepath.Rel(a.WorkDir, dir); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
		if added, err := devpg.EnsureGitignore(a.WorkDir, filepath.ToSlash(rel)); err != nil {
			fmt.Fprintf(a.Stderr, "kancil dev: gagal memperbarui .gitignore: %v\n", err)
		} else if added {
			fmt.Fprintf(a.Stderr, "/%s/ ditambahkan ke .gitignore\n", filepath.ToSlash(rel))
		}
	}
	fmt.Fprintf(a.Stderr, "Postgres lokal siap (data: %s)\n", dir)
	a.devMigrate(ctx, f, db.ConnString())
	return a.runServerWith(ctx, f, db.ConnString(), "lokal, data di "+relPath(a.WorkDir, dir))
}

// devPostgresError menambahkan jalan keluar yang jelas pada kegagalan Postgres lokal.
func devPostgresError(err error) error {
	const alt = "isi DATABASE_URL dengan Postgres 14+ yang sudah ada, atau jalankan \"docker compose up\""
	switch {
	case errors.Is(err, devpg.ErrUnsupported):
		return fmt.Errorf("%v; %s (lihat site/id/production/docker.md)", err, alt)
	case errors.Is(err, devpg.ErrRoot):
		return fmt.Errorf("%v: jalankan kancil dev sebagai user biasa, atau %s", err, alt)
	case errors.Is(err, devpg.ErrDataDir), errors.Is(err, devpg.ErrInUse):
		return err
	}
	return fmt.Errorf("%w\nTanpa internet atau unduhan gagal? %s", err, alt)
}

// devMigrate menjalankan file migrasi proyek yang tertunda saat kancil dev start (mis. setelah
// git pull). File destruktif atau yang metadatanya bentrok tidak dijalankan: cukup diberi tahu,
// server tetap menyala dan "kancil migrate up" bisa dijalankan manual.
func (a *App) devMigrate(ctx context.Context, f serverFlags, dsn string) {
	warn := func(format string, args ...any) {
		fmt.Fprintf(a.Stderr, "kancil dev: "+format+"\n", args...)
	}
	cfg, err := a.loadConfig(f.cfg)
	if err != nil {
		return // runServer melaporkan error konfigurasi
	}
	migs, err := cfg.Migrations()
	if err != nil || len(migs) == 0 {
		return
	}
	pool, err := openDB(ctx, dsn)
	if err != nil {
		return
	}
	defer pool.Close()
	ran, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{Env: cfg.Env})
	for _, name := range ran {
		fmt.Fprintf(a.Stderr, "✓ migrasi %s\n", name)
	}
	var need *migrate.ConfirmationRequired
	switch {
	case errors.As(err, &need):
		for _, fp := range need.Files {
			warn("%s tidak dijalankan otomatis (%s); periksa lalu jalankan: kancil migrate up --confirm %s", fp.File, describe(fp), fp.File)
		}
	case err != nil:
		warn("migrasi tertunda gagal dijalankan: %v", err)
	}
}
