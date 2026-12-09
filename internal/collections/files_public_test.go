package collections_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// Migrasi yang dihasilkan untuk field file memuat opsi public di metadata, dan menjalankannya di
// database lain menyamakan bendera is_public berkas yang sudah ada.
func TestFileFieldMigrationCarriesPublicOption(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "migrations")
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true, Migrations: &migrate.Generator{Dir: dir}}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	res, err := svc.AddField(ctx, "posts", schema.Field{Name: "cover", Type: "file", Public: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(res.Migration); !strings.Contains(body, `"public":true`) || !strings.Contains(body, `ADD COLUMN "cover"`) {
		t.Errorf("migrasi add field tanpa public:\n%s", body)
	}
	// Field non-file membuang opsi public.
	res, err = svc.AddField(ctx, "posts", schema.Field{Name: "note", Type: "text", Public: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(res.Migration); !strings.Contains(body, `"name":"note","type":"text"`) || strings.Contains(body, `"name":"note","type":"text","public"`) {
		t.Errorf("field text membawa public:\n%s", body)
	}
	// Mematikan public ditulis sebagai perubahan metadata (field berubah), tanpa DDL.
	res, err = svc.UpdateField(ctx, "posts", "cover", schema.Field{Name: "cover", Type: "file"}, false)
	if err != nil {
		t.Fatal(err)
	}
	body := read(res.Migration)
	if strings.Contains(body, "ALTER TABLE") || !strings.Contains(body, "fields ~cover") {
		t.Errorf("migrasi ubah public:\n%s", body)
	}

	// Database kedua: jalankan migrasi sampai field cover (public), buat berkas, lalu jalankan sisanya.
	migs, err := migrate.FromFS(os.DirFS(dir), ".", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) != 4 {
		t.Fatalf("jumlah migrasi = %d, want 4", len(migs))
	}
	pool2, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool2, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, pool2, migs[:3]); err != nil {
		t.Fatal(err)
	}
	svc2 := &collections.Service{Pool: pool2}
	c, err := svc2.Get(ctx, "posts")
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := c.Field("cover"); !f.Public {
		t.Fatalf("metadata hasil migrasi kehilangan public: %+v", f)
	}
	for _, status := range []string{"pending", "attached"} {
		extra := ", NULL"
		if status == "attached" {
			extra = ", now()"
		}
		if _, err := pool2.Exec(ctx, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes,
				target_collection, target_field, is_public, status, attached_at)
			VALUES ('local', 'k/`+status+`', 'a.png', `+"'"+status+`.png', 'image/png', 1, 'posts', 'cover', true, $1`+extra+`)`, status); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool2.Exec(ctx, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes,
			target_collection, target_field, is_public) VALUES ('local', 'k/lain', 'b.png', 'lain.png', 'image/png', 1, 'posts', 'note', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, pool2, migs); err != nil {
		t.Fatal(err)
	}
	var cover, other int
	if err := pool2.QueryRow(ctx, `SELECT count(*) FILTER (WHERE target_field = 'cover' AND NOT is_public),
			count(*) FILTER (WHERE target_field = 'note' AND is_public) FROM _files`).Scan(&cover, &other); err != nil {
		t.Fatal(err)
	}
	if cover != 2 || other != 1 {
		t.Errorf("setelah migrasi: cover privat = %d (want 2), field lain tetap publik = %d (want 1)", cover, other)
	}
	if c, _ = svc2.Get(ctx, "posts"); c != nil {
		if f, _ := c.Field("cover"); f.Public {
			t.Errorf("public masih menyala setelah migrasi: %+v", f)
		}
	}
}
