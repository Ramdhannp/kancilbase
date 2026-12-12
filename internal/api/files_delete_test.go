package api_test

import (
	"context"
	"strings"
	"testing"
)

func (e *filesEnv) deleteFile(id string, hdr map[string]string) int {
	e.t.Helper()
	return e.get("DELETE", "/api/files/"+id, hdr).code
}

// Berkas pending: hanya pengunggah atau superuser; yang lain 404, anonim 401. Isi fisik hilang setelah
// pembersih berjalan, dan menghapus ulang 404.
func TestDeletePendingFile(t *testing.T) {
	e := newServeEnv(t)
	id := e.uploadAs(asUser(userA))
	keep := e.uploadAs(asUser(userA))

	if code := e.deleteFile(id, nil); code != 401 {
		t.Fatalf("anonim: %d", code)
	}
	if code := e.deleteFile(id, asUser(userB)); code != 404 {
		t.Fatalf("pengguna lain: %d", code)
	}
	e.wantState(id, "pending")
	if code := e.deleteFile("bukan-uuid", asUser(userA)); code != 404 {
		t.Fatalf("id ngawur: %d", code)
	}
	if code := e.deleteFile("99999999-9999-4999-8999-999999999999", asUser(userA)); code != 404 {
		t.Fatalf("tidak ada: %d", code)
	}

	if code := e.deleteFile(id, asUser(userA)); code != 204 {
		t.Fatalf("pengunggah: %d", code)
	}
	e.wantState(id, "pending_delete")
	if len(e.rootFiles()) != 2 {
		t.Fatal("isi fisik tidak boleh hilang sebelum pembersih berjalan")
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("berkas yang dihapus masih terlihat: %d", r.code)
	}
	if code := e.deleteFile(id, asUser(userA)); code != 404 {
		t.Fatalf("hapus ulang: %d", code)
	}
	if rep := e.sweep(); rep.ObjectsDeleted != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	e.wantDeleted(id)
	if len(e.rootFiles()) != 1 {
		t.Fatalf("isi di disk: %v", e.rootFiles())
	}
	e.wantState(keep, "pending")

	// Superuser boleh menghapus berkas pending siapa pun.
	if code := e.deleteFile(keep, asSuper()); code != 204 {
		t.Fatalf("superuser: %d", code)
	}
	e.wantState(keep, "pending_delete")

	// Berkas pending yang sudah dipasang tidak bisa dipasang lagi setelah dihapus.
	code, out := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"foto": keep})
	if code != 400 {
		t.Fatalf("pasang berkas yang dihapus: %d %v", code, out)
	}
	if n := e.logs("file.delete"); n != 2 {
		t.Fatalf("log file.delete = %d, want 2", n)
	}
}

// Berkas attached: 404 tanpa akses view, 403 bila view lolos tetapi rule update menolak, 204 bila
// lolos; berkas dilepas dari record, ditandai pending_delete, dan event realtime update tidak membawa URL.
func TestDeleteAttachedFileFollowsRecordRules(t *testing.T) {
	e := newServeEnv(t)
	id, rid := e.attachedFile(userA, "x", pngBytes, "a.png")
	other, _ := e.attachedFile(userA, "y", pngBytes, "b.png")

	if code := e.deleteFile(id, nil); code != 401 {
		t.Fatalf("anonim: %d", code)
	}

	// Tanpa akses view (rule view kosong = hanya superuser): 404 seperti berkas yang tidak ada.
	e.setRule("products", "view", "")
	if code := e.deleteFile(id, asUser(userA)); code != 404 {
		t.Fatalf("tanpa view: %d", code)
	}
	e.setRule("products", "view", `@request.auth.id != ""`)

	// View lolos, update ditolak: 403 dan tidak ada yang berubah.
	e.setRule("products", "update", `title = "izin"`)
	if code := e.deleteFile(id, asUser(userB)); code != 403 {
		t.Fatalf("update ditolak: %d", code)
	}
	e.setRule("products", "update", "") // kosong = hanya superuser
	if code := e.deleteFile(id, asUser(userA)); code != 403 {
		t.Fatalf("update hanya superuser: %d", code)
	}
	e.wantState(id, "attached")
	var foto *string
	if err := e.pool.QueryRow(context.Background(), `SELECT foto::text FROM products WHERE id = $1`, rid).Scan(&foto); err != nil || foto == nil || *foto != id {
		t.Fatalf("record berubah oleh permintaan yang ditolak: %v %v", foto, err)
	}

	// Rule update meloloskan: berhasil, 204.
	e.setRule("products", "update", `@request.auth.id != ""`)
	var before int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_outbox WHERE collection = 'products' AND action = 'update'`).Scan(&before)
	if code := e.deleteFile(id, asUser(userB)); code != 204 {
		t.Fatalf("hapus: %d", code)
	}
	e.wantState(id, "pending_delete")
	e.wantState(other, "attached")
	if err := e.pool.QueryRow(context.Background(), `SELECT foto::text FROM products WHERE id = $1`, rid).Scan(&foto); err != nil || foto != nil {
		t.Fatalf("kolom foto harus NULL: %v %v", foto, err)
	}
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("berkas terhapus masih bisa diunduh: %d", r.code)
	}
	if code := e.deleteFile(id, asUser(userA)); code != 404 {
		t.Fatalf("hapus ulang: %d", code)
	}

	// Isi fisik hilang hanya setelah pembersih berjalan; berkas lain utuh.
	if len(e.rootFiles()) != 2 {
		t.Fatal("isi fisik tidak boleh hilang sebelum pembersih berjalan")
	}
	if rep := e.sweep(); rep.ObjectsDeleted != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	e.wantDeleted(id)
	if len(e.rootFiles()) != 1 {
		t.Fatalf("isi di disk setelah pembersih: %v", e.rootFiles())
	}
	if r := e.get("GET", "/api/files/"+other, asUser(userA)); r.code != 200 {
		t.Fatalf("berkas lain: %d", r.code)
	}

	// Realtime: satu event update baru untuk record pemilik, hanya id berkas (null), tanpa URL.
	var after int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_outbox WHERE collection = 'products' AND action = 'update'`).Scan(&after)
	if after != before+1 {
		t.Fatalf("event update: %d → %d", before, after)
	}
	var data string
	var fotoNull bool
	if err := e.pool.QueryRow(context.Background(), `SELECT data::text, data->'foto' = 'null'::jsonb FROM _realtime_outbox
		WHERE collection = 'products' AND action = 'update' ORDER BY id DESC LIMIT 1`).Scan(&data, &fotoNull); err != nil {
		t.Fatal(err)
	}
	if !fotoNull || strings.Contains(data, "/api/files") || strings.Contains(data, "http") || strings.Contains(data, "token=") {
		t.Fatalf("snapshot realtime: %s", data)
	}

	// _logs: file.delete beserta aktornya dan record pemilik.
	var actor, rec string
	if err := e.pool.QueryRow(context.Background(), `SELECT actor_id::text, data->>'recordId' FROM _logs
		WHERE message = 'file.delete' ORDER BY id DESC LIMIT 1`).Scan(&actor, &rec); err != nil || actor != userB || rec != rid {
		t.Fatalf("log: actor=%q rec=%q err=%v", actor, rec, err)
	}
}

// Field wajib tidak bisa dikosongkan lewat DELETE berkas: 400 dan berkas tetap terpasang.
func TestDeleteAttachedFileOfRequiredField(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	if code, out := e.do("PATCH", "/api/admin/collections/products/fields/foto", map[string]any{"name": "foto", "type": "file", "required": true}); code != 200 {
		t.Fatalf("required: %d %v", code, out)
	}
	if code := e.deleteFile(id, asUser(userA)); code != 400 {
		t.Fatalf("field wajib: %d", code)
	}
	e.wantState(id, "attached")
}

// Berkas yang sudah diganti lewat update record (jadi pending_delete) tidak bisa dihapus lagi, dan
// menghapus berkas lama tidak pernah mengosongkan berkas baru di kolom yang sama.
func TestDeleteDoesNotTouchReplacedFile(t *testing.T) {
	e := newServeEnv(t)
	old, rid := e.attachedFile(userA, "x", pngBytes, "a.png")
	next := e.uploadAs(asUser(userA))
	if code, out := e.as(userA, "PATCH", "/api/collections/products/records/"+rid, map[string]any{"foto": next}); code != 200 {
		t.Fatalf("ganti: %d %v", code, out)
	}
	if code := e.deleteFile(old, asUser(userA)); code != 404 {
		t.Fatalf("berkas lama: %d", code)
	}
	e.wantState(next, "attached")
	var foto string
	if err := e.pool.QueryRow(context.Background(), `SELECT foto::text FROM products WHERE id = $1`, rid).Scan(&foto); err != nil || foto != next {
		t.Fatalf("berkas baru terhapus: %q %v", foto, err)
	}
}

// Berkas attached yang record pemiliknya sudah tidak ada: hanya pengunggah atau superuser.
func TestDeleteAttachedFileWithoutOwner(t *testing.T) {
	e := newServeEnv(t)
	id, rid := e.attachedFile(userA, "x", pngBytes, "a.png")
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM products WHERE id = $1`, rid); err != nil {
		t.Fatal(err)
	}
	if code := e.deleteFile(id, asUser(userB)); code != 404 {
		t.Fatalf("pengguna lain: %d", code)
	}
	e.wantState(id, "attached")
	if code := e.deleteFile(id, asUser(userA)); code != 204 {
		t.Fatalf("pengunggah: %d", code)
	}
	e.wantState(id, "pending_delete")
}

func TestFilesEndpointAllowsDelete(t *testing.T) {
	e := newServeEnv(t)
	id := e.uploadAs(asUser(userA))
	r := e.get("PUT", "/api/files/"+id, asUser(userA))
	if r.code != 405 || !strings.Contains(r.hdr.Get("Allow"), "DELETE") {
		t.Fatalf("PUT: %d Allow=%q", r.code, r.hdr.Get("Allow"))
	}
}
