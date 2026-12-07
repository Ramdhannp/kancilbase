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
)

// Version diisi saat build: -ldflags "-X github.com/Ramdhannp/kancilbase/internal/cli.Version=v0.1.0".
var Version = "dev"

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
		fmt.Fprintf(a.Stderr, "kancil: perintah tidak dikenal %q\n\n", args[0])
		a.printUsage(a.Stderr)
		return ExitUsage
	}
	err := cmd.run(a, ctx, args[1:])
	var ue *usageError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return ExitOK
	case errors.As(err, &ue):
		fmt.Fprintf(a.Stderr, "kancil %s: %s\nLihat: kancil %s --help\n", args[0], ue.msg, args[0])
		return ExitUsage
	default:
		fmt.Fprintf(a.Stderr, "kancil %s: %v\n", args[0], err)
		return ExitError
	}
}

func (a *App) printUsage(w io.Writer) {
	fmt.Fprintf(w, "KancilBase %s — backend Postgres-native dalam satu binary.\n\nPemakaian:\n  kancil <perintah> [flag]\n\nPerintah:\n", Version)
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "  %-10s %s\n", n, commands[n].summary)
	}
	fmt.Fprint(w, "\nVariabel lingkungan:\n  DATABASE_URL     koneksi Postgres 14+ (wajib untuk serve dan migrate)\n  KANCIL_ENV       dev atau production (bawaan dev)\n\nBantuan per perintah: kancil <perintah> --help\n")
}

// flags FlagSet yang mencetak bantuan ke Stdout dan error ke Stderr.
func (a *App) flags(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet("kancil "+name, flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	fs.Usage = func() {
		fs.SetOutput(a.Stdout)
		fmt.Fprintf(a.Stdout, "%s\n\nFlag:\n", strings.TrimSpace(usage))
		fs.PrintDefaults()
		fs.SetOutput(a.Stderr)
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
	fs := a.flags("version", "Pemakaian: kancil version\n\nMenampilkan versi binary.")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "kancil %s\n", Version)
	return nil
}
