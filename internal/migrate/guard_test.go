package migrate_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestUpCheckedRequiresConfirmation(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE notes (id int, body text); INSERT INTO notes VALUES (1, 'x')`); err != nil {
		t.Fatal(err)
	}
	safe := migrate.Migration{Name: "0001_safe.sql", SQL: "-- kancil:migration v1\n-- destructive: false\nALTER TABLE notes ADD COLUMN tag text;"}
	drop := migrate.Migration{Name: "0002_drop.sql", SQL: "-- kancil:migration v1\n-- destructive: true\nALTER TABLE notes DROP COLUMN body;"}
	migs := []migrate.Migration{safe, drop}

	// Belum dikonfirmasi: tidak satu file pun dijalankan, termasuk file aman sebelumnya.
	_, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{})
	var need *migrate.ConfirmationRequired
	if !errors.As(err, &need) || len(need.Files) != 1 || need.Files[0].File != "0002_drop.sql" {
		t.Fatalf("unconfirmed: %v", err)
	}
	if len(need.Files[0].Impacts) == 0 || need.Files[0].Impacts[0].Kind != "drop_column" {
		t.Errorf("impacts: %+v", need.Files[0].Impacts)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _migrations WHERE file LIKE '000%'`).Scan(&n)
	if n != 0 {
		t.Fatal("nothing should run")
	}

	ran, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{Confirm: []string{"0002_drop.sql"}})
	if err != nil || len(ran) != 2 {
		t.Fatalf("confirmed: %v %v", ran, err)
	}

	// File yang akan gagal ditolak sebelum menjalankan apa pun.
	bad := migrate.Migration{Name: "0003_bad.sql", SQL: "ALTER TABLE nope ADD COLUMN x int;"}
	if _, err := migrate.UpChecked(ctx, pool, append(migs, bad), migrate.UpOptions{ConfirmAll: true}); !errors.Is(err, migrate.ErrWouldFail) {
		t.Fatalf("failing file: %v", err)
	}
}

func TestUpCheckedMetadataConflictNeedsForce(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	// File mengira collection users bertipe base; di database bertipe auth.
	m := migrate.Migration{Name: "0001_conflict.sql", SQL: "-- kancil:migration v1\n-- destructive: false\nSELECT 1;\n-- kancil:metadata\n" +
		`-- {"collection":"users","op":"update","before":{"name":"users","type":"base"},"after":{"name":"users","type":"base"}}` + "\n"}
	var need *migrate.ConfirmationRequired
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{}); !errors.As(err, &need) || len(need.Files[0].Conflicts) == 0 {
		t.Fatalf("conflict: %v", err)
	}
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{Force: true}); err != nil {
		t.Fatalf("force: %v", err)
	}
}
