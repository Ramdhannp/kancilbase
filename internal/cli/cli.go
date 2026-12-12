// Package cli berisi perintah baris `kancil`. Setiap subperintah memakai flag.FlagSet sendiri
// dan punya --help; semua output untuk manusia memakai Bahasa Indonesia.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/devpg"
)

// Version, Commit, dan Date diisi saat build lewat -ldflags "-X github.com/Ramdhannp/kancilbase/internal/cli.<Nama>=<nilai>"
// (scripts/build.sh dan .goreleaser.yaml). Commit = hash git penuh, Date = waktu build UTC (RFC 3339).
// Bila Commit/Date kosong (mis. `go build` biasa), versionLine memakai info VCS yang ditanam Go.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// Kode keluar.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// App lingkungan satu eksekusi CLI (diganti di test).
type App struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) (string, bool)
	WorkDir        string
	// ReadPassword membaca password tanpa menampilkannya (nil = dari terminal).
	ReadPassword func(prompt string) (string, error)
	// DevPostgres menjalankan Postgres lokal untuk "kancil dev" (nil = devpg.Start).
	DevPostgres func(devpg.Options) (DevDB, error)
}

// DevDB Postgres lokal yang dijalankan kancil dev.
type DevDB interface {
	ConnString() string
	Stop() error
}

// Main titik masuk binary: sinyal SIGINT/SIGTERM membatalkan context (server berhenti rapi).
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	wd, _ := os.Getwd()
	app := &App{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Getenv: os.LookupEnv, WorkDir: wd}
	return app.Run(ctx, args)
}

// command satu subperintah.
type command struct {
	summary string
	run     func(a *App, ctx context.Context, args []string) error
}

var commands map[string]command

func init() {
	commands = map[string]command{
		"serve":     {"Menjalankan server (production). Butuh DATABASE_URL.", (*App).serve},
		"dev":       {"Server untuk development: Postgres lokal otomatis bila DATABASE_URL kosong.", (*App).dev},
		"migrate":   {"Migrasi skema: up, down, status, snapshot.", (*App).migrate},
		"superuser": {"Kelola superuser: create.", (*App).superuser},
		"version":   {"Menampilkan versi binary.", (*App).version},
	}
}

// usageError salah pemakaian (exit 2); pesannya diikuti petunjuk --help.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error { return &usageError{fmt.Sprintf(format, args...)} }

// Run menjalankan argumen (tanpa nama program) dan mengembalikan kode keluar.
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		if len(args) > 1 {
			return a.Run(ctx, []string{args[1], "--help"})
		}
		a.printUsage(a.Stdout)
		return ExitOK
	}
	if args[0] == "--version" || args[0] == "-v" {
		args = []string{"version"}
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(a.Stderr, "kancil: perintah tidak dikenal %q\n", args[0])
		if s := suggest(args[0], commandNames()); s != "" {
			fmt.Fprintf(a.Stderr, "Maksudnya: kancil %s?\n", s)
		}
		fmt.Fprintln(a.Stderr, "Lihat: kancil --help")
		return ExitUsage
	}
	err := cmd.run(a, ctx, args[1:])
	var ue *usageError
	var ce *config.Error
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return ExitOK
	case errors.As(err, &ce):
		fmt.Fprintf(a.Stderr, "kancil %s: %s\n", args[0], ce.Error())
		return ExitUsage
	case errors.As(err, &ue):
		fmt.Fprintf(a.Stderr, "kancil %s: %s\nLihat: kancil %s --help\n", args[0], ue.msg, args[0])
		return ExitUsage
	default:
		fmt.Fprintf(a.Stderr, "kancil %s: %v\n", args[0], err)
		return ExitError
	}
}

func commandNames() []string {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (a *App) printUsage(w io.Writer) {
	fmt.Fprintf(w, "KancilBase %s — backend Postgres-native dalam satu binary.\n\nPemakaian:\n  kancil <perintah> [flag]\n\nPerintah:\n", Version)
	for _, n := range commandNames() {
		fmt.Fprintf(w, "  %-10s %s\n", n, commands[n].summary)
	}
	fmt.Fprint(w, `
Variabel lingkungan:
  DATABASE_URL           koneksi Postgres 14+ (wajib untuk serve, migrate, superuser)
  KANCIL_ENV             dev atau production (bawaan dev)
  KANCIL_MIGRATIONS_DIR  folder file migrasi (bawaan ./migrations)
  KANCIL_HTTP            alamat HTTP (bawaan :8090)
  KANCIL_PUBLIC_URL      URL publik, untuk callback OAuth2
  KANCIL_CORS_ORIGINS    origin yang boleh memanggil API dari peramban, mis. https://app.contoh.id (kosong = tanpa CORS)
  KANCIL_TRUSTED_PROXIES CIDR proxy/load balancer tepercaya, mis. 10.0.0.0/8 (X-Forwarded-For dipercaya hanya dari sini)

Contoh:
  kancil dev
  DATABASE_URL=postgres://… KANCIL_ENV=production kancil serve
  kancil migrate up --migrations-dir ./migrations
  kancil superuser create --email admin@contoh.id

Bantuan per perintah: kancil <perintah> --help
`)
}

// flags FlagSet yang mencetak bantuan ke Stdout dan error ke Stderr.
func (a *App) flags(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet("kancil "+name, flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(a.Stdout, "%s\n\nFlag:\n", strings.TrimSpace(usage))
		printFlags(a.Stdout, fs)
	}
	return fs
}

// parse membaca flag; argumen sisa yang tidak diharapkan = usage error.
func parse(fs *flag.FlagSet, args []string, maxRest int) ([]string, error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, &usageError{err.Error()}
	}
	if fs.NArg() > maxRest {
		return nil, usagef("argumen tidak dikenal: %s", strings.Join(fs.Args()[maxRest:], " "))
	}
	return fs.Args(), nil
}

func (a *App) env(key string) string {
	if a.Getenv == nil {
		return ""
	}
	v, _ := a.Getenv(key)
	return strings.TrimSpace(v)
}

func (a *App) version(_ context.Context, args []string) error {
	fs := a.flags("version", "Pemakaian: kancil version\n\nMenampilkan versi, commit, dan tanggal build binary.")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	fmt.Fprintln(a.Stdout, versionLine())
	return nil
}

// unknownSub salah subperintah, dengan saran bila mirip.
func unknownSub(cmd, got string, options ...string) error {
	if s := suggest(got, options); s != "" {
		return usagef("subperintah %s tidak dikenal: %q (maksudnya %q?)", cmd, got, s)
	}
	return usagef("subperintah %s tidak dikenal: %q (pilihan: %s)", cmd, got, strings.Join(options, ", "))
}
