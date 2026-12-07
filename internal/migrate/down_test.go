package migrate_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestReverseDDL(t *testing.T) {
	down, ok := migrate.ReverseDDL([]string{
		`CREATE TABLE "posts" (id text)`,
		`CREATE UNIQUE INDEX "posts_slug_idx" ON "posts" (slug)`,
		`ALTER TABLE "posts" ADD COLUMN "tag" text`,
		`ALTER TABLE "posts" RENAME COLUMN "tag" TO "label"`,
	})
	want := []string{
		`ALTER TABLE "posts" RENAME COLUMN "label" TO "tag"`,
		`ALTER TABLE "posts" DROP COLUMN "tag"`,
		`DROP INDEX "posts_slug_idx"`,
		`DROP TABLE "posts"`,
	}
	if !ok || strings.Join(down, "\n") != strings.Join(want, "\n") {
		t.Fatalf("down=%q ok=%v", down, ok)
	}
	if _, ok := migrate.ReverseDDL([]string{`ALTER TABLE "posts" DROP COLUMN "body"`}); ok {
		t.Error("DROP COLUMN tidak bisa dibalik tanpa kehilangan data")
	}
}

// Siklus lengkap file buatan generator: up membuat tabel + metadata, down membatalkan
// keduanya, dan up berikutnya bisa menjalankannya lagi.
func TestDownGeneratedFile(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	c := &schema.Collection{ID: "6f1c2a3e-0000-4000-8000-000000000001", Name: "posts", Type: "base",
		Fields: append(schema.DefaultFields("base"), schema.Field{Name: "title", Type: "text"}), Indexes: []string{}}
	f := migrate.NewFile(schema.CreateTableSQL("posts", c.Fields), migrate.DiffCollections(nil, []*schema.Collection{c}))
	if len(f.Down) == 0 {
		t.Fatal("generator harus menulis bagian down")
	}
	m := migrate.Migration{Name: "20260101000000_create_posts.sql", SQL: f.Render()}
	migs := []migrate.Migration{m}
	if _, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO posts (title) VALUES ('x')`); err != nil {
		t.Fatal(err)
	}
	exists := func() (table, meta bool) {
		_ = pool.QueryRow(ctx, `SELECT to_regclass('posts') IS NOT NULL, EXISTS (SELECT 1 FROM _collections WHERE name = 'posts')`).Scan(&table, &meta)
		return
	}

	// Dry-run tidak mengubah apa pun.
	plan, err := migrate.Down(ctx, pool, migs, migrate.DownOptions{})
	if err != nil || plan.Applied || !plan.Destructive || !strings.Contains(plan.SQL, "DROP TABLE") {
		t.Fatalf("dry-run: %+v %v", plan, err)
	}
	if tb, md := exists(); !tb || !md {
		t.Fatal("dry-run mengubah database")
	}
	// Menghapus tabel berisi data butuh konfirmasi.
	var need *migrate.ConfirmationRequired
	if _, err := migrate.Down(ctx, pool, migs, migrate.DownOptions{Apply: true}); !errors.As(err, &need) {
		t.Fatalf("tanpa konfirmasi: %v", err)
	}
	plan, err = migrate.Down(ctx, pool, migs, migrate.DownOptions{Apply: true, ConfirmDestructive: true})
	if err != nil || !plan.Applied {
		t.Fatalf("down: %+v %v", plan, err)
	}
	if tb, md := exists(); tb || md {
		t.Fatalf("tabel/metadata masih ada: %v %v", tb, md)
	}
	if _, err := migrate.Down(ctx, pool, migs, migrate.DownOptions{Apply: true}); !errors.Is(err, migrate.ErrNothingToRollback) {
		t.Fatalf("down kedua: %v", err)
	}
	if ran, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{}); err != nil || len(ran) != 1 {
		t.Fatalf("up ulang: %v %v", ran, err)
	}
	if tb, md := exists(); !tb || !md {
		t.Fatal("up ulang tidak membuat ulang")
	}
}

func TestDownRefusesIrreversible(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	migs := []migrate.Migration{{Name: "0001_raw.sql", SQL: "CREATE TABLE raw (id int);"}}
	if _, err := migrate.UpChecked(ctx, pool, migs, migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Down(ctx, pool, migs, migrate.DownOptions{Apply: true}); !errors.Is(err, migrate.ErrNotReversible) {
		t.Fatalf("tanpa bagian down: %v", err)
	}
	if _, err := migrate.Down(ctx, pool, nil, migrate.DownOptions{}); !errors.Is(err, migrate.ErrMissingFile) {
		t.Fatalf("file hilang: %v", err)
	}
	// Bagian down tulisan tangan.
	migs[0].SQL += "\n-- kancil:down\n-- DROP TABLE raw;\n"
	if _, err := pool.Exec(ctx, `UPDATE _migrations SET checksum = $1 WHERE file = '0001_raw.sql'`, migs[0].Checksum()); err != nil {
		t.Fatal(err)
	}
	if plan, err := migrate.Down(ctx, pool, migs, migrate.DownOptions{Apply: true}); err != nil || !plan.Applied {
		t.Fatalf("down manual: %+v %v", plan, err)
	}
}
