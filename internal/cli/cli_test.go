package cli_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/cli"
	"github.com/Ramdhannp/kancilbase/internal/devpg"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

type result struct {
	code           int
	stdout, stderr string
}

func run(t *testing.T, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	return runCtx(t, context.Background(), env, stdin, args...)
}

// lockedBuffer bytes.Buffer yang aman dibaca saat App masih menulis (tes yang menunggu banner startup).
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newApp(t *testing.T, env map[string]string, stdin string) (*cli.App, *lockedBuffer, *lockedBuffer) {
	t.Helper()
	var out, errb lockedBuffer
	wd := env["_WD"]
	if wd == "" {
		wd = t.TempDir()
	}
	app := &cli.App{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(stdin), WorkDir: wd,
		Getenv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	return app, &out, &errb
}

func runCtx(t *testing.T, ctx context.Context, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	app, out, errb := newApp(t, env, stdin)
	code := app.Run(ctx, args)
	return result{code, out.String(), errb.String()}
}

func TestHelpAndUsage(t *testing.T) {
	r := run(t, nil, "")
	if r.code != 0 || !strings.Contains(r.stdout, "serve") || !strings.Contains(r.stdout, "superuser") || !strings.Contains(r.stdout, "DATABASE_URL") {
		t.Fatalf("bantuan: %+v", r)
	}
	for _, cmd := range []string{"serve", "dev", "version", "migrate", "superuser"} {
		if r := run(t, nil, "", cmd, "--help"); r.code != 0 || !strings.Contains(r.stdout, "Pemakaian: kancil "+cmd) {
			t.Fatalf("%s --help: %+v", cmd, r)
		}
	}
	if r := run(t, nil, "", "migrate", "up", "--help"); r.code != 0 || !strings.Contains(r.stdout, "--yes") && !strings.Contains(r.stdout, "-yes") {
		t.Fatalf("migrate up --help: %+v", r)
	}
	if r := run(t, nil, "", "help", "serve"); r.code != 0 || !strings.Contains(r.stdout, "DATABASE_URL") {
		t.Fatalf("help serve: %+v", r)
	}
	if r := run(t, nil, "", "terbang"); r.code != 2 || !strings.Contains(r.stderr, "tidak dikenal") {
		t.Fatalf("perintah asing: %+v", r)
	}
	if r := run(t, nil, "", "serve"); r.code != 2 || !strings.Contains(r.stderr, "DATABASE_URL") {
		t.Fatalf("serve tanpa DATABASE_URL: %+v", r)
	}
	if r := run(t, nil, "", "serve", "--tidak-ada"); r.code != 2 {
		t.Fatalf("flag asing: %+v", r)
	}
	if r := run(t, nil, "", "migrate"); r.code != 2 {
		t.Fatalf("migrate tanpa sub: %+v", r)
	}
	if r := run(t, nil, "", "superuser", "create", "--email", "bukan-email"); r.code != 2 {
		t.Fatalf("email salah: %+v", r)
	}
	if r := run(t, nil, "", "version"); r.code != 0 || !strings.HasPrefix(r.stdout, "kancil ") {
		t.Fatalf("version: %+v", r)
	}
	if r := run(t, nil, "", "--version"); r.code != 0 || !strings.HasPrefix(r.stdout, "kancil ") {
		t.Fatalf("--version: %+v", r)
	}
}

func dbEnv(t *testing.T) map[string]string {
	t.Helper()
	_, dsn := testutil.NewDB(t)
	return map[string]string{"DATABASE_URL": dsn, "_WD": t.TempDir()}
}

func TestSuperuserCreate(t *testing.T) {
	env := dbEnv(t)
	if r := run(t, env, "pendek\n", "superuser", "create", "--email", "admin@contoh.id", "--password-stdin"); r.code != 1 || !strings.Contains(r.stderr, "Minimal 10") {
		t.Fatalf("password lemah: %+v", r)
	}
	r := run(t, env, "Kancil-12345\n", "superuser", "create", "--email", "Admin@Contoh.id", "--password-stdin")
	if r.code != 0 || !strings.Contains(r.stdout, "admin@contoh.id") {
		t.Fatalf("buat: %+v", r)
	}
	if r := run(t, env, "Kancil-12345\n", "superuser", "create", "--email", "admin@contoh.id", "--password-stdin"); r.code != 1 || !strings.Contains(r.stderr, "sudah dipakai") {
		t.Fatalf("duplikat: %+v", r)
	}
	// Tanpa --password-stdin dan stdin bukan terminal: ditolak dengan petunjuk.
	if r := run(t, env, "", "superuser", "create", "--email", "lain@contoh.id"); r.code != 1 || !strings.Contains(r.stderr, "--password-stdin") {
		t.Fatalf("bukan terminal: %+v", r)
	}
}

func TestMigrateCommands(t *testing.T) {
	env := dbEnv(t)
	dir := filepath.Join(env["_WD"], "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "20260101000000_notes.sql"), []byte("CREATE TABLE notes (id int PRIMARY KEY, body text);\nINSERT INTO notes VALUES (1, 'isi');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "status"); r.code != 0 || !strings.Contains(r.stdout, "TERTUNDA") || !strings.Contains(r.stdout, "1 tertunda") {
		t.Fatalf("status awal: %+v", r)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 0 || !strings.Contains(r.stdout, "20260101000000_notes.sql") {
		t.Fatalf("up: %+v", r)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 0 || !strings.Contains(r.stdout, "Tidak ada migrasi baru") {
		t.Fatalf("up ulang: %+v", r)
	}
	if r := run(t, env, "", "migrate", "status"); r.code != 0 || !strings.Contains(r.stdout, "0 tertunda") {
		t.Fatalf("status akhir: %+v", r)
	}
	// File dihapus dari folder (folder tidak ikut ter-deploy): status melaporkannya hilang.
	hold, err := os.ReadFile(filepath.Join(dir, "20260101000000_notes.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "20260101000000_notes.sql")); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "status"); r.code != 0 || !strings.Contains(r.stdout, "HILANG") || !strings.Contains(r.stdout, "1 hilang dari folder") {
		t.Fatalf("status file hilang: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(dir, "20260101000000_notes.sql"), hold, 0o644); err != nil {
		t.Fatal(err)
	}
	// File destruktif butuh konfirmasi.
	if err := os.WriteFile(filepath.Join(dir, "20260102000000_drop.sql"), []byte("ALTER TABLE notes DROP COLUMN body;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 1 || !strings.Contains(r.stderr, "20260102000000_drop.sql") {
		t.Fatalf("destruktif tanpa konfirmasi: %+v", r)
	}
	if r := run(t, env, "", "migrate", "up", "--confirm", "20260102000000_drop.sql"); r.code != 0 {
		t.Fatalf("destruktif dikonfirmasi: %+v", r)
	}
	if r := run(t, env, "", "migrate", "snapshot", "--dry-run"); r.code != 0 {
		t.Fatalf("snapshot: %+v", r)
	}
	if r := run(t, env, "", "migrate", "down"); r.code != 1 {
		t.Fatalf("down: %+v", r)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func TestServeLifecycle(t *testing.T) {
	env := dbEnv(t)
	addr := freeAddr(t)
	if err := os.MkdirAll(filepath.Join(env["_WD"], "kb_hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env["_WD"], "kb_hooks", "halo.js"), []byte(`routerAdd("GET", "/api/halo", (e) => ({ ok: true }));`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan result, 1)
	go func() { done <- runCtx(t, ctx, env, "", "serve", "--http", addr) }()

	var resp *http.Response
	var err error
	for i := 0; i < 100; i++ {
		if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		cancel()
		t.Fatalf("server tidak menyala: %v %+v", err, <-done)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health: %d", resp.StatusCode)
	}
	for path, want := range map[string]int{"/api/halo": 200, "/api/admin/setup": 200, "/api/admin/collections": 401} {
		resp, err := http.Get("http://" + addr + path)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s: %v %v", path, err, resp)
		}
		resp.Body.Close()
	}
	cancel()
	select {
	case r := <-done:
		if r.code != 0 || !strings.Contains(r.stderr, "KancilBase berjalan") || !strings.Contains(r.stdout, "Admin UI   http://"+addr+"/_/") || !strings.Contains(r.stdout, "Belum ada superuser") {
			t.Fatalf("serve selesai: %+v", r)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server tidak berhenti")
	}
}

func TestOptionValidation(t *testing.T) {
	db := map[string]string{"DATABASE_URL": "postgres://u:rahasia@localhost:5432/db"}
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"port di luar rentang", db, []string{"serve", "--http", ":99999"}, "port"},
		{"alamat tanpa port", db, []string{"serve", "--http", "localhost"}, "host:port"},
		{"public url relatif", db, []string{"serve", "--public-url", "api.contoh.id"}, "--public-url"},
		{"hooks dir tidak ada", db, []string{"serve", "--hooks-dir", "/tidak/ada/hooks"}, "--hooks-dir"},
		{"env salah", db, []string{"serve", "--env", "staging"}, "staging"},
		{"database url rusak", map[string]string{"DATABASE_URL": "postgres://u:rahasia@host:notaport/db"}, []string{"serve"}, "DATABASE_URL tidak valid"},
		{"interval housekeeping negatif", db, []string{"serve", "--housekeeping-interval", "-5m"}, "--housekeeping-interval"},
		{"interval housekeeping bukan durasi", db, []string{"serve", "--housekeeping-interval", "cepat"}, "housekeeping-interval"},
		{"env interval housekeeping salah", map[string]string{"DATABASE_URL": db["DATABASE_URL"], "KANCIL_HOUSEKEEPING_INTERVAL": "10"}, []string{"serve"}, "KANCIL_HOUSEKEEPING_INTERVAL"},
		{"proxy tepercaya bukan CIDR", db, []string{"serve", "--trusted-proxies", "10.0.0.0/99"}, "--trusted-proxies"},
		{"env proxy tepercaya salah", map[string]string{"DATABASE_URL": db["DATABASE_URL"], "KANCIL_TRUSTED_PROXIES": "load-balancer"}, []string{"serve"}, "load-balancer"},
		{"cors origin tanpa skema", db, []string{"serve", "--cors-origins", "app.contoh.id"}, "--cors-origins"},
		{"cors origin dengan path", db, []string{"serve", "--cors-origins", "https://app.contoh.id/path"}, "tanpa path"},
		{"cors bintang dicampur", db, []string{"serve", "--cors-origins", "*,https://app.contoh.id"}, "tidak boleh dicampur"},
		{"env cors salah", map[string]string{"DATABASE_URL": db["DATABASE_URL"], "KANCIL_CORS_ORIGINS": "ftp://x.id"}, []string{"serve"}, "ftp://x.id"},
		{"ttl outbox negatif", db, []string{"serve", "--realtime-outbox-ttl", "-1m"}, "--realtime-outbox-ttl"},
		{"data dir kosong", nil, []string{"dev", "--data-dir", " "}, "--data-dir"},
		{"subperintah mirip", nil, []string{"migrate", "stat"}, `maksudnya "status"`},
		{"superuser salah ketik", nil, []string{"superuser", "craete"}, `maksudnya "create"`},
	}
	for _, c := range cases {
		r := run(t, c.env, "", c.args...)
		if r.code != 2 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: code=%d stderr=%q, mau %q", c.name, r.code, r.stderr, c.want)
		}
		if strings.Contains(r.stderr, "rahasia") {
			t.Errorf("%s: password bocor di pesan: %q", c.name, r.stderr)
		}
	}
	if r := run(t, nil, "", "migrat"); r.code != 2 || !strings.Contains(r.stderr, "kancil migrate?") {
		t.Errorf("saran perintah: %q", r.stderr)
	}
	r := run(t, nil, "", "serve", "--help")
	for _, want := range []string{"--http <string>", "--public-url", "-h, --help", "Contoh:"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("help serve tanpa %q:\n%s", want, r.stdout)
		}
	}
}

func TestConfirmUnknownMigration(t *testing.T) {
	env := dbEnv(t)
	env["KANCIL_MIGRATIONS_DIR"] = t.TempDir()
	if r := run(t, env, "", "migrate", "up", "--confirm", "salah.sql"); r.code != 2 || !strings.Contains(r.stderr, "salah.sql") {
		t.Fatalf("confirm tak dikenal: code=%d %q", r.code, r.stderr)
	}
}

func TestMigrateDown(t *testing.T) {
	env := dbEnv(t)
	dir := filepath.Join(env["_WD"], "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "down"); r.code != 0 || !strings.Contains(r.stdout, "Belum ada migrasi") {
		t.Fatalf("down kosong: %+v", r)
	}
	sql := "CREATE TABLE tags (id int);\n\n-- kancil:down\n-- DROP TABLE tags;\n"
	if err := os.WriteFile(filepath.Join(dir, "20260101000000_tags.sql"), []byte(sql), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 0 {
		t.Fatalf("up: %+v", r)
	}
	if r := run(t, env, "", "migrate", "down"); r.code != 0 || !strings.Contains(r.stdout, "Dry-run") || !strings.Contains(r.stdout, "DROP TABLE tags") {
		t.Fatalf("dry-run: %+v", r)
	}
	if r := run(t, env, "", "migrate", "status"); !strings.Contains(r.stdout, "0 tertunda") {
		t.Fatalf("dry-run mengubah status: %+v", r)
	}
	if r := run(t, env, "", "migrate", "down", "--yes"); r.code != 0 || !strings.Contains(r.stdout, "dimundurkan") {
		t.Fatalf("down --yes: %+v", r)
	}
	if r := run(t, env, "", "migrate", "status"); !strings.Contains(r.stdout, "1 tertunda") {
		t.Fatalf("status setelah down: %+v", r)
	}
}

type fakeDevDB struct {
	dsn     string
	stopped *bool
}

func (f fakeDevDB) ConnString() string { return f.dsn }
func (f fakeDevDB) Stop() error        { *f.stopped = true; return nil }

func TestDevStartsLocalPostgres(t *testing.T) {
	env := dbEnv(t)
	dsn := env["DATABASE_URL"]
	delete(env, "DATABASE_URL")
	wd := env["_WD"]
	if err := os.WriteFile(filepath.Join(wd, ".gitignore"), []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// File migrasi tertunda (mis. setelah git pull) dijalankan otomatis oleh kancil dev.
	if err := os.MkdirAll(filepath.Join(wd, "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "migrations", "20260101000000_devnotes.sql"), []byte("CREATE TABLE devnotes (id int);\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var got devpg.Options
	stopped := false
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr strings.Builder
	app := &cli.App{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), WorkDir: wd,
		Getenv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		DevPostgres: func(o devpg.Options) (cli.DevDB, error) {
			got = o
			return fakeDevDB{dsn: dsn, stopped: &stopped}, nil
		}}
	done := make(chan int, 1)
	go func() { done <- app.Run(ctx, []string{"dev", "--http", addr, "--pg-port", "6000"}) }()
	var err error
	for i := 0; i < 100; i++ {
		var resp *http.Response
		if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	code := <-done
	if err != nil || code != 0 {
		t.Fatalf("dev: code=%d err=%v stderr=%s", code, err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "✓ migrasi 20260101000000_devnotes.sql") || !strings.Contains(stdout.String(), "semua sudah dijalankan") {
		t.Errorf("migrasi otomatis dev:\nstdout=%s\nstderr=%s", stdout.String(), stderr.String())
	}
	if got.DataDir != filepath.Join(wd, "kb_data") || got.Port != 6000 {
		t.Errorf("opsi: %+v", got)
	}
	if !stopped {
		t.Error("Postgres lokal harus dihentikan saat dev berhenti")
	}
	if b, _ := os.ReadFile(filepath.Join(wd, ".gitignore")); !strings.Contains(string(b), "/kb_data/") {
		t.Errorf(".gitignore: %q", b)
	}

	// Kegagalan memberi jalan keluar.
	app.DevPostgres = func(devpg.Options) (cli.DevDB, error) { return nil, devpg.ErrRoot }
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"dev"}); code != 1 || !strings.Contains(stderr.String(), "docker compose up") {
		t.Errorf("root: code=%d %s", code, stderr.String())
	}
}

// KANCIL_REALTIME_ANON_PER_IP dan --realtime-anon-per-ip membatasi koneksi realtime tanpa login.
func TestServeRealtimeAnonymousLimit(t *testing.T) {
	for _, mode := range []string{"env", "flag"} {
		t.Run(mode, func(t *testing.T) {
			env := dbEnv(t)
			args := []string{"serve", "--http", ""}
			addr := freeAddr(t)
			args[2] = addr
			if mode == "env" {
				env["KANCIL_REALTIME_ANON_PER_IP"] = "1"
			} else {
				args = append(args, "--realtime-anon-per-ip", "1")
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan result, 1)
			go func() { done <- runCtx(t, ctx, env, "", args...) }()
			t.Cleanup(func() { cancel(); <-done })

			var err error
			for i := 0; i < 100; i++ {
				var resp *http.Response
				if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
					resp.Body.Close()
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if err != nil {
				t.Fatalf("server tidak menyala: %v", err)
			}
			conn, err := pgx.Connect(context.Background(), env["DATABASE_URL"])
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(context.Background())
			if _, err := conn.Exec(context.Background(), `UPDATE _collections SET rules = jsonb_set(rules, '{view}', '"@public"') WHERE name = 'users'`); err != nil {
				t.Fatal(err)
			}

			open := func() (*http.Response, error) {
				return http.Get("http://" + addr + "/api/realtime?topics=users")
			}
			first, err := open()
			if err != nil || first.StatusCode != 200 {
				t.Fatalf("koneksi pertama: %v %v", err, first)
			}
			defer first.Body.Close()
			second, err := open()
			if err != nil {
				t.Fatal(err)
			}
			defer second.Body.Close()
			if second.StatusCode != 429 || second.Header.Get("Retry-After") != "30" {
				t.Fatalf("koneksi kedua: %d %v", second.StatusCode, second.Header)
			}
		})
	}
}

// Batas topik per koneksi bisa diatur lewat env dan flag pada server sungguhan.
func TestServeRealtimeMaxTopics(t *testing.T) {
	for _, mode := range []string{"env", "flag"} {
		t.Run(mode, func(t *testing.T) {
			env := dbEnv(t)
			addr := freeAddr(t)
			args := []string{"serve", "--http", addr}
			if mode == "env" {
				env["KANCIL_REALTIME_MAX_TOPICS"] = "1"
			} else {
				args = append(args, "--realtime-max-topics", "1")
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan result, 1)
			go func() { done <- runCtx(t, ctx, env, "", args...) }()
			t.Cleanup(func() { cancel(); <-done })

			var err error
			for i := 0; i < 100; i++ {
				var resp *http.Response
				if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
					resp.Body.Close()
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if err != nil {
				t.Fatalf("server tidak menyala: %v", err)
			}
			conn, err := pgx.Connect(context.Background(), env["DATABASE_URL"])
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(context.Background())
			if _, err := conn.Exec(context.Background(), `UPDATE _collections SET rules = jsonb_set(rules, '{view}', '"@public"') WHERE name = 'users'`); err != nil {
				t.Fatal(err)
			}

			two, err := http.Get("http://" + addr + "/api/realtime?topics=users,users/00000000-0000-0000-0000-000000000001")
			if err != nil {
				t.Fatal(err)
			}
			two.Body.Close()
			if two.StatusCode != 400 {
				t.Fatalf("dua topik: %d", two.StatusCode)
			}
			one, err := http.Get("http://" + addr + "/api/realtime?topics=users")
			if err != nil || one.StatusCode != 200 {
				t.Fatalf("satu topik: %v %v", err, one)
			}
			one.Body.Close()
		})
	}
}

// serveReadyTimeout batas menunggu serveOnce sampai server siap. Hanya terpakai bila ada yang salah: startup
// normal selesai dalam ratusan milidetik, tetapi di CI (-race, Postgres yang sedang sibuk membuat database
// tes lain) migrasi sistem pernah memakan lebih dari 5 detik.
const serveReadyTimeout = 60 * time.Second

// serveOnce menjalankan `kancil serve`, menunggu sampai siap, lalu menghentikannya dan mengembalikan hasilnya
// (stderr berisi log startup).
//
// Siap = banner startup tercetak (hanya setelah migrasi sistem selesai dan listener milik proses ini terbuka)
// DAN /api/health menjawab. Menunggu banner, bukan hanya polling HTTP, menjamin ctx tidak dibatalkan di tengah
// migrasi sistem ("kancil serve: migrasi sistem gagal: … context canceled") dan jawaban health bukan dari
// server lain yang kebetulan memakai port bekas freeAddr. Bila serve berhenti lebih dulu, kegagalan aslinya
// langsung dilaporkan, tanpa menunggu habis waktu.
func serveOnce(t *testing.T, env map[string]string, extra ...string) result {
	t.Helper()
	addr := freeAddr(t)
	app, out, errb := newApp(t, env, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	args := append([]string{"serve", "--http", addr}, extra...)
	go func() { done <- app.Run(ctx, args) }()
	finish := func() result {
		cancel()
		code := <-done
		return result{code, out.String(), errb.String()}
	}

	timeout := time.After(serveReadyTimeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !strings.Contains(out.String(), "/api/health") {
		select {
		case code := <-done:
			t.Fatalf("serve berhenti sebelum siap: %+v", result{code, out.String(), errb.String()})
		case <-timeout:
			t.Fatalf("serve belum siap dalam %s: %+v", serveReadyTimeout, finish())
		case <-tick.C:
		}
	}

	client := &http.Client{Timeout: 5 * time.Second}
	var err error
	for i := 0; i < 20; i++ {
		var resp *http.Response
		if resp, err = client.Get("http://" + addr + "/api/health"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	r := finish()
	if err != nil {
		t.Fatalf("server tidak menjawab /api/health: %v %+v", err, r)
	}
	return r
}

// Peringatan startup sampai ke log: file tertunda, file berubah setelah dijalankan, file hilang
// dari folder, dan rule yang berbeda dari file migrasi. Server tetap menyala (bukan error).
func TestServeStartupWarnsAboutMigrationDifferences(t *testing.T) {
	env := dbEnv(t)
	wd := env["_WD"]
	dir := filepath.Join(wd, "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, sql string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("20260101000000_a.sql", "CREATE TABLE a_tbl (id int);\n")
	write("20260102000000_b.sql", "CREATE TABLE b_tbl (id int);\n")
	if r := run(t, env, "", "migrate", "up"); r.code != 0 {
		t.Fatalf("up: %+v", r)
	}

	// Bersih: tidak ada peringatan migrasi.
	r0 := serveOnce(t, env)
	if r0.code != 0 {
		t.Fatalf("bersih: %+v", r0)
	}
	for _, bad := range []string{"belum dijalankan", "isinya berubah", "tidak ada di folder migrasi"} {
		if strings.Contains(r0.stderr, bad) {
			t.Errorf("tidak boleh ada peringatan %q saat bersih:\n%s", bad, r0.stderr)
		}
	}

	// a diubah (drift), b dihapus (hilang), c baru (tertunda).
	write("20260101000000_a.sql", "CREATE TABLE a_tbl (id int, extra text);\n")
	if err := os.Remove(filepath.Join(dir, "20260102000000_b.sql")); err != nil {
		t.Fatal(err)
	}
	write("20260103000000_c.sql", "CREATE TABLE c_tbl (id int);\n")
	r := serveOnce(t, env)
	if r.code != 0 {
		t.Fatalf("serve harus tetap menyala: %+v", r)
	}
	for _, want := range []string{"1 file migrasi belum dijalankan", "20260103000000_c.sql", "isinya berubah", "20260101000000_a.sql", "tidak ada di folder migrasi", "20260102000000_b.sql"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("log startup tanpa %q:\n%s", want, r.stderr)
		}
	}
	if !strings.Contains(r.stderr, "WARN") {
		t.Errorf("harus berupa peringatan:\n%s", r.stderr)
	}
}

// kancil.json warnRuleDrift:false mematikan pemeriksaan rule saat startup; default menyalakannya.
func TestServeStartupRuleDriftSetting(t *testing.T) {
	env := dbEnv(t)
	wd := env["_WD"]
	if err := os.MkdirAll(filepath.Join(wd, "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "", "migrate", "up"); r.code != 0 {
		t.Fatalf("up: %+v", r)
	}
	// Ubah rule langsung di database (tanpa file migrasi) lewat DB.
	pool, err := pgx.Connect(context.Background(), env["DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close(context.Background())
	if _, err := pool.Exec(context.Background(), `UPDATE _collections SET rules = jsonb_set(rules, '{view}', '"id = @request.auth.id"') WHERE name = 'users'`); err != nil {
		t.Fatal(err)
	}
	on := serveOnce(t, env)
	if !strings.Contains(on.stderr, "rule di database berbeda dari file migrasi") {
		t.Errorf("drift harus diperingatkan:\n%s", on.stderr)
	}
	if err := os.WriteFile(filepath.Join(wd, "kancil.json"), []byte(`{"warnRuleDrift": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	off := serveOnce(t, env)
	if off.code != 0 || strings.Contains(off.stderr, "rule di database berbeda") {
		t.Errorf("warnRuleDrift=false harus mematikan peringatan:\n%s", off.stderr)
	}
}

// Folder migrasi yang ternyata sebuah file ditolak sebelum server menyala, dengan pesan yang
// menyebut jalurnya (bukan peringatan senyap yang membuat migrasi diam-diam tidak diperiksa).
func TestServeRejectsMigrationsDirThatIsAFile(t *testing.T) {
	env := dbEnv(t)
	if err := os.WriteFile(filepath.Join(env["_WD"], "migrations"), []byte("bukan folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := run(t, env, "", "serve", "--http", freeAddr(t))
	if r.code != 2 || !strings.Contains(r.stderr, "adalah file, bukan folder") || !strings.Contains(r.stderr, "migrations") {
		t.Fatalf("folder berupa file: %+v", r)
	}
}
