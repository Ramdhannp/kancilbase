package migrate_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestSystemMigrationsCreateTablesAndAreIdempotent(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()

	ran, err := migrate.Up(ctx, pool, migrate.System())
	if err != nil {
		t.Fatalf("up: %v", err)
	}
	if len(ran) == 0 {
		t.Fatal("expected system migrations to run")
	}

	for _, table := range []string{"_collections", "_migrations", "_superusers", "_sessions", "_auth_tokens", "_oauth_states", "_settings", "_logs", "users"} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil || !exists {
			t.Errorf("table %s missing (err=%v)", table, err)
		}
	}

	var usersMeta int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _collections WHERE name = 'users' AND type = 'auth'`).Scan(&usersMeta); err != nil || usersMeta != 1 {
		t.Errorf("users collection metadata: count=%d err=%v", usersMeta, err)
	}

	// Kedua kali: tidak ada yang dijalankan.
	ran, err = migrate.Up(ctx, pool, migrate.System())
	if err != nil || len(ran) != 0 {
		t.Fatalf("second up: ran=%v err=%v", ran, err)
	}

	// Email unik tanpa memandang huruf besar/kecil (tanpa citext).
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ('Rani@Contoh.id', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ('rani@contoh.id', 'x')`); err == nil {
		t.Error("expected unique violation on lower(email)")
	}
}

func TestChecksumMismatchIsReported(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	m := migrate.Migration{Name: "app/0001_a.sql", SQL: "CREATE TABLE a (id int)"}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{m}); err != nil {
		t.Fatal(err)
	}
	m.SQL = "CREATE TABLE a (id bigint)"
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{m}); !errors.Is(err, migrate.ErrChecksumMismatch) {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	bad := migrate.Migration{Name: "app/0001_bad.sql", SQL: "CREATE TABLE b (id int); SELECT * FROM tidak_ada"}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{bad}); err == nil {
		t.Fatal("expected error")
	}
	var exists bool
	_ = pool.QueryRow(ctx, `SELECT to_regclass('b') IS NOT NULL`).Scan(&exists)
	if exists {
		t.Error("table b should have been rolled back")
	}
	applied, err := migrate.Applied(ctx, pool)
	if err != nil || len(applied) != 0 {
		t.Errorf("applied=%v err=%v", applied, err)
	}
}

func TestConcurrentUpRunsOnce(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([][]string, 4)
	errs := make([]error, 4)
	for i := range 4 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = migrate.Up(ctx, pool, migrate.System())
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range 4 {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		total += len(results[i])
	}
	if total != len(migrate.System()) {
		t.Errorf("migrations ran %d times in total, want %d", total, len(migrate.System()))
	}
}

func TestUpRunsInGivenOrderAndResumesAfterFailure(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	a := migrate.Migration{Name: "app/0001_a.sql", SQL: "CREATE TABLE ra (id int)"}
	b := migrate.Migration{Name: "app/0002_b.sql", SQL: "CREATE TABLE rb (id int); SELECT * FROM tidak_ada"}
	c := migrate.Migration{Name: "app/0003_c.sql", SQL: "CREATE TABLE rc (id int)"}

	ran, err := migrate.Up(ctx, pool, []migrate.Migration{a, b, c})
	if err == nil {
		t.Fatal("expected failure on 0002")
	}
	if len(ran) != 1 || ran[0] != a.Name {
		t.Fatalf("ran before failure = %v, want only %s", ran, a.Name)
	}
	var rc bool
	_ = pool.QueryRow(ctx, `SELECT to_regclass('rc') IS NOT NULL`).Scan(&rc)
	if rc {
		t.Error("0003 must not run after 0002 failed")
	}
	// Lock sudah dilepas walau migrasi gagal.
	if h, err := migrate.LockStatus(ctx, pool); err != nil || h != nil {
		t.Fatalf("lock after failure: %+v %v", h, err)
	}

	// File diperbaiki → hanya yang belum tercatat dijalankan, urutan dipertahankan.
	b.SQL = "CREATE TABLE rb (id int)"
	ran, err = migrate.Up(ctx, pool, []migrate.Migration{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 2 || ran[0] != b.Name || ran[1] != c.Name {
		t.Fatalf("resume ran %v, want [0002 0003]", ran)
	}
	var order []string
	rows, err := pool.Query(ctx, `SELECT file FROM _migrations WHERE file LIKE 'app/%' ORDER BY applied_at, file`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		_ = rows.Scan(&f)
		order = append(order, f)
	}
	if len(order) != 3 || order[0] != a.Name || order[1] != b.Name || order[2] != c.Name {
		t.Errorf("history order = %v", order)
	}
}

func TestUpRejectsDuplicateOrEmptyNamesBeforeRunning(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	dup := []migrate.Migration{
		{Name: "app/0001_a.sql", SQL: "CREATE TABLE da (id int)"},
		{Name: "app/0001_a.sql", SQL: "CREATE TABLE db (id int)"},
	}
	if _, err := migrate.Up(ctx, pool, dup); !errors.Is(err, migrate.ErrInvalidMigrationSet) {
		t.Fatalf("duplicate names: %v", err)
	}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{{Name: " ", SQL: "SELECT 1"}}); !errors.Is(err, migrate.ErrInvalidMigrationSet) {
		t.Fatalf("empty name: %v", err)
	}
	// Tidak ada yang dijalankan atau dicatat.
	var exists bool
	_ = pool.QueryRow(ctx, `SELECT to_regclass('da') IS NOT NULL`).Scan(&exists)
	if exists {
		t.Error("nothing may run for an invalid set")
	}
	if _, err := migrate.UpChecked(ctx, pool, dup, migrate.UpOptions{}); !errors.Is(err, migrate.ErrInvalidMigrationSet) {
		t.Fatalf("UpChecked duplicate names: %v", err)
	}
}

func TestConcurrentUpUserMigrationsRunOnceAndNoneStuck(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	migs := []migrate.Migration{
		{Name: "app/0001_a.sql", SQL: "CREATE TABLE ca (id int); SELECT pg_sleep(0.2)"},
		{Name: "app/0002_b.sql", SQL: "CREATE TABLE cb (id int)"},
	}
	var wg sync.WaitGroup
	counts := make([]int, 5)
	errs := make([]error, 5)
	for i := range 5 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ran, err := migrate.Up(ctx, pool, migs)
			counts[i], errs[i] = len(ran), err
		}(i)
	}
	wg.Wait()
	total := 0
	for i := range 5 {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		total += counts[i]
	}
	if total != len(migs) {
		t.Errorf("ran %d times, want %d", total, len(migs))
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _migrations WHERE file LIKE 'app/%'`).Scan(&n)
	if n != len(migs) {
		t.Errorf("history rows = %d", n)
	}
	if h, _ := migrate.LockStatus(ctx, pool); h != nil {
		t.Errorf("lock still held: %+v", h)
	}
}

func TestCompareClassifiesPendingDriftedAndMissing(t *testing.T) {
	a := migrate.Migration{Name: "0001_a.sql", SQL: "SELECT 1"}
	b := migrate.Migration{Name: "0002_b.sql", SQL: "SELECT 2"}
	c := migrate.Migration{Name: "0003_c.sql", SQL: "SELECT 3"}
	applied := map[string]string{
		a.Name:              a.Checksum(),
		b.Name:              "0000000000000000000000000000000000000000000000000000000000000000",
		"0009_hilang.sql":   "x",
		"0008_hilang.sql":   "y",
		"system/0001_x.sql": "z", // file sistem ikut binary: tidak pernah dianggap hilang
	}
	got := migrate.Compare(applied, []migrate.Migration{c, b, a})
	if len(got.Pending) != 1 || got.Pending[0] != c.Name {
		t.Errorf("pending = %v", got.Pending)
	}
	if len(got.Drifted) != 1 || got.Drifted[0].File != b.Name || got.Drifted[0].Current != b.Checksum() || got.Drifted[0].Recorded != applied[b.Name] {
		t.Errorf("drifted = %+v", got.Drifted)
	}
	if len(got.Missing) != 2 || got.Missing[0] != "0008_hilang.sql" || got.Missing[1] != "0009_hilang.sql" {
		t.Errorf("missing = %v", got.Missing)
	}
	empty := migrate.Compare(nil, nil)
	if empty.Pending == nil || empty.Drifted == nil || empty.Missing == nil {
		t.Error("result slices must never be nil")
	}
}

func TestChangedFileStopsRunBeforeAnyPendingFile(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	a := migrate.Migration{Name: "app/0002_a.sql", SQL: "CREATE TABLE da (id int)"}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{a}); err != nil {
		t.Fatal(err)
	}
	// 0001 baru dan tertunda, 0002 sudah dijalankan lalu diubah, 0003 juga diubah.
	b := migrate.Migration{Name: "app/0003_b.sql", SQL: "CREATE TABLE db (id int)"}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{a, b}); err != nil {
		t.Fatal(err)
	}
	early := migrate.Migration{Name: "app/0001_early.sql", SQL: "CREATE TABLE early (id int)"}
	a2, b2 := a, b
	a2.SQL += " -- ubah"
	b2.SQL += " -- ubah"
	for name, run := range map[string]func() ([]string, error){
		"Up": func() ([]string, error) { return migrate.Up(ctx, pool, []migrate.Migration{early, a2, b2}) },
		"UpChecked": func() ([]string, error) {
			return migrate.UpChecked(ctx, pool, []migrate.Migration{early, a2, b2}, migrate.UpOptions{})
		},
	} {
		ran, err := run()
		if !errors.Is(err, migrate.ErrChecksumMismatch) || len(ran) != 0 {
			t.Fatalf("%s: ran=%v err=%v", name, ran, err)
		}
		// Semua file yang berubah disebut, bukan hanya yang pertama.
		if !strings.Contains(err.Error(), a.Name) || !strings.Contains(err.Error(), b.Name) {
			t.Errorf("%s: error should name every changed file: %v", name, err)
		}
		var exists bool
		_ = pool.QueryRow(ctx, `SELECT to_regclass('early') IS NOT NULL`).Scan(&exists)
		if exists {
			t.Fatalf("%s: pending file ran despite changed file", name)
		}
	}
	if h, _ := migrate.LockStatus(ctx, pool); h != nil {
		t.Errorf("lock still held: %+v", h)
	}
}
