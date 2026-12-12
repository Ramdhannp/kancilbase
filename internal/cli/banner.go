package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

// startupInfo isi pesan startup yang dicetak setelah server siap.
type startupInfo struct {
	Version  string
	Env      string
	BaseURL  string // tanpa garis miring di akhir
	Postgres string // "" = DATABASE_URL; selain itu keterangan Postgres lokal
	// NeedsSetup: belum ada superuser. SetupToken: KANCIL_SETUP_TOKEN diatur (halaman setup meminta token).
	NeedsSetup bool
	SetupToken bool
	// Metrics: KANCIL_METRICS_TOKEN diatur, jadi /api/metrics aktif (tokennya tidak pernah dicetak).
	Metrics bool
	// MigrationsDir dan Pending (-1 = tidak diketahui).
	MigrationsDir string
	Pending       int
	// HooksDir "" bila folder hooks tidak ada; Hooks jumlah file .js/.ts.
	HooksDir string
	Hooks    int
	Watching bool
	// CORS origin yang diizinkan memanggil API ("" = nonaktif); TrustedProxies daftar CIDR proxy tepercaya ("" = tidak ada).
	CORS           string
	TrustedProxies string
}

// baseURL alamat yang dicetak: --public-url bila diisi, selain itu alamat listen dengan host
// yang bisa dibuka di browser (0.0.0.0/:: menjadi localhost).
func baseURL(publicURL string, addr net.Addr) string {
	if publicURL != "" {
		return strings.TrimRight(publicURL, "/")
	}
	return "http://" + displayAddr(addr)
}

// setupUnprotected: production tanpa superuser dan tanpa token setup, jadi siapa pun yang tiba di
// halaman setup lebih dulu mengambil alih instance.
func (s startupInfo) setupUnprotected() bool {
	return s.NeedsSetup && s.Env == config.EnvProduction && !s.SetupToken
}

// cliSuperuserUsable: `kancil superuser create` hanya bisa dijalankan langsung bila pemakai
// memegang DATABASE_URL. Pada Postgres tertanam milik `kancil dev` DSN-nya tidak dicetak (port
// dan akses lokal itu urusan internal dev), jadi banner hanya menyarankan halaman setup di admin UI.
func (s startupInfo) cliSuperuserUsable() bool {
	return s.Postgres == ""
}

func printStartup(w io.Writer, s startupInfo) {
	name := "KancilBase " + s.Version
	if s.Version == "" || s.Version == "dev" {
		name = "KancilBase (build dev)"
	}
	fmt.Fprintf(w, "\n%s berjalan (mode %s)\n\n", name, s.Env)
	fmt.Fprintf(w, "  Admin UI   %s/_/\n", s.BaseURL)
	fmt.Fprintf(w, "  REST API   %s/api/\n", s.BaseURL)
	fmt.Fprintf(w, "  Health     %s/api/health (siap: %s/api/health?ready=1)\n", s.BaseURL, s.BaseURL)
	if s.Metrics {
		fmt.Fprintf(w, "  Metrics    %s/api/metrics (Authorization: Bearer %s)\n", s.BaseURL, EnvMetricsToken)
	}
	switch {
	case s.setupUnprotected():
		fmt.Fprintln(w, "\n  ⚠ PERINGATAN: instance production ini belum punya superuser dan KANCIL_SETUP_TOKEN tidak diatur.")
		fmt.Fprintf(w, "    Siapa pun yang membuka %s/_/ lebih dulu bisa membuat superuser dan mengambil alih instance.\n", s.BaseURL)
		fmt.Fprintln(w, "    Buat superuser lewat CLI sebelum instance ini bisa diakses dari jaringan:")
		fmt.Fprintln(w, "      kancil superuser create --email admin@contoh.id")
		fmt.Fprintf(w, "    atau setel %s (minimal %d karakter acak) agar halaman setup meminta token itu.\n", EnvSetupToken, MinSetupTokenLen)
	case s.NeedsSetup && s.SetupToken && !s.cliSuperuserUsable():
		fmt.Fprintf(w, "\n  Belum ada superuser. Buka %s/_/ dan isi token setup (%s) untuk membuatnya.\n", s.BaseURL, EnvSetupToken)
	case s.NeedsSetup && !s.cliSuperuserUsable():
		fmt.Fprintf(w, "\n  Belum ada superuser. Buka %s/_/ untuk membuatnya.\n", s.BaseURL)
	case s.NeedsSetup && s.SetupToken:
		fmt.Fprintf(w, "\n  Belum ada superuser. Buka %s/_/ dan isi token setup (%s),\n", s.BaseURL, EnvSetupToken)
		fmt.Fprintln(w, "  atau jalankan: kancil superuser create --email admin@contoh.id")
	case s.NeedsSetup:
		fmt.Fprintf(w, "\n  Belum ada superuser. Buka %s/_/ untuk membuatnya,\n", s.BaseURL)
		fmt.Fprintln(w, "  atau jalankan: kancil superuser create --email admin@contoh.id")
	}
	fmt.Fprintln(w)
	switch {
	case s.Pending > 0:
		fmt.Fprintf(w, "  Migrasi    %s (%d tertunda: kancil migrate up)\n", s.MigrationsDir, s.Pending)
	case s.Pending == 0:
		fmt.Fprintf(w, "  Migrasi    %s (semua sudah dijalankan)\n", s.MigrationsDir)
	default:
		fmt.Fprintf(w, "  Migrasi    %s\n", s.MigrationsDir)
	}
	switch {
	case s.HooksDir == "":
		fmt.Fprintln(w, "  Hooks      tidak aktif (folder hooks tidak ada)")
	case s.Watching:
		fmt.Fprintf(w, "  Hooks      %s (%d file, dimuat ulang otomatis)\n", s.HooksDir, s.Hooks)
	default:
		fmt.Fprintf(w, "  Hooks      %s (%d file)\n", s.HooksDir, s.Hooks)
	}
	if s.CORS != "" {
		fmt.Fprintf(w, "  CORS       %s (KANCIL_CORS_ORIGINS; /api/admin dan /_/ tidak pernah)\n", s.CORS)
	} else {
		fmt.Fprintln(w, "  CORS       nonaktif (KANCIL_CORS_ORIGINS kosong)")
	}
	if s.TrustedProxies != "" {
		fmt.Fprintf(w, "  Proxy      %s dipercaya untuk X-Forwarded-For/-Proto (KANCIL_TRUSTED_PROXIES)\n", strings.Join(strings.Fields(strings.ReplaceAll(s.TrustedProxies, ",", " ")), ", "))
	}
	if s.Postgres != "" {
		fmt.Fprintf(w, "  Postgres   %s\n", s.Postgres)
	}
	fmt.Fprint(w, "\nTekan Ctrl+C untuk berhenti.\n\n")
}

// startupState mengisi bagian startupInfo yang dibaca dari database dan disk. Kegagalan baca
// tidak menghentikan server; nilainya saja yang tidak ditampilkan.
func startupState(ctx context.Context, pool *pgxpool.Pool, migs []migrate.Migration, migsErr error, s *startupInfo) {
	if has, err := auth.HasSuperuser(ctx, pool); err == nil {
		s.NeedsSetup = !has
	}
	s.Pending = -1
	if applied, err := migrate.Applied(ctx, pool); err == nil && migsErr == nil {
		s.Pending = 0
		for _, m := range migs {
			if _, ok := applied[m.Name]; !ok {
				s.Pending++
			}
		}
	}
	if s.HooksDir != "" {
		entries, _ := os.ReadDir(s.HooksDir)
		for _, e := range entries {
			if ext := filepath.Ext(e.Name()); !e.IsDir() && (ext == ".js" || ext == ".ts") {
				s.Hooks++
			}
		}
	}
}

// relPath path relatif terhadap folder kerja bila ada di dalamnya (lebih ringkas dibaca).
func relPath(wd, p string) string {
	if rel, err := filepath.Rel(wd, p); err == nil && !strings.HasPrefix(rel, "..") {
		return "./" + filepath.ToSlash(rel)
	}
	return p
}
