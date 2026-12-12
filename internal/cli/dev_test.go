package cli_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/cli"
	"github.com/Ramdhannp/kancilbase/internal/devpg"
)

// Kegagalan menyiapkan Postgres lokal selalu berujung pesan yang menunjukkan jalan keluar, dan
// tidak pernah menyalakan server.
func TestDevPostgresFailuresPointToAWayOut(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		want      []string
		wantNoAlt bool
	}{
		{"platform tidak didukung", fmt.Errorf("%w (plan9/mips)", devpg.ErrUnsupported), []string{"plan9/mips", "DATABASE_URL", "docker compose up", "site/id/production/docker.md"}, false},
		{"dijalankan sebagai root", devpg.ErrRoot, []string{"user biasa", "docker compose up"}, false},
		{"folder data dipakai", fmt.Errorf("%w: Postgres untuk kb_data masih berjalan (PID 42)", devpg.ErrInUse), []string{"PID 42"}, true},
		{"folder data tidak bisa dipakai", fmt.Errorf("%w: berisi file lain", devpg.ErrDataDir), []string{"berisi file lain"}, true},
		{"unduhan gagal / tanpa internet", errors.New("gagal mengunduh binary: dial tcp: lookup repo1.maven.org: no such host"), []string{"no such host", "Tanpa internet", "DATABASE_URL", "docker compose up"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wd := t.TempDir()
			var stdout, stderr strings.Builder
			app := &cli.App{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), WorkDir: wd,
				Getenv:      func(string) (string, bool) { return "", false },
				DevPostgres: func(devpg.Options) (cli.DevDB, error) { return nil, c.err }}
			if code := app.Run(context.Background(), []string{"dev", "--http", freeAddr(t)}); code != 1 {
				t.Fatalf("code=%d stderr=%s", code, stderr.String())
			}
			for _, w := range c.want {
				if !strings.Contains(stderr.String(), w) {
					t.Errorf("stderr tidak memuat %q:\n%s", w, stderr.String())
				}
			}
			if c.wantNoAlt && strings.Contains(stderr.String(), "Tanpa internet") {
				t.Errorf("pesan unduhan tidak relevan untuk kegagalan ini:\n%s", stderr.String())
			}
			if strings.Contains(stdout.String(), "berjalan") {
				t.Errorf("server tidak boleh menyala:\n%s", stdout.String())
			}
			if _, err := os.Stat(filepath.Join(wd, ".gitignore")); err == nil {
				t.Error(".gitignore tidak boleh dibuat saat Postgres gagal")
			}
		})
	}
}

// Dengan DATABASE_URL, kancil dev memakai database itu dan tidak menyentuh Postgres lokal,
// folder data, maupun .gitignore.
func TestDevWithDatabaseURLSkipsLocalPostgres(t *testing.T) {
	env := dbEnv(t)
	wd := env["_WD"]
	called := false
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr strings.Builder
	app := &cli.App{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), WorkDir: wd,
		Getenv:      func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		DevPostgres: func(devpg.Options) (cli.DevDB, error) { called = true; return nil, errors.New("tidak boleh dipanggil") }}
	addr := freeAddr(t)
	done := make(chan int, 1)
	go func() { done <- app.Run(ctx, []string{"dev", "--http", addr}) }()
	waitHealthy(t, addr)
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	if called {
		t.Error("Postgres lokal dijalankan padahal DATABASE_URL diisi")
	}
	for _, p := range []string{"kb_data", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(wd, p)); err == nil {
			t.Errorf("%s tidak boleh dibuat", p)
		}
	}
	if !strings.Contains(stdout.String(), "mode dev") {
		t.Errorf("mode dev:\n%s", stdout.String())
	}
}

// .gitignore hanya diperbarui bila sudah ada dan folder data ada di dalam proyek; --data-dir
// di luar proyek dipakai apa adanya.
func TestDevGitignoreRules(t *testing.T) {
	run1 := func(t *testing.T, wd string, preGitignore *string, args ...string) (devpg.Options, string) {
		t.Helper()
		env := dbEnv(t)
		dsn := env["DATABASE_URL"]
		delete(env, "DATABASE_URL")
		if preGitignore != nil {
			if err := os.WriteFile(filepath.Join(wd, ".gitignore"), []byte(*preGitignore), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var got devpg.Options
		stopped := false
		ctx, cancel := context.WithCancel(context.Background())
		var stdout, stderr strings.Builder
		app := &cli.App{Stdout: &stdout, Stderr: &stderr, Stdin: strings.NewReader(""), WorkDir: wd,
			Getenv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
			DevPostgres: func(o devpg.Options) (cli.DevDB, error) {
				got = o
				return fakeDevDB{dsn: dsn, stopped: &stopped}, nil
			}}
		addr := freeAddr(t)
		done := make(chan int, 1)
		go func() { done <- app.Run(ctx, append([]string{"dev", "--http", addr}, args...)) }()
		waitHealthy(t, addr)
		cancel()
		if code := <-done; code != 0 || !stopped {
			t.Fatalf("code=%d stopped=%v stderr=%s", code, stopped, stderr.String())
		}
		return got, stderr.String()
	}

	t.Run("tanpa .gitignore tidak dibuat", func(t *testing.T) {
		wd := t.TempDir()
		run1(t, wd, nil)
		if _, err := os.Stat(filepath.Join(wd, ".gitignore")); err == nil {
			t.Error(".gitignore dibuat padahal belum ada")
		}
	})
	t.Run("data dir kustom di dalam proyek", func(t *testing.T) {
		wd := t.TempDir()
		pre := "node_modules/\n"
		got, errOut := run1(t, wd, &pre, "--data-dir", "var/db")
		if got.DataDir != filepath.Join(wd, "var", "db") {
			t.Errorf("data dir: %s", got.DataDir)
		}
		b, _ := os.ReadFile(filepath.Join(wd, ".gitignore"))
		if !strings.Contains(string(b), "/var/db/") || !strings.Contains(errOut, "ditambahkan ke .gitignore") {
			t.Errorf(".gitignore=%q\n%s", b, errOut)
		}
	})
	t.Run("sudah ada tidak digandakan", func(t *testing.T) {
		wd := t.TempDir()
		pre := "/kb_data/\n"
		_, errOut := run1(t, wd, &pre)
		b, _ := os.ReadFile(filepath.Join(wd, ".gitignore"))
		if strings.Count(string(b), "kb_data") != 1 || strings.Contains(errOut, "ditambahkan ke .gitignore") {
			t.Errorf(".gitignore=%q\n%s", b, errOut)
		}
	})
	t.Run("data dir di luar proyek", func(t *testing.T) {
		wd, outside := t.TempDir(), filepath.Join(t.TempDir(), "pg")
		pre := "node_modules/\n"
		got, _ := run1(t, wd, &pre, "--data-dir", outside)
		b, _ := os.ReadFile(filepath.Join(wd, ".gitignore"))
		if got.DataDir != outside || string(b) != pre {
			t.Errorf("dataDir=%s .gitignore=%q", got.DataDir, b)
		}
	})
}

func waitHealthy(t *testing.T, addr string) {
	t.Helper()
	var err error
	for i := 0; i < 100; i++ {
		var resp *http.Response
		if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server tidak sehat: %v", err)
}

// --help menyebut platform yang didukung dan jalan keluarnya.
func TestDevHelpMentionsPlatformsAndFallback(t *testing.T) {
	r := run(t, nil, "", "dev", "--help")
	for _, w := range []string{"Platform yang didukung", "windows/amd64", "docker compose up", "DATABASE_URL"} {
		if r.code != 0 || !strings.Contains(r.stdout, w) {
			t.Errorf("--help tidak memuat %q: %+v", w, r)
		}
	}
}
