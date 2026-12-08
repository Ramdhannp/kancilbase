package files_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/storage"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const (
	uid1 = "11111111-1111-4111-8111-111111111111"
	uid2 = "22222222-2222-4222-8222-222222222222"
)

var png = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00"), bytes.Repeat([]byte{1}, 100)...)

func newService(t *testing.T, quota int) (*files.Service, *pgxpool.Pool) {
	t.Helper()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(context.Background(), pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := storage.NewManager(storage.DriverLocal, local, storage.NewPostgres(pool, 0))
	if err != nil {
		t.Fatal(err)
	}
	return &files.Service{Pool: pool, Storage: mgr, PendingQuota: quota}, pool
}

func params(up files.Uploader) files.UploadParams {
	return files.UploadParams{Collection: "products", Field: "foto", Uploader: up, OriginalName: "a.png", MaxBytes: 1 << 20}
}

func count(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM _files`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUploadQuotaPerUploader(t *testing.T) {
	svc, pool := newService(t, 2)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}

	for i := range 2 {
		if _, err := svc.Upload(ctx, params(user), bytes.NewReader(png)); err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	var q *files.QuotaError
	if _, err := svc.Upload(ctx, params(user), bytes.NewReader(png)); !errors.As(err, &q) || q.Limit != 2 || q.Pending != 2 {
		t.Fatalf("melewati kuota: %v", err)
	}
	if count(t, pool) != 2 {
		t.Fatalf("baris setelah penolakan kuota: %d", count(t, pool))
	}
	// Kuota dihitung per (collection, id): pengguna lain dan collection auth lain terpisah.
	if _, err := svc.Upload(ctx, params(files.Uploader{Collection: "users", ID: uid2}), bytes.NewReader(png)); err != nil {
		t.Fatalf("pengguna lain: %v", err)
	}
	if _, err := svc.Upload(ctx, params(files.Uploader{Collection: "admins", ID: uid1}), bytes.NewReader(png)); err != nil {
		t.Fatalf("collection auth lain dengan id sama: %v", err)
	}
	// Superuser (walau punya id) dan pengunggah tanpa id tidak terkena kuota.
	for i := range 4 {
		if _, err := svc.Upload(ctx, params(files.Uploader{Collection: "_superusers", ID: uid1, Superuser: true}), bytes.NewReader(png)); err != nil {
			t.Fatalf("superuser %d: %v", i, err)
		}
		if _, err := svc.Upload(ctx, params(files.Uploader{Superuser: true}), bytes.NewReader(png)); err != nil {
			t.Fatalf("superuser tanpa id %d: %v", i, err)
		}
	}
	// Kuota negatif = tanpa batas.
	svc.PendingQuota = -1
	for i := range 4 {
		if _, err := svc.Upload(ctx, params(user), bytes.NewReader(png)); err != nil {
			t.Fatalf("tanpa kuota %d: %v", i, err)
		}
	}
}

func TestUploadRejectsWithoutLeavingRows(t *testing.T) {
	svc, pool := newService(t, 5)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}

	if _, err := svc.Upload(ctx, params(user), bytes.NewReader(nil)); !errors.Is(err, files.ErrEmpty) {
		t.Fatalf("kosong: %v", err)
	}
	p := params(user)
	p.AllowedMime = []string{"application/pdf"}
	var me *files.MimeError
	if _, err := svc.Upload(ctx, p, bytes.NewReader(png)); !errors.As(err, &me) || me.Detected != "image/png" {
		t.Fatalf("jenis tidak diizinkan: %v", err)
	}
	p = params(user)
	p.MaxBytes = 50
	if _, err := svc.Upload(ctx, p, bytes.NewReader(png)); !errors.Is(err, storage.ErrTooLarge) {
		t.Fatalf("terlalu besar: %v", err)
	}
	if n := count(t, pool); n != 0 {
		t.Fatalf("baris tersisa: %d", n)
	}
	// Pengunggah tak dikenal dicatat tanpa pengunggah (kedua kolom NULL, sesuai constraint).
	f, err := svc.Upload(ctx, params(files.Uploader{}), bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	var coll, id *string
	if err := pool.QueryRow(ctx, `SELECT uploaded_by_collection, uploaded_by_id::text FROM _files WHERE id = $1`, f.ID).Scan(&coll, &id); err != nil {
		t.Fatal(err)
	}
	if coll != nil || id != nil {
		t.Fatalf("pengunggah: %v %v", coll, id)
	}
}

func TestUploadNotConfigured(t *testing.T) {
	if _, err := (&files.Service{}).Upload(context.Background(), params(files.Uploader{}), bytes.NewReader(png)); !errors.Is(err, files.ErrNotConfigured) {
		t.Fatalf("tanpa penyimpanan: %v", err)
	}
}
