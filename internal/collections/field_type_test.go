package collections_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func newFieldTypeSvc(t *testing.T) (*collections.Service, context.Context, func(string, ...any)) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return svc, ctx, exec
}

func TestUpdateFieldChangesType(t *testing.T) {
	svc, ctx, exec := newFieldTypeSvc(t)
	for _, f := range []schema.Field{{Name: "views", Type: "text"}, {Name: "status", Type: "text"}, {Name: "flag", Type: "bool"}} {
		if _, err := svc.AddField(ctx, "posts", f, false); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO posts (views, status, flag) VALUES (' 12 ', 'draft', true), ('3.5', 'published', false), (NULL, NULL, false)`)

	// Ubah tipe mengonversi data, jadi butuh konfirmasi nama collection seperti perubahan berisiko lain.
	var need *collections.ConfirmationRequiredError
	if _, err := svc.UpdateField(ctx, "posts", "views", schema.Field{Name: "views", Type: "number"}, false); !errors.As(err, &need) {
		t.Fatalf("tanpa konfirmasi: %v", err)
	}
	ctx = collections.WithConfirmation(ctx, "posts")

	// text → number: nilai dikonversi, kosong tetap NULL.
	res, err := svc.UpdateField(ctx, "posts", "views", schema.Field{Name: "views", Type: "number"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := res.Collection.Field("views"); f.Type != "number" {
		t.Fatalf("metadata tidak ikut berubah: %+v", f)
	}
	var sum float64
	if err := svc.Pool.QueryRow(ctx, `SELECT sum(views) FROM posts`).Scan(&sum); err != nil || sum != 15.5 {
		t.Fatalf("sum = %v, %v", sum, err)
	}

	// text → select dengan semua nilai ada di pilihan.
	if _, err := svc.UpdateField(ctx, "posts", "status", schema.Field{Name: "status", Type: "select", Options: []string{"draft", "published"}}, false); err != nil {
		t.Fatal(err)
	}

	// bool → number: true/false menjadi 1/0, kolom tidak lagi NOT NULL.
	if _, err := svc.UpdateField(ctx, "posts", "flag", schema.Field{Name: "flag", Type: "number"}, false); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO posts (flag) VALUES (NULL)`)
	var ones int
	_ = svc.Pool.QueryRow(ctx, `SELECT count(*) FROM posts WHERE flag = 1`).Scan(&ones)
	if ones != 1 {
		t.Fatalf("flag = 1 count %d", ones)
	}
}

func TestUpdateFieldTypeBlockedByData(t *testing.T) {
	svc, ctx, exec := newFieldTypeSvc(t)
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "views", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "when", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO posts (views, "when") VALUES ('10', '2026-01-02'), ('banyak', 'besok'), ('', NULL)`)

	var ve *schema.ValidationError
	_, err := svc.UpdateField(ctx, "posts", "views", schema.Field{Name: "views", Type: "number"}, false)
	if !errors.As(err, &ve) || ve.Field != "type" || !strings.Contains(ve.Message, "1 record") || !strings.Contains(ve.Message, "“banyak”") {
		t.Fatalf("number: %v", err)
	}
	_, err = svc.UpdateField(ctx, "posts", "when", schema.Field{Name: "when", Type: "date"}, false)
	if !errors.As(err, &ve) || !strings.Contains(ve.Message, "“besok”") {
		t.Fatalf("date: %v", err)
	}
	_, err = svc.UpdateField(ctx, "posts", "views", schema.Field{Name: "views", Type: "select", Options: []string{"10"}}, false)
	if !errors.As(err, &ve) || !strings.Contains(ve.Message, "tidak ada di daftar pilihan") {
		t.Fatalf("select: %v", err)
	}
	// Tipe yang tidak kompatibel ditolak sebelum menyentuh data.
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "at", Type: "date"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.UpdateField(ctx, "posts", "at", schema.Field{Name: "at", Type: "number"}, false); !errors.As(err, &ve) {
		t.Fatalf("date→number: %v", err)
	}

	// Kolom tetap text: tidak ada perubahan setengah jalan.
	var typ string
	_ = svc.Pool.QueryRow(ctx, `SELECT data_type FROM information_schema.columns WHERE table_name = 'posts' AND column_name = 'views'`).Scan(&typ)
	if typ != "text" {
		t.Fatalf("kolom views berubah jadi %s", typ)
	}
}

func TestCollectionMetadataShapeEnforced(t *testing.T) {
	svc, ctx, _ := newFieldTypeSvc(t)
	bad := []struct{ name, set string }{
		{"fields bukan array", `fields = '{}'`},
		{"field tanpa type", `fields = '[{"name":"id"}]'`},
		{"tipe tak dikenal", `fields = '[{"name":"id","type":"uuid"}]'`},
		{"nama dobel", `fields = '[{"name":"a","type":"text"},{"name":"a","type":"number"}]'`},
		{"required bukan boolean", `fields = '[{"name":"a","type":"text","required":"ya"}]'`},
		{"relation tanpa tujuan", `fields = '[{"name":"a","type":"relation"}]'`},
		{"indexes berisi angka", `indexes = '[1]'`},
		{"nama awalan _ bukan sistem", `name = '_rahasia'`},
	}
	for _, b := range bad {
		if _, err := svc.Pool.Exec(ctx, `UPDATE _collections SET `+b.set+` WHERE name = 'posts'`); err == nil || !strings.Contains(err.Error(), "violates check constraint") {
			t.Errorf("%s: diterima (%v)", b.name, err)
		}
	}
	if _, err := svc.Pool.Exec(ctx, `UPDATE _collections SET indexes = '["CREATE INDEX x ON posts (id)"]' WHERE name = 'posts'`); err != nil {
		t.Errorf("indexes string ditolak: %v", err)
	}
}

func TestUpdateFieldSelectOptionsKeepData(t *testing.T) {
	svc, ctx, exec := newFieldTypeSvc(t)
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "status", Type: "select", Options: []string{"draft", "published", "archived"}}, false); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO posts (status) VALUES ('draft'), ('archived'), (NULL)`)

	var ve *schema.ValidationError
	_, err := svc.UpdateField(ctx, "posts", "status", schema.Field{Name: "status", Type: "select", Options: []string{"draft", "published"}}, false)
	if !errors.As(err, &ve) || ve.Field != "options" || !strings.Contains(ve.Message, "“archived”") {
		t.Fatalf("hapus pilihan terpakai: %v", err)
	}
	// Menghapus pilihan yang tidak dipakai dan menambah pilihan baru tetap boleh.
	if _, err := svc.UpdateField(ctx, "posts", "status", schema.Field{Name: "status", Type: "select", Options: []string{"draft", "archived", "review"}}, false); err != nil {
		t.Fatalf("pilihan tidak terpakai: %v", err)
	}
}
