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

// Penanda destruktif di header file tidak dipercaya: DML yang menghapus data (DELETE,
// TRUNCATE) dan DROP berisi tetap menandai file destruktif lewat analisis dampak, sehingga
// pratinjau menampilkannya dan UpChecked meminta konfirmasi walau header menyatakan false.
func TestDestructiveMarkerComesFromImpactNotHeader(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE notes (id int, body text); INSERT INTO notes VALUES (1, 'x'), (2, 'y'); CREATE TABLE kosong (id int)`); err != nil {
		t.Fatal(err)
	}
	hdr := "-- kancil:migration v1\n-- destructive: false\n"
	for name, sql := range map[string]string{
		"delete":       "DELETE FROM notes WHERE id = 1;",
		"truncate":     "TRUNCATE TABLE notes;",
		"drop-banyak":  "DROP TABLE kosong, notes;",
		"alter-banyak": "ALTER TABLE notes ADD COLUMN a int, DROP COLUMN body;",
	} {
		t.Run(name, func(t *testing.T) {
			m := migrate.Migration{Name: name + ".sql", SQL: hdr + sql}
			rep, err := migrate.Preview(ctx, pool, []migrate.Migration{m})
			if err != nil || len(rep.Files) != 1 || !rep.Files[0].Destructive || rep.Files[0].DryRun != "ok" {
				t.Fatalf("preview: %+v %v", rep, err)
			}
			var need *migrate.ConfirmationRequired
			if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{}); !errors.As(err, &need) || need.Files[0].File != m.Name {
				t.Fatalf("must need confirmation: %v", err)
			}
			var n int
			_ = pool.QueryRow(ctx, `SELECT count(*) FROM notes`).Scan(&n)
			if n != 2 {
				t.Fatalf("data changed without confirmation: %d rows", n)
			}
		})
	}

	// Tabel kosong: DELETE tidak menghilangkan data, jadi tidak perlu konfirmasi.
	m := migrate.Migration{Name: "kosong.sql", SQL: hdr + "DELETE FROM kosong;"}
	if ran, err := migrate.UpChecked(ctx, pool, []migrate.Migration{m}, migrate.UpOptions{}); err != nil || len(ran) != 1 {
		t.Fatalf("empty table delete: %v %v", ran, err)
	}
}
