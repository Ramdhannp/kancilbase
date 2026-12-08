// Package devpg menyiapkan Postgres lokal untuk "kancil dev": binary Postgres diunduh sekali ke
// cache global (~/.kancilbase/postgres/), data disimpan per proyek (bawaan ./kb_data/).
// Tidak ada Postgres yang di-embed di binary kancil.
package devpg

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

// Versi Postgres yang dipakai kancil dev.
const (
	Version      = embeddedpostgres.V16
	MajorVersion = "16"
	// DefaultPort dipilih jauh dari 5432 supaya tidak bentrok dengan Postgres yang sudah ada;
	// bila terpakai, port bebas lain dipakai.
	DefaultPort = 54329
	// Kredensial hanya untuk Postgres lokal yang mendengar di localhost.
	user     = "kancil"
	password = "kancil"
	database = "postgres"
)

// Platform yang punya binary Postgres siap unduh.
var supported = map[string]bool{
	"linux/amd64": true, "linux/arm64": true,
	"darwin/amd64": true, "darwin/arm64": true,
	"windows/amd64": true,
}

var (
	// ErrUnsupported: tidak ada binary Postgres untuk OS/arsitektur ini.
	ErrUnsupported = errors.New("kancil dev belum mendukung platform ini")
	// ErrRoot: Postgres menolak berjalan sebagai root.
	ErrRoot = errors.New("Postgres tidak bisa dijalankan sebagai root")
	// ErrDataDir: folder data berisi sesuatu yang tidak boleh disentuh.
	ErrDataDir = errors.New("folder data Postgres tidak bisa dipakai")
	// ErrInUse: Postgres lain sedang memakai folder data yang sama.
	ErrInUse = errors.New("folder data sedang dipakai")
)

// Supported true bila goos/goarch punya binary Postgres.
func Supported(goos, goarch string) bool { return supported[goos+"/"+goarch] }

// Platforms mengembalikan platform yang didukung, terurut ("linux/amd64", …).
func Platforms() []string {
	out := make([]string, 0, len(supported))
	for p := range supported {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// currentPlatform dipisah supaya bisa diganti di tes.
var currentPlatform = func() (string, string) { return runtime.GOOS, runtime.GOARCH }

// CheckPlatform mengembalikan ErrUnsupported (dibungkus, memuat platform ini dan daftar yang
// didukung) bila goos/goarch tidak punya binary Postgres. Dicek paling awal di Start, sebelum
// ada folder atau file yang dibuat.
func CheckPlatform(goos, goarch string) error {
	if Supported(goos, goarch) {
		return nil
	}
	return fmt.Errorf("%w (%s/%s; didukung: %s)", ErrUnsupported, goos, goarch, strings.Join(Platforms(), ", "))
}

// Options mengatur Start.
type Options struct {
	// DataDir folder data proyek (mis. ./kb_data); Postgres memakai DataDir/postgres.
	DataDir string
	// CacheDir cache binary; kosong = ~/.kancilbase/postgres.
	CacheDir string
	// Port 0 = DefaultPort, atau port bebas lain bila terpakai.
	Port uint32
	// Out menerima pesan kemajuan untuk pengguna (unduhan, inisialisasi).
	Out io.Writer
}

// Instance Postgres lokal yang sedang berjalan.
type Instance struct {
	URL     string
	Port    uint32
	DataDir string
	LogFile string
	db      *embeddedpostgres.EmbeddedPostgres
	log     *os.File
}

// DefaultCacheDir ~/.kancilbase/postgres.
func DefaultCacheDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("folder home tidak diketahui: %w", err)
	}
	return filepath.Join(home, ".kancilbase", "postgres"), nil
}

// Start menyiapkan (unduh + initdb bila perlu) dan menjalankan Postgres lokal. Data yang sudah
// ada dipakai ulang; folder yang bukan data Postgres versi ini tidak pernah dihapus.
func Start(opts Options) (*Instance, error) {
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	if err := CheckPlatform(currentPlatform()); err != nil {
		return nil, err
	}
	if isRoot() {
		return nil, ErrRoot
	}
	dataDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, err
	}
	pgData := filepath.Join(dataDir, "postgres")
	if err := PrepareDataDir(dataDir); err != nil {
		return nil, err
	}
	fresh, err := CheckDataDir(pgData)
	if err != nil {
		return nil, err
	}
	if pid, ok := runningPID(pgData); ok {
		return nil, fmt.Errorf("%w: Postgres untuk %s masih berjalan (PID %d) — mungkin kancil dev lain di proyek ini; hentikan dulu", ErrInUse, dataDir, pid)
	}
	cache := opts.CacheDir
	if cache == "" {
		if cache, err = DefaultCacheDir(); err != nil {
			return nil, err
		}
	}
	binaries := filepath.Join(cache, fmt.Sprintf("%s-%s-%s", Version, runtime.GOOS, runtime.GOARCH))
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return nil, err
	}
	port, err := pickPort(opts.Port)
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(dataDir, "postgres.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}

	if !cached(cache) {
		fmt.Fprintf(out, "Mengunduh Postgres %s ke %s (sekali saja, butuh internet)…\n", MajorVersion, cache)
	}
	if fresh {
		fmt.Fprintf(out, "Menyiapkan database baru di %s…\n", pgData)
	}
	db := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Version(Version).
		Port(port).
		Username(user).Password(password).Database(database).
		CachePath(cache).
		BinariesPath(binaries).
		// Dihapus dan dibuat ulang tiap start oleh library: harus folder milik kancil sendiri.
		RuntimePath(filepath.Join(dataDir, "run")).
		DataPath(pgData).
		Locale("C").Encoding("UTF8").
		StartParameters(map[string]string{"listen_addresses": "localhost"}).
		StartTimeout(60 * time.Second).
		Logger(logFile))
	if err := db.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("gagal menjalankan Postgres lokal (log: %s): %w", logPath, err)
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort("localhost", strconv.Itoa(int(port))),
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	return &Instance{URL: u.String(), Port: port, DataDir: pgData, LogFile: logPath, db: db, log: logFile}, nil
}

// ConnString URL koneksi ke Postgres lokal.
func (i *Instance) ConnString() string { return i.URL }

// Stop menghentikan Postgres dengan rapi.
func (i *Instance) Stop() error {
	err := i.db.Stop()
	i.log.Close()
	return err
}

// innerGitignore membuat git mengabaikan isi folder data walau proyek tidak punya .gitignore.
const innerGitignore = "# Dibuat kancil dev: data Postgres lokal, jangan di-commit.\n*\n"

// PrepareDataDir membuat folder data proyek (bila belum ada) beserta .gitignore di dalamnya.
// Path yang berupa file ditolak.
func PrepareDataDir(dir string) error {
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return fmt.Errorf("%w: %s adalah file, bukan folder", ErrDataDir, dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("gagal membuat folder data %s: %w", dir, err)
	}
	gi := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(gi); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(gi, []byte(innerGitignore), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// runningPID membaca postmaster.pid; ok=true bila proses itu masih hidup.
func runningPID(pgData string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(pgData, "postmaster.pid"))
	if err != nil {
		return 0, false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, processAlive(pid)
}

// CheckDataDir memastikan folder data aman dipakai. fresh=true bila folder belum ada atau
// kosong (akan di-initdb). Error bila folder berisi data Postgres versi lain atau isi lain:
// library embedded-postgres menghapus folder data yang tidak cocok, jadi kasus itu ditolak
// di sini lebih dulu.
func CheckDataDir(dir string) (fresh bool, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "PG_VERSION"))
	if err != nil {
		return false, fmt.Errorf("%w: %s berisi file lain, bukan data Postgres; kosongkan folder itu atau pakai --data-dir lain", ErrDataDir, dir)
	}
	if v := strings.TrimSpace(string(b)); v != MajorVersion {
		return false, fmt.Errorf("%w: %s dibuat dengan Postgres %s, kancil dev memakai Postgres %s; backup lalu pindahkan folder itu, atau pakai --data-dir lain", ErrDataDir, dir, v, MajorVersion)
	}
	return false, nil
}

// cached true bila arsip binary versi ini sudah ada di cache.
func cached(cache string) bool {
	m, _ := filepath.Glob(filepath.Join(cache, "embedded-postgres-binaries-*-"+string(Version)+".txz"))
	return len(m) > 0
}

func pickPort(want uint32) (uint32, error) {
	if want != 0 {
		if !portFree(want) {
			return 0, fmt.Errorf("port %d sudah dipakai proses lain", want)
		}
		return want, nil
	}
	if portFree(DefaultPort) {
		return DefaultPort, nil
	}
	l, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return uint32(l.Addr().(*net.TCPAddr).Port), nil
}

func portFree(p uint32) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(int(p))))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// EnsureGitignore menambahkan entry ke .gitignore di dir bila file itu ADA dan belum memuatnya.
// added=true bila file diubah.
func EnsureGitignore(dir, entry string) (added bool, err error) {
	path := filepath.Join(dir, ".gitignore")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	want := strings.Trim(entry, "/")
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Trim(strings.TrimSpace(line), "/") == want {
			return false, nil
		}
	}
	text := string(b)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "\n# data Postgres lokal kancil dev\n/" + want + "/\n"
	return true, os.WriteFile(path, []byte(text), 0o644)
}
