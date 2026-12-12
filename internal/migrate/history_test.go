package migrate_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const hexSum = "9f2c1e7a4b0d63f8a1c5e2d9b7f4a6c3e8d1b0a9f7c6e5d4b3a2f1e0d9c8b7a6"

func TestMigrationsHistoryColumnsOnFreshDB(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"id": "uuid", "file": "text", "checksum": "text", "applied_at": "timestamp with time zone",
		"applied_via": "text", "duration_ms": "integer", "applied_by_collection": "text", "applied_by_id": "uuid",
	}
	for col, typ := range want {
		var got string
		if err := pool.QueryRow(ctx, `SELECT data_type FROM information_schema.columns WHERE table_name = '_migrations' AND column_name = $1`, col).Scan(&got); err != nil || got != typ {
			t.Errorf("%s: %q (%v), seharusnya %s", col, got, err, typ)
		}
	}
	// Semua file sistem tercatat sebagai system, dengan checksum SHA-256 dan durasi terukur.
	var total, system, withDuration, hexOK int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE applied_via = 'system'),
		count(*) FILTER (WHERE duration_ms >= 0), count(*) FILTER (WHERE checksum ~ '^[0-9a-f]{64}$') FROM _migrations`).Scan(&total, &system, &withDuration, &hexOK); err != nil {
		t.Fatal(err)
	}
	if total != len(migrate.System()) || system != total || withDuration != total || hexOK != total {
		t.Fatalf("total=%d system=%d durasi=%d hex=%d", total, system, withDuration, hexOK)
	}
	var def string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = '_migrations_applied_at_idx'`).Scan(&def); err != nil || !strings.Contains(def, "applied_at DESC") {
		t.Fatalf("indeks: %q %v", def, err)
	}

	ins := `INSERT INTO _migrations (file, checksum, applied_via, duration_ms, applied_by_collection, applied_by_id) VALUES ($1, $2, $3, $4, $5, $6)`
	good := func(name string) []any { return []any{name, hexSum, "cli", 5, nil, nil} }
	if _, err := pool.Exec(ctx, ins, good("0001_ok.sql")...); err != nil {
		t.Fatalf("baris sah: %v", err)
	}
	bad := map[string]func([]any){
		"via ngawur":           func(a []any) { a[2] = "api" },
		"durasi negatif":       func(a []any) { a[3] = -1 },
		"checksum bukan hex":   func(a []any) { a[1] = "abc" },
		"checksum huruf besar": func(a []any) { a[1] = strings.ToUpper(hexSum) },
		"pelaku setengah":      func(a []any) { a[4] = "_superusers" },
		"file ganda":           func(a []any) { a[0] = "0001_ok.sql" },
	}
	for name, mut := range bad {
		args := good("0002_" + name + ".sql")
		mut(args)
		if _, err := pool.Exec(ctx, ins, args...); err == nil {
			t.Errorf("%s: seharusnya ditolak", name)
		}
	}
	// Pelaku lengkap diterima; durasi dan pelaku boleh kosong.
	if _, err := pool.Exec(ctx, ins, "0003_aktor.sql", hexSum, "ui", nil, "_superusers", "11111111-1111-1111-1111-111111111111"); err != nil {
		t.Fatalf("pelaku lengkap: %v", err)
	}
}

// Instalasi lama: tabel _migrations hanya punya kolom awal dan berisi riwayat.
func TestMigrationsHistoryUpgradeFromLegacyTable(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE TABLE _migrations (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(), file text NOT NULL UNIQUE, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	// Riwayat lama: satu file pengguna dengan checksum sah, satu dengan format tak lazim (tidak boleh membuat upgrade gagal).
	if _, err := pool.Exec(ctx, `INSERT INTO _migrations (file, checksum) VALUES ('0001_lama.sql', $1), ('0002_aneh.sql', 'bukan-hex')`, hexSum); err != nil {
		t.Fatal(err)
	}

	// Beberapa instance naik versi bersamaan.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := migrate.Up(ctx, pool, migrate.System())
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("up bersamaan: %v", err)
		}
	}

	var oldVia, oldDur, oldBad string
	if err := pool.QueryRow(ctx, `SELECT applied_via, coalesce(duration_ms::text, 'null') FROM _migrations WHERE file = '0001_lama.sql'`).Scan(&oldVia, &oldDur); err != nil {
		t.Fatal(err)
	}
	if oldVia != "cli" || oldDur != "null" {
		t.Fatalf("baris lama: via=%s durasi=%s", oldVia, oldDur)
	}
	if err := pool.QueryRow(ctx, `SELECT checksum FROM _migrations WHERE file = '0002_aneh.sql'`).Scan(&oldBad); err != nil || oldBad != "bukan-hex" {
		t.Fatalf("baris lama dengan checksum aneh harus tetap: %q %v", oldBad, err)
	}
	var sys int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _migrations WHERE file LIKE 'system/%' AND applied_via = 'system'`).Scan(&sys)
	if sys != len(migrate.System()) {
		t.Fatalf("file sistem: %d", sys)
	}
	// Constraint berlaku untuk baris baru walau baris lama tidak diperiksa.
	if _, err := pool.Exec(ctx, `INSERT INTO _migrations (file, checksum) VALUES ('0003_baru.sql', 'xyz')`); err == nil {
		t.Fatal("checksum bukan hex untuk baris baru seharusnya ditolak")
	}
	// Dijalankan ulang: tidak ada yang berubah, tidak ada galat.
	if ran, err := migrate.Up(ctx, pool, migrate.System()); err != nil || len(ran) != 0 {
		t.Fatalf("ulang: %v %v", ran, err)
	}
}

func TestMigrationsHistoryRecordsViaActorAndDuration(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE notes (id int)`); err != nil {
		t.Fatal(err)
	}
	mk := func(name, col string) migrate.Migration {
		return migrate.Migration{Name: name, SQL: "-- kancil:migration v1\n-- destructive: false\nALTER TABLE notes ADD COLUMN " + col + " text;\n"}
	}
	// Tanpa opsi: dianggap CLI, tanpa pelaku.
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{mk("0001_a.sql", "a")}, migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}
	// Lewat admin: ui + pelaku.
	actor := migrate.Actor{Collection: "_superusers", ID: "22222222-2222-2222-2222-222222222222"}
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{mk("0001_a.sql", "a"), mk("0002_b.sql", "b")}, migrate.UpOptions{Via: migrate.ViaUI, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	type row struct {
		via, col, id string
		dur          *int
	}
	get := func(file string) row {
		var r row
		var col, id *string
		if err := pool.QueryRow(ctx, `SELECT applied_via, duration_ms, applied_by_collection, applied_by_id::text FROM _migrations WHERE file = $1`, file).Scan(&r.via, &r.dur, &col, &id); err != nil {
			t.Fatal(err)
		}
		if col != nil {
			r.col = *col
		}
		if id != nil {
			r.id = *id
		}
		return r
	}
	a, b := get("0001_a.sql"), get("0002_b.sql")
	if a.via != "cli" || a.col != "" || a.id != "" || a.dur == nil || *a.dur < 0 {
		t.Fatalf("0001: %+v", a)
	}
	if b.via != "ui" || b.col != actor.Collection || b.id != actor.ID || b.dur == nil || *b.dur < 0 {
		t.Fatalf("0002: %+v", b)
	}
	// Dicatat generator (perubahan langsung dari admin): ui, durasi tidak diukur.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.RecordApplied(ctx, tx, mk("0003_c.sql", "c")); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if c := get("0003_c.sql"); c.via != "ui" || c.dur != nil {
		t.Fatalf("0003: %+v", c)
	}
	// Riwayat terbaru di atas memakai indeks (applied_at DESC, file).
	rows, err := pool.Query(ctx, `SELECT file FROM _migrations WHERE file NOT LIKE 'system/%' ORDER BY applied_at DESC, file DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var order []string
	for rows.Next() {
		var f string
		_ = rows.Scan(&f)
		order = append(order, f)
	}
	if len(order) != 3 || order[0] != "0003_c.sql" {
		t.Fatalf("urutan riwayat: %v", order)
	}
}
