package cli_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/cli"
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

func runCtx(t *testing.T, ctx context.Context, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	wd := env["_WD"]
	if wd == "" {
		wd = t.TempDir()
	}
	app := &cli.App{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(stdin), WorkDir: wd,
		Getenv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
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
	os.WriteFile(filepath.Join(env["_WD"], "kb_hooks", "halo.js"), []byte(`routerAdd("GET", "/api/halo", (e) => ({ ok: true }));`), 0o644)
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
		if r.code != 0 || !strings.Contains(r.stderr, "KancilBase berjalan") {
			t.Fatalf("serve selesai: %+v", r)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server tidak berhenti")
	}
}
