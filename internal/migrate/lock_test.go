package migrate_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestMigrationLockTimeoutReportsHolder(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if h, err := migrate.LockStatus(ctx, pool); err != nil || h != nil {
		t.Fatalf("free lock: %+v %v", h, err)
	}

	// Sesi lain memegang lock (mis. instance lain yang sedang migrasi).
	holder, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(ctx, `SET application_name = 'kancil migrate'`); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	var pid int
	_ = holder.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid)

	h, err := migrate.LockStatus(ctx, pool)
	if err != nil || h == nil || h.PID != pid || h.Application != "kancil migrate" {
		t.Fatalf("status: %+v %v", h, err)
	}

	m := migrate.Migration{Name: "0001_a.sql", SQL: "CREATE TABLE a (id int);"}
	start := time.Now()
	_, err = migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{LockTimeout: 200 * time.Millisecond})
	var le *migrate.LockedError
	if !errors.As(err, &le) || !errors.Is(err, migrate.ErrLocked) || le.Holder == nil || le.Holder.PID != pid {
		t.Fatalf("locked: %v", err)
	}
	if d := time.Since(start); d < 150*time.Millisecond || d > 3*time.Second {
		t.Errorf("waited %s", d)
	}

	// Context dibatalkan saat menunggu → berhenti, bukan menggantung.
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := migrate.UpChecked(cctx, pool, []migrate.Migration{m}, migrate.UpOptions{LockTimeout: -1}); err == nil {
		t.Fatal("cancelled wait must fail")
	}

	// Setelah dilepas, migrasi yang menunggu berjalan.
	done := make(chan error, 1)
	go func() {
		_, err := migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{LockTimeout: 5 * time.Second})
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`, migrate.LockKey); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("after release: %v", err)
	}

	// Lock dilepas dan application_name dikembalikan setelah migrasi selesai.
	if h, _ := migrate.LockStatus(ctx, pool); h != nil {
		t.Errorf("lock still held: %+v", h)
	}
}
