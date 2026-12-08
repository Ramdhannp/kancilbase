package migrate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// Pratinjau dampak: tiap pernyataan DDL/DML dinilai terhadap data saat ini, dan apa pun yang
// bisa menghapus atau merusak data harus bertanda danger (false negative lebih berbahaya
// daripada false positive, karena pratinjau inilah yang memicu konfirmasi).
func TestAnalyzeDDLClassifiesImpacts(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE notes (id int PRIMARY KEY, body text, extra text, kind text)`,
		`INSERT INTO notes VALUES (1, 'a', NULL, 'x'), (2, 'b', NULL, 'x'), (3, NULL, NULL, 'y')`,
		`CREATE TABLE tags (id int PRIMARY KEY, name text)`,
		`INSERT INTO tags VALUES (1, 't')`,
		`CREATE TABLE empty_t (id int PRIMARY KEY)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	cases := []struct {
		name, sql string
		// want: severity tertinggi dari semua dampak; kinds: jenis dampak yang harus muncul.
		sev   string
		kinds []string
		rows  map[string]int64 // table → baris yang dilaporkan
	}{
		{"create table", "CREATE TABLE baru (id int)", migrate.SeveritySafe, []string{"create_table"}, nil},
		{"drop table berisi", "DROP TABLE notes", migrate.SeverityDanger, []string{"drop_table"}, map[string]int64{"notes": 3}},
		{"drop table kosong", "DROP TABLE empty_t", migrate.SeverityWarn, []string{"drop_table"}, nil},
		{"drop beberapa tabel", "DROP TABLE empty_t, tags", migrate.SeverityDanger, []string{"drop_table", "drop_table"}, map[string]int64{"tags": 1}},
		{"drop table cascade", "DROP TABLE IF EXISTS tags CASCADE", migrate.SeverityDanger, []string{"drop_table"}, map[string]int64{"tags": 1}},
		{"drop table berskema", "DROP TABLE public.notes", migrate.SeverityDanger, []string{"drop_table"}, map[string]int64{"notes": 3}},
		{"drop kolom terisi", "ALTER TABLE notes DROP COLUMN body", migrate.SeverityDanger, []string{"drop_column"}, map[string]int64{"notes": 2}},
		{"drop kolom kosong", "ALTER TABLE notes DROP COLUMN extra", migrate.SeverityWarn, []string{"drop_column"}, nil},
		{"drop dua kolom satu perintah", "ALTER TABLE notes DROP COLUMN extra, DROP COLUMN body", migrate.SeverityDanger, []string{"drop_column", "drop_column"}, nil},
		{"tambah dua kolom satu perintah", "ALTER TABLE notes ADD COLUMN a int, ADD COLUMN b text NOT NULL", migrate.SeverityDanger, []string{"add_column", "add_column"}, nil},
		{"tambah kolom aman", "ALTER TABLE notes ADD COLUMN a int", migrate.SeveritySafe, []string{"add_column"}, nil},
		{"tambah kolom not null default", "ALTER TABLE notes ADD COLUMN a int NOT NULL DEFAULT 0", migrate.SeveritySafe, []string{"add_column"}, nil},
		{"set not null ada null", "ALTER TABLE notes ALTER COLUMN body SET NOT NULL", migrate.SeverityDanger, []string{"alter_column"}, map[string]int64{"notes": 1}},
		{"ubah tipe", "ALTER TABLE notes ALTER COLUMN body TYPE integer USING body::integer", migrate.SeverityDanger, []string{"alter_column"}, nil},
		{"ganti nama kolom", "ALTER TABLE notes RENAME COLUMN body TO isi", migrate.SeverityWarn, []string{"alter_column"}, nil},
		{"index unik", "CREATE UNIQUE INDEX notes_kind ON notes (kind)", migrate.SeverityWarn, []string{"index"}, nil},
		{"index biasa", "CREATE INDEX notes_kind ON notes (kind)", migrate.SeveritySafe, []string{"index"}, nil},
		{"truncate", "TRUNCATE TABLE notes", migrate.SeverityDanger, []string{"other"}, map[string]int64{"notes": 3}},
		{"truncate beberapa tabel", "TRUNCATE notes, tags", migrate.SeverityDanger, []string{"other", "other"}, map[string]int64{"tags": 1}},
		{"delete semua", "DELETE FROM notes", migrate.SeverityDanger, []string{"other"}, map[string]int64{"notes": 3}},
		{"delete dengan where", "DELETE FROM notes WHERE kind = 'x'", migrate.SeverityDanger, []string{"other"}, nil},
		{"update", "UPDATE notes SET kind = 'z'", migrate.SeverityWarn, []string{"other"}, map[string]int64{"notes": 3}},
		{"insert", "INSERT INTO tags VALUES (2, 'u')", migrate.SeveritySafe, []string{"other"}, nil},
		{"drop schema", "DROP SCHEMA public CASCADE", migrate.SeverityDanger, []string{"other"}, nil},
		{"drop index", "DROP INDEX IF EXISTS notes_pkey", migrate.SeverityWarn, []string{"index"}, nil},
		{"drop constraint", "ALTER TABLE notes DROP CONSTRAINT notes_pkey", migrate.SeverityWarn, []string{"alter_column"}, nil},
		{"komentar dan huruf kecil", "-- hapus\ndrop table if exists tags", migrate.SeverityDanger, []string{"drop_table"}, map[string]int64{"tags": 1}},
		{"perintah tak dikenal", "VACUUM notes", migrate.SeverityWarn, []string{"other"}, nil},
	}
	order := map[string]int{migrate.SeveritySafe: 0, migrate.SeverityWarn: 1, migrate.SeverityDanger: 2}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := migrate.AnalyzeDDL(ctx, tx, c.sql)
			top, kinds := migrate.SeveritySafe, make([]string, 0, len(got))
			for _, im := range got {
				kinds = append(kinds, im.Kind)
				if order[im.Severity] > order[top] {
					top = im.Severity
				}
			}
			if top != c.sev || strings.Join(kinds, ",") != strings.Join(c.kinds, ",") {
				t.Errorf("sev=%s kinds=%v, want sev=%s kinds=%v\nimpacts=%+v", top, kinds, c.sev, c.kinds, got)
			}
			if migrate.HasDanger(got) != (c.sev == migrate.SeverityDanger) {
				t.Errorf("HasDanger mismatch for %v", got)
			}
			for table, n := range c.rows {
				found := false
				for _, im := range got {
					if im.Table == table && im.Rows != nil && *im.Rows == n {
						found = true
					}
				}
				if !found {
					t.Errorf("rows for %s = %d not reported: %+v", table, n, got)
				}
			}
		})
	}
}
