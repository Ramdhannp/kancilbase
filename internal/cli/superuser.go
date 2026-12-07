package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

const superuserUsage = `Pemakaian: kancil superuser create --email <email> [flag]

Membuat superuser. Password diminta secara interaktif (tidak tampil dan tidak tersimpan di
riwayat shell); untuk skrip, kirim lewat stdin dengan --password-stdin. Koneksi database dibaca
dari DATABASE_URL.`

func (a *App) superuser(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(a.Stdout, superuserUsage)
		if len(args) == 0 {
			return usagef("subperintah superuser belum diisi")
		}
		return nil
	}
	if args[0] != "create" {
		return usagef("subperintah superuser tidak dikenal: %q", args[0])
	}
	fs := a.flags("superuser create", superuserUsage)
	email := fs.String("email", "", "email superuser (wajib)")
	fromStdin := fs.Bool("password-stdin", false, "baca password dari baris pertama stdin")
	if _, err := parse(fs, args[1:], 0); err != nil {
		return err
	}
	addr := strings.ToLower(strings.TrimSpace(*email))
	if !auth.ValidEmail(addr) {
		return usagef("--email wajib diisi dengan email yang valid")
	}
	dsn := a.env("DATABASE_URL")
	if dsn == "" {
		return usagef("DATABASE_URL belum diisi")
	}

	var password string
	if *fromStdin {
		line, err := bufio.NewReader(a.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("password tidak terbaca dari stdin")
		}
		password = strings.TrimRight(line, "\r\n")
	} else {
		var err error
		if password, err = a.readPassword("Password: "); err != nil {
			return err
		}
		again, err := a.readPassword("Ulangi password: ")
		if err != nil {
			return err
		}
		if again != password {
			return errors.New("konfirmasi password tidak sama")
		}
	}
	if issues := auth.PasswordIssues(password, addr); len(issues) > 0 {
		return fmt.Errorf("password ditolak: %s", strings.Join(issues, " "))
	}

	pool, err := openDB(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	id, err := auth.CreateSuperuser(ctx, pool, addr, password, false)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "✓ Superuser %s dibuat (id %s). Halaman setup sekarang nonaktif.\n", addr, id)
	return nil
}

func (a *App) readPassword(prompt string) (string, error) {
	if a.ReadPassword != nil {
		return a.ReadPassword(prompt)
	}
	f, ok := a.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", errors.New("stdin bukan terminal: pakai --password-stdin untuk skrip")
	}
	fmt.Fprint(a.Stderr, prompt)
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(a.Stderr)
	return string(b), err
}
