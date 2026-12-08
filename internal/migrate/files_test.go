package migrate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

func filesDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	return ctx, pool
}

const insertFile = `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes%s)
	VALUES (%s)`

func fileSQL(extraCols, extraVals string, base ...string) string {
	vals := `'local', 'ab/cd.jpg', 'foto.jpg', 'cd.jpg', 'image/jpeg', 10`
	if len(base) > 0 {
		vals = base[0]
	}
	cols, v := "", vals
	if extraCols != "" {
		cols, v = ", "+extraCols, vals+", "+extraVals
	}
	return strings.Replace(strings.Replace(insertFile, "%s", cols, 1), "%s", v, 1)
}

func TestFilesTablesExistWithDefaults(t *testing.T) {
	ctx, pool := filesDB(t)
	for _, table := range []string{"_files", "_file_chunks", "_record_files"} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil || !exists {
			t.Errorf("tabel %s tidak ada (err=%v)", table, err)
		}
	}
	// Idempoten: migrasi kedua tidak menjalankan apa pun.
	if ran, err := migrate.Up(ctx, pool, migrate.System()); err != nil || len(ran) != 0 {
		t.Fatalf("up kedua: ran=%v err=%v", ran, err)
	}

	var status string
	var public bool
	var id string
	err := pool.QueryRow(ctx, fileSQL("", "")+` RETURNING id, status, is_public`).Scan(&id, &status, &public)
	if err != nil {
		t.Fatal(err)
	}
	if status != "pending" || public || id == "" {
		t.Fatalf("default: status=%q public=%v id=%q", status, public, id)
	}
	var created bool
	if err := pool.QueryRow(ctx, `SELECT created_at IS NOT NULL FROM _files WHERE id = $1`, id).Scan(&created); err != nil || !created {
		t.Fatalf("created_at default: %v %v", created, err)
	}

	// Tiga indeks pembersihan/pengunggah dari PRD ada.
	for _, idx := range []string{"_files_status_created_idx", "_files_status_delete_idx", "_files_uploaded_by_idx", "_record_files_file_idx"} {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, idx).Scan(&ok); err != nil || !ok {
			t.Errorf("indeks %s tidak ada", idx)
		}
	}
}

func TestFilesConstraints(t *testing.T) {
	ctx, pool := filesDB(t)
	good := `'local', 'ab/cd.jpg', 'foto.jpg', 'cd.jpg', 'image/jpeg', 10`
	long := strings.Repeat("a", 256)
	hex := strings.Repeat("0", 64)
	cases := []struct {
		name string
		sql  string
		ok   bool
	}{
		{"local dengan key", fileSQL("", ""), true},
		{"s3 dengan key", fileSQL("", "", `'s3', 'bucket/a.jpg', 'a.jpg', 'a.jpg', 'image/jpeg', 1`), true},
		{"postgres tanpa key", fileSQL("", "", `'postgres', NULL, 'a.pdf', 'a.pdf', 'application/pdf', 0`), true},
		{"postgres dengan key", fileSQL("", "", `'postgres', 'x', 'a.pdf', 'a.pdf', 'application/pdf', 1`), false},
		{"local tanpa key", fileSQL("", "", `'local', NULL, 'a.pdf', 'a.pdf', 'application/pdf', 1`), false},
		{"key kosong", fileSQL("", "", `'local', '', 'a.pdf', 'a.pdf', 'application/pdf', 1`), false},
		{"driver tidak dikenal", fileSQL("", "", `'ftp', 'k', 'a', 'a', 'image/jpeg', 1`), false},
		{"ukuran negatif", fileSQL("", "", `'local', 'k1', 'a', 'a', 'image/jpeg', -1`), false},
		{"nama asli kosong", fileSQL("", "", `'local', 'k2', '', 'a', 'image/jpeg', 1`), false},
		{"nama asli 256 karakter", fileSQL("", "", `'local', 'k3', '`+long+`', 'a', 'image/jpeg', 1`), false},
		{"mime kosong", fileSQL("", "", `'local', 'k4', 'a', 'a', '', 1`), false},
		{"checksum valid", fileSQL("checksum_sha256", `'`+hex+`'`, `'local', 'k5', 'a', 'a', 'image/jpeg', 1`), true},
		{"checksum huruf besar", fileSQL("checksum_sha256", `'`+strings.ToUpper(strings.Repeat("a", 64))+`'`, `'local', 'k6', 'a', 'a', 'image/jpeg', 1`), false},
		{"checksum pendek", fileSQL("checksum_sha256", `'abc'`, `'local', 'k7', 'a', 'a', 'image/jpeg', 1`), false},
		{"tujuan lengkap", fileSQL("target_collection, target_field", `'posts', 'foto'`, `'local', 'k8', 'a', 'a', 'image/jpeg', 1`), true},
		{"tujuan hanya collection", fileSQL("target_collection", `'posts'`, `'local', 'k9', 'a', 'a', 'image/jpeg', 1`), false},
		{"pengunggah lengkap", fileSQL("uploaded_by_collection, uploaded_by_id", `'users', gen_random_uuid()`, `'local', 'k10', 'a', 'a', 'image/jpeg', 1`), true},
		{"pengunggah tanpa id", fileSQL("uploaded_by_collection", `'users'`, `'local', 'k11', 'a', 'a', 'image/jpeg', 1`), false},
		{"key sama di driver sama", fileSQL("", "", good), false},
		{"key sama di driver lain", fileSQL("", "", `'s3', 'ab/cd.jpg', 'a', 'a', 'image/jpeg', 1`), true},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql)
		if c.ok && err != nil {
			t.Errorf("%s: seharusnya lolos: %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: seharusnya ditolak", c.name)
		}
	}
}

func TestFilesStatusTimestamps(t *testing.T) {
	ctx, pool := filesDB(t)
	var id string
	if err := pool.QueryRow(ctx, fileSQL("", "")+` RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		sql  string
		ok   bool
	}{
		{"attached tanpa attached_at", `UPDATE _files SET status = 'attached' WHERE id = $1`, false},
		{"pending dengan attached_at", `UPDATE _files SET attached_at = now() WHERE id = $1`, false},
		{"status tidak dikenal", `UPDATE _files SET status = 'hilang' WHERE id = $1`, false},
		{"pending → attached", `UPDATE _files SET status = 'attached', attached_at = now() WHERE id = $1`, true},
		{"attached dengan delete_requested_at", `UPDATE _files SET delete_requested_at = now() WHERE id = $1`, false},
		{"attached → pending_delete (attached_at tetap)", `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = $1`, true},
		{"deleted tanpa deleted_at", `UPDATE _files SET status = 'deleted' WHERE id = $1`, false},
		{"pending_delete → deleted", `UPDATE _files SET status = 'deleted', deleted_at = now() WHERE id = $1`, true},
		{"deleted tanpa delete_requested_at", `UPDATE _files SET delete_requested_at = NULL WHERE id = $1`, false},
	}
	for _, s := range steps {
		_, err := pool.Exec(ctx, s.sql, id)
		if s.ok && err != nil {
			t.Errorf("%s: seharusnya lolos: %v", s.name, err)
		}
		if !s.ok && err == nil {
			t.Errorf("%s: seharusnya ditolak", s.name)
		}
	}

	// Pending kedaluwarsa tanpa pernah dipasang: langsung diminta dihapus.
	var orphan string
	if err := pool.QueryRow(ctx, fileSQL("", "", `'local', 'yatim', 'a', 'a', 'image/jpeg', 1`)+` RETURNING id`).Scan(&orphan); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = $1`, orphan); err != nil {
		t.Errorf("pending → pending_delete: %v", err)
	}
}

func TestFileChunks(t *testing.T) {
	ctx, pool := filesDB(t)
	var pgFile, localFile string
	if err := pool.QueryRow(ctx, fileSQL("", "", `'postgres', NULL, 'a.bin', 'a.bin', 'application/octet-stream', 6`)+` RETURNING id`).Scan(&pgFile); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, fileSQL("", "")+` RETURNING id`).Scan(&localFile); err != nil {
		t.Fatal(err)
	}
	ins := `INSERT INTO _file_chunks (file_id, chunk_index, data) VALUES ($1, $2, $3)`
	for i, d := range [][]byte{[]byte("abc"), []byte("def")} {
		if _, err := pool.Exec(ctx, ins, pgFile, i, d); err != nil {
			t.Fatalf("potongan %d: %v", i, err)
		}
	}
	for _, c := range []struct {
		name string
		file string
		idx  int
		data []byte
	}{
		{"indeks ganda", pgFile, 1, []byte("x")},
		{"indeks negatif", pgFile, -1, []byte("x")},
		{"data kosong", pgFile, 5, []byte{}},
		{"berkas ber-driver local", localFile, 0, []byte("x")},
	} {
		if _, err := pool.Exec(ctx, ins, c.file, c.idx, c.data); err == nil {
			t.Errorf("%s: seharusnya ditolak", c.name)
		}
	}
	if _, err := pool.Exec(ctx, ins, "00000000-0000-0000-0000-000000000000", 0, []byte("x")); err == nil {
		t.Error("berkas tidak ada: seharusnya ditolak")
	}
	// Memindahkan potongan ke berkas local juga ditolak.
	if _, err := pool.Exec(ctx, `UPDATE _file_chunks SET file_id = $1 WHERE file_id = $2 AND chunk_index = 0`, localFile, pgFile); err == nil {
		t.Error("update file_id ke berkas local: seharusnya ditolak")
	}

	// Menghapus baris _files ikut menghapus potongannya.
	if _, err := pool.Exec(ctx, `DELETE FROM _files WHERE id = $1`, pgFile); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _file_chunks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("potongan tersisa: %d (%v)", n, err)
	}
}

func TestRecordFiles(t *testing.T) {
	ctx, pool := filesDB(t)
	var f1, f2, f3 string
	for i, dst := range []*string{&f1, &f2, &f3} {
		sql := fileSQL("", "", `'local', 'rf`+string(rune('a'+i))+`', 'a', 'a', 'image/jpeg', 1`) + ` RETURNING id`
		if err := pool.QueryRow(ctx, sql).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	rec := "11111111-1111-1111-1111-111111111111"
	ins := `INSERT INTO _record_files (collection, record_id, field, file_id, position) VALUES ($1, $2, $3, $4, $5)`
	if _, err := pool.Exec(ctx, ins, "posts", rec, "galeri", f1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, ins, "posts", rec, "galeri", f2, 1); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []any
	}{
		{"berkas sama dua kali di field yang sama", []any{"posts", rec, "galeri", f1, 2}},
		// f3 belum ada di field ini, jadi hanya keunikan posisi yang bisa menolaknya.
		{"posisi sama untuk berkas lain", []any{"posts", rec, "galeri", f3, 0}},
		{"posisi negatif", []any{"posts", rec, "lain", f1, -1}},
		{"collection kosong", []any{"", rec, "galeri", f1, 5}},
		{"field kosong", []any{"posts", rec, "", f1, 5}},
		{"berkas tidak ada", []any{"posts", rec, "galeri", "00000000-0000-0000-0000-000000000000", 5}},
	} {
		if _, err := pool.Exec(ctx, ins, c.args...); err == nil {
			t.Errorf("%s: seharusnya ditolak", c.name)
		}
	}
	// Berkas yang sama boleh dipakai di record/field lain.
	if _, err := pool.Exec(ctx, ins, "posts", "22222222-2222-2222-2222-222222222222", "galeri", f1, 0); err != nil {
		t.Errorf("berkas dipakai di record lain: %v", err)
	}
	// ON DELETE RESTRICT: berkas yang masih tertaut tidak bisa dihapus.
	if _, err := pool.Exec(ctx, `DELETE FROM _files WHERE id = $1`, f1); err == nil {
		t.Error("menghapus berkas yang masih tertaut: seharusnya ditolak")
	}
	// Setelah penautan dihapus (record dihapus), berkas bisa dibersihkan.
	if _, err := pool.Exec(ctx, `DELETE FROM _record_files WHERE file_id = $1`, f1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM _files WHERE id = $1`, f1); err != nil {
		t.Errorf("menghapus berkas yatim: %v", err)
	}
}

// 0012: indeks untuk penandaan per tujuan dan purge baris deleted; parsial agar kecil dan idempoten.
func TestFilesLifecycleIndexes(t *testing.T) {
	ctx, pool := filesDB(t)
	want := map[string][]string{
		"_files_target_idx":     {"target_collection", "target_field", "'pending'", "'attached'"},
		"_files_deleted_at_idx": {"deleted_at", "'deleted'"},
	}
	for name, parts := range want {
		var def string
		if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE tablename = '_files' AND indexname = $1`, name).Scan(&def); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, p := range parts {
			if !strings.Contains(def, p) {
				t.Errorf("%s tidak memuat %s: %s", name, p, def)
			}
		}
	}
	// Menjalankan ulang tidak mengubah apa pun.
	if res, err := migrate.Up(ctx, pool, migrate.System()); err != nil || len(res) != 0 {
		t.Fatalf("ulang: %v %+v", err, res)
	}
}
