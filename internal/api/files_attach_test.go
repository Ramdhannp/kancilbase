package api_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// attachEnv: collection products dengan field file "foto" dan teks "title"; semua rule butuh login.
func newAttachEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newFilesEnv(t)
	e.addCollection("products", map[string]any{"name": "foto", "type": "file", "mimeTypes": []string{"image/*"}}, "@request.auth.id != \"\"")
	if code, out := e.do("POST", "/api/admin/collections/products/fields", map[string]any{"name": "title", "type": "text"}); code != 201 {
		t.Fatalf("field title: %d %v", code, out)
	}
	e.setRule("products", "delete", "@request.auth.id != \"\"")
	e.api.UploadLimiter = &auth.LoginLimiter{Max: 1000, Window: 60e9}
	return e
}

// uploadAs mengunggah satu PNG ke products.foto dan mengembalikan id berkasnya.
func (e *filesEnv) uploadAs(hdr map[string]string) string {
	e.t.Helper()
	code, _, out := e.post(upload{query: "collection=products&field=foto", content: pngBytes}, hdr)
	if code != 200 {
		e.t.Fatalf("upload: %d %v", code, out)
	}
	return out["id"].(string)
}

type fileRow struct {
	status           string
	attached, delReq bool
	deleted          bool
}

func (e *filesEnv) fileState(id string) fileRow {
	e.t.Helper()
	var r fileRow
	err := e.pool.QueryRow(context.Background(), `SELECT status, attached_at IS NOT NULL, delete_requested_at IS NOT NULL, deleted_at IS NOT NULL
		FROM _files WHERE id = $1`, id).Scan(&r.status, &r.attached, &r.delReq, &r.deleted)
	if err != nil {
		e.t.Fatalf("baca berkas %s: %v", id, err)
	}
	return r
}

func (e *filesEnv) recordCount(table string) int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n)
	return n
}

func (e *filesEnv) wantState(id, status string) {
	e.t.Helper()
	got := e.fileState(id)
	if got.status != status {
		e.t.Fatalf("berkas %s: status %q, mau %q", id, got.status, status)
	}
	switch status {
	case "pending":
		if got.attached || got.delReq || got.deleted {
			e.t.Fatalf("pending dengan kolom waktu terisi: %+v", got)
		}
	case "attached":
		if !got.attached || got.delReq {
			e.t.Fatalf("attached: %+v", got)
		}
	case "pending_delete":
		if !got.delReq || got.deleted {
			e.t.Fatalf("pending_delete: %+v", got)
		}
	}
}

func TestAttachOnCreate(t *testing.T) {
	e := newAttachEnv(t)
	id := e.uploadAs(asUser(userA))
	e.wantState(id, "pending")

	code, rec := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "Kopi", "foto": id})
	if code != 200 || rec["foto"] != id {
		t.Fatalf("buat record: %d %v", code, rec)
	}
	e.wantState(id, "attached")
	// Id berkas ditulis huruf kecil walau klien mengirim huruf besar: tidak bisa dipakai dua kali.
	id2 := e.uploadAs(asUser(userA))
	code, rec = e.as(userA, "POST", "/api/collections/products/records", map[string]any{"foto": upperUUID(id2)})
	if code != 200 || rec["foto"] != id2 {
		t.Fatalf("id huruf besar: %d %v", code, rec)
	}
	// Record tanpa berkas tetap bisa dibuat.
	if code, out := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "Tanpa foto"}); code != 200 {
		t.Fatalf("tanpa berkas: %d %v", code, out)
	}
}

func upperUUID(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'f' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func TestAttachRejectionsRollBack(t *testing.T) {
	e := newAttachEnv(t)
	e.addCollection("galeri", map[string]any{"name": "gambar", "type": "file"}, "@request.auth.id != \"\"")

	mine := e.uploadAs(asUser(userA))
	theirs := e.uploadAs(asUser(userB))
	const ghost = "99999999-9999-4999-8999-999999999999"

	create := func(who string, body map[string]any) (int, map[string]any) {
		return e.as(who, "POST", "/api/collections/products/records", body)
	}
	fieldMsg := func(out map[string]any) string {
		d, _ := out["data"].(map[string]any)
		f, _ := d["foto"].(map[string]any)
		m, _ := f["message"].(string)
		if m == "" {
			m, _ = d["foto"].(string)
		}
		return m
	}

	// Berkas milik orang lain dan berkas yang tidak ada dijawab persis sama (id tidak bisa ditebak).
	code1, out1 := create(userA, map[string]any{"foto": theirs})
	code2, out2 := create(userA, map[string]any{"foto": ghost})
	if code1 != 400 || code2 != 400 || fieldMsg(out1) == "" || fieldMsg(out1) != fieldMsg(out2) {
		t.Fatalf("milik orang lain %d %v | tidak ada %d %v", code1, out1, code2, out2)
	}
	e.wantState(theirs, "pending")

	// Bukan UUID.
	if code, out := create(userA, map[string]any{"foto": "foto.png"}); code != 400 {
		t.Fatalf("bukan uuid: %d %v", code, out)
	}
	// Diunggah untuk field lain.
	other := func() string {
		code, _, out := e.post(upload{query: "collection=galeri&field=gambar", content: pngBytes}, asUser(userA))
		if code != 200 {
			t.Fatalf("upload galeri: %d %v", code, out)
		}
		return out["id"].(string)
	}()
	if code, out := create(userA, map[string]any{"foto": other}); code != 400 || fieldMsg(out) == "" {
		t.Fatalf("target salah: %d %v", code, out)
	}
	e.wantState(other, "pending")
	// Kedaluwarsa.
	old := e.uploadAs(asUser(userA))
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET created_at = now() - interval '25 hours' WHERE id = $1`, old); err != nil {
		t.Fatal(err)
	}
	if code, out := create(userA, map[string]any{"foto": old}); code != 400 {
		t.Fatalf("kedaluwarsa: %d %v", code, out)
	}
	// Sudah ditandai dihapus.
	gone := e.uploadAs(asUser(userA))
	if _, err := e.pool.Exec(context.Background(), `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	if code, out := create(userA, map[string]any{"foto": gone}); code != 400 {
		t.Fatalf("pending_delete: %d %v", code, out)
	}
	// Sudah terpasang di record lain.
	if code, out := create(userA, map[string]any{"foto": mine}); code != 200 {
		t.Fatalf("pasang pertama: %d %v", code, out)
	}
	if code, out := create(userA, map[string]any{"foto": mine, "title": "dobel"}); code != 400 {
		t.Fatalf("pasang kedua: %d %v", code, out)
	}
	// Anonim tidak punya berkas, jadi tidak bisa memasang apa pun walau rule membolehkan.
	e.setRule("products", "create", "@public")
	if code, out := e.anon("POST", "/api/collections/products/records", map[string]any{"foto": e.uploadAs(asUser(userA))}); code != 400 {
		t.Fatalf("anonim: %d %v", code, out)
	}

	// Semua kegagalan membatalkan INSERT: hanya record pemasangan pertama yang ada.
	if n := e.recordCount("products"); n != 1 {
		t.Fatalf("record tersisa %d, mau 1 (rollback gagal)", n)
	}
}

func TestAttachNotAppliedWhenRuleDenies(t *testing.T) {
	e := newAttachEnv(t)
	id := e.uploadAs(asUser(userA))
	e.setRule("products", "create", "@request.body.title = \"izin\"")
	if code, _ := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "tolak", "foto": id}); code != 403 {
		t.Fatalf("rule menolak: %d", code)
	}
	e.wantState(id, "pending")
	if code, out := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "izin", "foto": id}); code != 200 {
		t.Fatalf("setelah rule lolos: %d %v", code, out)
	}
	e.wantState(id, "attached")
}

func TestAttachSuperuserMayAttachOthersFiles(t *testing.T) {
	e := newAttachEnv(t)
	id := e.uploadAs(asUser(userA))
	code, rec := e.do("POST", "/api/collections/products/records", map[string]any{"foto": id})
	if code != 200 {
		t.Fatalf("superuser: %d %v", code, rec)
	}
	e.wantState(id, "attached")
	if n := e.logCount("file.attach_override"); n != 1 {
		t.Fatalf("log override: %d", n)
	}
	var fileID, coll string
	if err := e.pool.QueryRow(context.Background(), `SELECT data ->> 'fileId', collection FROM _logs WHERE data ->> 'action' = 'file.attach_override'`).Scan(&fileID, &coll); err != nil || fileID != id || coll != "products" {
		t.Fatalf("isi log: %v %q %q", err, fileID, coll)
	}
	// Berkas sendiri tidak dicatat sebagai override.
	own := e.uploadAs(asSuper())
	if code, out := e.do("POST", "/api/collections/products/records", map[string]any{"foto": own}); code != 200 {
		t.Fatalf("berkas superuser: %d %v", code, out)
	}
	if n := e.logCount("file.attach_override"); n != 1 {
		t.Fatalf("berkas sendiri tidak boleh tercatat: %d", n)
	}
	// Superuser tetap tidak boleh memasang berkas untuk field yang salah atau yang sudah terpasang.
	if code, out := e.do("POST", "/api/collections/products/records", map[string]any{"foto": id}); code != 400 {
		t.Fatalf("superuser pasang ulang: %d %v", code, out)
	}
}

func TestAttachOnUpdateReplacesAndClears(t *testing.T) {
	e := newAttachEnv(t)
	f1, f2, f3 := e.uploadAs(asUser(userA)), e.uploadAs(asUser(userA)), e.uploadAs(asUser(userA))
	code, rec := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "a", "foto": f1})
	if code != 200 {
		t.Fatalf("buat: %d %v", code, rec)
	}
	rid := rec["id"].(string)
	url := "/api/collections/products/records/" + rid

	// Mengubah field lain tidak menyentuh berkas.
	if code, out := e.as(userA, "PATCH", url, map[string]any{"title": "b"}); code != 200 {
		t.Fatalf("ubah judul: %d %v", code, out)
	}
	e.wantState(f1, "attached")
	// Mengirim id yang sama lagi juga tidak mengubah apa-apa.
	if code, out := e.as(userA, "PATCH", url, map[string]any{"foto": f1}); code != 200 {
		t.Fatalf("id sama: %d %v", code, out)
	}
	e.wantState(f1, "attached")

	// Ganti: lama dilepas, baru dipasang, di satu update.
	if code, out := e.as(userA, "PATCH", url, map[string]any{"foto": f2}); code != 200 || out["foto"] != f2 {
		t.Fatalf("ganti: %d %v", code, out)
	}
	e.wantState(f1, "pending_delete")
	e.wantState(f2, "attached")

	// Update gagal (berkas orang lain) membatalkan seluruh perubahan, termasuk judul.
	theirs := e.uploadAs(asUser(userB))
	if code, out := e.as(userA, "PATCH", url, map[string]any{"title": "tidak boleh tersimpan", "foto": theirs}); code != 400 {
		t.Fatalf("berkas orang lain: %d %v", code, out)
	}
	e.wantState(f2, "attached")
	e.wantState(theirs, "pending")
	var title string
	_ = e.pool.QueryRow(context.Background(), `SELECT title FROM products WHERE id = $1`, rid).Scan(&title)
	if title != "b" {
		t.Fatalf("judul setelah update gagal: %q", title)
	}

	// Mengosongkan field melepas berkas.
	if code, out := e.as(userA, "PATCH", url, map[string]any{"foto": ""}); code != 200 {
		t.Fatalf("kosongkan: %d %v", code, out)
	}
	e.wantState(f2, "pending_delete")
	// Berkas yang sudah dilepas tidak bisa dipakai lagi (isinya akan dihapus job).
	if code, out := e.as(userA, "PATCH", url, map[string]any{"foto": f1}); code != 400 {
		t.Fatalf("pakai ulang berkas yang dilepas: %d %v", code, out)
	}
	// Berkas baru bisa dipasang ke field yang kosong.
	if code, out := e.as(userA, "PATCH", url, map[string]any{"foto": f3}); code != 200 {
		t.Fatalf("isi lagi: %d %v", code, out)
	}
	e.wantState(f3, "attached")
	e.wantState(f1, "pending_delete")
}

func TestUpdateOfMissingRecordLeavesFilesAlone(t *testing.T) {
	e := newAttachEnv(t)
	id := e.uploadAs(asUser(userA))
	if code, _ := e.as(userA, "PATCH", "/api/collections/products/records/33333333-3333-4333-8333-333333333333", map[string]any{"foto": id}); code != 404 && code != 403 {
		t.Fatalf("record tidak ada: %d", code)
	}
	e.wantState(id, "pending")
}

func TestDeleteRecordReleasesFiles(t *testing.T) {
	e := newAttachEnv(t)
	f1 := e.uploadAs(asUser(userA))
	code, rec := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"foto": f1})
	if code != 200 {
		t.Fatalf("buat: %d %v", code, rec)
	}
	url := "/api/collections/products/records/" + rec["id"].(string)

	// Delete yang ditolak rule tidak melepas apa pun.
	e.setRule("products", "delete", "")
	if code, _ := e.as(userA, "DELETE", url, nil); code != 403 && code != 404 {
		t.Fatalf("rule menolak: %d", code)
	}
	e.wantState(f1, "attached")

	e.setRule("products", "delete", "@request.auth.id != \"\"")
	if code, out := e.as(userA, "DELETE", url, nil); code != 204 {
		t.Fatalf("hapus: %d %v", code, out)
	}
	e.wantState(f1, "pending_delete")
	// Isi fisik belum dihapus di sini: itu pekerjaan job pembersihan setelah COMMIT.
	if len(e.rootFiles()) != 1 {
		t.Fatalf("isi berkas langsung dihapus: %v", e.rootFiles())
	}
	// Hapus record tanpa berkas tetap berjalan.
	code, rec = e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "x"})
	if code != 200 {
		t.Fatal(code)
	}
	if code, _ := e.as(userA, "DELETE", "/api/collections/products/records/"+rec["id"].(string), nil); code != 204 {
		t.Fatalf("hapus tanpa berkas: %d", code)
	}
}

func TestAttachWithoutFilesServiceIsRejected(t *testing.T) {
	e := newEnv(t) // tanpa layanan berkas
	if code, out := e.do("POST", "/api/admin/collections", map[string]any{"name": "products"}); code != 201 {
		t.Fatal(code, out)
	}
	if code, out := e.do("POST", "/api/admin/collections/products/fields", map[string]any{"name": "foto", "type": "file"}); code != 201 {
		t.Fatal(code, out)
	}
	if code, out := e.do("POST", "/api/collections/products/records", map[string]any{"foto": "99999999-9999-4999-8999-999999999999"}); code != 400 {
		t.Fatalf("tanpa layanan berkas: %d %v", code, out)
	}
	// Kosong tetap boleh.
	if code, out := e.do("POST", "/api/collections/products/records", map[string]any{"foto": nil}); code != 200 {
		t.Fatalf("kosong: %d %v", code, out)
	}
}

// Dua record yang berebut satu berkas: tepat satu yang menang.
func TestAttachSameFileConcurrently(t *testing.T) {
	e := newAttachEnv(t)
	id := e.uploadAs(asUser(userA))
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"foto": id})
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[200] != 1 || codes[400] != 7 {
		t.Fatalf("hasil: %v", codes)
	}
	if n := e.recordCount("products"); n != 1 {
		t.Fatalf("record: %d", n)
	}
	e.wantState(id, "attached")
}

// PRD 4.4 langkah 10: event realtime hanya membawa id berkas, tidak pernah URL atau token bertanda tangan,
// untuk create, update (ganti berkas), dan delete.
func TestRealtimeSnapshotCarriesOnlyFileID(t *testing.T) {
	e := newAttachEnv(t)
	first := e.uploadAs(asUser(userA))
	code, rec := e.as(userA, "POST", "/api/collections/products/records", map[string]any{"title": "Kopi", "foto": first})
	if code != 200 {
		t.Fatalf("buat: %d %v", code, rec)
	}
	recID := rec["id"].(string)
	// Mintakan URL bertanda tangan: tokennya tidak boleh bocor ke snapshot yang dibuat sesudahnya.
	code, signed := e.do("GET", "/api/files/"+first+"/url", nil)
	if code != 200 {
		t.Fatalf("url: %d %v", code, signed)
	}
	second := e.uploadAs(asUser(userA))
	if code, out := e.as(userA, "PATCH", "/api/collections/products/records/"+recID, map[string]any{"foto": second}); code != 200 {
		t.Fatalf("ganti berkas: %d %v", code, out)
	}
	if code, out := e.as(userA, "DELETE", "/api/collections/products/records/"+recID, nil); code != 204 && code != 200 {
		t.Fatalf("hapus: %d %v", code, out)
	}

	rows, err := e.pool.Query(context.Background(),
		`SELECT action, data::text, data->>'foto' FROM _realtime_outbox WHERE collection = 'products' AND record_id = $1 ORDER BY id`, recID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := []struct{ action, foto string }{{"create", first}, {"update", second}, {"delete", second}}
	i := 0
	for rows.Next() {
		var action, data string
		var foto *string
		if err := rows.Scan(&action, &data, &foto); err != nil {
			t.Fatal(err)
		}
		if i >= len(want) || action != want[i].action || foto == nil || *foto != want[i].foto {
			t.Fatalf("event %d: %s foto=%v data=%s", i, action, foto, data)
		}
		for _, banned := range []string{"/api/files", "token=", "http", "expires"} {
			if strings.Contains(data, banned) {
				t.Fatalf("snapshot %s memuat %q: %s", action, banned, data)
			}
		}
		i++
	}
	if i != len(want) {
		t.Fatalf("jumlah event: %d", i)
	}
}
