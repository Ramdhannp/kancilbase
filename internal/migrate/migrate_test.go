package migrate_test

import (
	"context"
	"errors"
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
