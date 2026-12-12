package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

const migrateUsage = `Pemakaian: kancil migrate <up|down|status|snapshot> [flag]

  up        menjalankan file migrasi yang belum tercatat di _migrations (advisory lock, checksum)
  down      mundur satu migrasi (dry-run + konfirmasi)
  status    daftar file: sudah dijalankan, tertunda, atau isinya berubah
  snapshot  menulis kondisi database terkini (mis. rule yang diubah di production) jadi file migrasi

Koneksi database dibaca dari DATABASE_URL.`

func (a *App) migrate(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(a.Stdout, migrateUsage)
		if len(args) == 0 {
			return usagef("subperintah migrate belum diisi")
		}
		return nil
	}
	switch args[0] {
	case "up":
		return a.migrateUp(ctx, args[1:])
	case "down":
		return a.migrateDown(ctx, args[1:])
	case "status":
		return a.migrateStatus(ctx, args[1:])
	case "snapshot":
		return a.migrateSnapshot(ctx, args[1:])
	}
	return unknownSub("migrate", args[0], "up", "down", "status", "snapshot")
}

// migrateEnv konfigurasi + koneksi untuk subperintah migrate.
func (a *App) migrateEnv(ctx context.Context, f config.Flags) (config.Config, *collections.Service, func(), error) {
	cfg, err := a.loadConfig(f)
	if err != nil {
		return cfg, nil, nil, err
	}
	dsn := a.env("DATABASE_URL")
	if err := validateDatabaseURL(dsn); err != nil {
		return cfg, nil, nil, err
	}
	pool, err := openDB(ctx, dsn)
	if err != nil {
		return cfg, nil, nil, err
	}
	svc := &collections.Service{Pool: pool, Env: cfg.Env, Migrations: &migrate.Generator{Dir: cfg.MigrationsDir}, Logger: a.logger()}
	return cfg, svc, pool.Close, nil
}

func (a *App) migrateUp(ctx context.Context, args []string) error {
	var cf config.Flags
	fs := a.flags("migrate up", `Pemakaian: kancil migrate up [flag]

Menjalankan file migrasi yang belum tercatat. File destruktif (DROP, mengubah tipe, dsb.) butuh
konfirmasi: --yes untuk semua, atau --confirm nama-file. Bila metadata "sebelum" di file berbeda
dengan database (mis. rule diubah di production), migrasi berhenti kecuali --force.`)
	cf.Register(fs)
	yes := fs.Bool("yes", false, "konfirmasi semua file destruktif (untuk CI)")
	force := fs.Bool("force", false, "jalankan walau metadata \"sebelum\" berbeda dengan database")
	confirm := fs.String("confirm", "", "daftar file destruktif yang dikonfirmasi, dipisah koma")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	cfg, svc, closeDB, err := a.migrateEnv(ctx, cf)
	if err != nil {
		return err
	}
	defer closeDB()
	migs, err := cfg.Migrations()
	if err != nil {
		return err
	}
	opts := migrate.UpOptions{ConfirmAll: *yes, Force: *force, Env: cfg.Env}
	for _, c := range strings.Split(*confirm, ",") {
		if c = strings.TrimSpace(c); c != "" {
			opts.Confirm = append(opts.Confirm, c)
		}
	}
	known := map[string]bool{}
	for _, m := range migs {
		known[m.Name] = true
	}
	for _, c := range opts.Confirm {
		if !known[c] {
			return usagef("--confirm: file %q tidak ada di %s", c, cfg.MigrationsDir)
		}
	}
	applied, err := migrate.UpChecked(ctx, svc.Pool, migs, opts)
	var need *migrate.ConfirmationRequired
	if errors.As(err, &need) {
		fmt.Fprintln(a.Stderr, "Tidak ada migrasi yang dijalankan. File berikut butuh konfirmasi:")
		for _, f := range need.Files {
			fmt.Fprintf(a.Stderr, "  - %s (%s)\n", f.File, describe(f))
		}
		return errors.New("ulangi dengan --confirm <file> atau --yes; bila metadata berbeda, periksa lalu pakai --force")
	}
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		fmt.Fprintf(a.Stdout, "Tidak ada migrasi baru di %s.\n", cfg.MigrationsDir)
		return nil
	}
	for _, name := range applied {
		fmt.Fprintf(a.Stdout, "✓ %s\n", name)
	}
	fmt.Fprintf(a.Stdout, "%d migrasi dijalankan.\n", len(applied))
	return nil
}

func describe(f migrate.FilePreview) string {
	var parts []string
	if f.Destructive {
		parts = append(parts, "destruktif")
	}
	if len(f.Conflicts) > 0 {
		parts = append(parts, fmt.Sprintf("%d konflik metadata", len(f.Conflicts)))
	}
	if f.Status == "drift" {
		parts = append(parts, "isi berubah setelah dijalankan")
	}
	if len(parts) == 0 {
		return f.Status
	}
	return strings.Join(parts, ", ")
}

func (a *App) migrateStatus(ctx context.Context, args []string) error {
	var cf config.Flags
	fs := a.flags("migrate status", "Pemakaian: kancil migrate status [flag]\n\nDaftar file migrasi proyek beserta statusnya.")
	cf.Register(fs)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	cfg, svc, closeDB, err := a.migrateEnv(ctx, cf)
	if err != nil {
		return err
	}
	defer closeDB()
	migs, err := cfg.Migrations()
	if err != nil {
		return err
	}
	applied, err := migrate.Applied(ctx, svc.Pool)
	if err != nil {
		return err
	}
	pending := 0
	fmt.Fprintf(a.Stdout, "Folder: %s\n", cfg.MigrationsDir)
	for _, m := range migs {
		sum, done := applied[m.Name]
		status := "sudah dijalankan"
		switch {
		case !done:
			status, pending = "TERTUNDA", pending+1
		case sum != m.Checksum():
			status = "BERUBAH (checksum beda dengan yang dijalankan)"
		}
		fmt.Fprintf(a.Stdout, "  %-50s %s\n", m.Name, status)
	}
	if len(migs) == 0 {
		fmt.Fprintln(a.Stdout, "  (belum ada file migrasi)")
	}
	missing := migrate.Compare(applied, migs).Missing
	for _, f := range missing {
		fmt.Fprintf(a.Stdout, "  %-50s HILANG (tercatat di _migrations, tidak ada di folder)\n", f)
	}
	fmt.Fprintf(a.Stdout, "%d file, %d tertunda", len(migs), pending)
	if len(missing) > 0 {
		fmt.Fprintf(a.Stdout, ", %d hilang dari folder", len(missing))
	}
	fmt.Fprintln(a.Stdout, ".")
	return nil
}

func (a *App) migrateSnapshot(ctx context.Context, args []string) error {
	var cf config.Flags
	fs := a.flags("migrate snapshot", `Pemakaian: kancil migrate snapshot [flag]

Membandingkan database dengan hasil semua file migrasi, lalu menulis selisihnya (DDL dan metadata
_collections, termasuk rule yang diubah di production) sebagai file migrasi baru untuk di-commit.`)
	cf.Register(fs)
	dry := fs.Bool("dry-run", false, "tampilkan isi file tanpa menulisnya")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	_, svc, closeDB, err := a.migrateEnv(ctx, cf)
	if err != nil {
		return err
	}
	defer closeDB()
	res, err := svc.Snapshot(ctx, *dry)
	if err != nil {
		return err
	}
	switch {
	case res.Empty:
		fmt.Fprintln(a.Stdout, "Database sudah sama dengan file migrasi; tidak ada yang ditulis.")
	case *dry:
		fmt.Fprintln(a.Stdout, res.Content)
	default:
		fmt.Fprintf(a.Stdout, "✓ %s\n  %s\n", res.Migration, res.Summary)
		fmt.Fprintf(a.Stdout, "  %d perubahan metadata, %d perintah DDL.\n", len(res.Changes), len(res.SQL))
		if res.Destructive {
			fmt.Fprintln(a.Stdout, "  ⚠ Memuat perubahan destruktif; tinjau isi file sebelum di-commit.")
		}
		fmt.Fprintln(a.Stdout, "  Commit file ini ke repositori; instance lain menjalankannya lewat `kancil migrate up` saat deploy.")
	}
	return nil
}

func (a *App) migrateDown(ctx context.Context, args []string) error {
	var cf config.Flags
	fs := a.flags("migrate down", `Pemakaian: kancil migrate down [flag]

Memundurkan SATU migrasi proyek terakhir: menjalankan SQL di bagian "-- kancil:down" file itu,
membalik metadata _collections, lalu menghapus catatannya di _migrations, dalam satu transaksi.
Tanpa --yes hanya dry-run (di-rollback) dan rencananya ditampilkan. File buatan generator
mendapat bagian down otomatis bila DDL-nya bisa dibalik (tabel, kolom, index baru); file
lain perlu bagian down tulisan tangan.

Contoh:
  kancil migrate down            # lihat rencana
  kancil migrate down --yes      # jalankan`)
	cf.Register(fs)
	yes := fs.Bool("yes", false, "jalankan sungguhan (termasuk SQL yang menghapus data)")
	force := fs.Bool("force", false, "jalankan walau metadata database berbeda dari hasil file")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	cfg, svc, closeDB, err := a.migrateEnv(ctx, cf)
	if err != nil {
		return err
	}
	defer closeDB()
	migs, err := cfg.Migrations()
	if err != nil {
		return err
	}
	plan, err := migrate.Down(ctx, svc.Pool, migs, migrate.DownOptions{Apply: *yes, ConfirmDestructive: *yes, Force: *force})
	var need *migrate.ConfirmationRequired
	switch {
	case errors.Is(err, migrate.ErrNothingToRollback):
		fmt.Fprintln(a.Stdout, "Belum ada migrasi proyek yang dijalankan; tidak ada yang dimundurkan.")
		return nil
	case errors.As(err, &need):
		a.printDownPlan(plan)
		return errors.New("metadata database berbeda dari hasil file; periksa lalu ulangi dengan --force")
	case err != nil:
		return err
	}
	a.printDownPlan(plan)
	if !plan.Applied {
		fmt.Fprintln(a.Stdout, "\nDry-run: tidak ada yang diubah. Jalankan dengan --yes untuk memundurkan.")
		return nil
	}
	fmt.Fprintf(a.Stdout, "✓ %s dimundurkan. File-nya tetap ada; hapus atau ubah sebelum \"migrate up\" berikutnya.\n", plan.File)
	return nil
}

func (a *App) printDownPlan(p *migrate.DownPlan) {
	fmt.Fprintf(a.Stdout, "Mundur: %s\n", p.File)
	if p.SQL != "" {
		fmt.Fprintln(a.Stdout, "SQL:")
		for _, l := range strings.Split(p.SQL, "\n") {
			fmt.Fprintln(a.Stdout, "  "+l)
		}
	}
	for _, im := range p.Impacts {
		line := "  • " + im.Title
		if im.Rows != nil {
			line += fmt.Sprintf(" (%d baris)", *im.Rows)
		}
		fmt.Fprintln(a.Stdout, line)
	}
	for _, c := range p.Conflicts {
		fmt.Fprintf(a.Stdout, "  ! %s: %s\n", c.Collection, c.Key)
	}
}
