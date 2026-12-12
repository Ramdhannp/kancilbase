package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

func pgSetup(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	return pool, ctx
}

// newPGFile membuat baris _files pending ber-driver tertentu dan mengembalikan id-nya.
func newPGFile(t *testing.T, pool *pgxpool.Pool, driver string) string {
	t.Helper()
	var id string
	var key any
	if driver != DriverPostgres {
		key = "k-" + t.Name() + "-" + driver
	}
	err := pool.QueryRow(context.Background(), `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes)
		VALUES ($1, $2, 'a.bin', 'a.bin', 'application/octet-stream', 0) RETURNING id`, driver, key).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func chunkCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM _file_chunks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPostgresDriver(t *testing.T) {
	pool, ctx := pgSetup(t)
	// Batas driver 2 MiB: berkas besar di bawah memakai ukuran yang lebih kecil dari itu.
	d := NewPostgres(pool, 2<<20)
	runConformance(t, target{
		name:     DriverPostgres,
		d:        d,
		newObj:   func(t *testing.T) Object { return Object{ID: newPGFile(t, pool, DriverPostgres)} },
		bigSize:  5*ChunkSize + 321,
		leftover: func(t *testing.T) int { return chunkCount(t, pool) },
	})

	t.Run("potongan berukuran tetap", func(t *testing.T) {
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		data := randBytes(t, 2*ChunkSize+9)
		if _, err := d.Put(ctx, obj, bytes.NewReader(data), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		rows, err := pool.Query(ctx, `SELECT chunk_index, octet_length(data) FROM _file_chunks WHERE file_id = $1 ORDER BY chunk_index`, obj.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got [][2]int
		for rows.Next() {
			var i, n int
			if err := rows.Scan(&i, &n); err != nil {
				t.Fatal(err)
			}
			got = append(got, [2]int{i, n})
		}
		want := [][2]int{{0, ChunkSize}, {1, ChunkSize}, {2, 9}}
		if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
			t.Fatalf("potongan: %v, seharusnya %v", got, want)
		}
	})

	t.Run("batas driver ikut berlaku walau pemanggil tanpa batas", func(t *testing.T) {
		before := chunkCount(t, pool)
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		_, err := d.Put(ctx, obj, bytes.NewReader(randBytes(t, 2<<20+1)), PutOptions{})
		var tl *TooLargeError
		if !errors.As(err, &tl) || tl.Limit != 2<<20 {
			t.Fatalf("seharusnya TooLargeError{2MiB}: %v", err)
		}
		if chunkCount(t, pool) != before {
			t.Fatal("potongan tersisa setelah ROLLBACK")
		}
	})

	t.Run("batas pemanggil yang lebih kecil menang", func(t *testing.T) {
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		_, err := d.Put(ctx, obj, bytes.NewReader(randBytes(t, 1000)), PutOptions{MaxBytes: 999})
		var tl *TooLargeError
		if !errors.As(err, &tl) || tl.Limit != 999 {
			t.Fatalf("seharusnya TooLargeError{999}: %v", err)
		}
	})

	t.Run("baris _files wajib sudah ada", func(t *testing.T) {
		_, err := d.Put(ctx, Object{ID: "00000000-0000-0000-0000-000000000000"}, bytes.NewReader([]byte("x")), PutOptions{})
		if err == nil {
			t.Fatal("seharusnya ditolak")
		}
	})

	t.Run("hanya untuk berkas ber-driver postgres", func(t *testing.T) {
		obj := Object{ID: newPGFile(t, pool, DriverLocal)}
		before := chunkCount(t, pool)
		if _, err := d.Put(ctx, obj, bytes.NewReader([]byte("x")), PutOptions{}); err == nil {
			t.Fatal("seharusnya ditolak trigger")
		}
		if chunkCount(t, pool) != before { // tidak ada sisa
			t.Fatal("potongan tersisa setelah penolakan trigger")
		}
	})

	t.Run("isi tidak bisa ditulis dua kali", func(t *testing.T) {
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		if _, err := d.Put(ctx, obj, bytes.NewReader([]byte("pertama")), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		before := chunkCount(t, pool)
		if _, err := d.Put(ctx, obj, bytes.NewReader([]byte("kedua")), PutOptions{}); !errors.Is(err, ErrExists) {
			t.Fatalf("seharusnya ErrExists: %v", err)
		}
		if chunkCount(t, pool) != before {
			t.Fatal("potongan berubah")
		}
	})

	t.Run("deteksi isi rusak", func(t *testing.T) {
		data := randBytes(t, 3*ChunkSize)
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		if _, err := d.Put(ctx, obj, bytes.NewReader(data), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		// Potongan tengah hilang.
		if _, err := pool.Exec(ctx, `DELETE FROM _file_chunks WHERE file_id = $1 AND chunk_index = 1`, obj.ID); err != nil {
			t.Fatal(err)
		}
		obj.Size = int64(len(data))
		rc, err := d.Open(ctx, obj)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(rc); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("potongan hilang: %v", err)
		}
		// Metadata mengaku lebih besar dari isi: potongan terakhir lebih pendek dari yang diharapkan.
		obj2 := Object{ID: newPGFile(t, pool, DriverPostgres)}
		if _, err := d.Put(ctx, obj2, bytes.NewReader(randBytes(t, ChunkSize+10)), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		obj2.Size = ChunkSize + 20
		rc2, err := d.Open(ctx, obj2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(rc2); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ukuran tidak cocok: %v", err)
		}
		// Metadata mengaku lebih kecil dari isi: potongan terakhir lebih panjang dari yang diharapkan.
		obj2.Size = ChunkSize + 5
		rc3, err := d.Open(ctx, obj2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(rc3); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("isi lebih panjang dari metadata: %v", err)
		}
	})

	t.Run("hapus baris _files membersihkan potongan", func(t *testing.T) {
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		if _, err := d.Put(ctx, obj, bytes.NewReader(randBytes(t, 1000)), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		before := chunkCount(t, pool)
		if _, err := pool.Exec(ctx, `DELETE FROM _files WHERE id = $1`, obj.ID); err != nil {
			t.Fatal(err)
		}
		if got := chunkCount(t, pool); got != before-1 {
			t.Fatalf("potongan: %d, seharusnya %d", got, before-1)
		}
	})

	t.Run("id kosong", func(t *testing.T) {
		if _, err := d.Put(ctx, Object{}, bytes.NewReader(nil), PutOptions{}); err == nil {
			t.Error("put")
		}
		if _, err := d.Open(ctx, Object{}); err == nil {
			t.Error("open")
		}
		if err := d.Delete(ctx, Object{}); err == nil {
			t.Error("delete")
		}
	})

	t.Run("batas bawaan", func(t *testing.T) {
		if got := NewPostgres(pool, 0).MaxSize(); got != DefaultPostgresMaxSize {
			t.Fatalf("bawaan: %d", got)
		}
	})
}

// ChunkSize dipakai Open untuk menghitung potongan dari posisi; mengubahnya merusak berkas yang sudah
// tersimpan, jadi perubahan harus disengaja (migrasi data) dan tes ini diperbarui bersamanya.
func TestChunkSizePinned(t *testing.T) {
	if ChunkSize != 256<<10 {
		t.Fatalf("ChunkSize = %d; berkas yang sudah tersimpan memakai 262144", ChunkSize)
	}
}
