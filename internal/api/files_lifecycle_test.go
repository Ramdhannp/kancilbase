package api_test

import (
	"context"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/files"
)

func (e *filesEnv) sweep() files.Report {
	e.t.Helper()
	rep, err := (&files.Cleaner{Service: e.svc}).Sweep(context.Background())
	if err != nil {
		e.t.Fatalf("sweep: %v", err)
	}
	return rep
}

// Hapus record → berkas ditandai di transaksi yang sama → job menghapus isi fisik setelah COMMIT.
func TestRecordDeleteThenCleanupRemovesObject(t *testing.T) {
	e := newServeEnv(t)
	id, rid := e.attachedFile(userA, "x", pngBytes, "a.png")
	keep, _ := e.attachedFile(userA, "y", pngBytes, "b.png")
	if len(e.rootFiles()) != 2 {
		t.Fatalf("isi di disk: %v", e.rootFiles())
	}
	if code, out := e.as(userA, "DELETE", "/api/collections/products/records/"+rid, nil); code != 204 {
		t.Fatalf("hapus: %d %v", code, out)
	}
	e.wantState(id, "pending_delete")
	if len(e.rootFiles()) != 2 {
		t.Fatal("isi tidak boleh hilang sebelum job berjalan")
	}
	rep := e.sweep()
	if rep.ObjectsDeleted != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	e.wantDeleted(id)
	if len(e.rootFiles()) != 1 {
		t.Fatalf("isi di disk setelah job: %v", e.rootFiles())
	}
	e.wantState(keep, "attached")
	if r := e.get("GET", "/api/files/"+id, asSuper()); r.code != 404 {
		t.Fatalf("berkas yang dibersihkan: %d", r.code)
	}
	if r := e.get("GET", "/api/files/"+keep, asUser(userA)); r.code != 200 {
		t.Fatalf("berkas lain: %d", r.code)
	}
}

func (e *filesEnv) wantDeleted(id string) {
	e.t.Helper()
	got := e.fileState(id)
	if got.status != "deleted" || !got.deleted || !got.delReq {
		e.t.Fatalf("berkas %s: %+v", id, got)
	}
}

func TestFieldDeleteMarksItsFiles(t *testing.T) {
	e := newServeEnv(t)
	e.addCollection("galeri", map[string]any{"name": "gambar", "type": "file"}, `@request.auth.id != ""`)
	attached, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	pending := e.uploadAs(asUser(userA)) // diunggah untuk products.foto, belum dipasang
	_, _, out := e.post(upload{query: "collection=galeri&field=gambar", content: pngBytes}, asUser(userA))
	other := out["id"].(string) // field lain: tidak boleh ikut

	// dryRun tidak mengubah apa pun.
	if code, body := e.do("DELETE", "/api/admin/collections/products/fields/foto?dryRun=true", nil); code != 200 {
		t.Fatalf("dryRun: %d %v", code, body)
	}
	e.wantState(attached, "attached")

	if code, body := e.do("DELETE", "/api/admin/collections/products/fields/foto?confirm=products", nil); code != 200 {
		t.Fatalf("hapus field: %d %v", code, body)
	}
	e.wantState(attached, "pending_delete")
	e.wantState(pending, "pending_delete")
	e.wantState(other, "pending")
	if rep := e.sweep(); rep.ObjectsDeleted != 2 {
		t.Fatalf("laporan: %+v", rep)
	}
	e.wantDeleted(attached)
	e.wantDeleted(pending)
	if len(e.rootFiles()) != 1 {
		t.Fatalf("isi di disk: %v", e.rootFiles())
	}
}

func TestCollectionDeleteMarksItsFiles(t *testing.T) {
	e := newServeEnv(t)
	e.addCollection("galeri", map[string]any{"name": "gambar", "type": "file"}, `@request.auth.id != ""`)
	attached, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	_, _, out := e.post(upload{query: "collection=galeri&field=gambar", content: pngBytes}, asUser(userA))
	galeri := out["id"].(string)

	if code, body := e.do("DELETE", "/api/admin/collections/products?dryRun=true", nil); code != 200 {
		t.Fatalf("dryRun: %d %v", code, body)
	}
	e.wantState(attached, "attached")
	if code, body := e.do("DELETE", "/api/admin/collections/products?confirm=products", nil); code != 200 {
		t.Fatalf("hapus collection: %d %v", code, body)
	}
	e.wantState(attached, "pending_delete")
	e.wantState(galeri, "pending")
	if rep := e.sweep(); rep.ObjectsDeleted != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	e.wantDeleted(attached)
	if r := e.get("GET", "/api/files/"+galeri, asUser(userA)); r.code != 200 {
		t.Fatalf("berkas collection lain: %d", r.code)
	}
}

// Ganti nama collection/field: berkas terpasang tetap ketemu record pemiliknya (rule view tetap dinilai),
// dan berkas pending yang diunggah sebelumnya tetap bisa dipasang ke nama baru.
func TestRenamesKeepFilesReachable(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	pending := e.uploadAs(asUser(userA))

	if code, body := e.do("PATCH", "/api/admin/collections/products/fields/foto", map[string]any{"name": "gambar", "type": "file"}); code != 200 {
		t.Fatalf("ganti nama field: %d %v", code, body)
	}
	if code, body := e.do("PATCH", "/api/admin/collections/products", map[string]any{"name": "produk"}); code != 200 {
		t.Fatalf("ganti nama collection: %d %v", code, body)
	}
	var coll, field string
	if err := e.pool.QueryRow(context.Background(), `SELECT target_collection, target_field FROM _files WHERE id = $1`, id).Scan(&coll, &field); err != nil || coll != "produk" || field != "gambar" {
		t.Fatalf("tujuan berkas: %v %q %q", err, coll, field)
	}

	// Rule view collection baru tetap menentukan akses ke berkas lama.
	e.setRule("produk", "view", `title = "tidak ada"`)
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 404 {
		t.Fatalf("rule menolak setelah rename: %d", r.code)
	}
	e.setRule("produk", "view", `@request.auth.id != ""`)
	if r := e.get("GET", "/api/files/"+id, asUser(userA)); r.code != 200 {
		t.Fatalf("rule mengizinkan setelah rename: %d", r.code)
	}
	// Berkas pending lama bisa dipasang ke nama baru; upload baru memakai nama baru.
	if code, rec := e.as(userA, "POST", "/api/collections/produk/records", map[string]any{"gambar": pending}); code != 200 {
		t.Fatalf("pasang pending setelah rename: %d %v", code, rec)
	}
	e.wantState(pending, "attached")
	if code, _, out := e.post(upload{query: "collection=produk&field=gambar", content: pngBytes}, asUser(userA)); code != 200 {
		t.Fatalf("upload ke nama baru: %d %v", code, out)
	}
}

// Field non-file tidak menyentuh berkas sama sekali (dan tidak error saat nama sama dengan field file lain).
func TestNonFileFieldChangesLeaveFilesAlone(t *testing.T) {
	e := newServeEnv(t)
	id, _ := e.attachedFile(userA, "x", pngBytes, "a.png")
	if code, body := e.do("DELETE", "/api/admin/collections/products/fields/title?confirm=products", nil); code != 200 {
		t.Fatalf("hapus field title: %d %v", code, body)
	}
	e.wantState(id, "attached")
}
