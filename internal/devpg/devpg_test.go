package devpg

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestCheckDataDir(t *testing.T) {
	dir := t.TempDir()
	if fresh, err := CheckDataDir(filepath.Join(dir, "belum-ada")); err != nil || !fresh {
		t.Fatalf("belum ada: %v %v", fresh, err)
	}
	if fresh, err := CheckDataDir(dir); err != nil || !fresh {
		t.Fatalf("kosong: %v %v", fresh, err)
	}
	os.WriteFile(filepath.Join(dir, "catatan.txt"), []byte("penting"), 0o644)
	if _, err := CheckDataDir(dir); !errors.Is(err, ErrDataDir) {
		t.Fatalf("isi lain harus ditolak (bukan dihapus): %v", err)
	}
	os.WriteFile(filepath.Join(dir, "PG_VERSION"), []byte("15\n"), 0o644)
	if _, err := CheckDataDir(dir); !errors.Is(err, ErrDataDir) || !strings.Contains(err.Error(), "Postgres 15") {
		t.Fatalf("versi lain: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "PG_VERSION"), []byte(MajorVersion+"\n"), 0o644)
	if fresh, err := CheckDataDir(dir); err != nil || fresh {
		t.Fatalf("data cocok: %v %v", fresh, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "catatan.txt")); err != nil {
		t.Fatal("file pengguna tidak boleh tersentuh")
	}
}

func TestEnsureGitignore(t *testing.T) {
	dir := t.TempDir()
	if added, err := EnsureGitignore(dir, "kb_data"); err != nil || added {
		t.Fatalf("tanpa .gitignore tidak membuat file: %v %v", added, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err == nil {
		t.Fatal(".gitignore tidak boleh dibuat")
	}
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules"), 0o644)
	if added, err := EnsureGitignore(dir, "kb_data"); err != nil || !added {
		t.Fatalf("tambah: %v %v", added, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.HasPrefix(string(b), "node_modules\n") || !strings.Contains(string(b), "/kb_data/\n") {
		t.Fatalf("isi: %q", b)
	}
	if added, _ := EnsureGitignore(dir, "kb_data"); added {
		t.Fatal("tidak boleh ditambah dua kali")
	}
	for _, existing := range []string{"kb_data", "kb_data/", "/kb_data", "/kb_data/"} {
		os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(existing+"\n"), 0o644)
		if added, _ := EnsureGitignore(dir, "kb_data"); added {
			t.Errorf("%q sudah mencakup kb_data", existing)
		}
	}
}

func TestSupported(t *testing.T) {
	if !Supported("linux", "amd64") || !Supported("darwin", "arm64") || Supported("freebsd", "amd64") {
		t.Fatal("daftar platform")
	}
}

// TestStartReal mengunduh dan menjalankan Postgres sungguhan. Lambat dan butuh internet, jadi
// hanya berjalan dengan KANCIL_TEST_EMBEDDED_PG=1 (dan bukan sebagai root).
func TestStartReal(t *testing.T) {
	if os.Getenv("KANCIL_TEST_EMBEDDED_PG") != "1" {
		t.Skip("set KANCIL_TEST_EMBEDDED_PG=1 untuk menguji unduhan Postgres")
	}
	if isRoot() {
		t.Skip("Postgres menolak root")
	}
	cache := os.Getenv("KANCIL_TEST_PG_CACHE")
	if cache == "" {
		cache = t.TempDir()
	}
	dataDir := t.TempDir()
	ctx := context.Background()
	for run := 1; run <= 2; run++ {
		inst, err := Start(Options{DataDir: dataDir, CacheDir: cache})
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		conn, err := pgx.Connect(ctx, inst.URL)
		if err != nil {
			inst.Stop()
			t.Fatalf("run %d connect: %v", run, err)
		}
		if run == 1 {
			if _, err := Start(Options{DataDir: dataDir, CacheDir: cache}); !errors.Is(err, ErrInUse) {
				t.Errorf("start kedua di folder yang sama: %v", err)
			}
			_, err = conn.Exec(ctx, `CREATE TABLE tetap (v text); INSERT INTO tetap VALUES ('ada')`)
		} else {
			var v string
			err = conn.QueryRow(ctx, `SELECT v FROM tetap`).Scan(&v)
		}
		conn.Close(ctx)
		if stopErr := inst.Stop(); stopErr != nil {
			t.Fatalf("run %d stop: %v", run, stopErr)
		}
		if err != nil {
			t.Fatalf("run %d: data tidak bertahan: %v", run, err)
		}
	}
}

func TestPrepareDataDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "kb_data")
	if err := PrepareDataDir(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil || !strings.Contains(string(b), "*") {
		t.Fatalf("gitignore dalam: %q %v", b, err)
	}
	// .gitignore milik pengguna tidak ditimpa.
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("custom\n"), 0o644)
	if err := PrepareDataDir(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(b) != "custom\n" {
		t.Fatalf("ditimpa: %q", b)
	}
	file := filepath.Join(root, "berkas")
	os.WriteFile(file, nil, 0o644)
	if err := PrepareDataDir(file); !errors.Is(err, ErrDataDir) {
		t.Fatalf("file: %v", err)
	}
}

func TestRunningPID(t *testing.T) {
	dir := t.TempDir()
	if _, ok := runningPID(dir); ok {
		t.Fatal("tanpa postmaster.pid")
	}
	os.WriteFile(filepath.Join(dir, "postmaster.pid"), []byte(strconv.Itoa(os.Getpid())+"\n/data\n"), 0o600)
	if pid, ok := runningPID(dir); runtime.GOOS != "windows" && (!ok || pid != os.Getpid()) {
		t.Fatalf("proses hidup: %d %v", pid, ok)
	}
	os.WriteFile(filepath.Join(dir, "postmaster.pid"), []byte("999999999\n"), 0o600)
	if _, ok := runningPID(dir); ok {
		t.Fatal("PID basi dianggap hidup")
	}
}
