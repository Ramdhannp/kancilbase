package files_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/files"
)

const rec1 = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

func uploadN(t *testing.T, svc *files.Service, up files.Uploader, n int) []string {
	t.Helper()
	var ids []string
	for range n {
		f, err := svc.Upload(context.Background(), params(up), bytes.NewReader(png))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
	}
	return ids
}

func inTx(t *testing.T, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return pgx.BeginFunc(context.Background(), pool, fn)
}

func link(up files.Uploader, max int) files.Link {
	return files.Link{Collection: "products", Field: "foto", RecordID: rec1, Max: max, Actor: up}
}

func status(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM _files WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func listed(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	var out []string
	err := inTx(t, pool, func(tx pgx.Tx) error {
		var err error
		out, err = files.Current(context.Background(), tx, link(files.Uploader{}, 5))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func linkCode(err error) string {
	var le *files.LinkError
	if errors.As(err, &le) {
		return le.Code
	}
	return ""
}

func TestSyncListKeepsOrderAndReleasesRemoved(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	ids := uploadN(t, svc, user, 4) // a b c d
	a, b, c, d := ids[0], ids[1], ids[2], ids[3]

	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, link(user, 3), nil, []string{a, b, c}) }); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, pool); !slices.Equal(got, []string{a, b, c}) {
		t.Fatalf("urutan awal: %v", got)
	}
	for _, id := range []string{a, b, c} {
		if status(t, pool, id) != "attached" {
			t.Fatalf("%s: %s", id, status(t, pool, id))
		}
	}

	// [a b c] → [c a d]: b dilepas, d dipasang, urutan mengikuti daftar baru.
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, link(user, 3), nil, []string{c, a, d}) }); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, pool); !slices.Equal(got, []string{c, a, d}) {
		t.Fatalf("urutan setelah ganti: %v", got)
	}
	if status(t, pool, b) != "pending_delete" || status(t, pool, d) != "attached" || status(t, pool, a) != "attached" {
		t.Fatalf("status: b=%s a=%s d=%s", status(t, pool, b), status(t, pool, a), status(t, pool, d))
	}

	// Kosongkan.
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, link(user, 3), nil, nil) }); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, pool); len(got) != 0 {
		t.Fatalf("setelah dikosongkan: %v", got)
	}
	for _, id := range []string{a, b, c, d} {
		if status(t, pool, id) != "pending_delete" {
			t.Fatalf("%s: %s", id, status(t, pool, id))
		}
	}
}

func TestSyncListLimits(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	ids := uploadN(t, svc, user, 3)

	cases := []struct {
		name string
		max  int
		next []string
		code string
	}{
		{"melebihi maxFiles", 2, ids, files.LinkTooMany},
		{"duplikat", 3, []string{ids[0], ids[0]}, files.LinkDuplicate},
		{"bukan uuid", 3, []string{"abc"}, files.LinkInvalidID},
		{"tidak ada", 3, []string{"99999999-9999-4999-8999-999999999999"}, files.LinkNotFound},
	}
	for _, tc := range cases {
		err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, link(user, tc.max), nil, tc.next) })
		if linkCode(err) != tc.code {
			t.Errorf("%s: %v (kode %q), mau %q", tc.name, err, linkCode(err), tc.code)
		}
	}
	// Tidak ada yang berubah setelah semua penolakan.
	for _, id := range ids {
		if status(t, pool, id) != "pending" {
			t.Fatalf("%s: %s", id, status(t, pool, id))
		}
	}
	if len(listed(t, pool)) != 0 {
		t.Fatal("_record_files tidak kosong")
	}
}

// Satu berkas gagal di tengah daftar: seluruh transaksi (termasuk berkas valid sebelumnya) dibatalkan.
func TestSyncListIsAllOrNothing(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	mine := uploadN(t, svc, user, 2)
	theirs := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid2}, 1)

	err := inTx(t, pool, func(tx pgx.Tx) error {
		return svc.Sync(ctx, tx, link(user, 5), nil, []string{mine[0], theirs[0], mine[1]})
	})
	if linkCode(err) != files.LinkNotFound {
		t.Fatalf("berkas orang lain: %v", err)
	}
	for _, id := range append(mine, theirs...) {
		if status(t, pool, id) != "pending" {
			t.Fatalf("%s: %s", id, status(t, pool, id))
		}
	}
	if len(listed(t, pool)) != 0 {
		t.Fatal("_record_files terisi walau gagal")
	}
}

func TestReleaseRecordCoversListAndColumn(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	ids := uploadN(t, svc, user, 3)
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, link(user, 5), nil, ids[:2]) }); err != nil {
		t.Fatal(err)
	}
	single := files.Link{Collection: "products", Field: "cover", RecordID: rec1, Max: 1, Actor: user}
	f3, err := svc.Upload(ctx, files.UploadParams{Collection: "products", Field: "cover", Uploader: user, OriginalName: "c.png", MaxBytes: 1 << 20}, bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, single, nil, []string{f3.ID}) }); err != nil {
		t.Fatal(err)
	}

	// Record lain dengan berkas sendiri tidak ikut terlepas.
	other := files.Link{Collection: "products", Field: "foto", RecordID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", Max: 5, Actor: user}
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, other, nil, ids[2:]) }); err != nil {
		t.Fatal(err)
	}

	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.ReleaseRecord(ctx, tx, "products", rec1, []string{f3.ID}) }); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ids[0], ids[1], f3.ID} {
		if status(t, pool, id) != "pending_delete" {
			t.Fatalf("%s: %s", id, status(t, pool, id))
		}
	}
	if status(t, pool, ids[2]) != "attached" {
		t.Fatalf("berkas record lain: %s", status(t, pool, ids[2]))
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _record_files WHERE record_id = $1`, rec1).Scan(&n)
	if n != 0 {
		t.Fatalf("_record_files record yang dihapus: %d", n)
	}
	// Idempoten: melepas lagi tidak error dan tidak mengubah delete_requested_at.
	if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.ReleaseRecord(ctx, tx, "products", rec1, nil) }); err != nil {
		t.Fatal(err)
	}
}

func TestParseID(t *testing.T) {
	good := "ABCDEF01-2345-4678-89AB-CDEF01234567"
	if id, ok := files.ParseID(good); !ok || id != "abcdef01-2345-4678-89ab-cdef01234567" {
		t.Fatalf("%q %v", id, ok)
	}
	for _, bad := range []string{"", "x", good + "0", "ABCDEF01_2345-4678-89AB-CDEF01234567", "ABCDEF01-2345-4678-89AB-CDEF0123456g", " " + good[1:]} {
		if _, ok := files.ParseID(bad); ok {
			t.Errorf("%q seharusnya ditolak", bad)
		}
	}
}
