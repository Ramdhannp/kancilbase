package collections_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func hasColumn(t *testing.T, pool *pgxpool.Pool, table, column string) bool {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`, table, column).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

// attachMulti membuat satu record di tabel dan memasang satu berkas attached di field berkas banyaknya.
func attachMulti(t *testing.T, pool *pgxpool.Pool, table, field string) (recordID, fileID string) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO `+schema.Ident(table)+` DEFAULT VALUES RETURNING id::text`).Scan(&recordID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes,
			target_collection, target_field, status, attached_at)
		VALUES ('local', 'k/'||gen_random_uuid(), 'a.png', 'a.png', 'image/png', 1, $1, $2, 'attached', now()) RETURNING id::text`, table, field).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _record_files (collection, record_id, field, file_id, position) VALUES ($1, $2::uuid, $3, $4::uuid, 0)`,
		table, recordID, field, fileID); err != nil {
		t.Fatal(err)
	}
	return recordID, fileID
}

// Field file dengan maxFiles > 1 tidak membuat kolom: DDL create/add/drop melewatinya, metadata
// (maxFiles) tetap tersimpan dan terbawa ke file migrasi, dan menjalankan migrasi di database lain
// menghasilkan skema yang sama.
func TestMultiFileFieldDDLAndMigration(t *testing.T) {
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

	if _, err := svc.Create(ctx, "album", "base", false); err != nil {
		t.Fatal(err)
	}
	res, err := svc.AddField(ctx, "album", schema.Field{Name: "fotos", Type: "file", MaxFiles: 4}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.SQL) != 0 {
		t.Errorf("SQL add field multi = %v, mau kosong", res.SQL)
	}
	if body := read(res.Migration); !strings.Contains(body, `"maxFiles":4`) || strings.Contains(body, "ADD COLUMN") {
		t.Errorf("migrasi add field multi:\n%s", body)
	}
	if hasColumn(t, pool, "album", "fotos") {
		t.Fatal("kolom fotos dibuat untuk field berkas banyak")
	}
	// maxFiles 1 dinormalkan ke bentuk tunggal; di luar 1–99 ditolak; field non-file membuangnya.
	if _, err := svc.AddField(ctx, "album", schema.Field{Name: "cover", Type: "file", MaxFiles: 1}, false); err != nil {
		t.Fatal(err)
	}
	if !hasColumn(t, pool, "album", "cover") {
		t.Fatal("field file tunggal harus punya kolom")
	}
	for _, bad := range []int{-1, 100} {
		if _, err := svc.AddField(ctx, "album", schema.Field{Name: "salah", Type: "file", MaxFiles: bad}, false); err == nil {
			t.Errorf("maxFiles %d diterima", bad)
		}
	}
	if _, err := svc.AddField(ctx, "album", schema.Field{Name: "judul", Type: "text", MaxFiles: 5}, false); err != nil {
		t.Fatal(err)
	}
	c, _ := svc.Get(ctx, "album")
	if f, _ := c.Field("cover"); f.MaxFiles != 0 || f.Multi() {
		t.Errorf("cover: %+v", f)
	}
	if f, _ := c.Field("judul"); f.MaxFiles != 0 {
		t.Errorf("judul membawa maxFiles: %+v", f)
	}

	// Ubah batas antar nilai > 1: hanya metadata, tanpa DDL, boleh walau ada data.
	rid, _ := attachMulti(t, pool, "album", "fotos")
	res, err = svc.UpdateField(ctx, "album", "fotos", schema.Field{Name: "fotos", Type: "file", MaxFiles: 6}, false)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(res.Migration); strings.Contains(body, "ALTER TABLE") || !strings.Contains(body, `"maxFiles":6`) {
		t.Errorf("migrasi ubah batas:\n%s", body)
	}

	// Rename mengikutkan _record_files dan _files.
	if _, err := svc.UpdateField(ctx, "album", "fotos", schema.Field{Name: "galeri", Type: "file", MaxFiles: 6}, false); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _record_files WHERE collection = 'album' AND field = 'galeri' AND record_id = $1::uuid`, rid).Scan(&n); err != nil || n != 1 {
		t.Fatalf("_record_files setelah rename: n=%d err=%v", n, err)
	}

	// Menghapus field: daftar dibuang, berkasnya pending_delete, tanpa DROP COLUMN.
	res, err = svc.DeleteField(ctx, "album", "galeri", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.SQL) != 0 {
		t.Errorf("SQL drop field multi = %v", res.SQL)
	}
	var left, pend int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM _record_files WHERE collection = 'album'),
		(SELECT count(*) FROM _files WHERE target_collection = 'album' AND status = 'pending_delete')`).Scan(&left, &pend); err != nil {
		t.Fatal(err)
	}
	if left != 0 || pend != 1 {
		t.Errorf("setelah hapus field: _record_files=%d pending_delete=%d", left, pend)
	}
	// Tambahkan lagi supaya migrasi akhir masih memuat field multi.
	if _, err := svc.AddField(ctx, "album", schema.Field{Name: "fotos2", Type: "file", MaxFiles: 2}, false); err != nil {
		t.Fatal(err)
	}

	// Database kedua: jalankan semua migrasi → tabel tanpa kolom berkas banyak, metadata membawa maxFiles.
	migs, err := migrate.FromFS(os.DirFS(dir), ".", "")
	if err != nil {
		t.Fatal(err)
	}
	pool2, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool2, migrate.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, pool2, migs); err != nil {
		t.Fatal(err)
	}
	if hasColumn(t, pool2, "album", "fotos2") || hasColumn(t, pool2, "album", "galeri") || !hasColumn(t, pool2, "album", "cover") {
		t.Error("skema hasil migrasi tidak sama dengan database asal")
	}
	c2, err := (&collections.Service{Pool: pool2}).Get(ctx, "album")
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := c2.Field("fotos2"); !ok || f.MaxFiles != 2 || !f.Multi() {
		t.Errorf("metadata hasil migrasi: %+v", f)
	}
}

// Perpindahan satu berkas ↔ banyak berkas: ditolak bila ada data (pesan jelas), selain itu hanya
// menambah atau membuang kolom kosong.
func TestFileFieldModeChange(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	if _, err := svc.Create(ctx, "album", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "album", schema.Field{Name: "satu", Type: "file"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "album", schema.Field{Name: "banyak", Type: "file", MaxFiles: 3}, false); err != nil {
		t.Fatal(err)
	}

	// Tanpa data: tunggal → banyak membuang kolom, banyak → tunggal menambahnya lagi.
	res, err := svc.UpdateField(ctx, "album", "satu", schema.Field{Name: "satu", Type: "file", MaxFiles: 2}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.SQL) != 1 || !strings.Contains(res.SQL[0], "DROP COLUMN") || hasColumn(t, pool, "album", "satu") {
		t.Fatalf("tunggal→banyak: sql=%v kolom=%v", res.SQL, hasColumn(t, pool, "album", "satu"))
	}
	res, err = svc.UpdateField(ctx, "album", "satu", schema.Field{Name: "satu", Type: "file", MaxFiles: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.SQL) != 1 || !strings.Contains(res.SQL[0], "ADD COLUMN") || !hasColumn(t, pool, "album", "satu") {
		t.Fatalf("banyak→tunggal: sql=%v", res.SQL)
	}

	// Banyak → tunggal dengan data di _record_files.
	attachMulti(t, pool, "album", "banyak")
	_, err = svc.UpdateField(ctx, "album", "banyak", schema.Field{Name: "banyak", Type: "file", MaxFiles: 1}, false)
	var ve *schema.ValidationError
	if !errors.As(err, &ve) || ve.Field != "maxFiles" || !strings.Contains(ve.Message, "1 record") {
		t.Fatalf("banyak→tunggal dengan data: %v", err)
	}
	if hasColumn(t, pool, "album", "banyak") {
		t.Fatal("kolom dibuat walau perubahan ditolak")
	}

	// Tunggal → banyak dengan data di kolom.
	if _, err := pool.Exec(ctx, `INSERT INTO album (satu) VALUES (gen_random_uuid()::text)`); err != nil {
		t.Fatal(err)
	}
	_, err = svc.UpdateField(ctx, "album", "satu", schema.Field{Name: "satu", Type: "file", MaxFiles: 5}, false)
	if !errors.As(err, &ve) || ve.Field != "maxFiles" {
		t.Fatalf("tunggal→banyak dengan data: %v", err)
	}
	if !hasColumn(t, pool, "album", "satu") {
		t.Fatal("kolom hilang walau perubahan ditolak")
	}
}
